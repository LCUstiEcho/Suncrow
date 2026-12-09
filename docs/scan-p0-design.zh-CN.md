# 扫描能力 P0 补强设计

> 目标：补齐与 ScopeSentry 差距中影响发现率的四项 —— 子域接管、被动 URL、敏感信息、服务指纹。
> 基线：`d791d2f`。本文只做设计，不含实现。

## 0. 范围

**做**

1. 子域接管检测（takeover）
2. 被动 URL 三源接入（wayback / commoncrawl / alienvault）
3. 敏感信息检测（secrets，含强制脱敏）
4. 服务指纹持久化（product / version / cpe）

**不做**

- 插件市场、任意二进制接入
- 弱口令爆破
- ICP / APP / 小程序采集（P2）
- 页面内容级监控（P1）

## 1. 与现有架构的接缝

扫描面的所有扩展都落在六个位置，新增能力不改变现有数据流：

| 层 | 文件 | 作用 |
|---|---|---|
| 引擎契约 | `scan/engines.go` | 声明 engine / version / binary / inputs / output format |
| 节点执行 | `cmd/suncrow-scan-node/main.go` `engineCommand` | 把 stage 参数翻译成命令行 |
| 输出解析 | `scan/ingest/ingest.go` | 把扫描输出归一成 asset / candidate |
| 镜像 | `Dockerfile.scan-engine` + `docker-compose.yml` build args | 安装并校验二进制 |
| 工作流 | `db/scan_profiles.go` | 内置 stage 组合 |
| 目标扇出 | `db/scan_jobs.go` `scopeTargets` / `inputKindMatches` | 决定某个 stage 拿到哪些目标 |

数据流不变：

```
stage 目标 → work item → 节点容器执行 → 输出文件 → ingest 解析
  → scan_observations（asset / candidate）→ 资产 upsert / 候选入库
```

**关键约束**：`EnsureBuiltinProfiles` 是 insert-only，已部署实例不会因为修改内置定义而更新。
因此新能力一律以**新增内置工作流**的方式发布（如 `web-full`），不改已有内置项。

## 2. P0-1 子域接管

### 决策

复用现有 `nuclei` 引擎，不新增二进制。扫描节点镜像已内置：

- `http/takeovers/`：73 个接管模板
- `dns/detect-dangling-cname.yaml`：悬挂 CNAME 检测

### 设计

新增 stage：

```json
{
  "id": "takeover",
  "stage": "takeover",
  "engine": "nuclei",
  "depends_on": ["websites"],
  "input": "subdomain",
  "batch_size": 100,
  "params": {
    "templates": [
      "/opt/nuclei-templates/http/takeovers/",
      "/opt/nuclei-templates/dns/detect-dangling-cname.yaml"
    ],
    "severity": ["low", "medium", "high", "critical"],
    "rate": 30,
    "candidate_category": "takeover"
  }
}
```

target 选择：`subdomain`。接管只对子域有意义，根域不进入该 stage。

产物：沿用 nuclei → candidate 通道，`asset_key` 为子域，`data.extracted_results` 保留 CNAME。

### 候选分类（需要迁移）

新增 `scan_candidates.category text not null default 'vulnerability'`，取值：
`vulnerability | takeover | secret | exposure`。

节点在 `observationsFromResult` 里从 work item 的 `params.candidate_category` 取值写入，
解析器不需要感知 stage 语义。

### 假阳性控制

- 模板版本随镜像固定，升级走 digest。
- 接管模板普遍带 `Host != ip` 与 body 指纹，命中率高；仍要求候选进入人工/Agent 复核后才转 finding。
- 同一 job 内按 `(template_id, asset_key)` 去重。

### 验收

- 对测试企业跑 `web-full`，能看到 `category=takeover` 的候选。
- 无接管目标的域名不产生候选（零噪声基线）。

## 3. P0-2 被动 URL

### 决策

新增引擎 `urls`，二进制 `gau`（单二进制覆盖 wayback / commoncrawl / OTX / urlscan）。

### 契约

```go
{Engine: "urls", Version: "2.2.4", Binary: "gau",
 Inputs: []string{"domain", "root_domain", "subdomain"},
 OutputFormat: "urls-plain", OutputSuffix: ".txt"}
```

### 新增输入类型 `domain`

`root_domain` 只给根域，`host` 会混入 IP 和 URL，都不合适。新增：

- `ValidStageInput` 增加 `domain`
- `scopeTargets("domain")` = 根域 + 已知子域
- `inputKindMatches("domain")` = `kind in (root_domain, subdomain)`
- 前端 `INPUT_KINDS` 增加 `domain`

### 命令

```bash
gau --subs --threads <threads> --timeout <t> --retries 1 \
    --providers wayback,commoncrawl,otx,urlscan \
    --o /work/output.txt < /work/input.txt
```

参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| `providers` | `wayback,commoncrawl,otx,urlscan` | 数据源 |
| `threads` | 10 | 并发 |
| `timeout` | 30 | 单请求超时（秒） |
| `max_urls` | 2000 | 单 work item 上限 |
| `exclude_static` | true | 过滤图片/字体/css/js.map 等 |
| `emit_assets` | true | false 时只写 fact，不建资产 |

### 解析与过滤

`urls-plain` 解析器：

1. 逐行校验 URL，去掉 userinfo。
2. **作用域过滤**：host 必须等于目标域或以 `.<目标域>` 结尾（在节点侧完成，避免把第三方
   analytics/CDN 域名写进资产）。
3. 静态后缀过滤（默认开启）。
4. 去重后按 `max_urls` 截断，超出部分计入 `Truncated`。
5. 产出 `service` + URL 资产（与 katana 一致），下游 `katana` / `nuclei` 可直接消费。

### 风险

- 历史 URL 量大：靠 `max_urls` + 静态过滤 + 去重控制。
- 外部源不可用：单源失败不阻断，gau 返回已获得的部分结果。

### 验收

- `web-full` 中 `urls` stage 产出可被下游消费的 URL。
- 第三方域名不进入资产表。
- 单 job 新增资产数不超过配置上限。

## 4. P0-3 敏感信息

### 决策（分两步）

**P0**：复用 `nuclei`，使用镜像内 `http/exposures/`（tokens / configs / logs / apis / backups）
加一组自研高置信模板（`/opt/suncrow/templates/secrets/`），并**强制脱敏**。

**P1（可选）**：独立 `secrets` 引擎，支持 PDF/JS 文本提取与大文件分块；
如引入 trufflehog，只允许 `--no-verification`。

不在 P0 引入 trufflehog 的原因：验证型扫描会向第三方发起认证请求，与授权边界冲突，
且镜像体积与依赖显著增加。

### stage

```json
{
  "id": "secrets",
  "stage": "secrets",
  "engine": "nuclei",
  "depends_on": ["crawl"],
  "input": "http_url",
  "batch_size": 50,
  "params": {
    "templates": [
      "/opt/nuclei-templates/http/exposures/tokens/",
      "/opt/nuclei-templates/http/exposures/configs/",
      "/opt/nuclei-templates/http/exposures/logs/",
      "/opt/suncrow/templates/secrets/"
    ],
    "severity": ["medium", "high", "critical"],
    "rate": 25,
    "redact": true,
    "candidate_category": "secret"
  }
}
```

### 脱敏规则（必须）

当前 `addNuclei` 会把 `extracted_results` 原样写入 candidate。敏感信息场景下必须改为：

1. 节点在写观测前，对 `params.redact=true` 的候选执行：
   - `extracted_results`：长度 > 12 时保留前 4 + 后 4，中间替换为 `***`；
     否则整体 `***`；同时存 `sha256[:16]` 供比对。
   - `matched_at`：保留 scheme/host/path，query 值全部替换为 `***`。
2. `data` 中增加 `redacted: true` 标记，UI 与导出据此显示。
3. 禁止把完整 secret 写入 `scan_artifacts` 或 finding 描述。

### 候选分类

`candidate_category=secret`，UI 与 API 可按分类过滤。

### 验收

- 用固定 fixture 跑解析：DB/JSON 中不出现完整密钥（测试断言字符串不包含原值）。
- 命中候选出现在 `category=secret` 下，且带哈希便于去重。

## 5. P0-4 服务指纹

### 现状

`nmap -sV` 的输出已经解析了 `product / version / tunnel / cpe`，但只写进 notable 字符串，
没有落到 service 资产；`UpsertOtherService` 只存 `service_name`。

### 决策

不需要新增二进制：先把已有数据持久化，再评估 fingerprintx。

### 变更

1. 迁移：`assets` 增加
   - `service_product text`
   - `service_version text`
   - `service_cpe text[]`
2. `ingest.Asset` 增加 `ServiceProduct / ServiceVersion / ServiceCPE`；
   `ReadNmapXML` 在生成 service asset 时填充。
3. `UpsertOtherServiceReq` 与 SQL 写入上述字段；`COALESCE` 保留旧值。
4. 资产详情页服务项展示 `product + version`，列表支持按 `service_version` 过滤（P1）。

### 何时再加 fingerprintx

满足以下任一条件再引入：

- nmap `-sV` 在目标上耗时成为瓶颈；
- 需要识别 nmap 不覆盖的协议元数据（如 gRPC、部分 TLS 指纹）。

届时以新引擎 `fingerprintx` + input `service` 接入，并修正
`inputKindMatches("service")`（当前错误地按 URL 判断）。

### 验收

- 对开放端口跑 `port-deep`，资产服务项能看到版本号（如 `nginx 1.24.0`）。
- 重启/重扫不会清空已有字段。

## 6. 工作流

新增两个内置工作流（不改已有定义）：

| 名称 | 阶段 |
|---|---|
| `web-full` | subfinder → httpx → urls → katana → takeover → secrets → nuclei |
| `port-deep` | naabu → nmap（指纹持久化） |

`web-full` 的依赖关系：

```
discovery(subfinder)
  → websites(httpx)
      → urls(gau)        [input: domain]
      → takeover(nuclei) [input: subdomain]
      → crawl(katana)
          → secrets(nuclei)
              → vulnerability(nuclei)
```

默认参数沿用现有默认值，仅 `urls.max_urls`、`secrets.redact`、`takeover.rate` 显式给出。

## 7. 数据模型变更

| 迁移 | 内容 |
|---|---|
| `00xx_scan_candidate_category.sql` | `scan_candidates.category` + 索引 `(job_id, category)` |
| `00xx_service_fingerprint.sql` | `assets.service_product/service_version/service_cpe` |

API：

- `GET /api/scan/jobs/{id}/candidates?category=takeover` 过滤。
- `GET /api/assets` 返回新字段（仅新增，不破坏兼容）。

## 8. 安全与合规

- 被动源查询只发送域名，不发送资产内容。
- 不引入凭据验证型扫描；敏感信息只做本地规则匹配。
- 所有新 stage 仍受目标授权闸门与节点出网策略约束。
- 敏感信息强制脱敏，数据库、日志、导出三处一致。
- 限速：`urls` 10 并发、`secrets` 25 rps、`takeover` 30 rps 起，可按企业策略覆盖。

## 9. 测试计划

**单元**

- `urls-plain`：作用域过滤、静态后缀、去重、截断。
- `secrets` 脱敏：fixture 含 AK/SK、JWT、私钥，断言输出无原文且哈希稳定。
- nmap service 字段解析与 upsert 保留。
- `inputKindMatches("domain")` 边界（IP、URL、根域、子域）。

**数据库**

- candidate category 写入与过滤。
- service 指纹 upsert 的 COALESCE 行为。

**集成**

- 在测试企业（ExampleCorp）跑 `web-full`，断言：
  - `urls` 阶段产出 > 0 且无越界域名；
  - `takeover` 候选存在或为零噪声；
  - `secrets` 候选 `redacted=true`；
  - 服务资产出现 version。

**回归**

- 现有引擎的 work item、ingest、diff 测试不变。

## 10. 交付顺序与工期

| 阶段 | 内容 | 预估 |
|---|---|---|
| W1 | 接管（stage + category 迁移） | 1.5 天 |
| W1 | 服务指纹（迁移 + 解析 + upsert） | 1.5 天 |
| W2 | 被动 URL（engine + 输入类型 + 解析） | 2 天 |
| W2 | 敏感信息（模板 + 脱敏） | 2 天 |
| W2 | `web-full` / `port-deep` + 集成验证 | 1 天 |

合计约 7–8 人日，含一次扫描节点镜像重建与 digest 更新。

## 11. 风险与回滚

| 风险 | 缓解 |
|---|---|
| gau 外部源不稳定 | 单源失败不阻断、超时、缓存本次结果 |
| 历史 URL 量过大 | `max_urls` 上限 + 静态过滤 + 去重 |
| 接管误报 | 模板固定 + 候选人工/Agent 复核 |
| 敏感信息泄漏到日志 | 节点侧脱敏、解析前处理、测试断言 |
| 镜像升级影响现有扫描 | 新引擎独立 spec；旧 engine pack 保留 digest，可回滚 |

## 12. 待确认

以下三项已于 2026-12-09 确认：

1. **被动 URL 源默认开启**（只向 wayback / commoncrawl / OTX / urlscan 发送域名）。
2. **敏感信息不提供“查看原文”**：UI 只展示掩码、哈希与命中位置。
3. **服务版本字段对所有角色可见**。

## 13. 界面落点（不新增一级菜单 / 不新增 Tab）

| 能力 | 落在哪里 | 具体改动 |
|---|---|---|
| 子域接管 | 扫描作业详情 → 「候选」Tab | 候选表增加「分类」徽标 + 顶部筛选（全部 / 漏洞 / 接管 / 敏感信息） |
| 被动 URL | 资产页 → 「服务」Tab + 作业「观测」Tab | 作为 service 资产进入现有列表，不新建页面 |
| 敏感信息 | 扫描作业详情 → 「候选」Tab | 分类筛选 `secret`；数据弹窗只显示掩码与哈希 |
| 服务指纹 | 资产页 → 「服务」Tab / 资产详情侧栏 | 展示 `product + version`，可选按版本筛选 |
| 新工作流 | 扫描 → 「工作流」页 | `web-full` / `port-deep` 作为普通内置模板出现 |

不需要新增侧边栏菜单，也不需要新增 Tab；唯一的结构性新增是候选分类字段与其筛选条。

## 14. 实现状态（2026-12-09）

P0 四项已全部落地：

- 子域接管：新增 `takeover` stage，复用 nuclei 接管模板 + 悬挂 CNAME 模板，候选写入 `category=takeover`。
- 被动 URL：新增 `urls` 引擎（gau 2.2.4）与 `domain` 输入类型；节点侧做作用域、静态后缀、去重与 `max_urls` 截断。
- 敏感信息：`secrets` stage 使用 nuclei exposures + 自研模板；命中值在节点侧掩码并附 `sha256[:16]`，原值不写库、不落原始产物。
- 服务指纹：nmap `-sV` 的 product/version/cpe 持久化到 `assets`，资产页服务行与详情侧栏展示。

配套变更：

- 迁移 `0067_scan_candidate_category.sql`（候选分类 + 索引）、`0068_service_fingerprint.sql`（服务指纹列）。
- 内置工作流 `web-full`、`port-deep`；工作流编辑器同步 `web-full` 预设与 `domain` 输入。
- API `GET /api/scan/jobs/{id}/candidates?category=` 支持分类过滤；作业详情候选 Tab 增加分类徽标与筛选。

验证：

- `go build ./...`、`go test ./scan/... ./db/... ./server/... ./cmd/suncrow-scan-node` 通过。
- 两条迁移在测试库事务中回滚执行，语法与约束校验通过。
- `NEXT_EXPORT=1 next build` 通过。
- 扫描引擎镜像构建通过，镜像内 `gau 2.2.4`、接管 DNS 模板与 4 个自研 secrets 模板存在且 nuclei 校验通过。

后续（P1/P2）进展：页面内容监控、ffuf 自动校准、在线 nuclei 模板、扫描作业通知、
自定义 Web 指纹与 dnsx 子域爆破均已落地。仍待补的是 fingerprintx 级协议指纹提速，
以及依赖外部应用商店/微信接口授权的 APP/小程序自动采集。

兼容性：候选分类与脱敏的控制面兜底从 work item 参数读取，因此旧版节点即使不上报
`category` 也不会把接管/敏感信息记成普通漏洞；但旧节点不会上报 `urls` 引擎，
调度器不会把该类工作租给它。仍建议把远程节点升级到与本地节点同一版本。
