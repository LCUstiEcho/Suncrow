#!/usr/bin/env python3
"""Offline heuristic checks for exported network device configuration posture.

Accepted input is a local JSON / JSONL posture export. A record describes one router, switch
or firewall and is intentionally vendor-neutral::

    {
      "device": "core-sw-01",
      "vendor": "cisco",
      "environment": "production",
      "firmware": {"eol": false, "age_days": 90, "version_supported": true},
      "management": {"telnet_enabled": false, "http_server_enabled": false,
                     "https_server_enabled": true, "ssh_v1_enabled": false,
                     "management_exposed_public": false, "vty_acl_restricted": true,
                     "vty_timeout_minutes": 10, "aux_port_enabled": false,
                     "tls_min_version": "1.2", "usb_disable": true,
                     "password_recovery_disabled": true},
      "auth": {"aaa_enabled": true, "aaa_fallback_local": false, "default_credentials": false,
               "password_type_weak": false, "enable_password_cleartext": false,
               "enable_secret_strong": true, "privileged_users_broad": false,
               "lockout_enabled": true, "login_banner": true,
               "local_password_policy_strong": true},
      "routing": {"dynamic_routing_enabled": true, "auth_missing": false, "plaintext_auth": false,
                  "prefix_filters": true, "max_prefix_limit": true,
                  "redistribution_filtered": true},
      "switching": {"dhcp_snooping": true, "dynamic_arp_inspection": true, "bpdu_guard": true,
                    "root_guard": true, "port_security": true, "unused_ports_shutdown": true,
                    "vlan1_used_for_access": false, "native_vlan_mismatch": false},
      "services": {"snmp_enabled": true, "snmp_version": "3", "snmp_default_community": false,
                   "snmp_read_write": false, "snmp_acl_restricted": true,
                   "cdp_on_edge_ports": false, "lldp_on_edge_ports": false,
                   "tftp_server_enabled": false, "finger_enabled": false,
                   "ntp_authenticated": true, "ntp_trusted_source": true},
      "logging": {"enabled": true, "remote_syslog": true, "timestamps_enabled": true,
                  "level_informational": true},
      "control_plane": {"copp_enabled": true, "config_backup_enabled": true}
    }

The script only parses local exports. It never connects to a device, runs CLI commands, logs in,
enumerates SNMP communities, sends routing protocol packets or modifies configuration. Findings
are heuristic candidates for a human reviewer who also reads the device configuration.

Usage:
    python check_network_device_config.py --input network-devices.json
    python check_network_device_config.py --input ./exports --json --fail-on high
    python check_network_device_config.py --list-rules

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
WEAK_TLS_VERSIONS = {"1.0", "1.1", "tls1.0", "tls1.1", "tlsv1", "tlsv1.0", "tlsv1.1", "sslv3", "ssl3", "ssl3.0"}
WEAK_SNMP_VERSIONS = {"1", "v1", "2", "2c", "v2", "v2c", "snmpv1", "snmpv2c"}

WRAPPER_KEYS = ("devices", "records", "network_devices", "switches", "routers", "firewalls", "instances", "assets")
RECORD_HINTS = {
    "device",
    "name",
    "vendor",
    "environment",
    "firmware",
    "management",
    "auth",
    "routing",
    "switching",
    "services",
    "logging",
    "control_plane",
}

RULES = {
    "ND-TELNET-ENABLED": ("high", "telnet management is enabled"),
    "ND-HTTP-SERVER-ENABLED": ("high", "plaintext HTTP management server is enabled"),
    "ND-SSH-V1-ENABLED": ("medium", "SSH protocol version 1 is enabled"),
    "ND-MANAGEMENT-PUBLIC": ("high", "management plane is reachable from untrusted or public networks"),
    "ND-VTY-NO-ACL": ("high", "VTY / management lines are not restricted by an access list"),
    "ND-VTY-TIMEOUT-MISSING": ("low", "VTY idle timeout is missing, zero or above 30 minutes"),
    "ND-AUX-PORT-ENABLED": ("low", "auxiliary / console port is enabled without need"),
    "ND-MGMT-TLS-WEAK": ("medium", "management HTTPS minimum TLS version is below 1.2"),
    "ND-USB-ENABLED": ("low", "USB interface is not disabled"),
    "ND-PASSWORD-RECOVERY-ENABLED": ("medium", "password recovery is enabled / not controlled"),
    "ND-DEFAULT-CREDENTIALS": ("high", "default, shared or vendor built-in credentials are present"),
    "ND-NO-AAA": ("high", "AAA (TACACS+ / RADIUS) authentication is not configured"),
    "ND-AAA-FALLBACK-LOCAL": ("medium", "AAA falls back to local authentication when servers fail"),
    "ND-WEAK-PASSWORD-STORAGE": ("high", "passwords are stored with a weak / reversible algorithm"),
    "ND-ENABLE-PASSWORD-CLEARTEXT": ("high", "enable password is stored in cleartext (not a secret)"),
    "ND-ENABLE-SECRET-WEAK": ("medium", "enable secret is weak"),
    "ND-BROAD-PRIVILEGE": ("medium", "privileged (full) access is broadly assigned"),
    "ND-NO-LOGIN-LOCKOUT": ("medium", "login lockout / rate limiting is disabled"),
    "ND-NO-LOGIN-BANNER": ("low", "login banner is missing"),
    "ND-WEAK-LOCAL-PASSWORD-POLICY": ("medium", "local password policy is not strong"),
    "ND-ROUTING-AUTH-MISSING": ("medium", "dynamic routing protocols run without authentication"),
    "ND-ROUTING-PLAINTEXT-AUTH": ("high", "routing protocol authentication uses plaintext / weak credentials"),
    "ND-NO-ROUTE-FILTERS": ("medium", "no prefix filters / route maps constrain routing updates"),
    "ND-NO-MAX-PREFIX-LIMIT": ("medium", "BGP / routing neighbors have no maximum-prefix limit"),
    "ND-REDISTRIBUTION-UNFILTERED": ("medium", "route redistribution is configured without filtering"),
    "ND-DHCP-SNOOPING-OFF": ("medium", "DHCP snooping is disabled"),
    "ND-DAI-OFF": ("medium", "dynamic ARP inspection is disabled"),
    "ND-BPDU-GUARD-OFF": ("medium", "BPDU guard is not enabled on access ports"),
    "ND-ROOT-GUARD-OFF": ("medium", "root guard is not enabled"),
    "ND-PORT-SECURITY-OFF": ("medium", "port security is not enabled on access ports"),
    "ND-UNUSED-PORTS-ACTIVE": ("medium", "unused ports are not shut down"),
    "ND-VLAN1-ACCESS": ("low", "access ports use VLAN 1"),
    "ND-NATIVE-VLAN-MISMATCH": ("low", "trunk native VLAN is mismatched or left at VLAN 1"),
    "ND-SNMP-V1V2": ("high", "SNMPv1 / SNMPv2c is enabled"),
    "ND-SNMP-DEFAULT-COMMUNITY": ("high", "default or public SNMP community string is configured"),
    "ND-SNMP-READ-WRITE": ("high", "SNMP read-write community / view is configured"),
    "ND-SNMP-NO-ACL": ("medium", "SNMP access is not restricted by an ACL"),
    "ND-CDP-EDGE-EXPOSED": ("medium", "CDP is enabled on edge / untrusted ports"),
    "ND-LLDP-EDGE-EXPOSED": ("low", "LLDP is enabled on edge / untrusted ports"),
    "ND-TFTP-SERVER-ENABLED": ("medium", "TFTP server service is enabled"),
    "ND-FINGER-ENABLED": ("low", "finger service is enabled"),
    "ND-NTP-NO-AUTH": ("medium", "NTP authentication is disabled"),
    "ND-NTP-UNTRUSTED-SOURCE": ("low", "NTP server is not a trusted internal source"),
    "ND-LOGGING-DISABLED": ("medium", "logging is disabled"),
    "ND-LOG-NOT-REMOTE": ("medium", "logs are not sent to a remote syslog server"),
    "ND-LOG-TIMESTAMPS-MISSING": ("low", "log timestamps are not configured"),
    "ND-LOG-LEVEL-WEAK": ("low", "log level is less verbose than informational"),
    "ND-COPP-MISSING": ("medium", "control-plane policing / protection is not configured"),
    "ND-CONFIG-BACKUP-OFF": ("medium", "configuration backup / archive is not enabled"),
    "ND-FIRMWARE-EOL": ("high", "device firmware is end-of-life"),
    "ND-FIRMWARE-STALE": ("medium", "device firmware is older than 365 days"),
    "ND-INCOMPLETE-POSTURE": ("info", "one or more core network device posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("management.telnet_enabled", ("management.telnet_enabled",)),
    ("auth.aaa_enabled", ("auth.aaa_enabled",)),
    ("routing.auth_missing", ("routing.auth_missing",)),
    ("switching.dhcp_snooping", ("switching.dhcp_snooping",)),
    ("services.snmp_version", ("services.snmp_version",)),
    ("logging.enabled", ("logging.enabled",)),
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
        if low in {"1", "true", "yes", "on", "enabled", "required", "strict", "mandatory"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "public", "open", "optional"}:
            return False
    return None


def _text(value: object) -> str:
    return "" if value is MISSING or value is None else str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    if isinstance(value, (list, tuple, set, dict)) and len(value) == 0:
        return True
    return False


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in {"", "none", "null", "unlimited", "infinite"}:
            return 0.0
        try:
            return float(low)
        except ValueError:
            return None
    return None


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

    # ---- management plane ----
    if _bool(_lookup(record, "management.telnet_enabled", "management.telnet")) is True:
        findings.append(_finding("ND-TELNET-ENABLED", source, "telnet management is enabled"))
    if _bool(_lookup(record, "management.http_server_enabled", "management.http_enabled")) is True:
        findings.append(_finding("ND-HTTP-SERVER-ENABLED", source, "plaintext HTTP management server is enabled"))
    if _bool(_lookup(record, "management.ssh_v1_enabled", "management.ssh_v1")) is True:
        findings.append(_finding("ND-SSH-V1-ENABLED", source, "SSHv1 is enabled"))
    if _bool(_lookup(record, "management.management_exposed_public", "management.exposed_public")) is True:
        findings.append(_finding("ND-MANAGEMENT-PUBLIC", source, "management plane is reachable from untrusted networks"))
    if _bool(_lookup(record, "management.vty_acl_restricted", "management.vty_acl")) is False:
        findings.append(_finding("ND-VTY-NO-ACL", source, "VTY lines are not restricted by an access list"))
    vty_timeout = _number(_lookup(record, "management.vty_timeout_minutes", "management.exec_timeout_minutes"))
    if vty_timeout is not None and (vty_timeout <= 0 or vty_timeout > 30):
        findings.append(_finding("ND-VTY-TIMEOUT-MISSING", source, f"VTY idle timeout is {vty_timeout:g} minute(s)"))
    if _bool(_lookup(record, "management.aux_port_enabled", "management.aux_enabled")) is True:
        findings.append(_finding("ND-AUX-PORT-ENABLED", source, "auxiliary / console port is enabled"))
    tls_min = _text(_lookup(record, "management.tls_min_version", "management.https_tls_min_version")).lower()
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("ND-MGMT-TLS-WEAK", source, f"management TLS minimum version is {tls_min!r}"))
    if _bool(_lookup(record, "management.usb_disable", "management.usb_disabled")) is False:
        findings.append(_finding("ND-USB-ENABLED", source, "USB interface is not disabled"))
    if _bool(_lookup(record, "management.password_recovery_disabled")) is False:
        findings.append(_finding("ND-PASSWORD-RECOVERY-ENABLED", source, "password recovery is enabled / not controlled"))

    # ---- authentication ----
    if _bool(_lookup(record, "auth.default_credentials", "auth.default_accounts_enabled")) is True:
        findings.append(_finding("ND-DEFAULT-CREDENTIALS", source, "default / shared credentials are present"))
    if _bool(_lookup(record, "auth.aaa_enabled", "auth.aaa")) is False:
        findings.append(_finding("ND-NO-AAA", source, "AAA authentication is not configured"))
    if _bool(_lookup(record, "auth.aaa_fallback_local", "auth.aaa_fallback")) is True:
        findings.append(_finding("ND-AAA-FALLBACK-LOCAL", source, "AAA falls back to local authentication"))
    if _bool(_lookup(record, "auth.password_type_weak", "auth.weak_password_storage")) is True:
        findings.append(_finding("ND-WEAK-PASSWORD-STORAGE", source, "passwords use weak / reversible storage"))
    if _bool(_lookup(record, "auth.enable_password_cleartext", "auth.enable_password_plain")) is True:
        findings.append(_finding("ND-ENABLE-PASSWORD-CLEARTEXT", source, "enable password is stored in cleartext"))
    if _bool(_lookup(record, "auth.enable_secret_strong", "auth.enable_secret_strength")) is False:
        findings.append(_finding("ND-ENABLE-SECRET-WEAK", source, "enable secret is weak"))
    if _bool(_lookup(record, "auth.privileged_users_broad", "auth.broad_privilege")) is True:
        findings.append(_finding("ND-BROAD-PRIVILEGE", source, "privileged access is broadly assigned"))
    if _bool(_lookup(record, "auth.lockout_enabled", "auth.login_lockout")) is False:
        findings.append(_finding("ND-NO-LOGIN-LOCKOUT", source, "login lockout is disabled"))
    if _bool(_lookup(record, "auth.login_banner", "auth.banner")) is False:
        findings.append(_finding("ND-NO-LOGIN-BANNER", source, "login banner is missing"))
    if _bool(_lookup(record, "auth.local_password_policy_strong")) is False:
        findings.append(_finding("ND-WEAK-LOCAL-PASSWORD-POLICY", source, "local password policy is not strong"))

    # ---- routing ----
    if _bool(_lookup(record, "routing.auth_missing", "routing.authentication_missing")) is True:
        findings.append(_finding("ND-ROUTING-AUTH-MISSING", source, "dynamic routing protocols run without authentication"))
    if _bool(_lookup(record, "routing.plaintext_auth", "routing.plaintext_authentication")) is True:
        findings.append(_finding("ND-ROUTING-PLAINTEXT-AUTH", source, "routing authentication uses plaintext / weak credentials"))
    if _bool(_lookup(record, "routing.prefix_filters", "routing.prefix_filtering")) is False:
        findings.append(_finding("ND-NO-ROUTE-FILTERS", source, "no prefix filters / route maps constrain routing updates"))
    if _bool(_lookup(record, "routing.max_prefix_limit")) is False:
        findings.append(_finding("ND-NO-MAX-PREFIX-LIMIT", source, "no maximum-prefix limit on routing neighbors"))
    if _bool(_lookup(record, "routing.redistribution_filtered")) is False:
        findings.append(_finding("ND-REDISTRIBUTION-UNFILTERED", source, "route redistribution is configured without filtering"))

    # ---- L2 switching ----
    if _bool(_lookup(record, "switching.dhcp_snooping")) is False:
        findings.append(_finding("ND-DHCP-SNOOPING-OFF", source, "DHCP snooping is disabled"))
    if _bool(_lookup(record, "switching.dynamic_arp_inspection", "switching.dai")) is False:
        findings.append(_finding("ND-DAI-OFF", source, "dynamic ARP inspection is disabled"))
    if _bool(_lookup(record, "switching.bpdu_guard")) is False:
        findings.append(_finding("ND-BPDU-GUARD-OFF", source, "BPDU guard is not enabled"))
    if _bool(_lookup(record, "switching.root_guard")) is False:
        findings.append(_finding("ND-ROOT-GUARD-OFF", source, "root guard is not enabled"))
    if _bool(_lookup(record, "switching.port_security")) is False:
        findings.append(_finding("ND-PORT-SECURITY-OFF", source, "port security is not enabled"))
    if _bool(_lookup(record, "switching.unused_ports_shutdown")) is False:
        findings.append(_finding("ND-UNUSED-PORTS-ACTIVE", source, "unused ports are not shut down"))
    if _bool(_lookup(record, "switching.vlan1_used_for_access")) is True:
        findings.append(_finding("ND-VLAN1-ACCESS", source, "access ports use VLAN 1"))
    if _bool(_lookup(record, "switching.native_vlan_mismatch")) is True:
        findings.append(_finding("ND-NATIVE-VLAN-MISMATCH", source, "trunk native VLAN is mismatched or left at VLAN 1"))

    # ---- management services ----
    snmp_version = _text(_lookup(record, "services.snmp_version", "services.snmp")).lower()
    if snmp_version in WEAK_SNMP_VERSIONS:
        findings.append(_finding("ND-SNMP-V1V2", source, f"SNMP version is {snmp_version!r}"))
    if _bool(_lookup(record, "services.snmp_default_community")) is True:
        findings.append(_finding("ND-SNMP-DEFAULT-COMMUNITY", source, "default / public SNMP community is configured"))
    if _bool(_lookup(record, "services.snmp_read_write", "services.snmp_rw")) is True:
        findings.append(_finding("ND-SNMP-READ-WRITE", source, "SNMP read-write access is configured"))
    if _bool(_lookup(record, "services.snmp_acl_restricted")) is False:
        findings.append(_finding("ND-SNMP-NO-ACL", source, "SNMP access is not restricted by an ACL"))
    if _bool(_lookup(record, "services.cdp_on_edge_ports", "services.cdp_edge_exposed")) is True:
        findings.append(_finding("ND-CDP-EDGE-EXPOSED", source, "CDP is enabled on edge ports"))
    if _bool(_lookup(record, "services.lldp_on_edge_ports", "services.lldp_edge_exposed")) is True:
        findings.append(_finding("ND-LLDP-EDGE-EXPOSED", source, "LLDP is enabled on edge ports"))
    if _bool(_lookup(record, "services.tftp_server_enabled")) is True:
        findings.append(_finding("ND-TFTP-SERVER-ENABLED", source, "TFTP server service is enabled"))
    if _bool(_lookup(record, "services.finger_enabled")) is True:
        findings.append(_finding("ND-FINGER-ENABLED", source, "finger service is enabled"))
    if _bool(_lookup(record, "services.ntp_authenticated")) is False:
        findings.append(_finding("ND-NTP-NO-AUTH", source, "NTP authentication is disabled"))
    if _bool(_lookup(record, "services.ntp_trusted_source")) is False:
        findings.append(_finding("ND-NTP-UNTRUSTED-SOURCE", source, "NTP server is not a trusted internal source"))

    # ---- logging ----
    if _bool(_lookup(record, "logging.enabled", "logging.logging_enabled")) is False:
        findings.append(_finding("ND-LOGGING-DISABLED", source, "logging is disabled"))
    if _bool(_lookup(record, "logging.remote_syslog")) is False:
        findings.append(_finding("ND-LOG-NOT-REMOTE", source, "logs are not sent to a remote syslog server"))
    if _bool(_lookup(record, "logging.timestamps_enabled")) is False:
        findings.append(_finding("ND-LOG-TIMESTAMPS-MISSING", source, "log timestamps are not configured"))
    if _bool(_lookup(record, "logging.level_informational")) is False:
        findings.append(_finding("ND-LOG-LEVEL-WEAK", source, "log level is less verbose than informational"))

    # ---- control plane & firmware ----
    if _bool(_lookup(record, "control_plane.copp_enabled")) is False:
        findings.append(_finding("ND-COPP-MISSING", source, "control-plane policing is not configured"))
    if _bool(_lookup(record, "control_plane.config_backup_enabled")) is False:
        findings.append(_finding("ND-CONFIG-BACKUP-OFF", source, "configuration backup / archive is not enabled"))
    if _bool(_lookup(record, "firmware.eol", "firmware.end_of_life")) is True:
        findings.append(_finding("ND-FIRMWARE-EOL", source, "device firmware is end-of-life"))
    age = _number(_lookup(record, "firmware.age_days", "firmware.firmware_age_days"))
    if age is not None and age > 365:
        findings.append(_finding("ND-FIRMWARE-STALE", source, f"device firmware is {age:g} day(s) old"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("ND-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised network device posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported network device configuration posture.")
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
        print(f"check_network_device_config: {len(files)} file(s), {records_seen} record(s)")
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
