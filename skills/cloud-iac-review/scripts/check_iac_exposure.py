#!/usr/bin/env python3
"""Offline heuristic checks for infrastructure-as-code exposure (Terraform HCL, CloudFormation).

Line-oriented, read-only scanning of local ``.tf`` / ``.tfvars`` / ``.hcl`` / ``.yaml`` /
``.yml`` / ``.json`` files. It never runs ``terraform plan``, never calls a cloud API and never
executes anything from the template. Output is a list of candidates to confirm against the
rendered plan and the deployed resources.

Usage:
    python check_iac_exposure.py --iac ./infra
    python check_iac_exposure.py --iac main.tf --iac template.yaml --json --fail-on high
    python check_iac_exposure.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable input.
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
SUFFIXES = {".tf", ".tfvars", ".hcl", ".yaml", ".yml", ".json"}
SKIP_DIRS = {".git", ".terraform", "node_modules", ".venv", "venv", "__pycache__"}
OPEN_CIDR_RE = re.compile(r"0\.0\.0\.0/0|::/0")
MGMT_PORT_RE = re.compile(
    r"(?i)(?:from_port|to_port|port|ports|port_range|destination_port_range|source_port_range)[^\n]{0,16}"
    r"(?:22|3389|3306|5432|6379|9200|27017|1433|445)\b"
)
ACL_RE = re.compile(r"(?i)\bacl\s*[:=]\s*[\"']?(public-read-write|public-read|public|authenticated-read)\b")
PUBLIC_ACCESSIBLE_RE = re.compile(r"(?i)publicly_?accessible\s*[:=]\s*true\b")
UNENCRYPTED_RE = re.compile(r"(?i)\b(?:encrypted|storage_encrypted|encryption_at_rest)\s*[:=]\s*false\b")
ACTION_STAR_RE = re.compile(r"(?i)[\"']?action[\"']?\s*[:=]\s*\[?\s*[\"']\*[\"']")
RESOURCE_STAR_RE = re.compile(r"(?i)[\"']?resource[\"']?\s*[:=]\s*\[?\s*[\"']\*[\"']")
PRIVILEGED_RE = re.compile(r"(?i)\bprivileged\s*[:=]\s*true\b")
IMAGE_RE = re.compile(r"(?i)(?:^|[\s{,])image(?:_id)?\s*[:=]\s*[\"']?([^\"'\s,#}]+)")

RULES = {
    "IAC-OPEN-CIDR": ("high", "world-open CIDR (0.0.0.0/0 or ::/0) appears in a template"),
    "IAC-OPEN-ADMIN-PORT": ("high", "world-open CIDR near a management / database port literal"),
    "IAC-PUBLIC-ACL": ("high", "ACL is set to a public / authenticated-read value"),
    "IAC-PUBLICLY-ACCESSIBLE": ("high", "publicly_accessible = true (e.g. managed database)"),
    "IAC-UNENCRYPTED": ("medium", "encryption explicitly disabled"),
    "IAC-WILDCARD-ACTION": ("high", "IAM Action '*' in a policy document"),
    "IAC-WILDCARD-RESOURCE": ("medium", "IAM Resource '*' in a policy document"),
    "IAC-PRIVILEGED": ("high", "privileged = true"),
    "IAC-UNPINNED-IMAGE": ("low", "container image has no tag or digest"),
    "IAC-LATEST-TAG": ("low", "container image uses the ':latest' tag"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                p
                for p in path.rglob("*")
                if p.is_file() and p.suffix.lower() in SUFFIXES and not any(part in SKIP_DIRS for part in p.parts)
            )
            if not found:
                errors.append(f"{path}: no IaC files found")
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


def scan_file(path: Path) -> tuple[list[Finding], str | None]:
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [], f"{path}: cannot read: {exc}"
    lines = text.splitlines()
    findings: list[Finding] = []
    admin_port_lines: set[int] = set()
    for index, line in enumerate(lines):
        stripped = line.lstrip()
        if stripped.startswith(("#", "//")):
            continue
        source = f"{path}:{index + 1}"
        if OPEN_CIDR_RE.search(line):
            findings.append(Finding("IAC-OPEN-CIDR", "high", source, "world-open CIDR; confirm intent and scope to expected ports"))
            window = "\n".join(lines[max(0, index - 6) : index + 7])
            if MGMT_PORT_RE.search(window) and index not in admin_port_lines:
                admin_port_lines.add(index)
                findings.append(
                    Finding("IAC-OPEN-ADMIN-PORT", "high", source, "world-open CIDR in the same block as a management / database port")
                )
        match = ACL_RE.search(line)
        if match:
            findings.append(Finding("IAC-PUBLIC-ACL", "high", source, f"acl = {match.group(1)!r}"))
        if PUBLIC_ACCESSIBLE_RE.search(line):
            findings.append(Finding("IAC-PUBLICLY-ACCESSIBLE", "high", source, "publicly_accessible = true"))
        if UNENCRYPTED_RE.search(line):
            findings.append(Finding("IAC-UNENCRYPTED", "medium", source, "encryption explicitly disabled"))
        if ACTION_STAR_RE.search(line):
            findings.append(Finding("IAC-WILDCARD-ACTION", "high", source, "IAM Action '*'"))
        if RESOURCE_STAR_RE.search(line):
            findings.append(Finding("IAC-WILDCARD-RESOURCE", "medium", source, "IAM Resource '*'"))
        if PRIVILEGED_RE.search(line):
            findings.append(Finding("IAC-PRIVILEGED", "high", source, "privileged = true"))
        for match in IMAGE_RE.finditer(line):
            image = match.group(1)
            if any(token in image for token in ("$", "{", "%")):
                continue
            last = image.rsplit("/", 1)[-1]
            if "@sha256:" in image:
                continue
            if ":" not in last:
                findings.append(Finding("IAC-UNPINNED-IMAGE", "low", source, f"image {image!r} has no tag or digest"))
            elif last.endswith(":latest"):
                findings.append(Finding("IAC-LATEST-TAG", "low", source, f"image {image!r} uses :latest"))
    return findings, None


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    for path in files:
        file_findings, error = scan_file(path)
        if error:
            errors.append(error)
            continue
        findings.extend(file_findings)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline line-based exposure checks for IaC templates.")
    parser.add_argument("--iac", "-i", action="append", dest="iacs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.iacs:
        parser.error("at least one --iac path is required")

    files, findings, errors = scan_paths(args.iacs)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_iac_exposure: {len(files)} file(s)")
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
