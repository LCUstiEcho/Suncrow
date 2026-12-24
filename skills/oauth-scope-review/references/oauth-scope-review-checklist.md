# OAuth / OIDC 客户端与 Scope 安全评审检查表

按第 1–7 节顺序评审。每条检查项都要记录：结论（通过 / 缺口 / `UNVERIFIED`）、证据来源
（导出文件、字段路径、控制台记录）与验证时间（UTC）。`OAUTH-*` 编号只用于引用，本表与脚本
规则（`OAUTH-*` 规则 id）不是一一对应关系。

## 1. 范围与客户端清单

- [ ] `OAUTH-1` 记录授权服务器产品 / 版本、租户、环境（生产 / 预发 / 测试）与授权范围。
- [ ] `OAUTH-2` 列出客户端 id（可用别名）、类型（confidential / public / SPA / native /
  service）、所有者、用途与数据分级。
- [ ] `OAUTH-3` 记录每个客户端的授予类型、redirect URI 数量、允许 scope 与 token 生命周期。
- [ ] `OAUTH-4` 记录客户端注册来源（API 只读导出、控制台、配置仓库）、版本 / 哈希与导出时间
  （UTC）；未导出的客户端 / 租户单列 `UNVERIFIED`。
- [ ] `OAUTH-5` 标注动态注册、第三方 SaaS 集成、遗留客户端与不再使用的客户端。

## 2. 授权模式与重定向

- [ ] `OAUTH-6` implicit grant 已禁用（包括 `response_type=token` / `id_token token`）。
- [ ] `OAUTH-7` resource owner password credentials grant 已禁用。
- [ ] `OAUTH-8` authorization code 为默认；公共与 confidential 客户端都要求 PKCE。
- [ ] `OAUTH-9` redirect URI 使用精确字符串匹配；无通配 `*`、无正则宽松匹配、无子路径前缀
  匹配绕过。
- [ ] `OAUTH-10` redirect URI 仅 HTTPS；不允许多余 query / fragment / 用户信息段；custom
  scheme 仅限受控 native 应用并精确匹配。
- [ ] `OAUTH-11` 生产环境不允许 `http://localhost` / `127.0.0.1` 回调；开发环境客户端与生产
  隔离。
- [ ] `OAUTH-12` 无开放重定向、无 `redirect_uri` 参数覆盖、无未校验的 `state` / `nonce` 处理。
- [ ] `OAUTH-13` 回调端点校验 `state`、防 CSRF；错误响应不回显敏感参数。

## 3. PKCE 与客户端认证

- [ ] `OAUTH-14` PKCE 强制启用且仅接受 `S256`；不接受 `plain` 或缺失 `code_challenge`。
- [ ] `OAUTH-15` 授权码一次性、短时有效、绑定 client 与 redirect URI；重放被拒绝。
- [ ] `OAUTH-16` confidential 客户端使用 `client_secret_basic`、`private_key_jwt` 或 mTLS；
  禁止 `token_endpoint_auth_method=none`。
- [ ] `OAUTH-17` client secret 不在源码、环境变量明文、配置文件、镜像或日志中；使用密钥管理
  系统保存。
- [ ] `OAUTH-18` client secret 有到期时间（≤ 365 天）、轮换计划与泄漏吊销流程；优先使用非对称
  客户端认证。
- [ ] `OAUTH-19` 公共客户端不嵌入 client secret；SPA / 移动端使用 PKCE 与最小权限。

## 4. 令牌生命周期与发送方约束

- [ ] `OAUTH-20` access token 生命周期 ≤ 1 小时（高风险场景更短）；缺失或无限期视为缺口。
- [ ] `OAUTH-21` refresh token 生命周期 ≤ 90 天；每次刷新轮换并启用重用检测（重用即吊销
  token family）。
- [ ] `OAUTH-22` ID token 生命周期最小化；不在客户端长期缓存。
- [ ] `OAUTH-23` 高价值 API / 高风险客户端启用 DPoP 或 mTLS sender-constrained token。
- [ ] `OAUTH-24` token 受众（audience）与资源服务器匹配；不接受其他受众的 token；资源服务器
  校验 issuer / audience / 过期 / 签名。
- [ ] `OAUTH-25` 登出与撤销在客户端与授权服务器两端生效；token 存储安全（不写 URL / 日志）。

## 5. Scope 最小化与同意

- [ ] `OAUTH-26` 每个客户端有允许 scope 清单；无通配 `*`、`all`、`full` 等无界 scope。
- [ ] `OAUTH-27` 普通客户端不可请求 `admin`、`write:all`、`manage:*` 等管理 / 宽泛写 scope。
- [ ] `OAUTH-28` 默认 scope 不含写 / 管理权限；只包含 `openid`、`profile` 等最小集合。
- [ ] `OAUTH-29` scope 最小化策略启用；未使用 scope 定期回收；scope 与用户角色匹配。
- [ ] `OAUTH-30` `offline_access` / refresh token 需显式同意，用户在同意页看到实际 scope。
- [ ] `OAUTH-31` 第三方或宽权限客户端启用 consent；不跳过同意页。
- [ ] `OAUTH-32` 授权服务器只签发 allowlist 中的 scope；不透传客户端任意 scope 字符串。
- [ ] `OAUTH-33` client credentials 的 scope 严格限于服务所需资源与动作，不使用管理员 / 通配
  scope。

## 6. 端点、注册与审计

- [ ] `OAUTH-34` introspection 端点要求客户端认证，不公开；响应最小化。
- [ ] `OAUTH-35` revocation 与 introspection 的客户端认证与授权受控。
- [ ] `OAUTH-36` dynamic client registration 默认关闭；如开启需认证、配额、审批与 initial
  access token 约束。
- [ ] `OAUTH-37` authorization、token、userinfo、jwks 端点强制 TLS；证书与域名受控。
- [ ] `OAUTH-38` token / userinfo CORS 不允许通配来源；仅允许明确的 SPA 来源。
- [ ] `OAUTH-39` PAR、JAR、DPoP nonce 等扩展如启用，按官方安全注意项配置。
- [ ] `OAUTH-40` token 签发、刷新重用、客户端 / secret 变更均写审计日志；日志不记录 token
  原文与 secret。
- [ ] `OAUTH-41` 管理 API / 控制台启用 SSO、MFA、最小权限与 IP 限制。

## 7. 输出与交接

- [ ] `OAUTH-42` 生成客户端 × scope 矩阵：客户端、grant、scope、token 生命周期、风险级别。
- [ ] `OAUTH-43` 为每个缺口记录规则 id / 检查项、证据来源、影响、根因、修复建议与回归方法。
- [ ] `OAUTH-44` 区分「配置缺口（候选）」与「已通过动态验证的漏洞」；不把静态候选写成已利用。
- [ ] `OAUTH-45` 修复后重跑脚本并对账差异；记录仍为 `UNVERIFIED` 的客户端或策略。
- [ ] `OAUTH-46` 把验证日期、导出范围与结果写入本 skill 的「维护信息」。
