# 扫描内容质量评测

> 状态（2026-12-13）：指纹包与内置字典包的发布前质量门禁已落地。
> 运行 `bash scripts/audit-scan-content.sh` 可复现本文全部指标；CI 的
> `go test ./...` 也会执行同一组测试。

## 1. 目标

内容包“数量多”不等于“可用”。指纹规则过于宽泛会把普通页面标成产品，
字典里混入注释、重复项或非法路径会制造无效请求和重复结果。质量门禁用固定、
可审计的样本集衡量四件事：

- 正样本召回率：已知产品页面能否命中预期技术；
- 良性页误报率：没有产品签名的普通页面是否被错误标注；
- 锚点覆盖率：规则是否具备安全的正向预过滤条件；
- 字典可用率与唯一率：条目是否可直接交给扫描器，且没有重复或非法项。

这些指标不是“真实互联网准确率”的替代品。它们用于阻止明显退化，并为后续增加
真实脱敏样本提供稳定基线。

## 2. 指纹评测

实现：

- `db/web_fingerprint_quality_test.go`
- `db/web_fingerprint_regression_test.go`

### 2.1 指标定义

| 指标 | 定义 | 发布门槛 |
| --- | --- | --- |
| 正样本召回率 | 命中预期技术的正样本数 / 正样本总数 | ≥ 95% |
| 良性页误报率 | 出现任何非允许技术的良性样本数 / 良性样本总数 | ≤ 5% |
| 精确率 | 正样本命中数 /（正样本命中数 + 良性页误报标签数） | ≥ 95% |
| 锚点覆盖率 | 具备安全正向锚点的规则数 / 规则总数 | ≥ 99% |
| 合成召回错误 | 规则无法命中自身合成样本的数量 | 0 |
| 不可满足规则 | 条件矛盾或无法构造正样本的规则数 | ≤ 1% |

正样本覆盖常见 Web 产品、管理面、CI/CD、邮件、对象存储、API 文档和虚拟化，
目前为 30 条。良性样本覆盖欢迎页、营销页、文章、登录页、API 文档、SPA、
目录索引、错误页等，目前为 30 条；其中故意包含 `Jenkins`、`WordPress`、
`Grafana` 等产品词，用于发现“正文提到产品名就误报”的宽泛规则。

### 2.2 当前基线

2026-12-13 在 Kali / Go 1.26.11 上运行结果：

```text
rules=6842 anchor_coverage=0.9999
positive=30/30 recall=1.0000
benign_fp=1/30 labels=1 fpr=0.0333 precision=0.9677
```

合成回归：

```text
rules=6842 anchorless=1 unsatisfiable=0 mismatched=0
```

唯一的误报来自上游规则 `Observa_telecom-product`：标题单条件
`contains "OBSERVA"` 会命中普通英文标题 “Observability tools”。该规则由上游
数据直接导入，当前作为已知长尾误差被指标记录；如果后续修改匹配语义或更换内容包，
门禁会要求重新评估。

### 2.3 无锚点规则隔离

`db/web_fingerprint_expression.go` 现在会跳过没有安全正向锚点的表达式。此前
`sas_Cjh8kEwb`（Oracle-JAVA）包含一个只由 `not_contains` 分支组成的 OR 结构，
会命中几乎所有页面；仅做锚点预过滤仍会执行该规则。隔离后：

- 无锚点规则不参与线上匹配；
- 合成回归明确统计 `anchorless` 数量并跳过该规则；
- 锚点覆盖率门槛防止后续批量引入同类规则。

包仍保留上游 6,842 条记录和来源信息，便于审计；有效可执行规则为 6,841 条。
这是“隔离不安全规则”，不是静默删除上游数据。

## 3. 字典评测

实现：`scan/content_quality_test.go`。

默认内置字典 `subdomains-small` 和 `directories-small` 会检查：

- 可用率：可直接扫描的条目 / 原始非空条目；
- 唯一率：去重后条目 / 去重前条目；
- 注释、首尾空白、超长条目数量；
- 子域标签是否符合 DNS label 约束；
- ffuf 路径是否以 `/` 开头、包含 `..`、查询串、反斜杠或空白。

当前基线：

```text
subdomains-small: raw=309 entries=309 duplicates=0 invalid_dns=0 usable=1.0000
directories-small: raw=216 entries=216 duplicates=0 unsafe_dirs=0 usable=1.0000
```

发布门槛：可用率 ≥ 99%，唯一率 = 100%，注释/首尾空白/非法项均为 0。

balanced 字典来自固定 commit 的 SecLists，由 `Dockerfile.scan-engine` 在构建时
校验 SHA-256；其条目数由 `scan/content_catalog_test.go` 与目录元数据交叉检查。

## 4. 执行方式

完整审计：

```bash
bash scripts/audit-scan-content.sh
```

只跑指纹门禁：

```bash
go test -count=1 -v ./db -run '^TestBundledFingerprintPackQualityGate$'
```

只跑字典门禁：

```bash
go test -count=1 -v ./scan -run '^TestBuiltinWordlistQualityGate$'
```

`scripts/verify.sh` 会在 Go 全量测试之后再显式运行一次内容审计，确保指标出现在
发布日志中，而不是只藏在 `go test ./...` 的通过状态里。

## 5. 扩充样本的规则

1. 正样本必须来自真实产品页面或可核验的上游规则，不得直接调用规则生成器反向构造；
2. 良性页不得包含目标产品的强签名，产品词只能作为普通文章内容出现；
3. 新增样本后先记录指标，再决定是否调整阈值；不得为通过测试而删除失败样本；
4. 宽泛规则优先隔离或标记来源问题，不在匹配器里为单个产品写特判；
5. 更新阈值、样本数量或已知误报时，同步更新本文的基线。

## 6. 边界

- 当前样本是固定回归集，不代表线上流量分布；
- 指纹匹配使用响应头、标题和最长 1 MiB 的原始 HTML 正文（含标签与内联脚本），
  超过 1 MiB 的页面会在边界截断；仍不能识别只出现在登录后页面或独立远程
  JavaScript 文件中的产品；
- 字典质量门禁检查格式和可扫描性，不判断路径是否对特定目标有价值；
- 内容源导入的自定义包仍按上传校验处理，发布者应对其内容和许可证负责。
