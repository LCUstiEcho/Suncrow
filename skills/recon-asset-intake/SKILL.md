---
name: recon-asset-intake
description: >
  Turn raw reconnaissance output (subdomains, IPs, services, endpoints, cloud or intranet resources) into a
  normalized, deduplicated, scope-checked intake list, then map it onto Suncrow's asset library and tasks
  when Suncrow is available. Read-only Suncrow MCP asset tools first; any create / tag / archive call needs
  explicit operator approval. Use when asked to import scanner results, reconcile them against known assets,
  or prepare a task's asset scope. Not for running the scans themselves (use bbot-recon or api-recon) and
  not for judging vulnerabilities (use vuln-triage).
---

# 侦察结果导入（recon asset intake）

把 bbot、ScopeSentry、子域枚举、端口 / 服务清单、手工记录等侦察输出，整理成一份**范围已核对、已去重、字段统一**的资产导入清单；有 Suncrow 时再对照它的资产库与任务，给出「已存在 / 新增候选 / 范围外 / 归属待定」四类结论。
本 skill 只做归一化、核对与导入计划：**不执行扫描**，**不研判漏洞**。

## 与相邻 skill 的分工

- `bbot-recon`、`api-recon`：负责实际侦察与端点发现；本 skill 消费它们的输出（导出的 JSON / CSV / 文本），不重复实现扫描。
- `scopesentry`：ScopeSentry 扫描平台的任务与资产管理；导出结果后可交给本 skill 归一化，再对照 Suncrow 资产库。
- `vuln-triage`：导入完成后发现的漏洞证据仍走研判流程；本 skill 不判断漏洞真伪与级别。
- `suncrow-scan-ops`：Suncrow 的部署、节点与排障；本 skill 只在已可用的 Suncrow 上做只读查询与（经批准的）导入。

## 授权与数据边界

- 只处理**授权范围内**的资产：确认 company / 根域 / IP 段 / 端口范围 / 时间窗与排除项；越界条目单独列出并剔除，不尝试验证其归属。
- 不把真实客户资产清单、扫描结果原文、凭据或内部 IP 写进仓库或公开渠道；输出只保留被允许的脱敏字段与可复算统计。
- **默认只读**：Suncrow 的资产类 MCP 工具均为只读；新建资产、打标签、归档等写操作必须由操作员明确确认，且先给出导入计划。

## Workflow

1. **确认范围与输入**
   - 记录授权：company / 根域 / IP 段 / 排除项 / 环境（外网、内网、云）/ 时间窗 / 操作员。
   - 收齐输入：来源工具与版本、导出时间、字段清单；多来源时分别保留来源标签（`source`）。

2. **归一化**（字段映射、去重与边界规则见 [`references/normalization-and-intake.md`](references/normalization-and-intake.md)）
   - 统一字段：`type`（`root_domain` / `subdomain` / `ip` / `app` / `service` / `endpoint`，与 Suncrow 资产类型对齐）、`value`、`host`、`port`、`url`、`source`、`first_seen`、`last_seen`、`confidence`、`note`。
   - 规范取值：域名小写去尾点、IP 用标准写法、URL 去默认端口与片段；按「类型 + 值（+ 端口 / 方法 / URL）」去重并合并来源。
   - 边界过滤：剔除授权范围外、通配符误匹配（如 `evil-example.test` 被 `example.test` 匹配）、保留 / 本地地址（除非内网授权明确覆盖）与明显无效值；被剔除条目保留计数与原因。

3. **对照已有资产库（Suncrow 可用时，只读）**（工具参数与基线见 [`references/suncrow-asset-intake.md`](references/suncrow-asset-intake.md)）
   - `suncrow_list_companies` 找 `company_id` → `suncrow_search_assets`（至少给 `dsl` / `company_id` / `task_id` / `type` 之一；无条件全表查询会被拒绝）→ 需要细节时 `suncrow_get_asset_context`（最多 20 个）或 `suncrow_get_asset_family`。
   - 也可用只读 REST：`GET /api/assets`（`type`、`dsl`、`company_id`、`task_id`、`unassigned`、`quality` 等）与 `GET /api/assets/export?format=json`。
   - 每条归一化条目归类：**已存在**（命中资产 id）、**新增候选**、**范围外**、**归属待定**（多公司 / 无 `company_id` / 质量标记异常 / 同名歧义）。

4. **产出导入计划（不落库）**
   - 生成 intake 表：`type`、`value`、`source`、目标 `company_id`（或 `unassigned`）、命中已有资产 id、结论、需人工确认的问题。
   - 给出统计：输入条数、去重后条数、各类型数量、四类结论各多少、剔除原因分布；数字必须能从清单复算。
   - 需要进入某个任务的资产范围时，写出建议的任务绑定与优先级依据（暴露面、业务关键度），由操作员决定。

5. **写入（仅经操作员明确批准，可选）**
   - 新建资产 / 打标签 / 归档 / 绑定任务都是写操作；先展示第 4 步计划并取得确认，再按主仓当前代码的接口执行（不凭记忆写端点）。
   - 写入后**回读核对**：按 `company_id` / `task_id` / `dsl` 重新查询，抽查新增条数与抽样条目；不一致就报告差异，不假设成功。
   - 更稳妥的路径是导出 CSV / JSON 由操作员在 Suncrow 控制台导入；本 skill 不绕过审批。

6. **交接**
   - 新增资产面 → `bbot-recon`（继续扫描）或 `api-recon`（端点与参数面）；发现漏洞 → `vuln-triage`；任务范围由操作员确认后再驱动后续扫描。

## Evidence and Uncertainty

- 结论可回溯：来源文件 / 工具与版本 / 导出时间，Suncrow 查询参数与返回的资产 id / 字段；规则性结论写清规则（如「根域不在授权列表」）。
- 区分 `已确认（证据: …）`（有查询返回或导出字段）与 `假设（待验证）`（如「看起来属于同一公司但没有 company 记录」）；无法核实写 `UNVERIFIED`，缺来源写 `UNABLE TO CITE`。
- 计数以脚本或逐行复核为准：给出输入条数、去重后条数与各类结论数，确保可相加复算。
- 不编造资产 id、`company_id`、`task_id`、扫描结果或置信度；不把「没查到」写成「不存在」。

## Verification

- [ ] 授权范围、排除项、时间窗、操作员已记录；输出中没有范围外资产被当作有效条目。
- [ ] 归一化规则（大小写、尾点、IP 写法、URL 规范化、去重键）已应用，并给出前后数量。
- [ ] 每条结论属于四类之一；「已存在」带 Suncrow 资产 id，「新增候选」带来源与目标 company / unassigned。
- [ ] 统计数字可由 intake 表复算；被剔除原因有分布。
- [ ] 没有未经确认的写操作；若执行了写入，已回读核对并记录差异。
- [ ] 输出不含真实凭据或未脱敏客户数据。

## 可执行检查（离线脚本）

[`scripts/normalize_assets.py`](scripts/normalize_assets.py) 是本 skill 自带的只读、离线脚本：只读取**本地**资产清单（每行一个 URL / 域名 / 通配符 / IP / CIDR），做归一化、去重与授权范围核对，并标记 URL 中的凭据；不执行扫描、不查询 Suncrow、不访问网络、不修改输入。

```bash
python skills/recon-asset-intake/scripts/normalize_assets.py --input assets.txt --scope scope.txt
python skills/recon-asset-intake/scripts/normalize_assets.py --input ./exports --scope scope.txt --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果；`--scope` 指定授权范围文件（每行一个域名、`*.domain`、CIDR 或 URL host）。
- 输出只是**启发式候选**（`REC-OUT-OF-SCOPE` 需要人工确认授权边界，`REC-CREDENTIALS` 会剥离凭据并标记），落库前仍须走第 4–5 步的人工确认；单元测试 `tests/test_normalize_assets.py` 在仓库夹具上离线实跑通过，**未在真实资产 / 真实 Suncrow 实跑**。

## References

- [`references/normalization-and-intake.md`](references/normalization-and-intake.md) — 字段映射、去重键、边界过滤、结论分类与 intake 表模板。
- [`references/suncrow-asset-intake.md`](references/suncrow-asset-intake.md) — 「Suncrow 模式」：只读资产 MCP / REST 的参数、写入边界与基线 commit。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 离线脚本的规则表、候选复核方式与回归步骤。

## 维护信息

- 可执行层：`scripts/normalize_assets.py` 自研离线只读脚本；单元测试 `tests/test_normalize_assets.py` 在仓库夹具上实跑通过，**未在真实资产 / 真实环境实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（Suncrow 优先的数据源）；没有 Suncrow 时输出同样格式的 intake 表交给操作员手工导入。
- Suncrow 基线：主仓 commit `ad52a438`（2026-12-22）静态核对 `server/mcp_server.go`、`server/assets.go`、`server/asset_families.go`；**未实跑验证**。
- 来源：自研；选题方向参考 A / B 上游（仅思路，reference only, no text copied）。
