# 云网络暴露：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含端口扫描、数据包探测、元数据探测或
绕过边界的步骤。动态验证只在明确授权且隔离的环境中执行。

## 1. 只读材料

- 安全组 / 防火墙 / 网络 ACL / 层级策略导出（含协议、端口、CIDR、引用对象、描述）。
- 路由表、子网、NAT、互联网网关、对等连接、Transit Gateway / 共享网络与私有端点清单。
- 负载均衡 / 应用网关导出（scheme、listener、TLS、WAF、日志、删除保护、无效头处理）。
- Flow Logs / DNS 日志 / 组织约束 / 防护策略配置导出。
- 记录每份材料的来源、账号 / 区域、版本或导出时间（UTC）与覆盖范围。

## 2. 最小 JSON 姿态导出

```json
{
  "network": "prod-vpc",
  "provider": "aws",
  "environment": "production",
  "network_posture": {
    "default_vpc": false,
    "flow_logs": true,
    "flow_logs_encrypted": true,
    "dns_logging": true,
    "ipv6_exposure_reviewed": true,
    "peering_allows_untrusted": false,
    "transit_gateway_open": false,
    "private_endpoints_enabled": true,
    "firewall_default_allow": false,
    "unassociated_public_ips": 0
  },
  "ingress_rules": [
    {"name": "internal-https", "protocol": "tcp", "from_port": 443, "to_port": 443, "cidr": "10.0.0.0/8"}
  ],
  "egress_rules": [
    {"name": "https-egress", "protocol": "tcp", "from_port": 443, "to_port": 443, "cidr": "0.0.0.0/0"}
  ],
  "load_balancers": [
    {
      "name": "public-api",
      "scheme": "internet-facing",
      "tls_enabled": true,
      "waf_enabled": true,
      "access_logs": true,
      "deletion_protection": true,
      "drop_invalid_headers": true
    }
  ],
  "exposure": {
    "database_public": false,
    "storage_public": false,
    "kubernetes_api_public": false,
    "management_console_public": false,
    "bastion_public": false,
    "metadata_service_v2_required": true
  }
}
```

- 只导出控制布尔值、端口、协议与后端资源别名；**不要**导出真实客户域名、完整公有 IP 清单、
  凭据或实例元数据。
- 每条入站规则保留来源（CIDR 列表 / `allow_all`）、协议、端口与描述；未知值写 `unknown`，
  脚本会报 `CNET-INCOMPLETE-POSTURE`。
- 多网络可导出为 JSON 数组、`{"networks": [...]}` 包装或 JSONL 每行一条记录。

## 3. 证据与不确定度

| 状态 | 用法 |
|:---|:---|
| `已确认（证据: …）` | 导出字段直接支持，例如 `ingress_rules[0].cidr=0.0.0.0/0` 且 `from_port=22` |
| `假设（待验证）` | 由默认值、相邻配置或业务模型推断，尚未拿到导出 |
| `UNVERIFIED` | 导出没有该字段，且无代码 / 文档可核对 |
| `UNABLE TO CITE` | 无法取得任何可引用来源；不得写成结论 |

规则输出是启发式候选：例如安全组规则开放到 `0.0.0.0/0`，但目标子网路由无互联网网关时
实际不可达；反过来，规则导出不含网络 ACL / 组织策略时，也不能据此证明可达。定级要结合路由、
资源挂载、组织约束与边缘 WAF。不要编造规则 ID、端口、CIDR 或动态结果。

## 4. 规则与定级口径

| 主题 | 规则 | 默认级别 |
|:---|:---|:---|
| 公网入站、全端口 / 全协议、管理 / 数据库端口 | `CNET-INGRESS-WORLD`、`CNET-INGRESS-ALL-PORTS`、`CNET-INGRESS-ADMIN-PORT` | high |
| 数据库 / 存储 / K8s API / 管理控制台公网 | `CNET-DB-PUBLIC`、`CNET-STORAGE-PUBLIC`、`CNET-K8S-API-PUBLIC`、`CNET-MGMT-CONSOLE-PUBLIC` | high |
| 互联网负载均衡无 TLS | `CNET-LB-PUBLIC-NO-TLS` | high |
| 敏感端口、宽端口范围、不受限出站、默认网络、Flow Logs 关闭、对等 / 共享网络、无 WAF、堡垒机、IMDSv1、默认允许策略 | 对应 `CNET-*` 规则 | medium |
| Flow Logs 未加密、DNS 日志、IPv6、私有端点、LB 日志 / 删除保护 / 无效头、未关联公网 IP | 对应 `CNET-*` 规则 | low |
| 核心字段缺失 | `CNET-INCOMPLETE-POSTURE` | info |

## 5. 优先级矩阵

| 优先级 | 典型组合 |
|:---|:---|
| P0 | 管理 / 数据库端口对公网；数据库 / 存储 / K8s API / 管理控制台公网可达；全协议全端口开放 |
| P1 | 互联网负载均衡无 TLS；跨账号对等 / 共享网络无限制；IMDSv1 可被工作负载访问 |
| P2 | 宽端口范围、敏感端口、出站不受限、默认网络、Flow Logs 关闭、无 WAF |
| P3 | DNS 日志、IPv6、私有端点、LB 日志 / 删除保护 / 无效头、未关联公网 IP、默认允许策略 |

## 6. 根因修复模式

- **收窄公网入口**：删除 `0.0.0.0/0` 管理 / 数据库规则；改为 VPN / Zero Trust / 堡垒机 /
  私有端点；业务入口只经带 WAF 的负载均衡并保留精确来源限制。
- **默认拒绝**：安全组 / 防火墙 / 网络策略默认拒绝，按最小端口与最小来源逐条放行，并标注
  owner 与到期时间。
- **网络分段**：生产、管理、数据、备份、OT 分区；对等 / Transit 只传播必要路由，禁止不可信
  网络全协议访问。
- **默认网络退出**：迁移出默认 VPC / VNet，清理遗留默认安全组、路由与未关联公网 IP。
- **日志与检测**：启用 Flow Logs（加密、受控投递）、DNS 日志、LB 访问日志与组织级策略；
  监控公网规则变更。
- **元数据防护**：强制 IMDSv2 / 等价防护，限制 hop limit，容器默认不继承元数据访问。

## 7. 回归矩阵

| 用例 | 仅授权隔离环境 | 期望 |
|:---|:---|:---|
| 从非允许来源访问管理端口 | 是 | 被拒绝 / 超时，无服务指纹泄露 |
| 数据库 / 存储 / K8s API 公网访问 | 是 | 不可达或要求强鉴权与 IP allowlist |
| 负载均衡 HTTP 明文入口 | 是 | 重定向到 HTTPS / 拒绝 |
| 跨账号对等 / 共享网络访问非授权子网 | 是 | 路由与策略均拒绝 |
| 工作负载访问元数据服务 | 是（隔离实例） | IMDSv2 强制或拒绝 |
| 公网规则变更 | 不适用（离线复核） | 导出复核 + 变更审计 |

以上动态用例**不在本 skill 的脚本中执行**，只在获得批准后由执行侧按范围进行。

## 8. 报告模板

```text
Finding: <标题>
账号 / 网络 / 区域 / 环境: <...>
证据: <导出文件:字段=值 / 规则 ID> / <UNVERIFIED>
时间（UTC）: <...>
问题: <暴露面与影响，不写利用步骤>
严重度: <high / medium / low / info>（依据路由可达性、数据分级与补偿控制）
根因修复: <规则 / 网络 / LB / 日志配置改法>
回归验证: <只读导出复核字段 + 授权环境中的无害用例>
负责人 / 期限: <...>
```

收尾检查：报告与导出已脱敏；未调用云 API、未扫描端口、未发送数据包、未修改任何配置；
所有 `UNVERIFIED` 项单列待补；`0 条候选` 不写成「已验证安全」。
