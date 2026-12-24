#!/usr/bin/env python3
"""Offline heuristic checks for exported virtualization platform security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one virtualization
management platform and its host cluster (VMware vSphere / ESXi with vCenter, Microsoft Hyper-V,
Proxmox VE, KVM / libvirt or similar) and is intentionally vendor-neutral::

    {
      "platform": "prod-vcenter",
      "product": "vsphere",
      "environment": "production",
      "version": {"eol": false, "build_age_days": 90, "supported": true},
      "management": {"admin_interface_public": false, "admin_mfa_required": true,
                     "admin_source_restricted": true, "ssh_enabled": false,
                     "esxi_shell_enabled": false, "lockdown_mode": true,
                     "dcui_access_restricted": true, "host_client_public": false,
                     "api_public": false, "api_session_timeout_minutes": 30,
                     "stale_sessions_revoked": true, "default_accounts_disabled": true,
                     "local_admin_accounts_minimized": true},
      "auth": {"sso_integrated": true, "sso_mfa_enforced": true,
               "local_esxi_accounts_disabled": true, "lockout_enabled": true,
               "password_policy_strong": true, "shared_admin_accounts": false,
               "role_overprivileged_users": false, "vcenter_permissions_broad": false,
               "service_accounts_least_privilege": true},
      "tls": {"min_version": "1.2", "valid_certificates": true, "self_signed": false,
              "cert_expiry_days": 120},
      "network": {"management_network_isolated": true, "storage_network_isolated": true,
                  "vmotion_network_isolated": true, "nested_hv_exposed_to_untrusted": false,
                  "vnc_console_exposed": false, "vm_console_public": false,
                  "portgroup_promiscuous_allowed": false, "mac_changes_allowed": false,
                  "forged_transmits_allowed": false},
      "storage": {"iscsi_auth_enabled": true, "nfs_access_restricted": true,
                  "smb_signing_required": true, "datastore_encryption_enabled": true,
                  "snapshots_age_days": 7, "snapshot_chain_depth": 2,
                  "backup_enabled": true, "backup_tested": true},
      "guest": {"vm_tools_current": true, "clipboard_isolation": true,
                "dragdrop_disabled": true, "shared_folders_disabled": true,
                "usb_passthrough_disabled": true, "nested_virtualization_disabled": true},
      "operations": {"ha_enabled": true, "host_isolation_response_configured": true,
                     "config_backup_enabled": true, "host_profile_compliance": true,
                     "patch_compliance": true},
      "monitoring": {"syslog_remote": true, "ntp_synchronized": true,
                     "audit_logging_enabled": true, "log_retention_days": 90}
    }

The script only parses local exports. It never connects to vCenter, ESXi, Hyper-V, Proxmox or a
KVM host, never logs in, enumerates permissions, opens consoles, probes VNC / API endpoints or
changes configuration. Findings are heuristic candidates for a human reviewer who also reads the
live platform configuration.

Usage:
    python check_virtualization_platform.py --input virtualization.json
    python check_virtualization_platform.py --input ./exports --json --fail-on high
    python check_virtualization_platform.py --list-rules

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

WRAPPER_KEYS = ("platforms", "records", "hypervisors", "clusters", "vcenters", "instances", "environments", "assets")
RECORD_HINTS = {
    "platform",
    "product",
    "environment",
    "version",
    "management",
    "auth",
    "tls",
    "network",
    "storage",
    "guest",
    "operations",
    "monitoring",
}

RULES = {
    "VIRT-HYPERVISOR-EOL": ("high", "hypervisor / management platform version is end-of-life"),
    "VIRT-HYPERVISOR-STALE": ("medium", "hypervisor build is more than 180 days behind on patches"),
    "VIRT-HYPERVISOR-UNSUPPORTED": ("medium", "hypervisor / management version is not supported"),
    "VIRT-ADMIN-INTERFACE-PUBLIC": ("high", "virtualization admin interface is publicly reachable"),
    "VIRT-ADMIN-NO-MFA": ("high", "virtualization admin accounts are not protected by MFA"),
    "VIRT-ADMIN-SOURCE-UNRESTRICTED": ("medium", "admin access is not restricted to management networks / jump hosts"),
    "VIRT-SSH-ENABLED": ("medium", "SSH service is enabled on hosts or management appliances"),
    "VIRT-ESXI-SHELL-ENABLED": ("medium", "ESXi Shell / host shell is enabled"),
    "VIRT-LOCKDOWN-MODE-OFF": ("medium", "host lockdown mode is not enabled"),
    "VIRT-DCUI-ACCESS-UNRESTRICTED": ("medium", "DCUI / local console access is not restricted"),
    "VIRT-HOST-CLIENT-PUBLIC": ("high", "host client UI is reachable from untrusted networks"),
    "VIRT-API-PUBLIC": ("high", "management API (SOAP / REST / SDK) is publicly reachable"),
    "VIRT-SESSION-TIMEOUT-MISSING": ("low", "API / console session idle timeout is missing, zero or above 60 minutes"),
    "VIRT-STALE-SESSIONS": ("medium", "stale sessions are not revoked / expired"),
    "VIRT-DEFAULT-ACCOUNTS-ENABLED": ("high", "default or vendor built-in accounts are enabled"),
    "VIRT-LOCAL-ADMIN-ACCOUNTS-BROAD": ("medium", "local administrator accounts are not minimized"),
    "VIRT-SSO-MISSING": ("medium", "vCenter / platform is not integrated with enterprise SSO / directory"),
    "VIRT-SSO-MFA-NOT-ENFORCED": ("high", "SSO / directory MFA is not enforced for administrators"),
    "VIRT-LOCAL-ESXI-ACCOUNTS": ("medium", "local ESXi / host accounts are enabled alongside SSO"),
    "VIRT-NO-LOCKOUT": ("medium", "account lockout / login rate limiting is disabled"),
    "VIRT-WEAK-PASSWORD-POLICY": ("medium", "password complexity policy is not strong"),
    "VIRT-SHARED-ADMIN-ACCOUNTS": ("high", "shared administrator accounts are in use"),
    "VIRT-OVERPRIVILEGED-ROLE": ("medium", "users hold over-privileged roles (full admin by default)"),
    "VIRT-BROAD-VCENTER-PERMISSIONS": ("medium", "vCenter / platform permissions are granted broadly (everyone / all objects)"),
    "VIRT-SERVICE-ACCOUNT-TOO-WIDE": ("medium", "service / API accounts do not follow least privilege"),
    "VIRT-TLS-WEAK": ("medium", "management TLS minimum version is below 1.2"),
    "VIRT-CERT-INVALID": ("high", "management certificates are invalid, expired or untrusted"),
    "VIRT-SELF-SIGNED-CERT": ("low", "management interface uses a self-signed certificate"),
    "VIRT-CERT-EXPIRY-SOON": ("medium", "management certificate expires within 30 days"),
    "VIRT-MGMT-NETWORK-SHARED": ("medium", "management network is not isolated from workload / untrusted networks"),
    "VIRT-STORAGE-NETWORK-SHARED": ("medium", "storage network is not isolated"),
    "VIRT-VMOTION-NETWORK-SHARED": ("low", "vMotion / live migration network is not isolated"),
    "VIRT-NESTED-HV-EXPOSED": ("medium", "nested hypervisor workloads are reachable from untrusted networks"),
    "VIRT-VNC-CONSOLE-EXPOSED": ("high", "VNC / remote console port is exposed beyond management networks"),
    "VIRT-VM-CONSOLE-PUBLIC": ("medium", "VM web console is reachable from untrusted networks"),
    "VIRT-PORTGROUP-PROMISCUOUS": ("high", "virtual switch port groups allow promiscuous mode"),
    "VIRT-PORTGROUP-MAC-CHANGES": ("medium", "virtual switch port groups allow MAC address changes"),
    "VIRT-PORTGROUP-FORGED-TRANSMITS": ("medium", "virtual switch port groups allow forged transmits"),
    "VIRT-ISCSI-NO-AUTH": ("high", "iSCSI datastore access has no CHAP / authentication"),
    "VIRT-NFS-UNRESTRICTED": ("medium", "NFS datastore exports are not restricted by client network / host list"),
    "VIRT-SMB-NO-SIGNING": ("medium", "SMB / CIFS datastore access does not require signing"),
    "VIRT-DATASTORE-UNENCRYPTED": ("medium", "datastore / VM encryption is not enabled"),
    "VIRT-SNAPSHOT-STALE": ("low", "VM snapshots are older than 30 days"),
    "VIRT-SNAPSHOT-CHAIN-DEEP": ("low", "VM snapshot chain is deeper than 3 levels"),
    "VIRT-BACKUP-DISABLED": ("high", "VM / host configuration backup is not enabled"),
    "VIRT-BACKUP-UNTESTED": ("medium", "backups are not restore-tested"),
    "VIRT-TOOLS-STALE": ("low", "VMware Tools / guest integration agents are stale or missing"),
    "VIRT-CLIPBOARD-SHARED": ("medium", "guest clipboard sharing with the console is not isolated"),
    "VIRT-DRAGDROP-ENABLED": ("medium", "drag-and-drop between guest and console is enabled"),
    "VIRT-SHARED-FOLDERS-ENABLED": ("medium", "host shared folders are enabled for guests"),
    "VIRT-USB-PASSTHROUGH": ("medium", "USB passthrough to guests is enabled"),
    "VIRT-NESTED-VIRT-ENABLED": ("low", "nested virtualization is enabled for guests"),
    "VIRT-HA-DISABLED": ("medium", "cluster high availability (HA) is disabled"),
    "VIRT-HOST-ISOLATION-RESPONSE-MISSING": ("low", "host isolation response is not configured"),
    "VIRT-CONFIG-BACKUP-OFF": ("medium", "management platform configuration backup / archive is not enabled"),
    "VIRT-CONFIG-DRIFT": ("medium", "hosts drift from the hardened host profile / baseline"),
    "VIRT-PATCH-DRIFT": ("medium", "hosts are not compliant with the patch baseline"),
    "VIRT-SYSLOG-OFF": ("medium", "host / platform logs are not forwarded to a remote syslog server"),
    "VIRT-NTP-UNSYNCED": ("low", "hosts are not synchronized to a trusted NTP source"),
    "VIRT-AUDIT-LOGGING-OFF": ("medium", "audit logging is disabled"),
    "VIRT-LOG-RETENTION-SHORT": ("low", "audit log retention is shorter than 90 days"),
    "VIRT-INCOMPLETE-POSTURE": ("info", "one or more core virtualization posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("version.eol", ("version.eol",)),
    ("management.lockdown_mode", ("management.lockdown_mode",)),
    ("auth.sso_mfa_enforced", ("auth.sso_mfa_enforced",)),
    ("tls.valid_certificates", ("tls.valid_certificates",)),
    ("storage.backup_enabled", ("storage.backup_enabled",)),
    ("monitoring.audit_logging_enabled", ("monitoring.audit_logging_enabled",)),
)


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _finding(rule: str, source: str, message: str) -> Finding:
    return Finding(rule=rule, severity=RULES[rule][0], source=source, message=message)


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
        if found:
            return cur
    return MISSING


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, str):
        lowered = value.strip().lower()
        if lowered in {"true", "yes", "on", "1", "enabled"}:
            return True
        if lowered in {"false", "no", "off", "0", "disabled"}:
            return False
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return bool(value)
    return None


def _text(value: object) -> str:
    if value is MISSING or value is None:
        return ""
    return str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    return False


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        try:
            return float(value.strip())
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

    # ---- version ----
    if _bool(_lookup(record, "version.eol", "version.end_of_life")) is True:
        findings.append(_finding("VIRT-HYPERVISOR-EOL", source, "hypervisor / management platform version is end-of-life"))
    build_age = _number(_lookup(record, "version.build_age_days"))
    if build_age is not None and build_age > 180:
        findings.append(_finding("VIRT-HYPERVISOR-STALE", source, f"hypervisor build is {build_age:g} day(s) old"))
    if _bool(_lookup(record, "version.supported")) is False:
        findings.append(_finding("VIRT-HYPERVISOR-UNSUPPORTED", source, "hypervisor / management version is not supported"))

    # ---- management plane ----
    if _bool(_lookup(record, "management.admin_interface_public")) is True:
        findings.append(_finding("VIRT-ADMIN-INTERFACE-PUBLIC", source, "virtualization admin interface is publicly reachable"))
    if _bool(_lookup(record, "management.admin_mfa_required")) is False:
        findings.append(_finding("VIRT-ADMIN-NO-MFA", source, "virtualization admin accounts are not protected by MFA"))
    if _bool(_lookup(record, "management.admin_source_restricted")) is False:
        findings.append(_finding("VIRT-ADMIN-SOURCE-UNRESTRICTED", source, "admin access is not restricted to management networks"))
    if _bool(_lookup(record, "management.ssh_enabled")) is True:
        findings.append(_finding("VIRT-SSH-ENABLED", source, "SSH service is enabled on hosts or management appliances"))
    if _bool(_lookup(record, "management.esxi_shell_enabled")) is True:
        findings.append(_finding("VIRT-ESXI-SHELL-ENABLED", source, "ESXi Shell / host shell is enabled"))
    if _bool(_lookup(record, "management.lockdown_mode")) is False:
        findings.append(_finding("VIRT-LOCKDOWN-MODE-OFF", source, "host lockdown mode is not enabled"))
    if _bool(_lookup(record, "management.dcui_access_restricted")) is False:
        findings.append(_finding("VIRT-DCUI-ACCESS-UNRESTRICTED", source, "DCUI / local console access is not restricted"))
    if _bool(_lookup(record, "management.host_client_public")) is True:
        findings.append(_finding("VIRT-HOST-CLIENT-PUBLIC", source, "host client UI is reachable from untrusted networks"))
    if _bool(_lookup(record, "management.api_public")) is True:
        findings.append(_finding("VIRT-API-PUBLIC", source, "management API is publicly reachable"))
    session_timeout = _number(_lookup(record, "management.api_session_timeout_minutes"))
    if session_timeout is not None and (session_timeout <= 0 or session_timeout > 60):
        findings.append(_finding("VIRT-SESSION-TIMEOUT-MISSING", source, f"session idle timeout is {session_timeout:g} minute(s)"))
    if _bool(_lookup(record, "management.stale_sessions_revoked")) is False:
        findings.append(_finding("VIRT-STALE-SESSIONS", source, "stale sessions are not revoked / expired"))
    if _bool(_lookup(record, "management.default_accounts_disabled")) is False:
        findings.append(_finding("VIRT-DEFAULT-ACCOUNTS-ENABLED", source, "default or vendor built-in accounts are enabled"))
    if _bool(_lookup(record, "management.local_admin_accounts_minimized")) is False:
        findings.append(_finding("VIRT-LOCAL-ADMIN-ACCOUNTS-BROAD", source, "local administrator accounts are not minimized"))

    # ---- authentication and authorization ----
    if _bool(_lookup(record, "auth.sso_integrated")) is False:
        findings.append(_finding("VIRT-SSO-MISSING", source, "platform is not integrated with enterprise SSO / directory"))
    if _bool(_lookup(record, "auth.sso_mfa_enforced")) is False:
        findings.append(_finding("VIRT-SSO-MFA-NOT-ENFORCED", source, "SSO / directory MFA is not enforced for administrators"))
    if _bool(_lookup(record, "auth.local_esxi_accounts_disabled")) is False:
        findings.append(_finding("VIRT-LOCAL-ESXI-ACCOUNTS", source, "local ESXi / host accounts are enabled alongside SSO"))
    if _bool(_lookup(record, "auth.lockout_enabled")) is False:
        findings.append(_finding("VIRT-NO-LOCKOUT", source, "account lockout / login rate limiting is disabled"))
    if _bool(_lookup(record, "auth.password_policy_strong")) is False:
        findings.append(_finding("VIRT-WEAK-PASSWORD-POLICY", source, "password complexity policy is not strong"))
    if _bool(_lookup(record, "auth.shared_admin_accounts")) is True:
        findings.append(_finding("VIRT-SHARED-ADMIN-ACCOUNTS", source, "shared administrator accounts are in use"))
    if _bool(_lookup(record, "auth.role_overprivileged_users")) is True:
        findings.append(_finding("VIRT-OVERPRIVILEGED-ROLE", source, "users hold over-privileged roles"))
    if _bool(_lookup(record, "auth.vcenter_permissions_broad")) is True:
        findings.append(_finding("VIRT-BROAD-VCENTER-PERMISSIONS", source, "vCenter / platform permissions are granted broadly"))
    if _bool(_lookup(record, "auth.service_accounts_least_privilege")) is False:
        findings.append(_finding("VIRT-SERVICE-ACCOUNT-TOO-WIDE", source, "service / API accounts do not follow least privilege"))

    # ---- TLS and certificates ----
    tls_min = _text(_lookup(record, "tls.min_version", "tls.tls_min_version")).lower()
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("VIRT-TLS-WEAK", source, f"management TLS minimum version is {tls_min!r}"))
    if _bool(_lookup(record, "tls.valid_certificates")) is False:
        findings.append(_finding("VIRT-CERT-INVALID", source, "management certificates are invalid, expired or untrusted"))
    if _bool(_lookup(record, "tls.self_signed")) is True:
        findings.append(_finding("VIRT-SELF-SIGNED-CERT", source, "management interface uses a self-signed certificate"))
    cert_expiry = _number(_lookup(record, "tls.cert_expiry_days"))
    if cert_expiry is not None and cert_expiry < 30:
        findings.append(_finding("VIRT-CERT-EXPIRY-SOON", source, f"management certificate expires in {cert_expiry:g} day(s)"))

    # ---- network and console exposure ----
    if _bool(_lookup(record, "network.management_network_isolated")) is False:
        findings.append(_finding("VIRT-MGMT-NETWORK-SHARED", source, "management network is not isolated"))
    if _bool(_lookup(record, "network.storage_network_isolated")) is False:
        findings.append(_finding("VIRT-STORAGE-NETWORK-SHARED", source, "storage network is not isolated"))
    if _bool(_lookup(record, "network.vmotion_network_isolated")) is False:
        findings.append(_finding("VIRT-VMOTION-NETWORK-SHARED", source, "vMotion / live migration network is not isolated"))
    if _bool(_lookup(record, "network.nested_hv_exposed_to_untrusted")) is True:
        findings.append(_finding("VIRT-NESTED-HV-EXPOSED", source, "nested hypervisor workloads are reachable from untrusted networks"))
    if _bool(_lookup(record, "network.vnc_console_exposed")) is True:
        findings.append(_finding("VIRT-VNC-CONSOLE-EXPOSED", source, "VNC / remote console port is exposed beyond management networks"))
    if _bool(_lookup(record, "network.vm_console_public")) is True:
        findings.append(_finding("VIRT-VM-CONSOLE-PUBLIC", source, "VM web console is reachable from untrusted networks"))
    if _bool(_lookup(record, "network.portgroup_promiscuous_allowed")) is True:
        findings.append(_finding("VIRT-PORTGROUP-PROMISCUOUS", source, "virtual switch port groups allow promiscuous mode"))
    if _bool(_lookup(record, "network.mac_changes_allowed")) is True:
        findings.append(_finding("VIRT-PORTGROUP-MAC-CHANGES", source, "virtual switch port groups allow MAC address changes"))
    if _bool(_lookup(record, "network.forged_transmits_allowed")) is True:
        findings.append(_finding("VIRT-PORTGROUP-FORGED-TRANSMITS", source, "virtual switch port groups allow forged transmits"))

    # ---- storage and backup ----
    if _bool(_lookup(record, "storage.iscsi_auth_enabled")) is False:
        findings.append(_finding("VIRT-ISCSI-NO-AUTH", source, "iSCSI datastore access has no CHAP / authentication"))
    if _bool(_lookup(record, "storage.nfs_access_restricted")) is False:
        findings.append(_finding("VIRT-NFS-UNRESTRICTED", source, "NFS datastore exports are not restricted"))
    if _bool(_lookup(record, "storage.smb_signing_required")) is False:
        findings.append(_finding("VIRT-SMB-NO-SIGNING", source, "SMB / CIFS datastore access does not require signing"))
    if _bool(_lookup(record, "storage.datastore_encryption_enabled")) is False:
        findings.append(_finding("VIRT-DATASTORE-UNENCRYPTED", source, "datastore / VM encryption is not enabled"))
    snapshot_age = _number(_lookup(record, "storage.snapshots_age_days"))
    if snapshot_age is not None and snapshot_age > 30:
        findings.append(_finding("VIRT-SNAPSHOT-STALE", source, f"VM snapshots are {snapshot_age:g} day(s) old"))
    snapshot_depth = _number(_lookup(record, "storage.snapshot_chain_depth"))
    if snapshot_depth is not None and snapshot_depth > 3:
        findings.append(_finding("VIRT-SNAPSHOT-CHAIN-DEEP", source, f"VM snapshot chain is {snapshot_depth:g} level(s) deep"))
    if _bool(_lookup(record, "storage.backup_enabled")) is False:
        findings.append(_finding("VIRT-BACKUP-DISABLED", source, "VM / host configuration backup is not enabled"))
    if _bool(_lookup(record, "storage.backup_tested")) is False:
        findings.append(_finding("VIRT-BACKUP-UNTESTED", source, "backups are not restore-tested"))

    # ---- guest integration isolation ----
    if _bool(_lookup(record, "guest.vm_tools_current")) is False:
        findings.append(_finding("VIRT-TOOLS-STALE", source, "VMware Tools / guest integration agents are stale or missing"))
    if _bool(_lookup(record, "guest.clipboard_isolation")) is False:
        findings.append(_finding("VIRT-CLIPBOARD-SHARED", source, "guest clipboard sharing with the console is not isolated"))
    if _bool(_lookup(record, "guest.dragdrop_disabled")) is False:
        findings.append(_finding("VIRT-DRAGDROP-ENABLED", source, "drag-and-drop between guest and console is enabled"))
    if _bool(_lookup(record, "guest.shared_folders_disabled")) is False:
        findings.append(_finding("VIRT-SHARED-FOLDERS-ENABLED", source, "host shared folders are enabled for guests"))
    if _bool(_lookup(record, "guest.usb_passthrough_disabled")) is False:
        findings.append(_finding("VIRT-USB-PASSTHROUGH", source, "USB passthrough to guests is enabled"))
    if _bool(_lookup(record, "guest.nested_virtualization_disabled")) is False:
        findings.append(_finding("VIRT-NESTED-VIRT-ENABLED", source, "nested virtualization is enabled for guests"))

    # ---- operations and resilience ----
    if _bool(_lookup(record, "operations.ha_enabled")) is False:
        findings.append(_finding("VIRT-HA-DISABLED", source, "cluster high availability (HA) is disabled"))
    if _bool(_lookup(record, "operations.host_isolation_response_configured")) is False:
        findings.append(_finding("VIRT-HOST-ISOLATION-RESPONSE-MISSING", source, "host isolation response is not configured"))
    if _bool(_lookup(record, "operations.config_backup_enabled")) is False:
        findings.append(_finding("VIRT-CONFIG-BACKUP-OFF", source, "management platform configuration backup is not enabled"))
    if _bool(_lookup(record, "operations.host_profile_compliance")) is False:
        findings.append(_finding("VIRT-CONFIG-DRIFT", source, "hosts drift from the hardened host profile / baseline"))
    if _bool(_lookup(record, "operations.patch_compliance")) is False:
        findings.append(_finding("VIRT-PATCH-DRIFT", source, "hosts are not compliant with the patch baseline"))

    # ---- monitoring and audit ----
    if _bool(_lookup(record, "monitoring.syslog_remote")) is False:
        findings.append(_finding("VIRT-SYSLOG-OFF", source, "host / platform logs are not forwarded to a remote syslog server"))
    if _bool(_lookup(record, "monitoring.ntp_synchronized")) is False:
        findings.append(_finding("VIRT-NTP-UNSYNCED", source, "hosts are not synchronized to a trusted NTP source"))
    if _bool(_lookup(record, "monitoring.audit_logging_enabled")) is False:
        findings.append(_finding("VIRT-AUDIT-LOGGING-OFF", source, "audit logging is disabled"))
    retention = _number(_lookup(record, "monitoring.log_retention_days"))
    if retention is not None and retention < 90:
        findings.append(_finding("VIRT-LOG-RETENTION-SHORT", source, f"audit log retention is {retention:g} day(s)"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("VIRT-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised virtualization posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported virtualization platform posture.")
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
        print(f"check_virtualization_platform: {len(files)} file(s), {records_seen} record(s)")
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
