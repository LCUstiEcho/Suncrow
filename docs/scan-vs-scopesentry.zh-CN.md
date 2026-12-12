# Suncrow 与 ScopeSentry 扫描能力对照

> 核对基线：Suncrow `1d46d1e9`（2026-12-12，`main` = `origin/main`，并包含本轮采集面增量）；
> ScopeSentry `d770b7a`
> （2026-10-11，server `1.9.4`）与 `ScopeSentry-Scan cf9a46e`（2026-06-10，scan `1.9.1`）。
> 范围：只比较扫描与资产发现，不比较 Agent、流量取证、漏洞复核和报告。
>
> 说明：ScopeSentry 当前主仓库控制面代码是 Go + Gin + MongoDB/Redis，README_CN 仍保留
> 旧的 Python/FastAPI 描述；本文以代码、模块和实际接口为准。

## 1. 一句话结论

- **ScopeSentry 仍然更“宽”**：17 个内置插件 + 插件市场、约 8.9 万行内置指纹规则、
  POC zip 批量导入、APP/小程序资产模型，以及 ksubdomain / rustscan 这类偏速度的扫描器。
- **Suncrow 已经更“深”**：12 个强类型引擎、21 条 DAG 工作流、资产图谱与多源归一、
  作业间差异和历史、候选与 finding 去重、AI 原生消费、授权/出网/审计、节点生命周期，
  以及 active-passive 控制面。
- **对“资产给 Agent 分析”这个目标，差距已经不是缺引擎**，而是采集广度、规则库规模和
  大规模速度。wildcard/IDN、企业/ICP/APP 目标解析、指纹/POC/字典包导入、指纹来源与
  许可证、观测分页/导出、CDN 预检、WAF challenge/anycast-likely 识别、原生子域接管候选证据、声明式采集插件和只读 MCP Server 均已落地；下一阶段
  重点是继续扩大内置指纹库、补齐授权商店覆盖和大规模扫描速度。

部署版本以 `git log -1`、`/api/health` 和节点上报版本为准；不要把本文的代码基线当成
某台机器的部署证明。

## 2. 形态差异

| 维度 | Suncrow | ScopeSentry |
|---|---|---|
| 定位 | Agent 原生渗透平台，扫描是资产生产工具之一 | 分布式资产测绘与漏洞扫描平台 |
| 扫描执行 | 12 个固定引擎，按工作项启动隔离引擎容器 | 13 个主链模块 + PassiveScan/CustomPlugin，插件在节点进程内运行 |
| 编排 | Stage/Step DAG，支持依赖、批大小、并行分支和按工作项重试 | 固定模块顺序，每个模块选择插件和参数 |
| 扩展 | 强类型引擎契约；Agent 自定义工具；声明式可签名 HTTP JSON 采集插件和管理页 | 17 个内置插件 + 插件市场 + 自定义插件 |
| 节点 | PostgreSQL 租约、标签、出口、优先级、排空/维护、版本漂移和资源调度 | MongoDB/Redis 队列、节点模块配置、最大任务数 |
| 数据 | PostgreSQL：资产、观测、候选、artifact、finding、证据 | MongoDB：按结果类型分集合 |
| 资产模型 | 6 类归一资产 + provenance + 质量 + 资产族 | 10+ 类结果集合 + 项目/资产分组 |
| AI | 原生 Planner/Worker/Main Agent，扫描结果直接进证据链；只读 MCP Server（11 个工具）供外部 Agent 查询 | MCP server（17 个工具）供外部 Agent 查询和创建任务 |
| 安全边界 | 作业级 scope 快照、Egress 强制、镜像 digest、无 shell 引擎 | 用户/项目权限为主；公开代码中未见同级的按作业出网强制 |

## 3. 能力矩阵

图例：✅ 有；🟡 部分/较弱；— 无。

### 3.1 目标与发现

| 能力 | Suncrow | ScopeSentry | 判断 |
|---|---|---|---|
| 目标解析 | ✅ domain / subdomain / IP / CIDR / URL / wildcard / IDN（Unicode → punycode）；企业资产库/ICP/APP 网络目标自动解析；资产库选资产 | ✅ domain / URL / IP / CIDR / wildcard / IDN；`CMP:` / `ICP:` / `APP:` 前缀 | 网络目标已对等；APP 映射质量取决于导入的关联目标 |
| 子域枚举 | ✅ subfinder 2.6.6 + dnsx 1.3.1 字典爆破，自动泛解析过滤 | ✅ subfinder + ksubdomain | 对等；ksubdomain 大规模更快 |
| 被动 URL | ✅ gau 2.2.4，合并 wayback / commoncrawl / OTX / urlscan | ✅ wayback，聚合 Wayback / AlienVault / Common Crawl | Suncrow 源更多 |
| Web 爬虫 | ✅ katana 1.1.2 + rad 1.0（Chromium） | ✅ katana + rad | 对等 |
| 子域接管 | ✅ nuclei takeover 模板 + CNAME 链、托管商指纹和 NXDOMAIN/NODATA 候选证据 | ✅ 专用 SubdomainTakeover 插件 | 已对等；Suncrow 保留原始 DNS 证据并交给 Agent/人工复核 |
| 外部资产源 | ✅ FOFA、Hunter、App Store、ICP、ScopeSentry、流量导入、扫描结果导入 | 🟡 以平台内采集和插件为主 | Suncrow 连接器更多 |
| APP / 小程序 | 🟡 Apple iTunes 内置；运营方授权的 HTTP JSON 商店适配器；Android / 小程序 / HarmonyOS 可手工导入 | ✅ app / mp 模型和页面；README 标注自动收集 | 采集框架已补齐；Suncrow 不抓取未授权商店，覆盖取决于授权接口 |

### 3.2 端口与服务

| 能力 | Suncrow | ScopeSentry | 判断 |
|---|---|---|---|
| 端口扫描 | ✅ naabu 2.3.5 + nmap 7.95 | ✅ rustscan | 对等；rustscan 更快 |
| 服务/协议指纹 | ✅ fingerprintx 1.1.19 + nmap `-sV` + product/version/CPE | ✅ fingerprintx | 对等；Suncrow 有快速和深度两条路径 |
| CDN / WAF 预处理 | ✅ naabu 前通过 CNAME 预检；httpx/fingerprintx 响应头进一步识别 CDN/WAF、challenge 和 anycast-likely | ✅ SkipCdn 插件主动判定 | 端口前预检与响应头边缘指纹已对等；额外保留触发信号和证据 |
| IPv6 / UDP | ✅ IPv4/IPv6 分组、`-6` / `-iv 6`、nmap UDP、`udp-surface` | 🟡 rustscan 以 TCP 为主 | Suncrow 更强 |

### 3.3 Web 与内容

| 能力 | Suncrow | ScopeSentry | 判断 |
|---|---|---|---|
| HTTP 测绘/截图 | ✅ httpx 全字段 + 自动截图补全 | ✅ httpx + screenshot | 对等；Suncrow 自动补全更强 |
| Web 指纹 | 🟡 httpx 技术栈 + 自定义规则表 | ✅ WebFingerprint + 大内置指纹库 | ScopeSentry 规则生态明显更强 |
| 目录扫描 | ✅ ffuf 2.3.0，`-ac` 自动校准、递归、字典内容 | ✅ SentryDir + 字典 | 对等 |
| 漏洞扫描 | ✅ nuclei 3.3.7，模板/在线 URL/DAST/headless | ✅ nuclei + POC 导入 | 对等 |
| POC/模板管理 | ✅ 单文件或 zip 批量导入 nuclei 模板/字典/Web 指纹 JSON（包名@版本、幂等、条目/解压上限）+ 在线 `template_urls` / `workflow_urls` | ✅ POC zip 批量导入、POC 列表 | 导入能力已补齐；内置规则库规模仍小于 ScopeSentry |
| 敏感信息 | ✅ nuclei exposures + 自研模板 + trufflehog（文件/JS/PDF），节点侧掩码 | ✅ sensitive 正则 + trufflehog（含 PDF） | 对等；Suncrow 安全处理更严 |
| 页面监控 | ✅ page_monitors + 快照 diff + 变化通知 | ✅ PageMonitoring | 对等 |
| 被动扫描钩子 | ✅ `0099_asset_ingest_hooks.sql`：新资产异步 webhook outbox，按类型/企业过滤、签名、重试和投递记录 | ✅ PassiveScan 旁路插件 | Suncrow 以 webhook/collector 解耦，扫描主链路不被阻塞 |

### 3.4 资产与结果

| 能力 | Suncrow | ScopeSentry | 判断 |
|---|---|---|---|
| 资产类型 | ✅ 6 类归一：root_domain / subdomain / ip / app / service / endpoint | ✅ 10+ 集合：root / subdomain / app / mp / url / crawler / sensitive / dirscan / vuln / page | ScopeSentry 页面更细；Suncrow 图谱更统一 |
| 多源归一/provenance | ✅ source_count、primary_source、质量分、来源时间线 | 🟡 以集合去重为主 | Suncrow 更强 |
| 扫描差异/历史 | ✅ 作业间资产 diff、资产扫描历史、job observations | 🟡 以资产变化为主 | Suncrow 更强 |
| 跨作业去重 | ✅ candidate 和 finding 都有 fingerprint/dedup_key | 🟡 任务级 duplicates/ignore | Suncrow 更强 |
| 资产族/关系 | ✅ 资产族、CNAME/跳转关系解析、关联 IP | 🟡 项目资产聚合；关系图仍在 TODO | Suncrow 更强 |
| 观测查询 | ✅ API/Agent 支持 `kind` / `asset_key` / `engine` / `q` / `since_id` / `category`；作业详情支持分页和 CSV 导出 | ✅ 专属结果页和筛选 | 已基本对等；Suncrow 导出更适合交给 Agent/报表 |
| 截图/风险日历 | ✅ 自动截图补全；CISA KEV + NVD + EPSS 风险日历 | 🟡 截图有；风险日历未发现 | Suncrow 更强 |

### 3.5 编排、节点与生态

| 能力 | Suncrow | ScopeSentry | 判断 |
|---|---|---|---|
| 工作流 | ✅ 21 条内置 DAG；typed stages；可按阶段覆盖参数 | ✅ 13 主模块固定流水线 + 插件 | Suncrow 更灵活 |
| 定时调度 | ✅ cron/时区/错过策略/重叠策略/时间槽审计 | ✅ cron | Suncrow 更严格 |
| 多节点 | ✅ 租约、标签、优先级、排空/维护、能力调度、版本漂移/自动升级 | ✅ 队列、节点模块配置、最大任务数 | Suncrow 更细 |
| 插件生态 | 🟡 固定 12 引擎；声明式签名采集插件 + 签名注册源、隔离审核、撤销、回滚和定时同步；不提供匿名公共市场 | ✅ 17 内置插件 + 插件市场 + 自定义插件 | ScopeSentry 生态更成熟；Suncrow 边界更可控 |
| AI 消费 | ✅ 原生 Agent 工具、候选复核、证据链；只读 MCP Server（11 工具） | 🟡 MCP 17 工具供外部 Agent | Suncrow 更深；对外只读接口已补齐，ScopeSentry 仍多出创建任务类工具 |
| 授权/出网/审计 | ✅ scope 快照、Egress、镜像 digest、无 shell | 🟡 用户/项目权限；未见同级 per-job egress | Suncrow 更强 |
| 控制面 HA | ✅ active-passive，角色租约和故障接管 | 🟡 未发现同级实现 | Suncrow 领先 |
| 弱口令爆破 | —（明确延后） | —（README TODO） | 双方都没有 |

## 4. 已经补齐的差距

与 2026-12-09 的旧对照相比，以下 P0/P1 项已经落地，不再算缺口：

1. 子域接管：`takeover` stage 的 nuclei 模板，加上 DNS 补全采集的 CNAME 链、托管商指纹和
   NXDOMAIN/NODATA 候选证据，候选分类 `takeover`。
2. 被动 URL：`urls` stage，gau 合并 wayback / commoncrawl / OTX / urlscan。
3. 敏感信息：nuclei exposures + 自研模板 + trufflehog，节点侧哈希/掩码，支持文件、JS、PDF。
4. 服务指纹：fingerprintx + nmap `-sV`，product/version/CPE 入库。
5. 目录扫描：ffuf 自动校准、递归和字典内容管理，内置 `web-dir`。
6. 浏览器爬虫：rad 1.0 + Chromium，`web-browser` 工作流，文本输出不落请求/响应正文。
7. 页面监控：快照 diff、周期调度、变化通知、抓取前 scope 校验。
8. 自定义 Web 指纹：规则表 + 管理页，支持 title/webserver/technology/url/favicon。
9. 通知：扫描作业终态、页面变化、节点离线、额度告警等事件。
10. ICP：可配置供应商 + 手动导入；App Store：iOS 自动检索和导入。
11. 截图：自动检测缺失并补采，手动按钮只是备选。
12. 风险日历：CISA KEV + NVD + EPSS 同步和资产匹配。
13. IPv6/UDP：nmap/naabu 地址族分组、`port-nse`、`udp-surface`。
14. 去重：跨作业 candidate 去重和 finding 去重。
15. 节点生命周期：版本漂移、一键升级、闲时自动升级、维护态、资源能力调度。
16. 控制面：active-passive 单例角色和故障接管。
17. 指纹来源/许可证：Web 指纹支持来源、许可证、包名和版本，并带内置起始规则包。
18. APP 网络目标：APP 资产可维护域名/IP/URL 映射，企业资产扫描范围会自动展开。
19. CDN 预检与边缘指纹：端口扫描前按 CNAME 识别主流 CDN/WAF；httpx/fingerprintx 响应头识别
    provider、浏览器 challenge 和 anycast-likely，证据写入资产 `extra.edge` 和可筛选标签。
20. 观测分页/导出：作业观测 API 和详情页支持分页、CSV 导出。
21. 多商店适配：Apple iTunes 内置，授权商店通过 HTTP JSON 端点接入，同时支持手工导入。
22. 采集插件：Ed25519 签名、出网白名单、逐跳重定向校验、限速、响应上限、字段映射、
    加密 Header 凭据注入、试运行/正式运行、运行记录和管理页。
23. 被动扫描钩子：新资产入库后写 durable outbox，异步 POST 到 webhook/collector；
    支持资产类型/企业过滤、HMAC 签名、SSRF 防护、指数退避重试和投递记录。
24. 采集插件分发：管理员配置的签名 HTTPS 注册源、隔离目录、SystemAdmin 审核、摘要/版本/Slug
    撤销、单 Slug 单启用版本和回滚；注册源可配置同步周期，内置 active-passive 调度器同时刷新索引
    和撤销列表。不下载可执行代码。
25. 原生子域接管证据：DNS 补全保存 CNAME 链、托管商指纹和最终目标 NXDOMAIN/NODATA
    候选状态，写入 `extra.takeover` 和 `takeover-candidate` 标签；不把 DNS 异常直接
    升格为漏洞。

## 5. 当前真实差距（按“资产收集全和细”排序）

### P0：直接影响资产覆盖和 Agent 可用性

| # | 差距 | 现状 | 影响 | 建议 |
|---|---|---|---|---|
| 1 | 指纹/POC 规则库规模 | 指纹/POC/字典包导入、来源和许可证已落地；Suncrow 的内置指纹规则数量仍少于 ScopeSentry 的约 8.9 万行 | 技术栈识别覆盖面依赖运营导入 | 继续扩充内置规则库 |
| 2 | APP/小程序采集 | Apple 和授权 HTTP 商店适配器已落地；Android/小程序仍以手工导入为主 | 未授权商店不能抓取，覆盖取决于运营方是否有合规接口 | 继续接有正式授权的 Google/华为/小米/OPPO/vivo/应用宝和微信/支付宝/百度小程序接口 |
### P1：影响扩展性和大规模运营

| # | 差距 | 说明 | 建议 |
|---|---|---|---|
| 4 | 插件/采集器生态 | 协议、签名、注册源、远程安装、撤销、回滚和定时同步已落地；仍缺公共市场运营规模 | 不做任意 shell 插件；继续完善签名采集器的运营和审计 |
| 5 | 大规模扫描速度 | ksubdomain / rustscan 在超大字典和全端口场景更快；Suncrow 用 dnsx/naabu 更稳但更慢 | 先 benchmark，再决定是否把 ksubdomain/rustscan 作为可选引擎，不替换默认链路 |
| 6 | 外部 Agent 接口 | ✅ 只读 MCP Server 已落地：`POST /api/mcp/server`，11 个工具覆盖企业、资产、资产族、扫描作业、作业差异、漏洞和漏洞详情 | 保持只读；后续再评估是否需要受控的“创建扫描”工具 |

### P2：生态和平台能力

8. 控制面 active-active：Suncrow 已有 active-passive，active-active 仍需要外置任务运行态和跨实例广播。
9. 弱口令爆破：双方都没有；继续延后，需要单独的授权门禁、锁定保护和容器权限设计。
10. 公共插件市场：签名分发、撤销和审核流程已完成；仍不开放匿名市场，只做管理员配置的可信源。

## 6. 建议路线

**第一阶段：资产收集补全（1–2 个迭代）**

1. 指纹/POC/字典包导入、来源和许可证字段已完成；继续扩大内置规则库规模。
2. wildcard/IDN、企业资产库/ICP/APP 网络目标映射已完成。
3. [已完成] CDN CNAME 预检、WAF challenge 和 anycast-likely 识别。
4. 观测过滤、分页和 CSV 导出已完成。
5. 采集插件协议、管理页、签名分发、撤销、定时同步和被动钩子已完成；继续补运营工具。

**第二阶段：移动端和深度证据**

6. 继续接有正式授权的商店和小程序接口，统一进 `app` 资产并保留来源、平台、开发者和商店链接。
7. [已完成] 原生子域接管证据：CNAME 链、托管商指纹和 DNS NXDOMAIN/NODATA 候选状态；
   HTTP 响应与 nuclei 验证继续作为后续确认证据。
8. ksubdomain/rustscan 可选引擎 benchmark；只有在收益明确时才引入。

**第三阶段：扩展生态**

9. [已完成] 采集器分发：签名索引、远程安装、撤销列表、版本回滚；被动触发由资产入库钩子承载。
10. [已完成] 只读 MCP server：`POST /api/mcp/server`，11 个工具，Bearer 鉴权、脱敏、审计和响应上限。
11. 控制面 active-active。

## 7. 不建议照搬

- 不做任意 shell 插件市场：会绕过授权闸门、出网审计和强类型结果契约。
- 不退回 ScopeSentry 的固定模块顺序：Suncrow 的 DAG 更适合“只跑其中几步”和并行分支。
- 不直接复制 ScopeSentry 的指纹库、POC、字典或前端资源：许可证和再分发条件必须先审查。
- 不做两套资产库双向同步：继续以 Suncrow 资产图谱为唯一事实源，外部平台只做导入连接器。

## 8. 复验依据

- Suncrow：`scan/engines.go`（12 引擎）、`db/scan_profiles.go`（21 条内置工作流）、
  `db/scan_jobs.go`、`scan/contracts.go`、`server/scan_jobs_api.go`、
  `server/scan_content_api.go`、`db/web_fingerprints.go`、`db/page_monitors.go`、
  `server/scan_screenshots.go`、`docs/tool-inventory.zh-CN.md`。
- ScopeSentry：`ScopeSentry` `d770b7a` 的 `internal/constants/assets/fingerprint`、
  `internal/services/poc`、`internal/mcp/tools.go`、`internal/services/{app,mp,assets}`；
  `ScopeSentry-Scan cf9a46e` 的 `modules/{subdomainscan,portscan,portscanpreparation,
  portfingerprint,assetmapping,assethandle,urlscan,webcrawler,urlsecurity,dirscan,
  vulnerabilityscan,subdomainsecurity,passivescan,customplugin}`。
- 回归命令：`go test ./scan/ingest ./cmd/suncrow-scan-node ./db -run
  'Rad|FilterURL|EnsureBuiltinProfiles' -count=1`。
