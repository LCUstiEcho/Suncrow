# 资产入口优先级设计与当前实现

> 状态：已实现，评分规则仍为预览模型 `asset-priority-v2-preview`，画像模型为 `asset-profile-v1-preview`。第 10 节是尚未实现的下一阶段优化设计。
>
> 核对日期：2026-12-24。第 1–9 节按当前代码核对，描述“现在已经这样运行”的行为；第 10 节集中写下一阶段优化设计，不代表当前代码行为。
>
> 一句话概括：优先级是外网资产上的一个派生字段，取该资产各入口的最高分；它不绑定任务，重算只读取已存证据，不发起扫描或网络探测。Planner 在任务已批准范围内复用同一评分，并叠加覆盖状态、覆盖轮换和决策审计。

## 1. 当前实现结论

### 1.1 已实现

- **入口级评分、资产级展示。** `asset_entry_scores` 按 `(asset_ref_id, entry_kind, entry_key)` 保存最新入口评分；资产列表的 `assets[].priority` 取该资产最高入口分，并附带入口数量、评分状态、画像完整度和时间。
- **不依赖任务。** 外网资产列表、资产详情、单资产重算和按企业/未归属/全部外网范围批量重算都不要求任务；评分只读数据库中的已有证据。
- **三类入口。** 当前只生成 `asset`、`web_endpoint`、`network_service`。入口类型限制也写在数据库 CHECK 中。
- **可解释分项。** 当前分项为 `weakness`（50）、`exposure`（30）、`impact`（20）；未知分项退出分母，但至少要有核心分项且适用权重覆盖达到 60 才输出数值。
- **独立质量字段。** `confidence`、`profile_completeness` 与 `priority_score` 分开存储；证据过期可产生 `stale`，但不把旧分数静默清零。
- **风险情报辅助匹配。** 已接入 `risk_intel_cves.matched_assets`，并对外网资产、HTTP 端点和服务入口再做一次严格的产品/版本匹配；外部 CVE 命中只标为支持性威胁信号，不等同于已确认漏洞。
- **反馈与审计。** 已支持入口级业务影响标注、历史快照、人工排序反馈 `key / false_positive / defer`、反馈撤销，以及 Planner 的 `selected / skipped / outside_queue` 决策快照。
- **列表能力。** 外网六类资产都有“优先级”列；支持按优先级降序排序，按 `critical / high / normal / low / insufficient_data / unscored` 筛选和显示计数；可进入保存视图和资产导出参数。
- **任务候选队列。** `list_priority_entries` 返回当前任务已批准范围内的候选，按覆盖状态、分数和画像缺口排序，并支持 `get_priority_explanation` 与 `record_priority_decision`。
- **三域界面约束保持。** 外网、内网、云默认都进入“总览”；优先级评分目前只覆盖外网。内网资产、内网采集源、观测和关系仍强制绑定具体公司，数据库触发器兜底。

### 1.2 已核实的当前边界

- **重算并非入库即自动触发。** 证据变更触发器只把已有评分标为 `stale`；真正的重算由资产页按钮、单资产详情按钮、`POST /api/asset-priorities/refresh`，或任务候选/任务重算触发。
- **外网范围。** `db/asset_priority.go`、列表 LATERAL、触发器、API 和 UI 均只处理 `asset_refs.plane = 'external'`；内网、云尚无入口评分。
- **时效窗口统一为 30 天。** HTTP、服务、扫描候选和风险情报均复用同一个 30 天窗口，还没有按来源分层。
- **画像字段大多只有“有无值”。** `assets` 旧字段没有逐字段观测时间；只有结构化 HTTP/服务观测有独立时间。当前 HTTP 入口画像固定拿不到标题、技术栈、产品/版本，因此其完整度最高只能到 40%。
- **置信度并非所有入口都有。** 只有“当前 HTTP/服务暴露 + 精确入口匹配的扫描候选”会计算 `confidence`；资产级入口当前不计算。前端当前也未展示该字段。
- **`profile_status` 的 `not_applicable` 未被实际赋值。** 代码实际会产出 `incomplete`、`stale`，服务入口全字段且新鲜时产出 `current`；HTTP 入口因上述 40% 上限，当前不会到 `current`。
- **任务候选不返回 `blocked` 行。** SQL 先把资产限制在当前任务 scope 内；进入候选的 `eligibility_status` 固定为 `eligible`、`task_fit` 固定为 `in_scope`。执行层仍会再次校验授权。
- **反馈只影响全局解释接口的排序与 `effective_score`。** 资产列表摘要和 Planner 队列仍使用原始 `priority_score`；新反馈会撤销旧反馈，默认有效期 14 天（`defer` 在 API 缺省时是 7 天）。
- **重算上下文会覆盖同一评分行。** 任务内重算若取得服务端 finding proof，可能把入口写成验证后的更高分；随后全局重算没有 verifier，会按未验证上限重写同一行。当前记录不单独保存“最近一次由哪种上下文重算”。
- **历史只记录状态变化。** 当前 `UpsertAssetEntryScore` 在评分内容完全相同时复用 `score_id`，不追加重复历史；全局重算写入的历史 `trigger_reason` 仍使用表默认值 `planner_recompute`，尚未区分触发来源。

## 2. 问题定义与边界

“入口”是可以继续采取验证动作的具体对象：资产本身、某个 HTTP 端点、某个 `host:port/protocol` 网络服务。入口通过 `asset_ref` 关联承载它的外网资产；权限和归属以该引用为准，排序对象仍是入口。

入口优先级回答：**基于目前已知证据，哪个入口更值得先检查？** 任务候选排序另外回答：**在任务当前批准范围、覆盖情况和预算内，下一步看哪个？**

`priority_score` 是检查顺序，不是入侵概率、漏洞确认或授权依据。真正执行动作时仍由现有 scope、策略和审批门禁重新校验。

## 3. 入口对象与输出

### 3.1 三类入口与归一键

| `entry_kind` | 生成条件 | `entry_key` |
| --- | --- | --- |
| `asset` | 每个外网资产都会生成资产级入口 | 固定为 `self` |
| `web_endpoint` | 存在结构化 HTTP 观测时按该观测生成；资产本身是 URL、HTTP 服务或 endpoint 时也会生成资产兜底入口 | 规范化 URL：移除 userinfo、query、fragment、末尾 `/`，空路径补 `/`；无 URL 时退回域名 |
| `network_service` | `asset_services` 中每个服务记录单独生成 | `host:port/protocol`，其中 host 依次取服务 IP、资产 IP、资产域名；协议转小写 |

当前 URL 归一化**不包含 HTTP 方法，也不做高熵路径段脱敏**；只保证 userinfo、query 和 fragment 不进入键。展示标签也可能直接使用归一化后的 URL 或域名。

内网主机/服务和云身份入口在概念上可复用同一框架，但当前库表、评分和界面都没有接入。

### 3.2 输出字段

- `priority_score`：`0–100`；覆盖不足时为 `NULL`。
- `priority_band`：`critical / high / normal / low / insufficient_data`。
- `confidence`：`0–100` 或 `NULL`，独立于主分。
- `profile_completeness`：当前评估路径总会写入 `0–100` 的数值；数据库允许空，但评估器目前不产生空值。
- `profile_status`：代码实际产出 `current / incomplete / stale`；`not_applicable` 仅存在于表约束。
- `score_status`：持久化值可因证据变化成为 `stale`，资产合并会写入 `recompute_pending`；读取时若 `evidence_updated_at` 为空或早于 30 天，也会在结果中显示 `stale`。`error` 与 `recompute_pending` 的展示已预留，当前没有把评分异常写成 `error` 的路径。
- `score_components`：三项主分、权重、适用状态、评分理由和证据 ID/摘要；HTTP/服务候选还可能带 `confidence`。
- `reasons`、`missing_data`：用于解释和定位资料缺口。
- 全局解释接口另返回 `business_impact`、活动 `feedback` 与 `effective_score`。
- 任务候选另返回 `eligibility_status`、`task_fit`、`coverage_state`、`next_action`、`needs_finding_review / refresh / rotation` 和 `recommended_actions`。当前没有单独的数值型 `selection_rank`；返回数组顺序就是排序结果。

## 4. 当前评分模型

### 4.1 主分计算

适用分项的评分映射到 `0–5`，然后按适用权重归一：

```text
priority_score =
  Σ(weight_i × rating_i) / (Σ(weight_i) × 5) × 100
```

| 分项 | 权重 | 当前适用条件 |
| --- | ---: | --- |
| `weakness` | 50 | 存在关联 finding、关联扫描候选，或匹配到当前风险情报 |
| `exposure` | 30 | 资产级存在 30 天内 HTTP 状态或开放服务；HTTP 入口有 30 天内状态；服务入口有 30 天内服务记录 |
| `impact` | 20 | 操作员对该入口做过 1–5 级业务影响标注 |

`impact` 未知时不进分母；`weakness` 或 `exposure` 至少一个适用，且适用权重总和 `>= 60` 才输出数值。否则 `priority_score=NULL`、档位为 `insufficient_data`。这意味着证据维度越齐，分数可能变化（例如补充低业务影响会拉低原先只按高弱点/暴露算出的分），当前代码没有“初步分数上限”。

### 4.2 当前规则表

`weakness`：

- finding 严重度映射：`critical/high -> 5`、`medium -> 4`、`low/unknown -> 3`。只有任务上下文中的服务端 finding proof 能让 `critical/high` 达到 5；未验证 finding 的最高值被压到 3；`medium` 未验证也会被压到 3。
- 扫描候选：只有 `asset_key` 精确匹配入口且 `created_at` 在当前时效窗口内的 `new / triaged / verifying / confirmed` 候选参与。`confirmed` 候选最高 4，其余状态最高 3；严重度仍按上条映射。
- 风险情报：按 CPE、产品、版本和厂商做严格匹配，过滤通用词和数字后缀误匹配。产品家族匹配为 2；精确产品为 3；精确产品且版本兼容，同时满足 `KEV` 或 `CVSS >= 9` 或 `EPSS >= 0.5`，才升到 4。精确版本匹配会记录在证据中，但风险情报仍不是“已确认漏洞”。
- 同一分项取所有证据中的最高等级，不把多个 CVE 或多个候选相加。

`exposure`：

- 资产级：取 30 天内直接 HTTP 状态（2 分）和直接观测到的开放服务（3 分）中的最高者。
- HTTP 入口：有 30 天内 HTTP 状态时为 2。
- 服务入口：当前记录为 `open` 且观测未过期时为 3；非开放或过期时不会形成有效分数。

`impact`：

- 入口级操作员标注，分值 1–5；必须有理由和操作者审计。变更业务影响会把对应评分置 `stale`，资产详情保存后会立即调用单资产重算。

### 4.3 档位

| 分数 | 档位 |
| ---: | --- |
| 80–100 | `critical` |
| 60–79 | `high` |
| 35–59 | `normal` |
| 0–34 | `low` |
| 无数值 | `insufficient_data` |

阈值、权重和时效窗口当前都写在 Go 代码与 SQL 中，没有可配置规则表；模型版本随评分快照保存。

### 4.4 置信度

`confidence` 只在 HTTP/服务入口同时具备“当前直接暴露”和“精确入口匹配的扫描候选”时生成。当前实现把四项原始评分加权后除以 5：

| 因子 | 权重 | 当前取值 |
| --- | ---: | --- |
| `evidence_coverage` | 35 | 固定 5（精确入口弱点 + 当前直接暴露） |
| `source_reliability` | 25 | 存在 `confirmed` 候选时为 4，否则为 3 |
| `source_independence` | 20 | 固定 1；现有证据表无法证明来源独立 |
| `freshness` | 20 | 最旧相关证据距今 `<=24h -> 5`、`<=7d -> 4`、`<=30d -> 3`，否则 1 |

资产级入口当前不计算置信度。UI 当前只展示分项、画像完整度和时间，尚未渲染 `confidence`。

### 4.5 技术画像完整度

当前完整度只检查字段是否有值，按入口类型使用固定权重：

| 入口/资产类型 | 字段与权重 |
| --- | --- |
| 资产级 Web 类 | `host_or_url 10`、`http_status 15`、`page_title 10`、`web_technology 20`、`service_product 15`、`service_version 15`、`tls_fingerprint 10`、`web_server 5` |
| 资产级 IP/端口类 | `host_or_ip 15`、`open_ports 20`、`service_product 20`、`service_version 20`、`service_cpe 15`、`tls_fingerprint 10` |
| 其他资产/域名 | `host_or_domain 15`、`dns_record 15`、`web_technology 25`、`http_status 15`、`tls_fingerprint 15`、`web_server 10` |
| `web_endpoint` | 与资产级 Web 类相同；当前 HTTP 观测只填 `host_or_url / http_status / tls_fingerprint / web_server`，其余固定缺失，因此最高 40% |
| `network_service` | `host_or_ip 15`、`open_ports 20`、`service_product 20`、`service_version 25`、`service_cpe 20` |

这里只判断是否非空，不区分产品家族与精确版本，也没有逐字段来源/置信度/观测时间。完整度不直接进入主分；它目前主要用于任务排序的平局规则、缺口解释和 UI 展示。

### 4.6 时效与证据

- 统一新鲜度窗口为 30 天；`priorityEvidenceIsCurrent` 允许最多 5 分钟的时钟偏差。
- HTTP 按 `asset_http_details.observed_at`；服务按 `asset_services.last_seen`；扫描候选按 `created_at`；风险情报按 `risk_intel_cves.updated_at`。
- 风险情报的 `updated_at` 超过 30 天即不再参与评分与任务候选。
- finding 没有独立时间过期：当前只按“未关闭/未误报/未修复等活跃状态”筛选，并由证据变化触发器置 stale。任务上下文下还会执行服务端 proof 校验。
- 资产旧画像字段没有逐字段时间；资产级 `evidence_updated_at` 只取 finding、扫描候选、当前暴露和风险情报的最新时间。HTTP 与服务入口分别取对应观测时间。

## 5. 任务候选队列与 Agent 工具

### 5.1 候选来源与任务范围

`list_priority_entries` 只接收 `limit`（默认 10，最大 20），不接受外部 scope、企业 ID 或过滤 DSL。它从当前任务的已批准资产范围取得候选，并在返回前重新加载 scope 内资产详情。

进入任务候选的资产必须至少满足一项：

- 尚未出现在 exploration anchor 事实中；
- 有活跃 finding；
- 有活跃扫描候选（候选初筛按域名/IP/URL/主机匹配，入口评分时再按 URL 或服务键精确匹配）；
- 已有评分状态为 `stale / recompute_pending / error`；
- 命中每月覆盖轮换。

任务会先完整分页读取候选资产集再统一评估，不因先取固定倍数而漏掉后页高分项；`limit` 只截断最终返回，评分已为全部已评估入口写入快照。

### 5.2 覆盖轮换

当前轮换规则：

- 资产存在 exploration fact anchor；
- 按“资产 ID + 当前年月”哈希，约 1/20（5%）资产进入轮换；
- 该任务最近 30 天没有对该资产的 priority decision；
- 资产级评分不存在，或 `scored_at` 早于 30 天。

轮换没有父级资产/应用多样性上限，也没有独立配置项。

### 5.3 当前排序

1. `finding_review`；
2. `uncovered_candidate`；
3. `refresh_candidate`；
4. `rotation_candidate`；
5. 数值 `priority_score` 降序，已评分排在未评分前；
6. `profile_completeness` 升序（资料更不完整者优先补全）；
7. `label`、`asset_id`、`entry_kind`、`entry_key` 作为稳定平局键。

任务候选的 `eligibility_status` 当前只会是 `eligible`，`task_fit` 当前只会是 `in_scope`；没有生成 `blocked` 记录。目标与用户意图的相关性仍由 Planner 在候选之外判断，服务端只保证候选都位于批准 scope 内。

### 5.4 推荐动作

推荐动作只在任务上下文生成，当前是静态映射：

- 已由服务端 proof 验证且未关闭的 finding：`review_finding_evidence`；
- Web 入口：`refresh_http_observation`；
- 网络服务：`refresh_service_fingerprint`；
- 资产入口：`review_profile_gaps`。

每项带预期成本、风险、前置条件和停止条件，但还没有把动作实际执行结果、冷却时间、尝试次数回流到候选排序。

### 5.5 工具

- `list_priority_entries(limit)`：评估并保存候选快照，返回候选集计数、评估到的资产/入口数和截断标记。工具本身不发起网络动作。
- `get_priority_explanation(score_id)`：读取已保存的分项、证据、缺口和模型时间；再次检查当前任务 scope。
- `record_priority_decision(score_id, decision, reason, action_id?)`：追加 `selected / skipped / outside_queue` 审计，快照包含当时分数、档位、状态、模型版本、分项和理由；它不授权也不执行动作。

## 6. 证据、反馈与刷新

### 6.1 证据来源

- finding：通过 `findings.asset_ids` 或 `finding_asset_refs` 关联；排除 `resolved / fixed / false_positive / ignored / duplicate / risk_accepted`。任务上下文可以运行服务端 proof 校验；全局资产重算没有 verifier，因此不会把任何 finding 当作已验证，严重度最高按 3 计。
- 扫描候选：要求未标记 duplicate、状态为 `new / triaged / verifying / confirmed`、同一公司 job，并按域名/IP/URL 或服务键做关联；HTTP 入口还要求 URL 归一键精确相等，服务入口要求键精确相等，且候选在 30 天内。
- 风险情报：使用 `risk_intel_cves.matched_assets` 预关联到资产，再用入口观测到的 CPE、服务产品/版本、HTTP Server、Web Server、技术栈、服务名和应用名重新匹配。匹配有厂商冲突过滤、通用词过滤、别名归并和版本兼容检查；外部情报只作为辅助弱点信号。
- 操作员标注：业务影响按入口身份保存；任务内写入再次校验当前 scope。

当前去重语义是“同一入口同一分项取最高等级”，证据 ID 和摘要全部留在 `score_components` / `reasons` 中；没有独立的 `signal_key` 分组表，也没有对同源多供应商做独立性识别。

### 6.2 排序反馈

- 三种判定：`key`（+8）、`false_positive`（-15）、`defer`（-25）；
- 结果夹在 `0–100`，不回写原始 `priority_score`、评分历史或权重；
- 同一入口只保留最新有效反馈；写入新反馈会撤销旧反馈，撤销原因和操作者保留在表中；
- API 默认有效期：`defer` 7 天，其他 14 天；数据库限制 1 小时到 180 天；UI 提供 7 / 14 / 30 / 90 天；
- 当前消费范围：`GET /api/asset-priorities` 和资产详情接口计算并返回 `effective_score`；其中非单资产的全局解释列表先按证据是否新鲜、再按 `effective_score` 排序。资产列表摘要、按优先级排序/筛选、公司 Top 和 Planner 任务队列仍用原始 `priority_score`。

### 6.3 失效、重算与历史

- 触发器在以下变化后把相关外网资产评分置 `stale`：资产关键画像字段、`asset_http_details`、`asset_services`、`findings`、`finding_asset_refs`、`scan_candidates`、`risk_intel_cves.matched_assets`。
- 保存业务影响会把对应评分置 `stale` 并由详情页立即重算；资产合并迁移/合并入口后会把目标评分置 `recompute_pending`。
- 失效只标记，不自动排队重算。评分读取时还会按 `evidence_updated_at` 是否为空或超过 30 天计算为 `stale`。
- 全局重算按每页 200 个外网资产遍历所选范围，评估资产、HTTP 入口和服务入口并 upsert；同步执行，暂无线程池、持久化任务或异步取消。
- 每次写入内容发生变化的快照会追加到 `asset_entry_score_history`，历史表由触发器禁止更新/删除；相同输入重复重算不会追加重复快照。全局重算的 `trigger_reason` 目前未显式区分。

## 7. 页面与 API

### 7.1 资产页

- 外网六类资产的列表直接展示“优先级”列：有数值时显示分数、档位和状态点；无评分显示 `—`，`insufficient_data` 显示 `—` 与状态提示。
- 排序 `sort=priority` 只允许降序；排序键是资产最高入口原始分，`NULL` 永远靠后，`stale` 只在同分时降级，随后按 `scored_at DESC, score_id DESC, asset_id DESC` 稳定。
- 侧栏风险评级提供 `critical / high / normal / low / insufficient_data / unscored` 单选筛选与数量；统计口径为“每个资产最高入口分”，排除已归档与 `quality != ok` 资产。
- 外网页头提供“Update asset priorities”，按当前企业/未归属/全部外网范围批量重算；资产详情提供单资产重算。两者都只读取已有证据。
- 资产详情列出全部入口，展示分项评分、权重、理由、业务影响、画像完整度、评分/证据时间、活动反馈及排名后的 `effective_score`。
- 当前详情 UI 未渲染 `confidence` 和评分历史时间线；两者的 API 已存在。

### 7.2 主要 HTTP 接口

| 方法 | 路径 | 行为 |
| --- | --- | --- |
| GET | `GET /api/asset-priorities` | 读取全局入口快照；支持 `asset_id`、`company_id / unassigned`、`limit / offset` |
| POST | `POST /api/asset-priorities/refresh` | 同步重算所选范围或单个外网资产；`Operate` 权限 |
| GET | `GET /api/asset-priorities/{scoreID}/history` | 读取评分历史 |
| GET/PUT | `GET/PUT /api/asset-priorities/{scoreID}/business-impact` | 读取/写入操作员业务影响；写操作要求理由 |
| GET | `GET /api/asset-priorities/{scoreID}/business-impact/history` | 读取业务影响历史 |
| GET/POST | `GET/POST /api/asset-priorities/{scoreID}/feedback` | 读取/写入排序反馈 |
| POST | `POST /api/asset-priorities/feedback/{feedbackID}/revoke` | 提前撤销反馈 |
| GET | `GET /api/tasks/{id}/priority-entries` | 读取当前任务 scope 内已保存的入口快照 |
| POST | `POST /api/tasks/{id}/priority-entries/refresh` | 重算任务候选并保存快照 |
| GET | `GET /api/tasks/{id}/priority-decisions` | 读取 Planner 决策审计 |
| GET/PUT | `GET/PUT /api/tasks/{id}/priority-entries/{scoreID}/business-impact` | 任务 scope 下的影响标注 |

## 8. 数据模型

### 8.1 `asset_entry_scores`

- 主键 `score_id`；唯一键 `(asset_ref_id, entry_kind, entry_key)`；
- 只在 `asset_refs.plane='external'` 下读取/写入；
- 保存 `priority_score`、`priority_band`、`confidence`、`profile_completeness`、`profile_status`、`score_status`、三组 JSON、模型版本、证据更新时间与 `scored_at`；
- upsert 保持 `score_id` 稳定，内容未变化时不会新增历史；因此业务影响和反馈可以继续关联同一个入口；
- 任务内重算与全局重算写同一张当前评分表。两者的 finding proof 能力不同，最近一次重算上下文会影响该行分数。

### 8.2 历史与审计表

- `asset_entry_score_history`：保存每次状态变化后的完整评分快照，追加式、触发器禁止修改/删除；`score_id` 故意不带级联外键，入口删除后历史仍在。
- `asset_entry_business_impact`：每个 `score_id` 一条当前 1–5 级标注与理由、操作者、时间；`asset_entry_business_impact_history` 为追加式历史。
- `asset_entry_priority_feedback`：带 `verdict / reason / model_version / expires_at / revoked_at`；保留历史，主查询只取最新未撤销且未过期的一条。
- `asset_priority_decisions`：追加式决策审计，记录任务、评分快照、决定、理由和可选动作 ID；同样不依赖评分/任务外键级联，保留历史。

### 8.3 列表聚合口径

资产列表、`AttachAssetPriorities`、`PriorityBandCounts`、`TopPriorityAssets` 共用同一条“每个资产取最佳入口”的 LATERAL 顺序：分数非空优先、分数降序、`stale` 只在同分时降级、最新 `scored_at`、最大 `score_id`。`unscored` 表示没有任何评分行，和已有评分行但无数字的 `insufficient_data` 分开统计。

## 9. 内网资产公司归属硬约束

内网 IP 和单标签主机名会在不同公司重复，`unassigned` 不能当作跨企业共享池。当前实现：

- `network_scopes`、`ad_forests / ad_domains`、`intranet_hosts / intranet_host_addresses`、`host_directory_bindings`、`intranet_identities / services / apps / endpoints / nat_views`、`ad_acl_entries`、`adcs_authorities / templates`、`ad_ous`、`ad_gpos` 的 `owner_scope_id` 必须是 `kind='company'`；
- `asset_refs`、`asset_plane_sources`、`asset_observations`、`asset_relations` 在内网 plane 上同样由触发器拒绝非公司归属；
- 迁移 `0124_intranet_asset_company_binding.sql` 在发现已有未归属内网记录时会中止并列出表名，要求人工先完成归属，不做猜测；
- 这一约束独立于优先级评分；优先级当前只覆盖外网。

## 10. 下一阶段优化设计（尚未实现）

> 本节是待实施的设计稿，下面描述的行为当前代码都还没有。实现时按 P0 → P1 → P2 推进，每完成一项先按 10.5 核对，再把结果回写进第 1–8 节，避免设计与现状混在一起。

### 10.1 要解决的问题与原则

当前实现已经能回答“已有证据指向的风险有多高”，但还没有把它变成 Planner 和操作员的默认起手动作。已核实的断点有五处：Planner 的工具要模型自己想起来调用；证据变化只标 `stale`，不自动重算；HTTP 入口画像恒缺一半字段，最高只有 40%；反馈修正只在全局解释接口生效；动作执行后没有结果回流。结果是分数虽然存在，排序不一定反映最新资料，高分入口可能长期没人动，重复动作也无法收敛。

下一阶段的目标是让优先级进入“看哪个 → 做什么 → 结果如何 → 重新排序”的闭环，并遵循这些原则：

- **优先级只回答检查顺序。** 它表示基于现有证据下一步更值得先看哪个入口，不等于漏洞概率、入侵概率或授权依据。执行动作仍由现有 scope、策略和审批重新校验。
- **评分只读证据，不发起动作。** 自动重算只重读数据库已有证据，采集由任务动作完成；两者分开计时、分开报错。
- **原始判断与人工修正分开。** `priority_score` 是模型判断，`effective_score` 是叠加人工反馈后的排序依据；每个消费面都能看到两者及差值来源。
- **完整度、置信度与优先级继续分开。** 完整度低说明“还不了解”，不直接等于“更危险”或“更安全”。
- **没有证据不等于低风险。** 未知分项继续退出分母，不按 0 分处理；但“已观测到入口、只是还没检查”要能与“几乎没有任何资料”区分开。
- **每项优化都要能被指标检验。** 没有可量化收益的权重或规则调整不进入默认模型。

### 10.2 P0：打通决策链路

P0 四项互相独立，可以并行实现。目标是不改评分公式，先把现有分数可靠地送到决策者面前并保持最新。

#### 10.2.1 Planner 每轮主动注入候选

现状：`list_priority_entries`、`get_priority_explanation`、`record_priority_decision` 已注册，但只有模型主动调用时才出现；模型不调用就只能凭记忆决定下一步，表现为“看到哪算哪”。

设计：

- 每轮组装 Planner 上下文时，沿用 `plannerSituational`、`coverageLedgerBlock` 的注入方式，追加只读区块 `priorityCandidatesBlock`。数据来自与 `list_priority_entries` 相同的候选查询，默认取 Top 5（可在 5–8 内按任务预算调整），只读已保存快照，不触发同步重算。
- 每条候选包含：名次、入口标签与 `score_id`、分数（有反馈时为 `effective_score`）与档位、评分状态、最多 3 条主要原因、关键资料缺口、推荐动作及其成本/风险/停止条件、该入口最近一次决策和动作结果（例如“2 小时前 refresh_service_fingerprint：无新信息，冷却至 12-27”）。
- 区块附带明确的使用要求：本轮准备选择新的检查目标时先对照候选；选择区块内入口时用对应 `score_id` 调用 `record_priority_decision(selected)`；选择区块外目标时记录 `outside_queue`，并写明它比队列 Top 更值得先查的理由。对同一目标、同一验证链的连续跟进不强制经过候选。
- 出现条件：任务已有批准 scope 且候选非空。纯汇总、纯报告或没有新目标选择环节的轮次省略该区块。
- 注入只提供默认排序和解释，不改变授权与执行门禁。Planner 不选任何候选是合法结果，但会进入 `outside_queue` 审计和采纳率统计。
- 与覆盖账本的分工：`finding_review` 等覆盖账本已有信号保持原优先级，区块在每条候选上标注来源，避免把“账本还没覆盖”与“分数高”当成同一件事。

验收：在回放或线上样本中统计新目标选择带 `record_priority_decision` 的比例、区块内 Top 5 的 `selected` 比例、`outside_queue` 理由是否具体可复核；注入带来的上下文增长要有实测上限。

#### 10.2.2 自动增量重算

现状：证据变化触发器只把已有评分标 `stale`；重算靠页面按钮、`POST /api/asset-priorities/refresh` 或任务候选/任务重算；手动全量按每页 200 个资产同步遍历。

设计：

- **待办表。** 新增持久化队列表（如 `asset_score_recompute_queue`），以 `asset_ref_id` 为合并键：同一资产尚未算完时再次变脏，只更新 `last_dirty_at` 并追加原因，不重复排队。记录 `first_dirty_at / last_dirty_at / reasons / attempts / last_error / claimed_at`。
- **入队来源。** 沿用现有失效触发器覆盖的事件：资产关键画像字段、`asset_http_details`、`asset_services`、`findings`、`finding_asset_refs`、`scan_candidates`、`risk_intel_cves.matched_assets`；补充业务影响标注、资产合并、公司归属变化，以及 P1 动作产生的新证据。触发器继续负责置 `stale`，同时入队。
- **异步 worker。** 按服务进程内现有 ticker 调度器模式（同 `server/asset_probes.go`、`server/asset_completion.go`）启动：分批认领、按资产重算并 upsert、完成后删除待办。重算期间再次变脏的资产在完成后重新入队。失败写入 `last_error` 并按退避重试，超过上限转为 `error` 状态，等待下一次事件或人工重算恢复。
- **单一评估入口。** 手动刷新、任务候选、异步 worker 共用同一个“重算资产及其全部入口”的函数，并要求它在没有任务上下文时也能得到确定结果。
- **把验证状态变成证据。** 当前任务内重算可凭服务端 finding proof 把入口写到更高分，随后全局重算又把同一行写回未验证分。修复方向是把“该 finding 已通过服务端 proof 验证”保存为证据本身（验证状态、时间、方式），评分只读证据，不再取决于这次重算是否发生在任务里。这样异步重算不会降级已验证结论，也不需要把重算上下文算进主分。
- **触发原因可区分。** 写入评分历史时显式记录 `trigger_reason`（`manual`、`auto_evidence`、`task_candidate`、`backfill` 等），替换现在全局重算仍落表默认值 `planner_recompute` 的做法。
- **状态语义。** 读取侧区分：`current`（证据新鲜且已完成）；`recomputing`（已入队未完成，继续显示上次分数并标注计算中）；`stale`（证据已变未完成，或证据超龄）；`insufficient_data`；`error`（重算失败，带最近错误时间）。列表优先级单元格与资产详情都展示“计算中 / 待更新 / 失败”。
- **手动刷新。** 页面“Update asset priorities”保留为立即重算的兜底入口，大批量可改为入队后轮询进度，不再阻塞请求。

验收：变脏后的入队覆盖率、从变脏到完成重算的延迟（建议入队 ≤ 10 秒、单资产 P95 ≤ 5 分钟）、`stale` 滞留时长、worker 失败率与自动恢复率；重复事件不产生重复计算。

#### 10.2.3 修复 HTTP 画像并记录字段来源

现状：`web_endpoint` 画像固定只填 `host_or_url / http_status / tls_fingerprint / web_server`，标题、技术栈、产品、版本恒缺，完整度最高 40%；所有字段只判断非空，没有来源、时间和置信层级。

设计：

- 先补齐字段来源：`asset_http_details` 已有的标题、技术栈、Server、证书等结构化观测接入画像，缺列则加列或结构化字段，不从原始响应自由文本里猜。字段齐全的 HTTP 入口应能达到 100% 并产出 `current`。
- 画像模型升级为 `asset-profile-v2`：每个字段记录值、来源（直接 HTTP 观测 / 服务指纹 / 被动索引 / 导入 / 人工）、观测时间、观测方式和置信层级。置信层级至少区分：精确版本（来自可解析的版本字段）、版本范围（如 `Apache/2.4` 只知道主次版本）、产品家族（只知产品不知版本）、推断（由间接线索得出）。
- 完整度权重区分字段的信息量与获取成本；主分匹配只接受精确证据，版本范围只用于风险情报的兼容范围匹配，并在理由中注明是范围匹配。
- 字段级新鲜度：每个字段按来源使用各自的时效（见 10.4.4），汇总为 `fresh_fields / stale_fields`；过期的是字段本身，不把整个入口一刀切标旧。
- 前端详情显示字段表：值、来源、时间、置信层级、是否过期。

验收：HTTP 入口完整度不再有 40% 天花板；字段来源可追溯到具体观测记录；相同证据重算得到相同分数与理由。

#### 10.2.4 统一反馈与有效分的生效范围

现状：`effective_score` 只在 `GET /api/asset-priorities` 和资产详情计算；资产列表摘要、排序筛选、公司 Top、Planner 队列都用原始 `priority_score`，人工反馈在这些地方不生效。

设计：

- 抽出唯一的“入口有效分”计算与聚合路径，以下全部走同一口径：资产列表优先级列、`sort=priority`、档位筛选与计数、`PriorityBandCounts`、`TopPriorityAssets`、资产详情、Planner 候选与注入区块。
- 语义固定：展示分数、档位和排序名次都取 `effective_score`；模型原始 `priority_score` 与模型档位在详情、解释接口和 Planner 区块中并列展示，写明调整值、反馈原因、操作者和到期时间。
- 反馈过期或被撤销后自动回到原始分，下一次读取即生效，不需要重算，也不写评分历史。
- 同一资产的“最佳入口”继续按有效分选出；某入口被 `defer` 降权后，资产摘要自然落到下一个入口。

验收：写一条反馈后，列表列、排序、档位计数、公司 Top、Planner 候选五处同时反映同一顺序；撤销或到期后同时恢复；原始评分与历史不被反馈改写。

### 10.3 P1：动作结果闭环

现状：推荐动作是静态映射，候选只输出 `eligible`，动作执行后不回流；同一入口会被反复推荐刷新，也可能整页候选挤在同一个资产的不同端口。

#### 10.3.1 动作记录

新增入口动作记录（如 `asset_entry_action_log`；若现有任务 action 表已有合适字段则扩展关联），至少包含：动作 ID、`score_id`、资产引用、任务、动作类型、计划与执行时间、结果（`success / success_no_new_info / failed / blocked / rate_limited`）、本次实际覆盖的检查类别（页面内容、技术栈、版本、TLS、服务指纹、认证入口、finding 复核等）、新增证据 ID 与新增事实/候选/finding 数量、耗时与成本。由执行包装统一写入，不依赖模型自报。

#### 10.3.2 结果如何改变排序

- **有新证据：** 立即入队增量重算；分数、理由与缺口更新后进入下一轮候选。
- **成功但无新信息：** 对“该入口 × 该检查类别”写冷却（初始建议：HTTP 刷新 3 天，服务指纹/版本 7 天，页面与技术栈 7 天，全部可配置）。冷却期内同类推荐降权或不输出；其它尚未覆盖的类别（例如做过端口刷新但没查过 TLS）仍可推荐。该入口出现新风险情报、新 finding 或画像变化时，相关冷却立即解除并重新入队。
- **失败或被阻断：** 不算安全结论，也不消耗检查价值。网络类失败按退避允许重试；策略或审批导致的 `blocked` 在授权变化前不重复推荐，并输出原因。
- **已确认 finding：** 复核类动作保持最高优先，不因冷却降权。

#### 10.3.3 多样性与 blocked 候选

- 候选查询加入软上限：同一轮 Top N 中同一父级资产或同一应用默认最多 2 条（同一资产存在已验证高等级 finding 时可放宽），避免刷新、补画像类候选被一个资产的多端口占满。上限可配置，限制放在查询与排序层。
- `blocked` 输出：任务批准 scope 内的入口若因动作策略、目标不匹配或审批状态当前不能执行，返回 `eligibility_status=blocked` 与 `block_reason`，并保留评分。scope 外的入口仍不返回，避免把未授权资产带进上下文。`blocked` 不占可执行候选名次，只作为解释信息展示。

验收：冷却期内同类重复动作比例接近 0；无新信息动作占比相对基线下降；Top 10 的资产与应用分布不再由单点主导；每个 `blocked` 都有机器可读原因；失败动作不产生“已检查安全”的记录。

### 10.4 P2：评分模型 v3 与校准

P2 才改评分本身，放在 P0、P1 之后：先有可靠的重算、统一的反馈口径和动作结果数据，权重才有校准依据。

#### 10.4.1 新增“检查价值”分项

v2 只衡量已有证据指向的风险大小，资料越少越容易 `insufficient_data`，导致最需要补资料的入口反而排不上来。v3 增加第四个分项 `inspection_value`（检查价值），回答“这个入口再做一次低成本检查，有多大机会获得改变判断的新信息”：

- 关键字段缺失：高信息量字段（精确版本、产品、TLS、认证入口、管理后台、技术栈）缺失的加权；
- 检查缺口：从未被检查，或只做过低分辨率动作（如只探端口未取指纹）；
- 证据陈旧：超过对应来源的时效 SLA；
- 潜力线索：非标准开放服务、HTTP 可访问但无技术栈、证书主题或 SAN 差异等只从已有证据可读的信号；
- 可执行性：存在低影响、低成本的下一步动作，且近期没有做过无新信息的同类动作（来自 10.3 的动作记录）。

#### 10.4.2 综合分与 `insufficient_data` 语义

- `priority_score` 仍是单一综合分，公式形式与 v2 一致（适用分项加权归一）。初始权重建议 `weakness 45 / exposure 25 / impact 15 / inspection_value 15`；最终权重、时效与门槛必须经 10.4.5 的影子回放确定后冻结到 `asset-priority-v3`。
- `insufficient_data` 只留给没有任何可用观测的入口。已有基础暴露观测、只是缺弱点证据的入口由 `inspection_value` 给出分值，并注明“主要因为资料缺口或尚未检查”，不再返回空分。为守住“检查潜力不等于风险”，仅由检查价值支撑的综合分设上限（建议 59，即最高 `normal`），出现真实风险信号后再按统一公式放开。
- 覆盖门槛按新权重重新推导并写明理由；未知分项仍退出分母，不按 0 分计。
- 业务影响未标注时是否限制最高档位，在影子回放中对比两种策略后定稿，默认继续不限，只在解释中标注“业务影响未知”。

#### 10.4.3 模型版本、配置与影子运行

- 权重、门槛、档位阈值、各类来源的时效窗口从 Go 代码与 SQL 常量移入版本化配置（数据库规则表或随代码发布的版本化配置文件），每次调整生成新的模型版本号并保留旧定义。
- v3 先以影子模式运行：同一批证据同时计算 v2 与 v3，影子结果不改变界面与 Planner 的默认排序，只记录两者排序差异与原因。
- 对比维度：Top K 重合度、候选实际采纳率、单位动作预算下的有效发现数、`insufficient_data` 占比、高分无动作占比、低分或空分却产生有效发现的漏判案例。
- 达标后通过开关切换默认模型，可一键切回 v2；历史评分不回填改写，新旧版本靠 `model_version` 区分。

#### 10.4.4 差异化的证据时效

不再统一 30 天，按来源与字段类型分别定义，例如：直接 HTTP 状态与端口开放 7 天，TLS 指纹与版本 30 天，被动索引 14 天，风险情报 30 天，finding 以活跃状态为准。时效属于画像元数据，读取时算出字段级新鲜度；超过时效只降权或标旧，不把旧分数静默清零。

#### 10.4.5 校准

以 10.5 的数据为基础周期性回放历史决策：哪些权重把后续产生有效发现的入口排得更靠前，哪些规则让高分入口长期没有结论，人工 `false_positive / defer` 是否集中在某类特征上。调整只通过新模型版本发布，并记录调整前后的指标对比；人工反馈继续只作为排序修正与校准输入，不直接改写原始评分。

### 10.5 指标与上线门槛

#### 10.5.1 指标口径

| 指标 | 定义 | 用途 |
| --- | --- | --- |
| Top K 采纳率 | 注入区块或候选队列 Top K 中被 `selected` 的入口占比 | 检验排序是否贴近实际决策 |
| 有效发现率 | 选定入口后 N 天内产生新 finding、关键新事实或补全关键指纹的比例 | 检验选得准不准 |
| 单位有效发现成本 | 产生一次有效发现所需的动作数与耗时 | 检验是否更省力 |
| 重复动作率 | 冷却期内同一入口同一类别再次执行的比例 | 检验 P1 冷却 |
| 无新信息动作占比 | 结果为 `success_no_new_info` 的动作占比 | 检验是否在做无用功 |
| 空分占比 | 已观测入口中 `insufficient_data` 的比例 | 检验 v3 覆盖改善 |
| 高分无结论占比 | 如 ≥60 分且 30 天内无动作、无结论的入口占比 | 检验优先级是否真被消费 |
| 漏判案例 | 低分或空分入口后续产生有效发现的案例数与特征 | 校准权重与门槛 |
| 重算覆盖率与延迟 | 变脏入口在阈值时间内完成重算的比例与 P95 延迟 | 检验 P0 自动重算 |
| `stale` 滞留时长 | 入口处于待更新状态的时间 P50/P95 | 检验数据新鲜度 |
| 人工反馈分布 | `key / false_positive / defer` 的占比与集中特征 | 检验误判并作为校准输入 |

所有比例按“有数值评分 / 证据不足 / 未评分”三类分开统计，不用总体平均掩盖空分入口；只统计真实动作和真实证据变化，重算本身不算发现。

#### 10.5.2 上线门槛（建议值，回放后定稿）

- **P0：** 证据变化后自动重算入队覆盖率 100%；单入口重算 P95 ≤ 5 分钟；HTTP 入口字段齐全时完整度可达 100% 且实际出现 `current`；写反馈后五处消费面顺序一致；Planner 注入后新目标选择的决策记录率 ≥ 95%。
- **P1：** 冷却期内同类重复动作率 < 1%；无新信息动作占比相对基线下降 ≥ 30%；Top 10 满足多样性上限；`blocked` 均带原因。
- **P2：** 影子回放中同等动作预算下有效发现数不低于 v2、Top 20 命中率高于 v2、空分占比明显下降，且没有高风险入口被系统性降出前列，才切换默认模型。

达不到门槛的项保留开关，不进入默认流程。

### 10.6 实施顺序与落点

| 阶段 | 工作项 | 主要落点 | 依赖 |
| --- | --- | --- | --- |
| P0 | Planner 每轮注入候选区块 | `agent/planner.go` 每轮上下文组装；`agent/asset_priority.go` 候选区块构建；工具说明同步更新 | 无 |
| P0 | 自动增量重算队列与 worker | 新迁移建队列表；`agent/asset_priority.go` 抽出上下文无关的评估入口；`server/` 新增 ticker 调度器；失效触发器补入队 | 无 |
| P0 | HTTP 画像补齐与字段来源 | `agent/asset_priority.go` 画像构建；HTTP 观测相关表按需加列；画像版本升 v2 | 无 |
| P0 | 有效分统一口径 | `db/asset_priority.go`、`db/asset_list_filter.go`、`db/asset_priority_top.go`、`db/asset_priority_feedback.go`、`agent/asset_priority.go` | 无 |
| P1 | 动作结果记录与冷却 | 新迁移建动作记录；任务执行包装写入结果；`agent/asset_priority.go` 候选排序与推荐动作 | P0 自动重算 |
| P1 | 多样性与 `blocked` 候选 | `db/asset_priority.go` 候选查询；`agent/asset_priority.go` | 无 |
| P2 | v3 检查价值、影子评分、配置化 | `agent/asset_priority.go` 评分；新迁移影子结果与规则表；前端解释展示 | P0、P1 的数据积累 |

内网与云入口沿用同一框架另行接入：复用入口、画像、反馈与动作闭环，画像字段、证据来源和风险规则分别定义，不直接套用外网 Web 权重；接入前提是归属、授权 scope 与审计路径都已具备。优先级本身仍不改变内网资产必须绑定公司的硬约束。

## 11. 代码落点

以下为当前已实现的代码位置；第 10 节新增的队列表、动作记录、影子评分与规则配置属于待实现内容，落地后在此补充。

- 评分、证据匹配、画像完整度、任务候选与推荐动作：`agent/asset_priority.go`
- 评分表、业务影响、历史、列表摘要、任务候选查询：`db/asset_priority.go`
- 列表最高入口聚合、筛选与排序：`db/asset_list_filter.go`、`db/assets.go`、`db/asset_priority_bands.go`、`db/asset_priority_top.go`
- 排序反馈：`db/asset_priority_feedback.go`
- HTTP 接口与权限：`server/asset_priority_api.go`、`server/server.go`、`server/assets.go`
- 前端优先级列、详情、筛选和刷新：`web/src/app/(main)/function/assets/page.tsx`、`web/src/app/(main)/function/assets/_components/asset-priority-detail.tsx`
- 数据表与触发器迁移：`db/migrations/0119_asset_entry_priority.sql`、`0120`、`0121`、`0122`、`0123`、`0153`
- 内网公司归属硬约束：`db/migrations/0124_intranet_asset_company_binding.sql`
