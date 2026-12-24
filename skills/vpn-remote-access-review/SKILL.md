---
name: vpn-remote-access-review
description: >
  Read-only, evidence-first review of VPN and remote-access gateway security posture from local
  exports: internet exposure of admin and management interfaces, admin MFA and source restriction,
  portal HTTPS and TLS floor, certificate validity, IKEv1 / aggressive mode / PSK / weak crypto /
  weak DH groups, IPsec PFS and over-wide traffic selectors, legacy PPTP and L2TP without IPsec,
  split tunneling, client isolation, device posture checks, per-user ACLs, session and concurrency
  limits, MFA, password-only and local or default accounts, lockout and password policy,
  certificate revocation, firmware end-of-life and known-vulnerable builds, client auto-update,
  and authentication / admin / session audit logging. Use for authorized reviews of VPN gateways
  you own. Parses local exports only; never connects to a gateway, authenticates, enumerates users
  or changes configuration.
---

# VPN 与远程接入网关安全姿态评审（VPN / remote access posture review）

对自有或已获书面授权的 VPN 网关与远程接入服务做一次**只读、证据优先**的姿态评审：从设备
配置导出、管理控制台只读清单、客户端配置与运维记录中，核对暴露面、认证强度、加密参数、
客户端隔离、会话控制与补丁状态。产出：网关清单、证据快照、姿态矩阵、风险优先级与可验证的
修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 IPsec / IKEv2、SSL VPN、WireGuard、OpenVPN 及同类远程接入
网关（自建或云托管）；脚本只解析本地 JSON / JSONL 导出，不连接网关、不发起 IKE 或 TLS
握手、不猜测口令、不修改配置。

## 与相邻 skill 的分工

- `network-service-review`：通用网络服务暴露与配置强度（SSH / RDP / 数据库等）；本 skill
  只看 VPN / 远程接入网关的隧道参数、客户端隔离与账号策略。
- `network-device-config-review`：路由器 / 交换机 / 防火墙的设备配置基线（SNMP、AAA、路由认证、
  二层防护）；本 skill 不重复设备基线，只评 VPN 角色本身。
- `cloud-network-review`：云 VPC / VNet、安全组与公网负载均衡暴露；本 skill 评 VPN 网关
  内部配置，不评云网络拓扑。
- `identity-sso-review`：企业 SSO / IdP 联邦与 MFA 策略；本 skill 只把 VPN 是否接入 SSO /
  MFA 作为认证姿态项。
- `crypto-tls-review`：TLS 与证书通用方法论；本 skill 只评 VPN 门户 / 管理面的 TLS 下限与
  证书状态。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的网关、租户与客户端；记录产品 / 版本、环境、导出
  时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：只读取配置导出、管理只读 API 导出、客户端配置文件（脱敏）与资产清单。
- **不主动探测**：不连接网关、不发起 IKE / IPsec / TLS 握手、不做 IKE 指纹或用户枚举、不做
  口令猜测或喷洒、不尝试默认凭据、不重放会话、不测试 split tunnel 或 DNS 泄露。
- **不执行写操作**：不新增 / 删除用户、不修改隧道策略、路由、ACL、证书或会话限制；修复建议
  交授权方实施。
- **最小化敏感数据**：导出与报告不写 PSK、口令、私钥、客户端证书、会话票据或用户 PII；
  使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能继承自模板、默认值或厂商基线；未导出的网关 / 客户端按
  `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 IKE 破解、PSK 抓取、默认
  口令尝试或隧道绕过步骤。

## Workflow

1. **范围与网关清单**
   - 列出网关产品 / 版本 / 补丁级别、部署形态（硬件 / 虚拟 / 云托管）、环境、管理地址、
     公网入口、客户端类型与用户规模。
   - 记录导出源（配置导出、管理 API、资产库）、哈希与导出时间（UTC）；未覆盖的网关单列
     `UNVERIFIED`。

2. **暴露面与管理面**
   - 管理界面、API、SSH、调试端口不对公网开放；管理来源限制在跳板 / 管理网段。
   - 管理账号强制 MFA；门户仅 HTTPS，TLS 下限 ≥ 1.2；证书由受信 CA 签发且未临近到期。

3. **隧道协议与密码学**
   - 仅启用 IKEv2；禁用 IKEv1、aggressive mode 与 PPTP；L2TP 必须配合 IPsec。
   - 优先证书认证，PSK 仅限确有必要的站点间隧道且非默认值、可轮换；禁用 DES / 3DES / RC4 /
     MD5 / SHA1；DH group ≥ 14；IPsec 启用 PFS；流量选择器最小化到需要的子网。

4. **客户端与访问控制**
   - 默认全隧道、关闭 split tunneling（或明确受控）；启用客户端隔离与 DNS 泄露防护。
   - 按用户 / 组最小权限 ACL；会话超时与并发会话上限；设备姿态检查；Always-On 与自动更新。

5. **认证与账号**
   - 强制 MFA，禁用仅口令登录；禁用本地账号与默认 / 共享账号；接入 SSO；登录失败锁定；
     强口令策略；校验证书吊销（CRL / OCSP）。

6. **补丁、客户端与审计**
   - 固件不在 EOL、无已知脆弱构建、补丁在 SLA 内；客户端自动更新且不在 EOL。
   - 认证、管理操作、会话与日志外发全部启用；日志不含口令或令牌。

7. **输出与交接**
   - 生成网关 × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、网关别名或管理控制台记录。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `VPN-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、网关数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/vpn-remote-access-review/scripts/check_vpn_posture.py --input ./exports/vpn-gateways.json
python skills/vpn-remote-access-review/scripts/check_vpn_posture.py --input ./exports --json --fail-on high
python skills/vpn-remote-access-review/scripts/check_vpn_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 46 条规则覆盖管理面暴露 / MFA / 来源限制、门户明文 / 弱 TLS / 证书、IKEv1 / aggressive
  mode / PSK / 弱算法 / 弱 DH、IPsec PFS / 宽流量选择器、PPTP / L2TP / SSL VPN 弱 TLS、split
  tunnel / 客户端隔离 / 设备姿态 / 每用户 ACL / 会话与并发上限 / DNS 泄露 / Always-On、MFA /
  本地与默认账号 / 锁定 / 口令策略 / 证书吊销 / SSO、固件 EOL / 陈旧 / 脆弱构建 / 客户端更新与
  EOL、认证 / 管理 / 会话 / 外发日志与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `VPN-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合网关实际配置、客户端策略与业务上下文人工确认；单元测试
  `tests/test_check_vpn_posture.py` 在仓库夹具上离线实跑通过，**未在真实 VPN 网关上实跑**。

## References

- [`references/vpn-remote-access-review-checklist.md`](references/vpn-remote-access-review-checklist.md) —
  `VPN-1..VPN-50`：范围与网关清单、暴露面与管理面、隧道协议与密码学、客户端与访问控制、
  认证与账号、补丁 / 客户端 / 审计、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-77 Rev. 1（Guide to IPsec VPNs）: <https://csrc.nist.gov/pubs/sp/800/77/r1/final>
- NIST SP 800-113（Guide to SSL VPNs）: <https://csrc.nist.gov/pubs/sp/800/113/final>
- CISA VPN 安全公告与 NSA VPN 加固指南（以官方页面为准）: <https://www.cisa.gov/>
- IKEv2 协议（RFC 7296）: <https://www.rfc-editor.org/rfc/rfc7296>

## 维护信息

- 可执行层：`scripts/check_vpn_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_vpn_posture.py` 在仓库夹具上离线实跑通过，**未在真实 VPN 网关上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`network-service-review` 侧重通用服务暴露、`crypto-tls-review`
  侧重通用 TLS，VPN 隧道参数与远程接入账号策略没有专门落点）；概念对照 NIST SP 800-77 /
  800-113 与 RFC 7296。未复制任何上游正文、payload 或脚本。
