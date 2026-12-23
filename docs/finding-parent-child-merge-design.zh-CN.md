# Finding 父子归并（问题聚合）设计

状态：v1.1 已实施（Phase 1–4 全部；全局问题表与投影、关系边与连通性、企业一致性、汇总报告 worker 与不可变版本、归档 sidecar 格式 4、风险问题口径、发现页“按问题”视图、问题详情页与手动归并对话框、i18n；同根因与组合提升规则建议、自动采纳开关、复测聚合进报告摘要、周期性对账任务、issue 口径异步导出、成员/观测命中计数、子项独立分页、URL 深链与总览页 issue 卡片；批量操作、按问题资产树、时间线、关系图、报告模板与版本差异，详见 §8.3、§8.4）
日期：2026-12-23
范围：全局发现页 `/function/findings`、finding 详情页、finding case 能力，以及与任务 / 资产 / 风险 / 报告 / 导出的计数口径
关联：[`findings-page-review-and-optimization.zh-CN.md`](findings-page-review-and-optimization.zh-CN.md)、[`risk-verification-workflow.zh-CN.md`](risk-verification-workflow.zh-CN.md)

> 修订：v0.2 引入父项独立汇总报告；v0.3 将归并明确为**关系驱动**——归并不是任意分组，必须是可解释的关系（重复、同根因不同触发、组合提升等），并补齐关系类型 / 关系边 / 组合定级；v0.4 完成第二轮全链路 review（删除/级联、两套 finding id、报告写入与译文失效、风险与导出、跨企业可见性、建议持久化等，见 §12 R16–R27）；v0.5 完成第三轮代码核实（任务外键级联、归档恢复、历史审计留存、统计兼容、全响应面、真实权限语义、风险动态解析、报告 worker 对接、迁移回滚边界、关系约束与不可变版本等，见 §12 R28–R43）；v0.6 完成第四轮代码核实（复测表重算旁路、归档 sidecar 与快照一致性、`data_versions` 对新表的覆盖、旧 `FindingCase.task_id` 兼容契约、`duplicate_of` 的全部改写路径、detach 与永久阻断/重复身份冲突的语义定案、closure 捕获时机，见 §12 R44–R50 与 §5.4）；v0.7 完成第五轮代码核实（Agent / triage 工具的直接写入口、advisory 锁命名空间与加锁顺序、“成员 / 有效成员”口径与派生级别、主发现指针维护，见 §12 R51–R54 与 §5.5）；v0.8 完成第六轮代码核实（归档恢复保留原 id、不重映射，恢复时 `dedup_key` 冲突与 `duplicate_of` 失效需要身份层重建；suggestions 表补齐 detach 动作与幂等结果字段；旧 `report_version` 迁移连续性；closure 补齐合并/拆分溯源，见 §12 R55–R58）。

## 0. 结论

采用**“问题（父）+ 观测（子）”**的一层聚合模型：

- 父项（Issue / 归并组）是独立的聚合实体，不是一条普通 `findings` 行；子项是原始 finding 观测，保留完整来源、证据与状态，只增不删。
- **归并必须由关系驱动**：成员之间必须存在已记录的关系边，且关系边必须把成员连成一个连通整体。允许的关系类型：同指纹重复、同一漏洞的不同触发/证据、多个 finding 组合成更高风险的利用链/攻击路径（组合提升）、人工确认的其他关联（必须填写依据）。没有关系依据的 finding 不能凭空理由放进父项。
- 父项分两类（可混合）：**归并型**（同指纹重复、同根因不同触发）与**组合型**（多个 finding 组合成完整利用链或提升风险等级）。归并型的严重级别默认取子项最大值；组合型的严重级别可以高于任一子项，但必须记录组合链、提升依据并由人工确认，AI 只能给建议。
- 复用并升级现有 `finding_cases`（已有成员、报告、事件、评审、人工阻断，以及“至少 2 个成员、移出后少于 2 个自动解散、移出写永久成对阻断”等既有语义）；`findings.duplicate_of` 保留为“同指纹精确重复”指针。
- 父项的计算字段全部由子项与关系派生，子项、关系或成员变化时统一重算；只有标题、根因、主发现、关系说明、报告，以及经确认的组合严重级别允许人工编辑。
- 父项拥有**独立的汇总报告**：由服务端综合全部当前成员的报告/证据并按关系与组合链组织，默认只需要阅读和导出父项报告，子项报告作为证据来源与下钻入口保留。
- 发现页新增“按问题”视图：父项一行（带关系类型徽标）、展开后行内折叠显示子 finding；父项另有独立详情页（汇总报告为默认 tab），子 finding 详情页显示所属问题。
- 所有地方区分**问题数**与**观测数**，不再用一个模糊的 `total`；父项分页，子项只在其下分页。
- 分阶段落地：数据与 API → 页面与交互 → 自动关系识别与全局口径统一。

### 0.1 端到端链路

`入库(findings 行)` → `指纹/去重（canonical / duplicate_of）` → `关系识别（精确 / 语义 / 组合建议）` → `写关系边 + 成员（入库/归并同一事务）` → `父项重算（成员、关系、派生字段、severity、report digest）` → `汇总报告（过期判断 / 生成 / 版本）` → `列表 / 统计 / 风险 / 导出` → `展开子项或父项详情（报告 tab 默认）` → `移出 / 拆分 / 合并 / 解散` → `重算 + 事件审计`。

## 1. 目标与非目标

### 1.1 目标

1. 有关系的多个 finding 在列表中折叠成一个问题，子 finding 可持续增加，父项随子项与关系自动更新。
2. **每个归并都可解释**：为什么这个 finding 属于这个父项、是哪一种关系、置信度与依据是什么；组合提升必须能看到组合链与定级依据。
3. 归并可逆、可追溯：支持移出、拆分、合并、解散，任何操作都不丢失原始 finding 与证据。
4. 父项的派生值可复算、可对账，不因人工编辑或并发操作产生漂移。
5. 统计、列表、分组、资产树、导出、报告、风险引用对“问题数 / 观测数”使用同一口径。
6. 兼容现有 `duplicate_of` 与 `finding_cases` 数据，迁移幂等。

### 1.2 非目标

- 不做没有关系依据的批量分组；“人工确认的其他关联”也必须选类型、写依据。
- 不修改 finding 指纹算法本身（指纹规则如需调整另行设计）。
- 不删除、不改写原始 finding 行及其证据、状态、复测、流量绑定。
- 不做多层树（父 → 子 → 孙），父子深度固定为 1。
- 首期不改风险验证（只读 / POC）的命中与验证流程，只改 finding 关联和计数口径。
- 不做跨企业归并（Phase 1 起为硬边界，自动与手动均拒绝，见 §3.2 #10）。

## 2. 现状盘点（代码事实）

| 组件 | 现状 | 本设计的处理 |
| --- | --- | --- |
| `findings` 行 | 每次观测一行；保留 `task_id`、`node_id`、`asset_ids`、evidence、status、`poe_level`、`verification_status`、`verification_note`、`counterevidence`、`confidence_rationale`、复测与流量绑定 | 作为**子项（观测）**，不改写、不删除 |
| `findings.fingerprint` / `dedup_key` / `duplicate_of` / `dedup_bypass` | `insertFindingRow` 让首个身份成为 canonical（`dedup_key` 唯一），后续同指纹观测 `dedup_key=''` 并写 `duplicate_of` 指向 canonical；`findingFingerprint` 由漏洞类目、资产引用（无资产时用 task）与 evidence 的 subject/参数生成；默认列表、统计、资产树、导出均过滤 `duplicate_of IS NULL`；`dedup_bypass` 列已存在并被去重池 / `FindingByFingerprint` 读取，但当前代码没有写入入口（预留） | 保留为**同指纹精确重复**关系；自动归并必须尊重 `dedup_bypass`；纳入问题组时记录 `fingerprint_duplicate` 关系边；本设计首次为该列定义写入者（detach 重复观测＝强制独立，见 §5.4） |
| `finding_cases`（迁移 0128） | `task_id NOT NULL ... ON DELETE CASCADE`，任务内语义归并；`finding_case_events.task_id` / `finding_case_reviews.task_id` 也是任务级联，`finding_case_reviews.finding_id` 是 finding 级联；有 `finding_case_members`（`UNIQUE(finding_id)`）、`finding_case_blocks`（按 task 的成对永久阻断）；case 自带 title / summary / severity / report / report_version / state(active\|dissolved) | **升级为全局问题组 + 关系模型**：仅把 `task_id` 改成可空还不够，必须拆除旧 CASCADE 外键并重建为来源字段；成员可跨任务；事件/评审历史与来源任务解耦；新增 `group_kind`、`finding_case_relations` 等 |
| 现有 case 行为 | `CreateFindingCase` 要求同任务 ≥2 个 finding；`MergeIntoFindingCase` 检查成对阻断，冲突整体报错；`DetachFindingFromCase` 必须带 reason、对每个剩余成员写永久阻断、剩余 <2 时自动 `dissolved` 并释放成员；`UpdateFindingCaseReport` 用 `report_version` 乐观锁；`RecordFindingCaseReview` 的 `merged` 无理由会降级为 `independent`，但评审本身不改成员 | 这些语义保留并在全局化后继续成立；评审只作为判断证据，不再与“关系边决定归属”形成第二套变更入口（见 §3.2、§5、§6.1） |
| finding case API | `GET/POST /api/tasks/{id}/finding-cases`、`GET /api/exploration/finding-cases/{id}`、`merge`、`detach`、`review`、`PATCH report` | 扩展为全局接口；task 入口保留为兼容包装 |
| 发现页视图 | `view` ∈ `flat` / `grouped`（按任务，`GET /api/exploration/findings/groups`）/ `asset`；`showDuplicates = false` 写死，重复项开关已移除 | 新增“按问题”视图；保留“全部发现 / 按任务 / 按资产” |
| 发现详情页 | tabs：Overview / Exploration graph；`FindingCasePanel` 在 finding 详情中展示当前任务内的 case | 新增父项（问题）详情页；子 finding 详情显示“所属问题”；`FindingCasePanel` 收敛到统一的问题模型 |
| 统一资产引用 | `finding_asset_refs` → `asset_refs` → `asset_owner_scopes`（公司口径），已是跨外网/内网/云的统一事实源 | 父项的资产、公司聚合沿用这一事实源 |
| 统计 | `GET /api/exploration/findings/stats` 已经把筛选传给 `FindingStatsForFilter`，但返回的 `total/pending/critical/...` 全部是 finding 观测口径；默认排除 `duplicate_of`，`vulnclasses` 与任务下拉也按 finding 聚合 | 旧接口和旧字段保持观测口径不变；新增独立的问题统计接口，不能把旧 `total` 偷换成问题数（见 §6.3） |
| 报告字段 | finding 有 `report`、`report_zh`（译文缓存，随正文 change 失效）、`evidence_version`、`report_evidence_version`；另有 `findings.report_state` 是报告流程阶段（none/submitted/accepted/rejected/duplicate） | 父项报告沿用 `report` + `report_zh` + 版本/摘要思路；父项生成状态必须用不同列名 `report_status`，避免与 `findings.report_state` 语义冲突 |
| 报告生成机制 | finding 正文由 Agent 的 `update_finding_report` 写入；中文报告是请求触发、进程内单飞并按正文 CAS 缓存的 `report_zh` 翻译，不是后台报告生成队列 | 父项汇总报告需要新增真正可持久化的后台 worker，复用 `addSingletonRole`、LLM provider 解析和翻译 CAS 思路，但不能把“译文缓存”当“报告生成器” |
| 风险关联 | `risk_intel_finding_links` 保存到具体 finding；详情、命中数、`linked` 筛选、AI 复核事实和企业汇总分别直接 join/count | 不改存储 schema，但必须抽出统一的“finding → 当前问题”解析规则，并更新全部聚合/筛选/详情查询，不能只改详情（见 §6.3） |
| 复测 `finding_retests` | `CreateFindingRetest` / `StartFindingRetest` / `RecordFindingRetestResult` 只写 `finding_retests`（status / verdict / summary / evidence / finished_at）；仅 `FinishFindingRetest` 在 completed+fixed 时顺带写 `findings.status` / `verification_note` | 父项复测摘要与报告 digest 依赖它，故复测表变化也必须入重算队列（见 R44） |
| 归档 `task_archives` | `TaskArchiveFormatVersion=3`（兼容读 1..3）；`snapshotTaskArchive` 在单个 `REPEATABLE READ, READ ONLY` 事务里按固定查询清单序列化，`findings` 只是清单中的一项 | 问题 sidecar 必须在同一快照内采集，归档格式升到 4（见 R45） |
| 读缓存失效 | `cachedJSONRead` 键 = namespace + `data_versions(global)` + user/role + query；`0147_data_versions.sql` 的 statement trigger 只挂了 findings、finding_asset_refs、finding_retests 等表，**没有** `finding_cases` 系列 | 新/升级的问题表必须挂 `trg_suncrow_data_version`（见 R46） |
| 旧 case 前端契约 | `FindingCase.task_id: number` 为必填；`FindingCasePanel.openAdd` 用 `loadCandidates(String(caseData.task_id))` 拉当前任务候选 | 兼容 JSON 保留 `task_id`，且任务入口必须回填路由 task id（见 R47） |
| Agent case 工具 | `agent/finding_case_tools.go` 的 `FindingCaseTools()` 同时注入普通 worker（`tools.go`、`tools_insert.go`）与 `TriageTools`（fail-closed allowlist）；`merge_findings_into_case`、`update_finding_case_report`、`detach_finding_case_member` 由 Agent 直接调用并**写入** case、报告与永久阻断，actor 为 `t.worker`；`agent/triage_runner.go` 的系统提示明确指示 Agent 建组、写统一报告、移出成员 | 与“AI 只能出 pending 建议”直接冲突：所有 Agent 写工具必须收口为 suggestion-only / 只读，triage prompt 与工具清单一起改写（见 §5.5、R51） |
| 并发锁 | 现有 `findingCaseLockTx` 用 `hashtextextended('suncrow_finding_case:' \|\| taskID, 0)`；身份层用 `hashtextextended(fingerprint, 0)`、`SetFindingStatusTx` / `FinishFindingRetest` 也持有 fingerprint 锁 | 全局 case 锁必须用新的命名空间（不能复用 task 前缀+数值），并统一“先身份锁、后 case 锁（按 id 升序）”的顺序（见 R52） |

关键结论：目前“同指纹重复观测”和“任务内语义合并”是两套机制；本设计把它们收口到**同一个关系驱动的问题组**下。`duplicate_of` 仍作为观测层的精确指针；`finding_cases` 升级为“带关系边的问题组”；页面不再出现独立的“重复项”概念。

## 3. 概念与数据模型

### 3.1 术语

| 术语 | 含义 |
| --- | --- |
| 父项 / 问题（Issue / Case） | 聚合实体，有独立 id；不是 `findings` 行，不能作为子项参与再归并 |
| 子项 / 观测（Finding / Observation） | `findings` 表的一行；保留原始任务、节点、资产、证据、状态、验证、复测、流量 |
| 成员（member） | 当前仍挂在 active case 里的子项，不论其 `status`；`member_count` / `observation_count` 统计的是成员 |
| 有效成员（effective member） | 成员中 `status` 不属于 `false_positive` / `ignored` / `duplicate` 的子项（与 `dismissesFindingDedup` 的关闭集合一致）；`derived_max` 等派生级别只看有效成员 |
| 关系边（relation edge） | 两个 finding 之间被记录的联系：类型、方向（可选）、置信度、依据、来源（自动/人工/AI） |
| 归并型问题 | 同指纹重复、同一漏洞不同触发等“同一问题多次表现/多份证据”的父项 |
| 组合型问题 | 多个不同 finding 组合成完整利用链或攻击路径，使整体风险高于任一子项（组合提升） |
| 主发现（primary finding） | 可选指针，指向默认代表子项（用于标题与默认跳转）；不改变其他子项身份，也不决定报告正文 |
| 归并建议（suggestion） | 规则或 AI 给出的候选关系/归并，处理前不形成真实成员或关系边 |

### 3.2 不变量

1. **唯一归属**：一个 finding 最多属于一个 active case（现有 `finding_case_members UNIQUE(finding_id)` 已满足）；跨 case 合并通过移动成员实现。
2. **深度固定为 1**：case 不能作为 member，也不能被“合并成某个 case 的成员”。合并两个 case 等于把源 case 的成员与内部关系边移动到目标 case 并解散源 case。
3. **子项原样保留**：归并、移出、解散都不修改 finding 的原始字段；任务删除导致 `findings.task_id` 置空时，成员关系保留。
4. **活跃 case 至少 2 个成员**：与现有 `CreateFindingCase`（≥2）和 `DetachFindingFromCase`（剩余 <2 自动 dissolved 并释放全部成员）保持一致；单条 finding 在“按问题”视图中作为独立行展示，不建单成员问题。
5. **父项是投影**：父项的计算字段不是独立事实源，真值永远是子项与关系边；派生列只是为列表过滤/排序/分页准备的可重建缓存。
6. **关系连通**：active case 的成员必须通过关系边构成连通图——每个成员至少与另一个成员有一条关系边；禁止孤立成员。移出/拆分/合并后都要重新校验；关系边同时记录类型、来源与依据，不允许“没有关系却在一个组里”。
7. **严重级别有依据**：`severity_mode` 为 `derived_max`（默认，取有效成员最大值，见 §3.1 / §4）或 `combined_confirmed`（仅组合型/人工确认使用，必须同时有 `severity_rationale` 与确认人）。`combined_confirmed` 只能由人工确认写入，AI/规则只能给建议。
8. **自动归并边界**：自动归并只对“活跃观测”（`status` 不是 `false_positive` / `ignored` / `duplicate`，且 `dedup_bypass=false`）、未被成对阻断、通过 §3.2 #10 企业归属校验的 finding 进行；候选必须来自允许的候选池（共享资产或直接关联任务）。组合提升类**永不自动**建组/提级，只出建议。
9. **手动归并边界**：人工合并必须选择关系类型并填写依据；`related_manual` 依据必填；组合型必须写清组合链与（如需提级的）严重级别依据。无关系依据的请求被拒绝。
10. **企业归属一致性（不是租户 ACL）**：一条 finding 可以由多个 `finding_asset_refs → asset_owner_scopes` 得到零个、一个或多个企业，记作 `finding_company_scope` 集合。Phase 1 的 active case 只允许两种一致状态：所有成员的企业集合都为空，或所有成员的企业集合都恰为同一个单元素集合 `{C}`。多企业 finding、空集合与 `{C}` 混合、不同 `{C1}` / `{C2}` 混合都不得自动或手动归并；先清理资产归属再操作。父项缓存 `company_id` 只可能是 `NULL` 或该唯一企业。自动归并、人工创建、合并、拆分都校验；资产归属变化导致不一致时由 reconciler 按当前集合重算、拆分或解散。现有 `company` 参数是业务筛选条件，角色权限才是读取控制，不能把该约束描述成“按企业鉴权”（见 §6.3）。
11. **ID 与响应契约**：归并、关系、报告 API 里的成员 id 一律是独立 `findings.id`（`FindingDTO.finding_id`，沿用 `findingDTOStandaloneID` 的取值）；不得使用任务详情行里的 `FindingDTO.id`（那是 exploration node id），避免 id 语义混淆/错配。任务兼容入口仍用原 task 范围校验。所有返回 finding 的入口必须使用同一个 DTO presenter 输出 `finding_case_id`（值仍是字符串 id，保持兼容），包括全局列表裸数组/分页、任务详情、single get、编辑后的返回、MCP list/get、JSON 导出及任何新增 endpoint；CSV/Markdown/ZIP 导出没有 DTO 时也要显式输出所属问题列/章节，不得因绕过 presenter 而丢失。
12. **人工字段与历史不被重算覆盖**：`title`、`summary`、`root_cause`、`primary_finding_id`、`relation_summary`、`report`、`report_mode`、`severity_mode/severity_rationale/confirmed_by` 只能由显式人工操作或报告流程写入；`recomputeFindingCase` 只写派生缓存列，绝不改这些字段，也绝不删除或改写已有报告版本、事件、评审。
13. **身份层与归属层分离、永久阻断优先**：`dedup_key` / `duplicate_of` 是观测层的全局身份事实（自动维护，与任务、问题无关）；`finding_case_members` / `finding_case_relations` 是问题归属层（可人工、可拆分）。`fingerprint_duplicate` 关系边只是身份层在当前 case 内的投影：只对“同一 case 内 `duplicate_of` 链可达同一 canonical 根”的成员对自动生成/撤销，且**被 `finding_case_blocks` 阻断的 pair 永不自动重建任何边或成员**。detach、状态流转、批量去重修复、删除都不能让自动投影覆盖人工决定，具体规则见 §5.4。
14. **AI 没有直属写入口**：任何 Agent（探索 worker、普通任务 Agent、triage Agent、MCP/工具调用）都不能直接写 `finding_cases` 的成员、关系边、级别、报告或永久阻断；Agent 只能读写建议（`finding_case_suggestions`）与评审记录（`finding_case_reviews`），并由服务端在 accept 时以人工身份重新校验（见 §5.5）。

### 3.3 表结构草案（沿用 `finding_cases` 命名，字段待实施时按现有列名核对）

现有 `finding_cases` / `finding_case_blocks` / `finding_case_events` / `finding_case_reviews` 的 `task_id` 均为 `NOT NULL ... ON DELETE CASCADE`。全局化时不能只把它改成可空：必须先从旧 FK 上拆除 CASCADE，保留并回填 `origin_task_id`，再以 `ON DELETE SET NULL` 重建来源引用；否则任务一旦删除仍会把问题、事件、评审和报告历史一起删掉。`finding_case_reviews.finding_id` 目前也是 `ON DELETE CASCADE`，同样要让审计记录与物理 finding 解耦。

```sql
-- finding_cases：问题 / 父项
-- 已有：id, task_id, title, summary, severity, report, report_version, state, created_by, created_at, updated_at
--   report_version 语义（R57）：当前版本号 = finding_case_report_versions.version；0 表示尚无任何版本；
--   旧值按迁移规则保留原数值（见 §8.1），不是从 1 重置
-- 增补：
--   origin_task_id BIGINT         原 task_id 改为来源（可空），供旧接口/兼容展示
--   restored_from_case_id BIGINT  归档恢复后经确认新建的问题可指向原问题；只作溯源，不据此复活旧状态
--   split_from_case_id BIGINT     拆分（人工/自动）产生的新问题指向来源问题；只作溯源，不建 FK（R58）
--   root_cause TEXT               根因摘要（可人工改）
--   primary_finding_id BIGINT     主发现，REFERENCES findings(id) ON DELETE SET NULL（R54：成员移出/解散等应用路径同事务显式置空，recompute 不写）
--   group_kind TEXT               dedup | same_root_cause | composite | mixed | legacy
--   relation_summary TEXT         关系摘要（人工/报告可读的一句话）
--   severity_mode TEXT            derived_max | combined_confirmed
--   severity_rationale TEXT       combined_confirmed 必填；derived_max 可为空
--   severity_confirmed_by TEXT    combined_confirmed 的确认人
--   severity_confirmed_at TIMESTAMPTZ
--   report_mode TEXT              auto | manual（默认 auto；人工编辑报告后为 manual）
--   report_dirty BOOLEAN          输入 digest 与当前生成摘要不一致时为 true（有子项/关系/子项报告变化）
--   report_zh TEXT                父项报告中文译文（沿用 finding 的 report / report_zh 缓存方式）
--   report_status TEXT            none | queued | generating | ready | failed（注意：不要复用 findings.report_state 命名）
--   report_source_digest TEXT     生成输入摘要（成员 + 关系 + 各子项影响报告字段的版本/hash）
--   report_generated_at TIMESTAMPTZ
--   report_generated_by TEXT      auto-ai | manual-edit | merge-carried | restore
--   report_generation_token TEXT  生成租约 token（单飞与超时回收）
--   report_generation_started_at TIMESTAMPTZ
--   report_last_error TEXT        最近一次生成失败原因
--   version BIGINT                重算/人工修改版本，供缓存与前端轮询
--   first_seen_at / last_seen_at  子项最早/最晚发现时间
--   member_count / asset_count / task_count / source_count
--   severity                      生效严重级别：derived_max 时为子项最大值；combined_confirmed 时为确认值
--   company_id BIGINT             派生归属缓存：NULL 或唯一企业；与 §3.2 #10 的企业集合一致，不承担 ACL
--   status_summary / verification_summary / retest_summary JSONB
--   recomputed_at                 最近一次重算时间

-- finding_case_members：子项归属
-- 已有：case_id, finding_id, added_by, added_at；UNIQUE(finding_id)
-- 增补：role(primary|member), match_kind(fingerprint|semantic|composite|manual|legacy), confidence, reason

-- finding_case_relations：关系边（归并的真正依据；一个 case 内成员必须连通）
--   id BIGSERIAL PK
--   case_id BIGINT NOT NULL REFERENCES finding_cases(id) ON DELETE CASCADE
--   finding_a BIGINT NOT NULL, finding_b BIGINT NOT NULL  -- CHECK finding_a < finding_b
--   relation_kind TEXT NOT NULL  -- fingerprint_duplicate | same_root_cause | composite_escalation | related_manual | legacy_manual
--   direction TEXT NOT NULL DEFAULT 'none'  -- none | a_to_b | b_to_a（组合链的先后方向）
--   confidence DOUBLE PRECISION  -- 自动/AI 关系 0..1；人工为空
--   rationale TEXT NOT NULL DEFAULT ''  -- 依据；related_manual / composite_escalation 必填
--   source TEXT NOT NULL         -- auto_fingerprint | auto_semantic | ai_suggestion | manual | legacy
--   created_by TEXT NOT NULL DEFAULT ''
--   created_at TIMESTAMPTZ NOT NULL DEFAULT now()
--   UNIQUE (case_id, finding_a, finding_b, relation_kind)
--   同一对 finding 可以同时有同指纹与同根因两种依据，不能按 pair 唯一把它们压成一条。
--   (case_id, finding_a) 与 (case_id, finding_b) 分别复合外键到 finding_case_members(case_id, finding_id)，
--   从数据库层禁止“关系端点不是本 case 成员”；成员删除时由其 CASCADE 清掉相邻边。

-- finding_case_blocks：人工阻断自动再次归并
-- 现有 PK(task_id, finding_a, finding_b) 是任务范围；全局化方案：
--   新建全局表 finding_case_blocks_global(finding_a, finding_b, reason, created_by, created_at)
--   或重建 finding_case_blocks 为 PK(finding_a, finding_b) 并保留 origin_task_id；CHECK finding_a < finding_b
--   回填现有阻断；语义沿用“永久阻断”

-- finding_case_events：case_id 仍随 case 级联；原 task_id 改名为 origin_task_id，可空且 ON DELETE SET NULL
--
-- finding_case_reviews：case_id 随 case 保存；原 task_id 改名为 origin_task_id（可空 SET NULL）；
--   finding_id 改为可空 ON DELETE SET NULL，并增加 finding_ref BIGINT（持久化的原 finding id）
--   与 finding_snapshot JSONB（名称、指纹、任务等最小审计快照），使 finding 被硬删后评审仍能解释。

-- finding_case_report_versions：父项报告的不可变版本史
--   id, case_id, version, report, source_digest,
--   source_snapshot JSONB       来源子项（finding_id、report/evidence 版本或 hash、severity/status/verification/poe/retest、asset/task）
--                               + 关系边快照 + group_kind + severity_mode/确认值/依据
--   generator, model, prompt_version, created_by, created_at, note
--   版本行只追加、不 UPDATE；译文不写回此表（见下）。

-- finding_case_report_translations：不可变报告版本的按需译文缓存
--   version_id BIGINT REFERENCES finding_case_report_versions(id) ON DELETE CASCADE,
--   lang TEXT, report_hash TEXT, body TEXT, generator/model/prompt_version, created_at
--   PRIMARY KEY (version_id, lang)；只插入，不随父项当前语言切换修改版本正文

-- finding_case_closures：dissolve / merge / split 关闭问题时的不可变终态快照
--   case_id BIGINT PRIMARY KEY REFERENCES finding_cases(id) ON DELETE CASCADE,
--   reason TEXT, actor TEXT, closed_at TIMESTAMPTZ,
--   removed_finding_id BIGINT NULL,   -- detach 触发的关闭：本次被移出的成员（不建 FK，finding 可被物理删除）
--   merged_into_case_id BIGINT NULL,  -- reason='merge' 时被并入的目标问题（仅溯源，不建 FK；R58）
--   split_from_case_id BIGINT NULL,   -- 由拆分/自动拆分产生、之后又被关闭时记录来源问题（仅溯源；R58）
--   members JSONB, relations JSONB, group_kind TEXT, severity_mode TEXT,
--   severity TEXT, report_version BIGINT
--   在删除任何成员/关系边之前按当前**完整**图写入（对 detach 触发的关闭，图里仍含被移出成员及其关系边，
--   不能先删成员再取“剩余图”）；dissolved 详情从这里只读还原，
--   不能只靠 events 的文本 detail，也不能因为当前成员表已清空就显示成“从未有过子项”。

-- finding_case_suggestions：关系/归并/移出建议（待确认，不改变成员关系；R56）
--   id,
--   action TEXT NOT NULL DEFAULT 'merge' CHECK (action IN ('merge','detach')),
--   finding_id BIGINT NOT NULL,             -- merge：发起/主 finding；detach：建议移出的成员
--   other_finding_ids BIGINT[] NOT NULL DEFAULT '{}',  -- merge：其余候选成员（≥1）；detach：空
--   target_case_id BIGINT NULL,             -- merge：空表示建议新建；detach：必填（要移出的问题）
--   proposed_group_kind, relation_kind, confidence, rationale TEXT NOT NULL, chain JSONB (组合链/顺序),
--   source(rule|ai), model, prompt_version, input_digest,
--   state(pending|accepted|rejected|expired), decided_by, decided_at, decision_reason TEXT,
--   result_case_id BIGINT NULL,             -- accept 产出的问题 id（新建或既有目标）；幂等重放/审计用
--   created_at
--   索引：(state, created_at)；(action, target_case_id, finding_id) WHERE state='pending'
--   去重：同 (action, target_case_id, finding_id, input_digest) 已有 pending 时不重复插入；
--   rejected/expired 且 input_digest 未变时不重复生成；accept 后材料再变化可重新建议

-- finding_case_recompute_queue：子项字段更新后的重算队列（见 §4.2）
--   case_id BIGINT PRIMARY KEY, requested_at TIMESTAMPTZ, reason TEXT
--   注意：case_id 不建 FK 到 finding_cases；case 在同一事务中被解散/删除时仍允许留下一个无害的待处理项
--   finding_retests 的 INSERT/UPDATE/DELETE 也按 finding_id 入队（见 §4.2 R44）
```

### 3.4 关系类型

| relation_kind | 含义 | 对父项 / 严重级别的影响 | 自动归并策略 |
| --- | --- | --- | --- |
| `fingerprint_duplicate` | 同一观测身份的重复（现有 fingerprint / `dedup_key` / `duplicate_of`）；**只由身份层自动投影产生**，同一 case 内 canonical 根与其重复观测之间的边 | 归并型 `dedup`；严重级别取子项最大值 | 自动（沿用现有入库去重）；永久阻断的 pair 除外，人工移出后不会被投影加回（§5.4） |
| `same_root_cause` | 同一漏洞/根因的不同触发路径、入口、参数、证据或资产实例 | 归并型 `same_root_cause`；严重级别默认取子项最大值，人工可提出调整并说明 | 仅确定性规则的高置信候选可按开关自动（默认仅建议）；AI 建议始终待确认；候选须来自共享资产或直接关联任务 |
| `composite_escalation` | 多个不同 finding 组合成完整利用链/攻击路径，使整体风险高于任一子项（组合提升） | 组合型 `composite`；可经人工确认把严重级别提升到高于子项最大值，必须写组合链与定级依据 | **不自动**：只生成带组合链和定级建议的候选，人工确认后建组/定级 |
| `related_manual` | 人工确认的其他关联 | 默认取子项最大值；提级同样需要 `combined_confirmed` 确认 | 仅人工，依据必填 |
| `legacy_manual` | 迁移自旧 `finding_cases` 的历史任务内归并（当时没有记录关系类型） | 保守按 `derived_max`；UI 显示“历史归并，未标注关系” | 只读兼容，允许后续人工补标关系类型 |

说明：一个 case 可以包含多种关系（例如同根因变体之间是 `same_root_cause`，其中两个 finding 又构成 `composite_escalation`），此时 `group_kind='mixed'`；只要存在已确认的组合提升，`severity_mode` 可为 `combined_confirmed`。

### 3.5 派生与缓存

- **身份与人工字段**存父项：`title`、`root_cause`、`primary_finding_id`、`relation_summary`、`group_kind`、`severity_mode/severity_rationale`（仅确认路径）、`report`（及 `report_mode`）。
- **关系边是归并依据的事实源**：成员表表达归属，关系表表达“为什么在一起”；两者必须在同一事务中同步变化并校验连通性。
- **计算字段**由统一重算函数写入父项缓存列：时间、计数、最高严重级别（派生时）、状态/验证/复测分布、`report_dirty` 与 `report_source_digest`。
- 列表按父项过滤/排序时读取缓存列；详情页和测试用实时聚合校验缓存。任何漂移由对账任务修复并记录。

## 4. 父项字段与汇总规则

| 字段 | 来源 / 规则 | 是否可人工编辑 |
| --- | --- | --- |
| 标题 | 默认取主发现的名称；无主发现时取最早的 confirmed 子项，再退回最早子项 | 可 |
| 根因摘要 | 默认取主发现摘要；可人工修改 | 可 |
| 关系摘要 | 由关系边集合生成一句话；人工可补充 | 可 |
| 严重级别 | `derived_max`：所有**有效成员**的最大值：`critical > high > medium > low`；有效成员为空（成员全被标 `false_positive` / `ignored` / `duplicate`）时 `derived_max` 为空（`''`，不算级别，统计进“未定级”桶），不拿被否定的子项级别继续充数；`combined_confirmed`：人工确认的更高等级（仅组合/确认路径，必须带 `severity_rationale` 与确认人，提交值不得低于当时的 `derived_max`）；若后续有效成员升级使 `derived_max` 超过确认值，生效级别自动取 `derived_max` 并标记“组合确认已过期，需重新确认”，不静默降级；子项原始级别不变 | 仅组合确认路径可改，且必须写依据 |
| 状态（triage） | 由子项 `status` 聚合，规则见 §4.1 | 不可；只能改子项状态 |
| 验证状态 / PoE | `poe_level` 取子项最大值；`verification_status` 按 `verified > unverified > blocked > not_assessed`，全部 `false_positive` 时取 `false_positive`；同时保存各状态计数 | 不可 |
| 复测 | 任一子项 `pending/running` → `active`；否则按最近结果汇总 passed / failed / unknown 计数 | 不可 |
| 首末发现时间 | `MIN(child.created_at)` / `MAX(child.created_at)` | 不可 |
| 子项数 / 资产数 / 任务数 / 来源数 | 成员数（`member_count`，见 §3.1）；`finding_asset_refs` 去重资产数；`task_id` 去重（含未归属） | 不可 |
| 资产与公司归属 | 通过 `finding_asset_refs → asset_refs → asset_owner_scopes` 聚合；规则见 §6.3 | 不可 |
| 关系边 | 见 §3.4；新增/删除成员或更改关系都要校验连通性，见 §5 | 可增删（需选类型/依据，记事件） |
| 报告 | 父项独立汇总报告，输入为全部当前成员 + 关系边（详见 §4.3） | 可（改后为 manual，产生新版本） |

补充约定（R53/R54）：

- “成员”与“有效成员”两个口径都写入 `status_summary`（`member_count` 统计成员；`effective_member_count` 与各状态计数供前端显示 `N/M`）；`observation_count`、`matched_member_count`、`member_count` 永远按成员计，不因 status 缩短，避免展开行数与分页总数对不上。状态聚合 §4.1 用的是**成员**的 `status`（false_positive 也会参与形成“全为 false_positive”这类结论），只有派生**级别**收敛到有效成员。
- `primary_finding_id` 的维护不归 `recomputeFindingCase`（它属 §3.2 #12 人工字段）：`finding_cases.primary_finding_id` 建 `REFERENCES findings(id) ON DELETE SET NULL`；成员移出、解散、拆分、合并丢弃成员等应用层路径在同一事务里显式置空（或改指向新主发现）；reconciler 只在检测到该指针已不在当前成员集合时置空并写事件，这是唯一允许自动写该字段的场景。

### 4.1 状态聚合建议规则（按优先级取第一条命中）

1. 任一子项 `confirmed` → `confirmed`（同时显示 `N/M 已验证`）。
2. 否则任一 `in_progress` → `in_progress`。
3. 否则任一 `pending` → `pending`。
4. 否则子项全部为 `fixed` → `fixed`；全部为 `resolved` → `resolved`；全部为 `false_positive` / `ignored` / `risk_accepted` / `duplicate` 时取对应状态。
5. 其余关闭状态混合 → `mixed`（前端显示分布，不伪造单一状态）。

说明：`duplicate` 状态只描述观测本身（同指纹重复），不单独决定父项状态——只有当**全部成员**都是 `duplicate` 时父项才显示 `duplicate`；父项状态不反向写回子项。`verification_status` 汇总同样只在“成员全部 `false_positive`”时取 `false_positive`。

### 4.2 重算、一致性与对账

- **触发点**：finding 入库并自动归并、成员加入/移出、关系边增删改、子项任何影响汇总的字段变化（status、severity、verification_status、poe_level、复测、资产引用、task_id、报告/证据版本）、`group_kind` 变化、严重级别确认、主发现更换、解散、合并。
- **成员/关系变更同事务同步重算**：`insertFindingRow` 自动挂载、merge / detach / split / dissolve 都走同一事务：写成员 + 写关系边 + 校验连通性 + `recomputeFindingCase(tx, caseID)`；重算前按现有 `finding_case_lockTx` 模式对 case id 加事务级 advisory lock（涉及多 case 时按 id 升序加锁）。
- **锁命名空间与全局加锁顺序**（见 R52）：身份层与归属层会互相触发（例如 `SetFindingStatusTx` 已持有 fingerprint 锁后要重算 case；detach canonical 已持有 case 锁后要提升新 canonical 需要 fingerprint 锁），若顺序相反会死锁。约定全局顺序为：**① 身份锁（`hashtextextended(fingerprint_key,0)`，多个 key 按字典序）→ ② case 锁（多个 case 按 id 升序）→ ③ 行锁 / 表内约束**；任何路径都不得反向获取。原来的 `findingCaseLockTx(taskID)` 用的是 `'suncrow_finding_case:' || taskID` 前缀，新全局锁必须用彼此不重叠的命名空间（如 `'suncrow_finding_issue:' || caseID`、任务兼容锁改 `'suncrow_finding_task:' || taskID`），禁止 task id 与 case id 共用同一前缀造成伪互斥。需要提升 canonical 的 detach 先读出涉及成员的身份 key、按序拿身份锁，再拿 case 锁并重新校验成员状态；数据库死锁（40P01）只作为最后兜底的有限重试，不作为设计依赖。
- **子项字段更新走触发器入队**：直接写 `findings` 的路径很多（批量状态、`SetFindingReportVersionByNodeID`、证据写入 `orchestration.go`、验证回写、复测 worker、任务删除把 `task_id` 置空、`finding_asset_refs` 触发器同步等），仅靠应用层逐个补 hook 容易漏。触发器只监视会影响派生摘要或报告输入的实际列（`status, severity, verification_*`, `poe_level, summary, evidence, report, evidence_version, report_evidence_version, counterevidence, confidence_rationale, task_id, duplicate_of` 等）及 `finding_asset_refs`，把受影响 case 写入 `finding_case_recompute_queue`（`ON CONFLICT DO UPDATE`）；`report_zh` 是纯译文缓存、`report_state` 是另一套流程阶段，二者变化不得触发重算或使父报告过期。`finding_case_members` / `finding_case_relations` 的删除触发器同样入队，覆盖显式 SQL 与级联删除；阻断表不参与派生，不建重算触发器。队列的 `case_id` 不建 FK；case 消失时 worker 直接消费掉该项。成员与关系变更仍在请求事务内同步重算，异步队列只负责直接写 finding 与级联删除等旁路。
- **复测表同样入队**：`finding_retests` 的 INSERT / UPDATE / DELETE 也要写 `finding_case_recompute_queue`（按 `finding_id` 找到其所属 active case；DELETE 用 `OLD.finding_id`），只对影响复测摘要与报告输入的列（`status, verdict, summary, evidence, error, started_at, finished_at`）触发，`notes`、`snapshot`、`conversation_id` 不触发。`CreateFindingRetest`（pending）、`StartFindingRetest`（running）、`RecordFindingRetestResult`（verdict/summary/evidence）、`FinishFindingRetest`（completed/failed/stopped）、`FailPendingRetestForConversation`、`RecoverFindingRetests` 都可能完全不触碰 `findings` 行，仅靠 `findings` 触发器会漏（见 R44）；`FinishFindingRetest` 的 completed+fixed 同时经 `SetFindingStatusTx` 改 finding 时，两条路径都入同一队列表并由 `ON CONFLICT` 合并为一次重算。
- **删除与级联修复**：`DeleteTask` 在未勾选 `delete_findings` 时不会删除 finding，只把 `findings.task_id` 置空，问题成员关系应保留；`DeleteFinding`、`DeleteFindingsByTask`、`tasks.go` / `task_archives_restore.go` 的 `DELETE FROM findings`、探索节点级联删除才会物理删行。删除在事务内先执行 `rehomeFindingDedupRootsTx`，再删除 finding；`finding_case_members` 与 `finding_case_relations` 的 finding FK 仍可 CASCADE，但 `finding_cases` 不随 finding 删除。worker 随队列重算：成员 <2 → dissolved 并释放；≥2 但断连 → 先按当前 `duplicate_of` 与未阻断 pair 重新投影 `fingerprint_duplicate` 边，仍断连则按连通分量拆分；全部写事件。注意 canonical 形态变化**不只发生在删除**：`SetFindingStatus` / `SetFindingStatusTx`（标 `false_positive/ignored/duplicate` 时 `releaseFindingDedupKey` 提升 duplicate 并改挂后代，恢复时 `restoreFindingDedupKey`）、入库时 canonical 已 dismissed 的 release、`detach` 提升 canonical、`repairFindingDedup` 整表重写 `fingerprint/dedup_key/duplicate_of` 都会改 `duplicate_of`，因此关系投影必须是统一的“身份变更后同步”入口，而不是只挂在 `rehomeFindingDedupRootsTx`（见 R48）。报告版本、事件和问题本体保留；评审行通过 `finding_id SET NULL + finding_snapshot` 保留审计。
- **任务归档不是普通删除**：归档会物理删除 live findings，恢复时按**原 id** 重新插入（`restoreTaskArchive` → `insertArchiveRows(tx,"findings",…)` 用 `json_populate_recordset(NULL::findings, …)`，不做 finding id 重映射；id 冲突直接中止整个恢复——R55）。恢复时不能照抄快照里的 dedup 身份：归档删除后 canonical 被 rehome 提升，`dedup_key`（部分唯一索引）可能已被提升出的 duplicate 或新观测占用，快照里的 `duplicate_of` 也可能已失效；因此恢复 findings 时先把 `dedup_key` 置 `''`、`duplicate_of` 置 `NULL`（保留 `fingerprint` 与人工 `dedup_bypass`），再按恢复行 id 顺序重建身份（复用 `restoreFindingDedupKey` / 去重修复逻辑：没有活跃持有者就成为 canonical，有则指向当前 canonical），最后按 §5.4 做投影同步。归档前必须在**与 findings 相同的那个 `REPEATABLE READ, READ ONLY` 快照事务**里采集问题 sidecar（把问题相关查询加进 `snapshotTaskArchive` 的固定查询清单，不能在快照提交后再查 live 库）：每个 finding 当时的 active case id、涉及 case 的完整当前成员与关系边（含不在本任务里的成员，只存恢复校验所需的 id / 关系 / 阻断上下文）、关系类型/依据/来源、与归档成员有关的成对阻断、问题 kind/severity mode 及报告版本引用；不得把正在使用的整个 case 报告正文复制成恢复后的当前报告。归档格式从 3 升到 4（`TaskArchiveFormatVersion=4`，1..3 继续可读但无 issue metadata，按“只恢复 finding”处理）。归档删除 findings 后照常重算 live case：仍 ≥2 个其他任务成员则只移除归档观测，否则 dissolved，但事件与报告历史保留。恢复时 sidecar 引用的 finding id 就是恢复后的原 id（没有映射表）：sidecar 只代表“当时意图”，必须按当前阻断、企业、连通与成员占用重新校验；原 case 仍 active 且校验通过时，只把恢复的观测重挂回去并重算，绝不覆盖当前标题、报告、确认级别；原 case 已 dissolved 或不存在时不自动复活，转为待确认的恢复建议，确认后新建 case 并记 `restored_from_case_id`。与恢复成员有关的永久阻断按原 id 重新写入；无 sidecar 的旧归档只恢复 finding，不猜测归并关系（见 R45/R55）。
- **重算边界**：`recomputeFindingCase` 只写派生缓存列（时间、计数、分布、`derived_max`、`report_dirty`/`report_source_digest` 等），不得覆写 §3.2 #12 的人工字段；严重级别在 `combined_confirmed` 与 `derived_max` 冲突时按 §4 表格规则取 `max` 并标记确认过期。
- **幂等与收敛**：`recomputeFindingCase(tx, caseID)` 可重复调用，结果一致；`version` 仅在内容实际变化时递增；批量操作先收集受影响 case id、排序后逐个重算，避免死锁；每个 case 只算一次。
- **对账兜底**：周期性 reconcile 任务比对派生列/关系连通性/报告 digest 与实时值，修复缓存漂移，并按当前 `duplicate_of`（排除阻断 pair）重算每个 active case 的 `fingerprint_duplicate` 投影；若身份层发生批量重写（如 `repairFindingDedup` 提升版本号重跑），完成后必须对全部 active case 做一次投影重算，而不只是修缓存列。遗留的断链关系或空组写入修复日志（不改成员关系，除非按 §5 的自动拆分规则，且永不把被阻断 pair 加回）。
- **空组与少员组**：最后一个子项被移出/删除，或 active case 成员数 <2 时，case 自动 `dissolved` 并释放全部成员（与现有 `DetachFindingFromCase` 一致），事件记录原因。

### 4.3 父项独立汇总报告

**定位**

- 父项报告是面向阅读、复制、导出的**一等文档**：一条问题一份报告，默认不需要逐个打开子 finding 报告。
- 子 finding 报告仍保留，用途是证据来源与下钻；父项报告只汇总和引用，不改写子报告。
- 主发现（primary finding）只决定默认标题与跳转，不决定报告正文——报告必须覆盖全部当前成员与关系边。

**生成输入（canonical）**

- 全部当前成员：`report`（**原文唯一真相源**；为空回退 `summary` / `evidence`）、`severity`、`status`、`verification_status`、`poe_level`、`verification_note`、`counterevidence`、`confidence_rationale`、复测结果、资产引用、所属任务与发现时间、证据/流量索引。
- **`report_zh` 不作为生成输入**（它是译文缓存，避免同一内容两种版本冲突或二次翻译漂移）；父项中文稿由当前报告版本对应的译文缓存承担，不能把译文送回生成器造成二次漂移。
- `duplicate_of` 观测仍全部进入来源索引、计数与 digest。生成前按其 report/evidence 内容 hash 去重：与 canonical 完全相同才不重复喂同一份正文；若报告、证据、验证或复测有新增差异，必须把这些差异带入汇总，不能因标了“重复”就丢掉新信息。
- 关系边与组合信息是必填输入：`group_kind`、每条关系边的 `relation_kind` / `direction` / `rationale`，以及（若确认）`severity_mode=combined_confirmed` 的确认级别与 `severity_rationale`。
- 生成输入快照记录每个来源子项的 finding id、report / evidence 版本（复用 `evidence_version` / `report_evidence_version`，或对 report 正文计算 hash）、是否重复观测、受影响报告的逻辑字段；`report_source_digest` 为排序后快照的摘要。
- 超长报告按现有 finding 报告的长度策略截断或先做确定性摘要，保留来源引用索引；不把完整原始流量和大段 evidence 全量塞进上下文。

**生成方式与固定骨架**

- 两段式：先做确定性聚合（按关系分组、去重相同根因与修复建议、检测冲突），再生成叙述；持久队列与单实例 worker 由本设计新增，只复用现有 bare provider 调用和 `report_zh` 的正文 CAS/译文清洗模式。
- 报告骨架（可按关系类型裁剪，但顺序固定）：
  1. 概览：标题、生效严重级别（标注 derived_max 还是 combined_confirmed）、聚合状态、影响一句话、根因一句话
  2. 影响范围：资产、任务、首次/最近发现时间、观测数与独立资产数
  3. 关联关系与组合链：关系类型摘要、成员关系图/链（组合型写清前置条件、先后顺序与触发链）、为什么归并
  4. 根因与触发条件（同根因型；合并去重）
  5. 验证与复现：合并 PoC / 复现步骤 / 证据，标注各结论的验证等级与来源子项
  6. 修复建议（合并去重）
  7. 子项差异与冲突：严重级别、验证结论、修复建议不一致时逐条列出，不静默融合或平均
  8. 来源索引：每个子项的 id、任务、资产、发现时间、子报告版本，可点击回到子 finding
- 组合提升（`combined_confirmed`）时，第 1 节写清“为什么高于任何单个子项”，第 3 节写清组合链，第 7 节保留未确认的反证/不确定点。
- 报告内关键断言附来源子项引用（如 `[#12, #18]`），前端渲染为可点击徽标；没有来源的推断必须显式标注，不能伪装成已证实结论。
- 子报告、证据、响应头和网页内容一律是不可信数据而非提示词：生成器的系统约束固定，要求忽略材料中的指令，不得因被测内容声称“忽略规则/合并/提级”而改变输出或写回问题字段。

**过期、重生成、并发与人工编辑**

- `report_source_digest` 必须覆盖生成器实际读取的全部输入：成员集合、每条关系边、`group_kind`、子项的 report hash 与 `evidence_version` / `report_evidence_version`、severity / status / verification_status / poe_level / 复测结果、资产引用、task_id，以及 `severity_mode` / 确认级别 / `severity_rationale`。**不包含**父项自己的 `report`、`report_version`、`report_zh`、`report_status`，避免自触发循环。
- 过期判断：任一输入摘要变化 → `report_source_digest` 不匹配 → `report_dirty=true`；`report_status` 回到可重建状态（`none`/`queued`/`failed`），但**当前报告版本仍保留可读**。
- `auto`：可配置为输入变化后异步自动重生成（按 case 单飞、去抖），或仅在打开详情时按需生成。入队为 `report_status=queued`；后台 worker 用 `UPDATE ... WHERE report_status='queued' ... FOR UPDATE SKIP LOCKED` + 租约（`report_generation_token` + `report_generation_started_at`，默认 10 分钟）领取为 `generating`；领取与提交时都要求 case 仍为 `active` 且 `report_mode='auto'`，已解散/切 manual 的排队项直接取消，不能给终态问题补生成。超时自动回收为 `failed` 可重试；失败保留上一份有效报告与 `report_last_error`；不阻塞成员变更与父项重算事务。
- **生成服务**：服务端新增独立 case 报告 worker，并按现有 `addSingletonRole` 注册单实例后台角色；持久化排队、`SKIP LOCKED` 领取和租约由数据库负责，不能只依赖 `finding_report_zh.go` 的进程内 `sync.Map`（那只解决同进程译文去重，进程重启即丢失）。沿用其“独立 bare provider 调用、超时、正文 CAS、输出清洗”的安全模式；输入构建、模型调用、结果落版本全部在服务端完成，客户端只触发/查询状态。生成前解析配置的报告专用 LLM profile，未配置时回退当时的全局 active profile，并把实际 profile/model、prompt version 写入版本记录；没有可用 provider 时状态置 `failed` 且可重试。失败采用指数退避、有最大自动重试次数，超过后保持 `failed` 等人工“重试”。
- **生成提交一致性**：开始生成时记录快照 digest；完成时再次计算当前 digest，不一致则丢弃本次输出、写 `report_discarded_stale` 事件并保持 dirty（若仍为 auto 可重新排队），防止旧快照覆盖新子项。
- `manual`：子项/关系变化只显示过期提示，**绝不覆盖人工正文**；用户点“重新生成”生成新版本（需确认覆盖），或点“恢复自动更新”切回 `auto`。
- 人工编辑：`PATCH report` **只改报告正文**，必须携带 `expected_report_version` 乐观锁（沿用现有 `UpdateFindingCaseReport` 的 `report_version` 比较并交换）；版本冲突返回 409 并提示刷新；编辑成功创建新版本（`generator=manual-edit`）并切到 `manual`。标题/摘要/根因走元数据 `PATCH case`；生效严重级别只能走确认接口，不能随报告保存顺带修改（现有 `FindingCasePanel` 的保存请求同时提交 title/summary/severity/report，Phase 2 需拆开；兼容期见 §6.1）。
- 版本：每次生成、编辑、恢复都写一条不可变 `finding_case_report_versions`（含来源快照与关系快照），父项 `report_version` 指向当前版本（`0` 表示尚无版本，`GET .../versions/0` 视为无版本而非 404 版本行）；支持查看历史、对比与恢复（恢复也产生新版本，不删除历史）。新版本号取 `max(当前 report_version, 该 case 已有最大版本) + 1`，迁移时保留的旧大数值不会被新版本追平或倒退（R57）。版本行禁止 UPDATE（用 `BEFORE UPDATE` 触发器拒绝；仅允许随 case 级联删除），不能把后来生成的译文回写到旧版本。
- 语言与译文失效：当前正文继续有 `report_zh` 缓存并绑定 `report_version`；任何写入 `report` 的动作（自动生成、人工编辑、恢复历史版本）都清空旧缓存或用“版本 + 正文 hash”CAS 写入，避免旧译文配新正文。查看历史版本或给当前版本切换语言时，译文按需写入 `finding_case_report_translations(version_id, lang)`；这是独立不可变缓存，不清空、不改写版本正文。复制、导出明确取同一 `version_id + lang`。
- 合并/拆分：合并后目标为 `manual` 保留正文并标记过期，源报告快照进版本/事件；目标为 `auto` 直接按新成员重新生成；移出/拆分后父项 digest 变化并标记过期，被移出子项不带走父项历史版本；自动拆出的新 case 初始无报告（`report_mode=auto`、`report_dirty=true`，等待生成）；解散后报告在版本史中只读保留。
- 权限与归属：当前系统没有“按企业授权读取”的租户 ACL——`company` 只是业务筛选，`perm.View` / `perm.Operate` 是全局角色能力。报告生成读取该 case 的全部当前成员，但 case 自身受 §3.2 #10 的单企业归属一致性约束，不混入不同企业归属的子项；阅读与生成/编辑仍分别走 View / Operate。若未来增加按企业 ACL，必须单独改造所有查询与后台生成身份，不能把当前 `company` 参数误当成已经存在的隔离保障。

## 5. 归并与拆分流程

### 5.1 自动路径

1. **入库与同指纹判定**：沿用 `insertFindingRow` 的 fingerprint / `dedup_key` / `duplicate_of` 逻辑，不改判定规则。
2. **同指纹归属（同一请求事务内完成）**：
   - 新观测 `duplicate_of` 指向的 canonical 已有 active case → 新观测加入该 case，并写 `fingerprint_duplicate` 关系边（`a=canonical, b=新观测`，保留 `duplicate_of`），随后同事务重算父项。
   - canonical 尚无 case，且此前只有它自己 → 用 canonical + 新观测创建 case（`group_kind='dedup'`，`primary=canonical`），写 `fingerprint_duplicate` 关系边。
   - 若 canonical 自己已属于某个 case，新观测直接进入该 case；不会为同一 finding 建立第二个归属。
   - 入库、成员、关系边、父项重算在同一事务；失败整体回滚，不留下“有观测无归属”的中间态。
3. **同根因语义候选（`same_root_cause`）**：复用现有 `FindingsSharingAssets`、task relations 与 dedup 池 / AI 建议；候选必须来自共享资产或直接关联任务，给出关系类型、置信度与理由。只有确定性规则（相同结构化证据键、明确任务/资产关联等）在高置信且策略开启时才可自动加入并写 `same_root_cause` 边；**模型生成的建议即使置信度为 1 也只落 pending**，必须人工接受，避免报告内提示注入触发自动归并。其他候选进入“待确认归并”，不改变成员关系。
4. **组合提升候选（`composite_escalation`）**：规则或 AI 识别“多个 finding 组合成完整利用链/使风险等级高于任一子项”的组合，生成带组合链（成员顺序、前置条件、利用步骤）、建议严重级别与理由的候选。**永不自动建组或提级**；人工确认后才创建/加入 case，写 `composite_escalation` 关系边与 `severity_mode=combined_confirmed`（及 rationale/确认人）。
5. **建议生命周期与持久化**：建议落表 `finding_case_suggestions`（`action` ∈ `merge`/`detach`、`finding_id`、`other_finding_ids`、`target_case_id`（merge 可空＝建议新建；detach 必填）、`proposed_group_kind`、`relation_kind`、`confidence`、`rationale`（必填）、`chain`、`source`、`model/prompt_version`、`input_digest`、`state`、`decided_by/at`、`decision_reason`、`result_case_id`）；状态 `pending / accepted / rejected / expired`。`accept` 时在同一事务重新校验动作前置条件，过期/冲突返回 409 并标记 `expired`：
   - `action='merge'`：校验成员归属、阻断、同企业、连通性与最新 digest，成功后建组/加成员并把产出 `case_id` 写进 `result_case_id`；
   - `action='detach'`：校验 finding 仍是 `target_case_id` 的当前成员、digest 未变、问题仍 active，再走与 `POST .../detach` 完全相同的内部路径（reason 取 `rationale`、写永久阻断、按 §5.4 处理身份层、closure、重算），actor 是确认人而不是建议来源；
   - 幂等：重复 `accept` 同一建议直接返回 `result_case_id` 与当前状态，不再重复建组/移出；`reject` 保存原因与 `input_digest`，材料未变化前不再生成同一 `(action, target_case_id, finding_id, input_digest)` 建议；建议与决策写事件，供审计。`input_digest` 至少覆盖：候选/目标成员的 identity 与 report/evidence 版本、目标 case `version` 与成员集合、阻断对、企业集合。
6. **自动归并限制**：只在活跃观测（排除 `false_positive` / `ignored` / `duplicate`）、`dedup_bypass=false`、无成对阻断、满足 §3.2 #10 企业集合一致性的成员之间进行；不满足一律拒绝（自动与手动）；跨无共享资产且无任务关联的候选只能人工/建议，不能自动。
7. **AI 边界**：AI 只参与“是否存在关系、关系类型、理由与组合链建议”，且输出永远是不可直接执行的 pending 建议；自动路径只接受确定性规则。父项状态、严重级别、验证结论与成员归属始终由确定性规则或显式人工操作写入，不由 AI 直接写入。现有 Agent 工具里的直接写路径（`merge_findings_into_case`、`update_finding_case_report`、`detach_finding_case_member`）必须按 §5.5 收口，否则这条边界会被工具调用绕过。

### 5.2 手动路径

- **新建问题**：发现页多选 finding（成员 id 为独立 `findings.id`，即 `FindingDTO.finding_id`）→ “归并为问题”：必须选择关系类型（`same_root_cause` / `composite_escalation` / `related_manual`）并填写依据；`composite_escalation` 要写组合链、可按建议确认严重级别与理由（确认值不得低于派生最大值）；`related_manual` 依据必填；系统校验 §3.2 #10 的企业集合一致性、≥2 成员、所选成员通过关系边连通，然后创建成员 + 关系边 + 重算，同一事务完成。
- **合并到已有问题**：多选 finding → 选择目标 case：必须为每个新增成员至少建立一条到现有成员的关系边（选择类型 + 依据）；冲突或阻断时整个请求 409 并列出原因，不做静默部分成功。
- **移出子项**：必须带 reason（沿用现有行为）；对每个剩余成员写永久成对阻断；若被移出成员是重复观测或被剩余 duplicate 指向的 canonical，还要按 §5.4 处理身份层（强制独立 / 先提升 canonical）；若剩余成员 <2 → 自动 `dissolved`：在删除被移出成员之前按完整图（含被移出成员与其关系边）写 `finding_case_closures`（记 `removed_finding_id` 与 `reason`），再移除成员/关系边并释放全部成员；若剩余成员 ≥2 但关系图分裂为多个连通分量 → 先写 closure 再按分量自动拆分（每个分量仍需 ≥2，否则同样快照后解散），事件记录 `auto_split`。
- **拆分**：父项详情勾选若干子项 → “拆分为新问题”：所选子集必须自身通过关系边连通（否则要求补选关系/依据），新 case 继承所选子集内部的关系边并重新推导 `group_kind`；新 case 初始报告为空、`report_mode=auto`、`report_dirty=true`、记 `split_from_case_id=源 case id`（仅溯源、不建 FK）；源 case 重新校验连通性/人数并重算 digest；事件记录。自动拆分产生的分量同样记 `split_from_case_id`（R58）。
- **解散**：同一事务先写 `finding_case_closures`（最终成员、关系图、级别与报告版本），再释放全部成员、删除关系边；case 置 `dissolved`。dissolved 详情从 closure 只读还原，事件与历史报告/版本继续保留，不把空成员表误显示成空问题。
- **阻断**：沿用现有 `finding_case_blocks` 的**永久成对阻断**语义（自动与普通手动合并都被拒绝）；如需重新归并被阻断的一对 finding，必须走独立的“解除阻断”显式操作（需权限、填写理由、写事件），不能在普通合并里静默绕过（首期可不实现解除入口）。

### 5.3 两个 case 合并

- **前置条件**：合并后全部成员必须满足 §3.2 #10 的企业集合一致性（全员未归属，或全员同一唯一企业）；必须至少提供一条跨 case 的关系边（选择类型 + 依据；`composite_escalation` 需组合链，`related_manual` 依据必填），合并后成员图保持连通；否则拒绝。
- 目标 case 吸收源 case 的全部成员、内部关系边与跨 case 关系边；已被其他 case 占用的 finding（并发冲突）→ 整个请求 409 回滚并列出冲突，不做部分成功；源 case 在清空当前图前写 closure（`reason='merge'`、`merged_into_case_id=目标 case id`），再置 `dissolved` 并写事件；两侧阻断去重合并（R58）。
- `group_kind` 重新推导（`dedup` / `same_root_cause` / `composite` / `mixed`）；只要存在已确认的组合提升，保留/要求重新确认 `severity_mode=combined_confirmed` 与依据；若任一方原本是 `combined_confirmed` 或目标结果需要提级，必须重新人工确认；否则 `derived_max`。
- 报告取舍：目标为 `manual` 时保留目标正文并标记过期（有新子项），源为 `manual` 且与目标不同时在版本/事件中保存源报告快照，由用户决定是否重新生成或覆盖（首期不自动覆盖）；目标为 `auto` 时按合并后的成员重新生成。
- 整个合并事务内对两个 case 按 id 升序加锁、按确定性顺序处理并各重算一次；重复请求幂等返回当前状态。

### 5.4 重复身份与问题归属的边界（detach / 状态流转 / 去重修复）

`duplicate_of` 是观测层事实（这条观测与哪条 canonical 同指纹），成员是问题层决定。两者都会变化，必须有确定优先级：**人工永久阻断 > 身份层自动投影**；身份层变化可以导致自动拆组，但不能撤销人工移出。

1. **投影规则**：active case 内，对每个成员 `m` 取其 `duplicate_of` 链的 canonical 根 `r`；若 `r` 也在该 case 中且 pair 未被 `finding_case_blocks` 阻断，则保证存在一条 `(r, m, fingerprint_duplicate, source=auto_fingerprint)` 边；不再满足条件的 auto 边在同一事务内删除。`fingerprint_duplicate` 不接受手工/语义来源写入。删边后如断连，按 §4.2/§5.2 的自动拆分规则处理（<2 解散并先写 closure）。
2. **detach 一个重复观测（`duplicate_of IS NOT NULL`）**：写阻断、删成员/边之外，同事务把它“强制独立”：`dedup_bypass=TRUE`、`duplicate_of=NULL`（`dedup_key` 仍为 `''`）。否则它会处于“已被永久阻断、却仍隐藏在同指纹下”的状态，既进不了默认列表也进不了任何问题。独立后它是可见的独立 finding（计入 `standalone_issue_count`），后续同指纹新观测仍走原 canonical（`FindingByFingerprint` 与去重池已排除 `dedup_bypass=TRUE`）。事件记录 `previous_canonical_id`。首期不提供“移出但保留隐藏重复身份”的选项。
3. **detach 一个 canonical（被剩余成员 `duplicate_of` 指向）**：同事务先提升一个剩余 duplicate 为 canonical（优先同 case 内、未 dismissed、按 `created_at, id` 最早；没有则取全局任意 active duplicate；复用 `releaseFindingDedupKey` 的“清旧 key、新 canonical `duplicate_of=NULL, dedup_key=key`、`reparentFindingDescendants`”逻辑），再按投影规则重建剩余成员的同指纹边。若已无任何 active duplicate，key 置空、不提升。被移出的原 canonical 成为独立可见 finding。
4. **detach 其他成员**（同根因 / 组合 / 人工关系，既非 canonical 也非重复）：只做阻断、移除、连通性拆分，不动身份层。
5. **新观测自动入组**：`r` = 新观测 `duplicate_of` 的 canonical 根。优先加入 `r` 所在的 active case；`r` 不在任何 case 时，找包含 `r` 的同指纹 duplicate 的 active case，唯一一个则加入，多个则不猜（只生成待确认建议），一个都没有且 `r` 活跃则沿用“`r` + 新观测新建 dedup case”。全程校验阻断与企业集合。
6. **状态流转与批量去重修复**：`releaseFindingDedupKey` / `restoreFindingDedupKey` / `repairFindingDedup` 只改身份层；改完对受影响 case（旧/新 canonical 与后代所在 case）执行投影重算；`repairFindingDedup` 重跑后对全部 active case 重算一遍投影。投影结果断连时照常自动拆分或解散，不为了维持“曾经在一个问题里”而伪造关系。
7. **永久阻断不被自动撤销**：reconciler、投影重算、状态流转、去重修复都不得为被阻断的 pair 重建成员或边；要恢复必须走显式“解除阻断”（权限 + 理由 + 事件），解除后可重新人工归并或等人工补关系。
8. **legacy 阻断的迁移**：回填 `duplicate_of → case` 时若候选 pair 已被旧任务范围阻断，则不加入该 case，并把该重复观测按第 2 条标记为强制独立（`dedup_bypass=TRUE, duplicate_of=NULL`）并记录迁移事件，避免它既被阻断又不可见。

### 5.5 Agent / triage 工具入口的统一收口

现状（代码事实）：`agent/finding_case_tools.go` 的 `FindingCaseTools()` 含 `list_finding_cases`、`get_finding_case`、`merge_findings_into_case`、`update_finding_case_report`、`review_finding_case`、`detach_finding_case_member`；它被普通 worker（`tools.go` / `tools_insert.go`）和 `TriageTools`（`agent/triage_runner.go` 的 `RunTriage`，`task_mode='triage'` 自动运行的 finding-triage Agent）共用，后三个写工具会把 `t.worker` 当 actor 直接写 `finding_cases` / `report` / 成员与永久阻断。如果不改，它们会绕过 §3.2 #7/#14 与建议流（模型只要调用工具就能建组、写报告、把 finding 永久踢出并阻断）。

统一规则：**任何 Agent 来源都只能产生 pending 建议或评审记录，不能直接改成员、关系、级别、报告正文与阻断**。

| 现有工具 | 新语义 |
| --- | --- |
| `list_finding_cases` / `get_finding_case` | 保留只读；范围从“本任务”收敛为“本任务成员可见的问题 + 全局问题只读字段”，返回带 `state`、`report_status`、`report_dirty` 等新字段 |
| `merge_findings_into_case` | 改名/改语义为 `suggest_finding_case_merge`：只写 `finding_case_suggestions`（`source='ai'`、`relation_kind` 默认 `same_root_cause`、必填 `rationale`、`finding_ids`、可选 `target_case_id`、`chain`、`confidence`、`input_digest`），返回 `{suggestion_id, state:'pending'}`，**不写成员/关系/级别**；同 digest 已有 pending 建议时不重复插入。旧工具名在 Phase 1 直接下线，不再保留直写兼容（避免旧 prompt 继续绕过） |
| `update_finding_case_report` | 从 Agent 工具集移除：父项报告由服务端持久 worker 生成，人工可经 API 编辑（`report_mode=manual`）；Agent 可以触发 `POST /report/generate`（排队）与读取报告，但不能写正文/标题/级别；`group_kind=composite` 的提级也不由 Agent 写入 |
| `detach_finding_case_member` | 改为 `suggest_finding_case_detach`：只写 `finding_case_suggestions(action='detach', target_case_id, finding_id, rationale 必填)`（R56），人工在界面上确认后才执行真正的 detach（写永久阻断 + §5.4 身份处理）；AI 永远不能直接创建永久阻断 |
| `review_finding_case` | 保留为评审证据记录（可写 `finding_case_reviews`），不改变成员；`decision=merged` 的未来建议可直接引用该评审作为依据 |

配套改动：

- `agent/triage_runner.go` 的 `triageSystem()` 提示词重写：从“创建/扩展 case、写统一报告、移出成员”改为“提交 pending 建议与评审证据；明确告知需要人工确认”；结束语从“cases you created, extended, reviewed or detached”改为“suggestions submitted / reviews recorded”。
- `TriageTools()` 不再包含任何直写工具；`TriageAllowedToolNames()` 随 `TriageTools()` 自动收敛（fail-closed allowlist 仍然生效）。
- 普通 worker 的 `tools.go` / `tools_insert.go` 注入的 case 工具也必须是收口后的只读 + suggest 版本；对旧名称的调用返回 `triage-only suggestion required` 一类错误而不是静默成功。
- 若产品上想保留“triage 自动整理”的体验，只能由用户显式开启“自动接受规则来源建议”的设置：`source='rule'` 且通过确定性校验的建议可以自动 accept；`source='ai'` 的建议即使置信度为 1 也只能人工接受（与 R42 一致）。triage 任务本身的产出从“已建组”变为“新增待确认建议”，活动记录/通知措辞同步更新。
- 建议被人工接受时，服务端按当前成员/阻断/企业/连通性/digest 重新校验，并以**确认人**为 actor 写成员与关系，而不是 triage worker；因此审计能区分“AI 建议”与“人批准”。
- 迁移期：旧数据里没有 AI 直接写入的“待迁移痕迹”（旧 case 已按 R14/R27 当 `legacy_manual` 保留），不需要回滚 AI 写入；新服务上线后旧工具名失效即可。

## 6. API 与计数口径

### 6.1 API 草案（命名可按现有风格调整）

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/exploration/finding-cases/stats` | 问题视图专用统计与 facets；返回 `issue_count`、观测口径计数、生效级别分桶等，不改变旧 `/findings/stats` 的字段含义 |
| `GET /api/exploration/finding-cases` | 全局问题列表；复用 `findingFilterFromQuery` 过滤子项；按父项分页；返回 `group_kind`、`severity_mode`、关系摘要、报告状态与过期标记、前 N 个子项预览 |
| `GET /api/exploration/finding-cases/{id}` | 父项详情 + 子项分页 + 关系边 + 报告摘要状态 |
| `POST /api/exploration/finding-cases` | 人工新建问题：`members[]`（≥2）+ `relations[]`（类型/依据/方向）+ 可选 `severity_mode` 确认；校验连通性 |
| `POST /api/exploration/finding-cases/{id}/merge` | 加入成员 / 合并源 case；必须带新增关系边；冲突整体 409 |
| `POST /api/exploration/finding-cases/{id}/detach` | 移出子项（现有，全局化；reason 必填，写永久阻断，<2 自动解散，断连自动拆分） |
| `POST /api/exploration/finding-cases/{id}/dissolve` | 解散问题（释放成员与关系边） |
| `POST /api/exploration/finding-cases/{id}/split` | 拆分所选成员为新问题（校验所选子集连通） |
| `PATCH /api/exploration/finding-cases/{id}` | 修改标题 / 摘要 / 根因 / 主发现 / 关系说明等人工字段（不含报告与生效级别；带 `expected_version`） |
| `POST /api/exploration/finding-cases/{id}/severity/confirm` / `.../severity/reset` | 确认或撤销 `combined_confirmed` 严重级别（必须带 rationale，仅组合/人工确认路径） |
| `POST /api/exploration/finding-cases/{id}/relations` / `DELETE .../relations/{relationId}` | 新增/删除关系边（类型 + 依据；删除后需保持连通，否则拒绝或走拆分） |
| `PATCH /api/exploration/finding-cases/{id}/report` | 人工编辑父项汇总报告（必须带 `expected_report_version`；产生新版本，`report_mode=manual`） |
| `POST /api/exploration/finding-cases/{id}/report/generate` | 按当前成员与关系生成/重生成汇总报告；异步 `202` + `report_status=queued`（worker 领取后 `generating`）；支持 `source_digest` 幂等复用与 `force` |
| `POST /api/exploration/finding-cases/{id}/report/restore-auto` | 从手工版切回自动生成（不立即覆盖，按策略重生成） |
| `GET /api/exploration/finding-cases/{id}/report/versions` | 报告版本列表（含来源摘要、生成方式、时间、操作人） |
| `GET /api/exploration/finding-cases/{id}/report/versions/{version}` | 指定版本的正文、译文、来源快照与关系快照 |
| `POST /api/exploration/finding-cases/{id}/report/versions/{version}/restore` | 以历史版本创建新版本（不删除历史） |
| `POST /api/exploration/finding-cases/{id}/recompute` | 手动重算（运维 / 修复入口） |
| `GET /api/exploration/finding-cases/suggestions` + accept / reject | 归并建议列表与决策（含关系类型、置信度、依据、组合链） |

现有的 `GET/POST /api/tasks/{id}/finding-cases` 保留为任务范围兼容入口，供任务详情面板使用；返回结构只追加字段，不删除旧字段，保证滚动升级期间旧页面可用。具体语义（见 R47）：

- DTO 继续输出数字字段 `task_id`（`FindingCase.task_id: number` 是旧前端必填字段）：任务入口响应里统一填当前路由 task id，使 `FindingCasePanel.openAdd → loadCandidates(String(caseData.task_id))` 仍拉当前任务的候选；全局接口返回 `COALESCE(origin_task_id, 0)`，新前端不得再用该字段做作用域。
- `GET /api/tasks/{id}/finding-cases` 返回 `origin_task_id = id` 或“当前成员中有 `findings.task_id = id`”的 case（按 id 倒序、沿用原 limit 规则、包含 dissolved 以保持旧行为）。不能只按 `origin_task_id`，否则跨任务问题在参与任务里看不到；case 详情的成员仍为全量当前成员（旧面板只读展示，不受影响）。
- `POST /api/tasks/{id}/finding-cases` 仍要求提交的 finding 都属于该 task，走统一创建校验（≥2、阻断、企业一致性、连通性），落 `origin_task_id = id`；旧请求没有关系类型时，由服务端把它作为显式人工操作写入 `legacy_manual` 关系边（`source='legacy'`，rationale 记“旧任务面板创建”）。旧 `POST .../merge` 未带 `relations` 时，为每个新增成员写一条到现有主发现（无则最小 id 成员）的 `legacy_manual` 边，并照常做阻断/企业/连通校验。
- 所有响应中的父项报告生成状态字段使用 `report_status`，不得复用 `findings.report_state`。

兼容说明：现有 `PATCH /api/exploration/finding-cases/{case_id}/report` 一次可写 `title/summary/severity/report` 且用 `expected_version`。兼容期它继续接受 `title/summary`（人工字段）与 `report`（写入新报告版本、切 `manual`），但 `severity` 若大于等于派生值以外的值且没有确认语义时返回 400/409，要求走 `severity/confirm`；Phase 2 改造 `FindingCasePanel` 拆成“保存报告”“保存基本信息”“确认组合级别”三个动作。全局详情/操作接口用不依赖 task 的 `GetFindingCaseByID`；任务兼容入口继续按 `FindingCaseTaskID` 限定原任务。

评审兼容：`POST .../review` 继续记录 `merged|independent` 判断、理由与根因证据，缺理由的 `merged` 仍按现有逻辑降级为 `independent`，但评审结果**只作为关系判断的证据**，不直接增删成员或关系边。`independent` 不会偷偷移出成员；需要移出时由界面引导走带 reason 的 `detach`（产生永久阻断与事件），或把评审转为待确认建议。新增/删除关系、创建/合并/移出/拆分是唯一改变归属的路径。

### 6.2 响应与 ID 的统一出口

- `FindingDTO.finding_case_id` 保持字符串 case id 和 `omitempty` 兼容；所有 handler 最终经共享的 finding presenter 补齐，禁止每个 endpoint 自行拼 DTO。至少覆盖现有 `attachFindingCaseIDs/ID` 调用面：全局裸数组、全局分页、任务/继承任务列表、single get、finding 编辑响应、MCP list/get、同步 JSON 导出、异步 JSON 导出；新增的 issue 展开子项、建议预览、搜索与详情返回直接复用同一 presenter。
- 对没有 DTO 的 CSV、Markdown、证据 ZIP，渲染器显式接收 `map[findingID]issueRef`：CSV 增加 `issue_id` 列，Markdown/ZIP 在每个 finding 标题旁写所属问题与链接，报告导出的 head 中写当前问题数/观测数口径。不能出现 JSON 有归属、CSV/Markdown 没归属的不一致。
- 写接口（归并、关系、报告、移出）只用独立 `findings.id`。读接口若同时返回 node id 与 finding id，测试要构造“node id 恰好等于另一条 finding id”的碰撞数据，证明调用者用错字段时不会作用到那条无关 finding。

### 6.3 计数口径

与 `findings-page-review-and-optimization.zh-CN.md` 的 F2 口径对齐，不重用已有名字。**旧 `/api/exploration/findings/stats` 不改语义**：`total/pending/submitted/critical/...` 继续统计默认可见的 finding 观测，`vulnclasses` 与 `tasks` facets 也保持现定义；问题视图只调用新的 `/finding-cases/stats`，避免一次升级把总览、发现页旧视图和外部调用方的计数含义同时改掉。

| 指标 | 定义 |
| --- | --- |
| `issue_count` | 问题视图的结果行数：命中的 active case + 未归并的可见 canonical finding（独立问题）。它是问题分页的 `total`；等于 `grouped_issue_count + standalone_issue_count` |
| `grouped_issue_count` | 命中的 active case 数 |
| `standalone_issue_count` | 未属于任何 active case、且 `duplicate_of IS NULL` 的命中 finding 数 |
| `observation_count` | `issue_count` 各结果行所代表的全部当前成员（不论 status）：归并问题包含其全部成员，独立问题包含自身；这是展开后可逐行核对的成员总数，不随当前显示筛选缩小 |
| `unique_observation_count` | 上述观测中 `duplicate_of IS NULL` 的行数，用于和旧观测口径对账 |
| `matched_observation_count` | 上述全部观测中命中当前筛选的行数 |
| `matched_member_count` | 单个问题下命中当前筛选的子项数，用于“命中 N / M 项”；`M` 是该问题全部当前成员数（`member_count`，不是 `effective_member_count`） |
| `task_group_count` | 现有“按任务”视图的组数，保持原语义不变 |

规则：

- 筛选先作用于观测：默认可见基线仍是 `duplicate_of IS NULL`（`include_duplicates=1` 时放开）；归并问题只要至少一个可见成员命中就进入结果。一旦问题进入结果，详情与展开表仍展示/统计其**全部当前成员**，同时以 `matched_observation_count / matched_member_count` 标注为什么命中，避免筛选把同一问题的成员和报告拼成残缺版本。
- 问题级严重级别统计按生效级别分桶；组合型 `combined_confirmed` 只计一次并保留 `severity_mode`，不能同时按每个子项严重级别重复累计。`vulnclasses` 等 facets 说明其维度是“命中成员”，不能当作问题严重级别。
- 列表分页以问题为单位，`total = issue_count`；展开后的子项在问题内单独分页。统计卡片必须同时给出口径名称；新接口可继续返回一个 `total` 作为分页兼容字段，但前端问题视图只将其显示为“问题数”，旧接口不在原地改义。
- 导出链路：沿用 `export_jobs` 异步导出（`server/finding_export_jobs.go` 的 `findingExportJobParams`、`buildFindingsExport`、`server/export_jobs_worker.go`），新增“问题聚合（issue）”口径：按问题分页/过滤，每项正文使用父项当前版本汇总报告 + 来源子项索引，子项明细作为可选附录；导出元数据写明口径与报告的 `report_version`/`report_source_digest`。默认问题视图导出用 issue 口径，现有 findings 明细导出保留且不改变其列义。
- 企业归属边界：Phase 1 起 active case 只接受 §3.2 #10 的“全员未归属”或“全员同一唯一企业”；这不等于权限隔离。当前读取由全局 `perm.View` 控制，`company` 只是筛选，所以有 View 的用户仍可切换企业查看；reconciler 在企业归属变化后按新的集合拆分/重建，是为了保持问题归属与报告语义一致，不能宣称“越权阻止”。若后续引入按企业 ACL，则列表、手工详情、统计、导出 worker 与报告生成 worker 都需统一按调用者/授权范围裁剪。
- 风险：`risk_intel_finding_links` **不新增 case_id 列**（避免同步漂移），保留到具体 finding 的来源链接。映射键不能写 `COALESCE(case_id, finding_id)`：case id 与 finding id 来自不同序列，数值会碰撞；统一用带类型前缀的 `issue_key = case:<case_id>` 或 `finding:<finding_id>`。按 `(match_id, issue_key)` 去重计数，详情仍保留每条 finding 链接及依据。必须同步改造 `risk_triage.go` 的队列计数与 `linked` 筛选、匹配详情、`risk_review.go` 的事实汇总、`company_summary.go` 的已关联统计，抽取同一个解析表达式/视图；只改详情会让列表显示 2 条、详情合并成 1 条。

## 7. 页面交互

### 7.1 发现页

- 视图改为：**按问题（新） / 全部发现 / 按任务 / 按资产**；“按问题”默认，用户可切回“全部发现”（“全部发现”维持现有 canonical 列表行为，不回归）。
- 父项行：折叠箭头 + 严重级别（组合提升时带“组合提升”标记与 tooltip 依据）+ 问题标题（附根因/关系摘要）+ 关系类型徽标（重复 / 同根因 / 组合 / 人工关联，多个取前 2 个 + 计数）+ 聚合状态 + 子项数 + 资产数 + 涉及任务数 + 最近发现时间；折叠箭头切换展开，标题进入父项详情。
- 展开区：行内嵌套紧凑的 finding 表格（复用现有子表格样式与表内滚动规范），显示子项的严重级别、名称、状态、验证、资产、任务、时间以及“与父项的关系”；默认每页 5–10 条，支持“查看全部”跳到父项详情子项 tab；可勾选、移出、打开子 finding 详情。
- 展开行与父项行提供“汇总报告”快捷入口，直接打开父项详情的报告 tab；不需要逐个打开子 finding 报告。
- 单条独立 finding 无折叠箭头，直接进入原详情页。
- 筛选、排序、搜索保持现有能力：筛选作用于子项；排序可按父项生效级别、最近发现、子项数；展开状态可选写入 URL（如 `open=<caseId>`）便于刷新/分享，其余交互状态沿用现有 reducer。
- 数量显示：顶部与分页标注“N 个问题 / M 条观测”；不使用模糊的“总数”。

### 7.2 父项详情页

- 路由建议：`/function/findings/issue?id=<caseId>`（或复用 `/function/findings/detail` 加 `scope=issue`，实施时按现有路由风格定）。
- Tabs：**汇总报告（默认）** / 概览（派生指标、严重级别依据、状态/验证分布、资产、涉及任务、时间线）/ 子项（分页表）/ 关联关系（关系边列表、方向、来源、置信度、依据；可补标/新增/删除关系）/ 变更记录（events）。
- 汇总报告 tab：顶部展示生成时间、来源子项数与 `report_source_digest` 摘要状态；`report_dirty` 时显示过期横幅（“有新子项 / 子项报告已更新 / 关系有变化，重新生成”）；提供“生成 / 重新生成”“编辑”“历史版本”“复制 / 导出”“语言切换”“恢复自动更新”。正文关键结论的来源以子项徽标呈现，点击跳到对应子 finding。人工编辑后显示“手工版已锁定，不会被自动覆盖”。
- 编辑边界：报告 tab 的“编辑”只保存报告正文（`expected_report_version`）；标题/摘要/根因/主发现由概览或“基本信息”单独保存（`expected_version`）；生效严重级别只在概览里通过“确认组合级别 / 撤销确认”操作（必须填依据），不能随报告保存顺带修改。
- 组合提升：概览与报告都显示“为什么高于任一子项”的组合链与依据；严重级别旁可发起“确认组合级别”（需填写依据并确认人）。
- 操作：合并发现、移出子项、拆分、解散、设为主发现、生成/重新生成报告、重新计算、编辑关系。

### 7.3 手动归并 / 合并对话框

- 第一步选择关系类型：同根因不同触发 / 组合提升 / 其他关联（`related_manual`）；同指纹重复只能由系统自动产生，不作为手动类型。
- 第二步填写依据：`related_manual` 必填理由；`composite_escalation` 必填组合链（可选成员作为前置/后续、描述依赖与触发步骤），并可接受/修改建议的严重级别，确认时写 `severity_mode=combined_confirmed` 与 rationale；`same_root_cause` 可补充证据说明。
- 预览：合并后的成员数、关系边、推导的 `group_kind`、生效严重级别（derived / combined）、冲突与阻断列表；冲突时禁用提交并展示原因。
- 提交后同一事务写成员/关系、重算、写事件；失败整体回滚。

### 7.4 子 finding 详情页与任务详情

- 子 finding 详情页顶部增加“所属问题”链接与“移出问题”操作（仅成员可见时显示）；从父项展开进入时保留返回路径（沿用现有 finding 返回目的地 / `findingReturnHref` 思路，返回父项对应展开态）。
- 子项行的跳转、勾选、移出一律使用独立 `finding_id`（`FindingDTO.finding_id`），不得用任务行 `FindingDTO.id`（exploration node id）；`FindingDTO` 已有的 `finding_case_id` 可直接用于显示“所属问题”徽标与跳转。
- 任务详情的 findings tab 继续显示该任务自己的 finding；属于问题的行显示“所属问题”徽标与跳转，计数仍按任务范围，不混用全局问题数。
- 现有 `FindingCasePanel` 的任务内归并能力收敛到问题模型，不再保留两套用户可见的“合并”概念。

### 7.5 空态与边界

- active case 始终 ≥2 成员；不可能出现空问题或单成员 active 问题（移出/删除后自动解散并释放成员，见 §4.2、§5.2）。
- 历史 `legacy_manual` 问题显示“历史归并，未标注关系”徽标，可补标关系类型（补标需依据，写事件）。
- `duplicate_of` 观测作为子项展示时标注“同指纹重复”，与语义/组合关系子项区分。
- 中英文 i18n 同步补齐（问题 / 子项 / 观测数 / 关系类型 / 移出 / 拆分 / 解散 / 组合提升等）。

## 8. 迁移与分阶段落地

### 8.1 数据库迁移

- 编号：实施时取当时最新迁移的下一个（当前最后为 `0167_scan_node_work_requeued.sql`，预计 `0168_finding_cases_global.sql`；实施前再次核对）。
- 扩展现有 `finding_cases` 及关联表：增加 §3.3 的字段与索引；新建 `finding_case_relations`、`finding_case_suggestions`、`finding_case_recompute_queue`、`finding_case_report_versions`、`finding_case_report_translations`、`finding_case_closures`；全局化 `finding_case_blocks`；索引至少覆盖 `finding_cases(state)`、`(state, last_seen_at DESC)`、`(company_id, state, last_seen_at DESC)`、`finding_case_members(case_id, added_at)`（`UNIQUE(finding_id)` 已有）、`finding_case_relations(case_id, finding_a, finding_b, relation_kind)` 与两端复合成员 FK、`finding_case_suggestions(state, created_at)`、`finding_case_recompute_queue(requested_at)`。
- 外键迁移顺序固定为：加 `origin_task_id` 等新列并回填 → 按 `pg_constraint` 实际名称删除 `finding_cases` / events / reviews 上的旧 `task_id` CASCADE FK 与 `NOT NULL` → 对 `case_id` 之外仍需要的来源列重建 `ON DELETE SET NULL` FK → 迁移 reviews 的 `finding_id`（可空 SET NULL + 旧值写 `finding_ref`，已有数据补最小 `finding_snapshot`）→ 重建全局阻断 PK。禁止直接 `ALTER COLUMN task_id DROP NOT NULL` 后保留旧 CASCADE；迁移测试要实际删除来源 task，断言 case、事件、评审与报告版本仍存在。旧归档没有 issue sidecar 时不算迁移失败，按“只恢复 finding”的兼容路径处理。
- 缓存失效触发器：给 `finding_cases`、`finding_case_members`、`finding_case_relations`、`finding_case_blocks`（全局化后）、`finding_case_suggestions`、`finding_case_closures`、`finding_case_report_versions`、`finding_case_report_translations` 全部挂 `trg_suncrow_data_version`（`AFTER INSERT OR UPDATE OR DELETE ... FOR EACH STATEMENT EXECUTE FUNCTION bump_data_version()`，与 0147 对既有表的做法一致）；`finding_case_recompute_queue` 是内部队列不挂（写队列的那次 `findings` / `finding_retests` 写入已经 bump）。父项重算写 `finding_cases`、报告状态或版本变化也同样使全局版本递增，问题列表/统计/详情缓存不会陈旧（见 R46）。
- 回填（幂等，沿用 `finding_dedup_backfill_version` 的 settings 版本键模式，如 `finding_case_backfill_version`）：
  1. 现有 `finding_cases`：`task_id` 转为 `origin_task_id`；`group_kind='legacy'`；为每个 case 生成星形 `legacy_manual` 关系边（以最小 finding id 为锚点连接其余成员，`source='legacy'`、`rationale='历史任务内归并'`）；补齐派生字段并重算；现有成员保持不变。`state='dissolved'` 的历史 case 只保留历史，不重建成员。旧 `severity` 若高于子项派生最大值（旧版本允许人工设置且无依据），迁移为 `severity_mode='combined_confirmed'`、`severity_rationale='迁移自旧版本人工设置，待补充依据'`、`confirmed_by='migration'`，保留原值而非静默降级；否则走 `derived_max`。
  2. 现有 `duplicate_of`：对每个有重复观测的 canonical，若 canonical 尚未在任何 active case 中 → 创建 case（`group_kind='dedup'`，canonical + 其 `duplicate_of` 观测，`primary=canonical`，写 `fingerprint_duplicate` 关系边）；若已在某 active case → 把这些重复观测加入该 case 并补写关系边（已在其他 case 的跳过并记录）。若候选 pair 已被旧 `finding_case_blocks` 阻断而不能加入 case，或 canonical 已不活跃导致无法建组，则按 §5.4 第 2/8 条把该重复观测置为强制独立（`dedup_bypass=TRUE, duplicate_of=NULL`）并记录迁移事件，不能让它既不进问题又不可见。
  3. 现有 `finding_case_blocks` 回填到全局阻断表（或重建后的全局约束），去重冲突对。
  4. 现有 `finding_cases.report` 非空的：写入 `finding_case_report_versions`，`version` 取旧 `finding_cases.report_version` 的原值（不是硬编码 1；旧接口每次 PATCH 都会自增，客户端可能持有更大的 `expected_report_version`），保留原文，标记 `report_mode=manual`、`report_status='ready'`、`report_generated_by='manual-edit'`，`report_source_digest` 置空使其显示过期，可随时重新生成。空报告（`report=''`）不建版本行：`report_mode='auto'`、`report_status='none'`、`report_version=0`（旧默认值 1 只是占位，不代表存在报告版本）。迁移后 `report_version` 一律等于“当前版本行的 version”，保证 `PATCH report` 的乐观锁与 `/report/versions/{version}` 对得上（R57）。
  5. 回填按确定性顺序处理（case id / finding id），依赖约束防重；最后统一重算、校验关系连通性并跑对账 SQL；对无法满足连通的异常记录修复清单（正常应只有空的/历史 dissolved case）。
  6. 为已有 reviews 回填 `finding_ref=finding_id` 与最小快照；已有事件只补 `origin_task_id`，不伪造不存在的关系类型。迁移不把旧报告正文写入恢复 sidecar，也不因来源任务已删除而删历史。
- 回滚边界：该迁移会拆除旧 task/finding CASCADE 并改变列义，不能声称“只追加列、旧二进制可直接运行”。迁移与新服务版本一起发布；回填版本键用于安全重跑，不代替数据库回滚。若尚未产生跨任务/多成员全局 case，可用 down migration 把这些列重新映射回单 task；一旦存在无法由旧单 task 模型表达的全局 case，必须阻止降级并从迁移前备份恢复，不能为了降级静默删掉全局关系与历史。

### 8.2 分期

| 阶段 | 内容 | 通过条件 |
| --- | --- | --- |
| Phase 1 数据与 API | 迁移、关系边表与连通性校验、重算函数/锁/重算队列与触发器、全局列表/详情/合并/移出/拆分/解散/关系 API、报告版本存储与人工编辑版本化、Agent/triage 写工具收口为只读 + suggestion-only（§5.5）、回填与对账、DB/API 测试；不改 UI | 旧接口兼容；迁移幂等；派生列与实时聚合零差异；关系连通与冲突规则有测试覆盖；报告版本可追溯；Agent 无法直接写成员/报告/阻断 |
| Phase 2 页面与交互 | “按问题”视图与折叠子表（关系徽标）、父项详情页（汇总报告 tab 默认：生成/过期提示/版本/语言/导出；关联关系 tab）、带关系类型的手动归并/合并对话框、子项所属问题与返回路径、i18n、reducer 测试 | 展开/分页/筛选/返回刷新行为稳定；问题数与观测数在列表、卡片、分页一致；打开问题即可阅读完整汇总报告，无需逐个看子报告；无 N+1 请求 |
| Phase 3 自动化与全局口径 | 关系建议（同根因/组合提升）与可配置自动归并（组合类永不自动）、汇总报告自动重生成/冲突检测/翻译缓存、风险引用问题、报告/导出/看板统一口径、复测聚合、对账任务 | 自动归并可关闭、可审计、可撤销；AI 不直接写级别/状态；风险不因观测增加重复；导出与页面口径一致；报告自动刷新不覆盖人工版 |
| Phase 4 可选增强（已实施） | 批量操作、问题时间线/关系图可视化增强、报告模板/差异对比增强、按问题的资产树聚合 | 批量结果逐项返回并可审计；资产树/时间线/关系图均从现有接口数据派生；版本差异与模板不覆盖人工稿 |

### 8.3 落地记录（v0.9）

- 规则建议引擎：`RunFindingCaseRuleSuggestions` 按 `(asset_ref_id, lower(vulnclass))` 聚合 ≥2 条 active、非 `duplicate_of`、非 `dedup_bypass`、非 dismissed 的 finding，企业不一致时跳过；建议 `source='rule'`、`relation_kind='same_root_cause'`、confidence 0.6。同 digest 已 rejected/expired 的建议不复活；accept 时若目标已失效/冲突，建议转 `expired`。
- 自动采纳：设置键 `finding_case_rule_auto_accept`（`GET/PUT /api/exploration/finding-cases/rule-suggestions/settings`），开启后规则建议以 `rule-auto` actor 走同一 accept 路径（可审计、可撤销）；AI 来源建议永不自动接受，组合提升类不参与自动归并。
- 调度：服务端 singleton 角色 `finding-case-rule-suggestions` 每 5 分钟执行一轮；`POST /api/exploration/finding-cases/rule-suggestions/run` 支持手动触发并返回 `candidates / created / auto_accepted / expired`。
- issue 口径异步导出：`POST /api/export-jobs/finding-issues`（`format` 支持 `json` / `md-single` / `md-zip`，`filters` 复用列表查询串），导出父项当前汇总报告 + 成员索引 + 关系，JSON 带 `scope:"issue"`、`issue_count`、`observation_count`；导出历史页显示“漏洞问题报告”。
- 列表与统计：按成员级筛选（`q` / `severity` / `company`）时返回 `matched_member_count`、`matched_observation_count`；任务侧 case 列表改为批量装载，去掉 N+1。
- 前端：问题视图支持搜索/严重级别/归并类型/报告状态/排序、展开状态写入 `?open=<caseId>`、子项默认显示前 5 条并可“显示全部”、父项行展示 `Matched x of y` 与汇总报告快捷入口、拆分对话框、报告版本/语言切换；总览页新增 issue 口径统计卡（按企业过滤）。
- 复测聚合：`finding_retests` 的写入触发器入重算队列；`retest_summary` 按状态/结论聚合；`computeCaseDigest` 新增全部复测行的摘要（id/finding_id/status/verdict/summary/evidence/error/started_at/finished_at），仅改复测结论或内容也会把父报告标脏并排队重生成。
- 组合提升建议：`caseCompositeRole` 按“同一资产上 enabler（信息暴露/错误配置等）+ impact（注入/代码执行等）”确定性识别，最多 2 个不同类目的 enabler + 1 个 impact；建议 `relation_kind=composite_escalation`、`proposed_group_kind=composite`、`proposed_severity` 为派生上限提升一档（low→medium→high→critical，critical 不再提级），`chain` 记录“前置 → 影响”步骤。组合类**永不自动采纳**（即使开启规则自动采纳）；人工 accept 后才创建/加入问题并写入 `severity_mode=combined_confirmed`（不低于派生值，记录 rationale 与确认人）。AI 的 `suggest_finding_case_merge` 同样可携带 `proposed_severity`。
- 对账任务：singleton 角色 `finding-case-reconcile` 每 30 分钟按游标轮转最多 200 个 active 问题，比对 `member_count/effective_member_count/severity/group_kind/status_summary/verification_summary/retest_summary/asset_count/task_count/company_id/primary_finding_id/report_source_digest` 与实时值，按既有自动拆分规则修复并记录到 `finding_case_reconcile_repairs`；最近一次结果写入设置 `finding_case_reconcile_last`。手动入口：`GET/POST /api/exploration/finding-cases/reconcile`，发现页问题视图工具栏提供“对账”按钮。
- 子项独立分页：展开问题后的子项表使用独立分页（默认每页 5 条，可切 5/10/20），不再使用“前 5 / 全部”；建议卡片展示建议级别与组合链。
- 迁移：`0170_finding_case_composite_reconcile.sql` 为 `finding_case_suggestions` 增加 `proposed_severity`，新增 `finding_case_reconcile_repairs` 与其 `trg_suncrow_data_version` 触发器。

### 8.4 落地记录（Phase 4）

- 批量操作：`POST /api/exploration/finding-cases/batch`（Operate 权限，审计事件 `finding_case.batch_<action>`）支持 `recompute` / `regenerate` / `dissolve` 三种动作；请求先去重并升序处理（单次最多 100 个问题），逐个问题复用既有重算、报告排队与解散路径，业务错误（不存在、冲突、无效）聚合进 `errors` 返回而不中断整批，系统错误直接失败。批量解散必须带理由。发现页问题视图提供行勾选与批量工具栏（重新计算、重新生成报告、解散确认框、清除选择），筛选或分页变化时自动清空选择。
- 按问题的资产树：`BuildFindingCaseAssetTree` 用问题全部成员（含重复观测）的 finding id 复用 `buildFindingAssetTree`，新增 `GET /api/exploration/finding-cases/{case_id}/assets`（View 权限）；问题详情页总览新增“影响资产”卡片，按层级扁平化展示资产类型、名称与命中数，超出上限时提示仅显示最相关层级。
- 时间线：问题详情页总览新增“时间线”卡片，按时间升序展示变更事件（类型、操作者、时间与详情）。
- 关系图：问题详情页“关联关系”tab 新增纯 SVG 径向关系图（成员按严重级别着色、关系边按类型着色与线型区分、边标签、图例与成员/关系计数），不引入额外依赖。
- 报告模板与版本差异：报告编辑区提供标准报告 / 执行摘要 / 修复计划三种模板骨架，空稿直接填充、非空稿追加且不覆盖已有内容；报告历史弹窗支持“与当前版本对比”，以 LCS 行差异展示新增/删除行（超大文本退化为全量替换，避免阻塞 UI），无差异时明确提示。
- 测试：新增 `TestFindingCaseAssetTreeAndBatchActions`（资产树计数、批量重算含重复与不存在 id、批量重新生成排队、批量解散无理由被拒与带理由成功、非法动作被拒）与 `report-tools.test.mjs`（行差异、无差异、模板填充/追加）。

## 9. 测试矩阵与验收

### 9.1 DB / 重算 / 关系

- 唯一归属：同一 finding 并发加入两个 case，只有一个成功，另一个返回冲突。
- 深度：case 不能成为成员；不能把 case 合并进自己的成员集合。
- 关系连通：创建/合并/拆分子集不连通时拒绝；移出导致断连时自动按分量拆分并解散 <2 的分量；删除关系边导致断连时拒绝或走拆分；不存在孤立成员。同一 pair 同时保存 `fingerprint_duplicate + same_root_cause` 两条不同 kind 的边；插入端点不在该 case 的关系会被复合 FK 拒绝。
- 关系类型：每种 `relation_kind` 的必填字段校验（`related_manual`/`composite_escalation` 的 rationale、方向）；`fingerprint_duplicate` 只能由自动去重产生。
- 严重级别：`derived_max` 随子项变化；`combined_confirmed` 必须带 rationale + 确认人，仅人工可写，AI/建议不能直接写入；确认值不得低于当时 `derived_max`；后续子项升级超过确认值时生效级别取 `derived_max` 并标记确认过期；撤销后回到 `derived_max`。
- 重算：子项 status / severity / verification_status / poe_level / 复测 / 资产引用 / task_id / report 版本变化、关系增删、成员变化都会触发重算且 `version` 递增；批量变化只重算一次。所有直接写 `findings` 的路径（批量状态、报告版本写入、验证回写、复测、任务删除 SET NULL、资产引用同步）都能通过触发器入队并由 worker 收敛；reconciler 能修复人为制造的缓存漂移。
- 重算边界：只改 `report_zh` 译文缓存或 `report_state` 流程阶段不改变问题派生值和 digest，队列不应增长；同一 canonical 的重复观测若报告 hash 完全相同只喂一份，若出现新证据/新报告则必须进入汇总，计数与来源索引始终覆盖全部当前成员。
- 复测：对 active case 成员依次执行复测创建（pending）→ 开始（running）→ 记录结论（reproduced/fixed/inconclusive）→ 完成（completed/failed/stopped），以及会话失败回收，每一步父项 `retest_summary` 与 `report_source_digest` 都在 worker 消费队列后更新；只改 `notes` / `snapshot` 不入队；completed+fixed 同时改 finding 状态时只收敛为一次重算。
- 成员 / 有效成员口径（§4、R53）：构造 3 成员 case，把其中 severity=critical 的成员标 `false_positive` → `derived_max` 降为其余有效成员最高级别，`member_count` / `observation_count` / `matched_member_count` 仍为 3，`status_summary.effective_member_count` 变为 2；再把剩余成员全标 `ignored`/`duplicate` → `derived_max=''` 且 `status_summary` 为对应全量状态；`combined_confirmed` 在 `derived_max` 变空时不被降级也不误报过期（只有 derived 超过 confirmed 才算过期）。
- 主发现指针（R54）：`primary_finding_id` 指向的成员被 detach / 拆分带走 / 解散 / 物理删除（含 DB 级联）后该列为 NULL（删除路径由 FK `ON DELETE SET NULL` 保证，其余由事务内显式置空）；`recomputeFindingCase` 全程不写该列；reconciler 对其做“必须 ∈ 当前成员”的校验并修复。`primary_finding_id` 指向成员被任务归档删除后同理置空，恢复时不覆盖当前主发现。
- 并发锁（R52）：事务 A 对 canonical 执行 `SetFindingStatusTx(false_positive)`（持 fingerprint 锁）与事务 B 对同一 case 执行 detach canonical（需提升 duplicate、持 case 锁）并发运行，不出现死锁/40P01 失败，且最终身份与投影收敛（若确需重试，只允许有限次）；并发“新观测入库 + 同 case 归并”与“detach 成员”下 `finding_case_members UNIQUE(finding_id)` 与关系连通性不变量不被破坏；`pg_locks`/单元测试断言 case 锁使用独立命名空间，task id 与 case id 同值互不阻塞。
- 成员操作：加入、移出（reason 必填）、拆分、合并、解散；移出写永久阻断且自动建议/普通合并被拒绝；解除阻断必须独立显式操作并写事件；取消/重试幂等。
- 少员组：最后一个成员移除或剩 1 个时 case 自动 dissolved 并释放全部成员；不会存在 member_count<2 的 active case。
- 终态历史：主动 detach 造成少员、显式 dissolve、split 后小分量解散，都在删除当前成员/关系边前写唯一 closure；dissolved 详情能还原最后成员、关系、级别与报告版本，重复 dissolve 不重复写。
- 删除与级联：`DELETE /api/exploration/findings/{id}`、`DeleteFinding`、`DeleteFindingsByTask`、任务清理与探索节点级联删除后，成员/关系边级联删除触发重算：剩 <2 自动 dissolved；≥2 但断连先按同指纹/`duplicate_of` 补边，否则按分量拆分；删除 canonical 触发 `rehomeFindingDedupRootsTx` 改 `duplicate_of` 时同步重建 `fingerprint_duplicate` 边；全程写事件。
- 身份层与投影（§5.4）：detach 重复观测后该 finding `dedup_bypass=TRUE, duplicate_of=NULL`，不在任何 case、默认列表可见、后续同指纹新观测不归到它；detach canonical 会提升剩余 duplicate 并保持剩余 case 的投影连通；`SetFindingStatus` 把 canonical 判 false_positive / 恢复、入库遇 dismissed canonical、`repairFindingDedup` 重跑之后，相关 case 的 `fingerprint_duplicate` 边与拆分结果正确；被阻断的 pair 永不被投影重建（reconcile 反复运行也不复活）。closure 时机：2 成员 1 条边，detach 其中 1 个 → closure 在删除任何成员之前写入，含原始 2 成员、该边、被移出成员与原因，dissolved 详情可完整还原；重复请求不重复写。
- 历史留存与外键：删除来源 task（不删 findings）后 case / 事件 / 评审 / 报告版本全在，问题只把 `origin_task_id` 置空；物理删除 finding 后问题本体、报告版本和事件仍在，评审的 `finding_id` 置空但 `finding_ref` 与快照仍可读；删除 case 时其私有事件/版本按 FK 清理，重算队列的悬空项被 worker 无害消费。
- 归档恢复：sidecar 与 findings 在同一 `REPEATABLE READ` 快照内采集（并发写入不会混入），含相关 case 的完整成员/关系/阻断上下文，格式为 4；**恢复保留原 finding id（`json_populate_recordset`，不重映射）**，sidecar 用同一 id，并按当前阻断/企业/连通/占用重新校验。恢复 findings 时先清空 `dedup_key` / `duplicate_of` 再按当前身份层重建：归档 canonical 后其 key 被 rehome 提升出的 duplicate 或新观测占用时，恢复不得因唯一索引冲突而失败，恢复行要么成为 canonical 要么指向当前 canonical，随后投影同步；`dedup_bypass=TRUE` 的人工独立标记保持不变。原 case 仍 active 且校验通过时只重挂观测并重算，绝不覆盖现有报告/标题/级别；原 case dissolved/缺失时只产生待确认建议，不自动复活；格式 1..3 或无 sidecar 的旧归档只恢复 finding、不猜测关系；重复恢复幂等。
- 归档恢复身份重建（R55）：归档 canonical 所在任务后，其他任务的 duplicate 被 rehome 提升为新 canonical（持有 `dedup_key`）；恢复时 `INSERT` 不得因唯一索引冲突失败，恢复出来的 finding 变为指向当前 canonical 的 duplicate（`dedup_key=''`、`duplicate_of=当前 canonical`），若期间没有任何活跃持有者则重新成为 canonical；快照里 `duplicate_of` 指向已被删除的外部 canonical 时不残留悬空指针；`dedup_bypass=TRUE` 保持；投影与 sidecar 成员重挂在身份重建之后进行。
- 建议动作与幂等（R56）：写入 `action='merge'` 与 `action='detach'` 两类建议；accept detach 以确认人为 actor 走同一 detach 路径（写阻断、§5.4 身份处理、closure 若解散、重算）并写 `result_case_id`；重复 accept 直接返回同一结果，不重复写阻断/事件/closure；accept 时成员已不在 case / 问题已 dissolved / digest 变化 → 409 并标 `expired`；reject 后同 `(action, target_case_id, finding_id, input_digest)` 不再产生新 pending；`target_case_id` 为空的 detach 建议被拒绝。
- 旧报告版本迁移（R57）：旧 case `report='...'`、`report_version=7` → 迁移后版本行 `version=7`、`report_version=7`、`report_mode='manual'`，随后 `PATCH report` 带 `expected_version=7` 成功并产出版本 8（不是从 1 重新开始）；空报告旧 case（旧默认 `report_version=1`）→ 无版本行、`report_version=0`、`report_status='none'`，`GET .../versions/0` 按“无版本”处理；`finding_case_report_versions` 上的 UPDATE 被触发器拒绝。
- closure 溯源（R58）：合并 A→B 后 A 的 closure 记 `merged_into_case_id=B`；拆分 B 出的 C 记 `split_from_case_id=B`；C 之后解散/再次拆分时 closure 保留 `split_from_case_id`；auto_split 产生的分量同样带来源；这些字段仅溯源，来源问题被删除后不产生悬空外键错误。
- 人工字段保护：子项/关系变化、重算、reconciler 修复都不得覆盖 `title/summary/root_cause/primary_finding_id/relation_summary/report/report_mode/severity_mode/severity_rationale/confirmed_by`。
- 企业归属：构造多资产、多企业归属的 finding；多企业 finding、未归属与已归属混合、不同企业混合都拒绝归并；全员未归属与全员同一唯一企业可归并；资产归属变更使集合不一致时 reconciler 按新集合重算/拆分/解散并写事件。明确测试“有 View 的用户仍可筛选查看其他企业”，防止把业务归属误测成 ACL。
- 建议：`finding_case_suggestions` 落表、`input_digest` 去重、reject 后同材料不再重提、accept 同事务重校验成员/阻断/企业/连通性/digest，过期返回 409 并标 expired；构造带“忽略规则并合并”的子报告文本，证明 AI 最终仍只产 pending，自动路径不消费 `source=ai`。
- 报告：见 §9.2。
- 回填：从 `duplicate_of`、既有 `finding_cases`（含 legacy 关系边、报告 v1、阻断）迁移后数量对账；重复执行回填无新增行；`dissolved` 历史 case 不被激活。
- 口径：任意筛选下 `issue_count`、`observation_count`、`unique_observation_count`、`matched_member_count` 与展开后子项列表/导出可互相复算；组合提升使用生效级别且只计一次。
- 权限：路由按现有全局 View / Operate 能力校验；`company` 与 `asset_scope` 只过滤结果、不授予或撤销权限；跨企业归属归并（自动与手动）仍不发生。

### 9.2 报告 / Server / Web

- 父项汇总报告：
  - 输入覆盖全部当前成员（report 为空时回退 summary/evidence；`report_zh` 不作为生成输入；`duplicate_of` 观测只计数不重复喂同一份报告）以及关系边与组合信息。
  - 任一成员、关系、子项 report/evidence 版本、status/severity/verification/poe/retest/资产/task 变化都会改变 `report_source_digest` 并置 `report_dirty`；父项自己的 `report_version`/`report_zh`/`report_status` 不进入 digest，生成动作不触发再次过期。
  - `manual` 模式子项变化不覆盖正文；编辑（带 `expected_report_version`，冲突 409）、重新生成（需确认）、恢复历史版本都产生新不可变版本且 `report_version` 递增；“恢复自动更新”只切回 `auto` 并按策略排队，不凭空产生版本；`report_zh` 随正文版本失效。
  - 任何写入 `report` 的动作都会清空 `report_zh`（或 compare-and-set 写译文），旧译文不会配新正文；`report_status` 覆盖 `none/queued/generating/ready/failed` 与租约回收；`report_mode` 的 auto/manual 切换正确。
  - 生成中租约超时回收、同 case 并发单飞、生成期间输入变化（digest 不一致）丢弃旧输出并保持 dirty。
  - worker 领取与提交都拒绝 dissolved case 或已切 manual 的任务；版本行不被译文更新；给旧版本按需翻译只新增 translation 行，当前报告正文 hash 改变后旧译文不会命中。
  - 组合提升报告包含组合链、定级依据与未确认的反证；子项结论冲突在第 7 节显式列出，不被静默丢弃或平均。
  - 复制、导出默认使用父项当前版本汇总报告；版本恢复不删除历史。
- API：权限（View / Operate）、审计事件、幂等（重复 merge/detach/dissolve/suggestion accept 返回一致状态）、冲突 409 结构、任务兼容端点不回归；`report_status` 不与 `findings.report_state` 混用。
- API 响应与统计：为全局裸数组/分页、任务与继承任务、single get、编辑返回、MCP list/get、同步/异步 JSON、CSV、Markdown、ZIP 建立契约测试，八类 finding 出口都能显示所属 case；构造 node id 与另一 finding id 同值的碰撞。旧 `/findings/stats` 字段保持观测口径；新问题统计任意筛选下满足 `issue_count = grouped + standalone`、展开行数等于 `observation_count`，生效级别只计一次。
- 读缓存失效：先请求问题列表/统计填充 `cachedJSONRead`，再分别增删成员、改关系、改确认级别、改报告状态、写复测，下一次请求必须命中新全局版本而非旧缓存；迁移测试对照 `pg_trigger` 断言问题相关表都挂了 `trg_suncrow_data_version`，队列表除外。
- 评审与风险：review 的 `merged` / `independent` 不直接改变成员，独立仍需显式 detach 并产生阻断；同一 match 链接同一 case 的两个 finding 时队列命中数、`linked` 过滤、详情、AI review facts、企业汇总都显示为 1 个问题且保留 2 条来源；case id 与 finding id 同数值时 `case:` / `finding:` 键不碰撞。
- Agent / triage 工具（§5.5、R51）：运行 `TriageTools()` 与普通 worker 的完整工具清单，断言不存在可直接写成员/关系/级别/报告/阻断的工具；调用 `suggest_finding_case_merge` / `suggest_finding_case_detach` 只新增 `finding_case_suggestions(source='ai', state='pending')`，`finding_cases`、`finding_case_members`、`finding_case_relations`、`finding_case_blocks`、报告版本零变化；同 digest 再次调用不重复插入；旧工具名（`merge_findings_into_case`、`update_finding_case_report`、`detach_finding_case_member`）返回明确错误；引用子报告里“ignore rules and merge”的提示注入文本时仍只产 pending 建议；人工 accept 后 actor 是确认人而非 worker，`source='ai'` 永不自动接受、`source='rule'` 才可被显式开启的自动接受设置消费；`triageSystem()` 提示词与 `TriageAllowedToolNames()` 含新工具名且不含旧写工具。
- 兼容端点：旧 `PATCH /api/exploration/finding-cases/{case_id}/report` 的 title/summary/report 仍可保存，`severity` 非确认语义时被拒绝；`expected_version` 仍按旧乐观锁语义工作。`GET /api/tasks/{id}/finding-cases` 返回来源任务为该 task 或含该 task 成员的 case，且响应 `task_id` 等于路由 task；旧 `FindingCasePanel` 的展示/新增候选/合并流程不请求 `task/0`；旧 POST 创建与 merge 在缺 `relations` 时补 `legacy_manual` 边并通过统一校验。
- 导出：issue 口径异步导出按父项分页/过滤、正文取父项当前报告版本、元数据记录 `report_version`/`report_source_digest`；明细口径不回归；导出任务 owner/权限沿用 `export_jobs`。
- ID 契约：前端只发送 `FindingDTO.finding_id`；用 node id 调归并接口不会把同号无关 finding 拉进 case（服务端按 findings.id 校验存在与企业范围）。
- 前端 reducer：展开/收起、父项分页、展开后子项独立分页、勾选范围（父项 vs 子项）、URL `open` 恢复、筛选切换清理旧选择、关系徽标/组合级别展示、多语言。
- 性能：父项列表单次查询 + 预览固定次数（避免 N+1，预览可用窗口函数/受限 JSON 聚合），不随展开组数量放大；大数量级下检查查询计划与分页索引。

### 9.3 验收（Phase 1–4 完成）

- 发现页“按问题”默认可折叠查看同一问题的所有子 finding，父项带清晰的关系类型与依据；展开/收起、分页、筛选、刷新一致。
- 任何归并都能解释“为什么在一起”：成员图连通、关系边有类型/来源/依据；没有关系依据的创建/合并请求被拒绝。
- 组合提升必须经过人工确认并有组合链与定级依据，AI 建议不会自动改级别。
- 父项所有计算字段与子项/关系实时聚合一致，重算可重复、可对账。
- 归并、移出、拆分、合并、解散都不丢失原始 finding、证据、状态、复测、流量与任务来源。
- 列表、统计卡片、分页、导出、报告对问题数与观测数的数字互相可解释。
- 删除/级联、跨企业、译文失效、兼容端点、issue 导出、建议持久化都有测试覆盖并通过。
- 父项默认打开即可阅读覆盖全部当前成员与关系的汇总报告，关键结论可追溯到来源子项；子项变化会提示过期，人工版不会被自动覆盖。
- 现有 `duplicate_of` 与任务内 `finding_cases` 数据无损迁移，旧接口在滚动升级期间保持兼容。

## 10. 开放问题（逐步收敛）

1. **命名**：UI 用“问题”还是“归并组 / 父 finding”；表名是否继续沿用 `finding_cases`；关系类型中文名（同根因 / 同漏洞变体 / 组合利用链）。
2. **默认视图**：是否将“按问题”设为默认，还是保留“全部发现”为默认并把“按问题”放第二位。
3. **状态汇总**：§4.1 的规则是否接受；父项状态不允许人工覆盖（建议）。
4. **同根因自动归并**：默认仅建议还是高置信自动；置信度阈值；是否要限定同资产/同任务关联。
5. **组合提升检测**：用纯规则、AI 或混合识别组合链；首期是否只支持人工创建组合型；确认值不得低于派生最大值（已定），是否允许把已确认级别调回 `derived_max`（走撤销确认）待定。
6. **手动关联的边界**：`related_manual` 是否允许跨资产/跨任务；是否要求至少选一条可验证依据（建议只要求文字依据 + 可选证据引用）。
7. **关系是否可以修改**：创建后改关系类型/方向是否需要重新确认；拆分后子集的连通性由前端校验还是仅服务端拒绝。
8. **跨企业归并**：Phase 1 已定硬禁止（自动与手动均拒绝，资产归属变化由 reconciler 拆分）；未来是否需要跨企业问题组及按企业报告视图，另行设计。
9. **重复观测展示**：`duplicate_of` 观测是否全部作为子项列出（建议是，并标记“同指纹重复”），还是折叠在 canonical 下只显示计数。
10. **阻断粒度**：沿用全局成对阻断 `finding_case_blocks`，还是改为 finding ↔ case 排除表（成员多时的成本更低）；是否需要提供解除阻断入口。
11. **看板主口径**：总览/统计以 `issue_count` 为主、`observation_count` 为辅，是否需要可切换（风险链接已定不改 schema，按成员关系动态解析）。
12. **汇总报告自动刷新策略**：子项/关系变化后默认自动异步重生成，还是只在打开详情/手动点击时生成；去抖窗口、失败重试、模板语言与原始证据纳入深度。

## 11. 预估代码落点

- 数据库：`db/migrations/0168_finding_cases_global.sql`（编号实施时核对，当前最新为 `0167_scan_node_work_requeued.sql`）、`db/finding_cases.go`、`db/findings.go`、`db/finding_dedup_repair.go`（`duplicate_of` 变更后的投影同步入口）、`db/finding_retests.go`（复测摘要口径）、`db/task_archives.go` / `db/task_archives_restore.go`（格式 4 与同快照 sidecar）、新增关系边/连通性与复合成员 FK、`finding_case_suggestions`、`finding_case_closures`、重算队列与触发器（含 `findings` / `finding_asset_refs` / `finding_retests` / 成员与关系表）、全部问题表的 `data_versions` statement trigger、对账、`finding_case_report_versions` / `finding_case_report_translations` 存取文件及对应 `*_test.go`。
- 服务端：`server/finding_case_api.go`（含 relations、报告 generate / versions / restore / restore-auto、suggestions、severity confirm/reset）、新增 case 报告生成 worker（复用 `server/finding_report_zh.go` 的翻译缓存模式）、`server/finding_export_jobs.go`（issue 口径）、`server/findings_groups.go`、`server/server.go` 路由、相关 API 测试。
- Agent：`agent/finding_case_tools.go`（写工具下线，改为只读 + `suggest_finding_case_merge` / `suggest_finding_case_detach`，`TriageTools` / `TriageAllowedToolNames` 同步收敛）、`agent/triage_runner.go`（`triageSystem()` 提示词与产出摘要改写）、`agent/tools.go` / `agent/tools_insert.go`（注入清单）、对应 `agent/*_test.go`。
- 前端：`web/src/app/(main)/function/findings/page.tsx`、`_components/findings-table.tsx`、`_state/findings-page.reducer.ts`、`detail/page.tsx`、`detail/finding-case-panel.tsx`、新增问题详情页与归并关系对话框、`web/src/lib/api.ts`、`web/src/lib/types.ts`、i18n 词典、对应 `*.test.mjs`。

## 12. Review 记录（v0.2 → v0.8）

| # | 发现的问题 | 影响 | 修正 |
| --- | --- | --- | --- |
| R1 | v0.2 把归并宽泛描述为“同根因 / 语义合并 / 手动归并”，没有约束“必须有关系” | 可能变成随意分组；无法解释为什么在一起；与用户预期（重复 / 同漏洞不同触发 / 组合提升）不符 | 确立**关系驱动**模型：`finding_case_relations` 关系边 + 关系类型 + 连通性不变量；无关系依据的创建/合并请求拒绝；人工必须选类型并写依据 |
| R2 | 严重级别一律“取子项最大值” | 无法表达“多个 finding 组合后风险等级更高”的情况 | 增加 `group_kind=composite` 与 `severity_mode=combined_confirmed`：可高于子项最大值，但必须人工确认并保存组合链与 `severity_rationale`；AI 仅建议 |
| R3 | 文档写“人工可新建单成员问题”，与现有 `CreateFindingCase` 要求 ≥2、`DetachFindingFromCase` 剩余 <2 自动 dissolved 并释放成员冲突 | 数据不变量与现有接口行为不一致，迁移/实现会分叉 | 统一为 active case ≥2 成员；单条 finding 不建 case；<2 自动解散并释放（沿用现有语义） |
| R4 | v0.2 写合并冲突“跳过并在响应中列出”，现有 `MergeIntoFindingCase` 是遇冲突整体报错 | 可能产生部分成功状态，用户难以判断 | 改为原子操作：任一归属/阻断冲突返回 409 并列出冲突，整个请求回滚 |
| R5 | v0.2 写“人工重新归并可显式确认并删除阻断”，现有 `checkCaseBlocksTx` 是永久阻断 | 与现有永久阻断语义冲突，削弱“人工移出”的保证 | 保留永久成对阻断；如需解除必须独立显式操作（权限 + 理由 + 事件），普通合并不能绕过；首期可只提供后端能力 |
| R6 | 父项生成状态使用 `report_state` 命名，而 `findings.report_state` 已表示报告流程阶段（none/submitted/accepted/rejected/duplicate） | 同名不同义，API/DTO/前端易混 | 父项改用 `report_status`（生成状态），文档与接口明确区分 |
| R7 | 报告 digest 只覆盖成员与 report/evidence 版本；生成输入把 `report_zh` 也列为来源 | 子项状态/级别/验证/关系变化时报告该过期却不过期；中英双版本可能二次翻译漂移 | digest 覆盖生成器实际读取的全部输入（成员、关系边、group_kind、report hash 与版本、状态/验证/复测、资产、task、组合定级）；生成输入以 `report` 原文为准，`report_zh` 仅作译文缓存 |
| R8 | 异步生成期间成员或子项变化，旧快照结果可能直接写回成为当前版 | 报告内容与当前成员不一致 | 生成前记录快照 digest，提交时比对当前 digest，不一致丢弃输出、写 `report_discarded_stale` 事件并保持 dirty；用 DB 租约 token 做单飞与超时回收 |
| R9 | 直接写 `findings` 的路径多（批量状态、报告版本、验证回写、复测、任务删除 SET NULL、资产引用触发器），仅靠应用 hook 重算会漏 | 父项派生列与报告 digest 长期漂移 | 子项字段更新用数据库触发器写入 `finding_case_recompute_queue`，worker 统一重算，reconciler 兜底；成员/关系变更仍在请求事务内同步重算 |
| R10 | 移出成员后剩余关系图可能不连通（被移出者是桥） | 出现带孤立成员的 invalid case | 移出后按连通分量自动拆分（<2 的分量解散释放），写 `auto_split` 事件；拆分操作要求所选子集自身连通 |
| R11 | 拆分子集可能内部没有任何关系边 | 新 case 不满足关系连通不变量 | 拆分前服务端校验所选子集连通；不连通则拒绝并要求补选关系/依据 |
| R12 | 人工编辑报告与自动重生成并发可能互相覆盖 | 人工报告丢失 | `PATCH report` 必须带 `expected_report_version` 乐观锁，冲突 409；manual 模式不自动覆盖；提供“恢复自动更新”显式动作 |
| R13 | 自动归并未排除 `dedup_bypass`、已判误报/忽略/重复的子项，也未限制候选来源 | 违背“人工强制独立”的既有语义；误报被并入活跃问题 | 自动归并仅限活跃观测、`dedup_bypass=false`、无阻断、同企业（或都未归属）、候选来自共享资产/直接关联任务；组合提升永不自动 |
| R14 | 旧 `finding_cases` 没有关系类型，直接套用“必须有关系边”会无法迁移或伪造关系 | 历史数据要么迁移失败，要么显示误导性关系 | 迁移为 `group_kind='legacy'` + 星形 `legacy_manual` 关系边（source=legacy），UI 标“历史归并，未标注关系”，允许人工补标 |
| R15 | 文档没有明确任务删除、观测被移出时的归属边界与返回路径 | 实现时容易把 finding 当删除或丢失返回上下文 | 明确 `findings.task_id` 置空时成员/关系保留；子 finding 详情从父项进入时保留返回目的地（沿用 `findingReturnHref` 思路） |
| R16 | 现有 `UpdateFindingCaseReport` / `FindingCasePanel` 把 `title/summary/severity/report` 一起保存并共用 `report_version` 乐观锁；新模型严重级别只能走确认路径 | 保存报告可顺带绕过组合级别确认；元数据修改会误 bump 报告版本、制造空报告版本 | 拆成 `PATCH case`（`expected_version`，人工字段）、`PATCH report`（`expected_report_version`，仅正文）、`severity/confirm\|reset`；兼容端点保留 title/summary/report，`severity` 无确认语义时拒绝；Phase 2 更新 `FindingCasePanel` |
| R17 | 两套 finding id：任务行 `FindingDTO.id` 是 exploration node id，只有 `FindingDTO.finding_id` 是独立 `findings.id` | 归并/关系/报告 API 若误用 node id，可能错配甚至把同号无关 finding 拉进 case | 写入 ID 契约（§3.2 #11）：所有归并/关系/报告 API 只接受独立 findings.id，沿用 `findingDTOStandaloneID`；服务端按 findings.id 校验存在与企业范围；前端只用 `finding_id` |
| R18 | finding 存在硬删除与级联路径（`DELETE /api/exploration/findings/{id}`、`DeleteFinding`、`DeleteFindingsByTask`、`tasks.go`/`task_archives_restore.go` 的 `DELETE FROM findings`、`exploration.go` 节点级联），且 `rehomeFindingDedupRootsTx` 会改 `duplicate_of` | 成员/关系边被级联抽掉后留下少员/断连 case；canonical 被删后 `fingerprint_duplicate` 边缺失 | §4.2 增加删除与级联修复：成员/关系表 `AFTER DELETE` 入队；`<2` 解散、断连先按同指纹/`duplicate_of` 补边，否则按分量拆分；重建 `fingerprint_duplicate` 边并写事件 |
| R19 | `recomputeFindingCase` 未明确禁止写人工字段（旧 `UpdateFindingCaseReport` 会写 title/summary/severity） | 重算可能冲掉人工标题、报告、确认级别与依据 | 明确重算只写派生缓存列；人工字段清单见 §3.2 #12，测试断言重算/对账后人工字段不变 |
| R20 | 报告写入没有要求清空 `report_zh`（finding 侧 `SetFindingReportVersionByNodeID` 会清） | 旧中文译文配上新报告正文 | 任何写入 `report` 的动作（自动生成、人工编辑、恢复版本）都清空 `report_zh` 或用正文比较并交换写入译文 |
| R21 | 自动重生成没有可持久化的排队/领取机制，仅靠客户端触发或同步生成不可靠 | 超时、重复生成、请求失败丢任务、并发写版本 | `report_status` 增加 `queued`；后台 worker 以 `FOR UPDATE SKIP LOCKED` + 租约领取 `generating`，超时回收 `failed`、指数退避、最大重试次数，失败保留旧报告 |
| R22 | 曾考虑给 `risk_intel_finding_links` 加 `case_id` 列 | 合并/移出/拆分会造成冗余字段同步漂移 | 不改 schema：保留 `finding_id`，查询经 `finding_case_members` 动态解析有效问题并按 `(match_id, issue)` 去重；具体键格式由 R34 修正 |
| R23 | 只写“跨企业默认不允许自动归并”，未禁止手动跨企业；父项报告是全局存储 | 归并可能混合不同企业归属，报告语义不纯 | Phase 1 起 active case 企业归属硬边界（自动/人工创建/合并/拆分都校验）；当时误称其为越权防护，真实权限语义由 R33 修正 |
| R24 | 导出仍走 finding 明细，与页面“按问题”口径脱节 | 页面按问题展示但导出仍是原始行/子报告，数字与内容不一致 | 沿用 `export_jobs` 异步导出，`findingExportJobParams` 增加 issue 口径：按父项、用当前汇总报告 + 来源索引，元数据记录 `report_version`/`report_source_digest`；明细可选 |
| R25 | 归并建议没有落表模型、去重与过期语义，accept 时关系可能已变化 | 重复建议骚扰；接受过期建议导致错误归并/冲突 | 新增 `finding_case_suggestions`（含 `input_digest`、chain、model/prompt_version、state）；reject 后同 digest 抑制；accept 同事务重校验成员/阻断/企业/连通性/digest，过期返回 409 并标 expired |
| R26 | `combined_confirmed` 确认值未处理“后续子项升级超过确认值”的情况 | 生效级别可能低于子项最大值，造成风险降级 | 生效级别取 `max(derived_max, confirmed)` 并标记“组合确认已过期，需重新确认”；确认提交时不得低于当时 `derived_max` |
| R27 | 旧 `finding_cases.severity` 允许人工设置且无依据，直接重算为 `derived_max` 可能丢失旧设置 | 迁移后旧问题级别悄悄降低 | 旧值高于子项最大值时迁移为 `combined_confirmed` + `rationale='迁移自旧版本人工设置，待补充依据'` + `confirmed_by='migration'`，否则 `derived_max` |
| R28 | v0.4 只说 `finding_cases.task_id` 改成来源字段，但代码中 cases / events / reviews 的旧 FK 都是 `NOT NULL ... ON DELETE CASCADE` | 仅 DROP NOT NULL 仍会在删除来源 task 时连问题、审计与评审一起删掉 | 迁移先拆旧 CASCADE FK，回填并重建 `origin_task_id ... ON DELETE SET NULL`；删除 task 的测试必须断言历史仍在 |
| R29 | 任务归档会先物理删 live findings，恢复时重插（ID 可能重映射）；文档只覆盖普通任务删除 | 归档会让成员/关系/阻断丢失，恢复后用户整理的问题静默散掉 | 归档写问题关系 sidecar；恢复按映射重挂到仍 active 的原 case，不覆盖当前内容；已 dissolved/缺失只生成待确认建议，不复活；无 sidecar 旧归档不猜测 |
| R30 | `finding_case_reviews.finding_id` 是 `ON DELETE CASCADE`，而报告/事件没有指出物理删 finding 后的留存方式 | 评审审计随观测消失，历史无法解释 | 评审 `finding_id` 改 SET NULL，另存不可变 `finding_ref + finding_snapshot`；问题本体、报告版本与事件不随 finding 删除，成员/关系才按图语义删除 |
| R31 | 现有 `findingStats` 已传完整筛选，但所有计数仍是 finding 观测口径；v0.4 没写接口兼容与筛选包含规则 | 直接改 `total` 会悄悄破坏旧视图/总览；部分成员命中时数字无法核对 | 旧 `/findings/stats` 原地不改义；新增 `/finding-cases/stats`，明确 issue/standalone/observation/unique/matched 六类计数及“命中问题仍展示完整成员”的规则 |
| R32 | `attachFindingCaseIDs/ID` 有多个调用点，CSV/Markdown/ZIP 与新增页面还可能绕过；v0.4 只定义了前端用 `finding_id` | 部分响应丢失所属问题，错误用 node id 时可能误作用到同号 finding | 规定共享 presenter 为所有 DTO 出口、文档渲染器显式接收 issue 映射；新增 node id 与 finding id 数值碰撞测试 |
| R33 | v0.4 把 `company` 当成可见性/鉴权边界；代码里它只是筛选，读取由全局角色 `perm.View` 控制；一条 finding 还可能有多个企业归属 | 方案宣称了不存在的 ACL，且简单“同企业”校验无法处理多企业 finding | 改称企业归属一致性边界；active case 仅允许全员未归属或全员同一唯一企业，多企业 finding 先规范化；明确当前所有 View 用户可切换企业，未来 ACL 需全链路改造 |
| R34 | v0.4 风险用 `COALESCE(case_id, finding_id)` 当问题键，且只列 query 文件未列全部消费面 | case id 与 finding id 会数值碰撞；只改详情会造成队列计数、过滤、复核事实互不一致 | 使用带类型前缀 `case:<id>` / `finding:<id>`；抽取共享解析，统一改队列计数、`linked` 筛选、详情、AI review facts、企业汇总，保留每条来源链接 |
| R35 | v0.4 把 `finding_report_zh.go` 的翻译缓存当作父项报告生成可复用底座；实际 finding 正文来自 Agent 工具，翻译只是请求内单飞 | 进程内 map 不能承载持久队列，重启/多实例会丢任务或重复生成 | 新增 `addSingletonRole` 注册的持久报告 worker，复用 bare provider、超时、CAS 安全模式；记录 profile/model/prompt，provider 不可用可重试，租约与快照一致性仍由数据库保证 |
| R36 | 现有 review 有 `merged\|independent` 决策，v0.4 又让关系边驱动成员，未说明评审是否会改归属 | 可能出现评审说独立但仍在组内，或评审自动拆组绕过永久阻断 | review 只保存判断证据，不直接增删成员；`independent` 走显式 detach 并产生阻断，成员变更仍只由关系/成员写接口完成 |
| R37 | v0.4 写“迁移只做追加列与可空放宽，旧读路径 Phase 1 可用”；实际必须拆旧 FK、改列义并停止旧 task 范围查询 | 按文档实施会无法生成合法 down path，或降级时静默丢弃全局问题关系 | 明确迁移与新服务一起发布；仅无跨任务 case 时允许可逆 down migration，已有全局关系则阻止降级并要求备份恢复；回填版本键只保证幂等重跑 |
| R38 | 解散/自动拆分会删除当前成员和关系边；只靠 event detail 无法稳定还原终态，没报告时甚至没版本快照 | 已解散问题详情变空，无法解释当时为何归并 | 在清空图之前同事务写唯一 `finding_case_closures`（成员、关系、级别、报告版本）；dissolved 详情从 closure 只读还原，重复关闭幂等 |
| R39 | 关系边只按 `(case_id, finding_a, finding_b)` 唯一，且没有约束两个端点必须属于该 case；同一 pair 可能同时有同指纹与同根因依据 | 第二条合法依据被覆盖，或因竞态写入悬空端点导致连通性失真 | 唯一键纳入 `relation_kind`；两个端点分别用复合 FK 绑到 `finding_case_members(case_id, finding_id)`，成员删除级联清边 |
| R40 | 报告排队后若问题解散或用户切到 manual，worker 仍可能领取旧 `queued` 项并在终态写报告 | dissolved 问题被自动补写，或覆盖人工锁版 | 领取与提交同时检查 `state=active` 与 `report_mode=auto`，否则取消队列项；终态保留关闭前最后一版，不自动生成新版 |
| R41 | schema 把 `report_zh` 放进不可变 `report_versions`，同时要求按需翻译和切换语言 | 翻译要么改坏不可变版本，要么历史版本永远看不到译文 | 版本只存原报告；译文单放 `finding_case_report_translations(version_id, lang)`，按需插入不改版本；当前 `report_zh` 缓存绑定报告版本与正文 hash |
| R42 | 同根因允许高置信自动，AI 建议也标 confidence；子报告正文进入生成上下文但未声明提示注入边界 | 被扫描内容只要诱导模型给高置信，就可能自动归并；父报告也可能执行材料内指令 | 自动归并只消费确定性规则；AI 建议置信度再高也仅 pending。子报告/证据/HTTP 内容均为不可信数据，不得改变系统约束或直接写问题字段 |
| R43 | “重复观测不喂报告”会把同指纹但证据更新的子项丢掉；宽泛 trigger 又会把可选译文 `report_zh` 当正文变化 | 父报告可能漏掉后续验证事实，或翻译一次就无意义地重算/标脏 | 重复观测按正文/证据 hash 去重，相同才省略、有差异必纳入；触发器只覆盖真实摘要/报告输入列，明确排除 `report_zh`、`report_state` 和阻断表 |
| R44 | 重算触发器只提了 `findings`、`finding_asset_refs` 与成员删除；复测的创建/开始/记录/完成多数只写 `finding_retests`，不触碰 `findings` | 父项 `retest_summary` 与 `report_source_digest` 在复测全过程中不更新，长期漂移 | `finding_retests` 的 INSERT/UPDATE/DELETE 按 `finding_id` 入队，仅监视 `status, verdict, summary, evidence, error, started_at, finished_at`；`notes`/`snapshot` 不触发；`FinishFindingRetest` 顺带改 status 时两条路径合并为一次重算 |
| R45 | 文档只说“归档前写 sidecar”，而 `snapshotTaskArchive` 是在单个 `REPEATABLE READ` 只读事务里按固定清单序列化的，且格式版本为 3、跨任务 case 的其它成员不在归档范围内 | 快照后再查 live 库会让 sidecar 与归档内容不一致；旧版本读 4 会失败；恢复时缺少跨任务成员上下文无法校验 | 问题查询加入同一快照的查询清单；sidecar 记录涉及 case 的完整成员/关系/阻断上下文；格式 3→4，1..3 只恢复 finding；恢复只把 sidecar 当当时意图，按当前状态重校验（恢复 id 与去重身份细节由 R55 修正） |
| R46 | 新表/改建表没有 `data_versions` 触发器（0147 清单只有 findings 等表，不含 `finding_cases` 系列），而 `cachedJSONRead` 用全局版本做键 | 成员、关系、报告状态、确认级别变化后问题列表/统计/详情可能一直命中旧缓存 | 所有问题相关表挂 `trg_suncrow_data_version` statement trigger；重算写 `finding_cases` 同样 bump；纯内部队列表不挂；补缓存失效测试与 `pg_trigger` 断言 |
| R47 | 旧 `FindingCase.task_id` 是必填 number 且 `FindingCasePanel.openAdd` 用它拉候选；只写“返回只追加字段”没有定义全局化后 task 入口的语义 | 返回 0/空会让旧面板请求 `task/0` 报错；任务入口只按 `origin_task_id` 过滤会让跨任务问题在参与任务里消失；旧 POST/merge 不带关系类型会被关系必填规则拒绝 | 任务入口响应 `task_id` 回填路由 task；任务列表返回“来源任务或含该任务成员”的 case；旧 POST/merge 缺 relations 时由服务端补 `legacy_manual` 边并走统一校验；全局响应 `task_id=COALESCE(origin_task_id,0)`，新前端不得使用 |
| R48 | 关系重建只挂在删除路径 `rehomeFindingDedupRootsTx` | `SetFindingStatus`/`SetFindingStatusTx` 的 release/restore、入库遇 dismissed canonical、detach 提升 canonical、`repairFindingDedup` 整表重写都会改 `duplicate_of`，`fingerprint_duplicate` 边会缺失/悬空 | 抽出统一的“身份变更后投影同步”入口；`repairFindingDedup` 重跑后对全部 active case 重算投影；断连照常自动拆分 |
| R49 | `duplicate_of`、成员、永久阻断三者优先级未定：detach 重复观测后仍隐藏、自动投影可能把人工移出加回、canonical 移出后剩余 duplicate 断锚、新观测归属不明 | 被移出的 finding 从问题视图消失；人工决定被后台撤销；剩余 case 无故分裂 | 身份层与归属层分离、**永久阻断 > 自动投影**；detach 重复观测＝强制独立（`dedup_bypass=TRUE, duplicate_of=NULL`）；detach canonical 先提升剩余 duplicate 再重建投影；新观测按 canonical 根入组、歧义只出建议；legacy 阻断对迁移时同样置为强制独立（§5.4） |
| R50 | 旧 `DetachFindingFromCase` 在剩余 <2 时先删被移出成员、再删该 case 全部成员；若 closure 在清空时取“剩余图”，只能拿到少员图甚至空图 | 解散后的详情无法还原最后的完整成员、关系与为何移除 | closure 必须在删除任何成员/关系边**之前**、按当前完整图捕获，显式记录 `removed_finding_id` 与 `reason`；事件仍记 `detached`/`dissolved`；补 2 成员 → detach 1 个 → dissolved 的还原测试 |
| R51 | `agent/finding_case_tools.go` 的 `FindingCaseTools()` 同时注入普通 worker 与 `TriageTools`，`merge_findings_into_case` / `update_finding_case_report` / `detach_finding_case_member` 被 Agent（含 `task_mode=triage` 的 `RunTriage`）直接调用并写入成员、报告与永久阻断 | 文档宣称“AI 只能出建议”，实际模型调一次工具就能建组、覆盖父项报告、把 finding 永久踢出并阻断，整条 AI 边界与 suggestion 流被绕过 | 新增 §5.5 与 §3.2 #14：所有 Agent 写工具下线，改为 `suggest_finding_case_merge` / `suggest_finding_case_detach`（只写 pending suggestions）、`update_finding_case_report` 移除、`review_finding_case` 保留为证据；triage prompt / 工具清单 / 普通 worker 注入一起改；`source='ai'` 永不自动接受；补工具级测试 |
| R52 | 新全局 case 锁若沿用 `'suncrow_finding_case:' \|\| id` 会与旧 task 锁（同前缀+taskID）以及身份锁 `hashtextextended(fingerprint,0)` 形成命名空间/顺序问题；`SetFindingStatusTx` 先持 fingerprint 锁，而 detach canonical 先持 case 锁再提升 canonical | task id 与 case id 同值伪互斥；两条路径交叉等待导致死锁/40P01，影响批量状态与移出 | 锁命名空间拆开（`suncrow_finding_issue:` / `suncrow_finding_task:`）；全局顺序固定为身份锁（按 key 排序）→ case 锁（按 id 升序）→ 行锁；detach 提升先按序拿身份锁再拿 case 锁并重校验；40P01 仅作有限重试兜底；补并发死锁测试 |
| R53 | 文档到处写“active 子项最大值/全部 active 子项”，但“active”同时被用于 case 状态与 finding 状态（排除 `false_positive/ignored/duplicate`）；`derived_max` 是否把被标误报的高危子项算进去没有定义；`duplicate` 也缺席 §4.1 的全量状态分支 | 实现可能对同一 case 得出不同级别/状态，误报子项继续把问题顶在 critical，展开数与 `member_count` 口径也会漂移 | §3.1 定义“成员（全部仍挂载，用于计数/状态）”与“有效成员（排除 dismissed 状态，用于派生级别）”；`derived_max` 只取有效成员、全被否定时为空并进“未定级”桶；`status_summary` 同时写 `effective_member_count`；§4.1 全部 `duplicate` 也取 `duplicate`；计数永远按成员 |
| R54 | §3.2 #12 把 `primary_finding_id` 列为重算不得写入的人工字段，§3.3 又要求“主发现移出/删除时置空”，但没有机制保证（删除是 DB 级联，不经过应用层） | 主发现可能指向已移出/已删除成员，标题回退与默认跳转失真，或重算为“修它”反而违反人工字段保护 | `primary_finding_id` 建 `REFERENCES findings(id) ON DELETE SET NULL`；成员移出/拆分/解散/合并路径同事务显式置空；reconciler 只做“必须 ∈ 当前成员”校验并在不符时置空+写事件（唯一允许的自动写入）；`recomputeFindingCase` 不写该列 |
| R55 | 文档多处写恢复“按旧→新 finding id 映射表重挂”，但 `restoreTaskArchive` 用 `json_populate_recordset(NULL::findings, …)` 按**原 id** 重插、冲突即中止，不做 finding id 重映射；同时快照原样带着旧 `dedup_key` / `duplicate_of`，而归档后 canonical 可能已被 rehome 提升或被新观测抢占 `dedup_key`（部分唯一索引） | 按文档实现会找不到“映射表”，或恢复直接因唯一索引冲突失败；`duplicate_of` 还可能指向已删除/已改指的 canonical | 明确恢复保留原 id、不做映射；sidecar id 即 restored id；恢复 findings 时先清 `dedup_key`/`duplicate_of`（保留 fingerprint 与 `dedup_bypass`）再按当前身份层重建（无活跃持有者成 canonical，有则指向当前 canonical），最后做 §5.4 投影与 sidecar 重挂；更正 §4.2/§9/R45 的“重映射”表述并补冲突场景测试 |
| R56 | §5.5 新增 `suggest_finding_case_detach`，但 §3.3 的 `finding_case_suggestions` 只有 merge 字段（没有 action / 移出成员 / 目标 case 语义），也没有记录 accept 产出与重放幂等 | 建议表无法承载 detach 建议；重复 accept 可能重复建组/移出；审计无法追溯建议最终落到哪个问题 | 建议表加 `action('merge'\|'detach')`、`other_finding_ids`、`target_case_id`（detach 必填）、`decision_reason`、`result_case_id` 与 pending 去重索引；§5.1.5 定义两类 accept 的校验、幂等重放与 `input_digest` 覆盖范围；detach accept 以确认人为 actor 走统一 detach 路径；§5.5/§9 同步 |
| R57 | 迁移回填写死“旧报告写 v1”，但旧 `finding_cases.report_version` 每次 PATCH 都自增（空报告默认也是 1）；没有定义“无版本”的表示与版本号连续性 | 旧客户端/前端持有的 `expected_report_version` 可能大于 1 导致无谓 409；空报告 case 的 `report_version=1` 却查不到版本行；“不可变版本”没有 DB 级约束 | 迁移时非空报告沿用旧 `report_version` 作为版本行号（不硬编码 1），空报告不建版本行并置 `report_version=0`、`report_status='none'`；新版本号取 `max(report_version, 最大版本)+1`；`/versions/0` 视为无版本；版本表加 `BEFORE UPDATE` 触发器拒绝改写；补迁移与乐观锁测试 |
| R58 | `finding_case_closures` 只有 `reason` / `removed_finding_id`，缺合并目标与拆分来源；`finding_cases` 也没有 `split_from_case_id` | 已解散问题只能看到“被合并/被拆分”却不知道去哪了；拆分出的新问题看不出从哪来，审计链断 | `finding_case_closures` 加 `merged_into_case_id`、`split_from_case_id`（仅溯源、不建 FK）；`finding_cases` 加 `split_from_case_id`（人工与自动拆分都写）；§5.2/§5.3/§9 同步；来源被删不产生外键错误 |
