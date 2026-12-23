---
name: crypto-tls-review
description: >
  Review of TLS and certificate posture for services and clients: protocol versions and cipher suites,
  certificate chain and hostname validation, key strength and storage, HSTS and redirects, mTLS and
  client certificates, OCSP / CRL and certificate transparency, automation and renewal, termination at
  proxies or CDNs, and certificate pinning trade-offs. Uses configuration exports, scan results from
  authorised tooling, or your own endpoints. Use when hardening HTTPS / TLS, reviewing a certificate
  setup, or interpreting a TLS scan. Not for application-layer authorization (use web-authz-review) and
  not for JWT / token format design (use crypto-jwt-review).
---

# TLS 与证书配置评审

对服务端与客户端的 TLS 配置做「协议与套件 → 证书与链 → 密钥与信任 → 生命周期与自动化 → 客户端校验」的评审。
产出：端点清单、TLS 配置结论、证书与密钥问题、修复建议与复核方式。本 skill 与 Suncrow 无关；只对授权端点做配置评审或经批准的标准 TLS 扫描，不做降级攻击或流量劫持。

## 与相邻 skill 的分工

- `crypto-jwt-review`：令牌格式与签名验证；本 skill 关注传输层与证书。
- `network-service-review`：服务暴露与认证方式；本 skill 深入 TLS 协议、证书链与信任配置。
- `crypto-secrets-review`：私钥、口令与密钥的存放和轮换体系；本 skill 关注证书与 TLS 私钥的使用配置。
- `identity-sso-review`：SAML 签名证书与联邦信任；本 skill 只提供证书生命周期与算法的一般检查项。

## 授权与安全边界

- **需要**：端点 / 域名 / 端口清单、是否允许从外部发起 TLS 握手探测、速率与时间窗、联系人。
- 只做标准 TLS 握手、证书读取与配置导出；不做协议降级攻击、密码套件暴力、中间人代理或窃听。
- 只评审授权范围内的域名与端口；内部端点与私有 CA 的配置以导出文件或只读查询为准。
- 报告中不贴私钥；证书序列号、内部主机名可脱敏。

## Workflow

1. **端点与终止点清单**
   - 列出域名、端口、终止位置（负载均衡 / CDN / 反向代理 / 应用服务器 / 服务网格）、是否同时提供内部与外部入口。
   - 标注哪些端点承载认证、支付、管理面或敏感数据；是否有 mTLS 要求。

2. **协议与套件策略**（检查项见 [`references/tls-review-checklist.md`](references/tls-review-checklist.md)）
   - 最低协议版本（禁用 TLS 1.0 / 1.1、SSL 全系）、是否支持 TLS 1.3；是否支持弱套件（CBC、RSA 密钥交换、3DES、RC4、NULL、匿名套件）。
   - 是否允许客户端发起的重协商；是否支持压缩（CRIME 类风险）。
   - 各终止点配置是否一致（CDN / 负载均衡 / 回源 / 内部服务）。

3. **证书、链与主机名**
   - 证书链完整、受信 CA、主机名匹配（SAN 覆盖所有别名，含通配符范围）。
   - 签名算法（SHA-1 已淘汰）、密钥类型与长度（RSA / ECDSA / Ed25519）、有效期与续期方式。
   - 证书透明度（CT）记录（若适用）、吊销状态检查方式（OCSP / CRL / OCSP Stapling）与失败时的行为。
   - 客户关注后量子迁移时，按 [`references/pq-migration-review.md`](references/pq-migration-review.md) 增加密码资产盘点与就绪度检查。

4. **传输加固与浏览器侧**
   - HTTP → HTTPS 重定向、HSTS（含 `includeSubDomains`、`preload` 的副作用）、安全 cookie 的 `Secure` 属性。
   - 混合内容、CORS 与 TLS 的关系（如适用）；错误页面 / 重定向是否泄露内部主机名。
   - 内部服务是否仍有明文管理面、自签证书被广泛信任的问题。

5. **客户端校验与固定**
   - 移动端 / 桌面端 / 服务间调用：系统信任库使用、自定义 CA、证书固定（pinning）与备份 pin、更新策略、对过期 / 轮换的兼容。
   - 应避免「信任所有证书」的调试代码进入生产；自定义 TrustManager / HostnameVerifier 是高风险信号。

6. **运维、轮换与监控**
   - 证书清单与负责人、到期监控告警、ACME / 自动续期、私钥存放位置（权限、是否进密钥库 / HSM）、轮换流程演练。
   - 发现与建议：每条写端点、证据、影响、修复（配置项 / 证书链 / 自动化）、复核方式；修复后重扫同一端点。

## Evidence and Uncertainty

- 证据引用：端点与时间、TLS 握手 / 扫描结果摘要（协议、套件、证书字段）、配置导出、证书链信息。
- 区分 `已确认（证据: …）`（握手结果 / 配置）与 `假设（待验证）`（如「内部回源可能仍允许旧协议」）；无法探测写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 扫描器给出的「弱套件」需结合实际可达协议版本与客户端要求判断，不直接照抄评级。
- 不编造证书字段、序列号、扫描输出或协议支持情况。

## Verification

- [ ] 端点清单与终止位置覆盖外部、内部、回源与管理面；授权范围已记录。
- [ ] 协议版本、套件、重协商 / 压缩、各终止点一致性已检查。
- [ ] 证书链、主机名、签名算法、密钥类型与长度、吊销检查、CT 均有结论。
- [ ] 重定向、HSTS、Secure cookie、客户端固定 / 自定义信任、调试信任代码已检查或标 `不适用`。
- [ ] 证书到期监控、自动续期、私钥存放与轮换流程有结论。
- [ ] 每条发现写清端点与修复项；未确认项标明；报告无私钥。

## 可执行检查（离线脚本）

[`scripts/check_tls_config.py`](scripts/check_tls_config.py) 是本 skill 自带的只读、离线检查脚本：逐行扫描本地 nginx / Caddy / Go / Java / Python 配置与源码片段，不建立 TLS 连接、不修改输入。

```bash
python skills/crypto-tls-review/scripts/check_tls_config.py --config nginx.conf
python skills/crypto-tls-review/scripts/check_tls_config.py --config ./configs --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合运行中的配置 / 握手结果人工确认；单元测试 `tests/test_check_tls_config.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/tls-review-checklist.md`](references/tls-review-checklist.md) — 协议套件、证书链、传输加固、客户端校验、运维轮换的逐项检查表与记录模板。
- [`references/pq-migration-review.md`](references/pq-migration-review.md) — 后量子迁移就绪度：密码资产盘点、TLS 组 / 证书 / 代码签名 /
  固件信任根 / KMS 能力、密码敏捷性、无害核对与迁移路线（标准与时间线以官方最新版为准）。

外部参考（概念映射，以官方最新版本为准）：

- Mozilla Server Side TLS — <https://wiki.mozilla.org/Security/Server_Side_TLS>
- OWASP Transport Layer Security Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Transport_Layer_Security_Cheat_Sheet.html>
- RFC 8446 TLS 1.3 — <https://datatracker.ietf.org/doc/html/rfc8446>
- RFC 6797 HTTP Strict Transport Security — <https://datatracker.ietf.org/doc/html/rfc6797>
- Certificate Transparency — <https://certificate.transparency.dev/>

## 维护信息

- 可执行层：`scripts/check_tls_config.py` 自研离线只读脚本；单元测试 `tests/test_check_tls_config.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
