# 异步导出任务：统一后台导出、铃铛提醒与导出记录设计

状态：已实施（2026-12-22）
日期：2026-12-22
关联代码：`db/export_jobs.go`、`db/migrations/0149_export_jobs.sql`、`server/finding_export_jobs.go`、`server/company_asset_export.go`、`server/assets.go`、`server/assets_xlsx.go`、`server/asset_plane_export.go`、`server/leader.go`、`web/src/app/(main)/_components/target-gate-posture-banner.tsx`、`web/src/app/(main)/profile/page.tsx`

## 实施记录

本设计已按上述契约落地，实施入口：

- 数据库与任务状态：`db/migrations/0166_export_jobs_async.sql`、`db/export_jobs.go`。
- 统一 worker：`server/export_jobs_worker.go`，注册为 leader singleton `export-job-worker`；`assets / company_assets` 重任务车道与 `findings` 车道各串行执行，认领后每秒检查取消、定时心跳，启动及每分钟恢复超时任务并清理 7 天前记录。
- 创建接口：`server/export_jobs_assets.go`；同步 GET 出口在 `server/export_sync_v2.go` 薄封装到同一套 builder。
- 字段契约与构建器：`server/asset_export_schema.go`、`server/assets_export_builder.go`、`server/asset_plane_export_builder.go`、`server/company_asset_export_builder.go`。外网原始结构化字段保留 raw JSON 并用 `UseNumber` 解码；未知键进入 `additional_json`，平面 `Attrs` 未被显式列覆盖的键进入 `attrs_extra_json`。
- 前端共享状态：`web/src/providers/export-jobs-provider.tsx`；铃铛合并安全提醒与导出任务，`/profile#exports` 提供记录、进度、取消、重试和下载。
- 首批四个导出入口全部改为异步提交，漏洞发现导出不再按 500 行分流同步下载。
- 企业整包导出补充 JSON：单个 `suncrow-company-<id>-assets-<stamp>.json`，顶层含 `field_schema / company_id / company_name / generated_at / planes`，`planes` 按 `external / intranet / cloud` 分组并复用 `asset_export_v2` 完整记录；同步接口、异步任务、企业卡片与企业详情入口一致支持。
- 企业整包导出的 XLSX / CSV 按「平面 + 资产类型」拆分为每类一张 sheet / 一个 CSV（共 16 类：外网 6、内网 6、云 4），`Summary` 列出各类数量与总计；不再把外网所有类型挤在同一张表。JSON 仍按三平面分组。
- 导出记录支持删除单条已完成记录与批量清理已完成记录（`DELETE /api/export-jobs/{id}`、`POST /api/export-jobs/cleanup`）；运行中的任务需先取消。右上角铃铛只展示进行中任务与未确认的完成 / 失败提醒，全部标为已读或单条清除后对应提醒消失。

与纯设计稿的细微实现差异：worker 使用两条独立 goroutine 车道各自串行认领（合计最多 2 个并发槽位）；取消通过每秒轮询任务状态并取消生成上下文，进度回调同时作为分页边界兜底；取消/失败后的重试按原 `kind / format / params` 新建任务行。

## 1. 结论摘要

把导出统一成「提交即返回、后台执行、完成通知、随时回看」的异步任务：

1. **一套任务表**：复用 `export_jobs`，新增任务类型 `company_assets`（企业整包导出）和 `assets`（资产页筛选导出，`plane` 区分 external / intranet / cloud）。
2. **一个后台 worker**：不再在 HTTP handler 里 `go run...`，改为挂在现有 `addSingletonRole` 的 leader 机制下的 `export-job-worker`，用 PostgreSQL `FOR UPDATE SKIP LOCKED` 认领 `queued` 任务，进程内限并发执行。重启不丢 `queued` 任务，多副本不会重复执行，取消能传到生成器。
3. **一份参数快照**：提交时完成校验与归一化并把参数快照写进 `params`；之后用户改筛选、改企业名都不影响已提交任务，重试也按原参数重跑。
4. **一套状态与结果元数据**：`meta` 记录 `total_count / exported_count / truncated` 等结果事实，替代仅靠响应头 `X-Suncrow-Truncated` 的同步语义。
5. **一个前端 Provider**：`ExportJobsProvider` 挂在主布局，右上角铃铛和「账户设置 → 导出记录」共享同一份任务列表与轮询，不重复请求。
6. **一个铃铛**：不新增第二个铃铛。现有安全提醒铃铛升级为「通知」，分区展示「安全提醒」和「导出任务」，未读角标 = 安全提醒数 + 未确认的导出完成/失败数；已读状态后端持久化（`acknowledged_at`）。
7. **一个记录页**：`/profile` 新增「导出记录」卡片，支持状态筛选、进度条与阶段、取消、重试、下载、删除单条已完成记录与批量清理已完成记录，7 天保留期提示。
8. **统一的 CSV / 打包约定（按 tab 决定形状）**：**单 tab / 单类型 → 单个 `.csv`；整个企业 / 多个 tab → 每个 tab 一个 `.csv`，全部合并进一个 `.zip`**。判定与 XLSX 分表一致：有明确 `type` / `kind` → 单文件；无 `type` 的企业 / 跨类型导出 → 按类型分表打包。资产页「整个企业」与平面「全部类型」的 CSV 从单个扁平文件改为 ZIP；企业整包 CSV 本来就是 ZIP（每平面一个 CSV），保持不变。详见 2.3。
9. **统一的文件名规范**：`suncrow-<对象>-<范围>-<tab>-<UTC yyyyMMdd-HHmmss>.<ext>`，纯 ASCII、小写、连字符；多 tab 的 CSV 用 `.zip`，单 tab 用 `.csv`；企业导出文件名带企业数字 id、不带企业名。详见 2.4。
10. **统一的字段契约**：CSV / XLSX / JSON 从同一条完整资产记录投影，不再各自维护字段清单。常用字段单独成列，数组 / 对象以 JSON 单元格保留，平面资产未被展开的 `attrs` 放入完整兜底列；数据库和接口新增字段时由覆盖测试阻止静默漏导。详见 2.5。

第一批统一范围：

| 入口 | 现状接口 | 新任务 kind |
| --- | --- | --- |
| 漏洞发现导出（已是异步，但只在大结果时触发） | `POST /api/export-jobs/findings` | `findings`（沿用） |
| 企业卡片「导出」快捷按钮、企业详情资产快照导出 | `GET /api/companies/{id}/assets/export?format=xlsx\|csv` | `company_assets` |
| 资产页主导出弹窗（外网，xlsx / csv / json，当前筛选或整个企业） | `GET /api/assets/export?...` | `assets`（`plane=external`） |
| 资产页平面面板导出（内网 / 云） | `GET /api/asset-planes/{plane}/items/export?...` | `assets`（`plane=intranet\|cloud`） |

## 2. 目标与非目标

### 2.1 目标

- 用户点击「导出」后请求很快返回，弹窗立即关闭，不阻塞页面；导出在后台执行。
- 导出完成或失败时右上角铃铛有未读提醒；打开铃铛可以直接下载、单条清除或全部标为已读。已确认或已删除的提醒不再展示，进行中的任务仍保留在铃铛里。
- 账户设置页能查询最近导出：类型、目标、范围、格式、状态、进度、阶段、时间、截断提示，可取消 / 重试 / 下载。
- 所有任务接口做归属校验：用户只能看到、下载、取消、重试自己的任务。
- 任务在进程重启后不会悬空：`queued` 由 worker 自动认领；`running` 中断后自动重新排队一次，再次中断才失败。
- 导出参数和结果都可解释：历史记录能说明「导的是哪个企业 / 哪个平面 / 当前筛选还是整个企业 / 是否被截断」。
- CSV 语义统一（见 2.3）：单 tab 导出是单个 `.csv`；整个企业 / 多 tab 导出是「每 tab 一个 CSV」的 `.zip`；同步与异步一致。
- 导出文件名统一（见 2.4）：ASCII、可读、带范围 / tab / UTC 时间戳；下载端以任务保存的 `filename` 为准。
- 导出字段完整（见 2.5）：导出的是完整业务记录，不是当前表格可见列的快照；CSV / XLSX / JSON 的字段集合一致，任何未单独展开的字段都必须在结构化 JSON 兜底列中保留。
- 同步导出 GET 接口保留；除资产页企业范围 / 平面全部类型的 CSV 按 2.3 改为 ZIP、各导出按 2.4 统一文件名、资产字段按 2.5 补全并升级为 `asset_export_v2` 外，其余接口语义保持兼容。

### 2.2 非目标

- 不引入 Redis / 独立队列服务；当前部署形态是单 `suncrow` 容器（`docker-compose.yml`），且已有 PG advisory lock leader 机制，DB 任务表 + leader worker 足够。
- 不把流量 HAR、审计日志等导出并入本期；它们可以后续按同一模式接入。
- 不复用 `notifier`（面向漏洞发现的外发通知渠道，如 webhook / IM）；导出提醒是站内通知，不推送外部渠道。
- 不做管理员跨用户查全部导出记录；导出记录是个人数据。
- 不引入对象存储；结果仍存 `export_jobs.result BYTEA`，保留 7 天后清理。
- 不顺手改造外网资产导出的分页一致性模型（见第 14 节风险与取舍）。

### 2.3 导出格式统一约定

**核心规则（按 tab 决定形状）**：

- **单 tab / 单类型**（有明确 `type` / `kind`，含筛选）→ **单个 `.csv` 文件**；
- **整个企业 / 多个 tab**（无 `type` 的 company 范围、overview / families、平面全部类型、企业整包）→ **每个 tab 一个 `.csv`，全部合并进一个 `.zip`**；ZIP 内每个 CSV 都是标准的单 tab 表（列集合按 2.5 的完整字段契约），各自带 UTF-8 BOM 与表头；
- 判定与 XLSX 的分表规则一致：单 tab → 单 sheet；多 tab → 多 sheet；CSV 则把「多 sheet」换成「多 CSV 打进 ZIP」；
- XLSX 仍是一个工作簿多 sheet；JSON 维持单个 `.json` 数组（不在本次 CSV 统一范围）。

| 入口 | 范围 | XLSX | CSV | JSON |
| --- | --- | --- | --- | --- |
| 资产页外网主弹窗 | 当前视图（单 tab，带筛选） | 单 sheet | 单个 `.csv`（形态不变，字段按 2.5 补全） | 单个 `.json`（形态不变，字段按 2.5 对齐） |
| 资产页外网主弹窗 | 整个企业 / overview / families（全部 6 类资产，或 `types` 子集） | 每类型一个 sheet + Summary（现状） | **改为 `.zip`**：每个类型一个 CSV（`assets-external-<type>.csv`，顺序与 xlsx sheet 一致；空类型也生成仅表头 CSV） | 单个 `.json`（不变） |
| 内网 / 云平面面板 | 单个类型 tab（含筛选） | 单 sheet | 单个 `.csv`（现状不变） | 单个 `.json`（不变） |
| 内网 / 云平面面板 | 全部类型（`type` 为空 / `all` / `overview`） | 每类型一个 sheet + Summary（现状） | **改为 `.zip`**：每个 kind 一个 CSV（`assets-<plane>-<kind>.csv`，顺序同 `AssetPlaneKinds`） | 单个 `.json`（不变） |
| 企业卡片 / 详情「整包导出」 | 三平面（external + intranet + cloud） | `Summary` + 每平面按资产类型拆分的 16 张 sheet（如 `external_subdomain`、`intranet_host`、`cloud_aad_tenant`） | `.zip`：按平面与类型拆分的 16 个 CSV（如 `assets-external-subdomain.csv`、`assets-intranet-host.csv`、`assets-cloud-aad_tenant.csv`） | 单个 `.json`，按三平面分组 |

- 行数上限按整次导出累计计算（xlsx 100000；csv/json 200000），与是否打包无关；`meta.total_count / exported_count / truncated / planes` 口径不变。
- 同步接口 `GET /api/assets/export?format=csv`（无 `type` 的企业 / 跨类型查询）与 `GET /api/asset-planes/{plane}/items/export?format=csv`（无 `type` 或全部类型）同步改为返回 ZIP，与异步一致；带单类型 `type` 的请求仍返回单个 CSV（向后兼容）。
- ZIP 内不额外放 summary 文件；需要汇总时用 XLSX 的 Summary sheet，或看导出记录里的 `meta`。

### 2.4 导出文件名规范

所有导出文件名统一为：**ASCII 小写、`-` 分隔、前缀 `suncrow-`、末尾 UTC 时间戳 `yyyyMMdd-HHmmss`、扩展名与容器一致**（单 tab CSV 用 `.csv`，多 tab CSV 包用 `.zip`）。文件名是机器标识，不做多语言翻译；全部 ASCII，因此 `Content-Disposition` 继续用 `filename="..."` 即可，无需 RFC 5987 转义。

- `{scope}`：`company-<id>`（指定企业；用数字 id，不用企业名，避免中文 / 空格转义，企业改名也不影响历史记录）、`unassigned`（未归属）、`all`（全部企业 / 未选企业）。
- `{type}` / `{kind}`：稳定代码（`root_domain`、`ip`、`subdomain`、`app`、`service`、`endpoint`、`host`、`ad_domain`、`identity`、`aad_tenant`…），与 XLSX sheet 的数据一致。
- `{stamp}`：文件生成完成时的 UTC 时间 `yyyyMMdd-HHmmss`（比现有企业导出的「只到日期」更细，避免同日重名；其它接口本来就使用 UTC 时间戳）。

| 场景 | 文件名模式 | 示例 |
| --- | --- | --- |
| 外网 · 单 tab（当前视图） | `suncrow-assets-{scope}-{type}-{stamp}.{csv\|json\|xlsx}` | `suncrow-assets-company-12-root_domain-20261222-150405.csv` |
| 外网 · 整个企业 / 多 tab | `suncrow-assets-{scope}-{stamp}.{csv→zip\|json\|xlsx}` | `suncrow-assets-company-12-20261222-150405.zip` |
| 内网 / 云 · 单 tab | `suncrow-{plane}-assets-{scope}-{kind}-{stamp}.{csv\|json\|xlsx}` | `suncrow-intranet-assets-company-12-host-20261222-150405.csv` |
| 内网 / 云 · 全部类型 | `suncrow-{plane}-assets-{scope}-{stamp}.{csv→zip\|json\|xlsx}` | `suncrow-intranet-assets-company-12-20261222-150405.zip` |
| 企业整包（卡片 / 详情） | `suncrow-company-{companyId}-assets-{stamp}.{xlsx\|zip}` | `suncrow-company-12-assets-20261222-150405.zip` |
| 漏洞发现导出 | `suncrow-findings-{stamp}.{md\|zip\|csv\|json}` | `suncrow-findings-20261222-150405.csv` |

ZIP 内条目命名（均为 UTF-8 BOM CSV）：

| 来源 ZIP | 条目 |
| --- | --- |
| 外网整个企业 `suncrow-assets-company-12-….zip` | `assets-external-root_domain.csv`、`assets-external-ip.csv`、`assets-external-subdomain.csv`、`assets-external-app.csv`、`assets-external-service.csv`、`assets-external-endpoint.csv`（只含 `types` 选中的子集；每类一个；空类只有表头） |
| 内网 / 云全部类型 | `assets-intranet-host.csv`、`assets-intranet-ad_domain.csv`、`assets-intranet-identity.csv`、`assets-intranet-service.csv`、`assets-intranet-app.csv`、`assets-intranet-endpoint.csv`；云为 `assets-cloud-aad_tenant.csv`、`assets-cloud-identity_principal.csv`、`assets-cloud-app_sp.csv`、`assets-cloud-device.csv`（顺序同 `AssetPlaneKinds`） |
| 企业整包 `suncrow-company-12-assets-….zip` | `assets-external-root_domain.csv` … `assets-cloud-device.csv`（按平面与资产类型拆分的 16 个 CSV，与 XLSX sheet 一一对应；空类型仅表头） |

- 命名语义：`suncrow-<对象>-<范围>-<tab>-<时间>`，一眼能看出「哪个系统、哪类资产、哪个范围 / tab、什么时候」；企业整包是跨平面对象，用 `suncrow-company-<id>-assets-…`。
- 下载接口以任务 `filename` 列为准（在 `Succeed` 时一次性生成并保存），前端不再从 URL 猜测文件名。
- 既有漏洞导出的 `findings-<stamp>.*` 也统一加 `suncrow-` 前缀（当前没有测试断言该文件名）。

### 2.5 字段完整性：导出与接口字段模型一致

这次核对确认，当前问题不是「列宽 / 显示不全」，而是 CSV / XLSX 实际漏了数据：

| 数据模型 | 当前可导出的字段 | 实际存在的字段 | 结果 |
| --- | --- | --- | --- |
| 外网资产 `db.Asset` | CSV / XLSX 映射 23 列；JSON 直接序列化结构体 | 结构体有 62 个 JSON 字段 | CSV / XLSX 漏掉 `task_ids`、`c_segment`、`bound_domains`、`open_ports`、应用与服务属性、`auth`、`params`、`extra`、`tls`、标签、采集来源、质量、优先评分、归档状态等；JSON 与企业整包又受 exporter 的加载范围影响 |
| 内网资产 `db.AssetPlaneItem` | CSV / XLSX / JSON 都只展开 19 个基础列和 `attrs` 中 39 个固定白名单字段 | 24 个不含 `Attrs` 的顶层字段 + SQL `to_jsonb(row) \|\| jsonb_build_object(...)` 得到的完整 `Attrs` | `subtype`、截图 / 归档元数据以及白名单外的域控、信任、认证服务、权限、同步等页面可见属性会在三种格式中一起丢失 |
| 企业整包 | 复用外网 / 平面的行生成函数 | 同上 | 企业整包继承同样的字段缺失 |

因此把「字段完整」升级为导出的硬约束，而不是实施时顺手多补几列：

1. **一条规范记录，三种格式只做投影。** 外网先得到包含全部 `db.Asset` 字段的规范记录，并按导出范围补齐企业名、优先评分、归档信息等派生值；平面得到包含全部 `AssetPlaneItem` 顶层字段和原样 `Attrs` 的规范记录。两种记录还必须带归属上下文：`owner_scope_id / owner_scope_kind / company_id / company_name / unassigned`。`AssetPlaneItem` 当前没有企业归属，且它的 `scope` 是主机网络分组，不能拿来冒充企业名；平面 exporter 必须保留 union 已选出的 `owner_scope_id`，在同一个导出快照中关联 `asset_owner_scopes / companies` 补齐。外网在导出开始时一次性读取很小的 `company id -> name` 映射，并按每页本批 id 用 `asset_refs (plane=external, local_id=asset.id)` + `asset_owner_scopes` 批量补齐归属（或直接 join）；不得按资产行 N+1 查询。JSON 保留数组 / 对象 / 布尔 / 数字的原生类型，并按 v2 schema 输出全部键（源值可为 `null / [] / {}`，但不能因为 Go 的 `omitempty` 把字段整个省略）；CSV 与 XLSX 从同一记录按同一份字段 schema 投影。三种格式不能再各自决定「导哪些字段」。
2. **稳定列，不按当前数据动态拼列。** 外网一套、每个平面一套固定有序 schema；同一字段在所有 tab、所有打包方式中列名一致。已有 23 / 58 列的列名与相对顺序保留为前缀，缺失字段追加在后面；新增列只允许继续追加，不能插入或改名。表头继续使用稳定的英文 `snake_case` 字段名，不做本地化。顶层列名是保留命名空间：若 `Attrs` 也出现 `status / name / scope` 等同名键，不能把两者塞进同一个列；该属性保留在 `attrs_extra_json`，或为其配置不会冲突的独立列名。schema 还要断言所有列名唯一。
3. **复杂值不再用分隔符拼接。** 数组、对象和嵌套结构在 CSV / XLSX 中写为紧凑 JSON 文本（如 `technologies` 是 `["nginx","vue"]`，不再写成 `nginx;vue`），由 CSV 标准引号规则处理逗号、引号和换行；在 JSON 导出中保持原生 JSON。结构化值内部的 `null`、空数组、空对象按原样保留；标量空值在 CSV / XLSX 中只能是空单元格，不区分 JSON `null` 与空字符串，这是表格格式的既有限制。时间是 RFC 3339 UTC，布尔与整数在 XLSX 中使用对应类型，标识符保持字符串。规范记录必须从类型化字段或 `json.Decoder.UseNumber()` 构建，禁止先把整条记录解到默认 `map[string]any`（int64 会经 float64 丢失精度）。现有 `Asset` 扫描和 `decodeJSONMap` 都使用默认 `json.Unmarshal`，所以导出路径要么直接读原始 JSON 列、要么为导出提供 `UseNumber` / `json.RawMessage` 解码，并审计共享 decoder 的现有调用方后再决定是否统一修改；不能复用已丢精度的 map。`id / company_id / task_id / artifact_id` 等顶层整数和嵌套 JSON 大整数都用超过 2^53 的 fixture 守护。这是有意的格式修正，字段 schema 版本记为 `asset_export_v2`。
4. **展开常用字段，未知属性必须有兜底。**
   - 外网为 `db.Asset` 的全部 JSON 字段建立显式映射（重复的派生字段合并为一份）；运行时若规范记录出现 schema 未声明的键，额外写入 `additional_json`，不能丢弃。
   - 平面保留现有 39 个易读明细列，并把页面已经稳定展示的域控、域信任、认证服务、权限摘要等字段提升为正式列。其余任意 `Attrs` 键值原样放入 `attrs_extra_json`；顶层字段若有新增而尚未成列，也进入 `additional_json`。不变量是：**显式列覆盖的键 + `attrs_extra_json` 的键 = 原始 `Attrs` 的全部键**，嵌套值在该 JSON 对象中保持完整。
   - `db.Asset.Extra` 是业务字段本身，原样导出为 `extra`（CSV / XLSX 为 JSON 文本）；平面兜底列叫 `attrs_extra_json`，两者不要混名。
   - `asset_export_v2` 一旦发布，字段的「显式列 / 兜底 JSON」归类必须冻结。后续可以把从未输出过的新字段直接设成显式列，但不能在同一版本里把已经出现在 `attrs_extra_json` / `additional_json` 的旧键搬到新列，否则下游会看到它从兜底对象消失；确需调整时升级 schema 版本并保留旧版本规则。首次 v2 应先把已承诺提升的页面字段全部定好再发布。
5. **派生字段和附件边界写清楚。** `company_name`、优先评分 / 等级、归档状态等用户会在页面看到的值随记录导出，并在字段说明中标注为派生值。页面直接用于筛选 / 排序的 `company_name / priority_band / priority_score` 要有易读的独立列，同时保留完整嵌套的 `priority` JSON，不能只丢一个难以筛选的 JSON blob；归档的 `archived_at / archived_by / archive_reason` 也保持单列。对应查询必须像详情接口一样先 `AttachAssetPriorities` / `AttachArchiveInfo`，不能因导出查询漏调用而得到整列空值。截图只导出 `screenshot_artifact_id` 等元数据，不把二进制图片塞进表格；缩略图、操作按钮、本地化标签属于展示层计算，不是资产字段。
6. **任何上限都要显式，不静默截断。** 结构化值必须完整序列化。XLSX 单格有 32,767 字符上限；超过时 builder 返回明确错误并建议改用 CSV / JSON，不能截断后成功。CSV 的单元格可跨行，按标准 CSV 转义；JSON 无单元格长度限制。整次导出的行数上限仍由 `meta` 与通知明确说明，不与「字段缺失」混为一谈。
7. **敏感值沿用现有 API 语义。** `auth`、`extra` 等字段按当前接口返回内容导出，不在完整性修复中静默删除。它们可能含凭据或敏感配置，下载权限继续绑定任务归属，结果仍按 7 天清理；若后续要默认脱敏，应作为带明确提示和权限的独立导出选项，而不是让字段悄悄变空。
8. **完整性按「一条资产记录」计算，不偷偷扩成关系图导出。** 本方案导出每条资产自身的标量、JSON 字段、`Attrs` 和页面使用的汇总属性；`asset_relations`、`asset_observations`、ACL / GPO / OU / directory binding 等独立子集合不做一对多平铺，否则一条资产会产生可变多行并破坏分页、行数上限与一资产一行的含义。关系数量、权限摘要等已进入 `Attrs` 的值会随兜底列导出；若需要完整关系 / 观察明细，应另设计关系导出，并在界面明确区分。
9. **CSV 与 XLSX 必须按不可信文本做表格安全处理。** 补全 `page_title`、参数、`extra` 等用户 / 扫描目标可控字段后，CSV 公式注入风险会扩大。XLSX 中所有文本和 JSON 文本必须写成字符串单元格，禁止写公式单元格；CSV 中由 schema 标成文本的值若在忽略前导空白后以 `= + - @` 开头，使用前导单引号 U+0027 作为表格文本转义标记，原本就以单引号开头的文本也再补一个，从而可按同一规则无歧义还原；纯数字负数 / 正数仍按数值列导出，不加前缀。该处理可能让文本在 CSV 中多一个转义符，所以 CSV 需要按约定解码后才能还原精确值；有 JSON 格式的入口以 JSON 为原值格式，所有入口的 XLSX 都保留未改写字符串且不执行公式。界面导出说明需写明这一点，不能让安全处理看起来像字段丢值。

字段 schema 版本写入任务 `meta.field_schema = "asset_export_v2"`，下载接口同时返回 `X-Suncrow-Field-Schema: asset_export_v2`，并在 XLSX Summary 中展示；JSON 与 CSV 不加额外的元数据行，避免破坏数组 / 表头契约。后续新增 `db.Asset` 字段时，反射覆盖测试会失败并要求明确归类；平面 `Attrs` 是开放 map，由完整兜底列自动接住，不依赖每次新增列都记得改白名单。`asset_export_v2` 表示完整的列式表格契约；它不把独立关系表伪装成字段，也不承诺 CSV 字面值可以绕过表格公式安全处理。

## 3. 现状 review（代码事实）

### 3.1 已有的任务基础设施

| 位置 | 事实 |
| --- | --- |
| `db/migrations/0149_export_jobs.sql` | `export_jobs` 已有 `id, kind, format, status(queued/running/succeeded/failed/cancelled), params JSONB, progress 0..100, stage, filename, content_type, result BYTEA, error, created_by, created_at, started_at, heartbeat_at, finished_at` 及三个索引 |
| `db/export_jobs.go` | `Create` 会顺手清理 7 天前已结束任务；`Get` / `List` 读到 `running` 且心跳超过 2 分钟会直接改成 `failed`；`List` 默认 20 条、最多 100 条，只按 `created_by` + `kind` 过滤；`Retry` 复制旧任务参数新建一行；`Succeed` / `Fail` / `Cancel` 都是条件更新 |
| `server/finding_export_jobs.go` | 已实现 `GET /api/export-jobs`、`POST /api/export-jobs/findings`（返回 202 后 `go s.runFindingExportJob(job.ID)`）、`GET/POST` 单任务取详情 / 下载 / 取消 / 重试；runner 内 `context.Background()`，只在 5% / 20% / 90% 更新 progress |
| `server/server.go:1404` | 以上路由的注册位置；`perm.View` 用于创建 / 查询 / 下载 / 重试，`perm.Operate` 用于取消 |
| `server/leader.go` | 已有 `addSingletonRole(name, run)` + PG advisory lock 选主：单副本立即成为 leader；多副本只有一个实例运行后台角色（`notifier`、`risk-review-worker` 等都挂在这里） |
| `web/src/app/(main)/function/findings/page.tsx` | 漏洞导出目前是混合模式：总数 ≤ 500 走同步下载，> 500 才创建后台任务；任务列表只出现在导出弹窗内部，完成后会自动触发下载；没有铃铛提醒和独立记录页 |
| `web/src/lib/api.ts` | `exportJobs(limit = 20)` 硬编码 `kind=findings`；`ExportJob` TS 类型（`web/src/lib/types.ts`）缺少后端已返回的 `params` 字段 |
| `web/src/app/(main)/_components/target-gate-posture-banner.tsx` | 现有铃铛只展示 target-gate 安全提醒，已读/清除写 localStorage 24h；`posture.kind === "loading"` 时整个铃铛 `return null` |
| `web/src/app/(main)/profile/page.tsx` | 账户设置页是卡片式布局（资料、改密、登录设备），没有 tab |
| `web/src/app/(main)/layout.tsx` | 主布局是 `AuthProvider → MentionStatusProvider → SidebarProvider → … → MainContent`，适合挂全局 Provider |
| `web/src/lib/polling.ts` | 已有 `setVisibleInterval(callback, delay)`：页面不可见时暂停、自动防并发重入 |
| `web/src/i18n` | 英文 key 即原文；字典为 `zh-CN / fr / pt-BR / tr / vi`，缺失回退英文；`scripts/check-i18n.mjs` 会校验字面量 key |
| `web/src/lib/mock` | 目前没有任何 `/export-jobs` mock handler；`NEXT_PUBLIC_MOCK=1` 的 Vercel 演示站无法演示导出任务 UI |

### 3.2 要统一的导出链路

**企业资产导出**（`server/company_asset_export.go`）

- 入口：`GET /api/companies/{id}/assets/export?format=xlsx|csv`，`xlsx` 输出 external / intranet / cloud 三个工作表；`csv` 输出三个 CSV 打进一个 ZIP。企业整包是跨平面对象，ZIP 符合 2.3 规则，**保持 ZIP 形态不变**（本期只做异步化、统一文件名、修错误处理）。
- 处理器直接把字节写进 `http.ResponseWriter`，没有任何进度回调；`xlsx` 已使用 `excelize.StreamWriter` 流式写行，`zip` 直接写响应。
- 发出响应头后发生错误只能静默 `return`（CSV/ZIP 路径存在这种情况），用户拿到的是截断文件且无错误提示。
- 只有路由级 `perm.View` 与「企业存在」检查，没有 `authorizeAssetPlaneScope` 调用（现有权限模型是角色能力，不按企业分权）；`unassigned` 等 scope 规则只体现在其它接口。
- 前端调用点：`web/src/app/(main)/function/companies/page.tsx` 的 `CompanyExportDialog`、`web/src/app/(main)/function/companies/detail/_components/company-asset-snapshots.tsx`，都 `await api.exportCompanyAssets(...)` 拿 blob 后手动触发下载。

**资产页导出**（两个接口、两套解析）

- 外网：`GET /api/assets/export?format=csv|json|xlsx`（`server/assets.go:601`、xlsx 在 `server/assets_xlsx.go:117`）
  - 支持参数：`type`、`quality`、`dsl`、`task_id`、`company_id`、`unassigned`、`priority_band`、`scored`、`tag`、`freshness`、`relation_kind`、`has_relation`、`archived`、`sort`、`order`；`types` 目前仅在 `xlsx` 且 company 范围时用于选择工作表（统一后 CSV 的多 tab ZIP 也用 `types` 选择子集，见 2.3 / 7.2）。
  - 限制：`xlsx` 最多 100000 行，`csv/json` 最多 200000 行；超出时响应头 `X-Suncrow-Truncated: 1`。
  - `xlsx` 规则：`type` 非空时单表；否则必须 `company_id` 且 `types` 选择工作表；否则 400。
  - `csv/json` 按 500 行分页循环 `queryAssetList`，每页是独立查询，没有快照事务；导出过程中数据变化可能出现漏行/重行（现有同步导出就如此）。
  - `csv` 是单个 `.csv`（UTF-8 BOM），`assetCSVRow` 只映射 23 列，`type` 列区分资产类型；选「整个企业」也不打包 ZIP。`xlsx` 直接复用这 23 列，所以同样漏字段。（现状；按 2.3 改打包形状，按 2.5 补全字段。）
  - `json` 直接 `json.Marshal(db.Asset)`，字段集合与 CSV / XLSX 的 23 列不同，且没有统一补齐企业名、优先评分、归档元数据。
- 内网 / 云：`GET /api/asset-planes/{plane}/items/export?...`（`server/asset_plane_export.go:112`）
  - 只有 `intranet`、`cloud` 合法；`ownerScopeForRequest` 解析 `owner_scope / company_id / unassigned`，并调用 `authorizeAssetPlaneScope`（`unassigned` 额外要求 Operate / ApprovePolicy / SystemAdmin）。
  - 通过 `db.BeginAssetPlaneExport` 打开只读 `REPEATABLE READ` 快照事务分页，保证导出一致性；但该函数内部固定用 `context.Background()`，无法响应取消。
  - 限制同上（100000 / 200000）；`xlsx` 走单独的 `exportAssetPlaneXLSX`。
  - `csv` 是单个 `.csv`（UTF-8 BOM），固定 58 列（19 基础列 + 39 明细列），`kind` 列区分对象类型；`xlsx` 与 `json` 使用同一份白名单，白名单外的 `Attrs` 和未成列的顶层字段在三种格式中都会丢失。（现状；打包按 2.3，字段按 2.5。）
- 前端调用点：`web/src/app/(main)/function/assets/page.tsx`（约 1301 行状态、2088 行弹窗）、`web/src/app/(main)/function/assets/_components/asset-plane-panel.tsx`（约 634、2027 行弹窗）；平面面板的提示文案还在用旧 `planeText`，不走 `t()`。

### 3.3 Review 发现的问题

按严重程度排序，下面这些都要在实施中一起修掉：

| 级别 | 问题 | 证据 / 影响 | 处理 |
| --- | --- | --- | --- |
| 高（安全） | 任务详情、下载、取消、重试都没有归属校验 | `getExportJob` / `downloadExportJob` / `cancelExportJob` 按 id 直接操作；`retryExportJob` 用当前用户身份复制任意 id 的参数新建任务。任何持有 `perm.View` 的登录用户猜到 id 即可下载他人导出结果或窃取参数 | 所有单任务接口统一校验归属；`Store` 增加 owner 条件；新增 `owner_user_id` 稳定列（见 5.2） |
| 高（安全） | CSV 打开时可能把资产文本当公式执行 | `page_title`、参数、`extra` 等值可能以 `= + - @` 开头；CSV 加引号不能阻止 Excel 解释公式。补全字段后这些列会进入导出，风险面扩大 | 按 2.5 区分数值与文本：XLSX 只用字符串单元格；CSV 文本做公式转义并在界面告知，JSON 保留精确值 |
| 高（可靠性） | `queued` 任务在进程重启后永远不会被执行 | runner 是请求内 `go` 协程；进程退出即丢，且没有任何调度器扫描 `queued` | 改成 leader 下的 `export-job-worker` 认领执行 |
| 高（可靠性） | 长时间生成期间没有心跳 | 漏洞 runner 只在 5% / 20% / 90% 写 progress；`buildFindingsExport` 若超过 2 分钟无写入，任何 `Get` / `List` 会把仍在跑的任务改成 `failed`，之后 `Succeed` 因 `WHERE status='running'` 影响 0 行，结果被丢弃且无日志 | 生成器分页回调 `heartbeat`；心跳独立于进度节流；见 6.3 |
| 高（可靠性） | 取消无法中断生成过程 | runner 用 `context.Background()`；`BeginAssetPlaneExport` 也固定 `context.Background()`；只有任务结束后的条件更新阻止落库，大导出取消后仍会跑完并占资源 | runner 持 job 级 `context.WithCancel`，每页检查 `Progress`/`ctx`；`AssetPlaneExporter` 增加带 context 的构造与查询 |
| 高（数据正确性） | 导出的字段不全 | 外网 CSV / XLSX 只有 23 列，但 `db.Asset` 有 62 个 JSON 字段；平面的 CSV / XLSX / JSON 都只展开 `Attrs` 的 39 个白名单键，还会漏顶层 `subtype`、截图 / 归档信息。企业整包复用同一批行函数，问题一致 | 建立 2.5 的统一字段 schema：完整规范记录 + 显式常用列 + `attrs_extra_json` / `additional_json` 无损兜底；反射覆盖与往返测试防止以后回归 |
| 高（数据正确性） | 平面导出行没有企业归属 | `AssetPlaneItem` 没有 `company_id / company_name`，`scope` 是主机网络分组；跨企业或未归属导出时无法仅凭行判断属于哪个企业 | 导出专用记录从 union 的 `owner_scope_id` 关联 owner scope / 企业在导出快照内补齐归属；不改写主机网络 `scope` 的含义 |
| 中 | 任务并发无上限、无公平性 | 任意多个导出请求同时 `go` 运行；企业整包 / 资产 xlsx 同时占内存、临时文件、DB 连接 | 两车道 worker：重任务车道（assets / company_assets）并发 1，findings 车道并发 1，总槽位 2 |
| 中 | `Retry` 写死只跑漏洞 runner | `retryExportJob` 无论 task kind 都 `go s.runFindingExportJob(job.ID)` | 认领后按 `job.Kind` 分发；未知 kind 直接失败并报 `unsupported export kind` |
| 中 | 归属身份用 `created_by = username`，不稳定 | `exportJobCreatedBy` 返回 username，无 username 退 user id，再退 `operator`；改用户名 / 删除重建同名用户会导致历史错位或串号 | 新增 `owner_user_id BIGINT`，旧行按 username 回填；查询兼容旧行；写入同时保留 `created_by` 用于展示 |
| 中 | 7 天保留依赖「有人新建任务」才触发 | 清理语句只在 `Create` 里执行；没有新任务时过期结果永远占着 BYTEA | worker 启动 + 定时清理；`Create` 里的清理保留不破坏现有测试 |
| 中 | 同步导出在响应头发出后无法报错 | 企业和平面导出的 xlsx / zip / csv 多处出错后直接 `return`，客户端得到损坏或不完整文件 | 异步路径统一由 builder 返回 error → `Fail(job, 用户可读提示)`；同步接口保留行为但有错误就返回前记录日志（重构时一并理顺） |
| 中 | 截断只在响应头里 | 异步任务没有响应头，若直接丢弃将出现「后台悄悄少数据」 | 结果写 `meta.total_count / exported_count / truncated`，记录页与铃铛显式提示 |
| 低（一致性） | 同叫「CSV」但「整个企业」产物不同：资产页 / 平面的全部类型导出是单个扁平 `.csv`，企业整包导出是三个 CSV 的 ZIP；弹窗也一处写 `CSV`、一处写 `CSV (ZIP)` | `server/company_asset_export.go` 的 `exportCompanyAssetsZIP` 与 `server/assets.go` 的单文件写流；用户认知不一致 | 统一为 2.3：**单 tab → 单 CSV；整个企业 / 多 tab → 每 tab 一个 CSV 合并 ZIP**。企业整包维持 ZIP，资产页企业范围与平面全部类型改为 ZIP；同步 / 异步一致，弹窗说明同步改 |
| 低 | 漏洞导出「≤500 同步、>500 异步」不一致 | 用户行为不可预期，还保留两套代码路径 | 前端全部走异步任务；同步 `GET /api/exploration/findings/export` 保留给外部调用 / 测试 |
| 低 | `ExportJob` TS 类型缺 `params` | 前端无法根据 kind / params 渲染任务说明 | 类型补齐并定义 `meta` 结构 |
| 低 | 铃铛在 posture 加载时返回 `null` | 合入导出通知后会导致铃铛闪烁或消失 | 新铃铛常驻，加载态只是不显示安全提醒分组 |

## 4. 总体方案

```text
浏览器                                          后端（leader 实例）
──────                                          ──────────────────────────────────────────────
导出弹窗  ──POST /api/export-jobs/{kind}──▶  校验参数 → 归一化 → 写 params 快照
  │                                              ├─ INSERT export_jobs(status=queued)
  │◀───────────── 202 + job ─────────────────────┘
  ├─ toast「已加入后台导出」/ 关闭弹窗
  │
ExportJobsProvider（主布局常驻）
  ├─ GET /api/export-jobs?limit=…  （有活动任务 2s，空闲 20s 或聚焦时）
  ├─ 铃铛：安全提醒 + 导出任务（未读数 / 下载 / 查看全部）
  └─ /profile#exports：导出记录表

                                               export-job-worker（addSingletonRole）
                                                 ├─ 每 1s 认领（FOR UPDATE SKIP LOCKED）
                                                 ├─ 按 kind 分发 runner
                                                 ├─ Progress / Heartbeat（≤1s 节流，心跳 ≤10s）
                                                 ├─ ctx 取消 / 超时
                                                 ├─ Succeed(result + meta) / Fail
                                                 └─ 定时：requeue 心跳过期的 running、清理 7 天前完成
```

### 4.1 关键设计取舍

| 决策 | 选择 | 原因 |
| --- | --- | --- |
| 执行模型 | DB 队列 + leader 单例 worker 池 | 仓库已有 PG leader 机制与 `SKIP LOCKED` 用法；单副本和多副本都成立；不新增运维组件 |
| 任务参数 | 提交时归一化为强类型快照，JSON 存 `params` | runner 不再解析 URL 字符串，校验只做一次；筛选变化 / 重试语义稳定 |
| 结果元数据 | 新增 `meta JSONB` | `params` 是输入快照；`meta` 是执行产生的事实（总数、导出数、是否截断），进度更新不用重写输入 |
| 通知 | 站内铃铛 + `acknowledged_at` | 跨设备一致；比 localStorage 可靠；不引入新外发渠道 |
| 小导出 | 也走异步 | 行为一致、只有一条代码路径；请求仅做校验 + 入队，返回很快 |

## 5. 数据模型

### 5.1 迁移 `0166_export_jobs_async.sql`

在 `export_jobs` 上增加：

| 列 | 类型 | 用途 |
| --- | --- | --- |
| `owner_user_id` | `BIGINT`（可空） | 稳定归属；新任务写入当前用户 id；旧行按 username 回填 |
| `meta` | `JSONB NOT NULL DEFAULT '{}'::jsonb` | 执行结果事实：`total_count`、`exported_count`、`truncated`、可选 `planes` |
| `acknowledged_at` | `TIMESTAMPTZ`（可空） | 铃铛未读确认时间；`NULL` 表示未读 |
| `attempts` | `INTEGER NOT NULL DEFAULT 0` | 被 worker 认领次数，用于中断后只自动重排一次 |

索引：

```sql
CREATE INDEX IF NOT EXISTS idx_export_jobs_queue
    ON export_jobs (created_at, id) WHERE status = 'queued';
CREATE INDEX IF NOT EXISTS idx_export_jobs_owner
    ON export_jobs (owner_user_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_export_jobs_unread
    ON export_jobs (owner_user_id) WHERE status IN ('succeeded', 'failed') AND acknowledged_at IS NULL;
```

回填：

```sql
UPDATE export_jobs e
SET owner_user_id = u.id
FROM users u
WHERE e.owner_user_id IS NULL AND e.created_by = u.username;
```

说明：

- `kind` 保持自由文本，不加 CHECK（后续还会加新导出类型）；无效 kind 在 worker 侧直接失败。
- `status` 仍用现有 CHECK，不新增 `cancelling` 等中间态；取消就是 `cancelled`，runner 通过 `Progress` 返回 `false` / `ctx.Done()` 感知并清理。
- 迁移在当前最大编号 `0165_scan_remote_optimized.sql` 之后编号为 `0166`。

### 5.2 归属判定

`ExportJob` Go 结构体与 API JSON 增加 `owner_user_id`（内部用，不出现在公开 DTO 也可）、`meta`、`acknowledged_at`、`attempts`。

归属谓词（查询、取消、下载、重试、ack 统一使用）：

```sql
(owner_user_id = $uid
 OR (owner_user_id IS NULL AND created_by = $username))
```

- 写入新任务时：`owner_user_id = principal.User.ID`，`created_by = username`（展示用；测试环境没有 principal 时沿用现有 `exportJobCreatedBy` 回退逻辑）。
- 查询列表 / 详情 / 下载 / 取消 / 重试 / ack：先用上述谓词定位，不存在返回 404（不暴露「存在但属于别人」）。
- worker 执行时用 `owner_user_id` 重新加载用户并校验：用户存在且未禁用、仍具备 `perm.View`；对 `unassigned` scope 仍需 `Operate/ApprovePolicy/SystemAdmin` 之一；否则任务失败并写明「提交人权限已变更，无法继续导出」。

### 5.3 状态机

```text
queued ──claim──▶ running ──▶ succeeded (result + meta, ack 可确认)
  │                 ├──────▶ failed    (error 非空, ack 可确认)
  ├──── cancel ───▶ cancelled
  └──── cancel ───▶ cancelled
running ──sweeper（心跳过期，attempts<2）──▶ queued
running ──sweeper（心跳过期，attempts≥2）──▶ failed
failed / cancelled ──retry──▶ 新任务行（沿用 kind/format/params）
```

`Retry` 新建行时清空 `meta / error / result / started_at / heartbeat_at / finished_at / acknowledged_at`，`attempts = 0`。旧任务保留原状态用于历史追踪。

`meta` 结构（按 kind 可选字段）：

```json
{
  "total_count": 12345,
  "exported_count": 100000,
  "truncated": true,
  "planes": { "external": 9000, "intranet": 3000, "cloud": 345 }
}
```

`total_count` = 过滤命中的总数（截断前），`exported_count` = 实际写入行数。未截断时两者相等。

## 6. 后台 worker 设计

### 6.1 角色与调用方式

- 在 `server/server.go` 的 singleton 注册区（`addSingletonRole` 列表）注册 `export-job-worker`，入口例如 `s.runExportJobWorker(ctx)`。
- HTTP handler 创建任务后**只** `INSERT` + 返回 202，不再启动 goroutine。
- worker 采用轮询（1 秒 ticker），因为入队可能发生在非 leader 副本上，不能依赖进程内 channel 唤醒。
- 单副本下 `runSingletonGroup` 立即运行角色；多副本下只有拿到 PG advisory lock 的 leader 运行，切换 leader 时锁释放、新 leader 继续认领（`queued` 都在 DB）。

### 6.2 车道与并发

两条独立认领车道，互不阻塞：

| 车道 | kind | 并发 | 原因 |
| --- | --- | --- | --- |
| 重资产导出 | `assets`、`company_assets` | 1 | xlsx / csv / zip 构建期间占用临时文件、内存与 `result BYTEA`；同一时刻只跑一个 |
| 漏洞导出 | `findings` | 1 | 包含证据打包 / md-zip，磁盘与内存开销大 |

合计最多 2 个并发导出。常量定义在 server 包内（如 `exportJobHeavyConcurrency = 1`、`exportJobFindingsConcurrency = 1`），之后可按机器配置调整；不引入任务优先级。

认领语句（每条车道按自己的 kind 集合，`FOR UPDATE SKIP LOCKED` 保证不重复认领）：

```sql
UPDATE export_jobs
SET status = 'running',
    progress = 0,
    stage = 'starting',
    started_at = now(),
    heartbeat_at = now(),
    attempts = attempts + 1,
    error = ''
WHERE id = (
    SELECT id FROM export_jobs
    WHERE status = 'queued' AND kind = ANY($1)
    ORDER BY created_at, id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING id, kind, format, params, owner_user_id, created_by, attempts;
```

新增/调整 `db.ExportJobStore` 方法：

- `Claim(ctx, kinds, laneID)` → `*ExportJob` 或 `nil`。
- `Progress(ctx, id, progress, stage)`（已有，`WHERE status='running'`，返回 false = 被取消）。
- `Heartbeat(ctx, id)`（只更新 `heartbeat_at`，不要求 progress 变化）。
- `Succeed(ctx, id, filename, contentType, result, meta)`（`meta` 写 JSONB）。
- `Fail(ctx, id, message)`（已有；确保只作用于 `queued` / `running`）。
- `Cancel(ctx, id, owner)`（带归属条件；已 `cancelled` 幂等返回；其它终态返回 `ErrExportJobInvalidState`）。
- `Retry(ctx, id, owner, newOwnerUserID)`（归属校验 + 复制参数新建）。
- `GetForOwner(ctx, id, owner, includeResult)` / `ListForOwner(ctx, owner, filter, limit)` / `Acknowledge(ctx, owner, ids []int64)` / `UnreadCount(ctx, owner)`。
- `RequeueStaleRunning(ctx, staleAfter, maxAttempts)` → 过期 running 中 `attempts < maxAttempts` 的重置为 `queued`（清空 heartbeat、progress、stage），其余置 `failed` 并写 `error='export worker interrupted; retry the export'`。
- `CleanupFinished(ctx, olderThan)`（7 天清理；从 `Create` 中抽出来供 worker 定时调用，`Create` 里的调用保留）。

### 6.3 心跳、进度与取消

- runner 为每个任务创建可取消 `ctx`（父 `ctx` 是 worker 的进程 ctx，进程退出 / 测试取消可中止）。
- 生成器接受回调：

  ```go
  type exportProgressFunc func(done, total int) error
  ```

  runner 传入的回调负责：
  1. 按 `done / total` 计算 progress（重资产 10–90，findings 20–90）；
  2. 写库节流：距上次写库 ≥ 1 秒才调用 `Progress`；若 `Progress` 返回 `false`（任务被取消）或 `ctx.Err() != nil`，返回哨兵错误 `errExportCancelled`；
  3. **即使进度没有变化**，每 ≤ 10 秒至少一次 `Heartbeat`，避免长页查询期间被判为失联。
- 生成器每个分页（`assetExportPageSize = 500`）调用一次回调；长查询之间没有回调时，靠 heartbeat goroutine（每 10 秒调用 `Heartbeat`）兜底。
- 取消路径：用户 `POST /cancel` → DB 立即 `status='cancelled'` → 下一次 `Progress`/`Heartbeat` 返回 false 或 `ctx` 到期（runner 也可以在 `Heartbeat` 返回 false 时取消子 ctx）→ 生成器返回 `errExportCancelled` → runner 丢弃临时文件，不再写 `Succeed`（即使写也会因状态不是 running 而 0 行）。
- 失败路径：builder 返回错误 → `Fail(ctx, id, userMessage)`；内部日志记录原始错误；用户可见文案做白名单/脱敏（如 `sanitizeAssetPlaneError`），不把 SQL / 路径细节直接抛给前端。

### 6.4 心跳过期与重启恢复

- worker 启动时 + 之后每 30 秒执行一次 `RequeueStaleRunning(staleAfter=90s, maxAttempts=2)`：
  - `running` 且 `heartbeat_at < now() - 90s` 且 `attempts < 2` → 重置为 `queued`（`progress=0, stage='queued', heartbeat_at=NULL`），日志记一条；
  - 否则 → `failed`，error 写明中断；
  - 正常情况下运行中的任务心跳不超过 10 秒，不会被误判。
- `queued` 任务不需要恢复动作：新 leader 的 worker 循环直接认领。
- 移除 `Get` / `List` 中「读时改状态」的副作用（查询不再写库），统一由 sweeper 处理；旧测试里依赖读取触发过期的断言相应改为直接验证 sweeper 或保留兼容逻辑（测试文件 `db/export_jobs_pg_test.go` 需同步更新）。
- worker 收到进程 `ctx.Done()`（优雅关闭）时：停止认领；正在执行的任务由 ctx 取消，下一次启动后按心跳过期重排；短暂退出可接受。

### 6.5 结果与资源保护

- runner 把生成结果写入临时文件（`os.CreateTemp("", "suncrow-export-job-*")`，`defer os.Remove`），结束后读取为 `[]byte` 交给 `Succeed`（`result BYTEA`）。
- 结果大小上限常量 `exportJobMaxResultBytes`（建议 256 MiB）：超过时删除临时文件并 `Fail(job, "导出文件超过 256 MB 上限，请缩小范围后重试")`；避免单行 BYTEA 失控。
- `excelize` 已使用 `StreamWriter` 写行（内存友好）；不要改回整表内存模型。
- worker 定时调用 `CleanupFinished` 清理 7 天前完成的行（含 `result`），保证保留期不依赖新任务创建。
- 列表查询不加载 `result`（保持现状）。

## 7. 后端 API 契约

统一前缀 `/api/export-jobs`，全部要求登录；创建 / 查询 / 下载 / 重试 / ack 需要 `perm.View`，取消需要 `perm.Operate`（与现有漏洞任务一致）。所有单任务接口校验归属（5.2），不匹配按 404 处理。

### 7.1 新增：`POST /api/export-jobs/company-assets`

请求：

```json
{ "company_id": 12, "format": "xlsx" }
```

- 校验：`format ∈ {xlsx, csv}`（缺省 `xlsx`，与同步接口一致）；`company_id > 0`；企业存在。
- 权限：`perm.View`；与同步接口一样检查企业存在；`ResolveOwnerScope("", companyID, false)` 解析不到 scope 时按「无 intranet/cloud 资产」处理（与现状一致）。
- `params`：

  ```json
  { "company_id": 12, "company_name": "示例科技", "format": "xlsx" }
  ```

  `company_name` 为提交时快照，用于铃铛 / 记录展示；`company_id` 用于执行时重新确认企业仍存在。
- 响应：`202` + 任务对象（`kind = "company_assets"`）。
- runner：`runCompanyAssetsExportJob` → 复用重构后的企业导出 builder（8.2），输出：
- `xlsx`：`Summary` + 每平面按资产类型拆分的 16 张 sheet，`Content-Type = application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`，文件名 `suncrow-company-<id>-assets-<stamp>.xlsx`。
- `csv`：`Content-Type = application/zip`，文件名 `suncrow-company-<id>-assets-<stamp>.zip`；ZIP 内按平面与资产类型拆分的 16 个条目（如 `assets-external-subdomain.csv`、`assets-intranet-host.csv`、`assets-cloud-aad_tenant.csv`），各自 UTF-8 BOM + 表头，内容按 2.5 从完整规范记录投影；200000 行上限按所有类型累计；空类型仍生成仅表头的 CSV（与 XLSX 空 sheet 对应）。
- `meta`：`total_count`（三平面之和）、`exported_count`、`truncated`（xlsx 上限 100000，csv / zip 上限 200000）、`planes`（各平面实际导出行数）、`field_schema = "asset_export_v2"`。

### 7.2 新增：`POST /api/export-jobs/assets`

请求（`query` 对应现有 GET 查询串里的字符串键值，`format` 也可放在顶层）：

```json
{
  "plane": "external",
  "format": "xlsx",
  "scope": "filtered",
  "query": {
    "company_id": "12",
    "type": "root_domain",
    "dsl": "(status:200)",
    "priority_band": "high",
    "archived": "0"
  }
}
```

- `plane ∈ {external, intranet, cloud}`。
- **external**：`query` 交给现有 `parseAssetListQuery(url.Values(query))` 校验（含 `types` 对 xlsx 的专用校验、`company_id + unassigned` 互斥、dsl 校验、排序 / 过滤归一化）。规则与同步接口一致：
  - `format = xlsx`：`type` 非空 → 单表；否则必须 `company_id`，可用 `types` 选择工作表，缺省全部 6 类 + Summary；
  - `format = json`：不需要 `type`；`company_id` 表示整个企业全部类型，单个 `.json` 数组；
  - `format = csv`：**按 tab 决定形状（2.3）**——有 `type`（当前视图）→ 单个 `.csv`；无 `type` 的跨类型查询（`company_id` / `dsl` / `quality` / `task_id`，或 overview / families 强制 company 范围）→ `.zip`，内含每个资产类型一个 CSV（默认 6 类，可用 `types` 收窄，与 xlsx 的 sheet 集合一致）；
  - 无任何范围且无 `type` 的旧式裸调用保持默认 `root_domain` 单文件（向后兼容）；
  - 缺省 `format = csv`（沿用同步接口默认值）。
- `scope` 仅用于展示与校验：`filtered`（当前筛选）或 `company`（整个企业，仅 external、`company_id > 0` 且未带 `type`）。不合法的组合（如 `scope=company` 且 `unassigned`）返回 400。
- **intranet / cloud**：把当前 handler 里的内联解析抽成 `parseAssetPlaneExportParams(q url.Values) (db.AssetPlaneFilter, format, error)` + 复用 `ownerScopeForRequest` 的解析（在 handler 内用请求 principal 解析 owner scope），`plane` 只允许这两个值；`type` 必须通过 `NormalizeAssetPlaneKind`。
- 权限：创建时按请求 principal 校验（`authorizeAssetPlaneScope`，`unassigned` 需要额外权限）；`owner_scope` 以解析结果快照进 `params`。
- `params` 结构（按 plane 二选一）：

  ```json
  {
    "plane": "external",
    "format": "csv",
    "scope": "filtered",
    "filter": { "...": "assetListQuery 的序列化快照，见下" },
    "display": { "company_id": 12, "company_name": "示例科技", "type": "root_domain", "unassigned": false }
  }
  ```

  ```json
  {
    "plane": "intranet",
    "format": "csv",
    "scope": "filtered",
    "filter": { "...": "assetPlaneExportJobFilter 的序列化快照" },
    "display": { "company_id": 12, "company_name": "示例科技", "type": "host" }
  }
  ```

  - `assetExportJobFilter`（新 DTO，放 server 包，带 `json:"snake_case"` 标签）镜像 `assetListQuery` 的字段：`typ, quality, dsl, task_id, company_id, unassigned, sort, priority_band, scored, tag, archived, freshness, relation_kind, has_relation`；`types []string` 单独保留用于 xlsx 工作表选择。`assetListQuery` 目前是未导出字段的私有结构，不能直接 `json.Marshal`；配套 `toAssetListQuery()` / `fromAssetListQuery()` 双向转换并做圆桌测试。
  - `assetPlaneExportJobFilter`（新 DTO）镜像 `db.AssetPlaneFilter`（`db.AssetPlaneFilter` 没有 json 标签，直接序列化会得到大写字段名，不适合做持久化契约）：`owner (db.AssetOwnerScope), type, q, join_state, domain, facet_a, facet_b, source, tag, missing, operating_system, workgroup_name, hostname, fqdn, missing_fields, ip, tenant_id, service_provider, cloud_environment, sync_status, archived, freshness, relation_kind, has_relation, sort, order`（不含 `Limit / Offset / RefID`，由导出分页固定提供）。
- 响应：`202` + 任务对象（`kind = "assets"`）。
- runner 按 `plane` 选择生成器：`external` 用 `buildAssetsExport`；`intranet|cloud` 用 `buildAssetPlaneExport`。
- 平面 CSV 按 tab 决定形状：`type` 为单个 kind → 单个 `.csv`；`type` 为空 / `all` / `overview` → `.zip`，内含每个 `AssetPlaneKinds(plane)` 一个 CSV（`assets-<plane>-<kind>.csv`，空 kind 仅表头）；各行按 2.5 输出完整顶层字段、结构化值与 `attrs_extra_json`。XLSX 维持按类型分 sheet + Summary，并使用同一字段 schema。
- `meta`：`total_count`、`exported_count`、`truncated`（xlsx 上限 100000，csv/json 上限 200000）；资产导出带 `field_schema = "asset_export_v2"`。

### 7.3 修改：`GET /api/export-jobs`

查询参数：`limit`（默认 20，最大 100，保持）、`kind`（可选，多值逗号分隔或省略表示全部）、`status`（可选：`active` = queued/running；`finished` = succeeded/failed/cancelled；不传 = 全部）。

响应：

```json
{
  "items": [ { "id": 1, "kind": "assets", "format": "xlsx", "status": "running", "progress": 42, "stage": "building workbook", "params": {}, "meta": {} } ],
  "unread": 2
}
```

- `items` 仅当前用户；按 `created_at DESC, id DESC`；不加载 `result`。
- `unread` = 当前用户 `status IN ('succeeded','failed') AND acknowledged_at IS NULL` 的条数（精确计数，不受 limit 截断影响）。
- 兼容：`kind=findings` 仍可用；不传 `kind` 现在返回所有类型（漏洞页需改成显式传或接受全部）。

### 7.4 修改 / 新增：单任务接口

| 方法与路径 | 行为 |
| --- | --- |
| `GET /api/export-jobs/{id}` | 归属校验后返回任务（无 `result`） |
| `GET /api/export-jobs/{id}/download` | 归属校验；仅 `succeeded`；返回 `result` 与提交时保存的 `filename / content_type`（已存在的过期任务清理后 404） |
| `POST /api/export-jobs/{id}/cancel` | 归属校验；`perm.Operate`；`queued/running → cancelled`；对已 `cancelled` 幂等 |
| `POST /api/export-jobs/{id}/retry` | 归属校验；仅 `failed/cancelled` 可重试；按旧任务 `kind` 复制 `format / params` 新建 `queued` 行，`owner_user_id` 记录重试人；返回 `202` + 新任务对象，由 worker 自动认领执行 |
| `POST /api/export-jobs/ack` | 新增。body `{ "ids": [1,2] }` 或 `{}`（`ids` 省略 = 当前用户全部已完成未读）；把当前用户 `succeeded/failed` 且 `acknowledged_at IS NULL` 的行写 `acknowledged_at = now()`；返回 `{ "acknowledged": n }` |

路由注册加入 `server/server.go`，并在 `server/routes_test.go` 的 `TestRepresentativeRouteCapabilities` 补：

- `POST /api/export-jobs/company-assets` → `perm.View`
- `POST /api/export-jobs/assets` → `perm.View`
- `POST /api/export-jobs/ack` → `perm.View`

### 7.5 修改：`POST /api/export-jobs/findings`

- 请求 / 响应不变（`format`、`scope`、`filters`、`ids`），仍返回 202。
- 不再在 handler 内 `go runFindingExportJob`；入队后由 worker 的 findings 车道执行。
- runner 按 6.3 补上进度与心跳，长任务不再被误判失联。

## 8. 导出生成器重构

目标：同步出口与后台 runner 共用同一份生成逻辑，避免两套代码分叉。生成器接受 `io.Writer` 与进度回调，返回结果元数据与错误，不直接操作 `http.ResponseWriter`。

### 8.1 通用约定

```go
type exportBuildMeta struct {
    TotalCount    int            `json:"total_count"`
    ExportedCount int            `json:"exported_count"`
    Truncated     bool           `json:"truncated"`
    Planes        map[string]int `json:"planes,omitempty"`
    FieldSchema   string         `json:"field_schema,omitempty"`
}

type exportProgressFunc func(done, total int) error
```

- builder 签名统一为 `func(ctx context.Context, w io.Writer, ... , progress exportProgressFunc) (exportBuildMeta, error)`；先统计总数（同步 handler 可在写 body 前据此设置 `Content-Type / Content-Disposition / X-Suncrow-Truncated`），再写数据，结束后返回 meta。
- 每页 / 每个工作表切换调用 `progress`，返回错误立即中止。
- 错误统一返回给调用方；不再在写响应后静默 `return`。
- 文件名统一按 2.4 规范，由单一 helper（如 `exportFilename(spec)`）计算并在 `Succeed` / 同步响应头中复用，不再由各 handler 各自拼字符串。示例：`suncrow-assets-company-12-root_domain-<stamp>.csv`、`suncrow-assets-company-12-<stamp>.zip`、`suncrow-company-12-assets-<stamp>.zip`、`suncrow-findings-<stamp>.csv`。
- 新增单一字段契约层（如 `server/asset_export_schema.go`）：`assetExportRecord` 保留完整规范记录；字段注册表声明唯一列名、稳定列顺序、标量 / JSON 编码、表格文本安全类型和派生值来源；`projectAssetExportRow(record, schema)` 同时服务 CSV 与 XLSX，JSON 直接序列化同一记录。CSV / XLSX 不允许再各写一份 `[]string` 映射，也不允许在 writer 内各自决定转义。资源平面把所有未成列或与顶层撞名的 `Attrs` 与未知顶层字段分别收进 `attrs_extra_json` / `additional_json`；外网 schema 必须覆盖 `db.Asset` 全部 JSON 字段，运行时未知键同样进入 `additional_json`。已发布版本的字段归类不得移动，见 2.5。
- 资产 exporter 返回 `exportBuildMeta` 时写入 `field_schema: "asset_export_v2"`；同步响应与任务下载响应都带 `X-Suncrow-Field-Schema`，XLSX Summary 写同一版本。对结构化字段统一用紧凑 JSON 编码：CSV 交给 `encoding/csv` 做引号与换行转义，XLSX 以文本单元格写入，JSON 保留原生类型；不要经默认 `map[string]any` 解 JSON。XLSX 单格超过 32,767 字符时返回 `ErrXLSXCellTooLarge` 并说明改用 CSV / JSON，禁止截断。

### 8.2 企业资产导出（`server/company_asset_export.go`）

- 抽出 `buildCompanyAssetsXLSX(ctx, w io.Writer, companyID int64, scope companyAssetExportScope, progress exportProgressFunc) (exportBuildMeta, error)` 与 `buildCompanyAssetsZIP(...)`；现有 `exportCompanyAssetsXLSX / exportCompanyAssetsZIP` 改为薄封装：设置响应头（文件名按 2.4）+ 调 builder + 记录日志。同步和异步共用同一套 builder。
- 先分别统计三平面总数（现有 `companyExportPlaneTotal` 与 `state.total`），得到 `grandTotal`，累计 `written` 上报进度（10% → 90%）。
- `xlsx`：`excelize.StreamWriter` 逻辑不变；写临时文件后返回（runner）或直接写响应（同步）。
- `csv`（ZIP）：`zip.NewWriter` 依次写 `assets-external.csv` / `assets-intranet.csv` / `assets-cloud.csv`（各自 UTF-8 BOM + 表头）；external 用 `QueryByCompanySorted` 分页并补齐身份、优先评分、归档等派生字段，经 `projectAssetExportRow` 写完整记录；intranet / cloud 用 `exp.NextPage` 的完整 `AssetPlaneItem` 经同一投影器写行。不得再调用只有 23 / 58 列的旧 `assetCSVRow` / `assetPlaneExportCSVRow`。每页调用 `progress`；200000 行上限按三平面累计，到达后停止并返回 `truncated=true, total_count=grandTotal, exported_count=written, planes={...}`。`zw.Create`、CSV 写入、`exp.NextPage` 等所有错误都要返回，不再在写响应后静默 `return`。
- `xlsx` 与 CSV 共用字段 schema 和值编码；企业整包同样导出完整字段，并统一写入 `field_schema=asset_export_v2`。
- `exp.Close()` / 文件 `Close` / `zw.Close()` 用 `defer` 并在返回前检查 `zw.Close()` 错误；`BeginAssetPlaneExport` 改用带 ctx 的版本（8.4）。

### 8.3 资产页外网导出（`server/assets.go`、`server/assets_xlsx.go`）

- 抽出：

  ```go
  func (s *Server) buildAssetsCSVJSON(ctx context.Context, w io.Writer, aq assetListQuery, format string, progress exportProgressFunc) (exportBuildMeta, error)
  func (s *Server) buildAssetsXLSX(ctx context.Context, w io.Writer, aq assetListQuery, typesRaw string, companyName string, progress exportProgressFunc) (exportBuildMeta, error)
  ```

- 现有 `exportAssets` 与 `exportAssetsXLSX` 的 handler 逻辑改为「解析参数 → 调 builder → 设置响应头」，保持 GET 路径、过滤语义与行上限不变；`server/assets_xlsx_export_api_test.go`、`server/asset_health_export_api_test.go`、`server/asset_views_api_test.go` 中只断言旧列数 / 旧拼接值的部分按 2.5 更新，其余回归必须继续通过。
- `csv` 单 tab（有 `type`）：UTF-8 BOM + 2.5 的完整稳定表头，每 500 行调用 `progress`、检查 `ctx.Err()`；行由规范记录经统一投影器生成。
- `csv` 多 tab（无 `type` 的跨类型 / 整个企业查询）：新增 `buildAssetsCSVZip(ctx, w, aq, types, progress)`：按类型集合（默认 `assetXLSXSheets` 的 6 类，`types` 可收窄）逐类把 `aq.typ` 设为该类型后分页查询，写出 `assets-external-<type>.csv`（UTF-8 BOM + 同一完整表头 + 投影后的行）；空类型写仅表头的 CSV；200000 行上限跨文件累计；ZIP 文件名按 2.4。
- 查询外网记录时先按当前过滤范围分页取出 `db.Asset` 全部字段，再补齐企业名、`AttachAssetPriorities`、`AttachArchiveInfo` 等导出需要的派生列；不能只补 CSV 而让 JSON 仍是旧字段集合。企业名在导出开始读一次 id / name 映射（企业导出已有同一个名字，不重复查）；`asset_refs -> asset_owner_scopes` 归属按每页 id 用 `ANY($1)` 批量查或直接 join，跨企业导出不得按资产行 N+1 查询。企业无归属时 `company_id / company_name` 为空且 `unassigned=true`。
- `json`：从同一条规范记录生成，保留数组 / 对象 / 数字 / 布尔的原生类型，并包含 `company_name` 与已补齐的派生字段；分页循环里每 500 行调用 `progress`、检查 `ctx.Err()`，单个数组文件的行为不变。
- `xlsx`：`types` 选择工作表、Summary 表、样式、列宽、冻结窗格、AutoFilter 逻辑保留；列改为 2.5 的完整 schema，结构化值写文本。Summary 记录 `field_schema=asset_export_v2`；总数统计提前到写文件前（现有逻辑已先查 total），超长单元格按 8.1 明确失败。
- 截断语义：达到上限即停止写并返回 `truncated=true, total_count=grandTotal, exported_count=written`；同步 GET 仍用 `X-Suncrow-Truncated` 响应头。

### 8.4 资产平面导出（`server/asset_plane_export.go`、`db/asset_plane_export.go`）

- `db.AssetPlaneExporter` 增加可取消入口：

  ```go
  func (s *AssetPlaneStore) BeginAssetPlaneExportContext(ctx context.Context, filter AssetPlaneFilter, pageSize int) (*AssetPlaneExporter, error)
  ```

  内部 `BeginTx(ctx, ...)`、计数与 `NextPage` 的查询都使用该 ctx；保留原 `BeginAssetPlaneExport` 作为 `context.Background()` 的兼容包装。`Close` 不变（rollback 释放 snapshot）。
- 抽 `parseAssetPlaneExportParams(q url.Values) (db.AssetPlaneFilter, format, error)`（把当前 handler 的内联解析整理出来，`parseAssetRelationFilterQuery(r)` 改为按 `url.Values` 解析的版本供复用）。
- 抽出 `buildAssetPlaneExport(ctx, w, store, filter, format, progress) (exportBuildMeta, error)` 与 `buildAssetPlaneXLSX(...)`；现有 handler 变薄封装。
- CSV / XLSX / JSON 都从完整 `AssetPlaneItem` 生成：顶层补齐 `subtype`、`screenshot_artifact_id`、`archived_at / archived_by / archive_reason`；数组字段改为 JSON 文本而不是 `;` 拼接；`Attrs` 除现有易读明细列与新提升的页面常用列外，其余键值原样写入 `attrs_extra_json`。三种格式都执行同一覆盖不变量，不能再用固定 39 键白名单过滤 `Attrs`。
- 在 `db/asset_plane_export.go` 定义导出专用的完整行（可内嵌 `AssetPlaneItem` 再附带归属上下文和原始 `attrs` 数据），不要为了导出把 `company_id / company_name` 等列塞进所有列表接口的 `AssetPlaneItem`。`NextPage` 改用该导出行；`Attrs` 若来自现有 `decodeJSONMap` 会丢失嵌套数字精度，导出路径需单独 `UseNumber` / 原始 JSON 解码。
- 平面导出在 SQL union 外侧保留 `q.owner_scope_id`，在同一个 REPEATABLE READ 导出事务内 LEFT JOIN `asset_owner_scopes / companies`，生成导出专用的归属列（`owner_scope_id / owner_scope_kind / company_id / company_name / unassigned`）。不要用 `AssetPlaneItem.Scope` 填充企业名，也不要在分页循环里逐行查企业；允许未归属和已删除企业留下可空的企业名，但必须保留 id。
- CSV：`type` 为单个 kind → 单个 `.csv`；`type` 为空 / `all` / `overview` → `zip.NewWriter` 写 `assets-<plane>-<kind>.csv`（顺序同 `AssetPlaneKinds`，每个 kind 各自 `BeginAssetPlaneExportContext`，空 kind 仅表头，行数上限 200000 跨 kind 累计）；所有文件使用同一完整 schema。
- 分页每页调用 `progress`，取消时提前 `defer exp.Close()` 释放 REPEATABLE READ 事务。
- 注意：每个 sheet / kind 的 `type` 过滤不同，本来就需要各自查询；现有 `exportAssetPlaneXLSX` 会把每个 sheet 的 exporter 同时保持到写完。重构改为**先算各 kind total（打开-计数-关闭），再按 sheet / kind 顺序打开 exporter、写完即 `Close`**，任一时刻只持有一个快照事务，降低连接与 vacuum 压力；XLSX 与 CSV ZIP 都按这个方式。
- 平面 JSON 记录除原基础字段外保留完整 `attrs` 原生对象，并补齐全顶层字段；原有白名单键仍可在顶层出现以兼容旧读取方，但字段集合以完整记录为准，不再把白名单当作过滤条件。

## 9. 前端设计

### 9.1 类型与 API（`web/src/lib/types.ts`、`web/src/lib/api.ts`）

- `ExportJob.kind` 类型收紧为 `"findings" | "company_assets" | "assets" | (string & {})`；新增：

  ```ts
  export interface ExportJobMeta {
    total_count?: number;
    exported_count?: number;
    truncated?: boolean;
    planes?: Record<string, number>;
    field_schema?: "asset_export_v2" | (string & {});
  }
  export interface ExportJob {
    // ...existing
    params?: Record<string, unknown>;
    meta?: ExportJobMeta;
    acknowledged_at?: string | null;
  }
  ```

- API：
  - `exportJobs(opts?: { limit?: number; kind?: string; status?: "active" | "finished" })` → `{ items, unread }`；不再硬编码 `kind=findings`。
  - `startCompanyAssetExport({ companyId, format })` → `POST /export-jobs/company-assets`。
  - `startAssetExport({ plane, format, scope?, query })` → `POST /export-jobs/assets`（`query` 用 `URLSearchParams` 生成同名字符串键值）。
  - `acknowledgeExportJobs(ids?: number[])` → `POST /export-jobs/ack`。
  - 保留 `exportJob / cancelExportJob / retryExportJob / downloadExportJob`；`downloadExportJob` 从 `Content-Disposition` 取文件名（已有）。

### 9.2 `ExportJobsProvider`

位置：新建 `web/src/providers/export-jobs-provider.tsx`（或 `web/src/components/export-jobs-provider.tsx`，与 `mention-status-provider` 同层），在 `web/src/app/(main)/layout.tsx` 的 `AuthProvider` 内、`MainContent` 外挂载，整个主区域共享一个实例。

职责：

- 状态：`jobs`（最近 30 条）、`unread`、`loading`、`error`、`refreshing`；暴露 `refresh()`、`submit` 相关的本地更新辅助（`upsertJob(job)`）、`cancel`、`retry`、`download`、`acknowledge(ids?)`、`markAllRead()`。
- 轮询（使用 `setVisibleInterval` 满足页面不可见暂停 + 防并发重入）：
  - 存在 `queued/running` 任务：每 2 秒拉取一次；
  - 没有活动任务：每 20 秒拉取一次（用于铃铛发现别的标签页 / 设备提交的任务）；
  - `window` 的 `focus` 事件立即刷新一次；
  - 创建 / 重试 / 取消成功后立即刷新；
  - 拉取期间保留上一次数据，不闪空白；失败时指数退避（2s → 20s 上限），恢复后归位。
- 下载：`download(job)` 调用 API，成功后若未读则顺手 `acknowledge([job.id])`；不自动下载，必须用户点击（与旧漏洞导出的自动下载不同，文档与 toast 明确）。
- 轮询失败不弹全局 toast（避免离线时刷屏）；铃铛区域展示离线/重试状态即可；显式操作失败仍 toast。

### 9.3 右上角铃铛

- 新增 `web/src/app/(main)/_components/notification-bell.tsx`：组合现有安全提醒与导出通知，替换 `main-content.tsx` 中的 `<TargetGatePostureBell />`。
- 现有 `useTargetGatePosture` 与告警构造从 `target-gate-posture-banner.tsx` 导出复用（或把逻辑抽到同目录 `use-target-gate-posture.ts`）；`TargetGatePostureBell` 可保留但不再挂载，`TargetGatePostureBanner` 不动。
- 铃铛**始终渲染**（修复 loading 时 `return null` 的问题）。
- 角标：`visibleSecurityAlerts.length + unread`；`> 9` 显示 `9+`。颜色：有安全提醒用琥珀色（现状），仅导出未读时用主色 / 蓝色系 token；两者都无则 muted。
- 弹层（Popover，沿用现有宽度与风格，主题 token 适配全部 11 套主题）：
  - 顶栏：`通知` + 副标题 `N 条未读`；右侧 `全部已读`（调 `acknowledge()`）。
  - 「安全提醒」分组：沿用现有卡片、清除 / 恢复逻辑（localStorage 文案保留）。
  - 「导出任务」分组：
    - 有 `queued/running`：显示最多 3 条进行中，含进度条 + 本地化阶段，底部「查看全部导出记录」；
    - 最近完成 / 失败（按 `finished_at` 倒序，最多 3 条，未读高亮）：成功项显示「企业「示例科技」资产导出已完成 · 12,345 条」(kind=company_assets) / 「外网资产导出已完成 · XLSX · 12,345 条」(kind=assets) / 「漏洞报告导出已完成」(kind=findings)，右侧下载按钮；失败项显示错误摘要 + 重试按钮；截断项带警告徽标「已截断：导出 100,000 / 共 120,000」。
  - 底部固定链接：`查看全部导出记录` → `/profile#exports`。
  - 空态：安全提醒空态与导出空态各自显示，不互相遮挡。
- 已读时机：点击单条导出项的下载 / 重试不算「已读」全部；打开弹层不自动清空；用户点「全部已读」或对某一项点对勾 / 下载时 ack 对应 id。明确为显式操作，避免误清。

### 9.4 账户设置页「导出记录」

- 新增 `web/src/app/(main)/profile/_components/export-history.tsx`，在 `profile/page.tsx` 的登录设备卡片之后插入 `<ExportHistoryCard />`，容器带 `id="exports"`；页面加载时若 `location.hash === "#exports"` 则 `scrollIntoView`（静态导出下 `window` 可用后执行）。
- 头部：标题「导出记录」+ 说明「导出在后台执行，完成后会在这里保留 7 天」+ 右侧刷新按钮 + 如有活动任务显示「N 个进行中」。
- 筛选：全部 / 进行中 / 已完成 / 失败（客户端基于 provider 的 `jobs` 过滤；「进行中」= queued + running；「失败」= failed + cancelled）。
- 列表（桌面端表格 / 移动端堆叠卡片，二选一实现时保持响应式）：

| 列 | 内容 |
| --- | --- |
| 类型 | 图标 + 本地化名称（漏洞报告 / 企业资产 / 外网资产 / 内网资产 / 云资产） |
| 目标与范围 | 企业名（来自 `params.display.company_name`）；`当前筛选` / `整个企业`；类型 / 平面标签；漏洞任务显示 scope（全部 / 当前筛选 / 所选 N 条） |
| 格式 | xlsx / csv / json / md / md-zip（大写徽标） |
| 状态 | 徽标 + 图标，语义色（queued 灰、running 主色、succeeded 绿、failed 红、cancelled 灰） |
| 进度 | 仅活动任务：`Progress` 进度条 + 本地化阶段 + 百分比 |
| 时间 | 创建时间；完成时间（tooltip 或次行）；运行中可显示已用时（由 started_at 计算，仅在前端 tick） |
| 结果 | 成功：条数 / 截断警告「已截断，导出 N / 共 M」；失败：错误摘要（可展开完整 error） |
| 操作 | 进行中：取消；成功：下载；失败 / 取消：重试（按任务 kind 自动）；`acknowledged` 不影响记录展示 |

- 空状态：区分「还没有导出记录」与「当前筛选下没有记录」。
- 保留期提示：「导出的文件保留 7 天，过期后自动清理，可重新发起导出」。
- 状态 / 阶段文案映射：server 侧 `stage` 使用稳定 code（`starting`, `loading data`, `building workbook`, `packaging`, `ready`, `failed`, `cancelled`），前端 `stageLabel(stage)` 映射到 `t(...)`，未知 code 原样显示；不再把英文 stage 直接拼进进度文案（现状是 `${job.progress}% · ${job.stage}`）。

### 9.5 各导出入口切换

| 文件 | 现状 | 改为 |
| --- | --- | --- |
| `web/src/app/(main)/function/companies/page.tsx` 的 `CompanyExportDialog` | `await api.exportCompanyAssets` 后手动下载；`COMPANY_EXPORT_FORMATS` 的 CSV 项写 `Export CSV (ZIP)` / `One CSV per plane, packed into a ZIP archive` | `await api.startCompanyAssetExport({companyId, format})` → 成功后关闭弹窗，toast「已加入后台导出」带 action「查看进度」→ 跳 `/profile#exports`；`exporting` 只覆盖请求提交阶段；截断提示继续展示（基于 `company.asset_count` 与上限）。企业整包 CSV 仍是 ZIP，CSV 选项文案保持 `Export CSV (ZIP)` / `One CSV per plane, packed into a ZIP archive` 不变 |
| `web/src/app/(main)/function/companies/detail/_components/company-asset-snapshots.tsx` | 同步导出；按钮文案 `Export CSV (ZIP)`（约 556 行） | 同企业卡片改为入队；保留 `Export CSV (ZIP)` 按钮文案（形态不变），成功提示改「已加入后台导出」 |
| `web/src/app/(main)/function/assets/page.tsx`（主导出弹窗，约 2088 行） | `api.exportAssets` 同步下载 + toast；CSV 子标题固定 `.csv · UTF-8 BOM` | 组装 `query` 后 `api.startAssetExport({plane:"external", format, scope, query})`；提交成功即关弹窗 + toast；截断提示保留；不再需要搬运 blob。CSV 子标题随范围动态：`当前视图` → `.csv · UTF-8 BOM`；`整个企业 / overview / families` → `.zip · one CSV per tab`（弹窗内明确「多 tab 时每类一个 CSV，打包 ZIP」） |
| `web/src/app/(main)/function/assets/_components/asset-plane-panel.tsx`（约 2027 行弹窗） | `api.assetPlaneExport` 同步下载；`planeText` 提示；CSV 固定单文件 | `api.startAssetExport({plane, format, scope:"filtered", query: {...现有参数}})`；把该弹窗与成功 / 失败 toast 的 `planeText` 文案迁移为 `t()`（i18n 校验器可覆盖）。CSV 提示随 `effectiveType` 动态：单类型 → `.csv`；`overview` / 全部类型 → `.zip · one CSV per type` |
| `web/src/app/(main)/function/findings/page.tsx` | ≤500 同步；>500 异步 + 完成后自动下载 + 弹窗内任务列表 | 全部走 `api.startFindingExport`；删除 500 阈值分支与 `activeExportJobID` 自动下载 / 轮询；移除弹窗内「最近的后台导出」区块，改为一行链接「查看导出记录 →」；`doExport` 成功后关弹窗并 toast「已加入后台导出」 |

所有资产导出弹窗都增加同一段简短说明，避免用户把列表列数当成导出列数：**导出包含资产的完整字段，不只当前可见列；关系 / 观察明细不展开，截图只包含附件元数据；CSV 文本可能为表格公式安全做转义，XLSX 以及提供的 JSON 保留原值；字段契约版本为 `asset_export_v2`。** 文案走 `t()`，不把版本号硬编码成中文。

提交反馈统一：成功 toast 用 `sonner` 的 action 形式：

```ts
toast.success(t("Export added to background"), {
  description: t("You will be notified in the bell when it finishes."),
  action: { label: t("View progress"), onClick: () => router.push("/profile#exports") },
});
```

注意：`exporting` 状态只应禁用按钮直到 202 返回（通常 < 1s），不等待文件生成。

### 9.6 国际化

- 新增 key 全部同时写入 `web/src/i18n/locales/zh-CN.json`、`fr.json`、`pt-BR.json`、`tr.json`、`vi.json`；英文即 key，`en` 回退。
- zh-CN 必须给真实中文（导出记录、通知、导出任务、进行中、已完成、失败、已取消、已加入后台导出、查看进度、查看全部导出记录、全部已读、已截断…、全部 / 当前筛选 / 整个企业、外网 / 内网 / 云资产、漏洞报告、类型、格式、状态、进度、创建时间、完成时间、保留 7 天提示、完整字段说明、截图仅元数据、CSV 安全转义说明、各阶段名称等）。其它四语至少补齐同 key 条目（允许先保留英文占位，遵循仓库现状）。
- 动态 key 用 `as const` / `satisfies` 的表（如阶段映射），让 `node scripts/check-i18n.mjs` 能检查到；避免继续扩大 `planeText`。
- 验证：`npm run test:i18n`（或 `node scripts/check-i18n.mjs`）。

### 9.7 Mock（Vercel 演示）

- 在 `web/src/lib/mock/handler.ts` 增加 `/export-jobs` 的 mock 路由：`GET /api/export-jobs`、`POST /api/export-jobs/{findings|company-assets|assets}`、`GET /{id}`、`GET /{id}/download`、`POST /{id}/cancel|retry`、`POST /api/export-jobs/ack`。
- mock 任务在内存中按时间推进状态（queued → running 进度 25/60/100 → succeeded），预置 2–3 条假记录（假企业名、假数量），让演示站能展示铃铛未读、进度条、导出记录列表与下载（下载返回小的假文件）。
- 所有截图 / 演示数据只用假数据。

## 10. 兼容性与数据迁移

- 旧同步导出接口全部保留：`GET /api/companies/{id}/assets/export`、`GET /api/assets/export`、`GET /api/asset-planes/{plane}/items/export`、`GET /api/exploration/findings/export`；前端不再用它们产出下载。**有意的输出变更**（都是统一 2.3 / 2.4 的结果）：
  1. `GET /api/assets/export?format=csv` 在无 `type` 的企业 / 跨类型查询下：由单个扁平 CSV 改为 `.zip`（每资产类型一个 CSV）；有 `type` 的单 tab 请求仍返回单个 CSV。`Content-Type` 变 `application/zip`，文件名按 2.4。
  2. `GET /api/asset-planes/{plane}/items/export?format=csv` 在 `type` 为空 / `all` / `overview` 时：由单个 CSV 改为 `.zip`（每 kind 一个 CSV）；单 kind 仍返回单个 CSV。
  3. 企业整包 `GET /api/companies/{id}/assets/export?format=csv` **保持 ZIP**（`assets-external.csv` / `assets-intranet.csv` / `assets-cloud.csv`），仅文件名改为 `suncrow-company-<id>-assets-<stamp>.zip`；xlsx 同样按 2.4 改文件名。
  4. 各导出文件名按 2.4 统一（findings 也加 `suncrow-` 前缀）；`server/company_asset_snapshots_test.go` 的文件名断言、`server/assets_xlsx_export_api_test.go` / `server/asset_batch_api_test.go` / `server/asset_views_api_test.go` 中相关 CSV 断言随新行为更新。
  5. 资产导出字段按 2.5 补全：原 CSV / XLSX 列名和相对顺序保留为前缀，新字段追加在后；数组与对象列从分隔文本或缺失改为 JSON 文本，JSON 导出仍是全键原生结构并新增企业归属字段。下载方按 `meta.field_schema=asset_export_v2` 识别这一字段契约，不能假设旧 CSV 中 `technologies` 仍是 `;` 拼接，也不能假设平面的 `attrs` 已完整平铺为顶层列。CSV 文本可能带公式安全转义，需要逐字原值时优先读 JSON，或读不做改写、也不执行公式的 XLSX 字符串。
- 旧 `export_jobs` 行（kind=findings）：`params` 结构不变，runner 继续支持；`owner_user_id` 迁移时按 `users.username = created_by` 回填；无法回填的行靠 `created_by = 当前用户名` 兼容读取。
- `GET /api/export-jobs` 的响应新增 `unread` 和任务新字段（`meta`、`acknowledged_at`），向后兼容；`kind` 省略时从“所有 kind”开始（此前实际也是省略即所有 kind，仅前端硬编码了 findings）。
- `Retry` 现在派发给 worker：原先同步在 handler 里 `go` 启动，现改为插入新 `queued` 行并立即返回 202；旧任务详情调用方无需改动。
- `db.ExportJobStore.Retry` / `Cancel` 等方法签名增加 owner 参数属于内部 API 变更，调用点只有 `server/finding_export_jobs.go` 与测试。
- 迁移不可回滚数据层面无破坏：新增列均可空或有默认值。

## 11. 文件改动清单（预计）

后端：

- `db/migrations/0166_export_jobs_async.sql`（新增）
- `db/export_jobs.go`：结构体字段、owner 谓词、`Claim`、`Heartbeat`、`Succeed(meta)`、`RequeueStaleRunning`、`CleanupFinished`、`Acknowledge`、`UnreadCount`、`GetForOwner`、`ListForOwner`、带归属的 `Cancel` / `Retry`
- `db/asset_plane_export.go`：`BeginAssetPlaneExportContext`，`NextPage` 使用 ctx；导出专用完整行、归属上下文关联、无损 `attrs` 解码
- `db/assets.go`：为导出补齐按 id 批量读取 owner scope / company name 或直接 join 的入口；不改列表扫描的现有 API 语义
- `server/export_jobs_worker.go`（新增）：`export-job-worker` 循环、两车道、分发、心跳协程、sweeper
- `server/finding_export_jobs.go`：handler 改为入队；所有权校验；`ack` handler；按 kind 分发 runner（runner 可移到独立文件）
- `server/company_asset_export.go`：抽出 XLSX / ZIP builder，支持 `io.Writer` + progress + ctx；错误返回；`exportCompanyAssetsZIP` 保持 ZIP（每平面一个 CSV）；文件名按 2.4
- `server/assets.go`、`server/assets_xlsx.go`：抽出外网导出 builder（含 CSV 多 tab ZIP：`buildAssetsCSVZip`）、新增 job 参数 DTO 与转换；文件名 helper
- `server/asset_plane_export.go`：抽出平面解析 + builder（单 kind CSV / 全部 kind CSV ZIP）、ctx 取消、逐 kind 顺序打开快照
- `server/asset_export_schema.go`（新增）：外网 / 平面的稳定字段 schema、完整规范记录、JSON 值编码、派生字段清单，以及 CSV / XLSX 共用投影器
- `server/export_jobs_assets.go`（新增）：`POST /api/export-jobs/assets`、`POST /api/export-jobs/company-assets` 的参数解析、校验、params 序列化
- `server/server.go`：新路由 + `addSingletonRole("export-job-worker", ...)`
- `server/routes_test.go`：新增路由权限断言
- 测试：`db/export_jobs_pg_test.go` 扩展；`server/export_jobs_api_test.go`、`server/export_jobs_worker_test.go`（新增）；`server/asset_export_jobs_test.go`（同步 / 异步 parity、多 tab CSV → ZIP）；`server/asset_export_schema_test.go`（新增，覆盖全字段、编码往返、反射守护）；`server/company_asset_snapshots_test.go` 更新文件名与字段契约断言（ZIP 形态断言保留）

前端：

- `web/src/lib/types.ts`：`ExportJob` 补 `params / meta / acknowledged_at`
- `web/src/lib/api.ts`：通用 `exportJobs`、`startCompanyAssetExport`、`startAssetExport`、`acknowledgeExportJobs`
- `web/src/providers/export-jobs-provider.tsx`（新增）
- `web/src/app/(main)/layout.tsx`：挂载 Provider
- `web/src/app/(main)/_components/notification-bell.tsx`（新增）、`main-content.tsx`（替换铃铛）、`target-gate-posture-banner.tsx`（导出 posture hook / 告警构造，保留 banner）
- `web/src/app/(main)/profile/_components/export-history.tsx`（新增）、`profile/page.tsx`（插入卡片 + hash 滚动）
- `web/src/app/(main)/function/companies/page.tsx`、`companies/detail/_components/company-asset-snapshots.tsx`
- `web/src/app/(main)/function/assets/page.tsx`、`assets/_components/asset-plane-panel.tsx`
- `web/src/app/(main)/function/findings/page.tsx`：去掉 ≤500 同步分支、自动下载与弹窗内任务列表
- `web/src/i18n/locales/{zh-CN,fr,pt-BR,tr,vi}.json`
- `web/src/lib/mock/handler.ts`、`web/src/lib/mock/data.ts`（导出任务 mock）

文档：

- 本文件；`docs/README.md` 与 `docs/README.zh-CN.md` 增加索引条目；实施完成后把状态改为「已实施」并补实际落地差异。

## 12. 分阶段实施计划

### 阶段 0：任务底座与安全修复（独立可交付）

1. 迁移 0166；扩展 `db.ExportJobStore`（归属、Claim、Heartbeat、Succeed(meta)、RequeueStaleRunning、CleanupFinished、Acknowledge、UnreadCount）。
2. `export-job-worker` 注册为 singleton role，findings runner 迁移进去；handler 不再 `go`。
3. 所有任务接口加归属校验；`GET /api/export-jobs` 支持 `kind` 可选、`status` 过滤并返回 `unread`；新增 `POST /api/export-jobs/ack`。
4. 补 DB / server 测试；现有 findings 前端保持可用（`exportJobs` 调用改为显式传 `kind=findings` 或接受全部类型）。

验收：重启进程后 `queued` 任务自动执行；`kill` 运行中的进程后，新 leader 90 秒内重排一次并完成；他人任务 id 读取 / 下载 / 取消 / 重试一律 404；`Succeed` 结果带 `meta`。

### 阶段 1：企业资产导出异步化 + 通知 + 记录页

1. 抽出企业导出 builder（XLSX / ZIP 两套，CSV ZIP 每平面一个 CSV，**形态保持不变**）；新增 `POST /api/export-jobs/company-assets` + runner；同步接口切到同一个 builder 并应用 2.4 文件名，更新公司导出测试的文件名断言。
2. `ExportJobsProvider`、`NotificationBell`、`/profile` 导出记录卡片、i18n、mock。
3. 企业卡片和详情两处导出改为入队；漏洞页删除 ≤500 同步路径并接入统一的「已加入后台导出」反馈。

验收：企业和详情导出立即返回；完成时铃铛未读出现；记录页可下载 / 重试 / 取消；已读跨刷新保留；截断提示准确。

### 阶段 2：资产页（外网 + 平面）异步化

1. 外网导出 builder（单 tab CSV / 多 tab CSV ZIP / JSON / XLSX）+ 参数快照 DTO；平面导出 builder（单 kind CSV / 全部 kind CSV ZIP）+ ctx snapshot。
2. 新增 `POST /api/export-jobs/assets` + runner。
3. 资产页主导出弹窗、平面面板导出切换；CSV 子标题随范围 / 类型在 `.csv` 与 `.zip` 间动态切换；`planeText` 相关文案迁移到 `t()`。
4. parity 测试：同参数同步 GET 与任务 builder 输出一致（单文件 CSV 字节相等；ZIP 逐条目比对 CSV 字节与条目名；JSON 解析后相等；XLSX sheet 名、表头、抽样行、行数一致）。

验收：四个导出入口均不再等待下载；单 tab CSV 为单文件、企业范围 / 全部类型 CSV 为 ZIP（每 tab 一个 CSV）；资产导出在记录页显示平面 / 范围 / 格式 / 截断；取消在分页边界生效并释放快照事务。

### 阶段 3：清理与文档

1. 清理旧弹窗内任务列表 / 自动下载 / `activeExportJobID` 相关死代码与 i18n 残留 key（按 check-i18n 结果）。
2. 更新 `docs/README*.md` 索引；本文件状态改为「已实施」并记录与设计稿的差异。
3. 在 Kali 部署后手工走查（见 13.3）。

## 13. 测试与验收

### 13.1 后端

- `db`（PG 测试，Kali 上跑）：
  - 认领并发：两个 goroutine 同时 `Claim` 只拿到不同行（`SKIP LOCKED`）；
  - `RequeueStaleRunning`：`attempts=1` 的过期 running 变回 queued；`attempts=2` 变 failed；
  - `Acknowledge`：只影响自己的、只影响 succeeded/failed、幂等；`UnreadCount` 精确；
  - 归属谓词：owner_user_id 匹配 / 旧行 username 回退 / 他人不可见不可取消；
  - 7 天清理：worker 定时清理不依赖 Create；旧 `Create` 清理测试仍通过；
  - `Retry`：新行清空 meta/error/result，保留 kind/format/params，归属为重试人。
- `server`：
  - 创建接口：各 kind 的合法 / 非法参数（format、scope、plane、xlsx 的 type / company_id / types 规则、`company_id + unassigned` 互斥、dsl 校验、未知 kind 失败）；
  - 202 语义：不等待生成；未知 id / 他人 id 的 get / download / cancel / retry / ack 返回 404；
  - runner：fake 生成器验证 progress 节流、心跳续期（不因 >2 分钟无进度被误判）、取消中断（`errExportCancelled` 不写结果）、错误 → failed + 安全文案；
  - 截断：`meta.truncated / total_count / exported_count` 正确；超过结果上限 → failed；
  - CSV 打包规则：外网单 tab（有 `type`）→ 单个 `.csv`；外网无 `type` 的 company / 跨类型查询 → `.zip`，条目为 `assets-external-<type>.csv`（默认 6 个，`types` 可收窄，空类型仅表头，顺序同 `assetXLSXSheets`），各条目 UTF-8 BOM + 2.5 的完整稳定表头；平面单 kind → 单个 `.csv`；平面 `type` 为空 / `all` / `overview` → `.zip`，条目为 `assets-<plane>-<kind>.csv`（顺序同 `AssetPlaneKinds`）；企业整包 csv → `.zip`，条目 `assets-external.csv` / `assets-intranet.csv` / `assets-cloud.csv`（容器形态回归保持不变）；ZIP 合计行数 = `exported_count`，跨文件累计上限 200000；
  - 文件名：四种导出场景逐一匹配 2.4 模式（`suncrow-` 前缀、`{scope}`、`{type}/{kind}`、`YYYYMMDD-HHmmss`、扩展名 `.csv` / `.zip` 与容器一致），全部 ASCII；同步响应头 `Content-Disposition` 与任务 `filename` 一致；
  - 字段完整性（2.5）：用反射列出 `db.Asset`、`AssetPlaneItem` 与导出专用记录的全部 JSON 标签，断言每个字段都有明确 schema disposition（独立列、JSON 编码列或显式忽略，不允许无理由忽略）；给 `AssetPrioritySummary`、归档元数据、企业名加非空 fixture，验证导出前已 attach，并断言导出的企业 map 只批量加载一次。平面 fixture 同时包含顶层字段、已有白名单键、白名单外嵌套属性、数组中的逗号 / 引号 / 换行 / 中文、与顶层同名的 `Attrs.status`，断言 `显式列 + attrs_extra_json == 原始 Attrs`（同名键不能丢）、`顶层字段 + additional_json` 无缺口且所有列名唯一。再分别用企业范围和未归属范围 fixture 验证「跨企业时每行归属正确、`scope` 不被覆盖、unassigned 的 company 为空」；
  - 跨格式往返：同一 fixture 的 CSV 经 `encoding/csv` 读回并按 2.5 解开公式安全转义、XLSX 经 excelize 读回、JSON 经带 `UseNumber()` 的 decoder 读回后，按约定的空值规则归一化，规范记录深度相等；数组 / 对象在新 CSV / XLSX 中是合法 JSON 文本，CSV 内嵌换行不拆行，JSON 中仍是原生类型；结构化值内部的空字符串 / 空数组 / 空对象 / null 不被混同，标量 null 与空字符串在 CSV / XLSX 中按 2.5 统一为空单元格；另用 `9007199254740993` 等超 2^53 的顶层 id 与嵌套 `extra` / `attrs` 数值验证三种格式均不丢精度；
  - JSON 全键：给空字符串、nil slice、nil map、nil pointer 与零值字段，断言 v2 仍输出 schema 的全部键且类型正确，不能因 `omitempty` 消失；只允许有文档说明的派生字段使用 null / 空值；
  - schema 稳定性：旧 23 / 58 列的列名与相对顺序仍是前缀；新增列只能追加；已经归入 `attrs_extra_json` / `additional_json` 的旧键不能在同一版本被移到显式列；单 tab、多 tab ZIP、企业整包对同一资产使用同一列定义与相同值；`field_schema=asset_export_v2` 同时出现在任务 meta、下载响应头与 XLSX Summary；
  - 表格安全：文本字段覆盖 `=2+2`、前导空白后的 `+cmd`、`@SUM(...)`、原本以 `'` 开头的文本及 `'-looks-numeric` 等边界，CSV 中被可逆转义且解码后逐字还原、XLSX 读回仍是字符串且公式单元格为空、JSON 保持原字面值；真正的负数 / 数值类型不被加前缀；带逗号、引号、换行的正常文本不做多余改写；
  - 超长单元格：构造超过 32,767 字符的结构化值，XLSX 必须明确失败且不留下成功任务 / 截断文件，CSV 与 JSON 导出成功且内容完整；
  - parity：企业 xlsx / zip、外网单 tab csv / 企业范围 csv zip / json / xlsx、平面单 kind csv / 全部 kind csv zip / json / xlsx 的同步与异步输出一致（ZIP 逐条目名与字节比较；fake PG 或现有 fixture 模式参考 `assets_xlsx_export_api_test.go`、`asset_batch_api_test.go`、`company_asset_snapshots_test.go`，并按新行为更新其 CSV / 文件名断言）；
  - `routes_test.go` 新路由权限通过。
- `go build ./db ./server ./cmd/...`（Kali，本机无 Go 工具链）。

### 13.2 前端

- `cd web; npx tsc --noEmit --pretty false`、`npx biome check <改动文件>`、`node scripts/check-i18n.mjs`、`npm run test:i18n`。
- 纯函数单测（参考 `profile-view.test.mjs` 模式）：状态分组、`stageLabel` 映射、截断文案、轮询间隔选择（有活动任务 2s / 空闲 20s）、相对时间。
- `NEXT_PUBLIC_MOCK=1` 本地起 dev（headless Edge 截图，只用假数据）：
  - 铃铛：有进行中任务；有未读成功 / 失败；全部已读后角标消失；同时存在安全提醒；
  - `/profile#exports`：全部 / 进行中 / 已完成 / 失败筛选；进度条与阶段；空态；截断警告；
  - 资产页主导出弹窗、平面面板导出弹窗、企业卡片导出弹窗、漏洞导出弹窗：提交后 toast「已加入后台导出」+ 弹窗关闭。
- `NEXT_EXPORT=1 npx next build` 通过。

### 13.3 部署后人工走查（Kali）

1. 企业卡片导出 xlsx → 立即返回；铃铛出现进行中，完成后未读 +1；下载可打开，三表齐全，文件名 `suncrow-company-<id>-assets-<stamp>.xlsx`。
2. 企业卡片导出 CSV → 得到 `suncrow-company-<id>-assets-<stamp>.zip`，内含 `assets-external.csv` / `assets-intranet.csv` / `assets-cloud.csv`；企业详情按钮保持 `Export CSV (ZIP)`，结果一致。
3. 资产页外网：当前视图（单 tab）导出 CSV → 单个 `.csv`（文件名含 scope 与 type）；整个企业 / overview / families 导出 CSV → `.zip`（6 个 `assets-external-<type>.csv`，文件名 `suncrow-assets-<scope>-<stamp>.zip`）；记录页显示范围；切换筛选后任务说明不变（快照）；重试产生同参数新任务。
4. 平面（内网 / 云）：单类型 tab 导出 CSV → 单个 `.csv`；overview / 全部类型导出 CSV → `.zip`（每 kind 一个 CSV）；记录页显示平面；中途取消 → 状态变已取消、数据库无快照长事务。
5. 运行中重启 `suncrow` 容器 → 任务在 90 秒内自动重新排队并完成（或重试次数用尽后失败）。
6. 已读：点击「全部已读」后刷新 / 换浏览器登录，角标保持已清除。
7. 保留期：手动把某任务 `finished_at` 调到 8 天前，等 worker 清理后记录消失、下载 404。

## 14. 风险、取舍与后续

| 风险 / 取舍 | 说明 | 缓解 / 后续 |
| --- | --- | --- |
| 外网资产导出无快照隔离 | 现有 `queryAssetList` 分页每页独立查询，导出过程中写入会造成漏行或重行；异步化后执行时间可能更长，概率略增 | 本期沿用现有语义并在文档说明；后续可给 `AssetStore` 增加事务查询入口或 keyset 分页 |
| 平面导出长时间持 REPEATABLE READ 快照 | `BeginAssetPlaneExport` 整个导出周期持有只读事务，长导出会增加 PG 的 vacuum 压力 | 重任务并发限制 1；每页上报进度 / 取消及时 `Close`；后续按需改为可重复键集分页（按 ref_id 稳定排序，无需长事务） |
| CSV 多 tab = ZIP 的易用性取舍 | 选 CSV 导出「整个企业 / 全部类型」时需要先解压；换来的是每个 tab 列结构干净、与 XLSX 多 sheet 一一对应 | 弹窗在选中「整个企业 / 全部类型」时把子标题动态显示为 `.zip · one CSV per tab`，提交前就知道；单 tab 仍是直接可开的 `.csv` |
| 结果存 `BYTEA` 占 DB 空间与备份体积 | 大文件（大 xlsx、md-zip 等）可能几十 MB；7 天保留期内占用 | 256 MiB 上限保护、worker 定时清理、保留期提示；后续可演进到本地磁盘 / 对象存储，任务表只存引用 |
| worker 只在 leader 运行 | 多副本时 follower 不执行导出，leader 故障切换后由新 leader 接管 | 依赖现有 leader 机制（5 秒级重试）；测试中验证切换与重排 |
| 站内通知只在 Web 登录态可见 | 不发送邮件 / webhook；关闭页面后回来仍能在铃铛与记录页看到 | 与需求一致；后续如需可由 `notifier` 增加导出事件（不在本期） |
| 轮询请求量 | 有任务 2 秒一次、空闲 20 秒一次，每次最多 30 条轻量任务（不含 result） | 单机 / 小团队规模可忽略；数据量与频率均低 |
| 旧任务归属回填不完整 | 旧 `created_by` 无对应用户名（如测试 `tester`、或用户已改名）的行保留 `owner_user_id = NULL` | 读取时 username 回退；无法对应者仅管理员可见（本期不做跨用户视图） |
| 浏览器多标签重复轮询 | Provider 只在每个标签页各跑一份 | 只读轮询无害；ack / cancel / retry 均为幂等或有状态保护 |
| 静态导出站 | `next build` 为 static export，Provider 与 hash 滚动必须在客户端 `useEffect` 中进行 | 已按现有 `AuthProvider` / `localStorage` 模式设计；`document` 访问前判空 |
| 完整字段会扩大结果体积并带出敏感值 | 数组 / 对象改为 JSON 后同一行更长；`auth`、`extra` 可能含凭据或敏感配置，完整导出会原样进入 7 天保留的结果 | 重任务车道并发 1、结果上限与定时清理；下载只允许任务归属用户。脱敏策略如需变更，单独提供带权限和提示的显式选项，不静默删字段 |

## 15. 验收清单（Definition of Done）

- [ ] `export_jobs` 迁移 0166 上线；旧数据可用；7 天清理由 worker 定时执行
- [ ] `export-job-worker` 挂 singleton，按 kind 分发，两车道并发受限，重启可恢复
- [ ] 四个入口提交导出均返回 202 并立即给出「已加入后台导出」反馈，无同步等待
- [ ] CSV 打包统一：单 tab → 单个 `.csv`；整个企业 / 多 tab → `.zip`（每 tab 一个 CSV，外网 / 平面 / 企业整包一致）；同步接口、异步任务与弹窗提示一致
- [ ] 文件名统一按 2.4：`suncrow-<对象>-<范围>-<tab>-<UTC yyyyMMdd-HHmmss>.<ext>`，ZIP 内条目按约定命名；`Content-Disposition` 与任务 `filename` 一致
- [ ] 字段完整性按 2.5 落地：外网 62 个 `db.Asset` JSON 字段全部有去向；平面顶层字段完整、`Attrs` 未被白名单丢弃；复杂值跨格式无损；未知字段有 `additional_json` / `attrs_extra_json` 兜底；反射与往返测试守护并通过
- [ ] 归属完整：外网 / 平面都导出 owner scope、company id / name、unassigned；跨企业导出行归属正确、企业名批量加载；网络 `scope` 与企业归属不混用
- [ ] 字段 schema 的列名唯一、v2 归类冻结；JSON 全键输出；CSV 文本公式安全、XLSX 字符串安全、JSON 原值与三者一致性测试通过
- [ ] 所有单任务接口做归属校验，跨用户访问 404
- [ ] 生成长任务有心跳，不会被误判失败；取消能在分页边界中断并释放资源
- [ ] 铃铛显示未读，点开能看到导出任务并可下载 / 重试，全部已读跨设备持久化
- [ ] `/profile` 有导出记录：筛选、进度、阶段、时间、截断提示、取消 / 重试 / 下载
- [ ] 5 套字典补齐新 key，`check-i18n` / `test:i18n` / `tsc` / `biome` / `next build` 通过
- [ ] 同步导出 GET 接口与既有测试保持通过；sync ↔ job parity 测试通过
- [ ] mock 站可演示导出任务；文档索引更新，本文件状态更新
