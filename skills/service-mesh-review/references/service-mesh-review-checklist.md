# 服务网格安全评审检查表

按第 1–8 节顺序评审。每条检查项都要记录：结论（通过 / 缺口 / `UNVERIFIED`）、证据来源
（导出文件、字段路径、策略对象）与验证时间（UTC）。`MESH-*` 编号只用于引用，本表与脚本
规则（`MESH-*` 规则 id）不是一一对应关系。

## 1. 范围与网格清单

- [ ] `MESH-1` 记录网格平台（Istio / Linkerd / Consul Connect / Envoy Gateway / App Mesh 等）、
  版本、补丁级别与控制面部署形态（自建 / 托管）。
- [ ] `MESH-2` 列出纳入网格的集群、namespace、工作负载规模、环境（生产 / 预发 / 测试）与授权范围。
- [ ] `MESH-3` 记录入口网关、出口网关、东西向网关及其暴露的监听地址与端口。
- [ ] `MESH-4` 记录每份导出源（控制面配置、策略清单、网关配置、准入配置、遥测配置）、版本 / 哈希
  与导出时间（UTC）。
- [ ] `MESH-5` 未导出的 namespace、网关或工作负载单列 `UNVERIFIED`，不因未导出而视为通过。

## 2. 控制面暴露与准入

- [ ] `MESH-6` 控制面版本受厂商支持、不在 EOL，补丁 / 小版本在 SLA 内（≤ 180 天）。
- [ ] `MESH-7` 控制面 admin、debug、metrics 接口不对公网开放，仅管理网段或跳板可达。
- [ ] `MESH-8` 控制面内部组件通信（istiod / xds / 证书签发）强制 mTLS。
- [ ] `MESH-9` 控制面 API（Kubernetes 或网格 CRD）访问需强认证，服务账号最小权限。
- [ ] `MESH-10` 控制面 RBAC 开启，写策略 / 改网格配置的角色仅授予平台团队。
- [ ] `MESH-11` 控制面审计日志开启并外发到集中日志，保留期满足合规要求。
- [ ] `MESH-12` 准入 webhook `failurePolicy` 为 `Fail`，避免策略组件不可用时 fail-open。
- [ ] `MESH-13` 准入 webhook 超时有上界（≤ 30 秒），避免控制面被慢 webhook 拖垮。

## 3. 工作负载身份（mTLS / SDS / 证书）

- [ ] `MESH-14` 网格级 mTLS 模式为 `STRICT`，不存在 `PERMISSIVE` 或 `DISABLE` 的全局配置。
- [ ] `MESH-15` 不存在长期停留在 `PERMISSIVE` 的 namespace；迁移窗口有到期日与负责人。
- [ ] `MESH-16` 每个业务 namespace 有显式 `PeerAuthentication`（或等价策略）强制 `STRICT`。
- [ ] `MESH-17` 工作负载证书经 SDS 动态下发，不落盘为长期静态 Secret。
- [ ] `MESH-18` 工作负载证书 TTL 短（≤ 168 小时，默认 24 小时量级）且自动轮换。
- [ ] `MESH-19` 证书轮换 / 签发失败有告警与回退手册，不因 CA 不可用导致全网中断。
- [ ] `MESH-20` 信任域（trust domain）与根 CA 按租户 / 环境隔离，不跨边界共享。
- [ ] `MESH-21` 禁用或严格限制明文工作负载加入网格；不能注入 sidecar 的工作负载单独登记并补偿控制。

## 4. 授权策略

- [ ] `MESH-22` 默认拒绝：namespace / 工作负载在没有任何 `ALLOW` 策略时拒绝流量，而非默认放行。
- [ ] `MESH-23` 授权规则不使用通配 principal、通配 method 或通配 path；按 service account / SPIFFE ID 收窄。
- [ ] `MESH-24` 启用 RBAC 风格授权（Istio `AuthorizationPolicy` / Linkerd `AuthorizationPolicy` / Consul intentions）。
- [ ] `MESH-25` 面向用户的南北向路由启用 JWT 请求认证，并校验签名算法与密钥来源。
- [ ] `MESH-26` 校验 JWT `aud` 与 `iss`，拒绝受众或签发者不匹配的令牌。
- [ ] `MESH-27` 敏感路由启用 `ext_authz`（外部授权），且授权服务不可用时 fail-closed。
- [ ] `MESH-28` 清理客户端可伪造的身份头（`x-forwarded-user`、`x-auth-request-*`、`x-user` 等），
  不让上游直接信任。
- [ ] `MESH-29` 移除遗留的 allow-all 策略、迁移期临时放行规则与调试用通配规则。
- [ ] `MESH-30` 授权策略纳入 GitOps / 版本控制，变更经评审并留有审计记录。

## 5. 入口网关

- [ ] `MESH-31` 对外入口网关强制 TLS，不直接接受明文 HTTP 业务流量；HTTP 仅做 301 / 308 跳转。
- [ ] `MESH-32` 网关 TLS 下限 ≥ 1.2，禁用弱套件与 SSLv3 / TLS 1.0 / 1.1。
- [ ] `MESH-33` 网关证书由受信 CA 签发、与 host 匹配、未临近到期，且自动轮换（cert-manager / SDS / ACME）。
- [ ] `MESH-34` gateway 的 host 使用明确允许列表，不使用 `*` 或 any-host 承接全部域名。
- [ ] `MESH-35` 入口网关前有 WAF / 请求过滤 / 速率限制，尤其对认证与上传接口。
- [ ] `MESH-36` 业务工作负载不通过 NodePort / LoadBalancer / Ingress 直接暴露而绕过网格网关。
- [ ] `MESH-37` 网关 admin / stats / 控制端口（15000 / 15020 / 15021 / 9901 等）不对公网或业务网开放。

## 6. 出网管控

- [ ] `MESH-38` 出网受 `REGISTRY_ONLY` 或等价 allowlist 约束，禁止任意公网访问。
- [ ] `MESH-39` 外部目的地经 egress gateway 统一出口，策略与审计集中。
- [ ] `MESH-40` 出网策略不使用通配 host / 通配 IP 段；按域名 / 端口 / 用途逐条登记。
- [ ] `MESH-41` 由网格发起 TLS（TLS origination / SNI）并在允许时做证书校验；出网访问记入审计日志。

## 7. 流量韧性与遥测

- [ ] `MESH-42` 配置默认请求超时与按路由的超时，避免线程 / 连接被慢下游拖死。
- [ ] `MESH-43` 重试有上限并配置重试预算（retry budget），防止重试风暴放大故障。
- [ ] `MESH-44` 启用异常点驱逐（outlier detection）与熔断，隔离不健康实例。
- [ ] `MESH-45` 配置连接池上限（HTTP / TCP / 每主机），避免容量耗尽。
- [ ] `MESH-46` 访问日志、指标与分布式追踪开启；访问日志对 `Authorization`、`Cookie`、身份头脱敏。
- [ ] `MESH-47` Envoy / 代理 admin 接口仅监听 localhost 或管理网段；关闭 `config_dump` / `debug` 等调试端点暴露。
- [ ] `MESH-48` 遥测接收端（collector / Jaeger / Prometheus）需认证且链路加密，遥测数据不落明文公网。

## 8. 输出与交接

- [ ] `MESH-49` 输出「网格 / namespace × 控制项」矩阵：通过 / 缺口 / `UNVERIFIED`，附证据与 UTC 时间。
- [ ] `MESH-50` 缺口按严重度排序，给出根因修复、回归验证方式与负责人；候选交 `vuln-triage` / `pentest-report`。
