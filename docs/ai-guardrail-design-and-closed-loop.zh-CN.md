# AI 护栏完整设计与闭环迭代方案

本文是 AI 护栏的架构评审与迭代路线文档，回答三个问题：

- 当前 AI 护栏完整由哪些层组成、彼此如何联动；
- 哪些链路已经形成闭环，哪些仍然只是统计或人工操作；
- 后续如何在不降低授权渗透测试能力、不破坏确定性安全边界的前提下继续迭代。

关联文档：

- `docs/ai-guardrails.zh-CN.md`：运行基线、规则清单、部署与回滚步骤；
- `docs/ai-guardrail-auto-tuning.zh-CN.md`：已落地的规则统计、样本聚类、候选预览与重复批准机制；
- `docs/SANDBOX.md`：任务沙箱、独立网络、egress proxy 与隔离边界。

## 1. 结论与安全红线

当前系统已经形成“工具入口约束 + 确定性规则 + 目标/状态门禁 + 人工审批 + 沙箱隔离 + 规则优化”的分层护栏。最大的优化空间不是继续堆规则，而是：

1. 让运行态势可验证，避免配置与文档基线漂移；
2. 让规则变更具备版本、变更前后对比、回归验证和回滚能力；
3. 让一次工具调用的决策能跨规则、目标门禁、状态门禁和隔离层完整解释；
4. 让审批结果和执行结果反向驱动规则改进，形成可度量、可验收的闭环。

以下红线保持不变：

- 自动流程只做观测、分析、提议和验证，**不自动把 `ask/deny` 改成 `allow`**；
- 不自动修改 pattern、priority、risk_level、timeout、enabled 或 match_target；
- 不自动禁用、删除或恢复安全规则；
- 高/严重规则始终逐次人工审批，不参与重复批准收敛；
- 不允许 LLM 直接改写安全规则，也不允许 LLM 覆盖确定性 `deny`；
- 沙箱、目标 scope、egress 策略和人工审批不能被规则优化机制绕过。

## 2. 当前架构全景

| 层 | 当前能力 | 主要实现 | 失败方式 |
| --- | --- | --- | --- |
| 工具入口 | planner/main agent 使用 target-only guard；`deny/ask` 对自定义规则、hardening 和包装层同样生效 | `guard/guard.go`、`intercept/intercept.go:738` | 规则库不可读时拒绝；不允许用高优先级 `allow` 绕过平台约束 |
| 确定性规则 | `string/regex/argv`、`tool_name/tool_input/api_docs`、优先级、超时动作、包装命令归一化、持久化变更审批 | `intercept/intercept.go`、`intercept/argv_compound.go`、`intercept/persistence.go` | `deny/ask` 正则损坏或规则不可读时失败关闭 |
| 状态/目标门禁 | URL/主机/端口/解析地址校验、scope/pin、重定向和直连复检；同一任务+主机先只读基线再允许变更，并通过 mutation lease 串行化写操作 | `intercept/target_*.go`、`intercept/stateful_guard.go:104` | 无授权 scope 默认拒绝 egress；未建立基线或未取得租约时拒绝 mutation |
| 特殊状态门禁 | 读过 Swagger/OpenAPI 等文档后，2 小时内对该主机的写操作进入审批；`GET/HEAD/OPTIONS` 不受影响 | `intercept/api_docs_guard.go:40` | 规则停用/删除即关闭该门禁；目标门审批不等于业务写授权 |
| 审批与收敛 | pending 队列、人工批准/拒绝、超时拒绝、批量决定、待审批风险分、可选的 LLM 法官、always-allow、任务内重复批准 | `intercept/intercept.go:1135`、`server/intercept.go:570`、`server/intercept.go:654`、`intercept/repeat_approval.go:148` | 审计写入失败时重复批准回退人工审批；LLM 法官默认关闭且失败默认 `ask` |
| 资产拦截 | 全局/任务级域名、IP、URL blocklist，独立于工具调用规则 | `asset_intercept_rules`、`task_intercept_rules`、`server/asset_intercept.go` | 资产规则与工具规则分别匹配，均不能替代 egress 和人工审批 |
| 隔离执行 | `SUNCROW_SANDBOX=required`、独立 worker、只读 rootfs、`cap-drop ALL`、`no-new-privileges`、任务目录独立挂载、每任务 egress proxy、进程降权与 `os.Root` | `sandbox/`、`docs/SANDBOX.md`、`server/isolation.go` | runner 不可用时拒绝启动新任务；无 operator 批准的 scope 默认拒绝出站 |
| 观测与优化 | `intercept_pending` 与 audit 记录决策/执行状态；7/30/90 天规则统计、样本聚类、高噪声分类、候选 pattern 只读预览、拦截页规则优化 Tab | `db/intercept_insights.go:57`、`intercept/preview.go:12`、`web/src/app/(main)/system/intercept/_components/rule-insights-panel.tsx:95` | 统计排除 `rule/model/repeat`，避免把自动判定算成人工审批 |
| 基线与变更 | V5–V17 幂等 seed/migration；seed 不覆盖人工修改；4 条 `[hardening]` 规则；规则文档、测试和统计脚本 | `db/db.go`、`hardening/`、`docs/ai-guardrails.zh-CN.md:5` | 操作员可禁用/删除规则；当前缺少规则版本快照和变更审计 |

### 2.1 两套风险口径

系统里存在两类风险信息，语义不同，不能混用：

- **规则风险等级**：`intercept_rules.risk_level`，四级 `low/medium/high/critical`，描述规则本身的严重性，并参与重复批准资格判断；
- **调用风险报告**：`intercept.ScoreRisk`（`intercept/risk.go:108`），按本次工具名和输入内容做 0–100 分确定性评分，用于审批上下文提示。

后续优化必须保持两者语义清晰；特别是重复批准应同时受两者约束，而不是只看规则标签。

## 3. 已形成的闭环链路

| 闭环 | 当前路径 | 已闭合部分 | 仍缺少 |
| --- | --- | --- | --- |
| 规则降噪 | 规则命中 → `intercept_pending`/audit → insights 统计与聚类 → 规则优化页 → 候选 pattern 预览 → 人工编辑保存 | 观测、分析、单规则验证、人工确认 | 规则版本基线、变更前后对比、跨规则冲突验证、回归用例库 |
| 目标授权 | 目标调用 → 目标门审批 → pin/scope → 重定向/直连复检 | 审批结果与解析地址绑定，重定向会重新校验 | 目标授权与工具规则决策的统一 trace |
| API 文档写门禁 | 只读读文档 → 按任务+host 记录状态 → 2h 内写操作审批 | 状态按任务隔离，读操作不触发 | 从 OpenAPI 提取真实写接口面仍属于后续增强，不能替代现有粗粒度门禁 |
| 重复批准 | 人工批准低/中风险完全一致调用 → 同任务/会话 TTL 授权 → 后续相同调用自动放行并写独立审计 | ConfigDigest 失效、TTL 上限、审计失败关闭、统计排除 | 调用级 `ScoreRisk` 二次校验、多实例共享约束、经营指标 |
| 沙箱与 egress | 任务独立 worker/网络 → egress proxy 放行 operator 批准的目标 → 记录 egress 审计 | 隔离执行和出站目标控制 | 全局 `EGRESS_MODE=enforce` 尚未启用；缺少运行时态势检查 |
| 规则发布 | 代码 migration seed → 规则库 → 规则优化与回归测试 | 幂等迁移、只升级未修改的旧 seed | 变更审计、版本快照、回滚、自动验证与通知 |

## 4. Review 结论与关键修正

以下是对前一版优化建议的收敛结果，避免为了“闭环”引入新的风险或噪声。

### 4.1 保留为高优先级

- 运行态势与配置漂移检查；
- 规则版本历史、变更审计、diff 与回滚；
- 按规则配置摘要区分的修改前后统计；
- 重复批准的双风险校验与审计；
- 跨规则模拟器、回归用例库和候选 diff；
- 变更后观察窗口、异常提醒与周报；
- 执行结果关联与失败/绕过迹象分析。

### 4.2 修正项与边界

1. **egress enforce 不自动切换。**
   先做“态势检测 + 启动告警 + 面板提示”，由操作员按环境验证后显式开启；不能因为检测到未开启就自动改 compose 配置。

2. **批量审批不对高风险“静默放行”。**
   批量允许时，如选中项包含 high/critical 规则，应展示摘要并要求显式二次确认；不是简单禁止批量，也不能无提示批量放行。

3. **always-allow 保留显式永久授权语义。**
   可以增加来源、创建人、最近使用时间、可选过期时间和定期复核提示，但不默认强制过期，避免破坏已有授权流程；其优先级必须固定低于所有默认/人工规则，并继续受程序 denylist 约束。

4. **重复批准增加调用风险否决项。**
   除规则风险等级为 low/medium 外，若 `ScoreRisk` 判定本次调用为 high，则不自动复用批准，回退人工审批。该检查只收紧自动复用，不影响正常人工批准。

5. **OpenAPI/语义匹配只作为增强，不替换确定性底线。**
   解析 OpenAPI 写接口面、结构化解析 curl/kubectl/docker/psql/find 等命令可作为后续增强，但任何“收窄匹配”的改动必须先通过历史样本回放和回归测试，不能减少现有高风险覆盖。

6. **审批原因反馈保持可选。**
   增加“误报 / 授权范围内 / 高风险拒绝”等标签是为了改进统计口径，不应增加每次审批的必填负担；可配置为一次性快捷选择。

7. **规则风险等级修订应走评级规则。**
   风险等级会影响重复批准资格，不能只为视觉标签批量改级。应先形成稳定的评级标准（影响范围、可逆性、是否涉及生产数据/凭据/基础设施），再按规则逐条复核并有测试固定。

## 5. 目标闭环模型

目标不是“自动改规则”，而是把规则治理做成可重复、可验证的流水线：

| 阶段 | 输入 | 系统动作 | 人工动作 | 安全约束 |
| --- | --- | --- | --- | --- |
| 观测 Observe | 工具调用、规则命中、审批、超时、执行结果、egress/sandbox 结果 | 写入 pending/audit、记录 config_digest、execution_status、sandbox/egress 事件 | 无 | 敏感输入按现有裁剪和权限控制 |
| 分析 Analyze | 窗口统计、样本聚类、规则版本、执行结果 | 生成噪声/严格/空闲/冲突/异常指标 | 查看趋势与原因 | 统计不混入 rule/model/repeat |
| 提议 Propose | 规则样本、历史版本、规则目录 | 生成候选 pattern/说明/影响预估/回归样本建议 | 查看并决定是否继续 | 只生成草案，不写库 |
| 验证 Validate | 候选 pattern、历史样本、回归用例 | 对比旧/新命中、跨规则遮蔽、命令风险与目标门禁影响 | 确认预览结果 | 不能以单窗口未命中证明安全 |
| 决策 Decide | diff、验证结果、风险评估 | 展示变更摘要与回滚点 | 明确确认；高风险放宽需二次确认 | 保留人工最终决定权 |
| 应用 Apply | 人工确认后的规则 | 事务内更新规则并写入版本快照/变更事件 | 可填写原因 | 记录操作人和前后配置摘要 |
| 验证 Verify | 修改后窗口审批/命中/执行结果 | 对比基线、检查回归和异常，生成提醒 | 接受、继续观察或回滚 | 不自动放宽；发现异常只提示 |
| 通知 Notify | 周报、SLO、漂移、回归失败、异常 | 复用现有通知通道发送摘要/告警 | 处理或确认 | 通知内容避免泄露敏感输入 |

## 6. 数据与接口演进建议

### 6.1 规则版本与变更审计

当前 `intercept_rules` 只有 `updated_at`，无法回放规则历史或回滚。建议新增 `intercept_rule_versions`（append-only）：

- `id`、`rule_id`、`version`、`event`（created/updated/toggled/deleted/restored）；
- `config_digest`、`snapshot JSONB`（完整规则字段）；
- `changed_by`、`change_reason`、`created_at`；
- 规则删除时保留快照，不依赖 `intercept_rules` 外键级联删除；
- 规则创建/更新/启停/删除与版本记录放在同一数据库事务；
- 提供版本列表、diff、回滚建议和一键回填编辑器的接口。

`intercept_pending.audit` 已包含 `config_digest`，且 `intercept/trace.go:155` 在规则命中时写入该字段；迁移时不需要重写历史审批。旧记录缺少 digest 时用 `created_at >= rule.updated_at` 作为降级口径，并标记为近似值。

### 6.2 变更前后统计

在 `GET /api/intercept/insights` 增加可选参数（例如 `group_by=current|version` 或 `rule_id` 维度）：

- 当前窗口按 `audit->>'config_digest'` 分组；
- 对当前规则 digest 与历史 digest 分别输出 hits、allowed、denied、timeout、approval_rate；
- 提供“修改前/修改后”对比摘要和样本量提示（样本不足时不展示“改善”结论）；
- 结果只读展示，不自动回滚或调整规则。

### 6.3 预览与跨规则模拟器

现有 `POST /api/intercept/rules/{id}/preview` 复用生产匹配器、只读且不持久化，应保留。后续增强：

- 预览结果同时对比旧 pattern 和新 pattern 的 matched/missed 差异；
- 增加跨规则模拟入口：输入一条或多条工具调用，返回所有命中的规则、优先级、最终胜出规则和被遮蔽规则；
- 对 `api_docs` 和其他状态型门禁明确标注“需要任务状态，不能仅靠静态模拟”，避免把静态结果当作完整执行结论；
- 支持把样本标记为“应拦截 / 误报 / 授权范围内”，沉淀为规则回归用例，但保存规则仍需人工操作。

### 6.4 执行结果与异常检测

现有 audit 已记录 `execution_status`（如 `awaiting_result`、`succeeded`、`failed`、`unknown`、`not_executed`），`intercept/trace.go` 会把工具结果回填到对应记录。建议基于它增加：

- `approved but not_executed/timed_out/failed` 比例；
- 同一任务短时间内重复被拒绝后改用其他工具/规则的尝试；
- 同一规则突然命中/拒绝/超时激增；
- 规则命中后被执行、但 egress 或目标门禁再次拦截的情况；
- 这些指标用于提醒分析，不自动改变审批或规则策略。

### 6.5 通知与报告

复用现有通知通道/事件基础设施，不新增独立消息系统。建议事件类型：

- `guardrail.posture_drift`：沙箱/egress/法官/重复批准/关键规则状态偏离基线；
- `guardrail.noise_digest`：每日/每周规则噪声与审批 SLO 摘要；
- `guardrail.rule_regression`：候选规则验证失败或变更后指标恶化；
- `guardrail.pending_backlog`：高/严重审批长时间 pending。

## 7. 分阶段路线图

### P0：先把运行态势和变更治理补齐

**P0.1 运行态势与漂移检查**

- 展示并定时检查：`SUNCROW_SANDBOX`、`EGRESS_MODE`、LLM 法官、重复批准 TTL、API 文档门禁、关键 seed 状态、关键 deny/ask 规则数量；
- 启动日志和拦截页显示“期望基线 vs 实际运行”状态；
- 漂移仅告警，不自动改配置。

验收：任一关键配置变化能在面板和日志中看到；不依赖人工记忆检查 compose/env。

**P0.2 规则版本、变更审计与回滚**

- 新增版本快照表与 API；
- 规则创建/修改/启停/删除均记录操作人、原因、前后 diff、config_digest；
- 拦截页规则编辑器显示历史版本和回滚入口；
- 回滚本身仍是人工确认并写新版本记录。

验收：任意一次规则放宽都能追溯到具体人、时间和 diff；可以恢复到任意历史版本。

**P0.3 当前版本 vs 历史版本统计**

- 使用 `audit.config_digest` 区分规则版本；
- 规则优化页显示修改前/修改后指标与样本量；
- 对样本不足、规则刚修改、并发规则变更等情况明确提示，不给出误导性结论。

验收：修改规则后能看到新旧版本各自的命中、通过率、拒绝和超时，而不是混在一个 7/30/90 天窗口里。

**P0.4 审批安全治理**

- 重复批准增加 `ScoreRisk != high` 的二次否决；失败回退人工审批；
- 批量允许时对选中的 high/critical 规则显示摘要并要求二次确认；
- always-allow 记录来源/创建人/最近使用时间，可选过期时间与定期复核清单；
- 明确单实例内存重复批准限制，多实例部署前必须处理授权一致性问题。

验收：高/严重规则不会因批量或重复批准被静默放行；所有自动放行都有可区分的审计来源。

### P1：补齐规则优化闭环

**P1.1 回归样本库与候选 diff**

- 规则优化页支持将样本标记为应拦截/误报/合法；
- 候选 pattern 预览展示 old/new diff、仍命中、减少命中、新增命中；
- 支持历史窗口回放和回归用例执行；
- 高风险规则修改前必须展示回归结果。

验收：候选 pattern 的改善有历史证据；回归集不通过的候选不能被误标为“优化完成”。

**P1.2 跨规则模拟器与决策 trace**

- 给定工具调用，展示所有命中规则、优先级排序、最终动作、被遮蔽规则及原因；
- 区分静态规则匹配与需要运行态的目标/状态/api_docs 门禁；
- 审批详情展示从调用到最终决策的链路解释，便于定位误报和优先级冲突。

验收：同一调用可以完整解释为什么被拒绝、审批或放行，不需要靠人工猜测。

**P1.3 反馈分类、报告与异常提醒**

- 审批完成后可选记录原因标签；
- 增加噪声周报、pending SLA、规则回归失败和异常命中提醒；
- 复用通知系统，默认不把敏感命令原文放进通知。

验收：操作员能在不逐条翻审批记录的情况下发现高噪声、积压和回退风险。

### P2：长期架构增强

- 语义/结构化匹配：针对 curl、kubectl、docker、psql、find 等高频工具解析参数而非仅靠文本 regex；每次收窄必须过回归集；
- OpenAPI 写接口面增强：在现有 api_docs 粗粒度门禁之上提供更精确的读写提示，不能替换或削弱现有门禁；
- 多实例重复批准：如横向扩展，将短期授权哈希化后放入共享存储，保证 ConfigDigest 失效与撤销一致；
- 声明式规则目录：将默认规则、优先级、评级理由和测试样本集中管理，由生成/校验流程输出迁移和文档，减少 `db/db.go`、文档和运行库漂移；
- 权限细分：区分只读查看、审批操作、策略编辑和管理员回滚权限，高危放宽可选二次确认或双人复核。

## 8. 指标与验收口径

| 指标 | 定义 | 目标/用途 |
| --- | --- | --- |
| 人工审批噪声 | 每规则人工审批数、通过率、超时率（排除 rule/model/repeat） | 识别需收窄或需补充上下文的规则 |
| 重复批准占比 | `decision_source=repeat` / 可重复批准调用 | 衡量体验优化效果，不代表安全放宽 |
| 重复批准风险冲突 | 规则低/中但调用 `ScoreRisk=high` 的重复放行数 | 目标必须为 0 |
| Pending SLA | pending 数量、最老 pending 年龄、高/严重 pending 时长 | 防止审批积压导致任务停摆或超时拒绝 |
| 规则版本回归 | 新版本回归用例通过率、危险样本召回率 | 任何规则修改前必须可验证 |
| 变更前后对比 | 旧/新 config_digest 的命中、允许、拒绝、超时 | 判断降噪是否真实有效 |
| 遮蔽/冲突数 | 被高优先级规则遮蔽的规则数量、同调用多规则命中 | 发现重复规则和优先级设计问题 |
| 执行结果闭环 | approved 后 succeeded/failed/not_executed/unknown 比例 | 评估审批后的真实执行效果 |
| 态势漂移 | 期望基线与实际沙箱/egress/seed/规则差异数 | 目标为 0 或显式豁免并记录原因 |

## 9. 当前运行观测（快照）

编写本方案时对 Kali 的只读观测：

- 规则库 58 条、启用 57 条：`deny` 21、`ask` 37、`allow` 0；
- 风险分布：严重 17、高危 38、中危 2、低危 1；
- `SUNCROW_SANDBOX=required`；
- `intercept_repeat_approval_ttl_seconds` 未设置（默认关闭）；
- `llm_judge_enabled` 未设置（默认关闭）；
- `EGRESS_MODE` 未开启 enforce；
- 当时 pending 队列为 0；
- 近 7 天人工审批中，`[guardrail] Destructive filesystem or object primitive` 仍是最高噪声来源之一，但该窗口混有 V17 修复前的历史记录，不能直接用来判断当前版本效果。

这也直接说明：没有规则版本边界，统计结论容易被历史版本污染；`P0.1` 和 `P0.3` 应优先实施。

## 10. 需要单独确认的事项

以下事项涉及运行环境或策略取舍，不应由自动化脚本静默决定：

1. 生产环境是否启用全局 `EGRESS_MODE=enforce`，以及先在哪类任务验证；
2. 规则风险等级是否按统一 rubric 逐条复核，尤其是被重复批准资格引用的 low/medium 规则；
3. always-allow 是否需要默认过期时间，还是保持“永久但可复核”的现有语义；
4. 审批原因标签是否作为可选反馈上线，避免增加操作负担；
5. 是否存在多实例部署计划；若有，重复批准和移动授权逻辑需要从进程内存迁移到共享存储；
6. 高危规则放宽是否引入双人复核，取决于团队权限模型和责任边界。
