# 资产与企业下一轮优化方案：风险优先 · 三域一致 · 企业视角

> 状态：待评审 / 未实施（提案）。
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
| 1 | 1.3 | 三域工具对齐：排序键、导出、多选批量、标签 | P0 |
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
- **Agent 已有两条只读通道**：外网 `list_assets` / `get_asset_context`（`agent/tools_insert.go`），内网 / 云的 `get_asset_plane_overview` / `get_asset_plane_item`（`agent/asset_plane_tools.go`，按任务已批准企业 scope 读取）。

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
3. **三域同一语义。** 共用一套参数规范化（排序键、方向、评级、新鲜度）与前端组件；共享排序键（`last_seen`、`name`、`missing`）在三域含义完全一致；按域能力裁剪选项，界面标注必须诚实（内网 / 云没有评分就不出现“风险分”）。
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
- 排序语义 = 该资产**最高入口分**，与 `AttachAssetPriorities` 的取舍规则一致：`priority_score DESC NULLS LAST`，`stale` 状态排在新鲜分之后，再按 `scored_at DESC, score_id DESC`；最外层追加 `assets.id DESC` 保证分页稳定。
- 新增 `priority_band` 过滤：`critical | high | normal | low | insufficient_data`（单个值，白名单校验，非法返回 `400 invalid_priority_band`）；`insufficient_data` 只匹配“已评分但证据不足”的入口，**未评分资产**用 `scored=false`（`scored=true|false`，白名单）单独表达，二者不混用。
- 与 `type / quality / dsl / company_id / task_id / unassigned` 全部正交；`ORDER BY` 只在最外层应用一次，`count / total` 不受排序影响。
- 实现方式：列表查询对 `asset_entry_scores` 做强关联子查询（`LEFT JOIN LATERAL (... ORDER BY 同 AttachAssetPriorities ... LIMIT 1)`）取最高分；新增迁移 `0134_asset_entry_score_ref_index.sql` 增加 `(asset_ref_id, priority_score DESC NULLS LAST, scored_at DESC, score_id DESC)` 索引，避免逐行回表（现有 `UNIQUE(asset_ref_id, entry_kind, entry_key)` 只覆盖 `asset_ref_id` 前缀，若 `EXPLAIN` 证明已足够可省去该索引）。若 `EXPLAIN` 显示 1 万级以上资产耗时不可接受，再评估写时维护的汇总列（本轮不做）。

**前端**

- `asset-sort-select.tsx` 增加“风险优先级”选项（按 plane 能力裁剪）；`assets/page.tsx` 继续用 URL 持久化 `sort / order`，切换即 `setPage(0)`。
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

- 权限：`perm.View`；企业存在性与可见性校验沿用企业详情接口（不存在或不可见返回 404）；`limit` 上限 50。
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

- 外网 Top 取 `priority_score` 最高且非 stale 的入口；内网 / 云没有评分，只返回“信息缺口最大”的条目并标注 `scored: false`，字段名不叫 score。

**前端（企业详情页）**

- 新增「重点资产」卡片：三域分段（外网 / 内网 / 云），外网显示评级徽标 + 分数 + 入口类型，内网 / 云显示缺口字段；点击跳转 `/function/assets?plane=external&ref=…` 或内网 / 云面板的 `?ref=` 深链并自动打开详情 Sheet。
- 新增「风险构成」横向堆叠条：只统计外网已评分资产，未评分单独列出数量，不并入任何评级。
- 空态：没有评分数据时显示“尚无评分数据（由入口优先级评分任务生成）”，不显示 0 分或空图。

**验收**

- 企业页数字与 `GET /api/assets?company_id=…&sort=priority`、`priority_band` 筛选结果一致。
- 点击 Top 资产能定位到对应域详情；跨企业不可见；无评分企业显示空态。

### 1.3 三域工具对齐：排序键、导出、多选批量、标签

**目标**：内网 / 云不止“能查”，而是和外网拥有同一套日常操作；同时补齐外网缺的批量能力。

**现状**：外网有导出、单条标签、批量补全；内网 / 云只有 `last_seen / name / missing` 排序与单条改归属 / 修正；`asset_refs` 无标签列。

#### (1) 排序键统一

- 共享语义（三域一致）：`last_seen`（默认，最近发现）、`name`、`missing`（缺字段优先，`has_missing DESC` 后按 `last_seen`）。
- 外网：`ParseAssetSort` 白名单补齐 `name / missing`，默认方向分别为 `asc / desc`；`orderByClause` 复用与内网相同的表达式语义。
- 内网 / 云：保持现有三项，**不新增 `risk` 别名**（没有评分就不伪装）。
- 前端 `AssetSortSelect` 接收 `plane` 能力参数渲染选项，三域共用同一组件与文案。

#### (2) 导出

- 新增 `GET /api/asset-planes/{plane}/items/export?format=csv|json`，复用列表的全部筛选 / 排序 / 作用域参数；权限 `perm.View` + 既有 owner scope 校验（与列表完全相同）。
- 行数上限（默认 50,000，可用 `limit` 降低，不可提高）；超限时响应头 `X-Suncrow-Truncated: true`，前端提示“已截断，请缩小筛选范围”。
- 列 = 列表可见列 + `fields / structured` 中白名单的常用字段，扁平化输出；敏感值沿用 `redactAssetPlaneDetail` / `RedactJSONValue` 的脱敏规则，不导出截图、凭证、原始 artifact。
- 导出实现放在 `AssetPlaneStore` 的流式查询（`rows` 边读边写），不在内存里拼全量。

#### (3) 多选批量：归属与标签

- 前端：内网 / 云 / 外网列表表头复选框 + 行选择 + 已选计数条；批量操作 = 「批量归属」「添加标签」「移除标签」。
- 接口（内网 / 云）：
  - `POST /api/asset-planes/{plane}/items/batch/owner`，body `{ "ref_ids": [1,2], "company_id": 3 }`；`perm.Operate` + 目标企业可写；逐条复用 `ReassignOwner`，≤100 条，返回每条 `{ref_id, ok, error}`；`unassigned` 目标仍不可写。
  - `POST /api/asset-planes/{plane}/items/batch/tags`，body `{ "ref_ids": [1,2], "add": ["web"], "remove": ["old"] }`；同一标签集合上限 20 个、单个 ≤32 字符、去首尾空白、去重（大小写不敏感去重、保留首次写法）；整体校验失败返回 400，逐条写结果；审计 action 为 `asset_plane_tags`。
- 接口（外网）：`POST /api/assets/batch/owner`、`POST /api/assets/batch/tags`，语义与上面一致，内部适配 `assets.company_id` 与 `asset_refs`（外网标签落在同一个 `asset_refs.tags` 上，避免两套标签）。
- 新迁移 `0135_asset_ref_tags.sql`：`ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}'`；GIN 索引 `idx_asset_refs_tags ON asset_refs USING GIN (tags)`。
- 列表参数：三域列表支持 `tag=`（单个精确匹配，白名单字符集），且返回 `tags` 字段；侧栏增加标签分组。
- 批量语义：逐条独立事务；不提供批量硬删除。

**验收**

- 内网 / 云 / 外网（外网缺的键补齐后）排序结果与语义一致；非法 `sort / order / tag` 返回 400。
- 内网 / 云导出 CSV / JSON 行数、列、脱敏正确；导出筛选与列表同参数同结果；截断头生效。
- 批量归属与标签：全成功、部分失败、超 100 条、无权限、`unassigned` 目标均按契约表现；审计可查；标签筛选命中。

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
    company_id  BIGINT NULL,
    name        TEXT NOT NULL,
    query_json  JSONB NOT NULL DEFAULT '{}',
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    shared      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, plane, name),
    CONSTRAINT ck_asset_saved_views_shared_company CHECK (shared = FALSE OR company_id IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS idx_asset_saved_views_plane_shared ON asset_saved_views(plane, company_id) WHERE shared;
```

- 接口：`GET /api/asset-views?plane=&company_id=`（自己的 + `company_id` 对应的同企业共享视图）、`POST /api/asset-views`、`PATCH /api/asset-views/{id}`、`DELETE /api/asset-views/{id}`；读 `perm.View`，写 `perm.Operate` 且仅本人可改自己的视图；`shared=true` 必须带创建人可写的 `company_id`，仅对同企业可见；共享视图在未选企业（全部企业）时不出现在列表里。
- `query_json` 服务端按白名单键校验（`dsl / type / sort / order / priority_band / freshness / tag / quality / 侧栏分面键 / visible_columns`），不存任意 JSON；`name` ≤40 字符，单用户单 plane ≤30 个视图。
- 前端：资产页工具栏「视图」下拉（保存当前筛选、应用、重命名、删除、设为默认）；应用后写入 URL，保持可分享。

#### (2) 列配置

- 每域维护列白名单（`id / name / type / secondary / scope / domain / source / tags / last_seen / priority / missing_fields …`），`visible_columns` 存入视图的 `query_json`，未保存时放 `localStorage` 作为该域默认。
- 表头菜单勾选显示 / 隐藏，至少保留 1 列；外网与资源域面板共用同一组件。

#### (3) 结构化筛选（基于真实列，不基于计算表达式）

- 侧栏增加常用字段的精确 / 枚举筛选：内网（`os`、`hostname`、`ip`、`mac`、`domain`、`join_state`），云（`provider`、`account_id`、`region`、`resource_type`），外网（`priority_band`、`type`、`quality`、`tag`）。
- 服务端实现：内网 / 云把结构化键映射到 `intranet_hosts` / `cloud_*` 的真实列（如 `operating_system`、`ip_addresses`、`join_state` 等，实施先核对列名），用参数化精确匹配；不再新增对 `attrs_json` 计算文本的模糊匹配。
- 索引：先用 `EXPLAIN (ANALYZE, BUFFERS)` 在测试企业数据上验证，再在 `0137_asset_plane_filter_indexes.sql` 中添加所需 btree / GIN 索引（例如 `intranet_hosts(owner_scope_id, join_state)`、`cloud_* (owner_scope_id, provider)`、`ip_addresses` 的 GIN）；**若验证无收益则不加**，不囤积无用索引。
- 自由文本搜索保留，但保持 200 rune 上限与 LIKE 转义；只有在慢查询数据证明必要时，才评估把 `attrs` 摘要落成存储列（本轮不做）。
- 深分页保护：`offset` 上限（如 10,000）超出返回 `400 offset_limit_exceeded`，提示缩小筛选或导出。

**验收**

- 保存 / 应用 / 重命名 / 删除 / 设为默认视图可用；刷新后一致；非法 `query_json` 键被拒绝。
- 列配置对三域生效且刷新记忆；至少保留 1 列。
- 结构化筛选结果与直接查询真实列一致；`EXPLAIN` 记录留档；深分页保护生效。

## 4. Phase 2（P1）：治理与可信

### 2.1 疑似重复建议、合并预演与可审计合并

**目标**：从“靠人发现重复、直接执行合并”升级为“规则给出高置信建议 → 预演影响 → 单条确认合并 → 全程可审计”。

**现状**：`db/asset_duplicates.go` 仅覆盖历史 canonical-key 冲突（`GET /api/assets/duplicates`、`POST /api/assets/duplicates/merge` 调 `suncrow_merge_duplicate_assets()`）；`AssetIngestService` 的 `resolve-batch` 只支持 `promote / reject`，merge 只能单条且无预演；跨来源（FOFA / 测绘 / 扫描 / AI）的疑似同一实体没有建议队列。

**设计**

- **建议只写候选，不自动合并**：ingest 阶段在确定性强的规则命中且缺少强标识等价时，写入 `asset_candidates` 的 `candidate:possible_duplicate:<hash>` 条目（`state='pending'`），`warnings / candidate_key` 里带规则名与证据摘要。首版规则只收高置信、可解释的几类（实施时逐条评审）：
  - 同 IP + 同端口 + 同 TLS 证书指纹；
  - 同 host 不同 scheme / 默认端口写法（`https://a:443` 与 `https://a`）；
  - 同证书 SAN 覆盖的证书资产与对应服务；
  - 同云资源 ID / ARN 不同来源。
- **合并预演**：`POST /api/asset-planes/{plane}/merge-preview`，body `{ "source_ref_id": 9, "target_ref_id": 12 }`，`perm.View`（预演只读）；返回：
  - 将被重绑的引用计数：`asset_observations`、`asset_relations`、`finding_asset_refs`、`task_asset_refs`、`asset_entry_scores`、标签、其它以 `asset_ref_id` 外键引用的表（实施前用 `information_schema` 枚举全部 FK 并写进验收）；
  - 字段冲突清单（两边不同值：字段、source 值、target 值、按来源优先级建议保留哪个）；
  - 不可合并原因（跨 plane、跨企业、任一方不可见、源 / 目标相同、已被合并）。
- **合并执行**：`POST /api/asset-planes/{plane}/merge`，body `{ "source_ref_id": 9, "target_ref_id": 12, "field_choices": {...}, "reason": "…" }`；`perm.Operate` + 同企业 + 双端可见；`reason` 必填（≤500 字符）。单事务内重绑全部引用、按来源优先级合并字段、写 `asset_scope_audit`（action=`asset_merge`，detail 含 preview 摘要与字段选择），源 ref 标记 `merged_into_ref_id` 而非物理删除。不做批量自动合并。
- **迁移 `0138_asset_ref_merge.sql`**：`asset_refs.merged_into_ref_id BIGINT NULL REFERENCES asset_refs(id)` + `merged_at / merged_by` + 局部索引；所有列表 / 计数 / 搜索默认 `merged_into_ref_id IS NULL`，详情访问已合并 ref 时返回 `301` 语义的 `merged_into` 指向（前端自动跳转目标并提示）；`asset_refs` 唯一约束冲突在合并时按目标 retarget。
- **前端**：治理中心新增「疑似重复」分组（按规则名与证据分组展示，可展开看字段冲突），「预演」弹窗展示引用迁移与字段冲突，「确认合并」需勾选冲突取舍并填写原因；合并记录在治理中心可回看。

**验收**

- 高置信重复进入候选队列且附带规则与证据；不自动合并。
- preview 不写库、不改变任何计数；跨企业 / 跨 plane / 不可见 / 自合并全部被拒绝且不泄露对端信息。
- merge 单事务成功或整体回滚；审计可查；合并后 finding / task / relation / 评分引用均指向目标；已合并 ref 不再出现在列表与计数里。

### 2.2 字段级来源与覆盖过程

**目标**：详情里每个关键字段都能回答“当前值从哪来、什么时候来的、覆盖了谁、为什么是它”。

**现状**：`asset_observations`（`0109`）有 `source_kind / source_id / method / confidence / evidence JSONB / first_seen / last_seen`，`asset_ingest_identity.go` 内部已有 per-field 的 `Value / Policy / Priority / Confidence / ObservedAt` 合并决策；但界面只以“来源列表”和“缺失字段”呈现，没有逐字段的覆盖时间线。`evidence` 是否保存了每个字段的取值与被覆盖值、以及外网 `assets` 的来源记录是否足以还原每次覆盖，需要在实施前核对；不足的部分才由迁移补齐。

**设计**

- **只读接口**：`GET /api/asset-planes/{plane}/items/{refId}/field-provenance`（`perm.View` + 同详情可见性校验，不可见 404）；返回按字段分组：

```json
{
  "fields": [
    {
      "field": "operating_system",
      "current": { "value": "Windows Server 2019", "source_kind": "smb", "source_id": "…", "method": "observed", "observed_at": "…", "confidence": 0.9, "policy": "…", "priority": 70 },
      "superseded": [
        { "value": "Windows Server 2016", "source_kind": "nmap", "observed_at": "…", "reason": "lower_priority_source" }
      ]
    }
  ],
  "missing": [{ "field": "mac", "reason": "not_observed", "last_attempt_at": "…" }]
}
```

- 数据来源：优先复用 `asset_observations.evidence` 与 `asset_ingest_identity` 的合并记录；只有核对确认现有表没有保存被覆盖值时才新增迁移 `0139_asset_field_provenance.sql` 的 `asset_field_history(ref_id, field, value_json, source_kind, source_id, method, observed_at, confidence, policy, priority, superseded_by, superseded_at)`，由现有 identity 合并路径在“写入 / 覆盖”时同事务追加，不回填历史。外网对齐同一张表（`ref_id` 指向外网 `asset_refs` 行），避免第二套来源模型。
- 字段白名单：`name / ip / hostname / os / port / protocol / service / product / version / title / tls / domain / owner / 云资源关键字段` 等；响应脱敏沿用 `RedactJSONValue`，不返回凭证。
- **前端**：详情新增「来源」页签（或并入“采集”页签）：字段表格每行显示当前值 + 来源徽标 + 时间，点击展开覆盖时间线；缺失字段显示“为什么缺”（`not_observed / unreadable / auth_required` 等既有原因，没有就不写）。

**验收**

- 任一关键字段可看到当前值来源与覆盖记录；同一字段多次观测时按时间展示被覆盖值。
- 缺失字段能说明原因；无记录不伪造。
- 跨企业不可见返回 404；脱敏规则生效。

### 2.3 未归属治理：批量归属、建议归属、归档与保留

**目标**：让 `unassigned` 不再是“只进不出”的黑洞，同时给过期数据一个明确的去处。

**现状**：只有单条 `PATCH .../items/{refId}/owner`；`unassigned` 数据源只读；云强制真实 company；没有批量归属、没有建议、没有归档 / 保留。

**设计**

- **批量归属**：复用 1.3 的 `POST .../items/batch/owner`（外网 `POST /api/assets/batch/owner`），未归属列表支持多选后一键归属到某企业。
- **建议归属（只读建议，不自动写）**：
  - 新增 `GET /api/asset-planes/{plane}/owner-suggestions?limit=50`（`perm.View`，`unassigned` 可读）或在 `unassigned` 列表每行返回 `owner_suggestion`；
  - 依据按可信度从高到低，逐条给出 `{ "company_id": 3, "company_name": "ExampleCorp", "basis": "network_scope", "evidence": "10.20.0.0/16 -> 企业 #3", "confirmed": true }`：
    1. 内网：已有 `network_scopes` 的归属 / 确认记录（复用 `.../network-scopes/{id}/owner` 的既有机制，不建第二套）；
    2. AD 域：`ad_domains` / `host_directory_bindings` 指向的企业；
    3. 云：租户 / 账号绑定到企业的既有记录；
    4. 外网：资产域名与企业域名（含已确认的根域）匹配。
  - 没有依据就不给建议；界面显示“建议：某企业（依据：…）”，勾选后仍需在确认弹窗中选择目标企业再批量归属；归属动作照常写审计。
- **归档与保留**：
  - 迁移 `0137_asset_ref_archive.sql`：`asset_refs.archived_at TIMESTAMPTZ NULL`、`archived_by TEXT`、`archive_reason TEXT`，局部索引 `(plane, owner_scope_id) WHERE archived_at IS NULL`。
  - 归档 = 从默认列表 / 默认统计 / 建议队列中隐藏，可在“已归档”筛选中查看并恢复；不是删除。列表 / 计数默认追加 `archived_at IS NULL`；外网列表通过 `asset_refs(plane='external', local_id=assets.id)` 关联同样排除归档。
  - 接口：`PATCH /api/asset-planes/{plane}/items/{refId}/archive`，body `{ "archived": true|false, "reason": "…" }`（归档必填 reason，恢复可空）；批量 `POST /api/asset-planes/{plane}/items/batch/archive`，body `{ "ref_ids": [...], "archived": true|false, "reason": "…" }`，逐条独立事务、≤100 条；外网对应 `PATCH /api/assets/{id}/archive` 与 `POST /api/assets/batch/archive`。均要求 `perm.Operate` + 当前所属企业可写，写 `asset_scope_audit`（action=`asset_archive` / `asset_restore`）。
  - 保留策略首版只做：手动归档（单条 / 批量，`perm.Operate`，必填 reason）+ “按 `last_seen` 超过 N 天的建议归档”只读列表（N 走 2.4 的同一阈值）；**不做自动归档、不做自动物理删除**。物理清除仅保留为后续管理员级、二次确认、写审计的独立提案。

**验收**

- 未归属列表可多选批量归属；部分失败如实返回；`unassigned` 本身不可写。
- 建议归属附依据且不自动写；确认后归属成功并写审计；无依据不显示建议。
- 归档后默认列表 / 计数不包含；已归档筛选可见并可恢复；恢复后回到原归属；操作均有审计。

### 2.4 新鲜度（stale）标识与筛选

**目标**：把“很久没再被观测到”的资产明确标出来，与“缺字段”区分。

**现状**：`missing` 排序是 `has_missing DESC`（缺字段优先）；外网只有 `quality=ok|suspicious`；`asset_entry_scores.stale` 只表示评分证据过期（30 天），不是资产活跃度。

**设计**

- 统一新鲜度分级（服务端常量，前后端不各自写死）：`active`（`last_seen` ≤ 7 天）、`aging`（8 ～ 30 天）、`stale`（> 30 天）；`last_seen` 为空按 `stale`。阈值放在后端一处，接口返回 `freshness` 字段，前端只渲染。
- 列表参数 `freshness=active|aging|stale`（三域通用，白名单校验）；返回每行 `freshness`；侧栏增加“新鲜度”分组与计数。
- 排序：`sort=freshness` 语义 = 最久未见优先（`last_seen ASC NULLS FIRST`），三域一致；表格显示 badge（活跃 / 变旧 / 陈旧）。
- 与 2.3 的“建议归档”共用同一阈值，避免两套口径。

**验收**

- 三域列表 `freshness` 字段与筛选正确；边界值（7 / 8 / 30 / 31 天、空值）按定义归类；`sort=freshness` 稳定。

## 5. Phase 3（P2）：企业视角与 Agent 口径

### 3.1 企业资产分析：趋势、来源构成、覆盖度

**目标**：企业详情页从截面升级为可判断“在怎么变、覆盖得怎么样”的视图。

**新增接口 `GET /api/companies/{id}/asset-analytics?days=30`**（`perm.View`，企业可见性同详情；`days` ∈ 7 / 30 / 90）

- `growth`：按天新增（`first_seen` 日聚合）与首次发现，按域分组 + 合计；时区口径在响应里标明。
- `source_mix`：`asset_observations.source_kind` 计数，按域分组。
- `coverage`：每域 `has_missing` 占比、内网 / 云 app 截图覆盖率、外网 HTTP / TLS 采集覆盖率、最近一次观测时间。

**前端**：企业页新增 3 张卡片——趋势迷你图（可切 7 / 30 / 90 天）、来源构成条、覆盖度进度条；点击卡片下钻到对应资源域并带预置筛选；数据为空时显示空态，不补零造假。

**验收**：接口数字与对应域列表可复算一致；跨企业不可见；空数据空态正确。

### 3.2 关系证据、人工确认 / 否定、按关系筛选

**现状**：`asset_relations`（`0109`）表里已经有 `confidence / source_kind / source_id / evidence JSONB / confirmed_at`，`state` 只允许 `observed / inferred / candidate`；但 `links` 接口目前只返回 `relation_kind / state / other_* / last_seen`（`db/asset_links.go`），证据与置信度没有出参；也没有人工确认 / 否定的写入路径，不能按关系筛资产。

**设计**

- **证据出参**：`links` 返回的每条关系补 `confidence / source_kind / source_id / evidence / confirmed_at`（直接读取 `asset_relations` 已有列，无需迁移）；`evidence` 只输出白名单键，不返回任意原始载荷。
- **人工确认 / 否定**：不改 `state` 的既有取值约束（`observed / inferred / candidate` 仍表达关系产生方式），新增迁移 `0140_asset_relation_review.sql` 增 `review_state TEXT NOT NULL DEFAULT 'unreviewed' CHECK (review_state IN ('unreviewed','confirmed','rejected'))`、`reviewed_by / reviewed_at / review_reason`，并加 `(owner_scope_id, review_state)` 索引。接口 `POST /api/asset-relations/{id}/review`，body `{ "decision": "confirm | reject", "reason": "…" }`（reject 必填 reason，≤500 字符）；`perm.Operate` + 关系任一端点所属企业可见且可写（两端都不可见则 404）；写 `asset_scope_audit`（action=`asset_relation_review`）；`rejected` 默认不在资产详情的关联里出现，可勾选“显示已否定”。
- **按关系筛选**：三域列表支持 `relation_kind=`（白名单枚举，来自现有 `asset_relations.relation_kind`）与 `has_relation=true`，侧栏增加“关联”分组。
- **最小可见性**：跨企业关系仍只向能看到两端之一的用户展示；不可见端点保持占位，不泄漏名称。若现有 B3 行为不同，以更严格的一方为准修正。

**验收**：关系显示证据；确认 / 否定生效且审计可查；已否定默认隐藏；按 `relation_kind` 筛选正确；跨企业不泄漏不可见端点。

### 3.3 企业级快照与跨域导出

**现状**：只有外网资产导出；内网 / 云导出在 1.3 补齐；没有企业级三域快照与跨域导出。

**设计**

- **快照**：迁移 `0141_company_asset_snapshots.sql`：`id / company_id / created_by / created_at / note / summary_json`（三域计数、外网评级分布、关系统计、覆盖度、缺失 Top）；`POST /api/companies/{id}/asset-snapshots`（`perm.Operate`，body `{note}`）、`GET /api/companies/{id}/asset-snapshots`（`perm.View`）、`GET /api/companies/{id}/asset-snapshots/{sid}`；两次快照可在界面并排对比（字段级差异用颜色 + 箭头，不只靠颜色）。
- **跨域导出**：`GET /api/companies/{id}/assets/export?format=xlsx|csv`，复用 1.3 导出管线：`xlsx` 按域分 sheet，`csv` 打包为 zip 或单文件带 `plane` 列（实现择一并写进文档）；同样有行数上限、脱敏、权限校验。
- **不做**：不新增报告模板；后续如接报告中心，只消费快照数据。

**验收**：快照数字与页面一致；可对比两次快照；导出含三域且遵循权限与脱敏。

### 3.4 Agent 查询口径与企业页统一

**现状**：Agent 外网走 `list_assets` / `get_asset_context`（`agent/tools_insert.go`），内网 / 云走 `get_asset_plane_overview` / `get_asset_plane_item`（`agent/asset_plane_tools.go`，按任务已批准企业 scope）；两套读取路径，新增排序 / 筛选语义容易不一致。

**设计**

- 抽出一层只读查询规范化（service 包内共用函数）：owner scope 解析、`sort / order` 白名单、`priority_band / freshness / tag / relation_kind` 校验、`freshness` 计算、行级脱敏；HTTP handler 与 agent 工具都调用它，不复制 SQL 片段。
- `list_assets` 增加可选参数 `plane`（external 默认 / intranet / cloud）、`sort`（与 HTTP 同一白名单）、`priority_band`、`freshness`、`tag`；返回结构与资产页列表同字段命名。
- **不扩权**：agent 工具仍然只读“任务已批准企业 scope”，资产页可见不等于任务可见；scope 解析保持 `TaskApprovedCompanyIDs` 与 `resolveTaskAssetPlaneScope` 的现有约束。
- 不新增第二套 DSL；不改变现有工具名称与默认行为（新增参数全部可选）。

**验收**：同一 `(plane, sort, filter)` 在页面与 agent 工具（同 scope 下）返回一致集合与顺序；越权 scope 仍被拒绝。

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
| `0135_asset_ref_tags.sql` | `asset_refs.tags TEXT[]` + GIN | 1.3 |
| `0136_asset_saved_views.sql` | `asset_saved_views` | 1.4 |
| `0137_asset_ref_archive.sql` | `asset_refs.archived_at / archived_by / archive_reason` | 2.3 |
| `0138_asset_ref_merge.sql` | `asset_refs.merged_into_ref_id / merged_at / merged_by` | 2.1 |
| `0139_asset_field_provenance.sql` | `asset_field_history`（若既有模型不足才建） | 2.2 |
| `0140_asset_relation_review.sql` | `asset_relations.review_state / reviewed_by / reviewed_at / review_reason` | 3.2 |
| `0141_company_asset_snapshots.sql` | `company_asset_snapshots` | 3.3 |
| （按 `EXPLAIN` 结果决定） | 内网 / 云结构化筛选索引 | 1.4 |

## 7. 权限与安全边界

- 读接口一律 `perm.View` + 资源当前所属企业可见性校验；不可见返回 404，不返回存在性信息。
- 写接口一律 `perm.Operate` + 具体企业作用域；`unassigned` 不可写；跨企业合并 / 归属 / 审核全部拒绝。
- 导出与字段来源响应沿用现有脱敏（`RedactJSONValue` / `redactAssetPlaneDetail`），不包含截图、凭证、原始 artifact。
- 保存视图的 `query_json` 只接受白名单键；共享视图只对同企业可见；视图名称与原因文本按纯文本渲染并转义。
- 归档不是删除；本轮不提供任何批量物理删除；合并必须单条、有原因、有审计。
- 新增查询参数只接受白名单值；SQL 片段来自常量映射，绝不拼接用户输入。

## 8. 测试与验证计划

### 8.1 Go / PG（在 Kali 执行）

- 把改动文件 `scp` 到 `~/Suncrow-verify/`，执行 `gofmt`、`go build ./db ./server ./cmd/...`；PG 全量测试用 `~/kali-pg-test2.sh ~/Suncrow-verify ./...`。
- 新增单测覆盖：`sort=priority` 与 `priority_band` 的白名单 / NULL 语义 / 稳定次序；共享排序规范化三域一致；标签规范化与批量部分失败；保存视图 `query_json` 白名单；归档过滤；合并预演不写库 / 合并事务回滚；`freshness` 边界；关系审核审计；导出截断。
- 为 1.4 的索引与深分页保留 `EXPLAIN (ANALYZE, BUFFERS)` 记录（测试企业数据，至少 1 万条外网 / 1 千条内网）。

### 8.2 Web

- `npx tsc --noEmit`、`npx biome check <changed files>`、`$env:NEXT_EXPORT="1"; npx next build`。
- `assets-page.reducer.test.mjs`（`--import ./scripts/register-alias.mjs`）回归；`npm run test:i18n` 确认五套词典 key 对齐。

### 8.3 手工验收（测试企业，如 ExampleCorp）

- M1：外网按 `priority` 排序、按评级筛选；企业页看到 Top 资产并跳转到详情；无评分企业空态。
- M2：内网 / 云排序、导出、多选批量归属与标签；`unassigned` 只读；保存视图与列配置；深分页保护。
- M3：触发或构造一条疑似重复候选 → 预演 → 合并 → 查审计与引用；查看字段来源时间线；未归属批量归属 / 建议归属 / 归档恢复；新鲜度筛选。
- M4：企业页分析与快照对比；关系确认 / 否定；agent `list_assets` 与页面同 scope 结果一致。
- 验收产生的测试数据在结束后清理干净。

## 9. 验收清单

- [ ] 1.1 外网 `sort=priority`、`priority_band` 过滤、URL 持久化、单测
- [ ] 1.2 企业页「重点资产」与「风险构成」，跳转详情，空态
- [ ] 1.3 三域排序键统一、内网 / 云导出、多选批量归属与标签、外网批量接口、标签筛选
- [ ] 1.4 保存视图、列配置、结构化筛选（真实列）、深分页保护、`EXPLAIN` 留档
- [ ] 2.1 疑似重复候选、合并预演、单条可审计合并、`merged_into` 跳转
- [ ] 2.2 字段级来源接口与详情来源时间线
- [ ] 2.3 批量归属、建议归属、归档 / 恢复
- [ ] 2.4 `freshness` 字段、筛选、排序、阈值统一
- [ ] 3.1 企业资产分析接口与三张卡片
- [ ] 3.2 关系证据、确认 / 否定、按关系筛选
- [ ] 3.3 企业快照与对比、跨域导出
- [ ] 3.4 Agent 与页面共用查询规范化，scope 不扩权
- [ ] 五套 i18n 词典同步；Go / PG / Web 验证通过

## 10. 风险、非目标与回滚

- **优先级语义风险**：`priority_score` 可为 `NULL`，未评分与 `insufficient_data` 必须区分；`stale` 分排在新鲜分之后；内网 / 云没有评分，界面不得暗示有。
- **性能风险**：`sort=priority` 的 LATERAL 在极大数据量下可能变慢；先以索引 + `EXPLAIN` 验证，不达标时再评估写时汇总列（非本轮）。`attrs_json` 为计算值，本轮不对其建索引。
- **批量风险**：部分成功必须如实展示；任何批量写都要有上限与逐条结果。
- **合并风险**：合并涉及全部以 `asset_ref_id` 为外键的表，实施前必须完整枚举并用测试覆盖；跨企业 / 跨 plane 一律拒绝；源 ref 只标记不物理删除。
- **归档风险**：归档只影响默认可见性，不删除数据；恢复必须能回到原归属。
- **回滚**：所有迁移均为追加列 / 表 / 索引，回滚只需下线对应 UI 与路由，列可保留；无破坏性数据变更。
- **非目标**：不重做既有 DSL / 截图 / 补全链路；不做自动合并、自动归属、自动归档、自动物理删除；不新增扫描能力；不新增报告模板；不修改 `0109` ～ `0133` 已应用迁移；不自行打 tag 或发布 Release。

## 11. 实施记录（留空，实施时填写）

| 日期 | 里程碑 | 提交 | 说明 |
| --- | --- | --- | --- |
