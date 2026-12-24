# 容器镜像仓库：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含匿名推送尝试、凭据猜测、tag 覆盖、
签名绕过或漏洞利用步骤。动态验证只在明确授权且隔离的环境中执行。

## 1. 只读材料

- Registry 配置导出：认证方式、TLS、项目与成员、机器人账号、复制、Webhook、保留与 GC。
- 内容信任与扫描策略导出：签名验证开关、阻断未签名、不可变 tag、扫描器与严重度阈值、豁免。
- 审计与日志配置：审计日志开关、远程投递、保留期、访问控制。
- CI / 部署准入侧只读材料：哪些流水线持有推送令牌、哪些准入控制器校验签名与扫描结果。
- 记录来源、registry / 项目、环境、版本或导出时间（UTC）；**不要**导出机器人密码、token、
  签名私钥或客户镜像细节。

## 2. 最小 JSON 姿态导出

```json
{
  "registry": "harbor.example",
  "type": "harbor",
  "environment": "production",
  "transport": {"tls": true, "tls_min_version": "1.2", "public_endpoint": true},
  "authentication": {
    "anonymous_pull": false,
    "anonymous_push": false,
    "sso": true,
    "mfa": true,
    "default_admin_enabled": false,
    "default_admin_password_changed": true,
    "robot_account_expiry": true
  },
  "authorization": {
    "project_rbac": true,
    "public_projects": [],
    "push_requires_auth": true,
    "robot_accounts": [
      {"name": "ci-push", "role": "push", "scope": "repo:team/app", "has_expiry": true}
    ]
  },
  "content_trust": {
    "signature_verification": true,
    "block_unsigned": true,
    "immutable_tags": true,
    "sbom_attestation": true
  },
  "scanning": {"vulnerability_scanning": true, "scan_on_push": true, "block_severity": "high"},
  "retention": {"retention_policy": true, "garbage_collection_enabled": true},
  "operations": {
    "audit_logging": true,
    "audit_log_remote": true,
    "management_ui_public": false,
    "admin_api_public": false,
    "deletion_protection": true,
    "replication_tls": true,
    "replication_filtered": true,
    "webhook_tls": true
  }
}
```

- 只导出控制布尔值、角色、scope 与阈值；`robot_accounts` 不要带密码 / token，只保留名称、
  角色、scope 与是否有到期。
- 每个字段必须来自可核对的配置；不知道就写 `unknown`，脚本会报 `REG-INCOMPLETE-POSTURE`。
- 多仓库 / 项目可导出为 JSON 数组、`{"registries": [...]}` 包装或 JSONL 每行一条记录。

## 3. 证据与不确定度

| 状态 | 用法 |
|:---|:---|
| `已确认（证据: …）` | 导出字段直接支持，例如 `content_trust.block_unsigned=false`（`registry.json:content_trust.block_unsigned`） |
| `假设（待验证）` | 由默认值、组织策略或部署准入推断，尚未拿到导出 |
| `UNVERIFIED` | 导出没有该字段，且无文档 / 配置可核对 |
| `UNABLE TO CITE` | 无法取得任何可引用来源；不得写成结论 |

规则输出是启发式候选：仓库侧 `block_unsigned=false` 可能由部署准入控制器补偿，但补偿只能
降低可能性，不能把明确缺口标为无风险。不要编造策略、账号或扫描结果。

## 4. 规则与定级口径

| 主题 | 规则 | 默认级别 |
|:---|:---|:---|
| 匿名推送、未认证推送、默认管理员、管理 UI / 管理 API 公网、RBAC 关闭、签名验证关闭、明文传输 | `REG-ANONYMOUS-PUSH`、`REG-PUSH-AUTH-MISSING`、`REG-DEFAULT-ADMIN`、`REG-ADMIN-UI-PUBLIC`、`REG-ADMIN-API-PUBLIC`、`REG-RBAC-DISABLED`、`REG-SIGNATURE-VERIFY-OFF`、`REG-PLAINTEXT-TRANSPORT` | high |
| 匿名拉取、公开项目、机器人过度授权、阻断未签名、可变 tag、扫描未启用 / 不阻断、弱 TLS、复制明文、Webhook 不安全 | 对应 `REG-*` 规则 | medium |
| 机器人无过期、SBOM、保留 / GC、审计 / 远程投递、删除保护、复制不过滤 | 对应 `REG-*` 规则 | low |
| 核心字段缺失 | `REG-INCOMPLETE-POSTURE` | info |

## 5. 优先级矩阵

| 优先级 | 典型组合 |
|:---|:---|
| P0 | 匿名推送 / 未认证推送；默认管理员可登录；管理 API 公网可达且可写 |
| P1 | RBAC 关闭；签名验证关闭；明文传输；机器人账号 admin / 通配 scope |
| P2 | 公开项目暴露内部镜像；扫描未执行 / 不阻断；tag 可变；弱 TLS；复制明文；Webhook 不安全 |
| P3 | 保留 / GC / 审计远程投递 / SBOM / 删除保护 / 复制过滤 / 机器人过期 |

## 6. 根因修复模式

- **关闭匿名写**：禁止匿名推送与未认证推送；匿名拉取只对必要的公开基础镜像项目开放。
- **强认证**：接入 SSO / OIDC 与 MFA；禁用默认管理员或强制改密；管理面限制来源。
- **最小权限**：项目级 RBAC；机器人账号按仓库 / 动作 scope、有到期时间并定期轮换；
  禁止通配 scope 与 `projectAdmin` 泛滥。
- **内容信任**：启用签名验证与未签名阻断；发布 tag 不可变；部署按 digest；生成并校验 SBOM /
  provenance。
- **扫描门禁**：推送触发扫描、按严重度阻断、豁免有到期与审批、扫描失败默认不放行。
- **运维基线**：TLS ≥ 1.2、复制与 Webhook 使用 TLS、审计日志远程 / 不可变投递、保留与 GC
  策略、删除保护。

## 7. 回归矩阵

| 用例 | 仅授权隔离环境 | 期望 |
|:---|:---|:---|
| 匿名推送 / 未认证推送 | 是 | 被拒绝并记录审计 |
| 弱权限机器人推送越界仓库或执行管理动作 | 是 | 被拒绝（RBAC / scope） |
| 未签名镜像拉取 / 部署 | 是 | 按策略阻断 |
| 覆盖已发布 tag | 是 | 被拒绝（不可变 tag） |
| 超阈值漏洞镜像部署 | 是 | 按策略阻断或进入审批 |
| 明文 HTTP / 弱 TLS 连接 | 是 | 被拒绝 |
| 复制 / Webhook 明文目标 | 是 | 配置拒绝或告警 |

以上动态用例**不在本 skill 的脚本中执行**，只在获得批准后由执行侧按范围进行。

## 8. 报告模板

```text
Finding: <标题>
Registry / 项目 / 环境: <...>
证据: <导出文件:字段=值> / <UNVERIFIED>
时间（UTC）: <...>
问题: <控制缺口与影响，不写利用步骤>
严重度: <high / medium / low / info>（依据与部署准入等补偿控制）
根因修复: <registry 配置 / 项目 / 机器人 / 策略改法>
回归验证: <只读导出复核字段 + 授权环境中的无害用例>
负责人 / 期限: <...>
```

收尾检查：报告与导出已脱敏；未登录仓库、未拉取或推送镜像、未调用管理 API、未修改任何配置；
所有 `UNVERIFIED` 项单列待补；`0 条候选` 不写成「已验证安全」。
