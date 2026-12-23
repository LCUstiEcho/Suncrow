#!/usr/bin/env python3
"""Offline heuristic checks for iOS Info.plist / .entitlements files.

Reads local property lists (XML or binary plist, via the standard ``plistlib``) and JSON exports.
Reports App Transport Security exceptions, registered custom URL schemes and the
``get-task-allow`` debug entitlement as review candidates. It never opens an IPA, never talks to
a device and never modifies the input.

Usage:
    python check_ios_plist.py --plist Info.plist --plist App.entitlements
    python check_ios_plist.py --plist ./decoded --json --fail-on high
    python check_ios_plist.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input or a file that is not a plist / JSON object.
"""

from __future__ import annotations

import argparse
import json
import plistlib
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SUFFIXES = {".plist", ".entitlements", ".json"}
INFO_HINTS = {"CFBundleIdentifier", "CFBundleExecutable", "NSAppTransportSecurity", "CFBundleURLTypes", "UIBackgroundModes", "CFBundleShortVersionString"}
ENTITLEMENT_HINTS = {"get-task-allow", "aps-environment", "com.apple.security.app-sandbox", "com.apple.developer.associated-domains"}
WEAK_TLS = {"tlsv1.0", "tlsv1.1", "tlsv1", "sslv3"}

RULES = {
    "IOS-ATS-ARBITRARY": ("high", "NSAppTransportSecurity.NSAllowsArbitraryLoads = true"),
    "IOS-ATS-EXCEPTION": ("medium", "NSExceptionDomains allows insecure HTTP loads, subdomains or legacy TLS"),
    "IOS-URL-SCHEME": ("info", "CFBundleURLTypes registers a custom URL scheme; confirm input validation"),
    "IOS-ENT-DEBUG": ("high", "get-task-allow entitlement is true (debug-signed build)"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def analyse_plist(data: dict, where: str) -> tuple[list[Finding], bool]:
    findings: list[Finding] = []
    recognised = bool(INFO_HINTS & set(data)) or bool(ENTITLEMENT_HINTS & set(data))

    ats = data.get("NSAppTransportSecurity")
    if isinstance(ats, dict):
        if ats.get("NSAllowsArbitraryLoads") is True:
            findings.append(Finding("IOS-ATS-ARBITRARY", "high", f"{where}/NSAppTransportSecurity", "NSAllowsArbitraryLoads = true"))
        exceptions = ats.get("NSExceptionDomains")
        if isinstance(exceptions, dict):
            for domain, policy in exceptions.items():
                if not isinstance(policy, dict):
                    continue
                reasons = []
                if policy.get("NSExceptionAllowsInsecureHTTPLoads") is True:
                    reasons.append("NSExceptionAllowsInsecureHTTPLoads")
                if policy.get("NSIncludesSubdomains") is True:
                    reasons.append("NSIncludesSubdomains")
                minimum = str(policy.get("NSExceptionMinimumTLSVersion", "")).lower()
                if minimum in WEAK_TLS:
                    reasons.append(f"NSExceptionMinimumTLSVersion={minimum}")
                if reasons:
                    findings.append(Finding("IOS-ATS-EXCEPTION", "medium", f"{where}/NSAppTransportSecurity/NSExceptionDomains/{domain}", ", ".join(reasons)))

    url_types = data.get("CFBundleURLTypes")
    if isinstance(url_types, list):
        for index, entry in enumerate(url_types):
            if isinstance(entry, dict) and entry.get("CFBundleURLSchemes"):
                findings.append(Finding("IOS-URL-SCHEME", "info", f"{where}/CFBundleURLTypes[{index}]", f"schemes: {entry.get('CFBundleURLSchemes')}"))

    for key in ("get-task-allow", "com.apple.security.get-task-allow"):
        if data.get(key) is True:
            findings.append(Finding("IOS-ENT-DEBUG", "high", where, f"{key} = true"))
    return findings, recognised


def load_mapping(path: Path) -> tuple[dict | None, str | None]:
    raw = path.read_bytes()
    try:
        data = plistlib.loads(raw)
        if isinstance(data, dict):
            return data, None
    except Exception:  # noqa: BLE001 - fall through to JSON
        pass
    try:
        data = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        return None, f"{path}: cannot parse as plist or JSON: {exc}"
    if not isinstance(data, dict):
        return None, f"{path}: expected a plist / JSON dictionary"
    return data, None


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*") if p.is_file() and p.suffix.lower() in SUFFIXES)
            if not found:
                errors.append(f"{path}: no plist / entitlements files found")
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
    recognised_files = 0
    for path in files:
        try:
            data, error = load_mapping(path)
        except OSError as exc:
            data, error = None, f"{path}: cannot read: {exc}"
        if error or data is None:
            errors.append(error or f"{path}: unreadable")
            continue
        file_findings, recognised = analyse_plist(data, str(path))
        if not recognised:
            errors.append(f"{path}: not an Info.plist or entitlements-shaped dictionary")
            continue
        recognised_files += 1
        findings.extend(file_findings)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised_files


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for iOS Info.plist / entitlements.")
    parser.add_argument("--plist", "-p", action="append", dest="plists", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.plists:
        parser.error("at least one --plist path is required")

    files, findings, errors, recognised = scan_paths(args.plists)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "recognised": recognised, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_ios_plist: {len(files)} file(s), {recognised} recognised")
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
