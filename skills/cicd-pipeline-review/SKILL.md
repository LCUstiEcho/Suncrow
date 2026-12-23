---
name: cicd-pipeline-review
description: >
  Security review of CI/CD pipeline definitions and runner settings for repositories your organisation
  owns: GitHub Actions, GitLab CI and similar systems. Checks which triggers run with secrets or write
  tokens, expression injection from attacker-controlled commit or issue text, unpinned third-party
  actions and remote includes, over-broad OIDC trust, cache and artifact poisoning, and self-hosted
  runner isolation. Delivers concrete workflow patches. Use when auditing workflow YAML or pipeline
  settings for supply-chain and privilege risks. Not for vetting third-party packages or models before
  adoption (use supply-chain-intake-review), not for cloud resource configuration (use cloud-iac-review).
---

# CI/CD 管线安全评审

对组织自有仓库的 CI/CD 定义与 runner 配置做一次**按信任边界**的评审：谁能触发、触发后拿到什么身份、
执行谁写的代码、产物和缓存流向哪里。产出：管线清单与信任边界表、带证据的发现清单（已确认 / 假设 / UNVERIFIED）、
可直接提交的 workflow 补丁与复核 checklist。
本 skill 与 Suncrow 无关，可在任意环境使用；只评审自有或已获书面授权的仓库，不向第三方仓库投递测试 PR，
不提取真实密钥，不提供可投毒的现成 exploit。

## 与相邻 skill 的分工

- `supply-chain-intake-review`：引入第三方包 / 镜像 / 模型 / 数据集**之前**的尽调（所有权、版本、哈希、许可、准入结论）。
  本 skill 看的是管线的**触发器、令牌、执行逻辑与信任边界**；第三方 action / 镜像在管线里的使用方式在这里审。
- `cloud-iac-review`：已部署基础设施的 IaC（Terraform / CloudFormation / Helm 等）；`cloud-iam-review`：云身份与权限。
  本 skill 只在管线**使用**云凭据 / OIDC 联邦**换取**云身份时检查信任条件，不重复审云端策略本身。
- `crypto-secrets-review`：组织层面的密钥台账、存放、轮换与撤销。本 skill 只看密钥在管线里是否会暴露给不该看到的上下文。
- `third-party-code-review`（Suncrow 内置）：Suncrow 平台内引入第三方代码时的审批门禁；与 CI/CD 管线评审场景不同。
- `codeaudit`：源码审计；本 skill 只看管线定义与运行器配置。
- Suncrow 环境：确认的 finding 交回 `vuln-triage` 与 `pentest-report`。

## 适用前提（授权与安全边界）

- **书面授权**：明确被评审的仓库、组织、允许读取的设置导出（权限、secret 名称清单、runner 组、环境规则）、
  是否允许在**测试仓库**做行为验证、时间窗与联系人。没有授权时只做静态评审。
- **不碰真实密钥**：只核对 secret 的**名称、作用域与引用位置**，不打印、不导出 secret 值。行为验证只在
  自建的测试仓库里用值形如 `CANARY-<随机串>` 的假 secret 进行；不向本组织其他仓库或任何第三方仓库发测试 PR。
- **行为验证只用无害 canary**：目标是观察假 secret 是否出现在日志 / 产物 / 操作员自建 listener 的回调里；
  不写持久化、不修改仓库内容、不尝试越出测试仓库、不向外部系统发起真实操作（部署、发布、支付）。
- **fork / 外部贡献者**：只在自己的测试仓库 / 测试 fork 里模拟外部贡献者；验证结束后清理分支、PR、runner 上的残留。
- **数据保护**：报告里 secret 只写名称与脱敏后的引用位置；日志摘录如含内部主机名或账号先打码。

## Workflow

1. **盘点管线与运行环境**
   - 文件：`.github/workflows/*.yml`、`.gitlab-ci.yml` 及其 `include`、组织级 reusable workflow / 模板、部署脚本入口。
   - 触发器：`push`、`pull_request`、`pull_request_target`、`workflow_run`、`workflow_call`、`issue_comment`、
     `issues`、`schedule`、`workflow_dispatch`、GitLab 的 MR pipeline / 分支 pipeline / 定时 / 手动 / 多项目触发。
   - 权限与身份：`permissions`（workflow 与 job 级）、`GITHUB_TOKEN`、`id-token`（OIDC）、GitLab `CI_JOB_TOKEN`、
     服务账号与云凭据、部署密钥、环境（environment）与其保护规则。
   - 执行面：托管 runner 还是自托管 / 共享 runner、`container:` / `services:`、是否挂载 docker socket、缓存与制品、部署目标。
   - 为每条管线写一行：触发事件 → 谁能触发 → 运行时拥有的身份 / secret → 会执行谁的代码 → 产出流向。

2. **建立信任边界模型**
   - 把触发者分级：外部贡献者（fork PR、无权限评论者）、仓库写权限成员、维护者 / 管理员、外部服务回调。
   - 问三个问题：**不可信代码会在拥有什么身份时执行？** **攻击者可控的文本会不会被当成脚本 / 表达式求值？**
     **产物 / 缓存 / 令牌会不会从低信任上下文流到高信任上下文？**
   - 标出经典越权路径：在 `pull_request_target` 里 checkout 并运行 PR 头部的代码；`workflow_run` 下载并执行
     不可信工作流上传的制品；由 issue / PR 标题等上下文值直接插值进 `run:`；发布任务恢复 PR 可写的缓存键；
     自托管 runner 被外部 PR 占用且不重置。逐条对照 [`references/cicd-review-checklist.md`](references/cicd-review-checklist.md)。

3. **写测试矩阵与无害验证方案**
   - 每条用例写：ID、管线 / 文件行号、触发场景、检查项、期望的安全行为、验证方式（静态 / 自建测试仓库 canary）、证据留存。
   - 默认只做静态评审（`file:line` + 设置导出）。只有在自建测试仓库里、经授权且 secret 为 canary 值时才做行为验证：
     例如用测试 fork 发一个只打印 / 回传 canary 的 PR，观察 canary 是否出现在日志、制品或自建 listener 中。
   - 不在真实仓库里用真实 secret 做验证；不对生产部署环境做写入测试。

4. **执行与记录**
   - 静态：记录文件路径 + 行号 + 片段（脱敏）、事件触发条件、`permissions` 原文、action 引用形式（tag 还是 SHA）、
     secret 引用位置、environment 保护规则、runner 标签 / 组。
   - 行为（仅测试仓库）：记录时间、测试仓库、PR / 运行 id、假 secret 名称与 canary 前缀、观察结果（日志行 / 产物 / 回调）、是否可重复。
   - 每条结论至少重复 2 次或写明样本量；平台行为以官方文档与实测为准，不凭印象断言。

5. **判定、定级与报告**
   - `已确认（证据: …）`：配置原文直接证明（如外部可触发的 `pull_request_target` + checkout PR 头部 + 引用 secret），
     或在测试仓库里观察到了 canary 泄露 / 未授权执行；`假设（待验证）`：静态上可疑但受平台设置影响、未做行为验证；
     `UNVERIFIED`：无法读取必要设置或测试仓库不可用。
   - 常见误报：看起来「不可信」的输入实际上受平台默认限制（例如 fork PR 拿不到 secrets）；reusable workflow 里
     调用方的 `permissions` 更严格；action 用的 tag 实际上由受保护发布流程管理；`pull_request_target` 只做打标签
     且不 checkout 不可信代码。逐条说明为什么不成立。
   - 定级依据**已证明的影响**：能否获取生产 secret / 云身份、能否写入主分支或发布产物、是否影响所有下游用户、
     是否需要外部贡献者身份或更高前置条件。不因「用了 pull_request_target」标签直接给高分。

6. **修复建议（给到可提交的补丁）**
   - 最小权限：在 workflow 顶层设置只读默认 `permissions`，需要写权限的 job 单独声明；`actions/checkout` 在不需要
     后续 git 凭据时设 `persist-credentials: false`。
   - 触发器：避免在 `pull_request_target` / `workflow_run` / `issue_comment` 等特权上下文中 checkout 或执行不可信代码；
     需要先读 PR 内容的场景改为无 secret 的 `pull_request` 工作流 + 制品 + 特权工作流校验来源，或加人工审批门。
   - 表达式注入：不把 `${{ github.event.* }}`、分支名、提交信息、issue / PR 文本直接写进 `run:`；
     改为经 `env:` 传入的变量并在脚本中正确引用；不要把不可信输出写进 `GITHUB_ENV` / `GITHUB_OUTPUT` 后被后续步骤信任。
   - 第三方代码：action / include / 镜像固定到不可变引用（完整提交 SHA、digest）；限制允许的 action 列表；
     外部 `include: remote` 不可信时移除或改为固定版本 + 审核。
   - 身份联邦：OIDC 信任策略限定 `sub`（仓库、分支 / 环境、受众 `aud`），不使用 `repo:*` 类通配；部署环境加
     必需审批人与分支限制。
   - 执行面：外部可触发的仓库尽量不用自托管 / 持久化 runner；使用临时（ephemeral）runner；作业容器不挂 docker socket、
     不 `privileged`；缓存与制品按信任边界隔离键，不把不可信产物交给高权限任务执行。
   - 修复后用同一清单复核，并建议在仓库加一条 CI lint（固定 action SHA、最小权限检查等）。

7. **交接**
   - 每条发现：ID、标题、管线与文件 `file:line`、触发场景与前置条件、状态与证据、严重度、已证明的影响、
     修复补丁（diff 或逐项配置）、回归验证方式。Suncrow 环境交给 `vuln-triage` 与 `pentest-report`。

## Evidence and Uncertainty

- 每条结论附来源：workflow `file:line` + 片段（脱敏）、设置导出 / 环境规则、或自建测试仓库里的运行 id 与观察结果。
- 严格区分 `已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `UNABLE TO CITE`；平台默认行为以官方文档为准，
  不凭记忆写「某平台默认给写权限」。
- 不编造 secret 名称、运行 id、日志行或平台规则；无法读取的设置写成假设并写明需要谁导出什么。

## Verification

- [ ] 授权范围已确认；只在自建测试仓库用 canary 假 secret 做行为验证，没有触碰真实密钥或第三方仓库。
- [ ] 管线清单覆盖文件、触发器、权限、secret 引用、环境、runner、制品 / 缓存与部署目标。
- [ ] 信任边界表写清了「谁能触发 → 运行时身份 → 执行谁的代码 → 产物流向」。
- [ ] 每个「已确认」都有配置原文或测试仓库 canary 证据，并排除了平台默认限制与保护规则造成的误报。
- [ ] 严重度依据已证明的影响与前置条件；修复建议具体到 `permissions`、触发器、SHA 固定、`env` 传值、OIDC 条件等字段。
- [ ] 报告不含真实 secret 值或未脱敏的内部信息；测试仓库的分支、PR 与残留已清理。
- [ ] 记录了评审日期、被评审仓库的 commit / 默认分支状态与所用工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_workflows.py`](scripts/check_workflows.py) 是本 skill 自带的只读、离线检查脚本：解析本地 GitHub Actions / GitLab CI 工作流 YAML，不触发流水线、不调用平台 API（GitHub Actions 解析需要 PyYAML）。

```bash
python skills/cicd-pipeline-review/scripts/check_workflows.py --path .github/workflows
python skills/cicd-pipeline-review/scripts/check_workflows.py --path .github/workflows/ci.yml --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、YAML 解析失败或没有可识别工作流。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合仓库权限设置、runner 与分支保护人工确认；单元测试 `tests/test_check_workflows.py` 在仓库夹具上离线实跑通过，**未在真实仓库流水线实跑**。

## References

- [`references/cicd-review-checklist.md`](references/cicd-review-checklist.md) — 触发器与信任边界、权限与令牌、表达式注入、
  第三方 action / include、secret 与 OIDC、runner 与容器、制品 / 缓存 / 部署、GitLab CI 对照与发现模板。

外部文档（只作概念映射，以官方最新版本为准）：

- GitHub Docs — Secure use reference for GitHub Actions — <https://docs.github.com/en/actions/reference/security/secure-use>
- GitHub Docs — Securely using `pull_request_target` — <https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target>
- GitLab Docs — CI/CD variables — <https://docs.gitlab.com/ci/variables/>
- GitLab Docs — CI/CD pipelines — <https://docs.gitlab.com/ci/pipelines/>
- OWASP CI/CD Security Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/CI_CD_Security_Cheat_Sheet.html>
- SLSA — Supply-chain Levels for Software Artifacts — <https://slsa.dev/>

## 维护信息

- 可执行层：`scripts/check_workflows.py` 自研离线只读脚本；单元测试 `tests/test_check_workflows.py` 在仓库夹具上实跑通过，**未在真实仓库流水线实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；平台行为只链接官方文档作映射参考。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
