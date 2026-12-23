# 离线复核与修复记录（recon-asset-intake）

`scripts/normalize_assets.py` 只读取本地资产清单，做规范化、去重与范围标注，不做 DNS 解析、不发请求、
不写任何文件。它把「范围外资产」与「URL 内含凭据」作为高优先级候选提示出来。

## 1. 运行方式

```bash
python skills/recon-asset-intake/scripts/normalize_assets.py --input assets.txt
python skills/recon-asset-intake/scripts/normalize_assets.py --input ./exports --scope scope.txt --json --fail-on high
```

输入格式：TXT / CSV（第一列）/ JSON 列表 / JSONL；条目可以是 URL、域名、`*.example.com` 通配、IP、`ip:port`、CIDR。
`--scope` 文件每行一个域名（`example.com` 覆盖自身及子域；`*.example.com` 只覆盖子域）、CIDR 或 URL 主机。

退出码：`0` 正常；`1` 存在达到 `--fail-on` 的候选；`2` 用法错误或输入不可读 / 不可解析。
输出只是规范化结果与候选，不改变原始清单。

## 2. 规则表

| 规则 | 默认级别 | 含义 | 复核方式 |
|:---|:---|:---|:---|
| `REC-INVALID` | low | 无法识别为 URL / 域名 / 通配 / IP / CIDR | 人工查看原始行，确认是否笔误或格式不支持 |
| `REC-CREDENTIALS` | high | URL 带 userinfo（`user:pass@host`） | 旋转凭据；输出已剥离 userinfo，不要把原始值写进报告 |
| `REC-OUT-OF-SCOPE` | high | 资产不在 `--scope` 覆盖范围内 | 从清单剔除或先取得书面授权范围变更 |

## 3. 规范化口径

- 域名、通配、URL 主机统一小写并去掉末尾点；URL 去掉 fragment，主机为默认端口时省略端口。
- `ip:port` 归一为 `ip:port`；纯 IP 与 CIDR 用标准压缩形式（如 `10.0.0.0/24`、`2001:db8::/32`）。
- 去重键为 `类型:规范化值`；重复条目只计 `duplicates`，不再输出。
- 未提供 `--scope` 时所有资产标记为 `unscoped`，不产生范围外候选。

## 4. 修复与回归

1. 修正 `REC-INVALID` 行、移除或重新授权 `REC-OUT-OF-SCOPE` 资产、轮换泄漏在 URL 中的凭据。
2. 重跑脚本确认候选消失，再把输出交给 `references/normalization-and-intake.md` 的 intake 表字段与
   `references/suncrow-asset-intake.md` 的写入边界；本脚本不调用 Suncrow 写接口。
