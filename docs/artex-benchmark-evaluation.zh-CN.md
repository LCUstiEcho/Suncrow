# ARTEX 三仓库提交评估与 Suncrow 借鉴建议

> 评估日期：2026-12-17
> Suncrow 评估基点：`f449481b`（`main`；初始上游基线为 BaaRai `8f2fd634`，2026-12-05）
> 外部仓库 HEAD：
> - RuoJi6/ARTEX：`c8a694f1`（2026-12-16）
> - BaaRai/ARTEX：`9c5069c6`（2026-12-17）
> - jiwoochris/artex-global：`06b36d72`（HEAD 日期 2026-11-19）
> 状态：Research / Reference
> 补正记录：2026-12-17 追加 Agent SDK（Norma）依赖线核对；此前版本遗漏了 Suncrow 与 BaaRai 的 Norma 版本差，详见 4.11。
> 范围：对三个仓库近几个月提交记录做主题归纳，并逐项对照 Suncrow 当前源码核实缺口。本文是静态代码评估，未运行三个上游项目或其测试，也不以 GitHub 热度作为工程结论依据。

## 1. 执行摘要

### 1.1 核心判断

这三个仓库不能按“同一个项目的普通 fork”来比较：

| 对象 | Git 关系 | 当前判断 |
| --- | --- | --- |
| RuoJi6/ARTEX vs jiwoochris/artex-global | 共享最早根提交 `0ef85614`（2026-07-26），在 `d0033724`（2026-10-03）之后分叉 | 同源分叉。RuoJi6 持续维护，近期重点是小而准的安全、沙箱、任务控制与目标质量问题；Global 基本停止核心演进，主要是本地化和防御检测资料 |
| BaaRai/ARTEX vs 前两者 | `git merge-base` 为空；BaaRai 的 ref 含多个根提交（最早为 2026-10-12） | 独立代码线，没有共同 Git 祖先。不能按普通 fork 的 ahead/behind 解释，也不能把 RuoJi6 的提交直接当成 BaaRai 的下游版本 |
| Suncrow vs BaaRai | Suncrow `NOTICE` 记录的初始导入基线为 `8f2fd634be17e58995043159813642654e3c22c5`（2026-12-05） | **2026-12-05 以前的大部分 BaaRai 能力已由 Suncrow 继承；真正需要优先筛选的是基线之后的增量，以及 Suncrow 自己尚未实现的能力** |

提交量不是重点，但能解释评估方向：

- **BaaRai/ARTEX 是最大的借鉴源**：从 Suncrow 基线 `8f2fd634` 到 `9c5069c6` 共有 883 个提交（含 merge；非 merge 564 个）。近期集中在被动流量分析、证据完整性、观察范围与信息增益停滞、覆盖前沿、LLM 传输可靠性和沙箱加固。
- **RuoJi6/ARTEX 适合借“小而准的工程修复”**：目标去重与质量约束、首步种子意图、`exhausted_reason`、worker 墙钟预算、LLM/MCP 侧安全加固等，改动集中、收益直接。
- **jiwoochris/artex-global 适合借原则，不适合整体迁移代码**：它在 2026-11 之后没有近期核心 agent 演进；可借的点主要是“输出语言与内部推理分离”和“文档/检测规则可执行、纳入 CI 门禁”。

**补正：Agent SDK（Norma）依赖线此前漏评。** Suncrow 实际生效的 SDK 不是 `go.mod` 的 `require` 行所写的 `v0.4.11`，而是 `replace` 指向的 `BaaRai/Norma v0.4.13`；BaaRai/ARTEX 已在 2026-12-14 升到 `v0.4.14`。虽然只差一个 patch，但包含 hook fail-closed、PreToolUse 顺序与重写输入二次校验、Skill 参数注入防护、LLM 响应体读取上限、NOA 窗口增长节奏修复，应列入 P0。RuoJi6（`v0.4.3`）和 Global（`v0.4.4`）使用的官方 Norma 反而更旧。

### 1.2 最值得立即落地的六项

1. **P0：将 Agent SDK 升级到 `BaaRai/Norma v0.4.14`**。Suncrow 当前有效版本是 `v0.4.13`，落后一个 patch；同步按 `86b46173` 调整 `guard/guard_test.go` 对 hook panic 的 fail-closed 期望，并补 OpenAI content chunk 兼容层（见 4.11）。
2. **P0：覆盖账本引用流量 ID 的任务归属校验**。Suncrow 目前只校验路线发现工件，没有校验 `no_issue_found` 证据里引用的 traffic ID 是否真实存在且属于当前任务。
3. **P0：目标/意图卫生 bundle**。包括 `set_goals` 去重、拒绝回显操作员目标、代码固定的目标质量规则、把种子意图改成“起始攻击面盘点”、持久化 `exhausted_reason`、向 worker 注入数值墙钟预算。
4. **P0：平台拒绝/预算语义的防伪造**。Suncrow 已有平台控制横幅和不可信边界，但缺少对这类“平台口吻”的统一规范化引用、harness 签发的拒绝归因，以及等待校验对 `target_response`/未验证事实的拒绝。
5. **P1：LLM 响应头超时与流空闲超时**。避免上游连接在响应头或 SSE 中间静默卡死，拖到整个任务墙钟预算耗尽。
6. **P1：被动流量信号与访问缺口分析**。只读扫描已录制流量，向 planner 提供零额外请求的 lead；随后再做 BOLA/blind diff/AI surface。

### 1.3 战略上最匹配 Suncrow 的方向

Suncrow 已经有两条图（资产图、探索图）、`coverage_ledger`、`capability_ledger`、`coldgraph`、`discovery_gate`、`prove_goal`，以及明确的“严格证据来源”约束。最匹配的不是另一个大而全的 agent 平台，而是 BaaRai 正在形成的这组能力：

- **结构化观察范围**：让“没发现”变成带有 host/path/method/actor/状态/未测试维度的证据，而不是一句泛化的否定结论；
- **信息增益停滞判断**：区分“重复方向”“host 连续零增益”“还有未解锁链/盲点”与“可以验证或收口”；
- **确定性被动流量分析**：把已经被动录到的 CORS、JWT、Cookie、secret、错误泄露、访问缺口、blind oracle、对象 ID 流、AI surface 转成 planner lead；
- **覆盖前沿**：把 `coverage_ledger` 从记录表推进为可按 cell 推进、可被 operator waiver 的 coverage mode。

这些方向都能接入 Suncrow 自己的类型、来源和审批体系，不需要引入外部大模型服务。

## 2. 评估方法与边界

- 使用完整 clone 的本地 Git 仓库，通过 `git rev-list`、`git shortlog -sne`、`git log --since/--until`、`git show` 和文件级源码审阅核实。
- 统计口径：表内“提交”为 `git rev-list --count <ref>` 的提交总数；“merge/非 merge”按 parent 数区分；月份按 commit date 所在月份统计；“Git 身份数”按 `git shortlog -sne` 的姓名+邮箱身份计，只用于说明参与面，不代表独立贡献者人数。
- 对 Suncrow 的判断以当前工作树源码为准，不以提交标题或文档声明为准。重点核对：`agent/`、`server/`、`db/`、`traffic/`、`evidence/`、`guard/`、`docs/` 与 `.github/workflows/ci.yml`。
- 本文没有执行三个上游仓库的测试或在线目标测试；没有把上游新增代码直接复制进 Suncrow。实际落地时须按 `docs/UPSTREAM.md` 做手动适配并记录上游 commit。

## 3. 三仓库提交画像

### 3.1 总表

| 仓库 / 跟踪 ref | HEAD | 关系 | 总提交 | merge / 非 merge | 月度提交（2026-07 至 2026-12） | 近期活跃度判断 |
| --- | --- | --- | ---: | ---: | --- | --- |
| RuoJi6/ARTEX `refs/remotes/ruoji6/main` | `c8a694f1` | 共享根 `0ef85614`；在 `d0033724` 后与 Global 分叉 | 870 | 181 / 689 | 7 月 11、8 月 263、9 月 176、10 月 243、11 月 95、12 月 82 | 活跃；近期提交小而集中，测试覆盖和发布节奏稳定，已到 `v0.3.41` 系列 |
| BaaRai/ARTEX `origin/main` | `9c5069c6` | 无共同祖先；含多个根提交 | 2453 | 926 / 1527 | 7–9 月 0、10 月 84、11 月 1145、12 月 1224 | 极高活跃；Suncrow 基线后 12 天新增 883 个提交（564 个非 merge） |
| jiwoochris/artex-global `refs/remotes/global/main` | `06b36d72` | 与 RuoJi6 共享根；分叉基线 `d0033724` | 801 | 64 / 737 | 7 月 11、8 月 263、9 月 176、10 月 343、11 月 8、12 月 0 | 基本停更；11 月后没有新的核心演进，主要是本地化、检测资料与发布工程 |

Git 身份数分别为：RuoJi6 31、BaaRai 191、Global 25。BaaRai 存在多个根提交，因此“总提交”“merge”统计不能用来推断其与另外两个仓库的代码先后关系。

### 3.2 RuoJi6/ARTEX：小步、高信号的任务控制与安全修复

近期重点主题：

| 主题 | 代表提交 | 价值 |
| --- | --- | --- |
| 目标拆解质量 | `471d3131`、`7880e482`、`fb2b525c` | 把目标质量规则固定为代码尾部；拒绝把操作员目标原样回显为目标；`set_goals` 幂等，避免重复目标阻塞完成 |
| 种子意图与预算语义 | `e6f57d77`、`67459a5f`、`19c70119` | 初始种子意图改为“先盘点攻击面”；持久化 intent 耗尽原因；向 worker 说明本次 run 的数值墙钟预算 |
| MCP 访问控制 | `0a0158a4` | 给 MCP server 增加来源 IP/CIDR allowlist、可信代理处理和 fail-closed 配置读取 |
| 沙箱与控制面加固 | `c8a694f1` | 修正 sandbox-to-host 逃逸链并加固控制面；其隔离架构与 Suncrow 不同，适合当作攻击面复核清单，不建议整包移植 |

观察：这一线的提交通常在几十到几百行范围内，说明问题和验收标准写得具体，适合 Suncrow 逐项吸收到现有模块。

### 3.3 BaaRai/ARTEX：从“能跑”走向“证据、规划、覆盖和隔离闭环”

Suncrow 基线 `8f2fd634` 之后，BaaRai 的高价值增量集中在五组：

| 主题组 | 代表提交 | 核心变化 |
| --- | --- | --- |
| 被动流量与证据闭环 | `665f2e38`、`9ffec0b8`、`2dc5dde2`、`f870da0a`、`595f7f6d`、`a84054ad` | 从已录制流量中提取被动信号、访问缺口、BOLA 候选、blind diff、AI surface、压缩 surface 与递归 JSON diff；并给覆盖账本增加 traffic ID 的真实性/任务归属校验 |
| 观察范围与信息增益 | `2269d7ba`、`4e0452a9`、`b315368b` | 结构化的 `observation_scope`、未测试维度、`unlocked_chains`、host 连续零增益、`pivot`/`pivot_surface`/`verify_or_close` 分级提示 |
| 覆盖任务模式与前沿 | `14028942`、`0fe62fc8`、`96005215`、`ff32d3df`、`859af48b` | `task_mode=coverage`、cell 级 coverage frontier、scope-safe seeding、actor 作用域不变量、operator waiver、风险类别别名规范化 |
| 可靠性与安全 | `921bdf9f`、`a05a4a73`、`90401284`、`a1f18af7`、`ee276d07` | LLM 响应头/流空闲超时；平台拒绝与预算横幅的规范化、签发归因和等待校验；Linux worker Landlock 策略 |
| 证据与可观测性 | `6a656487`、`5657ff32`、`b6d2c1b2` | `md-zip` 证据包离线校验与有界读取；可选 OTel GenAI span，默认不导出 prompt |

还有几项明显更大、更偏产品方向的投资：JEPA 世界模型 sidecar（`6d23ef6b`、`9c5069c6`）、异步 DNSLog OOB 归因与 planner 唤醒（`2afa6b3c`、`10b55e9e`）、Android/ADB/APK 能力（如 `786b6af0`、`f51cd1b1`、`42b20e8d`）、finding 状态修改工具（`067f2bb1`）。这些在本文中分别归入“只取架构原则”“有条件借鉴”“暂缓”。

观察：BaaRai 近期的大功能普遍不是只加 prompt，而是“确定性分析器 + 明确的数据边界 + 证据引用 + 上限/预算 + 测试”。这与 Suncrow 的严格 provenance 和运行边界高度契合。

### 3.4 jiwoochris/artex-global：本地化、检测资料和工程门禁

Global 的 `CHANGELOG.en.md` 明确写明它基于上游 0.3.15，核心 agent 功能没有大改。近期提交主要是：

- 认证与首次初始化加固：`bc722321`（setup token、默认 `127.0.0.1`、CORS allowlist、密码变更使旧会话失效等）；
- 默认英文与多语言：`1c0f109c`，以及后续西班牙语、日语支持；
- 测试与国际化一致性：`82eed5ad`（Vitest 单元测试 + i18n key 一致性检查）；
- 防御/检测资料：`detections/` 下的 Sigma、Suricata、ATT&CK Navigator、CSV/MISP indicators，以及对应的规则编译、匹配、一致性测试；
- 工程门禁：`scripts/check-doc-links.py` 校验相对链接和 GitHub 风格标题锚点，规则测试纳入 CI；
- 拦截失败向人工收敛：`6474ad6a`（rules 无法读取时 fail toward human）。

结论：**Global 的核心 agent、调度和图模型没有值得 Suncrow 优先吸收的近期演进**。它的认证加固已与 Suncrow 现有实现高度重合；真正可借的是 i18n 的解耦原则、文档/检测规则可验证并纳入 CI 的方法，而不是复制它的本地化数据和产品特定规则。

## 4. 代码级核实：建议与缺口

### 4.1 优先级总表

| 优先级 | 借鉴点 | 上游证据 | Suncrow 当前核实 | 结论 |
| --- | --- | --- | --- | --- |
| P0 | Agent SDK 升级到 `BaaRai/Norma v0.4.14` | BaaRai `fb9bb2d4`、`86b46173`；Norma `6065ce7`、`716bab4`、`36fb676`、`d6063ab`、`07c57b2`、`c349ca4` | Suncrow `go.mod` 的 `require` 写 `v0.4.11`，但 `replace` 实际指向 `BaaRai/Norma v0.4.13`（`go.sum` 也只有 v0.4.13）；`guard/guard_test.go` 仍期待 hook panic | 一个 patch 的确定性升级；同步调整测试并跑回归 |
| P0 | 覆盖账本校验 traffic ID 真实且属于当前任务 | BaaRai `9ffec0b8`：`agent/coverage_ledger.go`、`agent/finding_recorder.go`、`evidence/store.go` | `agent/coverage_ledger.go` 的 `recordCoverage` 只检查 `discovery_artifact`，没有 traffic 引用检查；`evidence/store.go:206` 只有全局 `TrafficExists`，没有任务归属校验 | 直接落地，成本低、证据完整性强 |
| P0 | 平台拒绝/预算口吻防伪造与等待来源校验 | BaaRai `a05a4a73`、`90401284`；`agent/platform_voice.go`、`db/planner_progress.go` | Suncrow 已有 `[Suncrow platform control, not target defense]` 横幅、`[Budget reached]` 文本和 untrusted boundary，但没有平台口吻规范化引用、签发归因；`db/planner_progress.go:217` 的等待校验仍接受任何 confirmed `blocked` fact，未拒绝 `target_response`/unverified | 高价值适配项；先做等待来源校验，再做完整规范化 |
| P0 | 目标/意图卫生 bundle | RuoJi6 `fb2b525c`、`7880e482`、`471d3131`、`e6f57d77`、`67459a5f`、`19c70119` | Suncrow `agent/tools.go:2367-2453` 只判空后插入，无去重/回显拒绝；`agent/goals.go` 只有 `goalsScopeTail`；`server/server.go:2693` 仍是“完成整个目标”的种子；`server/engine.go` 标记 exhausted 但不保存原因；worker 只有抽象预算描述 | 直接落地，拆成 6 个小提交或 2 个 bundle |
| P1 | OpenAI-compatible content chunk 列表兼容 | BaaRai `8acde562`：`agent/openai_content_compat.go`、`agent/provider.go` | Suncrow `agent/provider.go` 直接使用 Norma provider，无等价传输层；Norma 仍把 `content` 按字符串解码 | 若接入 Mistral 等返回 typed chunk 的 reasoning 模型，必须补流式/非流式归一化 |
| P1 | LLM 响应头超时 + 流空闲超时 | BaaRai `921bdf9f`：`agent/llm_timeout.go` | `agent/provider.go:660` 构造 transport 时未设置显式 response-header/stream-idle 超时；未发现对应 `llm_timeout` 模块 | 直接落地，重试/健康轮换前先把卡死连接分类出来 |
| P1 | 被动流量信号、访问缺口、BOLA/blind diff、AI surface | BaaRai `665f2e38`、`9ffec0b8`、`2dc5dde2`、`f870da0a`、`595f7f6d` | `traffic/` 只有捕获、回放、重写、证据、归档等文件；不存在 `signals.go`、`access_gaps.go`、`blind_diff.go`、`producer_consumer.go`、`ai_surface.go` | 最有战略价值；按“被动信号/访问缺口 → blind/BOLA/AI surface”分阶段落地 |
| P1 | 信息增益停滞、`observation_scope`、链式感知 | BaaRai `2269d7ba`、`4e0452a9`、`b315368b` | `agent/tools.go:51-108` 只有简单文本重复 + finding 的 `detectStagnation`；无 observation scope、unlocked chain、host 连续零增益；`docs/pentest-graph-evolution.zh-CN.md` 仍是设计提案 | 与 Suncrow 双图演进最匹配；先做 typed observation scope + gain-aware stagnation，再做 typed chain rules |
| P1 | coverage task mode + Active-SLAM frontier | BaaRai `14028942`、`ff32d3df`、`0fe62fc8`、`96005215`、`859af48b` | 已有 `coverage_ledger` 和 entry priority，但无 `coverage_frontier`、`task_mode`、waiver 和完成门控 | 做 MVP：只保留 scope-safe seeding、ledger 状态同步、planner 未覆盖 cell、operator waiver；默认 goal mode 不变 |
| P1 | MCP endpoint 来源 IP/CIDR allowlist | RuoJi6 `0a0158a4`：`server/mcp_server_access.go`、`server/mcp_server.go` | `/api/mcp/server` 复用会话 Bearer，具备只读/脱敏/审计，但无来源 allowlist；已有 `clientIP(r, s.trustedProxies)` 和 `SUNCROW_TRUSTED_PROXIES` 解析 | 小改动、直接的网络边界加固 |
| P2 | `traffic_surface` 压缩摘要 + 递归 JSON diff | BaaRai `a84054ad` | 有 traffic_search/traffic_get/evidence，无专用 surface summary 与递归 JSON diff | 与被动信号配合，降低 planner token |
| P2 | Linux worker Landlock 文件系统策略 | BaaRai `a1f18af7`、`ee276d07`：`landlock/`、`sandbox/landlock_policy.go`、`cmd/artex-exec-wrap` | Suncrow 已有只读 rootfs、cap drop、no-new-privileges、workspace-only mount、UID/task network 等更强组合，但没有 Landlock 细粒度策略 | 可选纵深；先评估内核/镜像兼容与降级策略 |
| P2 | 可选 OTel GenAI span | BaaRai `b6d2c1b2`：`llmrec/otel.go`、`telemetry/genai.go` | 有 `llmrec` 本地记录/上下文遥测，但没有 OTLP GenAI exporter | 运维可选；必须默认不导出 prompt/secret |
| P2 | 导出 finding 证据包离线校验 | BaaRai `6a656487`、`5657ff32`：`cmd/artex-evidence-verify`、`evidence/exportverify` | `evidence/store.go` 读写时校验 SHA-256；`cmd/suncrow-archive-check` 只是 S3 上传/下载自检，不是 findings 导出包校验器 | 证据链增强；注意“完整性通过”不等于“未漏报、真实性已证、结论正确” |
| P2 | 可选 finding 状态工具 + 内置审批 | BaaRai `067f2bb1` | finding 状态目前主要由 UI/API 修改，agent 未开放改状态 | 如未来允许自动 triage，必须走不可绕过审批；现在非刚需 |
| P2 | 输出语言与内部推理语言解耦 | Global i18n 提交与 `CHANGELOG.en.md` | 有多语言 UI、`finding_report_zh.go`、i18n 检查，但 `agent/promptcatalog.go:98,139`、`agent/retester.go:15`、`agent/mainagent.go:100` 仍有固定英文回复；未发现统一 code-owned 输出语言指令 | 低风险产品原则；只约束用户可见输出，不改内部推理与证据原文 |
| P2 | 文档相对链接/锚点门禁 | Global `scripts/check-doc-links.py`、docs CI | Suncrow 有 `web/scripts/check-i18n.mjs` 和前端 markdown 单测，但未发现 docs 链接/锚点校验 | 低成本质量项，适合当前中英文文档较多的仓库 |
| P2 / 未来 | 攻防检测规则包（Sigma/Suricata/ATT&CK/IoC） | Global `detections/`、8 套检测测试 | Suncrow 有 `knowledge/` 的 ATT&CK/CWE/WSTG，但没有检测规则包与匹配测试 | 若扩展到紫队/防御交付再做，不复制 Global 的产品特定规则 |
| Research | JEPA 世界模型 sidecar 的设计原则 | BaaRai `6d23ef6b`、`9c5069c6` | 当前无 ML sidecar；不建议现在接入模型 | 只借“off/shadow/active、无秘密、可 fail-open、只做 advisory、隔离 sidecar、模型永不成为证据”的原则 |
| Research | 异步 DNSLog OOB 归因与 planner 唤醒 | BaaRai `2afa6b3c`、`10b55e9e` | 未发现 DNSLog 回调平台子系统 | 若完善 SSRF/RCE/blind OOB 证据链，这是强候选；需独立基础设施与归因信任模型 |
| 暂缓 | Android/ADB/APK 能力 | BaaRai `42b20e8d`、`786b6af0`、`f51cd1b1` 等 | 与当前 web/内网/云渗透主线偏离较大 | 当前不建议吸收，避免把资源摊薄到大工程 |

### 4.2 P0：覆盖账本必须校验引用 traffic ID 的当前任务归属

**上游做法（BaaRai `9ffec0b8`）**

- `agent/coverage_ledger.go` 的 `recordCoverage` 在 `outcome == no_issue_found` 时，先对最终 evidence 文本中的所有 distinct traffic ID 做 `checkCitedTraffic`，校验在创建 exploration fact 和写 ledger/history 之前完成。
- `agent/finding_recorder.go` 暴露 `TaskTrafficCaptureChecker`；`evidence/store.go` 增加 `TrafficExistsForTask(ctx, taskID, trafficID)`。存在性查询要求流量属于该任务，不存在、跨任务、或查询失败均拒绝；这是 fail-closed。
- 注意其实现使用 traffic ID 格式正则提取，这是上游自己的存储格式假设。Suncrow 若要适配，应优先复用自身 capture store 的 ID 语法或存储查询，而不是盲目复制正则。

**Suncrow 当前事实**

- `agent/coverage_ledger.go` 的 `recordCoverage` 只校验 `discovery_artifact`（尤其是 route discovery 的 completeness artifact），随后直接 `t.as.RecordCoverage(t.taskID, e)`；没有对 `e.Evidence` 里的 traffic ID 做任何存在性或归属校验。
- `evidence/store.go:206` 的 `TrafficExists` 最终调用 `ExchangeExists`，只确认实时 capture 中有这个 exchange；没有 `taskID` 参数，也没有跨任务拒绝语义。
- Suncrow 的 `prove_goal` 已经有比较严格的 finding traffic binding 校验，但这和 `record_coverage(no_issue_found)` 是两条不同路径。攻击者或其他任务产生的 traffic ID 仍可能被写进负向覆盖证据，从而让一个并未测试的 cell 被误读为已覆盖。

**建议**

1. 在 `record_coverage` 写入前校验 evidence 中引用的所有 traffic ID；先实现 `TrafficExistsForTask` 或等价的 task-owned capture 查询。
2. 校验覆盖所有会产生“关闭覆盖 cell”语义的 outcome，至少包括 `no_issue_found`，并明确 `ruled_out`/`not_applicable` 是否也需要 evidence 引用检查。
3. 任何 capture store 不可用、任务不匹配、查询错误均拒绝并返回可理解的错误；不要静默降级为“记录成功”。
4. 增加四组测试：当前任务真实流量通过；不存在 ID 拒绝；跨任务 ID 拒绝；capture store 错误拒绝；并验证拒绝时不写 fact、不写 ledger/history、不改变 coverage 状态。

### 4.3 P0：平台拒绝/预算口吻的防伪造与等待校验

**为什么重要**

Suncrow 已经投入不少精力做 untrusted boundary 和 fact provenance，但“平台口吻”是另一类特殊注入：目标页面可以打印 `[Suncrow platform control, not target defense]`、`Blocked by hook:`、`[Budget reached]` 等看似系统消息的文本。即使模型在安全指令上知道这是数据，只要这些文本进入事实摘要、worker derived text 或 planner overview，仍可能被误当成平台真的阻止了任务，导致 planner 提前停止、等待或错误收口。

**上游做法（BaaRai `a05a4a73`、`90401284`）**

- `agent/platform_voice.go` 对平台口吻做 Unicode/不可见字符、Markdown、全角/同形字符等规范化，然后对派生文本中的伪造标记降级为 quoted text，而不是保留原样；
- 由 harness 为真实 hook refusal / WebFetch platform control 记录强归属元数据；事实引用某个拒绝时，必须与平台实际对该 intent 签发过的 refusal 匹配；无法匹配则按 target content 处理并降级；
- `db/planner_progress.go` 的 `ValidatePlanningWait` 明确拒绝 `source=target_response`、provenance unverified、包含被引用的平台口吻/planner 控制指令的 blocked fact；只有真实、已确认、带 evidence 和 revisit condition 的阻塞事实才能作为等待前提。

**Suncrow 当前事实**

- Suncrow 已经会生成两类平台提示：`guard/guard.go:378,394` 输出 `[Suncrow platform control, not target defense] ...`，`agent/budget.go:410,414` 输出 `[Budget reached] ...`。
- Suncrow 已有 untrusted output boundary 和 data envelope（例如 `agent/data_envelope.go` 及 p43 相关对抗测试），这能阻止模型把目标文本当成指令，但不等于“平台签发拒绝的强归因”。
- 搜索 Suncrow 当前源码未发现对应的平台口吻规范化引用器、hook refusal 签发记录匹配或 `quoteHookRefusals` 等价实现。
- `db/planner_progress.go:173-222` 中，`KindFact` 分支仍是：
  `state == "confirmed" && p.Outcome == "blocked" && Revisit != "" && Evidence != ""` 即可；
  虽然结构体解析了 `Source`/`Provenance`，当前分支没有用它们拒绝 `target_response` 或 `unverified`。这与 `prove_goal` 对 `target_response` 的严格拒绝不一致。

**建议**

1. **先修等待校验**：`report_planning_wait` 的 prerequisite 校验必须拒绝 `target_response` 和 unverified provenance 的 blocked fact，并检查 evidence/revisit 里的已引用平台拒绝文本；这是最小且高确定性的修复。
2. **再做平台口吻规范化**：在 data envelope、planner overview、worker output 派生和 fact 摘要进入 planner 前，统一把伪造的平台横幅降级为明确引用；规则限定在 Suncrow 自己的代码固定 banner 上，避免过宽的自然语言匹配。
3. **harness 签发归因**：`guard`/`intercept` 拒绝和 `WebFetch` 平台控制产生结果时记录只增不改的 refusal 记录；有因由的引用必须与已签发原因匹配。
4. 测试必须覆盖零宽字符、全角括号、Markdown 粗体、同形字符、真实 guard refusal 不应被误伤、真实 WebFetch 平台控制仍可等待等边界。
5. 这一项改动可能比表面大：上游仅 `platform_voice.go` 就有 700 行级逻辑和大量测试。建议 Suncrow 分两步走，避免为了“防伪造”引入过度复杂的全局文本改写。

### 4.4 P0：目标与意图卫生 bundle

这组改动来自 RuoJi6/ARTEX，六项相互关联，单独做任何一项都有收益，合在一起能明显降低“任务看起来在跑、其实目标无法收口”的概率。

| 改动 | 上游证据 | Suncrow 现状 | 预期收益 |
| --- | --- | --- | --- |
| 目标质量规则固定在代码尾部 | `471d3131` `agent/goals.go` `goalsQualityTail` | `agent/goals.go` 只有 `goalsScopeTail`，质量规则在可编辑 body 中，容易被改掉 | 防止“拆解完成”之类 meta goal、不可核验目标、原样复述目标 |
| 拒绝目标/描述原文回显 | `7880e482` `agent/tools.go` 规范化后与 operator goal/description 比较 | `agent/tools.go:2367-2387` 只检查非空 | 避免重复节点和必须逐个证明同一目标 |
| `set_goals` 幂等 | `fb2b525c` 按规范化文本复用已存在 goal，批量内重复也折叠 | `set_goals` 每次 `AddNode`，无去重 | 防止重复目标阻塞任务完成，减少图噪声 |
| 种子意图改成“起始盘点” | `e6f57d77` `seedFirstIntent` 首步为攻击面盘点，目标仅作参考 | `server/server.go:2688-2703` 仍是“完成任务目标：...（任务：...）” | 避免一个 worker 同时探测所有东西、记录很少、最终没有 finding |
| 持久化耗尽原因 | `67459a5f` `exhausted_reason=max_turns|timeout|task_settling` 并给 planner 看 | `server/engine.go:1631-1688` 只设 `exhausted`，未保存原因；未发现 `exhausted_reason` | planner 能区分“方向试了但预算不够”“撞步数上限”和“任务收尾截断”，从而选择换角度而不是重复或误判 |
| worker 注入数值墙钟预算 | `19c70119` `workerBudgetBlock` 注入本次 run 秒数 | `agent/worker.go:305` 只有抽象预算纪律；`agent/taskclock.go` 的 `remaining_seconds` 主要给 planner，worker 构造 `MaxDuration` 但未在 prompt 中看到相同数值 | 让 worker 在工具调用前按剩余时间选择更小任务，减少“跑到一半没写回” |

实施顺序建议：

1. 先做 `set_goals` 规范化去重 + 拒绝 operator goal/description 回显 + 批量内去重。注意保持 `vulnclass` 语义：文本相同但 `vulnclass` 不同时，需要明确是复用还是新建；建议先以规范化文本为主并记录冲突。
2. 修改 `seedFirstIntent`：给出一个具体的第一步（识别目标 host、盘点生存面/端口/入口并写入事实），把总目标放进 clearly marked 的参考上下文。
3. 在 `engine.go` 的 `exhausted` 分支写入 `exhausted_reason`，并让 `graph_overview` 暴露给 planner。
4. 再补 `goalsQualityTail` 和 worker budget block。
5. 测试重点：大小写/空白重复、批次重复、goal 与 description 完全相同、已有 task 老数据仍可读取、重复 goal 不阻止收口、`exhausted_reason` 可从 overview 看到、worker prompt 含具体秒数。

### 4.5 P1：LLM 响应头超时与流空闲超时

**问题**

Suncrow 当前 provider 的 HTTP client 由 `agent/provider.go:660-679` 创建，克隆 `http.DefaultTransport` 后包上 quota-aware transport，但没有显式配置 LLM response header timeout 或 stream idle timeout。若上游网关在响应头前卡住，或在 SSE 流中间完全无数据，agent 只能在整次 run 的 `MaxDuration` 到期时被结算；这会占用 worker/planner 的时间预算，并让其他可用 profile 得不到及时轮换。

**上游做法（BaaRai `921bdf9f`）**

- `agent/llm_timeout.go` 定义默认 5 分钟响应头超时、3 分钟流空闲超时、30 秒 dial、10 秒 TLS handshake；环境变量无效或非正数时回退到默认值，并设最大上限；
- `llmTimeoutTransport` 在 RoundTrip 外层等待 headers，并用 `idleTimeoutReadCloser` 包裹响应体；每次成功 `Read` 重置空闲计时器，因此正常的长流不会被误杀；
- 错误被分类为 `ErrLLMResponseHeaderTimeout` / `ErrLLMStreamIdleTimeout`，交给现有重试/健康记录逻辑。

**建议**

1. 在 Suncrow 中增加独立的 `agent/llm_timeout.go`（或等价模块），使用 `SUNCROW_LLM_*` 命名，默认值不硬编码为极短，允许部署覆盖；
2. 不要设置“整个请求固定超时”，否则会切断本来持续活跃的长推理流；只限制“响应头前”和“两次 chunk 之间”的空窗；
3. 超时 wrapper 要位于 retry/quota transport 外层或正确包裹其响应体，保证底层阻塞可以被 context 取消，同时不破坏代理、TLS、quota 计数和重试；
4. 测试覆盖：响应头永不返回、响应头后每 100ms 持续 chunk 的长流不被误杀、流中途静默超时、调用方自行取消优先、`Close` 幂等、不遗留 goroutine/timer；
5. 将新错误接入现有 provider 健康/重试逻辑，而不是直接当任务失败。

### 4.6 P1：被动流量分析簇（最值得做的方法论增量）

这是 BaaRai 近期与 Suncrow 现有能力最互补、也最有渗透方法论价值的一组能力。共同特征是：**只读已录制流量、不发新请求、结果受 scope 与预算限制、输出的是 lead 而不是 finding**。

#### 4.6.1 确定性 passive signals（`665f2e38`）

- 上游 `traffic/signals.go`：`SignalsWithOptions` 只读扫描已录制的 HTTP exchange，按 host 的最新 rowid/count 缓存；检测 CORS 配置错误、弱 JWT、Cookie 安全属性、source map、secret leak、错误泄露、参数反射等；
- `server/passive_signals.go`：只扫描任务显式声明的 scope host（最多 16 个），总预算 2 秒、每 host 有时间片；只把 high/medium 信号交给 planner；
- `agent/passive_signals.go`：planner 只显示新出现或严重度升级的 lead；轮次失败/重试时未确认的 lead 会重新显示；结果放进 untrusted data envelope，并做路径/密钥脱敏。

Suncrow 现状：`traffic/` 无 `signals.go`；现有 traffic 搜索/读取/证据工具不会自动把“已捕获流量中有强信号”推给 planner。因此 planner 往往要重新 `traffic_search` 或从大段原始 flow 中找线索，既耗 token 又容易漏。

落地建议：

- 仅扫描任务**已批准/显式声明**的 scope host，不扫 `auto` 或目标响应自动扩出来的 host；
- 继承 Suncrow 的 untrusted envelope、脱敏和 evidence sample ID；每条 signal 必须带 host、route template、rule id、severity、sample traffic ID、limitations；
- 先做高置信度规则：CORS 实际恶意源反射、JWT 算法/验证缺陷、Cookie 缺失/冲突属性、明显 secret/source map 暴露、错误堆栈；不要一开始照搬 1400 行关键词匹配；
- planner 用“new or upgraded signal”去重，失败轮次重显，设置每轮显示上限；
- 用 `record_coverage`/`add_intent` 的现有流程要求验证，不能因 passive signal 直接 `report_finding`。

#### 4.6.2 访问缺口与身份重建（`9ffec0b8`）

- `traffic/access_gaps.go` 从已录制的 Authorization、`X-API-Key`、JWT subject、session cookie、登录/登出前后关系重建“近似身份”；
- 身份只展示 opaque label/hash，不暴露密码、token 或 cookie；
- 输出 `refused_only`（路由只见过某身份被拒，可能还有未尝试身份）和 `single_identity`（对象类路由只见过一个已认证身份成功）；
- 扫描不完整时不产生“从未请求过”的绝对结论。

这正好补 Suncrow 的“负结论不能夸大”问题：现在 `record_coverage` 可以记录某 surface/risk_area 的 `no_issue_found`，但系统不会自动指出“这个对象路由只测过一个账号”或“只有被拒身份、从未见过成功身份”。建议与 coverage ledger 结合：访问缺口 lead 可以作为 `needs_follow_up` 的依据，但不自动关闭任何 cell。

#### 4.6.3 blind diff、BOLA 与 AI surface（`2dc5dde2`、`595f7f6d`、`f870da0a`）

- `traffic/blind_diff.go`：比较已捕获的 baseline/probe/false 三组响应，检查 status、长度、HTML/JSON 结构 hash、token Jaccard 相似度、去抖动后的时延中位数、反射上下文和 canary；响应体不完整时跳过 boolean oracle，避免误报；
- `traffic/producer_consumer.go`：从 2xx 响应（含 Location header）提取对象 ID，再追踪后续请求中消费这些 ID 的路径/query/body；用 opaque actor fingerprint 统计 `cross_actor_2xx_overlap`、`cross_actor_untested`、`producer_consumer_same_actor` 候选；
- `traffic/ai_surface.go`：从 URL、JSON 键、SSE 事件、MCP header/RPC 方法识别 LLM chat/completions、RAG、agent tool、MCP 端点；只返回模型名、工具名、状态码、认证 header 名称和有限测试向量，不返回 prompt/secret/body 文本。

建议分阶段实现：

1. Phase A：passive signals + access gaps（零网络请求、规则简单、与现有 capture 直接对接）；
2. Phase B：blind diff 与 producer-consumer 对象流（需要稳定的 `duration_ms`、响应结构 hash、请求/响应提取器）；
3. Phase C：AI surface + `traffic_surface` 压缩摘要/递归 JSON diff，控制 planner 上下文膨胀；
4. 所有分析器都只产出 lead，要求 agent 后续用正常工具验证，且结果永不自动变成 finding/prove_goal 证据。

### 4.7 P1：信息增益停滞、观察盲点与链式感知

**Suncrow 当前实现**

- `agent/tools.go:51-108` 的 `detectStagnation` 只按 `normalizeDirection(summary)` 统计重复方向；重复至少 3 次且首次之后没有任何 finding 时发出警告；
- `agent/tools.go:674-678` 的提示只告诉 planner “别再重复，换方向或基于现有证据判断目标”，没有 host 级、capability/fact 级、链式前提或观察盲点信息；
- 没有 `observation_scope`、`unlocked_chains`、`untested_dimensions` 或 host 连续零增益字段。

**上游做法（`2269d7ba`、`4e0452a9`、`b315368b`）**

- `record_fact` 支持结构化 `observation_scope`：host/path/method/actor/status/outcome/`untested_dimensions`/`unscoped_negative`；planner 能看到哪些维度尚未测试，避免把“只测了一个身份/一个方法得到的否定”扩写成整体排除；
- `perceiveUnlockedChains` 从事实、finding、已验证 capability 和凭据元数据（只取 domain+username，不读取密码）推导 `precondition -> unlocked next hop`，过滤 negative/blocked/incomplete/inferred、未验证的 `target_response`、非活跃节点，并抑制已被 open intent 覆盖的链；输出上限 6；
- `detectInfoGainStagnation` 的行动分级：
  - `pivot`：某方向重复 ≥3 次，且期间没有新的 finding、已验证 capability 或同 host 已验证 fact；
  - `pivot_surface`：某 host 连续 ≥8 次零增益，但还有 unlocked chain、开放观察盲点或 active intent；
  - `verify_or_close`：仅当该 host 没有 unlocked chain、没有开放盲点、没有 open/running/paused intent，且 overview 未截断/读取成功时才出现。
- 只要 overview 查询失败/被截断，或有活跃 intent/盲点/链，绝不发 `verify_or_close`，只能提示换方向或继续验证。

**为什么值得借鉴**

这比“重复 3 次就警告”的启发式更符合真实渗透流程：

- 盲注/多步验证在没有 finding 前会持续产生事实，不能当成无意义重复；
- 同一方向反复试但没有任何新 fact/capability 才应升级提醒；
- 有尚未利用的漏洞链或未测试维度时，planner 不能误以为可以收口。

**Suncrow 适配方式**

1. 先加入 typed `observation_scope` 与 planner 的 untested dimension 展示；现有 `record_fact` 渠道、`capability_ledger`、`coldgraph` 都有可复用基础；
2. 把 `detectStagnation` 升级为 `detectInfoGainStagnation`：至少区分 finding、verified capability、same-host verified fact 的增益，并加入 host 连续零增益 streak；
3. 不要直接复制 1247 行基于关键词的 `chain_perceptor.go`；按 Suncrow 已有 capability/fact 类型实现少量高置信度规则（如已验证能力 → 未满足前置条件、已验证 SSRF → 内网 pivot、已验证多账号 → 对象访问矩阵），每条规则输出 prerequisites、next step、evidence IDs 和 provenance 约束；
4. 与 `docs/pentest-graph-evolution.zh-CN.md` 的“能力语义、前提、时效失效、路径投影”保持一致，先做平面规则和类型化证据，不引入模型。

### 4.8 P1：coverage mode 与覆盖前沿

**上游实现**

- `14028942`：区分 `task_mode=goal`（默认）与 `task_mode=coverage`；
- `db/coverage_frontier.go` 维护 `(task_id, surface, risk_area, actor, state)` cell；state 含 `untested`、`running`、`verified_clean`、`vulnerable`、`waived`、`out_of_scope`；限制 32 个风险类和 2000 个 cell；
- `record_coverage` 事务内同步 frontier cell；coverage mode 中，只要还有未覆盖 cell，`prove_goal`/goal completion 被阻止，除非 operator waiver（必须有理由）或预算/超时结算；
- 后续提交补充了 scope-safe seeding（`ff32d3df`）、actor-scoped invariant 与 running 状态（`0fe62fc8`）、批量 seeding 与索引（`96005215`）、风险类别别名规范化（`859af48b`）。

**Suncrow 当前事实**

- 已有 `coverage_ledger`（`db/schema.sql:1678` 起）、agent 侧 `record_coverage`、`coverage_ledger` 的 gap/completeness 计算，以及近期的 asset entry priority；
- 没有 `coverage_frontier` 表、没有 `task_mode`、没有 waiver API，也没有 coverage mode 对任务完成的门控。Entry priority 是“先看哪个入口”，coverage frontier 是“哪些 surface × risk class 还没覆盖”，两者互补。

**建议 MVP**

- 不一次性搬完整 BaaRai 模型；先做：
  1. `task_mode`（默认 `goal`，可选 `coverage`）；
  2. 从**已获操作员批准的 task scope 资产**生成 cell，严禁把目标响应自动产生的 `auto` scope 扩成 frontier；
  3. `record_coverage` 事务同步对应 cell 状态；
  4. planner 显示 top-N uncovered cell（放入 untrusted envelope）；
  5. coverage mode 下的完成门控 + operator waiver（理由必填、审计记录）；budget/timeout 仍可按既有逻辑结算；
- 用别名规范化解决 `sqli`/`SQL injection`、`idor`/`bola` 等重复 cell 问题；
- 先不加 device-required/Android 维度；等基础 cell 和审计闭环稳定后再扩展。

### 4.9 P1：MCP endpoint 来源 allowlist

**上游做法（RuoJi6 `0a0158a4`）**

- `server/mcp_server_access.go` 在 token 校验前做 IP/CIDR allowlist；
- 配置读取/解析失败时返回 503 fail-closed；
- 仅当 TCP peer 是可信代理时才解析 `X-Forwarded-For`，取最右侧非 trusted proxy 的 hop；
- 审计记录使用解析后的真实 client IP。

**Suncrow 当前事实**

- `server/mcp_server.go:26` 定义 `mcpServerPath = "/api/mcp/server"`；该 endpoint 是 stateless、read-only，复用控制台 Bearer session，具备 masked/truncated 输出和 `mcp.tool.call` 审计；
- 没有来源 IP/CIDR allowlist；
- 已有 `server/login_limit.go:324` 的 `clientIP(r, s.trustedProxies)` 和 `SUNCROW_TRUSTED_PROXIES` 解析；`server/mcp_server.go:932` 的审计已经使用 `clientIP`。

**建议**

1. 增加 `SUNCROW_MCP_ALLOWED_CIDRS`（或等价配置）：未配置时保留当前兼容行为；配置后只允许命中来源；
2. 解析错误或配置不可读时 fail-closed，返回明确错误；
3. 使用现有 `clientIP`/`trustedProxies`，绝不能在未受信 peer 上直接信任 `X-Forwarded-For`；
4. 将 allowlist 检查放在认证/昂贵的 session 验证之前更理想；若 Suncrow 路由层把 `/api/mcp/server` 统一挂在 auth middleware 下，至少在 handler 入口做，并评估是否抽取 pre-auth wrapper；
5. 不复制 RuoJi6 的专用 API token 体系除非 Suncrow 也决定提供长期 MCP Token。当前继续用低权限会话 Bearer + 来源限制，改动更小。

### 4.10 P2：traffic_surface、Landlock、OTel、离线证据校验等

#### traffic_surface 与递归 JSON diff（`a84054ad`）

上游新增只读 `traffic_surface`：按 host/route 汇总已录制流量中的 method、status、content-type、参数、响应形状等，并让 `identity_diff` 对 JSON 做递归结构 diff。Suncrow 现有 `traffic_search`/`traffic_get` 更偏原始查询与展示；一旦被动信号增多，需要压缩摘要控制 planner token。建议在 passive signals/access gaps 后实现，所有自由文本仍走 untrusted envelope 与脱敏。

#### Landlock（`a1f18af7`、`ee276d07`）

上游 `landlock/`、`sandbox/landlock_policy.go`、`cmd/artex-exec-wrap` 为 Linux worker 及后代增加内核级文件系统 allowlist，策略区分 Read/Write/Execute，并接入 Docker 与 Kubernetes；`ARTEX_LANDLOCK` 有 `off`、`enforce`（不可用时警告继续）、`required`（不可用 fail-closed）。Suncrow 已有只读 rootfs、cap drop ALL、no-new-privileges、仅挂载 workspace、UID 10001、per-task network 等隔离组合。Landlock 是额外纵深，不是当前最紧迫的缺口；若做，需明确在旧内核/非 Linux/本地降级路径上的行为，避免因默认 `required` 让部署不可用。

#### OTel GenAI（`b6d2c1b2`）

上游仅在配置 OTLP endpoint 时生成 `chat {model}` span，记录 provider/model/token usage/cache/finish reason/role/task id；默认不导出内容，prompt 永不导出，输出需显式 capture 开关，并支持禁用。Suncrow 有 `llmrec` 本地使用记录/上下文遥测，但没有等价的 OTLP exporter。若 Suncrow 要接入企业观测平台，可独立实现，并沿用“默认无内容、默认无 prompt、显式 opt-in、secret 不进入 span attribute”的边界。

#### 离线证据包校验（`6a656487`、`5657ff32`）

上游 `cmd/artex-evidence-verify` 只读 `md-zip` 文件、不解压到磁盘，校验可选的外部 SHA-256 pin、ZIP 整体完整性、每个 binding 的 manifest、文件 hash 和大小；对 ZIP 条目数、展开大小、manifest 大小设置上限（`5657ff32`）。Suncrow 的 `evidence/store.go` 在读写时校验 SHA-256，`cmd/suncrow-archive-check` 则是 S3 对象存储自检，所以两者不能替代“收到导出包后离线验证”。若增加该工具，结果必须写清楚：通过只证明现有 binding 一致，不证明没有漏掉 finding、不证明来源真实、不证明漏洞结论正确。

#### finding 状态工具 + 内置审批（`067f2bb1`）

上游把 `set_finding_status` 作为需要人工审批的内置工具，普通 allow rule、Turbo、target-only guard 不能绕过，deny rule 仍优先。Suncrow 当前 finding 状态主要由 UI/API 修改；目前没有让 agent 自动改状态的强需求。若未来开放自动 triage，必须复用不可绕过的审批与审计，不能与普通持久化工具混为一谈。

### 4.11 P0/P1：Agent SDK（Norma）版本线与 OpenAI 兼容补丁（补正）

#### 4.11.1 实际生效版本

| 对象 | `go.mod` 关键声明 | 实际生效 SDK | 判断 |
| --- | --- | --- | --- |
| Suncrow | `require github.com/Autumn-27/norma v0.4.11`；`replace github.com/Autumn-27/norma => github.com/BaaRai/Norma v0.4.13` | `BaaRai/Norma v0.4.13`（`go.sum` 只有 v0.4.13 哈希） | 比 BaaRai 当前少一个 patch |
| BaaRai/ARTEX | `require ... v0.4.11`；`replace ... => github.com/BaaRai/Norma v0.4.14`（`fb9bb2d4`，2026-12-14） | `BaaRai/Norma v0.4.14` | 当前对比基线 |
| RuoJi6/ARTEX | `require ... v0.4.3`，无 `replace` | 官方 `Autumn-27/norma v0.4.3` | 明显更旧，不是 Suncrow 的升级来源 |
| jiwoochris/artex-global | `require ... v0.4.4`，无 `replace` | 官方 `Autumn-27/norma v0.4.4` | 更旧；核心 agent 已基本停更 |

不能把 `require github.com/Autumn-27/norma v0.4.11` 当作 Suncrow 的真实 SDK 版本：Go modules 的 `replace` 会把它重定向到 `github.com/BaaRai/Norma v0.4.13`，实际编译和 `go.sum` 证据都以 BaaRai 的 tag 为准。BaaRai/ARTEX 也使用同样的 `require` + `replace` 结构，只是 `replace` 已升到 `v0.4.14`。

#### 4.11.2 `v0.4.13` → `v0.4.14` 的关键提交

`v0.4.13..v0.4.14` 共 23 个文件改动（+753/-70），与 Suncrow 相关的部分如下：

| Norma 提交 | 改动 | 对 Suncrow 的判断 |
| --- | --- | --- |
| `6065ce7` | PreToolUse hook 链改为 fail-closed：按注册顺序传递 `UpdatedInput`，未知 `Decision`、无效 JSON 重写或 hook panic 都阻断调用 | Suncrow `guard` 只注册单个 PreToolUse hook 且返回值规范，正常路径不变；hook panic 从进程恐慌变为阻断调用，更安全。需要调整 `guard/guard_test.go` 的 panic 期望 |
| `716bab4` | PreToolUse 提前到 schema 校验前执行；审批回调或 tool `CheckPermissions` 返回的重写输入重新做 schema 校验与 hard-deny 校验 | Suncrow 所有 agent 会话使用 `PermissionMode: ModeBypass`，且当前没有 `UpdatedInput` 生产点，静态看无直接破坏；但 guard 现在会看到未经 schema 校验的原始输入，升级后需跑 guard/intercept/harness 回归 |
| `36fb676` | skill 的调用方 `args` 改为 JSON 字符串引用，避免模型输入伪造标题或指令块进入特权 guidance 消息 | Suncrow `server/assembly.go` 直接装配 Norma `skill.Registry.Tool()`，直接受益 |
| `d6063ab` | 非流式成功响应体限制 64 MiB、错误响应体限制 1 MiB，超限返回错误而不是截断解析 | Suncrow 使用 Norma provider；可阻止异常或恶意网关耗尽进程内存 |
| `07c57b2` | 任务通知经 `RenderNotifications` 纳入 untrusted 边界，覆盖 harness 注入和 agentcore 预注入两处 | Suncrow 默认开启 untrusted boundary；沙箱必需或无 shell 的会话禁用 background tasks，但本地无沙箱且带 shell 的会话仍可能使用，因此属于纵深修复 |
| `c349ca4` | NOA `DefaultConfig` 的 growth pacing 改为窗口的 40%（限制在 10k–50k），不再把 Floor 与 Cap 都写死为 50k | Suncrow `agent/noa.go` 接入实验性 NOA（默认关闭）；开启 NOA 且窗口不是 200k 时节奏更合理 |
| `d14bb97` | 增加请求级 `CompletionRequest.PromptCacheKey`（写入 OpenAI Chat/Responses 请求）和 `ResolvedBaseURL()` | Suncrow 目前用自定义 `SessionHeaderKey` + `transcript.WithSessionID` 做会话粘性/缓存头，未设置 `PromptCacheKey`；Norma 也没有在 agentcore 自动填充该字段，属于需要 host 适配的 P2 选项 |

#### 4.11.3 升级时的确定性兼容变化

- `guard/guard_test.go` 的 control 分支当前显式期待 `PreToolUse` panic（`recover() == nil` 即失败）。在 `v0.4.14` 中，hook panic 会被恢复并返回 `block=true`、消息 `a PreToolUse hook failed; the call was blocked`；升级时应参照 BaaRai `86b46173` 把断言改为期待 fail-closed block。这不是生产 guard 回归，而是测试契约随 SDK 安全语义更新。
- Suncrow 需要更新 `go.mod` 的 `replace` 以及 `go.sum` 中 BaaRai/Norma 的哈希。由于当前工作区 `go.mod`/`go.sum` 已有无关未提交改动，且本轮核对环境未找到 Go 工具链，本文只做文档补正和升级方案，不把依赖改动混入本次文档提交；实际升级应在独立提交中完成并跑 Go 回归。

#### 4.11.4 另一个 SDK 兼容缺口：OpenAI content chunk 列表

BaaRai 在 `8acde562`（2026-12-16，已包含在 `9c5069c6`）新增 `agent/openai_content_compat.go`，并在 `Config.NewProvider` 对 `llm.FormatOpenAI` 挂载 `openAIContentCompatTransport`：

- OpenAI-compatible reasoning 模型（如 Mistral Large 4）会把非流式 `choices[].message.content` 或流式 `choices[].delta.content` 返回为 typed chunk 数组，而不是字符串；
- Norma `v0.4.13` 和 `v0.4.14` 的 `parseOpenAIResponse` / SSE frame 解码仍把 `content` 当字符串：非流式解码会失败，流式则可能整帧丢弃，连同 `tool_calls`、`finish_reason` 和 `usage` 一起丢失；
- Suncrow `agent/provider.go` 直接调用 `llm.NewProvider(lc)`，只包了 `quotaAwareTransport`，没有 `openai_content_compat` 等价层；这是独立于 Norma 版本号的代码级缺口；
- 若 Suncrow 要支持这类端点，应增加有界的兼容传输层：仅归一化 `content` 数组为拼接文本，保留其他字段；限制非流式 JSON（与 Norma 一致 64 MiB）和 SSE 行/事件大小；放在 `quotaAwareTransport` 外层以保留 LLM 原始响应记录，并覆盖非流式、流式、`tool_calls`、`finish_reason`、`usage` 与超限输入的测试。

## 5. jiwoochris/artex-global 的可借点与不借点

### 5.1 输出语言与内部推理语言解耦（只借原则）

Global 在 `CHANGELOG.en.md` 中对 i18n 的说明很明确：

- 不翻译 agent 的行为/推理 prompt 本体，避免改变模型表现；
- 用代码固定的 `langDirective` 要求用户可见输出（报告、事实摘要、最终总结、聊天回复）使用用户选择的语言；
- 命令、payload、URL、标识符、原始日志保持原样；UI 文案、错误、Agent 显示名、日期本地化。

Suncrow 当前已有多种 UI locale、`web/scripts/check-i18n.mjs`、`server/finding_report_zh.go` 的报告翻译和近期报告语言同步提交，但 `agent/promptcatalog.go:98,139`、`agent/retester.go:15`、`agent/mainagent.go:100` 仍有固定英文回复；未发现统一 code-owned 的输出语言指令。建议未来做一个小而稳定的模块：只约束“给用户看的自然语言”，不翻译内部推理、证据原文和技术标识符。这个改动风险低，但要和现有 report 翻译逻辑统一，避免两套语言控制互相冲突。

### 5.2 文档与检测规则可验证、纳入 CI

Global 有两项值得直接借的工程质量方法：

1. **文档确定性检查**：`scripts/check-doc-links.py` 校验站内相对链接、图片路径及 GitHub 风格标题锚点，外部链接另设非阻塞定时任务。Suncrow 已有 `web/scripts/check-i18n.mjs` 和 `test:markdown`，但未发现 docs 链接/锚点检查；对当前中英文设计文档较多的仓库，这是低成本、收益稳定的 CI 补充。
2. **检测规则作为可测试资产**：`detections/` 下规则有编译、匹配、正反样例、ATT&CK 层一致性和 MISP/CSV 同步测试，并接入 merge gate。Suncrow 现在有 `knowledge/`，但没有对外的检测包。这不适合当前主线直接复制；如果未来做“验证结果 → 紫队/防御交付”，可以借用“每条规则必须有正样例命中、负样例沉默、纳入 CI”的工程规范。

### 5.3 不需要重复借鉴的部分

Global 的 setup token、默认绑定 `127.0.0.1`、密码变更使旧会话失效、CORS allowlist、认证读取 fail-closed 等，Suncrow 已有等价或更强的实现。不要为了追上游再实现一遍；也不要复制它的 Korean/Global 本地化数据、产品特定检测规则、发布脚本和第三方镜像配置。

## 6. 明确不建议或暂缓的部分

### 6.1 BaaRai 的大工程

- **JEPA 实际模型、训练和部署代码**：工程量大、依赖数据积累，且现有 Suncrow 还不缺“排序建议”；只保留设计原则（见下节）；
- **Android/ADB/APK 全链路**：从 APK 静态面、DEX API 锚点、ADB broker/shim 到设备感知 frontier，均超出当前主线，当前不建议分散资源；
- **Headed shared browser、KVM、Turbo 默认、Dreamer 式背景记忆、大规模 UI/多语言扩张**：属于不同产品或长期研究路线，不应混入近期迭代；
- **完整复制 `chain_perceptor.go` 的关键词规则**：Suncrow 应走 typed fact/capability + strict provenance，避免把自然语言关键词当成权限或证据；
- **按代码行数整体移植 `traffic/signals.go` 的规则**：先做高置信度、可解释、可回归的少量规则，再按真实样本扩展。

### 6.2 RuoJi6 的架构性改动

- TUN/netstack gateway、docker socket proxy 等是 RuoJi6 自己架构下的隔离方案；Suncrow 已有 runner-only Docker socket、egress sidecar、task network pool、exec-wrap 等体系，不应因为“上游用了”就替换；
- `c8a694f1` 的 sandbox-to-host 逃逸修复值得做一次同主题威胁建模复核，但其文件结构和攻击路径不可直接套到 Suncrow。

### 6.3 Suncrow 已经覆盖，不需要重复开发

经当前源码和 `NOTICE` 核对，以下能力已有等价实现或已从上游适配：setup token 与默认本机监听、密码变更使会话失效、CORS allowlist、Docker egress never-list/NAT64 处理、重复 in-flight intent 拒绝、原子 major compaction、LLM 空 `message_start` 故障切换、预算恢复 fail-closed、target loader/install 审批、findings 与 traffic 的 SHA-256 绑定、只读 MCP 的脱敏和审计。后续不要把“上游有同名功能”误判成 Suncrow 缺口。

## 7. 建议路线图

### Phase 0：1–2 周，高确定性、低返工

| 顺序 | 工作 | 验收要点 |
| --- | --- | --- |
| 0 | Agent SDK 升级到 `BaaRai/Norma v0.4.14`，同步 `guard` 测试并跑回归 | `replace` 与 `go.sum` 更新；按 `86b46173` 把 hook panic 期望改为 fail-closed block；重点包 Go 单测与 `-race` 通过；不混入无关 `go.mod` 改动 |
| 1 | 覆盖账本校验 traffic ID 的存在性与当前任务归属 | 不存在/跨任务/存储失败均拒绝；拒绝不产生 fact/ledger 写入；有正反测试 |
| 2 | 目标/意图卫生 bundle（去重、拒绝回显、quality tail、seed first step、`exhausted_reason`、worker 数值预算） | 重复 goal 不再阻塞完成；seed 只做首步盘点；planner 能看到耗尽原因；worker prompt 有具体秒数 |
| 3 | 平台口吻的等待来源校验，随后补规范化引用和 harness 签发归因 | `target_response`/unverified 不得作为 wait 前提；伪造横幅在派生文本中不再是平台口吻；真实 refusal 仍可用 |
| 4 | LLM response-header + stream-idle 超时 | 响应头卡死/流静默会及时进入错误分类与轮换；活跃长流不误杀；无 goroutine/timer 泄漏 |
| 5 | MCP 来源 allowlist（复用 `clientIP`/trusted proxies） | 默认行为兼容；配置错误 fail-closed；代理头只在可信 peer 上生效；审计记录真实 client IP |

这些工作多数是局部改动，适合各自独立提交。按 `docs/UPSTREAM.md`，落地时在 commit message 记录上游 commit；不要 merge 上游历史。

### Phase 1：2–6 周，方法论与证据链升级

| 顺序 | 工作 | 验收要点 |
| --- | --- | --- |
| 1 | passive signals + access gaps | 零新网络请求；只扫声明/批准的 scope host；host/总时间预算上限；脱敏和 untrusted envelope；lead 去重与失败重显 |
| 2 | `observation_scope` + gain-aware stagnation | 多步盲测不被误判停滞；`target_response` 不计增益；overview 不完整/仍有链/盲点/active intent 时不发 `verify_or_close` |
| 3 | `traffic_surface` + 递归 JSON diff | 摘要可审计、限制大小和字符串；不替代原始证据；planner token 明显下降 |
| 4 | typed unlocked chains | 只基于 Suncrow 的 typed fact/capability 与已记录元数据；不读密码；不把推断当 finding；规则有单测与边界样例 |
| 5 | coverage frontier MVP | 默认 goal mode 行为不变；只从 operator-approved scope seeding；cell 状态与 ledger 同步；未覆盖 cell 阻止 coverage mode 收口；waiver 有理由与审计 |

### Phase 2：按需要 / 研究

- Linux worker Landlock 纵深防护（先在 shadow/enforce 收集兼容数据，再考虑 `required`）；
- 导出 finding 证据包离线校验 CLI；
- 可选 OTel GenAI span（默认不导出 prompt/secret）；
- code-owned 输出语言 directive；
- 文档相对链接与标题锚点 CI；
- DNSLog/OOB 回调平台（需求明确且基础设施可用后）；
- 攻击链/ATT&CK 到 Sigma/Suricata 的紫队交付包；
- JEPA 类 ML sidecar 只作为未来研究，先抽象出“advisory-only、secret-free、fail-open、独立网络、可审计”的接口约束，不引入模型本体。

## 8. 许可证与上游维护约束

- 三个外部仓库均为 AGPL-3.0；Suncrow 也是 AGPL-3.0。
- 按 Suncrow `docs/UPSTREAM.md` 与 `NOTICE`：
  - 不把上游 remote 合并进 Suncrow 的 Git 历史；
  - 上游修复需人工适配，提交信息记录上游 commit；
  - 保留 `LICENSE`、`NOTICE` 和相关版权声明；除 `NOTICE` 外，不引入 ARTEX 品牌、模块路径、服务名、环境变量前缀或默认账号；
  - 本文是评估与设计参考，不构成对外部代码的复制。若后续直接复用代码而非依据公开设计独立实现，应同步检查 AGPL-3.0 的源码提供、归属和网络使用义务，并更新必要的归属记录。

## 9. 关键提交证据附录

### 9.1 RuoJi6/ARTEX

| Commit | 日期 | 摘要 | 关联文件 / 主题 |
| --- | --- | --- | --- |
| `0a0158a4` | 2026-11-14 | MCP server source allowlist | `server/mcp_server_access.go`、`server/mcp_server.go` |
| `e6f57d77` | 2026-12-08 | seed intent 改为起始盘点 | `server/server.go` |
| `fb2b525c` | 2026-12-08 | `set_goals` 幂等 | `agent/tools.go` |
| `7880e482` | 2026-12-08 | 拒绝 operator objective 回显 | `agent/tools.go` |
| `67459a5f` | 2026-12-08 | 持久化 intent `exhausted_reason` | `server/engine.go`、`db/task_context.go` |
| `471d3131` | 2026-12-09 | goal quality rules 固定在代码尾部 | `agent/goals.go` |
| `19c70119` | 2026-12-09 | worker 获得数值 wall-clock 预算 | `agent/worker.go` |
| `c8a694f1` | 2026-12-16 | sandbox-to-host 逃逸链/控制面加固 | 安全复核参考；不整体移植 |

### 9.2 BaaRai/ARTEX

| Commit | 日期 | 摘要 | 关联文件 / 主题 |
| --- | --- | --- | --- |
| `6a656487` | 2026-12-05 | 导出 findings 证据包离线校验 | `cmd/artex-evidence-verify`、`evidence/exportverify` |
| `5657ff32` | 2026-12-06 | 证据校验器有界 ZIP/JSON 读取 | `evidence/exportverify` |
| `10b55e9e` | 2026-12-07 | 私有 DNSLog 回调平台 | `server/dnslog.go` |
| `2269d7ba` | 2026-12-09 | 结构化 `observation_scope` 与 unscoped-negative 警告 | `agent/fact_scope.go`、`agent/fact_input.go` |
| `14028942` | 2026-12-09 | coverage task mode 与 Active-SLAM frontier | `db/coverage_frontier.go`、`agent/coverage_frontier.go`、migration `0030` |
| `a84054ad` | 2026-12-11 | `traffic_surface` 与递归 JSON diff | `traffic/surface.go`、`traffic/identity_diff.go` |
| `0fe62fc8` | 2026-12-11 | frontier actor-scoped 不变量、running 状态、stage priority | `db/coverage_frontier.go`、`server/engine.go` |
| `96005215` | 2026-12-12 | frontier 批量 seeding、向量化插入与索引 | `db/coverage_frontier.go`、migration `0033` |
| `a1f18af7` | 2026-12-13 | Landlock 文件系统策略与继承权限 | `landlock/` |
| `ff32d3df` | 2026-12-14 | entry vector、device-required cell、scope-safe frontier seeding | `db/coverage_frontier.go`、`agent/coverage_frontier.go` |
| `2dc5dde2` | 2026-12-15 | producer-consumer BOLA、blind diff、duration capture | `traffic/blind_diff.go`、`traffic/producer_consumer.go` |
| `f870da0a` | 2026-12-15 | LLM/RAG/MCP/agent tool 被动 AI surface | `traffic/ai_surface.go` |
| `665f2e38` | 2026-12-16 | 确定性 passive signal analyzer 与 planner leads | `traffic/signals.go`、`server/passive_signals.go`、`agent/passive_signals.go` |
| `9ffec0b8` | 2026-12-16 | passive access gaps 与 checked traffic citations | `traffic/access_gaps.go`、`agent/coverage_ledger.go`、`evidence/store.go` |
| `4e0452a9` | 2026-12-16 | symbolic chain perceptor 与 information-gain stagnation | `agent/chain_perceptor.go`、`agent/tools.go` |
| `b315368b` | 2026-12-16 | scoped observation blind spots 给 planner | `agent/observation_blindspots.go`、`agent/fact_scope.go` |
| `921bdf9f` | 2026-12-16 | LLM header/stream idle timeout | `agent/llm_timeout.go`、`llmpool/` |
| `a05a4a73` | 2026-12-16 | refusal 规范化、banner 匹配、fact provenance、wait 校验 | `agent/platform_voice.go`、`db/planner_progress.go` |
| `90401284` | 2026-12-16 | 防止 target text 冒充 hook refusal | `agent/platform_voice.go` 相关测试/逻辑 |
| `859af48b` | 2026-12-16 | risk-area alias 跨 frontier/ledger 规范化 | `db/coverage_risk_alias.go`、`db/coverage_ledger.go` |
| `2afa6b3c` | 2026-12-16 | 异步 DNSLog OOB 归因与 planner 唤醒 | `server/dnslog_oob.go`、`db/exploration.go` |
| `067f2bb1` | 2026-12-16 | finding status update tool + 内置审批 | `intercept/finding_status.go`、`server/platform_tools.go` |
| `6d23ef6b` | 2026-12-16 | 可选 JEPA world-model sidecar | `jepa/`、`jepa_service/`、`docs/jepa.md` |
| `595f7f6d` | 2026-12-17 | 不完整响应体跳过 blind boolean oracle | `traffic/blind_diff.go` |
| `ee276d07` | 2026-12-17 | Docker/Kubernetes 应用 Landlock policy | `sandbox/landlock_policy.go`、`sandbox/docker.go`、`sandbox/kube.go` |
| `b6d2c1b2` | 2026-12-17 | 可选 OTel GenAI spans | `llmrec/otel.go`、`telemetry/genai.go` |
| `9c5069c6` | 2026-12-17 | JEPA trainer baselines / action sensitivity | `jepa_service/` |

### 9.3 jiwoochris/artex-global

| Commit | 日期 | 摘要 | 评估 |
| --- | --- | --- | --- |
| `bc722321` | 2026-10-11 | 上游认证加固移植 | Suncrow 已有等价实现，不重复 |
| `1c0f109c` | 2026-10-13 | 默认英文切换、截图/日期/演示数据英文化 | 借“输出语言解耦”原则，不复制本地化数据 |
| `82eed5ad` | 2026-10-14 | Vitest + i18n key 一致性 guard | Suncrow 已有 i18n 检查，可补充文档/检测门禁思路 |
| `6474ad6a` | 2026-11-09 | intercept 规则读取失败时向人工收敛 | 安全原则可参考；Suncrow 以现有审批/拦截 fail-closed 语义为准 |
| `06b36d72` | 2026-11-19 | selfupdate 指向实际存在的 release 仓库 | 发布维护参考，核心 agent 无新增 |

### 9.4 Norma SDK 版本与兼容补丁证据

| 对象 / Commit | 日期 | 内容 |
| --- | --- | --- |
| Norma `v0.4.13`（`ab72477c`） | 2026-11-30 | Suncrow `go.mod` 当前 `replace` 指向的版本；Suncrow 于 `395f3b89` 升级到该版本 |
| Norma `v0.4.14`（`d582d87d`） | 2026-12-14 | 23 files, +753/-70；包含 C3/C4 hook 修复、Skill args 引用、LLM 响应体上限、任务通知 untrusted 化、NOA pacing、PromptCacheKey |
| BaaRai `fb9bb2d4` | 2026-12-14 | 将 BaaRai/ARTEX 的 Norma `replace` 从 `v0.4.13` 升到 `v0.4.14` |
| BaaRai `86b46173` | 2026-12-14 | 调整 guard 测试，期待 hook panic 被 `v0.4.14` fail-closed 阻断 |
| BaaRai `8acde562` | 2026-12-16 | 新增 OpenAI-compatible content chunk 列表兼容；不是 Norma 版本本身，但属于 Suncrow 当前缺失的 SDK 适配缺口 |

## 10. 结语

对 Suncrow 而言，最划算的借鉴路线不是追随某个上游的全量功能，而是吸收它已经验证过的**工程约束**：

1. 让每条负向覆盖结论都绑定真实、任务内的证据；
2. 让 planner 的停滞/收口建议能看见信息增益、未测试维度和剩余工作；
3. 让已捕获流量产生确定性 lead，而不是让模型反复读原始流量；
4. 让模型/传输层的卡死、目标内容的平台口吻伪造、目标重复和预算耗尽都有确定性的边界；
5. 让大规模能力以 shadow/read-only/lead 的方式接入，永远不取代 Suncrow 现有的严格 provenance 和人工审批。
6. 先修正代码可控的 SDK 版本差：从 `BaaRai/Norma v0.4.13` 升到 `v0.4.14`，获得 hook fail-closed、PreToolUse 顺序安全、Skill 参数隔离和有界响应读取，再按实际模型接入 OpenAI content chunk 兼容层。

按 Phase 0 先落地小修复，再推进 passive traffic 和 typed observation/gain 模型，风险最低，也最能形成 Suncrow 自己的渗透方法论增量。

