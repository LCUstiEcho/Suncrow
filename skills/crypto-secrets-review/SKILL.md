---
name: crypto-secrets-review
description: >
  Review of how an organisation stores, distributes, rotates and retires secrets and cryptographic keys:
  API keys, database credentials, tokens, certificates and private keys, encryption keys in KMS / HSM /
  vault versus environment variables, files, CI variables and container images. Maps the secret lifecycle,
  access control, rotation, break-glass and leakage surface, and checks crypto-agility. Use when auditing
  secret management, key custody or credential hygiene. Not for finding secrets in a binary (use rea) and
  not for general cloud permission review (use cloud-iam-review).
---

# 密钥与凭据管理评审

对组织内「有哪些密钥 / 凭据、存在哪里、谁能读、怎么发到应用、怎么轮换、泄露了怎么办」做体系化评审。
产出：密钥与凭据清单（类型 → 用途 → 存放 → 访问者 → 生命周期）、管理缺口、泄露面、修复与重建计划。本 skill 与 Suncrow 无关；只做配置与管理流程评审，不读取、不输出真实密钥值。

## 与相邻 skill 的分工

- `crypto-jwt-review`：令牌本身的校验逻辑；本 skill 管理签名密钥与共享密钥的存放与轮换。
- `crypto-tls-review`：TLS 协议与证书链；本 skill 关注 TLS 私钥与 CA 密钥的托管、权限与轮换流程。
- `cloud-iam-review`：云平台权限；本 skill 关注密钥的存放位置、访问主体与生命周期。
- `rea`：二进制 / 包中硬编码密钥的静态发现；本 skill 评审管理体系与泄露响应。

## 授权与安全边界

- **需要**：评审范围（业务系统 / 云账号 / CI 平台 / 密钥管理系统）、可用的只读审计权限或配置导出、时间窗与联系人。
- 只做**元数据评审**：密钥名称 / 别名、类型、创建时间、最近轮换、访问策略、使用方；**不导出、不打印、不复制密钥值**。
- 若发现疑似泄露（仓库、日志、镜像、工单），只记录位置与打码证据，立即通知密钥所有者按事件流程轮换；不要把值写入报告或聊天。
- 不尝试使用发现的密钥访问系统；确需验证有效性时由所有者在其控制下进行。

## Workflow

1. **密钥与凭据清单**（清单字段与逐项检查见 [`references/secrets-review-checklist.md`](references/secrets-review-checklist.md)）
   - 类型：API key、数据库口令、OAuth 客户端密钥、签名 / 加密密钥、TLS 私钥、SSH 密钥、服务账号令牌、CI 令牌、Webhook 密钥、备份加密密钥。
   - 对每项记录：用途与依赖方、存放位置、创建时间、最近轮换、负责人、是否可自动轮换、撤销方式。

2. **存放与保护**
   - 是否使用专用密钥管理（KMS / HSM / Vault / Secret Manager / 云凭据库）而不是明文文件、环境变量、镜像、ConfigMap、CI 明文变量。
   - 静态加密、传输与注入方式（挂载文件 / 短期令牌 / 环境变量 / SDK 拉取）、是否会被写进日志或崩溃报告。
   - 备份与恢复：密钥管理系统的备份、恢复权限、跨区域复制。

3. **访问控制与职责分离**
   - 谁能读明文、谁能改策略、谁能轮换、谁能删；是否职责分离、是否最小权限、是否有审计。
   - 应用身份：使用短期工作负载身份还是长期密钥；共享密钥的扩散范围（多少应用 / 环境共用同一密钥）。
   - 环境隔离：dev / staging / prod 密钥是否分离；测试数据是否用了生产密钥。

4. **生命周期：发放、轮换、撤销**
   - 轮换周期与自动化程度；轮换是否可无停机（双密钥窗口、版本化）。
   - 人员离职 / 交接、CI 令牌、第三方合作方密钥的撤销流程。
   - break-glass / 应急取用流程与审计；泄露后的强制轮换与影响评估步骤。

5. **泄露面检查**
   - 仓库与历史提交、CI 日志与制品（镜像层、构建缓存）、配置文件、备份、日志、错误信息、工单与聊天。
   - 终端（脚本、shell 历史、本地配置）、文档与 Wiki、截图。
   - 扫描工具的发现如何处理（只写位置与类型，打码）。

6. **密码敏捷性与治理**
   - 算法与密钥长度清单（是否含过时算法）、迁移计划；证书 / 密钥到期监控与告警。
   - 密钥由 HSM / KMS / TPM 等硬件或托管服务保护时，按 [`references/hsm-key-hardware-review.md`](references/hsm-key-hardware-review.md)
     增加密钥层级、职责分离与 m-of-n、备份恢复、轮换销毁、审计与失败语义的评审。
   - 是否登记在统一的密钥台账；是否定期评审；变更是否有记录。
   - 输出建议：集中密钥管理、最小权限与审计、自动化轮换、短期身份替代长期密钥、泄露响应演练、清理硬编码。

## Evidence and Uncertainty

- 证据引用：密钥管理系统导出的元数据字段、配置项、权限策略、CI 配置行号、发现位置（打码）。
- 区分 `已确认（证据: …）`（配置 / 元数据）与 `假设（待验证）`（如「该密钥可能被镜像层缓存」）；无法查询写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 「使用了 Vault」不等于管理到位：要检查访问策略、轮换与审计的真实配置。
- 不编造密钥值、密钥长度、轮换日期或访问者名单。

## Verification

- [ ] 密钥与凭据清单覆盖主要类型，每项有用途、存放、负责人、轮换与撤销方式。
- [ ] 存放保护、访问控制与职责分离、环境隔离均检查或标 `不适用`。
- [ ] 轮换自动化、离职 / 第三方撤销、break-glass 与泄露响应流程有结论。
- [ ] 泄露面（仓库历史、CI、镜像、日志、终端、文档）已按范围检查，发现只保留打码位置。
- [ ] 算法 / 密钥长度清单与到期监控有结论。
- [ ] 报告不含任何真实密钥值或凭据。

## 可执行检查（离线脚本）

[`scripts/check_secret_hygiene.py`](scripts/check_secret_hygiene.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地源码 / 配置文件中的疑似凭据与 `.env` 忽略状态，不验证凭据、不回显明文、不修改输入。

```bash
python skills/crypto-secrets-review/scripts/check_secret_hygiene.py --path ./repo
python skills/crypto-secrets-review/scripts/check_secret_hygiene.py --path settings.py --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果，命中值一律脱敏。
- `.env` 忽略状态会沿最近 3 级父目录合并 `.gitignore` 规则；父目录忽略、子目录 `!` 反选、带前导 `/` 的锚定规则按相对路径判断，避免只看最近一个 `.gitignore` 造成误报。
- 输出只是**启发式候选**（占位符与测试夹具可能仍需人工排除），确认后按密钥轮换流程处理；单元测试 `tests/test_check_secret_hygiene.py` 在仓库夹具上离线实跑通过，**未在真实仓库 / 真实凭据上实跑**。

## References

- [`references/secrets-review-checklist.md`](references/secrets-review-checklist.md) — 密钥类型、存放、访问、轮换、泄露面与治理的逐项检查表及台账模板。
- [`references/hsm-key-hardware-review.md`](references/hsm-key-hardware-review.md) — HSM / KMS / TPM 密钥硬件评审：
  FIPS 140-3 认证级别、密钥层级与用途分离、职责分离与 m-of-n、备份恢复、轮换与销毁、审计、可用性与失败语义。

外部参考（概念映射，以官方最新版本为准）：

- NIST SP 800-57 Key Management — <https://csrc.nist.gov/pubs/sp/800/57/pt1/r5/final>
- OWASP Secrets Management Cheat Sheet — <https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html>
- SLSA — <https://slsa.dev/>
- OpenSSF Scorecard — <https://openssf.org/projects/scorecard/>

## 维护信息

- 可执行层：`scripts/check_secret_hygiene.py` 自研离线只读脚本；单元测试 `tests/test_check_secret_hygiene.py` 在仓库夹具上实跑通过，**未在真实仓库实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
