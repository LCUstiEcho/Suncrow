# 资产与企业下一轮优化方案：风险优先 · 三域一致 · 企业视角

> 状态：已四轮复审 + 开工前终审 / 全部阶段（1.1–3.4）已落地并提交。截至 2026-12-20：1.1–3.4 全部完成。
> 日期：2026-12-19（2026-12-20 实施状态复核）。基线：初稿与四轮复审基于 `main` / `fc455610`（第四轮复审基线为 `679062b0`，第三轮 `f4e3e5e2`，第二轮 `787ecd27`）；3.2 落地基于 `main` / `6ec3ea2f`。
> 关联文档：[`asset-plane-deepening-design.zh-CN.md`](asset-plane-deepening-design.zh-CN.md)、[`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md)、[`asset-ingest-pipeline-design.zh-CN.md`](asset-ingest-pipeline-design.zh-CN.md)、[`asset-entry-prioritization-design.zh-CN.md`](asset-entry-prioritization-design.zh-CN.md)。
>
> 本文是资产页深化（Phase A/B/C）落地之后的增量提案，不重复已实施内容；文中引用的现状以基线提交为准。目标是把已统一的三域资产底座从“能用、可查”推进到“风险优先、三域一致、企业可读、规模可用”，最终让资产足够全、足够细、足以交给 Agent 分析。

## 0. 结论速览

- 上一轮解决的是**地基**：三域统一 `asset_refs`、统一 ingest 与候选治理、外网完整资产页、企业级关系总览。本轮解决的是**使用效率与决策价值**。
- 三条主线：**风险优先**（让高分、缺字段、变旧的资产先被看到）、**三域一致**（同一套排序、导出、多选批量）、**企业视角**（企业页从截面计数升级为风险与覆盖视图）。
- 顺序固定：**Phase 1（P0）→ Phase 2（P1）→ Phase 3（P2）**；每个 Phase 验收通过后再进入下一个，Phase 1 内先外网后内网 / 云。
- 不做自动合并、自动归属、自动删除；不新增第二套查询 DSL；不修改已应用迁移；不自行打 tag 或发 Release。迁移编号按落地时仓库最新编号顺延（见 6.2 的编号说明），不抢占其它任务的编号。

| Phase | 编号 | 内容 | 优先级 |
| --- | --- | --- | --- |
| 1 | 1.1 | 外网按风险优先级排序与评级筛选 | P0 |
| 1 | 1.2 | 企业页「重点资产」与风险构成 | P0 |
| 1 | 1.3 | 三域工具对齐：排序、导出、多选批量、标签 | P0 |
| 1 | 1.4 | 规模可用性：保存视图、列配置、结构化筛选与索引 | P0 |
| 2 | 2.1 | 疑似重复建议、合并预演与可审计合并（本轮限内网 / 云） | P1 |
| 2 | 2.2 | 字段级来源与覆盖过程（本轮限内网 / 云） | P1 |
| 2 | 2.3 | 未归属治理：批量归属、建议归属、归档与保留 | P1 |
| 2 | 2.4 | 新鲜度（stale）标识与筛选 | P1 |
| 3 | 3.1 | 企业资产分析：趋势、来源构成、覆盖度 | P2 |
| 3 | 3.2 | 关系证据、人工确认 / 否定、按关系筛选 | P2 |
| 3 | 3.3 | 企业级快照与跨域导出 | P2 |
| 3 | 3.4 | Agent 查询口径与资产页统一 | P2 |

**里程碑**

- **M1（外网风险可见）**：1.1 + 1.2。做完后，打开资产页与企业页都能先看到最值得看的资产。
- **M2（三域一致 + 规模）**：1.3 + 1.4。做完后，内网 / 云不再只是“能看”，大资产量下仍然好用。
- **M3（治理与可信）**：2.1 ～ 2.4。做完后，重复、来源、归属、时效都有清晰的处置路径。
- **M4（企业视角与 Agent）**：3.1 ～ 3.4。做完后，企业页能回答“资产在怎么变、覆盖得怎么样”，Agent 与页面口径一致。

## 1. 现状 review（基线 `f4e3e5e2`）

### R1 已经做得好的（本轮直接复用，不重做）

- **三域统一对象模型**：外网 / 内网 / 云共用 `asset_refs`、`asset_owner_scopes`、观测（`asset_observations`）、关系（`asset_relations`）与统一 ingest / 候选 / 人工修正链路。
- **外网资产页完整**：总览、资产族、六类资产列表与详情、DSL 搜索、侧栏分面、CSV / JSON / XLSX 导出、截图、补全、GeoIP、来源、关联页签、治理中心。
- **证据与审计**：候选 `resolve` 带 `reason` 并落审计、批量 `resolve-batch` 逐条独立事务、人工修正白名单 + 审计；`asset_entry_scores`（迁移 `0119`）保存可解释的入口评分，`0121` 触发器在证据 / 发现变化时把评分标脏。
- **企业维度骨架**：全局企业筛选；企业详情页已有三域计数、外网类型卡、`RelationOverviewCard`（B4）、范围规则、最近扫描任务。
- **内网 / 云的查询底座**：B2 已支持 `attrs` 检索与 `last_seen / name / missing` 排序；B3 已支持详情关联与 `?ref=` 深链；C1 已修复 `unassigned` 数据源只读。
- **Agent 已有两条只读通道**：外网 `list_assets` / `get_asset_context`（`agent/tools_insert.go`），内网 / 云的 `search_asset_plane` / `get_asset_plane_item` / `get_asset_plane_overview`（`agent/asset_plane_tools.go`，按任务已批准企业 scope 读取）。

### R2 仍然不完善的地方（逐项核对代码后的结论）

1. **风险分已算出来，却“看不见顺序”。** `AttachAssetPriorities`（`db/asset_priority.go:842`）已经把每个外网资产的最高入口分挂到列表（`server/assets.go:441`）和详情（`server/assets.go:635`），但 `ParseAssetSort`（`db/assets.go:1558`）只接受 `last_seen / created_at / updated_at`，没有任何按 `priority_score` 排序或按 `priority_band` 过滤的入口。
2. **企业页没有“重点资产”。** `web/src/app/(main)/function/companies/detail/page.tsx` 只有截面计数、类型卡、关系总览、范围规则与最近任务，看不到该企业最该先看的资产。
3. **三域能力不对称。**
   - 外网：可导出（`server/assets.go:493` `exportAssets`；CSV / JSON 用 `assetExportMaxRows = 200000`，XLSX 独立使用 `assetExportXLSXMaxRows = 100000`（`server/assets_xlsx.go:14`），且 xlsx 必须带 `type` 或 `company_id`（`server/assets_xlsx.go:130`）），有单条标签、批量补全；排序键只有时间三项。
   - 内网 / 云：`NormalizeAssetPlaneSort`（`db/asset_planes.go:1188`）只接受 `last_seen / name / missing`；`server/asset_planes_api.go` 没有导出路由；写操作只有单条改归属（`PATCH .../items/{refId}/owner`）与单条修正，没有多选批量。
   - `asset_refs` 没有标签字段（`db/migrations/0109_asset_resource_planes.sql`），内网 / 云无法打标签。
4. **规模可用性未验证。**
   - 没有保存视图、没有列配置，组合筛选只能手点 URL。
   - 内网 / 云搜索里的 `attrs_json` 是**查询时计算值**（`db/asset_planes.go:794`、`:1047` 用 `to_jsonb(h) || jsonb_build_object(...)` 拼出后 `::text`），不是物理列，无法直接为它建索引；对它做 `ILIKE '%q%'` 在资产量大时只能逐行计算。
5. **合并偏手动且缺预演。** `db/asset_duplicates.go` 与 `POST /api/assets/merge`（`server/server.go:1272`，`SystemAdmin`，调用 `suncrow_merge_duplicate_assets()`）只处理历史 canonical-key 冲突的 dry-run 与一次性合并；外网 `assets` 是权威表，`asset_refs(plane='external')` 只是 `0109` 触发器 `trg_assets_external_ref` 的镜像。ingest 侧 `resolve-batch` 只支持 `promote / reject`（`batch_merge_unsupported`），没有“为什么像重复”的建议队列与合并前影响预览。
6. **字段级来源不直观。** `asset_observations` 已有来源 / 置信度 / 时间，`asset_ingest_identity.go` 内部也按 policy / priority / confidence 合并字段，但界面只看到“有哪些来源”，看不到“这个字段的当前值来自哪次观测、覆盖了谁、何时覆盖”。逐字段主张 `asset_field_claims` 只在往内网 / 云 ingest 写入（`db/asset_ingest_intranet.go:512`、`db/asset_ingest_cloud.go:597`），`finalizeConnectorTx` 对 `external` 直接返回（`db/asset_ingest_connectors.go:21`）；外网来源记录仍是 `asset_provenance`。
7. **未归属只能一条条改。** 没有批量归属，没有按网段 / AD 域 / 云租户 / 域名的归属建议；也没有归档或保留策略，过期数据与在用数据混在一起。
8. **“缺字段”不等于“变旧”。** `missing` 排序是 `has_missing DESC`，外网只有 `quality=ok|suspicious`，没有基于 `last_seen` 的新鲜度分级、列表标识与筛选。
9. **企业页只有当前截面。** 没有新增趋势、来源构成、覆盖度；无法回答“这个企业的资产在怎么增长、哪些域覆盖不足”。
10. **关系只能看，不能判断。** B3 / B4 已能展示与跳转，`links` 已返回 `confidence / source_kind / source_id / confirmed_at`，但缺 `relation_id` 与 `evidence`，不能人工确认 / 否定，也不能按关系类型筛资产。另外已确认 `AssetLinksForRef` 的关系计数与列表（`db/asset_links.go:165`、`:175`）没有 owner scope 谓词，需作为安全缺陷处理。
11. **Agent 与页面两套读取路径。** HTTP handler 与 `agent` 工具各自组装过滤 / 排序 / 脱敏；新增的 priority 排序、评级筛选、新鲜度等语义如果不统一，Agent 看到的与页面看到的会不一致。

### R3 不能假设的前提（实施前必须遵守）

- `attrs_json` 是查询时计算的 JSON 文本，不是表列；结构化筛选必须落到 `intranet_hosts` / `cloud_*` 等真实列，或先落存储列，不能对计算表达式直接建索引。
- `asset_entry_scores` 目前只覆盖**外网**入口（`AttachAssetPriorities` 以 `ar.plane='external'` 关联）；内网 / 云没有风险评分，界面不得把 `missing` 或 `last_seen` 包装成“风险分”。
- `priority_score` 可以为 `NULL`（证据不足，`priority_band='insufficient_data'`）；“未评分”不是“低分”，排序与统计都必须区分。
- 所有批量写操作沿用 `resolve-batch` 已确立的语义：逐条独立事务、如实返回部分失败、上限 100 条，不伪装整体事务。

## 2. 设计原则与硬约束

1. **追加式迁移。** 已合入的 `0109` ～ `0142` 一律不改；当前工作区新增的 `0143_asset_relation_review.sql` 也不再改写。后续迁移从 `0144` 起按仓库最新编号顺延，不跳号、不复用。新增列带默认值或可空，索引用 `IF NOT EXISTS`，不做破坏性回填。
2. **单一写入口与审计、路由分域。** 外网能力走 `AssetStore` / `AssetIngestService` 与 `/api/assets/...`；内网 / 云走 `AssetPlaneStore` 与 `/api/asset-planes/{plane}/...`（`validAssetPlane` 只接受 `intranet` / `cloud`，`db/asset_planes.go:245`）。归属、标签、合并、归档在各自域的服务层内完成单事务写入并写 `asset_scope_audit`，不新增绕过服务层直写业务表的接口。
3. **三域同一语义。** 共用一套参数规范化（排序键、方向、评级、新鲜度）与前端组件；三域共享的排序键 `last_seen` 含义完全一致，`name / missing` 与 `priority` 按域能力裁剪（不造同名不同义的选项），界面标注必须诚实（内网 / 云没有评分就不出现“风险分”）。
4. **不伪造数据。** 没有评分就显示“未评分 / 证据不足”；没有数据就显示空态；统计口径必须能由接口返回的字段复算。
5. **权限沿用既有分层。** 读 `perm.View`，写 `perm.Operate`，作用域沿用 `ownerScopeForRequest` / `concreteIngestScope` / `authorizeAssetPlaneScope`；`unassigned` 的**数据源配置**只读，未归属资产可由 `View` + `Operate / ApprovePolicy / SystemAdmin` 主体改归属；不可见资源一律 404。外网新写接口也必须从 `asset_refs.owner_scope_id` 解析作用域后过同一授权谓词，不能因既有 `/api/assets` 路由没有 scope 参数而跳过。
6. **批量可解释。** 逐条结果返回 `{ref_id, ok, error}`；部分失败不得显示“全部成功”。
7. **性能可控。** 排序 / 过滤字段全部来自白名单映射；模糊查询保持长度上限与 LIKE 转义；导出有行数上限；深分页有保护；新索引先用 `EXPLAIN` 验证再落地。
8. **前端文案国际化。** 新增文案同步 `web/src/i18n/locales/{zh-CN,fr,pt-BR,tr,vi}.json` 五套词典；状态同时用文字与颜色表达。
9. **稳定错误码。** 新参数非法返回 `400` 与固定错误码（如 `invalid_sort`、`invalid_priority_band`、`invalid_batch`），不把内部错误直接抛给用户。

## 3. Phase 1（P0）：风险优先与三域一致

### 1.1 外网：风险优先级排序与评级筛选

**目标**：让已经算出的 `asset_entry_scores` 真正参与列表排序与筛选，而不是只在详情里展示。

**现状**：`AssetPrioritySummary` 已挂在列表与详情响应（`priority` 字段），数据来自 `asset_entry_scores`（`0119`，`0121` 失效触发器）；`ParseAssetSort` 白名单只有 `last_seen / created_at / updated_at`。

**接口契约（扩展 `GET /api/assets`）**

- `sort` 白名单增加 `priority`；`priority` 只支持 `order=desc`（默认），传 `order=asc` 返回 `400 invalid_order`，不提供“低分优先”。理由：`AttachAssetPriorities` 的全序（分数优先、`NULL` 最后、`stale` 仅同分降权）只对降序定义；机械反转会让 `NULL` 跑到最前、`stale` 反而升权，产生两套口径。其余既有排序键仍支持 `asc / desc`。
- 排序语义 = 该资产**最高入口分**，必须与 `AttachAssetPriorities`（`db/asset_priority.go:842`）的取舍顺序逐项一致，`sort=priority` 的完整 `ORDER BY` 为：`(priority_score IS NULL) ASC`、`priority_score DESC NULLS LAST`、`(有效 score_status = 'stale') ASC`、`scored_at DESC`、`score_id DESC`，最外层追加 `assets.id DESC` 保证分页稳定。即**分数优先，`stale` 只是同分时的降权**，不是“过期分一律排在新鲜分之后”。`NULL` 永远在已评分资产之后。
- 列表已经返回的 `priority` 摘要就是这一条“最高入口分”：排序、`priority_band` 过滤、企业页 Top 必须复用同一套取舍与同一份摘要，不得各自实现。
- 核实备注：`AttachAssetPriorities` 只把证据超过 30 天映射为 `stale`，`recompute_pending` / `error` 会原样出参。评分徽标必须按 `score_status` 展示状态，不能把待重算 / 出错的分数当成当前分；已定案（见第 10 节）：不对 `recompute_pending` / `error` 降权，保持与摘要一致并在 UI 明示。
- 新增 `priority_band` 过滤，匹配的是该资产**最高入口分**的评级：`critical | high | normal | low | insufficient_data`（单个值，白名单校验，非法返回 `400 invalid_priority_band`）；`insufficient_data` 只匹配“最高入口分存在但证据不足”的资产，**从未评分的资产**用 `scored=false`（`scored=true|false`，白名单）单独表达，二者不混用。
- **既有列表不是正交组合，新增过滤必须是正交的**：`parseAssetListQuery` / `queryAssetList`（`server/assets.go:355`、`:394`）是一个优先级 `switch` 分支：`quality` 非空 → `quality` 分支（**此时 `dsl` 被静默忽略**）；否则 `dsl` 非空 → `dsl`（`unassigned` 时走 `QueryDSLUnassignedSorted`，否则走 `QueryDSLForCompanySorted`，`taskID / companyID` 为 0 时不过滤）；否则 `unassigned` → `unassigned` 分支（**`task_id` 被忽略**）；否则 `companyID>0` → `company` 分支（`task_id` 被忽略）；否则 `taskID>0` → `task` 分支；否则默认按 `type`，**`type` 为空时强制 `root_domain`**。`unassigned` 与 `company_id` 同时出现已返回 400。本轮**不改变**这些既有分支优先级与互斥行为（避免回归现有前端调用），但新参数 `priority_band / scored / tag / freshness / archived` 必须对**所有分支**生效：抽成共享 `assetListFilter`（生成 `WHERE` 谓词 + 参数）注入 7 个读取分支（`QueryByTypeSorted / QueryByCompanySorted / QueryByTaskSorted / QueryUnassignedSorted / QueryByQualitySorted / QueryDSLForCompanySorted / QueryDSLUnassignedSorted`）与对应 `Count*`；禁止只在 handler 外层过滤或只改默认分支。`count / total` 与列表共用同一过滤谓词，不受排序影响。
- 实现方式：`AssetSort.orderByClause()`（`db/assets.go:1583`）是当前唯一排序生成器（`<column> DESC, id DESC`），`pageClauseSorted` 在每条 `Query*Sorted` 自己的 SQL 末尾追加 `ORDER BY ... LIMIT ... OFFSET ...`（**不是**先取页再在外层排序）；`assetSelectCols`（`:1929`）已以 `FROM assets` 结尾，所以优先级排序 / 过滤需要共享的 `LEFT JOIN LATERAL (SELECT es.* FROM asset_entry_scores es JOIN asset_refs ar ON ar.id=es.asset_ref_id AND ar.plane='external' WHERE ar.local_id=assets.id ORDER BY es.priority_score IS NULL, es.priority_score DESC NULLS LAST, (CASE WHEN es.evidence_updated_at IS NULL OR es.evidence_updated_at < now() - interval '30 days' THEN 'stale' ELSE es.score_status END = 'stale'), es.scored_at DESC, es.score_id DESC LIMIT 1) pri ON TRUE` 片段追加在 `assetSelectCols` 与 `WHERE` 之间，并把 `pri.priority_score / pri.priority_band / 上述 stale 表达式 / pri.scored_at / pri.score_id` 用于 `ORDER BY` 与 `priority_band / scored` 谓词；`scored=true` 即 `pri.asset_ref_id IS NOT NULL`（`EXISTS`），`scored=false` 即 `pri.asset_ref_id IS NULL`（`NOT EXISTS`）。`stale` 是**查询时表达式**（`evidence_updated_at IS NULL OR < now()-30d`），不是 `score_status` 列值，SQL 必须逐字复用 `AttachAssetPriorities`（`db/asset_priority.go:858`）的同一 CASE，不能读列直接判 `stale`。`ar.plane='external'` 与 `ar.local_id` 的对应由 `trg_assets_external_ref` 保证（`uq_asset_refs_local` 为 `(plane, kind, local_id) WHERE local_id IS NOT NULL`，只按 `(plane, local_id)` 查不能直接用该唯一索引）；2.3 落地后在同一 `assetListFilter` 内追加 `archived_at IS NULL`（外网经同一条 `ar` join；2.1 的 `merged_into_ref_id` 只用于内网 / 云），禁止各处各写一份。**1.1 实施时已用 `EXPLAIN` 核实不需要新增索引**：部署库上 LATERAL 走既有 `uq_asset_refs_local`（`(plane, kind, local_id)`）与 `asset_entry_scores(asset_ref_id, entry_kind, entry_key)` 唯一索引，每个资产候选约 2 行、内层只做小排序；`idx_asset_entry_scores_rank` / `idx_asset_entry_scores_band` 是全局排序索引，服务不了“每个资产取最高入口分”的 LATERAL，而再加一个同前缀的复合索引没有收益。因此**不创建候选迁移 `0138_asset_entry_score_ref_index.sql`**，后续迁移号按 6.2 规则整体前移一位（`0138` ～ `0144`）。若后续上万级资产 `EXPLAIN (ANALYZE, BUFFERS)` 显示耗时不可接受，再评估写时维护的汇总列（本轮不做）。

**前端**

- `asset-sort-select.tsx` 增加“风险优先级”选项（按 plane 能力裁剪）；`priority` 在 UI 上只提供“分数从高到低”，不暴露升序切换（API 对 `sort=priority&order=asc` 返回 400）。`assets/page.tsx` 继续用 URL 持久化 `sort / order`，切换即 `setPage(0)`。
- 侧栏 `asset-facet-filter.tsx` 增加“风险评级”分组（critical / high / normal / low / 证据不足 / 未评分），显示各档计数；选中项进入 URL。
- 列表行与详情顶部展示评级徽标与分数；`insufficient_data` 与未评分分别有明确文案，不显示 0 分。

**验收**

- `sort=priority` 在有评分、无评分、混合数据下降序顺序正确；`NULL` 永远最后；同分稳定；`order=asc` 返回 `400 invalid_order`；其它排序键的 `asc / desc` 行为不变。
- `priority_band` 单值与非法值行为正确；与 DSL、类型、企业筛选、`task_id`、`unassigned` 组合时在 `switch` 的**每一个**分支上都生效；既有 `quality + dsl` 同时传时行为与基线一致（不回归）。
- Go 单测覆盖排序白名单、评级白名单、NULL 语义、`stale` 表达式与 `AttachAssetPriorities` 逐条一致、7 个 `Query*Sorted` 分支 × 新过滤条件；Web `tsc / biome / next build` 通过；五套 i18n 对齐。

### 1.2 企业页：重点资产与风险构成

**目标**：企业详情页从“数一数有多少资产”升级为“先看哪些资产最值得看”。

**现状**：`companies/detail/page.tsx` 有计数卡、类型卡、`RelationOverviewCard`、范围规则、最近扫描任务；没有 Top 资产，也没有风险构成。

**新增接口 `GET /api/companies/{id}/risk-assets?limit=10`**

- 权限：`perm.View`，与 `GET /api/companies/{id}`（`server/assets.go:180` `getCompany`）同口径：仅校验企业存在，不存在返回 404；当前架构**没有企业级 ACL**（`server/asset_planes_api.go:24` 注释已写明），因此不宣称“跨企业不可见”，也不为本接口单独发明一套企业 ACL。`limit` 上限 50。
- 返回按资源域分组，且明确标注能力差异：

```json
{
  "company_id": 3,
  "external": {
    "scored": true,
    "total_scored": 42,
    "bands": { "critical": 1, "high": 4, "normal": 20, "low": 10, "insufficient_data": 7, "unscored": 215 },
    "top": [
      { "asset_id": 12, "name": "…", "type": "app", "priority_score": 88.5, "priority_band": "critical", "entry_kind": "web_endpoint", "scored_at": "…" }
    ]
  },
  "intranet": { "scored": false, "top_gaps": [{ "ref_id": 9, "name": "…", "kind": "host", "missing_fields": ["os", "mac"] }] },
  "cloud": { "scored": false, "top_gaps": [] }
}
```

- 统计口径：`bands / unscored / total` 均以**每个资产的最高入口分**为单位（与列表 `priority` 字段一致），不是入口级计数；另返回 `total` 便于对账。外网 Top 按 1.1 的同一全序取前 N（分数优先，`stale` 仅同分降权），每条附带 `score_status`，`stale / recompute_pending / error` 必须显式标注；`scored: true` 只表示该域存在评分数据，不代表全部资产都已评分。内网 / 云没有评分，只返回“信息缺口最大”的条目并标注 `scored: false`，字段名不叫 score。2.3 归档落地后，本接口的全部计数与 Top 默认排除 `archived_at IS NOT NULL`；P1 落地前无归档列，按全量统计。
- Top 范围：`top` 只包含**已生成评分记录**的外网资产（含 `insufficient_data`），从未评分的资产不会出现在重点资产中；`unscored` 仅在风险构成里单列数量。`total_scored` 等于有评分记录的资产数，`total` 为企业外网资产总数，`bands` 六档之和等于 `total`。内网 / 云按缺失字段数量降序、`last_seen` 倒序、`ref_id` 倒序取前 N；企业尚未建立内网 / 云归属范围时返回空数组而不是报错。

**前端（企业详情页）**

- 新增「重点资产」卡片：三域分段（外网 / 内网 / 云），外网显示评级徽标 + 分数 + 入口类型，内网 / 云显示缺口字段；点击跳转 `/function/assets?plane=external&ref=…` 或内网 / 云面板的 `?ref=` 深链并自动打开详情 Sheet。
- 新增「风险构成」横向堆叠条：只统计外网已评分资产，未评分单独列出数量，不并入任何评级。
- 空态：没有评分数据时显示“尚无评分数据（由入口优先级评分任务生成）”，不显示 0 分或空图。

**验收**

- 企业页数字与 `GET /api/assets?company_id=…&sort=priority`、`priority_band` 筛选结果一致。
- 点击 Top 资产能定位到对应域详情；企业不存在返回 404、无 `View` 权限按框架返回 403；无评分企业显示空态。

### 1.3 三域工具对齐：排序、导出、多选批量、标签

**目标**：内网 / 云不止“能查”，而是和外网拥有同一套日常操作；同时补齐外网缺的批量能力。

**现状**：外网有导出（`exportAssets`，`server/assets.go:493`：CSV / JSON 用 `assetExportMaxRows = 200000`，XLSX 独立用 `assetExportXLSXMaxRows = 100000`（`server/assets_xlsx.go:14`），且 xlsx 必须带 `type` 或 `company_id`（`:130`）；每页 500、超限响应头 `X-Suncrow-Truncated: 1`）、单条标签（`assets.tags` + GIN 索引 `idx_assets_tags`，`UpdateAssetTags`）、批量补全；但外网 UI 的 `AssetSortSelect` 没有传 `order / onOrderChange`，无法切换方向（服务端 `ParseAssetSort` 已支持 `order`）。内网 / 云只有 `last_seen / name / missing` 排序（UI 带方向切换）、单条改归属 / 修正；没有导出与多选批量；`asset_refs` 没有标签列。

#### (1) 排序语义对齐

- 共享语义是 `last_seen`（三域默认，最近发现）。`name`、`missing`（`has_missing DESC`，缺字段优先）是内网 / 云专有：`assets` 没有统一的 `name` 列，也没有 `missing_fields` 概念（只有 `quality=ok|suspicious`），**外网不强行补齐 `name / missing`**，避免造出同名不同义的选项；外网新增的只有 1.1 的 `priority`。
- 外网前端补齐方向切换：`assets/page.tsx` 给 `AssetSortSelect` 传 `order / onOrderChange`（服务端与 URL 持久化已支持），与内网 / 云一致；`priority` 除外（只降序）。
- 内网 / 云保持现有三项，**不新增 `risk` 别名**（没有评分就不伪装）。`AssetSortSelect` 继续按 `keys` 能力裁剪，不新增 `plane` 专用分支。

#### (2) 导出

- **路由分域**：外网扩展现有 `GET /api/assets/export` 的筛选 / 排序参数（不新建外网 `{plane}` 导出路由，`validAssetPlane` 不接受 `external`）；内网 / 云新增 `GET /api/asset-planes/{plane}/items/export?format=csv|json|xlsx`，复用列表的全部筛选 / 排序 / 作用域参数；权限与作用域校验与列表完全相同（`ownerScopeForRequest`，含 `unassigned` 的更高权限要求）。
- **上限按格式写清，本轮不统一**：CSV / JSON 用 `assetExportMaxRows = 200000`（`server/assets.go:482`），XLSX 用 `assetExportXLSXMaxRows = 100000`（`server/assets_xlsx.go:14`）；内网 / 云沿用同一对常量，不擅自把 XLSX 提到 200000。超限响应头 `X-Suncrow-Truncated: 1`（沿用现有约定，不新造响应头）；前端提示“已截断，请缩小筛选范围”。若未来要把 XLSX 统一到 200000，另立任务并先评估 excelize 整本工作簿的内存占用。
- **格式与 XLSX 约束**：外网既有 `format` 白名单 `csv | json | xlsx`，缺省 `csv`，非法返回 `400`（`server/assets.go:505`）；内网 / 云沿用同一白名单与缺省值。外网维持 `type` 或 `company_id` 必填（`server/assets_xlsx.go:130`）；内网 / 云按 `type` 参数（与列表同名字段，值即 `kind`：`host / ad_domain / identity / service / app / endpoint / aad_tenant / identity_principal / app_sp / device`）分 sheet，未传 `type` 时每个 kind 一个 sheet；接口参数名统一用 `type`，sheet 名用 kind，不新增 `kind` 参数别名。CSV / JSON 按 `assetExportPageSize = 500` 循环“分页查询 → 写出”，内网 / 云导出在同一只读事务（`REPEATABLE READ`）内完成，避免分页期间并发写导致漏行 / 重行；外网沿用现有 offset 分页实现（已知限制，本轮不改）。XLSX 在 100000 行上限内接受整本工作簿内存成本，不宣称流式。
- 列 = 列表可见列 + `fields / structured` 中白名单的常用字段，扁平化输出；敏感值沿用 `redactAssetPlaneDetail` / `RedactJSONValue`，不导出截图、凭证、原始 artifact。实现放在 `AssetPlaneStore` 的分页查询 + 响应写出，不长时间占用单个 `rows`。

#### (3) 多选批量：归属与标签

- 前端：内网 / 云 / 外网列表表头复选框 + 行选择 + 已选计数条；批量操作 = 「批量归属」「添加标签」「移除标签」。
- 批量语义：逐条独立事务、≤100 条，返回每条 `{ref_id, ok, error_code, error}`（与 `resolve-batch` 的 `batchItemResult` 字段风格一致；外网用 `asset_id`）；整体参数校验失败返回 400；不提供批量硬删除。
- **批量归属（内网 / 云）**：`POST /api/asset-planes/{plane}/items/batch/owner`，body `{ "ref_ids": [1,2], "company_id": 3 }`；`perm.Operate`。当前作用域沿用 `ownerScopeForRequest`（与既有单条 `PATCH .../items/{refId}/owner` 一致：`unassigned` 作用域允许持有 `View` + `Operate / ApprovePolicy / SystemAdmin` 的用户操作，并非“unassigned 一律不可写”，见 `authorizeAssetPlaneScope`）；目标约束与单条接口一致：内网 / 云目标必须是真实 `company`（`all` 拒绝，需通过 `requireIntranetCompanyScope` / `requireCloudCompanyScope`）。逐条复用 `ReassignOwner`；单条接口返回整条 detail，批量只回状态。
- **外网归属模型（外网批量归属的前置设计）**：`POST /api/assets/batch/owner`，body `{ "asset_ids": [...], "company_id": 3, "reason": "…" }`；`perm.Operate`，`reason` 必填。**本轮目标只允许真实 `company`**：`company_id` 必须存在且对应 `asset_owner_scopes(kind='company', company_id=$1)`；**不提供迁回 `unassigned`**（`company_source='explicit'` 且 `company_id IS NULL` 的语义未定义，内网 / 云单条接口也要求真实 company；若以后要“取消归属”另立方案）。**归属权威 = `asset_refs.owner_scope_id`**（访问过滤统一以它为准），单条资产在一个事务内执行：(1) `FOR UPDATE` 锁 `assets` 与对应 external `asset_refs`；(2) 写 `assets.company_id` 与 `company_source='explicit'`——`RecomputeAttribution` 只重置 `company_source='scope'` 的行（`db/companies.go:530`），显式归属不会回退；(3) 经 `trg_assets_external_ref` 或显式 UPDATE 同步 `asset_refs.owner_scope_id`；(4) 调三域共用的 `syncRefOwnerScopeTx`（见下），把该 ref 下所有带 `owner_scope_id` 的关联行改为目标 scope：当前实际需要同步的是 `asset_observations`、`asset_identifiers`、`asset_field_claims` 与 `asset_relations`（关系行规则见下），清单以 `information_schema.columns` 枚举 + 单测锁定；**`asset_entry_scores` 没有 `owner_scope_id` 列（`0119`：`score_id / asset_ref_id / entry_kind / entry_key / priority_score …`），不在同步范围**；`asset_scope_audit.from_owner_scope_id / to_owner_scope_id` 是历史记录，不回改；`asset_candidates / asset_ingest_items / asset_ingest_snapshots / asset_plane_sources` 等若有该 ref 的行一并纳入枚举结果；(5) `asset_relations`：只处理 `from_ref_id` 或 `to_ref_id` 为该 ref 的行——两端都在本次移动集合内则把 `owner_scope_id` 改为目标 scope；只有一端在移动集合内（另一端仍在别的 scope）则**删除**并计入 `dropped_relations`（与 `applyPlaneOwnerMoveTx`（`db/asset_planes.go:2288`）同规则，保证终态关系两端 scope 一致）；(6) 写 `asset_scope_audit`（action=`asset_owner_reassign`，detail 含 before/after、`dropped_relations` 与 reason）。`RecomputeAttribution`（`db/companies.go:505`）在改完 `assets.company_id` 后也必须对受影响行调用同一个 `syncRefOwnerScopeTx`，不能只依赖触发器同步 `asset_refs` 一行。现有外网没有单条改归属接口，这是新增能力，不是“补齐对齐”。
- **既有缺陷（前置修复）：内网 / 云 `ReassignOwner` 的 `applyPlaneOwnerMoveTx` 只同步了 `asset_refs`、对象表、`intranet_host_addresses`、`host_directory_bindings`、`asset_observations` 与 `asset_relations`，没有同步 `asset_identifiers.owner_scope_id` 与 `asset_field_claims.owner_scope_id`**（`db/asset_planes.go:2288`，全仓无其它写路径或触发器补这两张表）。后果：`uq_asset_identifiers_stable` 以 `owner_scope_id` 开头，旧 scope 残留的 stable identifier 会让新 scope 的同一标识符写入不冲突也不可见，`idx_asset_field_claims_scope_ref` 按 scope 的查询会漏。因此 `syncRefOwnerScopeTx` 必须三域共用，并在批量归属前先把 `applyPlaneOwnerMoveTx` 接到它（`asset_identifiers`、`asset_field_claims` 及其它枚举到的带 `owner_scope_id` 子表一并改），以单测锁定归属前后各子表 `owner_scope_id` 一致。
- **标签**：对外语义统一，**分域存储**，不强并两套库：
  - 外网沿用 `assets.tags TEXT[]` + `idx_assets_tags` GIN 索引；把 `UpdateAssetTags` 的规范化抽成共享 service，并在该写路径补写 `asset_scope_audit`（action=`asset_tags`，记录 actor 与 before/after；现状未写）。
  - 内网 / 云新增迁移 `0138_asset_ref_tags.sql`：`ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}'` + GIN 索引 `idx_asset_refs_tags`（只服务内网 / 云）。内网 / 云不另设单条标签接口，批量接口传 1 个 `ref_id` 即单条写入（3.2 的关系审核同理走关系 id）。
  - 批量接口：内网 / 云 `POST /api/asset-planes/{plane}/items/batch/tags`，body `{ "ref_ids": [...], "add": ["web"], "remove": ["old"] }`；外网 `POST /api/assets/batch/tags`，body `{ "asset_ids": [...], "add": ["web"], "remove": ["old"] }`。规范化放 service 层：单资产最多 20 个标签、单标签 ≤32 字符、去首尾空白、大小写不敏感去重并保留首次写法；规范化只约束新写入，历史超限标签原样返回但写入时对最终集合校验、超限返回 `400 invalid_tags`；写 `asset_scope_audit`（内网 / 云 action=`asset_plane_tags`，外网 action=`asset_tags`）。
  - 列表参数 `tag=`：外网查 `assets.tags @> ARRAY[$1]`，内网 / 云查 `asset_refs.tags @> ARRAY[$1]`；返回 `tags` 字段；侧栏增加标签分组。
  - 两套标签存储的合并留给后续独立评估（需迁移外网读写路径），本轮不做。

**验收**

- 外网方向切换与内网 / 云一致，`priority` 不提供升序；非法 `sort / order / tag` 返回 400。
- 内网 / 云导出：CSV / JSON 超过 200000、XLSX 超过 100000 分别出现 `X-Suncrow-Truncated: 1`；xlsx 规则（外网需 `type` 或 `company_id`、内网 / 云按 `type` 参数分 sheet，sheet 名用 kind）正确；行数、列、脱敏正确；导出筛选与列表同参数同结果。
- 批量归属与标签：全成功、部分失败、超 100 条、无权限、非法目标（`all`、不存在企业、内网 / 云目标非 company、外网目标为 unassigned 或不存在）均按契约表现；外网批量归属后 `company_source='explicit'` 在 `RecomputeAttribution` 后不回退，`assets / asset_refs` 与 `asset_observations / asset_identifiers / asset_field_claims` 等全部 `owner_scope_id` 子表 scope 一致，跨 scope 关系按规则清理并计入 `dropped_relations`；内网 / 云 `ReassignOwner` 后 `asset_identifiers / asset_field_claims` 的 `owner_scope_id` 同步为新 scope（回归既有缺陷）；审计可查；标签筛选命中。

### 1.4 规模可用性：保存视图、列配置、结构化筛选与索引

**目标**：资产量大时，筛选组合可复用、表格可定制、热点筛选不退化。

**现状**：筛选状态只在 URL；无列配置；内网 / 云 `attrs_json` 为查询时计算文本（`db/asset_planes.go:794`、`:1047`），`ILIKE '%q%'` 无法走索引。

#### (1) 保存视图

- 新迁移 `0139_asset_saved_views.sql`：

```sql
CREATE TABLE IF NOT EXISTS asset_saved_views (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plane       TEXT NOT NULL CHECK (plane IN ('external','intranet','cloud')),
    name        TEXT NOT NULL,
    query_json  JSONB NOT NULL DEFAULT '{}',
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, plane, name)
);
CREATE INDEX IF NOT EXISTS idx_asset_saved_views_user_plane
    ON asset_saved_views(user_id, plane, updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_saved_views_default
    ON asset_saved_views(user_id, plane) WHERE is_default;
```

- 接口：`GET /api/asset-views?plane=external|intranet|cloud`（只返回当前登录用户自己的视图；`plane` 必填，缺省或非法返回 `400 invalid_plane`）、`POST /api/asset-views`（body 含 `plane / name / query_json / is_default`）、`PATCH /api/asset-views/{id}`（只允许改 `name / query_json / is_default`，`plane / user_id` 不可改）、`DELETE /api/asset-views/{id}`；读 `perm.View`，写 `perm.Operate`；`user_id` 只取自当前登录主体（`users.id`，`REFERENCES users(id) ON DELETE CASCADE` 与 `0029` 个人会话 / `0048` 个人绑定同口径——个人视图属于个人配置，用户删除后随之清理，不做审计类 `SET NULL`），任何接口参数都不能指定 `user_id`，他人视图按不存在返回 `404`。
- **本轮不做跨用户共享**：当前架构没有企业级 ACL（`server/asset_planes_api.go:24`），“同企业共享”没有可执行的边界；待企业 ACL 落地后再单独评估 `shared`，现在不预埋一个名不副实的字段。
- `query_json` 服务端按白名单键校验，且只接受当时已上线的参数（Phase 1：`dsl / type / sort / order / priority_band / scored / tag / quality / 侧栏分面键 / visible_columns`；`freshness` 等后续阶段的键在上线后再加入白名单，不预先接受未知键）；不存任意 JSON。`visible_columns` 只影响前端列显示、不参与 SQL 过滤，它与筛选键分开校验（值限定为对应 plane 的列白名单）。`name` ≤40 字符，单用户单 plane ≤30 个视图。
- 前端：资产页工具栏「视图」下拉（保存当前筛选、应用、重命名、删除、设为默认）；应用后写入 URL，保持可分享链接本身（分享的是 URL，不引入共享视图记录）。

#### (2) 列配置

- 每域维护列白名单（`id / name / type / secondary / scope / domain / source / tags / last_seen / priority / missing_fields …`），`visible_columns` 存入视图的 `query_json`，未保存时放 `localStorage` 作为该域默认。
- 表头菜单勾选显示 / 隐藏，至少保留 1 列；外网与资源域面板共用同一组件。

#### (3) 结构化筛选（基于真实列，不基于计算表达式）

- 侧栏增加常用字段的精确 / 枚举筛选，键取自真实列：内网主机 `operating_system`、`join_state`（CHECK `ad_domain | entra_hybrid | entra_joined | entra_registered | workgroup | standalone | unknown`）、`workgroup_name`、`hostname`、`fqdn`、`missing_fields`（`TEXT[]`，包含某缺失字段用 `@>` / `ANY`），IP 精确匹配走 `intranet_host_addresses.ip_address`（`INET`）；云 `tenant_id`、`service_provider`、`cloud_environment`、`sync_status` 是 **`cloud_tenants` 的列**，`cloud_identities / cloud_applications / cloud_devices` 没有这几列，筛选时经 `cloud_tenant_ref_id` join `cloud_tenants` 取（或只在 `aad_tenant` kind 直接取），`sync_status` 取值以 `0130` 改后的 CHECK 为准（`ready | syncing | stale | error | configured_not_synced | deleted`）；外网 `priority_band`、`scored`、`type`、`quality`、`tag`。
- 服务端实现：内网 / 云把结构化键映射到 `intranet_hosts` / `cloud_*` 的真实列，参数化精确匹配；**不新增**对查询时计算的 `attrs_json` 做模糊匹配。
- 索引：现有 `intranet_hosts(owner_scope_id, status, join_state)`、`(owner_scope_id, lower(hostname))`、`(owner_scope_id, lower(fqdn))`、`GIN(critical_roles)` 已覆盖部分筛选；先用 `EXPLAIN (ANALYZE, BUFFERS)` 在测试企业数据上验证，再在 `0140_asset_plane_filter_indexes.sql` 中只添加确有收益的索引（候选：`intranet_hosts(owner_scope_id, operating_system)`、`intranet_hosts USING GIN(missing_fields)`、`cloud_tenants(owner_scope_id, service_provider / cloud_environment / sync_status)` 中实际被筛的列）；**若验证无收益则不加**，不囤积无用索引。
- 自由文本搜索保留，但保持 200 rune 上限与 LIKE 转义；只有在慢查询数据证明必要时，才评估把 `attrs` 摘要落成存储列（本轮不做）。
- 深分页保护：`offset` 上限（如 10,000）超出返回 `400 offset_limit_exceeded`，提示缩小筛选或导出。

**验收**

- 保存 / 应用 / 重命名 / 删除 / 设为默认视图可用；只能看到并修改自己的视图；刷新后一致；非法 `query_json` 键被拒绝。
- 列配置对三域生效且刷新记忆；至少保留 1 列。
- 结构化筛选结果与直接查询真实列一致；`EXPLAIN` 记录留档；深分页保护生效。

## 4. Phase 2（P1）：治理与可信

### 2.1 疑似重复建议、合并预演与可审计合并（本轮限内网 / 云）

**目标**：从“靠人发现重复、直接执行合并”升级为“规则给出高置信建议 → 预演影响 → 单条确认合并 → 全程可审计”。**本轮 ref→ref 合并只覆盖 `intranet` / `cloud`**；外网不在本轮合并范围内。

**现状**：`db/asset_duplicates.go` 只处理历史 canonical-key 冲突（`GET /api/assets/duplicates` 与 `POST /api/assets/merge`，`server/server.go:1272`，`SystemAdmin`，调用 `suncrow_merge_duplicate_assets()`）。该函数直接对 `assets` 做 UPDATE / DELETE 合并，而外网 `asset_refs(plane='external')` 只是 `0109` 触发器 `trg_assets_external_ref` 的镜像，**不是**外网资产的权威存储；外网 `assets` 还被 `asset_provenance`、`scan_imports`、`page_monitors`、`asset_collection`、postex 等多张表以 `assets(id)` 直接引用。`AssetIngestService` 已有候选决议 `merge` 动作（`db/asset_ingest_admin.go:486`），但它只是**把候选携带的字段 / 证据并入一个已存在的 ref**，不是把两个已存在资产合并；`resolve-batch` 只接受 `promote / reject`（`batch_merge_unsupported`）。内网 / 云跨来源的疑似同一实体既没有建议队列，也没有 ref→ref 的合并预演。另：`asset_candidates.state` 已包含 `merged`、`resolved_ref_id`；`asset_candidates.kind` 是资产类型（host / app / …），不是候选种类，候选种类编码在 `candidate_key` 前缀（现有 `candidate:` / `conflict:`）。

**范围决定**

- 本轮只新增内网 / 云的 `/api/asset-planes/{plane}/merge-preview` 与 `.../merge`；`validAssetPlane` 不接受 `external`，不为其破例。
- 外网重复治理保持既有 `GET /api/assets/duplicates` + `POST /api/assets/merge`（`SystemAdmin`）；治理中心保留该入口与权限说明，不套用 ref→ref 合并流程。
- 如果后续要给外网做单条可审计合并，必须另立方案：以 `assets` 为权威合并主记录，同时重绑 `assets(id)` 与 `asset_refs(id)` 两套引用图以及触发器镜像；本轮不设计也不预留外网 `merged_into_ref_id` 语义。

**设计（内网 / 云）**

- **建议只写候选，不自动合并**：以 `candidate_key = "candidate:duplicate_suspect:<rule>:<hash(payload)>"` 写入 `state='pending'` 候选，`evidence` 带规则名、双方 `ref_id`、关键字段摘要与置信度（复用 `upsertCandidateTx` 的 `证据 ||` 合并语义）。首版只收高置信、可解释的规则（阈值与白名单固化在 `assetplane` 包，实施时逐条评审）：
  - 同 IP + 同端口来自不同来源（内网主机 / 服务）；
  - 同一云资源 ID（tenant_id / app id / device id / object id）来自不同来源；
  - 同一 AD 对象（objectGUID / objectSID / UPN）来自不同来源；
  - 同主机名 / FQDN 规范化后相同且有共同稳定标识（MAC、证书或 SID 之一）的内网主机。
- **合并预演**：`POST /api/asset-planes/{plane}/merge-preview`，body `{ "source_ref_id": 9, "target_ref_id": 12 }`，`perm.View`（只读）；返回：
  - **递归引用盘点（fail-closed）**：用 `information_schema` + `pg_constraint` 现场枚举，起点是全部外键指向 `asset_refs(id)` 的列，再递归枚举指向这些对象表的二级外键（例如 `host_directory_bindings.host_ref_id → intranet_hosts(ref_id)`、`intranet_host_addresses.host_ref_id`、`cloud_*` 的 tenant / identity 从属列）。按当前迁移直接 FK 指向 `asset_refs(id)` 的表为 25 张（`ad_acl_entries`、`ad_domains`、`ad_forests`、`asset_candidates.resolved_ref_id`、`asset_entry_scores`、`asset_field_claims`、`asset_identifiers`、`asset_ingest_items.asset_ref_id`、`asset_observations`、`asset_relations`、`asset_scope_audit.entity_ref_id`、`cloud_applications`、`cloud_devices`、`cloud_identities`、`cloud_tenants`、`exploration_asset_refs`、`finding_asset_refs`、`intranet_apps`、`intranet_endpoints`、`intranet_hosts`、`intranet_identities`、`intranet_services`、`resource_ref_assets`、`scan_import_items.asset_ref_id`、`task_asset_refs`），连同二级外键超过 30 张；清单以现场枚举为准，不写成常量。枚举结果必须与代码内的“表处理器注册表”一一匹配；出现未注册形态的表时 preview 返回 `unsupported_table` 并禁止合并，不靠通用 `UPDATE` 猜。
  - 每张表返回：形态分类（引用表 / 以 `ref_id` 为主键的对象表 / 审计类）、将重绑的行数、将因唯一键冲突合并或丢弃的行数、字段冲突（source 值 / target 值 / 按 `fieldClaimOutranks` 给出的建议胜者）、会成为自环或重复的关系、删除或标记 `superseded` 的行数。
  - 不可合并原因：跨 plane、跨 `owner_scope_id`、源 / 目标相同、**source 已被合并**、目标合并链成环或末端无效、任一方已归档、任一方不存在或不在请求作用域内、两对象 kind 不一致、存在未注册的引用表。
- **合并执行**：`POST /api/asset-planes/{plane}/merge`，body `{ "source_ref_id": 9, "target_ref_id": 12, "field_choices": {...}, "reason": "…" }`；`perm.Operate`、同 plane、同 `owner_scope_id`、`reason` 必填（≤500 字符）。单事务，先 `FOR UPDATE` 锁两端：
  1. 解析目标链：source 必须满足 `merged_into_ref_id IS NULL`（否则 `source_already_merged`）；若目标已是 tombstone（`merged_into_ref_id` 非空），沿链解析到最终根，发现环、链上出现 source 或末端无效时拒绝；后续步骤一律以最终根为 target。
  2. **按表形态执行，不做全库 generic rebind**：
     - 以 `ref_id` 为主键的对象表（`intranet_hosts / intranet_services / intranet_apps / intranet_endpoints / intranet_identities`、`cloud_tenants / cloud_applications / cloud_devices / cloud_identities`、`ad_domains / ad_forests` 等）：两端同 kind；目标对象存在时按字段策略（目标优先，`field_choices` 可覆盖标量）合并 source 行并删除 source 行；目标对象缺失时把 source 行的 `ref_id` 改到 target（无主键冲突才允许）。先把引用该对象的二级外键（`host_directory_bindings.host_ref_id` 等）重绑到 target，再删 source 对象行，执行顺序按依赖图子表优先。
     - 引用表（`asset_observations`、`asset_relations`、`asset_identifiers`、`asset_field_claims`、`asset_entry_scores`、`finding_asset_refs`、`task_asset_refs`、`resource_ref_assets`、`scan_import_items.asset_ref_id`、`asset_candidates.resolved_ref_id`、`asset_ingest_items.asset_ref_id` 等）：无冲突直接重绑；有唯一键冲突按下列规则合并或去重后删 source 行。
     - 审计 / 历史表（`asset_scope_audit.entity_ref_id`）：**保留原 source 指向**，因为 source 行不物理删除；合并动作另写一条 `asset_merge` 审计记录，不改写历史审计。
  3. **唯一键与内容冲突规则（逐表注册，不靠数据库报错兜底）**：
     - `asset_observations UNIQUE(asset_ref_id, source_kind, source_id, method)`：合并为一行，`first_seen` 取更早、`last_seen` 取更晚、`confidence` 取更高、`evidence` 做 JSON 合并。
     - `asset_relations UNIQUE(from_ref_id, to_ref_id, relation_kind, source_kind, source_id)`：`from_ref_id` / `to_ref_id` 两端都重写；重写后 `from=to` 的自环删除；与目标已有关系重复时合并证据并取 `confidence` 更高、`first_seen` 更早、`last_seen` 更晚；`confirmed_at` 取较早的非空值，3.2 的 `review_state` 合并优先级 `rejected > confirmed > unreviewed`（`reviewed_at` 取较新、`reviewed_by / review_reason` 随胜出的结论）。
     - `asset_identifiers` 的 stable 唯一索引 `(owner_scope_id, plane, kind, namespace, scope_key, value_key) WHERE strength='stable' AND status='active'`：冲突时保留 target，source 行标 `superseded`（或按注册表定为删除，实施时固定并写进单测），不得让唯一索引报错。
     - `asset_field_claims` 主键 `(asset_ref_id, field_key, source_kind, source_id)`：同键冲突按 `fieldClaimOutranks` 保留胜者、删除败者；全部重绑后用 `loadFieldClaimsTx` / `projectFieldClaims` 重新投影 target 的业务字段（含 `set_union` / `snapshot_set` 折叠），不手工拼字段。
     - `asset_entry_scores UNIQUE(asset_ref_id, entry_kind, entry_key)`：同键保留按 `AttachAssetPriorities` 全序更优的一行；合并后把 target 的缺失字段（如 `recomputeHostMissing`）与评分重新计算或标脏，不保留指向 source 的过期摘要。
     - `finding_asset_refs` 主键 `(finding_id, asset_ref_id)`：重绑后重复对只保留一行；`task_asset_refs` 主键是 **`(task_id, asset_ref_id, role)`**（`0109`，`0112` 沿用），只有三元组全同才冲突去重，同一资产的多个 `role` 全部保留；`resource_ref_assets.asset_ref_id` 有 `UNIQUE`（`0131`，`ON DELETE SET NULL`）：冲突时保留 target 的映射行、删除 source 的重复映射行（不要置 NULL，保持 resource_ref 仍指向资产）。
     - `asset_candidates.resolved_ref_id = source`：pending 候选改指 target 或标 `superseded`；来源的 duplicate 候选标 `merged`。
  4. 聚合与审计：target 的 `first_seen = LEAST(...)`、`last_seen = GREATEST(...)`；写 `asset_scope_audit`（action=`asset_merge`，detail 含 preview 摘要、逐表计数与冲突处理结果）。
  5. 合并标记：`source.merged_into_ref_id = target.id`、`merged_at / merged_by`；**不物理删除 source 行**（外键与审计仍引用它）。
- **迁移 `0141_asset_ref_merge.sql`**：`asset_refs.merged_into_ref_id BIGINT NULL REFERENCES asset_refs(id) ON DELETE SET NULL`、`merged_at`、`merged_by`，局部索引 `(merged_into_ref_id) WHERE merged_into_ref_id IS NOT NULL`。内网 / 云所有以 `asset_refs` 为入口的列表 / 计数 / 搜索 / 评分 / 导出 / Agent 查询默认追加 `merged_into_ref_id IS NULL`；读取已合并 ref（`Detail` / links 的 other 端点 / 关系）时返回 `merged_into_ref_id`，前端自动跳到最终目标并提示。外网不读取该列，外网列表行为不变。
- **前端**：治理中心新增「疑似重复」分组（仅内网 / 云，按规则名与证据展示，可展开看字段冲突），「预演」弹窗展示递归引用盘点、唯一键冲突与字段冲突，「确认合并」需选择冲突取舍并填写原因；合并记录在治理中心可回看。外网治理页继续只展示既有 canonical-key 重复与 `SystemAdmin` 合并入口。
- **明确不做**：不做外网 ref→ref 合并、不批量合并、不自动合并、不做跨 plane / 跨 `owner_scope_id` 合并。

**验收**

- 内网 / 云高置信重复进入候选队列（`candidate:duplicate_suspect:*`）且附带规则与证据；不自动合并；外网行为不变。
- preview 不写库、不改变任何计数；跨 plane / 跨 `owner_scope_id` / 已合并 / 已归档 / 自合并 / 未注册引用表全部被拒绝且不泄露对端信息。
- merge 单事务成功或整体回滚；递归枚举出的每个注册表处理器都有单测（对象表合并与二级外键重绑、观测合并、关系自环 / 去重、identifier superseded、claim 重投影、评分重算 / 标脏、finding / task 按 role 去重、`resource_ref_assets` 映射去重）；审计可查；合并后 finding / task / relation / 评分引用均指向目标；source 不再出现在列表、计数、导出与评分里；访问已合并 ref 自动落到最终目标；现有 `POST /api/assets/merge` 外网 canonical 合并回归通过。

### 2.2 字段级来源与覆盖过程（本轮限内网 / 云）

**目标**：内网 / 云详情里每个关键字段都能回答“当前值从哪来、什么时候来的、覆盖了谁、为什么是它”。**外网本轮不提供逐字段主张**，继续使用既有来源记录。

**现状**：ingest 管线已有 `asset_field_claims`（`0130`，主键 `(asset_ref_id, field_key, source_kind, source_id)`），保存每个来源对每个字段的最新主张：`value / field_policy（scalar | set_union | snapshot_set | immutable）/ priority / confidence / method / observed_at`；最终值由 `loadFieldClaimsTx` + `fieldClaimOutranks`（`priority DESC → confidence DESC → observed_at DESC → source_kind ASC → source_id ASC`）决定（`db/asset_ingest_identity.go:391`）。缺的不是存储，而是出参与界面：(1) 现在只展示“来源列表”和“缺失字段”，没有逐字段主张；(2) upsert 只保留同一来源的最新主张（`WHERE EXCLUDED.observed_at >= observed_at`），同来源旧值会被覆盖，**没有完整历史**；(3) 只有内网 / 云 ingest 写 `asset_field_claims`（`db/asset_ingest_intranet.go:512`、`db/asset_ingest_cloud.go:597`），`finalizeConnectorTx` 对 `external` 直接返回（`db/asset_ingest_connectors.go:21`）；外网来源记录是 `asset_provenance`（`GET /api/assets/{id}/provenance`），没有逐字段主张可读。

**设计**

- **适用范围**：本轮只新增内网 / 云的 `GET /api/asset-planes/{plane}/items/{refId}/field-provenance`。外网继续走既有 `GET /api/assets/{id}/provenance`（返回 `asset_provenance` 的来源记录，UI 文案保持“来源”，不得包装成逐字段主张）；若未来要让外网也产出 claims，必须先设计外网写入链路并单独立项，不在本接口里伪造。
- **只读接口（内网 / 云）**：`GET /api/asset-planes/{plane}/items/{refId}/field-provenance`（`perm.View`，作用域可见性与 `Detail` 相同，不在请求作用域内返回 404）。直接读 `asset_field_claims`，**不新建表、不加迁移**。返回按字段分组：

```json
{
  "fields": [
    {
      "field": "operating_system",
      "current": { "value": "Windows Server 2019", "source_kind": "smb", "source_id": "…", "method": "observed", "observed_at": "…", "confidence": 0.9, "policy": "scalar", "priority": 70 },
      "rejected": [
        { "value": "Windows Server 2016", "source_kind": "nmap", "source_id": "…", "observed_at": "…", "confidence": 0.6, "priority": 40, "reason": "lower_priority" }
      ]
    }
  ],
  "missing": [{ "field": "mac_addresses", "reason": "not_observed" }]
}
```

- 语义：
  - `rejected` 只对**落选**主张成立：`reason` 取与胜者逐键比较时**第一个**分出高下的排序键（`lower_priority / lower_confidence / older_observed_at / tie_break_source`），与 `fieldClaimOutranks` 的次序同源；不另写一套排序，也不为每个落选主张编造多个原因。
  - `scalar / immutable` 取排序后的第一主张，其余主张进 `rejected`；`immutable` 的写入约束（只有 priority ≥ 90 的来源可覆盖冲突值）由现有写入路径保证，读取侧不重复判定。`set_union` 返回所有主张的并集，**所有成员都生效，因此 `rejected` 为空**（`current` 逐成员带 `source_kind / source_id / observed_at` 以便追溯）；`snapshot_set` **不是“取最新观测来源”**：先从 `policy='snapshot_set'` 的主张中按 `fieldClaimOutranks` 选出最高排名的一条作为权威快照，再并入其它 `(source_kind, source_id)` 的非 snapshot 主张并去重（`db/asset_ingest_identity.go:478` 的 `projectFieldClaims`）；只有**落选的 snapshot 主张**进入 `rejected`，被并入的非 snapshot 主张不算落选。三类折叠都复用既有函数，不重新实现。
  - 字段白名单按 plane 裁剪（如 `hostname / fqdn / ip_addresses / operating_system / join_state / mac_addresses / display_name / tenant_id / title / service / product / version / tls`）；值沿用 `RedactJSONValue` 脱敏，不返回凭证或不可见来源。
  - `missing` 来自详情已有的缺口信息（`AssetPlaneItem.MissingFields`），没有明确原因就不写 `reason`。
- **本轮不做历史时间线**：`asset_field_claims` 不保存“同一来源历次取值”。如果之后确实需要“某来源上次报了什么”，再单独立项追加 append-only 历史表，不在本轮预埋空表。
- **前端**：详情「来源」页签（或并入“采集”页签）：字段表格每行显示当前值 + 来源徽标 + 观测时间，展开看 `rejected` 主张与原因；缺失字段显示已有缺口原因。

**验收**

- 任一内网 / 云有 claim 的字段可看到当前值来源、被压下的主张及其确定性原因；`set_union` 展示并集、`snapshot_set` 展示最高排名快照 + 其它来源集合；排序与折叠结果与 `fieldClaimOutranks` / `projectFieldClaims` 单测一致；外网继续返回既有 `asset_provenance` 且不出现伪造的逐字段主张。
- 没有 claim 的字段不伪造来源；缺失字段只展示已有原因，没有原因就不写。
- 不在请求作用域内返回 404；脱敏规则生效；不返回凭证或原始 artifact。

### 2.3 未归属治理：批量归属、建议归属、归档与保留

**目标**：让 `unassigned` 不再是“只进不出”的黑洞，同时给过期数据一个明确的去处。

**现状**：只有单条 `PATCH /api/asset-planes/{plane}/items/{refId}/owner`（`ownerScopeForRequest` 授权；内网 / 云目标必须是真实 company）；外网没有单条改归属接口（新增能力见 1.3）；`unassigned` 的**数据源配置**只读（C1），但未归属资产本身可以被有权限者迁入企业；没有批量归属、没有归属建议、没有归档 / 保留。

**设计**

- **批量归属**：内网 / 云复用 1.3 的 `POST /api/asset-planes/{plane}/items/batch/owner`（逐条 `ReassignOwner`，其 `applyPlaneOwnerMoveTx` 先接到 1.3 的三域共用 `syncRefOwnerScopeTx`，补齐 `asset_identifiers / asset_field_claims` 等 `owner_scope_id` 子表同步）；外网 `POST /api/assets/batch/owner` 按 1.3 在同一事务内同步 `assets`、`asset_refs` 与全部 `owner_scope_id` 子表（目标只允许真实 company，见 1.3）。未归属列表支持多选后一键归属到某企业。
- **建议归属（只读建议，不自动写）**：
  - 内网 / 云新增 `GET /api/asset-planes/{plane}/owner-suggestions?limit=50`；外网新增 `GET /api/assets/owner-suggestions?limit=50`（**定案为独立只读接口**，不在列表行里塞 `owner_suggestion`，列表保持轻量）；`perm.View`，`unassigned` 作用域按 `authorizeAssetPlaneScope` 要求 `View` + `Operate / ApprovePolicy / SystemAdmin`；只统计未归档资产；
  - 依据按可信度从高到低，逐条给出 `{ "company_id": 3, "company_name": "示例企业", "basis": "network_scope", "evidence": "10.20.0.0/16 -> 企业 #3", "confirmed": true }`：
    1. 内网：主机 IP 命中某个 `network_scopes.cidrs`，且该 scope 的 `owner_scope_id` 是 `kind='company'` 的作用域、`network_scopes.status='active'`（指 `network_scopes` 自身状态列；`asset_owner_scopes` 没有 `status` 列）→ 该企业（复用既有 `network_scopes`，不建第二套）；`cidrs` 是 `TEXT[]` 不是 `CIDR[]`，匹配走 `EXISTS (SELECT 1 FROM intranet_host_addresses ia, unnest(ns.cidrs) c WHERE ia.host_ref_id = h.ref_id AND ia.ip_address <<= c::inet)`（PostgreSQL `inet` 包含运算符），非法 CIDR 文本必须在写入时校验或匹配时安全跳过，不能让一条脏 `cidrs` 使整个建议接口报错；
    2. AD 域：主机经 `host_directory_bindings` → `ad_domains`，取 `ad_domains.owner_scope_id` 所属企业；
    3. 云：对象所属 `owner_scope_id` 是 `kind='company'` 的作用域，或对象经既有租户 / 账号绑定记录指向企业；
    4. 外网：`assets.root_domain` 命中 `company_scope` 中 `approved_by_operator = TRUE AND kind = 'domain'` 的规则——与 `recomputeAttributionTx` 的外网域名归因同源（`db/companies.go:541`）。
  - 没有依据就不给建议；界面显示“建议：某企业（依据：…）”，勾选后仍需在确认弹窗中选择目标企业，再调用批量归属（内网 / 云走 `ReassignOwner`；外网走 1.3 的 `company_source='explicit'` + `syncRefOwnerScopeTx` 路径）；归属动作照常写审计。
- **归档与保留**：
  - 迁移 `0142_asset_ref_archive.sql`：`asset_refs.archived_at TIMESTAMPTZ NULL`、`archived_by TEXT`、`archive_reason TEXT`，局部索引 `(plane, owner_scope_id) WHERE archived_at IS NULL`，并补 `idx_asset_refs_plane_local ON asset_refs(plane, local_id) WHERE local_id IS NOT NULL`（现有 `uq_asset_refs_local` 是 `(plane, kind, local_id)`，只按 `(plane, local_id)` join 用不上；外网列表按 `local_id` 过滤归档需要它；`archived_at IS NULL` 作为回表过滤即可，因为归档是少数，若 `EXPLAIN` 显示退化再考虑把 `archived_at` 并入索引）。覆盖性说明：每条 `assets` 行都由 `0109` 的初始化数据与触发器 `trg_assets_external_ref` 对应一条 `asset_refs(plane='external', local_id=assets.id)`，因此归档标记统一放 `asset_refs` 可以覆盖三域。
  - **状态语义**：归档只能人工触发与恢复；重新观测只更新 `last_seen`，**不自动解除归档**；归属迁移时归档状态随 ref 一起移动；已归档资产保留详情可读（返回 `archived_at / archived_by / archive_reason`），但默认不出现在列表、计数、导出、建议与 Agent 查询中；已归档资产在 2.1 合并预演中返回 `archived` 拒绝合并，恢复后才可合并。
  - **查询参数**：三域列表支持 `archived=false|true`（默认 `false`；`true` 只返回已归档，“已归档”是独立筛选而不是混排）。统计类接口不提供该参数，**恒排除已归档**。外网列表按 `(plane='external', local_id=assets.id)` 关联 ref（`idx_asset_refs_plane_local`），先用 `EXPLAIN` 确认走索引：该 join 必须加进 `assetSelectCols` 之后的共享片段，并同样覆盖 7 个 `Query*Sorted` 与对应 `Count*` 分支（与 1.1 的 priority LATERAL 共用同一注入点），不能只改默认分支；`assets` 表不加 `archived_at` 列，避免两处状态。
  - **归档过滤矩阵（实施时逐项落实并加测试，不允许只改列表一处）**：
  - 接口：`PATCH /api/asset-planes/{plane}/items/{refId}/archive`，body `{ "archived": true|false, "reason": "…" }`（归档必填 reason，恢复可空）；批量 `POST /api/asset-planes/{plane}/items/batch/archive`，body `{ "ref_ids": [...], "archived": true|false, "reason": "…" }`，逐条独立事务、≤100 条；外网对应 `PATCH /api/assets/{id}/archive` 与 `POST /api/assets/batch/archive`。均要求 `perm.Operate`，可见性沿用对应域的 owner scope 校验（`unassigned` 作用域按 `authorizeAssetPlaneScope` 的更高要求；外网从 `asset_refs.owner_scope_id` 构造 currentOwner），写 `asset_scope_audit`（action=`asset_archive` / `asset_restore`）。
  - 保留策略首版只做：手动归档（单条 / 批量，`perm.Operate`，必填 reason）+ “按 `last_seen` 超过 N 天的建议归档”只读列表（N 走 2.4 的同一阈值）；**不做自动归档、不做自动物理删除**。物理清除仅保留为后续管理员级、二次确认、写审计的独立提案。

| 入口 | 默认是否排除已归档 | 说明 |
| --- | --- | --- |
| 三域资产列表 / count / facets / quality / health / overview | 是 | 外网经 `asset_refs` join；`archived=true` 仅列表可用 |
| 外网 `/api/assets/export` 与内网 / 云 `items/export` | 是 | 筛选与列表同参数；导出不含已归档，除非显式 `archived=true` |
| 企业页 `risk-assets`、`asset-analytics`、企业快照 / 跨域导出 | 是 | 「重点资产 / 风险构成 / 覆盖度」均只统计在用资产 |
| 内网 / 云详情一次查询、关系 `links`、`structuredTrusts`、关系统计 | 否（详情保留） | 关系端点已归档时保留关系并附 `other_archived=true`，不因归档断链 |
| finding / task 的资产引用展示 | 否 | 审计与证据链保留，行上标注“已归档” |
| 建议队列（重复候选 / 归属建议 / 建议归档） | 是 | 已归档不再产生新建议 |
| Agent `list_assets` / `QueryDSLInScope` / `search_asset_plane` / `get_asset_plane_overview` | 是 | 与页面同口径，默认排除；不新增查看归档的 Agent 参数 |
| 合并预演 / 合并 | 是 | 任一端已归档直接拒绝 |
| 归档恢复 | 不适用 | `archived=false` 且 `reason` 可空，写 `asset_restore` 审计 |

**验收**

- 未归属列表可多选批量归属；部分失败如实返回；`unassigned` 数据源配置仍只读；未归属资产可被有权限者迁入企业并写审计；外网归属后子表 `owner_scope_id` 一致。
- 建议归属附依据且不自动写；确认后归属成功并写审计；无依据不显示建议；内网 / 云与外网各自的路由均可达。
- 归档过滤矩阵逐项通过：默认列表 / 计数 / 企业统计 / 导出 / 建议 / Agent 不含已归档；详情、finding / task 引用可见并标注；重复观测不自动恢复；已归档拒绝合并；恢复后回到原归属；操作均有审计。

### 2.4 新鲜度（stale）标识与筛选

**目标**：把“很久没再被观测到”的资产明确标出来，与“缺字段”区分。

**现状**：`missing` 排序是 `has_missing DESC`（缺字段优先）；外网只有 `quality=ok|suspicious`；`asset_entry_scores.stale` 只表示评分证据过期（30 天），不是资产活跃度。

**设计**

- 统一新鲜度分级（服务端常量，前后端不各自写死，本轮不做系统配置项）：`active`（`last_seen` ≤ 7 天）、`aging`（8 ～ 30 天）、`stale`（> 30 天）；`last_seen` 为空按 `stale`。时间取数：外网用 `assets.last_seen`（`db/schema.sql` 中为 `NOT NULL DEFAULT now()`，不会为空），内网 / 云用 `asset_refs.last_seen`（`0109` 列可空，空值按 `stale`）。边界以数据库 `now()` 为唯一权威，筛选、排序、badge、导出与 Agent 共用同一条 SQL 表达式，不在 Go 与 SQL 各算一遍。接口返回 `freshness` 字段，前端只渲染。
- 列表参数 `freshness=active|aging|stale`（三域通用，白名单校验）；返回每行 `freshness`；侧栏增加“新鲜度”分组与计数。
- 排序：**不新增 `sort=freshness`**。最久未见 = 既有 `last_seen` + `order=asc`（外网在 1.3 补齐方向切换后即可达）。注意现有 `assetPlaneOrderClause`（`db/asset_planes.go:1214`）对 `last_seen` 升序仍是 `NULLS LAST`，而新鲜度把空值归为 `stale`，两者第一页会不一致；`missing` 排序的次级 `last_seen` 也有同样问题。外网 `AssetSort.orderByClause()`（`db/assets.go:1583`）的 `ASC` 未写 `NULLS` 子句，PostgreSQL 默认也是 `NULLS LAST`。实施时把三域 `last_seen` 升序与 `missing` 次级 `last_seen` 升序统一为 `NULLS FIRST`（空值 = 最旧，排最前），外网排序接入同一语义；列表、导出、Agent 共用同一排序生成器，不允许两条 SQL 各自实现。表格显示 badge（活跃 / 变旧 / 陈旧）。
- 与 2.3 的“建议归档”共用同一阈值，避免两套口径。

**验收**

- 三域列表 `freshness` 字段与筛选正确；边界值（7 / 8 / 30 / 31 天、空值）按定义归类；`last_seen asc` 的首屏与 `freshness=stale` 口径一致（空值在最前）；`missing` 排序的次级 `last_seen` 同口径；导出与 Agent 返回的 `freshness` / 顺序与列表一致。

## 5. Phase 3（P2）：企业视角与 Agent 口径

### 3.1 企业资产分析：趋势、来源构成、覆盖度

**目标**：企业详情页从截面升级为可判断“在怎么变、覆盖得怎么样”的视图。

**新增接口 `GET /api/companies/{id}/asset-analytics?days=30`**（`perm.View`，企业存在性校验同 `getCompany`，不存在 404；架构没有企业级 ACL；`days` ∈ 7 / 30 / 90）

- `growth`：按 `asset_refs.first_seen` 按天聚合**首次进入资产面**的数量（外网 ref 的 `first_seen` 由 `0109` 用 `assets.created_at` 初始化，内网 / 云对象表默认 `now()`；它**不是**首次被观测时间，字段命名与文案都要避免让用户误读为“首次发现”），按域分组 + 合计；时区口径在响应里标明。
- `source_mix`：按域取真实来源表——**外网**统计 `asset_provenance.source_kind`（`(asset_id, source_kind)` 去重后计数，外网不写 `asset_observations`）；`asset_provenance` 没有 `owner_scope_id`，按企业统计必须经 `asset_id` 关联 `assets.company_id`（并排除已归档：`assets.id IN (SELECT local_id FROM asset_refs WHERE plane='external' AND archived_at IS NULL)`）；**内网 / 云**统计 `asset_observations.source_kind`（该表有 `owner_scope_id`，直接按企业 scope + 未归档 ref 过滤）。响应按域标注 `source_table`，不把两套表混成一个分母。
- `coverage`：每域 `has_missing` 占比（外网用 `quality = suspicious` 口径并注明与内网不同）、内网 app 截图覆盖率（`0132` 的截图列）、外网 `screenshot_artifact_id` / HTTP / TLS 采集覆盖率、最近一次观测时间——外网用 `MAX(asset_provenance.retrieved_at)`（同样经 `asset_id → assets.company_id` 关联），内网 / 云用 `MAX(asset_observations.last_seen)`；两者含义不同（来源同步时间 vs 观测时间），按域分别返回并在前端文案说明。全部统计默认排除已归档（2.3 矩阵）。

**前端**：企业页新增 3 张卡片——趋势迷你图（可切 7 / 30 / 90 天）、来源构成条、覆盖度进度条；点击卡片下钻到对应资源域并带预置筛选；数据为空时显示空态，不补零造假。

**验收**：接口数字与对应域列表可复算一致；企业不存在返回 404；空数据空态正确。

### 3.2 关系证据、人工确认 / 否定、按关系筛选

**现状**：`asset_relations`（`0109`）已有 `confidence / source_kind / source_id / evidence JSONB / confirmed_at`，`state` 只允许 `observed / inferred / candidate`。`links` 接口（`db/asset_links.go:168`、`db/asset_planes.go:2050` `relations` 返回的 `AssetPlaneRelation`）**已经返回** `confidence / source_kind / source_id / confirmed_at`，缺的是 `relation id` 与 `evidence`——没有 id 就无法定位审核对象；也没有人工确认 / 否定的写入路径，不能按关系类型筛资产。**已确认的既有缺陷**（本轮全仓复核 `asset_relations` 读取点）：`AssetLinksForRef` 的关系计数（`db/asset_links.go:165`）与关系列表（`:175` 起）直接 `JOIN asset_refs other`，没有任何 owner scope 谓词，`other` 端点的 `display_name` 会返回给仅对一端有权限的请求；`AssetPlaneStore.relations`（`db/asset_planes.go:2050`）**已有** `other.owner_scope_id = r.owner_scope_id` + scope 谓词，但其它读取方不齐：`relationStats`（`:724`，overview 关系统计）只按 `r.owner_scope_id` 过滤、不校验对端 `other.owner_scope_id`；`intranetItemSQL` 的 `trust_count`（`:848`）与 `relation_kinds`（`:897`）只按 `ar.owner_scope_id` 过滤、无对端 scope 校验；`trust_partners`（`:853`）、cloud 的 `linked_ad_domains`（`:1029`、`:1040`）与 `linked_hosts`（`:1117`、`:1126`）的 JOIN 已带 `owner_scope_id = ar.owner_scope_id`；`structuredTrusts`（`:1930`）JOIN 已带 scope 一致，但缺 `other_d.status <> 'deleted'`；`intranetItemSQL` 里按 `asset_ref_id` 直查 `asset_observations.source_kind`（`:890`）不带 scope，属同一 ref 的观测、不构成跨 scope 端点泄漏，但依赖 1.3 的归属同步保证 `owner_scope_id` 一致。

**设计**

- **出参补齐**：`AssetPlaneRelation` 增加 `relation_id` 与 `evidence`（读 `asset_relations` 已有列，**无需迁移**）；`evidence` 只输出白名单键并限制长度，不返回任意原始载荷；`links` 的 `LIMIT 50` 预览语义不变。
- **人工确认 / 否定**：不改 `state` 的既有取值约束（它表达关系是怎么产生的），新增迁移 `0143_asset_relation_review.sql`：`asset_relations.review_state TEXT NOT NULL DEFAULT 'unreviewed' CHECK (review_state IN ('unreviewed','confirmed','rejected'))`、`reviewed_by TEXT NOT NULL DEFAULT ''`（操作者标识，沿用 `asset_scope_audit.actor` 口径）、`reviewed_at TIMESTAMPTZ`、`review_reason TEXT NOT NULL DEFAULT ''`，索引 `(owner_scope_id, review_state)`；**迁移内回填** `UPDATE asset_relations SET review_state='confirmed' WHERE confirmed_at IS NOT NULL`，避免已有 `confirmed_at` 在新列上显示 `unreviewed` 的双口径（回填是一次性的；`confirmed_at` 仍保留，不用它反推 `review_state`）。接口 `POST /api/asset-relations/{id}/review`，body `{ "decision": "confirm | reject", "reason": "…" }`（`decision` 白名单，非法 400 `invalid_decision`；reject 必填 reason，≤500 字符）；`perm.Operate`；可见性：关系不存在、`owner_scope_id` 不在请求作用域内、或跨 scope 脏关系（对端 scope 与 `r.owner_scope_id` 不一致）一律 `404`（不泄漏存在性）；`owner_scope=all` 也需通过 `authorizeAssetPlaneScope`。`confirm` 置 `review_state='confirmed'` 并写 `confirmed_at = COALESCE(confirmed_at, now())`（已有确认时间不覆盖）；`reject` 置 `review_state='rejected'` 并清空 `confirmed_at`；写 `asset_scope_audit`（action=`asset_relation_review`）；`rejected` 默认从 `links` / 详情关系中排除，可传 `include_rejected=true` 查看。
- **按关系筛选**：三域列表支持 `relation_kind=`（白名单，取自现有 `asset_relations.relation_kind` 实际取值，实施时固化）与 `has_relation=true`；侧栏增加“关联”分组。
- **可见性修正（已确认缺陷，作为 3.2 的前置安全修复单独提交）**：抽出唯一的关系可见性谓词并让所有读取方复用——`AssetLinksForRef` 的关系计数与列表、`AssetPlaneStore.relations`、`structuredTrusts`、`relationStats`（overview 关系统计）、`intranetItemSQL` 的 `trust_count / trust_partners / relation_kinds`、`cloudItemSQL` 的 `linked_ad_domains / linked_hosts`、按关系筛选全部必须套用同一谓词：关系的 `owner_scope_id` 在请求作用域内，且对端 `other.owner_scope_id = r.owner_scope_id`（跨 scope 的脏关系视为不可见）；不可见端点用占位名称、不计入可见计数。`structuredTrusts` 另补 `other_d.status <> 'deleted'`。`/api/assets/{id}/links` 没有 `owner_scope` 参数，需从 `assets` 对应 external `asset_refs.owner_scope_id` 构造 currentOwner 后走 `authorizeAssetPlaneScope`；`/api/asset-planes/{plane}/items/{refId}/links` 沿用请求 scope（`assetPlaneItemLinks` 先 `Visible` 再调 `AssetLinksForRef(refID, nil)`，可见性谓词要下沉到 `AssetLinksForRef` / 新的 scope 参数，而不是靠调用方先验）。以代码检索列出全部 `asset_relations` 读取点并逐一补单测，不以修一处收尾。

**验收**：关系出参含 `relation_id / confidence / source_kind / source_id / confirmed_at / evidence`；确认 / 否定生效、`confirmed_at` 同步、审计可查；已否定默认隐藏；按 `relation_kind` 筛选正确；**安全修复先于新功能合入**：`/api/assets/{id}/links` 与 `/api/asset-planes/{plane}/items/{refId}/links` 的计数与名称在跨 scope 下不泄漏，所有 `asset_relations` 读取点测试覆盖；`owner_scope=all` 也经过同一授权函数。

### 3.3 企业级快照与跨域导出

**现状**：只有外网资产导出；内网 / 云导出在 1.3 补齐；没有企业级三域快照与跨域导出。

**设计**

- **快照**：迁移 `0144_company_asset_snapshots.sql`：`id BIGSERIAL PRIMARY KEY`、`company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE`、`created_by TEXT NOT NULL DEFAULT ''`（操作者标识，沿用 `asset_scope_audit.actor` 口径；需要用户主键时另加 `created_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL`）、`created_at TIMESTAMPTZ NOT NULL DEFAULT now()`、`note TEXT NOT NULL DEFAULT ''`、`summary_json JSONB NOT NULL DEFAULT '{}'`（三域计数、外网评级分布、关系统计、覆盖度、缺失 Top；全部默认排除已归档），索引 `(company_id, created_at DESC)`；`POST /api/companies/{id}/asset-snapshots`（`perm.Operate`，body `{note}`，note ≤500 字符）、`GET /api/companies/{id}/asset-snapshots`（`perm.View`）、`GET /api/companies/{id}/asset-snapshots/{sid}`；两次快照可在界面并排对比（字段级差异用颜色 + 箭头，不只靠颜色）。
- **跨域导出（格式定案）**：`GET /api/companies/{id}/assets/export?format=xlsx|csv`，`format` 白名单 `xlsx | csv`，缺省 `xlsx`，非法返回 `400 invalid_format`。`format=xlsx` 按域分 sheet（sheet 名 `external / intranet / cloud`），单工作簿沿用 XLSX 100000 行上限（截断响应头 `X-Suncrow-Truncated: 1`），`Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`，文件名 `company-<id>-assets-<yyyyMMdd>.xlsx`；`format=csv` 返回一个 zip，zip 内每域一个 CSV：`assets-external.csv / assets-intranet.csv / assets-cloud.csv`（UTF-8，带 BOM 便于表格软件打开），**不提供带 `plane` 列的混合单文件**，`Content-Type: application/zip`，文件名 `company-<id>-assets-<yyyyMMdd>.zip`。抽 1.3 的公共行序列化 / 列白名单 / 脱敏函数供两个既有 handler（`/api/assets/export` 与内网 / 云 `items/export`）复用，不假装底层是同一条管线。同样默认排除已归档、有上限、有权限校验。
- **不做**：不新增报告模板；后续如接报告中心，只消费快照数据。

**验收**：快照数字与页面一致（且排除已归档）；可对比两次快照；xlsx 分 sheet、csv zip 每域一个文件均含三域并遵循上限、权限与脱敏。

### 3.4 Agent 查询口径与企业页统一

**现状**：Agent 读取资产有两条路径：外网 `list_assets` / `get_asset_context`（`agent/tools_insert.go`；`list_assets` 走 `QueryDSLInScope`，**DSL 必填、不接受无条件全表查询**，只返回任务作用域内的 `assets`）；内网 / 云 `search_asset_plane` / `get_asset_plane_item` / `get_asset_plane_overview`（`agent/asset_plane_tools.go`，按 `TaskApprovedCompanyIDs` + `resolveTaskAssetPlaneScope` 解析 scope；`search_asset_plane`（`:99`）当前入参只有 `plane / company_id / type / q / join_state / domain / facet_a / facet_b / source / missing / limit / offset`，调用 `store.ListItems(AssetPlaneFilter{...})`，既没有 `sort / order`，`AssetPlaneFilter` 也没有排序字段；`store.ListItems` 内部本就有 `NormalizeAssetPlaneSort` / `assetPlaneOrderClause`）。新增的 `priority_band / freshness / tag / relation_kind` 若不进入这层，Agent 与页面会看到不同口径。

**设计**

- 抽出一层只读查询规范化（service 包内共用函数）：owner scope 解析、`ParseAssetSort` / `NormalizeAssetPlaneSort` 白名单、`priority_band / scored / freshness / tag / relation_kind` 校验、`freshness` 计算、行级脱敏；HTTP handler 与 agent 工具都调用它，不复制 SQL 片段与阈值常量。
- `search_asset_plane` 增加可选 `sort / order / freshness / tag / relation_kind`（与 `GET /api/asset-planes/{plane}/items` 同一白名单与默认值）：`AssetPlaneFilter` 增加对应字段（`Sort / Order` 复用 `NormalizeAssetPlaneSort` + `assetPlaneOrderClause`，`Freshness / Tag / RelationKind` 复用新过滤谓词），`ListItems` 的计数与列表共用同一谓词；返回字段命名与列表一致（`ref_id / kind / name / last_seen / freshness / tags …`）。
- `list_assets` 增加可选 `sort`（`last_seen / created_at / updated_at / priority`；`priority` 同页面只接受降序、`order=asc` 返回 `invalid_order`）、`priority_band / scored / freshness / tag`；**不给 `list_assets` 加 `plane` 参数**——它的契约是外网 `assets` + DSL 必填，内网 / 云没有 DSL 语义，强行合并会破坏“禁止无条件全表查询”的既有保护，内网 / 云继续走 `search_asset_plane`。注意 `list_assets` 走的是 `asset_dsl.go` 的 `QueryDSLInScope(dsl, typ string, taskID int64, limit, offset int)`（`:762`，被 `agent/tools_insert.go:781`、`:833` 调用；与 `db/assets.go` 的 `Query*Sorted` 是两套 SQL 构造器，且目前不挂 `priority`）：**新增 `QueryDSLInScopeSorted(..., sort AssetSort)`（或 options 参数）并保留旧签名**，避免破坏现有调用者；新函数与 `queryDSLScoped` 共用 WHERE 构造，再追加与 1.1 相同的 priority LATERAL / 过滤谓词 / `orderByClause`（`queryDSLScoped` 现有 `COALESCE(quality,'ok')='ok'` 保持），返回后调用 `AttachAssetPriorities`，返回的 `priority` 摘要才与资产页一致；该路径同样默认排除已归档（与 `assetSelectCols` 路径共用同一 `assetListFilter` 片段）。
- `get_asset_context` / `get_asset_plane_item` 如需展示字段来源与关系审核状态，复用 2.2 / 3.2 的同一 DTO（可选，非阻塞）。
- **不扩权**：agent 工具仍只读“任务已批准企业 scope”（`TaskApprovedCompanyIDs` / `resolveTaskAssetPlaneScope`），资产页可见不等于任务可见。新增参数全部可选，不改变工具名、默认行为与返回上限。

**验收**：同 scope 下 `search_asset_plane(sort, freshness, tag)` 与 `GET /api/asset-planes/.../items` 返回一致集合与顺序；`list_assets(sort=priority)` 与 `/api/assets?sort=priority`（均降序）在任务作用域内一致且默认排除已归档；未传新参数时行为与基线一致；越权 scope 仍被拒绝。

## 6. 接口与迁移变更汇总

### 6.1 接口

`{plane}` 路由只接受 `intranet` / `cloud`（`validAssetPlane`）；外网能力一律走 `/api/assets/...`，本轮不把 `external` 加进 `{plane}`。

| 能力 | 外网（`/api/assets/...`） | 内网 / 云（`/api/asset-planes/{plane}/...`） | 权限 | 阶段 |
| --- | --- | --- | --- | --- |
| 列表 / 搜索 / 排序筛选 | `GET /api/assets`：扩展 `sort=priority`（仅降序）、`priority_band`、`scored`、`tag`、`freshness`、`archived` | `GET /api/asset-planes/{plane}/items`：扩展 `tag`、`freshness`、`relation_kind`、`archived` | View | 1.1 / 1.3 / 1.4 / 2.4 / 3.2 |
| 详情 / 链接 | `GET /api/assets/{id}`、`GET /api/assets/{id}/links`（补 `relation_id / evidence / other_archived`，修正可见性） | `GET /api/asset-planes/{plane}/items/{refId}`、`GET .../items/{refId}/links`（同） | View | 3.2 前置 |
| 企业重点资产 | `GET /api/companies/{id}/risk-assets`（三域合一响应） | 同左 | View | 1.2 |
| 导出 | `GET /api/assets/export`（既有：CSV / JSON 200000、XLSX 100000 且需 `type` 或 `company_id`；扩展排序 / 筛选参数） | `GET /api/asset-planes/{plane}/items/export`（新增：CSV / JSON 200000、XLSX 100000，按 `type` 分 sheet、sheet 名用 kind） | View | 1.3 |
| 单条标签 | `PATCH /api/assets/{id}/tags`（既有，补 `asset_scope_audit`） | 无单条接口，调用批量标签并只传 1 个 `ref_id` | Operate | 1.3 |
| 批量归属 | `POST /api/assets/batch/owner` | `POST /api/asset-planes/{plane}/items/batch/owner` | Operate | 1.3 / 2.3 |
| 批量标签 | `POST /api/assets/batch/tags` | `POST /api/asset-planes/{plane}/items/batch/tags` | Operate | 1.3 |
| 保存视图 | `GET /api/asset-views?plane=`（`plane` 必填）、`POST /api/asset-views`（body 含 `plane`）、`PATCH / DELETE /api/asset-views/{id}`（不可改 `plane / user_id`），三域共用 | 同左 | View / Operate | 1.4 |
| 合并 | 既有 `GET /api/assets/duplicates`、`POST /api/assets/merge`（`SystemAdmin`），本轮不改、不新增 | `POST /api/asset-planes/{plane}/merge-preview`（View）、`POST /api/asset-planes/{plane}/merge`（Operate） | Operate / View | 2.1 |
| 字段级来源 | 既有 `GET /api/assets/{id}/provenance`（来源记录，非逐字段） | `GET /api/asset-planes/{plane}/items/{refId}/field-provenance` | View | 2.2 |
| 归属建议 | `GET /api/assets/owner-suggestions` | `GET /api/asset-planes/{plane}/owner-suggestions` | View（`unassigned` 需高权限） | 2.3 |
| 归档 / 恢复 | `PATCH /api/assets/{id}/archive`、`POST /api/assets/batch/archive` | `PATCH /api/asset-planes/{plane}/items/{refId}/archive`、`POST .../items/batch/archive` | Operate | 2.3 |
| 企业分析 | `GET /api/companies/{id}/asset-analytics`（三域合一） | 同左 | View | 3.1 |
| 关系审核 | `POST /api/asset-relations/{id}/review`（按关系 id，三域共用） | 同左 | Operate | 3.2 |
| 企业快照 | `POST / GET /api/companies/{id}/asset-snapshots`、`GET .../asset-snapshots/{sid}` | 同左 | Operate / View | 3.3 |
| 跨域导出 | `GET /api/companies/{id}/assets/export`（`format=xlsx` / `format=csv`） | 同左 | View | 3.3 |

> 所有新增外网写接口都必须先从 `asset_refs(plane='external', local_id=assets.id)` 解析 `owner_scope_id` 构造 currentOwner，再过 `authorizeAssetPlaneScope`；`unassigned` 按该函数的高权限要求。`/api/assets` 既有路由没有 `owner_scope` 参数不构成跳过作用域校验的理由。Agent 工具参数变化见 3.4，不是 HTTP 路由。

### 6.2 迁移（2026-12-20 核对）

> 编号说明：初稿与四轮复审基于 `main` / `fc455610` 时最新已提交迁移是 `0137_risk_intel_matches.sql`；本方案当时按顺序规划为 `0138` ～ `0144`。本次复核时 `main` / `6ec3ea2f` 已合入 `0138` ～ `0142`，当前工作区已新增 `0143`（未提交），`0144` 尚未创建。第三轮曾规划为 `0134` ～ `0141`、附录中曾出现 `0139` ～ `0145`，均属于历史记录，以本表当前状态为准。

| 迁移 | 内容 | 条目 | 当前状态 |
| --- | --- | --- | --- |
| `0138_asset_ref_tags.sql` | `asset_refs.tags TEXT[]` + GIN（只服务内网 / 云；外网沿用 `assets.tags`） | 1.3 | 已合入 |
| `0139_asset_saved_views.sql` | `asset_saved_views`（个人视图，`user_id REFERENCES users(id) ON DELETE CASCADE`，无 `shared`） | 1.4 | 已合入 |
| `0140_asset_plane_filter_indexes.sql` | 内网 / 云结构化筛选索引（只在 `EXPLAIN` 证明有收益时落地） | 1.4 | 已合入 |
| `0141_asset_ref_merge.sql` | `asset_refs.merged_into_ref_id`（`REFERENCES asset_refs(id) ON DELETE SET NULL`）`/ merged_at / merged_by` + 局部索引 | 2.1 | 已合入 |
| `0142_asset_ref_archive.sql` | `asset_refs.archived_at / archived_by / archive_reason` + 局部索引 + `(plane, local_id) WHERE local_id IS NOT NULL` 索引 | 2.3 | 已合入 |
| `0143_asset_relation_review.sql` | `asset_relations.review_state / reviewed_by / reviewed_at / review_reason` + 索引 + 按 `confirmed_at IS NOT NULL` 回填 `review_state='confirmed'` | 3.2 | 已合入 |
| `0144_company_asset_snapshots.sql` | `company_asset_snapshots`（`company_id REFERENCES companies(id) ON DELETE CASCADE`、`created_by TEXT`、`summary_json`） | 3.3 | 已合入 |

> 2.2 复用既有 `asset_field_claims`，不新增迁移；`0139` 里的 `is_default` 唯一索引等表内索引随所属迁移文件一起创建。`0141` 的 `merged_into_ref_id` 语义只用于内网 / 云；`0142` 的归档列覆盖三域（外网经 `(plane='external', local_id)` join）；`0143` 的关系审核覆盖三域。Agent 工具的参数变化（`search_asset_plane` / `list_assets`）见 3.4，不是 HTTP 路由。**不新增迁移的既有缺陷修复**：1.3 的 `syncRefOwnerScopeTx`（三域归属同步）与 3.2 的关系可见性谓词都是纯代码改动，不改表结构。

## 7. 权限与安全边界

- 读接口用 `perm.View`。作用域类接口统一走 `ownerScopeForRequest`：请求的作用域无权时返回 **403**（`authorizeAssetPlaneScope`）；条目不存在或不在请求作用域内返回 **404**（`AssetPlaneStore.Detail` 的可见性谓词）；`owner_scope=all` 也必须经过同一授权函数。
- **当前架构没有企业级 ACL**（`server/asset_planes_api.go:24` 注释）：任何具备 `perm.View` 的主体都能列出与查看所有企业。本方案不新增企业 ACL，也不使用“跨企业不可见 / 仅同企业可见”这类无法执行的表述；保存视图因此设计为个人视图，不做共享。
- 外网 `/api/assets` 既有路由没有 `owner_scope` 参数；所有新增外网写接口（批量归属 / 标签 / 归档 / 建议读取）与 `/api/assets/{id}/links` 可见性修正，都必须先从 `asset_refs(plane='external', local_id=assets.id)` 解析 `owner_scope_id` 构造 currentOwner，再过 `authorizeAssetPlaneScope`，不能另写一套宽松判断。
- `unassigned`：读 / 列出要求 `View` + `Operate / ApprovePolicy / SystemAdmin`（`authorizeAssetPlaneScope`）；`unassigned` 的**数据源配置**只读（C1）；未归属资产可由上述权限主体改归属（沿用既有单条 owner 接口语义，批量归属、归档、建议归属同口径）。
- 写接口用 `perm.Operate` + 对应域作用域校验；`owner_scope=all` 不能作为写目标；目标为内网 / 云时必须真实 company（`requireIntranetCompanyScope` / `requireCloudCompanyScope`），外网批量归属只接受真实 company（不接受 `unassigned` 作为目标）；合并要求同 plane、同 `owner_scope_id`；外网显式归属在同一事务写 `company_source='explicit'`、`asset_refs.owner_scope_id` 与全部 `owner_scope_id` 子表（1.3 的 `syncRefOwnerScopeTx`），并留审计。
- 导出、字段来源、关系 `evidence` 出参沿用现有脱敏（`RedactJSONValue` / `redactAssetPlaneDetail`）并只输出白名单键，不包含截图、凭证、原始 artifact。
- 保存视图的 `user_id` 只取自当前登录主体（`REFERENCES users(id) ON DELETE CASCADE`，与个人会话 / 个人绑定同口径），`query_json` 只接受白名单键；视图名称、原因文本按纯文本渲染并转义。
- 归档不是删除；本轮不提供任何批量物理删除；合并必须单条、有原因、有审计。
- 新增查询参数只接受白名单值；SQL 片段来自常量映射，绝不拼接用户输入。

## 8. 测试与验证计划

### 8.1 Go / PG（在 Kali 执行）

- 把改动文件 `scp` 到 `~/Suncrow-verify/`，执行 `gofmt`、`go build ./db ./server ./cmd/...`；PG 全量测试用 `~/kali-pg-test2.sh ~/Suncrow-verify ./...`。
- 新增单测覆盖：`sort=priority` 与 `priority_band` / `scored` 的白名单、NULL 语义、稳定次序，且排序结果与 `AttachAssetPriorities` 摘要逐条一致；`sort=priority&order=asc` 返回 `400 invalid_order`；`priority` 在 `stale / recompute_pending / error / NULL` 下的顺序（`stale` 为查询时表达式，与 `AttachAssetPriorities` 同值）；外网 `name / missing` 不被接受；`queryAssetList` 既有 `switch` 优先级（`quality + dsl`、`unassigned + task_id`、默认 `type` 为空按 `root_domain`）不回归，且 7 个 `Query*Sorted` 分支都应用 `priority_band / scored / tag / freshness / archived` 谓词；
- 三域排序方向与 `freshness` 边界（7 / 8 / 30 / 31 天、`last_seen` 为 NULL 时 `last_seen asc`、`missing` 次级 `last_seen` 与 `freshness=stale` 一致）；标签规范化、历史超限标签读取、外网批量 add/remove、`UpdateAssetTags` 审计；保存视图只能读写本人、`query_json` 白名单；
- 归档：按 2.3 过滤矩阵逐项验证（列表 / count / overview / quality / health / 导出 / 企业统计 / 建议 / Agent 排除已归档，详情与 finding / task / 关系保留并标注，重新观测不自动恢复，归档拒绝合并，归档随归属迁移）；外网 `assets` join 走 `idx_asset_refs_plane_local`；
- 外网批量归属写 `company_source='explicit'` 与 `syncRefOwnerScopeTx` 后，`RecomputeAttribution` 不回退，目标只接受真实 company（`unassigned` 400），`assets / asset_refs / asset_observations / asset_relations / asset_identifiers / asset_field_claims` 等 `owner_scope_id` 完全一致（`asset_entry_scores` 无该列，不在同步范围），跨 scope 关系按规则清理并计 `dropped_relations`；内网 / 云 `ReassignOwner` 后同样断言 `asset_identifiers / asset_field_claims` 的 `owner_scope_id` 已同步；保存视图 `user_id` 外键删除用户时级联清理；`task_asset_refs` 按 `(task_id, asset_ref_id, role)` 去重、`resource_ref_assets` 唯一冲突保留 target；
- 导出：CSV / JSON 超过 200000、XLSX 超过 100000 分别返回 `X-Suncrow-Truncated: 1`；xlsx 约束（外网 `type` 或 `company_id`，内网 / 云按 `type` 参数分 sheet、sheet 名用 kind）；内网 / 云导出的 `REPEATABLE READ` 一致性与脱敏；企业跨域导出 xlsx 分 sheet、csv zip 每域一文件；
- 合并（仅内网 / 云）：递归 `information_schema` 枚举与代码处理器注册表一一对应、未注册表返回 `unsupported_table`、preview 不写库、每类唯一键冲突（对象表 / 二级外键 / 观测 / identifier / claim 重投影 / entry score / finding / task / chat mention）/ 关系自环 / 目标已合并链 / 已归档拒绝 / 整体回滚；source 不出现在列表 / 计数 / 导出；既有外网 `POST /api/assets/merge` 回归；
- 字段来源：`fieldClaimOutranks` 排序、`set_union` 与 `snapshot_set`（最高排名快照 + 其它来源集合）折叠、`set_union` 的 `rejected` 为空、落选 snapshot 的 `reason` 取首个不同排序键；外网 `/api/assets/{id}/provenance` 行为不变；关系安全修复：`AssetLinksForRef` 与 `asset_relations` 全部读取点（`relationStats`、`trust_count`、`trust_partners`、`relation_kinds`、`linked_ad_domains`、`linked_hosts`、`structuredTrusts`、`relations`）在跨 scope 下不泄漏 other 名称 / 计数，`structuredTrusts` 过滤 `status <> 'deleted'`；`review_state` 迁移把 `confirmed_at IS NOT NULL` 回填为 `confirmed`；审核接口 404 语义、`confirmed_at = COALESCE(confirmed_at, now())`、审计可查；
- 企业分析：外网 `source_mix` 来自 `asset_provenance`、内网 / 云来自 `asset_observations`，`coverage` 最近时间按域取数，默认排除已归档。
- 为 1.4 的索引与深分页保留 `EXPLAIN (ANALYZE, BUFFERS)` 记录（测试企业数据，至少 1 万条外网 / 1 千条内网）。

### 8.2 Web

- `npx tsc --noEmit`、`npx biome check <changed files>`、`$env:NEXT_EXPORT="1"; npx next build`。
- `assets-page.reducer.test.mjs`（`--import ./scripts/register-alias.mjs`）回归；`npm run test:i18n` 确认五套词典 key 对齐。

### 8.3 手工验收（使用专用测试企业）

- M1：外网按 `priority` 排序（asc 被 400 拒绝）、按评级筛选；企业页看到 Top 资产并跳转到详情；无评分企业空态。
- M2：内网 / 云排序与方向、CSV / JSON 200000 与 XLSX 100000 导出（含截断头）、多选批量归属与标签；`unassigned` 数据源只读但可迁入企业；外网批量归属后跑一次归因重算确认不回退且子表 scope 一致；保存视图与列配置；深分页保护。
- M3：内网 / 云触发或构造一条疑似重复候选 → 预演 → 合并 → 查审计与引用（外网继续走既有 duplicates / merge 回归）；查看内网 / 云字段来源（当前主张 + 被压下的主张及原因，不是“历史时间线”）；未归属批量归属 / 建议归属 / 归档恢复（含归档过滤矩阵抽查）；新鲜度筛选与 `last_seen asc` 口径。
- M4：企业页分析与快照对比；关系安全修复前后对比与审核；agent `search_asset_plane` / `list_assets` 与页面同 scope、同归档排除口径一致。
- 验收产生的测试数据在结束后清理干净。

## 9. 验收清单

- [x] 1.1 外网 `sort=priority`、`priority_band` / `scored` 过滤（7 个 `Query*Sorted` 分支共用谓词）、URL 持久化、单测
- [x] 1.2 企业页「重点资产」与「风险构成」，跳转详情，空态
- [x] 1.3 三域排序与方向对齐（外网不加 `name / missing`；`priority` 仅降序）、导出（CSV / JSON 200000、XLSX 100000 + 截断头）、多选批量归属与标签、外网批量接口与 explicit 归属（含三域共用 `syncRefOwnerScopeTx` 子表同步；内网 / 云 `ReassignOwner` 的 `asset_identifiers / asset_field_claims` 同步修复）、标签筛选
- [x] 1.4 保存视图、列配置、结构化筛选（真实列）、深分页保护、`EXPLAIN` 留档
- [x] 2.1 内网 / 云疑似重复候选、递归引用盘点、合并预演、单条可审计合并、`merged_into` 跳转；外网既有 canonical 合并不变
- [x] 2.2 内网 / 云字段级来源接口（复用 `asset_field_claims`）与详情展示；外网继续 `asset_provenance`
- [x] 2.3 批量归属、内 / 外网建议归属、归档 / 恢复与归档过滤矩阵
- [x] 2.4 `freshness` 字段、筛选、badge、`last_seen asc` 与 `missing` 次级排序口径统一（不新增排序键）
- [x] 3.1 企业资产分析接口与三张卡片
- [x] 3.2 关系可见性安全前置修复、`relation_id / evidence` 出参、确认 / 否定、按关系筛选（与 3.2 新功能同一提交合入，未单独拆分安全提交，见第 11 节）
- [x] 3.3 企业快照与对比、跨域导出（xlsx 分 sheet / csv zip）
- [x] 3.4 Agent 与页面共用查询规范化（`search_asset_plane` / `list_assets`），scope 不扩权（`db/asset_query_norm.go` 统一校验与默认值；`search_asset_plane` 新增 `relation_kind / has_relation`；`list_assets` 保持 DSL 必填、不加 `plane`）
- [x] 全部条目的五套 i18n 词典同步；Go / PG / Web 验证通过（1.1–3.4 全部完成）

## 10. 风险、非目标与回滚

- **优先级语义风险**：`priority_score` 可为 `NULL`，未评分与 `insufficient_data` 必须区分；`stale` 只做同分降权（与 `AttachAssetPriorities` 一致，不能写成“过期分一律靠后”）；`recompute_pending / error` 会原样出参，UI 必须按 `score_status` 标注；内网 / 云没有评分，界面不得暗示有。
- **性能风险**：`sort=priority` 的 LATERAL 在极大数据量下可能变慢；先以索引 + `EXPLAIN` 验证，不达标时再评估写时汇总列（非本轮）。`attrs_json` 为计算值，本轮不对其建索引。
- **批量风险**：部分成功必须如实展示；任何批量写都要有上限与逐条结果。
- **归属一致性风险（含既有缺陷）**：已定方案——`asset_refs.owner_scope_id` 为访问权威，显式归属、`RecomputeAttribution` 与内网 / 云 `ReassignOwner` 都必须调用三域共用的 `syncRefOwnerScopeTx` 同步所有 `owner_scope_id` 子表（`asset_observations / asset_identifiers / asset_field_claims / asset_relations` 等，`asset_entry_scores` 无该列）并清理跨 scope 关系；现状 `applyPlaneOwnerMoveTx` 未同步 `asset_identifiers / asset_field_claims`，属已确认的既有缺陷，必须先修；风险在实现枚举不全，必须用 `information_schema` 检查 + 单测锁定，否则列表、评分、关系、字段来源会看到不同归属。
- **合并风险**：本轮只做内网 / 云；引用图除 30+ 张直接引用 `asset_refs(id)` 的表外，还包含指向资源域主对象 `ref_id` 主键的二级外键，必须递归枚举并走表处理器注册表，未注册表 fail-closed；外网 `assets` 权威模型与触发器镜像不在本轮合并设计中。
- **关系可见性风险**：已确认 `AssetLinksForRef` 与其它直接读取 `asset_relations` 的路径缺少 owner scope 谓词，会向仅可见一端的主体暴露另一端 `display_name` 与计数；作为 3.2 前置安全修复先合入，不与新功能混做。
- **归档风险**：归档只影响默认可见性，不删除数据；过滤点覆盖三域列表 / 统计 / 导出 / 企业页 / 建议 / Agent，详见 2.3 矩阵；重新观测不自动恢复，恢复必须能回到原归属。
- **导出风险**：XLSX 因 excelize 需整本工作簿，上限保持 100000，不宣称流式；外网 offset 分页导出在并发写下可能漏 / 重（既有实现，本轮不改），内网 / 云用 `REPEATABLE READ` 避免。
- **回滚**：所有迁移均为追加列 / 表 / 索引，回滚只需下线对应 UI 与路由，列可保留；无破坏性数据变更。
- **非目标**：不重做既有 DSL / 截图 / 补全链路；不做自动合并、自动归属、自动归档、自动物理删除；不做企业级 ACL 与共享视图；不做字段历史表；不新增扫描能力；不新增报告模板；不修改 `0109` ～ `0137` 已应用迁移；不自行打 tag 或发布 Release。

### 关键决策（已定案，实施按此执行）

1. `recompute_pending / error` 的分数**不降权**，与 `AttachAssetPriorities` 保持一致，仅在徽标上标注状态。
2. `sort=priority` 只支持降序；`order=asc` 返回 `400 invalid_order`，不实现“低分优先”。
3. 外网导出上限维持现状：CSV / JSON 200000、XLSX 100000；如需统一另立任务并评估内存。
4. 合并本轮限内网 / 云；目标已有 `merged_into_ref_id` 时解析到最终根，禁止成环；外网继续既有 canonical 合并。
5. 字段级来源本轮限内网 / 云；外网继续 `GET /api/assets/{id}/provenance`（`asset_provenance`），不伪造逐字段主张。
6. 外网归属权威为 `asset_refs.owner_scope_id`，显式归属与归因重算都必须同步全部 `owner_scope_id` 子表；允许覆盖已有 `explicit` 归属但必须填 `reason` 并写审计。
7. `AssetLinksForRef` 越权是已确认缺陷：作为 3.2 的前置安全修复单独提交，所有 `asset_relations` 读取点统一谓词。
8. 归档只能人工恢复，重新观测不自动恢复；过滤范围按 2.3 矩阵执行。
9. `last_seen` 升序与 `missing` 次级 `last_seen` 统一 `NULLS FIRST`（会改变既有内网 / 云 asc 排序的空值位置，需在变更说明里写明）。
10. 跨域导出定案：xlsx 按域分 sheet，csv 返回 zip（每域一个 CSV）。
11. 本轮不引入企业级 ACL；未来引入时再评估保存视图共享与企业隔离列表。
12. 外网批量归属目标只允许真实 `company`（不接受 `unassigned` 作为目标；`company_source='explicit'` 且 `company_id IS NULL` 语义未定义，迁回未归属另立方案）。
13. 归属子表同步抽成三域共用的 `syncRefOwnerScopeTx`，同时修复内网 / 云 `ReassignOwner`（`applyPlaneOwnerMoveTx`）未同步 `asset_identifiers / asset_field_claims` 的既有缺陷；`asset_entry_scores` 无 `owner_scope_id`，不在同步范围。
14. 字段来源：`set_union` 的成员不产生 `rejected`；`rejected` 只列落选主张（`scalar / immutable` 的其余主张、`snapshot_set` 的落选 snapshot），`reason` 取首个分出高下的排序键。
15. `task_asset_refs` 保留 `role` 维度，合并只对 `(task_id, asset_ref_id, role)` 三元组全同去重；`resource_ref_assets` 唯一冲突保留 target、删除 source 重复映射。
16. 既有 `/api/assets` 列表的 `switch` 分支优先级本轮不改（`quality + dsl` 仍以 `quality` 为准等），新过滤键对所有分支生效；`sort=priority` 的 LATERAL 通过共享片段注入 7 个 `Query*Sorted` 分支。

## 11. 实施记录（留空，实施时填写）

| 日期 | 里程碑 | 提交 | 说明 |
| --- | --- | --- | --- |
| 2026-12-19 | M1 / 1.1 | 本次提交 | 落地外网风险优先级排序与评级筛选。后端：`db.AssetListFilter{PriorityBand, Scored}` + 共享最高入口分 LATERAL（与 `AttachAssetPriorities` 同序，`stale` 为查询时 CASE）注入 7 个 `Query*Sorted` 与对应 `Count*`；`ParseAssetSort` 新增 `priority`（仅降序，`asc` → `400 invalid_order`）；`priority_band` / `scored` 白名单校验；`/api/assets/facets` 新增 `priority_bands` 六档计数（`PriorityBandCounts` 复用同一 LATERAL）。前端：排序新增“风险优先级”（方向按钮对 priority 隐藏）、`sort / order / priority_band / scored` 持久化到 URL 且切域清理、侧栏“风险评级”分组（紧急/高/中/低/证据不足/尚未评分，带计数，单选可清除）并同步到导出。未创建候选索引迁移 `0138_asset_entry_score_ref_index.sql`：部署库 `EXPLAIN` 显示 LATERAL 走既有 `uq_asset_refs_local` + `asset_entry_scores(asset_ref_id, …)` 唯一索引，每个资产候选约 2 行；后续迁移编号按 6.2 前移为 `0138` ～ `0144`。验证：Kali `go build ./...` / `go vet` / `db` 全量 + 新增 server 用例通过；Web `tsc --noEmit` / `biome check` / `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-19 | M1 / 1.2 | 本次提交 | 落地企业页「重点资产」与「风险构成」。后端：新增 `GET /api/companies/{id}/risk-assets?limit=10`（`perm.View`，`limit` 上限 50，企业不存在 404，与 `GET /api/companies/{id}` 同口径不发明企业级 ACL）；`db.TopPriorityAssets` 复用 1.1 的最高入口分 LATERAL 与 `priority` 全序，只返回有存储评分记录的外网资产（含 `insufficient_data`，每条带 `score_status`，`stale` 查询时判定）；评级六档计数复用 `PriorityBandCounts`，`total_scored` 为有评分记录资产数、`total` 为外网资产总数；内网 / 云新增 `db.TopGapItems` 按缺失字段数量降序、`last_seen` 倒序、`ref_id` 倒序取前 N，`scored:false` 且不使用 score 字段，企业尚无内网 / 云归属范围时返回 `[]` 而非报错。前端：企业详情页公司卡片下新增两张卡片（`companies/detail/_components/company-risk-assets.tsx`）——「重点资产」带三域分段切换，外网显示评级徽标 + 分数 + 入口类型 + 评分状态说明，内网 / 云显示 `kind` 与缺失字段 chips，点击跳 `/function/assets?...&ref=…` 复用三域既有 `ref` 深链；「风险构成」为已评分资产横向堆叠条 + 五档计数 / 占比 + 未评分单列，无评分数据时显示空态文案而不显示 0 分；复用导出的 `priorityStatusNote`。五套 i18n 各新增 8 个 key。无新迁移（`0138` 起的迁移属 1.3 及以后）。验证：Kali `go build ./...` / `go vet` / `gofmt` 通过，新增 `TestTopGapItemsOrdersByMissingFieldCount`、`TestAssetPrioritySortAndFilters` 扩展断言、`TestCompanyRiskAssetsHTTP` 通过，`./db` 全量（282.9s）与 `./server` 全量（165.4s）通过；Web `tsc --noEmit` / `biome check`（0 error）/ `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-19 | M1 / 1.3 | 本次提交 | 落地三域工具对齐。后端：新增三域共用的 `syncRefOwnerScopeTx` 与 `information_schema` 注册表，`RecomputeAttribution` 和内网 / 云 `applyPlaneOwnerMoveTx` 统一接入，修复 `asset_identifiers / asset_field_claims` 在归属迁移后残留旧 scope 的既有缺陷；新增 `AssetStore.ReassignExternalOwner`（写 `company_source='explicit'`、同步全部 `owner_scope_id` 子表、清理跨 scope 关系并计入 `dropped_relations`、写审计）；迁移 `0138_asset_ref_tags.sql` 为 `asset_refs` 增加 `tags` 与 GIN 索引；标签 service 统一执行去首尾空白、大小写不敏感去重、单资产 ≤20 个 / 单标签 ≤32 字符，历史超限只读兼容、写入按最终集合校验并写 `asset_scope_audit`；新增 `GET /api/asset-planes/{plane}/items/export`（CSV / JSON 200000、XLSX 100000，同一 `REPEATABLE READ` 快照分页，XLSX 按 kind 分 sheet 并含 Summary，超限带 `X-Suncrow-Truncated: 1`）、`POST /api/asset-planes/{plane}/items/batch/{owner,tags}`、`POST /api/assets/batch/{owner,tags}`（≤100 条、逐条 `{ok,error_code,error}`、外网归属 `reason` 必填、目标仅真实 company）；列表与导出支持 `tag=`，内网 / 云 facets 返回标签分组。前端：外网、内网 / 云列表均增加表头 / 行复选框、已选计数条、批量归属与标签弹窗（展示部分失败明细，外网归属要求原因）；内网 / 云增加标签侧栏筛选、导出格式弹窗与截断提示；五套 i18n 同步新增 6 个 key。验证：Kali `gofmt` / `go build ./...` / `go vet ./db ./server` 通过；1.3 专项 `db`（注册表覆盖、归因 / 重归属同步、标签规范化与审计、导出快照）与 `server`（真实 mux 路由优先级、批量增删 / 上限 / 无权限、CSV / JSON / 多 sheet XLSX）全部通过；全量 `./db` 与 `./server` 回归通过；Web `tsc --noEmit` / `biome check`（0 error）/ `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-19 | M2 / 1.4 | 本次提交 | 落地规模可用性。后端：迁移 `0139_asset_saved_views.sql` 新增仅属于登录用户的个人保存视图（`user_id` 级联、`plane` 检查、名称唯一、单默认局部唯一索引）；`db/asset_views.go` 与 `/api/asset-views` 实现按域列表、创建、重命名 / 默认 / 查询更新、删除，跨用户一律 404，每域 30 个、名称 40 字符，`query_json` 按域白名单校验且 `visible_columns` 单独校验列白名单；内网 / 云增加真实列精确筛选（主机操作系统、工作组、主机名、FQDN、缺失字段、IP；云租户、服务商、环境、同步状态，非租户对象经租户引用关联），筛选与导出共用同一结构化定义；三域列表 `offset > 10000` 返回 `400 offset_limit_exceeded`，导出不受限。迁移 `0140_asset_plane_filter_indexes.sql` 仅新增 `(owner_scope_id, operating_system)`。`EXPLAIN (ANALYZE, BUFFERS)` 在 10000 外网 / 1000 内网 / 500 云租户测试数据上确认：内网操作系统筛选由顺序扫描改为 Bitmap Index Scan；缺失字段 GIN 与云单列索引无稳定收益，不囤积。前端：三域共用「视图」菜单（保存当前筛选 / 排序 / 列、应用、重命名、删除、默认）与「列」菜单（至少一列、本地记忆）；内网 / 云结构化筛选、查询和列配置写入 URL / `localStorage`，保存视图切换 type 时保留筛选与查询，外网应用跨 tab 视图时携带 DSL 并与 URL 同步。验证：Kali `gofmt` / `go build ./db ./server ./cmd/...` / `go vet ./db ./server`、1.4 专项与 `./db ./server` 全量回归通过；Web `tsc --noEmit` / `biome check`（0 error）/ `NEXT_EXPORT=1 next build` / `npm run test:i18n` / reducer 用例通过。 |
| 2026-12-19 | M2 / 2.2 | 本次提交 | 落地内网 / 云字段级来源。后端：新增 `GET /api/asset-planes/{plane}/items/{refId}/field-provenance`（`perm.View`），复用 `Detail` 的作用域可见性（跨 scope 404），直接读取 `asset_field_claims`，不新增迁移；`FieldProvenance` 按字段分组返回 `current / policy / members / rejected`，排序与折叠复用 `sortFieldClaimRows` / `projectFieldClaims`，`reason` 取首个分出高下的排序键；`scalar / immutable` 其余主张进 `rejected`，`set_union` 所有成员进 `members` 且不产生 `rejected`，`snapshot_set` 仅落选快照进 `rejected`；`ClaimFieldAllowed` 覆盖观测字段与归一化后的稳定标识字段并显式排除 `extra` 等传输字段。缺失字段来自详情 `MissingFields`，没有原因不伪造。响应经 `RedactJSONValue` 脱敏。前端：内网 / 云详情抽屉新增「字段来源」区域，显示当前值、来源 / 方法与时间、置信度 / 优先级、策略、展开后的生效来源与落选主张及原因，并补充缺口原因展示；不提供同来源历史时间线。验证：Kali `gofmt` / `go build` / `go vet`、`TestClaimFieldAllowedIncludesNormalizedIdentifierAliases`、`TestAssetPlaneFieldProvenance`、`TestAssetPlaneFieldProvenanceAPI` 与 `./assetplane ./db ./server` 全量回归通过；Web `tsc --noEmit` / `biome check --diagnostic-level=error` / `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-19 | M3 / 2.1 | 本次提交 | 落地内网 / 云疑似重复建议、合并预演与可审计合并（外网 canonical 合并不变）。迁移 `0141_asset_ref_merge.sql` 为 `asset_refs` 增加 `merged_into_ref_id / merged_at / merged_by` 与局部索引；`db/asset_merge.go` 现场递归枚举指向 `asset_refs(id)` 的外键闭包并匹配 41 张表处理器注册表（未注册表 fail-closed 返回 `unsupported_table`），`MergePreview` 事务内执行后回滚不写库，`Merge` 单事务执行并写 `asset_scope_audit(action='asset_merge')`，目标合并链递归解析、禁环，source 仅标记不物理删除；观测 / 关系（含自环与去重）/ identifiers superseded / field claims 重投影 / 评分标脏 / finding / task（按 `role`）/ resource 映射 / 候选 superseded 专项合并。`db/asset_merge_duplicates.go` 以 `candidate:duplicate_suspect:<rule>:<hash>` 写入 pending 候选（共享 IP、共享 MAC、身份稳定标识、云对象外部 ID），不自动合并。接口：`POST /api/asset-planes/{plane}/merge-preview`（View）与 `.../merge`（Operate，reason 必填），仅内网 / 云。列表 / facets / overview / 关系统计 / 导出 / Agent 读取默认排除已合并 ref；访问已合并 ref 的详情 / links 自动解析到最终根并返回 `merged_from_ref_id`。前端：治理面板新增「疑似重复」分组（仅内网 / 云），展示规则、双方 ref、共同标识与置信度，支持交换方向、递归引用盘点、字段冲突取舍与必填原因；详情对已合并 ref 展示提示与「打开最终资产」。验证：Kali `gofmt` / `go build ./db ./server ./cmd/...`、`TestAssetMerge*` 与 `TestAssetMergeRoutesResolve|TestAssetPlaneMergeAPI` 通过，`./db ./server` 全量回归通过；Web `tsc --noEmit` / `biome check --diagnostic-level=error` / `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-20 | M3 / 2.3 | 本次提交 | 落地未归属治理与归档 / 恢复。迁移 `0142_asset_ref_archive.sql` 为 `asset_refs` 增加 `archived_at / archived_by / archive_reason` 与局部索引（三域共用）；`db/asset_archive.go` 实现单条 / 批量归档与恢复（归档必填原因、写 `asset_archive / asset_restore` 审计、幂等、跨 scope 404 语义）、外网归档信息附加、只读归属建议（外网已批准域名规则；内网 / 云受数据库层“必须归属企业”约束，未归属队列恒空）与按 30 天阈值的建议归档列表。接口：`PATCH /api/asset-planes/{plane}/items/{refId}/archive`、`POST .../items/batch/archive`、`GET .../owner-suggestions`、`GET .../archive-suggestions` 及外网 `/api/assets/{id}/archive`、`/api/assets/batch/archive`、`/api/assets/owner-suggestions`、`/api/assets/archive-suggestions`，全部按域做 owner scope 授权。归档过滤矩阵：三域列表 / count / facets / overview / missing / 质量 / health / 企业统计 / 导出 / 建议队列 / Agent 读取默认排除已归档，列表支持 `archived=true` 仅看已归档；详情与 finding / task 引用保留并返回 `archived_at`；relations 返回 `other_archived`；合并拒绝已归档端点；重新观测不清除归档，恢复回原归属。前端：三域列表新增「仅看已归档 / 返回在用」切换、行内已归档徽标、批量归档 / 恢复（必填原因弹窗）、详情抽屉归档 / 恢复按钮；外网资产详情与关系面板、finding 资产引用展示已归档标记；治理面板新增「归属与归档」分组（归属建议、确认后批量归属、长期未见资产建议归档）。验证：Kali `gofmt` / `go build ./db ./server ./cmd/...`、`TestAssetArchive*` / `TestAssetOwnerSuggestions` 与 `./db ./server` 全量回归通过；Web `tsc --noEmit` / `biome check --diagnostic-level=error` / `NEXT_EXPORT=1 next build` / `npm run test:i18n` 通过。 |
| 2026-12-20 | M3 / 2.4 | 本次提交 | 落地三域新鲜度标识与筛选。后端：统一使用数据库 `now()` 的分类 SQL（active ≤ 7 天、aging 7～30 天、stale > 30 天或空值），外网按 `assets.last_seen`，内网 / 云按设计口径改为 `asset_refs.last_seen`（空值归 stale）；`Asset` 与 `AssetPlaneItem` 返回 `freshness`，三域列表 / facets / `AssetListFilter` 支持 `freshness=active|aging|stale` 并以 `400 invalid_freshness` 拒绝非法值；`last_seen` 升序及 `missing` 次级 `last_seen` 升序统一 `NULLS FIRST`，CSV / JSON / XLSX 导出列加入 freshness；Agent `list_assets` / `search_asset_plane` 接入 freshness 且与页面共用校验、过滤、排序，默认排除归档。前端：三域侧栏增加新鲜度分组与计数，外网 URL 持久化并写入保存视图，外网与内网 / 云列表行显示活跃 / 变旧 / 陈旧 badge，详情同步展示；五套 i18n 同步。验证：Kali `gofmt` / `go build ./db ./server ./cmd/... ./agent`；带 PostgreSQL 的 `Freshness|AssetSort|AssetPlaneOrderClause` 定向测试（边界 7/8/30/31 天空值、三域筛选 / facets / 排序 / 空值优先、导出列、API 400）通过；Web `tsc --noEmit` / `biome check --diagnostic-level=error` / `npm run test:i18n` 通过。 |
| 2026-12-20 | M3 / 3.1 | 本次提交 | 落地企业资产分析（趋势 / 来源构成 / 覆盖度）。后端：新增 `GET /api/companies/{id}/asset-analytics?days=7|30|90`（`perm.View`，企业不存在 404，非法 days 返回 `400 invalid_days`，缺省 30）；`db.CompanyAssetAnalytics` 按 `asset_refs.first_seen` 以 UTC 自然日聚合三域首次进入资产面的数量（排除已归档与已合并 ref，响应标明 `timezone=UTC`）；`source_mix` 外网按 `asset_provenance.source_kind` 经 `assets.company_id` 去重计数、内网 / 云按 `asset_observations.source_kind` 走企业 scope（响应按域返回 `source_table`）；`coverage` 外网以 `quality=suspicious` 为缺口口径（`gap_basis=quality_suspicious`）并统计 screenshot / HTTP / TLS 覆盖率与 `MAX(asset_provenance.retrieved_at)`，内网 / 云复用 `Overview` 的 total / missing_count（`gap_basis=has_missing`）与内网 app 截图覆盖率、`MAX(asset_observations.last_seen)`；空数据返回 `[]` 而非 `null`。前端：企业详情页新增三列卡片（`company-asset-analytics.tsx`）——资产增长迷你堆叠柱状图与 7/30/90 天切换、三域来源构成占比条与 source_kind 列表、覆盖度进度条与最近观测时间及口径说明，空数据展示空态，各域可下钻到带 `owner_scope` / `plane` 预置筛选的资产页；五套 i18n 同步新增 16 个 key。验证：Kali `gofmt` / `go build ./db ./server ./cmd/... ./agent`；新增 `TestCompanyAssetAnalyticsGrowthUTCWindowAndExclusions`、`TestCompanyAssetAnalyticsSourceMix`、`TestCompanyAssetAnalyticsCoverage`、`TestCompanyAssetAnalyticsHTTP` 通过；`TestAssetPlaneArchiveSuggestions` 夹具补 `asset_refs.first_seen/last_seen` 同步（与生产 ingest 一致）后复测通过；Web `tsc --noEmit` / `biome check --diagnostic-level=error` / `npm run test:i18n` / `NEXT_EXPORT=1 next build` 通过。 |
| 2026-12-20 | M4 / 3.2 | 本次提交 | 落地关系证据、人工确认 / 否定与按关系筛选。迁移 `0143_asset_relation_review.sql` 增加 `review_state / reviewed_by / reviewed_at / review_reason`、`(owner_scope_id, review_state)` 索引，并按 `confirmed_at IS NOT NULL` 一次性回填 `confirmed`。安全修复：`db/asset_relation_visibility.go` 抽出关系可见性谓词（`owner_scope_id` 在请求作用域内、对端 `asset_refs.owner_scope_id = r.owner_scope_id`、`rejected` 默认隐藏），统一接入 `AssetLinksForRef` 的计数与列表、`AssetPlaneStore.relations`、`structuredTrusts`（另补 `other_d.status <> 'deleted'`）、`relationStats`、`intranetItemSQL` 的 `trust_count / trust_partners / relation_kinds`、`cloudItemSQL` 的 `linked_ad_domains / linked_hosts`、按关系筛选与 facet；`/api/assets/{id}/links` 由 external `asset_refs.owner_scope_id` 构造 currentOwner 后走 `authorizeAssetPlaneScope`，内网 / 云 links 沿用请求 scope。审核：`db.ReviewRelation` 与 `POST /api/asset-relations/{id}/review`（confirm / reject、reject 必填原因 ≤500、`decision` 白名单 `400 invalid_decision`、跨 scope 与脏关系一律 404、`perm.Operate`、写 `asset_scope_audit` action=`asset_relation_review`、confirm 不覆盖已有 `confirmed_at`、reject 清空 `confirmed_at`）。出参：关系补 `relation_id / evidence / review_state / reviewed_by / reviewed_at / review_reason`，`evidence` 经 `db/asset_relation_evidence.go` 白名单键过滤并截断到 200 字符。筛选：三域列表 / facets / 导出 / 保存视图支持 `relation_kind`（实际写入值白名单，拒绝非法值）与 `has_relation=true|false`，links 支持 `include_rejected=true`。合并：`asset_merge.go` 按 `rejected > confirmed > unreviewed` 合并审核结论（`reviewed_at` 取较新，`reviewed_by / review_reason` 随胜出结论），被拒绝关系重新观测不复活。前端：`asset-links-panel.tsx` 展示审核状态 / 审核人 / 时间 / 原因、确认按钮、内联否定理由表单（必填）、evidence 折叠、显示 / 隐藏已否定关系，仅 `canOperate` 可审核；外网资产页与内网 / 云面板侧栏增加「关联」分组（关系类型分组、仅有关联 / 仅无关联），URL 持久化、导出与保存视图接线；`asset-relation-labels.ts` 补齐实际 relation kinds 的中英文名并保留 `owns / has_permission` 旧数据兼容。五套 i18n（`zh-CN / fr / pt-BR / tr / vi`）同步新增 11 个 key。验证：Kali `gofmt`、`go build ./db ./server ./cmd/... ./agent` 通过；`./server` 全量测试通过（约 166.8s）；`./db` 全量测试仅既有无关用例 `TestResolveScanScopeExpandsCompanyAssets` 因随机 IP 与已有资产碰撞 `uq_av2_ip` 失败，单独复跑通过，其余全部通过。Web `npx tsc --noEmit`、`npm run test:i18n`（11 tests）、`biome check --write`（无 error）与 `NEXT_EXPORT=1 next build` 通过。注：设计原要求安全修复先于新功能单独提交，实际因两者在同一批文件内交织，本次合并为一个提交，提交说明已显式标注包含可见性安全修复。 |

| 2026-12-20 | M4 / 3.3 | 本次提交 | 落地企业级资产快照、双快照对比与跨域导出。迁移 `0144_company_asset_snapshots.sql` 新增 `company_asset_snapshots`（`id BIGSERIAL PRIMARY KEY`、`company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE`、`created_by TEXT NOT NULL DEFAULT ''`、`created_at TIMESTAMPTZ NOT NULL DEFAULT now()`、`note TEXT NOT NULL DEFAULT ''`、`summary_json JSONB NOT NULL DEFAULT '{}'`）与 `(company_id, created_at DESC, id DESC)` 索引。`db/company_asset_snapshots.go`：`CreateCompanyAssetSnapshot` 冻结快照摘要——三域计数（取自同一快照的覆盖度合计，外网含 suspicious 质量资产，与「覆盖度」卡片一致）、外网评级分布（复用 `PriorityBandCounts`，quality=ok 且排除归档）、关系统计（复用 `relationStats`，排除已合并端点、已否定关系与跨 scope 脏关系）、覆盖度（复用 `companyExternalCoverage` / `companyPlaneCoverage`）、缺失 Top（内网 / 云 `TopGapItems` 各 10 条）；全部默认排除已归档与已合并 ref；`note` 按 rune 限制 ≤500；`ListCompanyAssetSnapshots` 按 `created_at DESC, id DESC` 返回（默认 50、上限 100），`GetCompanyAssetSnapshot` 带 `company_id` 约束（跨企业查不到，返回 404 语义）。接口：`POST /api/companies/{id}/asset-snapshots`（`perm.Operate`，body `{note}` 可省略，空 body 视为空备注，超长 `400 snapshot_note_too_long`，返回 201）、`GET /api/companies/{id}/asset-snapshots`（`perm.View`，返回 `{company_id, snapshots}`）、`GET /api/companies/{id}/asset-snapshots/{sid}`（`perm.View`，不存在或跨企业 404）；企业不存在均 404。跨域导出 `GET /api/companies/{id}/assets/export?format=xlsx|csv`（`perm.View`，`format` 缺省 `xlsx`，非法 `400 invalid_format`）：`xlsx` 输出 `external / intranet / cloud` 三个 sheet（外网复用 `assetExportColumns / assetCSVRow / assetXLSXRow`，内网 / 云复用 `assetPlaneExportColumns / assetPlaneExportCSVRow` 列白名单），单工作簿总行数上限 100000，截断置 `X-Suncrow-Truncated: 1`，`Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`，文件名 `company-<id>-assets-<yyyyMMdd>.xlsx`；`csv` 输出 zip，内含 `assets-external.csv / assets-intranet.csv / assets-cloud.csv`（各自 UTF-8 BOM + 表头），三文件合计上限 200000 行（沿用既有 CSV 上限），截断同样带 `X-Suncrow-Truncated: 1`，`Content-Type: application/zip`，文件名 `company-<id>-assets-<yyyyMMdd>.zip`；三域默认排除已归档与已合并；外网导出沿用既有外网导出口径（`COALESCE(quality,'ok')='ok'`），内网 / 云走 `BeginAssetPlaneExport` 只读 `REPEATABLE READ` 事务。前端：企业详情页新增 `company-asset-snapshots.tsx` 卡片——创建快照（内联备注输入，≤500 字）、`Export XLSX` / `Export CSV (ZIP)` 下载与截断提示、基准 / 目标快照下拉选择、分组差异表（资产规模、评级分布、覆盖度、缺失字段 Top；每个指标显示前值 / 后值 / 变化，变化同时用箭头（↑ / ↓ / →）、正负号、数值与颜色表达，不只依赖颜色）、快照历史列表（时间、备注、创建人、三域计数与总数）。五套 i18n 同步新增 31 个 key。验证：Kali `gofmt`、`go build ./db ./server ./cmd/... ./agent`、`go vet ./db ./server` 通过；`TestCompanyAssetSnapshotsCaptureAndExcludeInactive`、`TestCompanyAssetSnapshotNoteLimit`、`TestCompanyAssetSnapshotsHTTP`、`TestCompanyAssetsExportHTTP` 通过（覆盖归档排除、评级 / 覆盖度 / 缺失 Top 口径、快照不可变、跨企业隔离、备注长度、xlsx 三 sheet 名称与内容、zip 三个 BOM CSV、非法 format 400、未知企业 404）。Web `npx tsc --noEmit`、`npm run test:i18n`（11 tests）、`biome check --write`（无 error）与 `NEXT_EXPORT=1 next build` 通过。附带修复部署阻塞：`docker-compose.yml` 的 `sliver-server` 服务补 `args: <<: *default-build-args`，`Dockerfile.sliver-server` 两个 stage 显式声明 `HTTP_PROXY / HTTPS_PROXY / ALL_PROXY / NO_PROXY` 构建参数，使 Kali 等无法直连 GitHub 的环境可通过构建代理下载 sliver-server，不再卡死在 `curl`。 |

| 2026-12-20 | M4 / 3.4 | 本次提交 | 落地 Agent 查询口径与资产页统一。新增 `db/asset_query_norm.go` 只读查询规范化层：`NormalizeAssetListQuery(AssetListQueryParams)` 统一校验 `ParseAssetSort`（`last_seen / created_at / updated_at / priority`，`priority` 仅降序，`asc` → `invalid_order`）、`priority_band`（大小写与空白归一后白名单校验）、`scored`、`freshness`（`ParseAssetFreshness`）、`tag`（`ValidateAssetTagFilter`）、`relation_kind`（实际写入值白名单）与 `has_relation`，返回规范化后的 `AssetSort` + `AssetListFilter`（零值 `Archived` 即默认排除归档）；`NormalizeAssetPlaneQuery(AssetPlaneQueryParams)` 统一 `NormalizeAssetPlaneSort`、`freshness / tag / relation_kind / has_relation`，错误码与 HTTP 一致（`invalid_sort / invalid_order / invalid_freshness / invalid_tag / invalid_relation_kind`）。接线：`server/assets.go` 的 `parseAssetListQuery`（`/api/assets`、`/api/assets/export` 等共用）、`server/asset_planes_api.go` 的 `listAssetPlaneItems`、`server/asset_plane_export.go` 的 `exportAssetPlaneItems` 全部改走上述函数；`agent/asset_plane_tools.go` 的 `search_asset_plane` 新增可选 `relation_kind` 与 `has_relation`（与页面同一白名单与默认值，`AssetPlaneFilter` 计数与列表共用谓词），`agent/tools_insert.go` 的 `list_assets` 改走 `NormalizeAssetListQuery`（保持 DSL 必填、不新增 `plane`、排序错误仍带 `sort error:` 前缀，未传新参数行为与基线一致）。不扩权：Agent 仍只读任务已批准企业 scope（`TaskApprovedCompanyIDs` / `resolveTaskAssetPlaneScope` / `QueryDSLInScopeSorted` 的 `target` CTE），行级脱敏保持 `redactAssetPlaneValue`。测试：`db/asset_query_norm_test.go` 覆盖空参数默认值、`priority asc` 拒绝、各字段白名单与 tag 超长；`agent/asset_query_parity_pg_test.go` 的 `TestSearchAssetPlaneUsesSharedNormalizationPG` 逐项对比 `search_asset_plane` 与同 scope `ListItems` 的结果集合与顺序（默认 / `last_seen asc` / `name asc` / `freshness=stale|active` / `tag=prod` / `relation_kind=member_of` / `has_relation=true|false`），并验证默认排除已归档、不可见他企业主机、非法参数与越权 `company_id` 被拒绝；`TestListAssetsUsesSharedNormalizationPG` 对比 `list_assets` 与 `QueryDSLInScopeSorted`（默认 / `last_seen asc` / `priority` / `freshness=stale` / `tag=web` / `scored=true` / `priority_band=high`），验证默认行为与旧 `QueryDSLInScope` 一致、归档与他企业资产不泄漏、`dsl` 必填与 `priority asc` / 非法排序 / 非法过滤值被拒绝。验证：Kali `gofmt`、`go build ./db ./server ./cmd/... ./agent`、`go vet ./db ./server` 通过；`./db` 规范化单测、`./server -run 'Asset|Relation|Company'`（约 12s）、`./agent -run 'AssetPlane|AssetQuery|ListAssets|SearchAssetPlane|AssetPriority'` 通过。 |

## 附录 A：第二轮复审记录（基线 `787ecd27`）

本轮逐项核对代码后修正了以下问题，方案以此处结论为准：

1. **优先级排序语义写错**：原稿写成“`stale` 状态排在新鲜分之后”，与 `AttachAssetPriorities` 实际顺序（分数优先，`stale` 仅同分降权）不符；已改为与其逐项一致，并补充 `recompute_pending / error` 原样出参的核实备注。
2. **导出常量不一致**：原稿自造 50,000 行上限与 `X-Suncrow-Truncated: true`；改为与既有 `exportAssets` 一致的 `assetExportMaxRows = 200000`、`X-Suncrow-Truncated: 1`，并支持 `xlsx`。第三轮进一步核对出 XLSX 独立上限为 100000，见附录 B。
3. **“同企业共享视图”无法执行**：架构没有企业级 ACL（`server/asset_planes_api.go:24`），共享视图与多处“跨企业不可见”表述已删除；保存视图改为个人视图。
4. **误以为字段来源需要新表**：`asset_field_claims`（`0130`）已保存逐字段主张与 `fieldClaimOutranks` 规则；2.2 改为直接出参，删除原 `0140_asset_field_provenance` 迁移；同来源历史本就没有保存，明确本轮不做历史时间线。
5. **关系出参现状写错**：`links` 已返回 `confidence / source_kind / source_id / confirmed_at`（`AssetPlaneRelation`），缺的是 `relation_id` 与 `evidence`；审核改为仅在 `asset_relations` 追加 `review_state` 等列（`0141`），不动 `state` 约束。
6. **`unassigned` 写语义写错**：未归属的**数据源配置**只读（C1），但未归属资产可由具备 `View` + `Operate / ApprovePolicy / SystemAdmin` 的主体改归属（既有 `PATCH .../owner` 即如此）；批量归属、归档、建议归属已按此口径改写。
7. **外网不能简单“对齐 name / missing / 标签存储”**：`assets` 没有统一 `name` 列与 `missing_fields`；外网标签沿用 `assets.tags`，仅内网 / 云新增 `asset_refs.tags`。外网批量归属写明要置 `company_source='explicit'`，并标注子表 `owner_scope_id` 未必同步的风险。
8. **Agent 工具名与契约写错**：补上 `search_asset_plane`，并说明 `list_assets` 因 DSL 必填不加 `plane` 参数；`list_assets` 走独立的 `QueryDSLInScope`，需单独补排序与 `AttachAssetPriorities`。
9. **新增关系可见性风险**：`AssetLinksForRef` 的 other 端点未做 owner scope 过滤，可能泄漏不可见企业的 `display_name`，列为 3.2 的前置修正。
10. **新鲜度排序冗余**：删除 `sort=freshness`，最久未见复用 `last_seen asc`；指出 `last_seen` 升序 `NULLS LAST` 与空值归 `stale` 的口径冲突，要求统一为 `NULLS FIRST`。
11. **合并范围被低估**：实查有 24+ 张表外键引用 `asset_refs(id)`，且多处唯一键冲突与关系自环需处理；2.1 已列出表清单、冲突处理、自环删除与目标已合并链的处理要求。
12. **迁移编号冲突**：修正了 `0138` 同时被“筛选索引”和“归档”占用的问题，迁移表重排为 `0134` ～ `0142`。

## 附录 B：第三轮复审记录（基线 `f4e3e5e2`）

> 说明：本附录是第三轮当时的记录；其中的迁移编号（`0134` ～ `0141`）与 `chat_mentions` 等表述已在第四轮后移 / 更正，以正文 6.2 与附录 C 为准。

本轮按当前代码逐项复核后修正：

1. **基线更新**：`main` 从 `787ecd27` 前进到 `f4e3e5e2`；资产路径逻辑未变，相关行号已重新核对。
2. **优先级升序自相矛盾**：原稿一边要求与 `AttachAssetPriorities` 全序一致，一边接受 `order=asc`。已定案 `sort=priority` 只允许降序，`order=asc` 返回 `400 invalid_order`，并写死完整降序键序列与 `NULL` / `stale` 语义。
3. **导出上限写错**：核对出 CSV / JSON `assetExportMaxRows = 200000`（`server/assets.go:481`）与 XLSX `assetExportXLSXMaxRows = 100000`（`server/assets_xlsx.go:14`）是两套常量，且外网 XLSX 要求 `type` 或 `company_id`（`:130`）。1.3、3.3、验收与决策项已按格式分别写清，不再声称全部 200000 或流式。
4. **路由分域不完整**：`validAssetPlane` 只接受 `intranet` / `cloud`（`db/asset_planes.go:245`）；原 6.1 把 export / merge / field-provenance / owner-suggestions / archive 全写成 `{plane}`。已改为 6.1 的三域能力矩阵：外网统一 `/api/assets/...`，内网 / 云 `/api/asset-planes/{plane}/...`，并明确外网新写接口的 scope 解析。
5. **既有合并接口写错**：`POST /api/assets/duplicates/merge` 实为 `POST /api/assets/merge`（`server/server.go:1272`，`SystemAdmin`），已更正。
6. **外网合并模型未覆盖**：外网 `asset_refs` 是 `assets` 触发器镜像，且 `assets` 还被多张表直接引用；原稿只重绑 `asset_refs(id)` 无法合并外网资产。已定案 2.1 本轮只做内网 / 云，外网继续既有 canonical 合并，未来外网合并另立方案。
7. **合并可落地性不足**：补充递归 `information_schema` 枚举（含资源域主对象 `ref_id` 主键的二级外键）、表处理器注册表 + 未注册表 fail-closed、对象表合并与子表重绑顺序、各唯一键冲突规则（observations / relations / identifiers / field_claims 重投影 / entry_scores 重算 / finding / task / chat_mentions）、审计历史保留 source 指向、已归档拒绝合并。
8. **外网归属一致性只写风险**：补充 `asset_refs.owner_scope_id` 权威口径、显式归属与 `RecomputeAttribution` 共用 `syncExternalAssetOwnerScopeTx`、跨 scope 关系清理与审计，并写入验收与测试。
9. **字段来源 / 来源构成与外网模型不符**：核对出 `asset_field_claims` 只在内网 / 云 ingest 写入，`finalizeConnectorTx` 对 external 直接返回（`db/asset_ingest_connectors.go:21`）；2.2 本轮限内网 / 云，外网继续 `asset_provenance`；3.1 的 `source_mix` / 最近观测时间按域取真实来源表。
10. **`snapshot_set` 语义描述错误**：不是“取最新观测来源”，而是按 `fieldClaimOutranks` 选最高排名 snapshot 主张再并入其它非 snapshot 来源集合（`projectFieldClaims`），已更正。
11. **关系越权从“待复核”改为已确认缺陷**：`db/asset_links.go:165` 的计数与 `:175` 的列表无 owner scope 谓词，`other.display_name` 会泄漏；改为 3.2 前置安全修复并枚举全部 `asset_relations` 读取点。
12. **归档只写“所有查询默认追加”不够**：新增归档状态语义（人工恢复、重新观测不恢复、归档随归属迁移、详情可读、合并拒绝）与逐入口过滤矩阵。
13. **标签细节**：外网批量标签补 `add / remove`；`UpdateAssetTags` 现状不写 `asset_scope_audit`，改为补齐；历史超限标签读取放行、写入校验。
14. **其余定案**：`last_seen` 升序与 `missing` 次级 `last_seen` 统一 `NULLS FIRST`；跨域导出定为 xlsx 分 sheet / csv zip；`missing` / 导出 / Agent 共用同一 freshness 与排序生成器；6.1 补全企业快照详情等路由。
15. **迁移编号顺延说明**：基线下最新已提交迁移为 `0133`，但当前工作区存在其它任务未提交的 `0134_company_scoped_egress_snapshots.sql` / `0135_coverage_frontier_lifecycle.sql`；6.2 已注明表内编号仅表示顺序，落地时按最新已合入编号整体顺延，避免编号冲突。

## 附录 C：第四轮复审记录（基线 `679062b0`）

本轮在第三轮成稿基础上再次逐项核对代码，修正如下：

1. **基线前进 + 迁移编号整体后移**：`main` 从 `f4e3e5e2` 前进到 `679062b0`（第四轮），开工前终审时又前进到 `fc455610`；`0134_company_scoped_egress_snapshots.sql`、`0135_coverage_frontier_lifecycle.sql`、`0136_scope_runtime_apply_state.sql`、`0137_risk_intel_matches.sql` 已合入；6.2 的规划编号由 `0134` ～ `0141` 两次后移为 `0138` ～ `0145`，约束 / 非目标的“已应用迁移截至 `0133`”改为 `0137`。附录 B 的编号是当时的历史记录，以本节与 6.2 为准。
2. **1.1 列表查询现状写错（重要）**：`queryAssetList`（`server/assets.go:394`）是优先级 `switch` 分支而非正交组合（`quality` 非空时 `dsl` 被忽略、`unassigned` 时 `task_id` 被忽略、默认分支 `type` 为空强制 `root_domain`），`ORDER BY` 由每个 `Query*Sorted` 的 `pageClauseSorted` 在自己的 SQL 内生成，`assetSelectCols` 已含 `FROM assets`。已改为：既有分支优先级本轮不动，新增 `priority_band / scored / tag / freshness / archived` 通过共享 `assetListFilter` 注入 7 个读取分支与对应 `Count*`；priority LATERAL 以共享 join 片段追加在 `assetSelectCols` 之后；`stale` 必须复用 `AttachAssetPriorities`（`db/asset_priority.go:858`）的查询时 CASE 表达式，不能读 `score_status` 列；新索引 `0138` 只在 `EXPLAIN` 证明现有 `UNIQUE(asset_ref_id, entry_kind, entry_key)` 不够用时创建。
3. **归属同步子表清单写错**：`asset_entry_scores`（`0119`）没有 `owner_scope_id` 列，不在 `syncRefOwnerScopeTx` 范围；并确认既有缺陷——内网 / 云 `ReassignOwner` 的 `applyPlaneOwnerMoveTx`（`db/asset_planes.go:2288`）只同步 `asset_refs`、对象表、`intranet_host_addresses`、`host_directory_bindings`、`asset_observations`、`asset_relations`，**未同步 `asset_identifiers.owner_scope_id` 与 `asset_field_claims.owner_scope_id`**（全仓无其它写路径或触发器补这两张表）。已把同步函数定为三域共用 `syncRefOwnerScopeTx`，要求先修 `applyPlaneOwnerMoveTx`；并明确外网批量归属目标只允许真实 company（不接受 `unassigned`）。
4. **保存视图**：`user_id` 补 `REFERENCES users(id) ON DELETE CASCADE`（与 `0029` 会话 / `0048` 个人绑定同口径）；`plane` 必填，PATCH 不可改 `plane / user_id`，他人视图 404；`visible_columns` 与筛选键分开校验。
5. **合并表清单修正**：`chat_mentions` 表不存在（`0131` 实际是 `resource_ref_assets.asset_ref_id UNIQUE REFERENCES asset_refs(id) ON DELETE SET NULL`），3 处已改；直接 FK 指向 `asset_refs(id)` 的表实为 25 张（补 `scan_import_items.asset_ref_id`）；`task_asset_refs` 主键是 `(task_id, asset_ref_id, role)` 而非 `(task_id, asset_ref_id)`；`asset_relations` 合并补 `first_seen` 取更早、`confirmed_at` 取较早非空、`review_state` 合并优先级；`merged_into_ref_id` 使用 `ON DELETE SET NULL`。
6. **2.2 折叠语义补全**：`set_union` 所有主张都生效、`rejected` 为空；`snapshot_set` 只有落选 snapshot 进 `rejected`；`reason` 取首个分出高下的排序键。
7. **2.3 建议归属**：`status='active'` 明确指 `network_scopes.status`；`cidrs` 是 `TEXT[]`，用 `unnest + ip_address <<= c::inet` 匹配并防护非法 CIDR；删除外网“或列表行返回 `owner_suggestion`”的二选一，定案为独立只读接口。
8. **2.4 新鲜度**：`assets.last_seen` 为 `NOT NULL DEFAULT now()`，删除“实施时核对可空性”的含糊表述；外网 `AssetSort.orderByClause()` 的 `ASC` 默认 `NULLS LAST`，一并统一为 `NULLS FIRST`。
9. **3.1 来源构成**：`asset_provenance` 无 `owner_scope_id`，外网按 `asset_id → assets.company_id` 关联并排除已归档。
10. **3.2 关系可见性读取点补齐**：新增列出 `relationStats`（`:724`）、`intranetItemSQL` 的 `trust_count`（`:848`）/ `relation_kinds`（`:897`，无对端 scope 校验）、`trust_partners` / `linked_ad_domains` / `linked_hosts`（JOIN 已有一致）、`structuredTrusts`（`:1930`，补 `other_d.status <> 'deleted'`）、`relations`（`:2050`，已有）；`assetPlaneItemLinks` 先 `Visible` 再调 `AssetLinksForRef(refID, nil)`，谓词须下沉到 `AssetLinksForRef`。`0144` 迁移补 `confirmed_at IS NOT NULL → confirmed` 回填；`reviewed_by` 为 `TEXT`；`confirm` 用 `COALESCE(confirmed_at, now())`；跨 scope / 不存在一律 404。
11. **3.3 快照与导出**：`company_asset_snapshots` 列类型定为 `company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE`、`created_by TEXT NOT NULL DEFAULT ''`、`note TEXT NOT NULL DEFAULT ''`、`summary_json JSONB NOT NULL DEFAULT '{}'` 并加 `(company_id, created_at DESC)` 索引；跨域导出补 `format` 白名单（缺省 `xlsx`、非法 `400 invalid_format`）、Content-Type 与文件名规范。
12. **3.4 Agent**：核实 `search_asset_plane`（`agent/asset_plane_tools.go:99`）当前入参无 `sort / order`，`AssetPlaneFilter` 也无排序字段，需同时扩展两者；`QueryDSLInScope(dsl, typ string, taskID int64, limit, offset int)`（`db/asset_dsl.go:762`）被 `agent/tools_insert.go:781`、`:833` 调用，改为新增 `QueryDSLInScopeSorted` 保留旧签名。
13. **1.3 / 1.4 小修**：内网 / 云导出按 `type`（值即 kind）分 sheet，不新增 `kind` 别名；云筛选字段 `tenant_id / service_provider / cloud_environment / sync_status` 是 `cloud_tenants` 的列，其它云对象经 `cloud_tenant_ref_id` join 取，`sync_status` 取值以 `0130` 的 CHECK 为准。
