# 备份与恢复韧性：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含删除备份、加密备份数据、绕过
不可变策略、探测默认口令或恢复点提取步骤。动态验证只在明确授权且隔离的环境中进行，且
由具备执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 平台配置导出：版本 / 补丁、仓库类型、不可变 / Object Lock 策略、软删除与删除保护。
- 作业与资产清单：关键资产、备份范围、最近成功时间、保留策略、例外审批。
- 仓库与复制配置：主 / 副本位置、网络隔离、复制凭据、异地 / 跨账户设置。
- 加密与密钥材料：加密开关、密钥托管位置（HSM / KMS）、可导出性与访问策略。
- 访问控制材料：管理面暴露、MFA、RBAC、管理员账号、删除 / 恢复角色分离、API token。
- 监控与完整性材料：目录校验、异常检测、作业告警、日志外发与保留期。
- 演练记录：恢复测试时间、范围（AD / 数据库 / 应用）、干净环境、DR 站点、用时、RPO / RTO
  对照、runbook 与问题跟踪。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的环境。

## 2. 最小 JSON 姿态导出

```json
{
  "backup": "corp-backup",
  "environment": "production",
  "product": "veeam",
  "version": {"supported": true, "eol": false, "patch_age_days": 90, "known_vulnerability_unpatched": false},
  "coverage": {"critical_assets_in_scope": true, "unprotected_critical_assets": false, "databases_covered": true, "domain_controllers_covered": true, "cloud_workloads_covered": true, "saas_data_covered": true},
  "immutability": {"immutable_backup_enabled": true, "object_lock_enabled": true, "air_gapped_copy": true, "backup_network_isolated": true, "hardened_repository": true, "immutable_retention_days": 30, "soft_delete_enabled": true, "mfa_delete_protection": true},
  "encryption": {"encryption_at_rest": true, "encryption_in_transit": true, "key_managed_outside_backup": true, "encryption_keys_exportable": false, "backup_keys_in_same_vault": false, "backup_keys_in_same_domain": false},
  "access": {"admin_mfa_enforced": true, "sso_enabled": true, "admin_interface_public": false, "rbac_least_privilege": true, "backup_admin_broad": false, "admin_accounts_dedicated": true, "api_tokens_long_lived": false, "job_deletion_role_separated": true, "restore_role_separated": true, "default_credentials_present": false},
  "integrity": {"catalog_integrity_checks": true, "tamper_detection": true, "backup_success_monitoring": true, "failed_jobs_alerted": true, "anomaly_detection": true, "backup_logs_forwarded": true, "backup_logs_retention_days": 180, "catalog_backup_separate": true},
  "recovery": {"restore_tested": true, "restore_test_age_days": 30, "restore_test_covers_ad": true, "restore_test_covers_databases": true, "restore_test_covers_apps": true, "rpo_documented": true, "rto_documented": true, "rpo_hours": 4, "rto_hours": 8, "clean_room_restore_tested": true, "dr_site_tested": true, "runbook_exists": true},
  "replication": {"replication_enabled": true, "replica_offsite": true, "replica_immutable": true, "replica_credentials_separate": true, "retention_days": 60},
  "operations": {"backup_software_patched": true, "backup_infra_monitored": true, "config_backed_up": true, "capacity_alerts": true}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 平台或仓库导出明确显示 | `immutability.immutable_backup_enabled=false`、`access.admin_mfa_enforced=false` |
| 已确认（演练记录） | 恢复演练记录明确记载 | `recovery.restore_tested=false`、`recovery.clean_room_restore_tested=false` |
| 推断（待验证） | 由策略默认值或继承关系推断 | 仓库级不可变看似启用，但个别作业可能使用可写仓库 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的复制副本凭据、未读取的 SaaS 备份范围 |

## 4. 优先级口径

- **高**：平台 EOL 或已知漏洞未修、存在未受保护的关键资产、数据库 / 域控未覆盖、未启用
  不可变 / Object Lock、静态加密关闭、密钥与备份同库 / 可导出 / 由备份系统自管、管理面
  无 MFA 或公网暴露、管理员过宽、默认凭据、目录未单独备份、从未测试恢复、复制副本可变。
- **中**：补丁陈旧、范围未定义、云 / SaaS 未覆盖、无气隙副本、网络未隔离、仓库未加固、
  不可变窗口过短、无软删除 / 无 MFA 删除保护、传输加密关闭、密钥同域、RBAC 未最小化、
  共享管理员账号、长生命周期 token、删除角色未分离、目录完整性 / 篡改 / 作业 / 异常检测
  缺失、失败作业不告警、恢复测试过期 / 未覆盖 AD、数据库、应用 / 干净环境未测 / DR 未测 /
  无 runbook、RPO / RTO 未文档化或超阈值、无复制 / 副本在场 / 同凭据 / 保留期过短、未打补丁、
  配置未备份。
- **低**：无日志外发、日志保留期短、恢复角色未分离、基础设施未监控、无容量告警。
- **info**：字段缺失或未知（`BKP-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 备份可被一键删除 | `immutable_backup_enabled=false` / `object_lock_enabled=false` / `mfa_delete_protection=false` | 启用不可变仓库与 Object Lock，设置离线 / 气隙副本，开启软删除与删除 MFA，隔离备份网络 | 从管理面尝试删除一份合规期内的副本应被拒绝；核对仓库策略与离线副本 |
| 密钥与备份同处失陷 | `key_managed_outside_backup=false` / `keys_same_vault` / `keys_same_domain` | 把备份加密密钥迁到独立 HSM / KMS，禁用导出，限制解密权限并与备份管理边界分离 | 重新导出密钥托管与访问策略，确认备份管理员无法单独解密 |
| 未真正可恢复 | `restore_tested=false` / `restore_test_covers_ad=false` / 测试过期 | 建立按业务分级的恢复演练计划（AD / 数据库 / 核心应用），在隔离干净环境执行并记录用时 | 抽取一次演练记录，确认范围、用时、验证步骤与问题跟踪 |
| 访问控制过宽 | `admin_mfa_enforced=false` / `backup_admin_broad=true` / 默认凭据 | 管理面强制 MFA 与条件访问、RBAC 最小化、专用账号、删除角色分离、清理默认凭据 | 核对账号清单、角色分配与外部可达性 |
| 监控与目录缺失 | `catalog_backup_separate=false` / `no anomaly detection` / 日志未外发 | 单独备份目录并校验完整性，启用异常检测与失败告警，日志外发到不可本地清除的存储 | 模拟一次失败作业与一次异常删除，确认告警与审计可查 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 不可变与隔离 | 重新导出仓库策略并做一次合规期内的删除测试（授权环境） | 删除被拒绝；存在离线 / 气隙副本；备份网络隔离 |
| 密钥分离 | 检查 HSM / KMS 配置与密钥访问策略 | 密钥由外部管理、不可导出、备份管理员无法单独解密 |
| 访问控制 | 检查 MFA、RBAC、专用账号、默认凭据与删除角色 | 管理面需 MFA、无公网暴露、角色分离、无默认凭据 |
| 恢复能力 | 审阅演练记录并抽测一次恢复 | 180 天内有恢复、覆盖 AD / 数据库 / 应用、干净环境与 DR 演练通过 |
| 监控与告警 | 检查目录校验、异常检测、失败告警与日志外发 | 告警可达、日志不可本地清除、目录可独立恢复 |
