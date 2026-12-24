#!/usr/bin/env python3
"""Offline heuristic checks for exported backup and recovery resilience posture.

Accepted input is a local JSON / JSONL posture export. A record describes one backup
platform / repository (Veeam, Rubrik, Cohesity, Commvault, NetBackup, Azure Backup,
AWS Backup or similar) and is intentionally vendor-neutral::

    {
      "backup": "corp-backup",
      "environment": "production",
      "product": "veeam",
      "version": {"supported": true, "eol": false, "patch_age_days": 90,
                  "known_vulnerability_unpatched": false},
      "coverage": {"critical_assets_in_scope": true, "unprotected_critical_assets": false,
                   "databases_covered": true, "domain_controllers_covered": true,
                   "cloud_workloads_covered": true, "saas_data_covered": true},
      "immutability": {"immutable_backup_enabled": true, "object_lock_enabled": true,
                       "air_gapped_copy": true, "backup_network_isolated": true,
                       "hardened_repository": true, "immutable_retention_days": 30,
                       "soft_delete_enabled": true, "mfa_delete_protection": true},
      "encryption": {"encryption_at_rest": true, "encryption_in_transit": true,
                     "key_managed_outside_backup": true, "encryption_keys_exportable": false,
                     "backup_keys_in_same_vault": false, "backup_keys_in_same_domain": false},
      "access": {"admin_mfa_enforced": true, "sso_enabled": true,
                 "admin_interface_public": false, "rbac_least_privilege": true,
                 "backup_admin_broad": false, "admin_accounts_dedicated": true,
                 "api_tokens_long_lived": false, "job_deletion_role_separated": true,
                 "restore_role_separated": true, "default_credentials_present": false},
      "integrity": {"catalog_integrity_checks": true, "tamper_detection": true,
                    "backup_success_monitoring": true, "failed_jobs_alerted": true,
                    "anomaly_detection": true, "backup_logs_forwarded": true,
                    "backup_logs_retention_days": 180, "catalog_backup_separate": true},
      "recovery": {"restore_tested": true, "restore_test_age_days": 30,
                   "restore_test_covers_ad": true, "restore_test_covers_databases": true,
                   "restore_test_covers_apps": true, "rpo_documented": true,
                   "rto_documented": true, "rpo_hours": 4, "rto_hours": 8,
                   "clean_room_restore_tested": true, "dr_site_tested": true,
                   "runbook_exists": true},
      "replication": {"replication_enabled": true, "replica_offsite": true,
                      "replica_immutable": true, "replica_credentials_separate": true,
                      "retention_days": 60},
      "operations": {"backup_software_patched": true, "backup_infra_monitored": true,
                     "config_backed_up": true, "capacity_alerts": true}
    }

The script only parses local exports. It never connects to a backup server or
repository, never runs a restore, never deletes, disables or changes backups.
Findings are heuristic candidates for a human reviewer.

Usage:
    python check_backup_posture.py --input backup.json
    python check_backup_posture.py --input ./exports --json --fail-on high
    python check_backup_posture.py --list-rules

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

WRAPPER_KEYS = ("backups", "records", "platforms", "backup_systems", "repositories", "deployments", "instances", "environments")
RECORD_HINTS = {
    "backup",
    "product",
    "environment",
    "version",
    "coverage",
    "immutability",
    "encryption",
    "access",
    "integrity",
    "recovery",
    "replication",
    "operations",
}

RULES = {
    "BKP-EOL": ("high", "backup software / platform version is end-of-life"),
    "BKP-PATCH-STALE": ("medium", "backup software / host is more than 180 days behind on patches"),
    "BKP-UNSUPPORTED": ("medium", "backup software / platform version is not supported"),
    "BKP-KNOWN-VULN-UNPATCHED": ("high", "a known vulnerability in the backup platform is unpatched"),
    "BKP-UNPROTECTED-CRITICAL": ("high", "critical assets have no working backup"),
    "BKP-SCOPE-INCOMPLETE": ("medium", "critical asset inventory / backup scope is not defined"),
    "BKP-DB-NOT-COVERED": ("high", "databases are not covered by backups"),
    "BKP-DC-NOT-COVERED": ("high", "domain controllers / identity data are not covered by backups"),
    "BKP-CLOUD-NOT-COVERED": ("medium", "cloud workloads / data are not covered by backups"),
    "BKP-SAAS-NOT-COVERED": ("medium", "SaaS data is not covered by backups"),
    "BKP-NO-IMMUTABLE-BACKUP": ("high", "immutable backups are disabled"),
    "BKP-NO-OBJECT-LOCK": ("high", "object lock / WORM protection is not enabled on the repository"),
    "BKP-NO-AIR-GAP": ("medium", "no air-gapped or offline copy exists"),
    "BKP-NETWORK-NOT-ISOLATED": ("medium", "backup network is not isolated from the production / admin network"),
    "BKP-REPOSITORY-NOT-HARDENED": ("medium", "backup repository / server is not hardened"),
    "BKP-IMMUTABLE-RETENTION-SHORT": ("medium", "immutable retention window is shorter than 14 days"),
    "BKP-NO-SOFT-DELETE": ("medium", "soft delete / undelete protection is disabled"),
    "BKP-NO-MFA-DELETE-PROTECTION": ("medium", "deleting backups does not require MFA / additional authorization"),
    "BKP-ENCRYPTION-AT-REST-OFF": ("high", "backup data is not encrypted at rest"),
    "BKP-ENCRYPTION-IN-TRANSIT-OFF": ("medium", "backup traffic is not encrypted in transit"),
    "BKP-KEY-INSIDE-BACKUP": ("high", "backup encryption keys are managed inside the backup system / same vault"),
    "BKP-KEY-EXPORTABLE": ("high", "backup encryption keys are exportable"),
    "BKP-KEYS-SAME-VAULT": ("high", "backup encryption keys are stored in the same vault / repository as the backups"),
    "BKP-KEYS-SAME-DOMAIN": ("medium", "backup encryption keys are stored in the same domain / admin boundary as the backups"),
    "BKP-ADMIN-MFA-OFF": ("high", "backup administration does not enforce MFA"),
    "BKP-ADMIN-PUBLIC": ("high", "backup administration interface is publicly reachable"),
    "BKP-RBAC-NOT-LEAST-PRIVILEGE": ("medium", "backup RBAC is not least-privilege"),
    "BKP-ADMIN-BROAD": ("high", "backup administrative rights are assigned too broadly"),
    "BKP-ADMIN-ACCOUNTS-SHARED": ("medium", "shared / generic accounts are used for backup administration"),
    "BKP-API-TOKEN-LONG-LIVED": ("medium", "long-lived backup API tokens are in use"),
    "BKP-DELETE-ROLE-NOT-SEPARATED": ("medium", "the role that deletes backup jobs is not separated from the operator role"),
    "BKP-RESTORE-ROLE-NOT-SEPARATED": ("low", "the restore role is not separated from the backup operator role"),
    "BKP-DEFAULT-CREDENTIALS": ("high", "default or vendor-supplied credentials are present"),
    "BKP-NO-CATALOG-INTEGRITY": ("medium", "backup catalog integrity checks are disabled"),
    "BKP-NO-TAMPER-DETECTION": ("medium", "backup tamper / anomaly detection is disabled"),
    "BKP-NO-SUCCESS-MONITORING": ("medium", "backup job success monitoring is disabled"),
    "BKP-FAILED-JOBS-NOT-ALERTED": ("medium", "failed backup jobs do not raise alerts"),
    "BKP-NO-ANOMALY-DETECTION": ("medium", "anomaly detection (unusual deletions / encryption) is disabled"),
    "BKP-LOGS-NOT-FORWARDED": ("low", "backup logs are not forwarded to a central / remote sink"),
    "BKP-LOG-RETENTION-SHORT": ("low", "backup log retention is shorter than 90 days"),
    "BKP-CATALOG-NOT-BACKED-UP": ("high", "the backup catalog is not backed up separately"),
    "BKP-RESTORE-NEVER-TESTED": ("high", "restore has never been tested"),
    "BKP-RESTORE-TEST-STALE": ("medium", "last successful restore test is older than 180 days"),
    "BKP-AD-RESTORE-UNTESTED": ("medium", "active directory / identity restore has not been tested"),
    "BKP-DB-RESTORE-UNTESTED": ("medium", "database restore has not been tested"),
    "BKP-APP-RESTORE-UNTESTED": ("medium", "application restore has not been tested"),
    "BKP-RPO-UNDOCUMENTED": ("medium", "RPO is not documented"),
    "BKP-RTO-UNDOCUMENTED": ("medium", "RTO is not documented"),
    "BKP-RPO-EXCESSIVE": ("medium", "documented RPO exceeds 24 hours"),
    "BKP-RTO-EXCESSIVE": ("medium", "documented RTO exceeds 72 hours"),
    "BKP-NO-CLEAN-ROOM-TEST": ("medium", "clean-room / isolated restore has not been tested"),
    "BKP-NO-DR-SITE-TEST": ("medium", "disaster recovery site fail-over has not been tested"),
    "BKP-NO-RUNBOOK": ("medium", "no recovery runbook exists"),
    "BKP-NO-REPLICATION": ("medium", "backup replication to a secondary copy is disabled"),
    "BKP-REPLICA-ONSITE": ("medium", "the secondary backup copy is on-site only"),
    "BKP-REPLICA-MUTABLE": ("high", "the secondary backup copy is not immutable"),
    "BKP-REPLICA-SAME-CREDENTIALS": ("medium", "primary and secondary copies share the same credentials"),
    "BKP-RETENTION-SHORT": ("medium", "backup retention is shorter than 30 days"),
    "BKP-SOFTWARE-NOT-PATCHED": ("medium", "backup software / appliances are not patched"),
    "BKP-CONFIG-NOT-BACKED-UP": ("medium", "backup platform configuration is not backed up"),
    "BKP-INFRA-UNMONITORED": ("low", "backup infrastructure is not monitored"),
    "BKP-NO-CAPACITY-ALERTS": ("low", "repository capacity alerts are not configured"),
    "BKP-INCOMPLETE-POSTURE": ("info", "one or more core backup posture fields are missing or unknown"),
}

BOOL_RULES = (
    ("BKP-EOL", "version.eol", True),
    ("BKP-UNSUPPORTED", "version.supported", False),
    ("BKP-KNOWN-VULN-UNPATCHED", "version.known_vulnerability_unpatched", True),
    ("BKP-UNPROTECTED-CRITICAL", "coverage.unprotected_critical_assets", True),
    ("BKP-SCOPE-INCOMPLETE", "coverage.critical_assets_in_scope", False),
    ("BKP-DB-NOT-COVERED", "coverage.databases_covered", False),
    ("BKP-DC-NOT-COVERED", "coverage.domain_controllers_covered", False),
    ("BKP-CLOUD-NOT-COVERED", "coverage.cloud_workloads_covered", False),
    ("BKP-SAAS-NOT-COVERED", "coverage.saas_data_covered", False),
    ("BKP-NO-IMMUTABLE-BACKUP", "immutability.immutable_backup_enabled", False),
    ("BKP-NO-OBJECT-LOCK", "immutability.object_lock_enabled", False),
    ("BKP-NO-AIR-GAP", "immutability.air_gapped_copy", False),
    ("BKP-NETWORK-NOT-ISOLATED", "immutability.backup_network_isolated", False),
    ("BKP-REPOSITORY-NOT-HARDENED", "immutability.hardened_repository", False),
    ("BKP-NO-SOFT-DELETE", "immutability.soft_delete_enabled", False),
    ("BKP-NO-MFA-DELETE-PROTECTION", "immutability.mfa_delete_protection", False),
    ("BKP-ENCRYPTION-AT-REST-OFF", "encryption.encryption_at_rest", False),
    ("BKP-ENCRYPTION-IN-TRANSIT-OFF", "encryption.encryption_in_transit", False),
    ("BKP-KEY-INSIDE-BACKUP", "encryption.key_managed_outside_backup", False),
    ("BKP-KEY-EXPORTABLE", "encryption.encryption_keys_exportable", True),
    ("BKP-KEYS-SAME-VAULT", "encryption.backup_keys_in_same_vault", True),
    ("BKP-KEYS-SAME-DOMAIN", "encryption.backup_keys_in_same_domain", True),
    ("BKP-ADMIN-MFA-OFF", "access.admin_mfa_enforced", False),
    ("BKP-ADMIN-PUBLIC", "access.admin_interface_public", True),
    ("BKP-RBAC-NOT-LEAST-PRIVILEGE", "access.rbac_least_privilege", False),
    ("BKP-ADMIN-BROAD", "access.backup_admin_broad", True),
    ("BKP-ADMIN-ACCOUNTS-SHARED", "access.admin_accounts_dedicated", False),
    ("BKP-API-TOKEN-LONG-LIVED", "access.api_tokens_long_lived", True),
    ("BKP-DELETE-ROLE-NOT-SEPARATED", "access.job_deletion_role_separated", False),
    ("BKP-RESTORE-ROLE-NOT-SEPARATED", "access.restore_role_separated", False),
    ("BKP-DEFAULT-CREDENTIALS", "access.default_credentials_present", True),
    ("BKP-NO-CATALOG-INTEGRITY", "integrity.catalog_integrity_checks", False),
    ("BKP-NO-TAMPER-DETECTION", "integrity.tamper_detection", False),
    ("BKP-NO-SUCCESS-MONITORING", "integrity.backup_success_monitoring", False),
    ("BKP-FAILED-JOBS-NOT-ALERTED", "integrity.failed_jobs_alerted", False),
    ("BKP-NO-ANOMALY-DETECTION", "integrity.anomaly_detection", False),
    ("BKP-LOGS-NOT-FORWARDED", "integrity.backup_logs_forwarded", False),
    ("BKP-CATALOG-NOT-BACKED-UP", "integrity.catalog_backup_separate", False),
    ("BKP-RESTORE-NEVER-TESTED", "recovery.restore_tested", False),
    ("BKP-AD-RESTORE-UNTESTED", "recovery.restore_test_covers_ad", False),
    ("BKP-DB-RESTORE-UNTESTED", "recovery.restore_test_covers_databases", False),
    ("BKP-APP-RESTORE-UNTESTED", "recovery.restore_test_covers_apps", False),
    ("BKP-RPO-UNDOCUMENTED", "recovery.rpo_documented", False),
    ("BKP-RTO-UNDOCUMENTED", "recovery.rto_documented", False),
    ("BKP-NO-CLEAN-ROOM-TEST", "recovery.clean_room_restore_tested", False),
    ("BKP-NO-DR-SITE-TEST", "recovery.dr_site_tested", False),
    ("BKP-NO-RUNBOOK", "recovery.runbook_exists", False),
    ("BKP-NO-REPLICATION", "replication.replication_enabled", False),
    ("BKP-REPLICA-ONSITE", "replication.replica_offsite", False),
    ("BKP-REPLICA-MUTABLE", "replication.replica_immutable", False),
    ("BKP-REPLICA-SAME-CREDENTIALS", "replication.replica_credentials_separate", False),
    ("BKP-SOFTWARE-NOT-PATCHED", "operations.backup_software_patched", False),
    ("BKP-CONFIG-NOT-BACKED-UP", "operations.config_backed_up", False),
    ("BKP-INFRA-UNMONITORED", "operations.backup_infra_monitored", False),
    ("BKP-NO-CAPACITY-ALERTS", "operations.capacity_alerts", False),
)

THRESHOLD_RULES = (
    ("BKP-PATCH-STALE", "version.patch_age_days", "gt", 180, "backup patch age is {value:g} day(s)"),
    ("BKP-IMMUTABLE-RETENTION-SHORT", "immutability.immutable_retention_days", "lt", 14, "immutable retention window is {value:g} day(s)"),
    ("BKP-LOG-RETENTION-SHORT", "integrity.backup_logs_retention_days", "lt", 90, "backup log retention is {value:g} day(s)"),
    ("BKP-RESTORE-TEST-STALE", "recovery.restore_test_age_days", "gt", 180, "last successful restore test was {value:g} day(s) ago"),
    ("BKP-RPO-EXCESSIVE", "recovery.rpo_hours", "gt", 24, "documented RPO is {value:g} hour(s)"),
    ("BKP-RTO-EXCESSIVE", "recovery.rto_hours", "gt", 72, "documented RTO is {value:g} hour(s)"),
    ("BKP-RETENTION-SHORT", "replication.retention_days", "lt", 30, "backup retention is {value:g} day(s)"),
)

REQUIRED_CORE = (
    ("coverage.unprotected_critical_assets", ("coverage.unprotected_critical_assets",)),
    ("immutability.immutable_backup_enabled", ("immutability.immutable_backup_enabled",)),
    ("encryption.encryption_at_rest", ("encryption.encryption_at_rest",)),
    ("access.admin_mfa_enforced", ("access.admin_mfa_enforced",)),
    ("recovery.restore_tested", ("recovery.restore_tested",)),
    ("operations.backup_software_patched", ("operations.backup_software_patched",)),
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
        findings.append(_finding("BKP-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised backup posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported backup posture.")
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
        print(f"check_backup_posture: {len(files)} file(s), {records_seen} record(s)")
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
