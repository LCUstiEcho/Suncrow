# gRPC 安全评审检查表（gRPC review checklist）

逐项记录：服务 / 环境、字段原始值、证据来源（文件:行 / 配置键 / 部署清单）、UTC 时间。
未知写 `UNVERIFIED`；不要把「未导出」当作「已关闭」。

## 1. 范围与清单

- [ ] 服务名、环境、语言 / 框架（grpc-go / Java / Python / .NET / Node 等）、部署形态（Pod / VM / 网关）。
- [ ] 监听端口与暴露范围（公网 / 内网 / localhost / 服务网格）；是否经 grpc-web 网关。
- [ ] 服务清单（proto `service`）与方法清单；高风险方法（管理、导出、删除、令牌、权限、计费）。
- [ ] 内置服务：reflection、health、channelz、admin、debug、grpcui。

## 2. 传输安全

| 检查项 | 安全基线 | 规则 id |
|:---|:---|:---|
| TLS | 对外与跨服务监听启用 | `GRPC-PLAINTEXT-TRANSPORT` |
| 明文监听 | 无，或仅本地受控 sidecar | `GRPC-PLAINTEXT-TRANSPORT` |
| 最低 TLS 版本 | 1.2 及以上（按合规与官方矩阵） | `GRPC-TLS-WEAK-VERSION` |
| mTLS | 服务间认证优先 required | `GRPC-MTLS-DISABLED` / `GRPC-CLIENT-CERT-OPTIONAL` |
| 客户端 CA | `required` 时必须配置并轮换 | `GRPC-CLIENT-CA-MISSING` |

- [ ] 证书链、主机名、续期、私钥保护交 `crypto-tls-review`；记录其结论链接。
- [ ] 服务网格 / sidecar 终止 TLS 时，确认内部段是否仍有明文监听及其边界。

## 3. 认证与授权

- [ ] unary 拦截器启用（`auth.interceptor_enabled` / `unary_interceptor`）。
- [ ] stream 拦截器启用（`stream_interceptor`）；不要只保护 unary。
- [ ] 方法级授权（`method_authorization`）：角色 / scope / 资源归属 / 租户边界。
- [ ] 匿名方法白名单（`anonymous_methods`）逐项评审、最小化、集中登记；只允许登录 / 健康等必要方法。
- [ ] 授权决策在服务端完成；不信任请求体 / metadata 中的角色、租户、权限字段。
- [ ] 与 `crypto-jwt-review` / `identity-sso-review` 核对令牌校验（签名、受众、过期、撤销）。
- [ ] 服务间调用使用独立身份与最小权限账号；不共享长期静态令牌。

## 4. 内置服务与管理面

- [ ] reflection 生产关闭，或启用且强制认证（`GRPC-REFLECTION-UNAUTHENTICATED`）。
- [ ] health 不对公网开放，或由受控探针访问（`GRPC-HEALTH-PUBLIC`）。
- [ ] admin / channelz / debug / grpcui 仅内网、强认证、审计（`GRPC-ADMIN-EXPOSED`）。
- [ ] 测试 / 调试服务（evacuation、CSDS、调试 RPC）不进入生产注册表。

## 5. 资源上限与健壮性

| 检查项 | 安全基线 | 规则 id |
|:---|:---|:---|
| 最大接收消息 | 明确上限，≤ 合理业务需要（脚本阈值 64 MiB） | `GRPC-MESSAGE-SIZE-UNBOUNDED` |
| 最大发送消息 | 明确上限 | `GRPC-MESSAGE-SIZE-UNBOUNDED` |
| 最大并发流 | 正整数上限 | `GRPC-CONCURRENCY-UNBOUNDED` |
| Deadline | 服务端 / 网关强制超时 | `GRPC-DEADLINE-UNENFORCED` |
| Keepalive | 最小间隔 ≥ 60s，禁止无条件 permit-without-stream | `GRPC-KEEPALIVE-AGGRESSIVE` |
| 速率限制 | 启用（按调用者 / 方法 / 租户） | `GRPC-RATE-LIMIT-DISABLED` |

- [ ] 反射 / 健康 / 管理服务同样受上限与限流约束。
- [ ] 超时与重试策略不会放大下游压力；幂等与去重已评估。

## 6. grpc-web、错误与日志

- [ ] grpc-web 仅经受控网关暴露；CORS 允许列表收窄，禁止 `*` + credentials
      （`GRPC-WEB-CORS-WILDCARD-CREDENTIALS`）。
- [ ] 预检与凭据头处理正确；不反射任意 Origin。
- [ ] 生产错误不返回堆栈、内部地址、SQL / 上游细节（`GRPC-ERROR-DEBUG-PRODUCTION`）。
- [ ] RPC 审计日志启用（`GRPC-AUDIT-LOG-DISABLED`）：调用者、方法、结果、耗时、关联 ID；日志脱敏。
- [ ] 不记录令牌、密码、完整敏感请求体。

## 7. proto 检查

- [ ] `service` / `rpc` 清单与注册表一致；无未预期的调试 / 内部服务。
- [ ] 对敏感命名（admin / debug / export / dump / delete / token / permission / role / billing 等）
      逐项核对服务端授权实现。
- [ ] rpc 体中的 auth-like option 只作线索；最终以拦截器 / 网关策略为准（`GRPC-PROTO-*` 仅 info）。
- [ ] 注释中的「需要认证」不算配置证据；必须找到实现或部署策略。

## 8. 证据记录模板

```text
服务 / 环境 / 框架：
字段：原始值或脱敏摘要
功能理由：
证据来源：配置文件:行 / 部署清单 / 源码片段 / 导出字段
时间（UTC）：
判定：已确认 / 导出推断 / 假设（待验证）/ UNVERIFIED
规则 id（如有）：
说明：
```
