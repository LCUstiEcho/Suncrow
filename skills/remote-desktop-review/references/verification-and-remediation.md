# 远程桌面（RDP / VNC / VDI）：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含 RDP 绕过、凭据中继、NLA 降级、
会话劫持、口令喷洒或未授权扫描步骤。动态验证只在明确授权且隔离的环境中进行，且由具备
执行能力的 agent 按授权范围执行。

## 1. 只读材料

- GPO / Intune / 站点策略导出：NLA、MFA、会话超时、并发、重定向、Credential Guard。
- 网关与 broker 导出：RD Gateway / VDI 网关认证、MFA、来源限制、管理面暴露。
- 主机与池清单：OS / 补丁、客户端版本、黄金镜像 / 模板、池隔离、策略漂移记录。
- TLS / 证书元数据：TLS 下限、证书签发者 / 到期、CredSSP 补丁状态、加密级别。
- 审计配置：成功 / 失败登录审计、会话记录、外发、保留期、异常告警。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的主机 / 池 / 网关 / 环境。

## 2. 最小 JSON 姿态导出

```json
{
  "estate": "corp-rdp",
  "environment": "production",
  "exposure": {
    "rdp_public": false,
    "vnc_public": false,
    "rdp_port_3389_public": false,
    "vpn_required": true,
    "source_restricted": true,
    "broker_public": false,
    "gateway_admin_public": false
  },
  "auth": {
    "nla_required": true,
    "mfa_required": true,
    "password_policy_strong": true,
    "lockout_enabled": true,
    "default_accounts_disabled": true,
    "shared_accounts": false,
    "privileged_accounts_rdp": false,
    "sso_integrated": true,
    "restricted_admin_mode_used": true,
    "credential_guard_enabled": true
  },
  "tls": {
    "tls_min_version": "1.2",
    "certificate_valid": true,
    "self_signed": false,
    "cert_expiry_days": 180,
    "credssp_patched": true,
    "encryption_level_weak": false
  },
  "session": {
    "session_timeout_minutes": 240,
    "idle_timeout_minutes": 15,
    "max_concurrent_sessions": 2,
    "clipboard_redirect_enabled": false,
    "drive_redirect_enabled": false,
    "printer_redirect_enabled": false,
    "usb_redirect_enabled": false,
    "audio_capture_enabled": false,
    "reconnect_allowed": false
  },
  "vdi": {
    "pool_isolation": true,
    "template_updated": true,
    "gateway_auth": true,
    "mfa_on_gateway": true,
    "policy_drift": false,
    "golden_image_eol": false
  },
  "monitoring": {
    "login_audit_enabled": true,
    "failed_login_logging": true,
    "session_recording_enabled": true,
    "audit_forwarded_remote": true,
    "retention_days": 180,
    "anomaly_alerts_enabled": true
  },
  "patch": {
    "endpoint_eol": false,
    "patch_age_days": 15,
    "client_version_supported": true,
    "client_patch_age_days": 30
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | GPO / 网关 / 池导出明确显示 | `exposure.rdp_public=true`、`auth.nla_required=false` |
| 已确认（配置仓库） | 基础设施代码或策略库明确 | `session.usb_redirect_enabled=true` |
| 推断（待验证） | 由继承或默认值推断 | OU 继承的 GPO，但需实际 `gpresult` 导出确认 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未读取的网关策略、未导出的池模板 |

## 4. 优先级口径

- **高**：RDP / VNC / 3389 公网可达、未要求 VPN、broker / 管理门户公网暴露、NLA 关闭、MFA
  缺失、默认 / 共享 / 特权账号 RDP、CredSSP 未补丁、USB 重定向、网关无认证 / 无 MFA、
  黄金镜像 EOL、主机 EOL、30 天补丁陈旧。
- **中**：来源未限制、弱口令 / 无锁定、SSO 未接、Restricted Admin 未用、Credential Guard
  关闭、TLS 弱 / 证书无效 / 自签 / 临近到期、弱加密、剪贴板 / 磁盘重定向、池未隔离、模板
  未刷新、策略漂移、登录审计缺失、异常告警关闭、客户端不受支持 / 陈旧。
- **低**：会话 / 空闲超时过长、并发过高、打印机 / 音频重定向、重连开放、会话未记录、
  审计未外发、保留期过短。
- **info**：字段缺失或未知（`RDP-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 远程桌面暴露面过大 | RDP / VNC / 3389 公网、无 VPN、broker / 管理面公开 | 关闭公网映射与 3389，强制 VPN / ZTNA / 受控网关，限制来源并保护管理面 | 从外部确认端口不可达；导出网关与安全组策略一致 |
| 登录认证薄弱 | NLA / MFA 缺失、默认 / 共享账号、弱口令、无锁定 | 强制 NLA + MFA、禁用默认 / 共享账号、强口令与锁定、接入 SSO 与条件访问 | 重新导出 GPO，确认生效登录策略；抽查账号清单 |
| 凭据与会话外带 | 特权 RDP、Credential Guard 关闭、重定向开放 | 使用 Restricted Admin / 跳板、启用 Credential Guard，默认关闭剪贴板 / 磁盘 / USB 等重定向 | 抽查非管理任务主机策略，确认重定向关闭且特权登录受限 |
| VDI 模板与网关漂移 | 池未隔离、模板陈旧 / EOL、网关无认证 / MFA、策略漂移 | 按租户 / 工作负载隔离池，定期从补丁基线刷新镜像，网关强制认证 + MFA，建立基线漂移检测 | 比对池模板版本与基线，确认网关认证策略生效 |
| 审计与补丁缺口 | 登录审计 / 远端转发缺失、保留短、主机 EOL / 陈旧 | 启用成功 / 失败登录审计、会话记录与 SIEM 外发，设置异常登录告警，落实 30 天补丁 SLA | 查看审计流与补丁报告，确认告警可触发且日志可追溯 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 暴露面 | 检查 3389 / VNC 监听、网关与安全组 | 公网不可达；仅经 VPN / 受控网关；管理面不公网可达 |
| 登录认证 | 重新导出 GPO / Intune 与账号清单 | NLA + MFA 强制；无默认 / 共享特权账号；锁定生效 |
| TLS / 证书 | 检查 TLS 下限、证书与 CredSSP 补丁 | TLS ≥ 1.2、证书有效、CredSSP 已修补、加密级别合规 |
| 会话与重定向 | 抽查主机池会话策略 | 超时 / 并发合理；剪贴板 / 磁盘 / USB 等默认关闭 |
| 审计与补丁 | 查看审计外发与补丁 / 镜像报告 | 日志进 SIEM、异常告警可触发、主机与客户端在支持与 SLA 内 |
