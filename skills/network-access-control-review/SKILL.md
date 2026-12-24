---
name: network-access-control-review
description: >
  Read-only, evidence-first review of network access control (NAC) and 802.1X posture from
  local exports: wired and wireless 802.1X enforcement, monitor-only mode, EAP-TLS vs
  PEAP-MSCHAPv2 and weak EAP, supplicant server-certificate validation, machine and user
  authentication, MAB fallback and open-port risk, RADIUS / TACACS+ infrastructure (TLS, shared
  secrets, accounting, source restriction, proxy, EAP certificate expiry), dynamic VLAN / ACL
  and change of authorization, guest / IoT / OT segmentation, device profiling, headless device
  handling, posture assessment, BYOD onboarding, guest lifecycle and portal security, fail-open
  behaviour, bypass accounts, logging and audit. Use for authorized reviews of Cisco ISE, Aruba
  ClearPass, FortiNAC, Forescout, PacketFence, FreeRADIUS or similar. Parses local exports only;
  never sends RADIUS / EAP traffic, authenticates or changes policy.
---

# 网络准入控制（NAC）与 802.1X 安全姿态评审

对自有或已获书面授权的 NAC / 802.1X 部署做一次**只读、证据优先**的姿态评审：从策略导出、
RADIUS / TACACS+ 客户端与密钥配置、EAP 证书信息、接入层端口与 SSID 清单、画像与姿态
策略、访客 / BYOD 配置与审计摘要中，核对"谁可以接入、接入后拿到什么权限、失败时是否
放行、是否可被绕过"。产出：接入层覆盖矩阵、证据快照、NAC 控制面 × 控制项矩阵、风险
优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Cisco ISE、Aruba ClearPass、FortiNAC、Forescout、
PacketFence、FreeRADIUS 或同类方案；脚本只解析本地 JSON / JSONL 导出，不发送 RADIUS /
TACACS+ / EAP 报文、不认证、不连接网络设备、不修改任何策略。

## 与相邻 skill 的分工

- `network-device-config-review`：路由器 / 交换机 / 防火墙的设备配置基线（含 DHCP
  snooping、DAI、port-security 等二层防护）；本 skill 只看 802.1X / NAC 的认证、授权与
  准入闭环。
- `wireless-security-review`：Wi-Fi / BLE 的加密模式、PMF、WPS 与访客隔离；本 skill 只把
  企业 SSID 的 802.1X / EAP 与访客门户作为 NAC 接入面。
- `network-internal-review`：内网分区与东西向可达性；本 skill 只看"接入时被分到哪个 VLAN /
  ACL / 安全组"这一准入决策。
- `identity-ad-review` / `identity-sso-review`：目录与 SSO 自身的安全；本 skill 只看 NAC
  如何查询目录 / IdP 及本地账号是否最小化。
- `vuln-triage` / `pentest-report`：姿态缺口交它们做可利用性研判与成报；本 skill 不写
  finding 状态，也不提供绕过 802.1X / MAB 或伪造 RADIUS 的步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 NAC、策略服务器与接入层；记录产品 / 版本、
  环境、导出时间（UTC）与证据来源。预发 / 测试环境结论不外推到生产。
- **只读离线**：只读取配置导出、策略导出、证书信息、日志摘要与运维文档。
- **不主动操作**：不发送 RADIUS / TACACS+ / EAP 报文、不认证、不连接 NAS / 交换机 / 无线
  控制器、不枚举账号、不测试 MAB 口令、不探测管理面。
- **不执行写操作**：不改策略、不改 VLAN / ACL 映射、不改共享密钥、不启停端口、不改访客
  生命周期；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写共享密钥、证书私钥、用户口令、MAC 清单或用户 PII；
  使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能被站点级 / 设备级覆盖或端口配置取代；未导出的接入层、
  RADIUS 客户端或策略按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具利用细节**：finding 写控制缺口、证据与根因修复，不写绕过 802.1X、MAB 欺骗、
  伪造 RADIUS 或中继 EAP 的步骤。

## Workflow

1. **范围与身份源**
   - 列出纳入 NAC 的接入层（有线端口、无线 SSID、VPN、访客、IoT / OT）与例外；核对身份源
     为目录 / IdP、目录查询加密、本地账号最小化、默认账号禁用、管理门户 MFA。
   - 记录导出源、哈希与时间（UTC）；未覆盖接入层单列 `UNVERIFIED`。

2. **802.1X 与 EAP**
   - 有线 / 无线 802.1X 均强制启用且非 monitor-only；EAP-TLS 为首选，PEAP-MSCHAPv2 有补偿
     控制，弱 EAP 与匿名 PAC 禁用；客户端校验服务器证书；机器 + 用户认证；MAB 回退不放行
     未知设备；失败时不 fail-open；传统回退协议禁用。

3. **RADIUS / TACACS+ 基础设施**
   - 传输受 TLS / RadSec 保护、共享密钥强随机并轮换、accounting 启用、客户端来源受限、
     管理面不公网、EAP 证书有效且未临期、代理流量受保护、MAB 不复用用户密钥、TACACS+
     密钥强、日志外发。

4. **授权、动态 VLAN / ACL 与分段**
   - 动态 VLAN 与动态 ACL 启用、ACL 默认拒绝、无通配 any-any、CoA 启用且受保护；访客 /
     IoT / OT 分别分段。

5. **MAB、设备画像与终端姿态**
   - 设备画像启用、未知设备不经 MAB 放行、MAB 口令不跨设备复用、不以 MAC 为口令、无头设备
     限定端口 / 策略、终端姿态评估与修复 VLAN、BYOD 受管。

6. **访客、BYOD 与生命周期**
   - 访客账号有生命周期、门户强制 TLS、不允许未认证开放接入、需要担保 / 审批。

7. **回退、监控、变更与输出**
   - 认证失败 / 异常 MAB / supplicant bypass 已监控并告警；管理操作审计且保留 ≥ 180 天；
     配置备份与变更评审；输出按严重度排序的候选、证据引用与根因修复，交 `vuln-triage` /
     `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、策略 / 站点别名或证书主题（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把"策略存在"
  当成"已在所有端口 / SSID 生效"。
- 缺失关键字段时脚本输出 `NAC-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、端口数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/network-access-control-review/scripts/check_nac_posture.py --input ./exports/nac.json
python skills/network-access-control-review/scripts/check_nac_posture.py --input ./exports --json --fail-on high
python skills/network-access-control-review/scripts/check_nac_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 63 条姿态规则 + 1 条完整度提示（`NAC-INCOMPLETE-POSTURE`）：版本 EOL / 补丁 / 已知
  漏洞、802.1X 强制与 monitor 模式、EAP-TLS / PEAP-MSCHAPv2 / 弱 EAP / EAP-FAST / 证书
  校验 / 机器与用户认证 / MAB 回退 / open-port / 传统协议、身份源与目录 TLS / 本地账号 /
  默认账号 / 管理门户 MFA、RADIUS TLS / 共享密钥 / accounting / 来源限制 / 管理面暴露 /
  EAP 证书 / 临期 / 代理 / 日志 / MAB 密钥复用 / TACACS+ 密钥、动态 VLAN / ACL / 默认拒绝 /
  CoA / CoA 保护 / 访客 / IoT / OT 分段 / 最小权限 / 通配策略 / 策略管理、设备画像 / MAB
  未知设备 / MAB 口令复用 / MAC 作口令 / 无头设备 / 姿态评估 / BYOD / 访客生命周期 / 门户
  TLS / 门户开放 / 担保、失败监控 / 告警 / 管理审计 / 保留期 / 配置备份 / fail-open /
  绕过账号 / supplicant bypass。
- 输入结构见脚本 docstring；缺失核心字段按 `NAC-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合端口 / SSID 实际生效配置、策略作用域与业务需要人工
  确认；单元测试 `tests/test_check_nac_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  NAC 部署、RADIUS 基础设施或接入交换机上实跑**。

## References

- [`references/network-access-control-review-checklist.md`](references/network-access-control-review-checklist.md)
  — `NAC-1..NAC-52`：范围与身份源、802.1X 与 EAP、RADIUS / TACACS+、授权 / 动态 VLAN /
  ACL / 分段、MAB / 画像 / 终端姿态、访客 / BYOD / 生命周期、回退 / 监控 / 变更 / 输出。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-53 Rev. 5（IA-2、IA-3、IA-5、AC-17、AC-18 等控制）: <https://csrc.nist.gov/pubs/sp/800/53/r5/upd1/final>
- IEEE 802.1X（基于端口的网络接入控制）: <https://1.ieee802.org/security/802-1x/>
- Cisco Identity Services Engine 文档: <https://www.cisco.com/c/en/us/support/security/identity-services-engine/series.html>
- FreeRADIUS 文档: <https://freeradius.org/documentation/>

## 维护信息

- 可执行层：`scripts/check_nac_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_nac_posture.py` 在仓库夹具上离线实跑通过，**未在真实 NAC 部署、
  RADIUS 基础设施或接入交换机上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`network-device-config-review` 侧重设备配置基线、
  `wireless-security-review` 侧重 Wi-Fi / BLE 加密、`network-internal-review` 侧重分区与
  可达性，802.1X / EAP / RADIUS / 准入授权与访客闭环缺少专门落点）；概念对照
  NIST SP 800-53、IEEE 802.1X 与 Cisco ISE / FreeRADIUS 官方文档。未复制任何上游正文、
  payload 或脚本。
