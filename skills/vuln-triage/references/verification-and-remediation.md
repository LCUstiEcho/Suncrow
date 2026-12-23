# 离线复核与修复记录（vuln-triage）

本文件说明 `scripts/triage_findings.py` 的定位、候选规则与复核方式。脚本只读取**本地导出的**
findings JSON / JSONL，不连接 Suncrow、不写 finding 状态、不访问网络。

## 1. 运行方式

```bash
python skills/vuln-triage/scripts/triage_findings.py --findings path/to/findings.json
python skills/vuln-triage/scripts/triage_findings.py --findings ./exports --json --fail-on high
```

退出码：`0` 正常（无发现达到阈值）；`1` 存在达到 `--fail-on` 阈值的候选；`2` 用法错误或输入不可读 / 不可解析。
输出为**启发式候选**，不自动改变任何 finding 的状态或严重度。

## 2. 规则表

| 规则 | 默认级别 | 含义 | 人工确认要点 |
|:---|:---|:---|:---|
| `TR-SCHEMA-ID` | medium | 缺少 id / title / severity | 导出器是否用了别的字段名；不要凭空补 id |
| `TR-SCHEMA-ASSET` | low | 缺少 asset / target | 是否在描述或标题里给出了资产 |
| `TR-SEV-INVALID` | medium | 严重度不在五级词表内 | 对照 `references/triage-rubric.md` 的定级口径 |
| `TR-STATUS-UNKNOWN` | info | 状态词不在已知集合 | 确认导出系统的状态枚举 |
| `TR-DUP-ID` | medium | 同一 id 出现多次 | 是否合并导出或分页重复 |
| `TR-DUP-TITLE` | medium | 同资产 + 同标题 | 是否同一问题的重复上报 |
| `TR-EVIDENCE-MISSING` | high | 声称 confirmed / verified 但没有证据文本 | 回查 PoE 记录；没有证据就降级为待验证 |
| `TR-CVSS-INVALID` | low | CVSS 不是 0–10 的数字 | 修正字段或改为空 |
| `TR-CVSS-MISMATCH` | low | 严重度标签与 CVSS 分段不一致 | 按评分口径统一，或说明为何偏离 |

字段别名与状态集合见脚本顶部常量与 `--help`；`--list-rules` 会打印上表。

## 3. 证据分级与处置

- `已确认（证据: …）`：有可复现证据（请求/响应、命令输出、PoE 记录引用）。仅有断言不算。
- `假设（待验证）`：字段缺失或只有标题；保留在队列中等待补证。
- `UNVERIFIED`：无法取得证据时的显式标记，不写成 confirmed。
- 脚本报出的 `TR-EVIDENCE-MISSING` 只是「需要回查」，不是自动降级；回查后再决定状态。

## 4. 修复与回归

1. 按候选逐条补证或改字段，再重跑脚本核对同一规则不再出现。
2. 去重时保留证据最完整的一条，其余标记为 `duplicate` 并写回原 id 的关联。
3. 把「证据缺失却标 confirmed」作为流程缺陷记录，修复导出器或研判流程，而不是只改标签。
