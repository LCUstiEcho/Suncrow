# 消息中间件安全评审检查表（broker review checklist）

逐项记录：集群 / broker、字段原始值、证据来源（配置文件:行 / CRD / 托管参数导出 / 管理面只读导出）、
UTC 时间。未知写 `UNVERIFIED`；不要把「未导出」当作「已关闭」。

## 1. 范围与集群清单

- [ ] 集群 / broker、产品与版本、环境、部署形态（自建 / 托管 / 容器）、负责人。
- [ ] 所有 listener：协议（PLAINTEXT / SSL / SASL_PLAINTEXT / SASL_SSL / AMQP / MQTT / STOMP）、端口、
      绑定地址、暴露范围（公网 / 内网 / 仅 sidecar）。
- [ ] 管理面与监控：Kafka UI / AKHQ / Cruise Control / RabbitMQ Management / Prometheus plugin。
- [ ] 跨集群复制、MirrorMaker / Shovel / Federation 链路；多租户命名空间与主题前缀。

## 2. 传输安全

| 检查项 | 安全基线 | 规则 id |
|:---|:---|:---|
| 客户端 listener | TLS（SSL / SASL_SSL） | `BROKER-TRANSPORT-PLAINTEXT` |
| 明文 listener | 无，或仅本地受控 sidecar | `BROKER-TRANSPORT-PLAINTEXT` |
| 最低 TLS 版本 | 1.2 及以上 | `BROKER-TLS-WEAK-VERSION` |
| mTLS | 服务间认证优先 required | `BROKER-MTLS-DISABLED` / `BROKER-CLIENT-CERT-OPTIONAL` |
| 客户端 CA | `required` 时必须配置并轮换 | `BROKER-CLIENT-CA-MISSING` |
| broker 间 / 复制 | 加密，不因内网默认明文 | `BROKER-INTERBROKER-PLAINTEXT` |

- [ ] 证书链、主机名、续期、私钥保护交 `crypto-tls-review`。
- [ ] Kafka `security.inter.broker.protocol` / RabbitMQ 集群通信 TLS 已核对（按产品版本）。

## 3. 认证与凭据

- [ ] 认证启用（`authentication.enabled`）；匿名访问关闭（`authentication.anonymous: false`）。
- [ ] RabbitMQ `guest` 不远程可用（`loopback_users.guest = true` 或删除 guest）→ `BROKER-GUEST-ENABLED`。
- [ ] 默认凭据全部更换（Kafka 无默认账号但 Jaas / UI 可能有；RabbitMQ guest、管理面默认账号）
      → `BROKER-DEFAULT-CREDENTIALS`。
- [ ] SASL 机制：`SCRAM-SHA-512` / `GSSAPI` / `OAUTHBEARER` 优先；`PLAIN` / `LOGIN` 只在 TLS 之上
      → `BROKER-SASL-PLAINTEXT`；禁止 `PLAINTEXT` 机制。
- [ ] 凭据存储、轮换、分发交 `crypto-secrets-review`；报告不写密码原文。

## 4. 授权与主体范围

- [ ] ACL / authorizer 启用（`authorization.acl_enabled: true`）→ `BROKER-ACL-DISABLED`。
- [ ] Kafka `allow.everyone.if.no.acl.found=false` → `BROKER-ALLOW-EVERYONE-NO-ACL`。
- [ ] 不存在通配管理员主体（`*` + Admin / All）→ `BROKER-WILDCARD-ADMIN`。
- [ ] 主体按生产 / 消费 / 管理最小权限拆分 → `BROKER-PRINCIPAL-OVERPRIVILEGED`。
- [ ] 消费组、事务 ID、主题创建 / 删除权限逐项最小化；跨团队共享主体已评审。
- [ ] RabbitMQ 用户 / vhost 权限（configure / write / read）最小化；`administrator` 标签仅限管理员。

## 5. 管理面与 Admin API

- [ ] 管理 UI / API 不暴露公网（`management.public: false`）→ `BROKER-MANAGEMENT-PUBLIC`。
- [ ] 管理面默认凭据已更换 → `BROKER-MANAGEMENT-DEFAULT-CREDS`。
- [ ] Admin API（Kafka Admin API / Cruise Control / RabbitMQ HTTP API）不公开 → `BROKER-ADMIN-API-PUBLIC`。
- [ ] 管理面强制认证 / SSO / 内网代理；管理操作有审计；管理面主体与数据面主体分离。

## 6. 主题治理、资源上限与审计

- [ ] 自动创建主题关闭（Kafka `auto.create.topics.enable=false`）→ `BROKER-AUTO-CREATE-TOPICS`。
- [ ] 客户端删除主题关闭或严格授权（`delete.topic.enable`）→ `BROKER-DELETE-TOPIC-ENABLED`。
- [ ] 审计日志启用（管理操作、ACL 变更、认证失败、主题变更）→ `BROKER-AUDIT-LOG-DISABLED`；日志脱敏，
      不记录消息负载。
- [ ] 消息大小上限（脚本阈值 100 MiB）→ `BROKER-MESSAGE-SIZE-UNBOUNDED`。
- [ ] 保留期明确，不为无限 / 负值 → `BROKER-RETENTION-UNBOUNDED`。
- [ ] 配额（生产 / 消费速率、连接数、请求百分比）已配置，避免单主体耗尽集群。

## 7. 多租户与插件

- [ ] 多租户集群有显式隔离（命名空间 / 主题前缀 / ACL / 配额）→ `BROKER-TENANT-ISOLATION-MISSING`。
- [ ] 只加载可信插件（Kafka Connect / RabbitMQ plugins / auth backends）→ `BROKER-UNTRUSTED-PLUGIN`。
- [ ] 插件目录 / 类路径对非管理员不可写；插件清单、来源、版本可追溯。

## 8. 证据记录模板

```text
集群 / broker / 产品版本 / 环境：
字段：原始值或脱敏摘要
功能理由：
证据来源：配置文件:行 / CRD / 管理面只读导出 / 导出字段
时间（UTC）：
判定：已确认 / 导出推断 / 假设（待验证）/ UNVERIFIED
规则 id（如有）：
说明：
```
