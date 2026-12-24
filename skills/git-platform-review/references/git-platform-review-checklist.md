# Git 托管平台组织治理安全评审检查表

按第 1–7 节顺序评审。每条检查项都要记录：结论（通过 / 缺口 / `UNVERIFIED`）、证据来源
（导出文件、字段路径、平台只读页面）与验证时间（UTC）。`SCM-*` 编号只用于引用，本表与
脚本规则（`SCM-*` 规则 id）不是一一对应关系。

## 1. 范围与组织清单

- [ ] `SCM-1` 记录平台 / 版本（GitHub Enterprise Cloud / Server、GitLab.com / 自建、Bitbucket、Gitea / Forgejo）与授权范围。
- [ ] `SCM-2` 列出组织、企业实例、环境、仓库规模、成员组成与外部协作者规模。
- [ ] `SCM-3` 记录每份导出源（组织设置、规则集、成员 / 令牌导出、Actions 策略、审计日志）的哈希与导出时间（UTC）。
- [ ] `SCM-4` 标注测试组织、遗留组织、已停用但仍在线的组织与未登记的组织。
- [ ] `SCM-5` 未导出的组织 / 仓库 / 规则 / 应用单列 `UNVERIFIED`，不因未导出而视为通过。

## 2. 身份与组织边界

- [ ] `SCM-6` 组织强制 SSO / SAML；成员通过企业 IdP 登录。
- [ ] `SCM-7` SCIM 自动开通 / 停用启用；离职账号及时收敛。
- [ ] `SCM-8` 组织成员强制 2FA / MFA；不保留仅口令登录。
- [ ] `SCM-9` 默认仓库权限为只读（read）；不授予 write / maintain / admin。
- [ ] `SCM-10` 外部协作者受限并定期复核；数量与范围合理。
- [ ] `SCM-11` 仓库创建受限；公开仓库创建受限并需审批。
- [ ] `SCM-12` 私有仓库 fork 受控；不在默认情况下放开 fork。
- [ ] `SCM-13` 仓库删除仅限 owner / 明确审批流程。
- [ ] `SCM-14` IP allow list 按风险启用；管理访问来源受限。
- [ ] `SCM-15` 组织域名已验证；未验证域名不能加入组织。
- [ ] `SCM-16` 组织 owner 数量合理（≥ 2 且不泛滥）；无休眠管理员。
- [ ] `SCM-17` 机器 / 自动化 / bot 账号有负责人、最小权限与轮换计划。

## 3. 代码与发布保护

- [ ] `SCM-18` 默认分支受保护；直接 push 被禁止。
- [ ] `SCM-19` 分支保护 / 规则集启用并覆盖关键分支。
- [ ] `SCM-20` 合并至少需要 2 个审批；新提交使旧审批失效。
- [ ] `SCM-21` Code Owner 审批对敏感路径必需。
- [ ] `SCM-22` 签名提交要求已启用（或等价来源验证）。
- [ ] `SCM-23` 禁止 force push 与删除受保护分支。
- [ ] `SCM-24` 合并前必须有状态检查 / 必需工作流通过。
- [ ] `SCM-25` 审查对话解决与线性历史要求按组织策略启用。
- [ ] `SCM-26` 管理员不能绕过保护；规则集 bypass 仅限紧急 owner 并留痕。
- [ ] `SCM-27` Tag / release 保护启用；发布不可任意移动或删除。
- [ ] `SCM-28` 部署环境保护启用；管理员绕过受限并需审批。

## 4. 令牌、密钥与应用

- [ ] `SCM-29` deploy key 仅限单仓库且只读；不在多个仓库复用。
- [ ] `SCM-30` PAT 使用 fine-grained；不允许 classic PAT 长期存在。
- [ ] `SCM-31` PAT 必须设置到期日；无到期令牌清零。
- [ ] `SCM-32` PAT 权限最小化；不存在 admin / repo / org 等宽泛 scope。
- [ ] `SCM-33` SSH key / deploy key 定期评审；离职与项目结束时移除。
- [ ] `SCM-34` OAuth App 访问经评审并限制组织范围。
- [ ] `SCM-35` GitHub Apps / 第三方集成经评审；权限与仓库范围最小化。
- [ ] `SCM-36` 集成 / bot token 只授予必要 scope；不共享长期 token。
- [ ] `SCM-37` SSO 会话时长 ≤ 24 小时（或符合组织基线）。

## 5. CI / Actions 供应链

- [ ] `SCM-38` Actions 仅允许组织白名单；不禁用所有策略而放任任意 Action。
- [ ] `SCM-39` 默认 CI token 为只读；写权限按 job 显式授予。
- [ ] `SCM-40` fork PR 工作流需审批；不自动向 fork 暴露 secret / 写 token。
- [ ] `SCM-41` 自托管 Runner 临时 / JIT；不持久保留凭据与工作区。
- [ ] `SCM-42` 自托管 Runner 不接公开仓库；不接收不受信 PR。
- [ ] `SCM-43` Runner 组按仓库最小授权；不对全部仓库开放。
- [ ] `SCM-44` 第三方 Action 固定完整 commit SHA；不使用浮动 tag。
- [ ] `SCM-45` CI artifact / log 保留期 ≤ 90 天（或符合数据最小化）。

## 6. 集成、检测与审计

- [ ] `SCM-46` Webhook 启用 secret / HMAC；校验 TLS 证书；只订阅必要事件。
- [ ] `SCM-47` OAuth App 组织访问受限；不经组织范围无条件批准。
- [ ] `SCM-48` secret scanning 与 push protection、code scanning、Dependabot alerts 启用。
- [ ] `SCM-49` 审计日志外发到 SIEM / 只追加存储；保留 ≥ 90 天。
- [ ] `SCM-50` 异常 / 密钥泄露 / 管理员变更告警启用，输出候选交 `vuln-triage` / `pentest-report`。
