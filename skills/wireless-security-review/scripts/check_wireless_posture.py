#!/usr/bin/env python3
"""Offline heuristic checks for Wi-Fi and BLE posture exports (wireless review).

Reads local configuration / survey exports (JSON, JSONL or CSV) of Wi-Fi access-point records and
BLE device posture records. Wi-Fi checks cover Open, WEP, legacy WPA, TKIP, WPS, PMF and transition
mode; BLE checks cover legacy pairing, Just Works, fixed PINs, GATT authentication, address privacy,
sensitive advertising and signed / rollback-protected updates. It never touches a radio, never
connects to a device or access point, never sends frames and never modifies the input.

Usage:
    python check_wireless_posture.py --scan survey.json
    python check_wireless_posture.py --scan ./exports --json --fail-on high
    python check_wireless_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no records.
"""

from __future__ import annotations

import argparse
import csv
import io
import json
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SUFFIXES = {".json", ".jsonl", ".csv"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__"}

SSID_KEYS = ("ssid", "name", "network")
BSSID_KEYS = ("bssid", "mac", "ap_bssid", "ap", "ap_mac")
SECURITY_KEYS = ("security", "security_mode", "encryption", "auth", "protocol", "privacy")
CIPHER_KEYS = ("cipher", "ciphers", "pairwise_cipher", "encryption_cipher")
WPS_KEYS = ("wps", "wps_enabled", "wps_state", "wps_status")
PMF_KEYS = ("pmf", "pmf_required", "802.11w", "mfp", "mfp_required")
HIDDEN_KEYS = ("hidden", "hidden_ssid", "cloaked")
ALL_KEYS = set(SSID_KEYS + BSSID_KEYS + SECURITY_KEYS + CIPHER_KEYS + WPS_KEYS + PMF_KEYS + HIDDEN_KEYS)

OPEN_VALUES = {"", "open", "none", "unencrypted", "no encryption", "no-encryption"}
UNKNOWN_VALUES = {"unknown", "n/a", "na", "?", "-", "null"}
TRUTHY = {"1", "true", "yes", "on", "enabled", "configured", "active", "pbc", "pin"}
FALSY = {"0", "false", "no", "off", "disabled", "inactive"}
PMF_OFF = {"disabled", "off", "no", "false", "0", "none", "not capable", "not_capable", "not-capable"}
PMF_OPTIONAL = {"optional", "capable", "allowed", "enabled-optional"}
RECORD_LIST_KEYS = (
    "aps",
    "access_points",
    "networks",
    "records",
    "ble",
    "ble_devices",
    "bluetooth_devices",
    "devices",
)

RECORD_TYPE_KEYS = ("type", "kind", "transport", "record_type", "radio")
BLE_LABEL_KEYS = ("device", "device_id", "device_name", "ble_address", "address", "mac", "name")
PAIRING_KEYS = ("pairing", "pairing_mode", "pairing_method", "association_model", "io_capability")
LEGACY_PAIRING_KEYS = ("legacy_pairing", "allows_legacy_pairing", "allow_legacy_pairing", "legacy_pairing_enabled")
FIXED_PIN_KEYS = ("default_pin", "static_pin", "fixed_pin", "factory_pin")
GATT_AUTH_FLAG_KEYS = ("gatt_requires_auth", "gatt_auth_required", "gatt_encryption_required", "gatt_authenticated")
GATT_AUTH_VALUE_KEYS = ("gatt_auth", "gatt_security", "gatt_security_mode")
GATT_WRITABLE_KEYS = ("gatt_writable", "gatt_write", "writable_characteristics")
ADDRESS_PRIVACY_KEYS = ("address_privacy", "rpa", "resolvable_private_address")
SENSITIVE_ADVERT_KEYS = ("advertises_sensitive", "broadcast_sensitive", "sensitive_advertising", "advertised_data_sensitive")
UPDATE_SIGNED_KEYS = ("update_signed", "firmware_update_signed", "dfu_signed", "ota_signed")
ROLLBACK_KEYS = ("rollback_protected", "anti_rollback", "rollback_protection")
BLE_KEYS = set(
    PAIRING_KEYS
    + LEGACY_PAIRING_KEYS
    + FIXED_PIN_KEYS
    + GATT_AUTH_FLAG_KEYS
    + GATT_AUTH_VALUE_KEYS
    + GATT_WRITABLE_KEYS
    + ADDRESS_PRIVACY_KEYS
    + SENSITIVE_ADVERT_KEYS
    + UPDATE_SIGNED_KEYS
    + ROLLBACK_KEYS
)
ALL_KEYS = ALL_KEYS | set(RECORD_TYPE_KEYS) | BLE_KEYS

BLE_TYPE_VALUES = {"ble", "ble_device", "bluetooth", "bluetooth_le", "bluetooth_low_energy"}
WIFI_TYPE_VALUES = {"wifi", "wi_fi", "802.11", "802_11", "ap", "access_point"}
JUST_WORKS_VALUES = {"just works", "just_works", "justworks", "no input no output", "noinputnooutput"}
GATT_NO_AUTH_VALUES = {"none", "disabled", "unauthenticated", "unauth", "no", "off", "open"}
KNOWN_DEFAULT_PINS = {"0000", "000000", "111111", "1234", "123456"}

RULES = {
    "WIFI-OPEN": ("high", "SSID advertises open / unencrypted security (no WPA, WPA2, WPA3 or WEP)"),
    "WIFI-WEP": ("high", "WEP is in use"),
    "WIFI-WPA-LEGACY": ("medium", "WPA (original) is the only WPA-family mode advertised"),
    "WIFI-TKIP": ("medium", "TKIP cipher is enabled in the survey record"),
    "WIFI-WPS": ("medium", "WPS is enabled (PIN / PBC)"),
    "WIFI-PMF-DISABLED": ("medium", "PMF (802.11w) is disabled on a WPA2 / WPA3 network"),
    "WIFI-PMF-OPTIONAL": ("low", "PMF (802.11w) is optional / capable only, not required"),
    "WIFI-WPA3-TRANSITION": ("low", "WPA2/WPA3 transition mode keeps WPA2-Personal available"),
    "WIFI-HIDDEN-SSID": ("info", "hidden SSID is not an access control (hint only)"),
    "WIFI-UNKNOWN-SECURITY": ("info", "security value is not recognised; review the export manually"),
    "WIFI-INCOMPLETE-POSTURE": ("info", "one or more core Wi-Fi posture fields are missing or unknown"),
    "BLE-LEGACY-PAIRING": ("medium", "BLE legacy pairing is allowed or observed"),
    "BLE-JUST-WORKS": ("low", "Just Works pairing has no MITM protection; review whether sensitive operations are exposed"),
    "BLE-DEFAULT-PIN": ("high", "a well-known default BLE PIN / passkey is configured"),
    "BLE-STATIC-PIN": ("medium", "a fixed BLE PIN / passkey is configured; verify rotation and provisioning"),
    "BLE-GATT-WRITE-UNAUTH": ("high", "a writable GATT characteristic is configured without authentication"),
    "BLE-GATT-UNAUTH": ("medium", "GATT access is configured without authentication"),
    "BLE-STATIC-ADDRESS": ("medium", "BLE address privacy is disabled or a static address is used"),
    "BLE-SENSITIVE-ADVERT": ("high", "broadcast advertising includes sensitive data"),
    "BLE-UNSIGNED-UPDATE": ("medium", "firmware update / OTA signing is not enabled"),
    "BLE-ROLLBACK-UNPROTECTED": ("low", "firmware rollback protection is not enabled"),
    "BLE-INCOMPLETE-POSTURE": ("info", "one or more core BLE posture fields are missing or unknown"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _norm_key(key: object) -> str:
    return str(key).strip().lower().replace("-", "_").replace(" ", "_")


def _pick(record: dict, keys: tuple[str, ...]):
    normalised = {_norm_key(key): value for key, value in record.items()}
    for key in keys:
        value = normalised.get(key)
        if value is None:
            continue
        if isinstance(value, str) and not value.strip():
            continue
        return value
    return None


def _flag(value: object) -> bool | None:
    if value is None:
        return None
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if value == 1:
            return True
        if value == 0:
            return False
        return None
    text = str(value).strip().lower()
    if text in OPEN_VALUES or text in UNKNOWN_VALUES:
        return None
    if text in TRUTHY:
        return True
    if text in FALSY:
        return False
    return None


def _normalise_text(value: object | None) -> str:
    if value is None:
        return ""
    return " ".join(str(value).strip().lower().replace("_", " ").replace("-", " ").split())


def _presence(value: object | None) -> bool | None:
    flag = _flag(value)
    if flag is not None:
        return flag
    if isinstance(value, (list, tuple, set, dict)):
        return bool(value)
    text = _normalise_text(value)
    if not text or text in OPEN_VALUES or text in UNKNOWN_VALUES:
        return None
    return True


def _is_unknown(value: object | None) -> bool:
    if value is None:
        return True
    if isinstance(value, (list, tuple, set, dict)):
        return len(value) == 0
    text = _normalise_text(value)
    return not text or text in UNKNOWN_VALUES


def _is_ble_record(record: dict) -> bool:
    normalised = {_norm_key(key) for key in record}
    record_type = _normalise_text(_pick(record, RECORD_TYPE_KEYS))
    record_type_key = record_type.replace(" ", "_")
    if record_type_key in BLE_TYPE_VALUES or record_type_key.startswith(("ble_", "bluetooth")):
        return True
    if record_type_key in WIFI_TYPE_VALUES or record_type_key.startswith(("wifi_", "wi_fi_", "802_11_")):
        return False
    return bool(normalised & BLE_KEYS)


def analyse_wifi_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    ssid = str(_pick(record, SSID_KEYS) or "").strip()
    bssid = str(_pick(record, BSSID_KEYS) or "").strip()
    security = str(_pick(record, SECURITY_KEYS) or "").strip()
    cipher = str(_pick(record, CIPHER_KEYS) or "").strip()
    wps_value = _pick(record, WPS_KEYS)
    pmf_value = _pick(record, PMF_KEYS)
    hidden_value = _pick(record, HIDDEN_KEYS)

    label = bssid or ssid or "(no ssid/bssid)"
    where = f"{source}: {label}"
    sec = security.lower()
    has_wpa = "wpa" in sec
    has_wpa2 = "wpa2" in sec
    has_wpa3 = "wpa3" in sec or "sae" in sec
    has_wep = "wep" in sec
    missing_fields: list[str] = []
    if not sec or sec in UNKNOWN_VALUES:
        missing_fields.append("security")

    if sec in UNKNOWN_VALUES:
        findings.append(Finding("WIFI-UNKNOWN-SECURITY", "info", where, f"security={security!r}"))
    elif sec in OPEN_VALUES:
        findings.append(Finding("WIFI-OPEN", "high", where, f"security={security!r}"))
    elif has_wep and not has_wpa and not has_wpa3:
        findings.append(Finding("WIFI-WEP", "high", where, f"security={security!r}"))
    elif not has_wpa and not has_wpa3:
        findings.append(Finding("WIFI-UNKNOWN-SECURITY", "info", where, f"security={security!r}"))
    else:
        if has_wep:
            findings.append(Finding("WIFI-WEP", "high", where, f"security={security!r}"))
        if has_wpa and not has_wpa2 and not has_wpa3:
            findings.append(Finding("WIFI-WPA-LEGACY", "medium", where, f"security={security!r}"))
        if has_wpa2 and has_wpa3:
            findings.append(Finding("WIFI-WPA3-TRANSITION", "low", where, f"security={security!r}"))
        if "tkip" in cipher.lower() or "tkip" in sec:
            detail = f"cipher={cipher!r}" if cipher else f"security={security!r}"
            findings.append(Finding("WIFI-TKIP", "medium", where, detail))

        if _flag(wps_value) is True:
            findings.append(Finding("WIFI-WPS", "medium", where, f"wps={wps_value!r}"))

        pmf_text = "" if pmf_value is None else str(pmf_value).strip().lower()
        if pmf_text in PMF_OFF:
            findings.append(Finding("WIFI-PMF-DISABLED", "medium", where, f"pmf={pmf_value!r}"))
        elif pmf_text in PMF_OPTIONAL:
            findings.append(Finding("WIFI-PMF-OPTIONAL", "low", where, f"pmf={pmf_value!r}"))

        cipher_text = cipher.strip().lower()
        if not cipher_text or cipher_text in UNKNOWN_VALUES:
            missing_fields.append("cipher")
        if _is_unknown(wps_value):
            missing_fields.append("wps")
        if (has_wpa2 or has_wpa3) and (not pmf_text or pmf_text in UNKNOWN_VALUES):
            missing_fields.append("pmf")

    if _flag(hidden_value) is True or (not ssid and bool(bssid)):
        findings.append(Finding("WIFI-HIDDEN-SSID", "info", where, "ssid hidden / empty"))
    if missing_fields:
        findings.append(
            Finding("WIFI-INCOMPLETE-POSTURE", "info", where, "missing/unknown: " + ", ".join(missing_fields))
        )
    return findings


def analyse_ble_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    device = str(_pick(record, BLE_LABEL_KEYS) or "").strip()
    label = device or "(no device id)"
    where = f"{source}: {label}"

    pairing_value = _pick(record, PAIRING_KEYS)
    pairing_text = _normalise_text(pairing_value)
    pairing_key = pairing_text.replace(" ", "_")
    missing_fields: list[str] = []
    if _presence(pairing_value) is None:
        missing_fields.append("pairing")

    legacy_flag = _presence(_pick(record, LEGACY_PAIRING_KEYS))
    if legacy_flag is True or "legacy" in pairing_text:
        detail = f"pairing={pairing_value!r}" if pairing_value is not None else "legacy_pairing=true"
        findings.append(Finding("BLE-LEGACY-PAIRING", "medium", where, detail))
    if pairing_key in JUST_WORKS_VALUES:
        findings.append(Finding("BLE-JUST-WORKS", "low", where, f"pairing={pairing_value!r}"))

    fixed_pin = _pick(record, FIXED_PIN_KEYS)
    if _presence(fixed_pin) is True:
        pin_text = str(fixed_pin).strip()
        if pin_text.lower() in KNOWN_DEFAULT_PINS:
            findings.append(Finding("BLE-DEFAULT-PIN", "high", where, f"fixed PIN is a well-known default ({len(pin_text)} digits)"))
        else:
            findings.append(Finding("BLE-STATIC-PIN", "medium", where, "fixed PIN / passkey configured"))

    gatt_auth_flag = _presence(_pick(record, GATT_AUTH_FLAG_KEYS))
    gatt_auth_value = _pick(record, GATT_AUTH_VALUE_KEYS)
    gatt_auth_text = _normalise_text(gatt_auth_value)
    if gatt_auth_flag is None and _presence(gatt_auth_value) is None:
        missing_fields.append("gatt_auth")
    auth_missing = gatt_auth_flag is False or gatt_auth_text in GATT_NO_AUTH_VALUES
    gatt_writable = _presence(_pick(record, GATT_WRITABLE_KEYS)) is True
    if auth_missing and gatt_writable:
        findings.append(Finding("BLE-GATT-WRITE-UNAUTH", "high", where, "writable GATT access without authentication"))
    elif auth_missing:
        findings.append(Finding("BLE-GATT-UNAUTH", "medium", where, "GATT access without authentication"))

    privacy_flag = _presence(_pick(record, ADDRESS_PRIVACY_KEYS))
    privacy_text = _normalise_text(_pick(record, ADDRESS_PRIVACY_KEYS))
    if privacy_flag is None:
        missing_fields.append("address_privacy")
    if privacy_flag is False or privacy_text in {"static", "public", "disabled", "off", "none"}:
        findings.append(Finding("BLE-STATIC-ADDRESS", "medium", where, f"address_privacy={privacy_text or False!r}"))

    if _presence(_pick(record, SENSITIVE_ADVERT_KEYS)) is True:
        findings.append(Finding("BLE-SENSITIVE-ADVERT", "high", where, "advertising contains sensitive data"))

    update_signed = _presence(_pick(record, UPDATE_SIGNED_KEYS))
    update_text = _normalise_text(_pick(record, UPDATE_SIGNED_KEYS))
    if update_signed is None:
        missing_fields.append("update_signed")
    if update_signed is False or update_text in {"unsigned", "not signed", "none", "disabled", "off"}:
        findings.append(Finding("BLE-UNSIGNED-UPDATE", "medium", where, f"update_signed={update_text or False!r}"))

    rollback = _presence(_pick(record, ROLLBACK_KEYS))
    rollback_text = _normalise_text(_pick(record, ROLLBACK_KEYS))
    if rollback is None:
        missing_fields.append("rollback_protected")
    if rollback is False or rollback_text in {"disabled", "off", "none", "not protected", "unprotected"}:
        findings.append(Finding("BLE-ROLLBACK-UNPROTECTED", "low", where, f"rollback_protected={rollback_text or False!r}"))
    if missing_fields:
        findings.append(
            Finding("BLE-INCOMPLETE-POSTURE", "info", where, "missing/unknown: " + ", ".join(missing_fields))
        )
    return findings


def analyse_record(record: dict, source: str) -> list[Finding]:
    if _is_ble_record(record):
        return analyse_ble_record(record, source)
    return analyse_wifi_record(record, source)


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                p
                for p in path.rglob("*")
                if p.is_file() and p.suffix.lower() in SUFFIXES and not any(part in SKIP_DIRS for part in p.parts)
            )
            if not found:
                errors.append(f"{path}: no wireless posture files found (.json / .jsonl / .csv)")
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


def _records_from_obj(obj: object) -> list[dict] | None:
    if isinstance(obj, list):
        return [item for item in obj if isinstance(item, dict)]
    if isinstance(obj, dict):
        records: list[dict] = []
        found_container = False
        for key, value in obj.items():
            if _norm_key(key) in RECORD_LIST_KEYS and isinstance(value, list):
                found_container = True
                records.extend(item for item in value if isinstance(item, dict))
        if found_container:
            return records
        if any(_norm_key(key) in ALL_KEYS for key in obj):
            return [obj]
        return None
    return None


def load_records(path: Path) -> tuple[list[dict], list[str]]:
    errors: list[str] = []
    suffix = path.suffix.lower()
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        return [], [f"{path}: cannot read: {exc}"]
    if suffix == ".csv":
        reader = csv.DictReader(io.StringIO(text))
        if reader.fieldnames is None:
            return [], [f"{path}: empty CSV (no header row)"]
        records = [dict(row) for row in reader]
        if not records:
            errors.append(f"{path}: no wireless posture records found")
        return records, errors
    if suffix == ".jsonl":
        records = []
        for number, line in enumerate(text.splitlines(), start=1):
            if not line.strip():
                continue
            try:
                item = json.loads(line)
            except json.JSONDecodeError as exc:
                errors.append(f"{path}:{number}: invalid JSON: {exc.msg}")
                continue
            if isinstance(item, dict):
                records.append(item)
            else:
                errors.append(f"{path}:{number}: expected a JSON object")
        if not records and not errors:
            errors.append(f"{path}: no wireless posture records found")
        return records, errors
    try:
        obj = json.loads(text)
    except json.JSONDecodeError as exc:
        return [], [f"{path}: invalid JSON: {exc.msg} (line {exc.lineno})"]
    records = _records_from_obj(obj)
    if records is None:
        return [], [
            f"{path}: expected a JSON list, an object with 'aps' / 'ble_devices' / 'records', or a single record"
        ]
    if not records:
        errors.append(f"{path}: no wireless posture records found")
    return records, errors


def scan_paths(paths: list[str]) -> tuple[list[str], int, list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    total_records = 0
    for path in files:
        records, load_errors = load_records(path)
        errors.extend(load_errors)
        total_records += len(records)
        for index, record in enumerate(records, start=1):
            findings.extend(analyse_record(record, f"{path}#{index}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], total_records, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for Wi-Fi and BLE posture exports.")
    parser.add_argument("--scan", "-s", action="append", dest="scans", default=[], help="posture export file or directory")
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.scans:
        parser.error("at least one --scan path is required")

    files, records, findings, errors = scan_paths(args.scans)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {
                        "files": len(files),
                        "records": records,
                        "findings": len(findings),
                        "by_severity": counts,
                    },
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_wireless_posture: {len(files)} file(s), {records} record(s)")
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
