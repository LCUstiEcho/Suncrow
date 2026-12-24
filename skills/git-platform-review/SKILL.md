---
name: git-platform-review
description: >
  Read-only, evidence-first review of organization-level Git hosting governance from local
  exports: GitHub Enterprise Cloud / Server, GitLab.com / self-managed, Bitbucket, Gitea or
  Forgejo. Covers SSO / SCIM / MFA, default repository permissions, outside collaborators,
  repo creation and deletion, IP allow lists, audit log streaming, secret / code scanning,
  branch and tag protection, rulesets and environment protection, organization owners,
  dormant admins, deploy keys, PAT scope and expiry, OAuth / GitHub Apps and bot accounts,
  Actions allow-lists, token permissions, fork PR approval, self-hosted runner isolation,
  SHA pinning, artifact retention, webhooks, integration tokens and audit / anomaly alerting.
  Use for authorized reviews of organizations you own. Parses local exports only; never calls
  GitHub / GitLab APIs, authenticates, enumerates repositories or changes settings.
---

# Git 托管平台组织治理安全评审（Git platform governance review）

对自有或已获书面授权的 Git 托管组织做一次**只读、证据优先**的组织级治理评审：从组织设置
导出、仓库保护 / 规则集清单、成员与令牌授权导出、Actions / Runner 策略、Webhook 与审计
配置中，核对谁能改代码、谁能改保护、CI 能拿到什么权限以及变更是否可追溯。产出：平台 /
组织清单、证据快照、控制项矩阵、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 GitHub Enterprise Cloud / Server、GitLab.com / 自建、
Bitbucket Cloud / Data Center、Gitea / Forgejo 及同类平台；脚本只解析本地 JSON / JSONL
导出，不调用任何 API、不认证、不枚举仓库 / 成员 / 令牌 / 应用、不测试 Webhook、不修改
组织或仓库设置。

## 与相邻 skill 的分工

- `cicd-pipeline-review`：单条管线定义、触发条件、凭据传递与 Runner 执行信任边界；本 skill
  评组织级治理（SSO、分支保护、PAT、deploy key、Runner 组、Webhook、审计），不逐条审
  workflow YAML。
- `supply-chain-intake-review`：引入新依赖 / 工具 / 平台前的尽调与准入；本 skill 评已接入
  平台的治理姿态与存量授权。
- `crypto-secrets-review`：密钥 / 令牌的存储、轮换与分发；本 skill 只把 PAT、deploy key、
  integration token 的权限范围与生命周期作为平台治理项。
- `vuln-triage` / `pentest-report`：治理缺口交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的组织、企业实例与仓库；记录平台 / 版本、环境、
  导出时间（UTC）与证据来源。测试组织结论不外推到生产。
- **只读离线**：只读取组织设置导出、仓库保护 / 规则集导出、成员与令牌授权清单（脱敏）、
  Actions 策略导出、Webhook 配置与审计记录。
- **不主动操作**：不调用 GitHub / GitLab / Bitbucket API、不认证、不枚举仓库 / 成员 /
  令牌 / 应用、不创建 PR / issue、不触发 Actions、不测试 Webhook、不尝试令牌或 SSH key。
- **不执行写操作**：不修改成员、分支保护、规则集、Runner、Actions 策略、Webhook 或审计
  设置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 PAT、deploy key、Webhook secret、OAuth token、SSH
  私钥、用户 PII 或仓库敏感信息；使用稳定别名与脱敏摘要。
- **导出不等于生效**：保护可能来自 organization ruleset、repository ruleset、默认分支策略或
  资产继承；未导出的仓库 / 规则 / 应用按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，
  不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写令牌窃取、Actions 注入、
  分支保护绕过或 Webhook 伪造步骤。

## Workflow

1. **范围与组织清单**
   - 列出平台 / 版本、组织、企业实例、环境、仓库规模与成员类型；记录导出源（组织设置、
     规则集、成员 / 令牌导出、Actions 策略、审计日志）、哈希与导出时间（UTC）。
   - 未覆盖的组织 / 仓库 / 集成单列 `UNVERIFIED`。

2. **身份与组织边界**
   - SSO / SAML 强制、SCIM 自动停用、MFA 强制；默认仓库权限只读；外部协作者、仓库创建 /
     删除、私有仓库 fork 受限；域名验证与 IP allow list 按需启用。
   - 组织 owner 数量合理、无休眠管理员、机器 / bot 账号最小权限。

3. **代码与发布保护**
   - 默认分支受保护，必须 ≥ 2 个审批、dismiss stale reviews、Code Owner / 签名提交、状态
     检查、对话解决与线性历史；管理员不能随意绕过，规则集绕过主体受限。
   - Tag / release 保护与部署环境审批、管理员绕过限制到位；部署环境需保护规则。

4. **令牌、密钥与应用**
   - deploy key 单仓库且只读；PAT 使用 fine-grained、必须有到期日、权限最小化；SSH key
     定期评审；OAuth / GitHub Apps / bot 最小权限并经评审。
   - Webhook 启用 secret 与 TLS 校验、只订阅必要事件；集成令牌最小权限；SSO 会话不过长。

5. **CI / Actions 供应链**
   - Actions 使用允许列表；默认 token 只读；fork PR 需审批；第三方 Action 固定完整
     commit SHA；artifact / log 保留期不过长。
   - 自托管 Runner 临时化、不接公开仓库、Runner 组按仓库最小授权。

6. **检测与审计**
   - secret scanning 与 push protection、code scanning、Dependabot alerts 启用。
   - 审计日志外发到 SIEM、保留 ≥ 90 天；异常 / 密钥泄露 / 管理员变更告警启用。

7. **输出与交接**
   - 生成组织 × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`，修复后按回归矩阵复核。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、组织 / 仓库别名或规则集名称（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `SCM-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、仓库数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/git-platform-review/scripts/check_git_platform.py --input ./exports/git-orgs.json
python skills/git-platform-review/scripts/check_git_platform.py --input ./exports --json --fail-on high
python skills/git-platform-review/scripts/check_git_platform.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 65 条规则（64 条姿态规则 + 1 条完整度提示），覆盖组织 SSO / SCIM / MFA / 默认权限 /
  外部协作者 / 仓库创建删除 / fork / IP allow list / 域名 / 审计外发 / secret & code
  scanning / Dependabot、分支 / Tag / 环境保护 / 审批 / 签名 / 状态检查 / 管理员绕过 /
  规则集绕过、owner / 休眠管理员 / 外部协作者 / 机器账号 / deploy key / PAT / SSH key /
  OAuth & GitHub Apps / bot、Actions 允许列表 / token 权限 / fork PR / 自托管 Runner /
  SHA 固定 / 保留期、Webhook / 集成令牌 / SSO 会话、审计保留 / 异常 / 密钥 / 管理员变更
  告警。
- 输入结构见脚本 docstring；缺失核心字段按 `SCM-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合平台实际生效的规则集（仓库级、组织级与继承）、组织策略
  与业务上下文人工确认；单元测试 `tests/test_check_git_platform.py` 在仓库夹具上离线实跑
  通过，**未在真实 GitHub / GitLab / Bitbucket / Gitea 组织上实跑**。

## References

- [`references/git-platform-review-checklist.md`](references/git-platform-review-checklist.md) —
  `SCM-1..SCM-50`：范围与组织清单、身份与组织边界、代码与发布保护、令牌 / 密钥 / 应用、
  CI 与 Actions 供应链、检测与审计、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体功能命名与默认值以各平台官方最新文档为准）：

- GitHub 组织安全与分支保护文档: <https://docs.github.com/en/organizations>
- GitHub Actions 安全加固: <https://docs.github.com/en/actions/security-guides>
- GitLab 安全与合规文档: <https://docs.gitlab.com/ee/security/>
- Bitbucket 安全与权限文档: <https://support.atlassian.com/bitbucket-cloud/>
- Gitea 安全文档: <https://docs.gitea.com/>

## 维护信息

- 可执行层：`scripts/check_git_platform.py` 自研离线只读脚本；单元测试
  `tests/test_check_git_platform.py` 在仓库夹具上离线实跑通过，**未在真实 Git 托管平台上
  实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`cicd-pipeline-review` 侧重单条管线、`crypto-secrets-review`
  侧重密钥本身，组织级 Git 平台治理缺少专门落点）；概念对照 GitHub / GitLab / Bitbucket /
  Gitea 官方文档。未复制任何上游正文、payload 或脚本。
