#!/usr/bin/env python3
"""Offline heuristic checks for an exported IoT device / fleet configuration (JSON).

Input shape (all keys optional)::

    {"devices": [{"name": "cam1", "default_credentials": false, "tls": true, "telnet": false,
                  "cloud_binding": {"shared_credentials": false, "mqtt_tls": true,
                                    "per_device_certificate": true},
                  "firmware_update": {"supported": true, "signed": true}}],
     "network": {"isolated_vlan": true}, "protocols": ["https", "mqtt"]}

It never contacts a device, never joins a network and never modifies the input.

Usage:
    python check_iot_config.py --config iot.json
    python check_iot_config.py --config ./exports --json --fail-on high
    python check_iot_config.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error or unreadable / unparseable input.
"""

from __future__ import annotations

import argparse
import json
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
PLAINTEXT_PROTOCOLS = {"http", "ftp", "telnet"}
CONFIG_KEYS = {"devices", "network", "protocols"}

RULES = {
    "IOT-DEFAULT-CREDENTIALS": ("high", "device ships with default credentials"),
    "IOT-TELNET-ENABLED": ("high", "telnet enabled on a device or in the protocol list"),
    "IOT-NO-TLS": ("medium", "device management transport has tls = false"),
    "IOT-SHARED-CLOUD-CREDENTIALS": ("high", "cloud binding shares credentials across devices"),
    "IOT-MQTT-PLAINTEXT": ("medium", "cloud binding has mqtt_tls = false"),
    "IOT-NO-DEVICE-CERT": ("medium", "cloud binding does not use a per-device certificate"),
    "IOT-OTA-MISSING": ("medium", "firmware update is not supported"),
    "IOT-OTA-UNSIGNED": ("high", "firmware update is not signed"),
    "IOT-NO-NETWORK-ISOLATION": ("medium", "network.isolated_vlan is false"),
    "IOT-PLAINTEXT-PROTOCOL": ("medium", "plaintext protocol (http / ftp / telnet) listed"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def analyse_config(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not (CONFIG_KEYS & set(obj)):
        return [], False
    findings: list[Finding] = []
    for index, device in enumerate(obj.get("devices") or []):
        if not isinstance(device, dict):
            continue
        name = device.get("name", f"#{index}")
        source = f"{where}#device/{name}"
        if device.get("default_credentials") is True:
            findings.append(Finding("IOT-DEFAULT-CREDENTIALS", "high", source, "default_credentials = true"))
        if device.get("telnet") is True:
            findings.append(Finding("IOT-TELNET-ENABLED", "high", source, "telnet = true"))
        if device.get("tls") is False:
            findings.append(Finding("IOT-NO-TLS", "medium", source, "tls = false"))
        binding = device.get("cloud_binding")
        if isinstance(binding, dict):
            if binding.get("shared_credentials") is True:
                findings.append(Finding("IOT-SHARED-CLOUD-CREDENTIALS", "high", source, "shared_credentials = true"))
            if binding.get("mqtt_tls") is False:
                findings.append(Finding("IOT-MQTT-PLAINTEXT", "medium", source, "mqtt_tls = false"))
            if binding.get("per_device_certificate") is False:
                findings.append(Finding("IOT-NO-DEVICE-CERT", "medium", source, "per_device_certificate = false"))
        update = device.get("firmware_update")
        if isinstance(update, dict):
            if update.get("supported") is False:
                findings.append(Finding("IOT-OTA-MISSING", "medium", source, "firmware_update.supported = false"))
            if update.get("signed") is False:
                findings.append(Finding("IOT-OTA-UNSIGNED", "high", source, "firmware_update.signed = false"))

    network = obj.get("network")
    if isinstance(network, dict) and network.get("isolated_vlan") is False:
        findings.append(Finding("IOT-NO-NETWORK-ISOLATION", "medium", where, "network.isolated_vlan = false"))
    protocols = [str(item).strip().lower() for item in obj.get("protocols") or []]
    plaintext = sorted(set(protocols) & PLAINTEXT_PROTOCOLS)
    if plaintext:
        findings.append(Finding("IOT-PLAINTEXT-PROTOCOL", "medium", where, ", ".join(plaintext)))
    if "telnet" in protocols:
        findings.append(Finding("IOT-TELNET-ENABLED", "high", where, "telnet in protocols"))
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
    configs = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        part, recognised = analyse_config(data, str(path))
        if not recognised:
            errors.append(f"{path}: no recognised IoT configuration fields")
            continue
        configs += 1
        findings.extend(part)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, configs


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for exported IoT device / fleet configuration.")
    parser.add_argument("--config", "-c", action="append", dest="configs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
        return 0
    if not args.configs:
        parser.error("at least one --config path is required")

    files, findings, errors, configs = scan_paths(args.configs)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "configs": configs, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_iot_config: {len(files)} file(s), {configs} config(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:30} {item.source}")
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
