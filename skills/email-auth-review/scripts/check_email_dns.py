#!/usr/bin/env python3
"""Offline heuristic checks for exported SPF / DKIM / DMARC records (JSON).

Accepted input shapes:

* ``{"domain": "example.com", "records": {"example.com": {"txt": ["v=spf1 ..."]},
  "_dmarc.example.com": {"txt": ["v=DMARC1; ..."]}, "s1._domainkey.example.com": {"txt": [...]}}}``
  (a record value may also be a list of strings; a nested string list is concatenated as TXT chunks);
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
from collections import Counter
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SPF_LOOKUP_RE = re.compile(r"(?i)^(?:[+\-~?]?)(include:|a(?:[:/]|$)|mx(?:[:/]|$)|ptr(?::|$)|exists:|redirect=)")
SPF_ALL_RE = re.compile(r"(?i)(?:^|\s)[+\-~?]?all(?:\s|$)")
SPF_ALLOW_ALL_RE = re.compile(r"(?i)(?:^|\s)\+?all(?:\s|$)")
SPF_REDIRECT_RE = re.compile(r"(?i)(?:^|\s)redirect=")
SPF_RECORD_RE = re.compile(r"(?i)^v=spf1(?:\s|$)")
DMARC_RECORD_RE = re.compile(r"(?i)^v=dmarc1(?:\s*;|$)")
DKIM_RECORD_RE = re.compile(r"(?i)^v=dkim1(?:\s*;|$)")
DMARC_TAG_RE = re.compile(r"(?i)(?:^|;)\s*([a-z]+)\s*=\s*([^;]*)")
DKIM_TAG_RE = re.compile(r"(?i)(?:^|;)\s*([a-z][a-z0-9_]*)\s*=\s*([^;]*)")
DMARC_POLICIES = {"none", "quarantine", "reject"}
DMARC_ALIGNMENTS = {"r", "s"}

RULES = {
    "EMAIL-SPF-MISSING": ("medium", "no SPF record (v=spf1) found in the export"),
    "EMAIL-SPF-MULTIPLE": ("high", "more than one SPF record exists (permerror)"),
    "EMAIL-SPF-ALLOW-ALL": ("high", "SPF ends with '+all' / bare 'all' (authorises every sender)"),
    "EMAIL-SPF-LOOKUP-LIMIT": ("high", "SPF needs more than 10 DNS lookups (include / a / mx / ptr / exists / redirect)"),
    "EMAIL-SPF-NO-ALL": ("medium", "SPF has no 'all' mechanism"),
    "EMAIL-SPF-REDIRECT-IGNORED": ("medium", "SPF combines redirect= with all; all always matches before redirect"),
    "EMAIL-DMARC-MISSING": ("high", "no DMARC record (v=DMARC1) found in the export"),
    "EMAIL-DMARC-MULTIPLE": ("high", "more than one DMARC record exists, so receivers discard the policy"),
    "EMAIL-DMARC-INVALID": ("high", "DMARC record is malformed or has an invalid policy / pct / alignment tag"),
    "EMAIL-DMARC-NONE": ("medium", "DMARC policy is p=none (monitor only)"),
    "EMAIL-DMARC-NO-RUA": ("low", "DMARC record has no rua= aggregate reporting address"),
    "EMAIL-DMARC-PCT-LOW": ("medium", "DMARC pct= is below 100"),
    "EMAIL-DMARC-SUBDOMAIN-NONE": ("medium", "DMARC sp=none leaves subdomains unenforced despite a stricter p policy"),
    "EMAIL-DKIM-MISSING": ("medium", "no DKIM record (v=DKIM1) found in the export"),
    "EMAIL-DKIM-EMPTY-KEY": ("high", "DKIM record has an empty p= public key (revoked)"),
    "EMAIL-DKIM-TEST-MODE": ("low", "DKIM record has t=y (testing mode)"),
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


def _rr_texts(value: object) -> list[str]:
    if isinstance(value, str):
        return [value]
    if not isinstance(value, list):
        return []
    records: list[str] = []
    for item in value:
        if isinstance(item, list):
            chunks = [str(chunk) for chunk in item if isinstance(chunk, (str, int, float))]
            if chunks:
                records.append("".join(chunks))
        elif isinstance(item, (str, int, float)):
            records.append(str(item))
    return records


def collect_records(obj: dict) -> tuple[list[tuple[str, str]], list[tuple[str, str]], list[tuple[str, str]]]:
    spf: list[tuple[str, str]] = []
    dmarc: list[tuple[str, str]] = []
    dkim: list[tuple[str, str]] = []
    records = obj.get("records")
    if isinstance(records, dict):
        for raw_owner, value in records.items():
            owner = str(raw_owner).strip().rstrip(".").lower()
            strings = _rr_texts(value.get("txt")) if isinstance(value, dict) else _rr_texts(value)
            for text in strings:
                lowered = text.strip().lower()
                if SPF_RECORD_RE.match(lowered):
                    spf.append((text.strip(), owner))
                elif DMARC_RECORD_RE.match(lowered):
                    dmarc.append((text.strip(), owner))
                elif DKIM_RECORD_RE.match(lowered):
                    dkim.append((text.strip(), owner))
    top_owner = str(obj.get("domain", "")).strip().rstrip(".").lower()
    for key, target in (("spf", spf), ("dmarc", dmarc)):
        for text in _texts(obj.get(key)):
            target.append((text.strip(), top_owner))
    dkim_value = obj.get("dkim")
    if isinstance(dkim_value, dict):
        for value in dkim_value.values():
            dkim.extend((text.strip(), top_owner) for text in _texts(value))
    elif dkim_value is not None:
        dkim.extend((text.strip(), top_owner) for text in _texts(dkim_value))
    return spf, dmarc, dkim


def _dmarc_tags(record: str) -> dict[str, str]:
    return {match.group(1).lower(): match.group(2).strip() for match in DMARC_TAG_RE.finditer(record)}


def _dkim_tags(record: str) -> dict[str, str]:
    return {match.group(1).lower(): match.group(2).strip() for match in DKIM_TAG_RE.finditer(record)}


def _dmarc_invalid_reasons(record: str) -> list[str]:
    reasons: list[str] = []
    parts = [part.strip() for part in record.split(";") if part.strip()]
    if any(not re.match(r"(?i)^[a-z][a-z0-9_]*\s*=", part) for part in parts):
        reasons.append("malformed tag")
    tags = _dmarc_tags(record)
    policy = tags.get("p", "").strip().lower()
    if policy not in DMARC_POLICIES:
        reasons.append("missing or invalid p")
    subdomain_policy = tags.get("sp")
    if subdomain_policy is not None and subdomain_policy.strip().lower() not in DMARC_POLICIES:
        reasons.append("invalid sp")
    pct = tags.get("pct")
    if pct is not None:
        try:
            value = int(pct)
        except ValueError:
            reasons.append("pct is not an integer")
        else:
            if not 0 <= value <= 100:
                reasons.append("pct is outside 0..100")
    for tag in ("adkim", "aspf"):
        value = tags.get(tag)
        if value is not None and value.strip().lower() not in DMARC_ALIGNMENTS:
            reasons.append(f"invalid {tag}")
    return reasons


def _spf_lookup_count(record: str) -> int:
    tokens = record.split()[1:]
    return sum(1 for token in tokens if SPF_LOOKUP_RE.match(token))


def _multiple_owners(items: list[tuple[str, str]]) -> list[tuple[str, int]]:
    counts = Counter(owner for _, owner in items)
    return [(owner, count) for owner, count in counts.items() if count > 1]


def analyse_export(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not ({"records", "spf", "dmarc", "dkim"} & set(obj)):
        return [], False
    findings: list[Finding] = []
    spf_items, dmarc_items, dkim_items = collect_records(obj)
    spf = [record for record, _ in spf_items]
    dmarc = [record for record, _ in dmarc_items]
    dkim = [record for record, _ in dkim_items]

    if not spf:
        findings.append(Finding("EMAIL-SPF-MISSING", "medium", where, "no v=spf1 record"))
    spf_multiple = _multiple_owners(spf_items)
    if spf_multiple:
        detail = ", ".join(f"{owner or '(unspecified owner)'}={count}" for owner, count in spf_multiple)
        findings.append(
            Finding("EMAIL-SPF-MULTIPLE", "high", where, f"multiple v=spf1 records per owner: {detail}")
        )
    for record in spf:
        if SPF_ALLOW_ALL_RE.search(record):
            findings.append(Finding("EMAIL-SPF-ALLOW-ALL", "high", where, record[:160]))
        elif not SPF_ALL_RE.search(record):
            findings.append(Finding("EMAIL-SPF-NO-ALL", "medium", where, record[:160]))
        if SPF_ALL_RE.search(record) and SPF_REDIRECT_RE.search(record):
            findings.append(
                Finding(
                    "EMAIL-SPF-REDIRECT-IGNORED",
                    "medium",
                    where,
                    "redirect= is unreachable because all always matches",
                )
            )
        lookups = _spf_lookup_count(record)
        if lookups > 10:
            findings.append(Finding("EMAIL-SPF-LOOKUP-LIMIT", "high", where, f"{lookups} DNS-lookup mechanisms"))

    if not dmarc:
        findings.append(Finding("EMAIL-DMARC-MISSING", "high", where, "no v=DMARC1 record"))
    dmarc_multiple = _multiple_owners(dmarc_items)
    if dmarc_multiple:
        detail = ", ".join(f"{owner or '(unspecified owner)'}={count}" for owner, count in dmarc_multiple)
        findings.append(
            Finding("EMAIL-DMARC-MULTIPLE", "high", where, f"multiple v=DMARC1 records per owner: {detail}")
        )
    for record in dmarc:
        tags = _dmarc_tags(record)
        policy = tags.get("p", "").strip().lower()
        invalid_reasons = _dmarc_invalid_reasons(record)
        if invalid_reasons:
            findings.append(Finding("EMAIL-DMARC-INVALID", "high", where, "; ".join(invalid_reasons)))
        if policy == "none":
            findings.append(Finding("EMAIL-DMARC-NONE", "medium", where, record[:160]))
        if "rua" not in tags:
            findings.append(Finding("EMAIL-DMARC-NO-RUA", "low", where, record[:160]))
        elif not tags["rua"].strip():
            findings.append(Finding("EMAIL-DMARC-NO-RUA", "low", where, "rua= is empty"))
        if (
            policy in {"quarantine", "reject"}
            and tags.get("sp", "").strip().lower() == "none"
        ):
            findings.append(
                Finding(
                    "EMAIL-DMARC-SUBDOMAIN-NONE",
                    "medium",
                    where,
                    "p is enforced but sp=none leaves subdomains in monitor-only mode",
                )
            )
        pct = tags.get("pct")
        if pct is not None:
            try:
                value = int(pct)
                if 0 <= value < 100:
                    findings.append(Finding("EMAIL-DMARC-PCT-LOW", "medium", where, f"pct={pct}"))
            except ValueError:
                pass

    if not dkim:
        findings.append(Finding("EMAIL-DKIM-MISSING", "medium", where, "no v=DKIM1 record"))
    for record in dkim:
        if re.search(r"(?i)(?:^|;)\s*p\s*=\s*(?:;|$)", record):
            findings.append(Finding("EMAIL-DKIM-EMPTY-KEY", "high", where, "p= is empty"))
        flags = _dkim_tags(record).get("t", "")
        if "y" in {flag.strip().lower() for flag in flags.split(":")}:
            findings.append(Finding("EMAIL-DKIM-TEST-MODE", "low", where, "t=y testing flag is set"))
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
