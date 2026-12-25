# Suncrow 工具与执行面清单

> 核对基线：`main`（2026-12-12，内容包扩充后）。
> 数据来源：`tools` 表（78 行，全部 builtin）、`scan_engine_packs`、`scan_nodes.capabilities`、
> `Dockerfile` / `Dockerfile.worker` / `Dockerfile.scan-engine`，以及运行中容器的 `command -v` 实测。
>
> 本文回答两个不同的问题：**“平台支持什么能力”** 与 **“某个执行位置真的能调到什么”**。
> 二者在 Suncrow 里不是一回事，混用会得出错误结论。
>
> **当前 Agent / Skill / MCP 口径以
> [`agent-capability-matrix.zh-CN.md`](agent-capability-matrix.zh-CN.md) 为准。**
> 本文 §2–§5 保留 2026-12-12 旧基线，仅用于对照当时的工具目录数量，不再代表当前 Agent 有效能力。

## 1. 三层执行模型

```
Agent 工具调用
  ├─ host 工具     进程内 Go handler（资产、finding、流量、编排、扫描下发……）
  ├─ Bash/文件工具 → 任务 Worker 容器（suncrow-worker:local，默认 SUNCROW_SANDBOX=required）
  └─ create_scan_job → 扫描节点容器（suncrow-scan-engine:local）

面板主镜像（suncrow:suncrow）只是 host 工具的运行环境；
它安装的渗透二进制，默认并不出现在任务 Worker 里。
```

三个“装了”的判断标准：

1. **Agent 能调**：`tools` 表里有、绑定了当前 Agent、`enabled=true`。
2. **Worker 能跑**：二进制在 `Dockerfile.worker` 的 apt 列表里。
3. **扫描节点能跑**：在 `scan.Engines` 契约与节点 `capabilities.engines` 中。

## 2. Agent 内置工具（78 个，全部为 builtin）

按用途分组，完整名单以 `GET /api/tools` 为准。

| 分组 | 工具 |
|---|---|
| 任务编排 | `spawn_task` `steer_work` `kill_work` `pause_task` `wait_for_lease` `lease_status` `task_brief` `list_tasks` `set_goals` `list_goals` `goal_met` `prove_goal` `record_coverage` `record_capability` `add_intent` `get_intent_context` `list_planning_continuations` `report_planning_wait` |
| 资产 / 企业 | `insert_assets` `list_assets` `list_untested_assets` `list_companies` `delete_assets_by_host` `add_company_scope` `add_task_scope` |
| 扫描 | `create_scan_job` `get_scan_status` `list_scan_results` `ingest_scan_output` `ingest_bbot` |
| 流量取证 | `traffic_search` `traffic_get` `traffic_messages` `traffic_blob` `bind_finding_traffic` `get_finding_traffic` |
| Finding | `report_finding` `list_findings` `list_task_findings` `update_finding_report` `get_finding_retest_context` `record_finding_retest_result` |
| 知识与图谱 | `knowledge_lookup` `record_fact` `list_facts` `upsert_hypothesis` `add_hint` `add_task_hint` `expand_digest` `graph_overview` `get_task_graph` `node_detail` `get_task_node_detail` |
| 逆向 | `ghidra_analyze` `ghidra_attack_surface` `ghidra_decompile` `ghidra_functions` `ghidra_job` `ghidra_status` `ghidra_strings` |
| 扩展配置 | `create_custom_tool` `update_custom_tool` `create_skill` `update_skill_file` `create_mcp` `update_mcp` `mcp_status` |
| 凭据 | `save_task_credential` `list_task_credentials` |
| Worker 观测 | `get_worker_output` `get_worker_trace` `get_task_worker_trace` `list_task_worker_traces` `search_task_worker_traces` `search_all_worker_traces` |
| 人机协同 | `ask_operator` `set_constraints` `list_llm_profiles` |

执行层提示（`/system/tools` 卡片上的徽标）：

- `create_scan_job` / `get_scan_status` / `list_scan_results` / `ingest_scan_output` → **扫描节点**。
- `ghidra_*` → **Ghidra sidecar**，默认 compose 不含，需额外部署。
- `ingest_bbot` → **仅面板镜像**：bbot 不在 Worker 镜像里（见 §10）。

## 3. 通用执行工具（8 个，不在 78 项目录中）

`Bash` `Read` `Write` `Edit` `MultiEdit` `LS` `Glob` `Grep`。

只注入执行型 Agent（worker / pentest / planner / custom）；`mainagent`、`auto` 这类编排 Agent 不直接获得。

## 4. 技能（11 个）

技能是流程与知识包，不是二进制；部分技能依赖额外运行环境或 MCP。

| 技能 | 用途 | 依赖 |
|---|---|---|
| `api-recon` | 接口与路由发现 | 自带 wordlist |
| `api-security` | REST/GraphQL/WebSocket/SOAP 认证授权类测试 | — |
| `bbot-recon` | 广度优先侦察与事件图 | **bbot（仅面板镜像）** |
| `codeaudit` | 白盒源码审计 | — |
| `edr-bypass-re` | EDR/AV 遥测与对抗评估 | 隔离实验环境 |
| `ghidra` | 原生二进制静态逆向 | Ghidra sidecar |
| `patch-diff` | 补丁差分与根因还原 | — |
| `playwright-cli` | 浏览器自动化 | 面板镜像内 Playwright |
| `rea` | 产物静态分析 | rea MCP |
| `scopesentry` | ScopeSentry 平台操作 | ScopeSentry MCP |
| `third-party-code-review` | 第三方代码准入闸门 | — |

## 5. MCP 现状

- 已配置 2 个：`ScopeSentry`（http）、`browser`（stdio）。
- 两者在基线部署中均为 **disabled**，`mcp_tools_cache` 为 0。
- 因此 `rea`、`scopesentry` 技能当前不可用；`browser` 相关能力需启用 MCP 后才能由 Agent 调用
  （面板镜像内的 Playwright CLI 仍可由 Bash 直接执行）。

## 6. 扫描节点

### 6.1 引擎契约（`scan/engines.go`，13 个，版本锁定）

| 引擎 | 版本 | 输入 | 用途 |
|---|---|---|---|
| subfinder | 2.6.6 | 根域名 | 子域名发现 |
| dnsx | 1.3.1 | 根域名 | 字典式 DNS 爆破，默认自动泛解析过滤 |
| httpx | 1.6.9 | host / 子域 / URL | HTTP 探测、截图 |
| naabu | 2.3.5 | IP / CIDR / host | 端口扫描 |
| rustscan | 2.4.1 | IP / CIDR / host | 可选高速 TCP 端口发现；raw SYN，仅 IPv4，仅补 `NET_RAW` |
| katana | 1.1.2 | URL | Web 爬虫 |
| rad | 1.0 | URL | Chromium 浏览器爬虫，执行 JS 并跟踪渲染后的链接 |
| nuclei | 3.3.7 | URL | 模板漏洞扫描 |
| ffuf | 2.3.0 | URL | 目录 / 参数爆破 |
| nmap | 7.95 | IP / CIDR / host | 服务与版本识别 |
| fingerprintx | 1.1.19 | IP / host | 连接式协议/产品/版本识别，配合 naabu 端口列表，比 nmap -sV 更快 |
| urls | 2.2.4 | domain / root_domain / subdomain | gau 被动 URL 收集 |
| trufflehog | 3.100.1 | URL | 下载体敏感信息扫描，节点侧强制哈希/掩码 |

节点镜像（`Dockerfile.scan-engine`）另含 Chromium、字体、快速字典
`common.txt` / `subdomains.txt`，以及构建期固定 commit、校验 SHA-256 的 balanced 字典
`directories-raft-small.txt`（20,115 行）和 `subdomains-top20k.txt`（20,000 行）。
`nuclei-templates` 固定为 `v10.1.0`，当前为 9,680 个 YAML。模板和字典都随镜像构建固定，不自动更新。

### 6.2 内置工作流（25 条）

| 名称 | 阶段 |
|---|---|
| `web-baseline` | subfinder → httpx → nuclei |
| `web-deep` | subfinder → httpx → katana → nuclei |
| `web-browser` | subfinder → httpx → rad（Chromium 渲染爬取）→ nuclei |
| `web-spa` | subfinder → httpx → katana（headless）→ nuclei |
| `web-api` | subfinder → httpx → katana（JS/XHR）→ nuclei（可选 DAST） |
| `port-surface` | naabu → nmap |
| `port-surface-rustscan` | rustscan top-1000 → nmap（可选高速端口链路，IPv4 only） |
| `port-surface-1000` | naabu top-1000 → nmap |
| `full-port-surface` | naabu 1-65535 → nmap |
| `domain-sweep` | subfinder |
| `subdomain-bruteforce` | dnsx（自动泛解析过滤） |
| `domain-full-discovery` | subfinder + dnsx → httpx → nuclei |
| `http-screenshot` | httpx（截图） |
| `asset-refresh` | httpx（刷新标题/状态/服务器/favicon） |
| `full-surface` | subfinder → httpx → naabu → nmap → nuclei |
| `web-dir` | subfinder → httpx → ffuf（自动校准 + 一层递归） |
| `web-dir-balanced` | subfinder → httpx → ffuf（20k balanced 字典 + 自动校准 + 一层递归） |
| `subdomain-bruteforce-balanced` | dnsx（20k balanced 字典 + 自动泛解析过滤） |
| `domain-full-discovery-balanced` | subfinder + dnsx（20k balanced）→ httpx → nuclei |
| `web-full` | subfinder → httpx + urls + takeover → katana → secrets + nuclei |
| `web-secrets` | subfinder → httpx + urls → katana → nuclei exposures + trufflehog |
| `port-deep` | naabu top-1000 → nmap 深度版本识别 |
| `service-fast` | naabu top-1000 → fingerprintx 快速协议/产品/版本识别 |
| `port-nse` | naabu top-1000 → nmap NSE 脚本 |
| `udp-surface` | nmap UDP top ports |

### 6.3 节点

节点在注册时上报 `capabilities.engines`；作业只会租给上报了对应引擎的在线节点。
基线环境：`local`（kind=local）与 `kali-132`（kind=remote）均在线，均上报契约内全部引擎。

## 7. 面板主镜像工具箱

用途：host 工具、自定义工具（command/script/http）、`SUNCROW_SANDBOX=off` 时的 Bash、
以及 Playwright 浏览器自动化。**默认 required 模式下，任务 Bash 不在此列。**

| 层 | 已安装 |
|---|---|
| ProjectDiscovery / 侦察 | `subfinder` `httpx` `katana` `nuclei` `ffuf` `dalfox` `bbot` `whois` `dig` `nslookup` `host` `arp-scan` `arping` `fping` `netdiscover` |
| Web / 数据 | `sqlmap` `sqlite3` `curl` `wget` |
| 网络 | `nmap` `nc` `telnet` `ip` `ss` `ifconfig` `netstat` `mount.nfs` `ssh` `sshpass` |
| 口令 | `hydra` `ncrack` `john` `hashcat` `ssh-audit` |
| 浏览器 | `playwright` `npx` + Chromium（`/root/.cache/ms-playwright`） |
| 运行时 | `bash` `python3` `node` `git` `jq` `rg` `vim` `xxd` `openssl` `java` |

Python 依赖：`requests` `beautifulsoup4` `lxml` `urllib3` `pyyaml` `jinja2` `colorama` `tqdm`。

明确未安装（避免误判）：`naabu`（仅扫描节点）、`masscan`、`gobuster` / `feroxbuster` / `dirsearch`、
`nikto`、`whatweb`、`wafw00f`、`sslscan` / `testssl` / `sslyze`、`amass` / `dnsx` / `assetfinder`、
`commix` / `xsstrike`、`medusa` / `crackmapexec` / `nxc` / `responder` / `smbclient`。

需要这些工具时：走扫描节点（推荐）、加自定义工具镜像，或显式扩展面板镜像。

## 8. 任务 Worker 沙箱（Bash 的真实执行位置）

镜像：`suncrow-worker:local`，按 `Dockerfile.worker` 构建；uid 10001、只读 rootfs、仅挂载任务 workspace。

| 层 | 可用 |
|---|---|
| 运行时 | `bash` `curl` `git` `jq` `python3` `perl` `ps` |
| 网络 | `nmap` `nc` `ping` `ssh` `scp` |
| DNS | `dig` |

**没有** subfinder / httpx / nuclei / ffuf / dalfox / sqlmap / bbot / naabu / Chromium。

Python 库（Debian 包，供 `python3` 导入，不是 Bash 命令）：`python3-requests` `python3-bs4`
`python3-lxml` `python3-yaml` `python3-cryptography` `python3-jwt` `python3-dnspython`
`python3-websockets` `python3-aiohttp` `python3-socks`。未装 `python3-httpx`（其 `/usr/bin/httpx`
会与 ProjectDiscovery httpx 同名混淆）；也没有 pip —— 只读 rootfs、egress 只放任务 scope，
不支持运行时联网安装。

结论：任务内的命令应只依赖上表与上述 Python 库；批量扫描一律 `create_scan_job`。

## 9. 外部集成

| 集成 | 形态 | 基线状态 |
|---|---|---|
| FOFA | 资产源连接器（配置/测试/预览/同步/导入/历史） | 唯一已落地的外部资产源 |
| ScopeSentry | 独立同步 + MCP + 技能 | MCP 未启用 |
| Ghidra | 7 个工具 + 技能 | 默认无 sidecar，需额外部署 |
| Playwright | 面板镜像 CLI + Chromium；`browser` MCP | CLI 可用；MCP 未启用 |

## 10. 已知边界与常见误判

1. **「镜像里装了」≠「Agent 能调」**：面板镜像与 Worker 镜像的包列表不同。
   `/system/tools` → 「运行环境」页会实时探测并给出对照。
2. **bbot 的技能与执行面不匹配**：`bbot-recon` 技能要求在 Bash 里执行 `bbot`，
   但 bbot 只安装在面板镜像，默认 required 沙箱下任务 Bash 无法运行。
   可选处理：将 bbot 加入 Worker 镜像（体积与依赖较大），或改为走扫描节点 / 自定义工具。
   在此之前不要把该技能视为开箱即用。
3. **naabu 只在扫描节点**：面板镜像不提供，任务 Bash 也不提供。
4. **Ghidra 不是默认能力**：没有 sidecar 时 7 个工具会失败。
5. **MCP 默认不可用**：`rea` / `scopesentry` / `browser` 相关调用需先启用并连通。
6. **`tools` 表不是完整能力面**：它不包含 SDK 的 S、`WebFetch`、Skills、MCP 和部分代码条件注入工具；
   页面取消绑定不能关闭这些能力。
7. **FindingCase severity 不是 Finding severity**：修改 case 的统一等级不会回写成员 finding。
8. **Agent 目前不能修改已创建 finding 的 severity**：只有创建时的 `report_finding` 和人工 API 可以写入；
   具体缺口与建议见 [`agent-capability-matrix.zh-CN.md`](agent-capability-matrix.zh-CN.md) 的“Finding 等级能力”。

## 11. 复验命令

```bash
# 工具目录与执行面
docker exec suncrow-suncrow-1 sh -lc 'for b in subfinder httpx naabu nuclei ffuf nmap dalfox sqlmap bbot; do printf "%-10s " $b; command -v $b >/dev/null && echo yes || echo no; done'

# 扫描节点引擎与模板
docker exec suncrow-suncrow-scan-node-1 sh -lc 'for b in subfinder dnsx httpx naabu katana rad nuclei ffuf nmap fingerprintx gau trufflehog suncrow-secret-fetch chromium; do printf "%-22s " $b; command -v $b >/dev/null && echo yes || echo no; done; find /opt/nuclei-templates -name "*.yaml" | wc -l'

# 目录 / 工作流 / 节点
docker exec -i suncrow-postgres-1 sh -c 'psql -U $POSTGRES_USER -d $POSTGRES_DB' <<'SQL'
select count(*) as tools from tools;
select engine, version from scan_engine_packs order by engine;
select name, kind, status from scan_nodes;
SQL
```

代码级守卫：`go test ./server -run 'TestWorkerToolchainMatchesDockerfile|TestBuildToolEnvironmentShape'`。

## 12. 维护约定

- 改 `agent/toolcatalog.go`、角色工具集、`BuiltinToolSeeds`、默认绑定迁移或 `AugmentTools/ToolResolve`
  的过滤规则 → 同步更新 `agent-capability-matrix.zh-CN.md`，并补解析后工具集断言。
- 增删 `skills/` 目录、改 `builtinSkillVisibility` 或 Skill 的 `mcps:` 声明 → 同步更新
  `agent-capability-matrix.zh-CN.md`。
- 新增或限制 finding 字段写工具（尤其是 severity/status/verification）→ 同步更新
  `agent-capability-matrix.zh-CN.md` 和权限/归属说明。
- 改 `Dockerfile.worker` 的 apt 列表 → 同步 `server/tool_environment.go` 的 `workerToolchain`
  与 `server/tool_environment_test.go` 的 `workerPackage`，否则测试失败；只给 `python3` 导入、
  不产生对外二进制的库包（如 `python3-requests`）登记进同文件的 `packagesWithoutBinary`。
- 改 `Dockerfile` 的工具箱 → 同步 `panelToolchain`；面板项是实时探测，缺失会显示为不可用。
- 新增扫描引擎 → 必须同时改 `scan/engines.go` 契约、节点镜像与内置工作流，三者是一个整体。
