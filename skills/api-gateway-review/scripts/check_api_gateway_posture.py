#!/usr/bin/env python3
"""Offline heuristic checks for exported API gateway / edge gateway and WAF posture.

Accepted input is a local JSON / JSONL posture export. A record describes one gateway and is
intentionally vendor-neutral::

    {
      "gateway": "edge-gateway",
      "environment": "production",
      "routes": [
        {"name": "orders", "path": "/api/orders/*", "methods": ["GET", "POST"], "auth_required": true,
         "public": false, "upstream_tls": true, "upstream_verify": true, "request_timeout_seconds": 30,
         "retry_enabled": false, "body_inspection": true}
      ],
      "default_policy": {"deny_by_default": true, "auth_required": true, "upstream_tls": true, "upstream_verify": true},
      "waf": {"enabled": true, "mode": "block", "managed_rulesets": ["owasp-crs"], "paranoia_level": 2,
              "body_inspection": true, "bypass_paths": [], "test_mode_paths": []},
      "admin_api": {"enabled": true, "public": false, "auth_required": true, "bound_localhost": true},
      "tls": {"min_version": "TLS1.2", "hsts": true, "tls_redirect": true, "client_cert_forwarding": "verified"},
      "limits": {"rate_limit_enabled": true, "rate_limit_per_route": true, "max_body_bytes": 1048576,
                 "max_header_bytes": 16384, "connection_limit": 1000},
      "headers": {"trust_x_forwarded_for": false, "trusted_proxies": ["10.0.0.0/8"],
                  "strip_client_identity_headers": true, "cors_wildcard": false,
                  "cors_credentials_wildcard": false},
      "upstream": {"tls_verify": true, "ssrf_allowlist": true, "host_header_override": false},
      "auth": {"jwt_verify": true, "jwt_audience_checked": true, "jwt_issuer_checked": true,
               "jwt_expiry_checked": true, "jwt_alg_confusion_protected": true, "api_key_in_query": false},
      "logging": {"access_log_enabled": true, "log_authorization": false, "log_cookies": false, "log_body": false},
      "deployment": {"debug_endpoints": false, "metrics_public": false}
    }

The script only parses local exports. It never sends requests through the gateway, calls the admin
API, probes WAF rules, performs TLS handshakes, or modifies gateway configuration. Findings are
heuristic candidates for a human reviewer who also reads the gateway route table and WAF policy.

Usage:
    python check_api_gateway_posture.py --input gateway-posture.json
    python check_api_gateway_posture.py --input ./exports --json --fail-on high
    python check_api_gateway_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no recognised record.
"""

from __future__ import annotations

import argparse
import json
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
SUPPORTED_SUFFIXES = {".json", ".jsonl"}

UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
WEAK_TLS = {"ssl3", "tls1.0", "tls1.1", "1.0", "1.1", "sslv3"}
WRITE_METHODS = {"post", "put", "patch", "delete", "*", "any"}
DETECT_MODES = {"detect", "monitor", "log", "log-only", "simulate", "count"}
UNSAFE_FORWARDING = {"unverified", "passthrough", "insecure", "none", "off", "strip"}
WORLD_PROXIES = {"*", "0.0.0.0/0", "::/0", "any", "all"}

WRAPPER_KEYS = ("gateways", "records", "instances", "clusters", "services", "apis", "environments")
RECORD_HINTS = {
    "gateway",
    "name",
    "environment",
    "routes",
    "waf",
    "admin_api",
    "tls",
    "limits",
    "headers",
    "upstream",
    "auth",
    "logging",
    "deployment",
}

RULES = {
    "GW-ROUTE-AUTH-MISSING": ("high", "route is neither marked public nor protected by authentication"),
    "GW-ROUTE-PUBLIC-SENSITIVE": ("high", "public route allows write methods or exposes administrative paths"),
    "GW-ROUTE-WILDCARD-METHODS": ("medium", "route allows wildcard / ANY HTTP methods"),
    "GW-DEFAULT-ALLOW": ("high", "gateway default policy is allow instead of deny-by-default"),
    "GW-ROUTE-UPSTREAM-TLS-OFF": ("high", "route or default policy forwards to upstream over plaintext HTTP"),
    "GW-ROUTE-UPSTREAM-VERIFY-OFF": ("medium", "gateway does not verify upstream TLS certificates"),
    "GW-ROUTE-NO-TIMEOUT": ("medium", "route upstream timeout is missing, zero or above 300 seconds"),
    "GW-ROUTE-RETRY-ON-WRITE": ("medium", "route retries non-idempotent write methods"),
    "GW-ROUTE-BODY-INSPECTION-OFF": ("low", "write route disables request body inspection"),
    "GW-WAF-DISABLED": ("high", "WAF is not enabled"),
    "GW-WAF-DETECT-ONLY": ("high", "WAF runs in detect / monitor only mode"),
    "GW-WAF-NO-MANAGED-RULES": ("medium", "WAF has no managed rule set enabled"),
    "GW-WAF-LOW-PARANOIA": ("low", "WAF paranoia level is below 2"),
    "GW-WAF-BYPASS-PATHS": ("medium", "WAF has bypass paths configured"),
    "GW-WAF-TEST-MODE-PRODUCTION": ("medium", "WAF test-mode or disabled paths exist in production"),
    "GW-WAF-NO-BODY-INSPECTION": ("medium", "WAF does not inspect request bodies"),
    "GW-ADMIN-API-PUBLIC": ("high", "gateway admin API is reachable publicly"),
    "GW-ADMIN-API-NO-AUTH": ("high", "gateway admin API has no authentication"),
    "GW-ADMIN-API-NOT-LOCAL": ("medium", "gateway admin API is enabled but not bound to localhost / management network"),
    "GW-TLS-MIN-WEAK": ("medium", "gateway listener minimum TLS version is below 1.2"),
    "GW-TLS-REDIRECT-OFF": ("low", "HTTP to HTTPS redirect is disabled"),
    "GW-HSTS-OFF": ("low", "HSTS is not enabled on the gateway listener"),
    "GW-CLIENT-CERT-FORWARDING-UNVERIFIED": ("high", "client certificate forwarding is unverified, stripped or passed through unsafely"),
    "GW-RATE-LIMIT-OFF": ("medium", "gateway rate limiting is disabled"),
    "GW-RATE-LIMIT-PER-ROUTE-OFF": ("low", "rate limiting is not defined per route / client"),
    "GW-MAX-BODY-UNBOUNDED": ("medium", "maximum request body size is missing, zero or above 10 MiB"),
    "GW-MAX-HEADER-UNBOUNDED": ("low", "maximum header size is missing or unbounded"),
    "GW-CONNECTION-LIMIT-UNBOUNDED": ("low", "connection limit is missing or unbounded"),
    "GW-XFF-TRUST-UNRESTRICTED": ("high", "gateway trusts X-Forwarded-For from arbitrary or unbounded proxies"),
    "GW-IDENTITY-HEADER-INJECTION": ("medium", "gateway does not strip client-supplied identity headers before forwarding"),
    "GW-CORS-WILDCARD": ("medium", "gateway CORS allows wildcard origins"),
    "GW-CORS-CREDENTIALS-WILDCARD": ("high", "gateway CORS allows credentials with a wildcard origin"),
    "GW-JWT-AUDIENCE-UNCHECKED": ("high", "gateway verifies JWT signatures but does not validate the audience"),
    "GW-JWT-ISSUER-UNCHECKED": ("high", "gateway verifies JWT signatures but does not validate the issuer"),
    "GW-JWT-EXPIRY-UNCHECKED": ("medium", "gateway does not validate JWT expiry"),
    "GW-JWT-ALG-UNSAFE": ("high", "gateway JWT verification is not protected against algorithm confusion / none"),
    "GW-API-KEY-IN-QUERY": ("medium", "gateway accepts API keys in the URL query string"),
    "GW-UPSTREAM-TLS-VERIFY-OFF": ("high", "gateway upstream TLS verification is disabled globally"),
    "GW-UPSTREAM-SSRF-ALLOWLIST-OFF": ("high", "gateway upstream targets are not restricted by an allowlist"),
    "GW-UPSTREAM-HOST-OVERRIDE": ("medium", "client-controlled Host header can override the upstream host"),
    "GW-LOGGING-SENSITIVE": ("high", "gateway logs authorization headers, cookies or request bodies"),
    "GW-ACCESS-LOG-OFF": ("low", "gateway access logging is disabled"),
    "GW-DEBUG-ENDPOINTS": ("medium", "gateway debug / pprof / config dump endpoints are enabled"),
    "GW-METRICS-PUBLIC": ("medium", "gateway metrics or admin endpoints are publicly reachable"),
    "GW-INCOMPLETE-POSTURE": ("info", "one or more core gateway posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("routes", ("routes",)),
    ("waf.enabled", ("waf.enabled",)),
    ("waf.mode", ("waf.mode",)),
    ("auth.jwt_verify", ("auth.jwt_verify",)),
    ("upstream.tls_verify", ("upstream.tls_verify",)),
)


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _finding(rule: str, source: str, message: str) -> Finding:
    return Finding(rule, RULES[rule][0], source, message)


MISSING = object()


def _lookup(record: dict, *paths: str) -> object:
    for path in paths:
        cur: object = record
        found = True
        for part in path.split("."):
            if isinstance(cur, dict) and part in cur:
                cur = cur[part]
            else:
                found = False
                break
        if found and cur is not None:
            return cur
    return MISSING


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        return bool(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in {"1", "true", "yes", "on", "enabled", "block", "blocking", "enforce", "required", "strict"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "detect", "monitor", "public", "open", "insecure"}:
            return False
    return None


def _text(value: object) -> str:
    return "" if value is MISSING or value is None else str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    if isinstance(value, (list, tuple, set, dict)) and len(value) == 0:
        return True
    return False


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in {"", "none", "null", "unlimited", "infinite", "0"}:
            return 0.0
        try:
            return float(low)
        except ValueError:
            return None
    return None


def _items(value: object) -> list[str]:
    if isinstance(value, str):
        return [part.strip().lower() for part in value.replace(";", ",").split(",") if part.strip()]
    if isinstance(value, (list, tuple, set)):
        return [str(item).strip().lower() for item in value if str(item).strip()]
    return []


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if isinstance(document, dict):
        for key in WRAPPER_KEYS:
            value = document.get(key)
            if isinstance(value, list):
                records = [item for item in value if isinstance(item, dict)]
                if records:
                    return records
        if any(key in document for key in RECORD_HINTS):
            return [document]
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    environment = _text(_lookup(record, "environment", "env")).lower()
    production = environment in PRODUCTION_VALUES or environment == ""
    default = _lookup(record, "default_policy")
    default = default if isinstance(default, dict) else {}

    if _bool(default.get("deny_by_default")) is False:
        findings.append(_finding("GW-DEFAULT-ALLOW", source, "default_policy.deny_by_default=false"))
    if _bool(default.get("upstream_tls")) is False:
        findings.append(_finding("GW-ROUTE-UPSTREAM-TLS-OFF", source, "default_policy.upstream_tls=false"))
    if _bool(default.get("upstream_verify")) is False:
        findings.append(_finding("GW-ROUTE-UPSTREAM-VERIFY-OFF", source, "default_policy.upstream_verify=false"))

    routes = _lookup(record, "routes")
    if isinstance(routes, list):
        for index, route in enumerate(routes):
            if not isinstance(route, dict):
                continue
            name = _text(route.get("name")) or f"route#{index + 1}"
            path = _text(route.get("path", route.get("match", route.get("prefix"))))
            methods = _items(route.get("methods", route.get("method")))
            write_like = any(method in WRITE_METHODS for method in methods)
            label = f"{name} ({path or 'no path'})"
            auth_required = _bool(route.get("auth_required", route.get("authentication")))
            public = _bool(route.get("public", route.get("anonymous")))
            if auth_required is False and public is not True:
                findings.append(_finding("GW-ROUTE-AUTH-MISSING", source, f"route {label} has auth_required=false but is not marked public"))
            sensitive_path = any(token in path.lower() for token in ("/admin", "/internal", "/actuator", "/debug", "/management"))
            if public is True and (write_like or sensitive_path):
                findings.append(_finding("GW-ROUTE-PUBLIC-SENSITIVE", source, f"public route {label} allows write methods or an administrative path"))
            if any(method in {"*", "any"} for method in methods):
                findings.append(_finding("GW-ROUTE-WILDCARD-METHODS", source, f"route {label} allows wildcard methods"))
            if _bool(route.get("upstream_tls")) is False:
                findings.append(_finding("GW-ROUTE-UPSTREAM-TLS-OFF", source, f"route {label} sets upstream_tls=false"))
            if _bool(route.get("upstream_verify")) is False:
                findings.append(_finding("GW-ROUTE-UPSTREAM-VERIFY-OFF", source, f"route {label} sets upstream_verify=false"))
            timeout = _number(route.get("request_timeout_seconds", route.get("timeout_seconds")))
            if timeout is None or timeout <= 0 or timeout > 300:
                findings.append(_finding("GW-ROUTE-NO-TIMEOUT", source, f"route {label} timeout is missing, zero or above 300s"))
            if _bool(route.get("retry_enabled", route.get("retry"))) is True and write_like:
                findings.append(_finding("GW-ROUTE-RETRY-ON-WRITE", source, f"route {label} retries non-idempotent write methods"))
            if write_like and _bool(route.get("body_inspection")) is False:
                findings.append(_finding("GW-ROUTE-BODY-INSPECTION-OFF", source, f"write route {label} disables body inspection"))

    waf_enabled = _bool(_lookup(record, "waf.enabled"))
    if waf_enabled is False:
        findings.append(_finding("GW-WAF-DISABLED", source, "waf.enabled=false"))
    waf_mode = _text(_lookup(record, "waf.mode", "waf.engine_mode")).lower()
    if waf_mode in DETECT_MODES:
        findings.append(_finding("GW-WAF-DETECT-ONLY", source, f"waf.mode={waf_mode!r} does not block"))
    if not _items(_lookup(record, "waf.managed_rulesets", "waf.rulesets")):
        findings.append(_finding("GW-WAF-NO-MANAGED-RULES", source, "waf.managed_rulesets is missing or empty"))
    paranoia = _number(_lookup(record, "waf.paranoia_level", "waf.anomaly_threshold"))
    if paranoia is not None and 0 <= paranoia < 2:
        findings.append(_finding("GW-WAF-LOW-PARANOIA", source, f"waf.paranoia_level={paranoia:g} is below 2"))
    if _items(_lookup(record, "waf.bypass_paths", "waf.excluded_paths")):
        findings.append(_finding("GW-WAF-BYPASS-PATHS", source, f"WAF bypass paths: {_items(_lookup(record, 'waf.bypass_paths', 'waf.excluded_paths'))!r}"))
    if production and _items(_lookup(record, "waf.test_mode_paths", "waf.disabled_paths")):
        findings.append(_finding("GW-WAF-TEST-MODE-PRODUCTION", source, "WAF test-mode / disabled paths exist in production"))
    if _bool(_lookup(record, "waf.body_inspection")) is False:
        findings.append(_finding("GW-WAF-NO-BODY-INSPECTION", source, "waf.body_inspection=false"))

    admin_enabled = _bool(_lookup(record, "admin_api.enabled"))
    if admin_enabled is True:
        if _bool(_lookup(record, "admin_api.public")) is True:
            findings.append(_finding("GW-ADMIN-API-PUBLIC", source, "admin_api.public=true"))
        if _bool(_lookup(record, "admin_api.auth_required", "admin_api.auth")) is False:
            findings.append(_finding("GW-ADMIN-API-NO-AUTH", source, "admin API has no authentication"))
        if _bool(_lookup(record, "admin_api.bound_localhost", "admin_api.local_only")) is False:
            findings.append(_finding("GW-ADMIN-API-NOT-LOCAL", source, "admin API is enabled but not bound to localhost / management network"))

    tls_min = _text(_lookup(record, "tls.min_version", "tls.minimum_version")).lower()
    if tls_min in WEAK_TLS:
        findings.append(_finding("GW-TLS-MIN-WEAK", source, f"tls.min_version={tls_min!r} is below 1.2"))
    if _bool(_lookup(record, "tls.tls_redirect", "tls.redirect_http_to_https")) is False:
        findings.append(_finding("GW-TLS-REDIRECT-OFF", source, "HTTP to HTTPS redirect is disabled"))
    if _bool(_lookup(record, "tls.hsts", "tls.hsts_enabled")) is False:
        findings.append(_finding("GW-HSTS-OFF", source, "HSTS is disabled"))
    forwarding = _text(_lookup(record, "tls.client_cert_forwarding")).lower()
    if forwarding in UNSAFE_FORWARDING:
        findings.append(
            _finding("GW-CLIENT-CERT-FORWARDING-UNVERIFIED", source, f"client_cert_forwarding={forwarding!r} is not safely verified")
        )

    if _bool(_lookup(record, "limits.rate_limit_enabled", "rate_limit.enabled")) is False:
        findings.append(_finding("GW-RATE-LIMIT-OFF", source, "gateway rate limiting is disabled"))
    if _bool(_lookup(record, "limits.rate_limit_per_route", "limits.rate_limit_per_client")) is False:
        findings.append(_finding("GW-RATE-LIMIT-PER-ROUTE-OFF", source, "rate limiting is not per route / client"))
    max_body = _number(_lookup(record, "limits.max_body_bytes", "limits.request_body_limit"))
    if max_body is None or max_body <= 0 or max_body > 10 * 1024 * 1024:
        findings.append(_finding("GW-MAX-BODY-UNBOUNDED", source, "max_body_bytes is missing, unbounded or above 10 MiB"))
    max_header = _number(_lookup(record, "limits.max_header_bytes", "limits.header_limit"))
    if max_header is None or max_header <= 0:
        findings.append(_finding("GW-MAX-HEADER-UNBOUNDED", source, "max_header_bytes is missing or unbounded"))
    conn_limit = _number(_lookup(record, "limits.connection_limit", "limits.max_connections"))
    if conn_limit is None or conn_limit <= 0:
        findings.append(_finding("GW-CONNECTION-LIMIT-UNBOUNDED", source, "connection limit is missing or unbounded"))

    trust_xff = _bool(_lookup(record, "headers.trust_x_forwarded_for", "headers.xff_enabled"))
    proxies = _items(_lookup(record, "headers.trusted_proxies", "headers.proxy_cidrs"))
    if trust_xff is True and (not proxies or any(item in WORLD_PROXIES for item in proxies)):
        findings.append(_finding("GW-XFF-TRUST-UNRESTRICTED", source, "X-Forwarded-For is trusted without a bounded trusted-proxy list"))
    if _bool(_lookup(record, "headers.strip_client_identity_headers", "headers.strip_identity_headers")) is False:
        findings.append(_finding("GW-IDENTITY-HEADER-INJECTION", source, "client-supplied identity headers are not stripped"))
    cors_wildcard = _bool(_lookup(record, "headers.cors_wildcard", "cors.wildcard")) is True
    cors_creds_wildcard = _bool(_lookup(record, "headers.cors_credentials_wildcard", "cors.credentials_wildcard")) is True
    if cors_wildcard:
        findings.append(_finding("GW-CORS-WILDCARD", source, "gateway CORS allows wildcard origins"))
    if cors_creds_wildcard or (cors_wildcard and _bool(_lookup(record, "headers.cors_allow_credentials", "cors.allow_credentials")) is True):
        findings.append(_finding("GW-CORS-CREDENTIALS-WILDCARD", source, "gateway CORS allows credentials with a wildcard origin"))

    jwt_verify = _bool(_lookup(record, "auth.jwt_verify", "auth.jwt_enabled"))
    if jwt_verify is True:
        if _bool(_lookup(record, "auth.jwt_audience_checked", "auth.verify_audience")) is False:
            findings.append(_finding("GW-JWT-AUDIENCE-UNCHECKED", source, "JWT audience is not validated"))
        if _bool(_lookup(record, "auth.jwt_issuer_checked", "auth.verify_issuer")) is False:
            findings.append(_finding("GW-JWT-ISSUER-UNCHECKED", source, "JWT issuer is not validated"))
        if _bool(_lookup(record, "auth.jwt_expiry_checked", "auth.verify_expiry")) is False:
            findings.append(_finding("GW-JWT-EXPIRY-UNCHECKED", source, "JWT expiry is not validated"))
        if _bool(_lookup(record, "auth.jwt_alg_confusion_protected", "auth.jwt_pinned_alg")) is False:
            findings.append(_finding("GW-JWT-ALG-UNSAFE", source, "JWT verification is not protected against alg confusion / none"))
    if _bool(_lookup(record, "auth.api_key_in_query", "auth.api_key_query_allowed")) is True:
        findings.append(_finding("GW-API-KEY-IN-QUERY", source, "API keys in the URL query string are accepted"))

    if _bool(_lookup(record, "upstream.tls_verify")) is False:
        findings.append(_finding("GW-UPSTREAM-TLS-VERIFY-OFF", source, "upstream.tls_verify=false"))
    if _bool(_lookup(record, "upstream.ssrf_allowlist", "upstream.target_allowlist")) is False:
        findings.append(_finding("GW-UPSTREAM-SSRF-ALLOWLIST-OFF", source, "upstream targets are not restricted by an allowlist"))
    if _bool(_lookup(record, "upstream.host_header_override", "upstream.client_host_override")) is True:
        findings.append(_finding("GW-UPSTREAM-HOST-OVERRIDE", source, "client-controlled Host header can override upstream host"))

    if any(
        _bool(_lookup(record, path)) is True
        for path in ("logging.log_authorization", "logging.log_cookies", "logging.log_body")
    ):
        findings.append(_finding("GW-LOGGING-SENSITIVE", source, "gateway logs authorization headers, cookies or request bodies"))
    if _bool(_lookup(record, "logging.access_log_enabled", "logging.access_log")) is False:
        findings.append(_finding("GW-ACCESS-LOG-OFF", source, "access logging is disabled"))
    if _bool(_lookup(record, "deployment.debug_endpoints", "deployment.pprof")) is True:
        findings.append(_finding("GW-DEBUG-ENDPOINTS", source, "debug / pprof / config dump endpoints are enabled"))
    if _bool(_lookup(record, "deployment.metrics_public", "deployment.admin_public")) is True:
        findings.append(_finding("GW-METRICS-PUBLIC", source, "metrics or admin endpoints are publicly reachable"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("GW-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
    return findings


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                candidate
                for candidate in path.rglob("*")
                if candidate.is_file()
                and candidate.suffix.lower() in SUPPORTED_SUFFIXES
                and not any(part in SKIP_DIRS for part in candidate.parts)
            )
            if not found:
                errors.append(f"{path}: no .json / .jsonl exports found")
            files.extend(found)
        elif path.is_file():
            files.append(path)
        else:
            errors.append(f"{path}: path does not exist")
    unique: list[Path] = []
    seen: set[Path] = set()
    for path in files:
        resolved = path.resolve()
        if resolved not in seen:
            seen.add(resolved)
            unique.append(path)
    return unique, errors


def scan_paths(paths: list[str]) -> tuple[list[str], int, list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    records_seen = 0
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        documents: list[object] = []
        if path.suffix.lower() == ".jsonl":
            for line_no, line in enumerate(text.splitlines(), start=1):
                if not line.strip():
                    continue
                try:
                    documents.append(json.loads(line))
                except json.JSONDecodeError as exc:
                    errors.append(f"{path}:{line_no}: cannot parse JSONL: {exc.msg}")
        else:
            try:
                documents.append(json.loads(text))
            except json.JSONDecodeError as exc:
                errors.append(f"{path}: cannot parse JSON: {exc.msg}")
                continue
        for document_index, document in enumerate(documents, start=1):
            records = _records_from_document(document)
            if records is None:
                label = str(path) if len(documents) == 1 else f"{path}#{document_index}"
                errors.append(f"{label}: no recognised API gateway posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported API gateway / WAF posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:40} {severity:6} {description}")
        return 0
    if not args.inputs:
        parser.error("at least one --input path is required")

    files, records_seen, findings, errors = scan_paths(args.inputs)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {
                        "files": len(files),
                        "records": records_seen,
                        "findings": len(findings),
                        "by_severity": counts,
                    },
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_api_gateway_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:40} {item.source}")
            print(f"       {item.message}")
        print(f"{len(findings)} candidate finding(s)")
    if errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
