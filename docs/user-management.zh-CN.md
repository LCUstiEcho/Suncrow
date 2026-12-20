# Suncrow 用户管理功能设计方案（v1）

状态：已实施；2026-12-20 补充当前实现复核（见第 16 节），完成三角色口径校订（第 17 节）、多轮文档-代码核对（第 18、19 节）与最终核对（第 20 节），并按第 16 节清单完成实施（见第 21 节）
日期：2026-12-07  
范围：本地多用户、固定角色、服务端会话、用户管理界面、Microsoft Entra ID OIDC SSO
不包含：SAML / LDAP / SCIM、用户组、按公司数据隔离、个人访问令牌

### 当前实现状态（2026-12-20 复核）

- 实际角色为 `viewer`、`operator`、`admin` 三个固定角色；`viewer` 于 2026-12-11 由 `0086_users_viewer_role.sql` 增加，只读，不能执行任务、扫描、审批或修改配置。
- `/system/users` 已包含用户列表、创建/启用/禁用、角色调整、密码重置、会话撤销、账户变更审计和登录审计。
- 用户列表支持游标分页、搜索和角色/状态过滤；账户变更与登录审计支持服务端分页及筛选。
- 账户变更与登录审计支持按当前筛选导出 CSV：沿用列表筛选条件，单次最多 10,000 条，超出时截断并通过 `X-SUNCROW-Audit-Truncated` 标记；导出单元格会转义表格公式前缀。
- 可选审计保留期由 `SUNCROW_USER_AUDIT_RETENTION_DAYS` 控制：未设置或 `0` 关闭；设置为 1–36,500 天时在启动时及此后每日清理超过该天数的 `auth.*` / `user.*` 审计，不影响任务、代理等其他审计记录。
- `Suncrow` 保留为内置 break-glass 本地账号，不可删除、不可降级，最后一个启用实例不可禁用。
- Microsoft Entra ID OIDC SSO 已作为可选能力实施：单租户、Authorization Code + PKCE、`state`/`nonce`/JWKS 校验、管理员预创建并显式绑定 Microsoft `oid`；不做 JIT 自动开通、邮箱/UPN 自动关联或 Entra 组到角色同步。
- `/login` 在 SSO 启用时显示 Microsoft 登录入口；回调通过 60 秒单次换票进入前端，不把 JWT 放进回调 URL。登录审计记录 `method=oidc` 与 `provider=microsoft`。
- 聊天桥接的 Allow/Block 审批必须绑定启用中的 Suncrow 用户，并在点击时校验 `ApproveTask`；未绑定、关联用户已禁用或无审批权限的聊天身份会被拒绝，且不会消耗审批按钮。`/system/chat-bridge` 可查看、绑定和解绑聊天身份；任务审批与目标锁定会记录审批人的用户 ID、用户名和聊天来源。
- 所有 SSE 长连接在建立、心跳和发送事件前都会重新校验服务端会话、用户启用状态、当前角色权限和强制改密状态；角色降级、禁用或会话撤销后，下一次复检即关闭连接。
- 会话请求节流更新 `last_seen_at`（最多每 5 分钟一次），服务启动时及每小时清理一次已过期会话；用户详情支持撤销该用户的全部活动会话。
- 用户页统计、审计详情和登录页 reducer 已拆分为可单测模块；`npm run test:reducers` 覆盖用户统计、审计视图与登录表单状态转换。
- `rotate-secrets` 在重加密密钥的同一事务内撤销所有活动 `user_sessions`，不再递增旧版 `auth.password_version`。
- 登录除按 IP 限流外，还按规范化用户名做有界渐进退避；连续失败达到阈值后返回 `429` 与 `Retry-After`，成功登录会清除该账号的失败状态。
- 角色模型的现行口径是三角色，见 4.2、5.1、5.2；本文第 1、13、14 节等标注日期的原始决策记录仍保留当时“两角色”“v1 不提供 viewer”的表述，SSO 章节（第 15 节）也保留了尚未实施阶段的记录，均以本节及第 17–19 节校订结果为准。
- 2026-12-20 对当前实现再次复核，未发现阻断性 P0；剩余完善项、代码依据和验收标准见第 16 节。
- 2026-12-20 第 16 节清单已全部实施完毕：P1-1～P1-6、P2-1～P2-4、P2-8 已落地；P1-7 已决策为「双登录」并落地（见 21.5）；P2-5 的角色能力变化预览、P2-6 的 SSO 配置检测/绑定时间/测试登录入口、P2-7 的 `auth.setup` 审计与前端异步测试均已补齐（见 21.6）。实施明细见第 21 节。

## 方案摘要

- 复用已有的 `users` / `user_sessions` 存储，把登录从 settings 中的单账号迁移到 `users` 表。
- 当前实现保留三个固定角色：`viewer`、`operator`、`admin`，一个用户一个角色；`viewer` 只读，operator 可以处理任务/会话内审批和任务级授权，admin 保留公司/全局策略、系统配置和用户管理。
- JWT 只携带用户 ID 和会话 ID，`user_sessions` 是会话有效性的唯一权威；支持退出、单会话撤销、禁用即踢出。
- 路由权限继续走现有注册表，但从“已登录”升级为能力位，默认拒绝；未完成全部路由标注前不开放非管理员账号。
- 管理端提供 `/system/users`：创建/禁用用户、分配角色、重置密码、查看/撤销会话、认证审计；个人端提供 `/profile`。
- v1 是共享工作区：角色限制“能做什么”，不做“只能看哪个客户”的数据隔离；内置 `viewer` 只用于内部只读成员，如需对外部客户提供只读账号，必须先做公司作用域。
- 迁移现有 `Suncrow` 密码和管理员身份，升级后旧会话失效、重新登录一次；单操作员部署保持可用。
- 本地账号始终可用；Microsoft Entra ID SSO 作为可选扩展，已复用 `users.source`、`user_identities` 和服务端会话实现。

### 本次调整

- 角色最终保留 `viewer`、`operator`、`admin` 三个：`viewer` 只读，operator 负责执行和任务级审批，admin 负责全局策略、系统配置和用户管理；不再引入第四种 `approver` 或 `guest` 角色。
- 用户保持“一个用户一个角色”，当前实现不建 `role_bindings`。
- operator 获得任务/会话作用域内的审批与授权能力；公司作用域、全局规则/豁免、系统配置仍只给 admin。
- 明确“任务作用域”和“公司/全局作用域”的边界：任务内的目标锁定、任务 scope、任务拦截规则归 operator；跨任务或全局的授权变更归 admin。
- 明确聊天桥接审批必须绑定 Suncrow 用户并检查 `ApproveTask`，不能再让任意聊天用户直接点同意。
- 确认 operator 可以拥有任务级持久授权（目标 pin、任务 scope、任务规则），但公司/全局授权仍归 admin。
- Microsoft Entra ID SSO 已作为可选扩展接入：单租户、管理员预创建并显式绑定 `oid`，不做 JIT 自动开通。
- 迁移拆成 `0048` 纯增量迁移和 `0049` 认证切换迁移，避免 PR1 单独部署时破坏旧登录。
- 权限矩阵、API 示例、用户界面和测试用例同步为三角色、单角色模型（`viewer` 为后续补充，见 4.2）。

## 1. 背景与现状

以下为 2026-12-07 设计时的单账号现状（现已完成多用户与 SSO 改造，保留作背景记录）：

- 登录用户名固定为 `Suncrow`，密码哈希保存在 `settings.auth.password_hash`，见 `server/auth.go`。
- 所有 JWT 的 `sub` 都是 `Suncrow`，有效期 7 天；密码修改通过全局 `auth.password_version` 让旧令牌失效。
- 约 270 个 API 路由都只要求“已登录”，没有“谁能做什么”的区别。
- 前端 `web/src/lib/auth.ts` 直接从 JWT 解析用户名，并硬编码 `role: "operator"`。
- 侧边栏和页面不按权限隐藏；`reset-password.sh`、`rotate-secrets` 仍直接操作 settings 中的旧密码字段。

仓库已经完成了两项关键铺垫：

1. `db/migrations/0029_users.sql` 已创建 `users`、`user_identities`、`user_sessions`，并预置 `Suncrow` 为 break-glass 本地账号，但明确说明“暂时没有任何代码读取这些表”。
2. `server/routes.go` 已经有带权限记录的路由注册表，`server/perm` 目前只有 `Public` / `Authenticated` 两档，并带有“未标注权限默认拒绝”的测试约束。

因此本次方案不另起一套账号体系，而是在现有表、存储层和路由注册表上继续实现。

## 2. 目标与非目标

### 2.1 目标

- 支持多个本地账号，用户名大小写不敏感且唯一。
- 管理员可以创建、禁用、启用用户，分配角色，重置密码，查看和撤销会话。
- 登录改为“用户名 + 密码”，使用服务端会话支持单会话撤销、退出登录和禁用即踢出。
- 固定角色 + 路由级权限：viewer 只读，operator 负责执行、任务级审批与任务级授权，admin 负责公司/全局策略、系统配置和用户管理。
- 用户可查看自己的资料、角色和会话，修改密码，退出其他设备。
- 关键认证和用户生命周期操作写入现有 `audit_events`。
- 升级现有单账号部署时自动迁移旧密码，不锁死管理员；升级后只需重新登录一次。
- 保持单操作员安装可用：只有一个 `Suncrow` 管理员时，体验与现在基本一致。

### 2.2 非目标（v1 不做）

- SAML、LDAP/AD、SCIM 登录与自动开通；Microsoft Entra ID OIDC SSO 作为可选能力单独实现，不在本地账号路径中隐式启用。
- 用户组、角色继承、按公司/客户的数据隔离。
- 硬删除用户。v1 只禁用，保留审计、审批和历史归属。
- 邮件邀请、找回密码、邮件验证。管理员生成一次性临时密码，线下转交。
- 个人访问令牌（浏览器扩展、脚本）。
- 将 bearer token 迁移到 HttpOnly Cookie。该改造涉及 CSRF 和前后端传输重构，单独评估。
- 每个用户独立的任务工作区。v1 所有用户共享同一套任务、发现、资产和流量数据，角色只限制“能做什么”，不限制“能看到哪条数据”。

> 重要限制：`viewer` 只读成员已经提供（见 4.2），但仍在共享工作区内，能看到全部 `View` 路由返回的业务数据。如果只读用户要作为外部客户账号使用，必须先实现按公司作用域的数据隔离。

## 3. 关键设计决策

| 编号 | 决策 | 理由 |
| --- | --- | --- |
| D1 | `users` 表成为唯一账号来源，登录不再读取 `settings.auth.password_hash` | 避免同一密码存两份、修改后不一致 |
| D2 | `user_sessions` 是会话是否有效的唯一权威，JWT 只携带用户 ID 和会话 ID | 支持单会话撤销、禁用即踢出，不依赖全局密码版本 |
| D3 | 固定三角色 + 单角色字段，角色映射到能力集合 | viewer 只读；operator 覆盖查看、执行、任务级审批与任务级授权；admin 覆盖公司/全局策略、系统与用户。避免多角色绑定和审批人角色带来的复杂度 |
| D4 | 路由权限继续由注册表声明，默认拒绝；取消 `Authenticated` 兜底 | 新增路由不会因为“只要登录”而意外获得高权限 |
| D5 | v1 使用共享工作区，不做按用户或按公司的数据隔离 | 数据隔离是独立的大工程，混入用户管理会让权限语义不完整 |
| D6 | 禁用代替删除 | 审批、审计和历史记录必须保留用户归属 |
| D7 | 升级后所有旧 JWT 失效，强制重新登录一次 | 旧令牌没有 `jti`，无法映射到服务端会话 |
| D8 | 管理员创建/重置用户时生成一次性临时密码，并强制下次登录修改 | 管理员不长期掌握他人密码，也不引入邮件基础设施 |
| D9 | 路由权限全部映射完成前，不开放非管理员账号创建 | 避免出现“已有 operator，但部分路由仍是登录即可访问”的窗口 |
| D10 | Microsoft Entra ID SSO 作为可选扩展，用 OIDC Authorization Code + PKCE 接入；不做 JIT | 本地账号、会话、权限和 break-glass 稳定后再做身份联邦；显式绑定 `oid`，避免邮箱/UPN 自动关联带来接管风险 |

## 4. 角色与权限模型

### 4.1 能力定义

权限在服务端使用位集合；一个用户只有一个角色，角色映射到一个能力集合。位集合让“任务内审批”和“策略/授权变更”可以分开检查。

| 能力 | 含义 |
| --- | --- |
| `Self` | 当前用户自己的资料、密码、会话；所有已登录用户默认拥有 |
| `View` | 只读业务数据：任务、发现、资产、公司、流量摘要、统计、报告 |
| `Operate` | 创建/启动/暂停/控制任务，聊天，浏览器控制，扫描作业，流量重放，归档任务 |
| `ApproveTask` | 任务/会话作用域内的审批与授权：一次性 `ask`、目标门/目标锁定（写入该任务或会话的 active `target_pin`）、任务级 scope、任务级拦截规则；operator 和 admin 持有 |
| `ApprovePolicy` | 跨任务/全局的授权边界：公司 scope、全局 allow/block 规则、全局豁免、资产授权、聊天桥接/通知凭据、系统安全策略；只有 admin 持有 |
| `Workspace` | 读取任务工作区文件 |
| `SystemAdmin` | 系统配置、LLM/密钥、Agent、MCP、技能、工具、命令执行、日志、LLM 录制、工作区写入、基础设施节点 |
| `UserAdmin` | 用户、角色、认证审计 |
| `C2Operate` | 控制已接入的 C2 会话、监听器和载荷；与 `Operate` 分开，只有 admin 持有 |

### 4.2 固定角色

| 角色 | 能力 | 说明 |
| --- | --- | --- |
| `viewer` 只读成员 | `Self + View` | 只能查看业务只读面和自己的资料、会话；不能执行任务、聊天、控制浏览器、扫描、查看流量原文或工作区文件、审批、修改配置 |
| `operator` 操作员 | `View + Operate + Workspace + ApproveTask` | 能运行和操控任务、聊天、使用共享浏览器、重放流量，并处理任务/会话内审批与任务级授权；不能修改公司 scope、全局规则/豁免或系统配置 |
| `admin` 管理员 | 全部，含 `ApproveTask + ApprovePolicy + C2Operate` | 包含策略审批、公司作用域、系统配置、密钥、代码执行面、C2 操作、用户管理 |

补充规则：

- 一个用户只有一个角色；三个角色是层级关系 `viewer` ⊂ `operator` ⊂ `admin`，不需要多角色绑定。
- `viewer` 通过 `View` 能力读取业务只读数据，通过 `Self` 能力访问 `/api/auth/me`、改密和自己的会话；所有 `Operate`、`Workspace`、`ApproveTask`、`ApprovePolicy`、`SystemAdmin`、`UserAdmin`、`C2Operate` 路由都返回 403。
- `viewer` 与 operator/admin 同处共享工作区，能看到的是 `View` 路由公开的业务数据范围；如果数据不能给只读成员看，应通过公司作用域隔离解决，而不是靠隐藏菜单。
- `operator` 不持有 `C2Operate`，C2 会话控制、监听器和载荷操作只有 admin 可以执行。
- `operator` 可以批准当前任务/会话的单次 `ask`、目标锁定和目标门请求，让任务继续运行；这属于“操作确认”，不是双人复核。
- 目标批准会在该任务或会话写入 active `target_pin`，后续同一 `host:port` 不再询问；这是任务级持久授权，不是全局规则。
- `operator` 可以新增/删除当前任务的 scope、维护当前任务的拦截规则；不能新增/删除公司 scope、不能创建跨任务/全局 allow 规则、不能修改全局豁免或系统安全策略。
- `admin` 拥有全部能力，但仍建议在 UI 上明确显示其角色，避免“看不见的管理员”。
- `Suncrow` 是 break-glass 本地账号，必须保留 `admin` 角色；不能删除，不能在其是最后一个 break-glass 账号时禁用，也不能改成非 `admin` 角色。
- 任何时刻至少保留一个启用中的 `admin`，以及一个启用中的 break-glass 本地账号。
- 用户不能禁用自己；任何用户（含 admin）都不能通过管理接口修改自己的角色（409），最后一个管理员的交接必须由另一名管理员完成。
- 对“他人”的角色调整是开放的：任何 admin 都可以把其他用户提升为 `admin`，也可以把另一个非 break-glass 的 `admin` 降为 `operator` 或 `viewer`（提权/降权对称）。`Suncrow` 不能降级；最后一个启用 admin 不能降级。被降权者的会话不会被撤销，但下一次请求即按新角色裁决；其此前以 admin 身份做过的操作、创建的其他管理员、审批过的记录都不会回滚，只由 `user.role_change` 审计记录操作人、目标与前后角色。
- `tasks` 和 `conversations` 没有 owner 字段；共享工作区下任何 operator 都可以查看、控制、审批任何任务。按用户归属任务不是 v1 的能力。
- `viewer` 已经提供“只看不操作”的账号；真正的双人复核仍不在范围内，如合规要求再增加 `approver` 角色并恢复多角色绑定。

### 4.3 路由权限矩阵

下表是默认策略，落地时按路由族整体标注，再由路由注册表测试保证没有遗漏。

能力与角色的对应关系：`Self` 所有已登录角色都有；`View` 对 `viewer`、`operator`、`admin` 开放；`Operate`、`Workspace`、`ApproveTask` 只对 `operator`、`admin` 开放；`ApprovePolicy`、`SystemAdmin`、`UserAdmin`、`C2Operate` 只有 `admin` 持有。下表写“最低能力”时，`View` 行即 viewer 可访问的只读面，`Operate` 及更高能力的行 viewer 一律 403。

| 路由族 / 示例 | 最低能力 | 说明 |
| --- | --- | --- |
| `GET /api/tasks*`、`GET /api/exploration/*`、`GET /api/findings*`、`GET /api/assets*`、`GET /api/companies*`、`GET /api/stats`、`GET /api/report*` | `View` | 业务只读面 |
| `POST/PATCH/DELETE /api/exploration/findings*`、`POST/PATCH/DELETE /api/assets*` | `Operate` | 发现状态/复测、资产增删改属于执行面 |
| `GET /api/traffic*` 的摘要、列表 | `View` | 原始报文、响应体、重放另算 |
| `GET /api/skill-gaps`、`GET /api/task-categories`、`GET /api/task-templates` | `View` | 任务辅助数据只读 |
| `POST /api/tasks*`、`PATCH /api/tasks/{id}`、任务控制/目标/约束/提示词等普通写操作 | `Operate` | 运行和操控；审批类动作见下一行 |
| `POST/PATCH/DELETE /api/task-categories*`、`/api/task-templates*`、`POST /api/tasks/category/batch` | `Operate` | 任务分类和模板是执行辅助数据 |
| `POST /api/companies`、`DELETE /api/companies/{id}`、`POST /api/companies/reattribute` | `SystemAdmin` | 公司是客户/授权边界的载体，创建、删除和资产重归属不放给 operator |
| `POST /api/companies/{id}/scope` | `ApprovePolicy` | 公司 scope 会扩大跨任务授权，仅 admin |
| `GET/POST /api/companies/{id}/authorizations*`（含 `POST .../authorizations/{authorization_id}/revoke`） | `ApprovePolicy` | 公司授权记录的读取、创建、撤销都属于公司/全局授权边界，仅 admin |
| `POST/DELETE /api/tasks/{id}/scope*`、`/api/tasks/{id}/intercept-rules*` | `ApproveTask` | 任务级授权：只影响当前任务，operator 可以管理 |
| `GET /api/tasks/{id}/target-pins`、`POST /api/tasks/{id}/target-pins/{pid}/revoke`、会话同族接口 | `ApproveTask` | 目标 pin 是任务级持久授权；operator 可查看和撤销 |
| `/api/chat*`、`/api/conversations*`、`/api/side-questions*`、`/api/triggers*` | `Operate` | 聊天内容和会话可能包含敏感数据，只对 operator/admin 开放 |
| `/api/browser*` | `Operate` | 共享浏览器控制 |
| 流量原文、`/api/traffic/replay*` | `Operate` | 查看/重放原始流量 |
| `POST /api/traffic/ingest`、`POST /api/traffic/import/har`、`GET /api/traffic/export/har` | `Operate` | 采集、导入和导出属于执行面；批量删除见下一行 |
| `DELETE /api/traffic`、`DELETE /api/traffic/hosts` | `Operate` | 删除单条/单主机流量属于日常清理 |
| `DELETE /api/traffic/all` | `SystemAdmin` | 全局清空流量是破坏性操作 |
| 流量改写、篡改钩子、资产拦截规则管理（`/api/asset-intercept/rules*`） | `SystemAdmin` | 会放松流量/资产安全门 |
| `/api/intercept/pending*` 的列表、详情、单次 decide/batch、目标锁定审批、任务级目标门 | `ApproveTask` | operator/admin 可处理，让当前任务继续 |
| `/api/intercept/always-allow`、全局拦截规则 `/api/intercept/rules*`、`/api/intercept/tool-config`、`/api/intercept/judge`、全局豁免、公司 scope、资产授权 | `ApprovePolicy` | 会改变跨任务/全局授权边界，仅 admin |
| 审批历史、审批记录页面 | `ApproveTask` | 共享工作区下 operator 可查看全部任务审批，不只自己处理过的 |
| `/api/scan/jobs*`、`/api/scan/schedules*`、`/api/scan/workflows*` 的创建与控制 | `Operate` | 扫描执行面 |
| `GET /api/scan/jobs*`、`/api/scan/schedules*`、`/api/scan/workflows*` | `View` | 扫描结果和计划只读 |
| `GET /api/scan/nodes*` | `Operate` | 节点信息属于基础设施运行态 |
| 扫描节点注册令牌、节点维护/停用/下线、代理节点注册令牌 | `SystemAdmin` | 基础设施凭据 |
| `/api/proxy/*` 的节点/覆盖查看 | `Operate` | 代理基础设施只读 |
| `/api/proxy/*` 的节点变更、注册/轮换令牌、`/api/proxy/reachability/probe` | `SystemAdmin` | 代理基础设施写入和主动探测 |
| `/api/workspace/list`、`/api/workspace/read` | `Workspace` | 操作员可读任务文件 |
| `/api/workspace/write`、`/api/workspace/upload`、`/api/workspace/delete`、`/api/workspace/download` | `SystemAdmin` | 写入和批量导出属于高敏感操作 |
| `/api/llm*`、`/api/agents*`、`/api/mcp*`、`/api/skills*`、`/api/tools*`、`/api/settings*`、`/api/commands*`、`/api/logs*`、`/api/llm-records*` | `SystemAdmin` | 密钥、代码执行面、系统日志 |
| `/api/asset-sources/*`、`/api/sync/*`、`/api/notify/*`、`/api/chat-bridges/*` | `SystemAdmin` | 外部数据源、通知和桥接凭据 |
| `GET/POST/DELETE /api/tasks/{id}/credentials*` | `Operate` | 任务凭据是执行所需；共享工作区下 operator 能看到任务凭据，见 9.4 |
| `/api/task-archives*` 的列表/详情 | `View` | 归档只读 |
| 归档恢复、归档删除 | `SystemAdmin` | 恢复会写回文件 |
| `/api/admin/users*`（含 `identities`）、`/api/admin/audit*`、`/api/admin/auth-audit*` | `UserAdmin` | 用户、身份绑定和认证审计 |
| `/api/access/*` | 混合：`View` / `Operate` / `C2Operate` / `SystemAdmin` | 概览、会话、产物只读为 `View`；普通动作创建/取消为 `Operate`；C2 会话的附加/控制在处理器内额外要求 `C2Operate`（仅 admin），系统级 settings、emergency-stop、kill 为 `SystemAdmin` |
| `/api/auth/me`、`PATCH /api/auth/me`、`/api/auth/logout`、`/api/auth/change-password`、`/api/auth/sessions*` | `Self` | 所有已登录用户 |

以下现有路由也必须显式归类，PR3 不能因为当前是 `Authenticated` 就保留“登录即可”：

- `GET /api/audit`、`POST /api/gc`、`/api/visibility/*`、`/api/proxy-pool*`：`SystemAdmin`。
- `GET /api/target-gate/posture`：`View`；`GET/PUT /api/target-gate/exemptions*` 和豁免历史：`ApprovePolicy`。
- `/api/intercept/judge*`：`ApprovePolicy`。
- `/api/traffic/hooks*`、`/api/traffic/rewrite-rules*`、`/api/asset-intercept/rules*`：`SystemAdmin`。
- `GET /api/scan/templates*`、`GET /api/scan/engine-packs*`：`View`；对应写操作：`Operate`。
- `/api/scan/import*`、`GET /api/scan/artifacts/*/download`：`Operate`。
- `/api/llm/profiles*`、`/api/llm/*`、`/api/agents*`、`/api/tools*`、`/api/mcp*`、`/api/skills*`：`SystemAdmin`。

`POST /api/auth/change-password` 必须从当前的 `Public` 改为 `Self`；它仍然在处理器内校验旧密码，但不能再绕过路由权限层。

实施时有两个容易混淆的点：

1. **“打开任务查看”不等于“设为全局活动任务”**。当前 `POST /api/active` 会切换全局活动任务并可能恢复引擎，应归为 `Operate`。只读查看应使用 `GET /api/tasks/{id}` 或客户端本地选择，不应为了浏览调用 `POST /api/active`。
2. **活动任务和全局 LLM 配置在 v1 仍是共享状态**。操作员切换活动任务会影响其他用户看到的默认任务；管理员修改 LLM 配置对所有人生效。UI 需要明确标注“共享”，不要伪装成个人状态。

### 4.4 审批可用性与任务推进

三角色模型下，`viewer` 只读，不能审批也不能推进任务；`operator` 可以处理任务/会话内的审批和任务级授权，所以正常任务不会因为“没人能点同意”而卡死。边界是：

- 未命中 `ask`、目标门也未触发时，`operator` 直接推进任务。
- 命中 `ask` 或任务级目标门时，`operator` 可以批准/拒绝这一次请求，任务继续或改道。这属于操作确认，审批记录仍写入操作者。
- 目标请求批准后会写入 active `target_pin`：同一任务/会话的同一 `host:port` 后续不再询问。pin 可查看、可撤销，作用域仅限当前任务/会话，不是全局豁免。
- 任务级 scope 和任务级拦截规则也属于任务级授权：operator 可以新增/删除，让当前任务在 `SUNCROW_SANDBOX=required` 下继续出网；公司 scope 和全局规则仍归 admin。
- 阻塞仍有超时：目标门默认等待 300 秒；`ask` 规则按规则配置，常见默认是 600 秒。超时后按规则动作执行，通常是拒绝。
- 跨任务/全局的永久 `allow` 规则、公司 scope、全局豁免、资产授权属于 `ApprovePolicy`，只有 admin 能操作；`operator` 点击这些入口返回 403。
- 目标门对有 scope 的任务默认开启，无 scope 的任务默认关闭；关闭目标门不等于安全，沙箱和规则仍然生效。

这样设计的含义：

1. operator 对当前任务有“放行一次”和“任务级持久授权”的能力，任务能连续运行，不必等 admin 在线。
2. operator 不能把一次放行变成跨任务/全局规则，也不能扩大公司授权范围；这些仍由 admin 控制。
3. UI 要区分“本次允许”“当前任务始终允许”和“全局始终允许”：前两者 operator 可见，全局只给 admin；审批记录要显示作用域和是单次批准还是任务级/全局策略变更。
4. 如果合规要求双人复核，operator 的审批不能算独立复核，应再增加 `approver` 角色并恢复多角色绑定。v1 不默认承担这部分复杂度。

### 4.5 服务端执行方式

1. `server/perm/perm.go` 从 `uint8` 枚举扩展为位集合常量，新增 `Self`、`View`、`Operate`、`ApproveTask`、`ApprovePolicy`、`Workspace`、`SystemAdmin`、`UserAdmin`；后续 C2 能力拆分又增加了 `C2Operate`。
2. 新增 `server/principal.go`：
   - `Principal{UserID, Username, DisplayName, Role, Perms, SessionID, MustChangePassword}`。
   - 通过请求 context 传递，处理器不再重复解析 token。
3. `requireAuth` 改为：
   - 解析 JWT，要求 `sub`、`jti` 存在；
   - 读取服务端会话与用户：当前实现先 `GetSession(jti)`（按主键 `JOIN users` 只取 `disabled_at` 标记），要求会话未撤销、未过期、用户未禁用，且会话 `user_id` 与 `sub` 一致；再 `GetUserByID(sub)` 取最新的 `username`、`display_name`、`role`、`must_change_password`，按角色映射计算权限集合，注入 context（两次主键查询，不是一条 JOIN 取全部字段）；
   - 可选地节流更新 `last_seen_at`，最多每 5 分钟写一次。
4. `requirePerm` 只检查 context 中的权限集合；没有 principal 返回 401，权限不足返回 403。
5. 公开路径改为**精确白名单**：
   - `GET /api/auth/status`
   - `POST /api/auth/init`
   - `POST /api/auth/login`
   - `GET /api/health`、`GET /api/ready`
   - `/api/scan-node/v1/*`（沿用节点自己的鉴权）

   不能再按 `/api/auth/` 前缀整体放行，否则以后新增的 `/api/auth/*` 路由会绕过登录。需要增加测试：除精确白名单外，任何 `/api/auth/*` 路由都不得标记为 `Public`。

6. 角色不写进 JWT。JWT 中的角色会在降权后继续有效，破坏“角色修改立即生效”。每次请求按数据库 `users.role` 计算权限。
7. SSE 连接在建立时校验一次，并在心跳/重连检查中重新校验**服务端会话、用户状态和当前路由权限**，不能只验证 JWT 签名。需要覆盖全部长连接：
   - `GET /api/browser/stream`（20 秒 ping）
   - `GET /api/logs/stream`（20 秒 ping）
   - `GET /api/exploration/activity/stream`（20 秒 ping）
   - `GET /api/side-questions/{id}/events`（15 秒 heartbeat，250ms 轮询）

   建议抽一个 `streamPrincipal(r, tok, requiredPerm)` 辅助函数，心跳和每条事件发送前都调用；用户被禁用、会话被撤销或角色被降级后，下一次检查立即关闭流。现有浏览器/日志/活动/旁观问题流都只调用了 `sessionOK`，必须逐一替换。
8. 401 和 403 语义保持区分：
   - 401：会话无效、过期、被撤销或用户被禁用；前端清除本地 token 并跳转登录。
   - 403：会话有效但权限不足；前端保留会话，显示“没有权限”而不是退出登录。
   - 需要强制改密时返回 403 + `code: "password_change_required"`，前端跳转到改密页，不清除 token。现有 `writeErr` 只返回 `{error}`，需要新增 `writeErrCode` 或在错误体里增加 `code` 字段，并让 `apiFetch` 解析它。

9. 审批归属辅助函数 `s.approver(r)`（函数名保留）不再返回 JWT 的固定 subject，而是返回当前 `Principal.Username`；审批写入时同时记录数值用户 ID。`intercept.Decide` 当前只接收 `approver string`，需要扩展为接收 `{UserID, Username, Source}` 或新增 `DecideWithActor`，否则 `decided_by_user_id` 无法落库。

## 5. 数据模型

复用 `0029_users.sql` 已创建的表，不重复建账号表。

### 5.1 `users`

已有字段继续使用：

- `id`、`username`、`display_name`、`email`
- `password_hash`：本地账号的 bcrypt 哈希；SSO-only 账号为 NULL
- `source`：v1 固定 `local`
- `is_break_glass`：只允许本地账号
- `disabled_at`、`created_at`、`updated_at`、`last_login_at`

新增字段：

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `role` | `TEXT NOT NULL DEFAULT 'operator'` | 唯一角色：`viewer`、`operator`、`admin` |
| `must_change_password` | `BOOLEAN NOT NULL DEFAULT FALSE` | 管理员创建/重置后强制改密 |
| `password_changed_at` | `TIMESTAMPTZ` | 密码变更时间，供 UI 和审计使用 |
| `created_by` | `BIGINT REFERENCES users(id) ON DELETE SET NULL` | 哪个管理员创建了该账号 |

约束：

```sql
ALTER TABLE users ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT 'operator';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_valid;
ALTER TABLE users ADD CONSTRAINT users_role_valid
    CHECK (role IN ('viewer', 'operator', 'admin'));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_must_change_has_password;
ALTER TABLE users ADD CONSTRAINT users_must_change_has_password
    CHECK (NOT must_change_password OR password_hash IS NOT NULL);

```

`0048_user_management.sql` 最初只允许 `operator`、`admin`；`0086_users_viewer_role.sql` 把 `users_role_valid` 放宽为 `viewer`、`operator`、`admin`，上面的约束是当前最终形态。`db/users.go` 的 `validUserRole` 同步接受三个角色，`perm.ForRole` 对空值或未知角色返回 0 能力（默认拒绝）。

“break-glass 必须是 admin”由 store 的 `SetUserRole` / `DisableUser` 检查，不额外加数据库 CHECK：历史迁移重放时 `0029` 会先以默认角色插入 `Suncrow`，数据库级约束会让旧迁移无法重复执行。

`db/users.go` 同步扩展：`User` 和 `userCols` 增加 `role`，`CreateUser` 接收角色（空值默认 `operator`），并新增 `SetUserRole`、按角色过滤的用户列表查询。

用户名在写入和查询前统一做 `TrimSpace` + Unicode NFC 规范化（`golang.org/x/text/unicode/norm` 已在依赖中），再按 `lower(username)` 做唯一性和登录匹配。`0029_users.sql` 里的 NFC TODO 在本次实现中关闭；更复杂的同形字/易混淆字符检测仍留给 SSO/LDAP 阶段。

### 5.2 为什么 v1 不建 `role_bindings`

- 三个角色已经是层级关系：`viewer` ⊂ `operator` ⊂ `admin`，一个用户不需要同时绑定多个角色。
- 单角色字段让创建/编辑用户、最后一个管理员保护、列表过滤和权限测试都更简单。
- 任务/会话级审批 `ApproveTask` 映射给 `operator` 和 `admin`；跨任务/全局策略 `ApprovePolicy` 只映射给 `admin`。未来增加 `approver` 时，可以先扩展角色枚举，再按需引入多角色绑定。
- 未来做公司作用域时，再新增 `role_bindings(user_id, role, company_id)`，并同时实现所有列表/详情接口的过滤；不能只加字段不执行过滤。

角色到能力的映射固定在服务端代码中：

```text
viewer   -> Self + View
operator -> Self + View + Operate + Workspace + ApproveTask
admin    -> Self + View + Operate + ApproveTask + ApprovePolicy + Workspace + SystemAdmin + UserAdmin + C2Operate
```

### 5.3 审计与审批归属

`audit_events` 已存在，补一个数值用户 ID：

```sql
ALTER TABLE audit_events
    ADD COLUMN IF NOT EXISTS actor_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_audit_events_actor_user
    ON audit_events (actor_user_id, occurred_at DESC, id DESC);
```

写入时保留现有 `actor_id = username` 以兼容已有查询，同时写 `actor_user_id`；`actor_type` 继续用 `user` / `system` / `agent`。

审批记录目前有两套字段，不能混用：

- `intercept_pending.decided_by` 是**决策者类别**（`human` / `rule` / `model` / `system`），不是用户名；现有 `ResolveInterceptBy` 会校验这四个值，审批人文本在 `audit->>'approver'`。
- `target_pins.decided_by` 是**审批人文本**，改造前写的是 token subject；新实现改为 Principal 用户名。

补数值归属：

```sql
ALTER TABLE intercept_pending
    ADD COLUMN IF NOT EXISTS decided_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE target_pins
    ADD COLUMN IF NOT EXISTS decided_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_intercept_pending_decided_by_user
    ON intercept_pending (decided_by_user_id, decided_at DESC);
CREATE INDEX IF NOT EXISTS idx_target_pins_decided_by_user
    ON target_pins (decided_by_user_id, created_at DESC);
```

新审批的写入规则：

- `intercept_pending.decided_by` 继续写 `human`，不要改成用户名；`audit.approver` 写 `Principal.Username`，并新增 `decided_by_user_id = Principal.UserID`。
- `target_pins.decided_by` 写 `Principal.Username`，并新增 `decided_by_user_id = Principal.UserID`。
- 历史行保持原样，不回填无法证明的归属。目标请求批准会写 active `target_pins`；审批历史 UI 要显示“任务级持久授权”，不要显示成“一次性”。

### 5.4 聊天桥接审批身份

聊天桥接（Telegram 等）在改造前的 `allowed_users` 只是聊天平台用户 ID，和 Suncrow 用户没有映射；`bridgeApprovalPress` 只检查聊天 allowlist，任何被允许的聊天用户都能点 Allow/Block，完全不经过 `ApproveTask`。这是多用户化后的审批绕过，本方案通过下面的映射表修复（已实施）。

新增映射表：

```sql
CREATE TABLE IF NOT EXISTS chat_bridge_user_links (
    kind         TEXT NOT NULL,
    chat_user_id TEXT NOT NULL,
    user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    linked_by    BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, chat_user_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_bridge_user_links_user
    ON chat_bridge_user_links (user_id);
```

规则：

- `allowed_users` 仍控制“谁能使用 bot”；`chat_bridge_user_links` 控制“谁的审批算数”。两者都满足才能点按钮。
- 审批按下时必须查到映射用户，且该用户启用、拥有 `ApproveTask`；否则拒绝并提示“请在 Suncrow 中让管理员绑定你的聊天账号”。
- 聊天桥接只允许任务/会话级 Allow/Block，不提供 `always-allow`、全局豁免、公司 scope 等 `ApprovePolicy` 操作。
- 通过聊天批准目标请求同样会写 active `target_pin`，因此也必须走上面的用户绑定和 `ApproveTask` 检查。
- `target_pins.decided_by` / `audit.approver` 记录 `username`，同时写 `decided_by_user_id`，审计来源写 `chat:<kind>:<chat_id>`；不要把聊天用户 ID 当成 Suncrow 用户名。
- 升级后已有聊天桥接没有映射，按钮审批会暂停，直到 admin 在 `/system/notify` 的“聊天机器人” Tab 完成绑定（旧 `/system/chat-bridge` 入口仍可用）。这是有意的安全默认值，需写入升级说明。

### 5.5 迁移与回填

迁移拆成两步，保证 PR1 单独部署时行为完全不变：

- `db/migrations/0048_user_management.sql`（PR1，纯增量）：添加上述字段、约束、审计索引和 `chat_bridge_user_links` 表；确保 `Suncrow` 存在；把所有现有用户回填为 `admin`；强制 `Suncrow` 为 `is_break_glass = TRUE`、`role = 'admin'`。**不复制、不删除 `settings.auth.password_hash`。**
- `db/migrations/0049_auth_users_cutover.sql`（PR2，与认证代码同版本）：重新读取当前 `settings.auth.password_hash` 并复制到 `Suncrow.password_hash`，然后删除旧 settings 键。这样即使 PR1 与 PR2 之间改过密码，也不会把旧哈希带到 `users` 表。

设计当时最新迁移是 `0047_egress_reservations.sql`，因此本方案迁移从 `0048` 开始（`0048`、`0049`、`0086` 均已落地）。截至 2026-12-20 复核，`main` 已到 `0142_asset_ref_archive.sql`，当前工作区新增了 `0143_asset_relation_review.sql`，后续新增迁移应从 `0144` 起。

回填示意：

```sql
-- 0048_user_management.sql（PR1）：只加结构、补角色，不改认证数据
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM settings WHERE key = 'auth.roles_backfilled_v1') THEN
    UPDATE users SET role = 'admin', updated_at = now();
    INSERT INTO settings (key, value) VALUES ('auth.roles_backfilled_v1', '1')
    ON CONFLICT (key) DO NOTHING;
  END IF;
END $$;

UPDATE users SET role = 'admin', updated_at = now()
WHERE is_break_glass AND role <> 'admin';

-- 0049_auth_users_cutover.sql（PR2）：与新认证代码同一版本上线
UPDATE users u
SET password_hash = s.value,
    password_changed_at = now(),
    updated_at = now()
FROM settings s
WHERE s.key = 'auth.password_hash'
  AND s.value <> ''
  AND lower(u.username) = 'suncrow';

UPDATE users
SET is_break_glass = TRUE, role = 'admin', updated_at = now()
WHERE lower(username) = 'suncrow';

DELETE FROM settings
WHERE key IN ('auth.password_hash', 'auth.password_version');

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM users WHERE role = 'admin' AND disabled_at IS NULL
  ) THEN
    RAISE EXCEPTION 'auth users cutover: no enabled admin; run reset-password.sh --account Suncrow';
  END IF;
END $$;
```

**原来的 `Suncrow` 管理员账号迁移结果：**

| 字段 | `0048` 后（PR1） | `0049` 后（PR2） |
| --- | --- | --- |
| `username` | 保持 `Suncrow` | 保持 `Suncrow` |
| `role` | `admin` | `admin` |
| `is_break_glass` | `TRUE` | `TRUE` |
| `password_hash` | 不修改；settings 仍是唯一登录来源 | 复制最新的 settings 哈希；无 settings 键但用户行已有值时保留；两者都没有时为 `NULL`，继续走 setup 流程 |
| `password_changed_at` | 不修改 | 复制哈希时设为 `now()` |
| `must_change_password` | `FALSE`（不修改） | `FALSE`（原密码可继续用） |
| `disabled_at` | 不主动修改 | 不主动修改 |

迁移后必须校验：

```sql
-- 0048 后：settings 密码仍在，旧登录行为不变
SELECT key FROM settings WHERE key = 'auth.password_hash';

-- 0049 后：至少一个启用中的 admin，否则升级后无人能管理
SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL;

-- 0049 后：原账号应是 break-glass admin，且密码哈希存在（除非本来就是新库 setup）
SELECT username, role, is_break_glass, password_hash IS NOT NULL
FROM users WHERE lower(username) = 'suncrow';

-- 0049 后：旧 settings 键必须已删除
SELECT key FROM settings WHERE key IN ('auth.password_hash', 'auth.password_version');
```

`0049` 末尾必须加硬性守卫：没有启用的 admin 时直接失败，整个迁移事务回滚，不能带着“无人可登录”的状态启动。

```sql
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM users WHERE role = 'admin' AND disabled_at IS NULL
  ) THEN
    RAISE EXCEPTION 'auth users cutover: no enabled admin; run reset-password.sh --account Suncrow';
  END IF;
END $$;
```

迁移要求：

- `0048` 是纯增量迁移，可单独部署；此时旧二进制继续读 settings，登录行为不变，也可以直接回滚代码。
- `0049` 与新认证代码必须同一版本上线；旧 JWT 没有 `jti`，切换后一律失效，升级说明中明确“需要重新登录一次”。
- `0049` 是前向的。回滚旧二进制时，旧代码找不到 `auth.password_hash` 会进入未初始化流程，因此**不支持原地回滚**；回滚应恢复升级前数据库备份。
- `db/users.go` 增加事务级操作：创建用户并设置角色、修改角色并检查最后一个管理员、禁用用户并撤销会话、重置密码并撤销会话。
- 最后一个管理员和最后一个 break-glass 的检查必须在事务内用行锁完成，避免两个并发请求各移除一个管理员。

## 6. 认证与会话

### 6.1 登录流程

`POST /api/auth/login`：

1. 按 IP 和用户名分别限流；用户名不存在时也用固定 dummy bcrypt 哈希做一次比较，避免通过响应时间枚举账号。
2. 按 `lower(username)` 查询 `users`。
3. 用户不存在、密码错误、无本地密码统一返回 `401 Incorrect username or password`。
4. 密码正确但用户已禁用，返回 `403 Account disabled`；只有已经知道正确密码的人才能看到这个区别。
5. 成功后：
   - 创建 `user_sessions` 行：`newUserSession` 在本地密码登录时把刚校验通过的哈希传给 `CreateSessionChecked`，由单条 `INSERT ... SELECT ... FROM users WHERE id=$2 AND disabled_at IS NULL AND password_hash=$6` 在写入会话前同时重查“用户未禁用”和“密码哈希仍是刚才验证的那一个”，`id` 为随机 `jti`；插入 0 行时区分 `ErrUserDisabled` 与 `ErrUserCredentialsChanged`，后者按登录失败记 `reason=credentials_changed` 的 `auth.login_failed` 审计并返回 401；SSO 登录没有本地密码校验，传空哈希走原 `CreateSession`；
   - 更新 `last_login_at`（`MarkUserLogin`，独立语句）；
   - 签发 JWT。
   - 上述原子插入关闭了 16.4 P2-8 的窄竞态：若改密/重置恰好发生在 bcrypt 校验通过之后、写入会话之前，旧密码这次登录不会再得到新会话。
6. 返回：

```json
{
  "token": "…",
  "expires_at": "2026-12-07T10:00:00Z",
  "user": {
    "id": 1,
    "username": "Suncrow",
    "display_name": "Suncrow",
    "email": "",
    "role": "admin",
    "is_break_glass": true
  },
  "must_change_password": false
}
```

### 6.2 JWT

```json
{
  "iss": "suncrow",
  "aud": ["suncrow-api"],
  "sub": "1",
  "jti": "32-byte-random-hex",
  "iat": 1790000000,
  "exp": 1790086400
}
```

- 只接受 HS256；`iss` / `aud` 存在时校验，当前签发的新 token 均带这两个声明（`jwtIssuer` / `jwtAudience`）。
- `sub` 是用户 ID 的十进制字符串，不再是固定用户名。
- `jti` 必须存在于 `user_sessions`，且会话有效。
- 不在 token 中放角色、权限、密码版本。

### 6.3 会话有效期

- 默认 24 小时；登录页提供“7 天内保持登录”选项，勾选后 7 天。
- 会话以 `user_sessions.expires_at` 为准；每次请求同时满足 JWT 未过期和会话行有效。
- `last_seen_at` 最多每 5 分钟更新一次，避免每个请求都写库。
- v1 每个已认证请求做两次按主键的查询：`GetSession`（`user_sessions JOIN users`，只取会话字段与 `users.disabled_at IS NOT NULL`）和 `GetUserByID`（取最新用户资料与角色），不做内存会话/权限缓存；这样降权、禁用、撤销立即生效，语义最简单。上线后看 p95；如确实需要缓存，再加短 TTL 并在禁用、撤会话、改角色时显式失效，不能只靠 TTL。
- 后台每小时清理一次过期会话（复用 `DeleteExpiredSessions`），撤销但未过期的行保留到过期，便于审计。
- 删除服务端的 `pwdVersion` / `pwdState` 缓存和 `auth.password_version`。会话查询失败返回 503 并拒绝请求，不能把数据库故障当成“无需密码”或“会话有效”。
- 公共 `/api/health` 目前对带 token 的请求调用 `sessionOK` 返回版本信息；改为服务端会话查询后，未认证请求不应触发额外会话查询，避免用随机 token 打公共端点放大数据库负载。

### 6.4 退出、改密、重置

- `POST /api/auth/logout`：撤销当前 `jti`，返回 204；前端无论请求成功与否都清除本地 token。
- `POST /api/auth/change-password`：
  - 需要当前密码；
  - 更新 `password_hash`、`password_changed_at`，清除 `must_change_password`；
  - 撤销**当前会话以外的所有会话**，当前会话继续有效，保持现有前端契约；
  - 写入审计 `auth.password_change`。
- 管理员重置密码：
  - 生成方式为 `crypto/rand` 读取 16 字节再做 `base64.RawURLEncoding`，得到 22 位 URL 安全字符的临时密码（含大小写字母、数字、`-`、`_`，不排除易混淆字符），满足 12 字符下限和 bcrypt 72 字节上限；
  - 更新哈希，设置 `must_change_password = TRUE`；
  - 撤销该用户全部会话；
  - 临时密码只在响应中返回一次，不写日志或审计 before/after；创建用户、重置密码与 `POST /api/auth/init` 的响应均已设置 `Cache-Control: no-store`（16.3 P1-3 已实现）。
- `reset-password.sh` 增加 `--account <username>`，默认仍为 `Suncrow`；直接更新 `users` 表并撤销会话。注意现有 `-U/--user` 已经是数据库用户参数，不能复用；目标账号必须用 `--account`。脚本重置时更新 `password_hash` 和 `password_changed_at`，默认设置 `must_change_password = FALSE`，便于 break-glass 恢复；提供 `--force-change` 选项置为 `TRUE`。更新 users 表后不需要重启进程，下一次请求即按新哈希/撤销状态生效。
- `scripts/rotate-secrets.sh` 和 `cmd/suncrow -rotate-secrets` 不再递增 settings 版本，改为撤销所有 `user_sessions`；JWT 签名密钥轮换本身也会让旧 token 失效。

### 6.5 首次初始化

- `GET /api/auth/status` 返回 `initialized`：只要任意本地账号已有密码即为 true；数据库错误仍返回 503，不能把故障当成“未初始化”。
- `POST /api/auth/init` 仅在没有任何本地密码、且 `Suncrow` 是启用中的 break-glass 本地账号时可用，仍需一次性 setup token；它原子地给 `Suncrow` 写入密码、清除 `must_change_password`，创建管理员会话并返回 `{token, expires_at, must_change_password:false}`。条件不满足（已初始化、`Suncrow` 被禁用或不是 break-glass、已有密码）统一返回 403 “Password is already set”，不能通过初始化重新启用。
- 并发初始化用 `UPDATE ... WHERE password_hash IS NULL RETURNING` 决定唯一赢家，避免两个请求都设置密码。
- 初始化成功后清除内存中的 setup token。

### 6.6 强制改密拦截

`must_change_password = TRUE` 的会话只能访问 `perm.Self` 路由：

- `GET /api/auth/me`
- `PATCH /api/auth/me`
- `POST /api/auth/logout`
- `POST /api/auth/change-password`
- `GET/DELETE /api/auth/sessions*`、`POST /api/auth/sessions/revoke-others`、`POST /api/auth/sessions/revoke-all`

其他非 `Public` 的 API 返回 403 + `code: "password_change_required"`（SSE 在 `streamPrincipal` 中同样拒绝）。前端 `apiFetch` 遇到该错误码且当前不在 `/profile` 时会跳转到 `/profile?required=1`；即使有人直接调用 API 也无法绕过。

## 7. API 设计

### 7.1 认证与自助接口

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/auth/status` | Public | 是否已初始化（任意本地账号有密码即 `initialized=true`）及 `sso.microsoft` 是否启用；不返回用户名列表 |
| `POST` | `/api/auth/init` | Public | 首次设置密码，要求 setup token |
| `POST` | `/api/auth/login` | Public | 用户名 + 密码 + 可选 remember |
| `GET` | `/api/auth/me` | Self | 当前用户、角色、能力、会话、是否需改密 |
| `PATCH` | `/api/auth/me` | Self | 修改自己的显示名、邮箱；不能改用户名或角色 |
| `POST` | `/api/auth/logout` | Self | 撤销当前会话 |
| `POST` | `/api/auth/change-password` | Self | 校验旧密码，撤销其他会话 |
| `GET` | `/api/auth/sessions` | Self | 自己的活动会话 |
| `DELETE` | `/api/auth/sessions/{id}` | Self | 撤销自己的指定会话 |
| `POST` | `/api/auth/sessions/revoke-others` | Self | 退出其他设备 |
| `POST` | `/api/auth/sessions/revoke-all` | Self | 退出所有设备，包括当前会话；前端随后清除 token |

`/api/auth/me` 示例：

```json
{
  "user": {
    "id": 2,
    "username": "alice",
    "display_name": "Alice",
    "email": "alice@example.com",
    "role": "operator",
    "is_break_glass": false
  },
  "permissions": ["self", "view", "operate", "approve_task", "workspace"],
  "session": {
    "id": "…",
    "created_at": "2026-12-06T02:00:00Z",
    "expires_at": "2026-12-07T02:00:00Z",
    "current": true
  },
  "must_change_password": false
}
```

### 7.2 管理接口

全部要求 `UserAdmin`；写操作写入用户审计（`user.*`），查询、详情、会话列表和导出本身不写审计。需要额外 `Self` 的 `/api/auth/me*` 在 7.1。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/admin/users?query=&role=&status=&limit=&cursor=` | 游标分页列表（默认 50、最大 200），含角色、状态、最后登录、活动会话数 |
| `POST` | `/api/admin/users` | 创建本地用户（201），返回一次性临时密码；`role` 为空时默认 `operator` |
| `GET` | `/api/admin/users/{id}` | 用户详情：角色、状态、创建者、最后登录、活动会话数、已绑定身份 `identities`；SSO 已配置时附带 `microsoft_provider_id` |
| `PATCH` | `/api/admin/users/{id}` | 修改显示名、邮箱、角色；不能改用户名；不能修改自己的角色（409）；角色变更额外写 `user.role_change` |
| `POST` | `/api/admin/users/{id}/disable` | 禁用并撤销其全部会话 |
| `POST` | `/api/admin/users/{id}/enable` | 启用，不自动恢复会话 |
| `POST` | `/api/admin/users/{id}/reset-password` | 生成临时密码，强制改密并撤销会话 |
| `GET` | `/api/admin/users/{id}/sessions` | 查看该用户活动会话 |
| `DELETE` | `/api/admin/users/{id}/sessions/{sid}` | 撤销该用户的指定会话 |
| `POST` | `/api/admin/users/{id}/sessions/revoke-all` | 撤销该用户全部会话 |
| `POST` | `/api/admin/users/{id}/identities` | 绑定外部身份，请求体 `{provider_id, subject}`，均 ≤256 字符；身份已被绑定时 409；成功返回 201 和最新 `identities` |
| `DELETE` | `/api/admin/users/{id}/identities/{iid}` | 解绑该用户的指定身份，返回 204 |
| `GET` | `/api/admin/sso/microsoft/status` | Microsoft SSO 配置诊断（仅 `UserAdmin`）：返回 `configured`、`provider_id`、`tenant_id`、`client_id`、`redirect_url`、`allowed_tenants`、`discovery_ok`、`signing_keys_ok`、`error`、`checked_at`；实时探测 discovery 与 JWKS（10 秒超时），不返回 client secret，响应带 `Cache-Control: no-store` |
| `GET` | `/api/admin/audit?scope=&query=&action=&actor=&target=&before=&cursor=&limit=` | 用户生命周期/认证审计（默认 100、最大 200）；`scope` 可空、`all`、`user`（仅账户变更）、`auth`（仅认证）；空 `scope` 保留混合流供用户详情“最近活动”使用 |
| `GET` | `/api/admin/audit/export?scope=&action=&actor=&target=&query=&before=&cursor=` | 按与列表相同的筛选导出账户/认证审计 CSV，最多 10,000 条；响应头 `X-SUNCROW-Audit-Exported` 为导出条数，截断时带 `X-SUNCROW-Audit-Truncated: true`，且 `Cache-Control: no-store` |
| `GET` | `/api/admin/auth-audit?query=&ip=&result=&since=&before=&cursor=&limit=` | 登录审计列表（默认 50、最大 200）及 `summary`；`result` 为 `success`/`failure`/`logout`/`password`/`all`。`summary` 忽略事件类型过滤，保持头部数字稳定 |
| `GET` | `/api/admin/auth-audit/export?query=&ip=&result=&since=&before=&cursor=` | 按登录审计筛选导出 CSV，最多 10,000 条，截断/头信息同上 |

CSV 列为 `occurred_at, actor_user_id, actor_id, action, target, remote_addr, before, after`；去除前导空白后以 `= + - @` 开头的单元格会在最前面加 `'`，防止表格公式注入。

### 7.3 聊天桥接身份映射接口

这些接口要求 `SystemAdmin`（不是 `UserAdmin`），因为会改变外部聊天身份和审批归属：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/chat-bridges/{kind}/links` | 列出当前 allowlist 中的聊天用户、绑定状态和绑定的 Suncrow 用户 |
| `PUT` | `/api/chat-bridges/{kind}/links/{chat_user_id}` | 绑定到指定 `user_id`；目标用户必须启用 |
| `DELETE` | `/api/chat-bridges/{kind}/links/{chat_user_id}` | 解除绑定；之后的审批按钮一律拒绝 |

创建用户示例：

```http
POST /api/admin/users
Content-Type: application/json

{
  "username": "alice",
  "display_name": "Alice",
  "email": "alice@example.com",
  "role": "operator"
}
```

```json
{
  "user": {
    "id": 2,
    "username": "alice",
    "display_name": "Alice",
    "role": "operator",
    "disabled_at": null
  },
  "temporary_password": "K7m...",
  "must_change_password": true
}
```

错误语义：

| 状态码 | 场景 |
| --- | --- |
| 400 | 字段非法（如管理端更新传入空角色、身份字段为空/超长）、密码不符合策略 |
| 401 | 未登录、会话过期/撤销、登录用户名或密码错误 |
| 403 | 权限不足、账号禁用、强制改密、改密时当前密码错误 |
| 404 | 用户、会话或身份不存在 |
| 409 | 用户名冲突、身份已被绑定、修改自己的角色、最后一个管理员、break-glass 保护 |
| 429 | 登录或改密限流 |
| 503 | 数据库不可用；前端显示服务异常，不按退出登录处理 |

## 8. 前端设计

### 8.1 登录与身份上下文

- 登录页从“只输入密码”改为“用户名 + 密码”，保留密码显隐、回车提交、条款确认。
- 记住上次用户名（仅用户名），不记住密码。
- 增加“7 天内保持登录”复选框，默认不勾选。
- `auth.setToken` 写路由守卫 cookie `suncrow_token` 时，`max-age` 要与本次会话有效期一致（24 小时或 7 天），不要固定 7 天；否则会话过期后 cookie 还在，页面会先进入主界面再被 API 401 弹回登录。
- 登录失败时区分两类提示：普通失败统一显示“用户名或密码错误”；密码正确但账号禁用时显示“账号已被管理员禁用”，不要显示成密码错误。
- 登录成功后根据 `must_change_password` 跳转：
  - false：`/function/tasks`
  - true：`/profile?required=1`
- 新增 `AuthProvider`（React context）：
  - 启动时调用 `/api/auth/me`；
  - 提供 `user`、`role`、`permissions`、`can(permission)`、`refreshMe()`；
  - 已移除 JWT 角色解析与硬编码身份（16.3 P1-6 已实现）：`AuthProvider` 的 `role` 在未加载时为 `null`，并暴露 `error` 与 `refreshMe()`；`/api/auth/me` 返回 401 时由 `apiFetch` 统一清会话，其他失败（如 503）保留已加载的旧身份并暴露可重试错误态；`useCurrentUser` 只读 context、不再返回 `Suncrow / operator` 伪身份；`web/src/lib/auth.ts` 中遗留的 `getCurrentUser()` 已删除；`RequirePermission` 在错误态显示“重试”，未知角色显示为“未知”；
  - 401 由现有 `apiFetch` 统一清理会话；403 保留会话。
- `useCurrentUser` 改为读取 context，保留现有调用方兼容。

### 8.2 侧边栏与页面守卫

- `sidebarItems` 增加可选 `permission` 字段，按 `can()` 过滤；父组没有可见子项时整组隐藏。
- 系统分组下新增“用户管理（User management）”入口：`/system/users`（`sidebar-items.ts` 的 `id: "users"`），`permission: "user_admin"`，仅 admin 可见；旧登录审计入口 `/system/login-audit` 不再出现在侧边栏，只保留为兼容跳转。
- 新增个人页 `/profile`，所有登录用户可见；入口位于**顶栏右上角的账户菜单**（`main-content.tsx` 中的 `AccountMenu`），不在左侧栏底部。触发器只显示头像，`aria-label`/`title` 为“姓名 · 角色”；下拉菜单顶部显示头像、姓名、角色徽标、邮箱或用户名，菜单项为“账户设置（Account settings）”“修改密码（Change password）”“退出登录（Sign out）”。
- 审批 UI 拆分：待审批和审批历史 `/system/intercept/approvals` 对 `ApproveTask` 开放；规则、全局豁免、资产拦截规则 `/system/intercept` 仍只对 `SystemAdmin` 开放。operator 的审批卡片只显示“允许本次/拒绝”；目标批准后由后端生成“当前任务” pin，UI 要标注其作用域，不显示全局“始终允许”按钮。
- 页面级使用 `<RequirePermission permission="…">`；直接访问无权限 URL 时显示明确的 403 卡片：
  - “你没有执行此操作的权限。”
  - 显示当前角色（`role`）和所需权限键（如 `user_admin`），不是“所需角色”；
  - 提供“返回任务”按钮；
  - 不自动退出登录。
- 操作按钮按权限隐藏；服务端仍然是最终裁决，不能只靠隐藏。

### 8.3 用户管理页 `/system/users`

页面使用 `RequirePermission permission="user_admin"` 包裹，`PageHeader` 标题为“用户管理（User management）”，描述为“账户、角色、会话与认证审计”。主体按 Tabs 分为三个视图（URL 查询参数 `tab=users|changes|audit`，默认 `users`）：

| Tab | 组件 | 内容 |
| --- | --- | --- |
| 用户（Users） | `users/page.tsx` | 统计卡片、筛选、用户表格、应急账号/角色模型/账户安全侧栏 |
| 账户变更（Account changes） | `account-changes-panel.tsx` | `user.*` 生命周期审计列表、动作筛选、分页、CSV 导出 |
| 登录审计（Login audit） | `login-audit-panel.tsx` | `auth.*` 登录审计列表、结果/时间范围/IP/关键字筛选、摘要、分页、CSV 导出 |

“用户” Tab 的当前结构：

```text
┌ 用户管理 ──────────────────────────────────────────────── [刷新] [+ 新建用户] ┐
│ Tabs: 用户 | 账户变更 | 登录审计                                              │
├──────────────────────────────────────────────────────────────────────────────┤
│ [用户总数] [管理员数] [禁用用户数] [活动会话数]  ← 4 个统计卡片              │
├───────────────────────────────────────────────┬──────────────────────────────┤
│ [搜索用户名/显示名/邮箱] [角色 ▾] [状态 ▾]   │ 应急账号（break-glass）      │
│ ┌──────────┬────────┬────────┬──────┬──────┐ │ 角色模型（3 个角色说明）     │
│ │ 用户     │ 角色   │ 状态   │ 会话 │ 最后 │ │ 账户安全提示                 │
│ └──────────┴────────┴────────┴──────┴──────┘ │ （2xl 断点起并排，窄屏堆叠） │
│ [加载更多 Load more]                          │                              │
└───────────────────────────────────────────────┴──────────────────────────────┘
```

- 四个统计卡片：用户数（`summary.total`）、管理员数、禁用用户数、活动会话数。用户数/禁用用户数带“当前视图（In this view）”提示；统计只基于当前已加载的 `users`，不是服务端全量汇总（见 16.4 P2-3）。
- 表格 Card：搜索框（用户名/显示名/邮箱，200ms 防抖）、角色筛选（全部/只读成员/操作员/管理员）、状态筛选（全部/启用/禁用）、“{count} users”当前已加载计数；列为用户（头像、显示名、用户名、邮箱、Break-glass 徽标）、角色、状态、活动会话数、最后登录。空态提供“清除筛选”；游标分页每次 `limit=50`，通过“加载更多”追加。
- 右侧 aside 三张卡片：应急账号（展示 break-glass 用户、启用状态、活动会话数、最后登录，可点击打开详情）、角色模型（Administrator / Operator / Viewer 三段说明）、账户安全提示（禁用立即撤销全部会话；重置密码会登出并要求下次登录改密）。
- 点击行打开的是**详情 Dialog 弹窗**（`DialogContent` 宽 `max-w-4xl`、高约 `min(90dvh, 56rem)`），不是右侧 Sheet。打开时并行取 `GET /api/admin/users/{id}`、`GET /api/admin/users/{id}/sessions` 与最近 20 条账户/认证审计，全部返回且请求序号仍是最新一次时才统一写入状态并打开弹窗；快速连续打开不同用户时旧响应被丢弃，不会串数据（16.3 P1-2 已实现）。弹窗分区：
  - 头部：头像、显示名、用户名，以及角色/状态/Break-glass 徽标；
  - 账户信息（Account info）：显示名、角色单选 `Viewer` / `Operator` / `Administrator`（自己不可改角色并显示“You cannot change your own role.”）、邮箱、创建时间、最后登录、“保存更改”；角色选择与原角色不同时，表单内显示“权限差异预览”（新增/移除的能力项，映射与服务端 `perm.ForRole` 同步）并注明变更在下一次请求生效、不会登出已有会话；
  - 账户操作（Account actions）：重置密码、启用/禁用；
  - Microsoft Entra ID：显示 SSO 配置状态；已绑定身份列表（provider 标签、`provider_id`、`subject` 摘要与绑定时间 `Linked at {time}`）与“移除”；“检测 SSO 配置”按钮调用 `GET /api/admin/sso/microsoft/status`，在卡片内展示通过（discovery 与签名密钥可达）或失败原因；配置了 SSO 时提供“测试 SSO 登录”入口（新窗口打开 `/api/auth/oidc/microsoft/start`）以及手动绑定表单——Provider 为只读文本（形如 `microsoft:<tenant>`），只有一个“Microsoft object ID (oid)”输入框和“绑定身份”按钮；未配置环境变量时提示先配置；
  - 活动会话（Active sessions）：设备、IP、最后活跃时间、单个“撤销”和“撤销全部”；
  - 最近活动（Recent activity）：该用户最近 20 条认证/管理审计，“查看全部登录记录”会切到登录审计 Tab 并带上该用户名查询。
- “新建用户”Dialog：用户名、显示名、邮箱、角色单选 `Operator` / `Viewer` / `Administrator`（默认 `Operator`）；说明会生成一次性临时密码；成功后关闭并弹出临时密码 Dialog，提供复制按钮与“完成”。
- 重置密码先经 `window.confirm` 二次确认（提示会重置密码并让该用户所有会话退出登录），再调用 `POST /api/admin/users/{id}/reset-password` 并弹出临时密码 Dialog；保存资料、重置密码、启用/禁用、撤销会话/全部会话、解除身份绑定都有独立的提交中状态与禁用态，防止重复提交（P2-4、P2-5 已实现）。
- 禁用/启用、撤销该用户全部会话、移除 Microsoft 身份、撤销单个会话均使用 `window.confirm` 确认；禁用会提示“同时撤销全部会话”；撤销成功或失败都有 toast 反馈。最后一个管理员、break-glass、自己的限制由服务端校验并返回 409，前端 toast 展示。
- 账户变更 Tab 的动作筛选新增“已关联身份 / 已解除身份关联”（`user.identity_link` / `user.identity_unlink`），徽标与详情列显示 `provider · subject` 摘要；列表角标改为“已加载 N 条”，筛选/分页请求带序号保护，过期响应不会覆盖当前列表（P2-1、P2-3、P2-4 已实现）。
- 登录审计 Tab 的列表角标同样为“已加载 N 条”，摘要卡下方注明顶部三个数字按账户、IP、时间范围聚合、不受事件类型筛选影响；`auth.setup` 显示为“已设置初始密码”；列表请求同样带序号保护（P2-3、P2-4、P2-7 已实现）。
- 旧登录审计路由 `/system/login-audit` 仅做兼容：读取原 query、补 `tab=audit` 后 `router.replace` 到 `/system/users`。

### 8.4 个人页 `/profile`

包含三个区块：

页面标题为“Profile and security”，外层为自适应上限 `max-w-screen-2xl`：`xl` 及以上为双栏（左列资料与修改密码，右列已登录设备），更窄视口下单列堆叠，卡片使用 `minmax(0,1fr)` 防止溢出（16.3 P1-1 已实现）。三张卡片：

1. **资料（Profile）**：用户名只读、角色只读徽标；显示名、邮箱可改并“保存资料”。
2. **修改密码（Change password）**：当前密码、新密码、确认密码；副标题显示上次改密时间或“尚无改密记录”。强制改密时页面顶部额外显示提示横幅，但三个卡片仍然都渲染，不是“只显示安全区块”。
3. **已登录设备（Signed-in devices）**：加载期间显示骨架、失败时显示错误与“重试”；当前会话标记“本设备”、设备类型（由 User-Agent 归类，未知显示 Unknown device）、IP 或 Unknown IP、最后活跃、创建时间与到期时间；可撤销单个会话（当前会话直接退出，其余显示“撤销”并在撤销前 `window.confirm`）、退出其他设备（忙碌态）、退出所有设备（`window.confirm` 后清除本地 token 跳转登录）；每个撤销操作有独立忙碌态与成功/失败 toast。账号信息加载失败且无缓存身份时显示“无法加载账户信息”与重试按钮（P2-2、P1-6 已实现）。

资料修改走 `PATCH /api/auth/me`，只允许改显示名和邮箱；“退出其他设备”走 `POST /api/auth/sessions/revoke-others`；“退出所有设备”走 `POST /api/auth/sessions/revoke-all`，成功后清除本地 token 并整页跳转 `/login`；撤销当前会话同样清除 token 跳转登录。

改密成功后：

- 清除 `must_change_password`；
- 刷新 `/api/auth/me`；
- 如果 URL 带 `required=1`（从强制改密流程进入），跳转 `/function/tasks`。

### 8.5 多语言与 Mock

- 所有新增文案以英文源字符串加入 `web/src/i18n/locales/*.json` 的五个 locale（`fr`、`pt-BR`、`tr`、`vi`、`zh-CN`），并跑 `npm run test:i18n`。
- 角色名、能力描述、错误提示、确认文案、审计动作名都要翻译。
- `web/src/lib/mock/handler.ts` 增加 `/api/auth/me`、`PATCH /api/auth/me`、`/api/admin/users`、`/api/admin/users/{id}` 的 mock，默认 mock 用户为管理员，保证 `NEXT_PUBLIC_MOCK=1` 演示页可进入。**当前状态**：`/api/auth/me` 固定返回 `mockUsers[0]`（admin），尚未实现 operator / viewer 身份切换，因此 403 与只读视图的 mock 演示仍是待办。
- 新增用户页遵循现有 `_state/*.reducer.ts` + reducer 测试模式。

## 9. 安全与审计

### 9.1 账号与密码

- 沿用现有密码策略：至少 12 个字符，最多 72 字节。
- 临时密码使用 `crypto/rand` 读取 16 字节后做 `base64.RawURLEncoding`（22 位 URL 安全字符，不排除易混淆字符）；只在创建/重置响应中出现一次。
- 登录失败统一提示；未知用户也执行 bcrypt 比较。
- 用户名写入/查询前做 `TrimSpace` + NFC 规范化；大小写不敏感唯一。v1 只允许 admin 创建本地账号，暂不做完整的同形字/易混淆字符检测。
- 按 IP 的现有登录限流保留；增加按用户名的渐进退避（例如连续失败后延迟递增，不清空失败计数直到成功或时间窗口结束），避免修改用户名绕过。按用户名的限流表必须有上限/LRU，不能因随机用户名无限增长。
- 管理员不能读取现有密码，只能重置。
- 不在日志、审计 before/after、错误信息中记录密码、临时密码、JWT 或会话 ID 之外的可复用凭据。
- `auth.login_failed` 会写入审计；未认证请求可以触发它，必须靠登录限流/按用户名聚合限制写入速率，避免暴力尝试把 `audit_events` 打爆。

### 9.2 权限边界

- 所有管理接口统一要求 `UserAdmin`；`PATCH /api/auth/me` 只允许改显示名和邮箱，不能改角色；管理端 `PATCH /api/admin/users/{id}` 也不允许修改自己的角色（即使调用者是 admin，返回 409），最后一个管理员交接必须由另一名管理员完成。
- `viewer` 只有 `Self + View`：所有业务写接口、任务控制、聊天、扫描、浏览器、工作区、审批、策略与系统管理接口一律 403；前端按 `can()` 隐藏对应入口，但服务端仍是最终裁决。
- `ApprovePolicy` 只给 admin；operator 可以处理任务/会话级审批与任务级授权，不能创建跨任务/全局规则或扩大公司授权范围。
- 不能禁用/降权最后一个启用管理员；不能禁用最后一个 break-glass 账号；break-glass 账号始终必须保持 `admin`，不能被改成其他角色。
- 不能禁用自己；任何用户（含 admin）都不能修改自己的角色。
- 管理端更新（`db.AdminUpdateUser`）在单个事务内完成：先取事务级 advisory lock（`userAdminMutationLock`）串行化并发管理员变更，再 `SELECT ... FOR UPDATE` 锁定目标用户；角色发生变化时依次校验不能修改自己的角色（`ErrSelfRoleChange`）、break-glass 不可降级、不能移除最后一个启用管理员，随后单条 `UPDATE` 更新资料与角色，并在同一事务内写入 `user.update`（角色变化时追加 `user.role_change`）审计；任一步失败整体回滚，不会出现角色已改、资料未改或审计缺失的半完成状态（16.3 P1-5 已实现）。
- 输入校验（16.3 P1-4 已实现）：显示名 ≤128 字符（去首尾空白后）、邮箱 ≤254 字符且必须是裸地址（`net/mail` 解析后不允许携带显示名/尖括号）；创建用户、管理端更新与 `PATCH /api/auth/me` 统一走该约束，非法输入返回 400 `ErrUserInvalid`。
- 角色变更不撤销会话，但下一次请求立即按新角色计算权限；SSE 在下次心跳时重新校验服务端会话和权限。
- 管理员创建/重置用户、禁用/启用、角色与资料变更、身份绑定/解绑、撤销会话都会尝试写 `audit_events`，`actor_type='user'`，`actor_user_id` 为操作者 ID。其中管理端更新的 `user.update` / `user.role_change` 与目标变更同事务；其余操作（创建、禁用/启用、重置密码、身份绑定/解绑、会话撤销）的审计仍为 best-effort，写入失败不会使主操作回滚。
- 禁用用户/降权不会停止其已经启动的任务；任务属于共享工作区，继续运行。需要“禁用即停任务”时应单独设计任务所有权和取消策略。

### 9.3 审计动作

| action | 触发 |
| --- | --- |
| `auth.login` | 登录成功；本地密码登录记录 `method=password`、`remember`，SSO 登录记录 `method=oidc`、`provider=microsoft` |
| `auth.login_failed` | 登录失败。**本地密码登录**：`actor_id='anonymous'`、`actor_user_id=NULL`（即使已定位到被禁用的账号也是如此），`target` 为尝试的用户名，`after.reason` 为 `invalid_credentials` / `password_not_set` / `account_disabled` 等，`after.method='password'`。**Microsoft SSO**：`target='microsoft'`；未识别到账号时为 `anonymous`，已定位到账号（如 `account_disabled`、`session_failed`、`exchange_failed`）时 `actor_id`/`actor_user_id` 记为该用户；`after.reason` 还包括 `provider_error` / `state_missing` / `state_invalid` / `code_missing` / `token_invalid` / `identity_not_linked` 等，`after.method='oidc'`、`after.provider='microsoft'` |
| `auth.logout` | 退出登录 |
| `auth.password_change` | 用户自己改密成功 |
| `auth.setup` | 首次初始化 `POST /api/auth/init` 成功设置内置 break-glass 管理员密码；actor 为该 break-glass 用户，`after` 含 `result=success`、`method=password`、`user_agent` |
| `user.create` | 创建用户；`after.role` 记录初始角色 |
| `user.update` | 管理端 `PATCH /api/admin/users/{id}` 更新资料/角色，记录完整的 before/after（即使只改角色也会写一条） |
| `user.role_change` | 管理端更新时角色发生变化，额外再写一条；before/after 为角色字符串 |
| `user.profile_update` | 用户通过 `PATCH /api/auth/me` 修改自己的显示名/邮箱 |
| `user.disable` / `user.enable` | 禁用/启用 |
| `user.reset_password` | 管理员重置密码；不记录临时密码 |
| `user.session_revoke` | 撤销单个会话：管理端撤销目标用户会话，或用户自助撤销自己的会话；`after.session_id` |
| `user.sessions_revoke_all` | 管理端撤销目标用户全部会话，或用户自助“退出所有设备”；`after.revoked` 为撤销数量 |
| `user.sessions_revoke_others` | 用户“退出其他设备”；`after.revoked` 为撤销数量 |
| `user.identity_link` / `user.identity_unlink` | 绑定/解绑外部身份；记录 `provider_id` 与 `subject` |
| `chat_bridge.link` / `chat_bridge.unlink` | 绑定/解绑聊天平台用户与 Suncrow 用户 |

说明：以上 `auth.*` / `user.*` / `chat_bridge.*` 事件均由 `db.RecordUserAudit` 写入，实现在 `audit_events.actor_type` 列上统一写 `'user'`（包括登录失败与匿名事件），并不会写 `'system'`。首次初始化（`POST /api/auth/init`）成功后已写 `auth.setup` 审计（16.4 P2-7 部分实现）；`auth.login_failed` 的 `after.reason` 另含 P2-8 引入的 `credentials_changed`。

审批相关：

- `intercept_pending.decided_by` 继续保存决策者类别（`human`），审批人用户名在 `audit.approver`；新增 `decided_by_user_id`。
- `target_pins.decided_by` 保存审批人用户名，并新增 `decided_by_user_id`。
- 聊天桥接审批在 `target_pins.decided_by` / `audit.approver` 记录 `username`，同时写 `decided_by_user_id`，来源写 `chat:<kind>:<chat_id>`；不得把聊天平台用户 ID 当作用户名。
- 旧审批历史不回填；UI 对没有用户 ID 的历史显示原文本。

### 9.4 已知限制

- v1 仍是共享工作区；没有按用户或按公司的数据隔离。
- `tasks` / `conversations` 没有 owner；任何 operator 都能查看、控制、审批任何任务，审批历史也是共享的。按用户归属任务是独立工程。
- `viewer` 同样处于共享工作区，可以只读查看 `View` 路由范围内的全部任务、发现、资产、公司、扫描结果、归档等数据；它不能查看聊天、流量原文、任务凭据、工作区文件等被标为 `Operate`/`Workspace` 的内容。
- 目标 pin、任务 scope、任务级拦截规则都是任务级持久授权；operator 可以在当前任务内创建，但不能跨任务/全局生效。
- 任务凭据对 operator 可见（`Operate`）；如果凭据需要只给 admin，必须把任务凭据接口改成 `SystemAdmin`，并接受 operator 无法运行需要凭据的任务。
- 聊天桥接审批必须先绑定 Suncrow 用户；未绑定的聊天用户只能使用 bot 的非审批命令。
- 禁用用户或改角色不会停止其已启动的任务；任务继续在共享工作区运行。
- 每个已认证请求两次主键查询（`GetSession` + `GetUserByID`）；v1 不做权限缓存，降权/禁用立即生效，代价是数据库读放大。
- operator 的审批是操作确认，不是独立双人复核；需要双人复核时应增加 `approver` 角色。
- bearer token 仍保存在 localStorage。XSS 可窃取会话；服务端撤销只能降低窗口，不能消除。迁移到 HttpOnly Cookie + CSRF 应作为独立安全项。
- 登录限流是单进程内存限流；多实例部署需要外部限流或数据库计数。
- Microsoft SSO 的一次性换票 `code` 保存在进程内存（60 秒、单次使用、有容量上限）；多实例部署或进程重启会丢失未兑换的 `code`，需要粘性会话或外部存储。
- 没有 MFA；SSO/MFA 在后续身份层中实现。

## 10. 升级、兼容与运维

### 10.1 升级步骤

1. 备份数据库（至少 `users`、`settings`、`audit_events`、审批相关表）。
2. PR1：部署包含 `0048_user_management.sql` 的版本。迁移只增加结构、回填角色和建绑定表，不复制/删除 settings 密码；旧登录行为不变。
3. PR2：部署包含 `0049_auth_users_cutover.sql` 和新认证代码的版本。启动时复制当前 settings 密码到 `Suncrow`，删除旧 settings 键，并校验至少一个启用 admin。
4. 所有旧 JWT 失效，用户用原用户名 `Suncrow` 和原密码重新登录一次。
5. 登录后 `Suncrow` 是管理员，可创建其他用户并分配角色。
6. 如果启用了聊天桥接，进入 `/system/notify` 的“聊天机器人” Tab 为允许的聊天用户绑定 Suncrow 账号；未绑定前审批按钮会被拒绝。

PR1 可以单独部署和回滚。PR2 升级期间必须停机或确保旧二进制不再写入 settings 密码字段；不要在新旧二进制之间滚动切换。

升级前至少确认：存在一个启用的 admin、`Suncrow` 是 admin、备份包含 `users` / `user_sessions` / `settings` / `audit_events` / `intercept_pending` / `target_pins` / `chat_bridges`。

### 10.2 单操作员兼容

- 只有一个 `Suncrow` 管理员时，登录、初始化、改密、重置脚本都继续可用。
- 登录页用户名可预填上次用户名；默认仍是 `Suncrow`，减少升级后的操作变化。
- `reset-password.sh` 默认目标仍为 `Suncrow`；新增 `--account <username>`，旧命令不需要改参数即可恢复。
- 现有 API 路径不变；`login` 响应新增字段，`change-password` 仍返回 `{ok:true}`。
- 审批人文本（`target_pins.decided_by` / `audit.approver`）从固定 `Suncrow` 变为实际用户名；单用户时值不变。`intercept_pending.decided_by` 仍是 `human` 类别，语义不变。
- 单用户升级后聊天桥接审批需要先绑定 `Suncrow` 自己，否则按钮不再生效。

### 10.3 文档更新

- `docs/OPS.md`：用户恢复、`reset-password.sh --account`、会话撤销、升级强制重新登录、聊天桥接重新绑定、备份要求。
- `docs/ARCHITECTURE.md`：认证从 settings/JWT 过渡到 users + user_sessions；新增 Principal 和路由能力模型；审批归属从 `jwtSubject` 改为 Principal。
- `INSTALL.md` / `README`：首次设置仍使用 setup token；登录改为用户名 + 密码。
- `CHANGELOG.md`：在 Unreleased 中记录多用户、角色、会话和升级行为。

## 11. 测试与验收

### 11.1 数据库测试

- PR1 `0048`：settings 密码保持不变，旧登录仍可用；所有现有用户回填 admin，`Suncrow` 为 break-glass admin；重复执行幂等。
- PR1 到 PR2 之间修改密码：`0049` 必须复制最新 settings 哈希，而不是 `0048` 时可能已过期的副本。
- PR2 `0049`：密码进入 `Suncrow`，角色为 admin，settings 键删除；重复执行迁移幂等；没有启用 admin 时迁移失败并回滚。
- 新库初始化：`Suncrow` 无密码，setup 流程可用。
- 用户名大小写不敏感唯一；NFC 规范化后唯一；空白、控制字符、超长用户名拒绝。
- `users.role` 只接受 `viewer` / `operator` / `admin`；最后一个管理员不能被禁用/降权；最后一个 break-glass 不能被禁用或改成非 `admin`。
- 禁用用户在同一事务撤销全部会话；重置密码撤销全部会话。
- 会话过期、撤销、禁用用户后 `Active` 为 false；过期清理只删过期行。
- 审计和审批记录写入 `actor_user_id` / `decided_by_user_id`，且不包含密码。
- `chat_bridge_user_links` 的唯一约束、级联删除和按用户查询索引正确；未绑定用户不能通过审批。
- 目标请求批准写入 active `target_pin`；同一任务/会话的后续请求不再询问；撤销 pin 后重新询问。

### 11.2 服务端测试

- 登录成功创建 `user_sessions`，JWT 含 `sub` + `jti`，不含角色。
- 未知用户、错误密码、无本地密码返回同一 401；禁用用户在密码正确后返回 403。
- 旧格式 JWT、无 `jti`、`sub` 与会话用户不一致、会话撤销/过期/用户禁用均返回 401。
- 角色修改后下一次请求立即生效；四类 SSE 流在心跳后关闭失权/被撤销的流。
- operator 可以批准任务级 ask/目标门、管理任务 scope 和任务拦截规则；调用 `always-allow`、公司 scope、全局规则/豁免等策略接口返回 403；admin 可以完成策略变更。
- viewer 可以访问 `View`/`Self` 路由，对 `Operate`、`Workspace`、`ApproveTask` 及更高能力路由返回 403；`server/routes_test.go` 的 `TestRoleCapabilityMatrix`、`TestRequirePermRoleMatrix` 已覆盖代表性用例。
- 聊天桥接：未绑定用户、绑定到禁用用户、绑定到无 `ApproveTask` 用户都拒绝；绑定用户批准后 `decided_by_user_id` 正确；聊天不提供 `always-allow`/策略操作。
- 路由权限矩阵：每个角色对代表性路由的正向/反向用例；公开白名单之外没有 `Public` 的 `/api/auth/*`。
- 最后一个管理员并发降权：两个请求只能成功一个，最终至少一个管理员。
- `must_change_password` 只允许自助接口；其他接口返回 403 + 错误码。
- 登录、改密、重置、禁用、角色变更审计行完整且无敏感值。
- `PATCH /api/auth/me` 只能改显示名/邮箱；`GET /api/admin/users/{id}` 返回详情；`revoke-all` 撤销当前会话并让前端清 token。
- 现有 `auth_epoch_test.go`、`auth_jwt_test.go`、`auth_transport_test.go`、`login_limit_test.go`、`change_password_limit_test.go`、`csrf_test.go` 中依赖单账号/`auth.password_version` 的断言同步改写。
- `reset-password.sh --account <username>` 更新 `users` 并撤销会话；`--user` 仍是数据库用户参数，不能冲突。

### 11.3 前端测试

已落地（2026-12-16）：

- `user-management-view.test.mjs`：用户统计、登录审计时间范围、登录方式与详情、账户变更详情、角色名称。
- `login-page.reducer.test.mjs`：登录表单 patch、提交状态、错误清理、初始化状态检查结束。
- 2026-12-20 补充：`user-management-view.test.mjs` 新增 `user.identity_link` / `user.identity_unlink` 的详情断言（6 项用例）；Go 侧新增 `db/users_test.go` 的 `TestUserProfileValidation`、`TestAdminUpdateUserTransactional`、`TestCreateSessionCheckedRejectsChangedPassword`，`server/users_api_test.go` 的 `TestAdminUsersAPIValidatesInputAndWritesAudit`，以及 `server/auth_init_users_test.go` 的 `TestAuthInitUsersWritesSetupAuditAndNoStore`。

既定目标：

- `apiFetch`：401 清会话；403 保留会话并抛 `ForbiddenError`；`password_change_required` 跳转改密。
- `AuthProvider`：`/me` 成功、401、503 三种状态；`can()` 与侧边栏过滤。
- 用户页 reducer：搜索/过滤/分页/创建/重置/禁用状态转换。
- 登录页：用户名必填、remember 选项、强制改密跳转。
- 个人页：`PATCH /api/auth/me` 成功/403；`revoke-all` 后清 token；会话列表当前标记。
- 聊天桥接页：绑定/解绑状态、未绑定提示、operator 不显示策略审批入口。
- `npm run test:i18n`、`npm run test:auth`、`npx tsc --noEmit`、`npx biome check`、`NEXT_EXPORT=1 npx next build`。

2026-12-20 补充：`web/src/providers/_state/auth-state.test.mjs` 覆盖 AuthProvider 的 `/me` 成功、401 清身份、503 保留旧身份并暴露错误、非 Error 回退与无 token 跳过；`user-management-view.test.mjs` 新增 `loadUserDetailBundle` 的用户切换竞态/错误归属测试与 `roleChangeDiff` 能力差异测试；`web/src/app/(main)/profile/_state/profile-view.test.mjs` 覆盖当前会话直接本地退出、其他会话需确认并刷新列表。

### 11.4 手工验收

1. 全新部署：setup token 设置密码，直接进入管理员界面。
2. 已有部署升级：旧密码可登录，旧会话全部失效。
3. 创建 viewer / operator / admin 各一个，验证：
   - viewer 可以浏览任务、发现、资产等只读页面，但不能创建/控制任务、聊天、审批，也看不到系统配置和用户管理入口；
   - operator 能运行任务，并能批准任务级 ask/目标门、管理任务 scope/拦截规则；
   - operator 调用全局 allow、公司 scope、全局豁免等策略接口返回 403；
   - admin 既能执行，也能处理策略审批、系统管理和用户管理。
4. 禁用用户后，其已打开页面下一次请求/心跳被踢出。
5. 管理员重置密码后，目标用户旧会话立即失效，临时密码登录后必须改密。
6. 最后一个管理员不可禁用/降权；break-glass 不可移除。
7. 直接访问无权限 URL 显示 403，不退出登录。
8. 审计页能看到登录、失败、角色变更、禁用、重置和审批归属。
9. 聊天桥接：未绑定用户点按钮被拒绝；绑定 operator 后可审批；绑定后禁用该用户，按钮立即拒绝。
10. 目标 pin：operator 批准一次目标后，同一任务同一目标不再询问；撤销 pin 后重新询问。
11. 个人页改显示名/邮箱成功；退出所有设备后当前页面下一次请求被踢出。

Go 验证按仓库 `AGENTS.md` 在 Kali 上执行 `gofmt`、`go build ./...` 和相关测试；本机没有 Go 工具链时不要伪造通过结论。

## 12. 实施拆分

按“每一步都保持单操作员可用”拆成小 PR：

| 阶段 | 内容 | 行为变化 |
| --- | --- | --- |
| PR1 | `0048` 纯增量迁移、`users.role`、`chat_bridge_user_links`、store 扩展、数据库测试 | 无；settings 仍是登录密码来源，可单独部署/回滚 |
| PR2 | `0049` 认证切换迁移、登录改读 `users`、JWT + 服务端会话、`me`/`PATCH me`/`logout`/改密/会话撤销、旧 token 失效、CLI/脚本适配 | 单账号重新登录一次；仍只有 Suncrow 能登录；与 `0049` 同版本上线 |
| PR3 | Principal、权限位、精确公开白名单、全部路由能力标注、测试 | 所有现有用户仍是 admin，行为不变；完成非管理员角色的前置条件 |
| PR4 | 用户管理 API（含详情）+ `/system/users` + `/profile` + 登录用户名 + 导航/403 | 开放多用户和非管理员角色 |
| PR5 | 聊天桥接身份绑定 + 审批权限、SSE 权限复查、审计页、登录/改密限流、文档、CHANGELOG、i18n 收尾 | 安全与可运维性收尾 |
| PR6（可选扩展，已实施） | Microsoft Entra ID OIDC SSO、身份绑定/解绑、登录按钮、回调换票、审计、测试 | 默认关闭；不影响 PR1–PR5 的本地登录，见第 15 节 |

PR6 之后另有一次增量提交 `873d31d0 feat(auth): add read-only viewer role`（2026-12-11，迁移 `0086_users_viewer_role.sql`），在不变更角色绑定模型的前提下新增 `viewer` 只读角色；它不属于原 PR1–PR6 拆分，现行角色口径见 4.2。

PR3 是风险最高的阶段：路由权限标注必须完整。建议用测试强制：

- 生产路由不允许再使用 `perm.Authenticated`；
- 每个权限常量至少被一个路由使用；
- 每个角色的代表性允许/拒绝用例通过。

## 13. 已确认事项（2026-12-07）

> 本节是 2026-12-07 的决策记录，当时角色为 `operator` / `admin` 两角色；2026-12-11 已补充 `viewer` 只读角色，角色与数据范围的现行口径见 4.2 与 9.4。

以下决策已按评审建议确认：

1. **数据范围**：接受团队共享工作区，所有 operator/admin 能看到全部任务、发现和资产；按用户/公司隔离留到后续。
2. **审批自主度**：operator 可以处理任务级 ask/目标门，并管理任务级 scope、任务级拦截规则和目标 pin；公司 scope、全局规则/豁免仍归 admin。
3. **聊天桥接**：必须由 admin 显式绑定聊天用户与 Suncrow 用户；未绑定用户不能审批，不能保留“任何 allowlist 聊天用户都能审批”的现状。
4. **任务凭据**：`/api/tasks/{id}/credentials*` 归 `Operate`，operator 可以管理；共享工作区下 operator 能看到任务凭据，这是已接受的风险。
5. **登录方式**：本地账号始终保留；Microsoft Entra ID SSO 已作为可选扩展实现，默认关闭，不改变本地登录和 break-glass 路径。
6. **会话策略**：默认 24 小时、可勾选 7 天；v1 继续使用 localStorage bearer token，HttpOnly Cookie + CSRF 作为独立安全改造。

v2/PR6 仍需在开工前确认两点：Microsoft 账号是“管理员预创建并绑定”还是允许 JIT 自动开通；是否只允许单一租户（推荐）还是配置租户 allowlist。

## 14. 评审发现与修订记录（2026-12-07）

> 本节是 2026-12-07 的评审记录，保留当时“两角色”的上下文；其中被后续实现取代的结论（如“两角色”“SSO 未实施”）以“当前实现状态”、第 15 节和第 17 节为准。

本轮按代码现状复核了审批、目标 pin、任务作用域、聊天桥接、SSE、迁移顺序、脚本和前端认证链路。设计方向（两角色、单角色字段、服务端会话、共享工作区）成立，但有四处必须在实现前解决，否则会留下审批绕过、登录中断或“看起来生效、实际仍卡住”的问题。

### 14.1 P0：实现前必须解决

| 编号 | 发现 | 代码证据 | 修订 |
| --- | --- | --- | --- |
| P0-1 | 聊天桥接审批绕过 `ApproveTask`：任何聊天 allowlist 用户都能点 Allow/Block，审批人只记录 `kind:userID`，没有 Suncrow 用户和权限检查 | `server/chatbridge_approvals.go` 的 `bridgeApprovalPress` 只调用 `stillAllowed`；`bridgeApprover` 返回聊天平台 ID；`db/chat_bridge_approvals.go` 没有 Suncrow 用户字段 | 新增 `chat_bridge_user_links`；按下时要求绑定、用户启用、拥有 `ApproveTask`；聊天不提供策略审批；记录 `decided_by_user_id`。见 5.4、7.3 |
| P0-2 | 目标锁定不是“一次性”：批准目标请求会写入 active `target_pin`，同一任务/会话后续同目标不再询问 | `db/target_pins.go` 的 `ResolveTargetRequestWith` 调用 `writeTargetPin`；`intercept/target_gate.go` 的 `ScopePins` 读取 active pin 后直接放行 | 把目标 pin 定义为“任务/会话级持久授权”，归 `ApproveTask`；UI 明确显示“当前任务始终允许”，不要宣传成一次性。见 4.4、5.3 |
| P0-3 | SSE 心跳只校验 JWT，不校验服务端会话/用户状态/权限；会话撤销或降权后长连接仍可能继续 | `server/sharedbrowser_api.go`、`server/server.go` 的 `streamLogs`/`streamActivity`、`server/side_questions.go` 的 `sideEvents` 都只调用 `sessionOK` | 抽 `streamPrincipal(r, tok, requiredPerm)`，四类流心跳和每条事件发送前重新查服务端会话、用户状态和权限。见 4.5 |
| P0-4 | PR1 的迁移会删除 settings 密码，但 PR2 之前旧登录仍只读 settings；PR1 到 PR2 之间改密还会让提前复制的 users 哈希过期 | `server/auth.go` 的登录/`sessionOK` 仍读 `settings.auth.password_hash` 和 `auth.password_version`；最新迁移实际是 `0047` | 拆成 `0048` 纯增量迁移（保留 settings）和 `0049` 认证切换迁移（重新复制最新 settings 哈希、删除旧键、校验 admin），见 5.5、10.1、12 |

### 14.2 P1：功能/一致性缺口

| 编号 | 发现 | 修订 |
| --- | --- | --- |
| P1-1 | 任务 scope 在代码里本来就是 operator 授权：`db/task_scope.go` 的 `AddOperatorScope` 明确写 `approved_by_operator=true`；而 `SUNCROW_SANDBOX=required` 下出网需要任务 scope。原设计把“任务/公司作用域”一起归 admin，operator 仍会被卡住 | 拆分为任务 scope（`ApproveTask`/operator）和公司 scope（`ApprovePolicy`/admin）。见 4.3、4.4 |
| P1-2 | `tasks` / `conversations` 没有 owner 字段；原设计只说“共享工作区”，没有说明审批归属 | 明确任何 operator 都能操作/审批任何任务，审批历史共享；按用户归属任务是独立工程。见 4.2、9.4 |
| P1-3 | API 表缺少个人资料修改、用户详情、退出所有设备 | 增加 `PATCH /api/auth/me`、`GET /api/admin/users/{id}`、`POST /api/auth/sessions/revoke-all`。见 7.1、7.2 |
| P1-4 | `reset-password.sh` 的 `-U/--user` 已经是数据库用户参数，原设计新增 `--user <username>` 会冲突；脚本也未说明 `must_change_password` 的处理 | 目标账号改用 `--account <username>`；默认更新 `password_changed_at` 并清除 `must_change_password`，`--force-change` 才置为 true。见 6.4、10.2 |
| P1-5 | 路由矩阵漏了公司 CRUD、任务凭据、流量删除、目标 pin、任务 scope/规则、归档，以及 `/api/audit`、`/api/gc`、`/api/visibility/*`、`/api/target-gate/*`、`/api/intercept/judge*`、`/api/traffic/hooks*`、`/api/proxy-pool*`、`/api/scan/*` 等全局路由 | 已补入 4.3；PR3 必须逐条标注全部生产路由，不能只覆盖示例；`/api/audit`、`/api/gc` 至少 `SystemAdmin` |
| P1-6 | 每个已认证请求新增会话校验，原设计没有说明性能取舍 | 当前实际为两次主键查询（`GetSession` JOIN `users` 仅取禁用标记，再 `GetUserByID` 取资料与角色）；v1 不做缓存；`last_seen_at` 节流；公共 health 不对随机 token 做额外查询。见 6.3 |
| P1-7 | `0029_users.sql` 的 Unicode NFC TODO 仍未关闭 | 写入/查询前 `TrimSpace` + NFC；大小写不敏感唯一。见 5.1、9.1 |
| P1-8 | 登录失败审计可被未认证请求放大 | 依赖登录限流/按用户名聚合，限制 `auth.login_failed` 写入速率。见 9.1 |
| P1-9 | 路由守卫 cookie 固定 7 天，与会话 24 小时不一致 | `auth.setToken` 的 cookie `max-age` 与本次会话有效期一致。见 8.1 |
| P1-10 | 禁用/降权不会停止已启动的任务 | 明确写入已知限制；需要“禁用即停任务”时单独设计任务所有权和取消策略。见 9.2、9.4 |
| P1-11 | 现有认证测试依赖单账号、`auth.password_version`、固定 `Suncrow` subject | 列出需要同步改写的测试文件；PR2/PR3 必须更新。见 11.2 |
| P1-12 | 原稿把 `intercept_pending.decided_by` 当成用户名；实际它是 `human`/`rule`/`model`/`system` 类别，用户名在 `audit.approver` | 修正 5.3、9.3：类别字段不变，新增 `decided_by_user_id`；`target_pins.decided_by` 才保存用户名 |
| P1-13 | `/api/auth/me` 示例的 `permissions` 漏了 `self`，但自助路由要求 `Self` | 明确 `Self` 也作为能力返回，见 7.1 |
| P1-14 | `auth/init` 没有说明 `Suncrow` 被禁用或不是 break-glass 时如何处理 | 只允许启用中的 break-glass `Suncrow` 初始化，见 6.5 |

### 14.3 P2：收尾项

- `docs/OPS.md` 中 `rotate-secrets` 仍描述递增 `auth.password_version`；需改为撤销 `user_sessions`。
- `docs/ARCHITECTURE.md`、`README`、`INSTALL.md`、`CHANGELOG.md` 需要同步登录方式、会话、角色和升级行为。
- 登录页目前硬编码 `api.login("Suncrow", password)`；前端 PR4 必须改成用户名输入。
- `useCurrentUser` 目前从 JWT 的 `sub` 解析用户名并硬编码 `role: "operator"`；PR4 必须改为 `/api/auth/me` + `AuthProvider`。
- i18n 五个 locale、mock handler、用户页 reducer 测试按 8.5、11.3 执行。

## 15. Microsoft Entra ID SSO（已实施的可选能力）

### 15.1 结论

- **已实现为可选能力，默认关闭。** 配置 Entra 应用注册和环境变量后，`/login` 才显示 Microsoft 登录入口；本地 `Suncrow` break-glass 始终保留。
- **难度中等，不需要重写账号/会话模型。** `users.source`、`user_identities`、`user_sessions`、`Principal` 和路由权限已经与登录方式解耦；主要工作是 OIDC 客户端、身份绑定策略和前端换票。
- **适用场景**：团队已经在用 Microsoft 365 / Entra ID，希望统一登录、集中禁用、减少共享密码。2–5 人的小团队本地账号足够；10 人以上或企业环境，SSO 的价值明显。
- **不做 JIT 自动开通**：管理员必须先创建 Suncrow 用户并显式绑定 Microsoft `oid`，未绑定账号一律拒绝登录。

### 15.2 现有基础

- `users.source` 已允许 `oidc`，v1 只写 `local`。
- `user_identities(provider_id, subject)` 已存在且有 `(provider_id, subject)` 唯一约束。
- `user_sessions`、JWT 的 `sub` + `jti`、`Principal` 与登录提供方无关。
- `disabled_at`、`is_break_glass`、`must_change_password` 对本地和 SSO 账号使用同一套生命周期规则。
- `Suncrow` break-glass 本地管理员始终保留，SSO 故障时仍可恢复。

### 15.3 v2 范围

| 项目 | 决定 |
| --- | --- |
| 协议 | Microsoft Entra ID v2 OIDC，Authorization Code Flow + PKCE |
| 租户 | 单租户优先；可选配置租户 allowlist，默认拒绝其他 `tid` |
| 账号来源 | 管理员预创建并显式绑定 Microsoft `oid`；不做 JIT 自动开通，不按邮箱/UPN 自动关联 |
| 角色 | 首版仍由 Suncrow 本地分配；不做 Entra 组到角色的自动同步 |
| 本地登录 | 保留，采用**双登录**（P1-7 决策）：每个账号始终有本地用户名/密码作为备用入口；管理员创建/重置生成临时密码，绑定或解绑 Microsoft 身份都不影响本地密码；`Suncrow` break-glass 始终可用 |
| 强制改密 | 本地与 SSO 共用账号的 `must_change_password`：管理员创建/重置后，无论通过本地密码还是 Microsoft 登录，会话都先进入改密页（`/profile?required=1`），改密完成前仅允许 `perm.Self` 路由；改密本身走需要当前本地密码的 `POST /api/auth/change-password` |
| 不做 | SCIM、组同步、访客/多租户自助、JIT、按邮箱自动关联、MFA 策略托管 |

### 15.4 登录流程

1. 用户点击“使用 Microsoft 登录”，前端跳转 `GET /api/auth/oidc/microsoft/start`。
2. 服务端生成 `state`、`nonce`、PKCE `code_verifier`，写入短期（10 分钟）HttpOnly、SameSite=Lax cookie（HTTPS 请求时带 Secure，路径限定 `/api/auth/oidc/microsoft`），跳转 Microsoft 授权端点。
3. Microsoft 回调 `GET /api/auth/oidc/microsoft/callback`，服务端校验 `state`，用 `code` 换 token。
4. 校验 ID Token 的签名（JWKS）、`iss`、`aud`、`exp`、`nonce`、`tid`；`oid` 作为稳定身份，`sub` 只作为该应用的成对标识，不用邮箱/UPN 关联。
5. 按 `provider_id = microsoft:<tenant>`（tenant 小写）、`subject = oid` 查询 `user_identities`。未绑定时拒绝（`identity_not_linked`）；JIT 未实现，开启 `SUNCROW_OIDC_MICROSOFT_JIT_ENABLED` 只会使 SSO 初始化失败并被禁用。
6. 检查 `users.disabled_at`；通过后创建 `user_sessions`（SSO 会话固定 24 小时，不提供 remember 选项），签发与本地登录相同的 JWT。SSO 不跳过 `must_change_password`：待改密账号的 SSO 会话同样只允许 `perm.Self` 路由，不能借 SSO 绕过临时密码更换（双登录语义，见 21.5）。
7. 回调不把 JWT 放 URL。服务端生成 60 秒、单次使用的换票 code（保存在进程内存，同时记录目标账号当时的 `must_change_password`），重定向到 `/login/sso?code=...`；前端 `POST /api/auth/sso/exchange` 换取 JWT（响应含 `token`、`expires_at`、`must_change_password`），服务端删除 code；前端在 `must_change_password=true` 时直接跳转 `/profile?required=1`，否则跳转 `/function/tasks`。
8. 写 `auth.login` 审计，记录 `method=oidc`、`provider=microsoft`、`actor_user_id`；失败写 `auth.login_failed`（`target=microsoft`，已识别到禁用账号时 actor 为该用户，否则为 `anonymous`），不记录 token。

### 15.5 安全规则

- 绝不按 `email`、`preferred_username` 或 UPN 自动关联已有账号；只认 `(provider_id, subject)`。
- 校验 `tid` 和 `iss`；单租户应用固定 tenant，不做“任何 Microsoft 账号都能登录”。
- `state`、`nonce`、PKCE 缺一不可；回调 cookie 短期有效且单次使用。
- JWKS 按 `kid` 缓存（1 小时）并在遇到未知 `kid` 时强制刷新，支持轮换；只接受 RS256，`iss`/`aud`/`nonce` 必须匹配，`exp` 必填，校验时带 2 分钟 leeway 作为时钟偏差容忍。
- SSO 账号禁用走同一个 `disabled_at`；禁用后下一次请求/心跳即失效。
- 双登录边界（P1-7 决策）：身份绑定/解绑只写 `user_identities`，不会清空或禁用本地 `password_hash`；本地登录与 SSO 登录创建的都是同一种 `user_sessions` 会话，角色、禁用、强制改密与审计规则完全一致。目前不提供“仅 SSO、无本地密码”的账号模型，`users.password_hash IS NOT NULL` 的本地账号约束保持不变。
- `Suncrow` break-glass 不能被 SSO 配置移除或降权；SSO 配置错误不能锁死本地管理员。
- 首版不做组到角色映射；如果以后做，必须明确“组变更下一次登录生效”还是“实时生效”，不能隐式缓存。
- JIT 当前未实现且被配置开关明确拒绝；如果以后实现，必须默认 operator、限制租户、写审计。

### 15.6 配置项

| 变量 | 用途 |
| --- | --- |
| `SUNCROW_OIDC_MICROSOFT_ENABLED` | 是否显示 Microsoft 登录入口 |
| `SUNCROW_OIDC_MICROSOFT_TENANT_ID` | 单租户 GUID；拒绝 `organizations` 等多租户占位符 |
| `SUNCROW_OIDC_MICROSOFT_CLIENT_ID` | Entra 应用注册的 Application ID |
| `SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET` | 客户端密钥；当前通过环境变量注入，生产环境应使用 Docker/K8s Secret 或受控 `.env` |
| `SUNCROW_OIDC_MICROSOFT_REDIRECT_URL` | 回调地址，必须与 Entra 配置完全一致 |
| `SUNCROW_OIDC_MICROSOFT_ALLOWED_TENANTS` | 可选租户 allowlist；必须包含 `TENANT_ID`，默认拒绝其他 `tid` |
| `SUNCROW_OIDC_MICROSOFT_JIT_ENABLED` | 必须为空或 false；设为 true 时 `microsoftOIDCFromEnv` 返回错误，服务打印“Microsoft SSO disabled”后继续运行，但 SSO 不启用，避免隐式开通 |

### 15.7 工作量估算

| 工作 | 估算 |
| --- | --- |
| OIDC 客户端、回调、state/nonce/PKCE、JWKS 校验 | 1.5–2 人日 |
| 身份绑定/解绑、管理员界面、JIT 策略 | 1–2 人日 |
| 前端登录按钮、换票页、错误处理、i18n | 0.5–1 人日 |
| 配置、审计、文档、单元/集成测试 | 1–1.5 人日 |
| **首版合计** | **约 4–6 人日** |

额外选项：Entra 组到角色同步约 +2–4 人日；多租户/访客支持约 +2–3 人日；SCIM 自动开通约 +5 人日以上。

### 15.8 建议路线

1. 本地账号、服务端会话、权限矩阵和 break-glass 保持默认可用。
2. 需要统一登录时，创建单租户 Entra 应用注册，配置回调 URL 和相关 `SUNCROW_OIDC_MICROSOFT_*` 变量，再在用户详情页绑定 `oid`。
3. 首版只做单租户、管理员预创建 + 显式绑定、OIDC 登录、本地角色分配；不做组同步和 JIT。
4. 若团队规模很小且没有统一身份源，可继续只使用本地账号；SSO 不影响现有账号/会话/权限设计。

## 16. 当前实现复核与完善清单（2026-12-20）

### 16.1 结论

- 用户模块主干完整：三角色权限、本地账号、服务端会话、break-glass、强制改密、用户管理、审计导出/保留、Microsoft Entra ID OIDC 和自助账户页均已落地。
- 本轮未发现阻断上线或直接绕过认证/权限边界的 P0。
- 当前主要缺口集中在大屏自适应、异步状态一致性、临时密码与字段校验、审计完整性、SSO 与本地密码的产品边界，以及若干体验与测试收尾项。
- 复核依据包括：`web/src/app/(main)/profile/page.tsx`、`web/src/app/(main)/system/users/`、`web/src/providers/auth-provider.tsx`、`server/auth.go`、`server/users_api.go`、`server/oidc_microsoft.go`、`db/users.go` 与 `db/user_audit.go`。

### 16.2 当前能力盘点

| 能力 | 状态 | 当前实现 |
| --- | --- | --- |
| 多用户与固定角色 | 已实现 | `viewer` 只读；`operator` 可执行任务并处理任务级审批；`admin` 拥有全局策略、系统配置和用户管理权限 |
| 认证与会话 | 已实现 | 本地用户名/密码；JWT 仅携带用户 ID 与会话 ID；`user_sessions` 为会话有效性权威 |
| 强制改密与密码安全 | 已实现 | 管理员创建/重置生成一次性临时密码；`must_change_password` 限制非自助接口；改密/重置撤销会话 |
| 用户管理 | 已实现 | 用户列表、创建、编辑资料/角色、禁用/启用、重置密码、会话查看/撤销、Entra 绑定/解绑 |
| 账户变更审计 | 已实现 | 记录创建、资料、角色、禁用/启用、密码重置、会话撤销、身份绑定/解绑；支持筛选、分页、CSV 导出和保留期 |
| 登录审计 | 已实现 | 记录成功、失败、退出、改密及登录方式/设备/IP；支持账户、IP、结果和 24h/7d/全部范围筛选 |
| 自助账户页 `/profile` | 部分完善 | 可改资料、改密码、查看/撤销登录设备；大屏宽度、会话加载态和部分操作确认仍需优化 |
| Microsoft Entra ID OIDC | 已实现（可选） | 单租户、Authorization Code + PKCE、`state`/`nonce`/JWKS 校验、管理员预绑定 `oid`；不做 JIT、邮箱/UPN 自动关联或组同步 |
| break-glass 与管理员保护 | 已实现 | `Suncrow` 不可降级/删除；最后一个启用管理员、最后一个 break-glass、自身禁用/降权均有服务端保护 |
| 聊天桥接审批与 SSE 复核 | 已实现 | 聊天审批必须绑定启用中的 Suncrow 用户并校验 `ApproveTask`；SSE 在心跳和事件发送前复核会话与权限 |
| 自动化与文档 | 部分完善 | 有三类 reducer/view 单测与服务端测试；AuthProvider、个人页和用户页异步交互测试覆盖仍偏少，文档历史章节已标注为设计记录并完成三角色口径校订（第 17 节） |

### 16.3 P1：建议优先处理

实施状态（2026-12-20）：P1-1～P1-6 已实现；P1-7 已决策为「双登录」并落地（见 21.5）。实现明细与验证见第 21 节。

| 编号 | 问题 | 代码依据 | 建议与验收 |
| --- | --- | --- | --- |
| P1-1 | 账户设置页在大屏不继续伸展，且内容区较窄时可能按视口断点过早分栏 | `web/src/app/(main)/profile/page.tsx:133` 使用 `max-w-4xl`；主布局已支持 `max-w-screen-2xl` | 外层改为自适应上限（如 `max-w-screen-2xl`），桌面端使用「左：资料/密码，右：登录设备」双栏，窄屏单列；卡片和按钮 `minmax(0,1fr)`、允许换行。验收：1920px 无大片空白，768px 与侧栏展开时无横向溢出 |
| P1-2 | 用户详情弹窗切换用户时可能短暂显示上一个用户的最近活动 | `web/src/app/(main)/system/users/page.tsx:174` 先 `setDetailOpen(true)`，之后才请求审计且未先清空 `audit` | 打开前清空详情审计，详情、会话、审计并行加载；失败时显示明确空态/错误态。验收：快速连续打开不同用户不会串数据 |
| P1-3 | 创建用户、重置密码响应返回一次性临时密码，但响应未显式禁止缓存 | 设计见本文 6.4；实现见 `server/users_api.go:204`、`server/users_api.go:400` | 上述响应和 `authInit` 临时凭据响应统一加 `Cache-Control: no-store`，响应体不写日志。验收：响应头存在 `no-store`，审计/日志不出现临时密码 |
| P1-4 | 显示名、邮箱等服务端输入缺少统一长度与格式约束，主要依赖前端校验 | `server/users_api.go` 的创建、管理端更新和 `PATCH /api/auth/me` 只做 `TrimSpace`；`optionalEmail` 不做格式校验 | 在 store 或 handler 层统一校验显示名长度、邮箱格式/长度，并返回稳定 400 错误。验收：超长/非法邮箱无论从 UI 还是直接调用 API 均被拒绝 |
| P1-5 | 管理端更新角色与资料不是同一事务，审计写入也是 best-effort，无法保证“改动成功即审计成功” | `server/users_api.go:239` 先 `SetUserRole`，再单独 `UpdateUserProfile`；`auditUserChange` 忽略写审计错误 | 至少将 `user.update` / `user.role_change` 与目标用户变更放入同一事务，并明确审计失败的策略；若暂不事务化，需在运维文档中注明“审计为最终一致性”的边界。验收：数据库失败时不会出现角色已改、资料未改或审计缺失的半完成状态 |
| P1-6 | `/api/auth/me` 瞬时 503 时前端缺少明确错误态，且可能退回写死的 `Suncrow / operator` 身份 | `web/src/providers/auth-provider.tsx:37` 吞掉错误、context 的 `role` 默认为 `operator`；`web/src/hooks/use-current-user.ts:6` 提供硬编码 `Suncrow / operator` fallback；`web/src/lib/auth.ts` 的 `getCurrentUser()` 仍按 JWT `sub` 拼身份并写死 `operator`（当前无调用方）；`/profile` 在 `user` 为空时停留在 Loading | AuthProvider 暴露 `error/retry`，区分 401（退出）与 503（保留 token 并显示重试）；移除生产环境的伪身份 fallback 与遗留的 `getCurrentUser()`；验收：断开后端后页面显示可重试错误，不显示错误角色，不永久 Loading |
| P1-7 | SSO 与本地密码的产品边界尚未明确：管理端创建的用户始终有本地临时密码，绑定 Microsoft 身份不会移除本地登录能力；首次 SSO 登录仍可能被 `must_change_password` 拦截 | `server/users_api.go` 创建用户时始终写入本地密码；`db/users.go` 的 `LinkIdentity` 只写 `user_identities`；SSO 登录复用同一用户会话 | 明确选择「双登录」或「仅 SSO」：若保留双登录，文档明确本地密码是备用入口；若需要仅 SSO，需支持无本地密码账号，并调整创建/重置/强制改密/登录入口/审计流程。验收：产品决策写入文档，并有对应权限与登录测试 |

### 16.4 P2：体验与收尾项

实施状态（2026-12-20）：P2-1～P2-8 已全部实现：P2-5 的二次确认、忙碌态与角色能力变化预览，P2-6 的 SSO 配置检测/测试登录入口/绑定时间展示，P2-7 的 `auth.setup` 审计与 AuthProvider/用户页竞态/profile 会话撤销前端异步测试均已补齐。实现明细与验证见第 21 节与 21.6。

| 编号 | 问题 | 代码依据 | 建议与验收 |
| --- | --- | --- | --- |
| P2-1 | 身份绑定/解绑已写审计，但账户变更下拉筛选和详情文案未覆盖 | 服务端动作 `user.identity_link` / `user.identity_unlink`；`account-changes-panel.tsx:36` 与 `user-management-view.ts:66` 未处理 | 增加筛选项、徽标和详情文案；验收：绑定/解绑事件可按动作筛选并显示 provider/subject 摘要 |
| P2-2 | 个人页会话列表缺少加载态，首次渲染会短暂显示“没有活动会话”；退出所有设备无确认，部分撤销操作无失败提示 | `web/src/app/(main)/profile/page.tsx:233`、`:250` | 加载期间显示骨架/加载态；退出全部设备加确认；撤销按钮加忙碌态与 toast；展示会话创建时间、到期时间和 User-Agent 摘要 |
| P2-3 | 部分统计只基于“当前已加载数据”，且登录审计的摘要卡与列表角标口径不同，容易被理解为同一总数 | `users/page.tsx:113` 从已加载 `users` 计算用户统计；账户变更与登录审计列表角标（`{count} changes` / `{count} events`）使用 `events.length`，加载更多后仍是已加载数量；但登录审计顶部三个摘要卡（成功登录/失败登录/独立 IP）来自服务端 `SummarizeAuthAudit(query, ip, since)`，按筛选范围统计并刻意忽略 `result` 事件类型过滤 | 文案区分“已加载 N 条”和服务端范围汇总（如“所选范围内”）；在登录审计界面说明切换结果类型不会改变顶部摘要；验收：超过 50 条与切换 `result` 时数字口径与文案一致 |
| P2-4 | 搜索/过滤和用户详情请求缺少竞态保护；保存、重置密码等操作缺少 busy 状态 | `users/page.tsx` 的防抖请求无请求序号/AbortController；`saveDetail`、`resetPassword` 无提交中状态 | 为列表请求加序列号或 AbortController；为保存、重置、启用禁用、撤销会话统一加 busy 与错误处理；验收：快速切换筛选不会回写旧结果，重复点击不会重复提交 |
| P2-5 | 重置密码、清空会话等破坏性操作确认不足；角色变更保存前无能力变化预览 | `users/page.tsx` 的 `resetPassword` 直接调用 API 无确认；禁用/启用、撤销该用户全部会话、移除身份已用 `window.confirm`；角色模型只读展示在右侧 aside 卡片 | 重置密码（以及单会话撤销这类影响面较大的操作）补二次确认并提示影响；编辑角色时展示权限差异；验收：破坏性操作均可取消，文案明确会撤销哪些会话 |
| P2-6 | SSO 绑定仍依赖手工粘贴原始 `oid`，缺少配置连通性测试与绑定校验 | `web/src/app/(main)/system/users/page.tsx:974` 仅在配置 provider 后显示手动输入 | 保持 `oid` 作为唯一绑定依据，不放松自动关联；补充“SSO 配置检测/测试登录”入口、清晰的 provider 标签和绑定时间展示；验收：配置错误有明确诊断，绑定后重新登录流程可验证 |
| P2-7 | 文档和测试与当前实现存在漂移 | 角色口径（第 17 节）与 9.3 动作表已于 2026-12-20 对照代码校正；仍存在差异：首次初始化 `POST /api/auth/init` 未写任何审计，早期设计的 `auth.setup` 动作并未实现；前端测试集中在 `user-management-view.test.mjs`、`login-page.reducer.test.mjs`，AuthProvider、用户页异步交互与 profile 会话操作覆盖偏少；本文 8.2/8.3/8.4 已在第 18 节按当前 UI 改写 | 为首次初始化补 `auth.setup` 审计及测试（或在设计中明确不审计并说明理由）；为 AuthProvider 的 401/503、用户页切换竞态、profile 会话撤销补前端测试；后续 UI 变更同步更新 8.x |
| P2-8 | 登录时“密码校验通过”与“创建会话”不是同一原子操作，存在窄竞态（第 20 节核对发现） | `server/auth.go` 的 `loginUsers` 先 `bcrypt.CompareHashAndPassword` 通过，再调用 `db.CreateSession`；`db/users.go:649` 的 `INSERT ... SELECT ... FROM users WHERE id=$2 AND disabled_at IS NULL` 只重查禁用状态，不比对 `password_hash`。若改密或重置恰好发生在两者之间，旧密码这次登录仍会写入一个有效会话 | 让 `CreateSession` 接受校验时读到的哈希（或密码版本）并在 `INSERT ... SELECT` 里带上 `AND password_hash=$N`，插入 0 行时返回 401/409 让用户重试；或在同一事务内完成校验与会话写入。验收：并发改密与登录时不会用旧密码产生新会话 |

### 16.5 建议实施顺序

1. 先做 P1-1、P1-6：改善账户设置页自适应与认证失败体验，用户感知最直接。
2. 再做 P1-2、P1-3、P1-4、P1-5：修详情串数据、临时密码缓存、输入校验和更新/审计一致性的可靠性问题。
3. P1-7 已确认「双登录」：不引入 SSO-only 账号模型，本地密码保留为备用入口，SSO 会话同样受 `must_change_password` 约束（见 21.5）。
4. 最后批量完成 P2 的审计 UI、会话操作体验、统计口径、请求竞态和测试补齐。

上述顺序已于 2026-12-20 按 P1-1～P1-6 → P2 的顺序执行，结果见第 21 节。

验收建议沿用仓库约定：前端执行 `npx tsc --noEmit`、`npx biome check`、相关 reducer/auth 测试及 `NEXT_EXPORT=1 npx next build`；Go 侧改动在 Kali 上执行 `gofmt`、`go build ./server ./db ./cmd/...` 及对应 `server`/`db` 测试。

## 17. 文档一致性校订：三角色口径（2026-12-20）

### 17.1 复核结论

- 当前实现确实是三个固定角色：`viewer`、`operator`、`admin`，一个用户一个角色；不是两角色。依据：`server/perm/perm.go` 的 `ForRole` 与 `Viewer`/`Operator`/`All` 常量、`db/users.go` 的 `validUserRole`、`db/migrations/0086_users_viewer_role.sql` 的 `users_role_valid` 约束、`web/src/lib/types.ts` 的 `UserRole`，以及 `server/routes_test.go` 的角色矩阵测试。
- 能力集合以代码为准：`viewer = Self + View`；`operator = Self + View + Operate + ApproveTask + Workspace`；`admin = operator + ApprovePolicy + SystemAdmin + UserAdmin + C2Operate`。
- 原文档的问题不是结论错误，而是口径分裂：顶部“当前实现状态”和“本次调整”已写三角色，但正文 4.2、5.1、5.2、8.3、11.x 等规范章节仍停留在 2026-12-07 的两角色设计，读者按正文实施会漏掉 `viewer`。

### 17.2 本次校订内容

| 位置 | 校订前 | 校订后 |
| --- | --- | --- |
| 方案摘要、D3、2.1 | 固定两角色，只提 operator/admin | 固定三角色，补 `viewer` 只读定位 |
| 4.1 能力定义 | 无 `C2Operate` | 补 `C2Operate`，仅 admin 持有 |
| 4.2 固定角色 | 表与补充规则只有 operator/admin，并称“未来再增加 viewer” | 增加 `viewer` 行与只读边界说明；层级改为 `viewer` ⊂ `operator` ⊂ `admin` |
| 4.3 路由权限矩阵 | 未说明各能力对应哪些角色 | 增加能力与角色对应关系，明确 `View` 行即 viewer 可达面 |
| 4.4 / 4.5 | “两角色模型下”、能力清单缺 `C2Operate` | 改为三角色，补 viewer 与 `C2Operate` |
| 5.1 / 5.2 | 角色约束与映射只有 operator/admin | 补 `viewer`、`0086` 迁移说明与完整映射 |
| 8.3 / 8.5 / 9.x / 11.x | 角色选项、测试与验收只写 operator/admin | 补 viewer 选项、只读边界、数据库约束与验收用例 |
| 12–14 | 未标注后续增量与历史口径 | 补充 `873d31d0` 增量说明与“历史记录”提示 |
| 16.2 / 16.4 P2-7 | 称文档仍保留两角色漂移 | 角色口径已同步；剩余漂移收敛为 `auth.setup` 审计缺失与前端测试覆盖（动作命名表已在第 18 节同步） |

### 17.3 仍保留的历史内容

- 第 1、13、14 节是带日期的原始记录，保留当时“两角色”“旧单账号现状”等表述，仅增加提示，不改写历史。
- 第 13 节末尾“v2/PR6 仍需在开工前确认两点”以及第 15 节“v2 范围”“除非显式开启 JIT”等措辞属于实现前或实现初期的记录；SSO 的实际已实施边界（单租户、预绑定、JIT 配置为 true 会拒绝启动）以顶部“当前实现状态”和 16.2 为准。
- 第 16.3 / 16.4 的 P1/P2 项是当时仍待处理的实现问题，与角色数量无关；2026-12-20 实施后已全部关闭，见第 21 节；其中 P1-7 的 SSO/本地密码边界已决策为「双登录」并落地，见 21.5。

### 17.4 后续维护约定

- 角色或能力变更时，同步更新四处：`server/perm/perm.go`、`db/users.go` 与迁移约束、前端 `UserRole` 与角色选项、本文“当前实现状态”+ 4.2 + 5.2 + 17 节。
- 新增角色必须在 `server/routes_test.go` 的角色能力矩阵中补允许/拒绝用例，并在 11.2、11.4 增加对应验收项。
- 带日期的评审/决策章节只追加不覆写；现行口径集中写在顶部“当前实现状态”、第 16、17 节。

## 18. 文档与代码二次复核（2026-12-20）

### 18.1 复核范围

本轮逐项对照了 `server/auth.go`、`server/users_api.go`、`server/audit_export.go`、`server/audit_retention.go`、`server/oidc_microsoft.go`、`server/principal.go`、`server/routes.go`、`server/session_gc.go`、`db/users.go`、`db/user_audit.go`、`reset-password.sh`、`scripts/rotate-secrets.sh`、`web/src/app/(main)/system/users/`、`web/src/app/(main)/profile/page.tsx`、`web/src/app/(main)/_components/account-menu.tsx`、`web/src/navigation/sidebar/sidebar-items.ts`、`web/src/components/require-permission.tsx` 等实现文件，并修正下列不准确或遗漏的描述。

### 18.2 已修正的不准确与遗漏

| 位置 | 原文描述 | 代码事实（本轮修正） |
| --- | --- | --- |
| 6.4 / 9.1 | 临时密码“20 位随机、排除易混淆字符”；重置响应“写入 `Cache-Control: no-store`” | `temporaryPassword()` 用 `crypto/rand` 取 16 字节后 `base64.RawURLEncoding`，得到 22 位含大小写字母/数字/`-`/`_` 的密码，不排除易混淆字符；创建/重置响应当前**未设置** `Cache-Control: no-store`（保留为 16.3 P1-3 待办） |
| 6.4 / 9.3 / 15.4 | 审计动作写作 `auth.password.change`、`auth.login.failed`、`auth.session.revoke`、`user.profile.update`、`user.role.change`、`user.password.reset`、`auth.setup` 等 | 实际写入的常量是 `auth.password_change`、`auth.login_failed`、`user.session_revoke`、`user.sessions_revoke_all`、`user.sessions_revoke_others`、`user.profile_update`、`user.role_change`、`user.reset_password`、`user.identity_link`、`user.identity_unlink`；9.3 已按代码重写。`auth.setup` 并未实现（`POST /api/auth/init` 不写审计），改列为 16.4 P2-7 的待办 |
| 9.3 | 登录失败“`actor_type='system'`” | `db.RecordUserAudit` 对所有用户/认证/聊天桥接事件统一写 `actor_type='user'`；本地密码登录失败写 `actor_id='anonymous'`、`actor_user_id=NULL`，即使已定位到被禁用账号也是如此；Microsoft SSO 失败在已定位到账号（如 `account_disabled`）时 actor 记为该用户。范围校正见第 20 节 |
| 7.2 | 管理接口缺 `/api/admin/users/{id}/identities`（POST/DELETE）与 `/api/admin/auth-audit`；所有管理接口“并写入用户审计”；“角色为空”返回 400 | 已补全两个接口和查询参数、导出响应头、CSV 列与公式转义；读操作（列表/详情/会话/审计查询/导出）不写审计；创建用户时 `role` 为空默认 `operator`，只有更新接口传入空角色才返回 400 |
| 7.1 / 7.2 错误语义 | `/api/auth/status` 只写“是否已初始化”；`/api/auth/me` 示例权限顺序错；401 含“密码错误” | `auth/status` 还返回 `sso.microsoft`；`/api/auth/me` 的权限按 `perm.List` 声明顺序返回 `["self","view","operate","approve_task","workspace"]`；改密时旧密码错误是 403，登录用户名/密码错误才是 401；管理员修改自己的角色返回 409，用户名/身份冲突也是 409 |
| 6.6 | `must_change_password` 仅允许 `GET /api/auth/me`、logout、change-password、sessions* | 规则是“只允许 `perm.Self` 路由”，还包括 `PATCH /api/auth/me`、`POST /api/auth/sessions/revoke-others`、`POST /api/auth/sessions/revoke-all`；SSE 也在 `streamPrincipal` 中拒绝 |
| 6.2 | “只接受 HS256，继续校验 `iss` / `aud`” | `parseSessionJWT` 对 `iss`/`aud` 是“存在时校验”；当前新签发的 token 均带 `suncrow` / `suncrow-api` |
| 8.2 | 用户管理入口名为“用户”；`/profile` 入口在“左下角用户菜单”；403 卡片显示“所需角色” | 侧边栏标题为“用户管理（User management）”，`id: users`、`permission: user_admin`；`/profile` 入口在**顶栏右上角** `AccountMenu`（头像触发器，菜单含账户设置、修改密码、退出登录）；403 卡片显示当前角色和所需**权限键**；旧 `/system/login-audit` 不在侧边栏，只做兼容跳转 |
| 8.3 | 描述为筛选栏 + 表格 + 点击行打开“右侧详情 Sheet”，角色保存前显示能力变化 | 当前页面为 `PageHeader` + 三个 Tabs（用户 / 账户变更 / 登录审计）；“用户” Tab 含 4 个统计卡片、表格 Card、右侧 aside 三张说明卡；详情是 `max-w-4xl` 的 **Dialog 弹窗**，含账户信息、账户操作、Microsoft Entra ID 绑定/解绑、活动会话、最近活动；新建用户默认 `Operator`；重置密码**无二次确认**；禁用/启用、撤销全部会话、移除身份有 `window.confirm` |
| 8.4 | 强制改密时“只显示安全区块且不可关闭” | `/profile` 始终渲染资料、修改密码、已登录设备三张 Card；`required=1 && mustChangePassword` 只是顶部多一条提示横幅，真正阻止其他功能的是服务端 `must_change_password` 拦截与 `apiFetch` 的 `password_change_required` 跳转 |
| 9.2 | “最后一个管理员不能把自己改成非 admin”；“角色修改在事务中完成，并与审计写入同一事务” | 管理端不允许任何人修改自己的角色（409，包括普通 admin），不只是最后一个管理员；角色修改与审计同一事务目前**未实现**（先 `SetUserRole` 再 `UpdateUserProfile`，审计 best-effort），已在 9.2 标明并指向 16.3 P1-5 |
| 15.4 / 15.5 / 15.6 | “除非显式开启 JIT”“JIT 开通必须默认 operator”；JIT 开关“拒绝启动 SSO”；回调 cookie 固定带 Secure | 当前没有 JIT：设置 `SUNCROW_OIDC_MICROSOFT_JIT_ENABLED=true` 后 `microsoftOIDCFromEnv` 返回错误，服务打印 “Microsoft SSO disabled” 后继续运行，仅 SSO 被禁用；`Secure` 仅在 HTTPS 请求时设置，state cookie TTL 10 分钟；SSO 会话固定 24 小时 |
| 9.4 | 未提及 SSO 换票状态 | 新增已知限制：一次性 SSO exchange code 存在进程内存（60 秒、单次使用、容量上限），多实例或重启会丢失未兑换 code |
| 5.4 / 5.5 | 以现在时描述改造前缺陷；称“当前最新迁移是 0047” | 改为“改造前”的历史描述；迁移说明注明第 18 节核对当时仓库已到 `0141_asset_ref_merge.sql`（`0048`/`0049`/`0086` 均已落地），当前状态见顶部说明与 5.5 |

### 18.3 已核实与代码一致的关键点

- 三角色能力集合、`users.role` 约束、`validUserRole`、路由矩阵测试，以及与 `viewer` 相关的只读边界。
- 会话策略：默认 24 小时、`remember` 7 天、`last_seen_at` 最多每 5 分钟更新一次、过期会话启动时及每小时清理、撤销但未过期的会话保留到过期。
- 改密保留当前会话并撤销其他会话；管理员重置、禁用、用户自助“退出所有设备”都在同一事务/操作中撤销对应会话；强制改密放行 `Self` 路由并对其余 API 返回 403 `password_change_required`。
- 审计导出：列表与导出共用筛选解析、单次最多 10,000 条、`X-SUNCROW-Audit-Exported`/`X-SUNCROW-Audit-Truncated`、`Cache-Control: no-store`、8 列 CSV、公式前缀转义。
- 审计保留期：`SUNCROW_USER_AUDIT_RETENTION_DAYS` 取 0–36,500，0/未设置关闭，启动时及每日清理，仅清理 `user.*`/`auth.*`。
- SSO：单租户、`provider_id = microsoft:<小写 tenant>`、`subject = oid`、state/nonce/PKCE S256、JWKS 缓存、换票 code 60 秒单次使用、`POST /api/auth/sso/exchange` 响应带 `no-store`、JIT 启用即拒绝初始化 SSO。
- 聊天桥接：绑定目标必须存在且未禁用；`can_approve = !disabled && ApproveTask`；解绑不改 allowlist，但审批按钮一律拒绝；绑定/解绑写 `chat_bridge.link` / `chat_bridge.unlink`。

### 18.4 复核后仍需跟进的项

- 16.3 的 P1-1 至 P1-7 均仍成立：`profile` 的 `max-w-4xl`、详情切换串数据、临时密码响应缺 `no-store`、显示名/邮箱缺统一服务端校验、角色/资料更新与审计非事务、`/api/auth/me` 503 错误态与伪身份 fallback、SSO/本地密码边界待决策。
- 16.4 的 P2 项除“9.3 动作表命名漂移”和“8.x UI 描述过期”已在本轮修正外，其余（身份绑定/解绑审计 UI 未覆盖、个人页会话加载态与确认、统计口径、请求竞态与 busy 状态、重置密码确认/角色能力预览、SSO 绑定体验、`auth.setup` 审计缺失与前端测试覆盖）仍待处理。
- 后续修改用户模块 UI 或审计动作时，同步更新 8.2–8.4、9.3 与第 18 节，避免文档再次落后于实现。

## 19. 文档与代码核对（第三轮，2026-12-20）

### 19.1 本轮修正

| 位置 | 原描述 | 代码事实（本轮修正） |
| --- | --- | --- |
| 4.5 / 6.3 / 9.4 / 14 P1-6 | “每个已认证请求做一次按主键的 `user_sessions JOIN users` 查询” | 实际是一次认证做**两次主键查询**：`principalFromClaims` 先调用 `GetSession(jti)`（该 SQL 按主键 `JOIN users`，只取会话字段和 `users.disabled_at IS NOT NULL`），再调用 `GetUserByID(userID)` 取最新资料与角色。文档已改为两次查询的准确描述，性能取舍（每次请求两次主键查询、无缓存）不变 |
| 16.4 P2-3 | 笼统称“用户列表统计、账户变更/登录审计事件数只统计当前已加载数据，面板使用 `events.length`” | 拆分口径：用户列表 4 个统计卡基于已加载 `users`；账户变更/登录审计列表右上角的 `{count} changes`/`{count} events` 使用已加载 `events.length`（“加载更多”不会变成服务端总数）；但登录审计顶部三个摘要卡来自服务端 `SummarizeAuthAudit`，按 `query`/`ip`/`since` 聚合，并**有意忽略 `result` 事件类型过滤**（切换成功/失败/退出/改密时顶部成功/失败/独立 IP 数字保持不变）。已改写 P2-3，建议 UI 明确区分“已加载条数”与“所选范围内汇总” |
| 8.5 Mock | 写“再提供 operator / viewer mock”但未说明现状 | 补充当前状态：mock 的 `/api/auth/me` 固定返回 `mockUsers[0]`（admin），尚无 operator / viewer 身份切换；仅作为设计目标列出，避免误以为已可演示 403/只读视图 |
| 8.1 / 16.3 P1-6 | 称“不再从 JWT 明文解析角色，也不再硬编码 `operator`” | `AuthProvider` 的 `role` 在 `user` 为空时仍默认 `operator`，`useCurrentUser` 仍有 `Suncrow / operator` fallback，`web/src/lib/auth.ts` 还保留了虽然当前无调用方、但仍按 JWT 解析并写死 `operator` 的 `getCurrentUser()`；已在这两处标注为遗留项并纳入 P1-6 |
| 4.2 | 仍写“最后一个管理员不能把自己改成非 `admin`” | `adminUpdateUser` 对任何 `p.User.ID == id && role != 当前角色` 的请求都返回 409，即任何用户（含非最后一个 admin）都不能改自己的角色；已与 9.2 对齐 |
| 8.3 | 手动绑定写成“Provider、Microsoft object ID (oid)”两个输入项 | 实际 Provider 只是只读文本（`microsoft_provider_id`），表单只有 oid 输入框和“绑定身份”按钮；已改写 |

### 19.2 本轮抽查确认一致的点

- 已核实 6.1 的登录行为：按 IP 限流（10 次/分钟窗口，超过后 1 分钟起、翻倍、封顶 15 分钟、10000 条上限）、按规范化用户名的渐进退避（5 次失败/15 分钟窗口，2 秒起、翻倍、封顶 5 分钟、10000 条上限）；未知用户用 `dummyPasswordHash` 做一次 bcrypt 比较；密码正确但禁用返回 403。
- 11.2 列出的服务端测试文件 `auth_epoch_test.go`、`auth_jwt_test.go`、`auth_transport_test.go`、`login_limit_test.go`、`change_password_limit_test.go`、`csrf_test.go` 均存在；11.3 的 `user-management-view.test.mjs`、`login-page.reducer.test.mjs` 均存在。
- 4.4 的目标门等待上限 `DefaultTargetWaitBound = 300s`、内置 `ask` 规则默认 `timeout_seconds = 600` 且超时动作 `deny`，与文档一致。
- `GetSession` 的 SQL 已包含 `users.disabled_at` 判断，`principalFromClaims` 仍会再次检查 `user.DisabledAt` 并读取最新角色，因此降权/禁用/撤销在下一次请求立即生效的语义成立，只是查询次数是两次而非一次 JOIN。
- 聊天桥接 `chatBridgeLinkSet` 校验目标用户存在且未禁用（404/409），`chatBridgeLinksList` 同时返回 allowlist 内和已不在 allowlist 的历史绑定并计算 `can_approve`，与 5.4/7.3/9.4 一致。
- 审计导出与保留期的实现细节（分页 500、单次上限 10,000、`X-SUNCROW-Audit-Exported`、`X-SUNCROW-Audit-Truncated`、`no-store`、公式转义、36,500 天上限）与第 16、18 节描述一致。

### 19.3 结论

本轮未发现新的权限绕过或阻断性问题，主要是把“实现细节过度简化”的描述校准到代码现状。当前仍待处理的实现项继续以 16.3（P1-1 至 P1-7）与 16.4（P2 列表，其中 P2-3 已补充口径说明，P2-8 为第 20 节新增）为准。

## 20. 最终核对（第四轮，2026-12-20）

### 20.1 结论

- 用户模块的权限模型、认证会话、管理接口、审计导出、SSO 与管理 UI 描述已与当前代码一致到字段/状态码级别；未发现新的权限绕过、越权或阻断性缺陷。
- 确认“admin 可以调整其他 admin 的角色”是有意保留且自洽的设计：提权与降权对称（把普通用户升为 admin，之后也能降回 operator/viewer）；约束集中在“不能改自己”“不能降级/禁用最后一个启用 admin”“break-glass 永远是 admin”；降权不撤销会话但下一次请求立即按新角色裁决，且不回滚其当 admin 期间的操作，留下 `user.role_change` 审计。
- 并发互降由 `db/users.go` 的 `pg_advisory_xact_lock(userAdminMutationLock)` 串行化，加上“至少保留一个启用 admin”的事务内计数校验，不会出现两个请求同时成功导致零 admin。
- 仍待处理的实现项不变，见 16.3（P1-1 至 P1-7）与 16.4（P2-1 至 P2-8）。

### 20.2 本轮修正

| 位置 | 原描述 | 代码事实（本轮修正） |
| --- | --- | --- |
| 9.3 / 18.2 | 把 `auth.login_failed` 的 actor 一概写成 `anonymous`、`actor_user_id=NULL`，“即使已定位到被禁用账号” | 只对**本地密码登录**成立（`server/auth.go` 的 `loginUsers` 失败分支都传 `nil, "anonymous"`）。**Microsoft SSO** 在回调中识别到账号后（`account_disabled`、`session_failed`、`exchange_failed`）把 `actor_id`/`actor_user_id` 记为该用户，其余原因（`provider_error`、`state_missing/invalid`、`code_missing`、`token_invalid`、`identity_not_linked`）才记 `anonymous`；与 15.4 第 8 步一致 |
| 6.1 第 5 步 | 写“在同一事务/原子语句中：重新确认用户未禁用且密码哈希仍是刚才验证的那一个” | `db.CreateSession` 的 `INSERT ... SELECT ... FROM users WHERE id=$2 AND disabled_at IS NULL` 只在写会话前重查禁用状态，**不**比对 `password_hash`；`MarkUserLogin` 也是独立语句。已改写为分步事实并列为 16.4 P2-8 |
| 15.5 JWKS 条 | “允许少量时钟偏差，但不能放宽 `exp`/`nbf` 校验” | `verifyIDToken` 使用 `jwt.WithLeeway(2*time.Minute)`，即 `exp`/`iat` 校验本身带 2 分钟容忍；同时要求 `exp` 必填、只接受 RS256、校验 `iss`/`aud`/`nonce`/`tid`，JWKS 缓存 1 小时、未知 `kid` 强制刷新 |
| 4.2 / 20.1 | 只写了“不能改自己的角色”，未说明 admin 对他人（含另一个 admin）的角色调整语义 | 补充提权/降权对称、只保护 `Suncrow` 与最后一个启用 admin、降权不撤销会话但即时生效、不回滚既有操作、写 `user.role_change` 审计 |

### 20.3 本轮抽查确认一致的点

- 路由注册（`server/server.go`）与 7.1/7.2/7.3：`/api/auth/*`、`/api/auth/oidc/microsoft/{start,callback}`、`/api/auth/sso/exchange`、`/api/admin/users*`、`/api/admin/audit*`、`/api/admin/auth-audit*`、`/api/chat-bridges*` 的方法、路径与 `perm.Self`/`perm.Public`/`perm.UserAdmin`/`perm.SystemAdmin` 标注一致；没有删除用户的接口。
- 5.5 与迁移：`0048_user_management.sql`（增量字段、`auth.roles_backfilled_v1` 标记、`lower(username)='suncrow'` 置 break-glass admin、审计/审批列、`chat_bridge_user_links`）、`0049_auth_users_cutover.sql`（复制哈希、删旧 settings 键、无启用 admin 时 `RAISE EXCEPTION`）、`0086_users_viewer_role.sql`（`users_role_valid` 放宽为三角色）与文档描述一致。
- 7.2 限额与返回：用户列表默认 50/最大 200、用户审计默认 100、登录审计默认 50/最大 200；创建用户 201 + 一次性临时密码、重置密码 200 + `must_change_password`、启用/撤销单会话/解绑身份 204、撤销全部会话 200 `{revoked}`，与文档一致。
- 6.4/6.5/6.6：`authStatus` 用 `HasLocalPassword`（任意 `source='local'` 且 `password_hash IS NOT NULL`）；`authInit` 只允许未初始化 + setup token + `InitializeBreakGlassPassword`；`authLogout` 撤销当前会话返回 204；`ResetUserPassword` 在同一事务内更新哈希、置强制改密并撤销该用户全部会话；`ChangeUserPassword` 保留当前会话、撤销其他会话。
- 6.1 限流：`loginUsers` 先 IP 限流再按用户名退避；未知用户/无密码/密码错误统一 401，密码正确但禁用 403；本地登录失败审计 `reason` 与 `method=password` 一致。
- 15.x OIDC：`microsoftOIDCFromEnv` 校验 tenant/client 为 GUID、redirect 必须是 `/api/auth/oidc/microsoft/callback` 且 HTTPS（或 loopback http）、`ALLOWED_TENANTS` 必须含 `TENANT_ID`、`JIT_ENABLED=true` 直接报错；`verifyIDToken` 固定 RS256，`iss`/`aud`/`exp`/`iat`/`tid`/`nonce`/`oid` 校验齐全；state cookie 为 HS256 签名、10 分钟、HttpOnly、SameSite=Lax、路径 `/api/auth/oidc/microsoft`，回调入口即清除；换票 code 60 秒、单次使用、上限 2048；SSO 会话固定 24 小时。
- 8.3/11.3：`web/src/app/(main)/system/users/page.tsx` 中 `resetPassword` 无确认，禁用/启用、撤销全部会话、移除身份用 `window.confirm`；`user-management-view.test.mjs` 位于 `web/src/app/(main)/system/users/_state/`。

### 20.4 尚存问题

- 无新增 P0/P1；新增的低风险项是 16.4 P2-8（登录密码校验与会话创建之间的窄竞态）。
- 16.3 的 P1-1 至 P1-7 与 16.4 的 P2-1 至 P2-8 均仍按原优先级待处理；文档层面未再发现与代码不一致的表述。

## 21. 实施记录：第 16 节清单落地（2026-12-20）

### 21.1 落地结果

| 编号 | 状态 | 实现摘要 |
| --- | --- | --- |
| P1-1 | 已实现 | `/profile` 外层改为 `max-w-screen-2xl`；`xl` 及以上双栏（左：资料 + 修改密码，右：已登录设备），窄屏单列；卡片/按钮使用 `minmax(0,1fr)` 并允许换行。 |
| P1-2 | 已实现 | 用户详情打开时并行请求详情、会话列表与最近 20 条审计，全部成功且 `detailSeq` 仍为最新时才统一写入状态并打开弹窗；用户列表的 `load` / `loadMore` 也加了 `listSeq` 防旧响应覆盖。 |
| P1-3 | 已实现 | `POST /api/admin/users`（含临时密码）、`POST /api/admin/users/{id}/reset-password`、`POST /api/auth/init`（含旧 `authHashKey` 兼容分支 `authInitSettings`）响应均设置 `Cache-Control: no-store`；测试 `TestAdminUsersAPIValidatesInputAndWritesAudit`、`TestAuthInitUsersWritesSetupAuditAndNoStore` 覆盖响应头。 |
| P1-4 | 已实现 | `db/users.go` 新增 `DisplayNameMaxChars=128`、`EmailMaxChars=254`、`validDisplayName`、`validEmail`（`net/mail` 解析且必须是裸地址），`CreateUser`、`UpdateUserProfile`（含管理端更新与 `PATCH /api/auth/me`）统一校验，非法输入返回 `ErrUserInvalid`，handler 映射为 400。 |
| P1-5 | 已实现 | 新增 `db.AdminUserUpdate` 与 `db.AdminUpdateUser`：事务内 `pg_advisory_xact_lock(userAdminMutationLock)` → `SELECT ... FOR UPDATE` → 自改角色校验（`ErrSelfRoleChange`，优先返回）→ break-glass → 最后一个启用管理员 → 单条 `UPDATE` → 经 `recordUserAudit` 在同一事务写 `user.update`，角色变化追加 `user.role_change`；失败整体回滚且不写审计。`adminUpdateUser` 映射 `ErrUserInvalid`→400、`ErrSelfRoleChange`/`ErrLastAdmin`/`ErrBreakGlassAdmin`→409、用户不存在→404，并记录操作者 ID 与 `remote_addr`。 |
| P1-6 | 已实现 | 删除 `web/src/lib/auth.ts` 的 `getCurrentUser()`；`AuthProvider` 的 `role` 未加载时为 `null` 并暴露 `error` 与 `refreshMe()`，401 清 token 直接返回，其他失败保留旧身份并展示可重试错误；`useCurrentUser` 返回 `CurrentUser \| null`，移除写死的 `Suncrow / operator` 占位；`AccountMenu` 在无用户时渲染禁用占位头像；`RequirePermission` 错误态提供“重试”并把未知角色显示为“未知”；`/profile` 在无用户且有错误时显示“无法加载账户信息”与重试。 |
| P1-7 | 已实现（双登录） | 产品决策：保留本地用户名/密码作为备用入口，不引入 SSO-only 账号；绑定/解绑 Microsoft 身份不影响本地密码；SSO 会话同样受 `must_change_password` 约束；`POST /api/auth/sso/exchange` 响应增加 `must_change_password`，前端 SSO 换票页据此直接跳转 `/profile?required=1` 或 `/function/tasks`；`db/users_test.go` 断言绑定身份后本地密码哈希保持不变，`server/oidc_microsoft_test.go` 新增换票响应与 `no-store` 用例。详见 21.5。 |
| P2-1 | 已实现 | 账户变更面板 `ACTION_FILTERS` 与 `eventMeta` 增加 `user.identity_link` / `user.identity_unlink`（徽标、图标）；`accountAuditDetailText` 输出 `Microsoft identity linked/unlinked: provider · subject`（解绑读取 `before`），并在 `user-management-view.test.mjs` 补断言。 |
| P2-2 | 已实现 | `/profile` 已登录设备：加载骨架、错误与重试、单个会话与全部设备/其他设备的忙碌态、非当前会话撤销确认、退出全部设备确认与错误处理、toast 反馈，并显示会话创建时间与到期时间。 |
| P2-3 | 已实现 | 账户变更与登录审计列表角标改为“已加载 {count} 条”；登录审计摘要卡下方注明顶部数字按账户、IP、时间范围聚合且忽略事件类型筛选；用户列表 4 张统计卡保持“当前视图”口径。 |
| P2-4 | 已实现 | 用户列表与详情、两个审计面板均加请求序号防竞态；`saveDetail`、`resetPassword`、`toggleDisabled`、`revokeSession`、`unlinkIdentity` 增加独立忙碌态、按钮禁用、重复提交拦截与 `finally` 复位。 |
| P2-5 | 已实现 | 重置密码与单会话撤销新增 `window.confirm`（提示影响范围），撤销单会话新增成功 toast；保存/重置/启用禁用/撤销/解绑均加忙碌态。编辑角色时在表单内显示权限差异预览：`roleChangeDiff` 基于与 `server/perm/perm.go` 同步的 `ROLE_CAPABILITIES` 计算新增/移除的能力，`capabilityLabel` 负责 i18n，并提示“下一次请求生效、不会登出现有会话”；`user-management-view.test.mjs` 的 `roleCapabilities and roleChangeDiff mirror the server permission sets` 覆盖。 |
| P2-6 | 已实现 | 新增 `GET /api/admin/sso/microsoft/status`（`perm.UserAdmin`，`server/sso_status.go`）：返回配置摘要（不含 client secret）、启动期配置错误、`discovery_ok`/`signing_keys_ok`，由 `microsoftOIDC.probe` 绕过缓存实时探测 discovery 与 JWKS（10 秒超时，`no-store`）；用户详情 Microsoft 卡片显示 provider 标签与绑定时间（`Linked at {time}`），新增“检测 SSO 配置”按钮（卡片内展示通过/失败原因并 toast）和“测试 SSO 登录”入口（新窗口打开 `/api/auth/oidc/microsoft/start`）；`server/sso_status_test.go` 覆盖未配置/启动配置错误、健康探测、密钥端点失败与不泄露 secret。 |
| P2-7 | 已实现 | `POST /api/auth/init` 成功后写 `auth.setup` 审计（actor 为该 break-glass 用户，`after` 含 `result`、`method=password`、`user_agent`），新增 `server/auth_init_users_test.go`；登录审计面板为 `auth.setup` 增加“已设置初始密码”徽标；`user-management-view.test.mjs` 补充身份事件详情断言。前端异步测试：新增 `web/src/providers/_state/auth-state.ts` 与 `auth-state.test.mjs`（401 清身份、503 保留旧身份并暴露可重试错误、无 token 跳过 `/me`），`user-management-view.test.mjs` 新增 `loadUserDetailBundle` 用户切换竞态/错误归属测试，新增 `web/src/app/(main)/profile/_state/profile-view.ts` 与 `profile-view.test.mjs`（当前会话直接本地退出，其他会话需确认并刷新列表）；`AuthProvider` 与 `/profile` 改为调用这些模块。 |
| P2-8 | 已实现 | `db.CreateSessionChecked` 在 `INSERT ... SELECT ... FROM users WHERE id=$2 AND disabled_at IS NULL AND password_hash=$6` 中原子校验密码哈希未变；`newUserSession` 在本地密码登录传入刚校验的哈希（SSO 传空串走原 `CreateSession`）；插入 0 行区分 `ErrUserDisabled` / `ErrUserCredentialsChanged`，后者记 `auth.login_failed`（`reason=credentials_changed`）并返回 401；`db/users_test.go` 的 `TestCreateSessionCheckedRejectsChangedPassword` 覆盖。 |

### 21.2 主要改动文件

- 后端：`db/user_audit.go`（`userAuditExecer` + `recordUserAudit` 支持事务内写审计）、`db/users.go`、`server/users_api.go`、`server/auth.go`、`server/oidc_microsoft.go`（含 `probe` 与缓存拆分）、`server/sso_status.go`（SSO 诊断接口）、`server/server.go`（诊断路由与启动配置错误记录）。
- 后端测试：`db/users_test.go`、`server/users_api_test.go`、`server/auth_init_users_test.go`、`server/oidc_microsoft_test.go`、`server/sso_status_test.go`。
- 前端：`web/src/lib/auth.ts`、`web/src/lib/api.ts`、`web/src/lib/types.ts`、`web/src/providers/auth-provider.tsx`、`web/src/providers/_state/auth-state.ts` 及其测试、`web/src/hooks/use-current-user.ts`、`web/src/app/(main)/_components/account-menu.tsx`、`web/src/components/require-permission.tsx`、`web/src/app/(main)/profile/page.tsx`、`web/src/app/(main)/profile/_state/profile-view.ts` 及其测试、`web/src/app/(main)/system/users/page.tsx`、`web/src/app/(main)/system/users/_components/account-changes-panel.tsx`、`web/src/app/(main)/system/users/_components/login-audit-panel.tsx`、`web/src/app/(main)/system/users/_state/user-management-view.ts` 及其测试、`web/src/app/(auth)/login/sso/page.tsx`。
- 文案：`web/src/i18n/locales/{fr,pt-BR,tr,vi,zh-CN}.json` 累计新增键（无障碍/确认/忙碌态、会话时间、身份事件、统计口径说明、角色能力标签、SSO 诊断文案等），当前每个词典 6034 条。

### 21.3 验证记录

- Go（Kali，Go 1.26.12）：`gofmt -l` 无输出；`go build ./db ./server ./cmd/...` 通过；`go test ./db` 与 `./server` 相关用例（`TestUserProfileValidation`、`TestAdminUpdateUserTransactional`、`TestCreateSessionCheckedRejectsChangedPassword`、`TestAdminUsersAPIValidatesInputAndWritesAudit`、`TestAuthInitUsersWritesSetupAuditAndNoStore`、`TestAdminMicrosoftSSOStatusUnconfigured`、`TestAdminMicrosoftSSOStatusProbesDiscoveryAndKeys`、`TestMicrosoftOIDC*`、`TestSSOExchangeCodeIsOneTime`、`TestAuthSSOExchangeReturnsMustChangePassword`、`TestRoleCapabilityMatrix`、`TestRequirePermRoleMatrix` 等）通过。
- 前端（`web/`）：`node scripts/check-i18n.mjs` 通过（5536 个字面量 + 127 个动态键，五个词典各 6034 条）；`scripts/i18n.test.mjs` 11 项 + `scripts/auth.test.mjs` 43 项通过；`src/**/_state/*.test.mjs`、`src/lib/reducers/*.test.mjs`、`src/lib/utils.test.mjs` 共 155 项通过（含 `user-management-view.test.mjs` 9 项、`auth-state.test.mjs` 6 项、`profile-view.test.mjs` 2 项）；`tsc --noEmit` 通过；对改动文件运行 `biome check` 无格式错误，仅剩既有 `types.ts` 的 `noExplicitAny` 警告与 `useSortedClasses` 提示；`NEXT_EXPORT=1 next build` 静态导出成功。

### 21.4 后续维护

- 第 16 节 P1/P2 清单已全部关闭（P1-7 双登录见 21.5，P2-5/P2-6/P2-7 收尾见 21.6）。
- 第 18～20 节是带日期的历史核对记录，其中“仍待处理”的表述以本节实施结果为准；第 16.3/16.4 表本身保留原始问题描述与验收标准，状态以两节开头的实施状态说明为准。
- 后续变更用户模块 UI、审计动作、角色能力或 SSO 配置时，同步更新 4.x、7.2、8.x、9.3、15.x 与本节。

### 21.5 P1-7 决策落地：双登录（2026-12-20）

决策：**双登录**。本地用户名/密码与 Microsoft Entra ID SSO 是同一账号的两种登录方式，本地密码永久保留为备用入口；不实现“仅 SSO、无本地密码”的账号模型，也不改动 `users.source='local'` 才能带 `password_hash` 的 `users_password_local_only` 约束。

语义与实现：

- 账号生命周期：管理员创建用户仍生成一次性本地临时密码；绑定/解绑 Microsoft 身份只写 `user_identities`，不清空、不禁用本地密码。`Suncrow` break-glass 本地账号继续作为应急入口。
- 会话与权限：本地密码登录（`newUserSession(..., user.PasswordHash)`）与 SSO 登录（`newUserSession(..., "")`）创建同一种 `user_sessions` 会话，签发同一种 JWT；角色、禁用、会话撤销、强制改密均由服务端按同一套规则裁决，不因登录方式不同而放宽。
- 强制改密：`must_change_password` 属于账号而非某种登录方式。管理员创建/重置后，首次通过 SSO 登录也会命中 `principal` 的 `must_change_password` 拦截（除 `perm.Self` 外返回 403 `password_change_required`），必须先用管理员发放的临时本地密码完成改密，之后本地与 SSO 两种方式都可正常使用；这避免 SSO 成为绕过临时密码更换的旁路。
- SSO 换票：`ssoExchange` 增加 `MustChangePassword` 字段，回调生成换票 code 时记录目标用户当时的 `must_change_password`；`POST /api/auth/sso/exchange` 返回 `{token, expires_at, must_change_password}`（继续保持 `Cache-Control: no-store`）；`/login/sso` 前端页据此在待改密时直接跳转 `/profile?required=1`，不再先进入 `/function/tasks` 再由 403 弹回。
- 测试：`server/oidc_microsoft_test.go` 的 `TestSSOExchangeCodeIsOneTime` 更新签名，新增 `TestAuthSSOExchangeReturnsMustChangePassword` 覆盖换票响应与 `no-store`；`db/users_test.go` 的 `TestUsersStore/identity_is_linked_to_one_user_only` 断言绑定身份后本地 `PasswordHash` 不变。
- 文档：15.3 范围表、15.4 登录流程、15.5 安全规则、16.3/16.5、17.3 与本记录同步为双登录口径。

### 21.6 P2-5 / P2-6 / P2-7 收尾（2026-12-20）

- P2-5 角色能力预览：`web/src/app/(main)/system/users/_state/user-management-view.ts` 新增 `roleCapabilities`（与 `server/perm/perm.go` 的 `ForRole` 一致的固定角色能力表）、`roleChangeDiff`、`capabilityLabel`；用户详情弹窗中角色选择与原角色不同时，实时显示“权限差异预览：新增 / 移除”和“下一次请求生效、不会登出现有会话”的说明，保存仍走原 `PATCH /api/admin/users/{id}`（服务端事务更新与审计不变）。
- P2-6 SSO 诊断与绑定体验：服务端新增 `server/sso_status.go` 的 `adminMicrosoftSSOStatus`（`GET /api/admin/sso/microsoft/status`，`perm.UserAdmin`），从 `microsoftOIDC` 读取不含密钥的配置摘要，并在 10 秒超时内用 `probe` 绕过缓存实时请求 discovery 与 JWKS；`microsoftOIDCFromEnv` 在启动期返回的配置错误保存在 `Server.microsoftOIDCErr`，未配置或配置错误时接口返回 `configured=false` 与明确原因。前端 `api.adminMicrosoftSSOStatus()` 驱动详情弹窗的“检测 SSO 配置”按钮，绑定列表显示 `Microsoft Entra ID`、`provider_id`、`subject` 与 `Linked at {time}`，配置了 provider 时显示“测试 SSO 登录”入口（新窗口打开 `/api/auth/oidc/microsoft/start`）。`oidc_microsoft.go` 将 discovery / JWKS 的网络获取从缓存逻辑中拆为 `fetchDiscovery` / `fetchSigningKeys`，原 `discoveryDocument` / `refreshKeys` 行为与缓存 TTL 不变。
- P2-7 前端异步测试：`AuthProvider` 的状态迁移抽到 `web/src/providers/_state/auth-state.ts`（`initialAuthSnapshot`、`signedOutAuthSnapshot`、`refreshAuthSnapshot`），`auth-state.test.mjs` 覆盖成功、401（`apiFetch` 清 token 后丢弃身份）、503（保留上次身份并暴露可重试错误）、非 Error 回退与无 token 场景；`openUser` 改用 `createLatestGuard` + `loadUserDetailBundle`，`user-management-view.test.mjs` 用可控 Promise 验证前一个用户的迟到成功/失败响应都被判为 `stale`，当前请求的错误才会返回 `error`；`/profile` 的 `revoke` 改用 `shouldConfirmSessionRevoke` / `sessionRevokeEffect`，`profile-view.test.mjs` 验证当前会话直接清 token 跳 `/login`、其他会话需确认并 toast + 刷新列表。
- i18n：五个 locale 新增 18 个键（能力标签、权限预览、SSO 检测/测试登录、绑定时间等），`scripts/check-i18n.mjs` 与 `scripts/i18n.test.mjs` 通过。
- 同时将 `web/src/app/(auth)/login/sso/page.tsx` 的 `must_change_password` 跳转、`web/src/lib/api.ts` 的 SSO 状态接口类型纳入本节验证范围。
