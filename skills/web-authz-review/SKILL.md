---
name: web-authz-review
description: >
  Authorized, evidence-first security review of web applications: access control (horizontal, vertical,
  context-dependent, cross-tenant), session and token lifecycle, browser-side logic, upload and rendering
  paths, and business-logic limits. Proves a boundary with a second account or role and harmless canaries
  only. Use when asked to audit a web app's authorization model, test IDOR / BFLA / mass assignment on your
  own or permitted target, or review session and upload handling. Not for browser automation mechanics
  (use playwright-cli), not for protocol-level REST / GraphQL testing (use api-security), not for deep
  SSRF or proxy/cache protocol review (use web-ssrf-review / web-edge-review), not for source review
  (use codeaudit); never for targets without written authorization.
---

# Web 授权评审（authorization-first web review）

对自有或已获书面授权的 Web 应用做一次**先建权限模型、后双账号验证、证据优先**的安全评审。
产出：权限矩阵、测试用例矩阵、带证据的发现清单（已确认 / 待验证）、严重度、修复建议与回归用例。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不提供可直接武器化的 payload 或绕过脚本。

## 与相邻 skill 的分工

- `playwright-cli`：浏览器自动化操作层（页面操作、storage state、请求拦截、tracing）。本 skill 定义「测什么、怎么证明」，需要驱动浏览器时用 `playwright-cli` 执行；两者可同时安装。
- `api-security`：REST / GraphQL / WebSocket / SOAP 的协议层测试（令牌、GraphQL、限流、数据过度暴露）。本 skill 聚焦 Web 应用的授权模型、会话、浏览器端与业务逻辑；纯接口协议的情形交给 `api-security`，不在这里重复展开。
- `web-edge-review`：请求走私、重复参数解析差异、缓存投毒 / 欺骗与代理 / Host 转发头信任。本 skill 只做浏览器侧缓存与 Host 相关的浅层观察；边缘协议与缓存边界交给它。
- `web-file-access-review`：服务端文件系统访问（路径遍历、LFI / RFI、模板 / 视图按路径选择、静态服务、归档解压等）。`WEB-UP5` 只保留入口级下载路径穿越检查；需要验证解码、规范化、包含、静态服务或解压边界时交给它。
- `web-ssrf-review`：服务端 URL 抓取与出站请求安全。`WEB-IN6` 只保留一条入口级检查；需要验证 scheme、解析、重定向、DNS 与 egress 控制时交给它。
- `codeaudit`：白盒源码审计。没有源码时走本 skill 的黑盒 / 灰盒流程；有源码时可用 `codeaudit` 定位根因，再回到本 skill 用无害 canary 证明影响。
- Suncrow 环境：发现的普通 Web 安全 finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 只提供证据与方法，不写 finding 状态、不调用写接口。

## 适用前提（先确认再动手）

- **书面授权**：明确被测系统、环境（生产 / 预发 / 本地）、测试账号与角色、时间窗、允许的动作与禁止动作。没有授权上下文时只做架构与配置层面的静态评审，**不发送任何测试输入**。
- **最小影响**：默认用无害 canary 标记（如 `CANARY-<随机串>`）与自建测试对象；证明「能读到别人的数据」用你自己 B 账号的独占测试对象，不读取真实用户数据；不做真实资金交易、不删除真实数据、不对外发送、不落地 webshell。
- **双账号原则**：越权结论必须由第二个账号或第二个角色复现（A 的资源、B 的身份）；只有单账号的观察先记为 `假设（待验证）`。
- **速率与停止条件**：先约定请求速率与并发；一旦触到真实用户数据、影响他人或系统不稳定，立即停止并只保留打码后的最小证据，通知授权联系人。
- **数据保护与披露**：报告里不出现真实密钥、会话 cookie、个人数据；必要时记哈希、长度或打码摘录。评审输出只给授权方。

## Workflow

1. **范围与权限建模**（产出 `scope.md` + 权限矩阵，模板见 [`references/evidence-report.md`](references/evidence-report.md)）
   - 资产与入口：页面、表单、上传 / 下载、回调、管理后台、单页应用的每个接口调用、第三方嵌入。
   - 角色：匿名、普通用户、付费 / VIP、管理员、租户管理员、支持人员；每个角色能触达的对象与动作。
   - 对象与动作：按「对象类型 × 动作（读 / 改 / 删 / 导出 / 审批）× 归属（自己 / 同租户他人 / 跨租户 / 公共）」列出期望边界。
   - 记录授权范围：允许的账号、速率上限、禁止动作、停止条件、联系人、证据保存位置。
   - 写明设计期望：每个动作由服务端按什么身份、什么归属校验；哪些只是前端的「装饰性」检查（隐藏按钮、disabled、JS 校验）——**它们不是安全边界**。

2. **建立基线与账号对照**
   - 用角色 A 创建独占的测试对象（名称带 canary，如 `CANARY-<随机串>`），记录其 id、URL、所属租户。
   - 用角色 B（不同用户 / 不同角色 / 不同租户）对同一对象做最小访问尝试：只读优先（详情 / 列表 / 搜索 / 导出预览），记录状态码、响应体差异、页面是否展示。
   - 保存每个账号的会话与请求证据（request id、时间、脱敏后的请求行与响应摘要）。

3. **选维度、写测试矩阵**（检查表见 [`references/test-matrix.md`](references/test-matrix.md)）
   - 六个维度：访问控制（水平 / 垂直 / 上下文 / 租户）、会话与令牌、输入处理与浏览器端、上传与下载、业务逻辑边界、浏览器端逻辑与信息暴露。
   - 每个用例写：ID、目标、前置条件、无害测试输入、期望的安全行为、可观察信号、证据留存、优先级、是否需要额外授权。
   - 先做只读、低副作用、高信息量的用例；带状态变更或可能影响他人的用例（批量、并发、审批流）先取得用户确认。
   - 多步状态 / 一次性动作 / 并发竞态类用例（`WEB-BL2`、`WEB-BL3`）的建模方法、可执行验证配方（curl 并发、playwright-cli 双击 / 双标签）与证据判定见 [`references/race-and-state-review.md`](references/race-and-state-review.md)。

4. **执行：最小化证明、可复现**
   - 每个用例记录：时间、角色、端点 / 界面、请求方法与路径（脱敏）、输入摘要、响应状态与关键字段、服务端还是前端拦截、是否可重复。
   - 「越权成立」必须有**可观察效果**：B 账号拿到了 A 的独占 canary 数据、完成了本不应允许的动作，或看到了仅管理员可见的字段。仅页面报错、按钮消失、前端提示「无权限」而服务端已返回数据时，以服务端实际返回为准。
   - 破坏性动作只做一次最小尝试，且只作用于测试对象；遇到真实用户数据立即停止，只记录对象 id 与打码证据，不扩大读取范围。
   - 多步状态用例（审批流跳过、并发双花、批量操作）在隔离环境或专用测试对象上做，结束后清理自己创建的测试数据；并发 / 重放配方见 [`references/race-and-state-review.md`](references/race-and-state-review.md)。

5. **判定、定级与报告**（口径与模板见 [`references/evidence-report.md`](references/evidence-report.md)）
   - 每条发现写：ID、标题、维度、状态（`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED`）、严重度、受影响角色与端点、根因（服务端缺什么校验）、前置条件、复现步骤（无害化）、证据引用、实际影响、修复建议、回归用例。
   - 定级依据**已证明的影响与前置条件**：跨用户 / 跨租户读写、管理员功能越权、会话接管、持久化脚本（stored XSS）等按实际可达影响定；不要因为「存在 IDOR」标签本身给高分。
   - 修复建议落在根因层：服务端强制鉴权（对象归属校验、角色校验、租户过滤）、会话与令牌生命周期、输出编码与上下文转义、上传校验与隔离存储、业务规则的服务端重算与幂等 / 并发控制。
   - 同一根因不要拆成多条凑数：一处缺校验导致多个接口受影响时，合并成一条并列出受影响清单。

6. **复测与交接**
   - 修复后用**同一测试矩阵**复测，记录每条用例修复前 / 后结果；未修复项保留风险说明与残余风险。
   - Suncrow 环境：把已确认 finding 交回 `vuln-triage`（研判与状态由操作员决定）与 `pentest-report`（报告）；本 skill 不替操作员改状态。

## Evidence and Uncertainty

- 每条结论后附来源：请求 / 响应 + 时间 + request id + 账号角色，或页面截图 + URL + 时间，或代码 `file:line`、配置项、日志片段。
- 严格区分：`已确认（证据: …）` 必须有可观察输出或可定位配置；`假设（待验证）` 是基于架构的推断；`UNVERIFIED` 是尝试后无法证实或无法访问；`UNABLE TO CITE` 是想写但没有来源。
- 前端隐藏、JS 校验、disabled 按钮不是证据；以服务端返回与状态变化为准。
- 单次失败不能证明防护有效（可能只是该路径未触发）；重复 2–3 次或说明样本量，并写清测试对象与账号角色。
- 不编造 CVE、CWE 编号、请求 id、响应内容或截图；外部分类只写名称并链接官方页面。

## Verification

- [ ] 书面授权与范围、速率、停止条件已确认并记录；实际执行没有越出范围。
- [ ] 权限矩阵覆盖角色 × 对象 × 动作 × 归属，并写明服务端应做的校验。
- [ ] 每个「已确认」的越权都有 B 账号对 A 对象的可观察证据（状态码、返回字段或状态变化），不是仅凭前端表现。
- [ ] 测试矩阵每个用例都有无害输入、期望行为、可观察信号、证据留存；带副作用的用例已获批准。
- [ ] 严重度依据已证明的影响与前置条件；修复建议落在服务端根因层，并有回归用例。
- [ ] 报告与附录不含未脱敏的 cookie / token / 个人数据；测试中创建的对象已清理。
- [ ] 记录了评审日期、被测版本 / commit 与浏览器 / 工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_authz_matrix.py`](scripts/check_authz_matrix.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的端点 / 授权清单 JSON，不发送请求、不调用目标 API、不修改输入。

```bash
python skills/web-authz-review/scripts/check_authz_matrix.py --inventory endpoints.json
python skills/web-authz-review/scripts/check_authz_matrix.py --inventory endpoints.json --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合真实路由与对象归属语义人工确认；单元测试 `tests/test_check_authz_matrix.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/test-matrix.md`](references/test-matrix.md) — 六个维度的授权评测检查表：目标、无害测试思路、期望的安全行为、可观察信号 / 证据。
- [`references/evidence-report.md`](references/evidence-report.md) — 权限矩阵模板、证据分级、Web 场景定级口径、发现与复测模板。
- [`references/race-and-state-review.md`](references/race-and-state-review.md) — 状态机建模、竞态类别（`RACE-ST1…ST10`）、无害并发验证配方（curl / playwright-cli）、证据判定、定级与根因修复。

外部框架（只做映射参考，以最新版本为准，不编造条目编号）：

- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- OWASP Application Security Verification Standard (ASVS) — <https://owasp.org/www-project-application-security-verification-standard/>
- OWASP Top 10 — <https://owasp.org/www-project-top-ten/>
- MITRE CWE — <https://cwe.mitre.org/>

## 维护信息

- 可执行层：`scripts/check_authz_matrix.py` 自研离线只读脚本；单元测试 `tests/test_check_authz_matrix.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与测试矩阵为自研，**未做实验验证**，也无上游文本复制；`references/race-and-state-review.md` 的并发 / 状态机配方为示例命令，未在本仓环境实跑；外部框架只作映射参考并链接官方页面。
- 上游来源：选题方向参考 A / B / C（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
