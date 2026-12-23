# GraphQL 安全姿态检查表

本检查表用于 `graphql-security-review`。先确认授权范围，再从本地 schema SDL、配置仓库、网关 /
middleware 导出与 resolver 元数据中逐项取证。每项记录 `已确认（证据: …）`、`假设（待验证）`、
`UNVERIFIED` 或 `UNABLE TO CITE`，不要用「看起来没问题」代替证据。

## 0. 范围与清单

| 项目 | 记录内容 | 证据 / 时间（UTC） |
|:---|:---|:---|
| 服务 / 端点 | 服务名、域名 / 路径、生产 / 预发、内外网 | |
| 实现栈 | server / gateway / federation 实现与版本 | |
| schema 版本 | registry 版本、commit、SDL 哈希、导出时间 | |
| operation 面 | Query / Mutation / Subscription 入口数量与归属 | |
| 客户端 | 浏览器 / 移动 / 服务端 / 第三方集成 | |
| 身份模型 | 会话 cookie、Bearer / JWT、mTLS、服务账号、匿名 | |
| 多租户 | 是否启用、tenant 来源、跨租户例外 | |
| 数据分级 | 公共 / 内部 / 敏感 / 受限字段与数据源 | |
| 负责人 | 应用、schema、网关、WAF、on-call | |
| 证据来源 | 本地文件、配置 commit、管理面导出、人工清单 | |

## 1. Schema 与暴露面

- [ ] 生产 introspection 是否关闭，或仅对已认证管理员开放；先记录 `enabled`、`public` 与
      `requires_auth`，不要仅凭 `introspection` 开关推断。
- [ ] GraphiQL / Playground / schema explorer 是否只在开发 / 受控内网使用；生产是否公开。
- [ ] Query、Mutation、Subscription 入口是否都有 owner、用途与授权要求。
- [ ] 敏感输出字段是否列出：身份标识、联系方式、支付 / 账单、审计日志、权限、角色、会话 /
      刷新令牌、密钥引用、内部备注。
- [ ] `JSON`、`Any`、`Object`、`Mixed`、`Upload` 等 flexible scalar 是否有明确 schema / 运行时
      校验，不把任意对象原样写入下游。
- [ ] `admin*`、`debug*`、`internal*`、`impersonate*`、`dump*`、`raw*`、`export*` 等字段是否
      存在，是否只对受控角色开放；字段名只是候选信号，必须核对 resolver。
- [ ] deprecated 字段是否仍可调用，是否保留了旧的宽权限或敏感数据路径。
- [ ] schema diff 是否经过审查；新增字段是否继承既有 directive / middleware / gateway 控制。

## 2. 认证、授权与上下文

- [ ] 无凭据、过期、撤销、错误 issuer / audience、错误租户的请求是否被拒绝。
- [ ] GraphQL context 是否从服务端已校验的身份建立，绝不信任请求里的 `userId`、`role`、
      `tenantId`、`isAdmin` 等字段作为授权依据。
- [ ] Query / field / object / relation 是否默认拒绝，再按角色、scope、所有权与关系授权。
- [ ] 嵌套字段是否逐跳检查父子关系和 object ownership；不能只检查根 Query 的返回类型。
- [ ] 同样的对象是否通过搜索、聚合、导出、批量列表或其他别名路径泄露；各入口是否复用同一
      授权策略。
- [ ] Mutation 是否校验角色、对象归属、状态转换、幂等 / 重放、二次确认与审计；批量 mutation
      是否逐条授权。
- [ ] `@auth`、`@authenticated`、`@hasRole`、`@hasPermission` 等 directive 是否由实际执行层强制；
      schema 声明、resolver 与中间件三者是否一致。
- [ ] 隐藏字段、deprecated 字段、未出现在客户端的字段是否仍能按 schema 调用；不要把 UI 隐藏
      当作访问控制。
- [ ] schema 中的自定义 scalar、enum、输入对象与变量默认值是否参与校验；不要把客户端校验当
      服务端校验。

## 3. 多租户与对象边界

- [ ] tenant 是否由服务端会话 / 令牌推导，而不是请求 header、query 参数或 mutation 变量。
- [ ] 列表、分页 cursor、搜索、聚合、计数、导出、时间线、通知与订阅事件是否都在同一 tenant
      边界内。
- [ ] 关联对象（父 / 子 / 共享 / 委派 / 邀请 / 跨组织例外）是否有明确的授权规则与拒绝路径。
- [ ] 缓存、DataLoader、批量加载器、持久化查询缓存与 CDN / 网关缓存是否按 tenant / 身份隔离。
- [ ] 管理员 / 支持人员 / 模拟登录是否有显式 scope、时限、审计与对象范围，不能默认继承全租户。

## 4. 查询成本、批处理与限流

- [ ] depth 上限是否由执行层或网关强制；值为 `0`、缺省、`unlimited` / `disabled` 时分别记录。
- [ ] 静态复杂度 / cost 是否覆盖嵌套对象、列表分页乘数、alias、fragment 展开、directive 与
      联合 / 接口分支；只数字段个数的成本模型不足以覆盖列表放大。
- [ ] alias 上限、最大查询字节数、最大变量数、最大并发、执行 timeout 是否为正数并被执行。
- [ ] HTTP batching / query batching 是否启用；启用时是否有正数 batch 上限、总成本上限、
      逐条认证与审计。
- [ ] 每用户 / 每 token / 每 IP / 每 operation 的速率限制是否存在；匿名、普通用户、管理员与
      服务账号是否分开。
- [ ] persisted queries / operation allowlist 是否在生产强制；客户端版本升级与未发布 operation
      的处理是否有审计。
- [ ] 网关、代理与 GraphQL 执行器是否有不同的 body 解析、超时或限流默认值；只检查一层不能
      证明另一层生效。
- [ ] 不通过构造高深度、高复杂度、大量 alias、fragment 或 batch 的攻击查询验证；改为审阅配置、
      单测、压测隔离环境与受控合成用例。

## 5. HTTP 传输与浏览器语义

- [ ] 只接受预期 content type、方法与 body 结构；代理与执行器对 JSON / GraphQL body 的解析
      是否一致。
- [ ] CORS allowlist 是否精确；是否存在 wildcard origin + credentials；预检是否覆盖实际请求头。
- [ ] cookie / 自动携带凭据时是否有 CSRF token、Origin / Sec-Fetch-Site 校验或等价防护。
- [ ] GET 是否只用于只读 Query；Mutation 是否错误地允许 GET；GET 响应是否可能被共享缓存或
      代理记录敏感数据。
- [ ] cookie 的 `HttpOnly`、`Secure`、`SameSite`、Domain / Path、过期与轮换是否与浏览器模型匹配。
- [ ] WAF / 网关 / 反向代理是否按路径或 content type 放行，是否可被替代编码或代理链绕过；
      通用代理问题归 `web-edge-review`。
- [ ] 响应 header、缓存、压缩与错误页是否泄露内部信息；TLS 参数归 `crypto-tls-review`。

## 6. Subscription、WebSocket 与 SSE

- [ ] 握手时是否认证；每个 operation 是否再次校验 token 当前有效性、角色、scope 与 tenant。
- [ ] 连接期间 token 过期、权限撤销、用户注销、租户切换时是否主动断开或拒绝后续事件。
- [ ] Origin 校验、子协议、消息大小 / 频率上限、连接数、每连接订阅数、单连接 timeout 是否配置。
- [ ] 事件 fan-out 是否在发送前按订阅者重新做对象级 / 租户级授权，而不是复用订阅创建时的
      宽过滤。
- [ ] 心跳、断线清理、背压、重放 / 断点续传与事件 id 是否避免泄露跨用户事件。
- [ ] SSE、multipart / incremental delivery 与 WebSocket 是否分别记录实际实现和对应控制。

## 7. 上传、错误、日志与隐私

- [ ] 文件上传是否启用；最大字节数、媒体类型 allowlist、文件数、存储隔离、病毒扫描、访问控制
      与过期策略是否明确。
- [ ] 上传变量是否绕过网关 body 限制、CDN 或普通文件 API 的策略。
- [ ] 生产错误是否返回 stack trace、resolver 名、数据源错误、内部主机名、schema 建议或调试路径。
- [ ] 错误信息是否足以排障又不泄露 PII；correlation id 是否能关联日志而不暴露秘密。
- [ ] query / operation / variable / response 日志与 tracing 是否收集 token、Cookie、PII、密钥
      引用或高基数敏感字段；访问、保留与脱敏是否符合数据分级。

## 8. 生命周期、监控与响应

- [ ] schema owner、评审、CI 校验、版本发布与破坏性变更审批是否落实。
- [ ] 执行层是否默认拒绝未声明的字段 / 角色；新增 schema 字段是否需要显式授权配置。
- [ ] 是否监控 introspection 次数、异常 depth / cost / batch 拒绝、错误率、订阅连接与授权失败。
- [ ] 是否有关闭 introspection / playground、撤销 token、禁用 operation、回滚 schema 的应急开关。
- [ ] 变更记录、配置基线、测试证据与回归责任是否关联到服务 / 字段负责人。

## 9. 最小交付包

- [ ] 服务 / 端点 / schema 版本清单与授权范围。
- [ ] 原始证据快照（脱敏）与不可确认项清单。
- [ ] 姿态矩阵：控制项、期望、实际、证据、状态、风险、修复位置。
- [ ] 候选 finding 的风险说明、根因修复、回归步骤、负责人和复核时间。
- [ ] 排除项 / 误报说明：例如 directive 未声明但 resolver 已有统一 guard，需附代码证据。

## 10. 关闭条件

- [ ] 所有高 / 中优先级候选都有证据、修复或明确接受风险的记录。
- [ ] 修复经过 schema / 配置复核与离线检查，必要时由授权方在隔离环境做低影响动态验证。
- [ ] 没有把「未命中原规则」写成「服务安全」；没有把 SDL 字段名推测写成已确认漏洞。
