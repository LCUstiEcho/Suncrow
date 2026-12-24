#!/usr/bin/env python3
"""Offline heuristic checks for exported WebSocket / realtime endpoint posture.

Accepted input is a local JSON / JSONL posture export. A record describes one realtime
service or endpoint and is intentionally vendor-neutral::

    {
      "service": "notifications-ws",
      "environment": "production",
      "transport": {
        "tls_required": true,
        "allow_plaintext_ws": false,
        "scheme": "wss",
        "origin_check": true,
        "allowed_origins": ["https://app.example"],
        "cookie_auth": true,
        "csrf_protection": true,
        "token_in_query_string": false
      },
      "auth": {
        "handshake_auth_required": true,
        "anonymous_allowed": false,
        "auth_on_each_message": true,
        "token_expiry_enforced": true,
        "reauth_on_role_change": true,
        "revocation_check": true
      },
      "authorization": {
        "channel_level": true,
        "object_level": true,
        "multi_tenant": true,
        "tenant_scoped": true,
        "broadcast_filtered": true,
        "wildcard_subscriptions": false
      },
      "limits": {
        "max_connections_per_user": 5,
        "max_subscriptions_per_connection": 50,
        "max_message_bytes": 65536,
        "messages_per_second": 20,
        "heartbeat_timeout_seconds": 30,
        "idle_timeout_seconds": 120,
        "backpressure_limit": 1000,
        "compression_enabled": false
      },
      "messaging": {
        "message_type_allowlist": true,
        "schema_validation": true,
        "deserialization_safe": true,
        "serialization_format": "json"
      },
      "errors": {"debug": false, "stacktraces": false},
      "observability": {"audit_logging": true, "log_payloads": false},
      "deployment": {"dev_endpoints_in_production": false},
      "proxy": {"edge_rate_limit_enabled": true}
    }

The script only parses local exports. It never opens a WebSocket connection, sends a
handshake, subscribes to channels, publishes messages, probes rate limits or backpressure,
opens SSE streams, or modifies input. Findings are heuristic candidates for a human
reviewer who also reads the server code and gateway configuration.

Usage:
    python check_websocket_posture.py --input ws-posture.json
    python check_websocket_posture.py --input ./exports --json --fail-on high
    python check_websocket_posture.py --list-rules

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

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "safe", "strict"}
FALSE_VALUES = {
    "0",
    "false",
    "no",
    "off",
    "disabled",
    "none",
    "anonymous",
    "public",
    "open",
    "insecure",
    "unsafe",
}
UNLIMITED_VALUES = {
    "0",
    "zero",
    "unlimited",
    "infinite",
    "infinity",
    "no-limit",
    "nolimit",
    "without-limit",
    "disabled",
    "off",
    "none",
    "null",
}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
UNSAFE_FORMATS = {"pickle", "java", "native", "php", "marshal", "yaml-unsafe", "binary-formatter"}

WRAPPER_KEYS = (
    "records",
    "services",
    "endpoints",
    "websockets",
    "realtime_services",
    "apis",
    "instances",
)
RECORD_HINTS = {
    "service",
    "name",
    "endpoint",
    "environment",
    "transport",
    "auth",
    "authorization",
    "limits",
    "messaging",
    "errors",
    "observability",
    "deployment",
    "proxy",
}

RULES = {
    "WS-PLAINTEXT-TRANSPORT": (
        "high",
        "WebSocket transport is plaintext, allows ws:// or does not require TLS",
    ),
    "WS-ORIGIN-CHECK-DISABLED": (
        "high",
        "WebSocket handshake Origin validation is explicitly disabled",
    ),
    "WS-ORIGIN-WILDCARD": (
        "medium",
        "allowed origins contain a wildcard or overly broad pattern",
    ),
    "WS-CSRF-PROTECTION-MISSING": (
        "high",
        "cookie-authenticated WebSocket handshake has no CSRF / Origin protection",
    ),
    "WS-TOKEN-IN-QUERY": (
        "medium",
        "authentication token is accepted in the WebSocket URL query string",
    ),
    "WS-HANDSHAKE-AUTH-MISSING": (
        "high",
        "WebSocket handshake does not require authentication",
    ),
    "WS-ANONYMOUS-ACCESS": (
        "high",
        "anonymous WebSocket connections are explicitly allowed",
    ),
    "WS-MESSAGE-AUTH-MISSING": (
        "high",
        "authorization is not re-checked on each client message",
    ),
    "WS-TOKEN-EXPIRY-UNENFORCED": (
        "medium",
        "token expiry is not enforced on an established connection",
    ),
    "WS-ROLE-CHANGE-NOT-REVALIDATED": (
        "low",
        "role or permission changes do not trigger re-authorization",
    ),
    "WS-REVOCATION-NOT-CHECKED": (
        "medium",
        "token or session revocation is not checked while the connection is open",
    ),
    "WS-CHANNEL-AUTHZ-MISSING": (
        "high",
        "channel / topic level authorization is explicitly disabled",
    ),
    "WS-OBJECT-AUTHZ-MISSING": (
        "high",
        "per-object authorization is explicitly disabled",
    ),
    "WS-TENANT-ISOLATION-MISSING": (
        "high",
        "multi-tenant realtime service is not explicitly tenant-scoped",
    ),
    "WS-BROADCAST-UNFILTERED": (
        "high",
        "server broadcasts events without per-subscriber authorization filtering",
    ),
    "WS-WILDCARD-SUBSCRIPTION": (
        "medium",
        "clients can subscribe to wildcard or arbitrary channels",
    ),
    "WS-CONNECTION-UNBOUNDED": (
        "low",
        "concurrent connections per principal are not bounded",
    ),
    "WS-SUBSCRIPTION-UNBOUNDED": (
        "low",
        "subscriptions per connection are not bounded",
    ),
    "WS-MESSAGE-SIZE-UNBOUNDED": (
        "medium",
        "maximum message or frame size is missing, zero or unlimited",
    ),
    "WS-RATE-LIMIT-DISABLED": (
        "medium",
        "per-connection message rate limiting is missing, zero or unlimited",
    ),
    "WS-IDLE-TIMEOUT-MISSING": (
        "low",
        "neither heartbeat nor idle timeout is configured",
    ),
    "WS-BACKPRESSURE-UNBOUNDED": (
        "low",
        "outbound queue or backpressure limit is missing, zero or unlimited",
    ),
    "WS-COMPRESSION-ENABLED": (
        "low",
        "message compression is enabled and needs side-channel review",
    ),
    "WS-MESSAGE-TYPE-UNVALIDATED": (
        "medium",
        "incoming message type or schema allowlist is not enforced",
    ),
    "WS-UNSAFE-DESERIALIZATION": (
        "high",
        "server deserializes untrusted message payloads with an unsafe format",
    ),
    "WS-ERROR-DEBUG-PRODUCTION": (
        "medium",
        "production errors expose stack traces or debug details",
    ),
    "WS-AUDIT-LOGGING-DISABLED": (
        "low",
        "audit logging for connections and sensitive events is disabled",
    ),
    "WS-PAYLOAD-LOGGING": (
        "medium",
        "message payloads or tokens are logged",
    ),
    "WS-DEV-ENDPOINT-PRODUCTION": (
        "medium",
        "development, debug or test realtime endpoints are enabled in production",
    ),
    "WS-EDGE-RATE-LIMIT-OFF": (
        "low",
        "edge or proxy rate limiting for the upgrade path is disabled",
    ),
    "WS-INCOMPLETE-POSTURE": (
        "info",
        "one or more core WebSocket posture fields are missing or unknown",
    ),
}

REQUIRED_CORE = (
    ("transport.tls", ("transport.tls_required", "transport.allow_plaintext_ws", "transport.scheme")),
    ("transport.origin", ("transport.origin_check", "transport.allowed_origins")),
    ("auth.handshake", ("auth.handshake_auth_required",)),
    ("auth.per_message", ("auth.auth_on_each_message",)),
    ("authorization.channel", ("authorization.channel_level",)),
    ("limits.max_message_bytes", ("limits.max_message_bytes",)),
    ("limits.rate", ("limits.messages_per_second",)),
)

LIMITED_FIELDS = (
    (
        "WS-CONNECTION-UNBOUNDED",
        ("limits.max_connections_per_user", "limits.max_connections"),
        "max connections per user",
    ),
    (
        "WS-SUBSCRIPTION-UNBOUNDED",
        ("limits.max_subscriptions_per_connection", "limits.max_subscriptions"),
        "max subscriptions per connection",
    ),
    ("WS-MESSAGE-SIZE-UNBOUNDED", ("limits.max_message_bytes", "limits.max_frame_size"), "max message size"),
    ("WS-RATE-LIMIT-DISABLED", ("limits.messages_per_second", "limits.message_rate_limit"), "message rate limit"),
    ("WS-BACKPRESSURE-UNBOUNDED", ("limits.backpressure_limit", "limits.max_queue_size"), "backpressure limit"),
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
        if low in TRUE_VALUES:
            return True
        if low in FALSE_VALUES:
            return False
    return None


def _text(value: object) -> str:
    return "" if value is MISSING or value is None else str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    return False


def _limit_unbounded(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, bool):
        return not value
    if isinstance(value, (int, float)):
        return value <= 0
    if isinstance(value, str):
        low = value.strip().lower()
        if low in UNLIMITED_VALUES:
            return True
        try:
            return float(low) <= 0
        except ValueError:
            return False
    return False


def _has_wildcard(value: object) -> bool:
    if isinstance(value, str):
        return "*" in value
    if isinstance(value, (list, tuple)):
        return any("*" in str(item) for item in value)
    return False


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

    tls_required = _bool(_lookup(record, "transport.tls_required"))
    allow_plain = _bool(_lookup(record, "transport.allow_plaintext_ws"))
    scheme = _text(_lookup(record, "transport.scheme", "transport.url_scheme")).lower()
    if tls_required is False or allow_plain is True or scheme in {"ws", "ws://"}:
        findings.append(
            _finding(
                "WS-PLAINTEXT-TRANSPORT",
                source,
                "transport allows plaintext WebSocket (tls_required=false, allow_plaintext_ws=true or ws:// scheme)",
            )
        )

    origin_check = _bool(_lookup(record, "transport.origin_check", "transport.validate_origin"))
    if origin_check is False:
        findings.append(
            _finding("WS-ORIGIN-CHECK-DISABLED", source, "transport.origin_check is explicitly disabled")
        )
    origins = _lookup(record, "transport.allowed_origins", "transport.origins")
    if origins is not MISSING and _has_wildcard(origins):
        findings.append(
            _finding("WS-ORIGIN-WILDCARD", source, f"allowed origins contain a wildcard: {origins!r}")
        )
    cookie_auth = _bool(_lookup(record, "transport.cookie_auth", "transport.cookies"))
    csrf = _bool(_lookup(record, "transport.csrf_protection", "transport.csrf"))
    if cookie_auth is True and csrf is False:
        findings.append(
            _finding(
                "WS-CSRF-PROTECTION-MISSING",
                source,
                "cookie-authenticated handshake has csrf_protection=false (cross-site WebSocket hijacking risk)",
            )
        )
    if _bool(_lookup(record, "transport.token_in_query_string", "transport.token_in_query")) is True:
        findings.append(
            _finding(
                "WS-TOKEN-IN-QUERY",
                source,
                "token_in_query_string=true; tokens in URLs leak to logs, proxies and browser history",
            )
        )

    if _bool(_lookup(record, "auth.handshake_auth_required", "auth.require_auth")) is False:
        findings.append(
            _finding("WS-HANDSHAKE-AUTH-MISSING", source, "handshake authentication is explicitly disabled")
        )
    if _bool(_lookup(record, "auth.anonymous_allowed", "auth.allow_anonymous")) is True:
        findings.append(
            _finding("WS-ANONYMOUS-ACCESS", source, "anonymous connections are explicitly allowed")
        )
    if _bool(_lookup(record, "auth.auth_on_each_message", "auth.authorize_each_message")) is False:
        findings.append(
            _finding(
                "WS-MESSAGE-AUTH-MISSING",
                source,
                "authorization is only performed at handshake; auth_on_each_message=false",
            )
        )
    if _bool(_lookup(record, "auth.token_expiry_enforced", "auth.enforce_token_expiry")) is False:
        findings.append(
            _finding("WS-TOKEN-EXPIRY-UNENFORCED", source, "token expiry is not enforced on open connections")
        )
    if _bool(_lookup(record, "auth.reauth_on_role_change", "auth.role_change_revalidation")) is False:
        findings.append(
            _finding(
                "WS-ROLE-CHANGE-NOT-REVALIDATED",
                source,
                "role or permission changes do not re-authorize open connections",
            )
        )
    if _bool(_lookup(record, "auth.revocation_check", "auth.revocation_enforced")) is False:
        findings.append(
            _finding("WS-REVOCATION-NOT-CHECKED", source, "token / session revocation is not checked")
        )

    if _bool(_lookup(record, "authorization.channel_level", "authorization.channel_authz")) is False:
        findings.append(
            _finding("WS-CHANNEL-AUTHZ-MISSING", source, "channel-level authorization is explicitly disabled")
        )
    if _bool(_lookup(record, "authorization.object_level", "authorization.object_authz")) is False:
        findings.append(
            _finding("WS-OBJECT-AUTHZ-MISSING", source, "per-object authorization is explicitly disabled")
        )
    multi_tenant = _bool(_lookup(record, "authorization.multi_tenant"))
    tenant_scoped = _bool(_lookup(record, "authorization.tenant_scoped"))
    if multi_tenant is True and tenant_scoped is not True:
        findings.append(
            _finding(
                "WS-TENANT-ISOLATION-MISSING",
                source,
                "multi-tenant realtime service is not explicitly tenant-scoped",
            )
        )
    if _bool(_lookup(record, "authorization.broadcast_filtered", "authorization.filter_broadcasts")) is False:
        findings.append(
            _finding(
                "WS-BROADCAST-UNFILTERED",
                source,
                "server broadcasts events without per-subscriber filtering",
            )
        )
    if _bool(_lookup(record, "authorization.wildcard_subscriptions", "authorization.allow_wildcards")) is True:
        findings.append(
            _finding("WS-WILDCARD-SUBSCRIPTION", source, "clients may subscribe to wildcard channels")
        )

    for rule, paths, label in LIMITED_FIELDS:
        value = _lookup(record, *paths)
        if value is not MISSING and _limit_unbounded(value):
            findings.append(_finding(rule, source, f"{label} is zero, disabled or unlimited ({value!r})"))

    heartbeat = _lookup(record, "limits.heartbeat_timeout_seconds", "limits.heartbeat_seconds")
    idle = _lookup(record, "limits.idle_timeout_seconds", "limits.idle_seconds")
    if (heartbeat is not MISSING or idle is not MISSING) and _limit_unbounded(heartbeat) and _limit_unbounded(idle):
        findings.append(
            _finding("WS-IDLE-TIMEOUT-MISSING", source, "neither heartbeat nor idle timeout is bounded")
        )

    compression = _lookup(record, "limits.compression_enabled", "transport.compression")
    if _bool(compression) is True or (
        isinstance(compression, str) and compression.strip().lower() in {"permessage-deflate", "deflate", "gzip"}
    ):
        findings.append(
            _finding(
                "WS-COMPRESSION-ENABLED",
                source,
                f"message compression is enabled ({compression!r}); review compression side channels",
            )
        )

    allowlist = _bool(_lookup(record, "messaging.message_type_allowlist", "messaging.type_allowlist"))
    schema_validation = _bool(_lookup(record, "messaging.schema_validation"))
    if allowlist is False or schema_validation is False:
        findings.append(
            _finding(
                "WS-MESSAGE-TYPE-UNVALIDATED",
                source,
                "incoming message types are not validated against an allowlist / schema",
            )
        )
    deserialization_safe = _bool(_lookup(record, "messaging.deserialization_safe", "messaging.safe_deserialization"))
    serialization = _text(_lookup(record, "messaging.serialization_format", "messaging.format")).lower()
    if deserialization_safe is False or serialization in UNSAFE_FORMATS:
        findings.append(
            _finding(
                "WS-UNSAFE-DESERIALIZATION",
                source,
                f"unsafe message deserialization (format={serialization or 'unknown'}, safe={deserialization_safe})",
            )
        )

    if production and (
        _bool(_lookup(record, "errors.debug", "errors.debug_enabled")) is True
        or _bool(_lookup(record, "errors.stacktraces", "errors.include_stacktraces")) is True
    ):
        findings.append(
            _finding("WS-ERROR-DEBUG-PRODUCTION", source, "production errors include debug output or stack traces")
        )
    if _bool(_lookup(record, "observability.audit_logging", "audit.logging", "logging.audit")) is False:
        findings.append(
            _finding("WS-AUDIT-LOGGING-DISABLED", source, "connection / sensitive event audit logging is disabled")
        )
    if _bool(_lookup(record, "observability.log_payloads", "logging.payloads", "logging.log_payloads")) is True:
        findings.append(
            _finding("WS-PAYLOAD-LOGGING", source, "message payloads or tokens are written to logs")
        )
    if production and _bool(
        _lookup(
            record,
            "deployment.dev_endpoints_in_production",
            "deployment.dev_endpoints_enabled",
            "deployment.debug_endpoint_enabled",
        )
    ) is True:
        findings.append(
            _finding("WS-DEV-ENDPOINT-PRODUCTION", source, "development or debug realtime endpoints are enabled in production")
        )
    if _bool(_lookup(record, "proxy.edge_rate_limit_enabled", "proxy.rate_limit_enabled")) is False:
        findings.append(
            _finding("WS-EDGE-RATE-LIMIT-OFF", source, "edge / proxy rate limiting for the upgrade path is disabled")
        )

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(
            _finding(
                "WS-INCOMPLETE-POSTURE",
                source,
                "missing or unknown core posture field(s): " + ", ".join(missing),
            )
        )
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
                errors.append(f"{label}: no recognised WebSocket posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported WebSocket / realtime posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:36} {severity:6} {description}")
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
        print(f"check_websocket_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:36} {item.source}")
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
