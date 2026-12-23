---
name: web-xss-review
description: >
  Find cross-site scripting and client-side content injection in web front ends: reflected, stored and
  DOM-based XSS across HTML, attribute, URL, script, style and rich-text contexts, plus the controls
  that actually hold - contextual output encoding, sanitizer allow-lists, Content-Security-Policy,
  Trusted Types and framework escaping. Covers SPA rendering, markdown and comment features, admin
  consoles and cookie exposure. Use when asked to test a rendering path for XSS or to review a CSP.
  Not for SQL, command or template injection (use web-injection-review), not for authorization or
  business logic (use web-authz-review); authorized targets only.
---

# Web XSS 与浏览器端内容注入评审

对自有或已获书面授权的 Web 前端做一次**按渲染上下文**的 XSS 评审：追清「不可信数据从哪里来、在哪个上下文渲染、中间有哪些防护」，
用无害 canary 标记证明标记 / 属性 / 节点是否被当成 HTML 或脚本解析，再给出编码、净化、CSP 与框架层面的修复。
产出：数据流-上下文映射、测试矩阵、带证据的发现清单（已确认 / 假设 / UNVERIFIED）、修复与回归用例。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不提供可窃取会话、篡改页面或钓鱼的武器化 payload。

## 与相邻 skill 的分工

- `web-authz-review`：授权模型、会话、CSRF / CORS、上传与业务逻辑。它在 `WEB-IN1`–`WEB-IN3` 只做输出编码、
  存储型与 DOM sink 的**浅层**检查；本 skill 深化 XSS 的上下文、净化器、CSP、Trusted Types 与框架渲染路径，
  不重复越权、CSRF、CORS、上传与业务逻辑。
- `web-injection-review`：服务端注入（SQL / NoSQL / 命令 / 模板 / 表达式 / XXE / 反序列化）。本 skill 只看浏览器渲染上下文；
  「用户输入进入服务端模板引擎」属于前者，两者可能在同一功能上同时出现，分别记录。
- `playwright-cli`：浏览器自动化操作层（打开页面、拦截请求、读取 DOM、storage state、截图）。本 skill 定义
  「在哪个上下文放什么无害标记、看什么信号」，需要驱动浏览器时配合 `playwright-cli` 执行。
- `api-security`：API 协议层测试；如果接口把未编码的内容原样返回给前端，归本 skill 判断消费端是否按上下文处理。
- `codeaudit`：有源码时定位 source → sink；本 skill 定义无害验证、误报排除、定级与修复。
- Suncrow 环境：确认的 finding 交回 `vuln-triage` 与 `pentest-report`；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权**：明确被测站点、环境、测试账号、时间窗与禁止动作。没有授权时只做代码 / 配置 / 响应头的静态评审，
  **不发送测试输入**。
- **无害 canary**：用 `CANARY-<随机串>` 与惰性标记（如 `<b>CANARY</b>`）观察是否被解析为标记、属性或节点；
  不读取 cookie / token、不向第三方发请求、不修改页面内容、不弹窗钓鱼、不持久化影响真实用户。
  若必须证明「脚本可执行」，只在自有测试环境、经批准后让脚本做一次**只上报 canary 到操作员自建 listener** 的最小动作。
- **存储型与管理员场景**：只在自建测试记录上写入 canary；不向管理员 / 真实用户投放内容。为管理端设计的用例
  要说明由谁、在什么时间查看，必要时由测试账号在隔离环境触发。
- **数据保护**：报告不贴完整 cookie、token、个人数据或可被复用的完整 payload；只留上下文、标记摘要、截图 / DOM 片段与 request id。

## Workflow

1. **范围与渲染面清单**
   - 列出所有会显示用户可控内容的界面：搜索结果、个人资料、评论 / 工单、富文本 / Markdown、文件名与上传预览、
     通知与邮件、管理后台、错误页、PDF / 导出、单页应用路由。
   - 标出哪些是服务端模板渲染（SSR），哪些是客户端框架渲染（CSR / 同构），以及两者混用的位置。

2. **数据流与上下文建模**（检查表见 [`references/xss-checklist.md`](references/xss-checklist.md)）
   - **来源（source）**：查询参数、路径、hash、表单与 JSON 字段、HTTP 头（`Referer`、`User-Agent`）、
     存储后回显的数据、第三方 API / Webhook、`postMessage`、`document.referrer`、`window.name`、
     `localStorage` / `sessionStorage` / IndexedDB、`location.*`。
   - **汇点（sink）与上下文**：HTML 正文、HTML 属性值、`href` / `src` 等 URL 属性、`on*` 事件属性、
     `<script>` 内 JS 字符串 / 模板字面量、CSS、`innerHTML` / `outerHTML` / `insertAdjacentHTML` / `document.write`、
     `eval` / `new Function` / 字符串形式的定时器、`location` 赋值、`setAttribute`、`$.html()` / `$.append()`、
     `Range.createContextualFragment`、前端模板引擎。
   - 记录每处防护：模板引擎是否自动转义、是否用了「原始 HTML」开关、净化器（sanitizer）与配置、
     CSP / Trusted Types、`HttpOnly` cookie、框架的 bypass 类 API。
   - 为每条「source → sink → 上下文」写一行：入口、渲染点、上下文、现有防护、用例编号、优先级。

3. **选用例、写测试矩阵**
   - 先做只读、无存储、低噪声的用例（反射型查询参数、错误页、搜索高亮）；
   - 再做存储型（自建测试记录 → 列表 / 详情 / 导出 / 管理端 / 邮件通知）；
   - 最后做 DOM 型（前端 JS 把 source 写入危险 sink）与 CSP / sanitizer 配置核查；CSP 逐指令与 WAF 覆盖的深度评审见
     [`references/csp-and-waf-review.md`](references/csp-and-waf-review.md)。
   - 每个用例写：ID、类型（反射 / 存储 / DOM）、渲染上下文、无害标记、期望的安全行为、可观察信号、证据留存、
     是否需要浏览器、是否需要额外授权。

4. **执行与记录**
   - 用浏览器 DevTools 或 `playwright-cli` 记录：URL、时间、账号角色、注入点、响应片段（脱敏）、
     DOM 快照 / 元素是否成为标记节点、控制台报错、CSP 违规报告、截图、request id。
   - 「被解析」的证据是 DOM 里真的出现了非预期节点 / 属性，而不是响应文本里出现了尖括号；同时记录对照请求
     （纯文本 canary）确认差异来自上下文编码缺失，而不是浏览器或代理的其他行为。
   - 命中真实用户数据、触发第三方请求或系统异常时立即停止，只保留最小证据。

5. **判定、误报排除、定级**
   - `已确认（证据: …）`：可观察的标记 / 属性 / 节点被解析，或已获批准的 canary 回调被执行；`假设（待验证）`：
     静态上存在未转义 sink 但未能无害触发；`UNVERIFIED`：尝试过但环境限制无法区分。
   - 常见误报：响应里有尖括号但浏览器显示为文本（已编码）；框架自动转义；CSP 拦截；净化器已剥离；
     浏览器内置 XSS Auditor 类行为；只影响自己的 self-XSS（无独立价值，不作为漏洞，除非能经他人交互触发）。
   - 定级依据**已证明的影响与位置**：存储型且管理端 / 多用户可见 > 反射型需诱导点击 > 仅前端 DOM 且需罕见前置条件。
     CSP 或 `HttpOnly` 会降低可利用性，但不把存在 XSS 本身说成「无风险」；也不因「XSS」标签直接给高分。
   - 不编造 cookie、token 或用户数据；「可窃取会话」只在证明了该类影响时写。

6. **修复与回归**
   - 修复按上下文：HTML 正文 / 属性 / URL / JS / CSS 各自的输出编码；富文本用**输出时**的 allow-list 净化器
     （而不是只清洗输入）；URL 属性校验协议（只允许安全协议）；DOM 使用 `textContent`、`createElement`、
     受控的 `setAttribute` 等安全 API；前端框架避免 `dangerouslySetInnerHTML` / `v-html` / `bypassSecurity*` / `{@html}` 类原始 HTML 入口。
   - 纵深防御：CSP（nonce 或 hash + `strict-dynamic`、`object-src 'none'`、`base-uri 'self'`、`frame-ancestors`）、
     Trusted Types、会话 cookie `HttpOnly` / `SameSite`、敏感操作二次确认。CSP 与 `HttpOnly` 是缓解，不是输出编码的替代品。
   - 回归：同一组无害 canary 复测；建议给每个上下文加一条自动化测试，并把 CSP 报告接入监控。

7. **交接**
   - 每条发现写：ID、标题、类型、状态与证据、严重度、渲染点与上下文、根因（未编码 / 原始 HTML 入口 / 危险 sink /
     净化器配置错误 / CSP 缺失）、前置条件、无害复现、修复建议、回归用例。
   - Suncrow 环境：交给 `vuln-triage` 与 `pentest-report`。

## Evidence and Uncertainty

- 每条结论附来源：URL + 时间 + 账号角色 + request id，或 DOM 快照 / 截图、响应片段（脱敏）、代码 `file:line`、CSP 响应头原文。
- 严格区分 `已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `UNABLE TO CITE`。
- 「响应里出现输入」不是 XSS 证据；「弹了对话框」需说明是否用的是无害占位、是否真的由目标上下文执行。
- 不编造浏览器版本、CSP 指令值、请求 id 或 DOM 内容；外部分类只写名称并链接官方页面。

## Verification

- [ ] 书面授权与范围、停止条件已确认并记录；没有触碰真实用户数据或向第三方发起请求。
- [ ] source → sink → 上下文映射覆盖 SSR / CSR / 富文本 / 管理端；DOM 型单独标注。
- [ ] 每个「已确认」都有 DOM 节点 / 属性 / 截图 / 可对齐回调等可观察证据，并排除了编码、CSP、净化器的误报。
- [ ] 严重度依据已证明的影响与位置（存储型 / 反射型 / DOM、是否需交互、谁可见）；未夸大为会话窃取。
- [ ] 修复建议覆盖输出编码、净化器配置、CSP / Trusted Types 与框架安全 API，并给出回归用例。
- [ ] 报告不含未脱敏的 cookie / token / 个人数据或可直接复用的完整 payload；测试数据已清理。
- [ ] 记录了评审日期、被测版本 / commit、浏览器与工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_xss_sinks.py`](scripts/check_xss_sinks.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地源码 / 模板 / 配置中的 DOM sink 与 CSP 指令，不渲染页面、不执行浏览器代码、不修改输入。

```bash
python skills/web-xss-review/scripts/check_xss_sinks.py --path ./src
python skills/web-xss-review/scripts/check_xss_sinks.py --path index.html --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合渲染上下文、净化器与框架转义实际行为人工确认；单元测试 `tests/test_check_xss_sinks.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/xss-checklist.md`](references/xss-checklist.md) — 按渲染上下文与类型的检查表：无害标记、期望行为、可观察信号；
  另含 DOM source / sink 清单、CSP 与净化器检查项、框架对照与误报陷阱。
- [`references/csp-and-waf-review.md`](references/csp-and-waf-review.md) — CSP 逐指令与信任来源审查（nonce / hash / `strict-dynamic`、
  Trusted Types）、WAF 覆盖与“假覆盖”信号、无害自查步骤、证据与修复。

外部文档（只作概念映射，以官方最新版本为准）：

- OWASP Cross Site Scripting Prevention Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Cross_Site_Scripting_Prevention_Cheat_Sheet.html>
- OWASP Content Security Policy Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Content_Security_Policy_Cheat_Sheet.html>
- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- OWASP Top 10 — <https://owasp.org/www-project-top-ten/>

## 维护信息

- 可执行层：`scripts/check_xss_sinks.py` 自研离线只读脚本；单元测试 `tests/test_check_xss_sinks.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 A / B / C（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
