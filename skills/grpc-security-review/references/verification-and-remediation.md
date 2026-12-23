# gRPC 安全：导出、证据、修复与回归（verification and remediation）

本文件给出离线姿态导出的最小字段、proto 启发式说明、证据分级、优先级口径、根因修复模式与回归 /
报告模板。脚本只解析本地文件；不建立连接、不调用 RPC、不发送探测、不修改输入。

## 1. 只读材料与最小化

- **服务端配置**：TLS / mTLS 配置、监听地址、拦截器链、消息上限、并发 / keepalive / 限流配置。
- **部署清单**：Kubernetes / 网关 / 服务网格中 gRPC 服务与端口、CORS、超时与重试策略。
- **源码**：服务注册、方法授权、匿名方法白名单、内置服务（reflection / health / admin）注册。
- **proto**：`service` / `rpc` 与方法上的 option（只读）。
- **脱敏**：不写证书私钥、令牌、内部主机名与真实用户数据；必要时用稳定别名替换。

## 2. 离线 JSON 的最小字段

脚本接受单个对象、对象列表、`{"services": [...]}` / `{"servers": [...]}` / `{"endpoints": [...]}` /
`{"instances": [...]}`，或每行一个对象的 JSONL；`.proto` 文件单独走启发式解析。字段名大小写不敏感，
支持蛇形 / 连字符写法。最小示例见 `scripts/check_grpc_posture.py` 的 docstring。

取值约定：

- `transport.tls_enabled`：缺失 → `GRPC-INCOMPLETE-POSTURE`；`false` → `GRPC-PLAINTEXT-TRANSPORT`；
  `transport.plaintext_listener: true` 同样触发明文规则。
- `transport.tls_min_version`：`1.0` / `1.1` / `TLSv1` 等低于 1.2 的写法触发 `GRPC-TLS-WEAK-VERSION`。
- `transport.client_auth`：`none` / `disabled` / `false` → `GRPC-MTLS-DISABLED`；`optional` /
  `request` → `GRPC-CLIENT-CERT-OPTIONAL`；`required` / `verify` / `true` 视为要求客户端证书；
  若同时 `client_ca_configured: false` → `GRPC-CLIENT-CA-MISSING`。
- `reflection.enabled: true` 且 `requires_auth` 不为 `true` → `GRPC-REFLECTION-UNAUTHENTICATED`。
- `health.public: true` 且启用 → `GRPC-HEALTH-PUBLIC`；`admin` 启用且无认证 / 公开 → `GRPC-ADMIN-EXPOSED`。
- `auth.interceptor_enabled` / `unary_interceptor` 为 `false` → `GRPC-AUTH-DISABLED`；认证启用但
  `stream_interceptor: false` → `GRPC-STREAM-AUTH-MISSING`；`method_authorization: false` →
  `GRPC-METHOD-AUTHZ-MISSING`；`anonymous_methods` 非空 → `GRPC-ANONYMOUS-METHODS`。
- `limits`：消息大小 0 / 负数 / `unlimited` / 大于 64 MiB → `GRPC-MESSAGE-SIZE-UNBOUNDED`；
  最大并发流 0 / 负数 / `unlimited` → `GRPC-CONCURRENCY-UNBOUNDED`；`enforce_deadline: false` →
  `GRPC-DEADLINE-UNENFORCED`；`min_keepalive_ping_ms < 60000` 或
  `permit_keepalive_without_stream: true` → `GRPC-KEEPALIVE-AGGRESSIVE`；`rate_limit_enabled: false` →
  `GRPC-RATE-LIMIT-DISABLED`。
- `web.cors_origins` 含 `*` / `<all_urls>` / `*://*/*` 且 `cors_credentials: true` →
  `GRPC-WEB-CORS-WILDCARD-CREDENTIALS`。
- 生产环境 `errors.debug: true` → `GRPC-ERROR-DEBUG-PRODUCTION`；`logging.audit_enabled: false` →
  `GRPC-AUDIT-LOG-DISABLED`。
- 缺失核心字段（`transport.tls_enabled`、`auth.interceptor_enabled`、`auth.method_authorization`、
  `limits.enforce_deadline`、`limits.max_receive_message_bytes`、`limits.max_send_message_bytes`、
  `limits.max_concurrent_streams`、`limits.rate_limit_enabled`、`logging.audit_enabled`）会输出
  `GRPC-INCOMPLETE-POSTURE`（info）。

## 3. proto 启发式

- 解析 `service Name { ... }` 与其中 `rpc Name(...) returns (...) [ { options } ]`；注释会被剔除。
- rpc 体内出现 auth / authorization / permission / scope / role / policy / acl / jwt / bearer / oauth /
  rbac / abac / guard 等词视为「已标注」。
- 未标注的方法按服务聚合输出 `GRPC-PROTO-AUTH-UNANNOTATED`（info）；服务名或方法名命中敏感词
  （admin / debug / export / dump / delete / token / permission / role / billing 等）时额外输出
  `GRPC-PROTO-SENSITIVE-RPC`（info）。
- **不能据此断言未鉴权**：授权通常在拦截器、网关或外部策略完成；proto 输出只用于确定人工复核重点。

## 4. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认 | 配置 / 源码 / 部署清单明确显示 | `listeners: plaintext` 或 `tls_enabled: false` |
| 导出推断 | 由导出结构或组合推断 | `reflection.enabled` 且无认证要求 |
| 假设（待验证） | 需要人工 / 动态确认 | 某个匿名方法是否真的没有网关策略 |
| UNVERIFIED | 字段缺失或无法核对 | 导出缺少 `stream_interceptor` 字段 |

不编造 TLS 版本、拦截器链、消息上限、并发上限或 CORS 配置；引用框架默认值时注明官方文档版本与日期。

## 5. 优先级矩阵

| 优先级 | 典型条件 | 例子（规则 id） |
|:---|:---|:---|
| P0 / high | 明文传输、认证缺失、管理面暴露、客户端 CA 缺失 | `GRPC-PLAINTEXT-TRANSPORT`、`GRPC-AUTH-DISABLED`、`GRPC-ADMIN-EXPOSED`、`GRPC-CLIENT-CA-MISSING`、`GRPC-WEB-CORS-WILDCARD-CREDENTIALS` |
| P1 / medium | 授权缺口、资源无界、反射未鉴权、错误泄露 | `GRPC-STREAM-AUTH-MISSING`、`GRPC-METHOD-AUTHZ-MISSING`、`GRPC-ANONYMOUS-METHODS`、`GRPC-MESSAGE-SIZE-UNBOUNDED`、`GRPC-CONCURRENCY-UNBOUNDED`、`GRPC-RATE-LIMIT-DISABLED`、`GRPC-REFLECTION-UNAUTHENTICATED`、`GRPC-ERROR-DEBUG-PRODUCTION`、`GRPC-DEADLINE-UNENFORCED`、`GRPC-TLS-WEAK-VERSION`、`GRPC-MTLS-DISABLED` |
| P2 / low | 加固项 | `GRPC-CLIENT-CERT-OPTIONAL`、`GRPC-HEALTH-PUBLIC`、`GRPC-KEEPALIVE-AGGRESSIVE`、`GRPC-AUDIT-LOG-DISABLED` |
| info | 启发式 / 需补证 | `GRPC-PROTO-AUTH-UNANNOTATED`、`GRPC-PROTO-SENSITIVE-RPC`、`GRPC-INCOMPLETE-POSTURE` |

## 6. 根因修复模式

- **明文监听**：启用 TLS 并移除明文监听；只有本地受控 sidecar 例外，且记录边界。
- **认证缺失**：在 unary 与 stream 两条链路都挂载认证拦截器；集中注册、默认拒绝。
- **授权缺失**：实现方法级授权（角色 / scope / 资源归属 / 租户），默认拒绝，匿名白名单集中登记并最小化。
- **反射 / 管理面**：生产关闭 reflection；必须启用时加认证与网络边界；health / channelz / admin 仅内网。
- **资源无界**：设置消息大小、并发流、deadline、keepalive 与速率限制；由网关统一注入超时并限制重试。
- **grpc-web CORS**：按源允许列表配置，禁止 `*` + credentials；校验凭据头与预检。
- **错误与日志**：统一错误模型，生产关闭调试细节；启用审计日志并脱敏。
- **mTLS**：要求客户端证书并配置客户端 CA（含轮换）；过渡期 optional 需登记到期时间。

## 7. 回归与复核

- 修复后重新导出姿态 JSON 并重跑脚本；确认 high / medium 规则不再命中，`GRPC-INCOMPLETE-POSTURE`
  不增加。
- 动态复核（由授权团队在隔离环境执行）：TLS 握手、反射 / 管理面可达性、匿名方法、超大消息、并发与
  keepalive 行为；不在本 skill 的静态脚本范围内。
- 对无法修复的例外记录补偿控制、负责人、到期时间与复审计划。

## 8. 报告模板

```text
## gRPC 安全姿态评审（<服务> / <环境>）
- 范围与证据来源：
- 服务 / 方法 / 内置服务清单：
- 传输与认证矩阵：
- 授权与匿名方法：
- 资源上限 / 网关 / 日志：
- 高风险候选（规则 id / 字段 / 影响 / 证据）：
- 中低风险与加固项：
- 未确认项（UNVERIFIED）：
- 修复计划（根因 / 负责人 / 回归方式 / 复核时间）：
- 脱敏说明：
```
