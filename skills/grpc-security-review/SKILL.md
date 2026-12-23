---
name: grpc-security-review
description: >
  Read-only, evidence-first review of gRPC server security posture and proto definitions: TLS / mTLS
  and client CA, reflection / health / admin / channelz exposure, unary and stream auth interceptors,
  method authorization and anonymous methods, deadline / message-size / concurrency / keepalive /
  rate-limit controls, grpc-web CORS, error leakage, audit logging, and heuristic proto auth
  annotations. Use when assessing gRPC services you own or are authorized to review. Parses local
  JSON exports and .proto files only; never opens a channel, invokes RPCs, or modifies files.
---

# gRPC 服务安全姿态评审（gRPC security posture review）

对自有或已获书面授权的 gRPC 服务做一次**只读、证据优先**的安全姿态评审：从服务端配置、拦截器链、
服务注册代码、proto 定义与网关配置中核对传输安全与 mTLS、反射 / 健康 / 管理面暴露、认证与授权、
资源上限、grpc-web CORS、错误与日志。产出：服务 / 方法清单、原始证据快照、姿态矩阵、风险优先级、
可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 姿态导出与 `.proto` 文件，
不建立 gRPC 连接、不调用任何 RPC（包括 reflection / health / channelz）、不发 CORS / keepalive 探测、
不修改任何文件。

## 与相邻 skill 的分工

- `graphql-security-review`：GraphQL schema / 查询成本 / 授权姿态归它；本 skill 只评 gRPC。
- `api-security`（内置快照）：授权 API 动态测试方法论；本 skill 是 gRPC 配置与 proto 的离线静态评审，
  不替代动态测试。
- `crypto-tls-review`：TLS 套件、证书链与主机名、证书生命周期归它；本 skill 只核对 gRPC 传输是否启用
  TLS / 最低版本 / mTLS 与客户端 CA 配置。
- `identity-sso-review` / `crypto-jwt-review`：OAuth / OIDC / JWT 令牌本身的签发与校验归它们；本 skill
  评 gRPC 拦截器是否挂载、方法级授权与匿名方法清单。
- `network-service-review`：gRPC 端口暴露面归它；本 skill 在已确认暴露后评协议层姿态。
- `web-edge-review`：grpc-web 经代理的请求走私 / 规范化归它；本 skill 只评 grpc-web CORS 凭据组合。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 gRPC 服务与 proto；记录服务名、环境、版本、语言 / 框架、
  证据时间（UTC）。
- **只读采集**：使用仓库源码、服务端配置、部署清单（Kubernetes / 服务网格 / 网关配置）、启动参数、
  管理面导出或人工整理的 JSON 姿态导出；不从未知来源下载 proto 或反射客户端。
- **不主动调用**：不连接 gRPC 端口、不调用 reflection / health / channelz / admin 方法、不发送
  大消息、深并发、恶意 keepalive、CORS 或匿名方法探测；动态验证由授权团队在隔离环境完成。
- **不改配置**：不修改拦截器、授权策略、TLS / mTLS、消息上限、CORS、速率限制或部署清单；修复建议交
  授权方执行。
- **数据最小化**：报告不写证书私钥、令牌、内部主机名与真实用户数据；必要时用稳定别名替换。
- **证据优先**：区分「显式配置」「proto 推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，不要默认安全；
  `0 条候选` 只表示没有命中规则，不表示服务已安全；proto 级别输出只是启发式候选。

## Workflow

1. **范围与服务清单**
   - 列出 gRPC 服务、部署环境、监听端口 / 网关（grpc-web、Envoy、Ingress、服务网格）、协议版本、
     所属业务、数据分级与负责人。
   - 标出健康检查、反射、管理 / channelz / debug、evacuation 等内置服务是否启用与暴露范围。

2. **只读材料采集**（检查表见 [`references/grpc-review-checklist.md`](references/grpc-review-checklist.md)）
   - 传输：TLS 开关、监听地址（公网 / 内网 / localhost）、最低 TLS 版本、客户端证书要求、
     客户端 CA、ALPN / 明文监听。
   - 认证与授权：unary / stream 拦截器链、认证方式（mTLS / JWT / OPA / 网关策略）、
     方法级授权、匿名方法白名单、服务账号 / 租户边界。
   - 内置服务：reflection（是否需鉴权）、health（是否公网）、admin / channelz / debug / grpcui。
   - 资源限制：最大收发消息、最大并发流、deadline 强制、keepalive 策略、速率限制、超时。
   - 网关：grpc-web 是否启用、CORS 允许源与凭据、错误透传、日志与审计。

3. **传输安全**
   - 所有对外与跨服务监听启用 TLS；`plaintext_listener` 应为 `false`（或仅限本地受控 sidecar）。
   - 最低 TLS 1.2（以官方支持矩阵与合规要求为准）；证书链、主机名、续期由 `crypto-tls-review` 评。
   - 服务间认证优先 mTLS；`client_auth` 为 `required` 时确认 `client_ca_configured`；`optional` 只用于
     过渡期并写清到期时间。

4. **认证与授权**
   - unary 与 stream 拦截器都要挂载认证；只保护 unary 而漏掉 stream 是常见缺口。
   - 认证之外还要有方法级授权（角色 / scope / 资源归属 / 租户）；匿名方法白名单逐项评审并最小化。
   - 授权决策在服务端完成，不信任客户端传入的角色 / 租户 / 权限字段；与 `identity-sso-review` /
     `crypto-jwt-review` 协作核对令牌校验细节。

5. **内置服务与管理面**
   - 生产环境 reflection 默认关闭或要求认证；开发 / 调试环境启用时确认网络边界。
   - health 仅对受控探针开放；admin / channelz / debug / grpcui 不暴露公网，且要求强认证。

6. **资源上限与健壮性**
   - 最大收发消息有合理上限；0 / 负数 / 超过 64 MiB 视为无界候选。
   - 最大并发流有上限；服务端强制 deadline（或由网关统一注入并拒绝无 deadline 请求）。
   - keepalive 最小间隔不过小（本脚本阈值 60s，按框架默认与官方建议调整）；不允许无条件
     permit-without-stream；配置速率限制。

7. **grpc-web、错误与日志**
   - grpc-web CORS 不允许 `*` 与 credentials 组合；按来源允许列表配置，处理预检与凭据头。
   - 生产错误不返回堆栈、内部细节或调试字段；统一错误模型与关联 ID。
   - RPC 审计日志启用（调用者、方法、结果、耗时、关联 ID），日志脱敏且不记录令牌 / 敏感负载。

8. **proto 启发式**
   - 解析 `service` / `rpc` 与 rpc 体内的 option；`GRPC-PROTO-AUTH-UNANNOTATED` 与
     `GRPC-PROTO-SENSITIVE-RPC` 只是提示：很多授权在拦截器或网关完成，不能据此断言方法未鉴权。
   - 把 proto、服务端注册、拦截器链与网关策略交叉核对，确认「声明 / 实现 / 部署」一致。

9. **证据、优先级与修复**
   - 优先级：明文传输 / 认证缺失 / 管理面暴露 / 客户端 CA 缺失 → 方法授权缺失 / stream 漏保护 /
     CORS 凭据组合 / 资源无界 / 反射未鉴权 → 健康公开 / 可选客户端证书 / keepalive / 审计。
   - 每条结论写：服务 / 环境、字段原始值、证据来源与 UTC 时间、为什么构成风险、可验证的根因修复与
     复核方式；未确认项单列。

## Evidence and Uncertainty

- 证据形态：`来源 + 服务 / 环境 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；管理面截图只作辅助，
  优先保留机器可核对的配置键与源码片段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造 TLS
  版本、拦截器链、方法授权、消息上限或 CORS 配置。
- 区分 `未导出` 与 `显式为不安全`：没有 `transport.tls_enabled` 是未知，`tls_enabled: false` 才是明文
  监听；没有 `reflection` 字段不能写成「已关闭反射」。
- 对框架默认值（如默认消息大小、keepalive 默认、反射默认关闭）必须引用当前官方文档或配置源码，
  不凭记忆断言。

## Verification

- [ ] 授权范围、服务 / 端口 / 网关 / 环境与证据时间（UTC）已确认。
- [ ] TLS / 最低版本 / 明文监听 / mTLS / 客户端 CA 已核对。
- [ ] unary 与 stream 认证拦截器、方法级授权、匿名方法白名单已核对。
- [ ] reflection / health / admin / channelz 暴露与鉴权已核对。
- [ ] 消息上限、并发上限、deadline、keepalive、速率限制已核对。
- [ ] grpc-web CORS、错误输出、审计日志已核对；proto 启发式已与服务端实现交叉核对。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未连接服务、未调用 RPC、未修改配置。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_grpc_posture.py`](scripts/check_grpc_posture.py) 是本 skill 自带的只读、离线检查脚本：
解析本地 JSON / JSONL 姿态导出与 `.proto` 文件，不建立连接、不调用 RPC、不发送探测、不修改输入。

```bash
python skills/grpc-security-review/scripts/check_grpc_posture.py --input grpc-posture.json
python skills/grpc-security-review/scripts/check_grpc_posture.py --input ./exports --json --fail-on high
python skills/grpc-security-review/scripts/check_grpc_posture.py --input service.proto
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 23 条规则覆盖明文传输 / 弱 TLS / mTLS / 客户端 CA、反射 / health / 管理面、认证拦截器 /
  stream 拦截器 / 方法授权 / 匿名方法、deadline / 消息上限 / 并发 / keepalive / 速率限制、
  grpc-web CORS 凭据、生产错误调试、审计日志、proto 授权启发式与完整性提示。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合服务端拦截器、网关策略与运行时配置
  人工确认；单元测试 `tests/test_check_grpc_posture.py` 在仓库夹具上离线实跑通过，**未在真实 gRPC
  服务 / 网关 / 集群上实跑**。

## References

- [`references/grpc-review-checklist.md`](references/grpc-review-checklist.md) — 传输、认证授权、
  内置服务、资源限制、网关、错误日志与 proto 检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读导出
  字段、证据分级、优先级矩阵、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值与 API 名称以官方最新文档为准）：

- gRPC Authentication: <https://grpc.io/docs/guides/auth/>
- gRPC Security: <https://grpc.io/docs/guides/security/>
- gRPC Reflection: <https://grpc.io/docs/guides/reflection/>
- gRPC Health Checking: <https://grpc.io/docs/guides/health-checking/>
- gRPC Keepalive: <https://grpc.io/docs/guides/keepalive/>
- gRPC-Web protocol: <https://github.com/grpc/grpc/blob/master/doc/PROTOCOL-WEB.md>

## 维护信息

- 可执行层：`scripts/check_grpc_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_grpc_posture.py` 在仓库夹具上离线实跑通过，**未在真实 gRPC 服务上实跑**；
  下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 B（`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit
  `87435c9`）的 gRPC / API 安全主题与 A（`Hi-FullHouse/CyberSecurity-Skills`，MIT，commit
  `67d35c0`）的 API 安全域；为 `Inspired by ... reference only, no text copied`；正文、references
  与脚本均为自有措辞 / 自写实现。
