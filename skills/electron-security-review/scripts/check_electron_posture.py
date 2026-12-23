#!/usr/bin/env python3
"""Offline heuristic checks for exported Electron desktop-app security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one
application; ``windows`` is a list of BrowserWindow posture objects. A flat record
without ``windows`` is treated as a single window for convenience. The schema is
vendor-neutral and accepts common flat or nested forms such as::

    {
      "app": "desktop-client",
      "environment": "production",
      "electron_version": "31.3.0",
      "electron_supported": true,
      "windows": [
        {
          "name": "main",
          "node_integration": false,
          "context_isolation": true,
          "sandbox": true,
          "web_security": true,
          "allow_running_insecure_content": false,
          "webview_tag": false,
          "remote_module": false,
          "preload": "preload.js",
          "preload_exposes_ipc": false,
          "preload_generic_bridge": false,
          "csp": "default-src 'self'; script-src 'self'",
          "loads_remote_content": false,
          "navigation_allowlist": true,
          "new_window_handler": "deny",
          "permission_handler": "deny",
          "devtools_production": false,
          "external_links_validated": true
        }
      ],
      "ipc": {
        "sender_validated": true,
        "arguments_validated": true,
        "channel_allowlist": true
      },
      "fuses": {
        "run_as_node": false,
        "node_options": false,
        "node_cli_inspect": false,
        "asar_integrity": true,
        "only_load_app_from_asar": true
      },
      "updates": {
        "enabled": true,
        "signed": true,
        "signature_verified": true,
        "https": true
      },
      "protocols": [
        {"name": "app", "validates_input": true, "allowlist": true}
      ],
      "session": {"partition_isolated": true}
    }

The checker only reads local posture exports. It never launches Electron, opens a
BrowserWindow, loads a URL, executes preload / renderer code, invokes IPC, checks
for updates, registers a protocol, or modifies any input. Every finding is a
heuristic candidate for a human reviewer to confirm against source and runtime
configuration.

Usage:
    python check_electron_posture.py --input electron-posture.json
    python check_electron_posture.py --input ./exports --json --fail-on high
    python check_electron_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached
``--fail-on``; 2 = usage error, unreadable input, parse error or no recognised record.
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
SUPPORTED_SUFFIXES = {".json", ".jsonl"}

TRUE_VALUES = {"1", "true", "yes", "on", "enabled", "safe", "restricted", "validated", "deny"}
FALSE_VALUES = {"0", "false", "no", "off", "disabled", "none", "open", "unrestricted", "allow"}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}

SAFE_HANDLER_TOKENS = {"deny", "handler", "validated", "restricted", "prompt", "allowlist"}
UNSAFE_HANDLER_TOKENS = {"allow", "grant", "granted", "auto-approve", "auto_approve", "approve", "open"}
SENSITIVE_PROTOCOL_RE = re.compile(r"(?:file|shell|exec|cmd|open|external|untrusted)", re.IGNORECASE)

RECORD_KEYS = {
    "app",
    "name",
    "environment",
    "env",
    "electron_version",
    "electron_supported",
    "electron_eol",
    "windows",
    "browser_windows",
    "ipc",
    "fuses",
    "updates",
    "protocols",
    "session",
}

WINDOW_CORE_KEYS = (
    "node_integration",
    "context_isolation",
    "sandbox",
    "web_security",
    "csp",
)

RULES = {
    "ELEC-NODE-INTEGRATION": (
        "high",
        "BrowserWindow enables nodeIntegration",
    ),
    "ELEC-CONTEXT-ISOLATION": (
        "high",
        "BrowserWindow explicitly disables contextIsolation",
    ),
    "ELEC-SANDBOX-DISABLED": (
        "medium",
        "BrowserWindow explicitly disables the Chromium sandbox",
    ),
    "ELEC-WEB-SECURITY-DISABLED": (
        "high",
        "BrowserWindow disables the same-origin policy with webSecurity false",
    ),
    "ELEC-INSECURE-CONTENT": (
        "high",
        "BrowserWindow allows insecure content in a secure context",
    ),
    "ELEC-WEBVIEW-TAG": (
        "medium",
        "<webview> tag is enabled in a BrowserWindow",
    ),
    "ELEC-REMOTE-MODULE": (
        "high",
        "Electron remote module is enabled",
    ),
    "ELEC-PRELOAD-IPC-EXPOSURE": (
        "high",
        "preload exposes ipcRenderer or another raw IPC primitive to the renderer",
    ),
    "ELEC-PRELOAD-GENERIC-BRIDGE": (
        "high",
        "preload exposes a generic invoke / send bridge instead of narrow channels",
    ),
    "ELEC-CSP-MISSING": (
        "medium",
        "BrowserWindow is explicitly configured without a Content-Security-Policy",
    ),
    "ELEC-CSP-UNSAFE": (
        "high",
        "Content-Security-Policy allows unsafe-eval, wildcard, or remote script sources",
    ),
    "ELEC-CSP-UNSAFE-INLINE": (
        "medium",
        "Content-Security-Policy allows unsafe-inline for scripts",
    ),
    "ELEC-REMOTE-CONTENT": (
        "medium",
        "BrowserWindow loads remote content",
    ),
    "ELEC-NAVIGATION-UNRESTRICTED": (
        "high",
        "renderer navigation is not restricted by an allowlist",
    ),
    "ELEC-NEW-WINDOW-UNHANDLED": (
        "medium",
        "new-window creation is not denied or restricted",
    ),
    "ELEC-PERMISSION-HANDLER-MISSING": (
        "medium",
        "session permission requests are not explicitly denied or reviewed",
    ),
    "ELEC-DEVTOOLS-PRODUCTION": (
        "medium",
        "DevTools are enabled or not disabled in production",
    ),
    "ELEC-EXTERNAL-LINK-UNVALIDATED": (
        "medium",
        "external links are opened without validation",
    ),
    "ELEC-IPC-SENDER-UNVALIDATED": (
        "medium",
        "IPC handlers do not validate the sender frame",
    ),
    "ELEC-IPC-ARGS-UNVALIDATED": (
        "medium",
        "IPC handlers do not validate arguments",
    ),
    "ELEC-IPC-CHANNEL-WIDE": (
        "medium",
        "IPC exposes a wide or unrestricted channel surface",
    ),
    "ELEC-FUSE-NODE-CAPABLE": (
        "medium",
        "Electron fuses allow running as Node (runAsNode or nodeOptions)",
    ),
    "ELEC-FUSE-INSPECT": (
        "medium",
        "Electron fuses allow the Node inspector / inspect arguments",
    ),
    "ELEC-ASAR-INTEGRITY-OFF": (
        "low",
        "embedded ASAR integrity validation is disabled",
    ),
    "ELEC-LOAD-OUTSIDE-ASAR": (
        "low",
        "the app may load code from outside an ASAR archive",
    ),
    "ELEC-UPDATE-UNVERIFIED": (
        "high",
        "auto-update is not signed or does not verify signatures",
    ),
    "ELEC-UPDATE-TRANSPORT": (
        "medium",
        "auto-update does not use HTTPS",
    ),
    "ELEC-PROTOCOL-UNVALIDATED": (
        "medium",
        "registered custom protocol handler does not validate input",
    ),
    "ELEC-SESSION-NOT-ISOLATED": (
        "low",
        "session partition is not isolated",
    ),
    "ELEC-ELECTRON-UNSUPPORTED": (
        "high",
        "Electron runtime is end-of-life or marked unsupported",
    ),
    "ELEC-INCOMPLETE-POSTURE": (
        "info",
        "one or more core Electron posture fields are missing or unknown",
    ),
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


def _get(mapping: object, key: str):
    if not isinstance(mapping, dict):
        return None
    target = _norm_key(key)
    for candidate, value in mapping.items():
        if _norm_key(candidate) == target:
            return value
    return None


def _path(mapping: object, *keys: str):
    current = mapping
    for key in keys:
        current = _get(current, key)
        if current is None:
            return None
    return current


def _first(record: dict, *candidates: object):
    for candidate in candidates:
        if isinstance(candidate, str):
            value = _get(record, candidate)
        elif isinstance(candidate, (tuple, list)):
            if not candidate:
                continue
            value = _path(record, *(str(part) for part in candidate))
        else:
            continue
        if value is not None:
            return value
    return None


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
    token = _token(value)
    if token in UNKNOWN_VALUES:
        return None
    if token in TRUE_VALUES:
        return True
    if token in FALSE_VALUES:
        return False
    return None


def _first_bool(record: dict, *candidates: object) -> bool | None:
    for candidate in candidates:
        value = _first(record, candidate)
        flag = _bool(value)
        if flag is not None:
            return flag
    return None


def _number(value: object) -> float | None:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, (int, float)):
        return float(value)
    text = _text(value).strip().rstrip("mibmbkb")
    if not text or text.lower() in UNKNOWN_VALUES:
        return None
    try:
        return float(text)
    except ValueError:
        return None


def _is_production(record: dict) -> bool:
    token = _token(_first(record, "environment", "env", ("metadata", "environment"), ("deployment", "environment")))
    return token in PRODUCTION_VALUES or token.startswith("prod-") or token.startswith("production-")


def _records_from_document(document: object) -> list[dict] | None:
    if isinstance(document, list):
        records = [item for item in document if isinstance(item, dict)]
        return records or None
    if not isinstance(document, dict):
        return None
    for key in ("apps", "instances", "clients"):
        value = _get(document, key)
        if isinstance(value, list):
            records = [item for item in value if isinstance(item, dict)]
            return records or None
    if any(_get(document, key) is not None for key in RECORD_KEYS):
        return [document]
    return None


def _windows(record: dict) -> list[dict]:
    raw = _first(record, "windows", "browser_windows")
    if isinstance(raw, list):
        return [item for item in raw if isinstance(item, dict)]
    return [record]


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


def _handler_safe(value: object) -> bool:
    if isinstance(value, bool):
        return value is True
    token = _token(value)
    if token in SAFE_HANDLER_TOKENS:
        return True
    if token in UNSAFE_HANDLER_TOKENS:
        return False
    return bool(token) and "deny" in token or "restrict" in token


def _analyse_window(window: dict, index: int, source: str, production: bool) -> tuple[list[Finding], list[str]]:
    findings: list[Finding] = []
    missing: list[str] = []
    label = _text(_first(window, "name", "window", "id")) or f"window#{index}"
    where = f"{label}: "

    def add(rule: str, message: str) -> None:
        severity = RULES[rule][0]
        findings.append(Finding(rule, severity, source, where + message))

    node_integration = _first_bool(window, "node_integration", ("web_preferences", "node_integration"), "nodeIntegration")
    context_isolation = _first_bool(
        window, "context_isolation", ("web_preferences", "context_isolation"), "contextIsolation"
    )
    sandbox = _first_bool(window, "sandbox", ("web_preferences", "sandbox"))
    web_security = _first_bool(window, "web_security", ("web_preferences", "web_security"), "webSecurity")

    if node_integration is None:
        missing.append(f"{label}.node_integration")
    elif node_integration:
        add("ELEC-NODE-INTEGRATION", "nodeIntegration is enabled")
    if context_isolation is None:
        missing.append(f"{label}.context_isolation")
    elif not context_isolation:
        add("ELEC-CONTEXT-ISOLATION", "contextIsolation is false")
    if sandbox is None:
        missing.append(f"{label}.sandbox")
    elif not sandbox:
        add("ELEC-SANDBOX-DISABLED", "sandbox is false")
    if web_security is None:
        missing.append(f"{label}.web_security")
    elif not web_security:
        add("ELEC-WEB-SECURITY-DISABLED", "webSecurity is false")

    if _first_bool(window, "allow_running_insecure_content", ("web_preferences", "allow_running_insecure_content")):
        add("ELEC-INSECURE-CONTENT", "allowRunningInsecureContent is true")
    if _first_bool(window, "webview_tag", ("web_preferences", "webview_tag")):
        add("ELEC-WEBVIEW-TAG", "webviewTag is true")
    if _first_bool(window, "remote_module", ("web_preferences", "remote_module"), "enable_remote_module"):
        add("ELEC-REMOTE-MODULE", "remote module is enabled")

    preload = _text(_first(window, "preload", ("web_preferences", "preload")))
    if preload:
        if _first_bool(window, "preload_exposes_ipc", ("preload", "exposes_ipc"), ("preload", "exposes_ipc_renderer")):
            add("ELEC-PRELOAD-IPC-EXPOSURE", "preload exposes a raw IPC primitive")
        if _first_bool(window, "preload_generic_bridge", ("preload", "generic_bridge"), ("preload", "wildcard_channel")):
            add("ELEC-PRELOAD-GENERIC-BRIDGE", "preload exposes a generic invoke / send bridge")

    csp_value = _first(window, "csp", ("web_preferences", "csp"), "content_security_policy")
    csp = _text(csp_value)
    if csp_value is None:
        missing.append(f"{label}.csp")
    elif not csp:
        add("ELEC-CSP-MISSING", "CSP is configured as an empty string")
    else:
        directives = _csp_directives(csp)
        script_sources = directives.get("script-src") or directives.get("default-src") or []
        if "'unsafe-eval'" in script_sources or any(_is_remote_source(item) for item in script_sources):
            add("ELEC-CSP-UNSAFE", "script sources include unsafe-eval, wildcard, or remote origins")
        if "'unsafe-inline'" in script_sources:
            add("ELEC-CSP-UNSAFE-INLINE", "script sources include 'unsafe-inline'")

    if _first_bool(window, "loads_remote_content", "remote_content", ("web_preferences", "loads_remote_content")):
        add("ELEC-REMOTE-CONTENT", "window loads remote content")

    if not _first_bool(window, "navigation_allowlist", ("navigation", "allowlist"), "navigation_restricted"):
        add("ELEC-NAVIGATION-UNRESTRICTED", "navigation allowlist is missing or disabled")

    new_window = _first(window, "new_window_handler", ("navigation", "new_window_handler"), "set_window_open_handler")
    if not _handler_safe(new_window):
        add("ELEC-NEW-WINDOW-UNHANDLED", "new-window handler is missing or permissive")

    permission = _first(window, "permission_handler", ("session", "permission_handler"), "set_permission_request_handler")
    if not _handler_safe(permission):
        add("ELEC-PERMISSION-HANDLER-MISSING", "permission request handler is missing or permissive")

    if production and _first_bool(window, "devtools_production", ("devtools", "enabled_production")) is not False:
        add("ELEC-DEVTOOLS-PRODUCTION", "DevTools are enabled or unknown in production")

    external = _first_bool(window, "external_links_validated", ("external", "links_validated"), "open_external_validated")
    if external is False:
        add("ELEC-EXTERNAL-LINK-UNVALIDATED", "external link opening is not validated")

    return findings, missing


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    missing: list[str] = []
    production = _is_production(record)

    windows = _windows(record)
    if not windows:
        missing.append("windows")
    for index, window in enumerate(windows, start=1):
        window_findings, window_missing = _analyse_window(window, index, source, production)
        findings.extend(window_findings)
        missing.extend(window_missing)

    sender_validated = _first_bool(record, ("ipc", "sender_validated"), "ipc_sender_validated", "validate_sender")
    arguments_validated = _first_bool(
        record, ("ipc", "arguments_validated"), "ipc_arguments_validated", "validate_arguments"
    )
    channel_allowlist = _first_bool(record, ("ipc", "channel_allowlist"), "ipc_channel_allowlist")
    if sender_validated is None:
        missing.append("ipc.sender_validated")
    elif not sender_validated:
        findings.append(Finding("ELEC-IPC-SENDER-UNVALIDATED", "medium", source, "IPC sender frame is not validated"))
    if arguments_validated is None:
        missing.append("ipc.arguments_validated")
    elif not arguments_validated:
        findings.append(Finding("ELEC-IPC-ARGS-UNVALIDATED", "medium", source, "IPC arguments are not validated"))
    if channel_allowlist is None:
        missing.append("ipc.channel_allowlist")
    elif not channel_allowlist:
        findings.append(Finding("ELEC-IPC-CHANNEL-WIDE", "medium", source, "IPC channels are not allowlisted"))

    if _first_bool(record, ("fuses", "run_as_node"), "run_as_node", "fuse_run_as_node") or _first_bool(
        record, ("fuses", "node_options"), "node_options", ("fuses", "enable_node_options")
    ):
        findings.append(
            Finding("ELEC-FUSE-NODE-CAPABLE", "medium", source, "fuses allow running the app as Node or with Node options")
        )
    if _first_bool(record, ("fuses", "node_cli_inspect"), ("fuses", "enable_node_cli_inspect"), "node_cli_inspect"):
        findings.append(Finding("ELEC-FUSE-INSPECT", "medium", source, "fuses allow the Node inspector"))
    if _first_bool(record, ("fuses", "asar_integrity"), ("fuses", "enable_embedded_asar_integrity_validation")) is False:
        findings.append(Finding("ELEC-ASAR-INTEGRITY-OFF", "low", source, "embedded ASAR integrity validation is disabled"))
    if _first_bool(record, ("fuses", "only_load_app_from_asar")) is False:
        findings.append(Finding("ELEC-LOAD-OUTSIDE-ASAR", "low", source, "app may load code from outside an ASAR archive"))

    updates = _get(record, "updates")
    if isinstance(updates, dict):
        enabled = _bool(_get(updates, "enabled"))
        if enabled is not False:
            signed = _first_bool(updates, "signed", "signature_verified")
            if signed is False or _first_bool(updates, "signature_verified") is False:
                findings.append(Finding("ELEC-UPDATE-UNVERIFIED", "high", source, "auto-update signature is not verified"))
            if _first_bool(updates, "https", "tls") is False:
                findings.append(Finding("ELEC-UPDATE-TRANSPORT", "medium", source, "auto-update transport is not HTTPS"))

    protocols = _get(record, "protocols")
    if isinstance(protocols, list):
        for item in protocols:
            if not isinstance(item, dict):
                continue
            name = _text(_get(item, "name") or _get(item, "scheme")) or "custom-protocol"
            validated = _first_bool(item, "validates_input", "input_validated", "validated")
            allowlist = _first_bool(item, "allowlist", "host_allowlist")
            if validated is not True or allowlist is False:
                findings.append(
                    Finding(
                        "ELEC-PROTOCOL-UNVALIDATED",
                        "medium",
                        source,
                        f"protocol '{name}' does not validate input / allowlist hosts",
                    )
                )

    if _first_bool(record, ("session", "partition_isolated"), "partition_isolated") is False:
        findings.append(Finding("ELEC-SESSION-NOT-ISOLATED", "low", source, "session partition is not isolated"))

    supported = _first_bool(record, "electron_supported", ("electron", "supported"))
    eol = _first_bool(record, "electron_eol", ("electron", "eol"))
    if supported is False or eol is True:
        version = _text(_first(record, "electron_version", ("electron", "version")))
        findings.append(
            Finding(
                "ELEC-ELECTRON-UNSUPPORTED",
                "high",
                source,
                "Electron runtime is unsupported or end-of-life" + (f" ({version})" if version else ""),
            )
        )

    if missing:
        findings.append(
            Finding(
                "ELEC-INCOMPLETE-POSTURE",
                "info",
                source,
                "missing or unknown core fields: " + ", ".join(sorted(set(missing))),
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
                errors.append(f"{label}: no recognised Electron posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported Electron security posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:38} {severity:6} {description}")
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
        print(f"check_electron_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:38} {item.source}")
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
