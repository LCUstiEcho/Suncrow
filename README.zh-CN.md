<p align="center">
  <picture>
    <source srcset="web/public/logo.svg" type="image/svg+xml">
    <img src="web/public/logo.png" alt="Suncrow" width="132" height="132">
  </picture>
</p>

<h1 align="center">Suncrow · 金乌</h1>

<p align="center">
  <strong>让每一次自主测试，都留下可验证的证据。</strong>
</p>

<p align="center">
  自托管的攻击面情报与 AI 驱动渗透测试平台。<br>
  规划器负责探索，Worker 执行真实工具，每一条漏洞结论都绑定到可证明它的资产与流量。
</p>

<p align="center">
  <img alt="版本" src="https://img.shields.io/badge/version-0.1.0--dev-06b6d4?style=flat-square">
  <a href="LICENSE"><img alt="许可证：AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-0284c7?style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/LCUstiEcho/Suncrow/ci.yml?branch=main&style=flat-square"></a>
  <img alt="Go 1.26.11" src="https://img.shields.io/badge/Go-1.26.11-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="状态：早期开发" src="https://img.shields.io/badge/status-early%20development-f59e0b?style=flat-square">
</p>

<p align="center">
  <a href="#安装方式">快速开始</a> ·
  <a href="INSTALL.md">安装指南</a> ·
  <a href="#架构">工作原理</a> ·
  <a href="#配置">配置</a> ·
  <a href="#安全">安全</a>
</p>

<p align="center">
  <a href="README.md">English</a> | <a href="README.zh-CN.md"><strong>简体中文</strong></a>
</p>

Suncrow 是一个面向授权安全测试的独立开源平台。它把 AI 规划/执行运行时、以证据为中心的漏洞
工作流、Docker 执行边界和单一 PostgreSQL 事实源整合到同一个 Web 控制台中。

> **状态：早期开发阶段。** 当前代码已经提供 Agent 运行时、控制台、证据模型、容器执行栈和
> 原生扫描面（作业、定时计划、分布式节点、AI 扫描工具和作业级资产差异）。FOFA 资产源、
> httpx 截图、外部扫描结果导入和端口/服务历史已落地；控制面高可用仍属于路线图。请勿把
> 本 README 理解为所有描述中的功能均已实现。

## 名字的含义

**Suncrow** 由 Sun 与 Crow 组成，取意“金乌”——中国神话中的太阳之鸟。太阳代表目标与真相：
清晰、曝光、单一事实源；乌鸦代表执行者：警觉、适应、群体协作。标识也沿用这层含义——四只鸟
围绕同一个日核飞行。

## 为什么选择 Suncrow

- **证据优先，而不是猜测。** 漏洞结论必须绑定抓包、响应或命令输出。
- **单一事实源。** 资产、任务、观测和漏洞统一汇入 PostgreSQL。
- **自主执行，但保留刹车。** 范围校验、审批门、预算、熔断开关和沙箱隔离位于每个自主动作之前。
- **统一产品界面。** 控制台、API、认证层和执行运行时共用 Suncrow 的身份与配置模型。
- **默认开放。** Suncrow 使用 AGPL-3.0 许可证，全链路保持可审计、可检查。

## 当前能力

- 支持 Anthropic 或 OpenAI 兼容模型提供商的 AI 规划与 Worker 执行。
- 服务商预设支持单屏 Key 配置、Chat 与 Agent 工具调用双重检测，以及持久化的余额/用量卡片；
  厂商公开时显示滚动 5 小时、周与月额度。页面可见时每 5 分钟自动刷新额度，对话与工具测试
  按需手动触发。
- 额度感知的故障转移会跳过明确耗尽且结果新鲜的配置，直到报告的重置时间。
- 交互任务、Agent 会话、漏洞、证据和人工复核工作流。
- 目标范围校验、审批门、运行预算和任务隔离控制。
- 通过 `suncrow-runner`、每任务 Worker 和出口代理实现 Docker 执行边界。
- 流量捕获、回放和请求/响应证据，用于可验证的漏洞结论。
- 内置常见侦察与测试工具，包括 ProjectDiscovery 常用工具、`ffuf`、`dalfox`、`sqlmap`
  和 BBOT。
- 通过 Next.js 控制台访问 PostgreSQL 中的资产与漏洞工作区。
- 资产元数据补全：域名的 DNS 记录与 URL 主机的 HTTP 状态、标题和内容长度；HTTP 探测在关联
  任务的目标范围内执行。缺失的 DNS/HTTP 数据由后台自动补全，资产抽屉显示各通道状态并支持
  手动重试。
- 原生扫描作业、cron 计划、隔离的扫描引擎镜像和本机/远程扫描节点，以及面向外部扫描器的
  结果导入。

## 界面结构

侧边栏按“做事 → 对象 → 自动化 → 工具 → 基础设施 → 配置”组织：

- **功能**：总览、对话、任务、发现
- **资产**：资产、企业
- **扫描**：作业、计划、节点、工作流
- **运行时**：工作空间、浏览器、流量、工具执行、LLM 录制
- **内网代理**：代理节点、网络覆盖
- **系统**：模型、智能体、MCP、技能、工具、拦截、消息中心、审批记录、用户管理、登录审计、
  系统日志、系统配置

总览页路径为 `/overview`，旧 `/dashboard` 自动跳转。通知推送与聊天机器人已合并为“消息中心”
（`/system/notify`），页内分为推送渠道、聊天机器人、投递记录和全局设置四个 Tab。

![Suncrow 总览](screenshots/overview.zh-CN.png)

*总览：跨对象状态、扫描面、资产与 Token 消耗。*

![消息中心](screenshots/message-center.zh-CN.png)

*消息中心：推送渠道、聊天机器人、投递记录与全局设置。*

## 界面主题

Suncrow 内置 11 套主题预设，每套都提供亮色与深色两套令牌。在侧边栏底部打开
“偏好设置 → 主题预设”即可切换，顶栏按钮负责在浅色、深色和跟随系统之间循环。
主题只改变颜色、表面、圆角和图表色，不会改变路由、数据或权限；选择保存在 Cookie 中，
并在首屏绘制前应用，不会出现颜色闪烁。

| 主题 | `theme_preset` | 风格 |
| --- | --- | --- |
| Suncrow Mono | `default` | 中性黑白灰，默认配色。 |
| Suncrow Aurora | `suncrow-aurora` | 深色底配亮青色强调，带霓虹感。 |
| Suncrow Citrus | `suncrow-citrus` | 橙色强调，整体更轻快。 |
| Suncrow Cyan | `suncrow-cyan` | 冷青色强调，保留中性的明暗底。 |
| Suncrow Dawn | `suncrow-dawn` | 玫瑰与蜜桃色的晨光，搭配暖象牙底。 |
| Suncrow Dusk | `suncrow-dusk` | 靛蓝与紫色暮光，叠加柔和的蓝紫微光。 |
| Suncrow Ember | `suncrow-ember` | 陶土红与余烬橙，落在温暖的石质底色上。 |
| Suncrow Gold | `suncrow-gold` | 与铜质标识呼应的暖铜 / 金色配色。 |
| Suncrow Iris | `suncrow-iris` | 柔和紫色强调和圆润表面。 |
| Suncrow Jade | `suncrow-jade` | 安静的茶绿与松柏色，带一点矿物冷感。 |
| Suncrow Signal | `suncrow-signal` | 高对比红橙色强调和硬朗边界。 |

下面是全部主题的亮色 / 深色对比图（同一页面、同一组演示数据），点击主题名展开：

<details>
<summary><strong>Suncrow Mono</strong> · 中性黑白灰</summary>

![Suncrow Mono 亮色与深色对比](screenshots/themes/default.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Aurora</strong> · 深色霓虹</summary>

![Suncrow Aurora 亮色与深色对比](screenshots/themes/suncrow-aurora.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Citrus</strong> · 轻快橙</summary>

![Suncrow Citrus 亮色与深色对比](screenshots/themes/suncrow-citrus.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Cyan</strong> · 冷青</summary>

![Suncrow Cyan 亮色与深色对比](screenshots/themes/suncrow-cyan.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Dawn</strong> · 晨光玫瑰</summary>

![Suncrow Dawn 亮色与深色对比](screenshots/themes/suncrow-dawn.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Dusk</strong> · 暮光靛紫</summary>

![Suncrow Dusk 亮色与深色对比](screenshots/themes/suncrow-dusk.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Ember</strong> · 陶土余烬</summary>

![Suncrow Ember 亮色与深色对比](screenshots/themes/suncrow-ember.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Gold</strong> · 暖铜金</summary>

![Suncrow Gold 亮色与深色对比](screenshots/themes/suncrow-gold.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Iris</strong> · 柔和紫</summary>

![Suncrow Iris 亮色与深色对比](screenshots/themes/suncrow-iris.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Jade</strong> · 茶绿松柏</summary>

![Suncrow Jade 亮色与深色对比](screenshots/themes/suncrow-jade.zh-CN.png)

</details>

<details>
<summary><strong>Suncrow Signal</strong> · 高对比信号</summary>

![Suncrow Signal 亮色与深色对比](screenshots/themes/suncrow-signal.zh-CN.png)

</details>

## 架构

| 组件 | 职责 |
| --- | --- |
| `cmd/suncrow` | 控制平面、API、认证、调度和 Web UI 宿主 |
| `cmd/suncrow-runner` | 带认证的 Docker 执行代理 |
| Worker 容器 | 在资源和网络限制下执行单个任务的命令 |
| 出口代理 | 按范围策略约束出站流量并记录审计证据 |
| `web/` | Next.js 操作控制台 |
| PostgreSQL 16 | 任务、资产、证据和漏洞的持久化事实源 |

默认 Compose 栈在宿主机发布控制台端口 `8787` 和录制代理端口 `8788`。可在 `.env` 中用
`SUNCROW_PUBLISH_PORT` 和 `SUNCROW_PROXY_PUBLISH_PORT` 覆盖宿主机端口，容器内端口始终是
`8787` 和 `8788`。Runner API 在 Compose 网络内部监听 `8789`，不会发布到宿主机。

## 环境要求

### Docker 部署

- Docker Engine 24+ 或 Docker Desktop
- Docker Compose v2
- Docker buildx
- 首次构建镜像建议至少 4 GiB 内存并启用 swap；2 GiB 主机在浏览器或扫描任务同时运行时可能
  因前端、Go 和扫描引擎构建并发而 OOM
- 宿主机端口 `8787` 和 `8788` 可用（或你为 `SUNCROW_PUBLISH_PORT` 和
  `SUNCROW_PROXY_PUBLISH_PORT` 指定的端口）
- 用于 AI 探索的 Anthropic 或 OpenAI 兼容 API Key；也可以在首次登录后配置

### 本地构建

- Go `1.26.11`
- Node.js `22`
- PostgreSQL 16
- 仅当依赖需要时安装 C 工具链

Compose 栈会自动启动 PostgreSQL。单独运行二进制或本地开发需要已有 PostgreSQL 数据库。

## 安装方式

### 方式 1：Docker Compose

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
cp .env.example .env
```

至少设置以下值：

```dotenv
POSTGRES_PASSWORD=replace-with-a-strong-password
SUNCROW_RUNNER_TOKEN=replace-with-openssl-rand-hex-32
```

然后启动：

```bash
docker compose up -d --build
```

访问 <http://localhost:8787>。首次访问时获取一次性初始化令牌：

```bash
docker compose logs suncrow | grep "Setup token"
```

### 方式 2：一键脚本

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
./install.sh
```

按提示选择全 Docker 模式。脚本会创建 `.env`、下载免密钥的 DB-IP Lite 国家库、询问是否构建
本地扫描节点，然后启动整套服务并输出控制台地址。

### 脚本流程

| 脚本 | 用途 | 关键行为 |
| --- | --- | --- |
| `./install.sh` | 首次安装 | 检查 Docker、Compose v2、buildx 和 socket；生成 `.env`；准备扫描节点；下载 GeoIP；构建并启动；等待 `/api/health`。扫描节点构建或启动失败只告警，不阻断面板。 |
| `./update.sh` | 保留数据的升级 | 可选 `git pull --ff-only`；重建面板、runner、worker、proxy 和已启用的扫描节点；低于 4 GiB 内存时先停面板/扫描节点，失败自动恢复；等待面板 health 和扫描节点连续稳定运行。 |
| `./reinstall.sh` | 彻底重置 | 默认先备份，要求输入 `RESET`，删除 Compose 栈、`pgdata`、`.env`、`data/`、`keys/` 和扫描工作目录，然后自动重新执行 `install.sh`。 |
| `./scripts/deploy-kali.ps1` | Kali 远端部署 | 检查 Kali tracked changes；同步 `origin/main`；低内存时停服构建；重建镜像；等待扫描节点稳定和 `/overview` 返回 200。 |

### 方式 3：本地开发

安装 Go、Node.js 和 PostgreSQL 16，创建数据库，然后通过 `SUNCROW_PG_*` 环境变量或
[`config.example.json`](config.example.json) 配置连接。

```bash
cp .env.example .env
./dev.sh
```

`dev.sh` 会启动 `:8787` 的后端、`:8788` 的流量代理和 `:5173` 的前端开发服务器。本地开发
不会启用生产级隔离边界；真实或不可信目标请使用 Docker 部署。

### 方式 4：单二进制

构建内嵌前端资源的后端：

```bash
./build.sh
./start.sh
```

发布目标和打包参数见 [`build.sh`](build.sh) 与 [`INSTALL.md`](INSTALL.md)。

### 预构建镜像

GHCR 镜像尚未发布。在首个发布工作流运行前，`docker-compose.ghcr.yml` 和
`docker pull ghcr.io/lcustiecho/suncrow` 会失败，请使用上面的源码构建方式。

## 配置

应用配置统一使用 `SUNCROW_*` 命名空间。最重要的变量如下：

| 变量 | 用途 |
| --- | --- |
| `SUNCROW_BIND_ADDR` | 控制台绑定地址，默认 `0.0.0.0`（局域网可访问；只允许本机时改为 `127.0.0.1`） |
| `SUNCROW_RUNNER_TOKEN` | 控制平面与 Runner 之间的共享密钥 |
| `POSTGRES_PASSWORD` | Compose 栈使用的 PostgreSQL 密码 |
| `POSTGRES_USER` / `POSTGRES_DB` | PostgreSQL 用户和数据库名，默认 `suncrow` |
| `SUNCROW_SECRET_KEY` | 可选的加密密钥；为空时在 `keys/` 下自动生成 |
| `SUNCROW_SANDBOX` | 默认 `required`；`off` 是显式降级模式 |
| `SUNCROW_GEOIP_DB` | 可选 MaxMind 兼容 MMDB；未设置时自动检测 `<data>/geoip`，默认下载并每周更新 DB-IP Lite |
| `SUNCROW_ASSET_AUTO_ENRICH` | 资产的 DNS/HTTP 自动补全；默认开启，设为 `0` 只关闭后台采集（手动“补全”按钮仍可用） |
| `SUNCROW_NOISE_PROFILE` | 目标请求节流档位：`off`、`quiet`、`balanced`、`aggressive`；Compose 默认 `balanced` |
| `SUNCROW_TARGET_USER_AGENT` | 非 `off` 档位使用的联系型 User-Agent，默认使用 Suncrow 评估标识 |
| `SUNCROW_LLM_PROVIDER` | 可选的默认模型提供商 |
| `SUNCROW_LLM_TRUST_FAKE_IP` | 仅在使用 Clash/Mihomo fake-IP DNS 时设为 `1`，允许 HTTPS 域名解析到 `198.18.0.0/15` |
| `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` | 可选的模型凭据，也可以在 UI 中配置 |

完整变量见 [`.env.example`](.env.example)，部署细节见 [`INSTALL.md`](INSTALL.md)。
`SUNCROW_LLM_TRUST_FAKE_IP` 不会放开 IP 直连或明文 HTTP；服务器未使用 fake-IP
透明代理时应保持关闭。

### LLM 服务商

在 **系统 → 模型** 中配置模型。选择服务商、填入 Key 并点击 **测试 Agent 并添加**；该检测会
真实走完工具调用、工具结果与模型续写，并同时记录 Chat 和工具状态。固定托管预设默认只显示
必要字段，需要时再展开高级设置。已配置卡片显示最近的 Chat 与 Agent 工具检测、剩余余额，以及
厂商公开的 5 小时、周和月用量窗口。页面可见时每 5 分钟自动刷新额度，对话与工具测试需手动
触发。额度明确耗尽且结果新鲜时，池路由会跳过该配置直到报告的重置时间。

服务商支持矩阵、API 约定、OpenCode Go 配置与排查方法见
[`docs/llm-providers.zh-CN.md`](docs/llm-providers.zh-CN.md)。

## Windows / macOS 的 Docker Desktop

Docker Desktop 的绑定挂载可能导致隔离自检失败。叠加桌面端覆盖文件：

```bash
docker compose -f docker-compose.yml -f docker-compose.desktop.yml up -d --build
```

后续命令也要使用同一组 `-f` 参数。如果已有 `keys/` 和 `data/`，切换前需要迁移到命名卷；
详见 [`INSTALL.md`](INSTALL.md#docker-desktop-on-windows-and-macos)。

## 从其他机器访问

控制台默认绑定 `0.0.0.0`，局域网内可直接访问 `http://<主机IP>:8787`。如果只允许本机访问，
在 `.env` 中改回回环地址：

```dotenv
SUNCROW_BIND_ADDR=127.0.0.1
```

```bash
docker compose up -d suncrow
```

默认开放到局域网时，必须用防火墙限制来源，或放在反向代理之后。初始化令牌只保护首次认领，
不保护后续登录。

## 备份

升级或破坏性操作前，备份 PostgreSQL、`./data` 和 `./keys`：

```bash
./scripts/backup.sh
```

需要任务和运行时数据时使用 `--with-data`。丢失 `keys/` 后，数据库中的加密密钥将无法恢复。

## 重装 / 清空环境

想把当前实例恢复到全新状态时，使用：

```bash
./reinstall.sh
```

脚本会先备份数据库、`data/`、`.env` 和 `keys/` 到 `backups/reinstall-*`，然后要求输入 `RESET` 确认。
确认后会删除 Compose 容器、网络、PostgreSQL 的 `pgdata` 卷、`data/`、`keys/`、`.env`、
`scan-work/` 等运行时数据，最后重新执行 `./install.sh`。源码、`skills/`、`backups/` 和
Docker 镜像缓存会保留。

常用选项：

```bash
./reinstall.sh --dry-run    # 只预览将删除的内容
./reinstall.sh --no-backup  # 不备份，直接清空
./reinstall.sh --no-install # 只清空，不自动重装
./reinstall.sh --purge-external # 同时清理 .env 指向仓库外的扫描/工作目录
./reinstall.sh --yes        # 非交互确认；重装时使用默认选项
```

该操作不可恢复。若旧数据还需要保留，先确认 `backups/reinstall-*` 中的数据库、`data` 和
`suncrow-secrets-*.tar.gz` 已生成。

## 安全

- 仅在你拥有或获得明确授权的系统上使用 Suncrow。
- 保持控制台私有，不要直接暴露到公网。
- 把初始化令牌、`SUNCROW_RUNNER_TOKEN`、数据库密码和模型密钥视为机密。
- 对不可信目标保持 Docker 沙箱和出口策略启用。
- 在报告或处置前复核漏洞和捕获到的证据。
- 按 [`SECURITY.md`](SECURITY.md) 的说明私下报告安全问题。

## 项目结构

```text
cmd/                 Go 入口
agent/               规划器、Worker 和证据工作流
server/              HTTP API、调度和认证
sandbox/             Docker 隔离与出口策略执行
db/                  PostgreSQL 模式和存储层
web/                 Next.js 操作控制台
docs/                设计、运维和安全文档
skills/              内置 Agent Skills
```

## 文档

- [安装与故障排查](INSTALL.md)
- [架构说明](docs/ARCHITECTURE.md)
- [安全策略](SECURITY.md)
- [贡献指南](CONTRIBUTING.md)
- [项目来源与维护策略](docs/UPSTREAM.md)
- [更新日志](CHANGELOG.md)

## 许可证与归属

Suncrow 使用 **GNU Affero General Public License v3.0（AGPL-3.0）** 发布，详见
[`LICENSE`](LICENSE)。

Suncrow 派生自一个 AGPL-3.0 上游项目。版权归属和准确的上游基线记录在 [`NOTICE`](NOTICE)。
Suncrow 独立维护，与上游维护者不存在背书或隶属关系。

Suncrow 是进攻性安全工具，只能在约定范围和交战规则内使用。
