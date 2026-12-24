---
name: service-mesh-review
description: >
  Read-only review of service mesh posture from local exports: control plane version, patches, admin
  exposure, internal mTLS, auth, webhook fail mode, RBAC, audit logs; mesh and per-namespace mTLS
  mode, PeerAuthentication, SDS, cert TTL and rotation, trust domain isolation; sidecar injection,
  plaintext workloads, host-network / privileged / root pods, token automount, image pinning, proxy
  drift; default-deny authorization, wildcard rules, JWT audience / issuer validation, ext_authz
  fail-closed, identity header sanitization, legacy allow-all; ingress gateway TLS floor, redirect,
  host allowlist, cert rotation, direct pod exposure, admin ports; egress registry-only control,
  egress gateway, TLS origination, audit; timeouts, retries, outlier detection, connection limits,
  circuit breaking; access logs, metrics, tracing, sensitive headers, Envoy admin / debug endpoints.
  Covers Istio, Linkerd, Consul, Envoy Gateway, App Mesh etc. Local exports only; never connects to
  clusters, calls the mesh API or changes policy.
---

# 服务网格安全姿态评审（Service mesh posture review）

对自有或已获书面授权的服务网格做一次**只读、证据优先**的姿态评审：从网格控制面配置导出、
namespace / 策略清单、网关配置、工作负载准入策略与可观测性配置中，核对控制面暴露、工作负载
身份（mTLS / SDS / 证书生命周期）、授权策略（默认拒绝、JWT、ext_authz）、入口网关 TLS、
出网管控、流量韧性配置与遥测面。产出：网格与集群清单、证据快照、姿态矩阵、风险优先级与
可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Istio、Linkerd、Consul Connect、Envoy Gateway、AWS App Mesh
及同类服务网格；脚本只解析本地 JSON / JSONL 导出，不连接集群、不调用 Kubernetes 或网格
控制面 API、不探测 Envoy admin 端口（15000 / 15020 / 15014 等）、不读取工作负载证书、不向
网格发送任何流量、不修改任何策略。

## 与相邻 skill 的分工

- `kubernetes-control-plane-review`：Kubernetes 控制面组件（apiserver / etcd / kubelet）自身的
  配置姿态；本 skill 只评网格控制面与网格数据面策略，不重复集群控制面基线。
- `cloud-container-review`：Pod 安全上下文、工作负载 RBAC、镜像来源与 NetworkPolicy；本 skill
  只把「是否强制注入 sidecar、是否允许特权 / hostNetwork / root、token 是否自动挂载」作为
  网格准入与身份项，不重复工作负载清单审计。
- `container-runtime-review` 与 `container-registry-review`：运行时隔离与镜像仓库；本 skill
  只评网格侧的工作负载身份与镜像 digest 固定姿态。
- `api-gateway-review`：通用 API 网关的认证、限流与路由策略；本 skill 只评网格入口网关
  （Ingress / Gateway API）的 TLS、host 允许列表、证书轮换与管理端口。
- `crypto-tls-review` 与 `crypto-jwt-review`：通用 TLS / JWT 方法论；本 skill 只评网格策略里
  的 TLS 下限、证书 TTL、JWT audience / issuer 校验是否启用。
- `network-service-review`、`network-internal-review`：主机 / 内网服务暴露与横向移动；本 skill
  评网格内的东西向授权与出网管控。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的网格、集群、namespace 与工作负载；记录平台与版本、
  环境、导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：只读取控制面配置导出、策略清单（YAML 转 JSON）、网关配置、准入策略与可观测性
  配置；不持有或使用 kubeconfig 去查询线上 API。
- **不主动探测**：不连接集群、不调用网格 API、不请求 Envoy admin / stats / config_dump /
  clustering 端点、不读取或导出工作负载证书与私钥、不做端口扫描或服务探测。
- **不发送流量**：不以业务请求、重试风暴、故障注入或绕过 mTLS 的方式验证策略；动态验证只在
  明确授权且隔离的测试网格中进行，且由具备执行能力的 agent 按授权范围执行。
- **不执行写操作**：不新增 / 修改 / 删除 AuthorizationPolicy、PeerAuthentication、
  DestinationRule、Gateway、VirtualService、Sidecar 或准入配置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 JWT 原文、Cookie、Authorization 头、客户端证书私钥、
  服务账号 token 或用户 PII；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能被更具体的 namespace / workload 级策略覆盖，也可能被
  `ALLOW` 与 `DENY` 的叠加顺序影响；未导出的命名空间 / 网关 / 工作负载按 `UNVERIFIED` 处理，
  `0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写绕过 mTLS、伪造身份头、
  打爆 Envoy admin、JWT 伪造或 ext_authz 绕过的利用步骤。

## Workflow

1. **范围与网格清单**
   - 列出网格平台 / 版本 / 补丁级别、控制面部署形态（自建 / 托管）、集群与环境、纳入网格的
     namespace 与工作负载规模、入口 / 出口网关。
   - 记录导出源（控制面配置、策略清单、网关配置、准入配置、遥测配置）、哈希与导出时间（UTC）；
     未覆盖的 namespace / 网关 / 工作负载单列 `UNVERIFIED`。
2. **控制面暴露与准入**
   - 控制面版本受支持、不在 EOL、补丁在 SLA 内；admin / debug 接口不对公网开放；控制面内部
     通信强制 mTLS；API 需强认证；RBAC 开启；审计日志开启。
   - 准入 webhook `failurePolicy` 为 `Fail` 且超时有上界，避免 fail-open 或拖垮控制面。
3. **工作负载身份（mTLS / SDS / 证书）**
   - 网格级 mTLS 为 `STRICT`；无 `PERMISSIVE` namespace；`PeerAuthentication` 显式强制 STRICT；
     禁用明文工作负载加入网格。
   - 密钥经 SDS 下发，证书 TTL 短（≤ 168 小时）且自动轮换；信任域按租户 / 环境隔离。
4. **授权策略**
   - 默认拒绝（无 `ALLOW` 即拒绝）；无通配 principal / method / path；启用 RBAC 与 JWT 请求
     认证并校验 audience 与 issuer；敏感路由启用 ext_authz 且 fail-closed；清理客户端可伪造
     的身份头；移除遗留 allow-all 策略。
5. **工作负载准入与代理**
   - 强制 sidecar / proxy 注入；不允许 privileged、hostNetwork、root、token 自动挂载；
     镜像按 digest 固定、丢弃全部 capability；代理版本与控制面一致，无漂移。
6. **入口网关与出网**
   - 入口网关强制 TLS ≥ 1.2、HTTP 跳转 HTTPS、host 允许列表、自动化证书轮换、WAF、无直接
     Pod 暴露、admin / stats 端口不对外。
   - 出网 `REGISTRY_ONLY` 或等价允许列表、强制 egress gateway、由网格发起 TLS、出网审计。
7. **流量韧性与遥测**
   - 默认超时、重试上限与重试预算、异常点驱逐、连接池上限、熔断；访问日志 / 指标 / 链路追踪
     开启；访问日志不记录敏感头；Envoy admin 仅 localhost；关闭 debug 端点；遥测接收端认证。
8. **输出与交接**
   - 生成网格 / namespace × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交
     `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、namespace / gateway 别名或控制台记录。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `MESH-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、namespace 数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/service-mesh-review/scripts/check_service_mesh.py --input ./exports/service-mesh.json
python skills/service-mesh-review/scripts/check_service_mesh.py --input ./exports --json --fail-on high
python skills/service-mesh-review/scripts/check_service_mesh.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 64 条规则覆盖控制面 EOL / 补丁 / 暴露 / 内部 mTLS / 认证 / webhook / RBAC / 审计、
  mTLS 模式 / PERMISSIVE namespace / PeerAuthentication / SDS / 证书 TTL 与轮换 / 信任域、
  sidecar 注入 / 明文工作负载 / hostNetwork / privileged / root / token 自动挂载 / 镜像固定 /
  capability / 代理漂移、默认拒绝 / 通配规则 / RBAC / JWT / ext_authz / 身份头 / 遗留
  allow-all、入口网关 TLS / 跳转 / host / WAF / 证书 / 直接暴露 / admin 端口、出网白名单 /
  egress gateway / TLS 发起 / 审计、超时 / 重试 / 驱逐 / 连接池 / 熔断、访问日志 / 指标 /
  链路 / 敏感头 / Envoy admin / debug 端点 / 遥测认证与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `MESH-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合网格实际策略、namespace 覆盖与业务上下文人工确认；单元测试
  `tests/test_check_service_mesh.py` 在仓库夹具上离线实跑通过，**未在真实网格集群上实跑**。

## References

- [`references/service-mesh-review-checklist.md`](references/service-mesh-review-checklist.md) —
  `MESH-1..MESH-50`：范围与网格清单、控制面暴露与准入、工作负载身份、授权策略、入口网关、
  出网管控、流量韧性与遥测、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- Istio 官方文档（Security、PeerAuthentication、AuthorizationPolicy、Gateway）:
  <https://istio.io/latest/docs/concepts/security/>
- Linkerd 官方文档（Automatic mTLS、AuthorizationPolicy、Server）:
  <https://linkerd.io/2-edge/features/server-policy/>
- Consul Connect 官方文档（Intentions、mTLS、Service Mesh）:
  <https://developer.hashicorp.com/consul/docs/connect>
- Envoy 官方文档（mTLS、ext_authz、outlier detection、admin interface）:
  <https://www.envoyproxy.io/docs/envoy/latest/>
- NIST SP 800-204A（Building Secure Microservices-based Applications Using Service-Mesh Architecture）:
  <https://csrc.nist.gov/pubs/sp/800/204/a/final>

## 维护信息

- 可执行层：`scripts/check_service_mesh.py` 自研离线只读脚本；单元测试
  `tests/test_check_service_mesh.py` 在仓库夹具上离线实跑通过，**未在真实网格集群上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`kubernetes-control-plane-review` 侧重集群控制面、
  `cloud-container-review` 侧重工作负载、`api-gateway-review` 侧重通用 API 网关，服务网格的
  东西向身份、授权策略与网关 / 出网策略没有专门落点）；概念对照 NIST SP 800-204A 与 Istio /
  Linkerd / Consul / Envoy 官方文档。未复制任何上游正文、payload 或脚本。
