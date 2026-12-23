#!/usr/bin/env python3
"""Offline heuristic checks for SAML metadata, OIDC discovery and OAuth client exports.

Accepts local files:

* SAML 2.0 metadata XML (``EntityDescriptor`` / ``SPSSODescriptor`` / ``IDPSSODescriptor``);
* OIDC discovery JSON (``issuer`` / ``id_token_signing_alg_values_supported`` / ...);
* OAuth/OIDC client exports (``redirect_uris`` or ``redirectUris``; scalar or list, nested objects);
  scalar grant / response type values and space-delimited response types such as ``code token`` are
  normalised before checking for implicit flows.

It never contacts an IdP, never validates a signature and never modifies the input.

Usage:
    python check_idp_metadata.py --input metadata.xml
    python check_idp_metadata.py --input ./exports --json --fail-on high
    python check_idp_metadata.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input or an unrecognised / unparseable file.
"""

from __future__ import annotations

import argparse
import json
import sys
import xml.etree.ElementTree as ET
from dataclasses import asdict, dataclass
from pathlib import Path
from urllib.parse import urlsplit

SEVERITIES = ("high", "medium", "low", "info")
SEVERITY_RANK = {name: index for index, name in enumerate(SEVERITIES)}
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
SUFFIXES = {".xml", ".json"}
LOOPBACK_HOSTS = {"localhost", "127.0.0.1", "::1"}
IMPLICIT_RESPONSE_TYPES = {"token", "id_token", "token id_token"}

RULES = {
    "SSO-SAML-UNSIGNED-ASSERTION": ("high", "SAML descriptor does not require signed assertions (WantAssertionsSigned not true)"),
    "SSO-SAML-NO-SIGNING-KEY": ("medium", "SAML descriptor publishes no KeyDescriptor with use=signing"),
    "SSO-SAML-UNSIGNED-AUTHN-REQUEST": ("medium", "IdP descriptor has WantAuthnRequestsSigned not true"),
    "SSO-OIDC-ALG-NONE": ("high", "OIDC id_token signing algorithms include 'none'"),
    "SSO-OIDC-NO-PKCE": ("medium", "OIDC discovery does not advertise S256 code challenge support"),
    "SSO-OAUTH-WILDCARD-REDIRECT": ("high", "redirect URI contains a wildcard"),
    "SSO-OAUTH-PLAINTEXT-REDIRECT": ("medium", "redirect URI uses http:// on a non-loopback host"),
    "SSO-OAUTH-IMPLICIT": ("high", "client allows the implicit grant / token response type"),
}


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _local(tag: str) -> str:
    return tag.split("}", 1)[-1] if "}" in tag else tag


def _truthy(value: object) -> bool:
    return str(value).strip().lower() in {"true", "1", "yes"}


def analyse_saml(root: ET.Element, where: str) -> tuple[list[Finding], bool]:
    findings: list[Finding] = []
    recognised = False
    for element in root.iter():
        name = _local(element.tag)
        if name == "SPSSODescriptor":
            recognised = True
            if not _truthy(element.attrib.get("WantAssertionsSigned")):
                findings.append(
                    Finding(
                        "SSO-SAML-UNSIGNED-ASSERTION",
                        "high",
                        where,
                        f"WantAssertionsSigned={element.attrib.get('WantAssertionsSigned')!r}",
                    )
                )
            signing = [
                child
                for child in element
                if _local(child.tag) == "KeyDescriptor" and str(child.attrib.get("use", "")).lower() == "signing"
            ]
            if not signing:
                findings.append(Finding("SSO-SAML-NO-SIGNING-KEY", "medium", where, "no KeyDescriptor use=signing"))
        if name == "IDPSSODescriptor":
            recognised = True
            if not _truthy(element.attrib.get("WantAuthnRequestsSigned")):
                findings.append(
                    Finding(
                        "SSO-SAML-UNSIGNED-AUTHN-REQUEST",
                        "medium",
                        where,
                        f"WantAuthnRequestsSigned={element.attrib.get('WantAuthnRequestsSigned')!r}",
                    )
                )
    return findings, recognised


def _walk_json(node: object, pointer: str = ""):
    if isinstance(node, dict):
        yield node, pointer
        for key, value in node.items():
            yield from _walk_json(value, f"{pointer}/{key}")
    elif isinstance(node, list):
        for index, item in enumerate(node):
            yield from _walk_json(item, f"{pointer}[{index}]")


def _redirect_uris(node: dict) -> list[str] | None:
    for key in ("redirect_uris", "redirectUris"):
        value = node.get(key)
        if isinstance(value, str):
            return [value]
        if isinstance(value, list):
            return [str(item) for item in value]
    return None


def _string_list(value: object) -> list[str]:
    if isinstance(value, str):
        return [value]
    if isinstance(value, list):
        return [str(item) for item in value]
    return []


def analyse_json(data: object, where: str) -> tuple[list[Finding], bool]:
    findings: list[Finding] = []
    recognised = False
    for node, pointer in _walk_json(data):
        source = f"{where}{pointer or '/'}"

        alg_values = node.get("id_token_signing_alg_values_supported")
        if isinstance(alg_values, list):
            recognised = True
            lowered = [str(item).strip().lower() for item in alg_values]
            if "none" in lowered:
                findings.append(Finding("SSO-OIDC-ALG-NONE", "high", source, f"algorithms: {alg_values}"))
            if "code_challenge_methods_supported" in node:
                challenges = [item.upper() for item in _string_list(node.get("code_challenge_methods_supported"))]
                if "S256" not in challenges:
                    findings.append(Finding("SSO-OIDC-NO-PKCE", "medium", source, f"code_challenge_methods_supported={challenges}"))
            else:
                findings.append(Finding("SSO-OIDC-NO-PKCE", "medium", source, "code_challenge_methods_supported not advertised"))

        uris = _redirect_uris(node)
        if uris is not None:
            recognised = True
            for uri in uris:
                if "*" in uri:
                    findings.append(Finding("SSO-OAUTH-WILDCARD-REDIRECT", "high", source, f"redirect uri {uri!r}"))
                try:
                    parts = urlsplit(uri)
                except ValueError:
                    continue
                if parts.scheme.lower() == "http" and (parts.hostname or "").lower() not in LOOPBACK_HOSTS:
                    findings.append(Finding("SSO-OAUTH-PLAINTEXT-REDIRECT", "medium", source, f"redirect uri {uri!r}"))
            grant_types = [item.strip().lower() for item in _string_list(node.get("grant_types"))]
            response_types = [item.strip().lower() for item in _string_list(node.get("response_types"))]
            response_tokens = {token for item in response_types for token in item.split()}
            if "implicit" in grant_types or bool(response_tokens & IMPLICIT_RESPONSE_TYPES):
                findings.append(Finding("SSO-OAUTH-IMPLICIT", "high", source, "implicit grant / token response type enabled"))
    return findings, recognised


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        path = Path(raw)
        if path.is_dir():
            found = sorted(p for p in path.rglob("*") if p.is_file() and p.suffix.lower() in SUFFIXES)
            if not found:
                errors.append(f"{path}: no .xml or .json metadata files found")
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
    recognised_files = 0
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            errors.append(f"{path}: cannot read: {exc}")
            continue
        stripped = text.lstrip()
        if stripped.startswith("<"):
            try:
                root = ET.fromstring(text)
            except ET.ParseError as exc:
                errors.append(f"{path}: cannot parse XML: {exc}")
                continue
            file_findings, recognised = analyse_saml(root, str(path))
        else:
            try:
                data = json.loads(text)
            except json.JSONDecodeError as exc:
                errors.append(f"{path}: cannot parse JSON: {exc}")
                continue
            file_findings, recognised = analyse_json(data, str(path))
        if not recognised:
            errors.append(f"{path}: no recognised SAML / OIDC / OAuth client structure")
            continue
        recognised_files += 1
        findings.extend(file_findings)
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], findings, errors, recognised_files


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline checks for SAML metadata / OIDC discovery / OAuth client exports.")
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

    files, findings, errors, recognised = scan_paths(args.inputs)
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
        print(f"check_idp_metadata: {len(files)} file(s), {recognised} recognised")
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
