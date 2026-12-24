# OAuth / OIDC 客户端与 Scope：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含开放重定向利用、token 截取、scope
提升、PKCE 降级或密码喷射步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行能力的
agent 按授权范围执行。

## 1. 只读材料

- 授权服务器只读导出：客户端注册（client id、类型、grant、redirect URI、scope、token 策略）、
  scope 定义、同意策略、会话与 token 策略、审计配置。
- 应用配置（脱敏）：OAuth 客户端配置、回调路由、state / nonce / PKCE 实现位置、scope 请求
  清单、token 存储位置。
- IdP 管理导出：dynamic registration 设置、introspection / revocation 端点认证、CORS、证书。
- 记录每份材料的来源、版本 / commit 或哈希、导出时间（UTC）与覆盖租户 / 客户端。

## 2. 最小 JSON 姿态导出

```json
{
  "client_id": "web-app",
  "environment": "production",
  "client_type": "confidential",
  "token_endpoint_auth_method": "private_key_jwt",
  "client_secret_storage": "vault",
  "grants": {
    "enabled": ["authorization_code", "refresh_token"],
    "implicit_enabled": false,
    "password_grant_enabled": false,
    "client_credentials_enabled": false
  },
  "redirect": {
    "uris": ["https://app.example/callback"],
    "exact_match": true,
    "wildcards": false,
    "http_allowed": false,
    "localhost_allowed": false,
    "open_redirect": false
  },
  "pkce": {"required": true, "method": "S256", "plain_allowed": false},
  "tokens": {
    "access_token_lifetime_seconds": 900,
    "refresh_token_lifetime_days": 30,
    "refresh_token_rotation": true,
    "reuse_detection": true,
    "id_token_lifetime_seconds": 300,
    "dpop_required": true,
    "mtls_bound": true
  },
  "scopes": {
    "default": ["openid", "profile"],
    "allowed": ["openid", "profile", "email", "read:orders"],
    "wildcard_scopes": false,
    "admin_scope_requestable": false,
    "scope_minimization": true,
    "offline_access_requires_consent": true,
    "consent_required": true,
    "unvalidated_scope_passthrough": false
  },
  "client_registration": {
    "dynamic_registration_enabled": false,
    "client_secret_required": true,
    "client_secret_expiry_days": 90
  },
  "endpoints": {
    "authorization_tls": true,
    "token_tls": true,
    "userinfo_tls": true,
    "introspection_public": false,
    "cors_wildcard": false
  },
  "audit": {
    "token_issuance_logged": true,
    "refresh_reuse_logged": true,
    "client_changes_logged": true
  }
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | IdP / 客户端导出明确显示 | `implicit_enabled=true`、redirect URI 含 `*` |
| 已确认（配置仓库） | 应用配置 / 代码位置明确 | `pkce.required=false`、scope 请求含 `admin` |
| 推断（待验证） | 由平台默认值 / 客户端类型推断 | SPA 是否强制 PKCE 取决于 IdP 策略 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 未导出的第三方客户端、未读取的 scope 定义 |

## 4. 优先级口径

- **高**：implicit / password grant、redirect 通配 / 明文 HTTP / 开放重定向、PKCE 缺失、
  client secret 明文、confidential 客户端无 secret / `token_endpoint_auth_method=none`、
  通配 / 管理 scope 可请求、未校验 scope 透传、introspection 公开、端点无 TLS。
- **中**：loopback 生产可用、PKCE plain、secret 无过期、access token > 1h、refresh 无轮换 /
  无重用检测 / > 90 天、无发送方约束、默认 scope 过宽、offline_access 无同意、consent 关闭、
  动态客户端注册开启、CORS 通配。
- **低**：ID token > 1h、scope 最小化关闭、审计缺失。
- **info**：字段缺失或未知（`OAUTH-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| implicit / password grant | 迁移到 authorization code + PKCE；下线旧客户端并通知集成方 | 导出 grant 清单；确认旧流程被拒绝 |
| redirect URI 过宽 | 改为 HTTPS 精确匹配的注册表；禁止通配、开放重定向与生产 loopback | 导出 redirect URI 清单；回归登录流程（授权环境内） |
| PKCE 缺失 / plain | 在 IdP 策略强制 `S256`；客户端升级 SDK 与授权请求 | 导出策略；确认无 challenge 的授权请求被拒绝 |
| client secret 明文 / 无过期 | 迁移到密钥管理系统 / `private_key_jwt`；设置到期与轮换；吊销旧 secret | 检查配置仓库与导出；确认旧 secret 失效 |
| token 生命周期过长 / 无轮换 | 缩短 access token，refresh 轮换 + 重用检测；启用 DPoP / mTLS | 导出 token 策略；抽查刷新行为（授权环境内） |
| scope 过宽 / 透传 | 建立每客户端 allowlist；移除通配与管理 scope；服务器侧过滤请求 scope | 导出 scope 配置；检查同意页与实际签发 token 的 scope |
| 审计缺失 | 对 token 签发、刷新重用、客户端 / secret 变更写审计并接入告警 | 导出审计配置；在授权环境触发测试事件确认落盘 |

## 6. 回归与报告

- 修复后按同一导出模板重跑
  `check_oauth_scope_posture.py --input <export> --json --fail-on high`，对比候选差异；
- 回归矩阵：缺口 id、客户端别名、修复提交 / 配置变更、验证方式、验证时间（UTC）、结果、遗留风险；
- 报告中写清未覆盖的客户端 / 租户、未导出的 IdP 策略与 `UNVERIFIED` 项。
