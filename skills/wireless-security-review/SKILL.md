---
name: wireless-security-review
description: >
  Authorized, evidence-first review of wireless security posture for Wi-Fi and BLE environments:
  SSID security modes (Open, WEP, WPA / WPA2-Personal, WPA3-SAE, Enterprise 802.1X), PMF / 802.11w,
  WPS, transition modes, guest isolation, rogue-AP detection policy, and BLE pairing / GATT /
  privacy posture, based on passive surveys and configuration exports. Use when asked to assess
  wireless network security, review access-point configuration, or review BLE device security in
  an authorized engagement. Passive and read-only first; no deauthentication, jamming, rogue AP,
  injection or offline cracking.
---

# 无线安全评审（Wi-Fi / BLE posture review）

对自有或已获书面授权的无线环境做一次**被动优先、证据可回溯**的安全姿态评审：从被动勘测记录、AP / 控制器配置导出、
BLE 设备信息与配对配置出发，核对安全模式、管理面与隔离、客户端认证、BLE 配对 / GATT 暴露，给出带证据的缺口清单与修复优先级。
产出：SSID / BSSID 清单、安全配置矩阵、风险项（含证据与观察方式）、修复优先序与复核方法。
本 skill 与 Suncrow 无关；**不做**解除认证 / 干扰 / 注入 / 伪造 AP / 离线破解等主动动作，也不对邻近的无关网络做系统性采集或留存。

## 与相邻 skill 的分工

- `network-service-review`：有线网络服务暴露与配置评审；本 skill 只看无线接入层（Wi-Fi / BLE）。
- `network-internal-review`：分区与东西向可达性；无线客户端接入之后如何分段（VLAN / ACL / 隔离）仍由它深化。
- `identity-sso-review`：企业 SSO / IdP；本 skill 只核对 802.1X / EAP 与 RADIUS 在无线侧的配置与客户端证书校验姿态。
- `crypto-tls-review`：EAP-TLS 的证书链与 TLS 配置细节；本 skill 只记录「客户端是否校验服务端证书」这类姿态信号。
- `hardware-firmware-review` / `iot-device-review`：设备固件与 IoT / BLE 产品本身；本 skill 从无线接入与配对角度评审。
- `recon-asset-intake`：把勘测得到的 SSID / BSSID / 设备登记为资产。
- `vuln-triage` / `pentest-report`：弱配置可作为 finding 交研判、出报告；本 skill 不写 finding 状态。

## 适用前提（授权与安全边界）

- **书面授权 + 物理与频率范围**：明确地点、SSID / BSSID 范围、时间窗、是否允许进入现场与联系人；了解当地无线电法规。
- **被动优先**：默认只用被动监听或本地只读扫描记录 SSID、BSSID、信道、频段、安全模式、PMF、WPS、RSSI、时间地点。
  不发送解除认证 / 去关联帧，不做干扰（jamming），不做注入 / 重放，不建立伪造 AP（邪恶双胞胎）。
- **不破解口令**：不采集握手 / PMKID 用于离线破解；口令强度只在操作员自建测试 AP 上用授权口令验证。
- **不碰无关网络**：邻近 SSID 若出现在扫描结果里，报告中只保留与本项目授权范围相关的条目，其余不分析、不留存。
- **BLE**：只做被动广播观察与对已授权设备的常规 GATT / 配对姿态核对；不提取密钥、不伪造身份、不做重放 / 降级攻击。
- **证据最小化**：记录表只保留 SSID / BSSID（可脱敏）/ 安全配置 / 时间地点；不记录客户端 MAC 与个人设备信息。

## Workflow

1. **范围与授权**
   - 记录授权方、地点、SSID / BSSID 清单、频段（2.4 / 5 / 6 GHz）、时间窗、操作员、是否允许主动关联测试（默认不）。
   - 区分「自有 / 受控 AP」与「仅观察到但不在授权范围」；后者不进入分析表。

2. **被动勘测与记录**（检查表见 [`references/wireless-review-checklist.md`](references/wireless-review-checklist.md)）
   - 操作员用本地只读工具采集（示例，版本与用法以本地手册为准）：`iw dev <if> scan`、`nmcli ... dev wifi list`、Kismet 被动模式；
     BLE 用系统蓝牙管理工具或被动广播观察（如 `btmon` 的只读监听）。
   - 每条记录：SSID、BSSID（可脱敏）、信道 / 频段、安全模式、加密套件（TKIP / CCMP / GCMP）、PMF（required / optional / disabled）、
     WPS（启用 / 关闭 / 未知）、是否隐藏、RSSI、采集时间与位置区域。
   - 同一 SSID 多个 BSSID 要分别列（可能混用不同安全模式或固件）。

3. **配置核查（只读导出）**
   - 安全模式：Open / WEP / WPA / WPA2-Personal / WPA3-SAE / WPA2-WPA3 过渡 / WPA2 / WPA3-Enterprise（802.1X）。
   - 管理面与隔离：管理界面是否仅管理网可达、默认口令是否改过（不尝试登录爆破）、固件版本与更新策略、客户端隔离 / 访客网络隔离。
   - 企业侧：EAP 方法、RADIUS 共享密钥管理与轮换、服务端证书、客户端证书校验与吊销、动态 VLAN / 角色映射、审计与计费日志。
   - BLE：配对方式（LE Secure Connections vs Legacy）、MITM 保护、bonding 存储、GATT 服务的可读写权限与认证要求、
     地址隐私 / 可发现性、固件更新通道的签名校验。

4. **逐项判定**
   - 对照检查表 `WIFI-*` / `BLE-*` 逐项给结论：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`不适用`。
   - 不把「隐藏 SSID」「MAC 过滤」当作访问控制；不把「看到 WPA3」自动当作已启用 PMF —— 要看实际配置。
   - 过渡模式（WPA2/WPA3 混合）意味着传统 WPA2 仍可用，作为降低项列出而不是直接判高危。

5. **无害验证（仅授权范围，默认被动）**
   - 被动观察即可证明信标里的安全模式 / PMF / WPS 状态；需要核对「实际握手是否强制 PMF」时，只在操作员自建测试 AP 或经批准的隔离
     测试环境进行，不针对生产 AP 做去认证类测试。
   - 客户端证书校验、GATT 权限等若不能无害确认，写 `假设（待验证）` 并给出应由谁在什么环境验证，不写「已确认」。

6. **报告、修复与复核**
   - 修复方向按层次：停用 WEP / 原始 WPA / TKIP；启用 WPA3 或 WPA2+CCMP 并强制 PMF；关闭 WPS；企业侧启用服务端证书校验与
     动态 VLAN；访客网络客户端隔离；管理面收敛与固件更新；BLE 启用 LE Secure Connections 与认证后可写、更新签名。
   - 复核：同一地点与设备重采一次，前后对比记录表；确认旧安全模式不再广播、PMF 已 required。

## Evidence and Uncertainty

- 证据引用：勘测记录行（SSID / BSSID 脱敏 + 时间 + 地点）、AP / 控制器配置导出、BLE 设备配置 / GATT 表（由授权方提供）。
- 区分 `已确认（证据: …）`（信标字段、配置导出或可观察行为）与 `假设（待验证）`（例如「推测控制器未启用 PMF」但未导出配置）；
  拿不到写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不编造 SSID、BSSID、RSSI、信道、固件版本或客户端 MAC；不把客户端设备信息写入报告。
- 扫描结果受位置、天线、信道占用影响：记录工具、适配器与采集时间，不把「没扫到某 SSID」写成「不存在」。

## Verification

- [ ] 授权范围（地点 / SSID / BSSID / 时间窗 / 频段）与停止条件已记录；范围外网络未进入分析表。
- [ ] SSID × BSSID 清单完整，每条有安全模式、加密套件、PMF、WPS 状态与采集时间；未知项标 `UNVERIFIED`。
- [ ] 管理面、访客隔离、企业 802.1X / RADIUS、固件更新策略均有结论或标 `不适用`。
- [ ] BLE 的配对方式、MITM 保护、GATT 权限、地址隐私、更新通道均有结论或标 `不适用`。
- [ ] 没有执行去认证 / 干扰 / 注入 / 伪造 AP / 离线破解；未记录客户端 MAC 或个人设备信息。
- [ ] 修复建议按优先级列出；记录了复核方式（同地点重采对比）。

## 可执行检查（离线脚本）

[`scripts/check_wireless_posture.py`](scripts/check_wireless_posture.py) 是本 skill 自带的只读、离线检查脚本：解析本地导出的 Wi-Fi 勘测与 BLE 设备姿态记录（JSON / JSONL / CSV），按规则标记危险的安全模式与配置组合；不扫描射频、不连接任何 AP / BLE 设备、不发送帧、不修改输入。BLE 输入字段见 [`references/wireless-review-checklist.md`](references/wireless-review-checklist.md) §7。

```bash
python skills/wireless-security-review/scripts/check_wireless_posture.py --scan survey.json
python skills/wireless-security-review/scripts/check_wireless_posture.py --scan ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析 / 无记录。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- Wi-Fi 候选包括 `WIFI-OPEN`、`WIFI-WEP`（纯 WEP 与 WEP/WPA 混合模式都会命中）、`WIFI-WPA-LEGACY`、`WIFI-TKIP`、`WIFI-WPS`、`WIFI-PMF-DISABLED`、`WIFI-PMF-OPTIONAL`、`WIFI-WPA3-TRANSITION`、`WIFI-HIDDEN-SSID`、`WIFI-UNKNOWN-SECURITY`、`WIFI-INCOMPLETE-POSTURE`；BLE 候选包括 `BLE-LEGACY-PAIRING`、`BLE-JUST-WORKS`、`BLE-DEFAULT-PIN`、`BLE-STATIC-PIN`、`BLE-GATT-WRITE-UNAUTH`、`BLE-GATT-UNAUTH`、`BLE-STATIC-ADDRESS`、`BLE-SENSITIVE-ADVERT`、`BLE-UNSIGNED-UPDATE`、`BLE-ROLLBACK-UNPROTECTED`、`BLE-INCOMPLETE-POSTURE`。
- Wi-Fi 记录的 `security` 如果缺失或为 `unknown` / `n/a` 等未知值，WPA 族网络（WPA / WPA2 / WPA3）的 `cipher`、`wps`（WPA2 / WPA3 还包括 `pmf`）如果缺失或未知，脚本会输出 `info` 级 `WIFI-INCOMPLETE-POSTURE` 并列出缺失字段；显式写出的值（如 `wps: none`、`pmf: disabled`、`pmf: not capable`）视为已知，不算缺失。`security` 缺失仍会保守地给出 `WIFI-OPEN` 高危候选（证据里写明 `security=''`），完整性提示与之并存。
- BLE 记录的 `pairing`、`gatt_auth`、`address_privacy`、`update_signed`、`rollback_protected` 如果缺失或为 `unknown` / `n/a` / 空值，脚本会输出 `info` 级 `BLE-INCOMPLETE-POSTURE` 并列出缺失字段——**字段未知不等于通过**；需要完整性门禁时用 `--fail-on info`。
- 输出只是**启发式候选**（例如隐藏 SSID 只是提示，Just Works 是否构成风险取决于其保护的数据 / 操作），必须结合现场配置与授权范围人工确认；单元测试 `tests/test_check_wireless_posture.py` 在仓库夹具上离线实跑通过，**未在真实无线环境 / 真实 AP / 真实 BLE 设备上实跑**。

## References

- [`references/wireless-review-checklist.md`](references/wireless-review-checklist.md) — Wi-Fi 与 BLE 的检查表、无害验证矩阵、证据记录模板与修复复核清单。

外部参考（概念映射，以官方最新版为准）：

- Wi-Fi Alliance Security（WPA3）— <https://www.wi-fi.org/discover-wi-fi/security>
- IEEE 802.11（含 802.11w PMF）— <https://www.ieee802.org/11/>
- NIST SP 800-153 Guidelines for Securing Wireless Local Area Networks — <https://csrc.nist.gov/pubs/sp/800/153/final>
- Bluetooth SIG Security — <https://www.bluetooth.com/learn-about-bluetooth/feature-enhancements/security/>
- OWASP WSTG（Wireless 相关章节以最新版本为准）— <https://owasp.org/www-project-web-security-testing-guide/>

## 维护信息

- 可执行层：`scripts/check_wireless_posture.py` 自研离线只读脚本（Wi-Fi + BLE 姿态导出物）；单元测试 `tests/test_check_wireless_posture.py` 在仓库夹具上实跑通过，**未在真实无线环境 / 真实 AP / 真实 BLE 设备上实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作映射参考并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
