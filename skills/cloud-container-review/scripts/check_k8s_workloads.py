#!/usr/bin/env python3
"""Offline heuristic checks for Kubernetes workload manifests (YAML / JSON).

Reads local manifests (multi-document YAML or JSON) and inspects Pod, Deployment, StatefulSet,
DaemonSet, ReplicaSet, Job and CronJob pod specs for common container-hardening candidates. It
never talks to a cluster, never applies anything and never executes manifest content.
Requires PyYAML (``python -m pip install pyyaml``).

Usage:
    python check_k8s_workloads.py --manifest deployment.yaml
    python check_k8s_workloads.py --manifest ./k8s --json --fail-on high
    python check_k8s_workloads.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, YAML parse error or no recognised workload.
"""

from __future__ import annotations

import argparse
import json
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
SUFFIXES = {".yaml", ".yml", ".json"}
WORKLOAD_KINDS = {"Pod", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob"}

RULES = {
    "K8S-PRIVILEGED": ("high", "container runs with securityContext.privileged = true"),
    "K8S-HOSTPATH": ("high", "pod mounts a hostPath volume"),
    "K8S-HOSTNETWORK": ("high", "pod uses hostNetwork: true"),
    "K8S-HOST-NAMESPACE": ("medium", "pod uses hostPID or hostIPC"),
    "K8S-PRIV-ESC": ("medium", "allowPrivilegeEscalation is not explicitly false"),
    "K8S-RUN-AS-ROOT": ("high", "runAsUser: 0 is configured"),
    "K8S-RUN-AS-NONROOT-UNSET": ("medium", "runAsNonRoot: true is not set at pod or container level"),
    "K8S-CAP-SYS-ADMIN": ("high", "container adds the SYS_ADMIN capability"),
    "K8S-CAP-ALL": ("high", "container adds ALL capabilities"),
    "K8S-CAP-NET-RAW": ("medium", "container adds the NET_RAW capability"),
    "K8S-HOSTPORT": ("medium", "container binds a hostPort"),
    "K8S-IMAGE-LATEST": ("low", "container image uses :latest or has no tag / digest"),
    "K8S-SECCOMP-UNSET": ("info", "no seccompProfile is set at pod or container level"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _pod_spec(doc: dict) -> dict | None:
    kind = doc.get("kind")
    if kind == "Pod":
        spec = doc.get("spec")
        return spec if isinstance(spec, dict) else None
    if kind in {"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job"}:
        template = (doc.get("spec") or {}).get("template") or {}
        spec = template.get("spec")
        return spec if isinstance(spec, dict) else None
    if kind == "CronJob":
        job = ((doc.get("spec") or {}).get("jobTemplate") or {}).get("spec") or {}
        template = job.get("template") or {}
        spec = template.get("spec")
        return spec if isinstance(spec, dict) else None
    return None


def _containers(spec: dict) -> list[dict]:
    result: list[dict] = []
    for key in ("containers", "initContainers", "ephemeralContainers"):
        value = spec.get(key)
        if isinstance(value, list):
            result.extend(item for item in value if isinstance(item, dict))
    return result


def _image_is_latest(image: str) -> bool:
    if "@sha256:" in image:
        return False
    last = image.rsplit("/", 1)[-1]
    return ":" not in last or last.endswith(":latest")


def analyse_workload(doc: dict, spec: dict, where: str) -> list[Finding]:
    findings: list[Finding] = []
    meta = doc.get("metadata") if isinstance(doc.get("metadata"), dict) else {}
    kind = doc.get("kind", "Workload")
    name = meta.get("name", "?")
    namespace = meta.get("namespace", "default")
    base = f"{where}#{kind}/{namespace}/{name}"
    pod_sc = spec.get("securityContext") if isinstance(spec.get("securityContext"), dict) else {}

    if spec.get("hostNetwork") is True:
        findings.append(Finding("K8S-HOSTNETWORK", "high", base, "hostNetwork: true"))
    for key, label in (("hostPID", "hostPID"), ("hostIPC", "hostIPC")):
        if spec.get(key) is True:
            findings.append(Finding("K8S-HOST-NAMESPACE", "medium", base, f"{label}: true"))

    for volume in spec.get("volumes") or []:
        if isinstance(volume, dict) and isinstance(volume.get("hostPath"), dict):
            path = volume["hostPath"].get("path", "?")
            findings.append(Finding("K8S-HOSTPATH", "high", f"{base}/volumes/{volume.get('name', '?')}", f"hostPath {path!r}"))

    containers = _containers(spec)
    seccomp_set = bool(pod_sc.get("seccompProfile"))
    for container in containers:
        container_name = container.get("name", "?")
        csource = f"{base}/{container_name}"
        sc = container.get("securityContext") if isinstance(container.get("securityContext"), dict) else {}
        if sc.get("seccompProfile"):
            seccomp_set = True
        if sc.get("privileged") is True:
            findings.append(Finding("K8S-PRIVILEGED", "high", csource, "privileged: true"))
        if sc.get("allowPrivilegeEscalation") is not False:
            findings.append(Finding("K8S-PRIV-ESC", "medium", csource, "allowPrivilegeEscalation is not false"))

        capabilities = sc.get("capabilities") if isinstance(sc.get("capabilities"), dict) else {}
        added = [str(item).upper() for item in (capabilities.get("add") or [])]
        if "ALL" in added:
            findings.append(Finding("K8S-CAP-ALL", "high", csource, "capabilities.add includes ALL"))
        if "SYS_ADMIN" in added:
            findings.append(Finding("K8S-CAP-SYS-ADMIN", "high", csource, "capabilities.add includes SYS_ADMIN"))
        if "NET_RAW" in added:
            findings.append(Finding("K8S-CAP-NET-RAW", "medium", csource, "capabilities.add includes NET_RAW"))

        run_as_user = sc.get("runAsUser", pod_sc.get("runAsUser"))
        if run_as_user == 0:
            findings.append(Finding("K8S-RUN-AS-ROOT", "high", csource, "runAsUser: 0"))
        non_root = sc.get("runAsNonRoot", pod_sc.get("runAsNonRoot"))
        if non_root is not True and run_as_user != 0:
            findings.append(Finding("K8S-RUN-AS-NONROOT-UNSET", "medium", csource, "runAsNonRoot: true is not set"))

        image = container.get("image")
        if isinstance(image, str) and _image_is_latest(image):
            findings.append(Finding("K8S-IMAGE-LATEST", "low", csource, f"image {image!r} is unpinned or :latest"))

        for port in container.get("ports") or []:
            if isinstance(port, dict) and port.get("hostPort"):
                findings.append(Finding("K8S-HOSTPORT", "medium", csource, f"hostPort {port.get('hostPort')}"))
    if containers and not seccomp_set:
        findings.append(Finding("K8S-SECCOMP-UNSET", "info", base, "no seccompProfile set"))
    return findings


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*") if p.is_file() and p.suffix.lower() in SUFFIXES)
            if not found:
                errors.append(f"{path}: no YAML / JSON manifests found")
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
    workloads = 0
    parsed_docs = 0
    for path in files:
        try:
            docs = list(yaml.safe_load_all(path.read_text(encoding="utf-8")))
        except (OSError, UnicodeDecodeError, yaml.YAMLError) as exc:
            errors.append(f"{path}: cannot parse YAML/JSON: {exc}")
            continue
        for doc in docs:
            if not isinstance(doc, dict):
                continue
            parsed_docs += 1
            if doc.get("kind") not in WORKLOAD_KINDS:
                continue
            spec = _pod_spec(doc)
            if not spec:
                continue
            workloads += 1
            findings.extend(analyse_workload(doc, spec, str(path)))
    if not errors and workloads == 0:
        errors.append("no supported Kubernetes workload (Pod/Deployment/StatefulSet/DaemonSet/ReplicaSet/Job/CronJob) found")
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, workloads


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline hardening checks for Kubernetes workload manifests.")
    parser.add_argument("--manifest", "-m", action="append", dest="manifests", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.manifests:
        parser.error("at least one --manifest path is required")

    files, findings, errors, workloads = scan_paths(args.manifests)
    counts = {name: sum(1 for item in findings if item.severity == name) for name in SEVERITIES}
    if args.json:
        print(
            json.dumps(
                {
                    "files": files,
                    "summary": {"files": len(files), "workloads": workloads, "findings": len(findings), "by_severity": counts},
                    "findings": [asdict(item) for item in findings],
                    "errors": errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(f"check_k8s_workloads: {len(files)} file(s), {workloads} workload(s)")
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
