#!/usr/bin/env python3
"""Offline heuristic checks for exported Kubernetes control-plane posture.

Accepted input is a local JSON / JSONL posture export. A record describes one cluster
and is intentionally vendor-neutral::

    {
      "cluster": "prod-east",
      "environment": "production",
      "api_server": {
        "tls_enabled": true, "tls_min_version": "VersionTLS12", "client_ca_file": "/etc/kubernetes/pki/ca.crt",
        "anonymous_auth_enabled": false, "authorization_modes": ["Node", "RBAC", "Webhook"],
        "static_token_auth": false, "insecure_port": 0, "always_allow_paths": [],
        "profiling": false, "audit_logging": true, "audit_level": "Metadata", "audit_sink_public": false,
        "admission_plugins": ["NodeRestriction", "PodSecurity"], "admission_plugin_disabled": [],
        "encryption_at_rest": true, "encryption_provider": "kms",
        "service_account_issuer": "https://kubernetes.default.svc", "service_account_audience": "api",
        "max_request_bytes": 1048576, "public_exposure": true, "allowed_cidrs": ["203.0.113.0/24"]
      },
      "etcd": {
        "client_tls": true, "peer_tls": true, "client_cert_auth": true, "anonymous_auth": false,
        "listen_client": "127.0.0.1:2379", "public_exposure": false, "encryption_at_rest": true,
        "backup_enabled": true, "backup_encrypted": true, "backup_offsite": true, "backup_age_days": 3
      },
      "kubelet": {"anonymous_auth": false, "authorization_mode": "Webhook", "read_only_port": 0,
                  "certificate_rotation": true},
      "scheduler": {"profiling": false, "bind_address": "127.0.0.1"},
      "controller_manager": {"profiling": false, "bind_address": "127.0.0.1"},
      "rbac": {"default_cluster_admin_bindings": 0, "wildcard_cluster_admin": false,
               "node_restriction_enabled": true},
      "secrets": {"bound_tokens": true},
      "pki": {"cert_expiry_days": 90}
    }

The script only parses local exports. It never calls a Kubernetes API, opens a kubelet or etcd
port, reads secrets, runs kubectl, or modifies cluster configuration. Findings are heuristic
candidates for a human reviewer who also reads the actual flags, manifests and cloud settings.

Usage:
    python check_k8s_control_plane_posture.py --input k8s-posture.json
    python check_k8s_control_plane_posture.py --input ./exports --json --fail-on high
    python check_k8s_control_plane_posture.py --list-rules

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
WORLD_CIDRS = {"0.0.0.0/0", "::/0", "*", "any", "all", "internet"}
WEAK_TLS = {"ssl3", "tls1.0", "tls1.1", "1.0", "1.1", "versiontls10", "versiontls11", "sslv3"}
WEAK_ENCRYPTION = {"identity", "none", "plaintext", "aescbc", "secretbox"}
AUDIT_NONE = {"none", "off", "disabled", ""}

WRAPPER_KEYS = ("clusters", "records", "control_planes", "k8s_clusters", "kubernetes", "instances", "environments")
RECORD_HINTS = {
    "cluster",
    "name",
    "environment",
    "api_server",
    "etcd",
    "kubelet",
    "scheduler",
    "controller_manager",
    "rbac",
    "secrets",
    "pki",
}

RULES = {
    "KCP-API-ANONYMOUS-AUTH": ("high", "API server anonymous authentication is enabled"),
    "KCP-API-AUTHZ-ALWAYS-ALLOW": ("high", "API server authorization modes include AlwaysAllow or omit RBAC"),
    "KCP-API-STATIC-TOKEN-AUTH": ("high", "API server enables legacy static token authentication"),
    "KCP-API-INSECURE-PORT": ("high", "API server insecure read-only port is enabled"),
    "KCP-API-PLAINTEXT-TRANSPORT": ("high", "API server does not require TLS on the secure port"),
    "KCP-API-WEAK-TLS": ("medium", "API server minimum TLS version is below 1.2"),
    "KCP-API-CLIENT-CERT-MISSING": ("medium", "API server has no client CA configured for certificate authentication"),
    "KCP-API-ALWAYS-ALLOW-PATHS": ("high", "API server always-allow paths bypass authentication and authorization"),
    "KCP-API-PROFILING-ENABLED": ("low", "API server profiling, debug or Swagger UI is enabled"),
    "KCP-API-AUDIT-DISABLED": ("medium", "API server audit logging is disabled"),
    "KCP-API-AUDIT-LEVEL-NONE": ("medium", "API server audit level or audit policy is None / missing"),
    "KCP-API-AUDIT-SINK-PUBLIC": ("medium", "API server audit log destination is publicly readable or unauthenticated"),
    "KCP-API-ADMISSION-NODERESTRICTION": ("medium", "NodeRestriction admission plugin is not enabled"),
    "KCP-API-ADMISSION-PODSECURITY": ("low", "PodSecurity admission plugin is not enabled"),
    "KCP-API-ENCRYPTION-OFF": ("high", "API server encryption at rest for Secrets is disabled"),
    "KCP-API-ENCRYPTION-WEAK": ("medium", "API server encryption provider is identity or a non-KMS local provider"),
    "KCP-API-SERVICE-ACCOUNT-ISSUER": ("low", "ServiceAccount issuer or audience is missing or default-only"),
    "KCP-API-MAX-REQUEST-BYTES": ("low", "API server maximum request body size is missing or unreasonably large"),
    "KCP-API-PUBLIC-INTERNET": ("high", "Public API endpoint is reachable from the whole internet"),
    "KCP-ETCD-CLIENT-TLS-OFF": ("high", "etcd client listener does not require TLS"),
    "KCP-ETCD-PEER-TLS-OFF": ("high", "etcd peer listener does not require TLS"),
    "KCP-ETCD-ANONYMOUS-AUTH": ("high", "etcd allows anonymous or unauthenticated client access"),
    "KCP-ETCD-PUBLIC-EXPOSURE": ("high", "etcd client listener binds to all interfaces or is publicly exposed"),
    "KCP-ETCD-ENCRYPTION-OFF": ("high", "etcd encryption at rest is disabled"),
    "KCP-ETCD-BACKUP-MISSING": ("high", "etcd backup is not enabled"),
    "KCP-ETCD-BACKUP-UNENCRYPTED": ("medium", "etcd backup is not encrypted"),
    "KCP-ETCD-BACKUP-OFFSITE-MISSING": ("medium", "etcd backup is not stored offsite / offline"),
    "KCP-ETCD-BACKUP-STALE": ("medium", "etcd backup is older than 7 days, missing or unbounded"),
    "KCP-KUBELET-ANONYMOUS-AUTH": ("high", "kubelet anonymous authentication is enabled"),
    "KCP-KUBELET-AUTHZ-ALWAYS-ALLOW": ("high", "kubelet authorization mode is AlwaysAllow"),
    "KCP-KUBELET-READONLY-PORT": ("high", "kubelet read-only port is enabled"),
    "KCP-KUBELET-CERT-ROTATION-OFF": ("medium", "kubelet client certificate rotation is disabled"),
    "KCP-RBAC-CLUSTER-ADMIN-BINDING": ("high", "default or built-in identities hold cluster-admin bindings"),
    "KCP-RBAC-WILDCARD": ("high", "RBAC grants wildcard permissions on cluster-admin-like resources"),
    "KCP-RBAC-NODERESTRICTION-OFF": ("medium", "NodeRestriction / node authorization control is explicitly disabled"),
    "KCP-SA-LONG-LIVED-TOKEN": ("medium", "long-lived ServiceAccount token binding is disabled or expiry is not enforced"),
    "KCP-PKI-CERT-EXPIRY-SOON": ("medium", "control-plane certificate expires within 30 days"),
    "KCP-CONTROLPLANE-INSECURE-BIND": ("medium", "scheduler or controller-manager binds to all interfaces or disables TLS"),
    "KCP-INCOMPLETE-POSTURE": ("info", "one or more core Kubernetes control-plane fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("api_server.anonymous_auth_enabled", ("api_server.anonymous_auth_enabled",)),
    ("api_server.authorization_modes", ("api_server.authorization_modes",)),
    ("etcd.client_tls", ("etcd.client_tls",)),
    ("kubelet.anonymous_auth", ("kubelet.anonymous_auth",)),
    ("rbac.node_restriction_enabled", ("rbac.node_restriction_enabled",)),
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
        if low in {"1", "true", "yes", "on", "enabled", "required", "strict"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "anonymous", "public", "open", "insecure"}:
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


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in UNLIMITED_VALUES:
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

    if _bool(_lookup(record, "api_server.anonymous_auth_enabled", "api_server.anonymous_auth")) is True:
        findings.append(_finding("KCP-API-ANONYMOUS-AUTH", source, "api_server.anonymous_auth_enabled=true"))
    modes = _items(_lookup(record, "api_server.authorization_modes", "api_server.authorization_mode"))
    if "alwaysallow" in modes or ("rbac" not in modes and any(m in modes for m in ("node", "webhook"))):
        findings.append(
            _finding(
                "KCP-API-AUTHZ-ALWAYS-ALLOW",
                source,
                f"authorization modes are unsafe or lack RBAC: {modes!r}",
            )
        )
    if _bool(_lookup(record, "api_server.static_token_auth", "api_server.token_auth_enabled")) is True:
        findings.append(_finding("KCP-API-STATIC-TOKEN-AUTH", source, "static token authentication is enabled"))
    insecure_port = _number(_lookup(record, "api_server.insecure_port", "api_server.read_only_port"))
    if insecure_port is not None and insecure_port > 0:
        findings.append(_finding("KCP-API-INSECURE-PORT", source, f"insecure port is enabled on {insecure_port:g}"))
    if _bool(_lookup(record, "api_server.tls_enabled", "api_server.tls")) is False:
        findings.append(_finding("KCP-API-PLAINTEXT-TRANSPORT", source, "api_server.tls_enabled=false"))
    tls_min = _text(_lookup(record, "api_server.tls_min_version", "api_server.min_tls_version")).lower()
    if tls_min and (tls_min in WEAK_TLS or tls_min in {"1.0", "1.1", "tls1.0", "tls1.1"}):
        findings.append(_finding("KCP-API-WEAK-TLS", source, f"tls_min_version={tls_min!r} is below 1.2"))
    client_ca = _lookup(record, "api_server.client_ca_file", "api_server.client_ca", "api_server.client_cert_auth")
    if client_ca is False or (isinstance(client_ca, str) and client_ca.strip().lower() in {"", "none", "false", "disabled"}):
        findings.append(_finding("KCP-API-CLIENT-CERT-MISSING", source, "client CA / certificate authentication is disabled"))
    allow_paths = _lookup(record, "api_server.always_allow_paths", "api_server.always_allow")
    if allow_paths is not MISSING and _items(allow_paths):
        findings.append(_finding("KCP-API-ALWAYS-ALLOW-PATHS", source, f"always-allow paths configured: {_items(allow_paths)!r}"))
    if (
        _bool(_lookup(record, "api_server.profiling", "api_server.profiling_enabled")) is True
        or _bool(_lookup(record, "api_server.debug", "api_server.enable_swagger_ui", "api_server.swagger_ui")) is True
    ):
        findings.append(_finding("KCP-API-PROFILING-ENABLED", source, "profiling, debug or Swagger UI is enabled"))
    audit_logging = _bool(_lookup(record, "api_server.audit_logging", "audit.enabled", "audit_logging"))
    if audit_logging is False:
        findings.append(_finding("KCP-API-AUDIT-DISABLED", source, "audit logging is disabled"))
    audit_level = _text(_lookup(record, "api_server.audit_level", "audit.level", "audit_log_level")).lower()
    if audit_logging is not False and audit_level in AUDIT_NONE:
        findings.append(_finding("KCP-API-AUDIT-LEVEL-NONE", source, f"audit level is {audit_level or 'missing'!r}"))
    if _bool(_lookup(record, "api_server.audit_sink_public", "audit.sink_public", "audit.public_sink")) is True:
        findings.append(_finding("KCP-API-AUDIT-SINK-PUBLIC", source, "audit sink is public or unauthenticated"))
    plugins = _items(_lookup(record, "api_server.admission_plugins", "api_server.enabled_admission_plugins"))
    disabled_plugins = _items(_lookup(record, "api_server.admission_plugin_disabled", "api_server.disabled_admission_plugins"))
    if "noderestriction" not in plugins or "noderestriction" in disabled_plugins:
        findings.append(_finding("KCP-API-ADMISSION-NODERESTRICTION", source, "NodeRestriction admission plugin is not enabled"))
    if "podsecurity" not in plugins or "podsecurity" in disabled_plugins:
        findings.append(_finding("KCP-API-ADMISSION-PODSECURITY", source, "PodSecurity admission plugin is not enabled"))
    if _bool(_lookup(record, "api_server.encryption_at_rest", "secrets.encryption_at_rest")) is False:
        findings.append(_finding("KCP-API-ENCRYPTION-OFF", source, "encryption at rest for Secrets is disabled"))
    provider = _text(_lookup(record, "api_server.encryption_provider", "secrets.encryption_provider")).lower()
    if provider and provider in WEAK_ENCRYPTION:
        findings.append(_finding("KCP-API-ENCRYPTION-WEAK", source, f"encryption provider {provider!r} is not KMS-backed"))
    issuer = _text(_lookup(record, "api_server.service_account_issuer", "secrets.service_account_issuer"))
    audience = _text(_lookup(record, "api_server.service_account_audience", "secrets.service_account_audience"))
    if _unknown(issuer) or _unknown(audience) or "kubernetes.default.svc" in issuer.lower():
        findings.append(_finding("KCP-API-SERVICE-ACCOUNT-ISSUER", source, "service account issuer is default/missing or audience is missing"))
    max_bytes = _number(_lookup(record, "api_server.max_request_bytes", "api_server.max_request_body_bytes"))
    if max_bytes is None or max_bytes <= 0 or max_bytes > 10 * 1024 * 1024:
        findings.append(_finding("KCP-API-MAX-REQUEST-BYTES", source, "max request bytes is missing, unbounded or above 10 MiB"))
    public_exposure = _bool(_lookup(record, "api_server.public_exposure", "network.public_api_endpoint"))
    allowed = _items(_lookup(record, "api_server.allowed_cidrs", "network.allowed_cidrs"))
    firewall_open = _bool(_lookup(record, "network.firewall_allow_internet", "api_server.allow_internet"))
    if (public_exposure is True and (any(item in WORLD_CIDRS for item in allowed) or firewall_open is True)) or (
        allowed and any(item in WORLD_CIDRS for item in allowed)
    ):
        findings.append(_finding("KCP-API-PUBLIC-INTERNET", source, "API endpoint is exposed to 0.0.0.0/0 or the whole internet"))

    if _bool(_lookup(record, "etcd.client_tls", "etcd.client_tls_enabled")) is False:
        findings.append(_finding("KCP-ETCD-CLIENT-TLS-OFF", source, "etcd.client_tls=false"))
    if _bool(_lookup(record, "etcd.peer_tls", "etcd.peer_tls_enabled")) is False:
        findings.append(_finding("KCP-ETCD-PEER-TLS-OFF", source, "etcd.peer_tls=false"))
    if _bool(_lookup(record, "etcd.anonymous_auth", "etcd.anonymous_access")) is True or _bool(
        _lookup(record, "etcd.client_cert_auth", "etcd.client_cert_auth_enabled")
    ) is False:
        findings.append(_finding("KCP-ETCD-ANONYMOUS-AUTH", source, "etcd allows anonymous clients or client certificate auth is disabled"))
    listen_client = _text(_lookup(record, "etcd.listen_client", "etcd.listen_client_urls")).lower()
    if (
        _bool(_lookup(record, "etcd.public_exposure", "etcd.public")) is True
        or "0.0.0.0" in listen_client
        or "[::]" in listen_client
        or "://0.0.0.0" in listen_client
    ):
        findings.append(_finding("KCP-ETCD-PUBLIC-EXPOSURE", source, f"etcd client listener is publicly bound: {listen_client or 'public_exposure=true'}"))
    if _bool(_lookup(record, "etcd.encryption_at_rest", "etcd.encryption")) is False:
        findings.append(_finding("KCP-ETCD-ENCRYPTION-OFF", source, "etcd.encryption_at_rest=false"))
    if _bool(_lookup(record, "etcd.backup_enabled", "etcd.backup.configured")) is False:
        findings.append(_finding("KCP-ETCD-BACKUP-MISSING", source, "etcd backup is not enabled"))
    if _bool(_lookup(record, "etcd.backup_encrypted", "etcd.backup.encrypted")) is False:
        findings.append(_finding("KCP-ETCD-BACKUP-UNENCRYPTED", source, "etcd backup is not encrypted"))
    if _bool(_lookup(record, "etcd.backup_offsite", "etcd.backup.offsite")) is False:
        findings.append(_finding("KCP-ETCD-BACKUP-OFFSITE-MISSING", source, "etcd backup is not stored offsite / offline"))
    backup_age = _number(_lookup(record, "etcd.backup_age_days", "etcd.backup.age_days"))
    if backup_age is None or backup_age <= 0 or backup_age > 7:
        findings.append(_finding("KCP-ETCD-BACKUP-STALE", source, "etcd backup age is missing, unbounded or older than 7 days"))

    if _bool(_lookup(record, "kubelet.anonymous_auth", "kubelet.anonymous_auth_enabled")) is True:
        findings.append(_finding("KCP-KUBELET-ANONYMOUS-AUTH", source, "kubelet.anonymous_auth=true"))
    if _text(_lookup(record, "kubelet.authorization_mode", "kubelet.authorization_modes")).lower() in {"alwaysallow", "always_allow"}:
        findings.append(_finding("KCP-KUBELET-AUTHZ-ALWAYS-ALLOW", source, "kubelet authorization mode is AlwaysAllow"))
    readonly_port = _number(_lookup(record, "kubelet.read_only_port", "kubelet.readonly_port"))
    if readonly_port is not None and readonly_port > 0:
        findings.append(_finding("KCP-KUBELET-READONLY-PORT", source, f"kubelet read-only port is enabled on {readonly_port:g}"))
    if _bool(_lookup(record, "kubelet.certificate_rotation", "kubelet.rotate_certificates")) is False:
        findings.append(_finding("KCP-KUBELET-CERT-ROTATION-OFF", source, "kubelet certificate rotation is disabled"))

    admin_bindings = _number(_lookup(record, "rbac.default_cluster_admin_bindings", "rbac.cluster_admin_bindings"))
    if admin_bindings is not None and admin_bindings > 0:
        findings.append(_finding("KCP-RBAC-CLUSTER-ADMIN-BINDING", source, f"{admin_bindings:g} default/built-in cluster-admin binding(s) found"))
    if _bool(_lookup(record, "rbac.wildcard_cluster_admin", "rbac.wildcard_permissions")) is True:
        findings.append(_finding("KCP-RBAC-WILDCARD", source, "RBAC grants wildcard permissions"))
    if _bool(_lookup(record, "rbac.node_restriction_enabled", "rbac.node_authorization")) is False:
        findings.append(_finding("KCP-RBAC-NODERESTRICTION-OFF", source, "node restriction / node authorization is disabled"))
    if _bool(_lookup(record, "secrets.bound_tokens", "secrets.bound_service_account_tokens")) is False:
        findings.append(_finding("KCP-SA-LONG-LIVED-TOKEN", source, "bound ServiceAccount tokens are disabled"))

    expiry = _number(_lookup(record, "pki.cert_expiry_days", "pki.earliest_cert_expiry_days"))
    if expiry is not None and 0 < expiry < 30:
        findings.append(_finding("KCP-PKI-CERT-EXPIRY-SOON", source, f"control-plane certificate expires in {expiry:g} day(s)"))

    sched_bind = _text(_lookup(record, "scheduler.bind_address", "scheduler.bind")).lower()
    ctrl_bind = _text(_lookup(record, "controller_manager.bind_address", "controller_manager.bind")).lower()
    if (
        _bool(_lookup(record, "scheduler.profiling", "scheduler.profiling_enabled")) is True
        or _bool(_lookup(record, "controller_manager.profiling", "controller_manager.profiling_enabled")) is True
        or sched_bind in {"0.0.0.0", "::", "[::]"}
        or ctrl_bind in {"0.0.0.0", "::", "[::]"}
        or _bool(_lookup(record, "scheduler.tls", "controller_manager.tls")) is False
    ):
        findings.append(
            _finding("KCP-CONTROLPLANE-INSECURE-BIND", source, "scheduler/controller-manager profiling, insecure bind or TLS disabled")
        )

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("KCP-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised Kubernetes control-plane posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported Kubernetes control-plane posture.")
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
        print(f"check_k8s_control_plane_posture: {len(files)} file(s), {records_seen} record(s)")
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
