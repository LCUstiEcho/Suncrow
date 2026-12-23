# Active Directory / 混合身份检查表

用法：按 `SKILL.md` 第 2–5 步逐项填写。ID `ID-AD-*` 为本仓库自编编号；对象名以实际目录为准。
结论写：`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `不适用`。全程只读。

## 1. 特权身份与恢复角色

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| ID-AD-1 | 内置特权组 | Domain Admins、Enterprise Admins、Schema Admins、Administrators、Account Operators、Backup Operators、Server Operators、Print Operators、DnsAdmins 等成员（含嵌套） | 人员过多、日常账号入组、服务账号入高权限组 |
| ID-AD-2 | AdminSDHolder 与 adminCount | 受保护对象的 ACL、`adminCount=1` 残留 | 曾被提权的普通账号仍在受保护范围 |
| ID-AD-3 | krbtgt 与恢复角色 | `krbtgt` 口令年龄、轮换记录；目录恢复所需的角色分配 | 长期未轮换；恢复角色被日常使用 |
| ID-AD-4 | 服务账号 | gMSA / 带口令账号、所在组、可交互登录、口令年龄、SPN 承载的业务 | 高权限服务账号使用长期口令 |
| ID-AD-5 | 临时与应急账号 | 应急 / 共享管理员账号、口令保管方式、启用状态 | 长期启用的共享管理员；口令写在共享文档 |

## 2. 委派与 ACL

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| ID-AD-6 | 高价值对象 ACE | 域、OU、AdminSDHolder、特权组、域控对象上的 `GenericAll`、`GenericWrite`、`WriteDacl`、`WriteOwner`、`ForceChangePassword`、复制权限 | 普通用户组 / 服务账号拥有写权限 |
| ID-AD-7 | 组管理与成员写入 | 谁可以修改特权组成员（组 ACL 与 `managedBy`） | 普通用户可自助加组 |
| ID-AD-8 | OU 委派 | 委派是否只给最小对象与权限 | 某部门管理员可改写整个 OU 对象的 ACL |
| ID-AD-9 | 组策略权限 | 谁能链接 / 编辑 GPO、是否可写 SYSVOL 脚本 | 普通账号可编辑影响域控的 GPO |
| ID-AD-10 | 复制权限 | `Replicating Directory Changes` 系列权限的持有者 | 非域控账号拥有复制权限 |
| ID-AD-11 | 信任关系 | 方向、SID 过滤是否启用、选择性认证、信任账号口令轮换 | 双向信任未开 SID 过滤；信任账号口令长期未换 |
| ID-AD-12 | SID History / 外来主体 | 成员来自其他域或林的主体 | 外来高权限主体无来源说明 |

## 3. 认证协议与 Kerberos 配置

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| ID-AD-13 | Kerberos 委派 | 账户 / 计算机的委派类型：无约束、约束、基于资源；是否勾选「账户敏感且不可委派」 | 特权服务账号允许无约束委派 |
| ID-AD-14 | 加密类型 | 账户的 `msDS-SupportedEncryptionTypes`、是否仍启用 DES / RC4 | 特权账户允许弱加密 |
| ID-AD-15 | 旧协议与兼容 | NTLM / LM 策略、匿名 LDAP 绑定、通道绑定与 LDAP 签名要求 | 全域允许匿名绑定或明文 LDAP |
| ID-AD-16 | 口令策略 | 域策略、细粒度口令策略、管理员口令、LAPS 部署 | 本地管理员共用口令、无 LAPS |
| ID-AD-17 | 特权登录限制 | Protected Users、管理员专用工作站、拒绝跨层登录（GPO 用户权限） | 域管在日常终端登录 |
| ID-AD-18 | 影子凭据与授权属性 | 证书服务授予的凭据可替代口令的配置（如「AltSecurityIdentities」使用） | 证书到账号映射过宽 |

## 4. 证书服务（AD CS）

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| ID-AD-19 | 模板注册权限 | 模板的 `Enroll` 权限、`Enroll` and `Autoenroll`、是否需审批 | 普通用户可注册客户端身份验证 / 智能卡登录模板 |
| ID-AD-20 | 模板可编辑性 | 低权限主体对模板对象的 `WriteDacl` / `WriteOwner` / `GenericWrite` | 低权限可改模板配置 |
| ID-AD-21 | 模板安全设置 | `ENROLLEE_SUPPLIES_SUBJECT`、`No Security Extension`、用途列表 | 允许请求者自选主体且无安全扩展 |
| ID-AD-22 | CA 与 Web 注册 | CA 管理权限、HTTP 注册接口暴露、NDES / ESC 类扩展的审批与权限 | Web 注册对公网或用户区开放 |

## 5. 混合身份（Entra ID 同步）

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| ID-AD-23 | 同步范围 | 同步的 OU / 对象过滤、是否同步特权对象 | 整个域同步，含高权限对象 |
| ID-AD-24 | 同步帐号 | Entra Connect 服务账号权限与所在服务器 | 同步账号对目录有过高写权限 |
| ID-AD-25 | 混合认证 | 口令哈希同步 / 传递认证 / 联邦的选择与配置 | 直通认证代理暴露、联邦证书轮换缺失 |
| ID-AD-26 | 云侧特权角色 | Entra 目录角色成员、PIM 是否为永久激活 | 永久分配 Global Administrator |
| ID-AD-27 | 紧急访问账号 | break-glass 账号数量、保管、告警 | 无 break-glass 或口令长期不换 |

## 6. 发现模板

```markdown
### AD-001 普通用户组对某 OU 拥有 WriteDacl

- 状态：已确认（证据: [E1]）——ACL 导出显示 `GenericWrite` / `WriteDacl`
- 前提：需要该组内任一账号；无需交互
- 配置后果：可改写该 OU 下对象权限，进而影响其中的服务账号（多步影响标为 假设（待验证））
- 修复：移除该组 ACE，改为仅授予属性级写权限
- 复核：重新导出 ACL 确认 ACE 已移除
```

提醒：配置可写不等于已完成利用。把「直接配置确认」与「需要额外条件的多步路径」分开写。
