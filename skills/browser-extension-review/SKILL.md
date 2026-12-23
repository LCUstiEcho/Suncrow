---
name: browser-extension-review
description: >
  Read-only, evidence-first review of browser extension manifests (Chromium Manifest V2 / V3 and
  Firefox-compatible): host permissions, content script matches / MAIN-world injection / all-frames
  scope, web_accessible_resources, externally_connectable, Content-Security-Policy, sensitive
  permissions (debugger, nativeMessaging, proxy, clipboardRead, management, history, cookies,
  webRequestBlocking), update_url transport and manifest completeness. Use when assessing browser
  extensions you own or are authorized to review. Parses local manifest.json only; never loads the
  extension, runs scripts or service workers, or contacts any URL.
---

# 浏览器扩展安全评审（browser extension review）

对自有或已获书面授权的浏览器扩展做一次**只读、证据优先**的安全姿态评审：从 `manifest.json`、
service worker / background、content script、popup / options 页面与打包配置中核对权限最小化、
主机范围、内容脚本注入面、消息通道、CSP、更新来源与发布完整性。产出：扩展清单、manifest 姿态矩阵、
风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 `manifest.json`，不加载扩展、不执行
脚本或 service worker、不调用浏览器扩展 API、不访问声明的主机或 URL、不修改任何文件。

## 与相邻 skill 的分工

- `third-party-code-review` / `supply-chain-intake-review`：扩展包、开发者账号、发布商店与依赖来源的
  准入尽调归它们；本 skill 在已获得包的条件下评 manifest 声明的能力面。
- `client-storage-review`：扩展使用 `storage` / IndexedDB / 本地文件保存敏感数据的方式归它；本 skill
  评权限与暴露面，不重复判定存储加密。
- `web-xss-review` / `web-injection-review`：扩展页面、content script 与注入页面的 XSS / 注入代码
  评审归它们；本 skill 评 `web_accessible_resources`、MAIN world、CSP 等配置前提。
- `web-authz-review`：扩展对自有 Web 应用的越权测试归它；本 skill 只评扩展自身姿态。
- `crypto-tls-review`：`update_url` 与远端 API 的 TLS 套件 / 证书链归它；本 skill 只核对更新地址
  是否 HTTPS 与清单层面的暴露。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的扩展（含企业内部分发、商店公开扩展的独立安全评估）；
  记录扩展名、版本、manifest 版本、目标浏览器、分发渠道与证据时间（UTC）。
- **只读采集**：使用源码仓库中的 `manifest.json`、构建产物解包后的 `manifest.json`、商店元数据或
  人工整理清单；不安装未知来源扩展，不在个人 / 生产浏览器配置中加载待评审扩展。
- **不动态触发**：不在浏览器加载扩展、不打开扩展页面、不触发 content script 注入、不向
  `externally_connectable` 发送消息、不调用 `chrome.*` API、不访问声明的主机或更新地址。
- **不改清单**：不修改 `manifest.json`、权限、CSP 或更新配置；修复建议交授权方执行。
- **数据最小化**：报告不写更新令牌、商店账号信息、内部主机名与真实用户数据；必要时用稳定别名替换。
- **证据优先**：区分「manifest 显式声明」「源码推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，
  不要默认安全；`0 条候选` 只表示没有命中规则，不表示扩展已安全。

## Workflow

1. **范围与扩展清单**
   - 列出扩展名、版本、manifest 版本（MV2 / MV3）、目标浏览器（Chrome / Edge / Firefox / Safari 等）、
     分发渠道（商店 / 企业策略 / 自托管 / 侧载）与权限清单。
   - 标出 service worker / background、content script、popup、options、devtools、side panel 与
     sandbox 页面；列出所有注入目标站点。

2. **只读材料采集**（检查表见 [`references/extension-review-checklist.md`](references/extension-review-checklist.md)）
   - 清单：`permissions`、`optional_permissions`、`host_permissions`、`optional_host_permissions`、
     `content_scripts`、`web_accessible_resources`、`externally_connectable`、`content_security_policy`、
     `update_url`、`declarative_net_request` 规则集、`nativeMessaging` / `debugger` 使用点。
   - 源码：service worker 的消息处理、content script 与页面交互、`chrome.scripting` /
     `chrome.tabs` 调用、`eval` / `new Function` / 远程脚本加载点（与代码审计 skill 协作）。

3. **权限最小化**
   - 逐项问：该权限是功能必需、可选（`activeTab` / `optional_permissions`）还是过度收集？
     `debugger`、`nativeMessaging`、`proxy`、`clipboardRead`、`management`、`history`、`cookies`、
     `webRequestBlocking` 属高敏感权限，需功能理由与补偿控制。
   - 主机权限是否收窄到具体源（避免 `<all_urls>`、`*://*/*`、`http://*/*`、`https://*/*`）；
     能按用户操作临时授权的，改为 `activeTab` 或可选权限。
   - `cookies` / `webRequestBlocking` 只在宽主机权限叠加时构成最高风险组合。

4. **内容脚本与页面注入面**
   - `content_scripts.matches` 是否只覆盖必要站点；`all_frames` 是否必须；`match_about_blank` /
     `match_origin_as_fallback` 是否扩大注入面。
   - MV3 `world: "MAIN"` 会把代码注入页面上下文，与页面共享 JS 环境；除非确有需要，保持
     `ISOLATED` 并通过 `postMessage` 做受控通信。
   - 注入脚本是否信任页面输入 / DOM、是否把 `window.postMessage` 当作可信通道（与 `web-injection-review`
     协作）。

5. **消息通道与资源暴露**
   - `externally_connectable.matches` 是否只允许自有 Web 源；禁止 `<all_urls>` / `*`。
     `externally_connectable.ids` 是否限定到合作扩展。
   - `web_accessible_resources` 是否只暴露必要资源、是否限定 `matches` / `extension_ids`；避免把
     带敏感能力的 HTML / JS 暴露给任意站点。
   - 扩展消息处理是否校验 `sender.origin` / `sender.id` / `sender.tab`，并对消息做结构与权限校验。

6. **CSP 与远程代码**
   - 检查 `content_security_policy`（MV3 取 `extension_pages`，MV2 为字符串）是否含 `'unsafe-eval'`、
     `'unsafe-inline'`、`'wasm-unsafe-eval'`、通配或远程脚本源。
   - MV3 不允许远程代码执行；核实 service worker 与扩展页面不加载远程脚本、不 `eval` 用户输入、
     不用远程配置直接执行代码。

7. **更新、原生宿主与发布**
   - `update_url` 必须 HTTPS；商店分发时核实清单未被篡改；自托管 / 企业分发核实更新服务器与签名。
   - `nativeMessaging` 的宿主清单是否只允许必要扩展、宿主路径与参数是否固定；与主机端评审协作。
   - 发布包与源码清单一致（权限、CSP、content script 无构建期偷偷放大）；版本号与签名 / 商店校验。

8. **证据、优先级与修复**
   - 优先级：`debugger` / 宽主机 + `webRequestBlocking` / MAIN world 注入 / CSP 允许 eval 或远程脚本
     → 宽主机 / 宽 `web_accessible_resources` / 开放 `externally_connectable` / 远程代码 →
     可选权限、`all_frames`、`history` 等加固项。
   - 每条结论写：扩展 / manifest 版本、字段原始值、证据来源与 UTC 时间、为什么构成风险、可验证的
     根因修复与复核方式；未确认项单列。

## Evidence and Uncertainty

- 证据形态：`来源 + 扩展名 / 版本 / manifest 版本 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；
  商店页面只作辅助，优先保留机器可核对的 `manifest.json` 字段与源码片段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造权限、
  CSP、匹配模式、更新地址或商店状态。
- 区分 `未声明` 与 `显式安全`：没有 `host_permissions` 是 MV3 的正常情况，不等于「无访问」；
  没有 `content_security_policy` 时使用浏览器默认 CSP，不要写成「无 CSP」。
- 权限风险取决于功能与分发场景：不把「声明了某权限」直接写成「已被滥用」；结论写成候选并说明影响前提。

## Verification

- [ ] 授权范围、扩展 / 版本 / 浏览器 / 分发渠道与证据时间（UTC）已确认。
- [ ] `permissions` / `optional_permissions` / `host_permissions` / `optional_host_permissions` 已逐项核对。
- [ ] `content_scripts` 的 `matches` / `world` / `all_frames` 已核对。
- [ ] `web_accessible_resources` / `externally_connectable` 暴露面已核对。
- [ ] `content_security_policy` 与远程代码执行点已核对。
- [ ] 敏感权限（`debugger` / `nativeMessaging` / `proxy` / `clipboardRead` / `management` / `history` /
      `cookies` / `webRequestBlocking`）与宽主机叠加已核对。
- [ ] `update_url` 传输与发布包清单一致性已核对。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未加载扩展、未执行脚本、未访问任何 URL。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_extension_manifest.py`](scripts/check_extension_manifest.py) 是本 skill 自带的只读、离线
检查脚本：解析本地 `manifest.json`（单文件或目录扫描），不加载扩展、不执行脚本、不访问 URL、不修改输入。

```bash
python skills/browser-extension-review/scripts/check_extension_manifest.py --input manifest.json
python skills/browser-extension-review/scripts/check_extension_manifest.py --input ./extensions --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 22 条规则覆盖 MV2 遗留、宽主机 / 可选宽主机、内容脚本范围与 MAIN world / all_frames、
  `web_accessible_resources`、`externally_connectable`、CSP 的 `unsafe-eval` / `unsafe-inline` /
  远程源 / `wasm-unsafe-eval`、敏感权限、`webRequestBlocking` / `cookies` 与宽主机叠加、HTTP
  `update_url` 以及清单完整性；缺少或格式异常字段输出 `EXT-INCOMPLETE-MANIFEST`（info）。
- 输出只是**启发式候选**，必须结合扩展源码、分发渠道与浏览器版本人工确认；单元测试
  `tests/test_check_extension_manifest.py` 在仓库夹具上离线实跑通过，**未在真实扩展 / 浏览器 /
  商店环境中实跑**。

## References

- [`references/extension-review-checklist.md`](references/extension-review-checklist.md) — manifest 字段、
  权限最小化、内容脚本与消息通道、CSP、更新与原生宿主检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — manifest
  字段约定、证据分级、优先级矩阵、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体字段与默认值以浏览器官方最新文档为准）：

- Chrome Extensions manifest reference: <https://developer.chrome.com/docs/extensions/reference/manifest>
- Chrome Extensions security best practices: <https://developer.chrome.com/docs/extensions/develop/concepts/security>
- MDN WebExtensions manifest.json: <https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json>
- MDN Content scripts / `content_security_policy`: <https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json/content_security_policy>

## 维护信息

- 可执行层：`scripts/check_extension_manifest.py` 自研离线只读脚本；单元测试
  `tests/test_check_extension_manifest.py` 在仓库夹具上离线实跑通过，**未在真实扩展 / 浏览器上实跑**；
  下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 B（`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit
  `87435c9`）的浏览器扩展 / 客户端安全主题；为 `Inspired by ... reference only, no text copied`；
  正文、references 与脚本均为自有措辞 / 自写实现。
