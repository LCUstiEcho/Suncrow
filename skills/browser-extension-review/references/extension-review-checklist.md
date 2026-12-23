# 浏览器扩展安全评审检查表（extension review checklist）

逐项记录：manifest 字段原始值、证据来源（文件:行 / 构建产物字段）、浏览器与版本、UTC 时间。
未知写 `UNVERIFIED`；不要把「未声明」当作「安全」。

## 1. 范围与清单

- [ ] 扩展名、版本、manifest 版本（MV2 / MV3）、目标浏览器、分发渠道、环境。
- [ ] service worker / background、content script、popup、options、side panel、devtools、
      sandbox 页面清单。
- [ ] 所有注入目标站点 / 主机范围；所有消息入口（`chrome.runtime.onMessage`、
      `chrome.runtime.onMessageExternal`、`chrome.runtime.onConnectExternal`、原生消息）。
- [ ] 扩展处理的数据类别（登录态、Cookie、页面 DOM、剪贴板、历史、下载等）。

## 2. 权限最小化

| 权限 / 字段 | 评审要点 | 规则 id |
|:---|:---|:---|
| `permissions` | 逐项核对功能必要性；能可选就不要必选 | — |
| `host_permissions` | 收窄到具体源；避免 `<all_urls>` / `*://*/*` / `http://*/*` / `https://*/*` | `EXT-BROAD-HOST-PERMISSION` |
| `optional_host_permissions` | 宽范围可选主机权限同样需要理由 | `EXT-BROAD-OPTIONAL-HOST` |
| `permissions` 中的主机模式（Firefox MV3 / MV2） | 与 `host_permissions` 同等看待 | `EXT-BROAD-HOST-PERMISSION` |
| `activeTab` | 优先用用户手势触发的临时授权替代常驻主机权限 | — |
| `debugger` | 可附加调试器、读取页面与网络；极高敏感 | `EXT-DEBUGGER` |
| `nativeMessaging` | 可启动 / 通信本机宿主；核实宿主清单与参数 | `EXT-NATIVE-MESSAGING` |
| `proxy` | 可改代理设置，影响全部流量 | `EXT-PROXY` |
| `clipboardRead` | 可读剪贴板敏感数据 | `EXT-CLIPBOARD-READ` |
| `management` | 可管理 / 卸载其他扩展 | `EXT-MANAGEMENT` |
| `history` | 可读浏览历史 | `EXT-HISTORY` |
| `cookies` | 与宽主机叠加时风险升高 | `EXT-COOKIES-BROAD` |
| `webRequestBlocking` | 与宽主机叠加时可拦截 / 修改请求 | `EXT-WEBREQUEST-BLOCKING-BROAD` |

- [ ] `optional_permissions` 中的高敏感权限仅在用户操作时申请，并有说明。
- [ ] 没有为「以后可能用」而预留的宽权限；权限变更随版本评审。

## 3. 内容脚本与注入面

- [ ] `content_scripts[].matches` 只覆盖必要站点；不使用通配 / `<all_urls>`（`EXT-BROAD-CONTENT-MATCH`）。
- [ ] `world` 默认 `ISOLATED`；`MAIN` 只用于确有必要的页面 API 集成，并评估页面可篡改风险
      （`EXT-CONTENT-MAIN-WORLD`）。
- [ ] `all_frames: true` 只在确实需要处理 iframe 时使用（`EXT-CONTENT-ALL-FRAMES`）。
- [ ] `match_about_blank` / `match_origin_as_fallback` 不会扩大注入到不受控 frame。
- [ ] `chrome.scripting.executeScript` 的 `world` / 目标 tab / URL 经过校验。
- [ ] 注入脚本把页面 DOM、`window.postMessage`、URL 参数视为不可信输入。

## 4. 资源与消息通道暴露

- [ ] `web_accessible_resources` 只包含必要资源；MV3 每项有收窄的 `matches` 或 `extension_ids`
      （`EXT-WEB-ACCESSIBLE-WIDE`）。
- [ ] MV2 字符串列表形式的 `web_accessible_resources` 对所有站点可访问，需评估是否需要迁移 / 收敛。
- [ ] 不把带特权能力的 HTML / JS 标记为 web accessible。
- [ ] `externally_connectable.matches` 只允许自有 Web 源；禁止 `<all_urls>` / `*`
      （`EXT-EXTERNALLY-CONNECTABLE-OPEN`）；`ids` 限定合作扩展。
- [ ] `onMessageExternal` / `onConnectExternal` 校验 `sender.origin` / `sender.id` 与消息结构、权限。
- [ ] `onMessage` 同样校验 `sender`，敏感操作在主进程 / service worker 再校验。

## 5. Content-Security-Policy 与远程代码

- [ ] MV3 `content_security_policy.extension_pages` 与 MV2 字符串 CSP 已核对。
- [ ] `script-src` / `default-src` 不含 `'unsafe-eval'`（`EXT-CSP-UNSAFE-EVAL`）、`'unsafe-inline'`
      （`EXT-CSP-UNSAFE-INLINE`）、`'wasm-unsafe-eval'`（`EXT-CSP-WASM-UNSAFE-EVAL`）。
- [ ] `script-src` 不含 `*`、`http:`、`https:` 或远程 URL（`EXT-CSP-REMOTE-SOURCE`）。
- [ ] MV3 扩展不加载远程脚本、不 `eval` 远程配置、不把远程 HTML 注入扩展页面；如需远程数据只当数据。
- [ ] `sandbox` 页面若存在，评估其 `allow-scripts` 用途与数据边界。

## 6. 更新、原生宿主与发布

- [ ] `update_url` 为 HTTPS（`EXT-UPDATE-URL-INSECURE`）；自托管更新服务器受控并有完整性校验。
- [ ] 发布包 `manifest.json` 与源码一致；不存在构建期偷偷增加权限、放宽 CSP 或注入范围。
- [ ] 商店发布者账号、签名、扩展 ID 与版本号可追溯；企业分发策略与允许列表已核对。
- [ ] `nativeMessaging` 宿主清单只允许必要扩展 ID、宿主路径固定、不接收任意参数。
- [ ] 第三方 SDK / 分析库不 via remote code 加载，不扩大权限。

## 7. 证据记录模板

```text
扩展 / 版本 / manifest 版本 / 浏览器 / 分发渠道：
字段：原始值或脱敏摘要
功能理由：
证据来源：manifest.json:行 / 构建产物字段 / 源码片段
时间（UTC）：
判定：已确认 / 导出推断 / 假设（待验证）/ UNVERIFIED
规则 id（如有）：
说明：
```
