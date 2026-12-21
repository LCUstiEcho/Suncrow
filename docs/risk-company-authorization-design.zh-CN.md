# 风险企业视图与公司授权窗口：边界、状态展示与默认授权

状态：已落地（v1）
关联：`docs/risk-verification-workflow.zh-CN.md`、`docs/asset-company-optimization-design.zh-CN.md`

## 1. 问题与结论

现象：风险页有「企业视图」，企业也有已批准资产范围，但发起只读 / POC 验证仍返回 `company_authorization_missing`，看起来像“有企业却没有授权”。

结论：这不是数据丢失，而是模型里存在两层不同的东西，必须说清楚：

| 概念 | 存储 | 作用 | 是否默认存在 |
| --- | --- | --- | --- |
| 企业归属 / 资产范围 | `companies`、`asset_owner_scopes`、`company_scope` | 资产属于谁、归谁所有；决定风险匹配挂在哪个企业下、企业视图能否看到 | 新建企业并批准范围后即有 |
| 公司授权窗口 | `company_authorizations` | 是否**现在允许**对该企业目标进行主动测试（主动发包）的合法授权：授权人、授权依据、起止时间、可收窄范围 | **不默认存在**，需要显式登记 |

风险匹配（`risk_intel_matches`）来自资产清点 + 漏洞情报的被动关联，**不依赖授权窗口**：没有授权也能看到风险、做规则/AI 复核、人工分诊、导出。
授权窗口只约束会产生网络请求的动作：L2 只读验证、L3 POC 验证作业、以及默认开启目标门禁的主动任务。

因此：

1. 不把「已批准 scope」等同于授权，也不做静默授权。
2. 风险可见性不受授权影响；只在发起主动验证时校验授权。
3. 把授权状态显式展示在风险页，并给一键登记入口；新建企业时允许一并登记默认授权窗口。

## 2. 现状盘点（代码事实）

- 授权窗口唯一写入口：`POST /api/companies/{id}/authorizations`（`server/company_authorizations.go`，权限 `ApprovePolicy`），前端只在「代理 → 网络覆盖」页的 `AuthorizationDialog` 里有入口。
- `ProbeScope` 判定：`company_authorizations` 存在 `status='active'` 且 `starts_at <= now() < ends_at` 的行，否则 `ErrProxyAuthorizationMissing` → 风险侧归为 `company_authorization_missing`。
- 风险页的 gate 提示条只在 `verify_auto` 开着时显示；批量/单条提交前没有授权预检，只在返回结果里看到 `blocked(company_authorization_missing)`。
- 风险页「配置授权」链接指向 `/proxy/coverage?company=<id>`，但网络覆盖页此前不会自动打开授权弹窗。
- 新建企业接口只创建企业与范围，没有授权窗口字段；企业卡片也没有授权入口。
- 实测数据：存量企业普遍只有已批准 scope、没有 `company_authorizations` 行，因此验证全部被拦在授权门禁前。

## 3. 目标与非目标

目标：

- 新建企业时可以在同一个弹窗里登记默认授权窗口（显式确认 + 授权人 + 授权依据，默认 30 天，可改）。
- 已有企业有明确的授权入口与状态展示：企业卡片、风险页提示条、网络覆盖页；链接带 `authorize=1` 自动打开授权弹窗并预选企业。
- 风险摘要返回当前所选企业的授权状态；风险页显示有效 / 未登记 / 已过期 / 未生效 / 已撤销；批量确认弹窗提前提示会被拦。
- 授权失败不产生半成品企业：创建企业时若同时登记授权但授权参数非法，直接拒绝，不创建企业。

非目标：

- 不以资产归属、scope、风险匹配存在与否自动推导授权。
- 不修改历史授权记录；续期 = 新建一条授权窗口（旧窗口保留可审计）。
- 不改变只读 / POC 验证的其余门禁（范围、目标、开关、模板）。

## 4. 方案

### 4.1 新建企业时登记默认授权

`POST /api/companies` 增加可选字段：

```json
{
  "name": "...",
  "logo": "",
  "scope": [],
  "authorization": {
    "confirmed": true,
    "authorized_by": "张三",
    "authorization_ref": "AUTH-2026-001",
    "duration_days": 30,
    "document_url": "",
    "scope": { "domains": [], "cidrs": [] }
  }
}
```

规则：

- `authorization` 缺省：只创建企业（兼容旧调用方）。
- 传入时 `confirmed` 必须为 `true`；`authorized_by`、`authorization_ref` 必填；`duration_days` 默认 30，范围 1–365；`starts_at` 取当前时间，`ends_at = starts_at + duration_days`。可额外传 `scope` 收窄授权范围（空 = 继承已批准 scope）。
- 先校验授权参数与 scope 输入，再创建企业；企业创建成功后写 `company_authorizations` 并记审计（`company.authorization.create`，actor 取登录用户，与手工登记一致）。
- 若授权写入失败，返回错误并尽力清理刚创建且没有资产的企业，不留下“企业已建但授权丢了”的假成功。
- 响应在原有字段外增加 `authorization_id`（仅创建成功时）。

前端「新增企业」弹窗增加“测试授权（默认 30 天）”区块：授权人、授权依据、有效期（天，默认 30）、可选说明链接，以及必须勾选的「我确认已获得该企业书面授权」。不勾选则不创建授权，风险页会提示未登记授权。

### 4.2 已有企业的授权入口

- 企业卡片（`/function/companies`）：新增「测试授权」按钮，就地打开公共授权弹窗 `CompanyAuthorizationDialog` 并预选该企业。
- 风险页：所选企业无有效授权时显示提示条 +「配置授权」按钮，同样就地打开该弹窗，不跳转代理页面。
- 网络覆盖页：仍保留「授权」入口用于可达性探测场景，复用同一个 `CompanyAuthorizationDialog`（该弹窗是公共组件，不依赖代理节点）。
- 续期：在同一弹窗新建一条覆盖新时间窗口的授权记录（同一企业允许多条；`ProbeScope` 取并集且要求至少一条当前有效）。
- 撤销：网络覆盖页授权列表的撤销按钮；撤销立即阻断后续派发（派发前会重新跑授权门禁）。

权限：登记/撤销授权需要 `ApprovePolicy`；普通查看风险不需要该权限。

### 4.3 风险摘要与页面状态

`GET /api/scan/risk/review/summary?company_id=<id>` 增加：

```json
"company_authorization": {
  "state": "active | scheduled | expired | revoked | missing",
  "authorization_ref": "...",
  "starts_at": "...",
  "ends_at": "..."
}
```

取数规则：优先当前有效的窗口；否则取 `ends_at` 最新的一条；无记录 → `missing`；`status <> 'active'` → `revoked`；`now < starts_at` → `scheduled`；`now >= ends_at` → `expired`。

风险页展示：

- `active`：绿色小条「授权有效期至 …」。
- `missing / expired / scheduled / revoked`：琥珀色提示条，说明风险仍可查看与复核、主动验证需要先登记/续期，并给「配置授权」按钮。
- 批量验证确认弹窗内同样展示该提示，提交前就让操作者知道会被 `blocked`。
- 行内验证状态：有进行中的只读或 POC 验证时，在证据列下方显示「排队中 / 验证中（POC …）」徽标；完成后的语义仍由 `evidence_level` / `exploitability_state` 表达（已验证 / 未复现 / 无法判定）。

### 4.4 为什么不做“默认自动授权”

- 授权是对外发测试包的合规前置条件，必须由操作者显式确认授权人与依据；“默认已有授权”会把合规责任隐式化。
- 折中方案是**默认带出授权区块与 30 天有效期**，但仍需勾选确认；一次填写即可让新企业立刻可验证，不增加额外页面跳转。

## 5. 涉及改动

- `server/assets.go`：`POST /api/companies` 支持 `authorization`；校验失败不建企业；响应 `authorization_id`。
- `db/company_authorizations.go`：`CompanyAuthorizationStatus` 与 `Status(ctx, companyID)`。
- `server/risk_review_api.go`：风险摘要返回 `company_authorization`。
- `db/risk_triage.go` / `db/risk_validation.go`：风险队列行附带进行中的验证类型与状态（`verification_kind` / `verification_status`）。
- 前端：`components/company-authorization-dialog.tsx`（从网络覆盖页抽出的公共授权弹窗）、`companies/page.tsx`（新增企业授权区块、企业卡片授权入口）、`proxy/coverage/page.tsx`（复用公共弹窗）、`risk-queue-panel.tsx`（授权状态条、本地弹窗入口、批量弹窗提示、行内验证徽标）、`types.ts` / `api.ts`。
- `db/proxy_reachability.go` / `server/risk_verification.go`：作用域计算抽成 `(*DB).CompanyAuthorizedScope`，风险验证与代理可达性共用规则但不再经由 `ProxyNodes().ProbeScope` 调用；风险验证不依赖代理节点。

## 6. 验收

- 新建企业不填授权：企业创建成功，风险摘要 `company_authorization.state=missing`。
- 新建企业勾选确认并填授权人/依据：企业创建成功且立即出现有效授权，摘要 `active`，到期时间 = 当前 + 天数；非法参数（未确认 / 缺授权人 / 天数越界）→ 400 且不创建企业。
- 已有企业：企业卡片或风险页提示条点击 → 就地打开授权弹窗并预选该企业；保存后风险页刷新为 `active`。
- 过期/撤销/未生效：分别显示对应文案与「配置授权」入口；服务端创建与派发仍会各自拒绝（`company_authorization_missing`）。
- 风险队列行在只读/POC 排队或运行时显示徽标，完成后消失；已完成的结果仍体现在证据/可利用性列。
- 多语言（zh-CN / fr / pt-BR / tr / vi）齐全，`test:i18n` 通过。

## 7. 后续可选

- 企业详情页增加授权历史时间线（当前在网络覆盖页弹窗内查看）。
- 新企业创建向导里把“批准 scope”和“登记授权”合成一步（当前 scope 走单独编辑弹窗）。
- 授权到期前的到期提醒（通知中心 / 邮件）与一键续期。
