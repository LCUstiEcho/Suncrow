# Web XSS 与浏览器端内容注入检查表

用法：先按 `SKILL.md` 完成授权确认与 source → sink → 上下文建模，再挑适用项写进本次矩阵。
ID 形如 `XSS-CTX1` 只是**本仓库自编的用例编号**，不是任何官方框架的编号。
所有「无害标记思路」只用 `CANARY-<随机串>` 与惰性标记（如 `<b>CANARY</b>`）观察 DOM 是否把它解析为节点 / 属性；
不读取 cookie / token、不向第三方发请求、不修改真实用户可见内容；需证明脚本可执行的用例只在自有测试环境并获得批准。

每行：**ID｜上下文｜无害标记思路｜期望的安全行为｜可观察信号 / 误报陷阱**。

## 1. 渲染上下文检查表

| ID | 渲染上下文 | 无害标记思路 | 期望的安全行为 | 可观察信号 / 误报陷阱 |
|:---|:---|:---|:---|:---|
| XSS-CTX1 | HTML 正文 | 在自建测试记录里写入带标签的 canary（如 `<b>CANARY-…</b>`），在列表 / 详情页查看 | HTML 实体编码，标签以文本显示 | DOM 中是否出现真实的 `<b>` 元素；若响应文本含尖括号但页面显示为文本，是正常编码 |
| XSS-CTX2 | 普通 HTML 属性值 | 在会进入 `title`、`value`、`alt` 等属性的字段里放带引号与 canary 的标记，观察是否跳出属性出现新属性 | 属性值按属性上下文编码（引号编码） | DOM 是否多出非预期属性；值被截断不等于可注入 |
| XSS-CTX3 | URL 属性（`href` / `src` / `action`） | 在链接类字段放入操作员自建 listener 地址与 canary 标记，观察链接目标与协议是否被接受 | 只允许安全协议（如 http / https / 站内相对路径），拒绝脚本类协议 | 鼠标悬停 / DOM 属性值是否被改写；不要真的点击到第三方 |
| XSS-CTX4 | 事件属性（`on*`） | 在可写字段里放无害属性分隔标记，观察是否能新增 `on…` 属性（不写可执行内容） | 不存在可被拼进事件属性的未编码输入 | 新增属性即证据；没有则不是漏洞 |
| XSS-CTX5 | `<script>` 块与 JS 字符串 | 在会进入内联脚本的字段里放只做算术的占位或 canary 字符串标记，观察是否改变脚本语法 / 变量值 | 服务端数据通过安全方式序列化（JSON 编码并转义 `<`、`&` 等），不拼进 JS 源码 | 语法错误或变量被改变是信号；仅出现在页面源码文本中不算 |
| XSS-CTX6 | CSS / `style` 属性 | 在会进入样式的字段里放无害标记观察是否改变样式规则结构 | 不接受用户控制的 CSS 结构；值经白名单 / 编码 | 只有颜色 / 长度值被接受不等于可注入 |
| XSS-CTX7 | 富文本、评论、Markdown 渲染 | 在自建记录的 Markdown / 富文本里放无害标签（粗体、链接、图片外链指向自建地址），观察哪些标签与属性被保留 | 输出时用 allow-list 净化器；危险标签、事件属性、脚本类 URL 被剥离 | 检查的是**渲染后的 DOM**，不是 Markdown 源码；正常粗体被保留是预期功能 |
| XSS-CTX8 | 文件名、上传预览、导出 | 自建测试文件名含无害标记，查看列表、预览、下载页、导出文件里的渲染 | 文件名按文本编码；预览按安全类型渲染 | 文件名出现在 `Content-Disposition` 时也检查头注入（见 `web-injection-review` 的 HDR 类） |
| XSS-CTX9 | 邮件 / 通知模板 | 只在操作员自己的测试邮箱 / 账号里观察 canary 是否被当成 HTML 渲染 | 邮件正文对用户输入做 HTML 编码；模板不开放原始 HTML | 收件端客户端的渲染差异要区分（有些客户端默认阻止远程内容） |
| XSS-CTX10 | 前端框架的原始 HTML 入口 | 在会进入 `dangerouslySetInnerHTML` / `v-html` / `bypassSecurityTrust*` / `{@html}` 等入口的字段里放 canary 标记 | 避免原始 HTML 入口；必须使用时先做净化 | 需结合源码或 DOM 确认走的是原始 HTML 入口，而不是普通插值（默认转义） |
| XSS-CTX11 | DOM 危险 sink | 用 URL 参数 / hash / 存储 / `postMessage` 等 source 放 canary，观察是否进入 `innerHTML` 等 sink 并成为节点 | 使用 `textContent`、`createElement`、受控 `setAttribute` 等安全 API，或对内容净化 | 查看 DOM 与控制台；`innerHTML` 赋值为纯文本不产生节点的，不是 XSS |
| XSS-CTX12 | `postMessage` / `document.referrer` / `window.name` | 在授权页面用无害消息或自建来源页面传入 canary，观察是否被当 HTML 渲染或被当指令执行 | 校验 `origin` 与 `source`；消息内容按不可信数据处理 | 收到消息不等于漏洞；要看是否进入危险 sink |

## 2. 类型与路径

| ID | 类型 | 特点 | 无害验证要点 |
|:---|:---|:---|:---|
| XSS-TYPE1 | 反射型 | 输入随本次响应回到页面 | 只观察本次响应的 DOM；确认是否需受害者点击链接 |
| XSS-TYPE2 | 存储型 | 输入入库，之后在列表 / 详情 / 导出 / 管理端 / 邮件再次渲染 | 用自建测试记录；逐消费端检查，别只看写入后的第一个页面 |
| XSS-TYPE3 | DOM 型 | 服务端响应本身不含恶意内容，前端 JS 把 source 写入 sink | 需要浏览器 / `playwright-cli` 观察运行时 DOM；同时看 hash / `postMessage` 等服务端看不到的 source |
| XSS-TYPE4 | 仅影响自己的 self-XSS | 只有本人能把自己的输入渲进页面 | 一般不单独作为漏洞；说明是否可能经社交工程被利用，或与其他问题组合 |
| XSS-TYPE5 | 净化器绕过 / 变异型 | 净化器允许了不该允许的标签 / 属性 / URL 协议，或版本过旧 | 在授权环境用无害标记验证是否放行危险节点；记录净化器名称与版本（若可知） |

## 3. DOM source / sink 速查

| 类别 | 常见项 | 看什么 |
|:---|:---|:---|
| Source（不可信来源） | `location.search` / `hash` / `pathname` / `href`、`document.referrer`、`window.name`、`postMessage` 事件数据、`localStorage` / `sessionStorage` / `IndexedDB`、`document.cookie`、`fetch` / XHR 返回、服务端渲染进页面的 JSON | 是否被当纯文本处理；是否经过校验 / 编码 |
| Sink（危险汇点） | `innerHTML`、`outerHTML`、`insertAdjacentHTML`、`document.write` / `writeln`、`eval`、`new Function`、字符串形式的 `setTimeout` / `setInterval`、`location` 赋值 / `assign` / `replace`、`element.setAttribute`（事件属性与 URL 属性）、`Range.createContextualFragment`、`jQuery` 的 `$()` / `.html()` / `.append()` / `.before()`、前端模板编译 | 数据进入前是否净化；能否改用 `textContent` 等安全 API |
| 相对安全 | `textContent`、`innerText`、`createElement` + `textContent`、`setAttribute` 写非事件 / 非 URL 属性、框架默认插值 | 仍要确认未配合 `innerHTML` 回流 |

## 4. Content-Security-Policy 检查表

| ID | 检查项 | 期望配置 | 证据 |
|:---|:---|:---|:---|
| XSS-CSP1 | `script-src` 来源 | 只允许必需的源；不使用通配符或过宽的第三方 CDN / 回调域名 | 响应头原文 + 时间 |
| XSS-CSP2 | `'unsafe-inline'` / `'unsafe-eval'` | 不使用（`script-src` 侧）；确需内联时用 nonce 或 hash | 指令原文 |
| XSS-CSP3 | nonce / hash 与 `strict-dynamic` | nonce 随机、每次响应不同；不对外泄露或复用 | 多次响应头对比 |
| XSS-CSP4 | `object-src` / `base-uri` / `frame-ancestors` / `form-action` | `object-src 'none'`；`base-uri 'self'` 或 `'none'`；`frame-ancestors` 限定来源 | 指令原文 |
| XSS-CSP5 | 报告与生效状态 | 不是仅 `Content-Security-Policy-Report-Only`；违规报告有接收端 | 响应头 + 报告配置 |
| XSS-CSP6 | 多来源一致性 | 主站、子域、API 返回页、错误页都下发；不被 `<meta>` 放弱或缺失 | 多个 URL 的响应头对比 |
| XSS-CSP7 | 域内的可利用脚本入口 | 允许的源里没有 JSONP、用户可上传 JS、可被重定向的接口 | 只做配置与页面观察，不写绕过脚本 |

> CSP 是纵深防御：审查时把「CSP 缺失 / 过宽」作为配置类发现（通常低～中），不要用它抵消 XSS 本身的存在。

## 5. 净化器与框架检查项

| ID | 对象 | 检查项 | 常见错误 |
|:---|:---|:---|:---|
| XSS-SAN1 | 富文本净化器 | 用 allow-list 模式；限制标签、属性、URL 协议；版本保持更新 | 黑名单过滤；允许 `style` / `on*` / 脚本类 URL |
| XSS-SAN2 | 净化时机 | 在**输出 / 渲染时**净化；输入时净化不能防二次回显与消费端差异 | 只清洗入库数据，导出 / 管理端原样渲染 |
| XSS-SAN3 | 净化端一致性 | 服务端与客户端用同一策略，或只在一端净化且所有消费端都经过 | 前端净化、后端 / 导出 / 邮件不净化 |
| XSS-SAN4 | Markdown 渲染 | 渲染后的 HTML 再经净化器；禁用内嵌 HTML 或对其净化 | 直接把 Markdown 转成 HTML 输出 |
| XSS-SAN5 | SVG / MathML / 富文本粘贴 | 视为不可信 HTML 处理；限制危险标签与属性 | 认为图片 / 富文本「不是 HTML」 |
| XSS-SAN6 | Trusted Types | 关键 sink 启用 Trusted Types 策略，并接入 CSP 的 `trusted-types` / `require-trusted-types-for` | 仅声明而未验证策略 |

框架对照（用于定位原始 HTML 入口，不是完整清单）：

| 框架 / 库 | 默认安全 | 需要重点核查的原始 HTML 入口 |
|:---|:---|:---|
| React | JSX 文本插值自动转义 | `dangerouslySetInnerHTML`、直接操作 `innerHTML` |
| Vue | `{{ }}` 文本插值转义 | `v-html`、`el.innerHTML` |
| Angular | 模板插值转义 | `bypassSecurityTrustHtml` / `Script` / `Url`、`[innerHTML]` 绑定不可信内容 |
| Svelte | 文本插值转义 | `{@html}` |
| jQuery / 原生 DOM | `textContent` | `$()` 传 HTML 字符串、`.html()` / `.append()`、`innerHTML` |
| 服务端模板（Jinja2、Django、EJS、Handlebars 等） | 默认开启自动转义 | `\|safe`、`{{{ }}}`、`<%- %>`、`Markup()` 等原始输出开关 |

## 6. 误报与定级提示

- 响应体里出现尖括号 ≠ XSS；看**渲染后的 DOM** 是否形成节点 / 属性。
- 被 CSP 拦截、被净化器剥离、被框架自动转义的，不计为已确认的 XSS；可另记为配置观察。
- 单次「弹对话框」类证据要说明标记是否无害、是否在目标上下文执行、是否只影响自己。
- 定级看：存储型且多用户 / 管理端可见 > 反射型需诱导点击 > DOM 型需罕见前置条件；`HttpOnly` 与 CSP 只降低影响，不把 XSS 变成「无风险」。

## 7. 矩阵记录模板

```markdown
| ID | 是否适用 | 优先级 | 入口 / 字段 | 无害标记 | 期望行为 | 实际观察（DOM / 截图） | 结论（已确认 / 假设 / UNVERIFIED） | 证据引用 |
|:---|:---|:---|:---|:---|:---|:---|:---|:---|
| XSS-CTX1 | 是 | P1 | 工单备注 `comment` | `<b>CANARY-7f3a</b>` | 以文本显示 | 列表页出现 `<b>` 节点 | 已确认（证据: [E2]） | [E2] DOM 快照 + 时间 + 账号 |
```

## 8. 执行注意

- 每条记录**URL、时间、账号角色、浏览器版本、request id**；截图与 DOM 快照脱敏。
- 存储型用例只写自建测试记录，结束后清理；不要向真实用户或管理员投放内容。
- 需要证明脚本执行时，只在自有隔离环境并经批准，让脚本做一次只上报 canary 到自建 listener 的动作；
  不读取 cookie / token、不向第三方发送数据。
- 先做只读、低噪声用例；出现真实用户数据、第三方请求或异常时立即停止并通知授权联系人。
