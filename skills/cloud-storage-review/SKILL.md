---
name: cloud-storage-review
description: >
  Assessment of cloud storage exposure and hardening for object stores, file shares, disks, snapshots and
  backups (S3, Azure Blob and Files, GCS, Alibaba OSS and NAS, plus equivalents). Covers public access
  settings, bucket and object ACLs, resource policies, account-level block-public-access, cross-account
  sharing, encryption at rest and in transit, versioning and retention, logging, lifecycle, and signed URL
  hygiene. Use when reviewing a bucket policy, checking whether stored data can be reached anonymously, or
  hardening storage in an account your team owns. Not for general control-plane permissions (use
  cloud-iam-review) and not for application upload logic (use web-authz-review).
---

# 云存储暴露与加固评审

针对组织自有云的对象存储、文件共享、磁盘快照与备份做「谁能读到 / 谁能改 / 改坏了能不能恢复」的授权评审。
产出：存储资产清单、暴露面结论（匿名可达性 / 跨账号共享）、保护与审计缺口、按已证明影响定级的发现与修复建议。
本 skill 与 Suncrow 无关；只做授权评审，不提供批量利用脚本，不读取真实业务数据。

## 与相邻 skill 的分工

- `cloud-iam-review`：云平台 IAM 身份、角色与策略；存储评审聚焦**存储资源自身的设置**（公共访问开关、桶 / 对象 ACL、资源策略、加密、版本、日志）。
- `web-authz-review`：应用层的上传 / 下载与授权逻辑；本 skill 只看存储服务侧的暴露与保护配置。
- `crypto-tls-review` / `crypto-secrets-review`：传输加密与密钥管理细节；本 skill 只核对存储的加密开关、密钥类型与是否强制 TLS。
- `cloud-iac-review`：存储配置如果来自 IaC，配置漂移与代码层检查交给它；本 skill 以部署后的存储配置或导出的策略为准。

## 授权与安全边界

- **需要**：云账号 / 订阅 / 项目、存储资源清单或前缀范围、只读审计凭据或导出的配置、时间窗与联系人。
- 只用只读配置数据（桶策略、ACL、公共访问设置、加密配置、日志配置）与元数据；**不下载业务对象内容**；必要时只读取自己放置的 canary 对象。
- 匿名可达性证明优先用配置推导（如公共访问阻止开启 + 策略允许 `*`）；确需外部请求验证时，仅针对授权范围内的测试桶 / 测试对象，用单次最小请求并事先约定，不批量枚举。
- 不把真实对象键、签名 URL、访问密钥写进报告；签名 URL 只记结构、有效期与打码后的参数名。

## Workflow

1. **范围与数据分类**
   - 列出存储资源：对象桶、文件共享、块存储快照、备份库、日志归档、静态站点桶；记录所属账号 / 项目与业务用途。
   - 按数据敏感度分级（公开 / 内部 / 机密 / 受监管），作为后续定级依据。

2. **暴露面检查**（检查项见 [`references/storage-review-checklist.md`](references/storage-review-checklist.md)）
   - 账号级保护开关：公共访问阻止、组织级策略；是否被显式关闭。
   - 资源策略与 ACL：是否允许匿名、是否允许任意主体、是否允许跨账号读写、是否有条件（来源 VPC、主体 ARN、TLS 强制）。
   - 对象级 ACL / 公共访问；静态网站托管；CORS 规则是否过宽。
   - 共享链接与签名 URL：有效期、可撤销性、是否可枚举、是否写入日志。

3. **保护与恢复**
   - 静态加密：是否启用、使用平台托管密钥还是客户托管密钥、密钥权限与轮换。
   - 传输加密：是否强制 TLS（拒绝非加密请求的策略）。
   - 韧性：版本控制、对象锁 / 保留、软删除、跨区域或跨账号复制、生命周期清理。
   - 快照与备份是否公开、是否可被低权限身份读取或删除。

4. **审计与监控**
   - 访问日志 / 数据事件审计是否开启、投递到哪里、是否与业务账号隔离、保留期。
   - 策略变更是否有告警；是否监控异常访问量或权限变更。

5. **判定、定级与修复**
   - 定级以**已证明的可达性与数据敏感度**为准：匿名可读机密数据、匿名可写、跨账号任意主体可读等分别写清前置条件。
   - 修复建议落到配置项：开启公共访问阻止、收紧桶策略 / 移除匿名权限、禁用 ACL、开启默认加密与版本控制、限制签名 URL 有效期、开启访问日志与告警。
   - 修复后复核：重读配置确认生效；如做过外部请求验证，用同一最小请求确认已被拒绝。

## Evidence and Uncertainty

- 结论引用：资源名（可脱敏）、策略 JSON 片段、公共访问设置、加密与版本配置、日志配置、导出时间与账号 / 项目。
- 区分 `已确认（证据: …）`（配置或最小请求证实可达）与 `假设（待验证）`（配置看起来公开但被组织级策略覆盖）；无法访问写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不要用「桶名可猜」推断「数据可读」；也不要把「开启了加密」当作「授权没问题」。
- 不编造对象数、对象键、账号 id 或访问日志内容。

## Verification

- [ ] 存储资源清单覆盖对象桶、文件共享、快照、备份，并标注敏感度与所属账号。
- [ ] 每项暴露结论有配置证据或（经批准的最小）外部请求结果，两者不混写。
- [ ] 加密、传输、版本 / 保留、日志四类保护项都有结论或 `UNVERIFIED`。
- [ ] 严重度依据可证明的可达性与数据敏感度；修复建议具体到配置开关 / 策略语句。
- [ ] 报告无真实对象键、签名 URL、访问密钥或业务数据。

## 可执行检查（离线脚本）

[`scripts/check_storage_config.py`](scripts/check_storage_config.py) 是本 skill 自带的只读、离线检查脚本：只解析本地导出的存储配置 / 策略 JSON，不调用云 API、不解析桶名、不修改输入。

```bash
python skills/cloud-storage-review/scripts/check_storage_config.py --config export.json
python skills/cloud-storage-review/scripts/check_storage_config.py --config ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**，必须结合部署后的实际配置（Public Access Block、资源策略、组织策略）人工确认；单元测试 `tests/test_check_storage_config.py` 在仓库夹具上离线实跑通过，**未在真实云账号实跑**。

## References

- [`references/storage-review-checklist.md`](references/storage-review-checklist.md) — 公共访问、策略与 ACL、加密、韧性、审计与共享链接的逐项检查表。

外部文档（概念映射，以官方最新版本为准）：

- Amazon S3 security — <https://docs.aws.amazon.com/AmazonS3/latest/userguide/security.html>
- Azure Storage security — <https://learn.microsoft.com/azure/storage/common/storage-security-guide>
- Google Cloud Storage access control — <https://cloud.google.com/storage/docs/access-control>
- Alibaba Cloud OSS security — <https://www.alibabacloud.com/help/en/oss/user-guide/security>

## 维护信息

- 可执行层：`scripts/check_storage_config.py` 自研离线只读脚本；单元测试 `tests/test_check_storage_config.py` 在仓库夹具上实跑通过，**未在真实云账号实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未做实验验证**，无上游文本复制；云厂商文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）。
