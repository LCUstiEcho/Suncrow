#!/usr/bin/env python3
"""Offline heuristic checks for insecure client-side storage and debug settings in source code.

Line-based scan of local source / configuration files for tokens written to web storage or
plain preferences, secrets written to logs, insecure Keychain / file-mode attributes and WebView
debug switches. It never runs the app, never inspects a device and never modifies the input.

Usage:
    python check_client_storage.py --path ./src
    python check_client_storage.py --path App.kt --json --fail-on high
    python check_client_storage.py --list-rules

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
SUFFIXES = {".js", ".ts", ".jsx", ".tsx", ".vue", ".svelte", ".java", ".kt", ".swift", ".m", ".mm", ".cs", ".dart", ".py", ".rb", ".php", ".html", ".xml", ".json", ".yaml", ".yml"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", "Pods"}
SECRET_KEY_RE = re.compile(r"(?i)(token|jwt|session|secret|password|passwd|api[_-]?key|credential|authorization|cookie)")
STORAGE_API_RE = re.compile(r"(?i)(localStorage\.setItem|sessionStorage\.setItem|AsyncStorage\.setItem|putString\s*\(|UserDefaults\.standard\.set|forKey\s*:|SharedPreferences)")
LOG_API_RE = re.compile(r"(?i)(console\.log|console\.info|console\.debug|NSLog\s*\(|Log\.[divew]\s*\(|println\s*\(|print\s*\(|println!|logger\.\w+\s*\(|System\.out\.println)")
INSECURE_STORAGE_RE = re.compile(r"(kSecAttrAccessibleAlways(?:ThisDeviceOnly)?|MODE_WORLD_READABLE|MODE_WORLD_WRITEABLE)")
WEBVIEW_DEBUG_RE = re.compile(r"(?i)(setWebContentsDebuggingEnabled\s*\(\s*true|\.openDevTools\s*\(|webView\.debug\s*=\s*true)")

RULES = {
    "STORAGE-PLAINTEXT-TOKEN": ("medium", "token / secret-like key stored through localStorage, AsyncStorage, SharedPreferences or UserDefaults"),
    "STORAGE-LOG-SECRET": ("medium", "log call on the same line as a token / password / secret / cookie / authorization word"),
    "STORAGE-INSECURE-KEYCHAIN": ("high", "kSecAttrAccessibleAlways* or MODE_WORLD_READABLE / MODE_WORLD_WRITEABLE"),
    "STORAGE-WEBVIEW-DEBUG": ("medium", "WebView remote debugging / devtools enabled in code"),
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
                errors.append(f"{path}: no client source files found")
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
        if stripped.startswith(("//", "#", "*", "<!--")):
            continue
        if STORAGE_API_RE.search(line) and SECRET_KEY_RE.search(line):
            findings.append(Finding("STORAGE-PLAINTEXT-TOKEN", "medium", source, line.strip()[:140]))
        if LOG_API_RE.search(line) and SECRET_KEY_RE.search(line):
            findings.append(Finding("STORAGE-LOG-SECRET", "medium", source, line.strip()[:140]))
        if INSECURE_STORAGE_RE.search(line):
            findings.append(Finding("STORAGE-INSECURE-KEYCHAIN", "high", source, INSECURE_STORAGE_RE.search(line).group(0)))
        if WEBVIEW_DEBUG_RE.search(line):
            findings.append(Finding("STORAGE-WEBVIEW-DEBUG", "medium", source, line.strip()[:140]))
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for client-side storage hygiene.")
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
        print(f"check_client_storage: {len(files)} file(s)")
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
