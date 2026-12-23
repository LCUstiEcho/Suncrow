---
name: electron-security-review
description: >
  Read-only, evidence-first review of Electron desktop application security posture from local
  configuration and posture exports: BrowserWindow webPreferences (nodeIntegration, contextIsolation,
  sandbox, webSecurity), preload and IPC exposure, navigation and new-window handling, permission
  handlers, CSP and remote content, custom protocol handlers, Electron fuses, ASAR integrity and
  auto-update verification. Use when assessing Electron apps you own or are authorized to review.
  Parses local exports only; never launches the app, executes preload code, opens URLs or modifies files.
---

# Electron 桌面应用安全姿态评审（Electron security posture review）

对自有或已获书面授权的 Electron 桌面应用做一次**只读、证据优先**的安全姿态评审：从 `package.json`、
BrowserWindow 构造参数、preload 脚本、IPC 注册、会话与权限处理、打包配置（electron-builder /
electron-forge）、fuses 与更新配置中核对渲染层隔离、IPC 暴露面、导航与权限边界、内容加载策略、
自定义协议、代码完整性与更新验签。产出：应用 / 窗口清单、原始证据快照、姿态矩阵、风险优先级、
可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 姿态导出，不启动应用、
不执行 preload / renderer 代码、不打开 URL、不调用 IPC、不触发更新、不修改任何文件。

## 与相邻 skill 的分工

- `client-storage-review`：本地存储位置、敏感度与保护、备份同步归它；本 skill 评进程模型、窗口隔离与
  IPC / 更新 / 协议等应用层姿态，不重复判定存储介质。
- `supply-chain-intake-review` / `third-party-code-review`：依赖包、Electron 发行包、安装器与
  签名证书的来源尽调归它们；本 skill 在运行时配置层评 fuses、ASAR 与更新验签。
- `crypto-tls-review`：更新通道与远端 API 的 TLS 套件、证书链归它；本 skill 只核对更新是否走 HTTPS
  与是否验证签名。
- `web-injection-review` / `web-xss-review`：渲染层 XSS / 注入的代码级评审归它们；本 skill 评
  `webSecurity`、CSP、`nodeIntegration` 等配置前提，配置不安全会放大它们的风险。
- `llm-app-security-review`：Agent / LLM 工具调用的权限边界归它；本 skill 只评 Electron 提供的
  IPC / preload 桥接面是否过宽。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 Electron 应用与构建产物；记录应用名、版本、平台、环境
  （production / staging / dev）与证据时间（UTC）。
- **只读采集**：使用仓库源码、构建配置、打包产物解包清单、管理面导出或人工整理后的 JSON 姿态导出；
  不安装未知来源的安装包，不从未知站点下载 electron 二进制。
- **不动态触发**：不启动应用做导航 / 协议 / 更新 / IPC 探测；不构造恶意页面、不注入 preload、
  不调用 `shell.openExternal`、不触发自定义协议、不向更新服务器发请求。需要动态验证时交由授权的
  host / 浏览器工具或应用安全团队在隔离环境完成。
- **不改配置**：不修改 `BrowserWindow` 参数、fuses、ASAR、更新通道或签名配置；修复建议交授权方执行。
- **数据最小化**：报告不写签名私钥、更新令牌、内部主机名与真实用户数据；必要时用稳定别名替换。
- **证据优先**：区分「显式配置」「源码推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，不要默认安全；
  `0 条候选` 只表示没有命中规则，不表示应用已安全。

## Workflow

1. **范围与应用 / 窗口清单**
   - 列出应用、版本、目标平台、Electron 版本、发布渠道与运行环境；标出所有 `BrowserWindow` /
     `BrowserView` / `WebContentsView` / `<webview>` 入口与承载页面。
   - 区分主窗口、登录 / 支付 / 管理等高敏感窗口、第三方内容或远程内容窗口、弹窗与子窗口。

2. **只读材料采集**（检查表见 [`references/electron-review-checklist.md`](references/electron-review-checklist.md)）
   - 渲染层：每个窗口的 `webPreferences`（`nodeIntegration`、`contextIsolation`、`sandbox`、
     `webSecurity`、`allowRunningInsecureContent`、`webviewTag`、`enableRemoteModule`、`preload`）。
   - 桥接层：preload 通过 `contextBridge` 暴露的方法与频道，是否暴露 `ipcRenderer` 或泛化
     `invoke` / `send`；主进程 IPC handler 是否校验 sender、参数与频道白名单。
   - 导航与权限：`will-navigate` / `setWindowOpenHandler` / `setPermissionRequestHandler` /
     `setPermissionCheckHandler` 策略，外部链接是否校验后交给系统浏览器。
   - 内容加载：是否加载远程内容、是否启用 CSP、CSP 指令是否含 `unsafe-eval` / `unsafe-inline` /
     通配或远程脚本源、是否禁用 `webSecurity`。
   - 会话与协议：`session` / partition 是否隔离、自定义协议是否注册并校验输入 / 主机白名单、
     `web_accessible_resources` 等价暴露面（Electron 场景为自定义协议与文件访问）。
   - 完整性：Electron fuses（`runAsNode`、`nodeOptions`、`nodeCliInspect`、ASAR integrity、
     only-load-from-ASAR）、打包签名、更新通道与更新包验签。

3. **渲染层隔离**
   - 生产窗口应为 `contextIsolation: true`、`sandbox: true`、`nodeIntegration: false`、
     `webSecurity: true`；只在确有需要时开启 `webviewTag` 或 `remote`，并写清补偿控制与到期时间。
   - 对照 Electron 官方安全清单逐项记录显式值；缺失字段不要写成「已禁用」。

4. **preload 与 IPC**
   - preload 只通过 `contextBridge.exposeInMainWorld` 暴露窄方法；禁止把 `ipcRenderer` 本体或
     `ipcRenderer.invoke` / `send` 泛化包装直接暴露给页面。
   - 每个 `ipcMain.handle` / `on` 校验 `event.senderFrame` 来源、频道白名单与参数结构；对敏感操作
     再做授权与业务校验（不要只靠渲染层）。
   - 检查是否有任意频道转发、路径拼接、`shell.openExternal` 参数直通等高危桥接模式。

5. **导航、窗口、权限与外链**
   - `will-navigate` / `will-redirect` 是否按允许列表拦截；`setWindowOpenHandler` 是否默认 `deny`。
   - `setPermissionRequestHandler` 是否默认拒绝并逐项审批（摄像头、麦克风、通知、剪贴板、地理位置、
     蓝牙、串口等）；`setPermissionCheckHandler` 是否一致。
   - 外链是否只允许 `http(s)`、经主机允许列表校验后交给系统浏览器；禁止对不可信输入调用
     `shell.openExternal` / `shell.openPath`。

6. **内容加载与 CSP**
   - 优先只加载本地或打包内资源；加载远程内容时必须有隔离、严格 CSP 与降级方案。
   - CSP 在 `session.webRequest.onHeadersReceived` 或页面 meta 中显式设置；`script-src` 不含
     `'unsafe-eval'`、`'unsafe-inline'`、`*` 或远程源；`object-src 'none'`、`base-uri 'self'`。
   - 生产环境禁用 DevTools 或通过策略限制编辑；`allowRunningInsecureContent` 与 `webSecurity: false`
     仅作为高危例外。

7. **协议、会话与完整性**
   - 自定义协议（`protocol.handle` / `registerFileProtocol` 等）只映射到固定根目录、校验路径与主机、
     禁止目录穿越；不要对任意路径或 URL 透传。
   - 高敏感窗口使用独立 `partition`；共享会话时评估 Cookie / 缓存 / 登录态相互影响。
   - fuses 关闭 `runAsNode`、`nodeOptions`、`nodeCliInspect`，开启 `EnableEmbeddedAsarIntegrityValidation`
     与 `OnlyLoadAppFromAsar`（以当前 Electron 版本文档为准）；对 fuses 做发布后复核。
   - 自动更新走 HTTPS、验证代码签名、防降级 / 重放；更新清单与包哈希固定。

8. **运行时版本与发布**
   - 记录 Electron 版本与官方支持窗口；EOL / 停止安全更新的版本按高危候选处理。
   - 检查安装包 / 应用签名、公证、Hardened Runtime / `--enable-sandbox` 等平台加固配置（与平台安全
     团队协作）；记录不属于本 skill 的项为相邻域。

9. **证据、优先级与修复**
   - 优先级：渲染层可直达 Node / IPC 泛化桥接 / webSecurity 关闭 / 更新未验签 → 导航与权限缺失 /
     CSP 缺失或可绕过 / 远程内容 → fuses 与 ASAR / 会话隔离 / 元数据卫生。
   - 每条结论写：应用 / 窗口、字段原始值或脱敏摘要、证据来源与 UTC 时间、为什么构成风险、可验证的
     根因修复与复核方式；未确认项单列。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 应用 / 窗口 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；截图只作辅助，
  优先保留机器可核对的源码片段与 JSON 字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  Electron 版本、fuses 状态、CSP 指令、更新配置或签名信息。
- 区分 `未导出` 与 `显式为安全值`：没有 `sandbox` 字段是未知，`sandbox: false` 才是明确关闭；
  没有 `csp` 字段不能写成「无 CSP」或「已配置 CSP」。
- 对 Electron 默认值（如 `nodeIntegration`、`sandbox`、`webSecurity` 的默认值随版本 / 平台变化）
  必须引用当前官方文档或源码，不凭记忆断言。

## Verification

- [ ] 授权范围、应用 / 窗口清单、环境与证据时间（UTC）已确认。
- [ ] 每个窗口的 `nodeIntegration` / `contextIsolation` / `sandbox` / `webSecurity` /
      `allowRunningInsecureContent` / `webviewTag` / `remote` 已核对。
- [ ] preload 暴露面与所有 IPC handler 的 sender / 参数 / 频道校验已核对。
- [ ] 导航、新窗口、权限请求 / 检查、外链打开策略已核对。
- [ ] 远程内容、CSP、DevTools（生产）、自定义协议与会话隔离已核对。
- [ ] fuses、ASAR 完整性、更新通道与验签、Electron 版本支持状态已核对。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未启动应用、未执行 preload / IPC、未触发更新或协议。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_electron_posture.py`](scripts/check_electron_posture.py) 是本 skill 自带的只读、离线检查脚本：
解析本地 JSON / JSONL 姿态导出，不启动 Electron、不加载 URL、不执行 preload / renderer 代码、
不调用 IPC、不触发更新、不修改输入。

```bash
python skills/electron-security-review/scripts/check_electron_posture.py --input electron-posture.json
python skills/electron-security-review/scripts/check_electron_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 31 条规则覆盖渲染层隔离（`nodeIntegration` / `contextIsolation` / `sandbox` / `webSecurity` /
  不安全内容 / `webviewTag` / `remote`）、preload 暴露、CSP、远程内容、导航 / 新窗口 / 权限 / DevTools /
  外链、IPC 校验、fuses、ASAR 完整性、更新验签与传输、自定义协议、会话隔离、Electron 支持状态；
  缺少核心字段时输出 `ELEC-INCOMPLETE-POSTURE`（info），不把缺失字段当成安全。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合源码与运行时配置人工确认；单元测试
  `tests/test_check_electron_posture.py` 在仓库夹具上离线实跑通过，**未在真实 Electron 应用 / 安装包 /
  更新通道上实跑**。

## References

- [`references/electron-review-checklist.md`](references/electron-review-checklist.md) — 渲染层、
  preload / IPC、导航与权限、CSP 与内容加载、会话与协议、fuses / ASAR、更新、版本与发布检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读导出字段、
  证据分级、优先级矩阵、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、fuses 名称与参数以官方最新文档为准）：

- Electron Security Checklist: <https://www.electronjs.org/docs/latest/tutorial/security>
- Electron Fuses: <https://www.electronjs.org/docs/latest/tutorial/fuses>
- Electron `BrowserWindow` / `webPreferences`: <https://www.electronjs.org/docs/latest/api/browser-window>
- Electron `contextBridge` / IPC: <https://www.electronjs.org/docs/latest/tutorial/ipc>
- Electron `protocol` / custom protocols: <https://www.electronjs.org/docs/latest/api/protocol>

## 维护信息

- 可执行层：`scripts/check_electron_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_electron_posture.py` 在仓库夹具上离线实跑通过，**未在真实 Electron 应用上实跑**；
  下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 B（`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit
  `87435c9`）的 Electron / 桌面应用安全主题；为 `Inspired by ... reference only, no text copied`；
  正文、references 与脚本均为自有措辞 / 自写实现。
