---
name: web-ssrf-review
description: >
  Authorized, evidence-first review of server-side request forgery in web and API features that
  fetch remote resources: URL importers, image/PDF/HTML renderers, link previews, webhooks,
  feed parsers and integration connectors. Maps each input to its outbound-request sink, checks
  scheme, host/IP, redirect, DNS pinning and egress controls, and proves issues only with
  operator-owned canary endpoints. Use when asked to audit SSRF controls or a URL-fetching
  feature. Not for XXE (use web-injection-review), access control or business logic (use
  web-authz-review), or general proxy parsing/caching (use web-edge-review); never scan internal
  networks, touch cloud metadata, or test targets without written authorization.
---

# Web SSRF 专项评审（server-side outbound request review）

对自有或已获书面授权的 Web / API 功能做一次**输入 → 出站请求 → 目标校验 → 响应处理**的 SSRF 评审：
找出哪些用户可控输入会导致服务端发起网络请求，验证协议、主机、IP、重定向、DNS 与出站策略是否有效，
并用**操作员自建 canary 服务**做最小证明。产出：出站请求面清单、测试矩阵、带证据的发现（已确认 / 假设 / UNVERIFIED）、
严重度、根因修复与回归用例。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不提供内网扫描、云元数据读取、端口扫描或武器化利用步骤。

## 与相邻 skill 的分工

- `web-authz-review`：访问控制、会话、上传、业务逻辑与浏览器端信息暴露。它只在 `WEB-IN6` 做一条 SSRF 浅层检查；
  本 skill 深化出站请求链路与 SSRF 控制，不重复越权和业务逻辑。
- `web-injection-review`：XML 外部实体（XXE）、命令 / 模板注入和头注入。XXE 是独立解析器问题，
  由前者负责；若 XXE 还能触发服务端网络请求，分别记录根因并交叉引用，不合并成一条模糊发现。
- `web-edge-review`：反向代理 / CDN 的 HTTP 解析、路由与缓存边界。URL 抓取经过出口代理时，
  代理规范化差异归前者的范围内审查；本 skill 负责业务代码为何发起和接受该出站请求。
- `api-security`：API 协议层的认证、授权、限流与批量赋值；如果 API 参数触发服务端 URL 抓取，
  入口枚举可从它借力，SSRF 证明仍按本 skill 执行。
- `codeaudit`：有源码时定位 URL fetch / HTTP 客户端 / 重定向 / DNS 解析 / egress 配置；本 skill 定义安全验证、误报排除与定级。
- Suncrow 环境：确认的普通 Web finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权**：明确被测系统、环境、允许测试的输入、可用测试账号、时间窗、允许请求的 canary 域名 /
  IP、速率上限、禁止访问的目标（特别是内网、云元数据、管理端口）与停止条件。没有授权上下文时只做源码 / 配置静态评审，
  **不发送任何 URL 输入**。
- **只访问自有 canary**：默认只让目标访问操作员控制的 HTTP / DNS listener 与测试域名；记录回调来源时间、
  path / query 中的唯一 `CANARY-<随机串>`、目标请求 id。不得把输入指向内网网段、云元数据、第三方站点或真实用户。
- **不扫描、不探测、不提取**：不做端口 / 主机枚举、目录爆破、内网服务识别、云凭据读取、响应体抓取或协议滥用。
  如果授权范围明确包含某个内部测试服务，也只能访问事先列出的地址并做最小无损验证。
- **最小影响与速率**：先约定请求速率、并发、次数与超时；每个 URL 输入先做一次无害 canary，再做必要的差分。
  遇到真实内部响应、敏感数据、第三方流量或系统不稳定，立即停止并只保留打码后的最小证据。
- **不提供绕过清单**：只说明需要验证的控制类别（IP 表示、重定向、DNS、协议白名单等），不把可直接复制的绕过 payload
  或扫描脚本写进技能；报告只保留证明根因所需的抽象描述与无害 canary。
- **数据保护**：不记录真实 Cookie / token / 云凭据 / 个人数据；必要证据只保留哈希、长度、状态码与脱敏摘要。

## Workflow

1. **范围与 URL 输入清单**
   - 列出所有会让服务端发起网络请求的入口：URL 导入 / 预览 / 抓取、图片 / 头像代理、PDF / HTML 渲染、
     Webhook 回调、RSS / 订阅、文件从 URL 下载、远程模板 / 插件、集成连接器、GraphQL 字段和后台任务。
   - 对每个入口记录：参数名与位置、协议 / 数据结构、是否允许匿名、是否需要特定角色、响应是否回显、
     是否存库或异步执行（盲 SSRF）。
   - 确认目标环境是否有出口代理、NAT、DNS 解析器、元数据服务、Kubernetes 服务网或受限出站策略；
     这些是评审对象，不是待扫描的目标。

2. **建模：输入 → 校验 → 解析 → 连接 → 响应**
   - 画出每个功能的实际数据流：用户 URL → schema / 字符串校验 → URL 解析与规范化 → scheme / host 允许列表 →
     DNS 解析 → IP 检查 → 建立连接 → 重定向处理 → 读取响应 → 返回 / 存储 / 错误处理。
   - 标出每一步由谁执行：CDN / WAF、API 网关、应用框架、业务代码、HTTP 客户端、出口代理 / OS 网络栈。
   - 记录现有控制：允许的 scheme（如仅 https）、主机 / 端口白名单、IP 黑名单实现方式、解析与连接是否使用同一结果、
     是否允许重定向及最大跳数、DNS 重绑定防护、认证信息是否随请求发送、响应大小 / 类型 / 超时限制。

3. **按控制面列检查表**（见 [`references/ssrf-checklist.md`](references/ssrf-checklist.md)）
   - **目标范围**：回环、私有网络、链路本地 / 云元数据、未指定地址、组播 / 保留地址、IPv6 本地与 IPv4 映射地址、
     操作员 canary 域名；只检查实现是否拒绝，不在未授权环境实际探测。
   - **解析一致性**：字符串校验与实际连接是否使用同一解析结果；用户信息、端口、片段、编码字符、尾点、
     大小写、国际化域名、重定向后 URL 是否被重新校验。
   - **DNS 与重定向**：DNS 解析发生在何时；是否固定已解析 IP 到连接；TTL / 重绑定窗口；重定向每一跳是否重新走全部校验；
     是否允许从 https 降到 http 或跨到不同主机。
   - **协议与凭据**：仅允许预期协议；禁止文件 / 进程 / 原始套接字 / 非 HTTP 协议被当作抓取目标；
     URL 中嵌入的凭据、Cookie、Authorization、内部代理变量是否会被带出；响应是否可能包含内部头或 token。
   - **出站与元数据**：网络层的 egress allowlist / 防火墙 / 安全组是否作为第二道控制；云元数据服务是否启用强身份、
     限制可达范围；容器 / 无服务器运行时的出口策略是否覆盖。

4. **设计授权验证用例**
   - 每个用例写：ID、功能入口、URL 输入、允许的目标、canary 形式、期望的安全行为、可观察信号（listener / 日志 /
     响应摘要）、是否需要额外授权、优先级。
   - 第一层只验证「服务端是否发起请求」：让目标请求操作员自建 listener，观察是否收到带唯一 canary 的请求；
     同时用浏览器 / 前端网络记录确认不是客户端直接请求。
   - 第二层验证「是否按策略拒绝」：在书面授权且使用操作员自建测试地址的前提下，验证 scheme、主机 / 端口、
     DNS 解析结果、重定向与响应处理控制；**不**把测试指向内网、元数据地址或第三方。
   - 盲 SSRF 只用自建 DNS / HTTP listener 的回调作为证据；时间差异仅作辅助，必须排除网络抖动、重试与队列延迟。
   - 异步 / 存库功能要证明任务确实执行，并关联作业 id、时间线、目标请求 id；不要只看接口返回成功。

5. **执行与记录**
   - 每个用例记录：时间、账号 / 角色、入口与参数（脱敏）、目标 URL 仅保留 canary 主机 / path 摘要、
     listener 回调时间 / 来源 / 请求头摘要、应用响应、任务 id / request id、重复次数、是否经过代理。
   - 只有在**操作员 listener 收到来自目标环境的请求**，且排除客户端 / 浏览器 / 扫描器 / 探针自身请求后，才可写
     `已确认（证据: …）`。如果请求被出口策略阻断，写 `UNVERIFIED` 并说明阻断点，不要推断内部可达。
   - 若目标返回了内部响应，立即停止扩大读取；只记录状态码、响应长度、内容类型与打码后的最小 canary 证据，
     不展示真实内部数据。

6. **判定、误报排除与定级**
   - 常见误报：应用只回显 URL 而未发起请求；浏览器侧直接抓取；CDN / WAF / 安全扫描器主动探测；
     HTTP 客户端重试或预取导致重复回调；出口代理拦截后返回通用错误；DNS 解析失败。
   - 用「客户端网络记录 + listener 记录 + 应用 / 网关日志 + 唯一 canary」四方对齐；至少重复 2 次，或说明为什么只能一次。
   - 定级依据已证明影响：服务端能否访问不应访问的网络位置、能读取多少响应、是否带认证上下文、是否能影响其他用户、
     是否有回显 / 盲 / 半盲差异。仅能访问操作员 canary 不等于高危；仅「允许外部 URL」不等于 SSRF。
   - 不把端口扫描结果、内网拓扑、云元数据内容或凭据作为报告内容；只描述在授权范围内证明的最小影响与根因。

7. **修复与回归**
   - **允许列表**：按业务需要限制 scheme、主机名与端口；不要只依赖字符串前缀 / 黑名单 / 正则。
   - **解析后校验并固定连接**：统一 URL 解析器，拒绝歧义格式；解析 DNS 后校验最终 IP，连接时使用同一已校验 IP /
     受控解析器，避免再次解析导致 DNS 重绑定；对每一跳重定向重新执行完整校验并限制跳数与 scheme。
   - **网络层兜底**：默认拒绝出站，只放行业务必需的域名 / IP / 端口；分离抓取服务与核心内网，限制访问云元数据；
     对 DNS、连接、读取设置超时、大小与并发上限。
   - **减少响应暴露**：不把远程响应原样返回给用户；限制 Content-Type、大小、字符集与敏感头；避免把 URL 凭据、
     Cookie、Authorization 或内部代理配置带出。
   - **回归**：保留无害 canary 用例与配置断言，修复后复测并记录修复前 / 后结果；不要以「WAF 拦截」代替根因修复。

## Evidence and Uncertainty

- 每条结论附来源：listener 回调记录 + 时间 + 唯一 canary + 目标 request id，或应用 / 网关日志、代码 `file:line`、配置项。
- 严格区分：`已确认（证据: …）` 必须有来自目标环境的可观察请求或可定位配置；`假设（待验证）` 是基于代码 / 架构的推断；
  `UNVERIFIED` 是尝试后被出口策略阻断或无法隔离；`UNABLE TO CITE` 是想写但没有来源。
- 不编造内网主机名、云元数据响应、端口状态、请求 id、IP 或凭据；外部分类只写名称并链接官方页面。

## Verification

- [ ] 书面授权、允许的 canary 域名 / IP、速率、禁止目标和停止条件已记录；实际未访问内网、元数据或第三方。
- [ ] 出站请求面清单覆盖同步 / 异步 / 盲 SSRF 功能；每个输入都有 sink、校验链与 response 处理说明。
- [ ] 每个「已确认」都有目标环境到操作员 listener 的回调证据，并排除客户端、浏览器、扫描器与探针自身请求。
- [ ] IP / scheme / host / port / 重定向 / DNS 绑定 / egress / 响应处理均已按适用性检查；没有把允许外部 URL 当 SSRF。
- [ ] 严重度依据已证明影响与前置条件；没有进行内网扫描、元数据读取、端口枚举或数据提取。
- [ ] 修复建议覆盖允许列表、解析后固定 IP、每跳重定向校验、网络层 egress、响应限制与回归用例。
- [ ] 报告不含未脱敏凭据 / 个人数据，测试 listener 与测试数据已清理；记录了评审日期与实际版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_url_allowlist.py`](scripts/check_url_allowlist.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地源码 / 配置文本中的 fetch 调用与白名单写法，不发请求、不做 DNS 解析、不修改输入。

```bash
python skills/web-ssrf-review/scripts/check_url_allowlist.py --path ./src
python skills/web-ssrf-review/scripts/check_url_allowlist.py --path fetcher.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输入识别覆盖 `request.get_json()` / `request.get_data()`、Flask / Express / Go / Java 常见参数入口；fetch 调用支持 `session` / `client` / `http_client` 以及跨行 balanced 调用，不只匹配单行 `requests.get(...)`。
- 输出只是**启发式候选**，必须结合出站网络策略、解析后的 IP 校验等实际控制人工确认；单元测试 `tests/test_check_url_allowlist.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/ssrf-checklist.md`](references/ssrf-checklist.md) — URL 输入面、目标分类、scheme / IP / DNS / 重定向、
  云元数据、盲 SSRF 与出站策略的检查表及误报陷阱。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — canary listener 验证、
  证据分级、严重度口径、修复与回归模板。

外部文档（只作概念映射，以官方最新版本为准）：

- OWASP Server-Side Request Forgery Prevention Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html>
- OWASP Server-Side Request Forgery — <https://owasp.org/www-community/attacks/Server_Side_Request_Forgery>
- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- MITRE CWE-918 — <https://cwe.mitre.org/data/definitions/918.html>

## 维护信息

- 可执行层：`scripts/check_url_allowlist.py` 自研离线只读脚本；单元测试 `tests/test_check_url_allowlist.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 B `exploiting-server-side-request-forgery`、`performing-blind-ssrf-exploitation`、
  `performing-ssrf-vulnerability-exploitation`（`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit `87435c9`；
  另参考 C `web-ssrf-misc.md` 的主题范围，无 LICENSE 文件、不复制任何正文）。均为
  `Inspired by ... reference only, no text copied`；正文与 references 均为自有措辞。
