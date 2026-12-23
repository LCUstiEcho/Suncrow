#!/usr/bin/env python3
"""Offline heuristic checks for build / dependency artifacts before intake.

Scans local ``Dockerfile`` / ``*.Dockerfile`` / ``package.json`` / ``requirements*.txt`` files for
unpinned base images, root users, remote ADD, curl-pipe-shell, unpinned npm / pip requirements and
npm install lifecycle scripts. It never pulls an image, never runs a package manager and never
modifies files.

Usage:
    python check_artifacts.py --path ./project
    python check_artifacts.py --path Dockerfile --path requirements.txt --json --fail-on high
    python check_artifacts.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input or no recognised artifact.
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
SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".terraform"}
FROM_RE = re.compile(r"(?i)^\s*FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+\S+)?\s*$")
ADD_URL_RE = re.compile(r"(?i)^\s*ADD\s+https?://")
USER_RE = re.compile(r"(?i)^\s*USER\s+\S+")
CURL_PIPE_RE = re.compile(r"(?i)(curl|wget)[^\n|]*\|\s*(?:sh|bash|sudo\s+sh)\b")
INSTALL_SCRIPTS = {"preinstall", "install", "postinstall", "prepare"}

RULES = {
    "SC-DOCKER-LATEST": ("low", "FROM image has no tag or uses :latest (not digest-pinned)"),
    "SC-DOCKER-NO-USER": ("medium", "Dockerfile has no USER instruction (runs as root by default)"),
    "SC-DOCKER-ADD-URL": ("medium", "ADD fetches a remote URL"),
    "SC-DOCKER-CURL-PIPE-SH": ("high", "curl / wget output piped to a shell in a Dockerfile"),
    "SC-NPM-UNPINNED": ("low", "package.json dependency uses a range (^, ~, *, latest) instead of an exact version"),
    "SC-NPM-INSTALL-SCRIPT": ("info", "package.json defines an install lifecycle script"),
    "SC-PIP-UNPINNED": ("low", "requirements entry is not pinned with =="),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def kind_of(path: Path) -> str | None:
    name = path.name.lower()
    if name == "dockerfile" or name.endswith(".dockerfile") or name.startswith("dockerfile."):
        return "dockerfile"
    if name == "package.json":
        return "package"
    if name.startswith("requirements") and name.endswith(".txt"):
        return "requirements"
    return None


def analyse_dockerfile(text: str, where: str) -> list[Finding]:
    findings: list[Finding] = []
    has_user = False
    for index, line in enumerate(text.splitlines()):
        source = f"{where}:{index + 1}"
        if line.lstrip().startswith("#"):
            continue
        match = FROM_RE.match(line)
        if match:
            image = match.group(1)
            if image.lower() != "scratch" and "@sha256:" not in image:
                last = image.rsplit("/", 1)[-1]
                if ":" not in last or last.endswith(":latest"):
                    findings.append(Finding("SC-DOCKER-LATEST", "low", source, f"FROM {image}"))
        if USER_RE.match(line):
            has_user = True
        if ADD_URL_RE.match(line):
            findings.append(Finding("SC-DOCKER-ADD-URL", "medium", source, line.strip()[:140]))
        if CURL_PIPE_RE.search(line):
            findings.append(Finding("SC-DOCKER-CURL-PIPE-SH", "high", source, line.strip()[:140]))
    if not has_user:
        findings.append(Finding("SC-DOCKER-NO-USER", "medium", where, "no USER instruction"))
    return findings


def analyse_package(text: str, where: str) -> tuple[list[Finding], str | None]:
    try:
        data = json.loads(text)
    except json.JSONDecodeError as exc:
        return [], f"{where}: cannot parse package.json: {exc}"
    findings: list[Finding] = []
    if not isinstance(data, dict):
        return [], f"{where}: package.json is not a JSON object"
    for section in ("dependencies", "devDependencies", "optionalDependencies"):
        deps = data.get(section)
        if not isinstance(deps, dict):
            continue
        for name, version in deps.items():
            spec = str(version).strip()
            if spec in {"*", "latest"} or spec.startswith(("^", "~", ">", "<")):
                findings.append(Finding("SC-NPM-UNPINNED", "low", f"{where}#{section}.{name}", f"{name}@{spec}"))
    scripts = data.get("scripts")
    if isinstance(scripts, dict):
        for name in sorted(INSTALL_SCRIPTS & set(scripts)):
            findings.append(Finding("SC-NPM-INSTALL-SCRIPT", "info", f"{where}#scripts.{name}", f"{name}: {scripts[name]}"))
    return findings, None


def analyse_requirements(text: str, where: str) -> list[Finding]:
    findings: list[Finding] = []
    for index, raw in enumerate(text.splitlines()):
        line = raw.strip()
        if not line or line.startswith(("#", "-", "--")):
            continue
        line = line.split("#", 1)[0].strip()
        if not line or "://" in line:
            continue
        if "==" not in line or "@" in line.split("==", 1)[0]:
            findings.append(Finding("SC-PIP-UNPINNED", "low", f"{where}:{index + 1}", line[:120]))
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
                if p.is_file() and kind_of(p) is not None and not any(part in SKIP_DIRS for part in p.parts)
            )
            if not found:
                errors.append(f"{path}: no Dockerfile / package.json / requirements*.txt found")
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
        kind = kind_of(path)
        if kind is None:
            errors.append(f"{path}: not a recognised artifact name")
            continue
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        recognised += 1
        if kind == "dockerfile":
            findings.extend(analyse_dockerfile(text, str(path)))
        elif kind == "package":
            part, error = analyse_package(text, str(path))
            findings.extend(part)
            if error:
                errors.append(error)
        else:
            findings.extend(analyse_requirements(text, str(path)))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline supply-chain heuristics for build / dependency artifacts.")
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
        print(f"check_artifacts: {len(files)} file(s), {recognised} recognised")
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
