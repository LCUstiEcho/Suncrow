---
name: email-auth-review
description: >
  Passive, evidence-first review of a mail-sending domain's email authentication posture from
  public DNS: SPF records and lookup limits, DKIM selectors and key hygiene, DMARC policy,
  alignment, reporting and subdomain coverage, plus related controls such as MTA-STS and TLS-RPT.
  Records each record value, resolver, TTL and timestamp, explains gaps and gives a prioritized
  remediation plan. Use when asked to assess SPF, DKIM, DMARC or email-spoofing posture for a
  domain you are authorized to review. Read-only DNS inspection only; no spoofing, test emails,
  phishing simulation or mailbox probing.
---

# 邮件域认证姿态评审（SPF / DKIM / DMARC posture review）

对自有或已获书面授权的域名做一次**只读**的邮件认证姿态评审：从公开 DNS 采集 SPF、DKIM、DMARC 及相关的
MTA-STS / TLS-RPT 等记录，核对对齐、子域覆盖与发信源一致性，给出带原始证据的缺口清单与分阶段修复建议。
产出：域名 / 发信源清单、记录快照（值、解析器、TTL、查询时间）、姿态矩阵、优先级建议、验证与回归方法。
本 skill 与 Suncrow 无关，可在任意环境使用；只做被动、只读的 DNS 查询，不发送任何邮件、不伪造发件人、
不探测邮箱、不做钓鱼或投递测试。

## 与相邻 skill 的分工

- `recon-asset-intake`：资产发现与导入（有哪些域名 / 子域、归一到资产库）。本 skill 对已知域名做邮件认证记录的
  姿态评审，不发现资产、不写资产库；评审结论可回填为资产属性。
- `web-injection-review`：邮件头 / CRLF 注入（INJ-HDR）是应用输入进入邮件头的注入问题；本 skill 只看域级
  DNS 认证记录，不评邮件模板、内容渲染或头注入。
- `crypto-tls-review`：TLS / 证书配置评审。MTA-STS / DANE 的传输层部分可交叉引用，但本 skill 只评邮件域策略记录与整体 posture。
- `crypto-secrets-review`：私钥 / 凭据管理的一般方法；DKIM 私钥存放与轮换的深度检查归它，本 skill
  只从公钥记录（`p=`、selector、撤销状态）判断姿态。
- `scopesentry` / `bbot-recon`：扫描平台与侦察工具层；本 skill 只定义 DNS 记录的只读评审与判定方法。
- Suncrow 环境：弱配置可作为 finding 交 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **授权范围**：只评审自有或已获书面授权的域名及其子域。被动 DNS 查询虽是只读的，也不要对无关第三方域名做
  系统性姿态评估、公开点名或形成报告。
- **只读、无投递**：只做公共 DNS 查询（TXT / MX / CNAME / NS 等）；不发送测试邮件，不伪造 From / Envelope-From，
  不注册相似域名，不探测邮箱是否存在，不做 SMTP 枚举、VRFY、开放中继或退信测试。
- **记录事实**：记录原始记录值、查询名、解析器（或权威 NS）、TTL、查询时间（UTC）；不编造 selector、记录值或发送方。
  找不到 selector / 记录时写 `UNVERIFIED`，不要猜测。
- **温和速率**：每个域名只做少量查询，不做高频轮询或 DNS 放大；需要确认传播时按 TTL 等待后再查。
- **数据保护**：报告只保留域名级公开记录；若引用授权样本邮件头，打码个人邮箱、地址、Message-ID 等不必要字段。

## Workflow

1. **范围与发信源清单**
   - 确认根域、重要子域、From 域、退信域（Return-Path / MAIL FROM）、营销或通知子域、停用 / 停放域。
   - 整理已知第三方发信服务（来自运营文档、授权样本邮件头、selector 命名等）；标注「已知 / 推测 / 未知」。
   - 给域名排序：核心业务发信域优先，其次子域与低频域。

2. **只读采集记录**（检查表见 [`references/email-auth-checklist.md`](references/email-auth-checklist.md)）
   - **SPF**：查询每个发信域的 TXT 记录，收集所有 `v=spf1` 记录；展开 include / redirect，统计 DNS 查询次数与
     void lookup；记录 `all` 限定符、机制与修饰符。
   - **DKIM**：确认实际使用的 selector（授权样本邮件头 / 供应商文档 / 操作员提供），查询
     `<selector>._domainkey.<domain>` 的 TXT（含 CNAME 委托），记录 `p=` 公钥长度、测试标志、是否撤销、是否跨域复用。
   - **DMARC**：查询 `_dmarc.<domain>`，记录 `p` / `sp` / `pct` / `adkim` / `aspf` / `rua` / `ruf` 等标签；
     检查子域是否被 `sp` 或组织域策略覆盖。
   - **对齐**：用授权样本邮件头或 DNS 记录核对 From 域与 SPF 的 MAIL FROM 域、DKIM 的 `d=` 域是否对齐
     （relaxed / strict）；第三方发信是否被覆盖。
   - **相关控制（按需）**：MTA-STS、TLS-RPT、DANE / TLSA、BIMI、DNSSEC 的存在与基本有效性；只记录姿态，
     不写产品部署教程。

3. **逐项判定有效性**
   - SPF：是否恰好一条；是否语法有效；`all` 限定符是否过宽；是否接近 / 超出 10 次查询上限；是否有失效或未使用的 include。
   - DKIM：selector 是否存在且可用；公钥长度与算法；是否处于测试模式（`t=y`）；是否有多个并行 selector 与撤销记录。
   - DMARC：是否有且仅有一条有效记录；策略是 none / quarantine / reject；`pct` 是否 100；`sp` 是否覆盖子域；
     对齐模式；报告地址是否自有 / 已授权（外部目的地记录是否存在）。
   - 一致性：至少一个机制能对 From 域对齐并通过；SPF 列表与 DKIM selector 是否还包含已下线供应商。

4. **记录证据与不确定性**
   - 每条记录写：查询名、类型、记录原文、解析器 / 权威 NS、TTL、UTC 时间、返回状态。
   - 把「记录原文」与「推断」分开：`已确认（证据: 查询输出 …）` 指 DNS 里确实存在该记录；`假设（待验证）`
     指从 selector 命名或部署习惯推断的供应商 / 用途；`UNVERIFIED` 指找不到 selector 或无法确认是否在用；
     `UNABLE TO CITE` 指想写但没有来源。
   - 不把「未查到 DKIM selector」写成「没有 DKIM」——selector 可能只是未知。

5. **姿态评估与优先级**
   - 按实际影响排序：可直接伪造发信（无 SPF 或无对齐的 DMARC）> DMARC `p=none` 未强制 > 子域未覆盖 / `pct<100` >
     可投递性风险（SPF 查询超限、permerror）> 卫生问题（`~all`、失效 include、1024-bit 密钥、缺失 MTA-STS）。
   - 结合业务阶段：迁移期的 `p=none`、营销子域、第三方代发可能是已知状态，报告里标注而不直接判高危。
   - 明确边界：这是 DNS 记录的认证姿态评审，不等于完整邮件安全（邮件网关、账号 MFA、内容安全、钓鱼演练不在范围内）。

6. **修复建议与回归**
   - 按「先盘点 → SPF / DKIM 对齐 → DMARC 观察 → 逐步强制 → 子域与清理」给出分阶段建议；
     记录每条建议对应的记录名与当前值。
   - 建议在变更完成后按 TTL 等待并重新查询，保留前后快照做对比；记录复核时间与解析器。
   - 不承诺具体时间表能适用于所有环境；给出可验证的阶段目标（例如先让所有发信源通过对齐，再提升 DMARC 策略）。

## Evidence and Uncertainty

- 每条结论附来源：`查询名 + 类型 + 原始记录值 + 解析器 + UTC 时间`，或授权样本邮件头字段 / 字段名。
- 严格区分：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造 selector、记录值、TTL 或供应商。
- 区分「记录不存在」「记录无效（permerror / 多条 / 语法错误）」「未找到 selector」三种状态，不要混写。
- 外部分类只引用官方 RFC 名称与链接，不编造工具输出。

## Verification

- [ ] 授权范围（域名集合、时间）已记录；没有发送邮件、伪造发件人或探测邮箱。
- [ ] 每个域名都有 SPF / DKIM / DMARC 的查询记录，含原始值、解析器、TTL 与 UTC 时间。
- [ ] SPF 记录数量、语法、`all`、include / lookup 限额已核对；DKIM selector 来源与公钥状态已记录。
- [ ] DMARC 记录有效性、`p` / `sp` / `pct` / 对齐 / 报告地址已核对；子域覆盖单独说明。
- [ ] 「已确认 / 假设 / UNVERIFIED」分级准确；未把「未找到 selector」写成「没有 DKIM」。
- [ ] 优先级结合了业务阶段与已知第三方发信；修复建议分阶段且可验证。
- [ ] 报告不含个人邮箱、内部拓扑或未脱敏样本邮件头；记录了复核方式。

## 可执行检查（离线脚本）

[`scripts/check_email_dns.py`](scripts/check_email_dns.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的 SPF / DKIM / DMARC JSON，不发送 DNS 查询、不修改记录。

```bash
python skills/email-auth-review/scripts/check_email_dns.py --records dns-export.json
python skills/email-auth-review/scripts/check_email_dns.py --records ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 16 条规则覆盖记录缺失、同一 owner 多条 SPF / DMARC、SPF `+all` / 查询超限 / `redirect` 与 `all` 冲突、DMARC 无效标签 / `p=none` / `pct<100` / `sp=none` / 缺 `rua`，以及 DKIM 空公钥与测试模式；`records` 中不同 owner 的 SPF / DMARC 不会误判为同域多条，nested TXT 字符串列表会按 RFC 方式拼接为分段记录。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合 DNS 实际应答与邮件流人工确认；单元测试 `tests/test_check_email_dns.py` 在仓库夹具上离线实跑通过，**未对真实域名实跑**。

## References

- [`references/email-auth-checklist.md`](references/email-auth-checklist.md) — SPF / DKIM / DMARC 记录字段、对齐、
  子域覆盖与相关传输控制的检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读查询与记录格式、
  证据与优先级口径、分阶段修复与回归模板。

外部文档（只作概念映射，以官方最新版本为准）：

- RFC 7208 — Sender Policy Framework (SPF) — <https://www.rfc-editor.org/rfc/rfc7208>
- RFC 6376 — DomainKeys Identified Mail (DKIM) Signatures — <https://www.rfc-editor.org/rfc/rfc6376>
- RFC 7489 — Domain-based Message Authentication, Reporting, and Conformance (DMARC) — <https://www.rfc-editor.org/rfc/rfc7489>
- RFC 8461 — SMTP MTA Strict Transport Security (MTA-STS) — <https://www.rfc-editor.org/rfc/rfc8461>
- RFC 8460 — SMTP TLS Reporting — <https://www.rfc-editor.org/rfc/rfc8460>

## 维护信息

- 可执行层：`scripts/check_email_dns.py` 自研离线只读脚本；单元测试 `tests/test_check_email_dns.py` 在仓库夹具上实跑通过，**未对真实域名实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部 RFC 只作概念映射并链接官方页面，未复制原文。
- 上游来源：选题方向参考 B `implementing-dmarc-dkim-spf-email-security`、`performing-dmarc-policy-enforcement-rollout`
  （`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit `87435c9`）。为
  `Inspired by ... reference only, no text copied`；正文与 references 均为自有措辞。A 无独立邮件域认证主题，C 无对应文件。
