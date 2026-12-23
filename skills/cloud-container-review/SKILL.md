---
name: cloud-container-review
description: >
  Security review of containerised workloads on managed cloud platforms (EKS, AKS, GKE, ACK, ECS, Cloud
  Run, ACI and similar): image provenance and registry trust, Kubernetes RBAC and service accounts, pod
  security, privileged containers, hostPath and mounts, network policies, secrets delivery, admission
  controls, workload identity, and runtime defaults. Use to audit a cluster, workload manifest, Helm values
  or registry setup that your team operates. Not for reviewing CI pipeline source as IaC (use
  cloud-iac-review) and not for binary reversing of an image (use rea or ghidra).
---

# 云容器与 K8s 工作负载评审

对托管 Kubernetes 与托管容器服务上的工作负载做「镜像从哪来、容器能碰什么、身份有多大、网络能到哪」的授权评审。
产出：工作负载清单、配置层面的越权与逃逸面结论、镜像与供应链缺口、按已证明影响定级的发现与加固建议。
本 skill 与 Suncrow 无关；只做静态清单 / 配置评审与经批准的隔离验证，不提供逃逸 payload。

## 与相邻 skill 的分工

- `cloud-iam-review`：云账号层的 IAM 身份与策略；本 skill 聚焦集群内 RBAC、ServiceAccount 与云工作负载身份的绑定。
- `cloud-iac-review`：部署这些工作负载的 Terraform / Helm / GitOps 源码与漂移；本 skill 以**运行配置或渲染后的清单**为准。
- `rea` / `ghidra`：镜像或二进制的静态逆向；本 skill 只审镜像来源、拉取策略与配置，不反编译。
- `supply-chain-intake-review`：引入新的基础镜像 / 依赖前的尽调；本 skill 审已在集群中运行的工作负载。

## 授权与安全边界

- **需要**：集群 / 命名空间 / 工作负载范围、平台类型（EKS / AKS / GKE / ACK / ECS 等）、只读 kubeconfig 或导出的 YAML / API 输出、时间窗与联系人。
- 只用只读查询（`kubectl get -o yaml`、云控制台导出、集群 API 只读角色）；不创建特权 Pod、不 exec 进业务容器、不改任何工作负载。
- 需要验证「是否真能逃逸 / 越权」时，只在授权且隔离的测试集群 / 测试命名空间，用无害 canary 证明，并事先约定并获批准；不得在生产验证。
- 不导出业务 Secret 的值；只记录类型、挂载方式、是否可被工作负载读取。

## Workflow

1. **范围与清单**
   - 确认集群、命名空间、工作负载（Deployment / StatefulSet / DaemonSet / Job / CronJob / Helm release）与平台类型。
   - 标记对外暴露的服务（Ingress、LoadBalancer / NodePort）、接触敏感数据的任务、运行特权组件的命名空间（ingress、CNI、监控、operator）。

2. **镜像与拉取**
   - 镜像来源与 registry 信任、tag 是否固定为 digest、`imagePullPolicy`、是否允许来自公共 registry 的任意镜像。
   - 镜像签名 / 扫描是否启用（若平台支持）；是否使用 root 用户镜像、是否包含调试工具。

3. **Pod 与容器安全上下文**（检查项见 [`references/container-review-checklist.md`](references/container-review-checklist.md)）
   - `privileged`、`hostNetwork`、`hostPID`、`hostIPC`、`hostPath`、危险 capabilities、`allowPrivilegeEscalation`、`runAsNonRoot`、只读根文件系统、资源限制。
   - 挂载：宿主路径、docker / 容器运行时 socket、云凭据或令牌文件、Secret 的挂载与 `automountServiceAccountToken`。
   - Secret 传递方式：环境变量、挂载卷、外部密钥服务（CSI / Secret Manager）；是否在清单或 ConfigMap 中明文。

4. **身份与网络**
   - K8s RBAC：`cluster-admin` 绑定、通配动词与资源、`escalate` / `bind` / `impersonate`、默认 ServiceAccount、自定义角色。
   - 云工作负载身份：IRSA / Workload Identity / Pod Identity 绑定的云角色权限与信任条件（谁能代入）。
   - 网络：是否有 default-deny NetworkPolicy、命名空间间隔离、出站限制；Service 类型与 Ingress 暴露面、TLS 终止。

5. **准入与运维面**
   - 准入控制：Pod Security Admission / gatekeeper / Kyverno 策略是否启用且无宽免；`kube-system` 之外的特权工作负载清单。
   - 审计日志是否开启、API Server 访问控制、节点访问与升级渠道、operator / CRD 的供应来源。
   - 凭证与 kubeconfig 的发放、撤销与最小权限。

6. **判定与加固**
   - 每条写清配置证据、前置条件、可证明的影响（例如「该工作负载可读宿主文件系统」→ 需说明是否已在配置层面确认）。
   - 建议：PSS restricted、去掉特权与宿主命名空间、必要性驱动的最小 RBAC、默认拒绝网络策略、外部密钥服务、digest 固定、准入策略与审计。

## Evidence and Uncertainty

- 证据引用：工作负载 `namespace/name`、YAML 片段（脱敏）、RBAC 绑定、云角色信任策略、查询命令与时间。
- 区分 `已确认（证据: …）`（清单显示配置如此）与 `假设（待验证）`（推测运行时行为，如某 CVE 可利用）；无法查询写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 「配置了 privileged」是配置事实；「因此能拿下节点」还需要运行时条件，不要把影响写成已经证明。
- 不编造集群名、镜像 digest、Secret 值或审计日志内容。

## Verification

- [ ] 工作负载清单覆盖命名空间、暴露服务与特权组件，并标明接触的数据与云身份。
- [ ] Pod 安全上下文字段、挂载、ServiceAccount 令牌、RBAC、工作负载身份、网络策略逐项有结论或 `UNVERIFIED`。
- [ ] 每个越权 / 逃逸结论标明是配置层确认还是需要隔离验证，二者不混写。
- [ ] 严重度依据已证明影响与前置条件；建议具体到字段、策略或准入规则。
- [ ] 报告无 Secret 值、无云凭据、无未脱敏内部地址。

## 可执行检查（离线脚本）

[`scripts/check_k8s_workloads.py`](scripts/check_k8s_workloads.py) 是本 skill 自带的只读、离线检查脚本：解析本地 Kubernetes YAML / JSON 清单的 Pod spec，不连接集群、不 apply、不执行清单内容（需要 PyYAML）。

```bash
python skills/cloud-container-review/scripts/check_k8s_workloads.py --manifest deployment.yaml
python skills/cloud-container-review/scripts/check_k8s_workloads.py --manifest ./k8s --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、YAML 解析失败或没有可识别的工作负载。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合准入控制器（PSA / OPA）、实际 Pod 与 RBAC 人工确认；单元测试 `tests/test_check_k8s_workloads.py` 在仓库夹具上离线实跑通过，**未在真实集群实跑**。

## References

- [`references/container-review-checklist.md`](references/container-review-checklist.md) — 镜像、Pod 安全上下文、挂载、RBAC、工作负载身份、网络、准入与审计的逐项检查表。

外部文档（概念映射，以官方最新版本为准）：

- Kubernetes Pod Security Standards — <https://kubernetes.io/docs/concepts/security/pod-security-standards/>
- Kubernetes RBAC — <https://kubernetes.io/docs/reference/access-authn-authz/rbac/>
- Kubernetes Network Policies — <https://kubernetes.io/docs/concepts/services-networking/network-policies/>
- Kubernetes Secrets — <https://kubernetes.io/docs/concepts/configuration/secret/>

## 维护信息

- 可执行层：`scripts/check_k8s_workloads.py` 自研离线只读脚本；单元测试 `tests/test_check_k8s_workloads.py` 在仓库夹具上实跑通过，**未在真实集群实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；Kubernetes 官方文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
