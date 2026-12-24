#!/usr/bin/env python3
"""Offline heuristic checks for exported network access control (NAC) / 802.1X posture.

Accepted input is a local JSON / JSONL posture export. A record describes one NAC
deployment (Cisco ISE, Aruba ClearPass, FortiNAC, Forescout, PacketFence, FreeRADIUS
or similar) and is intentionally vendor-neutral::

    {
      "nac": "hq-nac",
      "environment": "production",
      "product": "cisco-ise",
      "version": {"supported": true, "eol": false, "patch_age_days": 45,
                  "known_cve_unpatched": false},
      "enforcement": {"wired_dot1x_enforced": true, "wireless_dot1x_enforced": true,
                      "monitor_mode_only": false, "eap_tls_required": true,
                      "peap_mschapv2_allowed": false, "weak_eap_md5": false,
                      "eap_fast_anonymous_provisioning": false,
                      "supplicant_cert_validation": true, "machine_auth_enabled": true,
                      "user_auth_enabled": true, "mab_fallback_open": false,
                      "open_port_mode": false, "legacy_protocols_disabled": true},
      "identity_source": {"ad_integrated": true, "ldap_over_tls": true,
                          "local_accounts_minimal": true, "default_accounts_disabled": true,
                          "admin_portal_mfa": true},
      "radius": {"radius_tls_enabled": true, "radius_shared_secret_weak": false,
                 "radius_accounting_enabled": true, "radius_source_restricted": true,
                 "radius_admin_exposed": false, "radius_eap_cert_valid": true,
                 "eap_cert_expiry_days": 200, "radius_proxy_protected": true,
                 "radius_log_forwarded": true, "mab_uses_same_radius_secret": false,
                 "tacacs_plus_shared_secret_weak": false},
      "authorization": {"dynamic_vlan_enabled": true, "dynamic_acl_enabled": true,
                        "acl_default_deny": true, "change_of_authorization_enabled": true,
                        "coa_secure": true, "guest_to_corporate_segmented": true,
                        "iot_segmented": true, "ot_segmented": true,
                        "least_privilege_policy": true, "wildcard_policy_broad": false,
                        "policy_admin_restricted": true},
      "profiling": {"device_profiling_enabled": true, "mab_unknown_devices_blocked": true,
                    "mab_password_reused": false, "mab_uses_mac_as_password": false,
                    "headless_devices_restricted": true, "posture_assessment_enabled": true,
                    "byod_managed": true, "guest_lifecycle_enabled": true,
                    "guest_portal_tls": true, "guest_portal_unauthenticated_open": false,
                    "sponsor_required": true},
      "monitoring": {"auth_failure_monitoring": true, "excessive_failure_alert": true,
                     "admin_audit_log": true, "audit_retention_days": 365,
                     "config_backup": true, "fail_open_fallback": false,
                     "bypass_account_protected": true,
                     "supplicant_bypass_monitored": true}
    }

The script only parses local exports. It never sends RADIUS / TACACS+ / EAP traffic,
never authenticates, never contacts network devices and never changes policy.
Findings are heuristic candidates for a human reviewer.

Usage:
    python check_nac_posture.py --input nac.json
    python check_nac_posture.py --input ./exports --json --fail-on high
    python check_nac_posture.py --list-rules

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

WRAPPER_KEYS = ("nacs", "records", "deployments", "nac_deployments", "policies", "instances", "environments", "sites")
RECORD_HINTS = {
    "nac",
    "product",
    "environment",
    "version",
    "enforcement",
    "identity_source",
    "radius",
    "authorization",
    "profiling",
    "monitoring",
}

RULES = {
    "NAC-EOL": ("high", "NAC software / appliance version is end-of-life"),
    "NAC-PATCH-STALE": ("medium", "NAC platform is more than 180 days behind on patches"),
    "NAC-UNSUPPORTED": ("medium", "NAC software / platform version is not supported"),
    "NAC-KNOWN-CVE-UNPATCHED": ("high", "a known vulnerability in the NAC platform is unpatched"),
    "NAC-WIRED-NOT-ENFORCED": ("high", "wired 802.1X is not enforced"),
    "NAC-WIRELESS-NOT-ENFORCED": ("high", "wireless 802.1X is not enforced"),
    "NAC-MONITOR-MODE-ONLY": ("high", "802.1X / NAC runs in monitor-only mode"),
    "NAC-NO-EAP-TLS": ("medium", "EAP-TLS is not required"),
    "NAC-PEAP-MSCHAPV2-ALLOWED": ("medium", "PEAP-MSCHAPv2 is still allowed"),
    "NAC-WEAK-EAP-MD5": ("high", "weak EAP-MD5 is enabled"),
    "NAC-EAP-FAST-PAC": ("high", "EAP-FAST with anonymous PAC provisioning is enabled"),
    "NAC-SUPPLICANT-NO-CERT-VALIDATION": ("high", "supplicants do not validate the server certificate"),
    "NAC-NO-MACHINE-AUTH": ("medium", "machine authentication is disabled"),
    "NAC-NO-USER-AUTH": ("medium", "user authentication is disabled"),
    "NAC-MAB-FALLBACK-OPEN": ("high", "MAB fallback is open to unknown devices"),
    "NAC-OPEN-PORT": ("medium", "ports fall open / open-port mode is enabled"),
    "NAC-LEGACY-PROTOCOLS": ("medium", "legacy EAP / 802.1X protocols remain enabled"),
    "NAC-AD-NOT-INTEGRATED": ("medium", "NAC is not integrated with the directory"),
    "NAC-LDAP-PLAINTEXT": ("high", "LDAP identity lookups are not protected by TLS"),
    "NAC-LOCAL-ACCOUNTS-NOT-MINIMAL": ("medium", "local NAC accounts are broader than minimal"),
    "NAC-DEFAULT-ACCOUNTS": ("high", "default or vendor-supplied accounts are still enabled"),
    "NAC-ADMIN-PORTAL-NO-MFA": ("high", "NAC administration portal does not enforce MFA"),
    "NAC-RADIUS-TLS-OFF": ("medium", "RADIUS / EAP transport is not protected by TLS"),
    "NAC-RADIUS-SHARED-SECRET-WEAK": ("high", "RADIUS shared secret is weak or default"),
    "NAC-RADIUS-NO-ACCOUNTING": ("medium", "RADIUS accounting is disabled"),
    "NAC-RADIUS-SOURCE-UNRESTRICTED": ("medium", "RADIUS clients / sources are not restricted"),
    "NAC-RADIUS-ADMIN-EXPOSED": ("high", "RADIUS / NAC management interface is publicly reachable"),
    "NAC-EAP-CERT-INVALID": ("high", "RADIUS server certificate for EAP is invalid or untrusted"),
    "NAC-EAP-CERT-EXPIRY-SOON": ("medium", "RADIUS EAP certificate expires within 30 days"),
    "NAC-RADIUS-PROXY-UNPROTECTED": ("medium", "RADIUS proxy / inter-server traffic is not protected"),
    "NAC-RADIUS-LOG-NOT-FORWARDED": ("low", "RADIUS / NAC logs are not forwarded to a central sink"),
    "NAC-MAB-SAME-RADIUS-SECRET": ("medium", "MAB uses the same RADIUS shared secret as users"),
    "NAC-TACACS-SHARED-SECRET-WEAK": ("medium", "TACACS+ shared secret is weak or default"),
    "NAC-NO-DYNAMIC-VLAN": ("medium", "dynamic VLAN assignment is not used"),
    "NAC-NO-DYNAMIC-ACL": ("medium", "dynamic ACL / downloadable ACL is not used"),
    "NAC-ACL-DEFAULT-ALLOW": ("medium", "posture / authorization ACL default is allow"),
    "NAC-NO-COA": ("medium", "change of authorization (CoA) is not enabled"),
    "NAC-COA-UNSECURE": ("medium", "CoA / RADIUS dynamic authorization is not protected"),
    "NAC-GUEST-NOT-SEGMENTED": ("high", "guest network is not segmented from the corporate network"),
    "NAC-IOT-NOT-SEGMENTED": ("medium", "IoT devices are not segmented"),
    "NAC-OT-NOT-SEGMENTED": ("medium", "OT devices are not segmented"),
    "NAC-LEAST-PRIVILEGE-POLICY-WEAK": ("medium", "authorization policy is not least-privilege / default-deny"),
    "NAC-WILDCARD-POLICY": ("medium", "wildcard / any-any authorization rules exist"),
    "NAC-POLICY-ADMIN-BROAD": ("medium", "NAC policy administration is not restricted"),
    "NAC-NO-PROFILING": ("medium", "device profiling is disabled"),
    "NAC-MAB-UNKNOWN-ALLOWED": ("high", "unknown devices are allowed through MAB"),
    "NAC-MAB-PASSWORD-REUSED": ("high", "MAB passwords are reused across devices"),
    "NAC-MAB-MAC-AS-PASSWORD": ("high", "MAB uses the MAC address as the password"),
    "NAC-HEADLESS-UNRESTRICTED": ("medium", "headless devices are not restricted to specific ports / policy"),
    "NAC-NO-POSTURE-ASSESSMENT": ("medium", "posture assessment is not enabled"),
    "NAC-BYOD-UNMANAGED": ("medium", "BYOD onboarding is not managed"),
    "NAC-GUEST-LIFECYCLE-UNBOUNDED": ("medium", "guest account / portal lifecycle is unbounded"),
    "NAC-GUEST-PORTAL-NO-TLS": ("high", "guest portal is served without TLS"),
    "NAC-GUEST-PORTAL-OPEN": ("high", "guest portal allows unauthenticated / open access"),
    "NAC-GUEST-NO-SPONSOR": ("medium", "guest sponsorship / approval is not required"),
    "NAC-NO-AUTH-FAILURE-MONITORING": ("medium", "authentication failures are not monitored"),
    "NAC-NO-EXCESSIVE-FAILURE-ALERT": ("medium", "excessive authentication failures do not raise alerts"),
    "NAC-NO-ADMIN-AUDIT-LOG": ("medium", "NAC administrator audit logging is disabled"),
    "NAC-AUDIT-RETENTION-SHORT": ("low", "NAC audit retention is shorter than 180 days"),
    "NAC-NO-CONFIG-BACKUP": ("medium", "NAC configuration is not backed up"),
    "NAC-FAIL-OPEN-FALLBACK": ("high", "NAC falls open when the policy server is unavailable"),
    "NAC-BYPASS-ACCOUNT-UNPROTECTED": ("high", "bypass / critical-auth accounts are not protected"),
    "NAC-SUPPLICANT-BYPASS-UNMONITORED": ("medium", "supplicant bypass / monitor-mode exceptions are not monitored"),
    "NAC-INCOMPLETE-POSTURE": ("info", "one or more core NAC posture fields are missing or unknown"),
}

BOOL_RULES = (
    ("NAC-EOL", "version.eol", True),
    ("NAC-UNSUPPORTED", "version.supported", False),
    ("NAC-KNOWN-CVE-UNPATCHED", "version.known_cve_unpatched", True),
    ("NAC-WIRED-NOT-ENFORCED", "enforcement.wired_dot1x_enforced", False),
    ("NAC-WIRELESS-NOT-ENFORCED", "enforcement.wireless_dot1x_enforced", False),
    ("NAC-MONITOR-MODE-ONLY", "enforcement.monitor_mode_only", True),
    ("NAC-NO-EAP-TLS", "enforcement.eap_tls_required", False),
    ("NAC-PEAP-MSCHAPV2-ALLOWED", "enforcement.peap_mschapv2_allowed", True),
    ("NAC-WEAK-EAP-MD5", "enforcement.weak_eap_md5", True),
    ("NAC-EAP-FAST-PAC", "enforcement.eap_fast_anonymous_provisioning", True),
    ("NAC-SUPPLICANT-NO-CERT-VALIDATION", "enforcement.supplicant_cert_validation", False),
    ("NAC-NO-MACHINE-AUTH", "enforcement.machine_auth_enabled", False),
    ("NAC-NO-USER-AUTH", "enforcement.user_auth_enabled", False),
    ("NAC-MAB-FALLBACK-OPEN", "enforcement.mab_fallback_open", True),
    ("NAC-OPEN-PORT", "enforcement.open_port_mode", True),
    ("NAC-LEGACY-PROTOCOLS", "enforcement.legacy_protocols_disabled", False),
    ("NAC-AD-NOT-INTEGRATED", "identity_source.ad_integrated", False),
    ("NAC-LDAP-PLAINTEXT", "identity_source.ldap_over_tls", False),
    ("NAC-LOCAL-ACCOUNTS-NOT-MINIMAL", "identity_source.local_accounts_minimal", False),
    ("NAC-DEFAULT-ACCOUNTS", "identity_source.default_accounts_disabled", False),
    ("NAC-ADMIN-PORTAL-NO-MFA", "identity_source.admin_portal_mfa", False),
    ("NAC-RADIUS-TLS-OFF", "radius.radius_tls_enabled", False),
    ("NAC-RADIUS-SHARED-SECRET-WEAK", "radius.radius_shared_secret_weak", True),
    ("NAC-RADIUS-NO-ACCOUNTING", "radius.radius_accounting_enabled", False),
    ("NAC-RADIUS-SOURCE-UNRESTRICTED", "radius.radius_source_restricted", False),
    ("NAC-RADIUS-ADMIN-EXPOSED", "radius.radius_admin_exposed", True),
    ("NAC-EAP-CERT-INVALID", "radius.radius_eap_cert_valid", False),
    ("NAC-RADIUS-PROXY-UNPROTECTED", "radius.radius_proxy_protected", False),
    ("NAC-RADIUS-LOG-NOT-FORWARDED", "radius.radius_log_forwarded", False),
    ("NAC-MAB-SAME-RADIUS-SECRET", "radius.mab_uses_same_radius_secret", True),
    ("NAC-TACACS-SHARED-SECRET-WEAK", "radius.tacacs_plus_shared_secret_weak", True),
    ("NAC-NO-DYNAMIC-VLAN", "authorization.dynamic_vlan_enabled", False),
    ("NAC-NO-DYNAMIC-ACL", "authorization.dynamic_acl_enabled", False),
    ("NAC-ACL-DEFAULT-ALLOW", "authorization.acl_default_deny", False),
    ("NAC-NO-COA", "authorization.change_of_authorization_enabled", False),
    ("NAC-COA-UNSECURE", "authorization.coa_secure", False),
    ("NAC-GUEST-NOT-SEGMENTED", "authorization.guest_to_corporate_segmented", False),
    ("NAC-IOT-NOT-SEGMENTED", "authorization.iot_segmented", False),
    ("NAC-OT-NOT-SEGMENTED", "authorization.ot_segmented", False),
    ("NAC-LEAST-PRIVILEGE-POLICY-WEAK", "authorization.least_privilege_policy", False),
    ("NAC-WILDCARD-POLICY", "authorization.wildcard_policy_broad", True),
    ("NAC-POLICY-ADMIN-BROAD", "authorization.policy_admin_restricted", False),
    ("NAC-NO-PROFILING", "profiling.device_profiling_enabled", False),
    ("NAC-MAB-UNKNOWN-ALLOWED", "profiling.mab_unknown_devices_blocked", False),
    ("NAC-MAB-PASSWORD-REUSED", "profiling.mab_password_reused", True),
    ("NAC-MAB-MAC-AS-PASSWORD", "profiling.mab_uses_mac_as_password", True),
    ("NAC-HEADLESS-UNRESTRICTED", "profiling.headless_devices_restricted", False),
    ("NAC-NO-POSTURE-ASSESSMENT", "profiling.posture_assessment_enabled", False),
    ("NAC-BYOD-UNMANAGED", "profiling.byod_managed", False),
    ("NAC-GUEST-LIFECYCLE-UNBOUNDED", "profiling.guest_lifecycle_enabled", False),
    ("NAC-GUEST-PORTAL-NO-TLS", "profiling.guest_portal_tls", False),
    ("NAC-GUEST-PORTAL-OPEN", "profiling.guest_portal_unauthenticated_open", True),
    ("NAC-GUEST-NO-SPONSOR", "profiling.sponsor_required", False),
    ("NAC-NO-AUTH-FAILURE-MONITORING", "monitoring.auth_failure_monitoring", False),
    ("NAC-NO-EXCESSIVE-FAILURE-ALERT", "monitoring.excessive_failure_alert", False),
    ("NAC-NO-ADMIN-AUDIT-LOG", "monitoring.admin_audit_log", False),
    ("NAC-NO-CONFIG-BACKUP", "monitoring.config_backup", False),
    ("NAC-FAIL-OPEN-FALLBACK", "monitoring.fail_open_fallback", True),
    ("NAC-BYPASS-ACCOUNT-UNPROTECTED", "monitoring.bypass_account_protected", False),
    ("NAC-SUPPLICANT-BYPASS-UNMONITORED", "monitoring.supplicant_bypass_monitored", False),
)

THRESHOLD_RULES = (
    ("NAC-PATCH-STALE", "version.patch_age_days", "gt", 180, "NAC patch age is {value:g} day(s)"),
    ("NAC-EAP-CERT-EXPIRY-SOON", "radius.eap_cert_expiry_days", "lt", 30, "EAP certificate expires in {value:g} day(s)"),
    ("NAC-AUDIT-RETENTION-SHORT", "monitoring.audit_retention_days", "lt", 180, "NAC audit retention is {value:g} day(s)"),
)

REQUIRED_CORE = (
    ("enforcement.wired_dot1x_enforced", ("enforcement.wired_dot1x_enforced",)),
    ("enforcement.eap_tls_required", ("enforcement.eap_tls_required",)),
    ("identity_source.admin_portal_mfa", ("identity_source.admin_portal_mfa",)),
    ("radius.radius_tls_enabled", ("radius.radius_tls_enabled",)),
    ("authorization.guest_to_corporate_segmented", ("authorization.guest_to_corporate_segmented",)),
    ("monitoring.fail_open_fallback", ("monitoring.fail_open_fallback",)),
)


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


def _compare(value: float, op: str, limit: float) -> bool:
    if op == "gt":
        return value > limit
    if op == "lt":
        return value < limit
    raise ValueError(f"unsupported comparison: {op}")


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
    for rule, path, trigger in BOOL_RULES:
        if _bool(_lookup(record, path)) is trigger:
            findings.append(_finding(rule, source, RULES[rule][1]))
    for rule, path, op, limit, template in THRESHOLD_RULES:
        value = _number(_lookup(record, path))
        if value is not None and _compare(value, op, limit):
            findings.append(_finding(rule, source, template.format(value=value)))
    missing = [label for label, paths in REQUIRED_CORE if _unknown(_lookup(record, *paths))]
    if missing:
        findings.append(_finding("NAC-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised NAC posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported NAC / 802.1X posture.")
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
        print(f"check_nac_posture: {len(files)} file(s), {records_seen} record(s)")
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
