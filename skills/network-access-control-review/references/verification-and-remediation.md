# 网络准入控制（NAC）：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含绕过 802.1X、MAB 欺骗、伪造
RADIUS、EAP 中继、口令猜测或共享密钥破解步骤。动态验证只在明确授权且隔离的环境中进行，
且由具备执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 策略导出：认证策略、授权策略（VLAN / ACL / 安全组 / SGT）、访客与 BYOD 策略、例外。
- 接入层清单：有线端口、无线 SSID、VPN 网关、IoT / OT 网段与对应的认证 / 授权配置。
- RADIUS / TACACS+ 材料：客户端（NAS）清单、共享密钥强度与轮换记录、accounting、代理、
  EAP 证书主题与到期时间、日志外发目标。
- 身份源材料：目录 / IdP 集成方式、LDAP TLS、本地账号清单、默认账号状态、管理门户 MFA。
- 画像与姿态材料：profiling 策略、MAB 规则、无头设备白名单、posture 策略与修复 VLAN。
- 审计与监控材料：认证失败监控、异常 MAB 告警、管理审计、保留期、配置备份与变更记录。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的站点。

## 2. 最小 JSON 姿态导出

```json
{
  "nac": "hq-nac",
  "environment": "production",
  "product": "cisco-ise",
  "version": {"supported": true, "eol": false, "patch_age_days": 45, "known_cve_unpatched": false},
  "enforcement": {"wired_dot1x_enforced": true, "wireless_dot1x_enforced": true, "monitor_mode_only": false, "eap_tls_required": true, "peap_mschapv2_allowed": false, "weak_eap_md5": false, "eap_fast_anonymous_provisioning": false, "supplicant_cert_validation": true, "machine_auth_enabled": true, "user_auth_enabled": true, "mab_fallback_open": false, "open_port_mode": false, "legacy_protocols_disabled": true},
  "identity_source": {"ad_integrated": true, "ldap_over_tls": true, "local_accounts_minimal": true, "default_accounts_disabled": true, "admin_portal_mfa": true},
  "radius": {"radius_tls_enabled": true, "radius_shared_secret_weak": false, "radius_accounting_enabled": true, "radius_source_restricted": true, "radius_admin_exposed": false, "radius_eap_cert_valid": true, "eap_cert_expiry_days": 200, "radius_proxy_protected": true, "radius_log_forwarded": true, "mab_uses_same_radius_secret": false, "tacacs_plus_shared_secret_weak": false},
  "authorization": {"dynamic_vlan_enabled": true, "dynamic_acl_enabled": true, "acl_default_deny": true, "change_of_authorization_enabled": true, "coa_secure": true, "guest_to_corporate_segmented": true, "iot_segmented": true, "ot_segmented": true, "least_privilege_policy": true, "wildcard_policy_broad": false, "policy_admin_restricted": true},
  "profiling": {"device_profiling_enabled": true, "mab_unknown_devices_blocked": true, "mab_password_reused": false, "mab_uses_mac_as_password": false, "headless_devices_restricted": true, "posture_assessment_enabled": true, "byod_managed": true, "guest_lifecycle_enabled": true, "guest_portal_tls": true, "guest_portal_unauthenticated_open": false, "sponsor_required": true},
  "monitoring": {"auth_failure_monitoring": true, "excessive_failure_alert": true, "admin_audit_log": true, "audit_retention_days": 365, "config_backup": true, "fail_open_fallback": false, "bypass_account_protected": true, "supplicant_bypass_monitored": true}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 策略或 RADIUS 导出明确显示 | `enforcement.monitor_mode_only=true`、`monitoring.fail_open_fallback=true` |
| 已确认（配置仓库） | 网络配置库或 IaC 明确 | `authorization.guest_to_corporate_segmented=false`、`monitoring.config_backup=false` |
| 推断（待验证） | 由模板 / 站点默认值或继承关系推断 | 全局策略看似强制，但个别端口仍为 open-port |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的 NAS 清单、未读取的 MAB 设备列表 |

## 4. 优先级口径

- **高**：NAC EOL 或已知漏洞未修；有线 / 无线 802.1X 未强制或仅 monitor；弱 EAP-MD5 /
  EAP-FAST 匿名 PAC；客户端不校验证书；MAB 回退开放；访客未分段；管理门户无 MFA；默认
  账号未禁用；LDAP 明文；RADIUS 共享密钥弱 / 管理面公网暴露 / EAP 证书无效；MAB 未知
  设备放行 / 口令复用 / MAC 作口令；访客门户无 TLS 或开放；fail-open；绕过账号未保护。
- **中**：补丁陈旧、未要求 EAP-TLS、允许 PEAP-MSCHAPv2、无机器认证 / 无用户认证、
  open-port、传统协议未禁用、未集成目录、本地账号过多、RADIUS 无 TLS / 无 accounting /
  来源未限制 / 代理未保护 / 复用用户密钥 / TACACS+ 密钥弱、无动态 VLAN / ACL / 默认允许 /
  无 CoA / CoA 未保护 / IoT / OT 未分段 / 最小权限策略弱 / 通配策略 / 策略管理过宽、
  无画像 / 无头设备未限制 / 无姿态评估 / BYOD 未受管 / 访客生命周期或担保缺失、无失败
  监控与告警、无管理审计、无配置备份、supplicant bypass 未监控。
- **低**：RADIUS 日志未外发、审计保留期短。
- **info**：字段缺失或未知（`NAC-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 强制不足 / 可回退 | `monitor_mode_only=true` / `mab_fallback_open=true` / `open_port_mode=true` | 把 monitor 模式按端口分批切到强制；限制 MAB 到白名单端口；禁用 open-port 与 fail-open | 抽查端口与 SSID 的生效配置，确认强制认证且未知设备被拒 |
| EAP 认证薄弱 | `eap_tls_required=false` / `weak_eap_md5=true` / `supplicant_cert_validation=false` | 迁移到 EAP-TLS，禁用弱 EAP 与匿名 PAC，强制客户端校验证书（受信 CA + 名称匹配） | 检查 supplicant 配置与 RADIUS 证书链、确认弱 EAP 已移除 |
| RADIUS 信任边界薄弱 | 共享密钥弱 / 管理面公网 / EAP 证书无效 / MAB 复用密钥 | 轮换强密钥并把 MAB 与用户密钥分离、启用 RadSec / TLS、收敛管理面、更新即将到期证书 | 核对客户端清单、密钥轮换记录、证书有效期与管理面外部可达性 |
| 授权后权限过宽 | `dynamic_acl_enabled=false` / `wildcard_policy_broad=true` / 访客未分段 | 启用动态 VLAN / ACL 并默认拒绝，去掉 any-any，访客 / IoT / OT 各自分段 | 抽查三类接入的授权结果与可访问范围 |
| 访客与终端治理缺口 | 无生命周期、门户开放、BYOD 未受管、无姿态评估 | 开启访客生命周期与担保、门户 TLS、BYOD 注册 / 证书、posture 与修复 VLAN | 检查访客门户、过期账号回收与不合规终端的实际处置 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 802.1X 强制 | 抽查端口 / SSID 生效配置 | 强制认证、非 monitor 模式、无 fail-open |
| EAP 与证书 | 检查 supplicant 与 RADIUS 证书配置 | EAP-TLS 生效、弱 EAP 禁用、证书有效且受信 |
| RADIUS 加固 | 检查共享密钥、来源限制、accounting 与日志 | 密钥强且分离、来源受限、日志可查且外发 |
| 授权与分段 | 抽查 VLAN / ACL / 安全组结果 | 默认拒绝、无 any-any、访客 / IoT / OT 隔离 |
| 访客与 BYOD | 检查门户、生命周期、BYOD 注册与姿态 | 门户 TLS、账号到期回收、未受管设备受限 |
| 监控与审计 | 模拟失败认证查看告警与审计 | 告警可达、审计保留满足要求、配置有备份 |
