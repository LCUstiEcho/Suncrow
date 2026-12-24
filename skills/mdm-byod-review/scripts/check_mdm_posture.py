#!/usr/bin/env python3
"""Offline heuristic checks for exported mobile device management (MDM) / BYOD posture.

Accepted input is a local JSON / JSONL posture export. A record describes one MDM
tenant / deployment (Intune, Jamf, Workspace ONE, MobileIron or similar) and is
intentionally vendor-neutral::

    {
      "mdm": "corp-mdm",
      "environment": "production",
      "product": "intune",
      "version": {"supported": true, "eol": false, "patch_age_days": 30},
      "enrollment": {"personal_enrollment_unrestricted": false, "work_profile_used": true,
                     "ios_supervised_required": true, "enrollment_token_secured": true,
                     "jailbroken_device_enrolled": false, "rooted_device_enrolled": false},
      "compliance": {"passcode_required": true, "passcode_min_length": 6,
                     "encryption_required": true, "jailbreak_detection": true,
                     "root_detection": true, "min_os_version_enforced": true,
                     "os_patch_max_age_days": 14, "device_threat_protection": true,
                     "compliance_failure_blocked": true},
      "conditional_access": {"conditional_access_enabled": true,
                             "require_compliant_device": true, "require_mfa": true,
                             "block_jailbroken": true, "block_rooted": true,
                             "app_protection_required": true, "legacy_auth_blocked": true},
      "apps": {"app_allowlist": true, "sideloading_blocked": true,
               "unknown_sources_allowed": false, "managed_google_play": true,
               "app_protection_policy_enabled": true, "app_data_encrypted": true,
               "app_copy_paste_blocked": true, "app_save_as_blocked": true,
               "app_backup_blocked": true, "app_wipe_on_unenroll": true},
      "data_protection": {"work_profile_isolated": true, "usb_data_transfer_blocked": true,
                          "clipboard_blocked": true, "selective_wipe": true,
                          "full_wipe_corporate_owned": true, "personal_wipe_restricted": true,
                          "device_backup_blocked": true},
      "profiles": {"wifi_profile_secured": true, "wifi_psk_shared": false,
                   "vpn_per_app": true, "vpn_managed": true, "vpn_traffic_prevented": true,
                   "certificate_distributed": true, "certificate_expiry_days": 90},
      "lifecycle": {"remote_wipe_enabled": true, "retire_device_enabled": true,
                    "lost_device_process": true, "wipe_approval_required": true,
                    "unenroll_on_leave": true, "stale_device_cleanup": true,
                    "offboarding_automated": true},
      "governance": {"admin_mfa_required": true, "admin_roles_broad": false,
                     "admin_public_exposed": false, "default_accounts_disabled": true,
                     "audit_logging": true, "audit_retention_days": 365},
      "monitoring": {"compliance_drift_alert": true, "jailbreak_alert": true,
                     "detection_time_hours": 12}
    }

The script only parses local exports. It never connects to an MDM service, never enrols
or wipes a device, never changes a policy and never reads device contents.
Findings are heuristic candidates for a human reviewer.

Usage:
    python check_mdm_posture.py --input mdm.json
    python check_mdm_posture.py --input ./exports --json --fail-on high
    python check_mdm_posture.py --list-rules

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

WRAPPER_KEYS = ("mdms", "records", "tenants", "deployments", "environments", "instances", "fleets", "policies")
RECORD_HINTS = {
    "mdm",
    "product",
    "environment",
    "version",
    "enrollment",
    "compliance",
    "conditional_access",
    "apps",
    "data_protection",
    "profiles",
    "lifecycle",
    "governance",
    "monitoring",
}

RULES = {
    "MDM-EOL": ("high", "MDM / mobility platform version is end-of-life"),
    "MDM-PATCH-STALE": ("medium", "MDM service / connector is more than 180 days behind on patches"),
    "MDM-UNSUPPORTED": ("medium", "MDM / mobility platform version is not supported"),
    "MDM-PERSONAL-ENROLLMENT-UNRESTRICTED": ("high", "unrestricted personal (BYOD) enrollment is allowed"),
    "MDM-NO-WORK-PROFILE": ("medium", "Android work profile / container separation is not used"),
    "MDM-IOS-NOT-SUPERVISED": ("medium", "iOS devices are not supervised"),
    "MDM-ENROLLMENT-TOKEN-UNSECURED": ("high", "enrollment token / DEP / bulk enrollment credentials are not secured"),
    "MDM-JAILBROKEN-ENROLLED": ("high", "jailbroken devices are allowed to enrol / remain enrolled"),
    "MDM-ROOTED-ENROLLED": ("high", "rooted devices are allowed to enrol / remain enrolled"),
    "MDM-NO-PASSCODE": ("high", "device passcode is not required"),
    "MDM-PASSCODE-SHORT": ("medium", "device passcode minimum length is below 6"),
    "MDM-NO-ENCRYPTION": ("high", "device encryption is not required"),
    "MDM-NO-JAILBREAK-DETECTION": ("high", "jailbreak detection is disabled"),
    "MDM-NO-ROOT-DETECTION": ("high", "root detection is disabled"),
    "MDM-NO-MIN-OS": ("medium", "minimum OS version is not enforced"),
    "MDM-OS-PATCH-LAG": ("medium", "OS patch level is allowed to fall more than 30 days behind"),
    "MDM-NO-THREAT-PROTECTION": ("medium", "mobile threat defense / device threat protection is disabled"),
    "MDM-COMPLIANCE-NOT-BLOCKING": ("high", "compliance failure does not block access"),
    "MDM-CA-ABSENT": ("high", "conditional access / device-based access control is not enabled"),
    "MDM-CA-NO-COMPLIANT-DEVICE": ("high", "conditional access does not require a compliant device"),
    "MDM-CA-NO-MFA": ("high", "conditional access does not require MFA"),
    "MDM-CA-NO-JAILBREAK-BLOCK": ("medium", "conditional access does not block jailbroken devices"),
    "MDM-CA-NO-ROOT-BLOCK": ("medium", "conditional access does not block rooted devices"),
    "MDM-CA-NO-APP-PROTECTION": ("medium", "conditional access does not require an app protection policy"),
    "MDM-LEGACY-AUTH-ALLOWED": ("high", "legacy authentication protocols remain allowed"),
    "MDM-NO-APP-ALLOWLIST": ("medium", "no application allowlist is enforced"),
    "MDM-SIDELOADING-ALLOWED": ("high", "app sideloading / unknown sources is allowed"),
    "MDM-UNKNOWN-SOURCES-ALLOWED": ("high", "unknown sources installation is enabled on managed devices"),
    "MDM-NO-MANAGED-GOOGLE-PLAY": ("medium", "managed Google Play / managed app store is not used"),
    "MDM-NO-MAM-POLICY": ("high", "app protection (MAM) policy is not enabled"),
    "MDM-MAM-NO-ENCRYPTION": ("high", "app data is not encrypted by the app protection policy"),
    "MDM-MAM-COPYPASTE-ALLOWED": ("medium", "copy / paste from managed apps is not blocked"),
    "MDM-MAM-SAVEAS-ALLOWED": ("medium", "save-as / export from managed apps is not blocked"),
    "MDM-MAM-BACKUP-ALLOWED": ("medium", "managed app data can be backed up to personal cloud / iTunes"),
    "MDM-NO-APP-WIPE": ("medium", "app data is not wiped on unenroll"),
    "MDM-WORK-PROFILE-NOT-ISOLATED": ("high", "work profile does not isolate corporate data from personal apps"),
    "MDM-USB-TRANSFER-ALLOWED": ("medium", "USB data transfer is allowed on managed devices"),
    "MDM-CLIPBOARD-SHARED": ("medium", "clipboard is shared between managed and personal apps"),
    "MDM-NO-SELECTIVE-WIPE": ("medium", "selective (corporate) wipe is not available"),
    "MDM-NO-FULL-WIPE": ("medium", "full remote wipe is not available for corporate-owned devices"),
    "MDM-PERSONAL-WIPE-UNRESTRICTED": ("high", "wipe can erase personal data without restriction / approval"),
    "MDM-CLOUD-BACKUP-ALLOWED": ("medium", "corporate data is allowed in device cloud backups"),
    "MDM-WIFI-PROFILE-OPEN": ("high", "Wi-Fi profile is not secured (open / weak authentication)"),
    "MDM-WIFI-PSK-SHARED": ("medium", "Wi-Fi profile uses a shared PSK"),
    "MDM-NO-PER-APP-VPN": ("medium", "per-app VPN is not configured"),
    "MDM-VPN-UNMANAGED": ("high", "VPN configuration is not managed / always-on"),
    "MDM-VPN-TRAFFIC-LEAK": ("high", "VPN does not prevent traffic from leaking outside the tunnel"),
    "MDM-NO-CLIENT-CERT": ("medium", "no client certificate is distributed to managed devices"),
    "MDM-CERT-EXPIRY-SOON": ("medium", "managed certificate expires within 30 days"),
    "MDM-NO-REMOTE-WIPE": ("high", "remote wipe is not enabled"),
    "MDM-NO-RETIRE": ("medium", "device retirement / unenroll workflow is not enabled"),
    "MDM-NO-LOST-DEVICE-PROCESS": ("medium", "no lost / stolen device process exists"),
    "MDM-WIPE-NO-APPROVAL": ("medium", "wipe actions do not require approval"),
    "MDM-NO-UNENROLL-ON-LEAVE": ("high", "devices are not unenrolled when the user leaves"),
    "MDM-NO-STALE-CLEANUP": ("medium", "stale / inactive devices are not cleaned up"),
    "MDM-NO-OFFBOARD-AUTOMATION": ("medium", "offboarding is not automated with the identity lifecycle"),
    "MDM-ADMIN-NO-MFA": ("high", "MDM administration does not enforce MFA"),
    "MDM-ADMIN-ROLES-BROAD": ("high", "MDM administrative roles are assigned too broadly"),
    "MDM-ADMIN-PUBLIC": ("high", "MDM administration interface is publicly reachable"),
    "MDM-DEFAULT-ACCOUNTS": ("high", "default or vendor-supplied accounts are still enabled"),
    "MDM-NO-AUDIT-LOG": ("medium", "MDM audit logging is disabled"),
    "MDM-AUDIT-RETENTION-SHORT": ("low", "MDM audit retention is shorter than 180 days"),
    "MDM-NO-DRIFT-ALERT": ("medium", "compliance drift is not alerted"),
    "MDM-NO-JAILBREAK-ALERT": ("medium", "jailbreak / root detections do not raise alerts"),
    "MDM-SLOW-DETECTION": ("medium", "compliance / jailbreak detection takes longer than 24 hours"),
    "MDM-INCOMPLETE-POSTURE": ("info", "one or more core MDM posture fields are missing or unknown"),
}

BOOL_RULES = (
    ("MDM-EOL", "version.eol", True),
    ("MDM-UNSUPPORTED", "version.supported", False),
    ("MDM-PERSONAL-ENROLLMENT-UNRESTRICTED", "enrollment.personal_enrollment_unrestricted", True),
    ("MDM-NO-WORK-PROFILE", "enrollment.work_profile_used", False),
    ("MDM-IOS-NOT-SUPERVISED", "enrollment.ios_supervised_required", False),
    ("MDM-ENROLLMENT-TOKEN-UNSECURED", "enrollment.enrollment_token_secured", False),
    ("MDM-JAILBROKEN-ENROLLED", "enrollment.jailbroken_device_enrolled", True),
    ("MDM-ROOTED-ENROLLED", "enrollment.rooted_device_enrolled", True),
    ("MDM-NO-PASSCODE", "compliance.passcode_required", False),
    ("MDM-NO-ENCRYPTION", "compliance.encryption_required", False),
    ("MDM-NO-JAILBREAK-DETECTION", "compliance.jailbreak_detection", False),
    ("MDM-NO-ROOT-DETECTION", "compliance.root_detection", False),
    ("MDM-NO-MIN-OS", "compliance.min_os_version_enforced", False),
    ("MDM-NO-THREAT-PROTECTION", "compliance.device_threat_protection", False),
    ("MDM-COMPLIANCE-NOT-BLOCKING", "compliance.compliance_failure_blocked", False),
    ("MDM-CA-ABSENT", "conditional_access.conditional_access_enabled", False),
    ("MDM-CA-NO-COMPLIANT-DEVICE", "conditional_access.require_compliant_device", False),
    ("MDM-CA-NO-MFA", "conditional_access.require_mfa", False),
    ("MDM-CA-NO-JAILBREAK-BLOCK", "conditional_access.block_jailbroken", False),
    ("MDM-CA-NO-ROOT-BLOCK", "conditional_access.block_rooted", False),
    ("MDM-CA-NO-APP-PROTECTION", "conditional_access.app_protection_required", False),
    ("MDM-LEGACY-AUTH-ALLOWED", "conditional_access.legacy_auth_blocked", False),
    ("MDM-NO-APP-ALLOWLIST", "apps.app_allowlist", False),
    ("MDM-SIDELOADING-ALLOWED", "apps.sideloading_blocked", False),
    ("MDM-UNKNOWN-SOURCES-ALLOWED", "apps.unknown_sources_allowed", True),
    ("MDM-NO-MANAGED-GOOGLE-PLAY", "apps.managed_google_play", False),
    ("MDM-NO-MAM-POLICY", "apps.app_protection_policy_enabled", False),
    ("MDM-MAM-NO-ENCRYPTION", "apps.app_data_encrypted", False),
    ("MDM-MAM-COPYPASTE-ALLOWED", "apps.app_copy_paste_blocked", False),
    ("MDM-MAM-SAVEAS-ALLOWED", "apps.app_save_as_blocked", False),
    ("MDM-MAM-BACKUP-ALLOWED", "apps.app_backup_blocked", False),
    ("MDM-NO-APP-WIPE", "apps.app_wipe_on_unenroll", False),
    ("MDM-WORK-PROFILE-NOT-ISOLATED", "data_protection.work_profile_isolated", False),
    ("MDM-USB-TRANSFER-ALLOWED", "data_protection.usb_data_transfer_blocked", False),
    ("MDM-CLIPBOARD-SHARED", "data_protection.clipboard_blocked", False),
    ("MDM-NO-SELECTIVE-WIPE", "data_protection.selective_wipe", False),
    ("MDM-NO-FULL-WIPE", "data_protection.full_wipe_corporate_owned", False),
    ("MDM-PERSONAL-WIPE-UNRESTRICTED", "data_protection.personal_wipe_restricted", False),
    ("MDM-CLOUD-BACKUP-ALLOWED", "data_protection.device_backup_blocked", False),
    ("MDM-WIFI-PROFILE-OPEN", "profiles.wifi_profile_secured", False),
    ("MDM-WIFI-PSK-SHARED", "profiles.wifi_psk_shared", True),
    ("MDM-NO-PER-APP-VPN", "profiles.vpn_per_app", False),
    ("MDM-VPN-UNMANAGED", "profiles.vpn_managed", False),
    ("MDM-VPN-TRAFFIC-LEAK", "profiles.vpn_traffic_prevented", False),
    ("MDM-NO-CLIENT-CERT", "profiles.certificate_distributed", False),
    ("MDM-NO-REMOTE-WIPE", "lifecycle.remote_wipe_enabled", False),
    ("MDM-NO-RETIRE", "lifecycle.retire_device_enabled", False),
    ("MDM-NO-LOST-DEVICE-PROCESS", "lifecycle.lost_device_process", False),
    ("MDM-WIPE-NO-APPROVAL", "lifecycle.wipe_approval_required", False),
    ("MDM-NO-UNENROLL-ON-LEAVE", "lifecycle.unenroll_on_leave", False),
    ("MDM-NO-STALE-CLEANUP", "lifecycle.stale_device_cleanup", False),
    ("MDM-NO-OFFBOARD-AUTOMATION", "lifecycle.offboarding_automated", False),
    ("MDM-ADMIN-NO-MFA", "governance.admin_mfa_required", False),
    ("MDM-ADMIN-ROLES-BROAD", "governance.admin_roles_broad", True),
    ("MDM-ADMIN-PUBLIC", "governance.admin_public_exposed", True),
    ("MDM-DEFAULT-ACCOUNTS", "governance.default_accounts_disabled", False),
    ("MDM-NO-AUDIT-LOG", "governance.audit_logging", False),
    ("MDM-NO-DRIFT-ALERT", "monitoring.compliance_drift_alert", False),
    ("MDM-NO-JAILBREAK-ALERT", "monitoring.jailbreak_alert", False),
)

THRESHOLD_RULES = (
    ("MDM-PATCH-STALE", "version.patch_age_days", "gt", 180, "MDM patch age is {value:g} day(s)"),
    ("MDM-PASSCODE-SHORT", "compliance.passcode_min_length", "lt", 6, "passcode minimum length is {value:g}"),
    ("MDM-OS-PATCH-LAG", "compliance.os_patch_max_age_days", "gt", 30, "OS patch level may lag {value:g} day(s)"),
    ("MDM-CERT-EXPIRY-SOON", "profiles.certificate_expiry_days", "lt", 30, "managed certificate expires in {value:g} day(s)"),
    ("MDM-AUDIT-RETENTION-SHORT", "governance.audit_retention_days", "lt", 180, "MDM audit retention is {value:g} day(s)"),
    ("MDM-SLOW-DETECTION", "monitoring.detection_time_hours", "gt", 24, "detection time is {value:g} hour(s)"),
)

REQUIRED_CORE = (
    ("enrollment.personal_enrollment_unrestricted", ("enrollment.personal_enrollment_unrestricted",)),
    ("compliance.passcode_required", ("compliance.passcode_required",)),
    ("conditional_access.conditional_access_enabled", ("conditional_access.conditional_access_enabled",)),
    ("apps.app_protection_policy_enabled", ("apps.app_protection_policy_enabled",)),
    ("data_protection.work_profile_isolated", ("data_protection.work_profile_isolated",)),
    ("lifecycle.remote_wipe_enabled", ("lifecycle.remote_wipe_enabled",)),
    ("governance.admin_mfa_required", ("governance.admin_mfa_required",)),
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
        findings.append(_finding("MDM-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised MDM posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported MDM / BYOD posture.")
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
        print(f"check_mdm_posture: {len(files)} file(s), {records_seen} record(s)")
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
