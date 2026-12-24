---
name: privileged-access-review
description: >
  Read-only, evidence-first review of privileged access management (PAM) posture from local
  exports: vaulting coverage for admin, root, service, vendor and break-glass accounts,
  credential checkout, approval and dual approval, MFA on checkout, automatic password rotation
  and reconciliation, just-in-time / zero-standing privilege, credential injection, session
  recording and command auditing, tamper-proof retention, privileged access workstations and
  tiering, local administrator password solutions, SSH key and certificate access, vault
  hardening (HSM, encryption, seal keys, backup, HA, TLS, admin plane), PAM RBAC and separation
  of duties, recertification, orphaned accounts and long-lived API tokens. Use for authorized
  reviews of CyberArk, BeyondTrust, Delinea, HashiCorp Vault, Teleport, Entra PIM or similar.
  Parses local exports only; never authenticates, checks out credentials, opens sessions or
  changes policy.
---

# 特权访问管理安全姿态评审（PAM posture review）

对自有或已获书面授权的 PAM 体系做一次**只读、证据优先**的姿态评审：从保管库配置导出、
账号与安全员清单、签出 / 审批 / 轮换策略、会话记录元数据、审计日志摘要与运维文档中，
核对特权账号是否被纳管、凭据如何保管与交付、权限是常驻还是按需、会话是否可追溯、以及
保管库自身是否被当作高价值目标加固。产出：特权账号清单、证据快照、账号类别 × 控制项
矩阵、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 CyberArk、BeyondTrust、Delinea、HashiCorp Vault、
Teleport、Azure PIM 或同类 PAM / 特权访问方案；脚本只解析本地 JSON / JSONL 导出，不连接
保管库、不认证、不签出凭据、不轮换口令、不打开会话、不修改任何策略。

## 与相邻 skill 的分工

- `identity-ad-review`：AD 对象、ACL、GPO、Kerberos 委派与域内提权路径；本 skill 只把
  "域管账号是否纳管、密码如何轮换、谁在什么条件下取得"当作 PAM 姿态项。
- `crypto-secrets-review`：通用密钥 / 凭据生命周期与密钥管理系统本身；本 skill 只看这些
  凭据在特权访问场景中的签出、审批、轮换、会话与审计闭环。
- `pki-ca-review`：CA 层级、证书模板与吊销；本 skill 只把"SSH / 管理员证书是否短生命周期
  或由 PAM 托管"作为访问路径项。
- `remote-desktop-review`：RDP / VNC / VDI 自身暴露与配置；本 skill 只看特权会话是否经由
  PAM 代理并记录。
- `vuln-triage` / `pentest-report`：姿态缺口交它们做可利用性研判与成报；本 skill 不写
  finding 状态，也不提供凭据窃取或提权操作步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 PAM 部署、账号与策略；记录产品 / 版本、环境、
  导出时间（UTC）与证据来源。测试 / 预发 PAM 的结论不外推到生产。
- **只读离线**：只读取配置导出、账号与安全员清单、策略导出、会话记录元数据、审计摘要与
  运维文档。
- **不主动操作**：不连接保管库或其 API、不认证、不签出 / 归还凭据、不触发轮换、不启停
  会话、不探测默认口令、不尝试绕过审批或 MFA。
- **不执行写操作**：不改策略、不建账号、不删会话记录、不改保留期、不改轮换计划；修复
  建议交授权方实施。
- **最小化敏感数据**：导出与报告不写口令、私钥、token、会话录像原文、真实账号口令哈希或
  用户 PII；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能被组策略、作用域或继承覆盖；未导出的保管库、账号类别或
  策略按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具利用细节**：finding 写控制缺口、证据与根因修复，不写凭据窃取、票证伪造、
  会话劫持或绕过审批的步骤。

## Workflow

1. **范围与特权账号清单**
   - 列出 PAM 覆盖的账号类别（域管、本地管理员、root、服务 / 应用、云 / SaaS 管理、
     网络设备、数据库、应急）与数量；对照资产和人员清单找出未纳管特权账号。
   - 记录导出源（保管库配置、账号清单、策略导出、会话元数据、审计摘要）、哈希与导出
     时间（UTC）；未覆盖部分单列 `UNVERIFIED`。

2. **保管库与凭据保护**
   - 保管库受 HSM 保护、静态加密、备份加密离线并演练恢复；封存 / 解封与恢复密钥受控。
   - 管理面不暴露公网、强制 MFA 与 TLS、审计开启并外发；高可用切换不降低认证强度。

3. **签出、审批、轮换与 JIT**
   - 签出需审批（高风险双人）与 MFA，窗口有限并自动收回；口令自动轮换、失败对账、
     共享账号签出后轮换；默认非常驻，JIT 按需、限时、到期回收；凭据代理注入而非明文展示。

4. **会话记录与审计**
   - 特权会话覆盖 RDP / SSH / 数据库 / Web 控制台并记录命令级审计；记录防篡改、有复核、
     敏感命令可告警；保留期与远端外发满足要求。

5. **特权访问路径与分层**
   - tier-0 管理仅限 PAW；管理员凭据提供程序受保护；PAW 不用于上网 / 邮件；本地管理员
     口令每机唯一（LAPS 类）；SSH 使用短生命周期证书或由 PAM 托管；避免生产服务器交互式
     管理员登录。

6. **治理、第三方与应急**
   - PAM 管理员职责分离且角色最小化；第三方访问审批、限时、代理并录屏；孤儿账号清理、
     定期复证、脚本无内嵌凭据、API token 短生命周期；应急（break-glass）账号受控并演练。

7. **输出与交接**
   - 生成账号类别 × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交
     `vuln-triage` / `pentest-report`，修复后按回归矩阵复核。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、策略别名或账号类别（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把产品默认值
  或未生效的策略草稿当成已配置的控制。
- 缺失关键字段时脚本输出 `PAM-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、账号数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/privileged-access-review/scripts/check_pam_posture.py --input ./exports/pam.json
python skills/privileged-access-review/scripts/check_pam_posture.py --input ./exports --json --fail-on high
python skills/privileged-access-review/scripts/check_pam_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 66 条姿态规则 + 1 条完整度提示（`PAM-INCOMPLETE-POSTURE`）：版本 EOL / 补丁、
  保管库 HSM / 加密 / 备份 / 封存 / HA / 管理面 / MFA / TLS / 审计 / 外发，账号纳管覆盖
  （未纳管、服务账号、root / 域管 / 云 / SaaS、LAPS、SSH 密钥、应急、供应商），签出与
  审批 / MFA / 窗口 / 轮换 / JIT / 凭据注入，会话记录 / 命令审计 / 防篡改 / 分渠道 / 保留 /
  告警，PAW / 凭据提供程序 / 本地管理员共享 / SSH CA / 交互式登录，PAM 管理员分离与最小化 /
  第三方 / 孤儿账号 / 复证 / 脚本内嵌凭据 / API token / 审计保留期。
- 输入结构见脚本 docstring；缺失核心字段按 `PAM-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合 PAM 实际策略作用域、账号归属与生效值人工确认；单元
  测试 `tests/test_check_pam_posture.py` 在仓库夹具上离线实跑通过，**未在真实 PAM 部署上
  实跑**。

## References

- [`references/privileged-access-review-checklist.md`](references/privileged-access-review-checklist.md)
  — `PAM-1..PAM-52`：范围与账号清单、保管库与凭据保护、签出 / 审批 / 轮换 / JIT、会话记录
  与审计、特权访问路径与分层、治理与第三方、应急与输出。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-53 Rev. 5（AC-2、AC-6、IA-5、AU-12 等控制）: <https://csrc.nist.gov/pubs/sp/800/53/r5/upd1/final>
- NIST SP 800-63B（数字身份指南：认证与生命周期管理）: <https://www.nist.gov/itl/special-publication-800-63>
- Microsoft 特权访问工作站与分层访问模型: <https://learn.microsoft.com/security/privileged-access-workstations/privileged-access-access-model>
- HashiCorp Vault 文档: <https://developer.hashicorp.com/vault/docs>
- CIS Controls（受控使用管理员权限、访问控制管理）: <https://www.cisecurity.org/controls>

## 维护信息

- 可执行层：`scripts/check_pam_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_pam_posture.py` 在仓库夹具上离线实跑通过，**未在真实 PAM 部署上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`identity-ad-review` 侧重 AD 对象与 ACL、
  `crypto-secrets-review` 侧重密钥本身，特权账号纳管、签出审批、轮换、JIT、会话记录与
  PAW 分层缺少专门落点）；概念对照 NIST SP 800-53 / 800-63B、Microsoft PAW 文档与
  HashiCorp Vault 官方文档。未复制任何上游正文、payload 或脚本。
