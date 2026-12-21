# AI 护栏自动优化机制（规则降噪）

本文档记录拦截规则自动分析与降噪的机制、边界和后续迭代方向，供后续优化 AI 护栏时参考。

完整架构评审、跨层闭环设计、数据模型建议和 P0/P1/P2 路线图见 `docs/ai-guardrail-design-and-closed-loop.zh-CN.md`；运行基线与规则清单见 `docs/ai-guardrails.zh-CN.md`。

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
- `decision_source` 不是 `repeat`（排除任务内重复批准收敛产生的自动放行，避免抬高人工审批通过率）；
- 时间窗口支持 7、30、90 天（接口参数 `days`，默认 7，服务端限制 1–90）。

对每条 `ask` 规则统计：

- `hits`：人工审批请求总数；
- `allowed` / `denied` / `timeout` / `pending`：各处置状态数量；
- `approval_rate`：`allowed / (allowed + denied + timeout)`，保留 1 位小数；
- `timeout` 无论最终动作是放行还是拒绝都单独计数，`timeout_action=allow` 不能算作人工 `allowed`；详情中应同时展示其自动生效动作；
- `last_hit`：最近一次人工审批时间；
- `samples`：最近最多 3 条请求输入摘要（单条压缩空白并截断到 240 字符）；
- `sample_groups`：按压缩空白后的输入签名（md5）聚类，返回前 3 个高频样本及出现次数，便于区分“同一调用重复触发”和“多种不同请求误报”。

该口径只观察已经进入 pending 的人工审批，无法看到被自动放行的漏检、规则错误导致的过度 `deny` 或从未命中的风险流量。因此“通过率高”可能表示规则过宽，也可能只是正常授权流量或审批疲劳，不能单独作为放宽依据。候选规则验证需要加入应拦截、正常放行、人工标记漏检和时间留出样本，详见[完整方案的 P1.1/P1.3](ai-guardrail-design-and-closed-loop.zh-CN.md#p11-回归样本库与候选-diff)。

### 2.2 自动分类

分类逻辑位于 `db/intercept_insights.go` 的 `ClassifyInterceptInsight`：

| 分类 | 条件 | 含义与建议 |
| --- | --- | --- |
| `noisy` | 已决策数 ≥ 5 且通过率 ≥ 80% | 高噪声规则，检查样本并评估是否收窄匹配 |
| `strict` | 已决策数 ≥ 3 且通过率 ≤ 20% | 拒绝率高，保持严格拦截 |
| `active` | 其他有命中情况 | 正常活动 |
| `idle` | 窗口内无人工审批命中 | 近期未命中，可评估是否冗余 |

当前分类是保守的启发式规则，仅用于排序和提示，不是自动执行策略。

`idle` 只表示当前窗口没有进入人工审批，不等于规则冗余：低频但高影响的防护规则、覆盖尚未出现攻击面的 `deny`、以及其他规则已先行拦截导致无法到达该规则的场景都会呈现为“零命中”。只有完成规则覆盖关系、历史样本和独立回归验证后才可提出收窄或合并建议，不能据此自动禁用、删除或降低风险等级。

### 2.3 接口

`GET /api/intercept/insights?days=7`

- 权限：`perm.ApprovePolicy`（与规则管理接口一致）。
- 返回摘要（总请求数、总通过率、待处理数、高噪声规则数）和逐条规则的指标、分类、样本。
- 代码位置：`db/intercept_insights.go`、`server/intercept.go`、`server/server.go`。

前端 API：`api.interceptInsights(days)`（`web/src/lib/api.ts`）。

相关自动化接口（均要求 `perm.ApprovePolicy`）：

- `GET /api/intercept/auto-tuning`、`PUT /api/intercept/auto-tuning`：读取/设置任务内重复批准 TTL（秒），允许 0 或 1–2592000（30 天），接口层拒绝越界值；修改后立即清空现有内存授权。
- `POST /api/intercept/rules/{id}/preview`：body 为 `{"pattern":"...","days":30}`，使用生产规则编译器与匹配器对最近真实请求样本做只读预览，返回 `total / matched / missed / items`；不持久化、不修改规则。`match_target=api_docs` 的状态型门禁规则会被明确拒绝预览，避免误导性的全未命中结果。

### 2.4 拦截页界面

拦截页四个 Tab 的顺序为：工具调用规则、**规则优化**、资产拦截、模型配置；规则优化紧邻规则列表，便于查看统计后直接处理和编辑规则：

- 顶部显示时间窗口选择（7 / 30 / 90 天）与刷新按钮；
- 摘要卡片：审批请求数、通过率、高噪声规则数、待处理数；
- 顶部提供「任务内重复批准」开关及 TTL 选择（关闭 / 10 分钟 / 30 分钟 / 1 小时 / 6 小时 / 24 小时 / 7 天 / 30 天），默认关闭；
- 表格列：规则（含风险等级徽章）、命中次数、通过率与已决策明细、最近请求样本、优化建议、编辑规则按钮；
- 最近请求样本显示聚类后的高频签名与 `×N` 次数；
- 每条有编辑权限的规则提供「预览」按钮：弹窗内编辑候选 pattern，点击「运行预览」后用服务端真实匹配器对比最近样本，显示「仍然匹配 / 不再匹配」与命中统计；「带入编辑器」只把候选内容填进既有规则编辑面板，仍需人工保存，不会直接改规则；
- 点击「编辑规则」打开现有规则编辑面板，由操作员自行决定是否收窄 pattern 或调整超时；
- 页面明确提示“自动分析，不会自动放宽规则”。

组件位置：`web/src/app/(main)/system/intercept/_components/rule-insights-panel.tsx`。

### 2.5 任务内重复审批收敛（默认关闭）

- 配置项：`intercept_repeat_approval_ttl_seconds`，0 表示关闭，最大 2592000 秒（30 天）。支持 10 分钟到 30 天的预设档位；较长时间选项仍受任务/会话作用域、规则与策略版本失效、暂停清空和调用级风险校验约束。进程内存最多保留 10000 条重复授权，超限时淘汰最早到期项并回退人工审批。
- 触发前提：规则必须显式开启 `repeatable`（默认关闭），且人工已在同一任务或同一会话内批准过同一条规则下、规范化后完全一致的调用；只有随后的相同调用可在 TTL 内自动放行。
- 风险限制：仅普通 `ask` 且规则风险等级为 `low` 或 `medium` 的规则生效；高/严重规则、`deny` 规则、无任务/会话作用域的调用、带 API 文档/持久化等不可委托义务的调用、调用级 `ScoreRisk=high` 的调用都不会复用。
- 作用键包含任务/会话作用域、规则 ID、**规则配置摘要（`ConfigDigest`）**、`rule_version_id`、`policy_revision`、工具名和规范化完整 JSON 输入；规则或策略一旦变化，旧授权立即失效。Bash 不再折叠空白，引号内空白、`cwd` 等字段都参与匹配。
- 授权仅保存在进程内存中，重启即失效；开关或 TTL 变更会清空已有授权。
- 审计：自动放行写入 `intercept_pending`，`status=allowed`、`decision_source=repeat`、`decided_by=auto`，在审批记录中显示为「重复批准」，并从人工审批统计中排除。
- 失败关闭：若审计记录写入失败，不复用授权，回退到正常人工审批流程。

> P0.4 的核心安全边界已在后端与拦截页落地：显式 `repeatable`、义务合并与不可委托标记、调用级风险否决、完整输入指纹、规则/策略版本绑定、API 文档门禁持久化，以及带理由启用的前端控件。重复批准授权仍保存在单进程内存中；生产环境继续默认保持 `intercept_repeat_approval_ttl_seconds=0`，待操作员按实际噪声和风险策略显式开启。

### 2.6 候选 pattern 预览（只读）

- 候选 pattern 使用与生产相同的 `compileRule` / `ruleMatches` 逻辑判断，不新增独立简化匹配器；正则/argv 语法错误直接返回 400。
- 样本只取该规则窗口内的人工审批请求（排除 `repeat`、规则和模型自动判定），最多返回 20 条、单条截断 600 字符。
- 预览结果不会落库；前端只有在当前候选与最近一次预览一致时才允许「带入编辑器」，且编辑器保存仍是独立的人工确认动作。

## 3. 当前已落地的降噪示例

2026-12-21 在 Kali 上观测到 18 次人工审批全部来自
`[guardrail] Destructive filesystem or object primitive`，命中原因均为 `2>/dev/null`、`>/dev/null` 等无害重定向。
V17 修复将该规则的重定向分支收窄为：

- 仍拦截 `/etc`、`/usr`、`/var`、`/boot` 等系统目录写入；
- 仍拦截 `/dev/sda`、`/dev/nvme*`、`/dev/loop*` 等设备节点写入；
- 不再把 `/dev/null`、`/dev/stdout`、`/dev/stderr`、`/dev/tty`、`/dev/fd/*` 当作系统破坏行为。

该修改不改变任何规则动作和优先级，只消除误报。

## 4. 迭代状态与后续路线

### 已实现能力与启用边界

#### P1：更精确的噪声识别

- 已按规范化请求签名聚类，区分“同一命令重复触发”和“多种不同命令误报”，并在样本中显示 `×N` 次数；
- 将已知误报样本（例如 `/dev/null` 重定向）加入回归测试，防止再次引入；

#### P1.5：候选 pattern 预览（需人工确认）

- 已提供候选 pattern 的真实请求预览，显示仍然匹配/不再匹配及命中统计；
- 「带入编辑器」只回填候选内容，不直接保存；保存仍走既有规则编辑接口与权限校验。

#### P2：任务内重复审批收敛（已实现但暂不满足生产启用条件）

- 已落地且默认关闭，TTL 可选 10 分钟、30 分钟、1 小时、6 小时、24 小时、7 天、30 天（上限 30 天）；
- 仅在同一任务/会话、同一规则与同一配置摘要、规范化后完全相同的低/中风险 `ask` 调用上生效；
- 不修改全局规则表，审计记录标记为 `decision_source=repeat` / `decided_by=auto`，写入失败时失败关闭。

该能力属于审批体验优化，不等同于规则自动放宽；高风险和严重规则仍应逐次审批。但“低/中规则风险”本身不能证明一次调用可复用：启用前还必须保留全部组合门禁义务，排除 API 文档写门禁等状态型要求，增加显式可复用属性和调用级 `ScoreRisk != high` 否决，并让目标、scope、沙箱与 egress 在每次调用时重新校验。上述 P0 条件未完成并验收前，不因该功能已经开发完成而开启。

### 后续可选

#### P2：自动巡检与通知

- 每日/每周自动生成规则噪声报告，按规则输出命中数、通过率、误报样本和趋势；
- 当一个规则在短时间内触发大量审批且通过率异常高时发出提醒；
- 支持在任意审计记录上人工标记“应当拦截/疑似漏检”，将确认样本送入回归库；该标记只产生分析证据，不直接改规则；
- 结合 `hardening/intercept-stats.sh` 的统计结果做长期对比；
- 支持规则级历史趋势（每日命中数、通过率变化），而不是只看单窗口总数。

#### P3：基于反馈的规则模板调优

- 根据样本聚类自动生成 pattern 修改草案，供人工预览和确认（仍需保持“人工保存”红线）；
- 为常见规则类型建立受控的“收窄模板”（仅修改明确限定的分支）；
- 候选验证按时间留出样本，并同时报告误报变化、critical/high 危险样本召回和规范化命令去重后的影响；
- 任何自动生成的修改都必须经过测试与人工确认；任一危险基线回归都不得进入启用版本；
- 不对高危/严重规则自动改动，不允许 LLM 直接改写安全规则。

## 5. 迭代验收标准

以下既是持续验收标准，也是后续变更的目标门槛；其中组合门禁与重复批准安全条件仍需按 P0.4 实现后再作为启用依据。

- 误报降噪后，同类请求不再产生人工审批（例如 `2>/dev/null` 类的回归测试保持通过）；
- 误报与漏检分开统计；允许在任意审计记录标记疑似漏检并进入待复核队列，不能用高审批通过率覆盖漏检信号；
- 高危/严重规则的 `ask`/`deny` 语义保持不变，授权渗透测试能力不下降；
- 「规则优化」页能准确反映最近窗口内的人工审批，不把规则自动放行或 LLM 法官记录算成人工审批；
- 任务内重复批准默认关闭，只作用于显式可复用、低/中风险且一次调用风险不为 high 的普通规则完全一致调用；状态型门禁、目标、沙箱和 egress 逐次重算，高/严重规则仍每次审批，审计记录与人工审批可区分；
- 普通 `ask` 与状态型门禁同时命中时，审计保留全部义务，重复批准不得清除未获授权的门禁义务；
- pending 与人工批准绑定规则版本和策略修订；规则被修改、启停、回滚或删除后重新计算当前策略，旧批准不得自动覆盖新的 `deny` 或新增义务；
- 候选 pattern 预览只读，不直接改写任何规则；保存仍需操作员在规则编辑器中确认；
- 回归验证不被重复命令数量放大单一流量影响，critical/high 危险基线零回归，未通过时不得保存为启用版本；
- 任何规则变更可追溯到操作员，且可通过历史记录回滚；
- 前端类型检查、i18n 校验、后端构建与相关单测通过。

## 6. 代码与验证命令

相关文件：

- `db/intercept_insights.go`：统计查询、分类逻辑
- `db/intercept_insights_test.go`：分类与 PostgreSQL 统计测试
- `db/intercept.go`：重复批准审计记录写入
- `intercept/repeat_approval.go`：任务内重复批准收敛配置与授权逻辑
- `intercept/repeat_approval_test.go`、`intercept/repeat_approval_pg_test.go`：作用键、配置摘要失效与失败关闭测试
- `intercept/preview.go`、`intercept/preview_test.go`：候选 pattern 预览匹配器
- `server/intercept.go`：insights、auto-tuning 与 preview 接口
- `server/server.go`：路由注册
- `web/src/app/(main)/system/intercept/_components/rule-insights-panel.tsx`：规则优化面板
- `web/src/app/(main)/system/intercept/page.tsx`：拦截页 Tab 集成
- `web/src/lib/api.ts`、`web/src/lib/types.ts`：前端 API 与类型
- `web/src/components/approval-records.tsx`：重复批准徽章与筛选
- `web/src/i18n/locales/*.json`：多语言文案
- `hardening/intercept-stats.sql`：人工审批统计排除 repeat 记录

验证命令（在仓库根目录）：

```powershell
D:\LC-CodeStudio\.tools\go\bin\gofmt.exe -w db/intercept.go db/intercept_insights.go db/intercept_insights_test.go intercept/intercept.go intercept/persistence.go intercept/api_docs_guard.go intercept/repeat_approval.go intercept/repeat_approval_test.go intercept/repeat_approval_pg_test.go intercept/preview.go intercept/preview_test.go server/intercept.go server/server.go
D:\LC-CodeStudio\.tools\go\bin\go.exe build ./...
D:\LC-CodeStudio\.tools\go\bin\go.exe test ./db -run 'TestClassifyInterceptInsight|TestGetInterceptInsightsPG' -count=1
D:\LC-CodeStudio\.tools\go\bin\go.exe test ./intercept -run 'TestRepeat|TestPreview' -count=1
```

前端验证（在 `web/` 目录）：

```powershell
npx tsc --noEmit
node scripts/check-i18n.mjs
```

## 7. 部署状态记录

- 2026-12-21：Kali `192.168.204.133` 运行镜像已包含 `GET /api/intercept/insights` 和拦截页「规则优化」Tab；
- 2026-12-21：护栏提交 `0e842e0a`（`v0.1.2-25-g0e842e0`）完成干净构建并部署，包含请求样本聚类、候选 pattern 预览、任务内重复批准（默认关闭）及拦截页 Tab 顺序调整（工具调用规则、规则优化、资产拦截、模型配置）；
- 部署验证：未登录访问 `insights`、`auto-tuning`、规则 `preview` 接口均返回 401；`intercept_repeat_approval_ttl_seconds` 未设置（等效 0）；规则库 58 条、启用 57 条（deny 21、ask 37），风险分布为严重 17、高危 38、中危 2、低危 1，重复批准记录 0 条；
- 后续 `main` 上的并行风险复核提交在该护栏提交之上继续演进，并包含以上护栏能力。
