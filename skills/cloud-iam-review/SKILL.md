---
name: cloud-iam-review
description: >
  Review cloud provider identity and access management (AWS IAM, Azure RBAC and workload identities, GCP
  IAM, Alibaba Cloud RAM and comparable): users, roles, service accounts, policies, trust and
  cross-account relationships, access keys, MFA and privilege-escalation combinations. Works from exported
  IAM policy JSON, IaC, or scoped read-only audit credentials. Use for least-privilege reviews and cloud
  permission audits of accounts your organisation owns. Not for enterprise SSO / directory design (use
  identity-sso-review or identity-ad-review) and not for testing application authorization (use
  web-authz-review or api-security).
---

# 云 IAM 权限评审

对组织自有云的 IAM 配置做「身份 × 权限 × 信任」静态评审：谁是谁、能做什么、能信任谁、能否通过组合权限提升、离开时是否收得回来。
产出：身份-权限矩阵、高风险权限路径、最小权限建议与复核清单。本 skill 与 Suncrow 无关，可在任何云环境使用；只做授权评审，不提供武器化脚本或漏洞利用 payload。

## 与相邻 skill 的分工

- `identity-sso-review` / `identity-ad-review`：企业 IdP / 目录服务（OIDC / SAML / AD）。本 skill 只看云平台原生身份、策略与信任关系（含工作负载身份联合）。
- `cloud-storage-review` / `cloud-container-review` / `cloud-iac-review`：资源与 IaC 侧配置；本 skill 只回答「谁能对这些资源做什么」。
- `crypto-secrets-review`：长期密钥的存储与轮换；本 skill 关注长期凭据是否存在、权限多大、能否换成短期角色 / 联合身份。
- `codeaudit`：需要从源码证明某条路径可利用时用其方法；本 skill 只从策略与配置证明权限。

## 授权与安全边界

- **需要**：云账号 / 订阅 / 项目清单、评审范围（全部或指定 OU / 资源组 / 项目）、只读审计凭据或导出的策略文件、时间窗与联系人。
- 优先使用只读凭据或导出文件（策略 JSON、信任策略、IaC）；报告里**不保存**任何访问密钥、客户端密钥或会话令牌。
- **不做权限提升实弹验证**。若要用「授权边界实验」证明某条组合路径，只在自有的隔离测试账号 / 沙箱中进行并先获批准；否则只做配置级证明并标注 `假设（待验证）`。
- 不枚举范围外账号；跨账号信任只评审配置，不断言对方账号内部权限。

## Workflow

1. **范围与身份清单**
   - 盘点身份：根 / 主账号、人类用户、用户组、角色、服务账号 / 工作负载身份、联合身份、第三方受托方、CI/CD 与自动化账号、匿名 / 公共主体。
   - 标出高价值目标：能读全部数据、能改 IAM、能创建 / 删除资源、能写日志、能管密钥、能改网络与信任策略的身份。

2. **权限展开**
   - 收集全部策略：托管 / 内联策略、权限边界、组织级策略（SCP / 限制）、资源策略、ACL，并与身份绑定表对齐。
   - 对每条关键策略写清「允许什么动作 × 什么资源 × 什么条件」；列出通配符（`*`、`iam:*`、存储全通配）、条件缺失、跨账号信任过宽（如任意主体但无外部 ID / 条件）。

3. **高风险路径分析（只基于配置）**
   - 权限组合：能改策略 / 能绑角色 / 能读凭据 / 能创建长期密钥 / 能冒充服务账号的组合是否让某身份实质成为管理员。
   - 长期静态凭据：access key / 客户端密钥未轮换、无 MFA、根 / 主账号未启用 MFA、凭据被写入镜像或 CI 配置。
   - 工作负载身份信任条件过宽（任意仓库 / 任意分支 / 任意主体都能代入）。
   - 闲置身份与未使用权限（来自云访问分析或审计日志的只读数据，若有）。

4. **输出与最小权限建议**
   - 生成身份-权限矩阵（见 [`references/iam-review-checklist.md`](references/iam-review-checklist.md) 模板）：身份、类型、关键权限、资源范围、条件、风险、结论、建议。
   - 每条高风险路径写：前提、配置证据、可证明的影响、修复（去通配、加条件 / 外部 ID、换短期凭据、拆角色、加边界、收回闲置权限）。
   - 云内部语义拿不准时标 `假设（待验证）`，并写验证方式（官方文档条目或隔离账号实验）。

5. **复核**
   - 建议执行后重新导出策略再核对，确认风险确实消失；记录残余风险与豁免（批准人、到期日）。

## Evidence and Uncertainty

- 证据引用：策略 ARN / 资源 id、策略 JSON 片段（脱敏）、身份绑定表、IaC `file:line`、只读审计事件。
- 区分 `已确认（证据: …）`（策略原文显示允许）与 `假设（待验证）`（依赖云内部行为或另一账号权限）；查不到写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不把「策略里有 `*`」直接等同于「已能控制整个账号」：要说明资源类型、条件与是否有边界。
- 不编造账号 id、ARN、角色名或审计事件；账号标识可脱敏。

## Verification

- [ ] 范围、身份清单、数据来源与只读凭据的使用已记录；未接触范围外账号。
- [ ] 每个高风险结论有策略 / 配置证据，并标明是配置层确认还是需要隔离验证。
- [ ] 身份-权限矩阵覆盖高价值权限类别（IAM、数据、密钥、日志、网络、计算）。
- [ ] 每条修复建议可落地（具体到策略字段 / 条件 / 角色拆分），并给出复核方式。
- [ ] 报告不含真实密钥、客户端密钥、令牌或未脱敏账号信息。

## 可执行检查（离线脚本）

[`scripts/check_iam_policies.py`](scripts/check_iam_policies.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的 IAM 策略 / 角色 JSON，不调用云 API、不修改输入。

```bash
python skills/cloud-iam-review/scripts/check_iam_policies.py --policy export.json
python skills/cloud-iam-review/scripts/check_iam_policies.py --policy ./exports --account-id 123456789012 --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、无法解析或没有 `Statement` / `PolicyDocument`。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**（例如 `Action: "*"` 可能被 `Condition` 或 SCP 约束），必须结合策略上下文与只读查询人工确认；单元测试 `tests/test_check_iam_policies.py` 在仓库夹具上离线实跑通过，**未在真实云账号实跑**。

## References

- [`references/iam-review-checklist.md`](references/iam-review-checklist.md) — 身份类型、策略检查项、高风险权限组合、矩阵与发现模板。

外部文档（只做概念映射，以官方最新版本为准）：

- AWS IAM User Guide — <https://docs.aws.amazon.com/IAM/latest/UserGuide/>
- Azure role-based access control — <https://learn.microsoft.com/azure/role-based-access-control/>
- Google Cloud IAM — <https://cloud.google.com/iam/docs>
- Alibaba Cloud RAM — <https://www.alibabacloud.com/help/en/ram>

## 维护信息

- 可执行层：`scripts/check_iam_policies.py` 自研离线只读脚本；单元测试 `tests/test_check_iam_policies.py` 在仓库夹具上实跑通过，**未在真实云账号实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；云厂商文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
