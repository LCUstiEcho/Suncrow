# 企业 PKI 与 CA：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含模板滥用、证书伪造、私钥导出或
默认口令尝试步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行能力的 agent 按
授权范围执行。

## 1. 只读材料

- CA 配置导出：CA 层级、密钥提供程序、版本 / 补丁、角色服务、注册传输与审计配置。
- 模板只读清单：模板名（脱敏）、EKU、SAN / Subject 来源、有效期、可导出性、审批、ACL。
- 角色与 ACL 导出：CA 管理员、证书管理员、审核员、模板写 / 注册权限。
- 吊销材料：CRL 发布周期 / 年龄、CDP、OCSP 启用与签名算法、响应器加固记录。
- 运维记录：密钥备份、恢复演练、CA 仪式、变更审批、轮换与事件吊销 runbook。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的 CA / 环境。

## 2. 最小 JSON 姿态导出

```json
{
  "pki": "corp-pki",
  "environment": "production",
  "product": "adcs",
  "version": {"supported": true, "eol": false, "patch_age_days": 60},
  "hierarchy": {"root_offline": true, "root_in_domain": false, "cross_cert_unreviewed": false, "trust_store_broad": false},
  "keys": {
    "hsm_backed": true,
    "key_exportable": false,
    "key_size_bits": 4096,
    "weak_algorithm": false,
    "key_backup_encrypted": true,
    "key_backup_tested": true,
    "ceremony_documented": true
  },
  "ca_security": {
    "ca_admin_broad": false,
    "ca_admin_separated": true,
    "officer_role_separated": true,
    "audit_logging_enabled": true,
    "audit_forwarded_remote": true,
    "backup_enabled": true,
    "backup_offline": true,
    "backup_tested": true,
    "ca_web_enrollment_exposed": false,
    "ca_admin_interface_public": false,
    "ca_rpc_restricted": true,
    "ndes_enabled": false,
    "ndes_acl_restricted": true,
    "scep_enabled": false,
    "scep_password_weak": false,
    "http_enrollment_enabled": false,
    "epa_enforced": true
  },
  "templates": {
    "san_supplied_by_requester": false,
    "subject_supplied_by_requester": false,
    "any_purpose_eku": false,
    "client_auth_eku_low_priv": false,
    "enrollment_agent_template_wide": false,
    "manager_approval_required": true,
    "authorized_signatures_required": true,
    "template_acl_write_broad": false,
    "template_acl_enroll_broad": false,
    "template_acl_editable_by_low_priv": false,
    "max_validity_days": 365,
    "allows_exportable_key": false
  },
  "lifecycle": {
    "crl_published": true,
    "crl_age_hours": 12,
    "cdp_https_available": true,
    "ocsp_enabled": true,
    "ocsp_sha1": false,
    "ocsp_responder_hardened": true,
    "auto_enrollment_broad": false,
    "expired_certs_in_trust_store": false,
    "certificate_inventory_maintained": true,
    "audit_retention_days": 365
  },
  "policy": {
    "decommissioned_ca_still_trusted": false,
    "template_changes_approved": true,
    "root_rotation_plan": true,
    "incident_revocation_plan": true
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | CA / 模板导出明确显示 | `templates.san_supplied_by_requester=true`、`keys.hsm_backed=false` |
| 已确认（配置仓库） | 基础设施代码或配置库明确 | `lifecycle.ocsp_enabled=false`、`policy.root_rotation_plan=false` |
| 推断（待验证） | 由产品默认值或继承关系推断 | 子 CA 继承父 CA 的 CDP，但需实际导出确认 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未读取的 NDES ACL、未导出的模板 ACL |

## 4. 优先级口径

- **高**：EOL CA、根 CA 在线或加入域、CA 密钥未受 HSM 保护 / 可导出、弱密钥或弱算法、CA
  审计关闭、模板允许申请者自填 SAN / Subject、AnyPurpose EKU、可导出密钥模板、NDES /
  SCEP / HTTP 注册暴露或弱口令、已停用 CA 仍受信任。
- **中**：补丁陈旧、跨证书未评审、信任存储过宽、密钥备份未加密 / 未测、CA 管理员过宽或
  未分离、备份在线、CA 管理面 / Web 注册公网暴露、RPC 未限制、EPA 未启用、模板审批 /
  授权签名缺失、模板 ACL 过宽、有效期过长、CRL 未发布 / 过期、CDP 无 HTTPS、OCSP 关闭 /
  SHA-1 / 响应器未加固、自动注册过宽、证书库存缺失、变更未审批。
- **低**：SCIM 之外的辅助控制缺失、审计保留期过短、SSO 会话过长、告警关闭、根轮换计划
  不完整、事件吊销 runbook 缺失。
- **info**：字段缺失或未知（`PKI-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 模板过度授权 | `san_supplied_by_requester` / `any_purpose_eku` / ACL 过宽 | 收紧模板 ACL、限制 SAN / Subject 来源、移除 AnyPurpose、启用审批 / 授权签名 | 重新导出模板有效 ACL 与 EKU，确认低权限主体不能注册 |
| CA 密钥托管薄弱 | `hsm_backed=false` / `key_exportable=true` / 备份未测 | 将 CA 密钥迁移到 HSM / 受控密钥库，禁用导出，离线加密备份并做恢复演练 | 核对密钥提供程序、导出标志、备份恢复记录 |
| 注册传输暴露 | `ndes_enabled` / `scep_enabled` / `http_enrollment_enabled` | 关闭未使用角色，限制来源，启用 HTTPS 与 EPA，改用强认证 | 外部视角确认端口不可达，配置导出确认角色与 ACL |
| 吊销链路失效 | `crl_published=false` / `crl_age_hours` 过大 / `ocsp_enabled=false` | 恢复 CRL 发布与 CDP / OCSP 可用性，迁移 OCSP 到 SHA-256 并加固响应器 | 重新检查 CRL 年龄、CDP 可达性、OCSP 响应签名与来源限制 |
| 生命周期治理缺失 | 库存 / 轮换 / 吊销 runbook 缺失 | 建立证书库存、到期告警、CA 变更审批、轮换计划与吊销 runbook | 抽取一份到期证书与一次变更，确认流程可追溯 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 模板 ACL / EKU | 重新导出模板有效权限与 EKU | 低权限主体不能写模板；SAN / Subject 不可自填；无 AnyPurpose |
| 密钥与备份 | 检查 HSM、可导出性与恢复演练记录 | 密钥不可导出、备份加密离线、恢复演练通过 |
| 注册传输 | 检查 CA 角色、ACL、HTTPS / EPA 与外部暴露 | 未使用角色关闭；公网不可达；仅 HTTPS + EPA |
| 吊销发布 | 检查 CRL 年龄、CDP、OCSP 与响应器 | CRL 新鲜且可达；OCSP 非 SHA-1 且加固 |
| 轮换 / 应急 | 桌面推演一次根轮换与事件吊销 | 角色、时限、沟通与回滚清晰可执行 |
