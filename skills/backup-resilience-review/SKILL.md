---
name: backup-resilience-review
description: >
  Read-only, evidence-first review of backup and recovery resilience posture from local
  exports: critical-asset backup coverage, RPO / RTO targets and real restore testing, immutable
  and object-lock repositories, air-gapped / offline copies, backup network isolation, encryption
  at rest and in transit, key separation from the backup system, admin plane exposure, MFA,
  RBAC and role separation, default credentials, catalog integrity and tamper / anomaly
  detection, failed-job alerting, log forwarding, replication to an offsite immutable copy,
  retention, recovery runbooks, clean-room restore, DR-site fail-over and patch state. Use for
  authorized reviews of Veeam, Rubrik, Cohesity, Commvault, NetBackup, Azure Backup, AWS Backup
  or similar. Parses local exports only; never connects to a backup server, runs restores,
  deletes or changes backups.
---

# 备份与恢复韧性安全姿态评审（backup & recovery resilience posture review）

对自有或已获书面授权的备份 / 恢复体系做一次**只读、证据优先**的姿态评审：从备份平台配置
导出、作业与资产清单、仓库与不可变策略、密钥托管配置、监控告警与恢复演练记录中，核对
关键资产是否真的可恢复、备份副本能否被勒索软件或内部人一键删除、密钥是否与备份同处
一域、以及恢复演练是否覆盖 AD / 数据库 / 核心应用与隔离环境。产出：资产覆盖矩阵、
证据快照、备份控制面 × 控制项矩阵、风险优先级与可验证的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 Veeam、Rubrik、Cohesity、Commvault、NetBackup、
Azure Backup、AWS Backup 或同类方案；脚本只解析本地 JSON / JSONL 导出，不连接备份服务器
或仓库、不执行恢复、不删除 / 停用 / 修改任何备份作业或保留策略。

## 与相邻 skill 的分工

- `cloud-storage-review`：对象存储 / 文件共享 / 快照的暴露与加固；本 skill 只看"备份副本
  是否不可变、可恢复、密钥分离、演练到位"这一韧性闭环。
- `database-security-review`：数据库引擎自身的备份加密与可恢复性检查项；本 skill 做跨平台
  的备份体系评审，不重复引擎配置基线。
- `virtualization-platform-review`：hypervisor 快照、数据存储与平台备份演练；本 skill 只把
  虚拟化备份作为覆盖矩阵的一行。
- `pam` / `privileged-access-review`：特权访问管理；本 skill 只把"备份管理员账号、删除
  角色分离、MFA 与专用账号"作为备份访问控制项。
- `vuln-triage` / `pentest-report`：姿态缺口交它们做可利用性研判与成报；本 skill 不写
  finding 状态，也不提供加密勒索或删除备份的操作步骤。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的备份平台、仓库与策略；记录产品 / 版本、环境、
  导出时间（UTC）与证据来源。测试环境结论不外推到生产。
- **只读离线**：只读取配置导出、作业与资产清单、仓库策略、监控配置、恢复演练记录与
  运维文档。
- **不主动操作**：不连接备份服务器 / 仓库 / 对象存储 API、不触发备份或恢复、不测试
  删除权限、不探测默认口令、不校验凭据有效性。
- **不执行写操作**：不改保留期、不删副本、不改不可变策略或密钥配置；修复建议交授权方
  实施。
- **最小化敏感数据**：导出与报告不写密钥、口令、token、恢复点内容或用户 PII；使用稳定
  别名与脱敏摘要。
- **导出不等于生效**：策略可能被作业级覆盖、作用域继承或仓库默认值取代；未导出的仓库、
  作业或演练记录按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示可恢复。
- **不出具利用细节**：finding 写控制缺口、证据与根因修复，不写删除备份、加密备份或
  绕过不可变策略的步骤。

## Workflow

1. **范围与资产覆盖**
   - 列出关键资产（服务器、VM、数据库、域控与身份数据、文件、云工作负载、SaaS 数据）与
     对应备份策略；确认每项有范围内的作业且最近一次成功。
   - 记录导出源、哈希与时间（UTC）；未覆盖资产与未导出策略单列 `UNVERIFIED`。

2. **不可变性与隔离**
   - 备份副本启用不可变 / Object Lock / WORM 且保留窗口足够；至少一份离线或气隙副本；
     备份网络隔离；备份服务器与仓库加固；软删除与删除保护（MFA / 双人）启用。

3. **加密与密钥分离**
   - 静态与传输加密；密钥由独立于备份系统的 HSM / KMS 管理且不可导出；密钥不与管理
     边界或保管库和备份放在一起。

4. **凭据与管理面**
   - 管理面强制 MFA、不暴露公网；RBAC 最小化、专用管理员账号、无默认凭据；删除作业角色
     与操作员分离；API token 短生命周期并受范围限制。

5. **完整性、目录与监控**
   - 目录完整性校验与单独备份；作业成功 / 失败 / 容量告警；异常检测；日志外发不可本地
     清除且保留 ≥ 90 天。

6. **恢复演练与 RTO / RPO**
   - 实际恢复（非仅作业成功）在 180 天内做过；覆盖 AD / 数据库 / 核心应用；在隔离干净
     环境演练；DR 站点切换演练；RPO / RTO 有文档并与演练对照；runbook 可执行。

7. **复制、保留、运维与输出**
   - 异地 / 跨账户复制且复制副本不可变、凭据分离；保留期满足要求；平台补丁与配置备份；
     输出按严重度排序的候选、证据引用与根因修复，交 `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、作业 / 仓库别名或演练记录编号。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把"作业
  成功"当成"可恢复"。
- 缺失关键字段时脚本输出 `BKP-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性
  作为门禁。
- 不编造 CVE、备份数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/backup-resilience-review/scripts/check_backup_posture.py --input ./exports/backup.json
python skills/backup-resilience-review/scripts/check_backup_posture.py --input ./exports --json --fail-on high
python skills/backup-resilience-review/scripts/check_backup_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 62 条姿态规则 + 1 条完整度提示（`BKP-INCOMPLETE-POSTURE`）：版本 EOL / 补丁 / 已知
  漏洞、资产覆盖（关键资产、数据库、域控、云、SaaS）、不可变 / Object Lock / 气隙 / 网络
  隔离 / 仓库加固 / 不可变窗口 / 软删除 / MFA 删除保护、静态与传输加密 / 密钥外部托管 /
  可导出 / 同库 / 同域、管理面 MFA / 公网暴露 / RBAC / 管理员过宽 / 共享账号 / token /
  删除与恢复角色分离 / 默认凭据、目录完整性 / 防篡改 / 作业监控 / 失败告警 / 异常检测 /
  日志外发与保留 / 目录单独备份、恢复是否测试 / 时效 / AD / 数据库 / 应用覆盖 / RPO / RTO /
  干净环境 / DR 站点 / runbook、复制 / 异地 / 不可变副本 / 凭据分离 / 保留期、补丁 / 配置
  备份 / 基础设施监控 / 容量告警。
- 输入结构见脚本 docstring；缺失核心字段按 `BKP-INCOMPLETE-POSTURE`（info）列出，不把
  缺失字段当成安全。
- 输出只是**启发式候选**，必须结合作业实际范围、仓库策略继承、演练记录与业务 RTO / RPO
  人工确认；单元测试 `tests/test_check_backup_posture.py` 在仓库夹具上离线实跑通过，
  **未在真实备份平台或真实恢复演练上实跑**。

## References

- [`references/backup-resilience-review-checklist.md`](references/backup-resilience-review-checklist.md)
  — `BKP-1..BKP-52`：范围与资产覆盖、不可变性与隔离、加密与密钥、凭据与管理面、完整性 /
  目录 / 监控、恢复演练与 RTO / RPO、复制 / 保留 / 运维与输出。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- NIST SP 800-34 Rev. 1（应急规划指南）: <https://csrc.nist.gov/pubs/sp/800/34/r1/upd1/final>
- CISA #StopRansomware Guide: <https://www.cisa.gov/stopransomware/ransomware-guide>
- CIS Controls v8（Control 11 Data Recovery）: <https://www.cisecurity.org/controls/data-recovery>
- AWS Backup 文档: <https://docs.aws.amazon.com/aws-backup/>
- Azure Backup 文档: <https://learn.microsoft.com/azure/backup/>

## 维护信息

- 可执行层：`scripts/check_backup_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_backup_posture.py` 在仓库夹具上离线实跑通过，**未在真实备份平台或
  真实恢复演练上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方
  文档只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`cloud-storage-review` 只看存储暴露、
  `database-security-review` 只看引擎备份加密、`virtualization-platform-review` 只看
  平台快照，跨平台的"不可变 / 气隙 / 密钥分离 / 恢复演练"韧性闭环缺少专门落点）；概念
  对照 NIST SP 800-34、CISA #StopRansomware Guide、CIS Controls 11 与 AWS / Azure Backup
  官方文档。未复制任何上游正文、payload 或脚本。
