# AI 护栏自动优化机制（规则降噪）

本文档记录拦截规则自动分析与降噪的机制、边界和后续迭代方向，供后续优化 AI 护栏时参考。

## 1. 目标与非目标

### 目标

- 自动汇总每条 `ask` 规则的人工审批命中、通过率、拒绝/超时情况和最近请求样本。
- 自动识别“高噪声”规则（命中多、人工通过率高，通常是匹配过宽或存在误报）。
- 在拦截页提供直达编辑的入口，让操作员可以快速收窄 pattern、降低匹配范围或调整超时。
- 通过修正误报源减少不必要的人工审批，同时不降低授权渗透测试能力。

### 非目标（安全红线）

自动优化机制**不会**自动执行以下动作：

- 把 `ask` 或 `deny` 规则自动改成 `allow`。
- 自动修改规则的 pattern、优先级、超时时间、匹配目标或启用状态。
- 自动启用默认关闭的高噪声规则（例如既有的 `Data exfiltration pipe`）。
- 绕过人工审批、目标门禁、沙箱或 egress 策略。

规则本身是安全边界。自动分析只负责发现问题和提供证据，任何放宽规则的动作都必须由操作员明确确认，并保留审计记录。

## 2. 当前实现

### 2.1 数据口径

数据来自 `intercept_pending` 表，只统计真正进入人工审批的请求：

- `rule_id` 非空（只归属到某条规则）；
- `decided_by` 不是 `rule` 或 `model`（排除规则自动判定和 LLM 法官判定）；
- 时间窗口支持 7、30、90 天（接口参数 `days`，默认 7，服务端限制 1–90）。

对每条 `ask` 规则统计：

- `hits`：人工审批请求总数；
- `allowed` / `denied` / `timeout` / `pending`：各处置状态数量；
- `approval_rate`：`allowed / (allowed + denied + timeout)`，保留 1 位小数；
- `last_hit`：最近一次人工审批时间；
- `samples`：最近最多 3 条请求输入摘要（单条压缩空白并截断到 240 字符）。

### 2.2 自动分类

分类逻辑位于 `db/intercept_insights.go` 的 `ClassifyInterceptInsight`：

| 分类 | 条件 | 含义与建议 |
| --- | --- | --- |
| `noisy` | 已决策数 ≥ 5 且通过率 ≥ 80% | 高噪声规则，检查样本并评估是否收窄匹配 |
| `strict` | 已决策数 ≥ 3 且通过率 ≤ 20% | 拒绝率高，保持严格拦截 |
| `active` | 其他有命中情况 | 正常活动 |
| `idle` | 窗口内无人工审批命中 | 近期未命中，可评估是否冗余 |

当前分类是保守的启发式规则，仅用于排序和提示，不是自动执行策略。

### 2.3 接口

`GET /api/intercept/insights?days=7`

- 权限：`perm.ApprovePolicy`（与规则管理接口一致）。
- 返回摘要（总请求数、总通过率、待处理数、高噪声规则数）和逐条规则的指标、分类、样本。
- 代码位置：`db/intercept_insights.go`、`server/intercept.go`、`server/server.go`。

前端 API：`api.interceptInsights(days)`（`web/src/lib/api.ts`）。

### 2.4 拦截页界面

拦截页新增「规则优化」Tab：

- 顶部显示时间窗口选择（7 / 30 / 90 天）与刷新按钮；
- 摘要卡片：审批请求数、通过率、高噪声规则数、待处理数；
- 表格列：规则（含风险等级徽章）、命中次数、通过率与已决策明细、最近请求样本、优化建议、编辑规则按钮；
- 点击「编辑规则」打开现有规则编辑面板，由操作员自行决定是否收窄 pattern 或调整超时；
- 页面明确提示“自动分析，不会自动放宽规则”。

组件位置：`web/src/app/(main)/system/intercept/_components/rule-insights-panel.tsx`。

## 3. 当前已落地的降噪示例

2026-12-21 在 Kali 上观测到 18 次人工审批全部来自
`[guardrail] Destructive filesystem or object primitive`，命中原因均为 `2>/dev/null`、`>/dev/null` 等无害重定向。
V17 修复将该规则的重定向分支收窄为：

- 仍拦截 `/etc`、`/usr`、`/var`、`/boot` 等系统目录写入；
- 仍拦截 `/dev/sda`、`/dev/nvme*`、`/dev/loop*` 等设备节点写入；
- 不再把 `/dev/null`、`/dev/stdout`、`/dev/stderr`、`/dev/tty`、`/dev/fd/*` 当作系统破坏行为。

该修改不改变任何规则动作和优先级，只消除误报。

## 4. 后续迭代路线

### P1：更精确的噪声识别

- 按规范化请求签名聚类，区分“同一命令重复触发”和“多种不同命令误报”；
- 在样本展示中高亮多次出现的参数/路径片段，帮助判断过宽条件；
- 将已知误报样本（例如 `/dev/null` 重定向）加入回归测试，防止再次引入；
- 支持规则级历史趋势（每日命中数、通过率变化），而不是只看单窗口总数。

### P1.5：一键生成收窄建议（需人工确认）

- 根据样本聚类生成 pattern 修改草案，展示 diff 和命中的正反例；
- 只提供“预览/应用/忽略”，应用前必须由操作员确认；
- 对规则编辑行为记录操作人和变更前后摘要，确保可回滚。

### P2：任务内重复审批收敛（可选、可审计）

- 仅在同一任务/会话、同一规则、规范化后完全相同的调用上生效；
- 需操作员先批准过该请求，且 TTL 很短（例如 10–30 分钟）；
- 只对低/中风险规则启用，默认关闭或由操作员显式开启；
- 不修改全局规则表，审计记录中标记“重复批准收敛”。

该能力属于审批体验优化，不等同于规则自动放宽；高风险和严重规则仍应逐次审批。

### P2：自动巡检与通知

- 每日/每周自动生成规则噪声报告，按规则输出命中数、通过率、误报样本和趋势；
- 当一个规则在短时间内触发大量审批且通过率异常高时发出提醒；
- 结合 `hardening/intercept-stats.sh` 的统计结果做长期对比。

### P3：基于反馈的规则模板调优

- 为常见规则类型建立受控的“收窄模板”（仅修改明确限定的分支）；
- 任何自动生成的修改都必须经过测试与人工确认；
- 不对高危/严重规则自动改动，不允许 LLM 直接改写安全规则。

## 5. 迭代验收标准

- 误报降噪后，同类请求不再产生人工审批（例如 `2>/dev/null` 类的回归测试保持通过）；
- 高危/严重规则的 `ask`/`deny` 语义保持不变，授权渗透测试能力不下降；
- 「规则优化」页能准确反映最近窗口内的人工审批，不把规则自动放行或 LLM 法官记录算成人工审批；
- 任何规则变更可追溯到操作员，且可通过历史记录回滚；
- 前端类型检查、i18n 校验、后端构建与相关单测通过。

## 6. 代码与验证命令

相关文件：

- `db/intercept_insights.go`：统计查询、分类逻辑
- `db/intercept_insights_test.go`：分类与 PostgreSQL 统计测试
- `server/intercept.go`：`GET /api/intercept/insights`
- `server/server.go`：路由注册
- `web/src/app/(main)/system/intercept/_components/rule-insights-panel.tsx`：规则优化面板
- `web/src/app/(main)/system/intercept/page.tsx`：拦截页 Tab 集成
- `web/src/lib/api.ts`、`web/src/lib/types.ts`：前端 API 与类型
- `web/src/i18n/locales/*.json`：多语言文案

验证命令（在仓库根目录）：

```powershell
D:\LC-CodeStudio\.tools\go\bin\gofmt.exe -w db/intercept_insights.go db/intercept_insights_test.go server/intercept.go server/server.go
D:\LC-CodeStudio\.tools\go\bin\go.exe build ./...
D:\LC-CodeStudio\.tools\go\bin\go.exe test ./db -run 'TestClassifyInterceptInsight|TestGetInterceptInsightsPG' -count=1
```

前端验证（在 `web/` 目录）：

```powershell
npx tsc --noEmit
node scripts/check-i18n.mjs
```

## 7. 部署状态记录

- 2026-12-21：Kali `192.168.204.133` 运行镜像已包含 `GET /api/intercept/insights` 和拦截页「规则优化」Tab；
- 当前版本：`v0.1.2-22-gf4210f3`；
- 新接口未登录访问返回 401，确认路由已注册且受权限保护；
- 历史误报修复（V17）已生效，风险等级分布为严重 17、高危 38、中危 2、低危 1。
