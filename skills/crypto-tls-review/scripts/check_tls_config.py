#!/usr/bin/env python3
"""Offline heuristic checks for TLS configuration snippets (nginx / Caddy / Go / Java / Python).

Scans local text files line by line for legacy protocol versions, weak cipher tokens, disabled
certificate verification and (for nginx-style ``listen ... ssl`` configs) a missing HSTS header.
Nginx ``!TOKEN`` cipher exclusions are removed before weak-cipher matching. It never opens a
TLS connection and never modifies the input.

Usage:
    python check_tls_config.py --config nginx.conf
    python check_tls_config.py --config ./configs --json --fail-on high
    python check_tls_config.py --list-rules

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
SUFFIXES = {".conf", ".cfg", ".cnf", ".yaml", ".yml", ".json", ".toml", ".go", ".java", ".kt", ".py", ".js", ".ts", ".cs", ".rb", ".php", ".txt", ".properties"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", ".terraform"}

LEGACY_PATTERNS = (
    re.compile(r"(?i)ssl_protocols[^\n;]*(sslv2|sslv3|tlsv1(?:\.0)?(?![.\d])|tlsv1\.1)"),
    re.compile(r"(?i)Min(?:imum)?Version\s*[:=]\s*tls\.Version(TLS10|TLS11|SSL30)"),
    re.compile(r"(?i)(?:enabledProtocols\s*[:=]|setProtocols\s*\()[^\n]*(TLSv1(?![.\d])|TLSv1\.1|SSLv3)"),
    re.compile(r"(?i)ssl\.PROTOCOL_TLS(v1|_v1_1)?\b"),
    re.compile(r"(?i)TLSVersion\.TLSv1(?:_1)?\b"),
    re.compile(r"(?i)\bprotocols\s+.*\btls1(?:\.0|\.1)?(?![.\d])"),
)
CIPHER_LINE_RE = re.compile(r"(?i)(?:ssl_ciphers|ciphersuites?|cipher_suites?|ciphers)\b")
WEAK_CIPHER_RE = re.compile(r"(?i)(?:rc4|3des|des-cbc3|md5|null|export|adh|aecdh|anon)\b")
VERIFY_OFF_RE = re.compile(
    r"(?i)(?:InsecureSkipVerify\s*[:=]\s*true|rejectUnauthorized\s*[:=]\s*false"
    r"|(?:ssl_?verify|tls_?verify|verify_ssl)\s*[:=]\s*(?:false|off|0)\b"
    r"|(?:ssl|cert|tls)\.(?:CERT_NONE|verify_mode\s*=\s*ssl\.CERT_NONE))"
)
SSL_LISTEN_RE = re.compile(r"(?i)\blisten\b[^\n;]*(?:\b443\b|\bssl\b)")
EXCLUSION_RE = re.compile(r"![A-Za-z0-9_@=+:.-]+")

RULES = {
    "TLS-LEGACY-PROTOCOL": ("high", "SSLv2 / SSLv3 / TLS 1.0 / TLS 1.1 enabled in TLS configuration"),
    "TLS-WEAK-CIPHER": ("medium", "weak cipher token (RC4/3DES/MD5/NULL/EXPORT/ADH/anon) in an enabled cipher list"),
    "TLS-VERIFY-OFF": ("high", "certificate verification disabled (InsecureSkipVerify / CERT_NONE / rejectUnauthorized:false)"),
    "TLS-NO-HSTS": ("medium", "nginx-style TLS listener without a Strict-Transport-Security header in the same file"),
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
                if p.is_file() and (p.suffix.lower() in SUFFIXES or p.name.lower().startswith(("nginx", "caddy", "haproxy")))
                and not any(part in SKIP_DIRS for part in p.parts)
            )
            if not found:
                errors.append(f"{path}: no TLS-related config / source files found")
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
    lines = text.splitlines()
    for index, line in enumerate(lines):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//")):
            continue
        for pattern in LEGACY_PATTERNS:
            match = pattern.search(line)
            if match:
                findings.append(Finding("TLS-LEGACY-PROTOCOL", "high", source, f"legacy protocol in: {line.strip()[:120]}"))
                break
        if CIPHER_LINE_RE.search(line):
            cleaned = EXCLUSION_RE.sub("", line)
            match = WEAK_CIPHER_RE.search(cleaned)
            if match:
                findings.append(Finding("TLS-WEAK-CIPHER", "medium", source, f"weak cipher token {match.group(0)!r}"))
        if VERIFY_OFF_RE.search(line):
            findings.append(Finding("TLS-VERIFY-OFF", "high", source, line.strip()[:120]))
    if SSL_LISTEN_RE.search(text) and "Strict-Transport-Security" not in text:
        match = SSL_LISTEN_RE.search(text)
        line_no = text.count("\n", 0, match.start()) + 1 if match else 1
        findings.append(Finding("TLS-NO-HSTS", "medium", f"{path}:{line_no}", "TLS listener without Strict-Transport-Security in this file"))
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for TLS configuration snippets.")
    parser.add_argument("--config", "-c", action="append", dest="configs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:24} {severity:6} {description}")
        return 0
    if not args.configs:
        parser.error("at least one --config path is required")

    files, findings, errors = scan_paths(args.configs)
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
        print(f"check_tls_config: {len(files)} file(s)")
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
