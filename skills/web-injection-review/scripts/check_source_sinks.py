#!/usr/bin/env python3
"""Offline heuristic scan for injection-prone sinks in source code (no payloads).

Line-based candidates for SQL string building, shell invocation, dynamic code execution,
server-side template construction from user input and unsafe deserialization. It only greps
local source text; it never sends a probe, never runs target code and never modifies files.

Usage:
    python check_source_sinks.py --path ./src
    python check_source_sinks.py --path app.py --json --fail-on high
    python check_source_sinks.py --list-rules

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
SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".rs", ".swift", ".sql"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", "vendor"}
USER_INPUT_RE = re.compile(
    r"(?i)(request\.(?:args|form|json|values|GET|POST|query|params|files|data)|req\.(?:query|params|body)"
    r"|c\.(?:Query|Param|PostForm)|r\.URL\.Query|@RequestParam|@PathVariable|GetQuery|params\[|query\.get\("
    r"|ctx\.query|request\.getParameter|\$_GET|\$_POST|context\.Request)"
)
SQL_RE = re.compile(r"(?i)\b(select\b[^\n]*\bfrom\b|insert\s+into\b|update\s+[a-z0-9_.\"`]+\s+set\b|delete\s+from\b)")
SQL_CONCAT_RE = re.compile(r"(f[\"']|\+\s*[\"'A-Za-z_]|\.format\s*\(|%\s*\(|\$\{|\|\|\s*[\"'A-Za-z_])")
SHELL_RE = re.compile(
    r"(?i)(shell\s*=\s*True|\bos\.system\s*\(|\bos\.popen\s*\(|exec\.Command\s*\(\s*[\"'](?:sh|bash|cmd)"
    r"|child_process\.exec\s*\(|Runtime\.getRuntime\(\)\.exec\s*\()"
)
CODE_EXEC_RE = re.compile(r"(?i)(?:\beval\s*\(|\bexec\s*\()")
TEMPLATE_RE = re.compile(r"(?i)(render_template_string\s*\(|jinja2\.Template\s*\(|Template\s*\(|from_string\s*\()")
DESER_RE = re.compile(r"(?i)(pickle\.loads?\s*\(|marshal\.loads\s*\(|\.unserialize\s*\(|yaml\.load\s*\()")

RULES = {
    "INJ-SQL-CONCAT": ("high", "SQL keyword with string concatenation / formatting on the same line"),
    "INJ-CMD-SHELL": ("high", "shell invocation (shell=True, os.system, sh -c, Runtime.exec)"),
    "INJ-CODE-EXEC": ("high", "eval()/exec() on a line that also references request input"),
    "INJ-TEMPLATE-INJECTION": ("high", "server-side template built from request input"),
    "INJ-UNSAFE-DESERIALIZATION": ("high", "pickle / marshal / yaml.load / unserialize call (yaml.safe_load is fine)"),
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
                errors.append(f"{path}: no source files found")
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


def scan_text(text: str, path: str) -> list[Finding]:
    findings: list[Finding] = []
    for index, line in enumerate(text.splitlines()):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//", "/*", "*")):
            continue
        user_input = bool(USER_INPUT_RE.search(line))
        if SQL_RE.search(line) and SQL_CONCAT_RE.search(line):
            findings.append(Finding("INJ-SQL-CONCAT", "high", source, line.strip()[:140]))
        if SHELL_RE.search(line):
            findings.append(Finding("INJ-CMD-SHELL", "high", source, line.strip()[:140]))
        if CODE_EXEC_RE.search(line) and user_input:
            findings.append(Finding("INJ-CODE-EXEC", "high", source, line.strip()[:140]))
        if TEMPLATE_RE.search(line) and user_input:
            findings.append(Finding("INJ-TEMPLATE-INJECTION", "high", source, line.strip()[:140]))
        if DESER_RE.search(line) and "SafeLoader" not in line:
            findings.append(Finding("INJ-UNSAFE-DESERIALIZATION", "high", source, line.strip()[:140]))
    return findings


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        findings.extend(scan_text(text, str(path)))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic scan for injection-prone sinks in source code.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:28} {severity:6} {description}")
        return 0
    if not args.paths:
        parser.error("at least one --path is required")

    files, findings, errors = scan_paths(args.paths)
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
        print(f"check_source_sinks: {len(files)} file(s)")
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
