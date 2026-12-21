# 风险验证工作流：批量验证与受控扫描作业联动

状态：设计稿（待评审后实施）
关联：`docs/risk-review-next-optimization.zh-CN.md`（P0/P1 已落地；本文件细化其 P2「扫描作业联动」，并补上「批量验证」）

## 0. 一句话

复核只负责「判断 + 给出验证方案」；验证有两条执行通道——**只读验证**（已有，服务端受限探测）与 **POC 验证作业**（新增，扫描平面 nuclei CVE 模板）。两条通道从同一个「验证队列」派发、用同一套语义回写证据，并支持在风险队列里多选后**批量**发起，不需要逐条手动点。

## 1. 现状盘点

已落地：

- L0 规则复核 + L1 AI 复核产出 `risk_review_suggestions`：`verdict`、`recommended_action`、`verification_plan {goal, checks}`。
- L2 只读验证：`risk_verification_requests` + `risk_verify` 受限任务（服务端执行，模型无工具）。checks 白名单：`http_fingerprint`、`version_probe`、`nuclei_tech`（仅技术识别模板）、`tls_cert`。
- 结果回写：`ApplyRiskVerificationEvidence` 单调更新 match 的 `evidence_level` / `exploitability_state`，并写 `risk_intel_match_events`；不改 `triage_state`。
- 单条手动发起：`POST /api/scan/risk/matches/{id}/verification`，创建后立刻派生子任务。
- 自动只读验证：`SUNCROW_RISK_VERIFY_AUTO` 打开时，对 fresh + `likely_affected`/`needs_verification` + `recommended_action=verify` 的候选创建请求；受 `SUNCROW_RISK_VERIFY_MAX_CONCURRENT`（默认 1）与授权门禁约束；`/review/summary` 的 `verification_gate` 解释阻塞原因。
- 扫描平面：`scan_jobs` / `scan_profiles` / `scan_steps` / `scan_nodes`；nuclei 阶段支持显式 `templates` 路径与 `severity` 等参数；引擎输出落 `scan_candidates`（**不是** finding）。
- 风险 ↔ finding：`risk_intel_finding_links`（`manual` / `created_from_risk`）、`CreateFindingFromRisk`。

缺口：

1. **只能单条发起**：没有多选批量入口，每条都要在详情弹窗里选 checks。
2. **创建即派发**：`createRiskVerificationInternal` 建完请求马上 `spawnRiskVerificationTask`；没有排队，并发满时直接返回 `ErrRiskVerificationLimit`。批量必然大面积被拒。
3. **只读验证无法确认可利用**：`nuclei_tech` 只有白名单里的技术识别模板，AI 建议也明确不执行利用。
4. **扫描作业与风险完全脱节**：没有 job ↔ match 关联，nuclei 命中不会回到风险。
5. **两条路径的 checks 口径不一致**：自动路径用 `riskAutoVerificationChecks(plan)`，手动弹窗默认 `http_fingerprint + version_probe`。

## 2. 对象与状态

| 对象 | 存储 | 说明 |
| --- | --- | --- |
| 风险匹配 | `risk_intel_matches` | CVE × 资产；`evidence_level` / `exploitability_state` / `triage_state` / `revision` |
| 复核建议 | `risk_review_suggestions` | 规则 / AI；含 `verification_plan` |
| 只读验证请求 | `risk_verification_requests` | L2；`queued / running / completed / failed / cancelled` |
| POC 验证作业 | `risk_validation_jobs`（新） | L3；绑定 match ↔ `scan_jobs` |
| 证据 | `asset_observations`（L2）、`scan_candidates`（L3）、`risk_intel_match_events` | |

对前端统一成「验证记录」视图：`kind = read_only | poc`，共用 `status / result / confirmation_level` 语义。

## 3. 验证计划归一化

输入：match 的最新 fresh suggestion（AI 优先，否则 rule；`status='active'` 且 `facts_digest` 与 match 同步）。

服务端派生只读视图（客户端不可提交 checks / 模板 / 目标）：

```text
RiskVerificationPlanView
  Source              ai | rule | default
  SuggestionID        int64
  Mode                detect_only | template_scan
  ReadOnlyChecks      []string   // ⊆ allowlist，非空
  PocAvailable        bool
  PocTemplateID       string     // 即 CVE 编号
  PocUnavailableReason string    // template_not_found | template_index_unavailable
```

规则：

1. `checks` ← `suggestion.verification_plan.checks ∩ allowlist`；为空则取默认 `[http_fingerprint, version_probe]`。
2. 只有 `[tls_cert]` 时追加 `http_fingerprint`（与现有 `riskAutoVerificationChecks` 一致）。
3. 含 `nuclei_tech` → `mode=template_scan`，否则 `detect_only`。
4. `PocAvailable` 由 §6.1 的模板索引精确解析结果决定。

## 4. 批量验证

### 4.1 接口

`POST /api/scan/risk/verifications/batch`（`perm.Operate`）

```json
{ "match_ids": [12, 13], "level": "read_only", "confirm_scope": true, "idempotency_key": "optional" }
```

- `match_ids` 去重，上限 200；`level ∈ read_only | poc`；`confirm_scope` 必须为 true。
- `idempotency_key` 可选，同一 key 重放返回首次结果，不重复创建。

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
`reason_code` 复用现有码：`company_scope_missing`、`company_authorization_missing`、`approved_scope_missing`、`target_unresolved`、`target_outside_approved_scope`、`authorization_check_failed`、`risk_verification_disabled`；新增：`match_inactive`、`triage_closed`、`template_not_found`、`queue_full`。

### 4.2 每条的处理顺序

1. match 存在且 `active`；`triage_state` 非关闭态 → 否则 `skipped`。
2. 已有同 match 同 kind 的活动请求/作业（`queued`/`running`）→ `reused`（带回已有 id）。
3. 授权门禁 `riskVerificationAuthorizationDecision`（企业授权窗口 + 已批准范围 + 目标在范围内）→ 不通过则 `blocked`。
4. 队列容量：`COUNT(queued) ≥ SUNCROW_RISK_VERIFY_MAX_QUEUE`（默认 200）→ `rate_limited`。
5. 归一化计划（§3）→ 插入 `queued` 行（只读 → `risk_verification_requests`；POC → `risk_validation_jobs`），记录 `requested_by` 与 idempotency。

每条独立事务：部分失败不回滚其它条目。

### 4.3 并发与公平

- 手动批量、自动只读验证、重试共用同一个队列与同一个并发上限 `SUNCROW_RISK_VERIFY_MAX_CONCURRENT`。
- 先到先得（`ORDER BY id`），自动路径也不再直接派发。
- 单条接口保留，但同样改为「入队」，返回的 request 状态为 `queued`。

## 5. 队列与派发器

把「创建即执行」换成「排队 + 派发」，挂在现有 risk-review worker 的 tick 上（单实例角色下天然串行）：

```text
tick:
  1. reaper: ExpireRiskVerificationRequests（deadline 到期 → failed/deadline_exceeded）
             取消优先（cancel_requested_at 存在 → cancelled）
  2. free = max_concurrent − COUNT(status='running')
  3. 对 queued 请求按 id 取 free 条：
       - 重读 facts：已 inactive / 换公司 → fail（risk_match_inactive / company_binding_changed）
       - riskVerificationExecutionAllowed 不通过 → fail(code)
       - spawnRiskVerificationTask + AttachTask（queued → running）
  4. risk_validation_jobs 同理（§6.3）
```

要点：

- 派发前**重新**跑门禁：授权过期、范围变化、开关关闭都在这一步拦住并写明 reason code。
- 选行与状态更新同事务（`FOR UPDATE SKIP LOCKED`），多实例也安全。
- 失败原因写 `error_code`，不静默丢弃。

## 6. L3：POC 验证作业（扫描作业联动）

### 6.1 CVE → nuclei 模板索引

- 服务端镜像与 scan-engine 镜像都烤入了同一套 nuclei-templates（`/opt/nuclei-templates`）。
- 服务端启动后懒加载一次索引：遍历 `*.yaml`，取模板 `id:` 字段（缺失回退文件名），只收录形如 `CVE-\d{4}-\d+` 的 id。
- 解析规则：模板 id 与 `match.cve_id` 大小写不敏感**完全相等**才可用；不做关键字或目录猜测。
- 索引不可用 → `PocAvailable=false, reason=template_index_unavailable`；查不到 → `template_not_found`。
- 节点上模板路径缺失 → 作业 `failed(template_missing)` → 结果 `inconclusive`。

### 6.2 作业形态

- 新增内置 profile `risk-poc-verify`：单 stage `vulnerability` / nuclei / `input=http_url`，保守速率与超时（timeout 10、retries 1，rate 不超过节点默认上限）。
- 每作业参数：`scan_jobs.options.risk_poc = {match_id, cve_id, template_path}`；`ensureScanSteps` 仅对 `engine=nuclei` 的 stage 把 `template_path` 合并为 `params.templates=[path]`，其它 stage 不受影响。
- Scope 只装一个目标：match 资产解析出的主机（与 `riskReviewHost` 同源逻辑），`{urls:[url]}` 或 `{ips:[ip]}`；同时写 `company_id`。
- `target_source='risk_match'`（迁移放宽 CHECK）；`target_source_ref={match_id, asset_ref_id, cve_id}`。
- 节点放置沿用作业默认（`local_only`）。
- 同一 match 任意时刻最多 1 个活动 validation job（部分唯一索引）。

### 6.3 状态机与派发

```text
queued ──dispatch──▶ running ──job terminal──▶ completed | failed
   │                    │
   └────── cancel ──────┴─▶ cancelled
deadline_at 到期 → failed(deadline_exceeded)
```

- 派发：校验 match active、授权门禁（同 §4.2）、模板仍可解析 → `CreateScanJob` + `StartScanJob` → 写回 `scan_job_id`。
- 终态回收：sweeper 扫描活动行中 `scan_job` 已终态的，做 §6.4 判定。
- 取消：取消 validation job → `CancelScanJob` → `cancelled`。

### 6.4 结果判定（确定性，不交给模型）

| 条件 | result | confirmation_level |
| --- | --- | --- |
| `scan_candidates` 中 `template_id == CVE`（大小写不敏感）且 host == 目标 host | `confirmed` | `exploited` |
| job `completed` 且无上述候选 | `not_reproduced` | — |
| job `failed` / 模板缺失 / 超时 / 取消 | `inconclusive`（或 `failed` 终态） | — |

回写（新 `ApplyRiskValidationJobEvidence`，语义对齐 `ApplyRiskVerificationEvidence`）：

- `confirmed/exploited` → `evidence_level=confirmed_exploited`、`exploitability_state=verified`（只升不降）。
- `not_reproduced` → 若当前不是 `verified`，`exploitability_state=failed`。
- 写 `risk_intel_match_events(event_kind='evidence', reference_kind='scan_candidate'|'scan_job', reference_id=..., actor_kind='system')`。
- 绝不修改 `triage_state`。

### 6.5 与 finding 的关系

- 命中不自动等于 finding：`scan_candidates` 保持「未复核的扫描结果」语义。
- 已有 finding 关联（`risk_intel_finding_links`）的 match，证据引用现有 finding。
- 详情页提供「从验证结果创建 finding」一键，复用现有 `CreateFindingFromRisk`（`created_from_risk`）。自动建 finding 的规则不在本轮。

## 7. UI 工作流

### 7.1 风险队列（批量）

- 每行复选框 + 表头全选当前页；筛选/翻页时清空选中。
- 选中后出现批量操作条：`已选 N 条` + `批量只读验证` + `批量 POC 验证`（无可用模板时禁用并提示）+ `清空`。
- 批量确认弹窗：列出 CVE、资产、将用的 checks / POC 模板；勾选「仅验证已授权范围内的目标」；提交后展示结果面板（`queued / reused / blocked / skipped / rate_limited` 及原因），可一键筛选「只看本次入队」。
- 行内验证状态徽标：排队中 / 验证中 / 已确认（present / exploited）/ 未复现 / 无法判定。

### 7.2 详情

- 展示归一化方案：「建议验证方案：checks… / 模式…」。
- 「发起只读验证」保留单条弹窗，checks 预填归一化计划。
- 「升级为 POC 验证作业」仅 `PocAvailable` 时可点；确认弹窗显示 CVE、模板与唯一目标。
- 验证记录列表合并 L2/L3（`kind` 标签），各带状态、结果、证据与取消；L3 提供「查看扫描作业」链接。

## 8. 数据模型（迁移 0158）

- 新表 `risk_validation_jobs`：

```text
id, match_id, cve_id, asset_ref_id, company_id, suggestion_id,
scan_job_id, scan_profile_id, template_id, template_path,
requested_by, idempotency_key,
status (queued|running|completed|failed|cancelled),
result (''|confirmed|not_reproduced|inconclusive),
confirmation_level (''|exploited),
conclusion_note, error_code, error,
created_at, started_at, finished_at, deadline_at
```

  索引：`(match_id, created_at DESC)`、`(status)`、`(scan_job_id)`；部分唯一索引 `uq_risk_validation_active ON (match_id) WHERE status IN ('queued','running')`。
- `scan_jobs.target_source` 的 CHECK 放宽，加入 `'risk_match'`。
- `risk_intel_match_events.event_kind` 复用 `evidence`，不新增取值。
- `risk_verification_requests` 不加列。

## 9. 稳定性保障

- 幂等：batch key；活动请求唯一索引；同 match 同 kind 复用。
- 授权：创建时、派发前、执行前各校验一次（`riskVerificationExecutionAllowed` 继续生效）。
- 并发：全局 `max_concurrent`（running 计数）+ `max_queue`（queued 计数）；扫描作业并发由 scan 平面自身调度。
- 超时：`request.deadline_at`、validation job `deadline_at`，到期由 reaper 收尾。
- 取消：queued 直接 `cancelled`；running 同步取消 task / scan job。
- 观测：`/review/summary` 增加 `verification_queue {queued, running, capacity, queue_limit}` 与 `poc_templates {indexed, indexed_at}`；日志前缀沿用 `[risk-verify]` / `[risk-review]`。
- 重启恢复：queued 行天然可续；running 行靠 deadline/lease reaper；scan job 由 scan 平面租约机制恢复。

## 10. 验收

后端（PG 测试）：

- 批量：active / inactive / 已关闭 / 已有活动请求 / 未授权 / 队列满 混合输入 → 每项 outcome 正确且互不回滚。
- 幂等：同 `idempotency_key` 重放不重复建。
- 派发器：queued 在并发额度内被拉起为 running；额度满不派发；派发前授权失效 → failed 且 `error_code` 正确。
- validation job：模板索引命中/未命中；有候选 → `confirmed/exploited`；无候选 → `not_reproduced`；job failed → `inconclusive`；回写单调、重复 sweep 不重复写 event。
- 取消：queued/running 取消后不再派发、不再回写。

前端：多选 → 批量确认 → 结果面板；筛选后选中清空；无 POC 模板时按钮禁用；`tsc`、`biome`、`i18n`、`next build` 通过。

## 11. 分期

Phase A（只读闭环稳固，风险最低）：

1. 队列 + 派发器（只读）；单条接口改为入队。
2. 归一化 plan 视图 + 批量只读 API + 前端多选批量。
3. 测试、提交、部署。

Phase B（POC 联动）：

4. 迁移 0158、模板索引、`risk-poc-verify` profile 与 options 注入。
5. validation job 派发 / 回收 / 证据回写。
6. 前端：升级为 POC 验证作业、验证记录合并列表。
7. 测试、提交、部署。

Phase C（可选）：

8. 报告/导出引用 validation 结果；按企业白名单的自动升级策略（默认关闭）。

## 12. 非目标

- 不把 L1 AI 复核或规则复核变成执行器；模型不能选模板或目标。
- L3 POC 不进入默认后台自动路径：必须显式触发（单条或批量）。
- 不修改历史匹配、不自动改 `triage_state`、不自动创建 finding。
- 不复用 `risk_verify` 任务执行利用模板：`risk_verify` 保持纯只读语义。
