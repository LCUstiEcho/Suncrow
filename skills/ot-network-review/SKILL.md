---
name: ot-network-review
description: >
  Safety-first review of operational technology and ICS networks: zones and conduits (Purdue model), asset
  inventory (PLCs, RTUs, HMIs, engineering workstations, historians, gateways), passive-first assessment,
  protocol exposure (Modbus, DNP3, IEC 60870-5-104, S7, BACnet, OPC UA), remote-access paths, segmentation,
  change control, monitoring, PLC logic backups and incident-response constraints. Use only in a lab or
  with explicit written authorisation and a safety plan. Not for active exploitation and not for consumer
  IoT devices (use iot-device-review).
---

# OT / ICS 网络安全评审（安全第一）

在 OT 环境里，**生产连续性和人身安全高于一切取证与验证目标**。本 skill 用「被动优先、配置为主、安全计划先行」的方法评审 OT 网络的分区、暴露面、远程访问、工程站与可恢复性。
产出：区域与通道评估、资产与协议发现、经批准的最小验证结果、控制建议与残余风险。本 skill 与 Suncrow 无关；不提供针对控制器的攻击载荷，不执行主动扫描或写入类操作。

## 与相邻 skill 的分工

- `network-internal-review`：通用 IT 内网的分段与 ACL 方法论；OT 场景以本 skill 的安全约束为准。
- `iot-device-review`：消费级 / 商用 IoT 产品系统；本 skill 面向生产与关键基础设施 OT。
- `hardware-firmware-review`：拿得到固件镜像时的离线静态评审；本 skill 不做固件提取。
- `identity-ad-review`：OT 的 AD / 域环境与 IT 共享身份的目录评审；可引用其结论。

## 授权与安全约束（先确认再动手）

- **书面授权 + 安全计划**：必须由 OT 资产所有者、工厂 / 站点安全负责人明确批准；写明允许的动作、禁止动作（主动扫描、广播、写入寄存器、修改 PLC 逻辑、重启设备、固件升级）、维护窗口、值守人员、中止条件与联系人。
- **默认被动**：优先使用配置导出、网络拓扑与路由表、防火墙规则、已有监控 / 资产系统数据、经批准且配置好端口镜像的被动流量分析。
- 没有明确批准时**不发送任何主动探测**；即使批准，也只在维护窗口、限速、限定目标与功能码只读子集，并全程有人值守。
- 不尝试默认口令登录生产控制器、不做写入功能码、不改变安全仪表系统（SIS）状态；任何可能影响物理过程的测试都必须改为实验室或数字孪生环境。
- 报告只给授权方，脱敏敏感拓扑与工艺参数；不写可被直接武器化的 payload。

## Workflow

1. **安全计划与范围**
   - 记录站点 / 产线范围、资产所有者与安全负责人、批准的动作与禁止动作、维护窗口、中止条件与应急联系人。
   - 列出数据来源：网络拓扑、防火墙导出、资产台账、历史被动分析、工程站配置、供应商资料。

2. **架构、分区与通道**（检查项见 [`references/ot-review-checklist.md`](references/ot-review-checklist.md)）
   - 按区域与通道 / Purdue 模型画出：企业 IT、DMZ、站点运营、监控 / HMI、控制、现场设备、安全系统。
   - 找出跨区通道：IT 到 OT 的直连、远程供应商访问、双归属主机、无线 / 蜂窝、USB 与移动介质、云平台网关；每条通道写清方向、协议、审批与补偿控制。
   - 判断是否存在「扁平 OT 网络」「直接穿过 DMZ 的远程访问」「专线与第三方无边界互通」。

3. **资产与协议**
   - 资产清单：PLC、RTU、HMI、工程站（EWS）、历史数据库、协议网关、交换机、无线设备、SIS；来源与置信度标注（台账 / 被动发现 / 主动发现）。
   - 协议暴露：Modbus/TCP、DNP3、IEC 60870-5-104、S7、BACnet、OPC UA、EtherNet/IP 等；哪些跨区可见；这些协议本身大多缺乏认证，因此**网络隔离与访问控制是主要边界**。
   - OPC UA / DNP3 等的安全模式（证书、认证、Secure Authentication 若可用）作为加分项评审，但不是所有设备都支持。

4. **远程访问、工程站与介质**
   - 远程访问：是否经跳板 / 堡垒机、MFA、会话审计、按需开通、供应商账号管理、离线审批；是否存在直连隧道。
   - 工程站（EWS）加固：专用、补丁策略、应用白名单 / 终端防护、工程软件与项目文件权限、工程师口令与共享账号。
   - 可移动介质：准入控制、白名单、扫描站；无线与 BYOD 边界。
   - 控制器保护：程序下载 / 运行 / 停止模式切换的钥匙开关与口令、程序校验与完整性监视（若可用）。

5. **可恢复性与安全监控**
   - PLC 逻辑 / 项目文件 / 配置的离线备份与恢复演练；恢复后校验。
   - 变更管理、补丁策略（含供应商验证与停机窗口、无法打补丁时的补偿控制）。
   - 监控：是否部署被动 IDS / 流量异常检测、日志集中、告警到值守人员；SOC 与 OT 的协同流程。
   - 事件响应：OT 特有的停机与安全约束、与 IT IR 的衔接、取证与恢复顺序。

6. **判定与建议**
   - 每条发现写：区域 / 通道或资产、证据来源（配置 / 被动 / 经批准的主动）、前提、安全影响（保密 / 完整性 / 可用性，含对工艺与安全的影响）、建议、补偿控制、残余风险。
   - 建议优先「架构与流程」：分区与通道收敛、远程访问经堡垒机 + MFA、供应商访问审批、介质控制、工程站加固、备份与恢复演练、被动监控。

## Evidence and Uncertainty

- 证据引用：拓扑 / 防火墙导出条目、协议与流量的被动分析摘要、工程站配置、资产台账来源、经批准主动验证的目标 / 功能码 / 时间。
- 区分 `已确认（证据: …）`（配置或被动数据）与 `假设（待验证）`（未验证的可达性或影响）；不能验证就写 `UNVERIFIED`，不要为了「确认」去冒险主动探测。
- 不把「发现了 Modbus 端口」直接写成「可被远程操控」；影响需结合分区、可达性与设备权限。
- 不编造 IP、设备型号、固件版本或流量内容。

## Verification

- [ ] 书面授权与安全计划已记录；禁止动作、维护窗口、中止条件与联系人明确；实际执行未越界。
- [ ] 区域与通道、跨区路径、远程访问、介质与无线边界均有结论。
- [ ] 资产与协议清单标注来源与置信度；OT 协议缺乏认证的边界依赖说清楚。
- [ ] 工程站加固、控制器保护、备份与恢复演练、补丁 / 补偿控制、监控与 IR 衔接均有结论或 `不适用`。
- [ ] 每条发现写明安全影响（S / I / A）、建议与残余风险；未验证项不冒险探测。
- [ ] 报告仅限授权方，已脱敏。

## 可执行检查（离线脚本）

[`scripts/check_ot_zones.py`](scripts/check_ot_zones.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的 OT 资产 / 通道 JSON，不接触 PLC / SCADA、不修改输入。

```bash
python skills/ot-network-review/scripts/check_ot_zones.py --export ot-export.json
python skills/ot-network-review/scripts/check_ot_zones.py --export ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别导出。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合 Purdue 模型分区与现场补偿措施人工确认；单元测试 `tests/test_check_ot_zones.py` 在仓库夹具上离线实跑通过，**未在真实 OT 环境实跑**。

## References

- [`references/ot-review-checklist.md`](references/ot-review-checklist.md) — 安全计划、分区与通道、资产与协议、远程访问、工程站、恢复与监控的逐项检查表。

外部参考（概念映射，以官方最新版本为准）：

- NIST SP 800-82 Guide to OT Security — <https://csrc.nist.gov/pubs/sp/800/82/r3/final>
- IEC 62443 overview — <https://www.isa.org/standards-and-publications/isa-standards/isa-iec-62443-series-of-standards>
- CISA Cross-Sector Cybersecurity Performance Goals — <https://www.cisa.gov/cross-sector-cybersecurity-performance-goals>
- CISA Shields Up / ICS advisories — <https://www.cisa.gov/topics/industrial-control-systems>

## 维护信息

- 可执行层：`scripts/check_ot_zones.py` 自研离线只读脚本；单元测试 `tests/test_check_ot_zones.py` 在仓库夹具上实跑通过，**未在真实 OT 环境实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
