#!/usr/bin/env python3
"""Offline heuristic checks for exported database security posture (JSON / JSONL).

Accepted input is a local export describing one database instance or a list of instances. It
never connects to a database, never authenticates, never runs queries and never modifies input.
The schema is intentionally vendor-neutral; common nested keys are accepted:

* ``tls.enabled`` / ``settings.ssl``;
* ``auth`` methods as a string, list or objects with ``method``;
* ``accounts`` with ``login`` / ``superuser`` / ``privileges`` / ``shared``;
* ``roles`` with ``createdb`` / ``createrole`` / ``bypassrls`` / ``replication``;
* ``databases`` with ``multi_tenant`` / ``rls_enabled`` / ``public_schema_create``;
* ``backup`` with ``enabled`` / ``encrypted`` / ``restore_tested``;
* ``audit.enabled`` or ``settings.log_connections`` / ``log_statement``;
* ``extensions``, ``replication``, ``network.bind`` / ``listen_addresses`` and ``exposure.public``.

Usage:
    python check_database_posture.py --input db-posture.json
    python check_database_posture.py --input ./exports --json --fail-on high
    python check_database_posture.py --list-rules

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
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "null", "unset", "not set"}
TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "require", "strict"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "disable", "none", "prefer"}
TRUST_AUTH_RE = re.compile(r"(?i)\b(?:trust|allow|none)\b")
LEGACY_AUTH_VALUES = {"md5", "mysql_native_password", "sha1", "legacy"}
PRIVILEGED_ROLE_FLAGS = ("createdb", "createrole", "bypassrls", "replication", "admin_option")
ADMIN_PRIVILEGE_VALUES = {
    "superuser",
    "admin",
    "all",
    "all privileges",
    "db_owner",
    "rds_superuser",
    "cluster_admin",
}
PRIVILEGED_EXTENSION_ROOTS = {
    "plpython",
    "plpython3u",
    "plperl",
    "plperlu",
    "plr",
    "pgtcl",
    "dblink",
    "postgres_fdw",
    "file_fdw",
    "oracle_fdw",
    "mysql_fdw",
    "xp_cmdshell",
}
ALL_LISTEN_VALUES = {"*", "0.0.0.0", "::", "[::]", "all", "any"}
RECORD_KEYS = {
    "engine",
    "settings",
    "tls",
    "auth",
    "authentication",
    "accounts",
    "users",
    "roles",
    "databases",
    "backup",
    "backups",
    "audit",
    "logging",
    "extensions",
    "replication",
    "network",
    "exposure",
}

RULES = {
    "DB-PUBLIC-EXPOSURE": ("high", "database is exported as publicly reachable"),
    "DB-LISTEN-ALL": ("medium", "database listens on every interface (wildcard / 0.0.0.0 / ::)"),
    "DB-TLS-DISABLED": ("high", "transport encryption is disabled or only preferred, not required"),
    "DB-TRUST-AUTH": ("high", "database authentication trusts callers without credential verification"),
    "DB-LEGACY-AUTH": ("medium", "legacy password hashing / authentication method is enabled"),
    "DB-SUPERUSER-APP": ("high", "a login account has superuser / administrator privileges"),
    "DB-OVERPRIVILEGED-ROLE": ("medium", "a role has CREATEDB / CREATEROLE / BYPASSRLS / REPLICATION or admin option"),
    "DB-PUBLIC-SCHEMA-CREATE": ("medium", "PUBLIC can create objects in the schema"),
    "DB-RLS-MISSING": ("high", "multi-tenant database has no confirmed row-level isolation"),
    "DB-BACKUP-DISABLED": ("medium", "backup is explicitly disabled"),
    "DB-BACKUP-UNENCRYPTED": ("medium", "backup is enabled but not encrypted"),
    "DB-BACKUP-RESTORE-UNTESTED": ("low", "backup restore has not been tested"),
    "DB-AUDIT-DISABLED": ("medium", "database audit / connection and statement logging is disabled"),
    "DB-EXTENSION-PRIVILEGED": ("medium", "privileged procedural-language or file/network extension is installed"),
    "DB-REPLICATION-TLS-OFF": ("medium", "replication is enabled without TLS"),
    "DB-REPLICATION-SUPERUSER": ("medium", "replication uses a superuser identity"),
    "DB-SHARED-ACCOUNT": ("low", "a shared / non-attributable login account is enabled"),
    "DB-INCOMPLETE-POSTURE": ("info", "one or more core database posture fields are missing or unknown"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _norm_key(key: object) -> str:
    return re.sub(r"[^a-z0-9]+", "_", str(key).strip().lower()).strip("_")


def _mapping(value: object) -> dict:
    return value if isinstance(value, dict) else {}


def _get(mapping: object, *keys: str):
    if not isinstance(mapping, dict):
        return None
    normalised = {_norm_key(key): value for key, value in mapping.items()}
    for key in keys:
        candidate = _norm_key(key)
        if candidate in normalised:
            return normalised[candidate]
    return None


def _as_list(value: object) -> list:
    if isinstance(value, list):
        return value
    if value is None:
        return []
    return [value]


def _text(value: object) -> str:
    return "" if value is None else str(value).strip()


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if value == 1:
            return True
        if value == 0:
            return False
        return None
    text = _text(value).lower()
    if text in UNKNOWN_VALUES:
        return None
    if text in TRUE_VALUES:
        return True
    if text in FALSE_VALUES:
        return False
    return None


def _first_bool(containers: list[object], keys: tuple[str, ...]) -> bool | None:
    for container in containers:
        for key in keys:
            flag = _bool(_get(container, key))
            if flag is not None:
                return flag
    return None


def _values(value: object) -> list[str]:
    return [text for item in _as_list(value) if (text := _text(item))]


def _main_methods(record: dict, settings: dict, tls: dict) -> list[str]:
    raw = _get(record, "auth", "authentication")
    if raw is None:
        raw = _get(settings, "auth", "authentication", "auth_method")
    methods: list[str] = []
    for item in _as_list(raw):
        if isinstance(item, dict):
            method = _get(item, "method", "type", "name")
            if method is not None:
                methods.append(_text(method))
        else:
            methods.append(_text(item))
    password_encryption = _text(
        _get(record, "password_encryption")
        or _get(settings, "password_encryption")
    ).lower()
    if password_encryption:
        methods.append(password_encryption)
    if tls:
        client_method = _get(tls, "client_auth", "auth")
        if client_method is not None:
            methods.append(_text(client_method))
    return [method for method in methods if method]


def _extension_root(value: str) -> str:
    name = value.strip().lower()
    if "." in name:
        name = name.rsplit(".", 1)[-1]
    return name


def _audit_enabled(record: dict, settings: dict) -> bool | None:
    audit = _mapping(_get(record, "audit", "logging"))
    enabled = _first_bool(
        [audit, record, settings],
        ("enabled", "audit_enabled", "audit_logging", "logging_enabled"),
    )
    if enabled is not None:
        return enabled
    log_connections = _bool(_get(settings, "log_connections"))
    log_statement = _text(_get(settings, "log_statement")).lower()
    if log_connections is True or log_statement not in {"", "none", "off", "false"}:
        return True
    if log_connections is False and log_statement in {"", "none", "off", "false"}:
        return False
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    settings = _mapping(_get(record, "settings"))
    tls = _mapping(_get(record, "tls")) or _mapping(_get(settings, "tls"))
    network = _mapping(_get(record, "network"))
    exposure = _mapping(_get(record, "exposure"))
    missing: list[str] = []

    public = _first_bool(
        [exposure, network, record, settings],
        ("public", "publicly_exposed", "public_exposure", "internet_exposed"),
    )
    if public is True:
        findings.append(Finding("DB-PUBLIC-EXPOSURE", "high", source, "export marks the database as publicly reachable"))

    listen_values: list[str] = []
    for container in (record, network, settings):
        listen_values.extend(_values(_get(container, "listen_addresses", "bind_address", "bind")))
    if any(value.lower() in ALL_LISTEN_VALUES for value in listen_values):
        findings.append(Finding("DB-LISTEN-ALL", "medium", source, f"listen address is wildcard: {listen_values}"))

    tls_enabled = _first_bool(
        [tls, settings, record],
        ("enabled", "tls_enabled", "ssl_enabled", "require_secure_transport", "ssl", "tls"),
    )
    if tls_enabled is None:
        missing.append("tls")
    elif not tls_enabled:
        findings.append(Finding("DB-TLS-DISABLED", "high", source, "transport encryption is not required"))

    methods = _main_methods(record, settings, tls)
    trust_values = [method for method in methods if TRUST_AUTH_RE.search(method)]
    if trust_values:
        findings.append(Finding("DB-TRUST-AUTH", "high", source, f"trust-like authentication: {trust_values[0]}"))
    legacy_values = [
        method
        for method in methods
        if any(value in method.lower() for value in LEGACY_AUTH_VALUES)
    ]
    if legacy_values:
        findings.append(Finding("DB-LEGACY-AUTH", "medium", source, f"legacy authentication/hash: {legacy_values[0]}"))

    accounts = _as_list(_get(record, "accounts", "users"))
    if not accounts:
        missing.append("accounts")
    for item in accounts:
        if not isinstance(item, dict):
            continue
        login = _bool(_get(item, "login", "can_login", "enabled"))
        if login is False:
            continue
        name = _text(_get(item, "name", "username", "account")) or "(unnamed account)"
        superuser = _bool(_get(item, "superuser", "is_superuser", "admin"))
        privileges = [privilege.lower() for privilege in _values(_get(item, "privileges", "roles", "member_of"))]
        admin_privilege = superuser is True or any(
            privilege in ADMIN_PRIVILEGE_VALUES or "all privileges" in privilege
            for privilege in privileges
        )
        if admin_privilege:
            findings.append(Finding("DB-SUPERUSER-APP", "high", source, f"{name} has superuser / administrator privileges"))
        if _bool(_get(item, "shared", "shared_account")) is True:
            findings.append(Finding("DB-SHARED-ACCOUNT", "low", source, f"{name} is marked as shared"))

    for item in _as_list(_get(record, "roles")):
        if not isinstance(item, dict):
            continue
        role_name = _text(_get(item, "name", "role")) or "(unnamed role)"
        elevated = [flag for flag in PRIVILEGED_ROLE_FLAGS if _bool(_get(item, flag)) is True]
        if elevated:
            findings.append(
                Finding("DB-OVERPRIVILEGED-ROLE", "medium", source, f"{role_name}: {', '.join(elevated)}")
            )

    for item in _as_list(_get(record, "databases")):
        if not isinstance(item, dict):
            continue
        database_name = _text(_get(item, "name", "database")) or "(unnamed database)"
        if _bool(_get(item, "multi_tenant")) is True and _bool(_get(item, "rls_enabled", "row_level_security")) is not True:
            findings.append(
                Finding("DB-RLS-MISSING", "high", source, f"{database_name} is multi-tenant without confirmed RLS")
            )
        if _bool(_get(item, "public_schema_create", "public_create")) is True:
            findings.append(
                Finding("DB-PUBLIC-SCHEMA-CREATE", "medium", source, f"{database_name} allows PUBLIC schema creation")
            )

    backup = _mapping(_get(record, "backup", "backups"))
    if not backup:
        missing.append("backup")
    else:
        backup_enabled = _bool(_get(backup, "enabled"))
        if backup_enabled is False:
            findings.append(Finding("DB-BACKUP-DISABLED", "medium", source, "backup is disabled"))
        if backup_enabled is not False:
            if _bool(_get(backup, "encrypted", "encryption_enabled")) is False:
                findings.append(Finding("DB-BACKUP-UNENCRYPTED", "medium", source, "backup encryption is disabled"))
            if _bool(_get(backup, "restore_tested")) is False:
                findings.append(Finding("DB-BACKUP-RESTORE-UNTESTED", "low", source, "restore test is marked false"))

    audit_enabled = _audit_enabled(record, settings)
    if audit_enabled is None:
        missing.append("audit")
    elif not audit_enabled:
        findings.append(Finding("DB-AUDIT-DISABLED", "medium", source, "audit / connection and statement logging is disabled"))

    for item in _as_list(_get(record, "extensions")):
        name = _text(_get(item, "name") if isinstance(item, dict) else item)
        if name and _extension_root(name) in PRIVILEGED_EXTENSION_ROOTS:
            findings.append(Finding("DB-EXTENSION-PRIVILEGED", "medium", source, f"privileged extension installed: {name}"))

    replication = _mapping(_get(record, "replication"))
    if replication:
        enabled = _bool(_get(replication, "enabled"))
        if enabled is not False:
            if _bool(_get(replication, "tls", "tls_enabled")) is False:
                findings.append(Finding("DB-REPLICATION-TLS-OFF", "medium", source, "replication TLS is disabled"))
            if _bool(_get(replication, "uses_superuser", "superuser")) is True:
                findings.append(Finding("DB-REPLICATION-SUPERUSER", "medium", source, "replication uses a superuser identity"))

    if missing:
        findings.append(
            Finding("DB-INCOMPLETE-POSTURE", "info", source, "missing/unknown: " + ", ".join(missing))
        )
    return findings


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if not isinstance(document, dict):
        return None
    for key in ("records", "instances"):
        value = _get(document, key)
        if isinstance(value, list):
            records = [item for item in value if isinstance(item, dict)]
            return records or None
    if any(_get(document, key) is not None for key in RECORD_KEYS):
        return [document]
    return None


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
                and candidate.suffix.lower() in {".json", ".jsonl"}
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
                errors.append(f"{label}: no recognised database posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported database security posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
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
        print(f"check_database_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:30} {item.source}")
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
