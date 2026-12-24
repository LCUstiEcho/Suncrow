# VoIP 与 SIP：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含 SIP 注册绕过、呼叫欺诈拨号串、
配置窃取、口令尝试或未授权扫描步骤。动态验证只在明确授权且隔离的环境中进行，且由具备
执行能力的 agent 按授权范围执行。

## 1. 只读材料

- PBX / SBC 配置导出：SIP 监听与注册策略、TLS / SRTP、认证方式、锁定、泛洪防护、管理面。
- 分机与拨号计划导出（脱敏）：分机权限、class of service、出站路由、通配规则、外转。
- 媒体与证书材料：SIP TLS 下限、证书有效期 / 签发者、SRTP / DTLS-SRTP 启用状态、RTP 范围。
- 会议 / 语音信箱配置：PIN 要求、主持人控制、录音可见性、锁定与外部通知。
- 自动配置与固件：provisioning 认证、传输方式、provisioning key 是否默认、固件签名与版本。
- 日志与审计：CDR、认证失败日志、远端转发、保留期、敏感字段。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的 PBX / 网关 / 环境。

## 2. 最小 JSON 姿态导出

```json
{
  "deployment": "corp-voip",
  "environment": "production",
  "product": "asterisk",
  "version": {"eol": false, "supported": true, "patch_age_days": 45},
  "network": {
    "sip_port_public": false,
    "registration_public": false,
    "mgmt_interface_public": false,
    "mgmt_mfa": true,
    "mgmt_source_restricted": true,
    "sbc_present": true,
    "media_ports_public": false,
    "rtp_port_range_broad": false
  },
  "tls": {
    "tls_min_version": "1.2",
    "certificate_valid": true,
    "self_signed": false,
    "cert_expiry_days": 180,
    "srtp_required": true,
    "dtls_srtp_enabled": true
  },
  "auth": {
    "registration_auth_required": true,
    "digest_md5": false,
    "default_credentials": false,
    "weak_password_policy": false,
    "lockout_enabled": true,
    "registration_flood_protection": true,
    "identity_header_trust_loose": false,
    "extension_default_password": false,
    "anonymous_calls_allowed": false,
    "allow_udp_registration": false,
    "guest_access_broad": false
  },
  "dialplan": {
    "international_dialing_open": false,
    "premium_rate_open": false,
    "outbound_allowlist": true,
    "dial_pattern_wildcard": false,
    "restricted_extension_outbound": false,
    "blind_transfer_allowed": false,
    "caller_id_spoofing_allowed": false,
    "external_call_forwarding_allowed": false
  },
  "conferencing": {
    "conference_pin_required": true,
    "conference_pin_weak": false,
    "host_controls": true,
    "recording_public": false
  },
  "voicemail": {
    "voicemail_pin_required": true,
    "voicemail_default_pin": false,
    "voicemail_lockout": true,
    "external_notify_exposes_info": false
  },
  "provisioning": {
    "auto_provision_auth": true,
    "tftp_plaintext_config": false,
    "default_provision_key": false,
    "firmware_signature_verified": true,
    "device_enumeration_enabled": false,
    "provisioning_interface_public": false
  },
  "logging": {
    "cdr_enabled": true,
    "auth_failure_logging": true,
    "remote_logging": true,
    "sensitive_logging": false,
    "log_retention_days": 180
  },
  "firmware": {
    "phone_firmware_eol": false,
    "gateway_firmware_eol": false,
    "firmware_age_days": 60
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | PBX / SBC 配置导出明确显示 | `network.sip_port_public=true`、`auth.registration_auth_required=false` |
| 已确认（配置仓库） | 拨号计划 / 基础设施代码明确 | `dialplan.dial_pattern_wildcard=true` |
| 推断（待验证） | 由模板或厂商默认值推断 | 新分机默认权限，但需导出实际生效值 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未读取的 SBC 策略、未导出的会议 PIN 配置 |

## 4. 优先级口径

- **高**：PBX / SIP / 注册 / 管理面 / 媒体公网暴露、无 SBC、TLS 弱、SRTP 关闭、注册无认证、
  默认凭据、身份头信任过宽、匿名呼叫、国际不受限且高费率开放、通配拨号、会议无 PIN、
  语音信箱默认 PIN、自动配置无认证、TFTP 明文、默认 provisioning key、配置接口公网暴露、
  平台 / 话机 / 网关固件 EOL。
- **中**：补丁陈旧、管理无 MFA / 来源开放、RTP 范围过宽、证书无效 / 自签 / 临近到期、digest
  MD5、弱口令策略、无锁定 / 泛洪防护、分机默认口令、明文 UDP 注册、访客权限过宽、
  无出站白名单、受限分机外呼、盲转、主叫伪造、外部转接、会议弱 PIN / 无主持人控制 /
  录音公开、语音信箱无锁定、固件未签名、设备枚举、CDR / 认证日志缺失、日志敏感。
- **低**：盲转提示、非关键日志未远端外发、保留期过短、语音信箱通知泄露。
- **info**：字段缺失或未知（`VOIP-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 根因模式 | 典型信号 | 根因修复 | 验证 |
|:---|:---|:---|:---|
| 语音暴露面过大 | SIP / 注册 / 管理面 / 媒体公网可达、无 SBC | 部署 SBC / SIP 防火墙前置，关闭公网直连，管理面限源并强制 MFA | 从外部视角确认端口不可达，配置导出确认仅 SBC 入口 |
| 注册认证薄弱 | 注册无认证、默认凭据、弱口令、无锁定 / 泛洪防护 | 强制独立强凭据、TLS 注册、失败锁定与速率限制、身份头由认证上下文决定 | 抽查分机导出确认无默认口令，日志显示失败锁定生效 |
| 拨号计划滥用 | 国际 / 高费率开放、通配路由、无 class of service | 默认拒绝出站、按业务建 allow-list / CoS、禁用通配与受限分机外呼、开启异常呼叫告警 | 抽取普通与受限分机，确认不能拨打未授权目的地 |
| 媒体与配置明文 | SRTP 关闭、TFTP 下发、默认 provisioning key | 强制 SRTP / DTLS-SRTP，自动配置改 HTTPS + 认证 + 轮换密钥，固件签名校验 | 导出 TLS / SRTP 与 provisioning 配置，确认无明文路径 |
| 审计与补丁缺口 | CDR / 认证日志缺失、未外发、固件陈旧 / EOL | 启用 CDR 与认证失败日志并外发 SIEM，建立固件 EOL 与 180 天补丁 SLA | 查看审计流与固件清单，确认告警与补丁可追溯 |

## 6. 回归矩阵

| 修复项 | 回归检查 | 通过标准 |
|:---|:---|:---|
| 暴露面与 SBC | 检查 SIP / RTP / 管理面监听与外部暴露 | 仅 SBC 受限入口；管理面不公网可达 |
| 注册认证 | 重新导出分机认证、锁定与身份头策略 | 注册必须认证；无默认凭据；身份头不被终端伪造 |
| 拨号计划 | 抽查普通 / 受限 / 访客分机的出站权限 | 无通配外呼；国际 / 高费率按业务白名单 |
| 媒体与配置 | 检查 SIP TLS / SRTP 与 provisioning 配置 | TLS ≥ 1.2、SRTP 强制、HTTPS 自动配置、无默认密钥 |
| 日志与固件 | 查看 CDR / 认证日志与固件版本 | 日志外发且保留达标；固件受支持并在 SLA 内 |
