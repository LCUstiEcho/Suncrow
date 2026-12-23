---
name: web-injection-review
description: >
  Trace untrusted input in web applications to interpreter sinks and decide whether SQL or NoSQL
  queries, shells, template and expression engines, LDAP/XPath filters, XML parsers or deserializers
  treat it as code. Confirms each class with harmless canary markers and minimal differential probes,
  then gives root-cause fixes. Use when auditing query building, search or report features, file
  converters, XML endpoints or legacy serialization for injection-type flaws on targets you are
  authorized to test. Not for access control, sessions or business logic (use web-authz-review), not
  for cross-site scripting (use web-xss-review), not for protocol-level API testing (use api-security).
---

# Web 注入类漏洞评审（input-to-interpreter review）

对自有或已获书面授权的 Web 应用做**按漏洞类别**的服务端注入评审：把每个不可信输入追到解释器 / 解析器
sink，用无害 canary 与最小差分探针证明「输入被当成了代码 / 查询 / 模板」，再给出根因修复。
产出：输入-汇点映射表、按类别的测试矩阵、带证据的发现清单（已确认 / 假设 / UNVERIFIED）、根因修复建议与回归用例。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不提供可直接武器化的 payload、绕过脚本或数据提取手法。

## 与相邻 skill 的分工

- `web-authz-review`：访问控制、会话、CSRF / CORS、上传、业务逻辑边界。它在 `WEB-IN4`（模板占位求值）、
  `WEB-IN6`（SSRF 入口级）、`WEB-UP5`（下载路径穿越）只做浅层检查；本 skill 只深化**服务端注入类**，不重复越权、
  会话与业务逻辑。SSRF 深度检查用 `web-ssrf-review`；路径穿越 / 文件包含的深度检查用 `web-file-access-review`
  （入口级仍由 `web-authz-review` 做）。
- `web-edge-review`：请求走私、重复参数解释差异、缓存投毒 / 欺骗与代理规范化归它；本 skill 保留 Host / CRLF /
  邮件头注入等「输入进入解释器或头字段」的类别。
- `web-xss-review`：浏览器端脚本注入（XSS）、CSP、sanitizer。本 skill 只看服务端解释器 / 解析器，不看前端渲染上下文。
- `api-security`：REST / GraphQL / WebSocket / SOAP 的协议层测试（令牌、限流、批量赋值、数据暴露）。纯 API 协议
  问题交给它；同一个输入如果在 API 里进入查询 / 命令 / 模板，仍按本 skill 的类别矩阵证明。
- `codeaudit`：有源码时用它做「可控输入 → 危险 sink」的数据流定位；本 skill 定义每一类**怎么无害证明、
  怎么排除误报、怎么定级与修复**。
- Suncrow 环境：确认的普通 Web finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权**：明确被测系统、环境（生产 / 预发 / 本地）、测试账号、时间窗、允许的动作与禁止动作。
  没有授权上下文时只做代码 / 配置层面的静态评审，**不发送任何测试输入**。
- **只证明「被求值 / 被解释」，不利用**：允许的证据形态是 canary 标记、算术求值（如模板占位 `7*7` 期望得到 `49`）、
  布尔差分、事先约定的极短时间差分、操作员自建回调 listener 收到的请求。拿到「输入进入了某个解释器」的证据即停。
- **不做**：导出 / 拖取真实数据、写文件或落 webshell、反弹 shell、执行系统命令、读取真实凭据或他人数据、
  直接拿公开 PoC / 利用脚本打生产、内存破坏类利用。
- **最小影响**：时序探针只做 1–2 次、秒级、不并发、不循环；先约定速率上限、停止条件与联系人。带写入或跨请求
  影响的用例（二次注入、存储型数据）只在自建的测试记录上做，结束后清理。
- **数据保护**：报告里不出现真实密钥、会话 cookie、个人数据或完整数据库报错中的业务数据；只留打码摘录、
  长度、哈希与 request id。

## Workflow

1. **范围、输入清单与基线**
   - 列出全部不可信输入：查询参数、路径段、表单与 JSON 字段（含嵌套 key 与数组）、HTTP 头（`Host`、
     `X-Forwarded-*`、`User-Agent`、`Referer`）、上传文件名与文件内容、Webhook / 回调体、第三方返回数据。
   - 标出会被**存储后再次消费**的输入（二次注入：后台任务、导出、报表、管理端搜索）。
   - 记录每个入口的正常响应作为基线：状态码、响应长度、关键字段、平均耗时、是否有缓存头。

2. **按类别建模：输入 → 变换 → sink**（检查表见 [`references/injection-checklist.md`](references/injection-checklist.md)）
   - 逐个功能问：这里的输入最终交给谁解释？数据库（SQL / NoSQL / ORM）、操作系统 shell、模板引擎、
     表达式语言、目录服务（LDAP）/ XPath、XML 解析器、反序列化器、日志或邮件头。
   - 记录防护现状：参数化查询 / ORM 绑定、允许列表、转义函数、模板沙箱、XML 解析器是否禁用外部实体、
     反序列化是否白名单、是否有 WAF（WAF 只是缓解，不是修复）。
   - 为每个「输入 × sink」写一行：入口、参数名、sink 类别、现有防护（代码 `file:line` 或黑盒观察）、
     候选用例编号、优先级。

3. **设计无害探针**（原则见 [`references/verification-and-evidence.md`](references/verification-and-evidence.md)）
   - 先做只读、低噪声、高信息量的类别：错误回显差异、算术占位是否被求值、布尔条件是否改变结果集大小
     （只观察「多 / 少一条自建测试记录」，不读取业务数据）。
   - 每个用例写：ID、sink 类别、无害输入描述、期望的安全行为、可观察信号、证据留存、是否需要额外授权。
   - 时间差分与回调 listener 仅在普通探针无法区分时使用，并先取得授权人同意；目标地址只能是操作员自建的 canary 服务。
   - 不提取数据、不枚举库表、不读服务器文件、不执行系统命令；证明「可被解释」就停止。

4. **执行与记录**
   - 每个用例记录：时间、账号 / 角色、入口与参数（脱敏）、无害输入摘要、基线 vs 实测差异（状态码、长度、
     关键字段、耗时）、是否被 WAF / 过滤器拦截、重复次数、request id。
   - 每条结论至少 2–3 次重复或写明样本量；时间差分要给出基线与实测的数值对比，不写「感觉变慢了」。
   - 命中真实数据、影响他人或系统不稳定时立即停止，只保留打码后的最小证据并通知授权联系人。

5. **判定、排除误报、定级**（口径与模板见 [`references/verification-and-evidence.md`](references/verification-and-evidence.md)）
   - `已确认（证据: …）`：有可观察的求值 / 解释效果，例如算术占位返回 `49`、布尔差分稳定改变结果集、
     自建 listener 收到由解析器发起的请求、延迟随最小探针可重复变化且基线稳定。
   - `假设（待验证）`：只有静态证据（源码拼接、配置缺失）而未能无害证明；`UNVERIFIED`：尝试过但无法区分。
   - 常见误报：输入只是被原样回显 / 进错误页；WAF 拦截页造成「差异」；缓存或 CDN 返回了别人的响应；
     网络抖动造成的耗时差；应用对非法输入统一报错但并未进入解释器。
   - 定级依据**已证明的影响**与前置条件：能否跨用户读取、能否影响其他数据、是否需要登录 / 交互、是否仅影响测试对象。
     不因为「属于注入类」就给高分。
   - 同一根因合并成一条发现（例如一处拼接影响多个入口时列受影响清单），不拆条凑数。

6. **根因修复与回归**
   - 修复落在根因：参数化查询 / ORM 绑定；无法参数化的标识符（表名、列名、排序方向）走允许列表；
     用 argv 形式的进程调用替代拼接 shell；用户模板与代码模板分离并在沙箱中渲染；表达式语言禁用或白名单；
     LDAP / XPath 过滤器做转义或改用结构化查询；XML 解析器禁用 DTD 与外部实体；避免对不可信数据做原生反序列化，
     改用带类型白名单的安全格式。
   - 边界校验与 WAF 只作纵深防御，不写成唯一修复；数据库 / 进程 / 解析器账号最小权限可降低影响但不是修复。
   - 回归：用同一套无害 canary 用例复测，并建议补一条自动化测试（单元或集成）防回归。

7. **交接**
   - 每条发现写：ID、标题、sink 类别、状态与证据、严重度、受影响入口与参数、根因（`file:line` 或黑盒推断）、
     前置条件、无害复现步骤、修复建议、回归用例。
   - Suncrow 环境：交给 `vuln-triage` 与 `pentest-report`；本 skill 不替操作员改状态。

## Evidence and Uncertainty

- 每条结论附来源：请求 / 响应摘要 + 时间 + request id + 账号角色，或代码 `file:line`、配置项、日志片段。
- 严格区分：`已确认（证据: …）` 必须有可观察输出或可定位配置；`假设（待验证）` 是基于架构的推断；
  `UNVERIFIED` 是尝试后无法证实；`UNABLE TO CITE` 是想写但没有来源。
- 「输入被回显」不是注入证据；「报错页出现数据库关键字」要区分真实数据库错误与通用错误模板。
- 不编造 CVE、CWE 编号、数据库版本、请求 id、响应内容或错误信息；外部分类只写名称并链接官方页面。

## Verification

- [ ] 书面授权与范围、速率、停止条件已确认并记录；实际执行没有越出范围。
- [ ] 输入-汇点映射覆盖每个不可信入口与所有解释器类别；二次注入（存储后再消费）已单独标注。
- [ ] 每个「已确认」都有可观察的求值 / 解释证据，并做过基线与误报排除；没有使用数据提取、写文件或命令执行。
- [ ] 测试矩阵每个用例都有无害输入、期望行为、可观察信号与证据引用；带副作用的用例已获批准。
- [ ] 严重度依据已证明的影响与前置条件；修复建议落在参数化 / 不拼接 / 禁用危险解析等根因层，并有回归用例。
- [ ] 报告与附录不含未脱敏的凭据、个人数据或业务数据；测试中创建的数据已清理。
- [ ] 记录了评审日期、被测版本 / commit 与所用工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_source_sinks.py`](scripts/check_source_sinks.py) 是本 skill 自带的只读、离线检查脚本：只对本地源码做危险 sink 文本扫描，不带 payload、不发探针、不修改输入。

```bash
python skills/web-injection-review/scripts/check_source_sinks.py --path ./src
python skills/web-injection-review/scripts/check_source_sinks.py --path app.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 模板与反序列化 sink 使用 balanced 调用扫描：能识别跨行 `render_template_string(request.get_json()...)` 和 `pickle.loads(...)`；静态 `Template("literal").render(...)` 不再误报，跨行 `yaml.load(..., Loader=yaml.SafeLoader)` 不算不安全反序列化。
- 输出只是**启发式候选**（例如同一行出现 SQL 与拼接并不等于一定可利用），必须结合数据流与上下文人工确认；单元测试 `tests/test_check_source_sinks.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/injection-checklist.md`](references/injection-checklist.md) — 按类别（SQL / NoSQL / 命令 / 模板 / 表达式 /
  LDAP / XPath / XXE / 反序列化 / 头注入 / 二次注入）的 sink 位置、无害验证思路、期望行为与误报陷阱。
- [`references/verification-and-evidence.md`](references/verification-and-evidence.md) — 无害探针设计原则、假阳性排除、
  定级口径、证据与发现模板。

外部文档（只作概念映射，以官方最新版本为准）：

- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- OWASP Injection Prevention Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Injection_Prevention_Cheat_Sheet.html>
- OWASP SQL Injection Prevention Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/SQL_Injection_Prevention_Cheat_Sheet.html>
- OWASP OS Command Injection Defense Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/OS_Command_Injection_Defense_Cheat_Sheet.html>
- OWASP XML External Entity Prevention Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/XML_External_Entity_Prevention_Cheat_Sheet.html>
- OWASP Deserialization Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Deserialization_Cheat_Sheet.html>
- MITRE CWE — <https://cwe.mitre.org/>

## 维护信息

- 可执行层：`scripts/check_source_sinks.py` 自研离线只读脚本；单元测试 `tests/test_check_source_sinks.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 A / B / C（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
