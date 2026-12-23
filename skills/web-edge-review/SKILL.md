---
name: web-edge-review
description: >
  Authorized, evidence-first review of HTTP edge behavior across clients, reverse proxies, CDNs,
  load balancers and origin servers: request framing and desynchronization (request smuggling),
  duplicate parameter interpretation (HTTP parameter pollution), cache poisoning and cache
  deception, normalization differences, and forwarding or Host header trust. Confirms findings
  only with owned canaries in isolated or explicitly approved environments. Use when asked to
  audit proxy/CDN normalization, caching rules, or HTTP parsing boundaries. Not for access
  control or business logic (use web-authz-review), not for interpreter injection (use
  web-injection-review), not for CSP or XSS (use web-xss-review), and never for shared production
  caches, live user traffic, or targets without written authorization.
---

# Web 边缘与 HTTP 协议评审（edge parsing / cache review）

对自有或已获书面授权的 Web 边缘链路做一次**先画拓扑、再建基线、最后做最小差分验证**的安全评审：
重点检查客户端、CDN / WAF、反向代理、负载均衡与源站之间的 HTTP 解析、规范化、路由、缓存键和信任边界
是否一致。产出：边界拓扑、测试矩阵、带证据的发现清单（已确认 / 假设 / UNVERIFIED）、严重度与根因修复建议。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不提供可直接武器化的 payload、绕过脚本或跨用户投毒步骤。

## 与相邻 skill 的分工

- `web-authz-review`：访问控制、会话、CSRF / CORS、上传与业务逻辑；它只把缓存与浏览器侧逻辑作为浅层观察。
  本 skill 深化**边缘解析、路由、缓存与代理信任**，不重复越权、会话和业务逻辑。
- `web-injection-review`：服务端解释器注入与 Host / CRLF 头注入。若输入最终进入 SQL、命令、模板等解释器，
  归前者；若问题出在**代理与源站对同一 HTTP 请求理解不同、缓存键缺失或规范化不一致**，归本 skill。
- `web-file-access-review`：应用层的路径遍历、文件包含与归档解压。若问题是应用把用户输入当文件路径使用，归它；
  若问题是代理 / 源站对路径的归一化或路由理解不同，归本 skill。
- `web-xss-review`：浏览器渲染上下文、净化器、CSP 与 Trusted Types。缓存投毒若只是把恶意内容放大，
  仍需分别在 `web-xss-review` 判断内容注入；本 skill 只证明缓存层是否按预期存储 / 复用响应。
- `api-security`：REST / GraphQL / WebSocket / SOAP 的协议层 API 测试。纯 API 授权与输入校验归它；
  网关 / 代理的请求解析差异仍归本 skill。
- `codeaudit`：有源码时定位代理配置、路由、缓存中间件与解析器；本 skill 定义如何用无害观测验证。
- Suncrow 环境：已确认的普通 Web finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权**：明确被测域名、边缘与源站组件、环境（隔离实验 / 预发 / 生产）、允许与禁止的动作、时间窗、
  速率、是否允许改变缓存状态、停止条件与联系人。没有授权上下文时只做配置与代码静态评审，**不发送测试输入**。
- **优先隔离环境**：请求走私、缓存投毒与缓存欺骗可能影响共享连接、共享缓存或其他用户。默认只在自建隔离环境
  或专用测试域名中验证；不得对公共 CDN、生产缓存或真实用户流量做投毒、队列污染或跨连接实验。
- **自有 canary**：只使用操作员控制的测试域名、测试对象和唯一标记（`CANARY-<随机串>`）；缓存验证使用专用路径 /
  主机与短 TTL，确认测试后按授权方式清理或等待自然过期。不要留下会影响他人的缓存状态。
- **最小差分**：每次只改变一个变量（头部、分隔符、编码、路径形态或重复参数），记录基线、变体与重复次数。
  一旦观察到他方流量、真实敏感数据或源站 / 缓存不稳定，立即停止并保留打码后的最小证据。
- **不做**：不读取真实用户数据或凭据；不写 webshell；不利用缓存投毒分发脚本、钓鱼或持久化内容；
  不进行内网扫描、端口扫描、拒绝服务或大规模枚举；不把测试请求发送到第三方域名。
- **数据保护**：报告里不出现完整 Cookie / token、个人数据或可复用的完整请求；只保留脱敏后的请求行、头字段摘要、
  状态码、响应头、时间、request id 与 canary 标记。

## Workflow

1. **确认拓扑、协议与信任边界**
   - 画出链路：客户端 → CDN / WAF → 负载均衡 / 反向代理 → 应用 / API → 内部服务；标出 TLS 终止点、
     HTTP 版本（HTTP/1.1、HTTP/2、HTTP/3）、连接复用、缓存层、认证层与响应生成者。
   - 确认哪些层会改写路径、查询参数、Host / `X-Forwarded-*`、`Forwarded`、`Via`、`X-Cache` 等头；
     哪些层决定路由、缓存键和访问控制。
   - 记录本次允许触碰的资产与明确的禁止项；没有明确许可的组件只做配置审阅，不向其发测试请求。

2. **建立基线与 canary**
   - 为每个被测功能建立正常请求基线：方法、路径、查询 / 表单结构、状态码、响应长度、关键头、缓存状态、
     响应时间、连接是否关闭；用同一测试账号与专用对象。
   - 创建唯一 canary：请求路径 / 测试对象名 / 响应头中放 `CANARY-<随机串>`；缓存测试用专用测试路径、
     可识别的低 TTL 和操作员控制的回调 listener。不要把 canary 写入共享生产缓存或真实用户对象。
   - 先确认缓存状态可观察：`Age`、`X-Cache`、`Via`、缓存命中 / 未命中响应头、源站访问日志或平台审计日志。
     不同 CDN 的头名不同，只记录实际观察到的字段。

3. **建模：同一请求在各层如何被解释**（检查表见 [`references/edge-protocol-checklist.md`](references/edge-protocol-checklist.md)）
   - **请求分帧**：Content-Length、Transfer-Encoding、hop-by-hop 头、行结束符、头折叠 / 空白、
     HTTP/1.1 与 HTTP/2 的转换、请求体终止与超时。问：代理和源站是否用同一规则决定请求边界？
   - **规范化与路由**：路径大小写、尾斜杠、点段、双重编码、扩展名、分隔符、Unicode 归一化、主机名与端口。
     问：路由、鉴权、缓存、日志是否对同一路径得到同一结论？
   - **重复参数（HPP）**：查询串、表单、JSON 重复键、数组与标量、分号 / 逗号分隔。问：WAF、框架、业务代码
     各自取第一个、最后一个还是合并成数组？只用无害值验证解释差异，不绕过真实校验去访问他人数据。
   - **Host 与转发头**：Host、`X-Forwarded-Host`、`X-Forwarded-Proto`、`X-Forwarded-For`、`Forwarded`、
     `X-Original-URL`、`X-Rewrite-URL` 等；问：哪些头只在可信代理边界内被接受？是否进入绝对 URL、
     重定向、缓存键、密码重置、路由或审计日志？

4. **设计测试矩阵**
   - 每行写：ID、层与组件、输入变量、无害 canary、期望的安全行为、可观察信号、证据留存、优先级、
     是否需要额外授权。优先静态核对与只读观察，再做低副作用差分。
   - HPP 使用同一自建测试对象与无害值（例如两个不同的 canary 标记），只观察应用实际采用哪一个；
     不把差异直接等同于漏洞，必须证明它影响安全决策（鉴权、过滤、路由、缓存或输出）。
   - 缓存检查分三类：缓存键是否包含所有安全相关输入、敏感响应是否被缓存、路径 / 主机规范化是否能让
     同一 URL 命中不同语义（缓存欺骗）。只在操作员自有账号与专用路径上验证。
   - 请求走私只在隔离实验或明确批准专用环境执行，且采用最小、可归因的差分：记录连接、请求顺序、
     基线与变体、是否出现非预期响应 / 超时 / 连接关闭。**不要向共享代理发送可能污染他人请求的序列**；
     无法保证隔离时只做配置 / 源码评审并写 `UNVERIFIED`。

5. **执行、记录与排除误报**
   - 每个用例记录：时间、账号 / 角色、入口、完整 URL 的脱敏形式、请求方法与关键头摘要、请求体摘要、
     基线 vs 实测（状态码、长度、缓存头、关键字段、耗时）、重复次数、request id、源站 / 边缘日志（如有）。
   - 确认规则：同一差异至少重复 2–3 次或说明样本量；且能由被测层解释（例如源站日志显示收到不同路径，
     或缓存第二次返回了操作员 canary），而不是浏览器、插件、WAF 拦截页、网络抖动或缓存预热导致。
   - 常见误报：CDN 命中状态头不透明；WAF 返回统一 403；代理自动合并 / 删除重复参数；应用将非法值静默丢弃；
     连接被复用但响应顺序正常；缓存已过期或由不同 PoP 命中。逐项写明排除依据。

6. **判定、定级与报告**
   - 状态：`已确认（证据: …）` 必须有可观察的解析 / 路由 / 缓存差异；`假设（待验证）` 是静态配置或架构推断；
     `UNVERIFIED` 是尝试后无法隔离或无法确认；`UNABLE TO CITE` 是想写但无来源。
   - 定级只看**已证明影响**与前置条件：能否影响其他用户、是否跨认证边界、是否能持久化缓存内容、
     是否需要特殊网络位置或交互。仅发现 HPP 差异、仅看到不同状态码或仅看到缓存头变化，不直接定为高危。
   - 把同一根因合并为一条发现（例如当前端与源站之间的路径规范化用于路由、鉴权与缓存时），列出受影响入口、
     前置条件和复现步骤的无害化版本；报告不提供可直接利用的走私序列或缓存投毒内容。

7. **修复与回归**
   - 协议层：拒绝同时存在且互相矛盾的 Content-Length / Transfer-Encoding；禁止非法 / 多重分帧；
     统一 HTTP 版本转换规则；严格限制 hop-by-hop 头；启用连接 / 请求体超时与大小限制；升级存在解析差异的组件。
   - 规范化：路径、主机、查询参数只在入口规范化一次，并让路由、鉴权、缓存、日志共享同一结果；拒绝歧义形态，
     不要静默修正到不同语义；对重复参数与 JSON 重复键使用严格策略。
   - 缓存：缓存键覆盖所有影响响应的安全相关输入；不缓存带认证 / 敏感数据的响应或按用户隔离；正确设置
     `Vary`、`Cache-Control`、`private` / `no-store`；规范化不一致的路径绝不进入共享缓存；提供快速清除能力。
   - 信任边界：只接受来自已知代理的转发头；Host / 外部域名使用允许列表；绝对 URL 与重定向由服务端配置生成；
     对不同层做同一组回归用例。
   - 回归：保留无害 canary 用例与配置断言，修复后复测并记录修复前 / 后结果；请求走私与缓存相关回归只在隔离环境运行。

## Evidence and Uncertainty

- 每条结论附来源：请求 / 响应摘要 + 时间 + request id + 账号角色 + 缓存 / 代理层信息，或配置 `file:line`、源站日志片段。
- 严格区分：`已确认（证据: …）` 必须有可观察解析 / 路由 / 缓存差异；`假设（待验证）` 是基于配置或架构的推断；
  `UNVERIFIED` 是尝试后无法确认；`UNABLE TO CITE` 是想写但没有来源。
- 不编造 CDN / 代理厂商、版本、缓存命中状态、请求 id、响应头或日志；外部规范只写名称并链接官方页面。

## Verification

- [ ] 书面授权、被测拓扑、允许触碰的层与停止条件已记录；没有触碰共享生产缓存、真实用户或其他域名。
- [ ] 基线与 canary 使用专用对象和可观察的缓存 / 源站信号；测试后已清理测试状态或按授权方式过期。
- [ ] 请求分帧、规范化、HPP、Host / 转发头与缓存键均已按适用性建模；请求走私只在隔离或明确批准环境执行。
- [ ] 每个「已确认」都有可重复的基线 vs 变体差异，并排除了 WAF、浏览器、缓存预热、PoP 差异与网络抖动。
- [ ] 严重度依据已证明影响与前置条件；没有把 HPP 差异或缓存头变化直接夸大为跨用户影响。
- [ ] 修复建议覆盖协议、规范化、缓存、代理信任与回归用例；报告不含未脱敏凭据或可复用投毒内容。
- [ ] 记录了评审日期、被测版本 / commit、代理 / CDN 与工具版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_edge_config.py`](scripts/check_edge_config.py) 是本 skill 自带的只读、离线检查脚本：只解析本地 nginx / Traefik / Varnish 风格配置文件，不发送请求、不清缓存、不修改输入。

```bash
python skills/web-edge-review/scripts/check_edge_config.py --config nginx.conf
python skills/web-edge-review/scripts/check_edge_config.py --config ./edge --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合真实代理拓扑与缓存行为人工确认；单元测试 `tests/test_check_edge_config.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/edge-protocol-checklist.md`](references/edge-protocol-checklist.md) — 请求分帧、路径 / 主机规范化、HPP、
  Host / 转发头与请求走私的安全检查表、误报陷阱和记录模板。
- [`references/cache-review-checklist.md`](references/cache-review-checklist.md) — 缓存键、缓存投毒 / 欺骗、
  敏感响应缓存、清理与隔离验证检查表。

外部文档（只作概念映射，以官方最新版本为准）：

- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- OWASP WSTG — HTTP Request Smuggling — <https://wstg.owasp.org/latest/11-Injection/20-HTTP_Request_Smuggling/>
- OWASP Cache Poisoning — <https://owasp.org/www-community/attacks/Cache_Poisoning>
- RFC 9110 HTTP Semantics — <https://www.rfc-editor.org/rfc/rfc9110>
- RFC 9111 HTTP Caching — <https://www.rfc-editor.org/rfc/rfc9111>
- RFC 9112 HTTP/1.1 — <https://www.rfc-editor.org/rfc/rfc9112>
- RFC 9113 HTTP/2 — <https://www.rfc-editor.org/rfc/rfc9113>
- MITRE CWE — <https://cwe.mitre.org/>

## 维护信息

- 可执行层：`scripts/check_edge_config.py` 自研离线只读脚本；单元测试 `tests/test_check_edge_config.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 B `exploiting-http-request-smuggling`、`performing-http-parameter-pollution-attack`、
  `performing-web-cache-poisoning-attack`、`performing-web-cache-deception-attack`（`mukul975/Anthropic-Cybersecurity-Skills`，
  Apache-2.0，commit `87435c9`）；覆盖核对另参考 C `web-modern-protocols.md`（无 LICENSE 文件，仅主题方向，不复制任何正文）。
  均为 `Inspired by ... reference only, no text copied`；正文与 references 均为自有措辞。
