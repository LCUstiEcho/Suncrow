#!/usr/bin/env python3
"""Offline heuristic checks for exported privileged access management (PAM) posture.

Accepted input is a local JSON / JSONL posture export. A record describes one PAM
program / vault deployment (CyberArk, BeyondTrust, Delinea, HashiCorp Vault, Teleport,
Entra PIM or similar) and is intentionally vendor-neutral::

    {
      "pam": "corp-pam",
      "environment": "production",
      "product": "cyberark",
      "version": {"supported": true, "eol": false, "patch_age_days": 45},
      "vault": {"hsm_backed": true, "encryption_at_rest": true, "backup_encrypted": true,
                "backup_tested": true, "ha_enabled": true, "admin_interface_public": false,
                "admin_mfa_enforced": true, "tls_enforced": true, "weak_tls": false,
                "audit_logging": true, "audit_forwarded_remote": true,
                "seal_protection_weak": false},
      "coverage": {"unmanaged_privileged_accounts": false, "service_accounts_vaulted": true,
                   "service_accounts_stale": false, "root_accounts_vaulted": true,
                   "local_admin_laps": true, "ssh_keys_managed": true,
                   "break_glass_vaulted": true, "break_glass_tested": true,
                   "vendor_accounts_vaulted": true, "domain_admin_unmanaged": false,
                   "cloud_admin_unmanaged": false, "saas_admin_unmanaged": false},
      "checkout": {"approval_required": true, "dual_approval_high_risk": true,
                   "mfa_on_checkout": true, "max_checkout_minutes": 60,
                   "auto_release_checkin": true, "password_rotation_enabled": true,
                   "rotation_interval_days": 1, "rotation_reconciled": true,
                   "shared_account_rotation": true, "standing_access_default": false,
                   "jit_enabled": true, "jit_approval_required": true,
                   "jit_time_bound": true, "credential_never_shown": true},
      "session": {"recording_enabled": true, "command_audit": true,
                  "recording_tamper_proof": true, "session_reviewed": true,
                  "rdp_recorded": true, "ssh_recorded": true, "database_recorded": true,
                  "session_retention_days": 180, "alert_on_suspicious_command": true},
      "access_paths": {"paw_required_for_tier0": true,
                       "credential_provider_protected": true,
                       "admin_workstation_internet": false,
                       "local_admin_shared_password": false, "ssh_ca_used": true,
                       "interactive_admin_on_servers": false},
      "governance": {"pam_admin_separated": true, "pam_admin_broad": false,
                     "vendor_support_access_approved": true,
                     "vendor_account_expiry_controlled": true,
                     "orphaned_accounts_reviewed": true, "access_recertification": true,
                     "secrets_in_scripts": false, "hardcoded_credentials_found": false,
                     "pam_api_token_long_lived": false, "audit_retention_days": 365}
    }

The script only parses local exports. It never authenticates, connects to a vault,
checks out or rotates credentials, opens privileged sessions or changes policy.
Findings are heuristic candidates for a human reviewer.

Usage:
    python check_pam_posture.py --input pam.json
    python check_pam_posture.py --input ./exports --json --fail-on high
    python check_pam_posture.py --list-rules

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

WRAPPER_KEYS = ("pams", "records", "vaults", "pam_programs", "pam", "deployments", "instances", "environments")
RECORD_HINTS = {
    "pam",
    "product",
    "environment",
    "version",
    "vault",
    "coverage",
    "checkout",
    "session",
    "access_paths",
    "governance",
}

RULES = {
    "PAM-EOL": ("high", "PAM software / platform version is end-of-life"),
    "PAM-PATCH-STALE": ("medium", "PAM host / software is more than 180 days behind on patches"),
    "PAM-UNSUPPORTED": ("medium", "PAM software / platform version is not supported"),
    "PAM-NO-HSM": ("high", "PAM vault is not backed by an HSM or equivalent protected module"),
    "PAM-ENCRYPTION-OFF": ("high", "PAM vault data is not encrypted at rest"),
    "PAM-BACKUP-UNENCRYPTED": ("high", "PAM vault backup is not encrypted"),
    "PAM-BACKUP-UNTESTED": ("medium", "PAM vault backup / restore has not been tested"),
    "PAM-NO-HA": ("low", "PAM vault has no high-availability / fail-over deployment"),
    "PAM-ADMIN-PUBLIC": ("high", "PAM administration interface is publicly reachable"),
    "PAM-ADMIN-MFA-OFF": ("high", "PAM administration does not enforce MFA"),
    "PAM-TLS-OFF": ("high", "PAM administration / API does not enforce TLS"),
    "PAM-WEAK-TLS": ("medium", "PAM endpoints still accept weak TLS versions or cipher suites"),
    "PAM-AUDIT-OFF": ("medium", "PAM vault audit logging is disabled"),
    "PAM-AUDIT-NOT-FORWARDED": ("low", "PAM audit logs are not forwarded to a central / remote sink"),
    "PAM-SEAL-PROTECTION-WEAK": ("medium", "vault seal / unseal and recovery keys are not protected"),
    "PAM-UNMANAGED-PRIVILEGED-ACCOUNTS": ("high", "privileged accounts exist outside PAM management"),
    "PAM-SERVICE-ACCOUNTS-NOT-VAULTED": ("high", "service / application accounts are not vaulted"),
    "PAM-SERVICE-ACCOUNTS-STALE": ("medium", "service accounts exist with stale / unused credentials"),
    "PAM-ROOT-NOT-VAULTED": ("high", "root / domain admin accounts are not vaulted"),
    "PAM-NO-LAPS": ("medium", "local administrator passwords are not unique per host (no LAPS equivalent)"),
    "PAM-SSH-KEYS-UNMANAGED": ("medium", "SSH keys are not centrally managed / rotated"),
    "PAM-BREAK-GLASS-NOT-VAULTED": ("high", "break-glass accounts are not vaulted or controlled"),
    "PAM-BREAK-GLASS-UNTESTED": ("medium", "break-glass access has not been tested"),
    "PAM-VENDOR-NOT-VAULTED": ("medium", "vendor / third-party accounts are not vaulted"),
    "PAM-DOMAIN-ADMIN-UNMANAGED": ("high", "domain administrator accounts are not under PAM control"),
    "PAM-CLOUD-ADMIN-UNMANAGED": ("high", "cloud administrator / root identities are not under PAM control"),
    "PAM-SAAS-ADMIN-UNMANAGED": ("medium", "SaaS administrator accounts are not under PAM control"),
    "PAM-NO-APPROVAL": ("high", "credential checkout does not require approval"),
    "PAM-NO-DUAL-APPROVAL": ("medium", "high-risk credential checkout does not require dual approval"),
    "PAM-NO-CHECKOUT-MFA": ("high", "credential checkout does not require MFA / step-up"),
    "PAM-CHECKOUT-TOO-LONG": ("medium", "maximum credential checkout window exceeds 240 minutes"),
    "PAM-NO-AUTO-CHECKIN": ("low", "checked-out credentials are not released automatically"),
    "PAM-NO-ROTATION": ("high", "automatic password rotation is disabled"),
    "PAM-ROTATION-INTERVAL-LONG": ("medium", "password rotation interval exceeds 30 days"),
    "PAM-ROTATION-UNRECONCILED": ("medium", "password rotation failures are not reconciled"),
    "PAM-SHARED-ACCOUNT-NO-ROTATION": ("medium", "shared accounts are not rotated after checkout"),
    "PAM-STANDING-ACCESS-DEFAULT": ("high", "standing / permanent privileged access is the default"),
    "PAM-NO-JIT": ("medium", "just-in-time privileged access is not used"),
    "PAM-JIT-NO-APPROVAL": ("medium", "just-in-time elevation does not require approval"),
    "PAM-JIT-UNBOUNDED": ("medium", "just-in-time elevation is not time-bound"),
    "PAM-CREDENTIAL-SHOWN": ("high", "plaintext credentials are shown to the user instead of injected / brokered"),
    "PAM-SESSION-NOT-RECORDED": ("high", "privileged sessions are not recorded"),
    "PAM-NO-COMMAND-AUDIT": ("medium", "command-level auditing is disabled"),
    "PAM-RECORDING-NOT-TAMPER-PROOF": ("medium", "session recordings are not tamper-proof / WORM-protected"),
    "PAM-SESSION-NEVER-REVIEWED": ("low", "session recordings are never reviewed"),
    "PAM-RDP-NOT-RECORDED": ("medium", "RDP privileged sessions are not recorded"),
    "PAM-SSH-NOT-RECORDED": ("medium", "SSH privileged sessions are not recorded"),
    "PAM-DB-NOT-RECORDED": ("medium", "database privileged sessions are not recorded"),
    "PAM-SESSION-RETENTION-SHORT": ("low", "session recording retention is shorter than 90 days"),
    "PAM-NO-SUSPICIOUS-ALERT": ("low", "no alerting on suspicious privileged commands"),
    "PAM-NO-PAW-TIER0": ("medium", "tier-0 administration is not restricted to privileged access workstations"),
    "PAM-CREDENTIAL-PROVIDER-UNPROTECTED": ("high", "admin credential provider / logon path is not hardened"),
    "PAM-PAW-INTERNET": ("medium", "administrative workstations allow internet browsing / email"),
    "PAM-LOCAL-ADMIN-SHARED": ("high", "shared local administrator password is reused across hosts"),
    "PAM-NO-SSH-CA": ("low", "SSH access does not use a certificate authority or short-lived certificates"),
    "PAM-INTERACTIVE-ADMIN": ("medium", "administrators use interactive logon on production servers"),
    "PAM-ADMIN-SEPARATION-MISSING": ("medium", "PAM administration is not separated from general IT administration"),
    "PAM-PAM-ADMIN-BROAD": ("high", "PAM administrative roles are assigned too broadly"),
    "PAM-VENDOR-NO-APPROVAL": ("medium", "vendor support access is not approved before use"),
    "PAM-VENDOR-NO-EXPIRY": ("medium", "vendor accounts do not expire automatically"),
    "PAM-ORPHANED-UNREVIEWED": ("medium", "orphaned privileged accounts / entitlements are not reviewed"),
    "PAM-NO-RECERTIFICATION": ("medium", "privileged access is not recertified periodically"),
    "PAM-SECRETS-IN-SCRIPTS": ("high", "secrets are embedded in scripts / configuration"),
    "PAM-HARDCODED-CREDS": ("high", "hard-coded credentials were found in code or automation"),
    "PAM-API-TOKEN-LONG-LIVED": ("medium", "long-lived PAM API tokens are in use"),
    "PAM-AUDIT-RETENTION-SHORT": ("low", "PAM audit retention is shorter than 180 days"),
    "PAM-INCOMPLETE-POSTURE": ("info", "one or more core PAM posture fields are missing or unknown"),
}

BOOL_RULES = (
    ("PAM-EOL", "version.eol", True),
    ("PAM-UNSUPPORTED", "version.supported", False),
    ("PAM-NO-HSM", "vault.hsm_backed", False),
    ("PAM-ENCRYPTION-OFF", "vault.encryption_at_rest", False),
    ("PAM-BACKUP-UNENCRYPTED", "vault.backup_encrypted", False),
    ("PAM-BACKUP-UNTESTED", "vault.backup_tested", False),
    ("PAM-NO-HA", "vault.ha_enabled", False),
    ("PAM-ADMIN-PUBLIC", "vault.admin_interface_public", True),
    ("PAM-ADMIN-MFA-OFF", "vault.admin_mfa_enforced", False),
    ("PAM-TLS-OFF", "vault.tls_enforced", False),
    ("PAM-WEAK-TLS", "vault.weak_tls", True),
    ("PAM-AUDIT-OFF", "vault.audit_logging", False),
    ("PAM-AUDIT-NOT-FORWARDED", "vault.audit_forwarded_remote", False),
    ("PAM-SEAL-PROTECTION-WEAK", "vault.seal_protection_weak", True),
    ("PAM-UNMANAGED-PRIVILEGED-ACCOUNTS", "coverage.unmanaged_privileged_accounts", True),
    ("PAM-SERVICE-ACCOUNTS-NOT-VAULTED", "coverage.service_accounts_vaulted", False),
    ("PAM-SERVICE-ACCOUNTS-STALE", "coverage.service_accounts_stale", True),
    ("PAM-ROOT-NOT-VAULTED", "coverage.root_accounts_vaulted", False),
    ("PAM-NO-LAPS", "coverage.local_admin_laps", False),
    ("PAM-SSH-KEYS-UNMANAGED", "coverage.ssh_keys_managed", False),
    ("PAM-BREAK-GLASS-NOT-VAULTED", "coverage.break_glass_vaulted", False),
    ("PAM-BREAK-GLASS-UNTESTED", "coverage.break_glass_tested", False),
    ("PAM-VENDOR-NOT-VAULTED", "coverage.vendor_accounts_vaulted", False),
    ("PAM-DOMAIN-ADMIN-UNMANAGED", "coverage.domain_admin_unmanaged", True),
    ("PAM-CLOUD-ADMIN-UNMANAGED", "coverage.cloud_admin_unmanaged", True),
    ("PAM-SAAS-ADMIN-UNMANAGED", "coverage.saas_admin_unmanaged", True),
    ("PAM-NO-APPROVAL", "checkout.approval_required", False),
    ("PAM-NO-DUAL-APPROVAL", "checkout.dual_approval_high_risk", False),
    ("PAM-NO-CHECKOUT-MFA", "checkout.mfa_on_checkout", False),
    ("PAM-NO-AUTO-CHECKIN", "checkout.auto_release_checkin", False),
    ("PAM-NO-ROTATION", "checkout.password_rotation_enabled", False),
    ("PAM-ROTATION-UNRECONCILED", "checkout.rotation_reconciled", False),
    ("PAM-SHARED-ACCOUNT-NO-ROTATION", "checkout.shared_account_rotation", False),
    ("PAM-STANDING-ACCESS-DEFAULT", "checkout.standing_access_default", True),
    ("PAM-NO-JIT", "checkout.jit_enabled", False),
    ("PAM-JIT-NO-APPROVAL", "checkout.jit_approval_required", False),
    ("PAM-JIT-UNBOUNDED", "checkout.jit_time_bound", False),
    ("PAM-CREDENTIAL-SHOWN", "checkout.credential_never_shown", False),
    ("PAM-SESSION-NOT-RECORDED", "session.recording_enabled", False),
    ("PAM-NO-COMMAND-AUDIT", "session.command_audit", False),
    ("PAM-RECORDING-NOT-TAMPER-PROOF", "session.recording_tamper_proof", False),
    ("PAM-SESSION-NEVER-REVIEWED", "session.session_reviewed", False),
    ("PAM-RDP-NOT-RECORDED", "session.rdp_recorded", False),
    ("PAM-SSH-NOT-RECORDED", "session.ssh_recorded", False),
    ("PAM-DB-NOT-RECORDED", "session.database_recorded", False),
    ("PAM-NO-SUSPICIOUS-ALERT", "session.alert_on_suspicious_command", False),
    ("PAM-NO-PAW-TIER0", "access_paths.paw_required_for_tier0", False),
    ("PAM-CREDENTIAL-PROVIDER-UNPROTECTED", "access_paths.credential_provider_protected", False),
    ("PAM-PAW-INTERNET", "access_paths.admin_workstation_internet", True),
    ("PAM-LOCAL-ADMIN-SHARED", "access_paths.local_admin_shared_password", True),
    ("PAM-NO-SSH-CA", "access_paths.ssh_ca_used", False),
    ("PAM-INTERACTIVE-ADMIN", "access_paths.interactive_admin_on_servers", True),
    ("PAM-ADMIN-SEPARATION-MISSING", "governance.pam_admin_separated", False),
    ("PAM-PAM-ADMIN-BROAD", "governance.pam_admin_broad", True),
    ("PAM-VENDOR-NO-APPROVAL", "governance.vendor_support_access_approved", False),
    ("PAM-VENDOR-NO-EXPIRY", "governance.vendor_account_expiry_controlled", False),
    ("PAM-ORPHANED-UNREVIEWED", "governance.orphaned_accounts_reviewed", False),
    ("PAM-NO-RECERTIFICATION", "governance.access_recertification", False),
    ("PAM-SECRETS-IN-SCRIPTS", "governance.secrets_in_scripts", True),
    ("PAM-HARDCODED-CREDS", "governance.hardcoded_credentials_found", True),
    ("PAM-API-TOKEN-LONG-LIVED", "governance.pam_api_token_long_lived", True),
)

THRESHOLD_RULES = (
    ("PAM-PATCH-STALE", "version.patch_age_days", "gt", 180, "PAM patch age is {value:g} day(s)"),
    ("PAM-CHECKOUT-TOO-LONG", "checkout.max_checkout_minutes", "gt", 240, "maximum checkout window is {value:g} minute(s)"),
    ("PAM-ROTATION-INTERVAL-LONG", "checkout.rotation_interval_days", "gt", 30, "password rotation interval is {value:g} day(s)"),
    ("PAM-SESSION-RETENTION-SHORT", "session.session_retention_days", "lt", 90, "session recording retention is {value:g} day(s)"),
    ("PAM-AUDIT-RETENTION-SHORT", "governance.audit_retention_days", "lt", 180, "PAM audit retention is {value:g} day(s)"),
)

REQUIRED_CORE = (
    ("vault.hsm_backed", ("vault.hsm_backed",)),
    ("coverage.unmanaged_privileged_accounts", ("coverage.unmanaged_privileged_accounts",)),
    ("checkout.approval_required", ("checkout.approval_required",)),
    ("checkout.password_rotation_enabled", ("checkout.password_rotation_enabled",)),
    ("session.recording_enabled", ("session.recording_enabled",)),
    ("governance.access_recertification", ("governance.access_recertification",)),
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
        findings.append(_finding("PAM-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised PAM posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported PAM posture.")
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
        print(f"check_pam_posture: {len(files)} file(s), {records_seen} record(s)")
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
