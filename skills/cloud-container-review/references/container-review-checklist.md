# 云容器 / K8s 工作负载检查表

用法：按 `SKILL.md` 第 2–5 步逐项填写。ID `C-CT-*` 为本仓库自编编号；字段名以 Kubernetes API 与你使用的托管平台为准。
结论写：`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `不适用`。

## 1. 镜像与拉取

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| C-CT-1 | 镜像来源 | 镜像仓库、命名空间 / 项目、是否为受信任 registry | 来自公共 registry 且未做校验 |
| C-CT-2 | 版本固定 | 是否用 digest 固定、`imagePullPolicy` | 浮动 tag（`latest`）且总是拉取 |
| C-CT-3 | 签名与扫描 | 镜像签名验证、漏洞扫描结果（若平台支持） | 无任何校验，或已发现高危漏洞未处理 |
| C-CT-4 | 镜像运行时用户 | Dockerfile / 运行配置的 `runAsUser`、是否 root | 以 root 运行且无其他限制 |
| C-CT-5 | 镜像内容 | 是否内置 shell / 调试工具 / 云凭据 | 生产镜像含调试工具与构建凭据 |

## 2. Pod / 容器安全上下文

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| C-CT-6 | 特权与宿主命名空间 | `privileged`、`hostNetwork`、`hostPID`、`hostIPC` | 业务工作负载使用其中任一项 |
| C-CT-7 | 能力与提权 | `capabilities.add`、`allowPrivilegeEscalation`、`seccompProfile` | 添加危险能力或允许提权 |
| C-CT-8 | 文件系统与宿主路径 | `hostPath`、`readOnlyRootFilesystem`、宿主目录挂载 | 挂载宿主根、运行时 socket、云凭据目录 |
| C-CT-9 | 运行身份 | `runAsNonRoot`、`runAsUser`、UID 范围 | 未限制以 root 运行 |
| C-CT-10 | 资源限制 | requests / limits、Pod 数量与优先级 | 无限制（噪声邻居 / 资源耗尽面） |
| C-CT-11 | Secret 与令牌 | `automountServiceAccountToken`、Secret 挂载、环境变量注入、外部密钥服务 | 令牌自动挂载到不需要的工作负载；Secret 明文在清单 / ConfigMap |

## 3. RBAC 与身份

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| C-CT-12 | 高权限绑定 | `cluster-admin`、`admin`、`edit` 的绑定主体 | 业务 ServiceAccount / 普通用户被绑高权限 |
| C-CT-13 | 通配权限 | Role / ClusterRole 的 `*` 动词 / 资源、`escalate` / `bind` / `impersonate` | 通配或可自授权 |
| C-CT-14 | 默认 ServiceAccount | `default` SA 是否被使用、是否自动挂载令牌 | 所有 Pod 默认带令牌 |
| C-CT-15 | 云工作负载身份 | IRSA / Workload Identity / Pod Identity 绑定的云角色、信任条件（主体、受众） | 云角色权限过宽，或信任任意 ServiceAccount |
| C-CT-16 | 节点与运维身份 | 节点访问、kubeconfig 发放与撤销、运维人员权限 | 共用管理员 kubeconfig、无撤销机制 |

## 4. 网络与暴露

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| C-CT-17 | 默认隔离 | 命名空间是否 default-deny NetworkPolicy、入站 / 出站规则 | 无策略，全部互通 |
| C-CT-18 | 命名空间隔离 | 多租户命名空间间的 RBAC 与网络隔离 | 租户间可互访或互读 Secret |
| C-CT-19 | 对外暴露 | Ingress / Gateway、Service 类型、TLS 终止、WAF（若适用） | 内部管理面经 LoadBalancer 暴露到公网 |
| C-CT-20 | 出站限制 | Pod 可访问的云元数据服务、外部网络、数据库 | 任意 Pod 可访问云实例元数据或管控面 |

## 5. 准入、审计与生态

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| C-CT-21 | 准入策略 | Pod Security Admission、gatekeeper / Kyverno 约束、豁免清单 | 未启用，或豁免范围过宽 |
| C-CT-22 | 特权组件 | ingress、CNI、监控、operator 的运行权限与命名空间 | 第三方组件集群级特权且来源不明 |
| C-CT-23 | 审计日志 | API Server 审计是否开启、保留与投递、是否覆盖 exec / secret 读取 | 未开启或无集中保留 |
| C-CT-24 | CRD / operator 供应 | operator 与 CRD 来源、版本固定、升级审批 | 来源不明或自动升级 |
| C-CT-25 | 控制面与节点补丁 | 集群版本、节点镜像升级渠道、托管平台安全公告跟进 | 长期未升级 |

## 6. 记录模板

```markdown
| ID | 适用 | 观察 | 结论 | 证据 |
|:---|:---|:---|:---|:---|
| C-CT-6 | 是 | `deploy/worker` 设置 `hostPID: true` | 已确认（证据: [E1]） | YAML 片段 + 查询时间 |
| C-CT-15 | 是 | 云角色信任条件为主题任意 ServiceAccount | 已确认（证据: [E2]） | 信任策略片段 |
| C-CT-17 | 是 | 无任何 NetworkPolicy | 已确认（证据: [E3]） | 命名空间策略清单为空 |
```

定级提示：「privileged / hostPID / 宿主路径挂载」是配置层高风险；是否可进一步逃逸或越权取决于运行时与其他控制，写成影响链时区分 `已确认` 与 `假设（待验证）`。
