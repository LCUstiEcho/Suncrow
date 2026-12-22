# 「Suncrow 模式」：资产库与任务（只读优先）

来源：Suncrow 主仓 `server/mcp_server.go`（`mcpToolDefs`）、`server/assets.go`、`server/asset_families.go` 等（2026-12-22，commit `ad52a438`）。以下是**静态核对**结果，未实跑；主仓更新后以当前代码为准。

MCP 端点与鉴权同 `vuln-triage` 的 `suncrow-finding-model.md`（`POST /api/mcp/server`，`Authorization: Bearer <session-token>`，View 权限）。资产类 MCP 工具均为只读。

## 只读 MCP 资产工具

| 工具 | 作用 | 关键参数 |
|:---|:---|:---|
| `suncrow_list_companies` | 查公司与 `company_id` | `search`（公司名模糊过滤） |
| `suncrow_asset_overview` | 单公司 / 未归属资产总览 | `company_id` 或 `unassigned=true`（互斥） |
| `suncrow_search_assets` | 按资产 DSL 检索资产库 | `dsl`、`type`、`company_id`、`task_id`、`unassigned`、`quality`（`ok` / `suspicious`）、`limit`（默认 20，最大 100）、`offset` |
| `suncrow_get_asset_context` | 最多 20 个资产的上下文（DNS、证书、HTTP、端口服务、ASN / RDAP、关系、来源、扫描历史、缺口） | `id`、`ids`、`dsl`、`limit`（默认 5，最大 20） |
| `suncrow_list_asset_families` | 根域资产家族列表 | `company_id`、`unassigned`、`q`、`limit`（最大 200）、`offset` |
| `suncrow_get_asset_family` | 单个根域的家族详情 | `root_domain`（必填）、`company_id`、`unassigned`、`per_type`（最大 200） |
| `suncrow_list_collection_gaps` | 采集缺口队列 | `owner_scope`、`company_id`、`unassigned`、`plane`（`external` / `intranet` / `cloud`）、`status`、`reason`、`limit`（最大 200） |
| `suncrow_list_scan_jobs` / `suncrow_get_scan_job` / `suncrow_get_scan_diff` | 扫描任务、进度与两次扫描差异 | 见工具 schema |

要点：

- `suncrow_search_assets` 至少需要 `dsl` / `company_id` / `task_id` / `type` 之一，无条件全表查询会被拒绝；优先带 `company_id` 或 `task_id`。
- DSL 字段例：`domain`、`root_domain`、`ip`、`url`、`page_title`、`service_name`、`app_name`、`method`、`technology`、`port`、`status_code`、`country`、`tag`、`first_seen`、`last_seen`、`scan_job_id`。DSL 示例：`domain~"example.com"`、`status_code>=400 AND technology=nginx`、`port==443`。
- 资产 `type`：`root_domain`、`subdomain`、`ip`、`app`、`service`、`endpoint`。
- 内网 / 云资源面另有 `suncrow_asset_plane_overview`、`suncrow_search_asset_plane`、`suncrow_get_asset_plane_item`（`plane` = `intranet` / `cloud`；返回稳定 `ref_id`，不返回凭据）。

## 只读 REST（同 `/api/*` 鉴权）

| 方法与路径 | 说明 |
|:---|:---|
| `GET /api/companies` · `GET /api/companies/{id}` | 公司与授权范围 |
| `GET /api/tasks` · `GET /api/tasks/{id}` | 任务列表 / 详情 |
| `GET /api/assets` | 资产列表；参数含 `type`、`quality`、`dsl`、`task_id`、`company_id`、`unassigned`、`tag`、`archived`、`freshness`、`relation_kind`、`has_relation`、`sort` 等；分页默认 50、最大 200 |
| `GET /api/assets/export` | 导出，`format` 取 `csv` / `json` / `xlsx`（同一套过滤参数） |
| `GET /api/assets/{id}` | 资产详情 |
| `GET /api/assets/{id}/links` · `/provenance` · `/scan-history` · `/collection` · `/completion` | 关系、来源、扫描历史、采集状态与完整度 |
| `GET /api/assets/families` · `GET /api/assets/family?root_domain=` | 资产家族 |
| `GET /api/assets/counts` · `/overview` · `/health` · `/facets` · `/quality` | 统计与质量 |

## 写入边界（默认不做）

主仓存在写接口：`POST /api/assets`（新建）、`PATCH /api/assets/{id}/tags`、`POST /api/assets/batch/tags`、`POST /api/assets/batch/owner`、`PATCH /api/assets/{id}/archive`、`POST /api/assets/batch/archive` 等。**只有操作员明确确认导入计划之后**才可调用；调用前对照主仓当前代码确认请求体与权限；写入后按 `company_id` / `task_id` / `dsl` 回读核对。更推荐由操作员在控制台用导出的 CSV / JSON 导入。

## 待确认与未验证

- 未在已部署的 Suncrow 实例上实跑这些工具；路径、参数与上限来自上述 commit 的源码。
- 资产类型、DSL 字段、分页上限如与新版代码不同，以主仓为准，并在更新本文件时记录新 commit。
