#!/usr/bin/env python3
"""Offline heuristic checks for exported SPF / DKIM / DMARC records (JSON).

Accepted input shapes:

* ``{"domain": "example.com", "records": {"example.com": {"txt": ["v=spf1 ..."]},
  "_dmarc.example.com": {"txt": ["v=DMARC1; ..."]}, "s1._domainkey.example.com": {"txt": [...]}}}``
  (a record value may also be a list of strings);
* ``{"spf": [...], "dmarc": [...], "dkim": {"s1": [...]}}`` (each may be a string).

It only parses local exports; it never sends DNS queries, never changes records and never
modifies the input file.

Usage:
    python check_email_dns.py --records dns-export.json
    python check_email_dns.py --records ./exports --json --fail-on high
    python check_email_dns.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.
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
SPF_LOOKUP_RE = re.compile(r"(?i)^(?:[+\-~?]?)(include:|a(?:[:/]|$)|mx(?:[:/]|$)|ptr(?::|$)|exists:|redirect=)")
SPF_ALL_RE = re.compile(r"(?i)(?:^|\s)[+\-~?]?all(?:\s|$)")
SPF_ALLOW_ALL_RE = re.compile(r"(?i)(?:^|\s)\+?all(?:\s|$)")
DMARC_TAG_RE = re.compile(r"(?i)(?:^|;)\s*([a-z]+)\s*=\s*([^;]*)")

RULES = {
    "EMAIL-SPF-MISSING": ("medium", "no SPF record (v=spf1) found in the export"),
    "EMAIL-SPF-ALLOW-ALL": ("high", "SPF ends with '+all' / bare 'all' (authorises every sender)"),
    "EMAIL-SPF-LOOKUP-LIMIT": ("high", "SPF needs more than 10 DNS lookups (include / a / mx / ptr / exists / redirect)"),
    "EMAIL-SPF-NO-ALL": ("medium", "SPF has no 'all' mechanism"),
    "EMAIL-DMARC-MISSING": ("high", "no DMARC record (v=DMARC1) found in the export"),
    "EMAIL-DMARC-NONE": ("medium", "DMARC policy is p=none (monitor only)"),
    "EMAIL-DMARC-NO-RUA": ("low", "DMARC record has no rua= aggregate reporting address"),
    "EMAIL-DMARC-PCT-LOW": ("medium", "DMARC pct= is below 100"),
    "EMAIL-DKIM-MISSING": ("medium", "no DKIM record (v=DKIM1) found in the export"),
    "EMAIL-DKIM-EMPTY-KEY": ("high", "DKIM record has an empty p= public key (revoked)"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _texts(value: object) -> list[str]:
    if isinstance(value, str):
        return [value]
    if isinstance(value, list):
        return [str(item) for item in value if isinstance(item, (str, int, float))]
    return []


def collect_records(obj: dict) -> tuple[list[str], list[str], list[str]]:
    spf: list[str] = []
    dmarc: list[str] = []
    dkim: list[str] = []
    records = obj.get("records")
    if isinstance(records, dict):
        for value in records.values():
            strings = _texts(value.get("txt")) if isinstance(value, dict) else _texts(value)
            for text in strings:
                lowered = text.strip().lower()
                if lowered.startswith("v=spf1"):
                    spf.append(text.strip())
                elif lowered.startswith("v=dmarc1"):
                    dmarc.append(text.strip())
                elif lowered.startswith("v=dkim1"):
                    dkim.append(text.strip())
    for key, target in (("spf", spf), ("dmarc", dmarc)):
        for text in _texts(obj.get(key)):
            target.append(text.strip())
    dkim_value = obj.get("dkim")
    if isinstance(dkim_value, dict):
        for value in dkim_value.values():
            dkim.extend(text.strip() for text in _texts(value))
    elif dkim_value is not None:
        dkim.extend(text.strip() for text in _texts(dkim_value))
    return spf, dmarc, dkim


def _dmarc_tags(record: str) -> dict[str, str]:
    return {match.group(1).lower(): match.group(2).strip() for match in DMARC_TAG_RE.finditer(record)}


def _spf_lookup_count(record: str) -> int:
    tokens = record.split()[1:]
    return sum(1 for token in tokens if SPF_LOOKUP_RE.match(token))


def analyse_export(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not ({"records", "spf", "dmarc", "dkim"} & set(obj)):
        return [], False
    findings: list[Finding] = []
    spf, dmarc, dkim = collect_records(obj)

    if not spf:
        findings.append(Finding("EMAIL-SPF-MISSING", "medium", where, "no v=spf1 record"))
    for record in spf:
        if SPF_ALLOW_ALL_RE.search(record):
            findings.append(Finding("EMAIL-SPF-ALLOW-ALL", "high", where, record[:160]))
        elif not SPF_ALL_RE.search(record):
            findings.append(Finding("EMAIL-SPF-NO-ALL", "medium", where, record[:160]))
        lookups = _spf_lookup_count(record)
        if lookups > 10:
            findings.append(Finding("EMAIL-SPF-LOOKUP-LIMIT", "high", where, f"{lookups} DNS-lookup mechanisms"))

    if not dmarc:
        findings.append(Finding("EMAIL-DMARC-MISSING", "high", where, "no v=DMARC1 record"))
    for record in dmarc:
        tags = _dmarc_tags(record)
        policy = tags.get("p", "").lower()
        if policy == "none":
            findings.append(Finding("EMAIL-DMARC-NONE", "medium", where, record[:160]))
        if "rua" not in tags:
            findings.append(Finding("EMAIL-DMARC-NO-RUA", "low", where, record[:160]))
        pct = tags.get("pct")
        if pct is not None:
            try:
                if int(pct) < 100:
                    findings.append(Finding("EMAIL-DMARC-PCT-LOW", "medium", where, f"pct={pct}"))
            except ValueError:
                findings.append(Finding("EMAIL-DMARC-PCT-LOW", "medium", where, f"pct={pct} is not an integer"))

    if not dkim:
        findings.append(Finding("EMAIL-DKIM-MISSING", "medium", where, "no v=DKIM1 record"))
    for record in dkim:
        if re.search(r"(?i)(?:^|;)\s*p\s*=\s*(?:;|$)", record):
            findings.append(Finding("EMAIL-DKIM-EMPTY-KEY", "high", where, "p= is empty"))
    return findings, True


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*.json") if p.is_file())
            if not found:
                errors.append(f"{path}: no .json files found")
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


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str], int]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    exports = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        if isinstance(data, list):
            items = data
        else:
            items = [data]
        for index, obj in enumerate(items):
            part, recognised = analyse_export(obj, str(path) if len(items) == 1 else f"{path}#{index}")
            if not recognised:
                errors.append(f"{path}: no SPF / DKIM / DMARC export structure found")
                continue
            exports += 1
            findings.extend(part)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, exports


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for exported SPF / DKIM / DMARC records.")
    parser.add_argument("--records", "-r", action="append", dest="records", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.records:
        parser.error("at least one --records path is required")

    files, findings, errors, exports = scan_paths(args.records)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "exports": exports, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_email_dns: {len(files)} file(s), {exports} export(s)")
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
