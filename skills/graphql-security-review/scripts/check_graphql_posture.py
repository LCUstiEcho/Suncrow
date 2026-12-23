#!/usr/bin/env python3
"""Offline heuristic checks for exported GraphQL security posture and SDL files.

Accepted input is a local JSON / JSONL posture export or a local ``.graphql`` / ``.gql``
schema snapshot. A posture record describes one service or endpoint; a JSON list, or an
object with a ``services`` / ``endpoints`` / ``apis`` / ``instances`` list, is also accepted.
The schema is intentionally vendor-neutral and accepts common flat or nested keys such as::

    {
      "service": "orders-graphql",
      "environment": "production",
      "schema": {
        "introspection": {"enabled": true, "requires_auth": true, "public": false},
        "playground": {"enabled": false}
      },
      "query": {
        "max_depth": 12,
        "max_complexity": 1000,
        "static_cost_accounts_for_lists": true,
        "max_aliases": 20,
        "execution_timeout_ms": 5000
      },
      "request": {
        "batching": {"enabled": true, "max_batch_size": 5},
        "rate_limit": {"enabled": true},
        "persisted_queries_required": true
      },
      "authorization": {
        "field_level": true,
        "mutation_level": true,
        "object_level": true,
        "multi_tenant": true,
        "tenant_scoped": true,
        "sensitive_fields": ["User.email"],
        "sensitive_fields_guarded": true
      },
      "transport": {
        "cors_origins": ["https://app.example"],
        "cors_credentials": true,
        "cookie_auth": true,
        "csrf_protection": true,
        "mutations_over_get": false
      },
      "subscriptions": {
        "enabled": true,
        "auth_required": true,
        "origin_validation": true,
        "max_connections": 10
      },
      "errors": {"debug": false, "stacktraces": false},
      "uploads": {
        "enabled": true,
        "max_bytes": 5242880,
        "allowed_types": ["image/png"]
      }
    }

SDL mode reports heuristic candidates from field names and declared directives only. It
cannot prove that a resolver is unauthenticated: authorization may live in resolver code.
The checker never sends GraphQL requests, never performs introspection, never sends deep,
complex, aliased or batched queries, never invokes mutations or subscriptions, and never
modifies input.

Usage:
    python check_graphql_posture.py --input graphql-posture.json
    python check_graphql_posture.py --input ./exports --json --fail-on high
    python check_graphql_posture.py --input schema.graphql
    python check_graphql_posture.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, unreadable input, parse error or no recognised record.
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
SUPPORTED_SUFFIXES = {".json", ".jsonl", ".graphql", ".gql"}

TRUE_VALUES = {
    "1",
    "true",
    "yes",
    "on",
    "enabled",
    "required",
    "authenticated",
    "private",
    "restricted",
}
FALSE_VALUES = {
    "0",
    "false",
    "no",
    "off",
    "disabled",
    "none",
    "not-required",
    "anonymous",
    "public",
    "open",
}
UNLIMITED_VALUES = {
    "0",
    "zero",
    "unlimited",
    "infinite",
    "infinity",
    "no-limit",
    "nolimit",
    "without-limit",
    "disabled",
    "off",
    "none",
    "null",
}
UNKNOWN_VALUES = {"", "unknown", "n/a", "na", "?", "-", "unset", "not-set", "not set"}
PRODUCTION_VALUES = {"prod", "production", "live", "prd"}

AUTH_DIRECTIVES = {
    "auth",
    "authenticated",
    "authorize",
    "authorized",
    "authorization",
    "requiresauth",
    "requireauth",
    "guard",
    "guarded",
    "hasrole",
    "haspermission",
    "withauth",
    "requirepermission",
    "isauthenticated",
}
SENSITIVE_FIELD_RE = re.compile(
    r"(?:password|passwd|secret|token|credential|private.?key|api.?key|"
    r"ssn|social.?security|credit.?card|payment|billing|email|phone|"
    r"audit|permission|role|session|refresh.?token)",
    re.IGNORECASE,
)
ADMIN_DEBUG_FIELD_RE = re.compile(
    r"(?:debug|internal|admin|impersonat|sudo|root|dump|raw.?sql|"
    r"export.?all|feature.?flag)",
    re.IGNORECASE,
)
FLEXIBLE_SCALAR_RE = re.compile(r"\b(?:Upload|JSON|Any|Object|Mixed)\b", re.IGNORECASE)

RECORD_KEYS = {
    "service",
    "endpoint",
    "api",
    "environment",
    "env",
    "schema",
    "introspection",
    "introspection_enabled",
    "playground",
    "playground_enabled",
    "query",
    "limits",
    "validation",
    "request",
    "batching",
    "rate_limit",
    "persisted_queries",
    "authorization",
    "auth",
    "transport",
    "cors",
    "authentication",
    "subscriptions",
    "errors",
    "observability",
    "uploads",
}

RULES = {
    "GQL-INTROSPECTION-PRODUCTION": (
        "medium",
        "introspection is public or unauthenticated in production",
    ),
    "GQL-PLAYGROUND-PRODUCTION": (
        "medium",
        "GraphiQL / playground is public or unauthenticated in production",
    ),
    "GQL-QUERY-DEPTH-UNBOUNDED": (
        "medium",
        "query depth limit is missing, zero, disabled or unlimited",
    ),
    "GQL-QUERY-COMPLEXITY-UNBOUNDED": (
        "medium",
        "query complexity / cost limit is missing, zero, disabled or unlimited",
    ),
    "GQL-COMPLEXITY-LIST-UNWEIGHTED": (
        "medium",
        "static query cost is enabled but does not account for list pagination or multipliers",
    ),
    "GQL-ALIAS-LIMIT-UNBOUNDED": (
        "low",
        "alias limit is missing, zero, disabled or unlimited",
    ),
    "GQL-BATCH-SIZE-UNBOUNDED": (
        "medium",
        "HTTP query batching is enabled without a positive maximum batch size",
    ),
    "GQL-RATE-LIMIT-DISABLED": (
        "medium",
        "GraphQL request rate limiting is explicitly disabled",
    ),
    "GQL-TIMEOUT-UNBOUNDED": (
        "low",
        "query execution timeout is missing, zero, disabled or unlimited",
    ),
    "GQL-PERSISTED-QUERY-OPTIONAL": (
        "low",
        "production accepts arbitrary queries instead of requiring persisted queries",
    ),
    "GQL-FIELD-AUTH-MISSING": (
        "high",
        "field-level authorization is explicitly disabled",
    ),
    "GQL-MUTATION-AUTH-MISSING": (
        "high",
        "mutation-level authorization is explicitly disabled",
    ),
    "GQL-OBJECT-AUTH-MISSING": (
        "high",
        "object / resolver-level authorization is explicitly disabled",
    ),
    "GQL-TENANT-ISOLATION-MISSING": (
        "high",
        "multi-tenant service is not explicitly tenant-scoped",
    ),
    "GQL-SENSITIVE-FIELD-UNGUARDED": (
        "high",
        "sensitive fields are explicitly unguarded or listed as public",
    ),
    "GQL-CORS-WILDCARD-CREDENTIALS": (
        "high",
        "wildcard CORS origin is combined with credentialed requests",
    ),
    "GQL-CSRF-PROTECTION-MISSING": (
        "medium",
        "cookie-authenticated requests do not enable CSRF protection",
    ),
    "GQL-MUTATION-OVER-GET": (
        "high",
        "GraphQL mutations are allowed over HTTP GET",
    ),
    "GQL-SUBSCRIPTION-AUTH-MISSING": (
        "high",
        "subscriptions are enabled without explicit authorization requirements",
    ),
    "GQL-SUBSCRIPTION-ORIGIN-OPEN": (
        "medium",
        "WebSocket subscription origin validation is disabled",
    ),
    "GQL-SUBSCRIPTION-CONNECTION-UNBOUNDED": (
        "low",
        "subscription connections are not bounded by a positive limit",
    ),
    "GQL-ERROR-DEBUG-PRODUCTION": (
        "medium",
        "production errors expose debug output or stack traces",
    ),
    "GQL-UPLOAD-UNBOUNDED": (
        "medium",
        "GraphQL uploads have no size bound or no allowed media-type constraint",
    ),
    "GQL-SDL-MUTATION-AUTH-UNKNOWN": (
        "info",
        "SDL mutation fields have no recognised authorization directive",
    ),
    "GQL-SDL-SUBSCRIPTION-AUTH-UNKNOWN": (
        "info",
        "SDL subscription fields have no recognised authorization directive",
    ),
    "GQL-SDL-SENSITIVE-FIELD-UNKNOWN": (
        "info",
        "sensitive-looking SDL field has no recognised authorization directive",
    ),
    "GQL-SDL-ADMIN-DEBUG-FIELD": (
        "low",
        "administrative or debug-looking SDL field is exposed without a recognised guard",
    ),
    "GQL-SDL-FLEXIBLE-SCALAR": (
        "info",
        "SDL exposes a flexible or upload scalar that needs explicit validation review",
    ),
    "GQL-INCOMPLETE-POSTURE": (
        "info",
        "one or more core GraphQL posture fields are missing or unknown",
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
    text = _token(value)
    if text in UNKNOWN_VALUES:
        return None
    if text in TRUE_VALUES:
        return True
    if text in FALSE_VALUES:
        return False
    return None


def _first_bool(record: dict, *candidates: object) -> bool | None:
    for candidate in candidates:
        value = _first(record, candidate)
        flag = _bool(value)
        if flag is not None:
            return flag
    return None


def _items(value: object) -> list[str]:
    if value is None:
        return []
    if isinstance(value, (list, tuple, set)):
        return [text for item in value if (text := _text(item))]
    if isinstance(value, dict):
        return [text for key, flag in value.items() if _bool(flag) is not False and (text := _text(key))]
    text = _text(value)
    if not text or text.lower() in UNKNOWN_VALUES:
        return []
    return [item.strip() for item in re.split(r"[,\n]+", text) if item.strip()]


def _number(value: object) -> int | float | None:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, (int, float)):
        return value
    text = _text(value).replace("_", "")
    if not text or text.lower() in UNKNOWN_VALUES:
        return None
    try:
        return float(text) if "." in text else int(text)
    except ValueError:
        return None


def _limit_state(value: object) -> str | None:
    if value is None:
        return None
    if isinstance(value, bool):
        return "unbounded" if value is False else None
    token = _token(value)
    if token in UNLIMITED_VALUES:
        return "unbounded"
    number = _number(value)
    if number is None:
        return None
    return "bounded" if number > 0 else "unbounded"


def _first_limit(record: dict, *candidates: object) -> str | None:
    for candidate in candidates:
        value = _first(record, candidate)
        state = _limit_state(value)
        if state is not None:
            return state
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
    for key in ("services", "endpoints", "apis", "instances"):
        value = _get(document, key)
        if isinstance(value, list):
            records = [item for item in value if isinstance(item, dict)]
            return records or None
    if any(_get(document, key) is not None for key in RECORD_KEYS):
        return [document]
    return None


def analyse_record(record: dict, source: str) -> list[Finding]:
    findings: list[Finding] = []
    missing: list[str] = []
    production = _is_production(record)

    intro_enabled = _first_bool(
        record,
        "introspection_enabled",
        "introspection",
        ("schema", "introspection_enabled"),
        ("schema", "introspection"),
        ("schema", "introspection", "enabled"),
    )
    intro_public = _first_bool(
        record,
        "introspection_public",
        "public_introspection",
        ("schema", "introspection_public"),
        ("schema", "introspection", "public"),
    )
    intro_requires_auth = _first_bool(
        record,
        "introspection_requires_auth",
        "introspection_auth_required",
        ("schema", "introspection", "requires_auth"),
        ("schema", "introspection", "auth_required"),
    )
    if intro_enabled is None:
        missing.append("schema.introspection.enabled")
    elif intro_enabled:
        if intro_public is True or (production and intro_requires_auth is False):
            findings.append(
                Finding(
                    "GQL-INTROSPECTION-PRODUCTION",
                    "medium",
                    source,
                    "introspection is public or unauthenticated in production",
                )
            )
        elif production and intro_public is None and intro_requires_auth is None:
            missing.append("schema.introspection.requires_auth")

    playground_enabled = _first_bool(
        record,
        "playground_enabled",
        "graphiql_enabled",
        ("schema", "playground_enabled"),
        ("schema", "playground"),
        ("schema", "playground", "enabled"),
        ("schema", "graphiql", "enabled"),
    )
    playground_public = _first_bool(
        record,
        "playground_public",
        ("schema", "playground", "public"),
        ("schema", "graphiql", "public"),
    )
    playground_requires_auth = _first_bool(
        record,
        "playground_requires_auth",
        ("schema", "playground", "requires_auth"),
        ("schema", "graphiql", "requires_auth"),
    )
    if playground_enabled is None:
        missing.append("schema.playground.enabled")
    elif playground_enabled:
        if playground_public is True or (production and playground_requires_auth is False):
            findings.append(
                Finding(
                    "GQL-PLAYGROUND-PRODUCTION",
                    "medium",
                    source,
                    "GraphiQL / playground is public or unauthenticated in production",
                )
            )
        elif production and playground_public is None and playground_requires_auth is None:
            missing.append("schema.playground.requires_auth")

    depth = _first_limit(
        record,
        "max_depth",
        "query_depth_limit",
        ("query", "max_depth"),
        ("query", "depth_limit"),
        ("limits", "max_depth"),
        ("validation", "max_depth"),
    )
    if depth is None:
        missing.append("query.max_depth")
    elif depth == "unbounded":
        findings.append(
            Finding(
                "GQL-QUERY-DEPTH-UNBOUNDED",
                "medium",
                source,
                "query depth limit is missing, zero, disabled or unlimited",
            )
        )

    complexity = _first_limit(
        record,
        "max_complexity",
        "query_complexity_limit",
        ("query", "max_complexity"),
        ("query", "complexity_limit"),
        ("limits", "max_complexity"),
        ("validation", "max_complexity"),
    )
    if complexity is None:
        missing.append("query.max_complexity")
    elif complexity == "unbounded":
        findings.append(
            Finding(
                "GQL-QUERY-COMPLEXITY-UNBOUNDED",
                "medium",
                source,
                "query complexity / cost limit is missing, zero, disabled or unlimited",
            )
        )

    list_cost = _first_bool(
        record,
        "static_cost_accounts_for_lists",
        "complexity_accounts_for_lists",
        "list_cost_weighted",
        ("query", "static_cost_accounts_for_lists"),
        ("query", "complexity_accounts_for_lists"),
        ("query", "cost", "accounts_for_lists"),
    )
    if complexity == "bounded":
        if list_cost is False:
            findings.append(
                Finding(
                    "GQL-COMPLEXITY-LIST-UNWEIGHTED",
                    "medium",
                    source,
                    "static query cost does not account for list pagination or multipliers",
                )
            )
        elif list_cost is None:
            missing.append("query.static_cost_accounts_for_lists")

    alias_limit = _first_limit(
        record,
        "max_aliases",
        ("query", "max_aliases"),
        ("query", "alias_limit"),
        ("limits", "max_aliases"),
    )
    if alias_limit is None:
        missing.append("query.max_aliases")
    elif alias_limit == "unbounded":
        findings.append(
            Finding(
                "GQL-ALIAS-LIMIT-UNBOUNDED",
                "low",
                source,
                "alias limit is missing, zero, disabled or unlimited",
            )
        )

    batching_enabled = _first_bool(
        record,
        "batching_enabled",
        "batching",
        ("request", "batching_enabled"),
        ("request", "batching", "enabled"),
        ("batching", "enabled"),
    )
    if batching_enabled is None:
        missing.append("request.batching.enabled")
    elif batching_enabled:
        batch_size = _first_limit(
            record,
            "max_batch_size",
            ("request", "max_batch_size"),
            ("request", "batching", "max_batch_size"),
            ("batching", "max_batch_size"),
            ("limits", "max_batch_size"),
        )
        if batch_size is None:
            missing.append("request.batching.max_batch_size")
        elif batch_size == "unbounded":
            findings.append(
                Finding(
                    "GQL-BATCH-SIZE-UNBOUNDED",
                    "medium",
                    source,
                    "HTTP query batching is enabled without a positive maximum batch size",
                )
            )

    rate_limit = _first_bool(
        record,
        "rate_limit_enabled",
        "rate_limiting",
        ("request", "rate_limit_enabled"),
        ("request", "rate_limit", "enabled"),
        ("rate_limit", "enabled"),
        ("limits", "rate_limit_enabled"),
    )
    if rate_limit is None:
        missing.append("request.rate_limit.enabled")
    elif rate_limit is False:
        findings.append(
            Finding(
                "GQL-RATE-LIMIT-DISABLED",
                "medium",
                source,
                "GraphQL request rate limiting is explicitly disabled",
            )
        )

    timeout = _first_limit(
        record,
        "execution_timeout_ms",
        "query_timeout_ms",
        ("query", "execution_timeout_ms"),
        ("query", "timeout_ms"),
        ("limits", "timeout_ms"),
    )
    if timeout is None:
        missing.append("query.execution_timeout_ms")
    elif timeout == "unbounded":
        findings.append(
            Finding(
                "GQL-TIMEOUT-UNBOUNDED",
                "low",
                source,
                "query execution timeout is missing, zero, disabled or unlimited",
            )
        )

    persisted_required = _first_bool(
        record,
        "persisted_queries_required",
        "require_persisted_queries",
        ("request", "persisted_queries_required"),
        ("persisted_queries", "required"),
    )
    if production:
        if persisted_required is None:
            missing.append("request.persisted_queries_required")
        elif persisted_required is False:
            findings.append(
                Finding(
                    "GQL-PERSISTED-QUERY-OPTIONAL",
                    "low",
                    source,
                    "production accepts arbitrary queries instead of requiring persisted queries",
                )
            )

    field_auth = _first_bool(
        record,
        "field_level_authorization",
        "field_level_auth",
        "field_authz",
        ("authorization", "field_level"),
        ("authorization", "field_level_authorization"),
        ("authorization", "field_level_auth"),
        ("auth", "field_level"),
    )
    if field_auth is None:
        missing.append("authorization.field_level")
    elif field_auth is False:
        findings.append(
            Finding(
                "GQL-FIELD-AUTH-MISSING",
                "high",
                source,
                "field-level authorization is explicitly disabled",
            )
        )

    mutation_auth = _first_bool(
        record,
        "mutation_authorization",
        "mutation_level_authorization",
        ("authorization", "mutation_level"),
        ("authorization", "mutation_authorization"),
        ("authorization", "mutation_auth_required"),
        ("auth", "mutation_level"),
    )
    if mutation_auth is None:
        missing.append("authorization.mutation_level")
    elif mutation_auth is False:
        findings.append(
            Finding(
                "GQL-MUTATION-AUTH-MISSING",
                "high",
                source,
                "mutation-level authorization is explicitly disabled",
            )
        )

    object_auth = _first_bool(
        record,
        "object_authorization",
        "object_level_authorization",
        ("authorization", "object_level"),
        ("authorization", "object_authorization"),
        ("authorization", "resolver_level"),
        ("auth", "object_level"),
    )
    if object_auth is None:
        missing.append("authorization.object_level")
    elif object_auth is False:
        findings.append(
            Finding(
                "GQL-OBJECT-AUTH-MISSING",
                "high",
                source,
                "object / resolver-level authorization is explicitly disabled",
            )
        )

    multi_tenant = _first_bool(
        record,
        "multi_tenant",
        "multitenant",
        ("authorization", "multi_tenant"),
        ("context", "multi_tenant"),
    )
    tenant_scoped = _first_bool(
        record,
        "tenant_scoped",
        "tenant_isolation",
        ("authorization", "tenant_scoped"),
        ("authorization", "tenant_isolation"),
    )
    if multi_tenant is True:
        if tenant_scoped is None:
            missing.append("authorization.tenant_scoped")
        elif tenant_scoped is False:
            findings.append(
                Finding(
                    "GQL-TENANT-ISOLATION-MISSING",
                    "high",
                    source,
                    "multi-tenant service is not explicitly tenant-scoped",
                )
            )

    sensitive_fields = _items(
        _first(
            record,
            "sensitive_fields",
            ("authorization", "sensitive_fields"),
            ("schema", "sensitive_fields"),
        )
    )
    public_sensitive = _items(
        _first(
            record,
            "public_sensitive_fields",
            "public_fields",
            ("authorization", "public_sensitive_fields"),
        )
    )
    sensitive_guarded = _first_bool(
        record,
        "sensitive_fields_guarded",
        ("authorization", "sensitive_fields_guarded"),
    )
    if public_sensitive:
        findings.append(
            Finding(
                "GQL-SENSITIVE-FIELD-UNGUARDED",
                "high",
                source,
                "public sensitive field(s): " + ", ".join(public_sensitive[:8]),
            )
        )
    elif sensitive_fields:
        if sensitive_guarded is None:
            missing.append("authorization.sensitive_fields_guarded")
        elif sensitive_guarded is False:
            findings.append(
                Finding(
                    "GQL-SENSITIVE-FIELD-UNGUARDED",
                    "high",
                    source,
                    "sensitive fields are marked unguarded: " + ", ".join(sensitive_fields[:8]),
                )
            )

    origins = _items(
        _first(
            record,
            "cors_origins",
            "allowed_origins",
            ("transport", "cors_origins"),
            ("transport", "allowed_origins"),
            ("cors", "origins"),
            ("cors", "allowed_origins"),
        )
    )
    cors_credentials = _first_bool(
        record,
        "cors_credentials",
        "allow_credentials",
        ("transport", "cors_credentials"),
        ("cors", "credentials"),
        ("cors", "allow_credentials"),
    )
    if any(item.strip() in {"*", "any", "all", "wildcard", "null"} for item in origins) and cors_credentials is True:
        findings.append(
            Finding(
                "GQL-CORS-WILDCARD-CREDENTIALS",
                "high",
                source,
                "wildcard CORS origin is combined with credentialed requests",
            )
        )

    cookie_auth = _first_bool(
        record,
        "cookie_auth",
        "cookie_authentication",
        ("transport", "cookie_auth"),
        ("authentication", "cookies"),
        ("authentication", "cookie_auth"),
    )
    csrf = _first_bool(
        record,
        "csrf_protection",
        ("transport", "csrf_protection"),
        ("transport", "csrf"),
    )
    if cookie_auth is True:
        if csrf is None:
            missing.append("transport.csrf_protection")
        elif csrf is False:
            findings.append(
                Finding(
                    "GQL-CSRF-PROTECTION-MISSING",
                    "medium",
                    source,
                    "cookie-authenticated requests do not enable CSRF protection",
                )
            )

    mutation_over_get = _first_bool(
        record,
        "mutations_over_get",
        "get_mutations",
        ("transport", "mutations_over_get"),
        ("transport", "get_mutations"),
    )
    if mutation_over_get is True:
        findings.append(
            Finding(
                "GQL-MUTATION-OVER-GET",
                "high",
                source,
                "GraphQL mutations are allowed over HTTP GET",
            )
        )

    subscriptions_enabled = _first_bool(
        record,
        "subscriptions_enabled",
        ("subscriptions", "enabled"),
        ("transport", "subscriptions_enabled"),
    )
    if subscriptions_enabled is True:
        sub_auth = _first_bool(
            record,
            "subscription_auth_required",
            ("subscriptions", "auth_required"),
            ("subscriptions", "authorization_required"),
        )
        if sub_auth is None:
            missing.append("subscriptions.auth_required")
        elif sub_auth is False:
            findings.append(
                Finding(
                    "GQL-SUBSCRIPTION-AUTH-MISSING",
                    "high",
                    source,
                    "subscriptions are enabled without explicit authorization requirements",
                )
            )

        origin_validation = _first_bool(
            record,
            "subscription_origin_validation",
            ("subscriptions", "origin_validation"),
            ("subscriptions", "validate_origin"),
        )
        if origin_validation is False:
            findings.append(
                Finding(
                    "GQL-SUBSCRIPTION-ORIGIN-OPEN",
                    "medium",
                    source,
                    "WebSocket subscription origin validation is disabled",
                )
            )
        elif origin_validation is None:
            missing.append("subscriptions.origin_validation")

        connection_limit = _first_limit(
            record,
            "subscription_max_connections",
            ("subscriptions", "max_connections"),
            ("subscriptions", "connection_limit"),
        )
        if connection_limit is None:
            missing.append("subscriptions.max_connections")
        elif connection_limit == "unbounded":
            findings.append(
                Finding(
                    "GQL-SUBSCRIPTION-CONNECTION-UNBOUNDED",
                    "low",
                    source,
                    "subscription connections are not bounded by a positive limit",
                )
            )

    debug_errors = _first_bool(
        record,
        "debug_errors",
        "expose_stacktraces",
        "expose_stack_traces",
        ("errors", "debug"),
        ("errors", "stacktraces"),
        ("errors", "stack_traces"),
        ("errors", "expose_stacktraces"),
        ("observability", "debug_errors"),
    )
    if production and debug_errors is True:
        findings.append(
            Finding(
                "GQL-ERROR-DEBUG-PRODUCTION",
                "medium",
                source,
                "production errors expose debug output or stack traces",
            )
        )

    uploads_enabled = _first_bool(
        record,
        "uploads_enabled",
        ("uploads", "enabled"),
        ("transport", "uploads_enabled"),
    )
    if uploads_enabled is True:
        upload_size = _first_limit(
            record,
            "upload_max_bytes",
            ("uploads", "max_bytes"),
            ("uploads", "max_size_bytes"),
        )
        allowed_types_value = _first(
            record,
            "upload_allowed_types",
            ("uploads", "allowed_types"),
            ("uploads", "allowed_mime_types"),
        )
        allowed_types = _items(allowed_types_value)
        problems: list[str] = []
        if upload_size is None:
            missing.append("uploads.max_bytes")
        elif upload_size == "unbounded":
            problems.append("no positive size bound")
        if allowed_types_value is not None and not allowed_types:
            problems.append("no allowed media-type constraint")
        elif allowed_types_value is None:
            missing.append("uploads.allowed_types")
        if problems:
            findings.append(
                Finding(
                    "GQL-UPLOAD-UNBOUNDED",
                    "medium",
                    source,
                    "GraphQL uploads have " + " and ".join(problems),
                )
            )

    if missing:
        unique_missing = list(dict.fromkeys(missing))
        findings.append(
            Finding(
                "GQL-INCOMPLETE-POSTURE",
                "info",
                source,
                "missing/unknown: " + ", ".join(unique_missing),
            )
        )
    return findings


def _sanitize_sdl(text: str) -> str:
    output: list[str] = []
    index = 0
    while index < len(text):
        if text.startswith('"""', index):
            output.extend((" ", " ", " "))
            index += 3
            while index < len(text) and not text.startswith('"""', index):
                output.append("\n" if text[index] == "\n" else " ")
                index += 1
            if index < len(text):
                output.extend((" ", " ", " "))
                index += 3
            continue
        character = text[index]
        if character == "#":
            while index < len(text) and text[index] != "\n":
                output.append(" ")
                index += 1
            if index < len(text):
                output.append("\n")
                index += 1
            continue
        if character == '"':
            output.append(" ")
            index += 1
            while index < len(text):
                current = text[index]
                if current == "\\":
                    output.append(" ")
                    index += 1
                    if index < len(text):
                        output.append("\n" if text[index] == "\n" else " ")
                        index += 1
                    continue
                if current == '"':
                    output.append(" ")
                    index += 1
                    break
                output.append("\n" if current == "\n" else " ")
                index += 1
            continue
        output.append(character)
        index += 1
    return "".join(output)


def _matching_brace(text: str, opening: int) -> int | None:
    depth = 0
    for index in range(opening, len(text)):
        if text[index] == "{":
            depth += 1
        elif text[index] == "}":
            depth -= 1
            if depth == 0:
                return index
    return None


def _root_type_names(clean_sdl: str) -> dict[str, str]:
    roots = {"query": "Query", "mutation": "Mutation", "subscription": "Subscription"}
    match = re.search(r"\bschema\b[^{]*\{([^}]*)\}", clean_sdl, re.DOTALL)
    if match:
        for operation, type_name in re.findall(r"\b(query|mutation|subscription)\s*:\s*([_A-Za-z][_0-9A-Za-z]*)", match.group(1)):
            roots[operation] = type_name
    return roots


def _fields_from_body(body: str) -> list[tuple[str, set[str]]]:
    fields: list[tuple[str, set[str]]] = []
    pending: list[str] = []
    paren_depth = 0
    for line in body.splitlines():
        if not pending and not line.strip():
            continue
        pending.append(line)
        paren_depth += line.count("(") - line.count(")")
        if paren_depth > 0:
            continue
        chunk = "\n".join(pending)
        pending = []
        match = re.match(r"\s*([_A-Za-z][_0-9A-Za-z]*)\s*(?:\(|:)", chunk)
        if not match:
            paren_depth = 0
            continue
        directives = {
            re.sub(r"[^a-z0-9]+", "", name.lower())
            for name in re.findall(r"@([_A-Za-z][_0-9A-Za-z]*)", chunk)
        }
        fields.append((match.group(1), directives))
        paren_depth = 0
    return fields


def _object_fields(clean_sdl: str, type_name: str) -> list[tuple[str, set[str]]]:
    fields: list[tuple[str, set[str]]] = []
    pattern = re.compile(
        r"\b(?:extend\s+)?type\s+" + re.escape(type_name) + r"\b[^{]*\{",
        re.MULTILINE,
    )
    for match in pattern.finditer(clean_sdl):
        opening = clean_sdl.find("{", match.start(), match.end())
        if opening < 0:
            continue
        closing = _matching_brace(clean_sdl, opening)
        if closing is None:
            continue
        fields.extend(_fields_from_body(clean_sdl[opening + 1 : closing]))
    return fields


def analyse_sdl(text: str, source: str) -> list[Finding]:
    clean = _sanitize_sdl(text)
    roots = _root_type_names(clean)
    findings: list[Finding] = []
    by_operation: dict[str, list[tuple[str, set[str]]]] = {}
    for operation, type_name in roots.items():
        by_operation[operation] = _object_fields(clean, type_name)

    for operation in ("mutation", "subscription"):
        unguarded = [name for name, directives in by_operation[operation] if not directives & AUTH_DIRECTIVES]
        if unguarded:
            rule = (
                "GQL-SDL-MUTATION-AUTH-UNKNOWN"
                if operation == "mutation"
                else "GQL-SDL-SUBSCRIPTION-AUTH-UNKNOWN"
            )
            findings.append(
                Finding(
                    rule,
                    "info",
                    source,
                    f"{len(unguarded)} {operation} field(s) lack a recognised authorization directive: "
                    + ", ".join(unguarded[:10]),
                )
            )

    for operation, fields in by_operation.items():
        for name, directives in fields:
            guarded = bool(directives & AUTH_DIRECTIVES)
            if not guarded and SENSITIVE_FIELD_RE.search(name):
                findings.append(
                    Finding(
                        "GQL-SDL-SENSITIVE-FIELD-UNKNOWN",
                        "info",
                        source,
                        f"{roots[operation]}.{name} looks sensitive and has no recognised authorization directive",
                    )
                )
            if not guarded and ADMIN_DEBUG_FIELD_RE.search(name):
                findings.append(
                    Finding(
                        "GQL-SDL-ADMIN-DEBUG-FIELD",
                        "low",
                        source,
                        f"{roots[operation]}.{name} looks administrative or debug-oriented and is not explicitly guarded",
                    )
                )
    if FLEXIBLE_SCALAR_RE.search(clean):
        scalars = sorted({match.group(0) for match in FLEXIBLE_SCALAR_RE.finditer(clean)})
        findings.append(
            Finding(
                "GQL-SDL-FLEXIBLE-SCALAR",
                "info",
                source,
                "schema exposes flexible or upload scalar(s): " + ", ".join(scalars),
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
                errors.append(f"{path}: no .json / .jsonl / .graphql / .gql exports found")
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
        if path.suffix.lower() in {".graphql", ".gql"}:
            if not text.strip():
                errors.append(f"{path}: empty SDL file")
                continue
            records_seen += 1
            findings.extend(analyse_sdl(text, str(path)))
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
                errors.append(f"{label}: no recognised GraphQL posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported GraphQL security posture and SDL.")
    parser.add_argument("--input", "-i", action="append", dest="inputs", default=[])
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--fail-on", choices=list(FAIL_THRESHOLDS), default="none")
    parser.add_argument("--list-rules", action="store_true")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:42} {severity:6} {description}")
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
        print(f"check_graphql_posture: {len(files)} file(s), {records_seen} record(s)")
        for error in errors:
            print(f"ERROR {error}")
        for item in findings:
            print(f"{item.severity.upper():6} {item.rule:42} {item.source}")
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
