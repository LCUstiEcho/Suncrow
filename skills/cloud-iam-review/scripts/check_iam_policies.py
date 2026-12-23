#!/usr/bin/env python3
"""Offline heuristic checks for exported IAM policy documents (AWS-style JSON).

Reads local JSON exports (policy documents, role exports with ``AssumeRolePolicyDocument`` /
``Policies``, or arrays of the above; ``PolicyDocument`` may be an embedded JSON string) and
reports wildcard and trust-policy candidates for human review. It never calls a cloud API and
never modifies the input.

Usage:
    python check_iam_policies.py --policy path/to/export.json
    python check_iam_policies.py --policy ./exports --account-id 123456789012 --json --fail-on high
    python check_iam_policies.py --list-rules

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
ACCOUNT_RE = re.compile(r"(?:^|:)(\d{12})(?::|$)")
READ_ACTIONS = {"s3:getobject", "s3:listbucket", "s3:getobjectversion"}
MUTATING_HINTS = ("put", "delete", "create", "update", "attach", "passrole", "write")

RULES = {
    "IAM-ACTION-STAR": ("high", "Allow statement with Action '*'"),
    "IAM-SERVICE-WILDCARD": ("medium", "Allow statement with a service-level wildcard such as 's3:*'"),
    "IAM-RESOURCE-STAR": ("medium", "Allow statement with Resource '*'"),
    "IAM-ADMIN-COMBO": ("high", "Action '*' together with Resource '*'"),
    "IAM-PASSROLE": ("medium", "statement allows iam:PassRole (role-chaining candidate)"),
    "IAM-TRUST-WILDCARD": ("high", "trust policy allows Principal '*'"),
    "IAM-TRUST-CROSS-ACCOUNT": ("high", "trust policy allows an AWS account other than --account-id"),
    "IAM-NOTACTION": ("medium", "Allow statement uses NotAction (inverted allow-list)"),
    "IAM-NOTRESOURCE": ("medium", "Allow statement uses NotResource (inverted resource scope)"),
    "IAM-WILDCARD-NO-CONDITION": ("info", "wildcard statement has no Condition to scope it"),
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


def iter_statement_docs(node: object):
    if isinstance(node, dict):
        if isinstance(node.get("Statement"), (list, dict)):
            yield node
        for key, value in node.items():
            if key == "PolicyDocument" and isinstance(value, str):
                try:
                    parsed = json.loads(value)
                except json.JSONDecodeError:
                    continue
                yield from iter_statement_docs(parsed)
            elif isinstance(value, (dict, list)):
                yield from iter_statement_docs(value)
    elif isinstance(node, list):
        for item in node:
            yield from iter_statement_docs(item)


def _principal_aws(principal: object) -> tuple[list[str], bool]:
    if principal == "*":
        return ["*"], True
    if isinstance(principal, str):
        return [principal], principal == "*"
    if isinstance(principal, dict):
        aws = principal.get("AWS")
        values = _strings(aws)
        return values, "*" in values
    return [], False


def analyse_doc(doc: dict, where: str, account_id: str | None) -> list[Finding]:
    findings: list[Finding] = []
    statements = doc.get("Statement")
    if isinstance(statements, dict):
        statements = [statements]
    if not isinstance(statements, list):
        return findings
    for index, statement in enumerate(statements):
        if not isinstance(statement, dict):
            continue
        source = f"{where}#Statement[{index}]"
        if str(statement.get("Effect", "")).strip().lower() != "allow":
            continue
        actions = [item.lower() for item in _strings(statement.get("Action"))]
        resources = _strings(statement.get("Resource"))
        not_action = statement.get("NotAction")
        not_resource = statement.get("NotResource")
        has_condition = bool(statement.get("Condition"))

        if not_action:
            findings.append(Finding("IAM-NOTACTION", "medium", source, f"NotAction {_strings(not_action)!r}"))
        if not_resource:
            findings.append(Finding("IAM-NOTRESOURCE", "medium", source, f"NotResource {_strings(not_resource)!r}"))

        action_star = any(action in {"*", "*:*"} for action in actions)
        service_wildcard = [action for action in actions if action.endswith(":*") and action not in {"*:*"}]
        resource_star = "*" in resources
        wildcard = action_star or bool(service_wildcard) or resource_star

        if action_star and resource_star:
            findings.append(Finding("IAM-ADMIN-COMBO", "high", source, "Action '*' with Resource '*'"))
        elif action_star:
            findings.append(Finding("IAM-ACTION-STAR", "high", source, "Action '*' on a restricted resource set"))
        if service_wildcard:
            findings.append(
                Finding("IAM-SERVICE-WILDCARD", "medium", source, f"service wildcard: {', '.join(service_wildcard[:5])}")
            )
        if resource_star and not action_star:
            findings.append(Finding("IAM-RESOURCE-STAR", "medium", source, f"Resource '*' for {', '.join(actions[:5]) or 'actions'}"))

        if any(action in {"iam:passrole", "iam:*", "*"} for action in actions) or any(
            action == "iam:*" for action in service_wildcard
        ):
            findings.append(Finding("IAM-PASSROLE", "medium", source, "statement can pass an IAM role"))

        if wildcard and not has_condition:
            findings.append(Finding("IAM-WILDCARD-NO-CONDITION", "info", source, "no Condition scopes this wildcard"))

        principals, principal_star = _principal_aws(statement.get("Principal"))
        if principal_star:
            findings.append(Finding("IAM-TRUST-WILDCARD", "high", source, "Principal '*' in an Allow statement"))
        if account_id and principals:
            foreign = sorted(
                {
                    match.group(1)
                    for principal in principals
                    for match in ACCOUNT_RE.finditer(principal)
                    if match.group(1) != account_id
                }
            )
            if foreign:
                findings.append(
                    Finding("IAM-TRUST-CROSS-ACCOUNT", "high", source, f"foreign account id(s): {', '.join(foreign)}")
                )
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


def scan_policy_files(paths: list[str], account_id: str | None) -> tuple[list[str], list[Finding], list[str], int]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    statements = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        docs = list(iter_statement_docs(data))
        if not docs:
            errors.append(f"{path}: no Statement / PolicyDocument found")
            continue
        for doc_index, doc in enumerate(docs):
            where = str(path) if len(docs) == 1 else f"{path}#doc[{doc_index}]"
            stmt = doc.get("Statement")
            statements += 1 if isinstance(stmt, dict) else len(stmt) if isinstance(stmt, list) else 0
            findings.extend(analyse_doc(doc, where, account_id))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, statements


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline wildcard / trust checks for IAM policy exports.")
    parser.add_argument("--policy", "-p", action="append", dest="policies", default=[])
    parser.add_argument("--account-id", help="trusted AWS account id; principals from other accounts are flagged")
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.policies:
        parser.error("at least one --policy path is required")

    files, findings, errors, statements = scan_policy_files(args.policies, args.account_id)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "statements": statements, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_iam_policies: {len(files)} file(s), {statements} statement(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:26} {item.source}")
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
