---
name: identity-sso-review
description: >
  Review of single sign-on and federation design across an organisation's identity provider and relying
  applications: OIDC and OAuth 2.0 client types, redirect URI and PKCE handling, SAML signing and
  assertion validation, claim mapping, audience and tenant restrictions, MFA and conditional-access
  policies, session and refresh-token lifetime, SCIM provisioning, consent and app-registration
  governance. Use when auditing SSO integrations, IdP policies or app registrations. Not for JWT
  signature implementation details (use crypto-jwt-review) and not for AD tiering (use identity-ad-review).
---

# SSO / IdP / 应用联邦评审

对企业的身份提供方（Entra ID、Okta、Keycloak、Auth0、ADFS 等）与其接入应用之间的联邦登录做「策略是否到位、应用注册是否可被滥用、会话与生命周期是否闭环」的评审。
产出：接入应用清单与注册配置问题、登录与 MFA / 条件访问策略缺口、会话与下线风险、修复建议。本 skill 与 Suncrow 无关；只做配置与流程评审，不提供令牌伪造或绕过脚本。

## 与相邻 skill 的分工

- `crypto-jwt-review`：令牌与签名的实现细节（算法、密钥、声明校验）；本 skill 评审 IdP 与应用**配置层**的联邦设计。
- `identity-ad-review`：本地 AD 的组、ACL、委派与证书服务；本 skill 覆盖云 IdP 的登录策略、应用注册与联邦协议。
- `web-authz-review` / `api-security`：应用自身会话与授权逻辑的实测；本 skill 从 IdP 侧配置给出应满足的要求与发现。
- `cloud-iam-review`：云资源权限；IdP 中的云角色分配与 PIM 只作为交叉项。

## 授权与安全边界

- **需要**：IdP 管理只读权限或导出的策略 / 应用注册清单、纳入评审的应用列表、时间窗与联系人。
- 只读：导出的应用注册、条件访问 / 登录策略、MFA 方法策略、令牌生命周期策略、SCIM / 预配配置、审计日志。
- 不做真实的登录绕过或令牌重放实验；需要验证时只在授权测试租户 / 测试应用中做，用测试账号与无害目标。
- 报告不包含客户端密钥、证书私钥、用户个人数据；应用 id、租户 id 可脱敏保留结构。

## Workflow

1. **范围与资产清单**（检查项见 [`references/sso-review-checklist.md`](references/sso-review-checklist.md)）
   - 列 IdP 实例与租户、纳入评审的应用（SAML / OIDC / 其他）、用户群（员工、合作伙伴、客户）、是否多租户。
   - 记录预配方式（SCIM / JIT）、是否使用混合身份、是否有 B2B / B2C。

2. **登录与 MFA 策略**
   - MFA 覆盖：所有用户、管理员、高风险应用是否强制；MFA 方法强度与可被绕过的备用方式（短信、语音、第三方邮箱）。
   - 条件访问 / 登录策略：是否有基于设备、位置、风险、应用的控制；是否有排除项过宽（例外组包含全部员工、临时豁免未设到期）。
   - 旧式认证协议是否禁用（基础认证、POP / IMAP、SMTP AUTH 等）；是否允许不合规设备访问。
   - 紧急访问账号（break-glass）是否排除在锁死风险之外、是否受监控。

3. **应用注册与 OAuth 客户端**
   - 客户端类型：是否为公共客户端（单页 / 原生应用）并启用 PKCE；机密客户端密钥有效期与保管。
   - 重定向 URI：精确匹配、禁止通配符 / 通配子域、禁止 `http://`（非本地）与任意 `localhost` 端口。
   - 授权类型：是否仍启用隐式授权；刷新令牌有效期与滑动窗口；是否允许跨源获取令牌（CORS）。
   - 权限与同意：委托权限 vs 应用权限（高权限应用角色）、管理员同意是否被普通用户绕过、用户自助同意是否受限、应用所有权与凭据管理者。
   - 多租户应用：允许的租户列表、租户限制（tenant restrictions）、发布者验证。

4. **SAML 集成**
   - 签名证书与算法（是否仍用 SHA-1）、是否要求签名断言 / 响应、是否加密断言。
   - 断言校验要求：签发者、受众（Audience）、Recipient、NotOnOrAfter、InResponseTo / 重放防护。
   - NameID 与属性映射：是否使用不可变标识、是否用邮箱做唯一标识、角色 / 组声明是否可被用户侧改写。
   - 单点登出（SLO）是否配置；IdP 发起的登录是否进一步收紧。

5. **会话、令牌与预配生命周期**
   - 访问 / 刷新 / 会话令牌有效期、持久浏览器会话、设备注册与令牌保护（若可用）。
   - 密码重置 / 离职 / 权限变更后的会话与刷新令牌撤销。
   - SCIM 预配：属性映射、停用（而非仅删除）是否及时、与 HR / 目录的源系统一致性、孤立账号检测。
   - 访问评审与特权角色激活（PIM 等）是否启用；应用和角色是否定期复核。

6. **判定与建议**
   - 每条发现写：配置证据、前置条件（需不需要用户交互 / 已知账号 / 哪个租户）、影响、修复（策略项或应用注册字段）、复核方式。
   - 建议：统一 MFA 与条件访问基线、清理过宽排除项、收紧重定向 URI 与权限同意、缩短刷新令牌、开启审计与告警、定期复核应用注册与证书到期。

## Evidence and Uncertainty

- 证据引用：策略 / 应用注册导出字段、条件访问策略名与条件、权限清单、证书到期信息、审计日志（若只读可见）、导出时间。
- 区分 `已确认（证据: …）`（导出的配置）与 `假设（待验证）`（如「若攻击者拥有某应用权限则可……」）；无法查看写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不要仅凭「应用用了 OAuth」就判定安全或危险；以具体客户端类型、重定向 URI、权限与策略为准。
- 不编造租户 id、应用 id、权限名或审计记录。

## Verification

- [ ] IdP、租户、应用清单与预配方式已记录；操作全程只读。
- [ ] MFA、条件访问 / 登录策略、旧式协议、紧急访问账号均有结论。
- [ ] 应用注册（客户端类型、重定向 URI、授权类型、权限与同意、多租户）逐项检查。
- [ ] SAML 签名 / 断言校验 / 属性映射、会话与刷新令牌生命周期、SCIM 预配均已检查或标 `不适用`。
- [ ] 每条发现区分配置确认与需测试验证的推断，并给出修复与复核方式。
- [ ] 报告不含客户端密钥、证书私钥或个人数据。

## 可执行检查（离线脚本）

[`scripts/check_idp_metadata.py`](scripts/check_idp_metadata.py) 是本 skill 自带的只读、离线检查脚本：解析本地 SAML metadata XML / OIDC discovery JSON / OAuth 客户端导出，不访问 IdP、不验证签名、不修改输入。

```bash
python skills/identity-sso-review/scripts/check_idp_metadata.py --input metadata.xml
python skills/identity-sso-review/scripts/check_idp_metadata.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- OAuth/OIDC 字段兼容单字符串与数组；`code_challenge_methods_supported: "S256"` 不会误报，`response_types: ["code token"]` 等空格分隔组合会按 token 组件识别隐式流。
- 输出只是**启发式候选**，必须结合实际 IdP / SP 配置人工确认；单元测试 `tests/test_check_idp_metadata.py` 在仓库夹具上离线实跑通过，**未在真实 IdP 实跑**。

## References

- [`references/sso-review-checklist.md`](references/sso-review-checklist.md) — 登录与 MFA 策略、OAuth 客户端、SAML、会话 / 预配 / 治理的逐项检查表与发现模板。

外部参考（概念映射，以官方最新版本为准）：

- OAuth 2.0 Security Best Current Practice — <https://datatracker.ietf.org/doc/html/rfc9700>
- OpenID Connect Core — <https://openid.net/specs/openid-connect-core-1_0.html>
- OASIS SAML 2.0 — <https://docs.oasis-open.org/security/saml/v2.0/saml-core-2.0-os.pdf>
- Microsoft Entra conditional access — <https://learn.microsoft.com/entra/identity/conditional-access/overview>
- NIST SP 800-63B Digital Identity Guidelines — <https://pages.nist.gov/800-63-4/sp800-63b.html>

## 维护信息

- 可执行层：`scripts/check_idp_metadata.py` 自研离线只读脚本；单元测试 `tests/test_check_idp_metadata.py` 在仓库夹具上实跑通过，**未在真实 IdP 实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部标准只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
