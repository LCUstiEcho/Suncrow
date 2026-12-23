#!/usr/bin/env python3
"""Offline heuristic checks for user-controlled file path construction in source code.

Scans local source files line by line for user input flowing into path joins / file reads,
archive extraction without a filter and naive ``..`` stripping. It never requests a file, never
reads target data and never modifies the input.

Usage:
    python check_path_join.py --path ./src
    python check_path_join.py --path handler.py --json --fail-on high
    python check_path_join.py --list-rules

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
SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".c", ".cpp", ".h", ".rs", ".swift"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", "vendor"}
USER_INPUT_RE = re.compile(
    r"(?i)(request\.(?:args|form|json|values|GET|POST|query|params|files)|req\.(?:query|params|body)"
    r"|c\.(?:Query|Param|PostForm)|r\.URL\.Query|@RequestParam|@PathVariable|GetQuery|params\[|query\.get\("
    r"|ctx\.query|request\.getParameter|\$_GET|\$_POST|context\.Request|request\.get_(?:json|data)\s*\()"
)
JOIN_RE = re.compile(r"(?i)(os\.path\.join\s*\(|path\.join\s*\(|filepath\.Join\s*\(|new\s+File\s*\(|Paths\.get\s*\(|Path\.Combine\s*\()")
OPEN_RE = re.compile(
    r"(?i)(\bopen\s*\(|send_file\s*\(|sendFile\s*\(|sendFileSync\s*\(|readFile\s*\(|readFileSync\s*\("
    r"|file_get_contents\s*\(|os\.ReadFile\s*\(|File\.open\s*\(|Files\.readAllBytes\s*\(|res\.download\s*\()"
)
EXTRACT_RE = re.compile(r"(?i)(\.extractall\s*\(|\.extract\s*\()")
WEAK_STRIP_RE = re.compile(r"(?i)\.replace\s*\(\s*[\"']\.\.(?:/|\\\\)?[\"']\s*,\s*[\"']{2}\s*\)")

RULES = {
    "FA-PATH-JOIN-INPUT": ("high", "user-controlled input is joined into a path without a basename() on the same line"),
    "FA-OPEN-INPUT": ("high", "file open / send API receives user-controlled input on the same line"),
    "FA-EXTRACTALL": ("medium", "archive extraction without a filter=/members= argument (zip-slip candidate)"),
    "FA-WEAK-STRIP": ("medium", "naive replace('..', '') style sanitisation (bypassable)"),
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
        if user_input and JOIN_RE.search(line) and "basename" not in line:
            findings.append(Finding("FA-PATH-JOIN-INPUT", "high", source, line.strip()[:140]))
        if user_input and OPEN_RE.search(line):
            findings.append(Finding("FA-OPEN-INPUT", "high", source, line.strip()[:140]))
        if EXTRACT_RE.search(line) and "filter=" not in line and "members=" not in line and "filter " not in line:
            findings.append(Finding("FA-EXTRACTALL", "medium", source, line.strip()[:140]))
        if WEAK_STRIP_RE.search(line):
            findings.append(Finding("FA-WEAK-STRIP", "medium", source, line.strip()[:140]))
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for user-controlled file path handling.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:24} {severity:6} {description}")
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
        print(f"check_path_join: {len(files)} file(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:24} {item.source}")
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
