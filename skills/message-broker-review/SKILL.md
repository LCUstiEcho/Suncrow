---
name: message-broker-review
description: >
  Read-only, evidence-first review of message broker security posture (Kafka, RabbitMQ, Pulsar,
  NATS and managed equivalents): TLS / mTLS and listener exposure, anonymous and guest access,
  default credentials, SASL mechanisms, ACL / authorizer enforcement, wildcard administrators,
  management UI / admin API exposure, inter-broker encryption, auto-created topics, audit logging,
  message size and retention bounds, multi-tenant isolation and plugin trust. Use when assessing
  brokers you own or are authorized to review. Parses local JSON exports only; never connects to a
  broker, produces or consumes messages, calls management APIs, or modifies configuration.
---

# 消息中间件安全姿态评审（message broker security review）

对自有或已获书面授权的消息中间件（Kafka、RabbitMQ、Pulsar、NATS 及托管等价服务）做一次**只读、
证据优先**的安全姿态评审：从 broker 配置（`server.properties`、`rabbitmq.conf`、集群 CRD、云托管
参数）、ACL / 授权策略、管理面与监控配置中核对传输安全、认证与授权、管理面暴露、主题治理、审计与
多租户隔离。产出：集群 / broker 清单、原始证据快照、姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 姿态导出，不连接 broker、
不认证、不生产或消费消息、不列主题、不调用管理 / 管理 API、不执行插件、不修改任何配置。

## 与相邻 skill 的分工

- `database-security-review`：数据库引擎的姿态归它；本 skill 只评消息中间件（Kafka / RabbitMQ 等）。
- `network-service-review`：端口与服务暴露清单归它；本 skill 在已确认暴露后评 broker 协议与授权姿态。
- `cloud-iam-review`：云托管 broker 的控制面 IAM 归它；本 skill 评数据面（监听、认证、ACL、管理面）。
- `crypto-tls-review`：TLS 套件、证书链与续期归它；本 skill 只核对 broker 传输是否启用 TLS / 最低版本 /
  mTLS 与客户端 CA 配置。
- `crypto-secrets-review`：broker 凭据、SASL 密码、Keystore 的口令管理归它；本 skill 评是否存在默认
  凭据与匿名访问。
- `network-internal-review`：网段隔离与东西向可达性归它；本 skill 评 broker 自身的监听暴露与管理面。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 broker 集群与管理面；记录集群名、产品与版本、环境、
  部署形态（自建 / 托管 / 容器）与证据时间（UTC）。
- **只读采集**：使用仓库 / GitOps 配置、broker 配置文件、集群 CRD、云托管参数导出、管理面只读导出或
  人工整理的 JSON 姿态导出；不使用匿名客户端连接生产集群取样。
- **不动态触发**：不连接 listener、不尝试匿名 / 默认凭据登录、不生产 / 消费消息、不列主题或消费组、
  不调用管理 API / AdminClient、不启用插件、不发送大消息或异常 keepalive。
- **不改配置**：不修改 listener、TLS、认证、ACL、管理面、主题策略、保留期或插件；修复建议交授权方执行。
- **数据最小化**：报告不写 SASL 密码、Keystore 口令、令牌、内部主机名与真实消息内容；必要时用稳定
  别名替换。
- **证据优先**：区分「显式配置」「导出推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，不要默认安全；
  `0 条候选` 只表示没有命中规则，不表示 broker 已安全。

## Workflow

1. **范围与集群清单**
   - 列出集群 / broker、产品与版本（Kafka / RabbitMQ / Pulsar / NATS / 托管服务）、环境、部署形态、
     协议 listener（PLAINTEXT / SSL / SASL_PLAINTEXT / SASL_SSL / AMQP / MQTT / STOMP）与暴露范围。
   - 标出管理面（Kafka Admin / Cruise Control / AKHQ / Kafka UI；RabbitMQ Management / Prometheus
     plugin）、跨集群复制、多租户命名空间与主题前缀。

2. **只读材料采集**（检查表见 [`references/broker-review-checklist.md`](references/broker-review-checklist.md)）
   - 传输：listener 类型、TLS 开关、最低版本、客户端证书要求、客户端 CA、内部 / 跨机房复制链路加密。
   - 认证：认证开关、允许匿名、SASL 机制（SCRAM / GSSAPI / OAUTHBEARER / PLAIN / LOGIN）、guest 账号、
     默认凭据是否更改。
   - 授权：ACL / authorizer 是否启用、`allow.everyone.if.no.acl.found`、通配管理员、主体最小权限。
   - 管理面：是否启用、是否公网、是否默认凭据、Admin API 是否公网。
   - 主题治理：自动创建主题、客户端删除主题、消息大小上限、保留期、审计日志。
   - 多租户与插件：租户隔离、不可信插件、插件目录可写。

3. **传输安全**
   - 客户端 listener 启用 TLS（Kafka `SSL` / `SASL_SSL`；RabbitMQ TLS listener）；明文 listener 仅限
     本地受控 sidecar 或已明确隔离的内部网段，并记录边界与到期时间。
   - 最低 TLS 1.2（以官方支持矩阵与合规要求为准）；证书链 / 续期由 `crypto-tls-review` 评。
   - 客户端证书认证 `required` 时确认已配置客户端 CA；`optional` 只用于过渡并写清到期时间。
   - broker 间 / 跨机房复制链路同样加密，不因「内网」默认明文。

4. **认证与默认凭据**
   - 关闭匿名访问；生产不允许匿名 producer / consumer / 管理操作。
   - RabbitMQ 禁用 guest 远程访问（`loopback_users.guest = true` 或删除 guest）；其他产品确认无默认
     测试账号。
   - 默认凭据全部更换；SASL `PLAIN` / `LOGIN` 只在 TLS 之上允许，`PLAINTEXT` 机制需有明确理由。
   - 凭据管理（轮换、存储、最小权限）交 `crypto-secrets-review`；本 skill 只评配置状态。

5. **授权与主体范围**
   - ACL / authorizer 必须启用；Kafka `allow.everyone.if.no.acl.found` 必须为 `false`。
   - 主题 / 消费组 / 集群操作按主体最小权限授予；禁止普通应用拥有通配 + 管理员权限。
   - 区分生产 / 消费 / 管理主体；跨团队共享主体需评审；与 `cloud-iam-review` 核对云托管控制面身份。

6. **管理面与 admin API**
   - Management UI / API 不暴露公网；需要时经 SSO / 认证代理 / 内网访问。
   - 管理面默认凭据更换；管理面权限与数据面主体分离；审计管理操作。
   - Admin API（如 Kafka 管理 API、Cruise Control、RabbitMQ HTTP API）不公开，或强认证 + 网络边界。

7. **主题治理、资源上限与审计**
   - 生产关闭自动创建主题（Kafka `auto.create.topics.enable=false`）；客户端删除主题关闭
     （`delete.topic.enable=false`）或严格授权。
   - 设置消息大小上限（脚本阈值 100 MiB）与保留期；保留期不得为无界 / 负值（无限）。
   - 审计日志启用（管理操作、ACL 变更、认证失败、主题变更），日志脱敏且不记录消息负载。

8. **多租户与插件**
   - 多租户集群必须显式租户隔离（命名空间 / 主题前缀 / ACL / 配额）；未隔离则按高危候选。
   - 只加载可信插件；插件目录对非管理员不可写；记录插件清单与来源（与 `supply-chain-intake-review`
     协作）。

9. **证据、优先级与修复**
   - 优先级：明文传输 / 匿名访问 / 默认凭据 / ACL 关闭 / 管理面公开 / 租户未隔离 / 不可信插件 →
     mTLS 缺失 / 通配管理员 / 自动建主题 / 内部明文复制 → 删除主题 / 审计 / 消息大小 / 保留期。
   - 每条结论写：集群 / broker、字段原始值、证据来源与 UTC 时间、为什么构成风险、可验证的根因修复与
     复核方式；未确认项单列。

## Evidence and Uncertainty

- 证据形态：`来源 + 集群 / broker / 环境 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；管理面截图只作
  辅助，优先保留机器可核对的配置键与导出字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造 listener
  类型、认证机制、ACL 规则、保留期或管理面配置。
- 区分 `未导出` 与 `显式为不安全`：没有 `transport.tls_enabled` 是未知，`tls_enabled: false` 才是
  明文；没有 `authorization.acl_enabled` 不能写成「ACL 已关闭」。
- 对产品默认值（如 Kafka 自动建主题默认 true、RabbitMQ guest 默认仅 localhost、消息大小默认值）
  必须引用当前官方文档或配置源码，不凭记忆断言。

## Verification

- [ ] 授权范围、集群 / broker / listener / 环境与证据时间（UTC）已确认。
- [ ] TLS / 最低版本 / 明文 listener / mTLS / 客户端 CA / broker 间加密已核对。
- [ ] 认证开关、匿名访问、guest、默认凭据、SASL 机制已核对。
- [ ] ACL / authorizer、`allow.everyone.if.no.acl.found`、通配管理员、主体最小权限已核对。
- [ ] 管理面 / Admin API 暴露与凭据已核对。
- [ ] 自动建主题、删除主题、审计日志、消息大小、保留期已核对。
- [ ] 多租户隔离与插件可信性已核对。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未连接 broker、未生产 / 消费消息、未调用管理 API。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_broker_posture.py`](scripts/check_broker_posture.py) 是本 skill 自带的只读、离线检查脚本：
解析本地 JSON / JSONL 姿态导出，不连接 broker、不生产 / 消费消息、不调用管理 API、不修改输入。

```bash
python skills/message-broker-review/scripts/check_broker_posture.py --input broker-posture.json
python skills/message-broker-review/scripts/check_broker_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 25 条规则覆盖明文传输 / 弱 TLS / mTLS / 客户端 CA、匿名 / guest / 默认凭据、SASL PLAIN
  无 TLS、ACL 关闭 / `allow.everyone.if.no.acl.found` / 通配管理员 / 主体过度授权、管理面公开 /
  默认凭据、Admin API 公开、内部复制明文、自动建主题、删除主题、审计日志、消息大小 / 保留期无界、
  多租户隔离、不可信插件与完整性提示。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合 broker 配置、ACL 导出与部署拓扑人工
  确认；单元测试 `tests/test_check_broker_posture.py` 在仓库夹具上离线实跑通过，**未在真实 broker /
  集群 / 管理面上实跑**。

## References

- [`references/broker-review-checklist.md`](references/broker-review-checklist.md) — listener 与传输、
  认证与凭据、ACL / 主体、管理面、主题治理、多租户与插件检查表（含 Kafka / RabbitMQ 常见配置键）。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读导出
  字段、证据分级、优先级矩阵、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体配置键与默认值以官方最新文档为准）：

- Apache Kafka Security: <https://kafka.apache.org/documentation/#security>
- Apache Kafka Authorization and ACLs: <https://kafka.apache.org/documentation/#security_authz>
- RabbitMQ Access Control: <https://www.rabbitmq.com/docs/access-control>
- RabbitMQ TLS Support: <https://www.rabbitmq.com/docs/ssl>
- RabbitMQ Management Plugin: <https://www.rabbitmq.com/docs/management>
- RabbitMQ Production Checklist: <https://www.rabbitmq.com/docs/production-checklist>

## 维护信息

- 可执行层：`scripts/check_broker_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_broker_posture.py` 在仓库夹具上离线实跑通过，**未在真实 broker 上实跑**；
  下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 B（`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit
  `87435c9`）的消息队列 / 中间件安全主题与 A（`Hi-FullHouse/CyberSecurity-Skills`，MIT，commit
  `67d35c0`）的中间件 / 服务暴露主题；为 `Inspired by ... reference only, no text copied`；
  正文、references 与脚本均为自有措辞 / 自写实现。
