---
name: crypto-jwt-review
description: >
  Design and implementation review of JSON Web Tokens and session tokens: algorithm allow-listing and
  none / confusion pitfalls, signature verification order, key storage and rotation (kid handling, JWKS),
  claim validation (iss, aud, exp, nbf, jti), token lifetime and revocation, storage and transport, and
  opaque-token alternatives. Works on code, configuration, or tokens from your own test accounts. Use when
  auditing a JWT-based login or API token design. Not for OIDC / SAML federation configuration (use
  identity-sso-review) and not for general web authorization testing (use web-authz-review).
---

# JWT 与令牌设计与实现评审

对 JWT（JWS / JWE）与会话令牌做「怎么签、怎么验、活多久、怎么撤、放哪里」的评审。重点不是「是不是 JWT」，而是**验证顺序、算法白名单、声明校验、密钥管理与撤销能力**。
产出：令牌画像、验证逻辑缺陷、生命周期与存储问题、修复建议。本 skill 与 Suncrow 无关；只用自有测试账号的令牌做无害验证，不伪造或重放他人令牌。

## 与相邻 skill 的分工

- `identity-sso-review`：IdP 与应用注册层的 OIDC / SAML 联邦配置；本 skill 深入令牌本身的结构、校验与生命周期。
- `web-authz-review` / `api-security`：应用授权与接口测试；本 skill 提供令牌校验视角的检查项与结论，不重复越权测试。
- `crypto-secrets-review`：签名密钥与共享密钥的存放、轮换体系；本 skill 关注令牌验证如何使用这些密钥（`kid`、JWKS、轮换兼容）。
- `codeaudit`：从源码追踪可控输入到 sink；本 skill 聚焦令牌校验代码路径本身。

## 授权与安全边界

- **需要**：被测系统与令牌类型（ID / 访问 / 刷新令牌）、仅使用你自己的测试账号、允许的验证方式（静态代码 / 配置 / 自有令牌的无害篡改测试）、时间窗与联系人。
- 只用**自己的测试账号**签发的令牌；不截获、不重放、不伪造真实用户令牌；不尝试绕过生产认证去访问他人数据。
- 验证算法/声明缺陷时，用自有令牌做最小化实验（例如把 `alg` 改为 `none` 或改动一个声明）并观察服务端是否拒绝；遇到放行立即停止，只保留最小证据并通知授权方。
- 报告里不粘贴完整令牌、密钥、JWKS 私钥材料；只保留结构、打码片段与哈希。

## Workflow

1. **令牌画像**
   - 列出令牌种类与用途：ID token、访问令牌、刷新令牌、会话 cookie、服务间令牌。
   - 记录签发方、受众、消费者、签名算法、有效期、是否可撤销、存储位置（HttpOnly cookie / 内存 / localStorage / 文件）与传输方式。

2. **结构与载荷**
   - 解码（不信任内容）：header（`alg`、`kid`、`typ`、`jku`、`x5u` 等）、payload 声明、签名长度。
   - 载荷是否放了不应暴露的数据（PII、内部角色、密钥）；令牌大小与膨胀风险。

3. **验证逻辑评审**（检查项见 [`references/jwt-review-checklist.md`](references/jwt-review-checklist.md)）
   - 算法：是否**显式白名单**允许的算法；是否拒绝 `none`；是否按密钥类型校验（防止把公钥当 HMAC 密钥之类的算法混淆）。
   - 顺序：先验签再用声明；错误处理失败即拒绝（不吞异常）。
   - 密钥选择：`kid` 查找是否在可信密钥集合内；是否接受 header 中指定的远程密钥地址（`jku` / `x5u`）；JWKS 缓存与轮换是否兼容。
   - 声明校验：`iss`、`aud`、`exp`、`nbf`、`iat`（时钟偏移策略）、`typ`；受众是否精确匹配；是否校验令牌用途（ID token 不能当访问令牌用）。
   - 是否校验 `crit` 等扩展头；解析器是否允许重复键、超大载荷。

4. **生命周期与撤销**
   - 有效期是否足够短；刷新令牌是否旋转（一次性、检测重放）；登出 / 改密 / 权限变更后是否失效。
   - 撤销机制：黑名单 / 令牌版本 / 会话存储；无状态令牌如何接受「无法即时撤销」的取舍。
   - 发送方约束（若需要）：mTLS、DPoP 等（只写概念与配置建议，不展开实现细节）。

5. **存储与传输**
   - 浏览器存储：HttpOnly + Secure + SameSite cookie 与 localStorage / sessionStorage 的取舍；XSS 可读性；跨站请求携带方式。
   - 服务端 / 移动端存储：是否进密钥库；是否出现在 URL、日志、Referer、错误信息中。
   - 密钥强度与用途隔离：HS 共享密钥长度与是否泄露；RS / ES 密钥长度；签名密钥与加密密钥是否分离（深入交 `crypto-secrets-review`）。

6. **验证与建议**
   - 用自有测试账号做最小验证：过期令牌、错误受众、错误签发者、篡改签名、改算法、重复 `kid`；记录每种情况的响应。
   - 每条发现写：位置（代码 / 配置 / 行为）、状态、前提、影响、证据、修复。
   - 建议：算法白名单、拒绝 `none` 与不可信 `jku`、严格声明校验、短有效期 + 刷新轮换、可撤销设计、安全存储、密钥轮换计划。

## Evidence and Uncertainty

- 证据引用：代码 `file:line`、配置片段、令牌 header / payload 结构（打码）、验证请求与响应摘要、时间。
- 区分 `已确认（证据: …）`（源码或自有令牌行为证实）与 `假设（待验证）`（如「若攻击者能拿到公钥则可混淆」）；无法测试写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 「用了 JWT」不是问题也不是结论；结论必须落到具体校验缺失与可达影响。
- 不编造算法名、`kid`、密钥长度或响应内容。

## Verification

- [ ] 令牌种类、用途、签发方 / 受众、有效期、存储与传输方式已记录。
- [ ] 算法白名单、拒绝 `none`、验证顺序、`kid` / JWKS 处理、不可信 header 密钥来源均检查。
- [ ] 标准声明（`iss` / `aud` / `exp` / `nbf` 等）与用途校验均有结论。
- [ ] 生命周期、刷新轮换、撤销、存储与日志泄露面已检查或标 `不适用`。
- [ ] 仅用自有测试账号做验证，并记录了每种测试的响应；未接触他人令牌。
- [ ] 报告不含完整令牌、密钥或私钥材料。

## 可执行检查（离线脚本）

[`scripts/check_jwt_config.py`](scripts/check_jwt_config.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地源码 / 配置中的 JWT 校验参数，不签发、不解码、不验证令牌。

```bash
python skills/crypto-jwt-review/scripts/check_jwt_config.py --path ./src
python skills/crypto-jwt-review/scripts/check_jwt_config.py --path auth.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合调用链与库的默认行为人工确认；单元测试 `tests/test_check_jwt_config.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/jwt-review-checklist.md`](references/jwt-review-checklist.md) — 算法、密钥、声明、生命周期、存储与自有令牌验证的逐项检查表与发现模板。

外部参考（概念映射，以官方最新版本为准）：

- RFC 7519 JSON Web Token — <https://datatracker.ietf.org/doc/html/rfc7519>
- RFC 8725 JWT Best Current Practices — <https://datatracker.ietf.org/doc/html/rfc8725>
- OAuth 2.0 Security Best Current Practice — <https://datatracker.ietf.org/doc/html/rfc9700>
- OWASP JWT Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/JSON_Web_Token_for_Java_Cheat_Sheet.html>

## 维护信息

- 可执行层：`scripts/check_jwt_config.py` 自研离线只读脚本；单元测试 `tests/test_check_jwt_config.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；RFC 与 OWASP 文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
