#!/usr/bin/env python3
"""Offline heuristic checks for exported UEFI Secure Boot and firmware posture.

Accepted input is a local JSON / JSONL posture export. A record describes one host or fleet
baseline and is intentionally vendor-neutral::

    {
      "host": "workstation-01",
      "environment": "production",
      "firmware_version": "1.12.3",
      "firmware_eol": false,
      "secure_boot": {"enabled": true, "setup_mode": false, "deployed_mode": true, "custom_mode": false,
                      "pk_owned": true, "kek_present": true, "db_present": true, "dbx_present": true,
                      "dbx_updated": true, "mok_enrolled": false, "unsigned_image_allowed": false,
                      "audit_mode": false},
      "boot": {"usb_boot_enabled": false, "network_boot_enabled": false, "external_boot_enabled": false,
               "boot_order_locked": true},
      "firmware": {"admin_password_set": true, "boot_password_set": true, "firmware_write_protect": true,
                   "signed_updates_required": true, "capsule_updates": true, "rollback_protection": true,
                   "me_manufacturing_mode": false},
      "tpm": {"present": true, "enabled": true, "owned": true, "measured_boot": true, "clearing_allowed": false},
      "hardening": {"dma_protection": true, "thunderbolt_security": "user-authorization",
                    "smram_locked": true, "spi_write_protect": true},
      "monitoring": {"boot_integrity_monitoring": true, "firmware_inventory": true,
                     "secure_boot_violation_alerts": true, "tpm_attestation": true}
    }

The script only parses local exports. It never reads firmware, writes SPI flash, calls a TPM, changes
UEFI settings, reboots a host, inspects Secure Boot variables live, or modifies input. Findings are
heuristic candidates for a human reviewer who also reads the firmware inventory and boot logs.

Usage:
    python check_uefi_posture.py --input uefi-posture.json
    python check_uefi_posture.py --input ./exports --json --fail-on high
    python check_uefi_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no recognised record.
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
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
SUPPORTED_SUFFIXES = {".json", ".jsonl"}

UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
UNSAFE_THUNDERBOLT = {"none", "legacy", "disabled", "off", "any", "all"}

WRAPPER_KEYS = ("hosts", "records", "endpoints", "devices", "assets", "fleet", "baselines", "instances")
RECORD_HINTS = {
    "host",
    "hostname",
    "asset",
    "name",
    "environment",
    "secure_boot",
    "boot",
    "firmware",
    "tpm",
    "hardening",
    "monitoring",
}

RULES = {
    "UEFI-SECUREBOOT-DISABLED": ("high", "UEFI Secure Boot is disabled"),
    "UEFI-SETUP-MODE": ("high", "firmware is in Secure Boot setup mode or not in deployed mode"),
    "UEFI-CUSTOM-MODE-UNREVIEWED": ("medium", "Secure Boot custom mode is enabled without a documented custom key policy"),
    "UEFI-PK-NOT-OWNED": ("medium", "Secure Boot platform key is not owned"),
    "UEFI-KEK-MISSING": ("low", "Secure Boot KEK is not present"),
    "UEFI-DB-SIGNATURE-DB-MISSING": ("high", "Secure Boot signature database (db) is missing"),
    "UEFI-DBX-MISSING": ("high", "Secure Boot forbidden signatures database (dbx) is missing"),
    "UEFI-DBX-STALE": ("medium", "dbx revocation list is not marked as updated"),
    "UEFI-MOK-UNREVIEWED": ("medium", "Machine Owner Key enrollment exists without review"),
    "UEFI-UNSIGNED-IMAGE-ALLOWED": ("high", "Secure Boot allows unsigned or untrusted boot images"),
    "UEFI-AUDIT-MODE": ("medium", "Secure Boot audit mode is enabled instead of enforcing"),
    "UEFI-USB-BOOT-ENABLED": ("medium", "USB boot is enabled"),
    "UEFI-NETWORK-BOOT-ENABLED": ("medium", "network / PXE boot is enabled"),
    "UEFI-EXTERNAL-BOOT-ENABLED": ("medium", "external / removable boot is enabled"),
    "UEFI-BOOT-ORDER-UNLOCKED": ("medium", "boot order changes are not locked"),
    "UEFI-BIOS-PASSWORD-MISSING": ("high", "firmware administrator password is not set"),
    "UEFI-BOOT-PASSWORD-MISSING": ("medium", "boot password is not set"),
    "UEFI-FIRMWARE-WRITE-PROTECT-OFF": ("medium", "firmware write protection is disabled"),
    "UEFI-SIGNED-UPDATES-REQUIRED-OFF": ("high", "firmware updates do not require signed images"),
    "UEFI-CAPSULE-UPDATES-OFF": ("medium", "capsule / vendor firmware update support is disabled"),
    "UEFI-ROLLBACK-PROTECTION-OFF": ("medium", "firmware rollback protection is disabled"),
    "UEFI-FIRMWARE-EOL": ("high", "firmware / device model is marked end-of-life or unsupported"),
    "UEFI-ME-MANUFACTURING-MODE": ("high", "Intel ME / management engine manufacturing mode is enabled"),
    "UEFI-TPM-MISSING": ("medium", "TPM is not present"),
    "UEFI-TPM-DISABLED": ("high", "TPM is present but disabled"),
    "UEFI-TPM-UNOWNED": ("medium", "TPM is not owned / provisioned"),
    "UEFI-MEASURED-BOOT-OFF": ("medium", "TPM measured boot is not enabled"),
    "UEFI-TPM-CLEAR-ALLOWED": ("medium", "TPM clearing is allowed without physical-presence / policy control"),
    "UEFI-DMA-PROTECTION-OFF": ("medium", "DMA protection / IOMMU is disabled"),
    "UEFI-THUNDERBOLT-SECURITY-OPEN": ("medium", "Thunderbolt / USB4 security allows any device without authorization"),
    "UEFI-SMRAM-UNLOCKED": ("medium", "SMRAM is not locked"),
    "UEFI-SPI-WRITE-PROTECT-OFF": ("medium", "SPI flash write protection is disabled"),
    "UEFI-BOOT-INTEGRITY-MONITORING-OFF": ("low", "boot integrity monitoring is disabled"),
    "UEFI-FIRMWARE-INVENTORY-OFF": ("low", "firmware inventory / version tracking is disabled"),
    "UEFI-SECUREBOOT-VIOLATION-ALERTS-OFF": ("low", "Secure Boot violation alerts are disabled"),
    "UEFI-TPM-ATTESTATION-OFF": ("low", "TPM remote attestation is disabled"),
    "UEFI-INCOMPLETE-POSTURE": ("info", "one or more core UEFI posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("secure_boot.enabled", ("secure_boot.enabled",)),
    ("secure_boot.setup_mode", ("secure_boot.setup_mode",)),
    ("boot.usb_boot_enabled", ("boot.usb_boot_enabled",)),
    ("firmware.signed_updates_required", ("firmware.signed_updates_required",)),
    ("tpm.present", ("tpm.present",)),
)


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _finding(rule: str, source: str, message: str) -> Finding:
    return Finding(rule, RULES[rule][0], source, message)


MISSING = object()


def _lookup(record: dict, *paths: str) -> object:
    for path in paths:
        cur: object = record
        found = True
        for part in path.split("."):
            if isinstance(cur, dict) and part in cur:
                cur = cur[part]
            else:
                found = False
                break
        if found and cur is not None:
            return cur
    return MISSING


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        return bool(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in {"1", "true", "yes", "on", "enabled", "required", "locked", "owned"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "open", "unlocked", "unowned"}:
            return False
    return None


def _text(value: object) -> str:
    return "" if value is MISSING or value is None else str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    return False


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if isinstance(document, dict):
        for key in WRAPPER_KEYS:
            value = document.get(key)
            if isinstance(value, list):
                records = [item for item in value if isinstance(item, dict)]
                if records:
                    return records
        if any(key in document for key in RECORD_HINTS):
            return [document]
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []

    if _bool(_lookup(record, "secure_boot.enabled", "secureboot.enabled")) is False:
        findings.append(_finding("UEFI-SECUREBOOT-DISABLED", source, "secure_boot.enabled=false"))
    if _bool(_lookup(record, "secure_boot.setup_mode", "secure_boot.setup")) is True or _bool(
        _lookup(record, "secure_boot.deployed_mode", "secure_boot.deployed")
    ) is False:
        findings.append(_finding("UEFI-SETUP-MODE", source, "Secure Boot is in setup mode or not in deployed mode"))
    if _bool(_lookup(record, "secure_boot.custom_mode")) is True and _bool(
        _lookup(record, "secure_boot.custom_keys_documented", "secure_boot.custom_policy_documented")
    ) is not True:
        findings.append(_finding("UEFI-CUSTOM-MODE-UNREVIEWED", source, "Secure Boot custom mode is enabled without documented key policy"))
    if _bool(_lookup(record, "secure_boot.pk_owned", "secure_boot.pk_present")) is False:
        findings.append(_finding("UEFI-PK-NOT-OWNED", source, "Secure Boot platform key is not owned"))
    if _bool(_lookup(record, "secure_boot.kek_present", "secure_boot.kek_owned")) is False:
        findings.append(_finding("UEFI-KEK-MISSING", source, "Secure Boot KEK is not present"))
    if _bool(_lookup(record, "secure_boot.db_present", "secure_boot.db")) is False:
        findings.append(_finding("UEFI-DB-SIGNATURE-DB-MISSING", source, "Secure Boot db is missing"))
    if _bool(_lookup(record, "secure_boot.dbx_present", "secure_boot.dbx")) is False:
        findings.append(_finding("UEFI-DBX-MISSING", source, "Secure Boot dbx is missing"))
    if _bool(_lookup(record, "secure_boot.dbx_updated", "secure_boot.dbx_current")) is False:
        findings.append(_finding("UEFI-DBX-STALE", source, "Secure Boot dbx is not marked as updated"))
    if _bool(_lookup(record, "secure_boot.mok_enrolled", "secure_boot.mok")) is True and _bool(
        _lookup(record, "secure_boot.mok_reviewed", "secure_boot.mok_documented")
    ) is not True:
        findings.append(_finding("UEFI-MOK-UNREVIEWED", source, "MOK enrollment exists without review"))
    if _bool(_lookup(record, "secure_boot.unsigned_image_allowed", "secure_boot.allow_unsigned")) is True:
        findings.append(_finding("UEFI-UNSIGNED-IMAGE-ALLOWED", source, "unsigned boot images are allowed"))
    if _bool(_lookup(record, "secure_boot.audit_mode", "secure_boot.audit")) is True:
        findings.append(_finding("UEFI-AUDIT-MODE", source, "Secure Boot audit mode is enabled"))

    if _bool(_lookup(record, "boot.usb_boot_enabled", "boot.usb_boot")) is True:
        findings.append(_finding("UEFI-USB-BOOT-ENABLED", source, "USB boot is enabled"))
    if _bool(_lookup(record, "boot.network_boot_enabled", "boot.pxe_enabled", "boot.network_boot")) is True:
        findings.append(_finding("UEFI-NETWORK-BOOT-ENABLED", source, "network / PXE boot is enabled"))
    if _bool(_lookup(record, "boot.external_boot_enabled", "boot.removable_boot_enabled")) is True:
        findings.append(_finding("UEFI-EXTERNAL-BOOT-ENABLED", source, "external / removable boot is enabled"))
    if _bool(_lookup(record, "boot.boot_order_locked", "boot.boot_order_lock")) is False:
        findings.append(_finding("UEFI-BOOT-ORDER-UNLOCKED", source, "boot order changes are not locked"))

    if _bool(_lookup(record, "firmware.admin_password_set", "firmware.bios_password_set", "firmware.supervisor_password")) is False:
        findings.append(_finding("UEFI-BIOS-PASSWORD-MISSING", source, "firmware administrator password is not set"))
    if _bool(_lookup(record, "firmware.boot_password_set", "firmware.user_password_set")) is False:
        findings.append(_finding("UEFI-BOOT-PASSWORD-MISSING", source, "boot password is not set"))
    if _bool(_lookup(record, "firmware.firmware_write_protect", "firmware.write_protect", "firmware.bios_write_protect")) is False:
        findings.append(_finding("UEFI-FIRMWARE-WRITE-PROTECT-OFF", source, "firmware write protection is disabled"))
    if _bool(_lookup(record, "firmware.signed_updates_required", "firmware.require_signed_updates")) is False:
        findings.append(_finding("UEFI-SIGNED-UPDATES-REQUIRED-OFF", source, "firmware updates do not require signed images"))
    if _bool(_lookup(record, "firmware.capsule_updates", "firmware.capsule_update_supported")) is False:
        findings.append(_finding("UEFI-CAPSULE-UPDATES-OFF", source, "capsule / vendor firmware update support is disabled"))
    if _bool(_lookup(record, "firmware.rollback_protection", "firmware.anti_rollback")) is False:
        findings.append(_finding("UEFI-ROLLBACK-PROTECTION-OFF", source, "firmware rollback protection is disabled"))
    if _bool(_lookup(record, "firmware_eol", "firmware.eol", "firmware.end_of_life")) is True:
        findings.append(_finding("UEFI-FIRMWARE-EOL", source, "firmware / device model is end-of-life or unsupported"))
    if _bool(_lookup(record, "firmware.me_manufacturing_mode", "firmware.intel_me_manufacturing_mode")) is True:
        findings.append(_finding("UEFI-ME-MANUFACTURING-MODE", source, "Intel ME / management engine manufacturing mode is enabled"))

    tpm_present = _bool(_lookup(record, "tpm.present", "tpm.present_enabled"))
    if tpm_present is False:
        findings.append(_finding("UEFI-TPM-MISSING", source, "TPM is not present"))
    if tpm_present is not False and _bool(_lookup(record, "tpm.enabled", "tpm.active")) is False:
        findings.append(_finding("UEFI-TPM-DISABLED", source, "TPM is present but disabled"))
    if tpm_present is not False and _bool(_lookup(record, "tpm.owned", "tpm.provisioned")) is False:
        findings.append(_finding("UEFI-TPM-UNOWNED", source, "TPM is not owned / provisioned"))
    if _bool(_lookup(record, "tpm.measured_boot", "tpm.measured_boot_enabled")) is False:
        findings.append(_finding("UEFI-MEASURED-BOOT-OFF", source, "TPM measured boot is disabled"))
    if _bool(_lookup(record, "tpm.clearing_allowed", "tpm.clear_allowed")) is True:
        findings.append(_finding("UEFI-TPM-CLEAR-ALLOWED", source, "TPM clearing is allowed without policy control"))

    if _bool(_lookup(record, "hardening.dma_protection", "hardening.iommu_enabled")) is False:
        findings.append(_finding("UEFI-DMA-PROTECTION-OFF", source, "DMA protection / IOMMU is disabled"))
    thunderbolt = _text(_lookup(record, "hardening.thunderbolt_security", "hardening.usb4_security")).lower()
    if thunderbolt in UNSAFE_THUNDERBOLT:
        findings.append(_finding("UEFI-THUNDERBOLT-SECURITY-OPEN", source, f"Thunderbolt security={thunderbolt!r} allows devices without authorization"))
    if _bool(_lookup(record, "hardening.smram_locked", "hardening.smram_lock")) is False:
        findings.append(_finding("UEFI-SMRAM-UNLOCKED", source, "SMRAM is not locked"))
    if _bool(_lookup(record, "hardening.spi_write_protect", "hardening.spi_write_protection")) is False:
        findings.append(_finding("UEFI-SPI-WRITE-PROTECT-OFF", source, "SPI flash write protection is disabled"))

    if _bool(_lookup(record, "monitoring.boot_integrity_monitoring", "monitoring.boot_integrity")) is False:
        findings.append(_finding("UEFI-BOOT-INTEGRITY-MONITORING-OFF", source, "boot integrity monitoring is disabled"))
    if _bool(_lookup(record, "monitoring.firmware_inventory", "monitoring.firmware_tracking")) is False:
        findings.append(_finding("UEFI-FIRMWARE-INVENTORY-OFF", source, "firmware inventory / version tracking is disabled"))
    if _bool(_lookup(record, "monitoring.secure_boot_violation_alerts", "monitoring.sb_violation_alerts")) is False:
        findings.append(_finding("UEFI-SECUREBOOT-VIOLATION-ALERTS-OFF", source, "Secure Boot violation alerts are disabled"))
    if _bool(_lookup(record, "monitoring.tpm_attestation", "tpm.remote_attestation")) is False:
        findings.append(_finding("UEFI-TPM-ATTESTATION-OFF", source, "TPM remote attestation is disabled"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("UEFI-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
    return findings


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(
                candidate
                for candidate in path.rglob("*")
                if candidate.is_file()
                and candidate.suffix.lower() in SUPPORTED_SUFFIXES
                and not any(part in SKIP_DIRS for part in candidate.parts)
            )
            if not found:
                errors.append(f"{path}: no .json / .jsonl exports found")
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


def scan_paths(paths: list[str]) -> tuple[list[str], int, list[Finding], list[str]]:
    files, errors = collect_files(paths)
    findings: list[Finding] = []
    records_seen = 0
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        documents: list[object] = []
        if path.suffix.lower() == ".jsonl":
            for line_no, line in enumerate(text.splitlines(), start=1):
                if not line.strip():
                    continue
                try:
                    documents.append(json.loads(line))
                except json.JSONDecodeError as exc:
                    errors.append(f"{path}:{line_no}: cannot parse JSONL: {exc.msg}")
        else:
            try:
                documents.append(json.loads(text))
            except json.JSONDecodeError as exc:
                errors.append(f"{path}: cannot parse JSON: {exc.msg}")
                continue
        for document_index, document in enumerate(documents, start=1):
            records = _records_from_document(document)
            if records is None:
                label = str(path) if len(documents) == 1 else f"{path}#{document_index}"
                errors.append(f"{label}: no recognised UEFI posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported UEFI Secure Boot posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:40} {severity:6} {description}")
        return 0
    if not args.inputs:
        parser.error("at least one --input path is required")

    files, records_seen, findings, errors = scan_paths(args.inputs)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {
                        "files": len(files),
                        "records": records_seen,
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
        print(f"check_uefi_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:40} {item.source}")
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
