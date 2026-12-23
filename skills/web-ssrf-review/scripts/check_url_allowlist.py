#!/usr/bin/env python3
"""Offline heuristic scan for SSRF-prone fetch calls and weak URL allow-list logic.

Line-based candidates plus balanced call scanning for multi-line fetch calls: request / user input
passed to an HTTP client, allow-list values containing a wildcard, ``startswith('http')`` used as
validation, block-list-only checks of loopback / metadata addresses and explicit
``allow_redirects=True``. It never sends a request, never resolves a host and never modifies files.

Usage:
    python check_url_allowlist.py --path ./src
    python check_url_allowlist.py --path fetcher.py --json --fail-on high
    python check_url_allowlist.py --list-rules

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
SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".yaml", ".yml", ".json", ".env", ".conf", ".toml", ".properties"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
USER_INPUT_RE = re.compile(
    r"(?i)(request\.(?:args|form|json|values|GET|POST|query|params|files|data)|req\.(?:query|params|body)"
    r"|c\.(?:Query|Param|PostForm)|r\.URL\.Query|@RequestParam|@PathVariable|GetQuery|params\[|query\.get\("
    r"|ctx\.query|request\.getParameter|\$_GET|\$_POST|context\.Request"
    r"|request\.get_(?:json|data)\s*\("
    r"|\b(?:user|input|req|request|target|dest|next|callback|image|feed|webhook|remote|external)_?(?:url|uri)\b)"
)
FETCH_RE = re.compile(
    r"(?i)(requests\.(?:get|post|put|patch|delete|head|request)\s*\(|httpx\.\w+\s*\(|urlopen\s*\("
    r"|http\.(?:Get|Post|NewRequest)\s*\(|axios\.(?:get|post|put|request)\s*\(|\bfetch\s*\(|curl_exec\s*\("
    r"|file_get_contents\s*\(|(?:session|client|http_client)\.(?:get|post|put|patch|delete|head|request)\s*\("
    r"|RestTemplate|WebClient|Net::HTTP)"
)
MULTILINE_FETCH_RE = re.compile(
    r"(?i)(requests\.(?:get|post|put|patch|delete|head|request)\s*\(|httpx\.\w+\s*\(|urlopen\s*\("
    r"|http\.(?:Get|Post|NewRequest)\s*\(|axios\.(?:get|post|put|request)\s*\(|\bfetch\s*\(|curl_exec\s*\("
    r"|file_get_contents\s*\(|(?:session|client|http_client)\.(?:get|post|put|patch|delete|head|request)\s*\()"
)
ALLOWLIST_WILDCARD_RE = re.compile(
    r"(?i)(allow(?:ed)?[_ -]?(?:hosts?|domains?|urls?|origins?)|whitelist)[^\n]{0,40}([\"']\*[\"']|\.\*|\^https?\?://\.\*)"
)
STARTSWITH_RE = re.compile(r"(?i)(\.startswith\s*\(|\.StartsWith\s*\()[^\n]*https?://")
BLOCKLIST_RE = re.compile(r"(?i)(blocklist|denylist|blacklist)")
BLOCKLIST_TARGET_RE = re.compile(r"(127\.0\.0\.1|localhost|169\.254\.169\.254|::1)")
REDIRECTS_ON_RE = re.compile(r"(?i)allow_redirects\s*=\s*True")

RULES = {
    "SSRF-FETCH-INPUT": ("medium", "HTTP client call on the same line as user-controlled URL input"),
    "SSRF-ALLOWLIST-WILDCARD": ("high", "allow-list / whitelist configuration contains a wildcard"),
    "SSRF-STARTSWITH-VALIDATION": ("medium", "startswith('http...') used as URL validation"),
    "SSRF-BLOCKLIST-ONLY": ("medium", "block-list of loopback / metadata targets in code (prefer an allow-list)"),
    "SSRF-REDIRECTS-ON": ("low", "requests allow_redirects=True on a fetch"),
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
                errors.append(f"{path}: no source / config files found")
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
    reported_fetch_lines: set[int] = set()
    for index, line in enumerate(text.splitlines()):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//", "/*", "*")):
            continue
        if re.match(r"(?i)^\s*(?:async\s+)?(?:def|function|func)\s", line):
            continue
        if FETCH_RE.search(line) and USER_INPUT_RE.search(line):
            findings.append(Finding("SSRF-FETCH-INPUT", "medium", source, line.strip()[:140]))
            reported_fetch_lines.add(index + 1)
        if ALLOWLIST_WILDCARD_RE.search(line):
            findings.append(Finding("SSRF-ALLOWLIST-WILDCARD", "high", source, line.strip()[:140]))
        if STARTSWITH_RE.search(line):
            findings.append(Finding("SSRF-STARTSWITH-VALIDATION", "medium", source, line.strip()[:140]))
        if BLOCKLIST_RE.search(line) and BLOCKLIST_TARGET_RE.search(line):
            findings.append(Finding("SSRF-BLOCKLIST-ONLY", "medium", source, line.strip()[:140]))
        if REDIRECTS_ON_RE.search(line):
            findings.append(Finding("SSRF-REDIRECTS-ON", "low", source, line.strip()[:140]))
    for match in MULTILINE_FETCH_RE.finditer(text):
        open_index = match.end() - 1
        depth = 0
        quote: str | None = None
        escaped = False
        close_index = open_index
        for index in range(open_index, len(text)):
            char = text[index]
            if quote is not None:
                if escaped:
                    escaped = False
                elif char == "\\":
                    escaped = True
                elif char == quote:
                    quote = None
                continue
            if char in "\"'`":
                quote = char
            elif char == "(":
                depth += 1
            elif char == ")":
                depth -= 1
                if depth == 0:
                    close_index = index + 1
                    break
        call = text[match.start() : close_index]
        line_no = text.count("\n", 0, match.start()) + 1
        if "\n" in call and line_no not in reported_fetch_lines and USER_INPUT_RE.search(call):
            findings.append(
                Finding(
                    "SSRF-FETCH-INPUT",
                    "medium",
                    f"{path}:{line_no}",
                    call.replace("\n", " ")[:140],
                )
            )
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
    parser = argparse.ArgumentParser(description="Offline heuristic scan for SSRF-prone fetch calls and weak allow-list logic.")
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
        print(f"check_url_allowlist: {len(files)} file(s)")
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
