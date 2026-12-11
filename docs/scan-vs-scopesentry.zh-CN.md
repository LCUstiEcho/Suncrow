# Suncrow 与 ScopeSentry 扫描能力对照

> 核对基线：Suncrow `d791d2f`（2026-12-09），ScopeSentry `main`（当日浅克隆，扫描端为
> `ScopeSentry-Scan`，服务端 Python/FastAPI + MongoDB/Redis，扫描端 Go）。
> 结论只针对「扫描与资产发现」这一层，不比较 Agent、流量取证与漏洞闭环。

## 1. 一句话结论

- **ScopeSentry 是更宽的扫描器**：插件化、侦察面覆盖更全（接管、敏感信息、被动 URL、
  ICP/APP/小程序、页面监控、自定义指纹、POC 导入）。
- **Suncrow 是更深的平台**：扫描结果能进资产图谱、被 Agent 消费、与流量证据和漏洞闭环打通，
  并有授权闸门、出网审计、任务级差异。
- 当前最该补的不是「再装几个工具」，而是 **接管检测、被动 URL 源、敏感信息、服务指纹**
  这四类会直接改变发现率的短板。

## 2. 形态差异

| 维度 | Suncrow | ScopeSentry |
|---|---|---|
| 定位 | Agent 原生渗透平台，扫描是工具之一 | 分布式资产测绘与漏洞扫描平台 |
| 扫描引擎 | 固定 11 个，强类型契约（无 shell） | 插件化，任意二进制/脚本可接入 |
| 编排 | DAG 工作流（stage + depends_on + input + batch） | 固定模块流水线 + 每模块插件开关与参数 |
| 节点 | PostgreSQL 租约、标签、优先级、排空/维护、出网模式 | MongoDB/Redis 队列、节点模块配置、最大任务数 |
| 数据 | 资产图谱（来源、质量、多源归一）+ 观测/候选/产物 | 项目/资产分组 + 各类型资产集合 |
| 扩展 | 自定义工具（command/script/http）给 Agent 用 | 插件市场 + 上传插件给扫描器用 |

## 3. 能力矩阵

图例：✅ 有；🟡 部分/较弱；— 无。

| 能力 | Suncrow | ScopeSentry | 说明 |
|---|---|---|---|
| 子域名枚举 | ✅ subfinder + dnsx 字典爆破 | ✅ subfinder + ksubdomain | dnsx 默认开启自动泛解析过滤，并可指定字典、解析器、并发与限速 |
| 被动源 Provider 配置 | ✅ subfinder `-pc` + 密封密钥按节点下发 | ✅ 配置文件 / 插件 | 面板只回显 provider 名与密钥数量；支持 28 个官方 provider，YAML 加密存储 |
| 被动 URL / 历史数据 | ✅ gau（wayback/commoncrawl/OTX/urlscan） | ✅ wayback、commoncrawl、alienvault | 作用域/静态后缀/去重/上限在节点侧完成 |
| 子域接管检测 | ✅ nuclei 接管模板 + 悬挂 CNAME | ✅ 独立模块 | 候选分类 `takeover`，不进 finding |
| 端口扫描 | ✅ naabu | ✅ rustscan | 对方更快，我们靠 naabu + nmap |
| 服务/协议指纹 | ✅ nmap `-sV` + fingerprintx + product/version/CPE 持久化 | ✅ fingerprintx | 两条路径：`service-fast` 用 fingerprintx 提速，`port-deep` 用 nmap 深挖 |
| CDN 跳过 | 🟡 naabu `skip_cdn` 参数 | ✅ 独立 skipcdn 模块 | 我们只有端口阶段的粗粒度开关 |
| HTTP 探测/截图 | ✅ httpx（含截图） | ✅ httpx（含截图） | 持平 |
| Web 爬虫 | ✅ katana + rad（Chromium）+ headless JS/XHR/表单提取 | ✅ katana + rad | 持平；rad 文本输出只保留方法与 URL，响应体不出容器 |
| 目录扫描 | ✅ ffuf（默认 `-ac` 自动校准 + 可选递归） | ✅ sentrydir | 内置 `web-dir` 预设；泛解析/软 404 由自动校准过滤 |
| 漏洞扫描 | ✅ nuclei（内置模板 + 在线 `template_urls`/`workflow_urls`） | ✅ nuclei + POC 导入 | 在线模板无需重建镜像；管理页仍可后续增强 |
| 敏感信息泄露 | ✅ nuclei exposures + 自研模板 + trufflehog（文件/JS/PDF） | ✅ 正则 + trufflehog（含 PDF） | 密钥原文在节点侧即哈希/掩码，默认关闭验证调用；nuclei 覆盖 Web 面，trufflehog 覆盖下载体 |
| 页面监控/内容差异 | ✅ 页面监控（快照 diff + 变化通知） | ✅ 页面监控 | 抓取前强制校验企业 scope，只允许授权范围内的 HTTP(S) 目标 |
| 自定义 Web 指纹 | ✅ 规则表 + 管理页 | ✅ 指纹规则管理 | 可匹配标题/Web 服务器/技术栈/URL/favicon mmh3，入库时生效 |
| Web 资产识别 | ✅ httpx + favicon + icon | ✅ webfingerprint | 持平，路线不同 |
| ICP 自动收集 | 🟡 仅字段，靠导入/Agent | ✅ 自动收集 | 缺数据源 |
| APP 自动收集 | 🟡 仅资产类型与字段 | ✅ 自动收集 | 缺数据源 |
| 小程序自动收集 | — | ✅ 自动收集 | 缺失 |
| 多节点 | ✅ | ✅ | 我们的租约/排空/出网控制更细 |
| 定时任务 | ✅ cron + interval | ✅ cron + interval | 持平 |
| 任务去重/忽略 | ✅ 作业级排除规则 + 已知资产跳过 | ✅ 任务级 duplicates/ignore | 跨任务 finding 级去重仍可增强 |
| 扫描差异 | ✅ 作业间资产 diff | 🟡 以资产变化为主 | 我们更强 |
| 结果导入 | ✅ 扫描产物导入 + FOFA 同步 | 🟡 以平台内采集为主 | 我们更强 |
| 资产多源归一 | ✅ source_count / primary_source / quality | 🟡 以集合去重为主 | 我们更强 |
| 通知 | ✅ 漏洞事件 + 扫描作业终态 + 页面变化 + 节点离线 + 额度告警 | ✅ 任务 webhook | 作业完成与页面变化通知默认关闭，按渠道 opt-in |
| 数据导出 | ✅ | ✅ | 持平 |
| 弱口令爆破 | — | —（其 README 仍列为 To Do） | 双方都没有 |
| Agent/LLM 消费结果 | ✅ 原生 | —（仅提供 MCP 接口给外部 Agent） | 我们的核心差异 |
| 授权/出网/审计闸门 | ✅ | — | 我们的核心差异 |

## 4. 我们的优势

1. **结果可用**：扫描产物直接进资产图谱，带来源、质量、多源归一，Agent 可直接查询与跟进。
2. **闭环**：资产 → 漏洞 → 流量证据 → 复测，ScopeSentry 到漏洞列表为止。
3. **安全边界**：目标授权闸门、按任务出网策略与审计，适合受控红队流程。
4. **可编排**：DAG 工作流、节点放置、排空/维护、跨作业 diff。
5. **外部数据接入**：FOFA 同步、扫描产物导入，能把外部资产并进同一张图。

## 5. 主要差距（按影响排序）

### P0：直接影响发现率

P0 四项已于 2026-12-09 落地，实现与验证记录见
`docs/scan-p0-design.zh-CN.md` §14：

1. **子域接管** ✅：`takeover` stage，候选分类 `takeover`。
2. **被动 URL 源** ✅：`urls` stage（gau 2.2.4），输入类型 `domain`。
3. **敏感信息** ✅：`secrets` stage，节点侧强制脱敏，不落原文与原始产物。
4. **服务指纹** ✅：nmap product/version/CPE 写入 `assets` 并在资产页展示。

### P1：影响扫描质量与运维

5. **目录扫描** ✅：ffuf 默认开启自动校准（`-ac`，可用 `-acc` 指定校准串），
   支持 `recursion` / `recursion_depth` / `recursion_strategy`；新增内置
   `web-dir` 预设。
6. **POC/模板管理** ✅：`/scan/content` 管理页支持上传不可变的字典与单文件
   nuclei 模板（2 MiB 上限，SHA-256 校验，引用中的内容禁止删除）。工作流通过
   `wordlist_content_id`（ffuf/dnsx）和 `template_content_ids`（nuclei）引用；
   领取作业的节点按需下载并缓存，无需重建镜像或共享卷。nuclei stage 仍支持
   `template_urls` / `workflow_urls`（`-turl` / `-wurl`）直接引用在线 POC。
7. **扫描完成通知** ✅：`scan_job_finished` 事件接入作业状态机终态
   （completed/partial/failed），消息含企业、资产/候选数量与耗时；渠道需开启
   “扫描作业完成通知”开关（实时模式）。
8. **自定义指纹** ✅：`web_fingerprint_rules` + `/scan/fingerprints` 管理页；
   支持 title / webserver / technology / url / favicon 字段，contains /
   equals / prefix / regex 匹配，扫描结果入库时自动补充技术标签。
9. **页面监控** ✅：`page_monitors` + `/scan/page-monitors` 管理页；保存当前与
   上一份归一化文本快照，按 5–10080 分钟周期调度，支持手动立即检查与页面变化
   通知。抓取前重新校验企业 scope，URL 主机必须命中 domain / IP / CIDR 规则；
   单次响应上限 512 KiB，不跟随跨主机重定向，不使用系统代理。

补充已落地：扫描作业支持 `options.exclude_patterns`（大小写不敏感子串）与
`options.exclude_known_assets`（跳过目标企业资产库中已存在的目标），创建作业
弹窗可直接配置；该过滤在每个 stage 生成输入时执行。

Web 爬取已支持 `katana` 的 headless、JS 端点解析（`-jc`）、XHR 提取、表单提取、
已知文件与扩展名过滤；新增内置 `web-spa`（headless）和 `web-api`（JS/XHR +
可选 nuclei DAST）工作流。nuclei 同时支持可选的 `dast` 与 headless 模板参数。

### P2：扩展性

10. **爆破式子域枚举** ✅：新增 `dnsx 1.3.1` 引擎与内置
    `subdomains.txt` 字典；节点默认使用 `-auto-wildcard`，支持按阶段覆盖
    `wordlist` / `resolvers` / `threads` / `rate` / `retries`。新增
    `subdomain-bruteforce` 与 `domain-full-discovery` 两个内置工作流。
11. **ICP / APP / 小程序自动收集**：ICP 已随 FOFA 同步落库，并参与企业
    scope 归属；APP / 小程序目前仍以资产模型与导入为主。自动采集依赖应用商店
    或微信侧接口与授权，暂不把未经验证的第三方抓取逻辑塞进控制面。
12. **插件体系**：继续坚持固定、强类型引擎契约；短期通过「自定义工具 + MCP」
    扩展，长期只评估可签名、带出网策略的声明式 stage，不引入任意 shell 插件。

## 6. 建议路线

**第一阶段（扫描面补强，1–2 个迭代）**

- 新增 `takeover` 检测：独立 stage，输入 `subdomain`，内置接管指纹库，产出 candidate。
- 新增 `passive-urls` 引擎：wayback / commoncrawl / alienvault 三源合并去重，输出 URL。
- 新增 `secrets` stage：trufflehog + 高置信正则，输入 `http_url`/`url`。
- 引入 fingerprintx 或在 nmap 阶段补充协议指纹解析。

**第二阶段（质量与运维）**

- 给 ffuf 阶段补 `-ac` 自动校准、动态内容对比、递归参数。
- nuclei 模板目录改为可挂载/可上传，节点启动时拉取版本。
- `notification_channels` 增加 `scan.job.finished` 事件。
- 指纹规则表 + 管理页（技术栈、favicon、header、body 规则）。

**第三阶段（扩展性）**

- 任务级 ignore/duplicates 策略。
- ICP/APP/小程序数据源接入（先做 ICP，成本最低）。
- 评估插件协议：优先「声明式 stage 扩展」而不是任意 shell。

## 7. 不建议照搬

- **插件市场式的任意二进制接入**：与当前的授权闸门、出网审计、强类型契约冲突，
  会削弱可审计性。若要做，应限定为「声明式、可签名、带出网策略」的扩展。
- **固定模块流水线**：我们的 DAG 工作流更灵活，不应退回固定顺序。

## 8. 复验依据

- Suncrow：`scan/engines.go`、`db/scan_profiles.go`、`db/scan_jobs.go`、`docs/tool-inventory.zh-CN.md`。
- ScopeSentry：`ScopeSentry-Scan/modules/*`（subdomainscan、portscan、portfingerprint、
  dirscan、urlscan、urlsecurity、vulnerabilityscan、subdomainsecurity、customplugin）、
  `ScopeSentry/internal/models/*`、`internal/scheduler/scheduler.go`、`README_CN.md`。
