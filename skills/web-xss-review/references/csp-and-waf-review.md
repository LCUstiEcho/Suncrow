# CSP 与 WAF 策略深度评审

配合 `xss-checklist.md` 与 `SKILL.md` 使用：把 CSP / WAF 当作**纵深防御控制**来审，而不是背绕过 payload。
本文件只给评审问题、需要什么证据、无害确认方法、常见误判与修复方向；不含 payload 字典，也不指导对第三方 WAF 做规避测试。
所有动态确认只在本方自有测试页 / 已获书面授权的 staging 上做，使用 `CANARY-<随机串>` 与自建 listener。
编号 `CSP-R*` / `WAF-R*` 为本仓库自编，不是任何官方编号。

## 1. 先确定看到的是哪一种策略

- `Content-Security-Policy`（强制）还是 `Content-Security-Policy-Report-Only`（只报告、不阻断）。
- 来自响应头还是 `<meta http-equiv="Content-Security-Policy">`：`frame-ancestors`、`report-uri`、`sandbox` 在 meta 中无效。
- 是否存在多条 CSP（多个响应头、或头 + meta）：浏览器对多条策略**取交集**，要逐条看，最宽的那条不代表整体。
- CDN / WAF / 反向代理是否改写、剥离或缓存了 CSP 头；同一站点不同路径是否策略不同。
- 记录：URL、时间（UTC）、响应头原文、是否 report-only、是否经 CDN、浏览器版本与是否命中缓存。

## 2. CSP 逐指令审查

| ID | 指令 | 要看什么 | 风险信号 |
|:---|:---|:---|:---|
| CSP-R1 | `default-src` | 是否设置、作为哪些指令的回退 | 缺失且多条指令未显式设置 |
| CSP-R2 | `script-src` / `script-src-elem` | source list 的组合与实际含义 | `'unsafe-inline'`、`'unsafe-eval'`、`*`、`https:`、`data:`、`blob:`；允许托管用户内容的域、可开放重定向的域、JSONP 端点 |
| CSP-R3 | nonce / hash | 每次响应随机且不可预测；覆盖实际执行的脚本 | 静态 nonce、可预测 nonce、nonce 未覆盖全部内联脚本、hash 与实际脚本不匹配 |
| CSP-R4 | `'strict-dynamic'` | 是否与 nonce / hash 配合；旧浏览器兼容策略 | 依赖它却仍把 host allowlist 当作主要限制（CSP3 下 host allowlist 会被忽略） |
| CSP-R5 | `object-src` | 是否 `'none'` | 缺失或允许插件 / 对象嵌入 |
| CSP-R6 | `base-uri` | 是否 `'self'` / `'none'` | 缺失（注入的 `<base>` 可改变相对 URL 解析） |
| CSP-R7 | `frame-ancestors` | 允许的嵌入方 | 缺失或过宽；只写在 meta 里（无效） |
| CSP-R8 | `form-action` | 允许的表单提交目标 | 缺失或 `*` |
| CSP-R9 | `connect-src` / `img-src` / `style-src` / `font-src` / `frame-src` / `media-src` | 数据外流与次级执行面 | 通配符、`data:`、用户内容域；`style-src 'unsafe-inline'` 的实际影响 |
| CSP-R10 | `worker-src` / `child-src` | 新执行上下文（Worker、iframe） | 缺失且回退源过宽 |
| CSP-R11 | `sandbox` | 是否启用、允许了哪些能力 | `allow-scripts` + `allow-same-origin` 同时给同源内容 |
| CSP-R12 | `report-uri` / `report-to` | 报告端点归属与数据内容 | 发往第三方 / 公共端点；报告 URL 含敏感查询参数；无人看报告 |

审查要点（不是规则表，但决定结论质量）：

- **nonce / hash 与 `'unsafe-inline'` 的相互作用**：CSP2 及以后，当策略同时含 nonce 或 hash 时，`'unsafe-inline'` 会被忽略；只有不支持 nonce 的旧浏览器才会用它。
  但仍应移除 `'unsafe-inline'`，避免把兼容策略留成长期配置。
- **`'strict-dynamic'`**：让已受信脚本动态创建的脚本继承信任；此时 `script-src` 的 host allowlist 在 CSP3 浏览器中被忽略。
  结论里要写清"谁被信任"（nonce / hash），而不是只写"有 strict-dynamic"。
- **host allowlist 的信任来源**：CDN 上可上传内容的域、开放重定向端点、JSONP 端点、同源的"用户可控内容"路径、`'self'` 包含的上传目录，
  都可能让 allowlist 名义存在但实际可被利用；评审要逐域确认其内容是否完全受控。
- **旧指令与新指令并存**：`script-src` 与 `script-src-elem` / `script-src-attr` 同时出现时以更具体者为准，但浏览器支持度不同，记录差异。
- **Trusted Types**：是否启用 `require-trusted-types-for 'script'`；`trusted-types` 策略白名单；是否存在放行任意字符串的默认策略；
  与净化器（如 DOMPurify）的配合方式；是否只在部分页面开启。

## 3. 无害确认步骤（仅自有页面 / 已授权 staging）

1. **取真实响应头**：对自有主机取一次响应头（浏览器 DevTools → Network → Response Headers，或 `curl -sI https://<自有主机>/`），
   记录原样 header 与时间；注意 CDN 缓存命中时拿到的可能是旧策略。
2. **观察违规报告**：在自建测试页监听 `securitypolicyviolation` 事件，只记录 `violatedDirective`、`blockedURI`、时间戳与 canary，
   不注入可执行脚本；确认策略是否真的在阻断，而不是只在报告。
3. **只用 canary 判断生效性**：需要确认"策略是否阻断某类元素"时，在自有页面放 `CANARY-<随机串>` 的惰性标签 / 属性，
   观察 DOM 与违规事件；不在生产页面执行，不记录任何 cookie / token。
4. **报告端点核对**：确认 `report-uri` / `report-to` 指向自有收集器；若是第三方，确认数据共享合规性；不要把含敏感参数的 URL 发出去。
5. **`Report-Only` 的结论边界**：只能证明"会报告"；不能写成"已阻断"或"XSS 已被防住"。

## 4. WAF / 边缘规则评审（看覆盖与配置，不做绕过）

WAF 是检测 / 拦截层，不是"有了就没漏洞"的证明。评审要回答"它到底覆盖了什么、怎么动作、能不能被绕开信任边界"，
但**不**在报告里写可复用的绕过 payload，也不对第三方站点做规避测试。

| ID | 审查项 | 要看什么 | 风险信号 |
|:---|:---|:---|:---|
| WAF-R1 | 覆盖入口 | 域名、路径、方法、Content-Type、编码（URL / JSON / 表单 / multipart）、WebSocket、文件上传、API 网关 | 只覆盖 HTML 表单；API / JSON body 不解析；上传路径直通源站 |
| WAF-R2 | 动作 | 阻断 / challenge / 仅日志 | 只有检测规则、没有阻断；命中后仍放行 |
| WAF-R3 | 规则集与版本 | 托管规则集还是自定义；版本、更新时间、负责人 | 长期未更新；无人维护的自定义正则 |
| WAF-R4 | 排除 / 白名单 | 路径、IP、Header 豁免范围；豁免是否可由客户端触发 | 整段路径排除（如 `/admin/*`）；按客户端可控 Header 豁免 |
| WAF-R5 | 解析与规范化 | 是否解码多级编码、HTML 实体、Unicode 转义；是否检查 body；分块传输；参数污染；与后端解析是否一致 | 只匹配原始编码；只看 query 不看 body；前后端 JSON 解析差异 |
| WAF-R6 | 信任边界 | 是否信任客户端可控的 `X-Forwarded-For` / `Host` / 自定义头；源站是否可绕过 WAF 直连 | 源站公网可达；按可伪造头放行；回源未限制来源 |
| WAF-R7 | 失败语义 | WAF 不可用 / 超时 / 规则加载失败时的行为 | fail-open（失败即放行）且无告警 |
| WAF-R8 | 与业务控制的关系 | 是否把 WAF 当成 XSS / 注入的唯一控制；鉴权在 WAF 前还是后 | 报告写"有 WAF 所以不可利用"；鉴权依赖 WAF 规则 |
| WAF-R9 | 可观测性 | 日志是否留存、告警、审计、命中样本是否脱敏 | 无日志；样本里带明文凭据 / 个人数据 |
| WAF-R10 | 误伤与变更流程 | 误报处理、规则变更审批、回归测试 | 为压误报直接大范围放行；变更无记录 |

**"假覆盖"信号**（看到就要在结论里写明）：

- 只匹配未解码的原始请求；只检查 URL 不检查 body；不解析 JSON / multipart。
- 只对某些路径生效，上传 / 导出 / 回调 / 内部 API 不在覆盖内。
- 规则只在特定 Host 或 Content-Type 下生效；换协议升级（HTTP/2、WebSocket）后不检查。
- 只有日志告警没有阻断；或者阻断页只对浏览器生效，API 返回仍成功。
- 源站可被直接访问（回源 IP 暴露、无 mTLS / 来源限制），WAF 可以整体绕开。
- 误报豁免按路径或参数名大面积放行，实际把关键入口排除在检测之外。

## 5. 常见误判

- 只看到 `Report-Only` 就认为已有 CSP 防护。
- 有多条 CSP，只看其中宽松的一条；或只看 `default-src` 没看 `script-src` 的具体组合。
- 认为有 `'strict-dynamic'` 就安全，却忽略 nonce 是否每响应随机、是否覆盖所有内联脚本。
- 认为 host allowlist 里的域可信，未核查其中是否有用户可上传内容、开放重定向或 JSONP。
- 认为 WAF 返回 403 就说明"没漏洞"；WAF 规则命中不等于输入被安全处理。
- 把 WAF 命中日志（可能含敏感参数）原样贴进报告。
- 只在桌面 Chrome 验证策略生效，忽略旧客户端 / 内嵌 WebView 的差异。

## 6. 证据、定级与修复

- **证据要能复现**：响应头原文 + URL + 时间；违规事件的指令与 blockedURI；WAF 规则导出 / 命中日志（脱敏）。
  区分 `已确认（证据: 响应头原文 …）` 与 `假设（待验证）`（例如"推测 CDN 会剥离该头"但未实测）。
- **定级不要一刀切**：CSP / WAF 配置弱本身多是**纵深防御缺口**，不能单独定成 XSS；要与已验证的 XSS 或明确的
  可注入 sink 一起评估影响。报告里把"已验证漏洞"与"防范缺口"分开列。
- **修复方向**：
  - CSP：nonce + `'strict-dynamic'`（先 `Report-Only` 观察再强制）；移除 `'unsafe-inline'` / `'unsafe-eval'` 与通配符；
    `object-src 'none'`、`base-uri 'none'`、`frame-ancestors` 收敛、`form-action` 收敛；清理 allowlist 中不可信的域；
    启用 Trusted Types（先只报告）；让报告端点归自己并有人看。
  - WAF：覆盖 JSON body / 上传 / API / WebSocket；规则版本与更新责任人；缩小与收紧豁免；失败关闭并告警；
    源站只允许 WAF 来源（安全组 / mTLS / 私有链路）；把 WAF 日志接入告警且脱敏。
- **复核**：修复后重取响应头做前后对比；重新导出规则 / 配置并对照差异；在自有页面用 canary 复测阻断是否生效。

## 7. 官方参考（以最新版本为准）

- W3C Content Security Policy Level 3 — <https://www.w3.org/TR/CSP3/>
- W3C Trusted Types — <https://w3c.github.io/trusted-types/dist/spec/>
- MDN Content Security Policy — <https://developer.mozilla.org/en-US/docs/Web/HTTP/CSP>
- OWASP Content Security Policy Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Content_Security_Policy_Cheat_Sheet.html>
