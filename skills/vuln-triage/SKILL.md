---
name: vuln-triage
description: >
  Evidence-first triage of security findings: deduplicate repeated observations, judge proof strength,
  recommend severity and disposition, and apply status changes only with operator approval. Uses
  Suncrow's read-only MCP tools or REST API when available, and exported findings JSON/CSV from any
  scanner otherwise. Use when asked to triage a vulnerability queue, confirm or reject findings, merge
  duplicates, or set severity. Not for writing the final report — use pentest-report; not for deploying
  Suncrow — use suncrow-scan-ops.
---

# 漏洞研判（evidence-first triage）

把一个 finding 队列变成一份有依据的研判结论：哪些是真的、哪些是重复、哪些证据不足、各自该定什么级、下一步状态是什么。**研判不是「把状态改成 confirmed」**——状态只是人工处置，证据强度由独立字段决定。
有 Suncrow 时优先用它（「Suncrow 模式」，字段语义以 [`references/suncrow-finding-model.md`](references/suncrow-finding-model.md) 为准）；没有 Suncrow 时用导出的 findings JSON / CSV 或文本走通用流程。

## 输入与模式

- **Suncrow 模式（优先）**：已配置 Suncrow 只读 MCP（`suncrow_list_findings`、`suncrow_get_finding`），或能访问控制台 REST API（`/api/exploration/findings...`，需操作员提供会话 Bearer token）。读操作见 [`references/suncrow-finding-model.md`](references/suncrow-finding-model.md)。
- **通用模式**：没有 Suncrow 时，用导出的 findings JSON / CSV（Suncrow 导出或其它扫描器）或用户粘贴的 finding 文本；缺的字段一律视为未知，写 `UNVERIFIED`，不要臆造。
- 只读优先：`suncrow_list_findings` / `suncrow_get_finding` 是只读的；写操作（PATCH / bulk）只能在**用户明确要求并确认**后执行。

## Workflow

1. **拉取队列（只读）**

   - MCP：`suncrow_list_findings`，常用参数 `status`（如 `pending`、`confirmed`）、`severity`、`report_state`、`verification_status`、`vulnclass`、`task_id`、`q`、`sort`（`severity` 或 `time`）、`include_duplicates`（默认 `false`，重复观测被隐藏）、`page` / `limit`（默认 20，最大 100）。
   - REST：`GET /api/exploration/findings?status=pending&sort=severity&page=1&limit=50`，响应为 `{items,total,page,page_size}`。不带 `page`/`limit` 时返回最多 500 条的裸数组。
   - 先向用户确认本次研判范围（哪个 task / company / 状态 / 严重度），把范围写进输出。

2. **逐条打开详情（只读）**

   - MCP：`suncrow_get_finding {id}`；REST：`GET /api/exploration/findings/{finding_id}`。
   - 列表投影**不含** `evidence` / `report` / `report_zh` / `verification_note` / `counterevidence` / `confidence_rationale` / `traffic_bindings`（它们被有意清空）。需要这些字段时一定调详情接口。
   - 需要看绑定流量时（REST）：`GET /api/exploration/findings/{finding_id}/traffic` 取有序绑定与 `version`；`GET .../traffic/{binding_id}` 看快照元数据；`GET .../traffic/{binding_id}/body?side=request|response&offset=0&length=8192` 分段读正文（每段最多 8192 字节）。MCP 的 `suncrow_get_finding` 会清空流量头快照，正文读取需走 REST 或 UI。
   - **ID 规则**：`finding_id` 是独立 findings 表 id（详情、流量、PATCH 都用它）；列表里 `id` 在 task 上下文（`?task=<id>`）下可能是 exploration node id。不要把二者混用。

3. **证据强度检查**（逐条回答，写入研判表；字段定义见 [`references/suncrow-finding-model.md`](references/suncrow-finding-model.md)）

   - `traffic_count`：是否绑定了流量证据；`0` → 只能写「no bound traffic evidence」，非 HTTP 场景可接受但需在结论中说明。
   - `poe_level`（0–4）：0 未声明、1 报错/时延/响应差异、2 结构性操作（布尔/UNION/解析差异）、3 实际数据被取出、4 关键影响（管理员凭据、代码执行）。`< 3` 不得称为已验证。
   - `verification_status`：`verified` / `unverified` / `blocked` / `not_assessed` / `false_positive`。**`verified` 只表示引文可在绑定的响应体里逐字定位（且 poe_level ≥ 3），不等于声明级证明**；声明级证明看任务作用域的 `server_verified`（绑定角色为 `proof`/`verification` 且流量属于同一 task）。把「引文可定位」和「声明被证明」分开写。
   - `report_stale`：`true` 表示证据在报告写完后变化过（`evidence_version != report_evidence_version`），报告需要重写。
   - `counterevidence` / `confidence_rationale` / `verification_note`：是否写明了「试过什么没成功」「为什么结论仍成立」「验证为何是这个状态」。缺失就标为缺口，不要替它补写。
   - `status` 默认 `pending`；`report_state` 默认 `none`。`duplicate_of` / `finding_case_id` 非空时先按重复链路处理，不要单独确认。

4. **给出研判结论**（决策规则与分级标准见 [`references/triage-rubric.md`](references/triage-rubric.md)）

   - 对每条 finding 输出：`finding_id`、名称/`vulnclass`、当前 `severity`、建议 `status`、证据结论（`已验证-引文可定位` / `已确认声明级` / `未证实线索` / `误报` / `重复` / `待补证`）、理由（引用字段或输出）、需要用户决定的事项。
   - `pending` / `in_progress` / `confirmed` / `resolved` / `fixed` / `false_positive` / `ignored` / `duplicate` / `risk_accepted` 是**人工处置**；`report_state`（`none` / `submitted` / `accepted` / `rejected` / `duplicate`）是报告工作流阶段，不是判决。
   - 注意联动：`false_positive`、`duplicate`、`ignored` 会使该 finding 失去目标证明资格（并触发重新核验）；`resolved`、`fixed`、`risk_accepted` 仍保留历史证明。改动状态前提醒用户这个后果。
   - 定级以**已展示的影响**为主（数据被取出、权限边界被跨过、持久化/横向能力），不要因为标题写了「高危」就定高；也不要为了排序随意改 `severity`。

5. **应用处置（写操作，必须经用户确认）**

   - 单条：`PATCH /api/exploration/findings/{finding_id}`，body 可含 `status`、`severity`、`name`、`vulnclass`、`report_state` 中的任意子集（至少一个）。非法枚举返回 400。
   - 批量：`POST /api/exploration/findings/bulk-status` body `{"ids":[1,2],"status":"confirmed"}`（单次最多 500 个有效 id，响应含 `updated` / `missing` / `results`）；`POST /api/exploration/findings/bulk-report-state` body `{"ids":[...],"report_state":"submitted"}`。
   - 只提交用户确认过的 id 与目标值；执行后**重新读取**每条 finding，把返回的新 `status` / `severity` 写入结果，不要假设写入成功。
   - 不删除 finding（`DELETE` 不在本 skill 范围）；不替用户编造 `reason` 或把人写的结论填进 `counterevidence`。

6. **交接**

   - 研判表交给 `pentest-report` 产出正式报告；研判结果不是最终报告。
   - 若需要补证/复测：可提示 UI 的复测入口或 REST `GET /api/exploration/findings/{id}/retests`、`POST /api/exploration/findings/{id}/retests`、`GET /api/exploration/findings/retests/active`（属于主动测试，需用户操作/授权，不在本 skill 自动执行）。

## Evidence and Uncertainty

- 每条结论后附来源：字段名=值、命令输出的原文片段、或 `finding_id` + 端点路径。例如 `已确认（证据: finding #42 verification_status=verified, poe_level=3, traffic_count=2）`。
- 严格区分：`假设（待验证）`（基于标题/摘要的推断）、`已确认（证据: …）`（有字段或输出支撑）、`UNVERIFIED`（字段缺失/接口失败/无权限）。
- `verification_status=verified` 不能写成「漏洞已被证明」；缺少 `traffic_count>0` 或 `poe_level<3` 时写「未证实线索」。
- 报告定位失败、接口 401/403/404、MCP 未配置时如实写明，不要用记忆或猜测补齐字段；不编造 `finding_id`、CVE、计数或流量内容。
- 研判会改变用户队列的语义与目标证明，任何写操作前先复述「将把 finding #id 从 X 改为 Y，影响是 Z」并等待确认。

## Verification

- [ ] 输出覆盖了用户指定的全部范围（条数与 `total` 对得上，或有分页说明）。
- [ ] 每条结论都能追溯到字段/输出；没有把假设写成已确认。
- [ ] 只读模式下没有发出 PATCH/POST/DELETE；写模式下修改的 id 与目标值均来自用户确认。
- [ ] 写操作后重新读取并核对 `status` / `severity` / `report_state` 已生效（记录返回值）。
- [ ] 已提示 state 变更对目标证明/通知的影响；已把下一步交给 `pentest-report`。
- [ ] 记录 Suncrow commit（`6a07e5a` 或当前主仓 HEAD）与验证日期。

## 可执行检查（离线脚本）

[`scripts/triage_findings.py`](scripts/triage_findings.py) 是本 skill 自带的只读、离线检查脚本：只读取**本地导出的** findings JSON / JSONL，做字段完整性、去重、证据缺失与 CVSS 一致性核对；不连接 Suncrow、不修改任何 finding 的 `status` / `severity`、不访问网络。

```bash
python skills/vuln-triage/scripts/triage_findings.py --findings path/to/findings.json
python skills/vuln-triage/scripts/triage_findings.py --findings ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**（例如 `TR-EVIDENCE-MISSING` 只表示「需要回查证据」，不等于自动降级或判为误报），必须回到研判流程人工确认；单元测试 `tests/test_triage_findings.py` 在仓库夹具上离线实跑通过，**未在真实队列 / 真实目标实跑**。

## References

- [`references/suncrow-finding-model.md`](references/suncrow-finding-model.md) — Suncrow 模式的数据源：Finding DTO 字段、状态枚举、PoE/验证语义、MCP 工具与 REST 端点（含写接口）。
- [`references/triage-rubric.md`](references/triage-rubric.md) — 证据判定矩阵、严重度分级标准、status / report_state 处置映射与常见错误。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 离线脚本的规则表、候选复核方式与修复回归步骤。

## 维护信息

- 可执行层：`scripts/triage_findings.py` 自研离线只读脚本；单元测试 `tests/test_triage_findings.py` 在仓库夹具上实跑通过，**未在真实队列 / 真实环境实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道的漏洞研判；Suncrow 仅作为首选数据源（其字段/接口语义针对主仓 commit `6a07e5a`、2026-12-22 静态核对）。
- 验证状态：通用研判规则为自研；Suncrow 字段与端点对照代码核对，**尚未在真实队列/已部署实例上实跑**。
- 上游：无复制文本；方法论为自研，参考来源见仓库 `docs/UPSTREAM.md`。
