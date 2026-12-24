#!/usr/bin/env python3
"""Offline heuristic checks for exported Git hosting platform governance posture.

Accepted input is a local JSON / JSONL posture export. A record describes one organization on a
Git hosting platform (GitHub Enterprise Cloud / Server, GitLab.com / self-managed, Bitbucket,
Gitea / Forgejo or similar) and is intentionally vendor-neutral::

    {
      "platform": "github-enterprise",
      "org": "acme",
      "environment": "production",
      "org_security": {"sso_enforced": true, "scim_provisioning": true, "mfa_required": true,
                       "base_permissions_read": true, "outside_collaborators_restricted": true,
                       "repo_creation_restricted": true, "public_repo_creation_restricted": true,
                       "forking_private_repos_allowed": false, "repo_deletion_restricted": true,
                       "ip_allowlist_enabled": true, "verified_domains": true,
                       "audit_log_streaming": true, "secret_scanning_enabled": true,
                       "push_protection_enabled": true, "code_scanning_enabled": true,
                       "dependabot_alerts_enabled": true},
      "repo_protection": {"default_branch_protected": true, "branch_protection_enabled": true,
                          "required_reviews_min": 2, "dismiss_stale_reviews": true,
                          "require_code_owner_reviews": true, "require_signed_commits": true,
                          "force_push_allowed": false, "deletion_allowed": false,
                          "require_status_checks": true, "require_conversation_resolution": true,
                          "require_linear_history": true, "admin_enforcement": true,
                          "ruleset_bypass_actors_restricted": true, "tag_protection_enabled": true,
                          "environments_protected": true, "environment_admin_bypass": false},
      "iam": {"org_owners_count": 3, "outside_collaborators_count": 2, "dormant_admins": 0,
              "machine_accounts_scoped": true, "deploy_keys_scoped": true,
              "deploy_keys_read_write": false, "pat_fine_grained_only": true,
              "pat_no_expiry_allowed": false, "ssh_keys_reviewed": true,
              "pat_scopes_broad": false, "oauth_apps_reviewed": true,
              "github_apps_reviewed": true, "bot_accounts_scoped": true},
      "ci_actions": {"actions_allowed_list": true, "actions_default_token_read_only": true,
                     "actions_fork_pr_approval": true, "self_hosted_runners_ephemeral": true,
                     "self_hosted_runners_not_public": true,
                     "self_hosted_runners_group_restricted": true,
                     "third_party_actions_pinned_sha": true, "actions_artifact_retention_days": 30},
      "integrations": {"webhook_secret_set": true, "webhook_tls_verified": true,
                       "webhook_events_restricted": true, "oauth_app_org_access_restricted": true,
                       "integration_tokens_scoped": true, "sso_session_timeout_hours": 12},
      "monitoring": {"audit_retention_days": 180, "anomaly_alerts_enabled": true,
                     "secret_alerting_enabled": true, "admin_change_alerts_enabled": true}
    }

The script only parses local exports. It never calls GitHub / GitLab / Bitbucket APIs, never
authenticates, never enumerates repositories, members, tokens or apps, never tests webhooks and
never changes organization, repository, runner or branch-protection settings. Findings are
heuristic candidates for a human reviewer who also reads the live platform configuration.

Usage:
    python check_git_platform.py --input git-platform.json
    python check_git_platform.py --input ./exports --json --fail-on high
    python check_git_platform.py --list-rules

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

WRAPPER_KEYS = ("platforms", "records", "orgs", "organizations", "projects", "instances", "environments")
RECORD_HINTS = {
    "platform",
    "org",
    "organization",
    "environment",
    "org_security",
    "repo_protection",
    "iam",
    "ci_actions",
    "integrations",
    "monitoring",
}

RULES = {
    "SCM-SSO-NOT-ENFORCED": ("high", "organization SSO / SAML enforcement is disabled"),
    "SCM-NO-SCIM": ("low", "SCIM provisioning is not enabled; accounts are not deprovisioned centrally"),
    "SCM-MFA-NOT-REQUIRED": ("high", "two-factor authentication is not required for members"),
    "SCM-DEFAULT-WRITE-PERMISSION": ("high", "default repository permission for members is write / maintain / admin"),
    "SCM-OUTSIDE-COLLABORATORS-OPEN": ("medium", "outside collaborators are not restricted"),
    "SCM-REPO-CREATION-UNRESTRICTED": ("medium", "any member can create repositories"),
    "SCM-PUBLIC-REPO-CREATION-OPEN": ("medium", "any member can create public repositories"),
    "SCM-PRIVATE-FORK-ALLOWED": ("medium", "members can fork private repositories without review"),
    "SCM-REPO-DELETION-UNRESTRICTED": ("medium", "repository deletion is not restricted to owners"),
    "SCM-IP-ALLOWLIST-OFF": ("low", "organization IP allow list is disabled"),
    "SCM-DOMAINS-UNVERIFIED": ("low", "organization domains are not verified"),
    "SCM-AUDIT-STREAMING-OFF": ("medium", "audit log streaming to SIEM / external sink is disabled"),
    "SCM-SECRET-SCANNING-OFF": ("medium", "secret scanning is disabled"),
    "SCM-PUSH-PROTECTION-OFF": ("medium", "push protection for secret scanning is disabled"),
    "SCM-CODE-SCANNING-OFF": ("low", "code scanning (SAST) is disabled"),
    "SCM-DEPENDABOT-ALERTS-OFF": ("low", "dependency vulnerability alerts are disabled"),
    "SCM-DEFAULT-BRANCH-UNPROTECTED": ("high", "default branch is not protected"),
    "SCM-BRANCH-PROTECTION-OFF": ("high", "branch protection / rulesets are disabled"),
    "SCM-REVIEWS-TOO-FEW": ("medium", "fewer than two approving reviews are required"),
    "SCM-STALE-REVIEWS-KEPT": ("medium", "approvals are not dismissed when new commits are pushed"),
    "SCM-CODEOWNERS-NOT-REQUIRED": ("low", "code owner review is not required"),
    "SCM-SIGNED-COMMITS-NOT-REQUIRED": ("medium", "signed commits are not required"),
    "SCM-FORCE-PUSH-ALLOWED": ("high", "force pushes are allowed on protected branches"),
    "SCM-BRANCH-DELETION-ALLOWED": ("medium", "protected branches can be deleted"),
    "SCM-NO-STATUS-CHECKS": ("medium", "status checks / required workflows are not required before merge"),
    "SCM-CONVERSATION-RESOLUTION-OFF": ("low", "review conversations need not be resolved before merge"),
    "SCM-LINEAR-HISTORY-NOT-REQUIRED": ("low", "linear history is not required"),
    "SCM-ADMINS-CAN-BYPASS": ("high", "administrators can bypass branch protection"),
    "SCM-RULESET-BYPASS-BROAD": ("medium", "ruleset bypass actors are broader than emergency owners"),
    "SCM-TAG-PROTECTION-OFF": ("low", "release / tag protection is disabled"),
    "SCM-ENVIRONMENTS-UNPROTECTED": ("medium", "deployment environments have no protection rules"),
    "SCM-ENV-ADMIN-BYPASS": ("medium", "environment protection allows administrator bypass"),
    "SCM-ORG-OWNERS-TOO-FEW": ("low", "fewer than two organization owners (single point of failure)"),
    "SCM-ORG-OWNERS-TOO-MANY": ("medium", "more than ten organization owners"),
    "SCM-DORMANT-ADMINS": ("medium", "dormant administrator accounts are present"),
    "SCM-OUTSIDE-COLLABORATORS-EXCESSIVE": ("low", "large number of outside collaborators"),
    "SCM-MACHINE-ACCOUNTS-BROAD": ("medium", "machine / automation accounts are not scoped to least privilege"),
    "SCM-DEPLOY-KEY-TOO-WIDE": ("medium", "deploy keys are not scoped to a single repository"),
    "SCM-DEPLOY-KEY-READ-WRITE": ("high", "deploy keys have write access"),
    "SCM-CLASSIC-PAT-ALLOWED": ("medium", "classic personal access tokens are still allowed"),
    "SCM-PAT-NO-EXPIRY": ("medium", "personal access tokens without expiry are allowed"),
    "SCM-SSH-KEYS-UNREVIEWED": ("low", "SSH keys / deploy keys are not periodically reviewed"),
    "SCM-PAT-BROAD-SCOPES": ("high", "personal access tokens carry broad scopes (admin / repo / org)"),
    "SCM-OAUTH-APPS-UNREVIEWED": ("medium", "OAuth app access is not reviewed / restricted"),
    "SCM-APPS-UNREVIEWED": ("medium", "GitHub Apps / integrations are not reviewed"),
    "SCM-BOT-ACCOUNTS-BROAD": ("low", "bot accounts have broader access than required"),
    "SCM-ACTIONS-ANY-ALLOWED": ("high", "any third-party action can be used (no allowed-actions policy)"),
    "SCM-ACTIONS-TOKEN-WRITE-DEFAULT": ("high", "GITHUB_TOKEN / CI token defaults to write permissions"),
    "SCM-ACTIONS-FORK-PR-UNGUARDED": ("high", "fork pull request workflows run without approval"),
    "SCM-RUNNERS-NOT-EPHEMERAL": ("medium", "self-hosted runners are not ephemeral / just-in-time"),
    "SCM-RUNNERS-ON-PUBLIC-REPO": ("high", "self-hosted runners are attached to public repositories"),
    "SCM-RUNNER-GROUP-OPEN": ("medium", "self-hosted runner groups are open to all repositories"),
    "SCM-ACTIONS-NOT-PINNED": ("medium", "third-party actions are not pinned to a full commit SHA"),
    "SCM-ARTIFACT-RETENTION-LONG": ("low", "CI artifact / log retention exceeds 90 days"),
    "SCM-WEBHOOK-NO-SECRET": ("medium", "webhook has no secret / HMAC configured"),
    "SCM-WEBHOOK-TLS-UNVERIFIED": ("medium", "webhook delivery does not verify TLS certificates"),
    "SCM-WEBHOOK-ALL-EVENTS": ("low", "webhook subscribes to all events"),
    "SCM-OAUTH-APP-ACCESS-OPEN": ("medium", "OAuth apps can be approved / accessed organization-wide without restriction"),
    "SCM-INTEGRATION-TOKEN-BROAD": ("medium", "integration / bot tokens are not scoped to least privilege"),
    "SCM-SSO-SESSION-TOO-LONG": ("low", "SSO session lifetime exceeds 24 hours"),
    "SCM-AUDIT-RETENTION-SHORT": ("low", "audit log retention is shorter than 90 days"),
    "SCM-ANOMALY-ALERTS-OFF": ("low", "anomaly / abuse alerts are disabled"),
    "SCM-SECRET-ALERTS-OFF": ("medium", "alerts for leaked secrets are not enabled"),
    "SCM-ADMIN-CHANGE-ALERTS-OFF": ("medium", "alerts for organization / repository admin changes are not enabled"),
    "SCM-INCOMPLETE-POSTURE": ("info", "one or more core Git platform posture fields are missing or unknown"),
}

REQUIRED_CORE = (
    ("org_security.sso_enforced", ("org_security.sso_enforced",)),
    ("org_security.mfa_required", ("org_security.mfa_required",)),
    ("repo_protection.default_branch_protected", ("repo_protection.default_branch_protected",)),
    ("repo_protection.force_push_allowed", ("repo_protection.force_push_allowed",)),
    ("iam.deploy_keys_read_write", ("iam.deploy_keys_read_write",)),
    ("ci_actions.actions_default_token_read_only", ("ci_actions.actions_default_token_read_only",)),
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

    # ---- organization security ----
    if _bool(_lookup(record, "org_security.sso_enforced")) is False:
        findings.append(_finding("SCM-SSO-NOT-ENFORCED", source, "organization SSO / SAML enforcement is disabled"))
    if _bool(_lookup(record, "org_security.scim_provisioning")) is False:
        findings.append(_finding("SCM-NO-SCIM", source, "SCIM provisioning is not enabled"))
    if _bool(_lookup(record, "org_security.mfa_required")) is False:
        findings.append(_finding("SCM-MFA-NOT-REQUIRED", source, "two-factor authentication is not required for members"))
    if _bool(_lookup(record, "org_security.base_permissions_read")) is False:
        findings.append(_finding("SCM-DEFAULT-WRITE-PERMISSION", source, "default repository permission is write or broader"))
    if _bool(_lookup(record, "org_security.outside_collaborators_restricted")) is False:
        findings.append(_finding("SCM-OUTSIDE-COLLABORATORS-OPEN", source, "outside collaborators are not restricted"))
    if _bool(_lookup(record, "org_security.repo_creation_restricted")) is False:
        findings.append(_finding("SCM-REPO-CREATION-UNRESTRICTED", source, "any member can create repositories"))
    if _bool(_lookup(record, "org_security.public_repo_creation_restricted")) is False:
        findings.append(_finding("SCM-PUBLIC-REPO-CREATION-OPEN", source, "any member can create public repositories"))
    if _bool(_lookup(record, "org_security.forking_private_repos_allowed")) is True:
        findings.append(_finding("SCM-PRIVATE-FORK-ALLOWED", source, "members can fork private repositories"))
    if _bool(_lookup(record, "org_security.repo_deletion_restricted")) is False:
        findings.append(_finding("SCM-REPO-DELETION-UNRESTRICTED", source, "repository deletion is not restricted"))
    if _bool(_lookup(record, "org_security.ip_allowlist_enabled")) is False:
        findings.append(_finding("SCM-IP-ALLOWLIST-OFF", source, "organization IP allow list is disabled"))
    if _bool(_lookup(record, "org_security.verified_domains")) is False:
        findings.append(_finding("SCM-DOMAINS-UNVERIFIED", source, "organization domains are not verified"))
    if _bool(_lookup(record, "org_security.audit_log_streaming")) is False:
        findings.append(_finding("SCM-AUDIT-STREAMING-OFF", source, "audit log streaming to SIEM / external sink is disabled"))
    if _bool(_lookup(record, "org_security.secret_scanning_enabled")) is False:
        findings.append(_finding("SCM-SECRET-SCANNING-OFF", source, "secret scanning is disabled"))
    if _bool(_lookup(record, "org_security.push_protection_enabled")) is False:
        findings.append(_finding("SCM-PUSH-PROTECTION-OFF", source, "push protection for secret scanning is disabled"))
    if _bool(_lookup(record, "org_security.code_scanning_enabled")) is False:
        findings.append(_finding("SCM-CODE-SCANNING-OFF", source, "code scanning (SAST) is disabled"))
    if _bool(_lookup(record, "org_security.dependabot_alerts_enabled")) is False:
        findings.append(_finding("SCM-DEPENDABOT-ALERTS-OFF", source, "dependency vulnerability alerts are disabled"))

    # ---- repository protection ----
    if _bool(_lookup(record, "repo_protection.default_branch_protected")) is False:
        findings.append(_finding("SCM-DEFAULT-BRANCH-UNPROTECTED", source, "default branch is not protected"))
    if _bool(_lookup(record, "repo_protection.branch_protection_enabled")) is False:
        findings.append(_finding("SCM-BRANCH-PROTECTION-OFF", source, "branch protection / rulesets are disabled"))
    reviews_min = _number(_lookup(record, "repo_protection.required_reviews_min"))
    if reviews_min is not None and reviews_min < 2:
        findings.append(_finding("SCM-REVIEWS-TOO-FEW", source, f"{reviews_min:g} approving review(s) required"))
    if _bool(_lookup(record, "repo_protection.dismiss_stale_reviews")) is False:
        findings.append(_finding("SCM-STALE-REVIEWS-KEPT", source, "approvals are not dismissed when new commits are pushed"))
    if _bool(_lookup(record, "repo_protection.require_code_owner_reviews")) is False:
        findings.append(_finding("SCM-CODEOWNERS-NOT-REQUIRED", source, "code owner review is not required"))
    if _bool(_lookup(record, "repo_protection.require_signed_commits")) is False:
        findings.append(_finding("SCM-SIGNED-COMMITS-NOT-REQUIRED", source, "signed commits are not required"))
    if _bool(_lookup(record, "repo_protection.force_push_allowed")) is True:
        findings.append(_finding("SCM-FORCE-PUSH-ALLOWED", source, "force pushes are allowed on protected branches"))
    if _bool(_lookup(record, "repo_protection.deletion_allowed")) is True:
        findings.append(_finding("SCM-BRANCH-DELETION-ALLOWED", source, "protected branches can be deleted"))
    if _bool(_lookup(record, "repo_protection.require_status_checks")) is False:
        findings.append(_finding("SCM-NO-STATUS-CHECKS", source, "status checks are not required before merge"))
    if _bool(_lookup(record, "repo_protection.require_conversation_resolution")) is False:
        findings.append(_finding("SCM-CONVERSATION-RESOLUTION-OFF", source, "review conversations need not be resolved before merge"))
    if _bool(_lookup(record, "repo_protection.require_linear_history")) is False:
        findings.append(_finding("SCM-LINEAR-HISTORY-NOT-REQUIRED", source, "linear history is not required"))
    if _bool(_lookup(record, "repo_protection.admin_enforcement")) is False:
        findings.append(_finding("SCM-ADMINS-CAN-BYPASS", source, "administrators can bypass branch protection"))
    if _bool(_lookup(record, "repo_protection.ruleset_bypass_actors_restricted")) is False:
        findings.append(_finding("SCM-RULESET-BYPASS-BROAD", source, "ruleset bypass actors are broader than emergency owners"))
    if _bool(_lookup(record, "repo_protection.tag_protection_enabled")) is False:
        findings.append(_finding("SCM-TAG-PROTECTION-OFF", source, "release / tag protection is disabled"))
    if _bool(_lookup(record, "repo_protection.environments_protected")) is False:
        findings.append(_finding("SCM-ENVIRONMENTS-UNPROTECTED", source, "deployment environments have no protection rules"))
    if _bool(_lookup(record, "repo_protection.environment_admin_bypass")) is True:
        findings.append(_finding("SCM-ENV-ADMIN-BYPASS", source, "environment protection allows administrator bypass"))

    # ---- identity, tokens and keys ----
    owners = _number(_lookup(record, "iam.org_owners_count"))
    if owners is not None and owners < 2:
        findings.append(_finding("SCM-ORG-OWNERS-TOO-FEW", source, f"{owners:g} organization owner(s)"))
    if owners is not None and owners > 10:
        findings.append(_finding("SCM-ORG-OWNERS-TOO-MANY", source, f"{owners:g} organization owners"))
    dormant = _number(_lookup(record, "iam.dormant_admins"))
    if dormant is not None and dormant > 0:
        findings.append(_finding("SCM-DORMANT-ADMINS", source, f"{dormant:g} dormant administrator account(s)"))
    collab = _number(_lookup(record, "iam.outside_collaborators_count"))
    if collab is not None and collab > 10:
        findings.append(_finding("SCM-OUTSIDE-COLLABORATORS-EXCESSIVE", source, f"{collab:g} outside collaborators"))
    if _bool(_lookup(record, "iam.machine_accounts_scoped")) is False:
        findings.append(_finding("SCM-MACHINE-ACCOUNTS-BROAD", source, "machine / automation accounts are not scoped"))
    if _bool(_lookup(record, "iam.deploy_keys_scoped")) is False:
        findings.append(_finding("SCM-DEPLOY-KEY-TOO-WIDE", source, "deploy keys are not scoped to a single repository"))
    if _bool(_lookup(record, "iam.deploy_keys_read_write")) is True:
        findings.append(_finding("SCM-DEPLOY-KEY-READ-WRITE", source, "deploy keys have write access"))
    if _bool(_lookup(record, "iam.pat_fine_grained_only")) is False:
        findings.append(_finding("SCM-CLASSIC-PAT-ALLOWED", source, "classic personal access tokens are still allowed"))
    if _bool(_lookup(record, "iam.pat_no_expiry_allowed")) is True:
        findings.append(_finding("SCM-PAT-NO-EXPIRY", source, "personal access tokens without expiry are allowed"))
    if _bool(_lookup(record, "iam.ssh_keys_reviewed")) is False:
        findings.append(_finding("SCM-SSH-KEYS-UNREVIEWED", source, "SSH keys / deploy keys are not periodically reviewed"))
    if _bool(_lookup(record, "iam.pat_scopes_broad")) is True:
        findings.append(_finding("SCM-PAT-BROAD-SCOPES", source, "personal access tokens carry broad scopes"))
    if _bool(_lookup(record, "iam.oauth_apps_reviewed")) is False:
        findings.append(_finding("SCM-OAUTH-APPS-UNREVIEWED", source, "OAuth app access is not reviewed / restricted"))
    if _bool(_lookup(record, "iam.github_apps_reviewed")) is False:
        findings.append(_finding("SCM-APPS-UNREVIEWED", source, "GitHub Apps / integrations are not reviewed"))
    if _bool(_lookup(record, "iam.bot_accounts_scoped")) is False:
        findings.append(_finding("SCM-BOT-ACCOUNTS-BROAD", source, "bot accounts have broader access than required"))

    # ---- CI / Actions governance ----
    if _bool(_lookup(record, "ci_actions.actions_allowed_list")) is False:
        findings.append(_finding("SCM-ACTIONS-ANY-ALLOWED", source, "any third-party action can be used"))
    if _bool(_lookup(record, "ci_actions.actions_default_token_read_only")) is False:
        findings.append(_finding("SCM-ACTIONS-TOKEN-WRITE-DEFAULT", source, "CI token defaults to write permissions"))
    if _bool(_lookup(record, "ci_actions.actions_fork_pr_approval")) is False:
        findings.append(_finding("SCM-ACTIONS-FORK-PR-UNGUARDED", source, "fork pull request workflows run without approval"))
    if _bool(_lookup(record, "ci_actions.self_hosted_runners_ephemeral")) is False:
        findings.append(_finding("SCM-RUNNERS-NOT-EPHEMERAL", source, "self-hosted runners are not ephemeral"))
    if _bool(_lookup(record, "ci_actions.self_hosted_runners_not_public")) is False:
        findings.append(_finding("SCM-RUNNERS-ON-PUBLIC-REPO", source, "self-hosted runners are attached to public repositories"))
    if _bool(_lookup(record, "ci_actions.self_hosted_runners_group_restricted")) is False:
        findings.append(_finding("SCM-RUNNER-GROUP-OPEN", source, "self-hosted runner groups are open to all repositories"))
    if _bool(_lookup(record, "ci_actions.third_party_actions_pinned_sha")) is False:
        findings.append(_finding("SCM-ACTIONS-NOT-PINNED", source, "third-party actions are not pinned to a full commit SHA"))
    artifact_days = _number(_lookup(record, "ci_actions.actions_artifact_retention_days"))
    if artifact_days is not None and artifact_days > 90:
        findings.append(_finding("SCM-ARTIFACT-RETENTION-LONG", source, f"CI artifact retention is {artifact_days:g} day(s)"))

    # ---- integrations ----
    if _bool(_lookup(record, "integrations.webhook_secret_set")) is False:
        findings.append(_finding("SCM-WEBHOOK-NO-SECRET", source, "webhook has no secret / HMAC configured"))
    if _bool(_lookup(record, "integrations.webhook_tls_verified")) is False:
        findings.append(_finding("SCM-WEBHOOK-TLS-UNVERIFIED", source, "webhook delivery does not verify TLS certificates"))
    if _bool(_lookup(record, "integrations.webhook_events_restricted")) is False:
        findings.append(_finding("SCM-WEBHOOK-ALL-EVENTS", source, "webhook subscribes to all events"))
    if _bool(_lookup(record, "integrations.oauth_app_org_access_restricted")) is False:
        findings.append(_finding("SCM-OAUTH-APP-ACCESS-OPEN", source, "OAuth apps can be accessed organization-wide without restriction"))
    if _bool(_lookup(record, "integrations.integration_tokens_scoped")) is False:
        findings.append(_finding("SCM-INTEGRATION-TOKEN-BROAD", source, "integration / bot tokens are not scoped"))
    sso_hours = _number(_lookup(record, "integrations.sso_session_timeout_hours"))
    if sso_hours is not None and sso_hours > 24:
        findings.append(_finding("SCM-SSO-SESSION-TOO-LONG", source, f"SSO session lifetime is {sso_hours:g} hour(s)"))

    # ---- monitoring ----
    retention = _number(_lookup(record, "monitoring.audit_retention_days"))
    if retention is not None and retention < 90:
        findings.append(_finding("SCM-AUDIT-RETENTION-SHORT", source, f"audit log retention is {retention:g} day(s)"))
    if _bool(_lookup(record, "monitoring.anomaly_alerts_enabled")) is False:
        findings.append(_finding("SCM-ANOMALY-ALERTS-OFF", source, "anomaly / abuse alerts are disabled"))
    if _bool(_lookup(record, "monitoring.secret_alerting_enabled")) is False:
        findings.append(_finding("SCM-SECRET-ALERTS-OFF", source, "alerts for leaked secrets are not enabled"))
    if _bool(_lookup(record, "monitoring.admin_change_alerts_enabled")) is False:
        findings.append(_finding("SCM-ADMIN-CHANGE-ALERTS-OFF", source, "alerts for admin changes are not enabled"))

    missing: list[str] = []
    for label, paths in REQUIRED_CORE:
        if _unknown(_lookup(record, *paths)):
            missing.append(label)
    if missing:
        findings.append(_finding("SCM-INCOMPLETE-POSTURE", source, "missing or unknown core posture field(s): " + ", ".join(missing)))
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
                errors.append(f"{label}: no recognised Git platform posture structure")
                continue
            for record_index, record in enumerate(records, start=1):
                records_seen += 1
                suffix = f"#{record_index}" if len(records) > 1 else ""
                findings.extend(analyse_record(record, f"{path}{suffix}"))
    findings.sort(key=lambda item: (SEVERITY_RANK.get(item.severity, 9), item.source, item.rule))
    return [str(path) for path in files], records_seen, findings, errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline heuristic checks for exported Git platform governance posture.")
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
        print(f"check_git_platform: {len(files)} file(s), {records_seen} record(s)")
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
