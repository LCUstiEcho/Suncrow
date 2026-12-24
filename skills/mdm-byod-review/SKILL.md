---
name: mdm-byod-review
description: >
  Read-only, evidence-first review of mobile device management (MDM), enterprise mobility and
  BYOD posture from local exports: Intune, Jamf, Workspace ONE, MobileIron and similar. Covers
  enrollment ownership and restrictions, work profile and iOS supervision, enrollment token
  handling, device compliance (passcode, encryption, jailbreak / root detection, minimum OS,
  patch age, mobile threat defense, compliance enforcement), conditional access grant controls
  and legacy-auth blocking, app allowlist, sideloading, managed app store, app protection
  (MAM) policies, app data encryption, copy / paste, save-as and backup restrictions, work /
  personal isolation, USB and clipboard controls, selective wipe vs full wipe, Wi-Fi / VPN /
  certificate profiles, lost-device and offboarding lifecycle, admin MFA, RBAC, audit logging
  and compliance drift alerting. Use for authorized reviews you own. Parses local exports
  only; never connects to an MDM, enrols, locks or wipes devices or changes policy.
---

# 移动设备管理（MDM）与 BYOD 安全姿态评审

对自有或已获书面授权的 MDM / 企业移动管理部署做一次**只读、证据优先**的姿态评审：从
注册与所有权配置、合规策略、条件访问规则、应用保护（MAM）策略、Wi-Fi / VPN / 证书配置
文件、设备生命周期与审计摘要中，核对"哪些设备可以注册、注册后拿到什么、企业数据能否
流出到个人空间、设备丢失或员工离职时能否及时收回"。产出：设备类别 × 控制项矩阵、证据
快照、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Microsoft Intune、Jamf、Workspace ONE、MobileIron 或
同类 UEM；脚本只解析本地 JSON / JSONL 导出，不连接 MDM 服务、不注册 / 锁定 / 擦除设备、
不读取设备内容、不修改任何策略。

## 与相邻 skill 的分工

- `mobile-android-review` / `mobile-ios-review`：应用自身的安全评审（存储、IPC、证书固定、
  反调试等）；本 skill 看的是 MDM 侧的设备与数据治理，不评审 App 代码。
- `client-storage-review`：跨平台客户端本地存储；本 skill 只看 MAM / 容器化是否隔离企业
  数据。
- `identity-sso-review` / `oauth-scope-review`：SSO / IdP 与 OAuth 授权；本 skill 只把
  "条件访问是否要求合规设备、MFA 与 app protection"作为准入控制项。
- `email-auth-review`：邮件域认证；本 skill 只看传统认证协议（EAS / 旧版 IMAP / SMTP）是否
  被阻断。
- `vuln-triage` / `pentest-report`：姿态缺口交它们做可利用性研判与成报；本 skill 不写
  finding 状态，也不提供越狱绕过、证书固定绕过或提取企业数据的步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 MDM 租户与策略；记录产品 / 版本、环境、导出
  时间（UTC）与证据来源。测试租户结论不外推到生产。
- **只读离线**：只读取配置导出、策略导出、证书与配置文件元数据、审计摘要与运维文档。
- **不主动操作**：不连接 MDM / 图形 API、不注册设备、不触发远程锁定 / 擦除、不拉取设备
  清单中的个人信息、不探测管理面、不尝试默认口令。
- **不执行写操作**：不改合规策略、不启停条件访问、不改 MAM 策略、不删除设备记录；
  修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写设备序列号 / IMEI、用户 PII、证书私钥、VPN 预共享
  密钥或 token；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能按平台 / 用户组 / 例外分配或处于"仅报告"模式；未导出的
  平台策略或例外按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示设备受控。
- **不出具利用细节**：finding 写控制缺口、证据与根因修复，不写越狱 / root 绕过、MAM 逃逸
  或企业数据提取步骤。

## Workflow

1. **范围与注册归属**
   - 列出受管设备类别（企业所有、BYOD、共享、专用）与平台；区分注册方式，个人注册受限、
     Android work profile 与 iOS 监督到位、注册令牌受保护、越狱 / root 设备不得注册。
   - 记录导出源、哈希与时间（UTC）；未覆盖平台或策略单列 `UNVERIFIED`。

2. **设备合规策略**
   - 口令与长度、存储加密、越狱 / root 检测、最低 OS 与补丁滞后、设备威胁防护、合规失败
     阻止访问、策略覆盖全平台并定期复核。

3. **条件访问与准入**
   - 条件访问启用并覆盖关键资源；要求合规设备、MFA 与 app protection；阻止越狱 / root
     设备与旧版认证协议；例外账号有记录。

4. **应用管理与 MAM**
   - 应用允许列表、禁止侧载与未知来源、受管应用商店、MAM 策略、应用数据加密、复制 / 粘贴、
     另存为、备份限制、退出时应用擦除。

5. **数据保护与容器化**
   - 工作资料隔离、USB 与剪贴板受限、选择性擦除与完整擦除、个人设备擦除审批、企业数据
     不进云备份。

6. **配置分发：Wi-Fi / VPN / 证书**
   - Wi-Fi 配置安全认证、无共享 PSK、每应用 VPN、VPN 受管且防泄漏、客户端证书分发与到期
     轮换。

7. **生命周期、管理面与输出**
   - 丢失 / 被盗流程、远程锁定、退役、擦除审批、离职自动解绑、僵尸设备清理、管理面 MFA /
     RBAC / 默认账号、审计保留与合规漂移告警；输出按严重度排序的候选、证据引用与根因
     修复，交 `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、策略 / 配置文件名（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把"策略已
  创建"当成"已分配给目标组并生效"。
- 缺失关键字段时脚本输出 `MDM-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、设备数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/mdm-byod-review/scripts/check_mdm_posture.py --input ./exports/mdm.json
python skills/mdm-byod-review/scripts/check_mdm_posture.py --input ./exports --json --fail-on high
python skills/mdm-byod-review/scripts/check_mdm_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 65 条姿态规则 + 1 条完整度提示（`MDM-INCOMPLETE-POSTURE`）：版本 EOL / 补丁、
  注册归属（个人注册、work profile、iOS 监督、注册令牌、越狱 / root 注册）、合规（口令 /
  长度 / 加密 / 越狱与 root 检测 / 最低 OS / 补丁滞后 / 威胁防护 / 合规阻断）、条件访问
  （启用 / 合规设备 / MFA / 越狱与 root 阻断 / app protection / 旧版认证）、应用（允许
  列表 / 侧载 / 未知来源 / 受管商店 / MAM / 加密 / 剪贴板 / 另存为 / 备份 / 应用擦除）、
  数据保护（工作资料隔离 / USB / 剪贴板 / 选择性擦除 / 完整擦除 / 个人擦除限制 / 云备份）、
  配置（Wi-Fi / PSK / 每应用 VPN / VPN 受管 / 防泄漏 / 客户端证书 / 临期）、生命周期
  （远程擦除 / 退役 / 丢失流程 / 擦除审批 / 离职解绑 / 僵尸设备 / 离职自动化）、管理面
  （MFA / 角色过宽 / 公网暴露 / 默认账号 / 审计 / 保留期）、监控（漂移告警 / 越狱告警 /
  检测时效）。
- 输入结构见脚本 docstring；缺失核心字段按 `MDM-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合策略分配范围、平台差异（iOS / Android / Windows /
  macOS）与例外清单人工确认；单元测试 `tests/test_check_mdm_posture.py` 在仓库夹具上
  离线实跑通过，**未在真实 MDM 租户或真实受管设备上实跑**。

## References

- [`references/mdm-byod-review-checklist.md`](references/mdm-byod-review-checklist.md) —
  `MDM-1..MDM-52`：范围与注册归属、设备合规策略、条件访问与准入、应用管理 / MAM、
  数据保护与容器化、配置分发（Wi-Fi / VPN / 证书）、生命周期、管理面 / 审计 / 输出。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-124 Rev. 1（企业移动设备安全管理指南）: <https://csrc.nist.gov/pubs/sp/800/124/r1/final>
- Microsoft Intune 文档: <https://learn.microsoft.com/mem/intune/>
- Apple 平台部署指南: <https://support.apple.com/guide/deployment/welcome/web>
- Android Enterprise 管理 API 文档: <https://developers.google.com/android/management>
- CIS Controls（Control 4 企业资产与设备的安全配置）: <https://www.cisecurity.org/controls>

## 维护信息

- 可执行层：`scripts/check_mdm_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_mdm_posture.py` 在仓库夹具上离线实跑通过，**未在真实 MDM 租户或
  真实受管设备上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`mobile-android-review` / `mobile-ios-review` 看应用
  自身安全、`client-storage-review` 看客户端本地存储、`identity-sso-review` 看 SSO / IdP，
  MDM 租户侧的注册归属、合规、条件访问、MAM、容器化与设备生命周期缺少专门落点）；概念
  对照 NIST SP 800-124、Microsoft Intune、Apple 平台部署指南、Android Enterprise 与
  CIS Controls 官方文档。未复制任何上游正文、payload 或脚本。
