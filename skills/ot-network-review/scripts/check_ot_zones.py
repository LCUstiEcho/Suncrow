#!/usr/bin/env python3
"""Offline heuristic checks for exported OT / ICS asset and conduit data (JSON).

Input shape::

    {"assets": [{"name": "hmi1", "zone": "L2", "protocols": ["modbus"], "internet_facing": false,
                 "remote_access": false, "remote_access_via_jump_host": true}],
     "conduits": [{"from": "L2", "to": "L3", "protocol": "opcua", "ports": "4840",
                   "direction": "forward", "allow": true}]}

Zones use Purdue levels ``L0`` .. ``L4`` (``L3.5`` accepted). Reports internet-facing assets,
remote access without a jump host, plaintext OT protocols, conduits skipping more than one level,
any-port conduits and bidirectional conduits. It never touches a PLC / SCADA system and never
modifies the input.

Usage:
    python check_ot_zones.py --export ot-export.json
    python check_ot_zones.py --export ./exports --json --fail-on high
    python check_ot_zones.py --list-rules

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
PLAINTEXT_PROTOCOLS = {"modbus", "telnet", "ftp", "http"}
BIDIRECTIONAL = {"both", "bidirectional", "bi", "two-way"}
ANY_PORT_VALUES = {"any", "*", "all", "0-65535"}
LEVEL_RE = re.compile(r"(?i)^l(\d(?:\.\d)?)$")

RULES = {
    "OT-INTERNET-EXPOSED": ("high", "OT asset is marked internet_facing"),
    "OT-REMOTE-ACCESS-NO-JUMP": ("high", "remote access enabled without a jump host / bastion"),
    "OT-PLAINTEXT-PROTOCOL": ("medium", "plaintext protocol (modbus / telnet / ftp / http) present on an OT asset"),
    "OT-CONDUIT-BYPASS": ("high", "allowed conduit skips more than one Purdue level"),
    "OT-CONDUIT-ANY-PORT": ("medium", "allowed conduit covers any port"),
    "OT-CONDUIT-BIDIRECTIONAL": ("medium", "allowed conduit is bidirectional"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _level(zone: object) -> float | None:
    match = LEVEL_RE.match(str(zone or "").strip())
    if not match:
        return None
    try:
        return float(match.group(1))
    except ValueError:
        return None


def _texts(value: object) -> list[str]:
    if isinstance(value, list):
        return [str(item).strip().lower() for item in value]
    if value is None:
        return []
    return [str(value).strip().lower()]


def analyse_export(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not ({"assets", "conduits"} & set(obj)):
        return [], False
    findings: list[Finding] = []
    for index, asset in enumerate(obj.get("assets") or []):
        if not isinstance(asset, dict):
            continue
        name = asset.get("name", f"#{index}")
        source = f"{where}#asset/{name}"
        if asset.get("internet_facing") is True:
            findings.append(Finding("OT-INTERNET-EXPOSED", "high", source, f"zone {asset.get('zone', '?')}"))
        if asset.get("remote_access") is True and not (
            asset.get("remote_access_via_jump_host") is True or asset.get("jump_host") is True
        ):
            findings.append(Finding("OT-REMOTE-ACCESS-NO-JUMP", "high", source, "remote_access without jump host"))
        plaintext = sorted(set(_texts(asset.get("protocols"))) & PLAINTEXT_PROTOCOLS)
        if plaintext:
            findings.append(Finding("OT-PLAINTEXT-PROTOCOL", "medium", source, ", ".join(plaintext)))

    for index, conduit in enumerate(obj.get("conduits") or []):
        if not isinstance(conduit, dict) or conduit.get("allow") is False:
            continue
        source = f"{where}#conduit/{conduit.get('name', index)}"
        src_level, dst_level = _level(conduit.get("from")), _level(conduit.get("to"))
        if src_level is not None and dst_level is not None and abs(src_level - dst_level) > 1:
            findings.append(Finding("OT-CONDUIT-BYPASS", "high", source, f"{conduit.get('from')} -> {conduit.get('to')}"))
        if str(conduit.get("ports", "any")).strip().lower() in ANY_PORT_VALUES:
            findings.append(Finding("OT-CONDUIT-ANY-PORT", "medium", source, f"{conduit.get('from')} -> {conduit.get('to')}"))
        if str(conduit.get("direction", "forward")).strip().lower() in BIDIRECTIONAL:
            findings.append(Finding("OT-CONDUIT-BIDIRECTIONAL", "medium", source, f"{conduit.get('from')} <-> {conduit.get('to')}"))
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
        part, recognised = analyse_export(data, str(path))
        if not recognised:
            errors.append(f"{path}: expected an object with 'assets' or 'conduits'")
            continue
        exports += 1
        findings.extend(part)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, exports


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for exported OT / ICS asset and conduit data.")
    parser.add_argument("--export", "-e", action="append", dest="exports", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:28} {severity:6} {description}")
        return 0
    if not args.exports:
        parser.error("at least one --export path is required")

    files, findings, errors, exports = scan_paths(args.exports)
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
        print(f"check_ot_zones: {len(files)} file(s), {exports} export(s)")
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
