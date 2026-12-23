#!/usr/bin/env python3
"""Offline heuristic scan for XSS-prone DOM sinks and weak CSP directives in local files.

Line-based candidates for innerHTML / outerHTML / document.write / insertAdjacentHTML,
framework raw-HTML escapes, eval / new Function and CSP directives containing unsafe-inline,
unsafe-eval or a script-src wildcard. It never renders a page, never runs browser code and never
modifies files.

Usage:
    python check_xss_sinks.py --path ./src
    python check_xss_sinks.py --path index.html --json --fail-on high
    python check_xss_sinks.py --list-rules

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
SUFFIXES = {".js", ".ts", ".jsx", ".tsx", ".vue", ".svelte", ".html", ".htm", ".php", ".py", ".java", ".kt", ".cs", ".erb", ".hbs", ".ejs", ".conf", ".json", ".yaml", ".yml", ".txt"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
HTML_SINK_RE = re.compile(r"(?i)(\.innerHTML\s*=|\.outerHTML\s*=|insertAdjacentHTML\s*\(|document\.write\s*\(|document\.writeln\s*\()")
FRAMEWORK_SINK_RE = re.compile(r"(dangerouslySetInnerHTML|bypassSecurityTrustHtml|\bv-html\b|\[innerHTML\])")
EVAL_RE = re.compile(r"(?i)(?:\beval\s*\(|new\s+Function\s*\()")
CSP_HINT_RE = re.compile(r"(?i)(script-src|content-security-policy)")
CSP_UNSAFE_INLINE_RE = re.compile(r"(?i)'unsafe-inline'")
CSP_UNSAFE_EVAL_RE = re.compile(r"(?i)'unsafe-eval'")
CSP_WILDCARD_RE = re.compile(r"(?i)script-src[^;\n]*\*")
LITERAL_ASSIGN_RE = re.compile(r"=\s*([\"'])[^\"']*\1\s*;?\s*$")

RULES = {
    "XSS-HTML-SINK": ("medium", "innerHTML / outerHTML / document.write / insertAdjacentHTML sink with a non-literal value"),
    "XSS-FRAMEWORK-DANGEROUS": ("high", "framework raw-HTML escape (dangerouslySetInnerHTML, bypassSecurityTrustHtml, v-html, [innerHTML])"),
    "XSS-EVAL": ("medium", "eval() / new Function() in client code"),
    "XSS-CSP-UNSAFE-INLINE": ("medium", "CSP includes 'unsafe-inline'"),
    "XSS-CSP-UNSAFE-EVAL": ("medium", "CSP includes 'unsafe-eval'"),
    "XSS-CSP-WILDCARD": ("medium", "CSP script-src includes a wildcard"),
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
                errors.append(f"{path}: no client / template files found")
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
        if stripped.startswith(("//", "/*", "*", "<!--")):
            continue
        if HTML_SINK_RE.search(line) and not LITERAL_ASSIGN_RE.search(line):
            findings.append(Finding("XSS-HTML-SINK", "medium", source, line.strip()[:140]))
        if FRAMEWORK_SINK_RE.search(line):
            findings.append(Finding("XSS-FRAMEWORK-DANGEROUS", "high", source, line.strip()[:140]))
        if EVAL_RE.search(line):
            findings.append(Finding("XSS-EVAL", "medium", source, line.strip()[:140]))
        if CSP_HINT_RE.search(line):
            if CSP_UNSAFE_INLINE_RE.search(line):
                findings.append(Finding("XSS-CSP-UNSAFE-INLINE", "medium", source, line.strip()[:140]))
            if CSP_UNSAFE_EVAL_RE.search(line):
                findings.append(Finding("XSS-CSP-UNSAFE-EVAL", "medium", source, line.strip()[:140]))
            if CSP_WILDCARD_RE.search(line):
                findings.append(Finding("XSS-CSP-WILDCARD", "medium", source, line.strip()[:140]))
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
    parser = argparse.ArgumentParser(description="Offline heuristic scan for XSS-prone sinks and weak CSP directives.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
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
        print(f"check_xss_sinks: {len(files)} file(s)")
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
