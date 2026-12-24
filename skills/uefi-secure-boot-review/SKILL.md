---
name: uefi-secure-boot-review
description: >
  Read-only, evidence-first review of UEFI Secure Boot, firmware update and boot-chain posture from
  local exports: Secure Boot enabled / setup mode / deployed mode / custom mode, PK, KEK, db, dbx
  and MOK state, unsigned or audit-mode boot, USB / PXE / network / external boot, boot order lock,
  firmware admin and boot passwords, firmware write protection, signed updates, capsule updates,
  rollback protection, end-of-life firmware, Intel ME manufacturing mode, TPM presence / enabled /
  owned / measured boot / clearing / attestation, DMA and Thunderbolt security, SMRAM and SPI write
  protection, boot integrity monitoring, firmware inventory and violation alerts. Use for
  authorized reviews of hosts and fleets you own. Parses local exports only; never reads or writes
  firmware, calls a TPM, changes UEFI settings or reboots hosts.
---

# UEFI Secure Boot 与固件姿态评审（UEFI Secure Boot posture review）

对自有或已获书面授权的服务器 / 工作站 / 终端机群做一次**只读、证据优先**的启动链与固件姿态
评审：从固件配置导出、Secure Boot 变量摘要、UEFI 设置基线、固件清单、TPM 状态与监控配置中，
核对启动信任链、固件更新完整性与物理 / DMA 攻击面。产出：主机与固件清单、原始证据快照、
姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意 UEFI 设备（Dell、HP、Lenovo、Supermicro、品牌笔记本、
服务器 BMC / HPE iLO 等等价平台）上使用；脚本只解析本地 JSON / JSONL 导出，不读取或刷写
SPI flash、不调用 TPM、不修改 UEFI / BIOS 设置、不重启主机、不读取 Secure Boot 变量实时值。

## 与相邻 skill 的分工

- `hardware-firmware-review`：固件镜像静态评审（解包、文件系统、更新格式、签名验证逻辑）；
  本 skill 只看**已部署设备 / 机群**的 UEFI 安全设置与启动链姿态，不重复镜像静态分析。
- `iot-device-review`：IoT / 嵌入式设备系统评审；本 skill 针对通用 UEFI 服务器 / 工作站 /
  终端，不重复嵌入式固件外设面。
- `cloud-container-review` / `kubernetes-control-plane-review`：容器与 K8s 控制面；本 skill
  不评软件栈，只评宿主机固件与启动链。
- `crypto-tls-review` / `crypto-secrets-review`：TLS 与密钥管理；本 skill 只看固件签名密钥
  数据库（PK / KEK / db / dbx / MOK）的配置状态与更新，不重复证书链方法论。
- `identity-ad-review` / `oauth-scope-review`：身份与授权；本 skill 只把固件管理员密码、启动
  密码、TPM ownership 作为本机控制项。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的设备、机群与镜像基线；记录主机 / 机群标识、厂商、
  型号、固件版本、环境、导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产机群。
- **只读离线**：优先使用固件设置导出（只读基线 / 控制台导出）、Secure Boot 变量摘要（不导出
  私钥）、TPM 状态摘要、BMC / 带外管理只读导出、资产 / 固件清单与监控配置。
- **不主动探测**：不读取或写 SPI flash、不调用 TPM 命令、不尝试清除 TPM、不修改 Secure Boot
  密钥、不测试 unsigned 镜像、不触发 ME 制造模式、不重启 / 刷写设备；动态验证只在明确授权
  的隔离硬件上由具备执行能力的 agent 进行。
- **不执行写操作**：不修改 UEFI 设置、密码、启动顺序、Secure Boot 模式、dbx 密钥、固件版本或
  BMC 配置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写固件管理员密码、TPM owner password、BitLocker 恢复密钥、
  机器身份证书私钥、序列号全量或客户资产明细；使用稳定别名与脱敏摘要。
- **导出不等于生效**：部分 UEFI 设置可能被厂商默认值、BMC 策略、机群管理系统或操作系统
  侧（如 mokutil / fwupd 策略）覆盖；Secure Boot 变量摘要可能滞后。缺字段按 `UNVERIFIED`
  处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 固件刷写步骤、Secure Boot
  绕过、TPM 清除攻击或 DMA 利用步骤。

## Workflow

1. **范围与资产清单**
   - 列出主机 / 机群、厂商与型号、固件版本、环境中角色（服务器、工作站、笔记本、边缘节点）、
     所有者与导出时间（UTC）；标注未覆盖设备为 `UNVERIFIED`。
   - 记录导出类型（UEFI 设置基线导出、Secure Boot 变量摘要、TPM 状态、固件清单、BMC 只读
     导出）与来源版本 / 哈希。

2. **Secure Boot 状态与密钥数据库**
   - `Secure Boot enabled`、部署模式（非 setup mode）、非 audit mode；不允许 unsigned 镜像。
   - PK 由组织拥有；KEK、db、dbx 存在；dbx 已更新；自定义模式（custom mode）有记录的
     PK / KEK / db 策略；MOK 注册有审批与清单。
   - 核对 Secure Boot 违规事件与日志；确认未长期关闭或仅审计模式运行。

3. **启动面与固件密码**
   - 关闭 USB、PXE / 网络、外部 / 可移动介质启动；启动顺序锁定。
   - 设置固件管理员密码与启动密码；密码不共享、不默认、纳入轮换与托管。
   - 启用固件写保护；更新必须验证签名；支持并启用 capsule / 厂商更新；启用回滚保护。
   - 固件版本不处于 EOL / 不受支持；Intel ME / 管理引擎不在制造模式。

4. **TPM 与测量启动**
   - TPM 存在、启用、已 ownership / provision；测量启动启用（TPM 2.0、PCR 策略）。
   - 禁止无物理在场 / 无策略的 TPM 清除；启用远程证明（如组织有证明服务）。
   - 核对 BitLocker / LUKS 等磁盘加密与 TPM 绑定关系（密钥细节不在本 skill 读取）。

5. **物理与 DMA 攻击面**
   - 启用 DMA 保护 / IOMMU；Thunderbolt / USB4 需用户授权（非 none / legacy）。
   - SMRAM 锁定；SPI flash 写保护；机箱开启检测与 BMC 带外管理按需评审。

6. **监控与生命周期**
   - 启动完整性监控、固件清单 / 版本跟踪、Secure Boot 违规告警、TPM 证明均启用。
   - 固件更新与 dbx 更新有月度 / 季度流程、灰度与回滚方案；新增机型纳入基线。

7. **输出与交接**
   - 生成主机 × 控制矩阵、按严重度排序的候选与根因修复；交 `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、固件设置项 / 变量名或清单记录。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把厂商默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `UEFI-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、固件版本、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/uefi-secure-boot-review/scripts/check_uefi_posture.py --input ./exports/uefi-posture.json
python skills/uefi-secure-boot-review/scripts/check_uefi_posture.py --input ./exports --json --fail-on high
python skills/uefi-secure-boot-review/scripts/check_uefi_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 37 条规则覆盖 Secure Boot 关闭 / setup mode / 自定义模式未评审 / PK 未拥有 / KEK 缺失 /
  db 缺失 / dbx 缺失 / dbx 过期 / MOK 未评审 / 允许未签名镜像 / audit mode、USB / 网络 /
  外部启动 / 启动顺序锁定、固件管理员与启动密码、固件写保护 / 签名更新 / capsule / 回滚
  保护 / EOL / ME 制造模式、TPM 缺失 / 禁用 / 未拥有 / 测量启动 / 清除允许、DMA / Thunderbolt /
  SMRAM / SPI 写保护、启动完整性 / 固件清单 / 违规告警 / TPM 证明与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `UEFI-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合固件实际设置、厂商实现与机群基线人工确认；单元测试
  `tests/test_check_uefi_posture.py` 在仓库夹具上离线实跑通过，**未在真实 UEFI 设备 /
  机群上实跑**。

## References

- [`references/uefi-secure-boot-review-checklist.md`](references/uefi-secure-boot-review-checklist.md) —
  `UEFI-1..UEFI-48`：资产清单、Secure Boot 与密钥数据库、启动面与固件密码、TPM 与测量启动、
  物理 / DMA 攻击面、监控与生命周期、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体菜单名、默认值与产品行为以厂商最新文档为准）：

- Microsoft UEFI Secure Boot documentation: <https://learn.microsoft.com/windows-hardware/design/device-experiences/oem-secure-boot>
- UEFI Forum specifications: <https://uefi.org/specifications>
- TCG TPM 2.0 Library specification: <https://trustedcomputinggroup.org/resource/tpm-library-specification/>
- NIST SP 800-147 / 800-155 firmware guidelines: <https://csrc.nist.gov/publications>

## 维护信息

- 可执行层：`scripts/check_uefi_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_uefi_posture.py` 在仓库夹具上离线实跑通过，**未在真实 UEFI 设备 / 机群
  上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实硬件实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`hardware-firmware-review` 只覆盖固件镜像静态评审，已部署
  设备的 Secure Boot / TPM / 固件更新姿态无专门落点）；概念对照 Microsoft UEFI Secure Boot
  文档、UEFI Forum、TCG TPM 2.0 规范与 NIST SP 800-147 / 800-155。未复制任何上游正文、
  payload 或脚本。
