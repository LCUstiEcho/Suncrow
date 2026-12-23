# 侦察结果归一化与导入清单

用法：按 `SKILL.md` 第 2、4 步使用。所有规则都是可复算的确定性规则；无法归类的条目进「归属待定」或「范围外」，不要猜。

## 1. 统一字段

| 字段 | 说明 | 示例（占位） |
|:---|:---|:---|
| type | 与 Suncrow 资产类型对齐：root_domain / subdomain / ip / app / service / endpoint | subdomain |
| value | 规范化后的主值（域名 / IP / URL） | api.example.test |
| host | 主机名（subdomain / service / endpoint 用） | api.example.test |
| port | 端口（service / endpoint 用，无则空） | 443 |
| url | 规范化 URL（endpoint / app 用） | https://api.example.test/v1/items |
| source | 来源工具 + 版本，多来源用逗号分隔 | bbot 2.x |
| first_seen / last_seen | 来源里的时间（RFC3339，或保留原格式并注明） | 2026-12-01 |
| confidence | 来源置信度或人工标注（low / medium / high），没有就空 | medium |
| note | 备注（含被合并的来源） | seen by 2 sources |

## 2. 规范化规则

- **域名**：转小写，去掉末尾的 `.`；IDN 同时记 Unicode 与 punycode 写法并注明采用哪一种。
- **通配符**：`*.example.test` 只作为家族说明，不当作具体资产写入；通配符误匹配（如 `evil-example.test` 被 `example.test` 匹配）必须按边界规则剔除。
- **IP**：用标准写法（IPv6 用压缩形式），记录是否为保留 / 本地 / 内网段。
- **URL**：scheme 与 host 小写，去掉默认端口（http:80 / https:443）、片段（`#`）与无意义尾斜杠差异；保留路径与查询参数键，但清单里不存敏感参数值。
- **端口**：整数；无端口时留空，不要填 0。

## 3. 去重键与合并

| 类型 | 去重键 |
|:---|:---|
| root_domain / subdomain | `type + value` |
| ip | `type + value` |
| service | `type + host + port` |
| app | `type + value`（规范 URL 的 scheme + host + path） |
| endpoint | `type + method + 规范 URL`（method 未知时用 `ANY` 并注明） |

合并来源时保留全部 `source`，`first_seen` 取最早、`last_seen` 取最晚，`note` 追加合并记录。

## 4. 边界过滤

- 在授权内：命中允许的根域 / IP 段 / 端口范围 / 公司归属；否则 → 范围外（记录原因）。
- 看起来像目标公司的常见子域，但根域不在授权列表 → 仍然只能是范围外。
- 保留地址（回环、链路本地、文档示例段等）→ 除非内网授权明确覆盖，否则范围外。
- 明显无效（空值、超长、非法字符）→ 剔除并计入「无效」。

## 5. 结论分类

| 结论 | 判定 | 需要写清的字段 |
|:---|:---|:---|
| 已存在 | 资产库查询命中同一资产 | 命中资产 id、查询参数 |
| 新增候选 | 未命中、在授权范围内、归属明确 | 目标 company_id（或 unassigned）、建议 type |
| 范围外 | 不满足授权范围或边界过滤 | 原因 |
| 归属待定 | 命中多个公司 / 无归属 / quality 异常 / 同名歧义 | 待人工确认的问题 |

## 6. intake 表模板与统计

```markdown
| # | type | value | port | source | 目标 company_id | 命中资产 id | 结论 | 备注 |
|:--|:---|:---|:---|:---|:---|:---|:---|:---|
| 1 | subdomain | api.example.test | | bbot 2.x | 7 | 1234 | 已存在 | 2 个来源 |
| 2 | subdomain | new.example.test | | bbot 2.x | 7 | | 新增候选 | |
| 3 | ip | 192.0.2.10 | | scopesentry 导出 | 7 | | 新增候选 | 端口待测 |
| 4 | subdomain | other.example.test | | 手工 | — | | 范围外 | 不在授权根域 |
```

统计行（必须可复算）：输入 N 条 → 去重后 M 条 → 已存在 a / 新增候选 b / 范围外 c / 归属待定 d（a + b + c + d = M）；另计无效 e 条并列出原因分布。
