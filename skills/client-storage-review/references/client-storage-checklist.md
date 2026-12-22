# 客户端本地存储检查表

用法：按 `SKILL.md` 第 2–4 步逐项填写。ID `CLI-ST-*` 为本仓库自编编号；位置与 API 名以各平台官方文档为准。
结论写：`已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` / `不适用`。只检查自有测试账号与测试设备上的数据。

## 1. 存储清单模板

```markdown
| 平台 | 存储位置 / 键 | 存的数据 | 敏感度 | 保护方式 | 备份 / 同步 | 登出清理 | 结论 | 证据 |
|:---|:---|:---|:---|:---|:---|:---|:---|:---|
| Android | SharedPreferences `auth` | 刷新令牌 | 高 | 明文 XML | 随系统备份 | 否 | 已确认（证据: [E1]） | 路径 + canary 命中 |
| Web 扩展 | chrome.storage.local `session` | 会话令牌 | 高 | 扩展私有 | 不随 sync | 是 | 已确认（证据: [E2]） | 扩展目录导出 |
```

## 2. 位置清单

| ID | 平台 | 存储位置 | 典型内容 | 保护关注点 |
|:---|:---|:---|:---|:---|
| CLI-ST-1 | Android | SharedPreferences / DataStore | 偏好、令牌、账号信息 | 是否明文；备份规则；多账户 |
| CLI-ST-2 | Android | SQLite / Room | 业务数据、消息、缓存 | SQLCipher；文件权限；WAL 残留 |
| CLI-ST-3 | Android | 内部 / 外部文件与缓存 | 下载、图片、临时文件 | 外部存储可被其它应用读 |
| CLI-ST-4 | Android | Keystore | 加密密钥、签名密钥 | 是否 `setUserAuthenticationRequired`；是否可导出 |
| CLI-ST-5 | Android | WebView 数据目录 | Cookie、localStorage、缓存 | 与系统浏览器隔离程度 |
| CLI-ST-6 | iOS / macOS | NSUserDefaults / 偏好 plist | 偏好、开关、token | 明文；备份 |
| CLI-ST-7 | iOS / macOS | Keychain | 口令、令牌、密钥 | 可访问性类别、access group、`ThisDeviceOnly` |
| CLI-ST-8 | iOS / macOS | 文件 / Core Data / SQLite / 缓存 | 业务数据、消息 | 数据保护等级、备份排除、共享容器 |
| CLI-ST-9 | Windows | 应用配置目录 / 注册表 | 配置、缓存、token | 当前用户 ACL、漫游配置 |
| CLI-ST-10 | Windows | Credential Manager / DPAPI | 保存的凭据 | 是否用 DPAPI 并由当前用户保护 |
| CLI-ST-11 | macOS | Keychain / 配置文件 / 缓存 | 凭据、配置、日志 | Keychain 访问控制、ACL |
| CLI-ST-12 | Linux / 桌面 | `~/.config`、`~/.local`、keyring | 配置、token、缓存 | 文件权限、keyring 使用 |
| CLI-ST-13 | 浏览器 | localStorage / sessionStorage | 令牌、用户偏好 | XSS 可读；无 HttpOnly |
| CLI-ST-14 | 浏览器 | Cookies | 会话 | HttpOnly / Secure / SameSite / 作用域 |
| CLI-ST-15 | 浏览器 | IndexedDB / Cache Storage / Service Worker | 离线数据、缓存响应 | 来源隔离；持久化与清理 |
| CLI-ST-16 | 浏览器扩展 | `storage.local` / `storage.sync` / IndexedDB | 扩展状态、令牌 | `sync` 随浏览器账号上云；content script 可读 |
| CLI-ST-17 | 通用 | 日志 / 崩溃转储 | 调试信息 | 是否含 token / PII |
| CLI-ST-18 | 通用 | 备份 / 同步目录 | 整机或应用备份 | 是否带走敏感数据、是否加密 |

## 3. 保护与泄漏面检查

| ID | 检查项 | 判断依据 |
|:---|:---|:---|
| CLI-ST-19 | 敏感数据是否进 OS 密钥库 | 代码 / 配置引用 Keychain、Keystore、DPAPI、keyring 的路径 |
| CLI-ST-20 | 加密与密钥存放 | 是否加密、密钥是否同样明文存放在同一目录 |
| CLI-ST-21 | 文件权限与多用户 | 桌面文件 ACL 是否仅当前用户可读 |
| CLI-ST-22 | 备份与同步 | 系统备份、云同步、浏览器账号同步是否包含敏感数据；排除规则 |
| CLI-ST-23 | 登出 / 切换账号清理 | 登出后旧令牌与缓存是否清除；是否保留前一个账号数据 |
| CLI-ST-24 | 扩展权限 | host permissions、content script 注入范围、`storage.sync` 使用 |
| CLI-ST-25 | 日志与崩溃 | 测试账号 canary 是否出现在日志 / 崩溃报告 |
| CLI-ST-26 | 剪贴板 / 截图 / 最近任务 / 通知 | 敏感数据是否进入剪贴板、后台快照或通知内容 |
| CLI-ST-27 | 共享容器 | App Group / 共享存储 / 扩展与主应用之间的可读范围 |

## 4. 验证方法

- 在测试账号里写入 canary（昵称、备注、消息占位），然后按上表在各存储位置检索该 canary，记录「命中 / 未命中 / 无法访问」。
- 命中即 `已确认（证据: …）`；未命中不等于不存在，写 `UNVERIFIED` 并说明检索范围。
- 保护结论引用实际 API / 配置（如 Keychain 可访问性常量、Keystore 别名设置、文件 ACL），不要只凭「看起来是加密的」。
