# 浏览器扩展安全：导出、证据、修复与回归（verification and remediation）

本文件给出 `manifest.json` 字段约定、证据分级、优先级口径、根因修复模式与回归 / 报告模板。
脚本只解析本地清单；不加载扩展、不执行脚本、不访问 URL、不修改文件。

## 1. 只读材料与最小化

- **清单**：源码仓库或构建产物中的 `manifest.json`；目录扫描只识别文件名 `manifest.json`。
- **源码**：service worker / background、content script、popup / options 页面、消息处理、
  `chrome.scripting` / `chrome.tabs` 调用点（与代码审计 skill 协作）。
- **发布信息**：商店页面、版本号、扩展 ID、更新地址、企业分发策略（只读）。
- **脱敏**：不写更新令牌、商店账号信息、内部主机名与真实用户数据；必要时用稳定别名替换。

## 2. 清单字段约定

脚本接受单个 `manifest.json`、包含多个 `manifest.json` 的目录，或显式文件列表。字段按浏览器原始
名称读取（大小写不敏感仅用于容忍导出写法）。

- **主机模式**：`<all_urls>`、`*`、`*://*/*`、`http://*/*`、`https://*/*`、`file:///*` 视为宽模式；
  具体源与域内通配（如 `https://*.example.com/*`）不触发宽主机规则。
- **主机权限来源**：`host_permissions`（MV3）、`permissions` 中的主机模式（MV2 / Firefox MV3）、
  `optional_host_permissions` 与 `optional_permissions` 中的主机模式。可选宽主机只触发 low 规则。
- **`cookies` / `webRequestBlocking`**：只有同时存在宽主机权限时才触发对应规则。
- **`content_scripts`**：`matches` 宽 → `EXT-BROAD-CONTENT-MATCH`；`world: "MAIN"` →
  `EXT-CONTENT-MAIN-WORLD`；`all_frames: true` → `EXT-CONTENT-ALL-FRAMES`。
- **`web_accessible_resources`**：MV3 对象项的 `matches` 宽或缺失 → `EXT-WEB-ACCESSIBLE-WIDE`；
  MV2 字符串列表 → 同一规则（对所有网站可访问）。
- **CSP**：MV3 读取 `content_security_policy.extension_pages`；MV2 读取字符串；检查 `script-src`
  （缺省用 `default-src`）。缺失时使用浏览器默认 CSP，不触发规则也不代表「无 CSP」。
- **完整性**：`manifest_version` 不是 2 或 3，或 `name` / `version` 为空 → `EXT-INCOMPLETE-MANIFEST`（info）。

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认 | manifest 或源码明确显示 | `host_permissions: ["<all_urls>"]` |
| 导出推断 | 由字段组合推断风险 | `cookies` + `<all_urls>` 叠加 |
| 假设（待验证） | 需要源码 / 动态确认 | 声明的宽权限是否实际被使用、消息处理是否校验来源 |
| UNVERIFIED | 字段缺失或无法核对 | 构建产物与源码清单是否一致、商店实际发布内容 |

不编造权限、CSP、匹配模式、更新地址或商店状态；引用浏览器默认行为时注明官方文档版本与日期。

## 4. 优先级矩阵

| 优先级 | 典型条件 | 例子（规则 id） |
|:---|:---|:---|
| P0 / high | 高敏感权限、页面上下文注入、CSP 失效、更新劫持面 | `EXT-DEBUGGER`、`EXT-CONTENT-MAIN-WORLD`、`EXT-WEBREQUEST-BLOCKING-BROAD`、`EXT-CSP-UNSAFE-EVAL`、`EXT-CSP-REMOTE-SOURCE`、`EXT-UPDATE-URL-INSECURE` |
| P1 / medium | 宽权限、宽暴露面、可修改流量 / 数据 | `EXT-BROAD-HOST-PERMISSION`、`EXT-BROAD-CONTENT-MATCH`、`EXT-WEB-ACCESSIBLE-WIDE`、`EXT-EXTERNALLY-CONNECTABLE-OPEN`、`EXT-COOKIES-BROAD`、`EXT-NATIVE-MESSAGING`、`EXT-PROXY`、`EXT-CLIPBOARD-READ`、`EXT-MANAGEMENT`、`EXT-CSP-UNSAFE-INLINE` |
| P2 / low | 加固与遗留项 | `EXT-MV2-LEGACY`、`EXT-BROAD-OPTIONAL-HOST`、`EXT-CONTENT-ALL-FRAMES`、`EXT-CSP-WASM-UNSAFE-EVAL`、`EXT-HISTORY` |
| info | 清单不完整、需补证 | `EXT-INCOMPLETE-MANIFEST` |

## 5. 根因修复模式

- **宽主机权限**：把 `<all_urls>` 收窄到实际需要的源；能用 `activeTab` 或可选权限就不要常驻主机权限；
  通过 `chrome.permissions.request` 在用户操作时申请并说明用途。
- **MAIN world 注入**：回到 `ISOLATED` world，通过 `window.postMessage` + 结构校验与页面通信；
  必须 MAIN 时只注入最小函数，不把扩展特权对象暴露给页面。
- **web_accessible_resources**：只暴露必要静态资源，MV3 为每项写收窄的 `matches` / `extension_ids`。
- **externally_connectable**：只列自有源或合作扩展 ID，并在消息处理中校验 `sender`。
- **CSP / 远程代码**：去掉 `unsafe-eval` / `unsafe-inline` / 远程源；把远程配置当数据解析，不执行。
- **敏感权限**：`debugger` / `nativeMessaging` / `proxy` / `clipboardRead` / `management` 逐项证明
  功能必要性；能拆到可选权限就拆分；原生宿主清单限定扩展 ID 与固定路径。
- **更新与发布**：`update_url` 用 HTTPS；发布包与源码清单一致，CI 校验 manifest 差异与权限变更。

## 6. 回归与复核

- 修复后重新运行脚本；确认宽权限、MAIN world、CSP、更新规则不再命中，`EXT-INCOMPLETE-MANIFEST` 未增加。
- 清单变更纳入代码评审；版本发布前对比上一版权限与主机范围差异。
- 动态复核（由授权团队在隔离浏览器配置执行）：权限实际使用、消息来源校验、注入范围与 CSP 行为；
  不在本 skill 的静态脚本范围内。

## 7. 报告模板

```text
## 浏览器扩展安全评审（<扩展> <版本> / <浏览器>）
- 分发渠道与证据来源：
- 权限清单与功能理由：
- 内容脚本 / 消息通道 / 资源暴露矩阵：
- 高风险候选（规则 id / 字段 / 影响 / 证据）：
- 中低风险与加固项：
- 未确认项（UNVERIFIED）：
- 修复计划（根因 / 负责人 / 回归方式 / 复核时间）：
- 脱敏说明：
```
