---
name: hardware-firmware-review
description: >
  Authorised static review of device firmware: obtaining and verifying an image (vendor download or dump
  from a device you own), unpacking filesystems and boot components, auditing update and signature
  verification, default credentials, embedded keys and certificates, exposed services, secure boot and
  debug interfaces, SBOM and reproducibility. Use when assessing firmware of routers, cameras, appliances,
  IoT hubs or embedded Linux / RTOS devices in a lab or owned environment. Not for live exploitation of
  devices and not for OT network segmentation (use ot-network-review).
---

# 固件授权评审

对设备固件做一次从镜像到运行面的静态评审：镜像怎么来的、里面有什么、更新是否验签、密钥怎么放、默认配置是否安全、暴露了哪些服务与调试面。
产出：镜像组成、风险清单（含位置证据）、修复与加固建议、复核方式。本 skill 与 Suncrow 无关；只做自有 / 授权设备的离线分析，不在生产设备上做实弹操作。

## 与相邻 skill 的分工

- `rea` / `ghidra`：对固件里提取出的 ELF / RTOS 二进制做逆向；本 skill 审镜像结构、文件系统、配置、更新与凭据存放，需要反编译时引用它们。
- `iot-device-review`：把设备放回完整 IoT 系统（App、云、协议、配网）评审；本 skill 只深入固件镜像本身。
- `ot-network-review`：工业控制系统与 OT 网络的分区与安全评审；本 skill 只覆盖固件静态分析。
- `client-storage-review` / `mobile-android-review`：配套 App 的评审；不在本 skill。

## 授权与安全边界

- **需要**：设备型号与固件版本、镜像来源（厂商公开下载，或从你自有设备读取）、授权说明、分析环境、时间窗与联系人。
- **在隔离环境分析**：解包与运行未知二进制只在隔离虚拟机 / 专用分析主机中进行；不把不明固件或解包出的二进制直接放在办公主机上运行。
- 不从他人设备提取固件；不绕过厂商许可或访问控制获取镜像；物理接口（UART / JTAG）只用在你自有的测试设备上并遵守实验室规则。
- 报告里不粘贴私钥、口令、证书私钥或可利用 payload；硬编码凭据只记位置与打码片段并通知所有者轮换。

## Workflow

1. **样本与完整性**
   - 记录型号、硬件版本、固件版本、下载 / 提取方式、来源 URL 或设备信息、镜像文件大小与哈希（SHA-256）、提取日期。
   - 确认分析环境（隔离 VM、无敏感凭据、快照可回滚）。

2. **镜像结构与解包**
   - 用环境已有工具识别格式与分区（不要临时安装未验证的工具）；列出 bootloader、内核 / RTOS 镜像、根文件系统、配置分区、持久化数据分区。
   - 记录文件系统类型、是否加密、是否压缩、是否可写挂载；提取后先只读浏览，不在宿主上执行任何脚本。

3. **启动与更新机制**（检查项见 [`references/firmware-review-checklist.md`](references/firmware-review-checklist.md)）
   - 启动链：bootloader 是否验签、安全启动是否启用、调试口 / 恢复模式是否绕过校验。
   - 更新机制：OTA / 本地升级如何接收镜像，是否签名验证、验在哪个阶段、公钥放在哪里、失败是否回滚、是否防降级。
   - 升级服务器地址与传输是否强制 TLS、是否校验证书。

4. **凭据、密钥与默认配置**
   - 搜索硬编码口令、API key、私钥、证书、SSH 主机密钥、Wi-Fi 默认口令、调试账号；记录位置（只记路径与打码）。
   - 是否每台设备唯一密钥，还是全产品共用同一密钥 / 证书。
   - 默认配置：默认口令与首次强制修改、暴露的服务开关、默认启用的远程管理 / 调试接口、防火墙默认策略。

5. **服务与攻击面**
   - 监听端口与启动服务（init 脚本、systemd unit、rcS、cron）、Web 管理界面、UPnP、TR-069、mDNS、SNMP、SSH / Telnet。
   - 结合 `rea` / `ghidra` 对关键二进制做静态分析：命令注入、路径遍历、内存破坏等线索（只写结论与位置，不写 payload）。
   - 二进制加固属性（NX、PIE、栈保护、RELRO）与 busybox / 库版本；用环境已有工具检查。

6. **组件清单与判定**
   - 组件与版本清单（SBOM 草稿）、开源许可、已知公告（只引用官方公告链接）；厂商支持状态与更新历史。
   - 每条发现写：位置（分区 / 文件 / 函数 / 服务）、状态、前提、影响、证据、修复建议（验签、唯一密钥、关闭调试口、默认口令、最小服务、可复现构建）。
   - 复核：修复版固件用同一流程复查对应项。

## Evidence and Uncertainty

- 证据引用：镜像哈希、分区 / 文件路径、配置片段（打码）、二进制 `file:line` 或符号、启动脚本、官方公告链接。
- 区分 `已确认（证据: …）`（镜像中可见）与 `假设（待验证）`（如「可能存在可利用的溢出」需动态确认）；无法验证写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不编造 CVE、版本号、哈希或厂商公告；版本线索匹配公告但未验证配置时写 `假设（待验证）`。
- 不把静态发现直接写成「设备可被远程控制」。

## Verification

- [ ] 样本来源、版本、哈希、分析环境与授权已记录；未在宿主上执行未知二进制。
- [ ] 镜像结构、启动链、更新验签、回滚与降级保护有结论。
- [ ] 硬编码 / 默认凭据、密钥唯一性、默认服务与调试口均有结论（或 `UNVERIFIED`）。
- [ ] 网络服务与关键二进制攻击面已评审或标注为交给 `rea` / `ghidra`。
- [ ] 组件清单与厂商公告对照有出处；未编造 CVE。
- [ ] 报告不含明文密钥或 payload。

## 可执行检查（离线脚本）

[`scripts/check_firmware_manifest.py`](scripts/check_firmware_manifest.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的固件清单 / SBOM JSON，不刷写设备、不运行固件、不修改输入。

```bash
python skills/hardware-firmware-review/scripts/check_firmware_manifest.py --manifest firmware.json
python skills/hardware-firmware-review/scripts/check_firmware_manifest.py --manifest ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别清单字段。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合镜像分析与硬件文档人工确认；单元测试 `tests/test_check_firmware_manifest.py` 在仓库夹具上离线实跑通过，**未在真实固件 / 设备实跑**。

## References

- [`references/firmware-review-checklist.md`](references/firmware-review-checklist.md) — 样本、结构、启动与更新、凭据与默认配置、服务与调试口、组件与补丁的逐项检查表。

外部参考（概念映射，以官方最新版本为准）：

- OWASP IoT Top 10 — <https://owasp.org/www-project-top-ten/>
- OWASP Firmware Security Testing Methodology — <https://github.com/OWASP/IoT-Security-Verification-Standard-ISVS>
- CISA Known Exploited Vulnerabilities Catalog — <https://www.cisa.gov/known-exploited-vulnerabilities-catalog>
- NIST SP 800-193 Platform Firmware Resiliency — <https://csrc.nist.gov/pubs/sp/800/193/final>

## 维护信息

- 可执行层：`scripts/check_firmware_manifest.py` 自研离线只读脚本；单元测试 `tests/test_check_firmware_manifest.py` 在仓库夹具上实跑通过，**未在真实固件 / 设备实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
