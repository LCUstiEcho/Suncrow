#!/usr/bin/env python3
"""Offline heuristic checks for exported OAuth 2.0 / OIDC client and scope posture.

Accepted input is a local JSON / JSONL posture export. A record describes one OAuth client
(or identity provider client registration) and is intentionally vendor-neutral::

    {
      "client_id": "web-app",
      "environment": "production",
      "client_type": "confidential",
      "token_endpoint_auth_method": "private_key_jwt",
      "client_secret_storage": "vault",
      "grants": {"enabled": ["authorization_code", "refresh_token"], "implicit_enabled": false,
                 "password_grant_enabled": false, "client_credentials_enabled": false},
      "redirect": {"uris": ["https://app.example/callback"], "exact_match": true,
                   "http_allowed": false, "localhost_allowed": false, "open_redirect": false},
      "pkce": {"required": true, "method": "S256", "plain_allowed": false},
      "tokens": {"access_token_lifetime_seconds": 900, "refresh_token_lifetime_days": 30,
                 "refresh_token_rotation": true, "reuse_detection": true,
                 "id_token_lifetime_seconds": 300, "dpop_required": true, "mtls_bound": true},
      "scopes": {"default": ["openid", "profile"], "allowed": ["openid", "profile", "read:orders"],
                 "wildcard_scopes": false, "admin_scope_requestable": false,
                 "scope_minimization": true, "offline_access_requires_consent": true,
                 "consent_required": true, "unvalidated_scope_passthrough": false},
      "client_registration": {"dynamic_registration_enabled": false, "client_secret_required": true,
                              "client_secret_expiry_days": 90},
      "endpoints": {"authorization_tls": true, "token_tls": true, "introspection_public": false,
                    "cors_wildcard": false},
      "audit": {"token_issuance_logged": true, "refresh_reuse_logged": true,
                "client_changes_logged": true}
    }

The script only parses local exports. It never calls an authorization server, starts a login flow,
introspects or revokes tokens, tests redirect URIs, or modifies client configuration. Findings are
heuristic candidates for a human reviewer who also reads the client and identity provider policy.

Usage:
    python check_oauth_scope_posture.py --input oauth-clients.json
    python check_oauth_scope_posture.py --input ./exports --json --fail-on high
    python check_oauth_scope_posture.py --list-rules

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

UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}
WEAK_SECRET_STORAGE = {"plaintext", "plain", "env", "env-var", "config", "git", "repo", "hardcoded", "file"}
BROAD_SCOPES = {"*", "admin", "all", "full", "superuser", "root", "write:all", "read:all", "manage:all", "*:*"}
PLAINTEXT_METHODS = {"none", "plain", "client_secret_post_plain"}

WRAPPER_KEYS = ("clients", "records", "oauth_clients", "applications", "apps", "services", "instances")
RECORD_HINTS = {
    "client_id",
    "client",
    "name",
    "environment",
    "client_type",
    "grants",
    "redirect",
    "redirect_uris",
    "pkce",
    "tokens",
    "scopes",
    "client_registration",
    "endpoints",
    "audit",
}

RULES = {
    "OAUTH-IMPLICIT-GRANT-ENABLED": ("high", "implicit grant is enabled"),
    "OAUTH-PASSWORD-GRANT-ENABLED": ("high", "resource owner password credentials grant is enabled"),
    "OAUTH-CLIENT-CREDENTIALS-ADMIN-SCOPE": ("high", "client credentials grant can obtain broad or admin scopes"),
    "OAUTH-REDIRECT-WILDCARD": ("high", "redirect URI contains a wildcard or wildcard matching is enabled"),
    "OAUTH-REDIRECT-INSECURE-SCHEME": ("high", "redirect URI allows plaintext HTTP or a non-HTTPS custom scheme"),
    "OAUTH-REDIRECT-LOOPBACK-PRODUCTION": ("medium", "loopback redirect is allowed in production"),
    "OAUTH-REDIRECT-OPEN-REDIRECT": ("high", "redirect URI matching is loose or open redirect is enabled"),
    "OAUTH-PKCE-MISSING": ("high", "PKCE is not required for the authorization code flow"),
    "OAUTH-PKCE-PLAIN-ALLOWED": ("medium", "PKCE plain method is allowed"),
    "OAUTH-TOKEN-AUTH-NONE": ("medium", "confidential client uses token endpoint auth method none"),
    "OAUTH-CLIENT-SECRET-PLAINTEXT": ("high", "client secret is stored in plaintext, environment variables or source control"),
    "OAUTH-CLIENT-SECRET-NO-EXPIRY": ("medium", "client secret has no expiry or expiry is above 365 days"),
    "OAUTH-ACCESS-TOKEN-LONG-LIVED": ("medium", "access token lifetime is missing, zero or above one hour"),
    "OAUTH-REFRESH-TOKEN-NO-ROTATION": ("medium", "refresh token rotation is disabled"),
    "OAUTH-REFRESH-REUSE-DETECTION-OFF": ("medium", "refresh token reuse detection is disabled"),
    "OAUTH-REFRESH-TOKEN-LONG-LIVED": ("medium", "refresh token lifetime is missing, zero or above 90 days"),
    "OAUTH-ID-TOKEN-LONG-LIVED": ("low", "ID token lifetime is missing, zero or above one hour"),
    "OAUTH-NO-SENDER-CONSTRAINING": ("medium", "tokens are not sender-constrained (no DPoP and no mTLS binding)"),
    "OAUTH-SCOPE-WILDCARD": ("high", "wildcard or unbounded scopes are allowed"),
    "OAUTH-ADMIN-SCOPE-REQUESTABLE": ("high", "clients can request administrative or broad write scopes"),
    "OAUTH-DEFAULT-SCOPE-BROAD": ("medium", "default scopes include administrative or broad write scopes"),
    "OAUTH-SCOPE-MINIMIZATION-OFF": ("low", "scope minimization is not enforced"),
    "OAUTH-OFFLINE-ACCESS-NO-CONSENT": ("medium", "offline_access / refresh tokens can be obtained without consent"),
    "OAUTH-CONSENT-DISABLED": ("medium", "user consent is disabled for third-party or broad clients"),
    "OAUTH-DYNAMIC-SCOPE-PASSTHROUGH": ("high", "unvalidated client-requested scopes are passed through to the authorization server"),
    "OAUTH-DYNAMIC-CLIENT-REGISTRATION": ("medium", "dynamic client registration is enabled without additional controls"),
    "OAUTH-CLIENT-SECRET-REQUIRED-OFF": ("high", "confidential client registration does not require a client secret"),
    "OAUTH-INTROSPECTION-PUBLIC": ("high", "token introspection endpoint is public or unauthenticated"),
    "OAUTH-ENDPOINT-TLS-OFF": ("high", "authorization, token or userinfo endpoint does not require TLS"),
    "OAUTH-CORS-WILDCARD": ("medium", "token or userinfo endpoint CORS allows wildcard origins"),
    "OAUTH-AUDIT-TOKEN-ISSUANCE-OFF": ("low", "token issuance is not audit-logged"),
    "OAUTH-AUDIT-REFRESH-REUSE-OFF": ("low", "refresh token reuse is not audit-logged"),
    "OAUTH-AUDIT-CLIENT-CHANGES-OFF": ("low", "client registration / secret changes are not audit-logged"),
    "OAUTH-INCOMPLETE-POSTURE": ("info", "one or more core OAuth/OIDC posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("grants.enabled", ("grants.enabled", "grants")),
    ("redirect.uris", ("redirect.uris", "redirect.redirect_uris")),
    ("pkce.required", ("pkce.required",)),
    ("tokens.access_token_lifetime_seconds", ("tokens.access_token_lifetime_seconds", "tokens.access_token_lifetime")),
    ("scopes.allowed", ("scopes.allowed", "scopes.allowed_scopes")),
    ("endpoints.token_tls", ("endpoints.token_tls", "endpoints.token_endpoint_tls")),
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
        if low in {"1", "true", "yes", "on", "enabled", "required", "strict", "confidential"}:
            return True
        if low in {"0", "false", "no", "off", "disabled", "none", "public", "open", "insecure"}:
            return False
    return None


def _text(value: object) -> str:
    return "" if value is MISSING or value is None else str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    if isinstance(value, (list, tuple, set, dict)) and len(value) == 0:
        return True
    return False


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        low = value.strip().lower()
        if low in {"", "none", "null", "unlimited", "infinite", "0"}:
            return 0.0
        try:
            return float(low)
        except ValueError:
            return None
    return None


def _items(value: object) -> list[str]:
    if isinstance(value, str):
        return [part.strip() for part in value.replace(";", ",").split(",") if part.strip()]
    if isinstance(value, (list, tuple, set)):
        return [str(item).strip() for item in value if str(item).strip()]
    return []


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


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    environment = _text(_lookup(record, "environment", "env")).lower()
    production = environment in PRODUCTION_VALUES or environment == ""
    client_type = _text(_lookup(record, "client_type", "client.type")).lower()
    grants = [item.lower() for item in _items(_lookup(record, "grants.enabled", "grants"))]
    if not grants:
        grants = ["authorization_code"] if _bool(_lookup(record, "grants.authorization_code")) is True else grants
    scopes = _items(_lookup(record, "scopes.allowed", "scopes.allowed_scopes", "allowed_scopes"))
    lower_scopes = [scope.lower() for scope in scopes]
    default_scopes = [scope.lower() for scope in _items(_lookup(record, "scopes.default", "default_scopes"))]

    if _bool(_lookup(record, "grants.implicit_enabled", "grants.implicit")) is True or "implicit" in grants:
        findings.append(_finding("OAUTH-IMPLICIT-GRANT-ENABLED", source, "implicit grant is enabled"))
    if _bool(_lookup(record, "grants.password_grant_enabled", "grants.password", "grants.ropc")) is True or "password" in grants:
        findings.append(_finding("OAUTH-PASSWORD-GRANT-ENABLED", source, "resource owner password grant is enabled"))
    if _bool(_lookup(record, "grants.client_credentials_enabled", "grants.client_credentials")) is True or "client_credentials" in grants:
        if any(scope in BROAD_SCOPES or scope.endswith(":admin") or scope.startswith("write:") for scope in lower_scopes) or _bool(
            _lookup(record, "grants.client_credentials_broad_scope", "grants.client_credentials_admin")
        ) is True:
            findings.append(
                _finding("OAUTH-CLIENT-CREDENTIALS-ADMIN-SCOPE", source, "client_credentials can obtain broad / admin scopes")
            )

    redirect = _lookup(record, "redirect.uris", "redirect.redirect_uris", "redirect_uris")
    uris = _items(redirect)
    redirect_section = _lookup(record, "redirect")
    if _bool(_lookup(record, "redirect.wildcards", "redirect.wildcard_allowed")) is True or any("*" in uri for uri in uris):
        findings.append(_finding("OAUTH-REDIRECT-WILDCARD", source, "redirect URI contains a wildcard"))
    if _bool(_lookup(record, "redirect.http_allowed", "redirect.allow_http")) is True or any(
        uri.lower().startswith("http://") for uri in uris
    ):
        findings.append(_finding("OAUTH-REDIRECT-INSECURE-SCHEME", source, "redirect URI allows plaintext HTTP"))
    if production and (
        _bool(_lookup(record, "redirect.localhost_allowed", "redirect.loopback_allowed")) is True
        or any("localhost" in uri.lower() or "127.0.0.1" in uri for uri in uris)
    ):
        findings.append(_finding("OAUTH-REDIRECT-LOOPBACK-PRODUCTION", source, "loopback redirect is allowed in production"))
    if _bool(_lookup(record, "redirect.open_redirect", "redirect.loose_match")) is True or _bool(
        _lookup(record, "redirect.exact_match", "redirect.exact_uri_match")
    ) is False:
        findings.append(_finding("OAUTH-REDIRECT-OPEN-REDIRECT", source, "redirect URI matching is loose or open redirect is enabled"))

    pkce_required = _bool(_lookup(record, "pkce.required", "pkce.enforced"))
    if pkce_required is False or (pkce_required is None and client_type in {"public", "native", "spa"}):
        findings.append(_finding("OAUTH-PKCE-MISSING", source, "PKCE is not required for the authorization code flow"))
    pkce_method = _text(_lookup(record, "pkce.method", "pkce.code_challenge_method")).lower()
    if _bool(_lookup(record, "pkce.plain_allowed", "pkce.allow_plain")) is True or pkce_method == "plain":
        findings.append(_finding("OAUTH-PKCE-PLAIN-ALLOWED", source, "PKCE plain method is allowed"))

    method = _text(_lookup(record, "token_endpoint_auth_method", "client.token_endpoint_auth_method")).lower()
    if client_type == "confidential" and (method in PLAINTEXT_METHODS or _bool(_lookup(record, "client.token_endpoint_auth_none")) is True):
        findings.append(_finding("OAUTH-TOKEN-AUTH-NONE", source, f"confidential client token_endpoint_auth_method={method or 'none'!r}"))
    storage = _text(_lookup(record, "client_secret_storage", "client.secret_storage")).lower()
    if storage in WEAK_SECRET_STORAGE:
        findings.append(_finding("OAUTH-CLIENT-SECRET-PLAINTEXT", source, f"client secret storage is {storage!r}"))
    secret_expiry = _number(_lookup(record, "client_registration.client_secret_expiry_days", "client.secret_expiry_days"))
    if secret_expiry is not None and (secret_expiry <= 0 or secret_expiry > 365) and storage not in {"none", "public-client", "pkce"}:
        findings.append(_finding("OAUTH-CLIENT-SECRET-NO-EXPIRY", source, "client secret expiry is missing, zero or above 365 days"))

    access_lifetime = _number(_lookup(record, "tokens.access_token_lifetime_seconds", "tokens.access_token_lifetime"))
    if access_lifetime is not None and (access_lifetime <= 0 or access_lifetime > 3600):
        findings.append(_finding("OAUTH-ACCESS-TOKEN-LONG-LIVED", source, "access token lifetime is zero/unbounded or above one hour"))
    refresh_lifetime = _number(_lookup(record, "tokens.refresh_token_lifetime_days", "tokens.refresh_token_lifetime"))
    if _bool(_lookup(record, "tokens.refresh_token_rotation", "tokens.refresh_rotation")) is False:
        findings.append(_finding("OAUTH-REFRESH-TOKEN-NO-ROTATION", source, "refresh token rotation is disabled"))
    if _bool(_lookup(record, "tokens.reuse_detection", "tokens.refresh_reuse_detection")) is False:
        findings.append(_finding("OAUTH-REFRESH-REUSE-DETECTION-OFF", source, "refresh token reuse detection is disabled"))
    if refresh_lifetime is not None and (refresh_lifetime <= 0 or refresh_lifetime > 90):
        findings.append(_finding("OAUTH-REFRESH-TOKEN-LONG-LIVED", source, "refresh token lifetime is zero/unbounded or above 90 days"))
    id_lifetime = _number(_lookup(record, "tokens.id_token_lifetime_seconds", "tokens.id_token_lifetime"))
    if id_lifetime is not None and (id_lifetime <= 0 or id_lifetime > 3600):
        findings.append(_finding("OAUTH-ID-TOKEN-LONG-LIVED", source, "ID token lifetime is zero/unbounded or above one hour"))
    if (
        _bool(_lookup(record, "tokens.dpop_required", "tokens.dpop_bound")) is not True
        and _bool(_lookup(record, "tokens.mtls_bound", "tokens.sender_constrained")) is not True
    ):
        findings.append(_finding("OAUTH-NO-SENDER-CONSTRAINING", source, "tokens are not DPoP or mTLS sender-constrained"))

    if _bool(_lookup(record, "scopes.wildcard_scopes", "scopes.wildcard_allowed")) is True or any(
        "*" in scope or scope in {"all", "full", "superuser"} for scope in lower_scopes
    ):
        findings.append(_finding("OAUTH-SCOPE-WILDCARD", source, f"wildcard or unbounded scope present: {lower_scopes!r}"))
    if _bool(_lookup(record, "scopes.admin_scope_requestable", "scopes.admin_scopes_allowed")) is True or any(
        scope in BROAD_SCOPES for scope in lower_scopes
    ):
        findings.append(_finding("OAUTH-ADMIN-SCOPE-REQUESTABLE", source, "administrative or broad write scope is requestable"))
    if any(scope in BROAD_SCOPES for scope in default_scopes):
        findings.append(_finding("OAUTH-DEFAULT-SCOPE-BROAD", source, f"default scopes include broad scope: {default_scopes!r}"))
    if _bool(_lookup(record, "scopes.scope_minimization", "scopes.minimization_enforced")) is False:
        findings.append(_finding("OAUTH-SCOPE-MINIMIZATION-OFF", source, "scope minimization is disabled"))
    if _bool(_lookup(record, "scopes.offline_access_requires_consent", "scopes.offline_access_consent")) is False:
        findings.append(_finding("OAUTH-OFFLINE-ACCESS-NO-CONSENT", source, "offline_access can be granted without consent"))
    if _bool(_lookup(record, "scopes.consent_required", "consent.required")) is False and (
        "offline_access" in lower_scopes or "refresh_token" in grants
    ):
        findings.append(_finding("OAUTH-CONSENT-DISABLED", source, "user consent is disabled while refresh/offline access is possible"))
    if _bool(_lookup(record, "scopes.unvalidated_scope_passthrough", "scopes.scope_passthrough")) is True:
        findings.append(_finding("OAUTH-DYNAMIC-SCOPE-PASSTHROUGH", source, "unvalidated requested scopes are passed through"))

    if _bool(_lookup(record, "client_registration.dynamic_registration_enabled", "dynamic_registration_enabled")) is True:
        findings.append(_finding("OAUTH-DYNAMIC-CLIENT-REGISTRATION", source, "dynamic client registration is enabled"))
    if client_type == "confidential" and _bool(
        _lookup(record, "client_registration.client_secret_required", "client_secret_required")
    ) is False:
        findings.append(_finding("OAUTH-CLIENT-SECRET-REQUIRED-OFF", source, "confidential client does not require a client secret"))

    if _bool(_lookup(record, "endpoints.introspection_public", "endpoints.introspection_unauthenticated")) is True:
        findings.append(_finding("OAUTH-INTROSPECTION-PUBLIC", source, "introspection endpoint is public or unauthenticated"))
    if any(
        _bool(_lookup(record, path)) is False
        for path in ("endpoints.authorization_tls", "endpoints.token_tls", "endpoints.userinfo_tls")
    ):
        findings.append(_finding("OAUTH-ENDPOINT-TLS-OFF", source, "authorization, token or userinfo endpoint does not require TLS"))
    if _bool(_lookup(record, "endpoints.cors_wildcard", "cors_wildcard")) is True:
        findings.append(_finding("OAUTH-CORS-WILDCARD", source, "OAuth endpoint CORS allows wildcard origins"))

    if _bool(_lookup(record, "audit.token_issuance_logged", "audit.token_issuance")) is False:
        findings.append(_finding("OAUTH-AUDIT-TOKEN-ISSUANCE-OFF", source, "token issuance is not audit-logged"))
    if _bool(_lookup(record, "audit.refresh_reuse_logged", "audit.refresh_reuse")) is False:
        findings.append(_finding("OAUTH-AUDIT-REFRESH-REUSE-OFF", source, "refresh token reuse is not audit-logged"))
    if _bool(_lookup(record, "audit.client_changes_logged", "audit.client_changes")) is False:
        findings.append(_finding("OAUTH-AUDIT-CLIENT-CHANGES-OFF", source, "client changes are not audit-logged"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("OAUTH-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised OAuth/OIDC posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported OAuth 2.0 / OIDC posture.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:40} {severity:6} {description}")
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
        print(f"check_oauth_scope_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:40} {item.source}")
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
