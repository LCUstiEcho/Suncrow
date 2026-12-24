# Git 托管平台组织治理：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含令牌窃取、Actions 注入、分支保护
绕过、Webhook 伪造或未授权枚举步骤。动态验证只在明确授权且隔离的环境中进行，且由具备
执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 组织设置导出：SSO / SCIM、MFA、默认权限、仓库创建与删除、fork、IP allow list、域名。
- 仓库保护 / 规则集导出：分支、Tag、环境、审批、状态检查、管理员与 bypass 主体。
- 成员与授权导出（脱敏）：owner、外部协作者、休眠管理员、deploy key、PAT、SSH key、
  OAuth App、GitHub Apps、bot / 集成 token。
- CI 策略导出：Actions 允许列表、默认 token 权限、fork PR 策略、Runner 组与可见性、
  SHA 固定情况、artifact 保留期。
- 集成与审计导出：Webhook 配置（secret 仅记录是否启用）、事件订阅、审计保留、告警。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的组织 / 仓库 / 环境。

## 2. 最小 JSON 姿态导出

```json
{
  "platform": "github-enterprise",
  "org": "acme",
  "environment": "production",
  "org_security": {
    "sso_enforced": true,
    "scim_provisioning": true,
    "mfa_required": true,
    "base_permissions_read": true,
    "outside_collaborators_restricted": true,
    "repo_creation_restricted": true,
    "public_repo_creation_restricted": true,
    "forking_private_repos_allowed": false,
    "repo_deletion_restricted": true,
    "ip_allowlist_enabled": true,
    "verified_domains": true,
    "audit_log_streaming": true,
    "secret_scanning_enabled": true,
    "push_protection_enabled": true,
    "code_scanning_enabled": true,
    "dependabot_alerts_enabled": true
  },
  "repo_protection": {
    "default_branch_protected": true,
    "branch_protection_enabled": true,
    "required_reviews_min": 2,
    "dismiss_stale_reviews": true,
    "require_code_owner_reviews": true,
    "require_signed_commits": true,
    "force_push_allowed": false,
    "deletion_allowed": false,
    "require_status_checks": true,
    "require_conversation_resolution": true,
    "require_linear_history": true,
    "admin_enforcement": true,
    "ruleset_bypass_actors_restricted": true,
    "tag_protection_enabled": true,
    "environments_protected": true,
    "environment_admin_bypass": false
  },
  "iam": {
    "org_owners_count": 3,
    "outside_collaborators_count": 2,
    "dormant_admins": 0,
    "machine_accounts_scoped": true,
    "deploy_keys_scoped": true,
    "deploy_keys_read_write": false,
    "pat_fine_grained_only": true,
    "pat_no_expiry_allowed": false,
    "ssh_keys_reviewed": true,
    "pat_scopes_broad": false,
    "oauth_apps_reviewed": true,
    "github_apps_reviewed": true,
    "bot_accounts_scoped": true
  },
  "ci_actions": {
    "actions_allowed_list": true,
    "actions_default_token_read_only": true,
    "actions_fork_pr_approval": true,
    "self_hosted_runners_ephemeral": true,
    "self_hosted_runners_not_public": true,
    "self_hosted_runners_group_restricted": true,
    "third_party_actions_pinned_sha": true,
    "actions_artifact_retention_days": 30
  },
  "integrations": {
    "webhook_secret_set": true,
    "webhook_tls_verified": true,
    "webhook_events_restricted": true,
    "oauth_app_org_access_restricted": true,
    "integration_tokens_scoped": true,
    "sso_session_timeout_hours": 12
  },
  "monitoring": {
    "audit_retention_days": 180,
    "anomaly_alerts_enabled": true,
    "secret_alerting_enabled": true,
    "admin_change_alerts_enabled": true
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 组织设置 / 规则集导出明确显示 | `org_security.sso_enforced=false`、`repo_protection.force_push_allowed=true` |
| 已确认（配置仓库） | 基础设施代码或策略库明确 | `ci_actions.actions_default_token_read_only=false` |
| 推断（待验证） | 由平台默认值或组织策略推断 | 父组织启用规则集，但仓库继承需实际导出确认 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未读取的 Runner 组、未导出的 Webhook 配置 |

## 4. 优先级口径

- **高**：SSO / MFA 未强制、默认写权限、默认分支未保护、force push 允许、管理员可绕过、deploy
  key 可写、PAT 宽泛 scope、Actions 任意允许、默认 CI token 可写、fork PR 无审批、自托管
  Runner 接公开仓库、Webhook 无 secret、外部协作者开放。
- **中**：SCIM 未启用、组织 owner 过多 / 休眠、外部协作者过多、PAT 无到期、OAuth / App
  未评审、规则集 bypass 过宽、审批不足、状态检查 / 签名缺失、环境未保护、Runner 非临时 /
  组开放、Action 未固定 SHA、Webhook TLS 未校验 / 订阅所有事件、集成 token 过宽、异常 /
  密钥 / 管理员变更告警关闭。
- **低**：IP allow list 未开、域名未验证、代码扫描 / Dependabot 关闭、artifact 保留过长、
  SSO 会话过长、审计保留过短。
- **info**：字段缺失或未知（`SCM-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 组织身份边界薄弱 | SSO / MFA / SCIM 未启用、默认写权限 | 强制 SSO + MFA，接入 SCIM，默认权限降为 read | 重新导出组织设置，确认外部账号无法绕过 IdP |
| 分支保护可绕过 | 默认分支未保护、force push、管理员 / 规则集 bypass 过宽 | 启用组织级 ruleset，审批 ≥ 2、签名、状态检查，收紧 bypass 主体 | 以普通维护者视角确认无法直接 push / force push |
| 令牌权限蔓延 | PAT 宽泛 / 无到期、deploy key 可写 / 多仓库、App 未评审 | 迁移 fine-grained PAT 并设到期，deploy key 单仓库只读，按最小权限重建 App | 导出授权清单，确认无经典 PAT / 可写 deploy key / 未评审集成 |
| CI 供应链暴露 | Actions 任意、token 可写默认、fork PR 无审批、Runner 组开放 | 设 allow-list、默认只读 token、fork PR 审批、Runner 组最小授权并临时化 | 触发一次只读工作流，确认 token 权限与 Runner 归属 |
| 检测与审计缺口 | secret / code scanning 关闭、审计未外发、告警关闭 | 启用扫描与 push protection、审计外发到 SIEM、配置异常告警 | 查看审计流与告警记录，确认告警可路由到值守 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 组织身份 | 重新导出 SSO / SCIM / MFA 与默认权限 | SSO + MFA 强制、SCIM 启用、默认 read |
| 分支保护 | 抽取一个受保护分支与一个规则集 | 普通成员不能直接 push / force push；bypass 仅 emergency owner |
| 令牌与密钥 | 导出 PAT / deploy key / App 清单 | 无无到期或宽 scope PAT；deploy key 只读单仓库 |
| CI 治理 | 检查 Actions 策略、Runner 组与一次工作流运行 | allow-list、默认只读 token、Runner 非公开且临时 |
| 审计告警 | 查看审计外发与告警路由 | 日志进入 SIEM；管理员变更与密钥泄露告警可触发 |
