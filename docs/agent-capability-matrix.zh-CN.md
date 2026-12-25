# Suncrow Agent 能力矩阵与 Finding 等级评估

> 核对基线：`main` @ `8bc24c50`（2026-12-24）。FindingCase 全局 issue 模型、规则建议、issue 导出、
> composite/reconcile、批处理与 issue 资产树等已在 `72db6785`–`b98f4590` 提交；此后 `49e9911d` 新增
> 4 个只读评审 Skill（`browser-extension-review`、`electron-security-review`、`grpc-security-review`、
> `message-broker-review`），`2a5d9a84`/`b8bbb1dc` 为导出拆分与 CI 格式/lint 修复，`304100fc` 把
> `db/finding_case_archive.go` 的 `suggestionInputDigestTx` 调用恢复成旧签名（main 的
> `finding_case_suggestions.go` 还没有新签名）；本轮工作区改动同时带上新签名与该调用点，二者一致。
> 第八轮（2026-12-25）落地旁路视觉工具：`inspect_image` 与 `solve_captcha` 默认只绑定 `worker`，
> 只能在有 TaskID/IntentID 的任务运行中调用；图片读取复用运行目录/TaskFS 边界，识别由服务端使用当前
> 已通过视觉探测的同一 LLM Profile 完成，结果只回受限文本。设计见 `agent-vision-tool-bypass-design.zh-CN.md`。
> 首轮已把 §5.9、§5.28、§5.30、§5.31（文案部分）、§6.2、§6.3 落到代码并补测试。第二轮（2026-12-24）
> 又落地三项：§5.10（手工会话拒绝 workflow-only/任务角色 + 聊天页选择器排除 `reporter`/`retester`）、
> §5.13（`delegateToTask` 按 `RunInfo.AgentKey`/`TaskID`/`SourceTasks` 收窄跨任务读取，`auto` 保留全局）、
> §5.20（`mcp_status` 按调用 Agent 可见性过滤 + 连接错误脱敏/截断）。第二轮的关键机制是
> `agent.RunInfo.AgentKey`（server-owned，由 `Chat`/`MainAgent`/`Planner`/`Worker` 运行构造器写入），
> 见 §5.10、§5.13、§5.20 与 §7 第 7/15/20 项。第三轮（2026-12-24）落地 §5.25：抽出统一的
> “任务可见 finding/case”谓词（`findingCaseVisibleToTask` / `findingsOutsideTaskScope`），
> `list_finding_cases` 补齐 triage 来源任务分支，`CreateFindingCaseSuggestion` 增加 server-owned
> `callerTaskID` 并逐项校验 finding 与 target case；同时落地 §5.26：任务运行通过
> `WithRunToolSet` 挂载的 per-task ToolSet 解析“额外绑定”的域工具，`ToolResolve` 不再把 task-less
> 全局实例或 `task_id` 委托包装注入任务角色。未标注“已修复/已落地”的条目仍是待办。
> 第四轮（2026-12-24）落地 §5.2、§5.6、§5.7：`auto`/`pentest` 的默认绑定去掉任务型工具并加一次性清理
> 迁移（`seedAutoTaskToolUnbind`）；`update_finding_report` 增加显式 `finding_node_id`，`finding_id` 保留为
> 同义 legacy alias 且冲突拒绝；orchestration/platform 工具的默认绑定统一由 `defaultAgentsForSeededTool`
> 给出，首次 seed 与“恢复默认”不再叠加出 `auto` 绑定。未标注“已修复/已落地”的条目仍是待办。
> 第五轮（2026-12-24）落地 §5.29：基础规则（same asset + vulnclass）与 composite 两条扫描都改用
> 持久 keyset 游标（排序时间 + asset_ref_id (+ vulnclass) 稳定 tie-breaker）跨轮推进、到末尾回绕到最新
> 候选；基础规则不再把组内成员截断为前 6 条，而是对全部独立成员生成建议（有唯一 case 时把其余独立成员
> 并入该 case）。未标注“已修复/已落地”的条目仍是待办。
> 第六轮（2026-12-24）落地 §5.17：`delete_assets_by_host` 从 Auto 默认绑定移除（旧库由
> `seedDestructorToolUnbind` 一次性摘除，工具仍保留、可由管理员显式绑定）；新增代码内置的 destructor
> 强制审批闸门（`intercept.MatchDestructor`，`NonDelegable`、不可重放/超时放行、allow 规则与 target-only
> guard 都不能跳过）；工具改为两步：仅传 `host` 是只读 dry-run（返回匹配数量/类型/主机与短时一次性
> `confirm_token`），带 token 的 confirm 调用才真正删除，并在同一事务写入 `audit_events`
> (`asset.delete_by_host`)。未标注“已修复/已落地”的条目仍是待办。
> 第七轮（2026-12-25）落地 §5.1 / §7-2 / §5.12 / §7-19：`reporter` 不再获得 SDK 基础工具
> （`agent/chat.go` 的 `isReportOnlyChatAgent`/`chatAgentHasBaseTools`），`agent.CodeFixedTools` +
> `GET /api/agents/{key}` 的 `code_fixed_tools`/`sandbox_required` 与 Agents 编辑页 Tools 标签的
> “代码固定能力”区块如实展示不可由绑定关闭的能力；`chatSystem` 对所有 chat 运行统一注入
> `outputLanguageRule`，`reporter` prompt 去英文硬编码并加一次性迁移 `upgradeReporterPromptLanguage`；
> `pentest` 的 `run_seconds=0` 定为交互式对话本意并由 `db/builtin_agent_defaults_test.go` 固定。
> 同轮还落地 §5.11 / §7-5：`pentest` 定为 chat-only 渗透测试助手（prompt 重写为 chat 专用并只用真实
> 可得的工具，`agents.description` 同步，旧库由 `reseedPentestPrompt` 一次性迁移，`api-recon` 移出其
> 默认 Skill 可见性）；任务型执行统一引导到任务或 Auto `spawn_task`。
> 同轮还落地 §5.3 / §7-8：`goals` 改走 `AugmentTools/ToolResolve` + 代码 allowlist（DB 禁用/解绑/描述与
> schema 覆盖生效，Skill/MCP/host 增强与 Tool RAG 跳过），`add_task_scope` 进 catalog 默认集并有旧库
> 一次性补绑 `seedGoalsAddTaskScopeBinding`，`set_goals` 不可用时在调用模型前 fail-fast。
> 同轮继续落地 §5.19 / §7-13：required 任务在每轮装配 Skill 时把已授权 Skill 的 `SKILL.md`、`scripts/`、
> `references/`、`wordlists/` 快照到该轮工作目录的 `.skills/<name>/`（远端任务经 TaskFS 写入），文件只读，
> 拒绝符号链接与超限附件；Skill 的 `Base directory` 改为与 Bash/文件工具共用的相对路径 `.skills/<name>`，
> 转换失败时 fail-closed 不暴露不可用 Skill。worker/planner prompt 的 `/app/skills/...` 硬编码已移除。
> 同轮继续落地 §5.18 / §7-14：`create_skill` 与 `create_mcp` 的成功回执统一明确写出 “created, not assigned”，
> Auto prompt（一次性迁移 `auto_prompt_orchestrator_v3`）要求如实报告“创建成功但尚未授权”，并提示 operator
> 到 Agents 编辑页显式启用；不引入隐式绑定。
> 同轮继续落地 §5.16 / §7-18：`agents.enabled` 定为统一停用开关。会话创建/继续发送、trigger 查询与入队、
> 会话 turn 启动、task role 可用性、goals 分解和 retester 入口均检查；停用后新工作 fail-closed，已开始的
> 回合允许收尾。`PUT /api/agents/{key}/config` 支持 `enabled`，Agents 编辑页新增即时生效的启停开关。
> 同轮继续落地 §5.15 / §7-11：MCP server 新增 `trusted_external` 显式分类。`required` 下未标记的远程
> HTTP/SSE MCP 在 Agent 装配阶段 fail-closed 不连接；只有 operator 显式标记为受信任外部服务才由面板直连
> （仍不受 task egress scope 管控，并在 UI/状态中明确展示）。ScopeSentry 一次性迁移为受信任外部服务，
> 共享 browser 的既有 target-gate/代理检查保留。
> 同轮继续落地 §5.4 / §7-17：`agent_visibility.mcp_tool_name` 已进入运行时过滤。非空行只注入该 Agent 被选
> 中的工具，`mcp_tool_name=''` 保持整台 server 授权；新增工具级白名单管理 API 与 Agent 编辑页复选区，
> 同轮继续落地 §5.2 / §7-4 与 §7-15：系统工具目录新增代码级作用域元数据（`chat-capable` / `task-run` /
> `global-admin` / `destructive`），`GET /api/tools` 返回并在 Tools 页与 Agent 编辑页标注；`task-run` 工具
> 绑定到 chat Agent 时工具页给出明确告警，Agent 编辑页对 chat Agent 显示无任务上下文提示。Agent 新增
> `chat_selectable` 字段与编辑页“手动对话”开关：自建 Agent 可设为仅工作流（聊天页选择器隐藏、
> `POST /api/conversations` 拒绝手动会话），内置角色规则保持不变。
> 并在批量可见性切换/停用再启用时保留限制，避免静默扩权。`scopesentry` Skill 补齐 `mcps: ScopeSentry`。
> 未标注“已修复/已落地”的条目仍是待办。
> 行号以首轮核对基线为准，后续提交会使行号整体偏移，以符号名（函数/文件名）为准。
>
> 数据来源：`db/db.go`、`agent/toolcatalog.go`、`agent/assembly.go`、各角色工具集、
> `server/assembly.go`、`server/orchestration.go`、`server/finding_retests.go`、`agent/sandbox.go`、
> `agent/webfetch.go`、`agent/runinfo.go`、`server/conversations.go`、`server/customtool.go`、
> `server/platform_tools.go`、`server/mcpdiscover.go`、`server/scheduler.go`、`mcphttp/client.go`、
> `mcphttp/ssrf.go`、`intercept/persistence.go`、`agent/promptcatalog.go`、`sandbox/policy.go`、
> `sandbox/types.go`、`db/finding_case_projection.go`、`db/finding_case_suggestions.go`、
> `db/finding_case_rule_suggestions.go`、`db/finding_case_rule_composite.go`、
> `db/finding_case_reconcile.go`、`db/finding_case_phase4.go`、`server/finding_issue_export_jobs.go`、
> `db/company_scope_approval_test.go`、`web/src/components/agent-editor.tsx`（权限 UI）与 `skills/`。
>
> 本文回答四个问题：**Suncrow 有哪些 Agent、每个 Agent 最终能拿到哪些能力、为什么 Agent
> 不能修改已创建 finding 的 severity、每个 Agent 的 Skill/MCP/工具默认分配是否合理以及还缺哪些工具**。
> 这里的“默认工具”指全新数据库的代码默认绑定；已有数据库可能经过一次性迁移或人工调整，运行时仍以 DB
> 和任务模式为准。

## 1. 结论摘要

- 角色层有 6 个内置 Agent：`goals`、`planner`、`mainagent`、`worker`、`auto`、`pentest`。
- 启动时会创建 2 个可编辑的自定义 Agent：`reporter`、`retester`；用户还可以继续创建自定义 Agent。
- `triage` 是任务运行模式，复用 mainagent runtime，但不是独立 Agent 行；`risk_verify` 是服务端确定性
  runner，不是 LLM Agent。
- Skill 默认只把 `api-recon` 给 `worker`（§5.11 起 chat-only 的 `pentest` 不再默认可见）；其余 Skill
  全部按 Agent 显式开启。MCP 默认不启用。
- `pentest` 和用户自建 Agent 一样是 chat 运行（`RunInfo` 只有 `SessionID`、没有 `TaskID`），所以
  `pentest` 默认绑定里的任务型工具在对话中会直接失败；**默认绑定表不等于该角色实际可用的工具**。
- **【已修复 §5.9】工具列表不等于可执行**：`SUNCROW_SANDBOX` 未设置时默认 `required`，而普通 chat 运行
  没有 `SandboxRunInfo`。此前 `pentest`、`reporter` 和用户自建对话 Agent 的工具列表里仍有 `Bash`、
  `WebFetch`，但 `Bash` 会报 “standalone conversation has no sandbox execution context”，`WebFetch`
  会因 egress policy 为空而拒绝所有目标。现在 `agent/chat.go` 的 `assembleChatTools` 在 required 且无
  沙箱上下文时不再注入 `Bash`/`WebFetch`，并在 system prompt 里说明原因；`server/orchestration.go` 的
  `hostTools(ctx)` 同时把自定义 `command`/`script`/`http` 工具（含 deferred 广告）挡在同一判据之外。
  默认部署下只有 task 运行（planner/worker）和带 retest sandbox 上下文的 `retester` 能真正执行 Bash
  或通过 WebFetch 联网；harness 级 `web_search`（§4.1）和 operator 显式标记为 `trusted_external` 的已启用
  远程 HTTP/SSE MCP（§5.15）不受这条 egress 边界约束；未标记的远程 MCP 在 required 下不注入 Agent。
- 启动时自动创建的 `reporter`、`retester` 不是多余角色，也不应被当作普通聊天 Agent：`reporter` 由
  `report_finding` 的 `on_tool_call` 触发器自动拉起，`retester` 只能从 finding 详情的“复测”入口发起。
  但两者是 `builtin=false`，会被聊天页的 Agent 选择器当作可选自定义 Agent 展示；手动开聊时它们的核心
  工具必然拒绝（§5.10）——这就是“两个一直没用过的 Agent”。
- `pentest` 是真正的内置对话 Agent（`builtin=true`、`role=assistant`，聊天页可选），但在默认
  `required` 部署下只剩文件工具与资产库读写，且它的默认 prompt 引用了多个未绑定或只在任务上下文才可用
  的工具（§5.11）：它更像是把任务型 solo prompt 嫁接到 chat 运行时的半成品，而不是可用的单 Agent 渗透入口。
- `reporter` 绑定的 6 个任务读取工具通过参数 `task_id` 选择任意任务，没有使用触发运行时已有的
  `SourceTasks` 做隔离；同一套工具对 Auto 是设计好的全局编排能力，对 reporter 却变成了越出报告范围的
  跨任务读取入口（§5.13）。
- 自定义 `command` / `script` / `http` 工具也不是 required 模式下 chat 的逃生口：它们分别在
  `ExecInSandbox` 或空 egress policy 上失败；只有绑定给带 `SandboxRunInfo` 的任务运行才可执行。Auto
  又能创建并绑定这些工具，因此其“能配置”不代表“当前对话能执行”。本轮以后这类工具在 required 且无
  沙箱上下文的 chat 里不再出现（§5.9 已修复）。
- **【已修复 §5.15】远程 HTTP/SSE MCP 的 required 边界。** 远程 MCP 新增 `trusted_external` 显式分类；
  required 下未标记的 server 不注入 Agent。被 operator 标记为受信任外部服务的 server 仍由面板直连，其远端
  执行不受 task allow/deny scope 约束，已在 `mcp_status` 与 MCP 管理页如实标注。
- **【已修复 §5.14】**`update_custom_tool` 和 `update_mcp` 原先没有安全的部分更新语义：模型省略的可选字段会被写成空值或默认值，
  可能清空 Agent 绑定、schema，甚至 MCP 的 command/args/env/url 与 timeout。现在两者都只改调用方实际传入的字段。
- **【已修复 §5.17】**Auto 默认持有的 `delete_assets_by_host` 曾是不可逆、跨任务的全局硬删除，却没有进入
  持久化/破坏性工具的强制审批集合；现在它已移出 Auto 默认绑定，且任何 Agent 绑定后每次执行都必须先
  dry-run 取得一次性 `confirm_token`，confirm 调用强制 operator 审批并写审计。
- Auto 能创建和修改 Skill/MCP，却没有把它们授权给 Agent 的平台工具；新资源创建后默认不可见，仍需人工
  在 UI/API 完成绑定，因此“创建成功”不等于“已经可用”（§5.18）。
- **Skill 附带的脚本与参考资料在默认沙箱里不可达。** `Skill` meta-tool 给出的 Base directory 是面板进程
  的 skills 路径，而 `SUNCROW_SANDBOX=required` 的 worker 只挂载任务工作目录，镜像和运行上下文都没有
  `skills/`；文件工具也被限制在运行目录。51 个 Skill 中有 42 个把脚本、参考文档或 wordlist 放在同目录并
  在 SKILL.md 中引用，加载后模型拿不到这些文件（§5.19）。
- `mcp_status` 不受 Agent 可见性约束：它向 `auto`、`worker`、`pentest` 返回全量 MCP server 名称、传输、
  tool 数量与未脱敏的最后一次连接错误，worker 能看到从未授权给自己的 MCP 元数据，错误文本还可能带出
  内部 URL 或远端返回片段（§5.20）。
- `ToolResolve` 读取 `tools` 表失败时对非空列表 fail-open：直接把 `AugmentTools` 传入的 base 原样返回，
  同一轮里 `hostTools()` 已追加的 platform/access/orchestration 工具和 domain 工具因此绕过 `enabled` 与
  Agent 绑定检查（§5.21）。
- coverage 关闭时 `DropCoverageTools` 移除的 `record_coverage` / `list_untested_assets` 会被 `ToolResolve`
  的 domain 补注入以 task-less 实例加回来（调用必报 requires a task context），worker/planner prompt 仍要求
  调用 `record_coverage`（§5.22）。
- 调度器在没有任何启用触发器时直接 `return`，不会推进 finding/goal/tool-call/task-create 的水位；之后
  首次新建或重新启用触发器时，会把这些日子积累的历史事件一次性回放（§5.23）。
- **【已修复 §5.24】**`spawn_task` 原先只从“当前任务运行”继承发起人，会话运行没有 `TaskID`，聊天里让
  Auto 创建的任务 `created_by_user_id` 为空，其 worker 的 `access_exec`/`access_c2_task`/文件写入会被
  全部拒绝。现在 outbox 消息的 `ActorID` 作为 server-owned 运行属性随会话运行进入 `spawn_task`，
  无 actor 的触发/系统运行仍为 `NULL`，且不继承 company operator 授权。
- FindingCase 的 Agent 工具当前是“只读 + 建议 + 评审”：`list_finding_cases`、`get_finding_case`、
  `review_finding_case`、`suggest_finding_case_merge`、`suggest_finding_case_detach`；没有直接改成员、
  关系、case severity 或报告的工具。Agent 提交的 suggestion 必须人工确认。FindingCase 还有三类非 FC5 的
  系统成员路径：数据库层对指纹重复观测的 `auto_fingerprint` 自动投影总是立即生效；确定性“同资产 + 同漏洞类”
  规则建议默认只生成 pending，但 operator 开启规则自动接受后可不经逐条确认直接应用（composite 规则永不自动
  接受）；recompute 队列与每 30 分钟 reconciliation 会按公司范围、关系连通性和成员数自动拆分或解散 issue
  （§6.1）。自动接受只适用于基础“同资产 + 同漏洞类”规则，composite 规则建议即使开关开启也不会自动接受。
  本轮已把 `source`、`relation_kind`、`proposed_group_kind`、`proposed_severity` 纳入去重身份，并在自动接受前
  硬校验 `source=rule` 与基础关系类型（§5.28 已修复）；候选公平游标已落地（§5.29 已修复）。
- FC5 的 `suggest_finding_case_merge` 现可提交 `relation_kind=composite_escalation` 与可选
  `proposed_severity`。工具本身仍只写 pending suggestion；人工接受 composite suggestion 时，只有显式提交且
  不低于合并后 derived max 的提案才会被确认 case severity，空提案只合并、不确认，偏低提案在创建时被拒绝、
  接受时若已过期则跳过确认并写明原因（§5.30 已修复）。它不会回写成员 finding。
- FindingCase 除投影与规则自动接受外，还有一致性 reconciliation：recompute 队列和每 30 分钟的巡检会按
  公司范围、关系连通性与成员数自动拆分或解散 issue（§6.1、§8）。它不是相似度合并，但属于无需逐条人工确认的
  系统成员变更路径，不能再用“只有两条自动路径”描述。
- **【已修复 §5.25】FindingCase 的任务范围**：`get_finding_case`/`review_finding_case` 原本按
  “本任务 + triage 的直接来源任务”校验，`list_finding_cases` 漏掉来源任务分支，而两个 suggestion
  工具完全没有任务边界。现在 list/get/review/suggestion 共用 `findingCaseVisibleToTask` /
  `findingsOutsideTaskScope` 谓词，`CreateFindingCaseSuggestion` 带 server-owned `callerTaskID`
  （工具传 `t.taskID`，规则扫描/归档/人工传 0），越界 finding/case 统一按 not found 拒绝。
- **【已修复 §5.26】任务角色经 DB 额外绑定“本角色基础集之外”的域工具**：`ToolResolve` 原先补注入的是
  启动期 task-less 全局实例（worker 绑 `add_task_scope` 报无任务上下文，`set_goals`/`set_constraints`
  是可写任意 `task_id` 的委托包装）。现在任务运行从 `WithRunToolSet` 挂载的 per-task ToolSet 取这些
  域工具，作用于当前任务；`domainReg` 只留给 task-less 运行（Auto/手工 chat/自建 Agent）；缺 ToolSet 的
  任务运行 fail-closed 不回退。`add_company_scope` 的显式重新绑定审批/dry-run/审计已落地（§5.27）。
- **【已修复 §5.27】`add_company_scope` 默认绑定给任务级 planner/mainagent，但 handler 是全局公司 scope 写入。**
  它按公司名创建/合并公司并把规则写入全局 `company_scope`，原实现没有 operator 审批，只在 triage 中拒绝。
  已把默认绑定收敛为仅 `auto`（新库 seed + 旧库一次性解绑迁移）；显式重新绑定任务级 Agent 时改为
  dry-run 影响面 + `confirm_token` + 代码内置不可委派的 operator 审批 + `audit_events` 审计，规则仍写入
  `approved_by_operator=false`，不改变 `task_scope_egress`，也不会改变 scope 派生资产归因（§5.27）。
- 逐 Agent 的 Skill/MCP/工具权限是否合理、目标默认分配见 §3.4；后端/UI 已有但 Agent 工具层缺失的能力、
  以及刻意保留给 operator 的能力见 §3.5。
- `set_finding_severity` 已落地：standalone finding ID + 必填 `expected_severity` CAS + 必填 `reason`，
  校验任务归属与继承只读，事务内同步 node payload 并写 `finding.severity.changed` 审计；重复设置同值幂等
  且不写审计。默认绑定 `reporter`/`planner`/`mainagent`，不绑定 `auto`/`worker`/`pentest`/triage。
  `report_finding` 与 `AddFinding` 创建路径也统一为 trim+lower 后校验 critical/high/medium/low（§6.2、
  §6.3 已落地）。

## 2. 有效能力装配链路

`agents` 表中的角色不等于最终有效工具。一次运行实际看到的工具按以下顺序叠加：

```text
代码/任务级基础工具
  → Skills、MCP、host/custom tools 动态注入
  → DB tools 表按 agent_key + enabled 过滤内置工具
  → 按绑定补注入本任务未构造的域工具
  → Shell 等代码侧条件注入
  → triage 任务模式的 fail-closed allowlist
```

- 基础工具由代码和任务上下文提供，例如 `PlannerTools`、`WorkerTools`、`ChatAgent` 的 `defaultTools`。
- `AugmentTools` 追加可见 Skills、MCP、traffic、orchestration、platform、access、custom tools。
  `auto` 被硬排除出 Skill/MCP；triage 跳过全部动态来源。见 `agent/assembly.go:63`、`server/assembly.go:47`。
- `ToolResolve` 对 `tools` 表中存在的工具按 `agents` 绑定和 `enabled` 过滤，并对已绑定但基础工具集中
  缺少的域工具做补注入。见 `server/assembly.go:318`。
- `ToolResolve` 之后还有可选的 Tool RAG 投影（`SUNCROW_TOOL_RAG`，默认关闭）；开启后按查询词隐藏部分
  已绑定但非核心的工具（只删不增，核心工具始终保留；没有查询词或绑定工具数 < 20 时不投影），因此它属于
  运行时附加过滤器，不改变 DB 绑定本身。当前只有 `planner` 和 `worker` 通过 `WithToolQuery` 附加检索词
  （`agent/planner.go:644`、`agent/worker.go:666`），chat/mainagent/auto 等没有 query 的运行不受投影影响。
  见 `agent/toolrag.go:23`。
- SDK 基础工具、`WebFetch`、Skills 和 MCP 没有对应的 DB 行，因此会直接透传（`Bash`/`WebFetch` 是否
  真正可执行还取决于 sandbox 上下文，见 §4.1、§5.9）。**在 tools 页面取消绑定只能关闭 DB 可管理工具，
  不能关闭这些透传能力。**
- DB 对可管理工具的修改只影响描述、参数 schema 和默认值，不能替换 handler 或权限判断。

## 3. Agent 角色清单

### 3.1 角色与注入方式

| Agent / 形态 | 运行方式 | 默认 Skill | 默认 MCP | 说明 |
|---|---|---|---|---|
| `goals` | 任务初始化时一次性目标拆解 | 无 | 无 | 走 `AugmentTools/ToolResolve`（§5.3 已修复）+ 代码 allowlist；加载 Skill/MCP 的增强被跳过 |
| `planner` | 每轮任务规划 | 无 | 无 | Skill/MCP 可由 UI 追加授权 |
| `mainagent` | 人机界面与任务编排 | 无 | 无 | 无 SDK 文件、Shell 和 WebFetch 工具 |
| `worker` | 领取并执行单个 intent | `api-recon` | 无 | Skill/MCP 可按需追加 |
| `auto` | 平台操作对话 | 无 | 无 | 代码硬排除 Skill/MCP，只能通过管理与编排工具操作平台 |
| `pentest` | 渗透测试助手（单对话，chat-only） | 无（§5.11） | 无 | Skill/MCP 可按需追加，可手动启用 `api-recon` |
| `reporter` | `report_finding` 触发的自定义对话 Agent | 无 | 无 | 可按自定义 Agent 方式授权 Skill/MCP |
| `retester` | 从 finding 详情手动发起复测 | 无 | 无 | 可按自定义 Agent 方式授权 Skill/MCP |
| 用户自建 Agent | 通常为对话 Agent | 无 | 无 | 工具与 Skill/MCP 都由 DB 显式配置 |
| triage 任务模式 | 复用 mainagent runtime 的专用任务模式 | 无 | 无 | 强制 allowlist，跳过 Skills/MCP/DB 绑定注入 |
| `risk_verify` 任务 | 服务端确定性 runner | 不适用 | 不适用 | 不是 LLM Agent |

六个内置角色定义在 `db/db.go:315`。`reporter` 和 `retester` 是启动时创建的 `builtin=false`
Agent，用户可编辑或删除，见 `server/orchestration.go:1063`、`server/finding_retests.go:195`。
`pentest` 虽然定位为单 Agent 渗透对话，但默认 `SUNCROW_SANDBOX=required` 下没有 sandbox 上下文，
实际不能 Bash/联网，见 §5.9、§5.11。

**入口速查（默认 `SUNCROW_SANDBOX=required`）：**

| Agent | 聊天页可选 | 默认部署下实际状态 | 正确入口 |
|---|---|---|---|
| `goals` | 否 | 建任务时一次性运行，有 task 上下文 | 自动（创建任务） |
| `planner` | 否 | 任务循环内运行，有 task sandbox | 自动（任务引擎） |
| `mainagent` | 否 | 任务内会话/编排，有 task 上下文 | 任务详情 → 会话 |
| `worker` | 否 | 任务内执行 intent，有 task sandbox | 自动（任务引擎） |
| `auto` | 是 | 编排/平台工具可用（无 S/WebFetch）；任务型工具默认绑定已移除（§5.2、§5.7 已修复） | 聊天页 |
| `pentest` | 是 | chat-only 渗透助手：文件工具 + 资产库读写 + 可选 web_search/Skill/MCP；任务型工具不再默认绑定、prompt 已改为 chat 专用（§5.2、§5.11 已修复）；required 下没有 Bash/WebFetch，真正执行/产 finding 仍需建任务（§5.9） | 聊天页（方案/资产/分析）；执行与 finding 走任务 |
| `reporter` | 是（误露） | 仅 `report_finding` 触发的运行可用（带 `SourceTasks`）；手工会话失败（§5.10） | 自动（`report_finding` 触发） |
| `retester` | 是（误露） | 仅 finding 复测入口可用（有 retest sandbox 上下文）；手工会话失败（§5.10） | finding 详情 → 开始复测 |

“聊天页可选”指 web 新对话的 Agent 下拉，过滤逻辑与误露原因见 §5.10。

### 3.2 通用工具缩写

- **S**：SDK `DefaultTools`，即 `Read`、`Write`、`Edit`、`MultiEdit`、`LS`、`Glob`、`Grep`、`Bash`、`Sleep`。
- **FC2**：`list_finding_cases`、`get_finding_case`（FindingCase 只读；用 FC 前缀与 access 的 C2
  “命令与控制”区分）。
- **FC5**：FC2 加 `review_finding_case`、`suggest_finding_case_merge`、`suggest_finding_case_detach`。
  后三者只写 review 证据或待人工确认的 suggestion，不直接改 case 的成员、关系、severity 或报告；
  `suggest_finding_case_merge` 可附带 composite chain 与可选 `proposed_severity`，由人工接受时决定是否确认
  case severity（§5.30）。
- **TA7**：`traffic_surface`、`traffic_signals`、`traffic_access_gaps`、`traffic_object_flow`、
  `traffic_ai_surface`、`traffic_blind_diff`、`traffic_identity_diff`。
- **TT4**：`traffic_search`、`traffic_get`、`traffic_blob`、`traffic_messages`。
- **A13**：`access_list`、`access_get`、`access_exec`、`access_c2_task`、`access_c2_list`、
  `access_c2_listener_start`、`access_c2_listener_stop`、`access_c2_payload_generate`、
  `access_c2_payload_delete`、`access_c2_payload_stage`、`access_file_list`、`access_file_read`、
  `access_download`。`access_file_write` 和 `access_upload` 默认不绑定。
- **G7**：`ghidra_status`、`ghidra_analyze`、`ghidra_job`、`ghidra_functions`、`ghidra_decompile`、
  `ghidra_strings`、`ghidra_attack_surface`。Ghidra 是可选 sidecar：未配置 `SUNCROW_GHIDRA_URL` 时这些
  工具会返回 not configured，绑定存在不等于能力可用。
- **P3**：`get_asset_plane_overview`、`search_asset_plane`、`get_asset_plane_item`。

### 3.3 默认有效工具

- **`goals`**：`set_goals`、`set_constraints`；有真实资产库和 task_id 时额外得到 `add_task_scope`。
  没有 S、`WebFetch`、interactive shell、Skill 或 MCP。**自 §5.3 起**三个工具都经
  `AugmentTools/ToolResolve` 解析（`RunInfo{TaskID, AgentKey:"goals"}` + per-task ToolSet）：tools 表的
  `enabled`、是否绑定 `goals`、描述/schema 覆盖全部生效；`add_task_scope` 已进入 `BuiltinToolSeeds`
  的 goals 默认集（旧库由 `seedGoalsAddTaskScopeBinding` 一次性补绑）。`AugmentTools` 对 goals 跳过
  Skill/MCP/host 增强与 Tool RAG；其后再用代码 allowlist 仅保留这三个工具。若 `set_goals` 被禁用/解绑，
  运行在调用模型前直接返回 `ErrGoalDecompositionSetGoalsUnavailable`；`add_task_scope` 缺失时不再注入
  “register the test asset scope” 提示尾。
- **`planner`**：默认是 S、`WebFetch`、PlannerTools 和 `get_finding_traffic`；capture 开启时再增加 TA7。
  `get_finding_traffic` 读取已绑定证据，不依赖 capture。PlannerTools 含 `graph_overview`、`lease_status`、`wait_for_lease`、
  `list_findings`、`list_facts`、`node_detail`、`knowledge_lookup`、`expand_digest`、`get_worker_output`、
  `get_worker_trace`、`search_all_worker_traces`、`list_goals`、`upsert_hypothesis`、`record_capability`、
  `add_intent`、`report_planning_wait`、`list_planning_continuations`、`prove_goal`、`kill_work`、
  `steer_work`、`report_finding`、`list_companies`、`list_assets`、`get_asset_context`、
  `ingest_asset_observations`、`get_asset_plane_overview`、`search_asset_plane`、`get_asset_plane_item`、
  `add_task_scope`、`list_untested_assets`、`list_priority_entries`、
  `get_priority_explanation`、`record_priority_decision`、`create_scan_job`、`get_scan_status`、
  `list_scan_results`、`list_scan_profiles`、FC5（`add_company_scope` 已移出默认集，见 §5.27）。`goal_met` 在基础工具集中但默认不绑定给任何 Agent；资产覆盖关闭时移除
  `list_untested_assets`，`add_task_scope` 保留。见 `agent/tools.go:3179`、`agent/toolcatalog.go:71`。
- **`mainagent`**：无 S、`WebFetch` 或 interactive shell。默认是 `graph_overview`、`list_findings`、
  `list_facts`、`node_detail`、`expand_digest`、`get_worker_output`、`get_worker_trace`、
  `search_all_worker_traces`、`add_hint`、`add_intent`、`steer_work`、`set_goals`、`set_constraints`、
  `insert_assets`、`list_assets`、`get_asset_context`、`ingest_asset_observations`、
  `get_asset_plane_overview`、`search_asset_plane`、`get_asset_plane_item`、`create_scan_job`、
  `get_scan_status`、`list_scan_results`、`list_scan_profiles`、`report_finding`、`record_fact`、`add_task_scope`、
  `list_untested_assets`、FC5、`get_finding_traffic`；capture 开启时另有 TA7。`add_company_scope` 已移出默认集
  （见 §5.27）。
  见 `agent/tools_insert.go:1046`。
- **`worker`**：默认是 WorkerTools、`Read`、`Write`、`Edit`、`LS`、`Bash`、`Sleep`、`WebFetch`、
  `api-recon`、A13、`ask_operator`、`inspect_image`、`solve_captcha`、`mcp_status`、`get_finding_traffic`；
  capture 开启时得到 TT4 + TA7。
  WorkerTools 含
  `get_intent_context`、`list_findings`、`report_finding`、`record_fact`、`record_coverage`、
  `insert_assets`、`list_assets`、`get_asset_context`、`ingest_asset_observations`、P3、
  `ingest_bbot`、`ingest_scan_output`、任务凭据读写、G7、`search_all_worker_traces`、
  `get_worker_trace`、`node_detail`、`knowledge_lookup`、`lease_status`、`wait_for_lease`、`task_brief`、FC2。
  它故意不拿 `MultiEdit`、`Glob`、`Grep`；资产覆盖关闭时移除 `record_coverage`。
  见 `agent/tools_insert.go:991`、`agent/worker.go:652`。
- **`auto`**：无 S、`WebFetch`、Skill、MCP。默认由 DB 绑定注入 chat 可用的 orchestration 工具
  （`list_tasks`、`list_llm_profiles`、`spawn_task`、`pause_task`、`get_task_graph`、
  `list_task_findings`、`add_task_hint`、`get_task_worker_trace`、`list_task_worker_traces`、
  `search_task_worker_traces`、`get_task_node_detail`）、平台工具（`mcp_status`、`create_skill`、
  `update_skill_file`、`create_custom_tool`、`update_custom_tool`、`create_mcp`、`update_mcp`），以及
  `insert_assets`、`ingest_asset_observations`、`add_company_scope`、
  `list_assets`、`get_asset_context`、`list_companies`、`set_goals`、`set_constraints`。任务型工具
  `report_finding`、`update_finding_report`、`get_finding_traffic`、`bind_finding_traffic`、`ask_operator`
  与全部 `access_*` 不再默认绑定（§5.2、§5.7 已修复），旧库由 `seedAutoTaskToolUnbind` 一次性摘除。
  `delete_assets_by_host` 已移出 Auto 默认（§5.17 已修复，旧库由 `seedDestructorToolUnbind` 一次性摘除），
  仅管理员显式绑定时可用，且每次执行都走 dry-run + 一次性 token + 强制 operator 审批 + 审计；
  `create_skill` / `create_mcp` 只创建资源，回执与 Auto prompt 均明确标注 “created, not assigned”（§5.18 已修复），
  仍需 operator 在 Agents 编辑页显式授权；不存在隐式绑定。
- **`pentest`**：**【已修复 §5.11】已定为 chat-only 的“渗透测试助手”（方案 B）**。DB 默认绑定只剩 chat
  可用的资产库工具
  `list_assets`、`get_asset_context`、`insert_assets`、`ingest_asset_observations`、`list_companies`
  （§5.2 已修复）。`report_finding`、`list_findings`、凭据、`ask_operator`、`get_finding_traffic`、A13
  不再默认绑定；默认没有 traffic analysis 工具（见 `agent/toolcatalog.go`、`server/access_tools.go`）。
  **prompt 已重写为 chat 专用**（`pentestDefaultTmpl`）：明确“这是对话不是任务运行”，只引用文件工具、
  `TodoWrite`、可选 `Bash`/`WebFetch`（仅注入时）、资产库工具（`list_assets`/`get_asset_context`/
  `insert_assets`/`ingest_asset_observations`/`list_companies`）、可选 `web_search` 与 Skill/MCP；需要
  真实执行、scope、finding、证据绑定时引导操作员改用任务（Tasks 页或让 Auto `spawn_task`）。旧库的
  任务型 prompt 由一次性迁移 `reseedPentestPrompt`（只替换仍带旧开头句的 prompt，用户改过的不动）更新；
  `agents.description` 同步改为“Penetration testing assistant (conversation)”。
  `api-recon` 已移出 `pentest` 的默认 Skill 可见性（旧库由 `seedBuiltinSkillVisibility` 内的一次性
  `api_recon_pentest_unbind_v1` 关闭种子行；之后手动开启仍保留），因为其步骤依赖 Bash/python3/curl。
  **但 `pentest` 是 chat 运行**（`ChatAgent` 只写 `RunInfo{SessionID}`，没有 `TaskID`，见
  `agent/chat.go:264`），任务型工具若被手动重新绑定，在对话中仍会直接报错：
  `report_finding`、`list_findings`、`save_task_credential`、`list_task_credentials`、`ask_operator`
  （还要求 `IntentID`）、`get_finding_traffic`（需要所属任务或触发来源，见 §5.8）以及全部 A13 access 工具。
  默认真正可用的是 S 中的文件工具与 `Sleep`、`mcp_status`
  和直接基于 AssetStore 的资产工具：资产读工具在 `taskID<=0` 时不做 task scope 过滤
  （`db/asset_dsl.go:777`），写入类工具另受 ingest 授权公司范围约束。`Bash` 与 `WebFetch` 只在
  `SUNCROW_SANDBOX=off` 或带沙箱上下文的运行时才注入；默认 `required` 的独立对话里不提供（§5.9）。
  中期升级路径（真正的 operator 批准 scope 的 sandbox 会话，方案 A）仍是待产品决策的可选项，见 §7-5。
- **`reporter`**：**【已修复 §5.1】不再获得任何代码侧基础工具**（无 S 文件工具、无 Bash、无 WebFetch，
  仅有 harness 注入的会话草稿 `TodoWrite` 与可编辑 prompt），默认绑定 `update_finding_report`、`get_task_node_detail`、
  `list_task_findings`、`get_task_worker_trace`、`list_task_worker_traces`、
  `search_task_worker_traces`、`get_task_graph`、`get_finding_traffic`、`bind_finding_traffic`。
  `bind_finding_traffic` 与 TT4 受 `agent_traffic_binding` 控制；capture 开启时另有 TA7，TT4 仅在绑定
  开关也开启时保留。Skill/MCP 默认无，但可由用户追加。它是纯报告撰写角色，只经绑定的任务读取工具
  取证据、经 `update_finding_report` 落盘，不再有“取消绑定也关不掉”的 S/WebFetch。
  它由 `report_finding` 的 `on_tool_call` 触发器自动拉起（`server/orchestration.go:1098`、
  `server/scheduler.go:298`），**不应从聊天页手动发起**：手工会话没有 `SourceTasks`，
  `update_finding_report` 会拒绝（§5.10）；但同一轮绑定的任务读取工具没有同样的来源任务校验，见 §5.13。
  见 `server/orchestration.go:1089`、`server/finding_workflow.go:100`。
- **`retester`**：默认是 S、`WebFetch`、`get_finding_retest_context`、`record_finding_retest_result`。
  Skill/MCP 默认无，但可由用户追加。它是 chat 中的例外：运行前 `server/finding_retest_sandbox.go:67`
  会附加 retest 专用 `SandboxRunInfo`（来源 finding 属于某个 task 时沿用该 task 的 egress scope），
  因此 required 模式下 Bash/WebFetch 可在该 scope 内真正执行。它由 finding 详情/任务复测页的“开始
  复测”按钮发起（`web/src/app/(main)/function/findings/detail/page.tsx:360`），**不应从聊天页手动
  发起**：手动会话没有 retest 记录，两个专用工具都会拒绝（§5.10）。
- **用户自建 Agent**：默认是 S、`WebFetch`，加上用户绑定的 DB 工具、自定义工具、Skill 和 MCP。
  它不是任务上下文 Agent：绑定 exploration/任务写入类工具（如 `report_finding`、`list_findings`、A13）会
  直接报 “requires a task context”；而 `get_finding_traffic`、`list_assets` 等不会因无 TaskID 报错，反而在
  无归属/task scope 校验下运行（见 §5.2、§5.8）。S 中的 `Bash`/`WebFetch` 在 required 模式下同样
  不可执行（§5.9）；required 下未标记为受信任外部服务的远程 HTTP/SSE MCP 不会注入普通 chat；显式标记的
  受信任外部服务仍可在 chat 调用，且工具状态会写明其不受 task egress 管控（§5.15）。
- **triage 任务模式**：固定为 12 个只读工具（`graph_overview`、`list_findings`、`list_facts`、
  `node_detail`、`get_worker_output`、`get_worker_trace`、`search_all_worker_traces`、`list_goals`、
  `list_assets`、`get_asset_context`、`knowledge_lookup`、`lease_status`）加 FC5，共 17 个。
  没有 S、`WebFetch`、Skill、MCP、host tools 或 DB 补注入。
  见 `agent/finding_case_tools.go:212`、`:232`、`agent/triage_runner.go:84`。

### 3.4 Skill / MCP / 工具权限分配评估

**评估口径。** 一个 Agent 的默认权限是否合理，按五条判断：

1. **运行上下文匹配**：chat 运行没有 `TaskID`/`IntentID`/`SandboxRunInfo`，不能默认绑定任务型或
   依赖 sandbox 的工具；任务运行不应拿到只在 chat 或平台层才有意义的入口。
2. **职责分离**：执行（worker）、规划（planner）、任务内编排（mainagent）、全局编排与平台治理（auto）、
   报告撰写（reporter）、复测（retester）、FindingCase 评审（triage）各自只拿完成本职所需的能力。
3. **作用域最小**：任务内工具不得默认写全局资源；跨任务读写、全局删除、全局配置修改只能是显式授予的
   全局能力，或由服务端按运行时上下文收窄（如 reporter 的 `SourceTasks`）。
4. **能力闭环**：默认绑定的工具在默认部署（`SUNCROW_SANDBOX=required`、默认关闭 capture/MCP）下必须
   真实可执行；Skill 的附属文件、MCP 的授权与任务边界必须能落地，否则是“名义授权”。
5. **可治理**：Agent 编辑页要能准确区分“代码固定能力（S/WebFetch/shell/web_search/Skill/MCP）”与
   “DB 可解绑的工具”；默认绑定应能通过合同测试防漂移。

**现状评估（逐 Agent）。**

| Agent | 评估结论 | 主要依据 |
|---|---|---|
| `goals` | 权限面最窄且符合职责，已接入统一治理 | 仅 `set_goals`/`set_constraints`（+`add_task_scope`），无 S/WebFetch/Skill/MCP；已走 `AugmentTools/ToolResolve` + 代码 allowlist，tools 表的禁用/解绑/schema 覆盖对 goals 生效，`add_task_scope` 已入 catalog 默认集（§5.3 已修复） |
| `planner` | 规划工具基本匹配，但默认面仍偏宽（含执行类） | 默认 S + WebFetch（规划者不需要）；`add_company_scope` 已移出默认集、仅 `auto` 保留，显式重绑走 dry-run+审批+审计（§5.27 已修复）；FC5 建议已有任务范围（§5.25 已修复）；Skill/MCP 默认无是合理的 |
| `mainagent` | 人机编排工具基本匹配，但含归属缺口 | 无 S/WebFetch 合理；`add_company_scope` 已移出默认集、仅 `auto` 保留，显式重绑走 dry-run+审批+审计（§5.27 已修复）；`get_finding_traffic` 归属校验缺位（§5.8）；FC5 范围缺口已修复（§5.25）；默认无 Skill/MCP 合理 |
| `worker` | 工具面与“单 intent 执行者”匹配，但高危/元信息需收口 | 6 个 SDK 文件工具 + Bash/Sleep/WebFetch + `api-recon` + A13 + G7 + `ask_operator` + `inspect_image`/`solve_captcha` + `mcp_status` 等；`mcp_status` 可见面已收紧（§5.20）；traffic 归属（§5.8）；Skill 附件已按运行目录快照（§5.19）；A13 含 C2/payload/exec 高危动作（§5.24）；`api-recon` 依赖 Bash/python3/curl（§5.9） |
| `auto` | 平台管理员/全局编排，默认集不含破坏性工具 | 无 S/WebFetch/Skill/MCP（代码硬排除）合理；任务型工具默认绑定已移除（§5.2、§5.7 已修复）；`delete_assets_by_host` 已移出默认绑定，仅管理员显式绑定后可用，且每次执行强制 dry-run 一次性 token + operator 审批 + 审计（§5.17 已修复）；`create/update` 有持久化审批，局部更新语义已修复（§5.14），授权闭环仍缺（§5.18） |
| `pentest` | 已收敛为 chat-only 渗透助手（方案 B） | 任务型默认绑定已移除（§5.2）、prompt 改为 chat 专用并只引用真实可得的工具、`api-recon` 移出默认可见性（§5.11 已修复）；required 下无 Bash/WebFetch（§5.9）；`run_seconds=0` 为交互式对话本意（§5.12） |
| `reporter` | 读取面越界、执行类能力多余 | 默认 6 个按参数 `task_id` 读取任意任务的工具（§5.13）；`get/bind_finding_traffic` 无来源归属校验（§5.8）；默认 S/WebFetch 代码固定但不能用（§5.9）；应只读来源任务并写报告；手工会话误露（§5.10） |
| `retester` | 分配最合理，最小且上下文自洽 | S + WebFetch 由 retest sandbox 支撑；仅 `get_finding_retest_context`/`record_finding_retest_result`；无默认 Skill/MCP；仅需堵住手工会话入口（§5.10）与 verdict 审计 |
| 用户自建 chat Agent | 默认 S/WebFetch 依赖上下文，工具绑定无作用域提示 | required 下无 `SandboxRunInfo` 时 S/WebFetch 不可执行（§5.9）；仍可手动误绑任务型工具（必失败；工具作用域元数据与告警已落地，§5.2 已修复）；任务运行额外绑定 domain 工具已改用 per-task ToolSet（§5.26 已修复）；远程 MCP 不受 egress 约束（§5.15）；Skill 有沙箱运行上下文时已快照到运行目录（§5.19） |
| triage 任务模式 | 最小 allowlist 设计正确，FC5 范围已统一 | 固定 17 个只读 + FC5，无 S/WebFetch/Skill/MCP/host；`list/get/review/suggestion` 共用同一“本任务 + 直接来源任务”范围谓词（§5.25 已修复） |

**目标默认分配（建议）。** 不改变“默认保守、按需显式授权”的总原则，只收敛与运行上下文/职责不匹配的默认项。

| Agent | 默认 Skill | 默认 MCP | 建议默认工具（目标态） | 明确移出默认 / 显式 opt-in |
|---|---|---|---|---|
| `goals` | 无 | 无 | `set_goals`、`set_constraints`、`add_task_scope`（本任务，**已接入统一装配+allowlist**） | 其它全部（Skill/MCP/host 增强对 goals 跳过，多余绑定被 allowlist 丢弃） |
| `planner` | 无（可按领域推荐只读评审类，默认关） | 无 | 图/finding/fact/资产/公司只读、`expand_digest`、`knowledge_lookup`、`upsert_hypothesis`、`record_capability`、`add_intent`、`report_planning_wait`、`list_planning_continuations`、`prove_goal`、`kill_work`、`steer_work`、`report_finding`、`add_task_scope`、`list_untested_assets`、优先级工具、`create_scan_job`/`get_scan_status`/`list_scan_results`/`list_scan_profiles`、FC5、`get_finding_traffic`、capture 开启时 TA7 | S/WebFetch、`add_company_scope`、interactive shell、默认 Skill/MCP |
| `mainagent` | 无 | 无 | 图/finding/fact/资产只读、`add_hint`、`add_intent`、`steer_work`、`set_goals`/`set_constraints`（本任务）、`create_scan_job`/`get_scan_status`/`list_scan_results`/`list_scan_profiles`、`report_finding`、`record_fact`、`add_task_scope`、`list_untested_assets`、FC5、`get_finding_traffic`、capture 开启时 TA7 | S/WebFetch、`add_company_scope`、interactive shell、默认 Skill/MCP；如“人工对话里用 Skill”有产品需求，则逐个显式授权并提示上下文限制 |
| `worker` | `api-recon`（修复 §5.19 沙箱附件挂载后保留；也可按任务域推荐其它执行/评审 Skill，默认关） | 无 | 6 个 SDK 文件工具 + Bash/Sleep + WebFetch（task sandbox 内）、WorkerTools 执行/回读工具、A13 的执行与只读核心（C2/payload 等控制类动作按任务/审批显式启用）、`ask_operator`、`inspect_image`、`solve_captcha`、`get_finding_traffic`、P3、G7（可选）、TT4+TA7（capture 开启时）、任务凭据读写 | `mcp_status`（或按可见性过滤）、`access_file_write`/`access_upload`（继续默认不绑）、`add_company_scope`、默认 MCP；C2 listener/payload/stage/delete 等高危子集默认只给受审任务 |
| `auto` | 无（代码硬排除） | 无（代码硬排除） | `list_tasks`、`list_llm_profiles`、`spawn_task`、`pause_task`、`resume_task`（§3.5 补）、`get_task_graph`、`list_task_findings`、`add_task_hint`、`get/list/search_task_worker_trace(s)`、`get_task_node_detail`、资产 `list/insert/ingest/get_asset_context`、`list_companies`、`add_company_scope`、`set_goals`/`set_constraints`（显式 task_id）、`mcp_status`（脱敏）、`create/update_skill`、`create/update_custom_tool`、`create/update_mcp`（全部保留持久化审批） | `report_finding`、`update_finding_report`、`get_finding_traffic`、`bind_finding_traffic`（无 task 上下文或语义不符）、`access_list`/`access_get`/`access_c2_list`（当前无 task 必失败）、`delete_assets_by_host`（已移出默认；管理员显式绑定后仍需 dry-run + 一次性 token + 强制 operator 审批 + 审计，§5.17 已修复） |
| `pentest` | 无默认（**方案 B 已落地**；只读评审类可按需） | 无 | **方案 B（已落地 §5.11）**：chat-only 渗透助手——资产库读写 + 文件工具 + 可选 web_search/Skill/MCP；任务型执行引导操作员建任务（或让 Auto `spawn_task`）。方案 A（operator 批准 scope 的 task/sandbox 会话）留作中期可选升级 | `report_finding`、`list_findings`、凭据、`ask_operator`、A13、`api-recon`、默认 MCP 均已移出；`Bash`/`WebFetch` 仅在被注入时可用（required 的对话不注入） |
| `reporter` | 无 | 无 | `update_finding_report`（限 `SourceTasks`）、`get_task_graph`/`list_task_findings`/`get_task_node_detail`/worker trace（全部限 `SourceTasks`）、`get_finding_traffic`（限 `SourceTasks`、只读） | 不带来源范围的 6 个任务读取工具、`bind_finding_traffic`、S/WebFetch（或明确标注为不可用的固定能力且不默认注入）、手工会话入口、默认 Skill/MCP |
| `retester` | 无（可按复测类型显式授权验证类 Skill） | 无 | S（文件部分）+ WebFetch（retest sandbox）、`get_finding_retest_context`、`record_finding_retest_result` | 其它任务/全局工具、手工会话入口、默认 Skill/MCP |
| 自建 chat Agent | 默认无（用户显式授权） | 默认无（用户显式授权） | 仅 chat 安全的文件工具（或按 sandbox 能力动态注入）、`web_search`（受全局/Agent 开关控制）、用户显式绑定的 chat-capable DB 工具 | 默认任务型/全局高危工具；required 下不注入不可执行的 Bash/WebFetch（或明确标注不可用）；Skill/MCP 显式授权并展示信任级别 |
| triage 任务模式 | 无 | 无 | 固定 12 个只读 + FC5（共 17 个） | 任何写 case/改 finding/执行类/Skill/MCP/host 工具（allowlist 已实现） |

**Skill / MCP 分配原则。**

- **Skill 默认关闭是正确基线。** 当前唯一默认 `api-recon → worker` 是保守选择：对 worker（任务
  sandbox）合理；`pentest` 已改为 chat-only 渗透助手（§5.11），不再默认可见 `api-recon`。其余 50 个
  Skill 全部按 Agent 显式开启，避免了上下文膨胀与越权验证。
- **按角色给“推荐但默认关闭”的清单**，而不是默认全开：只读评审类（`database-security-review`、
  `dns-security-review`、`graphql-security-review`、`grpc-security-review`、`message-broker-review`、
  `browser-extension-review`、`electron-security-review`、`web-*-review`、`cloud-*-review`、
  `codeaudit`、`vuln-triage` 等）可推荐给 planner/worker（按任务域）；
  报告类（`pentest-report`）推荐给 reporter；验证类推荐给 retester；执行类（`rea`、`edr-bypass-re`、
  `playwright-cli`、`suncrow-scan-ops` 等）只在明确任务范围与 sandbox 内由 worker 显式开启。新增的
  `database-security-review` / `dns-security-review` / `graphql-security-review` /
  `grpc-security-review` / `message-broker-review` / `browser-extension-review` /
  `electron-security-review` 都是纯本地只读离线评审（各带检查脚本与两份 references），适合作为
  “推荐不默认”的典型：它们不需要 MCP，也不会触发主动访问。
- **注意 Skill 的 `mcps:` 联动**：可见 Skill 声明的 MCP 会被解锁（当前 `rea` 与 `scopesentry` 分别声明
  `mcps: rea` / `mcps: ScopeSentry`）。
  因此“一键全选 Skill”（§4.4）在启用 `rea` 且对应 MCP server 已启用时会间接把 MCP 工具带入该 Agent；
  批量授权 UI 应提示这一点，新增带 `mcps:` 的 Skill 时不要把全选当作“只读能力”。
- **MCP 默认全关是正确基线。** MCP 是外部进程/远端服务，能力与副作用都不透明；建议默认不授予任何
  Agent，需要时按“平台受信任服务（如 ScopeSentry）/ 任务执行面”显式分类授权（§5.15），并展示会暴露的
  tool 列表、信任级别与是否受 task egress 约束；`stdio` 在 `required` 下继续由面板禁用，共享 browser
  继续走目标门禁/代理；工具级白名单已落地（§5.4 已修复），管理页可查看并限制实际暴露的工具。

**迁移顺序。** 先修运行上下文和失败面（§5.9、§5.11、§5.19、§5.25、§5.13、§5.8），再移除默认集中的
死绑定与越界写入（§5.2、§5.24、§5.17、§5.27 已落地），最后补工具缺口（§3.5）和按角色的
Skill/MCP 推荐包；
否则“改了默认分配”也可能只是把不可用工具换成另一个不可用工具。工具页已补代码级“作用域元数据”
（`chat-capable` / `task-run` / `global-admin` / `destructive`，§5.2 已落地）：卡片与编辑页展示徽标，
`task-run` 工具绑定到 chat Agent 时给出明确告警。已修复：Tools 全选改由
`web/src/lib/agent-tool-select.ts` 的 `isToolSelectableForAll` 判定，
`enabled=false` 的工具与 capture 关闭时的 `traffic_search`/`traffic_get` 都不参与全选，避免重新启用后
自动生效的潜伏绑定（`web/src/lib/agent-tool-select.test.mjs` 覆盖）；单个工具仍可手动绑定，卡片保留
Disabled 徽标。

### 3.5 工具缺口评估：已实现 vs 未实现 / 刻意不开放

以下按“后端或 UI 是否已有对应能力”与“Agent 工具层是否暴露”对照，区分真缺口、需先补后端语义的能力、
以及刻意保留给 operator 的入口。行号以核对基线为准。

| 能力 | 后端 / UI 现状 | Agent 工具现状 | 结论 / 建议 |
|---|---|---|---|
| 创建后修改 standalone finding severity | `PATCH /api/exploration/findings/{id}` 先 trim+lower 校验，再调用事务 mutation `ChangeFindingSeverity`（`server/server.go:3623`、`:3646`、`:3707`；`db/finding_severity.go:54`） | **已有 `set_finding_severity`**：standalone ID、CAS、reason、归属/继承校验、事务内 node 同步与审计；默认绑定 reporter/planner/mainagent（§6.3） | **已落地**；triage 明确拒绝，Auto/worker/pentest 不默认绑定 |
| 修改 finding status（含 `false_positive`/`duplicate`/`risk_accepted`/`resolved` 等） | `PATCH /api/exploration/findings/{id}` 与 `bulk-status` 可用（`server/server.go:1458`、`:3623`、`:3776`；`web/src/lib/api.ts:2432`、`:2437`） | 无直接工具；只有 retester 提交 `verdict=fixed` 且会话成功后间接置 `fixed`（§6.1） | **默认保持 operator-only**（这些状态影响去重抑制与 goal proof）；如产品要 Agent 做 triage，新增受限 `set_finding_status`（角色绑定 + CAS + reason + 审计，triage 仍禁止） |
| 修改 finding name / vulnclass | 仅人工 PATCH（§6.1） | 无 | 保持人工（避免模型改写原始 finding）；如要开放应独立工具并审计 |
| 恢复任务 / 恢复规划 | UI `controlTask`（`web/src/lib/api.ts:814`）→ `POST /api/tasks/{id}/control`，支持 `pause/resume/resume_planning`（`server/server.go:1110`、`:2013`–`:2036`） | Auto 只有 `pause_task`，`orchestrationTools()` 无 `resume_task`（`server/orchestration.go:97`–`:114`） | **真缺口**：补 `resume_task`（可含 `resume_planning`），按任务状态校验并审计；与 `pause_task` 成对 |
| 删除 / 更新任务凭据 | UI `DELETE /api/tasks/{id}/credentials/{cid}`（`web/src/lib/api.ts:779`；路由 `server/server.go:1057`；`db/task_credentials.go:110`–`:112`） | 只有 `save_task_credential`/`list_task_credentials`（§3.3） | **真缺口（低危）**：补 `delete_task_credential`（task-scoped + 审计）；否则 worker/pentest 写错或过期凭据只能人工清理 |
| Skill/MCP/自定义工具/工具的 Agent 授权绑定 | 管理 API 完整；Agent 编辑页可逐项/批量授权 | Auto 仍无绑定工具；`create_skill`/`create_mcp` 回执与 prompt 明确 “created, not assigned” | **采用人工授权边界**（§5.18 已修复）：创建不隐式绑定，operator 到 Agents 编辑页显式授权 |
| MCP 工具级白名单 | `agent_visibility.mcp_tool_name` 已接入运行时过滤；管理 API 与 Agent 编辑页可配置（§4.3、§5.4 已修复） | 非空名单只注入所选工具，空值保持整台 server 授权 | 已落地；Auto 的 `update_mcp` 只能改 server 配置，不能代替 operator 给 Agent 绑定工具白名单 |
| 普通 chat 的 sandbox 执行上下文 | 只有 task 运行、retester、资产探测、目标指纹有 `SandboxRunInfo` 注入点（§5.9） | 没有 chat 的 sandbox 会话工具/能力 | **核心能力缺口**（非补一个工具能解决）：决定是否为 chat 提供 operator 批准 scope 的 sandbox 会话；否则 chat Agent 不应默认注入 Bash/WebFetch |
| Skill 附属文件的沙箱可读 | 每轮运行把选中 Skill 的 `SKILL.md`/`scripts`/`references`/`wordlists` 快照到运行目录 `.skills/<name>/`，支持本地与远端 TaskFS（§5.19 已修复） | 通过 Skill meta-tool + 相对 `Base directory` 使用 | 文件只读、拒绝符号链接/超限附件；`Base directory` 对 Bash 与文件工具统一 |
| 远程 MCP 的任务 egress 边界 | 已新增 `trusted_external` 显式分类并接入 Agent 装配；required 下未标记的远程 HTTP/SSE server fail-closed 不连接（§5.15 已修复） | `mcp_status`/UI 均展示信任级别 | 受信任外部服务仍不受 task egress 管控，这是 operator 显式接受的边界；不声称远程 server 由 task proxy 约束 |
| Agent 配置 / prompt / trigger / 启停 | `/api/agents/*` 全套管理 API 在 `SystemAdmin` 权限下；`PUT /api/agents/{key}/config` 支持 `enabled`，Agents 编辑页可即时切换（§5.16 已修复） | 无 Agent 工具 | 默认**保持 operator-only**；会话、trigger、task role、goals、retester 均执行统一停用语义 |
| 一次性扫描 vs 定时调度 | UI/API 有 scan schedule 的创建/暂停/恢复（`web/src/lib/api.ts:3840`–`:3846` 等） | 只有一次性 `create_scan_job`/`get_scan_status`/`list_scan_results` 与只读 `list_scan_profiles`；描述明确“不能创建或修改 recurring schedule” | **刻意不开放**：定时调度由 operator 持有（`agent/scan_tools.go:135` 描述），不建议补 Agent 工具 |
| 任务归档/批量归档/恢复 | UI/API `POST /api/tasks/{id}/archive`、`/tasks/archive/batch`（`server/server.go:1058`–`:1059`；`web/src/lib/api.ts:844`–`:846`） | 无 | **刻意不开放**：破坏性、长耗时资源操作，保持 operator-only |
| 拦截规则 / target pins / 审批 | `/api/tasks/{id}/intercept-rules`、target-pins/revoke 在 `ApproveTask` 权限下（`server/server.go:1044`–`:1050`） | 无（guardrail 规则明确不由 Agent 编辑，`intercept/persistence.go` 注释） | **刻意不开放**：审批与护栏边界，补工具会破坏护栏（见 `docs/ai-guardrails.zh-CN.md`） |
| Finding / issue 导出与报告生成任务 | `export-jobs` 路由完整（`server/server.go:1408`–`:1417`），含新增的 `POST /api/export-jobs/finding-issues`（`:1410`、`server/finding_issue_export_jobs.go`） | 无 | **刻意不开放**：导出由操作员触发（数据外带面）；不补 |
| 发起 finding 复测 | `POST /api/exploration/findings/{id}/retests`（`server/server.go:1452`） | 无；retester 只执行已有复测（§3.3） | **刻意不开放**：复测由 finding 详情入口人工发起；防止 Agent 自触发复测循环 |
| FindingCase 人工决策（accept/reject、merge/split、批处理 recompute/regenerate/dissolve、severity confirm/reset、报告生成/恢复、reconcile、规则自动接受开关） | 后端完整 API（`server/server.go:1427`–`:1450`；规则建议运行/开关在 `:1425`–`:1427`） | 仅 FC5 的 suggestion/review | **刻意不开放**：保持“Agent 建议、人工确认”（§6.1、§8）；系统例外为指纹投影、operator 显式开启后的基础规则自动接受，以及一致性 reconcile 的自动拆分/解散（§6.1） |
| LLM profile / 全局设置（`traffic_capture`、`web_search_enabled`、guardrail、通知等） | `/api/llm`、`/api/settings` 在 `SystemAdmin` 权限下（`server/server.go:1121`–`:1123`、`:1499`–`:1500`） | 无（`list_llm_profiles` 只读；`web_search` 是每 Agent 布尔开关） | **刻意不开放**：密钥与全局开关不能由模型改；仅在需要的角色上开放只读/受控字段 |
| 单资产更新/删除 | 资产页/DB 有管理能力 | `delete_assets_by_host` 已移出 Auto 默认绑定，管理员显式绑定后也只能走 dry-run + 一次性 token + 强制 operator 审批 + 审计（§5.17 已修复）；worker/planner 无单资产删除 | 单资产更新/删除是否开放需产品决策，若开放必须审批 + dry-run + 审计 |

**小结。** 真正值得补的 Agent 工具缺口集中在：`set_finding_severity`（§6.3）、受控的 `set_finding_status`
（先产品决策）、`resume_task`/`resume_planning`、`delete_task_credential`，以及决定 chat sandbox 会话是否
成立的 `SandboxRunInfo` 产品决策。Skill/MCP 授权（§5.18）、`enabled`（§5.16）、远程 MCP 边界（§5.15）与
Skill 附属文件（§5.19）与 MCP 工具级白名单（§5.4）均已落地。其余高权限入口（任务归档、
定时调度、拦截规则/审批、finding 导出/复测发起、FindingCase 人工决策、全局设置/LLM 配置）建议继续
保持 operator-only，不因“补齐能力”而开放给模型。

## 4. 通用执行工具与 Skill/MCP

### 4.1 SDK 与条件注入

SDK `DefaultTools` 实际为 9 个：`Read`、`Write`、`Edit`、`MultiEdit`、`LS`、`Glob`、`Grep`、`Bash`、`Sleep`。
它们没有对应的 `tools` 表行，所以 `ToolResolve` 不会按 Agent 绑定过滤。

- planner、pentest、retester 和用户自建对话 Agent 得到完整 S；worker 只得到其中 6 个
  （去掉 `MultiEdit`、`Glob`、`Grep`）；mainagent、auto、goals、triage 不得到；**reporter 自 §5.1 修复起
  也不得到任何 S 基础工具**（§5.1）。
- planner、worker、pentest、retester 和用户自建对话 Agent 还会得到 `WebFetch`；mainagent、auto、goals、
  triage、reporter 不得到。其中 `SUNCROW_SANDBOX=required` 且运行 ctx 没有 `SandboxRunInfo` 的
  chat 运行（普通 conversation、pentest、手工 chat）自 §5.9 修复起不再得到 `Bash`/`WebFetch`。
- 各角色实际得到的代码侧固定能力以 `agent.CodeFixedTools(agentKey)` 为准（含 harness 注入的会话草稿
  `TodoWrite`），`GET /api/agents/{key}` 的 `code_fixed_tools`/`sandbox_required` 与 Agents 编辑页 Tools
  标签的“代码固定能力”区块同源，不再依赖文档手抄（§5.1）。
- interactive shell 的 5 个 `shell_*` 工具由 Agent 的 `interactive_shell` 开关、全局禁用开关和 sandbox
  模式共同决定，且 `auto`/`mainagent` 在代码中被硬排除；`planner`、`worker`、`pentest` 默认开启该开关，
  但 `SUNCROW_SANDBOX=required` 时不会注入。
- `web_search` 是 Norma harness 的可选模型工具，由全局 web search 配置与 `agents.web_search` 开关共同决定
  （默认 false，可逐 Agent 开启；未配置可用 backend/API key 时即使开启也会被禁用），不在 `tools` 表中，
  也不由 Agent 工具绑定控制。它**不受 `SUNCROW_SANDBOX`/`SandboxEgressPolicy` 管控**：代码里没有
  `SandboxRequired()` 分支，`WebSearchProxy` 是独立配置（`agent/chat.go:226`、`:291`），required 下只要
  全局与 Agent 开关都打开仍可用（默认关闭）。见 `server/server.go:699`–`:709`、`server/manager.go:783`。
  **策略（§7-16 已落地）：** 保持“默认关闭、全局与逐 Agent 显式开启后才可用”，`required` 下不禁用；`System settings`
  的 Web search 卡片与 Agent 编辑页的 Web search 开关在 `sandbox_required` 时如实写明它是 harness 级工具、
  不受任务沙箱/egress 范围管控、`SUNCROW_SANDBOX=required` 不会禁用它；要彻底去掉出网搜索只能关掉这里的开关。
- File 工具限制在运行目录（普通 chat 为 `sessions/<sessionID>/`，retester 为 sandbox 的
  `tasks/retest-<convID>/`）。`Bash` 在 `SUNCROW_SANDBOX=required` 下只走 `suncrow-runner`，且必须
  携带 `SandboxRunInfo`；普通 chat 没有上下文时会直接失败而不是回退本地（`agent/sandbox.go:194`）。
  `WebFetch` 在 required 下用 `SandboxEgressPolicy` 包裹，无上下文时生成 allowlist 为空的策略并拒绝
  所有目标（`agent/webfetch.go:45`、`agent/sandbox.go:270`、`sandbox/policy.go:544`）。当前只有 task
  运行（planner/worker，`server/engine.go:264`）和 `retester`
  （`server/finding_retest_sandbox.go:67`）具备该上下文；普通 conversation 没有注入点。为此
  `assembleChatTools` 在 required 且无上下文时不再注入 `Bash`/`WebFetch`，`Chat` 往 system prompt
  追加 `chatNoSandboxExecNote`；file tools 仍照常注入（见 §5.9）。

### 4.2 Skills

- 仓库当前包含 51 个 `skills/*/SKILL.md`。默认可见性只绑定 `api-recon → worker`（`pentest` 自 §5.11
  起默认不可见，旧库由一次性 `api_recon_pentest_unbind_v1` 关闭），其余 Skill
  都需在 Agent 上显式开启。见 `db/db.go:531`–`:532`。
- 可见 Skill 会合成一个 `Skill` meta-tool；Skill 名称按目录 basename 匹配。加载 Skill 时，可以解锁其
  frontmatter `mcps:` 声明的 MCP。
- `skills/rea/SKILL.md` 声明 `mcps: rea`，`skills/scopesentry/SKILL.md` 声明 `mcps: ScopeSentry`；因此
  Agent 获得对应 Skill 后，调用该 Skill 会解锁对应 MCP 的工具（若 server 已启用且 Agent 可访问）。
- 注意授权联动：Agent 设置页的 Skill 全选会选中所有 Skill；若其中某个 Skill 声明了 `mcps:`（当前仅
  `rea`）且对应 server 已启用，该 MCP 的工具会随 Skill 解锁。批量授权时应提示，不能把“全选 Skill”
  当作“只读能力”。ScopeSentry 也进入同一 Skill 门控路径。
- 当前 `skills/` 目录共 51 个：`api-recon`、`api-security`、`bbot-recon`、`browser-extension-review`、
  `cicd-pipeline-review`、`client-storage-review`、`cloud-container-review`、`cloud-iac-review`、`cloud-iam-review`、
  `cloud-serverless-review`、`cloud-storage-review`、`codeaudit`、`crypto-jwt-review`、`crypto-secrets-review`、
  `crypto-tls-review`、`database-security-review`、`dns-security-review`、`edr-bypass-re`、`electron-security-review`、
  `email-auth-review`、`ghidra`、`graphql-security-review`、`grpc-security-review`、
  `hardware-firmware-review`、`identity-ad-review`、
  `identity-sso-review`、`iot-device-review`、`llm-app-security-review`、`mobile-android-review`、
  `mobile-ios-review`、`message-broker-review`、`network-internal-review`、`network-service-review`、
  `ot-network-review`、`patch-diff`、
  `pentest-report`、`playwright-cli`、`rea`、`recon-asset-intake`、`scopesentry`、`suncrow-scan-ops`、
  `supply-chain-intake-review`、`third-party-code-review`、`vuln-triage`、`web-authz-review`、`web-edge-review`、
  `web-file-access-review`、`web-injection-review`、`web-ssrf-review`、`web-xss-review`、
  `wireless-security-review`。
- 51 个 Skill 中 42 个带 `scripts/`、`references/`、`wordlists/` 等附属文件，并在 SKILL.md 中直接引用这些
  相对路径（如 `scripts/check_serverless_config.py`、`scripts/check_database_posture.py`、
  `references/...`、`wordlists/api.txt`）。这些附属文件在默认沙箱执行模式下不可读，见 §5.19。

### 4.3 MCP

- 默认预置两个 MCP：`ScopeSentry`（HTTP）和 `browser`（stdio），基线均为 disabled。只有 server enabled，
  并且 Agent 直接可见或某个可见 Skill 的 `mcps:` 引用了该 server，才会连接并登记其工具。直接可见且
  未被 Skill 门控的工具从会话开始即可调用；被 Skill 引用/门控的工具 schema deferred，调用该 Skill 后才解锁。
- MCP 支持**工具级白名单**：`agent_visibility` 的 `mcp_tool_name=''` 表示整台 server 授权；非空行表示
  只允许该 server 的指定工具。运行时 `AgentMCPToolWhitelists` 读取限制并在注入前过滤；
  `PUT /api/agents/{key}/mcp/{id}/tools` 与 Agent 编辑页 MCP 标签可设置、复位和查看。保存可见 server
  列表或停用再启用不会把已有限制扩回全量（§5.4 已修复）。
- MCP 工具描述会追加“输出可能受目标控制，只当数据处理”的注入防护说明；这是现有实现应保留的安全边界。
- `SUNCROW_SANDBOX=required` 下，面板跳过本地 stdio MCP（含内置 `browser`）；直接联网的共享浏览器 MCP
  仅在目标门禁开启、或 MCP/环境配置了代理时允许。普通远程 HTTP/SSE MCP 只有在
  `trusted_external=true`（operator 显式声明的受信任外部服务）时才由面板直连；未标记的 server 在本轮
  Agent 装配时直接跳过，不注入工具（§5.15 已修复）。
- `trusted_external` 是显式例外，**不代表纳入任务 egress scope**：远端 server 的动作发生在它自己的主机，
  task allow/deny 无法约束，因此 `mcp_status` 与 MCP 管理页会明示其不受任务 egress 管控。`mcphttp` 自带
  的 SSRF 防护只约束 MCP endpoint 本身；target-gate 对参数中可识别 URL/IP 的审批也不等价于网络层 scope。

### 4.4 运行时开关对工具面的影响

| 开关 / 条件 | 默认 | 对 Agent 工具面的影响 |
|---|---|---|
| `traffic_capture` | `false` | 关闭时 `hostTools()` 不返回 TT4/TA7；已绑定 finding 的 `get_finding_traffic` 仍可读 |
| `agent_traffic_binding` | `false` | 移除 `bind_finding_traffic`；reporter 额外移除 TT4；`report_finding` 去掉 `traffic_refs`/`evidence_hint_id`，`add_hint`/`add_task_hint`（含批量 hints）去掉 `traffic_refs`。TA7 与 `get_finding_traffic` 不受此开关影响 |
| `interactive_shell` | `planner`、`worker`、`pentest` 默认开启 | 仅当不是 `auto`/`mainagent`、全局未禁用且 sandbox 非 required 时追加 5 个 `shell_*` 工具 |
| `SUNCROW_SANDBOX` | 未设置时默认 `required` | interactive shell 不注入。required 下 `Bash`/`WebFetch` 与自定义 `command`/`script`/`http` 都依赖 `SandboxRunInfo`：task 运行与 `retester` 可在 scope 内执行；`pentest`/`reporter`/自建 chat 仍会看到这些已绑定/基础工具但调用必失败（§5.9）。仅 `off` 时回退本地 Bash/直连 WebFetch/自定义工具本地执行 |
| 远程 MCP（HTTP/SSE） | server 默认关闭，须启用并授权给 Agent；`trusted_external=false` | `required` 下未标记为受信任外部服务的远程 MCP 不注入 Agent（fail-closed）；只有 operator 显式标记的 `trusted_external` 才由面板直连，且在 UI/`mcp_status` 明示不受 task egress 管控。共享浏览器另有目标门禁/代理检查（§4.3、§5.15） |
| `web_search` | 全局关闭，各 Agent 默认关闭 | harness 级工具，不读 tools 绑定，也不受 `SUNCROW_SANDBOX`/egress policy 管控；全局启用且该 Agent `web_search=true` 时注入（§4.1） |
| `SUNCROW_TOOL_RAG` | 关闭 | 开启后可投影掉部分已绑定非核心工具；triage 不走 Tool RAG |
| 资产覆盖 | 按任务配置 | 设计上关闭时移除 `list_untested_assets` 和 worker 的 `record_coverage`；但实际会被 `ToolResolve` 补注入回来成为不可用 stub，且 prompt 仍要求调用（§5.22）；`add_task_scope` 保留 |
| Ghidra sidecar（`SUNCROW_GHIDRA_URL`） | 未配置 | G7 仍在 worker 的工具列表中，但 handler 返回 `Ghidra is not configured`（绑定存在 ≠ 能力可用） |

因此本文角色清单中的流量工具应理解为“DB 默认绑定”，实际出现还取决于 capture 和
`agent_traffic_binding`。`report_finding` 的创建能力不因关闭自动绑定而消失，只是不再接收自动绑定参数。

**Agent 编辑页的批量授权现状。** `web/src/components/agent-editor.tsx` 已为 MCP / Skill / Tools 提供
“全选 / 取消选择”：MCP/Skill 通过一次 `setAgentVisibility` 提交；Tools 逐工具调用 `saveTool`，保留每个
工具原有的 `agents`，不会改动其它 Agent 的绑定，失败时回滚并重新读取。Tools 的“全选”只作用于当前
已启用且不受 `traffic_capture` 门控的工具（capture 关闭时跳过 `traffic_search`/`traffic_get`）；
`enabled=false` 的工具不再被全选带入，避免形成“重新启用后自动生效”的潜伏绑定（§3.4，判定逻辑在
`web/src/lib/agent-tool-select.ts`）。

## 5. 工具治理中的已知不一致

1. **【已修复 §5.1】自定义/对话 Agent 的“隐藏能力”没有被工具页表达。**
   `ToolResolve` 只过滤 DB 中存在的工具，SDK 的 S、`WebFetch` 和条件注入的 shell 会直接透传。因此定位为
   “只写报告”的 `reporter` 曾默认拥有 Bash、文件写和 WebFetch，取消工具绑定也关不掉。现已两头都收口：
   - **裁剪：** `agent/chat.go` 新增 `isReportOnlyChatAgent`/`chatAgentHasBaseTools`，`reporter` 的
     `chatBaseTools` 返回空、`assembleChatTools` 不再注入 Bash/WebFetch、`Chat` 不再给它 Bash 环境变量和
     会话工作目录提示（仅保留 harness 级 `TodoWrite` + 可编辑 prompt + 绑定的 DB 工具）。
   - **如实展示：** `agent.CodeFixedTools(agentKey)` 给出每个角色的“代码固定能力”清单（SDK DefaultTools
     + `WebFetch` + `TodoWrite`，按当前 `SUNCROW_SANDBOX` 标注沙箱门槛），`GET /api/agents/{key}` 新增
     `code_fixed_tools` 与 `sandbox_required`；Agents 编辑页 Tools 标签顶部以“代码固定能力（由代码注入，
     不受工具绑定控制）”独立区块展示，`Reporter` 显示为“（无）”，不再和可勾选的 DB 绑定混在一起。
   - 测试：`agent/code_fixed_tools_test.go`（reporter/auto/mainagent/triage 无 SDK 基础工具、planner/worker/
     自定义 chat 清单、与 `Chat()` 实际注入一致、`chatSystem` 必带输出语言规则）。
2. **【已修复 §5.2】无任务上下文角色被绑定了任务型工具（`auto`、`pentest`、自建对话 Agent）。**
   `auto` 默认绑定 `report_finding`，但 Auto 的域工具来自 `buildDomainReg` 的无任务 ToolSet，
   `report_finding` 会直接返回“requires a task context”；它的 `update_finding_report` 与 3 个 access 工具
   也会在无 TaskID 时失败。`pentest` 同样是 chat 运行
   （`RunInfo{SessionID}`，无 `TaskID`），默认绑定中的 `report_finding`、`list_findings`、
   `save_task_credential`、`list_task_credentials`、`ask_operator` 和全部 A13 access 工具在对话里必然报错；
   而 AssetStore 系读工具（`list_assets`、`get_asset_context` 等）是“无任务可用、但无 task scope 过滤”的
   全局资产视图（写工具另受 ingest 授权公司范围约束）。同一张默认绑定表里混着“必失败”和“无任务但可读”
   两类语义，不能只看工具是否存在来判断能否绑定。
   自建对话 Agent 绑定 exploration/任务工具同理。建议给工具增加作用域元数据（task-run / chat-capable /
   global）并在工具页阻止或警告错误绑定；短期至少移除 Auto 的 `report_finding`、`update_finding_report`
   与 3 个 access 工具的默认绑定，并收敛 `pentest` 的任务型默认绑定。
   见 `server/assembly.go:416`、`agent/tools.go:2037`、`agent/tools.go:611`、`server/access_tools.go:149`。
   **已修复（默认绑定部分）：** `agent/toolcatalog.go` 的 `builtinToolsByAgent()` 不再给 `auto` 默认
   `report_finding`，`pentest` 只保留 chat 可用的资产库工具（`list_assets`/`get_asset_context`/
   `insert_assets`/`ingest_asset_observations`/`list_companies`）；`server/access_tools.go` 的
   `accessToolBindings` 改为只绑 `worker`；`server/orchestration.go` 的 `defaultAgentsForSeededTool` 统一
   给出 orchestration/platform 工具的默认绑定（`ask_operator`→worker、`update_finding_report`/
   `bind_finding_traffic`→reporter、`get_finding_traffic`→reporter/worker/planner/mainagent、
   `mcp_status`→auto/worker/pentest），首次 seed 与工具页“恢复默认”共用它；`seedTaskCredentialBindings`
   只绑 worker。旧库由 `seedAutoTaskToolUnbind`（flag `auto_task_tool_unbind_v1`）在
   `seedOrchestrationTools` 末尾一次性从 `auto`/`pentest` 摘除 `autoTaskOnlyTools`；之后用户主动重绑不会被
   覆盖。**已落地（作用域元数据与告警，§5.2）：** `agent/tool_scope.go` 给出代码级作用域分类
    （`chat-capable` / `task-run` / `global-admin`，另带 `destructive` 标记），`GET /api/tools` 为每个内置工具
    附加 `scope`/`scope_note`/`destructive`；Tools 页卡片与编辑页展示徽标，`task-run` 工具绑定到 chat Agent
    时显示“需要任务运行上下文、对话中调用会失败”的告警，Agent 编辑页对 chat Agent 显示同样的提示。
    测试：`agent/tool_scope_test.go`（探索图封装工具必须分类为 task-run、auto/pentest 默认绑定不含 task-run）、
    `server/tool_scope_api_test.go`。测试：
   `agent/toolcatalog_test.go` 的 `TestTaskOnlyToolsNotDefaultBoundToTasklessChat`、
   `server/taskless_chat_default_bindings_test.go` 的 `TestAccessToolBindingsExcludeTasklessChat`、
   `TestAutoAndPentestTaskToolUnbindMigration`、`TestSeededToolDefaultsNeverBindTaskOnlyToolsToTasklessChat`。
3. **【已修复 §5.3】`goals` 绕过统一工具治理。**
   `goals` 直接构造固定工具并启动 session，不经过 `AugmentTools/ToolResolve`；它实际还硬编码了 catalog
   未声明为 goals 默认工具的 `add_task_scope`。因此 UI 解绑、禁用和 schema 覆盖对 goals 不生效。建议让
   goals 走统一装配并保留代码 allowlist，或明确标记为不可配置角色。
   - **已落地：** `agent/goals.go` 的 `DecomposeGoalsWithProvider` 先构造 base
     （`set_goals`、`set_constraints`，有资产库与 task_id 时加 `add_task_scope`），带上
     `RunInfo{TaskID, ExplorationID, AgentKey:"goals"}` 与 `WithRunToolSet(ctx, tsx)` 调
     `AugmentTools(gctx, "goals", base)`，再按 `goalDecomposerTools` allowlist 过滤。
     `agent/assembly.go` 对 `agentKey=="goals"` 跳过 Skill/MCP/host 增强与 Tool RAG（仍走 `ToolResolve`）；
     `agent/toolcatalog.go` 的 `builtinToolsByAgent()["goals"]` 增加 `add_task_scope`（旧库由
     `server/orchestration.go` 的 `seedGoalsAddTaskScopeBinding`，flag `goals_add_task_scope_binding_v1`
     一次性补绑）。`set_goals` 被治理掉时在调用模型前返回 `ErrGoalDecompositionSetGoalsUnavailable`；
     `goalsScopeTail` 仅在 `add_task_scope` 仍在解析结果里时追加。测试：
     `agent/goals_governance_test.go`（resolver 收到 agentKey=goals、描述覆盖到达模型请求、去掉
     `set_goals` 立刻报错且不调模型、scope 提示尾跟随解析结果、allowlist 过滤）与
     `server/goals_tool_binding_test.go`（三工具绑定含 goals + 旧库迁移补绑）。
4. **【已修复】MCP 缺少工具级最小权限。**
   已把 `mcp_tool_name` 落到运行时过滤与管理链路：非空名单只注入所选工具，空值行维持整台 server 授权；
   Agent 编辑页可展开查看/勾选工具并复位为全量，`PUT /api/agents/{key}/mcp/{id}/tools` 校验工具属于该
   server 的发现缓存。批量可见性保存和停用/启用保留已有白名单，不会静默扩权。
   测试：`server/mcp_tool_whitelist_test.go`。
5. **能力清单需要通过合同测试防漂移。**
   现有测试主要验证代码基础集，较少验证“默认 DB 绑定 + AugmentTools + ToolResolve”后的最终有效工具。
   建议为每个内置角色补一条解析后工具集合断言，并与本文清单对应。
6. **【已修复 §5.6】Finding ID 语义不统一，容易让 Agent 用错 ID。**
   `get_finding_traffic`、`bind_finding_traffic` 和新的 `set_finding_severity` 应使用 standalone finding ID；
   `update_finding_report` 的参数虽然叫 `finding_id`，实际仍要求 exploration node ID。当前只靠 prompt
   guidance 区分。建议新增工具统一使用 standalone ID，`update_finding_report` 增加明确的
   `finding_node_id` 名称并保留兼容别名，同时返回结构始终带 `id_kind` 或两类 ID 的显式字段。见
   `agent/finding_workflow.go:13`。
   **已修复：** `update_finding_report` 新增显式 `finding_node_id`（exploration node id），`finding_id` 保留
   为同一 node id 的 legacy alias；两者同时给出且不一致时拒绝，schema 的 `required` 改为 `[report]`；
   成功回执同时输出 `finding_node_id` 与 standalone `finding_id`。旧库由
   `seedUpdateFindingReportNodeIDParam`（flag `update_finding_report_node_id_param_v1`）一次性补属性/放宽
   required，保留用户编辑过的描述与自定义属性。reporter prompt、`get_finding_traffic` 描述与
   `findingIDGuidance` 同步。测试：`TestUpdateFindingReportNodeIDParamMigration`、
   `TestUpdateFindingReportAcceptsFindingNodeIDAndLegacyAlias`。
7. **【已修复 §5.7】一次性默认绑定迁移会叠加出与 seed 意图不一致的结果。**
   `seedOrchestrationTools` 对 `bind_finding_traffic` 特意只写 `["reporter"]`，但同一函数随后调用的
   `seedAutoDefaultBindings` 会在首次启动时把 `orchestrationTools()` 全量补绑给 `auto`（含该工具），
   因此全新库上 Auto 实际也持有 `bind_finding_traffic`（当前由默认关闭的 `agent_traffic_binding` 隐藏）。
   新增“只默认绑定给某个角色”的工具时，必须核对 `seedOrchestrationTools`、`seedAutoDefaultBindings` 与
   各 `seedXxxBindings` 的叠加结果，必要时在 seed 之后显式覆盖绑定，并补一条默认绑定断言测试。
   见 `server/orchestration.go:677`、`:1280`。
   **已修复：** `seedAutoDefaultBindings` 跳过 `autoTaskOnlyTools`；`seedAutoReportFindingBinding` 移除；
   `seedOrchestrationTools` 与工具页“恢复默认”（`pgResetTool`）统一用 `defaultAgentsForSeededTool`，
   `bind_finding_traffic`/`update_finding_report` 只默认绑 reporter、`get_finding_traffic` 只绑
   task-scoped readers；`seedFindingWorkflowTools` 的 `get_finding_traffic` 迁移目标也不再包含
   auto/pentest；`seedAutoTaskToolUnbind` 位于 `seedOrchestrationTools` 末尾做一次性清理，避免被后续
   seeder 重新加回。测试：`TestAutoAndPentestTaskToolUnbindMigration`、
   `TestSeededToolDefaultsNeverBindTaskOnlyToolsToTasklessChat`。
8. **【已修复】流量证据读写的归属校验在 chat 运行下缺位。**
   `get_finding_traffic` 与 `bind_finding_traffic` 只调用 `agentFindingTrafficAccess`；该函数只在
   `RunInfo.TaskID > 0` 时校验 `findingProvenanceInTask`，`TaskID == 0` 直接放行
   （`server/finding_workflow.go:128`）。而 `reporter` 是触发式 chat 运行，任务归属放在 `SourceTasks`，
   只有 `findingCallerTaskIDs` 会读它，`RunInfo.TaskID` 为 0；所以 reporter 调用这两个工具时实际不做来源任务
   校验，手工对话绑定后也可按 ID 读取任意 finding 的已绑定流量；开启 `agent_traffic_binding` 后，
   `bind_finding_traffic` 还能为任意 finding 追加 traffic 绑定。`update_finding_report` 已用
   `findingReportWritableByCaller` 做了正确的 fail-closed 校验。建议 `agentFindingTrafficAccess` 改为复用
   `findingCallerTaskIDs`，无任务上下文一律拒绝（手工 chat 如确需读证据，应走单独且有授权的入口）；
   新增的 `set_finding_severity` 不要复制这一缺口。
   - 修复：`agentFindingTrafficAccess`（`server/finding_workflow.go`）改为与
     `findingReportWritableByCaller` 同一套调用方身份：`findingCallerTaskIDs`（任务运行取 `RunInfo.TaskID`，
     触发式 chat 取 server-owned `SourceTasks`），无任务上下文（手工 chat）读写都拒绝；所属任务可读写，
     继承任务只读（写返回 “read-only”），其它任务返回 “cannot read this finding”。
   - 测试：新增 `server/finding_traffic_access_test.go`（手工 chat 拒绝、所属任务与 triggered reporter
     允许、其它任务/其它触发来源拒绝、继承只读）；既有 reporter 流程测试改为带 `SourceTasks` 的真实上下文。
9. **【已修复】工具存在 ≠ required 模式下可执行：普通 chat 的 Bash/WebFetch 曾是“死工具”。**
   `SUNCROW_SANDBOX` 未设置时默认 `required`（`sandbox/types.go:207`）。普通 chat 只写
  `RunInfo{SessionID}`（`agent/chat.go:264`），`WithSandboxRunInfo` 的注入点只有 task 运行
   （`server/engine.go:264`）、retester（`server/finding_retest_sandbox.go:67`）、资产探测
   （`server/asset_probe_context.go:44`）和目标指纹（`server/target_fingerprint.go:141`），没有普通
   conversation 的入口；`agent/sandbox.go:194` 的 `sandboxBashTool` 在 required 下调用
   `ExecInSandbox`，缺少上下文时返回 “Bash cannot run here: this standalone conversation has no sandbox
   execution context … Do not retry Bash”。`agent/webfetch.go:45` 与 `agent/sandbox.go:270` 的
   `SandboxEgressPolicy(ctx)` 在没有 `SandboxRunInfo` 时得到空 allowlist 策略，`CheckURL` 对任何域名或
   字面 IP 都返回 `egress denied … not in task scope`（`sandbox/policy.go:544`）。这是正确的 fail-closed
   安全行为，但工具列表没有表达“当前不可用”。
   结果：在 MCP 默认均禁用的默认部署下，`pentest` 这个“单 Agent 渗透对话”实际只能使用文件工具与平台资产
   DB 工具，**不能通过 Bash/WebFetch 执行命令或发 HTTP**（`api-recon` Skill 也能加载，但步骤依赖
   Bash/python3/curl，`skills/api-recon/SKILL.md:95`、`:151`，同样跑不了）。例外是 harness 级
   `web_search`（§4.1）以及运维显式标记为 `trusted_external`、启用并授权的远程 HTTP/SSE MCP（§5.15），
   二者都不受这里讨论的
   task egress 约束；`reporter` 和自建 chat 同样如此，模型还会按工具
   描述尝试 Bash/WebFetch 并在拒绝上浪费轮次。建议按投入从小到大处理：
   1. required 且无沙箱上下文的 chat 不再注入 `Bash`/`WebFetch`，至少在工具页与工具描述中标注“需任务
      上下文 / 当前不可用”，并让 WebFetch 的拒绝也像 Bash 一样明确提示不要重试；
   2. 若产品要保留单 Agent 渗透对话，为 conversation 显式绑定一个 operator 批准 scope 的 sandbox 会话
      （带 scope/deny 与审计，记录发起会话），而不是简单放开本地回退；
   3. 无论选哪种方案都保持 fail-closed：不得为了“让 chat 能用”而放行空范围或绕过 egress policy。
    **同一限制也覆盖自定义工具。** `shell` 类型不会生成可调用工具，只作为 Bash 的环境提示
   （`server/customtool.go:465`）；command 在 required 下直接调用需要 `SandboxRunInfo` 的
   `ExecInSandbox`（`:576`、`agent/sandbox.go:151`），script 会尝试准备临时文件后走同一个入口
   （`server/customtool.go:638`、`:1233`；没有工作目录时会更早失败），http 则用空的
   `SandboxEgressPolicy` 做 `CheckURL` 并拒绝所有目标
   （`:744`、`:750`、`agent/sandbox.go:270`）。因此，Auto 虽然可通过默认绑定的
   `create_custom_tool` / `update_custom_tool` 创建工具并写入任意 `agents` 绑定，绑定给 Auto、
   `reporter` 或手工 chat 后仍不可执行；绑定给带 `SandboxRunInfo` 的任务运行或 retester 时才具备执行
   条件。工具页应把这类工具标注为“需任务 sandbox 上下文”，或在无上下文时从当前工具面移除；command /
   script / http 的拒绝提示与 Bash 一样必须明确不可重试，不能退回 panel 本地执行或放行任意 URL。
    - 已修复（按运行上下文决定是否注入，不放开 fail-closed）：
      `agent/chat.go` 的 `chatSandboxExecAvailable(ctx)` 在 `SandboxRequired()` 时只认 ctx 上的
      `SandboxRunInfo`；`assembleChatTools` 在不满足时从 base 去掉 `Bash`、也不再追加 `WebFetch`，
      `Chat` 同时往 system prompt 追加 `chatNoSandboxExecNote`（本会话无任务沙箱上下文、不要用其它途径
      执行命令或抓 URL、需要时让用户按任务运行）。retest chat 带 `retest-<id>` 的 `SandboxRunInfo`，
      非 required 模式整体不变。
    - 自定义 `command`/`script`/`http`：`Server.hostTools(ctx)`（`server/orchestration.go`）用同一判据，
      在 required 且无沙箱上下文时既不把工具放进可调用列表，也不写入 `deferred` 广告
      （`wireAgentAugment` 的 provider 签名随之改为带 ctx）；带 `SandboxRunInfo` 的 task 运行、retest、
      资产探测与目标指纹照旧保留。`shell` 类型仍只是 Bash 的环境提示、不生成可调用工具。
    - 测试：`agent/chat_sandbox_tools_test.go`（required 无上下文不含 `Bash`/`WebFetch`、retest 上下文
      保留、沙箱关闭保留）与 `server/customtool_sandbox_context_filter_test.go`（`hostTools` 的可调用与
      deferred 两处过滤，沙箱关闭 / 任务上下文不受影响）；`go test ./agent` 全量与 server 相关用例通过。
    - 已修复（工具页如实标注）：`web/src/app/(main)/system/tools/page.tsx` 在 System tools 页说明
      “代码固定基础能力（Read / Write / Edit / MultiEdit / LS / Glob / Grep / Bash / WebFetch + Skill
      访问）由代码按 Agent 注入、不是本表工具行”；`command`/`script`/`http` 自定义工具卡片显示
      “需任务沙箱上下文”徽标，tooltip 说明 `SUNCROW_SANDBOX=required` 下独立对话不会注入，5 个
      locale 同步。若产品要保留 `pentest` 单 Agent 渗透对话，仍需按上文第 2 条给它绑定独立的 operator
      批准 scope 的 sandbox 会话（产品决策，不阻塞当前落地）。
10. **工作流专用 Agent 混进了聊天页的 Agent 选择器。**
    `reporter`（Report writer）和 `retester`（Vulnerability Retest）是启动时自动创建的 `builtin=false`
    Agent（`server/orchestration.go:1073`、`server/finding_retests.go:222`），但它们不是普通对话助手：
    - `reporter` 由 `seedReporterAgent` 创建的 `on_tool_call` 触发器拉起，触发条件是任务运行中出现
      `report_finding` 的 `tool_result`（`server/orchestration.go:1098`、`server/scheduler.go:298`、
      `db/triggers.go:248`）；
    - `retester` 由 finding 详情的复测面板发起（`web/src/app/(main)/function/findings/detail/page.tsx:360`
      → `POST /api/exploration/findings/{id}/retests`）。
    聊天页的选择器过滤条件是 `!a.builtin || a.role === "assistant"`（`web/src/app/(main)/chat/page.tsx:1279`，
    传给 `DraftChat` 于 `:1597`），于是这两个 `builtin=false` 的 Agent 会以 “Custom” 出现在新建对话的
    Agent 下拉里；服务端 `POST /api/conversations` 没有 chat-capable 校验，只要求 Agent 存在
    （`server/conversations.go:76`）。同一个 API 缺口也允许把 `goals`/`planner`/`mainagent`/`worker`
    作为 `agent_key` 直接建普通会话（UI 隐藏但 API 不拒绝）：`chatBaseTools` 只对 `auto` 特判
    （`agent/chat.go:124`），这些角色会以普通 chat 身份拿到 S + WebFetch，而不是任务运行时工具集，同样
    踩无任务上下文的坑。
    一旦手动开聊：`reporter` 的 `update_finding_report` 会返回 “requires a task context; manual chats
    cannot write a finding's report”（`server/finding_workflow.go:172`），`retester` 的
    `get_finding_retest_context` 会返回 “the current session is not associated with a retest record”
    （`server/finding_retests.go:153`），且两者都不带 `SandboxRunInfo`（§5.9）。它们常被误认为“一直没用过
    的 Agent”——不是多余设计，而是聊天页把它们当成了可选对话 Agent。
    建议：给 Agent 增加 `chat_selectable`（或同等的 workflow-only 标记），聊天页只列可手动对话的 Agent，
    Agents 管理页仍保留二者用于查看/编辑 prompt 与绑定；或最小改动先把 `reporter`/`retester` 从聊天
    选择器排除、在 `POST /api/conversations` 用 chat-capable 白名单拒绝非对话角色（含 `goals`/`planner`/
    `mainagent`/`worker`）创建手工会话，并提示从对应工作流入。若希望 `reporter` 自动运转，还应确认其
    触发器行存在且 enabled。
    - 【已修复】服务端 `server/conversations.go` 的 `pgCreateConversation` 在落库前调用 `chatSelectableAgent`：
      内置 Agent 只有 `role='assistant'`（`auto`、`pentest`）可建手工会话，`goals`/`planner`/`mainagent`/
      `worker` 以及 `reporter`/`retester` 一律 400 并说明其工作流入口；用户自建 Agent 仍可建会话。聊天页
      `chat/page.tsx` 的 `chatAgents` 选择器同步排除 `reporter`/`retester`（Agents 管理页仍可编辑二者）。
      测试：`server/agent_chat_guard_test.go`（六类角色 400、`auto` 与自建 Agent 200）。
      已落地：Agent 新增 `chat_selectable` 字段（迁移 `db/migrations/0175_agent_chat_selectable.sql`），
      自建 Agent 可在 Agents 编辑页用“手动对话”开关设为仅工作流：`chatSelectableAgent` 拒绝其手动会话，
      聊天页选择器按 `chat_selectable` 过滤（内置角色仍按 role 规则）；`PUT /api/agents/{key}/config` 支持
      该字段（内置角色返回 400）。测试：`server/agent_chat_selectable_test.go`、`server/agent_chat_guard_test.go`。
11. **【已修复 §5.11】`pentest` 的默认 prompt 按任务型 solo 流程编写，但 chat 工具面撑不起它。**
    `pentest` 是内置对话 Agent（`builtin=true`、`role=assistant`，聊天页可选，`db/db.go:341`），prompt
    来自 `pentestDefaultTmpl`（`agent/promptcatalog.go:40`）。该 prompt 明确要求使用
    `record_fact`、`ingest_scan_output`、`search_asset_plane`、`list_task_findings`、`traffic_search` /
    `traffic_get`、`report_finding`、`list_findings`、`ask_operator` 等工具（`:63`–`:65`），但：
    - 前 5 个（以及 P3）默认没有绑定给 `pentest`（`agent/toolcatalog.go:67` 只有
      `list_assets`/`get_asset_context`/`insert_assets`/`ingest_asset_observations`/`report_finding`/
      `list_findings`/`list_companies`/任务凭据读写，另加 `mcp_status`、`ask_operator`、`get_finding_traffic`、
      A13），`ToolResolve` 会把它们过滤掉；
    - `report_finding` 在 chat 里返回 “requires a task context”（`agent/tools.go:2038`），`list_findings`
      走 exploration graph 的 `needExploration`（`agent/tools.go:611`），`ask_operator` 要求
      `TaskID != 0 && IntentID != 0`（`server/ask_operator.go:62`），`save/list_task_credential` 与 A13
      同样依赖任务上下文（§5.2）；`traffic_refs` 默认被 `agent_traffic_binding=false` 从
      `report_finding` schema 中移除；
    - 默认 `required` 下 `Bash`/`WebFetch` 不可用、`api-recon` 脚本跑不了（§5.9）。
    结果：即使 `SUNCROW_SANDBOX=off` 恢复了 Bash/WebFetch，`pentest` 也只是一个“带 shell/WebFetch 的
    通用助手 + 资产库读写”，不是 prompt 描述的任务图集成 solo pentester（finding/凭据/access/ask_operator
    仍失败）；在默认 `required` 部署下连 shell/WebFetch 都没有。若产品要保留这个角色，应二选一：给它真正的
    task 运行时（TaskID/IntentID、sandbox scope、finding 归属），或把 prompt 与默认工具面重写成 chat 专用
    并删掉任务型指令；若两者都不做，应把它从默认聊天入口隐藏/移除，而不是保留一个“看起来能做全套、
    实际默认跑不动”的入口。
    - **【已落地·方案 B】** `pentestDefaultTmpl` 已重写为 chat 专用：开头即声明“这是对话不是任务运行”，
      不把 `report_finding`/`list_findings`/`ask_operator`/任务凭据/`access_*` 当可用工具，任务型执行
      引导操作员改用任务（Tasks 页或 Auto `spawn_task`）。prompt 只引用默认真实可得的能力：文件工具、
      `TodoWrite`、资产库 5 个工具、可选 `web_search`、可选 Skill/MCP，以及“仅在被注入时”的 `Bash`/
      `WebFetch`；`agents.description` 改为“Penetration testing assistant (conversation)”。旧库 prompt 由
      `reseedPentestPrompt`（`agent.UpgradePentestPrompt`，只替换仍带旧开头句的文本）一次性迁移；
      `api-recon` 移出 `pentest` 默认 Skill 可见性（旧库一次性 `api_recon_pentest_unbind_v1`）。测试：
      `TestPentestPromptIsChatOnly`、`TestUpgradePentestPrompt`、`TestPentestIsChatOnlyDefaults`，
      原先断言 pentest 携带任务型纪律片段的 6 个 seed 契约测试同步收缩为只断言 `worker`。
      中期方案 A（operator 批准 scope 的独立 sandbox 会话）仍是有价值但更重的选项，留待产品决策。
12. **两处低优先级一致性缺口（§5.12，已收敛）。**
    - `pentest` 在 `builtinAgents` 中被显式写入 `run_seconds=0`（`db/db.go:341`，同组其他角色传 `nil`
      走 1200 默认），而 `agentRunSeconds` 把 0 解释为“无限”（`server/server.go:608`）。`max_turns` 列
      对所有 Agent 默认均为 0（无限），并非 `pentest` 独有；但 `pentest` 是唯一同时默认开启
      `interactive_shell` 且 `run_seconds=0` 的 chat 角色，建议确认“无限墙钟 + 无限轮次”是否产品本意并在
      UI 显式展示；若不是，只对齐它的 1200 秒墙钟，不要误改所有 Agent 的共享 `max_turns` 默认。
      **【已收敛】** 保留 `run_seconds=0` 作为产品本意：`pentest` 是操作员亲自发起、可随时中止的交互式
      对话，不应被单轮墙钟掐断；Agents 编辑页的输入框标签已是“Run duration (seconds, 0 = unlimited)”，
      `db/builtin_agent_defaults_test.go` 固定“仅 pentest 为 0、其余走 1200”这一默认，避免被顺手改掉。
    - `outputLanguageRule` 的注释称“附加到每个 Agent 的可编辑正文之后”（`agent/prompt.go:75`），但 chat
      路径只给 `auto` 和 `pentest` 注入（`agent/chat.go:113`），custom chat、`retester`、`reporter` 没有；
      `reporter` 的默认 prompt 还硬编码 “Write in English throughout”。
      **【已修复】** `chatSystem` 对所有 chat 运行（`auto`、`pentest`、`retester`、`reporter`、自建 Agent）
      统一追加 `outputLanguageRule`；`ReporterDefaultPrompt` 去掉英文硬编码，改为“按操作员语言书写（以
      代码侧输出语言规则为准）”，旧库由一次性迁移 `upgradeReporterPromptLanguage`（只改仍原样带旧句子的
      prompt，用户改过的不动）同步。测试：`TestChatSystemAlwaysPinsOutputLanguage`、
      `TestUpgradeReporterPromptLanguage`。
13. **全局编排读取和来源任务内读取共用了同一组、仅信任参数的 `task_id` 工具。**
    `delegateToTask` 明确按入参解析任意 `task_id`，随后换到目标任务的 Store 执行
    （`server/orchestration.go:181`）；`get_task_graph`、`list_task_findings`、`get_task_worker_trace`、
    `list_task_worker_traces`、`search_task_worker_traces`、`get_task_node_detail` 全部走这条路径
    （`:477`–`:554`）。这对默认持有全部 orchestration 工具的 `auto` 是设计好的全局编排能力，但
    `reporter` 也被默认绑定这 6 个读取工具（`:1062`）。触发运行启动时已经把来源任务写入服务端持有的
    `SourceTasks`（`server/conversations.go:618`、`agent/runinfo.go:55`），这些读取工具却没有像
    `update_finding_report` 那样检查来源任务；手工会话更因 `SourceTasks` 为空而没有可收窄的范围。
    结果是：reporter 或任何被授予这些工具的自建 Agent，实际可按参数读取任意任务的图、finding 和
    worker trace（findings 与 node detail 还包含完整证据/PoC），而不只处理触发它的任务。
    建议把“跨任意任务读取”做成服务端显式授予的全局能力，而不是仅凭普通工具绑定获得：
    1. Auto 的全局编排保留原行为，但由独立的 `global_task_read` 能力或单独命名的 `*_any_task` 工具授权；
    2. reporter 的触发运行只允许 `RunInfo.TaskID` / `SourceTasks` 中的任务，越界或空来源一律拒绝；
       若 reporter 被手工开聊，应直接拒绝这些任务读取工具；
    3. `delegateToTask` 或其调用包装统一执行任务归属判定，不能逐个工具靠说明文字约束；
    4. 增加“reporter 可读来源任务、拒绝邻近任务；Auto 仍可显式全局读；手工会话拒绝”的合同测试。
    此项与 §5.8 的 finding traffic 校验互补：即使补齐了 traffic 归属，若这 6 个任务读取工具不收紧，
    reporter 仍能跨任务取得 finding 与执行证据。
    - 【已修复】`agent.RunInfo` 新增 server-owned 的 `AgentKey`（由 `Chat`/`MainAgent`/`Planner`/`Worker`
      运行构造器写入，模型不可设置）；`server/orchestration.go` 的 `delegateToTask` 在执行前调用
      `delegateTaskAllowed`：`auto` 保留跨任意任务的平台编排能力，其它调用方只允许 `RunInfo.TaskID`
      或 `SourceTasks` 内的任务，手工会话（两处都没有）一律拒绝，且拒绝发生在 `s.m.Task(...)` 查找之前，
      不暴露任务是否存在。该检查覆盖 6 个任务读取工具以及同样走 `delegateToTask` 的 `add_task_hint`、
      `set_goals`、`set_constraints`（后两者对 Auto 的全局委托语义不变）。测试：
      `server/orchestration_scope_test.go`（reporter 可读来源任务、越界拒绝、手工会话拒绝、Auto 仍可全局读）；
      `finding_workflow_test.go`、`orchestrator_tools_test.go` 的既有调用改为显式 auto/reporter 运行上下文。
    - 可选后续增强（非阻塞、本轮不实施）：把“跨任意任务读取”做成可显式授予的自定义全局能力；当前固定
      只给 `auto`，worker/planner 若被额外绑定这些工具只能读本任务（保持最小权限与 fail-closed）。
14. **【已修复】平台配置更新工具把“未提供字段”当成清空或默认值。**
    - `update_custom_tool` 的 schema 把 `description`、`schema`、`agents`、`deferred`、`enabled`
      都描述为可选，缺失时 `enabled` 还默认成 `true`（`server/platform_tools.go:185`、`:198`），但
      update 最终把 description/schema/agents/enabled/deferred 整行覆盖（`db/tools.go:181`）。Auto 若只想
      按 key 更新 `kind`/`exec`，省略的字段会变成空字符串、`{}`、`[]`、`true`、`false`，工具会从所有
      Agent 解绑、丢掉参数 schema 与描述并重新启用。
    - `update_mcp` 更直接：`mcpToolInput.toDB()` 把缺失的 `enabled` 当 `true`、`insecure` 当 `false`
      （`server/platform_tools.go:348`），`toolUpdateMCP` 不读取旧行合并而是整行 `SaveMCP`
      （`:384`）；`SaveMCP` 会覆盖 name/transport/command/args/env/url/enabled/insecure/timeout
      （`db/config.go:1008`）。`timeout_seconds` 甚至不在 Agent 输入 schema 中，每次更新都会被 0 归一回
      120。Auto 即使只想传 `id+name+transport+enabled=false` 停用 server，也会清空 command/args/env/url，
      删除已存连接头和凭据，并把其它缺失选项改回默认值；不存在的 id 还会因 UPDATE 不检查 affected rows
      而向 Agent 返回 `mcp updated` 成功（`db/config.go:1030`）。
    建议两个 update 都使用字段出现性（指针或 patch DTO）保留未提供字段，masked secret 未替换时保留旧值；
    只让显式 `null`/空数组执行清空，或另设要求完整对象的 replace 接口。分别补测试断言局部更新后未提供的
    description/schema、Agent 绑定、MCP 连接字段、凭据引用、timeout 与 enabled 均保持不变。
    - 修复：`customToolToolInput` / `mcpToolInput` 的可选字段改成指针（`*string`/`*bool`/`*[]string`/`*int`）
      区分“未提供”与显式空值；`json.RawMessage` 字段（`exec`/`schema`/`args`/`env`）用 `jsonProvided`
      判断（缺失与 `null` 都不覆盖）。
      `update_custom_tool` 以 `GetTool` 的旧行为底，只覆盖实际传入的 description/kind/exec/schema/agents/
      deferred/enabled；`kind` 变为 `command`/`script`/`http` 时若未同时提供 `exec` 直接拒绝，避免把旧类型的
      exec 静默沿用；`http` 的 schema 校验针对合并后的最终 schema。`agents: []` 解绑全部、`enabled:false`
      只停用不改其它字段。
      `update_mcp` 先 `ListMCP` 找到旧行（不存在则报错，不再返回成功），在其副本上只覆盖传入字段，
      `timeout_seconds` 也进入 schema 且省略时保留旧值；传入的 `env` 先经既有 `unmaskMCPEnv`，占位符回传
      保留原凭据（目的地变化时仍要求重新输入）。`create_custom_tool` / `create_mcp` 的默认值行为不变。
    - 测试：`server/platform_partial_update_test.go`（`TestUpdateCustomToolKeepsOmittedFields`、
      `TestUpdateMCPKeepsOmittedFields`）覆盖局部更新保留字段、显式 `agents:[]` 解绑、改 kind 缺 exec 拒绝、
      MCP 省略字段/timeout 保留、masked env 保留凭据、未知 id 报错、create 仍要求 name/transport。
15. **【已修复】远程 HTTP/SSE MCP 的任务执行不受 `SUNCROW_SANDBOX=required` 的 egress policy 约束。**
    `required` 只跳过面板本地 stdio MCP；普通 HTTP/SSE server 由 `connectMCP` 在面板进程直接连接
    （`server/mcpdiscover.go:39`、`server/assembly.go:104`），工具调用把参数原样发给远端并执行
    （`mcphttp/client.go:430`）。`sharedBrowserAllowedInSandbox` 的 target-gate/代理条件只覆盖被识别的
    共享 `browser` 特例（`server/assembly.go:108`、`:458`），不会套用到其它 MCP；连接路径也没有读取
    `SandboxRunInfo` 或在每个调用上检查 `SandboxEgressPolicy`。因此，一个启用且对 Agent 可见的远程
    MCP，可以在没有 task/retest sandbox 上下文的普通 chat 中运行，也可以在 task 内向 allowlist 之外的
    目标发起动作。`mcphttp` 的 SSRF guard 只保护 MCP endpoint，guard 对参数中 URL/IP 的 target-gate
    审批也只是静态识别与人工确认，不能替代网络层 scope。
    不能简单把所有远程 MCP 一并禁用：ScopeSentry 一类是外部扫描/运维服务，需要由产品决定它是否属于受信任
    的平台能力。建议把 MCP 明确分成“平台/外部服务（由运维显式信任、沿用该服务自身授权范围，并决定哪些
    Agent 与工具可见）”和“任务执行面（必须随 task sandbox 运行，或经 task scope 的 egress proxy；无
    `SandboxRunInfo` 时拒绝）”。至少先在 UI/文档标注远程 MCP 不受 `required` 约束，并允许运维显式确认
    这一信任级别；不能把“MCP server 已启用”误当成“已在任务范围内”。验收需分别覆盖 task/chat、
    stdio/HTTP/SSE、共享 browser/普通远程 MCP，以及 ScopeSentry 一类受信任外部服务不被一刀切误封。
    已落地：`mcp_servers.trusted_external` 作为 operator 显式声明；`required` 下未标记的 HTTP/SSE MCP 在
    `wireAgentAugment` 中跳过并记录日志，不会被注入任何 Agent（远程 server 的动作发生在自身主机，面板无法用
    task proxy 约束它，因此选择 fail-closed，而不是假装 task-bound）。只有 `trusted_external=true` 的远程
    server 才允许面板直连，并在 `mcp_status`、MCP 卡片与编辑页明确标注“不受 task egress 管控”；Auto 的
    `create_mcp`/`update_mcp` 也可设置该字段，但仍受持久化 operator 审批。共享 browser 继续走原有
    target-gate/代理检查。ScopeSentry 在新库与旧库一次性迁移中标为受信任外部服务。
    测试：`server/mcpdiscover_sandbox_test.go` 覆盖 HTTP/SSE、trusted/untrusted 与 sandbox=off；
    `server/platform_partial_update_test.go` 覆盖局部更新不丢失/可显式修改 `trusted_external`。
16. **【已修复】Agent 的 `enabled` 字段没有形成统一启停语义。**
    `agents.enabled` 会被读出并在管理页展示，但手工创建会话只检查 Agent 是否存在
    （`server/conversations.go:100`），真正运行 turn 时也只按 key 读取配置，不检查 `Enabled`
    （`:695`）；P3 scheduler 只过滤 trigger 的 `enabled`（`server/scheduler.go:117`），
    `StartTriggeredRun`/`runTriggeredRun` 也不复核 Agent；任务角色解析同样无视该字段。当前只有
    finding retest 入口明确检查 `a == nil || !a.Enabled`（`server/finding_retests.go:96`）。而且现有
    HTTP 管理 API 没有设置 Agent `enabled` 的入口，字段更像未完成的管理语义。若它是停用开关，应在会话创建
    与每次 turn、trigger 入队/执行、task role 解析处统一 fail-closed，并定义运行中停用如何收尾；若不是，
    应删除该展示或把它明确标成只用于 retester 的种子检查，避免运维以为禁用已生效。
    已落地：保留 `enabled` 为平台级停用开关，并定义运行中停用的边界为“当前已开始的回合允许收尾，下一回合
    不再启动”。`db.ListEnabledTriggers` 改为只返回所属 Agent 也 enabled 的 trigger；`StartTriggeredRun` /
    `runConversationTurn`、创建与继续会话、`taskRuntimeAvailable`、`resolveTaskRoleLLM`、`createGoals` 和
    retester 入口均检查该字段（数据库读取失败 fail-closed）；`PUT /api/agents/{key}/config` 新增可选
    `enabled`，Agents 编辑页的 Config 标签新增即时保存的 Enabled 开关及行为说明，5 个 locale 同步。
    测试：`server/agent_enabled_test.go` 覆盖管理 API 写入、运行时角色判断、禁用后 trigger 不可调度、任务角色
    解析返回 `agent_disabled`，以及重新启用后 trigger 恢复。
17. **【已修复 §5.17】全局资产硬删除没有进入持久化/破坏性审批边界。**
    `delete_assets_by_host` 默认绑给 Auto，并在 Auto 默认 prompt 中被列为平台管理工具
    （`agent/promptcatalog.go:27`）；它按精确 host 删除全局资产库，传根域还会连带子域及 service/endpoint，
    且没有 task scope（`server/platform_tools.go:45`）。工具由 `wrTool` 构造，自身 `Permissions` 直接
    allow；`intercept.PersistenceTools` 只列 create/update（`intercept/persistence.go:15`），内置规则也没有
    针对它的 ask，target 提取还显式跳过这些平台工具。因此除非运维另加自定义规则，Auto 在原有聊天请求中
    一次工具调用即可执行不可逆的跨任务删除；被读取的 finding、trace 或远端 MCP 内容若诱发工具调用，
    没有第二道确认拦住它。建议把它单列为 destructor/high-risk platform action：默认从 Auto 绑定移除或
    仅管理员显式启用；每次调用强制 operator 审批（不因 `PermissionModeBypass` 跳过），先返回匹配范围/数量
    的 dry-run，再用确认令牌或二次确认提交，并记录 actor、host、删除计数审计。任何 Agent 绑定都不能
    绕过该确认。
    - **已修复：** `delete_assets_by_host` 已离开 Auto 默认绑定（`platformToolKeys` 移除，
      `defaultAgentsForSeededTool` 返回空列表，旧库由一次性 `seedDestructorToolUnbind` 从 `auto` 摘除；
      工具行仍保留，管理员可在工具页显式绑定，之后再启动不会被再次摘除），Auto 默认 prompt 也改为说明它
      不是默认工具（`reseedAutoPrompt` 升至 v2）。新增代码内置的 destructor 闸门
      （`intercept/destructor.go` 的 `MatchDestructor`，在 `guard/guard.go` 的 `applyIntercept` 中与
      persistence 并列、对 full guard 与 target-only guard 都生效）：只对会真正执行的调用（input 带非空
      `confirm_token`）应答；匹配的启用 deny 规则优先 deny，否则一律返回 `Action=ask`、
      `NonDelegable=true`、`Obligations=["destructor"]`、`Repeatable=false`、`TimeoutEnabled=false`、
      `RiskLevel=high` 的决策——allow 规则、Agent 绑定、`PermissionModeBypass`、重复批准缓存和超时
      自动放行都无法跳过，规则存储不可读时 fail-closed 为 deny。工具改为两步（`server/platform_tools.go`）：
      仅传 `host` 是只读 dry-run，`db.AssetStore.PreviewDeleteByHost` 按与删除完全相同的谓词返回
      `matched`/`by_type`/`hosts`（最多 50 个 host 标签，超出标 `hosts_truncated`）和匹配集合摘要，并签发
      绑定 host+摘要+调用方（agent/task/conversation）的 10 分钟一次性 `confirm_token`（
      `server/destruct_confirm.go`，内存保存、单次消费、表满淘汰最先过期者）；带 token 的 confirm 调用在
      闸门批准后校验 token 与当前匹配摘要，摘要变化（dry-run 后新增/减少了匹配资产）即拒绝并要求重新
      dry-run；删除与审计在同一事务提交（`db.AssetStore.DeleteByHostAudited` 写 `audit_events`：
      `actor_type=agent`、`actor_id=<agent key>`、`task_id`、`action=asset.delete_by_host`、
      `target=assets:host:<host>`、`after={host,deleted,deleted_by_type,conversation_id}`），审计写失败则
      删除回滚。未确认、token 无效/过期/复用/不匹配、范围变化时全局资产零变化。测试：
      `intercept/destructor_test.go`（含 deny 优先与 allow 不可降级）、`intercept/store_error_test.go`
      （`MatchDestructor` fail-closed）、`guard/destructor_gate_test.go`（full 与 target-only guard 下
      allow 规则仍弹审批、批准放行/拒绝拦截、dry-run 不触发审批）、`server/delete_assets_by_host_test.go`
      （伪造 token、dry-run、跨 host token、confirm 删除与审计、token 复用、范围变化拒绝）、
      `server/destructor_unbind_test.go`（默认不绑定、旧库一次性摘除、手动重绑保留）。
18. **【已修复】Auto 能创建 Skill/MCP，却不能完成 Agent 授权，平台“管理”能力是半闭合的。**
    `platformTools()` 只有 `create_skill` / `update_skill_file` 与 `create_mcp` / `update_mcp`
    （`server/platform_tools.go:19`），没有 Skill/MCP 的 visibility/bind 工具；`create_skill` 只写目录，
    `create_mcp` 保存 server 后甚至明确提示“its tools must be authorized per agent visibility after
    creation”（`:364`）。实际授权只能走管理 API/UI 的 `SetAgentSkillVisibility` /
    `SetAgentVisibilityKind`。因此 Auto 创建的新 Skill/MCP 默认对任何 Agent 都不可见，Auto 无法仅凭现有
    tools 把它投入运行；这与可一次传入 `agents` 的 `create_custom_tool` 也不一致。若人工授权是有意的审批
    边界，创建结果必须明确返回“created, not assigned”，文档和 Agent prompt 也不应暗示创建即安装完成；
    若希望 Auto 完成闭环，应提供受持久化审批保护的显式绑定工具，并校验 Agent/工具存在且遵循 §5.4 的
    最小授权。两种方案都要补“未授权不发生隐式绑定”的测试。
    已采用“明确人工授权边界”方案：`create_skill`/`create_mcp` 成功回执改为
    `created, not assigned: ...`，写明在 operator 于 Agents 编辑页启用前没有任何 Agent 能调用/看到它；
    Auto prompt 同步要求不得把创建成功说成已安装或可用，旧库由
    `reseedAutoPrompt` 的 `auto_prompt_orchestrator_v3` 一次性更新。授权仍只走现有管理 API/UI，创建路径不写
    `agent_visibility`，因此不存在隐式绑定。`server/platform_tools_test.go` 与
    `server/platform_partial_update_test.go` 断言两类回执均包含 “created, not assigned”。
19. **【已修复】Skill 的附属文件（脚本、references、wordlist）没有进入沙箱执行面。**
    `Skill` meta-tool 只把 SKILL.md 正文注入上下文，并把面板进程上的技能目录作为 `Base directory` 告诉
    模型（Norma `skill/skill.go` 的 `Tool()` 与 `llm/SkillInvocationMessage`）；正文里的
    `scripts/...`、`references/...`、`wordlists/...` 都是相对这个目录写的。该目录在面板容器里
    （`server/assembly.go:61` 从 `skillDir` 加载，Dockerfile 将其放在 `/app/skills`），但
    `SUNCROW_SANDBOX=required` 下 Bash 运行在独立的 worker 容器：`sandbox/docker.go:1300` 只把任务目录
    挂到 `/workspace`，`Dockerfile.worker` 也没有复制 `skills/`；`Read/Grep/Glob` 等文件工具同样被限制在
    运行目录（`agent/filetools.go:25`）。结果是 worker 既不能在 Bash 里 `cat/执行` `Base directory` 下的
    文件，也不能用文件工具读取它；只有关闭 sandbox 的本地模式才可能读到。
    这在当前仓库已是普遍路径而非个例：51 个 Skill 中 42 个带附属文件并在 SKILL.md 中引用；最近新增的
    `cloud-serverless-review` 给出 `python skills/cloud-serverless-review/scripts/check_serverless_config.py`
    的示例命令，`database-security-review`、`dns-security-review` 与 `graphql-security-review` 也分别附带了
    `scripts/check_database_posture.py`、`scripts/check_dns_posture.py`、`scripts/check_graphql_posture.py`
    与两份 references；`grpc-security-review`、`message-broker-review`、`browser-extension-review` 与
    `electron-security-review` 同样各带一个 `scripts/check_*_posture.py`（或 `check_extension_manifest.py`）
    检查脚本与两份 references；
    `api-recon` 的 SKILL.md 多处要求阅读 `reference.md`，而 worker 和 planner 的 prompt 还写死
    `/app/skills/api-recon/wordlists/api.txt`（`agent/worker.go:325`、`agent/planner.go:517`）。在默认部署下，
    这些步骤要么失败，要么诱导模型把脚本内容凭空重写，与 Skill 想要提供的离线验证能力相违背。
    建议：加载 Skill 时由服务端把该 Skill 的附属文件按只读方式暴露给运行目录（例如挂载只读
    `.skills/<name>/` 或复制到运行目录的保留路径），并把 `Base directory` / `${SKILL_DIR}` 改写为该
    沙箱内真实路径；或者提供一个受权限约束的 `skill_file` 读取工具。验收需覆盖 required 模式下
    worker、retester 调用带脚本的 Skill 能真实读取并执行脚本，且不能借此读取其它 Skill 以外的主机文件；
    同时修正 prompt 中不存在的 `/app/skills/...` 绝对路径。
    已落地：`server/assembly.go` 在运行时装配已授权 Skill 后调用 `stageSkillAttachments`
    （`server/skill_stage.go`），按 `RunInfo.TaskID`/`IntentID` 定位本轮 `main`/`i<intent>` 工作目录，把
    `SKILL.md` 与 `scripts/`、`references/`、`wordlists/` 快照到 `.skills/<name>/`；本地任务写任务目录，
    远端任务经 `SandboxRunInfo.Files`/TaskFS 写入。快照文件为只读、拒绝符号链接和非普通文件，并有文件数/
    单文件/总大小上限；每次运行重建快照，避免面板技能目录被任务改写。Skill 的 `Dir` 与 `${SKILL_DIR}`
    统一改成相对运行目录的 `.skills/<name>`，Bash 与受限文件工具使用同一相对路径；有沙箱上下文但快照失败
    时该 Agent 本轮不暴露 Skill（fail-closed）。`agent/worker.go`、`agent/planner.go` 的
    `/app/skills/...` 绝对路径已改为引用所调用 Skill 的 `wordlists/api.txt`。
    测试：`server/skill_stage_test.go` 覆盖 worker 运行目录、retester 目录、远端 TaskFS 写入与符号链接逃逸拒绝。
20. **`mcp_status` 把全局 MCP 配置与原始连接错误暴露给低信任执行 Agent。**
    `toolMCPStatus` 直接遍历 `ListMCP()` 返回的**全部** server，输出名称、transport、enabled、
    `len(m.Tools)`、上次尝试时间与 `LastConnectErr` 原文（`server/platform_tools.go:271`–`:298`），
     不带任何 Agent 可见性过滤。该工具默认绑定给 `auto`、`worker`、`pentest`（`server/orchestration.go:694`
     的注释明确说“给执行器也看”，见 `:691`–`:693`）。`server/assembly.go:123` 把
    `"connect: "+err.Error()` 原样写入 health，而 connector 的错误可能来自 `net/http` 的 `url.Error`、
    HTTP 状态行或远端响应片段（`mcphttp/client.go:230` 会拼接 `readSnippet(resp.Body)`），其中可能包含
    内部主机名、带 query token 的 endpoint 或第三方返回的任意文本。worker 是最低信任、直接处理目标内容
    的角色，却能据此枚举所有 MCP、看到自己无权使用的 server 的健康状态与错误内容；这些错误文本也没有
    MCP 工具描述上的“输出是不可信数据”提示。
    建议：`mcp_status` 只返回调用 Agent 可见（直接可见或由可见 Skill 门控）的 server，或只绑定给 `auto`；
    错误文本统一脱敏（去掉 URL userinfo/query、截断并标注为不可信数据），不要把原始 `err.Error()` 直接
    返回给模型；同时补一条“worker 看不到未授权 MCP 名称/错误”的测试。
    - 【已修复】`server/platform_tools.go` 的 `toolMCPStatus` 读取 `agent.RunInfoFrom(ctx).AgentKey`：
      `auto` 保留平台级全量管理视图；其它 Agent 只列出 `mcpServersVisibleTo` 计算出的 server（直接可见
      `agent_visibility kind=mcp` 加上其可见 Skill 的 `mcps:` 声明，与 `wireAgentAugment` 的连接授权同一
      判据，含共享 browser 等）；没有 agent 运行上下文时一律返回空列表。输出不再回显原始错误：
      `sanitizeMCPConnectError` 去掉 URL 的 userinfo/query/fragment（`token` 等查询参数不再出现）、
      把 `token/api_key/secret/password/sig/auth/...=value` 形态的键值对替换为 `[redacted]`、压平控制
      字符并截断到 240 字符；该行标注为 “untrusted remote error text”，工具描述也说明错误文本是不可信
      第三方数据。测试：`server/mcp_status_visibility_test.go`（worker 只看直接可见 server、隐藏 server 的
      名称/错误不出现、URL/键值凭据不外泄、`auto` 保留全量且同样脱敏、无 Agent 上下文为空）。
    - 【已修复】`SanitizeMCPConnectError` 下沉到 `db/mcp_error.go`，`UpdateMCPHealth` 在落库前统一脱敏与
      截断（URL userinfo/query/fragment、`token=` 等键值凭据替换为 `[redacted]`、控制字符压平、240 rune 上限），
      管理页读取到的 `last_connect_err` 不再含原始凭据或超长第三方文本；`server/platform_tools.go` 的
      `sanitizeMCPConnectError` 改为复用同一实现（老库遗留行读取时仍会被再净化）。测试：
      `db/mcp_error_test.go`、`server/mcp_health_redaction_test.go`（§7-20）。
21. **【已修复】`ToolResolve` 在工具目录读取失败时 fail-open。**
    `server/assembly.go:318` 的 `SetToolResolve` 在 `pg.ListTools()` 出错时只记录日志，然后
    “passing through with code defaults”：`tools == nil` 才返回空列表，非空列表原样返回（`:322`–`:328`）。
    但调用方在 `AugmentTools` 里已经把 `hostTools()` 的全部工具（orchestration、platform、access、
    finding-retest 与自定义工具）拼进 `out`（`server/orchestration.go:49`–`:81`），再交给
    `ToolResolve` 过滤（`agent/assembly.go` 的 `AugmentTools`）。一旦 `ListTools` 这一次查询失败（例如
    连接池抖动、查询超时或 schema 异常），同一轮中的所有 `!row.Enabled` / `!contains(row.Agents, agentKey)`
    过滤都会被跳过：worker、`pentest`、`reporter` 或自建 chat Agent 会拿到本应被禁用的
    `delete_assets_by_host`、`create_mcp`/`update_mcp`、`spawn_task`、access 工具及其它已解绑工具。
    现有 `server/tools_resolve_failure_test.go` 只断言了 `auto` 的 nil base 不落入 Norma 默认工具，没有
    覆盖非空 base 的 fail-open；同一 DB 故障下 `GetAgentByKey` 失败会让 `ToolAugment` 提前返回空 extra，
    但查询级/瞬时失败仍可能走到这条路径，策略不应依赖两次查询恰好在同一故障边界上。
    建议：`ListTools` 失败时返回空列表（非 nil，避免 Norma 回退默认工具），或仅保留不依赖 DB 治理的
    SDK 基础工具白名单并丢弃全部 host/domain 工具；补一条“非空 base + ListTools 失败 → 已禁用/未绑定
    工具不出现”的测试。与 §5.1/§5.9 的“代码固定能力”分开处理：不能关闭的能力可以保留，但不能顺带放行
    可被 DB 禁用的工具。
    - 修复：`ToolResolve` 在 `ListTools` 出错时只记录日志并返回空切片（非 nil，避免 Norma 回退自带默认
      工具），不再把非空 base 原样放行；因此 platform、access、orchestration、finding-retest、自定义工具
      与 domain 补注入在该轮全部不出现。`server/tools_resolve_failure_test.go` 新增非空 base 用例：
      目录读取失败时已禁用/未绑定工具不出现，且 `auto` 的 nil base 仍不落入 Norma 默认工具。
22. **【已修复】coverage 关闭时 `DropCoverageTools` 被 `ToolResolve` 的补注入抵消，prompt 也仍要求调用。**
    worker、planner、mainagent 都先按任务开关构造 per-task ToolSet：`SetCoverageEnabled(coverageOn(...))`
    后取 `DropCoverageTools(...)` 作为 base（`agent/worker.go:636`、`:652`，`agent/planner.go:633`、`:642`，
    `agent/mainagent.go:143`、`:152`），`DropCoverageTools` 会去掉 `record_coverage` 与
    `list_untested_assets`。但随后 `AugmentTools` 仍调用 `ToolResolve`，而后者在 DB 健康时会把所有
    `enabled` 且绑定给该 Agent、又不在传入列表里的 domain 工具从 `domainReg` 补注入
    （`server/assembly.go:354`–`:370`）。`domainReg` 由 server 级 TaskSet 的 `AllDomainTools()` 构建
    （`server/orchestration.go:212`），包含这两个工具且是 taskID=0 / `ExplorationStore=nil` 的实例。
    默认种子中 `record_coverage` 只属于 worker，`list_untested_assets` 只属于 mainagent/planner
    （`BuiltinToolSeeds` 由 `builtinToolsByAgent()` 按角色合并，`agent/toolcatalog.go:67`–`:105`；
    见 `agent/tools_insert.go:999`、`:1071` 与 `agent/tools.go:3209`）。因此 `coverage_enabled=false` 时：
    worker 被 `DropCoverageTools` 移除的 `record_coverage`、planner/mainagent 被移除的
    `list_untested_assets`，都会立即以 server 级 task-less stub 的身份回到最终工具表（若这两个工具行
    被手动绑给更多 Agent，这些 Agent 也会得到相应 stub），模型能看到并调用，但只会得到
    “record_coverage requires a task context”一类错误，而不是工具不存在。这与 `coverageOnlyTools`
    注释所述“filter out so they neither pollute the prompt nor let the model build a disabled denominator”
    相反。与此同时，`workerDefaultTmpl`（`agent/worker.go:325`）在开关关闭时仍要求 worker
    “pass record_coverage”；planner prompt（`agent/planner.go:186`、`:517`）也仍把 `record_coverage`
    写成 worker 必须提供的产物，要求规划器据此验收，开关关闭时同样矛盾。`coverageOn` 在 DB 读取失败时
    也按“开启”处理（`agent/coverage.go:12`），不会改善该问题。
    建议：把“本轮 coverage 关闭”作为运行上下文传给 `ToolResolve`，或在 `AugmentTools` 的补注入阶段跳过
    任务型 ToolSet 已按开关去掉的工具；并让 prompt 中的 `record_coverage`/wordlist 段随开关条件渲染。
    验收：`coverage_enabled=false` 时 worker/planner/mainagent 的最终工具集既没有 `record_coverage` 也没有
    `list_untested_assets`，prompt 不再要求调用；开关开启时两者仍以 per-task 实例出现且可正常写入。
    - 修复：`agent/coverage.go` 新增 `WithCoverageEnabled` / `CoverageEnabledFromContext`；worker、planner、
      mainagent 把本轮的 `coverageOn(...)` 结果随 `WithRunInfo` 一起写入 ctx，`AugmentTools` 在 `ToolResolve`
      之后按该标记再次去掉 `coverageOnlyTools`（`dropCoverageOnlyTools`），因此 server 级 domain 补注入
      不再把两个工具以 task-less stub 身份加回。工具列表顺序与其余工具不变。
    - prompt：`coverage_enabled=false` 时 worker 的 `staticPart` 追加 `coverageOffWorkerNote`、planner 的
      `sysBody` 追加 `coverageOffPlannerNote`，明确告知两个工具不可用、忽略正文中“必须 pass record_coverage”
      的旧指引（DB 里已编辑的 prompt 也覆盖得到）；`coverageLedgerBlock` 原本就按 `coverageDisabled`
      返回空。开关开启时 prompt 与工具集保持原样。
    - 测试：`agent/coverage_context_test.go`（ToolResolve 重新注入两个工具时：coverage-off 被移除、
      coverage-on 与未带标记的运行保持原样）；`go test ./agent` 全量通过。
23. **【已修复】没有启用触发器时调度水位停更，后续启用会回放历史事件。**
    `Scheduler.step()` 在 `len(triggers) == 0` 时直接返回（`server/scheduler.go:116`、`:121`），不会调用
    `fireFindings`/`fireGoals`/`fireTaskCreates`/`fireToolCalls`/`fireTaskTimeouts`。但各 fire 函数的设计
    前提恰好相反：注释与实现都声明“即使没有匹配的触发器，也要推进水位，否则以后启用会回放全部历史积压”
    （`server/scheduler.go:163` 附近；`fireToolCalls`、`fireTaskCreates` 同样如此），`fireGoals` /
    `fireTaskTimeouts` 也只有在函数被调用时才会消费事件。结果是：当某一时刻没有任何 enabled trigger
    （例如用户删除了 reporter——其 trigger 随 Agent 一起删除且 seed 只执行一次——或临时禁用了全部
    触发器）时，watermark 停在旧位置；随后新建或重新启用第一个触发器，`NewFindingsSince` /
    `NewToolCallsSince` / `NewTasksSince` / `MetGoals` / `TimedOutTasks` 会把空窗期内积累的所有事件一次性
    交给 `StartTriggeredRun`。`on_finding`/`on_tool_call` 等触发器会为每个历史 finding 或每个历史
    tool_result 入队（merge/parallel 策略只能合并排队，不能阻止扫描到它们），可能瞬间创建大量 LLM
    会话与费用；这也正是代码注释声称要避免的“replay the entire historical backlog at once”。`init()`
    只在首次启动且 state 为空时设置初始水位，无法修复已经存在的旧水位。
    建议：`step()` 不要在 `len(triggers)==0` 时提前返回——让各 fire 函数以空切片照常运行以推进水位
    （或显式把水位推进到当前最大事件 id / 当前 findings、goals、tool calls、tasks 与 timeouts 集合），
    并补测试：零触发器期间产生事件 → 之后新建触发器，历史事件不入队，只有启用后的新事件触发。
    - 修复：`Scheduler.step()` 去掉 `len(triggers)==0` 的提前返回，`fireIntervals` 与各 `fire*` 在空触发器
      列表下照常运行并推进 finding / goal / tool-call / task-create / timeout 水位（各 `fire*` 本就以
      “无匹配触发器也推进水位”为前提实现）。
    - 测试：`server/scheduler_watermark_test.go` 覆盖“零触发器期间产生事件 → 之后新建/启用触发器，
      历史事件不入队，只有启用后的新事件触发”。
24. **【已修复】`spawn_task` 在会话运行里丢失发起人，Auto 聊天创建的任务后续 access 动作全部被拒绝。**
    `toolSpawnTask` 的 `callerTaskID` 只取 `intercept.TargetScope.TaskID` 或 `agent.RunInfo.TaskID`
    （`server/orchestration.go:441`–`:444`），只有 `callerTaskID > 0` 时才从调用方任务回填
    `CreatedByUserID`（`:418`–`:422`、`:438`）。但普通会话和触发会话都是 chat 运行：
    `TargetScope` 只带 `ConversationID`（`server/conversations.go:718`），`RunInfo` 只写 `SessionID`
  （`agent/chat.go:264`），因此 Auto（或任何绑定 `spawn_task` 的对话 Agent）在聊天里创建任务时
    `callerTaskID=0`、`created_by_user_id=NULL`。触发型运行虽然通过 `WithSourceTasks` 带了来源任务
    （`server/conversations.go:623`），`toolSpawnTask` 也没有读取它。
    后果：任务运行默认绑给 worker 的 `access_exec`、`access_c2_task`、`access_file_*` 等（`server/access_tools.go:49`）
    在执行动作时都会经过 `accessToolAuthorizeAction`，找不到已认证发起人就返回
    “access actions require a task created by an authenticated user”（`server/access_tools.go:205`–`:218`）；
    只有 `access_list`/`access_get` 等只读工具仍可用（`accessToolReadable` 允许 legacy/无发起人读取）。
    也就是说，用户在聊天里让 Auto 直接拉起的任务，worker 的 C2/WebShell/文件写入动作会被全部拒绝；
    同时任务缺少发起人，管理员事后禁用该用户也无法通过发起人状态回收 access 权限。
    用户发消息时，outbox 已经拿到消息的 `ActorID`（`server/mention_outbox.go:271` 用它计算 ingest 公司范围），
    只是没有把这一身份放进运行上下文。
    建议：把“本回合的已认证发起人”做成 server-owned 运行属性（例如新增 `RunInfo` 字段或独立 context value，
    由 `mention_outbox` 从 outbox job 的服务端字段写入，绝不接受模型参数或对话内容指定）；`spawn_task`
    在任务运行中继续沿用调用方任务的发起人，在会话运行中记录该 actor。无 actor 的系统/触发运行保持
    `NULL` 并 fail-closed。**不要顺带在会话里继承 company 的 operator 授权**：`CompanyScopeByAgent=true`
    且 `callerID=0` 时刻意不自动批准任何公司（`db/tasks.go:209`–`:224` 的 #841 语义），本次只修发起人归属。
    验收：人工聊天经 Auto 创建的任务 `created_by_user_id` 等于该消息发送者；对应 worker 在用户仍有权限时
    可执行 access 动作，用户被禁用后被拒绝；无 actor 的触发/系统运行仍保持 `NULL`；模型不能通过
    `source_task_ids`、`company_ids` 或任何工具参数扩大授权。
    - 修复：`agent/runinfo.go` 新增 `WithRunActor(ctx, actorID)` / `RunActorFrom(ctx)`，只接受服务端写入
      的已认证用户 id（≤0 不写入，读不到即 0 = fail-closed）。`server/mention_outbox.go` 的
      `dispatchAgentMessage` 改为经 `agentChatRunContext(convID, busyKey, data.ActorID)` 构建运行 ctx，
      把 outbox job 的服务端字段 `ActorID` 挂到运行上（同时保留原有 ingest 公司范围计算）；
      `runConversationSync`（触发）与 `runConversation`（retest）不写 actor，仍为 `NULL`。
      `server/orchestration.go` 的 `toolSpawnTask` 在没有调用方任务（`callerTaskID<=0`）时取
      `agent.RunActorFrom(ctx)` 写入 `CreatedByUserID`；任务运行仍优先沿用调用方任务的发起人，
      模型参数没有任何字段能写该值，`CompanyScopeCallerID` 仍为 0（不继承 operator 授权）。
    - 测试：`server/spawn_task_actor_test.go`：`TestSpawnTaskInitiatorFromRunActor`（chat actor 记录、
      无 actor 为 NULL、模型传入 `created_by_user_id`/`actor_id`/`source_task_ids`/`company_ids` 不生效、
      任务运行继承调用方发起人）；`TestChatTurnSpawnTaskRecordsActor`（`agentChatRunContext` 携带 actor，
      经真实 Chat harness / 工具绑定调用 `spawn_task` 后子任务 `created_by_user_id` 等于发送者）。
25. **FindingCase 的 Agent 读、列、建议使用了三套不一致的任务范围：建议工具没有任务边界，triage 列表
    又漏掉来源任务已有的 case。**
    - **读侧范围**：`get_finding_case` 与 `review_finding_case` 分别经 `GetFindingCase` /
      `RecordFindingCaseReview` 走 `requireFindingCaseForTask` → `findingCaseVisibleToTask`
      （`db/finding_cases.go:275`–`:302`）。该谓词允许 `task_mode='triage'` 的任务额外看到成员属于
      直接来源任务（`task_relations.source_task_id`）的 case（`:280`–`:289`）。
    - **列表范围**：`list_finding_cases` 调 `ListFindingCases → ListGlobalFindingCasesForTask`
      （`agent/finding_case_tools.go:46`、`db/finding_case_global.go:890`–`:894`），SQL 只有
      `c.task_id=$1 OR 成员 finding.task_id=$1`，没有 triage 的来源任务分支。结果：triage 任务通过
      `get_finding_case` 能按 ID 读到的“来源任务已有 case”，不会出现在 `list_finding_cases` 里，
      Agent 看不到已有归组，容易重复提交 merge suggestion。
    - **写入范围**：`suggest_finding_case_merge` / `suggest_finding_case_detach` 直接调用
      `CreateFindingCaseSuggestion`（`agent/finding_case_tools.go:158`、`:196`；
      `db/finding_case_suggestions.go:115`）。该函数签名没有 `taskID`，体内只用
      `loadCaseFindingBasicsTx` 做全局存在性检查（`db/finding_case_global.go:985`–`:1017`），
      不校验 `finding_id` / `other_finding_ids` 是否属于当前任务（triage 模式为“本任务 + 直接来源任务”），
      也不校验 `target_case_id` 的可见性；而任务内的 `CreateFindingCase` 经
      `CreateLegacyFindingCase → createGlobalFindingCaseInternal` 落到 `loadCaseFindingRowsTx`
      （`db/finding_case_global_ops.go:20`、`db/finding_case_global.go:1044`、`db/finding_cases.go:163`–`:216`），
      `MergeIntoFindingCase` 用内联 SQL 做同一范围校验（`db/finding_cases.go:348`–`:362`，并有测试
      `TestFindingCaseTriageScopeUsesOwnAndDirectSourceFindings`），triage prompt 也写明
      “findings may come from this task or its directly related source tasks”（`agent/triage_runner.go:35`）。
    - **影响**：任何绑定 FC5 的 Agent（planner、mainagent、triage）都能提交指向任意任务 finding 或 case 的
      pending suggestion，越出本任务可见范围；`loadCaseFindingBasicsTx` 对不存在的 ID 会原样回显
      `finding ids ... not found`，还可被用来探测其它任务的 finding ID。suggestion 仍须人工确认、
      不会直接改 case，但这是 Agent 的跨任务写入与探测面，不应只靠 prompt 约束。
    - **建议**：抽出一个统一的“任务可见 finding/case”谓词（本任务；仅 triage 任务额外包含直接来源任务），
      让 `list_finding_cases`、`get_finding_case`、`review_finding_case`、`suggest_finding_case_*` 全部复用。
      `CreateFindingCaseSuggestion` 增加 server-owned 的 `callerTaskID` 参数（由 ToolSet 传入，不是模型参数），
      逐项校验 `finding_id`、`other_finding_ids`、`target_case_id` 均在调用者范围内，越界统一返回不区分
      “不存在/无权”的 not found；`ListGlobalFindingCasesForTask` 补上 `task_mode='triage'` 的来源任务分支。
      验收：triage 能列出并评审来源任务已有的 case，能对来源任务 findings 提建议；对邻近任务的
      finding/case 提建议或 review 必须拒绝且 `finding_case_suggestions` 无新增行；非 triage 任务只能操作
      本任务；operator 的全局人工合并/确认入口保持原有能力，不被误收窄。
    - **【已修复】**
      - `db/finding_cases.go` 抽出 `findingCaseVisibleToTask(q, caseID, taskID)`（`*DB`/`*sql.Tx` 共用）
        与 `findingsOutsideTaskScope(q, taskID, ids)`：任务自身 finding，以及仅 triage 任务额外包含的
        直接来源任务（`task_relations.source_task_id`）finding；`MergeIntoFindingCase` 也改用同一谓词。
      - `db/finding_case_global.go` 的 `ListGlobalFindingCasesForTask` 补上 triage 来源任务分支，与
        `findingCaseVisibleToTask` 的判据一致（`list_finding_cases` 与 legacy `GET /tasks/{id}/finding-cases`
        都随之生效）。
      - `db/finding_case_suggestions.go` 的 `CreateFindingCaseSuggestion` 末尾新增 server-owned
        `callerTaskID int64`：>0 时先用 `findingsOutsideTaskScope` 校验 `finding_id` + `other_finding_ids`
        （全部在范围内才继续），并校验 `target_case_id` 对调用任务可见；越界 finding 返回与不存在 ID
        完全一致的 `finding ids ... not found`（共用 `findingIDsNotFoundError`），越界 case 返回
        `ErrFindingCaseNotFound`。`0` 保留给系统/operator 路径：规则建议扫描（`finding_case_rule_suggestions.go`、
        `finding_case_rule_composite.go`）、归档恢复直接 SQL 与人工 `DecideFindingCaseSuggestion` 均不受影响。
      - `agent/finding_case_tools.go` 的 `suggest_finding_case_merge` / `suggest_finding_case_detach`
        传入 `t.taskID`（ToolSet 的服务端任务上下文，不是模型参数）。
      - 测试：`db/finding_case_task_scope_test.go` 的 `TestFindingCaseTriageListsAndReviewsSourceTaskCases`、
        `TestFindingCaseSuggestionCallerTaskScopeForTriage`、`TestFindingCaseSuggestionCallerTaskScopeForGoalTask`
        （覆盖 triage 列出/评审来源任务 case、对来源任务 finding 与来源任务 case 提建议成功、邻近任务
        finding/case 被拒且无新增行、越界与不存在报错文案不可区分、非 triage 仅本任务、`callerTaskID=0`
        的跨任务系统建议仍可用）。
26. **任务角色通过 DB 额外绑定“本角色基础集之外”的域工具时，`ToolResolve` 注入的是启动期 task-less
    全局实例，不是当前任务的 ToolSet 实例：要么必失败，要么脱离任务范围。**
    - 装配路径：planner/worker/mainagent 先由各自的 per-task ToolSet 构造 base；随后 `ToolResolve`
      把 `tools` 表中 `enabled` 且绑定给该 Agent、但不在 base 名单里的域工具从 `domainReg` 补注入
      （`server/assembly.go:356`–`:373`，取值在 `:368`，追加在 `:372`）。`domainReg` 是启动时
      `s.buildDomainReg()` 的结果：底层 `agent.NewToolSet(nil, "")` + `SetAssetStore(as, as.Companies())`，
      没有 ExplorationStore、`taskID=0`（`server/assembly.go:426`–`:436`）；`server/orchestration.go:212`–`:225`
      又把 `set_goals` / `set_constraints` 覆盖成按参数 `task_id` 委托的 `delegateToTask` 包装。该补注入
      注释只面向“base 里没有域工具的 Auto/自定义 chat”，没有区分任务运行中的额外绑定。
    - 具体后果（都是当前代码路径，不是推测）：
      - 给 worker 额外绑定 `add_task_scope`（WorkerTools 明确不含它，见 `agent/tools_insert.go:990`–`:1015`
        与 `:1001` 注释；而 `BuiltinToolSeeds` 会把 `add_task_scope` 作为可勾选行放进 `tools` 表）：
        注入的是 taskID=0 实例，调用必报 “add_task_scope requires a task context (no current task)”
        （`agent/tools_insert.go:658`），尽管 worker 正在任务中。
      - 给 worker 额外绑定 `set_goals` / `set_constraints`：注入的是带 `task_id` 参数、可写任意任务的
        `delegateToTask` 包装（`server/orchestration.go:181`–`:206`、`:219`–`:225`），而不是当前任务的
        per-task 实例；写目标完全由模型参数决定。
      - 给 worker 额外绑定 `add_company_scope`：注入的 task-less 实例 `cs` 非空（`SetAssetStore` 同时设置
        AssetStore 与 CompanyStore），handler 不检查 `taskID` 也不读
        `ingestAllowedCompaniesFromContext`，会直接全局创建/扩展公司 scope（`agent/tools_insert.go:572`–`:625`）。
      - `list_assets`、`get_asset_context` 等 AssetStore 工具同理：补注入的是 taskID=0 的全局视图，不带
        当前任务的 scope 过滤。
    - 影响：运营/Agent 配置在工具页多勾一个域工具，实际得到的不是“在本任务内使用这个工具”，而是
      “必失败的 task-less 副本”或“全局/任意 task_id 副本”；部分绑定还把本应限定在当前任务的写入
      扩大为全局入口，与 §5.13（`task_id` 信任参数）、§5.25（FC5 建议无任务范围，已修复）同类。
    - 建议：`ToolResolve` 的 domain 补注入应区分运行类型——无任务上下文（Auto、手工 chat）继续使用
      server 级实例；有 `RunInfo.TaskID` 的任务运行应从该 run 的 per-task ToolSet 构建被绑定工具，
      或直接在 per-task base 构建阶段按最终绑定名单统一生成；无法在任务上下文构造的域工具应拒绝
      注入并给出可读原因，而不是返回必然报错的 inst。`set_goals`/`set_constraints` 的 `task_id` 委托包装
      只应作为 Auto 的显式全局编排能力，不应作为普通域工具补注入给任务角色。验收：给 worker 绑定
      `add_task_scope` 时，要么工具不出现/明确不可用，要么调用作用于当前 taskID；绑定 `set_goals`
      时只改当前任务、不接受任意 `task_id`；`list_assets` 等读工具保留当前任务的 scope；
      planner/mainagent/worker 的“额外绑定”各有解析后工具语义测试；chat/auto 的既有 task-less 行为不回归。
    - **【已修复】**
      - `agent/runinfo.go` 新增 server-owned 的 `WithRunToolSet(ctx, *ToolSet)` / `RunToolSetFrom(ctx)`；
        `agent/planner.go`、`agent/mainagent.go`、`agent/worker.go` 在 `WithRunInfo(...)` 之后把本次运行的
        per-task `ToolSet`（已设置 taskID、ExplorationStore/AssetStore、finding recorder、traffic checker、
        coverage 开关、taskMode、ownerNode 等）挂到 ctx 上再调用 `AugmentTools`。
      - `server/assembly.go` 的 `ToolResolve` 补注入循环改为：`RunInfo.TaskID > 0` 的任务运行从
        `agent.RunToolSetFrom(ctx).AllDomainTools()` 取被绑定但不在 base 的域工具——得到的是当前任务的
        原生实例（`add_task_scope` 作用于当前 taskID，`set_goals`/`set_constraints` 为原生 handler，
        忽略 `task_id` 参数、只写当前任务，`list_assets` 保持当前任务 scope）；`domainReg` 只服务于
        `TaskID == 0` 的运行（Auto、手工 chat、自建 Agent），`set_goals`/`set_constraints` 的
        `task_id` 委托包装不再进入任务运行。任务运行若没有 per-task ToolSet 则跳过注入并记日志
        （fail-closed），不回退到 task-less 全局实例。
      - 测试：`server/tool_resolve_task_scope_test.go` 的 `TestToolResolveTaskRunUsesPerTaskToolSet`
        （任务运行绑定 `add_task_scope` 写到当前任务、`set_goals` 带外任务 `task_id` 仍只写当前任务、
        `list_assets` 非 task-less 实例；task-less 运行仍走 registry 哨兵；缺 ToolSet 的任务运行不回退）。
27. **【已修复】`add_company_scope` 是全局公司 scope 写入，却默认绑定给任务级 planner/mainagent。**
    - 现状：`PlannerTools()` 与 `MainAgentTools()` 都包含 `add_company_scope`
      （`agent/tools.go:3203`、`agent/tools_insert.go:1061`），两者在任务运行中构造 ToolSet 时都注入了
      `CompanyStore`（`agent/planner.go:629`、`agent/mainagent.go:140`）。handler
      （`agent/tools_insert.go:572`–`:625`）只调用 `UpsertCompany` + `CompanyStore.AddScope(..., approved=false)`：
      公司不存在会直接创建，规则写入 `company_scope`，需要归因时 `AddScopeInputsChecked` 调用
      `recomputeAttributionTx` 重新计算全局资产归属（`db/companies.go:330`–`:395`）。它没有 taskID/task scope
      校验，仅 `refuseInTriage`。
    - 设计边界不等于无风险：`approved=false` 保证 agent 写入的规则不会被 operator 的 company approval
      复制进 task `task_scope_egress`，因此不扩大 sandbox egress（`server/company_scope_operator_approval_test.go:142`–`:176`、
      `server/sandbox_company_egress_test.go`）。按最新代码复核，`recomputeAttributionTx` 只使用
      `approved_by_operator=true` 的规则（`db/companies.go`，f57f6b17 起），因此未审批的 agent 规则也
      不会改变 scope 派生资产归因；但调用仍会创建/改名公司并把未审批规则写入全局 `company_scope`，
      影响其它任务与操作员视图；`add_company_scope` 不在 `intercept.PersistenceTools` 中，修复前不触发
      任何审批。
    - 影响：planner/mainagent 在任务中会读取 worker 产出与目标侧证据（其中可能包含不可信内容），一次工具
      调用即可把任意域名/IP/CIDR/关键词写入某个公司（或创建新公司）并触发全局重归因；这不是任务内
      coverage 调整（`add_task_scope` 才是），而是平台级配置写入。Auto 拥有它属于平台管理职责，任务级
      角色默认拥有则超出最小权限。
    - 建议：把 `add_company_scope` 移出 planner/mainagent 默认集，只默认保留给 `auto`（平台管理）；
      planner 的归属线索应通过受 operator 审批的提案/确认流程生效（至少要求公司已存在、记录 reason/actor
      审计、返回影响面 dry-run），并继续保持 `approved=false` 不扩大 egress。`add_task_scope` 继续保留给
      planner/mainagent（覆盖率 scope，不强制）。验收：全新库 planner/mainagent 默认工具集不含
      `add_company_scope`；若显式绑定，调用须有审批/审计且不改变 `task_scope_egress`；Auto 的公司管理能力
      不回归，worker 仍默认不绑。
    - 已修复（默认绑定）：`add_company_scope` 已从 `PlannerTools()`、`MainAgentTools()` 移除，
      `BuiltinToolSeeds()` 对全新库只把 `auto` 写进 `agents`；`AllDomainTools()` 显式保留该工具，保证
      base 为空的 `auto` 仍能由 `ToolResolve` 从域注册表注入，绑定被用户取消时也会随之消失。
      `server/orchestration.go` 新增一次性迁移 `seedCompanyScopeUnbindV2`（flag `company_scope_rebind_v2`），
      对旧库把 `planner`/`mainagent` 从该工具绑定中摘除，之后用户手动重新绑定不再被覆盖；`worker` 保持
      不绑，`auto` 仍由 `seedAutoDefaultBindings` 绑定。`add_task_scope` 仍在 planner/mainagent 默认集中。
      测试：`agent/toolcatalog_test.go` 的 `TestAddCompanyScopeDefaultBinding`（三角色默认集不含、注册表保留、
      seed 只绑 `auto`）。
    - 已修复（显式重新绑定）：
      - `agent/tools_insert.go`：非 `auto` 调用方改为两步。省略 `confirm_token` 时只调用
        `db.CompanyStore.PreviewScopeWrite` 做只读 dry-run（公司是否存在/将创建、名称与 logo 是否变化、
        将新增/跳过/无效规则数与校验错误、现有规则数、公司当前资产数、`egress_impact=none`），返回 10 分钟
        有效、单次使用且绑定调用方 actor 与预览摘要的 `confirm_token`；带 token 的确认调用先重算预览，
        摘要漂移或 token 无效则拒绝，通过后由 `db.CompanyStore.ApplyAgentScopeProposal` 在同一事务里
        完成公司 upsert、`approved=false` 规则写入、`audit_events` 审计（`action=company.scope.agent_write`，
        含 actor、task、conversation、reason、新增/跳过/无效计数与 `task_scope_egress_touched=false`），
        审计写入失败则整体回滚。
      - `intercept/company_scope_gate.go` + `guard/guard.go`：带 `confirm_token` 的 `add_company_scope`
        调用由代码内置、不可委派的 operator 审批门控（`NonDelegable`、`Obligations=["company_scope"]`、
        `risk=high`；allow 规则、重复批准、超时自动放行与 target-only guard 都不能跳过，仅更严格的
        deny 规则可提前拦截）。`auto` 不传 token，仍一步直接管理公司，能力不回归。规则始终为
        `approved_by_operator=false`，不写入 `task_scope_egress`。
      - 测试：`intercept/company_scope_gate_test.go`、`guard/company_scope_gate_test.go`、
        `db/company_scope_agent_test.go`（dry-run 只读与计数、未审批入库、审计行、审计失败整体回滚、
        无 `task_scope_egress` 行）、`server/company_scope_operator_approval_test.go`（planner dry-run
        不建公司、伪造 token 被拒、`auto` 直接生效、agent 规则不被 operator 再次批准提升进 egress）。
28. **【已修复】Suggestion 去重身份与规则自动接受边界。**
    - 原问题：去重只按 `action + finding_id + input_digest + target_case_id`，摘要不含 `source`、
      `relation_kind`、`proposed_group_kind`、`proposed_severity`；规则自动接受也没有再校验 `sg.Source`，可能
      把同 IDs 的 pending AI 行以 `rule-auto` 接受，或让 different proposal 互相吞掉。
    - 修复：`suggestionInputDigestTx` 现在把 `source`、`relation_kind`、`proposed_group_kind`、
      `proposed_severity` 一并哈希（`db/finding_case_suggestions.go:38`）；基础规则自动接受前硬校验
      `sg.State==pending && sg.Source=="rule" && sg.RelationKind==same_root_cause &&
      sg.ProposedGroupKind==same_root_cause`（`db/finding_case_rule_suggestions.go`）。
    - 保留语义：同一来源、同一完整提案的 pending/rejected/expired 仍去重、不反复重提；AI 与 rule、
      same-root 与 composite、不同 proposed severity 各自独立成行（`db/finding_case_archive.go` 的恢复建议
      也按新字段计算摘要）。
    - 测试：新增 `db/finding_case_suggestion_identity_test.go`，覆盖 pending AI 在开启自动接受时保持 pending、
      rejected AI 不压住规则建议、source/relation/severity 身份分离。候选公平游标已落地（§5.29 已修复）。
29. **【已修复 §5.29】规则候选选择没有游标，且每组在检查成员关系前截断为前 6 条，会造成头部候选与尾部 finding
   长期饥饿。**
    - 现状：SQL 按 `MAX(f.created_at) DESC` 取最多 `limit`（worker 固定 50）组
      （`db/finding_case_rule_suggestions.go:60`–`:70`），没有游标或“上一轮处理位置”。取回后先执行
      `if len(ids) > 6 { ids = ids[:6] }`，再查询这 6 条是否已归组
      （`:109`–`:126`）。已 accepted/rejected/pending 的候选仍满足 `HAVING COUNT(DISTINCT f.id) >= 2`，
      下一轮仍会排在最近 50 组里；较老的第 51 组以后永远轮不到。
    - 影响一：同一 asset ref/vulnclass 有 7 条以上 finding 时，前 6 条全部归组后本轮直接 continue，第 7 条
      及其后的 finding 从未进入成员检查，也不会因前 6 条已归组而前移。影响二：只要最近 50 组仍是同一批
      pending/rejected/accepted 组，后台每 5 分钟都会重复扫描它们，较老候选没有进展；这不是“处理慢”，而是
      没有公平推进机制。
    - 建议：用稳定 keyset cursor（至少包含排序时间和 asset_ref/vulnclass 的 tie-breaker）跨轮推进；组内
      按已归组状态分页或按批处理全部独立成员，不能先截断前 6 条后忽略尾部。可保留单轮上限，但必须有持久
      游标或轮转公平性，并在结果中返回扫描到/跳过的位置。验收：构造 60 组且最近 50 组都已 accepted/rejected，
      连续运行有限次后最老组仍能被处理；同一组 8 条 finding 在前 6 条已归组后，第 7/8 条仍会产生或完成
      规则处理；重复运行不重复消费同一游标位置，不产生重复 suggestion。
    - composite 规则还有同类窗口问题：`runFindingCaseCompositeRulePass` 也按最近创建时间取前 `limit` 个
      asset ref，没有游标（`db/finding_case_rule_composite.go:90`–`:108`）。已产生/拒绝/人工接受的头部 asset
      ref 会持续占位，更老的 composite 候选同样会饥饿；公平性方案必须覆盖两条规则扫描路径，而不是只修
      基础 same-asset/vulnclass 查询。
    - **已修复：** 两条扫描各有一个持久游标（settings `finding_case_rule_scan_cursor_v1` /
      `finding_case_composite_rule_scan_cursor_v1`），按 `(MAX(f.created_at), asset_ref_id [, lower(vulnclass)])`
      DESC 做严格 keyset 推进；游标到达末尾后回绕到最新候选。一次 pass 仍最多处理 `limit` 组，但窗口会
      跨轮轮转，head group 即使全是 pending/rejected 也不会永久挡住更老候选。基础规则对组内**全部**成员
      查 `finding_case_members`，把全部 standalone 成员作为一批提议（已有唯一 case 时连同该 case 的 anchor
      合并进去）；只有“全部已归组”或“跨多个 case”才跳过。两次 pass 由 session advisory lock
      (`finding_case_rule_scan`) 串行化，避免 worker 与手动 API 重复消费同一游标。结果结构新增
      `skipped`/`cursor_wrapped`/`rule_cursor`/`composite_scanned`/`composite_skipped`/`composite_wrapped`/
      `composite_cursor`，可观测扫描与跳过位置。测试：`db/finding_case_rule_cursor_test.go`
      （`TestFindingCaseRuleTailMembersNotStarved`、`TestFindingCaseRuleCursorRotatesThroughOldestGroups`、
      `TestFindingCaseCompositeRuleCursorRotatesThroughOldestRefs`）。
30. **【已修复】接受 composite suggestion 不再隐式确认 severity。**
    - 原问题：`confirmCompositeSuggestionSeverity` 在提案为空、非法或低于 derived max 时改用 `c.Severity`，
      并仍调用 `ConfirmFindingCaseSeverity`，把 case 固化成 `combined_confirmed`；用户以为只是接受合并。
    - 修复：`proposed_severity` 为空时只合并、不确认（case 留在 `derived_max`）；非空提案要求在创建时不低于
      “参与 finding + 目标 case 既有成员”的 derived max，否则以 `ErrFindingCaseInvalid` 拒绝；接受时再次比较
      合并后的 `c.Severity`，若提案已过期/偏低/非法，则跳过确认并在 `decision_reason` 追加原因
      （`db/finding_case_suggestions.go`）。
    - 保留：显式且合法的高提案（如 medium+medium 的 composite 提案 high）接受后仍会确认
      `combined_confirmed`，并记录 rationale/actor；任何路径都不改成员 finding 的 severity。
    - 测试：新增 `TestCompositeSuggestionSeverityIsNeverSilentlyConfirmed`（空提案不确认、创建时拒绝低提案、
      接受前成员升级导致过期提案不确认）；既有 `TestFindingCaseCompositeRuleSuggestion` 覆盖合法高提案仍确认。
31. **【已修复】UI 文案按自动接受状态区分基础规则、AI 与 composite。**
    - 修复：`issues-view.tsx` 在开关关闭时保留“建议不会自动改变 issue”的说明；开启时改为“仅同资产/同漏洞类
      基础规则建议自动生效；AI 与 composite 建议仍需人工确认”。按钮/tooltip 改为“自动采纳基础规则建议”；
      composite escalation 的 severity badge 显示“接受后将确认问题等级”，其余仍为“建议等级”。
    - 翻译：zh-CN、fr、pt-BR、tr、vi 五个 locale 均已补齐新 key。
    - 已落地（分项统计）：`runFindingCaseCompositeRulePass` 不再把 composite 创建写进基础规则的 `created`，
      基础规则结果（`candidates`/`created`/`auto_accepted`/`expired`）与 composite 结果（`composite_candidates`/
      `composite_created`/`composite_skipped`）各归各；composite 永不自动接受（`created` 与 `auto_accepted` 仅统计
      基础规则）。worker 日志与审计记录均带 composite 分项；Findings 页 “Scan now” 的提示改为
      “新增建议 N 条（基础规则 a、composite b；其中自动接受 c）”，0 条时提示“没有新建议”。测试：
      `db/finding_case_rule_cursor_test.go` 断言 composite pass 不漏进基础规则计数（§7-31）。

## 6. Finding 等级能力

这里的“等级”指 `findings.severity`（`critical | high | medium | low`），不是 `poe_level` 或
`verification_status`。

### 6.1 能力对照

| 操作 | 是否可由 Agent 调用 | 代码事实 |
|---|---|---|
| 创建 finding 时写 severity | 是 | `report_finding` 必填 `severity`，见 `agent/tools.go:2008` |
| 创建后调整 standalone finding 的 severity | **是（已落地）** | `set_finding_severity(finding_id, severity, expected_severity, reason)`：standalone ID、CAS、reason 必填、归属/继承校验、事务内 node 同步与审计；默认绑定 reporter/planner/mainagent，triage 拒绝（§6.3） |
| 写详细报告或验证证据 | 可，但不改 severity | `update_finding_report` 只有 report、evidence_version、poe_level、evidence_quotes，见 `server/orchestration.go:582` |
| 提案/确认 FindingCase 的统一 severity | **仅可提案；不能直接确认/重置** | FC5 没有直接 confirm/reset；`suggest_finding_case_merge` 可对 `composite_escalation` 携带非空 `proposed_severity`，人工接受后仅在提案合法且不低于 derived max 时确认 case severity，空提案不确认（§5.30）。人工独立入口仍是 `POST /api/exploration/finding-cases/{id}/severity/confirm` 或 `/reset`；`PATCH` 不改 case severity，见 `agent/finding_case_tools.go:121`–`:176`、`server/finding_case_api.go:442`、`:469` |
| triage 修改原 severity | 否，设计禁止 | prompt 与工具面均禁止修改原 finding |
| 人工在页面调整 severity | 是 | `PATCH /api/exploration/findings/{id}` 先规范化校验，再调用共享事务 mutation `ChangeFindingSeverity`（node payload 同事务同步 + 审计），见 `server/server.go:3623`（规范化 `:3646`、调用 `:3707`）、`db/finding_severity.go:54` |

结论：该能力已补齐，HTTP 与 Agent 共用同一事务 mutation；成员 finding 的 severity 修改仍不会直接写
`finding_cases.severity`，case 等级由既有触发器 + 重算/确认流程派生。
另一个容易误判的点：对同一 fingerprint 再次调用 `report_finding` 不会改写原 finding 的 severity——它会插入
一条带新 severity 的 duplicate observation（`duplicate_of` 指向 canonical），canonical 的 severity 不变。
见 `db/findings.go:169`、`:275`。
但该 duplicate observation 会触发数据库层的 **FindingCase 自动投影**：`AddFinding` 与 `RecordFindingTx`
在写入 finding 的同一事务内调用 `projectFindingDuplicateCaseTx`（`db/findings.go:127`–`:146`、
`db/finding_traffic.go:488`–`:491`、`db/finding_case_projection.go:211`–`:332`；建组入口在 `:336`），若 canonical 已有
active issue 就把新 duplicate 加入（`match_kind='fingerprint'`、`source='auto_fingerprint'`），否则新建
dedup issue，并触发 `recomputeFindingCaseTx`。这是**系统自动成员变更**，不需要人工确认，也不是 FC5 工具
直接改 case；它会让 `report_finding` 间接创建/扩展 FindingCase，并可能让 `combined_confirmed` 的 case
因新 duplicate 的更高 severity 标记 `severity_confirmed_stale`。设计上它是“重复观测归组”，不是语义
merge；安全边界仍需注意它会把跨任务 canonical 与 duplicate 放进同一个全局 issue。
顺带确认其它 finding 字段：`findings.name` / `vulnclass` 只有人工 `PATCH /api/exploration/findings/{id}` 可写；
`status` 除人工 PATCH 外，还有 retester 的间接路径——`record_finding_retest_result` 提交 `verdict=fixed` 且会话
正常完成后，`FinishFindingRetest` 会把 finding 置为 `fixed`（`db/finding_retests.go:300`）；
`verification_status`/`poe_level` 由 `update_finding_report` 的评估写入。如果后续要给 Agent 开放 name/vulnclass，
应像 severity 一样做成独立的 server-owned 工具，不要继续塞进 `update_finding_report`。

FindingCase 的统一 severity 当前是派生值或人工确认值（`db/finding_case_global.go:35`）：
`derived_max` 跟随有效成员（未被 dismiss 的成员）的最高 severity；`combined_confirmed` 保留人工确认值，
但当成员派生等级高于确认值时，有效值取更高者并标记 `severity_confirmed_stale=true`（`db/finding_case_global.go:579`、`:638`–`:651`）。
成员 finding 的 severity 变化会经数据库触发器进入 `finding_case_recompute_queue` 并触发重算
（`db/migrations/0168_finding_cases_global.sql:303`、`db/finding_case_global_ops.go:1121`、
`server/finding_case_worker.go:60`）。
Agent 只能提交 `suggest_finding_case_merge` / `suggest_finding_case_detach` 与 `review_finding_case`；
这些工具本身只写 suggestion/review，不改成员关系、case severity 或报告。合并工具对
`relation_kind=composite_escalation` 可提交 `proposed_severity`；人工接受后，`DecideFindingCaseSuggestion`
先应用合并，再调用 `confirmCompositeSuggestionSeverity`，最终可能把 case 置为 `combined_confirmed`
（`db/finding_case_suggestions.go`）。它不会修改成员 finding 的 severity。现在空提案只合并、不确认；
创建时拒绝低于 derived max 的提案，接受时若提案已过期/偏低则跳过确认并写明原因（§5.30 已修复）。

确定性规则分两条。基础路径 `RunFindingCaseRuleSuggestions` 扫描同一 asset ref 上相同 `vulnclass` 的
active、非 duplicate、非 bypass findings，记录 `source='rule'` 的 merge suggestion
（`db/finding_case_rule_suggestions.go:51`）。它默认只生成 pending；operator 开启
`finding_case_rule_auto_accept` 后，worker 才会以 `rule-auto` 自动接受基础建议（`:194`–`:203`、
`server/finding_case_worker.go:145`–`:158`、`server/server.go:1425`–`:1427`）。composite 路径
`runFindingCaseCompositeRulePass` 另按 enabler/impact 关键词与同资产关系生成
`composite_escalation` 建议，明确永不被自动接受，即使开关为 on 也保持 pending
（`db/finding_case_rule_composite.go:82`–`:85`、`:286`–`:298`）。设计边界仍是 AI suggestion 永不自动接受；
去重摘要现已包含 `source`/`relation_kind`/`proposed_group_kind`/`proposed_severity`，自动接受前也硬校验
来源与基础关系类型，pending AI 行不会被规则任务误接受（§5.28 已修复）。

**FindingCase 自动成员变更共有三类非 FC5 路径：**

1. 指纹重复的 `auto_fingerprint` 投影始终在 finding 写入事务内生效，自动加入/创建 dedup issue。
2. recompute 队列与每 30 分钟 reconciliation 会调用 `reconcileFindingCaseTx`：成员少于 2 时解散，公司范围
   不一致或关系图不连通时自动拆分，并重算缓存（`db/finding_case_global_ops.go:1053`–`:1117`、
   `db/finding_case_reconcile.go:88`–`:145`、`server/finding_case_worker.go:113`–`:141`）。这是不变式修复，
   不是相似度 merge；无需逐条人工确认，必须在 UI/审计中明确可见（§6.1、§8）。
3. operator 显式开启全局 `finding_case_rule_auto_accept` 后，仅基础同资产/同漏洞类 `source='rule'` 建议可
   自动合并。composite 规则建议永不自动接受。开关在每轮任务开始时读取一次，在途批次不会因中途关闭而
   重新检查（`db/finding_case_rule_suggestions.go:55`）；产品若要求“关闭立即停止剩余候选”，必须在每条
   候选决定前重查或使用数据库内原子条件。

### 6.2 创建路径的枚举校验（已修复）

原问题是 `report_finding` 只做 trim+lower、不调用 `db.ValidSeverity`，`findings.severity` 也没有 CHECK，
Agent 可写入非法等级；`DB.SetFindingSeverity` 不校验，HTTP `patchFinding` 又只接受小写（`High` 被 400）。

现在统一为：`NormalizeFindingSeverity`（trim+lower）→`ValidSeverity` 校验。

- `RecordFindingTx` 在构造 node payload 前校验（`db/finding_traffic.go:431`）；
- 所有写入 findings 的路径共同经过 `insertFindingRow`，入口同样规范化 + 校验（`db/findings.go:184`），
  `AddFinding` 与 risk-intel 写入同步受益；
- `DB.SetFindingSeverity` 自身也校验，不再依赖调用方；
- HTTP `patchFinding` 在写任何字段前先规范化并校验（`High` 现在规范为 `high`），随后走统一事务 mutation。

数据库表仍没有 CHECK（历史迁移不改），但应用层所有写入口已收敛到同一校验点。

### 6.3 `set_finding_severity` 落地记录

已按最小实现落地，实际落点：

1. **共享事务 mutation**：`db.ChangeFindingSeverity`（`db/finding_severity.go:54`）在一次事务里
   `SELECT ... FOR UPDATE`、可选 CAS 比对 `expected_severity`、`UPDATE findings`、同事务更新
   `exploration_nodes.payload.severity`（同步失败整笔回滚）、写 `audit_events`
   （`action='finding.severity.changed'`，`target='finding:<id>'`，`before/after` JSON 含 reason，
   `actor_type/actor_id/actor_user_id/task_id`）。同值调用为幂等 no-op，不写审计；不存在返回 Found=false；
   冲突返回 `Conflict=true` 与当前值。
2. **独立 host tool**：`set_finding_severity(finding_id, severity, expected_severity, reason)`，位于
   `server/finding_severity_tools.go:65`；四个参数都必填，`expected_severity` 是 CAS，`reason` 空直接拒绝；
   conflict 返回当前 severity 让模型重读后重试。未塞进 `update_finding_report`。
3. **作用域**：`finding_id` 是 standalone ID；`findingSeverityWritableByCaller` 用
   `findingCallerTaskIDs` + `findingProvenanceInTask`，支持任务内 `RunInfo.TaskID` 与 reporter 触发的
   `SourceTasks`，拒绝手工会话、其他任务 finding、继承只读 finding；triage 在 handler 入口显式拒绝。
4. **副作用边界**：只改 `findings.severity` 与 node payload；不碰 status、verification_status、poe_level、
   report、evidence，不触发 fingerprint 重算；FindingCase 的 `derived_max`/`severity_confirmed_stale`
   仍由既有数据库触发器和重算队列处理。
5. **审计覆盖人类路径**：HTTP `PATCH /api/exploration/findings/{id}` 的 severity 分支也调用同一 mutation，
   actor 取已认证用户（username + user id）；可选 `reason` 字段缺省为 “manual edit on findings page”。
6. **默认绑定**：`seedFindingSeverityTools` 显式绑定 `["reporter","planner","mainagent"]`，不放进
   `orchestrationTools()`，因此不会被 `seedAutoDefaultBindings` 补绑给 Auto；`worker`/`pentest`/triage
   默认都没有，其他角色可在工具页显式授权。
7. **创建路径校验**：见 §6.2。

测试：`db/finding_severity_test.go` 覆盖创建规范化/非法拒绝、CAS 冲突、幂等不写审计、node payload 同事务
同步与审计字段；`server/finding_severity_tools_test.go` 覆盖默认绑定、手工会话拒绝、跨任务拒绝、triage 拒绝、
conflict 返回当前值、幂等、reason 必填与 HTTP `High`→`high` 规范化。

## 7. 建议优先级

1. **【已落地】P0：Finding severity 与枚举校验。** 创建路径校验、共享事务 mutation、`set_finding_severity`
   的归属/CAS/幂等/审计与默认绑定已实现，见 §6.2、§6.3。
2. **【已落地】P0：收紧并如实展示 custom/chat Agent 的基础能力。** `reporter` 已裁剪为无 S/无
   Bash/无 WebFetch 的纯报告撰写角色（`isReportOnlyChatAgent`/`chatAgentHasBaseTools`）；`GET /api/agents/{key}`
   返回 `code_fixed_tools` + `sandbox_required`，Agents 编辑页 Tools 标签把“代码固定能力（由代码注入，不受
   工具绑定控制）”与可勾选的 DB 绑定分开显示，并按 `SUNCROW_SANDBOX` 标注沙箱门槛（§5.1）。
3. **【已落地·短期】P0：修正默认部署下 chat 的 Bash/WebFetch 与自定义执行工具“假可用”。**
   `SUNCROW_SANDBOX=required` 是默认值，普通 chat 没有 `SandboxRunInfo`，
   `pentest`/`reporter`/自建 chat 工具列表里的 Bash/WebFetch 以及 command/script/http 自定义工具调用
   必失败。短期在 required 且无沙箱上下文的 chat 中不注入这些执行工具（或明确标注不可用）；中期若要保留
   `pentest` 单 Agent 渗透对话，为其提供绑定 operator 批准 scope 的独立 sandbox 会话并保持 fail-closed。
   已落地：`agent/chat.go` 的 `assembleChatTools`/`Chat` 与 `server/orchestration.go` 的
   `hostTools(ctx)` 按 `SandboxRunInfo` 决定是否注入 Bash/WebFetch 与 command/script/http 自定义工具
   （含 deferred 广告），并在 prompt 说明无沙箱执行上下文；fail-closed 未放宽（§5.9）。中期方案（为
   `pentest` 提供独立 sandbox 会话）仍需产品决策，尚未实施。
4. **【已落地】P1：处理无任务上下文的死绑定。** 已落地：`auto`/`pentest` 的默认绑定去掉任务型工具
   （`report_finding`、`update_finding_report`、`get_finding_traffic`、`bind_finding_traffic`、`ask_operator`、
   凭据工具、全部 `access_*`），`accessToolBindings`/`ask_operator`/凭据只默认绑任务角色，旧库由
   `seedAutoTaskToolUnbind` 一次性清理；`seedAutoDefaultBindings` 不再把 `autoTaskOnlyTools` 叠加给
   `auto`（§5.2、§5.7 已修复；`TestTaskOnlyToolsNotDefaultBoundToTasklessChat`、
   `TestAccessToolBindingsExcludeTasklessChat`、`TestAutoAndPentestTaskToolUnbindMigration` 覆盖）。
   **已落地（§5.2）：** 工具作用域元数据（`agent/tool_scope.go`）、`GET /api/tools` 的 `scope`/`scope_note`/`destructive`、
   Tools 页与 Agent 编辑页的 `task-run` 绑定告警，以及自建 chat Agent 的上下文提示（见 §5.2 已落地说明与
   `agent/tool_scope_test.go`、`server/tool_scope_api_test.go`）。
5. **【已落地·方案 B】P1：对齐 `pentest` 的 prompt、默认绑定与运行上下文。** `pentestDefaultTmpl` 已重写为
   chat 专用（声明“对话不是任务运行”，只引用文件工具/`TodoWrite`/资产库/可选 `web_search`/Skill/MCP 与
   “仅注入时”的 `Bash`/`WebFetch`，任务型执行引导建任务或 Auto `spawn_task`），`agents.description`
   同步；旧库由 `reseedPentestPrompt` 一次性迁移；`api-recon` 移出 `pentest` 默认 Skill 可见性（旧库
   一次性 `api_recon_pentest_unbind_v1`）；`run_seconds=0` 定为交互式对话本意（§5.11、§5.12）。
   中期方案 A（operator 批准 scope 的独立 sandbox 会话）保留为可选的后续升级，不再阻塞当前落地。
6. **【已落地】P1：补齐 traffic 证据工具的归属校验。** `agentFindingTrafficAccess` 改为复用
   `findingCallerTaskIDs` 并 fail-closed：手工 chat 一律拒绝，所属任务/触发来源可读写，继承只读（§5.8）。
7. **【已落地】P1：隔离 reporter 的任务读取范围。** `delegateToTask` 按 server-owned 的
   `RunInfo.AgentKey` / `RunInfo.TaskID` / `SourceTasks` 收窄：`auto` 保留全局编排，其它调用方只能访问
   自己的任务或触发来源任务，手工会话拒绝（§5.13）。可显式授予的自定义全局读取能力列为可选后续增强，
   不在本轮范围，当前保持 fail-closed 最小权限。
8. **【已落地】P1：统一 goals 的工具治理路径。** `goals` 现在经 `AugmentTools/ToolResolve` 解析三件工具
   （`set_goals`/`set_constraints`/`add_task_scope`）：DB 禁用、解绑、描述/schema 覆盖真实生效，
   Skill/MCP/host 增强与 Tool RAG 对它跳过，后置代码 allowlist 兜底；`add_task_scope` 进 catalog 默认集并
   有旧库一次性补绑；`set_goals` 不可用时在调用模型前给出可操作错误（§5.3）。
9. **【已落地】P1：统一 Finding ID 语义。** 新工具只接受 standalone ID；`update_finding_report` 增加显式
   `finding_node_id`，`finding_id` 作为同一 node id 的 legacy alias 保留，二者冲突拒绝，成功回执同时给出
   两类 ID（§5.6 已修复；`TestUpdateFindingReportNodeIDParamMigration`、
   `TestUpdateFindingReportAcceptsFindingNodeIDAndLegacyAlias` 覆盖）。
10. **【已落地】P1：给全局资产硬删除增加强制确认。** `delete_assets_by_host` 已离开 Auto 默认绑定
    （`seedDestructorToolUnbind` 兼容旧库）；每次执行都必须经代码内置 destructor 闸门的 operator 审批，
    allow 规则/绑定/target-only guard 均不能跳过；提交前必须先用只读 dry-run 取得一次性 `confirm_token`
    并展示匹配范围，删除与 `asset.delete_by_host` 审计同事务提交（§5.17 已修复）。
11. **【已落地】P1：给远程 MCP 增加任务执行边界。** 新增显式 `trusted_external` 分类：`required` 下未标
    记的 HTTP/SSE MCP 一律不注入 Agent（fail-closed），只有 operator 声明的受信任外部服务才允许面板直连，
    并在 UI/`mcp_status` 明示不受 task egress 管控；ScopeSentry 自动归入受信任外部服务，共享 browser 既有
    检查保留（§5.15）。
12. **【已落地】P1：修正配置工具的局部更新语义。** `update_custom_tool` 与 `update_mcp` 现在只改调用方
    实际传入的字段，未提供字段保留旧值（MCP 的 command/args/env/url、凭据、timeout 不再被重置），
    未知 MCP id 报错；`server/platform_partial_update_test.go` 覆盖（§5.14）。
13. **【已落地】P1：让 Skill 附属文件在沙箱内可用。** required 任务装配 Skill 时把 `SKILL.md`、
    `scripts/`、`references/`、`wordlists/` 快照到本轮工作目录 `.skills/<name>/`（本地落盘、远端经 TaskFS），
    文件只读并拒绝符号链接/超限附件；`Base directory` 与 `${SKILL_DIR}` 改为 Bash/文件工具共用的相对路径，
    prompt 的 `/app/skills/...` 硬编码已移除；`server/skill_stage_test.go` 覆盖本地、retester、远端与逃逸拒绝（§5.19）。
14. **【已落地】P2：闭合 Skill/MCP 的创建与授权链路。** 采用明确人工授权边界：`create_skill` /
    `create_mcp` 回执统一写 “created, not assigned”，Auto prompt 要求如实报告并提示 operator 在 Agents
    编辑页显式启用；创建路径不写 `agent_visibility`，无隐式绑定；旧库 prompt 由
    `auto_prompt_orchestrator_v3` 一次性迁移（§5.18）。
15. **【已落地·最小改动】P2：把工作流专用 Agent 从聊天选择器移除。** 聊天页选择器排除 `reporter`/
    `retester`，`POST /api/conversations` 用 `chatSelectableAgent` 拒绝非对话角色（含 `goals`/`planner`/
    `mainagent`/`worker`）并提示正确入口；Agents 管理页继续保留编辑能力（§5.10）。已落地：`chat_selectable`
    字段（迁移 0175）与 Agents 编辑页“手动对话”开关，自建 Agent 可显式设为仅工作流；聊天页按该字段过滤。
16. **【已落地】P2：明确 `web_search` 在 required 下的策略。** 策略定为“默认关闭、全局与逐 Agent 显式开启后
    可用，`required` 下不禁用”；System settings 的 Web search 卡片与 Agent 编辑页（`sandbox_required` 时）如实
    标注它是 harness 级工具、不受任务沙箱/egress 范围管控，避免运维误以为“required=无任何出网”（§4.1、§4.4）。
17. **【已落地】P2：MCP 工具级白名单与目录一致性。** `mcp_tool_name` 已接入运行时过滤、管理 API 与
    Agent 编辑页；空值行保持 server 级授权，非空只注入所选工具，批量切换不扩权；`scopesentry` Skill
    补齐 `mcps: ScopeSentry`，相关陈旧说明已同步（§5.4）。
18. **【已落地】P2：明确 Agent `enabled` 的语义。** 已定为统一停用开关：会话创建/继续发送、trigger 查询与
    入队、turn 启动、task role、goals 与 retester 都检查；新工作 fail-closed，已开始的回合并允许收尾。
    `PUT /api/agents/{key}/config` 支持 `enabled`，Agents 编辑页可即时切换（§5.16）。
19. **【已落地】P2：收敛两处一致性小项。** `outputLanguageRule` 现对全部 chat 运行统一注入（含自建
    Agent/`retester`/`reporter`），`reporter` prompt 的英文硬编码已由 `upgradeReporterPromptLanguage`
    迁移；`pentest` 的 `run_seconds=0` 保留为交互式对话的明确产品本意，UI 标签“0 = unlimited”与
    `db/builtin_agent_defaults_test.go` 固定该默认（§5.12）。
20. **【已落地】P2：收紧 `mcp_status` 的可见面与错误文本。** 按调用 Agent 的可见性过滤（`auto` 全局，
    其它 Agent 只看直接可见或可见 Skill 门控的 server）；连接错误脱敏 URL/键值凭据、截断并标注为不可信
    远程文本，worker/pentest 不再看到未授权 MCP 的名称、tool 数量与原始连接错误（§5.20）。DB 中
    `last_connect_err` 也在 `UpdateMCPHealth` 落库前统一脱敏截断，管理页不再展示原始凭据文本（§7-20 已落地）。
21. **【已落地】P2：`ToolResolve` 失败时改为 fail-closed。** `ListTools` 出错时返回空切片（非 nil），
    不再放行非空 base；`server/tools_resolve_failure_test.go` 覆盖非空 base 用例（§5.21）。
22. **【已落地】P2：修复 coverage 开关被 domain 补注入抵消。** 运行上下文携带 `coverageOn(...)` 结果，
    `AugmentTools` 在 `ToolResolve` 之后再次去掉 `coverageOnlyTools`；prompt 在开关关闭时追加说明
    （`agent/coverage_context_test.go` 覆盖，§5.22）。
23. **【已落地】P2：修复零触发器时水位停更。** `Scheduler.step()` 去掉零触发器提前返回，各 `fire*`
    照常推进水位；`server/scheduler_watermark_test.go` 覆盖（§5.23）。
24. **【已落地】P1：补上 chat→`spawn_task` 的发起人归属。** outbox 的 `ActorID` 经
    `agentChatRunContext` → `WithRunActor` 作为 server-owned 运行属性进入 `spawn_task`，聊天创建的任务
    `created_by_user_id` 等于发送者；无 actor 的触发/系统运行保持 `NULL`，不继承 company operator 授权；
    `server/spawn_task_actor_test.go` 覆盖（§5.24）。
25. **【已落地】P1：统一 FindingCase 的任务范围。** `list_finding_cases` 在 triage 任务里漏掉来源任务已有的 case；
    `suggest_finding_case_merge` / `suggest_finding_case_detach` 则完全没有任务边界，可跨任意任务提交建议
    并探测 finding ID。抽出统一的“本任务 + triage 直接来源任务”可见性谓词，list/get/review/suggestion
    全部复用；建议写入必须由服务端传入 `callerTaskID` 并校验 finding 与 target case（§5.25）。
    已落地：`findingCaseVisibleToTask` / `findingsOutsideTaskScope` 统一谓词，`ListGlobalFindingCasesForTask`
    补 triage 分支，`CreateFindingCaseSuggestion` 新增 `callerTaskID`（工具传 `t.taskID`，规则扫描/归档/人工
    传 0）；测试 `db/finding_case_task_scope_test.go`。
26. **【已落地】P1：修复任务运行额外绑定域工具时的 task-less 补注入。** `ToolResolve` 现在把任务角色 base 之外
    的已绑定 domain 工具一律从 server 级 `domainReg`（taskID=0）补入：worker 绑 `add_task_scope` 必报
    无任务上下文，绑 `set_goals`/`set_constraints` 得到可写任意 `task_id` 的委托包装，绑
    `add_company_scope` 则全局改公司 scope。任务运行应从当前 per-task ToolSet 构造被绑定工具（或按
    最终绑定统一构建 base）；无法在任务上下文构造的拒绝注入并标注不可用，全局 `task_id` 委托只留给
    Auto 的显式全局编排能力（§5.26）。已落地：`WithRunToolSet`/`RunToolSetFrom` 挂载 per-task ToolSet，
    `ToolResolve` 在 `TaskID>0` 时从 `ts.AllDomainTools()` 取被绑定工具、无 ToolSet 时 fail-closed，
    `domainReg` 仅保留给 task-less 运行；测试 `server/tool_resolve_task_scope_test.go`。
    （`add_company_scope` 显式重新绑定给任务级 Agent 的 dry-run/审批/审计已落地，见 §5.27。）
27. **【已落地】P1：把 `add_company_scope` 移出任务级 Agent 默认集。** 已从 `PlannerTools()` /
    `MainAgentTools()` 移除，新库 seed 只绑 `auto`，旧库经 `seedCompanyScopeUnbindV2` 一次性摘除
    planner/mainagent；`add_task_scope` 保留。显式重新绑定给任务级 Agent 时：只读 dry-run 返回影响面与
    `confirm_token`，确认调用命中代码内置不可委派 operator 审批，写入与 `company.scope.agent_write`
    审计同事务提交；规则保持 `approved=false`，不写 `task_scope_egress`；`auto` 仍一步直接管理（§5.27）。
28. **【已落地】P1：修复 suggestion 去重身份与规则自动接受。** 去重摘要已纳入 `source`、`relation_kind`、
    `proposed_group_kind`、`proposed_severity`，自动接受前硬校验来源与基础关系类型，并补齐冲突测试（§5.28）。
29. **【已落地】P2：给规则候选增加公平游标和组内完整遍历。** 基础规则与 composite 扫描都改为持久 keyset
    cursor + 稳定 tie-breaker，到末尾回绕；基础规则组内不再截断前 6 条，对全部 standalone 成员生成建议
    （`TestFindingCaseRuleTailMembersNotStarved`、`TestFindingCaseRuleCursorRotatesThroughOldestGroups`、
    `TestFindingCaseCompositeRuleCursorRotatesThroughOldestRefs` 覆盖，§5.29 已修复）。
30. **【已落地】P1：去掉 composite suggestion 的隐式 severity 副作用。** 空提案不再确认；创建与接受两处
    校验不低于 derived max，过期/偏低提案跳过确认并写明原因；UI 明示会确认等级的徽标（§5.30）。
31. **【已落地】P2：修正 FindingCase suggestion UI 文案与分项统计。** 动态文案、基础规则按钮命名与 5 个 locale
    已修复；基础规则与 composite 的 created/auto_accepted 已拆开统计（composite 不再计入基础规则 `created`，
    UI/日志/审计均分项展示，§5.31）。

§3.4 的目标默认分配表是本节的收敛目标，§3.5 列出了“该补的工具”与“刻意保留 operator-only 的能力”；
实施时先做 §5.9/§5.11/§5.13/§5.19/§5.25/§5.8 这些“默认绑了也跑不了/越权”的问题，再改默认绑定，
最后按 §3.5 补 `resume_task`、`delete_task_credential` 与 Skill/MCP/tool 绑定闭环；
§5.9、§5.17、§5.19、§5.28、§5.29 与 §5.30 已修复，可以继续使用基础规则自动接受；§5.1、§5.12 与 §7 第 2、19 项
已落地（reporter 基础工具裁剪 + 工具页“代码固定能力”区块 + 输出语言规则统一）；§5.31 的分项统计也已补齐。

## 8. 验收与回归标准

- **Severity 输入：** `report_finding` 对缺失值、空值和非法值拒绝；`High` 等大小写变体在 Agent 与 HTTP 两条
  路径都先规范化再接受；`DB.SetFindingSeverity` 的所有新调用方都经过同一校验，不只依赖 HTTP handler。
- **Severity 修改：** 只有绑定 `set_finding_severity` 的 Agent 能调用，triage 的工具面中没有它；跨任务和继承
  finding 必须拒绝；`expected_severity` 不匹配时返回冲突且不写入；同值重复调用不产生新的审计噪声。
- **Severity 副作用：** 修改后 findings 行与 exploration node payload 一致，列表/筛选立即可见（无 `node_id`
  的 finding 正常降级为只改 findings 行）；status、verification、poe、report、evidence 和 dedup identity
  均不变化；FindingCase 的派生 severity 由既有重算队列跟随成员变化（成员升级后 `derived_max` 取最高值，
  `combined_confirmed` 标记 `severity_confirmed_stale`），`set_finding_severity` 本身不直接回写 case 列；
  `audit_events` 可查到 actor、before/after 与 reason。
- **工具注册：** `set_finding_severity` 同时存在于 `hostTools()` 与 `tools` 表并带显式绑定；只加
  `hostTools()` 不建 `tools` 行、导致未授权 Agent 也能解析到该工具，视为回归。
- **FindingCase 写边界：** Agent 的 FindingCase 工具面只有 FC5（2 个只读 + review + 2 个 suggestion）；
  review/suggestion 不直接改成员关系、case severity 或报告，人工确认后由服务端重新校验并应用；
  triage 固定工具集为 12 个只读 + FC5 共 17 个，且不能出现任何直接写 case 的工具。非 FC5 的自动成员
  变化只允许指纹重复投影、一致性 reconcile 的拆分/解散，以及 operator 显式开启后的基础规则自动合并；
  三条路径分别验收。后台 reconcile 不得被当作相似度自动合并，也不得在无事件/修复记录的情况下静默改变成员。
- **FindingCase 自动投影（指纹重复）：** 同一 fingerprint 的新 duplicate 写入（`report_finding`/`AddFinding`）
  在同一事务内由 `projectFindingDuplicateCaseTx` 自动加入 canonical 的 active issue（`match_kind='fingerprint'`）
  或新建 dedup issue；不等待人工确认，且不能产生跨公司合并（公司 scope 不一致时保持 standalone 并标记
  bypass）。canonical 的 severity 不变；case 的 `derived_max` 随有效成员重算，`combined_confirmed` 在成员
  派生等级更高时标记 `severity_confirmed_stale`。
- **FindingCase 规则建议与自动接受：** 默认设置下，确定性规则只新增 `source='rule'` 的 pending suggestion，
  不改成员关系；operator 开启自动接受后，只允许自动应用同 asset ref、同 `vulnclass`、公司范围一致且仍为
  pending 且 `source='rule'` 的基础规则建议，composite 规则、AI suggestion 与其它来源一律不自动接受。
  去重身份必须包含 `source`、`relation_kind`、`proposed_group_kind`、`proposed_severity`；必须覆盖同 action/
  finding/otherIDs/target/digest 的 pending AI 行：规则任务不得复用它、自动决定它或把它的事件 actor 写成
  `rule-auto`；rejected/expired AI 行也不能压住按策略本应独立存在的规则或 composite 证据。同 IDs 但
  same-root/composite 或 proposed severity 不同不得返回旧提案。关闭开关后不得再自动应用新建议；若产品要求
  关闭立即中止在途批次，则在每条候选决定前重新校验，否则文档须明确“仅下一轮生效”。
  失效候选应保持/转为 expired 且不改变 case。自动应用必须把 suggestion 的 `decided_by` 记为
  `rule-auto`、保留 `decision_reason`，并以同一 actor 写入 case 事件；当前不要求另有 `audit_events` 行。
- **Suggestion UI 语义：** 自动接受关闭时，提示“当前不会自动改变 issue”；开启时，必须明确只有基础
  same-asset/vulnclass 规则会自动应用，并提示去重/来源隔离修好前的限制；composite、AI 与人工建议始终需确认。
  按钮文案不得把“接受 composite merge”说成只改成员关系，若同次会确认 case severity 必须显示目标值（§5.31）。
- **Composite severity 提案：** `proposed_severity` 为空时接受 suggestion 只合并，不得调用
  `ConfirmFindingCaseSeverity`；非空时创建与接受都要重新校验不低于 merged case 的 derived max，偏低必须
  拒绝或由用户明确确认更高的 effective value。接受后若确认成功，结果必须注明 `combined_confirmed` 的值、
  rationale 与 actor；事后成员降级不得低于人工确认值，成员 finding 的 severity 始终不变。UI/按钮必须与最终
  副作用一致（§5.30）。
- **FindingCase 规则候选公平性：** 单轮上限不得让固定头部候选永久占满窗口。§5.29 已落地：基础规则与
  composite 扫描都用稳定 keyset cursor 跨轮推进并在末尾回绕；基础规则组内不再截断前 6 条，全部
  standalone 成员都会被处理。已覆盖“60 组、最新 50 组已处理（rejected）”“同组 8 条、前 6 条已归组”
  与 composite 60 个 asset-ref 轮转场景（`db/finding_case_rule_cursor_test.go`）。
- **FindingCase reconciliation：** recompute 队列与 30 分钟巡检必须覆盖全部 active case，使用稳定游标；
  成员少于 2 才解散，公司范围不一致或关系图不连通才拆分，修复后重算派生缓存。recompute 路径和周期巡检
  的每次成员拆分/解散都要记录 case 事件；周期巡检还要为实际修复写 repair 明细（kind/detail，包括 cache/
  digest drift），允许 operator 查询最后一次结果。已合法、连通且同公司的 case 不得被改变；reconcile 不得
  合并不同 issue 或新增关系（§6.1）。
- **FindingCase 任务范围：** `list_finding_cases`、`get_finding_case`、`review_finding_case` 与两个
  suggestion 工具必须使用同一可见性谓词：本任务；仅 triage 任务额外包含 `task_relations` 的直接来源任务。
  triage 能列出并评审来源任务已有的 case、能对来源任务 findings 提建议；对邻近任务的 finding/case 提交
  suggestion 或 review 必须拒绝，且不写 `finding_case_suggestions` / `finding_case_reviews`；不存在的 ID
  与越权 ID 返回不可区分的 not found。operator 的全局人工合并/确认入口不回归。
- **任务运行额外绑定域工具：** planner/worker/mainagent 在工具页被额外绑定本角色基础集之外的 domain
  工具后，最终工具必须是当前 run 的 per-task 实例，不能是 server 级 task-less `domainReg` 副本：
  worker 绑 `add_task_scope` 要么不出现/明确不可用、要么作用于当前 taskID（不得报 “no current task”）；
  绑 `set_goals`/`set_constraints` 只改当前任务且不接受任意 `task_id`；`list_assets` 等读工具保留当前
  任务的 scope 过滤；无法在任务上下文构造的工具不注入。chat/Auto 的 task-less 语义不回归。
- **任务发起人归属：** 人工聊天经 Auto（或绑定 `spawn_task` 的对话 Agent）创建的任务，`created_by_user_id`
  等于该消息的已认证发送者，不能取自模型参数或对话文本；该任务的 worker 在发起人仍有权限时可通过
  `accessToolAuthorizeAction`，发起人被禁用后必须被拒绝。无 actor 的触发/系统运行保持 `NULL` 并
  fail-closed；`source_task_ids`/`company_ids` 不能扩大模型可执行的授权范围，company operator consent
  在会话创建路径仍默认不继承。
- **角色基础能力（§5.1 已落地）：** reporter 不再保留 S/WebFetch（纯报告撰写角色）；其它角色的代码侧
  能力由 `agent.CodeFixedTools` 如实列出，工具页 Tools 标签以“代码固定能力”区块单列，不能把它们显示成
  普通可解绑工具。
- **任务型绑定：** Auto 的解析后工具集中不再出现必然报错的 `report_finding`、`update_finding_report`、
  `get_finding_traffic`、`bind_finding_traffic`、`ask_operator` 与 access 工具；`pentest` 默认绑定不再包含
  chat 运行下必然报错的任务型工具（§5.2、§5.7 已落地：默认绑定 + 一次性清理迁移，
  `TestTaskOnlyToolsNotDefaultBoundToTasklessChat`、`TestAutoAndPentestTaskToolUnbindMigration`、
  `TestSeededToolDefaultsNeverBindTaskOnlyToolsToTasklessChat` 覆盖）。**已落地：** 任务型工具被手动错误
  绑定到无任务 Agent 时，Tools 页与 Agent 编辑页均给出明确告警（工具作用域元数据，§5.2）。
- **`pentest` 可用性（§5.11 已落地·方案 B）：** `pentestDefaultTmpl` 已改为 chat 专用并只引用默认真实
  可得的工具（文件工具、`TodoWrite`、资产库 5 工具、可选 `web_search`/Skill/MCP 与“仅注入时”的
  `Bash`/`WebFetch`）；不再以“可完成 solo 渗透 / 产 finding”的入口自居，任务型执行引导建任务或 Auto
  `spawn_task`；`report_finding`/`list_findings`/`ask_operator`/凭据/access 仍是任务型工具（默认不绑，
  误绑也只会报“需任务上下文”）；`api-recon` 不再默认对 `pentest` 可见。
- **运行预算与语言规则：** `pentest` 若保留 `run_seconds=0`（无限墙钟），UI/文档需明确它与其它 Agent
  默认 1200 秒的差异；`outputLanguageRule` 对 custom chat、`retester`、`reporter` 是否注入要有统一
  决策与断言（`reporter` 英文硬编码需写明例外原因）。
- **证据归属：** 无任务上下文的 chat（含手工操作）调用 `get_finding_traffic`/`bind_finding_traffic` 必须被
  拒绝；`reporter` 只能读写其 `SourceTasks` 所属 finding 的证据，不再出现“按 ID 任意读/任意绑”。
- **任务读取归属：** `reporter` 的触发运行只能让 `get_task_graph`、`list_task_findings`、各类 worker trace
  与 `get_task_node_detail` 读取 `SourceTasks`；传其它 `task_id` 必须拒绝。手工 chat 调用这些工具失败；
  Auto 的显式全局编排能力不回归，但该能力不能仅因自定义 Agent 被绑定同名工具就自动获得。
- **Sandbox 能力可见性：** 在 `SUNCROW_SANDBOX=required` 且 context 无 `SandboxRunInfo` 的 chat
  （`pentest`、`reporter`、手工新建对话）中，要么工具列表不出现 `Bash`/`WebFetch`，要么工具页/描述
  明确标注不可用且首次调用即返回可理解的拒绝提示（Bash 与 WebFetch 均不得诱导模型重试）；`off` 模式、
  task 运行和 `retester` 的现有执行行为不回归。自定义 command/script/http 工具遵循同一可见性与
  拒绝规则，`shell` 提示也不能在 Bash 不可用时伪称可直接执行。
- **Fail-closed 回归：** 缺少 `SandboxRunInfo` 或 egress allowlist 为空的 Bash、WebFetch 与自定义执行
  工具调用必须继续拒绝；不得为修复“chat 里不能用”而放宽为空范围、放行任意目标或回退本地执行；已注入
  task/retest 上下文的运行仍按 scope/deny 放行与拒绝，并有对应断言。
- **远程 MCP 边界：** `required` 下远程 HTTP/SSE MCP 必须按“受信任外部服务 / 任务执行面”显式分类并授权：
  外部服务沿用其自身授权范围，由运维决定可见 Agent 与工具；任务执行面只允许带 `SandboxRunInfo` 的任务
  运行，并经任务 scope 的 runner/egress proxy，普通 chat 或越界目标必须拒绝。共享 browser 与 stdio 的
  既有行为不回归，ScopeSentry 一类受信任外部服务不被一刀切误封；若暂不做分类，UI 与文档必须明确它不受
  `required` 任务 egress 管控，不能把“server 已启用”展示成“已限制在任务范围”。
  （§5.15 已落地：采用显式 `trusted_external`；未标记的远程 MCP 在 `required` 下不连接，受信任外部服务
  正常使用并明确标注不受 task egress 管控。）
- **工作流 Agent 入口：** `reporter`、`retester` 不出现在新建对话的 Agent 选择器里（或选择后被明确引导
  到对应工作流）；`POST /api/conversations` 拒绝为二者创建普通会话时返回可读原因；`reporter` 的
  `report_finding` 触发器与 `retester` 的 finding 复测入口仍能正常创建并运行会话；Agents 管理页仍可
  编辑它们。
- **web_search 边界（§7-16 已落地）：** 文档/设置页/Agent 编辑页明确 `web_search` 是 harness 级开关、不受
  sandbox egress 管控；`required` 下的策略是允许（显式开启才可用），页面文案与代码行为一致。
- **默认绑定叠加：** 为 `orchestrationTools()` 新增工具时，能用一条测试断言其最终 `agents` 绑定与产品意图
  一致，不会因 `seedOrchestrationTools`/`seedAutoDefaultBindings` 的叠加被意外绑给 `auto`。
- **goals 治理（§5.3 已落地）：** goals 走 DB 工具治理——禁用、描述/schema 覆盖和绑定结果在 goals 运行中
  真实生效（`TestGoalsRunHonoursToolResolve`）；Skill/MCP/host 增强与 Tool RAG 对 goals 跳过；
  `goals_add_task_scope_binding_v1` 保证旧库 `add_task_scope` 绑定到 goals；`set_goals` 被禁用/解绑时
  运行直接报 `ErrGoalDecompositionSetGoalsUnavailable`，不调模型。
- **MCP 最小权限：** 非空 `mcp_tool_name` 选择只暴露指定工具，空值行保持 server 级授权语义；运行时过滤、
  管理 API 与 Agent 编辑页均已接入，且批量可见性保存/停用再启用必须保留白名单（§5.4 已落地）。
- **MCP 状态可见性：** `worker`、`pentest` 调用 `mcp_status` 时只能看到自己可见（含可见 Skill 门控）的
  server；未授权 server 的名称、tool 数量与错误不出现在输出里。错误文本不得包含 URL userinfo/query 原文，
  并截断、标注为不可信数据；`auto` 的全局诊断若保留，也必须脱敏。
- **全局资产硬删除（§5.17 已落地）：** `delete_assets_by_host` 默认不绑定任何 Agent；每次执行都必须
  有不可由 `PermissionModeBypass`、自定义 Agent 绑定、allow 规则或 target-only guard 绕过的 operator
  确认；提交前必须先经只读 dry-run 取得一次性 `confirm_token` 并展示匹配 host/资产数量/类型，删除与
  `asset.delete_by_host` 审计（actor/host/删除计数）同事务提交。未确认、token 无效或范围变化时全局资产零变化。
- **Skill/MCP 授权闭环：** 若人工授权是产品边界，创建工具必须明确返回“created, not assigned”，在人工
  绑定前对任何 Agent 都不可见；若提供 Agent 绑定工具，它必须经过持久化审批、校验 Agent 与资源存在，并
  遵守 MCP 工具级最小权限。两条路径都不能隐式绑定给调用方。
  （§5.18 已落地：选择人工授权边界，两类创建回执与 Auto prompt 均明确 “created, not assigned”，无隐式绑定。）
- **Skill 附属文件：** `SUNCROW_SANDBOX=required` 下，worker/retester 加载带脚本或 references 的 Skill 后，
  能看到并在运行目录内只读访问该 Skill 的附属文件，`scripts/...` 示例命令可实际执行；不能访问其它 Skill
  以外的面板文件。`Skill` 消息中的 Base directory 必须是沙箱内路径；`/app/skills/...` 之类的面板路径不能
  出现在 worker 的 prompt 中。sandbox=off 的本地模式不回归。
  （§5.19 已落地：每轮快照到 `.skills/<name>/`，只读文件、相对 Base directory，本地/远端 TaskFS 均覆盖。）
- **配置工具局部更新：** `update_custom_tool` 只为实际提供的可选字段赋值，不得清空 description、schema、
  agents、deferred 或意外改写 enabled；`update_mcp` 不得清空未提供的 command/args/env/url、已存凭据
  引用、timeout、enabled 或 insecure，不存在的 id 必须报错。显式 `agents:[]` / `args:[]` / `env:{}` /
  `""` 表示清空，未提供与 `null` 均表示保留；暂无单独的完整 replace 接口。
- **Agent 启停：** 如果保留 `enabled` 为停用开关，禁用后的 Agent 不能新建/继续普通会话、不能由 trigger
  入队或执行、不能作为 task role 被解析，错误应可读且不留下半启动 run；运行中停用的生效边界要有定义。
  （§5.16 已落地：语义为“当前回合收尾、下一回合不启动”，API 与 Agents 编辑页均有管理入口。）
  如果暂不把它作为开关，文档/UI 不得暗示可以停用，或明确只有 retester 检查该字段。
- **清单防漂移：** 至少为 6 个内置角色增加“种子 DB 默认绑定 + AugmentTools + ToolResolve”后的最终工具
  集合断言；reporter/retester/triage 各有一条集成级断言。
- **工具目录失败 fail-closed：** `ListTools` 返回错误时，任何 Agent 的最终工具集中都不出现 `tools` 表里
  `enabled=false` 或未绑定给它的工具（尤其 `delete_assets_by_host`、`create_mcp`、`spawn_task`、access
  工具）；nil base 不能落入 Norma 默认工具，非空 base 也不能原样透传。`off`/`required` 与各内置角色都要
  覆盖该用例。
- **Coverage 开关：** `coverage_enabled=false` 时 worker、planner、mainagent 的最终工具集都不含
  `record_coverage` 与 `list_untested_assets`（不是被 task-less stub 替代），prompt 也不再要求
  `record_coverage` 或把它当作必需产物；开启时 worker 的 `record_coverage` 与 planner/mainagent 的
  `list_untested_assets` 仍以各自 per-task 实例出现并可写入。`add_task_scope` 在两种状态下均保留。
- **触发器水位：** 没有任何 enabled trigger 期间产生 finding/goal/tool-call/task-create/timeout 事件后，
  再新建或重新启用触发器时，这些历史事件不产生 `StartTriggeredRun`；只有启用之后产生的新事件触发。
  删除 reporter 后重建自定义触发器同样满足。
- **公司 scope 写入边界：** 全新库的 planner/mainagent 默认工具集不含 `add_company_scope`；Auto 仍可
  执行平台级公司 scope 管理，agent 规则仍为 `approved=false`、不得进入 `task_scope_egress`；
  `add_task_scope` 在 planner/mainagent 保留。给任务级 Agent 显式绑定时，首次调用只返回 dry-run
  影响面与 `confirm_token`（不写入），确认调用必须经代码内置不可委派 operator 审批并写
  `company.scope.agent_write` 审计；伪造/过期 token 或预览后状态漂移一律拒绝。
- **批量授权（Agent 编辑页）：** MCP/Skill 全选只发一次 `setAgentVisibility`；Tools 全选保留每个工具原有
  `agents`（不影响其它 Agent 绑定）、失败回滚并重读、保存期间禁止重复点击；`traffic_capture=false` 时不得
  全选被门控的 `traffic_search`/`traffic_get`；`enabled=false` 的工具不参与全选（§3.4 已定，
  `isToolSelectableForAll` 由 `agent-tool-select.test.mjs` 固定测试）；Skill 全选若会经 `mcps:` 解锁
  MCP，UI/文档必须提示。

## 9. 后续防漂移

- 改 `agent/toolcatalog.go`、角色工具集、`BuiltinToolSeeds`、默认绑定迁移或 `AugmentTools/ToolResolve`
  的过滤规则 → 同步更新本文 §2–§5 及 §3.4 的目标默认分配。
- 改 `seedOrchestrationTools`、`seedAutoDefaultBindings` 或各 `seedXxxBindings` 一次性迁移 → 重新核对并
  同步本文 §3.3、§4.4 的默认绑定口径。
- 增删 `skills/` 目录（当前 51 个）、给 Skill 新增 `scripts/`/`references/` 等附属文件、改
  `builtinSkillVisibility` 或 Skill 的 `mcps:` 声明 → 同步更新本文 §4 与 §5.19；若 Skill 依赖附属文件，
  必须同时确认 required 沙箱内可读。
- 改 worker/runner 镜像、`sandbox.DockerBackend` 挂载、`TaskFS` 或 `Skill` meta-tool 的路径展示 → 同步核对
  本文 §5.19 与 §8 的 Skill 附属文件验收。
- 新增或限制 finding 字段写工具（尤其是 severity/status/verification）→ 同步更新本文 §6 和权限/归属说明。
- 改 `FindingCaseTools`、`TriageTools`、triage prompt、finding-case suggestion/review 语义，或
  `finding_cases.severity_mode` / `finding_case_recompute_queue` 触发器 → 同步核对本文 §3.2、§3.3、§6.1
  与 §8；Agent 工具不得直接改 case 的成员、关系、severity 或报告，只能提交待人工确认的建议或证据
  （`auto_fingerprint` 系统投影、recompute/reconcile 不变式修复，以及 operator 显式开启的基础规则自动
  接受除外；composite 建议仍需人工接受）。
- 改 `RecordFindingTx`、`AddFinding`、`projectFindingDuplicateCaseTx` 或 `finding_case_projection.go` 的
  投影/阻断/公司一致性规则 → 同步核对本文 §6.1 与 §8 的“FindingCase 自动投影”说明，确保“指纹重复自动
  归组”与“FC5 建议需人工确认”的语义不被混淆，也不产生跨公司合并。
- 改 `RunFindingCaseRuleSuggestions`、`finding_case_rule_auto_accept`、规则建议 worker/API 或
  `DecideFindingCaseSuggestion` 的来源判断 → 同步核对本文 §3.5、§6.1 与 §8：默认只能产生 pending，
  只有 operator 开启开关后才允许自动接受基础确定性规则，composite 永不自动接受；自动接受前必须硬校验
  `source='rule'`。同时检查 `CreateFindingCaseSuggestion` 的去重是否纳入 `source`、relation kind、group
  kind、proposed severity，以及两条规则扫描的 `limit` 窗口/每组 6 条截断与 keyset cursor，确保 AI/旧提案
  不被误复用且老候选/尾部 finding 不饥饿（§5.28、§5.29）。
- 改 `confirmCompositeSuggestionSeverity`、`ConfirmFindingCaseSeverity`、composite tool schema/UI 或
  `DecideFindingCaseSuggestion` 的接受流程 → 同步核对 §5.30、§6.1 与 §8：无 severity 提案不得隐式确认，
  非空提案必须校验有效下限，UI 必须如实展示接受后的 confirmed value（§5.30）。
- 改 `reconcileFindingCaseTx`、`ReconcileFindingCases`、recompute queue 消费、公司/连通性拆分或
  `finding_case_reconcile_repairs` → 同步核对 §6.1 与 §8：reconcile 只能修复不变式，不得承担相似度合并；
  所有成员变化必须有 case 事件，周期巡检必须有可查询 repair 明细（§6.1）。
- 改 `findingCaseVisibleToTask`、`ListGlobalFindingCasesForTask`、`CreateFindingCaseSuggestion` 或
  FindingCase 的任务/来源任务范围 → 同步核对本文 §5.25 与 §8 的 FindingCase 任务范围验收；list/get/review/
  suggestion 四处必须复用同一谓词，新增 Agent 入口默认按最窄任务范围收口。
- 改 `ToolResolve` 的 domain 补注入、`buildDomainReg`/`buildDomainReg()`、`delegateToTask` 包装或任一
  域的 per-task ToolSet 构造 → 同步核对本文 §5.26 与 §8 的“任务运行额外绑定域工具”验收；任一被绑定
  domain 工具在任务运行中都必须来自当前任务的实例，不能复用启动期 task-less 单例。
- 改 `add_company_scope` 的默认绑定、`PlannerTools()`/`MainAgentTools()` 或 `CompanyStore.AddScope` 的
  全局归因逻辑 → 同步核对本文 §3.4、§5.27 与 §8 的“公司 scope 写入边界”验收；任务级角色不得默认持有
  全局公司 scope 写入，agent 规则不得进入 `task_scope_egress`。
- 改 `web/src/components/agent-editor.tsx` 的 MCP/Skill/Tools 批量授权或工具页分组 → 同步核对本文
  §3.4、§4.4 与 §8 的“批量授权”验收；任何新的一键授权都不得绕过 `traffic_capture` 门控、其它 Agent
  的绑定或 `mcps:` 联动提示。
- 改 `ModeFromEnv` 的默认值、`withWebFetch`/`sandboxBashTool` 包装、`SandboxRunInfo` 注入点或
  conversation 创建路径 → 同步更新本文 §3.3、§4.1、§4.4 与 §5.9。
- 改 `pentestDefaultTmpl`、`pentest` 默认绑定或它的运行方式（chat ↔ task）→ 同步核对本文 §3.3、§5.9、
  §5.11 与 §8 的 `pentest` 可用性验收。
- 改 `outputLanguageRule` 的注入位置、`chatSystem` 的条件分支或 `agents.run_seconds` 的默认/特判 →
  同步更新本文 §5.12 与 §8 的运行预算/语言规则验收。
- 改聊天页 Agent 过滤（`chat/page.tsx`）、`CreateAgent`/`builtin` 语义或新增 workflow-only Agent →
  同步核对本文 §3.1、§3.3、§5.10 与 §8 的入口验收。
- 改 `delegateToTask`、任务读取工具的参数/绑定、`SourceTasks` 注入位置或 Auto 全局编排授权方式 →
  同步更新本文 §5.13 与 §8 的任务读取归属验收；任何“按 `task_id` 跨任务读取”的新工具都必须声明是全局
  能力还是来源任务内能力。
- 改 `spawn_task`、`RunInfo`/`SourceTasks` 注入、`mention_outbox` 的 actor 传递或 `accessToolInitiator`
  的判定 → 同步更新本文 §5.24 与 §8 的任务发起人归属验收；发起人必须是 server-owned 值，不能来自
  模型参数，且会话路径不得顺带继承 company operator consent。
- 改自定义工具种类、执行包装、`create_custom_tool`/`update_custom_tool` 或 `update_mcp` 字段语义、动态
  绑定逻辑 → 同步核对本文 §5.9、§5.14 与 §8 的 sandbox 可见性、fail-closed 和局部更新验收。
- 新增或调整平台管理工具、`platformToolKeys`、`intercept.PersistenceTools` 或 Auto 默认 prompt 中的
  管理指令 → 同步检查本文 §5.17、§5.18、§7 与 §8；任何不可逆/跨任务工具都必须有独立审批，创建资源后也
  必须说明授权是否完成。
- 改 MCP 传输、`connectMCP`、远程 client、共享 browser 特例或 `agent_visibility` → 同步更新本文 §4.3、
  §4.4、§5.15 与 §8 的远程 MCP 边界验收；新增 MCP 类型时必须声明是否受 task egress 约束。
- 改 `mcp_status`、`ListMCP` 的调用方或 MCP health 错误写入（`UpdateMCPHealth`）→ 同步核对本文 §5.20 与
  §8 的 MCP 状态可见性验收，任何新执行器绑定都必须先证明不会泄露未授权 server 的元数据。
- 改 `agents.enabled`、会话创建/turn、trigger 入队或 task role 解析 → 同步核对本文 §5.16 与 §8 的
  Agent 启停验收，避免只在一个入口检查。
- 改 `web_search` 启停逻辑（`webSearchFor`、`agents.web_search`、`WebSearchProxy`）→ 同步更新
  本文 §4.1、§4.4 与 §8 的边界说明。
- 新增 server-owned 工具时必须同时改 `hostTools()`、`SeedTool`/默认绑定（以及需要的 schema/描述装饰）→
  同步更新本文 §3.3、§4.4、§6.3，并确认没有 `tools` 行的透传路径不会把工具暴露给未授权 Agent。
- 改 `ToolResolve`、`AugmentTools` 或 `ListTools` 失败分支 → 同步核对本文 §5.21 与 §8 的 fail-closed
  验收；任何新的 host tool 都必须证明在目录读取失败时不可达。
- 改 `DropCoverageTools`、`SetCoverageEnabled`、`coverageOn` 或 domain 补注入规则 → 同步核对本文 §4.4、
  §5.22 与 §8 的 Coverage 开关验收；按开关裁剪的工具必须同时从 `ToolResolve` 补注入集合中排除。
- 改 `Scheduler.step()`、任一 `fire*` 函数、`*Since` 查询或 trigger 启停 API → 同步核对本文 §5.23 与
  §8 的触发器水位验收，确保零触发器时水位仍单调推进。
- 新增/修改后端能力或管理 API（task control、task credentials、agent visibility、finding status、
  export-jobs、task archive、scan schedule 等）→ 按 §3.5 重新判断是“该补的 Agent 工具”“需先补后端
  语义”还是“刻意 operator-only”，保持该表与代码一致。
- 建议为每个内置角色补“默认 DB 绑定 + AugmentTools + ToolResolve”后的最终工具集合断言，并直接对应
  §3.3 的清单。
