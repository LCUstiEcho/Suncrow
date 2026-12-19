# 资产页深化落地方案：外网优先，内网、云依次

> 状态：已实施（Phase A / B / C 代码落地并通过验证）。
> 日期：2026-12-19。基线：`main` / `f61372c5`。
> 关联文档：[`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md)、[`asset-ingest-pipeline-design.zh-CN.md`](asset-ingest-pipeline-design.zh-CN.md)、[`scan-plane-roadmap.zh-CN.md`](scan-plane-roadmap.zh-CN.md)。
>
> 本文是 v0.1.1 资产页“下一轮迭代”的实施方案：先补齐外网的四个真实缺口，再把同一套能力按内网、云的顺序对齐。文中引用的现有实现以基线提交为准。

## 0. 结论速览

- 实施顺序固定为 **外网（Phase A）→ 内网（Phase B）→ 云（Phase C）**。上一个 Phase 通过验收后再进入下一个，不做三域平行开工。
- 外网的“优化完美”不是重做已有能力，而是补齐四处真实缺口：**列表排序**、**详情关联（发现 / 任务 / 关系）**、**导入与治理中心**、**一致的交互细节**；现有 DSL、资产族、导出、截图、补全、GeoIP、来源全部保留并可回归。
- 治理中心是三个资源域共用的能力，但随 Phase A 首发并在外网上先行验收。
- 内网第一优先是修复 **Web 截图证据在控制面被丢弃** 的断链，再把检索 / 排序 / 详情关联对齐外网。
- 云第一优先是修复 **`unassigned` 数据源前后端判定不一致**，再复验同一套检索 / 排序 / 关联能力。
- 不新增第二套查询 DSL；不修改已应用的迁移（`0130`、`0131` 等）；不新增“冲突”伪状态；不放宽通用 artifact 下载权限；不自行发版。

| Phase | 编号 | 内容 | 优先级 |
| --- | --- | --- | --- |
| A 外网 | A1 | 资产列表排序（`sort`/`order`） | P0 |
| A 外网 | A2 | 外网资产详情「关联」页签（发现 / 任务 / 关系） | P0 |
| A 外网 | A3 | 导入与治理中心（候选、批次、人工修正、reason 审计、批量 resolve） | P0 |
| A 外网 | A4 | 外网一致性与交互细节打磨 | P0 |
| B 内网 | B1 | Web 截图证据闭环（迁移 `0132` + 受限下载路由 + UI） | P1 |
| B 内网 | B2 | 内网检索、排序与分面补齐 | P1 |
| B 内网 | B3 | 内网详情关联与关系跳转 | P1 |
| B 内网 | B4 | 企业页跨资源域关系总览 | P1 |
| C 云 | C1 | 修复云 `unassigned` 数据源前后端不一致 | P2 |
| C 云 | C2 | 云检索 / 排序 / 详情关联对齐与复验 | P2 |

## 1. 现状核对（review 结论）

### 1.1 外网已具备

- 总览、资产族、六类资产（`root_domain`、`ip`、`subdomain`、`app`、`service`、`endpoint`）的列表与详情。
- DSL 搜索（`web/src/components/asset-dsl-search.tsx` + `db/asset_dsl.go`）、侧栏分面筛选、CSV/JSON/XLSX 导出。
- 详情 Sheet 的 Overview / HTTP & TLS / Collection / Access / History / Family 页签；截图（`ArtifactImage`）、补全状态、采集详情、GeoIP、企业归属、标签。
- 关系展示仅限 `Collection` 页签里的采集关系（`asset_relationships`），不是资产域统一关系表 `asset_relations`。

### 1.2 外网缺口

1. **没有排序。** `parseAssetListQuery`（`server/assets.go:356`）只解析 `type/quality/dsl/task_id/company_id/unassigned`；`api.searchAssets(dsl, type, limit, offset, companyId, unassigned)` 没有排序参数；各 `Query*` / `QueryDSL*` 固定 `ORDER BY last_seen DESC, id DESC`。
2. **详情没有关联发现 / 关联任务 / 统一关系。** 详情只从 `assets.task_ids` 展示旧版任务 ID（`web/src/app/(main)/function/assets/page.tsx:3368`），没有 `finding_asset_refs`、`task_asset_refs` 的引用视图，也没有 `asset_relations` 的跨域关系。
3. **治理能力只有 API，没有界面。** `asset_candidates`、`asset_ingest_batches/items`、`corrections` 已有后端，但资产页没有任何入口；候选列表没有企业名，前端需要按 `owner_scope_id` 映射。
4. **resolve 的 `reason` 被丢弃。** `server/asset_ingest_api.go:499-509` 解析 `reason`，但调用 `svc.ResolveCandidate(...)` 时没有传入；`db/asset_ingest_admin.go:349` 的签名也没有该参数，审计里没有原因。

### 1.3 内网缺口

1. **截图证据断链。** 扫描节点在 httpx 阶段已上传截图并把 `ScreenshotArtifactID` 写进观测（`cmd/suncrow-scan-node/main.go:898`、`:2536`）；控制面 `db/scan_results.go:321` 调 `applyIntranetScanObservationTx(tx, *intranetCtx, jobNetworkScopeID, payload.Asset, obs)` 时没有传截图 ID，`db/intranet_scan_ingest.go` 的内网 upsert 分支不保存截图。外网分支则会写入 `assets.screenshot_artifact_id`（`db/scan_results.go:353-369`）。
2. **检索只覆盖五列。** `db/asset_planes.go:1130` 的 `buildItemFilterSQL` 只对 `name/secondary/scope/domain/summary` 做 `ILIKE`，不含 `subtype` 和 `attrs`。
3. **没有排序参数。** `AssetPlaneFilter`（`db/asset_planes.go:135`）没有 `Sort/Order`，`ListItems` 的 `ORDER BY` 由 `buildItemFilterSQL` 固定返回。
4. **详情没有关联发现 / 任务**（`AssetPlaneDetail` 仅 `item/fields/structured/observations/relations`，`db/asset_planes.go:198`）；关系是静态文本，无法跳转。
5. **关系跳转逻辑不完整。** `asset-plane-panel.tsx:2052` 把非 `cloud` 的 `other_plane` 一律按 `intranet` 显示；同域关系也不能切到对方详情。

### 1.4 云缺口

- 数据源管理前端 `asset-plane-sources-manager.tsx:288` 的 `canManage` 允许 `cloud` 的 `unassigned` 进入可编辑状态；后端 `db/asset_plane_sources.go:660-670` 的 `SaveSource` 对 cloud 强制要求真实 `company` 作用域，返回 `ErrCloudCompanyRequired`。用户会看到可以点、点了报错的界面。
- 云的检索 / 排序 / 详情关联与内网共用同一套实现，缺口相同。

### 1.5 通用约束（review 已确认）

- `asset_candidates.state` 只有 `pending / promoted / merged / rejected / superseded`，**没有独立的 `conflict` 状态或 reason 列**；候选原因编码在 `candidate_key`（如 `candidate:missing_host_location:<hash>`）和批次条目 `warnings` 里。
- 后端没有批量 resolve 接口；批量必须逐条独立提交并如实返回部分失败，不能伪装成整体事务。
- `CorrectItem`（`db/asset_ingest_admin.go:696`）已通过 `assetplane.NormalizeAndValidateItem` 做字段白名单校验，审计 action 为 `manual_correction`，`detail` 里已有 `reason`。
- `GET /api/scan/artifacts/{id}/download` 要求 `perm.Operate`（`server/server.go:1110`）且不校验资源归属，不能直接给资产页 Viewer 用。

## 2. 设计原则与硬约束

1. **追加式迁移。** 新迁移从 `0132` 开始编号；已应用的迁移文件（含 `0130`、`0131`）一律不改。新增列必须带默认值或可空，新增索引用 `IF NOT EXISTS`，不写破坏性回填。
2. **权限沿用既有分层。** 读接口 `perm.View`，人工决议 / 修正 / 数据源写操作 `perm.Operate`；企业作用域沿用 `ownerScopeForRequest` / `concreteIngestScope` 等现有入口，不另起一套授权逻辑。
3. **单写入口。** 候选决议、修正仍走 `AssetIngestService`；不新增绕过它直接写 `asset_refs` / `intranet_*` / `cloud_*` 的路径。
4. **审计可追溯。** 决议与修正的 `reason`、操作者、时间必须落 `asset_scope_audit`（必要时同步落在业务行上便于列表展示）。
5. **不伪造数据。** 统计数字只来自真实 API；没有 conflict 状态就不做“冲突队列”；批量操作按条返回成败；空的就不显示假占位。
6. **前端文案国际化。** 新增文案进入 web 现有语言词典，沿用 `planeText` / `t` 的用法；状态同时用文字和颜色表达。
7. **稳定错误码。** 新的 4xx 使用固定错误码文案（如 `invalid_sort`、`reason_required`、`batch_merge_unsupported`），不把内部错误直接抛给用户。
8. **性能可控。** 新增的 `attrs_json ILIKE` 等模糊匹配必须限制查询长度并转义 LIKE 通配符；排序只用白名单常量 SQL，绝不拼接输入。

## 3. Phase A：外网（P0）

### A1 资产列表排序

**目标**：外网列表支持按时间维度排序，交互和后续内网/云共用。

**接口契约（扩展 `GET /api/assets`）**

- 新增 `sort`、`order` 查询参数。
- `sort` 白名单：`last_seen`（默认）、`created_at`、`updated_at`；`order` 取 `asc` / `desc`（默认 `desc`）。
- 非白名单值返回 `400`（`invalid_sort` / `invalid_order`），不静默回退。
- 所有分支（`quality`、`dsl`、`unassigned`、`company`、`task`、`type`）都必须应用同一排序；统一追加同向 `id` 作为稳定次序，避免翻页漂移。
- 排序只影响结果顺序，不影响 `count` / `total`。

**实现要点**

- `server/assets.go`：`assetListQuery` 增加 `sort`、`order` 字段并在 `parseAssetListQuery` 校验；`queryAssetList` 把排序传入 db。
- `db/assets.go` 与 `db/asset_dsl.go`：用包内白名单 map 把 `sort` 映射为 `ORDER BY` 片段；为现有 `Query*` / `QueryDSL*` 增加排序参数（保留默认重载或默认值，避免大面积改调用点）。
- 前端 `web/src/lib/api.ts` 的 `searchAssets` 增加可选排序参数；`assets/page.tsx` 用 `useQueryState` 把 `sort`、`order` 写进 URL，切换排序时 `setPage(0)`。
- 新增共享组件 `AssetSortSelect`（放 `_components` 下），三域复用，选项：最近发现（`last_seen desc`）、最新入库（`created_at desc`）、最近更新（`updated_at desc`）。

**验收**

- 三个排序在三类入口（无 DSL / DSL / 资产族）下结果正确且顺序稳定；非法参数返回 400。
- Go 单测覆盖白名单映射与非法值；前端 `tsc` / `biome` / `next build` 通过。

### A2 外网资产详情「关联」页签

**目标**：在外网资产详情里能看到"这个资产被哪些发现引用、被哪些任务引用、有哪些跨域关系"，并且可以点进去。

**新增接口**

`GET /api/assets/{id}/links`，`perm.View`，可见性校验与 `GET /api/assets/{id}` 相同（资产不存在或不可见均返回 404）。

```json
{
  "findings": [
    {
      "id": 12,
      "name": "…",
      "vuln_class": "…",
      "severity": "high",
      "status": "open",
      "verification_status": "verified",
      "created_at": "2026-12-19T00:00:00Z"
    }
  ],
  "tasks": [{ "id": 3, "name": "…", "status": "done", "role": "target" }],
  "relations": [
    {
      "relation_kind": "…",
      "direction": "directed",
      "state": "observed",
      "other_ref_id": 77,
      "other_plane": "intranet",
      "other_kind": "host",
      "other_name": "…",
      "other_local_id": 9,
      "last_seen": "2026-12-19T00:00:00Z"
    }
  ],
  "counts": { "findings": 1, "tasks": 1, "relations": 1 }
}
```

**数据装配**

- 外网资产先按 `(plane='external', local_id=asset.id)` 查 `asset_refs` 得到 `ref_id`；没有对应引用时返回三个空数组（不报错）。
- `findings`：`finding_asset_refs` 关联 `findings`，按 `created_at DESC` 取前 50 条，`counts.findings` 给总数。
- `tasks`：`task_asset_refs` 关联 `tasks`（含 `role`），并合并旧版 `assets.task_ids` 去重；`counts.tasks` 给去重后总数。
- `relations`：`asset_relations` 中 `from_ref_id=$1 OR to_ref_id=$1`，按 `last_seen DESC` 取前 50 条；`other_local_id` 来自 `asset_refs.local_id`，用于跳转。
- 结构体与内网/云复用同一份定义（见 B3），后端提供共享查询函数，例如 `AssetLinksForRef(refID)`。

**前端**

- `AssetDetailSheet` 增加 `Related` 页签（Overview 之后），三个分组：关联发现、关联任务、关系；每组有独立空态；页签标签显示总数。
- 跳转：发现 → `/function/findings/detail?id=<id>`；任务 → `/function/tasks/detail?id=<id>`；关系见 B3 的统一跳转规则。
- 为支撑跨页跳转，资产页支持 `ref` URL 参数（外网为 asset id，内网/云为 ref id），打开页面时自动展开对应详情，关闭时清理参数。

**验收**

- 有/无关联两种资产都能正常打开页签；关联发现和任务能跳转；不可见资产返回 404 不泄露存在性。

### A3 导入与治理中心（三域共用，外网首发）

**目标**：把已有的导入批次、待确认候选、人工修正能力做成可操作、可审计的界面，并补齐 reason 审计缺口。

#### A3.1 候选口径与 resolve 审计

- 状态机保持五个状态不变；界面名称为 **“待确认候选”**，不使用“冲突队列”措辞，不提供伪造的冲突统计。
- 候选原因来自 `candidate_key` 前缀 + `evidence` / `payload`：已知前缀映射为可读原因（如 `candidate:missing_host_location:` → “缺少主机归属 / 网络位置”），未知前缀原样显示。
- 迁移 `0133_asset_candidate_resolution.sql`：

```sql
ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolution_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_asset_candidates_pending
    ON asset_candidates(owner_scope_id, plane, updated_at DESC)
    WHERE state = 'pending';
```

- 历史已处理行保持 `resolution_reason = ''`、`resolved_at = NULL`，不做假回填。
- `AssetCandidate` JSON 增加 `resolution_reason`、`resolved_by`、`resolved_at`；`ListCandidates` 的查询列同步。
- `ResolveCandidate` 签名增加 `reason string`（`db/asset_ingest_admin.go:349`），handler 把已解析的 `req.Reason` 传入（`server/asset_ingest_api.go:509`）。
- 校验与语义：`reason` 去空白后最长 500 字符（超限 400 `reason_too_long`）；`reject` 在 API 层要求非空（400 `reason_required`），`promote` / `merge` 可选；审计 `detail` 增加 `reason`，action 名保持 `candidate_promote` / `candidate_merge` / `candidate_reject`。
- 成功决议时写入 `resolution_reason`、`resolved_by`、`resolved_at`；幂等重放沿用现有“同动作重复调用返回原结果”的语义，不改写首次记录的原因。

#### A3.2 批量 resolve

- 新增 `POST /api/asset-planes/{plane}/candidates/resolve-batch`，`perm.Operate`，要求具体企业作用域（与单条 resolve 相同）。
- 请求：`{ "action": "reject" | "promote", "ids": [1, 2], "reason": "…" }`；`ids` 去重后 1..100 个，空数组返回 400；`action=merge` 返回 400 `batch_merge_unsupported`（合并需要逐条目标资产，只走单条接口）。
- 语义：逐条各自开启事务调用 `ResolveCandidate`，整体不是事务；单条失败不影响其它条目，每条都写审计（含 reason）。
- 响应 `200`：`{ "results": [{ "id": 1, "ok": true, "state": "rejected" }, { "id": 2, "ok": false, "error_code": "candidate_not_pending", "error": "…" }], "succeeded": 1, "failed": 1 }`。
- 权限、企业作用域、候选不存在等错误只对对应条目返回，不泄露其它企业的候选是否存在。

#### A3.3 人工修正

- 复用 `POST /api/asset-planes/{plane}/items/{refId}/corrections`（`CorrectItem`）。
- 界面不提供任意 JSON 编辑：按当前 `kind` 渲染可修正字段（来自现有字段定义 / 服务端白名单），原因必填，提交后刷新详情与列表。
- 服务端继续以 `NormalizeAndValidateItem` 白名单为准；客户端字段列表不是安全边界。
- 仅 `Operate` 角色显示“人工修正”入口。

#### A3.4 治理中心界面

- 入口：资产页顶部（plane 切换旁）新增 **“导入与治理”** 按钮，打开全宽 Sheet，两个页签：
  - **待确认候选**：默认 `state=pending`，可按 `kind`、`source_kind` 过滤；展示资产类型、名称/摘要、置信度、来源、时间、可读原因；操作：提升为资产（promote）、合并到已有资产（merge，选择/输入 `target_ref_id`）、拒绝（reject，必填原因）、多选批量拒绝/提升（展示 succeeded/failed 汇总与失败原因）。企业名用现有 companies 列表按 `owner_scope_id` 映射。`ownerScope=unassigned` 时只读并提示“选择具体企业后管理”。
  - **导入批次**：`GET /api/asset-planes/{plane}/ingest/batches`（支持 `status`、`source_kind` 过滤），展开后调 `GET .../batches/{id}/items` 展示 `outcome`、`kind`、`warnings`、`asset_ref_id`、`candidate_id`、时间；失败批次显示 `error`。只读。
- 组件独立成 `asset-governance-sheet.tsx`，后续内网/云直接复用，不复制逻辑。
- 候选列表、批次的空态、加载态、错误态沿用现有组件；所有计数来自 API。

**验收**

- 拒绝必须填写原因并可在 `asset_scope_audit.detail.reason` 查到；promote / merge 审计含原因。
- 批量拒绝 2 条（其中 1 条已处理）返回 1 成功 1 失败，不整体回滚。
- 非 `Operate` 角色看不到写操作；`unassigned` 下无法调用写接口。
- 外网先行验收；内网/云复用同一组件并随各自 Phase 验收。

### A4 外网一致性与交互细节打磨

- 资产页三个资源域的表格基础样式保持一致：固定表头、表内滚动、稳定列宽、分页信息、行悬浮、空态图标对齐等，复用共享组件而不是各写一套。
- 排序控件、治理入口、页签样式在三域使用同一组件与同一空白/间距规范。
- 新页签与新按钮全部进语言词典；图标使用现有图标库。
- 既有外网能力（DSL、资产族、导出、截图、补全、GeoIP、来源、企业筛选）仅做回归测试，不改变契约与默认行为。

## 4. Phase B：内网（P1）

### B1 Web 截图证据闭环

**根因**（已核对）：节点侧已具备，控制面在 `applyObservationTx` → `applyIntranetScanObservationTx` 之间丢失 `payload.ScreenshotArtifactID`，内网应用 upsert 不保存截图。

**迁移 `0132_intranet_app_screenshots.sql`**

```sql
ALTER TABLE intranet_apps
    ADD COLUMN IF NOT EXISTS screenshot_artifact_id BIGINT
    REFERENCES scan_artifacts(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_intranet_apps_screenshot
    ON intranet_apps(screenshot_artifact_id)
    WHERE screenshot_artifact_id IS NOT NULL;
```

**写入链路**

- `applyObservationTx`（`db/scan_results.go:321`）把 `payload.ScreenshotArtifactID` 传入 `applyIntranetScanObservationTx`（新增参数）。
- 仅 `intranet_apps` 保存截图；主机 / 服务 / 接口忽略该字段。
- 写入前在同一事务内校验 artifact：存在、`kind='screenshot'`、`job_id = ctx.jobID`、`run_id = ctx.runID`。不满足则丢弃并在观测证据里记录跳过原因（如 `screenshot_skipped=artifact_not_in_run`），不让整条观测失败，也绝不写入跨任务 artifact。
- 更新语义：新观测没有有效截图时保留已有 `screenshot_artifact_id`（`COALESCE(new, old)`），用空值覆盖旧截图的路径不允许出现。

**读取与下载**

- `AssetPlaneItem` 增加可选 `screenshot_artifact_id`（仅内网 app 且非空时返回）；`ListItems` / 详情查询补该列。
- 新增受限路由 `GET /api/asset-planes/{plane}/items/{refId}/screenshot`，`perm.View`：
  - 校验 `refId` 在请求的 owner scope / 可见范围内可读（复用条目详情的可见性判定）；
  - 仅 `plane=intranet` 且条目为 `app` 且 `screenshot_artifact_id` 非空时返回文件，否则 404；
  - 复用 `confineScanArtifactPath` 与现有下载头；支持与 `/api/scan/artifacts/{id}/download` 相同的 `thumb=1`、`inline=1` 语义；
  - **不修改** `/api/scan/artifacts/{id}/download` 的 `Operate` 要求。

**前端**

- `ArtifactImage` 增加可选 `src`（或 URL 构造器）以指向受限路由；现有外网调用保持默认行为不变。
- 内网 `app` 类型列表增加缩略图列（`thumbnail` + `deferLoad`），详情显示可放大截图；其余类型不显示空占位。

**验收**

- 新跑一次内网作业：观测里带 `ScreenshotArtifactID` 的应用在资产页可见缩略图，放大正常。
- 跨任务伪造 artifact id 被拒绝且无数据写入；`View` 角色能看截图但不能下载任意 artifact；`Operate` 角色原有下载不受影响。

### B2 内网检索、排序与分面

- **检索扩展**：`buildItemFilterSQL`（`db/asset_planes.go:1130`）的 `ILIKE` 增加 `q.subtype` 与 `q.attrs_json`；输入先 trim 并限制长度（建议 200 字符），转义 `%`、`_`、`\`；列表与 count 共用同一谓词。
- **排序**：`AssetPlaneFilter` 增加 `Sort`、`Order`；`buildItemFilterSQL` 用白名单返回 `ORDER BY`：
  - `last_seen`（默认，desc）、`name`（asc/desc）、`missing`（待补全优先：`q.has_missing DESC, q.last_seen DESC`）；
  - 统一追加 `q.ref_id DESC` 作为稳定次序；非法值 400 `invalid_sort`。
- **服务端**：列表 handler 解析 `sort` / `order` 传入过滤器；`Facets` 保持不变（现有 `facet_a`/`facet_b` 已按类型映射，不重做）。
- **前端**：复用 `AssetSortSelect`，与 A1 同样的 URL 持久化方式；搜索框占位文案保持现有内网文案。
- **导出**：本机/本轮不做内网导出，列为后续可选增强。

**验收**

- 用 `attrs` 内的字段（如应用的 `tech_stack`、`url`）搜索能命中；排序、分页在 2 页以上数据下不重复不遗漏。

### B3 内网详情关联与关系跳转

- 新增 `GET /api/asset-planes/{plane}/items/{refId}/links`，`perm.View`，响应结构与 A2 完全一致，复用同一查询函数。
- 详情面板增加“关联”信息：关联发现、关联任务、关系；默认折叠在详情底部或独立页签，样式与外网一致。
- 关系跳转统一规则（三域共用）：
  - `other_plane == 当前 plane`：直接切换到 `other_ref_id` 的详情；
  - `other_plane == external`：跳转资产页 `?plane=external&ref=<other_local_id>`（`other_local_id` = 该关系端点的 `asset_refs.local_id`，外网即 asset id）；
  - `other_plane == intranet | cloud`：跳转 `?plane=<other_plane>&ref=<other_ref_id>`；
  - 目标不存在 / 已删除 / 不在可见范围时给出明确提示，不跳空页。
- 修复 `asset-plane-panel.tsx:2052` 的 `other_plane === "cloud" ? "cloud" : "intranet"` 折叠逻辑，标签与跳转都使用真实的 `other_plane`。
- 关系名称：已知 `relation_kind` 提供本地化名称（如 `member_of`、`synced_from`、`candidate_synced_from`、`corresponds_to`、`trusts`、`federates_with`、`domain_config`），未知 kind 原样显示；`state`（`observed`/`inferred`/`candidate`）用文字徽标标注，不把候选推断画成已确认关系。

**验收**

- 内网主机 ↔ 云设备（`corresponds_to`）、AD 组 `member_of`、AD ↔ Entra `synced_from` 关系都能从任一端打开并跳到另一端详情。

### B4 企业页跨资源域关系总览

- `AssetPlaneOverview`（`db/asset_planes.go:101`）增加 `relation_stats`：`[{ "relation_kind": "…", "state": "observed", "count": 12 }]`，按 `asset_relations.owner_scope_id = 当前企业作用域` 的 `relation_kind, state` 分组；为 `nil` 或空时不渲染。
- `GET /api/asset-planes/{plane}/overview` 带出该字段（企业作用域下三域返回同一份企业级汇总）。
- 企业详情页（`web/src/app/(main)/function/companies/detail/page.tsx`）新增“跨资源域关系”卡片：按 `relation_kind` 分组展示数量与状态徽标；空态说明“尚未采集到跨资源域关系”。卡片可复用现有 `CapabilitiesCard` / `SummaryLinkCard` 的视觉规范。
- 关系 type 不硬编码白名单：对未知 kind 直接显示原值，新增 kind 不需要改前端。

**验收**

- 写入一条 `member_of` 与一条 `synced_from` 后，企业页分别显示对应数量与状态；`inferred` / `candidate` 与 `observed` 分开计数。

## 5. Phase C：云（P2）

### C1 修复 `unassigned` 数据源前后端不一致

- `asset-plane-sources-manager.tsx:288` 的 `canManage` 改为：`intranet` 与 `cloud` 都要求 `ownerScope.startsWith("company:")`；`unassigned`（以及其它只读作用域）统一只读。
- `unassigned` 下隐藏/禁用新建、编辑、启用、测试、同步、删除按钮，展示“请选择具体企业后管理数据源”的提示（i18n）。
- 后端 `SaveSource` / `SetSourceEnabled` / `TestSource` / `SyncSource` 已有的企业作用域校验保持不动，只补前端一致性。
- 复核其它内网/云写入口（网段、归属调整、导入）在 `unassigned` 下的表现，确保不会出现“能点但 4xx”的入口。

**验收**

- `unassigned` 进入云/内网数据源页：无任何可写按钮，提示明确；选择具体企业后恢复全部操作；直接调用 API 仍被后端拒绝。

### C2 云检索、排序与详情关联对齐复验

- 云复用 B2 的检索扩展、排序白名单与 B3 的关联接口 / 面板；本阶段只做适配与复验，不写第二套实现。
- 复验 `attrs` 搜索能命中云对象关键字段（如应用 `app_id`、租户域名、设备信息）；关系跳转覆盖云 ↔ 内网（`synced_from` / `corresponds_to`）与云内 `member_of`。
- 企业页跨资源域关系卡片（B4）在包含云数据的企业上数字正确。

**验收**

- 云类型列表、详情、关联、排序、分页全部通过；无云专属分支的重复代码。

## 6. 迁移与兼容清单

| 迁移 | 阶段 | 内容 | 兼容性 |
| --- | --- | --- | --- |
| `0132_intranet_app_screenshots.sql` | B1 | `intranet_apps.screenshot_artifact_id` + 部分索引 | 新增可空列，历史行为 NULL；不改变已有查询 |
| `0133_asset_candidate_resolution.sql` | A3 | `asset_candidates.resolution_reason / resolved_by / resolved_at` + pending 部分索引 | 新增列带默认值；历史行不回填 |

- 迁移编号固定，不得插队或改号；如实施中需要额外结构，再顺延 `0134` 起。
- 不修改 `db/schema.sql` 中与已应用迁移重复的基线定义；以迁移文件为准。
- 服务端结构体新增字段一律 `omitempty` 或带默认值，保证旧前端/旧调用方不受影响。

## 7. API 契约汇总

| 方法 | 路径 | 权限 | 变更 | 阶段 |
| --- | --- | --- | --- | --- |
| GET | `/api/assets?sort=&order=` | View | 扩展排序参数 | A1 |
| GET | `/api/assets/{id}/links` | View | 新增 | A2 |
| GET | `/api/asset-planes/{plane}/items?sort=&order=` | View | 扩展排序参数 | B2 |
| GET | `/api/asset-planes/{plane}/items/{refId}/links` | View | 新增 | B3 |
| GET | `/api/asset-planes/{plane}/items/{refId}/screenshot` | View | 新增（受限截图） | B1 |
| POST | `/api/asset-planes/{plane}/candidates/{id}/resolve` | Operate | 扩展 `reason` 审计（reject 必填） | A3 |
| POST | `/api/asset-planes/{plane}/candidates/resolve-batch` | Operate | 新增（逐条独立事务） | A3 |
| POST | `/api/asset-planes/{plane}/items/{refId}/corrections` | Operate | 复用，仅补前端表单 | A3 |
| GET | `/api/asset-planes/{plane}/overview` | View | 增加 `relation_stats` | B4 |

## 8. 权限与安全边界

- 资产读接口（含新增的 `links`、受限截图）必须先确认资产对当前用户所在企业可见；不可见一律 404，不返回 403 以外的存在性信息。
- 写操作（resolve、批量 resolve、corrections、数据源管理）要求 `Operate` + 具体企业作用域；`unassigned` 不能写。
- 截图只通过按条目作用域限定的路由读取；通用 artifact 下载权限不放宽；artifact 必须属于同一 `job_id` + `run_id`。
- `reason` 作为纯文本存储并在审计里出参，前端渲染转义；长度受限，不允许控制字符。
- 人工修正字段以服务端白名单为准；前端不发送任意 JSON key。
- 新增查询参数只接受白名单值；SQL 片段来自常量映射。

## 9. 测试与验证计划

### 9.1 Go（在 Kali 临时目录执行）

- `db`：候选 resolve 的 reason 持久化与审计写入、reject 缺 reason、批量 resolve 部分失败、幂等重放不改写原因；排序白名单 SQL；内网 app 截图写入与跨任务 artifact 拒绝；内网搜索对 `attrs` 命中；links 查询（发现 / 任务 / 关系）。
- `server`：新路由的权限 / 作用域 / 参数校验单测；排序非法值 400；批量 resolve 响应结构；受限截图 404/200。
- 命令：`gofmt`、`go build ./db ./server ./cmd/...`、`~/kali-pg-test2.sh ~/Suncrow-verify ./...`（约 10 分钟全量）。

### 9.2 Web

- `npx tsc --noEmit`、`npx biome check <changed files>`、`$env:NEXT_EXPORT="1"; npx next build`。
- 现有 `assets-page.reducer.test.mjs` 回归。

### 9.3 手工验收（使用测试企业，如 ExampleCorp）

- Phase A：外网列表切换 3 种排序；打开有关联的资产详情验证三个分组与跳转；治理中心完成一次拒绝 + 一次批量拒绝 + 一次人工修正；审计可查原因。
- Phase B：跑一次内网作业确认应用缩略图；`attrs` 搜索、排序；关系跳转；企业页关系总览。
- Phase C：`unassigned` 下云数据源只读；选企业后可管理；云检索 / 排序 / 关联复验。

## 10. 验收清单

- [x] A1 外网排序：接口、UI、URL 持久化、单测
- [x] A2 外网详情关联页签：接口、可见性、跳转、空态
- [x] A3 治理中心：`reason` 审计、批量 resolve、人工修正表单、候选 / 批次界面
- [x] A4 外网一致性与 i18n 回归（五套词典同步）
- [x] B1 内网截图：`0132`、传递、校验、受限路由、缩略图 / 放大
- [x] B2 内网检索（`subtype` / `attrs_json`）与排序
- [x] B3 内网详情关联与关系跳转（含 `other_plane` 修复）
- [x] B4 企业页跨资源域关系总览
- [x] C1 云 `unassigned` 数据源只读修复
- [x] C2 云检索 / 排序 / 关联对齐复验（复用 B2/B3 实现）
- [x] 相关包 Go / PG / Web 验证通过（`db`、`server`、`scan` 等全通过；`sandbox` 两个 compose 配置测试为既有环境失败，与本次改动无关）

## 11. 风险、非目标与回滚

- **性能风险**：`attrs_json ILIKE` 在资产量大时可能全表扫描；先限制查询长度、转义通配符并观察慢查询，必要时后续再加 pg_trgm 索引（本轮不做）。
- **排序风险**：所有排序字段必须走白名单映射；非法值返回 400 而不是回退默认，避免前端误以为排序生效。
- **批量语义风险**：逐条独立事务会出现部分成功，界面必须明确展示每条结果，不得显示“全部成功”。
- **截图风险**：只信任同一 job/run 的 artifact；旧数据没有截图的保持 NULL，不做回填。
- **回滚**：两次迁移均为追加列 / 索引，回滚只需下线对应 UI 与路由，列可保留；不涉及数据迁移与破坏性变更。
- **非目标**：不新增第二套查询 DSL；不重做外网已有筛选 / 导出 / 截图补全链路；不做内网导出；不做候选自动合并策略；不改变通用 artifact 下载权限；不自行打 tag 或发布 Release。

## 12. 实施记录（留空，实施时填写）

| 日期 | Phase | 提交 | 说明 |
| --- | --- | --- | --- |
| 2026-12-19 | A / B / C | 本次提交 | 落地 A1 排序、A2 外网关联、A3 治理中心与 reason 审计、B1 内网截图闭环（`0132`）、B2 内网检索排序、B3 关联跳转、B4 企业关系总览、C1 云数据源只读、C2 云复用复验（`0133`）；五套 i18n 词典同步；新增排序 / 转义单测 |
