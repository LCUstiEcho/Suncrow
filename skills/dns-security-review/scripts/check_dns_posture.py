#!/usr/bin/env python3
"""Offline heuristic checks for exported DNS and domain security posture (JSON / JSONL).

Accepted input is a local export describing one DNS zone / domain or recursive resolver, a list
of posture records, or an object with a ``zones`` / ``domains`` / ``instances`` list. JSONL
files hold one posture record per line. It never sends DNS queries, never attempts zone
transfers, never changes records and never modifies input.

The schema is intentionally vendor-neutral; common flat and nested keys are accepted:

* DNSSEC: ``dnssec.signed`` / ``zone_signed``, ``dnssec.ds_in_parent`` / ``ds_in_parent``,
  ``dnssec.algorithm`` / ``dnssec_algorithm``, ``dnssec.nsec3_iterations``;
* authoritative service: ``zone_transfer`` (open / acl / closed) or ``axfr_open``,
  ``dynamic_update`` (secure / none / insecure), ``ns_count`` or ``nameservers``,
  ``ns_networks`` / ``ns_providers``;
* delegation and registrar: ``caa_present`` / ``caa``, ``registrar_lock`` /
  ``registrar.statuses``, ``expiry_days`` / ``days_to_expiry``, ``lame_delegation``;
* records hygiene: ``dangling_records`` / ``dangling_cnames``, ``wildcard``,
  ``internal_leak`` / ``internal_exposure``;
* resolver: ``role: resolver`` with ``recursion`` (open / acl / closed) or ``open_recursion``,
  ``dnssec_validation``, ``rate_limit``, ``query_logging`` and ``qname_minimization``.

Usage:
    python check_dns_posture.py --input dns-posture.json
    python check_dns_posture.py --input ./exports --json --fail-on high
    python check_dns_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no recognised record.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "null", "unset", "not set"}
TRUE_VALUES = {"1", "true", "yes", "on", "enabled"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none"}
ANY_SOURCE_RE = re.compile(r"(?<![a-z0-9])(?:any|all|0\.0\.0\.0/0|::/0)(?![a-z0-9])")
TRANSFER_OPEN = {
    "open",
    "any",
    "all",
    "unrestricted",
    "public",
    "wildcard",
    "*",
    "allow-any",
    "allow-all",
    "yes",
    "true",
}
TRANSFER_SAFE = {
    "acl",
    "restricted",
    "allow-list",
    "allowlist",
    "trusted",
    "trusted-secondaries",
    "secondaries",
    "tsig",
    "signed",
    "none",
    "deny",
    "disabled",
    "closed",
    "no",
    "false",
    "off",
}
RECURSION_OPEN = {
    "open",
    "any",
    "all",
    "unrestricted",
    "public",
    "*",
    "allow-any",
    "yes",
    "true",
    "enabled",
    "on",
}
RECURSION_SAFE = {
    "acl",
    "restricted",
    "localnets",
    "local",
    "internal",
    "trusted",
    "hosts",
    "none",
    "deny",
    "disabled",
    "closed",
    "no",
    "false",
    "off",
}
DYNAMIC_UNSAFE = {
    "insecure",
    "non-secure",
    "nonsecure",
    "non-secure-and-secure",
    "nonsecure-and-secure",
    "unrestricted",
    "open",
    "any",
    "all",
    "yes",
    "true",
    "enabled",
    "on",
}
DYNAMIC_SAFE = {
    "secure",
    "secure-only",
    "gss-tsig",
    "tsig",
    "signed",
    "restricted",
    "acl",
    "none",
    "disabled",
    "off",
    "no",
    "false",
}
WEAK_ALGORITHMS = {
    "1",
    "3",
    "5",
    "6",
    "7",
    "12",
    "rsamd5",
    "rsa-md5",
    "dsa",
    "dsa-nsec3-sha1",
    "dsa-nsec3",
    "rsasha1",
    "rsa-sha1",
    "rsasha1-nsec3-sha1",
    "rsa-sha1-nsec3-sha1",
    "rsasha1nsec3sha1",
    "eccgost",
    "ecc-gost",
    "gost",
}
RESOLVER_ROLES = {"resolver", "recursive", "recursor"}
DOMAIN_ROLES = {"zone", "domain", "authoritative", "registrar", "auth"}
RESOLVER_HINT_KEYS = (
    "recursion",
    "allow_recursion",
    "recursion_policy",
    "open_recursion",
    "open_resolver",
    "dnssec_validation",
    "dnssec_validating",
    "validate_dnssec",
    "qname_minimization",
    "qname_minimisation",
    "query_logging",
    "query_log",
    "log_queries",
)
DOMAIN_HINT_KEYS = (
    "zone_signed",
    "dnssec_signed",
    "signed",
    "ds_in_parent",
    "ds_present",
    "has_ds",
    "zone_transfer",
    "axfr_open",
    "allow_transfer",
    "dynamic_update",
    "dynamic_updates",
    "ns_count",
    "nameservers",
    "ns_servers",
    "ns_networks",
    "ns_providers",
    "caa",
    "caa_present",
    "registrar_lock",
    "transfer_lock",
    "expiry_days",
    "days_to_expiry",
    "domain_expiry_days",
    "dangling_records",
    "dangling_cnames",
    "wildcard",
    "wildcard_records",
    "lame_delegation",
    "internal_leak",
    "internal_exposure",
    "nsec3_iterations",
    "dnssec_algorithm",
    "signing_algorithm",
    "dnskey_algorithm",
)
RECORD_KEYS = {
    "role",
    "kind",
    "type",
    "dnssec",
    "resolver",
    "authoritative",
    "registrar",
    "record_hygiene",
    "hygiene",
    "delegation",
    "dns",
    "records",
    "settings",
    *RESOLVER_HINT_KEYS,
    *DOMAIN_HINT_KEYS,
}

RULES = {
    "DNS-PUBLIC-RECURSION": ("high", "recursive resolver allows queries from any source (open recursion)"),
    "DNS-ZONE-TRANSFER-OPEN": ("high", "zone transfer (AXFR / IXFR) is allowed from any source"),
    "DNS-DYNAMIC-UPDATE-INSECURE": ("high", "dynamic DNS updates are enabled without TSIG / GSS-TSIG"),
    "DNS-DNSSEC-DS-MISSING": ("high", "zone is signed but no DS record is published in the parent zone"),
    "DNS-DNSSEC-DS-ORPHAN": ("high", "parent publishes DS but the zone is not signed (bogus delegation)"),
    "DNS-DNSSEC-UNSIGNED": ("medium", "zone is not signed with DNSSEC"),
    "DNS-DNSSEC-WEAK-ALGORITHM": ("medium", "DNSSEC signing algorithm is weak or deprecated (MD5 / SHA-1 / DSA / GOST)"),
    "DNS-DNSSEC-NO-VALIDATION": ("medium", "recursive resolver does not validate DNSSEC"),
    "DNS-DNSSEC-NSEC3-ITERATIONS": ("low", "NSEC3 iteration count is higher than 100 (RFC 9276 recommends 0)"),
    "DNS-NS-SINGLE": ("high", "zone has fewer than two authoritative nameservers"),
    "DNS-NS-CONCENTRATED": ("low", "all authoritative nameservers are in a single network or provider"),
    "DNS-CAA-MISSING": ("low", "no CAA record restricts which CAs may issue certificates"),
    "DNS-DANGLING-RECORD": ("high", "dangling CNAME / NS / cloud target records can enable subdomain takeover"),
    "DNS-LAME-DELEGATION": ("medium", "delegated nameserver is lame or missing glue"),
    "DNS-WILDCARD-RECORD": ("low", "wildcard record present; confirm dangling targets cannot be claimed"),
    "DNS-INTERNAL-EXPOSURE": ("medium", "public zone exposes internal hostnames or private addresses"),
    "DNS-REGISTRAR-LOCK-OFF": ("medium", "registrar transfer lock is not enabled"),
    "DNS-DOMAIN-EXPIRY-SOON": ("medium", "domain expires within 30 days (high within 7 days)"),
    "DNS-RATE-LIMIT-OFF": ("low", "response rate limiting (RRL) is disabled"),
    "DNS-QUERY-LOGGING-OFF": ("low", "DNS query logging is disabled"),
    "DNS-QNAME-MINIMIZATION-OFF": ("low", "QNAME minimisation is disabled on the resolver"),
    "DNS-INCOMPLETE-POSTURE": ("info", "one or more core DNS posture fields are missing or unknown"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _norm_key(key: object) -> str:
    return re.sub(r"[^a-z0-9]+", "_", str(key).strip().lower()).strip("_")


def _mapping(value: object) -> dict:
    return value if isinstance(value, dict) else {}


def _get(mapping: object, *keys: str):
    if not isinstance(mapping, dict):
        return None
    normalised = {_norm_key(key): value for key, value in mapping.items()}
    for key in keys:
        candidate = _norm_key(key)
        if candidate in normalised:
            return normalised[candidate]
    return None


def _as_list(value: object) -> list:
    if isinstance(value, list):
        return value
    if value is None:
        return []
    return [value]


def _text(value: object) -> str:
    return "" if value is None else str(value).strip()


def _token(value: object) -> str:
    return re.sub(r"[\s_]+", "-", _text(value).lower()).strip("-")


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if value == 1:
            return True
        if value == 0:
            return False
        return None
    text = _text(value).lower()
    if text in UNKNOWN_VALUES:
        return None
    if text in TRUE_VALUES:
        return True
    if text in FALSE_VALUES:
        return False
    return None


def _first_bool(containers: list[object] | tuple[object, ...], keys: tuple[str, ...]) -> bool | None:
    for container in containers:
        for key in keys:
            flag = _bool(_get(container, key))
            if flag is not None:
                return flag
    return None


def _values(value: object) -> list[str]:
    return [text for item in _as_list(value) if (text := _text(item))]


def _integer(value: object) -> int | None:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    text = _text(value)
    if not text or text.lower() in UNKNOWN_VALUES:
        return None
    try:
        return int(text)
    except ValueError:
        return None


def _count_value(value: object) -> int | None:
    if isinstance(value, bool):
        return 1 if value else 0
    if isinstance(value, (list, dict)):
        return len(value)
    number = _integer(value)
    if number is not None:
        return number
    token = _text(value).lower()
    if token in UNKNOWN_VALUES:
        return None
    if token in TRUE_VALUES:
        return 1
    if token in FALSE_VALUES:
        return 0
    return 1


def _presence(value: object) -> bool | None:
    if value is None:
        return None
    if isinstance(value, bool):
        return value
    if isinstance(value, (list, dict)):
        return len(value) > 0
    token = _text(value).lower()
    if token in UNKNOWN_VALUES:
        return None
    if token in TRUE_VALUES:
        return True
    if token in FALSE_VALUES:
        return False
    return True


def _has_any(container: object, keys: tuple[str, ...]) -> bool:
    return any(_get(container, key) is not None for key in keys)


def _first_count(containers: list[object] | tuple[object, ...], keys: tuple[str, ...]) -> int | None:
    for container in containers:
        for key in keys:
            value = _get(container, key)
            if value is None:
                continue
            count = _count_value(value)
            if count is not None:
                return count
    return None


def _first_group_count(containers: list[object] | tuple[object, ...], keys: tuple[str, ...]) -> int | None:
    for container in containers:
        for key in keys:
            value = _get(container, key)
            if value is None:
                continue
            if isinstance(value, list):
                tokens = {_text(item).lower() for item in value if _text(item)}
                return len(tokens)
            count = _count_value(value)
            if count is not None:
                return count
    return None


def _first_integer(containers: list[object] | tuple[object, ...], keys: tuple[str, ...]) -> int | None:
    for container in containers:
        for key in keys:
            value = _integer(_get(container, key))
            if value is not None:
                return value
    return None


def _ns_count(containers: list[object] | tuple[object, ...]) -> int | None:
    for container in containers:
        count = _integer(_get(container, "ns_count", "nameserver_count"))
        if count is not None:
            return count
    for container in containers:
        value = _get(container, "nameservers", "ns_servers", "name_servers", "ns")
        if value is None:
            continue
        if isinstance(value, str):
            items = [item for item in re.split(r"[,\s]+", value.strip()) if item]
            if items:
                return len(items)
        elif isinstance(value, list):
            return len(value)
    return None


def _record_kind(record: dict, containers: dict[str, dict]) -> str:
    role = _text(_get(record, "role", "kind", "type")).lower()
    if role in RESOLVER_ROLES:
        return "resolver"
    if role in DOMAIN_ROLES:
        return "domain"
    resolver_hint = _has_any(record, RESOLVER_HINT_KEYS) or _has_any(containers["resolver"], RESOLVER_HINT_KEYS)
    domain_hint = any(
        _has_any(container, DOMAIN_HINT_KEYS)
        for container in (
            record,
            containers["dnssec"],
            containers["authoritative"],
            containers["registrar"],
            containers["hygiene"],
            containers["delegation"],
        )
    )
    if resolver_hint and not domain_hint:
        return "resolver"
    return "domain"


def _zone_transfer_state(containers: tuple[object, ...]) -> str | None:
    flag = _first_bool(containers, ("axfr_open", "zone_transfer_open", "open_zone_transfer"))
    if flag is True:
        return "open"
    if flag is False:
        return "safe"
    for container in containers:
        for key in ("zone_transfer", "allow_transfer", "axfr", "ixfr", "transfer_policy", "axfr_policy"):
            value = _get(container, key)
            if value is None:
                continue
            if isinstance(value, bool):
                return "open" if value else "safe"
            if isinstance(value, list):
                tokens = [_token(item) for item in _values(value)]
                if any(token in TRANSFER_OPEN for token in tokens):
                    return "open"
                return "safe" if tokens else None
            token = _token(value)
            if token in UNKNOWN_VALUES:
                continue
            if token in TRANSFER_OPEN:
                return "open"
            if token in TRANSFER_SAFE:
                return "safe"
            if ANY_SOURCE_RE.search(token):
                return "open"
            return "safe"
    return None


def _recursion_state(containers: tuple[object, ...]) -> str | None:
    flag = _first_bool(containers, ("open_recursion", "open_resolver", "recursion_open"))
    if flag is True:
        return "open"
    if flag is False:
        return "safe"
    for container in containers:
        for key in ("recursion", "allow_recursion", "recursion_policy"):
            value = _get(container, key)
            if value is None:
                continue
            if isinstance(value, bool):
                return "open" if value else "safe"
            if isinstance(value, list):
                tokens = [_token(item) for item in _values(value)]
                if any(token in RECURSION_OPEN for token in tokens):
                    return "open"
                return "safe" if tokens else None
            token = _token(value)
            if token in UNKNOWN_VALUES:
                continue
            if token in RECURSION_OPEN:
                return "open"
            if token in RECURSION_SAFE:
                return "safe"
            if ANY_SOURCE_RE.search(token):
                return "open"
            return "safe"
    return None


def _dynamic_update_state(containers: tuple[object, ...]) -> str | None:
    for container in containers:
        for key in ("dynamic_update", "dynamic_updates", "allow_update", "update_policy", "dynamic_dns"):
            value = _get(container, key)
            if value is None:
                continue
            if isinstance(value, bool):
                if not value:
                    return "safe"
                secure = _first_bool(
                    containers,
                    ("tsig", "gss_tsig", "secure_dynamic_update", "signed_updates", "secure_updates", "use_tsig"),
                )
                return "safe" if secure is True else "insecure"
            if isinstance(value, list):
                tokens = [_token(item) for item in _values(value)]
                if any(token in DYNAMIC_UNSAFE for token in tokens):
                    return "insecure"
                return "safe" if tokens else None
            token = _token(value)
            if token in UNKNOWN_VALUES:
                continue
            if token in DYNAMIC_UNSAFE:
                return "insecure"
            if token in DYNAMIC_SAFE:
                return "safe"
            if "nonsecure" in token or "non-secure" in token:
                return "insecure"
            if "secure" in token or "tsig" in token:
                return "safe"
            return "safe"
    return None


def _dnssec_signed(dnssec: dict, record: dict) -> bool | None:
    return _first_bool([dnssec, record], ("zone_signed", "dnssec_signed", "dnssec_enabled", "signed"))


def _ds_in_parent(dnssec: dict, record: dict) -> bool | None:
    for container in (dnssec, record):
        value = _get(container, "ds_in_parent", "ds_present", "has_ds", "parent_ds", "ds")
        present = _presence(value)
        if present is not None:
            return present
    return None


def _dnssec_algorithm(dnssec: dict, record: dict) -> str:
    for container in (dnssec, record):
        value = _get(container, "algorithm", "dnssec_algorithm", "signing_algorithm", "dnskey_algorithm", "key_algorithm")
        if value is None or isinstance(value, (list, dict, bool)):
            continue
        token = _token(value)
        if token and token not in UNKNOWN_VALUES:
            return token
    return ""


def _caa_present(record: dict, dnssec: dict) -> bool | None:
    for container in (record, dnssec):
        present = _presence(_get(container, "caa_present", "has_caa", "caa"))
        if present is not None:
            return present
    return None


def _registrar_lock(record: dict, registrar: dict) -> bool | None:
    direct = _first_bool(
        [registrar],
        ("lock", "registrar_lock", "transfer_lock", "client_transfer_prohibited", "domain_lock", "registry_lock"),
    )
    if direct is not None:
        return direct
    direct = _first_bool(
        [record],
        ("registrar_lock", "transfer_lock", "client_transfer_prohibited", "domain_lock", "registry_lock"),
    )
    if direct is not None:
        return direct
    for container in (registrar, record):
        parts: list[str] = []
        for key in ("lock", "registrar_lock", "transfer_lock", "status", "statuses", "domain_status", "epp_status"):
            parts.extend(_values(_get(container, key)))
        raw = " ".join(parts).lower()
        if "clienttransferprohibited" in raw or "registrylock" in raw:
            return True
    for container in (registrar, record):
        statuses = _values(_get(container, "statuses", "domain_status", "status", "epp_status"))
        if statuses:
            tokens = [item.lower() for item in statuses]
            return any("clienttransferprohibited" in token or "registrylock" in token for token in tokens)
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    dnssec = _mapping(_get(record, "dnssec"))
    resolver = _mapping(_get(record, "resolver"))
    authoritative = _mapping(_get(record, "authoritative"))
    registrar = _mapping(_get(record, "registrar"))
    hygiene = _mapping(_get(record, "record_hygiene", "hygiene"))
    delegation = _mapping(_get(record, "delegation"))
    records_map = _mapping(_get(record, "records"))
    dns_map = _mapping(_get(record, "dns"))
    kind = _record_kind(
        record,
        {
            "dnssec": dnssec,
            "resolver": resolver,
            "authoritative": authoritative,
            "registrar": registrar,
            "hygiene": hygiene,
            "delegation": delegation,
        },
    )
    missing: list[str] = []

    ns_count = _ns_count((record, authoritative, delegation, dns_map))
    if ns_count is None:
        if kind == "domain":
            missing.append("ns_count")
    elif ns_count < 2:
        findings.append(
            Finding("DNS-NS-SINGLE", "high", source, f"{ns_count} authoritative nameserver(s) reported; at least two are expected")
        )
    else:
        networks = _first_group_count((record, authoritative, delegation, dns_map), ("ns_networks", "nameserver_networks", "network_count"))
        providers = _first_group_count((record, authoritative, delegation, dns_map), ("ns_providers", "nameserver_providers", "provider_count"))
        if networks == 1 or providers == 1:
            detail = "network" if networks == 1 else "provider"
            findings.append(Finding("DNS-NS-CONCENTRATED", "low", source, f"{ns_count} nameservers share a single {detail}"))

    transfer = _zone_transfer_state((record, authoritative, dns_map))
    if transfer is None:
        if kind == "domain":
            missing.append("zone_transfer")
    elif transfer == "open":
        findings.append(Finding("DNS-ZONE-TRANSFER-OPEN", "high", source, "zone transfer (AXFR / IXFR) is allowed from any source"))

    update = _dynamic_update_state((record, authoritative, dns_map))
    if update == "insecure":
        findings.append(Finding("DNS-DYNAMIC-UPDATE-INSECURE", "high", source, "dynamic updates are enabled without TSIG / GSS-TSIG"))

    signed = _dnssec_signed(dnssec, record)
    ds = _ds_in_parent(dnssec, record)
    if signed is None:
        if kind == "domain":
            missing.append("zone_signed")
    elif signed is False:
        findings.append(Finding("DNS-DNSSEC-UNSIGNED", "medium", source, "zone is not signed with DNSSEC"))
        if ds is True:
            findings.append(Finding("DNS-DNSSEC-DS-ORPHAN", "high", source, "parent publishes DS but the zone is unsigned"))
    else:
        if ds is False:
            findings.append(
                Finding("DNS-DNSSEC-DS-MISSING", "high", source, "zone is signed but no DS record is published in the parent zone")
            )
        elif ds is None and kind == "domain":
            missing.append("ds_in_parent")

    algorithm = _dnssec_algorithm(dnssec, record)
    if algorithm in WEAK_ALGORITHMS and signed is not False:
        findings.append(
            Finding("DNS-DNSSEC-WEAK-ALGORITHM", "medium", source, f"DNSSEC signing algorithm is weak or deprecated: {algorithm}")
        )

    iterations = _first_integer((dnssec, record), ("nsec3_iterations", "nsec3_iteration_count", "nsec3_iterations_count"))
    if iterations is not None and iterations > 100:
        findings.append(
            Finding("DNS-DNSSEC-NSEC3-ITERATIONS", "low", source, f"NSEC3 iterations={iterations} (RFC 9276 recommends 0)")
        )

    validation = _first_bool(
        (resolver, dnssec, record), ("dnssec_validation", "dnssec_validating", "validate_dnssec", "validation", "validating")
    )
    if kind == "resolver":
        if validation is None:
            missing.append("dnssec_validation")
        elif not validation:
            findings.append(Finding("DNS-DNSSEC-NO-VALIDATION", "medium", source, "resolver export does not enable DNSSEC validation"))

    caa = _caa_present(record, dnssec)
    if caa is False:
        findings.append(Finding("DNS-CAA-MISSING", "low", source, "no CAA record restricts which CAs may issue certificates"))

    dangling = _first_count(
        (hygiene, delegation, record, records_map, dns_map),
        ("dangling_records", "dangling_cnames", "dangling_delegations", "dangling", "subdomain_takeover_candidates"),
    )
    if dangling is not None and dangling > 0:
        findings.append(
            Finding("DNS-DANGLING-RECORD", "high", source, f"{dangling} dangling record candidate(s); review for subdomain takeover")
        )

    lame = _first_count((delegation, hygiene, record, dns_map), ("lame_delegation", "lame_delegations", "lame"))
    if lame is not None and lame > 0:
        findings.append(Finding("DNS-LAME-DELEGATION", "medium", source, "delegation is marked lame or missing glue"))

    wildcard = _first_count((hygiene, record, records_map, dns_map), ("wildcard_records", "wildcard", "wildcard_record", "wildcard_dns"))
    if wildcard is not None and wildcard > 0:
        findings.append(
            Finding("DNS-WILDCARD-RECORD", "low", source, "wildcard record present; confirm dangling targets cannot be claimed")
        )

    leak = _first_count(
        (hygiene, record, records_map, dns_map),
        ("internal_leak", "internal_exposure", "public_internal_hosts", "internal_hosts_exposed"),
    )
    if leak is not None and leak > 0:
        findings.append(
            Finding("DNS-INTERNAL-EXPOSURE", "medium", source, "public zone exposes internal hostnames or private addresses")
        )

    lock = _registrar_lock(record, registrar)
    if lock is False:
        findings.append(Finding("DNS-REGISTRAR-LOCK-OFF", "medium", source, "registrar transfer lock is not enabled"))

    expiry = _first_integer((registrar, record), ("expiry_days", "days_to_expiry", "domain_expiry_days", "expires_in_days"))
    if expiry is not None:
        if expiry <= 7:
            findings.append(Finding("DNS-DOMAIN-EXPIRY-SOON", "high", source, f"domain expires in {expiry} day(s)"))
        elif expiry <= 30:
            findings.append(Finding("DNS-DOMAIN-EXPIRY-SOON", "medium", source, f"domain expires in {expiry} day(s)"))

    recursion = _recursion_state((record, resolver, dns_map))
    if kind == "resolver" and recursion is None:
        missing.append("recursion")
    if recursion == "open":
        findings.append(
            Finding("DNS-PUBLIC-RECURSION", "high", source, "recursive resolver allows queries from any source (open recursion)")
        )

    rate_limit = _first_bool((resolver, authoritative, record), ("rate_limit", "rate_limiting", "response_rate_limiting", "rrl"))
    if kind == "resolver" and rate_limit is None:
        missing.append("rate_limit")
    if rate_limit is False:
        findings.append(Finding("DNS-RATE-LIMIT-OFF", "low", source, "response rate limiting (RRL) is disabled"))

    query_logging = _first_bool((resolver, authoritative, record), ("query_logging", "query_log", "log_queries"))
    if query_logging is False:
        findings.append(Finding("DNS-QUERY-LOGGING-OFF", "low", source, "DNS query logging is disabled"))

    qname = _first_bool((resolver, record), ("qname_minimization", "qname_minimisation"))
    if qname is False:
        findings.append(Finding("DNS-QNAME-MINIMIZATION-OFF", "low", source, "QNAME minimisation is disabled"))

    if missing:
        unique_missing = list(dict.fromkeys(missing))
        findings.append(Finding("DNS-INCOMPLETE-POSTURE", "info", source, "missing/unknown: " + ", ".join(unique_missing)))
    return findings


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if not isinstance(document, dict):
        return None
    for key in ("zones", "domains", "instances"):
        value = _get(document, key)
        if isinstance(value, list):
            records = [item for item in value if isinstance(item, dict)]
            return records or None
    if any(_get(document, key) is not None for key in RECORD_KEYS):
        return [document]
    return None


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
                and candidate.suffix.lower() in {".json", ".jsonl"}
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
                errors.append(f"{label}: no recognised DNS posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported DNS and domain security posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:32} {severity:6} {description}")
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
        print(f"check_dns_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:32} {item.source}")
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
