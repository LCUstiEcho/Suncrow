---
name: web-file-access-review
description: >
  Authorized, evidence-first review of filesystem access in web applications: path traversal, local
  and remote file inclusion, template or view selection by path, static file serving, download and
  export endpoints, archive extraction and file-processing features. Maps each user-controlled
  path, filename or archive entry to its filesystem sink and checks decoding, canonicalization,
  allow-lists, base-directory confinement, symlink handling and include settings, proving issues
  only with operator-owned canary files. Use when asked to audit file read or write paths,
  file-inclusion controls or download / archive extraction. Not for access control, sessions or
  upload validation (use web-authz-review), interpreter injection (use web-injection-review),
  URL-fetch SSRF (use web-ssrf-review) or edge normalization (use web-edge-review); never read real
  system files, credentials or other users' data.
---

# Web 文件访问与路径遍历评审（filesystem access review）

对自有或已获书面授权的 Web 应用做一次**用户可控路径 / 文件名 → 规范化 → 校验 → 文件系统 sink** 的评审：
覆盖路径遍历、本地 / 远程文件包含、按路径选择模板或视图、静态文件服务、下载 / 导出、归档解压与文件处理等场景。
用**操作员自建测试目录内的 canary 文件**做最小证明。产出：输入 → sink 映射、测试矩阵、带证据的发现
（已确认 / 假设 / UNVERIFIED）、严重度、根因修复与回归用例。
本 skill 与 Suncrow 无关，可在任意环境使用；只做授权测试，不读取系统文件、凭据或他人数据，
不提供 webshell、任意文件读取或利用链的武器化步骤。

## 与相邻 skill 的分工

- `web-authz-review`：访问控制、会话、CSRF / CORS、上传与业务逻辑。它在 `WEB-UP5` 只做下载接口的入口级路径穿越检查；
  本 skill 深化文件访问链路（路径规范化、包含 / 包装器、归档解压、静态服务、模板选择），不重复越权与业务逻辑。
  同一功能若同时存在越权访问与路径穿越，分别记录根因并交叉引用。
- `web-injection-review`：服务端解释器注入（SQL / 命令 / 模板 / 表达式 / LDAP / XPath / XXE / 反序列化 / 头注入）。
  若输入被 include 进模板引擎并被当作模板代码求值，模板注入归它；仅「选择哪个模板文件 / 读取哪个文件」归本 skill。
- `web-ssrf-review`：由 URL 触发服务端出站请求（含通过 `http(s)://` 等远程 URL 的包含 / 抓取）。
  出站请求控制面由 `web-ssrf-review` 评审；本 skill 只评 include 机制本身与路径控制，远程获取部分交叉引用。
- `web-edge-review`：反向代理 / CDN 的路径规范化、路由与缓存边界。边缘与源站对路径理解不一致导致的绕过归它；
  应用层文件访问控制归本 skill。
- `web-xss-review`：文件内容被浏览器渲染时的 XSS（如 SVG / HTML 预览）。本 skill 不评浏览器渲染上下文。
- `api-security`：API 协议层测试；若 API 参数是文件路径 / 文件名，入口枚举可借力，文件访问证明仍按本 skill。
- `codeaudit`：有源码时定位「路径输入 → 文件系统 sink」、模板根、静态根、解压逻辑与相关配置；本 skill 定义无害验证、
  误报排除、定级与修复。
- Suncrow 环境：确认的普通 Web finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权**：明确被测系统、环境、允许测试的接口、测试账号、时间窗、允许创建测试文件的位置、
  禁止访问的路径（系统目录、配置、密钥、其他用户数据）、速率上限与停止条件。没有授权上下文时只做源码 / 配置静态评审，
  **不发送任何路径输入**。
- **只读写自建 canary**：验证目标只能是操作员在测试目录内创建的 `CANARY-<随机串>` 文件，以及允许目录外、
  同样由操作员预置的第二个 canary 文件；证明是否能跨出允许目录。不读取系统文件（口令文件、配置、密钥、日志），
  不访问其他用户文件，不落 webshell，不写可执行文件。
- **包含类只用自建目标**：本地包含的证明目标是自建测试文件（观察 canary 标记是否被包含并回显）；远程包含只指向
  操作员自建 listener，并按 `web-ssrf-review` 的出站边界执行。不得用日志投毒、会话文件、上传文件等组合链去武器化。
- **最小影响**：每个用例只做少量确定性请求；不在共享目录创建 / 删除文件；涉及写入或解压的验证只在自建测试目录 /
  自建测试归档内进行，结束后清理。
- **数据保护**：报告不贴真实文件内容、目录清单、密钥或个人数据；只留 canary 摘要、状态码、长度、时间与 request id。

## Workflow

1. **范围与文件访问输入面清单**
   - 列出所有用户可控的文件系统输入：路径 / 文件名参数（查询、路径段、JSON、表单）、上传文件名、模板 / 视图名、
     语言 / 区域 / 主题 / 插件选择、导出文件名、归档条目、图片 / PDF 处理参数、静态文件路由、下载 / 预览接口、
     日志 / 报表读取、配置导入。
   - 标记每个入口：参数位置、是否匿名、角色要求、响应是否回显、是否有差异、是否异步、是否跨用户共享。
   - 记录正常请求基线：状态码、响应长度、内容类型、关键字段、耗时。

2. **建模：输入 → 规范化 → 校验 → 访问**
   - 画出每个功能的路径生命周期：原始输入 → 解码（URL / 多次编码 / Unicode）→ 分隔符与路径规范化 →
     前缀 / 白名单 / ID 映射校验 → 拼接基础目录 → 符号链接解析 → open / read / write / include / extract。
   - 标出执行位置：CDN / 反向代理 → 静态服务器 → 应用框架 → 业务代码 → 模板引擎 → 操作系统。
   - 记录现有控制：白名单还是黑名单、是否用不透明 ID 映射、canonical path 是否限制在基目录内、是否拒绝绝对路径与
     上级路径、是否跟随符号链接、模板根与 include 路径设置、是否禁用远程包含 / 不需要的包装器、归档条目校验
     （绝对路径、上级路径、符号链接、覆盖）、大小与类型限制。

3. **按检查表核查**（见 [`references/file-access-checklist.md`](references/file-access-checklist.md)）
   - **路径遍历**：入口在 query / path / header / JSON 键 / 文件名；编码与规范化边界（多次编码、大小写、尾点尾空格、
     分隔符变体、Unicode 规范化）；Windows 与 POSIX 文件系统差异；校验发生在解码前还是解码后。
   - **文件包含**：本地 include / require、模板选择、动态插件 / 语言包 / 视图；远程包含是否关闭；
     包装器与伪协议是否可达（只做静态检查，不执行利用）。
   - **归档解压**：条目路径、绝对路径、符号链接条目、覆盖已有文件、解压后路径校验、文件数与总大小配额。
   - **静态服务 / 下载 / 导出**：文档根、别名路径、代理归一化、文件名响应头，以及与访问控制的交叉。
   - **模板 / 视图选择**：模板根限制、用户可选布局 / 主题、缓存键、与模板注入的交叉。
   - **文件处理**：图片 / PDF / 缩略图 / 文档转换中的源路径与输出路径、临时目录、符号链接、资源消耗。

4. **设计无害验证用例**
   - 每个用例写：ID、入口、路径输入（canary 目标）、期望的安全行为、可观察信号、是否需要额外授权、优先级。
   - 第一层：允许目录内的 canary 能正常读取（正对照）；同一接口下，允许目录**外**的自建 canary 应被拒绝
     （`404` / `403` / 统一错误 / 被规范化回允许目录）。
   - 第二层：编码与规范化变体只针对自建 canary 路径，观察是否解析到目标 canary 并返回其内容。
   - 第三层：包含 / 解压 / 写入只在自建测试归档与测试目录中验证；先记录目录清单与哈希，操作后再对比。
   - 不做：不读取真实系统文件；不把远程包含指向真实主机；不用其他用户文件、日志、会话或上传文件组合。

5. **执行与记录**
   - 每个用例记录：时间、账号 / 角色、入口与参数（脱敏）、基线 vs 实测（状态码、长度、内容类型、内容摘要哈希）、
     canary 文件位置类别（允许目录内 / 外）、request id、重复次数。
   - `已确认（证据: …）` 的例子：响应内容包含允许目录外 canary 的唯一标记；解压后在目标目录外出现操作员预置的对比文件；
     被包含的自建测试文件产生预期 canary 输出；listener 收到来自目标环境的包含请求。
   - 命中真实文件内容、其他用户数据或系统异常时立即停止，只保留打码后的最小证据并通知授权联系人。

6. **判定、误报排除与定级**
   - 常见误报：应用只回显或报错但未访问文件；框架归一化后落在允许目录；WAF / 代理拦截页；缓存返回他人响应；
     跳转到登录页；只允许同目录 basename；canary 被截断或编码。
   - 区分「读取越界」「写入 / 覆盖 / 删除」「包含执行」的影响等级；不要只凭文件读取就推断代码执行。
   - 定级依据已证明影响：能否跨出允许目录、影响范围、是否需要登录或管理员权限、是否可写 / 覆盖、是否跨租户、
     是否可进一步执行代码（未证明不写 RCE）。仅能读取同目录其他文件不一定高危。
   - 不把系统文件清单、真实凭据或利用链写进报告。

7. **修复与回归**
   - 首选不透明 ID 映射到白名单内的文件，避免用户输入成为文件系统路径。
   - 必须使用路径时：统一解码一次后做 canonical / real path 解析，确认结果在固定基目录内（带路径分隔符边界）；
     允许列表优先；必要时只取 basename；拒绝符号链接或禁止跟随；拒绝绝对路径、点段、空字节、驱动器 / UNC 前缀。
   - 包含：模板根固定，禁止用户可控的 include 路径；关闭远程包含与不需要的包装器；模板引擎沙箱。
   - 归档：逐个校验条目规范化路径在目标目录内、拒绝绝对路径与链接条目、限制文件数与总大小、解压到临时目录后
     再原子移动；解压后再次校验。
   - 静态服务：使用专用静态目录，不用用户输入拼接路径；代理与源站使用一致的归一化规则。
   - 回归：保留自建 canary 用例与配置断言，修复后复测并记录修复前 / 后结果。

## Evidence and Uncertainty

- 每条结论附来源：请求 / 响应摘录（脱敏）+ 时间 + 唯一 canary + request id，或代码 `file:line`、配置项、目录对比结果。
- 严格区分：`已确认（证据: …）` 必须有可观察的越界读取 / 写入 / 包含效果；`假设（待验证）` 是基于静态证据的推断；
  `UNVERIFIED` 是尝试后因环境限制无法区分；`UNABLE TO CITE` 是想写但没有来源。
- 不编造文件路径、目录结构、文件内容、request id 或系统响应；外部 CWE / OWASP 只写名称并链接官方页面。

## Verification

- [ ] 书面授权、测试账号、可创建的 canary 位置、禁止访问路径与停止条件已记录；实际未读取系统文件或他人数据。
- [ ] 文件访问输入面清单覆盖下载 / 预览 / 模板 / 静态 / 归档 / 文件处理；每个输入都有 sink 与校验链说明。
- [ ] 每个「已确认」都有可观察证据（允许目录外 canary 标记、目录对比或 listener），并排除了缓存、WAF 与错误页差异。
- [ ] 路径解码 / 规范化 / 允许列表 / 符号链接 / 包含设置 / 归档条目均已按适用性检查；没有把回显或 200 当确认。
- [ ] 严重度依据已证明影响与前置条件；没有用公开利用链、日志投毒或真实系统文件做验证。
- [ ] 修复建议覆盖不透明 ID、canonical 路径约束、符号链接与包含设置、归档校验与回归用例。
- [ ] 报告不含未脱敏凭据 / 个人数据；自建测试文件与归档已清理；记录了评审日期与实际版本（若可知）。

## 可执行检查（离线脚本）

[`scripts/check_path_join.py`](scripts/check_path_join.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地源码文本，不请求文件、不读取目标数据、不修改输入。

```bash
python skills/web-file-access-review/scripts/check_path_join.py --path ./src
python skills/web-file-access-review/scripts/check_path_join.py --path handler.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 用户输入识别包含 `request.get_json()` / `request.get_data()`，避免 JSON body 直接进入 `open(...)` / `send_file(...)` 时漏报。
- 输出只是**启发式候选**（如请求输入是否真的可控、是否另有中间件规范化），必须回到源码上下文人工确认；单元测试 `tests/test_check_path_join.py` 在仓库夹具上离线实跑通过，**未在真实目标实跑**。

## References

- [`references/file-access-checklist.md`](references/file-access-checklist.md) — 输入面、解码与规范化、路径遍历、文件包含、
  归档解压、静态服务与文件处理的检查表及误报陷阱。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 自建 canary 验证、
  证据分级、定级口径、根因修复与回归模板。

外部文档（只作概念映射，以官方最新版本为准）：

- OWASP Path Traversal — <https://owasp.org/www-community/attacks/Path_Traversal>
- OWASP WSTG — Testing Directory Traversal / File Include — <https://owasp.org/www-project-web-security-testing-guide/latest/4-Web_Application_Security_Testing/05-Authorization_Testing/01-Testing_Directory_Traversal_File_Include>
- MITRE CWE-22 — <https://cwe.mitre.org/data/definitions/22.html>
- MITRE CWE-23 — <https://cwe.mitre.org/data/definitions/23.html>
- MITRE CWE-98 — <https://cwe.mitre.org/data/definitions/98.html>

## 维护信息

- 可执行层：`scripts/check_path_join.py` 自研离线只读脚本；单元测试 `tests/test_check_path_join.py` 在仓库夹具上实跑通过，**未在真实环境 / 真实目标实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 C `web-traversal.md` 的主题范围（`Pa55w0rd/secknowledge-skill`，无 LICENSE 文件，
  不复制任何正文）；B `performing-directory-traversal-testing` 等（`mukul975/Anthropic-Cybersecurity-Skills`，
  Apache-2.0，commit `87435c9`）；A「03 漏洞利用」中的文件包含主题（仅借选题，MIT，commit `67d35c0`）。均为
  `Inspired by ... reference only, no text copied`；正文与 references 均为自有措辞。
