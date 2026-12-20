# 发现页 Review 与优化方案：单一口径 · 资产一致 · 规模可用

> 状态：已落地（查询、计数与资产树已收口到 `finding_asset_refs` 统一事实；与风险日历共享同一公司口径。实现见 `risk-asset-company-review-and-optimization.zh-CN.md` 的 A1 / B2）。
> 日期：2026-12-19。
> 基线：`main` / `2b654afb`（`docs(assets): add asset and company optimization design`）。
> 范围：`/function/findings` 页面及其列表、分组、统计、资产树、导出、筛选状态和刷新链路。
> 关联文档：[`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md)、[`asset-company-optimization-design.zh-CN.md`](asset-company-optimization-design.zh-CN.md)、[`pentest-graph-evolution.zh-CN.md`](pentest-graph-evolution.zh-CN.md)。

## 0. 结论速览

发现页目前的功能已经比较完整，主要问题不是缺少按钮或样式，而是**同一份 finding 存在多套数据入口和计数语义**：

- 列表徽标读取新的 `finding_asset_refs`，资产树和资产范围筛选却仍读取旧的 `findings.asset_ids` 与 `assets`。
- 显示重复项时，列表、分组、资产树和导出会包含重复观测，统计接口仍固定按去重后的 finding 计数。
- 统计接口只接受 `company`，不接受页面其余筛选，所以卡片数字和当前列表经常不是同一批数据。
- 筛选变化只清理部分缓存，选择、报告缓存和部分总数仍可能来自上一个筛选；批量修改后又只刷新 flat 列表。
- 页面同时存在 3 秒复测轮询、5 秒视图轮询和 5 秒统计轮询；分组展开越多，每次轮询请求越多。
- 列表响应携带完整 `evidence`，搜索直接扫描 evidence/report/report_zh，统计和列表又分别扫描相同数据。

建议顺序固定为：**P0 修正数据范围和计数口径 → P1 降低查询与刷新成本 → P2 收敛交互和工程结构**。先统一查询模型，再做缓存和实时刷新；否则性能优化只会更快、更稳定地展示错误结果。

| 编号 | 优先级 | 问题 | 直接影响 |
| --- | --- | --- | --- |
| F1 | P0 | 资产树、资产筛选与 `asset_refs` 模型脱节 | 有徽标但树中找不到、节点数量与列表不一致 |
| F2 | P0 | 重复项、列表、统计、分组、导出计数口径混用 | 页面同时出现多个互相矛盾的总数 |
| F3 | P0 | 统计卡不随搜索和其他筛选变化 | 卡片的“当前结果”与列表不对应 |
| F4 | P0 | 筛选、选择、缓存和批量操作状态不一致 | 隐藏选择仍可被操作、分组数字短暂回退、修改后视图不更新 |
| F5 | P1 | 多组定时轮询和分组请求扇出 | 空闲时也持续请求，展开组越多负载越高 |
| F6 | P1 | 列表查询过重、搜索无可用的 listing 索引 | 响应大、搜索和统计随数据量恶化 |
| F7 | P1 | 选中资产节点后，列表请求会为解析 scope 全量重建资产树 | 翻页和切换资产范围成本随全库 finding、资产数增长 |
| F8 | P1 | 导出同步加载全部完整报告 | 大量导出占内存，任务失败后难以续传或核对 |
| F9 | P2 | 表格交互过密、整行 button 语义和键盘冲突 | 操作噪音大，键盘和屏幕阅读器体验不稳定 |
| F10 | P2 | 单页承载查询、刷新、视图、弹窗和导出全部逻辑 | 状态边界不清，修改容易引入跨视图回归 |

## 1. Review 范围与已确认的基础

### 1.1 本次核对的文件

- 页面与状态：
  - `web/src/app/(main)/function/findings/page.tsx`
  - `web/src/app/(main)/function/findings/_state/findings-page.reducer.ts`
  - `web/src/app/(main)/function/findings/_state/findings-page.reducer.test.mjs`
- 页面组件：
  - `web/src/app/(main)/function/findings/_components/findings-table.tsx`
  - `web/src/app/(main)/function/findings/_components/asset-tree.tsx`
- 接口与查询：
  - `server/server.go` 中 findings、stats、bulk、export 路由
  - `server/findings_groups.go`
  - `db/findings.go`
  - `db/finding_assets.go`
  - `db/asset_ref_links.go`
  - `db/schema.sql`、`db/migrations/0109_asset_resource_planes.sql`、`db/migrations/0112_asset_resource_plane_sync.sql`、`db/migrations/0131_chat_mentions.sql`

### 1.2 已具备、应直接复用的基础

- 列表、分组、资产树和导出已经有共享的 `findingFilterFromQuery` 参数入口，问题主要在统计接口没有接入完整筛选，而不是从零设计筛选 DSL。
- `finding_asset_refs` 已是跨 `external / intranet / cloud` 的统一引用表；迁移 `0112` 还会把旧 `findings.asset_ids` 映射为 `source_kind='external_compat'`，并维护同步。**目标是让页面统一读取这套模型，不再新增第三套资产关系表。**
- 默认列表已按 `duplicate_of IS NULL` 隐藏重复观测，重复关系只挂在 canonical finding 上；需要优化的是展示和统计契约，不是重做去重算法。
- 行内完整报告已经按需请求，进行中的复测也通过一个批量接口刷新，不需要每行单独查询复测历史。
- 页面已有 reducer 单测，适合继续扩展为查询键、失效、选择和跨视图刷新测试。

## 2. 当前问题 Review

### F1（P0）资产树、资产范围和公司筛选仍停留在旧资产模型

**现状**

- `db/finding_assets.go:163` 的 `buildFindingAssetTree` 只读取 `findings.asset_ids`，再按旧 `assets` 表拼树。
- `db/findings.go:701` 的 `where()` 也只用 `f.asset_ids @> ANY(...)` 判断资产范围。
- `db/finding_assets.go:753` 的 `resolveCompany` 只从 `assets.company_id` 收集公司资产。
- 新资产关系由 `db/asset_ref_links.go:163` 写入 `finding_asset_refs`，列表在 `hydrateFindingRefs` 中把它补成 `asset_refs` 徽标。

**根因**

资产写入已经升级为统一资源模型，但发现页的读取路径没有一起迁移。旧外网资产虽然在 `0112` 中同步成了 `finding_asset_refs` 的 `external_compat`，页面的大部分范围逻辑仍在读旧字段。

**影响**

- 列表显示内网、云资产徽标，但资产树中可能没有该资产，点击节点也筛不出对应 finding。
- 公司切换使用 `assets.company_id`，与新 `asset_owner_scopes` 的归属可能不同。
- 树节点计数和列表实际行数对不上。
- `applyAssetScope` 为取得子树 ID，会走完整树构建，进一步放大 F7。

**建议**

1. 以 `finding_asset_refs -> asset_refs -> asset_owner_scopes` 作为发现页唯一的资产读取关系。`findings.asset_ids` 只保留写兼容和外部旧客户端兼容。
2. 建立单一 `resolveFindingAssetScope`：
   - 根据资产节点的稳定 key 解析该节点及子孙引用的 `asset_ref_id`，列表用 `EXISTS` 连接 `finding_asset_refs`。
   - 资产拓扑由 plane adapter 提供：外网可从旧资产层级映射到 `asset_ref.local_id`，内网和云使用各自的真实层级；没有层级的平面按平面、类型分组，不能伪造父子关系。
   - 公司归属统一读取 `asset_refs.owner_scope_id -> asset_owner_scopes.company_id`。
3. 明确公司规则并固定下来：finding 有资产引用时，按引用资产的归属判断；没有任何资产引用时，才允许回落 `task_scope` 的公司范围。未归属资产是否继承任务公司范围必须单独确认，不能在一个接口里继承、另一个接口里不继承。
4. 同一 finding 挂多个资产时：
   - 全局总数按 finding 去重。
   - 节点 `self` 只统计直接挂在节点上的 finding。
   - 父节点 `total` 对子树内 finding 去重，不能把子节点数字直接相加。
   - 列表使用 `EXISTS`，避免同一 finding 因为命中多个引用而重复返回。
5. 切换前先跑一次对账：所有旧 `asset_ids` 都应在 `finding_asset_refs` 中有对应 `external_compat`，并且新旧树、公司范围、列表范围结果一致。确认缺口和索引成本后再移除旧读取分支。

**验收**

- 外网、内网、云资产都能进入树、资产筛选、公司筛选和统计。
- 新资产引用出现后，列表徽标、树节点、节点计数和点击后的结果一致。
- 多资产 finding 不会在父节点或列表中重复计数。
- 公司范围和资产范围同时生效时取交集，且不会漏掉通过另一资产同时属于该公司的 finding。
- 切换后不再存在任何以 `findings.asset_ids` 或 `assets.company_id` 作为发现页范围真相的读取路径。

### F2（P0）重复项与各视图总数缺少统一命名和语义

**现状**

- `include_duplicates=1` 时，`ListFindingsPage`、`ListFindingGroups`、资产树和 filtered 导出都会包含重复观测。
- `db/findings.go:1166` 的统计始终使用 `IncludeDuplicates=false`，即使页面已打开“显示重复项”。
- 分组接口同时返回 `total`（任务组数）和 `finding_total`（finding 行数）；页面还同时使用 `flat.total`、`grouped.findingTotal` 和 `stats.total`。

**影响**

用户看到一个“总数”时，无法判断它指 canonical finding、包含重复观测的列表行，还是任务组。切换显示重复项后，列表和分页变化，统计卡不变，容易被理解为漏数或缓存错误。

**建议**

服务端固定输出并命名以下指标：

| 字段 | 定义 | 使用位置 |
| --- | --- | --- |
| `canonical_count` | 同一筛选和范围下，`duplicate_of IS NULL` 的 finding 数 | 默认统计、风险总数 |
| `duplicate_count` | 同一筛选和范围下，`duplicate_of IS NOT NULL` 的重复观测数 | “显示重复项”开关和提示 |
| `result_count` | `canonical_count` 加上按当前 `include_duplicates` 设置纳入的 `duplicate_count` | 列表分页、批量结果说明、filtered 导出 |
| `group_count` | 当前筛选命中的任务分组数 | 分组分页 |

以上三个 finding 计数必须使用同一筛选、同一资产范围和同一数据版本；筛选先作用于行，再按 `duplicate_of` 分类，不能把命中筛选的重复观测重新映射到未命中该筛选的 canonical 上。统计接口必须接受同一个 `FindingFilter`，包含 `include_duplicates`。卡片若展示 `canonical_count`，同时展示同范围内的 `duplicate_count`，不要只给一个没有口径的 `total`。所有导出和分页使用 `result_count`，并在导出文件元数据中记录口径。

**验收**

- 同一筛选下，`include_duplicates=0` 时列表总数等于 `canonical_count`。
- `include_duplicates=1` 时列表总数等于 `canonical_count + duplicate_count`，统计接口给出相同组成和 `data_version`。
- 分组数、分组内 finding 数、列表总数和导出条数不再混用同一个无说明字段。
- 相关响应不再依赖前端从当前页累加来猜总数。

### F3（P0）统计卡不是当前筛选结果的一部分

**现状**

`server/server.go:3243` 的 `findingStats` 只读取 `company`，随后调用 `FindingStatsForCompany`。页面上所有搜索、严重级别、状态、报告阶段、验证状态、漏洞类型、任务、资产范围和重复项条件都没有传给统计接口。

**影响**

- 搜索一个不存在的关键词时，列表为空，顶部仍是公司全量数字。
- 选择资产节点后，统计仍按整个公司计算。
- 当前筛选下批量修改后，列表和卡片可能暂时描述不同数据集合。
- 打开重复项后，列表包含重复观测，卡片固定排除，直接形成矛盾。

**建议**

- 统计接口使用与列表完全相同的 `FindingFilter`，忽略分页和排序；`asset_scope` 仍要参与，因为选择资产节点后卡片描述的就是该节点范围。
- 推荐把统计主口径定义为“当前结果”。若产品仍需要公司全局概况，应单独提供 `scope=global` 的来源和标题，不能拿一个接口在不同条件下隐式切换语义。
- 可由服务端返回 `facets`（严重级别、状态、漏洞类型、任务选项）和 `summary`。筛选项列表也要说明是基于全局可选项还是当前结果，避免选中一个条件后其他选项突然消失。

**验收**

- 任意筛选、公司、资产范围和重复项组合下，未分页的当前结果数能与列表分页总数对应。
- 清空筛选后卡片恢复全量口径；筛选变化时旧卡片立即标记失效或显示加载态。
- 卡片点击切换对应筛选后，标题、筛选标签和列表结果表达同一范围。

### F4（P0）筛选后的选择、报告缓存和派生总数没有统一下线

**现状**

- `findings-page.reducer.ts:311` 的 `filterFingerprintChanged` 会清空 flat、group findings、资产树、展开行和分页，但没有清理 `selection`、`reports`，也没有清理 `grouped.groupTotal`、`grouped.findingTotal`、`stats`。
- 跨页保留选择是刻意设计，但筛选变化后没有告诉用户哪些已选项已经不可见。
- `page.tsx` 的批量状态和批量报告阶段在成功后只调用 `loadFlat()`；grouped 视图下任务组头和已展开组仍显示旧值，直到下一次轮询。
- 请求通常用递增 ref 丢弃旧响应，没有 `AbortController`，筛选快速变化时网络请求仍然全部执行。
- 统计请求失败时保留旧快照，界面没有“上次成功结果已过期”的标识。

**影响**

批量操作可以作用到当前屏幕看不到的 finding；用户以为修改了当前结果，实际可能还改了隐藏选择。分组总数短暂显示上一个筛选的数字，容易误判为加载完成。

**建议**

1. 把筛选、公司、资产范围、排序、重复项和分页组成规范化的 `queryKey`。每个 flat、group header、group items、tree、stats 缓存都记录自己的 key，不允许继续用无 owner 的全局字段保存派生总数。
2. 选择状态明确采用一种策略：
   - **推荐默认**：公司、资产范围或筛选变化时清空选择，并在栏上说明。
   - 若必须保留跨筛选选择，保存 `selectedIds` 与来源 `queryKey`，显示“已选 N 项，其中 M 项不在当前结果中”，批量操作前要求用户确认隐藏项。不能静默保留。
3. 新增统一 `findingsMutated` 协调逻辑。单个或批量修改成功后：
   - 使所有包含受影响 finding 的查询失效；
   - 立即刷新当前视图、当前任务组头、所有已展开且受影响的组、统计卡和必要的资产树；
   - 不再以 `loadFlat()` 充当全部视图的刷新。
4. 乐观更新必须记录回滚所需值，并绑定提交时的 `queryKey`；请求返回时若 query 已变化，只回写对应缓存，不能修改当前界面行。
5. 报告缓存至少绑定 `finding_id + evidence_version + report_evidence_version + report_state`。编辑、复测完成、报告生成/翻译和删除后按版本失效。报告请求失败提供行内重试，不能因为已有空对象或旧文本就永远不再请求。
6. 每次请求使用 `AbortController`；服务端响应携带数据版本，前端只接收当前 key 和当前版本的结果。后台刷新失败时保留旧数据可以接受，但必须显示“更新于 HH:mm，刷新失败”，不能让旧快照看起来像最新结果。

**验收**

- 筛选切换后，旧总数、旧树、旧统计和旧分页结果不会在新界面闪现。
- 选择只作用于明确展示给用户的对象；隐藏选择有数量提示并需明确确认。
- 任一分组视图执行行内或批量修改后，组头、展开组、统计和树无需等待轮询即可反映修改。
- 快速连续切换筛选时，最后到达的旧请求不能覆盖新状态，且尽量取消在途请求。

### F5（P1）轮询不是事件驱动，分组展开形成请求扇出

**现状**

- `page.tsx:174` 每 3 秒轮询全部 active retests，定时器不受页面可见性控制。
- `page.tsx:621` 在 flat 视图每 5 秒刷新当前页；grouped 视图每次刷新任务组头，并逐个刷新所有已展开组。
- `page.tsx:654` 再单独每 5 秒请求统计；统计只依赖 `company`，其他筛选变化时由各 mutation 手动补刷新。
- 一次页面变化可能同时触发列表、多个组、树、统计和复测请求，缺少统一合并。

**影响**

空闲页面仍有持续请求；用户展开 10 个任务组时，每 5 秒至少增加 10 个组内列表请求。多个定时器并发时，同一 fetch 的末尾可能重叠，旧响应又靠 ref 丢弃，造成浪费。

**建议**

- 服务端提供统一的 findings 数据版本或变更事件。事件只需告知受影响的实体/范围，不必把完整 finding 推给前端。若现有活动事件通道能承载，就复用；否则先提供轻量的版本端点，SSE 作为增量升级项。
- 前端只维护一个刷新协调器：
  - 按 `queryKey` 去重，同 key 只允许一个在途请求；
  - 新版本到来时标记 dirty，当前请求结束后最多再拉一次；
  - 200～500ms 合并短时间内的连续变更事件；
  - 只刷新仍可见、仍活跃的查询。
- 页面隐藏时暂停普通轮询和复测轮询；重新获得可见性或焦点时比较一次版本。页面可见时的低频兜底轮询保留，用于事件通道断开或服务端无事件能力的环境。
- 展开组的刷新由事件精确失效，不再在每个固定周期主动遍历 `expandedGroups`。若一批组同时受影响，后续可提供批量 group-items 查询进一步降低往返数。
- 把复测完成事件并入统一失效逻辑，避免复测结束同时触发一轮复测状态、一轮列表和一轮统计。

**验收**

- 空闲且无数据变化时，除低频兜底外没有持续增长的业务请求。
- 展开 1 个组和展开 10 个组，空闲请求数不随展开数线性增长。
- 后台标签页不轮询，返回后立即对齐到最新版本。
- 一次状态修改只导致相关查询刷新，不出现所有展开组无条件重拉。

### F6（P1）列表响应、搜索和统计都在做超出当前界面的工作

**现状**

- `db/findings.go:591` 的 `findingSelectCols` 包含完整 `evidence`，每行还执行一个 `finding_traffic_bindings` 相关子查询。
- 折叠行只需要标题、摘要、状态、资产徽标等摘要；完整 evidence 只有展开行才显示。
- `db/findings.go:794` 先执行 `COUNT(*)`，再执行分页查询，是两条独立语句。
- `db/findings.go:773` 对 `name / vulnclass / summary / evidence / report / report_zh` 做六个 `ILIKE`，无法利用当前索引。
- `db/schema.sql:1287` 附近有 task、time、status、report_state、asset_ids、dedup 等索引，但没有与默认去重、严重级别、验证状态和常用排序匹配的组合索引。
- 统计一次请求内部会查 severity/status 聚合、distinct vulnclass、task 选项，并在全局视图额外合并归档任务统计；分组视图也会执行聚合计数和分页两次查询。
- `0131` 已安装 `pg_trgm` 并有 `resource_search_documents`，其中 finding 文档目前主要覆盖 label、severity、status、summary 等字段，不等同于当前 `ILIKE` 覆盖 evidence/full report 的语义。

**影响**

列表越大、evidence/report 越长，主线程 JSON 解析和网络传输越重。搜索直接扫描大文本列。多个页面刷新同时请求统计和分组时，数据库重复扫描相同 finding 集合。

**建议**

1. 拆分列表摘要 DTO 和详情 DTO：
   - 列表只返回 id、title/class、severity、summary、status、report_state、verification、时间、任务摘要、资产引用摘要、`has_report`、`evidence_count`、`traffic_count`、`duplicate_of` 等。
   - 完整 `evidence`、完整报告、草稿和翻译在展开或进入详情页时按 id 请求，并带版本号。
2. 页面查询先取得当页 finding ID 和摘要，再用一次批量查询补充 traffic 数、finding case、资产引用等元数据；不再为每一行执行相关计数子查询。
3. 搜索先做产品定义：
   - 若只搜索名称、漏洞类型、摘要和任务，可评估复用或扩展 `resource_search_documents` 的 `pg_trgm` 索引。
   - 若必须搜索 evidence 和完整报告，建立独立的、明确包含哪些字段的 finding 搜索文档，在写入时维护；不能继续在列表请求里对三个大文本列实时 `ILIKE`。
   - evidence/report 可能包含敏感数据，进入搜索索引前需要确认权限、脱敏、保留期和索引体积。
4. 列表使用一条语句获得页数据和窗口总数，或将总数按 `queryKey + data_version` 缓存；`COUNT(*)` 仍是扫描成本，缓存必须绑定精确失效条件。
5. 索引按真实 SQL 计划和数据分布建立，优先考虑：
   - 默认 canonical 查询的 `duplicate_of IS NULL` 部分条件；
   - `(status, severity, created_at DESC, id DESC)`、`(report_state, created_at DESC, id DESC)` 等常用组合；
   - `(verification_status, created_at DESC, id DESC)` 和任务加筛选的组合；
   - 资产筛选使用 `finding_asset_refs` 上以 `asset_ref_id` 开头的索引，并确认 count 查询可走覆盖或位图扫描。
   不预先堆叠所有组合，每个索引都要用有代表性的数据量和查询计划验收。
6. 统计、vulnclass/task 选项和资产树计数按统一 `queryKey + data_version` 缓存。状态、报告阶段、删除、复测、重复关系、资产生成或归属变化都要触发对应版本变化。
7. 深翻页若成为实际瓶颈，页码模式可保留在合理深度，更深结果改用 cursor；排序必须增加稳定的 `id` 作为并列项兜底。

**验收**

- 默认列表响应不含完整 evidence、完整 report 或报告译文。
- 当页元数据通过固定数量的批量查询完成，不随行数增加查询次数。
- 常用搜索和筛选在基准数据上走预期索引，不再对 evidence/report 做逐行 ILIKE。
- 相同 `queryKey` 和版本下，重复打开视图或收到重复事件不会重复执行全量聚合。

### F7（P1）资产 scope 解析在列表请求中全量重建资产树

**现状**

`db/finding_assets.go:672` 的 `applyAssetScope` 为确定选中节点的子树，调用 `buildFindingAssetTree(f, 0)`；`maxNodes=0` 会禁用截断。树构建会扫描全部命中 finding，把资产行读入内存，再逐 finding 走父链计算计数。

**影响**

每翻一页都可能重新扫描并组装整棵树。资产越多、命中 finding 越多，切页和筛选成本越高；该成本还发生在服务端解析列表 scope 的内部步骤中，用户从 URL 看不出来。

**建议**

- 列表筛选只解析当前资产节点及子树对应的 `asset_ref_id` 集合，使用分层结构或闭包表/递归查询的有限子树，不构建无关节点，更不计算整树统计。
- 资产拓扑与“当前筛选下每个节点的计数”分离：
  - 拓扑来自资产平面，按分支懒加载或缓存；
  - 计数按最近一次可用快照提供，绑定公司、过滤条件与数据版本；
  - 用户展开分支时再请求子节点计数。
- 节点 key 必须包含 plane 和稳定引用身份，不能因为资产改名、归属迁移或 legacy `local_id` 变化让已保存的 `asset_scope` 指向另一个对象。若现有 key 不稳定，需要在 API 层增加兼容映射。
- 树接口只返回上层必要摘要和 `has_children / total`，不一次返回全部节点。当前 `truncated` 只能说明被截断，不能替代真正的懒加载。

**验收**

- 列表翻页和组内翻页不构建资产树。
- 点击一个节点只解析该节点子树，查询成本不随无关资产分支增长。
- 切换公司或筛选时可复用拓扑，仅重算或读取该筛选的计数快照。
- 资产改名后节点深链仍能打开同一资产。

### F8（P1）导出同步读取全部完整 finding

**现状**

`db/findings.go:1075` 的 `ListFindingsForExport` 使用列表列并额外选择完整 `report`。`server/server.go:3297` 的全部导出在请求内一次性加载结果、生成临时目录并返回下载，没有任务上限、进度或断点重试。

**影响**

结果多或报告长时，数据库结果集、Go 内存、临时磁盘和下载连接同时放大。用户离开页面后难以知道任务是否完成，也无法确定失败前写了多少行。

**建议**

- 小规模选择保持同步导出，设置明确行数/字节阈值。
- 超过阈值转为后台导出任务：保存规范化筛选、重复项口径、资产范围、排序、数据版本、格式和发起人；服务端游标读取、逐行写入并回报进度。
- 下载接口流式返回已完成文件；任务失败保留错误和可重试状态。重试必须创建新任务或明确记录重新开始的版本，不能把不同版本拼成一份。
- CSV/JSON 元数据记录 `queryKey` 摘要、`data_version`、`result_count` 和生成时间。Markdown ZIP 建议限制单文件大小并记录省略/失败项。

**验收**

- 大结果导出期间，服务端峰值内存不随报告总量线性增长。
- 导出条数与导出口径字段、任务记录和页面结果一致。
- 用户可以查看进度、取消和失败重试；不完整文件不呈现为成功下载。

### F9（P2）行内操作密度和交互语义

**现状**

- `findings-table.tsx:351` 给整行设置 `role="button"`、`tabIndex` 和展开键盘处理，行内又嵌套 `Link`、`Checkbox`、两个 `Select` 和多个 `Button`。
- 每行直接展示 9 项状态下拉、5 项报告阶段下拉、复测、深化和删除，主表和展开区同时承担很多任务。
- 表格至少需要 10 列，窄屏下横向滚动，操作和长证据很容易挤压主信息。
- 展开报告失败后缺少独立重试入口；空/失败状态主要依赖 toast。

**影响**

整行的 button 角色覆盖或混淆了内部控件语义，键盘焦点与展开行为容易冲突。状态下拉看起来像纯徽标，用户未必知道可点；操作按钮过多也降低了严重级别、标题和资产的辨识度。

**建议**

- 移除 `TableRow` 的 `role="button"`，提供一个明确的展开/收起按钮并在按钮上设置 `aria-expanded` 和 `aria-controls`。点击空白区域可以继续作为鼠标快捷操作，但不能改变键盘语义。
- 状态和报告阶段默认以 Badge 展示；高频状态切换放行内紧凑菜单或统一操作面板，报告阶段、复测、深化和删除按频率归入菜单。删除保留二次确认。
- 主表优先保留严重级别、漏洞、关键资产、验证/状态、任务和更新时间；证据细节、完整报告、编辑与历史放展开区或详情抽屉。
- 批量操作条固定展示已选可见数、隐藏数和“清除选择”，在页面上持续可见。
- 加载、空结果、首次失败、后台刷新失败、导出中均使用可恢复的行内状态；报告失败可重试，翻译失败保留原文和重试按钮。

**验收**

- 整行不是交互 button，Tab 顺序只经过明确的展开、选择、链接和菜单控件。
- 窄屏下主信息仍可读，主要操作不需要先滚到最右侧。
- 任何失败都能在原位置重试；旧数据或旧报告有明确过期标记。

### F10（P2）页面职责过重

`page.tsx` 当前 1624 行，同时处理偏好恢复、URL 状态、筛选、三种视图、轮询、资产树、统计、导出、单条和批量修改、展开编辑、报告翻译、复测、深化、删除和多个弹窗。很多 bug 的根因不是单个函数错误，而是同一次变更需要手动同步多处状态。

建议按职责拆分：

| 模块 | 职责 |
| --- | --- |
| `useFindingsQuery` | 规范化查询键、请求、取消、分页、版本和失效 |
| `useFindingsRefresh` | 事件/兜底轮询、可见性、合并请求和最后同步时间 |
| `FindingsToolbar` | 保存视图、筛选标签、URL/偏好同步 |
| `FindingsStats` | 当前结果口径、卡片快捷筛选和版本状态 |
| `FlatFindingsView / GroupedFindingsView / AssetFindingsView` | 各自视图和分页，不直接协调其他视图 |
| `FindingRowActions / FindingRowDetails` | 单行操作、菜单、编辑、证据、报告和重试 |
| `BulkFindingsBar` | 可见/隐藏选择、批量修改和部分失败结果 |
| 现有 reducer | 保留纯状态转换；跨查询缓存和失效集中在一个 query store/reducer 中 |

拆分时应先抽出共享 query/refresh 协调层，再拆组件；否则只是把 1624 行变成几个都依赖整页状态的组件。

## 3. 目标数据与接口设计

### 3.1 一个规范化查询对象

服务端和前端都应把下列条件视为同一个查询对象：

```text
FindingQuery:
  company
  task
  severity
  status
  report_state
  verification_status
  vulnclass
  q
  asset_scope
  include_duplicates
  sort
  page / page_size       # 统计、树、facets 忽略
```

服务端统一完成参数归一化和校验，返回规范化 key 或能让客户端构造相同 key 的字段。列表、分组、统计、树、facets 和导出都必须经过这一层。资产 scope 的解析结果属于服务端内部状态，不序列化给客户端，也不能由客户端拆成任意 ID 集合绕过节点范围规则。

### 3.2 列表摘要与详情分离

建议至少形成以下响应粒度：

- `FindingListItem`：列表和分组内行使用，不带完整 evidence/report/译文。
- `FindingMetaBatch`：当前页需要的 traffic count、case、资产摘要、复测摘要等批量元数据。
- `FindingDetail`：展开或详情页使用，包含完整 evidence、report、report_zh、版本和可编辑字段。
- `FindingSummary`：卡片和 facets 使用，包含 canonical/result/duplicate 计数、状态/严重级别组成和 `data_version`。
- `FindingAssetTree`：按分支返回拓扑和计数，不要求一次返回全树。

### 3.3 输出约定

- 所有写接口返回受影响 finding ID、变更后的版本和可判定成功/失败的结果。
- 列表/统计响应带 `data_version` 和 `generated_at`；同一版本的列表和统计必须可通过同一筛选互相核对。
- 未知或失效的 `asset_scope` 返回空结果并带原因码，不能自动退化成“全部资产”。
- 无效/不存在的 `company` 保持“匹配为空”，不要忽略条件返回全库。
- 兼容期保留现有数组响应和字段，只追加明确的计数字段；前端迁移完成后再删除旧含义不清的 `total` 别名。

## 4. 实施顺序与验收门槛

### Phase 0：正确性收口（P0）

**目标：** 先保证同一筛选下所有视图表达同一批 finding、同一组计数。

1. 建一个规范化 `FindingQuery` 和共享应用函数，覆盖列表、分组、统计、树和导出。
2. 完成旧/新资产关系对账，切换资产树、资产/公司筛选和统计到 `finding_asset_refs + asset_refs + asset_owner_scopes`。
3. 落地 `canonical_count / result_count / duplicate_count / group_count`，统一页面、分页和导出口径。
4. 修复筛选变化后的缓存、旧总数、旧统计、选择策略和报告缓存版本。
5. 统一 mutation 后的视图失效，补齐 grouped 场景即时刷新。

**通过条件：**

- 资产矩阵测试通过：external / intranet / cloud、单 finding 多资产、跨公司归属、公司+资产交集。
- 重复项开关在列表、分组、树、统计和导出中口径一致。
- 任意筛选组合下，统计当前结果数与列表 count 一致。
- 状态/报告阶段单条和批量修改后，flat、grouped、asset、统计和树不需要轮询即可同步。
- 新增 reducer 与数据库集成测试覆盖筛选切换、过期响应、隐藏选择和部分失败。

任何一项未满足，不进入性能改造。

### Phase 1：规模与刷新（P1）

**目标：** 列表只做列表需要的事，刷新只在数据变化时刷新需要的范围。

1. 拆分列表摘要与详情 DTO，evidence 和完整报告按需加载。
2. 去掉逐行相关流量计数，改批量元数据查询。
3. 明确搜索字段范围，复用或扩展 `pg_trgm` 搜索文档；通过 `EXPLAIN ANALYZE` 确定组合/部分索引。
4. 列表 count 与页数据统一快照或按版本缓存；统计、facets 和分组聚合绑定版本缓存。
5. 资产树改为分支懒加载和拓扑/计数分离，列表 scope 不再构建全树。
6. 建立版本事件和前端刷新协调器，取消、合并、去重并接入可见性；保留低频兜底。
7. 大导出改为后台任务和流式文件。

**通过条件：**

- 列表响应不含 evidence/report，页内查询次数为固定常数。
- 搜索不再对 evidence/report 逐行实时 `ILIKE`，基准查询计划命中预期索引。
- 翻页不重建资产树；点击节点不读取无关分支。
- 空闲页面无随展开组数量增长的请求，后台页无轮询，重叠响应不覆盖新状态。
- 大量导出内存有上限、可查看进度并支持失败重试。

### Phase 2：交互与结构（P2）

**目标：** 在正确性和性能稳定后，降低操作认知负担。

1. 当前结果卡片、筛选标签、快捷筛选和口径提示。
2. 表格徽标化、行操作菜单、独立展开按钮和详情抽屉。
3. 可见/隐藏选择、部分失败结果、过期标记、空态和行内重试。
4. 按第 F10 节的边界拆分页面；URL 和本地偏好只存真正属于视图的条件。
5. 补齐键盘、焦点、屏幕阅读器、窄屏和状态反馈测试。

**通过条件：**

- 页面没有任何嵌套 button 语义；键盘可完成筛选、展开、选择、修改和重试。
- URL 恢复、浏览器返回、刷新和公司切换后的状态可预测。
- 所有旧数据、部分失败和后台刷新失败都有可见反馈，不依赖一次性 toast。

## 5. 测试矩阵

| 维度 | 必测场景 |
| --- | --- |
| 资产范围 | 三种 plane、多资产、多公司、未归属、资产删除/迁移、失效 scope |
| 重复项 | canonical、直接重复、显示/隐藏、统计分解、导出、分组 |
| 筛选 | 仅公司、仅资产、公司+资产、搜索+状态+严重级别、报告阶段+验证状态、任务、空结果 |
| 计数 | 列表、分组头、分组展开、资产树 self/total、统计、导出 |
| 变更 | 单条状态、单条报告阶段、批量部分成功、删除、编辑、复测完成、报告生成/翻译 |
| 并发 | 快速切筛选、慢请求后返回、同 key 双请求、刷新与 mutation 重叠、事件突发 |
| 刷新 | 页面隐藏/恢复、SSE 断开、兜底轮询、版本不变、版本增长 |
| 导出 | 空结果、小选择、大量 filtered、取消、失败重试、内容口径 |
| 可访问性 | 键盘顺序、展开按钮、菜单、复选框、焦点保持、屏幕阅读器名称 |

现有 `db/finding_assets_test.go`、`db/findings_dedup_test.go`、`server/findings_groups_test.go` 和 `web/src/app/(main)/function/findings/_state/findings-page.reducer.test.mjs` 应作为对应测试的落点，新增测试重点覆盖跨模块口径，而不是重复已有单字段 CRUD。

## 6. 约束与风险

1. **不先改去重算法。** 本次修的是 UI 展示、范围过滤和计数契约；若发现去重规则本身有缺口，应单独建 case，避免把算法调整和页面迁移混在一个变更里。
2. **不直接删除 `findings.asset_ids`。** 外部扫描、Agent 和兼容客户端仍可能写入该字段。先确认所有读取都改走 canonical 关系，保留同步和对账，再单独规划废弃。
3. **不把前端传入的资产 ID 列表当 scope。** 服务端必须根据稳定节点 key 重新解析权限和子树，避免失效映射或越权绕过。
4. **不在 search 语义未确认前扩大索引。** 把完整 evidence/report 纳入搜索会增加索引和敏感数据暴露面，必须先确认是否真的需要。
5. **缓存必须带版本和筛选键。** 只按 company 缓存会再次制造 F3；只按 TTL 缓存会在 mutation 后展示旧数据。
6. **滚动升级需兼容现有响应。** 计数字段和统计参数先追加，前端切换并观察一个版本后再清掉旧字段，避免旧页面或外部客户端同时失效。
7. **先测量再定索引和阈值。** 用接近真实的三类资产规模、长报告比例和多公司分布建立基准，记录查询计划、响应大小、p95 和刷新请求数，再确定索引与导出阈值。

## 7. 最终完成定义

以下条件同时成立，才算发现页问题处理完成：

- 页面只有一个资产真相源和一个查询口径，列表、树、分组、统计和导出可互相复算。
- 默认隐藏重复项和显示重复项时，每个数字都有明确名字和组成。
- 所有筛选变化都会使对应旧状态失效；没有隐藏选择被静默操作。
- 数据修改后当前视图立即一致，空闲时没有随展开组增长的请求。
- 主列表只加载摘要，搜索、统计和资产 scope 不再扫描无关大字段或重建整棵树。
- 大规模导出有上限、进度和失败恢复。
- 行操作、展开、空态、失败态、键盘和窄屏行为清晰可用。
- 关键口径由服务端返回和测试保证，不再依赖页面从分页结果拼总数。
