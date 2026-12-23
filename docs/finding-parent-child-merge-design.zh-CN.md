# Finding 父子归并（问题聚合）设计

状态：草案 v0.2（设计评审中，尚未实施）
日期：2026-12-23
范围：全局发现页 `/function/findings`、finding 详情页、finding case 能力，以及与任务 / 资产 / 风险 / 报告 / 导出的计数口径
关联：[`findings-page-review-and-optimization.zh-CN.md`](findings-page-review-and-optimization.zh-CN.md)、[`risk-verification-workflow.zh-CN.md`](risk-verification-workflow.zh-CN.md)

## 0. 结论

采用**“问题（父）+ 观测（子）”**的一层聚合模型：

- 父项（Issue / 归并组）是独立的聚合实体，不是一条普通 `findings` 行；子项是原始 finding 观测，保留完整来源、证据与状态，只增不删。
- 复用并升级现有 `finding_cases`（已有成员、报告、事件、评审、人工阻断），不另起第三套归并表；`findings.duplicate_of` 保留为“同指纹精确重复”指针。
- 父项的计算字段全部由子项派生，在子项或成员变化时统一重算；只有标题、根因、主发现、报告等少量人工字段允许直接编辑。
- 父项拥有**独立的汇总报告**：由服务端综合全部 active 子项的 report / report_zh / evidence / 验证与复测结果生成，默认只需要阅读和导出父项报告，子项报告作为证据来源与下钻入口保留。
- 发现页新增“按问题”视图：父项一行、展开后行内折叠显示子 finding；父项另有独立详情页，子 finding 详情页显示所属问题。
- 所有地方区分**问题数**与**观测数**，不再用一个模糊的 `total`；父项分页，子项只在其下分页。
- 分阶段落地：数据与 API → 页面与交互 → 自动归并与全局口径统一。

## 1. 目标与非目标

### 1.1 目标

1. 同一根因的多个 finding 在列表中折叠成一个问题，子 finding 可持续增加，父项随子项自动更新。
2. 归并可逆、可追溯：支持移出、拆分、合并、解散，任何操作都不丢失原始 finding 与证据。
3. 父项的派生值可复算、可对账，不因人工编辑或并发操作产生漂移。
4. 统计、列表、分组、资产树、导出、报告、风险引用对“问题数 / 观测数”使用同一口径。
5. 兼容现有 `duplicate_of` 与 `finding_cases` 数据，迁移幂等。

### 1.2 非目标

- 不修改 finding 指纹算法本身（指纹规则如需调整另行设计）。
- 不删除、不改写原始 finding 行及其证据、状态、复测、流量绑定。
- 不做多层树（父 → 子 → 孙），父子深度固定为 1。
- 首期不改风险验证（只读 / POC）的命中与验证流程，只改 finding 关联和计数口径。
- 默认不做跨企业自动归并（见 §8 开放问题）。

## 2. 现状盘点（代码事实）

| 组件 | 现状 | 本设计的处理 |
| --- | --- | --- |
| `findings` 行 | 每次观测一行；保留 `task_id`、`node_id`、`asset_ids`、evidence、status、`poe_level`、`verification_status`、`verification_note`、`counterevidence`、`confidence_rationale`、复测与流量绑定 | 作为**子项（观测）**，不改写、不删除 |
| `findings.fingerprint` / `dedup_key` / `duplicate_of` / `dedup_bypass` | `insertFindingRow` 让首个身份成为 canonical（`dedup_key` 唯一），后续同指纹观测 `dedup_key=''` 并写 `duplicate_of` 指向 canonical；`findingFingerprint` 由漏洞类目、资产引用（无资产时用 task）与 evidence 的 subject/参数生成；默认列表、统计、资产树、导出均过滤 `duplicate_of IS NULL` | 保留为**精确同指纹**关系；纳入同一个问题组；成员表记录 `match_kind='fingerprint'` |
| `finding_cases`（迁移 0128） | `task_id NOT NULL`，任务内语义归并；有 `finding_case_members`（`UNIQUE(finding_id)`）、`finding_case_blocks`（按 task 的成对阻断）、`finding_case_events`、`finding_case_reviews`；case 自带 title / summary / severity / report / report_version / state(active\|dissolved) | **升级为全局问题组**：`task_id` 改为来源（可空），成员可跨任务；复用现有报告、事件、评审、阻断能力和接口 |
| finding case API | `GET/POST /api/tasks/{id}/finding-cases`、`GET /api/exploration/finding-cases/{id}`、`merge`、`detach`、`review`、`PATCH report` | 扩展为全局接口；task 入口保留为兼容包装 |
| 发现页视图 | `view` ∈ `flat` / `grouped`（按任务，`GET /api/exploration/findings/groups`）/ `asset`；`showDuplicates = false` 写死，重复项开关已移除 | 新增“按问题”视图；保留“全部发现 / 按任务 / 按资产” |
| 发现详情页 | tabs：Overview / Exploration graph；`FindingCasePanel` 在 finding 详情中展示当前任务内的 case | 新增父项（问题）详情页；子 finding 详情显示“所属问题”；`FindingCasePanel` 收敛到统一的问题模型 |
| 统一资产引用 | `finding_asset_refs` → `asset_refs` → `asset_owner_scopes`（公司口径），已是跨外网/内网/云的统一事实源 | 父项的资产、公司聚合沿用这一事实源 |
| 风险关联 | `risk_intel_finding_links`（`manual` / `created_from_risk`） | 后续改为引用问题（见 §6.3、§8） |

关键结论：目前“同指纹重复观测”和“任务内语义合并”是两套机制；本设计把二者收口到**同一个用户可见的问题组**下，`duplicate_of` 仍是观测层的精确指针，不再作为页面上的独立“重复项”概念。

## 3. 概念与数据模型

### 3.1 术语

| 术语 | 含义 |
| --- | --- |
| 父项 / 问题（Issue / Case） | 聚合实体，有独立 id；不是 `findings` 行，不能作为子项参与再归并 |
| 子项 / 观测（Finding / Observation） | `findings` 表的一行；保留原始任务、节点、资产、证据、状态、验证、复测、流量 |
| 主发现（primary finding） | 可选指针，指向用于展示、报告和默认跳转的代表子项；不改变其他子项身份 |
| 归并建议（suggestion） | 规则或 AI 给出的候选归并，处理前不形成真实成员关系 |

### 3.2 不变量

1. **唯一归属**：一个 finding 最多属于一个 active case。现有 `finding_case_members UNIQUE(finding_id)` 已满足；跨 case 合并通过移动成员实现。
2. **深度固定为 1**：case 不能作为 member，也不能被“合并成某个 case 的成员”。合并两个 case 等于把源 case 的成员移动到目标 case 并解散源 case。
3. **子项原样保留**：归并、移出、解散都不修改 finding 的原始字段；任务删除导致 `findings.task_id` 置空时，成员关系保留。
4. **单例策略**：自动归并只在同一问题出现 ≥2 条观测时建组；单条 finding 不建隐式 case，在“按问题”视图中作为独立行展示。人工可显式新建问题并先挂 1 条成员，后续继续增长。
5. **父项是投影**：父项的计算字段不是独立事实源，真值永远是子项；派生列只是为列表过滤/排序/分页准备的可重建缓存。

### 3.3 表结构草案（沿用 `finding_cases` 命名，字段待实施时按现有列名核对）

现有 `finding_cases` / `finding_case_members` / `finding_case_blocks` / `finding_case_events` / `finding_case_reviews` 的 `task_id` 均为 `NOT NULL`，全局化时需要一并改为可空或改为来源字段。

```sql
-- finding_cases：问题 / 父项
-- 已有：id, task_id, title, summary, severity, report, report_version, state, created_by, created_at, updated_at
-- 增补：
--   root_cause TEXT               根因摘要（可从标题/摘要提炼，可人工改）
--   primary_finding_id BIGINT     主发现（主发现移出/删除时置空）
--   report_mode TEXT              auto | manual
--   report_dirty BOOLEAN          子项变化后自动报告待刷新
--   report_zh TEXT                父项报告中文译文（沿用 finding 的 report / report_zh 缓存方式）
--   report_source_digest TEXT     生成输入摘要（成员集合 + 各子项报告/证据版本），用于判断过期
--   report_state TEXT             none | generating | ready | failed
--   report_generated_at TIMESTAMPTZ
--   report_generated_by TEXT      auto-ai | manual-edit | merge-carried | restore
--   version BIGINT                重算/人工修改版本，供缓存与前端轮询
--   first_seen_at / last_seen_at  子项最早/最晚发现时间
--   member_count / asset_count / task_count / source_count
--   severity                      派生：子项最高严重级别
--   status_summary / verification_summary / retest_summary JSONB
--   recomputed_at                 最近一次重算时间

-- finding_case_members：子项归属
-- 已有：case_id, finding_id, added_by, added_at；UNIQUE(finding_id)
-- 增补：role(primary|member), match_kind(fingerprint|semantic|manual), confidence, reason

-- finding_case_blocks：人工阻断自动再次归并
-- 现有 PK(task_id, finding_a, finding_b) 是任务范围；全局化方案见 §5.2（全局作用域或 finding ↔ case 排除表）

-- finding_case_events / finding_case_reviews：已有审计与评审结构，task_id 改为可空/来源

-- finding_case_report_versions：父项报告的不可变版本史
--   id, case_id, version, report, report_zh, source_digest,
--   source_members JSONB        每个来源子项的 finding_id、report/evidence 版本与内容 hash
--   generator, model, prompt_version, created_by, created_at, note
```

### 3.4 派生与缓存

- **身份与人工字段**存父项：`title`、`root_cause`、`primary_finding_id`、`report`（及 `report_mode`）。
- **父项报告是独立文档**：`report` / `report_zh` / `report_version` 属于父项，由全部 active 子项报告汇总生成（规则见 §4.3）；每次生成或人工编辑写一条 `finding_case_report_versions`，保存输入快照与来源子项版本，可追溯、可回滚。
- **计算字段**由统一重算函数写入父项缓存列：时间、计数、最高严重级别、状态/验证/复测分布、`report_dirty`。
- 列表按父项过滤/排序时读取缓存列；详情页和测试用实时聚合校验缓存。任何漂移由对账任务修复并记录。

## 4. 父项字段与汇总规则

| 字段 | 来源 / 规则 | 是否可人工编辑 |
| --- | --- | --- |
| 标题 | 默认取主发现的名称；无主发现时取最早的 confirmed 子项，再退回最早子项 | 可 |
| 根因摘要 | 默认取主发现摘要；可人工修改 | 可 |
| 严重级别 | 所有 active 子项的最大值：`critical > high > medium > low`；同时保留各子项原始级别 | 首期不提供覆盖 |
| 状态（triage） | 由子项 `status` 聚合，规则见下 | 不可；只能改子项状态 |
| 验证状态 / PoE | `poe_level` 取子项最大值；`verification_status` 按 `verified > unverified > blocked > not_assessed`，全部 `false_positive` 时取 `false_positive`；同时保存各状态计数 | 不可 |
| 复测 | 任一子项 `pending/running` → `active`；否则按最近结果汇总 passed / failed / unknown 计数 | 不可 |
| 首末发现时间 | `MIN(child.created_at)` / `MAX(child.created_at)` | 不可 |
| 子项数 / 资产数 / 任务数 / 来源数 | active 成员数；`finding_asset_refs` 去重资产数；`task_id` 去重（含未归属） | 不可 |
| 资产与公司归属 | 通过 `finding_asset_refs → asset_refs → asset_owner_scopes` 聚合；规则见 §6.2 | 不可 |
| 报告 | 父项独立汇总报告，输入为全部 active 子项（详见 §4.3）；`auto` 模式在输入变化后标记过期并可按策略重新生成；`manual` 模式子项变化只置 `report_dirty=true`，不覆盖正文 | 可（改后为 manual，产生新版本） |

### 4.1 状态聚合建议规则（按优先级取第一条命中）

1. 任一子项 `confirmed` → `confirmed`（同时显示 `N/M 已验证`）。
2. 否则任一 `in_progress` → `in_progress`。
3. 否则任一 `pending` → `pending`。
4. 否则子项全部为 `fixed` → `fixed`；全部为 `resolved` → `resolved`；全部为 `false_positive` / `ignored` / `risk_accepted` 时取对应状态。
5. 其余关闭状态混合 → `mixed`（前端显示分布，不伪造单一状态）。

说明：`duplicate` 状态只描述观测本身（同指纹重复），不单独决定父项状态。

### 4.2 重算规则

- **触发点**：finding 入库并自动归并、成员加入/移出、子项任何影响汇总的字段变化（status、severity、verification_status、poe_level、复测、资产引用、task_id、报告）、主发现更换、解散、合并。
- **同一事务内重算**：成员变化与父项重算在同一数据库事务提交；重算前按现有 `finding_case_lockTx` 的模式对 case id 加事务级 advisory lock。
- **批量操作**：先收集受影响的 case id，排序后逐个重算，避免死锁；每个 case 只算一次。
- **幂等**：`recomputeFindingCase(tx, caseID)` 可重复调用，结果一致；`version` 仅在内容实际变化时递增。
- **对账**：周期性 reconcile 任务比对缓存列与实时聚合，修正漂移并写日志；它只修复缓存，不改成员关系。
- **空组**：最后一个子项被移出或删除时，case 自动 `dissolved` 并记录事件，不保留空 case。

### 4.3 父项独立汇总报告

**定位**

- 父项报告是面向阅读、复制、导出的**一等文档**：一条问题一份报告，默认不需要逐个打开子 finding 报告。
- 子 finding 报告仍保留，用途是证据来源与下钻；父项报告只汇总和引用，不改写子报告。
- 主发现（primary finding）只决定默认标题与跳转，不决定报告正文——报告必须覆盖全部 active 子项。

**生成输入**

- 全部 active 子项：`report`（为空回退 `summary` / `evidence`）、`report_zh`、`severity`、`status`、`verification_status`、`poe_level`、`verification_note`、`counterevidence`、`confidence_rationale`、复测结果、资产引用、所属任务与发现时间、证据/流量索引。
- `duplicate_of` 观测默认只计入“观测数 / 同指纹重复数”，不重复把相同报告喂给生成器；内容以 canonical 子项为准。
- 生成输入快照记录每个来源子项的 finding id、report / evidence 版本（复用 `evidence_version` / `report_evidence_version`，或对 report 正文计算 hash）、是否为重复观测；`report_source_digest` 为排序后快照的摘要。
- 超长报告按现有 finding 报告的长度策略截断或先做确定性摘要，保留来源引用索引；不把完整原始流量和大段 evidence 全量塞进上下文。

**生成方式与固定骨架**

- 两段式：先做确定性聚合（按子项分组、去重相同根因与修复建议、检测冲突），再生成叙述；沿用现有报告生成/翻译的任务队列与缓存机制（`report_zh` 的 compare-and-set 缓存模式可直接复用）。
- 报告骨架（可按模板演进）：
  1. 概览：标题、最高严重级别、聚合状态、影响一句话、根因一句话
  2. 影响范围：资产、任务、首次/最近发现时间、观测数与独立资产数
  3. 根因与触发条件（合并去重）
  4. 验证与复现：合并 PoC / 复现步骤 / 证据，标注各结论的验证等级与来源子项
  5. 修复建议（合并去重）
  6. 子项差异与冲突：严重级别、验证结论、修复建议不一致时逐条列出，不静默融合或平均
  7. 来源索引：每个子项的 id、任务、资产、发现时间、子报告版本，可点击回到子 finding
- 报告内关键断言附来源子项引用（如 `[#12, #18]`），前端渲染为可点击徽标；没有来源的推断必须显式标注，不能伪装成已证实结论。

**过期、重生成与人工编辑**

- 过期判断：子项加入/移出/解散，或子项 `report`、`report_zh`、`evidence_version`、`report_evidence_version` 变化 → `report_source_digest` 不匹配 → `report_dirty=true`；生成动作本身不改变输入 digest，避免自触发循环。
- `auto`：可配置为输入变化后异步自动重生成（按 case 单飞、去抖），或仅在打开详情时按需生成；生成中 `report_state=generating`，失败 `failed` 可重试，不阻塞成员变更与父项重算事务。
- `manual`：子项变化只显示过期提示，**绝不覆盖人工正文**；用户点“重新生成”生成新版本，旧版保留可回滚。
- 人工编辑：`PATCH report` 创建新版本（`generator=manual-edit`）并切到 `manual`；可基于当前自动稿修改。
- 版本：每次生成、编辑、恢复都写一条不可变 `finding_case_report_versions`，父项 `report_version` 指向当前版本；支持查看历史、对比与恢复（恢复也产生新版本，不删除历史）。
- 语言：沿用 `report` + `report_zh` 双字段（中文译文按正文比较并缓存，正文变化即失效）；切换语言、复制、导出使用同一版本。
- 合并/拆分：合并后目标为 `manual` 保留正文并标记过期，源报告快照进版本/事件；目标为 `auto` 直接按新成员重生成。移出/拆分后父项 digest 变化并标记过期，被移出子项不带走父项历史版本；解散后报告在版本史中只读保留。
- 权限：服务端只按当前 case 可见的子项生成；默认禁止跨企业归并（见 §10），避免把其他企业子报告汇总进当前企业可见的报告；阅读与生成/编辑分别走 View / Operate 权限。

## 5. 归并与拆分流程

### 5.1 自动路径

1. **入库与同指纹判定**：沿用 `insertFindingRow` 的 fingerprint / `dedup_key` / `duplicate_of` 逻辑，不改判定规则。
2. **同指纹归属**：
   - 新观测 `duplicate_of` 指向的 canonical 已有 active case → 新观测加入该 case（`match_kind=fingerprint`，保留 `duplicate_of`）。
   - canonical 尚无 case，且此前只有它自己 → 用 canonical + 新观测创建 case，`primary=canonical`。
   - 若 canonical 自己已属于某个 case，新观测直接进入该 case；不会为同一 finding 建立第二个归属。
3. **跨任务语义候选**：复用现有 `FindingsSharingAssets`、task relations 与 dedup 池 / AI 建议；命中后写归并建议（含置信度、理由、候选 case）。
4. **自动 vs 建议**：
   - 高置信且策略开启：自动加入 case，写事件（`match_kind=semantic`，记录置信度与理由）。
   - 中等置信：进入“待确认归并”，不改变成员关系。
   - 低置信或无候选：保持独立 finding。
5. **AI 边界**：AI 只参与“是否同一根因”的候选与理由；父项状态、严重级别、验证结论始终由确定性规则从子项派生，不由 AI 直接写入。
6. **跨企业**：自动归并默认仅在归属同一企业（或都未归属）的 finding 间进行；跨企业不做自动归并（见 §8）。

### 5.2 手动路径

- **新建问题**：发现页多选 finding → “归并为问题”（父项初始成员即所选 finding，`match_kind=manual`）。
- **合并到已有问题**：多选 finding → 选择目标 case；或父项详情 → “合并到另一问题”。
- **移出子项**：父项详情或展开行内 → “移出”；剩余成员重算，父项为空则自动解散。
- **拆分**：父项详情勾选若干子项 → “拆分为新问题”（新 case 取所选成员，源 case 重算）。
- **解散**：移除全部成员，case 置 `dissolved`，事件与历史报告只读保留。
- **阻断再次自动归并**：移出后，在全局阻断表中登记“该 finding 与剩余成员”的成对阻断（沿用 `finding_case_blocks` 语义；若成员规模大，后续可改为 finding ↔ case 排除表，见 §8）。人工把被阻断项重新合并需显式确认，并删除相应阻断、写事件。

### 5.3 两个 case 合并

- 目标 case 吸收源 case 的全部成员；已被其他 case 占用的 finding 跳过并在响应中列出冲突，不静默改归属。
- 源 case 置 `dissolved`，写事件；两侧阻断去重合并。
- 报告取舍：目标为 `manual` 时保留目标正文并标记过期（有新子项），源为 `manual` 且与目标不同时在版本/事件中保存源报告快照，由用户决定是否重新生成或覆盖（首期不自动覆盖）；目标为 `auto` 时按合并后的成员重新生成。
- 整个合并事务内对两个 case 加锁、按 id 顺序处理并各重算一次；重复请求幂等返回当前状态。

## 6. API 与计数口径

### 6.1 API 草案（命名可按现有风格调整）

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/exploration/finding-cases` | 全局问题列表；复用 `findingFilterFromQuery` 过滤子项；按父项分页；返回派生字段与前 N 个子项预览 |
| `GET /api/exploration/finding-cases/{id}` | 父项详情 + 子项分页 |
| `POST /api/exploration/finding-cases` | 人工新建问题（传成员 finding ids） |
| `POST /api/exploration/finding-cases/{id}/merge` | 加入成员 / 合并源 case（扩展现有 merge） |
| `POST /api/exploration/finding-cases/{id}/detach` | 移出子项（现有，全局化） |
| `POST /api/exploration/finding-cases/{id}/dissolve` | 解散问题 |
| `POST /api/exploration/finding-cases/{id}/split` | 拆分所选成员为新问题 |
| `PATCH /api/exploration/finding-cases/{id}` | 修改标题 / 根因 / 主发现等人工字段 |
| `PATCH /api/exploration/finding-cases/{id}/report` | 人工编辑父项汇总报告（产生新版本，`report_mode` 切为 `manual`） |
| `POST /api/exploration/finding-cases/{id}/report/generate` | 按当前 active 子项生成/重生成汇总报告；异步返回 `202` + `report_state=generating`，支持幂等（`source_digest` 相同则复用）与 `force` |
| `GET /api/exploration/finding-cases/{id}/report/versions` | 报告版本列表（含来源摘要、生成方式、时间、操作人） |
| `GET /api/exploration/finding-cases/{id}/report/versions/{version}` | 指定版本的正文、译文与来源子项快照 |
| `POST /api/exploration/finding-cases/{id}/report/versions/{version}/restore` | 以历史版本创建新版本（不删除历史） |
| `POST /api/exploration/finding-cases/{id}/recompute` | 手动重算（运维 / 修复入口） |
| `GET /api/exploration/finding-cases/suggestions` + accept / reject | 归并建议（Phase 3） |

现有的 `GET/POST /api/tasks/{id}/finding-cases` 保留为任务范围兼容入口，供任务详情面板使用；返回结构只追加字段，不删除旧字段，保证滚动升级期间旧页面可用。

### 6.2 计数口径

与 `findings-page-review-and-optimization.zh-CN.md` 的 F2 口径对齐，不重用已有名字：

| 指标 | 定义 |
| --- | --- |
| `issue_count` | 当前筛选与权限范围内命中的 active case 数（按问题视图分页的 `total`） |
| `observation_count` | 命中的子 finding 行数（含 `duplicate_of` 观测） |
| `unique_observation_count` | 命中的 canonical finding 行数（`duplicate_of IS NULL`） |
| `matched_member_count` | 单个问题下命中当前筛选的子项数，用于“命中 N / M 项” |
| `task_group_count` | 现有“按任务”视图的组数，保持原语义不变 |

规则：

- 列表分页以父项为单位，`total = issue_count`；展开后的子项在父项内单独分页。
- 统计卡片同时给出 `issue_count` 与 `observation_count`，不提供没有说明的 `total`。
- **筛选作用于子项行**：任一子项命中筛选，父项就出现；父项头部的严重级别、状态等派生值始终基于全部 active 成员计算，另外标注“命中 N / M 项”，避免同一问题在不同筛选下级别漂移。
- 导出元数据写明口径（问题聚合 / 观测明细）；默认导出问题聚合，明细可选。
- 公司可见性：问题的可见范围由成员 finding 的权限与公司范围决定；公司筛选只展示“该企业存在命中成员”的问题，且子项列表只返回当前范围内可见的成员，避免跨企业泄露。默认不允许跨企业自动归并。
- 风险：`risk_intel_finding_links` 后续改为引用问题（至少引用主发现并解析到所属问题），同一问题只生成一条风险，不因观测数增加而重复计数（Phase 3）。

## 7. 页面交互

### 7.1 发现页

- 视图改为：**按问题（新） / 全部发现 / 按任务 / 按资产**；“按问题”默认，用户可切回“全部发现”。
- 父项行：折叠箭头 + 严重级别 + 问题标题（附根因摘要）+ 聚合状态 + 子项数 + 资产数 + 涉及任务数 + 最近发现时间。折叠箭头切换展开，标题进入父项详情。
- 展开区：行内嵌套紧凑的 finding 表格（复用现有子表格样式与表内滚动规范），显示子项的严重级别、名称、状态、验证、资产、任务、时间；默认每页 5–10 条，支持“查看全部”跳到父项详情子项 tab；可勾选、移出、打开子 finding 详情。
- 展开行与父项行提供“汇总报告”快捷入口，直接打开父项详情的报告 tab；不需要逐个打开子 finding 报告。
- 单条独立 finding 无折叠箭头，直接进入原详情页。
- 筛选、排序、搜索保持现有能力：筛选作用于子项；排序可按父项级别、最近发现、子项数；展开状态可选写入 URL（如 `open=<caseId>`）便于刷新/分享，其余交互状态沿用现有 reducer。
- 数量显示：顶部与分页标注“N 个问题 / M 条观测”；不使用模糊的“总数”。

### 7.2 父项详情页

- 路由建议：`/function/findings/issue?id=<caseId>`（或复用 `/function/findings/detail` 加 `scope=issue`，实施时按现有路由风格定）。
- Tabs：**汇总报告（默认）** / 概览（派生指标、严重级别/状态/验证分布、资产、涉及任务、时间线）/ 子项（分页表）/ 变更记录（events）。
- 汇总报告 tab：顶部展示生成时间、来源子项数与 `report_source_digest` 摘要状态；`report_dirty` 时显示过期横幅（“有新子项 / 子项报告已更新，重新生成”）；提供“生成 / 重新生成”“编辑”“历史版本”“复制 / 导出”“语言切换”。正文关键结论的来源以子项徽标呈现，点击跳到对应子 finding。人工编辑后显示“手工版已锁定，不会被自动覆盖”。
- 操作：合并发现、移出子项、拆分、解散、设为主发现、生成/重新生成报告、重新计算。

### 7.3 子 finding 详情页与任务详情

- 子 finding 详情页顶部增加“所属问题”链接与“移出问题”操作（仅成员可见时显示）。
- 任务详情的 findings tab 继续显示该任务自己的 finding；属于问题的行显示“所属问题”徽标与跳转，计数仍按任务范围，不混用全局问题数。
- 现有 `FindingCasePanel` 的任务内归并能力收敛到问题模型，不再保留两套用户可见的“合并”概念。

### 7.4 空态与边界

- 空问题不允许存在；自动解散有事件记录。
- 手工创建的单成员问题显示“1 个子项”，不隐藏。
- `duplicate_of` 观测作为子项展示时标注“同指纹重复”，与语义归并子项区分。
- 中英文 i18n 同步补齐（问题 / 子项 / 观测数 / 移出 / 拆分 / 解散等）。

## 8. 迁移与分阶段落地

### 8.1 数据库迁移

- 编号：实施时取当时最新迁移的下一个（当前最后为 `0167_scan_node_work_requeued.sql`，预计 `0168_finding_cases_global.sql`）。
- 扩展现有 `finding_cases` 及关联表：`task_id` 改为可空/来源字段；增加 §3.3 的派生列与索引；全局阻断表或等效方案；索引至少覆盖 `finding_cases(state)`、`(state, last_seen_at DESC)`、`finding_case_members(case_id, added_at)`（`UNIQUE(finding_id)` 已有）。
- 回填（幂等，沿用 `finding_dedup_backfill_version` 的 settings 版本键模式，如 `finding_case_backfill_version`）：
  1. 现有 `finding_cases`：`task_id` 转为来源，补齐派生字段并重算；现有成员保持不变。
  2. 现有 `duplicate_of`：对每个有重复观测的 canonical，若 canonical 尚未在任何 case 中 → 创建 case（canonical + 其 `duplicate_of` 观测，`primary=canonical`，`match_kind=fingerprint`）；若已在某 case → 把这些重复观测加入该 case（已在其他 case 的跳过并记录）。
  3. 现有 `finding_cases.report` 非空的：写入 `finding_case_report_versions` v1，标记 `report_mode=manual`，保留原文；`report_source_digest` 置空使其显示过期，可随时重新生成。空报告保持未生成状态。
  4. 回填按确定性顺序处理（case id / finding id），依赖 `UNIQUE(finding_id)` 防重；最后统一重算并跑对账 SQL。
- 回滚：迁移只做追加列与可空放宽，旧读路径在 Phase 1 保持可用；回填版本键可重置后幂等重跑。

### 8.2 分期

| 阶段 | 内容 | 通过条件 |
| --- | --- | --- |
| Phase 1 数据与 API | 迁移、重算函数与锁、全局列表/详情/合并/移出/拆分/解散 API、报告版本存储与人工编辑版本化、回填与对账、DB/API 测试；不改 UI | 旧接口兼容；迁移幂等；派生列与实时聚合零差异；并发合并有确定结果；报告版本可追溯 |
| Phase 2 页面与交互 | “按问题”视图与折叠子表、父项详情页（汇总报告 tab 默认：生成/过期提示/版本/语言/导出）、子项所属问题、合并/移出/拆分/解散入口、i18n、reducer 测试 | 展开/分页/筛选/返回刷新行为稳定；问题数与观测数在列表、卡片、分页一致；打开问题即可阅读完整汇总报告，无需逐个看子报告；无 N+1 请求 |
| Phase 3 自动化与全局口径 | 归并建议与可配置自动归并、AI 理由、汇总报告自动重生成与冲突检测、翻译缓存、风险引用问题、报告/导出/看板统一口径、复测聚合、对账任务 | 自动归并可关闭、可审计、可撤销；风险不因观测增加重复；导出与页面口径一致；报告自动刷新不覆盖人工版 |
| Phase 4 可选增强 | 批量操作、问题时间线增强、报告模板/差异对比增强、按问题的资产树聚合 | 视实际使用反馈再定 |

## 9. 测试矩阵与验收

### 9.1 DB / 重算

- 唯一归属：同一 finding 并发加入两个 case，只有一个成功，另一个返回冲突。
- 深度：case 不能成为成员；不能把 case 合并进自己的成员集合。
- 重算：子项 status / severity / verification_status / poe_level / 复测 / 资产引用 / task_id 变化后，父项派生列全部更新，`version` 递增；批量变化只重算一次。
- 成员操作：加入、移出、拆分、合并、解散；移出产生阻断且自动建议不能再次归并；重新人工归并可解除阻断。
- 空组：最后一个成员移除后 case 自动 dissolved；不会存在 member_count=0 的 active case。
- 父项汇总报告：
  - 输入覆盖全部 active 子项（report 为空时回退 summary/evidence；`duplicate_of` 观测只计数不重复喂同一份报告）。
  - 任何成员变化或子项 report / evidence 版本变化都会改变 `report_source_digest` 并置 `report_dirty`；生成动作本身不触发再次过期。
  - `manual` 模式子项变化不覆盖正文；编辑、重新生成、恢复版本都产生新的不可变版本且 `report_version` 递增；`report_zh` 随正文版本失效。
  - 子项结论冲突（严重级别/验证结论/修复建议不一致）在报告第 6 节显式列出，不被静默丢弃或平均。
  - 生成失败保持 `failed` 可重试且不阻塞成员变更事务；同一 case 并发触发只有一次生成在跑（单飞）。
  - 复制、导出默认使用父项当前版本汇总报告；版本恢复不删除历史。
- 回填：从 `duplicate_of` 与既有 `finding_cases` 迁移后数量对账；重复执行回填无新增行。
- 口径：任意筛选下 `issue_count`、`observation_count`、`matched_member_count` 与展开后子项列表/导出可互相复算。
- 权限：公司/资产范围只影响可见成员；跨企业自动归并不发生。

### 9.2 Server / Web

- API 权限（View / Operate）、审计事件、幂等（重复 merge/detach/dissolve 返回一致状态）、任务兼容端点不回归。
- 报告接口：generate 幂等与 `force`、versions 列表/详情/恢复、编辑切 manual、生成/编辑权限分离、生成中与失败状态可查询。
- 前端 reducer：展开/收起、父项分页、展开后子项独立分页、勾选范围（父项 vs 子项）、URL `open` 恢复、筛选切换清理旧选择、多语言。
- 性能：父项列表单次查询 + 预览固定次数，不随展开组数量放大；大数量级下检查查询计划与分页索引。

### 9.3 验收（Phase 1 + 2 完成）

- 发现页“按问题”默认可折叠查看同一问题的所有子 finding，展开/收起、分页、筛选、刷新一致。
- 父项所有计算字段与子项实时聚合一致，重算可重复、可对账。
- 归并、移出、拆分、合并、解散都不丢失原始 finding、证据、状态、复测、流量与任务来源。
- 列表、统计卡片、分页、导出、报告对问题数与观测数的数字互相可解释。
- 父项默认打开即可阅读覆盖全部 active 子项的汇总报告，关键结论可追溯到来源子项；子项报告更新或成员变化会提示过期，人工版不会被自动覆盖。
- 现有 `duplicate_of` 与任务内 `finding_cases` 数据无损迁移，旧接口在滚动升级期间保持兼容。

## 10. 开放问题（逐步收敛）

1. **命名**：UI 用“问题”还是“归并组 / 父 finding”；表名是否继续沿用 `finding_cases`。
2. **默认视图**：是否将“按问题”设为默认，还是保留“全部发现”为默认并把“按问题”放第二位。
3. **状态汇总**：§4.1 的规则是否接受；是否允许人工覆盖父项状态/严重级别（当前建议不允许，只允许编辑标题、根因、主发现、报告）。
4. **自动归并**：AI / 规则自动归并默认开启还是仅建议；置信度阈值；是否仅限同资产或同企业。
5. **跨企业归并**：建议默认禁止，仅允许同企业（或都未归属）自动归并；跨企业是否永久禁止或仅管理员可手动合并（并仍按公司权限过滤子项展示）。
6. **重复观测展示**：`duplicate_of` 观测是否全部作为子项列出（建议是，并标记“同指纹重复”），还是折叠在 canonical 下只显示计数。
7. **阻断粒度**：移出后沿用成对阻断 `finding_case_blocks`，还是改为 finding ↔ case 排除表（成员多时的成本更低）。
8. **合并/重新生成时的人工报告取舍**：两个 case 都有人工报告时目标保留、源保存快照；重新生成覆盖人工版前是否必须二次确认（当前建议必须确认）。
9. **风险引用**：`risk_intel_finding_links` 是否直接改挂 case（建议是），历史链接如何迁移。
10. **看板主口径**：总览和统计卡片以 `issue_count` 为主、`observation_count` 为辅，是否需要可切换。
11. **汇总报告自动刷新策略**：子项变化后默认自动异步重生成，还是只在打开详情/手动点击时生成；去抖窗口与失败重试次数。
12. **汇总报告语言与模板**：默认先生成中文还是保持子项原文语言再翻译；模板是否允许按漏洞类目定制。
13. **原始证据纳入深度**：报告正文引用多少原始 evidence / 流量，是否提供“仅摘要”和“含证据”两档。

## 11. 预估代码落点

- 数据库：`db/migrations/0168_finding_cases_global.sql`、`db/finding_cases.go`、`db/findings.go`、新增重算 / 对账与 `finding_case_report_versions` 存取文件及对应 `*_test.go`。
- 服务端：`server/finding_case_api.go`（含报告 generate / versions / restore）、`server/findings_groups.go`、`server/server.go` 路由、复用 `server/finding_report_zh.go` 的翻译缓存模式、相关 API 测试。
- 前端：`web/src/app/(main)/function/findings/page.tsx`、`_components/findings-table.tsx`、`_state/findings-page.reducer.ts`、`detail/page.tsx`、`detail/finding-case-panel.tsx`、新增问题详情页、`web/src/lib/api.ts`、`web/src/lib/types.ts`、i18n 词典、对应 `*.test.mjs`。
