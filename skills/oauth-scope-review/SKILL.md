---
name: oauth-scope-review
description: >
  Read-only, evidence-first review of OAuth 2.0 / OIDC client registration and scope posture from
  local exports: implicit and password grants, client credentials scope, redirect URI exact matching,
  wildcards, plaintext HTTP and loopback redirects, PKCE S256 enforcement, token endpoint
  authentication and client secret storage / expiry, access token, refresh token and ID token
  lifetimes, refresh token rotation and reuse detection, DPoP / mTLS sender constraining, scope
  allowlists, wildcard and admin scopes, default scope breadth, consent and offline_access,
  unvalidated scope passthrough, dynamic client registration, introspection / endpoint TLS, CORS
  and token audit logging. Use for authorized reviews of OAuth / OIDC applications and identity
  providers you own. Parses local exports only; never starts a login flow, introspects or revokes
  tokens, tests redirect URIs or changes client configuration.
---

# OAuth / OIDC 客户端与 Scope 安全姿态评审（OAuth scope posture review）

对自有或已获书面授权的 OAuth 2.0 / OIDC 应用与身份提供方做一次**只读、证据优先**的客户端
与 scope 姿态评审：从客户端注册导出、授权服务器策略、redirect URI 清单、token 生命周期与
scope 配置、审计配置中，核对授权模式、令牌保护、权限最小化与滥用面。产出：客户端与 scope
清单、原始证据快照、姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意授权服务器（Keycloak、Auth0、Entra ID、Okta、Hydra、
自建 OAuth 服务等）上使用；脚本只解析本地 JSON / JSONL 导出，不发起授权请求、不换取 / 内省 /
撤销 token、不测试 redirect URI、不修改注册配置。

## 与相邻 skill 的分工

- `identity-sso-review`：企业 SSO / IdP 联邦、SAML / OIDC 登录信任、断言与属性映射；本 skill
  只看 OAuth 客户端注册与 **scope / token 生命周期**，不重复联邦信任配置。
- `crypto-jwt-review`：JWT 结构、签名算法、声明校验；本 skill 只看 token 类型、生命周期、
  发送方约束（DPoP / mTLS）与刷新语义。
- `crypto-secrets-review`：密钥 / 凭据生命周期方法论；本 skill 只把 OAuth client secret 的
  存放、过期与轮换作为客户端姿态项。
- `llm-app-security-review`：LLM 应用与 Agent 授权 / MCP；本 skill 评 OAuth 客户端与 scope
  本身，不评 prompt / 工具链。
- `api-gateway-review`：网关路由、WAF 与上游信任；本 skill 评授权服务器签发的 token 与
  scope 语义，不重复网关路由配置。
- `web-authz-review`：业务越权与授权模型；本 skill 评 OAuth 层的权限粒度是否过宽。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的授权服务器、客户端与租户；记录授权服务器 / 发行版、
  客户端 id（可用别名）、环境、scope 清单、导出时间（UTC）与证据来源。预发 / 测试结论不外推到
  生产。
- **只读离线**：优先使用客户端注册导出、IdP 管理只读导出、应用配置（不含 secret 明文）、
  token 策略、scope 定义与审计配置。
- **不主动探测**：不发起授权码 / 隐式 / 密码 / client credentials / device 流程，不换取、
  内省、撤销 token，不重放 refresh token，不测试 redirect URI、开放重定向、PKCE 降级、state
  缺失或 scope 提升；动态验证只在明确授权的隔离环境由具备执行能力的 agent 进行。
- **不执行写操作**：不新增 / 删除客户端、不轮换 secret、不改 redirect URI、scope、grant 或
  consent 配置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 client secret、授权码、access / refresh / ID token 原文、
  用户声明、用户 PII；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能继承自组织级模板、应用类型或云平台默认值；动态注册与第三方
  SaaS 集成可能未被导出。缺字段按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写开放重定向、token 截取、
  scope 提升或 PKCE 降级利用步骤。

## Workflow

1. **范围与客户端清单**
   - 列出授权服务器 / 产品与版本、客户端 id / 类型（confidential / public / SPA / native /
     service）、所有者、环境、用途、用户规模与数据分级。
   - 记录客户端注册来源（API 只读导出、控制台清单、配置仓库）、版本 / 哈希、导出时间（UTC）与
     未导出的客户端 / 租户。

2. **授权模式与重定向**
   - 禁用 implicit 与 resource owner password credentials；确认 `response_type=code` 为默认。
   - redirect URI 精确匹配、HTTPS、无通配、无 open redirect、生产禁用 loopback / 自定义 scheme
     的宽松匹配；逐条核对回调路径与参数处理。
   - 公共客户端与所有 authorization code 客户端强制 PKCE 且只接受 `S256`。

3. **客户端认证与 secret 管理**
   - confidential 客户端使用 `client_secret_basic`、`private_key_jwt` 或 mTLS；禁止
     `token_endpoint_auth_method=none`。
   - client secret 不落在源码、环境变量明文、配置文件或日志；有到期时间（≤ 365 天）、轮换与
     泄漏吊销流程；优先使用非对称客户端认证。

4. **令牌生命周期与发送方约束**
   - access token ≤ 1 小时（高风险场景更短）；refresh token ≤ 90 天、每次刷新轮换并启用重用
     检测；ID token 生命周期最小化。
   - 高价值 API / 高风险客户端启用 DPoP 或 mTLS sender-constrained token；核对受众（audience）
     与令牌绑定。

5. **Scope 最小化与同意**
   - 为每个客户端建立允许 scope 清单；禁止 `*`、`admin`、`write:all` 等宽泛 scope 对普通客户端
     可请求；默认 scope 不含写 / 管理权限。
   - `offline_access` / refresh token 需显式同意；第三方客户端启用 consent；请求 scope 必须
     经过服务器 allowlist，不透传客户端任意 scope。
   - 定期复核未使用 scope 并回收；高权限 scope 与客户端类型 / 用户角色匹配。

6. **端点、注册与审计**
   - introspection、 revocation、dynamic client registration、PAR 等端点按需启用并认证；
     authorization / token / userinfo 强制 TLS；CORS 不允许通配。
   - token 签发、刷新重用、客户端 / secret 变更均写审计日志并受保护。

7. **输出与交接**
   - 生成 scope × 客户端矩阵、按严重度排序的候选、每项只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、客户端 id 别名或管理控制台记录。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `OAUTH-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、客户端数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/oauth-scope-review/scripts/check_oauth_scope_posture.py --input ./exports/oauth-clients.json
python skills/oauth-scope-review/scripts/check_oauth_scope_posture.py --input ./exports --json --fail-on high
python skills/oauth-scope-review/scripts/check_oauth_scope_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 34 条规则覆盖 implicit / password 授权、client credentials 管理 scope、redirect 通配 /
  明文 / loopback / 开放重定向、PKCE 缺失 / plain、token endpoint 认证、secret 明文 / 过期、
  access / refresh / ID token 生命周期、refresh 轮换与重用检测、发送方约束、scope 通配 /
  管理权限 / 默认 scope / 最小化 / offline_access 同意 / 透传、动态注册、introspection 公开、
  端点 TLS、CORS、签发 / 重用 / 客户端变更审计与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `OAUTH-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合授权服务器策略、客户端代码与业务上下文人工确认；单元测试
  `tests/test_check_oauth_scope_posture.py` 在仓库夹具上离线实跑通过，**未在真实授权服务器
  或客户端上实跑**。

## References

- [`references/oauth-scope-review-checklist.md`](references/oauth-scope-review-checklist.md) —
  `OAUTH-1..OAUTH-46`：客户端清单、授权模式与 redirect、PKCE 与客户端认证、令牌生命周期、
  scope 最小化与同意、端点 / 注册 / 审计、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- OAuth 2.0 Security Best Current Practice: <https://www.rfc-editor.org/rfc/rfc9700>
- OAuth 2.1 draft: <https://datatracker.ietf.org/doc/draft-ietf-oauth-v2-1/>
- OWASP Authorization Cheat Sheet: <https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html>
- OpenID Connect Core: <https://openid.net/specs/openid-connect-core-1_0.html>

## 维护信息

- 可执行层：`scripts/check_oauth_scope_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_oauth_scope_posture.py` 在仓库夹具上离线实跑通过，**未在真实授权服务器 /
  客户端上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`identity-sso-review` 侧重联邦登录、`crypto-jwt-review`
  侧重 JWT 校验，OAuth 客户端注册与 scope 最小化无专门落点）；概念对照 RFC 9700、OAuth 2.1
  草案、OpenID Connect Core 与 OWASP Authorization Cheat Sheet。未复制任何上游正文、payload
  或脚本。
