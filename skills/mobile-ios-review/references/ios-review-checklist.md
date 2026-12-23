# iOS 应用检查表

用法：按 `SKILL.md` 第 2–5 步逐项填写。ID `MOB-IOS-*` 为本仓库自编编号；字段名以 Apple 文档为准。
结论写：`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `不适用`；动态结论注明设备与时间。

## 1. Info.plist 与网络

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-IOS-1 | 构建与签名 | 版本 / build、Bundle id、签名类型（开发 / Ad Hoc / 企业 / App Store）、是否含调试符号 | release 分发使用开发签名；含调试开关 |
| MOB-IOS-2 | ATS | `NSAppTransportSecurity`：`NSAllowsArbitraryLoads`、例外域名、`NSAllowsLocalNetworking` | 生产包允许任意加载或对生产域名例外 |
| MOB-IOS-3 | 本地网络与隐私权限 | 本地网络、相机、麦克风、相册、定位、通讯录等用途描述与最小化 | 申请与功能无关的权限；描述含糊 |
| MOB-IOS-4 | 文件共享与文档 | `UIFileSharingEnabled`、`LSSupportsOpeningDocumentsInPlace`、文件提供者 | 敏感文档对用户 / 其它应用可见 |
| MOB-IOS-5 | 剪贴板 | 是否把 token / 敏感信息写入通用剪贴板 | 敏感数据进入剪贴板（可被其它应用或通用剪贴板读取） |

## 2. 深链与关联域名

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-IOS-6 | 自定义 URL scheme | `CFBundleURLTypes` 与处理逻辑、参数校验、是否触发敏感动作 | 任意应用可唤起登录 / 支付 / 数据写入参数 |
| MOB-IOS-7 | Universal Links | Associated Domains、`apple-app-site-association` 路径范围、参数校验 | 共享域名 / 通配路径导致任意链接进入应用 |
| MOB-IOS-8 | 查询其它应用 | `LSApplicationQueriesSchemes` | 过宽的 scheme 查询列表（指纹面） |
| MOB-IOS-9 | 跳转与重定向 | 深链参数进入 WebView 或重定向 | `myapp://open?url=` 之类可加载任意地址 |

## 3. Entitlements 与 Keychain

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-IOS-10 | 能力最小化 | entitlements：Keychain access groups、App Groups、Associated Domains、推送、网络扩展、HealthKit 等 | 申请与功能无关的能力或组 |
| MOB-IOS-11 | Keychain 可访问性 | `kSecAttrAccessible` 各类别、`ThisDeviceOnly` 与否 | 敏感项使用 `AfterFirstUnlock` 且可随备份迁移 |
| MOB-IOS-12 | Keychain 访问组 | access group 与 App Group 共享范围 | 与其它 App / 扩展共享超出所需 |
| MOB-IOS-13 | 硬编码密钥 | 代码 / 资源中密钥、口令、证书私钥 | 真实凭据入库（只记位置与打码，通知轮换） |

## 4. WKWebView 与注入面

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-IOS-14 | 脚本消息桥 | `WKScriptMessageHandler` 暴露的方法与参数校验 | 桥接方法执行敏感操作或把参数当代码 / 命令 |
| MOB-IOS-15 | 本地文件加载 | `loadFileURL`、`loadHTMLString`、文件 URL 读取权限 | 加载不可信 HTML 且允许其读取本地文件 |
| MOB-IOS-16 | 导航限制 | `decidePolicyForNavigationAction` 是否限制 scheme / host | 允许任意 URL 加载 |
| MOB-IOS-17 | 证书挑战 | `didReceiveAuthenticationChallenge` 处理逻辑 | 无条件信任服务端证书 |
| MOB-IOS-18 | JS 注入 | `evaluateJavaScript` 拼接外部 / 深链输入 | 不可信输入进入脚本上下文 |

## 5. 存储、本地认证、扩展与 SDK

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-IOS-19 | 本地存储 | NSUserDefaults、plist、文件、Core Data / SQLite、缓存 | token / 个人数据明文落盘 |
| MOB-IOS-20 | 备份排除 | 敏感文件是否设置 `isExcludedFromBackup` | 敏感数据随 iCloud / 本地备份外流 |
| MOB-IOS-21 | 本地认证 | LAContext 使用、是否可被设备口令降级、后端是否独立校验 | 仅靠本地 Face ID 判断即授权敏感操作 |
| MOB-IOS-22 | 界面泄露 | 后台快照、截屏、无障碍、通知内容 | 后台切换快照暴露敏感页面；通知显示敏感内容 |
| MOB-IOS-23 | 日志 | NSLog / os_log / 第三方日志 | 输出 token、个人数据 |
| MOB-IOS-24 | 扩展与共享容器 | 扩展可读写的共享容器、扩展权限 | 键盘 / 小组件 / 分享扩展访问超出所需数据 |
| MOB-IOS-25 | 第三方 SDK | 清单、版本、隐私清单、网络行为 | 来源不明或过旧 SDK；无隐私清单 |
| MOB-IOS-26 | 越狱 / 篡改检测 | 检测逻辑与覆盖面 | 仅依赖客户端检测作为唯一防护（说明其局限） |

## 6. 动态验证记录（仅授权）

| 项 | 记录 |
|:---|:---|
| 设备 | 型号 / iOS 版本 / 是否越狱（仅自有设备） |
| 账号 | 测试账号（不写真实凭据） |
| 操作 | 深链触发、测试登录、容器 / 日志查看方式 |
| 观察 | 结果、日志摘要、存储路径（打码） |
| 结论 | `已确认` / `假设（待验证）` / `UNVERIFIED` + 证据编号 |
