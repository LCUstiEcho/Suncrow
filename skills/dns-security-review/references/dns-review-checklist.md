# DNS 与域名安全姿态检查表（DNS security posture checklist）

按域名 / 区域 / 解析器逐个填写；每项记录证据来源与 UTC 时间。缺失字段标 `UNVERIFIED`，不要当成通过。
本清单只做只读姿态评审：不尝试区域传送、不爆破、不修改记录。

## 1. 范围与资产清单（DNS-SCOPE）

- [ ] 域名（IDN / punycode）、上级域、业务归属、负责人、环境与数据分级。
- [ ] 区域类型：公共权威区、内部区、反向区（`in-addr.arpa` / `ip6.arpa`）、委派子域、DNSSEC 签名区。
- [ ] 注册商、DNS 提供商（权威 / 递归）、CDN、云 DNS、自建 BIND / Knot / PowerDNS / Windows DNS。
- [ ] 视图：公网视图、内网视图、拆分解析（split-horizon）、Anycast 布局。
- [ ] 授权范围、采集时间（UTC）与证据出处。

## 2. 注册商与域名保护（DNS-REG）

- [ ] 转移锁：`clientTransferProhibited`（建议同时 `clientDeleteProhibited` /
      `clientUpdateProhibited`）是否启用；是否使用注册局锁（registry lock）。
- [ ] 注册商账户：MFA、最小权限、API 令牌范围与轮换（令牌本身见 `crypto-secrets-review`）。
- [ ] 到期时间、自动续费、付款方式有效；30 天 / 7 天到期告警是否可达。
- [ ] 注册人 / 技术联系人是否仍有效；隐私代理是否会阻断紧急联系。
- [ ] 域名所有权与品牌域名防护（相似域 / 拼写变体）是否在资产管理内（检测类工作不属本 skill）。

## 3. 委派与 DS（DNS-DELEG）

- [ ] 父区 NS 委派与子区 NS 集合一致；无 lame delegation、过期 glue 或未使用的旧 glue。
- [ ] 区域内 / 区域外（in-bailiwick / out-of-bailiwick）NS 的 glue 是否正确且受控。
- [ ] 子域委派清单：哪些团队 / 提供商持有，是否存在被遗忘、指向已停用提供商的 NS 委派。
- [ ] 父区 DS 与子区 DNSKEY 的算法 / key tag 对应；无「已签名但无 DS」或「有 DS 但未签名」。
- [ ] CAA：apex 是否有 `issue` / `issuewild` / `iodef`，与当前发证 CA 一致，覆盖所有对外子域。

## 4. 权威 DNS 与区域传送（DNS-AUTH / DNS-XFR）

- [ ] 至少 2 个 NS，跨网络 / 跨提供商 / Anycast 冗余；`ns_networks` / `ns_providers` 不为 1。
- [ ] SOA 的 MNAME / RNAME 与 NS 一致；SOA refresh / retry / expire 与业务匹配。
- [ ] AXFR / IXFR 只允许受信任 secondary（ACL、source IP、TSIG）；禁止 `allow-transfer { any; }`。
- [ ] NOTIFY 只发往受信任 secondary；隐藏主（hidden primary）与管理面仅内网可达。
- [ ] 区域文件权限、变更版本控制（DNS as code）、发布审批与审计；过期记录与测试残留已清理。
- [ ] 管理 API 令牌按最小权限与轮换；DNS 提供商账户 MFA（控制面 IAM 归 `cloud-iam-review`）。

## 5. 动态更新与区域管理（DNS-UPD）

- [ ] 是否启用动态更新；若启用，只接受 TSIG / GSS-TSIG 签名的更新。
- [ ] Windows AD 集成区仅 `Secure only`，不使用 `Nonsecure and secure`。
- [ ] 动态更新 ACL 限定主机 / 服务账号 / 网段；不使用共享 TSIG 密钥。
- [ ] 与 `identity-ad-review` 核对 AD 集成区 ACL、服务账号与域控制器的更新权限。

## 6. DNSSEC（DNS-SEC）

- [ ] 区域已签名；父区已发布 DS；验证链无断点；监控 DNSKEY / DS 摘要漂移。
- [ ] 算法不使用已弃用的 RSAMD5 / DSA / RSASHA1 / RSASHA1-NSEC3-SHA1 / GOST；优先 ECDSA、EdDSA
      或 RSA-SHA256（RFC 8624 与官方最新建议为准）。
- [ ] KSK / ZSK 分离与轮换流程（pre-publish / double-signature）；轮换演练；密钥存储（HSM / KMS、
      离线 KSK）受控。
- [ ] NSEC3 参数：iterations 为 0（RFC 9276），salt 不长期固定；评估 NSEC 与 NSEC3 的 zone walking 取舍。
- [ ] 签名有效期、重新签名监控、时钟漂移防护；签名器与权威服务器时钟同步。
- [ ] 递归侧 DNSSEC 验证开启，trust anchor / root key 更新有流程；未验证的转发器不得绕过验证。

## 7. 递归解析器（DNS-RES）

- [ ] 递归仅对内部 ACL 客户开放；公网侧不开放递归（open resolver）；`allow-query` /
      `allow-recursion` / `allow-query-cache` 最小化。
- [ ] 管理面 / 控制接口仅内网或受控来源；隐藏版本信息（`version` / `CHAOS TXT`）按需关闭。
- [ ] DNSSEC 验证开启；trust anchor 管理；验证失败时的处理与告警。
- [ ] RRL / 每客户端限速、并发上限、响应大小限制；防随机子域放大滥用。
- [ ] QNAME minimization（RFC 7816）开启；源端口随机化 / 0x20 由实现保证（以产品文档为准）。
- [ ] 转发器 / 条件转发器可信；内部查询不被送到不可信 forwarder；转发策略不绕过 DNSSEC 验证。
- [ ] 查询日志开启、集中、保留期明确且访问受控；日志内容最小化。
- [ ] DoT / DoH 端点授权与 TLS（套件与证书见 `crypto-tls-review`）；终端 DoH 绕过监控的治理。
- [ ] 缓存投毒缓解：bailiwick 校验、cache snooping 限制、EDNS 缓冲区大小；对不可信网络的缓存暴露。

## 8. 记录卫生与接管面（DNS-HYG）

- [ ] 悬空 CNAME / A / AAAA / NS：指向已释放的云资源（对象存储、负载均衡、CDN、Serverless、SaaS）
      或已过期 / 未注册域名；列为子域接管候选并给出 DNS 侧证据。
- [ ] 通配符记录（`*`）：范围、NXDOMAIN 影响、与悬空目标叠加风险。
- [ ] 公共区是否出现内部主机名、RFC1918 / loopback / link-local 地址、内部 SRV / TXT / 验证令牌。
- [ ] TXT 记录泄露内部信息、过期验证令牌、过期 SPF include 目标（SPF 判定交 `email-auth-review`）。
- [ ] 租户 / 客户自定义域名的归属验证、释放与回收流程（SaaS / 多租户场景）。
- [ ] 周期性清理过期子域、测试记录与不再使用的第三方委派。

## 9. 视图、变更与运维（DNS-VIEW / DNS-OPS）

- [ ] 拆分解析：内部区不出现在公网视图、公网区无内部记录；内部解析器不暴露到公网。
- [ ] 区域变更审批（双人复核）、自动校验、发布后回归；区域备份与恢复演练。
- [ ] 监控与告警：区域变更、DNSSEC 签名 / DS、NS 可达性、注册商锁与到期、CAA 与发证异常。
- [ ] 第三方风险：DNS 提供商 / 注册商 / CDN 的 SLA、锁定能力、日志、故障通报与应急预案。

## 10. 记录模板

| 编号 | 域名 / 区域 / 解析器 | 视图 | 发现 | 证据（字段 / 值 / 来源 / UTC） | 严重度 | 修复建议 | 复核 |
|:---|:---|:---|:---|:---|:---|:---|:---|
| DNS-01 | example.com | public | 区域传送对任意来源开放 | `zone_transfer=any`；provider export 2026-12-23T08:00Z | high | ACL 仅限受信任 secondary + TSIG | 重导出复核 |
