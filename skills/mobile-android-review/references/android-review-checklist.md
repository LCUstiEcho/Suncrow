# Android 应用检查表

用法：按 `SKILL.md` 第 2–5 步逐项填写。ID `MOB-AND-*` 为本仓库自编编号；字段名以 AndroidManifest / API 为准。
结论写：`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `不适用`；动态结论要注明测试设备与时间。

## 1. 清单与组件

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-AND-1 | 构建与签名 | 版本、签名证书 SHA-256、debuggable、测试 / 生产证书是否混用 | release 包 `debuggable=true`；debug 证书签名 |
| MOB-AND-2 | 导出 Activity | `exported=true` 的 Activity、intent-filter、是否处理敏感动作 | 未校验调用方的导出管理 / 支付 / 跳转页 |
| MOB-AND-3 | 导出 Service / Receiver | 导出的后台组件、隐式广播接收、权限保护 | 任意应用可触发的敏感操作 |
| MOB-AND-4 | Content Provider | 导出与 `grantUriPermissions`、路径权限、SQL 注入面（输入是否直接拼查询） | 任意应用可读 / 写数据 |
| MOB-AND-5 | 权限与保护级别 | 自定义权限的 `protectionLevel`、`uses-permission` 最小化 | 自定义权限为 normal 却保护敏感组件 |
| MOB-AND-6 | PendingIntent | `FLAG_MUTABLE` / `FLAG_IMMUTABLE`、基础 Intent 是否显式 | 可变的隐式 PendingIntent |
| MOB-AND-7 | 深链与 App Links | scheme / host / path、`autoVerify`、参数是否进入敏感逻辑或 WebView | `myapp://webview?url=` 之类可加载任意地址 |
| MOB-AND-8 | 备份与调试 | `allowBackup`、`fullBackupContent` / `dataExtractionRules`、`debuggable` | 敏感数据被默认备份；备份规则未排除密钥 |

## 2. WebView 与内容加载

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-AND-9 | JavaScript 桥 | `addJavascriptInterface` 暴露的对象与方法、是否加载不可信内容 | 桥接对象暴露敏感能力给任意页面 |
| MOB-AND-10 | 文件访问 | `setAllowFileAccess`、`setAllowFileAccessFromFileURLs`、`setAllowUniversalAccessFromFileURLs` | 允许 file:// 页面读取任意本地文件 |
| MOB-AND-11 | URL 与导航 | `shouldOverrideUrlLoading`、`shouldInterceptRequest`、自定义 scheme、host 白名单 | 加载任意 URL、未限制 scheme |
| MOB-AND-12 | TLS 错误处理 | `onReceivedSslError` 是否调用 `proceed()` | 忽略证书错误 |
| MOB-AND-13 | 内容注入 | JS 注入、`evaluateJavascript` 拼接不可信输入 | 把深链 / 外部数据拼进脚本 |

## 3. 网络配置

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-AND-14 | 明文流量 | `usesCleartextTraffic`、`network_security_config` 明文例外 | 全局允许明文或对生产域名例外 |
| MOB-AND-15 | 信任锚 | 自定义 CA / `trust-anchors`、调试信任 | 信任用户安装的 CA 到生产流量 |
| MOB-AND-16 | 证书固定 | pin 配置 / 代码实现、备份 pin、更新策略 | 无固定；或固定写死到期无法轮换 |
| MOB-AND-17 | 端点与鉴权 | 端点是否硬编码、token 存储与刷新、认证流程 | 长期 token 写在明文存储或日志 |
| MOB-AND-18 | 出站校验 | 是否信任服务端返回的跳转 / URL | 任意 URL 重定向到内部能力 |

## 4. 存储、敏感逻辑与 SDK

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| MOB-AND-19 | 本地存储 | SharedPreferences、SQLite、文件、缓存、外部存储 | token / 个人数据明文写入；外部存储落盘 |
| MOB-AND-20 | Keystore 使用 | 密钥生成与使用方式、是否导出 / 备份密钥 | 密钥硬编码或可导出 |
| MOB-AND-21 | 日志 | `Log.*`、第三方 SDK 日志 | 输出 token、手机号、身份信息 |
| MOB-AND-22 | 客户端逻辑 | 授权 / 付费 / 功能开关是否仅客户端判断 | 仅前端 / 客户端开关控制安全功能 |
| MOB-AND-23 | 硬编码敏感信息 | 代码 / 资源 / native lib 中的密钥、密钥库口令、端点 | 真实密钥入库（只记位置与打码，通知轮换） |
| MOB-AND-24 | 第三方 SDK | 清单、版本、数据收集行为、隐私清单 | 来源不明或过旧 SDK |
| MOB-AND-25 | 完整性 / 反调试 | root / 调试 / 重打包检测、签名校验 | 仅依赖客户端检测作为唯一防护（说明其局限） |

## 5. 动态验证记录（仅授权）

| 项 | 记录 |
|:---|:---|
| 设备 | 型号 / Android 版本 / 是否 root（仅自有设备） |
| 账号 | 测试账号（不写真实凭据） |
| 操作 | `adb` 命令摘要、深链 / 组件触发、传入的 canary |
| 观察 | 结果、logcat 摘要、存储路径（打码） |
| 结论 | `已确认` / `假设（待验证）` / `UNVERIFIED` + 证据编号 |

提醒：静态确认「导出 / 可调用」后，仍需说明能造成的实际效果；不要把「导出组件」直接写成「任意应用可完全控制」。
