---
name: cloud-iac-review
description: >
  Code review of infrastructure as code for cloud and platform teams: Terraform, CloudFormation, Bicep,
  Pulumi, Helm, Kustomize and Ansible. Looks for risky defaults, wildcard or public exposure, missing
  encryption and logging, over-broad IAM, open security groups, unsafe state and secret handling, module
  and provider pinning, and drift between IaC and what is deployed. Use when reviewing a pull request,
  module or plan for infrastructure changes. Not for auditing live cloud permissions (use cloud-iam-review)
  and not for application source vulnerabilities (use codeaudit).
---

# IaC 基础设施代码评审

在基础设施变更合并之前，从 Terraform / CloudFormation / Bicep / Pulumi / Helm / Kustomize / Ansible 的代码与执行计划里找出**会进入生产的高风险配置**。
产出：按变更 / 资源组织的评审意见、`file:line` 证据、可落地的代码修改建议与复核方式。本 skill 与 Suncrow 无关；只做代码与计划评审，不执行 `apply`。

## 与相邻 skill 的分工

- `cloud-iam-review`、`cloud-storage-review`、`cloud-container-review`：对**已部署**的云配置做系统评审；本 skill 在合并前看 IaC 源码与 plan，二者可先后使用。
- `codeaudit`：应用源码的漏洞审计；本 skill 只关注基础设施资源定义、变量默认值、模块与流水线权限。
- `supply-chain-intake-review`：引入新的第三方模块 / provider / 镜像前的尽调；本 skill 审已有模块的用法与固定方式。

## 授权与安全边界

- **需要**：仓库 / PR / 分支、目标环境（dev / staging / prod）、云账号与区域、评审范围、联系人。
- 只用只读方式：读代码、读 plan / diff 输出、读模块与 provider 版本；**不运行 `apply` / `destroy` / `import`**，不修改远程状态，不访问生产资源。
- 需要 plan 时使用团队既有流水线产物或只读凭据在非生产环境生成；不把凭据写进命令历史或报告。
- 报告里不粘贴真实密钥、state 内容或个人数据；变量只写名称与是否设置了安全默认值。

## Workflow

1. **确认变更面**
   - 读 PR 描述：解决什么问题、影响哪些资源、目标环境、风险等级、回滚方式。
   - 列出受影响的资源类型与变更动作（create / update / replace / delete）；`replace` 与 `delete` 优先审。
   - 有 plan 输出时以 plan 为准（它反映变量与模块展开后的真实值），代码用于定位 `file:line`。

2. **变量、默认值与环境差异**
   - 变量默认值是否安全（默认开放 0.0.0.0/0、默认关闭加密、默认公开存储、默认过大权限）。
   - prod 与 dev 是否用同一套默认；是否存在「dev 宽松、prod 忘了收紧」。
   - 敏感变量是否标为 sensitive、是否来自密钥管理而不是明文 tfvars。

3. **逐类风险配置**（完整清单见 [`references/iac-review-checklist.md`](references/iac-review-checklist.md)）
   - 网络：安全组 / 防火墙 / NSG / 路由的 `0.0.0.0/0` 与 `::/0`、管理端口开放、公共 IP、公网负载均衡。
   - 身份：IAM 策略通配、信任策略过宽、角色权限超出资源用途、服务账号密钥。
   - 存储与数据：公共访问阻止、加密与密钥、版本 / 保留、备份与删除保护、日志桶。
   - 计算与容器：镜像 digest、特权与宿主挂载、公开端点、实例元数据访问限制。
   - 日志与监控：审计、流日志、告警缺失；资源标签与归属。

4. **模块、provider 与状态**
   - 模块与 provider 是否固定版本（tag / commit）；是否引用可变的远程分支。
   - 远程状态：存储位置、加密、加锁、访问控制、是否可能含明文敏感值；state 是否被提交进仓库。
   - CI 执行身份：权限是否只够本流水线、是否允许任意 PR 读取生产密钥。

5. **漂移与执行安全**
   - 是否存在绕过 IaC 的手工改动（用只读查询或 drift 检测结果佐证）；漂移会让本次 plan 与实际不一致。
   - 变更是否需要审批、是否分阶段（先 plan 后 apply）、是否有销毁保护；`create_before_destroy`、生命周期规则是否合理。
   - 团队已有的 lint / 策略即代码（policy-as-code）结果作为辅助证据，不替代人工判断。

6. **输出与复核**
   - 每条意见：`file:line`、资源地址、问题、影响、修复示例（代码块）、严重度、是否为阻塞合并项。
   - 修复后在新的 plan 中确认对应资源属性已改变；无法验证时写明 `UNVERIFIED`。

## Evidence and Uncertainty

- 证据引用：`file:line`、资源地址（如 `module.x.aws_security_group.y`）、变量名与取值来源、plan 片段、只读查询输出。
- 区分 `已确认（证据: …）`（代码 / plan 明确显示）与 `假设（待验证）`（如「该变量在 prod 可能被覆盖为更严格的值」）；无法确认写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不把「代码里写了宽松配置」直接等同于「线上已开放」：先说明 plan / 部署状态；线上确认交给对应的云评审 skill。
- 不编造资源地址、行号、plan 输出或云厂商默认行为；不确定的默认值写 `假设（待验证）` 并给出查证方式。

## Verification

- [ ] 受影响资源与变更动作（含 replace / delete）已列出，plan 与代码一致。
- [ ] 变量默认值、环境差异与敏感值来源已检查。
- [ ] 网络、身份、存储、计算、日志五类高风险配置都有结论或 `不适用`。
- [ ] 模块 / provider 固定、远程状态安全、CI 执行身份已检查。
- [ ] 每条意见有 `file:line` 与修复示例；未确认项标 `假设（待验证）` / `UNVERIFIED`。
- [ ] 报告不含密钥、state 内容或个人数据。

## 可执行检查（离线脚本）

[`scripts/check_iac_exposure.py`](scripts/check_iac_exposure.py) 是本 skill 自带的只读、离线检查脚本：逐行扫描本地 Terraform / CloudFormation 文本，不运行 `terraform plan`、不执行模板、不调用云 API。

```bash
python skills/cloud-iac-review/scripts/check_iac_exposure.py --iac ./infra
python skills/cloud-iac-review/scripts/check_iac_exposure.py --iac main.tf --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**（基于行与窗口匹配，不解析变量 / 模块 / 条件），必须对照 `terraform plan` 输出或已部署资源人工确认；单元测试 `tests/test_check_iac_exposure.py` 在仓库夹具上离线实跑通过，**未在真实云账号实跑**。

## References

- [`references/iac-review-checklist.md`](references/iac-review-checklist.md) — 变量、网络、身份、存储、计算、日志、模块与状态、漂移的逐项检查表与评审意见模板。

外部文档（概念映射，以官方最新版本为准）：

- Terraform security — <https://developer.hashicorp.com/terraform/language/state/sensitive-data>
- AWS CloudFormation best practices — <https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/best-practices.html>
- Kubernetes Pod Security Standards — <https://kubernetes.io/docs/concepts/security/pod-security-standards/>
- Ansible security automation — <https://docs.ansible.com/ansible/latest/playbook_guide/index.html>

## 维护信息

- 可执行层：`scripts/check_iac_exposure.py` 自研离线只读脚本；单元测试 `tests/test_check_iac_exposure.py` 在仓库夹具上实跑通过，**未在真实云账号实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
