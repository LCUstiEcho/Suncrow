# 无线安全评审检查表（Wi-Fi / BLE）

用法：先按 `SKILL.md` 完成授权确认与范围界定，再按现场情况挑适用项写进本次矩阵。
ID 形如 `WIFI-*` / `BLE-*` 是本仓库自编的检查项编号，不是任何标准或厂商的编号。
默认只做**被动观察与配置核查**；任何需要发送帧或关联设备的验证，必须在操作员自建测试 AP / 已获批准的隔离测试环境进行。
不包含去认证 / 干扰 / 注入 / 伪造 AP / 离线破解的方法，也不记录客户端 MAC 与个人设备信息。

## 1. Wi-Fi 配置检查表

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| WIFI-1 | 安全模式 | 信标 / 配置导出中的 security 字段（Open / WEP / WPA / WPA2 / WPA3-SAE / Enterprise） | Open、WEP、仅原始 WPA |
| WIFI-2 | 过渡 / 混合模式 | 是否 WPA2/WPA3（SAE transition）；终端兼容需求是否必须 | 长期开启过渡模式；未配合 PMF |
| WIFI-3 | 加密套件 | TKIP / CCMP / GCMP；是否允许 TKIP 回退 | 启用 TKIP 或混合套件 |
| WIFI-4 | PMF（802.11w） | 信标 / 配置中的 MFPC / MFPR：required / optional / disabled | WPA2 / WPA3 网络上 PMF 为 disabled 或仅 optional |
| WIFI-5 | WPS | 是否启用（PBC / PIN）；是否仅为历史遗留 | 生产网络仍启用 WPS（尤其 PIN） |
| WIFI-6 | 隐藏 SSID | 是否隐藏；是否被当成访问控制 | 以「隐藏 SSID」替代认证；对安全评估的误判 |
| WIFI-7 | 管理面 | AP / 控制器管理界面是否只在管理网可达；是否有默认口令（只看配置，不尝试登录爆破）；是否启用 HTTPS | 管理界面暴露在业务 / 访客网段；默认口令未改 |
| WIFI-8 | 固件与生命周期 | 固件版本、更新策略、支持期、EoL 设备 | 长期未更新；已过支持期 |
| WIFI-9 | 访客网络隔离 | 访客 SSID 与内网是否隔离；客户端隔离（client isolation） | 访客与内网同网段；客户端可互访 |
| WIFI-10 | 多 SSID / VLAN 映射 | 每个 SSID 对应的 VLAN / 角色；是否存在测试 / 遗留 SSID | 测试 SSID 上生产网；遗留 SSID 弱配置 |
| WIFI-11 | 企业 802.1X / EAP | EAP 方法（EAP-TLS / PEAP / EAP-TTLS）、客户端是否校验服务端证书、匿名标识、动态 VLAN / 角色映射 | 客户端信任任意证书 / 不校验服务端；PEAP 未校验证书；共享凭据 |
| WIFI-12 | RADIUS | 共享密钥管理与轮换、服务端证书、审计 / 计费日志、故障时的回落策略 | 共享密钥长期不换；无日志；故障时回落到开放 / PSK |
| WIFI-13 | 认证凭据管理 | PSK 强度与轮换（只在自建测试 AP 上验证强度，不破解生产握手）；离职 / 第三方撤销 | 多年未换 PSK；离职人员仍能接入 |
| WIFI-14 | 恶意 AP 检测与监控 | 是否部署 WIDS / WIPS 或人工巡检；发现同 SSID 同名 BSSID 的处理流程 | 无监测；无告警流程 |
| WIFI-15 | 物理接触面 | AP 是否可被随意接触（复位孔 / 控制台口 / PoE 口） | AP 在公共区域可被复位或接入 |
| WIFI-16 | 频段与容量 | 6 GHz / WPA3 支持；DFS 等 | 仅为提示项，不作为安全问题 |

## 2. BLE 检查表

| ID | 检查项 | 要看什么 / 证据 | 风险信号 |
|:---|:---|:---|:---|
| BLE-1 | 配对方式 | 是否 LE Secure Connections；是否允许 Legacy Pairing；MITM 保护（Passkey / Numeric Comparison vs Just Works） | 仅 Just Works 且承载敏感操作；允许 Legacy Pairing |
| BLE-2 | 静态 / 默认口令 | 是否存在固定 PIN / 默认 passkey / 可预测配对码 | 默认 000000 / 123456 等固定口令 |
| BLE-3 | Bonding 与存储 | 绑定信息存放与清除方式；恢复出厂是否清除绑定；重配流程 | 旧设备绑定不可撤销；重配后仍信任旧密钥 |
| BLE-4 | GATT 服务与权限 | 哪些 characteristic 可读 / 写；是否要求认证 / 加密（Security Mode） | 未认证即可读写敏感 characteristic；可写配置关掉安全功能 |
| BLE-5 | 可发现性与地址隐私 | 广播窗口；是否使用可解析私有地址（RPA）；是否广播敏感信息 | 常开可发现；广播设备序列号 / 位置等敏感数据 |
| BLE-6 | 固件更新通道 | 更新是否经签名校验；是否有回滚保护 | 未签名 OTA / DFU；可降级 |
| BLE-7 | 连接与资源 | 连接数 / 广播频率 / 超时；是否异常断开或异常负载会失联 | 无重连退避；资源耗尽即不可用（只评审设计，不做 DoS 测试） |
| BLE-8 | 设备管理界面 | 配套 App / 网关的权限、配对码显示、遥测 | App 内明文存储绑定密钥；遥测上传敏感数据 |

## 3. 无害验证矩阵（示例）

| 用例 ID | 观察点 | 无害做法 | 期望的安全行为 | 可观察信号 / 误报陷阱 |
|:---|:---|:---|:---|:---|
| WIFI-CT1 | 安全模式 | 只读扫描记录信标字段（`iw dev <if> scan` 等，以本地工具为准） | 只广播强模式（WPA3 或 WPA2-CCMP；无 WEP / TKIP） | 信标显示 WEP / TKIP / Open；注意区分同一 SSID 的不同 BSSID 与不同频段 |
| WIFI-CT2 | PMF 状态 | 只读查看信标 / 配置中的 MFPC / MFPR 或控制器配置导出 | WPA2 / WPA3 下 PMF required | 同 SSID 某 BSSID 未启用；配置与信标不一致 |
| WIFI-CT3 | WPS | 只读查看配置或工具列出的 WPS 标志（不尝试 PIN 配对） | 生产网络 WPS 关闭 | 工具显示 WPS 1.0 启用；PBC 仍可触发 |
| WIFI-CT4 | 访客隔离 | 在授权下用两台测试客户端（自有设备）检查能否互访 | 访客客户端之间不可互访，且不能访问内网 | 客户端间可访问；注意区分「同一 VLAN 的例外」与真实缺口 |
| WIFI-CT5 | 企业证书校验 | 查看客户端配置 / 受管设备策略（不搭伪造 AP） | 客户端校验服务端证书链与主机名 | 配置为「信任任意证书」；PEAP 未指定 CA |
| BLE-CT1 | 广播内容 | 只读观察广播包（系统工具或被动嗅探） | 不泄露序列号 / 位置 / 配对信息 | 广播中出现序列号、位置或固定配对码 |
| BLE-CT2 | GATT 权限 | 用授权设备以未配对 / 已配对两种状态读取公开 characteristic 的元数据 | 敏感 characteristic 要求认证与加密 | 未配对即可读敏感值或写配置（只读验证，不改数据） |
| BLE-CT3 | 配对方式 | 查阅设备文档 / 配套 App 设置；必要时在自有测试设备上观察配对提示 | LE Secure Connections + MITM 保护 | 仅 Just Works；文档写明支持 Legacy |

## 4. 证据记录模板

```markdown
| 采样时间 (UTC) | 地点区域 | SSID | BSSID（脱敏） | 频段/信道 | 安全模式 | 套件 | PMF | WPS | 来源 / 工具 | 结论 |
|:---|:---|:---|:---|:---|:---|:---|:---|:---|:---|:---|
| 2026-12-23 09:10 | 办公 3F | corp-wifi | AA:BB:**:**:11:22 | 5G / 36 | WPA2-Enterprise | CCMP | optional | off | 只读扫描 + 控制器导出 | 已确认（证据: [E1]） |
```

注明：工具与适配器版本、采集时间、地点、授权范围；未在授权清单内的 SSID 不写入分析表。

## 5. 修复优先级与复核

1. **立即**：关闭 Open / WEP / 仅原始 WPA / TKIP；生产网络关闭 WPS；管理面从业务 / 访客网段移走；访客网络启用客户端隔离。
2. **短期**：WPA2 网络启用 PMF required；WPA3 过渡模式制定收敛计划；企业侧强制客户端校验服务端证书与动态 VLAN；
   固件升级到受支持版本；PSK 轮换。
3. **中期**：部署 WIDS / WIPS 或定期巡检；建立恶意 AP 发现与响应流程；BLE 启用 LE Secure Connections 与签名 OTA；淘汰 Legacy Pairing。
4. **复核**：同一地点、同一工具、同一时间窗重采；对比安全模式 / PMF / WPS 字段是否已变化；记录复核日期与结果。

## 6. 常见误判

- 把「隐藏 SSID」当作访问控制 —— 它只是降低可见性。
- 把「广播里是 WPA3」当作已启用 PMF —— 过渡模式与配置可能不一致，要看实际字段。
- 同一 SSID 多个 BSSID：只看一个就当全部一致（不同 AP / 固件可能配置不同）。
- 扫描位置 / 适配器差异导致漏采某 SSID，被写成「不存在」。
- 把访客客户端能互访直接定为高危 —— 需确认是否在授权范围、是否承载敏感业务、是否有隔离例外。
- BLE 的 Just Works 本身不等于漏洞 —— 要看它保护的是否为敏感操作 / 数据。

## 7. 离线姿态检查输入（可选）

`scripts/check_wireless_posture.py` 接受本地 JSON / JSONL / CSV 导出物；它只做字段级启发式候选，不把缺失字段当作安全，也不替代配置导出、设备文档或人工确认。JSON 可以是单条记录、记录列表，或同时含 `aps` / `ble_devices` / `records` 的包装对象。

| 范围 | 常用字段 | 取值 / 含义 |
|:---|:---|:---|
| Wi-Fi | `ssid`、`bssid`、`security`、`cipher`、`wps`、`pmf`、`hidden` | 见 `WIFI-*`；Open / WEP / WPA / WPA2 / WPA3-SAE / Enterprise，PMF 用 required / optional / disabled；WPA 族记录的核心字段缺失时输出 `WIFI-INCOMPLETE-POSTURE` |
| BLE 标识 | `type`、`device`（或 `device_id` / `name`） | `type` 为 `ble`（或存在 BLE 专用字段）时按 BLE 记录分析 |
| BLE 配对 | `pairing`、`legacy_pairing`、`default_pin` / `static_pin` | `pairing` 可写 `LE Secure Connections`、`Numeric Comparison`、`Just Works`、`Legacy Pairing`；固定 PIN 只用于判断配置姿态，不在报告中复述真实凭据 |
| BLE GATT | `gatt_requires_auth`、`gatt_writable` | 布尔值或 writable characteristic 名称列表；未认证且可写时输出 `BLE-GATT-WRITE-UNAUTH` |
| BLE 隐私 | `address_privacy`、`advertises_sensitive` | 是否使用 RPA / 私有地址；广播是否含序列号、位置等敏感数据 |
| BLE 更新 | `update_signed`、`rollback_protected` | OTA / DFU 是否签名校验、是否防回滚；未提供时保持未知，不自动判定通过 |

示例：

```json
{
  "ble_devices": [
    {
      "type": "ble",
      "device": "sensor-01",
      "pairing": "LE Secure Connections Numeric Comparison",
      "gatt_requires_auth": true,
      "gatt_writable": false,
      "address_privacy": true,
      "advertises_sensitive": false,
      "update_signed": true,
      "rollback_protected": true
    }
  ]
}
```

`Just Works` 会输出待确认候选；是否构成风险取决于该连接保护的数据 / 操作。脚本不建立连接、不读取 GATT、不触发配对或 OTA。

Wi-Fi 记录若缺少 `security`（或为 `unknown` / `n/a` / `?` / `-` / `null` / 空值），或 WPA / WPA2 / WPA3 网络缺少 `cipher`、`wps`（WPA2 / WPA3 还包括 `pmf`）中的任一项，脚本会输出 `info` 级 `WIFI-INCOMPLETE-POSTURE` 并列出缺失字段；显式写出的值（如 `wps: none`、`pmf: disabled`）视为已知，不报缺失。`security` 缺失时仍会保守地给出 `WIFI-OPEN` 高危候选，同时以完整性提示标明证据不完整。`WEP/WPA` 这类混合模式仍会输出 `WIFI-WEP`（高危）以及相应的 WPA 规则。

BLE 记录若缺少 `pairing`、`gatt_auth`、`address_privacy`、`update_signed`、`rollback_protected` 中的任一项，或该项为 `unknown` / `n/a` / `?` / `-` / `null` / 空值，脚本会输出 `info` 级 `BLE-INCOMPLETE-POSTURE` 并列出缺失字段。这是为了在导出物不完整时保留「未知」结论，避免零候选被误读为「安全」；需要把字段完整性也纳入门禁时使用 `--fail-on info`。缺失字段应补采 / 补查，而不是写成通过。
