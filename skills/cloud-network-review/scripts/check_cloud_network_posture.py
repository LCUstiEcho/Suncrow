#!/usr/bin/env python3
"""Offline heuristic checks for exported cloud network exposure posture.

Accepted input is a local JSON / JSONL posture export for one cloud network, VPC, VNet or
landing zone. The record is vendor-neutral and accepts common flat or nested keys::

    {
      "network": "prod-vpc",
      "provider": "aws",
      "environment": "production",
      "network_posture": {
        "default_vpc": false,
        "flow_logs": true,
        "flow_logs_encrypted": true,
        "dns_logging": true,
        "ipv6_exposure_reviewed": true,
        "peering_allows_untrusted": false,
        "transit_gateway_open": false,
        "private_endpoints_enabled": true,
        "firewall_default_allow": false,
        "unassociated_public_ips": 0
      },
      "ingress_rules": [
        {
          "name": "https-public",
          "protocol": "tcp",
          "from_port": 443,
          "to_port": 443,
          "cidr": "0.0.0.0/0",
          "description": "public web"
        }
      ],
      "egress_rules": [
        {"name": "https-egress", "protocol": "tcp", "from_port": 443, "to_port": 443, "cidr": "0.0.0.0/0"}
      ],
      "load_balancers": [
        {
          "name": "public-api",
          "scheme": "internet-facing",
          "tls_enabled": true,
          "waf_enabled": true,
          "access_logs": true,
          "deletion_protection": true,
          "drop_invalid_headers": true
        }
      ],
      "exposure": {
        "database_public": false,
        "storage_public": false,
        "kubernetes_api_public": false,
        "management_console_public": false,
        "bastion_public": false,
        "metadata_service_v2_required": true
      }
    }

The script only reads local exports. It never calls a cloud API, reads security groups or
route tables remotely, scans ports, sends packets, queries metadata endpoints or changes
any configuration. Findings are heuristic candidates for a human reviewer who also checks
the provider console and routing context.

Usage:
    python check_cloud_network_posture.py --input cloud-network.json
    python check_cloud_network_posture.py --input ./exports --json --fail-on high
    python check_cloud_network_posture.py --list-rules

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

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "restricted", "private"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "public", "open", "any", "allow"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
WORLD_CIDRS = {"0.0.0.0/0", "::/0", "*", "any", "0.0.0.0", "internet", "all"}
PUBLIC_SCHEMES = {"internet-facing", "public", "external"}
ALL_PROTOCOLS = {"all", "-1", "any", "*", "any-protocol"}

ADMIN_PORTS = {
    22,
    23,
    1521,
    1433,
    2181,
    2375,
    2376,
    2379,
    2380,
    3306,
    3389,
    5432,
    5672,
    5900,
    5985,
    5986,
    6379,
    6443,
    8200,
    8500,
    9000,
    9092,
    9200,
    9300,
    10250,
    10255,
    11211,
    15672,
    27017,
}
SENSITIVE_PORTS = {21, 25, 53, 110, 143, 389, 445, 636, 993, 995, 2049, 4369, 7001, 8080, 8081, 8443, 8888, 9090}

WRAPPER_KEYS = ("records", "networks", "accounts", "vpcs", "vpc_networks", "cloud_networks")
RECORD_HINTS = {
    "network",
    "network_posture",
    "ingress_rules",
    "egress_rules",
    "load_balancers",
    "exposure",
    "provider",
    "account",
}

RULES = {
    "CNET-INGRESS-WORLD": (
        "high",
        "ingress rule allows traffic from 0.0.0.0/0 or ::/0",
    ),
    "CNET-INGRESS-ALL-PORTS": (
        "high",
        "world-open ingress rule allows all protocols or the full port range",
    ),
    "CNET-INGRESS-ADMIN-PORT": (
        "high",
        "world-open ingress rule exposes an administrative, management or database port",
    ),
    "CNET-INGRESS-SENSITIVE-PORT": (
        "medium",
        "world-open ingress rule exposes a commonly attacked service port",
    ),
    "CNET-INGRESS-WIDE-RANGE": (
        "medium",
        "world-open ingress rule spans a wide port range",
    ),
    "CNET-EGRESS-WORLD": (
        "medium",
        "egress rule allows unrestricted outbound access to the internet",
    ),
    "CNET-DEFAULT-NETWORK": (
        "medium",
        "the default VPC / virtual network is used for production workloads",
    ),
    "CNET-FLOW-LOGS-OFF": (
        "medium",
        "VPC / VNet flow logs are disabled",
    ),
    "CNET-FLOW-LOGS-UNENCRYPTED": (
        "low",
        "flow logs are not encrypted at rest",
    ),
    "CNET-DNS-LOGGING-OFF": (
        "low",
        "DNS query logging is disabled",
    ),
    "CNET-IPV6-UNREVIEWED": (
        "low",
        "IPv6 exposure has not been reviewed",
    ),
    "CNET-PEERING-OPEN": (
        "medium",
        "VPC peering trusts untrusted networks or allows all traffic",
    ),
    "CNET-TRANSIT-OPEN": (
        "medium",
        "transit gateway / shared network is open to untrusted attachments",
    ),
    "CNET-PRIVATE-ENDPOINT-MISSING": (
        "low",
        "private endpoint / PrivateLink access is not enabled for internal services",
    ),
    "CNET-LB-PUBLIC-NO-TLS": (
        "high",
        "internet-facing load balancer listener has no TLS",
    ),
    "CNET-LB-PUBLIC-NO-WAF": (
        "medium",
        "internet-facing load balancer has no WAF or edge protection",
    ),
    "CNET-LB-NO-ACCESS-LOGS": (
        "low",
        "load balancer access logging is disabled",
    ),
    "CNET-LB-NO-DELETION-PROTECTION": (
        "low",
        "load balancer deletion protection is disabled",
    ),
    "CNET-LB-NO-DROP-INVALID": (
        "low",
        "load balancer does not drop invalid header fields",
    ),
    "CNET-DB-PUBLIC": (
        "high",
        "database endpoint is publicly reachable",
    ),
    "CNET-STORAGE-PUBLIC": (
        "high",
        "storage endpoint is publicly reachable",
    ),
    "CNET-K8S-API-PUBLIC": (
        "high",
        "Kubernetes API server is publicly reachable",
    ),
    "CNET-MGMT-CONSOLE-PUBLIC": (
        "high",
        "management console or admin UI is publicly reachable",
    ),
    "CNET-BASTION-PUBLIC": (
        "medium",
        "bastion host is publicly reachable",
    ),
    "CNET-IMDS-LEGACY": (
        "medium",
        "instance metadata service v2 is not required",
    ),
    "CNET-FIREWALL-DEFAULT-ALLOW": (
        "medium",
        "network firewall / security policy defaults to allow",
    ),
    "CNET-PUBLIC-IP-UNASSOCIATED": (
        "low",
        "unassociated public IP addresses are allocated",
    ),
    "CNET-INCOMPLETE-POSTURE": (
        "info",
        "one or more core cloud-network posture fields are missing or unknown",
    ),
}

REQUIRED_CORE = (
    ("network_posture.default_vpc", ("network_posture.default_vpc",)),
    ("network_posture.flow_logs", ("network_posture.flow_logs",)),
    ("ingress_rules", ("ingress_rules", "ingress")),
    ("exposure", ("exposure",)),
)

EXPOSURE_RULES = (
    ("CNET-DB-PUBLIC", ("exposure.database_public", "exposure.db_public"), "database endpoint"),
    ("CNET-STORAGE-PUBLIC", ("exposure.storage_public", "exposure.object_storage_public"), "storage endpoint"),
    ("CNET-K8S-API-PUBLIC", ("exposure.kubernetes_api_public", "exposure.k8s_api_public"), "Kubernetes API server"),
    ("CNET-MGMT-CONSOLE-PUBLIC", ("exposure.management_console_public", "exposure.admin_ui_public"), "management console"),
    ("CNET-BASTION-PUBLIC", ("exposure.bastion_public",), "bastion host"),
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
        if low in TRUE_VALUES:
            return True
        if low in FALSE_VALUES:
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


def _int(value: object) -> int | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return int(value)
    if isinstance(value, str):
        try:
            return int(float(value.strip()))
        except ValueError:
            return None
    return None


def _cidrs(rule: dict) -> list[str]:
    values: list[str] = []
    for key in ("cidr", "cidrs", "source", "sources", "source_cidr", "source_cidrs", "ip_ranges", "remote"):
        raw = rule.get(key)
        if isinstance(raw, str) and raw.strip():
            values.extend(part.strip() for part in raw.split(",") if part.strip())
        elif isinstance(raw, (list, tuple)):
            values.extend(str(part).strip() for part in raw if str(part).strip())
    return values


def _is_world(rule: dict) -> bool:
    if _bool(rule.get("allow_all")) is True:
        return True
    return any(cidr.lower() in WORLD_CIDRS for cidr in _cidrs(rule))


def _is_all_ports(rule: dict) -> bool:
    if _bool(rule.get("allow_all")) is True or _bool(rule.get("all_ports")) is True:
        return True
    protocol = str(rule.get("protocol", "")).strip().lower()
    if protocol in ALL_PROTOCOLS:
        return True
    port = str(rule.get("port", "")).strip().lower()
    if port in {"all", "*", "-1", "any", "0-65535"}:
        return True
    start = _int(rule.get("from_port"))
    end = _int(rule.get("to_port"))
    if start is None and end is None:
        single = _int(rule.get("port"))
        if single is None:
            return True
        start = end = single
    if start is None:
        start = end
    if end is None:
        end = start
    return start is not None and end is not None and start <= 0 and end >= 65535


def _port_range(rule: dict) -> tuple[int, int] | None:
    start = _int(rule.get("from_port"))
    end = _int(rule.get("to_port"))
    single = _int(rule.get("port"))
    if start is None and single is not None:
        start = single
    if end is None and single is not None:
        end = single
    if start is None and end is None:
        return None
    if start is None:
        start = end
    if end is None:
        end = start
    return int(start), int(end)  # type: ignore[arg-type]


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


def _analyse_ingress(rule: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    if not _is_world(rule):
        return findings
    label = _text(rule.get("name") or rule.get("id") or rule.get("rule")) or "unnamed ingress rule"
    cidr_text = ", ".join(_cidrs(rule)) or "allow_all"
    findings.append(
        _finding("CNET-INGRESS-WORLD", source, f"ingress rule {label!r} is open to the internet ({cidr_text})")
    )
    if _is_all_ports(rule):
        findings.append(
            _finding(
                "CNET-INGRESS-ALL-PORTS",
                source,
                f"ingress rule {label!r} is world-open for all protocols / the full port range",
            )
        )
        return findings
    ports = _port_range(rule)
    if ports is None:
        findings.append(
            _finding("CNET-INGRESS-ALL-PORTS", source, f"ingress rule {label!r} has no port restriction")
        )
        return findings
    start, end = ports
    exposed = set(range(max(start, 0), min(end, 65535) + 1))
    admin = sorted(exposed & ADMIN_PORTS)
    if admin:
        findings.append(
            _finding(
                "CNET-INGRESS-ADMIN-PORT",
                source,
                f"world-open rule {label!r} exposes admin / management / database port(s): "
                + ", ".join(str(port) for port in admin[:12]),
            )
        )
    sensitive = sorted(exposed & SENSITIVE_PORTS)
    if sensitive:
        findings.append(
            _finding(
                "CNET-INGRESS-SENSITIVE-PORT",
                source,
                f"world-open rule {label!r} exposes sensitive service port(s): "
                + ", ".join(str(port) for port in sensitive[:12]),
            )
        )
    if not admin and not sensitive and (end - start) > 100:
        findings.append(
            _finding(
                "CNET-INGRESS-WIDE-RANGE",
                source,
                f"world-open rule {label!r} spans a wide port range {start}-{end}",
            )
        )
    return findings


def _analyse_egress(rule: dict, source: str) -> list[Finding]:
    if not _is_world(rule):
        return []
    if _is_all_ports(rule) or _port_range(rule) is None:
        label = _text(rule.get("name") or rule.get("id") or rule.get("rule")) or "unnamed egress rule"
        return [
            _finding(
                "CNET-EGRESS-WORLD",
                source,
                f"egress rule {label!r} allows unrestricted outbound access to the internet",
            )
        ]
    return []


def _analyse_lb(lb: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    name = _text(lb.get("name") or lb.get("id")) or "unnamed load balancer"
    scheme = _text(lb.get("scheme") or lb.get("type") or lb.get("visibility")).lower()
    public = scheme in PUBLIC_SCHEMES
    if public and _bool(lb.get("tls_enabled", lb.get("tls"))) is False:
        findings.append(
            _finding("CNET-LB-PUBLIC-NO-TLS", source, f"internet-facing load balancer {name!r} has TLS disabled")
        )
    if public and _bool(lb.get("waf_enabled", lb.get("waf"))) is False:
        findings.append(
            _finding("CNET-LB-PUBLIC-NO-WAF", source, f"internet-facing load balancer {name!r} has no WAF enabled")
        )
    if _bool(lb.get("access_logs", lb.get("access_logging"))) is False:
        findings.append(
            _finding("CNET-LB-NO-ACCESS-LOGS", source, f"load balancer {name!r} has access logging disabled")
        )
    if _bool(lb.get("deletion_protection")) is False:
        findings.append(
            _finding(
                "CNET-LB-NO-DELETION-PROTECTION",
                source,
                f"load balancer {name!r} has deletion protection disabled",
            )
        )
    if _bool(lb.get("drop_invalid_headers")) is False:
        findings.append(
            _finding(
                "CNET-LB-NO-DROP-INVALID",
                source,
                f"load balancer {name!r} does not drop invalid header fields",
            )
        )
    return findings


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    environment = _text(_lookup(record, "environment", "env")).lower()
    production = environment in PRODUCTION_VALUES or environment == ""

    if _bool(_lookup(record, "network_posture.default_vpc", "network_posture.default_network")) is True:
        findings.append(
            _finding("CNET-DEFAULT-NETWORK", source, "production workloads use the default VPC / virtual network")
        )
    flow_logs = _bool(_lookup(record, "network_posture.flow_logs", "network_posture.flow_logging"))
    if flow_logs is False:
        findings.append(_finding("CNET-FLOW-LOGS-OFF", source, "flow logs are disabled"))
    if flow_logs is not False and _bool(_lookup(record, "network_posture.flow_logs_encrypted")) is False:
        findings.append(_finding("CNET-FLOW-LOGS-UNENCRYPTED", source, "flow logs are not encrypted at rest"))
    if _bool(_lookup(record, "network_posture.dns_logging", "network_posture.dns_query_logging")) is False:
        findings.append(_finding("CNET-DNS-LOGGING-OFF", source, "DNS query logging is disabled"))
    if _bool(_lookup(record, "network_posture.ipv6_exposure_reviewed")) is False:
        findings.append(_finding("CNET-IPV6-UNREVIEWED", source, "IPv6 exposure has not been reviewed"))
    if (
        _bool(_lookup(record, "network_posture.peering_allows_untrusted", "network_posture.peering_open")) is True
        or _bool(_lookup(record, "network_posture.cross_account_peering_unrestricted")) is True
    ):
        findings.append(
            _finding("CNET-PEERING-OPEN", source, "VPC peering trusts untrusted networks or allows all traffic")
        )
    if _bool(_lookup(record, "network_posture.transit_gateway_open")) is True:
        findings.append(
            _finding("CNET-TRANSIT-OPEN", source, "transit gateway / shared network is open to untrusted attachments")
        )
    if _bool(_lookup(record, "network_posture.private_endpoints_enabled")) is False:
        findings.append(
            _finding(
                "CNET-PRIVATE-ENDPOINT-MISSING",
                source,
                "private endpoints / PrivateLink are not enabled for internal services",
            )
        )
    if _bool(_lookup(record, "network_posture.firewall_default_allow")) is True:
        findings.append(
            _finding("CNET-FIREWALL-DEFAULT-ALLOW", source, "network firewall / security policy defaults to allow")
        )
    unassociated = _int(_lookup(record, "network_posture.unassociated_public_ips"))
    if unassociated is not None and unassociated > 0:
        findings.append(
            _finding(
                "CNET-PUBLIC-IP-UNASSOCIATED",
                source,
                f"{unassociated} unassociated public IP address(es) are allocated",
            )
        )

    ingress = _lookup(record, "ingress_rules", "ingress")
    if isinstance(ingress, list):
        for index, rule in enumerate(ingress, start=1):
            if isinstance(rule, dict):
                findings.extend(_analyse_ingress(rule, f"{source}[ingress#{index}]"))

    egress = _lookup(record, "egress_rules", "egress")
    if isinstance(egress, list):
        for index, rule in enumerate(egress, start=1):
            if isinstance(rule, dict):
                findings.extend(_analyse_egress(rule, f"{source}[egress#{index}]"))

    load_balancers = _lookup(record, "load_balancers", "load_balancer")
    if isinstance(load_balancers, dict):
        load_balancers = [load_balancers]
    if isinstance(load_balancers, list):
        for index, lb in enumerate(load_balancers, start=1):
            if isinstance(lb, dict):
                findings.extend(_analyse_lb(lb, f"{source}[lb#{index}]"))

    for rule, paths, label in EXPOSURE_RULES:
        value = _bool(_lookup(record, *paths))
        if value is True:
            findings.append(_finding(rule, source, f"{label} is publicly reachable"))

    if production and _bool(_lookup(record, "exposure.metadata_service_v2_required")) is False:
        findings.append(
            _finding("CNET-IMDS-LEGACY", source, "instance metadata service v2 is not required in production")
        )

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(
            _finding(
                "CNET-INCOMPLETE-POSTURE",
                source,
                "missing or unknown core posture field(s): " + ", ".join(missing),
            )
        )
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
                errors.append(f"{label}: no recognised cloud-network posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported cloud network exposure posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:36} {severity:6} {description}")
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
        print(f"check_cloud_network_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:36} {item.source}")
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
