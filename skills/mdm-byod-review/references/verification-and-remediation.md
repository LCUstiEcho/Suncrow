# 移动设备管理（MDM）与 BYOD：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含越狱 / root 绕过、证书固定绕过、
MAM 逃逸、设备数据提取或口令猜测步骤。动态验证只在明确授权且隔离的环境中进行，且由
具备执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 注册配置：注册方式与限制、平台覆盖、work profile / 监督状态、注册令牌保管与轮换记录。
- 合规策略：口令、加密、越狱 / root 检测、最低 OS、补丁滞后、威胁防护、阻断动作与范围。
- 条件访问：授权控制（合规设备 / MFA / app protection）、阻断规则、旧版认证阻断、例外。
- 应用与 MAM：允许列表、侧载限制、受管商店、MAM 策略、加密、剪贴板 / 另存为 / 备份、应用擦除。
- 数据保护：工作 / 个人隔离、USB、剪贴板、选择性擦除与完整擦除、个人设备擦除审批。
- 配置分发：Wi-Fi 认证方式、是否共享 PSK、每应用 VPN、VPN 必选与防泄漏、证书与到期。
- 生命周期与治理：丢失 / 被盗流程、退役 / 擦除审批、离职解绑自动化、管理面 MFA / RBAC /
  默认账号、审计保留与漂移 / 越狱告警。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的平台 / 设备组。

## 2. 最小 JSON 姿态导出

```json
{
  "mdm": "corp-mdm",
  "environment": "production",
  "product": "intune",
  "version": {"supported": true, "eol": false, "patch_age_days": 30},
  "enrollment": {"personal_enrollment_unrestricted": false, "work_profile_used": true, "ios_supervised_required": true, "enrollment_token_secured": true, "jailbroken_device_enrolled": false, "rooted_device_enrolled": false},
  "compliance": {"passcode_required": true, "passcode_min_length": 6, "encryption_required": true, "jailbreak_detection": true, "root_detection": true, "min_os_version_enforced": true, "os_patch_max_age_days": 14, "device_threat_protection": true, "compliance_failure_blocked": true},
  "conditional_access": {"conditional_access_enabled": true, "require_compliant_device": true, "require_mfa": true, "block_jailbroken": true, "block_rooted": true, "app_protection_required": true, "legacy_auth_blocked": true},
  "apps": {"app_allowlist": true, "sideloading_blocked": true, "unknown_sources_allowed": false, "managed_google_play": true, "app_protection_policy_enabled": true, "app_data_encrypted": true, "app_copy_paste_blocked": true, "app_save_as_blocked": true, "app_backup_blocked": true, "app_wipe_on_unenroll": true},
  "data_protection": {"work_profile_isolated": true, "usb_data_transfer_blocked": true, "clipboard_blocked": true, "selective_wipe": true, "full_wipe_corporate_owned": true, "personal_wipe_restricted": true, "device_backup_blocked": true},
  "profiles": {"wifi_profile_secured": true, "wifi_psk_shared": false, "vpn_per_app": true, "vpn_managed": true, "vpn_traffic_prevented": true, "certificate_distributed": true, "certificate_expiry_days": 90},
  "lifecycle": {"remote_wipe_enabled": true, "retire_device_enabled": true, "lost_device_process": true, "wipe_approval_required": true, "unenroll_on_leave": true, "stale_device_cleanup": true, "offboarding_automated": true},
  "governance": {"admin_mfa_required": true, "admin_roles_broad": false, "admin_public_exposed": false, "default_accounts_disabled": true, "audit_logging": true, "audit_retention_days": 365},
  "monitoring": {"compliance_drift_alert": true, "jailbreak_alert": true, "detection_time_hours": 12}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 策略导出明确显示 | `compliance.passcode_required=false`、`conditional_access.require_compliant_device=false` |
| 已确认（配置仓库） | 配置库或策略即代码明确 | `apps.sideloading_blocked=false`、`lifecycle.unenroll_on_leave=false` |
| 推断（待验证） | 由默认策略、组分配或继承关系推断 | 策略看似启用，但目标用户组可能未纳入分配 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的证书到期时间、未读取的例外清单 |

## 4. 优先级口径

- **高**：平台 EOL；个人注册无限制；注册令牌未保护；越狱 / root 设备允许注册；无口令 /
  无加密 / 无越狱或 root 检测；合规失败不阻断；无 MAM 策略 / MAM 不加密；侧载或未知来源
  允许；工作资料未隔离；个人擦除不受限；Wi-Fi 配置开放；VPN 未受管或可泄漏；无远程
  擦除；离职不解绑；管理面无 MFA / 角色过宽 / 公网暴露 / 默认账号；无条件访问或无条件
  访问的合规设备要求 / 无 MFA / 旧版认证允许。
- **中**：补丁陈旧；无 work profile 或 iOS 未监督；无最低 OS 或补丁滞后；无威胁防护；
  口令过短；条件访问未阻断越狱 / root 或未要求 app protection；无应用允许列表；无受管
  应用商店；MAM 剪贴板 / 另存为 / 备份允许；无应用擦除；USB 或剪贴板共享；无选择性 /
  完整擦除；企业数据可进云备份；Wi-Fi 共享 PSK；无每应用 VPN；无客户端证书；证书临期；
  无退役 / 丢失流程 / 擦除审批 / 僵尸设备清理 / 离职自动化；无审计日志；无漂移或越狱告警；
  检测时效超过 24 小时。
- **低**：审计保留期短。
- **info**：字段缺失或未知（`MDM-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 准入过宽 | `personal_enrollment_unrestricted=true` / 越狱或 root 设备可注册 / 注册令牌未保护 | 限制个人注册到批准组，保护并轮换批量注册令牌，越狱 / root 设备在注册与合规阶段都拒绝 | 用测试设备验证：未授权个人设备无法注册；越狱 / root 设备被拒或被阻断 |
| 合规不阻断 | `compliance_failure_blocked=false` / 无口令 / 无加密 / 无 OS 下限 | 合规策略强制口令、加密、OS 下限与补丁滞后，失败动作设为阻断，并接入条件访问 | 构造不合规设备，确认访问被拒并有修复引导 |
| 企业数据外流 | `sideloading_blocked=false` / MAM 剪贴板 / 另存为 / 备份允许 / 工作资料未隔离 | 启用 MAM 加密与限制项、禁止侧载与未知来源、启用 work profile / 容器隔离、禁止企业数据进云备份 | 用测试账号验证：复制 / 保存 / 备份到个人位置被阻止，卸载时企业数据被擦除 |
| 配置与隧道薄弱 | Wi-Fi 共享 PSK / VPN 未受管 / 无每应用 VPN / 无客户端证书 | 改用证书或 Enterprise 认证、关闭共享 PSK、启用受管 always-on 与每应用 VPN、禁隧道外泄漏、证书自动续期 | 检查下发的配置文件与设备端实际 VPN / Wi-Fi 状态 |
| 生命周期与治理缺口 | 无远程擦除 / 无离职解绑 / 无擦除审批 / 无审计 / 管理面无 MFA | 建立丢失 / 退役 / 离职流程并自动化，擦除需审批并记录，管理面强制 MFA 与最小 RBAC，开启审计与漂移告警 | 抽取一次离职与一次丢失处理记录，确认解绑 / 擦除与审计可查 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 注册归属 | 检查注册限制、令牌保管与越狱 / root 处理 | 个人注册受控、令牌受保护、非合规设备被拒 |
| 合规与条件访问 | 用测试设备触发不合规并尝试访问资源 | 访问被阻止、需要 MFA 与 app protection、旧版认证被拒 |
| 应用与数据保护 | 检查 MAM 策略与容器化，做一次复制 / 另存为尝试 | 企业数据不能流向个人应用 / 云备份，退出时被擦除 |
| 配置分发 | 检查 Wi-Fi / VPN / 证书下发配置 | 无共享 PSK、VPN 受管且防泄漏、证书未临期 |
| 生命周期与治理 | 检查离职 / 丢失流程、审计与管理面配置 | 离职自动解绑、擦除有审批记录、管理面 MFA 且审计保留达标 |
