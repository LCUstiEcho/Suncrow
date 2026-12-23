# 风险验证工作流：批量验证与受控扫描作业联动

状态：Phase A、Phase B 已落地并部署（提交 `d9eb7d13`）；Phase C 按设计保持可选、未实施
关联：`docs/risk-review-next-optimization.zh-CN.md`（P0/P1 已落地；本文件细化其 P2「扫描作业联动」并补上「批量验证」）

## 0. 摘要

复核只负责「判断 + 给出验证方案」；验证有两条执行通道——**只读验证**（已有，服务端受限探测，L2）与 **POC 验证作业**（新增，扫描平面 nuclei CVE 模板，L3）。两条通道从同一个「验证队列」派发、用同一套语义回写证据，并支持在风险队列里多选后**批量**发起，不需要逐条手动点。

三条硬约束：

1. 客户端只选档位（只读 / POC），checks、模板、目标全部由服务端派生。
2. L3 必须显式触发且有独立开关，永不进入后台自动路径。
3. 回写只升不降、幂等，且只改 `evidence_level` / `exploitability_state`，不改 `triage_state`、不自动建 finding。

## 1. 现状盘点（代码事实）

已落地：

- L0 规则复核 + L1 AI 复核产出 `risk_review_suggestions`：`verdict`、`recommended_action`、`verification_plan {goal, checks}`（AI 建议才有 plan，规则建议通常为空）。
- L2 只读验证：`risk_verification_requests` + `risk_verify` 受限任务（服务端执行，模型无工具）。同一企业、同一资产的多条请求合并到一个共享任务（单任务最多 20 条），每条请求仍独立保存状态、observation 与证据；同一资产串行执行。checks 白名单：`http_fingerprint`、`version_probe`、`nuclei_tech`（仅 28 个技术识别模板）、`tls_cert`；`mode ∈ detect_only | template_scan`。
- 结果回写：reaper 轮询任务终态 → `GetRiskVerificationObservation` → `AggregateRiskVerificationObservation` → `CompleteRiskVerificationRequest` → `ApplyRiskVerificationEvidence`（单调更新 match 的 `evidence_level` / `exploitability_state`，写 `risk_intel_match_events`，不改 `triage_state`）。
- 单条手动发起：`POST /api/scan/risk/matches/{id}/verification`；`createRiskVerificationInternal` 只创建 `queued` 请求，由 reaper 按资产批量领取后创建共享任务。
- 自动只读验证：`runRiskReviewSweep`（`riskReviewSweeper`，默认 10 分钟）里调 `runRiskAutoVerifications`；候选来自 `ListRiskAutoVerificationCandidates`（fresh、`likely_affected`/`needs_verification`、`recommended_action=verify`、**仅 `plane='external'`**、需有效企业授权窗口 + 已批准范围）；总是 `mode=detect_only`，checks 来自 `riskAutoVerificationChecks(plan)`；并发上限 `SUNCROW_RISK_VERIFY_MAX_CONCURRENT`（默认 1）。
- `riskVerificationReaper`（单例角色 `risk-verify-reaper`，30 秒 tick）已负责：过期请求按任务检查剩余活动请求后终结、对任务已终态的请求做 `reconcileRiskVerificationRequest`、按资产分组派发共享任务。
- 扫描平面：`scan_jobs` / `scan_profiles` / `scan_steps` / `scan_nodes`；`ensureScanSteps` 在 `StartScanJob` 时把 profile 定义的 stages 写进 `scan_steps.config`；nuclei 阶段已有参数 `templates`、`template_urls`、`severity`、`dast`、`timeout`、`retry` 等，**没有** `-id`/`template_ids`；输出落 `scan_candidates`（不是 finding），模板 id 在 `data->>'template-id'`。
- 风险 ↔ finding：`risk_intel_finding_links`（`manual` / `created_from_risk`）、`CreateFindingFromRisk(ctx, matchID, taskID, …)`；`findings.task_id` 是 `REFERENCES tasks(id)`。

缺口：

1. **只能单条发起**：没有多选批量入口。
2. **创建即派发**：并发满时直接 `ErrRiskVerificationLimit`；`CreateRiskVerificationRequest` 的 `MaxActive` 统计的是 `queued + running`，没有真正队列。批量必然大面积被拒。
3. **只读验证无法确认可利用**：`nuclei_tech` 只有技术识别模板。
4. **扫描作业与风险完全脱节**：没有 job ↔ match 关联，nuclei 命中不会回到风险。
5. **两条路径口径不一致**：自动路径用 plan checks，手动弹窗默认 `http_fingerprint + version_probe`。

## 2. Review 记录（首版设计的修正）

| # | 发现 | 代码证据 | 设计修正 |
| --- | --- | --- | --- |
| R1 | **两个镜像的 nuclei / 模板版本并不一致**：服务端 nuclei `v3.11.1` + templates `v10.5.1`；scan-engine nuclei `3.3.7` + templates `v10.1.0` | `Dockerfile` 与 `Dockerfile.scan-engine` 的 `NUCLEI_VERSION` / `NUCLEI_TEMPLATES_VERSION` ARG；`scan/content_catalog.go` 里 `nucleiTemplatesVersion = "v10.1.0"` | 不再把「服务端解析出的模板绝对路径」当作节点必然存在的事实。L3 改为节点按 **template id**（nuclei `-id`）过滤执行；服务端索引只做 UI 预判；把「对齐两边模板版本」列为前置任务（§7.1） |
| R2 | 模板缺失与「跑了没命中」必须区分，否则会把「没这个模板」误判为 `not_reproduced` | nuclei 对 `-id` 无匹配模板时直接失败、无输出；`scan_candidates` 只在有命中时才产生 | 只有 job 真正 `completed` 且所有 work item 成功才判 `not_reproduced`；job `failed`/`partial`/模板不可用 → `inconclusive` + `error_code=template_unavailable` / `job_failed`（§7.4） |
| R3 | 派发器不应挂在 AI worker 上 | 已有 `risk-verify-reaper` 单例（30s）负责 expire + 终态 reconcile；`runRiskAutoVerifications` 在 10 分钟的 sweeper 里 | 队列派发放进 `riskVerificationReaper.sweep`（同循环先 expire、再派发、再 reconcile）；`runRiskAutoVerifications` 只入队不派发（§6） |
| R4 | 现有 `MaxActive` 把 `queued + running` 一起卡住 | `CreateRiskVerificationRequest` 在 `pg_advisory_xact_lock(7327745011)` 下统计 `status IN ('queued','running')` 与 `MaxActive` 比较 | 拆成两个口径：并发只数 `running`（`MAX_CONCURRENT`），队列只数 `queued`（新增 `MAX_QUEUE`，默认 200）。`MaxActive` 参数语义改为「并发」，新增 `MaxQueued`（§5.3、§6） |
| R5 | 批量幂等不能用「返回首次响应」想象，批量没有落表 | `uq_risk_verification_idempotency (requested_by, idempotency_key) WHERE key <> ''` 是逐请求的 | 批量 key 按条派生：`batch:<key>:<match_id>`；重放时同 key 的条目命中原请求 → `reused`；`blocked/skipped` 属瞬时判定，重放时重算。不新增 batch 表（§5.3） |
| R6 | `scan_candidates` **没有** `template_id` 列：`insertScanCandidate(..., templateID)` 只把它编进 `fingerprint`；nuclei 候选的 `data` 里只有 `name/host/matched_at/matcher_name/extracted_results`，模板 id 事后不可反查。候选还会跨 job 去重 | `db/scan_results.go` 的 `insertScanCandidate`；`scan/ingest/ingest.go` 的 `addNuclei` | 迁移 0158 给 `scan_candidates` 增加 `template_id TEXT NOT NULL DEFAULT ''`，`insertScanCandidate` 两个 INSERT 分支都写入（参数已有，只是没落列）；L3 判定按 `job_id` + `lower(template_id)=lower(cve)` + `asset_key` 与匹配主机比对（§7.4）。旧行无该值，但验证作业都是新 job，不受影响 |
| R7 | 证据写回的引用校验目前只认 `finding` / `verification` / `component` | `validateRiskEvidenceReferenceTx` 的 switch；`risk_intel_match_events.event_kind` 只允许 `triage/evidence/finding_link/finding_create` | 复用 `event_kind='evidence'`，扩展引用校验接受 `scan_candidate` / `scan_job`；新函数与 `ApplyRiskVerificationEvidence` 同构：单事务、`revision+1`、状态相等不写事件（幂等）（§7.5） |
| R8 | 证据回写会改变复核事实摘要，旧建议自动变 stale | `RiskReviewFacts.Digest()` 含 `evidence_level` / `exploitability_state`；suggestion 的 `stale` 由 `facts_digest` 比较得出 | 这是期望的闭环：验证回写 → 下一轮 sweep 刷新 `review_facts_digest` → 旧建议 stale → 触发再次复核（§8） |
| R9 | 「从验证结果创建 finding」不能直接复用现有函数 | `CreateFindingFromRisk` 需要 `taskID>0`，`findings.task_id REFERENCES tasks(id)`；验证作业没有 task | 本轮 L3 不自动建 finding，只做证据回写；「创建 finding」一键需单独迁移（允许 `task_id` 为空并记录 `scan_job_id` 来源），列为 Phase C（§7.6） |
| R10 | 自动候选只看 `plane='external'`；手动/批量只读不受此限 | `ListRiskAutoVerificationCandidates` 的 `WHERE r.plane='external'` | summary 的 `verification_gate` 只代表自动路径口径；批量结果逐条给 reason code，前端不要用它判断手动是否可发（§5.2）。POC 档位的平面限制见 R14 |
| R11 | L3 缺少独立开关 | 现有设置只有 `risk_verify_enabled` / `risk_verify_auto`（env `SUNCROW_RISK_VERIFY` / `SUNCROW_RISK_VERIFY_AUTO`） | 新增 `risk_poc_enabled`（env `SUNCROW_RISK_POC`，默认 false）；L3 不受 `verify_auto` 影响（§7.7） |
| R12 | 内置 `risk-poc-verify` profile 会出现在工作流页 | `scan_profiles` 没有 hidden 概念 | 建议接受它作为「POC 验证」内置工作流（人工也能用）；若不希望暴露，需加 hidden 列（迁移），列为开放问题 |
| R13 | local 节点不可用时 `StartScanJob` 会报错 | `localNodeAvailable` 返回「local scan node is not registered/disabled」 | 派发失败落 `failed(scan_node_unavailable)`，不让 validation job 卡在 `queued`（§7.3） |
| R14 | 扫描作业的 `asset_plane` 只有 `external` / `intranet` 两种取值（CHECK `ck_scan_jobs_asset_plane`）；风险匹配却含 `external` / `intranet` / `cloud` | 0036 迁移；`scan.ValidScanAssetPlane` | Phase B 的 L3 只开放 `plane='external'` 的匹配（与自动只读候选口径一致）；外网 POC 走扫描节点直连，不依赖代理节点；内网 / 云 POC 才需要 `network_scope` 与代理出口，本阶段批量返回 `skipped(plane_unsupported)`（§5.2、§7.2） |
| R15 | 批量 POC 为每个 match 创建一个单 CVE `scan_job`，同一资产多个 CVE 会产生大量碎片任务 | `dispatchRiskValidationJobs` 逐 validation 行 `CreateScanJob`；`options.risk_poc` 只有单个模板 | 按 `(company_id, asset_ref_id)` 合并：每个 `scan_job` 最多承载 20 条 validation（模板去重），validation 行仍一 match 一行并共享 `scan_job_id`；`CountRunningRiskValidationJobs` 改按 distinct `scan_job_id` 计数，取消/过期仅在无同作业活动 validation 时取消扫描作业（§7.2、§7.3） |
| R16 | 批量 L2 只读验证为每条请求创建一个 `risk_verify` 任务，同一资产多个 CVE 会产生大量碎片任务 | `dispatchRiskVerifications` 逐 request 调用 `spawnRiskVerificationTask` | 按 `(company_id, asset_ref_id)` 分组领取：每组最多 20 条请求共享一个 `risk_verify` 任务，单条请求仍独立保存 observation / result / evidence；同一资产已有活动请求时串行；并发按 distinct `task_id` 计数。取消或过期仅在共享任务无其他 queued/running 请求时才取消任务 |

## 3. 对象与状态

| 对象 | 存储 | 说明 |
| --- | --- | --- |
| 风险匹配 | `risk_intel_matches` | CVE × 资产；`evidence_level`（`fingerprint_matched` / `confirmed_present` / `confirmed_exploited`）、`exploitability_state`（`not_tested` / `inconclusive` / `verified` / `failed`）、`triage_state`（`pending_review` / `in_review` / `ignored` / `closed`）、`revision` |
| 复核建议 | `risk_review_suggestions` | 规则 / AI；含 `verification_plan` |
| 只读验证请求 | `risk_verification_requests` | L2；`queued / running / completed / failed / cancelled` |
| POC 验证作业 | `risk_validation_jobs`（新） | L3；绑定 match ↔ `scan_jobs` |
| 证据 | `asset_observations`（L2）、`scan_candidates`（L3）、`risk_intel_match_events` | |

对前端统一成「验证记录」视图：`kind = read_only | poc`，共用 `status / result / confirmation_level` 语义。

## 4. 验证计划归一化

输入：match 的最新 fresh suggestion（AI 优先，否则 rule；`status='active'` 且 `facts_digest = match.review_facts_digest`）。

服务端派生只读视图（客户端不可提交 checks / 模板 / 目标）：

```text
RiskVerificationPlanView
  Source                ai | rule | default
  SuggestionID          int64
  Mode                  detect_only | template_scan
  ReadOnlyChecks        []string   // ⊆ allowlist，非空
  PocAvailable          bool       // 预判，不代表节点一定有模板（R1）
  PocTemplateID         string     // 即 CVE 编号
  PocUnavailableReason  string     // template_not_found | template_index_unavailable | poc_disabled
```

规则：

1. `checks` ← `suggestion.verification_plan.checks ∩ allowlist`；为空则取默认 `[http_fingerprint, version_probe]`。
2. 只有 `[tls_cert]` 时追加 `http_fingerprint`（与现有 `riskAutoVerificationChecks` 一致）。
3. 含 `nuclei_tech` → `mode=template_scan`，否则 `detect_only`。
4. `PocAvailable` = 服务端模板索引命中 **且** `risk_poc_enabled` 为真；否则给 reason。

## 5. 批量验证

### 5.1 接口

`POST /api/scan/risk/verifications/batch`（`perm.Operate`）

```json
{ "match_ids": [12, 13], "level": "read_only", "confirm_scope": true, "idempotency_key": "optional" }
```

- `match_ids` 去重，上限 200；`level ∈ read_only | poc`；`confirm_scope` 必须为 true。
- 单条 POC：`POST /api/scan/risk/matches/{id}/poc-verification`（与批量共用同一个服务端函数）。

```json
{
  "summary": { "requested": 2, "queued": 1, "reused": 0, "blocked": 1, "skipped": 0, "rate_limited": 0 },
  "items": [
    { "match_id": 12, "outcome": "queued", "kind": "read_only", "verification_id": 91,
      "checks": ["http_fingerprint", "version_probe"] },
    { "match_id": 13, "outcome": "blocked", "reason_code": "company_authorization_missing" }
  ]
}
```

`outcome ∈ queued | reused | blocked | skipped | rate_limited`。
`reason_code` 复用现有码：`company_scope_missing`、`company_authorization_missing`、`approved_scope_missing`、`target_unresolved`、`target_outside_approved_scope`、`authorization_check_failed`、`risk_verification_disabled`；新增：`poc_disabled`、`match_inactive`、`triage_closed`、`template_not_found`、`queue_full`、`plane_unsupported`、`suggestion_missing`。

### 5.2 每条的处理顺序

1. match 存在且 `active`，`triage_state ∉ {ignored, closed}` → 否则 `skipped`。
   - `level=poc` 时还要求资产 `plane='external'` → 否则 `skipped(plane_unsupported)`（R14）。
2. 同 match 同 kind 已有 `queued/running` 行 → `reused`（返回已有 id）。
3. 授权门禁 `riskVerificationAuthorizationDecision`（企业授权窗口 + 已批准范围 + 目标在范围内）→ 不通过则 `blocked`。
4. 队列容量：同 kind 的 `COUNT(queued) ≥ MAX_QUEUE` → `rate_limited`。
5. 归一化计划（§4）→ 插入 `queued` 行（只读 → `risk_verification_requests`；POC → `risk_validation_jobs`），记录 `requested_by` 与 idempotency。

每条独立事务、独立结果；批量可跨企业，但每条按自己的企业做门禁。`verification_gate`（summary）只是自动路径的口径（R10）。

### 5.3 幂等

- 批量无落表：每条把 `idempotency_key` 派生为 `batch:<key>:<match_id>` 写入对应表；重放时命中唯一索引 → 返回既有行（`reused`）。
- `blocked / skipped / rate_limited` 是瞬时判定，重放时重算，不承诺一致。
- 无 key 时按普通请求处理（受活动唯一索引保护，不会重复创建）。

## 6. 队列与派发器

把「创建即执行」换成「排队 + 派发」，落在 `riskVerificationReaper.sweep`（单例，30s）：

```text
sweep:
  1. ExpireRiskVerificationRequests（deadline 到期 → failed/deadline_exceeded）
     + expire 到期的 risk_validation_jobs
  2. reconcile：任务/作业终态 → 完成或失败（含证据回写）
  3. dispatch（只读）：free = MAX_CONCURRENT − COUNT(DISTINCT running task_id) − 未绑定任务的 running 请求数
     按 (company_id, asset_ref_id) 分组领取最多 free 组、每组最多 20 条 queued 请求；同资产已有活动请求时跳过：
       - 重读 facts：inactive / 换公司 → fail
       - riskVerificationExecutionAllowed 不过 → fail(code)
       - 每组一个 spawnRiskVerificationTask，批量 AttachTask；共享任务逐请求执行
  4. dispatch（POC）：见 §7.3
```

要点：

- `createRiskVerificationInternal` 不再直接 `spawnRiskVerificationTask`；自动路径 `runRiskAutoVerifications` 也只入队（受 `MAX_QUEUE` 限制）。
- `CreateRiskVerificationRequest` 的并发锁保留，但比较口径改为「`running` 数 vs `MAX_CONCURRENT`」+「`queued` 数 vs `MAX_QUEUE`」；server 侧 `createRiskVerificationInternal` 里同样按 `queued + running` 预检 `verifyMaxRunning` 的旧逻辑一并改掉。
- 选行 + 状态更新同事务，`FOR UPDATE SKIP LOCKED`，多实例安全；`COUNT(running)` 按共享 `task_id` 去重，避免一个任务内 20 条请求占满 20 个并发槽。
- 派发前**重新**跑门禁（授权 / 范围 / 开关 / 绑定），失败只终结当前请求并写 `error_code`，同组其他请求继续。
- 绑定任务允许部分成功：领取到绑定之间被取消或过期的请求不阻断同组仍有效的请求；全部失效时创建的任务直接记失败。

新增配置：

| 配置 | env | 默认 | 说明 |
| --- | --- | --- | --- |
| 只读并发上限 | `SUNCROW_RISK_VERIFY_MAX_CONCURRENT`（已有，默认 1） | 1 | 同时运行中的只读验证任务数；共享任务内多条请求只计一个槽 |
| POC 并发上限 | `SUNCROW_RISK_POC_MAX_CONCURRENT`（新） | 1 | 同时 `running` 的 POC 验证作业（与只读分开，互不占用） |
| 队列上限 | `SUNCROW_RISK_VERIFY_MAX_QUEUE`（新） | 200 | 每 kind 同时 `queued` 的行数 |
| POC 开关 | `SUNCROW_RISK_POC`（新） + pg setting `risk_poc_enabled` | false | L3 总开关 |

## 7. L3：POC 验证作业（扫描作业联动）

### 7.1 模板解析：按 id，不按路径（R1）

- 服务端对 `/opt/nuclei-templates`（服务端镜像自带）建**只读索引**：遍历 `*.yaml` 取 `id:`，只收 `CVE-\d{4}-\d+`。索引仅用于 UI 预判（`PocAvailable`）与展示，不承诺节点侧一定有该模板。
- 作业执行时由 **节点** 用 nuclei 的 `-id <CVE>` 过滤模板；scan-engine 镜像的模板集是执行事实来源。
- 前置任务：把 `Dockerfile.scan-engine` 的 `NUCLEI_TEMPLATES_VERSION` / `NUCLEI_VERSION` 与 `Dockerfile` 对齐（当前 `v10.1.0` / `3.3.7` vs `v10.5.1` / `v3.11.1`）；未对齐期间 `PocAvailable` 只是提示，命中/未命中以节点为准。
- 节点侧没有任何模板匹配该 id → job 失败 → `inconclusive` + `error_code=template_unavailable`（**不是** `not_reproduced`）。

### 7.2 作业形态

- 新增内置 profile `risk-poc-verify`：单 stage `vulnerability` / nuclei / `input=http_url`；参数保守：`rate` 取节点默认或更低、`timeout 10`、`retry 1`、`severity` 全量。
- 分组合并：同一 `(company_id, asset_ref_id)` 的 queued validation 合并进一个 `scan_job`，每组最多 20 条（`riskPOCMaxTemplatesPerJob`，模板去重）；每次 sweep 最多为 `POC_MAX_CONCURRENT` 个组创建扫描作业。每个 validation 行仍保留自己的 `match_id / cve_id / template_id`，共享 `scan_job_id`，证据按各自模板独立回写（R15）。
- 每作业参数注入：`scan_jobs.options.risk_poc = {cve_id, template_id, template_ids, match_ids, items}`（`cve_id/template_id` 保留首条兼容单条读取，`items` 列出每条 validation 的 `match_id / validation_id / cve_id / template_id`）；`ensureScanSteps` 仅对 `engine=nuclei` 的 stage 合并：
  - `params.template_ids = [去重后的模板 id 列表]`（节点按 `-id` 逗号拼接）
  - `params.templates` 不显式给（沿用节点默认基线模板目录：`http/cves`、`http/cnvd`、`http/vulnerabilities` 等，配合 `-id` 过滤）
- 节点改动：`cmd/suncrow-scan-node` 的 nuclei 参数组装支持 `template_ids → -id`（`splitTemplateList`，与 `templates` 同风格），并补单测。
- Scope 只装一个目标：match 资产解析出的主机（与 `riskReviewHost` 同源）。有资产 URL 时用 `{urls:[asset_url]}`；没有资产 URL 时按资产 IP + 端口构造唯一 URL（端口未知按 80、`443/8443` 用 `https`），保证 `input=http_url` 的 stage 能生成工作项；写 `company_id`。
- `asset_plane='external'`（R14）；`target_source='risk_match'`（迁移 `DROP CONSTRAINT IF EXISTS scan_jobs_target_source_check` 后重建，加入 `'risk_match'`，并加进 `scan.ValidTargetSource`）；`target_source_ref={match_id, asset_ref_id, cve_id, match_ids, template_ids}`。
- 节点放置沿用默认 `local_only`。
- 同一 match 任意时刻最多 1 个活动 validation job（部分唯一索引）。

### 7.3 状态机、派发、回收、取消

```text
queued ──dispatch──▶ running ──job terminal──▶ completed | failed
   │                    │
   └────── cancel ──────┴─▶ cancelled
deadline_at 到期 → failed(deadline_exceeded)
```

- 派发（同一 reaper sweep）：`free = POC_MAX_CONCURRENT − COUNT(DISTINCT scan_job_id)`；按 `(company_id, asset_ref_id)` 分组领取 queued validation（每组最多 20 条，组内按 id；该资产已有 running validation 或活动 validation 已绑定扫描作业时本轮跳过，保证同资产分批串行执行）；逐条校验 match active、授权门禁（同 §5.2）、`risk_poc_enabled`、模板 id 仍在索引 → 每组 `CreateScanJob` + 批量写回 `scan_job_id` + `StartScanJob`。组内预检失败的行单独 `failed`，不影响同组其他行。
- `CreateScanJob` / `StartScanJob` 失败（含 local 节点不可用）→ `failed(scan_node_unavailable | job_create_failed)`，不留在 `queued`（R13）。
- 回收：sweep 查活动 validation job 的 `scan_jobs.status`；终态则按 §7.4 判定，写 `result / confirmation_level / conclusion_note / error_code`，状态只从 `queued/running` 迁出（晚到的回调不会覆写终态）。
- 取消：`POST` 取消 → `CancelRiskVerificationRequest` 同款语义：行置 `cancelled`；仅当同一 `scan_job_id` 下已无 queued/running validation 时才 `CancelScanJob(scan_job_id)`，其余共享该作业的验证继续执行。
- 截止：`deadline_at`（默认取 `riskReviewVerifyDefaultWindow` 30 分钟 + 宽限），到期由 sweep 置 `failed(deadline_exceeded)`；仅当共享 `scan_job_id` 下无其他活动 validation 时才取消 scan job。

### 7.4 结果判定（确定性，不交给模型）

读 `scan_jobs.status` 与 `scan_candidates`（`job_id = scan_job_id`）：

| 条件 | result | confirmation_level |
| --- | --- | --- |
| 存在候选：`lower(template_id) = lower(cve_id)` 且 `asset_key` 等于匹配资产主机名（小写、不含端口；必要时回退解析 `data->>'host'`） | `confirmed` | `exploited` |
| job `completed` 且该 job 没有 failed 的 work item，且无上述候选 | `not_reproduced` | — |
| job `failed` / `partial` / 取消 / 超时 / 模板不可用（无模板匹配 id） | `inconclusive` | — |

补充：

- `scan_candidates` 跨 job 去重：重复候选仍有自己的 `job_id`（`duplicate_of` 指向规范行），按 `job_id` 查不会漏；`template_id` 是新列（R6）。
- 只有「作业确实完整跑完」才能说 `not_reproduced`；其余一律 `inconclusive` 并带 `error_code`（R2）。
- 同一 `scan_job` 承载多个模板时，若 job 为 `partial` 或任一 work item 失败，组内未命中行统一判 `inconclusive(job_partial)`，不把部分执行误报为 `not_reproduced`。
- 判定只读数据，不改 `scan_candidates.state`（候选状态由扫描/复核侧自行管理）。

### 7.5 证据回写

新 `ApplyRiskValidationJobEvidence(ctx, validationJobID)`，与 `ApplyRiskVerificationEvidence` 同构：

- `confirmed/exploited` → `evidence_level=confirmed_exploited`、`exploitability_state=verified`（只升不降）。
- `not_reproduced` → 若当前不是 `verified` → `exploitability_state=failed`。
- `inconclusive` → 若当前是 `not_tested` → `inconclusive`。
- 单事务：校验引用（扩展 `validateRiskEvidenceReferenceTx` 接受 `scan_candidate` / `scan_job`）→ 更新 match（`revision = revision + 1`，带 `WHERE revision=$old` 乐观锁，与现有函数一致）→ 写 `risk_intel_match_events(event_kind='evidence', reference_kind='scan_candidate'|'scan_job', reference_id, actor_kind='system', suggestion_id, task_id=NULL, reason)`。
- 幂等：目标状态与当前一致时不写事件、不 bump revision。
- 永不改 `triage_state`。

### 7.6 与 finding 的关系（R9）

- 命中不自动等于 finding：`scan_candidates` 保持「未复核的扫描结果」语义；本轮 L3 不自动建 finding。
- 已有 finding 关联（`risk_intel_finding_links`）的 match，证据展示里引用这些 finding。
- 「从验证结果创建 finding」一键：需先扩展 `CreateFindingFromRisk`（允许 `task_id` 为空 + 记录 `scan_job_id`/来源），属 Phase C，不与本轮混做。

### 7.7 开关与授权

- L3 总开关：pg setting `risk_poc_enabled`（env `SUNCROW_RISK_POC`，默认 false），可在系统设置里切换；关闭时批量 POC 条目直接 `skipped(poc_disabled)`。
- L3 永不自动：`verify_auto` 只影响 L2。
- 授权：与 L2 共用 `riskVerificationAuthorizationDecision`；创建时、派发前各一次；授权失效 → `failed(company_authorization_missing)` 等。

## 8. 复核—验证闭环（R8）

```
suggestion(verification_plan)
   → 批量/单条验证（L2 / L3）
   → 证据回写（evidence_level / exploitability_state, revision+1, event）
   → 下一轮 riskReviewSweep 刷新 review_facts_digest
   → 旧 suggestion 的 facts_digest 不再匹配 → stale
   → 规则/AI 复核按新事实重跑（可 refreshOutdated）
```

这是期望行为：验证结果会改变后续复核的判断依据。注意回写是单调的，重跑复核不会把 `verified` 降级。

## 9. UI 工作流

### 9.1 风险队列（批量）

- 每行复选框 + 表头全选当前页；筛选/翻页时清空选中。
- 选中后出现批量操作条：`已选 N 条` + `批量只读验证` + `批量 POC 验证`（`poc_disabled` 或无模板时禁用并提示）+ `清空`。
- 批量确认弹窗：列出 CVE、资产、将用的 checks / POC 模板；勾选「仅验证已授权范围内的目标」；提交后展示结果面板（`queued / reused / blocked / skipped / rate_limited` 及原因），可一键筛选「只看本次入队」。
- 行内验证状态徽标：排队中 / 验证中 / 已确认（present / exploited）/ 未复现 / 无法判定。

### 9.2 详情

- 展示归一化方案：「建议验证方案：checks… / 模式…」。
- 「发起只读验证」保留单条弹窗，checks 预填归一化计划。
- 「升级为 POC 验证作业」仅 `PocAvailable` 时可点；确认弹窗显示 CVE、模板 id 与唯一目标。
- 验证记录列表合并 L2/L3（`kind` 标签），各带状态、结果、证据与取消；L3 提供「查看扫描作业」链接。

## 10. 数据模型（迁移 0158）

- 新表 `risk_validation_jobs`：

```text
id, match_id, cve_id, asset_ref_id, company_id, suggestion_id,
scan_job_id, scan_profile_id, template_id, requested_by, idempotency_key,
status (queued|running|completed|failed|cancelled),
result (''|confirmed|not_reproduced|inconclusive),
confirmation_level (''|exploited),
conclusion_note, error_code, error,
created_at, started_at, finished_at, deadline_at
```

  索引：`(match_id, created_at DESC)`、`(status)`、`(scan_job_id)`；部分唯一索引 `uq_risk_validation_active ON (match_id) WHERE status IN ('queued','running')`。
- `scan_jobs.target_source`：`DROP CONSTRAINT IF EXISTS scan_jobs_target_source_check` 后重建，加入 `'risk_match'`；`scan.ValidTargetSource` 同步。
- `scan_candidates` 增加 `template_id TEXT NOT NULL DEFAULT ''`（R6），并加索引 `(job_id, template_id)`；`insertScanCandidate` 两条 INSERT 都写这一列。
- `risk_intel_match_events.event_kind` 复用 `evidence`，不新增取值。
- `risk_verification_requests` 不加列。
- `tasks.task_mode` 不改（L3 走 scan_jobs，不走 tasks）。

## 11. 稳定性保障

- 幂等：批量 per-item 派生 key；活动唯一索引；同 match 同 kind 复用；证据回写幂等。
- 授权：创建时、派发前、执行前各校验一次（`riskVerificationExecutionAllowed` 继续生效）。
- 并发：`MAX_CONCURRENT`（L2 只读）与 `POC_MAX_CONCURRENT`（L3 作业）分开计数，互不占用；`MAX_QUEUE` 按 kind 限制排队；扫描作业内部并发由 scan 平面调度。
- 超时：`deadline_at` 到期由 reaper 收尾并取消 task / scan job。
- 取消：queued 直接 `cancelled`；running 同步取消 task / scan job；终态只出不进。
- 观测：`/review/summary` 增加 `verification_queue {queued, running, capacity, queue_limit}`、`poc {enabled, templates_indexed}`；日志前缀沿用 `[risk-verify]` / `[risk-review]`。
- 重启恢复：queued 行天然可续；running 行由 deadline reaper 收尾；scan job 由 scan 平面租约机制恢复。

## 12. 验收

后端（PG 测试）：

- 批量：active / inactive / 已关闭 / 已有活动请求 / 未授权 / 队列满 / `poc_disabled` 混合输入 → 每项 outcome 与 reason code 正确，互不回滚。
- 幂等：同 `idempotency_key` 重放不重复建。
- 派发器：queued 在并发额度内被拉起；额度满不派发；派发前授权失效 → failed 且 code 正确；`MAX_QUEUE` 生效。
- validation job：模板命中 → `confirmed/exploited`；job `completed` 无候选 → `not_reproduced`；job failed/partial → `inconclusive` + code；模板不可用 → `inconclusive(template_unavailable)`；重复 sweep 不重复写 event。
- 取消 / 超时：queued/running 取消后不再派发、不再回写；到期置 failed 并取消 scan job。
- 节点：`template_ids → -id` 参数拼装单测。

前端：多选 → 批量确认 → 结果面板；筛选后选中清空；无模板/开关关闭时禁用；`tsc`、`biome`、`i18n`、`next build` 通过。

## 13. 分期与开放问题

Phase A（只读闭环稳固）：

1. 队列 + 派发器（只读）；`CreateRiskVerificationRequest` 口径改造；单条接口改为入队；`runRiskAutoVerifications` 改入队。
2. 归一化 plan 视图 + 批量只读 API + 前端多选批量。
3. 测试、提交、部署。

Phase B（POC 联动）：

4. 前置：对齐两侧 nuclei / templates 版本（或明确接受 skew 并保留 `-id` + `template_unavailable` 兜底）。
5. 迁移 0158（`risk_validation_jobs`、`target_source` 放宽）；模板索引；`risk-poc-verify` profile；`ensureScanSteps` 注入 `template_ids`；节点 `-id` 支持。
6. validation job 派发 / 回收 / 证据回写 / 取消；`risk_poc_enabled` 开关。
7. 前端：批量 POC、升级为 POC 验证作业、验证记录合并列表。
8. 测试、提交、部署。

Phase C（可选）：

9. 从验证作业创建 finding（`task_id` 可空 + 来源字段）。
10. 按企业白名单的「只读 inconclusive 后自动升级 POC」策略（默认关闭）。

已决议：

- 内置 `risk-poc-verify` profile 保持在工作流页可见，作为「POC 验证」内置工作流；不引入 hidden 列（R12）。
- 扫描引擎与服务端的 nuclei / templates 已对齐到 `v3.11.1` / `v10.5.1`。

## 14. 非目标

- 不把 L1 AI 复核或规则复核变成执行器；模型不能选模板或目标。
- L3 POC 不进入默认后台自动路径：必须显式触发（单条或批量）。
- 不修改历史匹配、不自动改 `triage_state`、不自动创建 finding。
- 不复用 `risk_verify` 任务执行利用模板：`risk_verify` 保持纯只读语义。
- 不做 batch 落表；POC 可在同一 `scan_job` 内承载同一资产的多条 match 验证（模板去重），每条 validation 仍按 match 独立记录结果与归因。
