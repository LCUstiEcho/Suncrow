# 网络设备配置：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含口令破解、SNMP community 枚举、
ARP 欺骗、VLAN 跳转或路由协议攻击步骤。动态验证只在明确授权且隔离的环境中进行，且由具备
执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 配置导出：`show running-config` 的脱敏导出、合规扫描报告（如 CIS / 厂商基线）、资产库姿态记录。
- 管理面导出：管理接口暴露、管理 ACL、VTY 配置、AAA 配置（不含共享密钥）、日志配置、版本。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的设备。
- 导出前对口令、enable secret、SNMP community、TACACS / RADIUS 密钥、PSK 做脱敏或只保留
  「是否已配置 / 哈希类型」标记。

## 2. 最小 JSON 姿态导出

```json
{
  "device": "core-sw-01",
  "vendor": "cisco",
  "environment": "production",
  "firmware": {"eol": false, "age_days": 90, "version_supported": true},
  "management": {
    "telnet_enabled": false,
    "http_server_enabled": false,
    "https_server_enabled": true,
    "ssh_v1_enabled": false,
    "management_exposed_public": false,
    "vty_acl_restricted": true,
    "vty_timeout_minutes": 10,
    "aux_port_enabled": false,
    "tls_min_version": "1.2",
    "usb_disable": true,
    "password_recovery_disabled": true
  },
  "auth": {
    "aaa_enabled": true,
    "aaa_fallback_local": false,
    "default_credentials": false,
    "password_type_weak": false,
    "enable_password_cleartext": false,
    "enable_secret_strong": true,
    "privileged_users_broad": false,
    "lockout_enabled": true,
    "login_banner": true,
    "local_password_policy_strong": true
  },
  "routing": {
    "dynamic_routing_enabled": true,
    "auth_missing": false,
    "plaintext_auth": false,
    "prefix_filters": true,
    "max_prefix_limit": true,
    "redistribution_filtered": true
  },
  "switching": {
    "dhcp_snooping": true,
    "dynamic_arp_inspection": true,
    "bpdu_guard": true,
    "root_guard": true,
    "port_security": true,
    "unused_ports_shutdown": true,
    "vlan1_used_for_access": false,
    "native_vlan_mismatch": false
  },
  "services": {
    "snmp_enabled": true,
    "snmp_version": "3",
    "snmp_default_community": false,
    "snmp_read_write": false,
    "snmp_acl_restricted": true,
    "cdp_on_edge_ports": false,
    "lldp_on_edge_ports": false,
    "tftp_server_enabled": false,
    "finger_enabled": false,
    "ntp_authenticated": true,
    "ntp_trusted_source": true
  },
  "logging": {"enabled": true, "remote_syslog": true, "timestamps_enabled": true, "level_informational": true},
  "control_plane": {"copp_enabled": true, "config_backup_enabled": true}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 配置导出 / 合规扫描明确显示 | `management.telnet_enabled=true`、`services.snmp_version="2c"` |
| 已确认（配置仓库） | 模板 / 自动化配置明确 | 模板中 `vty_acl_restricted=false` |
| 推断（待验证） | 由角色或默认值推断 | 接入交换机默认未配置 DHCP snooping |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未纳管的设备、未读取的 ACL 命中统计 |

## 4. 优先级口径

- **高**：telnet / 明文 HTTP 管理、管理面公网暴露、VTY 无 ACL、默认凭据、无 AAA、弱口令存储、
  明文 enable password、路由明文认证、SNMPv1/v2c、默认 community、读写 community、固件 EOL。
- **中**：SSHv1、管理面弱 TLS、密码恢复、AAA 本地回退、enable secret 弱、宽权限、无锁定、
  弱口令策略、路由认证缺失、无前缀过滤 / max-prefix / 重分发过滤、DHCP snooping / DAI / BPDU
  guard / root guard / 端口安全缺失、闲置端口未关、SNMP 无 ACL、CDP 边缘暴露、TFTP、NTP 无
  认证、日志禁用 / 未外发、CoPP 缺失、配置备份缺失、固件陈旧。
- **低**：VTY 超时缺失、AUX 端口启用、USB 未禁用、无 banner、VLAN 1 接入、native VLAN
  不一致、LLDP 边缘暴露、finger、NTP 不可信源、日志无时间戳 / 级别过宽。
- **info**：字段缺失或未知（`ND-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| telnet / HTTP / SSHv1 | `transport input ssh`、`no ip http server`、仅启用 SSHv2 | 导出确认 `telnet_enabled=false`、`http_server_enabled=false`、`ssh_v1_enabled=false` |
| 管理面暴露 | 管理面移入管理 VRF / 管理网段；边界 ACL 只允许跳板来源；VTY 绑定 ACL | 导出确认 `management_exposed_public=false`、`vty_acl_restricted=true` |
| 默认凭据 / 无 AAA / 本地回退 | 删除默认账号；接入 TACACS+ / RADIUS；关闭 server-failure fallback；本地仅保留 break-glass | 导出确认 `default_credentials=false`、`aaa_enabled=true`、`aaa_fallback_local=false` |
| 弱口令存储 / 明文 enable | `service password-encryption` 不满足要求，改用 `enable algorithm-type scrypt secret` 与强哈希；清理 type 7 | 导出确认 `password_type_weak=false`、`enable_password_cleartext=false`、`enable_secret_strong=true` |
| 路由认证缺失 / 明文 | 为 OSPF / BGP / IS-IS 启用 keychain 或 TCP-AO / MD5+ 认证；禁止明文认证 | 导出确认 `auth_missing=false`、`plaintext_auth=false` |
| 路由过滤缺失 | 邻居配置 prefix-list / route-map 与 maximum-prefix；重分发加 route-map | 导出确认 `prefix_filters=true`、`max_prefix_limit=true`、`redistribution_filtered=true` |
| 二层防护缺失 | 接入层启用 DHCP snooping、DAI、BPDU guard、root guard、port-security；闲置端口 shutdown 并入隔离 VLAN；显式配置 native VLAN | 导出确认 switching 各字段；在授权窗口内核对端口状态 |
| SNMP 弱配置 | 迁移到 SNMPv3 authPriv；删除 v1/v2c 与默认 / RW community；绑定 ACL | 导出确认 `snmp_version="3"`、community 相关标记全部安全 |
| 日志 / 控制面 / 补丁 | 启用日志与外发、CoPP、配置备份；建立固件补丁 SLA，EOL 设备替换 | 导出确认 logging / control_plane / firmware 字段；在日志平台检索到测试事件 |

## 6. 回归矩阵

| 控制项 | 导出字段 | 通过条件 | 证据 |
|:---|:---|:---|:---|
| 管理面协议 | `management.telnet_enabled` / `http_server_enabled` / `ssh_v1_enabled` | 均为 false | 配置导出 |
| 管理面边界 | `management.management_exposed_public` / `vty_acl_restricted` | false / true | 配置导出 + 边界 ACL |
| 认证 | `auth.aaa_enabled` / `aaa_fallback_local` / `default_credentials` | true / false / false | AAA 配置导出 |
| 口令卫生 | `auth.password_type_weak` / `enable_password_cleartext` / `enable_secret_strong` | false / false / true | 配置导出（脱敏） |
| 路由安全 | `routing.auth_missing` / `plaintext_auth` / `prefix_filters` / `max_prefix_limit` | 全为安全值 | 配置导出 |
| 二层防护 | `switching.*` | 全为安全值 | 配置导出 |
| 管理服务 | `services.*` | SNMPv3、无默认 / RW community、边缘 CDP / LLDP 关闭、NTP 认证 | 配置导出 |
| 日志与补丁 | `logging.*` / `control_plane.*` / `firmware.*` | 全为安全值 | 配置导出 + 日志平台 |

## 7. 报告衔接

- 候选按 `vuln-triage` 的证据分级复核后进入 `pentest-report`；姿态缺口与已验证漏洞分开列示。
- 修复后重跑 `check_network_device_config.py`，对照 `--json` 输出确认对应规则不再命中，并把
  验证日期、导出范围写入本 skill「维护信息」。
