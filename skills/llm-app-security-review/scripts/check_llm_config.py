#!/usr/bin/env python3
"""Offline heuristic checks for LLM application configuration and call sites.

Scans local source / configuration text for wildcard tool allow-lists, user input concatenated
into the system prompt, prompts written to logs, hard-coded provider API keys, model calls without
a max-token cap and eval / exec on model output. It never calls a model provider, never sends a
prompt and never modifies files.

Usage:
    python check_llm_config.py --path ./app
    python check_llm_config.py --path agent.py --json --fail-on high
    python check_llm_config.py --list-rules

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
SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".yaml", ".yml", ".json", ".toml", ".env", ".conf", ".ini", ".txt"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
TOOL_WILDCARD_RE = re.compile(r"(?i)(?:allowed[_-]?tools?|tool[_-]?allowlist|tools?)\s*[:=]\s*\[?\s*[\"']\*[\"']")
SYSTEM_CONCAT_RE = re.compile(r"(?i)system[_-]?(?:prompt|message)?[^\n]{0,40}(\+|f[\"']|\.format\s*\(|\$\{)")
USER_HINT_RE = re.compile(r"(?i)(user_input|user_message|request\.|req\.|input\s*\(|question|query)")
LOG_API_RE = re.compile(r"(?i)(console\.log|logger\.\w+\s*\(|logging\.\w+\s*\(|\bprint\s*\(|println\s*\()")
PROMPT_HINT_RE = re.compile(r"(?i)(prompt|messages|completion|response\.text|system_message)")
API_KEY_RE = re.compile(r"(?i)(?:openai|anthropic|api)[_-]?key\s*[:=]\s*[\"']([^\"']{12,})[\"']")
PLACEHOLDER_RE = re.compile(r"(?i)(changeme|placeholder|example|dummy|your[_-]|redacted|test|^\$\{|^\{\{|^<)")
MODEL_CALL_RE = re.compile(
    r"(?i)(?:messages\.create|chat\.completions\.create|completions\.create|ChatCompletion\.create|generateContent|generate_content)\s*\("
)
MAX_TOKENS_TOKENS = ("max_tokens", "max_output_tokens", "maxOutputTokens", "max_new_tokens")
EVAL_OUTPUT_RE = re.compile(r"(?i)(?:\beval\s*\(|\bexec\s*\()")
OUTPUT_HINT_RE = re.compile(r"(?i)(response|completion|output|llm|model)")

RULES = {
    "LLM-TOOL-WILDCARD": ("high", "tool allow-list contains a wildcard"),
    "LLM-SYSTEM-USER-CONCAT": ("medium", "system prompt is concatenated / formatted with user input"),
    "LLM-LOG-PROMPT": ("medium", "logging call on a line that mentions prompt / messages / completion"),
    "LLM-HARDCODED-KEY": ("high", "hard-coded provider API key literal"),
    "LLM-NO-MAX-TOKENS": ("low", "model call has no max_tokens / max_output_tokens argument"),
    "LLM-EVAL-OUTPUT": ("high", "eval / exec called on a line mentioning model output"),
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


def _model_calls(text: str):
    for match in MODEL_CALL_RE.finditer(text):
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
    for index, line in enumerate(text.splitlines()):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//", "/*", "*")):
            continue
        if TOOL_WILDCARD_RE.search(line):
            findings.append(Finding("LLM-TOOL-WILDCARD", "high", source, line.strip()[:140]))
        if SYSTEM_CONCAT_RE.search(line) and USER_HINT_RE.search(line):
            findings.append(Finding("LLM-SYSTEM-USER-CONCAT", "medium", source, line.strip()[:140]))
        if LOG_API_RE.search(line) and PROMPT_HINT_RE.search(line):
            findings.append(Finding("LLM-LOG-PROMPT", "medium", source, line.strip()[:140]))
        match = API_KEY_RE.search(line)
        if match and not PLACEHOLDER_RE.search(match.group(1)) and "env" not in line.lower():
            value = match.group(1)
            findings.append(Finding("LLM-HARDCODED-KEY", "high", source, value[:3] + "…" + f"({len(value)} chars)"))
        if EVAL_OUTPUT_RE.search(line) and OUTPUT_HINT_RE.search(line):
            findings.append(Finding("LLM-EVAL-OUTPUT", "high", source, line.strip()[:140]))
    for offset, call in _model_calls(text):
        if any(token in call for token in MAX_TOKENS_TOKENS):
            continue
        line_no = text.count("\n", 0, offset) + 1
        findings.append(Finding("LLM-NO-MAX-TOKENS", "low", f"{path}:{line_no}", "model call without max_tokens"))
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for LLM application configuration.")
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
        print(f"check_llm_config: {len(files)} file(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:26} {item.source}")
            print(f"       {item.message}")
        print(f"{len(findings)} candidate finding(s); key values are masked")
    if errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
