#!/usr/bin/env python3
"""Offline heuristic checks for exported container runtime / daemon security posture.

Accepted input is a local JSON / JSONL posture export for one Docker / Podman / containerd
host. The record is vendor-neutral and accepts common flat or nested keys::

    {
      "host": "docker-prod-01",
      "runtime": "docker",
      "environment": "production",
      "daemon": {
        "remote_api_exposed": false,
        "tls_remote_api": true,
        "insecure_registries": [],
        "userns_remap": true,
        "icc": false,
        "seccomp_default": true,
        "apparmor_default": true,
        "live_restore": true,
        "authorization_plugin": true,
        "rootless": true,
        "auditd_enabled": true,
        "docker_socket_group_members": []
      },
      "containers": [
        {
          "name": "api",
          "privileged": false,
          "user": "1000",
          "read_only_rootfs": true,
          "cap_drop": ["ALL"],
          "cap_add": [],
          "no_new_privileges": true,
          "seccomp": "runtime/default",
          "apparmor": "docker-default",
          "mounts_docker_socket": false,
          "host_path_mounts": [],
          "devices": [],
          "host_network": false,
          "host_pid": false,
          "host_ipc": false,
          "memory_limit_mb": 512,
          "cpu_limit": 1.0,
          "image_tag": "1.4.2",
          "image_digest_pinned": true,
          "scan_status": "passed"
        }
      ],
      "images": [
        {"name": "api:1.4.2", "digest_pinned": true, "signed": true, "scan_status": "passed"}
      ]
    }

The script only reads local exports. It never contacts a Docker / Podman / containerd
socket, starts or stops containers, executes commands inside them, pulls images, fires
daemon API requests, or changes any host configuration. Findings are heuristic candidates
for a human reviewer who also checks the host, orchestrator and runtime defaults.

Usage:
    python check_container_runtime_posture.py --input runtime-posture.json
    python check_container_runtime_posture.py --input ./exports --json --fail-on high
    python check_container_runtime_posture.py --list-rules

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

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "required", "strict", "default", "runtime/default"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "unconfined", "open"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
UNLIMITED_VALUES = {"0", "zero", "unlimited", "infinite", "infinity", "no-limit", "nolimit", "disabled", "off", "none", "null"}

DANGEROUS_CAPS = {
    "SYS_ADMIN",
    "NET_ADMIN",
    "SYS_PTRACE",
    "SYS_MODULE",
    "DAC_READ_SEARCH",
    "DAC_OVERRIDE",
    "SYS_RAWIO",
    "SYS_BOOT",
    "LINUX_IMMUTABLE",
    "MKNOD",
    "SETUID",
    "SETGID",
}
DISABLED_PROFILES = {"", "unconfined", "disabled", "none", "off", "0", "false"}
SOCKET_HINTS = ("docker.sock", "podman.sock", "containerd.sock", "crio.sock")
BAD_SCAN_STATUS = {"", "not-scanned", "not_scanned", "unscanned", "none", "missing", "unknown", "failed"}

WRAPPER_KEYS = ("records", "hosts", "runtimes", "nodes", "instances", "daemons")
RECORD_HINTS = {"host", "runtime", "daemon", "containers", "images", "environment"}

RULES = {
    "CTR-PRIVILEGED-CONTAINER": (
        "high",
        "container runs in privileged mode",
    ),
    "CTR-DOCKER-SOCKET-MOUNTED": (
        "high",
        "container mounts a runtime control socket from the host",
    ),
    "CTR-HOST-PID": (
        "high",
        "container shares the host PID namespace",
    ),
    "CTR-HOST-NETWORK": (
        "medium",
        "container shares the host network namespace",
    ),
    "CTR-HOST-IPC": (
        "medium",
        "container shares the host IPC namespace",
    ),
    "CTR-ROOT-USER": (
        "medium",
        "container runs as root or has no explicit non-root user",
    ),
    "CTR-ROOTFS-WRITABLE": (
        "low",
        "container root filesystem is writable",
    ),
    "CTR-CAPABILITIES-NOT-DROPPED": (
        "medium",
        "container does not drop all Linux capabilities",
    ),
    "CTR-DANGEROUS-CAP-ADDED": (
        "high",
        "container adds a dangerous Linux capability",
    ),
    "CTR-NO-NEW-PRIVILEGES-OFF": (
        "low",
        "container does not set no-new-privileges",
    ),
    "CTR-SECCOMP-DISABLED": (
        "medium",
        "container runs with seccomp disabled or unconfined",
    ),
    "CTR-APPARMOR-DISABLED": (
        "low",
        "container runs with AppArmor disabled or unconfined",
    ),
    "CTR-HOST-PATH-MOUNT": (
        "medium",
        "container mounts a host path",
    ),
    "CTR-DEVICE-EXPOSED": (
        "medium",
        "container has host devices exposed",
    ),
    "CTR-NO-MEMORY-LIMIT": (
        "low",
        "container has no positive memory limit",
    ),
    "CTR-NO-CPU-LIMIT": (
        "low",
        "container has no positive CPU limit",
    ),
    "CTR-LATEST-TAG": (
        "low",
        "container image uses the latest tag or has no explicit tag",
    ),
    "CTR-DIGEST-NOT-PINNED": (
        "low",
        "container image is not pinned by digest",
    ),
    "CTR-IMAGE-UNSIGNED": (
        "medium",
        "container image is not signed",
    ),
    "CTR-IMAGE-SCAN-MISSING": (
        "medium",
        "container image has no passing vulnerability scan",
    ),
    "CTR-DAEMON-REMOTE-API-EXPOSED": (
        "high",
        "runtime daemon API is exposed or served without TLS",
    ),
    "CTR-DAEMON-INSECURE-REGISTRY": (
        "high",
        "runtime daemon trusts an insecure (plaintext HTTP) registry",
    ),
    "CTR-DAEMON-USERNS-REMAPPING-OFF": (
        "low",
        "user namespace remapping is disabled",
    ),
    "CTR-DAEMON-ICC-TRUE": (
        "low",
        "inter-container communication is enabled by default",
    ),
    "CTR-DAEMON-NO-AUTHZ-PLUGIN": (
        "low",
        "daemon request authorization plugin is disabled",
    ),
    "CTR-DAEMON-ROOTLESS-OFF": (
        "info",
        "daemon is not running in rootless mode",
    ),
    "CTR-DAEMON-LIVE-RESTORE-OFF": (
        "info",
        "daemon live-restore is disabled",
    ),
    "CTR-DOCKER-GROUP-BROAD": (
        "medium",
        "non-root host users are members of the runtime socket group",
    ),
    "CTR-AUDITD-OFF": (
        "low",
        "host auditd integration is disabled",
    ),
    "CTR-DAEMON-SECCOMP-DISABLED": (
        "medium",
        "daemon default seccomp profile is disabled",
    ),
    "CTR-INCOMPLETE-POSTURE": (
        "info",
        "one or more core container-runtime posture fields are missing or unknown",
    ),
}

REQUIRED_CORE = (
    ("daemon.remote_api_exposed", ("daemon.remote_api_exposed", "daemon.remote_api_enabled")),
    ("daemon.tls_remote_api", ("daemon.tls_remote_api", "daemon.remote_api_tls")),
    ("containers", ("containers", "workloads")),
    ("images", ("images",)),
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


def _str_list(value: object) -> list[str]:
    if value is MISSING or value is None:
        return []
    if isinstance(value, str):
        return [part.strip() for part in value.split(",") if part.strip()]
    if isinstance(value, (list, tuple)):
        result: list[str] = []
        for item in value:
            if isinstance(item, str) and item.strip():
                result.append(item.strip())
            elif isinstance(item, dict):
                for key in ("name", "source", "host_path", "path", "device"):
                    if isinstance(item.get(key), str) and item[key].strip():
                        result.append(item[key].strip())
                        break
        return result
    return []


def _limit_unbounded(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, bool):
        return not value
    if isinstance(value, (int, float)):
        return value <= 0
    if isinstance(value, str):
        low = value.strip().lower()
        if low in UNLIMITED_VALUES:
            return True
        try:
            return float(low) <= 0
        except ValueError:
            return False
    return False


def _is_root_user(value: object) -> bool:
    text = _text(value).lower()
    if text in {"", "root", "0", "0:0", "root:root"}:
        return True
    return text.startswith("0:") or text.startswith("root:") or text.startswith("0/")


def _uses_latest_tag(value: object) -> bool:
    text = _text(value).lower()
    if "@sha256:" in text:
        return False
    if not text:
        return True
    return text == "latest" or text.endswith(":latest") or text.endswith("/latest")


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


def _analyse_container(container: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    name = _text(container.get("name") or container.get("id")) or "unnamed container"

    if _bool(container.get("privileged")) is True:
        findings.append(_finding("CTR-PRIVILEGED-CONTAINER", source, f"container {name!r} is privileged"))
    if _bool(container.get("host_pid", container.get("pid_mode") == "host")) is True:
        findings.append(_finding("CTR-HOST-PID", source, f"container {name!r} shares the host PID namespace"))
    if _bool(container.get("host_network", container.get("network_mode") == "host")) is True:
        findings.append(_finding("CTR-HOST-NETWORK", source, f"container {name!r} shares the host network namespace"))
    if _bool(container.get("host_ipc", container.get("ipc_mode") == "host")) is True:
        findings.append(_finding("CTR-HOST-IPC", source, f"container {name!r} shares the host IPC namespace"))
    if _is_root_user(container.get("user")):
        findings.append(
            _finding("CTR-ROOT-USER", source, f"container {name!r} runs as root or has no explicit non-root user")
        )
    if _bool(container.get("read_only_rootfs", container.get("read_only"))) is False:
        findings.append(_finding("CTR-ROOTFS-WRITABLE", source, f"container {name!r} has a writable root filesystem"))

    cap_drop = {cap.upper() for cap in _str_list(container.get("cap_drop"))}
    if "ALL" not in cap_drop:
        findings.append(
            _finding(
                "CTR-CAPABILITIES-NOT-DROPPED",
                source,
                f"container {name!r} does not drop ALL Linux capabilities (cap_drop={sorted(cap_drop) or 'unset'})",
            )
        )
    cap_add = [cap.upper() for cap in _str_list(container.get("cap_add"))]
    dangerous = sorted({cap for cap in cap_add if cap in DANGEROUS_CAPS})
    if dangerous:
        findings.append(
            _finding(
                "CTR-DANGEROUS-CAP-ADDED",
                source,
                f"container {name!r} adds dangerous capabilit(ies): " + ", ".join(dangerous),
            )
        )
    if _bool(container.get("no_new_privileges")) is False:
        findings.append(
            _finding("CTR-NO-NEW-PRIVILEGES-OFF", source, f"container {name!r} does not set no-new-privileges")
        )
    seccomp = _text(container.get("seccomp", container.get("seccomp_profile"))).lower()
    if seccomp in DISABLED_PROFILES:
        findings.append(
            _finding("CTR-SECCOMP-DISABLED", source, f"container {name!r} runs without a seccomp profile")
        )
    apparmor = _text(container.get("apparmor", container.get("apparmor_profile"))).lower()
    if apparmor in DISABLED_PROFILES:
        findings.append(
            _finding("CTR-APPARMOR-DISABLED", source, f"container {name!r} runs without an AppArmor profile")
        )

    mounts = _str_list(
        _lookup(container, "host_path_mounts", "host_mounts", "volumes", "mounts")
    )
    socket_mounts = [path for path in mounts if any(hint in path.lower() for hint in SOCKET_HINTS)]
    other_mounts = [path for path in mounts if path not in socket_mounts]
    if _bool(container.get("mounts_docker_socket", container.get("docker_socket_mounted"))) is True or socket_mounts:
        findings.append(
            _finding(
                "CTR-DOCKER-SOCKET-MOUNTED",
                source,
                f"container {name!r} mounts a runtime control socket"
                + (f": {', '.join(socket_mounts)}" if socket_mounts else ""),
            )
        )
    if other_mounts:
        findings.append(
            _finding(
                "CTR-HOST-PATH-MOUNT",
                source,
                f"container {name!r} mounts host path(s): " + ", ".join(other_mounts[:8]),
            )
        )
    devices = _str_list(container.get("devices"))
    if devices:
        findings.append(
            _finding("CTR-DEVICE-EXPOSED", source, f"container {name!r} exposes host device(s): " + ", ".join(devices[:8]))
        )

    memory = _lookup(container, "memory_limit_mb", "resources.memory_limit_mb", "limits.memory_mb")
    if memory is not MISSING and _limit_unbounded(memory):
        findings.append(
            _finding("CTR-NO-MEMORY-LIMIT", source, f"container {name!r} has no positive memory limit ({memory!r})")
        )
    cpu = _lookup(container, "cpu_limit", "resources.cpu_limit", "limits.cpu")
    if cpu is not MISSING and _limit_unbounded(cpu):
        findings.append(_finding("CTR-NO-CPU-LIMIT", source, f"container {name!r} has no positive CPU limit ({cpu!r})"))

    if _uses_latest_tag(_lookup(container, "image_tag", "image")):
        findings.append(
            _finding("CTR-LATEST-TAG", source, f"container {name!r} uses the latest tag or has no explicit tag")
        )
    if _bool(_lookup(container, "image_digest_pinned", "digest_pinned")) is False:
        findings.append(
            _finding("CTR-DIGEST-NOT-PINNED", source, f"container {name!r} image is not pinned by digest")
        )
    if _bool(_lookup(container, "signed", "image_signed", "signature_verified")) is False:
        findings.append(_finding("CTR-IMAGE-UNSIGNED", source, f"container {name!r} image is not signed"))
    scan_status = _text(_lookup(container, "scan_status", "image_scan_status")).lower()
    if scan_status in BAD_SCAN_STATUS:
        findings.append(
            _finding(
                "CTR-IMAGE-SCAN-MISSING",
                source,
                f"container {name!r} has no passing vulnerability scan (scan_status={scan_status or 'missing'})",
            )
        )
    return findings


def _analyse_image(image: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    name = _text(image.get("name") or image.get("repository")) or "unnamed image"
    if _bool(image.get("digest_pinned", image.get("pinned"))) is False:
        findings.append(_finding("CTR-DIGEST-NOT-PINNED", source, f"image {name!r} is not pinned by digest"))
    if _bool(image.get("signed", image.get("signature_verified"))) is False:
        findings.append(_finding("CTR-IMAGE-UNSIGNED", source, f"image {name!r} is not signed"))
    scan_status = _text(image.get("scan_status")).lower()
    if scan_status in BAD_SCAN_STATUS:
        findings.append(
            _finding(
                "CTR-IMAGE-SCAN-MISSING",
                source,
                f"image {name!r} has no passing vulnerability scan (scan_status={scan_status or 'missing'})",
            )
        )
    return findings


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []

    remote_exposed = _bool(_lookup(record, "daemon.remote_api_exposed", "daemon.expose_api"))
    remote_enabled = _bool(_lookup(record, "daemon.remote_api_enabled", "daemon.remote_api"))
    tls_api = _bool(_lookup(record, "daemon.tls_remote_api", "daemon.remote_api_tls"))
    if remote_exposed is True or (remote_enabled is True and tls_api is False):
        findings.append(
            _finding(
                "CTR-DAEMON-REMOTE-API-EXPOSED",
                source,
                "runtime daemon remote API is exposed or enabled without TLS client authentication",
            )
        )
    insecure = _str_list(_lookup(record, "daemon.insecure_registries", "daemon.insecure_registry_cidrs"))
    if insecure:
        findings.append(
            _finding(
                "CTR-DAEMON-INSECURE-REGISTRY",
                source,
                "daemon trusts insecure registry endpoint(s): " + ", ".join(insecure[:8]),
            )
        )
    if _bool(_lookup(record, "daemon.userns_remap", "daemon.userns_remapping")) is False:
        findings.append(
            _finding("CTR-DAEMON-USERNS-REMAPPING-OFF", source, "user namespace remapping is disabled")
        )
    if _bool(_lookup(record, "daemon.icc", "daemon.inter_container_communication")) is True:
        findings.append(
            _finding("CTR-DAEMON-ICC-TRUE", source, "inter-container communication is enabled by default")
        )
    if _bool(_lookup(record, "daemon.authorization_plugin", "daemon.authz_plugin_enabled")) is False:
        findings.append(
            _finding("CTR-DAEMON-NO-AUTHZ-PLUGIN", source, "daemon request authorization plugin is disabled")
        )
    if _bool(_lookup(record, "daemon.rootless")) is False:
        findings.append(
            _finding("CTR-DAEMON-ROOTLESS-OFF", source, "daemon is not running in rootless mode")
        )
    if _bool(_lookup(record, "daemon.live_restore")) is False:
        findings.append(
            _finding("CTR-DAEMON-LIVE-RESTORE-OFF", source, "daemon live-restore is disabled")
        )
    members = _str_list(_lookup(record, "daemon.docker_socket_group_members", "daemon.socket_group_members"))
    if members:
        findings.append(
            _finding(
                "CTR-DOCKER-GROUP-BROAD",
                source,
                "non-root host users are in the runtime socket group: " + ", ".join(members[:10]),
            )
        )
    if _bool(_lookup(record, "daemon.auditd_enabled", "daemon.audit_logging")) is False:
        findings.append(_finding("CTR-AUDITD-OFF", source, "host auditd / daemon audit integration is disabled"))
    if _bool(_lookup(record, "daemon.seccomp_default", "daemon.default_seccomp")) is False:
        findings.append(
            _finding("CTR-DAEMON-SECCOMP-DISABLED", source, "daemon default seccomp profile is disabled")
        )

    containers = _lookup(record, "containers", "workloads")
    if isinstance(containers, list):
        for index, container in enumerate(containers, start=1):
            if isinstance(container, dict):
                findings.extend(_analyse_container(container, f"{source}[container#{index}]"))
    images = _lookup(record, "images")
    if isinstance(images, list):
        for index, image in enumerate(images, start=1):
            if isinstance(image, dict):
                findings.extend(_analyse_image(image, f"{source}[image#{index}]"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(
            _finding(
                "CTR-INCOMPLETE-POSTURE",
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
                errors.append(f"{label}: no recognised container-runtime posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported container runtime posture.")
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
        print(f"check_container_runtime_posture: {len(files)} file(s), {records_seen} record(s)")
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
