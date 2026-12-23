#!/usr/bin/env python3
"""Offline heuristic checks for a decoded AndroidManifest.xml (text XML).

Reads a decoded (plain-text) manifest and reports exported components, debuggable builds,
backup / cleartext settings and dangerous permissions as review candidates. Binary AXML must be
decoded first (for example with apktool / aapt2 dump xmltree); this script never runs adb, never
installs an APK and never touches a device.

Usage:
    python check_android_manifest.py --manifest AndroidManifest.xml
    python check_android_manifest.py --manifest ./decoded --json --fail-on high
    python check_android_manifest.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input or XML that is not a manifest.
"""

from __future__ import annotations

import argparse
import json
import sys
import xml.etree.ElementTree as ET
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
ANDROID_NS = "http://schemas.android.com/apk/res/android"
COMPONENT_TAGS = ("activity", "activity-alias", "service", "receiver", "provider")
DANGEROUS_PERMISSIONS = {
    "android.permission.READ_SMS",
    "android.permission.SEND_SMS",
    "android.permission.RECEIVE_SMS",
    "android.permission.READ_CONTACTS",
    "android.permission.WRITE_CONTACTS",
    "android.permission.ACCESS_FINE_LOCATION",
    "android.permission.ACCESS_BACKGROUND_LOCATION",
    "android.permission.RECORD_AUDIO",
    "android.permission.CAMERA",
    "android.permission.READ_CALL_LOG",
    "android.permission.WRITE_CALL_LOG",
    "android.permission.READ_PHONE_STATE",
    "android.permission.READ_EXTERNAL_STORAGE",
    "android.permission.WRITE_EXTERNAL_STORAGE",
    "android.permission.REQUEST_INSTALL_PACKAGES",
    "android.permission.SYSTEM_ALERT_WINDOW",
}

RULES = {
    "ANDROID-NO-APPLICATION": ("low", "manifest has no <application> element"),
    "ANDROID-DEBUGGABLE": ("high", "application has android:debuggable = true"),
    "ANDROID-ALLOW-BACKUP": ("medium", "application does not set android:allowBackup = false"),
    "ANDROID-CLEARTEXT": ("high", "application has android:usesCleartextTraffic = true"),
    "ANDROID-NO-NETWORK-SECURITY": ("info", "targetSdk >= 28 without usesCleartextTraffic=false or a networkSecurityConfig"),
    "ANDROID-EXPORTED": ("high", "component is exported without an android:permission"),
    "ANDROID-EXPORTED-IMPLICIT": ("medium", "component has an intent-filter and exported is not set explicitly"),
    "ANDROID-DANGEROUS-PERMISSION": ("info", "requests a dangerous permission; confirm the product need"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _attr(element: ET.Element, name: str) -> str | None:
    value = element.attrib.get(f"{{{ANDROID_NS}}}{name}")
    return value if value is None else value.strip()


def analyse_manifest(root: ET.Element, where: str) -> tuple[list[Finding], bool]:
    if root.tag.split("}")[-1] != "manifest":
        return [], False
    findings: list[Finding] = []
    app = root.find("application")
    if app is None:
        return [Finding("ANDROID-NO-APPLICATION", "low", where, "manifest has no <application>")], True

    if (_attr(app, "debuggable") or "").lower() == "true":
        findings.append(Finding("ANDROID-DEBUGGABLE", "high", where, "android:debuggable = true"))
    if (_attr(app, "allowBackup") or "").lower() != "false":
        findings.append(Finding("ANDROID-ALLOW-BACKUP", "medium", where, f"android:allowBackup = {_attr(app, 'allowBackup')!r}"))
    cleartext = (_attr(app, "usesCleartextTraffic") or "").lower()
    if cleartext == "true":
        findings.append(Finding("ANDROID-CLEARTEXT", "high", where, "android:usesCleartextTraffic = true"))

    uses_sdk = root.find("uses-sdk")
    target_sdk = 0
    if uses_sdk is not None:
        try:
            target_sdk = int(_attr(uses_sdk, "targetSdkVersion") or 0)
        except ValueError:
            target_sdk = 0
    if target_sdk >= 28 and cleartext != "false" and not _attr(app, "networkSecurityConfig"):
        findings.append(
            Finding("ANDROID-NO-NETWORK-SECURITY", "info", where, f"targetSdkVersion={target_sdk}; cleartext default is not explicitly hardened")
        )

    components = 0
    for tag in COMPONENT_TAGS:
        for component in app.findall(tag):
            components += 1
            name = _attr(component, "name") or "(unnamed)"
            source = f"{where}#{tag}/{name}"
            exported = _attr(component, "exported")
            permission = _attr(component, "permission")
            has_filter = component.find("intent-filter") is not None
            if (exported or "").lower() == "true" and not permission:
                findings.append(Finding("ANDROID-EXPORTED", "high", source, "exported = true without android:permission"))
            if exported is None and has_filter:
                findings.append(Finding("ANDROID-EXPORTED-IMPLICIT", "medium", source, "has intent-filter and exported is not set explicitly"))

    permissions = 0
    for permission in root.findall("uses-permission"):
        permissions += 1
        name = _attr(permission, "name") or ""
        if name in DANGEROUS_PERMISSIONS:
            findings.append(Finding("ANDROID-DANGEROUS-PERMISSION", "info", where, name))
    return findings, True


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*.xml") if p.is_file())
            if not found:
                errors.append(f"{path}: no .xml files found")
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
            root = ET.parse(path).getroot()
        except (OSError, ET.ParseError) as exc:
            errors.append(f"{path}: cannot parse XML: {exc}")
            continue
        file_findings, recognised = analyse_manifest(root, str(path))
        if not recognised:
            errors.append(f"{path}: root element is not <manifest>")
            continue
        manifests += 1
        findings.extend(file_findings)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, manifests


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for a decoded AndroidManifest.xml.")
    parser.add_argument("--manifest", "-m", action="append", dest="manifests", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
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
        print(f"check_android_manifest: {len(files)} file(s), {manifests} manifest(s)")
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
