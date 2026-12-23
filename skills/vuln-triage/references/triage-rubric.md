# Finding 研判标准（rubric）

作者自编规则（未复制任何上游文本）。适用于 Suncrow findings，也适用于通用导出的 findings 列表；Suncrow 字段定义以 [`suncrow-finding-model.md`](suncrow-finding-model.md) 为准。

## 1. 证据判定矩阵

按顺序判断，先看「能不能算数」，再看「算到哪一步」：

| # | 检查 | 结论标签 | 允许的表述 | 建议 `status` |
|:--:|:---|:---|:---|:---|
| 1 | 有证据表明前提不成立、不可复现且与摘要矛盾（如响应证明输入被正确参数化） | `误报` | 已确认误报（证据: …） | `false_positive`（需 `counterevidence` 或等价说明） |
| 2 | 与既有 finding 根因/位置相同（`duplicate_of`、finding case 判定或人工核对证据） | `重复` | 重复观测，规范 finding #N | `duplicate`（不单独确认） |
| 3 | `traffic_count > 0` 且存在 `proof`/`verification` 角色绑定，且 `poe_level >= 3` 且引文可定位（`verification_status=verified`） | `已验证-引文可定位` | 已确认（证据: finding #N …）；声明级是否成立需看 `server_verified`/人工复核 | `confirmed`（若声明级证明也成立或用户确认） |
| 4 | `traffic_count == 0`，但有其它可核验证据（命令输出、日志、非 HTTP 证明）；或 `verification_status` 为 `blocked` / `not_assessed` / `unverified` | `待补证` / `未证实线索` | 「未证实线索（证据缺口: …）」 | `pending` / `in_progress`（不要直接 confirmed） |
| 5 | `poe_level < 3` 且没有其它证明 | `未证实线索` | 仅作为疑似/待验证 | `pending` / `in_progress` |
| 6 | 状态已是 `resolved` / `fixed` / `risk_accepted` | 保留历史证明 | 已处置（按实际状态） | 不改，除非用户要求 |

补充：

- `verification_status=verified` **不是**声明级证明，只代表引文能在绑定的 proof/verification 响应体中逐字找到（且 poe ≥3）。把它写成「漏洞已证实」是常见错误。
- `report_stale=true` → 报告基于旧证据，需要重生成；在研判表中单列「报告待更新」。
- 质量字段整块缺失（没有独立 finding 行）→ 写「not assessed（无 finding 记录）」，不要当作 `unverified` 或 `false_positive`。
- `false_positive` / `duplicate` / `ignored` 会使 finding 失去目标证明资格；执行前告知用户。

## 2. 严重度标准（按已展示的影响）

先写清「实际证明了什么」，再定级。严重度只用 `critical` / `high` / `medium` / `low`。

| 级别 | 参考判据（已展示的影响） | 例子（授权测试语境） |
|:---|:---|:---|
| `critical` | 未授权即可拿到管理/高权限、任意代码执行、或大规模敏感数据可直接取出；对核心隔离边界的突破 | 预认证 RCE、认证绕过直达管理员、云元数据拿到长期凭据并验证可写入 |
| `high` | 需要一定前提但可造成显著影响：已认证用户提权到管理员、重要数据越权读写、对内网控制面的 SSRF 被证明可访问 | 普通用户越权读取他人敏感数据且有实测响应、SSRF 打到内部管理接口并返回数据 |
| `medium` | 影响有限或需要用户交互/较低权限：有限信息泄露、存储型脚本注入、配置错误可被利用但影响面受控 | 单个非敏感字段越权、强制浏览器交互的 XSS |
| `low` | 信息性/加固类：少量非敏感信息暴露、缺少安全头、最佳实践偏离 | 版本指纹、目录列举、cookie 属性缺失 |

规则：

- 以 finding 自己的 `evidence` / 绑定流量的实测结果为准，而不是标题、扫描器标签或「某 CVE 很火」。
- CVSS 若存在只作参考；与实测影响冲突时以实测影响为准并写明理由。
- 同一 finding 的不同资产影响差异大时，按最高已证实的影响定级，并列出受影响资产。
- 证据不足时不定高：写「严重度暂定 X，待补证」而不是把 `severity` 改成猜测值。
- 修改 `severity` 只在用户同意后通过 PATCH 进行；修改不是定级本身。

## 3. status / report_state 处置映射

| `status` | 含义 | 何时设 |
|:---|:---|:---|
| `pending` | 未研判 | 新 finding 默认 |
| `in_progress` | 正在核查/复现/补证 | 需要继续取证时 |
| `confirmed` | 确认是真实漏洞、尚未修复 | 证据达标且用户确认；或用户明确决定 |
| `resolved` / `fixed` | 已解决 / 已修复 | 团队工作流中已修复的 finding（保留历史证明） |
| `false_positive` | 误报（不是有效漏洞） | 有反证；会使目标证明失效 |
| `ignored` | 有意忽略 | 用户决定不处理；会使目标证明失效 |
| `duplicate` | 重复（配合 `duplicate_of` / finding case） | 已定位规范 finding；会使目标证明失效 |
| `risk_accepted` | 真实漏洞但接受风险 | 用户决定接受；保留历史证明 |

| `report_state` | 含义 |
|:---|:---|
| `none` | 尚未进入报告流程 |
| `submitted` | 已提交报告 |
| `accepted` | 报告被接受 |
| `rejected` | 报告被拒绝 |
| `duplicate` | 报告侧判定重复 |

`report_state` 是工作流阶段，不是安全结论；不要用 `report_state=accepted` 代替 `status=confirmed`。

## 4. 输出模板（研判表）

| finding_id | 名称 | 当前 severity | 证据结论 | 建议 status | 需补证 / 备注 |
|:---|:---|:---|:---|:---|:---|
| 42 | SQL injection on /login | high | 已验证-引文可定位（poe=3, traffic_count=2, verified） | confirmed（待用户确认） | 声明级 server_verified：UNVERIFIED（接口未返回） |

表后附：本轮范围、条数核对、所有 `UNVERIFIED` 项、写操作清单（若执行）、下一步（`pentest-report`）。

## 5. 常见错误

- 把 `status=confirmed` 当成已证明——它只是人工处置。
- 把 `verification_status=verified` 写成「漏洞已证实」——它只说明引文可定位。
- 看到 `traffic_count=0` 就判误报——非 HTTP 场景可能靠日志/命令输出作证；应写「未绑定流量证据」。
- 工具/接口报错后凭印象补字段；应写 `UNVERIFIED` 并说明原因。
- 未经确认批量 PATCH；或把 `report_state` 与 `status` 混为一谈。
- 直接 `DELETE` 或修改 `duplicate_of`、证据绑定来「整理数据」——不属于本 skill 的写范围。
