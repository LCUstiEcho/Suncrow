---
name: mobile-ios-review
description: >
  Authorised security review of iOS applications: Info.plist and entitlements, URL schemes and universal
  links, App Transport Security, Keychain access groups and accessibility classes, WKWebView configuration
  and bridges, pasteboard and document interaction, local authentication and biometrics, extensions and
  shared containers, log and backup leakage, third-party SDKs, signing and provisioning. Static analysis
  on IPA or build artifacts first; dynamic only on owned devices with test accounts. Not for shared
  client-storage patterns across platforms (use client-storage-review) and not for native binary reversing
  tooling (use rea or ghidra).
---

# iOS 应用授权评审

对自有或已获授权的 iOS 应用做「配置与权限（entitlements）→ 深链 / Universal Links → Keychain 与本地认证 → WKWebView → 数据泄露面 → 扩展与第三方 SDK」的评审。
产出：配置与代码证据、按已证明影响定级的发现与修复建议。本 skill 与 Suncrow 无关；不提供越狱绕过、重签名分发或恶意 IPA。

## 与相邻 skill 的分工

- `rea` / `ghidra`：Mach-O 原生代码逆向；本 skill 审 plist、entitlements、Swift / ObjC 层与配置，需要逆向时引用其结论。
- `client-storage-review`：跨平台存储与备份深入方法论；本 skill 覆盖 iOS 侧 Keychain / 容器 / 备份相关的检查项。
- `mobile-android-review`：Android 平台对应评审。
- `web-authz-review` / `api-security`：后端接口授权测试；本 skill 只看客户端如何调用与校验。

## 授权与安全边界

- **需要**：IPA 或构建产物、版本 / build 号、Bundle id、来源（App Store / TestFlight / 企业分发 / 自有构建）、测试设备与测试账号、允许的测试类型、时间窗与联系人。
- 静态优先；动态只在自己拥有或明确授权的测试设备 + 测试账号上进行；不安装来源不明的 IPA，不对他人设备操作。
- 动态验证只做最小、无害的检查（如用测试账号登录后查看应用自有容器的存储），不绕过真实用户数据与生产后端权限。
- 报告不包含真实密钥、token、个人数据；硬编码凭据只记位置与打码，并通知轮换。

## Workflow

1. **范围与样本**
   - 记录 Bundle id、版本 / build、签名与描述文件类型、分发渠道、最低 iOS 版本、是否含扩展（Widget、Keyboard、Share、Notification Service 等）。
   - 确认测试设备（iOS 版本、是否越狱）与测试账号、授权范围。

2. **Info.plist 与 entitlements**（检查项见 [`references/ios-review-checklist.md`](references/ios-review-checklist.md)）
   - App Transport Security：`NSAllowsArbitraryLoads`、例外域名、`NSAllowsLocalNetworking` 等；生产构建不应放宽。
   - URL schemes（`CFBundleURLTypes`）、`LSApplicationQueriesSchemes`、Associated Domains（Universal Links 域名）；是否暴露敏感动作。
   - 文件共享与文档：`UIFileSharingEnabled`、`LSSupportsOpeningDocumentsInPlace`、文档提供者、共享容器。
   - Entitlements：Keychain access groups、App Groups、Associated Domains、推送、VPN / Network Extension、HealthKit / 其它敏感能力是否最小必要。
   - 权限用途描述（隐私字符串）与实际使用一致；无水印 / 不必要权限。

3. **深链与 WebView**
   - 自定义 URL scheme：参数校验、是否可触发登录 / 支付 / 数据写入；是否有开放重定向到 WebView。
   - Universal Links：`apple-app-site-association` 的路径范围、是否与其它 App 共享域名、参数校验。
   - WKWebView：`WKScriptMessageHandler` 桥接暴露的方法与参数校验；`loadFileURL` / `loadHTMLString` 是否加载不可信内容；`allowFileAccessFromFileURLs` / `allowUniversalAccessFromFileURLs`（若使用）；导航代理是否限制 scheme / host；证书挑战处理是否校验。

4. **Keychain、本地认证与存储**
   - Keychain 项的可访问性（`kSecAttrAccessible*`、是否 `WhenUnlocked` 系列，是否 `ThisDeviceOnly`）、access group 是否过宽、是否与 App Group 共享。
   - 敏感数据是否落在 NSUserDefaults / plist / 文件 / 缓存 / Core Data / 日志；是否写入剪贴板；是否被备份（`NSURLIsExcludedFromBackupKey`）。
   - 本地认证（`LAContext` / Face ID / Touch ID）：是否有降级到设备口令的合理策略、是否只做前端 gating 而后端仍校验。
   - 截图保护 / 后台快照（若涉及敏感界面）；日志（`NSLog` / `os_log`）是否泄露 token 或个人信息。

5. **扩展、SDK 与加固**
   - App 扩展与主 App 的共享容器内容、扩展可访问的敏感数据与 Keychain 组。
   - 第三方 SDK 清单与版本、隐私清单（`PrivacyInfo.xcprivacy`）、数据收集与网络行为；是否有硬编码密钥或过旧 SDK。
   - 越狱 / 调试检测、反篡改属于纵深防御；说明其可被绕过的局限，不作为主要边界。

6. **动态验证（仅授权后）与判定**
   - 在自有测试设备上用测试账号登录；只读检查应用自有容器 / Keychain（若设备与工具允许）、日志、剪贴板行为；用测试深链传入无害 canary 观察处理逻辑。
   - 每条发现写：位置（plist / entitlements / 文件 / 依赖）、状态、前提、已证明影响、证据、修复建议。
   - 修复建议：收紧 ATS、最小化 entitlements 与 Keychain 组、校验深链与 WebView 桥、用 `ThisDeviceOnly`、后端校验授权、排除备份、移除日志与硬编码凭据。

## Evidence and Uncertainty

- 证据引用：Info.plist / entitlements 片段、代码 `file:line`、资源文件、设备日志摘要、测试设备与时间。
- 区分 `已确认（证据: …）`（静态配置或动态观察）与 `假设（待验证）`（需要特定受害者环境 / 越狱 / 后端配合）；无法验证写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不把「有 URL scheme」直接等同于「可被利用」：要说明是否有参数校验、能触发什么动作。
- 不编造 Bundle id、entitlement 名、SDK 版本或日志内容。

## Verification

- [ ] 样本来源、版本、Bundle id、签名类型、测试设备与授权范围已记录。
- [ ] ATS、URL scheme / Universal Links、entitlements、Keychain、WebView、本地认证、存储 / 备份、扩展与 SDK 逐项有结论或 `不适用`。
- [ ] 动态验证只在自有测试设备与测试账号进行，并记录了操作与结果。
- [ ] 每条发现区分静态确认与运行时假设，并给出具体修复。
- [ ] 报告无真实密钥、token 或用户数据；硬编码凭据已通知轮换。

## 可执行检查（离线脚本）

[`scripts/check_ios_plist.py`](scripts/check_ios_plist.py) 是本 skill 自带的只读、离线检查脚本：解析本地 Info.plist / `.entitlements`（XML、二进制 plist 或 JSON 导出），不打开 IPA、不连接设备、不修改输入。

```bash
python skills/mobile-ios-review/scripts/check_ios_plist.py --plist Info.plist --plist App.entitlements
python skills/mobile-ios-review/scripts/check_ios_plist.py --plist ./decoded --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或不是 Info.plist / entitlements 结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合构建配置与 ATS 实际例外人工确认；单元测试 `tests/test_check_ios_plist.py` 在仓库夹具上离线实跑通过，**未在真实 IPA / 设备实跑**。

## References

- [`references/ios-review-checklist.md`](references/ios-review-checklist.md) — plist / entitlements、深链、WKWebView、Keychain、本地认证、扩展与 SDK 的逐项检查表。

外部参考（概念映射，以官方最新版本为准）：

- Apple security overview — <https://support.apple.com/guide/security/welcome/web>
- Apple App Transport Security — <https://developer.apple.com/documentation/security/preventing_insecure_network_connections>
- Keychain services — <https://developer.apple.com/documentation/security/keychain_services>
- OWASP Mobile Application Security — <https://mas.owasp.org/>

## 维护信息

- 可执行层：`scripts/check_ios_plist.py` 自研离线只读脚本；单元测试 `tests/test_check_ios_plist.py` 在仓库夹具上实跑通过，**未在真实 IPA / 设备实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；Apple 文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
