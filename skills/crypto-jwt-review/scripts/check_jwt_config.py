#!/usr/bin/env python3
"""Offline heuristic checks for JWT verification configuration in source / config files.

Scans local text files for insecure JWT verification habits: ``none`` in the accepted algorithm
list, signature or expiry verification disabled, a PyJWT ``jwt.decode(...)`` call without an
``algorithms`` argument, and hard-coded HMAC secrets. It never mints, decodes or verifies a
token and never touches the network.

Usage:
    python check_jwt_config.py --path ./src
    python check_jwt_config.py --path auth.py --json --fail-on high
    python check_jwt_config.py --list-rules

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
SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".yaml", ".yml", ".json", ".toml", ".env", ".conf", ".properties", ".xml", ".txt"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}

ALG_NONE_RE = re.compile(r"(?i)[\"']?(?:algorithms?|allowed[_-]?algs?)[\"']?\s*[:=]\s*\[?[^\n\]]*[\"']none[\"']")
ALG_FIELD_NONE_RE = re.compile(r"(?i)\balg\s*[:=]\s*[\"']none[\"']")
VERIFY_OFF_RE = re.compile(r"(?i)verify(?:_signature)?\s*[\"']?\s*[:=]\s*(?:false|0)\b")
EXP_OFF_RE = re.compile(r"(?i)(?:verify_exp|require_exp|check_exp)\s*[\"']?\s*[:=]\s*(?:false|0)\b")
SECRET_RE = re.compile(
    r"(?i)\b(jwt[_-]?(?:secret|key)|secret[_-]?key|signing[_-]?key|hmac[_-]?secret|token[_-]?secret)\b\s*[:=]\s*[\"']([^\"']{8,})[\"']"
)
PLACEHOLDER_RE = re.compile(r"(?i)(changeme|change-me|placeholder|example|dummy|your[_-]|xxxx|redacted|replace[_-]?me|^\$\{|^\{\{|^<)")

RULES = {
    "JWT-ALG-NONE": ("high", "'none' is accepted in an algorithm list or alg field"),
    "JWT-VERIFY-OFF": ("high", "signature verification disabled (verify_signature / verify = false)"),
    "JWT-EXP-OFF": ("high", "expiry verification disabled (verify_exp = false)"),
    "JWT-DECODE-NO-ALGS": ("high", "PyJWT jwt.decode(...) call does not pass an algorithms argument"),
    "JWT-HARDCODED-SECRET": ("high", "hard-coded JWT / signing secret literal (non-placeholder)"),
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


def _decode_calls(text: str):
    """Yield (offset, call_text) for every ``jwt.decode(`` call using balanced parentheses."""
    for match in re.finditer(r"jwt\.decode\s*\(", text):
        depth = 1
        index = match.end()
        while index < len(text) and depth:
            char = text[index]
            if char == "(":
                depth += 1
            elif char == ")":
                depth -= 1
            index += 1
        yield match.start(), text[match.start() : index]


def scan_text(text: str, path: str) -> list[Finding]:
    findings: list[Finding] = []
    lines = text.splitlines()
    for index, line in enumerate(lines):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//")):
            continue
        if ALG_NONE_RE.search(line) or ALG_FIELD_NONE_RE.search(line):
            findings.append(Finding("JWT-ALG-NONE", "high", source, line.strip()[:120]))
        if VERIFY_OFF_RE.search(line):
            findings.append(Finding("JWT-VERIFY-OFF", "high", source, line.strip()[:120]))
        if EXP_OFF_RE.search(line):
            findings.append(Finding("JWT-EXP-OFF", "high", source, line.strip()[:120]))
        match = SECRET_RE.search(line)
        if match:
            value = match.group(2)
            if not PLACEHOLDER_RE.search(value) and "env" not in line.lower():
                masked = value[:2] + "…" + f"({len(value)} chars)"
                findings.append(Finding("JWT-HARDCODED-SECRET", "high", source, f"{match.group(1)} = {masked}"))
    for offset, call in _decode_calls(text):
        if "algorithms" in call:
            continue
        line_no = text.count("\n", 0, offset) + 1
        findings.append(Finding("JWT-DECODE-NO-ALGS", "high", f"{path}:{line_no}", "jwt.decode(...) without algorithms="))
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for JWT verification configuration.")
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
        print(f"check_jwt_config: {len(files)} file(s)")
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
