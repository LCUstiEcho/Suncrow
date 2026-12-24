#!/usr/bin/env python3
"""Offline heuristic checks for VoIP / SIP deployment security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one PBX, SBC, SIP
trunk or VoIP deployment (Asterisk / FreePBX, 3CX, Cisco CUCM / UCM, Avaya, Yealink,
Grandstream, Microsoft Teams Phone or similar) and is intentionally vendor-neutral::

    {
      "deployment": "corp-voip",
      "environment": "production",
      "product": "asterisk",
      "version": {"eol": false, "supported": true, "patch_age_days": 45},
      "network": {"sip_port_public": false, "registration_public": false,
                  "mgmt_interface_public": false, "mgmt_mfa": true,
                  "mgmt_source_restricted": true, "sbc_present": true,
                  "media_ports_public": false, "rtp_port_range_broad": false},
      "tls": {"tls_min_version": "1.2", "certificate_valid": true, "self_signed": false,
              "cert_expiry_days": 180, "srtp_required": true, "dtls_srtp_enabled": true},
      "auth": {"registration_auth_required": true, "digest_md5": false,
               "default_credentials": false, "weak_password_policy": false,
               "lockout_enabled": true, "registration_flood_protection": true,
               "identity_header_trust_loose": false, "extension_default_password": false,
               "anonymous_calls_allowed": false, "allow_udp_registration": false,
               "guest_access_broad": false},
      "dialplan": {"international_dialing_open": false, "premium_rate_open": false,
                   "outbound_allowlist": true, "dial_pattern_wildcard": false,
                   "restricted_extension_outbound": false, "blind_transfer_allowed": false,
                   "caller_id_spoofing_allowed": false,
                   "external_call_forwarding_allowed": false},
      "conferencing": {"conference_pin_required": true, "conference_pin_weak": false,
                       "host_controls": true, "recording_public": false},
      "voicemail": {"voicemail_pin_required": true, "voicemail_default_pin": false,
                    "voicemail_lockout": true, "external_notify_exposes_info": false},
      "provisioning": {"auto_provision_auth": true, "tftp_plaintext_config": false,
                       "default_provision_key": false, "firmware_signature_verified": true,
                       "device_enumeration_enabled": false,
                       "provisioning_interface_public": false},
      "logging": {"cdr_enabled": true, "auth_failure_logging": true, "remote_logging": true,
                  "sensitive_logging": false, "log_retention_days": 180},
      "firmware": {"phone_firmware_eol": false, "gateway_firmware_eol": false,
                   "firmware_age_days": 60}
    }

The script only parses local exports. It never connects to a PBX, SBC, SIP port or management
interface, never registers an extension, places a call, enumerates accounts or dial plans and
never changes configuration. Findings are heuristic candidates for a human reviewer who also
validates the live configuration and call routing.

Usage:
    python check_voip_posture.py --input voip.json
    python check_voip_posture.py --input ./exports --json --fail-on high
    python check_voip_posture.py --list-rules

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

WRAPPER_KEYS = ("deployments", "records", "pbxs", "voip_systems", "systems", "instances", "environments")
RECORD_HINTS = {
    "deployment",
    "product",
    "version",
    "environment",
    "network",
    "tls",
    "auth",
    "dialplan",
    "conferencing",
    "voicemail",
    "provisioning",
    "logging",
    "firmware",
}

RULES = {
    "VOIP-EOL": ("high", "VoIP platform or PBX release is end-of-life"),
    "VOIP-VERSION-UNSUPPORTED": ("high", "VoIP platform release is no longer vendor-supported"),
    "VOIP-PATCH-STALE": ("medium", "VoIP platform has not been patched within 180 days"),
    "VOIP-SIP-PUBLIC": ("high", "SIP signalling port is reachable from the internet"),
    "VOIP-REGISTRATION-PUBLIC": ("high", "SIP registration endpoint is reachable from the internet"),
    "VOIP-MGMT-PUBLIC": ("high", "PBX / SBC management interface is reachable from the internet"),
    "VOIP-MGMT-NO-MFA": ("medium", "VoIP management interface does not enforce MFA"),
    "VOIP-MGMT-SOURCE-OPEN": ("medium", "VoIP management access is not restricted by source address"),
    "VOIP-NO-SBC": ("medium", "no session border controller / SIP firewall fronts the PBX"),
    "VOIP-MEDIA-PUBLIC": ("high", "RTP media ports are directly reachable from the internet"),
    "VOIP-RTP-RANGE-BROAD": ("medium", "RTP port range is unnecessarily broad"),
    "VOIP-TLS-WEAK": ("high", "SIP TLS minimum version allows SSLv3, TLS 1.0 or TLS 1.1"),
    "VOIP-TLS-CERT-INVALID": ("medium", "SIP TLS certificate is invalid or does not match the endpoint"),
    "VOIP-TLS-SELF-SIGNED": ("medium", "SIP TLS uses a self-signed certificate"),
    "VOIP-TLS-CERT-EXPIRING": ("medium", "SIP TLS certificate expires within 14 days"),
    "VOIP-SRTP-DISABLED": ("high", "SRTP is not required for SIP media"),
    "VOIP-DTLS-SRTP-DISABLED": ("medium", "DTLS-SRTP is disabled for WebRTC / SIP media"),
    "VOIP-REG-NO-AUTH": ("high", "SIP registration does not require authentication"),
    "VOIP-DIGEST-MD5": ("medium", "SIP digest authentication relies on MD5"),
    "VOIP-DEFAULT-CREDENTIALS": ("high", "default or vendor-shipped credentials remain enabled"),
    "VOIP-WEAK-PASSWORD-POLICY": ("medium", "SIP extension password policy is weak"),
    "VOIP-NO-LOCKOUT": ("medium", "SIP registration / management login lockout is disabled"),
    "VOIP-NO-REG-FLOOD-PROTECTION": ("medium", "SIP registration flood protection is disabled"),
    "VOIP-IDENTITY-HEADER-TRUST-LOOSE": ("high", "PBX trusts caller-supplied From / PAI / identity headers"),
    "VOIP-EXT-DEFAULT-PASSWORD": ("high", "extensions still use default passwords"),
    "VOIP-ANONYMOUS-CALLS-ALLOWED": ("high", "anonymous inbound SIP calls are allowed"),
    "VOIP-INSECURE-REGISTRATION-TRANSPORT": ("medium", "extensions may register over plaintext UDP"),
    "VOIP-GUEST-ACCESS-BROAD": ("medium", "guest / visitor extension access is broader than required"),
    "VOIP-INTL-DIALING-OPEN": ("medium", "international dialing is open without business justification"),
    "VOIP-PREMIUM-RATE-OPEN": ("high", "premium-rate / revenue-share dialing is allowed"),
    "VOIP-NO-OUTBOUND-ALLOWLIST": ("medium", "outbound calling has no destination allow-list or class of service"),
    "VOIP-WILDCARD-DIALPATTERN": ("high", "dial plan contains an unrestricted wildcard route"),
    "VOIP-RESTRICTED-EXT-OUTBOUND": ("medium", "restricted extensions can dial outbound routes"),
    "VOIP-BLIND-TRANSFER": ("low", "unrestricted blind transfer permits call forwarding abuse"),
    "VOIP-CLID-SPOOFING": ("medium", "arbitrary caller ID spoofing is allowed"),
    "VOIP-EXTERNAL-CALL-FORWARDING": ("medium", "extensions can forward calls to arbitrary external numbers"),
    "VOIP-CONF-NO-PIN": ("high", "conference bridge has no PIN"),
    "VOIP-CONF-PIN-WEAK": ("medium", "conference bridge PIN is weak or static"),
    "VOIP-CONF-NO-HOST-CONTROLS": ("medium", "conference host cannot lock, mute or eject participants"),
    "VOIP-CONF-RECORDING-PUBLIC": ("medium", "conference recordings are publicly accessible"),
    "VOIP-VM-NO-PIN": ("high", "voicemail has no PIN / authentication"),
    "VOIP-VM-DEFAULT-PIN": ("high", "voicemail uses a default or trivial PIN"),
    "VOIP-VM-NO-LOCKOUT": ("medium", "voicemail PIN brute-force lockout is disabled"),
    "VOIP-VM-NOTIFY-LEAK": ("low", "external voicemail notifications expose extension or message details"),
    "VOIP-AUTOPROV-NO-AUTH": ("high", "auto-provisioning serves device configuration without authentication"),
    "VOIP-TFTP-PLAINTEXT": ("high", "TFTP delivers device configuration or credentials in plaintext"),
    "VOIP-DEFAULT-PROV-KEY": ("high", "default provisioning key / shared secret is still in use"),
    "VOIP-FIRMWARE-NO-SIGNATURE": ("medium", "phone firmware signature verification is not enforced"),
    "VOIP-DEVICE-ENUMERATION": ("medium", "unauthenticated device enumeration or status endpoint is enabled"),
    "VOIP-PROVISIONING-PUBLIC": ("high", "provisioning interface is reachable from the internet"),
    "VOIP-CDR-DISABLED": ("medium", "call detail records (CDR) are disabled"),
    "VOIP-AUTH-FAILURE-NO-LOG": ("medium", "SIP registration / authentication failures are not logged"),
    "VOIP-NO-REMOTE-LOGGING": ("low", "VoIP logs are not forwarded to a remote SIEM / syslog sink"),
    "VOIP-SENSITIVE-LOGGING": ("medium", "logs contain credentials, full caller numbers or message content"),
    "VOIP-LOG-RETENTION-SHORT": ("low", "VoIP audit / CDR retention is shorter than 90 days"),
    "VOIP-PHONE-FIRMWARE-EOL": ("high", "desk phone firmware is end-of-life"),
    "VOIP-GATEWAY-FIRMWARE-EOL": ("high", "gateway / SBC firmware is end-of-life"),
    "VOIP-FIRMWARE-STALE": ("medium", "phone or gateway firmware has not been updated within 180 days"),
    "VOIP-INCOMPLETE-POSTURE": ("info", "one or more core VoIP posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("version.eol", ("version.eol",)),
    ("network.sip_port_public", ("network.sip_port_public",)),
    ("tls.srtp_required", ("tls.srtp_required",)),
    ("auth.registration_auth_required", ("auth.registration_auth_required",)),
    ("dialplan.international_dialing_open", ("dialplan.international_dialing_open",)),
    ("logging.cdr_enabled", ("logging.cdr_enabled",)),
)

WEAK_TLS_VERSIONS = {
    "ssl",
    "ssl2",
    "sslv2",
    "ssl3",
    "sslv3",
    "tls1",
    "tls1.0",
    "tlsv1",
    "tlsv1.0",
    "1.0",
    "tls1.1",
    "tlsv1.1",
    "1.1",
}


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

    # ---- deployment / version ----
    if _bool(_lookup(record, "version.eol")) is True:
        findings.append(_finding("VOIP-EOL", source, "VoIP platform release is end-of-life"))
    if _bool(_lookup(record, "version.supported")) is False:
        findings.append(_finding("VOIP-VERSION-UNSUPPORTED", source, "VoIP platform release is no longer vendor-supported"))
    patch_age = _number(_lookup(record, "version.patch_age_days"))
    if patch_age is not None and patch_age > 180:
        findings.append(_finding("VOIP-PATCH-STALE", source, f"last platform patch was {patch_age:g} day(s) ago"))

    # ---- network exposure ----
    if _bool(_lookup(record, "network.sip_port_public")) is True:
        findings.append(_finding("VOIP-SIP-PUBLIC", source, "SIP signalling is reachable from the internet"))
    if _bool(_lookup(record, "network.registration_public")) is True:
        findings.append(_finding("VOIP-REGISTRATION-PUBLIC", source, "SIP registration endpoint is reachable from the internet"))
    if _bool(_lookup(record, "network.mgmt_interface_public")) is True:
        findings.append(_finding("VOIP-MGMT-PUBLIC", source, "VoIP management interface is reachable from the internet"))
    if _bool(_lookup(record, "network.mgmt_mfa")) is False:
        findings.append(_finding("VOIP-MGMT-NO-MFA", source, "VoIP management interface does not enforce MFA"))
    if _bool(_lookup(record, "network.mgmt_source_restricted")) is False:
        findings.append(_finding("VOIP-MGMT-SOURCE-OPEN", source, "VoIP management access is not source-restricted"))
    if _bool(_lookup(record, "network.sbc_present")) is False:
        findings.append(_finding("VOIP-NO-SBC", source, "no SBC or SIP firewall fronts the PBX"))
    if _bool(_lookup(record, "network.media_ports_public")) is True:
        findings.append(_finding("VOIP-MEDIA-PUBLIC", source, "RTP media ports are directly internet-reachable"))
    if _bool(_lookup(record, "network.rtp_port_range_broad")) is True:
        findings.append(_finding("VOIP-RTP-RANGE-BROAD", source, "RTP port range is broader than the active device pool"))

    # ---- TLS / media encryption ----
    tls_min = _text(_lookup(record, "tls.tls_min_version")).lower().replace(" ", "")
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("VOIP-TLS-WEAK", source, f"SIP TLS minimum version is {tls_min}"))
    if _bool(_lookup(record, "tls.certificate_valid")) is False:
        findings.append(_finding("VOIP-TLS-CERT-INVALID", source, "SIP TLS certificate is invalid or name-mismatched"))
    if _bool(_lookup(record, "tls.self_signed")) is True:
        findings.append(_finding("VOIP-TLS-SELF-SIGNED", source, "SIP TLS uses a self-signed certificate"))
    cert_days = _number(_lookup(record, "tls.cert_expiry_days"))
    if cert_days is not None and cert_days < 14:
        findings.append(_finding("VOIP-TLS-CERT-EXPIRING", source, f"SIP TLS certificate expires in {cert_days:g} day(s)"))
    if _bool(_lookup(record, "tls.srtp_required")) is False:
        findings.append(_finding("VOIP-SRTP-DISABLED", source, "SRTP is not required for SIP media"))
    if _bool(_lookup(record, "tls.dtls_srtp_enabled")) is False:
        findings.append(_finding("VOIP-DTLS-SRTP-DISABLED", source, "DTLS-SRTP is disabled"))

    # ---- authentication and identity trust ----
    if _bool(_lookup(record, "auth.registration_auth_required")) is False:
        findings.append(_finding("VOIP-REG-NO-AUTH", source, "SIP registration does not require authentication"))
    if _bool(_lookup(record, "auth.digest_md5")) is True:
        findings.append(_finding("VOIP-DIGEST-MD5", source, "SIP digest authentication relies on MD5"))
    if _bool(_lookup(record, "auth.default_credentials")) is True:
        findings.append(_finding("VOIP-DEFAULT-CREDENTIALS", source, "default or vendor-shipped credentials remain enabled"))
    if _bool(_lookup(record, "auth.weak_password_policy")) is True:
        findings.append(_finding("VOIP-WEAK-PASSWORD-POLICY", source, "SIP extension password policy is weak"))
    if _bool(_lookup(record, "auth.lockout_enabled")) is False:
        findings.append(_finding("VOIP-NO-LOCKOUT", source, "SIP registration / management login lockout is disabled"))
    if _bool(_lookup(record, "auth.registration_flood_protection")) is False:
        findings.append(_finding("VOIP-NO-REG-FLOOD-PROTECTION", source, "SIP registration flood protection is disabled"))
    if _bool(_lookup(record, "auth.identity_header_trust_loose")) is True:
        findings.append(_finding("VOIP-IDENTITY-HEADER-TRUST-LOOSE", source, "PBX trusts caller-supplied From / PAI identity headers"))
    if _bool(_lookup(record, "auth.extension_default_password")) is True:
        findings.append(_finding("VOIP-EXT-DEFAULT-PASSWORD", source, "extensions still use default passwords"))
    if _bool(_lookup(record, "auth.anonymous_calls_allowed")) is True:
        findings.append(_finding("VOIP-ANONYMOUS-CALLS-ALLOWED", source, "anonymous inbound SIP calls are allowed"))
    if _bool(_lookup(record, "auth.allow_udp_registration")) is True:
        findings.append(_finding("VOIP-INSECURE-REGISTRATION-TRANSPORT", source, "extensions may register over plaintext UDP"))
    if _bool(_lookup(record, "auth.guest_access_broad")) is True:
        findings.append(_finding("VOIP-GUEST-ACCESS-BROAD", source, "guest extension access is broader than required"))

    # ---- dial plan and toll fraud controls ----
    if _bool(_lookup(record, "dialplan.international_dialing_open")) is True:
        findings.append(_finding("VOIP-INTL-DIALING-OPEN", source, "international dialing is open without justification"))
    if _bool(_lookup(record, "dialplan.premium_rate_open")) is True:
        findings.append(_finding("VOIP-PREMIUM-RATE-OPEN", source, "premium-rate dialing is allowed"))
    if _bool(_lookup(record, "dialplan.outbound_allowlist")) is False:
        findings.append(_finding("VOIP-NO-OUTBOUND-ALLOWLIST", source, "outbound calling has no allow-list or class of service"))
    if _bool(_lookup(record, "dialplan.dial_pattern_wildcard")) is True:
        findings.append(_finding("VOIP-WILDCARD-DIALPATTERN", source, "dial plan contains an unrestricted wildcard route"))
    if _bool(_lookup(record, "dialplan.restricted_extension_outbound")) is True:
        findings.append(_finding("VOIP-RESTRICTED-EXT-OUTBOUND", source, "restricted extensions can dial outbound routes"))
    if _bool(_lookup(record, "dialplan.blind_transfer_allowed")) is True:
        findings.append(_finding("VOIP-BLIND-TRANSFER", source, "unrestricted blind transfer is allowed"))
    if _bool(_lookup(record, "dialplan.caller_id_spoofing_allowed")) is True:
        findings.append(_finding("VOIP-CLID-SPOOFING", source, "arbitrary caller ID is trusted from endpoints"))
    if _bool(_lookup(record, "dialplan.external_call_forwarding_allowed")) is True:
        findings.append(_finding("VOIP-EXTERNAL-CALL-FORWARDING", source, "extensions can forward calls to arbitrary external numbers"))

    # ---- conferencing ----
    if _bool(_lookup(record, "conferencing.conference_pin_required")) is False:
        findings.append(_finding("VOIP-CONF-NO-PIN", source, "conference bridge has no PIN"))
    if _bool(_lookup(record, "conferencing.conference_pin_weak")) is True:
        findings.append(_finding("VOIP-CONF-PIN-WEAK", source, "conference bridge PIN is weak or static"))
    if _bool(_lookup(record, "conferencing.host_controls")) is False:
        findings.append(_finding("VOIP-CONF-NO-HOST-CONTROLS", source, "conference host controls are missing"))
    if _bool(_lookup(record, "conferencing.recording_public")) is True:
        findings.append(_finding("VOIP-CONF-RECORDING-PUBLIC", source, "conference recordings are publicly accessible"))

    # ---- voicemail ----
    if _bool(_lookup(record, "voicemail.voicemail_pin_required")) is False:
        findings.append(_finding("VOIP-VM-NO-PIN", source, "voicemail has no PIN"))
    if _bool(_lookup(record, "voicemail.voicemail_default_pin")) is True:
        findings.append(_finding("VOIP-VM-DEFAULT-PIN", source, "voicemail uses a default or trivial PIN"))
    if _bool(_lookup(record, "voicemail.voicemail_lockout")) is False:
        findings.append(_finding("VOIP-VM-NO-LOCKOUT", source, "voicemail PIN brute-force lockout is disabled"))
    if _bool(_lookup(record, "voicemail.external_notify_exposes_info")) is True:
        findings.append(_finding("VOIP-VM-NOTIFY-LEAK", source, "external voicemail notifications expose extension or message details"))

    # ---- provisioning and firmware supply chain ----
    if _bool(_lookup(record, "provisioning.auto_provision_auth")) is False:
        findings.append(_finding("VOIP-AUTOPROV-NO-AUTH", source, "auto-provisioning serves device configuration without authentication"))
    if _bool(_lookup(record, "provisioning.tftp_plaintext_config")) is True:
        findings.append(_finding("VOIP-TFTP-PLAINTEXT", source, "TFTP delivers configuration or credentials in plaintext"))
    if _bool(_lookup(record, "provisioning.default_provision_key")) is True:
        findings.append(_finding("VOIP-DEFAULT-PROV-KEY", source, "default provisioning key / shared secret is still in use"))
    if _bool(_lookup(record, "provisioning.firmware_signature_verified")) is False:
        findings.append(_finding("VOIP-FIRMWARE-NO-SIGNATURE", source, "phone firmware signature verification is not enforced"))
    if _bool(_lookup(record, "provisioning.device_enumeration_enabled")) is True:
        findings.append(_finding("VOIP-DEVICE-ENUMERATION", source, "unauthenticated device enumeration or status endpoint is enabled"))
    if _bool(_lookup(record, "provisioning.provisioning_interface_public")) is True:
        findings.append(_finding("VOIP-PROVISIONING-PUBLIC", source, "provisioning interface is reachable from the internet"))

    # ---- logging and monitoring ----
    if _bool(_lookup(record, "logging.cdr_enabled")) is False:
        findings.append(_finding("VOIP-CDR-DISABLED", source, "call detail records are disabled"))
    if _bool(_lookup(record, "logging.auth_failure_logging")) is False:
        findings.append(_finding("VOIP-AUTH-FAILURE-NO-LOG", source, "SIP registration / authentication failures are not logged"))
    if _bool(_lookup(record, "logging.remote_logging")) is False:
        findings.append(_finding("VOIP-NO-REMOTE-LOGGING", source, "VoIP logs are not forwarded to a remote sink"))
    if _bool(_lookup(record, "logging.sensitive_logging")) is True:
        findings.append(_finding("VOIP-SENSITIVE-LOGGING", source, "logs contain credentials, full caller numbers or message content"))
    retention = _number(_lookup(record, "logging.log_retention_days"))
    if retention is not None and retention < 90:
        findings.append(_finding("VOIP-LOG-RETENTION-SHORT", source, f"VoIP log retention is {retention:g} day(s)"))

    # ---- endpoint / gateway firmware lifecycle ----
    if _bool(_lookup(record, "firmware.phone_firmware_eol")) is True:
        findings.append(_finding("VOIP-PHONE-FIRMWARE-EOL", source, "desk phone firmware is end-of-life"))
    if _bool(_lookup(record, "firmware.gateway_firmware_eol")) is True:
        findings.append(_finding("VOIP-GATEWAY-FIRMWARE-EOL", source, "gateway / SBC firmware is end-of-life"))
    firmware_age = _number(_lookup(record, "firmware.firmware_age_days"))
    if firmware_age is not None and firmware_age > 180:
        findings.append(_finding("VOIP-FIRMWARE-STALE", source, f"device firmware was last updated {firmware_age:g} day(s) ago"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("VOIP-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised VoIP posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported VoIP / SIP posture.")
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
        print(f"check_voip_posture: {len(files)} file(s), {records_seen} record(s)")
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
