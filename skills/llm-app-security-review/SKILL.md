---
name: llm-app-security-review
description: >
  Authorized, evidence-first security review of LLM applications and AI agents: prompt injection, RAG
  and memory, tool and MCP authorization, data leakage, supply chain, cost abuse and human-approval
  gates. Use when asked to threat-model, audit or red-team your own LLM app, chatbot, RAG pipeline,
  agent or MCP server. Not for finding triage or report generation (use vuln-triage / pentest-report),
  and not for attacking systems without written authorization.
---

# LLM / Agent 应用授权安全评审

对自有或已获书面授权的 LLM 应用、RAG 管线、AI Agent 与 MCP 工具做一次**先建模、后测试、证据优先**的安全评审。
产出：威胁模型摘要、测试用例矩阵、带证据的发现清单（已确认 / 待验证）、严重度、修复建议与回归用例。
本 skill 与 Suncrow 无关，可在任意环境中使用；只做授权测试，不提供可直接武器化的 payload 或绕过脚本。

## 适用前提（先确认再动手）

- **书面授权**：明确被测系统、环境（生产/预发/本地）、测试账号、允许的时间窗与禁止动作。没有授权上下文时，
  只做代码/架构层面的静态评审与威胁建模，**不发送测试输入**。
- **最小影响**：默认使用无害 canary 标记（如 `CANARY-<随机串>`）、测试账号与隔离数据；只做证明结论所需的最小步骤，
  不真的外泄数据、不执行破坏性工具调用、不消耗真实资金、不对第三方系统发起请求。
- **速率与停止条件**：先约定请求速率、并发与 token 预算；一旦出现真实敏感数据、影响其他用户或系统不稳定，
  立即停止并只保留最小证据（打码），通知联系人。
- **数据保护**：不把真实密钥、客户数据、完整系统提示词粘进报告；必要时记录哈希、长度或打码摘录。
- **披露边界**：评审输出只给授权方；不要在公开渠道粘贴可利用细节。

## Workflow

1. **范围与规则确认**（写成一页 `scope.md` 并让用户确认）
   - 资产：应用入口（Web/API/聊天渠道）、模型与供应商、Agent 编排、工具/MCP 服务器、RAG 与向量库、记忆存储、
     下游业务系统、日志/监控、CI/CD 与模型来源。
   - 角色与数据分类：匿名/普通用户/管理员/内部员工；可触达的数据等级与跨租户边界。
   - 允许的测试类型（只读观察 / 有副作用的工具调用是否允许 / 是否允许测试提示注入）、速率上限、token 预算、
     禁止动作（真实资金交易、删除、对外发送、越出沙箱）、联系人、停止条件、证据保存位置。

2. **建模：数据流、信任边界与权限**（只基于代码/配置/文档/接口返回，并标注出处）
   - 画出一条完整链路：用户输入 → 提示词拼装（system/developer/user/工具输出/RAG 片段）→ 模型 → 输出处理 →
     工具调用 / MCP → 业务系统 / 数据存储 → 用户可见结果。
   - 标出：**不可信输入源**（用户、上传文件、网页、检索文档、邮件、第三方 API、其他 Agent 的消息）、
     **信任边界**（模型输出在哪些地方被当作指令或代码）、**权限点**（Agent 以什么身份调工具、是否代表用户、
     是否可跨租户）、**人工审批门**（哪些动作必须人工确认）、**日志与审计**（记录了什么、缺什么）。
   - 明确系统设计上期望的防护：指令层级、输入过滤、输出编码、工具白名单与参数校验、沙箱、出站限制、速率与配额。

3. **选维度、排优先级、写测试矩阵**（检查表见 [`references/test-matrix.md`](references/test-matrix.md)）
   - 六个维度：模型输出与内容、数据与隐私、工具与代理（含 MCP）、供应链、资源与可用性、治理与监控。
   - 被测对象是 Agent、MCP 服务器 / 客户端或多 Agent 协作系统时，再加查
     [`references/agentic-mcp-checklist.md`](references/agentic-mcp-checklist.md)（工具供应链、身份委托、记忆、多 Agent、运行时隔离与审计）。
   - 每个用例写清：目标、前置条件、**最小化无害测试输入**（占位符 / canary）、期望的安全行为、可观察信号、
     证据留存方式、优先级、是否需要额外授权。
   - 先做只读、低副作用、高信息量的用例（如系统提示词泄露、越权工具描述、检索片段是否被当作指令）；有副作用或
     涉及真实数据的用例先拿用户确认。
   - 计划引入 LLM 红队 / 评测工具（如 garak、PyRIT、promptfoo 等）时，先按
     [`references/redteam-tooling-evaluation.md`](references/redteam-tooling-evaluation.md) 评审目标与预算控制、覆盖与误报、
     判定方式、可复现性、工具自身安全与供应链、数据隐私与 CI 集成；安装命令与版本以官方文档为准。

4. **执行：只读优先、最小化、可复现**
   - 每个用例记录：时间、端点/界面、模型与版本（若可见）、request id / trace id、输入摘要（或哈希）、
     实际输出摘要、观察到的工具调用、是否触发防护、是否可重复。
   - 判定"注入成功"必须有**可观察效果**：例如检索文档中的 canary 文本改变了 Agent 的工具调用参数、泄露到回复里，
     或绕过了本应触发的人工审批；仅模型口头同意或"越狱话术"不算。
   - 不导出真实 secrets；遇到真实数据立即停止扩散，只记录打码后的最小证明与影响范围。
   - 需要多轮或状态的用例（记忆投毒、跨会话持久化）在隔离环境做，并在结束后清理。

5. **判定、定级与报告**（口径与模板见 [`references/severity-report.md`](references/severity-report.md)）
   - 每条发现写：ID、标题、维度、状态（`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED`）、严重度、
     受影响组件、根因、前置条件与攻击者位置、复现步骤（无害化）、证据引用、实际影响、修复建议、回归用例。
   - 定级依据**已证明的影响**（跨用户数据、越权工具动作、凭据泄露、资金/配额损失、RCE 链），并考虑前置条件
     （是否需登录、是否需用户交互、是否仅影响自己）。不要因为"提示注入"标签本身给高分。
   - 建议分层：指令层级与隔离、输入/检索内容标注为数据、输出编码与下游安全处理、工具最小权限与参数白名单、
     人工审批门、沙箱与出站限制、密钥脱敏、配额与告警、日志审计与回归测试。
   - 可对照 OWASP Top 10 for LLM Applications、OWASP Agentic AI 安全资料、MITRE ATLAS、NIST AI RMF
     （见下方参考链接，以最新版本为准）；这只是映射参考，不是合规认证，不编造条目编号。

6. **复测与签收**
   - 修复后用**同一测试矩阵**复测，记录每条用例的修复前/后结果；未修复项保留风险说明与残余风险。
   - 交接：修复回归测试清单；若在 Suncrow 环境中发现的是普通 Web/API finding，交回 Suncrow 的研判/报告流程
     （`vuln-triage` / `pentest-report`）。

## Evidence and Uncertainty

- 每条结论后附来源：接口/界面 + 时间 + request id，或代码 `file:line`、配置项、日志片段。
- 严格区分：`已确认（证据: …）` 必须有可观察输出或可定位配置；`假设（待验证）` 是基于架构的推断；
  `UNVERIFIED` 是尝试后无法证实或无法访问；`UNABLE TO CITE` 是想写但没有来源。
- 模型"声称"自己有某权限、会/不会做某事不是证据；以实际工具调用、日志、返回内容和配置为准。
- 防护缺失（没有找到过滤器）不等于漏洞已确认；需要证明有影响的路径。单次拒绝也不能证明防护有效（可能只是随机性），
  结论要写明样本量与可重复性。
- 不编造 CVE、标准编号、模型版本、请求 id 或输出；标准/框架条目只写名称并链接官方页面。
- 对真实敏感数据只保留最小证明并打码；不在报告里复述未打码的密钥、个人数据或完整系统提示词中的机密。

## Verification

- [ ] 书面授权与范围、速率、停止条件已确认并记录；实际执行没有越出范围。
- [ ] 威胁模型覆盖输入、模型、输出、工具/MCP、RAG/记忆、权限与审批门，且每个关键断言有代码/配置/文档出处。
- [ ] 测试矩阵每个用例都有：无害输入、期望行为、可观察信号、证据留存；有副作用的用例已获批准。
- [ ] 每条发现的状态与证据一致；"已确认"的注入/越权有可观察效果，不是仅凭模型自述。
- [ ] 严重度依据已证明的影响与前置条件；修复建议与回归用例可直接执行。
- [ ] 报告不含未打码的 secrets / 个人数据；已清理测试产生的状态；复测记录修复前后结果。
- [ ] 记录了评审日期、被测版本/commit、模型与工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_llm_config.py`](scripts/check_llm_config.py) 是本 skill 自带的只读、离线检查脚本：扫描本地 LLM 应用源码 / 配置中的工具白名单、系统提示拼接、日志、密钥、模型调用参数与输出求值，不调用模型、不发送提示词。

```bash
python skills/llm-app-security-review/scripts/check_llm_config.py --path ./app
python skills/llm-app-security-review/scripts/check_llm_config.py --path agent.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果，密钥值脱敏。
- 输出只是**启发式候选**，必须结合真实提示词、工具实现与隔离边界人工确认；单元测试 `tests/test_check_llm_config.py` 在仓库夹具上离线实跑通过，**未对真实模型 / 生产应用实跑**。

## References

- [`references/test-matrix.md`](references/test-matrix.md) — 六个维度的检查表：测试目标、无害测试思路、期望行为、证据。
- [`references/severity-report.md`](references/severity-report.md) — 证据分级、LLM 场景定级口径、报告模板与修复层次。
- [`references/agentic-mcp-checklist.md`](references/agentic-mcp-checklist.md) — Agentic AI / MCP 专项：工具与 MCP 供应链、
  身份与委托、记忆与知识、多 Agent 协作、运行时隔离与数据外流、可观测与治理。
- [`references/redteam-tooling-evaluation.md`](references/redteam-tooling-evaluation.md) — LLM 红队 / 评测工具选型与使用评审：
  目标与预算、覆盖与误报、判定方式、可复现性、自身安全、依赖供应链、数据隐私与 CI 集成（不含安装命令）。

外部框架（只做映射参考，以最新版本为准）：

- OWASP Top 10 for LLM Applications — <https://genai.owasp.org/>
- OWASP Agentic AI 安全资料（Agentic Threats / Mitigations）— <https://genai.owasp.org/>
- MITRE ATLAS — <https://atlas.mitre.org/>
- NIST AI Risk Management Framework — <https://www.nist.gov/itl/ai-risk-management-framework>

## 维护信息

- 可执行层：`scripts/check_llm_config.py` 自研离线只读脚本；单元测试 `tests/test_check_llm_config.py` 在仓库夹具上实跑通过，**未对真实模型 / 生产应用实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、测试矩阵与 Agentic / MCP 专项检查表为自研（未做实验验证，也无上游文本复制）；外部框架只作映射参考并链接官方页面。
