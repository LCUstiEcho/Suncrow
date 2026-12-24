---
name: cloud-network-review
description: >
  Read-only, evidence-first review of cloud network exposure posture from local exports: default
  VPC / VNet usage, flow and DNS logging, IPv6 exposure, peering and transit trust, private endpoint
  adoption, security-group / firewall ingress and egress rules, world-open admin or wide port
  ranges, internet-facing load balancer TLS / WAF / logging / header hardening, public database,
  storage, Kubernetes API, management console and bastion exposure, instance metadata service v2,
  public IP hygiene and default-allow policy. Use for authorized reviews of AWS, Azure, GCP,
  Alibaba Cloud and comparable networks you own. Parses local exports only; never calls a cloud
  API, scans ports, sends packets or changes configuration.
---

# 云网络暴露姿态评审（Cloud network exposure review）

对自有或已获书面授权的云网络（VPC / VNet / landing zone）做一次**只读、证据优先**的暴露面
评审：从安全组 / 防火墙规则导出、路由与子网清单、负载均衡、公共端点与云账号基线导出中，
核对入站 / 出站规则、互联网暴露、网络分段信任、日志、元数据服务与边缘保护。产出：网络与
规则清单、原始证据快照、暴露矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意云环境使用；脚本只解析本地 JSON / JSONL 导出，不调用云
API，不扫描端口，不发送数据包，不探测元数据端点，不修改任何配置。

## 与相邻 skill 的分工

- `cloud-iam-review`：云账号层的身份、角色、策略与信任关系归它；本 skill 只评网络可达性与
  暴露，不重复 IAM 策略分析。
- `cloud-storage-review`：存储桶 / 对象的访问策略、加密与共享归它；本 skill 只把「存储端点
  是否公网可达」作为暴露项。
- `cloud-container-review`：Kubernetes RBAC、Pod、NetworkPolicy 与工作负载身份归它；本 skill
  只看集群 API server / 节点管理端口是否对公网开放，不重复集群内授权。
- `cloud-iac-review`：Terraform / CloudFormation / Bicep 源码与漂移归它；本 skill 以**部署后
  的规则导出或控制台导出**为准。
- `cloud-serverless-review`：函数 URL、API Gateway 路由与事件源鉴权归它；本 skill 只看承载
  它们的网络入口与负载均衡暴露。
- `network-service-review`：单台主机 / 服务的端口、协议与服务清单归它；本 skill 看云网络
  规则层面的开放面与互联网可达性。
- `network-internal-review`：内网分区、防火墙 ACL 与东西向可达性归它；本 skill 聚焦云网络
  的互联网边界、VPC 对等 / 共享网络信任与云原生暴露项。
- `crypto-tls-review`：证书链、TLS 版本与密码套件归它；本 skill 只评互联网负载均衡是否启用
  TLS 与 WAF 等边缘保护。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding
  状态，也不替代经授权的动态验证。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的云账号、网络、区域与环境；记录账号 / 订阅 ID、
  区域、网络名、环境、导出时间（UTC）与证据来源。预发 / 测试环境的结论不能外推到生产。
- **只读离线**：优先使用只读角色导出的安全组 / 防火墙、路由表、负载均衡、公有 IP、VPC 端点
  与日志配置；脚本不连接任何云 API，不读取远端控制台。
- **不主动探测**：不扫描端口、不发送数据包、不探测元数据服务（169.254.169.254）、不做
  互联网可达性测试、不尝试绕过防火墙或对等连接；只在明确授权的隔离环境中由具备执行能力的
  agent 做受控验证。
- **不执行写操作**：不修改安全组、路由、ACL、负载均衡、WAF、日志或默认网络配置；修复建议
  交授权方实施。
- **最小化敏感数据**：导出与报告不写完整公有 IP 清单、客户域名、凭据、密钥或实例元数据；
  必要时使用稳定别名或掩码。本 skill 不读取实例元数据内容。
- **导出不等于生效**：规则导出可能遗漏组织级策略、SCP、层级防火墙、网络 ACL、路由表或边缘
  WAF；缺字段按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写暴露事实、证据与根因修复，不写绕过路径、扫描 / 隧道脚本
  或利用 payload。

## Workflow

1. **范围与网络清单**
   - 列出云厂商、账号 / 订阅、区域、VPC / VNet、子网（公有 / 私有）、路由表、NAT、对等连接、
     Transit Gateway / 共享网络、私有端点与负载均衡；记录环境与证据时间（UTC）。
   - 标注哪些网络是生产、哪些承载管理 / 数据 / 备份 / OT 流量，以及每个网络的 owner。
   - 标注导出类型（控制台 JSON、CLI 只读导出、IaC plan 输出、人工清单）与覆盖范围；未导出的
     区域 / 账号单列 `UNVERIFIED`。

2. **互联网边界与入站规则**
   - 逐条核对 `0.0.0.0/0`、`::/0`、`allow_all` 的入站规则：协议、端口范围、目标资源、是否
     附带描述与 owner。
   - 管理 / 远程 / 数据库端口（SSH、RDP、WinRM、Kubelet、etcd、容器 daemon API、数据库、
     缓存、搜索、消息代理管理面）对公网开放一律按高风险评审；普通业务端口对公网开放也要
     确认是否经过负载均衡 / WAF / CDN。
   - 端口范围 > 100 的宽范围开放、全协议 / 全端口开放，即使不是敏感端口也要列为缺口。
   - 区分安全组「引用其他安全组 / 前缀列表」与「直接 CIDR」；引用组也可能被过宽授权放大。

3. **出站与数据外流面**
   - 默认出站 `0.0.0.0/0` 全协议 / 全端口是否必要；是否通过 NAT、代理、私有端点或出口策略
     收敛。
   - 高风险子网（数据、备份、管理、OT）是否有额外出站限制；出站规则是否允许访问元数据服务
     或内部管理网段。
   - 记录出站限制缺失对外流检测的影响，但不把「默认允许出站」直接等同于已发生外流。

4. **网络基线与日志**
   - 是否使用默认 VPC / 默认网络；默认网络的安全组与路由是否被当作生产网络使用。
   - VPC Flow Logs / VNet Flow Logs 是否启用、是否加密、保留期与投递目的地是否受控；DNS
     查询日志是否启用。
   - IPv6 是否启用并已评审暴露面（IPv6 规则经常与 IPv4 不一致）。
   - 网络防火墙 / 安全策略是否默认允许；层级策略与组织约束是否覆盖成员账号。

5. **对等、共享网络与私有访问**
   - VPC 对等 / VNet Peering / Transit Gateway 是否跨账号、跨环境或连接不可信网络；是否允许
     全协议全端口、是否启用路由传播与接受控制。
   - 内部服务是否优先使用 PrivateLink / Private Service Connect / Private Endpoint 而非
     公网路径；私有端点是否遗漏关键存储、数据库、消息与容器仓库服务。
- 记录共享网络（RAM / 共享 VNet）的接受方与审批，不把「同组织」当默认可信。

6. **互联网负载均衡与边缘保护**
   - 面向互联网的负载均衡 / 应用网关：TLS 是否强制、最低版本、证书与回源加密；是否启用
     WAF / 托管规则；访问日志是否开启。
   - 删除保护、跨可用区、健康检查与无效头字段处理（`drop_invalid_header_fields`）是否开启；
     未开启无效头处理可能放大请求走私 / 缓存风险（协议细节交 `web-edge-review`）。
   - 负载均衡目标组是否暴露管理端口或健康检查路径泄露内部信息；公网 IP / 弹性 IP 是否
     有未关联的遗留分配。

7. **云原生暴露项**
   - 数据库、缓存、搜索、消息代理端点是否公网可达或使用公共 IP；是否只允许私有子网访问。
   - 存储端点、Kubernetes API server、管理控制台 / 管理 UI、堡垒机是否公网可达；若必须公网，
     是否有 IP allowlist、MFA、VPN / Zero Trust 前置与审计。
   - 实例元数据服务是否强制 IMDSv2 / 等价防护，是否限制跳数（hop limit）与容器访问。
   - 容器 / Serverless / API Gateway 出口是否与网络边界一致；具体鉴权交相邻 skill。

8. **证据、优先级与修复**
   - 先确认授权与业务影响，再按：管理 / 数据库端口对公网开放 → 数据库 / 存储 / K8s API /
     管理控制台公网暴露 → 全端口 / 全协议开放、公网负载均衡无 TLS → 出站不受限、对等 / 共享
     网络信任过宽、默认网络 → 日志、IPv6、私有端点、元数据服务、默认允许策略 → 治理项。
   - 每条 finding 写：账号 / 网络 / 区域、规则 ID 或名称、协议与端口、来源 / 目标、原始值或
     脱敏摘要、证据时间（UTC）、为什么构成风险、根因修复位置、回归验证方式与负责人。
   - 明确区分「显式为不安全」（例如 `cidr: 0.0.0.0/0` + `port: 22`）、「已核对的控制」（例如
     仅引用内部安全组）与「未导出」（`UNVERIFIED`）。`0 条候选` 只表示没有命中规则。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 账号 / 网络 / 区域 + 规则 ID 或名称 + 字段路径 + 原始值或脱敏
  摘要 + 时间（UTC）`。优先保留机器可核对的导出字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  规则 ID、端口、CIDR、资源名或动态测试结果。
- 规则导出不包含路由表可达性、网络 ACL、组织策略与边缘 WAF 时，不能仅凭规则判断实际可达；
  也不能因为规则导出里没有某条就认为不存在。
- 规则输出是**启发式候选**：需要结合路由、资源挂载、组织约束与业务上下文人工定级。

## Verification

- [ ] 授权范围、账号 / 区域、网络、环境、导出时间与证据来源已记录；预发结论未外推到生产。
- [ ] 已核对入站规则：公网 CIDR、协议、端口范围、管理 / 数据库端口与规则描述 / owner。
- [ ] 已核对出站规则与高风险子网的额外限制。
- [ ] 已核对默认网络、Flow Logs（含加密）、DNS 日志、IPv6 暴露与默认允许策略。
- [ ] 已核对 VPC 对等 / Transit / 共享网络信任与私有端点使用。
- [ ] 已核对互联网负载均衡的 TLS、WAF、访问日志、删除保护与无效头处理。
- [ ] 已核对数据库、存储、K8s API、管理控制台、堡垒机、公有 IP 与实例元数据服务暴露。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未调用云 API、未扫描端口、未发送数据包、未改配置。

## 可执行检查（离线脚本）

[`scripts/check_cloud_network_posture.py`](scripts/check_cloud_network_posture.py) 是本 skill 自带
的只读、离线检查脚本：解析本地 JSON / JSONL 网络姿态导出，不联网、不调用云 API、不扫描端口、
不发送数据包、不修改输入。

```bash
python skills/cloud-network-review/scripts/check_cloud_network_posture.py --input cloud-network.json
python skills/cloud-network-review/scripts/check_cloud_network_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 28 条规则覆盖公网入站、全端口 / 全协议、管理 / 敏感端口与宽端口范围、不受限出站、
  默认网络、Flow / DNS 日志、IPv6、对等 / 共享网络、私有端点、默认允许策略、未关联公网 IP、
  互联网负载均衡的 TLS / WAF / 日志 / 删除保护 / 无效头、数据库 / 存储 / K8s API / 管理控制台 /
  堡垒机公网暴露与实例元数据服务 v2。
- 输入结构见脚本 docstring；缺失核心字段按 `CNET-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合路由、资源挂载、组织策略与业务上下文人工确认；单元测试
  `tests/test_check_cloud_network_posture.py` 在仓库夹具上离线实跑通过，**未在真实云账号 /
  VPC 上实跑**。

## References

- [`references/cloud-network-review-checklist.md`](references/cloud-network-review-checklist.md) —
  网络清单、入站 / 出站、基线与日志、对等与私有访问、负载均衡、云原生暴露与治理检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读
  导出证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- CIS Benchmarks — Cloud providers: <https://www.cisecurity.org/cis-benchmarks>
- OWASP Cloud Security Cheat Sheet: <https://cheatsheetseries.owasp.org/cheatsheets/Cloud_Security_Cheat_Sheet.html>
- NIST SP 800-207 Zero Trust Architecture: <https://csrc.nist.gov/pubs/sp/800/207/final>
- MITRE ATT&CK — Cloud / Network discovery and lateral movement: <https://attack.mitre.org/matrices/enterprise/cloud/>

## 维护信息

- 可执行层：`scripts/check_cloud_network_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_cloud_network_posture.py` 在仓库夹具上离线实跑通过，**未在真实云账号 /
  VPC / VNet 上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实目标实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源（仅选题方向，reference only，no text copied）：
  `mukul975/Anthropic-Cybersecurity-Skills` 的 `implementing-gcp-vpc-firewall-rules`、云网络
  暴露 / 安全组相关主题（Apache-2.0，commit `87435c9`）；正文、references 与脚本均为自有
  措辞 / 自写实现，未复制上游正文、脚本或 payload。
