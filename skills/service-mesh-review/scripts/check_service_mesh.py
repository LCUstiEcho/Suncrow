#!/usr/bin/env python3
"""Offline heuristic checks for exported service mesh security posture.

Accepted input is a local JSON / JSONL posture export. A record describes one mesh control plane
and its workload fleet (Istio, Linkerd, Consul Connect, Envoy Gateway, App Mesh or similar) and is
intentionally vendor-neutral::

    {
      "mesh": "prod-mesh",
      "environment": "production",
      "platform": "istio",
      "control_plane": {"version_supported": true, "eol": false, "patch_age_days": 30,
                        "admin_interface_public": false, "admin_mtls_required": true,
                        "admin_auth_enabled": true, "webhook_failure_policy_fail": true,
                        "webhook_timeout_seconds": 10, "rbac_enabled": true,
                        "audit_logging_enabled": true},
      "mtls": {"mode": "STRICT", "permissive_namespaces": false, "peer_auth_enforced": true,
               "sds_enabled": true, "cert_ttl_hours": 24, "cert_rotation_configured": true,
               "trust_domain_isolated": true, "shared_trust_domain": false},
      "workload": {"sidecar_injection_enforced": true, "plaintext_workloads_allowed": false,
                   "host_network_allowed": false, "privileged_allowed": false,
                   "run_as_root_allowed": false, "automount_token_disabled": true,
                   "images_digest_pinned": true, "drop_all_capabilities": true,
                   "proxy_version_current": true, "proxy_drift_count": 0},
      "authorization": {"default_deny": true, "wildcard_rules": false,
                        "rbac_policy_enabled": true, "jwt_auth_enabled": true,
                        "jwt_audience_validated": true, "jwt_issuer_validated": true,
                        "ext_authz_enabled": true, "ext_authz_fail_open": false,
                        "identity_headers_sanitized": true, "legacy_allow_all": false},
      "gateway": {"external_exposed": true, "tls_required": true, "tls_min_version": "1.2",
                  "https_redirect": true, "host_wildcard": false, "waf_enabled": true,
                  "automated_cert_rotation": true, "cert_expiry_days": 90,
                  "direct_pod_exposure": false, "admin_port_public": false},
      "egress": {"registry_only": true, "egress_gateway_enforced": true,
                 "wildcard_egress_allow": false, "tls_origination": true, "audit_logging": true},
      "traffic": {"default_timeout_configured": true, "unbounded_retries": false,
                  "retry_budget": true, "outlier_detection": true,
                  "connection_pool_limits": true, "circuit_breaker_enabled": true},
      "telemetry": {"access_logging_enabled": true, "metrics_enabled": true,
                    "tracing_enabled": true, "sensitive_headers_logged": false,
                    "envoy_admin_restricted": true, "debug_endpoints_disabled": true,
                    "telemetry_sink_authenticated": true}
    }

The script only parses local exports. It never connects to a cluster, calls the Kubernetes or
mesh control-plane API, probes Envoy admin ports, reads workload certificates, sends traffic
through the mesh or changes any policy. Findings are heuristic candidates for a human reviewer
who also reads the live mesh configuration.

Usage:
    python check_service_mesh.py --input service-mesh.json
    python check_service_mesh.py --input ./exports --json --fail-on high
    python check_service_mesh.py --list-rules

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
WEAK_TLS_VERSIONS = {"1.0", "1.1", "tls1.0", "tls1.1", "tlsv1", "tlsv1.0", "tlsv1.1", "sslv3", "ssl3", "ssl3.0"}
STRICT_MTLS_MODES = {"strict"}

WRAPPER_KEYS = ("meshes", "records", "clusters", "service_meshes", "instances", "environments")
RECORD_HINTS = {
    "mesh",
    "platform",
    "environment",
    "control_plane",
    "mtls",
    "workload",
    "authorization",
    "gateway",
    "egress",
    "traffic",
    "telemetry",
}

RULES = {
    "MESH-CONTROL-PLANE-EOL": ("high", "mesh control plane version is end-of-life"),
    "MESH-CONTROL-PLANE-STALE": ("medium", "mesh control plane is more than 180 days behind on patches"),
    "MESH-CONTROL-PLANE-UNSUPPORTED": ("medium", "mesh control plane version is not supported"),
    "MESH-ADMIN-INTERFACE-PUBLIC": ("high", "mesh control plane admin interface is publicly reachable"),
    "MESH-ADMIN-NO-MTLS": ("high", "control-plane internal communication does not require mTLS"),
    "MESH-ADMIN-NO-AUTH": ("high", "mesh control plane API is reachable without strong authentication"),
    "MESH-WEBHOOK-FAIL-OPEN": ("medium", "admission webhook failurePolicy is Ignore / fail-open"),
    "MESH-WEBHOOK-TIMEOUT-UNBOUNDED": ("low", "admission webhook timeout is missing or above 30 seconds"),
    "MESH-RBAC-DISABLED": ("high", "mesh control plane RBAC is disabled"),
    "MESH-AUDIT-LOGGING-OFF": ("medium", "mesh control plane audit logging is disabled"),
    "MESH-MTLS-NOT-STRICT": ("high", "mesh-wide mTLS mode is PERMISSIVE or DISABLE"),
    "MESH-MTLS-PERMISSIVE-NAMESPACE": ("medium", "one or more namespaces run in PERMISSIVE mTLS"),
    "MESH-PEER-AUTH-MISSING": ("high", "no PeerAuthentication / equivalent policy enforces STRICT mTLS"),
    "MESH-SDS-DISABLED": ("high", "workload secrets are not delivered through SDS"),
    "MESH-CERT-TTL-LONG": ("medium", "workload certificate TTL is longer than 168 hours"),
    "MESH-CERT-ROTATION-OFF": ("medium", "workload certificate rotation is not configured"),
    "MESH-TRUST-DOMAIN-SHARED": ("medium", "trust domain / CA is shared across tenants or environments"),
    "MESH-SIDECAR-BYPASS": ("high", "namespaces or pods are exempt from sidecar / proxy injection"),
    "MESH-PLAINTEXT-WORKLOADS": ("medium", "plaintext workloads are allowed to join the mesh"),
    "MESH-HOST-NETWORK-ALLOWED": ("medium", "pods are allowed on the host network"),
    "MESH-PRIVILEGED-ALLOWED": ("high", "privileged containers are allowed in mesh namespaces"),
    "MESH-ROOT-ALLOWED": ("medium", "containers are allowed to run as root"),
    "MESH-AUTOMOUNT-TOKEN": ("medium", "service account token automount is not disabled"),
    "MESH-IMAGE-NOT-PINNED": ("low", "workload images are not pinned by digest"),
    "MESH-CAPABILITIES-NOT-DROPPED": ("low", "containers do not drop all Linux capabilities"),
    "MESH-PROXY-DRIFT": ("medium", "proxy / sidecar versions drift from the control plane"),
    "MESH-AUTHZ-DEFAULT-ALLOW": ("high", "AuthorizationPolicy defaults to allow-all for the mesh or namespace"),
    "MESH-AUTHZ-WILDCARD": ("high", "authorization policy allows wildcard principals, methods or paths"),
    "MESH-RBAC-POLICY-OFF": ("medium", "role-based (RBAC) authorization policy is not enabled"),
    "MESH-JWT-AUTH-OFF": ("medium", "request JWT authentication is disabled"),
    "MESH-JWT-AUDIENCE-UNCHECKED": ("medium", "JWT audience is not validated"),
    "MESH-JWT-ISSUER-UNCHECKED": ("medium", "JWT issuer is not validated"),
    "MESH-EXT-AUTHZ-OFF": ("low", "external authorization is not enabled for sensitive routes"),
    "MESH-EXT-AUTHZ-FAIL-OPEN": ("high", "external authorization fails open when the service is unavailable"),
    "MESH-IDENTITY-HEADER-UNSANITIZED": ("medium", "client-supplied identity headers are forwarded unchecked"),
    "MESH-LEGACY-ALLOW-ALL": ("medium", "a legacy allow-all policy is still present"),
    "MESH-GATEWAY-TLS-OFF": ("high", "ingress gateway accepts plaintext traffic"),
    "MESH-GATEWAY-TLS-WEAK": ("medium", "ingress gateway TLS minimum version is below 1.2"),
    "MESH-GATEWAY-NO-REDIRECT": ("low", "plaintext HTTP is not redirected to HTTPS"),
    "MESH-GATEWAY-HOST-WILDCARD": ("medium", "ingress gateway serves wildcard / any host"),
    "MESH-GATEWAY-NO-WAF": ("low", "ingress gateway has no WAF or request filtering in front of it"),
    "MESH-GATEWAY-CERT-MANUAL": ("medium", "gateway certificate is not rotated automatically"),
    "MESH-GATEWAY-CERT-EXPIRY-SOON": ("medium", "gateway certificate expires within 15 days"),
    "MESH-GATEWAY-DIRECT-POD": ("high", "workloads are directly exposed, bypassing the mesh gateway"),
    "MESH-GATEWAY-ADMIN-PORT-PUBLIC": ("high", "gateway admin / stats port is publicly reachable"),
    "MESH-EGRESS-UNRESTRICTED": ("high", "outbound traffic is not restricted to a registry / allowlist"),
    "MESH-EGRESS-NO-GATEWAY": ("medium", "egress gateway is not enforced for external destinations"),
    "MESH-EGRESS-WILDCARD": ("medium", "egress policy allows wildcard destinations"),
    "MESH-EGRESS-NO-TLS-ORIGINATION": ("low", "mesh does not originate TLS for egress traffic"),
    "MESH-EGRESS-NO-AUDIT": ("low", "egress traffic is not logged for audit"),
    "MESH-NO-TIMEOUTS": ("medium", "no default request timeout is configured"),
    "MESH-UNBOUNDED-RETRIES": ("medium", "retries are unbounded / without retry budget"),
    "MESH-NO-RETRY-BUDGET": ("low", "no retry budget is configured"),
    "MESH-NO-OUTLIER-DETECTION": ("low", "outlier detection (ejection) is not enabled"),
    "MESH-NO-CONNECTION-LIMITS": ("low", "no connection pool limits are configured"),
    "MESH-NO-CIRCUIT-BREAKER": ("low", "no circuit breaker is configured"),
    "MESH-ACCESS-LOGGING-OFF": ("medium", "mesh access logging is disabled"),
    "MESH-METRICS-OFF": ("low", "mesh metrics collection is disabled"),
    "MESH-TRACING-OFF": ("low", "mesh distributed tracing is disabled"),
    "MESH-SENSITIVE-HEADERS-LOGGED": ("medium", "access logs record authorization / cookie / identity headers"),
    "MESH-ENVOY-ADMIN-EXPOSED": ("high", "Envoy / proxy admin interface is not restricted to localhost"),
    "MESH-DEBUG-ENDPOINTS-ENABLED": ("medium", "proxy debug endpoints are enabled"),
    "MESH-TELEMETRY-SINK-UNAUTH": ("medium", "telemetry is exported to an unauthenticated / plaintext sink"),
    "MESH-INCOMPLETE-POSTURE": ("info", "one or more core service mesh posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("mtls.mode", ("mtls.mode",)),
    ("mtls.peer_auth_enforced", ("mtls.peer_auth_enforced",)),
    ("authorization.default_deny", ("authorization.default_deny",)),
    ("workload.sidecar_injection_enforced", ("workload.sidecar_injection_enforced",)),
    ("gateway.tls_required", ("gateway.tls_required",)),
    ("egress.registry_only", ("egress.registry_only",)),
)


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    message: str


def _finding(rule: str, source: str, message: str) -> Finding:
    return Finding(rule=rule, severity=RULES[rule][0], source=source, message=message)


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
        if found:
            return cur
    return MISSING


def _bool(value: object) -> bool | None:
    if isinstance(value, bool):
        return value
    if isinstance(value, str):
        lowered = value.strip().lower()
        if lowered in {"true", "yes", "on", "1", "enabled"}:
            return True
        if lowered in {"false", "no", "off", "0", "disabled"}:
            return False
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return bool(value)
    return None


def _text(value: object) -> str:
    if value is MISSING or value is None:
        return ""
    return str(value).strip()


def _unknown(value: object) -> bool:
    if value is MISSING or value is None:
        return True
    if isinstance(value, str) and value.strip().lower() in UNKNOWN_VALUES:
        return True
    return False


def _number(value: object) -> float | None:
    if isinstance(value, bool) or value is MISSING or value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        try:
            return float(value.strip())
        except ValueError:
            return None
    return None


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

    # ---- control plane ----
    if _bool(_lookup(record, "control_plane.eol", "control_plane.end_of_life")) is True:
        findings.append(_finding("MESH-CONTROL-PLANE-EOL", source, "control plane version is end-of-life"))
    patch_age = _number(_lookup(record, "control_plane.patch_age_days"))
    if patch_age is not None and patch_age > 180:
        findings.append(_finding("MESH-CONTROL-PLANE-STALE", source, f"control plane patch age is {patch_age:g} day(s)"))
    if _bool(_lookup(record, "control_plane.version_supported")) is False:
        findings.append(_finding("MESH-CONTROL-PLANE-UNSUPPORTED", source, "control plane version is not supported"))
    if _bool(_lookup(record, "control_plane.admin_interface_public")) is True:
        findings.append(_finding("MESH-ADMIN-INTERFACE-PUBLIC", source, "control plane admin interface is publicly reachable"))
    if _bool(_lookup(record, "control_plane.admin_mtls_required")) is False:
        findings.append(_finding("MESH-ADMIN-NO-MTLS", source, "control-plane internal communication does not require mTLS"))
    if _bool(_lookup(record, "control_plane.admin_auth_enabled")) is False:
        findings.append(_finding("MESH-ADMIN-NO-AUTH", source, "control plane API is reachable without strong authentication"))
    if _bool(_lookup(record, "control_plane.webhook_failure_policy_fail")) is False:
        findings.append(_finding("MESH-WEBHOOK-FAIL-OPEN", source, "admission webhook failurePolicy is Ignore / fail-open"))
    webhook_timeout = _number(_lookup(record, "control_plane.webhook_timeout_seconds"))
    if webhook_timeout is not None and (webhook_timeout <= 0 or webhook_timeout > 30):
        findings.append(_finding("MESH-WEBHOOK-TIMEOUT-UNBOUNDED", source, f"admission webhook timeout is {webhook_timeout:g} second(s)"))
    if _bool(_lookup(record, "control_plane.rbac_enabled")) is False:
        findings.append(_finding("MESH-RBAC-DISABLED", source, "control plane RBAC is disabled"))
    if _bool(_lookup(record, "control_plane.audit_logging_enabled")) is False:
        findings.append(_finding("MESH-AUDIT-LOGGING-OFF", source, "control plane audit logging is disabled"))

    # ---- mTLS and workload identity ----
    mtls_mode = _text(_lookup(record, "mtls.mode", "mtls.strict")).lower()
    if mtls_mode not in STRICT_MTLS_MODES:
        findings.append(_finding("MESH-MTLS-NOT-STRICT", source, f"mesh-wide mTLS mode is {mtls_mode or 'unset'!r}"))
    if _bool(_lookup(record, "mtls.permissive_namespaces")) is True:
        findings.append(_finding("MESH-MTLS-PERMISSIVE-NAMESPACE", source, "namespaces run in PERMISSIVE mTLS"))
    if _bool(_lookup(record, "mtls.peer_auth_enforced")) is False:
        findings.append(_finding("MESH-PEER-AUTH-MISSING", source, "no PeerAuthentication enforces STRICT mTLS"))
    if _bool(_lookup(record, "mtls.sds_enabled")) is False:
        findings.append(_finding("MESH-SDS-DISABLED", source, "workload secrets are not delivered through SDS"))
    cert_ttl = _number(_lookup(record, "mtls.cert_ttl_hours"))
    if cert_ttl is not None and cert_ttl > 168:
        findings.append(_finding("MESH-CERT-TTL-LONG", source, f"workload certificate TTL is {cert_ttl:g} hour(s)"))
    if _bool(_lookup(record, "mtls.cert_rotation_configured")) is False:
        findings.append(_finding("MESH-CERT-ROTATION-OFF", source, "workload certificate rotation is not configured"))
    if _bool(_lookup(record, "mtls.shared_trust_domain")) is True or _bool(_lookup(record, "mtls.trust_domain_isolated")) is False:
        findings.append(_finding("MESH-TRUST-DOMAIN-SHARED", source, "trust domain / CA is shared across tenants or environments"))

    # ---- workload admission ----
    if _bool(_lookup(record, "workload.sidecar_injection_enforced")) is False:
        findings.append(_finding("MESH-SIDECAR-BYPASS", source, "namespaces or pods are exempt from proxy injection"))
    if _bool(_lookup(record, "workload.plaintext_workloads_allowed")) is True:
        findings.append(_finding("MESH-PLAINTEXT-WORKLOADS", source, "plaintext workloads are allowed to join the mesh"))
    if _bool(_lookup(record, "workload.host_network_allowed")) is True:
        findings.append(_finding("MESH-HOST-NETWORK-ALLOWED", source, "pods are allowed on the host network"))
    if _bool(_lookup(record, "workload.privileged_allowed")) is True:
        findings.append(_finding("MESH-PRIVILEGED-ALLOWED", source, "privileged containers are allowed in mesh namespaces"))
    if _bool(_lookup(record, "workload.run_as_root_allowed")) is True:
        findings.append(_finding("MESH-ROOT-ALLOWED", source, "containers are allowed to run as root"))
    if _bool(_lookup(record, "workload.automount_token_disabled")) is False:
        findings.append(_finding("MESH-AUTOMOUNT-TOKEN", source, "service account token automount is not disabled"))
    if _bool(_lookup(record, "workload.images_digest_pinned")) is False:
        findings.append(_finding("MESH-IMAGE-NOT-PINNED", source, "workload images are not pinned by digest"))
    if _bool(_lookup(record, "workload.drop_all_capabilities")) is False:
        findings.append(_finding("MESH-CAPABILITIES-NOT-DROPPED", source, "containers do not drop all Linux capabilities"))
    drift = _number(_lookup(record, "workload.proxy_drift_count"))
    if _bool(_lookup(record, "workload.proxy_version_current")) is False or (drift is not None and drift > 0):
        detail = f"{drift:g} proxy instance(s) drift" if drift is not None and drift > 0 else "proxy versions drift from the control plane"
        findings.append(_finding("MESH-PROXY-DRIFT", source, detail))

    # ---- authorization ----
    if _bool(_lookup(record, "authorization.default_deny")) is False:
        findings.append(_finding("MESH-AUTHZ-DEFAULT-ALLOW", source, "AuthorizationPolicy defaults to allow-all"))
    if _bool(_lookup(record, "authorization.wildcard_rules")) is True:
        findings.append(_finding("MESH-AUTHZ-WILDCARD", source, "authorization policy allows wildcard principals, methods or paths"))
    if _bool(_lookup(record, "authorization.rbac_policy_enabled")) is False:
        findings.append(_finding("MESH-RBAC-POLICY-OFF", source, "RBAC authorization policy is not enabled"))
    if _bool(_lookup(record, "authorization.jwt_auth_enabled")) is False:
        findings.append(_finding("MESH-JWT-AUTH-OFF", source, "request JWT authentication is disabled"))
    if _bool(_lookup(record, "authorization.jwt_audience_validated")) is False:
        findings.append(_finding("MESH-JWT-AUDIENCE-UNCHECKED", source, "JWT audience is not validated"))
    if _bool(_lookup(record, "authorization.jwt_issuer_validated")) is False:
        findings.append(_finding("MESH-JWT-ISSUER-UNCHECKED", source, "JWT issuer is not validated"))
    if _bool(_lookup(record, "authorization.ext_authz_enabled")) is False:
        findings.append(_finding("MESH-EXT-AUTHZ-OFF", source, "external authorization is not enabled for sensitive routes"))
    if _bool(_lookup(record, "authorization.ext_authz_fail_open")) is True:
        findings.append(_finding("MESH-EXT-AUTHZ-FAIL-OPEN", source, "external authorization fails open when unavailable"))
    if _bool(_lookup(record, "authorization.identity_headers_sanitized")) is False:
        findings.append(_finding("MESH-IDENTITY-HEADER-UNSANITIZED", source, "client-supplied identity headers are forwarded unchecked"))
    if _bool(_lookup(record, "authorization.legacy_allow_all")) is True:
        findings.append(_finding("MESH-LEGACY-ALLOW-ALL", source, "a legacy allow-all policy is still present"))

    # ---- ingress gateway ----
    if _bool(_lookup(record, "gateway.external_exposed")) is True and _bool(_lookup(record, "gateway.tls_required")) is False:
        findings.append(_finding("MESH-GATEWAY-TLS-OFF", source, "ingress gateway accepts plaintext traffic"))
    tls_min = _text(_lookup(record, "gateway.tls_min_version")).lower()
    if tls_min in WEAK_TLS_VERSIONS:
        findings.append(_finding("MESH-GATEWAY-TLS-WEAK", source, f"gateway TLS minimum version is {tls_min!r}"))
    if _bool(_lookup(record, "gateway.https_redirect")) is False:
        findings.append(_finding("MESH-GATEWAY-NO-REDIRECT", source, "plaintext HTTP is not redirected to HTTPS"))
    if _bool(_lookup(record, "gateway.host_wildcard")) is True:
        findings.append(_finding("MESH-GATEWAY-HOST-WILDCARD", source, "ingress gateway serves wildcard / any host"))
    if _bool(_lookup(record, "gateway.waf_enabled")) is False:
        findings.append(_finding("MESH-GATEWAY-NO-WAF", source, "ingress gateway has no WAF or request filtering"))
    if _bool(_lookup(record, "gateway.automated_cert_rotation")) is False:
        findings.append(_finding("MESH-GATEWAY-CERT-MANUAL", source, "gateway certificate is not rotated automatically"))
    gateway_expiry = _number(_lookup(record, "gateway.cert_expiry_days"))
    if gateway_expiry is not None and gateway_expiry < 15:
        findings.append(_finding("MESH-GATEWAY-CERT-EXPIRY-SOON", source, f"gateway certificate expires in {gateway_expiry:g} day(s)"))
    if _bool(_lookup(record, "gateway.direct_pod_exposure")) is True:
        findings.append(_finding("MESH-GATEWAY-DIRECT-POD", source, "workloads are directly exposed, bypassing the mesh gateway"))
    if _bool(_lookup(record, "gateway.admin_port_public")) is True:
        findings.append(_finding("MESH-GATEWAY-ADMIN-PORT-PUBLIC", source, "gateway admin / stats port is publicly reachable"))

    # ---- egress ----
    if _bool(_lookup(record, "egress.registry_only")) is False:
        findings.append(_finding("MESH-EGRESS-UNRESTRICTED", source, "outbound traffic is not restricted to a registry / allowlist"))
    if _bool(_lookup(record, "egress.egress_gateway_enforced")) is False:
        findings.append(_finding("MESH-EGRESS-NO-GATEWAY", source, "egress gateway is not enforced for external destinations"))
    if _bool(_lookup(record, "egress.wildcard_egress_allow")) is True:
        findings.append(_finding("MESH-EGRESS-WILDCARD", source, "egress policy allows wildcard destinations"))
    if _bool(_lookup(record, "egress.tls_origination")) is False:
        findings.append(_finding("MESH-EGRESS-NO-TLS-ORIGINATION", source, "mesh does not originate TLS for egress traffic"))
    if _bool(_lookup(record, "egress.audit_logging")) is False:
        findings.append(_finding("MESH-EGRESS-NO-AUDIT", source, "egress traffic is not logged for audit"))

    # ---- traffic resilience ----
    if _bool(_lookup(record, "traffic.default_timeout_configured")) is False:
        findings.append(_finding("MESH-NO-TIMEOUTS", source, "no default request timeout is configured"))
    if _bool(_lookup(record, "traffic.unbounded_retries")) is True:
        findings.append(_finding("MESH-UNBOUNDED-RETRIES", source, "retries are unbounded"))
    if _bool(_lookup(record, "traffic.retry_budget")) is False:
        findings.append(_finding("MESH-NO-RETRY-BUDGET", source, "no retry budget is configured"))
    if _bool(_lookup(record, "traffic.outlier_detection")) is False:
        findings.append(_finding("MESH-NO-OUTLIER-DETECTION", source, "outlier detection is not enabled"))
    if _bool(_lookup(record, "traffic.connection_pool_limits")) is False:
        findings.append(_finding("MESH-NO-CONNECTION-LIMITS", source, "no connection pool limits are configured"))
    if _bool(_lookup(record, "traffic.circuit_breaker_enabled")) is False:
        findings.append(_finding("MESH-NO-CIRCUIT-BREAKER", source, "no circuit breaker is configured"))

    # ---- telemetry ----
    if _bool(_lookup(record, "telemetry.access_logging_enabled")) is False:
        findings.append(_finding("MESH-ACCESS-LOGGING-OFF", source, "mesh access logging is disabled"))
    if _bool(_lookup(record, "telemetry.metrics_enabled")) is False:
        findings.append(_finding("MESH-METRICS-OFF", source, "mesh metrics collection is disabled"))
    if _bool(_lookup(record, "telemetry.tracing_enabled")) is False:
        findings.append(_finding("MESH-TRACING-OFF", source, "mesh distributed tracing is disabled"))
    if _bool(_lookup(record, "telemetry.sensitive_headers_logged")) is True:
        findings.append(_finding("MESH-SENSITIVE-HEADERS-LOGGED", source, "access logs record authorization / cookie / identity headers"))
    if _bool(_lookup(record, "telemetry.envoy_admin_restricted")) is False:
        findings.append(_finding("MESH-ENVOY-ADMIN-EXPOSED", source, "Envoy / proxy admin interface is not restricted to localhost"))
    if _bool(_lookup(record, "telemetry.debug_endpoints_disabled")) is False:
        findings.append(_finding("MESH-DEBUG-ENDPOINTS-ENABLED", source, "proxy debug endpoints are enabled"))
    if _bool(_lookup(record, "telemetry.telemetry_sink_authenticated")) is False:
        findings.append(_finding("MESH-TELEMETRY-SINK-UNAUTH", source, "telemetry is exported to an unauthenticated / plaintext sink"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("MESH-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised service mesh posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported service mesh posture.")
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
        print(f"check_service_mesh: {len(files)} file(s), {records_seen} record(s)")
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
