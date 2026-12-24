# 虚拟化平台：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含 guest 逃逸、提权、凭据窃取、绕过
认证或破坏可用性的步骤。动态验证只在明确授权且隔离的实验集群中进行，且由具备执行能力的
agent 按授权范围执行。

## 1. 只读材料

- 平台配置导出：版本 / 构建号、管理面暴露、MFA、SSO、会话超时、证书、审计与 syslog、NTP。
- 权限清单：账号、组、角色分配、vCenter 权限对象层级、service account 权限。
- 主机配置：lockdown mode、SSH / ESXi Shell、DCUI、host profile 合规、补丁基线、NTP、syslog。
- 网络与存储配置：vSwitch / distributed switch、端口组安全策略、iSCSI / NFS / SMB / vSAN、
  加密状态、快照清单。
- 备份与监控：备份任务与最近恢复演练记录、HA / DRS / 主机隔离响应配置。
- guest 集成设置：VMware Tools 版本、剪贴板 / 拖放 / 共享文件夹 / USB 直通 / 嵌套虚拟化开关。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的集群 / 主机 / 数据存储。

## 2. 最小 JSON 姿态导出

```json
{
  "platform": "prod-vcenter",
  "product": "vsphere",
  "environment": "production",
  "version": {"eol": false, "build_age_days": 90, "supported": true},
  "management": {
    "admin_interface_public": false,
    "admin_mfa_required": true,
    "admin_source_restricted": true,
    "ssh_enabled": false,
    "esxi_shell_enabled": false,
    "lockdown_mode": true,
    "dcui_access_restricted": true,
    "host_client_public": false,
    "api_public": false,
    "api_session_timeout_minutes": 30,
    "stale_sessions_revoked": true,
    "default_accounts_disabled": true,
    "local_admin_accounts_minimized": true
  },
  "auth": {
    "sso_integrated": true,
    "sso_mfa_enforced": true,
    "local_esxi_accounts_disabled": true,
    "lockout_enabled": true,
    "password_policy_strong": true,
    "shared_admin_accounts": false,
    "role_overprivileged_users": false,
    "vcenter_permissions_broad": false,
    "service_accounts_least_privilege": true
  },
  "tls": {"min_version": "1.2", "valid_certificates": true, "self_signed": false, "cert_expiry_days": 120},
  "network": {
    "management_network_isolated": true,
    "storage_network_isolated": true,
    "vmotion_network_isolated": true,
    "nested_hv_exposed_to_untrusted": false,
    "vnc_console_exposed": false,
    "vm_console_public": false,
    "portgroup_promiscuous_allowed": false,
    "mac_changes_allowed": false,
    "forged_transmits_allowed": false
  },
  "storage": {
    "iscsi_auth_enabled": true,
    "nfs_access_restricted": true,
    "smb_signing_required": true,
    "datastore_encryption_enabled": true,
    "snapshots_age_days": 7,
    "snapshot_chain_depth": 2,
    "backup_enabled": true,
    "backup_tested": true
  },
  "guest": {
    "vm_tools_current": true,
    "clipboard_isolation": true,
    "dragdrop_disabled": true,
    "shared_folders_disabled": true,
    "usb_passthrough_disabled": true,
    "nested_virtualization_disabled": true
  },
  "operations": {
    "ha_enabled": true,
    "host_isolation_response_configured": true,
    "config_backup_enabled": true,
    "host_profile_compliance": true,
    "patch_compliance": true
  },
  "monitoring": {"syslog_remote": true, "ntp_synchronized": true, "audit_logging_enabled": true, "log_retention_days": 90}
}
```

脚本也接受顶层数组、`{"platforms": [...]}` / `records` / `hypervisors` / `clusters` /
`vcenters` / `instances` / `environments` / `assets` 包装的列表，以及逐行一条记录的 `.jsonl`。
`--input` 可指向多个文件或目录（递归收集，跳过 `.git`、`node_modules`、`.venv`、`venv`、
`__pycache__`、`dist`、`build`）。字段缺失或为 `unknown` / `n/a` 时不会当成安全：核心字段
缺失会额外输出 `VIRT-INCOMPLETE-POSTURE`（info）。

## 3. 证据分级

| 级别 | 含义 | 示例 |
| --- | --- | --- |
| A | 直接配置证据 | 主机配置导出中 `lockdown_mode=true`；端口组安全策略导出为 `promiscuous=false` |
| B | 间接 / 聚合证据 | 控制台显示「全部主机已启用 lockdown」，但未逐主机导出 |
| C | 假设 / 未验证 | 文档声称「数据存储已加密」，但加密状态未包含在本次导出中 |

级 C 结论一律写 `UNVERIFIED`，不得计入「已确认通过」。

## 4. 定级

- **high**：管理界面 / API / host client 公网暴露、管理员无 MFA、SSO MFA 未强制、默认账号启用、
  共享管理员账号、证书无效、VNC 暴露、端口组 promiscuous、iSCSI 无认证、备份关闭、hypervisor
  EOL。
- **medium**：SSH / ESXi Shell 开启、未启用 lockdown、DCUI 不受限、SSO 缺失、本地 ESXi 账号、
  无锁定、弱口令策略、过权角色 / 过宽权限、弱 TLS、临近到期证书、管理 / 存储 / vMotion 网络
  未隔离、嵌套 hypervisor 暴露、VM Console 公网、MAC 更改 / forged transmits、NFS 无限制、
  SMB 无签名、未加密、备份未测、剪贴板 / 拖放 / 共享文件夹 / USB 直通、HA 关闭、配置备份关闭、
  加固 / 补丁漂移、syslog 关闭、审计关闭。
- **low**：会话超时缺失、自签证书、vMotion 网络未隔离、快照陈旧 / 链深、guest 工具陈旧、
  嵌套虚拟化、主机隔离响应缺失、NTP 未同步、日志保留期过短、webhook 类低风险项。
- **info**：核心字段缺失（`VIRT-INCOMPLETE-POSTURE`）。

最终定级结合业务上下文：承载生产核心业务或集中管理权限的平台从严；隔离的实验环境可酌情降级，
但必须在报告中注明理由。

## 5. 根因修复模式

| 缺口 | 根因修复 |
| --- | --- |
| 管理面暴露 / 无 MFA | 管理网络收敛到跳板，禁用公网映射；SSO 强制 MFA，移除本地应急账号的日常使用 |
| 未启用 lockdown / Shell 开启 | 按集群启用 lockdown mode，默认关闭 SSH 与 ESXi Shell，临时开启走审批并自动关闭 |
| 权限过宽 | 按角色分离重建权限模型：只读、运维、网络、存储、安全管理员；清理 Everyone 与全对象授权 |
| 端口组策略过宽 | 在 distributed switch 层统一设置 promiscuous / MAC changes / forged transmits 为拒绝，例外端口组登记 |
| 存储访问无认证 | iSCSI 启用 CHAP 并定期轮换；NFS 导出限定主机网段；SMB 强制签名与加密 |
| 备份未演练 | 建立周期性恢复演练并留记录；备份存储隔离、加密、访问受控 |
| guest 集成过宽 | 通过 guest 策略 / 模板统一禁用剪贴板、拖放、共享文件夹、USB 直通与嵌套虚拟化 |
| 补丁 / 加固漂移 | 以 host profile 与补丁基线为唯一来源，定期合规扫描并把漂移主机拉回基线 |

修复优先「集群级 / 模板级默认 + 最小例外」，避免逐主机打补丁导致漂移。

## 6. 回归矩阵

| 修复项 | 回归证据 | 通过标准 |
| --- | --- | --- |
| 管理面收敛 | 重新导出管理节点防火墙 / 暴露配置 | 管理 UI、API、host client 均不对公网开放，脚本无对应 high 候选 |
| 权限模型 | 重新导出角色与权限清单 | 无 Everyone / 全对象授权，无普通用户 Full Admin，service account 最小权限 |
| 端口组策略 | 导出全部端口组安全策略 | 默认拒绝 promiscuous / MAC changes / forged transmits，例外已登记 |
| 存储访问 | 导出 iSCSI / NFS / SMB 配置 | iSCSI CHAP 开启、NFS 有限制、SMB 要求签名 |
| 备份演练 | 备份任务导出 + 最近演练记录 | `backup_enabled=true`、`backup_tested=true` 且有记录 |
| 加固与补丁 | 重新导出 host profile 合规与补丁基线 | `host_profile_compliance=true`、`patch_compliance=true` |
| 完整性 | 重跑 `python check_virtualization_platform.py --input ./exports --fail-on info` | 退出码 0，无 `VIRT-INCOMPLETE-POSTURE` |

所有回归结论附导出时间（UTC）与文件哈希；结论仅覆盖已导出范围。
