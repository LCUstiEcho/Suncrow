#!/usr/bin/env python3
"""Offline heuristic checks for browser-extension ``manifest.json`` files.

Accepted input is one or more local ``manifest.json`` files (Chromium Manifest V2 / V3 and
Firefox-compatible manifests) or directories that contain them. The script reads the JSON
manifest only; it never loads the extension in a browser, runs its scripts or service
worker, contacts extension APIs, fetches declared URLs, or changes any file.

The review is intentionally conservative: it reports declared capabilities and static CSP
strings, not proof that a permission is abused. Findings are heuristic candidates for a
human reviewer who also reads the extension's source and distribution channel.

Usage:
    python check_extension_manifest.py --input manifest.json
    python check_extension_manifest.py --input ./extensions --json --fail-on high
    python check_extension_manifest.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached
``--fail-on``; 2 = usage error, unreadable input, parse error or no recognised manifest.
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

MANIFEST_KEYS = {
    "manifest_version",
    "name",
    "version",
    "permissions",
    "optional_permissions",
    "host_permissions",
    "optional_host_permissions",
    "content_scripts",
    "background",
    "action",
    "browser_action",
    "web_accessible_resources",
    "content_security_policy",
    "externally_connectable",
    "update_url",
}

RULES = {
    "EXT-MV2-LEGACY": (
        "low",
        "Manifest V2 is legacy; MV3 removes several broad-permission and remote-code patterns",
    ),
    "EXT-BROAD-HOST-PERMISSION": (
        "medium",
        "extension requests broad host access such as <all_urls> or *://*/*",
    ),
    "EXT-BROAD-OPTIONAL-HOST": (
        "low",
        "extension can request broad optional host access at runtime",
    ),
    "EXT-BROAD-CONTENT-MATCH": (
        "medium",
        "a content script runs on broad URL patterns",
    ),
    "EXT-CONTENT-MAIN-WORLD": (
        "high",
        "a content script runs in the page's MAIN world",
    ),
    "EXT-CONTENT-ALL-FRAMES": (
        "low",
        "a content script runs in all frames",
    ),
    "EXT-WEB-ACCESSIBLE-WIDE": (
        "medium",
        "web-accessible resources are exposed to all or broad origins",
    ),
    "EXT-EXTERNALLY-CONNECTABLE-OPEN": (
        "medium",
        "externally_connectable accepts messages from broad origins",
    ),
    "EXT-CSP-UNSAFE-EVAL": (
        "high",
        "extension Content-Security-Policy allows 'unsafe-eval'",
    ),
    "EXT-CSP-UNSAFE-INLINE": (
        "medium",
        "extension Content-Security-Policy allows 'unsafe-inline'",
    ),
    "EXT-CSP-REMOTE-SOURCE": (
        "high",
        "extension Content-Security-Policy allows wildcard or remote script sources",
    ),
    "EXT-CSP-WASM-UNSAFE-EVAL": (
        "low",
        "extension Content-Security-Policy allows 'wasm-unsafe-eval'",
    ),
    "EXT-NATIVE-MESSAGING": (
        "medium",
        "extension can talk to native messaging hosts",
    ),
    "EXT-DEBUGGER": (
        "high",
        "extension requests the debugger permission",
    ),
    "EXT-WEBREQUEST-BLOCKING-BROAD": (
        "high",
        "webRequestBlocking is combined with broad host access",
    ),
    "EXT-COOKIES-BROAD": (
        "medium",
        "cookies permission is combined with broad host access",
    ),
    "EXT-PROXY": (
        "medium",
        "extension can change proxy settings",
    ),
    "EXT-CLIPBOARD-READ": (
        "medium",
        "extension can read clipboard data",
    ),
    "EXT-MANAGEMENT": (
        "medium",
        "extension can inspect or manage other extensions",
    ),
    "EXT-HISTORY": (
        "low",
        "extension can read browser history",
    ),
    "EXT-UPDATE-URL-INSECURE": (
        "high",
        "update_url does not use HTTPS",
    ),
    "EXT-INCOMPLETE-MANIFEST": (
        "info",
        "manifest_version is not 2 or 3, or name / version is missing",
    ),
}

SENSITIVE_PERMISSIONS = {
    "nativemessaging": "EXT-NATIVE-MESSAGING",
    "debugger": "EXT-DEBUGGER",
    "proxy": "EXT-PROXY",
    "clipboardread": "EXT-CLIPBOARD-READ",
    "management": "EXT-MANAGEMENT",
    "history": "EXT-HISTORY",
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _text(value: object) -> str:
    return "" if value is None else str(value).strip()


def _items(value: object) -> list[str]:
    if value is None:
        return []
    if isinstance(value, (list, tuple)):
        result: list[str] = []
        for item in value:
            if isinstance(item, str) and item.strip():
                result.append(item.strip())
        return result
    if isinstance(value, str) and value.strip():
        return [value.strip()]
    return []


def _dicts(value: object) -> list[dict]:
    if not isinstance(value, list):
        return []
    return [item for item in value if isinstance(item, dict)]


def _is_broad_pattern(pattern: str) -> bool:
    text = pattern.strip().lower()
    if not text:
        return False
    if text in {"<all_urls>", "*", "*/*"}:
        return True
    match = re.match(r"^(\*|https?|file|ftp|ws|wss)://([^/]*)(/.*)?$", text)
    if not match:
        return False
    scheme, host, path = match.group(1), match.group(2), match.group(3) or ""
    if host in {"*", "*.*"}:
        return True
    if scheme == "file" and host == "" and path.startswith("/*"):
        return True
    return False


def _host_like(entry: str) -> bool:
    text = entry.strip().lower()
    return text == "<all_urls>" or "://" in text or text.startswith("*.")


def _has_broad_pattern(values: object) -> bool:
    return any(_is_broad_pattern(item) for item in _items(values))


def _csp_string(manifest: dict) -> str:
    value = manifest.get("content_security_policy")
    if isinstance(value, str):
        return value.strip()
    if isinstance(value, dict):
        return _text(value.get("extension_pages"))
    return ""


def _csp_directives(csp: str) -> dict[str, list[str]]:
    directives: dict[str, list[str]] = {}
    for part in csp.split(";"):
        tokens = part.strip().split()
        if not tokens:
            continue
        directives[tokens[0].lower()] = [token.lower() for token in tokens[1:]]
    return directives


def _is_remote_source(source: str) -> bool:
    lowered = source.lower()
    if lowered in {"*", "http:", "https:"}:
        return True
    return lowered.startswith("http://") or lowered.startswith("https://")


def _manifest_version(manifest: dict) -> int | None:
    value = manifest.get("manifest_version")
    if isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value
    if isinstance(value, str) and value.strip().isdigit():
        return int(value.strip())
    return None


def analyse_manifest(manifest: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []

    def add(rule: str, message: str) -> None:
        severity = RULES[rule][0]
        findings.append(Finding(rule, severity, source, message))

    version = _manifest_version(manifest)
    incomplete: list[str] = []
    if version == 2:
        add("EXT-MV2-LEGACY", "manifest_version is 2 (legacy)")
    elif version not in (2, 3):
        incomplete.append("manifest_version")
    if not _text(manifest.get("name")):
        incomplete.append("name")
    if not _text(manifest.get("version")):
        incomplete.append("version")
    if incomplete:
        add("EXT-INCOMPLETE-MANIFEST", "missing or unsupported fields: " + ", ".join(incomplete))

    permissions = _items(manifest.get("permissions"))
    optional_permissions = _items(manifest.get("optional_permissions"))
    host_permissions = _items(manifest.get("host_permissions"))
    optional_host_permissions = _items(manifest.get("optional_host_permissions"))

    permission_host_patterns = [item for item in permissions if _host_like(item)]
    optional_permission_host_patterns = [item for item in optional_permissions if _host_like(item)]
    permission_names = {item.lower() for item in permissions if not _host_like(item)}

    broad_hosts = [item for item in host_permissions + permission_host_patterns if _is_broad_pattern(item)]
    if broad_hosts:
        add("EXT-BROAD-HOST-PERMISSION", "broad host permission(s): " + ", ".join(sorted(set(broad_hosts))))

    broad_optional = [
        item for item in optional_host_permissions + optional_permission_host_patterns if _is_broad_pattern(item)
    ]
    if broad_optional:
        add("EXT-BROAD-OPTIONAL-HOST", "broad optional host permission(s): " + ", ".join(sorted(set(broad_optional))))

    has_broad_host = bool(broad_hosts)

    content_scripts = _dicts(manifest.get("content_scripts"))
    broad_content_matches: list[str] = []
    main_world: list[str] = []
    all_frames: list[str] = []
    for index, script in enumerate(content_scripts, start=1):
        label = _text(script.get("js") or script.get("css") or script.get("matches")) or f"content_script#{index}"
        matches = _items(script.get("matches"))
        broad = [item for item in matches if _is_broad_pattern(item)]
        if broad:
            broad_content_matches.extend(broad)
        if _text(script.get("world")).lower() == "main":
            main_world.append(label)
        if script.get("all_frames") is True:
            all_frames.append(label)
    if broad_content_matches:
        add(
            "EXT-BROAD-CONTENT-MATCH",
            "content script matches broad patterns: " + ", ".join(sorted(set(broad_content_matches))),
        )
    if main_world:
        add("EXT-CONTENT-MAIN-WORLD", "content script runs in MAIN world: " + ", ".join(sorted(set(main_world))))
    if all_frames:
        add("EXT-CONTENT-ALL-FRAMES", "content script runs in all frames: " + ", ".join(sorted(set(all_frames))))

    web_accessible = manifest.get("web_accessible_resources")
    if isinstance(web_accessible, list):
        if web_accessible and all(isinstance(item, str) for item in web_accessible):
            add(
                "EXT-WEB-ACCESSIBLE-WIDE",
                "Manifest V2 web_accessible_resources are exposed to any website: " + ", ".join(web_accessible[:5]),
            )
        else:
            wide_matches: list[str] = []
            for item in web_accessible:
                if not isinstance(item, dict):
                    continue
                matches = _items(item.get("matches"))
                if not matches:
                    wide_matches.append("<missing matches>")
                wide_matches.extend(match for match in matches if _is_broad_pattern(match))
            if wide_matches:
                add(
                    "EXT-WEB-ACCESSIBLE-WIDE",
                    "web-accessible resources exposed to broad origins: " + ", ".join(sorted(set(wide_matches))),
                )

    externally_connectable = manifest.get("externally_connectable")
    if isinstance(externally_connectable, dict):
        matches = _items(externally_connectable.get("matches"))
        wide = [item for item in matches if _is_broad_pattern(item)]
        if wide:
            add("EXT-EXTERNALLY-CONNECTABLE-OPEN", "externally_connectable matches: " + ", ".join(sorted(set(wide))))

    csp = _csp_string(manifest)
    if csp:
        directives = _csp_directives(csp)
        script_sources = directives.get("script-src") or directives.get("default-src") or []
        if "'unsafe-eval'" in script_sources:
            add("EXT-CSP-UNSAFE-EVAL", "script sources include 'unsafe-eval'")
        if "'unsafe-inline'" in script_sources:
            add("EXT-CSP-UNSAFE-INLINE", "script sources include 'unsafe-inline'")
        if any(_is_remote_source(item) for item in script_sources):
            add("EXT-CSP-REMOTE-SOURCE", "script sources include wildcard or remote origins")
        if "'wasm-unsafe-eval'" in script_sources:
            add("EXT-CSP-WASM-UNSAFE-EVAL", "script sources include 'wasm-unsafe-eval'")

    for permission_lower, rule in SENSITIVE_PERMISSIONS.items():
        if permission_lower in permission_names:
            add(rule, f"required permission: {permission_lower}")
    if "webrequestblocking" in permission_names and has_broad_host:
        add("EXT-WEBREQUEST-BLOCKING-BROAD", "webRequestBlocking with broad host access")
    if "cookies" in permission_names and has_broad_host:
        add("EXT-COOKIES-BROAD", "cookies permission with broad host access")

    update_url = _text(manifest.get("update_url"))
    if update_url and not update_url.lower().startswith("https://"):
        add("EXT-UPDATE-URL-INSECURE", f"update_url is not HTTPS: {update_url}")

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
                and candidate.name.lower() == "manifest.json"
                and not any(part in SKIP_DIRS for part in candidate.parts)
            )
            if not found:
                errors.append(f"{path}: no manifest.json found")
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
            text = path.read_text(encoding="utf-8-sig")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        try:
            document = json.loads(text)
        except json.JSONDecodeError as exc:
            errors.append(f"{path}: cannot parse JSON: {exc.msg}")
            continue
        if not isinstance(document, dict) or not any(key in document for key in MANIFEST_KEYS):
            errors.append(f"{path}: no recognised extension manifest structure")
            continue
        records_seen += 1
        findings.extend(analyse_manifest(document, str(path)))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for browser-extension manifest.json files.")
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
        print(f"check_extension_manifest: {len(files)} file(s), {records_seen} manifest(s)")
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
