---
name: network-service-review
description: >
  Methodology for reviewing network-exposed services inside an authorised scope: build a service inventory,
  decide which ports and protocols should be reachable, and review configuration and authentication of
  common services (SSH, RDP, SMB, DNS, SMTP, databases, VPN gateways, management planes). Configuration
  and exposure review comes first; validation is limited to agreed non-destructive checks from a canary
  host. Not a scanner wrapper (discovery belongs to bbot-recon) and not for internal segmentation design
  (use network-internal-review).
---

# 网络服务暴露评审

对授权范围内的网络服务做一次**以暴露合理性和配置强度为核心**的评审：哪些端口不该暴露、哪些认证太弱、哪些版本或配置有已知风险、哪些服务缺少必要的边界控制。
产出：服务清单、暴露与配置结论、带证据的发现、修复建议与复核方式。本 skill 与 Suncrow 无关；不提供扫描器、爆破或利用脚本。

## 与相邻 skill 的分工

- `bbot-recon`、`scopesentry`：负责发现与扫描；本 skill 消费它们的输出或团队提供的服务清单，不重复实现发现。
- `network-internal-review`：内网分区与东西向可达性；本 skill 关注**单个服务**本身的暴露与配置。
- `crypto-tls-review`：TLS 配置与证书细节；本 skill 只把「是否强制 TLS、协议版本」作为服务检查项，深入评审交给它。
- `web-authz-review` / `api-security`：Web 与接口的认证授权测试；本 skill 只审服务层配置与暴露面。

## 授权与安全边界

- **需要**：授权书 / 范围（域名、IP、CIDR、端口范围）、允许的测试类型（只读探测 / 配置导出 / 登录验证）、速率与时间窗、禁止动作（拒绝服务、密码喷洒、利用尝试）、联系人。
- 只做**非破坏性**验证：配置导出、banner / 版本读取、经批准的单次连接检查；不进行口令爆破、拒绝服务、漏洞利用或绕过认证。
- 版本信息只作为线索：是否受某公告影响，需要对照厂商公告与配置，不能仅凭 banner 下结论。
- 不把内部 IP、真实主机名、凭据写进公开报告；需要时脱敏。

## Workflow

1. **范围与规则确认**
   - 固定允许的 CIDR / 端口 / 速率 / 时间窗；记录禁止动作与停止条件。
   - 准备一个授权范围内的 canary 主机作为验证源，所有主动检查从它发起并记录时间。

2. **服务清单**
   - 汇总来源：`bbot-recon` / ScopeSentry / 云导出 / 团队资产台账 / 手工记录。
   - 每个服务一行：主机、端口、协议、服务类型、版本（若可得）、归属系统与负责人、业务必要性、允许的暴露范围（公网 / VPN / 内网）、认证方式。
   - 标记「未知归属」「无负责人」「疑似影子 IT」的条目，作为独立风险。

3. **暴露合理性**
   - 期望暴露 vs 实际暴露；管理协议（SSH、RDP、WinRM、数据库管理口、Kubernetes API、监控面板）是否对公网开放。
   - 遗留或高风险协议：Telnet、明文 FTP / HTTP、SMB（445）、NetBIOS、未加密数据库端口、远程桌面直达。
   - 是否可通过 VPN / 跳板机 / 零信任网关替代公网暴露；是否限制来源 IP。
   - 同时检查 IPv6 暴露面，不要只看 IPv4。

4. **配置与认证评审**（逐类检查项见 [`references/service-review-checklist.md`](references/service-review-checklist.md)）
   - 配置来源：团队提供的服务配置、云安全组 / 防火墙导出、或授权下的只读配置读取。
   - 认证：是否匿名可用、是否支持强认证（密钥 / MFA / 证书）、是否共享账号、默认账号是否存在（只记录配置事实或经批准下的单次验证）。
   - 传输与协议：是否强制 TLS、最低协议版本、证书有效性（细节引用 `crypto-tls-review`）。
   - 访问控制：来源白名单、网络 ACL、管理面是否独立；日志是否开启并集中。
   - 补丁状态：版本与厂商公告对照；只在有官方公告出处时写 CVE，否则写「需核对厂商公告」。

5. **验证与记录**
   - 每条结论记录：时间、源主机、目标、端口、方法（配置 / 单次连接）、观察结果、是否可重复。
   - 没有配置证据时，最多写「暴露事实已确认 + 配置/认证假设（待验证）」，不要直接下「存在弱认证」结论。

6. **判定与交接**
   - 定级依据：暴露范围 × 数据 / 系统敏感度 × 认证强度 × 已证明的前置条件。
   - 修复建议：关闭不必要端口、限制来源、迁移到 VPN / 跳板机、启用强认证与 MFA、强制 TLS、最小化服务版本与暴露主机。
   - 修复后从同一 canary 主机复核；未关闭项记录残余风险。

## Evidence and Uncertainty

- 证据引用：配置片段、云安全组 / 防火墙导出、服务清单导出、经批准的连接记录（来源、目标、端口、时间、响应摘要）、厂商公告链接。
- 区分 `已确认（证据: …）`（配置或连接结果证实）与 `假设（待验证）`（依据版本号推断）；无法检查写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不凭 banner 编造补丁状态或 CVE 编号；不把「端口开放」直接写成「可被攻破」。
- 不编造主机名、端口响应、证书信息或日志。

## Verification

- [ ] 授权范围、允许动作、速率、时间窗、canary 源主机已记录；未执行禁止动作。
- [ ] 服务清单含归属、业务必要性、期望暴露与实际暴露，未知项已标出。
- [ ] 管理协议、遗留协议、数据库端口、IPv6 暴露都已检查。
- [ ] 每条发现区分「暴露已确认」与「配置 / 认证已确认」；版本结论附厂商公告出处。
- [ ] 严重度依据暴露范围与敏感度；修复建议具体到端口、来源限制或认证方式。
- [ ] 报告不含凭据、未脱敏内部拓扑或客户数据。

## 可执行检查（离线脚本）

[`scripts/check_service_exposure.py`](scripts/check_service_exposure.py) 是本 skill 自带的只读、离线检查脚本：解析本地 Docker Compose / Kubernetes Service YAML 与 `ss -lnt` 文本，不连接端口、不修改防火墙（YAML 需要 PyYAML）。

```bash
python skills/network-service-review/scripts/check_service_exposure.py --path docker-compose.yml --path svc.yaml
python skills/network-service-review/scripts/check_service_exposure.py --path ./deploy --path listening.txt --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别文件。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合真实监听地址、上游 LB 与防火墙人工确认；单元测试 `tests/test_check_service_exposure.py` 在仓库夹具上离线实跑通过，**未在真实主机实跑**。

## References

- [`references/service-review-checklist.md`](references/service-review-checklist.md) — 常见服务类别（管理、远程访问、文件共享、DNS、邮件、数据库、VPN、中间件）的暴露预期、配置检查项与记录模板。

外部参考（概念映射，以官方最新版本为准）：

- NIST SP 800-123 Guide to General Server Security — <https://csrc.nist.gov/pubs/sp/800/123/final>
- CIS Benchmarks — <https://www.cisecurity.org/cis-benchmarks>
- OWASP Transport Layer Security Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Transport_Layer_Security_Cheat_Sheet.html>
- CISA Known Exploited Vulnerabilities Catalog — <https://www.cisa.gov/known-exploited-vulnerabilities-catalog>

## 维护信息

- 可执行层：`scripts/check_service_exposure.py` 自研离线只读脚本；单元测试 `tests/test_check_service_exposure.py` 在仓库夹具上实跑通过，**未在真实主机实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
