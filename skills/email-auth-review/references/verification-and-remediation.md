# 邮件域认证：采集、证据与修复（verification and remediation）

配合 `SKILL.md` 与 [`email-auth-checklist.md`](email-auth-checklist.md) 使用。全部流程只做**只读 DNS 查询**：
不发送测试邮件、不伪造发件人、不探测邮箱、不做 SMTP 枚举或钓鱼演练。

## 1. 只读采集协议

### 1.1 常用查询（按环境已有工具选择，记录实际使用的工具）

```text
# 任一 DNS 查询工具均可；示例为通用命令形态
dig +short TXT example.com
dig +short TXT _dmarc.example.com
dig +short TXT <selector>._domainkey.example.com
dig +short TXT _mta-sts.example.com
dig +short TXT _smtp._tls.example.com

nslookup -type=TXT example.com

Resolve-DnsName -Name example.com -Type TXT
Resolve-DnsName -Name _dmarc.example.com -Type TXT
```

- 未安装的工具不要写进报告；用环境里实际可用的查询方式即可（DNS 解析库 / 平台 API / 系统工具）。
- 需要区分「权威记录」与「递归缓存」时，记录解析器名称；在授权范围内可直接查询权威 NS。
- 记录查询时间（UTC）与 TTL；改变记录后要等 TTL 再复核，避免把缓存差异当结论。
- 每个域名只做少量查询，不高频轮询、不做放大。

### 1.2 原始记录保存

每个查询保存一条结构化记录：

| 字段 | 说明 |
|:---|:---|
| `domain` | 被查询的域（不含邮箱地址） |
| `qname` | 实际查询名，如 `_dmarc.example.com` |
| `qtype` | `TXT` / `MX` / `CNAME` / `NS` 等 |
| `resolver` | 解析器或权威 NS（如 `system` / `public-resolver`） |
| `ttl` | 返回的 TTL（若工具显示） |
| `utc_time` | 查询时间（UTC，ISO 8601） |
| `raw` | 原始记录值；多字符串分段先拼接；不手工改写 |
| `status` | 成功 / 无记录 / 超时 / 被拒绝 |

多条 SPF 记录、DKIM CNAME 链、DMARC 多记录都逐条保留，不要只留「看起来正确」的那一条。

## 2. 证据与不确定性

- `已确认（证据: qname + qtype + 原始值 + resolver + UTC 时间）`：DNS 里确实存在 / 不存在该记录。
- `假设（待验证）`：从 selector 命名、供应商常见配置或部署习惯推断的用途 / 来源，尚未由文档或样本邮件确认。
- `UNVERIFIED`：未找到 selector、查询超时、或无法判断记录是否仍在使用。
- `UNABLE TO CITE`：想写但没有来源；不要补造。
- 区分三种状态并分别记录：**记录不存在**、**记录无效**（多条 / 语法错误 / permerror）、**selector 未找到**。
- 不把 DNS 配置推断写成「已发送邮件验证」；本 skill 全程不发送邮件。

## 3. 优先级口径（建议）

| 观察 | 典型影响 | 建议优先级 | 说明 |
|:---|:---|:---|:---|
| 无有效 SPF、无有效 DMARC，且无对齐的 DKIM | 外部可直接伪造 From 域 | 高 | 结合是否存在已知发信需求 |
| DMARC 仅 `p=none` / 无强制，且缺少对齐机制 | 伪造邮件仍可送达 | 高 | 处于观察期则注明阶段与计划 |
| DMARC `quarantine` / `reject` 但 `pct<100` 或子域未覆盖 | 部分绕过 | 中 | 记录未覆盖子域与比例 |
| SPF 超过查询上限 / `permerror` / 多条 | 认证失败、可能影响投递与被伪造 | 中 | 记录展开依据与计数 |
| SPF `~all` 或 `?all` 仍未收紧 | 软失败可被利用 | 中 / 低 | 盘点完发送源后收紧 |
| DKIM 1024-bit、`t=y`、失效 selector 未撤销 | 签名强度 / 卫生问题 | 低 / 中 | 记录 selector 与依据 |
| 未使用 include、缺失 MTA-STS / TLS-RPT、DNSSEC 缺失 | 卫生 / 纵深 | 低 / 提示 | 不单独作为高危 |
| 仅「未找到 DKIM selector」 | 不能下结论 | 信息 / UNVERIFIED | 先确认 selector 来源 |

上下文很重要：迁移期的 `p=none`、营销子域、第三方代发可能是已知且合理的状态，报告里应标注业务阶段，
不要机械地把每条观察都定为高危。

## 4. 分阶段修复路线（playbook）

### 4.1 SPF

1. 先完成发信源盘点（EM-SCOPE），确认每个合法发信源都被覆盖。
2. 保持恰好一条 SPF 记录；清理失效 / 不再使用的 `include`。
3. 控制 DNS 查询次数：合并可合并的 include、去除冗余机制；注意 `include` 内部查询也计数。
4. 在确认所有合法发送源后，把 `~all` 收紧为 `-all`；`?all` / `+all` 不应长期存在。
5. 每条变更记录「记录名 + 当前值 → 目标值（原则）」，变更后按 TTL 复核。

### 4.2 DKIM

1. 按发信源区分 selector，避免跨域 / 跨供应商复用同一私钥。
2. 在收件方兼容性允许时使用 2048-bit；记录当前强度与判定依据。
3. 轮换时先发布新 selector 并行签名，再停用旧 selector 并把 `p=` 置空（撤销）。
4. 确认 `d=` 与 From 域对齐；第三方代发若不对齐，使用受控子域或委托域方案。
5. 私钥存放与访问控制属于 `crypto-secrets-review` 的范围，可交叉引用。

### 4.3 DMARC

1. **观察**：`p=none` + 自有报告地址 `rua`，收集并分析对齐失败来源；如报告地址在外部域，确认对方已发布授权记录。
2. **收紧部分流量**：在确认影响可控后，从 `quarantine` 开始，必要时用 `pct` 逐步放量。
3. **强制**：最终 `p=reject`、`pct=100`；按业务选择 `adkim` / `aspf`（默认 relaxed，strict 需先验证兼容性）。
4. **子域**：通过 `sp` 或子域 `_dmarc` 记录覆盖未发信子域；独立业务子域单独评估。
5. **清理**：失效供应商、未使用 include、旧 selector 一并清理；每阶段保留查询快照。

### 4.4 相关控制（按需）

- MTA-STS：在确认 MX 列表稳定后发布策略与 `_mta-sts` 记录，并按策略 ID 管理更新。
- TLS-RPT：指定自有报告地址；与 MTA-STS 联动观测。
- DANE / TLSA：仅在已部署 DNSSEC 且收件生态支持时评估；否则在报告中说明前提。
- DNSSEC：作为域名整体安全上下文记录，不单独当作邮件认证缺口。

## 5. 回归与复核

变更后用同一组查询名与解析器重新采集，至少等待记录的 TTL；对比前后快照：

| 项目 | 变更前 | 变更后 | 复核时间（UTC） | 解析器 | 结论 |
|:---|:---|:---|:---|:---|:---|
| SPF `all` 限定符 | `~all` | `-all` | | | 待复核 |
| DMARC `p` | `none` | `quarantine` | | | 待复核 |
| DKIM selector 列表 | `s1` | `s1`（撤销）+ `s2` | | | 待复核 |
| 子域覆盖 | 未覆盖 | `sp=reject` | | | 待复核 |

复核时注意：权威记录与递归缓存可能短时不一致；以 TTL 后多解析器一致的观察为准，并保留原始输出。

## 6. 报告模板

```text
评审对象：<授权域名清单>
时间：<UTC 起止>    解析器：<使用的解析器 / 权威 NS>
授权依据：<操作员说明>

1. 记录快照（每域一行：qname / qtype / raw / TTL / UTC）
2. 姿态矩阵（SPF / DKIM / DMARC / 对齐 / 子域 / 相关控制）
3. 缺口与优先级（每条附证据与「已确认 / 假设 / UNVERIFIED」）
4. 分阶段修复建议（阶段 → 目标记录 → 验证方式）
5. 范围与限制（只读 DNS 姿态，不含邮件网关 / 账号安全 / 投递测试）
```

报告里只保留域名级公开记录与脱敏样本字段；不写个人邮箱、内部拓扑或未授权域名。
