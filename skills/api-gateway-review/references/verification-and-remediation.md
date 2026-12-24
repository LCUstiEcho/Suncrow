# API 网关与 WAF：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含 WAF 绕过 payload、请求走私序列、
JWT 伪造或鉴权绕过步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行能力的 agent
按授权范围执行。

## 1. 只读材料

- 网关路由表导出：路由、方法、认证 / 授权策略、上游、超时、重试、限流、CORS、头部改写。
- 声明式配置：Ingress / Gateway API / Kong / APISIX / Envoy / NGINX / Traefik 配置（脱敏）。
- WAF 策略导出：引擎模式、托管规则集与版本、paranoia level、bypass / exclusion、body 检查、
  test-mode 路径、自定义规则。
- 管理面 / 运维导出：admin API 监听与认证、debug / metrics 端点、日志配置、证书清单。
- 记录每份材料的来源、版本 / commit 或哈希、导出时间（UTC）与覆盖环境。

## 2. 最小 JSON 姿态导出

```json
{
  "gateway": "edge-gateway",
  "environment": "production",
  "routes": [
    {
      "name": "orders",
      "path": "/api/orders/*",
      "methods": ["GET", "POST"],
      "auth_required": true,
      "public": false,
      "upstream_tls": true,
      "upstream_verify": true,
      "request_timeout_seconds": 30,
      "retry_enabled": false,
      "body_inspection": true
    }
  ],
  "default_policy": {
    "deny_by_default": true,
    "auth_required": true,
    "upstream_tls": true,
    "upstream_verify": true
  },
  "waf": {
    "enabled": true,
    "mode": "block",
    "managed_rulesets": ["owasp-crs"],
    "paranoia_level": 2,
    "body_inspection": true,
    "bypass_paths": [],
    "test_mode_paths": []
  },
  "admin_api": {"enabled": true, "public": false, "auth_required": true, "bound_localhost": true},
  "tls": {"min_version": "TLS1.2", "hsts": true, "tls_redirect": true, "client_cert_forwarding": "verified"},
  "limits": {
    "rate_limit_enabled": true,
    "rate_limit_per_route": true,
    "max_body_bytes": 1048576,
    "max_header_bytes": 16384,
    "connection_limit": 1000
  },
  "headers": {
    "trust_x_forwarded_for": false,
    "trusted_proxies": ["10.0.0.0/8"],
    "strip_client_identity_headers": true,
    "cors_wildcard": false,
    "cors_credentials_wildcard": false
  },
  "upstream": {"tls_verify": true, "ssrf_allowlist": true, "host_header_override": false},
  "auth": {
    "jwt_verify": true,
    "jwt_audience_checked": true,
    "jwt_issuer_checked": true,
    "jwt_expiry_checked": true,
    "jwt_alg_confusion_protected": true,
    "api_key_in_query": false
  },
  "logging": {"access_log_enabled": true, "log_authorization": false, "log_cookies": false, "log_body": false},
  "deployment": {"debug_endpoints": false, "metrics_public": false}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 网关 / WAF 导出明确显示 | 路由 `auth_required=false`、`waf.mode=detect` |
| 已确认（配置仓库） | 声明式配置 / 插件顺序明确 | Ingress 未配置 auth 插件、CORS 含 `*` |
| 推断（待验证） | 由默认值 / 版本推断 | 默认是否会落到 catch-all 上游 |
| `UNVERIFIED` | 未导出、无权限或字段为 unknown | 云 WAF 托管规则、未导出的插件 |

## 4. 优先级口径

- **高**：非 public 路由无认证、public 路由可写 / 暴露管理路径、默认允许、上游明文或跳过证书
  校验、WAF 关闭或仅 detect、管理 API 公开 / 无认证、客户端证书转发未经验证、CORS credentials
  + 通配、JWT audience / issuer / 算法校验缺失、上游 TLS 全局跳过、无上游 allowlist、XFF 信任
  无边界、日志记录凭据 / body。
- **中**：通配方法、上游校验关闭、超时缺失、写重试、WAF 无托管规则 / bypass / 生产 test-mode /
  不检查 body、管理 API 非本地绑定、TLS < 1.2、无 TLS redirect、身份头未剥离 /
  CORS 通配、请求体 / 头部上限缺失、JWT expiry 未校验、API key 进 query、Host 覆盖、debug /
  metrics 公开。
- **低**：写路由关闭 body 检查、WAF paranoia < 2、HSTS / 访问日志缺失、未逐路由限流、连接数
  上限缺失。
- **info**：字段缺失或未知（`GW-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| 路由鉴权缺失 / public 敏感路由 | 默认 deny；逐路由启用认证 / 授权；public 路由仅保留只读探针，移除管理与写路径 | 重新导出路由表；用授权环境验证未认证请求被拒绝 |
| 默认允许 / 通配方法 | 配置 catch-all 拒绝；路由方法显式列出；按需拆分路由 | 导出路由与策略；检查未匹配路径返回 404/403 |
| 上游明文 / 跳过校验 | 上游改 HTTPS，配置可信 CA 与主机名校验，启用 mTLS | 导出上游配置；确认 `insecureSkipVerify=false` |
| WAF detect / 无规则 / bypass | 切到 block，启用 CRS 并提升 paranoia，清理 bypass 与生产 test-mode，开启 body 检查 | 导出 WAF 策略；在授权环境用已知良性 / 恶意样例（不冲击生产）验证拦截与误报 |
| JWT 校验不完整 | 固定允许算法、校验 issuer / audience / exp / nbf，使用 JWKS 并缓存 | 导出插件配置；在授权环境用测试 token 验证拒绝 |
| CORS / 身份头 / XFF | CORS 精确来源；剥离客户端身份头；仅信任明确代理 CIDR 的 XFF | 导出配置；在授权环境检查响应头与上游收到的头 |
| 管理 API / debug 暴露 | 绑定 localhost / 管理网络，启用认证与审计，关闭 debug / 公开 metrics | 导出监听配置；从数据面确认不可达 |
| 日志含敏感信息 | 关闭 Authorization / Cookie / body 记录，增加脱敏规则；访问日志投递受保护存储 | 导出日志配置；抽查脱敏后的样例 |

## 6. 回归与报告

- 修复后按同一导出模板重跑
  `check_api_gateway_posture.py --input <export> --json --fail-on high`，对比候选差异；
- 回归矩阵：缺口 id、路由 / 策略、修复提交或配置变更、验证方式、验证时间（UTC）、结果、遗留风险；
- 报告中写清未覆盖的路由、插件、WAF 托管规则与 `UNVERIFIED` 项。
