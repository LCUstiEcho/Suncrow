# 服务网格：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含绕过 mTLS、伪造身份头、打爆 Envoy
admin、JWT 伪造或 ext_authz 绕过步骤。动态验证只在明确授权且隔离的测试网格中进行，且由具备
执行能力的 agent 按授权范围执行。

## 1. 只读材料

- 控制面配置导出：版本、补丁、admin 暴露、内部 mTLS、认证、RBAC、审计、准入 webhook 设置。
- 网格策略清单：`PeerAuthentication`、`AuthorizationPolicy`、`RequestAuthentication`、
  `DestinationRule`、`Sidecar`、`Gateway`、`VirtualService` / `HTTPRoute`（导出为 JSON）。
- 工作负载准入配置：namespace 标签（注入开关、`PERMISSIVE` 标记）、Pod 安全上下文、镜像 digest、
  服务账号 token 自动挂载设置。
- 遥测配置：访问日志、指标、追踪、telemetry sink 地址与认证方式；代理版本清单。
- 记录每份材料的来源、版本 / 哈希、导出时间（UTC）与覆盖的 namespace / 网关。

## 2. 最小 JSON 姿态导出

```json
{
  "mesh": "prod-mesh",
  "environment": "production",
  "platform": "istio",
  "control_plane": {
    "version_supported": true,
    "eol": false,
    "patch_age_days": 30,
    "admin_interface_public": false,
    "admin_mtls_required": true,
    "admin_auth_enabled": true,
    "webhook_failure_policy_fail": true,
    "webhook_timeout_seconds": 10,
    "rbac_enabled": true,
    "audit_logging_enabled": true
  },
  "mtls": {
    "mode": "STRICT",
    "permissive_namespaces": false,
    "peer_auth_enforced": true,
    "sds_enabled": true,
    "cert_ttl_hours": 24,
    "cert_rotation_configured": true,
    "trust_domain_isolated": true,
    "shared_trust_domain": false
  },
  "workload": {
    "sidecar_injection_enforced": true,
    "plaintext_workloads_allowed": false,
    "host_network_allowed": false,
    "privileged_allowed": false,
    "run_as_root_allowed": false,
    "automount_token_disabled": true,
    "images_digest_pinned": true,
    "drop_all_capabilities": true,
    "proxy_version_current": true,
    "proxy_drift_count": 0
  },
  "authorization": {
    "default_deny": true,
    "wildcard_rules": false,
    "rbac_policy_enabled": true,
    "jwt_auth_enabled": true,
    "jwt_audience_validated": true,
    "jwt_issuer_validated": true,
    "ext_authz_enabled": true,
    "ext_authz_fail_open": false,
    "identity_headers_sanitized": true,
    "legacy_allow_all": false
  },
  "gateway": {
    "external_exposed": true,
    "tls_required": true,
    "tls_min_version": "1.2",
    "https_redirect": true,
    "host_wildcard": false,
    "waf_enabled": true,
    "automated_cert_rotation": true,
    "cert_expiry_days": 90,
    "direct_pod_exposure": false,
    "admin_port_public": false
  },
  "egress": {
    "registry_only": true,
    "egress_gateway_enforced": true,
    "wildcard_egress_allow": false,
    "tls_origination": true,
    "audit_logging": true
  },
  "traffic": {
    "default_timeout_configured": true,
    "unbounded_retries": false,
    "retry_budget": true,
    "outlier_detection": true,
    "connection_pool_limits": true,
    "circuit_breaker_enabled": true
  },
  "telemetry": {
    "access_logging_enabled": true,
    "metrics_enabled": true,
    "tracing_enabled": true,
    "sensitive_headers_logged": false,
    "envoy_admin_restricted": true,
    "debug_endpoints_disabled": true,
    "telemetry_sink_authenticated": true
  }
}
```

脚本也接受顶层数组、`{"meshes": [...]}` / `records` / `clusters` / `service_meshes` /
`instances` / `environments` 包装的列表，以及逐行一条记录的 `.jsonl`。`--input` 可指向多个
文件或目录（递归收集，跳过 `.git`、`node_modules`、`.venv`、`venv`、`__pycache__`、`dist`、
`build`）。字段缺失或为 `unknown` / `n/a` 时不会当成安全：核心字段缺失会额外输出
`MESH-INCOMPLETE-POSTURE`（info）。

## 3. 证据分级

| 级别 | 含义 | 示例 |
| --- | --- | --- |
| A | 直接配置证据 | `PeerAuthentication` 导出中 `mode: STRICT`；网关 `minProtocolVersion: TLSV1_2` |
| B | 间接 / 聚合证据 | 控制台统计显示「100% 命名空间 STRICT」但未逐 namespace 导出 |
| C | 假设 / 未验证 | 文档声称「已全量 mTLS」，但本次导出未覆盖该 namespace |

级 C 结论一律写 `UNVERIFIED`，不得计入「已确认通过」。

## 4. 定级

- **high**：控制面 / 网关公网暴露、mTLS 未强制或为 `PERMISSIVE`、默认放行、ext_authz fail-open、
  出网不受限、网关明文、直接暴露 Pod、Envoy admin 暴露、privileged、sidecar 可绕过、RBAC 关闭、
  控制面 EOL。
- **medium**：证书 TTL 过长 / 未轮换、信任域共享、JWT audience / issuer 未校验、通配授权、
  身份头未净化、网关弱 TLS / 证书手动 / host 通配、无超时 / 无界重试、访问日志关闭 / 记录敏感头、
  遥测明文、root / hostNetwork / token 自动挂载、准入 webhook fail-open、审计关闭。
- **low**：无 WAF、无跳转、无重试预算 / 驱逐 / 连接池 / 熔断、指标或追踪关闭、镜像未按 digest 固定、
  未丢弃 capability、webhook 超时无界。
- **info**：核心字段缺失（`MESH-INCOMPLETE-POSTURE`）。

最终定级结合业务上下文：承载认证 / 支付 / 管理的网格从严；仅内部预发环境可酌情降级，但必须在
报告中注明理由。

## 5. 根因修复模式

| 缺口 | 根因修复 |
| --- | --- |
| mTLS 非 STRICT | 网格级改 `STRICT`，逐 namespace 迁移：先修无 sidecar 的工作负载，再删除 `PERMISSIVE` 标记，最后补 `PeerAuthentication` |
| 默认放行 / 通配规则 | 为每个 namespace 建 `default-deny` 基础策略，再按 service account + method + path 逐条 `ALLOW`；删除通配与遗留 allow-all |
| sidecar 可绕过 | 在 namespace 级强制注入并对「不能注入」的工作负载建立豁免清单 + 网络策略补偿 |
| Envoy admin 暴露 | 把 admin 绑定到 `127.0.0.1`，或仅监听管理网段并由网络策略限制 15000 / 15020 / 15014 |
| webhook fail-open | `failurePolicy: Fail` + 合理超时；为 webhook 服务做多副本、PDB 与独立 namespace |
| 出网不受限 | 先以审计模式统计目的地，再切 `REGISTRY_ONLY`，经 egress gateway 逐条放行并开 TLS origination |
| 证书 TTL 过长 | 由控制面统一签发短生命周期证书并开启自动轮换，监控轮换失败率 |

修复优先「平台级默认 + 最小例外」，避免逐 workload 打补丁导致漂移。

## 6. 回归矩阵

| 修复项 | 回归证据 | 通过标准 |
| --- | --- | --- |
| mTLS STRICT | 重新导出全部 `PeerAuthentication` + namespace 标签 | 无 `PERMISSIVE` / `DISABLE`，脚本无 `MESH-MTLS-*` 候选 |
| 默认拒绝 | 导出 `AuthorizationPolicy` 列表 | 每个业务 namespace 有 `default-deny`，无通配 `ALLOW` |
| 网关 TLS | 导出 `Gateway` / `HTTPRoute` 配置 | `tls_required=true`，`tls_min_version≥1.2`，`https_redirect=true` |
| 出网白名单 | 导出 `ServiceEntry` / `Sidecar` / `REGISTRY_ONLY` 配置 | `registry_only=true`，无通配目的地 |
| 遥测 | 导出 telemetry 与 access log 配置 | 访问日志开启且不记录敏感头，admin 仅 localhost |
| 完整性 | 重跑 `python check_service_mesh.py --input ./exports --fail-on info` | 退出码 0，无 `MESH-INCOMPLETE-POSTURE` |

所有回归结论附导出时间（UTC）与文件哈希；结论仅覆盖已导出范围。
