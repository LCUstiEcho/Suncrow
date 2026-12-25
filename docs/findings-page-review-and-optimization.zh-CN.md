# 发现页 Review 与优化方案：单一口径 · 资产一致 · 规模可用

> 状态：进行中（第二轮第一批状态协调、失败恢复与交互修复已落地；剩余后端规模优化与 URL 上下文待后续迭代）。
> 日期：2026-12-25（第二轮）；2026-12-19（首轮）。
> 基线：`main` / `74b61d64`。
> 范围：`/function/findings` 页面及其列表、分组、统计、资产树、导出、筛选状态和刷新链路。
> 关联文档：[`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md)、[`asset-company-optimization-design.zh-CN.md`](asset-company-optimization-design.zh-CN.md)、[`pentest-graph-evolution.zh-CN.md`](pentest-graph-evolution.zh-CN.md)。

## 0.1 第二轮第一批落地记录（2026-12-25）

### 已落地

| 对应问题 | 落地内容 | 主要文件 |
| --- | --- | --- |
| G4 | 查询键拆为 `scopeKey / statsKey / listKey / groupKey`；排序变化只重置列表分页与快照，保留资产节点、资产树、统计卡、选择和展开行；资产树请求不再携带无关的 `sort` 参数 | `function/findings/page.tsx` |
| G4 / F4 | 筛选变化时统一清理 `selection / reports / stats / grouped.groupTotal / grouped.findingTotal`，保留行内编辑缓冲；资产筛选变化先重载树，仅当返回的树不再包含该节点（且未截断）时回退到“全部资产”；切换资产节点清空旧子树选择 | `_state/findings-page.reducer.ts` |
| G3 / F6 | 贯通 `includeBody`（`include_body=1`）：类型、参数序列化、reducer 筛选状态、localStorage 偏好、统计/分组/资产树/列表明细请求、导出与清理筛选；工具栏新增“同时搜索证据和报告”开关 | `lib/types.ts`、`lib/api.ts`、`page.tsx`、五套 locale |
| G5 / F4 | 所有统计刷新集中到带请求序号与 `statsKey` 守卫的 `loadStats`，旧筛选响应不能覆盖新统计；单条/批量修改后统一刷新当前视图（分组视图刷新组头与所有已展开组）；报告请求绑定 scope 并在修改后按行失效/重拉；修复列表包含 evidence 时展开报告一直停在“Loading…”的问题 | `page.tsx`、`_state/findings-page.reducer.ts` |
| G5 | 主列表首次失败显示错误卡与重试，不再伪装成空结果；后台刷新失败显示“显示上次成功结果”提示；统计与分组刷新失败显示可重试提示；分组区新增加载态/失败态 | `page.tsx`、reducer |
| G5 | 批量状态/报告阶段处理接口返回的 `results`：只保留未命中项选择并在 warning toast 中说明，支持直接重试；Issue 批量操作保留失败项选择并展示最多 3 条错误明细 | `page.tsx`、`issues-view.tsx` |
| G1 / G2 | Issue 视图统一 `refresh()` 失效并重载已展开详情；写操作按 `useAuth().can("operate")` 隐藏（新建、扫描、自动接受、reconcile、批量、接受/拒绝建议、严重级别编辑）；全局运维动作增加“全局操作”标识与说明；Issue 统计卡明确为 Active issues，并注明仅统计活跃问题 | `_components/issues-view.tsx` |
| F9 | 主表移除整行 `role="button"` / `tabIndex`，改用独立展开按钮（保留行空白区域鼠标点击展开）；Issue 行移除按钮内嵌链接，展开按钮与标题链接分离 | `_components/findings-table.tsx`、`_components/issues-view.tsx` |
| G7 | 导出任务在页面加载和打开对话框时自动恢复对运行中任务的轮询；导出状态与复测状态轮询改用 `setVisibleInterval`，后台标签页暂停、恢复可见时立即对齐 | `page.tsx` |

### 验证结果

- `npx tsc --noEmit` 通过。
- `npm run test:reducers` 通过（169 项，含新增的排序隔离、asset scope 校验、筛选失效、首次失败/重试、统计失败重试、分组失败、报告局部失效测试）。
- `npm run test:i18n` 通过（5 套字典 6376 个固定键 + 178 个动态键，无缺失/重复/占位符不一致）。
- `npx biome check` 修改文件无错误（仅剩项目既有的非阻断 warning/info）。

### 后续仍待落地（Phase 1 / Phase 2）

1. 后端：列表摘要 DTO 去掉 `evidence` 与逐行 traffic 子查询、结构化/正文搜索索引、`COUNT(*)` 与页数据合并或按版本缓存、资产 scope 子树解析不再重建整棵树、Issue 成员分页接口、归档与 active/dissolved 统计口径统一。需要 Go 环境与基准数据验证。
2. 前端 Phase 2：筛选/页码/资产 scope 写入 URL 与 `return_to` 上下文恢复、Issue 全局动作迁出日常工具栏、更多键盘与窄屏验收。

## 0. 第二轮结论

首轮提出的主要问题已有部分落地：

- 列表、分组、统计、资产树、导出已统一读取 `finding_asset_refs -> asset_refs -> asset_owner_scopes`。
- 主统计接口已接入完整筛选，并对相同查询增加带 `data_version` 的短缓存。
- 大型导出已转为后台任务，支持进度、取消、重试和下载。
- 页面新增“按问题”视图，拥有 issue 聚合、成员、建议、批量重算/解散和报告导出能力。
- 复测与视图轮询从 3 秒/5 秒降到 15 秒/30 秒，资产树和统计也增加了服务端缓存。

第二轮检查发现，当前问题已从“单一数据源不一致”转向**状态协调、查询粒度、失败恢复和跨视图语义**。旧问题的当前状态如下：

| 编号 | 第二轮状态 | 当前结论 |
| --- | --- | --- |
| F1 | 已修复 | 读取路径已统一到 `asset_refs`；公司范围仍有“无资产 finding 是否继承任务公司”的产品口径待确认 |
| F2 | 状态变化 | 前端已固定 `showDuplicates=false`，重复观测不再出现在主列表；后端参数和状态仍残留，需要决定保留入口还是清理 |
| F3 | 部分修复 | 主统计已随筛选变化；无筛选时会额外合并归档任务，而列表不包含这些行，仍是特殊口径 |
| F4 | 未解决 | 选择、报告缓存、分组总数和统计没有随查询键统一失效；批量修改后仍主要刷新 flat |
| F5 | 部分缓解 | 轮询间隔已降低，但后台复测定时器仍在，展开组仍逐个刷新，没有事件驱动和请求合并 |
| F6 | 未解决 | 列表仍携带完整 evidence 和逐行 traffic 子查询；结构化搜索没有索引，正文搜索入口也没有接到前端 |
| F7 | 未解决 | 选中资产节点后，列表和统计各自仍通过构建完整资产树来解析 scope |
| F8 | 主体已修复 | 已转后台任务；已完成任务在页面重载后的自动续轮询和下载体验还有缺口（见 G7） |
| F9 | 未解决 | 主表整行 button 仍存在；新 issue 列表又出现 button 内嵌 Link 的同类问题 |
| F10 | 更重要 | 主页面增至 1936 行，另新增 1284 行的 issue 视图，查询与状态边界更分散 |

### 第二轮新增问题

| 编号 | 优先级 | 问题 | 直接影响 |
| --- | --- | --- | --- |
| G1 | P1 | Issue 展开加载整份 case 详情，成员在客户端切片，缓存不会随刷新失效 | 展开慢、拉取报告/事件等无关数据，刷新后成员和关系可能仍是旧值 |
| G2 | P1 | Issue 统计固定只算 active，但列表支持 active/dissolved/all；全局管理动作混在公司范围视图里且未按权限收起 | 卡片和列表数字不一致，用户误以为扫描/自动接受只作用于当前公司 |
| G3 | P1 | 正文搜索已改成后端 `include_body` 可选，前端没有传递入口 | 搜索 evidence/report 的结果静默消失，用户不知道搜索范围已经变化 |
| G4 | P1 | 排序被并入总筛选指纹，改排序会清空资产节点、重置分页并重建树/统计 | 用户正在看某个资产，仅切换“按严重级别”就被踢回全部资产 |
| G5 | P1 | 请求失败、部分失败和并发刷新缺少可恢复状态 | 首次失败可能看起来像空结果；旧的统计响应能覆盖新筛选；批量缺失项被静默清除 |
| G6 | P2 | 大部分筛选只在 localStorage，不进 URL；详情跳转丢失当前 view/scope/page 上下文 | 链接不能复现筛选，旧偏好会意外覆盖新访问，返回列表丢掉工作位置 |
| G7 | P2 | 后台导出只在当前会话跟踪新启动任务；页面重载后已有运行任务不会自动续轮询 | 用户需反复打开对话框手动刷新，任务完成后不会及时提示或下载 |

第二轮建议顺序：

1. 先修串状态：`scopeKey/listKey/statsKey`、选择与详情失效、并发响应守卫和部分失败。对应 F4、G4、G5。
2. 再修会误导用户的语义：正文搜索入口、归档/active 统计边界、Issue 全局动作范围和权限。对应 F3、G2、G3。
3. 再做规模优化：列表摘要、索引、Issue 成员分页、资产 scope 子树解析和刷新合并。对应 F5、F6、F7、G1。
4. 最后做 URL 上下文、信息架构、可访问性和导出跟踪体验。对应 F9、F10、G6、G7。

## 1. Review 范围与已确认的基础

### 1.1 本次核对的文件

- 页面与状态：
  - `web/src/app/(main)/function/findings/page.tsx`
  - `web/src/app/(main)/function/findings/_state/findings-page.reducer.ts`
  - `web/src/app/(main)/function/findings/_state/findings-page.reducer.test.mjs`
- 页面组件：
  - `web/src/app/(main)/function/findings/_components/findings-table.tsx`
  - `web/src/app/(main)/function/findings/_components/asset-tree.tsx`
  - `web/src/app/(main)/function/findings/_components/issues-view.tsx`
  - `web/src/app/(main)/function/findings/_components/issue-merge-dialog.tsx`
- 接口与查询：
  - `server/server.go` 中 findings、stats、bulk、export 路由
  - `server/findings_groups.go`
  - `server/finding_case_api.go`、`server/query_cache.go`
  - `db/findings.go`
  - `db/finding_assets.go`
  - `db/finding_case_global_list.go`
  - `db/asset_ref_links.go`
  - `db/schema.sql`、`db/migrations/0109_asset_resource_planes.sql`、`db/migrations/0112_asset_resource_plane_sync.sql`、`db/migrations/0131_chat_mentions.sql`
- 前端类型与序列化：
  - `web/src/lib/types.ts`
  - `web/src/lib/api.ts`

### 1.2 已具备、应直接复用的基础

- 列表、分组、资产树、统计和导出现在都经过 `findingFilterFromQuery`；第二阶段应继续拆清范围键与排序/分页键，而不是从零设计筛选 DSL。
- `finding_asset_refs` 已是跨 `external / intranet / cloud` 的统一引用表；迁移 `0112` 还会把旧 `findings.asset_ids` 映射为 `source_kind='external_compat'`，并维护同步。**目标是让页面统一读取这套模型，不再新增第三套资产关系表。**
- 默认列表已按 `duplicate_of IS NULL` 隐藏重复观测，重复关系只挂在 canonical finding 上；需要优化的是展示和统计契约，不是重做去重算法。
- 行内完整报告已经按需请求，进行中的复测也通过一个批量接口刷新，不需要每行单独查询复测历史。
- 页面已有 reducer 单测，适合继续扩展为查询键、失效、选择和跨视图刷新测试。

## 2. 当前问题 Review

### F1（P0，已修复）资产树、资产范围和公司筛选曾停留在旧资产模型

> 当前状态：`db/finding_assets.go`、`db/findings.go` 已统一读取 `finding_asset_refs / asset_refs / asset_owner_scopes`；公司过滤不再回落到 `task_scope`。下面保留首轮问题描述作为迁移记录。剩余口径问题：只有任务公司范围、没有任何资产引用的 finding 在选中公司后会被排除，需要产品明确这是预期，还是应在详情中提示“未关联资产，无法归入公司”。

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
3. 明确公司规则并固定下来：当前实现只按引用资产的 `owner_scope` 判断公司，不再回落 `task_scope`。如果产品希望“无资产 finding”继承任务公司，必须作为独立规则由列表、树、统计和 Issue 视图共同实现，并给出可见来源说明；否则应在详情中提示“未关联资产，无法归入公司”。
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

### F2（P0，状态变化）重复项与各视图总数缺少统一命名和语义

> 当前状态：主页面已固定 `showDuplicates = false`，UI 不再提供“显示重复项”，所以列表/分组/统计的默认口径重新一致。但 `FindingQuery.showDuplicates`、后端 `include_duplicates`、缓存和 reducer 字段仍然存在；重复观测也没有稳定入口可从 finding 详情查看。应先决定“彻底隐藏重复观测”还是“在详情展示重复历史”，再统一清理或接通相关代码，避免保留一套不可达功能。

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

### F3（P0，部分修复）统计卡必须明确是当前结果还是全量概况

> 当前状态：`findingStats` 已改用 `FindingStatsForFilter`，前端会发送完整筛选，服务端也按 `queryKey + data_version` 缓存。还剩一个口径边界：`FindingStatsForFilter` 在完全无筛选时会额外合并已归档任务的聚合，而列表和分组只查当前 `findings` 表。因此“无筛选总数”可能大于列表总数；一旦增加任何筛选，归档聚合又会被排除。建议让主卡片始终表示当前可列出结果，把历史归档单独做成明确标注的“含归档”指标。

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

> 第二轮补充：问题仍存在于当前 reducer。另有两个具体并发点：mutation 内直接调用的 `findingStats(currentFindingFilter)` 没有请求序号或 query key 守卫，筛选切换后旧响应仍可 dispatch 到新状态；批量接口返回的 `missing` 和逐项 `results` 没有展示，界面清空全部选择后用户无法重试未命中的项。

### F5（P1，部分缓解）轮询不是事件驱动，分组展开形成请求扇出

> 当前状态：列表/统计和复测轮询已分别降到 30 秒与 15 秒，资产树和主统计增加了按服务端数据版本失效的 TTL 缓存，但请求结构没有改变：复测 `setTimeout` 仍不看页面可见性，展开 N 个组时每次兜底刷新仍会发 N 个组内请求。下面的结构性问题仍然成立。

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

### F6（P1，仍存在）列表响应、搜索和统计都在做超出当前界面的工作

> 当前状态：后端新增 `IncludeBodySearch`，默认搜索已收窄到名称、漏洞类型、摘要、任务描述和资产名称/标识，避免每次实时扫描 evidence/report；这是正确方向。但前端没有 `includeBody` 字段或开关，`findingFilterParams` 也不会发送 `include_body=1`，原来依赖正文搜索的用户会静默搜不到结果。结构化搜索仍使用多个 `ILIKE` 和 `EXISTS`，没有 trigram/其他索引。列表完整 evidence、逐行 traffic 子查询和先 count 再分页的问题也仍在。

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

### F7（P1，仍存在）资产 scope 解析在列表请求中全量重建资产树

> 当前状态：树内容和范围已经改用正确的 `asset_refs` 数据，但 `applyAssetScope` 仍调用 `buildFindingAssetTree(f, 0)`。选中资产节点后，树接口、列表接口和统计接口会各自读一遍全部命中 finding 与资产引用；服务端 TTL 缓存只能复用完全相同请求，不能消除首次计算和每次 mutation 后的重复计算。此外，内网/云目前只按公司+plane 分组，真实层级导航仍有优化空间。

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

### F8（P1，主体已修复）导出曾同步读取全部完整 finding

> 当前状态：已改为后台 job，列表可查看进度、取消、重试和下载 URL，内存与下载解耦的方向正确。剩余问题移到 G7：页面重载后不会自动恢复已有运行任务的轮询，用户需要手动刷新对话框；1 秒轮询也没有可见性门控。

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

> 当前状态：主表未改。第二轮在 `issues-view.tsx` 发现同类新问题：展开按钮 `<button>` 内部又嵌套了跳转 issue 的 `<Link>`，形成不合法且难以键盘操作的交互嵌套。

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

首轮基线中的 `page.tsx` 为 1624 行，同时处理偏好恢复、URL 状态、筛选、三种视图、轮询、资产树、统计、导出、单条和批量修改、展开编辑、报告翻译、复测、深化、删除和多个弹窗。很多 bug 的根因不是单个函数错误，而是同一次变更需要手动同步多处状态。

> 第二轮更新：`page.tsx` 已增长到 1936 行，并新增 1284 行的 `issues-view.tsx`。Issue 视图自带一整套筛选、分页、统计、批量操作、建议、创建、导出和弹窗状态，且与主列表筛选互不共享。拆分优先级应高于纯样式调整。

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

拆分时应先抽出共享 query/refresh 协调层，再拆组件；否则只是把 1936 行的主页面和 1284 行的 issue 视图变成更多都依赖整页状态的组件。

### G1（P1）Issue 展开加载整份详情，客户端分页且缓存不失效

**现状**

- `issues-view.tsx` 的 `toggleExpand` 调用 `getFindingCase(id)`，拿回完整 `FindingCase`，其中包含 `report`、`events`、`reviews`、`relations` 和全部 `members`。
- 展开区只展示 5/10/20 条成员，却在浏览器内对 `members` 做 `slice`，成员很多时首包和内存都很重。
- `details` 是组件内永久缓存，只在对象不存在时请求。`refresh()`、建议接受、批量重算、重新生成报告、严重级别确认和 issue 合并后都不会清理或更新对应 `details`，只有少数 `replaceIssue` 路径更新顶层字段。
- 每次筛选、翻页或刷新都通过 `Promise.all` 重拉全局 pending suggestions；建议列表不依赖当前页和大多数筛选条件。

**建议**

- 列表 item 只返回 `member_count / asset_count / relation_summary` 等摘要；展开时调用分页接口 `GET /finding-cases/{id}/members?limit&offset`。
- 报告、关系、审核记录、事件按需分 tab/区块加载，不要把完整 case 聚合成一个响应。
- 详情缓存带 `case.updated_at` 或独立 `case_version`；重算、合并、拆分、解散、成员变更、报告生成或严重级别确认后，精确失效对应 case 和平台级建议。
- 建议列表与主列表请求拆开，仅建议动作或手动刷新时重拉；建议行使用独立 loading，避免阻塞主列表。

**验收**

- 展开 issue 只请求该页成员，不返回完整报告和事件。
- 接受建议、批量重算或合并后重新展开，成员、关系、成员数和报告状态均为新值。
- 翻页/修改筛查不会重复拉取与该操作无关的建议列表。

### G2（P1）Issue 统计、状态筛选和全局管理动作的语义不一致

**现状**

- Issue 列表允许 `active / dissolved / all`，但 `FindingCaseGlobalStatsFiltered` 内部固定 `caseWhere(true)`，统计始终只含 active issue；顶部卡片仍显示泛化的 “Issues / Grouped / Observations”。
- `Scan now`、`Auto-accept base rule suggestions`、`Reconcile` 调用的接口都不接收当前 `company`，实际是全局设置/全局操作，但它们和公司范围筛选放在同一工具栏。
- 页面没有使用 `useAuth().can("operate")`，只读用户仍可看到新建、解散、重算、自动接受、重试等写操作，点击后才收到 403。
- 批量操作 toast 展示 succeeded/failed，但不展示 `errors` 明细；批量后直接清空全部选择，失败项无法原地重试。

**建议**

- 统计要么跟随当前 `state`，要么标题明确写“Active issues”，并额外返回 `active_count / dissolved_count` 供筛选展示；不要用泛称。
- 全局管理动作放到独立的“Issue 运维 / 自动化”面板或下拉菜单，明确标注“作用于全部公司”，并加确认和影响说明；公司筛选生效时默认隐藏或禁用。
- 用权限上下文隐藏/禁用写操作；服务端权限仍作为最终保护。
- 批量结果展示成功、跳过、失败三类，保留失败项选择并提供“仅重试失败项”；`errors` 归因到行。

**验收**

- 切换 active/dissolved/all 时，卡片与列表口径清楚且可互相核对。
- 在某个公司范围内，用户不会误以为扫描、自动接受和修复动作只作用于该公司。
- Viewer 只看到可执行的操作；部分失败可重试且不会误清选择。

### G3（P1）正文搜索范围被静默收窄，前端没有可选入口

**现状**

- `FindingFilter` 已增加 `IncludeBodySearch`，当前 `where()` 默认只搜 name、vulnclass、summary、task description 和资产 name/ref_key。
- 旧逻辑固定搜索 evidence、report、report_zh；现在只有服务端显式收到 `include_body=1` 才搜索这些字段。
- `FindingQuery`、`findingFilterParams` 和页面都没有 `includeBody`，用户无法选择搜索正文。对原本依赖报告正文搜索的用户来说，这是在前端无提示的行为变化。

**建议**

- 先明确搜索契约：默认结构化搜索，同时提供“包含证据与报告正文”可选开关和当前搜索范围文案。
- 开关进入 `FindingQuery` 和 URL，列表、统计、分组、导出共用同一值；不要只在输入框旁做客户端过滤。
- 结构化搜索和正文搜索采用不同索引/查询通道：结构化字段复用或扩展 `resource_search_documents` 的 trigram 索引；正文通过异步维护的搜索文档，避免在线 `ILIKE` 大字段。
- 搜索框显示当前范围，例如“搜索标题、类型、摘要、任务和资产”，开启后再显示“也搜索证据与报告”。

**验收**

- 同一关键词在开启/关闭正文搜索时结果差异可解释，URL 可复现同一搜索范围。
- 默认列表请求不扫描 evidence/report；正文搜索也不因实时 ILIKE 拖垮主查询。

### G4（P1）排序被当成筛选，切换排序会重置资产节点、分页和树/统计

**现状**

- `filterFingerprint` 同时包含 severity/status/query/company 等范围条件和 `sort`。
- `filterFingerprintChanged` 因此会在排序变化时清空 `asset.scope`、所有分页、分组展开和行展开，并重新拉取资产树和统计。
- 但服务端排序只影响 list 顺序；树、统计和资产 scope 均不依赖 `sort`。用户在资产视图仅切换“按严重级别”，会被退回“全部资产”。

**建议**

把查询条件拆成三个键：

| 键 | 内容 | 变化时应做什么 |
| --- | --- | --- |
| `scopeKey` | company、asset_scope、状态/阶段/验证/类型/任务、搜索、复测 | 让列表、统计、分组和树计数失效；优先保留仍存在的 asset scope |
| `listKey` | `scopeKey + sort + page/pageSize` | 只重取对应列表页 |
| `statsKey` | `scopeKey`，不含 sort/page | 只刷新统计与 facets |

排序变化只改变 `listKey` 并回第一页或保留合理页码；不重拉树和统计，也不清空资产节点。真正的筛选变化后，等服务端树返回再判断旧 asset scope 是否仍存在，存在则保留，不存在才提示并回退。

**验收**

- 在资产节点下切换排序，节点保持不变，不重新请求树和统计。
- 筛选发生变化且旧资产节点仍有效时保留上下文；只有失效时才回退。
- 树、统计不会因为翻页或排序重复请求。

### G5（P1）失败状态、并发响应和部分失败缺少可恢复设计

**现状**

- 主列表首次请求失败时 reducer 只把 `loading` 设为 false、`loaded` 仍为 false；界面最终进入“No matching findings”样式，用户无法区分“空结果”和“加载失败”。
- 分组刷新和统计刷新失败静默保留旧快照，没有时间戳或“刷新失败”提示。
- 轮询统计的响应只受 effect 的 `alive` 约束；mutation 手动触发的 `findingStats(currentFindingFilter)` 没有请求键/版本守卫，筛选切换后旧响应仍可覆盖新统计。
- 单个修改失败有 toast 和回滚，但后台轮询失败、导出状态失败和部分批量失败没有统一的可见状态。

**建议**

- 每个 list/group/tree/stats 切片增加 `status: idle | loading | success | error`、`errorCode`、`lastSuccessAt` 和请求 `queryKey`；有旧数据时显示“上次成功于 HH:mm，刷新失败，点击重试”，无旧数据时显示真实错误态。
- 所有 read/write 响应都带 `queryKey` 或 `data_version`；只有与当前 key/版本匹配且序号最新的响应可以落状态。
- 部分成功操作返回逐项结果；保留失败/缺失项选择并提供重试，不要把一次 HTTP 200 当成全部成功。
- 错误信息区分网络失败、权限失败、对象已删除、参数失效，避免统一 toast。

**验收**

- 断网首次进入不会显示“没有匹配”；恢复网络可重试。
- 快速修改筛选后，旧统计响应不会覆盖当前卡片。
- 批量操作部分失败时能看到具体 id/原因，并只重试失败项。

### G6（P2）URL、localStorage 和详情返回上下文不一致

**现状**

- 主页面只有 `view` 和 `retest` 使用 URL；severity/status/verification 只在首次加载时从链接覆盖 localStorage，其余筛选、搜索、排序、资产节点和页码均不写 URL。
- 用户复制链接无法复现筛选；不同入口可能被旧的 localStorage 偏好覆盖。链接中的 `severity/status/verification_status` 与后续选择也不会持续同步。
- 行内详情链接固定 `return_to=/function/findings`，丢失当前 view、资产节点、筛选和页码；Issue 视图到 finding 详情的链接没有返回上下文。

**建议**

- URL 作为可分享查询状态：company、view、scope/filter、sort、page、asset_scope、issue `open` 等。未显式 `view` 的入口可以恢复偏好，但一旦用户修改条件就更新 URL。
- localStorage 只存列宽、密度、语言和显式保存的视图模板；不要自动用上次筛选覆盖一个无参数链接。
- 构造 `return_to` 时携带当前完整查询（编码后），在详情页返回时恢复到同一位置；或者使用浏览器 history state + URL。
- Issue/列表/资产视图共享一个顶部范围栏（公司、时间、严重性等可共享条件），减少每切一个 tab 状态全部丢失。

**验收**

- 复制当前 URL 到新会话，打开后的 view、筛选、资产节点和页码一致。
- 从详情返回恢复到之前的展开项和页码。
- 无参数的 `/findings` 行为明确，不因旧偏好出现无法解释的空结果。

### G7（P2）后台导出重载后不能自动接续跟踪

**现状**

- 打开导出对话框只拉一次前 20 个 job；只有当前会话新建或手动重试的 job 会写入 `activeExportJobID` 并进入 1 秒轮询。
- 页面重载或换设备后，已经在 running 的 job 只显示一次静态快照，不会自动更新到 ready，需要手动点 Refresh。
- 自动轮询使用 `window.setInterval`，页面隐藏时仍每秒请求；任务成功还会在对话框关闭后自动触发下载，行为不够可预期。

**建议**

- 在导出 provider 层统一跟踪列表中所有 active job，或用一次批量状态查询；页面重载后自动恢复。
- 轮询遵循 Page Visibility，可退化为 2～5 秒或事件推送；操作按钮仍可手动刷新。
- 任务完成先显示持久通知/角标，下载由用户点击或明确勾选“完成后自动下载”，避免后台 silent download。
- job 列表支持分页或“查看全部”，不要把最近 20 条当完整历史。

**验收**

- 刷新页面后，运行中的导出会继续更新到完成状态。
- 隐藏标签页不持续每秒请求；完成后有可发现的提示，下载行为可预期。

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
  include_body          # 是否搜索 evidence/report，默认 false
  asset_scope
  include_duplicates
  retest
  sort
  page / page_size       # 统计、树、facets 忽略
```

服务端统一完成参数归一化和校验，返回规范化 key 或能让客户端构造相同 key 的字段。列表、分组、统计、树、facets 和导出都必须经过这一层。资产 scope 的解析结果属于服务端内部状态，不序列化给客户端，也不能由客户端拆成任意 ID 集合绕过节点范围规则。

客户端必须再拆出三个派生键，不能把 `sort/page` 混进范围键：

- `scopeKey = company + task + 所有筛选 + q + include_body + asset_scope + retest + duplicate 口径`
- `listKey = scopeKey + sort + pagination`
- `statsKey = scopeKey`（忽略 sort、page）

资产树的拓扑键可再排除 `asset_scope`，只保留会改变节点集合和计数的条件；树计数键使用 `scopeKey` 但不含当前选中的 scope。

### 3.2 列表摘要与详情分离

建议至少形成以下响应粒度：

- `FindingListItem`：列表和分组内行使用，不带完整 evidence/report/译文。
- `FindingMetaBatch`：当前页需要的 traffic count、case、资产摘要、复测摘要等批量元数据。
- `FindingDetail`：展开或详情页使用，包含完整 evidence、report、report_zh、版本和可编辑字段。
- `FindingSummary`：卡片和 facets 使用，包含 canonical/result/duplicate 计数、状态/严重级别组成和 `data_version`。
- `FindingAssetTree`：按分支返回拓扑和计数，不要求一次返回全树。
- `FindingCaseListItem / FindingCaseMemberPage / FindingCaseReport / FindingCaseRelations`：Issue 列表展开只取成员页，报告和关系分别按 tab 加载；不要让成员展开触发整份 case 聚合。

### 3.3 输出约定

- 所有写接口返回受影响 finding ID、变更后的版本和可判定成功/失败的结果。
- 列表/统计响应带 `data_version` 和 `generated_at`；同一版本的列表和统计必须可通过同一筛选互相核对。
- 未知或失效的 `asset_scope` 返回空结果并带原因码，不能自动退化成“全部资产”。
- 无效/不存在的 `company` 保持“匹配为空”，不要忽略条件返回全库。
- 兼容期保留现有数组响应和字段，只追加明确的计数字段；前端迁移完成后再删除旧含义不清的 `total` 别名。

## 4. 实施顺序与验收门槛

### Phase 0：完成一致性和状态收口（P0）

**目标：** 在已经统一的资产模型之上，补齐状态键、并发响应和数据语义。

1. 将查询拆为 `scopeKey / listKey / statsKey`；排序、翻页不再清资产节点、树和统计。
2. 修复筛选变化后的 `selection / reports / stats / group totals`；批量修改刷新当前视图、受影响组、组头和统计。
3. 给所有异步请求加 `queryKey + request sequence + data_version` 守卫和 AbortController；补真实失败态和时间戳。
4. 批量操作展示 `missing / failed / succeeded` 明细，只清成功项，失败项可原地重试。
5. 明确重复观测策略：若主列表永久隐藏，就清理 UI/偏好中的死字段，并在 finding 详情提供重复历史；若要保留入口，则必须同时修好所有口径。
6. 明确公司范围是否包含“只有任务归属、没有资产引用”的 finding；当前实现会排除，须由产品确认并写进文案。
7. 修正两个特殊统计边界：无筛选时归档任务是否计入主卡片；Issue 卡片是当前 state 结果还是固定 active only。
8. 给 Issue 详情加版本化缓存与分段接口，修复 button 内嵌 Link、写操作权限和全局动作作用域。

**通过条件：**

- 任意筛选组合下，列表、分组、统计和导出口径可复算；特殊归档口径有明确标注。
- 排序不重置资产节点和分页；旧响应不会覆盖新筛选。
- 块级/批量部分成功可恢复，失败不会伪装成空态或全部成功。
- Issue 展开不拉整份报告/事件；刷新或 mutation 后详情自动失效。
- 资产矩阵和并发/部分失败测试全部通过。

### Phase 1：规模与刷新（P1）

**目标：** 列表只做列表需要的事，刷新只在数据变化时刷新需要的范围。

1. 拆分 finding 列表摘要与详情 DTO，evidence 和完整报告按需加载；同步处理 traffic、case、asset 元数据为批量查询。
2. 接通 `include_body` 搜索范围开关；结构化字段使用 `pg_trgm`/带索引的搜索文档，正文使用独立索引通道，禁止在线扫描大字段。
3. 通过 `EXPLAIN ANALYZE` 补齐 findings/issue 常用筛选、排序、成员计数索引；列表 count 与页数据统一快照或按版本缓存。
4. 资产 scope 改为按稳定节点解析子树，不再调用完整树构建；拓扑和计数分离，并按 feature/关联关系为内网、云提供真实层级导航。
5. 资产树、统计、Issue stats 和主要分页结果按 `scopeKey + data_version` 缓存；避免全局 data version 让无关写入使所有缓存同时失效，可细分 finding/issue/asset 版本。
6. 替换无条件轮询：事件或版本驱动刷新，页面隐藏暂停，展开组只刷新失效范围；对 issue details/suggestions/export jobs 同样取消和合并请求。
7. 完善导出 job 的恢复、可见性轮询、持久通知和明确下载策略。
8. Issue stats 减少多次独立扫描：一次快照返回 issue/grouped/standalone/observation/severity，或复用版本化缓存；成员与搜索走分页/索引。

**通过条件：**

- 列表响应不含 evidence/report；Issue 展开不返回完整 case report/events。
- 搜索与 Issue 搜索在基准数据上走预期索引，不做大字段实时 ILIKE。
- 翻页不重建资产树；点击节点不读取无关分支。
- 空闲页面无随展开组数量增长的请求；后台页不轮询；页面重载后导出 job 可自动续跟踪。
- 同 key 的并发请求可合并，缓存命中率不被无关全局写入轻易击穿。

### Phase 2：交互与结构（P2）

**目标：** 在正确性和性能稳定后，降低操作认知负担。

1. 统一“发现”信息架构：定义 All findings、By issue、By task、By asset 各自回答的问题；共享公司/时间/严重性范围栏，避免每个 tab 重新定义一套互不共享的筛选。
2. 把 Issue 的全局管理动作（扫描、自动接受、修复）从日常筛选工具栏移到独立运维面板，明确全局范围和权限。
3. 表格徽标化、行操作菜单、独立展开按钮和详情抽屉；Issue 行同样移除嵌套交互元素。
4. 把筛选、scope、sort、page、open 写入 URL；localStorage 只保存显式视图模板和界面偏好；详情跳转保留完整返回上下文。
5. 当前结果卡片可点击筛选，并区分 Triage（pending）、Report（submitted/accepted）、Severity 三组口径；归档总量单独展示。
6. 按第 F10 节的边界拆分主页面和 IssueView；共享 query/refresh、API 类型、错误态和表格基础组件，避免复制两套状态机。
7. 补齐键盘、屏幕阅读器、窄屏、权限隐藏、空态/错误态、部分失败和返回上下文测试。

**通过条件：**

- 页面没有任何嵌套 button 语义；键盘可完成筛选、展开、选择、修改和重试。
- URL 恢复、浏览器返回、刷新和公司切换后的状态可预测。
- 只读用户不会看到不可执行的写操作；公司范围和全局运维动作有清晰区分。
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
| 查询键 | 改 sort 不清资产节点；改 page 不重建树/统计；筛选变化保留有效 scope、失效才回退 |
| 搜索范围 | 默认结构化搜索、显式正文搜索、URL 复现、统计/分组/导出口径一致 |
| Issue 生命周期 | 展开成员分页、接受建议、重算、合并、拆分、解散、报告变化后的详情缓存失效 |
| Issue 语义 | active/dissolved/all 与统计口径；公司筛选下的全局运维动作；Viewer 权限 |
| 失败恢复 | 首次请求失败、后台刷新失败、旧响应后到、批量部分成功、导出任务重载接续 |
| 页面上下文 | 复制 URL、刷新、返回、公司切换、跨详情返回后的 view/scope/filter/page |

现有 `db/finding_assets_test.go`、`db/findings_dedup_test.go`、`server/findings_groups_test.go` 和 `web/src/app/(main)/function/findings/_state/findings-page.reducer.test.mjs` 应作为对应测试的落点，新增测试重点覆盖跨模块口径，而不是重复已有单字段 CRUD。

## 6. 约束与风险

1. **不先改去重算法。** 本次修的是 UI 展示、范围过滤和计数契约；若发现去重规则本身有缺口，应单独建 case，避免把算法调整和页面迁移混在一个变更里。
2. **不直接删除 `findings.asset_ids`。** 外部扫描、Agent 和兼容客户端仍可能写入该字段。先确认所有读取都改走 canonical 关系，保留同步和对账，再单独规划废弃。
3. **不把前端传入的资产 ID 列表当 scope。** 服务端必须根据稳定节点 key 重新解析权限和子树，避免失效映射或越权绕过。
4. **不在 search 语义未确认前扩大索引。** 把完整 evidence/report 纳入搜索会增加索引和敏感数据暴露面，必须先确认是否真的需要。
5. **缓存必须带版本和筛选键。** 只按 company 缓存会再次制造 F3；只按 TTL 缓存会在 mutation 后展示旧数据。
6. **滚动升级需兼容现有响应。** 计数字段和统计参数先追加，前端切换并观察一个版本后再清掉旧字段，避免旧页面或外部客户端同时失效。
7. **先测量再定索引和阈值。** 用接近真实的三类资产规模、长报告比例和多公司分布建立基准，记录查询计划、响应大小、p95 和刷新请求数，再确定索引与导出阈值。
8. **全局动作不能被公司筛选伪装成局部动作。** 自动接受规则、扫描建议和 reconcile 若作用于全库，必须离开公司作用域工具栏并明确提示影响范围。
9. **详情接口按用例拆分。** 成员列表不应靠拉取完整报告和事件后客户端切片；否则缓存、失效和传输成本都会持续叠加。
10. **归档统计与新查询口径分开。** 若归档任务不进入当前列表，就不能只在“无筛选”时混入主卡片；要么独立标为历史总量，要么让列表和统计共同支持归档范围。
11. **未接入前端的后端开关不能视为已完成能力。** `include_body` 这类参数必须有 API 类型、URL 状态、界面说明和跨视图一致性测试，否则会产生静默行为变化。

## 7. 最终完成定义

以下条件同时成立，才算发现页问题处理完成：

- 页面只有一个资产真相源和一个查询口径，列表、树、分组、统计和导出可互相复算。
- 重复观测的入口策略明确，不再保留不可达的 UI 状态或含义不清的后端口径。
- 归档任务、active/dissolved issue 等特殊范围有独立、明确的统计说明。
- 所有筛选变化都会使对应旧状态失效；没有隐藏选择被静默操作。
- 数据修改后当前视图立即一致，空闲时没有随展开组增长的请求。
- 主列表只加载摘要，搜索、统计和资产 scope 不再扫描无关大字段或重建整棵树。
- Issue 展开只加载分页成员，详情缓存随 mutation/刷新精确失效；全局管理动作有权限和范围保护。
- 搜索范围在 UI 可见，正文搜索可选且基于可用索引，不再静默丢结果。
- 排序不影响资产节点和树/统计，URL 可复现当前工作上下文，详情返回能恢复位置。
- 首次失败、后台失败、并发覆盖和部分成功都有明确可恢复状态，不再表现为空列表或全部成功。
- 大规模导出有上限、进度和失败恢复。
- 行操作、展开、空态、失败态、键盘和窄屏行为清晰可用。
- 关键口径由服务端返回和测试保证，不再依赖页面从分页结果拼总数。
