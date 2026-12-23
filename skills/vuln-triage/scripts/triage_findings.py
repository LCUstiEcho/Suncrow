#!/usr/bin/env python3
"""Offline triage checks for exported findings (JSON or JSONL).

Reads local finding exports and reports heuristic candidates for human triage. It never calls
Suncrow, never changes any finding and never touches the network. The accepted input is a JSON
list, a JSON object with a ``findings`` / ``results`` / ``items`` / ``data`` list, or JSONL with
one object per line.

Recognised fields (case-insensitive keys): ``id``, ``title`` / ``name``, ``severity``, ``cvss`` /
``cvss_score``, ``status``, ``verified``, ``evidence`` / ``proof`` / ``poc`` / ``request`` /
``response`` / ``command`` / ``output``, ``asset`` / ``target`` / ``host``.

Usage:
    python triage_findings.py --findings path/to/findings.json
    python triage_findings.py --findings ./exports --json --fail-on high
    python triage_findings.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.

Every finding is a candidate for review, not an automatic status change.
"""

from __future__ import annotations

import argparse
import json
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("critical", "high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 4, "low": 3, "medium": 2, "high": 1, "critical": 0}
SEVERITY_ALIASES = {
    "informational": "info",
    "information": "info",
    "moderate": "medium",
    "severe": "high",
    "crit": "critical",
}
CONFIRMED_STATUSES = {"confirmed", "verified", "validated"}
KNOWN_STATUSES = {
    "new",
    "open",
    "triaged",
    "confirmed",
    "verified",
    "validated",
    "false_positive",
    "accepted_risk",
    "fixed",
    "resolved",
    "duplicate",
    "unverified",
}
CVSS_BANDS = ((9.0, "critical"), (7.0, "high"), (4.0, "medium"), (0.1, "low"), (0.0, "info"))
EVIDENCE_KEYS = (
    "evidence",
    "evidences",
    "proof",
    "poc",
    "request",
    "response",
    "command",
    "output",
    "reproduction",
    "evidence_ref",
)

RULES = {
    "TR-SCHEMA-ID": ("medium", "record is missing an id, title or severity field"),
    "TR-SCHEMA-ASSET": ("low", "record is missing an asset / target field"),
    "TR-SEV-INVALID": ("medium", "severity is not one of critical/high/medium/low/info"),
    "TR-STATUS-UNKNOWN": ("info", "status is not a recognised triage status"),
    "TR-DUP-ID": ("medium", "duplicate finding id"),
    "TR-DUP-TITLE": ("medium", "duplicate asset + normalised title"),
    "TR-EVIDENCE-MISSING": ("high", "record claims confirmed / verified but carries no evidence text"),
    "TR-CVSS-INVALID": ("low", "cvss score is not a number between 0 and 10"),
    "TR-CVSS-MISMATCH": ("low", "severity label differs from the CVSS score band"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _lower_keys(record: dict) -> dict:
    return {str(key).lower(): value for key, value in record.items()}


def _first(record: dict, *names: str):
    for name in names:
        value = record.get(name)
        if value not in (None, ""):
            return value
    return None


def _severity(value: object) -> str | None:
    if value is None:
        return None
    text = str(value).strip().lower()
    text = SEVERITY_ALIASES.get(text, text)
    return text if text in SEVERITY_RANK else None


def _float(value: object) -> float | None:
    if value is None or isinstance(value, bool):
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def _evidence_text(record: dict) -> str:
    parts: list[str] = []
    for key in EVIDENCE_KEYS:
        value = record.get(key)
        if isinstance(value, str) and value.strip():
            parts.append(value.strip())
        elif isinstance(value, list):
            parts.extend(str(item).strip() for item in value if isinstance(item, str) and item.strip())
        elif isinstance(value, dict) and value:
            parts.append(json.dumps(value, ensure_ascii=True, sort_keys=True))
    return "\n".join(parts).strip()


def _claims_confirmed(record: dict) -> bool:
    status = str(record.get("status", "")).strip().lower()
    if status in CONFIRMED_STATUSES:
        return True
    return record.get("verified") is True or record.get("confirmed") is True


def load_records(path: Path) -> tuple[list[dict], str | None]:
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [], f"{path}: cannot read: {exc}"
    if path.suffix.lower() == ".jsonl":
        records: list[dict] = []
        for lineno, line in enumerate(text.splitlines(), 1):
            line = line.strip()
            if not line:
                continue
            try:
                item = json.loads(line)
            except json.JSONDecodeError as exc:
                return [], f"{path}:{lineno}: invalid JSON: {exc.msg}"
            if not isinstance(item, dict):
                return [], f"{path}:{lineno}: expected a JSON object"
            records.append(item)
        return records, None
    try:
        data = json.loads(text)
    except json.JSONDecodeError as exc:
        return [], f"{path}: invalid JSON: {exc.msg}"
    if isinstance(data, dict):
        for key in ("findings", "results", "items", "data"):
            if isinstance(data.get(key), list):
                data = data[key]
                break
        else:
            data = [data]
    if not isinstance(data, list) or not all(isinstance(item, dict) for item in data):
        return [], f"{path}: expected a JSON list of finding objects"
    return data, None


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                p for p in path.rglob("*") if p.is_file() and p.suffix.lower() in {".json", ".jsonl"}
            )
            if not found:
                errors.append(f"{path}: no .json or .jsonl files found")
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


def triage_records(records: list[dict], source: str) -> tuple[list[Finding], dict]:
    findings: list[Finding] = []
    seen_ids: dict[str, int] = {}
    seen_titles: dict[tuple[str, str], int] = {}
    by_severity = {name: 0 for name in SEVERITIES}
    by_status: dict[str, int] = {}
    confirmed = 0
    evidence_missing = 0

    for index, raw in enumerate(records, 1):
        record = _lower_keys(raw)
        where = f"{source}#{index}"
        finding_id = _first(record, "id", "finding_id", "uid")
        title = _first(record, "title", "name", "summary")
        asset = _first(record, "asset", "target", "host", "endpoint")
        severity_raw = _first(record, "severity", "level")
        severity = _severity(severity_raw)
        status = str(record.get("status", "")).strip().lower()
        evidence = _evidence_text(record)

        if finding_id is not None:
            where = f"{where} ({finding_id})"
        if finding_id is None or title is None or severity_raw is None:
            findings.append(Finding("TR-SCHEMA-ID", "medium", where, "missing id, title or severity"))
        if asset is None:
            findings.append(Finding("TR-SCHEMA-ASSET", "low", where, "missing asset / target"))
        if severity_raw is not None and severity is None:
            findings.append(
                Finding("TR-SEV-INVALID", "medium", where, f"unrecognised severity {severity_raw!r}")
            )
        if status and status not in KNOWN_STATUSES:
            findings.append(Finding("TR-STATUS-UNKNOWN", "info", where, f"unrecognised status {status!r}"))

        if finding_id is not None:
            key = str(finding_id)
            if key in seen_ids:
                findings.append(
                    Finding("TR-DUP-ID", "medium", where, f"id {key!r} first seen at record {seen_ids[key]}")
                )
            else:
                seen_ids[key] = index
        if asset is not None and title is not None:
            title_key = " ".join(str(title).lower().split())
            key2 = (str(asset).strip().lower(), title_key)
            if key2 in seen_titles:
                findings.append(
                    Finding(
                        "TR-DUP-TITLE",
                        "medium",
                        where,
                        f"same asset + title first seen at record {seen_titles[key2]}",
                    )
                )
            else:
                seen_titles[key2] = index

        if _claims_confirmed(record):
            confirmed += 1
            if not evidence:
                evidence_missing += 1
                findings.append(
                    Finding(
                        "TR-EVIDENCE-MISSING",
                        "high",
                        where,
                        "claims confirmed / verified but no evidence text is attached",
                    )
                )

        cvss_raw = _first(record, "cvss", "cvss_score", "cvss3", "cvss_v3")
        if cvss_raw is not None:
            cvss = _float(cvss_raw)
            if cvss is None or not 0.0 <= cvss <= 10.0:
                findings.append(Finding("TR-CVSS-INVALID", "low", where, f"invalid cvss {cvss_raw!r}"))
            elif severity is not None:
                band = next(name for threshold, name in CVSS_BANDS if cvss >= threshold)
                if band != severity:
                    findings.append(
                        Finding(
                            "TR-CVSS-MISMATCH",
                            "low",
                            where,
                            f"severity {severity!r} but cvss {cvss} maps to {band!r}",
                        )
                    )

        if severity is not None:
            by_severity[severity] += 1
        by_status[status or "(none)"] = by_status.get(status or "(none)", 0) + 1

    stats = {
        "records": len(records),
        "confirmed_claims": confirmed,
        "confirmed_without_evidence": evidence_missing,
        "by_severity": by_severity,
        "by_status": by_status,
        "unique_ids": len(seen_ids),
    }
    return findings, stats


def scan_paths(paths: list[str]) -> tuple[list[str], list[Finding], list[str], dict]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    stats = {
        "records": 0,
        "confirmed_claims": 0,
        "confirmed_without_evidence": 0,
        "by_severity": {name: 0 for name in SEVERITIES},
        "by_status": {},
        "unique_ids": 0,
    }
    for path in files:
        records, error = load_records(path)
        if error:
            errors.append(error)
            continue
        part_findings, part_stats = triage_records(records, str(path))
        findings.extend(part_findings)
        for key in ("records", "confirmed_claims", "confirmed_without_evidence", "unique_ids"):
            stats[key] += part_stats[key]
        for name in SEVERITIES:
            stats["by_severity"][name] += part_stats["by_severity"][name]
        for status, count in part_stats["by_status"].items():
            stats["by_status"][status] = stats["by_status"].get(status, 0) + count
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, stats


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic triage checks for exported findings.")
    parser.add_argument("--findings", "-f", action="append", dest="findings", default=[])
    parser.add_argument("--json", action="store_true", help="print machine-readable JSON")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true", help="print the rule table and exit")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:24} {severity:6} {description}")
        return 0
    if not args.findings:
        parser.error("at least one --findings path is required")

    files, findings, errors, stats = scan_paths(args.findings)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {
                        "findings": len(findings),
                        "by_severity": counts,
                        "records": stats["records"],
                        "confirmed_claims": stats["confirmed_claims"],
                        "confirmed_without_evidence": stats["confirmed_without_evidence"],
                        "by_record_severity": stats["by_severity"],
                        "by_record_status": stats["by_status"],
                    },
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(
            f"triage_findings: {stats['records']} record(s) from {len(files)} file(s); "
            f"{stats['confirmed_claims']} confirmed claim(s), "
            f"{stats['confirmed_without_evidence']} without evidence text"
        )
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:22} {item.source}")
            print(f"       {item.message}")
        summary = ", ".join(f"{counts[name]} {name}" for name in SEVERITIES)
        print(f"{len(findings)} candidate finding(s): {summary}")
    if errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
