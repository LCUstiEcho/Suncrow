---
name: voip-sip-review
description: >
  Read-only, evidence-first review of VoIP and SIP deployment security posture from local
  exports: PBX / SBC / SIP trunk exposure, management MFA and source restriction, SBC
  placement, RTP range, SIP TLS floor and certificates, SRTP / DTLS-SRTP, registration
  authentication, digest MD5, default credentials, password policy, lockout, registration
  flood protection, identity-header trust, anonymous calls, plaintext UDP registration,
  dial-plan toll-fraud controls, international / premium dialing, outbound class of service,
  wildcard routes, caller-ID spoofing, conferencing, voicemail, auto-provisioning, TFTP,
  firmware signing, CDR / auth logging and endpoint or gateway firmware lifecycle. Use for
  authorized reviews of VoIP systems you own. Parses local exports only; never connects to a
  PBX, registers an extension, places a call or changes configuration.
---

# VoIP 与 SIP 部署安全姿态评审（VoIP / SIP posture review）

对自有或已获书面授权的 VoIP 部署做一次**只读、证据优先**的姿态评审：从 PBX / SBC 配置
导出、分机与拨号计划清单、TLS / SRTP 元数据、自动配置与固件记录和日志配置中，核对暴露面、
注册认证、媒体加密、长途 / 高费率拨号滥用面、会议 / 语音信箱与配置下发链路。产出：PBX /
网关清单、证据快照、控制项矩阵、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Asterisk / FreePBX、3CX、Cisco CUCM、Avaya、Yealink、
Grandstream、Teams Phone 或同类 VoIP 系统；脚本只解析本地 JSON / JSONL 导出，不连接 PBX /
SBC、不注册分机、不发起呼叫、不枚举账号、不修改配置。

## 与相邻 skill 的分工

- `network-service-review`：通用服务暴露面与配置强度（SSH / RDP / 数据库等）；本 skill 只看
  SIP / RTP / PBX 管理面、拨号计划与语音业务配置。
- `network-internal-review`：内部分段与横向移动路径；本 skill 把 PBX 与办公网 / 访客网
  分段作为部署边界，不重复全网分段评估。
- `crypto-tls-review`：通用 TLS / 证书方法论；本 skill 只评 SIP TLS、SRTP / DTLS-SRTP 与
  自动配置传输的语音场景参数。
- `vuln-triage` / `pentest-report`：姿态缺口交它们研判可利用性与成报；本 skill 不写 finding
  状态，也不提供呼叫欺诈或注册绕过步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 PBX、SBC、SIP trunk 与终端；记录产品 / 版本、
  环境、导出时间（UTC）与证据来源。测试环境结论不外推到生产。
- **只读离线**：只读取配置导出、分机 / 拨号计划只读清单、TLS 元数据、固件清单、日志与
  自动配置记录。
- **不主动操作**：不连接 PBX / SBC / SIP 端口，不注册分机，不发起或转发呼叫，不做 SIP
  扫描或分机枚举，不尝试口令 / 默认凭据，不利用拨号计划。
- **不执行写操作**：不修改拨号计划、分机、SIP trunk、TLS / SRTP 策略、自动配置模板、
  固件或日志设置；修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 SIP 密码、TLS 私钥、 provisioning 密钥、通话内容、
  完整主叫号码、分机持有者 PII；使用稳定别名与脱敏摘要。
- **导出不等于生效**：分机与路由可能继承自模板、厂商默认值或上游 trunk；未导出的 PBX /
  终端 / 路由按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 SIP 注册绕过、呼叫欺诈
  拨号串或配置窃取步骤。

## Workflow

1. **范围与部署清单**
   - 列出 PBX / SBC / 网关 / SIP trunk / 终端产品、版本、补丁级别、环境、管理地址、公网入口
     与分机 / 中继规模。
   - 记录导出源（PBX 配置、SBC 策略、拨号计划、TLS / 媒体参数、固件与日志配置）、哈希与
     导出时间（UTC）；未覆盖对象单列 `UNVERIFIED`。

2. **暴露面与网络边界**
   - SIP 信令、注册、管理界面、RTP 媒体、自动配置不直接暴露公网；由 SBC / SIPTLS 网关
     前置并限制来源；管理面强制 MFA。
   - RTP 端口范围最小化；PBX 放在独立语音 VLAN / 分段，访客网不能直连语音管理面。

3. **TLS、证书与媒体加密**
   - SIP TLS 下限 ≥ 1.2；证书有效、非自签且未临近到期；启用 SRTP，WebRTC 场景启用
     DTLS-SRTP；音视频媒体不被明文旁路。

4. **注册与认证**
   - 注册必须认证；禁用 digest MD5 与默认 / 共享凭据；强口令策略、登录锁定与注册泛洪
     防护；不信任终端自填 From / PAI 身份头；禁止匿名呼叫与明文 UDP 注册。

5. **拨号计划与防 toll fraud**
   - 国际 / 高费率拨号默认关闭或按业务白名单开放；出站目的地 allow-list 与 class of
     service；禁止通配路由、受限分机外呼、任意外转与主叫 ID 伪造。
   - 监控异常呼叫量、夜间外呼与高费率号码，设定呼叫额度与告警。

6. **会议、语音信箱与配置下发**
   - 会议桥 PIN / 主持人控制；录音不公开；语音信箱 PIN 与锁定；通知不泄露详情。
   - 自动配置需认证，禁用明文 TFTP / 默认 provisioning key；固件签名校验；禁用未认证
     设备枚举；配置接口不对公网开放。
   - CDR、认证失败日志、远端日志与保留期满足审计要求。

7. **输出与交接**
   - 生成部署 × 控制项矩阵、按严重度排序的候选、只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`，修复后按回归矩阵复核。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、PBX / 网关别名或拨号规则编号（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `VOIP-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、分机数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/voip-sip-review/scripts/check_voip_posture.py --input ./exports/voip-systems.json
python skills/voip-sip-review/scripts/check_voip_posture.py --input ./exports --json --fail-on high
python skills/voip-sip-review/scripts/check_voip_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 59 条规则（58 条姿态规则 + 1 条完整度提示），覆盖版本 EOL / 支持 / 补丁、SIP / 注册 /
  管理面 / RTP / SBC、TLS 下限 / 证书 / SRTP / DTLS-SRTP、注册认证 / digest MD5 / 默认凭据 /
  口令 / 锁定 / 泛洪 / 身份头 / 匿名呼叫 / UDP 注册 / 访客权限、国际与高费率拨号 / 出站
  allow-list / 通配路由 / 受限分机外呼 / 盲转 / 主叫伪造 / 外转、会议 PIN / 控制 / 录音、
  语音信箱 PIN / 默认 PIN / 锁定 / 通知泄露、自动配置 / TFTP / provisioning key / 固件
  签名 / 设备枚举 / 配置接口、CDR / 认证日志 / 远端日志 / 敏感日志 / 保留期、话机与网关
  固件 EOL / 陈旧。
- 输入结构见脚本 docstring；缺失核心字段按 `VOIP-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合 PBX 实际配置、SBC 策略、拨号计划与业务通话需求人工
  确认；单元测试 `tests/test_check_voip_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  PBX / SBC / SIP trunk 环境上实跑**。

## References

- [`references/voip-sip-review-checklist.md`](references/voip-sip-review-checklist.md) —
  `VOIP-1..VOIP-52`：范围与部署清单、暴露面与网络边界、TLS / 证书 / 媒体、注册与认证、
  拨号计划、会议 / 语音信箱 / 配置下发、日志 / 固件、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体参数与产品行为以官方最新文档为准）：

- NIST SP 800-58（Voice over IP Security）: <https://csrc.nist.gov/pubs/sp/800/58/final>
- RFC 3261（SIP）: <https://www.rfc-editor.org/rfc/rfc3261>
- RFC 3711（SRTP）: <https://www.rfc-editor.org/rfc/rfc3711>
- CISA 通信与 VoIP 安全资源: <https://www.cisa.gov/topics/cybersecurity-best-practices>
- OWASP VoIP / SIP 安全实践（以官方页面为准）: <https://owasp.org/>

## 维护信息

- 可执行层：`scripts/check_voip_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_voip_posture.py` 在仓库夹具上离线实跑通过，**未在真实 VoIP / SIP
  部署上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`network-service-review` 侧重通用服务暴露、
  `crypto-tls-review` 侧重通用 TLS，VoIP 暴露、拨号计划滥用与语音业务配置缺少专门落点）；
  概念对照 NIST SP 800-58、RFC 3261 / 3711 与 OWASP 资料。未复制任何上游正文、payload 或
  脚本。
