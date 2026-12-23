---
name: graphql-security-review
description: >
  Read-only, evidence-first review of GraphQL security posture from local schema and configuration
  exports: schema exposure and introspection, query depth / complexity / alias limits, batching and
  rate limits, field / object / tenant authorization, CORS / CSRF / GET semantics, subscriptions,
  uploads, error leakage and auditability. Use for authorized schema or configuration review.
  Parses local exports only; never introspects a live endpoint, sends deep / complex / aliased /
  batched queries, invokes mutations or subscriptions, or modifies configuration.
---

# GraphQL 安全姿态评审（GraphQL security posture review）

对自有或已获书面授权的 GraphQL 服务、网关与客户端接入配置做一次**只读、证据优先**的安全姿态
评审：从 schema SDL、服务端与网关配置导出、resolver / middleware 元数据、订阅与上传配置中，
核对 schema 暴露面、认证授权、查询成本控制、传输语义、订阅隔离、错误与日志以及变更治理。
产出：服务 / 端点与 schema 版本清单、原始证据快照、姿态矩阵、风险优先级、可验证的修复与
回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地导出，不发送 GraphQL 请求，
不做 introspection 探测，不发送高深度 / 高复杂度 / 大量 alias / 批处理查询，不调用 mutation
或 subscription，不修改任何配置。

## 与相邻 skill 的分工

- `api-security`：Suncrow 内置的授权 API 攻防测试，包含动态验证；本 skill 是 schema 与配置
  导出上的静态姿态评审，不重复其动态测试流程，也不生成攻击 payload。
- `api-recon`：负责发现 API 路径、schema 线索与客户端请求；本 skill 在端点与 schema 已识别后
  评审控制是否完整，不做端点发现。
- `web-authz-review`：通用越权、业务逻辑与竞态 / 状态机归它；本 skill 只评 GraphQL 执行链中的
  operation / field / object / tenant 授权、别名 / fragment 展开和 resolver 上下文边界。
- `web-edge-review`：通用 CORS、CSRF、代理规范化与缓存策略归它；本 skill 只评这些控制与 GraphQL
  GET mutation、cookie 认证、batching、上传和订阅握手的组合语义。
- `crypto-jwt-review`：JWT 格式、签名、声明与校验归它；`identity-sso-review`：OAuth / OIDC /
  SAML 身份流归它。本 skill 核对令牌进入 GraphQL context 后是否形成正确的用户、角色与租户边界。
- `web-injection-review`：resolver 调用数据库 / 模板 / shell / 文件接口的具体注入面归它；
  本 skill 只检查 GraphQL 字段暴露与输入类型能否让未授权输入到达这些 sink。
- `network-service-review` / `crypto-tls-review`：端口、代理暴露、TLS 与证书归它们；本 skill
  假定已确认 GraphQL 端点，评审应用层安全姿态。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding
  状态，也不替代经授权的动态验证。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的服务、schema、配置与端点；记录服务、环境、schema
  版本 / commit 或哈希、网关、时间（UTC）与证据来源。预发 / 测试环境的结论不能直接外推到生产。
- **只读离线**：优先使用 schema SDL、配置仓库、中间件 / 网关导出、schema registry 版本、
  人工提供的 resolver 元数据与审计记录。脚本不连接服务，不读取远端 introspection 结果。
- **不主动探测**：不向真实端点发送 introspection、深度嵌套、高复杂度、大量 alias / fragment、
  批处理、超时或订阅洪泛请求；不测试批量放大、缓存滥用、CSRF、WebSocket 跨站或上传绕过；
  这些只能在明确授权的隔离测试中由具备相应执行能力的 agent 做受控验证，且不得冲击生产。
- **不执行写操作**：不调用 mutation、不触发订阅事件、不修改 schema、resolver、CORS、CSRF、
  限流、上传、网关或 WAF 配置；修复建议交授权方实施。
- **最小化敏感数据**：报告与导出不写访问令牌、Cookie、API key、数据库凭据、真实用户 PII 或
  完整生产查询变量；使用稳定别名、字段路径或脱敏摘要。
- **SDL 不等于授权证明**：SDL 中没有 `@auth` 等指令，只能说明 schema 未声明该控制；授权可能
  在 resolver / middleware 代码中实现。没有 `max_depth` 字段也可能由框架默认值提供，必须标为
  `UNVERIFIED`，不能直接写成「无限深」或「已安全」。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写可放大 DoS、绕过授权或窃取
  数据的查询串、payload 字典与逐步利用命令。

## Workflow

1. **范围与服务清单**
   - 列出服务 / 端点、域名与路径、生产 / 预发环境、schema registry 版本 / commit / SDL 哈希、
     网关或 Apollo / Yoga / graphql-java / Hot Chocolate / Strawberry 等实现（仅用于解释配置语义）。
   - 记录 Query / Mutation / Subscription 三类 operation、客户端类型（Web / 移动 / 服务端）、
     是否多租户、数据分级、负责人、变更窗口与证据时间（UTC）。
   - 标注哪些是本地导出、哪些由代码或管理面元数据推断；没有导出的项单列 `UNVERIFIED`。

2. **schema 暴露面**
   - 核对 introspection、GraphiQL / Playground / schema explorer 是否启用，是否只对已认证的
     管理员开放；生产环境与公共端点分别记录。
   - 枚举 Query / Mutation / Subscription 的入口字段、返回对象、deprecation 与内部 / 管理 /
     调试字段；不要仅凭字段名断定未授权，应把字段路径与 resolver 归属列出。
   - 标出敏感输出字段（身份、邮箱、电话、支付、审计、权限、会话 / 刷新令牌、密钥引用）、
     flexible scalar（`JSON` / `Any` / `Object` / `Mixed`）与文件上传标量；核对字段级返回策略。
   - 对 schema 做版本差异审阅：新增字段是否绕过已有 directive / middleware；旧字段是否保留
     过度权限；deprecated 字段是否仍可调用。

3. **认证与授权链**
   - 认证：HTTP 层从哪类凭据建立 context（会话 cookie、Bearer / JWT、mTLS、服务账号）；
     拒绝无凭据、过期、撤销、错误受众与错误租户的请求（令牌本身交 `crypto-jwt-review` /
     `identity-sso-review`）。
   - 字段 / operation：Query 与 Mutation 是否默认拒绝并按角色 / scope / 关系授权；敏感字段是否
     需要额外 guard；`@auth`、`@authenticated`、`@hasRole` 等 directive 与实际 middleware 是否
     一致，不能只凭 schema 声明判定已生效。
   - 对象 / 关系：嵌套字段逐跳检查 object ownership、父子关系、共享 / 公开例外与字段级过滤；
     隐藏 UI、deprecated、未出现在客户端文档的字段仍可能被直接调用。
   - 租户：多租户服务是否从服务端身份推导 tenant，而不是信任请求 header / 变量中的 tenantId；
     列表、聚合、导出、搜索、关联对象与 subscription event 是否都在同一 tenant 边界内。
   - Mutation：状态变更是否校验角色、对象归属、CSRF、幂等、审计与二次确认；批量 / 批量导入
     是否逐条授权，不能只检查外层 operation。

4. **查询成本与可用性**
   - 核对最大的 query depth、静态复杂度 / cost、列表分页乘数、alias 数量、fragment 展开与
     directive 对成本计算的影响；成本模型必须覆盖列表字段、嵌套关系和可重复 fragment，不能只数
     字段个数。不要通过攻击性查询验证上限。
   - 核对单请求 timeout、并发上限、请求体大小、每用户 / 每 IP / 每 token 速率限制、按 operation
     的配额与网关层保护；区分登录态、匿名与高权限接口。
   - HTTP batching / query batching 是否启用；启用时是否有正数 batch 上限、总成本上限与逐条
     授权；alias / fragment 放大是否计入同一预算。
   - 生产是否强制 persisted queries / operation allowlist；若不强制，评估任意查询、自动持久化与
     客户端版本兼容的边界。
   - 记录默认框架配置、反向代理与网关配置的优先级：只在一个层看过，不能推定另一层也相同。

5. **HTTP 传输、浏览器与会话语义**
   - 仅允许受支持的 content type 与 operation；核对 proxy / gateway 的 body 解析与 GraphQL
     解析器是否一致，避免中间层绕过。
   - CORS：origin allowlist 是否精确、是否允许 wildcard 且 `credentials=true`、预检是否覆盖
     所需 header；通用代理策略同时交 `web-edge-review`。
   - CSRF：cookie / 浏览器自动携带凭据时是否有 CSRF token、Origin / Sec-Fetch-Site 校验或等价
     控制；GET 是否允许 Query、是否错误地允许 Mutation；GET 缓存与日志是否泄露敏感响应。
   - cookie 属性（HttpOnly / Secure / SameSite / Domain / Path）、会话轮换、logout / revoke
     与订阅连接断开后的失效行为；不要把 JWT 细节复制到本 skill。

6. **Subscription / WebSocket / SSE**
   - 启用时同时核对握手认证与每个 operation 的认证 / 授权，尤其是 token 过期、角色变更与
     连接期间租户切换；不能只校验握手时的用户。
   - Origin 校验、子协议、消息大小与频率、连接数、订阅数、单事件 fan-out、心跳 / 超时、断线
     清理与背压；每个事件是否按订阅者重新过滤对象级权限。
   - 不要把 GraphQL subscription 只看成 WebSocket：SSE、multipart / incremental delivery 或网关
     转发实现都要记录实际路径与相应控制。

7. **上传、错误、日志与隐私**
   - 上传：是否启用、大小上限、媒体类型 allowlist、存储隔离、文件名 / 路径处理、病毒扫描、
     访问控制与生命周期；GraphQL 变量中的文件不能绕过普通 API 的上传策略。
   - 错误：生产是否返回 stack trace、resolver / 数据源细节、schema 建议、调试路径或内部主机名；
     错误码与 correlation id 应足以排障但不泄露内部实现。
   - 日志 / tracing：查询文本、operation name、变量与响应是否包含 token、PII、秘密或高基数字段；
     日志访问、保留期与脱敏策略要与普通 API 一致。

8. **schema 生命周期与运营治理**
   - schema 是否有 owner、评审、版本化、CI 校验与破坏性变更审批；是否在执行层强制字段 / 类型
     授权，而不是只靠客户端隐藏。
   - 是否监控异常 introspection、错误率、深度 / 成本拒绝、batch 拒绝、订阅连接与授权失败；
     只记录指标，不把日志接入本 skill 的离线 checker。
   - 记录变更回滚、灰度、密钥 / token 轮换、schema registry 权限与应急关闭开关；不把产品安装
     或部署教程写成通用步骤。

9. **证据、优先级与修复**
   - 先确认授权与业务影响，再按：未授权字段 / mutation / 租户跨越 → wildcard CORS + credentials、
     GET mutation、订阅无鉴权 → depth / complexity / batching / rate limit 缺口 → CSRF、错误泄露、
     上传与日志 → introspection / playground、治理与文档。
   - 每条 finding 写：服务 / 端点、环境、schema 版本、配置字段与原始值或脱敏摘要、证据时间
     （UTC）、为什么构成风险、根因修复位置、回归验证方式与负责人。
   - 明确区分「显式为不安全」（例如 `field_level: false`）、「已核对的保护」（例如
     `max_depth: 12`）与「未导出」（`UNVERIFIED`）。`0 条候选` 只表示没有命中规则，不表示安全。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 服务或端点 + 环境 + schema 版本 / 哈希 + JSON 字段或 SDL 路径 +
  原始值或脱敏摘要 + 时间（UTC）`。截图只作辅助，优先保留机器可核对的导出字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  配置值、resolver 行号、规则命中或动态测试结果。
- SDL 是接口契约，不是 resolver 实现；配置导出可能遗漏框架默认值或网关层控制。对「未启用 /
  未配置 / 未导出」分别记录，不能把缺失字段当成关闭。
- 规则输出是**启发式候选**：字段名（例如 `adminDump`、`refreshToken`）会提示人工确认，但只有
  结合 resolver、middleware、网关与授权测试证据才能定级。

## Verification

- [ ] 授权范围、环境、schema 版本、端点与证据时间已记录；没有把预发结论外推到生产。
- [ ] 已核对 introspection / playground、Query / Mutation / Subscription 表面与敏感 field。
- [ ] 已核对认证上下文、field / object / tenant / mutation 授权及 resolver 与 directive 的一致性。
- [ ] 已核对 depth / complexity / list 乘数 / alias / timeout / batch / rate limit / persisted query。
- [ ] 已核对 CORS、cookie / CSRF、GET 语义、上传、错误、日志与订阅握手 / 事件级授权。
- [ ] 已记录 schema 变更、审计、监控与回归责任；未把缺失字段当成安全控制已关闭。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未发送探测性 GraphQL 请求、未执行 mutation、
      未修改任何配置，报告已脱敏。

## 可执行检查（离线脚本）

[`scripts/check_graphql_posture.py`](scripts/check_graphql_posture.py) 是本 skill 自带的只读、离线
检查脚本：解析本地 JSON / JSONL 姿态导出与 `.graphql` / `.gql` SDL 快照，不联网、不发送 GraphQL
请求、不调用 resolver、不修改输入。

```bash
python skills/graphql-security-review/scripts/check_graphql_posture.py --input graphql-posture.json
python skills/graphql-security-review/scripts/check_graphql_posture.py --input ./exports --json --fail-on high
python skills/graphql-security-review/scripts/check_graphql_posture.py --input schema.graphql
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 29 条规则覆盖 introspection / playground 生产暴露、depth / complexity / list 成本 /
  alias / timeout、batching / rate limit / persisted query、field / mutation / object / tenant
  授权、敏感字段、CORS + credentials、CSRF、GET mutation、subscription 鉴权 / origin / 连接上限、
  debug 错误、上传限制，以及 SDL 的未声明授权、敏感 / 管理字段和 flexible scalar 提示。
- 输入结构见脚本 docstring；缺失核心字段按 `GQL-INCOMPLETE-POSTURE`（info）列出，不把缺失字段
  当成安全。SDL 模式只依据字段名与已声明 directive 给候选，不能证明 resolver 未鉴权。
- 输出只是**启发式候选**，必须结合配置、resolver / middleware 与业务上下文人工确认；
  单元测试 `tests/test_check_graphql_posture.py` 在仓库夹具上离线实跑通过，**未在真实服务 /
  端点 / schema registry 上实跑**。

## References

- [`references/graphql-review-checklist.md`](references/graphql-review-checklist.md) — 服务 / schema
  清单、暴露面、授权、成本控制、传输、订阅、上传 / 错误与治理检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读
  导出证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- GraphQL Specification: <https://spec.graphql.org/>
- GraphQL over HTTP: <https://graphql.github.io/graphql-over-http/>
- OWASP GraphQL Cheat Sheet: <https://cheatsheetseries.owasp.org/cheatsheets/GraphQL_Cheat_Sheet.html>
- OWASP API Security Top 10: <https://owasp.org/API-Security/editions/2023/en/0x11-t10/>
- OWASP Web Security Testing Guide — Testing GraphQL: <https://owasp.org/www-project-web-security-testing-guide/latest/>

## 维护信息

- 可执行层：`scripts/check_graphql_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_graphql_posture.py` 在仓库夹具上离线实跑通过，**未在真实 GraphQL 服务 /
  端点 / schema registry 上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实目标实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源（仅选题方向，reference only，no text copied）：
  `Hi-FullHouse/CyberSecurity-Skills` `34-API安全-APISecurity/skills/GraphQL与微服务API安全-GraphQLMicroserviceAPISecurity.md`
  （MIT，commit `67d35c0`）；`mukul975/Anthropic-Cybersecurity-Skills`
  `performing-graphql-security-assessment`、`performing-graphql-introspection-attack`、
  `performing-graphql-depth-limit-attack`（Apache-2.0，commit `87435c9`）。正文、references
  与脚本均为自有措辞 / 自写实现，未复制上游正文、payload 或脚本。
