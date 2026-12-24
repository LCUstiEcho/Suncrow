---
name: container-registry-review
description: >
  Read-only, evidence-first review of container registry security posture from local exports:
  registry transport TLS and minimum version, anonymous pull or push and push authentication,
  default administrator accounts, management UI or admin API exposure, project RBAC and public
  projects, robot / service account scope and expiry, image signature verification and
  block-unsigned policy, immutable tags, SBOM and provenance attestation, vulnerability scanning
  and severity enforcement, tag retention and garbage collection, audit logging and remote
  shipping, deletion protection, replication TLS / filtering and webhook transport for Harbor,
  ECR, ACR, Artifact Registry, Docker Registry v2, Nexus and comparable registries. Use for
  authorized reviews of registries you own. Parses local exports only; never authenticates,
  pulls or pushes images, calls admin APIs or changes settings.
---

# 容器镜像仓库安全姿态评审（Container registry posture review）

对自有或已获书面授权的容器镜像仓库（Harbor、ECR、ACR、Artifact Registry、Docker Registry v2、
Nexus 等）做一次**只读、证据优先**的控制面评审：从仓库配置导出、项目与成员清单、机器人账号、
内容信任策略、扫描策略、保留与审计配置中，核对谁能推 / 拉、什么镜像能被部署、事件是否可追溯。
产出：仓库与项目清单、原始证据快照、姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 导出，不登录仓库，
不列取 / 拉取 / 推送镜像，不调用管理 API，不触发扫描，不修改任何设置。

## 与相邻 skill 的分工

- `supply-chain-intake-review`：引入新的第三方包 / 镜像 / 模型前的尽调（来源、维护者、锁文件、
  install 脚本）；本 skill 评审**已经在用**的镜像仓库自身控制面，不重复制品尽调。
- `cloud-container-review`：集群内工作负载、Pod、RBAC 与镜像拉取配置；本 skill 看仓库侧的
  认证、授权、签名、扫描与保留，不重复集群工作负载配置。
- `container-runtime-review`：宿主机 Docker / Podman / containerd 的 daemon 与容器运行时姿态；
  本 skill 只评镜像仓库控制面，不重复宿主机配置。
- `cicd-pipeline-review`：流水线触发器、权限、secret 与 runner；本 skill 评流水线所依赖的
  registry 推送令牌、机器人账号与签名门禁在仓库侧是否成立。
- `crypto-secrets-review`：密钥与凭据生命周期方法论；本 skill 只把 registry 机器人账号 /
  服务账号的 scope、过期与默认管理员密码作为姿态项。
- `cloud-storage-review`：registry 后端对象存储的访问策略与加密；本 skill 评 registry 语义层。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 registry / 项目 / 组织；记录仓库地址、类型、环境、
  项目范围、导出时间（UTC）与证据来源。预发 / 测试环境结论不外推到生产。
- **只读离线**：优先使用 registry 配置导出、项目与成员清单、机器人账号清单、内容信任 /
  扫描 / 保留 / 审计策略导出与控制台只读视图；脚本不连接 registry 或云 API。
- **不主动探测**：不尝试匿名拉取 / 推送、不猜凭据、不枚举仓库、不调用 admin API、不触发
  扫描 / GC / 复制 / Webhook、不拉取或运行镜像；动态验证仅在明确授权的隔离环境由具备执行
  能力的 agent 进行。
- **不执行写操作**：不创建 / 删除项目、仓库、tag、机器人账号或策略；修复建议交授权方实施。
- **最小化敏感数据**：不导出或写入机器人账号密码、token、签名私钥、镜像层内容、客户仓库名
  或漏洞明细；使用稳定别名与脱敏摘要。本 skill 不读取签名私钥。
- **导出不等于生效**：策略可能在组织 / 云账号层覆盖，或仅对部分项目生效；缺字段按
  `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写匿名推送命令、签名绕过、
  tag 覆盖步骤或漏洞利用 payload。

## Workflow

1. **范围与仓库清单**
   - 列出 registry 地址 / 类型、云账号 / 订阅、组织与项目、环境、是否公网可达、复制拓扑与
     后端存储（类型即可）。
   - 记录导出类型（配置 JSON、API 只读导出、控制台清单）、版本 / 哈希与导出时间（UTC）。
   - 标注未导出的项目 / 区域 / 功能（例如复制、Webhook）为 `UNVERIFIED`。

2. **传输与暴露面**
   - Registry 端点是否强制 TLS、最低 TLS 版本是否 ≥ 1.2；是否允许明文 HTTP registry 或
     不安全回退。
   - 管理 UI 与管理 API 是否对公网可达；若可达是否有 IP allowlist、SSO、MFA 与审计。
   - 是否存在遗留的管理端口、调试端点、未认证的 catalog / tags 列表接口。

3. **认证与账号**
   - 是否允许匿名拉取；匿名推送 / 未认证推送是否关闭（`push_requires_auth`）。
   - 默认管理员账号是否禁用、默认密码是否已更改；本地管理员是否仅在应急时启用。
   - 是否接入企业 SSO / OIDC 与 MFA；离职 / 角色变更时账号是否及时回收。
   - 机器人 / 服务账号是否按项目与动作最小授权、是否有到期时间、是否定期轮换。

4. **授权与项目隔离**
   - 项目级 RBAC 是否启用；公开项目是否确有必要，是否把内部镜像暴露给未授权用户。
   - 推送 / 拉取 / 删除 / 扫描 / 管理权限是否分离；是否避免 `projectAdmin` 泛滥。
   - 跨项目复制与共享是否受控；机器人账号是否可跨项目或访问通配仓库。

5. **内容信任与供应链门禁**
   - 是否启用签名 / 内容信任验证（Cosign、Notary、云签名等），是否在拉取或部署时**阻断**
     未签名镜像，而不仅是记录。
   - tag 是否不可变；是否禁止覆盖已发布 tag；是否按 digest 部署。
   - 是否生成并保存 SBOM / provenance 证明；是否在 CI 与部署准入处校验。

6. **漏洞扫描与策略执行**
   - 是否启用漏洞扫描、是否在推送时触发、是否定期复扫基础镜像与历史镜像。
   - 是否存在按严重度阻断拉取 / 部署的策略（critical / high 阈值）；豁免是否有到期与审批。
   - 扫描器数据库是否更新、结果是否可被审计；本 skill 只评策略与配置，不跑扫描器。

7. **保留、审计与运维**
   - 保留策略是否清理过期 tag / 未引用层；垃圾回收是否启用；删除保护是否开启。
   - 审计日志是否启用、是否投递到远程 / 不可变存储、保留期与访问控制是否合适。
   - 复制链路是否使用 TLS、是否按项目 / 仓库过滤；Webhook 是否要求 TLS 并校验来源 / 签名。
   - 备份与恢复是否覆盖 registry 元数据与内容（具体备份方法按组织规范，不在本 skill 展开）。

8. **证据、优先级与修复**
   - 先确认授权与业务影响，再按：匿名推送 / 未认证推送 → 默认管理员、管理面公网暴露、RBAC
     关闭 → 签名验证关闭 / 不阻断未签名、TLS 关闭或弱版本、管理员机器人账号 → 公开项目、
     扫描未执行 / 不阻断、tag 可变、复制明文、Webhook 不安全 → 保留 / GC / 审计 / SBOM /
     删除保护等治理项。
   - 每条 finding 写：registry / 项目、环境、配置字段与原始值或脱敏摘要、证据时间（UTC）、
     为什么构成风险、根因修复位置、回归验证方式与负责人。
   - 明确区分「显式为不安全」「已核对的控制」「未导出（`UNVERIFIED`）」。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + registry / 项目 + 环境 + 字段路径 + 原始值或脱敏摘要 + 时间（UTC）`。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  策略值、账号、扫描结果或漏洞编号。
- 组织 / 云账号级策略、部署准入控制器与 CI 签名校验可能补偿 registry 侧缺口；补偿只能降低
  可能性，不能把明确的配置缺口直接标为无风险。
- 规则输出是**启发式候选**，需结合项目成员、CI 令牌、部署准入与业务上下文人工定级。

## Verification

- [ ] 授权范围、registry / 项目、环境、导出时间与证据来源已记录。
- [ ] 已核对 TLS 与最低版本、管理 UI / 管理 API 暴露面。
- [ ] 已核对匿名拉取 / 推送、推送认证、默认管理员与 SSO / MFA。
- [ ] 已核对项目 RBAC、公开项目、机器人账号 scope / 角色 / 过期。
- [ ] 已核对签名验证、阻断未签名、不可变 tag、SBOM / provenance。
- [ ] 已核对扫描启用、推送触发、严重度阻断策略与豁免。
- [ ] 已核对保留 / GC / 审计（含远程投递）/ 删除保护 / 复制 TLS 与过滤 / Webhook TLS。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未登录仓库、未拉取或推送镜像、未改任何配置。

## 可执行检查（离线脚本）

[`scripts/check_registry_posture.py`](scripts/check_registry_posture.py) 是本 skill 自带的只读、
离线检查脚本：解析本地 JSON / JSONL 姿态导出，不联网、不登录 registry、不拉取或推送镜像、
不调用管理 API、不修改输入。

```bash
python skills/container-registry-review/scripts/check_registry_posture.py --input registry-posture.json
python skills/container-registry-review/scripts/check_registry_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 27 条规则覆盖匿名拉取 / 推送、未认证推送、明文 / 弱 TLS、默认管理员、管理 UI / 管理 API
  公网暴露、项目 RBAC、公开项目、机器人账号过度授权 / 无过期、签名验证 / 阻断未签名 / 不可变
  tag / SBOM、扫描启用 / 推送触发 / 严重度阻断、保留 / GC、审计 / 远程投递、删除保护、复制
  TLS / 过滤与 Webhook TLS。
- 输入结构见脚本 docstring；缺失核心字段按 `REG-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合项目成员、CI 令牌与部署准入人工确认；单元测试
  `tests/test_check_registry_posture.py` 在仓库夹具上离线实跑通过，**未在真实 registry 上实跑**。

## References

- [`references/registry-review-checklist.md`](references/registry-review-checklist.md) — 仓库清单、
  传输 / 暴露、认证 / 账号、授权与项目、内容信任、扫描、保留审计运维与治理检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读
  导出证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- OWASP Docker Top 10: <https://owasp.org/www-project-docker-top-10/>
- SLSA — Supply-chain Levels for Software Artifacts: <https://slsa.dev/>
- Sigstore / Cosign documentation: <https://docs.sigstore.dev/>
- CIS Benchmarks — Docker / Kubernetes: <https://www.cisecurity.org/cis-benchmarks>
- Harbor security documentation: <https://goharbor.io/docs/>

## 维护信息

- 可执行层：`scripts/check_registry_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_registry_posture.py` 在仓库夹具上离线实跑通过，**未在真实 registry /
  云托管仓库上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实目标实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源（仅选题方向，reference only，no text copied）：
  `mukul975/Anthropic-Cybersecurity-Skills` 的 `securing-container-registry-images`、
  `securing-container-registry-with-harbor`（Apache-2.0，commit `87435c9`）；正文、references
  与脚本均为自有措辞 / 自写实现，未复制上游正文、脚本或 payload。
