#!/usr/bin/env python3
"""Offline secret-hygiene scan for local source trees and configuration files.

Reports candidate committed secrets (cloud access keys, GitHub / Slack tokens, private-key
blocks, connection strings with inline passwords, generic quoted assignments) and flags a
``.env`` file that is not covered by a sibling ``.gitignore``. Matched values are masked in the
output. It never validates a credential against a service and never modifies files.

Usage:
    python check_secret_hygiene.py --path ./repo
    python check_secret_hygiene.py --path config/settings.py --json --fail-on high
    python check_secret_hygiene.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable input.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass
from fnmatch import fnmatchcase
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".terraform"}
TEXT_SUFFIXES = {".py", ".js", ".ts", ".jsx", ".tsx", ".go", ".java", ".kt", ".rb", ".php", ".cs", ".yaml", ".yml", ".json", ".toml", ".ini", ".cfg", ".conf", ".properties", ".xml", ".txt", ".md", ".sh", ".ps1", ".env", ".sql", ".tf", ".tfvars", ".hcl"}
MAX_BYTES = 1_000_000
PLACEHOLDER_HINTS = ("example", "changeme", "change-me", "change_me", "placeholder", "dummy", "redacted", "your-", "your_", "xxx", "<", ">", "${", "{{", "***", "…")
ENV_HINTS = ("os.environ", "process.env", "getenv(", "system.getenv", "secretkeyref", "valuefrom", "${{", "{{")

SECRET_PATTERNS = (
    ("SECRETS-AWS-KEY", "high", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("SECRETS-GITHUB-TOKEN", "high", re.compile(r"\bgh[pousr]_[A-Za-z0-9]{36,}\b")),
    ("SECRETS-SLACK-TOKEN", "high", re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}\b")),
    ("SECRETS-PRIVATE-KEY", "high", re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----")),
    (
        "SECRETS-CONNSTRING",
        "high",
        re.compile(r"(?i)\b(postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqp)://([^:\s/\"']+):([^@\s/\"']+)@"),
    ),
    (
        "SECRETS-GENERIC",
        "medium",
        re.compile(r"(?i)(?:password|passwd|pwd|api[_-]?key|secret|token|access[_-]?key)\b\s*[:=]\s*[\"']([^\"'\s]{8,})[\"']"),
    ),
)

RULES = {
    "SECRETS-AWS-KEY": ("high", "AWS access key id pattern"),
    "SECRETS-GITHUB-TOKEN": ("high", "GitHub token pattern (ghp_/gho_/ghu_/ghs_/ghr_)"),
    "SECRETS-SLACK-TOKEN": ("high", "Slack token pattern (xox?)"),
    "SECRETS-PRIVATE-KEY": ("high", "PEM private key block"),
    "SECRETS-CONNSTRING": ("high", "database / broker URL with an inline password"),
    "SECRETS-GENERIC": ("medium", "quoted literal assigned to password / secret / token / api_key"),
    "SECRETS-ENV-UNIGNORED": ("medium", ".env file without a sibling .gitignore entry for .env"),
    "SECRETS-READ-ERROR": ("info", "file could not be read as UTF-8; inspect it manually"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _mask(value: str) -> str:
    visible = value[:3] if len(value) > 8 else ""
    return f"{visible}…({len(value)} chars)"


def _is_placeholder(value: str, line: str) -> bool:
    lowered = value.lower()
    if any(hint in lowered for hint in PLACEHOLDER_HINTS):
        return True
    lowered_line = line.lower()
    return any(hint in lowered_line for hint in ENV_HINTS)


def _is_candidate_file(path: Path) -> bool:
    name = path.name.lower()
    if name == ".env" or (name.startswith(".env.") and name not in {".env.example", ".env.sample", ".env.template"}):
        return True
    return path.suffix.lower() in TEXT_SUFFIXES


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
                and _is_candidate_file(p)
                and not any(part in SKIP_DIRS for part in p.parts)
                and not p.name.lower().startswith(".env.")
            )
            if not found:
                errors.append(f"{path}: no scannable files found")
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


def _env_ignored(env_path: Path) -> bool:
    def matches(pattern: str, relative_path: str) -> bool:
        anchored = pattern.startswith("/")
        candidate = pattern[1:] if anchored else pattern
        variants = [candidate]
        if candidate.startswith("**/"):
            variants.append(candidate[3:])
        for variant in variants:
            if "/" not in variant:
                target = relative_path if anchored else relative_path.rsplit("/", 1)[-1]
            else:
                target = relative_path
            if fnmatchcase(target, variant):
                return True
        return False

    for directory in [env_path.parent, *env_path.parent.parents][:3]:
        gitignore = directory / ".gitignore"
        if not gitignore.is_file():
            continue
        try:
            text = gitignore.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError):
            return False
        relative = env_path.relative_to(directory).as_posix()
        decision: bool | None = None
        for raw_line in text.splitlines():
            line = raw_line.strip()
            if not line or line.startswith("#"):
                continue
            negated = line.startswith("!")
            pattern = line[1:].strip() if negated else line
            if matches(pattern, relative):
                decision = not negated
        if decision is not None:
            return decision
    return False


def scan_file(path: Path) -> list[Finding]:
    findings: list[Finding] = []
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [Finding("SECRETS-READ-ERROR", "info", str(path), f"cannot read as UTF-8: {exc}")]
    if path.name.lower() == ".env" and not _env_ignored(path):
        findings.append(Finding("SECRETS-ENV-UNIGNORED", "medium", str(path), "add .env to .gitignore or use a secrets manager"))
    for lineno, line in enumerate(text.splitlines(), 1):
        stripped = line.lstrip()
        if stripped.startswith(("#", "//")):
            continue
        for rule, severity, pattern in SECRET_PATTERNS:
            match = pattern.search(line)
            if not match:
                continue
            if rule == "SECRETS-GENERIC":
                value = match.group(1)
                if _is_placeholder(value, line):
                    continue
                message = f"{match.group(0).split('=', 1)[0].split(':', 1)[0].strip()} = {_mask(value)}"
            elif rule == "SECRETS-CONNSTRING":
                message = f"{match.group(1)}://{match.group(2)}:{_mask(match.group(3))}@…"
            else:
                message = _mask(match.group(0))
            findings.append(Finding(rule, severity, f"{path}:{lineno}", message))
            break
    return findings


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    for path in files:
        try:
            if path.stat().st_size > MAX_BYTES:
                continue
        except OSError as exc:
            errors.append(f"{path}: cannot stat: {exc}")
            continue
        findings.extend(scan_file(path))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline secret-hygiene scan (masked candidates).")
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
        print(f"check_secret_hygiene: {len(files)} file(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:24} {item.source}")
            print(f"       {item.message}")
        print(f"{len(findings)} candidate finding(s); values are masked")
    if errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
