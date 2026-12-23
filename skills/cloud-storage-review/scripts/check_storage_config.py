#!/usr/bin/env python3
"""Offline heuristic checks for exported object-storage configuration (JSON).

Accepts local JSON exports and walks every object looking for known shapes:

* AWS-style bucket policies (``Statement`` with ``Principal``), IAM bindings (``bindings`` with
  ``allUsers`` / ``allAuthenticatedUsers``), ACL grants (``Grants`` with the AllUsers URI) and
  common normalised fields (``public_access_block``, ``acl``, ``encryption``, ``versioning``,
  ``logging``);
* Azure-style fields (``allowBlobPublicAccess``, ``publicAccess``, ``supportsHttpsTrafficOnly``,
  ``public_network_access``).

It never calls a cloud API, never modifies input files and never resolves bucket names.

Usage:
    python check_storage_config.py --config path/to/export.json
    python check_storage_config.py --config ./exports --json --fail-on high
    python check_storage_config.py --list-rules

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
PUBLIC_PRINCIPALS = {"*", "allusers", "allauthenticatedusers"}
PUBLIC_ACLS = {"public-read", "public-read-write", "authenticated-read"}
PAB_FIELDS = (
    "blockpublicacls",
    "ignorepublicacls",
    "blockpublicpolicy",
    "restrictpublicbuckets",
)

RULES = {
    "STORAGE-POLICY-PUBLIC-READ": ("high", "bucket policy allows a public principal to read/list"),
    "STORAGE-POLICY-PUBLIC-WRITE": ("high", "bucket policy allows a public principal to write/delete"),
    "STORAGE-POLICY-PUBLIC-OTHER": ("medium", "bucket policy allows a public principal to perform other actions"),
    "STORAGE-PUBLIC-IAM": ("high", "IAM binding includes allUsers or allAuthenticatedUsers"),
    "STORAGE-ACL-PUBLIC": ("high", "ACL is public-read / public-read-write or grants AllUsers"),
    "STORAGE-PAB-DISABLED": ("medium", "public access block has one or more protections disabled"),
    "STORAGE-PUBLIC-BLOB": ("high", "Azure-style configuration allows public blob/container access"),
    "STORAGE-NO-HTTPS-ONLY": ("medium", "Azure-style configuration has supportsHttpsTrafficOnly = false"),
    "STORAGE-NO-ENCRYPTION": ("medium", "configuration explicitly disables encryption"),
    "STORAGE-NO-VERSIONING": ("low", "configuration explicitly disables versioning"),
    "STORAGE-NO-LOGGING": ("low", "configuration explicitly disables access logging"),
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


def _strings(value: object) -> list[str]:
    return [str(item) for item in _as_list(value) if item is not None]


def _is_public_principal(principal: object) -> bool:
    if principal == "*":
        return True
    values = _strings(principal)
    if isinstance(principal, dict):
        values = _strings(principal.get("AWS")) + _strings(principal.get("Service")) + _strings(principal.get("Federated"))
    return any(value.strip().lower() in PUBLIC_PRINCIPALS for value in values)


def _is_trivial_condition(statement: dict) -> bool:
    condition = statement.get("Condition")
    return bool(condition)


def _walk_dicts(node: object, pointer: str = ""):
    if isinstance(node, dict):
        yield node, pointer
        for key, value in node.items():
            yield from _walk_dicts(value, f"{pointer}/{key}")
    elif isinstance(node, list):
        for index, item in enumerate(node):
            yield from _walk_dicts(item, f"{pointer}[{index}]")


def _falsy_setting(value: object) -> bool:
    if value is False or value is None:
        return True
    if isinstance(value, str):
        return value.strip().lower() in {"false", "disabled", "off", "suspended", "none"}
    if isinstance(value, dict):
        for key in ("enabled", "status", "value"):
            if key in value and _falsy_setting(value[key]):
                return True
    return False


def analyse_dict(node: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    lowered = {str(key).lower(): value for key, value in node.items()}

    statements = node.get("Statement")
    if isinstance(statements, dict):
        statements = [statements]
    if isinstance(statements, list):
        for index, statement in enumerate(statements):
            if not isinstance(statement, dict) or str(statement.get("Effect", "Allow")).strip().lower() != "allow":
                continue
            if not _is_public_principal(statement.get("Principal")):
                continue
            actions = [item.lower() for item in _strings(statement.get("Action"))]
            if not actions:
                actions = ["*"]  # NotAction with a public principal is at least as broad
            source = f"{where}/Statement[{index}]"
            cond = " (has Condition; confirm it actually restricts access)" if _is_trivial_condition(statement) else ""
            read = any(action in {"*", "*:*", "s3:*", "s3:getobject", "s3:getobjectversion"} or action.endswith(":get") or action.endswith(":list") or ":list" in action for action in actions)
            write = any(
                action in {"*", "*:*", "s3:*"} or any(hint in action for hint in ("put", "delete", "write", "create", "restore"))
                for action in actions
            )
            if read:
                findings.append(Finding("STORAGE-POLICY-PUBLIC-READ", "high", source, f"public read/list: {', '.join(actions[:5])}{cond}"))
            if write:
                findings.append(Finding("STORAGE-POLICY-PUBLIC-WRITE", "high", source, f"public write/delete: {', '.join(actions[:5])}{cond}"))
            if not read and not write:
                findings.append(Finding("STORAGE-POLICY-PUBLIC-OTHER", "medium", source, f"public actions: {', '.join(actions[:5])}{cond}"))

    bindings = lowered.get("bindings")
    if isinstance(bindings, list):
        for index, binding in enumerate(bindings):
            if not isinstance(binding, dict):
                continue
            members = [member.strip().lower() for member in _strings(binding.get("members"))]
            role = binding.get("role", "(role not recorded)")
            if any(member in PUBLIC_PRINCIPALS for member in members):
                findings.append(Finding("STORAGE-PUBLIC-IAM", "high", f"{where}/bindings[{index}]", f"role {role} bound to public members"))

    grants = lowered.get("grants")
    if isinstance(grants, list):
        for index, grant in enumerate(grants):
            if not isinstance(grant, dict):
                continue
            grant_lower = {str(key).lower(): value for key, value in grant.items()}
            grantee = grant_lower.get("grantee") if isinstance(grant_lower.get("grantee"), dict) else {}
            grantee_values = " ".join(
                _strings(
                    [
                        grantee.get("uri"),
                        grantee.get("emailaddress"),
                        grantee.get("id"),
                        grant_lower.get("uri"),
                        grant_lower.get("grantee"),
                    ]
                )
            )
            if any(token in grantee_values.lower() for token in ("allusers", "allauthenticatedusers")):
                findings.append(
                    Finding("STORAGE-ACL-PUBLIC", "high", f"{where}/Grants[{index}]", f"public grant: {grant_lower.get('permission', 'permission not recorded')}")
                )

    pab = lowered.get("public_access_block") or lowered.get("publicaccessblockconfiguration")
    if isinstance(pab, dict):
        pab_lower = {str(key).lower().replace("_", ""): value for key, value in pab.items()}
        disabled = [name for name in PAB_FIELDS if pab_lower.get(name) is False]
        if disabled:
            findings.append(Finding("STORAGE-PAB-DISABLED", "medium", where, "disabled: " + ", ".join(disabled)))

    acl = lowered.get("acl")
    if isinstance(acl, str) and acl.strip().lower() in PUBLIC_ACLS:
        findings.append(Finding("STORAGE-ACL-PUBLIC", "high", where, f"acl = {acl!r}"))

    if lowered.get("allowblobpublicaccess") is True:
        findings.append(Finding("STORAGE-PUBLIC-BLOB", "high", where, "allowBlobPublicAccess = true"))
    public_access = lowered.get("publicaccess")
    if isinstance(public_access, str) and public_access.strip().lower() in {"blob", "container"}:
        findings.append(Finding("STORAGE-PUBLIC-BLOB", "high", where, f"publicAccess = {public_access!r}"))
    if str(lowered.get("public_network_access", "")).strip().lower() == "enabled":
        findings.append(Finding("STORAGE-PUBLIC-BLOB", "high", where, "public_network_access = Enabled"))
    if lowered.get("supportshttpstrafficonly") is False:
        findings.append(Finding("STORAGE-NO-HTTPS-ONLY", "medium", where, "supportsHttpsTrafficOnly = false"))

    for key in ("encryption", "encrypted"):
        if key in lowered and _falsy_setting(lowered[key]):
            findings.append(Finding("STORAGE-NO-ENCRYPTION", "medium", where, f"{key} is disabled"))
            break
    versioning = lowered.get("versioning")
    if versioning is not None and _falsy_setting(versioning):
        findings.append(Finding("STORAGE-NO-VERSIONING", "low", where, "versioning is disabled or suspended"))
    logging_value = lowered.get("logging")
    if logging_value is not None and _falsy_setting(logging_value):
        findings.append(Finding("STORAGE-NO-LOGGING", "low", where, "logging is disabled"))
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
    objects = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        for node, pointer in _walk_dicts(data):
            objects += 1
            findings.extend(analyse_dict(node, f"{path}{pointer}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, objects


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline storage exposure / hardening checks for JSON exports.")
    parser.add_argument("--config", "-c", action="append", dest="configs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
        return 0
    if not args.configs:
        parser.error("at least one --config path is required")

    files, findings, errors, objects = scan_paths(args.configs)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "objects": objects, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_storage_config: {len(files)} file(s), {objects} object(s)")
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
