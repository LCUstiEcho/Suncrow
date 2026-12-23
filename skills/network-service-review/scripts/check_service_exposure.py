#!/usr/bin/env python3
"""Offline heuristic checks for service exposure in Compose / Kubernetes Service / ``ss`` output.

Reads local files only:

* Docker Compose YAML (top-level ``services``): published ports on all interfaces, dangerous
  management / database ports, ``privileged``, ``network_mode: host`` and docker.sock mounts;
* Kubernetes ``Service`` YAML: NodePort / LoadBalancer exposure of management ports, externalIPs;
* ``ss -lnt`` / ``netstat -lnt`` text output: listeners bound to 0.0.0.0 / [::].

It never connects to a port, never changes a firewall rule and never modifies input files.
Requires PyYAML for YAML inputs.

Usage:
    python check_service_exposure.py --path docker-compose.yml --path svc.yaml
    python check_service_exposure.py --path ./deploy --path listening.txt --json --fail-on high
    python check_service_exposure.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable / unparseable input or no recognised file.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

try:
    import yaml
except ImportError:  # pragma: no cover - exercised only without PyYAML
    print("PyYAML is required: python -m pip install pyyaml", file=sys.stderr)
    sys.exit(2)

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
MGMT_PORTS = {22, 3389, 445, 1433, 3306, 5432, 6379, 9200, 11211, 2375, 2376, 15672, 27017, 5985, 5986, 6443, 10250}
SUFFIXES = {".yml", ".yaml", ".txt", ".log"}
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__"}
LISTEN_RE = re.compile(r"(?i)\bLISTEN\b[^\n]*?((?:\d{1,3}\.){3}\d{1,3}|\[[0-9a-f:]+\]|::):(\d+)\b")
ANY_BIND = {"", "0.0.0.0", "::", "[::]", "*"}

RULES = {
    "NET-SVC-MGMT-EXPOSED": ("high", "management / database port is published on all interfaces or via NodePort / LoadBalancer"),
    "NET-SVC-PUBLIC-BIND": ("medium", "service is published on all interfaces / bound to 0.0.0.0 or [::]"),
    "NET-SVC-PRIVILEGED": ("high", "Compose service runs with privileged: true"),
    "NET-SVC-HOST-NETWORK": ("high", "Compose service uses network_mode: host"),
    "NET-SVC-DOCKER-SOCK": ("high", "docker.sock is mounted into a container"),
    "NET-SVC-EXTERNAL-IPS": ("medium", "Kubernetes Service sets externalIPs"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _port_int(value: object) -> int | None:
    try:
        return int(str(value).split("/", 1)[0])
    except (TypeError, ValueError):
        return None


def _compose_port(entry: object) -> tuple[int | None, str]:
    if isinstance(entry, dict):
        target = _port_int(entry.get("target"))
        published = _port_int(entry.get("published")) or target
        return published, str(entry.get("host_ip", "")).strip()
    text = str(entry).strip()
    parts = text.split(":")
    if len(parts) >= 3:
        return _port_int(parts[-2]), parts[0]
    if len(parts) == 2:
        return _port_int(parts[0]), ""
    return _port_int(parts[0]), ""


def analyse_compose(doc: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    services = doc.get("services")
    if not isinstance(services, dict):
        return findings
    for name, service in services.items():
        if not isinstance(service, dict):
            continue
        source = f"{where}#services.{name}"
        if service.get("privileged") is True:
            findings.append(Finding("NET-SVC-PRIVILEGED", "high", source, "privileged: true"))
        if str(service.get("network_mode", "")).strip().lower() == "host":
            findings.append(Finding("NET-SVC-HOST-NETWORK", "high", source, "network_mode: host"))
        for volume in service.get("volumes") or []:
            if "docker.sock" in str(volume):
                findings.append(Finding("NET-SVC-DOCKER-SOCK", "high", source, str(volume)))
        for entry in service.get("ports") or []:
            published, host_ip = _compose_port(entry)
            if published is None:
                continue
            if host_ip in ANY_BIND:
                findings.append(Finding("NET-SVC-PUBLIC-BIND", "medium", source, f"port {published} published on all interfaces"))
                if published in MGMT_PORTS:
                    findings.append(Finding("NET-SVC-MGMT-EXPOSED", "high", source, f"management / database port {published}"))
    return findings


def analyse_k8s_service(doc: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    spec = doc.get("spec") if isinstance(doc.get("spec"), dict) else {}
    kind = str(spec.get("type", "ClusterIP"))
    name = (doc.get("metadata") or {}).get("name", "?") if isinstance(doc.get("metadata"), dict) else "?"
    source = f"{where}#Service/{name}"
    ports = [_port_int(port.get("port")) for port in spec.get("ports") or [] if isinstance(port, dict)]
    ports = [port for port in ports if port is not None]
    if spec.get("externalIPs"):
        findings.append(Finding("NET-SVC-EXTERNAL-IPS", "medium", source, f"externalIPs: {spec.get('externalIPs')}"))
    if kind in {"NodePort", "LoadBalancer"}:
        findings.append(Finding("NET-SVC-PUBLIC-BIND", "medium", source, f"type {kind}"))
        exposed = sorted(set(ports) & MGMT_PORTS)
        if exposed:
            findings.append(Finding("NET-SVC-MGMT-EXPOSED", "high", source, f"management / database port(s) {exposed} via {kind}"))
    return findings


def analyse_ss_text(text: str, where: str) -> list[Finding]:
    findings: list[Finding] = []
    for index, line in enumerate(text.splitlines()):
        if "LISTEN" not in line.upper():
            continue
        match = LISTEN_RE.search(line)
        if not match:
            continue
        address, port_text = match.group(1), match.group(2)
        if address not in ANY_BIND and address not in {"0.0.0.0", "::", "[::]"}:
            continue
        port = int(port_text)
        source = f"{where}:{index + 1}"
        findings.append(Finding("NET-SVC-PUBLIC-BIND", "medium", source, f"listening on {address}:{port}"))
        if port in MGMT_PORTS:
            findings.append(Finding("NET-SVC-MGMT-EXPOSED", "high", source, f"management / database port {port} on {address}"))
    return findings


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
                errors.append(f"{path}: no compose / kubernetes / socket listing files found")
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
    recognised = 0
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        if path.suffix.lower() in {".txt", ".log"} or "LISTEN" in text.upper():
            part = analyse_ss_text(text, str(path))
            recognised += 1
            findings.extend(part)
            continue
        try:
            docs = [doc for doc in yaml.safe_load_all(text) if isinstance(doc, dict)]
        except yaml.YAMLError as exc:
            errors.append(f"{path}: cannot parse YAML: {exc}")
            continue
        file_recognised = False
        for doc in docs:
            if isinstance(doc.get("services"), dict):
                findings.extend(analyse_compose(doc, str(path)))
                file_recognised = True
            elif doc.get("kind") == "Service":
                findings.extend(analyse_k8s_service(doc, str(path)))
                file_recognised = True
        if file_recognised:
            recognised += 1
        else:
            errors.append(f"{path}: no Compose services, Kubernetes Service or LISTEN output found")
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline exposure checks for Compose / Kubernetes Service / ss output.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.paths:
        parser.error("at least one --path is required")

    files, findings, errors, recognised = scan_paths(args.paths)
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
        print(f"check_service_exposure: {len(files)} file(s), {recognised} recognised")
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
