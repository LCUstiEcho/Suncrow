#!/usr/bin/env python3
"""Offline heuristic checks for exported message-broker security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one broker
cluster or broker; the schema is vendor-neutral (Kafka, RabbitMQ, Pulsar, NATS and managed
equivalents) and accepts common flat or nested keys such as::

    {
      "broker": "orders-kafka",
      "product": "kafka",
      "environment": "production",
      "transport": {
        "tls_enabled": true,
        "tls_min_version": "1.2",
        "client_auth": "required",
        "client_ca_configured": true,
        "plaintext_listener": false,
        "sasl_plaintext": false,
        "sasl_mechanisms": ["SCRAM-SHA-512"]
      },
      "authentication": {
        "enabled": true,
        "anonymous": false,
        "guest_enabled": false,
        "default_credentials": false,
        "default_credentials_changed": true
      },
      "authorization": {
        "acl_enabled": true,
        "allow_everyone_if_no_acl_found": false,
        "wildcard_admin": false,
        "principal_least_privilege": true
      },
      "management": {
        "enabled": true,
        "public": false,
        "default_credentials": false
      },
      "admin_api_public": false,
      "inter_broker_plaintext": false,
      "auto_create_topics": false,
      "delete_topic_enable": false,
      "audit_log_enabled": true,
      "message_max_bytes": 1048576,
      "retention_hours": 168,
      "multi_tenant": {"enabled": true, "tenant_isolation": true},
      "plugins": {"untrusted": false, "plugin_dir_writable": false}
    }

The checker only reads local exports. It never connects to a broker, authenticates,
produces or consumes messages, lists topics, calls the management / admin API, runs
plugins, or modifies configuration.

Usage:
    python check_broker_posture.py --input broker-posture.json
    python check_broker_posture.py --input ./exports --json --fail-on high
    python check_broker_posture.py --list-rules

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
SUPPORTED_SUFFIXES = {".json", ".jsonl"}

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "verified", "changed", "safe"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "anonymous", "open", "unrestricted"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
UNLIMITED_VALUES = {"unlimited", "infinite", "infinity", "no-limit", "nolimit", "no limit", "forever", "null"}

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

MAX_REASONABLE_MESSAGE_BYTES = 100 * 1024 * 1024

RECORD_KEYS = {
    "broker",
    "cluster",
    "service",
    "name",
    "product",
    "environment",
    "env",
    "transport",
    "tls",
    "tls_enabled",
    "authentication",
    "auth",
    "authorization",
    "acl",
    "management",
    "admin_api_public",
    "auto_create_topics",
    "audit_log_enabled",
    "multi_tenant",
    "plugins",
}

RULES = {
    "BROKER-TRANSPORT-PLAINTEXT": (
        "high",
        "broker transport is plaintext or has a plaintext listener",
    ),
    "BROKER-TLS-WEAK-VERSION": (
        "medium",
        "broker allows TLS below 1.2",
    ),
    "BROKER-MTLS-DISABLED": (
        "medium",
        "client certificate authentication is explicitly disabled",
    ),
    "BROKER-CLIENT-CERT-OPTIONAL": (
        "low",
        "client certificates are optional rather than required",
    ),
    "BROKER-CLIENT-CA-MISSING": (
        "high",
        "client certificate authentication is required but no client CA is configured",
    ),
    "BROKER-ANONYMOUS-ACCESS": (
        "high",
        "authentication is disabled or anonymous access is allowed",
    ),
    "BROKER-GUEST-ENABLED": (
        "high",
        "default guest account is enabled or remotely reachable",
    ),
    "BROKER-DEFAULT-CREDENTIALS": (
        "high",
        "default broker credentials are unchanged",
    ),
    "BROKER-SASL-PLAINTEXT": (
        "medium",
        "PLAIN / LOGIN SASL is allowed without TLS or over a plaintext SASL listener",
    ),
    "BROKER-ACL-DISABLED": (
        "high",
        "broker authorization / ACL enforcement is disabled",
    ),
    "BROKER-ALLOW-EVERYONE-NO-ACL": (
        "high",
        "Kafka allows everyone when no ACL is found",
    ),
    "BROKER-WILDCARD-ADMIN": (
        "medium",
        "a principal has wildcard administrator access",
    ),
    "BROKER-PRINCIPAL-OVERPRIVILEGED": (
        "medium",
        "principals are not scoped to least privilege",
    ),
    "BROKER-MANAGEMENT-PUBLIC": (
        "high",
        "management UI / API is exposed publicly",
    ),
    "BROKER-MANAGEMENT-DEFAULT-CREDS": (
        "high",
        "management UI / API uses default credentials",
    ),
    "BROKER-ADMIN-API-PUBLIC": (
        "high",
        "broker admin API is exposed publicly",
    ),
    "BROKER-INTERBROKER-PLAINTEXT": (
        "medium",
        "inter-broker / replication traffic is plaintext",
    ),
    "BROKER-AUTO-CREATE-TOPICS": (
        "medium",
        "brokers auto-create topics on first use",
    ),
    "BROKER-DELETE-TOPIC-ENABLED": (
        "low",
        "topic deletion is enabled for clients",
    ),
    "BROKER-AUDIT-LOG-DISABLED": (
        "low",
        "broker audit logging is disabled",
    ),
    "BROKER-MESSAGE-SIZE-UNBOUNDED": (
        "low",
        "maximum message size is unlimited or unreasonably large",
    ),
    "BROKER-RETENTION-UNBOUNDED": (
        "low",
        "message retention is unlimited or negative (infinite)",
    ),
    "BROKER-TENANT-ISOLATION-MISSING": (
        "high",
        "multi-tenant broker does not enforce tenant isolation",
    ),
    "BROKER-UNTRUSTED-PLUGIN": (
        "high",
        "untrusted plugin is loaded or the plugin directory is writable",
    ),
    "BROKER-INCOMPLETE-POSTURE": (
        "info",
        "one or more core broker posture fields are missing or unknown",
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
    for suffix, multiplier in (
        ("gib", 1024 ** 3),
        ("mib", 1024 ** 2),
        ("kib", 1024),
        ("gb", 10 ** 9),
        ("mb", 10 ** 6),
        ("kb", 10 ** 3),
    ):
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


def _is_unlimited(value: object) -> bool:
    if value is None or isinstance(value, bool):
        return False
    if isinstance(value, str) and value.strip().lower() in UNLIMITED_VALUES:
        return True
    number = _number(value)
    return number is not None and number < 0


def _is_production(record: dict) -> bool:
    token = _token(_first(record, "environment", "env", ("metadata", "environment"), ("deployment", "environment")))
    return token in PRODUCTION_VALUES or token.startswith("prod-") or token.startswith("production-")


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if not isinstance(document, dict):
        return None
    for key in ("brokers", "clusters", "services", "instances"):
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

    tls_enabled = _first_bool(record, ("transport", "tls_enabled"), ("transport", "tls"), "tls_enabled")
    plaintext_listener = _first_bool(record, ("transport", "plaintext_listener"), "plaintext_listener")
    if tls_enabled is None:
        missing.append("transport.tls_enabled")
    elif not tls_enabled:
        add("BROKER-TRANSPORT-PLAINTEXT", "TLS is not enabled for client listeners")
    if plaintext_listener:
        add("BROKER-TRANSPORT-PLAINTEXT", "a plaintext listener is exposed")
    if tls_enabled:
        min_version = _text(
            _first(record, ("transport", "tls_min_version"), ("transport", "min_tls_version"), "tls_min_version")
        )
        normalized = re.sub(r"[\s_-]", "", min_version.lower())
        if normalized in {re.sub(r"[\s_-]", "", item) for item in WEAK_TLS_VERSIONS}:
            add("BROKER-TLS-WEAK-VERSION", f"minimum TLS version allows {min_version}")

    client_auth_value = _first(record, ("transport", "client_auth"), "client_auth", ("transport", "mtls"), "mtls")
    client_auth_token = _token(client_auth_value)
    mtls_flag = _first_bool(record, ("transport", "mtls"), "mtls")
    if client_auth_token in CLIENT_AUTH_NONE or mtls_flag is False:
        add("BROKER-MTLS-DISABLED", "client certificate authentication is disabled")
    elif client_auth_token in CLIENT_AUTH_OPTIONAL:
        add("BROKER-CLIENT-CERT-OPTIONAL", "client certificates are requested but not required")
    client_auth_required = client_auth_token in CLIENT_AUTH_REQUIRED or mtls_flag is True
    client_ca = _first_bool(record, ("transport", "client_ca_configured"), "client_ca_configured")
    if client_auth_required and client_ca is False:
        add("BROKER-CLIENT-CA-MISSING", "client certs are required but no client CA is configured")

    auth_enabled = _first_bool(record, ("authentication", "enabled"), ("auth", "enabled"), "authentication_enabled")
    anonymous = _first_bool(
        record,
        ("authentication", "anonymous"),
        ("authentication", "allow_anonymous"),
        "anonymous_access",
        "allow_anonymous",
    )
    if auth_enabled is None:
        missing.append("authentication.enabled")
    if auth_enabled is False or anonymous:
        add("BROKER-ANONYMOUS-ACCESS", "authentication is disabled or anonymous access is allowed")

    guest_enabled = _first_bool(
        record, ("authentication", "guest_enabled"), ("authentication", "guest_user_enabled"), "guest_enabled", "guest_user_enabled"
    )
    guest_remote = _first_bool(record, ("authentication", "guest_remote"), "guest_remote")
    if guest_enabled or guest_remote:
        add("BROKER-GUEST-ENABLED", "default guest account is enabled or remotely reachable")

    default_credentials = _first_bool(
        record, ("authentication", "default_credentials"), "default_credentials", "default_credentials_unchanged"
    )
    credentials_changed = _first_bool(
        record, ("authentication", "default_credentials_changed"), "default_credentials_changed"
    )
    if default_credentials is True or credentials_changed is False:
        add("BROKER-DEFAULT-CREDENTIALS", "default broker credentials are unchanged")

    sasl_plaintext = _first_bool(
        record, ("transport", "sasl_plaintext"), "sasl_plaintext", "allow_plaintext_sasl"
    )
    mechanisms = {
        item.upper().replace("_", "-")
        for item in _items(
            _first(record, ("authentication", "sasl_mechanisms"), ("transport", "sasl_mechanisms"), "sasl_mechanisms")
        )
    }
    if ("PLAIN" in mechanisms or "LOGIN" in mechanisms) and (sasl_plaintext or tls_enabled is False):
        add("BROKER-SASL-PLAINTEXT", "PLAIN / LOGIN SASL is allowed without TLS or over a plaintext listener")

    acl_enabled = _first_bool(
        record, ("authorization", "acl_enabled"), ("authorization", "authorizer_enabled"), "acl_enabled", "authorizer_enabled"
    )
    if acl_enabled is None:
        missing.append("authorization.acl_enabled")
    elif not acl_enabled:
        add("BROKER-ACL-DISABLED", "authorization / ACL enforcement is disabled")

    allow_everyone = _first_bool(
        record,
        ("authorization", "allow_everyone_if_no_acl_found"),
        "allow_everyone_if_no_acl_found",
        "allow_everyone_no_acl",
    )
    if allow_everyone:
        add("BROKER-ALLOW-EVERYONE-NO-ACL", "broker allows everyone when no ACL is found")

    wildcard_admin = _first_bool(record, ("authorization", "wildcard_admin"), "wildcard_admin")
    wildcard_principals = _items(
        _first(record, ("authorization", "wildcard_admin_principals"), "wildcard_admin_principals")
    )
    if wildcard_admin or wildcard_principals:
        detail = ", ".join(wildcard_principals) if wildcard_principals else "wildcard principal configured"
        add("BROKER-WILDCARD-ADMIN", "wildcard administrator access: " + detail)

    least_privilege = _first_bool(
        record, ("authorization", "principal_least_privilege"), "principal_least_privilege"
    )
    if least_privilege is False:
        add("BROKER-PRINCIPAL-OVERPRIVILEGED", "principals are not scoped to least privilege")

    management = _get(record, "management")
    management_enabled = _first_bool(record, ("management", "enabled"), "management_enabled")
    management_public = _first_bool(record, ("management", "public"), "management_public", ("exposure", "management_public"))
    management_default_credentials = _first_bool(
        record, ("management", "default_credentials"), "management_default_credentials"
    )
    if management_enabled is None:
        missing.append("management.enabled")
    if management_enabled and management_public:
        add("BROKER-MANAGEMENT-PUBLIC", "management UI / API is public")
    if management_public and management_enabled is not False:
        if not any(item.rule == "BROKER-MANAGEMENT-PUBLIC" for item in findings):
            add("BROKER-MANAGEMENT-PUBLIC", "management endpoint is marked public")
    if management_enabled and management_default_credentials:
        add("BROKER-MANAGEMENT-DEFAULT-CREDS", "management UI / API uses default credentials")
    if management_default_credentials and not management_enabled:
        if not any(item.rule == "BROKER-MANAGEMENT-DEFAULT-CREDS" for item in findings):
            add("BROKER-MANAGEMENT-DEFAULT-CREDS", "management endpoint uses default credentials")

    admin_api_public = _first_bool(record, "admin_api_public", ("exposure", "admin_api_public"), ("management", "admin_api_public"))
    if admin_api_public:
        add("BROKER-ADMIN-API-PUBLIC", "broker admin API is public")

    inter_broker_plaintext = _first_bool(
        record, "inter_broker_plaintext", ("transport", "inter_broker_plaintext"), ("exposure", "inter_broker_plaintext")
    )
    inter_broker_tls = _first_bool(record, ("transport", "inter_broker_tls"), "inter_broker_tls")
    if inter_broker_plaintext or inter_broker_tls is False:
        add("BROKER-INTERBROKER-PLAINTEXT", "inter-broker / replication traffic is plaintext")

    auto_create = _first_bool(
        record, "auto_create_topics", ("hardening", "auto_create_topics"), ("authorization", "auto_create_topics")
    )
    if auto_create:
        add("BROKER-AUTO-CREATE-TOPICS", "brokers auto-create topics")

    delete_topic = _first_bool(record, "delete_topic_enable", ("hardening", "delete_topic_enable"), "delete_topic_enabled")
    if delete_topic:
        add("BROKER-DELETE-TOPIC-ENABLED", "topic deletion is enabled for clients")

    audit = _first_bool(record, "audit_log_enabled", ("hardening", "audit_log_enabled"), ("logging", "audit_enabled"))
    if audit is None:
        missing.append("audit_log_enabled")
    elif not audit:
        add("BROKER-AUDIT-LOG-DISABLED", "broker audit logging is disabled")

    message_max = _first(record, "message_max_bytes", ("hardening", "message_max_bytes"), "max_message_bytes")
    if message_max is None:
        missing.append("message_max_bytes")
    elif _is_unlimited(message_max):
        add("BROKER-MESSAGE-SIZE-UNBOUNDED", "maximum message size is unlimited")
    else:
        size = _number(message_max)
        if size is not None and (size <= 0 or size > MAX_REASONABLE_MESSAGE_BYTES):
            add("BROKER-MESSAGE-SIZE-UNBOUNDED", "maximum message size is zero or unreasonably large")

    retention = _first(record, "retention_hours", ("hardening", "retention_hours"), "log_retention_hours")
    if retention is None:
        missing.append("retention_hours")
    elif _is_unlimited(retention):
        add("BROKER-RETENTION-UNBOUNDED", "message retention is unlimited")
    else:
        hours = _number(retention)
        if hours is not None and hours < 0:
            add("BROKER-RETENTION-UNBOUNDED", "message retention is negative (infinite)")

    multi_tenant_value = _get(record, "multi_tenant")
    if isinstance(multi_tenant_value, bool):
        multi_tenant_enabled: bool | None = multi_tenant_value
    else:
        multi_tenant_enabled = _first_bool(record, ("multi_tenant", "enabled"), "multi_tenant_enabled")
    tenant_isolation = _first_bool(record, ("multi_tenant", "tenant_isolation"), "tenant_isolation")
    if multi_tenant_enabled and tenant_isolation is not True:
        add("BROKER-TENANT-ISOLATION-MISSING", "multi-tenant broker is not explicitly tenant-scoped")

    untrusted_plugin = _first_bool(record, ("plugins", "untrusted"), "untrusted_plugins", "untrusted_plugin")
    writable_plugin_dir = _first_bool(record, ("plugins", "plugin_dir_writable"), "plugin_dir_writable")
    if untrusted_plugin or writable_plugin_dir:
        add("BROKER-UNTRUSTED-PLUGIN", "untrusted plugin is loaded or plugin directory is writable")

    if missing:
        add("BROKER-INCOMPLETE-POSTURE", "missing or unknown core fields: " + ", ".join(sorted(set(missing))))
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
                errors.append(f"{label}: no recognised broker posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported message-broker security posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:38} {severity:6} {description}")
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
        print(f"check_broker_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:38} {item.source}")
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
