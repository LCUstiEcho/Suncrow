# 消息中间件安全：导出、证据、修复与回归（verification and remediation）

本文件给出离线姿态导出的最小字段、证据分级、优先级口径、根因修复模式与回归 / 报告模板。脚本只解析
本地导出；不连接 broker、不生产 / 消费消息、不调用管理 API、不修改配置。

## 1. 只读材料与最小化

- **配置**：Kafka `server.properties` / KRaft 配置、RabbitMQ `rabbitmq.conf` / `advanced.config`、
  Pulsar / NATS 配置、Kubernetes CRD、云托管参数导出。
- **授权导出**：Kafka ACL（`kafka-acls.sh --list` 只读导出）、RabbitMQ 用户 / 权限 / vhost 导出。
- **管理面**：只读配置或导出，不通过默认 / 匿名凭据登录生产管理面。
- **脱敏**：不写 SASL 密码、Keystore 口令、令牌、内部主机名与真实消息内容；必要时用稳定别名替换。

## 2. 离线 JSON 的最小字段

脚本接受单个对象、对象列表、`{"brokers": [...]}` / `{"clusters": [...]}` / `{"services": [...]}` /
`{"instances": [...]}`，或每行一个对象的 JSONL。字段名大小写不敏感，支持蛇形 / 连字符写法。最小示例见
`scripts/check_broker_posture.py` 的 docstring。

取值约定：

- `transport.tls_enabled`：缺失 → `BROKER-INCOMPLETE-POSTURE`；`false` → `BROKER-TRANSPORT-PLAINTEXT`；
  `transport.plaintext_listener: true` 同样触发。
- `transport.tls_min_version`：`1.0` / `1.1` / `TLSv1` 等低于 1.2 → `BROKER-TLS-WEAK-VERSION`。
- `transport.client_auth`：`none` → `BROKER-MTLS-DISABLED`；`optional` → `BROKER-CLIENT-CERT-OPTIONAL`；
  `required` 且 `client_ca_configured: false` → `BROKER-CLIENT-CA-MISSING`。
- `authentication.enabled: false` 或 `authentication.anonymous: true` → `BROKER-ANONYMOUS-ACCESS`。
- `authentication.guest_enabled: true` / `guest_remote: true` → `BROKER-GUEST-ENABLED`。
- `authentication.default_credentials: true` 或 `default_credentials_changed: false` →
  `BROKER-DEFAULT-CREDENTIALS`。
- `authentication.sasl_mechanisms` 含 `PLAIN` / `LOGIN`，且 `transport.sasl_plaintext: true` 或
  `tls_enabled: false` → `BROKER-SASL-PLAINTEXT`。
- `authorization.acl_enabled: false` → `BROKER-ACL-DISABLED`；
  `allow_everyone_if_no_acl_found: true` → `BROKER-ALLOW-EVERYONE-NO-ACL`；
  `wildcard_admin: true` 或非空 `wildcard_admin_principals` → `BROKER-WILDCARD-ADMIN`；
  `principal_least_privilege: false` → `BROKER-PRINCIPAL-OVERPRIVILEGED`。
- `management.enabled` 且 `management.public: true` → `BROKER-MANAGEMENT-PUBLIC`；
  `management.default_credentials: true` → `BROKER-MANAGEMENT-DEFAULT-CREDS`；
  `admin_api_public: true` → `BROKER-ADMIN-API-PUBLIC`。
- `inter_broker_plaintext: true` 或 `transport.inter_broker_tls: false` → `BROKER-INTERBROKER-PLAINTEXT`。
- `auto_create_topics: true` → `BROKER-AUTO-CREATE-TOPICS`；`delete_topic_enable: true` →
  `BROKER-DELETE-TOPIC-ENABLED`；`audit_log_enabled: false` → `BROKER-AUDIT-LOG-DISABLED`。
- `message_max_bytes` 为 0 / 负数 / `unlimited` / 大于 100 MiB → `BROKER-MESSAGE-SIZE-UNBOUNDED`。
- `retention_hours` 为负数 / `unlimited` → `BROKER-RETENTION-UNBOUNDED`。
- `multi_tenant.enabled: true` 且 `tenant_isolation` 不为 `true` → `BROKER-TENANT-ISOLATION-MISSING`。
- `plugins.untrusted: true` 或 `plugin_dir_writable: true` → `BROKER-UNTRUSTED-PLUGIN`。
- 缺失核心字段（`transport.tls_enabled`、`authentication.enabled`、`authorization.acl_enabled`、
  `management.enabled`、`audit_log_enabled`、`message_max_bytes`、`retention_hours`）会输出
  `BROKER-INCOMPLETE-POSTURE`（info）。

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认 | 配置 / 导出明确显示 | `listeners=PLAINTEXT://0.0.0.0:9092`（配置:行） |
| 导出推断 | 由导出结构或组合推断 | ACL 导出中存在 `User:*` + `ALL` |
| 假设（待验证） | 需要人工 / 动态确认 | 某个主体是否实际被应用使用 |
| UNVERIFIED | 字段缺失或无法核对 | 导出没有 `management.public` 字段 |

不编造 listener 类型、认证机制、ACL 规则、保留期或管理面配置；引用产品默认值时注明官方文档版本与日期。

## 4. 优先级矩阵

| 优先级 | 典型条件 | 例子（规则 id） |
|:---|:---|:---|
| P0 / high | 明文传输、匿名 / 默认凭据、ACL 关闭、管理面公开、租户未隔离、不可信插件 | `BROKER-TRANSPORT-PLAINTEXT`、`BROKER-ANONYMOUS-ACCESS`、`BROKER-DEFAULT-CREDENTIALS`、`BROKER-GUEST-ENABLED`、`BROKER-ACL-DISABLED`、`BROKER-ALLOW-EVERYONE-NO-ACL`、`BROKER-MANAGEMENT-PUBLIC`、`BROKER-ADMIN-API-PUBLIC`、`BROKER-TENANT-ISOLATION-MISSING`、`BROKER-UNTRUSTED-PLUGIN` |
| P1 / medium | 传输加固、主体过宽、自动建主题、内部明文复制 | `BROKER-TLS-WEAK-VERSION`、`BROKER-MTLS-DISABLED`、`BROKER-SASL-PLAINTEXT`、`BROKER-WILDCARD-ADMIN`、`BROKER-PRINCIPAL-OVERPRIVILEGED`、`BROKER-MANAGEMENT-DEFAULT-CREDS`、`BROKER-INTERBROKER-PLAINTEXT`、`BROKER-AUTO-CREATE-TOPICS` |
| P2 / low | 治理与加固项 | `BROKER-CLIENT-CERT-OPTIONAL`、`BROKER-DELETE-TOPIC-ENABLED`、`BROKER-AUDIT-LOG-DISABLED`、`BROKER-MESSAGE-SIZE-UNBOUNDED`、`BROKER-RETENTION-UNBOUNDED` |
| info | 字段缺失、需补证 | `BROKER-INCOMPLETE-POSTURE` |

## 5. 根因修复模式

- **明文 listener**：改为 TLS listener（Kafka `SASL_SSL` / `SSL`，RabbitMQ TLS listener），移除明文
  listener；仅本地受控 sidecar 例外并记录边界。
- **匿名 / 默认凭据**：关闭匿名认证；删除或限制 guest；更换默认凭据；`PLAIN` / `LOGIN` 仅允许在 TLS 上。
- **ACL**：启用 authorizer；Kafka 设 `allow.everyone.if.no.acl.found=false`；按主体最小权限重写 ACL；
  移除 `User:*` 通配管理员。
- **管理面**：管理 UI / API 绑定内网、加认证代理 / SSO、更换默认凭据、审计管理操作；Admin API 同样收敛。
- **内部复制**： broker 间 / 跨机房复制启用 TLS / SASL_SSL。
- **主题治理**：`auto.create.topics.enable=false`、`delete.topic.enable=false` 或严格授权；设置消息大小
  与保留期上限；启用配额。
- **多租户**：命名空间 / 主题前缀 + ACL + 配额隔离；未隔离则拆分集群。
- **插件**：只加载可信插件、锁定插件目录权限、记录清单与来源。

## 6. 回归与复核

- 修复后重新导出姿态 JSON 并重跑脚本；确认 high / medium 规则不再命中，`BROKER-INCOMPLETE-POSTURE`
  不增加。
- 动态复核（由授权团队在隔离环境执行）：listener 握手、匿名 / guest 拒绝、ACL 拒绝、管理面可达性、
  自动建主题与消息大小行为；不在本 skill 的静态脚本范围内。
- 配置变更走代码评审 / GitOps；对无法修复的例外记录补偿控制、负责人、到期时间与复审计划。

## 7. 报告模板

```text
## 消息中间件安全姿态评审（<集群> / <产品版本> / <环境>）
- 范围与证据来源：
- listener / 管理面 / 复制链路清单：
- 认证与 ACL 矩阵：
- 主题治理 / 资源上限 / 审计：
- 高风险候选（规则 id / 字段 / 影响 / 证据）：
- 中低风险与加固项：
- 未确认项（UNVERIFIED）：
- 修复计划（根因 / 负责人 / 回归方式 / 复核时间）：
- 脱敏说明：
```
