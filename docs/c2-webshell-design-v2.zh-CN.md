# Suncrow 后渗透访问面（Access Plane）设计 v2

> 调研对象：`Sycun/CyberStrikeAI`（`main`，核对时的内容树
> `1493410a33ffe4bacc0e9392e3770eebddc12f9f`，2026-12-08）
>
> v1 的问题不是某个字段，而是把两种执行模型硬压成一个 Provider 接口，又把审批画成同步流程。
> v2 的目标是：**砍掉不必要的复杂度，把能落地的安全闭环做实。**

---

## 0. 结论

Suncrow 不做“内置 C2 产品”，做后渗透的**访问面（Access Plane）**：

- WebShell 原生接入。
- C2 只接 Sliver，先写适配器，不先造通用 Provider 框架。
- 所有动作统一进 `postex_actions` 账本，异步队列执行，支持 `unknown` 和人工对账。
- 授权、审批、证据、AI 工具是统一层；执行模型和传输协议保持分离。

### 0.1 v2 砍掉了什么

| 砍掉 | 原因 | 替代 |
| --- | --- | --- |
| Mythic 适配器 | 没有真实需求时是双倍维护、双倍测试、双倍安全评审 | 只承诺 Sliver；第二个 provider 有客户需求再做 |
| 原生 HTTP beacon | 自研成本高、安全责任大，和“访问面”定位不符 | 外部 C2 provider；确有实验室需求再单独立项 |
| 通用 Provider 框架 | 现在只有一个 provider，抽象一定是错的 | Sliver-first，按能力拆接口，第二个 provider 出现后再抽 |
| 同步审批流水线 | API 立即返回和“等待审批后执行”不能同时成立 | 异步队列 + dispatcher + lease + `unknown` |
| `sessions` 表名/导航 | 与任务详情的 Sessions（main/worker 会话段）撞车 | `postex_sessions`，UI 叫 **Access** |
| 账本级联删除 | 删 session 会删证据，和证据链卖点冲突 | append-only + `ON DELETE RESTRICT` + 软删除 |
| AI `manage_webshell` 增删改 | AI 会接触 URL/密码，违反“AI 不接触凭据” | AI 只列/执行；连接管理只走人类 UI/API |
| Runner 侧 WebShell（P1） | panel 上的 pinned dialer 管不到 Runner 的出站，半成品会制造假安全感 | P1 只做 panel-direct；Runner 传输放到 P5，带签名目标策略 |
| Pivot / SOCKS / portfwd | 范围过大，和现有 Runner/egress 重叠 | 用 Runner 的 tunnel/egress；C2 只展示 provider 能力，不接入流量链路 |

### 0.2 保留什么

- CyberStrikeAI 值得借鉴的：会话/任务/事件对象划分、WebShell 的 OS/编码探测、HTTP beacon 的 404 伪装和 AES-GCM 细节。
- Suncrow 已有的：公司授权、任务 scope、资产图谱、intercept 审批、target gate、secret column、evidence、audit、Runner。
- v1 正确的方向：fail closed、L1–L5 风险分级、动作/产物/finding 关联、Sliver 独立进程集成。

---

## 1. CyberStrikeAI 调研

### 1.1 功能地图

| 模块 | 能力 | 主要代码 |
| --- | --- | --- |
| C2 Listener | 创建、启动、停止、删除；`tcp_reverse`、`http_beacon`、`https_beacon`、`websocket` | `internal/c2/listener*.go`、`internal/c2/manager.go` |
| C2 Session | 上线、心跳、sleep/jitter、备注、杀死、删除 | `internal/c2/manager.go`、`internal/database/c2.go` |
| C2 Task | `exec/shell/pwd/cd/ls/ps/kill_proc/upload/download/screenshot/sleep/exit/self_delete/port_fwd/socks_start/socks_stop/load_assembly/persist` | `internal/c2/types.go`、`internal/c2/manager.go` |
| C2 Payload | oneliner、交叉编译 beacon、下载、产物登记 | `internal/c2/payload_builder.go`、`internal/c2/payload_oneliner.go` |
| C2 Profile | Malleable Profile：UA、URI、请求/响应头、body 模板、jitter | `internal/database/c2.go` |
| C2 Event | listener/session/task/payload/opsec 事件，SSE 推送 | `internal/c2/eventbus.go` |
| WebShell 连接 | URL、类型、方法、参数名、密码、编码、OS、备注、项目归属 | `internal/database/webshell.go` |
| WebShell 执行 | 表单参数注入，GET/POST，响应解码 | `internal/handler/webshell.go` |
| WebShell 文件 | list/read/write/delete/mkdir/rename/upload/upload_chunk | `internal/handler/webshell.go` |
| WebShell 探测 | 一条命令区分 Windows/POSIX，结果回写连接 | `internal/handler/webshell_probe.go` |
| WebShell AI | 连接上下文、工具清单、历史会话、按连接持久化 | `internal/handler/webshell_context.go`、`internal/app/app.go` |
| 审批 | 危险 C2 任务写入 `hitl_interrupts` 并轮询等待 | `internal/app/c2_hitl_bridge.go` |

### 1.2 C2 的数据模型

CyberStrikeAI 的 C2 是典型“六表模型”：

```text
c2_listeners   监听器：bind_host/bind_port/profile/encryption_key/implant_token/status
c2_sessions    会话：implant_uuid/hostname/username/os/arch/pid/is_admin/ip/sleep/jitter
c2_tasks       任务：session_id/task_type/payload_json/status/result/approval_status
c2_files       文件：session_id/task_id/direction/remote_path/local_path/sha256
c2_events      事件：level/category/session_id/task_id/message/data
c2_profiles    通信模板：user_agent/uris/request_headers/response_headers/body_template
```

设计要点：

- 文本主键带前缀（`l_`、`s_`、`t_`、`f_`、`e_`、`p_`），便于日志和 API 识别。
- 大字段放 JSON 文本，避免频繁加列；监听器密钥、implant token 不进前端 JSON。
- 会话按 `implant_uuid` 唯一，重连时更新心跳，而不是新建会话。
- 任务用数据库队列 + 内存事件总线：持久化靠表，实时通知靠 SSE/WS。
- 删除 listener 级联删除 session/task/file/event。

### 1.3 WebShell 的实现

连接模型很轻：

```text
webshell_connections
  id, project_id, url, password, type, method, cmd_param, remark, encoding, os, created_at
webshell_connection_states
  connection_id, state_json, updated_at
```

命令执行就是把连接字段拼成表单：

```text
POST <url>
Content-Type: application/x-www-form-urlencoded

pass=<password>&<cmd_param>=<command>
```

GET 模式则把同样的参数拼到 query string。文件操作本质是把 `list/read/write/...`
翻译成目标 OS 的 shell 命令，再走同一个命令通道：

- Linux：`ls -la`、`cat`、`echo <b64> | base64 -d > file`、`rm -f`、`mv -f`、`mkdir -p`
- Windows：`dir /a`、`type`、PowerShell `[IO.File]::WriteAllBytes`、`del /q /f`、`move /y`、`md`

三个很实用的细节：

1. **OS 探测**：`echo :OSPROBE_%OS%:END`。Windows cmd 展开 `%OS%` → `Windows_NT`，
   POSIX shell 原样回显 `%OS%`。
2. **编码处理**：`auto/utf-8/gbk/gb18030`，auto 先试 UTF-8，失败再用 GB18030 兜底。
3. **AI 上下文**：把连接 ID、备注、目标 OS、推荐命令集、编码、可用工具注入模型提示词。

### 1.4 安全缺口

| 问题 | 代码证据 | 风险 | Suncrow 的对策 |
| --- | --- | --- | --- |
| WebShell 密码明文入库 | `internal/database/webshell.go` 直接存取 `password` | 数据库/备份泄露即失守 | secret column AES-GCM + API 只返回 `secret_set` |
| HTTP 客户端默认 `InsecureSkipVerify: true` | `internal/handler/webshell.go` 构造函数 | 中间人可劫持会话 | 默认校验；`insecure` 只给 SystemAdmin + 持续警告 |
| WebShell 执行不经过目标范围门禁 | `Exec`/`FileOp` 只校验 URL scheme | 可打非授权目标 | `PinnedDialerDirect` + `GateRenderedURL` + scope 校验 |
| MCP `webshell_exec` 只按 `connection_id` 取连接 | `internal/app/app.go` 中 `db.GetWebshellConnection(cid)` 后直接执行 | 资源级 ACL 可能被绕过 | 统一在 `postex.Service` 做资源 ACL |
| WebShell 执行没有 HITL | 前端 `POST /api/webshell/exec` 直接执行 | 人工/AI 都可无审批写文件、删文件 | L3+ 审批 + 异步队列 |
| C2 `exec/shell` 不算危险任务 | `IsDangerousTaskType` 只列部分任务 | 任意命令执行绕过 C2 HITL | 按命令内容 + provider task type + 目标分级 |
| 单机 listener + SQLite | 内存 `runningListeners`、`data/*.db` | 多实例冲突、HA 困难 | 不做原生 listener；Sliver 自己管理 |
| 没有资产/证据模型 | 只有 `project_id` | 结果无法直接进报告/复盘 | `postex_actions` + `postex_artifacts` + finding 关联 |

### 1.5 借鉴与不借鉴

**借鉴：**

- 会话/任务/事件的对象划分。
- WebShell 的 OS 探测、编码兜底、文件命令构造。
- HTTP beacon 的 404 伪装、恒定时间 token、AES-GCM 信封、首次上线事件去重（仅作为未来设计参考，不在 v2 实现）。
- 把高风险动作桥接到统一审批流。

**不借鉴：**

- 单机 SQLite + 进程内 listener。
- 密码明文和默认跳过 TLS。
- 只按 `connection_id` 做授权。
- 用 `project_id` 代替公司/授权/任务/资产。
- 把执行结果留在任务表里，而不是独立账本。

---

## 2. Suncrow 现状与约束

### 2.1 可复用的底座

| 能力 | 现有实现 | 在本设计中的用途 |
| --- | --- | --- |
| 公司与授权 | `companies`、`company_scope`、`company_authorizations` | 会话归属、授权窗口、scope snapshot |
| 资产图谱 | `assets`、`task_scope`、`task_asset_links` | 会话绑定资产、动作范围校验 |
| 任务/探索图 | `tasks`、`explorations`、`activity` | 会话挂任务、动作写活动/证据 |
| 审批 | `intercept`、`intercept_rules`、`intercept_pending` | 动作审批、超时拒绝 |
| 目标门禁 | `intercept.PinnedDialerDirect`、`RedirectCheck`、`GateRenderedURL` | WebShell HTTP 目标校验、防 DNS rebinding/重定向 |
| 流量与证据 | `traffic`、`evidence.Store`、`traffic_evidence_snapshots` | 作为存储/哈希/保留模式的参考；session artifact 需要独立 store |
| 秘密管理 | `db/secrets.go` AES-256-GCM | WebShell 密码/cookie、Sliver mTLS 凭据 |
| 远程 Agent | `runners`、mTLS link、yamux、`runner_control_outbox` | 未来的 Runner 传输；v2 的 P1 不用 |
| 审计 | `audit_events`、`recordAuditTx` | 生命周期与高危操作审计 |
| 权限 | `server/perm`：`View/Operate/ApproveTask/ApprovePolicy/SystemAdmin` | 路由与动作授权 |
| Agent 工具 | `agent.ToolSet`、`BuiltinToolSeeds`、`ToolResolve` | 注册 Access 工具并按 Agent 绑定 |

### 2.2 两套远程执行语义

Suncrow 已经有两套“远程执行”，必须区分：

- **Runner / Remote Agent**：已授权的基础设施节点，用于扫描、代理、远程 worker。它是“我们自己的执行节点”。
- **Access Session**：目标环境中的 WebShell/C2 会话。它是“被测试目标上的访问通道”。

两者可以复用链路和调度代码，但不能共用信任模型：Runner 是平台资产，Access Session 是目标资产；
前者按公司授权绑定，后者还要额外按任务 scope、资产和动作审批约束。

### 2.3 命名冲突

Suncrow 已经有：

- `main_sessions`：任务的 main-agent 会话段。
- `user_sessions`：登录会话。
- `side_question_sessions`：侧问会话。
- 任务详情里的 `Sessions` tab（`web/src/app/(main)/function/tasks/detail/page.tsx:62`）。

所以 v2 统一改名：

- 表：`postex_sessions`、`postex_actions`、`postex_artifacts`。
- UI：**Access**（Target Access / Shells）。
- 任务详情：`Access` tab，不再新增第二个 `Sessions` tab。
- Agent 工具：`access_*`，不再用泛化的 `session_*`。

### 2.4 目标与非目标

**目标：**

- 让操作员在一个界面里管理 WebShell 和 Sliver 会话，并始终看到目标、授权、任务上下文。
- 让 AI 能安全地使用这些通道：只接受 `postex_session_id`，不接触密码/密钥。
- 让每个动作都能进入证据链：命令、输出、文件、审批人、时间、哈希。
- 让禁用/清理可执行：全局开关、公司急停、会话软关闭、payload 清理。

**非目标（v2 明确不做）：**

- 不做 Mythic/第二个 C2 provider。
- 不做原生 beacon、payload 投递、持久化、凭据抓取、横向移动自动化。
- 不做 C2 pivot/SOCKS 网关。
- 不做 Runner 侧 WebShell（P5 再评估）。
- 不把 C2 listener 暴露在 panel Web 端口。

---

## 3. 关键决策

### D1：做“访问面”，不做“单体 C2”

统一的是**会话、动作、审批、证据、UI**；不统一的是**传输协议和执行模型**。
WebShell 是 HTTP 请求-响应；Sliver 有 interactive session 和 beacon 两种模型。

### D2：Sliver only，先写适配器，不先造框架

P4 只接 Sliver。`postex/c2.go` 定义窄接口，`postex/sliver.go` 直接实现。
等第二个 provider 真实出现，再抽通用接口；现在抽一定是错的。

Mythic、原生 beacon 不在路线图承诺内，只在“未来可选”里保留一句。

### D3：所有动作统一入队，执行模型分开

- 所有动作先写 `postex_actions`，状态 `queued` 或 `awaiting_approval`。
- dispatcher 用 `FOR UPDATE SKIP LOCKED` + lease 领取。
- WebShell 是同步 HTTP，但仍在 dispatcher 里执行。
- Sliver interactive session 走流式执行；beacon 走入队 + 轮询。
- 崩溃/响应丢失 → `unknown`，不自动重试非幂等动作。

### D4：授权在 dispatch 前重新计算

不能只在创建连接/接入会话时校验一次。每次 dispatch 都要重新检查：

1. 功能开关和 policy epoch。
2. 公司授权是否在有效窗口内。
3. 目标是否在授权 `scope_snapshot` 和 task/conversation scope 内。
4. 会话/资产归属是否 confirmed。
5. session 是否 active，provider 是否 healthy。
6. 审批是否满足。

这对应 Suncrow 现有的“pin at dial time”思想：**决策必须在真正发包/下发任务前再做一次。**

### D5：账本 append-only，动作存快照

`postex_actions` 不级联删除，不做原地改历史。每个动作存：

- `company_id`、`asset_id`、`authorization_id` 快照。
- `task_name_snapshot`、`conversation_title_snapshot`。
- `target_host`、`target_port`。
- 审批人/审批时间快照。

这样任务删除、资产合并、授权轮换、会话重绑都不会改变历史证据。

### D6：目标门禁要有 bridge；C2 出站不假装能 pin

- WebShell：`postex_session → asset/connection URL → Target`，然后 `GateRenderedURL` +
  `PinnedDialerDirect("postex_webshell")`。
- C2：Suncrow 不 dial，命令由 Sliver 发。只能做公司/资产/任务/授权归属校验，
  不能宣称 dial-time pin。需要在文档和 UI 里明确写出来。

### D7：AI 只认 action/session id

Agent 工具只接受：

- `postex_session_id`
- `action_id`
- 命令/路径/内容等业务参数

不接受：

- 任意 URL
- 密码/密钥/token
- provider 端点
- 原始 HTTP 模板

连接管理（`manage_webshell`）不注册给任何 Agent，只走人类 UI/API。

### D8：默认关闭，显式启用

- 全局 `access.enabled=false`。
- C2 额外 `c2.enabled=false`。
- 公司级 `access_enabled` 需要显式开启（v2 先用 `settings` 的 `access.company.<id>`，后续再建表）。
- 没有 active `company_authorizations` 时，只允许查看历史，不允许新动作。

### D9：命名统一

表用 `postex_*`，UI 用 Access，API 用 `/api/access/*`。不再新增全局 `Sessions` 导航。

---

## 4. 总体架构

```mermaid
flowchart LR
    U["Web Console / API / Agent"] --> API["Suncrow API"]
    API --> SVC["postex.Service<br/>访问面服务"]
    SVC --> GATE["Policy Gate<br/>开关 + 公司授权 + scope + 资产 + attribution"]
    SVC --> RISK["Risk Classifier<br/>L1-L5"]
    RISK --> APPR["Intercept Approval<br/>intercept_pending + expires_at"]
    SVC --> LEDGER["postex_actions<br/>append-only 账本"]
    LEDGER --> DISP["Dispatcher<br/>SKIP LOCKED + lease"]
    DISP --> WS["WebShell Transport<br/>HTTP + target gate"]
    DISP --> SLIVER["Sliver Adapter<br/>gRPC"]
    WS --> TARGET["Target HTTP(S)"]
    SLIVER --> EXT["Sliver Server"]
    DISP --> ART["postex_artifacts<br/>hash + storage"]
    DISP --> ACT["activity<br/>compact events"]
    DISP --> AUDIT["audit_events"]
    DISP --> SSE["SSE / LISTEN-NOTIFY"]
    SVC --> PG["PostgreSQL"]
```

核心原则：

- **PG 是授权、审批、证据的事实源**；Sliver 是它自己运行时状态的事实源。
- **UI 不直接发包**：所有动作走 `postex.Service`。
- **dispatcher 是唯一执行入口**：API/Agent 只入队，不直接调用 transport。
- **执行与证据分离**：执行可以失败/未知，账本必须留下。

---

## 5. 领域模型

### 5.1 实体关系

```mermaid
erDiagram
    companies ||--o{ webshell_connections : owns
    companies ||--o{ c2_providers : may_own
    companies ||--o{ c2_listeners : may_own
    companies ||--o{ postex_sessions : may_own
    companies ||--o{ postex_actions : snapshots
    assets ||--o{ postex_sessions : targets
    assets ||--o{ postex_actions : snapshots
    webshell_connections ||--o{ postex_sessions : provides
    c2_providers ||--o{ c2_listeners : manages
    c2_providers ||--o{ c2_payloads : builds
    c2_listeners ||--o{ postex_sessions : hosts
    postex_sessions ||--o{ postex_actions : records
    postex_sessions ||--o{ postex_artifacts : produces
    postex_actions ||--o{ postex_artifacts : attaches
    postex_actions ||--o| intercept_pending : approved_by
    findings ||--o{ finding_postex_actions : cites
    postex_actions ||--o{ finding_postex_actions : supports
```

### 5.2 表设计

> 建议作为 `db/migrations/0058_postex_plane.sql` 引入。实际实现按仓库迁移规范拆小步，
> 但下面的表/约束/索引是一次评审的完整目标。

#### 5.2.1 Sliver Provider

```sql
CREATE TABLE c2_providers (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'sliver'
                      CHECK (kind IN ('sliver')),
    -- NULL = shared platform infrastructure; non-NULL = dedicated to one company.
    company_id      BIGINT REFERENCES companies(id) ON DELETE RESTRICT,
    endpoint        TEXT NOT NULL,
    -- Sealed JSON: operator mTLS cert/key/CA. Never returned by list/get.
    credential      TEXT NOT NULL DEFAULT '',
    tls_mode        TEXT NOT NULL DEFAULT 'verify'
                      CHECK (tls_mode IN ('verify','pinned')),
    tls_fingerprint TEXT NOT NULL DEFAULT '',
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    status          TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','healthy','degraded','disabled')),
    last_error      TEXT NOT NULL DEFAULT '',
    last_checked_at TIMESTAMPTZ,
    last_synced_at  TIMESTAMPTZ,
    version         TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (name),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);
```

`endpoint` 不是目标资产，属于平台基础设施。它需要独立的 SSRF 防护和 allowlist，
不能复用公司 target gate；但也不能允许任意用户填写。

#### 5.2.2 Sliver Listener（镜像）

```sql
CREATE TABLE c2_listeners (
    id                  BIGSERIAL PRIMARY KEY,
    provider_id         BIGINT NOT NULL REFERENCES c2_providers(id) ON DELETE RESTRICT,
    external_id         TEXT NOT NULL DEFAULT '',
    company_id          BIGINT REFERENCES companies(id) ON DELETE RESTRICT,
    attribution_status  TEXT NOT NULL DEFAULT 'unattributed'
                          CHECK (attribution_status IN ('unattributed','confirmed','rejected')),
    name                TEXT NOT NULL,
    protocol            TEXT NOT NULL DEFAULT '',
    bind_host           TEXT NOT NULL DEFAULT '',
    bind_port           INT CHECK (bind_port BETWEEN 1 AND 65535),
    callback_host       TEXT NOT NULL DEFAULT '',
    profile             TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'unknown'
                          CHECK (status IN ('unknown','stopped','starting','running','stopping','error','deleted')),
    config              JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_error          TEXT NOT NULL DEFAULT '',
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (attribution_status <> 'confirmed' OR company_id IS NOT NULL)
);

CREATE UNIQUE INDEX c2_listeners_external_uq
    ON c2_listeners (provider_id, external_id)
    WHERE external_id <> '';
```

这是 Sliver `GetJobs` 的镜像，不是 Suncrow 自己 bind 的 listener。原生 listener 已从 v2 砍掉。

#### 5.2.3 Payload

```sql
CREATE TABLE c2_payloads (
    id                  BIGSERIAL PRIMARY KEY,
    provider_id         BIGINT NOT NULL REFERENCES c2_providers(id) ON DELETE RESTRICT,
    listener_id         BIGINT REFERENCES c2_listeners(id) ON DELETE SET NULL,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    authorization_id    BIGINT NOT NULL
                          REFERENCES company_authorizations(id) ON DELETE RESTRICT,
    name                TEXT NOT NULL DEFAULT '',
    os                  TEXT NOT NULL DEFAULT '',
    arch                TEXT NOT NULL DEFAULT '',
    format              TEXT NOT NULL DEFAULT '',
    sha256              TEXT NOT NULL DEFAULT '',
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    storage_uri         TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'building'
                          CHECK (status IN ('building','ready','distributed','expired','deleted','failed')),
    scan_status         TEXT NOT NULL DEFAULT 'unscanned'
                          CHECK (scan_status IN ('unscanned','clean','infected','error')),
    download_count      INT NOT NULL DEFAULT 0,
    last_downloaded_at  TIMESTAMPTZ,
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at          TIMESTAMPTZ
);
```

payload 是最高风险的产物，必须绑定公司 + 授权；下载要审计，不能进 AI 上下文。

#### 5.2.4 WebShell 连接

```sql
CREATE TABLE webshell_connections (
    id                  BIGSERIAL PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id            BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    name                TEXT NOT NULL,
    url                 TEXT NOT NULL,
    shell_type          TEXT NOT NULL DEFAULT 'php'
                          CHECK (shell_type IN ('php','asp','aspx','jsp','custom')),
    method              TEXT NOT NULL DEFAULT 'POST'
                          CHECK (method IN ('GET','POST')),
    cmd_param           TEXT NOT NULL DEFAULT 'cmd',
    -- Sealed JSON: password, cookies, extra headers. Never returned by list/get.
    secret              TEXT NOT NULL DEFAULT '',
    request_template    JSONB NOT NULL DEFAULT '{}'::jsonb,
    response_parser     JSONB NOT NULL DEFAULT '{}'::jsonb,
    encoding            TEXT NOT NULL DEFAULT 'auto'
                          CHECK (encoding IN ('auto','utf-8','gbk','gb18030')),
    target_os           TEXT NOT NULL DEFAULT 'auto'
                          CHECK (target_os IN ('auto','linux','windows')),
    cwd                 TEXT NOT NULL DEFAULT '',
    tls_mode            TEXT NOT NULL DEFAULT 'verify'
                          CHECK (tls_mode IN ('verify','pinned','insecure')),
    tls_fingerprint     TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'unverified'
                          CHECK (status IN ('unverified','online','offline','revoked')),
    last_error          TEXT NOT NULL DEFAULT '',
    last_probe_at       TIMESTAMPTZ,
    last_used_at        TIMESTAMPTZ,
    revoked_at          TIMESTAMPTZ,
    revoked_by          TEXT NOT NULL DEFAULT '',
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (url ~* '^https?://'),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);
```

约束建议：

- `tls_mode='insecure'` 只能由 `SystemAdmin` 设置，并在 UI 上持续显示警告。
- P1 不支持任意 `proxy_url`；需要代理时走平台 egress/Runner（P5）。
- `url` 不允许 userinfo；query 里出现 `pass/pwd/password/token/key` 等键时拒绝保存。
- `asset_id` 在严格模式下必填；宽松模式允许先建连接，但动作前必须绑定资产。
- `secret` 注册为 `secretColumn{"webshell_connections","secret",true,""}`。

#### 5.2.5 访问会话

```sql
CREATE TABLE postex_sessions (
    id                      BIGSERIAL PRIMARY KEY,
    kind                    TEXT NOT NULL CHECK (kind IN ('webshell','c2')),
    session_kind            TEXT NOT NULL
                              CHECK (session_kind IN ('http','interactive','beacon')),
    company_id              BIGINT REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    attribution_status      TEXT NOT NULL DEFAULT 'unattributed'
                              CHECK (attribution_status IN ('unattributed','confirmed','rejected')),
    attributed_by           TEXT NOT NULL DEFAULT '',
    attributed_at           TIMESTAMPTZ,
    webshell_connection_id  BIGINT REFERENCES webshell_connections(id) ON DELETE RESTRICT,
    c2_provider_id          BIGINT REFERENCES c2_providers(id) ON DELETE RESTRICT,
    c2_listener_id          BIGINT REFERENCES c2_listeners(id) ON DELETE SET NULL,
    external_id             TEXT NOT NULL DEFAULT '',
    -- Display context only; authorization scope lives on each action.
    origin_task_id          BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    origin_conversation_id  BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    status                  TEXT NOT NULL DEFAULT 'active'
                              CHECK (status IN ('active','idle','offline','closing','closed','killed','stale')),
    hostname                TEXT NOT NULL DEFAULT '',
    username                TEXT NOT NULL DEFAULT '',
    os                      TEXT NOT NULL DEFAULT '',
    arch                    TEXT NOT NULL DEFAULT '',
    pid                     INT,
    process_name            TEXT NOT NULL DEFAULT '',
    is_admin                BOOLEAN NOT NULL DEFAULT false,
    internal_ip             INET,
    external_ip             INET,
    sleep_seconds           INT NOT NULL DEFAULT 0 CHECK (sleep_seconds >= 0),
    jitter_percent          INT NOT NULL DEFAULT 0 CHECK (jitter_percent BETWEEN 0 AND 100),
    -- Non-secret runtime state: cwd, probe result, last cursor, etc.
    state                   JSONB NOT NULL DEFAULT '{}'::jsonb,
    metadata                JSONB NOT NULL DEFAULT '{}'::jsonb,
    note                    TEXT NOT NULL DEFAULT '',
    owner_user_id           BIGINT REFERENCES users(id) ON DELETE SET NULL,
    first_seen_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_at               TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (kind = 'webshell' AND session_kind = 'http'
            AND webshell_connection_id IS NOT NULL
            AND c2_provider_id IS NULL AND c2_listener_id IS NULL)
        OR
        (kind = 'c2' AND session_kind IN ('interactive','beacon')
            AND c2_provider_id IS NOT NULL
            AND webshell_connection_id IS NULL)
    ),
    CHECK (
        attribution_status <> 'confirmed'
        OR (company_id IS NOT NULL AND asset_id IS NOT NULL)
    )
);

CREATE UNIQUE INDEX postex_sessions_c2_external_uq
    ON postex_sessions (c2_provider_id, external_id)
    WHERE kind = 'c2' AND external_id <> '';

CREATE INDEX postex_sessions_company_status
    ON postex_sessions (company_id, status, last_seen_at DESC);
CREATE INDEX postex_sessions_asset
    ON postex_sessions (asset_id, last_seen_at DESC)
    WHERE asset_id IS NOT NULL;
CREATE INDEX postex_sessions_listener
    ON postex_sessions (c2_listener_id, last_seen_at DESC)
    WHERE c2_listener_id IS NOT NULL;
CREATE INDEX postex_sessions_origin_task
    ON postex_sessions (origin_task_id, last_seen_at DESC)
    WHERE origin_task_id IS NOT NULL;

-- One WebShell connection has one long-lived session; task/conversation scope
-- lives on each action.
CREATE UNIQUE INDEX postex_sessions_webshell_conn_uq
    ON postex_sessions (webshell_connection_id)
    WHERE kind = 'webshell';
```

`attribution_status='confirmed'` 表示公司和资产都已确认；`unattributed` 只允许查看，不允许动作。
C2 同步导入的会话默认 `unattributed`，由操作员确认；不要猜公司。
`state`/`metadata` 不允许放 secret；provider 返回的敏感字段先 redact 再落库。

WebShell 的 session 在第一次 probe/action 时创建；同一 connection 复用一个 session。
company/asset 从 connection 复制；connection 没有 asset 时 session 为 `unattributed`，动作被拒绝。

#### 5.2.6 动作账本

```sql
CREATE TABLE postex_actions (
    id                      BIGSERIAL PRIMARY KEY,
    session_id              BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT NOT NULL REFERENCES assets(id) ON DELETE RESTRICT,
    authorization_id        BIGINT NOT NULL REFERENCES company_authorizations(id) ON DELETE RESTRICT,
    authorization_ref_snapshot TEXT NOT NULL DEFAULT '',
    task_id                 BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    conversation_id         BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    task_name_snapshot      TEXT NOT NULL DEFAULT '',
    conversation_title_snapshot TEXT NOT NULL DEFAULT '',
    target_host             TEXT NOT NULL DEFAULT '',
    target_port             INT,
    action                  TEXT NOT NULL
                              CHECK (action IN (
                                'probe','exec','file_list','file_read','file_write','file_delete',
                                'file_mkdir','file_rename','upload','download','screenshot',
                                'task','sleep','close','kill','task_cancel'
                              )),
    provider_task_type      TEXT NOT NULL DEFAULT '',
    risk_tier               TEXT NOT NULL DEFAULT 'L3'
                              CHECK (risk_tier IN ('L1','L2','L3','L4','L5')),
    risk_reason             TEXT NOT NULL DEFAULT '',
    classifier_version      TEXT NOT NULL DEFAULT '',
    source                  TEXT NOT NULL DEFAULT 'human'
                              CHECK (source IN ('human','ai','api','system')),
    actor_id                TEXT NOT NULL DEFAULT '',
    agent_key               TEXT NOT NULL DEFAULT '',
    run_id                  TEXT NOT NULL DEFAULT '',
    tool_use_id             TEXT NOT NULL DEFAULT '',
    status                  TEXT NOT NULL DEFAULT 'pending'
                              CHECK (status IN (
                                'pending','awaiting_approval','queued','dispatching','running',
                                'success','failed','unknown','denied','timeout','cancelled'
                              )),
    approval_id             BIGINT REFERENCES intercept_pending(id) ON DELETE SET NULL,
    approval_expires_at     TIMESTAMPTZ,
    approved_by_snapshot    TEXT NOT NULL DEFAULT '',
    approved_at_snapshot    TIMESTAMPTZ,
    idempotency_key         TEXT NOT NULL DEFAULT '',
    request_sha256          TEXT NOT NULL DEFAULT '',
    request                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    command                 TEXT NOT NULL DEFAULT '',
    exit_code               INT,
    output_preview          TEXT NOT NULL DEFAULT '',
    output_sha256           TEXT NOT NULL DEFAULT '',
    output_bytes            BIGINT NOT NULL DEFAULT 0,
    output_truncated        BOOLEAN NOT NULL DEFAULT false,
    external_task_id        TEXT NOT NULL DEFAULT '',
    error                   TEXT NOT NULL DEFAULT '',
    policy_epoch            BIGINT NOT NULL DEFAULT 0,
    attempt                 INT NOT NULL DEFAULT 0,
    dispatch_lease_expires_at TIMESTAMPTZ,
    next_poll_at            TIMESTAMPTZ,
    started_at              TIMESTAMPTZ,
    finished_at             TIMESTAMPTZ,
    duration_ms             BIGINT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (action <> 'task' OR provider_task_type <> '')
);

CREATE UNIQUE INDEX postex_actions_idem
    ON postex_actions (session_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE UNIQUE INDEX postex_actions_external_task
    ON postex_actions (session_id, external_task_id)
    WHERE external_task_id <> '';

CREATE INDEX postex_actions_session_time
    ON postex_actions (session_id, created_at DESC);
CREATE INDEX postex_actions_company_time
    ON postex_actions (company_id, created_at DESC);
CREATE INDEX postex_actions_task_time
    ON postex_actions (task_id, created_at DESC)
    WHERE task_id IS NOT NULL;
CREATE INDEX postex_actions_approval
    ON postex_actions (approval_id)
    WHERE approval_id IS NOT NULL;
CREATE INDEX postex_actions_dispatch
    ON postex_actions (status, next_poll_at, id)
    WHERE status IN ('queued','dispatching','running');
```

`request` 必须已脱敏：不存 WebShell 密码、cookie、provider token、完整认证头。
文件写入内容不进 `request`，进 `postex_artifacts`。
`command` 也要过 secret redaction；不允许把 `pass=...`、`Authorization: ...` 原样落库。
`output_preview` 上限 16 KiB；完整输出超过 1 MiB 时只进 artifact，不塞 PG。

listener 启停、payload 生成/下载是 C2 管理动作，不写 `postex_actions`；它们写
`audit_events` + `c2_listeners`/`c2_payloads` 的状态，避免为了管理动作伪造一个 session。

C2 原生任务（`persist`、`port_fwd`、`socks`、`load_assembly` 等）统一用
`action='task'` + `provider_task_type` 表达；风险分级以 `provider_task_type` + 参数为准，
不要为每个 provider task 加一列。

“append-only”指不删除、不重写历史动作；`status`/`finished_at` 等生命周期字段允许从
`queued` 更新到终态。终态之后只允许 `unknown` 的人工对账，不允许改命令/输出。

#### 5.2.7 产物

```sql
CREATE TABLE postex_artifacts (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    session_id      BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    action_id       BIGINT REFERENCES postex_actions(id) ON DELETE RESTRICT,
    kind            TEXT NOT NULL DEFAULT 'output'
                      CHECK (kind IN ('output','upload','download','screenshot','payload','other')),
    filename        TEXT NOT NULL DEFAULT '',
    content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    sha256          TEXT NOT NULL,
    storage_uri     TEXT NOT NULL,
    encrypted       BOOLEAN NOT NULL DEFAULT true,
    scan_status     TEXT NOT NULL DEFAULT 'unscanned'
                      CHECK (scan_status IN ('unscanned','clean','infected','error')),
    expires_at      TIMESTAMPTZ,
    deleted_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX postex_artifacts_company ON postex_artifacts (company_id, created_at DESC);
CREATE INDEX postex_artifacts_session ON postex_artifacts (session_id, created_at DESC);
CREATE INDEX postex_artifacts_sha ON postex_artifacts (sha256);
```

小输出可直接进 `output_preview`；大输出/文件走 artifact。不要把大 blob 放进 PG。
GC 到期的 artifact 只清 storage 并写 `deleted_at`，不删行；动作仍保留 hash/size/审批证据。

#### 5.2.8 与 finding 的关联

```sql
CREATE TABLE finding_postex_actions (
    id          BIGSERIAL PRIMARY KEY,
    finding_id  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    action_id   BIGINT NOT NULL REFERENCES postex_actions(id) ON DELETE RESTRICT,
    role        TEXT NOT NULL DEFAULT 'supporting'
                  CHECK (role IN ('primary','supporting','counter')),
    note        TEXT NOT NULL DEFAULT '',
    position    INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (finding_id, action_id)
);
```

报告引用“某条命令 + 输出 + 哈希 + 审批人”，而不是只写“通过 WebShell 验证”。

#### 5.2.9 审批表扩展

```sql
ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_intercept_pending_expiry
    ON intercept_pending (expires_at)
    WHERE status = 'pending';
```

`intercept_pending` 的 `conversation_id` 已允许 NULL，所以 UI/后台动作都能复用同一条审批流。
`task_id` 是 TEXT，写审批行时把 task id 转字符串；回读靠 `postex_actions.approval_id`。

#### 5.2.10 与现有 schema 的坑

- **主键**：业务主表用 `BIGSERIAL`；`runners` 用应用侧生成的 UUID
  （`db/migrations/0042_remote_runners.sql:8`）。`postex_sessions` 用 `BIGSERIAL`，
  如果未来要求不可枚举，再加 `public_id UUID`，不要改内部主键。
- **资产合并**：`suncrow_merge_duplicate_assets()`（`db/migrations/0057_asset_canonical_key.sql:79`）
  是硬编码表清单。0058 必须把 `webshell_connections.asset_id`、`postex_sessions.asset_id`、
  `postex_actions.asset_id` 加进去；否则合并重复资产会因 RESTRICT 失败，或静默丢绑定。
- **任务删除**：`tasks` 可以删除（`db/tasks.go:880`），现有代码保留 approval/pins 作为历史。
  `postex_actions.task_id` 用 `SET NULL`，但 `task_name_snapshot` 必须保留。
- **审批行清理**：不要清理被 `postex_actions.approval_id` 引用的行；动作侧同时存
  `approved_by_snapshot`/`approved_at_snapshot`。
- **软删除**：provider/listener/connection/session 都不硬删；用 `status`/`revoked_at`，
  账本和产物才能长期可读。
- **updated_at**：`c2_providers`、`c2_listeners`、`webshell_connections`、`postex_sessions`、
  `postex_actions` 都挂 `set_updated_at()` 触发器；不要只靠应用层更新。

### 5.3 状态机

```text
Session:
  active ──idle timeout──> idle ──action──> active
     │                       │
     ├── provider lost ──────> stale
     └── close/kill ─────────> closed/killed

Action:
  pending
    ├── no approval ─────────> queued
    └── needs approval ──────> awaiting_approval
                                  ├── approve ──> queued
                                  ├── deny ─────> denied
                                  └── expire ───> timeout

  queued ──claim──> dispatching ──> running ──> success/failed
     │                  │
     │                  └── lease lost/crash ──> unknown
     └── policy changed/cancel ──> cancelled/denied

  unknown: 执行终态；允许人工对账改判 success/failed（写 audit）；不自动重试
```

`unknown` 是 v2 新增的关键状态。HTTP 请求可能已经到达目标，只是响应丢了；
对 `rm`、写文件、上传这类非幂等动作，自动重试比失败更危险。

### 5.4 归属与授权规则

- WebShell session：公司来自 connection；资产来自 connection；两者齐全才 `confirmed`。
- C2 session：公司可来自 listener（若 listener 已归属），否则 `unattributed`；
  资产按 IP/hostname 建议匹配，操作员确认后才 `confirmed`。
- provider 设了 `company_id` 时，listener/session 的 company 必须一致；服务端校验，不能只靠 UI。
- 动作必须有 `company_id` + `asset_id` + `authorization_id`；没有就不允许入队。
- C2 目标主机必须先登记为 asset；不支持直接对未登记主机执行，避免污染资产图谱。
- 除 `probe/close/kill` 外，动作至少带 `task_id` 或 `conversation_id`；全局 Console
  必须先选任务/会话。这个约束在服务端插入前校验，不用 DB CHECK（任务删除会把 id 置 NULL）。
- 授权校验不只是 `Active()` 时间窗，还要检查 `scope_snapshot` 是否覆盖目标。
- session 重新归属要写 audit；历史动作的快照不变。

---

## 6. 服务与接口

### 6.1 Go 接口

新增包 `postex/`，避免和 `db.UserSession` 混淆。

```go
type WebshellTransport interface {
    Probe(ctx context.Context, conn *db.WebshellConnection) (ProbeResult, error)
    Exec(ctx context.Context, conn *db.WebshellConnection, command string) (ExecResult, error)
    FileOp(ctx context.Context, conn *db.WebshellConnection, op FileOp) (FileResult, error)
}

// Sliver-first：只定义当前需要的窄接口，不做通用 Provider 框架。
type C2 interface {
    Kind() string
    Health(ctx context.Context) (Health, error)
    Sync(ctx context.Context) (SyncResult, error)
}

type InteractiveC2 interface {
    ExecInteractive(ctx context.Context, externalID string, argv []string, timeout time.Duration) (ExecResult, error)
    FileStream(ctx context.Context, externalID string, op FileOp) (ArtifactStream, error)
}

type BeaconC2 interface {
    EnqueueTask(ctx context.Context, externalID string, spec TaskSpec) (externalTaskID string, err error)
    PollTask(ctx context.Context, externalTaskID string) (TaskResult, error)
    CancelTask(ctx context.Context, externalTaskID string) error
    SetSleep(ctx context.Context, externalID string, seconds, jitter int) error
}

type SessionLifecycle interface {
    CloseSession(ctx context.Context, externalID string, kill bool) error
}

type ListenerAdmin interface {
    StartListener(ctx context.Context, spec ListenerSpec) (externalID string, err error)
    StopListener(ctx context.Context, externalID string) error
}

type PayloadBuilder interface {
    BuildPayload(ctx context.Context, spec PayloadSpec) (Payload, error)
    DeletePayload(ctx context.Context, externalID string) error
}

type ArtifactStore interface {
    Put(ctx context.Context, meta ArtifactMeta, r io.Reader) (Artifact, error)
    Open(ctx context.Context, id int64) (io.ReadCloser, error)
}
```

`postex.Service` 只依赖这些接口，Sliver adapter 全部实现。UI 用 capability 检查决定显示哪些按钮。
`Service` 对 `C2` 做能力断言：Sliver 同时实现
`InteractiveC2`/`BeaconC2`/`SessionLifecycle`/`ListenerAdmin`/`PayloadBuilder`；
未启用 C2 时 `Service.C2=nil`，C2 路由直接 403/409。
**capability 是服务端校验，不是 UI 隐藏**：WebShell 不接受 `task/persist/socks`；
Sliver 不支持的动作直接 422，不要落到 provider 里报模糊错误。

```go
type Service struct {
    DB          *db.Store
    Interceptor *intercept.Interceptor
    WebShell    WebshellTransport
    C2          C2
    Artifacts   ArtifactStore
}

func (s *Service) Exec(ctx context.Context, req ExecRequest) (*Action, error)
func (s *Service) FileOp(ctx context.Context, req FileRequest) (*Action, error)
func (s *Service) SendTask(ctx context.Context, req TaskRequest) (*Action, error)
func (s *Service) WaitAction(ctx context.Context, actionID int64) (*Action, error)
```

注意：v1 里的 `*intercept.Gate`、`ApprovalService`、`AuditWriter` 都不存在。实际类型是
`*intercept.Interceptor`；审计在 db 包内和动作插入同事务写，不调用私有 `recordAuditTx`。
`evidence.Store` 是 traffic 证据专用，不要直接拿来存 session artifact；可以复用它的
hash-addressed 存储/GC 思路，或复用 scan artifact 的存储布局。

### 6.2 动作流水线

```mermaid
sequenceDiagram
    participant UI as UI/Agent
    participant API as API
    participant SVC as postex.Service
    participant GATE as Policy Gate
    participant RISK as Risk Classifier
    participant APPR as Intercept
    participant DB as postex_actions
    participant DISP as Dispatcher
    participant TP as Transport/Sliver
    participant ART as Artifacts/Evidence
    participant SSE as SSE

    UI->>API: POST /api/access/sessions/{id}/actions
    API->>SVC: Exec(req)
    SVC->>GATE: 开关/授权/scope/资产/attribution/health
    GATE-->>SVC: ok / deny
    SVC->>RISK: classify(command, action, target)
    RISK-->>SVC: L1..L5
    alt needs approval
        SVC->>APPR: create pending (non-blocking) + expires_at
    end
    SVC->>DB: insert action (queued/awaiting_approval) + audit tx
    SVC-->>API: action
    API-->>UI: 202 + action_id
    DISP->>DB: claim queued (SKIP LOCKED + lease)
    DISP->>TP: execute
    TP-->>DISP: output / artifact / external_task_id
    DISP->>ART: store artifact + hash
    DISP->>DB: finish (success/failed/unknown)
    DISP->>SSE: action finished
```

关键要求：

- **Gate 在 insert 之前**；dispatch 前再算一次，防止排队期间授权/asset 变化。
- **insert action + audit 同事务**；失败不留下“执行了但没账本”的窗口。
- **审批不阻塞 HTTP**；AI 工具自己等待终态（`WaitAction`），UI 通过 SSE/轮询。
- **失败也落账本**；HTTP 500 不是终态。
- **幂等键**：UI/Agent 必须带 `Idempotency-Key`；缺省由服务端生成随机值。
  同 key 不同 `request_sha256` 直接 409，不能返回旧动作。
  `request_sha256` 用排序键的 canonical JSON 计算，避免 map 顺序导致误判。

### 6.3 Dispatcher、lease 与 unknown

dispatcher 用 `postex_actions` 自己当队列：

```sql
WITH picked AS (
    SELECT id FROM postex_actions
    WHERE status = 'queued'
      AND (next_poll_at IS NULL OR next_poll_at <= now())
    ORDER BY id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE postex_actions a
SET status = 'dispatching',
    attempt = attempt + 1,
    dispatch_lease_expires_at = now() + interval '2 minutes',
    started_at = COALESCE(started_at, now())
FROM picked
WHERE a.id = picked.id
RETURNING a.*;
```

规则：

- lease 过期且没有结果的 `dispatching/running` → `unknown`，不自动重排队。
- `unknown` 只能由人工“标记成功/失败/重新执行”解决；重新执行生成新 action。
- `next_poll_at` 用于 Sliver beacon 轮询；不要忙轮询。
- WebShell 同一 session 默认串行：dispatcher 用 session-level `pg_try_advisory_lock`
  （不要在 HTTP 请求期间持有事务级 `pg_advisory_xact_lock`）；拿不到就
  `next_poll_at=now()+2s`，状态回 `queued`，执行完 `pg_advisory_unlock`。
  P1 单实例可先用进程内 mutex；P5 多实例再换成 advisory lock 或 `postex_session_leases` 表。
- policy epoch 变化时，queued/dispatching 动作直接 `denied`，不执行。

### 6.4 审批流程

v2 统一走异步审批：

1. `postex.Service` 用 `intercept.Match`/`Judge` 得到 allow/ask/deny。
2. ask 时调用新的非阻塞方法（建议放在 `intercept`）：

```go
func (i *Interceptor) Request(ctx context.Context, convID int64, dec Decision,
    toolName string, input []byte, ttl time.Duration) (pendingID int64, err error)
```

   它创建 `intercept_pending`、写 activity、设置 `expires_at`，但不等待。
3. `postex_actions.status='awaiting_approval'`，`approval_id` 指向 pending。
4. 审批决定后，server 的 decide handler 调用 `postex.OnApprovalResolved(pendingID, allowed)`：
   - allowed → action `queued`，写 `approved_by_snapshot`/`approved_at_snapshot`。
   - denied → action `denied`。
5. 超时 sweeper 把 pending 置 `timeout`，action 置 `timeout`。
6. AI 工具调用 `WaitAction`，等待终态或自身超时；超时返回 `action_id`，让模型继续而不是硬阻塞。

这样多实例下不依赖进程内 waiter；`intercept` 现有的 `HandleAsk` 继续给普通 tool call 用，
但 Access 动作不用它。

sweeper 用 `UPDATE intercept_pending SET status='timeout' WHERE status='pending' AND expires_at<=now()`
批量处理，并写 `decided_at=now()`、`decided_by='system'`、`decision_source='system'`；
多实例并发安全，不需要 leader。`OnApprovalResolved` 必须幂等，已终态的 action 直接 no-op。

### 6.5 REST API

统一用 `/api/access` 承接会话和动作；`/api/webshell` 和 `/api/c2` 只做连接/Provider 管理。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/access/sessions` | `View` | 列表；过滤 kind/status/company/task/asset |
| GET | `/api/access/sessions/{id}` | `View` | 详情 + 最近动作 |
| POST | `/api/access/sessions/{id}/attach` | `Operate` | 绑定/确认 company+asset |
| POST | `/api/access/sessions/{id}/detach` | `Operate` | 解除 origin task/conversation |
| POST | `/api/access/sessions/{id}/actions` | `Operate` | 执行动作；L3+ 走审批 |
| GET | `/api/access/actions/{id}` | `View` | 动作详情/状态 |
| POST | `/api/access/actions/{id}/cancel` | `Operate` | 取消 queued/running（尽力） |
| POST | `/api/access/actions/{id}/resolve-unknown` | `ApproveTask` | 人工对账 unknown |
| GET | `/api/access/sessions/{id}/actions` | `View` | 动作时间线 |
| GET | `/api/access/sessions/{id}/artifacts` | `View` | 产物列表 |
| GET | `/api/access/artifacts/{id}/download` | `Operate` | 下载，校验归属，审计 |
| GET | `/api/access/events` | `View` | SSE 实时事件 |
| GET/POST/PATCH/DELETE | `/api/webshell/connections...` | `Operate`/`SystemAdmin` | 连接 CRUD |
| POST | `/api/webshell/connections/{id}/probe` | `Operate` | 探活 |
| GET/POST/PATCH/DELETE | `/api/c2/providers...` | `SystemAdmin` | Provider 配置 |
| GET | `/api/c2/listeners` | `SystemAdmin` | listener 镜像 |
| POST | `/api/c2/payloads/build` | `SystemAdmin` | 生成 payload（需审批） |
| GET | `/api/c2/payloads/{id}/download` | `SystemAdmin` | 下载 payload（审计） |

请求示例：

```json
POST /api/access/sessions/123/actions
Idempotency-Key: 8f0c...

{
  "action": "exec",
  "task_id": 123,
  "command": "whoami",
  "reason": "确认当前权限"
}
```

立即返回：

```json
{
  "action_id": 456,
  "status": "queued",
  "risk_tier": "L1"
}
```

需要审批：

```json
{
  "action_id": 457,
  "status": "awaiting_approval",
  "risk_tier": "L4",
  "approval_id": 789
}
```

### 6.6 SSE 与多实例

事件类型：

```text
session.updated   {session_id, status, last_seen_at}
action.updated    {action_id, session_id, status}
action.finished   {action_id, status, output_preview?}
approval.updated  {approval_id, status, decided_by}
```

SSE 只推摘要；完整输出走 action/artifact。

多实例：`server/broadcast.go` 是进程内 pub/sub，不能跨实例。v2 要求：

- 写动作后 `pg_notify('postex_events', json)`；各实例 `LISTEN` 后转发给本地 SSE。
- 或者 SSE 客户端带 cursor 轮询 `postex_actions`；实现简单但延迟高。
- 不要假设单实例；P1 可以先单实例，但接口按多实例设计。

### 6.7 Agent / MCP 工具

| 工具 | 用途 | 默认绑定 |
| --- | --- | --- |
| `access_list` | 列出可见会话 | 所有执行 Agent |
| `access_get` | 会话详情 + 最近动作 | 所有执行 Agent |
| `access_exec` | 执行命令 | Worker / Pentest |
| `access_file_list` | 列目录 | Worker / Pentest |
| `access_file_read` | 读文件 | Worker / Pentest |
| `access_file_write` | 写文件 | Worker / Pentest，默认 L4 审批 |
| `access_upload` | 上传文件 | 默认 L4 审批 |
| `access_download` | 下载文件 | 默认 L3 审批 |
| `access_close` | 关闭会话 | 默认 L4 审批 |

约束：

- 只接受 `postex_session_id` / `action_id`，不接受 URL/密码/token。
- 工具描述加 untrusted-output note（复用 `mcpUntrustedNote`）。
- 输出超过阈值返回 `truncated=true` + `artifact_id`。
- `access_file_write` 默认不绑定给 Worker；管理员显式勾选。
- **不注册 `manage_webshell` / `manage_c2_*` 给任何 Agent**；连接管理只走人类 UI/API。

### 6.8 权限映射

第一阶段不新增 `perm` 位，复用现有能力：

| 操作 | 权限 |
| --- | --- |
| 查看会话/动作 | `View` |
| 建立会话、执行 L1/L2、文件读 | `Operate` |
| 批准 L3/L4 动作 | `ApproveTask` |
| 批准 L5 例外、跨任务策略、unknown 对账 | `ApprovePolicy` |
| C2 Provider/payload、WebShell TLS insecure | `SystemAdmin` |
| 用户/角色管理 | `UserAdmin` |

附加规则：

- L4/L5 的动作，requester 不能批准自己的请求（`requester != approver`）。
- L5 需要 `ApprovePolicy` + 明确原因 + typed confirmation；单人 operator 不能放行。
  双人审批是未来项，不在 v2 schema 里假装支持。
- 如果后续做公司级 RBAC，再加 `AccessRead`/`AccessWrite`/`C2Admin` 三个位。

---

## 7. WebShell 详细设计

### 7.1 连接模型

连接是“配置”，不是“授权”。一个连接可以：

- 属于一个公司；
- 绑定一个资产（严格模式必填）；
- 被多个任务/会话复用；
- 但每次动作都必须按当前 task/conversation 重新校验 scope。

字段尽量少而稳定：

- `url`、`shell_type`、`method`、`cmd_param`
- `secret`（sealed JSON：password/cookies/extra headers）
- `request_template`、`response_parser`
- `encoding`、`target_os`、`cwd`
- `tls_mode`/`tls_fingerprint`

### 7.2 协议模板

P1 只支持“一句话”表单型 WebShell：

```json
{
  "method": "POST",
  "content_type": "application/x-www-form-urlencoded",
  "params": {
    "pass": "{{secret.password}}",
    "cmd": "{{command}}"
  },
  "headers": {
    "User-Agent": "Mozilla/5.0 (compatible; Suncrow-WebShell/1.0)"
  },
  "response": {
    "mode": "raw",
    "encoding": "auto"
  }
}
```

变量白名单：`secret.password`、`secret.cookies`、`command`、`path`、`content_b64`、
`encoding`、`cwd`。禁止模板函数、文件读取、任意 HTTP 方法。
模板里不允许出现明文 secret；只允许 `{{secret.*}}` 引用。`response_parser` 优先用
固定前缀/后缀/JSON path，不允许无界正则（避免 ReDoS）。

P2 再支持加密型/自定义型：

- `codec` 枚举：`plain`、`behinder-aes`、`godzilla-aes`、`custom-http`。
- 不允许用户上传/执行服务端脚本作为 codec。
- 自定义 HTTP 模板保持变量白名单。

### 7.3 命令执行

```text
Resolve session/connection/asset
  → policy gate (feature, company auth, scope snapshot, task scope, attribution)
  → risk classify
  → approval (if needed)
  → decrypt secret
  → build request from template
  → target gate (scheme/host/port, DNS pin, redirect policy)
  → HTTP client (TLS verify/pin, no arbitrary proxy)
  → read limited body
  → decode charset
  → redact/truncate
  → postex_actions + artifact
```

命令构造原则：

- Linux 用 POSIX 单引号转义；Windows 用 cmd 双引号转义。
- 写文件统一 base64：Linux `echo <b64> | base64 -d > path`；Windows PowerShell
  `[IO.File]::WriteAllBytes`。
- 不做字符串拼接式“命令模板替换”，至少对路径/内容做明确转义。
- 不使用 `sh -c` 二次包裹可执行文件路径。

### 7.4 文件操作

| 动作 | Linux | Windows | 风险 |
| --- | --- | --- | --- |
| list | `ls -la <path>` | `dir /a <path>` | L2 |
| read | `cat <path>` | `type <path>` | L3 |
| write | base64 decode → file | PowerShell write bytes | L4 |
| delete | `rm -f <path>` | `del /q /f <path>` | L4/L5 |
| mkdir | `mkdir -p <path>` | `md <path>` | L3 |
| rename | `mv -f old new` | `move /y old new` | L4 |
| upload | chunk + decode | chunk + PowerShell append | L4 |
| download | `base64 <path>` / `dd` 分块 | PowerShell `ReadAllBytes` + base64 | L3 |

限制：

- 单次 inline 输出 1 MiB；超过走 artifact。
- `output_preview` 最多 16 KiB；控制台展示用 preview，下载用 artifact。
- 单次上传 32 MiB；更大走分块/专用下载通道。
- 路径不能为空；`list` 默认 `.`。
- 目录列表超过 5000 行要分页/截断。
- 文件写入内容放 artifact，不放 `request`。

### 7.5 OS 与编码探测

```text
echo :OSPROBE_%OS%:END
```

- Windows cmd 展开 `%OS%` → `Windows_NT`。
- POSIX shell 原样回显 `%OS%`。
- 识别结果写入 `webshell_connections.target_os`，但用户显式设置优先。

编码：

- `auto`：先 UTF-8 校验，失败用 GB18030 解码。
- `utf-8`：原样返回，非法字节替换。
- `gbk`/`gb18030`：强制解码，失败回退原始字节并标记。
- 优先使用响应头 charset；没有再做探测，避免 GB18030 的误判。

### 7.6 状态、并发与 cookie

很多一句话 WebShell 会 `session_start()`，PHP 会串行化同一 session 的请求。v2 默认：

- **同一连接并发 1**；dispatcher 用 PG advisory lock 串行化。
- 维护 per-connection cookie jar（封在 `secret` JSON 里），否则登录态/CSRF 会丢。
- cookie jar 更新要重写 sealed secret；不要把 cookie 放进 `state`/`metadata`。
- `cwd` 存在 `webshell_connections.cwd` 或 `postex_sessions.state.cwd`；`cd` 后更新。
- 命令超时可配置（默认 30s）；超时标 `failed` 或 `unknown`（取决于是否已发出）。

### 7.7 证据与秘密

- `secret` 使用 `secretColumn{"webshell_connections","secret",true,""}`。
- API list/get 只返回 `secret_set=true`，不返回密文/明文。
- 请求日志、错误信息、`postex_actions.request` 都不包含 secret。
- WebShell 的 HTTP 请求**不走 recording proxy 的原始 body 捕获**，否则密码会进 traffic blob；
  改为在 `postex` 层记录脱敏 request 摘要 + response 输出。
- 只保存 response body + request 元数据（method/url host/status/耗时），secret 字段用 `***`。

### 7.8 UI

- 左栏：连接名、URL 主机、公司、资产、状态、最近使用、风险标签。
- 右栏 Tab：Console、Files、History、Evidence、AI、Settings。
- 顶部常驻：公司授权状态、任务 scope、资产、最后探活。
- 写操作按钮必须显示风险等级；L4/L5 需要二次确认 + 原因。

### 7.9 P1 范围

P1 只做 panel-direct WebShell：

- 连接 CRUD + secret。
- 探活 + OS/编码。
- `exec` + 动作账本 + audit。
- 目标门禁 + 资源 ACL。
- 最小 Console UI。

不做文件、AI 工具、C2、Runner 传输。文件在 P2；Runner 在 P5。

---

## 8. C2 详细设计（Sliver only）

### 8.1 范围

P4 只接 Sliver：

- Provider 配置 + 健康检查。
- Listener/Session/Task/Payload 镜像。
- interactive session 执行。
- beacon 任务入队/轮询。
- 文件上传/下载。
- C2 UI。

不做 Mythic、不做原生 beacon、不做 pivot/SOCKS 网关。

### 8.2 Sliver 适配器映射

Sliver 的 gRPC 服务覆盖：

- `GetSessions`、`GetBeacons`
- `StartHTTPListener`、`StartHTTPSListener`、`StartMTLSListener`、`StartWGListener`、`StartDNSListener`
- `GetJobs`、`KillJob`
- `Generate`、`ImplantBuilds`、`DeleteImplantBuild`
- `Ps`、`Ls`、`Pwd`、`Cd`、`Download`、`Upload`、`Terminate`、`Kill`、`Reconfigure`
- `GetBeaconTasks`、`GetBeaconTaskContent`、`CancelBeaconTask`

映射：

| Suncrow | Sliver |
| --- | --- |
| `c2_providers.credential` | operator mTLS cert/key/CA（sealed） |
| `c2_listeners` | `GetJobs` / `ListenerJob` |
| `postex_sessions` | `GetSessions` / `GetBeacons` |
| `postex_actions` | `Ps/Ls/Download/Upload/...` 调用记录 |
| `c2_payloads` | `Generate` / `ImplantBuilds` |

注意：

- Sliver 是 GPLv3；通过 gRPC 独立进程集成，避免把代码链接进 Suncrow。
- provider 凭据用 mTLS 文件，不要用“用户名密码”硬编码。
- 只读同步可以高频；写操作必须走 Suncrow 审批。

### 8.3 同步与归属

```text
sync worker (per provider)
  → provider.Sync()
  → upsert postex_sessions by (provider_id, external_id)
  → upsert c2_listeners by (provider_id, external_id)
  → map asset by IP/hostname (suggestion only)
  → if no company/asset: attribution_status=unattributed
  → emit session.updated
```

规则：

- 同步是幂等的；provider 暂时不可达不删除本地会话。
- provider 不可达 → `c2_providers.status=degraded`，所有新动作 fail closed。
- 会话超过 TTL 没心跳 → `offline/stale`，保留历史动作。
- 首次出现 → `audit_events` + SSE critical；普通心跳不写事件。
- **导入的会话默认 `unattributed`**；操作员确认公司和资产后才能动作。
- 不猜公司；猜错比不动作更糟。

### 8.4 interactive 与 beacon

| | interactive | beacon |
| --- | --- | --- |
| 执行 | `ExecInteractive` 流式 | `EnqueueTask` + `PollTask` |
| 延迟 | 低 | 受 sleep/jitter 影响 |
| 结果 | 直接返回/artifact | `external_task_id` + 轮询 |
| 并发 | 受 session 限制 | provider 队列 |
| 取消 | 尽力停止流 | `CancelTask` |

两种都写同一种 `postex_actions`，用 `session_kind` 和 `provider_task_type` 区分。

### 8.5 Listener

- 只做镜像：`GetJobs` → `c2_listeners`。
- 创建/停止走 Sliver 原生 RPC；Suncrow 不 bind 端口。
- listener 状态以 Sliver 为准；Suncrow 只存期望/观测。
- listener 归属：创建时选择公司；导入的 job 默认 unattributed。

### 8.6 Payload

- 生成必须 `SystemAdmin` + 审批 + 记录 `sha256/size/os/arch/format`。
- 必须绑定 `company_id` + `authorization_id`；跨公司复用要重新生成。
- `listener_id` 必须属于同一 provider + company；服务端校验，不能只靠表单。
- 授权过期/撤销时，未投递 payload 自动 `expired`；已投递的要告警并进入清理流程。
- 生成后状态 `ready`；下载/投递记录 `distributed`、操作人、时间。
- 默认不自动投递；不把 payload 放进 AI 上下文。
- 过期/演练结束 `expired/deleted`，清理存储。
- 下载走独立 origin/附件响应，记录 audit。

### 8.7 明确不做

- Mythic / 第二个 provider：未来有真实需求再立项。
- 原生 HTTP beacon：不自研。
- pivot/SOCKS/portfwd：用 Runner/egress；C2 只展示能力，不接流量链路。
- 自动 payload 投递、持久化、凭据抓取、横向自动化。

### 8.8 C2 出站的限制

Sliver 的命令由 Sliver server/listener 发出，Suncrow 不在 dial 路径上。因此：

- 能做：公司/资产/任务/授权归属校验、风险分级、审批、账本。
- 不能做：dial-time DNS pin、逐跳 redirect 校验、目标 IP 白名单。
- 如果要更强的网络控制，把 Sliver 部署在受控 Runner 网络里，由基础设施层做 egress policy；
  这不是 Suncrow 应用层能保证的。

UI 和文档必须明确这一点，不要给“C2 也经过 target gate”的假安全感。

---

## 9. 安全模型

### 9.1 授权门禁

每次动作 insert 前和 dispatch 前各检查一次：

```text
1. global access.enabled? c2.enabled?
2. policy_epoch matches?
3. company_authorizations active at now?
4. target in authorization.scope_snapshot?
5. asset in task_scope / conversation scope?
6. session attribution confirmed? asset_id set?
7. session status active/idle and provider healthy?
8. risk approval satisfied?
```

任何一步失败都 fail closed：

- 不执行、不排队、不重试。
- 写 `postex_actions.status=denied` + reason（如果动作已创建）。
- 写 audit event。

### 9.2 风险分级与审批矩阵

| 等级 | 示例 | 人工操作 | AI 操作 |
| --- | --- | --- | --- |
| L1 识别 | `whoami`、`pwd`、`hostname`、`uname -a`、`ver` | 允许，审计 | 允许，审计 |
| L2 枚举 | `ls`、`ps`、`netstat`、`ipconfig`、`tasklist` | 允许，审计 | 默认 ask |
| L3 读取 | 读配置/日志/源码、下载文件、截图 | 二次确认/审批 | ask |
| L4 变更 | 写文件、上传、改权限、运行脚本、改 sleep、起 listener | 审批 + 原因 | ask |
| L5 高危 | 持久化、凭据读取、横向、删除/加密、关防御 | 默认拒绝；`ApprovePolicy` + 明确原因 + typed confirmation | 默认拒绝 |

实现建议：

- 复用 `intercept` 的 `allow/ask/deny` 规则，但风险分级独立。
- 对 WebShell 命令使用保守解析：argv 解析失败/包含管道/重定向/变量替换时，至少升一级。
- 对 C2 task type 做映射，但**最终以命令内容和目标为准**。
- 未知 task type → 默认 L4/L5，不允许自动执行。
- L5 的“允许”必须是显式策略，不是“审批一次就永久允许”。

### 9.3 秘密与脱敏

- WebShell `secret`、Sliver `credential` 全部 sealed。
- API 返回 `secret_set` 布尔值，不返回密文。
- 日志/错误/SSE/动作请求中做 secret redaction。
- 轮换 key 走 `db.RotateSecretKey`；轮换 provider 凭据要写 audit。
- 备份加密；恢复后校验 AAD，不能把密文搬到别的列。
- 文件写入内容、cookie、认证头不进 `postex_actions.request`。

### 9.4 网络与 SSRF

WebShell：

- 只允许 `http`/`https`；拒绝 userinfo 和 query 里的密码/token 键。
- host 必须解析到授权 scope 内；使用 `GateRenderedURL` + `PinnedDialerDirect`。
- 默认 `tls_mode=verify`；`insecure` 需要 `SystemAdmin` + 指纹记录 + UI 警告。
- P1 不支持任意 `proxy_url`；代理会绕过 DNS pin，必须走平台受控 egress。
- 重定向：每一跳重新 gate；跨 host 重定向不携带 body/secret。

Sliver Provider：

- `endpoint` 只允许 `https`/`grpc+tls` 或本地 unix socket。
- provider allowlist + TLS 校验/证书 pin；不允许任意重定向。
- 凭据不落日志；连接失败只记录 host/port/错误类别。

C2 出站：见 8.8，不宣称 dial-time pin。

### 9.5 产物与终端输出

- 下载响应：`Content-Disposition: attachment`、`X-Content-Type-Options: nosniff`、
  `Content-Security-Policy: sandbox`；能独立 origin 就独立 origin。
- HTML/SVG/JS 不在 panel 同源内联渲染。
- `scan_status=infected` 的 artifact 禁止下载；`unscanned` 显示警告。
- 每个下载写 audit（谁、何时、哪个 artifact、company/session）。
- 终端输出 strip ANSI/OSC/C0 控制字符；xterm 开 safe mode；`<pre>` 只显示文本。
- 单次输出 1 MiB 上限；超出走 artifact。

### 9.6 审批与职责分离

- L4/L5 不能自审批；`requester != approver`。
- L5 使用 `ApprovePolicy` + 明确原因 + typed confirmation；审批人记录在 `decided_by`。
  双人审批是未来项，需要独立审批表，不在 v2 范围。
- 审批超时默认拒绝；`intercept_pending.expires_at` + sweeper。
- 审批卡片显示：目标、公司、授权、命令/动作、风险、原因、requester、文件写入的 hash/size（不显示内容）。
- 审批通过后不自动永久放行；后续同类动作仍按策略。

### 9.7 审计与证据

每个动作至少写：

- `postex_actions`：业务证据（append-only）。
- `audit_events`：生命周期/权限/配置变更、下载、审批。
- `postex_artifacts`：文件/大输出。
- `finding_postex_actions`：报告引用。
- `activity`：任务转录里的 compact 事件。

审计字段：

- actor_type/actor_id
- company_id/task_id/asset_id/session_id/action_id
- action/risk_tier/approval_id
- before/after（配置变更）
- request_id/remote_addr

### 9.8 生命周期、清理与急停

- **全局开关**：`access.enabled=false`；关闭后所有动作 409/403。
- **policy epoch**：`settings('access.policy_epoch')`；急停时 +1，queued/dispatching 动作全部拒绝。
- **公司急停**：撤销授权 → 动作立即拒绝；可选关闭会话。
- **任务归档**：origin task 的会话标记 `orphaned`（UI 提示），不自动杀，避免误伤其他任务。
- **授权过期**：动作立即拒绝；宽限期后关闭会话（可配置）。
- **演练结束**：停 listener → 关闭会话 → 删除 payload → 清理 artifact → 保留审计摘要。
- **保留策略**：动作元数据默认 180 天；输出/artifact 默认 30 天；按公司/任务可配。
- **未归属会话的强制关闭**：走 `SystemAdmin` 的 force-close + audit，不写 `postex_actions`；
  正常关闭仍要求归属确认。

### 9.9 RBAC 与资源归属

当前 Suncrow 只有 `admin/operator`：

- `operator`：查看/操作授权范围内的会话，批准 L3/L4。
- `admin`：配置 provider/payload、TLS insecure、批准 L5、unknown 对账。
- 资源归属按 `company_id`；后续再做公司级 RBAC。

不要用 `Operate` 一把梭：能跑扫描不等于能操作 C2。后续新增
`AccessRead`/`AccessWrite`/`C2Admin` 三个位。

### 9.10 威胁模型

| 威胁 | 攻击路径 | 控制 |
| --- | --- | --- |
| 操作员账号被盗 | 直接操作 WebShell/Sliver | 短会话、L5 强确认、IP 限制、审计告警 |
| Prompt injection | 目标输出诱导 AI 执行高危命令 | untrusted boundary、只读默认、L3+ 审批、工具最小化 |
| 恶意 Sliver 返回伪造会话 | 诱导操作 | provider allowlist、TLS pin、独立凭据、动作仍走本地审批 |
| WebShell 密码泄露 | DB/日志/备份/错误信息 | sealed secret、脱敏、日志审计 |
| SSRF | 恶意 URL/重定向 | scheme/host 校验、target gate、pinned dialer、禁止任意代理 |
| 跨会话任务注入 | 用 A 会话的 task_id 打 B 会话 | session 归属校验、external_task_id、幂等键 |
| 跨公司 payload | 复用 A 公司 implant 打 B 公司 | payload 绑定 company+authorization、下载审计 |
| 孤儿 listener | 演练结束未关闭，长期暴露 | 生命周期、急停、清理向导、端口监控 |
| 数据外带 | AI 批量下载/输出敏感文件 | 输出限额、下载审批、DLP/保留策略 |
| 证据被删 | 删 session/任务级联 | append-only、RESTRICT、软删除、快照 |

---

## 10. UI / UX

### 10.1 信息架构

新增侧边栏分组 **Access**（放在 Runtime 下）：

```text
Access
  ├── Overview          /access
  ├── WebShell          /access/webshell
  ├── C2                /access/c2          (c2.enabled)
  └── Providers         /access/providers   (SystemAdmin)
```

同时嵌入：

- 任务详情：`Access` tab，显示该任务用过的会话/动作。
- 资产详情：`Access` tab，显示该资产上的会话。
- 公司详情：`Access` tab，显示授权窗口内的会话。
- Dashboard：活跃会话、待审批、异常 provider 卡片。

**不要**再新增一个 `Sessions` tab；现有的 `Sessions` 是 main/worker 会话段。

### 10.2 页面

**Access Overview**

- 过滤：kind、status、company、task、asset、risk、owner。
- 列：目标、类型、公司、资产、状态、最后活动、待审批数。
- 顶部警告：未归属会话 / 无 active 授权 / provider degraded / L5 待审批。

**Session Detail**

- Header：session id、目标、公司、资产、授权、状态、owner。
- Tabs：Console、Files、Tasks（C2）、Evidence、Audit、Settings。

**WebShell**

- 左连接列表 + 右 Tab（Console/Files/History/Evidence/AI/Settings）。
- 状态徽标：online/offline/probing/unverified/revoked。
- 连接表单：URL、类型、方法、参数名、密码（只写）、编码、OS、TLS、资产。
- 删除/吊销：二次确认 + 影响提示。

**C2**

- Provider 卡片：health、endpoint、last error、last sync。
- Listener 表：provider、protocol、bind/callback、status、company。
- Session 表：host/user/os/ip、listener、status、last seen、sleep。
- Task 抽屉：状态、审批、输出、artifact。
- Payload 表：os/arch/format/hash/status/download。

### 10.3 关键流程

**从任务打开 WebShell**

```text
Task detail → Access → New WebShell session
  → 选择/创建连接（公司+资产自动带入）
  → Probe
  → 绑定 task scope
  → Console 执行 whoami
  → 动作写入 timeline
  → 一键 “Add to finding evidence”
```

**AI 请求高危命令**

```text
Agent calls access_exec
  → service 判定 L4
  → action=awaiting_approval
  → UI 审批卡：目标/命令/原因/影响
  → 批准 → queued → dispatcher 执行
  → AI 的 WaitAction 返回结果
```

**C2 会话上线**

```text
Provider sync → new session (unattributed)
  → 自动建议 asset（IP/hostname）
  → 操作员确认公司/资产
  → attribution_status=confirmed
  → 才能执行动作
```

### 10.4 状态与空态

- 无授权：显示公司授权链接 + “只读历史”提示。
- Provider degraded：显示最后错误 + “重试同步”；禁用新动作。
- Session unattributed：显示“确认公司和资产”引导；禁用动作。
- Session stale：显示最后心跳 + “重新绑定/关闭”。
- Action unknown：显示“可能已执行，请人工对账”；不显示“重试”主按钮。
- 待审批：全局 badge + 会话内高亮。
- 输出截断：显示 `truncated` + artifact 下载。

### 10.5 设计语言

- 复用 Suncrow 现有暗色/金色品牌与组件，不引入新的 UI 框架。
- 风险等级固定色：L1 中性、L2 蓝、L3 琥珀、L4 橙、L5 红。
- 所有危险动作按钮必须有文字标签，不只图标。
- 所有 Access 页面必须显示目标/授权上下文，不能只显示 session id。

---

## 11. 实施路线

> 估算按 1 名后端 + 1 名前端 + 0.5 名测试/安全评审；实际以团队为准。

| 阶段 | 范围 | 退出标准 | 估算 |
| --- | --- | --- | --- |
| P0 | 执行模型 ADR、0058 迁移、能力接口、开关/权限、威胁模型 | 空库/旧库迁移可执行；接口单测；评审通过 | 1 周 |
| P1 | WebShell panel-direct：连接 CRUD、secret、探活、exec、账本、audit、最小 Console | PHP/ASPX 容器可执行；target gate 生效；secret 不出 API | 2 周 |
| P2 | WebShell 文件、artifact、异步审批、SSE、activity/evidence/finding、任务/资产 Access UI | 文件读写在 L4 审批后执行；动作可进报告 | 2–3 周 |
| P3 | Agent 工具、风险分级、自审批拦截、脱敏、终端安全 | AI 只传 session id；L3+ 审批；无 secret 泄露 | 2 周 |
| P4 | Sliver adapter：provider 配置、sync、session、interactive/beacon、listener 镜像、payload、C2 UI | 实验室可列会话/执行 whoami/下载/取消 | 3–4 周 |
| P5 | 多实例、Runner 传输（可选）、清理/保留、HA、压测 | 跨实例 SSE/队列正常；急停可用；压测达标 | 2–3 周 |

### 11.1 P1 最小闭环

只做“能安全地用”：

- 连接表 + secret 加密
- 探活 + OS/编码
- exec（只允许 L1/L2；L3+ 在 P2 审批接入前一律拒绝）
- 目标门禁 + 资源 ACL
- 动作账本 + audit
- 最小 Console UI

不做文件、AI 工具、C2、Runner。

### 11.2 P2 安全闭环

- 文件 list/read/write/delete/upload/download
- artifact + hash
- 异步审批 + expires_at
- SSE + activity
- finding 关联
- 任务/资产 Access UI

### 11.3 P3 AI 闭环

- `access_*` 工具
- 风险分级 + 审批
- 自审批拦截 / L5 强确认
- 脱敏/终端安全
- unknown 对账 UI

### 11.4 P4 Sliver 闭环

- Provider 配置 + 健康检查
- 同步 session/listener
- interactive exec / beacon task
- 文件上传/下载
- payload build/download
- C2 UI

### 11.5 P5 运营化

- 多实例 SSE/队列/lease
- Runner 侧 WebShell（带签名目标策略）
- 急停/清理向导
- 保留/归档
- 动作账本按月分区/归档
- 指标/告警

### 11.6 未来可选（不承诺）

- 第二个 C2 provider（Mythic/custom）
- 原生 HTTP beacon（仅实验室，需单独立项）
- C2 pivot/SOCKS 接入

---

## 12. 测试与验收

### 12.1 单元测试

- WebShell 命令构造：Linux/Windows、路径引号、base64、chunk。
- OS/encoding 探测：UTF-8/GBK/GB18030、Windows/POSIX。
- 风险分级：`whoami` L1、`cat /etc/passwd` L3、`rm -rf` L5、未知命令 L4。
- Secret 脱敏：API/日志/动作 request 不含密码/cookie。
- 授权门禁：无授权、过期、越 scope、provider degraded、unattributed。
- 状态机：queued→dispatching→unknown、审批超时、cancel。
- Idempotency：同 key 同 payload 返回同一 action；同 key 不同 payload 拒绝。

### 12.2 集成测试（PG）

- 迁移幂等；旧库升级；索引/约束。
- `company_authorizations` 窗口边界 + `scope_snapshot`。
- dispatcher `SKIP LOCKED` 并发；lease 过期 → unknown。
- 审批决定跨实例 → action queued（通过 DB/钩子，不依赖内存）。
- 任务删除 → action 保留 + task_name_snapshot。
- 资产合并 → `webshell_connections`/`postex_sessions`/`postex_actions` 的 asset_id 重写。
- 会话软删除 → 账本/产物仍可读。

### 12.3 端到端测试

- 本地 PHP WebShell 容器：exec/list/read/write/delete/upload/download。
- ASPX/GBK 测试页：编码和 OS 探测。
- Sliver 实验室：listener、session、whoami、download、cancel。
- 权限测试：operator 不能改 provider；AI 不能传 URL/密码；L5 默认拒绝。

### 12.4 安全测试

- SSRF：`http://127.0.0.1`、`file://`、重定向到内网、DNS rebinding、代理绕过。
- 路径穿越：`../../etc/passwd`、Windows ADS、符号链接。
- 跨会话：A 的 task_id 打 B、伪造 session_id、重放结果。
- 秘密泄露：API 响应、SSE、日志、错误、artifact 元数据。
- 并发：同一连接两条命令交错；同一 action 重复提交。
- XSS：artifact 下载 HTML/SVG；终端输出 ANSI/OSC 注入。
- 自审批：requester 尝试批准自己的 L4/L5。

### 12.5 验收清单

- [ ] 没有 active 授权时，任何动作都返回 deny。
- [ ] AI 工具只接受 session/action id，不接受 URL/密码/token。
- [ ] L3+ 动作都有 `intercept_pending` 记录；L5 默认拒绝。
- [ ] 每个动作都有 `postex_actions` 行和 audit 行。
- [ ] WebShell secret 不出现在任何 API/日志/动作请求中。
- [ ] WebShell 请求经过 target gate，重定向/DNS rebinding 被拦截。
- [ ] 崩溃/响应丢失的动作进入 `unknown`，不自动重试。
- [ ] 任务删除/资产合并后，历史动作仍能显示公司/资产/任务快照。
- [ ] 未归属 C2 会话不能执行动作。
- [ ] 报告能引用“命令 + 输出 + 哈希 + 审批人”。

---

## 13. 风险与开放问题

| 问题 | 现状/风险 | 建议 |
| --- | --- | --- |
| Provider 多租户 | Sliver 可能是共享基础设施，凭据/会话跨公司 | P4 先支持 dedicated provider；共享 provider 只给单租户部署 |
| Session ID 可枚举 | BIGSERIAL 暴露数量/顺序 | 需要时加 `public_id UUID`，不改内部主键 |
| WebShell 会话粒度 | 一连接一会话 vs 一任务一会话 | P1 一连接一会话，动作带 task/conversation 快照 |
| L5 强确认 | 单管理员可能误操作 | P3 做 requester != approver；P5 再评估双人/双因素 |
| 数据保留 | 输出可能含敏感数据 | 默认 30 天 artifact / 180 天元数据，按公司配置 |
| Sliver 许可证 | GPLv3 | 独立进程/gRPC，分发前法务复核 |
| C2 出站控制 | Suncrow 不在 dial 路径 | 明确限制；强控制靠 Runner/网络层 |
| Runner 侧 WebShell | panel 不一定直达目标 | P5 做签名目标策略 + Runner 侧 gate；P1 不做 |
| 多操作员并发 | 同一会话互相打断 | 会话级 advisory lock + UI 提示 |
| 任务删除 | 会话可能变孤儿 | 删除/归档时检测并提示；不静默留活口 |
| 原生 beacon | 安全/维护成本高 | 不做；仅未来实验室单独立项 |
| 动作账本增长 | 每条命令一行，长期很大 | 按月分区/归档；preview 16 KiB，完整输出进 artifact |
| unknown 积压 | 崩溃/超时需要人工对账 | unknown badge + 告警 + 定期清理 SLA |

---

## 14. 代码落点

| 文件/目录 | 内容 |
| --- | --- |
| `db/migrations/0058_postex_plane.sql` | 表、索引、约束、intercept 扩展 |
| `db/postex_sessions.go` | 会话 CRUD、归属、状态机、同步 upsert |
| `db/postex_actions.go` | 动作账本、幂等、队列 claim/lease、unknown 对账 |
| `db/postex_artifacts.go` | 产物登记、GC、下载查询 |
| `db/webshell_connections.go` | 连接 CRUD、secret 读写 |
| `db/c2_sliver.go` | Provider/listener/payload 存储 |
| `postex/service.go` | 编排、授权、审批、入队 |
| `postex/dispatcher.go` | claim、lease、执行、unknown |
| `postex/approval.go` | `OnApprovalResolved`、超时 sweeper、幂等 |
| `postex/risk.go` | L1–L5 分类 |
| `postex/webshell.go` | WebShell transport |
| `postex/target.go` | session→asset→target gate bridge |
| `postex/redact.go` | secret/输出脱敏、终端 sanitize |
| `postex/c2.go` | 窄能力接口 |
| `postex/sliver.go` | Sliver adapter |
| `intercept/approval_request.go` | 非阻塞 `Request`（创建 pending + expires_at） |
| `server/postex_api.go` | `/api/access/*` |
| `server/webshell_api.go` | `/api/webshell/*` |
| `server/c2_api.go` | `/api/c2/*` |
| `agent/access_tools.go` | Agent 工具 |
| `agent/toolcatalog.go` | 种子/默认绑定 |
| `web/src/app/(main)/access/...` | Access UI |
| `web/src/navigation/sidebar/sidebar-items.ts` | 导航 |

---

## 15. 附录

### 15.1 CyberStrikeAI 源码锚点

- C2 Manager：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/c2/manager.go`
- C2 类型：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/c2/types.go`
- HTTP beacon：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/c2/listener_http.go`
- C2 数据库：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/database/c2.go`
- C2 MCP 工具：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/app/c2_tools.go`
- C2 HITL 桥：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/app/c2_hitl_bridge.go`
- WebShell handler：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/handler/webshell.go`
- WebShell 探测：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/handler/webshell_probe.go`
- WebShell 上下文：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/handler/webshell_context.go`
- WebShell 数据库：`https://github.com/Sycun/CyberStrikeAI/blob/main/internal/database/webshell.go`
- 文档：`https://github.com/Sycun/CyberStrikeAI/blob/main/docs/zh-CN/c2.md`
- 文档：`https://github.com/Sycun/CyberStrikeAI/blob/main/docs/zh-CN/webshell.md`
- 安全模型：`https://github.com/Sycun/CyberStrikeAI/blob/main/docs/zh-CN/security-model.md`
- RBAC：`https://github.com/Sycun/CyberStrikeAI/blob/main/docs/zh-CN/rbac.md`

### 15.2 Suncrow 代码锚点

- 架构：`docs/ARCHITECTURE.md`
- 远程 Agent：`docs/remote-agent.md`、`docs/remote-agent-status.md`
- 秘密：`db/secrets.go`
- 权限：`server/perm/perm.go`
- 路由：`server/routes.go`、`server/server.go`
- 审批：`intercept/`、`db/intercept.go`
- 目标门禁：`intercept/target_gate.go`、`intercept/target_dial.go`
- 证据：`evidence/store.go`、`db/finding_traffic.go`
- 工具：`agent/tools.go`、`agent/tools_insert.go`、`agent/toolcatalog.go`
- HTTP 工具安全写法：`server/customtool.go`
- 资产合并：`db/migrations/0057_asset_canonical_key.sql`
- 任务删除：`db/tasks.go`
- SSE 广播：`server/broadcast.go`

### 15.3 WebShell 请求模板示例

```json
{
  "method": "POST",
  "content_type": "application/x-www-form-urlencoded",
  "params": {
    "pass": "{{secret.password}}",
    "cmd": "{{command}}"
  },
  "headers": {
    "User-Agent": "Mozilla/5.0 (compatible; Suncrow-WebShell/1.0)"
  },
  "response": {
    "mode": "raw",
    "encoding": "auto"
  }
}
```

### 15.4 0058 迁移检查清单

- [ ] 所有表/索引/约束在空库可执行。
- [ ] 旧库升级可重复执行（`IF NOT EXISTS`/`ADD COLUMN IF NOT EXISTS`）。
- [ ] `intercept_pending.expires_at` 已加。
- [ ] `access.enabled=false`、`c2.enabled=false`、`access.policy_epoch=0` 已写入 settings。
- [ ] `suncrow_merge_duplicate_assets()` 已包含三张新表的 `asset_id` 重写。
- [ ] `postex_actions` 的 append-only/软删除策略已写进代码评审。
- [ ] `secretColumn` 注册了 `webshell_connections.secret`、`c2_providers.credential`。
- [ ] `audit_events` 的 action 名称已定义。
- [ ] 所有 `updated_at` 表已挂 `set_updated_at()` 触发器。
- [ ] 迁移回滚策略（fix forward）已确认。
