# 邮件域认证检查表（SPF / DKIM / DMARC posture checklist）

配合 `SKILL.md` 使用。所有判定都基于**只读 DNS 查询**：记录查询名、类型、原始值、解析器、TTL 与 UTC 时间，
不发送邮件、不伪造发件人、不探测邮箱。RFC 只作概念映射，字段定义以官方最新文本为准。

## 1. 范围与发信源清单（EM-SCOPE）

| ID | 检查项 | 记录内容 |
|:---|:---|:---|
| EM-SCOPE1 | 根域与主要子域 | 业务域、地区 / 品牌子域、租户子域 |
| EM-SCOPE2 | From 域 | 实际出现在发件人地址中的域 |
| EM-SCOPE3 | 退信域（Return-Path / MAIL FROM） | 与 From 域相同还是独立子域 / 第三方域 |
| EM-SCOPE4 | 第三方发信源 | 已知供应商、事务邮件 / 营销平台，标注「已知 / 推测 / 未知」 |
| EM-SCOPE5 | 停用 / 停放域 | 不发送邮件但存在 MX / A 记录的域 |
| EM-SCOPE6 | 授权样本邮件头 | 仅使用已授权、已脱敏的样本（Authentication-Results、DKIM-Signature、Return-Path） |

建议模板：

| 域名 | 角色 | 是否发信 | 已知发信源 | 优先级 | 证据 / 备注 |
|:---|:---|:---|:---|:---|:---|
| `example.com` | 根域 / From | 是 | 自建 MTA + 供应商 A | 高 | 由运营提供 |

## 2. SPF 检查（EM-SPF）

查询 `TXT <domain>`，收集所有以 `v=spf1` 开头的记录；DNS 返回可能分段，需先拼接再评估。

| ID | 检查项 | 安全基线 | 观察 / 证据 |
|:---|:---|:---|:---|
| EM-SPF1 | 记录数量 | 恰好一条；多条会产生 permerror，等同无有效 SPF | 列出全部 SPF 记录原文 |
| EM-SPF2 | 版本与语法 | 以 `v=spf1` 开始，机制 / 修饰符语法有效 | 原文 + 校验方式 |
| EM-SPF3 | `all` 限定符 | 盘点完发送源后用 `-all`；`~all` 过渡；`?all` / `+all` 过宽 | 记录当前限定符 |
| EM-SPF4 | 查询次数 | DNS-querying 机制（include / a / mx / ptr / exists / redirect）合计 ≤ 10；void lookup 尽量 ≤ 2 | 展开 include 链并计数，记录展开依据 |
| EM-SPF5 | 发送源完整性 | 所有合法发信源被覆盖；失效或不再使用的 include 标出 | 对照 EM-SCOPE |
| EM-SPF6 | TXT 字符串长度 | 单个字符串 ≤ 255 字节；整条记录长度受实现限制 | 记录值与原长度 |
| EM-SPF7 | 修饰符 | `redirect` 与 `all` 的交互；`exp` 是否被滥用 | 原文 |
| EM-SPF8 | 宏与变量 | 未使用（或已评估风险） | 静态检查 |
| EM-SPF9 | `include` 目标状态 | 目标域存在且本身是有效 SPF；避免链式膨胀 | 逐层查询结果 |

> 计数口径：一次 DNS 查询即计 1；`include` 内部的查询也计入总数，嵌套 `include` 会累加。
> 记录原文照抄，不要手工「修正」后再引用。

## 3. DKIM 检查（EM-DKIM）

selector 来源：授权样本邮件的 `DKIM-Signature` 头（`s=`、`d=`）、供应商文档、操作员提供的清单。
**未找到 selector 只写 `UNVERIFIED`，不要写「没有 DKIM」。**

查询：`TXT <selector>._domainkey.<domain>`（可能是 CNAME，需跟随并记录）。

| ID | 检查项 | 安全基线 | 观察 / 证据 |
|:---|:---|:---|:---|
| EM-DKIM1 | selector 是否存在 | 实际使用的 selector 有可解析的 TXT | 查询名与结果 |
| EM-DKIM2 | 记录语法 | `v=DKIM1`（如出现）、`k=`、`p=` 等标签有效 | 原文 |
| EM-DKIM3 | 公钥强度 | 建议 ≥ 2048-bit（受收件方兼容性约束时说明）；记录基础长度与测算方式 | `p=` 长度 / 解码后长度 |
| EM-DKIM4 | 撤销状态 | `p=` 为空表示已撤销；撤销的 selector 不应再被签名 | 原文 |
| EM-DKIM5 | 测试模式 | `t=y` 属测试，不应长期用于生产 | 原文 |
| EM-DKIM6 | 密钥复用 | 同一 `p=` 跨多个域 / 多个供应商复用要标注 | 对比 `p=` 摘要（可只存哈希） |
| EM-DKIM7 | 轮换 | 是否存在并行 selector、旧 selector 是否撤销；轮换周期无法从 DNS 判定时写 `UNVERIFIED` | 记录可见的 selector 列表与来源 |
| EM-DKIM8 | CNAME 委托 | 是否委托给第三方 DNS；记录最终目标名 | CNAME 链 |
| EM-DKIM9 | 签名域对齐 | `d=` 与 From 域是否对齐（见 EM-ALIGN） | 授权样本邮件头 |

## 4. DMARC 检查（EM-DMARC）

查询 `TXT _dmarc.<domain>`；多条 DMARC 记录或语法无效时按「无有效策略」记录，不要挑一条有利的来评估。

| ID | 检查项 | 安全基线 | 观察 / 证据 |
|:---|:---|:---|:---|
| EM-DMARC1 | 记录存在且有效 | 恰好一条有效记录，`v=DMARC1` 位于标签起始 | 原文 |
| EM-DMARC2 | 策略 `p` | 最终目标 `reject`；过渡期可 `quarantine` / `none` 并注明阶段 | `p` 值 |
| EM-DMARC3 | 子域策略 `sp` | 未单独发信的子域应被组织域策略覆盖（如 `sp=reject`）或单独发布 `_dmarc.<sub>` | 根域 + 子域查询 |
| EM-DMARC4 | `pct` | 最终 100；过渡期记录当前百分比与计划 | `pct` 值 |
| EM-DMARC5 | 对齐 `adkim` / `aspf` | 与发信源实际配置匹配；默认 relaxed，需明确 strict 时自行确认兼容 | 标签值 |
| EM-DMARC6 | 报告地址 `rua` / `ruf` | 指向自有地址；指向外部域时，对方域应发布授权记录（只查存在性，不发送报告） | 目标域与授权记录查询结果 |
| EM-DMARC7 | 其它标签 | `fo`、`ri` 等是否合理；异常值标注 | 原文 |
| EM-DMARC8 | 子域覆盖 | 对每个实际存在的子域检查 `_dmarc.<sub>` 与 `sp` 的继承关系 | 子域查询结果 |
| EM-DMARC9 | 组织域判定 | 依据公共后缀列表（PSL）确定组织域，避免把 `co.uk` 类后缀误判 | 说明所用依据 |

对齐说明：

- **SPF 对齐**：From 域与 `MAIL FROM`（Return-Path）域相同（strict）或属于同一组织域（relaxed）。
- **DKIM 对齐**：From 域与 `d=` 域相同（strict）或属于同一组织域（relaxed）。
- DMARC 通过要求至少一个机制**对齐且认证通过**；仅有 DKIM 通过但 `d=` 不对齐，不等于 DMARC 通过。

## 5. 对齐与发信源核对（EM-ALIGN）

| ID | 检查项 | 期望 | 证据 |
|:---|:---|:---|:---|
| EM-ALIGN1 | 自建 MTA 发信 | SPF 列出来源 IP / 机制；DKIM `d=` 与 From 对齐 | 授权样本邮件头 + DNS |
| EM-ALIGN2 | 第三方代发 | SPF include 对应供应商；DKIM `d=` 对齐，或改用受控子域 / 委托域 | 供应商文档 + 样本头 |
| EM-ALIGN3 | 营销 / 通知子域 | 有独立策略或被根域覆盖；不会因不对齐而绕过 DMARC | `_dmarc.<sub>` 与 `sp` |
| EM-ALIGN4 | 不用的机制 | 未使用的 include、撤销的 selector、遗留供应商记录已清理 | 与 EM-SCOPE 对照 |
| EM-ALIGN5 | 归因边界 | 「供应商推断」标注为假设，不写成已确认 | 证据列 |

## 6. 相关控制（按需，EM-REL）

| ID | 控制 | 查询 / 检查 | 备注 |
|:---|:---|:---|:---|
| EM-REL1 | MTA-STS | `_mta-sts.<domain>` TXT（`v=STSv1`、`id`）与 `https://mta-sts.<domain>/.well-known/mta-sts.txt`（`mode`、`mx`、`max_age`） | 只记录存在与基本有效性 |
| EM-REL2 | TLS-RPT | `_smtp._tls.<domain>` TXT（`v=TLSRPTv1; rua=mailto:…`） | 记录报告地址归属 |
| EM-REL3 | DANE / TLSA | `_25._tcp.<mx-host>` TLSA 记录；需 DNSSEC | 未部署 DNSSEC 时说明前提 |
| EM-REL4 | BIMI | `default._bimi.<domain>` TXT | 可选；不展开品牌证书流程 |
| EM-REL5 | DNSSEC | 域及关键子域的 DS / DNSKEY 状态 | 作为上下文，不单独作为漏洞 |
| EM-REL6 | MX 暴露面 | MX 主机、null MX、停放域 | 仅记录与邮件认证相关部分 |

## 7. 失效模式与误报陷阱（EM-FP）

- **缓存与传播**：不同解析器结果不一致可能只是 TTL 未过；记录解析器、TTL 与查询时间，必要时按 TTL 等待复测。
- **TXT 分段**：SPF / DKIM 记录可能被 DNS 分成多个字符串返回，先拼接再判断，不要只看第一段。
- **`p=none` 不等于没有 DMARC**：它是观察阶段；报告应写「策略未强制」，并注明是否处于迁移期。
- **SPF 查询超限**：展开 include 后可能超过 10 次查询，导致 permerror；这是可投递性与策略失效问题，不写成「没有 SPF」。
- **DKIM 通过 ≠ DMARC 通过**：`d=` 与 From 域不对齐时，DKIM 单独通过也不能让 DMARC 通过。
- **selector 未知**：没找到 selector 可能只是命名未知或使用第三方委托；写 `UNVERIFIED`，不要断言缺失。
- **外部报告地址**：`rua` 指向外部域时，需要目标域发布授权记录；仅查存在性，不主动发送报告验证。
- **组织域边界**：`a.example.co.uk` 与 `b.example.co.uk` 是否同组织域取决于 PSL，不能想当然。
- **子域继承**：未发布 `_dmarc.<sub>` 的子域继承组织域策略（含 `sp`）；不要只看 `_dmarc.<root>` 的 `p`。
- **停放 / 不发送邮件的域**：可能没有 SPF / DKIM 属正常；重点是 DMARC 是否阻止伪造。
- **工具输出差异**：不同 DNS 工具对 TXT 引号、拼接、转义的展示不同；以原始记录拼接后的值为准。

## 8. 姿态矩阵模板

| 域名 | SPF 状态 | DKIM 状态 | DMARC 策略 | 对齐 | 子域覆盖 | 关键缺口 | 优先级 | 证据时间 / 解析器 |
|:---|:---|:---|:---|:---|:---|:---|:---|:---|
| `example.com` | 1 条，`~all`，8/10 lookups | 2048-bit，1 个 selector | `p=none`，`pct=100` | relaxed 对齐 | 未覆盖 `mail.` | 未强制；子域可伪造 | 高 | UTC / resolver |
| `mail.example.com` | 无 | 未知 | 继承根域 `p=none` | — | 否 | 未强制 | 高 | UTC / resolver |
