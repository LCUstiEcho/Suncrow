# Kubernetes 控制面：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含匿名访问、token 窃取、RBAC 提权、
容器逃逸或持久化步骤。动态验证只在明确授权且隔离的集群中进行，且由具备执行能力的 agent
按授权范围执行。

## 1. 只读材料

- 控制面组件 manifest / systemd unit / 配置文件导出：`kube-apiserver`、
  `kube-controller-manager`、`kube-scheduler`、`kubelet`。
- 安全相关配置摘要：encryption provider config（不含密钥）、audit policy（脱敏）、admission
  configuration、kubelet config。
- etcd 配置导出（监听地址、TLS、认证、备份策略）与备份元数据（不含备份内容）。
- RBAC 只读导出（ClusterRole / ClusterRoleBinding / RoleBinding 的去敏摘要）、
  ServiceAccount token 策略、证书清单（主体、用途、到期时间，不含私钥）。
- 云侧控制面配置：公网端点开关、允许 CIDR、审计日志投递、KMS 加密配置。
- 记录每份材料的来源、版本 / commit 或哈希、导出时间（UTC）与覆盖环境。

## 2. 最小 JSON 姿态导出

```json
{
  "cluster": "prod-east",
  "environment": "production",
  "api_server": {
    "tls_enabled": true,
    "tls_min_version": "VersionTLS12",
    "client_ca_file": "/etc/kubernetes/pki/ca.crt",
    "anonymous_auth_enabled": false,
    "authorization_modes": ["Node", "RBAC", "Webhook"],
    "static_token_auth": false,
    "insecure_port": 0,
    "always_allow_paths": [],
    "profiling": false,
    "audit_logging": true,
    "audit_level": "Metadata",
    "audit_sink_public": false,
    "admission_plugins": ["NodeRestriction", "PodSecurity"],
    "admission_plugin_disabled": [],
    "encryption_at_rest": true,
    "encryption_provider": "kms",
    "service_account_issuer": "https://oidc.prod.example/tokens",
    "service_account_audience": "api",
    "max_request_bytes": 1048576,
    "public_exposure": true,
    "allowed_cidrs": ["203.0.113.0/24"]
  },
  "etcd": {
    "client_tls": true,
    "peer_tls": true,
    "client_cert_auth": true,
    "anonymous_auth": false,
    "listen_client": "127.0.0.1:2379",
    "public_exposure": false,
    "encryption_at_rest": true,
    "backup_enabled": true,
    "backup_encrypted": true,
    "backup_offsite": true,
    "backup_age_days": 3
  },
  "kubelet": {
    "anonymous_auth": false,
    "authorization_mode": "Webhook",
    "read_only_port": 0,
    "certificate_rotation": true
  },
  "scheduler": {"profiling": false, "bind_address": "127.0.0.1"},
  "controller_manager": {"profiling": false, "bind_address": "127.0.0.1"},
  "rbac": {
    "default_cluster_admin_bindings": 0,
    "wildcard_cluster_admin": false,
    "node_restriction_enabled": true
  },
  "secrets": {"bound_tokens": true},
  "pki": {"cert_expiry_days": 90}
}
```

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认（导出） | 本地导出或 manifest 明确显示 | `anonymous_auth_enabled=true`、`encryption_provider=identity` |
| 已确认（云控制面） | 云侧只读配置明确显示 | 公网端点开启且 0.0.0.0/0 可达 |
| 推断（待验证） | 由默认值 / 版本 / 发行版推断 | 托管控制面可能隐藏实际 flags |
| `UNVERIFIED` | 导出缺失、无权限读取或字段为 unknown | 未导出 audit policy、备份时效未知 |

## 4. 优先级口径

- **高**：匿名认证、`AlwaysAllow`、etcd 明文 / 匿名 / 公网暴露、Secret 静态加密关闭、公开
  API 全网可达、内置身份持有 `cluster-admin`、通配 RBAC、kubelet 匿名 / `AlwaysAllow` / 只读
  端口、备份缺失。
- **中**：TLS < 1.2、无客户端 CA、审计关闭或级别 `None`、缺 `NodeRestriction`、弱加密 provider、
  备份未加密 / 未异地 / 过期、kubelet 证书不轮换、证书 30 天内到期、控制面不安全监听。
- **低**：profiling / Swagger、ServiceAccount issuer 默认、请求体上限缺失、缺 `PodSecurity`。
- **info**：字段缺失或未知（`KCP-INCOMPLETE-POSTURE`）。

## 5. 根因修复模式

| 缺口 | 根因修复 | 回归验证 |
|:---|:---|:---|
| API server 匿名 / `AlwaysAllow` | 关闭匿名认证，授权模式改为 `Node,RBAC`（必要时加 `Webhook`），用审计日志确认调用方 | 重新导出 flags；授权矩阵复核；匿名请求应被拒绝 |
| Secret 静态加密缺失 / 弱 provider | 配置 KMS provider，`kubectl` 迁移已有 Secret 后再移除弱 provider | 导出 encryption config；确认 Secret 已重写且 KMS 密钥可审计 |
| etcd 明文 / 匿名 / 公网 | 启用客户端与 peer TLS、要求客户端证书、监听收敛到受保护内网 | 导出监听与 TLS 配置；用只读网络清单确认 2379 / 2380 不可公网达 |
| 审计缺失 / 级别过低 | 启用 audit policy，覆盖敏感资源与 RBAC 变更，日志加密发送到受控 sink | 导出 audit policy 摘要；确认 sink 权限与保留期 |
| RBAC 过度授权 | 移除默认 `cluster-admin` 绑定与通配权限，按角色拆分最小权限，使用 `escalate` / `bind` 审慎授权 | 重新导出 RBAC；用 `kubectl auth can-i --list`（只读）抽样复核 |
| 长生命周期 token | 迁移到 bound ServiceAccount token，设置合理过期；不需要时关闭 automount | 检查 Pod spec 与 token 策略导出 |
| etcd 备份缺失 / 过期 | 启用加密备份、异地保存、定期恢复演练与告警 | 检查最近备份时间、加密与异地副本元数据 |
| 证书临期 | 配置自动轮换或 kubeadm 证书续期流程，监控剩余有效期 | 导出证书到期时间；确认轮换后组件正常 |

## 6. 回归与报告

- 修复后按同一导出模板重跑
  `check_k8s_control_plane_posture.py --input <export> --json --fail-on high`，对比候选差异；
- 回归矩阵：缺口 id、修复提交 / 配置变更、验证方式、验证时间（UTC）、结果、遗留风险；
- 报告中写清未覆盖范围（托管隐藏配置、未导出命名空间、未读取的 Secret）与 `UNVERIFIED` 项。
