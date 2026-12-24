# WebSocket / 实时接口：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含建立连接、发送消息、洪泛、压缩预言机
或跨站利用步骤。动态验证只在明确授权且隔离的环境中进行，且由具备执行能力的 agent 按授权范围
执行。

## 1. 只读材料

- 服务端配置导出：框架配置、路由 / 消息映射、鉴权与授权中间件、消息 schema、限流与队列参数。
- 网关 / 代理导出：Ingress、Nginx、Envoy、API Gateway、负载均衡的 Upgrade 路径、超时、粘性
  会话、WAF 与限流配置。
- 代码与元数据：握手处理器、订阅处理器、广播路径、token 校验、角色 / 租户解析代码位置。
- 运维导出：审计日志配置、监控指标、发布窗口、负责人。
- 记录每份材料的来源、版本 / commit 或哈希、导出时间（UTC）与覆盖环境。

## 2. 最小 JSON 姿态导出

```json
{
  "service": "notifications-ws",
  "environment": "production",
  "transport": {
    "tls_required": true,
    "allow_plaintext_ws": false,
    "scheme": "wss",
    "origin_check": true,
    "allowed_origins": ["https://app.example"],
    "cookie_auth": true,
    "csrf_protection": true,
    "token_in_query_string": false
  },
  "auth": {
    "handshake_auth_required": true,
    "anonymous_allowed": false,
    "auth_on_each_message": true,
    "token_expiry_enforced": true,
    "reauth_on_role_change": true,
    "revocation_check": true
  },
  "authorization": {
    "channel_level": true,
    "object_level": true,
    "multi_tenant": true,
    "tenant_scoped": true,
    "broadcast_filtered": true,
    "wildcard_subscriptions": false
  },
  "limits": {
    "max_connections_per_user": 5,
    "max_subscriptions_per_connection": 50,
    "max_message_bytes": 65536,
    "messages_per_second": 20,
    "heartbeat_timeout_seconds": 30,
    "idle_timeout_seconds": 120,
    "backpressure_limit": 1000,
    "compression_enabled": false
  },
  "messaging": {
    "message_type_allowlist": true,
    "schema_validation": true,
    "deserialization_safe": true,
    "serialization_format": "json"
  },
  "errors": {"debug": false, "stacktraces": false},
  "observability": {"audit_logging": true, "log_payloads": false},
  "deployment": {"dev_endpoints_in_production": false},
  "proxy": {"edge_rate_limit_enabled": true}
}
```

- 只导出控制布尔值、阈值与后端名；**不要**导出真实 token、Cookie、消息体或用户 PII。
- 每个字段的值必须来自可核对的配置 / 代码；不知道就留空或写 `unknown`，脚本会报
  `WS-INCOMPLETE-POSTURE`，而不是把它当安全。
- 多端点可导出为 JSON 数组、`{"services": [...]}` 包装或 JSONL 每行一条记录。

## 3. 证据与不确定度

| 状态 | 用法 |
|:---|:---|
| `已确认（证据: …）` | 有导出字段、代码位置或配置行直接支持，例如 `origin_check=false`（`ws.json:transport.origin_check`） |
| `假设（待验证）` | 由框架默认值、相邻配置或业务模型推断，尚未拿到导出 |
| `UNVERIFIED` | 导出没有该字段，且无代码 / 文档可核对 |
| `UNABLE TO CITE` | 无法取得任何可引用来源；不得写成结论 |

规则输出是启发式候选：`origin_check` 缺失可能由网关统一处理；`compression_enabled=true` 只是
提示评审压缩侧信道，不等于可被利用。不要编造配置文件行号、规则命中或动态结果。

## 4. 规则与定级口径

| 主题 | 规则 | 默认级别 |
|:---|:---|:---|
| 握手认证 / 匿名 / CSWSH / 消息级授权 | `WS-HANDSHAKE-AUTH-MISSING`、`WS-ANONYMOUS-ACCESS`、`WS-CSRF-PROTECTION-MISSING`、`WS-MESSAGE-AUTH-MISSING`、`WS-ORIGIN-CHECK-DISABLED` | high |
| 频道 / 对象 / 租户 / 广播 | `WS-CHANNEL-AUTHZ-MISSING`、`WS-OBJECT-AUTHZ-MISSING`、`WS-TENANT-ISOLATION-MISSING`、`WS-BROADCAST-UNFILTERED` | high |
| 传输 / 令牌 / 反序列化 | `WS-PLAINTEXT-TRANSPORT`、`WS-UNSAFE-DESERIALIZATION` | high |
| 令牌进 URL、通配 origin、通配订阅、消息大小 / 速率、过期 / 撤销、调试面、payload 日志 | 对应 `WS-*` 规则 | medium |
| 资源上限、超时、压缩、审计、边缘限流、角色变更 | 对应 `WS-*` 规则 | low |
| 核心字段缺失 | `WS-INCOMPLETE-POSTURE` | info |

定级前先确认：是否生产、是否匿名可达、是否跨租户、是否涉及敏感数据、是否有网关补偿控制。
网关补偿只能降低可能性，不能把明确的配置缺口直接标为「无风险」。

## 5. 优先级矩阵

| 优先级 | 典型组合 |
|:---|:---|
| P0 | 匿名握手 + 广播未过滤；cookie 认证 + 无 CSRF / Origin 校验；多租户 + tenant 未绑定；危险反序列化 |
| P1 | 明文 `ws://`；令牌进 URL；消息级授权缺失；token 过期 / 撤销不生效；无连接 / 消息上限 |
| P2 | 通配 Origin / 通配订阅；压缩与秘密同上下文；消息类型未校验；生产错误泄露；payload 进日志 |
| P3 | 心跳 / 空闲 / 背压 / 审计 / 边缘限流 / 本地开发端点等治理项 |

## 6. 根因修复模式

- **握手默认拒绝**：认证与 Origin 校验放在握手前置，失败即拒绝；允许列表精确匹配 scheme + host。
- **逐消息授权**：每条消息按服务端推导的 `(user, role, tenant, object)` 重新校验；不要信客户端
  字段；角色 / 撤销 / 过期变化时断开或重授权。
- **广播过滤**：事件在投递前按订阅者重新过滤对象与字段，而不是广播后再由客户端隐藏。
- **资源边界**：每用户连接数、每连接订阅数、消息大小、频率、心跳、空闲、队列上限都设正数并
  在超限时显式拒绝 / 断开。
- **安全序列化**：只接受 allowlist 消息类型与 JSON schema；禁止 pickle / 原生 Java / PHP
  unserialize / YAML unsafe load；限制深度与长度。
- **日志与错误**：生产错误只返回 correlation id；审计记录连接 / 订阅 / 敏感操作但不记录
  token 与消息体。
- **代理一致性**：网关与连接层至少一层限流；超时覆盖长连接；WAF 覆盖 Upgrade 路径。

## 7. 回归矩阵

| 用例 | 仅授权隔离环境 | 期望 |
|:---|:---|:---|
| 合法 Origin + 有效令牌握手 | 是 | 连接建立，订阅受角色约束 |
| 跨站 Origin / 无 CSRF 的 cookie 握手 | 是 | 被拒绝 |
| 过期 / 已撤销 token 建立或续用连接 | 是 | 被拒绝或断开 |
| 低权限订阅高权限频道 / 通配符 | 是 | 被拒绝，记录审计 |
| 跨租户读取、发布、广播 | 是 | 不泄露，事件不投递 |
| 超限连接 / 订阅 / 消息大小 / 频率 | 是 | 按策略拒绝或断开，不拖垮服务 |
| 未知消息类型 / 恶意序列化载荷 | 是 | 安全拒绝，无堆栈泄露 |

以上动态用例**不在本 skill 的脚本中执行**，只在获得批准后由执行侧按范围进行。

## 8. 报告模板

```text
Finding: <标题>
服务 / 端点 / 环境: <service / wss://... / prod>
证据: <导出文件:字段=值> / <代码位置> / <UNVERIFIED>
时间（UTC）: <...>
问题: <控制缺口与影响，不写利用步骤>
严重度: <high / medium / low / info>（依据与网关补偿控制）
根因修复: <具体配置 / 代码位置与改法>
回归验证: <离线复核字段 + 授权环境中的无害用例>
负责人 / 期限: <...>
```

收尾检查：报告与导出已脱敏；未建立连接、未发送消息、未修改任何配置；所有 `UNVERIFIED` 项
单列待补；`0 条候选` 只表示未命中规则，不写成「已验证安全」。
