---
name: database-security-review
description: >
  Read-only, evidence-first review of database security posture from local configuration and
  role exports: network exposure, transport encryption, authentication, accounts and privileges,
  tenant isolation, public schema rights, backup protection, audit logging, extensions and
  replication for PostgreSQL, MySQL / MariaDB, SQL Server, MongoDB, Redis and managed database
  services. Use when assessing a database you are authorized to review. Parses local exports
  only; never connects to a database, attempts authentication, runs queries, validates
  credentials, dumps data or cracks passwords.
---

# 数据库安全姿态评审（Database security posture review）

对自有或已获书面授权的数据库做一次**只读、证据优先**的安全姿态评审：从管理面导出、配置清单、
角色 / 权限快照与云数据库元数据中核对网络暴露、传输加密、认证方式、账号与角色最小权限、
租户与 schema 隔离、备份保护、审计、扩展与复制。产出：实例 / 数据库清单、原始证据快照、
姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；只解析本地导出，不连接数据库、不尝试口令、
不执行查询、不验证凭据、不导出业务数据、不进行口令破解或任何主动攻击。

## 与相邻 skill 的分工

- `network-service-review`：先确认数据库端口 / 管理面是否暴露、来源范围与网络路径；本 skill 在已有
  暴露证据后评审引擎内的认证、权限与数据保护，不重复做端口扫描。
- `web-injection-review`：SQL / NoSQL 注入是应用输入进入查询层的漏洞；本 skill 评数据库账号权限、
  引擎配置与隔离，不发送注入探针，也不以应用漏洞替代数据库姿态评估。
- `cloud-storage-review`：对象存储桶 / 文件存储的公开访问与加密归它；本 skill 评数据库实例与服务。
- `cloud-iam-review`：云控制面 IAM 与资源策略归它；本 skill 评数据库数据面账号、角色与对象权限，
  并核对控制面身份是否过度继承到数据库管理面。
- `crypto-secrets-review`：数据库口令 / 连接串 / 密钥的存放与轮换归它；本 skill 只评数据库是否使用
  独立账号、最小权限、可轮换身份与合理的认证方式，不在报告中回显凭据。
- `identity-ad-review` / `identity-sso-review`：目录身份、联邦与企业 SSO 归它们；本 skill 关注数据库
  本地角色、目录映射账号、服务账号与数据库特权边界。
- `cloud-container-review`：应用容器如何连接数据库、是否挂载凭据、是否能访问元数据归它；本 skill
  评数据库端姿态，不评应用 Pod 配置。
- Suncrow 环境：确认的姿态缺口可作为候选交 `vuln-triage` 研判、`pentest-report` 形成报告；本 skill
  不写 finding 状态，也不替代动态授权验证。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的数据库实例、集群与云账号；记录实例标识、环境、时间与
  证据来源。不要把本地测试实例的结论外推到生产。
- **只读导出**：只使用控制台 / 云 API 导出的 JSON、管理员提供的只读配置快照或经批准的元数据导出；
  不直接连接数据库，不尝试登录、不执行 SQL / 命令、不读取业务行、不导出表、不抓取凭据。
- **数据最小化**：报告中只保留实例名、角色名、配置值与脱敏路径；不回显口令、连接串、密钥、个人数据、
  完整查询文本或可复制的凭据。必要时用稳定别名替换真实主机名与账号名。
- **证据优先**：区分「显式配置」「导出推断」「未知 / 未导出」。缺失字段写 `UNVERIFIED`，不要默认安全；
  `0 条候选` 只表示没有命中规则，不表示数据库已安全。
- **不扩大攻击面**：不执行口令猜测、哈希破解、默认口令尝试、权限提升、横向移动、数据转储或任何
  持久化动作；需要动态验证时，由具备授权、隔离环境与安全计划的 host / agent 另行执行。

## Workflow

1. **范围与实例清单**
   - 列出引擎与版本、部署形态（自建 / 托管 / 容器 / 集群）、环境、数据分级、负责人、网络区域与
     连接方（应用、分析、运维、备份、复制）。
   - 标记多租户、共享实例、只读副本、灾备实例、停用实例与临时迁移实例；为每个实例建立证据编号。

2. **只读材料采集**（检查表见 [`references/database-review-checklist.md`](references/database-review-checklist.md)）
   - 导出引擎设置：监听地址、端口、TLS / SSL 强制状态、认证方式、口令哈希策略、日志与审计开关。
   - 导出账号与角色：登录开关、superuser / admin、`CREATEDB` / `CREATEROLE` / `BYPASSRLS` /
     `REPLICATION`、对象所有权、共享账号、目录映射与服务账号用途。
   - 导出数据库 / schema：多租户标记、RLS / 行级策略、PUBLIC schema 创建权、跨库访问、敏感表归属。
   - 导出备份、扩展、复制与监控：加密、恢复演练、扩展清单、复制 TLS 与使用的身份。

3. **网络暴露与传输**
   - 是否公网可达、监听全部地址、云安全组 / 防火墙来源、管理端口是否绕过堡垒机；区分“端口可达”
     与“认证失败”。
   - TLS 是否强制，是否只 `prefer` / `optional`；复制链路是否加密；客户端证书或主机名校验是否与
     威胁模型匹配。

4. **认证、账号与授权**
   - 是否出现 `trust` / `allow` / `none` 等免凭据认证；是否仍使用 legacy hash（如 `md5`）而不具备
     迁移计划；是否所有管理入口都要求强认证并受来源限制。
   - 应用 / 服务账号是否具备 superuser、`db_owner`、`all privileges`、`BYPASSRLS`、`CREATEROLE`
     等超出用途的权限；人机账号是否共享或无法归因；是否存在长期不轮换的静态连接身份。
   - 按角色 / 数据库 / schema / 对象逐层核对最小权限；把“继承自 PUBLIC”的权限单独列出，避免只看
     直接授权。

5. **隔离、数据保护与恢复**
   - 多租户库是否有 RLS / 等价隔离并在导出中可见；PUBLIC schema 是否允许创建对象；敏感表是否被
     过宽角色读取。
   - 备份是否启用、加密、限制访问并做过恢复演练；复制身份是否过度特权；密钥与备份是否与生产
     管理面隔离。
   - 审计是否覆盖登录、权限变更、敏感数据访问与失败事件；日志是否集中、防篡改并设置保留期。

6. **扩展、复制与引擎特有风险**
   - 核对已安装扩展是否包含不受信任的过程语言、文件 / 网络访问或跨库连接能力；确认安装者是 DBA
     且扩展有业务必要性。
   - 检查复制是否使用 TLS、是否使用 superuser、复制账号能否越权访问非目标库；核对只读副本是否
     暴露了生产数据或弱配置。

7. **证据、优先级与修复**
   - 按「直接暴露 / 免认证 / 高权限应用账号 / 多租户隔离缺口」优先，其次是备份与审计，再是卫生项；
     结合数据分级、补偿控制、迁移阶段和业务窗口定级。
   - 每个结论写：实例与对象、配置原始值或脱敏摘要、证据来源与时间、为什么构成风险、可验证的
     根因修复、复核方式；把假设和未验证项单独列出。

## Evidence and Uncertainty

- 证据形态：`查询 / 导出名 + 实例 + 对象 + 字段 + 原始值或脱敏摘要 + 时间（UTC）`；控制台截图只作
  辅助，优先保留机器可核对的 JSON / 表格字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造版本、
  角色、权限、备份状态或引擎默认值。
- 记录 `未导出` 与 `显式为安全值` 的区别：例如没有 `audit` 字段是未知，`audit.enabled=false` 才是
  明确关闭；没有 RLS 字段不能直接写成“没有 RLS”。
- 对托管服务的默认行为、代理连接、托管角色与平台日志，必须引用当前云厂商官方文档或管理面导出；
  不把“由平台负责”直接当成已满足控制。

## Verification

- [ ] 授权范围、实例 / 集群清单、引擎版本、数据分级与证据时间已确认。
- [ ] 已核对公网 / 监听地址、安全组或防火墙来源、管理面路径与 TLS 强制状态。
- [ ] 已核对认证方式、legacy hash、免认证入口、服务账号与人机账号的用途和归属。
- [ ] 已核对 superuser / 管理角色、`CREATEDB` / `CREATEROLE` / `BYPASSRLS` / `REPLICATION`、PUBLIC
      继承权限、对象所有权与最小权限。
- [ ] 已核对多租户隔离 / RLS、PUBLIC schema 创建权、跨库访问与敏感表暴露。
- [ ] 已核对备份启用、加密、访问控制、恢复演练、审计日志、扩展与复制链路。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未连接数据库、未执行查询、未验证口令、未转储数据。
- [ ] 报告已脱敏，修复建议包含根因整改、回归验证与复核时间。

## 可执行检查（离线脚本）

[`scripts/check_database_posture.py`](scripts/check_database_posture.py) 是本 skill 自带的只读、离线检查脚本：
解析本地 JSON / JSONL 姿态导出，不连接数据库、不执行查询、不验证凭据、不修改输入。

```bash
python skills/database-security-review/scripts/check_database_posture.py --input db-posture.json
python skills/database-security-review/scripts/check_database_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、
  解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 18 条规则覆盖公网暴露、监听全部地址、TLS 关闭、trust / legacy 认证、superuser、
  管理角色、PUBLIC schema 创建、多租户 RLS 缺口、备份禁用 / 未加密 / 未恢复演练、审计关闭、
  特权扩展、复制 TLS / superuser 与共享账号；缺少核心字段时输出 `DB-INCOMPLETE-POSTURE`（info），
  不把缺失字段当成安全。
- 输入结构见脚本 docstring；输出只是**启发式候选**，必须结合引擎版本、云平台导出与业务上下文人工
  确认；单元测试 `tests/test_check_database_posture.py` 在仓库夹具上离线实跑通过，**未在真实数据库 /
  云账号上实跑**。

## References

- [`references/database-review-checklist.md`](references/database-review-checklist.md) — 暴露、TLS、认证、
  账号权限、隔离、备份、审计、扩展、复制与托管数据库检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读导出
  证据格式、证据分级、优先级、修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值与版本以官方最新文档为准）：

- PostgreSQL Documentation — <https://www.postgresql.org/docs/>
- MySQL Documentation — <https://dev.mysql.com/doc/>
- Microsoft SQL Server Security Documentation — <https://learn.microsoft.com/sql/relational-databases/security/>
- MongoDB Security Documentation — <https://www.mongodb.com/docs/manual/security/>
- Redis Security Documentation — <https://redis.io/docs/latest/operate/oss_and_stack/management/security/>

## 维护信息

- 可执行层：`scripts/check_database_posture.py` 自研离线只读脚本；单元测试 `tests/test_check_database_posture.py`
  在仓库夹具上离线实跑通过，**未在真实数据库 / 云账号实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**；外部官方文档只作概念映射并链接官方页面，
  未复制原文。
- 上游来源：选题方向参考 A `DatabaseAssessment.md`、`DatabaseSecurityEncryption.md`
  （`Hi-FullHouse/CyberSecurity-Skills`，MIT，commit `67d35c0`）与 B `implementing-pam-for-database-access`
  （`mukul975/Anthropic-Cybersecurity-Skills`，Apache-2.0，commit `87435c9`）。为
  `Inspired by ... reference only, no text copied`；正文、references 与脚本均为自有措辞 / 自写实现。
