# Suncrow Finding 模型与接口（快照）

来源：Suncrow 主仓 `server/dto.go`、`server/server.go`、`server/mcp_server.go`、`server/finding_verification.go`、`db/findings.go`、`db/finding_semantics.go`、`db/finding_verification.go`、`docs/vulnerability-traffic-evidence.md`、`docs/mcp-server.zh-CN.md`（2026-12-22，commit `6a07e5a`）。

## 两个 id

| 字段 | 含义 |
|:---|:---|
| `finding_id` | 独立 `findings` 表 id。详情 `/api/exploration/findings/{id}`、流量 `/api/exploration/findings/{finding_id}/traffic...`、PATCH、导出 `ids` 全部用它 |
| `id` | 在全局列表里等于 `finding_id`；在 task 作用域（`?task=<task>`）下 task-node 行的 `id` 是 exploration node id，可能与其他 finding 撞号——不要拿它做详情/写操作 |

## FindingDTO 字段

| 字段 | 说明 |
|:---|:---|
| `finding_id` / `id` | 见上 |
| `name` / `vulnclass` | 漏洞名（可为空，UI 回退到 vulnclass）/ 漏洞分类 |
| `severity` | `critical` \| `high` \| `medium` \| `low` |
| `status` | 人工处置：`pending` `in_progress` `confirmed` `resolved` `fixed` `false_positive` `ignored` `duplicate` `risk_accepted`；空值按 `pending` |
| `report_state` | 报告工作流阶段：`none` `submitted` `accepted` `rejected` `duplicate`；空值按 `none`；不是判决 |
| `summary` / `evidence` | 摘要 / 证据文本（列表投影中 `evidence` 被清空） |
| `report` / `report_zh` | 详细报告 Markdown / 按需生成的中文译文；仅详情接口返回 |
| `poe_level` | proof-of-exploitation 0–4：1 报错/时延/响应差异；2 结构性操作（布尔、UNION、解析差异）；3 实际数据被取出；4 关键影响（管理员凭据、代码执行）。L3 是 verified 的最低要求 |
| `verification_status` | `verified` \| `unverified` \| `blocked` \| `not_assessed` \| `false_positive` |
| `verification_note` | 该验证状态的原因；`verified` 时为空；仅详情接口 |
| `counterevidence` / `confidence_rationale` | 试过但没成功的 / 结论仍成立的理由；可选；仅详情接口 |
| `traffic_count` | 绑定的流量快照数量 |
| `evidence_version` / `report_evidence_version` | 证据版本 / 报告所依据的证据版本 |
| `report_stale` | `report != "" && evidence_version != report_evidence_version` |
| `duplicate_of` | 本行是后续观测时，指向规范 finding 的 id |
| `finding_case_id` | 语义 finding case（跨 finding 的分组） |
| `assets` / `asset_refs` | 锚定的外部资产（id/type/label/archived_at）/ 跨资源域引用（ref_id/plane/kind/name） |
| `task_id` / `task_description` | 来源任务；任务已删除时为空 |
| `source_task_id` / `inherited` | task 视图中继承自关联任务时为只读 |
| `ts` | 创建时间（RFC3339） |

列表投影（`suncrow_list_findings`、REST 列表、`findingListFromDB`）会清空：`evidence`、`report`、`report_zh`、`verification_note`、`counterevidence`、`confidence_rationale`、`traffic_bindings`。详情接口（`suncrow_get_finding`、`GET /api/exploration/findings/{finding_id}`）返回完整字段。

## 验证语义（务必准确表述）

- `update_finding_report`（Suncrow 内部 Agent 工具）提交 `poe_level` 与 `evidence_quotes` 时，服务端 `assessFindingVerification` 计算 `verification_status`：
  - `verified` 需要：存在 role 为 `proof` 或 `verification` 的流量绑定；自报 `poe_level >= 3`；至少一条 ≥8 字符的引文（空白规范化后）逐字出现在某个 proof/verification 绑定的响应体中（4 MiB 读取上限；二进制/非 UTF-8 不算）。
  - 否则为 `unverified` / `blocked` / `not_assessed`（带 note）。
- 这只证明「引文可定位」；不证明引文支持漏洞声明。**声明级证明**是任务作用域的 `server_verified`（`db.ExplorationStore.VerifyFindingProofForTask`）：finding 状态需 proof-valid、绑定 role 为 `proof`/`verification` 且流量属于同一 task、资产 host 匹配等；`baseline`/`supporting` 不算证明。参考 `docs/pentest-graph-evolution.zh-CN.md`。
- 状态对证明的影响（`db/notification.go` 的 `GoalInvalidatingFindingStatuses`）：`false_positive`、`duplicate`、`ignored` 使 finding 不再能证明目标（会重新核验已满足目标）；`risk_accepted`、`resolved`、`fixed` 仍保留历史证明资格。`duplicate_of` 需指向存活的规范 finding 才生效。

## 只读 MCP（端点 `POST /api/mcp/server`，需 `Authorization: Bearer <session-token>`，View 权限）

`suncrow_list_findings` 参数：`severity`、`status`、`report_state`、`verification_status`、`vulnclass`、`task_id`（`__unassigned__` 表示无任务）、`q`（模糊搜索 name/class/summary/evidence/report）、`sort`（`severity`｜`time`）、`asset_scope`（如 `a:<id>`、`c:<id>`、`r:<domain>`、`__none__`）、`company`、`company_id`、`include_duplicates`（bool）、`page`（默认 1）、`limit`（默认 20，最大 100）。
返回 `{items, total, page, page_size}`，元素为 `mcpRedactFinding(findingListFromDB(...))`：流量绑定的请求/响应头快照被清空。

`suncrow_get_finding` 参数：`id`（必须是正整数，独立 finding id）。返回完整 FindingDTO（同样清空流量头快照）。

所有 MCP 工具只读；没有创建/修改/删除 finding 的工具。

## REST（与 `/api/*` 相同的鉴权：`Authorization: Bearer <token>`）

获取 token：`POST /api/auth/login`，body `{"username":"...","password":"...","remember":false}`，成功返回 `{token, expires_at, user, must_change_password}`（需要账号密码，由操作员提供，不要让用户把密码写进仓库或日志）。也可复用控制台会话的既有 Bearer token。

只读：

| 方法与路径 | 说明 |
|:---|:---|
| `GET /api/exploration/findings` | 全局 Findings 页数据。查询参数：`severity` `status` `report_state` `verification_status` `vulnclass` `task_id` `q` `sort`(`severity`/`time`) `asset_scope` `company` `include_duplicates=1` `page` `limit`（≤200）。带 `page`/`limit` 返回 `{items,total,page,page_size}`；都不带返回最多 500 条裸数组 |
| `GET /api/exploration/findings?task=<task_id>` | 单任务视图（含只读的关联任务 findings，带 `inherited` / `source_task_id`） |
| `GET /api/exploration/findings/stats` | 统计与分面（同列表筛选参数） |
| `GET /api/exploration/findings/{finding_id}` | 单个 finding 详情（完整字段）。`?context_task=<task_id>` 可校验任务上下文；不可用返回 404 |
| `GET /api/exploration/findings/export` | 导出：`scope=filtered\|all\|selected`，`format=md-single\|md-zip\|csv\|json`，`selected` 时 `ids=...`（逗号分隔）；筛选参数同列表 |
| `GET /api/exploration/findings/{finding_id}/traffic` | 有序绑定摘要、`evidence_version`、报告所用版本 |
| `GET /api/exploration/findings/{finding_id}/traffic/{binding_id}` | 快照元数据与有界预览 |
| `GET /api/exploration/findings/{finding_id}/traffic/{binding_id}/body?side=request\|response&offset=&length=` | 读快照正文，每段 ≤8192 字节；`download=1` 下载原始字节 |
| `GET /api/report?task=<task_id\|active>` | 任务级 Markdown 报告（见 `pentest-report`） |
| `GET /api/tasks` · `GET /api/tasks/{id}` | 任务列表 / 任务详情 |
| `GET /api/exploration/findings/{id}/retests` · `GET /api/exploration/findings/retests/active` | 该 finding 的复测记录 / 活跃复测列表 |

写入（仅限用户明确确认后）：

| 方法与路径 | Body | 说明 |
|:---|:---|:---|
| `PATCH /api/exploration/findings/{finding_id}` | `status` / `severity` / `name` / `vulnclass` / `report_state` 任意子集 | 校验枚举；`status` 变更会触发通知与目标证明重新核验；返回更新后的 FindingDTO |
| `POST /api/exploration/findings/bulk-status` | `{"ids":[1,2],"status":"confirmed"}` | 单事务批量改状态；最多 500 个 id；响应 `{updated, missing, results}`；不存在的 id 不进 `missing` 以外的报错，按 per-id 结果核对 |
| `POST /api/exploration/findings/bulk-report-state` | `{"ids":[1,2],"report_state":"submitted"}` | 批量改报告阶段；不触发状态通知 |
| `POST /api/exploration/findings/{id}/retests` | 见 `server/finding_retests.go` | 启动复测（主动测试；先获得授权与用户确认） |

流量绑定写入（REST，同一 base）：`POST`（`{"traffic_refs":[...]}` 追加）、`PATCH /{binding_id}`（`{"version":N,"role":"proof","note":"..."}`）、`DELETE /{binding_id}`（`{"version":N}`）、`PUT /order`（`{"version":N,"binding_ids":[...]}` 必须完整列表）。版本冲突/归档中返回 409；继承证据写入 403；不存在或不属于该 finding 返回 404。角色：`baseline`（正常对照）、`proof`（漏洞证明）、`verification`（附加验证）、`supporting`（辅助，默认）。

## 相关对象（只读了解即可）

- Finding Case（语义分组）：`GET /api/tasks/{id}/finding-cases`、`GET /api/exploration/finding-cases/{case_id}`；`POST .../merge`、`POST .../detach`、`POST .../review`（body `finding_id`、`decision: merged|independent`、`reason`、`root_cause_evidence`）。
- `GET /api/exploration/findings/groups`、`.../asset-tree` 提供按任务组与按资产的视图。
