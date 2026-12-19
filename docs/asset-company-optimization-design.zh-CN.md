# 资产与企业下一轮优化方案：风险优先 · 三域一致 · 企业视角

> 状态：已复审 / 未实施（提案）。
> 日期：2026-12-19。基线：`main` / `787ecd27`（`feat(assets): land asset plane deepening phases`）。
> 关联文档：[`asset-plane-deepening-design.zh-CN.md`](asset-plane-deepening-design.zh-CN.md)、[`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md)、[`asset-ingest-pipeline-design.zh-CN.md`](asset-ingest-pipeline-design.zh-CN.md)、[`asset-entry-prioritization-design.zh-CN.md`](asset-entry-prioritization-design.zh-CN.md)。
>
> 本文是资产页深化（Phase A/B/C）落地之后的增量提案，不重复已实施内容；文中引用的现状以基线提交为准。目标是把已统一的三域资产底座从“能用、可查”推进到“风险优先、三域一致、企业可读、规模可用”，最终让资产足够全、足够细、足以交给 Agent 分析。

## 0. 结论速览

- 上一轮解决的是**地基**：三域统一 `asset_refs`、统一 ingest 与候选治理、外网完整资产页、企业级关系总览。本轮解决的是**使用效率与决策价值**。
- 三条主线：**风险优先**（让高分、缺字段、变旧的资产先被看到）、**三域一致**（同一套排序、导出、多选批量）、**企业视角**（企业页从截面计数升级为风险与覆盖视图）。
- 顺序固定：**Phase 1（P0）→ Phase 2（P1）→ Phase 3（P2）**；每个 Phase 验收通过后再进入下一个，Phase 1 内先外网后内网 / 云。
- 不做自动合并、自动归属、自动删除；不新增第二套查询 DSL；不修改已应用迁移（新迁移从 `0134` 起追加）；不自行打 tag 或发 Release。

| Phase | 编号 | 内容 | 优先级 |
| --- | --- | --- | --- |
| 1 | 1.1 | 外网按风险优先级排序与评级筛选 | P0 |
| 1 | 1.2 | 企业页「重点资产」与风险构成 | P0 |
| 1 | 1.3 | 三域工具对齐：排序、导出、多选批量、标签 | P0 |
| 1 | 1.4 | 规模可用性：保存视图、列配置、结构化筛选与索引 | P0 |
| 2 | 2.1 | 疑似重复建议、合并预演与可审计合并 | P1 |
| 2 | 2.2 | 字段级来源与覆盖过程 | P1 |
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

## 1. 现状 review（基线 `787ecd27`）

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
   - 外网：可导出（`server/assets.go:492` `exportAssets`），有单条标签、批量补全；排序键只有时间三项。
   - 内网 / 云：`NormalizeAssetPlaneSort`（`db/asset_planes.go:1188`）只接受 `last_seen / name / missing`；`server/asset_planes_api.go` 没有导出路由；写操作只有单条改归属（`PATCH .../items/{refId}/owner`）与单条修正，没有多选批量。
   - `asset_refs` 没有标签字段（`db/migrations/0109_asset_resource_planes.sql`），内网 / 云无法打标签。
4. **规模可用性未验证。**
   - 没有保存视图、没有列配置，组合筛选只能手点 URL。
   - 内网 / 云搜索里的 `attrs_json` 是**查询时计算值**（`db/asset_planes.go:794`、`:1047` 用 `to_jsonb(h) || jsonb_build_object(...)` 拼出后 `::text`），不是物理列，无法直接为它建索引；对它做 `ILIKE '%q%'` 在资产量大时只能逐行计算。
5. **合并偏手动且缺预演。** `db/asset_duplicates.go` 只处理历史 canonical-key 冲突的 dry-run 与一次性合并；ingest 侧 `resolve-batch` 只支持 `promote / reject`（`batch_merge_unsupported`），合并只能单条、没有“为什么像重复”的建议队列，也没有合并前的影响预览。
6. **字段级来源不直观。** `asset_observations` 已有来源 / 置信度 / 时间，`asset_ingest_identity.go` 内部也按 policy / priority / confidence 合并字段，但界面只看到“有哪些来源”，看不到“这个字段的当前值来自哪次观测、覆盖了谁、何时覆盖”。
7. **未归属只能一条条改。** 没有批量归属，没有按网段 / AD 域 / 云租户 / 域名的归属建议；也没有归档或保留策略，过期数据与在用数据混在一起。
8. **“缺字段”不等于“变旧”。** `missing` 排序是 `has_missing DESC`，外网只有 `quality=ok|suspicious`，没有基于 `last_seen` 的新鲜度分级、列表标识与筛选。
9. **企业页只有当前截面。** 没有新增趋势、来源构成、覆盖度；无法回答“这个企业的资产在怎么增长、哪些域覆盖不足”。
10. **关系只能看，不能判断。** B3 / B4 已能展示与跳转，但关系条目没有证据（哪次观测 / 推断、置信度、时间），不能人工确认 / 否定，也不能按关系类型筛资产。
11. **Agent 与页面两套读取路径。** HTTP handler 与 `agent` 工具各自组装过滤 / 排序 / 脱敏；新增的 priority 排序、评级筛选、新鲜度等语义如果不统一，Agent 看到的与页面看到的会不一致。

### R3 不能假设的前提（实施前必须遵守）

- `attrs_json` 是查询时计算的 JSON 文本，不是表列；结构化筛选必须落到 `intranet_hosts` / `cloud_*` 等真实列，或先落存储列，不能对计算表达式直接建索引。
- `asset_entry_scores` 目前只覆盖**外网**入口（`AttachAssetPriorities` 以 `ar.plane='external'` 关联）；内网 / 云没有风险评分，界面不得把 `missing` 或 `last_seen` 包装成“风险分”。
- `priority_score` 可以为 `NULL`（证据不足，`priority_band='insufficient_data'`）；“未评分”不是“低分”，排序与统计都必须区分。
- 所有批量写操作沿用 `resolve-batch` 已确立的语义：逐条独立事务、如实返回部分失败、上限 100 条，不伪装整体事务。

## 2. 设计原则与硬约束

1. **追加式迁移。** 新迁移从 `0134` 起编号；已应用的 `0109` ～ `0133` 一律不改。新增列带默认值或可空，索引用 `IF NOT EXISTS`，不做破坏性回填。
2. **单一写入口与审计。** 归属、标签、合并、归档仍走 `AssetIngestService` / `AssetPlaneStore` 的既有写路径，并写 `asset_scope_audit`；不新增绕过服务层直写业务表的接口。
3. **三域同一语义。** 共用一套参数规范化（排序键、方向、评级、新鲜度）与前端组件；三域共享的排序键 `last_seen` 含义完全一致，`name / missing` 与 `priority` 按域能力裁剪（不造同名不同义的选项），界面标注必须诚实（内网 / 云没有评分就不出现“风险分”）。
4. **不伪造数据。** 没有评分就显示“未评分 / 证据不足”；没有数据就显示空态；统计口径必须能由接口返回的字段复算。
5. **权限沿用既有分层。** 读 `perm.View`，写 `perm.Operate`，作用域沿用 `ownerScopeForRequest` / `concreteIngestScope`；`unassigned` 只读；不可见资源一律 404。
6. **批量可解释。** 逐条结果返回 `{ref_id, ok, error}`；部分失败不得显示“全部成功”。
7. **性能可控。** 排序 / 过滤字段全部来自白名单映射；模糊查询保持长度上限与 LIKE 转义；导出有行数上限；深分页有保护；新索引先用 `EXPLAIN` 验证再落地。
8. **前端文案国际化。** 新增文案同步 `web/src/i18n/locales/{zh-CN,fr,pt-BR,tr,vi}.json` 五套词典；状态同时用文字与颜色表达。
9. **稳定错误码。** 新参数非法返回 `400` 与固定错误码（如 `invalid_sort`、`invalid_priority_band`、`invalid_batch`），不把内部错误直接抛给用户。

## 3. Phase 1（P0）：风险优先与三域一致

### 1.1 外网：风险优先级排序与评级筛选

**目标**：让已经算出的 `asset_entry_scores` 真正参与列表排序与筛选，而不是只在详情里展示。

**现状**：`AssetPrioritySummary` 已挂在列表与详情响应（`priority` 字段），数据来自 `asset_entry_scores`（`0119`，`0121` 失效触发器）；`ParseAssetSort` 白名单只有 `last_seen / created_at / updated_at`。

**接口契约（扩展 `GET /api/assets`）**

- `sort` 白名单增加 `priority`；`order` 仍为 `asc / desc`，`priority` 默认 `desc`。
- 排序语义 = 该资产**最高入口分**，必须与 `AttachAssetPriorities`（`db/asset_priority.go:842`）的取舍顺序逐项一致：`(priority_score IS NULL)`、`priority_score DESC NULLS LAST`、`(有效 score_status = 'stale')`、`scored_at DESC`、`score_id DESC`；最外层追加 `assets.id DESC` 保证分页稳定。即**分数优先，`stale` 只是同分时的降权**，不是“过期分一律排在新鲜分之后”。
- 列表已经返回的 `priority` 摘要就是这一条“最高入口分”：排序、`priority_band` 过滤、企业页 Top 必须复用同一套取舍与同一份摘要，不得各自实现。
- 核实备注：`AttachAssetPriorities` 只把证据超过 30 天映射为 `stale`，`recompute_pending` / `error` 会原样出参。评分徽标必须按 `score_status` 展示状态，不能把待重算 / 出错的分数当成当前分；是否对 `recompute_pending` / `error` 降权属于产品决策（见第 10 节待决策项），首版保持与摘要一致并在 UI 明示。
- 新增 `priority_band` 过滤，匹配的是该资产**最高入口分**的评级：`critical | high | normal | low | insufficient_data`（单个值，白名单校验，非法返回 `400 invalid_priority_band`）；`insufficient_data` 只匹配“最高入口分存在但证据不足”的资产，**从未评分的资产**用 `scored=false`（`scored=true|false`，白名单）单独表达，二者不混用。
- 与 `type / quality / dsl / company_id / task_id / unassigned` 全部正交；`ORDER BY` 只在最外层应用一次，`count / total` 不受排序影响。
- 实现方式：列表查询对 `asset_entry_scores` 做强关联子查询（`LEFT JOIN LATERAL (... ORDER BY 同 AttachAssetPriorities ... LIMIT 1)`）取最高分；新增迁移 `0134_asset_entry_score_ref_index.sql` 增加 `(asset_ref_id, priority_score DESC NULLS LAST, scored_at DESC, score_id DESC)` 索引，避免逐行回表（现有 `UNIQUE(asset_ref_id, entry_kind, entry_key)` 只覆盖 `asset_ref_id` 前缀，若 `EXPLAIN` 证明已足够可省去该索引）。若 `EXPLAIN` 显示 1 万级以上资产耗时不可接受，再评估写时维护的汇总列（本轮不做）。

**前端**

- `asset-sort-select.tsx` 增加“风险优先级”选项（按 plane 能力裁剪）；`priority` 在 UI 上只提供“分数从高到低”，不暴露升序切换（API 仍按白名单接受 `order=asc`，语义为低分优先）。`assets/page.tsx` 继续用 URL 持久化 `sort / order`，切换即 `setPage(0)`。
- 侧栏 `asset-facet-filter.tsx` 增加“风险评级”分组（critical / high / normal / low / 证据不足 / 未评分），显示各档计数；选中项进入 URL。
- 列表行与详情顶部展示评级徽标与分数；`insufficient_data` 与未评分分别有明确文案，不显示 0 分。

**验收**

- `sort=priority` 在有评分、无评分、混合数据下顺序正确；`NULL` 永远最后；同分稳定。
- `priority_band` 单值与非法值行为正确；与 DSL、类型、企业筛选组合正确。
- Go 单测覆盖排序白名单、评级白名单、NULL 语义；Web `tsc / biome / next build` 通过；五套 i18n 对齐。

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

- 统计口径：`bands / unscored / total` 均以**每个资产的最高入口分**为单位（与列表 `priority` 字段一致），不是入口级计数；另返回 `total` 便于对账。外网 Top 按 1.1 的同一全序取前 N（分数优先，`stale` 仅同分降权），每条附带 `score_status`，`stale / recompute_pending / error` 必须显式标注；`scored: true` 只表示该域存在评分数据，不代表全部资产都已评分。内网 / 云没有评分，只返回“信息缺口最大”的条目并标注 `scored: false`，字段名不叫 score。

**前端（企业详情页）**

- 新增「重点资产」卡片：三域分段（外网 / 内网 / 云），外网显示评级徽标 + 分数 + 入口类型，内网 / 云显示缺口字段；点击跳转 `/function/assets?plane=external&ref=…` 或内网 / 云面板的 `?ref=` 深链并自动打开详情 Sheet。
- 新增「风险构成」横向堆叠条：只统计外网已评分资产，未评分单独列出数量，不并入任何评级。
- 空态：没有评分数据时显示“尚无评分数据（由入口优先级评分任务生成）”，不显示 0 分或空图。

**验收**

- 企业页数字与 `GET /api/assets?company_id=…&sort=priority`、`priority_band` 筛选结果一致。
- 点击 Top 资产能定位到对应域详情；企业不存在返回 404、无 `View` 权限按框架返回 403；无评分企业显示空态。

### 1.3 三域工具对齐：排序、导出、多选批量、标签

**目标**：内网 / 云不止“能查”，而是和外网拥有同一套日常操作；同时补齐外网缺的批量能力。

**现状**：外网有导出（`exportAssets`，CSV / JSON / XLSX，`assetExportMaxRows = 200000`、每页 500、超限响应头 `X-Suncrow-Truncated: 1`）、单条标签（`assets.tags` + GIN 索引 `idx_assets_tags`，`UpdateAssetTags`）、批量补全；但外网 UI 的 `AssetSortSelect` 没有传 `order / onOrderChange`，无法切换方向（服务端 `ParseAssetSort` 已支持 `order`）。内网 / 云只有 `last_seen / name / missing` 排序（UI 带方向切换）、单条改归属 / 修正；没有导出与多选批量；`asset_refs` 没有标签列。

#### (1) 排序语义对齐

- 共享语义是 `last_seen`（三域默认，最近发现）。`name`、`missing`（`has_missing DESC`，缺字段优先）是内网 / 云专有：`assets` 没有统一的 `name` 列，也没有 `missing_fields` 概念（只有 `quality=ok|suspicious`），**外网不强行补齐 `name / missing`**，避免造出同名不同义的选项；外网新增的只有 1.1 的 `priority`。
- 外网前端补齐方向切换：`assets/page.tsx` 给 `AssetSortSelect` 传 `order / onOrderChange`（服务端与 URL 持久化已支持），与内网 / 云一致；`priority` 除外（只降序）。
- 内网 / 云保持现有三项，**不新增 `risk` 别名**（没有评分就不伪装）。`AssetSortSelect` 继续按 `keys` 能力裁剪，不新增 `plane` 专用分支。

#### (2) 导出

- 新增 `GET /api/asset-planes/{plane}/items/export?format=csv|json|xlsx`，复用列表的全部筛选 / 排序 / 作用域参数；权限与作用域校验与列表完全相同（`ownerScopeForRequest`，含 `unassigned` 的更高权限要求）。
- 常量与既有外网导出一致：`assetExportPageSize = 500`、`assetExportMaxRows = 200000`；超限响应头 `X-Suncrow-Truncated: 1`（沿用现有约定，不新造响应头）；前端提示“已截断，请缩小筛选范围”。导出按“分页查询 → 写出”循环（同 `server/assets.go:492` 的 `exportAssets`），不另起一套。
- 列 = 列表可见列 + `fields / structured` 中白名单的常用字段，扁平化输出；敏感值沿用 `redactAssetPlaneDetail` / `RedactJSONValue`，不导出截图、凭证、原始 artifact。
- 实现放在 `AssetPlaneStore` 的分页查询 + 响应流式写出，不在内存里拼全量，也不长时间占用单个 `rows`。

#### (3) 多选批量：归属与标签

- 前端：内网 / 云 / 外网列表表头复选框 + 行选择 + 已选计数条；批量操作 = 「批量归属」「添加标签」「移除标签」。
- 批量语义：逐条独立事务、≤100 条，返回每条 `{ref_id, ok, error_code, error}`（与 `resolve-batch` 的 `batchItemResult` 字段风格一致；外网用 `asset_id`）；整体参数校验失败返回 400；不提供批量硬删除。
- **批量归属（内网 / 云）**：`POST /api/asset-planes/{plane}/items/batch/owner`，body `{ "ref_ids": [1,2], "company_id": 3 }`；`perm.Operate`。当前作用域沿用 `ownerScopeForRequest`（与既有单条 `PATCH .../items/{refId}/owner` 一致：`unassigned` 作用域允许持有 `View` + `Operate / ApprovePolicy / SystemAdmin` 的用户操作，并非“unassigned 一律不可写”，见 `authorizeAssetPlaneScope`）；目标约束与单条接口一致：内网 / 云目标必须是真实 `company`（`all` 拒绝，需通过 `requireIntranetCompanyScope` / `requireCloudCompanyScope`）。逐条复用 `ReassignOwner`；单条接口返回整条 detail，批量只回状态。
- **外网批量归属**：`POST /api/assets/batch/owner`，body `{ "asset_ids": [...], "company_id": 3 }`。外网 `assets.company_id` 由归因计算与显式指定共同决定：`company_source = 'explicit'` 的行不会被 `RecomputeAttribution` 清掉（`db/companies.go:526`），所以手工归属必须写 `company_source = 'explicit'`；`assets` 上的触发器 `trg_assets_external_ref`（`0109`）会同步 `asset_refs.owner_scope_id`。**风险点**：既有归因重算只改 `assets.company_id`，并不同步子表（`asset_observations / asset_relations / asset_identifiers / asset_field_claims` 等）的 `owner_scope_id`；落地外网批量归属前必须核查并统一这些子表的归属口径（或明确过滤以 `asset_refs.owner_scope_id` 为准），写入验收。另：现有外网没有单条改归属接口，这是新增能力，不是“补齐对齐”。
- **标签**：对外语义统一，**分域存储**，不强并两套库：
  - 外网沿用 `assets.tags TEXT[]` + `idx_assets_tags` GIN 索引，`UpdateAssetTags` 不改。
  - 内网 / 云新增迁移 `0135_asset_ref_tags.sql`：`ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}'` + GIN 索引 `idx_asset_refs_tags`（只服务内网 / 云）。
  - 批量接口：`POST /api/asset-planes/{plane}/items/batch/tags`（body `{ "ref_ids": [...], "add": ["web"], "remove": ["old"] }`）与外网 `POST /api/assets/batch/tags`（body `{ "asset_ids": [...] }`）。规范化放 service 层：单资产最多 20 个标签、单标签 ≤32 字符、去首尾空白、大小写不敏感去重并保留首次写法；写 `asset_scope_audit`（内网 / 云 action=`asset_plane_tags`，外网沿用并补齐 `asset_tags`）。
  - 列表参数 `tag=`：外网查 `assets.tags @> ARRAY[$1]`，内网 / 云查 `asset_refs.tags @> ARRAY[$1]`；返回 `tags` 字段；侧栏增加标签分组。
  - 两套标签存储的合并留给后续独立评估（需迁移外网读写路径），本轮不做。

**验收**

- 外网方向切换与内网 / 云一致，`priority` 不提供升序；非法 `sort / order / tag` 返回 400。
- 内网 / 云导出 CSV / JSON / XLSX 行数、列、脱敏正确；导出筛选与列表同参数同结果；超过 `assetExportMaxRows` 时出现 `X-Suncrow-Truncated: 1`。
- 批量归属与标签：全成功、部分失败、超 100 条、无权限、非法目标（`all`、不存在企业、内网 / 云目标非 company）均按契约表现；审计可查；标签筛选命中；外网 `company_source='explicit'` 在 `RecomputeAttribution` 后不回退，子表归属一致。

### 1.4 规模可用性：保存视图、列配置、结构化筛选与索引

**目标**：资产量大时，筛选组合可复用、表格可定制、热点筛选不退化。

**现状**：筛选状态只在 URL；无列配置；内网 / 云 `attrs_json` 为查询时计算文本（`db/asset_planes.go:794`、`:1047`），`ILIKE '%q%'` 无法走索引。

#### (1) 保存视图

- 新迁移 `0136_asset_saved_views.sql`：

```sql
CREATE TABLE IF NOT EXISTS asset_saved_views (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL,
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

- 接口：`GET /api/asset-views?plane=`（只返回当前登录用户自己的视图）、`POST /api/asset-views`、`PATCH /api/asset-views/{id}`、`DELETE /api/asset-views/{id}`；读 `perm.View`，写 `perm.Operate`；`user_id` 只取自当前登录主体，任何人不能读写他人视图。
- **本轮不做跨用户共享**：当前架构没有企业级 ACL（`server/asset_planes_api.go:24`），“同企业共享”没有可执行的边界；待企业 ACL 落地后再单独评估 `shared`，现在不预埋一个名不副实的字段。
- `query_json` 服务端按白名单键校验，且只接受当时已上线的参数（Phase 1：`dsl / type / sort / order / priority_band / scored / tag / quality / 侧栏分面键 / visible_columns`；`freshness` 等后续阶段的键在上线后再加入白名单，不预先接受未知键）；不存任意 JSON。`name` ≤40 字符，单用户单 plane ≤30 个视图。
- 前端：资产页工具栏「视图」下拉（保存当前筛选、应用、重命名、删除、设为默认）；应用后写入 URL，保持可分享链接本身（分享的是 URL，不引入共享视图记录）。

#### (2) 列配置

- 每域维护列白名单（`id / name / type / secondary / scope / domain / source / tags / last_seen / priority / missing_fields …`），`visible_columns` 存入视图的 `query_json`，未保存时放 `localStorage` 作为该域默认。
- 表头菜单勾选显示 / 隐藏，至少保留 1 列；外网与资源域面板共用同一组件。

#### (3) 结构化筛选（基于真实列，不基于计算表达式）

- 侧栏增加常用字段的精确 / 枚举筛选，键取自真实列：内网主机 `operating_system`、`join_state`、`workgroup_name`、`hostname`、`fqdn`、`missing_fields`（包含某缺失字段），IP 精确匹配走 `intranet_host_addresses.ip_address`（`INET`）；云 `service_provider`、`cloud_environment`、`tenant_id`、`sync_status`（各云对象表实际列，实施前核对）；外网 `priority_band`、`scored`、`type`、`quality`、`tag`。
- 服务端实现：内网 / 云把结构化键映射到 `intranet_hosts` / `cloud_*` 的真实列，参数化精确匹配；**不新增**对查询时计算的 `attrs_json` 做模糊匹配。
- 索引：现有 `intranet_hosts(owner_scope_id, status, join_state)`、`(owner_scope_id, lower(hostname))`、`(owner_scope_id, lower(fqdn))`、`GIN(critical_roles)` 已覆盖部分筛选；先用 `EXPLAIN (ANALYZE, BUFFERS)` 在测试企业数据上验证，再在 `0137_asset_plane_filter_indexes.sql` 中只添加确有收益的索引（候选：`intranet_hosts(owner_scope_id, operating_system)`、`intranet_hosts USING GIN(missing_fields)`、云对象表上的筛选列）；**若验证无收益则不加**，不囤积无用索引。
- 自由文本搜索保留，但保持 200 rune 上限与 LIKE 转义；只有在慢查询数据证明必要时，才评估把 `attrs` 摘要落成存储列（本轮不做）。
- 深分页保护：`offset` 上限（如 10,000）超出返回 `400 offset_limit_exceeded`，提示缩小筛选或导出。

**验收**

- 保存 / 应用 / 重命名 / 删除 / 设为默认视图可用；只能看到并修改自己的视图；刷新后一致；非法 `query_json` 键被拒绝。
- 列配置对三域生效且刷新记忆；至少保留 1 列。
- 结构化筛选结果与直接查询真实列一致；`EXPLAIN` 记录留档；深分页保护生效。

## 4. Phase 2（P1）：治理与可信

### 2.1 疑似重复建议、合并预演与可审计合并

**目标**：从“靠人发现重复、直接执行合并”升级为“规则给出高置信建议 → 预演影响 → 单条确认合并 → 全程可审计”。

**现状**：`db/asset_duplicates.go` 只处理历史 canonical-key 冲突（`GET /api/assets/duplicates`、`POST /api/assets/duplicates/merge` 调 `suncrow_merge_duplicate_assets()`）。`AssetIngestService` 已有候选决议 `merge` 动作（`db/asset_ingest_admin.go:486`），但它是**把候选携带的字段 / 证据并入一个已存在的 ref**，不是把两个已存在资产合并；`resolve-batch` 只接受 `promote / reject`（`batch_merge_unsupported`）。跨来源（外部测绘、扫描、导入、AI 采集）的疑似同一实体既没有建议队列，也没有 ref→ref 的合并预演。另：`asset_candidates.state` 已包含 `merged`、`resolved_ref_id`；`asset_candidates.kind` 是资产类型（host / app / …），不是候选种类，候选种类编码在 `candidate_key` 前缀（现有 `candidate:` / `conflict:`）。

**设计**

- **建议只写候选，不自动合并**：以 `candidate_key = "candidate:duplicate_suspect:<rule>:<hash(payload)>"` 写入 `state='pending'` 候选，`evidence` 带规则名、双方 `ref_id`、关键字段摘要与置信度（复用 `upsertCandidateTx` 的 `证据 ||` 合并语义）。首版只收高置信、可解释的规则（阈值与白名单固化在 `assetplane` 包，实施时逐条评审）：
  - 同 IP + 同端口 + 同 TLS 证书指纹；
  - 同 host 不同 scheme / 默认端口写法（`https://a:443` 与 `https://a`）；
  - 同一云资源 ID（tenant_id / app id / device id）来自不同来源；
  - 同证书 SAN 覆盖的证书资产与对应服务。
- **合并预演**：`POST /api/asset-planes/{plane}/merge-preview`，body `{ "source_ref_id": 9, "target_ref_id": 12 }`，`perm.View`（只读）；返回：
  - **引用盘点**：用 `information_schema` + `pg_constraint` 现场枚举全部引用 `asset_refs(id)` 的表，不靠硬编码清单。按基线迁移扫描，至少涉及 24 张表：`asset_observations`、`asset_relations`、`asset_identifiers`、`asset_field_claims`、`asset_entry_scores`、`asset_candidates.resolved_ref_id`、`asset_ingest_items.asset_ref_id`、`finding_asset_refs`、`task_asset_refs`、`exploration_asset_refs`、`resource_ref_assets`、`asset_scope_audit`、`ad_domains`、`ad_forests`、`ad_acl_entries`、`intranet_hosts / intranet_services / intranet_apps / intranet_endpoints / intranet_identities`、`cloud_tenants / cloud_applications / cloud_devices / cloud_identities`，以及 `asset_refs` 自引用；枚举结果为准，上述清单只做对照。
  - 每张表返回：将重绑的行数、将因唯一键冲突合并或丢弃的行数（如 `asset_observations UNIQUE(asset_ref_id, source_kind, source_id, method)`、`asset_entry_scores UNIQUE(asset_ref_id, entry_kind, entry_key)`、`asset_relations UNIQUE(from_ref_id, to_ref_id, relation_kind, source_kind, source_id)`、`asset_identifiers` 的 stable 唯一索引）、字段冲突（source 值 / target 值 / 按 `fieldClaimOutranks` 给出的建议胜者）、会成为自环或重复的关系。
  - 不可合并原因：跨 plane、跨 `owner_scope_id`、源 / 目标相同、任一方已 `merged_into_ref_id`、合并后成环、任一方不存在或不在请求作用域内。
- **合并执行**：`POST /api/asset-planes/{plane}/merge`，body `{ "source_ref_id": 9, "target_ref_id": 12, "field_choices": {...}, "reason": "…" }`；`perm.Operate`、同 plane、同 `owner_scope_id`、`reason` 必填（≤500 字符）。单事务：
  1. 校验两端均未合并；若目标已有 `merged_into_ref_id`，解析到最终根（或明确拒绝，实施时固定一种并写进单测）。
  2. 逐表重绑到目标：唯一键冲突的行先合并内容再删来源行（观测取更早 `first_seen`、更晚 `last_seen`、更高 `confidence`；关系自环删除、与目标已有关系重复则并证据）；`asset_relations` 的 `from_ref_id` / `to_ref_id` 两端都要重写；`asset_identifiers` 冲突时以目标为准，来源行标 `superseded`。
  3. 字段合并：复用 `asset_field_claims` 的 `fieldClaimOutranks` 取胜者；`field_choices` 只允许覆盖标量字段并记录选择。
  4. 候选与审计：把 `resolved_ref_id = source` 的 pending 候选改指 target 或标 `superseded`；来源的 duplicate 候选标 `merged`；写 `asset_scope_audit`（action=`asset_merge`，detail 含 preview 摘要与冲突处理结果）。
  5. `asset_refs`：`source.merged_into_ref_id = target.id`、`merged_at / merged_by`；**不物理删除** source 行。
- **迁移 `0138_asset_ref_merge.sql`**：`asset_refs.merged_into_ref_id BIGINT NULL REFERENCES asset_refs(id)`、`merged_at`、`merged_by`，局部索引 `(merged_into_ref_id) WHERE merged_into_ref_id IS NOT NULL`。所有以 `asset_refs` 为入口的列表 / 计数 / 搜索 / 评分 / 关系查询默认追加 `merged_into_ref_id IS NULL`；外网 `assets` 列表按 `local_id` 关联 `plane='external'` 的 ref 过滤；读取已合并 ref（`Detail` / links 里的 other 端点 / 关系）时返回 `merged_into_ref_id`，前端自动跳到最终目标并提示。
- **前端**：治理中心新增「疑似重复」分组（按规则名与证据展示，可展开看字段冲突），「预演」弹窗展示引用盘点、唯一键冲突与字段冲突，「确认合并」需选择冲突取舍并填写原因；合并记录在治理中心可回看。
- **明确不做**：不批量合并、不自动合并、不做跨 plane / 跨 `owner_scope_id` 合并。

**验收**

- 高置信重复进入候选队列（`candidate:duplicate_suspect:*`）且附带规则与证据；不自动合并。
- preview 不写库、不改变任何计数；跨 plane / 跨 `owner_scope_id` / 已合并 / 自合并全部被拒绝且不泄露对端信息。
- merge 单事务成功或整体回滚；枚举出的每张引用表的重绑、唯一键冲突合并、关系自环删除都有单测；审计可查；合并后 finding / task / relation / 评分引用均指向目标；source 不再出现在列表、计数与评分里；访问已合并 ref 自动落到最终目标。

### 2.2 字段级来源与覆盖过程

**目标**：详情里每个关键字段都能回答“当前值从哪来、什么时候来的、覆盖了谁、为什么是它”。

**现状**：ingest 管线已有 `asset_field_claims`（`0130`，主键 `(asset_ref_id, field_key, source_kind, source_id)`），保存每个来源对每个字段的最新主张：`value / field_policy（scalar | set_union | snapshot_set | immutable）/ priority / confidence / method / observed_at`；最终值由 `loadFieldClaimsTx` + `fieldClaimOutranks`（`priority DESC → confidence DESC → observed_at DESC → source_kind ASC → source_id ASC`）决定（`db/asset_ingest_identity.go:391`）。缺的不是存储，而是出参与界面：(1) 现在只展示“来源列表”和“缺失字段”，没有逐字段主张；(2) upsert 只保留同一来源的最新主张（`WHERE EXCLUDED.observed_at >= observed_at`），同来源旧值会被覆盖，**没有完整历史**；(3) 外网 `assets` 业务列与 claims 的对应关系需在实施时核对。

**设计**

- **只读接口**：`GET /api/asset-planes/{plane}/items/{refId}/field-provenance`（`perm.View`，作用域可见性与 `Detail` 相同，不在请求作用域内返回 404）。直接读 `asset_field_claims`，**不新建表、不加迁移**。返回按字段分组：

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
  - `current` = 按 `fieldClaimOutranks` 排第一的主张；`rejected` = 其余主张，`reason` 由比较结果确定性生成（`lower_priority / lower_confidence / older_observed_at / tie_break_source`），与写入合并逻辑同源，不另写一套排序。
  - `scalar / immutable` 取胜者；`set_union` 返回所有主张的并集；`snapshot_set` 取最新观测来源的集合——三者都复用 `asset_ingest_identity.go` 既有的折叠规则，不重新实现。
  - 字段白名单按 plane 裁剪（如 `hostname / fqdn / ip_addresses / operating_system / join_state / mac_addresses / display_name / tenant_id / title / service / product / version / tls`）；值沿用 `RedactJSONValue` 脱敏，不返回凭证或不可见来源。
  - `missing` 来自详情已有的缺口信息（如 `AssetPlaneItem.MissingFields` / 外网 `quality_reason`），没有明确原因就不写 `reason`。
- **本轮不做历史时间线**：`asset_field_claims` 不保存“同一来源历次取值”。如果之后确实需要“某来源上次报了什么”，再单独立项追加 append-only 历史表，不在本轮预埋空表。
- **前端**：详情「来源」页签（或并入“采集”页签）：字段表格每行显示当前值 + 来源徽标 + 观测时间，展开看 `rejected` 主张与原因；缺失字段显示已有缺口原因。

**验收**

- 任一有 claim 的字段可看到当前值来源、被压下的主张及其确定性原因；`set_union` 字段展示合并集合；排序结果与 `fieldClaimOutranks` 单测一致。
- 没有 claim 的字段不伪造来源；缺失字段只展示已有原因，没有原因就不写。
- 不在请求作用域内返回 404；脱敏规则生效；不返回凭证或原始 artifact。

### 2.3 未归属治理：批量归属、建议归属、归档与保留

**目标**：让 `unassigned` 不再是“只进不出”的黑洞，同时给过期数据一个明确的去处。

**现状**：只有单条 `PATCH /api/asset-planes/{plane}/items/{refId}/owner`（`ownerScopeForRequest` 授权；内网 / 云目标必须是真实 company）；外网没有单条改归属接口（新增能力见 1.3）；`unassigned` 的**数据源配置**只读（C1），但未归属资产本身可以被有权限者迁入企业；没有批量归属、没有归属建议、没有归档 / 保留。

**设计**

- **批量归属**：复用 1.3 的 `POST .../items/batch/owner`（外网 `POST /api/assets/batch/owner`），未归属列表支持多选后一键归属到某企业。
- **建议归属（只读建议，不自动写）**：
  - 新增 `GET /api/asset-planes/{plane}/owner-suggestions?limit=50`（`perm.View`，`unassigned` 作用域按 `authorizeAssetPlaneScope` 要求 `View` + `Operate / ApprovePolicy / SystemAdmin`）或在 `unassigned` 列表每行返回 `owner_suggestion`；
  - 依据按可信度从高到低，逐条给出 `{ "company_id": 3, "company_name": "示例企业", "basis": "network_scope", "evidence": "10.20.0.0/16 -> 企业 #3", "confirmed": true }`：
    1. 内网：主机 IP 命中某个 `network_scopes.cidrs`，且该 scope 的 `owner_scope_id` 是 `kind='company'` 的作用域（`status='active'`）→ 该企业（复用既有 `network_scopes`，不建第二套）；
    2. AD 域：主机经 `host_directory_bindings` → `ad_domains`，取 `ad_domains.owner_scope_id` 所属企业；
    3. 云：对象所属 `owner_scope_id` 是 `kind='company'` 的作用域，或对象经既有租户 / 账号绑定记录指向企业；
    4. 外网：`assets.root_domain` 命中 `company_scope` 中 `approved_by_operator = TRUE AND kind = 'domain'` 的规则——与 `recomputeAttributionTx` 的外网域名归因同源（`db/companies.go:541`）。
  - 没有依据就不给建议；界面显示“建议：某企业（依据：…）”，勾选后仍需在确认弹窗中选择目标企业，再调用批量归属（内网 / 云走 `ReassignOwner`；外网走 1.3 的 `company_source='explicit'` 路径）；归属动作照常写审计。
- **归档与保留**：
  - 迁移 `0139_asset_ref_archive.sql`：`asset_refs.archived_at TIMESTAMPTZ NULL`、`archived_by TEXT`、`archive_reason TEXT`，局部索引 `(plane, owner_scope_id) WHERE archived_at IS NULL`，并补 `idx_asset_refs_plane_local ON asset_refs(plane, local_id)`（外网列表按 `local_id` 过滤归档需要）。覆盖性说明：每条 `assets` 行都由 `0109` 的初始化数据与触发器 `trg_assets_external_ref` 对应一条 `asset_refs(plane='external', local_id=assets.id)`，因此归档标记统一放 `asset_refs` 可以覆盖三域。
  - 归档 = 从默认列表 / 默认统计 / 建议队列中隐藏，可在“已归档”筛选中查看并恢复；不是删除。以 `asset_refs` 为入口的列表 / 计数默认追加 `archived_at IS NULL`；外网 `assets` 列表按 `local_id` 关联 `plane='external'` 的 ref 过滤 `archived_at IS NULL`，先 `EXPLAIN` 确认走 `idx_asset_refs_plane_local`。
  - 接口：`PATCH /api/asset-planes/{plane}/items/{refId}/archive`，body `{ "archived": true|false, "reason": "…" }`（归档必填 reason，恢复可空）；批量 `POST /api/asset-planes/{plane}/items/batch/archive`，body `{ "ref_ids": [...], "archived": true|false, "reason": "…" }`，逐条独立事务、≤100 条；外网对应 `PATCH /api/assets/{id}/archive` 与 `POST /api/assets/batch/archive`。均要求 `perm.Operate`，可见性同 `ownerScopeForRequest`（`unassigned` 作用域按 `authorizeAssetPlaneScope` 的更高要求），写 `asset_scope_audit`（action=`asset_archive` / `asset_restore`）。
  - 保留策略首版只做：手动归档（单条 / 批量，`perm.Operate`，必填 reason）+ “按 `last_seen` 超过 N 天的建议归档”只读列表（N 走 2.4 的同一阈值）；**不做自动归档、不做自动物理删除**。物理清除仅保留为后续管理员级、二次确认、写审计的独立提案。

**验收**

- 未归属列表可多选批量归属；部分失败如实返回；`unassigned` 数据源配置仍只读；未归属资产可被有权限者迁入企业并写审计。
- 建议归属附依据且不自动写；确认后归属成功并写审计；无依据不显示建议。
- 归档后默认列表 / 计数不包含；已归档筛选可见并可恢复；恢复后回到原归属；操作均有审计。

### 2.4 新鲜度（stale）标识与筛选

**目标**：把“很久没再被观测到”的资产明确标出来，与“缺字段”区分。

**现状**：`missing` 排序是 `has_missing DESC`（缺字段优先）；外网只有 `quality=ok|suspicious`；`asset_entry_scores.stale` 只表示评分证据过期（30 天），不是资产活跃度。

**设计**

- 统一新鲜度分级（服务端常量，前后端不各自写死，本轮不做系统配置项）：`active`（`last_seen` ≤ 7 天）、`aging`（8 ～ 30 天）、`stale`（> 30 天）；`last_seen` 为空按 `stale`。时间取数：外网用 `assets.last_seen`，内网 / 云用 `asset_refs.last_seen`（`0109` 列可空）。接口返回 `freshness` 字段，前端只渲染。
- 列表参数 `freshness=active|aging|stale`（三域通用，白名单校验）；返回每行 `freshness`；侧栏增加“新鲜度”分组与计数。
- 排序：**不新增 `sort=freshness`**。最久未见 = 既有 `last_seen` + `order=asc`（外网在 1.3 补齐方向切换后即可达）。注意现有 `assetPlaneOrderClause`（`db/asset_planes.go:1214`）对 `last_seen` 升序仍是 `NULLS LAST`，而新鲜度把空值归为 `stale`，两者第一页会不一致；实施时统一为升序 `NULLS FIRST`（空值 = 最旧，排最前）并加边界单测。表格显示 badge（活跃 / 变旧 / 陈旧）。
- 与 2.3 的“建议归档”共用同一阈值，避免两套口径。

**验收**

- 三域列表 `freshness` 字段与筛选正确；边界值（7 / 8 / 30 / 31 天、空值）按定义归类；`last_seen asc` 的首屏与 `freshness=stale` 口径一致（空值在最前）。

## 5. Phase 3（P2）：企业视角与 Agent 口径

### 3.1 企业资产分析：趋势、来源构成、覆盖度

**目标**：企业详情页从截面升级为可判断“在怎么变、覆盖得怎么样”的视图。

**新增接口 `GET /api/companies/{id}/asset-analytics?days=30`**（`perm.View`，企业存在性校验同 `getCompany`，不存在 404；架构没有企业级 ACL；`days` ∈ 7 / 30 / 90）

- `growth`：按 `asset_refs.first_seen` 按天聚合**首次进入资产面**的数量（外网 ref 的 `first_seen` 由 `0109` 用 `assets.created_at` 初始化，内网 / 云对象表默认 `now()`；它**不是**首次被观测时间，字段命名与文案都要避免让用户误读为“首次发现”），按域分组 + 合计；时区口径在响应里标明。
- `source_mix`：`asset_observations.source_kind` 计数，按域分组。
- `coverage`：每域 `has_missing` 占比（外网用 `quality = suspicious` 口径并注明与内网不同）、内网 app 截图覆盖率（`0132` 的截图列）、外网 `screenshot_artifact_id` / HTTP / TLS 采集覆盖率、最近一次观测时间（`asset_observations.last_seen` 最大值）。

**前端**：企业页新增 3 张卡片——趋势迷你图（可切 7 / 30 / 90 天）、来源构成条、覆盖度进度条；点击卡片下钻到对应资源域并带预置筛选；数据为空时显示空态，不补零造假。

**验收**：接口数字与对应域列表可复算一致；企业不存在返回 404；空数据空态正确。

### 3.2 关系证据、人工确认 / 否定、按关系筛选

**现状**：`asset_relations`（`0109`）已有 `confidence / source_kind / source_id / evidence JSONB / confirmed_at`，`state` 只允许 `observed / inferred / candidate`。`links` 接口（`db/asset_links.go:168`、`db/asset_planes.go:196` `AssetPlaneRelation`）**已经返回** `confidence / source_kind / source_id / confirmed_at`，缺的是 `relation id` 与 `evidence`——没有 id 就无法定位审核对象；也没有人工确认 / 否定的写入路径，不能按关系类型筛资产。另外现有关系查询直接 `JOIN asset_refs other` 而没有对 other 端点做 owner scope 过滤（`db/asset_links.go:175-178`），需要复核是否会向仅可见一端的主体暴露另一端 `display_name`。

**设计**

- **出参补齐**：`AssetPlaneRelation` 增加 `relation_id` 与 `evidence`（读 `asset_relations` 已有列，**无需迁移**）；`evidence` 只输出白名单键并限制长度，不返回任意原始载荷；`links` 的 `LIMIT 50` 预览语义不变。
- **人工确认 / 否定**：不改 `state` 的既有取值约束（它表达关系是怎么产生的），新增迁移 `0140_asset_relation_review.sql`：`asset_relations.review_state TEXT NOT NULL DEFAULT 'unreviewed' CHECK (review_state IN ('unreviewed','confirmed','rejected'))`、`reviewed_by / reviewed_at / review_reason`，索引 `(owner_scope_id, review_state)`。接口 `POST /api/asset-relations/{id}/review`，body `{ "decision": "confirm | reject", "reason": "…" }`（reject 必填 reason，≤500 字符）；`perm.Operate`；可见性：关系的 `owner_scope_id` 必须落在请求作用域内（`owner_scope=all` 也需通过 `authorizeAssetPlaneScope`），否则 404。`confirm` 同步写 `confirmed_at = now()`，`reject` 清空 `confirmed_at`；写 `asset_scope_audit`（action=`asset_relation_review`）；`rejected` 默认从 `links` / 详情关系中排除，可传 `include_rejected=true` 查看。
- **按关系筛选**：三域列表支持 `relation_kind=`（白名单，取自现有 `asset_relations.relation_kind` 实际取值，实施时固化）与 `has_relation=true`；侧栏增加“关联”分组。
- **最小可见性修正（含既有 B3 行为）**：返回 other 端点前必须套用与 `Detail` 相同的 owner scope 谓词（`appendOwnerScopePredicate`）；不可见端点用占位替代名称，且不计入可见的关系计数。若复核确认现有 B3 已泄漏，则作为 3.2 的前置修复单独提交并在测试中覆盖。

**验收**：关系出参含 `relation_id / confidence / source_kind / source_id / confirmed_at / evidence`；确认 / 否定生效、`confirmed_at` 同步、审计可查；已否定默认隐藏；按 `relation_kind` 筛选正确；other 端点不在请求作用域时不泄漏名称；`owner_scope=all` 也经过同一授权函数。

### 3.3 企业级快照与跨域导出

**现状**：只有外网资产导出；内网 / 云导出在 1.3 补齐；没有企业级三域快照与跨域导出。

**设计**

- **快照**：迁移 `0141_company_asset_snapshots.sql`：`id / company_id / created_by / created_at / note / summary_json`（三域计数、外网评级分布、关系统计、覆盖度、缺失 Top）；`POST /api/companies/{id}/asset-snapshots`（`perm.Operate`，body `{note}`）、`GET /api/companies/{id}/asset-snapshots`（`perm.View`）、`GET /api/companies/{id}/asset-snapshots/{sid}`；两次快照可在界面并排对比（字段级差异用颜色 + 箭头，不只靠颜色）。
- **跨域导出**：`GET /api/companies/{id}/assets/export?format=xlsx|csv`，复用 1.3 导出管线：`xlsx` 按域分 sheet，`csv` 打包为 zip 或单文件带 `plane` 列（实现择一并写进文档）；同样有行数上限、脱敏、权限校验。
- **不做**：不新增报告模板；后续如接报告中心，只消费快照数据。

**验收**：快照数字与页面一致；可对比两次快照；导出含三域且遵循权限与脱敏。

### 3.4 Agent 查询口径与企业页统一

**现状**：Agent 读取资产有两条路径：外网 `list_assets` / `get_asset_context`（`agent/tools_insert.go`；`list_assets` 走 `QueryDSLInScope`，**DSL 必填、不接受无条件全表查询**，只返回任务作用域内的 `assets`）；内网 / 云 `search_asset_plane` / `get_asset_plane_item` / `get_asset_plane_overview`（`agent/asset_plane_tools.go`，按 `TaskApprovedCompanyIDs` + `resolveTaskAssetPlaneScope` 解析 scope；`search_asset_plane` 复用 `AssetPlaneStore.ListItems`，但未暴露排序参数）。新增的 `priority_band / freshness / tag / relation_kind` 若不进入这层，Agent 与页面会看到不同口径。

**设计**

- 抽出一层只读查询规范化（service 包内共用函数）：owner scope 解析、`ParseAssetSort` / `NormalizeAssetPlaneSort` 白名单、`priority_band / scored / freshness / tag / relation_kind` 校验、`freshness` 计算、行级脱敏；HTTP handler 与 agent 工具都调用它，不复制 SQL 片段与阈值常量。
- `search_asset_plane` 增加可选 `sort / order / freshness / tag / relation_kind`（与 `GET /api/asset-planes/{plane}/items` 同一白名单与默认值）；返回字段命名与列表一致（`ref_id / kind / name / last_seen / freshness / tags …`）。
- `list_assets` 增加可选 `sort`（`last_seen / created_at / updated_at / priority`）、`priority_band / scored / freshness / tag`；**不给 `list_assets` 加 `plane` 参数**——它的契约是外网 `assets` + DSL 必填，内网 / 云没有 DSL 语义，强行合并会破坏“禁止无条件全表查询”的既有保护，内网 / 云继续走 `search_asset_plane`。注意 `list_assets` 走的是 `asset_dsl.go` 的 `QueryDSLInScope`（与 `db/assets.go` 的 `Query*Sorted` 是两套 SQL 构造器，且目前不挂 `priority`），需要为它补排序分支并调用 `AttachAssetPriorities`，返回的 `priority` 摘要才与资产页一致。
- `get_asset_context` / `get_asset_plane_item` 如需展示字段来源与关系审核状态，复用 2.2 / 3.2 的同一 DTO（可选，非阻塞）。
- **不扩权**：agent 工具仍只读“任务已批准企业 scope”（`TaskApprovedCompanyIDs` / `resolveTaskAssetPlaneScope`），资产页可见不等于任务可见。新增参数全部可选，不改变工具名、默认行为与返回上限。

**验收**：同 scope 下 `search_asset_plane(sort, freshness, tag)` 与 `GET /api/asset-planes/.../items` 返回一致集合与顺序；`list_assets(sort=priority)` 与 `/api/assets?sort=priority` 在任务作用域内一致；未传新参数时行为与基线一致；越权 scope 仍被拒绝。

## 6. 接口与迁移变更汇总

### 6.1 接口

| 方法 | 路径 | 权限 | 状态 | 条目 |
| --- | --- | --- | --- | --- |
| GET | `/api/assets?sort=priority&priority_band=…` | View | 扩展 | 1.1 |
| GET | `/api/companies/{id}/risk-assets` | View | 新增 | 1.2 |
| GET | `/api/asset-planes/{plane}/items/export` | View | 新增 | 1.3 |
| POST | `/api/asset-planes/{plane}/items/batch/owner` | Operate | 新增 | 1.3 / 2.3 |
| POST | `/api/asset-planes/{plane}/items/batch/tags` | Operate | 新增 | 1.3 |
| POST | `/api/assets/batch/owner`、`/api/assets/batch/tags` | Operate | 新增 | 1.3 / 2.3 |
| GET / POST / PATCH / DELETE | `/api/asset-views` | View / Operate | 新增 | 1.4 |
| POST | `/api/asset-planes/{plane}/merge-preview` | View | 新增 | 2.1 |
| POST | `/api/asset-planes/{plane}/merge` | Operate | 新增 | 2.1 |
| GET | `/api/asset-planes/{plane}/items/{refId}/field-provenance` | View | 新增 | 2.2 |
| GET | `/api/asset-planes/{plane}/owner-suggestions` | View | 新增 | 2.3 |
| PATCH | `/api/asset-planes/{plane}/items/{refId}/archive` | Operate | 新增 | 2.3 |
| POST | `/api/asset-planes/{plane}/items/batch/archive`（外网 `/api/assets/{id}/archive`、`/api/assets/batch/archive`） | Operate | 新增 | 2.3 |
| GET | `/api/companies/{id}/asset-analytics` | View | 新增 | 3.1 |
| POST | `/api/asset-relations/{id}/review` | Operate | 新增 | 3.2 |
| POST / GET | `/api/companies/{id}/asset-snapshots` | Operate / View | 新增 | 3.3 |
| GET | `/api/companies/{id}/assets/export` | View | 新增 | 3.3 |

### 6.2 迁移（编号实施时按顺序落，不跳号、不改已应用迁移）

| 迁移 | 内容 | 条目 |
| --- | --- | --- |
| `0134_asset_entry_score_ref_index.sql` | `asset_entry_scores(asset_ref_id, priority_score DESC NULLS LAST, scored_at DESC, score_id DESC)` | 1.1 |
| `0135_asset_ref_tags.sql` | `asset_refs.tags TEXT[]` + GIN（只服务内网 / 云；外网沿用 `assets.tags`） | 1.3 |
| `0136_asset_saved_views.sql` | `asset_saved_views`（个人视图，无 `shared`） | 1.4 |
| `0137_asset_plane_filter_indexes.sql` | 内网 / 云结构化筛选索引（只在 `EXPLAIN` 证明有收益时落地） | 1.4 |
| `0138_asset_ref_merge.sql` | `asset_refs.merged_into_ref_id / merged_at / merged_by` + 局部索引 | 2.1 |
| `0139_asset_ref_archive.sql` | `asset_refs.archived_at / archived_by / archive_reason` + `(plane, local_id)` 索引 | 2.3 |
| `0140_asset_relation_review.sql` | `asset_relations.review_state / reviewed_by / reviewed_at / review_reason` + 索引 | 3.2 |
| `0141_company_asset_snapshots.sql` | `company_asset_snapshots` | 3.3 |

> 2.2 复用既有 `asset_field_claims`，不新增迁移；`0136` 里的 `is_default` 唯一索引等表内索引随所属迁移文件一起创建。Agent 工具的参数变化（`search_asset_plane` / `list_assets`）见 3.4，不是 HTTP 路由。

## 7. 权限与安全边界

- 读接口用 `perm.View`。作用域类接口统一走 `ownerScopeForRequest`：请求的作用域无权时返回 **403**（`authorizeAssetPlaneScope`）；条目不存在或不在请求作用域内返回 **404**（`AssetPlaneStore.Detail` 的可见性谓词）；`owner_scope=all` 也必须经过同一授权函数。
- **当前架构没有企业级 ACL**（`server/asset_planes_api.go:24` 注释）：任何具备 `perm.View` 的主体都能列出与查看所有企业。本方案不新增企业 ACL，也不使用“跨企业不可见 / 仅同企业可见”这类无法执行的表述；保存视图因此设计为个人视图，不做共享。
- `unassigned`：读 / 列出要求 `View` + `Operate / ApprovePolicy / SystemAdmin`（`authorizeAssetPlaneScope`）；`unassigned` 的**数据源配置**只读（C1）；未归属资产可由上述权限主体改归属（沿用既有单条 owner 接口语义，批量归属、归档、建议归属同口径）。
- 写接口用 `perm.Operate` + `ownerScopeForRequest` 作用域校验；`owner_scope=all` 不能作为写目标；目标为内网 / 云时必须真实 company（`requireIntranetCompanyScope` / `requireCloudCompanyScope`）；合并要求同 plane、同 `owner_scope_id`；外网显式归属同时写 `company_source='explicit'` 并留审计。
- 导出、字段来源、关系 `evidence` 出参沿用现有脱敏（`RedactJSONValue` / `redactAssetPlaneDetail`）并只输出白名单键，不包含截图、凭证、原始 artifact。
- 保存视图的 `user_id` 只取自当前登录主体，`query_json` 只接受白名单键；视图名称、原因文本按纯文本渲染并转义。
- 归档不是删除；本轮不提供任何批量物理删除；合并必须单条、有原因、有审计。
- 新增查询参数只接受白名单值；SQL 片段来自常量映射，绝不拼接用户输入。

## 8. 测试与验证计划

### 8.1 Go / PG（在 Kali 执行）

- 把改动文件 `scp` 到 `~/Suncrow-verify/`，执行 `gofmt`、`go build ./db ./server ./cmd/...`；PG 全量测试用 `~/kali-pg-test2.sh ~/Suncrow-verify ./...`。
- 新增单测覆盖：`sort=priority` 与 `priority_band` / `scored` 的白名单、NULL 语义、稳定次序，且排序结果与 `AttachAssetPriorities` 摘要逐条一致；`priority` 在 `stale / recompute_pending / error / NULL` 下的顺序；外网 `name / missing` 不被接受；
- 三域排序方向与 `freshness` 边界（7 / 8 / 30 / 31 天、`last_seen` 为 NULL 时 `last_seen asc` 与 `freshness=stale` 一致）；标签规范化与批量部分失败；保存视图只能读写本人、`query_json` 白名单；归档过滤（含外网 `assets` join）；
- 外网批量归属写 `company_source='explicit'` 后 `RecomputeAttribution` 不回退，子表 `owner_scope_id` 与 `asset_refs` 一致；导出超过 `assetExportMaxRows` 返回 `X-Suncrow-Truncated: 1`；
- 合并：`information_schema` 枚举结果与代码覆盖一致、preview 不写库、每类唯一键冲突 / 关系自环 / 自引用 / 目标已合并链 / 整体回滚；字段来源按 `fieldClaimOutranks` 排序与 `set_union / snapshot_set` 折叠；关系审核审计与 other 端点可见性；`freshness`。
- 为 1.4 的索引与深分页保留 `EXPLAIN (ANALYZE, BUFFERS)` 记录（测试企业数据，至少 1 万条外网 / 1 千条内网）。

### 8.2 Web

- `npx tsc --noEmit`、`npx biome check <changed files>`、`$env:NEXT_EXPORT="1"; npx next build`。
- `assets-page.reducer.test.mjs`（`--import ./scripts/register-alias.mjs`）回归；`npm run test:i18n` 确认五套词典 key 对齐。

### 8.3 手工验收（使用专用测试企业）

- M1：外网按 `priority` 排序、按评级筛选；企业页看到 Top 资产并跳转到详情；无评分企业空态。
- M2：内网 / 云排序与方向、导出（含截断头）、多选批量归属与标签；`unassigned` 数据源只读但可迁入企业；外网批量归属后跑一次归因重算确认不回退；保存视图与列配置；深分页保护。
- M3：触发或构造一条疑似重复候选 → 预演 → 合并 → 查审计与引用；查看字段来源（当前主张 + 被压下的主张及原因，不是“历史时间线”）；未归属批量归属 / 建议归属 / 归档恢复；新鲜度筛选与 `last_seen asc` 口径。
- M4：企业页分析与快照对比；关系审核与 other 端点可见性；agent `search_asset_plane` / `list_assets` 与页面同 scope 结果一致。
- 验收产生的测试数据在结束后清理干净。

## 9. 验收清单

- [ ] 1.1 外网 `sort=priority`、`priority_band` 过滤、URL 持久化、单测
- [ ] 1.2 企业页「重点资产」与「风险构成」，跳转详情，空态
- [ ] 1.3 三域排序与方向对齐（外网不加 `name / missing`）、内网 / 云导出（200k 上限 + 截断头）、多选批量归属与标签、外网批量接口与 explicit 归属、标签筛选
- [ ] 1.4 保存视图、列配置、结构化筛选（真实列）、深分页保护、`EXPLAIN` 留档
- [ ] 2.1 疑似重复候选、合并预演、单条可审计合并、`merged_into` 跳转
- [ ] 2.2 字段级来源接口（复用 `asset_field_claims`）与详情来源展示
- [ ] 2.3 批量归属、建议归属、归档 / 恢复
- [ ] 2.4 `freshness` 字段、筛选、badge、`last_seen asc` 口径统一（不新增排序键）
- [ ] 3.1 企业资产分析接口与三张卡片
- [ ] 3.2 关系 `relation_id / evidence` 出参、other 端点可见性修正、确认 / 否定、按关系筛选
- [ ] 3.3 企业快照与对比、跨域导出
- [ ] 3.4 Agent 与页面共用查询规范化（`search_asset_plane` / `list_assets`），scope 不扩权
- [ ] 五套 i18n 词典同步；Go / PG / Web 验证通过

## 10. 风险、非目标与回滚

- **优先级语义风险**：`priority_score` 可为 `NULL`，未评分与 `insufficient_data` 必须区分；`stale` 只做同分降权（与 `AttachAssetPriorities` 一致，不能写成“过期分一律靠后”）；`recompute_pending / error` 会原样出参，UI 必须按 `score_status` 标注；内网 / 云没有评分，界面不得暗示有。
- **性能风险**：`sort=priority` 的 LATERAL 在极大数据量下可能变慢；先以索引 + `EXPLAIN` 验证，不达标时再评估写时汇总列（非本轮）。`attrs_json` 为计算值，本轮不对其建索引。
- **批量风险**：部分成功必须如实展示；任何批量写都要有上限与逐条结果。
- **外网归属一致性风险**：手工显式归属只改 `assets.company_id`（触发器同步 `asset_refs.owner_scope_id`），而既有的 `RecomputeAttribution` 与子表 `owner_scope_id` 并不同步；实施前必须核查并以测试锁定“子表归属与 ref 归属一致”，否则外网列表、评分、关系、字段来源会看到不同的归属。
- **合并风险**：合并涉及 24+ 张以 `asset_refs(id)` 为外键的表（以 `information_schema` 现场枚举为准），且存在多处唯一键冲突与关系自环；实施前必须完整枚举并用测试覆盖；跨 `owner_scope_id` / 跨 plane 一律拒绝；源 ref 只标记不物理删除。
- **关系可见性风险**：既有 `AssetLinksForRef` 直接 `JOIN asset_refs other` 未对 other 端点做 owner scope 过滤，可能把不可见企业的 `display_name` 暴露给仅可见一端的主体；3.2 必须先复核并修正。
- **归档风险**：归档只影响默认可见性，不删除数据；恢复必须能回到原归属。
- **回滚**：所有迁移均为追加列 / 表 / 索引，回滚只需下线对应 UI 与路由，列可保留；无破坏性数据变更。
- **非目标**：不重做既有 DSL / 截图 / 补全链路；不做自动合并、自动归属、自动归档、自动物理删除；不做企业级 ACL 与共享视图；不做字段历史表；不新增扫描能力；不新增报告模板；不修改 `0109` ～ `0133` 已应用迁移；不自行打 tag 或发布 Release。

### 待实施前确认的决策项

1. `recompute_pending / error` 的分数是否降权：默认**不降权**，与 `AttachAssetPriorities` 保持一致，仅在徽标上标注状态。
2. 合并时目标已带 `merged_into_ref_id`：默认**解析到最终根**再合并；同时禁止形成环。
3. 外网手工归属是否允许覆盖已有的 `explicit` 归属：默认允许，但必须填 `reason` 并写审计。
4. `last_seen` 升序时空值位置：建议统一 `NULLS FIRST`，与 `freshness = stale` 的归类一致（会改变既有内网 / 云 asc 排序的空值位置，需在变更说明里写明）。
5. `AssetLinksForRef` 的 other 端点可见性若是真实泄漏：作为 3.2 的前置安全修复单独提交，不和大功能混在一起。
6. 是否在未来引入企业级 ACL：若引入，再评估保存视图共享、企业隔离列表等能力；本轮不做。

## 11. 实施记录（留空，实施时填写）

| 日期 | 里程碑 | 提交 | 说明 |
| --- | --- | --- | --- |

## 附录 A：复审记录（基线 `787ecd27`，第二轮代码核对）

本轮逐项核对代码后修正了以下问题，方案以此处结论为准：

1. **优先级排序语义写错**：原稿写成“`stale` 状态排在新鲜分之后”，与 `AttachAssetPriorities` 实际顺序（分数优先，`stale` 仅同分降权）不符；已改为与其逐项一致，并补充 `recompute_pending / error` 原样出参的核实备注。
2. **导出常量不一致**：原稿自造 50,000 行上限与 `X-Suncrow-Truncated: true`；现改为与既有 `exportAssets` 一致的 `assetExportMaxRows = 200000`、`X-Suncrow-Truncated: 1`，并支持 `xlsx`。
3. **“同企业共享视图”无法执行**：架构没有企业级 ACL（`server/asset_planes_api.go:24`），共享视图与多处“跨企业不可见”表述已删除；保存视图改为个人视图。
4. **误以为字段来源需要新表**：`asset_field_claims`（`0130`）已保存逐字段主张与 `fieldClaimOutranks` 规则；2.2 改为直接出参，删除原 `0139_asset_field_provenance` 迁移；同来源历史本就没有保存，明确本轮不做历史时间线。
5. **关系出参现状写错**：`links` 已返回 `confidence / source_kind / source_id / confirmed_at`（`AssetPlaneRelation`），缺的是 `relation_id` 与 `evidence`；审核改为仅在 `asset_relations` 追加 `review_state` 等列（`0140`），不动 `state` 约束。
6. **`unassigned` 写语义写错**：未归属的**数据源配置**只读（C1），但未归属资产可由具备 `View` + `Operate / ApprovePolicy / SystemAdmin` 的主体改归属（既有 `PATCH .../owner` 即如此）；批量归属、归档、建议归属已按此口径改写。
7. **外网不能简单“对齐 name / missing / 标签存储”**：`assets` 没有统一 `name` 列与 `missing_fields`；外网标签沿用 `assets.tags`，仅内网 / 云新增 `asset_refs.tags`。外网批量归属写明要置 `company_source='explicit'`，并标注子表 `owner_scope_id` 未必同步的风险。
8. **Agent 工具名与契约写错**：补上 `search_asset_plane`，并说明 `list_assets` 因 DSL 必填不加 `plane` 参数；`list_assets` 走独立的 `QueryDSLInScope`，需单独补排序与 `AttachAssetPriorities`。
9. **新增关系可见性风险**：`AssetLinksForRef` 的 other 端点未做 owner scope 过滤，可能泄漏不可见企业的 `display_name`，列为 3.2 的前置修正。
10. **新鲜度排序冗余**：删除 `sort=freshness`，最久未见复用 `last_seen asc`；指出 `last_seen` 升序 `NULLS LAST` 与空值归 `stale` 的口径冲突，要求统一为 `NULLS FIRST`。
11. **合并范围被低估**：实查有 24+ 张表外键引用 `asset_refs(id)`，且多处唯一键冲突与关系自环需处理；2.1 已列出表清单、冲突处理、自环删除与目标已合并链的处理要求。
12. **迁移编号冲突**：修正了 `0137` 同时被“筛选索引”和“归档”占用的问题，迁移表重排为 `0134` ～ `0141`。
