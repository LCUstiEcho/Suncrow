#!/usr/bin/env python3
"""Offline heuristic checks for exported certificate authority / enterprise PKI posture.

Accepted input is a local JSON / JSONL posture export. A record describes one CA hierarchy
(AD CS, EJBCA, HashiCorp Vault PKI, OpenSSL /私有 CA, cloud private CA or similar) and is
intentionally vendor-neutral::

    {
      "pki": "corp-pki",
      "environment": "production",
      "product": "adcs",
      "version": {"supported": true, "eol": false, "patch_age_days": 60},
      "hierarchy": {"root_offline": true, "root_in_domain": false,
                    "cross_cert_unreviewed": false, "trust_store_broad": false},
      "keys": {"hsm_backed": true, "key_exportable": false, "key_size_bits": 4096,
               "weak_algorithm": false, "key_backup_encrypted": true,
               "key_backup_tested": true, "ceremony_documented": true},
      "ca_security": {"ca_admin_broad": false, "ca_admin_separated": true,
                      "officer_role_separated": true, "audit_logging_enabled": true,
                      "audit_forwarded_remote": true, "backup_enabled": true,
                      "backup_offline": true, "backup_tested": true,
                      "ca_web_enrollment_exposed": false, "ca_admin_interface_public": false,
                      "ca_rpc_restricted": true, "ndes_enabled": false,
                      "ndes_acl_restricted": true, "scep_enabled": false,
                      "scep_password_weak": false, "http_enrollment_enabled": false,
                      "epa_enforced": true},
      "templates": {"san_supplied_by_requester": false, "subject_supplied_by_requester": false,
                    "any_purpose_eku": false, "client_auth_eku_low_priv": false,
                    "enrollment_agent_template_wide": false, "manager_approval_required": true,
                    "authorized_signatures_required": true, "template_acl_write_broad": false,
                    "template_acl_enroll_broad": false,
                    "template_acl_editable_by_low_priv": false, "max_validity_days": 365,
                    "allows_exportable_key": false},
      "lifecycle": {"crl_published": true, "crl_age_hours": 12, "cdp_https_available": true,
                    "ocsp_enabled": true, "ocsp_sha1": false, "ocsp_responder_hardened": true,
                    "auto_enrollment_broad": false, "expired_certs_in_trust_store": false,
                    "certificate_inventory_maintained": true, "audit_retention_days": 365},
      "policy": {"decommissioned_ca_still_trusted": false, "template_changes_approved": true,
                 "root_rotation_plan": true, "incident_revocation_plan": true}
    }

The script only parses local exports. It never connects to a CA, CA web enrollment, NDES / SCEP
endpoint, LDAP or HSM, never requests or signs a certificate, never reads private keys and never
changes templates, ACLs or CA configuration. Findings are heuristic candidates for a human
reviewer who also reads the live CA and template configuration.

Usage:
    python check_pki_ca.py --input pki.json
    python check_pki_ca.py --input ./exports --json --fail-on high
    python check_pki_ca.py --list-rules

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

WRAPPER_KEYS = ("pkis", "records", "cas", "certificate_authorities", "pki", "instances", "environments")
RECORD_HINTS = {
    "pki",
    "product",
    "environment",
    "version",
    "hierarchy",
    "keys",
    "ca_security",
    "templates",
    "lifecycle",
    "policy",
}

RULES = {
    "PKI-CA-EOL": ("high", "CA software / platform version is end-of-life"),
    "PKI-CA-PATCH-STALE": ("medium", "CA host or software is more than 180 days behind on patches"),
    "PKI-CA-UNSUPPORTED": ("medium", "CA software / platform version is not supported"),
    "PKI-ROOT-ONLINE": ("high", "root CA private key is online instead of offline / in an HSM"),
    "PKI-ROOT-IN-DOMAIN": ("medium", "root CA is joined to the domain or hosted on a domain member"),
    "PKI-CROSS-CERT-UNREVIEWED": ("medium", "cross-certificate / external trust is present without review"),
    "PKI-TRUST-STORE-BROAD": ("medium", "root trust store contains untrusted / third-party roots"),
    "PKI-NO-HSM": ("high", "CA private keys are not backed by an HSM or equivalent protected module"),
    "PKI-KEY-EXPORTABLE": ("high", "CA private key is marked exportable"),
    "PKI-KEY-TOO-SMALL": ("medium", "CA key size is below 2048 bits"),
    "PKI-KEY-WEAK-ALG": ("medium", "CA key uses a weak / deprecated algorithm"),
    "PKI-KEY-BACKUP-UNENCRYPTED": ("high", "CA key backup / escrow is not encrypted"),
    "PKI-KEY-BACKUP-UNTESTED": ("medium", "CA key backup / restore has not been tested"),
    "PKI-CEREMONY-UNDOCUMENTED": ("low", "key generation / ceremony is not documented"),
    "PKI-CA-ADMIN-BROAD": ("high", "CA administrative rights are assigned too broadly"),
    "PKI-CA-ADMIN-NOT-SEPARATED": ("medium", "CA administration is not separated from general IT administration"),
    "PKI-OFFICER-ROLE-NOT-SEPARATED": ("low", "officer / manager role is not separated from enrollment"),
    "PKI-AUDIT-LOGGING-OFF": ("medium", "CA audit logging is disabled"),
    "PKI-AUDIT-NOT-FORWARDED": ("low", "CA audit logs are not forwarded to a central / remote sink"),
    "PKI-CA-BACKUP-OFF": ("high", "CA configuration and database backup is disabled"),
    "PKI-CA-BACKUP-ONLINE": ("medium", "CA backup is stored online / network-reachable"),
    "PKI-CA-BACKUP-UNTESTED": ("medium", "CA backup / restore has not been tested"),
    "PKI-WEB-ENROLLMENT-EXPOSED": ("high", "CA web enrollment is reachable from untrusted networks"),
    "PKI-CA-ADMIN-PUBLIC": ("high", "CA management interface is publicly reachable"),
    "PKI-CA-RPC-UNRESTRICTED": ("medium", "CA RPC / DCOM / admin API is not restricted to management networks"),
    "PKI-NDES-ENABLED": ("high", "NDES / SCEP network device enrollment is enabled"),
    "PKI-NDES-ACL-OPEN": ("medium", "NDES enrollment ACL is broader than required"),
    "PKI-SCEP-ENABLED": ("low", "SCEP enrollment is enabled"),
    "PKI-SCEP-WEAK-PASSWORD": ("medium", "SCEP enrollment uses a weak / shared challenge password"),
    "PKI-ENROLLMENT-HTTP": ("high", "certificate enrollment is available over plaintext HTTP"),
    "PKI-ENROLLMENT-NO-EPA": ("high", "HTTP enrollment does not enforce Extended Protection for Authentication"),
    "PKI-TEMPLATE-SAN-REQUESTER": ("high", "certificate template lets the requester supply arbitrary SAN"),
    "PKI-TEMPLATE-SUBJECT-REQUESTER": ("high", "certificate template lets the requester supply the subject"),
    "PKI-TEMPLATE-ANY-PURPOSE-EKU": ("high", "certificate template has no EKU / any-purpose EKU"),
    "PKI-TEMPLATE-CLIENT-AUTH-LOW-PRIV": ("high", "client-auth template is enrollable by low-privileged principals"),
    "PKI-TEMPLATE-ENROLLMENT-AGENT-WIDE": ("high", "enrollment agent / on-behalf-of template is granted widely"),
    "PKI-TEMPLATE-NO-MANAGER-APPROVAL": ("medium", "sensitive template does not require manager approval"),
    "PKI-TEMPLATE-NO-AUTHORIZED-SIGNATURES": ("medium", "template does not require authorized signatures"),
    "PKI-TEMPLATE-WRITE-ACL-BROAD": ("high", "template write / modify permissions are granted broadly"),
    "PKI-TEMPLATE-ENROLL-ACL-BROAD": ("medium", "template enroll permissions are broader than required"),
    "PKI-TEMPLATE-EDITABLE-LOW-PRIV": ("high", "low-privileged principals can edit certificate templates"),
    "PKI-TEMPLATE-VALIDITY-EXCESSIVE": ("medium", "certificate template validity exceeds 730 days"),
    "PKI-TEMPLATE-EXPORTABLE-KEY": ("medium", "template allows the private key to be exported"),
    "PKI-CRL-NOT-PUBLISHED": ("medium", "CRL is not published"),
    "PKI-CRL-STALE": ("medium", "CRL is older than 48 hours"),
    "PKI-CDP-NO-HTTPS": ("low", "CRL distribution point is not reachable over HTTPS"),
    "PKI-OCSP-DISABLED": ("low", "OCSP responder is disabled"),
    "PKI-OCSP-SHA1": ("medium", "OCSP responder still signs with SHA-1"),
    "PKI-OCSP-RESPONDER-EXPOSED": ("medium", "OCSP responder is not hardened / restricted"),
    "PKI-AUTOENROLL-BROAD": ("medium", "auto-enrollment is scoped to broad groups (e.g. Domain Users / Authenticated Users)"),
    "PKI-EXPIRED-CERT-IN-TRUST": ("medium", "expired certificates remain in a trust store / NTAuth"),
    "PKI-LIFECYCLE-NO-INVENTORY": ("low", "certificate inventory / lifecycle tracking is not maintained"),
    "PKI-AUDIT-RETENTION-SHORT": ("low", "CA audit / issued-certificate log retention is shorter than 180 days"),
    "PKI-DECOMMISSIONED-CA-TRUSTED": ("high", "a decommissioned CA is still trusted"),
    "PKI-TEMPLATE-CHANGE-NO-APPROVAL": ("medium", "template / policy changes are not approved and recorded"),
    "PKI-ROOT-ROTATION-NO-PLAN": ("low", "no root / issuing CA rotation plan exists"),
    "PKI-REVOCATION-RUNBOOK-MISSING": ("low", "no incident revocation / key compromise runbook exists"),
    "PKI-INCOMPLETE-POSTURE": ("info", "one or more core PKI posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("version.eol", ("version.eol",)),
    ("keys.hsm_backed", ("keys.hsm_backed",)),
    ("ca_security.audit_logging_enabled", ("ca_security.audit_logging_enabled",)),
    ("ca_security.backup_enabled", ("ca_security.backup_enabled",)),
    ("templates.san_supplied_by_requester", ("templates.san_supplied_by_requester",)),
    ("lifecycle.crl_published", ("lifecycle.crl_published",)),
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
        findings.append(_finding("PKI-CA-EOL", source, "CA software / platform version is end-of-life"))
    patch_age = _number(_lookup(record, "version.patch_age_days"))
    if patch_age is not None and patch_age > 180:
        findings.append(_finding("PKI-CA-PATCH-STALE", source, f"CA patch age is {patch_age:g} day(s)"))
    if _bool(_lookup(record, "version.supported")) is False:
        findings.append(_finding("PKI-CA-UNSUPPORTED", source, "CA software / platform version is not supported"))

    # ---- hierarchy ----
    if _bool(_lookup(record, "hierarchy.root_offline")) is False:
        findings.append(_finding("PKI-ROOT-ONLINE", source, "root CA private key is online"))
    if _bool(_lookup(record, "hierarchy.root_in_domain")) is True:
        findings.append(_finding("PKI-ROOT-IN-DOMAIN", source, "root CA is joined to the domain"))
    if _bool(_lookup(record, "hierarchy.cross_cert_unreviewed")) is True:
        findings.append(_finding("PKI-CROSS-CERT-UNREVIEWED", source, "cross-certificate / external trust present without review"))
    if _bool(_lookup(record, "hierarchy.trust_store_broad")) is True:
        findings.append(_finding("PKI-TRUST-STORE-BROAD", source, "root trust store contains untrusted / third-party roots"))

    # ---- keys ----
    if _bool(_lookup(record, "keys.hsm_backed")) is False:
        findings.append(_finding("PKI-NO-HSM", source, "CA private keys are not backed by an HSM"))
    if _bool(_lookup(record, "keys.key_exportable")) is True:
        findings.append(_finding("PKI-KEY-EXPORTABLE", source, "CA private key is marked exportable"))
    key_bits = _number(_lookup(record, "keys.key_size_bits"))
    if key_bits is not None and key_bits < 2048:
        findings.append(_finding("PKI-KEY-TOO-SMALL", source, f"CA key size is {key_bits:g} bits"))
    if _bool(_lookup(record, "keys.weak_algorithm")) is True:
        findings.append(_finding("PKI-KEY-WEAK-ALG", source, "CA key uses a weak / deprecated algorithm"))
    if _bool(_lookup(record, "keys.key_backup_encrypted")) is False:
        findings.append(_finding("PKI-KEY-BACKUP-UNENCRYPTED", source, "CA key backup / escrow is not encrypted"))
    if _bool(_lookup(record, "keys.key_backup_tested")) is False:
        findings.append(_finding("PKI-KEY-BACKUP-UNTESTED", source, "CA key backup / restore has not been tested"))
    if _bool(_lookup(record, "keys.ceremony_documented")) is False:
        findings.append(_finding("PKI-CEREMONY-UNDOCUMENTED", source, "key generation / ceremony is not documented"))

    # ---- CA security ----
    if _bool(_lookup(record, "ca_security.ca_admin_broad")) is True:
        findings.append(_finding("PKI-CA-ADMIN-BROAD", source, "CA administrative rights are assigned too broadly"))
    if _bool(_lookup(record, "ca_security.ca_admin_separated")) is False:
        findings.append(_finding("PKI-CA-ADMIN-NOT-SEPARATED", source, "CA administration is not separated from general IT administration"))
    if _bool(_lookup(record, "ca_security.officer_role_separated")) is False:
        findings.append(_finding("PKI-OFFICER-ROLE-NOT-SEPARATED", source, "officer / manager role is not separated from enrollment"))
    if _bool(_lookup(record, "ca_security.audit_logging_enabled")) is False:
        findings.append(_finding("PKI-AUDIT-LOGGING-OFF", source, "CA audit logging is disabled"))
    if _bool(_lookup(record, "ca_security.audit_forwarded_remote")) is False:
        findings.append(_finding("PKI-AUDIT-NOT-FORWARDED", source, "CA audit logs are not forwarded to a central sink"))
    if _bool(_lookup(record, "ca_security.backup_enabled")) is False:
        findings.append(_finding("PKI-CA-BACKUP-OFF", source, "CA configuration and database backup is disabled"))
    if _bool(_lookup(record, "ca_security.backup_offline")) is False:
        findings.append(_finding("PKI-CA-BACKUP-ONLINE", source, "CA backup is stored online / network-reachable"))
    if _bool(_lookup(record, "ca_security.backup_tested")) is False:
        findings.append(_finding("PKI-CA-BACKUP-UNTESTED", source, "CA backup / restore has not been tested"))
    if _bool(_lookup(record, "ca_security.ca_web_enrollment_exposed")) is True:
        findings.append(_finding("PKI-WEB-ENROLLMENT-EXPOSED", source, "CA web enrollment is reachable from untrusted networks"))
    if _bool(_lookup(record, "ca_security.ca_admin_interface_public")) is True:
        findings.append(_finding("PKI-CA-ADMIN-PUBLIC", source, "CA management interface is publicly reachable"))
    if _bool(_lookup(record, "ca_security.ca_rpc_restricted")) is False:
        findings.append(_finding("PKI-CA-RPC-UNRESTRICTED", source, "CA RPC / DCOM / admin API is not restricted"))
    if _bool(_lookup(record, "ca_security.ndes_enabled")) is True:
        findings.append(_finding("PKI-NDES-ENABLED", source, "NDES / SCEP network device enrollment is enabled"))
    if _bool(_lookup(record, "ca_security.ndes_acl_restricted")) is False:
        findings.append(_finding("PKI-NDES-ACL-OPEN", source, "NDES enrollment ACL is broader than required"))
    if _bool(_lookup(record, "ca_security.scep_enabled")) is True:
        findings.append(_finding("PKI-SCEP-ENABLED", source, "SCEP enrollment is enabled"))
    if _bool(_lookup(record, "ca_security.scep_password_weak")) is True:
        findings.append(_finding("PKI-SCEP-WEAK-PASSWORD", source, "SCEP enrollment uses a weak / shared challenge password"))
    if _bool(_lookup(record, "ca_security.http_enrollment_enabled")) is True:
        findings.append(_finding("PKI-ENROLLMENT-HTTP", source, "certificate enrollment is available over plaintext HTTP"))
    if _bool(_lookup(record, "ca_security.epa_enforced")) is False:
        findings.append(_finding("PKI-ENROLLMENT-NO-EPA", source, "HTTP enrollment does not enforce Extended Protection for Authentication"))

    # ---- certificate templates / enrollment profiles ----
    if _bool(_lookup(record, "templates.san_supplied_by_requester")) is True:
        findings.append(_finding("PKI-TEMPLATE-SAN-REQUESTER", source, "template lets the requester supply arbitrary SAN"))
    if _bool(_lookup(record, "templates.subject_supplied_by_requester")) is True:
        findings.append(_finding("PKI-TEMPLATE-SUBJECT-REQUESTER", source, "template lets the requester supply the subject"))
    if _bool(_lookup(record, "templates.any_purpose_eku")) is True:
        findings.append(_finding("PKI-TEMPLATE-ANY-PURPOSE-EKU", source, "template has no EKU / any-purpose EKU"))
    if _bool(_lookup(record, "templates.client_auth_eku_low_priv")) is True:
        findings.append(_finding("PKI-TEMPLATE-CLIENT-AUTH-LOW-PRIV", source, "client-auth template is enrollable by low-privileged principals"))
    if _bool(_lookup(record, "templates.enrollment_agent_template_wide")) is True:
        findings.append(_finding("PKI-TEMPLATE-ENROLLMENT-AGENT-WIDE", source, "enrollment agent template is granted widely"))
    if _bool(_lookup(record, "templates.manager_approval_required")) is False:
        findings.append(_finding("PKI-TEMPLATE-NO-MANAGER-APPROVAL", source, "sensitive template does not require manager approval"))
    if _bool(_lookup(record, "templates.authorized_signatures_required")) is False:
        findings.append(_finding("PKI-TEMPLATE-NO-AUTHORIZED-SIGNATURES", source, "template does not require authorized signatures"))
    if _bool(_lookup(record, "templates.template_acl_write_broad")) is True:
        findings.append(_finding("PKI-TEMPLATE-WRITE-ACL-BROAD", source, "template write / modify permissions are granted broadly"))
    if _bool(_lookup(record, "templates.template_acl_enroll_broad")) is True:
        findings.append(_finding("PKI-TEMPLATE-ENROLL-ACL-BROAD", source, "template enroll permissions are broader than required"))
    if _bool(_lookup(record, "templates.template_acl_editable_by_low_priv")) is True:
        findings.append(_finding("PKI-TEMPLATE-EDITABLE-LOW-PRIV", source, "low-privileged principals can edit certificate templates"))
    validity = _number(_lookup(record, "templates.max_validity_days"))
    if validity is not None and validity > 730:
        findings.append(_finding("PKI-TEMPLATE-VALIDITY-EXCESSIVE", source, f"template validity is {validity:g} day(s)"))
    if _bool(_lookup(record, "templates.allows_exportable_key")) is True:
        findings.append(_finding("PKI-TEMPLATE-EXPORTABLE-KEY", source, "template allows the private key to be exported"))

    # ---- lifecycle: revocation, inventory, audit ----
    if _bool(_lookup(record, "lifecycle.crl_published")) is False:
        findings.append(_finding("PKI-CRL-NOT-PUBLISHED", source, "CRL is not published"))
    crl_age = _number(_lookup(record, "lifecycle.crl_age_hours"))
    if crl_age is not None and crl_age > 48:
        findings.append(_finding("PKI-CRL-STALE", source, f"CRL is {crl_age:g} hour(s) old"))
    if _bool(_lookup(record, "lifecycle.cdp_https_available")) is False:
        findings.append(_finding("PKI-CDP-NO-HTTPS", source, "CRL distribution point is not reachable over HTTPS"))
    if _bool(_lookup(record, "lifecycle.ocsp_enabled")) is False:
        findings.append(_finding("PKI-OCSP-DISABLED", source, "OCSP responder is disabled"))
    if _bool(_lookup(record, "lifecycle.ocsp_sha1")) is True:
        findings.append(_finding("PKI-OCSP-SHA1", source, "OCSP responder still signs with SHA-1"))
    if _bool(_lookup(record, "lifecycle.ocsp_responder_hardened")) is False:
        findings.append(_finding("PKI-OCSP-RESPONDER-EXPOSED", source, "OCSP responder is not hardened / restricted"))
    if _bool(_lookup(record, "lifecycle.auto_enrollment_broad")) is True:
        findings.append(_finding("PKI-AUTOENROLL-BROAD", source, "auto-enrollment is scoped to broad groups"))
    if _bool(_lookup(record, "lifecycle.expired_certs_in_trust_store")) is True:
        findings.append(_finding("PKI-EXPIRED-CERT-IN-TRUST", source, "expired certificates remain in a trust store / NTAuth"))
    if _bool(_lookup(record, "lifecycle.certificate_inventory_maintained")) is False:
        findings.append(_finding("PKI-LIFECYCLE-NO-INVENTORY", source, "certificate inventory / lifecycle tracking is not maintained"))
    retention = _number(_lookup(record, "lifecycle.audit_retention_days"))
    if retention is not None and retention < 180:
        findings.append(_finding("PKI-AUDIT-RETENTION-SHORT", source, f"CA audit log retention is {retention:g} day(s)"))

    # ---- policy ----
    if _bool(_lookup(record, "policy.decommissioned_ca_still_trusted")) is True:
        findings.append(_finding("PKI-DECOMMISSIONED-CA-TRUSTED", source, "a decommissioned CA is still trusted"))
    if _bool(_lookup(record, "policy.template_changes_approved")) is False:
        findings.append(_finding("PKI-TEMPLATE-CHANGE-NO-APPROVAL", source, "template / policy changes are not approved and recorded"))
    if _bool(_lookup(record, "policy.root_rotation_plan")) is False:
        findings.append(_finding("PKI-ROOT-ROTATION-NO-PLAN", source, "no root / issuing CA rotation plan exists"))
    if _bool(_lookup(record, "policy.incident_revocation_plan")) is False:
        findings.append(_finding("PKI-REVOCATION-RUNBOOK-MISSING", source, "no incident revocation / key compromise runbook exists"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("PKI-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised PKI posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported PKI / CA posture.")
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
        print(f"check_pki_ca: {len(files)} file(s), {records_seen} record(s)")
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
