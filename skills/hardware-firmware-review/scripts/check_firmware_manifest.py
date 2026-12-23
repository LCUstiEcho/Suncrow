#!/usr/bin/env python3
"""Offline heuristic checks for an exported firmware manifest / SBOM (JSON).

Input shape (all keys optional)::

    {"device": "gateway", "firmware_version": "1.2.3",
     "secure_boot": true, "debug_uart": false, "jtag_enabled": false,
     "update": {"signed": true, "tls": true, "anti_rollback": true},
     "components": [{"name": "busybox", "version": "1.36.1", "eol": false}],
     "credentials": [{"type": "default_password", "present": false}]}

Reports secure-boot / debug-interface / update-integrity / EOL / default-credential candidates
for review. It never flashes a device, never runs a firmware image and never modifies the input.

Usage:
    python check_firmware_manifest.py --manifest firmware.json
    python check_firmware_manifest.py --manifest ./exports --json --fail-on high
    python check_firmware_manifest.py --list-rules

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
MANIFEST_KEYS = {"device", "firmware_version", "secure_boot", "debug_uart", "jtag_enabled", "update", "components", "credentials"}

RULES = {
    "FW-SECURE-BOOT-OFF": ("high", "secure_boot is false"),
    "FW-DEBUG-UART-ENABLED": ("high", "debug_uart is true"),
    "FW-JTAG-ENABLED": ("medium", "jtag_enabled is true"),
    "FW-UPDATE-UNSIGNED": ("high", "firmware update is not signed"),
    "FW-UPDATE-NO-TLS": ("medium", "firmware update transport does not use TLS"),
    "FW-NO-ANTI-ROLLBACK": ("medium", "firmware update has no anti-rollback protection"),
    "FW-EOL-COMPONENT": ("medium", "component is marked end-of-life"),
    "FW-DEFAULT-CREDENTIAL": ("high", "default password / credential is present"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def analyse_manifest(obj: dict, where: str) -> tuple[list[Finding], bool]:
    if not isinstance(obj, dict) or not (MANIFEST_KEYS & set(obj)):
        return [], False
    findings: list[Finding] = []
    if obj.get("secure_boot") is False:
        findings.append(Finding("FW-SECURE-BOOT-OFF", "high", where, "secure_boot = false"))
    if obj.get("debug_uart") is True:
        findings.append(Finding("FW-DEBUG-UART-ENABLED", "high", where, "debug_uart = true"))
    if obj.get("jtag_enabled") is True:
        findings.append(Finding("FW-JTAG-ENABLED", "medium", where, "jtag_enabled = true"))

    update = obj.get("update")
    if isinstance(update, dict):
        if update.get("signed") is False:
            findings.append(Finding("FW-UPDATE-UNSIGNED", "high", f"{where}/update", "signed = false"))
        if update.get("tls") is False:
            findings.append(Finding("FW-UPDATE-NO-TLS", "medium", f"{where}/update", "tls = false"))
        if update.get("anti_rollback") is False:
            findings.append(Finding("FW-NO-ANTI-ROLLBACK", "medium", f"{where}/update", "anti_rollback = false"))

    for index, component in enumerate(obj.get("components") or []):
        if isinstance(component, dict) and component.get("eol") is True:
            name = component.get("name", f"#{index}")
            findings.append(Finding("FW-EOL-COMPONENT", "medium", f"{where}/components/{name}", f"{name} {component.get('version', '')}".strip()))
    for index, credential in enumerate(obj.get("credentials") or []):
        if isinstance(credential, dict) and credential.get("present") is True:
            kind = credential.get("type", "credential")
            findings.append(Finding("FW-DEFAULT-CREDENTIAL", "high", f"{where}/credentials/{kind}", f"{kind} present"))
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
    manifests = 0
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            errors.append(f"{path}: cannot parse JSON: {exc}")
            continue
        part, recognised = analyse_manifest(data, str(path))
        if not recognised:
            errors.append(f"{path}: no recognised firmware manifest fields")
            continue
        manifests += 1
        findings.extend(part)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, manifests


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for exported firmware manifests / SBOMs.")
    parser.add_argument("--manifest", "-m", action="append", dest="manifests", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.manifests:
        parser.error("at least one --manifest path is required")

    files, findings, errors, manifests = scan_paths(args.manifests)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "manifests": manifests, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_firmware_manifest: {len(files)} file(s), {manifests} manifest(s)")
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
