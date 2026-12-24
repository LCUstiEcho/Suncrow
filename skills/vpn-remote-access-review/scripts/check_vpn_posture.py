#!/usr/bin/env python3
"""Offline heuristic checks for exported VPN / remote-access gateway posture.

Accepted input is a local JSON / JSONL posture export. A record describes one VPN gateway
(or remote-access concentrator) and is intentionally vendor-neutral::

    {
      "gateway": "corp-vpn-1",
      "environment": "production",
      "product": "ikev2",
      "exposure": {"internet_exposed": true, "admin_interface_public": false,
                   "management_interface_public": false, "admin_source_restricted": true,
                   "admin_mfa": true, "portal_https_only": true,
                   "portal_tls_min_version": "1.2", "self_signed_certificate": false,
                   "certificate_expiry_days": 120},
      "ike": {"version": "ikev2", "aggressive_mode": false, "psk_used": false,
              "default_psk": false, "weak_encryption": false, "weak_integrity": false,
              "dh_group_min": 14, "certificate_auth": true},
      "ipsec": {"pfs": true, "weak_encryption": false, "weak_integrity": false,
                "traffic_selector_wide": false},
      "legacy": {"pptp_enabled": false, "l2tp_without_ipsec": false,
                 "ikev1_enabled": false, "sslvpn_tls10": false},
      "remote_access": {"enabled": true, "split_tunnel": false, "client_isolation": true,
                        "device_posture_check": true, "per_user_acl": true,
                        "session_timeout_minutes": 480, "max_sessions_per_user": 2,
                        "dns_leak_protection": true, "always_on": true},
      "auth": {"mfa_required": true, "password_only": false, "local_accounts_enabled": false,
               "default_accounts_enabled": false, "sso_integrated": true,
               "lockout_threshold": 5, "password_policy_strong": true,
               "certificate_revocation_checked": true},
      "patches": {"firmware_eol": false, "firmware_age_days": 60,
                  "known_vulnerable_build": false, "client_auto_update": true,
                  "client_eol": false},
      "audit": {"auth_logging": true, "admin_logging": true,
                "log_forwarded_remote": true, "session_logging": true}
    }

The script only parses local exports. It never connects to a gateway, starts an IKE or TLS
handshake, authenticates, enumerates users, guesses credentials or modifies configuration.
Findings are heuristic candidates for a human reviewer who also reads the gateway configuration.

Usage:
    python check_vpn_posture.py --input vpn-gateways.json
    python check_vpn_posture.py --input ./exports --json --fail-on high
    python check_vpn_posture.py --list-rules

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
WEAK_TLS_VERSIONS = {"1.0", "1.1", "tls1.0", "tls1.1", "tlsv1", "tlsv1.0", "tlsv1.1", "sslv3", "ssl3", "ssl3.0"}

WRAPPER_KEYS = ("gateways", "records", "vpn_gateways", "vpn", "devices", "instances", "firewalls", "concentrators")
RECORD_HINTS = {
    "gateway",
    "name",
    "environment",
    "product",
    "exposure",
    "ike",
    "ipsec",
    "legacy",
    "remote_access",
    "auth",
    "patches",
    "audit",
}

RULES = {
    "VPN-ADMIN-INTERFACE-PUBLIC": ("high", "admin interface is reachable from the internet"),
    "VPN-MANAGEMENT-INTERFACE-PUBLIC": ("high", "management interface (SSH / API) is reachable from the internet"),
    "VPN-ADMIN-NO-MFA": ("high", "administrator access does not require MFA"),
    "VPN-ADMIN-SOURCE-UNRESTRICTED": ("medium", "administrator access is not restricted to trusted sources"),
    "VPN-PORTAL-PLAINTEXT": ("high", "the user portal does not enforce HTTPS"),
    "VPN-TLS-WEAK": ("medium", "portal TLS minimum version is below 1.2"),
    "VPN-SELF-SIGNED-CERT": ("medium", "portal or management certificate is self-signed / untrusted"),
    "VPN-CERT-EXPIRY-SOON": ("medium", "gateway certificate expires within 30 days"),
    "VPN-LEGACY-PPTP-ENABLED": ("high", "PPTP is enabled"),
    "VPN-L2TP-NO-IPSEC": ("high", "L2TP is enabled without IPsec"),
    "VPN-IKEV1-ENABLED": ("medium", "IKEv1 is enabled"),
    "VPN-AGGRESSIVE-MODE": ("high", "IKE aggressive mode is enabled"),
    "VPN-PSK-AUTH": ("medium", "pre-shared key authentication is used"),
    "VPN-DEFAULT-PSK": ("high", "a default or shared pre-shared key is configured"),
    "VPN-WEAK-IKE-CRYPTO": ("high", "weak IKE encryption or integrity algorithm is enabled"),
    "VPN-WEAK-DH-GROUP": ("high", "IKE Diffie-Hellman group is below group 14"),
    "VPN-NO-CERT-AUTH": ("medium", "certificate-based IKE authentication is disabled"),
    "VPN-IPSEC-NO-PFS": ("medium", "IPsec perfect forward secrecy is disabled"),
    "VPN-IPSEC-WEAK-CRYPTO": ("high", "weak IPsec encryption or integrity algorithm is enabled"),
    "VPN-WIDE-TRAFFIC-SELECTOR": ("medium", "IPsec traffic selectors cover all traffic / subnets"),
    "VPN-SSLVPN-TLS10": ("high", "SSL VPN still accepts TLS 1.0 / legacy protocols"),
    "VPN-SPLIT-TUNNEL": ("medium", "split tunneling is enabled for remote clients"),
    "VPN-CLIENT-ISOLATION-OFF": ("medium", "client-to-client isolation is disabled"),
    "VPN-NO-DEVICE-POSTURE": ("medium", "remote access does not check device posture"),
    "VPN-NO-PER-USER-ACL": ("medium", "remote access has no per-user / per-group ACL"),
    "VPN-SESSION-TIMEOUT-MISSING": ("low", "session timeout is missing, zero or above 24 hours"),
    "VPN-UNLIMITED-CONCURRENT-SESSIONS": ("low", "per-user concurrent session limit is missing or too high"),
    "VPN-NO-DNS-LEAK-PROTECTION": ("low", "DNS leak protection is disabled"),
    "VPN-ALWAYS-ON-OFF": ("low", "Always-On / forced tunnel is disabled"),
    "VPN-MFA-MISSING": ("high", "MFA is not required, or password-only login is allowed"),
    "VPN-LOCAL-ACCOUNTS-ENABLED": ("medium", "local gateway accounts are enabled"),
    "VPN-DEFAULT-ACCOUNTS": ("high", "default or built-in accounts are enabled"),
    "VPN-NO-LOCKOUT": ("medium", "login lockout / rate limiting is missing or too permissive"),
    "VPN-WEAK-PASSWORD-POLICY": ("medium", "password policy is not strong"),
    "VPN-NO-CERT-REVOCATION": ("medium", "client / gateway certificate revocation is not checked"),
    "VPN-NO-SSO": ("low", "remote access is not integrated with SSO / IdP"),
    "VPN-FIRMWARE-EOL": ("high", "gateway firmware is end-of-life"),
    "VPN-FIRMWARE-STALE": ("medium", "gateway firmware is older than 365 days"),
    "VPN-KNOWN-VULNERABLE-BUILD": ("high", "gateway build is flagged as known-vulnerable"),
    "VPN-CLIENT-AUTO-UPDATE-OFF": ("low", "VPN client auto-update is disabled"),
    "VPN-CLIENT-EOL": ("medium", "VPN client version is end-of-life"),
    "VPN-AUTH-LOGGING-OFF": ("low", "authentication events are not audit-logged"),
    "VPN-ADMIN-LOGGING-OFF": ("low", "administrator actions are not audit-logged"),
    "VPN-LOG-NOT-FORWARDED": ("low", "logs are not forwarded to a remote / central log platform"),
    "VPN-SESSION-LOGGING-OFF": ("low", "session events are not audit-logged"),
    "VPN-INCOMPLETE-POSTURE": ("info", "one or more core VPN posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("exposure.portal_https_only", ("exposure.portal_https_only",)),
    ("ike.version", ("ike.version", "ike.protocol")),
    ("ipsec.pfs", ("ipsec.pfs",)),
    ("remote_access.split_tunnel", ("remote_access.split_tunnel",)),
    ("auth.mfa_required", ("auth.mfa_required",)),
    ("audit.auth_logging", ("audit.auth_logging",)),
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
        if low in {"1", "true", "yes", "on", "enabled", "required", "strict", "mandatory"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "public", "open", "optional"}:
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
        if low in {"", "none", "null", "unlimited", "infinite"}:
            return 0.0
        try:
            return float(low)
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

    # ---- exposure / management plane ----
    if _bool(_lookup(record, "exposure.admin_interface_public", "exposure.admin_public")) is True:
        findings.append(_finding("VPN-ADMIN-INTERFACE-PUBLIC", source, "admin interface is publicly reachable"))
    if _bool(_lookup(record, "exposure.management_interface_public", "exposure.mgmt_public")) is True:
        findings.append(_finding("VPN-MANAGEMENT-INTERFACE-PUBLIC", source, "management interface is publicly reachable"))
    if _bool(_lookup(record, "exposure.admin_mfa", "auth.admin_mfa")) is False:
        findings.append(_finding("VPN-ADMIN-NO-MFA", source, "administrator access does not require MFA"))
    if _bool(_lookup(record, "exposure.admin_source_restricted", "exposure.admin_source_allowlist")) is False:
        findings.append(_finding("VPN-ADMIN-SOURCE-UNRESTRICTED", source, "administrator access is not source-restricted"))
    if _bool(_lookup(record, "exposure.portal_https_only", "exposure.https_only")) is False:
        findings.append(_finding("VPN-PORTAL-PLAINTEXT", source, "user portal does not enforce HTTPS"))
    tls_min = _text(_lookup(record, "exposure.portal_tls_min_version", "exposure.tls_min_version")).lower()
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("VPN-TLS-WEAK", source, f"portal TLS minimum version is {tls_min!r}"))
    if _bool(_lookup(record, "exposure.self_signed_certificate", "exposure.self_signed")) is True:
        findings.append(_finding("VPN-SELF-SIGNED-CERT", source, "certificate is self-signed / untrusted"))
    expiry = _number(_lookup(record, "exposure.certificate_expiry_days", "exposure.cert_expiry_days"))
    if expiry is not None and expiry <= 30:
        findings.append(_finding("VPN-CERT-EXPIRY-SOON", source, f"certificate expires in {expiry:g} day(s)"))

    # ---- legacy protocols / IKE / IPsec ----
    if _bool(_lookup(record, "legacy.pptp_enabled", "legacy.pptp")) is True:
        findings.append(_finding("VPN-LEGACY-PPTP-ENABLED", source, "PPTP is enabled"))
    if _bool(_lookup(record, "legacy.l2tp_without_ipsec", "legacy.raw_l2tp")) is True:
        findings.append(_finding("VPN-L2TP-NO-IPSEC", source, "L2TP is enabled without IPsec"))
    ike_version = _text(_lookup(record, "ike.version", "ike.protocol")).lower()
    if ike_version in {"ikev1", "ikev1.0", "1", "v1"} or _bool(_lookup(record, "legacy.ikev1_enabled")) is True:
        findings.append(_finding("VPN-IKEV1-ENABLED", source, f"IKEv1 is enabled (version={ike_version or 'ikev1'!r})"))
    if _bool(_lookup(record, "ike.aggressive_mode")) is True:
        findings.append(_finding("VPN-AGGRESSIVE-MODE", source, "IKE aggressive mode is enabled"))
    auth_method = _text(_lookup(record, "ike.auth_method")).lower()
    if _bool(_lookup(record, "ike.psk_used", "ike.psk")) is True or auth_method == "psk":
        findings.append(_finding("VPN-PSK-AUTH", source, "pre-shared key authentication is used"))
    if _bool(_lookup(record, "ike.default_psk", "ike.shared_psk")) is True:
        findings.append(_finding("VPN-DEFAULT-PSK", source, "a default or shared pre-shared key is configured"))
    if _bool(_lookup(record, "ike.weak_encryption")) is True or _bool(_lookup(record, "ike.weak_integrity")) is True:
        findings.append(_finding("VPN-WEAK-IKE-CRYPTO", source, "weak IKE encryption or integrity algorithm is enabled"))
    dh_group = _number(_lookup(record, "ike.dh_group_min", "ike.dh_group"))
    if dh_group is not None and dh_group < 14:
        findings.append(_finding("VPN-WEAK-DH-GROUP", source, f"IKE DH group minimum is {dh_group:g} (< 14)"))
    if _bool(_lookup(record, "ike.certificate_auth")) is False:
        findings.append(_finding("VPN-NO-CERT-AUTH", source, "certificate-based IKE authentication is disabled"))
    if _bool(_lookup(record, "ipsec.pfs")) is False:
        findings.append(_finding("VPN-IPSEC-NO-PFS", source, "IPsec perfect forward secrecy is disabled"))
    if _bool(_lookup(record, "ipsec.weak_encryption")) is True or _bool(_lookup(record, "ipsec.weak_integrity")) is True:
        findings.append(_finding("VPN-IPSEC-WEAK-CRYPTO", source, "weak IPsec encryption or integrity algorithm is enabled"))
    if _bool(_lookup(record, "ipsec.traffic_selector_wide", "ipsec.any_any")) is True:
        findings.append(_finding("VPN-WIDE-TRAFFIC-SELECTOR", source, "IPsec traffic selectors cover all traffic"))
    if _bool(_lookup(record, "legacy.sslvpn_tls10", "legacy.tls10_enabled")) is True:
        findings.append(_finding("VPN-SSLVPN-TLS10", source, "SSL VPN still accepts TLS 1.0 / legacy protocols"))

    # ---- client & remote-access controls ----
    if _bool(_lookup(record, "remote_access.split_tunnel")) is True:
        findings.append(_finding("VPN-SPLIT-TUNNEL", source, "split tunneling is enabled"))
    if _bool(_lookup(record, "remote_access.client_isolation")) is False:
        findings.append(_finding("VPN-CLIENT-ISOLATION-OFF", source, "client-to-client isolation is disabled"))
    if _bool(_lookup(record, "remote_access.device_posture_check", "remote_access.posture_check")) is False:
        findings.append(_finding("VPN-NO-DEVICE-POSTURE", source, "device posture check is disabled"))
    if _bool(_lookup(record, "remote_access.per_user_acl", "remote_access.per_user_acl_enabled")) is False:
        findings.append(_finding("VPN-NO-PER-USER-ACL", source, "no per-user / per-group ACL"))
    timeout = _number(_lookup(record, "remote_access.session_timeout_minutes", "remote_access.idle_timeout_minutes"))
    if timeout is not None and (timeout <= 0 or timeout > 1440):
        findings.append(_finding("VPN-SESSION-TIMEOUT-MISSING", source, f"session timeout is {timeout:g} minute(s)"))
    max_sessions = _number(_lookup(record, "remote_access.max_sessions_per_user", "remote_access.max_sessions"))
    if max_sessions is not None and (max_sessions <= 0 or max_sessions > 5):
        findings.append(_finding("VPN-UNLIMITED-CONCURRENT-SESSIONS", source, f"max sessions per user is {max_sessions:g}"))
    if _bool(_lookup(record, "remote_access.dns_leak_protection")) is False:
        findings.append(_finding("VPN-NO-DNS-LEAK-PROTECTION", source, "DNS leak protection is disabled"))
    if _bool(_lookup(record, "remote_access.always_on")) is False:
        findings.append(_finding("VPN-ALWAYS-ON-OFF", source, "Always-On / forced tunnel is disabled"))

    # ---- authentication & accounts ----
    if _bool(_lookup(record, "auth.mfa_required")) is False or _bool(_lookup(record, "auth.password_only")) is True:
        findings.append(_finding("VPN-MFA-MISSING", source, "MFA is not required or password-only login is allowed"))
    if _bool(_lookup(record, "auth.local_accounts_enabled")) is True:
        findings.append(_finding("VPN-LOCAL-ACCOUNTS-ENABLED", source, "local gateway accounts are enabled"))
    if _bool(_lookup(record, "auth.default_accounts_enabled")) is True:
        findings.append(_finding("VPN-DEFAULT-ACCOUNTS", source, "default or built-in accounts are enabled"))
    lockout = _number(_lookup(record, "auth.lockout_threshold"))
    if lockout is not None and (lockout <= 0 or lockout > 10):
        findings.append(_finding("VPN-NO-LOCKOUT", source, f"lockout threshold is {lockout:g}"))
    if _bool(_lookup(record, "auth.password_policy_strong")) is False:
        findings.append(_finding("VPN-WEAK-PASSWORD-POLICY", source, "password policy is not strong"))
    if _bool(_lookup(record, "auth.certificate_revocation_checked")) is False:
        findings.append(_finding("VPN-NO-CERT-REVOCATION", source, "certificate revocation is not checked"))
    if _bool(_lookup(record, "auth.sso_integrated")) is False:
        findings.append(_finding("VPN-NO-SSO", source, "not integrated with SSO / IdP"))

    # ---- patches & clients ----
    if _bool(_lookup(record, "patches.firmware_eol")) is True:
        findings.append(_finding("VPN-FIRMWARE-EOL", source, "gateway firmware is end-of-life"))
    age = _number(_lookup(record, "patches.firmware_age_days"))
    if age is not None and age > 365:
        findings.append(_finding("VPN-FIRMWARE-STALE", source, f"gateway firmware is {age:g} day(s) old"))
    if _bool(_lookup(record, "patches.known_vulnerable_build")) is True:
        findings.append(_finding("VPN-KNOWN-VULNERABLE-BUILD", source, "gateway build is flagged as known-vulnerable"))
    if _bool(_lookup(record, "patches.client_auto_update")) is False:
        findings.append(_finding("VPN-CLIENT-AUTO-UPDATE-OFF", source, "VPN client auto-update is disabled"))
    if _bool(_lookup(record, "patches.client_eol")) is True:
        findings.append(_finding("VPN-CLIENT-EOL", source, "VPN client version is end-of-life"))

    # ---- audit ----
    if _bool(_lookup(record, "audit.auth_logging")) is False:
        findings.append(_finding("VPN-AUTH-LOGGING-OFF", source, "authentication events are not audit-logged"))
    if _bool(_lookup(record, "audit.admin_logging")) is False:
        findings.append(_finding("VPN-ADMIN-LOGGING-OFF", source, "administrator actions are not audit-logged"))
    if _bool(_lookup(record, "audit.log_forwarded_remote")) is False:
        findings.append(_finding("VPN-LOG-NOT-FORWARDED", source, "logs are not forwarded to a remote log platform"))
    if _bool(_lookup(record, "audit.session_logging")) is False:
        findings.append(_finding("VPN-SESSION-LOGGING-OFF", source, "session events are not audit-logged"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("VPN-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised VPN posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported VPN / remote-access posture.")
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
        print(f"check_vpn_posture: {len(files)} file(s), {records_seen} record(s)")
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
