---
name: identity-ad-review
description: >
  Authorised review of Active Directory and hybrid Microsoft Entra ID identity deployments: tiering and
  privileged groups, ACL-based delegation on directory objects, GPO and logon-script exposure, Kerberos
  delegation and certificate-services templates, forest and domain trusts, service accounts, AdminSDHolder
  and directory recovery roles. Works from directory exports, GPO reports, or scoped read-only queries. Use
  for AD privilege-path and hardening reviews. Not for cloud provider IAM (use cloud-iam-review) and not
  for SAML / OIDC application federation (use identity-sso-review).
---

# Active Directory / 混合身份评审

对 Active Directory（以及与之同步的 Entra ID 混合身份）做「谁实际拥有最高权限、哪些配置会放大权限、边界是否可信」的授权评审。
产出：特权身份与路径清单、目录配置风险、分级管理（tiering）与加固建议、复核方式。本 skill 与 Suncrow 无关；只做配置与授权关系评审，不执行凭据窃取或提权工具。

## 与相邻 skill 的分工

- `identity-sso-review`：应用侧的 OIDC / SAML 联邦与 IdP 登录策略（条件访问、MFA、会话）；本 skill 看目录对象、组、ACL、委派、信任与证书服务。
- `cloud-iam-review`：云平台原生 IAM；混合同步到云的账号映射可作为交叉项，本 skill 只覆盖目录侧。
- `network-internal-review`：网段到域控端口的可达性；本 skill 假设网络边界已评估，聚焦目录内部权限关系。
- `crypto-secrets-review`：密钥与长期凭据的存储与轮换；目录中的服务账号凭据、证书模板以本 skill 为主。

## 授权与安全边界

- **需要**：域 / 林范围、只读查询账号或导出的目录数据（组、ACL、GPO 报告、委派配置、证书模板、信任关系）、时间窗与联系人。
- 只做**只读查询**：LDAP / 目录导出、只读管理工具查询、组策略报告导出；不修改任何对象、ACL、GPO 或证书模板。
- **不执行**凭据提取、票据攻击、口令喷洒或利用脚本；发现「配置上存在可利用路径」时以配置证据与影响的静态分析表述，需要动态确认时只在授权隔离实验室进行并另行批准。
- 目录导出包含大量个人数据：报告只保留与评审相关的账号 / 组名与脱敏标识，不复制完整导出。

## Workflow

1. **范围与基线**
   - 记录林 / 域 / 域控清单、功能级别、是否与 Entra ID 混合（同步方式）、评审范围与只读账号。
   - 确认目录导出时间，避免用过期数据下结论。

2. **特权身份盘点**（清单见 [`references/ad-review-checklist.md`](references/ad-review-checklist.md)）
   - 内置特权组及嵌套成员：Domain Admins、Enterprise Admins、Schema Admins、Administrators、Account / Backup / Server / Print Operators、DnsAdmins、Group Policy Creator Owners 等。
   - `AdminSDHolder` 保护对象、`adminCount` 残留、受保护的组是否被意外放入普通账号。
   - `krbtgt` 轮换记录、目录恢复角色；是否有跨林信任的 SID History / 外来主体。
   - 服务账号：类型（是否 gMSA）、所在组、是否可交互登录、口令是否长期未换。

3. **委派与 ACL 路径**
   - 对高价值对象（域、OU、AdminSDHolder、组、域控对象）的 ACE：`GenericAll`、`GenericWrite`、`WriteDacl`、`WriteOwner`、`ForceChangePassword`、复制权限等。
   - 组策略：谁能链接 / 编辑 GPO，GPO 是否影响域控与特权组，启动 / 登录脚本来源与写权限。
   - Kerberos 委派配置（无约束 / 约束 / 基于资源）、账户是否勾选「敏感账户不可委派」、是否使用 DES / RC4 等旧加密类型。
   - 证书服务（AD CS）：模板的注册者与编辑者权限、`ENROLLY` / 客户端身份验证模板的滥用面、CA 权限与 Web 注册接口暴露。
   - 信任关系：方向、SID 过滤、选择性认证、信任账号口令轮换。

4. **认证卫生与分层**
   - 旧协议与兼容设置：NTLM / LM 遗留、匿名 LDAP 绑定、SMB 签名要求、LDAPS 强制。
   - 口令策略、禁用过期口令、LAPS、特权账号是否只在管理工作站登录（Protected Users、分组托管服务账号、分层模型）。
   - 闲置 / 过期 / 未使用的特权账号与未回收的临时提权。
   - 管理员登录限制：普通工作站用管理员账号登录、域管跨层登录。

5. **混合身份（Entra ID）侧**
   - 同步范围与过滤：哪些 OU / 对象同步到云、敏感属性是否同步、同步账号权限。
   - 混合认证方式（口令哈希同步 / 传递认证 / 联邦）的安全配置与切换；云侧特权角色与目录角色成员。
   - 云端紧急访问（break-glass）账号、条件访问的覆盖缺口交给 `identity-sso-review` 深入。

6. **判定、建议与复核**
   - 每条发现写：前提（需要哪个身份、是否需要有效域账号）、配置证据、可证明的权限后果、修复建议。
   - 建议：减少永久特权成员、按层划分管理账号、用 gMSA 替代带口令服务账号、清理过度 ACL、收紧 GPO 与证书模板、轮换 krbtgt、开启审计与变更告警。
   - 复核：修复后重新导出 ACL / 组成员 / 模板配置对比。

## Evidence and Uncertainty

- 证据引用：对象 DN / 名称、组成员列表、ACE 摘要（主体 + 权限 + 对象）、GPO 报告、模板设置、导出时间。
- 区分 `已确认（证据: …）`（配置原文）与 `假设（待验证）`（例如「若该账号可登录某主机则可进一步……」这种多步推断）；无法查询写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 配置上可写 ACL 不等于已证明可利用；把「需要到的条件」列出来，不夸大为已接管。
- 不编造 SID、DN、组成员、证书模板名或导出内容。

## Verification

- [ ] 范围、域控清单、导出时间与只读账号已记录；未做任何写操作或攻击性执行。
- [ ] 特权组及嵌套成员、AdminSDHolder、krbtgt、目录恢复角色有结论。
- [ ] 高价值对象 ACL、GPO 权限、Kerberos 委派、AD CS 模板、信任关系有结论或 `不适用`。
- [ ] 混合同步范围与混合认证方式已检查。
- [ ] 每条发现写明前提与证据，区分配置确认与多步推断。
- [ ] 报告脱敏，不含口令哈希、票据或完整目录导出。

## 可执行检查（离线脚本）

[`scripts/check_ad_export.py`](scripts/check_ad_export.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的 ACL / 特权组 / 委派 JSON，不连接 LDAP、不解析 SID、不修改目录。

```bash
python skills/identity-ad-review/scripts/check_ad_export.py --export ad-export.json
python skills/identity-ad-review/scripts/check_ad_export.py --export ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 导出 schema 见脚本 docstring；输出只是**启发式候选**，必须结合 `tier0_objects` 与继承关系人工确认；单元测试 `tests/test_check_ad_export.py` 在仓库夹具上离线实跑通过，**未在真实域实跑**。

## References

- [`references/ad-review-checklist.md`](references/ad-review-checklist.md) — 特权组、ACL、GPO、Kerberos 委派、AD CS、信任、认证卫生与混合身份的检查表与发现模板。

外部参考（概念映射，以官方最新版本为准）：

- Microsoft AD tiering and security best practices — <https://learn.microsoft.com/windows-server/identity/ad-ds/plan/security-best-practices/implementing-least-privilege-administrative-models>
- Microsoft AD DS security best practices — <https://learn.microsoft.com/windows-server/identity/ad-ds/plan/security-best-practices/best-practices-for-securing-active-directory>
- Microsoft Entra Connect sync — <https://learn.microsoft.com/entra/identity/hybrid/connect/whatisazureadbtsync>
- MITRE ATT&CK — <https://attack.mitre.org/>

## 维护信息

- 可执行层：`scripts/check_ad_export.py` 自研离线只读脚本；单元测试 `tests/test_check_ad_export.py` 在仓库夹具上实跑通过，**未在真实域实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；Microsoft 文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
