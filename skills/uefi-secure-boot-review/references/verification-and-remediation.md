# UEFI Secure Boot 与固件：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含刷写固件、改写 SPI、绕过 Secure
Boot、清除 TPM 或 DMA 利用步骤。动态验证只在明确授权且隔离的硬件环境中进行，且由具备执行
能力的 agent 按授权范围执行。

## 1. 只读材料

- UEFI 设置基线导出（含 Secure Boot、启动顺序、密码状态、虚拟化、TPM、DMA、Thunderbolt）；
  只导出状态，不导出密码。
- Secure Boot 变量摘要（`SecureBoot`、`SetupMode`、`AuditMode`、`PK`、`KEK`、`db`、`dbx`
  是否存在 / 所有者 / 更新时间；不导出私钥）。
- TPM 状态摘要（存在、启用、owned、measured boot、PCR 策略、clearing 策略、attestation）。
- 固件清单：厂商、型号、当前固件版本、最新版本、EOL 状态、更新历史（不含镜像本体）。
- BMC / 带外管理只读导出：网络隔离、认证、审计配置（细节交对应专项）。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖设备范围。

## 2. 最小 JSON 姿态导出

```json
{
  "host": "workstation-01",
  "environment": "production",
  "firmware_version": "1.12.3",
  "firmware_eol": false,
  "secure_boot": {
    "enabled": true,
    "setup_mode": false,
    "deployed_mode": true,
    "custom_mode": false,
    "pk_owned": true,
    "kek_present": true,
    "db_present": true,
    "dbx_present": true,
    "dbx_updated": true,
    "mok_enrolled": false,
    "unsigned_image_allowed": false,
    "audit_mode": false
  },
  "boot": {
    "usb_boot_enabled": false,
    "network_boot_enabled": false,
    "external_boot_enabled": false,
    "boot_order_locked": true
  },
  "firmware": {
    "admin_password_set": true,
    "boot_password_set": true,
    "firmware_write_protect": true,
    "signed_updates_required": true,
    "capsule_updates": true,
    "rollback_protection": true,
    "me_manufacturing_mode": false
  },
  "tpm": {"present": true, "enabled": true, "owned": true, "measured_boot": true, "clearing_allowed": false},
  "hardening": {
    "dma_protection": true,
    "thunderbolt_security": "user-authorization",
    "smram_locked": true,
    "spi_write_protect": true
  },
  "monitoring": {
    "boot_integrity_monitoring": true,
    "firmware_inventory": true,
    "secure_boot_violation_alerts": true,
    "tpm_attestation": true
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | UEFI / TPM / 固件导出明确显示 | `secure_boot.enabled=false`、`setup_mode=true` |
| 已确认（资产系统） | 固件清单 / 资产库明确记录 | 固件版本 EOL、设备不在支持列表 |
| 推断（待验证） | 由厂商默认值 / 型号推断 | 默认 dbx 版本、旧机型默认 Thunderbolt 策略 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未读取的机群节点、未采集的 TPM 状态 |

## 4. 优先级口径

- **高**：Secure Boot 关闭、setup mode、db / dbx 缺失、允许 unsigned 镜像、固件管理员密码
  缺失、固件更新不要求签名、固件 EOL、Intel ME 制造模式、TPM 禁用。
- **中**：自定义模式未评审、PK 未拥有、dbx 未更新、MOK 未评审、audit mode、USB / 网络 /
  外部启动、启动顺序未锁、启动密码缺失、写保护关闭、capsule / 回滚保护关闭、TPM 缺失 /
  未拥有 / 测量启动关闭 / 清除允许、DMA / Thunderbolt / SMRAM / SPI 保护缺失。
- **低**：KEK 缺失、启动完整性监控 / 固件清单 / 违规告警 / TPM 证明关闭。
- **info**：字段缺失或未知（`UEFI-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| Secure Boot 关闭 / setup mode | 在维护窗口启用 Secure Boot、退出 setup mode、完成 key enrollment；先验证启动镜像签名 | 重新导出 Secure Boot 状态；重启后确认仍为 deployed / enabled（授权维护窗口） |
| db / dbx 缺失或过期 | 通过厂商工具或固件更新部署受控 db / 最新 dbx；保留回滚方案 | 导出变量摘要；核对 dbx 版本与更新记录 |
| 允许 unsigned / audit mode | 改为强制模式，移除未签名启动项；修复驱动 / 内核模块签名 | 导出策略；在授权设备验证未签名启动被拒绝 |
| 固件密码缺失 / 默认 | 设置唯一管理员与启动密码，纳入密码托管 / 轮换；不共享账号 | 导出密码设置状态（不导出密码）；抽查运维流程 |
| 固件更新不验签 / 无 capsule / 无回滚保护 | 启用厂商签名验证、capsule 更新与 anti-rollback；建立更新与回滚流程 | 导出固件策略；用厂商校验工具确认更新包签名（只读） |
| 固件 EOL | 制定硬件替换或隔离计划；无法升级的设备加网络隔离与补偿控制 | 更新资产清单与风险登记；复核隔离策略 |
| TPM 禁用 / 未拥有 / 未测量 | 在授权维护窗口启用 TPM、完成 ownership、启用测量启动与证明 | 导出 TPM 状态；确认 PCR 与加密绑定正常 |
| DMA / Thunderbolt / SPI 暴露 | 启用 IOMMU / DMA 保护、Thunderbolt 用户授权、SMRAM 锁定与 SPI 写保护 | 导出 hardening 配置；核对固件设置 |
| 监控缺失 | 接入启动完整性监控、固件清单与违规告警；定期对账 | 导出监控配置；在授权环境触发测试告警确认到达 |

## 6. 回归与报告

- 修复后按同一导出模板重跑 `check_uefi_posture.py --input <export> --json --fail-on high`，
  对比候选差异；
- 回归矩阵：缺口 id、主机 / 机群、修复方式（固件设置 / 更新 / 替换）、验证方式、验证时间
  （UTC）、结果、遗留风险；
- 报告中写清未覆盖设备、未读取的厂商私有设置与 `UNVERIFIED` 项。
