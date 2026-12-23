#!/usr/bin/env python3
"""Offline heuristic checks for exported gRPC security posture and ``.proto`` files.

Accepted input is a local JSON / JSONL posture export or a local ``.proto`` file. A posture
record describes one gRPC server or service and accepts common flat or nested keys such as::

    {
      "service": "orders-grpc",
      "environment": "production",
      "transport": {
        "tls_enabled": true,
        "tls_min_version": "1.2",
        "plaintext_listener": false,
        "client_auth": "required",
        "client_ca_configured": true
      },
      "reflection": {"enabled": true, "requires_auth": true},
      "health": {"enabled": true, "public": false},
      "admin": {"enabled": false, "public": false},
      "auth": {
        "interceptor_enabled": true,
        "unary_interceptor": true,
        "stream_interceptor": true,
        "method_authorization": true,
        "anonymous_methods": []
      },
      "limits": {
        "max_receive_message_bytes": 4194304,
        "max_send_message_bytes": 4194304,
        "max_concurrent_streams": 100,
        "enforce_deadline": true,
        "min_keepalive_ping_ms": 300000,
        "permit_keepalive_without_stream": false,
        "rate_limit_enabled": true
      },
      "web": {
        "enabled": true,
        "cors_origins": ["https://app.example"],
        "cors_credentials": true
      },
      "errors": {"debug": false},
      "logging": {"audit_enabled": true}
    }

``.proto`` mode is heuristic only: it looks for auth-like custom options inside an ``rpc``
body and flags sensitive-looking service / method names with no such annotation. Real
authorization usually lives in server interceptors or external policy, so a proto-level
finding never proves a method is unauthenticated.

The checker only reads local files. It never opens a gRPC connection, sends a request,
invokes reflection / health / admin / channelz services, performs CORS or keepalive probes,
or modifies input.

Usage:
    python check_grpc_posture.py --input grpc-posture.json
    python check_grpc_posture.py --input ./exports --json --fail-on high
    python check_grpc_posture.py --input service.proto
    python check_grpc_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no recognised record.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
SUPPORTED_SUFFIXES = {".json", ".jsonl", ".proto"}

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "bounded", "restricted", "verified"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "optional", "anonymous", "open", "unrestricted"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
UNLIMITED_VALUES = {"0", "-1", "zero", "unlimited", "infinite", "infinity", "no-limit", "nolimit", "disabled", "off", "none", "null"}

WEAK_TLS_VERSIONS = {
    "ssl",
    "sslv2",
    "sslv3",
    "tls",
    "tls1",
    "tlsv1",
    "tls1.0",
    "tlsv1.0",
    "1.0",
    "tls1.1",
    "tlsv1.1",
    "1.1",
}
CLIENT_AUTH_NONE = {"none", "off", "disabled", "false", "no", "insecure", "plaintext"}
CLIENT_AUTH_OPTIONAL = {"optional", "request", "requested", "verify-if-given", "verify_if_given", "prefer"}
CLIENT_AUTH_REQUIRED = {"required", "require", "verify", "must", "true", "strict", "mtls"}

MIN_KEEPALIVE_PING_MS = 60000
MAX_REASONABLE_MESSAGE_BYTES = 64 * 1024 * 1024

AUTH_DIRECTIVE_RE = re.compile(
    r"\b(?:auth|authenticate|authenticated|authoriz(?:e|ed|ation)|permission|scope|role|policy|acl|jwt|bearer|oauth|rbac|abac|guard)\b",
    re.IGNORECASE,
)
SENSITIVE_RPC_RE = re.compile(
    r"(?:admin|debug|internal|impersonat|sudo|root|export|dump|raw|delete|drop|truncate|rotate|revoke|"
    r"grant|token|secret|password|permission|role|billing|payment|migrate|config)",
    re.IGNORECASE,
)

RECORD_KEYS = {
    "service",
    "server",
    "endpoint",
    "environment",
    "env",
    "transport",
    "tls",
    "tls_enabled",
    "reflection",
    "health",
    "admin",
    "auth",
    "authentication",
    "limits",
    "web",
    "errors",
    "logging",
}

RULES = {
    "GRPC-PLAINTEXT-TRANSPORT": (
        "high",
        "server transport is plaintext or has a plaintext listener",
    ),
    "GRPC-TLS-WEAK-VERSION": (
        "medium",
        "server allows TLS below 1.2",
    ),
    "GRPC-MTLS-DISABLED": (
        "medium",
        "client certificate authentication is explicitly disabled",
    ),
    "GRPC-CLIENT-CERT-OPTIONAL": (
        "low",
        "client certificates are optional rather than required",
    ),
    "GRPC-CLIENT-CA-MISSING": (
        "high",
        "client certificate authentication is required but no client CA is configured",
    ),
    "GRPC-REFLECTION-UNAUTHENTICATED": (
        "medium",
        "server reflection is enabled without authentication",
    ),
    "GRPC-HEALTH-PUBLIC": (
        "low",
        "health service is exposed publicly",
    ),
    "GRPC-ADMIN-EXPOSED": (
        "high",
        "admin / channelz / debug service is exposed or unauthenticated",
    ),
    "GRPC-AUTH-DISABLED": (
        "high",
        "authentication interceptor is disabled",
    ),
    "GRPC-STREAM-AUTH-MISSING": (
        "medium",
        "streaming RPCs do not have an authentication interceptor",
    ),
    "GRPC-METHOD-AUTHZ-MISSING": (
        "medium",
        "method-level authorization is disabled",
    ),
    "GRPC-ANONYMOUS-METHODS": (
        "medium",
        "one or more methods are explicitly allowed without authentication",
    ),
    "GRPC-DEADLINE-UNENFORCED": (
        "medium",
        "server does not enforce request deadlines",
    ),
    "GRPC-MESSAGE-SIZE-UNBOUNDED": (
        "medium",
        "gRPC message size limit is missing, unlimited or unreasonably large",
    ),
    "GRPC-CONCURRENCY-UNBOUNDED": (
        "medium",
        "maximum concurrent streams is missing or unlimited",
    ),
    "GRPC-KEEPALIVE-AGGRESSIVE": (
        "low",
        "keepalive enforcement allows very aggressive pings or pings without streams",
    ),
    "GRPC-RATE-LIMIT-DISABLED": (
        "medium",
        "gRPC request rate limiting is explicitly disabled",
    ),
    "GRPC-WEB-CORS-WILDCARD-CREDENTIALS": (
        "high",
        "grpc-web allows wildcard CORS origin together with credentials",
    ),
    "GRPC-ERROR-DEBUG-PRODUCTION": (
        "medium",
        "production errors expose debug output or stack traces",
    ),
    "GRPC-AUDIT-LOG-DISABLED": (
        "low",
        "audit logging for RPC calls is disabled",
    ),
    "GRPC-PROTO-AUTH-UNANNOTATED": (
        "info",
        "proto service methods have no recognised auth-like option (heuristic only)",
    ),
    "GRPC-PROTO-SENSITIVE-RPC": (
        "info",
        "sensitive-looking proto RPC has no recognised auth-like option (heuristic only)",
    ),
    "GRPC-INCOMPLETE-POSTURE": (
        "info",
        "one or more core gRPC posture fields are missing or unknown",
    ),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _norm_key(key: object) -> str:
    return re.sub(r"[^a-z0-9]+", "_", str(key).strip().lower()).strip("_")


def _get(mapping: object, key: str):
    if not isinstance(mapping, dict):
        return None
    target = _norm_key(key)
    for candidate, value in mapping.items():
        if _norm_key(candidate) == target:
            return value
    return None


def _path(mapping: object, *keys: str):
    current = mapping
    for key in keys:
        current = _get(current, key)
        if current is None:
            return None
    return current


def _first(record: dict, *candidates: object):
    for candidate in candidates:
        if isinstance(candidate, str):
            value = _get(record, candidate)
        elif isinstance(candidate, (tuple, list)):
            if not candidate:
                continue
            value = _path(record, *(str(part) for part in candidate))
        else:
            continue
        if value is not None:
            return value
    return None


def _text(value: object) -> str:
    return "" if value is None else str(value).strip()


def _token(value: object) -> str:
    return re.sub(r"[\s_]+", "-", _text(value).lower()).strip("-")


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if value == 1:
            return True
        if value == 0:
            return False
        return None
    token = _token(value)
    if token in UNKNOWN_VALUES:
        return None
    if token in TRUE_VALUES:
        return True
    if token in FALSE_VALUES:
        return False
    return None


def _first_bool(record: dict, *candidates: object) -> bool | None:
    for candidate in candidates:
        flag = _bool(_first(record, candidate))
        if flag is not None:
            return flag
    return None


def _items(value: object) -> list[str]:
    if value is None:
        return []
    if isinstance(value, (list, tuple, set)):
        return [text for item in value if (text := _text(item))]
    if isinstance(value, dict):
        return [text for key, flag in value.items() if _bool(flag) is not False and (text := _text(key))]
    text = _text(value)
    if not text or text.lower() in UNKNOWN_VALUES:
        return []
    return [item.strip() for item in re.split(r"[,\n]+", text) if item.strip()]


def _number(value: object) -> float | None:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, (int, float)):
        return float(value)
    text = _text(value).lower().replace("_", "").strip()
    factor = 1.0
    for suffix, multiplier in (("gib", 1024 ** 3), ("mib", 1024 ** 2), ("kib", 1024), ("gb", 10 ** 9), ("mb", 10 ** 6), ("kb", 10 ** 3)):
        if text.endswith(suffix):
            factor = multiplier
            text = text[: -len(suffix)].strip()
            break
    if not text or text in UNKNOWN_VALUES:
        return None
    try:
        return float(text) * factor
    except ValueError:
        return None


def _limit_state(value: object) -> str | None:
    if value is None:
        return None
    if isinstance(value, bool):
        return "unbounded" if value is False else None
    token = _token(value)
    if token in UNLIMITED_VALUES:
        return "unbounded"
    number = _number(value)
    if number is None:
        return None
    return "bounded" if number > 0 else "unbounded"


def _first_limit(record: dict, *candidates: object) -> str | None:
    for candidate in candidates:
        state = _limit_state(_first(record, candidate))
        if state is not None:
            return state
    return None


def _size_state(value: object) -> str | None:
    state = _limit_state(value)
    if state != "bounded":
        return state
    number = _number(value)
    if number is not None and number > MAX_REASONABLE_MESSAGE_BYTES:
        return "unbounded"
    return "bounded"


def _is_production(record: dict) -> bool:
    token = _token(_first(record, "environment", "env", ("metadata", "environment"), ("deployment", "environment")))
    return token in PRODUCTION_VALUES or token.startswith("prod-") or token.startswith("production-")


def _is_wildcard_origin(origin: str) -> bool:
    text = origin.strip().lower()
    return text in {"*", "<all_urls>", "*://*/*"} or text.startswith("*://") or text in {"http://*", "https://*"}


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if not isinstance(document, dict):
        return None
    for key in ("services", "servers", "endpoints", "instances"):
        value = _get(document, key)
        if isinstance(value, list):
            records = [item for item in value if isinstance(item, dict)]
            return records or None
    if any(_get(document, key) is not None for key in RECORD_KEYS):
        return [document]
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    missing: list[str] = []
    production = _is_production(record)

    def add(rule: str, message: str) -> None:
        findings.append(Finding(rule, RULES[rule][0], source, message))

    tls_enabled = _first_bool(record, ("transport", "tls_enabled"), ("transport", "tls"), "tls_enabled", "tls")
    plaintext_listener = _first_bool(record, ("transport", "plaintext_listener"), "plaintext_listener")
    if tls_enabled is None:
        missing.append("transport.tls_enabled")
    elif not tls_enabled:
        add("GRPC-PLAINTEXT-TRANSPORT", "TLS is not enabled for the gRPC server")
    if plaintext_listener:
        add("GRPC-PLAINTEXT-TRANSPORT", "a plaintext listener is exposed")

    if tls_enabled:
        min_version = _text(_first(record, ("transport", "tls_min_version"), ("transport", "min_tls_version"), "tls_min_version"))
        normalized = re.sub(r"[\s_-]", "", min_version.lower())
        if normalized in {re.sub(r"[\s_-]", "", item) for item in WEAK_TLS_VERSIONS}:
            add("GRPC-TLS-WEAK-VERSION", f"minimum TLS version allows {min_version}")

    client_auth_value = _first(record, ("transport", "client_auth"), "client_auth", ("transport", "mtls"), "mtls")
    client_auth_token = _token(client_auth_value)
    mtls_flag = _first_bool(record, ("transport", "mtls"), "mtls")
    if client_auth_token in CLIENT_AUTH_NONE or mtls_flag is False:
        add("GRPC-MTLS-DISABLED", "client certificate authentication is disabled")
    elif client_auth_token in CLIENT_AUTH_OPTIONAL:
        add("GRPC-CLIENT-CERT-OPTIONAL", "client certificates are requested but not required")
    client_auth_required = client_auth_token in CLIENT_AUTH_REQUIRED or mtls_flag is True
    client_ca = _first_bool(record, ("transport", "client_ca_configured"), "client_ca_configured")
    if client_auth_required and client_ca is False:
        add("GRPC-CLIENT-CA-MISSING", "client certs are required but no client CA is configured")

    reflection_enabled = _first_bool(record, ("reflection", "enabled"), "reflection_enabled", "reflection")
    if reflection_enabled:
        reflection_auth = _first_bool(record, ("reflection", "requires_auth"), "reflection_requires_auth")
        if reflection_auth is not True:
            add("GRPC-REFLECTION-UNAUTHENTICATED", "server reflection is enabled without an explicit auth requirement")

    health_enabled = _first_bool(record, ("health", "enabled"), "health_enabled")
    health_public = _first_bool(record, ("health", "public"), "health_public")
    if health_enabled and health_public:
        add("GRPC-HEALTH-PUBLIC", "health service is public")

    admin_enabled = _first_bool(
        record,
        ("admin", "enabled"),
        "admin_enabled",
        "channelz_enabled",
        ("admin", "channelz"),
    )
    admin_public = _first_bool(record, ("admin", "public"), "admin_public", "channelz_public")
    admin_auth = _first_bool(record, ("admin", "requires_auth"), "admin_requires_auth")
    if admin_public or (admin_enabled and admin_auth is False):
        add("GRPC-ADMIN-EXPOSED", "admin / channelz / debug service is exposed or unauthenticated")

    auth_enabled = _first_bool(
        record,
        ("auth", "interceptor_enabled"),
        ("auth", "enabled"),
        ("authentication", "interceptor_enabled"),
        "auth_enabled",
        "authentication_enabled",
    )
    unary = _first_bool(record, ("auth", "unary_interceptor"), "unary_interceptor")
    stream = _first_bool(record, ("auth", "stream_interceptor"), "stream_interceptor")
    if auth_enabled is None and unary is None:
        missing.append("auth.interceptor_enabled")
    if auth_enabled is False or unary is False:
        add("GRPC-AUTH-DISABLED", "authentication interceptor is disabled")
    if (auth_enabled is True or unary is True) and stream is False:
        add("GRPC-STREAM-AUTH-MISSING", "stream interceptor is disabled while unary auth is enabled")

    method_authz = _first_bool(record, ("auth", "method_authorization"), "method_authorization", "authz_enabled")
    if method_authz is None:
        if auth_enabled is not False and unary is not False:
            missing.append("auth.method_authorization")
    elif not method_authz:
        add("GRPC-METHOD-AUTHZ-MISSING", "method-level authorization is disabled")

    anonymous = _items(_first(record, ("auth", "anonymous_methods"), "anonymous_methods"))
    if anonymous:
        add("GRPC-ANONYMOUS-METHODS", "explicitly anonymous methods: " + ", ".join(anonymous))

    enforce_deadline = _first_bool(record, ("limits", "enforce_deadline"), "enforce_deadline")
    if enforce_deadline is None:
        missing.append("limits.enforce_deadline")
    elif not enforce_deadline:
        add("GRPC-DEADLINE-UNENFORCED", "server does not enforce deadlines")

    receive_state = _size_state(_first(record, ("limits", "max_receive_message_bytes"), "max_receive_message_bytes", "max_message_bytes"))
    send_state = _size_state(_first(record, ("limits", "max_send_message_bytes"), "max_send_message_bytes", "max_message_bytes"))
    if receive_state is None:
        missing.append("limits.max_receive_message_bytes")
    if send_state is None:
        missing.append("limits.max_send_message_bytes")
    if receive_state == "unbounded" or send_state == "unbounded":
        add("GRPC-MESSAGE-SIZE-UNBOUNDED", "message size limit is unlimited or unreasonably large")

    concurrency_state = _first_limit(
        record, ("limits", "max_concurrent_streams"), "max_concurrent_streams", "max_concurrent_rpcs"
    )
    if concurrency_state is None:
        missing.append("limits.max_concurrent_streams")
    elif concurrency_state == "unbounded":
        add("GRPC-CONCURRENCY-UNBOUNDED", "maximum concurrent streams is unlimited")

    min_ping = _number(_first(record, ("limits", "min_keepalive_ping_ms"), "min_keepalive_ping_ms"))
    permit_keepalive = _first_bool(
        record, ("limits", "permit_keepalive_without_stream"), "permit_keepalive_without_stream"
    )
    if (min_ping is not None and min_ping < MIN_KEEPALIVE_PING_MS) or permit_keepalive:
        add("GRPC-KEEPALIVE-AGGRESSIVE", "keepalive policy allows very aggressive pings or pings without streams")

    rate_limit = _first_bool(record, ("limits", "rate_limit_enabled"), "rate_limit_enabled")
    if rate_limit is None:
        missing.append("limits.rate_limit_enabled")
    elif not rate_limit:
        add("GRPC-RATE-LIMIT-DISABLED", "gRPC rate limiting is disabled")

    cors_origins = _items(_first(record, ("web", "cors_origins"), "cors_origins"))
    cors_credentials = _first_bool(record, ("web", "cors_credentials"), "cors_credentials")
    if cors_credentials and any(_is_wildcard_origin(origin) for origin in cors_origins):
        add("GRPC-WEB-CORS-WILDCARD-CREDENTIALS", "wildcard CORS origin is combined with credentials")

    if production and _first_bool(record, ("errors", "debug"), ("errors", "stacktraces"), "debug_errors", "error_debug"):
        add("GRPC-ERROR-DEBUG-PRODUCTION", "production error responses expose debug output")

    audit = _first_bool(record, ("logging", "audit_enabled"), "audit_log_enabled", ("observability", "audit_log_enabled"))
    if audit is None:
        missing.append("logging.audit_enabled")
    elif not audit:
        add("GRPC-AUDIT-LOG-DISABLED", "RPC audit logging is disabled")

    if missing:
        add("GRPC-INCOMPLETE-POSTURE", "missing or unknown core fields: " + ", ".join(sorted(set(missing))))
    return findings


def _strip_proto_comments(text: str) -> str:
    without_block = re.sub(r"/\*.*?\*/", "", text, flags=re.DOTALL)
    return re.sub(r"//[^\n]*", "", without_block)


def _matching_brace(text: str, opening: int) -> int | None:
    if opening < 0 or opening >= len(text) or text[opening] != "{":
        return None
    depth = 0
    for index in range(opening, len(text)):
        char = text[index]
        if char == "{":
            depth += 1
        elif char == "}":
            depth -= 1
            if depth == 0:
                return index
    return None


def _proto_services(clean: str) -> list[tuple[str, str]]:
    services: list[tuple[str, str]] = []
    for match in re.finditer(r"\bservice\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{", clean):
        opening = clean.find("{", match.start())
        closing = _matching_brace(clean, opening)
        if closing is None:
            continue
        services.append((match.group(1), clean[opening + 1 : closing]))
    return services


def _proto_rpcs(body: str) -> list[tuple[str, str]]:
    rpcs: list[tuple[str, str]] = []
    for match in re.finditer(r"\brpc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\([^)]*\)\s*returns\s*\([^)]*\)", body):
        cursor = match.end()
        remainder = body[cursor:]
        stripped = remainder.lstrip()
        offset = cursor + (len(remainder) - len(stripped))
        rpc_body = ""
        if offset < len(body) and body[offset] == "{":
            closing = _matching_brace(body, offset)
            if closing is not None:
                rpc_body = body[offset + 1 : closing]
        rpcs.append((match.group(1), rpc_body))
    return rpcs


def analyse_proto(text: str, source: str) -> list[Finding]:
    findings: list[Finding] = []
    clean = _strip_proto_comments(text)
    services = _proto_services(clean)
    if not services:
        findings.append(
            Finding("GRPC-PROTO-AUTH-UNANNOTATED", "info", source, "no service block with rpc methods was recognised")
        )
        return findings
    for service_name, body in services:
        unannotated: list[str] = []
        for rpc_name, rpc_body in _proto_rpcs(body):
            annotated = bool(AUTH_DIRECTIVE_RE.search(rpc_body))
            if not annotated:
                unannotated.append(rpc_name)
                if SENSITIVE_RPC_RE.search(service_name) or SENSITIVE_RPC_RE.search(rpc_name):
                    findings.append(
                        Finding(
                            "GRPC-PROTO-SENSITIVE-RPC",
                            "info",
                            source,
                            f"sensitive-looking RPC {service_name}/{rpc_name} has no recognised auth-like option "
                            "(authorization may live in interceptors)",
                        )
                    )
        if unannotated:
            findings.append(
                Finding(
                    "GRPC-PROTO-AUTH-UNANNOTATED",
                    "info",
                    source,
                    f"service {service_name} methods without recognised auth-like options: " + ", ".join(unannotated),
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
                errors.append(f"{path}: no .json / .jsonl / .proto files found")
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
        if path.suffix.lower() == ".proto":
            if not text.strip():
                errors.append(f"{path}: empty proto file")
                continue
            records_seen += 1
            findings.extend(analyse_proto(text, str(path)))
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
                errors.append(f"{label}: no recognised gRPC posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported gRPC security posture and proto files.")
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
        print(f"check_grpc_posture: {len(files)} file(s), {records_seen} record(s)")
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
