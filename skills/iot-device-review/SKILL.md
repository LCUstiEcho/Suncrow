---
name: iot-device-review
description: >
  End-to-end review of an IoT system you own or are authorised to assess: the device, its companion
  mobile app, cloud API and communication protocols. Covers onboarding and provisioning, per-device
  identity and key storage, firmware update channel, radio and application protocols (MQTT, CoAP, HTTP,
  BLE, Zigbee, LoRaWAN), cloud tenancy and ownership binding, data privacy, and decommissioning. Use for
  IoT product or deployment security reviews. Not for firmware image internals alone (use
  hardware-firmware-review) and not for OT plant networks (use ot-network-review).
---

# IoT 系统授权评审

IoT 安全很少只在设备里：设备、配网、App、云、协议五处任何一处断了，整体边界就形同虚设。本 skill 用系统视角评审 **「这台设备是谁、谁在控它、数据去了哪、退役后还剩什么」**。
产出：系统组件与信任边界图、身份与配网结论、协议与云侧问题、隐私与退役风险、修复建议。本 skill 与 Suncrow 无关；只用自有设备与测试账号验证，不攻击他人设备或云租户。

## 与相邻 skill 的分工

- `hardware-firmware-review`：固件镜像内部（启动、更新验签、文件系统、二进制）；本 skill 在其结论之上看系统级流程。
- `mobile-android-review` / `mobile-ios-review` / `client-storage-review`：配套 App 的平台评审与本地存储；本 skill 只审 App 在系统中的角色（配网、绑定、令牌）。
- `cloud-iam-review` / `cloud-storage-review`：云侧通用配置；本 skill 只看 IoT 特有的设备身份、归属绑定与遥测。
- `ot-network-review`：工业 / 楼宇 OT 网络；本 skill 面向消费级或商用 IoT 产品与部署。

## 授权与安全边界

- **需要**：自有设备（型号、固件版本）、测试账号、配套 App 版本、允许的验证类型（只读配置 / 自有设备配网 / 自有账号间越权测试）、时间窗与联系人。
- 只用**自有设备与自有测试账号**；不在他人设备、共享云租户或真实客户数据上实验。
- 不进行通信劫持、不破解他人设备、不发起对云的拒绝服务；对 BLE / Zigbee / LoRaWAN 的验证限于自有设备之间的配对与重放测试。
- 发现云侧越权（例如能绑定他人设备）时用第二个自有账号做最小证明，不读取真实用户数据，立即通知并停止。

## Workflow

1. **系统建模与边界**（检查项见 [`references/iot-review-checklist.md`](references/iot-review-checklist.md)）
   - 画出组件：设备固件、无线电 / 配网、配套 App、云 API / 消息代理、第三方集成、固件更新服务。
   - 标出信任边界与数据流：设备身份从哪来、谁签发、云如何把设备与用户绑定、遥测与服务下发经过哪些环节。
   - 列出生命周期阶段：制造 / 烧录 → 首次配网（onboarding）→ 使用 → 共享 / 转手 → 退役 / 恢复出厂。

2. **设备身份与配网**
   - 设备身份：每台唯一密钥 / 证书？存于安全元件还是普通闪存？是否可被克隆。
   - 配网（onboarding）：如何把设备带入账号（AP 模式、BLE、二维码、配对码）；配网窗口时长、配对码强度与一次性、是否可被邻近攻击者抢先绑定。
   - 首次使用时是否强制改默认口令、是否有未认证的本地控制接口。

3. **通信协议**
   - 应用层：MQTT（TLS、每设备凭据、topic ACL 与租户隔离）、CoAP（DTLS）、HTTP API（鉴权与授权）、WebSocket。
   - 无线：BLE（配对方式、MITM 保护、GATT 权限、重放防护）、Zigbee / Thread（网络密钥、加入流程）、LoRaWAN（入网方式与密钥）。
   - 通用：消息签名 / 重放保护、降级到明文路径、凭据是否可被重置到默认值。

4. **云与 App**
   - 设备归属与绑定：绑定码 / 二维码的熵与有效期、绑定接口是否可被暴力枚举、解绑与重新绑定流程、共享给其他用户时的权限。
   - 租户与授权：不同账号 / 组织之间的设备、遥测、固件通道是否隔离；App 使用的令牌作用域。
   - 固件更新通道：签名的来源（引用 `hardware-firmware-review`）、分发是否隔离到账号 / 组织、回滚。
   - App 侧：令牌与敏感数据存储、配网流程中临时凭据的处理（深入交 `client-storage-review` / `mobile-*-review`）。

5. **隐私、生命周期与退役**
   - 遥测收集范围、保留期、对外共享；是否明文传输位置 / 健康 / 音视频数据。
   - 恢复出厂：是否真的清除设备密钥、绑定关系、用户数据；转手或退货后云侧是否解绑。
   - 删除账号与离线设备：是否仍可访问、是否回收订阅与密钥。

6. **判定与建议**
   - 每条写清组件、前提、已证明影响、证据、修复（唯一身份、配网窗口与一次性码、每设备凭据与 ACL、强制 TLS、签名更新、退役清除）。
   - 复核：修复后重复同一路径（自有设备 / 账号）确认已关闭。

## Evidence and Uncertainty

- 证据引用：设备配置 / 固件版本、App 版本与抓包摘要（自有账号）、云 API 请求与响应摘要、时间、账号角色。
- 区分 `已确认（证据: …）`（自有设备 / 账号上观测到）与 `假设（待验证）`（基于架构推断的其它租户影响）；无法验证写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 「协议无认证」是配置事实；「因此全网设备可被控」还需要布局与前置条件，不要夸大。
- 不编造设备标识、账号 id、云响应或消息内容。

## Verification

- [ ] 系统组件、信任边界、生命周期阶段已画出 / 列出，并标明测试设备与账号。
- [ ] 设备身份、配网、应用层与无线协议、云绑定与租户隔离、App 侧、隐私与退役逐项有结论或 `不适用`。
- [ ] 越权类结论仅来自两个自有测试账号 / 自有设备的最小验证。
- [ ] 每条发现区分已确认与假设，并给出组件级修复建议。
- [ ] 报告不含真实密钥、设备凭据、他人数据或可被用于攻击他人设备的 payload。

## 可执行检查（离线脚本）

[`scripts/check_iot_config.py`](scripts/check_iot_config.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的设备 / 车队列配置 JSON，不接触设备、不加入网络、不修改输入。

```bash
python skills/iot-device-review/scripts/check_iot_config.py --config iot.json
python skills/iot-device-review/scripts/check_iot_config.py --config ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别配置字段。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合设备固件与云绑定实现人工确认；单元测试 `tests/test_check_iot_config.py` 在仓库夹具上离线实跑通过，**未在真实设备实跑**。

## References

- [`references/iot-review-checklist.md`](references/iot-review-checklist.md) — 设备身份、配网、协议、云绑定、App、隐私与退役的逐项检查表与系统建模模板。

外部参考（概念映射，以官方最新版本为准）：

- OWASP IoT Top 10 — <https://owasp.org/www-project-top-ten/>
- ENISA baseline security recommendations for IoT — <https://www.enisa.europa.eu/publications/baseline-security-recommendations-for-iot>
- NIST Cybersecurity for IoT Program — <https://www.nist.gov/itl/applied-cybersecurity/nist-cybersecurity-iot-program>
- ETSI EN 303 645 (consumer IoT baseline) — <https://www.etsi.org/deliver/etsi_en/303600_303699/303645/>

## 维护信息

- 可执行层：`scripts/check_iot_config.py` 自研离线只读脚本；单元测试 `tests/test_check_iot_config.py` 在仓库夹具上实跑通过，**未在真实设备实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
