#!/usr/bin/env python3
"""Offline heuristic checks for remote desktop (RDP / VNC / VDI) security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one remote desktop
estate, host pool or gateway (Microsoft RDS / Windows host, TigerVNC / RealVNC, Citrix,
VMware Horizon, Apache Guacamole or similar) and is intentionally vendor-neutral::

    {
      "estate": "corp-rdp",
      "environment": "production",
      "exposure": {"rdp_public": false, "vnc_public": false, "rdp_port_3389_public": false,
                   "vpn_required": true, "source_restricted": true, "broker_public": false,
                   "gateway_admin_public": false},
      "auth": {"nla_required": true, "mfa_required": true, "password_policy_strong": true,
               "lockout_enabled": true, "default_accounts_disabled": true,
               "shared_accounts": false, "privileged_accounts_rdp": false,
               "sso_integrated": true, "restricted_admin_mode_used": true,
               "credential_guard_enabled": true},
      "tls": {"tls_min_version": "1.2", "certificate_valid": true, "self_signed": false,
              "cert_expiry_days": 180, "credssp_patched": true,
              "encryption_level_weak": false},
      "session": {"session_timeout_minutes": 240, "idle_timeout_minutes": 15,
                  "max_concurrent_sessions": 2, "clipboard_redirect_enabled": false,
                  "drive_redirect_enabled": false, "printer_redirect_enabled": false,
                  "usb_redirect_enabled": false, "audio_capture_enabled": false,
                  "reconnect_allowed": false},
      "vdi": {"pool_isolation": true, "template_updated": true, "gateway_auth": true,
              "mfa_on_gateway": true, "policy_drift": false, "golden_image_eol": false},
      "monitoring": {"login_audit_enabled": true, "failed_login_logging": true,
                     "session_recording_enabled": true, "audit_forwarded_remote": true,
                     "retention_days": 180, "anomaly_alerts_enabled": true},
      "patch": {"endpoint_eol": false, "patch_age_days": 15,
                "client_version_supported": true, "client_patch_age_days": 30}
    }

The script only parses local exports. It never connects to RDP / VNC ports, never
authenticates, never enumerates sessions, hosts or user accounts and never changes firewall,
GPO, gateway or session policy. Findings are heuristic candidates for a human reviewer who
also inspects the live host, gateway and directory configuration.

Usage:
    python check_remote_desktop_posture.py --input rdp.json
    python check_remote_desktop_posture.py --input ./exports --json --fail-on high
    python check_remote_desktop_posture.py --list-rules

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

WRAPPER_KEYS = ("fleets", "records", "pools", "collections", "instances", "environments", "hosts")
RECORD_HINTS = {
    "estate",
    "host",
    "environment",
    "exposure",
    "auth",
    "tls",
    "session",
    "vdi",
    "monitoring",
    "patch",
}

RULES = {
    "RDP-PUBLIC": ("high", "RDP is reachable from the internet"),
    "RDP-VNC-PUBLIC": ("high", "VNC is reachable from the internet"),
    "RDP-PORT-3389-PUBLIC": ("high", "TCP 3389 is exposed directly to the internet"),
    "RDP-NO-VPN": ("high", "RDP is not gated behind VPN / zero-trust access"),
    "RDP-SOURCE-OPEN": ("medium", "remote desktop access is not restricted by source address"),
    "RDP-BROKER-PUBLIC": ("high", "RDS / VDI connection broker is reachable from the internet"),
    "RDP-GATEWAY-ADMIN-PUBLIC": ("high", "RD Gateway or VDI management portal exposes administration publicly"),
    "RDP-NLA-DISABLED": ("high", "Network Level Authentication is disabled"),
    "RDP-NO-MFA": ("high", "MFA is not required for remote desktop logon"),
    "RDP-WEAK-PASSWORD-POLICY": ("medium", "account password policy is weak"),
    "RDP-NO-LOCKOUT": ("medium", "account lockout after failed logons is disabled"),
    "RDP-DEFAULT-ACCOUNTS": ("high", "default or built-in accounts are not disabled / renamed"),
    "RDP-SHARED-ACCOUNTS": ("high", "shared accounts are used for remote desktop access"),
    "RDP-PRIVILEGED-RDP": ("high", "privileged domain / administrator accounts can sign in over RDP"),
    "RDP-NO-SSO": ("low", "remote desktop access is not integrated with SSO / central identity"),
    "RDP-NO-RESTRICTED-ADMIN": ("medium", "Restricted Admin mode is not used for privileged remote administration"),
    "RDP-CREDGUARD-DISABLED": ("medium", "Credential Guard is disabled on remote desktop hosts"),
    "RDP-TLS-WEAK": ("medium", "RDP TLS minimum version allows TLS 1.0 or SSL"),
    "RDP-TLS-CERT-INVALID": ("medium", "RDP TLS certificate is invalid or name-mismatched"),
    "RDP-TLS-SELF-SIGNED": ("medium", "RDP TLS uses a self-signed certificate"),
    "RDP-TLS-CERT-EXPIRING": ("medium", "RDP TLS certificate expires within 14 days"),
    "RDP-CREDSSP-UNPATCHED": ("high", "CredSSP / RDP client or host is not patched against known bypasses"),
    "RDP-ENCRYPTION-WEAK": ("medium", "RDP encryption level is weak or legacy"),
    "RDP-SESSION-TIMEOUT-LONG": ("low", "interactive session timeout exceeds 8 hours"),
    "RDP-IDLE-TIMEOUT-LONG": ("low", "idle session timeout exceeds 60 minutes"),
    "RDP-MAX-SESSIONS-HIGH": ("low", "maximum concurrent sessions per user exceeds 4"),
    "RDP-CLIPBOARD": ("medium", "clipboard redirection is enabled"),
    "RDP-DRIVE": ("medium", "drive redirection is enabled"),
    "RDP-PRINTER": ("low", "printer redirection is enabled"),
    "RDP-USB": ("high", "USB / device redirection is enabled"),
    "RDP-AUDIO": ("low", "audio capture redirection is enabled"),
    "RDP-RECONNECT": ("low", "unrestricted session reconnect / reconnection is allowed"),
    "RDP-POOL-NO-ISOLATION": ("medium", "VDI / RDS host pool lacks tenant or workload isolation"),
    "RDP-TEMPLATE-STALE": ("medium", "golden image / template is not refreshed from patched baseline"),
    "RDP-GATEWAY-NO-AUTH": ("high", "remote desktop gateway does not require authentication"),
    "RDP-GATEWAY-NO-MFA": ("high", "remote desktop gateway does not enforce MFA"),
    "RDP-POLICY-DRIFT": ("medium", "session policy drift detected between baseline and deployed hosts"),
    "RDP-GOLDEN-IMAGE-EOL": ("high", "golden image / VDI template runs an end-of-life OS"),
    "RDP-LOGIN-AUDIT-OFF": ("medium", "successful remote desktop logons are not audited"),
    "RDP-FAILED-LOGIN-NO-LOG": ("medium", "failed remote desktop logons are not logged"),
    "RDP-NO-SESSION-RECORDING": ("low", "privileged / remote sessions are not recorded or shadowed"),
    "RDP-NO-REMOTE-AUDIT": ("low", "remote desktop audit logs are not forwarded to a central sink"),
    "RDP-RETENTION-SHORT": ("low", "remote desktop audit retention is shorter than 90 days"),
    "RDP-NO-ANOMALY-ALERTS": ("medium", "alerts for anomalous remote desktop logons are disabled"),
    "RDP-ENDPOINT-EOL": ("high", "remote desktop host runs an end-of-life operating system"),
    "RDP-PATCH-STALE": ("high", "remote desktop host has not been patched within 30 days"),
    "RDP-CLIENT-UNSUPPORTED": ("medium", "RDP / VNC client version is no longer vendor-supported"),
    "RDP-CLIENT-OUTDATED": ("medium", "RDP / VNC client has not been updated within 90 days"),
    "RDP-INCOMPLETE-POSTURE": ("info", "one or more core remote desktop posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("exposure.rdp_public", ("exposure.rdp_public",)),
    ("exposure.vpn_required", ("exposure.vpn_required",)),
    ("auth.nla_required", ("auth.nla_required",)),
    ("auth.mfa_required", ("auth.mfa_required",)),
    ("session.clipboard_redirect_enabled", ("session.clipboard_redirect_enabled",)),
    ("tls.tls_min_version", ("tls.tls_min_version",)),
    ("monitoring.login_audit_enabled", ("monitoring.login_audit_enabled",)),
)

WEAK_TLS_VERSIONS = {
    "ssl",
    "ssl2",
    "sslv2",
    "ssl3",
    "sslv3",
    "tls1",
    "tls1.0",
    "tlsv1",
    "tlsv1.0",
    "1.0",
    "tls1.1",
    "tlsv1.1",
    "1.1",
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _finding(rule: str, source: str, message: str) -> Finding:
    return Finding(rule=rule, severity=RULES[rule][0], source=source, message=message)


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
        if found:
            return cur
    return MISSING


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, str):
        lowered = value.strip().lower()
        if lowered in {"true", "yes", "on", "1", "enabled"}:
            return True
        if lowered in {"false", "no", "off", "0", "disabled"}:
            return False
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return bool(value)
    return None


def _text(value: object) -> str:
    if value is MISSING or value is None:
        return ""
    return str(value).strip()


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
        try:
            return float(value.strip())
        except ValueError:
            return None
    return None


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

    # ---- exposure ----
    if _bool(_lookup(record, "exposure.rdp_public")) is True:
        findings.append(_finding("RDP-PUBLIC", source, "RDP is reachable from the internet"))
    if _bool(_lookup(record, "exposure.vnc_public")) is True:
        findings.append(_finding("RDP-VNC-PUBLIC", source, "VNC is reachable from the internet"))
    if _bool(_lookup(record, "exposure.rdp_port_3389_public")) is True:
        findings.append(_finding("RDP-PORT-3389-PUBLIC", source, "TCP 3389 is exposed directly to the internet"))
    if _bool(_lookup(record, "exposure.vpn_required")) is False:
        findings.append(_finding("RDP-NO-VPN", source, "RDP is not gated behind VPN or zero-trust access"))
    if _bool(_lookup(record, "exposure.source_restricted")) is False:
        findings.append(_finding("RDP-SOURCE-OPEN", source, "remote desktop access is not source-restricted"))
    if _bool(_lookup(record, "exposure.broker_public")) is True:
        findings.append(_finding("RDP-BROKER-PUBLIC", source, "RDS / VDI connection broker is internet-reachable"))
    if _bool(_lookup(record, "exposure.gateway_admin_public")) is True:
        findings.append(_finding("RDP-GATEWAY-ADMIN-PUBLIC", source, "RD Gateway or VDI management portal is publicly exposed"))

    # ---- authentication and privilege ----
    if _bool(_lookup(record, "auth.nla_required")) is False:
        findings.append(_finding("RDP-NLA-DISABLED", source, "Network Level Authentication is disabled"))
    if _bool(_lookup(record, "auth.mfa_required")) is False:
        findings.append(_finding("RDP-NO-MFA", source, "MFA is not required for remote desktop logon"))
    if _bool(_lookup(record, "auth.password_policy_strong")) is False:
        findings.append(_finding("RDP-WEAK-PASSWORD-POLICY", source, "account password policy is weak"))
    if _bool(_lookup(record, "auth.lockout_enabled")) is False:
        findings.append(_finding("RDP-NO-LOCKOUT", source, "account lockout after failed logons is disabled"))
    if _bool(_lookup(record, "auth.default_accounts_disabled")) is False:
        findings.append(_finding("RDP-DEFAULT-ACCOUNTS", source, "default or built-in accounts are not disabled / renamed"))
    if _bool(_lookup(record, "auth.shared_accounts")) is True:
        findings.append(_finding("RDP-SHARED-ACCOUNTS", source, "shared accounts are used for remote desktop access"))
    if _bool(_lookup(record, "auth.privileged_accounts_rdp")) is True:
        findings.append(_finding("RDP-PRIVILEGED-RDP", source, "privileged accounts can sign in over RDP"))
    if _bool(_lookup(record, "auth.sso_integrated")) is False:
        findings.append(_finding("RDP-NO-SSO", source, "remote desktop access is not integrated with SSO"))
    if _bool(_lookup(record, "auth.restricted_admin_mode_used")) is False:
        findings.append(_finding("RDP-NO-RESTRICTED-ADMIN", source, "Restricted Admin mode is not used"))
    if _bool(_lookup(record, "auth.credential_guard_enabled")) is False:
        findings.append(_finding("RDP-CREDGUARD-DISABLED", source, "Credential Guard is disabled on remote desktop hosts"))

    # ---- transport security ----
    tls_min = _text(_lookup(record, "tls.tls_min_version")).lower().replace(" ", "")
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("RDP-TLS-WEAK", source, f"RDP TLS minimum version is {tls_min}"))
    if _bool(_lookup(record, "tls.certificate_valid")) is False:
        findings.append(_finding("RDP-TLS-CERT-INVALID", source, "RDP TLS certificate is invalid or name-mismatched"))
    if _bool(_lookup(record, "tls.self_signed")) is True:
        findings.append(_finding("RDP-TLS-SELF-SIGNED", source, "RDP TLS uses a self-signed certificate"))
    cert_days = _number(_lookup(record, "tls.cert_expiry_days"))
    if cert_days is not None and cert_days < 14:
        findings.append(_finding("RDP-TLS-CERT-EXPIRING", source, f"RDP TLS certificate expires in {cert_days:g} day(s)"))
    if _bool(_lookup(record, "tls.credssp_patched")) is False:
        findings.append(_finding("RDP-CREDSSP-UNPATCHED", source, "CredSSP / RDP is not patched against known bypasses"))
    if _bool(_lookup(record, "tls.encryption_level_weak")) is True:
        findings.append(_finding("RDP-ENCRYPTION-WEAK", source, "RDP encryption level is weak or legacy"))

    # ---- session policy and redirection ----
    session_timeout = _number(_lookup(record, "session.session_timeout_minutes"))
    if session_timeout is not None and session_timeout > 480:
        findings.append(_finding("RDP-SESSION-TIMEOUT-LONG", source, f"session timeout is {session_timeout:g} minute(s)"))
    idle_timeout = _number(_lookup(record, "session.idle_timeout_minutes"))
    if idle_timeout is not None and idle_timeout > 60:
        findings.append(_finding("RDP-IDLE-TIMEOUT-LONG", source, f"idle timeout is {idle_timeout:g} minute(s)"))
    max_sessions = _number(_lookup(record, "session.max_concurrent_sessions"))
    if max_sessions is not None and max_sessions > 4:
        findings.append(_finding("RDP-MAX-SESSIONS-HIGH", source, f"maximum concurrent sessions is {max_sessions:g}"))
    if _bool(_lookup(record, "session.clipboard_redirect_enabled")) is True:
        findings.append(_finding("RDP-CLIPBOARD", source, "clipboard redirection is enabled"))
    if _bool(_lookup(record, "session.drive_redirect_enabled")) is True:
        findings.append(_finding("RDP-DRIVE", source, "drive redirection is enabled"))
    if _bool(_lookup(record, "session.printer_redirect_enabled")) is True:
        findings.append(_finding("RDP-PRINTER", source, "printer redirection is enabled"))
    if _bool(_lookup(record, "session.usb_redirect_enabled")) is True:
        findings.append(_finding("RDP-USB", source, "USB / device redirection is enabled"))
    if _bool(_lookup(record, "session.audio_capture_enabled")) is True:
        findings.append(_finding("RDP-AUDIO", source, "audio capture redirection is enabled"))
    if _bool(_lookup(record, "session.reconnect_allowed")) is True:
        findings.append(_finding("RDP-RECONNECT", source, "unrestricted session reconnect is allowed"))

    # ---- VDI / RDS broker governance ----
    if _bool(_lookup(record, "vdi.pool_isolation")) is False:
        findings.append(_finding("RDP-POOL-NO-ISOLATION", source, "VDI / RDS pool lacks tenant or workload isolation"))
    if _bool(_lookup(record, "vdi.template_updated")) is False:
        findings.append(_finding("RDP-TEMPLATE-STALE", source, "golden image / template is not refreshed from patched baseline"))
    if _bool(_lookup(record, "vdi.gateway_auth")) is False:
        findings.append(_finding("RDP-GATEWAY-NO-AUTH", source, "remote desktop gateway does not require authentication"))
    if _bool(_lookup(record, "vdi.mfa_on_gateway")) is False:
        findings.append(_finding("RDP-GATEWAY-NO-MFA", source, "remote desktop gateway does not enforce MFA"))
    if _bool(_lookup(record, "vdi.policy_drift")) is True:
        findings.append(_finding("RDP-POLICY-DRIFT", source, "session policy drift detected between baseline and deployed hosts"))
    if _bool(_lookup(record, "vdi.golden_image_eol")) is True:
        findings.append(_finding("RDP-GOLDEN-IMAGE-EOL", source, "golden image / VDI template runs an end-of-life OS"))

    # ---- monitoring and audit ----
    if _bool(_lookup(record, "monitoring.login_audit_enabled")) is False:
        findings.append(_finding("RDP-LOGIN-AUDIT-OFF", source, "successful remote desktop logons are not audited"))
    if _bool(_lookup(record, "monitoring.failed_login_logging")) is False:
        findings.append(_finding("RDP-FAILED-LOGIN-NO-LOG", source, "failed remote desktop logons are not logged"))
    if _bool(_lookup(record, "monitoring.session_recording_enabled")) is False:
        findings.append(_finding("RDP-NO-SESSION-RECORDING", source, "privileged / remote sessions are not recorded"))
    if _bool(_lookup(record, "monitoring.audit_forwarded_remote")) is False:
        findings.append(_finding("RDP-NO-REMOTE-AUDIT", source, "remote desktop audit logs are not forwarded to a central sink"))
    retention = _number(_lookup(record, "monitoring.retention_days"))
    if retention is not None and retention < 90:
        findings.append(_finding("RDP-RETENTION-SHORT", source, f"audit retention is {retention:g} day(s)"))
    if _bool(_lookup(record, "monitoring.anomaly_alerts_enabled")) is False:
        findings.append(_finding("RDP-NO-ANOMALY-ALERTS", source, "alerts for anomalous remote desktop logons are disabled"))

    # ---- host and client patch lifecycle ----
    if _bool(_lookup(record, "patch.endpoint_eol")) is True:
        findings.append(_finding("RDP-ENDPOINT-EOL", source, "remote desktop host runs an end-of-life operating system"))
    patch_age = _number(_lookup(record, "patch.patch_age_days"))
    if patch_age is not None and patch_age > 30:
        findings.append(_finding("RDP-PATCH-STALE", source, f"host was last patched {patch_age:g} day(s) ago"))
    if _bool(_lookup(record, "patch.client_version_supported")) is False:
        findings.append(_finding("RDP-CLIENT-UNSUPPORTED", source, "RDP / VNC client version is no longer supported"))
    client_age = _number(_lookup(record, "patch.client_patch_age_days"))
    if client_age is not None and client_age > 90:
        findings.append(_finding("RDP-CLIENT-OUTDATED", source, f"client was last updated {client_age:g} day(s) ago"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("RDP-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised remote desktop posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported remote desktop posture.")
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
        print(f"check_remote_desktop_posture: {len(files)} file(s), {records_seen} record(s)")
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
