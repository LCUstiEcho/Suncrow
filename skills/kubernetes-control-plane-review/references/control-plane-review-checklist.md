# Kubernetes 控制面安全评审检查表

按第 1–8 节顺序评审。每条检查项都要记录：结论（通过 / 缺口 / `UNVERIFIED`）、证据来源
（导出文件、字段路径、组件 flag 或 manifest 位置）与验证时间（UTC）。`KCP-*` 编号只用于
引用，本表与脚本规则（`KCP-*` 规则 id）不是一一对应关系。

## 1. 范围与组件清单

- [ ] `KCP-1` 记录集群名、发行版（kubeadm / 托管 / RKE / k3s 等）、Kubernetes 版本与环境。
- [ ] `KCP-2` 记录控制面部署方式（self-managed / 托管）、节点角色、etcd 拓扑（stacked /
  external）与副本数。
- [ ] `KCP-3` 记录 API server 暴露方式：公网 / 私有端点 / VPN / 堡垒机、允许来源 CIDR 与
  云防火墙策略。
- [ ] `KCP-4` 记录组件配置来源（静态 Pod manifest、systemd unit、配置文件、云控制台导出）、
  版本 / 内容哈希与导出时间（UTC）。
- [ ] `KCP-5` 记录负责人、变更窗口、授权范围与最近一次控制面升级时间。
- [ ] `KCP-6` 区分「本地导出」「manifest 推断」「框架 / 托管默认值」「未导出」；未导出项单列
  `UNVERIFIED`。

## 2. API server 认证与授权

- [ ] `KCP-7` `--anonymous-auth=false`；不存在匿名可达的 `/version`、`/healthz`、`/metrics`
  之外的管理路径。
- [ ] `KCP-8` `--authorization-mode` 含 `Node` 与 `RBAC`（必要时 `Webhook`）；禁止 `AlwaysAllow`。
- [ ] `KCP-9` 未启用 `--token-auth-file` 等静态 token 认证；bootstrap token 一次性且已过期。
- [ ] `KCP-10` `--insecure-port=0`（已弃用），不存在明文 HTTP 监听。
- [ ] `KCP-11` 仅安全端口（6443 等）提供 API；TLS 最低版本 ≥ 1.2，密码套件符合组织基线。
- [ ] `KCP-12` `--client-ca-file` 配置且证书认证受控；客户端证书撤销 / 轮换有流程。
- [ ] `KCP-13` `--always-allow-paths` 为空或仅限无害探针；不存在业务路径绕过认证授权。
- [ ] `KCP-14` `--profiling=false`；Swagger UI / 调试端点未在生产启用。
- [ ] `KCP-15` `--service-account-issuer` 为集群专属稳定值，`--service-account-audience` 明确；
  `--service-account-lookup=true`。
- [ ] `KCP-16` `--max-request-bytes` / 请求体上限已设置且不异常放大；超时与并发限制有记录。
- [ ] `KCP-17` API server 审计日志 / 指标 / 健康端点不暴露给公网或未认证用户。

## 3. 准入、审计与 Secret 加密

- [ ] `KCP-18` `NodeRestriction` 准入插件已启用且未被 disable。
- [ ] `KCP-19` `PodSecurity`（或等价策略引擎）已启用；命名空间标签与豁免经过评审。
- [ ] `KCP-20` 其他准入 webhook 的 `failurePolicy`、超时与豁免范围经过评审；不存在 wide-open
  webhook。
- [ ] `KCP-21` 审计已启用；审计策略覆盖认证失败、敏感资源读取 / 写入、RBAC 与准入变更、
  Secret 访问与 exec / port-forward。
- [ ] `KCP-22` 审计级别至少 `Metadata`（敏感场景 `Request`）；不存在整段 `None` 规则。
- [ ] `KCP-23` 审计日志落盘 / 远程 sink 受权限保护、加密传输、有保留期与完整性保护；不写
  请求体敏感值。
- [ ] `KCP-24` `--encryption-provider-config` 已启用且 provider 含 KMS；不得只用 `identity`。
- [ ] `KCP-25` `aescbc` / `secretbox` 等本地 provider 仅作为过渡并有轮换计划；KMS 密钥权限、
  轮换与不可用时的失败语义有记录。
- [ ] `KCP-26` 加密配置变更后已有 Secret 已重写（确认 `storageversions` 与实际密文状态）。

## 4. etcd 信任边界

- [ ] `KCP-27` etcd 客户端监听启用 TLS 且要求客户端证书；禁止匿名访问。
- [ ] `KCP-28` peer 监听启用 TLS 与双向认证；peer 证书与客户端证书分离。
- [ ] `KCP-29` 客户端监听仅绑定 `127.0.0.1` 或受保护内网；2379 / 2380 不对公网开放。
- [ ] `KCP-30` etcd 自身静态加密 / 磁盘加密已启用；数据目录权限最小化。
- [ ] `KCP-31` etcd 备份已启用、加密、存放在离线 / 异地且访问受控的位置。
- [ ] `KCP-32` 备份新鲜度 ≤ 7 天；恢复演练有记录并验证恢复后控制面可用。
- [ ] `KCP-33` etcd 版本受支持、证书轮换与压缩 / 碎片整理有运维记录。

## 5. kubelet

- [ ] `KCP-34` `authentication.anonymous.enabled=false`；`authorization.mode=Webhook`，禁止
  `AlwaysAllow`。
- [ ] `KCP-35` `readOnlyPort=0`；10250 仅对控制面 / 必要组件开放。
- [ ] `KCP-36` kubelet serving 证书启用 TLS ≥ 1.2、配置 client CA；`rotateCertificates=true`。
- [ ] `KCP-37` kubelet 配置不被未授权节点或工作负载修改；Node 对象与 CSR 审批受控。
- [ ] `KCP-38` 容器运行时与 kubelet 的 systemd unit、配置目录与凭据文件权限最小化。

## 6. scheduler 与 controller-manager

- [ ] `KCP-39` `--profiling=false`；bind 地址为 `127.0.0.1` 或受保护内网；启用 TLS。
- [ ] `KCP-40` ServiceAccount 私钥文件与 kubeconfig 权限最小化、定期轮换；不挂载到业务 Pod。

## 7. RBAC、ServiceAccount 与 PKI

- [ ] `KCP-41` `cluster-admin` 仅绑定到极少数受控主体；默认 / 内置身份没有多余绑定；
  `system:masters` 使用受限。
- [ ] `KCP-42` 无通配 `*` 动词 / 资源 / API 组（除非有书面豁免与补偿控制）；无 `escalate` /
  `bind` / `impersonate` 滥用。
- [ ] `KCP-43` `Node` 授权与 `NodeRestriction` 均启用；节点无法读写其他节点对象或任意 Secret。
- [ ] `KCP-44` 使用 bound ServiceAccount token；禁用长生命周期 Secret token 或已盘点轮换；
  不需要 token 的 Pod 设置 `automountServiceAccountToken=false`。
- [ ] `KCP-45` ServiceAccount 与 RBAC 变更纳入审计 / GitOps 评审；定期复核孤立绑定。
- [ ] `KCP-46` 控制面证书剩余有效期 > 30 天；自动轮换或到期提醒已配置；CA 私钥离线 / HSM/
  KMS 保护。
- [ ] `KCP-47` kubeconfig 按最小权限分发、不长期共享；已离职 / 失效凭据已撤销。

## 8. 输出与交接

- [ ] `KCP-48` 为每个缺口记录：规则 id / 检查项、证据来源、影响、根因、修复建议与回归验证方法。
- [ ] `KCP-49` 区分「配置缺口（候选）」与「已通过动态验证的漏洞」；不把静态候选写成已利用。
- [ ] `KCP-50` 修复后重跑脚本并对账差异；把验证日期、导出范围与结果写入本 skill 的「维护信息」。
