---
name: network-internal-review
description: >
  Review of internal network trust and segmentation for authorised assessments: document subnets, VLANs
  and security zones, map assets to segments, examine firewall and ACL rule sets, and reason about
  east-west reachability and acceptable-use boundaries between tiers (management, server, user, guest,
  backup, OT). Uses configuration evidence, or an approved low-rate lab validation from authorised test
  hosts, and never assumes a network is flat. Not for single-service exposure (use network-service-review)
  and not for directory privilege paths (use identity-ad-review).
---

# 内网分段与横向可达性评审

回答一个问题：**在一个分区被突破之后，攻击者还能到哪里？** 通过资产分区建模、防火墙与 ACL 规则审阅以及经批准的最小可达性验证，找出跨区过度互通、管理面暴露与扁平网络。
产出：分区与资产映射、规则问题清单、已证明的可达路径、微隔离与 ACL 清理建议。本 skill 与 Suncrow 无关；只做授权评审，不执行横向扫描或利用。

## 与相邻 skill 的分工

- `network-service-review`：单个服务的暴露与配置；本 skill 看**网段 / 安全域之间的可达关系**。
- `identity-ad-review`：目录服务内部的身份与权限路径；本 skill 只到「哪些网段能访问域控的哪些端口」这一层。
- `cloud-container-review`：K8s NetworkPolicy 与命名空间隔离；本 skill 处理主机网段、VLAN、防火墙与云上 VPC / 子网路由（云内网络策略可交叉引用）。
- `bbot-recon`：负责资产发现；本 skill 消费资产清单与网络拓扑资料。

## 授权与安全边界

- **需要**：范围内网段 / VLAN / VPC、允许的验证方式（仅被动 / 允许从哪几台测试主机发起到哪些端口的低速率探测）、时间窗、禁止动作、联系人。
- 默认**被动优先**：先读网络拓扑、路由表、防火墙 / ACL / 安全组导出、资产台账；主动可达性验证只在授权测试主机之间、按约定端口与速率进行。
- 不做漏洞利用、不建立隧道、不尝试绕过防火墙；不访问不在范围内的网段。
- 内网拓扑、IP、主机名属于敏感信息，报告只在授权范围内分发并脱敏。

## Workflow

1. **范围与安全边界**
   - 列出在范围内的网段 / VLAN / VPC 与关键资产（域控、CI / CD、数据库、备份、管理跳板、日志、监控、打印与共享、OT / IoT 隔离网段）。
   - 记录允许的可达性验证方式、测试主机对、端口清单、速率上限与时间窗。

2. **分区与信任模型**
   - 画出或列出安全域：用户区、服务器区、管理区、DMZ、访客 / 无线、备份 / 灾备、开发测试、生产、OT / IoT、云上 VPC。
   - 为每个区标注资产、数据敏感度、允许入站的服务与来源、允许出站的目标；明确设计意图（哪些互通是必要的）。

3. **规则审阅**（检查项见 [`references/internal-segmentation-checklist.md`](references/internal-segmentation-checklist.md)）
   - 防火墙 / ACL / 安全组 / 网络策略：`any-any`、过宽 CIDR（含 `/8`、`/16` 全网放行）、端口范围过宽、永久化的临时规则、被覆盖的死规则、顺序错误。
   - 路由与网关：子网间路由、对等连接、VPN 与远程接入到内网的路由、双归属主机、无线到内网的通道。
   - 管理面：管理端口（SSH / RDP / WinRM / K8s API / 数据库管理）从用户区或访客区是否可达；跳板机是否强制、是否有会话审计。
   - 高价值目标的入站来源：域控、CI/CD、备份、密钥 / 日志系统。

4. **可达性推理与（经批准的）验证**
   - 先根据规则推导期望可达矩阵（来源区 × 目标区 × 端口 → 允许 / 拒绝 + 依据规则）。
   - 只在授权测试主机上验证关键路径：低速率单连接、无害端口（如 TCP 握手与首个 banner 读取），记录来源、目标、端口、时间、结果。
   - 同一路径重复 2–3 次或说明样本量；被中间设备拦截时写 `UNVERIFIED` 而不是「不可达已确认」。

5. **判定与建议**
   - 定级依据：已证明的可达性 × 目标资产敏感度 × 是否需要前置条件（如已在用户区立足）。
   - 典型发现：用户区直达域控管理端口、数据库网段可被任意内网网段访问、访客无线可访问管理网、备份网段与生产扁平互通、临时放行规则长期未回收。
   - 建议：默认拒绝 + 白名单、按业务流做微隔离、管理面单独跳板网段、访客 / 无线 / OT 严格隔离、规则带过期时间与定期复核、路由收敛。

6. **记录与交接**
   - 可达矩阵、规则问题清单、发现与证据；目录内权限路径交 `identity-ad-review`，单服务配置交 `network-service-review`，云上资源交对应 `cloud-*` skill。

## Evidence and Uncertainty

- 证据引用：防火墙 / ACL / 安全组导出条目（可脱敏为对象名 + 规则摘要）、路由表、资产台账、授权测试主机的连接记录（时间 + 源 + 目标 + 端口 + 结果）。
- 区分 `已确认（证据: …）`（规则明确允许且经测试主机验证，或规则明确拒绝）与 `假设（待验证）`（仅规则推导、未验证）；无法确认写 `UNVERIFIED`。
- 被拦一次不等于永久不可达（可能有临时规则、主备设备差异）；写明样本量与时间。
- 不编造网段、主机名、规则编号或拓扑信息。

## Verification

- [ ] 范围、授权验证方式、测试主机、端口与时间窗已记录；未越界。
- [ ] 分区与资产映射覆盖用户、服务器、管理、DMZ、访客、备份、OT / IoT 等实际存在的区。
- [ ] 规则审阅覆盖 any-any、过宽 CIDR、端口过宽、失效 / 临时规则、路由与双归属。
- [ ] 可达矩阵区分「规则推导」与「已验证」；关键路径有证据。
- [ ] 严重度依据已证明的可达性与目标敏感度；建议具体到分区 / 规则修改。
- [ ] 报告脱敏，不含凭据或与评审无关的拓扑细节。

## 可执行检查（离线脚本）

[`scripts/check_segmentation_rules.py`](scripts/check_segmentation_rules.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的防火墙 / ACL 规则 JSON，不连接防火墙、不修改规则。

```bash
python skills/network-internal-review/scripts/check_segmentation_rules.py --rules rules-export.json
python skills/network-internal-review/scripts/check_segmentation_rules.py --rules ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有 `rules` 列表。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合路由、NAT 与实际策略生效顺序人工确认；单元测试 `tests/test_check_segmentation_rules.py` 在仓库夹具上离线实跑通过，**未在真实网络实跑**。

## References

- [`references/internal-segmentation-checklist.md`](references/internal-segmentation-checklist.md) — 安全域、规则、路由、管理面、远程接入的检查表，可达矩阵与发现模板。

外部参考（概念映射，以官方最新版本为准）：

- NIST SP 800-207 Zero Trust Architecture — <https://csrc.nist.gov/pubs/sp/800/207/final>
- NIST SP 800-41 Guidelines on Firewalls and Firewall Policy — <https://csrc.nist.gov/pubs/sp/800/41/rev1/final>
- CIS Controls — <https://www.cisecurity.org/controls>
- CISA Zero Trust Maturity Model — <https://www.cisa.gov/zero-trust-maturity-model>

## 维护信息

- 可执行层：`scripts/check_segmentation_rules.py` 自研离线只读脚本；单元测试 `tests/test_check_segmentation_rules.py` 在仓库夹具上实跑通过，**未在真实网络实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
