#!/usr/bin/env python3
"""Offline heuristic checks for exported firewall / segmentation rule sets (JSON).

Input shape::

    {"zones": {"untrust": ["0.0.0.0/0"], "dmz": ["10.1.0.0/24"], "internal": ["10.0.0.0/16"]},
     "rules": [{"name": "web", "src": "untrust", "dst": "dmz", "ports": "443", "protocol": "tcp",
                "action": "allow", "log": true}]}

``src`` / ``dst`` may be a zone name or a CIDR / IP that is mapped to a zone. Reports any-any,
management-port, DMZ-to-internal and missing-logging candidates. It never connects to a firewall
and never modifies the input.

Usage:
    python check_segmentation_rules.py --rules rules-export.json
    python check_segmentation_rules.py --rules ./exports --json --fail-on high
    python check_segmentation_rules.py --list-rules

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

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
EXTERNAL_ZONES = {"untrust", "external", "internet", "public", "any", "wan"}
CORE_ZONES = {"internal", "corp", "lan", "trusted", "any", "server", "dc"}
MGMT_PORTS = {22, 3389, 445, 1433, 3306, 5432, 6379, 5985, 5986, 9200, 27017}
ANY_PORT_VALUES = {"any", "*", "all", "0-65535", "1-65535"}

RULES = {
    "NETSEG-ANY-ANY": ("high", "untrusted zone can reach a core zone on any port / protocol"),
    "NETSEG-MGMT-PORT-EXPOSED": ("high", "management / database port reachable from untrusted or DMZ on an allow rule"),
    "NETSEG-DMZ-TO-INTERNAL": ("medium", "DMZ can reach internal on any port"),
    "NETSEG-NO-LOGGING": ("info", "cross-zone allow rule without log: true"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _zone(value: object, zones: dict[str, list]) -> str:
    text = str(value or "").strip().lower()
    if text in zones:
        return text
    try:
        network = ipaddress.ip_network(text, strict=False)
    except ValueError:
        return text
    best_name: str | None = None
    best_prefix = -1
    for name, networks in zones.items():
        for candidate in networks:
            if candidate.version != network.version:
                continue
            if (network.subnet_of(candidate) or network.network_address in candidate) and candidate.prefixlen > best_prefix:
                best_prefix = candidate.prefixlen
                best_name = name
    return best_name if best_name is not None else text


def _ports(value: object) -> set[int] | None:
    """Return a set of ports, or None when the rule covers any port."""
    text = str(value if value is not None else "any").strip().lower()
    if not text or text in ANY_PORT_VALUES:
        return None
    ports: set[int] = set()
    for part in re.split(r"[,\s]+", text):
        if not part:
            continue
        if "-" in part:
            bounds = part.split("-", 1)
            if not bounds[0].isdigit() or not bounds[1].isdigit():
                return None
            low, high = int(bounds[0]), int(bounds[1])
            if high - low > 1000:
                return None
            ports.update(range(low, high + 1))
        elif part.isdigit():
            ports.add(int(part))
        else:
            return None
    return ports or None


def analyse_export(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not isinstance(obj.get("rules"), list):
        return [], False
    findings: list[Finding] = []
    zones: dict[str, list] = {}
    raw_zones = obj.get("zones") if isinstance(obj.get("zones"), dict) else {}
    for name, values in raw_zones.items():
        networks = []
        for value in values if isinstance(values, list) else [values]:
            try:
                networks.append(ipaddress.ip_network(str(value), strict=False))
            except ValueError:
                continue
        zones[str(name).lower()] = networks

    for index, rule in enumerate(obj["rules"]):
        if not isinstance(rule, dict):
            continue
        if str(rule.get("action", "allow")).strip().lower() not in {"allow", "accept", "permit", "pass"}:
            continue
        name = rule.get("name", f"#{index}")
        source = f"{where}#rule/{name}"
        src = _zone(rule.get("src"), zones)
        dst = _zone(rule.get("dst"), zones)
        ports = _ports(rule.get("ports"))
        protocol = str(rule.get("protocol", "any")).strip().lower()
        any_protocol = protocol in {"", "any", "*", "all"}

        if src in EXTERNAL_ZONES and dst in CORE_ZONES and ports is None and any_protocol:
            findings.append(Finding("NETSEG-ANY-ANY", "high", source, f"{src} -> {dst} any/any"))
        if src in (EXTERNAL_ZONES | {"dmz"}) and dst in CORE_ZONES:
            if ports is None or (ports & MGMT_PORTS):
                exposed = "any" if ports is None else sorted(ports & MGMT_PORTS)
                findings.append(Finding("NETSEG-MGMT-PORT-EXPOSED", "high", source, f"{src} -> {dst} ports {exposed}"))
        if src == "dmz" and dst in CORE_ZONES and ports is None:
            findings.append(Finding("NETSEG-DMZ-TO-INTERNAL", "medium", source, f"dmz -> {dst} any port"))
        if src != dst and rule.get("log") is not True:
            findings.append(Finding("NETSEG-NO-LOGGING", "info", source, f"{src} -> {dst} without log: true"))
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
            errors.append(f"{path}: expected an object with a 'rules' list")
            continue
        exports += 1
        findings.extend(part)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, exports


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline segmentation-rule checks for exported firewall / ACL JSON.")
    parser.add_argument("--rules", "-r", action="append", dest="rules", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:28} {severity:6} {description}")
        return 0
    if not args.rules:
        parser.error("at least one --rules path is required")

    files, findings, errors, exports = scan_paths(args.rules)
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
        print(f"check_segmentation_rules: {len(files)} file(s), {exports} export(s)")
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
