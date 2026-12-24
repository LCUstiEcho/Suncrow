#!/usr/bin/env python3
"""Offline heuristic checks for exported container registry security posture.

Accepted input is a local JSON / JSONL posture export for one container registry or
registry project (Harbor, ECR, ACR, Artifact Registry, Docker Registry v2, Nexus and
similar). The record is vendor-neutral::

    {
      "registry": "harbor.example",
      "type": "harbor",
      "environment": "production",
      "transport": {"tls": true, "tls_min_version": "1.2", "public_endpoint": true},
      "authentication": {
        "anonymous_pull": false,
        "anonymous_push": false,
        "sso": true,
        "mfa": true,
        "default_admin_enabled": false,
        "default_admin_password_changed": true,
        "robot_account_expiry": true
      },
      "authorization": {
        "project_rbac": true,
        "public_projects": [],
        "push_requires_auth": true,
        "robot_accounts": [
          {"name": "ci-push", "role": "push", "scope": "repo:team/app", "has_expiry": true}
        ]
      },
      "content_trust": {
        "signature_verification": true,
        "block_unsigned": true,
        "immutable_tags": true,
        "sbom_attestation": true
      },
      "scanning": {
        "vulnerability_scanning": true,
        "scan_on_push": true,
        "block_severity": "high"
      },
      "retention": {"retention_policy": true, "garbage_collection_enabled": true},
      "operations": {
        "audit_logging": true,
        "audit_log_remote": true,
        "management_ui_public": false,
        "admin_api_public": false,
        "deletion_protection": true,
        "replication_tls": true,
        "replication_filtered": true,
        "webhook_tls": true
      }
    }

The script only reads local exports. It never authenticates to a registry, lists or pulls
images, pushes tags, deletes artifacts, calls admin APIs, triggers scans, or changes any
registry setting. Findings are heuristic candidates for a human reviewer who also checks
the registry's identity provider, project membership and deployment admission policy.

Usage:
    python check_registry_posture.py --input registry-posture.json
    python check_registry_posture.py --input ./exports --json --fail-on high
    python check_registry_posture.py --list-rules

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

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "strict"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "open", "public", "insecure"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
ADMIN_ROLES = {"admin", "project-admin", "project_admin", "system-admin", "system_admin", "administrator", "owner"}
UNSAFE_BLOCK_SEVERITY = {"none", "off", "disabled", "never", "ignore"}

WRAPPER_KEYS = ("records", "registries", "repositories", "projects", "instances")
RECORD_HINTS = {
    "registry",
    "type",
    "transport",
    "authentication",
    "authorization",
    "content_trust",
    "scanning",
    "retention",
    "operations",
}

RULES = {
    "REG-ANONYMOUS-PULL": (
        "medium",
        "anonymous image pulls are allowed",
    ),
    "REG-ANONYMOUS-PUSH": (
        "high",
        "anonymous image pushes are allowed",
    ),
    "REG-PUSH-AUTH-MISSING": (
        "high",
        "pushes are accepted without authentication",
    ),
    "REG-PLAINTEXT-TRANSPORT": (
        "high",
        "registry endpoint is served without TLS",
    ),
    "REG-TLS-WEAK-VERSION": (
        "medium",
        "registry allows a TLS version below 1.2",
    ),
    "REG-DEFAULT-ADMIN": (
        "high",
        "default administrator account is active or its password is unchanged",
    ),
    "REG-ADMIN-UI-PUBLIC": (
        "high",
        "registry management UI is reachable from the public internet",
    ),
    "REG-ADMIN-API-PUBLIC": (
        "high",
        "registry admin API is reachable from the public internet",
    ),
    "REG-RBAC-DISABLED": (
        "high",
        "project-level role-based access control is disabled",
    ),
    "REG-PUBLIC-PROJECT": (
        "medium",
        "public projects expose repositories to broad or anonymous access",
    ),
    "REG-ROBOT-OVERPRIVILEGED": (
        "medium",
        "robot / service account has admin role or a wildcard scope",
    ),
    "REG-ROBOT-NO-EXPIRY": (
        "low",
        "robot / service account credentials have no expiry",
    ),
    "REG-SIGNATURE-VERIFY-OFF": (
        "high",
        "image signature / content trust verification is disabled",
    ),
    "REG-BLOCK-UNSIGNED-OFF": (
        "medium",
        "unsigned images are not blocked at pull or deploy time",
    ),
    "REG-IMMUTABLE-TAGS-OFF": (
        "medium",
        "image tags are mutable",
    ),
    "REG-SCAN-ON-PUSH-OFF": (
        "medium",
        "vulnerability scanning is disabled or not triggered on push",
    ),
    "REG-SCAN-NOT-ENFORCED": (
        "medium",
        "vulnerable images are not blocked by a severity policy",
    ),
    "REG-SBOM-MISSING": (
        "low",
        "SBOM or provenance attestation is not generated / stored",
    ),
    "REG-RETENTION-OFF": (
        "low",
        "tag retention policy is disabled",
    ),
    "REG-GC-OFF": (
        "low",
        "garbage collection / storage reclamation is disabled",
    ),
    "REG-AUDIT-LOG-OFF": (
        "low",
        "registry audit logging is disabled",
    ),
    "REG-AUDIT-REMOTE-OFF": (
        "low",
        "audit logs are not shipped to a remote or immutable sink",
    ),
    "REG-DELETION-PROTECTION-OFF": (
        "low",
        "registry or repository deletion protection is disabled",
    ),
    "REG-REPLICATION-PLAINTEXT": (
        "medium",
        "registry replication traffic to peers is not protected by TLS",
    ),
    "REG-REPLICATION-UNFILTERED": (
        "low",
        "replication copies all projects / repositories without filters",
    ),
    "REG-WEBHOOK-INSECURE": (
        "medium",
        "webhook delivery does not require TLS or skips verification",
    ),
    "REG-INCOMPLETE-POSTURE": (
        "info",
        "one or more core registry posture fields are missing or unknown",
    ),
}

REQUIRED_CORE = (
    ("transport.tls", ("transport.tls",)),
    ("authentication.anonymous_pull", ("authentication.anonymous_pull",)),
    ("authorization.project_rbac", ("authorization.project_rbac",)),
    ("content_trust.signature_verification", ("content_trust.signature_verification",)),
    ("scanning.vulnerability_scanning", ("scanning.vulnerability_scanning",)),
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
        if low in TRUE_VALUES:
            return True
        if low in FALSE_VALUES:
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


def _weak_tls(value: object) -> bool:
    text = _text(value).lower()
    if not text:
        return False
    if "ssl" in text:
        return True
    match = re.search(r"(\d+)(?:\.(\d+))?", text)
    if not match:
        return False
    major = int(match.group(1))
    minor = int(match.group(2) or 0)
    return (major, minor) < (1, 2)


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


def _robot_findings(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    robots = _lookup(record, "authorization.robot_accounts", "robot_accounts")
    if not isinstance(robots, list):
        if _bool(_lookup(record, "authorization.robot_accounts_scoped", "authorization.robot_scoped")) is False:
            findings.append(
                _finding(
                    "REG-ROBOT-OVERPRIVILEGED",
                    source,
                    "robot accounts are not explicitly scoped to least privilege",
                )
            )
        return findings
    for index, robot in enumerate(robots, start=1):
        if not isinstance(robot, dict):
            continue
        name = _text(robot.get("name") or robot.get("id")) or f"robot#{index}"
        role = _text(robot.get("role") or robot.get("permission")).lower()
        scope = _text(robot.get("scope") or robot.get("repository") or robot.get("project"))
        if role in ADMIN_ROLES or "*" in scope:
            findings.append(
                _finding(
                    "REG-ROBOT-OVERPRIVILEGED",
                    source,
                    f"robot account {name!r} has role={role or 'unspecified'!r} scope={scope or 'unspecified'!r}",
                )
            )
        has_expiry = _bool(robot.get("has_expiry", robot.get("expires")))
        if robot.get("expires") == "never" or has_expiry is False or _bool(robot.get("no_expiry")) is True:
            findings.append(
                _finding("REG-ROBOT-NO-EXPIRY", source, f"robot account {name!r} credentials have no expiry")
            )
    return findings


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []

    if _bool(_lookup(record, "transport.tls", "transport.tls_enabled")) is False:
        findings.append(_finding("REG-PLAINTEXT-TRANSPORT", source, "registry transport.tls is disabled"))
    if _weak_tls(_lookup(record, "transport.tls_min_version", "transport.min_tls_version")):
        findings.append(
            _finding(
                "REG-TLS-WEAK-VERSION",
                source,
                f"registry allows TLS below 1.2 ({_text(_lookup(record, 'transport.tls_min_version', 'transport.min_tls_version'))})",
            )
        )

    if _bool(_lookup(record, "authentication.anonymous_pull", "authentication.allow_anonymous_pull")) is True:
        findings.append(_finding("REG-ANONYMOUS-PULL", source, "anonymous image pulls are allowed"))
    if _bool(_lookup(record, "authentication.anonymous_push", "authentication.allow_anonymous_push")) is True:
        findings.append(_finding("REG-ANONYMOUS-PUSH", source, "anonymous image pushes are allowed"))
    if _bool(_lookup(record, "authorization.push_requires_auth", "authentication.push_requires_auth")) is False:
        findings.append(_finding("REG-PUSH-AUTH-MISSING", source, "pushes are accepted without authentication"))
    password_changed = _bool(
        _lookup(record, "authentication.default_admin_password_changed", "authentication.admin_password_changed")
    )
    default_admin_active = _bool(_lookup(record, "authentication.default_admin_enabled", "authentication.default_admin"))
    if password_changed is False or (default_admin_active is True and password_changed is not True):
        findings.append(
            _finding(
                "REG-DEFAULT-ADMIN",
                source,
                "default administrator account is active or its default password is unchanged",
            )
        )

    if _bool(_lookup(record, "operations.management_ui_public", "operations.admin_ui_public")) is True:
        findings.append(_finding("REG-ADMIN-UI-PUBLIC", source, "registry management UI is publicly reachable"))
    if _bool(_lookup(record, "operations.admin_api_public")) is True:
        findings.append(_finding("REG-ADMIN-API-PUBLIC", source, "registry admin API is publicly reachable"))
    if _bool(_lookup(record, "authorization.project_rbac", "authorization.rbac_enabled")) is False:
        findings.append(_finding("REG-RBAC-DISABLED", source, "project-level RBAC is disabled"))
    public_projects = _lookup(record, "authorization.public_projects", "authorization.public")
    if isinstance(public_projects, (list, tuple)) and any(_text(item) for item in public_projects):
        names = ", ".join(_text(item) for item in public_projects[:10])
        findings.append(_finding("REG-PUBLIC-PROJECT", source, f"public projects are configured: {names}"))
    elif isinstance(public_projects, str) and public_projects.strip():
        findings.append(_finding("REG-PUBLIC-PROJECT", source, f"public projects are configured: {public_projects.strip()}"))
    findings.extend(_robot_findings(record, source))
    if _bool(_lookup(record, "authentication.robot_account_expiry", "authorization.robot_account_expiry")) is False:
        findings.append(_finding("REG-ROBOT-NO-EXPIRY", source, "robot account credentials have no expiry policy"))

    if _bool(_lookup(record, "content_trust.signature_verification", "content_trust.enabled")) is False:
        findings.append(
            _finding("REG-SIGNATURE-VERIFY-OFF", source, "image signature / content trust verification is disabled")
        )
    if _bool(_lookup(record, "content_trust.block_unsigned")) is False:
        findings.append(_finding("REG-BLOCK-UNSIGNED-OFF", source, "unsigned images are not blocked"))
    if _bool(_lookup(record, "content_trust.immutable_tags", "content_trust.immutable_tag_rules")) is False:
        findings.append(_finding("REG-IMMUTABLE-TAGS-OFF", source, "image tags are mutable"))
    if _bool(_lookup(record, "content_trust.sbom_attestation", "content_trust.sbom")) is False:
        findings.append(_finding("REG-SBOM-MISSING", source, "SBOM / provenance attestation is not generated or stored"))

    scanning = _bool(_lookup(record, "scanning.vulnerability_scanning", "scanning.enabled"))
    scan_on_push = _bool(_lookup(record, "scanning.scan_on_push"))
    if scanning is False or scan_on_push is False:
        findings.append(
            _finding("REG-SCAN-ON-PUSH-OFF", source, "vulnerability scanning is disabled or not triggered on push")
        )
    block_severity = _text(_lookup(record, "scanning.block_severity", "scanning.block_on_severity")).lower()
    if block_severity in UNSAFE_BLOCK_SEVERITY:
        findings.append(
            _finding(
                "REG-SCAN-NOT-ENFORCED",
                source,
                f"vulnerable images are not blocked (block_severity={block_severity!r})",
            )
        )

    if _bool(_lookup(record, "retention.retention_policy", "retention.enabled")) is False:
        findings.append(_finding("REG-RETENTION-OFF", source, "tag retention policy is disabled"))
    if _bool(_lookup(record, "retention.garbage_collection_enabled", "retention.gc_enabled")) is False:
        findings.append(_finding("REG-GC-OFF", source, "garbage collection is disabled"))

    if _bool(_lookup(record, "operations.audit_logging", "operations.audit_log_enabled")) is False:
        findings.append(_finding("REG-AUDIT-LOG-OFF", source, "registry audit logging is disabled"))
    if _bool(_lookup(record, "operations.audit_log_remote", "operations.audit_log_forwarding")) is False:
        findings.append(_finding("REG-AUDIT-REMOTE-OFF", source, "audit logs are not shipped to a remote or immutable sink"))
    if _bool(_lookup(record, "operations.deletion_protection")) is False:
        findings.append(_finding("REG-DELETION-PROTECTION-OFF", source, "deletion protection is disabled"))
    if _bool(_lookup(record, "operations.replication_tls", "operations.replication_tls_enabled")) is False:
        findings.append(_finding("REG-REPLICATION-PLAINTEXT", source, "replication traffic to peers is not protected by TLS"))
    if _bool(_lookup(record, "operations.replication_filtered", "operations.replication_has_filters")) is False:
        findings.append(
            _finding("REG-REPLICATION-UNFILTERED", source, "replication copies all projects / repositories without filters")
        )
    if _bool(_lookup(record, "operations.webhook_tls", "operations.webhook_require_tls")) is False:
        findings.append(_finding("REG-WEBHOOK-INSECURE", source, "webhook delivery does not require TLS"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(
            _finding(
                "REG-INCOMPLETE-POSTURE",
                source,
                "missing or unknown core posture field(s): " + ", ".join(missing),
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
                errors.append(f"{label}: no recognised registry posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported container registry posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:36} {severity:6} {description}")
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
        print(f"check_registry_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:36} {item.source}")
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
