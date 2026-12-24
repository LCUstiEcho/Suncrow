---
name: remote-desktop-review
description: >
  Read-only, evidence-first review of remote desktop (RDP / VNC / RDS / VDI) security
  posture from local exports: RDP / VNC internet exposure, TCP 3389, VPN gating, source
  restriction, broker and gateway admin exposure, NLA, MFA, password policy, lockout,
  default / shared / privileged accounts, SSO, Restricted Admin, Credential Guard, TLS
  floor and certificates, CredSSP patch state, encryption level, session and idle timeouts,
  concurrency, clipboard / drive / printer / USB / audio redirection and reconnect, VDI
  pool isolation, template freshness, gateway auth and MFA, policy drift, golden image EOL,
  logon audit, failed logon logging, session recording, remote audit, retention, anomaly
  alerting, host EOL, patch age and client support. Use for authorized reviews of remote
  desktop estates you own. Parses local exports only; never connects to RDP / VNC, authenticates,
  enumerates sessions or changes policy.
---

# 远程桌面（RDP / VNC / VDI）安全姿态评审

对自有或已获书面授权的远程桌面环境做一次**只读、证据优先**的姿态评审：从 RDS / VDI /
Windows 主机 / VNC 配置导出、GPO 与网关策略、会话与重定向设置、审计记录中，核对暴露面、
登录认证、传输安全、会话数据外带面、VDI 模板与日志检测。产出：主机池 / 网关清单、证据
快照、控制项矩阵、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Microsoft RDS / Windows RDP、TigerVNC / RealVNC、
Citrix、VMware Horizon、Apache Guacamole 或同类远程桌面；脚本只解析本地 JSON / JSONL
导出，不连接 RDP / VNC 端口、不认证、不枚举会话 / 主机 / 用户、不修改 GPO 或网关策略。

## 与相邻 skill 的分工

- `vpn-remote-access-review`：VPN / 远程接入网关的隧道与客户端策略；本 skill 评进入内网后
  的 RDP / VNC / VDI 主机与网关治理，只把 VPN gating 作为暴露面前提。
- `network-service-review`：通用服务暴露面与配置强度；本 skill 不重复服务基线，专注远程
  桌面会话策略、重定向与认证。
- `identity-sso-review`：企业 SSO / MFA / 条件访问；本 skill 只把 SSO / MFA / Restricted
  Admin 作为远程桌面登录姿态项。
- `cloud-container-review`：容器与云工作负载；本 skill 不评容器，只评传统 / VDI 远程桌面
  主机与连接代理。
- `vuln-triage` / `pentest-report`：姿态缺口交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的远程桌面主机、网关、池与租户；记录产品 / 版本、
  环境、导出时间（UTC）与证据来源。测试 / 预发结论不外推到生产。
- **只读离线**：只读取 GPO / Intune / VDI 策略导出、网关配置只读清单、会话与重定向设置、
  证书元数据、补丁记录与审计配置。
- **不主动探测**：不连接 RDP / VNC 端口，不发起登录或 CredSSP 握手，不枚举主机 / 用户 /
  会话，不做口令猜测 / 喷洒，不尝试 NLA 降级或会话劫持。
- **不执行写操作**：不修改 GPO、防火墙、网关、池、重定向、会话限制、证书或审计策略；
  修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写口令、NTLM hash、Kerberos ticket、私钥、会话内容、
  用户名 PII 或完整 IP；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能来自 GPO、Intune、站点、OU 继承或网关默认值；未导出的主机
  池 / 网关 / 策略按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 RDP 绕过、凭据中继、
  会话劫持或暴力破解步骤。

## Workflow

1. **范围与资产清单**
   - 列出 RDS / VDI 主机、连接代理、RD Gateway、VNC 服务、环境、操作系统版本、补丁级别、
     用户规模与网络入口；记录导出源（GPO / Intune、网关、会话策略、证书、审计配置）、
     哈希与导出时间（UTC）。
   - 未覆盖的主机池 / 网关 / 客户端单列 `UNVERIFIED`。

2. **暴露面与入口**
   - RDP / VNC / 3389 不对公网开放；远程访问经 VPN / ZTNA / 受控网关；来源受限；broker 与
     gateway 管理面不对公网开放。

3. **登录认证与权限**
   - 强制 NLA 与 MFA；强口令策略与锁定；禁用默认 / 共享 / 无关特权账号；接入 SSO；特权
     远程管理使用 Restricted Admin；主机启用 Credential Guard。

4. **传输与会话安全**
   - TLS 下限 ≥ 1.2、证书有效非自签未临近到期；CredSSP / RDP 补丁到位；加密级别不低于
     TLS；会话 / 空闲超时与并发上限合理。
   - 默认禁用剪贴板、磁盘、打印机、USB、音频重定向与不受限重连；按业务最小化开启。

5. **VDI / 网关治理**
   - 主机池按租户 / 工作负载隔离；黄金镜像定期从已补丁基线刷新且不在 EOL；网关要求认证
     与 MFA；检测策略漂移。

6. **审计、检测与补丁**
   - 成功 / 失败登录审计、特权会话记录或影子会话、远端转发、保留 ≥ 90 天、异常登录告警。
   - 主机 OS 不在 EOL、30 天补丁 SLA；客户端版本受支持并在 90 天内更新。

7. **输出与交接**
   - 生成资产 / 池 × 控制项矩阵、按严重度排序的候选、只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`，修复后按回归矩阵复核。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、主机 / 池 / 网关别名或 GPO 名称（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `RDP-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、主机数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/remote-desktop-review/scripts/check_remote_desktop_posture.py --input ./exports/rdp-estates.json
python skills/remote-desktop-review/scripts/check_remote_desktop_posture.py --input ./exports --json --fail-on high
python skills/remote-desktop-review/scripts/check_remote_desktop_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 49 条规则（48 条姿态规则 + 1 条完整度提示），覆盖 RDP / VNC / 3389 暴露、VPN 前置、
  来源限制、broker / 网关管理面、NLA / MFA / 口令 / 锁定 / 默认 / 共享 / 特权账号 / SSO /
  Restricted Admin / Credential Guard、TLS 下限 / 证书 / CredSSP / 加密级别、会话与空闲
  超时 / 并发 / 剪贴板 / 磁盘 / 打印机 / USB / 音频 / 重连、VDI 池隔离 / 模板 / 网关认证与
  MFA / 策略漂移 / 黄金镜像 EOL、登录审计 / 失败日志 / 会话记录 / 远端转发 / 保留 /
  异常告警、主机 EOL / 补丁 / 客户端支持状态。
- 输入结构见脚本 docstring；缺失核心字段按 `RDP-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合 GPO / Intune 生效值、站点继承、网关策略与业务需求人工
  确认；单元测试 `tests/test_check_remote_desktop_posture.py` 在仓库夹具上离线实跑通过，
  **未在真实 RDP / VNC / VDI 环境上实跑**。

## References

- [`references/remote-desktop-review-checklist.md`](references/remote-desktop-review-checklist.md) —
  `RDP-1..RDP-50`：范围与资产清单、暴露面与入口、登录认证、传输与会话、VDI / 网关、审计
  与补丁、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体策略名与默认值以官方最新文档为准）：

- Microsoft RDS 安全文档: <https://learn.microsoft.com/windows-server/remote/remote-desktop-services/security>
- Microsoft RDP 端口与防火墙文档: <https://learn.microsoft.com/windows-server/remote/remote-desktop-services/clients/remote-desktop-clients>
- CISA RDP 安全通告: <https://www.cisa.gov/news-events/alerts>
- NIST SP 800-53（访问控制与会话控制）: <https://csrc.nist.gov/pubs/sp/800/53/r5/final>
- TigerVNC / RealVNC 安全文档: <https://tigervnc.org/>、<https://www.realvnc.com/en/connect/docs/security.html>

## 维护信息

- 可执行层：`scripts/check_remote_desktop_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_remote_desktop_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  RDP / VNC / VDI 环境上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`vpn-remote-access-review` 侧重 VPN 隧道、
  `network-service-review` 侧重通用服务暴露，RDP 会话策略、重定向与 VDI 治理缺少专门
  落点）；概念对照 Microsoft RDS / RDP 文档、CISA 通告与 NIST SP 800-53。未复制任何
  上游正文、payload 或脚本。
