#!/usr/bin/env python3
"""Normalise and de-duplicate asset lists for recon intake (offline).

Reads local asset lists (TXT / CSV first column / JSON list / JSONL; strings or objects with
``asset`` / ``value`` / ``host`` / ``url``) and emits a normalised, de-duplicated inventory.
With ``--scope`` it tags every asset as in-scope or out-of-scope. It never resolves DNS, never
contacts an asset and never writes anything except to stdout.

Accepted asset forms: URL (http/https), domain, wildcard domain (``*.example.com``), IP,
``ip:port`` and CIDR. URLs with userinfo are reported and the credentials are stripped from the
normalised value.

Usage:
    python normalize_assets.py --input assets.txt
    python normalize_assets.py --input exports --scope scope.txt --json --fail-on high
    python normalize_assets.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.
"""

from __future__ import annotations

import argparse
import ipaddress
import json
import re
import sys
from dataclasses import asdict, dataclass
from pathlib import Path
from urllib.parse import urlsplit, urlunsplit

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
LABEL = r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?"
DOMAIN_RE = re.compile(rf"^{LABEL}(?:\.{LABEL})+$")
DEFAULT_PORTS = {"http": 80, "https": 443}
ASSET_KEYS = ("asset", "value", "host", "url", "target", "domain", "ip", "cidr")
INPUT_SUFFIXES = {".txt", ".csv", ".lst", ".json", ".jsonl"}

RULES = {
    "REC-INVALID": ("low", "line / entry is not a recognised URL, domain, wildcard, IP or CIDR"),
    "REC-CREDENTIALS": ("high", "URL contains userinfo; credentials are stripped from the normalised value"),
    "REC-OUT-OF-SCOPE": ("high", "asset is not covered by the provided scope file"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _classify(raw: str) -> tuple[str, str, str | None, bool]:
    """Return (kind, normalised_value, host_for_scope, had_credentials)."""
    text = raw.strip()
    lowered = text.lower()
    if lowered.startswith(("http://", "https://")):
        try:
            parts = urlsplit(text)
            host = parts.hostname
            port = parts.port
        except ValueError:
            return "invalid", text, None, False
        if not host:
            return "invalid", text, None, False
        had_credentials = parts.username is not None or parts.password is not None
        host = host.lower().rstrip(".")
        netloc = f"[{host}]" if ":" in host else host
        if port is not None and port != DEFAULT_PORTS.get(parts.scheme.lower()):
            netloc = f"{netloc}:{port}"
        value = urlunsplit((parts.scheme.lower(), netloc, parts.path or "/", parts.query, ""))
        return "url", value, host, had_credentials
    if "/" in text:
        try:
            network = ipaddress.ip_network(text, strict=False)
            return "cidr", str(network), None, False
        except ValueError:
            return "invalid", text, None, False
    if ":" in text and text.count(":") == 1:
        host_part, _, port_part = text.partition(":")
        try:
            address = ipaddress.ip_address(host_part)
            port = int(port_part)
        except ValueError:
            return "invalid", text, None, False
        if not 0 < port <= 65535:
            return "invalid", text, None, False
        return "ip", f"{address}:{port}", str(address), False
    try:
        address = ipaddress.ip_address(text)
        return "ip", str(address), str(address), False
    except ValueError:
        pass
    host = lowered.rstrip(".")
    if host.startswith("*."):
        base = host[2:]
        if DOMAIN_RE.match(base):
            return "wildcard", host, base, False
        return "invalid", text, None, False
    if DOMAIN_RE.match(host):
        return "domain", host, host, False
    return "invalid", text, None, False


def _load_scope_entries(path: Path) -> tuple[list[dict], str | None]:
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [], f"{path}: cannot read: {exc}"
    entries: list[dict] = []
    for lineno, line in enumerate(text.splitlines(), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        lowered = line.lower()
        if lowered.startswith(("http://", "https://")):
            try:
                host = (urlsplit(line).hostname or "").lower()
            except ValueError:
                host = ""
            if not host:
                return [], f"{path}:{lineno}: cannot parse URL in scope file"
            line = host
            lowered = host
        if "/" in line:
            try:
                entries.append({"kind": "cidr", "net": ipaddress.ip_network(line, strict=False)})
            except ValueError:
                return [], f"{path}:{lineno}: invalid CIDR in scope file"
            continue
        wildcard_only = lowered.startswith("*.")
        suffix = lowered[2:] if wildcard_only else lowered
        suffix = suffix.rstrip(".")
        if not DOMAIN_RE.match(suffix):
            return [], f"{path}:{lineno}: invalid domain in scope file"
        entries.append({"kind": "domain", "suffix": suffix, "wildcard_only": wildcard_only})
    return entries, None


def _in_scope(kind: str, value: str, host: str | None, scope: list[dict]) -> bool:
    if not scope:
        return True
    if kind == "cidr":
        network = ipaddress.ip_network(value, strict=False)
        return any(
            entry["kind"] == "cidr" and entry["net"].version == network.version and network.subnet_of(entry["net"])
            for entry in scope
        )
    if kind == "ip" and host is not None:
        address = ipaddress.ip_address(host)
        return any(entry["kind"] == "cidr" and address in entry["net"] for entry in scope)
    if kind in {"domain", "wildcard", "url"} and host:
        try:
            address = ipaddress.ip_address(host)
        except ValueError:
            address = None
        if address is not None:
            return any(entry["kind"] == "cidr" and address in entry["net"] for entry in scope)
        for entry in scope:
            if entry["kind"] != "domain":
                continue
            suffix = entry["suffix"]
            is_subdomain = host.endswith("." + suffix)
            if is_subdomain:
                return True
            if host == suffix and not entry["wildcard_only"]:
                return True
            if kind == "wildcard" and host == suffix:
                return True
        return False
    return False


def _entries_from_json(data: object) -> list[str] | None:
    if isinstance(data, dict):
        for key in ("assets", "items", "results", "data"):
            if isinstance(data.get(key), list):
                data = data[key]
                break
        else:
            data = [data]
    if not isinstance(data, list):
        return None
    entries: list[str] = []
    for item in data:
        if isinstance(item, str):
            entries.append(item)
        elif isinstance(item, dict):
            lowered = {str(key).lower(): value for key, value in item.items()}
            for key in ASSET_KEYS:
                value = lowered.get(key)
                if isinstance(value, str) and value.strip():
                    entries.append(value)
                    break
        else:
            return None
    return entries


def load_entries(path: Path) -> tuple[list[str], str | None]:
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [], f"{path}: cannot read: {exc}"
    suffix = path.suffix.lower()
    if suffix == ".jsonl":
        entries: list[str] = []
        for lineno, line in enumerate(text.splitlines(), 1):
            line = line.strip()
            if not line:
                continue
            try:
                item = json.loads(line)
            except json.JSONDecodeError as exc:
                return [], f"{path}:{lineno}: invalid JSON: {exc.msg}"
            batch = _entries_from_json([item])
            if batch is None:
                return [], f"{path}:{lineno}: expected a string or an object with an asset field"
            entries.extend(batch)
        return entries, None
    if suffix == ".json":
        try:
            data = json.loads(text)
        except json.JSONDecodeError as exc:
            return [], f"{path}: invalid JSON: {exc.msg}"
        batch = _entries_from_json(data)
        if batch is None:
            return [], f"{path}: expected a JSON list of strings or objects"
        return batch, None
    entries = []
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if suffix == ".csv":
            line = line.split(",", 1)[0].strip()
        entries.append(line)
    return entries, None


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*") if p.is_file() and p.suffix.lower() in INPUT_SUFFIXES)
            if not found:
                errors.append(f"{path}: no asset list files found")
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


def normalise(inputs: list[str], scope_path: str | None) -> dict:
    files, errors = collect_files(inputs)
    scope: list[dict] = []
    if scope_path:
        scope_file = Path(scope_path)
        if not scope_file.is_file():
            errors.append(f"{scope_path}: scope file does not exist")
        else:
            scope, scope_error = _load_scope_entries(scope_file)
            if scope_error:
                errors.append(scope_error)
    findings: list[Finding] = []
    assets: list[dict] = []
    seen: set[str] = set()
    duplicates = 0
    lines = 0
    by_type = {name: 0 for name in ("url", "domain", "wildcard", "ip", "cidr")}

    for path in files:
        entries, error = load_entries(path)
        if error:
            errors.append(error)
            continue
        for index, raw in enumerate(entries, 1):
            lines += 1
            source = f"{path}#{index}"
            kind, value, host, had_credentials = _classify(raw)
            if kind == "invalid":
                findings.append(Finding("REC-INVALID", "low", source, f"unrecognised asset {raw!r}"))
                continue
            if had_credentials:
                findings.append(Finding("REC-CREDENTIALS", "high", source, "URL userinfo stripped from normalised value"))
            key = f"{kind}:{value}"
            if key in seen:
                duplicates += 1
                continue
            seen.add(key)
            in_scope = _in_scope(kind, value, host, scope) if scope else True
            if scope and not in_scope:
                findings.append(Finding("REC-OUT-OF-SCOPE", "high", source, f"{value} is outside the provided scope"))
            by_type[kind] += 1
            assets.append({"type": kind, "value": value, "scope": "in" if in_scope else ("out" if scope else "unscoped")})

    assets.sort(key=lambda item: (item["type"], item["value"]))
    in_scope_count = sum(1 for item in assets if item["scope"] == "in")
    out_scope_count = sum(1 for item in assets if item["scope"] == "out")
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    summary = {
        "lines": lines,
        "unique": len(assets),
        "duplicates": duplicates,
        "by_type": by_type,
        "in_scope": in_scope_count if scope else None,
        "out_of_scope": out_scope_count if scope else None,
        "findings": len(findings),
    }
    return {
        "files": [str(path) for path in files],
        "scope_file": scope_path,
        "summary": summary,
        "assets": assets,
        "findings": findings,
        "errors": errors,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Normalise, de-duplicate and scope-tag local asset lists.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--scope", help="scope file: one domain, *.domain, CIDR or URL host per line")
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:20} {severity:6} {description}")
        return 0
    if not args.inputs:
        parser.error("at least one --input path is required")

    result = normalise(args.inputs, args.scope)
    findings: list[Finding] = result["findings"]
    if args.json:
        print(
            json.dumps(
                {
                    "files": result["files"],
                    "scope_file": result["scope_file"],
                    "summary": result["summary"],
                    "assets": result["assets"],
                    "findings": [asdict(item) for item in findings],
                    "errors": result["errors"],
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        summary = result["summary"]
        print(
            f"normalize_assets: {summary['lines']} line(s), {summary['unique']} unique, "
            f"{summary['duplicates']} duplicate(s); scope: {'set' if args.scope else 'none'}"
        )
        for error in result["errors"]:
            print(f"ERROR {error}")
        for asset in result["assets"]:
            print(f"[{asset['scope']:8}] {asset['type']:8} {asset['value']}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:18} {item.source}")
            print(f"       {item.message}")
        print(f"{len(findings)} candidate finding(s)")
    if result["errors"]:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
