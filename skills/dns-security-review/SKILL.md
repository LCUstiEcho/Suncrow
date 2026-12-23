---
name: dns-security-review
description: >
  Read-only, evidence-first review of DNS and domain security posture from local exports:
  registrar and delegation protections, authoritative nameserver redundancy, zone transfer
  and dynamic update restrictions, DNSSEC signing and chain of trust, resolver recursion,
  validation and rate limiting, CAA, dangling records and subdomain-takeover exposure, and
  split-horizon hygiene. Use when assessing zones, registrars or resolvers you are authorized
  to review. Parses local exports only; never attempts zone transfers, brute force, cache
  poisoning, DNS rebinding or any record change.
---

# DNS 与域名安全姿态评审（DNS security posture review）

对自有或已获书面授权的域名、区域与解析器做一次**只读、证据优先**的安全姿态评审：从注册商导出、
区域文件 / DNS 提供商导出、解析器配置与管理面元数据中核对委派、权威 DNS、DNSSEC、递归解析、
记录卫生与内外视图。产出：域名 / 区域 / 解析器清单、原始证据快照、姿态矩阵、风险优先级、
可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地导出，不发送 DNS 查询、不尝试区域传送、
不做字典爆破、不修改任何记录。

## 与相邻 skill 的分工

- `email-auth-review`：SPF / DKIM / DMARC / MTA-STS / TLS-RPT 的邮件域认证姿态归它；本 skill 只评
  DNS 基础设施本身（委派、DNSSEC、权威 / 递归、记录卫生），不重复做 DMARC 策略判定。
- `recon-asset-intake`：子域枚举与资产归一是侦察阶段；本 skill 在清单已有时评姿态，不做枚举与爆破。
- `network-service-review`：53 / 853 端口的暴露与服务面归它；本 skill 在已确认暴露后评 DNS 配置姿态，
  不重复做端口扫描。
- `network-internal-review`：内网分区与可达性归它；本 skill 只核对拆分解析内外视图与解析路径是否泄露。
- `crypto-tls-review`：DoT / DoH 的 TLS 套件与证书配置归它；本 skill 评 DNSSEC / CAA 与 DNS 层策略。
- `identity-ad-review`：AD 域与 Kerberos 归它；本 skill 只评 AD 集成 DNS 区域的安全动态更新与区域 ACL。
- `cloud-iam-review` / `cloud-storage-review`：DNS 提供商 API 令牌范围归云 IAM；悬空记录指向的云资源
  是否已释放由云存储清单确认，本 skill 负责 DNS 侧记录证据。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态，
  也不替代动态授权验证。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的域名、区域、注册商账号与解析器；记录域名、环境、时间（UTC）
  与证据来源。不要把测试域 / 预发域的结论外推到生产域。
- **只读采集**：使用注册商 / DNS 提供商导出、区域文件导出、解析器配置快照、管理面只读 API 或人工
  提供的记录清单；如需对公开记录做核对，使用授权的解析器做少量标准查询并记录时间与 TTL。
- **不主动攻击**：不发起区域传送尝试（AXFR / IXFR）除非你明确获得对该名称服务器的授权测试许可并
  已做好隔离；不进行子域字典爆破、查询洪泛、缓存投毒、DNS 重绑定、响应伪造、放大或反射测试；
  不滥用开放递归器，不发送变更请求。
- **不改记录**：不修改 / 新增 / 删除任何 DNS 记录、NS 委派、DS、CAA 或注册商设置；修复建议交授权方执行。
- **数据最小化**：报告不写 TSIG / GSS-TSIG 密钥、API 令牌、DNSSEC 私钥、内部主机名与内网地址原文；
  必要时用稳定别名替换真实域名 / IP / 账号名。
- **证据优先**：区分「显式配置」「导出推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，不要默认安全；
  `0 条候选` 只表示没有命中规则，不表示域名已安全。

## Workflow

1. **范围与域名 / 区域清单**
   - 列出域名（含 IDN / punycode 形式）、主域与委派子域、公共权威区、内部区与反向区
     （`in-addr.arpa` / `ip6.arpa`）、业务归属、负责人、环境与数据分级。
   - 记录注册商、DNS 提供商、CDN / 云 DNS、自建权威（BIND / Knot / PowerDNS / Windows DNS）与
     递归解析器清单；标注公网视图、内网视图与拆分解析（split-horizon）。

2. **只读材料采集**（检查表见 [`references/dns-review-checklist.md`](references/dns-review-checklist.md)）
   - 注册商：域名状态 / 转移锁（`clientTransferProhibited` 等）、到期时间、自动续费、注册商账户
     MFA、注册商 / 注册局锁、联系人有效性。
   - 委派：父区 NS 集合与 glue、子区 NS 集合、DS / DNSKEY 链、CAA、子域委派清单与归属方。
   - 权威 DNS：NS 数量 / 网络 / 提供商、AXFR / IXFR 与 NOTIFY 策略、TSIG、动态更新策略、隐藏主、
     SOA 参数、区域数据、变更方式与审计。
   - DNSSEC：签名状态、DS 是否已在父区发布、算法、密钥长度 / 角色 / 轮换、NSEC / NSEC3 参数、
     签名有效期与监控。
   - 递归解析器：递归范围与 ACL、DNSSEC 验证、RRL / 限速、查询日志、QNAME minimization、转发器策略、
     DoT / DoH 与查询绕过治理。
   - 记录卫生：悬空 CNAME / A / AAAA / NS、通配符、内部主机名或私有地址泄露、TXT 泄露、租户自定义域。

3. **委派与注册商保护**
   - 转移锁 / 注册局锁是否启用；注册商账户是否 MFA 且最小权限；API 令牌是否按最小范围与轮换
     （令牌本身归 `crypto-secrets-review`）。
   - 到期时间与自动续费是否可依赖；30 / 7 天到期告警是否可达；联系人是否仍有效。
   - 父区与子区 NS、glue 是否一致；是否存在 lame delegation、过期 glue 或指向已停用提供商的 NS 委派。
   - CAA 是否存在、是否覆盖 `issuewild` / `iodef`，且与当前发证 CA 一致；DNSSEC 的 DS 是否与子区
     DNSKEY 对应。

4. **权威 DNS、区域传送与动态更新**
   - NS 是否至少 2 个且跨网络 / 提供商 / Anycast 冗余；SOA 是否与 NS 一致；是否存在单点或同一网络集中。
   - AXFR / IXFR 是否只允许受信任 secondary（ACL、source IP、TSIG）；NOTIFY 是否受限；隐藏主与管理面
     是否仅内网可达。
   - 动态更新若启用，是否只接受 TSIG / GSS-TSIG；Windows AD 集成区是否仅 `Secure only` 而非
     `Nonsecure and secure`；更新 ACL 是否限定主机 / 服务账号。
   - 区域变更是否走版本控制 / DNS as code、是否有双人审批与审计；是否存在过期记录与测试残留。

5. **DNSSEC 链与密钥**
   - 区域是否签名；DS 是否在父区发布且与 DNSKEY 匹配；验证链是否无断点（签名但无 DS 是断链，
     有 DS 但未签名是 bogus）。
   - 算法是否仍为已弃用的 RSASHA1 / RSASHA1-NSEC3-SHA1 / DSA / RSAMD5 / GOST；优先 ECDSA / EdDSA
     或 RSA-SHA256（以 RFC 8624 与官方最新文档为准）。
   - KSK / ZSK 轮换是否有流程与演练；密钥存储是否受 HSM / KMS 或离线保护；签名有效期与时钟偏移
     是否受监控。
   - NSEC3 iterations / salt 是否过高（RFC 9276 建议 0 iterations）；权衡区域走查（zone walking）风险。

6. **递归解析器**
   - 是否只对内部客户端开放递归（ACL）；公网侧是否出现 open resolver；`allow-query` /
     `allow-recursion` / `allow-query-cache` 是否最小化。
   - DNSSEC 验证是否开启、trust anchor 是否维护；QNAME minimization、源端口随机化与 0x20 等
     缓存投毒缓解项由实现提供时是否已启用（以产品文档为准）。
   - RRL / 每客户端限速、并发与最大响应大小；查询日志是否开启、集中、有保留期且不泄露敏感查询。
   - 转发器 / 条件转发器是否可信；内部查询是否可能被送到不可信 forwarder；DoT / DoH 端点与终端绕过
     策略（传输层 TLS 见 `crypto-tls-review`）。

7. **记录卫生与接管面**
   - 是否存在悬空 CNAME / A / AAAA / NS 指向已释放的云资源（对象存储、负载均衡、CDN、Serverless、
     SaaS 验证）或已过期 / 未注册域名；这些是子域接管首要候选。
   - 通配符记录范围、NXDOMAIN 影响与和悬空目标叠加的风险；过期子域委派是否无人认领。
   - 公共区是否出现内部主机名、RFC1918 / loopback / link-local 地址、内部 SRV / TXT / 验证令牌。
   - 租户 / 客户自定义域名的归属验证、释放与回收流程（SaaS 场景）。
   - 邮件域认证记录交 `email-auth-review`，不在本 skill 重复判定。

8. **视图、变更与监控**
   - 拆分解析：内部区是否不出现在公网视图、公网区是否无内部记录、内部解析器是否不暴露到公网。
   - 变更审批与区域备份 / 恢复演练；区域变更、DNSSEC 签名与 DS、证书 CAA、域名到期告警；
     提供商 / 注册商故障应急预案与联系人。

9. **证据、优先级与修复**
   - 优先级：公网开放递归 / 开放区域传送 / 不安全动态更新 / DNSSEC 断链 / 悬空记录 →
     注册商锁与到期 → 单点 NS / 内部泄露 / 限速与日志 → CAA 与卫生项。
   - 每条结论写：域名 / 区域 / 解析器、视图、字段原始值或脱敏摘要、证据来源与 UTC 时间、为什么
     构成风险、可验证的根因修复与复核方式；未确认项单列。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 域名 / 区域或解析器 + 视图 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；
  管理面截图只作辅助，优先保留机器可核对的 JSON / 区域文件字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造 NS 数量、
  算法、签名状态、DS、TTL 或注册商状态。
- 区分 `未导出` 与 `显式为安全值`：没有 `dnssec` 字段是未知，`zone_signed=false` 才是明确未签名；
  没有 `zone_transfer` 字段不能写成「允许传送」或「已关闭」。
- 对托管 DNS、注册商锁定、Anycast 与转发器默认行为，必须引用当前官方文档或管理面导出，不把
  「由提供商负责」直接当成已满足控制。

## Verification

- [ ] 授权范围、域名 / 区域 / 解析器清单、视图与证据时间（UTC）已确认。
- [ ] 已核对注册商转移锁 / 注册局锁、到期与续费、联系人；父区 / 子区委派一致且无 lame delegation。
- [ ] 已核对 NS 数量 / 网络 / 提供商冗余；AXFR / IXFR 仅受信任 secondary；动态更新仅 TSIG / GSS-TSIG。
- [ ] 已核对 DNSSEC 签名、DS 链、算法、NSEC3 参数、密钥轮换与递归侧验证。
- [ ] 已核对递归 ACL、RRL、查询日志、QNAME minimization 与转发器信任边界。
- [ ] 已核对 CAA、悬空记录、通配符、内外视图隔离与内部记录泄露。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未尝试区域传送、未爆破、未改记录、未做缓存投毒。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_dns_posture.py`](scripts/check_dns_posture.py) 是本 skill 自带的只读、离线检查脚本：
解析本地 JSON / JSONL 姿态导出，不发送 DNS 查询、不尝试区域传送、不修改输入。

```bash
python skills/dns-security-review/scripts/check_dns_posture.py --input dns-posture.json
python skills/dns-security-review/scripts/check_dns_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 22 条规则覆盖开放递归、开放区域传送、不安全动态更新、DNSSEC 未签名 / DS 缺失 / 孤立 DS /
  弱算法 / 未验证 / NSEC3 迭代过高、NS 单点与集中、CAA 缺失、悬空记录、lame delegation、通配符、
  内部暴露、注册商锁关闭、域名将到期、限速 / 查询日志 / QNAME minimization 关闭；
  缺少核心字段时按记录类型输出 `DNS-INCOMPLETE-POSTURE`（info），不把缺失字段当成安全。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合注册商 / DNS 提供商导出与业务上下文人工
  确认；单元测试 `tests/test_check_dns_posture.py` 在仓库夹具上离线实跑通过，**未在真实域名 /
  区域 / 解析器上实跑**。

## References

- [`references/dns-review-checklist.md`](references/dns-review-checklist.md) — 范围、注册商与委派、
  权威 DNS 与传送 / 动态更新、DNSSEC、递归解析器、记录卫生、视图与监控检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读导出
  证据格式（含最小 JSON 示例）、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、算法与参数以官方最新文档为准）：

- RFC 4035 — Protocol Modifications for the DNS Security Extensions: <https://www.rfc-editor.org/rfc/rfc4035>
- RFC 8624 — Algorithm Implementation Requirements and Usage Guidance for DNSSEC: <https://www.rfc-editor.org/rfc/rfc8624>
- RFC 9276 — Guidance for NSEC3 Parameter Settings: <https://www.rfc-editor.org/rfc/rfc9276>
- RFC 8659 — DNS Certification Authority Authorization (CAA): <https://www.rfc-editor.org/rfc/rfc8659>
- RFC 7816 — DNS Query Name Minimisation: <https://www.rfc-editor.org/rfc/rfc7816>
- NIST SP 800-81-2 — Secure Domain Name System (DNS) Deployment Guide: <https://csrc.nist.gov/pubs/sp/800/81/r2/final>

## 维护信息

- 可执行层：`scripts/check_dns_posture.py` 自研离线只读脚本；单元测试 `tests/test_check_dns_posture.py`
  在仓库夹具上离线实跑通过，**未在真实域名 / 区域 / 解析器上实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 A `DNS枚举-DNSEnumeration.md`、`子域名探测-SubdomainDiscovery.md`
  （`Hi-FullHouse/CyberSecurity-Skills`，MIT，commit `67d35c0`）与 B
  `performing-dns-enumeration-and-zone-transfer`（`mukul975/Anthropic-Cybersecurity-Skills`，
  Apache-2.0，commit `87435c9`）。为 `Inspired by ... reference only, no text copied`；
  正文、references 与脚本均为自有措辞 / 自写实现。
