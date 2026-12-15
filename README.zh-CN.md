<p align="center">
  <picture>
    <source srcset="web/public/logo.svg" type="image/svg+xml">
    <img src="web/public/logo.png" alt="Suncrow" width="128" height="128">
  </picture>
</p>

<h1 align="center">Suncrow</h1>

<p align="center">
  <strong>带证据链的自主渗透测试平台。</strong>
</p>

<p align="center">
  自托管的攻击面情报与 AI 驱动渗透测试。<br>
  规划器负责探索，Worker 执行真实工具，每条发现都绑定能证明它的资产、请求和响应。
</p>

<p align="center">
  <img alt="Version" src="https://img.shields.io/badge/version-0.1.0--dev-06b6d4?style=flat-square">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-0284c7?style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/LCUstiEcho/Suncrow/ci.yml?branch=main&style=flat-square"></a>
  <img alt="Go 1.26.11" src="https://img.shields.io/badge/Go-1.26.11-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="PostgreSQL 16" src="https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=white">
  <img alt="Status: early development" src="https://img.shields.io/badge/status-early%20development-f59e0b?style=flat-square">
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#产品导览">产品导览</a> ·
  <a href="#架构">架构</a> ·
  <a href="#界面主题">界面主题</a> ·
  <a href="#运维">运维</a> ·
  <a href="#安全">安全</a>
</p>

<p align="center">
  <a href="README.md">English</a> | <a href="README.zh-CN.md"><strong>简体中文</strong></a>
</p>

![Suncrow 总览](screenshots/overview.zh-CN.png)

Suncrow 是一个独立维护的开源授权安全测试平台。它把 AI 规划/执行运行时、PostgreSQL 资产与
发现模型、Docker 执行边界、分布式扫描面和统一操作台放在同一个产品里。

> **状态：早期开发。** 当前代码已经实现智能体运行时、证据工作流、统一资产、原生扫描面、FOFA
> 导入、截图与自动补全，以及安装/更新/重装脚本。控制面高可用和部分长尾集成仍在路线图中。
> 本文描述代码树中已经存在的能力，不代表所有相关设想都已完成。

## 为什么选择 Suncrow

- **证据优先，而不是猜测。** 发现不是一行日志，而是绑定抓包、响应、命令输出和具体资产的记录。
- **单一事实来源。** 任务、资产、观测、发现、扫描结果和复核状态统一进入 PostgreSQL。
- **有刹车的自主性。** 范围校验、审批门、预算、熔断开关、沙箱隔离和出站策略始终在自主动作之前。
- **资产带来源。** 每条记录都能说明来自手工、智能体、原生扫描、FOFA、ScopeSentry 还是导入，
  并能看到它与整个资产面的关系。
- **一个产品界面。** 控制台、API、认证、扫描控制器和执行运行时共享同一套身份与配置模型。

## 产品导览

控制台围绕操作员真实的工作顺序组织：看清暴露面，决定测什么，安全地执行，复核证据，并让资产
图保持最新。

### 指挥中心

总览把风险、扫描面健康度、主机资源、资产覆盖和 Token 用量放在一屏。每张卡片都能点进背后的
记录，不是只能看的展示页。

### 可追溯的资产

资产清单统一汇聚侦察、扫描、FOFA 和智能体上报的数据。总览 Tab 展示覆盖度、来源构成和采集
健康度；资产族视图按根域名、子域名、服务、接口和关联 IP 聚合，并展示来源构成和详情抽屉。

<p align="center">
  <img src="screenshots/assets-overview.zh-CN.png" alt="资产总览" width="49%">
  <img src="screenshots/assets-families.zh-CN.png" alt="资产族" width="49%">
</p>

<p align="center">
  <img src="screenshots/asset-family-detail.zh-CN.png" alt="资产族详情" width="72%">
</p>

资产补全默认自动运行，并保留结构化明细而不只是摘要字段：DNS A/AAAA/CNAME/NS/MX/TXT/SOA/
SRV/CAA 记录与 TTL、X.509 证书、最新 HTTP 响应头/跳转链/安全头/TLS 状态、端口级服务 banner
与产品/版本/CPE，以及通过 Team Cymru DNS 接口获取的 ASN/组织归属。资产详情抽屉新增“采集详情”
页签；智能体的 `get_asset_context` 工具会返回同一份结构化上下文、来源和缺口列表。缺失值会显示
为明确的缺口和重试状态，而不是一个没有含义的 `-`。只有旧摘要字段的历史资产可以在资产总览中
触发有上限、7 天冷却的结构化回填，避免重复探测同一批目标。
域名资产还会补齐 RDAP/WHOIS 注册信息（注册商、状态、注册/到期事件和 NS），让 Agent 不只看
到 DNS 记录，也能拿到域名归属上下文。
根域名还会通过 Cert Spotter 证书透明度和 HackerTarget 被动 DNS 自动发现历史子域与解析地址；
结果写入独立的 `ct` / `passive_dns` 来源，不向目标发包，也不把外部索引时间冒充为最近观测时间。

### 可运营的扫描面

扫描作业是一等记录，包含阶段、工作项、观测、候选和产物。工作流是版本化的 Stage/Step 定义，
不是粘贴进输入框的 shell 脚本。计划按你选择的节奏创建一次性作业，本地/远程节点使用短时、
单次注册令牌拉取工作。

<p align="center">
  <img src="screenshots/scan-jobs.zh-CN.png" alt="扫描作业" width="49%">
  <img src="screenshots/scan-nodes.zh-CN.png" alt="扫描节点" width="49%">
</p>

扫描节点会持续上报 CPU、内存、磁盘和网卡遥测。远程节点的构建漂移会直接暴露，并支持按固定镜像摘要
一键升级；离线与资源压力告警复用现有通知渠道，任务租约会按有效容量收敛，资源饱和的节点会主动空闲，
而不是接下无法完成的任务。

<p align="center">
  <img src="screenshots/scan-workflows.zh-CN.png" alt="扫描工作流" width="49%">
  <img src="screenshots/scan-schedules.zh-CN.png" alt="扫描计划" width="49%">
</p>

扫描面还包括 Web 指纹规则和页面内容监控，让新产品特征和页面变化成为操作员可见的信号，而不是
静默漂移。

<p align="center">
  <img src="screenshots/scan-fingerprints.zh-CN.png" alt="Web 指纹" width="49%">
  <img src="screenshots/scan-page-monitors.zh-CN.png" alt="页面监控" width="49%">
</p>

### 带证据的发现

发现记录包含严重级别、状态、报告状态、验证状态、复测历史，以及锚定它的资产图。流量证据可以和
发现并排打开；复核动作更新的是 API 与控制台读取的同一条 PostgreSQL 记录。

![发现](screenshots/findings.zh-CN.png)

### 不丢来源的外部情报

FOFA 的搜索、预览和导入都在控制面执行，API Key 不会进入浏览器或扫描容器。查询可以保存、
缓存、预览并转成刷新计划。导入会保留来源批次和外部标识，并且在操作员确认前不会自动扩大企业
授权范围。

<p align="center">
  <img src="screenshots/fofa-sync.zh-CN.png" alt="FOFA 资产同步" width="49%">
  <img src="screenshots/fofa-preview.zh-CN.png" alt="FOFA 预览" width="49%">
</p>

采集插件同样不执行任意代码：清单只声明一个 HTTP JSON 动作、出网白名单、限速和字段映射。
管理员可以配置签名的 HTTPS 注册源，目录先进入隔离区，经审核后才允许安装；撤销按摘要、版本或
整个 Slug 立即生效，同一 Slug 只保留一个启用版本，回滚只需重新启用旧版本。注册源支持内置定时
同步，按可配置周期自动刷新签名索引和撤销列表，并展示下次同步与最近结果。

### 同一个控制台里的运营

任务和企业与它们产生的资产、发现放在一起。通知统一由消息中心管理：推送渠道、聊天机器人、
投递记录和全局设置。

<p align="center">
  <img src="screenshots/tasks.zh-CN.png" alt="任务" width="49%">
  <img src="screenshots/companies.zh-CN.png" alt="企业" width="49%">
</p>

![消息中心](screenshots/message-center.zh-CN.png)

## 能力一览

| 领域 | 已实现 |
| --- | --- |
| AI 运行时 | 规划器/Worker、Anthropic 与 OpenAI 兼容服务商、Provider 池、额度感知故障转移、在线模型测试 |
| 证据链 | 流量抓取/重放、请求响应证据、命令输出、发现复测与复核状态 |
| 资产 | 统一清单、来源追踪、资产族、DNS/HTTP 补全、favicon、截图、扫描历史 |
| 扫描面 | 作业、版本化工作流、计划、本地/远程节点、引擎包、374 条自有 + 6,842 条 ScopeSentry 内置 Web 指纹（保留 AGPL 来源）、页面监控、作业间资产差异、资产入库异步钩子 |
| 外部数据源 | FOFA 配置/账号/查询/刷新计划、预览导入、ScopeSentry 同步、外部扫描结果接入 |
| 采集插件 | 声明式 HTTP JSON 清单、Ed25519 签名、加密 Header 凭据、签名注册源、定时同步、隔离审核、撤销和版本回滚 |
| 集成 | 只读 MCP Server（`POST /api/mcp/server`，11 个资产/扫描/漏洞工具）和资产入库钩子（按资产类型/企业过滤、HMAC 签名、SSRF 防护、失败重试） |
| 运营 | 企业与范围、任务、审批、消息中心、用户、审计日志、备份、重装 |
| 部署 | Docker Compose、一键安装/更新/重装、单二进制、远程 Kali 部署脚本 |

## 快速开始

### 一键安装

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
./install.sh
```

脚本会检查 Docker、Compose v2 和 buildx，创建 `.env`，准备可选的本地扫描节点，下载 GeoIP
国家库，构建镜像并等待 `/api/health`。

### Docker Compose

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
cp .env.example .env
```

至少设置：

```dotenv
POSTGRES_PASSWORD=replace-with-a-strong-password
SUNCROW_RUNNER_TOKEN=replace-with-openssl-rand-hex-32
```

然后启动：

```bash
docker compose up -d --build
```

打开 <http://localhost:8787>。首次访问时获取一次性初始化令牌：

```bash
docker compose logs suncrow | grep "Setup token"
```

控制台默认绑定 `0.0.0.0` 以支持局域网访问；只在本机使用可设置
`SUNCROW_BIND_ADDR=127.0.0.1`。

## 架构

```text
浏览器
  │
  ▼
Next.js 控制台 ──► Go 控制面 ──► PostgreSQL 16
                         │
                         ├──► 智能体运行时 ──► Docker Worker ──► 出站代理
                         ├──► 扫描控制器 ──► 本地 / 远程扫描节点
                         └──► 资产补全（DNS、HTTP、截图、FOFA）
```

| 组件 | 职责 |
| --- | --- |
| `cmd/suncrow` | 控制面、API、认证、编排与 Web UI 宿主 |
| `cmd/suncrow-runner` | Docker 执行代理与出站代理 Agent |
| Worker 容器 | 在资源和网络限制下执行单个任务的命令 |
| 出站代理 | 范围感知的出站流量执行与审计抓取 |
| 扫描节点 | 拉取签名工作、运行加固的引擎适配器并上报观测 |
| `web/` | Next.js 操作台 |
| PostgreSQL 16 | 任务、资产、证据和发现的持久化事实来源 |

默认 Compose 栈把控制台发布在 `8787`、录制代理发布在 `8788`、代理注册监听发布在 `8443`。
宿主机端口可用 `SUNCROW_PUBLISH_PORT`、`SUNCROW_PROXY_PUBLISH_PORT` 和
`SUNCROW_AGENT_PUBLISH_PORT` 覆盖；容器内端口保持不变。Runner API 只在 Compose 网络内监听
`8789`，不发布到宿主机。

## 界面主题

Suncrow 内置 11 套主题，每套都有亮色和暗色 token。可在 **偏好设置 → 主题预设** 切换；顶部按钮
在亮色、暗色和跟随系统之间循环。主题只改变颜色、表面、圆角和图表配色，不改变路由、数据或
权限。选择保存在 Cookie 中，并在首次绘制前应用。

| 主题 | `theme_preset` | 风格 |
| --- | --- | --- |
| Suncrow Mono | `default` | 中性黑白灰 |
| Suncrow Aurora | `suncrow-aurora` | 青色高光与冷调光晕 |
| Suncrow Citrus | `suncrow-citrus` | 明亮橙色与轻柔对比 |
| Suncrow Cyan | `suncrow-cyan` | 中性表面上的冷青 |
| Suncrow Dawn | `suncrow-dawn` | 暖象牙底上的玫瑰与蜜桃 |
| Suncrow Dusk | `suncrow-dusk` | 靛蓝与紫罗兰暮色 |
| Suncrow Ember | `suncrow-ember` | 陶土与余烬橙 |
| Suncrow Gold | `suncrow-gold` | 暖铜与鎏金，本文截图所用主题 |
| Suncrow Iris | `suncrow-iris` | 柔和紫与圆润表面 |
| Suncrow Jade | `suncrow-jade` | 茶绿与松针 |
| Suncrow Signal | `suncrow-signal` | 高对比红橙与硬边 |

<details>
<summary><strong>展开查看全部 11 套主题的亮/暗对比</strong></summary>

<br>

**Suncrow Gold** — 本文截图所用主题

![Suncrow Gold 亮暗对比](screenshots/themes/suncrow-gold.zh-CN.png)

**Suncrow Aurora**

![Suncrow Aurora 亮暗对比](screenshots/themes/suncrow-aurora.zh-CN.png)

**Suncrow Dusk**

![Suncrow Dusk 亮暗对比](screenshots/themes/suncrow-dusk.zh-CN.png)

**Suncrow Jade**

![Suncrow Jade 亮暗对比](screenshots/themes/suncrow-jade.zh-CN.png)

**Suncrow Dawn**

![Suncrow Dawn 亮暗对比](screenshots/themes/suncrow-dawn.zh-CN.png)

**Suncrow Ember**

![Suncrow Ember 亮暗对比](screenshots/themes/suncrow-ember.zh-CN.png)

**Suncrow Iris**

![Suncrow Iris 亮暗对比](screenshots/themes/suncrow-iris.zh-CN.png)

**Suncrow Cyan**

![Suncrow Cyan 亮暗对比](screenshots/themes/suncrow-cyan.zh-CN.png)

**Suncrow Citrus**

![Suncrow Citrus 亮暗对比](screenshots/themes/suncrow-citrus.zh-CN.png)

**Suncrow Signal**

![Suncrow Signal 亮暗对比](screenshots/themes/suncrow-signal.zh-CN.png)

**Suncrow Mono**

![Suncrow Mono 亮暗对比](screenshots/themes/default.zh-CN.png)

</details>

## 运维

### 环境要求

Docker 部署：

- Docker Engine 24+ 或 Docker Desktop、Compose v2、buildx
- 首次构建建议 4 GiB 内存加 swap
- 默认需要宿主机端口 `8787` 和 `8788`
- 用于 AI 探索的 Anthropic 或 OpenAI 兼容 Key，可在首次登录后添加

本地构建：Go `1.26.11`、Node.js `22`、PostgreSQL 16。

### 脚本流程

| 脚本 | 用途 | 关键行为 |
| --- | --- | --- |
| `./install.sh` | 首次安装 | 检查 Docker/buildx，创建 `.env`，准备可选扫描节点，下载 GeoIP，构建并等待 `/api/health` |
| `./update.sh` | 保留数据升级 | 可选 fast-forward 拉取，重建服务，重建扫描节点并验证心跳和构建版本 |
| `./reinstall.sh` | 完全重置 | 默认先备份，输入 `RESET` 后移除栈与运行状态，再执行安装 |
| `./scripts/deploy-kali.ps1` | 远程 Kali 部署 | 校验工作区与 `origin/main`，重建并启动栈和扫描节点，等待健康和心跳 |

### 配置

所有应用配置使用 `SUNCROW_*` 命名空间。最重要的变量：

| 变量 | 用途 |
| --- | --- |
| `SUNCROW_BIND_ADDR` | 控制台绑定地址，默认 `0.0.0.0` |
| `SUNCROW_RUNNER_TOKEN` | 控制面与 Runner 的共享密钥 |
| `POSTGRES_PASSWORD` | Compose 栈使用的 PostgreSQL 密码 |
| `SUNCROW_SECRET_KEY` | 可选加密密钥；为空时在 `keys/` 下生成 |
| `SUNCROW_SANDBOX` | 默认 `required`；`off` 是显式降级模式 |
| `SUNCROW_GEOIP_DB` | 可选 MaxMind 兼容 MMDB；否则自动下载并每周更新 DB-IP Lite |
| `SUNCROW_ASSET_AUTO_ENRICH` | 后台 DNS/HTTP 补全，默认开启 |
| `SUNCROW_DOH_RESOLVER` | fake-IP 环境（198.18/15）下用 DoH 回补真实地址，默认 `https://dns.alidns.com/resolve`，`off` 关闭 |
| `SUNCROW_OTX_API_KEY` | 可选，启用 AlienVault OTX 被动 DNS，作为根域发现的额外来源 |
| `SUNCROW_NOISE_PROFILE` | 目标请求节奏：`off`、`quiet`、`balanced`、`aggressive` |
| `SUNCROW_LLM_TRUST_FAKE_IP` | 仅用于 Clash/Mihomo fake-IP DNS；永远不放行 IP 字面量或明文 HTTP |

完整列表见 [`.env.example`](.env.example)，部署细节见 [`INSTALL.md`](INSTALL.md)。

### 备份与重置

```bash
./scripts/backup.sh          # PostgreSQL、./data 和 ./keys
./scripts/backup.sh --with-data
./reinstall.sh               # 备份、输入 RESET、重新安装
```

丢失 `keys/` 会导致数据库中的加密密钥无法恢复。

## 安全

- 仅对你拥有或获得明确授权的系统使用 Suncrow。
- 控制台保持私有，不要直接暴露到公网。
- 把初始化令牌、`SUNCROW_RUNNER_TOKEN`、数据库密码和模型 Key 当作机密。
- 对不可信目标保持 Docker 沙箱和出站策略开启。
- 在报告或处置前复核发现与抓取到的证据。
- 安全问题请按 [`SECURITY.md`](SECURITY.md) 私下报告。

## 项目结构

```text
cmd/                 Go 入口
agent/               规划器、Worker 与证据工作流
server/              HTTP API、编排与认证
sandbox/             Docker 隔离与出站策略
db/                  PostgreSQL schema 与存储
web/                 Next.js 操作台
docs/                设计、运维与安全文档
skills/              内置智能体技能
```

## 文档

- [安装与排障](INSTALL.md)
- [架构说明](docs/ARCHITECTURE.md)
- [AI 执行护栏](docs/ai-guardrails.zh-CN.md)
- [只读 MCP Server](docs/mcp-server.zh-CN.md)
- [资产入库钩子](docs/asset-ingest-hooks.zh-CN.md)
- [资产资源域设计](docs/asset-resource-planes-design.zh-CN.md)（含交互预览）
- [扫描面路线图](docs/scan-plane-roadmap.zh-CN.md)
- [扫描内容质量评测](docs/scan-content-quality.zh-CN.md)
- [安全策略](SECURITY.md)
- [贡献指南](CONTRIBUTING.md)
- [项目来源](docs/UPSTREAM.md)
- [更新日志](CHANGELOG.md)

## 许可证与归属

Suncrow 使用 **GNU Affero General Public License v3.0 (AGPL-3.0)** 发布，详见
[`LICENSE`](LICENSE)。版权归属与上游基线记录在 [`NOTICE`](NOTICE)。Suncrow 独立维护，
与上游维护者没有隶属或背书关系。

Suncrow 是攻防安全工具。请只在约定范围和授权规则内使用。
