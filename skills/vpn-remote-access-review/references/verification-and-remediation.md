# VPN 与远程接入网关：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含 IKE 破解、PSK 抓取、默认口令尝试、
用户枚举或隧道绕过步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行能力的 agent
按授权范围执行。

## 1. 只读材料

- 网关配置导出：IKE / IPsec / SSL VPN 策略、证书、认证方式、账号与组、ACL、会话限制。
- 管理面只读导出：管理接口暴露、来源限制、MFA、管理员账号、审计配置、版本与补丁级别。
- 客户端策略导出：split tunnel、DNS、Always-On、设备姿态、自动更新、客户端版本。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的网关 / 租户。

## 2. 最小 JSON 姿态导出

```json
{
  "gateway": "corp-vpn-1",
  "environment": "production",
  "product": "ikev2",
  "exposure": {
    "internet_exposed": true,
    "admin_interface_public": false,
    "management_interface_public": false,
    "admin_source_restricted": true,
    "admin_mfa": true,
    "portal_https_only": true,
    "portal_tls_min_version": "1.2",
    "self_signed_certificate": false,
    "certificate_expiry_days": 120
  },
  "ike": {
    "version": "ikev2",
    "aggressive_mode": false,
    "psk_used": false,
    "default_psk": false,
    "weak_encryption": false,
    "weak_integrity": false,
    "dh_group_min": 14,
    "certificate_auth": true
  },
  "ipsec": {"pfs": true, "weak_encryption": false, "weak_integrity": false, "traffic_selector_wide": false},
  "legacy": {"pptp_enabled": false, "l2tp_without_ipsec": false, "ikev1_enabled": false, "sslvpn_tls10": false},
  "remote_access": {
    "enabled": true,
    "split_tunnel": false,
    "client_isolation": true,
    "device_posture_check": true,
    "per_user_acl": true,
    "session_timeout_minutes": 480,
    "max_sessions_per_user": 2,
    "dns_leak_protection": true,
    "always_on": true
  },
  "auth": {
    "mfa_required": true,
    "password_only": false,
    "local_accounts_enabled": false,
    "default_accounts_enabled": false,
    "sso_integrated": true,
    "lockout_threshold": 5,
    "password_policy_strong": true,
    "certificate_revocation_checked": true
  },
  "patches": {
    "firmware_eol": false,
    "firmware_age_days": 60,
    "known_vulnerable_build": false,
    "client_auto_update": true,
    "client_eol": false
  },
  "audit": {
    "auth_logging": true,
    "admin_logging": true,
    "log_forwarded_remote": true,
    "session_logging": true
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 网关配置 / 管理导出明确显示 | `ike.aggressive_mode=true`、`exposure.admin_interface_public=true` |
| 已确认（配置仓库） | 客户端策略 / 基础设施代码明确 | `remote_access.split_tunnel=true` |
| 推断（待验证） | 由产品默认值或部署形态推断 | 云托管网关默认关闭管理面，但需导出确认 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的遗留网关、未读取的会话策略 |

## 4. 优先级口径

- **高**：管理面 / 管理 API 公网暴露、管理员无 MFA、门户明文、PPTP、L2TP 无 IPsec、aggressive
  mode、默认 PSK、弱 IKE / IPsec 算法、弱 DH group、SSL VPN TLS 1.0、MFA 缺失或仅口令、默认
  账号、固件 EOL、已知脆弱构建。
- **中**：管理来源未限制、门户弱 TLS、自签证书、证书临近到期、IKEv1、PSK 认证、无证书认证、
  IPsec 无 PFS、宽流量选择器、split tunnel、客户端未隔离、无设备姿态、无每用户 ACL、本地
  账号、无锁定、弱口令策略、未校验证书吊销、固件陈旧、客户端 EOL。
- **低**：会话超时缺失 / 过长、并发会话无上限、DNS 泄露防护未开、Always-On 未开、未接 SSO、
  客户端不自动更新、审计日志缺失 / 未外发。
- **info**：字段缺失或未知（`VPN-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| 管理面公网暴露 | 把管理接口移到管理网段 / 跳板，安全组只允许运维来源；关闭公网管理端口 | 导出确认 `admin_interface_public=false`、`management_interface_public=false` 且来源受限 |
| 管理员无 MFA | 管理账号接入 SSO / IdP 并强制 MFA；本地管理员仅保留 break-glass 且受监控 | 导出确认 `admin_mfa=true`；用测试账号验证登录需第二因子（授权窗口内） |
| 门户明文 / 弱 TLS | 仅保留 HTTPS 并强制跳转，TLS 下限 1.2+；更换受信证书并设置到期告警 | 导出确认 `portal_https_only=true`、`portal_tls_min_version>=1.2`、`self_signed_certificate=false` |
| 遗留协议 | 禁用 PPTP / IKEv1 / aggressive mode / 裸 L2TP；迁移到 IKEv2；过渡期单独隔离并设截止日期 | 导出确认 legacy 全部 false 且 `ike.version=ikev2` |
| PSK / 弱算法 | 改为证书认证；站点间 PSK 改为非默认值并可轮换；加密改 AES-GCM、完整性 SHA-256+、DH ≥ 14 | 导出确认 `psk_used=false` / `dh_group_min>=14` / 弱算法标记全部 false |
| 访问面过宽 | 默认全隧道；开启客户端隔离与每用户 ACL；流量选择器收敛到业务子网；设会话超时与并发上限 | 导出确认对应字段；在授权窗口用测试账号核对访问范围 |
| 认证薄弱 | 强制 MFA、接入 SSO、禁用本地 / 默认账号、启用锁定与强口令策略、启用 CRL / OCSP | 导出确认 auth 全部通过；授权窗口内用测试账号验证锁定与吊销生效 |
| 补丁落后 | 建立固件补丁 SLA；EOL 设备替换；客户端强制自动更新 | 导出确认 `firmware_eol=false`、`firmware_age_days<=365`、`known_vulnerable_build=false` |
| 审计缺失 | 开启认证 / 管理 / 会话日志并外发集中日志平台；日志脱敏 | 导出确认 audit 全部 true；在日志平台检索到测试登录事件 |

## 6. 回归矩阵

| 控制项 | 导出字段 | 通过条件 | 证据 |
|:---|:---|:---|:---|
| 管理面暴露 | `exposure.admin_interface_public` / `management_interface_public` | 均为 false | 配置导出 + 安全组导出 |
| 门户 TLS | `exposure.portal_https_only` / `portal_tls_min_version` | true 且 ≥ 1.2 | 配置导出 |
| 隧道协议 | `ike.version` / `legacy.*` | IKEv2 且 legacy 全 false | 配置导出 |
| 密码学 | `ike.*` / `ipsec.*` | 无弱算法标记，DH ≥ 14，PFS 开启 | 配置导出 |
| 客户端访问控制 | `remote_access.*` | split tunnel 关闭、隔离与 ACL 开启、超时 / 并发有上限 | 客户端策略导出 |
| 认证强度 | `auth.*` | MFA 强制、无本地 / 默认账号、锁定与吊销校验开启 | IdP 导出 + 网关导出 |
| 补丁与客户端 | `patches.*` | 非 EOL、补丁在 SLA 内、客户端自动更新 | 资产台账 + 厂商公告 |
| 审计 | `audit.*` | 全为 true | 日志平台检索记录 |

## 7. 报告衔接

- 候选按 `vuln-triage` 的证据分级复核后进入 `pentest-report`；姿态缺口与已验证漏洞分开列示。
- 修复后重跑 `check_vpn_posture.py`，对照 `--json` 输出确认对应规则不再命中，并把验证日期、
  导出范围写入本 skill「维护信息」。
