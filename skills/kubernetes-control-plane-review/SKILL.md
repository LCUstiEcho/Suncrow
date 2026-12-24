---
name: kubernetes-control-plane-review
description: >
  Read-only, evidence-first review of Kubernetes control-plane security posture from local exports:
  API server anonymous auth, authorization modes and always-allow paths, admission plugins, audit
  logging, encryption at rest and KMS providers, ServiceAccount issuer and bound tokens, etcd TLS
  and client certificate authentication, etcd exposure / encryption / backups, kubelet anonymous
  auth, authorization mode, read-only port and certificate rotation, scheduler / controller-manager
  profiling and bind addresses, RBAC cluster-admin bindings and wildcard permissions, control-plane
  certificate expiry and public API endpoint exposure. Use for authorized reviews of clusters you
  own. Parses local exports only; never calls the Kubernetes API, reads Secrets, connects to etcd or
  kubelet, runs kubectl or changes cluster configuration.
---

# Kubernetes 控制面安全姿态评审（Kubernetes control-plane posture review）

对自有或已获书面授权的 Kubernetes 集群做一次**只读、证据优先**的控制面姿态评审：从
`kube-apiserver` / `kube-controller-manager` / `kube-scheduler` / `kubelet` / etcd 的启动参数、
配置导出、静态 Pod 清单、加密与审计配置、RBAC 导出与证书清单中，核对认证授权、Secret
保护、etcd 信任边界、节点代理与 PKI 生命周期。产出：集群与组件清单、原始证据快照、姿态
矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意 Kubernetes 发行版（kubeadm、托管控制面、RKE、k3s 等）上
使用；脚本只解析本地 JSON / JSONL 导出，不调用 Kubernetes API、不读取 Secret / ConfigMap、
不连接 etcd / kubelet、不执行 kubectl、不修改任何配置。

## 与相邻 skill 的分工

- `cloud-container-review`：托管 Kubernetes 上的工作负载、Pod 安全上下文、RBAC 与 NetworkPolicy；
  本 skill 只评**控制面组件与 etcd / kubelet 自身**的配置姿态，不重复工作负载清单审计。
- `cloud-network-review`：VPC / 安全组 / 网络边界暴露；本 skill 只把「API server / etcd 是否
  对公网或全网开放」作为控制面姿态项，不重复安全组规则分析。
- `cloud-iam-review`：云 IAM 与工作负载身份；本 skill 只评集群内 RBAC 的高危绑定与
  ServiceAccount token 策略。
- `cloud-iac-review`：集群 IaC 源码与漂移；本 skill 以**部署后的组件配置 / 运行时导出**为准。
- `cicd-pipeline-review`：CI/CD 向集群部署所用的 ServiceAccount、kubeconfig 与 runner；本 skill
  评集群控制面自身。
- `crypto-tls-review`：证书链、套件与 TLS 通用方法论；本 skill 只看 API server / etcd / kubelet
  是否强制 TLS、最低版本与客户端证书认证。
- `crypto-secrets-review`：密钥与凭据生命周期；本 skill 只看集群 Secret 静态加密、KMS 集成与
  ServiceAccount token 绑定。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的集群、命名空间与云账号；记录集群名、发行版、版本、
  环境、云账号 / 订阅、导出时间（UTC）与证据来源。预发 / 测试环境结论不外推到生产。
- **只读离线**：优先使用组件启动参数（`ps` / 静态 Pod manifest / 配置文件导出）、`--encryption-provider-config`
  与 `--audit-policy-file` 的结构化摘要、etcd 配置导出、RBAC 只读导出（脱敏）、证书元数据与云
  控制面配置。脚本不连接任何集群端点。
- **不主动探测**：不调用 Kubernetes API / `kubectl proxy` / `kubectl exec`，不访问 6443 / 2379 /
  10250 / 10255，不读取或解密 Secret，不尝试匿名访问，不枚举 token，不做 RBAC 提权或逃逸。
  动态验证只在明确授权的隔离集群由具备执行能力的 agent 进行。
- **不执行写操作**：不修改 API server 参数、admission 配置、RBAC、加密配置、etcd 数据、证书或
  节点配置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 kubeconfig、bearer token、ServiceAccount JWT、私钥、
  Secret 明文、etcd 数据或审计日志原文；使用稳定别名与脱敏摘要。
- **导出不等于生效**：托管控制面（EKS / AKS / GKE 等）常隐藏实际 flags、admission 与 audit
  配置；RBAC 聚合、webhook 与云侧策略可能覆盖导出结果。缺字段按 `UNVERIFIED` 处理，
  `0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写匿名访问、token 窃取、
  提权、持久化或逃逸步骤。

## Workflow

1. **范围与组件清单**
   - 列出集群名、发行版与版本、控制面部署方式（self-managed / 托管）、节点角色、etcd 拓扑
     （stacked / external）、云账号 / 区域、暴露方式（公网 / 私有端点 / VPN / 堡垒机）。
   - 记录各组件配置来源（静态 Pod manifest、systemd unit、配置文件、托管控制面文档）、
     配置版本 / 哈希、导出时间（UTC）与负责人。
   - 区分「本地导出」「代码 / manifest 推断」「默认值」「未导出」；未导出项单列 `UNVERIFIED`。

2. **API server 认证与授权**
   - 是否关闭 `--anonymous-auth`；是否存在 `--authorization-mode=AlwaysAllow`；是否启用
     `Node` + `RBAC`（以及需要时的 `Webhook`）。
   - 是否仍启用静态 token、`--insecure-port`、`--insecure-bind-address` 或过宽的
     `--always-allow-paths`（例如 `/healthz` 之外的业务路径）。
   - `--profiling`、`--enable-swagger-ui`、调试端点与 `/metrics` 暴露是否最小化。
   - `--service-account-issuer` / `--service-account-audience` 是否使用集群专属值；
     `--service-account-lookup` 与 bound token 是否启用。

3. **准入、审计与 Secret 加密**
   - 启用 `NodeRestriction`、`PodSecurity`（或等价准入）并确认没有被显式 disable。
   - 审计是否开启、级别是否至少 `Metadata`、审计策略是否覆盖认证失败 / 敏感资源写入 /
     RBAC 变更、审计日志是否受保护且不公开。
   - Secret 静态加密是否开启、provider 是否为 KMS（而非 `identity` / 弱本地 provider）、
     KMS 密钥权限与轮换是否有记录。

4. **etcd 信任边界**
   - 客户端与 peer 监听是否都启用 TLS、是否要求客户端证书、是否禁用匿名访问。
   - 客户端监听地址是否为 `127.0.0.1` 或受保护内网；是否对公网 / 全网开放。
   - etcd 自身静态加密是否开启；备份是否启用、加密、离线 / 异地保存、最近一次备份时间。

5. **kubelet、scheduler 与 controller-manager**
   - kubelet：`authentication.anonymous.enabled=false`、`authorization.mode=Webhook`、
     `readOnlyPort=0`、`rotateCertificates=true`、client CA 与 TLS 最低版本。
   - scheduler / controller-manager：关闭 profiling、仅监听 localhost 或受保护内网、
     启用 TLS；ServiceAccount 私钥权限最小化。

6. **RBAC、ServiceAccount 与 PKI**
   - 默认 / 内置身份（`system:masters`、`cluster-admin`、匿名组、`system:authenticated`）是否
     被过度绑定；是否存在通配 `*` 权限或通配资源。
   - 长生命周期 ServiceAccount token 是否被 bound token 取代；token 受众与过期策略。
   - 控制面证书到期时间、CA 私钥保护、自动轮换与 kubeconfig 分发方式。

7. **输出与交接**
   - 生成姿态矩阵、按严重度排序的候选、每项的只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`。动态验证结果回填到「维护信息」前先确认授权范围。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、组件 flag 名称或 manifest 位置。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `KCP-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、集群版本、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/kubernetes-control-plane-review/scripts/check_k8s_control_plane_posture.py --input ./exports/k8s-posture.json
python skills/kubernetes-control-plane-review/scripts/check_k8s_control_plane_posture.py --input ./exports --json --fail-on high
python skills/kubernetes-control-plane-review/scripts/check_k8s_control_plane_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 39 条规则覆盖 API server 匿名认证 / 授权模式 / 静态 token / 不安全端口 / TLS / 客户端
  证书 / always-allow 路径 / profiling / 审计 / 准入 / 静态加密与 KMS / ServiceAccount issuer /
  请求体上限 / 公网暴露，etcd 客户端与 peer TLS / 匿名访问 / 暴露 / 加密 / 备份加密 / 异地 /
  备份时效，kubelet 匿名认证 / 授权 / 只读端口 / 证书轮换，RBAC 高危绑定 / 通配 / 节点限制 /
  长生命周期 token，证书到期与控制面监听。
- 输入结构见脚本 docstring；缺失核心字段按 `KCP-INCOMPLETE-POSTURE`（info）列出，不把缺失字段
  当成安全。
- 输出只是**启发式候选**，必须结合组件实际 flags、准入 webhook、云侧控制面与业务上下文人工
  确认；单元测试 `tests/test_check_k8s_control_plane_posture.py` 在仓库夹具上离线实跑通过，
  **未在真实集群上实跑**。

## References

- [`references/control-plane-review-checklist.md`](references/control-plane-review-checklist.md) —
  `KCP-1..KCP-50`：范围与组件、API server 认证授权、准入 / 审计 / 加密、etcd、kubelet、调度器、
  RBAC / ServiceAccount、PKI 与输出清单。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、flag 与产品行为以官方最新文档为准）：

- Kubernetes Security Checklist: <https://kubernetes.io/docs/concepts/security/security-checklist/>
- CIS Kubernetes Benchmark: <https://www.cisecurity.org/benchmark/kubernetes>
- Kubernetes hardenings: <https://kubernetes.io/docs/concepts/security/hardening-guide/>
- etcd security docs: <https://etcd.io/docs/latest/op-guide/security/>

## 维护信息

- 可执行层：`scripts/check_k8s_control_plane_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_k8s_control_plane_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  Kubernetes 集群上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实集群实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`cloud-container-review` 只覆盖工作负载，控制面 / etcd /
  kubelet 自身姿态无专门落点）；概念对照 Kubernetes Security Checklist、CIS Benchmark 与
  etcd 官方安全文档。未复制任何上游正文、payload 或脚本。
