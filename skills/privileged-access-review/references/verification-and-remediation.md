# 特权访问管理：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含凭据窃取、票证伪造、会话劫持、
绕过审批 / MFA 或口令猜测步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行
能力的 agent 按授权范围执行。

## 1. 只读材料

- 保管库配置导出：版本 / 补丁、HSM / 加密 / 备份 / 封存配置、管理面暴露、MFA 与 TLS、审计。
- 账号与安全员清单：账号类别（人类 / 服务 / 应急 / 第三方）、归属人、最后使用时间、纳管状态。
- 策略导出：签出审批、窗口上限、轮换计划与对账、JIT 与常驻权限、凭据注入方式。
- 会话与审计材料：记录开关、覆盖协议、防篡改与保留期、告警规则、外发目标。
- 访问路径材料：PAW 与分层规则、LAPS 覆盖、SSH 密钥 / 证书管理、管理员登录方式。
- 运维记录：复证结果、孤儿账号清理、第三方审批、应急演练、API token 清单。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的环境。

## 2. 最小 JSON 姿态导出

```json
{
  "pam": "corp-pam",
  "environment": "production",
  "product": "cyberark",
  "version": {"supported": true, "eol": false, "patch_age_days": 45},
  "vault": {"hsm_backed": true, "encryption_at_rest": true, "backup_encrypted": true, "backup_tested": true, "ha_enabled": true, "admin_interface_public": false, "admin_mfa_enforced": true, "tls_enforced": true, "weak_tls": false, "audit_logging": true, "audit_forwarded_remote": true, "seal_protection_weak": false},
  "coverage": {"unmanaged_privileged_accounts": false, "service_accounts_vaulted": true, "service_accounts_stale": false, "root_accounts_vaulted": true, "local_admin_laps": true, "ssh_keys_managed": true, "break_glass_vaulted": true, "break_glass_tested": true, "vendor_accounts_vaulted": true, "domain_admin_unmanaged": false, "cloud_admin_unmanaged": false, "saas_admin_unmanaged": false},
  "checkout": {"approval_required": true, "dual_approval_high_risk": true, "mfa_on_checkout": true, "max_checkout_minutes": 60, "auto_release_checkin": true, "password_rotation_enabled": true, "rotation_interval_days": 1, "rotation_reconciled": true, "shared_account_rotation": true, "standing_access_default": false, "jit_enabled": true, "jit_approval_required": true, "jit_time_bound": true, "credential_never_shown": true},
  "session": {"recording_enabled": true, "command_audit": true, "recording_tamper_proof": true, "session_reviewed": true, "rdp_recorded": true, "ssh_recorded": true, "database_recorded": true, "session_retention_days": 180, "alert_on_suspicious_command": true},
  "access_paths": {"paw_required_for_tier0": true, "credential_provider_protected": true, "admin_workstation_internet": false, "local_admin_shared_password": false, "ssh_ca_used": true, "interactive_admin_on_servers": false},
  "governance": {"pam_admin_separated": true, "pam_admin_broad": false, "vendor_support_access_approved": true, "vendor_account_expiry_controlled": true, "orphaned_accounts_reviewed": true, "access_recertification": true, "secrets_in_scripts": false, "hardcoded_credentials_found": false, "pam_api_token_long_lived": false, "audit_retention_days": 365}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 保管库或策略导出明确显示 | `vault.admin_mfa_enforced=false`、`checkout.approval_required=false` |
| 已确认（配置仓库） | 基础设施代码或配置库明确 | `coverage.local_admin_laps=false`、`governance.access_recertification=false` |
| 推断（待验证） | 由产品默认值或作用域继承推断 | 平台级策略看似启用，但目标平台作用域可能未覆盖 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的会话记录保留期、未读取的第三方账号清单 |

## 4. 优先级口径

- **高**：PAM EOL 或已知漏洞未修、保管库无 HSM / 静态加密关闭 / 备份未加密、管理面公网暴露
  或 MFA 关闭、TLS 关闭、存在未纳管特权账号、服务 / root / 域管 / 云管理账号未纳管、
  应急账号未纳管、签出无审批 / 无 MFA / 无轮换 / 常驻权限 / 明文展示凭据、会话不记录、
  本地管理员共享口令、脚本 / 自动化内含硬编码凭据、PAM 管理角色过宽。
- **中**：补丁陈旧、弱 TLS、备份未测、封存密钥保护弱、轮换间隔过长 / 未对账、共享账号不
  轮换、JIT 缺失或无审批 / 无时限、命令审计关闭 / 记录不防篡改 / 分渠道未记录、tier-0 不用
  PAW、凭据提供程序未加固、PAW 可上网、交互式管理员登录、PAM 管理未分离、第三方未审批 /
  不过期、孤儿账号未复核、复证缺失、API token 长生命周期、审计保留期短。
- **低**：无 HA、审计未外发、会话记录未复核、会话保留期短、敏感命令无告警、未用 SSH CA。
- **info**：字段缺失或未知（`PAM-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 特权账号未纳管 | `unmanaged_privileged_accounts` / `service_accounts_vaulted=false` / `*_admin_unmanaged` | 先把账号盘点做全，按类别分批纳管，服务账号登记依赖，应急账号受控保管 | 重新导出账号清单，确认每类均有归属人、轮换与审计 |
| 签出与轮换失控 | `approval_required=false` / `password_rotation_enabled=false` / `standing_access_default=true` | 签出接审批与 MFA、窗口限时自动收回、开启轮换与失败对账、默认切 JIT、凭据代理注入 | 抽取一次签出与一次轮换，确认审批、MFA、自动归还与对账记录 |
| 会话不可追溯 | `recording_enabled=false` / `recording_tamper_proof=false` | 开启分渠道会话记录与命令审计，记录写入 WORM / 只追加存储并外发，建立复核与告警 | 回放一次会话并确认审计不可本地清除 |
| 保管库自身薄弱 | `hsm_backed=false` / `backup_encrypted=false` / `admin_interface_public=true` | 主密钥入 HSM、备份加密离线并演练恢复、封存密钥分离保管、管理面收敛并强制 MFA + TLS | 核对 HSM 配置、备份恢复记录、管理面外部可达性 |
| 治理与第三方缺口 | 无复证、孤儿账号、第三方长期共享账号、硬编码凭据 | 建立季度复证、生命周期联动清理、第三方审批与自动到期、CI 硬编码凭据扫描、token 短生命周期 | 抽查一次复证、一个离职账号与一个已过期第三方账号 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 账号纳管覆盖 | 重新导出账号清单并与资产 / 人员清单比对 | 无未纳管特权账号；每类有归属人与轮换策略 |
| 签出与轮换 | 抽测签出流程与轮换日志 | 需审批 + MFA、窗口有限、到期收回、轮换成功并对账 |
| 会话与审计 | 核对记录开关、覆盖协议、WORM 与保留期 | 各渠道有记录、命令可检索、审计不可本地删除 |
| 保管库加固 | 检查 HSM、加密、备份恢复、管理面暴露 | 密钥在 HSM、备份加密离线可恢复、管理面仅管理网段可达 |
| 访问路径 | 检查 PAW、LAPS、SSH 证书与管理员登录方式 | tier-0 仅 PAW、本地管理员唯一口令、无交互式管理员登录 |
| 治理与应急 | 复证记录、第三方审批、应急演练 | 复证按期、第三方限时、应急账号可用且有审计 |
