#!/usr/bin/env python3
"""Offline preflight checks for a Compose / .env deployment of the scan platform.

Reads local ``docker-compose*.yml`` / ``compose*.yml`` and ``.env`` files and reports risky
defaults before deployment: database / management ports published on all interfaces, privileged
containers, host networking, docker.sock mounts, weak default credentials, literal secrets in
Compose / .env and unpinned ``:latest`` images. It never runs ``docker compose``, never connects
to a host and never modifies the files.
Requires PyYAML for Compose files.

Usage:
    python check_deploy_config.py --path docker-compose.yml --path .env
    python check_deploy_config.py --path ./deploy --json --fail-on high
    python check_deploy_config.py --list-rules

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
MGMT_PORTS = {22, 3389, 3306, 5432, 6379, 9200, 11211, 2375, 2376, 15672, 27017, 6443, 10250}
WEAK_VALUES = {
    "postgres",
    "password",
    "passw0rd",
    "changeme",
    "change-me",
    "123456",
    "admin",
    "root",
    "guest",
    "minioadmin",
    "redis",
    "secret",
    "default",
    "suncrow",
    "test",
}
SECRET_KEY_RE = re.compile(r"(?i)(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential)")
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__"}

RULES = {
    "OPS-PUBLIC-ADMIN-PORT": ("high", "database / management port is published on all interfaces"),
    "OPS-PRIVILEGED": ("high", "Compose service runs with privileged: true"),
    "OPS-HOST-NETWORK": ("high", "Compose service uses network_mode: host"),
    "OPS-DOCKER-SOCK": ("high", "docker.sock is mounted into a container"),
    "OPS-WEAK-DEFAULT-CREDENTIAL": ("high", "secret variable uses a weak default value"),
    "OPS-SECRET-LITERAL": ("medium", "secret variable has a literal (non-placeholder) value in Compose / .env"),
    "OPS-LATEST-TAG": ("low", "image has no tag or uses :latest"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _port_entry(entry: object) -> tuple[int | None, str]:
    if isinstance(entry, dict):
        published = entry.get("published") or entry.get("target")
        try:
            return int(str(published).split("/", 1)[0]), str(entry.get("host_ip", "")).strip()
        except (TypeError, ValueError):
            return None, ""
    text = str(entry).strip()
    parts = text.split(":")
    try:
        if len(parts) >= 3:
            return int(parts[-2]), parts[0]
        if len(parts) == 2:
            return int(parts[0]), ""
        return int(parts[0]), ""
    except (TypeError, ValueError):
        return None, ""


def _is_placeholder(value: str) -> bool:
    lowered = value.strip().lower()
    if lowered in {"", "none", "null", "todo", "..."}:
        return True
    return value.startswith(("$", "<")) or "{{" in value


def _check_secret(key: str, value: str, source: str) -> list[Finding]:
    findings: list[Finding] = []
    if not SECRET_KEY_RE.search(key) or _is_placeholder(value):
        return findings
    lowered = value.strip().lower()
    if lowered in WEAK_VALUES:
        findings.append(Finding("OPS-WEAK-DEFAULT-CREDENTIAL", "high", source, f"{key} = {value!r}"))
    else:
        findings.append(Finding("OPS-SECRET-LITERAL", "medium", source, f"{key} is a literal value ({len(value)} chars)"))
    return findings


def _env_pairs(environment: object) -> list[tuple[str, str]]:
    pairs: list[tuple[str, str]] = []
    if isinstance(environment, dict):
        for key, value in environment.items():
            if value is None:
                continue
            pairs.append((str(key), str(value)))
    elif isinstance(environment, list):
        for item in environment:
            text = str(item)
            if "=" in text:
                key, _, value = text.partition("=")
                pairs.append((key.strip(), value.strip()))
    return pairs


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
            findings.append(Finding("OPS-PRIVILEGED", "high", source, "privileged: true"))
        if str(service.get("network_mode", "")).strip().lower() == "host":
            findings.append(Finding("OPS-HOST-NETWORK", "high", source, "network_mode: host"))
        for volume in service.get("volumes") or []:
            if "docker.sock" in str(volume):
                findings.append(Finding("OPS-DOCKER-SOCK", "high", source, str(volume)))
        image = service.get("image")
        if isinstance(image, str) and "$" not in image and "@sha256:" not in image:
            last = image.rsplit("/", 1)[-1]
            if ":" not in last or last.endswith(":latest"):
                findings.append(Finding("OPS-LATEST-TAG", "low", source, f"image {image!r}"))
        for entry in service.get("ports") or []:
            published, host_ip = _port_entry(entry)
            if published in MGMT_PORTS and host_ip in {"", "0.0.0.0", "::", "[::]"}:
                findings.append(
                    Finding("OPS-PUBLIC-ADMIN-PORT", "high", source, f"port {published} published on all interfaces")
                )
        for key, value in _env_pairs(service.get("environment")):
            findings.extend(_check_secret(key, value, f"{source}.environment.{key}"))
    return findings


def analyse_env(text: str, where: str) -> list[Finding]:
    findings: list[Finding] = []
    for index, raw in enumerate(text.splitlines()):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[len("export ") :].strip()
        if "=" not in line:
            continue
        key, _, value = line.partition("=")
        value = value.strip().strip('"').strip("'")
        findings.extend(_check_secret(key.strip(), value, f"{where}:{index + 1} ({key.strip()})"))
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
                if p.is_file()
                and not any(part in SKIP_DIRS for part in p.parts)
                and (
                    p.name.lower() == ".env"
                    or p.name.lower().startswith(("docker-compose", "compose")) and p.suffix.lower() in {".yml", ".yaml"}
                )
            )
            if not found:
                errors.append(f"{path}: no Compose or .env files found")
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
        name = path.name.lower()
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        if name == ".env":
            recognised += 1
            findings.extend(analyse_env(text, str(path)))
            continue
        try:
            docs = [doc for doc in yaml.safe_load_all(text) if isinstance(doc, dict)]
        except yaml.YAMLError as exc:
            errors.append(f"{path}: cannot parse YAML: {exc}")
            continue
        compose_docs = [doc for doc in docs if isinstance(doc.get("services"), dict)]
        if not compose_docs:
            errors.append(f"{path}: no Compose 'services' mapping found")
            continue
        recognised += 1
        for doc in compose_docs:
            findings.extend(analyse_compose(doc, str(path)))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline preflight checks for Compose / .env deployment.")
    parser.add_argument("--path", "-p", action="append", dest="paths", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:30} {severity:6} {description}")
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
        print(f"check_deploy_config: {len(files)} file(s), {recognised} recognised")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:30} {item.source}")
            print(f"       {item.message}")
        print(f"{len(findings)} candidate finding(s); secret values are not printed")
    if errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(SEVERITY_RANK.get(item.severity, 9) <= threshold for item in findings):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
