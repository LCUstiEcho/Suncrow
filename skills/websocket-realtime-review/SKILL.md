---
name: websocket-realtime-review
description: >
  Read-only, evidence-first review of WebSocket and realtime endpoint security posture from local
  configuration and posture exports: TLS / wss enforcement, handshake Origin validation and CSRF,
  token placement, per-message authorization, token expiry and revocation, channel / object / tenant
  scoping, broadcast filtering, connection / subscription / message-size / rate limits, heartbeat
  and backpressure, compression side channels, payload validation and deserialization, audit
  logging and production debug surfaces. Use for authorized review of WebSocket, Socket.IO or
  realtime push APIs that you own. Parses local exports only; never opens a connection, sends a
  handshake, publishes messages, probes limits or modifies configuration.
---

# WebSocket 与实时接口安全姿态评审（WebSocket / realtime posture review）

对自有或已获书面授权的 WebSocket / 实时推送接口做一次**只读、证据优先**的安全姿态评审：从
服务端配置导出、握手与鉴权中间件元数据、网关配置、消息 schema 与容量参数中，核对传输、
Origin / CSRF、会话生命周期、消息级授权、租户与广播隔离、资源上限、序列化、代理与可观测性。
产出：端点与协议清单、原始证据快照、姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 导出，不建立连接，
不发送握手或消息，不订阅频道，不探测限流 / 背压，不修改任何配置。

## 与相邻 skill 的分工

- `api-security`：Suncrow 内置的授权 API 攻防测试（REST / GraphQL / WebSocket / SOAP 协议层
  动态测试）；本 skill 是 WebSocket / 实时接口的配置与代码级静态姿态评审，不重复其动态测试。
- `graphql-security-review`：GraphQL subscription 的 schema、成本与 resolver 授权归它；
  本 skill 只评 GraphQL 之外的通用 WebSocket / SSE 实时通道（若系统经 GraphQL subscription
  暴露，以 GraphQL skill 为主，本 skill 补充网关与连接层）。
- `api-recon`：负责发现端点、握手路径与客户端代码线索；本 skill 在端点已识别后评审控制是否完整。
- `web-authz-review`：通用越权、业务逻辑与竞态归它；本 skill 只评实时连接上的消息级、
  频道级、对象级与租户级授权，以及广播时是否逐订阅者过滤。
- `web-edge-review`：HTTP 请求走私、HPP、缓存与 Host 头信任归它；本 skill 只评 Upgrade /
  proxy 超时、粘性会话、边缘限流与连接层规范化。
- `identity-sso-review` / `crypto-jwt-review`：OAuth / OIDC / SAML 流与 JWT 结构、签名、声明
  校验归它们；本 skill 核对令牌进入握手与后续消息上下文后是否形成正确的用户 / 角色 / 租户边界。
- `crypto-tls-review`：TLS 版本、证书与 mTLS 归它；本 skill 只把 plaintext `ws://`、TLS 要求与
  wss 终止点作为姿态项，不重复证书链检查。
- `network-service-review`：端口暴露与服务清单归它；本 skill 假定已确认实时端点。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的服务、端点与配置；记录服务名、环境、协议
  （WebSocket / Socket.IO / STOMP / SSE）、版本 / commit、时间（UTC）与证据来源。预发 / 测试
  环境的结论不能直接外推到生产。
- **只读离线**：优先使用配置仓库、框架配置、网关 / 负载均衡导出、鉴权中间件元数据与容量参数。
  脚本不连接端点、不读取远端运行时状态。
- **不主动探测**：不建立 WebSocket 连接、不发送握手、不订阅频道、不发送 / 重放消息、不进行
  跨站连接、消息洪泛、超大帧、压缩侧信道、背压或限流探测；这些只能在明确授权的隔离环境中由
  具备执行能力的 agent 做受控验证，且不得冲击生产。
- **不执行写操作**：不发布消息、不触发事件、不修改服务端、网关、CORS / Origin、限流、压缩或
  序列化配置；修复建议交授权方实施。
- **最小化敏感数据**：报告与导出不写访问令牌、Cookie、会话 ID、真实用户 PII、完整消息体或
  生产频道数据；使用稳定别名、字段路径或脱敏摘要。
- **配置导出不等于运行时证明**：缺字段可能表示默认值（例如框架默认限流）或网关层控制，
  必须标为 `UNVERIFIED`；`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 CSWSH 利用页、消息洪泛脚本、
  压缩预言机或窃取数据的 payload。

## Workflow

1. **范围与端点清单**
   - 列出端点 URL / 路径、协议与子协议、生产 / 预发环境、服务端框架与网关、负载均衡、粘性会话
     配置、版本 / commit 与证据时间（UTC）。
   - 标注连接方向（浏览器 / 移动 / 服务端）、消息类型（文本 / 二进制 / SSE event）、频道模型、
     是否多租户、数据分级、负责人与变更窗口。
   - 标注哪些字段来自本地导出、哪些由代码或默认值推断；没有导出的项单列 `UNVERIFIED`。

2. **传输与握手**
   - 是否强制 `wss://` / HTTPS，是否允许 `ws://` 或 TLS 在非受信边缘终止；HSTS / 升级策略归
     `crypto-tls-review`，此处只记录实时通道是否使用明文。
   - Origin 校验是否启用、允许列表是否精确（禁止 `*`、`*.example.com` 之类的宽松匹配）；
     cookie 认证时是否同时要求 CSRF token / Origin / Sec-Fetch-Site 校验（跨站 WebSocket 劫持）。
   - 令牌放在 header、首条消息还是 URL query；query 中的长期令牌会进入访问日志、代理与浏览器
     历史，应作为发现。
   - 子协议、扩展协商与压缩（`permessage-deflate`）是否启用；压缩与秘密同上下文时需要评审。

3. **认证与会话生命周期**
   - 握手是否必须认证、是否允许匿名；匿名只应存在于明确的公开频道并接受相同授权检查。
   - 每条客户端消息是否重新做授权（不能只校验握手一次）；连接期间 token 过期、角色变更、
     会话被撤销、密码重置、租户切换时是否失效或重新鉴权。
   - 连接 ID 是否会话固定、重连令牌是否一次性 / 短时有效、跨标签页共享连接是否隔离。

4. **授权、租户与广播**
   - 频道 / topic 级授权是否默认拒绝；客户端能否订阅通配符或任意频道；订阅请求是否逐条校验。
   - 对象级授权：消息内的对象 ID 是否校验归属；服务端广播前是否按订阅者重新过滤对象 / 字段。
   - 多租户：tenant 是否从服务端身份推导，而不是信任握手参数或消息里的 tenantId；列表、
     搜索、聚合、导出与事件 fan-out 是否都受同一租户边界约束。
   - 服务端只有少量“房间”时，房间名 / 频道名本身不应视为权限。

5. **资源上限与可用性**
   - 每用户 / 每 IP / 每 token 并发连接数、每连接订阅数、单帧 / 单消息大小、消息频率、
     请求队列 / 背压上限、心跳与空闲超时是否为正数且有明确单位。
   - 慢消费者、超大 fan-out、重连风暴与广播风暴是否有限流；网关 / 边缘层与连接层是否至少
     有一层限流，不能只假设对端会限。
   - 记录默认框架配置、反向代理与网关配置的优先级；只在一个层看过不能推定另一层相同。

6. **消息格式、解析与反序列化**
   - 消息类型是否有 allowlist / schema 校验；未知类型、未知字段、超大载荷如何处理。
   - 服务端是否以 pickle、原生 Java、PHP 反序列化、YAML unsafe load 等不安全格式解析不可信
     载荷；JSON 解析是否限制深度 / 大小并防止原型污染或类型混淆。
   - 服务端发出的错误是否泄露堆栈、框架版本、内部主机名或 SQL / 模板细节。

7. **代理、边缘与可观测性**
   - Upgrade / Connection 头是否正确转发、代理读超时是否覆盖长连接、粘性会话是否与重连逻辑
     一致；WAF 是否覆盖 WebSocket 升级路径。
   - 审计日志是否记录连接、订阅、敏感操作与失败；是否避免把 token、Cookie、消息体写进日志。
   - 生产是否残留开发 / 调试端点、测试频道或宽松 CORS；监控是否覆盖连接数、消息速率、
     拒绝率与错误率。

8. **证据、优先级与修复**
   - 先确认授权与业务影响，再按：握手无鉴权 / 匿名 / CSWSH / 消息级授权缺失 → 租户隔离、
     广播未过滤、不安全反序列化 → 明文传输、令牌进 URL、资源上限缺失 → 调试面、日志、治理。
   - 每条 finding 写：服务 / 端点、环境、协议、配置字段与原始值或脱敏摘要、证据时间（UTC）、
     为什么构成风险、根因修复位置、回归验证方式与负责人。
   - 明确区分「显式为不安全」（例如 `origin_check: false`）、「已核对的控制」（例如
     `messages_per_second: 20`）与「未导出」（`UNVERIFIED`）。`0 条候选` 只表示没有命中规则。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 服务 / 端点 + 环境 + 协议 + JSON 字段路径 + 原始值或脱敏摘要 +
  时间（UTC）`。截图只作辅助，优先保留机器可核对的导出字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  配置值、代码行号、规则命中或动态测试结果。
- 配置导出可能遗漏框架默认值、网关限流与边缘 WAF；对「未启用 / 未配置 / 未导出」分别记录，
  不能把缺失字段当成关闭或安全。
- 规则输出是**启发式候选**：字段名与布尔值提示风险，只有结合服务端代码、网关配置与授权测试
  证据才能定级。

## Verification

- [ ] 授权范围、环境、端点、协议、版本与证据时间已记录；没有把预发结论外推到生产。
- [ ] 已核对 TLS / wss 要求、Origin 允许列表、cookie 握手的 CSRF 防护与令牌放置位置。
- [ ] 已核对握手认证、匿名访问、逐消息授权、token 过期 / 撤销 / 角色变更处理。
- [ ] 已核对频道 / 对象 / 租户授权、通配符订阅与服务端广播过滤。
- [ ] 已核对连接、订阅、消息大小、频率、心跳、空闲与背压上限。
- [ ] 已核对消息类型 allowlist、schema 校验、反序列化安全与错误泄露。
- [ ] 已核对代理 / 边缘限流、审计日志、payload 日志与生产调试端点。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未建立连接、未发送消息、未修改任何配置，报告已脱敏。

## 可执行检查（离线脚本）

[`scripts/check_websocket_posture.py`](scripts/check_websocket_posture.py) 是本 skill 自带的只读、
离线检查脚本：解析本地 JSON / JSONL 姿态导出，不联网、不建立 WebSocket 连接、不发送消息、
不修改输入。

```bash
python skills/websocket-realtime-review/scripts/check_websocket_posture.py --input ws-posture.json
python skills/websocket-realtime-review/scripts/check_websocket_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 31 条规则覆盖明文传输、Origin 校验 / 通配、cookie 握手的 CSRF、令牌进 query、握手认证 /
  匿名、逐消息授权、过期 / 角色变更 / 撤销、频道 / 对象 / 租户 / 广播 / 通配订阅、连接 /
  订阅 / 大小 / 速率 / 心跳 / 背压上限、压缩侧信道、消息类型校验、危险反序列化、生产调试错误、
  审计 / payload 日志、生产开发端点与边缘限流。
- 输入结构见脚本 docstring；缺失核心字段按 `WS-INCOMPLETE-POSTURE`（info）列出，不把缺失字段
  当成安全。
- 输出只是**启发式候选**，必须结合服务端代码、网关配置与业务上下文人工确认；单元测试
  `tests/test_check_websocket_posture.py` 在仓库夹具上离线实跑通过，**未在真实服务 / 端点实跑**。

## References

- [`references/realtime-review-checklist.md`](references/realtime-review-checklist.md) — 端点清单、
  传输 / 握手、认证与会话生命周期、授权与租户、资源上限、消息解析、代理与可观测性检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读
  导出证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- OWASP Web Security Testing Guide — Testing WebSockets: <https://owasp.org/www-project-web-security-testing-guide/latest/>
- OWASP WebSocket Security Cheat Sheet: <https://cheatsheetseries.owasp.org/cheatsheets/WebSocket_Security_Cheat_Sheet.html>
- RFC 6455 — The WebSocket Protocol: <https://www.rfc-editor.org/rfc/rfc6455>
- OWASP API Security Top 10: <https://owasp.org/API-Security/editions/2023/en/0x11-t10/>

## 维护信息

- 可执行层：`scripts/check_websocket_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_websocket_posture.py` 在仓库夹具上离线实跑通过，**未在真实 WebSocket /
  实时服务上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实目标实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（检查内置 `api-security` 的 WebSocket 段落只有 6 行，缺少
  实时通道的姿态评审）；概念对照 OWASP WSTG / Cheat Sheet Series 与 RFC 6455。未复制任何
  上游正文、payload 或脚本。
