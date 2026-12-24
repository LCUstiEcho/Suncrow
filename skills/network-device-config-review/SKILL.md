---
name: network-device-config-review
description: >
  Read-only, evidence-first review of network device configuration posture (routers, switches,
  firewalls) from local exports: telnet, HTTP admin server, SSHv1, public management exposure,
  VTY ACLs and timeouts, auxiliary port, weak management TLS, USB and password recovery, default
  credentials, AAA and local fallback, weak password storage, cleartext enable password, broad
  privilege, lockout, banner, routing protocol authentication and plaintext auth, route filters
  and max-prefix limits, unfiltered redistribution, DHCP snooping, dynamic ARP inspection, BPDU
  and root guard, port security, unused ports, VLAN 1 and native VLAN mismatches, SNMPv1/v2c,
  default or read-write community, CDP/LLDP edge exposure, TFTP and finger services, NTP
  authentication, logging and remote syslog, control-plane policing, config backup, firmware EOL
  and staleness. Use for authorized reviews of devices you own. Parses local exports only; never
  connects to a device, logs in or changes configuration.
---

# 网络设备配置安全姿态评审（network device config review）

对自有或已获书面授权的路由器、交换机、防火墙做一次**只读、证据优先**的配置基线评审：从
配置导出、合规扫描结果或资产库导出的姿态记录中，核对管理面、认证、路由协议、二层防护、
管理服务、日志与固件状态。产出：设备清单、证据快照、控制项矩阵、风险优先级与可验证的
修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Cisco IOS / NX-OS、Juniper Junos、Arista EOS、Huawei VRP、
H3C Comware、Fortinet / Palo Alto 等及同类网络设备；脚本只解析本地 JSON / JSONL 姿态导出，
不连接设备、不执行 CLI、不尝试登录、不修改配置。

## 与相邻 skill 的分工

- `network-service-review`：网络服务暴露面与认证强度（SSH / RDP / 数据库等通用服务）；
  本 skill 只看网络设备自身的配置基线（管理面、路由、二层、SNMP 等）。
- `network-internal-review`：内网分段、防火墙 / ACL 规则与东西向可达性；本 skill 不评规则集
  语义，只评设备配置项。
- `vpn-remote-access-review`：VPN / 远程接入网关的隧道参数与客户端策略；本 skill 不重复 VPN
  专项，只把设备上的 VPN 相关管理面暴露视为管理面问题。
- `cloud-network-review`：云 VPC / 安全组 / 负载均衡暴露；本 skill 面向传统网络设备。
- `crypto-tls-review`：TLS 与证书通用方法论；本 skill 只把管理面 TLS 下限作为配置项。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的设备与网络；记录厂商 / 型号 / 固件版本、环境、
  导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：只读取 `show running-config` 的脱敏导出、合规扫描结果、资产库姿态记录；不连接
  设备、不执行任何 CLI。
- **不主动探测**：不登录设备、不尝试默认或弱口令、不枚举 SNMP community、不发送路由协议
  报文、不做 VLAN hopping / STP 攻击 / ARP 欺骗 / DHCP 欺骗验证。
- **不执行写操作**：不修改配置、不重启接口、不更换证书或固件；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写口令、enable secret、SNMP community、PSK、TACACS / RADIUS
  密钥或证书私钥；使用稳定别名与脱敏摘要。
- **导出不等于生效**：配置可能包含未生效的模板、继承自全局模板或被后续 ACL 覆盖；未导出的
  设备 / 控制项按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写口令破解、SNMP 枚举、ARP
  欺骗或 VLAN 跳转步骤。

## Workflow

1. **范围与设备清单**
   - 列出厂商 / 型号 / 固件版本、角色（核心 / 汇聚 / 接入 / 边界 / 防火墙）、环境、管理地址
     与变更窗口。
   - 记录导出源（配置备份、合规扫描、资产库）、哈希与导出时间（UTC）；未覆盖的设备单列
     `UNVERIFIED`。

2. **管理面**
   - 禁用 telnet 与明文 HTTP 管理；SSH 仅 v2；管理面不对公网 / 非管理网段开放。
   - VTY 绑定来源 ACL，配置空闲超时，关闭 AUX 端口；管理面 TLS 下限 ≥ 1.2；禁用 USB 与
     密码恢复，或对其做物理与流程控制。

3. **认证与授权**
   - 使用 AAA（TACACS+ / RADIUS）且不回退本地；无默认 / 共享账号；口令存储使用强哈希，禁用
     type 7 等可逆存储；enable 使用强 secret 而非明文 password；权限按角色最小化；启用
     登录锁定、banner 与强口令策略。

4. **路由与二层防护**
   - 动态路由启用认证且不使用明文认证；配置前缀过滤、max-prefix 上限与重分发过滤。
   - 接入层启用 DHCP snooping、动态 ARP 检查、BPDU guard、root guard、端口安全；未使用端口
     shutdown；接入端口不落在 VLAN 1；native VLAN 一致。

5. **管理服务**
   - 优先 SNMPv3；SNMPv1/v2c 仅限只读且受 ACL 限制、无默认 community；不启用读写 community。
   - 边缘端口关闭 CDP / LLDP 或做受控；不启用 TFTP / finger 等服务；NTP 启用认证并指向可信源。

6. **日志、控制面与补丁**
   - 启用日志、时间戳、informational 级别并外发远程 syslog；启用控制面保护（CoPP）与配置备份；
     固件不在 EOL 且补丁在 SLA 内。

7. **输出与交接**
   - 生成设备 × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、设备别名或配置行（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把厂商默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `ND-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、设备数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/network-device-config-review/scripts/check_network_device_config.py --input ./exports/network-devices.json
python skills/network-device-config-review/scripts/check_network_device_config.py --input ./exports --json --fail-on high
python skills/network-device-config-review/scripts/check_network_device_config.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 52 条规则覆盖管理面（telnet / HTTP / SSHv1 / 公网暴露 / VTY ACL 与超时 / AUX / TLS /
  USB / 密码恢复）、认证（默认凭据 / AAA 与回退 / 弱口令存储 / 明文 enable / 宽权限 / 锁定 /
  banner / 口令策略）、路由（认证缺失 / 明文认证 / 前缀过滤 / max-prefix / 重分发）、二层
  （DHCP snooping / DAI / BPDU guard / root guard / 端口安全 / 闲置端口 / VLAN 1 / native
  VLAN）、服务（SNMPv1/v2c / 默认 community / 读写 community / 无 ACL / CDP 与 LLDP 边缘暴露 /
  TFTP / finger / NTP 认证与可信源）、日志（禁用 / 未外发 / 无时间戳 / 级别过宽）、控制面与
  固件（CoPP / 配置备份 / EOL / 陈旧）与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `ND-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合设备实际配置、角色与业务上下文人工确认；单元测试
  `tests/test_check_network_device_config.py` 在仓库夹具上离线实跑通过，**未在真实网络设备上实跑**。

## References

- [`references/network-device-config-review-checklist.md`](references/network-device-config-review-checklist.md) —
  `ND-1..ND-52`：范围与设备清单、管理面、认证与授权、路由与二层防护、管理服务、日志 /
  控制面 / 补丁、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NSA Network Infrastructure Security Guide（以官方页面为准）: <https://www.nsa.gov/Press-Room/Research-Centers/>
- CISA 网络设备加固与 SNMP / 管理面安全指引（以官方页面为准）: <https://www.cisa.gov/>
- Cisco Guide to Harden Cisco IOS Devices: <https://www.cisco.com/c/en/us/support/docs/ip/access-lists/13608-21.html>
- NIST SP 800-82（Guide to OT Security，网络设备基线参考）: <https://csrc.nist.gov/pubs/sp/800/82/r3/final>

## 维护信息

- 可执行层：`scripts/check_network_device_config.py` 自研离线只读脚本；单元测试
  `tests/test_check_network_device_config.py` 在仓库夹具上离线实跑通过，**未在真实网络设备上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`network-service-review` 侧重服务暴露、`network-internal-review`
  侧重分段与规则语义，网络设备自身配置基线没有专门落点）；概念对照 Cisco IOS 加固指南、
  NSA / CISA 网络设备加固指引与 NIST SP 800-82。未复制任何上游正文、payload 或脚本。
