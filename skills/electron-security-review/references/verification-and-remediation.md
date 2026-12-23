# Electron 安全：导出、证据、修复与回归（verification and remediation）

本文件给出离线姿态导出的最小字段、证据分级、优先级口径、根因修复模式与回归 / 报告模板。脚本只解析
本地导出；不启动应用、不执行 preload / renderer 代码、不调用 IPC、不触发更新、不修改文件。

## 1. 只读材料与最小化

- **源码**：`main` 进程创建窗口的代码、preload 脚本、IPC handler 注册、协议注册、更新初始化。
- **配置**：`package.json`（Electron 版本、electron-builder / forge 配置）、fuses 配置、CI 打包步骤。
- **产物**：安装包 / 解包目录的 fuses 状态、ASAR 清单、签名信息、更新配置（只读）。
- **脱敏**：不写签名私钥、更新令牌、内部主机名与真实用户数据；必要时用稳定别名替换。
- **证据记录**：`来源 + 应用 / 窗口 + 字段 + 值或摘要 + UTC 时间`。

## 2. 离线 JSON 的最小字段

脚本接受单个对象、对象列表、`{"apps": [...]}` / `{"instances": [...]}` / `{"clients": [...]}`，或每行
一个对象的 JSONL。字段名大小写不敏感，支持蛇形 / 连字符写法；`windows` 为窗口列表，缺省时把记录
本身当作单窗口。最小示例见 `scripts/check_electron_posture.py` 的 docstring。

取值约定：

- 布尔字段接受 `true` / `false`、`yes` / `no`、`on` / `off`、`enabled` / `disabled` 等。
- `new_window_handler` / `permission_handler`：`deny` / `handler` / `validated` / `restricted` / `prompt` /
  `allowlist` 或 `true` 视为已处理；`allow` / `granted` / `auto-approve` / `false` 或缺失视为未处理。
- `csp`：缺失 → `ELEC-INCOMPLETE-POSTURE`；显式空字符串 → `ELEC-CSP-MISSING`。
- `navigation_allowlist` 缺失或 `false` → `ELEC-NAVIGATION-UNRESTRICTED`（Electron 默认不限制导航）。
- `updates.enabled: false` 时跳过更新相关规则；启用时检查 `signed` / `signature_verified` / `https`。
- `protocols` 每项 `validates_input` 不为 `true` 或 `allowlist: false` → `ELEC-PROTOCOL-UNVALIDATED`。
- 缺失核心字段（窗口的 `node_integration` / `context_isolation` / `sandbox` / `web_security` / `csp`，
  以及 `ipc.sender_validated` / `ipc.arguments_validated` / `ipc.channel_allowlist`）会输出
  `ELEC-INCOMPLETE-POSTURE`（info），不把缺失字段当作通过。

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认 | 源码 / 配置 / 产物明确显示 | `webPreferences: { webSecurity: false }`（文件:行） |
| 导出推断 | 由导出结构或汇总推断 | `updates.signature_verified: false` 结合更新已启用 |
| 假设（待验证） | 需要人工 / 动态确认 | preload 是否被所有窗口共用、远程内容是否可被用户控制 |
| UNVERIFIED | 字段缺失或无法核对 | 导出没有 `sandbox` 字段 |

不编造 Electron 版本、fuses 状态、CSP 指令、更新配置或签名信息；引用 Electron 默认行为时注明官方文档
版本与日期。

## 4. 优先级矩阵

| 优先级 | 典型条件 | 例子（规则 id） |
|:---|:---|:---|
| P0 / high | 渲染层可直达 Node、隔离关闭、更新未验签 | `ELEC-NODE-INTEGRATION`、`ELEC-CONTEXT-ISOLATION`、`ELEC-WEB-SECURITY-DISABLED`、`ELEC-PRELOAD-IPC-EXPOSURE`、`ELEC-PRELOAD-GENERIC-BRIDGE`、`ELEC-UPDATE-UNVERIFIED`、`ELEC-ELECTRON-UNSUPPORTED` |
| P1 / medium | 边界控制缺失、桥接面过宽 | `ELEC-SANDBOX-DISABLED`、`ELEC-CSP-MISSING`、`ELEC-CSP-UNSAFE`、`ELEC-NAVIGATION-UNRESTRICTED`、`ELEC-PERMISSION-HANDLER-MISSING`、`ELEC-IPC-SENDER-UNVALIDATED`、`ELEC-IPC-ARGS-UNVALIDATED`、`ELEC-FUSE-NODE-CAPABLE` |
| P2 / low | 完整性 / 隔离加固项 | `ELEC-ASAR-INTEGRITY-OFF`、`ELEC-LOAD-OUTSIDE-ASAR`、`ELEC-SESSION-NOT-ISOLATED` |
| info | 字段缺失、需补证 | `ELEC-INCOMPLETE-POSTURE` |

## 5. 根因修复模式

- **渲染层隔离**：统一窗口工厂设置 `contextIsolation: true`、`sandbox: true`、`nodeIntegration: false`、
  `webSecurity: true`；对例外窗口登记理由、到期时间与补偿控制。
- **preload 桥接**：删除 `contextBridge.exposeInMainWorld('api', { invoke: (ch, ...a) => ipcRenderer.invoke(ch, ...a) })`
  一类泛化桥接，改为每个业务动作一个窄方法并做参数校验。
- **IPC**：在 handler 内校验 `event.senderFrame` 与预期窗口 / origin，校验参数结构，敏感操作在主进程
  再做授权；频道常量集中定义。
- **导航 / 权限 / 外链**：`setWindowOpenHandler` 默认 `deny`，`will-navigate` 按允许列表拦截，
  `setPermissionRequestHandler` 默认拒绝；外链经协议 / 主机允许列表校验后 `shell.openExternal`。
- **CSP**：通过响应头或页面 meta 设置严格 CSP，去掉 `unsafe-eval` / `unsafe-inline` / 通配 / 远程源；
  用 nonce / hash 替代内联脚本。
- **远程内容**：优先本地打包资源；必须远程加载时放入无 Node / 无宽 IPC 的独立窗口或独立会话。
- **协议**：固定根目录、路径规范化后校验前缀、拒绝 `..` 与绝对路径、只返回白名单文件。
- **fuses / ASAR / 更新**：最终产物复核 fuses；开启 ASAR 完整性；更新验证签名与哈希、HTTPS、防降级。
- **版本**：升级到官方支持窗口内的 Electron 版本，并规划后续升级节奏。

## 6. 回归与复核

- 修复后重新导出姿态 JSON 并重跑脚本；重点确认由 high 降级为未命中的规则与仍未确认的字段。
- 动态复核（由授权团队在隔离环境执行）：窗口隔离、导航拦截、权限拒绝、外链校验、协议路径边界；
  不在本 skill 的静态脚本范围内。
- 对无法修复的例外记录补偿控制、负责人、到期时间与复审计划。

## 7. 报告模板

```text
## Electron 安全姿态评审（<应用> <版本> / <环境>）
- 范围与证据来源：
- 窗口 / IPC / 协议 / 更新清单：
- 姿态矩阵（窗口 × 控制项 × 状态 × 证据）：
- 高风险候选（规则 id / 字段 / 影响 / 证据）：
- 中低风险与加固项：
- 未确认项（UNVERIFIED）：
- 修复计划（根因 / 负责人 / 回归方式 / 复核时间）：
- 脱敏说明：
```
