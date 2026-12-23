---
name: client-storage-review
description: >
  Cross-platform method for auditing how client applications persist data at rest: databases, plists and
  preferences, keychains and keystores, local and session storage, IndexedDB, cookies, caches, logs,
  backups, sync folders, config files, desktop credential stores and browser-extension storage. Classifies
  each store by sensitivity and protection and verifies with the reviewer's own test-account data only.
  Use when asked where an app stores secrets or personal data on a device, or whether that storage is
  protected, backed up or synced. Not for platform IPC and manifest review (use mobile-android-review or
  mobile-ios-review).
---

# 客户端本地存储评审

回答「一个应用在终端上把数据存在哪里、保护得怎么样、会不会随备份 / 同步 / 日志 / 截屏跑出去」。
覆盖移动端、桌面端与浏览器扩展的本地持久化。产出：存储清单（数据 → 位置 → 敏感度 → 保护 → 生命周期）、发现与修复建议。
本 skill 与 Suncrow 无关；只检查自有测试账号与自有设备上的数据，不读取真实用户数据，不逆向第三方闭源应用的法律边界之外的组件。

## 与相邻 skill 的分工

- `mobile-android-review` / `mobile-ios-review`：平台特有的清单、组件、IPC、Keychain / Keystore 配置与 WebView；本 skill 提供跨平台统一的「存储清单与保护评估」方法，可与它们配套使用。
- `web-authz-review`：Web 应用的服务端授权；本 skill 只看浏览器端本地存储（localStorage / IndexedDB / Cookie）里的数据与暴露面。
- `crypto-secrets-review`：组织侧密钥与凭据的管理体系；本 skill 只看终端上的密钥 / 令牌如何被存放与保护。
- `cloud-storage-review`：云端存储桶与共享；本 skill 关注设备本地与同步客户端。

## 授权与安全边界

- **需要**：被测应用名称与版本、平台（Android / iOS / Windows / macOS / Linux / 浏览器扩展）、测试账号与测试设备（自有或明确授权）、允许的检查方式、时间窗与联系人。
- 只检查**你自己的测试账号**在自有测试设备上产生的数据；不读取他人设备、真实用户备份、共享办公电脑上的同事数据。
- 检查以只读为主：导出存储位置清单、查看应用私有目录；不修改业务数据、不把真实密钥 / 个人数据复制进报告。
- 需要抓包 / 运行时检查时遵守「授权与最小影响」：只对测试账号流量、必要时用无害 canary 数据。

## Workflow

1. **范围与测试数据准备**
   - 记录应用与版本、平台与系统版本、测试设备、测试账号、已同意的检查范围。
   - 用测试账号在应用里制造可识别的无害数据（如 `CANARY-<随机串>` 作为昵称 / 备注），便于定位它落到了哪些存储。

2. **建立存储清单**（模板与逐类检查项见 [`references/client-storage-checklist.md`](references/client-storage-checklist.md)）
   - 移动端：SharedPreferences / NSUserDefaults、SQLite / Room / Core Data、内部与外部文件、缓存、Keychain / Keystore、WebView / WKWebView 数据目录。
   - 桌面端：配置目录（`%APPDATA%`、`~/.config`、`~/Library/Application Support`）、本地数据库、日志、缓存、凭据管理器（Windows Credential Manager / DPAPI、macOS Keychain、libsecret、keyring）。
   - 浏览器与扩展：localStorage / sessionStorage / IndexedDB、Cookies（含 HttpOnly / Secure / SameSite）、Cache Storage / Service Worker、扩展 `storage.local` / `storage.sync`、IndexedDB、扩展权限与 content script 可触达范围。
   - 每类写：存的是什么数据（类型与敏感度）、路径 / 键、保护方式、保留与清理、是否参与备份 / 同步、谁能读。

3. **敏感度与保护评估**
   - 数据：会话令牌、刷新令牌、API key、口令 / PIN、个人数据（PII）、业务机密、缓存内容。
   - 保护：是否由 OS 密钥库 / Keychain / DPAPI 保护、是否加密、加密密钥在哪、文件权限、访问是否绑定设备 / 锁屏状态、容器是否共享给扩展或其它应用。
   - 备份与同步：系统备份、iCloud / Google 备份、云同步目录、漫游配置、浏览器账号同步是否会带走敏感数据；是否排除。
   - 生命周期：登出 / 切换账号 / 卸载后是否清除；过期与清理策略；是否留下旧账号数据。

4. **泄漏面检查**
   - 日志与崩溃转储：应用日志、系统日志、崩溃报告是否含 token / PII（只看测试账号数据）。
   - 剪贴板、截图 / 最近任务快照、通知、自动填充、辅助功能缓存。
   - 共享容器：App Group / 共享存储 / 扩展 / 多账户之间是否互相可读。
   - 桌面：「记住我」的令牌写在哪、是否被其它本地用户可读（文件权限与 ACL）。
   - 扩展：host permissions 与 content script 能读的页面数据；`storage.sync` 是否把敏感数据同步到浏览器账号。

5. **验证与判定**
   - 用测试数据 canary 在每个可疑存储位置搜索，确认数据「确实在那里」；对保护结论引用配置 / API 使用方式（如 `kSecAttrAccessible`、Keystore 别名、DPAPI 调用）而不是猜测。
   - 区分 `已确认（证据: …）`（看见数据 / 配置依据）与 `假设（待验证）`（如「其它应用在同设备可能读取」需权限与系统条件）；无法检查写 `UNVERIFIED`。
   - 定级依据：数据类型 × 保护强度 × 可达前置条件（需设备解锁、需本地其它应用、需备份访问、需物理接触）。

6. **修复建议**
   - 令牌 / 密钥放 OS 密钥库并限制访问组；敏感数据不落明文文件或不必要的日志；备份排除敏感文件；登出 / 切换账号彻底清理；扩展最小权限、避免 `storage.sync` 存敏感数据；桌面文件权限限定当前用户。

## Evidence and Uncertainty

- 证据引用：存储路径 / 键名（可脱敏）、canary 命中截图或导出片段、系统 API / 配置依据、应用版本、设备与时间。
- 严格区分 `已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`。
- 「数据存在于本地」不等于「可被攻击者利用」：要把访问前提写清（锁屏状态、设备是否越狱 / root、是否有本地权限）。
- 不编造文件路径、键名、加密方式或系统版本行为。

## Verification

- [ ] 应用版本、平台、测试设备、测试账号与授权范围已记录；未接触真实用户数据。
- [ ] 存储清单覆盖应用偏好、数据库、文件、缓存、密钥库、Web 存储与扩展存储（适用时），每类有敏感度与保护结论。
- [ ] canary 在每个列出的存储位置的命中情况已记录；未找到的写 `UNVERIFIED` 并说明检索方式。
- [ ] 备份 / 同步 / 日志 / 截屏 / 剪贴板 / 共享容器等泄漏面已检查或标 `不适用`。
- [ ] 每条发现写明可达前提，并给出路径、键名或 API 级修复建议。
- [ ] 报告不含真实令牌、密钥或他人个人数据。

## 可执行检查（离线脚本）

[`scripts/check_client_storage.py`](scripts/check_client_storage.py) 是本 skill 自带的只读、离线检查脚本：逐行扫描本地源码 / 配置中的不安全存储 API、日志输出、Keychain 属性和 WebView 调试开关，不运行 App、不连接设备。

```bash
python skills/client-storage-review/scripts/check_client_storage.py --path ./src
python skills/client-storage-review/scripts/check_client_storage.py --path App.kt --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- `SharedPreferences` / `getString(...)` 的读取不会再被当成明文写入；只有 `putString(...)`、Web Storage、`AsyncStorage`、`UserDefaults.standard.set` 等写路径才会进入 `STORAGE-PLAINTEXT-TOKEN` 候选。
- 输出只是**启发式候选**，必须结合平台存储保护与业务语义人工确认；单元测试 `tests/test_check_client_storage.py` 在仓库夹具上离线实跑通过，**未在真实 App / 设备实跑**。

## References

- [`references/client-storage-checklist.md`](references/client-storage-checklist.md) — 各平台存储位置、保护属性、备份 / 同步 / 泄漏面检查表与存储清单模板。

外部参考（概念映射，以官方最新版本为准）：

- Android Keystore — <https://developer.android.com/privacy-and-security/keystore>
- Apple Keychain services — <https://developer.apple.com/documentation/security/keychain_services>
- MDN Web Storage API — <https://developer.mozilla.org/docs/Web/API/Web_Storage_API>
- MDN IndexedDB — <https://developer.mozilla.org/docs/Web/API/IndexedDB_API>
- Chrome extension storage — <https://developer.chrome.com/docs/extensions/reference/api/storage>

## 维护信息

- 可执行层：`scripts/check_client_storage.py` 自研离线只读脚本；单元测试 `tests/test_check_client_storage.py` 在仓库夹具上实跑通过，**未在真实 App / 设备实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；平台文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
