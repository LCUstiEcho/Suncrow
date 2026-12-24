---
name: pki-ca-review
description: >
  Read-only, evidence-first review of enterprise PKI and certificate authority security posture
  from local exports: CA hierarchy and offline root, HSM-backed key custody and exportability,
  key size and algorithms, CA role separation and administration, backup and restore testing,
  enrollment transports (Web, NDES, SCEP, HTTP, EPA), certificate template permissions, EKU,
  SAN/subject supply, approval and authorized signatures, validity, ACLs, CRL/OCSP publication
  and freshness, certificate inventory, auto-enrollment scope, decommissioned CAs and rotation
  or revocation runbooks. Use for authorized reviews of AD CS, EJBCA, Vault PKI, OpenSSL or
  similar enterprise CAs you own. Parses local exports only; never connects to a CA, requests
  certificates, enumerates templates or changes configuration.
---

# 企业 PKI 与证书颁发机构安全姿态评审（PKI / CA posture review）

对自有或已获书面授权的企业 PKI 做一次**只读、证据优先**的姿态评审：从 CA 配置导出、模板
清单、角色与 ACL 快照、吊销发布记录和运维文档中，核对 CA 层级、密钥托管、模板滥用面、
签发审批、吊销链路与轮换能力。产出：CA 清单、证据快照、CA × 控制项矩阵、风险优先级与
可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 AD CS、EJBCA、HashiCorp Vault PKI、OpenSSL 私有 CA 或
同类企业 CA；脚本只解析本地 JSON / JSONL 导出，不连接 CA、不申请证书、不枚举模板、不尝试
利用模板、不修改任何配置。

## 与相邻 skill 的分工

- `identity-ad-review`：AD 对象、ACL、GPO 与 Kerberos 委派安全；本 skill 只看 PKI / CA
  自身的层级、密钥、模板与吊销链路，不重复域对象基线。
- `crypto-tls-review`：服务端点的 TLS 配置与证书链；本 skill 看签发这些证书的 CA 与模板
  治理，不逐端点扫 TLS。
- `crypto-secrets-review`：通用密钥 / 密钥托管生命周期；本 skill 只把 HSM、CA 私钥
  可导出性与备份作为 PKI 姿态项。
- `vuln-triage` / `pentest-report`：姿态缺口交它们做可利用性研判与成报；本 skill 不写
  finding 状态，也不描述模板滥用利用步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的 CA、模板与签发环境；记录产品 / 版本、环境、
  导出时间（UTC）与证据来源。预发 / 测试 CA 结论不外推到生产。
- **只读离线**：只读取配置导出、模板只读清单、ACL 导出、CRL / OCSP 元数据、备份记录与
  运维文档。
- **不主动操作**：不连接 CA、不提交证书申请、不触发注册、不枚举模板、不尝试 ESC 类模板
  配置滥用、不请求或导出私钥、不测试默认口令。
- **不执行写操作**：不改模板 ACL、不签发 / 吊销证书、不发布 CRL、不改 CA 角色或备份策略；
  修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写 CA 私钥、PFX 口令、模板共享密钥、NDES / SCEP 口令、
  用户 PII 或真实证书序列号；使用稳定别名与脱敏摘要。
- **导出不等于生效**：模板与 ACL 可能继承自组策略、默认值或父 CA；未导出的 CA / 模板 / ACL
  按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写模板滥用、证书伪造或
  私钥导出步骤。

## Workflow

1. **范围与 CA 层级**
   - 列出根 CA、策略 CA、签发 CA、中间 CA 与跨证书，记录产品 / 版本、环境、签发对象类型与
     密钥算法；核对离线根、层级深度与信任存储边界。
   - 记录导出源（CA 配置、模板清单、ACL 导出、CRL/OCSP 记录）、哈希与导出时间（UTC）；
     未覆盖的 CA 单列 `UNVERIFIED`。

2. **密钥与备份**
   - CA 私钥由 HSM / 受控密钥库保护且不可导出；密钥长度与算法符合组织基线；备份加密、
     离线保存并完成恢复演练；密钥生成与启用仪式有文档与双人控制。

3. **CA 角色与管理面**
   - CA 管理员、证书管理员、审核员职责分离；CA 管理界面、RPC/DCOM、Web 注册、NDES、
     SCEP 不直接暴露公网；管理来源限制在受控网段；EPA 与 HTTPS 启用。
   - 审计日志启用并外发到远端；备份启用、离线并定期测试恢复。

4. **证书模板与签发审批**
   - 模板不得允许申请者自填 SAN / Subject，不得带 AnyPurpose EKU 或把 Client Auth 发给低
     权限主体；Enrollment Agent 模板范围受限。
   - 模板写 / 注册 ACL 最小化；敏感模板要求管理者审批或授权签名；有效期、可导出性与 EKU
     符合用途。

5. **吊销与生命周期**
   - CRL 已发布且新鲜，CDP 可经 HTTPS 获取；OCSP 启用、非 SHA-1、响应器加固；自动注册范围
     受控；信任库不含过期证书；证书库存与续期清单完整。

6. **轮换、停用与应急**
   - 已停用 CA 仍受信任属于高风险；模板变更需审批；根 / 中间 CA 轮换计划与事件吊销 runbook
     存在并演练。

7. **输出与交接**
   - 生成 CA × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交 `vuln-triage` /
     `pentest-report`，并在修复后按回归矩阵复核。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、CA 别名或模板名称（脱敏）。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `PKI-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、CA 数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/pki-ca-review/scripts/check_pki_ca.py --input ./exports/pki-cas.json
python skills/pki-ca-review/scripts/check_pki_ca.py --input ./exports --json --fail-on high
python skills/pki-ca-review/scripts/check_pki_ca.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 58 条规则（57 条姿态规则 + 1 条完整度提示），覆盖版本 EOL / 补丁、根 CA 离线 /
  跨证书 / 信任库、HSM / 密钥导出 / 长度 / 算法 / 备份 / 仪式、CA 管理员与职责分离 /
  审计 / 备份 / 管理面暴露 / NDES / SCEP / HTTP / EPA、模板 SAN / Subject / EKU /
  Enrollment Agent / 审批 / 授权签名 / ACL / 有效期 / 可导出密钥、CRL / CDP / OCSP /
  自动注册 / 信任库 / 库存 / 保留期、停用 CA / 模板变更 / 轮换 / 吊销 runbook。
- 输入结构见脚本 docstring；缺失核心字段按 `PKI-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合 CA 实际配置、模板有效 ACL 与业务上下文人工确认；单元
  测试 `tests/test_check_pki_ca.py` 在仓库夹具上离线实跑通过，**未在真实 PKI / CA 环境上
  实跑**。

## References

- [`references/pki-ca-review-checklist.md`](references/pki-ca-review-checklist.md) — `PKI-1..PKI-50`：
  范围与 CA 层级、密钥与备份、CA 角色与管理面、模板与签发审批、吊销与生命周期、轮换与
  应急、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-57 Part 1（密钥管理建议）: <https://csrc.nist.gov/pubs/sp/800/57/pt1/r5/final>
- NIST SP 800-32（PKI 技术与策略简介）: <https://csrc.nist.gov/pubs/sp/800/32/final>
- RFC 5280（Internet X.509 PKI 证书与 CRL 规范）: <https://www.rfc-editor.org/rfc/rfc5280>
- Microsoft AD CS 文档与安全基线: <https://learn.microsoft.com/windows-server/identity/ad-cs/>
- EJBCA 文档: <https://docs.primekey.com/ejbca/>

## 维护信息

- 可执行层：`scripts/check_pki_ca.py` 自研离线只读脚本；单元测试
  `tests/test_check_pki_ca.py` 在仓库夹具上离线实跑通过，**未在真实 PKI / CA 环境上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`identity-ad-review` 侧重 AD 对象、`crypto-tls-review`
  侧重端点 TLS，CA 层级、模板与吊销治理缺少专门落点）；概念对照 NIST SP 800-57 / 800-32、
  RFC 5280 与 AD CS / EJBCA 官方文档。未复制任何上游正文、payload 或脚本。
