---
name: mobile-android-review
description: >
  Authorised security review of Android applications across static and dynamic phases: manifest and
  exported components, deep links and intent handling, content providers and broadcast receivers, WebView
  and network security configuration, storage locations, permissions, third-party SDKs, signing and
  tamper controls. Static inspection first (APK or AAB with tools already available, such as rea); dynamic
  checks only on an owned test device with a canary account. Not for native library reversing (use rea or
  ghidra) and not for cross-platform data-at-rest methodology (use client-storage-review).
---

# Android 应用授权评审

对自有或已获授权的 Android 应用做「组件暴露 → 数据存放 → WebView / 深链 → 网络配置 → 加固措施」的评审。
产出：组件与攻击面清单、配置 / 代码层证据、按已证明影响定级的发现与修复建议。本 skill 与 Suncrow 无关；不提供恶意 APK、注入脚本或绕过工具。

## 与相邻 skill 的分工

- `rea` / `ghidra`：原生库（`.so`）与二进制逆向；本 skill 审清单、组件、配置、Java / Kotlin 层与存储，需要逆向时交给它们并引用结论。
- `client-storage-review`：跨平台的存储与备份深入方法论；本 skill 只列 Android 侧的存储位置，深入检查时配合使用。
- `web-authz-review` / `api-security`：后端接口与 Web 侧的授权测试；本 skill 只看客户端如何调用与校验。
- `mobile-ios-review`：iOS 平台对应评审。

## 授权与安全边界

- **需要**：应用包（APK / AAB）、版本与包名、来源（官方商店 / 企业分发 / 自有构建）、测试设备与测试账号、允许的测试类型（仅静态 / 允许动态）、时间窗与联系人。
- 静态优先：反编译 / 解包使用环境已有工具；**不把来源不明的 APK 安装到主力机或办公设备**，动态测试只在专用的自有测试设备与测试账号上做。
- 动态测试只做授权范围内的最小验证（例如用 `adb` 触发导出组件并传无害 canary、观察日志），不做越权访问真实用户数据、不注入生产后端。
- 报告不包含真实密钥、用户 token、个人数据；发现硬编码凭据时只记位置与打码片段，并通知相关方轮换。

## Workflow

1. **范围与样本**
   - 记录包名、版本号 / versionCode、签名证书指纹（SHA-256）、分发渠道、目标 SDK 与最低 SDK、构建类型（debug / release）。
   - 确认测试设备（Android 版本、是否 root、是否企业设备）与测试账号；记录授权与时间窗。

2. **清单与组件暴露**（检查项见 [`references/android-review-checklist.md`](references/android-review-checklist.md)）
   - `AndroidManifest.xml`：`exported` 组件（Activity / Service / Receiver / Provider）、intent-filter、深链（scheme / host / path）、权限声明与自定义权限保护级别、`allowBackup`、`usesCleartextTraffic`、`networkSecurityConfig`、`debuggable`。
   - 导出组件是否有调用方校验（权限、签名、包名）；Content Provider 是否可被任意应用查询 / 注入（`grantUriPermissions`、`exported`）；PendingIntent 可变性。
   - 深链 / App Links：参数是否被当作动作或 URL 打开；是否校验 `AutoVerify` 与域名归属；是否可被任意浏览器或应用唤起敏感页面。

3. **代码与第三方组件**
   - WebView：`setJavaScriptEnabled`、`addJavascriptInterface`、文件访问（`setAllowFileAccess`、`setAllowFileAccessFromFileURLs` 等）、`shouldOverrideUrlLoading` 是否限制 scheme / host、证书错误处理。
   - 网络：明文 HTTP 例外（`network_security_config` 中的 `cleartextTrafficPermitted`）、自定义信任锚、证书固定（若启用，是否可被绕过或有备份固定）。
   - 敏感逻辑：仅客户端校验的授权 / 付费 / 功能开关；日志（`Log.d` / 第三方 SDK）是否输出 token 或个人信息；硬编码密钥 / 端点（只记占位与位置）。
   - 第三方 SDK 清单与版本、隐私相关行为；签名 / 完整性校验与 root 检测属于纵深防御，不是主要边界。

4. **存储与备份**
   - 位置：`SharedPreferences`、SQLite、内部 / 外部文件、缓存、`Keystore` 的使用、WebView 数据目录。
   - 是否用 Keystore 保护密钥、是否把敏感数据写入外部存储或日志、`allowBackup` 与备份规则是否排除敏感文件。
   - 需要深入时按 `client-storage-review` 的清单逐类记录：数据、位置、敏感度、保护方式、备份 / 同步、谁能读。

5. **动态验证（仅授权后）**
   - 在自有测试设备上安装同一构建，用测试账号登录；用 `adb` 触发导出组件 / 深链并传入无害 canary，记录结果与时间。
   - 观察 logcat 是否泄露 token / 个人信息（只看测试账号数据）；检查测试账号的本地存储与备份配置。
   - 不测试生产后端越权、不做中间人劫持用户流量、不安装 root / 注入框架到他人设备。

6. **判定与建议**
   - 每条发现写：位置（组件 / 文件 / 依赖）、状态、前提、可证明影响、证据、修复。
   - 建议：导出组件加权限或改 `exported=false`、校验调用方与深链参数、最小化 WebView 能力、禁用明文与自定义信任锚、敏感数据进 Keystore、关闭备份或加排除规则、移除日志、升级 / 替换问题 SDK。

## Evidence and Uncertainty

- 证据引用：manifest 片段、反编译代码 `file:line`、资源 / 配置文件、`adb` 输出、logcat 摘要、测试设备与时间。
- 区分 `已确认（证据: …）`（静态配置或动态观察）与 `假设（待验证）`（需要特定受害者环境 / 后端配合）；无法验证写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不把「组件导出」直接等同于「可被利用」：要说明有没有调用方校验、实际可触发的动作与影响。
- 不编造包名版本、签名指纹、SDK 名称或日志内容。

## Verification

- [ ] 样本来源、版本、签名指纹、测试设备与授权范围已记录。
- [ ] 导出组件、深链、Provider、PendingIntent、WebView、网络配置、存储 / 备份逐项有结论或 `不适用`。
- [ ] 动态验证仅在自有测试设备与测试账号进行，并记录了触发方式与结果。
- [ ] 每条发现区分静态确认与运行时假设，并给出具体修复。
- [ ] 报告不含真实密钥、token 或用户数据；硬编码凭据已通知轮换。

## 可执行检查（离线脚本）

[`scripts/check_android_manifest.py`](scripts/check_android_manifest.py) 是本 skill 自带的只读、离线检查脚本：解析已解码的 `AndroidManifest.xml` 文本（二进制 AXML 需先解码），不运行 adb、不安装 APK、不修改输入。

```bash
python skills/mobile-android-review/scripts/check_android_manifest.py --manifest AndroidManifest.xml
python skills/mobile-android-review/scripts/check_android_manifest.py --manifest ./decoded --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、XML 解析失败或根元素不是 `<manifest>`。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合 `targetSdk`、运行时权限与业务语义人工确认；单元测试 `tests/test_check_android_manifest.py` 在仓库夹具上离线实跑通过，**未在真实 APK / 设备实跑**。

## References

- [`references/android-review-checklist.md`](references/android-review-checklist.md) — 清单与组件、WebView、网络、存储、SDK 与动态验证的逐项检查表。

外部参考（概念映射，以官方最新版本为准）：

- Android app security best practices — <https://developer.android.com/privacy-and-security/security-best-practices>
- Android network security configuration — <https://developer.android.com/privacy-and-security/security-config>
- OWASP Mobile Application Security — <https://mas.owasp.org/>
- Android Keystore — <https://developer.android.com/privacy-and-security/keystore>

## 维护信息

- 可执行层：`scripts/check_android_manifest.py` 自研离线只读脚本；单元测试 `tests/test_check_android_manifest.py` 在仓库夹具上实跑通过，**未在真实 APK / 设备实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；Android 官方文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
