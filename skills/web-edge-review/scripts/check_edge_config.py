#!/usr/bin/env python3
"""Offline heuristic checks for edge / reverse-proxy cache and forwarding configuration.

Line-oriented scan of local nginx / Traefik / Varnish-style configuration files for forwarded
header trust, cache-key / cookie handling and path-normalisation candidates. It never sends a
request, never purges a cache and never modifies the input.

Usage:
    python check_edge_config.py --config nginx.conf
    python check_edge_config.py --config ./edge --json --fail-on high
    python check_edge_config.py --list-rules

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
SUFFIXES = {".conf", ".cfg", ".vcl", ".yaml", ".yml", ".toml", ".json", ".txt"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__"}
REALIP_ANY_RE = re.compile(r"(?i)(set_real_ip_from\s+(?:0\.0\.0\.0/0|::/0)|forwardedHeaders[^\n]*insecure\s*:\s*true|insecure\s*:\s*true)")
IGNORE_COOKIE_RE = re.compile(r"(?i)proxy_ignore_headers[^\n;]*(set-cookie|vary)")
CACHE_KEY_RE = re.compile(r"(?i)proxy_cache_key\s+([^;]+);")
CACHE_DIRECTIVE_RE = re.compile(r"(?im)^\s*proxy_cache\s+\S+")
MERGE_SLASHES_RE = re.compile(r"(?i)merge_slashes\s+off\s*;")
DEFAULT_HOST_RE = re.compile(r"(?i)server_name\s+_\s*;")

RULES = {
    "EDGE-REALIP-ANY": ("high", "real-IP / forwarded-header trust accepts any source (0.0.0.0/0, ::/0 or Traefik insecure: true)"),
    "EDGE-CACHE-IGNORE-COOKIE": ("high", "proxy_ignore_headers drops Set-Cookie or Vary from the cache key / cacheability decision"),
    "EDGE-CACHE-KEY-URI-ONLY": ("medium", "proxy_cache_key uses $request_uri without $host / $scheme / $request_method"),
    "EDGE-CACHE-AUTH-UNSET": ("medium", "proxy_cache is enabled in this file without proxy_no_cache / proxy_cache_bypass for Authorization"),
    "EDGE-MERGE-SLASHES-OFF": ("medium", "merge_slashes off changes path normalisation between edge and origin"),
    "EDGE-DEFAULT-HOST": ("info", "catch-all server_name _ with proxy_pass; confirm Host handling"),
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
                if p.is_file()
                and (p.suffix.lower() in SUFFIXES or p.name.lower().startswith(("nginx", "caddy", "haproxy", "traefik", "varnish")))
                and not any(part in SKIP_DIRS for part in p.parts)
            )
            if not found:
                errors.append(f"{path}: no edge / proxy configuration files found")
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
    has_proxy_pass = "proxy_pass" in text
    for index, line in enumerate(lines):
        source = f"{path}:{index + 1}"
        stripped = line.lstrip()
        if stripped.startswith(("#", "//")):
            continue
        if REALIP_ANY_RE.search(line):
            findings.append(Finding("EDGE-REALIP-ANY", "high", source, line.strip()[:140]))
        if IGNORE_COOKIE_RE.search(line):
            findings.append(Finding("EDGE-CACHE-IGNORE-COOKIE", "high", source, line.strip()[:140]))
        key_match = CACHE_KEY_RE.search(line)
        if key_match:
            key = key_match.group(1)
            if "$request_uri" in key and not any(token in key for token in ("$host", "$http_host", "$scheme", "$request_method")):
                findings.append(Finding("EDGE-CACHE-KEY-URI-ONLY", "medium", source, f"proxy_cache_key {key.strip()}"))
        if MERGE_SLASHES_RE.search(line):
            findings.append(Finding("EDGE-MERGE-SLASHES-OFF", "medium", source, "merge_slashes off"))
        if DEFAULT_HOST_RE.search(line) and has_proxy_pass:
            findings.append(Finding("EDGE-DEFAULT-HOST", "info", source, "catch-all server_name _"))
    if CACHE_DIRECTIVE_RE.search(text) and text.count("proxy_no_cache") == 0 and text.count("proxy_cache_bypass") == 0:
        match = CACHE_DIRECTIVE_RE.search(text)
        line_no = text.count("\n", 0, match.start()) + 1 if match else 1
        findings.append(
            Finding("EDGE-CACHE-AUTH-UNSET", "medium", f"{path}:{line_no}", "proxy_cache without proxy_no_cache / proxy_cache_bypass")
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
    parser = argparse.ArgumentParser(description="Offline heuristic checks for edge / reverse-proxy configuration.")
    parser.add_argument("--config", "-c", action="append", dest="configs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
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
        print(f"check_edge_config: {len(files)} file(s)")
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
