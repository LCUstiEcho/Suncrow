#!/usr/bin/env python3
"""Offline heuristic checks for exported Active Directory ACL / privilege data (JSON).

The script reads a local export with the following optional top-level keys (or a list of such
objects). Export only metadata you are authorised to handle; the script never contacts LDAP,
never resolves SIDs and never modifies the directory.

``domain``             domain name (FQDN or NetBIOS)
``tier0_objects``      list of high-value object names (defaults include the privileged groups)
``privileged_groups``  list of ``{"name": str, "members": [str]}``
``acl_edges``          list of ``{"source": str, "target": str, "right": str, "inherited": bool}``
``accounts``           list of ``{"name": str, "password_not_required": bool,
                       "pwd_never_expires": bool, "trusted_for_delegation": bool,
                       "rbcd_targets": [str]}``
``delegations``        list of ``{"account": str, "type": "constrained" | "rbcd" | "unconstrained"}``

Usage:
    python check_ad_export.py --export ad-export.json
    python check_ad_export.py --export ./exports --json --fail-on high
    python check_ad_export.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.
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
DANGEROUS_RIGHTS = {
    "genericall",
    "genericwrite",
    "writedacl",
    "writeowner",
    "ownername",
    "forcechangepassword",
    "dcsync",
    "replicating directory changes",
    "replicating directory changes all",
    "getchanges",
    "getchangesall",
    "writeproperty",
    "msds-keycredentiallink",
    "allowedtoact",
}
DEFAULT_TIER0 = {
    "domain admins",
    "enterprise admins",
    "administrators",
    "schema admins",
    "account operators",
    "backup operators",
    "domain controllers",
    "krbtgt",
}

RULES = {
    "AD-ACL-DANGEROUS": ("high", "dangerous ACE grants control over a tier-0 / privileged target"),
    "AD-ACL-DANGEROUS-OTHER": ("medium", "dangerous ACE on a non-privileged target"),
    "AD-UNCONSTRAINED-DELEGATION": ("high", "account has unconstrained Kerberos delegation"),
    "AD-RBCD": ("medium", "resource-based constrained delegation present on an account"),
    "AD-CONSTRAINED-DELEGATION": ("low", "constrained delegation present; confirm the target list"),
    "AD-PASSWORD-NOT-REQUIRED": ("high", "account has PASSWD_NOTREQD set"),
    "AD-PWD-NEVER-EXPIRES": ("low", "account has password-never-expires set"),
    "AD-EMPTY-PRIV-GROUP": ("info", "privileged group has no members in the export"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _as_list(value: object) -> list:
    if isinstance(value, list):
        return value
    if value is None:
        return []
    return [value]


def _lower(value: object) -> str:
    return str(value or "").strip().lower()


def analyse_export(obj: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    privileged: dict[str, list[str]] = {}
    for group in _as_list(obj.get("privileged_groups")):
        if isinstance(group, dict):
            name = str(group.get("name", "")).strip()
            if name:
                privileged[name.lower()] = [str(member).lower() for member in _as_list(group.get("members"))]
    tier0 = set(DEFAULT_TIER0)
    tier0.update(str(item).strip().lower() for item in _as_list(obj.get("tier0_objects")) if str(item).strip())
    tier0.update(privileged)
    if obj.get("domain"):
        tier0.add(_lower(obj["domain"]))

    for group_name, members in privileged.items():
        if not members:
            findings.append(Finding("AD-EMPTY-PRIV-GROUP", "info", f"{where}/privileged_groups/{group_name}", "no members in export"))

    for index, edge in enumerate(_as_list(obj.get("acl_edges"))):
        if not isinstance(edge, dict):
            continue
        right = _lower(edge.get("right")).replace("_", " ")
        source = _lower(edge.get("source"))
        target = _lower(edge.get("target"))
        source = _lower(edge.get("source"))
        if right not in DANGEROUS_RIGHTS:
            continue
        if source and source in tier0:
            continue
        source_path = f"{where}/acl_edges[{index}]"
        if target in tier0 or "domain" in target:
            findings.append(
                Finding("AD-ACL-DANGEROUS", "high", source_path, f"{edge.get('source')} --{edge.get('right')}--> {edge.get('target')}")
            )
        else:
            findings.append(
                Finding("AD-ACL-DANGEROUS-OTHER", "medium", source_path, f"{edge.get('source')} --{edge.get('right')}--> {edge.get('target')}")
            )

    for index, account in enumerate(_as_list(obj.get("accounts"))):
        if not isinstance(account, dict):
            continue
        name = account.get("name", f"#{index}")
        source = f"{where}/accounts/{name}"
        if account.get("password_not_required") is True:
            findings.append(Finding("AD-PASSWORD-NOT-REQUIRED", "high", source, "password_not_required = true"))
        if account.get("pwd_never_expires") is True:
            findings.append(Finding("AD-PWD-NEVER-EXPIRES", "low", source, "pwd_never_expires = true"))
        if account.get("trusted_for_delegation") is True:
            findings.append(Finding("AD-UNCONSTRAINED-DELEGATION", "high", source, "trusted_for_delegation = true"))
        rbcd_targets = _as_list(account.get("rbcd_targets"))
        if rbcd_targets:
            findings.append(Finding("AD-RBCD", "medium", source, f"rbcd_targets: {', '.join(str(item) for item in rbcd_targets[:5])}"))

    for index, delegation in enumerate(_as_list(obj.get("delegations"))):
        if not isinstance(delegation, dict):
            continue
        kind = _lower(delegation.get("type"))
        source = f"{where}/delegations[{index}]"
        account = delegation.get("account", "?")
        if kind == "unconstrained":
            findings.append(Finding("AD-UNCONSTRAINED-DELEGATION", "high", source, f"{account}: unconstrained delegation"))
        elif kind == "rbcd":
            findings.append(Finding("AD-RBCD", "medium", source, f"{account}: resource-based constrained delegation"))
        elif kind == "constrained":
            findings.append(Finding("AD-CONSTRAINED-DELEGATION", "low", source, f"{account}: constrained delegation"))
    return findings


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*.json") if p.is_file())
            if not found:
                errors.append(f"{path}: no .json files found")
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


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str], int]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    exports = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        items = data if isinstance(data, list) else [data]
        for index, obj in enumerate(items):
            if not isinstance(obj, dict):
                errors.append(f"{path}: expected a JSON object or list of objects")
                continue
            exports += 1
            findings.extend(analyse_export(obj, str(path) if len(items) == 1 else f"{path}#{index}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, exports


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for exported Active Directory ACL / privilege data.")
    parser.add_argument("--export", "-e", action="append", dest="exports", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
        return 0
    if not args.exports:
        parser.error("at least one --export path is required")

    files, findings, errors, exports = scan_paths(args.exports)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "exports": exports, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_ad_export: {len(files)} file(s), {exports} export(s)")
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
