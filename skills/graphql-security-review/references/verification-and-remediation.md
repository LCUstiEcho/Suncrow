# GraphQL 姿态验证与修复

本 reference 配合 `graphql-security-review` 使用。目标是把 schema / 配置导出变成**可复核证据、
可排序风险和可回归的修复**，而不是把静态命中直接当成漏洞结论。

## 1. 证据格式

每条记录至少包含：

```text
service: <服务名>
endpoint / environment: <端点或逻辑名 / production|staging|dev>
schema_version: <registry 版本 / commit / SDL 哈希；未知写 UNVERIFIED>
evidence_source: <本地文件 / 配置导出 / resolver 代码路径 / 管理面只读导出>
observed_at_utc: <ISO-8601 UTC>
field_or_control: schema.introspection.enabled / query.max_depth / authorization.field_level
observed_value: <原始值或脱敏摘要>
status: 已确认（证据: …） | 假设（待验证） | UNVERIFIED | UNABLE TO CITE
impact: <仅描述业务与授权影响，不写利用 payload>
remediation_owner: <团队 / 角色>
verification: <静态检查、单测或授权隔离环境中的低影响回归>
```

### 1.1 证据分级

- **已确认**：本地导出或代码路径能直接证明，例如 `authorization.field_level: false`、
  `transport.mutations_over_get: true`、`cors_origins: ["*"]` 且 `cors_credentials: true`。
- **假设（待验证）**：SDL 只有字段名，没有 directive；或管理面显示开关但未确认网关 / middleware
  是否覆盖。必须写清缺少哪份证据。
- **UNVERIFIED / UNABLE TO CITE**：没有导出、文件过期、配置被环境变量覆盖、resolver 行为未知。
  不要用默认值猜测，更不要把「没看到」写成「关闭」。

## 2. 最小 JSON 姿态导出示例

脚本接受扁平和嵌套键；生产评审建议提供完整字段，避免只得到 `GQL-INCOMPLETE-POSTURE`。

```json
{
  "service": "orders-graphql",
  "environment": "production",
  "schema_version": "orders-2026-12-23",
  "schema": {
    "introspection": {
      "enabled": true,
      "requires_auth": true,
      "public": false
    },
    "playground": {
      "enabled": false
    }
  },
  "query": {
    "max_depth": 12,
    "max_complexity": 1000,
    "static_cost_accounts_for_lists": true,
    "max_aliases": 20,
    "execution_timeout_ms": 5000
  },
  "request": {
    "batching": {
      "enabled": true,
      "max_batch_size": 5
    },
    "rate_limit": {
      "enabled": true
    },
    "persisted_queries_required": true
  },
  "authorization": {
    "field_level": true,
    "mutation_level": true,
    "object_level": true,
    "multi_tenant": true,
    "tenant_scoped": true,
    "sensitive_fields": ["User.email"],
    "sensitive_fields_guarded": true
  },
  "transport": {
    "cors_origins": ["https://app.example"],
    "cors_credentials": true,
    "cookie_auth": true,
    "csrf_protection": true,
    "mutations_over_get": false
  },
  "subscriptions": {
    "enabled": true,
    "auth_required": true,
    "origin_validation": true,
    "max_connections": 10
  },
  "errors": {
    "debug": false,
    "stacktraces": false
  },
  "uploads": {
    "enabled": true,
    "max_bytes": 5242880,
    "allowed_types": ["image/png"]
  }
}
```

这只是示例，不是对所有框架默认值的断言。每个值都应来自对应版本的导出或代码证据；示例中的
服务名、域名、字段路径与上限均为占位符。

## 3. 候选排序

建议先用证据强度过滤，再按影响排序：

1. **高**：显式关闭 field / object / mutation / tenant 授权；敏感字段标为 public；wildcard CORS
   与 credentials 同时启用；Mutation 允许 GET；订阅无鉴权或跨租户事件泄露。
2. **中**：depth / complexity / batching / rate limit / timeout 无有效正数上限；CSRF 在 cookie
   认证下关闭；生产 debug 错误；上传无大小或类型约束； introspection / playground 的公开暴露。
3. **低**：alias / persisted query 未强制；订阅连接数无上限；命名可疑但尚未证明 resolver
   行为的 SDL 字段。
4. **info**：SDL 没有声明授权 directive、flexible scalar 提示、姿态字段缺失。

级别不是漏洞评级本身；如要写 CVSS、业务影响或 SLA，交 `vuln-triage` / `pentest-report`。
不得为了升级而虚构可利用链路。

## 4. 根因修复模式

### 4.1 授权

- 在统一执行层默认拒绝：认证上下文缺失直接拒绝；字段、对象、关系与 mutation 各自有明确 guard。
- tenant 从服务端身份推导，忽略用户可控的 tenant / role 变量；列表、聚合、导出、缓存与事件都
  复用同一 tenant predicate。
- 对隐藏字段、deprecated 字段与新建字段设置默认策略；新增 schema 字段若未声明授权配置则不能
  发布。schema directive 只是声明，必须测试实际 middleware 是否执行。
- 对敏感字段做返回层 allowlist 与日志 / tracing 脱敏；不要只在客户端隐藏。

### 4.2 查询成本与可用性

- 在网关 / 执行器强制正数 depth、复杂度 / cost、alias、timeout、请求体与 batch 上限；成本模型
  计入列表分页乘数、fragment 展开、alias 与接口 / 联合分支。
- 对匿名、普通用户、管理员与服务账号分别设置限流与并发预算；batching 逐条授权并共享总成本。
- 生产启用 persisted query / operation allowlist 时，明确客户端版本兼容、发布和回滚流程。
- 用单元测试与隔离压测验证阈值和拒绝路径；不要对生产发高成本查询来「确认」限制。

### 4.3 传输、浏览器与订阅

- CORS 使用精确 origin allowlist；wildcard 与 credentialed request 不能组合。
- cookie 认证时启用 CSRF token 或等价的 Origin / Fetch Metadata 校验；只允许只读 operation 走 GET。
- WebSocket / SSE 在握手和每个 operation 校验当前身份；权限撤销或 token 过期时断开或拒绝后续
  事件；发送前按订阅者重新做对象 / 租户过滤。
- 限制连接数、订阅数、消息频率、事件大小与背压；记录异常但不记录完整敏感变量。

### 4.4 上传、错误与暴露面

- 上传设置正数大小上限与媒体类型 allowlist，存储与业务数据隔离并限制访问生命周期。
- 生产错误隐藏 stack trace、resolver / 数据源细节；保留 correlation id 供受控排障。
- introspection 与 playground 默认关闭或仅管理员可用；确有开发需要时使用独立环境与认证。
- 建立 schema diff、owner、评审、监控与应急开关；修复后更新基线导出，避免配置回退。

## 5. 回归验证矩阵

| 控制 | 离线 / 静态验证 | 授权动态验证（如需要） |
|:---|:---|:---|
| field / object / tenant 授权 | schema directive、middleware、resolver 代码与配置导出 | 隔离环境用测试账号做低影响正常 operation |
| mutation 授权 / CSRF / GET | 配置字段、HTTP 方法允许列表、浏览器测试 | 自有测试账号验证拒绝路径；不做生产探测 |
| depth / complexity / batch | 执行器配置、单测、合成 schema 成本计算 | 仅在隔离压测环境验证拒绝阈值 |
| CORS / cookies | 精确 origin、credentials、SameSite / CSRF 策略 | 自有浏览器与测试 origin 验证 |
| subscriptions | 握手与 operation 鉴权代码、Origin / 连接上限 | 测试客户端验证撤销与租户过滤 |
| uploads / errors / logging | 大小、类型、错误配置、日志脱敏规则 | 测试文件与受控错误路径 |

动态步骤必须由授权方执行，且避免高成本、洪泛或生产写入。本仓库脚本始终只做本地离线解析。

## 6. 交付模板

```markdown
## GraphQL 安全姿态评审

- 服务 / 端点：
- 环境：
- schema 版本 / 哈希：
- 授权范围与证据时间（UTC）：
- 未确认项：

### 姿态矩阵

| 控制 | 期望 | 实际 / 证据 | 状态 | 风险 | 修复 |
|:---|:---|:---|:---|:---|:---|

### 候选 finding

#### GQL-…

- 字段 / 证据：
- 状态：已确认 / 假设 / UNVERIFIED
- 影响：
- 根因：
- 修复：
- 回归验证：
- 负责人 / 复核时间：

### 排除与误报

- 候选：
- 排除依据：
- 仍缺少的证据：
```

## 7. 完成标准

- [ ] 高 / 中候选均有原始证据、影响说明、根因修复与回归验证。
- [ ] `UNVERIFIED` 项有 owner 与补证时间，没有被写成安全或漏洞。
- [ ] schema / 配置修复已通过离线检查；动态验证只发生在明确授权的环境。
- [ ] 输出未包含 token、Cookie、真实 PII、生产查询变量、攻击 payload 或机器绝对路径。
