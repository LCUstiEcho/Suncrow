# Electron 应用安全评审检查表（electron review checklist）

按窗口 / 进程模型逐项核对。每项记录：字段原始值、证据来源（文件:行 / 配置键 / 导出字段）、
环境、UTC 时间。未知写 `UNVERIFIED`，不要按默认值猜测。

## 1. 范围与清单

- [ ] 应用名、版本、Electron 版本、目标平台（Windows / macOS / Linux）、发布渠道、环境。
- [ ] 所有窗口入口：主窗口、登录 / 支付 / 管理窗口、远程内容窗口、子窗口 / 弹窗、`<webview>`。
- [ ] 所有 preload 脚本、IPC 频道与主进程 handler 清单、自定义协议、更新通道。
- [ ] 哪些窗口承载不可信内容（第三方页面、用户内容、Markdown / HTML 预览、内嵌浏览器）。

## 2. BrowserWindow / webPreferences

| 字段 | 安全基线 | 风险说明 | 规则 id |
|:---|:---|:---|:---|
| `nodeIntegration` | `false` | 渲染层可直达 Node API | `ELEC-NODE-INTEGRATION` |
| `contextIsolation` | `true` | preload 与页面共享上下文，桥接易被篡改 | `ELEC-CONTEXT-ISOLATION` |
| `sandbox` | `true` | 渲染进程未受 Chromium 沙箱保护 | `ELEC-SANDBOX-DISABLED` |
| `webSecurity` | `true` | 关闭同源策略，放大 XSS / 跨源读取 | `ELEC-WEB-SECURITY-DISABLED` |
| `allowRunningInsecureContent` | `false` | HTTPS 页面加载 HTTP 资源 | `ELEC-INSECURE-CONTENT` |
| `webviewTag` | `false` 或严格受控 | `<webview>` 自带独立解析与导航面 | `ELEC-WEBVIEW-TAG` |
| `enableRemoteModule` / `remote` | `false` | 渲染层可访问主进程对象 | `ELEC-REMOTE-MODULE` |
| `preload` | 最小化、仅暴露窄 API | 暴露 `ipcRenderer` 或泛化桥接 | `ELEC-PRELOAD-IPC-EXPOSURE` / `ELEC-PRELOAD-GENERIC-BRIDGE` |

- [ ] `webPreferences` 是否通过共享常量 / 工厂统一设置，避免某个窗口漏配。
- [ ] 是否存在 `nodeIntegrationInWorker` / `nodeIntegrationInSubFrames` / `enableBlinkFeatures` 等额外开关。
- [ ] 是否存在 `disableBlinkFeatures: 'Auxclick'` 等非默认项及其理由。

## 3. preload 与 IPC

- [ ] preload 只使用 `contextBridge.exposeInMainWorld` 暴露经过白名单的窄方法。
- [ ] 不暴露 `ipcRenderer` 本体、`ipcRenderer.invoke` / `send` 泛化包装、`require` / `process` / `Buffer`。
- [ ] 暴露的方法对参数做类型 / 结构 / 长度校验，不接受任意路径、任意 URL、任意频道。
- [ ] `ipcMain.handle` / `on` 校验 `event.senderFrame` 来源窗口与 origin，校验失败直接拒绝。
- [ ] 频道按白名单注册；不实现任意转发 / 动态频道 / `eval` 式桥接。
- [ ] 敏感操作（文件读写、命令执行、凭据存取、打开外链、系统对话框）在主进程再做授权与业务校验。

## 4. 导航、新窗口、权限与外链

- [ ] `will-navigate` / `will-redirect` 按允许列表拦截，默认拒绝外部导航。
- [ ] `setWindowOpenHandler` 默认 `deny`；需要弹出时只打开校验过的内部窗口或交给系统浏览器。
- [ ] `setPermissionRequestHandler` 默认拒绝并按来源 / 权限逐项审批；`setPermissionCheckHandler`
      与之保持一致。
- [ ] 权限清单（摄像头、麦克风、通知、剪贴板读写、地理位置、蓝牙、串口、HID、USB、文件系统）逐项评审。
- [ ] `shell.openExternal` / `shell.openPath` 只接收经 `http(s)` 协议与主机允许列表校验后的 URL，
      不直通渲染层输入；禁止 `file:`、`javascript:`、自定义协议与 UNC 路径滥用。
- [ ] 生产环境通过 `webContents.closeDevTools` / 策略 / 构建开关禁用 DevTools 或限制其开启方式。

## 5. 内容加载与 CSP

- [ ] 优先加载打包内本地资源；远程内容（`loadURL` / `loadFile` 之外的站点、iframe、广告、支付页）是否必要。
- [ ] 通过 `session.webRequest.onHeadersReceived` 或页面 meta 设置 CSP；每个窗口策略一致。
- [ ] `script-src` 不含 `'unsafe-eval'`、`'unsafe-inline'`、`*` 或远程脚本源；`object-src 'none'`；
      `base-uri 'self'`；`frame-ancestors` 合理。
- [ ] 不允许 `data:` / `blob:` 脚本源（除非有明确理由与补偿控制）。
- [ ] 远程内容窗口不得同时拥有 Node / preload / 宽 IPC。
- [ ] 不使用 `webSecurity: false` 或 `allowRunningInsecureContent: true` 作为跨域/混合内容 workaround。

## 6. 自定义协议与会话

- [ ] 自定义协议（`protocol.handle` / `registerFileProtocol` / `registerHttpProtocol` 等）只映射到固定根目录。
- [ ] 协议 URL 解析后规范化路径并校验必须位于根目录内，拒绝 `..`、编码绕过、绝对路径、UNC。
- [ ] 协议只服务白名单文件与 MIME 类型，不执行任意脚本、不返回目录列表。
- [ ] 高敏感窗口使用独立 `partition`；共享会话时评估 Cookie、缓存、登录态的相互影响。
- [ ] `session.clearStorageData` / 登出清理逻辑与多账号隔离。

## 7. fuses、ASAR 与更新

| fuses / 配置 | 安全基线 | 规则 id |
|:---|:---|:---|
| `runAsNode` / `nodeOptions` | 关闭 | `ELEC-FUSE-NODE-CAPABLE` |
| `nodeCliInspect` / inspect 参数 | 关闭 | `ELEC-FUSE-INSPECT` |
| `EnableEmbeddedAsarIntegrityValidation` | 开启 | `ELEC-ASAR-INTEGRITY-OFF` |
| `OnlyLoadAppFromAsar` | 开启 | `ELEC-LOAD-OUTSIDE-ASAR` |

- [ ] 发布后对最终产物复核 fuses（不能用源码默认值代替产物值）。
- [ ] 更新通道 HTTPS；更新包校验代码签名与完整性；拒绝降级 / 重放；更新清单固定。
- [ ] 安装包 / 应用签名、公证、Hardened Runtime / 沙箱等平台加固（与平台安全团队协作）。
- [ ] 自动更新失败与回滚路径不会降级到未签名版本。

## 8. 运行时版本与发布

- [ ] Electron 版本在官方支持窗口内；EOL 版本按高危候选处理（`ELEC-ELECTRON-UNSUPPORTED`）。
- [ ] 构建产物与源码的 fuses / CSP / 协议 / 更新配置一致（构建期差异单独记录）。
- [ ] 调试构建、source map、测试端点、默认凭据不进入生产发布包。
- [ ] 第三方 SDK / 插件是否通过 preload 或远程脚本引入，其边界已评审。

## 9. 证据记录模板

```text
应用 / 版本 / 平台 / 环境：
窗口 / 页面：
字段：原始值或脱敏摘要
证据来源：文件:行 / 配置键 / 导出字段 / 产物解包清单
时间（UTC）：
判定：已确认 / 导出推断 / 假设（待验证）/ UNVERIFIED
规则 id（如有）：
说明：
```
