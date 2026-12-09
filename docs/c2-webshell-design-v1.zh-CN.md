# Suncrow C2 与 WebShell 管理设计

> 调研对象：`Sycun/CyberStrikeAI`（`main`，核对时的内容树 `1493410a33ffe4bacc0e9392e3770eebddc12f9f`，2026-12-08）
>
> 目标：回答三个问题——CyberStrikeAI 怎么做的、哪些能借鉴、Suncrow 应该怎么设计。
>
> 结论先行：**不要把 CyberStrikeAI 的单体内置 C2 原样搬进 Suncrow。** Suncrow 更适合做一层
> “后渗透会话面（Session Plane）”：WebShell 原生接入，C2 以外部 provider 适配器优先，
> 每个动作都绑定公司授权、任务/会话范围、审批和证据。原生 beacon 只作为后续的实验室能力，
> 不作为第一阶段的必经之路。

---

## 0. TL;DR

1. **CyberStrikeAI 的功能是完整的“能用”闭环**：C2 有 Listener、Session、Task、Payload、
   Profile、Event、File 七类对象；WebShell 有连接、命令执行、文件操作、命令历史、AI 会话。
   两者都注册成 MCP 工具，并接入 HITL。
2. **它的实现是单机优先**：SQLite + 内存 listener + 同进程 Web 管理面。C2 的 6 张表和
   WebShell 连接表都围绕“本进程能跑起来”设计，而不是围绕资产、授权、证据和多实例。
3. **它的安全边界有明显缺口**：WebShell 密码明文入库、HTTP 客户端默认跳过 TLS 校验、
   `webshell_exec` 只按 `connection_id` 取连接、C2 的 `exec/shell` 没有被标记为危险任务。
   这些缺口正是 Suncrow 应该补上的地方。
4. **Suncrow 的机会不是“再造一个 C2”，而是把 C2/WebShell 变成证据链的一部分**：
   会话必须能回答“它属于哪个公司、哪份授权、哪个任务、哪个资产、谁在什么时候执行了什么、
   结果是什么、是否经过审批”。
5. **推荐路线**：
   - P1：WebShell 原生管理（连接、探活、命令、文件、审批、审计、证据）。
   - P2：统一会话/动作账本 + Agent 工具 + 任务/资产详情联动。
   - P3：C2 Provider 框架 + Sliver 适配器（gRPC）。
   - P4：Mythic 适配器、原生 HTTP beacon（实验室模式）、Runner 侧 listener。
   - P5：HA、清理闭环、保留策略、红蓝对抗复盘报表。

---

## 1. CyberStrikeAI 调研

### 1.1 功能地图

| 模块 | 能力 | 主要代码 |
| --- | --- | --- |
| C2 Listener | 创建、启动、停止、删除；支持 `tcp_reverse`、`http_beacon`、`https_beacon`、`websocket` | `internal/c2/listener*.go`、`internal/c2/manager.go` |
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

### 1.3 C2 的执行链路

以 HTTP beacon 为例：

```text
implant
  POST /check_in        X-Implant-Token + AES-GCM(body)
  GET  /tasks?session_id
  POST /result          X-Implant-Token + AES-GCM(body)
  POST /upload?task_id
  GET  /file/<task_id>
        │
        ▼
HTTPBeaconListener
  checkImplantToken()        恒定时间比较
  DecryptAESGCM()            AES-256-GCM，nonce 每条随机
  BindC2HTTPIdentity()       session identity 绑定
  Manager.IngestCheckIn()    首次上线触发 hook；普通心跳不写事件
  PopTasksForBeacon()        队列任务置为 sent
  IngestTaskResult()         写结果、blob、hook
        │
        ▼
SQLite + EventBus + SSE
```

几个值得借鉴的细节：

- **404 伪装**：鉴权失败返回普通 404 HTML，不暴露“这里是 C2 listener”。
- **AAD 绑定**：`EncryptAESGCMWithAAD` 已提供，可用于把密文绑定到 session/task，防止跨会话重放；
  但 HTTP listener 主路径目前只用了无 AAD 的 `EncryptAESGCM`，这是一个可改进点。
- **首次上线才发 critical 事件**：普通心跳只更新 `last_check_in`，避免按 sleep 周期写爆事件表。
- **任务结果 blob**：截图等二进制经 base64 回传，落盘前做路径约束和后缀白名单。
- **listener 恢复**：启动时把 DB 中 `status=running` 的 listener 重新拉起，失败标记 `error`。

### 1.4 WebShell 的实现

WebShell 连接模型很轻：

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

GET 模式则把同样的参数拼到 query string。文件操作不是独立协议，而是把 `list/read/write/...`
翻译成目标 OS 的 shell 命令，再走同一个命令通道：

- Linux：`ls -la`、`cat`、`echo <b64> | base64 -d > file`、`rm -f`、`mv -f`、`mkdir -p`
- Windows：`dir /a`、`type`、PowerShell `[IO.File]::WriteAllBytes`、`del /q /f`、`move /y`、`md`

另外做了三件很实用的事：

1. **OS 探测**：`echo :OSPROBE_%OS%:END`。Windows cmd 会把 `%OS%` 展开成 `Windows_NT`，
   POSIX shell 会原样回显 `%OS%`，一条命令即可区分。
2. **编码处理**：`auto/utf-8/gbk/gb18030`，auto 先试 UTF-8，失败再用 GB18030 兜底。
3. **AI 上下文**：把连接 ID、备注、目标 OS、推荐命令集、编码、可用工具注入模型提示词，
   并把连接与 AI 会话关联，支持按连接查看历史。

### 1.5 安全评估：哪些不能照搬

| 问题 | 代码证据 | 风险 | Suncrow 的对策 |
| --- | --- | --- | --- |
| WebShell 密码明文入库 | `internal/database/webshell.go` 直接存取 `password` | 数据库/备份泄露即失守 | `db/secrets.go` AES-256-GCM 列加密，AAD 绑定表列 |
| HTTP 客户端默认 `InsecureSkipVerify: true` | `internal/handler/webshell.go` 构造函数 | 中间人可劫持会话 | 默认校验；自签证书需显式开关并记录指纹 |
| WebShell 执行不经过目标范围门禁 | `Exec`/`FileOp` 只校验 URL scheme | 可打非授权目标 | 复用 `intercept` 目标门禁 + task/conversation scope |
| MCP `webshell_exec` 只按 `connection_id` 取连接 | `internal/app/app.go` 中 `db.GetWebshellConnection(cid)` 后直接执行 | 资源级 ACL 可能被绕过 | 统一在 transport/service 层做资源 ACL，而不是只在管理工具里做 |
| WebShell 执行没有 HITL | 前端 `POST /api/webshell/exec` 直接执行 | 人工/AI 都可无审批写文件、删文件 | 命令级风险分级 + L3/L4/L5 审批 |
| C2 `exec/shell` 不算危险任务 | `IsDangerousTaskType` 只列 `kill_proc/upload/self_delete/port_fwd/socks/load_assembly/persist` | 任意命令执行绕过 C2 HITL | 按“命令内容 + 目标 + 动作”分级，不按 task_type 一刀切 |
| 单机 listener + SQLite | 内存 `runningListeners`、`data/*.db` | 多实例冲突、HA 困难 | listener 放 Runner；PG 作为唯一事实源 |
| 没有资产/证据模型 | 只有 `project_id`，没有 `asset_id`/evidence 绑定 | 结果无法直接进报告/复盘 | `sessions` 绑定 asset/task/company；`session_actions` 作为证据账本 |

> 说明：这里列的是“设计上应避免的缺口”，不是说 CyberStrikeAI 没有其他防护。它的
> RBAC、审计、HITL 文档和实现都下了功夫；只是在 WebShell/C2 这条最高风险的路径上，
> 资源级授权和命令级审批还不够统一。

### 1.6 对 Suncrow 的启示

**值得借鉴：**

- 会话/任务/事件的对象划分清楚，UI 和 API 容易理解。
- HTTP beacon 的 404 伪装、恒定时间 token 比较、AES-GCM 信封、首次上线事件去重。
- WebShell 的 OS 探测、编码兜底、文件命令构造、连接级 AI 上下文。
- 把高风险动作桥接到统一审批流，而不是另起一套审批。

**必须改进：**

- 从“项目”升级到“公司 + 授权 + 任务 + 资产”的四维绑定。
- 从“连接密码”升级到“加密凭据 + 资源 ACL + 动作审批”。
- 从“结果留在任务表”升级到“动作账本 + 证据/产物 + 报告引用”。
- 从“单机 listener”升级到“Provider 适配器 + Runner 侧 listener”。

---

## 2. Suncrow 现状与设计约束

### 2.1 可复用的底座

| 能力 | 现有实现 | 在本设计中的用途 |
| --- | --- | --- |
| 公司与授权 | `companies`、`company_scope`、`company_authorizations` | 会话归属、授权窗口校验 |
| 资产图谱 | `assets`、`task_scope`、`task_asset_links` | 会话绑定资产、动作范围校验 |
| 任务/探索图 | `tasks`、`explorations`、`activity` | 会话挂任务、动作写活动/证据 |
| 审批 | `intercept`、`intercept_rules`、`intercept_pending` | C2/WebShell 动作审批、超时拒绝 |
| 目标门禁 | `intercept.PinnedDialer`、`RedirectCheck`、`GateRenderedURL` | WebShell HTTP 目标校验、防 DNS rebinding/重定向 |
| 流量与证据 | `traffic`、`evidence.Store`、`traffic_evidence_snapshots` | WebShell 请求/响应证据、产物哈希 |
| 秘密管理 | `db/secrets.go` AES-256-GCM | WebShell 密码、C2 provider 凭据、listener 密钥 |
| 远程 Agent | `runners`、mTLS link、yamux、`runner_control_outbox` | 原生 listener 的落点、C2 控制面 |
| 审计 | `audit_events`、`recordAuditTx` | 生命周期与高危操作审计 |
| 权限 | `server/perm`：`View/Operate/ApproveTask/ApprovePolicy/SystemAdmin` | 路由与动作授权 |
| Agent 工具 | `agent.ToolSet`、`BuiltinToolSeeds`、`ToolResolve` | 注册 C2/WebShell 工具并按 Agent 绑定 |

Suncrow 已经有两套“远程执行”语义，必须区分清楚：

- **Runner/Remote Agent**：已授权的基础设施节点，用于扫描、代理、远程 worker。它是“我们自己的执行节点”。
- **C2 Session**：目标环境中的植入体/后渗透会话。它是“被测试目标上的访问通道”。

两者可以复用链路和调度代码，但**不能共用信任模型**：Runner 是平台资产，C2 Session 是目标资产；
前者按公司授权绑定，后者还要额外按任务 scope 和动作审批约束。

### 2.2 不能照搬的地方

| CyberStrikeAI | Suncrow 的现实 |
| --- | --- |
| SQLite 单库 | PostgreSQL；迁移必须编号、幂等、可回滚（fix forward） |
| `project_id` | `company_id` + `task_id` + `asset_id` + `authorization_id` |
| 单进程 listener | 多实例 panel + Runner；listener 不能绑定在 Web 进程上 |
| 密码明文 | AES-GCM secret column + 掩码返回 |
| 连接即权限 | 连接是配置，动作才是权限；每次动作重新校验 |
| MCP 工具直接执行 | Agent 工具必须经过 `intercept` 与资源 ACL |
| HITL 只看 task_type | 命令级风险分级 + 目标 + 动作 + 审批策略 |

### 2.3 目标与非目标

**目标：**

- 让操作员在一个界面里管理 WebShell 连接和 C2 会话，并始终看到目标、授权、任务上下文。
- 让 AI 能安全地使用这些通道：只接受 `session_id`，不接触密码/密钥，不绕过审批。
- 让每个动作都能进入证据链：命令、输出、文件、审批人、时间、哈希。
- 让 C2 供应商可替换：先 Sliver，后 Mythic；不在 Suncrow 内重复造完整 C2。
- 让禁用/清理可执行：全局开关、公司级急停、任务归档时的孤儿会话处理。

**非目标（至少 P1/P2 不做）：**

- 不做免杀、持久化、凭据抓取、横向移动的自动化模块。
- 不做自动投递 payload；payload 生成必须人工触发并审批。
- 不把 C2 listener 暴露在公网默认配置里。
- 不用 AI 自动创建任意 URL/密码的 WebShell 连接。
- 不取代 Sliver/Mythic/Cobalt Strike 的成熟能力。

---

## 3. 关键设计决策

### D1：做“会话面”，不做“单体 C2”

把 WebShell 和 C2 统一抽象成两类会话：

- `kind=webshell`：Suncrow 自己实现的 HTTP 通道。
- `kind=c2`：通过 provider 适配器接入的外部/原生 C2。

统一的是**会话、动作、审批、证据、UI**；不统一的是**传输协议和 provider 能力**。

### D2：Provider 适配器优先，原生 beacon 后置

第一阶段不实现完整 beacon。理由：

- 成熟 C2 的 listener、payload、evasion、pivot 能力不是短期能追赶的。
- 自研 beacon 的维护成本和安全责任远高于适配器。
- Suncrow 的差异化在授权、证据、审批和 AI 编排，不在“再做一个 Sliver”。

推荐顺序：`WebShell 原生` → `Sliver 适配器` → `Mythic 适配器` → `原生 HTTP beacon（实验室）`。

如果必须短期内做出“CyberStrikeAI 式演示”，可以做一个**受限原生 HTTP beacon**：
只支持 HTTP/HTTPS、只支持 exec/file/sleep/exit、默认关闭、只在实验室网络启用。

### D3：授权在动作执行前重新计算

不能只在“创建连接/接入会话”时校验一次。每次动作都要重新检查：

1. 功能开关是否开启。
2. 公司授权是否在有效窗口内。
3. 目标资产是否在当前 task/conversation scope 内。
4. 会话是否仍 active，provider 是否 healthy。
5. 动作风险等级是否需要审批。

这对应 Suncrow 现有的“pin at dial time”思想：**决策不能只做在 UI 层，必须在真正发包/下发任务前再做一次。**

### D4：统一动作账本

所有动作写入 `session_actions`，无论是人、AI、API 还是系统触发。账本至少包含：

- 谁（actor_type/actor_id/source）
- 对哪个会话/任务/会话范围
- 什么动作（exec/file/task/listener/payload）
- 风险等级、审批记录
- 请求摘要、输出摘要、完整产物哈希
- 开始/结束时间、状态、错误

这张表是 UI 时间线、报告证据、审计复盘的共同来源。

### D5：原生 listener 放 Runner，不放 Web 进程

原因：

- 多实例 panel 不能同时 bind 同一个端口。
- Web 管理面和 C2 listener 应该网络隔离。
- Runner 已经有 mTLS link、控制 outbox、心跳和吊销机制。

做法：

- Panel 通过 `runner_control_outbox` 下发 `listener_start/listener_stop`。
- Runner 绑定端口、维护 beacon 会话，把事件/任务结果通过 link 回传。
- Panel 只在 PG 中保存 listener 的期望状态和观测状态。

外部 C2（Sliver/Mythic）不需要这条路径，因为 listener 在对方进程里。

### D6：AI 永远不接触原始凭据

Agent 工具只接受：

- `session_id`
- `connection_id`（仅管理类工具）
- 命令/路径/内容等业务参数

不接受：

- 任意 URL
- 密码/密钥/token
- provider 端点
- 原始 HTTP 请求模板

这样可以从根上避免“模型把凭据写到日志/输出/错误信息里”，也避免 Agent 绕过连接 ACL 直接打任意地址。

### D7：默认关闭，显式启用

- 全局设置 `sessions.enabled=false` 默认关闭。
- C2 还要额外 `c2.enabled=false`。
- WebShell 连接创建需要 `Operate`；C2 provider/listener/payload 需要 `SystemAdmin`。
- 没有 active `company_authorizations` 时，只允许查看历史，不允许新动作。

---

## 4. 总体架构

```mermaid
flowchart LR
    U["Web Console / API / Agent"] --> API["Suncrow API"]
    API --> SVC["postex.Service<br/>会话面服务"]
    SVC --> AUTH["Authorization Gate<br/>公司授权 + 任务范围 + 资产"]
    SVC --> RISK["Risk Classifier<br/>L1-L5"]
    RISK --> APPR["Intercept / Approval<br/>intercept_pending"]
    SVC --> LEDGER["session_actions<br/>动作账本"]
    SVC --> WS["WebShell Transport<br/>HTTP + template"]
    SVC --> PROV["C2 Provider Registry"]
    PROV --> SLIVER["Sliver gRPC"]
    PROV --> MYTHIC["Mythic GraphQL"]
    PROV --> NATIVE["Native Beacon (P4)"]
    WS --> TARGET["Target HTTP(S)"]
    SLIVER --> EXT["External C2 Server"]
    MYTHIC --> EXT
    NATIVE --> RUNNER["Suncrow Runner<br/>mTLS link"]
    RUNNER --> TARGET
    SVC --> EVID["Evidence / Artifacts"]
    SVC --> AUDIT["audit_events"]
    SVC --> PG["PostgreSQL"]
    SVC --> SSE["SSE / Live Events"]
```

核心原则：

- **PG 是唯一事实源**：会话、动作、审批、证据索引都在 PG。
- **Provider 是能力来源**：外部 C2 仍是它自己资源的权威；Suncrow 保存镜像和动作账本。
- **Runner 是原生 listener 的落点**：panel 不直接 bind C2 端口。
- **UI 不直接发包**：所有动作走 `postex.Service`，保证授权/审批/证据不被绕过。

---

## 5. 领域模型

### 5.1 实体关系

```mermaid
erDiagram
    companies ||--o{ webshell_connections : owns
    companies ||--o{ c2_providers : owns
    companies ||--o{ c2_listeners : owns
    companies ||--o{ sessions : owns
    assets ||--o{ sessions : targets
    tasks ||--o{ sessions : uses
    webshell_connections ||--o{ sessions : provides
    c2_providers ||--o{ c2_listeners : manages
    c2_listeners ||--o{ sessions : hosts
    sessions ||--o{ session_actions : records
    sessions ||--o{ session_artifacts : produces
    session_actions ||--o{ session_artifacts : attaches
    session_actions ||--o| intercept_pending : approved_by
    findings ||--o{ finding_session_actions : cites
    session_actions ||--o{ finding_session_actions : supports
```

### 5.2 表设计

> 建议作为 `db/migrations/0058_session_plane.sql` 引入。下面是核心 DDL，实际实现时按
> Suncrow 的迁移规范拆成小步，并补上索引、触发器和回填。

#### 5.2.1 C2 Provider

```sql
CREATE TABLE c2_providers (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL
                      CHECK (kind IN ('sliver','mythic','native','custom')),
    endpoint        TEXT NOT NULL DEFAULT '',
    -- Sealed JSON: operator cert/key/CA, API token, etc.
    credential      TEXT NOT NULL DEFAULT '',
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    status          TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','healthy','degraded','disabled')),
    last_error      TEXT NOT NULL DEFAULT '',
    last_checked_at TIMESTAMPTZ,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

`endpoint` 不是目标资产，属于平台基础设施。它需要独立的 SSRF 防护和 allowlist，
不能复用公司 target gate；但也不能允许任意用户填写。

#### 5.2.2 C2 Listener（外部镜像 / 原生拥有）

```sql
CREATE TABLE c2_listeners (
    id              BIGSERIAL PRIMARY KEY,
    provider_id     BIGINT NOT NULL REFERENCES c2_providers(id) ON DELETE CASCADE,
    external_id     TEXT NOT NULL DEFAULT '',
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    name            TEXT NOT NULL,
    protocol        TEXT NOT NULL DEFAULT '',
    bind_host       TEXT NOT NULL DEFAULT '',
    bind_port       INT CHECK (bind_port BETWEEN 1 AND 65535),
    callback_host   TEXT NOT NULL DEFAULT '',
    profile         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','stopped','starting','running','stopping','error')),
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_error      TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider_id, external_id)
);
```

外部 provider 的 listener 以 `external_id` 为幂等键；原生 listener 由 Suncrow 分配
`id`（`BIGSERIAL`），`external_id` 留空。若 future 需要对外暴露不可枚举的标识，
再加一列 `public_id TEXT UNIQUE`，不要把内部主键换成 UUID。

#### 5.2.3 WebShell 连接

```sql
CREATE TABLE webshell_connections (
    id                  BIGSERIAL PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id            BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    name                TEXT NOT NULL,
    url                 TEXT NOT NULL,
    shell_type          TEXT NOT NULL DEFAULT 'php'
                          CHECK (shell_type IN ('php','asp','aspx','jsp','custom')),
    method              TEXT NOT NULL DEFAULT 'POST'
                          CHECK (method IN ('GET','POST')),
    cmd_param           TEXT NOT NULL DEFAULT 'cmd',
    -- Sealed password/key/token. Never returned by list/get.
    secret              TEXT NOT NULL DEFAULT '',
    request_template    JSONB NOT NULL DEFAULT '{}'::jsonb,
    response_parser     JSONB NOT NULL DEFAULT '{}'::jsonb,
    encoding            TEXT NOT NULL DEFAULT 'auto'
                          CHECK (encoding IN ('auto','utf-8','gbk','gb18030')),
    target_os           TEXT NOT NULL DEFAULT 'auto'
                          CHECK (target_os IN ('auto','linux','windows')),
    tls_mode            TEXT NOT NULL DEFAULT 'verify'
                          CHECK (tls_mode IN ('verify','pinned','insecure')),
    tls_fingerprint     TEXT NOT NULL DEFAULT '',
    proxy_url           TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'unverified'
                          CHECK (status IN ('unverified','online','offline','revoked')),
    last_error          TEXT NOT NULL DEFAULT '',
    last_probe_at       TIMESTAMPTZ,
    last_used_at        TIMESTAMPTZ,
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

约束建议：

- `tls_mode='insecure'` 只能由 `SystemAdmin` 设置，并在 UI 上持续显示警告。
- `proxy_url` 只能是平台允许的代理类型/地址，不能是任意 URL。
- `asset_id` 在严格模式下必填；宽松模式允许先建连接，但动作前必须绑定资产。

#### 5.2.4 统一会话

```sql
CREATE TABLE sessions (
    id                  BIGSERIAL PRIMARY KEY,
    kind                TEXT NOT NULL CHECK (kind IN ('webshell','c2')),
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id            BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    -- Preferred scope; an action can override with its own task/conversation.
    task_id             BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    conversation_id     BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    webshell_connection_id BIGINT REFERENCES webshell_connections(id) ON DELETE SET NULL,
    c2_provider_id      BIGINT REFERENCES c2_providers(id) ON DELETE SET NULL,
    c2_listener_id      BIGINT REFERENCES c2_listeners(id) ON DELETE SET NULL,
    external_id         TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active','idle','offline','closing','closed','killed','stale')),
    hostname            TEXT NOT NULL DEFAULT '',
    username            TEXT NOT NULL DEFAULT '',
    os                  TEXT NOT NULL DEFAULT '',
    arch                TEXT NOT NULL DEFAULT '',
    pid                 INT,
    process_name        TEXT NOT NULL DEFAULT '',
    is_admin            BOOLEAN NOT NULL DEFAULT false,
    internal_ip         INET,
    external_ip         INET,
    sleep_seconds       INT NOT NULL DEFAULT 0 CHECK (sleep_seconds >= 0),
    jitter_percent      INT NOT NULL DEFAULT 0 CHECK (jitter_percent BETWEEN 0 AND 100),
    metadata            JSONB NOT NULL DEFAULT '{}'::jsonb,
    note                TEXT NOT NULL DEFAULT '',
    owner_user_id       BIGINT REFERENCES users(id) ON DELETE SET NULL,
    first_seen_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_at           TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (kind = 'webshell' AND webshell_connection_id IS NOT NULL AND c2_provider_id IS NULL)
        OR
        (kind = 'c2' AND c2_provider_id IS NOT NULL AND webshell_connection_id IS NULL)
    )
);

CREATE UNIQUE INDEX sessions_c2_external_uq
    ON sessions (c2_provider_id, external_id)
    WHERE kind = 'c2' AND external_id <> '';

CREATE INDEX sessions_company_status
    ON sessions (company_id, status, last_seen_at DESC);
CREATE INDEX sessions_task
    ON sessions (task_id, last_seen_at DESC)
    WHERE task_id IS NOT NULL;
CREATE INDEX sessions_asset
    ON sessions (asset_id, last_seen_at DESC)
    WHERE asset_id IS NOT NULL;
```

WebShell 的 `sessions` 行在连接第一次被使用时创建；同一连接可以只在
`conversation_id` 下使用，动作再显式带 `task_id`。C2 的 `sessions` 行由 provider 同步创建。

#### 5.2.5 动作账本

```sql
CREATE TABLE session_actions (
    id                  BIGSERIAL PRIMARY KEY,
    session_id          BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    task_id             BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    conversation_id     BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    action              TEXT NOT NULL
                          CHECK (action IN (
                            'exec','shell','file_list','file_read','file_write','file_delete',
                            'upload','download','screenshot','sleep','close','kill',
                            'listener_start','listener_stop','payload_build'
                          )),
    risk_tier           TEXT NOT NULL DEFAULT 'L3'
                          CHECK (risk_tier IN ('L1','L2','L3','L4','L5')),
    source              TEXT NOT NULL DEFAULT 'human'
                          CHECK (source IN ('human','ai','api','system')),
    actor_id            TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'pending'
                          CHECK (status IN (
                            'pending','awaiting_approval','queued','running',
                            'success','failed','denied','timeout','cancelled'
                          )),
    approval_id         BIGINT REFERENCES intercept_pending(id) ON DELETE SET NULL,
    idempotency_key     TEXT NOT NULL DEFAULT '',
    request             JSONB NOT NULL DEFAULT '{}'::jsonb,
    command             TEXT NOT NULL DEFAULT '',
    output_preview      TEXT NOT NULL DEFAULT '',
    output_sha256       TEXT NOT NULL DEFAULT '',
    output_bytes        BIGINT NOT NULL DEFAULT 0,
    output_truncated    BOOLEAN NOT NULL DEFAULT false,
    artifact_id         BIGINT,
    error               TEXT NOT NULL DEFAULT '',
    started_at          TIMESTAMPTZ,
    finished_at         TIMESTAMPTZ,
    duration_ms         BIGINT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX session_actions_idem
    ON session_actions (session_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE INDEX session_actions_session_time
    ON session_actions (session_id, created_at DESC);
CREATE INDEX session_actions_task_time
    ON session_actions (task_id, created_at DESC)
    WHERE task_id IS NOT NULL;
CREATE INDEX session_actions_status
    ON session_actions (status, created_at DESC)
    WHERE status IN ('pending','awaiting_approval','queued','running');
```

`request` 必须已脱敏：不存 WebShell 密码、provider token、完整认证头。
完整输出放 artifact；`output_preview` 只保留截断、脱敏后的摘要。

#### 5.2.6 产物

```sql
CREATE TABLE session_artifacts (
    id              BIGSERIAL PRIMARY KEY,
    session_id      BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    action_id       BIGINT REFERENCES session_actions(id) ON DELETE SET NULL,
    kind            TEXT NOT NULL DEFAULT 'output'
                      CHECK (kind IN ('output','upload','download','screenshot','payload','other')),
    filename        TEXT NOT NULL DEFAULT '',
    content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    sha256          TEXT NOT NULL,
    storage_uri     TEXT NOT NULL,
    encrypted       BOOLEAN NOT NULL DEFAULT true,
    expires_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX session_artifacts_session ON session_artifacts (session_id, created_at DESC);
CREATE INDEX session_artifacts_sha ON session_artifacts (sha256);
```

小输出可直接进 `output_preview`；大输出/文件走 artifact。`storage_uri` 可以是本地
hash-addressed 路径，也可以复用 S3 archive store；不要把大 blob 放进 PG。

#### 5.2.7 Payload（原生或外部镜像）

```sql
CREATE TABLE c2_payloads (
    id              BIGSERIAL PRIMARY KEY,
    provider_id     BIGINT NOT NULL REFERENCES c2_providers(id) ON DELETE CASCADE,
    listener_id     BIGINT REFERENCES c2_listeners(id) ON DELETE SET NULL,
    name            TEXT NOT NULL DEFAULT '',
    os              TEXT NOT NULL DEFAULT '',
    arch            TEXT NOT NULL DEFAULT '',
    format          TEXT NOT NULL DEFAULT '',
    sha256          TEXT NOT NULL DEFAULT '',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    storage_uri     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'building'
                      CHECK (status IN ('building','ready','distributed','expired','deleted','failed')),
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ
);
```

#### 5.2.8 与 finding 的关联

```sql
CREATE TABLE finding_session_actions (
    id          BIGSERIAL PRIMARY KEY,
    finding_id  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    action_id   BIGINT NOT NULL REFERENCES session_actions(id) ON DELETE CASCADE,
    role        TEXT NOT NULL DEFAULT 'supporting'
                  CHECK (role IN ('primary','supporting','counter')),
    note        TEXT NOT NULL DEFAULT '',
    position    INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (finding_id, action_id)
);
```

这样报告可以直接引用“某条命令 + 输出 + 哈希”，而不是只写一句“通过 WebShell 验证”。

#### 5.2.9 与现有 schema 的字段对齐

已按仓库现状核对，落地 DDL 时遵守以下约定：

- **主键统一 `BIGSERIAL`**：`companies`、`assets`、`tasks`、`conversations`、`users`、
  `findings`、`intercept_pending` 都是 `BIGSERIAL`；仓库内没有 UUID 主键，也没有
  `pgcrypto` 依赖。`sessions`/`c2_payloads` 同样用 `BIGSERIAL`。
- **`intercept_pending` 可以无会话**：`conversation_id` 本就允许 NULL（后台任务审批走这条路），
  所以 UI 发起的会话动作也能写审批行，不需要另建审批表。
- **`intercept_pending.task_id` 是 `TEXT`**，而 `tasks.id`/`sessions.task_id` 是 `BIGINT`。
  写审批行时把 task id 转字符串，回读靠 `session_actions.approval_id` 关联，不要反查
  `task_id` 做 join。
- **`findings.task_id` 可空**：会话动作关联 finding 时，`finding_session_actions` 是唯一
  关联来源，不要假设 finding 一定属于某个 task。
- **操作者字段用 `TEXT`**：沿用 `target_gate_exemption_log.changed_by` 的写法，
  `created_by` 存用户名/actor，不建指向 `users` 的外键（账号删除后审计仍需可读）。
- **时间列统一 `TIMESTAMPTZ NOT NULL DEFAULT now()`**，并沿用 `set_updated_at()` 触发器
  更新 `updated_at`。

### 5.3 状态机

```text
WebShell connection:
  unverified ──probe ok──> online ──probe fail──> offline
       │                      │                     │
       └──────── revoke ──────┴─────────────────────┘

Session:
  active ──idle timeout──> idle ──action──> active
     │                       │
     ├── provider lost ──────> stale
     └── close/kill ─────────> closed/killed

Action:
  pending ──approval needed──> awaiting_approval ──approve──> queued
     │                              │
     │                              ├── deny ──> denied
     │                              └── timeout ─> timeout
     └── no approval ──────────────> queued ──> running ──> success/failed/cancelled

Listener:
  stopped ──start──> starting ──ok──> running ──stop──> stopping ──> stopped
     └──────────────── error ──────────────────────────────────────> error
```

---

## 6. 服务与接口

### 6.1 Go 接口

建议新增包 `postex/`，避免和 `db.UserSession` 混淆。

```go
type Provider interface {
    Kind() string
    Health(ctx context.Context) (ProviderHealth, error)
    ListListeners(ctx context.Context) ([]Listener, error)
    StartListener(ctx context.Context, id string) error
    StopListener(ctx context.Context, id string) error
    ListSessions(ctx context.Context) ([]Session, error)
    GetSession(ctx context.Context, id string) (Session, error)
    SendTask(ctx context.Context, sessionID string, spec TaskSpec) (Task, error)
    GetTask(ctx context.Context, id string) (Task, error)
    CancelTask(ctx context.Context, id string) error
    Upload(ctx context.Context, sessionID, localPath, remotePath string) (Artifact, error)
    Download(ctx context.Context, sessionID, remotePath string) (Artifact, error)
    CloseSession(ctx context.Context, id string, kill bool) error
}

type WebshellTransport interface {
    Probe(ctx context.Context, conn *db.WebshellConnection) (ProbeResult, error)
    Exec(ctx context.Context, conn *db.WebshellConnection, command string) (ExecResult, error)
    FileOp(ctx context.Context, conn *db.WebshellConnection, op FileOp) (FileResult, error)
}
```

`postex.Service` 负责编排，不把 provider 细节泄漏给 handler：

```go
type Service struct {
    Store     *db.Store
    Providers map[string]Provider
    Webshell  WebshellTransport
    Gate      *intercept.Gate
    Approvals *ApprovalService
    Evidence  *evidence.Store
    Audit     *AuditWriter
}

func (s *Service) Exec(ctx context.Context, req ExecRequest) (*Action, error)
func (s *Service) FileOp(ctx context.Context, req FileRequest) (*Action, error)
func (s *Service) SendTask(ctx context.Context, req TaskRequest) (*Action, error)
```

### 6.2 动作流水线

```mermaid
sequenceDiagram
    participant UI as UI/Agent
    participant API as API
    participant SVC as postex.Service
    participant AUTH as Authorization Gate
    participant RISK as Risk Classifier
    participant APPR as Intercept
    participant TP as Transport/Provider
    participant LEDGER as session_actions
    participant EVID as Artifacts/Evidence
    participant SSE as SSE

    UI->>API: POST /api/sessions/{id}/exec
    API->>SVC: Exec(req)
    SVC->>AUTH: check(company, authorization, task scope, asset)
    AUTH-->>SVC: ok / deny
    SVC->>RISK: classify(command, action, target)
    RISK-->>SVC: L1..L5
    alt needs approval
        SVC->>APPR: create pending / wait
        APPR-->>SVC: approved / denied / timeout
    end
    SVC->>LEDGER: insert running action
    SVC->>TP: execute
    TP-->>SVC: output / artifact
    SVC->>EVID: store artifact + hash
    SVC->>LEDGER: finish action
    SVC->>SSE: action finished
    SVC-->>API: Action
    API-->>UI: JSON
```

关键要求：

- `Authorization Gate` 必须在 `TP.execute` 之前，不能再往后挪。
- `insert running action` 和 `execute` 之间要有幂等键；重复请求返回同一个 action。
- 审批等待期间 action 状态是 `awaiting_approval`，不占用 provider 并发配额。
- 失败也要落账本，不能只返回 HTTP 500。

### 6.3 REST API

统一用 `/api/sessions` 承接两类会话；`/api/webshell` 和 `/api/c2` 只做连接/Provider 管理。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/sessions` | `View` | 列表；过滤 kind/status/company/task/asset |
| GET | `/api/sessions/{id}` | `View` | 详情 + 最近动作 |
| POST | `/api/sessions/{id}/attach` | `Operate` | 绑定 task/conversation/asset |
| POST | `/api/sessions/{id}/detach` | `Operate` | 解除绑定 |
| POST | `/api/sessions/{id}/exec` | `Operate` | 执行命令；L3+ 走审批 |
| POST | `/api/sessions/{id}/file/list` | `Operate` | 列目录 |
| POST | `/api/sessions/{id}/file/read` | `Operate` | 读文件；L3 审批 |
| POST | `/api/sessions/{id}/file/write` | `Operate` | 写文件；L4 审批 |
| POST | `/api/sessions/{id}/file/delete` | `Operate` | 删除；L4/L5 |
| POST | `/api/sessions/{id}/upload` | `Operate` | 上传；L4 |
| GET | `/api/sessions/{id}/download/{artifactID}` | `Operate` | 下载，校验归属 |
| POST | `/api/sessions/{id}/close` | `Operate` | 关闭会话 |
| GET | `/api/sessions/{id}/actions` | `View` | 动作时间线 |
| GET | `/api/sessions/{id}/artifacts` | `View` | 产物列表 |
| GET | `/api/sessions/events` | `View` | SSE 实时事件 |
| GET/POST/PATCH/DELETE | `/api/webshell/connections...` | `Operate`/`SystemAdmin` | 连接 CRUD |
| POST | `/api/webshell/connections/{id}/probe` | `Operate` | 探活 |
| GET/POST/PATCH/DELETE | `/api/c2/providers...` | `SystemAdmin` | Provider 配置 |
| GET/POST | `/api/c2/listeners...` | `SystemAdmin` | listener 管理 |
| POST | `/api/c2/listeners/{id}/start` | `SystemAdmin` | 启动 |
| POST | `/api/c2/listeners/{id}/stop` | `SystemAdmin` | 停止 |
| GET | `/api/c2/sessions` | `View` | 会话列表（镜像） |
| POST | `/api/c2/sessions/{id}/tasks` | `Operate` | 下发任务（L3+ 审批） |
| GET | `/api/c2/tasks/{id}` | `View` | 任务状态 |
| POST | `/api/c2/tasks/{id}/cancel` | `Operate` | 取消 |
| POST | `/api/c2/payloads/build` | `SystemAdmin` | 生成 payload（需审批） |
| GET | `/api/c2/payloads/{id}/download` | `SystemAdmin` | 下载 payload |

请求示例：

```json
POST /api/sessions/123/exec
Idempotency-Key: 8f0c...

{
  "task_id": 123,
  "command": "whoami",
  "reason": "确认当前权限"
}
```

立即返回：

```json
{
  "action_id": 456,
  "status": "success",
  "risk_tier": "L1",
  "output": "www-data\n",
  "truncated": false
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

### 6.4 SSE 事件

```text
event: session.updated
data: {"session_id":"...","status":"active","last_seen_at":"..."}

event: action.updated
data: {"action_id":456,"session_id":"...","status":"running"}

event: action.finished
data: {"action_id":456,"status":"success","output_preview":"..."}

event: approval.updated
data: {"approval_id":789,"status":"allowed","decided_by":"operator"}
```

SSE 只推摘要；完整输出由 `/actions/{id}` 或 artifact 下载获取。

### 6.5 Agent / MCP 工具

建议工具名：

| 工具 | 用途 | 默认绑定 |
| --- | --- | --- |
| `list_sessions` | 列出可见会话 | 所有执行 Agent |
| `get_session` | 会话详情 + 最近动作 | 所有执行 Agent |
| `session_exec` | 执行命令 | Worker / Pentest |
| `session_file_list` | 列目录 | Worker / Pentest |
| `session_file_read` | 读文件 | Worker / Pentest |
| `session_file_write` | 写文件 | Worker / Pentest，默认 L4 审批 |
| `session_upload` | 上传文件 | 默认 L4 审批 |
| `session_download` | 下载文件 | 默认 L3 审批 |
| `session_close` | 关闭会话 | 默认 L4 审批 |
| `manage_webshell` | 连接管理（list/add/update/delete/test） | 默认仅 mainagent/Auto，需 `Operate` |
| `manage_c2_listener` | listener 管理 | 默认不绑定，需 `SystemAdmin` |
| `manage_c2_payload` | payload 生成/下载 | 默认不绑定，需 `SystemAdmin` |

约束：

- 所有工具只接受 `session_id`，不接受 URL/密码/token。
- 工具描述里加 untrusted-output note（复用 `mcpUntrustedNote`）。
- 输出超过阈值时返回 `truncated=true` + `artifact_id`，不把大文件塞进上下文。
- `session_file_write` 默认不绑定给 Worker；需要时由管理员显式勾选。
- `manage_c2_listener/payload` 默认不绑定任何 Agent；AI 不应自动起 listener 或生成 payload。

### 6.6 权限映射

第一阶段不新增 `perm` 位，复用现有能力：

| 操作 | 权限 |
| --- | --- |
| 查看会话/动作 | `View` |
| 建立会话、执行 L1/L2、文件读 | `Operate` |
| 批准 L3/L4 动作 | `ApproveTask` |
| 批准 L5 例外、跨任务策略 | `ApprovePolicy` |
| C2 Provider/listener/payload、WebShell TLS insecure | `SystemAdmin` |
| 用户/角色管理 | `UserAdmin` |

如果后续做公司级 RBAC，再增加 `SessionRead`/`SessionWrite`/`C2Admin` 三个位；
不要把现有 `Operate` 做成“万能写权限”。

---

## 7. WebShell 详细设计

### 7.1 连接模型

连接是“配置”，不是“授权”。一个连接可以：

- 属于一个公司；
- 绑定一个资产（推荐必填）；
- 被多个任务/会话复用；
- 但每次动作都必须指定当前 `task_id` 或 `conversation_id`，并重新校验 scope。

连接字段尽量少而稳定：

- `url`、`shell_type`、`method`、`cmd_param`
- `secret`（密码/密钥，sealed）
- `request_template`、`response_parser`
- `encoding`、`target_os`
- `tls_mode`/`tls_fingerprint`、`proxy_url`

### 7.2 协议模板

P1 先支持“一句话”表单型 WebShell：

```json
{
  "method": "POST",
  "content_type": "application/x-www-form-urlencoded",
  "params": {
    "pass": "{{secret}}",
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

P2 再支持加密型/自定义型：

- `codec` 是内置枚举：`plain`、`behinder-aes`、`godzilla-aes`、`custom-http`。
- 不允许用户上传/执行服务端脚本作为 codec。
- 自定义 HTTP 模板要做变量白名单（`secret`、`command`、`path`、`content_b64` 等），
  禁止任意模板函数/文件读取。

### 7.3 命令执行

```text
Resolve connection
  → decrypt secret
  → build request from template
  → target gate (scheme/host/port, scope, DNS pin)
  → HTTP client (proxy/TLS/redirect policy)
  → read limited body
  → decode charset
  → redact/truncate
  → session_actions + artifact
```

命令构造原则：

- Linux 用 POSIX 单引号转义；Windows 用 cmd 双引号转义。
- 写文件统一 base64：Linux `echo <b64> | base64 -d > path`；Windows PowerShell
  `[IO.File]::WriteAllBytes`。
- 不做字符串拼接式“命令模板替换”，至少对路径/内容做明确转义。
- 不使用 `sh -c` 二次包裹可执行文件路径，避免引号/变量注入。

### 7.4 文件操作

| 动作 | Linux | Windows | 风险 |
| --- | --- | --- | --- |
| list | `ls -la <path>` | `dir /a <path>` | L2 |
| read | `cat <path>` | `type <path>` | L3 |
| write | base64 decode → file | PowerShell write bytes | L4 |
| delete | `rm -f <path>` | `del /q /f <path>` | L4 |
| mkdir | `mkdir -p <path>` | `md <path>` | L3 |
| rename | `mv -f old new` | `move /y old new` | L4 |
| upload | chunk + decode | chunk + PowerShell append | L4 |
| download | `base64 <path>` / `dd` 分块 | PowerShell `ReadAllBytes` + base64 | L3 |

限制：

- 单次 inline 输出 1 MiB；超过走 artifact。
- 单次上传 32 MiB；更大走分块/专用下载通道。
- 路径不能为空；`list` 默认 `.`。
- 目录列表超过 5000 行要分页/截断，避免拖垮模型上下文。

### 7.5 OS 与编码探测

复用 CyberStrikeAI 的思路，但做得更严格：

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

### 7.6 证据与秘密

- `secret` 使用 `db/secrets.go` 的 `secretColumn{"webshell_connections","secret",false,""}`。
- API list/get 永远返回 `secret_set=true`，不返回密文/明文。
- 请求日志、错误信息、`session_actions.request` 都不包含 secret。
- WebShell 的 HTTP 请求**不走 recording proxy 的原始 body 捕获**，否则密码会进 traffic blob；
  改为在 `postex` 层记录脱敏 request 摘要 + response 输出。
- 如果确实需要抓包证据，只保存 response body + request 元数据（method/url/host/status/耗时），
  secret 字段用 `***` 替代。

### 7.7 UI

参考 CyberStrikeAI 的“左连接列表 + 右 Tab”，但增加 Suncrow 的上下文：

- 左栏：连接名、URL 主机、公司、资产、状态、最近使用、风险标签。
- 右栏 Tab：
  - **Console**：命令输入、输出、历史、清屏、复制。
  - **Files**：目录树/列表、读、写、上传、下载、删除。
  - **History**：命令历史 + 执行人 + 审批状态。
  - **Evidence**：动作/产物、关联 finding。
  - **AI**：该连接的 AI 会话。
  - **Settings**：编码、OS、TLS、代理、备注、吊销。
- 顶部常驻：公司授权状态、任务 scope、资产、最后探活。
- 写操作按钮必须显示风险等级；L4/L5 需要二次确认 + 原因。

---

## 8. C2 详细设计

### 8.1 Provider 适配器

Provider 负责把不同 C2 的模型归一化：

```text
Provider
  ├── Listener   （监听器/Job）
  ├── Session    （Session/Beacon/Callback）
  ├── Task       （命令/任务/Job）
  ├── Artifact   （文件/截图/loot）
  └── Event      （上线/掉线/任务/错误）
```

归一化字段：

| Suncrow | 含义 |
| --- | --- |
| `status` | `active/idle/offline/closed/killed/stale` |
| `session_kind` | `session`/`beacon`/`callback` |
| `task_type` | `exec/file/upload/download/pivot/persist/...` |
| `risk_tier` | 由 Suncrow 重新判定，不信任 provider 的“危险”标记 |
| `external_id` | provider 原生 ID |
| `provider_revision` | 用于幂等同步 |

### 8.2 Sliver 适配器（建议第一个）

Sliver 的 gRPC 服务 `SliverRPC` 已覆盖我们需要的对象：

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
| `sessions` | `GetSessions` / `GetBeacons` |
| `session_actions` | `Ps/Ls/Download/Upload/...` 调用记录 |
| `c2_payloads` | `Generate` / `ImplantBuilds` |

注意：

- Sliver 是 GPLv3；通过 gRPC 独立进程集成，避免把 Sliver 代码链接进 Suncrow。商用/分发前做许可证复核。
- provider 凭据用 mTLS 文件，不要用“用户名密码”硬编码。
- 只读同步可以高频；写操作必须走 Suncrow 审批。

### 8.3 Mythic 适配器（第二个）

Mythic 的核心对象是 `callback`、`task`、`payload`、`operation`，通过 GraphQL API 访问。

映射：

| Suncrow | Mythic |
| --- | --- |
| `sessions` | `callback` |
| `session_actions` | `task` |
| `c2_payloads` | `payload` |
| `c2_listeners` | `callback` 的 C2 profile / payload 配置（只读镜像优先） |

与 Sliver 不同，Mythic 的 listener 概念更偏“payload/C2 profile”，P3 先做只读镜像 + 任务，
不要急着做完整 listener 生命周期。

### 8.4 Listener 生命周期

外部 provider：

```text
create local record
  → provider StartListener
  → poll/sync status
  → running
  → stop → provider StopListener
  → stopped
```

原生 provider：

```text
create local record
  → write runner_control_outbox (listener_start)
  → runner binds port
  → ack + heartbeat
  → running
  → listener_stop → runner closes
  → stopped
```

约束：

- 原生 listener 端口不能与 panel Web 端口相同；默认只 bind 内网/回环。
- 端口范围、bind host、callback host 由 `SystemAdmin` 配置；普通 operator 不能改。
- 启动前检查端口占用、防火墙提示、授权窗口；失败写 `last_error` + audit。
- 多实例 panel 只能有一个“listener owner”；用 PG advisory lock 或 `listener_owner` 字段。

### 8.5 会话同步

```text
sync worker (per provider)
  → provider.ListSessions()
  → upsert sessions by (provider_id, external_id)
  → map asset by IP/hostname (assets.ip/domain)
  → if no asset: status=stale? or asset_id null + UI 要求绑定
  → emit session.updated
```

规则：

- 同步是幂等的；不要因为 provider 暂时不可达就删除本地会话。
- provider 不可达 → `c2_providers.status=degraded`，所有新动作 fail closed。
- 会话超过 TTL 没心跳 → `offline/stale`，但保留历史动作。
- 会话首次出现 → `audit_events` + SSE critical；普通心跳不写事件。

### 8.6 任务生命周期

```text
operator/AI requests task
  → risk classify
  → approval (if needed)
  → provider.SendTask
  → session_actions.status=sent/running
  → poll provider task
  → success/failed
  → artifact/evidence
```

- 未知 task type → 默认 L4/L5，不允许自动执行。
- `exec/shell` 即使 provider 标记为普通任务，也要按命令内容分级。
- 任务结果必须有 `provider_task_id`，防止串会话。
- 取消只对 queued/sent 有效；running 的取消要 provider 支持，不支持就标记 `cancel_requested`。

### 8.7 Payload

- payload 生成必须 `SystemAdmin` + 审批 + 记录 `sha256/size/os/arch/format`。
- 生成后状态 `ready`，下载/投递要记录 `distributed` 和操作人。
- 默认不自动投递；不把 payload 放进 AI 上下文。
- 过期/演练结束要 `expired/deleted`，并清理存储。

### 8.8 原生 HTTP beacon（P4，可选）

如果确实需要“CyberStrikeAI 式”内置能力，建议只做受限版本：

```text
POST /v1/checkin      X-Implant-Token + AES-GCM(body)
GET  /v1/tasks         session_id + token
POST /v1/result        AES-GCM(body)
POST /v1/upload        task_id + AES-GCM(body)
GET  /v1/file/{id}     token + identity
```

协议要求：

- AES-256-GCM，每 listener 独立密钥；每条消息随机 nonce。
- AAD 绑定 `listener_id|session_id|kind`，防跨会话重放。
- 任务/结果带单调序号 + 幂等 task_id。
- 鉴权失败返回 404 伪装页。
- TLS 1.3 可选；不支持 legacy 明文反弹 shell，除非显式 `allow_legacy_shell=true`（默认 false）。
- 只实现 `exec/file/sleep/exit`，不做注入/持久化/横向。
- listener 必须跑在 Runner，不跑在 panel。

### 8.9 Pivot / 内网代理

P1/P2 不把 C2 做成 pivot 网关。需要内网访问时：

- 优先使用 Suncrow 现有 `runners` 的 tunnel/egress。
- C2 provider 自带的 SOCKS/portfwd 只作为 provider 能力展示，不自动接入 Suncrow 的流量链路。
- P4 再考虑把 C2 session 的 SOCKS 暴露为 `sessions/{id}/proxy`，并复用 target gate/egress。

---

## 9. 安全模型

### 9.1 授权门禁

每次动作执行前：

```text
1. global sessions.enabled?
2. company_authorizations.Active(company_id)?
3. asset in task_scope / conversation scope?
4. session status active/idle and provider healthy?
5. risk approval satisfied?
6. target gate / pinned dialer / redirect check?
```

任何一步失败都 fail closed：

- 不执行、不排队、不重试。
- 写 `session_actions.status=denied` + reason。
- 写 audit event。

### 9.2 风险分级与审批矩阵

| 等级 | 示例 | 人工操作 | AI 操作 |
| --- | --- | --- | --- |
| L1 识别 | `whoami`、`pwd`、`hostname`、`uname -a`、`ver` | 允许，审计 | 允许，审计 |
| L2 枚举 | `ls`、`ps`、`netstat`、`ipconfig`、`tasklist` | 允许，审计 | 默认 ask（可按会话/前缀短期放行） |
| L3 读取 | 读配置/日志/源码、下载文件、截图 | 二次确认/审批 | ask |
| L4 变更 | 写文件、上传、改权限、运行脚本、改 sleep、起 listener | 审批 + 原因 | ask |
| L5 高危 | 持久化、凭据读取、横向、删除/加密、关防御 | 默认拒绝；`ApprovePolicy` + 明确授权 | 默认拒绝 |

实现建议：

- 复用 `intercept` 的 `allow/ask/deny` 规则，但增加 `risk_tier` 字段。
- 对 WebShell 命令使用保守解析：`argv` 解析失败/包含管道/重定向/变量替换时，提升至少一级。
- 对 C2 task type 做映射，但**最终以命令内容和目标为准**。
- L5 的“允许”必须是显式策略，不是“审批一次就永久允许”。

### 9.3 秘密

- WebShell `secret`、C2 `credential`、原生 listener key/token 全部 sealed。
- API 返回 `secret_set` 布尔值，不返回密文。
- 日志/错误/SSE/动作请求中做 secret redaction。
- 轮换 key 时走 `db.RotateSecretKey`；轮换 provider 凭据要写 audit。
- 备份加密；恢复后校验 AAD，不能把密文搬到别的列。

### 9.4 网络与 SSRF

WebShell：

- 只允许 `http`/`https`。
- host 必须解析到 task scope 内；使用 `PinnedDialer`/`RedirectCheck`。
- 默认 `tls_mode=verify`；`insecure` 需要 `SystemAdmin` + 指纹记录。
- 代理只允许平台配置的代理，不允许用户传任意 `proxy_url`。

C2 Provider：

- `endpoint` 只允许 `https`/`grpc+tls`（或本地 unix socket）。
- 使用 provider allowlist + TLS 校验/证书 pin；不允许重定向到任意地址。
- provider 凭据不落日志；连接失败只记录 host/port/错误类别。

Listener：

- 默认 bind `127.0.0.1` 或内网地址；公网 bind 需要 `SystemAdmin` + 明确确认。
- 端口与 panel Web 端口分离；防火墙/安全组单独配置。
- 停止 listener 时确保端口释放；失败要告警。

### 9.5 审计与证据

每个动作至少写：

- `session_actions`：业务证据。
- `audit_events`：生命周期/权限/配置变更。
- `session_artifacts`：文件/大输出。
- `finding_session_actions`：报告引用。

审计字段：

- actor_type/actor_id
- company_id/task_id/asset_id/session_id/action_id
- action/risk_tier/approval_id
- before/after（配置变更）
- request_id/remote_addr

### 9.6 生命周期、清理与急停

- **全局开关**：`sessions.enabled`；关闭后所有动作返回 409/403，可选自动停 listener。
- **公司急停**：停止该公司所有 listener、关闭会话、撤销 provider 凭据。
- **任务归档**：绑定到该任务的会话标记 `orphaned`，UI 提示；不自动杀，避免误伤其他任务。
- **授权过期**：动作立即拒绝；宽限期后自动关闭会话（可配置）。
- **演练结束**：向导式清理——停 listener → 关闭会话 → 删除 payload → 清理 artifact → 保留审计摘要。
- **保留策略**：动作元数据默认 180 天；输出/artifact 默认 30 天；可按公司/任务配置。

### 9.7 RBAC 与资源归属

当前 Suncrow 只有 `admin/operator`。P1 建议：

- `operator` 可以查看/操作本公司授权范围内的会话。
- `admin` 才能配置 provider/listener/payload、修改 TLS insecure、批准 L5。
- 资源归属按 `company_id`；后续公司级 RBAC 再细化到用户/团队。

如果要做更细的 RBAC，新增：

```text
SessionRead   = 查看会话/动作
SessionWrite  = 执行/文件操作
C2Admin       = provider/listener/payload
```

不要用 `Operate` 一把梭，否则“能跑扫描”就等于“能操作 C2”。

### 9.8 威胁模型

| 威胁 | 攻击路径 | 控制 |
| --- | --- | --- |
| 操作员账号被盗 | 直接操作 C2/WebShell | 短会话、L5 二次认证、IP 限制、审计告警 |
| Prompt injection | 目标输出诱导 AI 执行高危命令 | untrusted boundary、只读默认、L3+ 审批、工具最小化 |
| 恶意 C2 provider | 返回伪造会话/任务，诱导操作 | provider allowlist、TLS pin、独立凭据、动作仍走本地审批 |
| WebShell 密码泄露 | DB/日志/备份/错误信息 | sealed secret、脱敏、日志审计 |
| SSRF | 恶意 URL/重定向 | scheme/host 校验、target gate、pinned dialer、禁止任意重定向 |
| 跨会话任务注入 | 用 A 会话的 task_id 打 B 会话 | provider/session 归属校验、AAD、幂等键 |
| 孤儿 listener | 演练结束未关闭，长期暴露 | 生命周期、急停、清理向导、端口监控 |
| 数据外带 | AI 批量下载/输出敏感文件 | 输出限额、下载审批、DLP/保留策略 |

---

## 10. UI / UX

### 10.1 信息架构

新增侧边栏分组 **Sessions / 会话**（放在 Scan 与 Runtime 之间）：

```text
Sessions
  ├── All Sessions        /sessions
  ├── WebShell            /sessions/webshell
  ├── C2                  /sessions/c2
  └── C2 Providers        /sessions/c2/providers   (SystemAdmin)
```

同时嵌入：

- 任务详情：`Sessions` Tab，显示该任务关联的 WebShell/C2 会话。
- 资产详情：`Access` Tab，显示该资产上的会话。
- 公司详情：`Sessions` Tab，显示授权窗口内的会话。
- Dashboard：活跃会话、待审批、异常 listener 卡片。

### 10.2 页面

**All Sessions**

- 过滤：kind、status、company、task、asset、risk、owner。
- 列：目标、类型、公司、资产、任务、状态、最后活动、待审批数。
- 顶部警告：无 active 授权 / provider degraded / 有 L5 待审批。

**Session Detail**

- Header：session id、目标、公司、资产、任务、授权、状态、owner。
- Tabs：
  - Console：命令输入/输出、历史、中断。
  - Files：列表、读、写、上传、下载、删除。
  - Tasks：C2 任务/审批/结果。
  - Evidence：动作/产物、关联 finding、导出。
  - Audit：生命周期、审批人、actor。
  - Settings：sleep/jitter、note、close/kill。

**WebShell**

- 左连接列表 + 右 Tab（Console/Files/History/Evidence/AI/Settings）。
- 状态徽标：online/offline/probing/unverified/revoked。
- 连接表单：URL、类型、方法、参数名、密码（只写）、编码、OS、TLS、资产。
- 删除/吊销：二次确认 + 影响提示。

**C2**

- Provider 卡片：health、endpoint、last error、sync cursor。
- Listener 表：provider、protocol、bind/callback、status、company。
- Session 表：host/user/os/ip、listener、status、last seen、sleep。
- Task 抽屉：状态、审批、输出、artifact。
- Payload 表：os/arch/format/hash/status/download。

### 10.3 关键流程

**从任务打开 WebShell**

```text
Task detail → Sessions → New WebShell session
  → 选择/创建连接（公司+资产自动带入）
  → Probe
  → 绑定 task scope
  → Console 执行 whoami
  → 动作写入 timeline
  → 一键 “Add to finding evidence”
```

**AI 请求高危命令**

```text
Agent calls session_exec
  → service 判定 L4
  → UI 弹出审批卡：目标/命令/原因/影响
  → 操作员批准/拒绝
  → 批准后执行；拒绝写 denied
```

**C2 会话上线**

```text
Provider sync → new session
  → 自动匹配 asset（IP/hostname）
  → 匹配不到则标记 “needs asset binding”
  → 操作员绑定任务/资产
  → 才能执行动作
```

### 10.4 状态与空态

- 无授权：显示公司授权链接 + “只读历史”提示。
- Provider degraded：显示最后错误 + “重试同步”；禁用新动作。
- Session stale：显示最后心跳 + “重新绑定/关闭”。
- 待审批：全局 badge + 会话内高亮。
- 输出截断：显示 `truncated` + artifact 下载。

### 10.5 设计语言

- 复用 Suncrow 现有暗色/金色品牌与组件，不引入新的 UI 框架。
- 风险等级用固定色：L1 中性、L2 蓝、L3 琥珀、L4 橙、L5 红。
- 所有危险动作按钮必须有文字标签，不只图标。
- 所有会话页面必须显示目标/授权上下文，不能只显示 session id。

---

## 11. 实施路线

> 估算按 1 名后端 + 1 名前端 + 0.5 名测试/安全评审，实际以团队为准。

| 阶段 | 范围 | 退出标准 | 估算 |
| --- | --- | --- | --- |
| P0 | 迁移、领域模型、Provider 接口、权限/开关、设计评审 | 迁移可在空库/旧库执行；接口单测；威胁模型评审通过 | 1 周 |
| P1 | WebShell 连接 CRUD、探活、命令、文件 list/read/write、审计 | PHP/ASPX 测试容器可执行；GBK 解码正确；secret 不出 API | 2–3 周 |
| P2 | Agent 工具、风险分级、intercept 审批、证据/finding 关联、SSE、任务/资产 UI | AI 只能按 session_id 操作；L3+ 有审批；动作可进报告 | 2–3 周 |
| P3 | C2 Provider 框架、Sliver 适配器、listener/session/task 镜像、C2 UI | Sliver 实验室可列会话/执行 whoami/下载文件/取消任务 | 4–6 周 |
| P4 | Mythic 适配器、原生 HTTP beacon（可选）、Runner listener、payload | 第二个 provider 可切换；原生 listener 不占 panel 端口 | 4–6 周 |
| P5 | 清理闭环、保留策略、HA、性能、文档 | 急停/清理向导可用；孤儿会话可发现；压测达标 | 2–3 周 |

### 11.1 P1 最小闭环

只做“能安全地用”：

- 连接表 + secret 加密
- 探活 + OS/编码
- exec + file list/read/write
- 目标门禁 + 资源 ACL
- 动作账本 + audit
- 基础 UI

不做 AI 工具、不做 C2、不做 payload。

### 11.2 P2 安全闭环

- 风险分级 + 审批
- Agent 工具
- 证据/finding 关联
- SSE
- 任务/资产详情联动

### 11.3 P3 C2 闭环

- Provider 框架
- Sliver
- 会话/任务同步
- listener 只读/生命周期
- C2 UI + 审批

### 11.4 P4 扩展

- Mythic
- 原生 beacon（若仍有需求）
- Runner listener
- payload
- pivot

### 11.5 P5 运营化

- 急停/清理
- 保留/归档
- HA/owner
- 指标/告警

---

## 12. 测试与验收

### 12.1 单元测试

- WebShell 命令构造：Linux/Windows、路径引号、base64、chunk。
- OS/encoding 探测：UTF-8/GBK/GB18030、Windows/POSIX。
- 风险分级：`whoami` L1、`cat /etc/passwd` L3、`rm -rf` L5、未知命令 L4。
- Secret 脱敏：API/日志/动作 request 不含密码。
- 授权门禁：无授权、过期、越 scope、provider degraded。
- Provider 归一化：Sliver/Mythic 状态映射、幂等 upsert。

### 12.2 集成测试（PG）

- 迁移幂等；旧库升级；索引/约束。
- `company_authorizations` 窗口边界。
- `session_actions` 幂等键；并发执行同一 action。
- 审批超时自动拒绝。
- 任务归档 → 会话 orphaned；公司急停 → listener stopped。

### 12.3 端到端测试

- 本地 PHP WebShell 容器：exec/list/read/write/delete/upload/download。
- ASPX/GBK 测试页：编码和 OS 探测。
- Sliver 实验室：listener、session、whoami、download、cancel。
- 权限测试：operator 不能改 provider；AI 不能传 URL/密码；L5 默认拒绝。

### 12.4 安全测试

- SSRF：`http://127.0.0.1`、`file://`、重定向到内网、DNS rebinding。
- 路径穿越：`../../etc/passwd`、Windows ADS、符号链接。
- 跨会话：A 的 task_id 打 B、伪造 session_id、重放结果。
- 秘密泄露：API 响应、SSE、日志、错误、artifact 元数据。
- 并发：同一连接两条命令交错；同一 action 重复提交。

### 12.5 验收清单

- [ ] 没有 active 授权时，任何动作都返回 deny。
- [ ] AI 工具只接受 session_id，不接受 URL/密码/token。
- [ ] L3+ 动作都有 `intercept_pending` 记录；L5 默认拒绝。
- [ ] 每个动作都有 `session_actions` 行和 audit 行。
- [ ] WebShell secret 不出现在任何 API/日志/动作请求中。
- [ ] WebShell 请求经过 target gate，重定向/DNS rebinding 被拦截。
- [ ] C2 provider 凭据 sealed；断连时 fail closed。
- [ ] 任务归档后孤儿会话可被发现。
- [ ] 急停能停止 listener 并关闭会话。
- [ ] 报告能引用“命令 + 输出 + 哈希 + 审批人”。

---

## 13. 风险与开放问题

| 问题 | 现状/风险 | 建议 |
| --- | --- | --- |
| 原生 C2 是否要做 | 自研成本高、责任大；但演示/离线环境可能需要 | 先适配器；确有需求再做受限 HTTP beacon |
| WebShell 连接归属 | 公司级还是任务级？ | 公司 + 资产；动作时绑定 task/conversation |
| 加密型 WebShell | Behinder/Godzilla 协议差异大 | P2 做 codec 枚举，不做任意脚本 |
| Listener 放哪 | Panel 多实例会抢端口 | 原生放 Runner；外部 provider 不关心 |
| L5 是否双人审批 | 单管理员可能误操作 | P4 引入双人/双因素，至少 typed confirmation |
| 数据保留 | 输出可能含敏感数据 | 默认 30 天 artifact / 180 天元数据，按公司配置 |
| Provider 许可证 | Sliver GPLv3 等 | 独立进程/gRPC 集成，分发前法务复核 |
| Cobalt Strike | 无稳定公开 API | 不 P1；通过外部 bridge/MCP，保持隔离 |
| 多操作员并发 | 同一会话可能互相打断 | 会话级 lease/lock + UI 提示 |
| 任务删除 | 会话可能变孤儿 | 删除/归档时检测并提示，不静默留活口 |

---

## 14. 代码落点

| 文件/目录 | 内容 |
| --- | --- |
| `db/migrations/0058_session_plane.sql` | 表、索引、约束 |
| `db/sessions.go` | 会话 CRUD、状态机、同步 upsert |
| `db/webshell_connections.go` | 连接 CRUD、secret 读写 |
| `db/c2_providers.go` | Provider/listener/payload 存储 |
| `db/session_actions.go` | 动作账本、幂等、查询 |
| `postex/service.go` | 编排、授权、审批、执行 |
| `postex/risk.go` | L1–L5 分类 |
| `postex/webshell.go` | WebShell transport |
| `postex/provider.go` | Provider 接口/注册表 |
| `postex/sliver.go` | Sliver 适配器 |
| `postex/mythic.go` | Mythic 适配器 |
| `server/sessions_api.go` | `/api/sessions` |
| `server/webshell_api.go` | `/api/webshell` |
| `server/c2_api.go` | `/api/c2` |
| `agent/session_tools.go` | Agent 工具 |
| `agent/toolcatalog.go` | 种子/默认绑定 |
| `web/src/app/(main)/sessions/...` | 会话 UI |
| `web/src/app/(main)/sessions/webshell/...` | WebShell UI |
| `web/src/app/(main)/sessions/c2/...` | C2 UI |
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
- 审批：`intercept/`、`db/intercept*.go`
- 目标门禁：`intercept/target_gate.go`、`intercept/target_dial.go`
- 证据：`evidence/store.go`、`db/finding_traffic.go`
- 工具：`agent/tools.go`、`agent/tools_insert.go`、`agent/toolcatalog.go`
- HTTP 工具安全写法：`server/customtool.go`

### 15.3 WebShell 请求模板示例

```json
{
  "method": "POST",
  "content_type": "application/x-www-form-urlencoded",
  "params": {
    "pass": "{{secret}}",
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

### 15.4 原生 beacon 协议草图

```text
Check-in
  POST /v1/checkin
  X-Implant-Token: <token>
  body: AES-GCM({
    uuid, hostname, username, os, arch, pid, process_name,
    is_admin, internal_ip, sleep_seconds, jitter_percent
  })

Response
  AES-GCM({session_id, next_sleep, next_jitter, has_tasks, server_time})

Task poll
  GET /v1/tasks?session_id=<id>
  AES-GCM({tasks:[{task_id, task_type, payload}]})

Result
  POST /v1/result
  AES-GCM({task_id, success, output_b64, error_b64, started_at, ended_at})
```

AAD 建议：`listener_id|session_id|kind`；任务 ID 单调/幂等；鉴权失败 404。

