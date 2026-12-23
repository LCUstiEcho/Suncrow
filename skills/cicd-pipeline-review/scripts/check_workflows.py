#!/usr/bin/env python3
"""Offline heuristic checks for GitHub Actions and GitLab CI workflow files.

Reads local workflow YAML (GitHub Actions ``.github/workflows/*.yml``; GitLab ``.gitlab-ci.yml``)
and reports privilege, trigger, expression-injection and action-pinning candidates. It never
triggers a pipeline, never calls the GitHub / GitLab API and never modifies the input.
Requires PyYAML (``python -m pip install pyyaml``).

Usage:
    python check_workflows.py --path .github/workflows
    python check_workflows.py --path .github/workflows/ci.yml --json --fail-on high
    python check_workflows.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, YAML parse error or no recognised workflow.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

try:
    import yaml
except ImportError:  # pragma: no cover - exercised only without PyYAML
    print("PyYAML is required: python -m pip install pyyaml", file=sys.stderr)
    sys.exit(2)

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SUFFIXES = {".yml", ".yaml"}
SHA_RE = re.compile(r"[0-9a-fA-F]{40}")
EXPR_IN_RUN_RE = re.compile(r"\$\{\{\s*github\.(?:event|head_ref|head\.ref)\b")
CURL_PIPE_RE = re.compile(r"(?i)(curl|wget)[^\n|]*\|\s*(?:sh|bash|sudo\s+sh)\b")
PR_HEAD_REF_RE = re.compile(r"github\.event\.pull_request\.head")

RULES = {
    "CICD-PULL-REQUEST-TARGET": ("medium", "workflow uses pull_request_target"),
    "CICD-UNTRUSTED-CHECKOUT": ("high", "pull_request_target workflow checks out the PR head"),
    "CICD-SCRIPT-INJECTION": ("high", "run step interpolates github.event / head_ref expression directly into the shell script"),
    "CICD-ACTION-UNPINNED": ("low", "uses: action reference is not pinned to a full 40-character commit SHA"),
    "CICD-PERMISSIONS-WRITE-ALL": ("high", "workflow permissions is write-all"),
    "CICD-NO-TOPLEVEL-PERMISSIONS": ("info", "no top-level permissions block (default token permissions apply)"),
    "CICD-SELF-HOSTED": ("medium", "job runs on a self-hosted runner"),
    "CICD-CURL-PIPE-SH": ("medium", "curl / wget output piped to a shell in a workflow"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _as_text(value: object) -> str:
    if isinstance(value, str):
        return value
    return json.dumps(value, ensure_ascii=True)


def analyse_github(doc: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    on_text = _as_text(doc.get("on"))
    uses_prt = "pull_request_target" in on_text
    if uses_prt:
        findings.append(Finding("CICD-PULL-REQUEST-TARGET", "medium", where, "on: pull_request_target"))

    permissions = doc.get("permissions")
    if permissions is None:
        findings.append(Finding("CICD-NO-TOPLEVEL-PERMISSIONS", "info", where, "no top-level permissions block"))
    else:
        perm_text = _as_text(permissions)
        if "write-all" in perm_text:
            findings.append(Finding("CICD-PERMISSIONS-WRITE-ALL", "high", where, "permissions: write-all"))

    jobs = doc.get("jobs")
    if not isinstance(jobs, dict):
        return findings
    for job_id, job in jobs.items():
        if not isinstance(job, dict):
            continue
        job_where = f"{where}#jobs.{job_id}"
        if "self-hosted" in _as_text(job.get("runs-on")):
            findings.append(Finding("CICD-SELF-HOSTED", "medium", job_where, "runs-on includes self-hosted"))
        steps = job.get("steps")
        if not isinstance(steps, list):
            continue
        for index, step in enumerate(steps):
            if not isinstance(step, dict):
                continue
            step_where = f"{job_where}.steps[{index}]"
            uses = str(step.get("uses", "")).strip()
            if uses and not uses.startswith(("./", "docker://")):
                ref = uses.rsplit("@", 1)[1] if "@" in uses else ""
                if not SHA_RE.fullmatch(ref):
                    findings.append(Finding("CICD-ACTION-UNPINNED", "low", step_where, uses))
            run = step.get("run")
            if isinstance(run, str) and EXPR_IN_RUN_RE.search(run):
                findings.append(Finding("CICD-SCRIPT-INJECTION", "high", step_where, run.strip().splitlines()[0][:120]))
            if uses_prt and uses.startswith("actions/checkout"):
                with_block = step.get("with") if isinstance(step.get("with"), dict) else {}
                if PR_HEAD_REF_RE.search(str(with_block.get("ref", ""))):
                    findings.append(Finding("CICD-UNTRUSTED-CHECKOUT", "high", step_where, "checks out github.event.pull_request.head"))
    return findings


def analyse_gitlab(text: str, where: str) -> list[Finding]:
    findings: list[Finding] = []
    for index, line in enumerate(text.splitlines()):
        if line.lstrip().startswith("#"):
            continue
        if CURL_PIPE_RE.search(line):
            findings.append(Finding("CICD-CURL-PIPE-SH", "medium", f"{where}:{index + 1}", line.strip()[:140]))
    return findings


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                p
                for p in path.rglob("*")
                if p.is_file()
                and p.suffix.lower() in SUFFIXES
                and (".github" in p.parts or p.name.lower() in {".gitlab-ci.yml", ".gitlab-ci.yaml"})
            )
            if not found:
                errors.append(f"{path}: no GitHub Actions / GitLab CI workflow files found")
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
    recognised = 0
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        if path.name.lower() in {".gitlab-ci.yml", ".gitlab-ci.yaml"}:
            findings.extend(analyse_gitlab(text, str(path)))
            recognised += 1
            continue
        try:
            docs = list(yaml.load_all(text, Loader=yaml.BaseLoader))
        except yaml.YAMLError as exc:
            errors.append(f"{path}: cannot parse YAML: {exc}")
            continue
        github_docs = [doc for doc in docs if isinstance(doc, dict) and isinstance(doc.get("jobs"), dict)]
        if not github_docs:
            errors.append(f"{path}: no recognised GitHub Actions jobs mapping")
            continue
        recognised += 1
        for doc in github_docs:
            findings.extend(analyse_github(doc, str(path)))
    if not errors and recognised == 0:
        errors.append("no recognised CI workflow found")
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for GitHub Actions / GitLab CI workflows.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
        return 0
    if not args.paths:
        parser.error("at least one --path is required")

    files, findings, errors, recognised = scan_paths(args.paths)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "recognised": recognised, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_workflows: {len(files)} file(s), {recognised} recognised")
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
