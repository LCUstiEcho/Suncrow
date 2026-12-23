#!/usr/bin/env python3
"""Offline gap analysis for an exported endpoint / authorization inventory (JSON).

Reads a local JSON inventory (``{"admin_paths": [...], "endpoints": [...]}`` or a bare list of
endpoints) and flags ownership, tenant, role-wildcard, public-mutation and admin-step-up gaps for
human review. It never sends a request, never changes a role and never touches a target.

Endpoint fields (all optional except ``path``; aliases in ``--help`` are not needed):

``method`` GET/POST/PUT/PATCH/DELETE, ``path``, ``auth`` (required / session / bearer / optional /
none / public), ``roles`` (list), ``object_owner_check`` (bool), ``tenant_scoped`` (bool),
``tenant_check`` (bool), ``mutates`` (bool), ``mfa`` / ``step_up`` / ``strong_auth`` (bool).

Usage:
    python check_authz_matrix.py --inventory endpoints.json
    python check_authz_matrix.py --inventory ./exports --json --fail-on high
    python check_authz_matrix.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.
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
MUTATING_METHODS = {"POST", "PUT", "PATCH", "DELETE"}
PUBLIC_AUTH_VALUES = {"none", "public", "anonymous", "optional"}
PATH_PARAM_RE = re.compile(r"\{[^}]+\}|:[A-Za-z_][A-Za-z0-9_]*|<[^>]+>")

RULES = {
    "AUTHZ-ROLE-WILDCARD": ("high", "roles include '*' or 'any'"),
    "AUTHZ-PUBLIC-MUTATING": ("high", "mutating endpoint is public / anonymous"),
    "AUTHZ-PUBLIC-READ": ("info", "read endpoint is public; confirm it is intended"),
    "AUTHZ-OBJECT-NO-OWNER": ("medium", "path carries an object id but object_owner_check is not true"),
    "AUTHZ-TENANT-NO-CHECK": ("medium", "tenant_scoped endpoint without tenant_check: true"),
    "AUTHZ-STATE-CHANGE-GET": ("medium", "GET endpoint is marked mutates: true"),
    "AUTHZ-ADMIN-NO-STRONG-AUTH": ("medium", "admin path without mfa / step_up / strong_auth: true"),
    "AUTHZ-ROLES-UNSPECIFIED": ("info", "authenticated endpoint lists no roles"),
    "AUTHZ-AUTH-UNSPECIFIED": ("info", "endpoint does not state its auth requirement"),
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


def analyse_inventory(obj: object, where: str) -> tuple[list[Finding], dict]:
    findings: list[Finding] = []
    admin_paths: list[str] = []
    endpoints: list = []
    if isinstance(obj, dict):
        endpoints = obj.get("endpoints") if isinstance(obj.get("endpoints"), list) else []
        admin_paths = [str(item) for item in _as_list(obj.get("admin_paths"))]
    elif isinstance(obj, list):
        endpoints = obj
    public = mutating = admin_endpoints = 0

    for index, endpoint in enumerate(endpoints):
        if not isinstance(endpoint, dict):
            continue
        path = str(endpoint.get("path", ""))
        method = str(endpoint.get("method", "GET")).upper()
        auth = str(endpoint.get("auth", "")).strip().lower()
        roles = [str(role).strip().lower() for role in _as_list(endpoint.get("roles"))]
        mutates = endpoint.get("mutates") is True or method in MUTATING_METHODS
        has_id = bool(PATH_PARAM_RE.search(path))
        is_admin = any(path.startswith(prefix) for prefix in admin_paths) or "/admin" in path.lower()
        if is_admin:
            admin_endpoints += 1
        source = f"{where}#{method} {path or '(no path)'}"

        if not auth:
            findings.append(Finding("AUTHZ-AUTH-UNSPECIFIED", "info", source, "auth requirement not recorded"))
        if any(role in {"*", "any"} for role in roles):
            findings.append(Finding("AUTHZ-ROLE-WILDCARD", "high", source, f"roles: {roles}"))
        is_public = auth in PUBLIC_AUTH_VALUES
        if is_public:
            public += 1
            if mutates:
                findings.append(Finding("AUTHZ-PUBLIC-MUTATING", "high", source, f"{method} endpoint is {auth!r}"))
            else:
                findings.append(Finding("AUTHZ-PUBLIC-READ", "info", source, f"{method} endpoint is {auth!r}"))
        if mutates:
            mutating += 1
        if has_id and endpoint.get("object_owner_check") is not True:
            findings.append(Finding("AUTHZ-OBJECT-NO-OWNER", "medium", source, "object id in path without object_owner_check"))
        if endpoint.get("tenant_scoped") is True and endpoint.get("tenant_check") is not True:
            findings.append(Finding("AUTHZ-TENANT-NO-CHECK", "medium", source, "tenant_scoped without tenant_check"))
        if method == "GET" and endpoint.get("mutates") is True:
            findings.append(Finding("AUTHZ-STATE-CHANGE-GET", "medium", source, "GET with mutates: true"))
        strong = any(endpoint.get(key) is True for key in ("mfa", "step_up", "strong_auth"))
        if is_admin and not strong:
            findings.append(Finding("AUTHZ-ADMIN-NO-STRONG-AUTH", "medium", source, "admin path without step-up / MFA marker"))
        if auth and not is_public and not roles:
            findings.append(Finding("AUTHZ-ROLES-UNSPECIFIED", "info", source, "no roles listed"))

    stats = {"endpoints": len(endpoints), "public": public, "mutating": mutating, "admin": admin_endpoints}
    return findings, stats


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


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str], dict]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    stats = {"endpoints": 0, "public": 0, "mutating": 0, "admin": 0}
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        if not isinstance(data, (dict, list)):
            errors.append(f"{path}: expected a JSON object or list")
            continue
        part_findings, part_stats = analyse_inventory(data, str(path))
        findings.extend(part_findings)
        for key in stats:
            stats[key] += part_stats[key]
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, stats


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline authorization-matrix gap checks for endpoint inventories.")
    parser.add_argument("--inventory", "-i", action="append", dest="inventories", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:28} {severity:6} {description}")
        return 0
    if not args.inventories:
        parser.error("at least one --inventory path is required")

    files, findings, errors, stats = scan_paths(args.inventories)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), **stats, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_authz_matrix: {len(files)} file(s), {stats['endpoints']} endpoint(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:28} {item.source}")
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
