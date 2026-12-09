# Suncrow 后渗透访问面（Access Plane）设计

> 设计原则：只保留让操作员安全使用已有访问通道所必需的能力。

---

## 0. 目标与范围

Suncrow 不做“内置 C2 产品”，做后渗透的**访问面（Access Plane）**：

- WebShell 原生接入，P1 只支持 panel-direct 的表单一句话。
- C2 只接 Sliver，而且只接**已有会话**；不建 listener、不生成/分发 payload。
- 所有对目标产生影响的动作进 `postex_actions` 账本，统一队列、审批、证据和 AI 工具。
- 探测、关闭、吊销、provider 同步属于**控制面操作**，写状态表和 `audit_events`，不伪造动作账本。
- 动作必须绑定任务；没有任务 scope 的“聊天里直接打一台机器”不做。

数据流：`Task → Access Session → Action(queued/awaiting_approval) → Dispatcher → Ledger/Artifact`。

C2 只接 Sliver：Sliver 有 interactive 和 beacon 两种执行模型，beacon 是主路径，interactive 只作补充。
beacon 是异步、受 sleep/jitter 影响的常用模型；interactive 是长连接、即时流式的补充模型。
gRPC/mTLS 可以独立进程集成。当前只实现 Sliver 适配器，不抽通用 Provider 框架。

### 0.1 不做

- 其他 C2 provider（如 Mythic）、原生 HTTP beacon。
- listener 创建/停止、payload 生成/分发。
- target-side pivot/SOCKS/portfwd 网关（操作员部署的内网代理不算）。
- 自动持久化、凭据抓取、横向移动自动化。
- 没有任务上下文的聊天内直接执行。

---

## 1. Suncrow 现状与约束

### 1.1 可复用的底座

| 能力 | 现有实现 | 用途 |
| --- | --- | --- |
| 公司与授权 | `companies`、`company_scope`、`company_authorizations` | 会话归属、授权窗口、scope 校验 |
| 资产图谱 | `assets`、`task_scope`、`task_asset_links` | 会话绑定资产、动作范围校验 |
| 任务 | `tasks`、`explorations`、`activity` | 动作必须挂任务；动作写活动 |
| 审批 | `intercept`、`intercept_rules`、`intercept_pending` | 动作审批、超时拒绝 |
| 目标门禁 | `intercept.PinnedDialerDirect`、`RedirectCheck`、`GateRenderedURL` | WebShell HTTP 目标校验 |
| 秘密 | `db/secrets.go` AES-256-GCM | WebShell 密码/cookie、Sliver mTLS 凭据 |
| 审计 | `audit_events` | 生命周期、权限、配置、下载、审批 |
| 权限 | `server/perm`：`View/Operate/ApproveTask/ApprovePolicy/SystemAdmin` | 路由与动作授权 |
| Agent 工具 | `agent.ToolSet`、`BuiltinToolSeeds`、`ToolResolve` | 注册 Access 工具并按 Agent 绑定 |

### 1.2 两套远程执行语义

- **Runner / Remote Agent**：平台自己的执行节点，用于扫描、代理、远程 worker。
- **Access Session**：目标环境里的 WebShell/C2 会话，是“被测试目标上的访问通道”。

worker 执行节点不在 Access 的执行路径内；Access 不复用 worker 的工作区和执行信任模型。
tunnel 出口是网络层，不属于执行路径：WebShell 可选 `task_egress`（见 7.7），按
remote-agent 的 panel-local reservation/scope 规则单独校验；C2 和 target-side pivot
不接这条链路。代理节点按公司授权绑定；Access Session 还要额外按任务、资产和动作审批约束。

### 1.3 命名冲突

现有 `main_sessions`、`user_sessions`、`side_question_sessions` 和任务详情的
`Sessions` tab 已占用 session 命名。本设计统一：

- 表：`postex_sessions`、`postex_actions`、`postex_artifacts`。
- UI：**Access**。
- API：`/api/access/*`。
- Agent 工具：`access_*`。
- 任务详情：`Access` tab，不新增第二个 `Sessions` tab。

### 1.4 conversation 没有 scope

`conversations` 只有 `id/agent_key/title/llm_profile_id`，没有 `company_id`，也没有
`task_scope`。如果允许“只带 conversation_id 的动作”，目标门禁只能校验公司授权，
无法校验任务 scope，也无法证明这台机器属于当前任务。

本设计的决定：**所有 `postex_actions` 必须有 `task_id`。** conversation 只作为展示
上下文；AI 在聊天里要用 Access，必须先把动作挂到一个任务上，或由服务端从 agent run
上下文解析出任务。没有任务上下文就拒绝，不做“无 scope 的快捷通道”。

---

## 2. 关键决策

### D1：做访问面，不做单体 C2

统一的是会话、动作、审批、证据、UI、AI 工具；不统一传输协议和执行模型。
WebShell 是 HTTP 请求-响应；Sliver 有 interactive 和 beacon 两种模型，beacon 是默认路径。

### D2：Sliver only，先写适配器

P4 只接 Sliver。`postex/c2.go` 定义当前需要的窄接口，`postex/sliver.go` 直接实现。
当前不抽通用 Provider 框架。

P4 先打通 beacon：`GetBeacons` → `EnqueueTask` → `PollTask` → `GetBeaconTaskContent`。
interactive 作为补充路径，直接 `ExecInteractive`，不作为默认执行模型。

### D3：控制面与动作账本分开

`postex_actions` 只记录**对目标产生影响的工作负载**：

- `exec`：执行命令。
- `file_list/read/write/delete/mkdir/rename`：文件操作。
- `upload/download`：传输。
- `task`：Sliver 原生任务（`provider_task_type` 区分）。

以下操作不进动作账本：

- `probe`：探活。
- `attach/detach`：会话归属。
- `close/kill/force-close`：关闭会话（进程 `terminate` 属于 `task` 动作）。
- `sleep/reconfigure`：修改 beacon 参数。
- `task_cancel`：取消 provider 任务。
- `listener/payload`：本设计不提供。

它们写 `audit_events` + 对应状态表。这样账本回答的是“我们对目标做了什么”，
而不是“我们点了哪些按钮”。

### D4：动作必须挂任务

`task_id` 是动作的强制上下文。服务端在插入前校验：

- task 存在、未删除；
- `task.company_id = session.company_id`（task 没有公司时拒绝）；
- `(task_id, asset_id)` 在 `task_asset_links` 中。

这条规则把“目标门禁”从模糊的 scope 匹配变成可验证的资产成员关系。新资产先加入
任务范围，再执行动作；不做“先打再补 scope”。

### D5：C2 provider 必须绑定公司

`c2_providers.company_id NOT NULL`，会话公司从 provider 继承；listener 不作为独立实体。
跨公司共享 provider 需要独立的凭据隔离和审计模型，当前不支持。

### D6：所有动作统一入队，执行模型分开

- 动作先写 `postex_actions`，状态 `queued` 或 `awaiting_approval`。
- dispatcher 用 `FOR UPDATE SKIP LOCKED` + lease 领取。
- WebShell 是同步 HTTP，但仍在 dispatcher 里执行。
- Sliver 默认走 beacon：`EnqueueTask` 后释放 worker，按 `next_poll_at` 轮询；interactive 只作补充。
- 崩溃/响应丢失 → `unknown`，不自动重试非幂等动作。

### D7：授权在 dispatch 前重新计算

不能只在创建连接/接入会话时校验一次。每次 dispatch 都要重新检查开关、授权窗口、
资产管理关系、session 状态、provider 健康和审批。决策必须在真正发包/下发任务前再做一次。

### D8：账本 append-only，快照与规范化并存

`postex_actions` 不级联删除、不原地改历史。动作存公司/资产/任务/授权快照。
但资产合并会改写 `asset_id` 外键指向 canonical 资产；因此额外存
`asset_label_snapshot`。快照保留“当时看到的名字”，外键保留“现在指向哪一行”。

### D9：direct 做 dial-time pin；task_egress/C2 只做归属与 scope 校验

- WebShell direct：`postex_session → asset/connection URL → Target`，然后
  `GateRenderedURL` + `PinnedDialerDirect("postex_webshell")`。
- WebShell task_egress：由 tunnel 按冻结 scope 解析并出站，Suncrow 不宣称 IP pin。
- C2：Suncrow 不 dial，命令由 Sliver 发。只能做公司/资产/任务/授权归属校验，
  不能宣称 dial-time pin。UI 必须写明这一点。

### D10：AI 只认 session/action id

Agent 工具只接受 `postex_session_id`、`action_id` 和业务参数。不接受 URL、密码、
token、provider endpoint、原始 HTTP 模板。连接管理和 provider 管理不注册给任何 Agent。

### D11：默认关闭，显式启用

- 全局 `access.enabled=false`。
- C2 额外 `c2.enabled=false`。
- WebShell 经内网代理额外 `access.task_egress.enabled=false`。
- 没有 active `company_authorizations` 时，只允许查看历史，不允许新动作。
- 急停用 `access.policy_epoch`，不靠逐条改状态。

---

## 3. 总体架构

```mermaid
flowchart LR
    U["Web Console / API / Agent"] --> API["Suncrow API"]
    API --> SVC["postex.Service"]
    SVC --> GATE["Policy Gate<br/>开关 + 公司授权 + task_asset_links + 归属"]
    SVC --> RISK["Risk Classifier<br/>L1-L5"]
    RISK --> APPR["Intercept<br/>pending + expires_at"]
    SVC --> LEDGER["postex_actions<br/>append-only"]
    LEDGER --> DISP["Dispatcher<br/>SKIP LOCKED + lease"]
    DISP --> WS["WebShell Transport<br/>HTTP + target gate"]
    DISP --> EGRESS["Task Egress Broker<br/>panel-local reservation"]
    DISP --> SLIVER["Sliver Adapter<br/>gRPC"]
    WS -->|direct| TARGET["Target HTTP(S)"]
    WS -->|task_egress| EGRESS
    EGRESS --> TUNNEL["Tunnel Runner"]
    TUNNEL --> TARGET
    SLIVER --> EXT["Sliver Server"]
    DISP --> ART["postex_artifacts<br/>hash + storage"]
    DISP --> ACT["activity"]
    DISP --> AUDIT["audit_events"]
    DISP --> SSE["SSE / LISTEN-NOTIFY"]
    SVC --> PG["PostgreSQL"]
```

核心原则：

- **PG 是授权、审批、账本的事实源**；Sliver 是它自己运行时状态的事实源。
- **UI 不直接发包**：所有动作走 `postex.Service`。
- **dispatcher 是唯一执行入口**：API/Agent 只入队。
- **执行与证据分离**：执行可以失败/未知，账本必须留下。

---

## 4. 数据模型

### 4.1 实体关系

```mermaid
erDiagram
    companies ||--o{ c2_providers : owns
    companies ||--o{ webshell_connections : owns
    companies ||--o{ postex_sessions : owns
    companies ||--o{ postex_actions : snapshots
    assets ||--o{ postex_sessions : targets
    assets ||--o{ postex_actions : snapshots
    webshell_connections ||--o{ postex_sessions : provides
    c2_providers ||--o{ postex_sessions : hosts
    postex_sessions ||--o{ postex_actions : records
    postex_sessions ||--o{ postex_artifacts : produces
    postex_actions ||--o{ postex_artifacts : attaches
    postex_actions ||--o| intercept_pending : approved_by
    findings ||--o{ finding_postex_actions : cites
    postex_actions ||--o{ finding_postex_actions : supports
```

### 4.2 表设计

目标迁移：`db/migrations/0058_postex_plane.sql`。实际提交可以拆小步；本节给出表、
约束与索引的完整目标形态。

#### 4.2.1 Sliver Provider

```sql
CREATE TABLE c2_providers (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'sliver'
                      CHECK (kind IN ('sliver')),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    endpoint        TEXT NOT NULL,
    -- Sealed JSON: operator mTLS cert/key/CA PEM. Never returned by list/get.
    credential      JSONB NOT NULL DEFAULT '{}'::jsonb,
    tls_mode        TEXT NOT NULL DEFAULT 'verify'
                      CHECK (tls_mode IN ('verify','pinned')),
    tls_fingerprint TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','healthy','degraded','disabled')),
    last_error      TEXT NOT NULL DEFAULT '',
    version         TEXT NOT NULL DEFAULT '',
    last_checked_at TIMESTAMPTZ,
    last_synced_at  TIMESTAMPTZ,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);

CREATE UNIQUE INDEX c2_providers_company_name_uq
    ON c2_providers (company_id, lower(name));
```

`endpoint` 是平台基础设施，不是目标资产。它需要独立的 allowlist/SSRF 防护，
不能复用公司 target gate，也不能允许普通 operator 填写。

#### 4.2.2 WebShell 连接

```sql
CREATE TABLE webshell_connections (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id        BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    transport       TEXT NOT NULL DEFAULT 'direct'
                      CHECK (transport IN ('direct','task_egress')),
    name            TEXT NOT NULL,
    url             TEXT NOT NULL,
    shell_type      TEXT NOT NULL DEFAULT 'php'
                      CHECK (shell_type IN ('php','asp','aspx','jsp','custom')),
    auth_param      TEXT NOT NULL DEFAULT 'pass',
    cmd_param       TEXT NOT NULL DEFAULT 'cmd',
    -- Sealed JSON: password, cookies, extra headers. Never returned by list/get.
    secret          JSONB NOT NULL DEFAULT '{}'::jsonb,
    encoding        TEXT NOT NULL DEFAULT 'auto'
                      CHECK (encoding IN ('auto','utf-8','gbk','gb18030')),
    target_os       TEXT NOT NULL DEFAULT 'auto'
                      CHECK (target_os IN ('auto','linux','windows')),
    cwd             TEXT NOT NULL DEFAULT '',
    tls_mode        TEXT NOT NULL DEFAULT 'verify'
                      CHECK (tls_mode IN ('verify','pinned','insecure')),
    tls_fingerprint TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'unverified'
                      CHECK (status IN ('unverified','online','offline','revoked')),
    last_error      TEXT NOT NULL DEFAULT '',
    last_probe_at   TIMESTAMPTZ,
    last_used_at    TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    revoked_by      TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (url ~* '^https?://'),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);

CREATE UNIQUE INDEX webshell_connections_company_name_uq
    ON webshell_connections (company_id, lower(name));
```

约束：

- `tls_mode='insecure'` 只能由 `SystemAdmin` 设置，UI 持续显示 MITM 警告。
- P1 固定 `transport='direct'`；`task_egress` 只有 `access.task_egress.enabled=true`
  且连接显式设置时才可用。只能走平台受控 egress，不接受任意 `proxy_url`。
- `transport='task_egress'` 时，probe 和 action 都必须带 `task_id`，用于查找该任务的
  active panel-local egress reservation；没有 reservation 直接拒绝，不静默回退 direct。
- `task_egress` 只复用任务 execution preflight 产生的 reservation，不新建第二套
  reservation 表；没有 preflight 就没有 task_egress。远程 worker 的 reservation
  （`worker_runner_id IS NOT NULL`）不可用。
- `task_egress` 的 probe 也要求 `(task_id, asset_id)` 已在 `task_asset_links` 中；
  它消耗任务级 egress 配额，不能拿来探测任务范围外的资产。direct probe 不受此限。
- `transport`、`url`、`tls_mode`、`tls_fingerprint`、`asset_id` 变更必须关闭 active
  WebShell session，并把该连接下 `awaiting_approval/queued/dispatching` 动作置
  `denied` 后重新 probe。在同一个 session 内不混用 direct/task_egress；历史动作保留
  自己的 `network_path` 快照。
- 同一目标需要 direct 和 task_egress 两种路径时建两个连接；不要按 action 临时切换。
- `url` 不允许 userinfo；query 中出现 `pass/pwd/password/token/key/secret` 等键时拒绝保存。
- `asset_id` 允许先为空，但动作为空时拒绝；不能“先执行再找资产”。
- `secret` 注册为 `secretColumn{"webshell_connections","secret",true,""}`。

#### 4.2.3 访问会话

```sql
CREATE TABLE postex_sessions (
    id                      BIGSERIAL PRIMARY KEY,
    kind                    TEXT NOT NULL CHECK (kind IN ('webshell','c2')),
    session_kind            TEXT NOT NULL
                              CHECK (session_kind IN ('http','interactive','beacon')),
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    attribution_status      TEXT NOT NULL DEFAULT 'unattributed'
                              CHECK (attribution_status IN ('unattributed','confirmed','rejected')),
    attributed_by           TEXT NOT NULL DEFAULT '',
    attributed_at           TIMESTAMPTZ,
    webshell_connection_id  BIGINT REFERENCES webshell_connections(id) ON DELETE RESTRICT,
    c2_provider_id          BIGINT REFERENCES c2_providers(id) ON DELETE RESTRICT,
    external_id             TEXT NOT NULL DEFAULT '',
    listener_name           TEXT NOT NULL DEFAULT '',
    -- Display context only; authorization scope lives on each action.
    origin_task_id          BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    status                  TEXT NOT NULL DEFAULT 'active'
                              CHECK (status IN (
                                'active','idle','offline','closing','closed','killed','stale'
                              )),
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
    -- Non-secret runtime state: cwd, probe result, last cursor. No secrets.
    state                   JSONB NOT NULL DEFAULT '{}'::jsonb,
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
            AND c2_provider_id IS NULL)
        OR
        (kind = 'c2' AND session_kind IN ('interactive','beacon')
            AND c2_provider_id IS NOT NULL
            AND webshell_connection_id IS NULL)
    ),
    CHECK (attribution_status <> 'confirmed' OR asset_id IS NOT NULL)
);

CREATE UNIQUE INDEX postex_sessions_c2_external_uq
    ON postex_sessions (c2_provider_id, external_id)
    WHERE kind = 'c2' AND external_id <> '';

-- One active WebShell session per connection; closed history may remain.
CREATE UNIQUE INDEX postex_sessions_webshell_active_uq
    ON postex_sessions (webshell_connection_id)
    WHERE kind = 'webshell' AND status NOT IN ('closed','killed');

CREATE INDEX postex_sessions_company_status
    ON postex_sessions (company_id, status, last_seen_at DESC);
CREATE INDEX postex_sessions_asset
    ON postex_sessions (asset_id, last_seen_at DESC)
    WHERE asset_id IS NOT NULL;
CREATE INDEX postex_sessions_origin_task
    ON postex_sessions (origin_task_id, last_seen_at DESC)
    WHERE origin_task_id IS NOT NULL;
```

说明：

- `company_id NOT NULL`：WebShell 来自 connection，C2 来自 company-scoped provider。
  不再有“公司未知”的会话。
- `attribution_status='confirmed'` 只表示**资产已确认**且与公司一致；公司不再靠猜。
- C2 同步导入的会话默认 `unattributed`；操作员确认资产后才能动作。
- `state` 不放 secret；provider 返回的敏感字段先 redact 再落库。
- WebShell 的 session 在第一次 probe/action 时创建；同一 connection 同时只保留一个
  active session，关闭后可以新建历史会话。

#### 4.2.4 动作账本

```sql
CREATE TABLE postex_actions (
    id                      BIGSERIAL PRIMARY KEY,
    session_id              BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT NOT NULL REFERENCES assets(id) ON DELETE RESTRICT,
    authorization_id        BIGINT NOT NULL REFERENCES company_authorizations(id) ON DELETE RESTRICT,
    authorization_ref_snapshot   TEXT NOT NULL DEFAULT '',
    authorization_ends_at_snapshot TIMESTAMPTZ,
    company_name_snapshot   TEXT NOT NULL DEFAULT '',
    asset_label_snapshot    TEXT NOT NULL DEFAULT '',
    task_id                 BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    conversation_id         BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    task_name_snapshot      TEXT NOT NULL DEFAULT '',
    conversation_title_snapshot TEXT NOT NULL DEFAULT '',
    target_host             TEXT NOT NULL DEFAULT '',
    target_port             INT,
    network_path            TEXT NOT NULL DEFAULT 'direct'
                              CHECK (network_path IN ('direct','task_egress','provider')),
    egress_reservation_id   UUID,
    egress_runner_id        UUID,
    egress_scope_revision   BIGINT,
    egress_expires_at       TIMESTAMPTZ,
    action                  TEXT NOT NULL
                              CHECK (action IN (
                                'exec','file_list','file_read','file_write','file_delete',
                                'file_mkdir','file_rename','upload','download','task'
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
    status                  TEXT NOT NULL DEFAULT 'queued'
                              CHECK (status IN (
                                'awaiting_approval','queued','dispatching','running',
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
    dispatch_lease_expires_at TIMESTAMPTZ,
    next_poll_at            TIMESTAMPTZ,
    started_at              TIMESTAMPTZ,
    finished_at             TIMESTAMPTZ,
    unknown_at              TIMESTAMPTZ,
    resolved_at             TIMESTAMPTZ,
    resolved_by             TEXT NOT NULL DEFAULT '',
    resolution_note         TEXT NOT NULL DEFAULT '',
    duration_ms             BIGINT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (action <> 'task' OR provider_task_type <> ''),
    CHECK (
        network_path <> 'task_egress'
        OR (task_id IS NOT NULL
            AND egress_reservation_id IS NOT NULL
            AND egress_runner_id IS NOT NULL
            AND egress_scope_revision IS NOT NULL
            AND egress_expires_at IS NOT NULL)
    ),
    CHECK (
        network_path = 'task_egress'
        OR (egress_reservation_id IS NULL
            AND egress_runner_id IS NULL
            AND egress_scope_revision IS NULL
            AND egress_expires_at IS NULL)
    )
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
CREATE INDEX postex_actions_egress_reservation
    ON postex_actions (egress_reservation_id)
    WHERE egress_reservation_id IS NOT NULL;
CREATE INDEX postex_actions_dispatch
    ON postex_actions (status, next_poll_at, id)
    WHERE status IN ('queued','dispatching','running');
```

规则：

- `task_id` 在服务端插入前必须非空；DB 外键用 `SET NULL` 只是为了任务删除后保留历史。
- `network_path` 由服务端推导，不接受请求体传入：WebShell direct → `direct`，
  WebShell 经内网代理 → `task_egress`，Sliver → `provider`。
- `task_egress` 动作写入时必须带 `egress_reservation_id`/`egress_runner_id`/
  `egress_scope_revision`/`egress_expires_at` 快照；不建 FK，避免 reservation 或 runner
  删除把动作历史带走。`egress_reservation_id` 指向
  `runner_egress_reservations.reservation_id`；`egress_runner_id` 是 `runners.id`
  （tunnel）的 UUID 快照。
- `task_egress` 的 `egress_scope_revision` 必须等于插入时 `tasks.scope_revision`；
  dispatch 时两者仍需相等。scope 更新会递增 revision，旧动作因此 `denied`，不能用
  新 scope 继续执行，必须重新发起动作和审批。
- `request_sha256` 必须包含 `network_path` 和 `egress_reservation_id`，否则同一幂等键
  可能把 direct 与 task_egress 的动作混在一起。
- `task_egress` 的 reservation 在 insert 时校验一次，dispatch 前再校验一次；插入后
  reservation 过期/撤销/重建，或 connection 的 `transport` 已变化，动作在真正发包前
  置 `denied`，不能改用 direct 重试。reservation 重建后旧动作不复用新 reservation。
- `task_egress` 与任务容器共用 reservation 的 `max_streams`。容量在 CONNECT 前检查；
  没有空位就拒绝，不抢占任务流量。CONNECT 后中断按 `failed`/`unknown`，不自动重试。
- `company_name_snapshot` 取 `companies.name`；`asset_label_snapshot` 取
  `assets.domain/ip/url/app_name` 中第一个非空值，回退 `asset:<id>`。
- `request` 必须已脱敏：不存 WebShell 密码、cookie、provider token、完整认证头。
- 文件写入内容不进 `request`，进 `postex_artifacts`。
- `command` 也过 secret redaction；不允许把 `pass=...`、`Authorization: ...` 原样落库。
- `error` 也可能带 URL/凭据，写库前同样 redact。
- `output_preview` 上限 16 KiB；完整输出超过 1 MiB 时只进 artifact。
- 终态之后只允许 `unknown` 的人工对账，不允许改命令/输出。
- `unknown_at` 记录进入 unknown 的时间；`resolved_*` 记录人工改判，审计留历史。

#### 4.2.5 产物

```sql
CREATE TABLE postex_artifacts (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    session_id      BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    action_id       BIGINT REFERENCES postex_actions(id) ON DELETE RESTRICT,
    kind            TEXT NOT NULL DEFAULT 'output'
                      CHECK (kind IN ('output','upload','download','other')),
    filename        TEXT NOT NULL DEFAULT '',
    content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    sha256          TEXT NOT NULL,
    storage_uri     TEXT NOT NULL,
    expires_at      TIMESTAMPTZ,
    deleted_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX postex_artifacts_company ON postex_artifacts (company_id, created_at DESC);
CREATE INDEX postex_artifacts_session ON postex_artifacts (session_id, created_at DESC);
CREATE INDEX postex_artifacts_sha ON postex_artifacts (sha256);
```

小输出可直接进 `output_preview`；大输出/文件走 artifact。不要把大 blob 放进 PG。
GC 只清 storage 并写 `deleted_at`，不删行；动作仍保留 hash/size/审批证据。
上传内容可以先落 artifact（`action_id` 为空），动作创建后回填；动作 denied/failed
留下的孤儿 artifact 由 GC 清理。

#### 4.2.6 与 finding 的关联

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

#### 4.2.7 审批表与审计表扩展

```sql
ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_intercept_pending_expiry
    ON intercept_pending (expires_at)
    WHERE status = 'pending';

ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS asset_id
    BIGINT REFERENCES assets(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS postex_session_id
    BIGINT REFERENCES postex_sessions(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS postex_action_id
    BIGINT REFERENCES postex_actions(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS approval_id
    BIGINT REFERENCES intercept_pending(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS network_path
    TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_reservation_id UUID;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_runner_id UUID;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_scope_revision BIGINT;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS risk_tier
    TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_audit_events_postex_action
    ON audit_events (postex_action_id, occurred_at DESC)
    WHERE postex_action_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_audit_events_postex_session
    ON audit_events (postex_session_id, occurred_at DESC)
    WHERE postex_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_audit_events_egress_reservation
    ON audit_events (egress_reservation_id, occurred_at DESC)
    WHERE egress_reservation_id IS NOT NULL;
```

`intercept_pending.status` 现有取值是 `pending/allowed/denied/timeout`，不要写成
`approved`。`decided_by` 取值是 `human/rule/model/system`；审批人的用户名在
`audit->>'approver'`，不是独立列。

Postex 审批**不要写 `target_key`**：现有唯一索引会把同一任务同一目标的不同命令合并成
一条审批，导致一条批准覆盖多条动作。`target_key` 只给 target gate 用。

#### 4.2.8 updated_at 触发器

```sql
DROP TRIGGER IF EXISTS trg_c2_providers_upd ON c2_providers;
CREATE TRIGGER trg_c2_providers_upd BEFORE UPDATE ON c2_providers
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_webshell_connections_upd ON webshell_connections;
CREATE TRIGGER trg_webshell_connections_upd BEFORE UPDATE ON webshell_connections
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_postex_sessions_upd ON postex_sessions;
CREATE TRIGGER trg_postex_sessions_upd BEFORE UPDATE ON postex_sessions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_postex_actions_upd ON postex_actions;
CREATE TRIGGER trg_postex_actions_upd BEFORE UPDATE ON postex_actions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
```

#### 4.2.9 与现有 schema 的坑

- **主键**：业务主表用 `BIGSERIAL`；`postex_sessions` 也用 `BIGSERIAL`，需要时再加
  `public_id UUID`，不要改内部主键。
- **资产合并**：`suncrow_merge_duplicate_assets()`
  （`db/migrations/0057_asset_canonical_key.sql`）是硬编码表清单。0058 必须重建该函数，
  在 `DELETE FROM assets WHERE id = dup` 前加：

```sql
UPDATE webshell_connections SET asset_id = keeper WHERE asset_id = dup;
UPDATE postex_sessions SET asset_id = keeper WHERE asset_id = dup;
UPDATE postex_actions SET asset_id = keeper WHERE asset_id = dup;
UPDATE audit_events SET asset_id = keeper WHERE asset_id = dup;
```

  0058 里要复制 0057 的完整函数体并用 `CREATE OR REPLACE` 覆盖，不能只 `ALTER`。
  `postex_actions.asset_label_snapshot` 不动；外键指向 canonical，快照保留旧标签。
  `audit_events.asset_id` 不能靠 `ON DELETE SET NULL` 丢掉关联，必须一起改写。
- **任务删除**：`tasks` 可以删除（`db/tasks.go:880`），现有代码保留 approval/pins 作为
  历史。`postex_actions.task_id` 用 `SET NULL`，`task_name_snapshot` 必须保留。
  删除任务时，若还有 `dispatching/running` 动作，先拒绝删除或等其收敛，不能把
  in-flight 动作的 `task_id` 直接置空。`awaiting_approval/queued` 动作置 `timeout`
  并写 audit；同一事务把对应 `intercept_pending` 也置 `timeout`（按
  `postex_actions.approval_id` 定位），不能只改 action，否则审批页会留下永远 pending
  的卡片。删除前向 tunnel 发 `egress_release` 并撤销该任务的 reservation；
  `ON DELETE CASCADE` 只是兜底，不能让 tunnel 继续持有 token hash。
- **审批行清理**：不要清理被 `postex_actions.approval_id` 引用的行；动作侧同时存
  `approved_by_snapshot`/`approved_at_snapshot`。
- **软删除**：provider/connection/session 都不硬删；用 `status`/`revoked_at`，
  账本和产物才能长期可读。
- **`secret` 列类型**：必须是 `JSONB` 且 `secretColumn.json=true`；不要写成 `TEXT`
  却注册成 JSON，否则 `RotateSecretKey` 会按错误格式解密。

#### 4.2.10 默认 settings

```sql
INSERT INTO settings(key, value) VALUES
    ('access.enabled', 'false'),
    ('access.task_egress.enabled', 'false'),
    ('c2.enabled', 'false'),
    ('access.policy_epoch', '0')
ON CONFLICT (key) DO NOTHING;
```

`ON CONFLICT DO NOTHING` 保证旧库升级不会覆盖已有的急停状态。

### 4.3 状态机

```text
Session:
  active ──idle timeout──> idle ──action──> active
     ├── heartbeat TTL ───> stale
     ├── provider lost ───> offline
     ├── close ───────────> closing ──> closed
     └── kill ────────────> killed

Action:
  awaiting_approval ──allow──> queued
  awaiting_approval ──deny───> denied
  awaiting_approval ──expire─> timeout

  queued ──claim──> dispatching ──> running ──> success/failed
     │                  │
     │                  └── lease lost / response lost ──> unknown
     └── cancel/policy ──> cancelled/denied

  unknown ──manual resolve──> success/failed
```

`unknown` 是终态，不是可重试状态。HTTP 请求可能已经到达目标，只是响应丢了；
对 `rm`、写文件、上传这类非幂等动作，自动重试比失败更危险。

### 4.4 归属与授权规则

- `postex_sessions.company_id` 必须非空；WebShell 从 connection 复制，C2 从 provider 复制。
  两者一旦有会话，`company_id` 不允许原地改；要换公司就新建 connection/provider。
- WebShell 创建会话时，如果 connection 已有 `asset_id` 且
  `asset.company_id = connection.company_id`，自动置 `attribution_status='confirmed'`。
- C2 的 `asset_id` 由操作员确认；`attribution_status='confirmed'` 表示资产已确认且
  `asset.company_id = session.company_id`。`asset.company_id IS NULL` 时拒绝，要求先归属公司。
- 动作必须有 `company_id + asset_id + authorization_id + task_id`。
- `(task_id, asset_id)` 必须在 `task_asset_links` 中；C2 目标主机必须先登记为 asset。
- 任务必须属于同一公司（`tasks.company_id = session.company_id`）；任务没有公司时拒绝。
- 授权校验不只是时间窗，还要校验 `scope_snapshot`：空 scope 表示使用
  `company_scope`；非空 scope 是与 `company_scope` 的交集上界。
- session 重新归属要写 audit；历史动作的快照不变。
- detach 清空 `asset_id`/`attribution_status`/`attributed_by`/`attributed_at`，写 audit；
  历史动作的资产快照不变。

---

## 5. 服务与接口

### 5.1 Go 接口

新增包 `postex/`，避免和 `db.UserSession` 混淆。只定义当前需要的窄接口：

```go
type EgressBinding struct {
    ReservationID uuid.UUID
    TaskID        int64
    CompanyID     int64
    TunnelID      uuid.UUID
    ScopeRevision int64
    ExpiresAt     time.Time
    Scope         db.AuthorizationScope
    ActionID      int64 // set by dispatcher for audit correlation; not authorization
}

type TaskEgress interface {
    // Binding only accepts active panel-local reservations for taskID.
    // The plaintext token stays in the local egress gateway; postex never sees it.
    Binding(ctx context.Context, taskID int64) (EgressBinding, error)
    // Dial opens a tunnel CONNECT and holds one reservation stream slot.
    Dial(ctx context.Context, b EgressBinding, scheme, host string, port int) (net.Conn, error)
}

type DialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type WebshellTransport interface {
    Probe(ctx context.Context, conn *db.WebshellConnection, dial DialContextFunc) (ProbeResult, error)
    Exec(ctx context.Context, conn *db.WebshellConnection, command string, dial DialContextFunc) (ExecResult, error)
    FileOp(ctx context.Context, conn *db.WebshellConnection, op FileOp, dial DialContextFunc) (FileResult, error)
}

// Sliver-first：不做通用 Provider 框架。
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
}

type SessionLifecycle interface {
    CloseSession(ctx context.Context, externalID string, kill bool) error
}

type ArtifactStore interface {
    Put(ctx context.Context, meta ArtifactMeta, r io.Reader) (Artifact, error)
    Open(ctx context.Context, id int64) (io.ReadCloser, error)
}
```

`postex.Service` 只依赖这些接口，Sliver adapter 全部实现。UI 用 capability 检查决定
显示哪些按钮；**capability 是服务端校验，不是 UI 隐藏**。WebShell 不接受 `task/persist`；
Sliver 不支持的动作直接 422，不要落到 provider 里报模糊错误。

```go
type Service struct {
    DB          *db.DB
    Interceptor *intercept.Interceptor
    WebShell    WebshellTransport
    C2          C2
    Sessions    SessionLifecycle
    Egress      TaskEgress // nil => task_egress disabled
    Artifacts   ArtifactStore
}

func (s *Service) Exec(ctx context.Context, req ExecRequest) (*Action, error)
func (s *Service) FileOp(ctx context.Context, req FileRequest) (*Action, error)
func (s *Service) SendTask(ctx context.Context, req TaskRequest) (*Action, error)
func (s *Service) Probe(ctx context.Context, connectionID int64, taskID *int64) (ProbeResult, error)
func (s *Service) Attach(ctx context.Context, sessionID, assetID int64, actor string) error
func (s *Service) Detach(ctx context.Context, sessionID int64, actor string) error
func (s *Service) CloseSession(ctx context.Context, sessionID int64, kill bool, actor string) error
func (s *Service) WaitAction(ctx context.Context, actionID int64) (*Action, error)
```

`Service` 只负责入队、授权和审批；`Dispatcher` 单独持有 `InteractiveC2`/`BeaconC2`
和 `TaskEgress` 执行流式、beacon 或 task_egress 动作，不要把执行接口暴露到 HTTP 层。

`DialContextFunc` 由 Service 按 `network_path` 构造：`direct` 用
`PinnedDialerDirect`，`task_egress` 用 `TaskEgress.Dial(binding, scheme, host, port)`；
WebShell transport 不自己选择网络路径。`transport='task_egress'` 时 `Probe` 的
`taskID` 必填，direct 不接受 `taskID`。

`TaskEgress` 的实现放在 `server/access_egress.go`，不要放在 `postex/`：只有 server
包能同时访问 `localEgressGateway`（明文 token）和 `dialTaskTunnel`。实现必须：

- 按 `taskID` 从 gateway 取 token，并用 `reservationID` 再核对一次，防止 re-preflight
  后把旧 binding 套到新 reservation。
- 调 `db.ValidateLocalEgressToken` 重新校验；该查询要额外要求
  `task.scope_revision = reservation.scope_revision`、
  `task.egress_runner_id = reservation.tunnel_runner_id`、
  `task.company_id = reservation.company_id`、`tunnel.company_id = reservation.company_id`。
- `Dial` 前 `AcquireEgressStream`，返回的 `net.Conn` 包装 `Close` 调
  `ReleaseEgressStream`；CONNECT 失败也要释放。
- token 不进入 `EgressBinding`、`postex_actions`、日志、SSE 或错误信息。

`db.AuthorizationScope` 增加 `AllowsHost(host)`，复用 `ProxyScopeAllowsTarget` 的
domain/CIDR 规则；G9 和 dispatch 都用它检查 reservation scope 是否命中目标。

统一使用 `*intercept.Interceptor`；不要另造 `Gate`/`ApprovalService`/`AuditWriter`。
审计在 db 包内和动作插入同事务写，不调用私有 `recordAuditTx`。
`evidence.Store` 是 traffic 证据专用，不要直接拿来存 session artifact；可以复用它的
hash-addressed 存储/GC 思路。

### 5.2 动作流水线

```mermaid
sequenceDiagram
    participant UI as UI/Agent
    participant API as API
    participant SVC as postex.Service
    participant GATE as Policy Gate
    participant EGRESS as TaskEgress
    participant RISK as Risk Classifier
    participant APPR as Intercept
    participant DB as postex_actions
    participant DISP as Dispatcher
    participant TP as Transport/Sliver
    participant ART as Artifacts
    participant SSE as SSE

    UI->>API: POST /api/access/sessions/{id}/actions
    API->>SVC: Exec(req)
    SVC->>GATE: 开关/授权/task_asset_links/归属/health/network_path
    GATE-->>SVC: ok / deny
    SVC->>EGRESS: [task_egress] Binding(task_id)
    EGRESS-->>SVC: [task_egress] reservation/tunnel/scope
    SVC->>RISK: classify(command, action, target)
    RISK-->>SVC: L1..L5
    alt needs approval
        SVC->>APPR: create pending (non-blocking) + expires_at
    end
    SVC->>DB: insert action (+ network_path/egress 快照) + audit tx
    SVC-->>API: action
    API-->>UI: 202 + action_id
    DISP->>DB: claim queued (SKIP LOCKED + lease)
    DISP->>GATE: re-check authorization_id/transport/revision/binding
    GATE-->>DISP: ok / deny
    DISP->>TP: execute
    TP-->>DISP: output / artifact / external_task_id
    DISP->>ART: store artifact + hash
    DISP->>DB: finish (success/failed/unknown)
    DISP->>SSE: action finished
```

关键要求：

- **Gate 在 insert 之前**；dispatch 前再算一次，防止排队期间授权/资产/任务变化。
- **task_egress 双重校验**：insert 前解析 reservation 快照，dispatch 前重新校验
  reservation 状态、过期时间、tunnel 健康、scope 和 `scope_revision`；任一失败置
  `denied`，不回落 direct。`binding.ReservationID` 必须等于动作快照，
  `binding.ScopeRevision` 必须等于 `egress_scope_revision` 和当前 `tasks.scope_revision`。
- **scope 取交集**：Access 的公司授权 + `task_asset_links` 与 reservation 的冻结 scope
  必须同时命中目标；EgressConnector 的 scope 不能替代 Access gate。
- **授权快照不漂移**：dispatch 要求动作创建时的 `authorization_id` 仍 active 且覆盖目标。
  原授权撤销/过期后，即使另一条授权也覆盖，也不自动切换；动作 `denied`，重新创建并审批。
- **transport 不漂移**：dispatch 要求 `webshell_connections.transport` 仍与动作的
  `network_path` 一致；连接配置变更后未执行动作一律 `denied`。
- **不宣称 IP pin**：task_egress 由 tunnel 出站，只能按 host/scope 校验；UI 和审计必须
  记录 `network_path=task_egress`，不能复用 direct 的 dial-time pin 结论。
- **容量在 CONNECT 前检查**：task_egress 先 `AcquireEgressStream`；没有空位直接
  `failed/egress_capacity`，不抢占任务容器流量，也不在 CONNECT 后重试。
- **insert action + audit 同事务**；失败不留下“执行了但没账本”的窗口。
- **pending 与 action 尽量同事务**；如果分两步，action 插入失败必须把 pending 置
  `denied` 并写 audit，不能留下无主审批。
- **审批不阻塞 HTTP**；AI 用 `WaitAction`，UI 用 SSE/轮询。
- **失败也落账本**；HTTP 500 不是“没发生”。
- **幂等键**：UI/Agent 必须带 `Idempotency-Key`；缺省由服务端生成随机值。
  同 key 不同 `request_sha256` 直接 409。`request_sha256` 用排序键的 canonical JSON 计算。
  文件写入/上传的 canonical request 必须包含 `content_sha256`（内容哈希），否则两份不同
  文件会得到同一个 request hash，幂等键就失效了。
  同 key 命中已有 action 时，还要校验 `task_id/action/source` 一致；不一致返回 409，
  不能把别的任务的动作结果返回给当前请求。

### 5.3 Dispatcher、lease 与 unknown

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
    dispatch_lease_expires_at = now() + interval '2 minutes',
    started_at = COALESCE(started_at, now())
FROM picked
WHERE a.id = picked.id
RETURNING a.*;
```

beacon 动作进入 `running` 后由独立的轮询路径领取：

```sql
WITH due AS (
    SELECT id FROM postex_actions
    WHERE status = 'running'
      AND external_task_id <> ''
      AND next_poll_at IS NOT NULL
      AND next_poll_at <= now()
    ORDER BY next_poll_at, id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE postex_actions a
SET dispatch_lease_expires_at = GREATEST(
        now() + interval '2 minutes',
        next_poll_at + interval '2 minutes')
FROM due
WHERE a.id = due.id
RETURNING a.*;
```

拿到结果就写 `success`/`failed`；未完成只更新 `next_poll_at`，不改变状态。

规则：

- lease 默认 `max(2 × 动作超时, 2 分钟)`；长任务每 30 秒续租。
- lease 过期且没有结果的 `dispatching/running` → `unknown`，不自动重排队。
- beacon 的 lease 至少覆盖到 `next_poll_at + 2 分钟`；lease 过期先向 provider 对账，
  确认任务不存在/无法查询后才置 `unknown`，不能因为 sleep 长就误判。
- 进入 `unknown` 时写 `unknown_at=now()`，保留 `dispatch_lease_expires_at` 作为证据。
- `unknown` 只能由人工改判成功/失败；重做必须新建 action。
- `next_poll_at` 用于 Sliver beacon 轮询；不要忙轮询。
- `task_egress` 动作 dispatch 前重新取 reservation binding；要求 reservation id、
  revision、tunnel、company 与快照一致，失效直接 `denied`，不执行。执行时用
  `TaskEgress.Dial`，不要用 direct dialer，也不要在失败后切换路径重试。
- `task_egress` 的明文 token 只在执行 preflight 的 panel 实例内存里。当前只支持
  单实例 panel；多实例下 dispatcher 取不到 token 时必须 `denied`
  （`egress_token_unavailable`），不能把任务路由到别的实例后改用 direct。
- beacon `EnqueueTask` 成功后写 `external_task_id`、`status='running'`、
  `next_poll_at=now()+间隔`，释放 worker；不要占着 dispatcher 等结果。
- WebShell 同一 session 默认串行：dispatcher 用 **绑定到同一个 `*sql.Conn`** 的
  `pg_try_advisory_lock`，拿不到就 `next_poll_at=now()+2s`、状态回 `queued`；
  执行完在同一连接 `pg_advisory_unlock`。不要用事务级 `pg_advisory_xact_lock` 跨 HTTP 请求。
  P1 单实例可先用进程内 mutex；P5 多实例再换成 advisory lock。
- policy epoch 变化时，awaiting_approval/queued/dispatching 动作直接 `denied`，不执行。
- 插入 `queued` 动作后 `pg_notify('postex_actions', id)` 唤醒 dispatcher；轮询仍是兜底。

### 5.4 审批流程

统一走异步审批，且**不依赖进程内 waiter**：

1. `postex.Service` 用 `intercept.Match`/`Judge` 得到 allow/ask/deny。
2. ask 时调用新的非阻塞方法：

```go
func (i *Interceptor) Request(ctx context.Context, convID int64, dec Decision,
    toolName string, input []byte, ttl time.Duration) (pendingID int64, err error)
```

   它创建 `intercept_pending`（status=pending）、写 activity、设置 `expires_at`，但不等待。
   `convID=0` 表示无 conversation（UI/API 动作），pending 的 `conversation_id` 写 NULL；
   调用前用 `intercept.WithTaskContext(ctx, strconv.FormatInt(taskID,10), agentKey, emit)`
   注入任务；`intercept_pending.task_id` 是 TEXT，不能靠 conversation 反推任务。
   TTL 默认 15 分钟；L5 建议更短（例如 5 分钟）。
   Postex 审批的 `tool_name` 用 `access_exec` / `access_file_write` 等；`tool_input` 放
   脱敏后的 `requester`/session/action/命令/风险/目标摘要，以及 `task_name`/
   `company_name`/`asset_label`/`network_path`/`egress_reservation_id`/
   `egress_runner_id`/`egress_scope_revision`/`egress_expires_at`，审批页不必再查一轮。
   `requester` 必须是认证主体的用户名，不能写 agent_key、展示名或模型自报身份；
   自审批比较和 `audit->>'approver'` 使用同一主体。
3. `postex_actions.status='awaiting_approval'`，`approval_id` 指向 pending，
   `approval_expires_at` 复制 pending 的 `expires_at`。
4. 审批决定后：
   - `interceptDecide` / `interceptBatchDecide` 成功后调用
     `postex.OnApprovalResolved(pendingID)`（best-effort，降低延迟）。
   - **DB reconciler 每 2 秒扫描一次**，以 `intercept_pending` 为准推进 action。
     多实例下即使 decide 请求落在别的实例、或者钩子调用失败，也能收敛。
5. 超时 sweeper 把 pending 置 `timeout`，reconciler 把 action 置 `timeout`。
6. AI 工具调用 `WaitAction`，等待终态或自身超时；超时返回 `action_id`，让模型继续而不是硬阻塞。

**decide handler 的具体改动**（`server/intercept.go`）：

```text
interceptDecide / interceptBatchDecide:
  1. 读取 pending 详情；如果是 postex 审批，比较 tool_input.requester 与 approver；
     相同则 403，不调用 Decide。
  2. 调用 s.m.interceptor.Decide(...)。
  3. 成功后调用 Server 持有的 postex service 的 OnApprovalResolved(id)（未启用时可为 nil）。
```

自审批必须在**决定写入前**拦截；只在 `OnApprovalResolved` 里补救会让审批页显示
“已批准”，但动作被拒绝，语义混乱。

**DB reconciler（权威）**：

```sql
WITH decided AS (
    SELECT a.id,
           CASE p.status
             WHEN 'allowed' THEN 'queued'
             WHEN 'denied'  THEN 'denied'
             ELSE 'timeout'
           END AS next_status,
           COALESCE(NULLIF(p.audit->>'approver',''), p.decided_by) AS approver,
           p.decided_at
    FROM postex_actions a
    JOIN intercept_pending p ON p.id = a.approval_id
    WHERE a.status = 'awaiting_approval'
      AND p.status IN ('allowed','denied','timeout')
)
UPDATE postex_actions a
SET status = d.next_status,
    approved_by_snapshot = CASE WHEN d.next_status = 'queued'
                                 THEN d.approver ELSE a.approved_by_snapshot END,
    approved_at_snapshot = CASE WHEN d.next_status = 'queued'
                                 THEN d.decided_at ELSE a.approved_at_snapshot END,
    finished_at = CASE WHEN d.next_status IN ('denied','timeout')
                       THEN now() ELSE a.finished_at END,
    error = CASE WHEN d.next_status IN ('denied','timeout')
                 THEN 'approval ' || d.next_status ELSE a.error END
FROM decided d
WHERE a.id = d.id;

-- pending 行被删除（例如 conversation 级联）时，动作不能永远卡住。
UPDATE postex_actions
SET status='timeout', finished_at=now(),
    error='approval record removed before decision'
WHERE status='awaiting_approval' AND approval_id IS NULL;
```

**超时 sweeper**：

```sql
UPDATE intercept_pending
SET status='timeout',
    decided_at=now(),
    decided_by='system',
    audit=COALESCE(audit,'{}'::jsonb) || jsonb_build_object(
        'effective_action','deny',
        'decision_reason','approval expired',
        'execution_status','not_executed')
WHERE status='pending'
  AND expires_at IS NOT NULL
  AND expires_at <= now();
```

不要覆盖 `decision_source`。它表示这条审批是 rule/model/target 哪条路径产生的；
超时是 `decided_by='system'`，不是新的 decision source。

`OnApprovalResolved` 必须幂等：只更新 `status='awaiting_approval'` 的行，已终态直接 no-op。

### 5.5 REST API

统一用 `/api/access` 承接会话和动作；`/api/webshell`、`/api/c2` 只做配置和 provider 管理。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/access/sessions` | `View` | 列表；过滤 kind/status/company/task/asset |
| GET | `/api/access/sessions/{id}` | `View` | 详情 + 最近动作 |
| POST | `/api/access/sessions/{id}/attach` | `Operate` | 绑定/确认 asset（公司已固定） |
| POST | `/api/access/sessions/{id}/detach` | `Operate` | 解除资产归属（asset_id/attribution）；历史动作不改 |
| POST | `/api/access/sessions/{id}/close` | `Operate` | 正常关闭；写 audit，不写 action |
| POST | `/api/access/sessions/{id}/kill` | `SystemAdmin` | 强制杀死；写 audit |
| POST | `/api/access/sessions/{id}/actions` | `Operate` | 入队动作；L3+ 审批；`network_path` 服务端推导 |
| GET | `/api/access/actions/{id}` | `View` | 动作详情/状态 + `network_path`/egress 快照 |
| POST | `/api/access/actions/{id}/cancel` | `Operate` | queued/awaiting_approval 直接取消；beacon running 调 `CancelBeaconTask`，已投递任务可能继续执行；interactive running 返回 409 |
| POST | `/api/access/actions/{id}/resolve-unknown` | `ApprovePolicy` | 人工改判 unknown；必须带 note |
| GET | `/api/access/sessions/{id}/actions` | `View` | 动作时间线 |
| GET | `/api/access/sessions/{id}/artifacts` | `View` | 产物列表 |
| GET | `/api/access/artifacts/{id}/download` | `Operate` | 下载，校验归属，审计 |
| GET | `/api/access/events` | `View` | SSE 实时事件 |
| GET/POST/PATCH/DELETE | `/api/webshell/connections...` | `Operate`/`SystemAdmin` | 连接 CRUD；`transport` 只允许 direct/task_egress；task_egress 需功能开关 |
| POST | `/api/webshell/connections/{id}/probe` | `Operate` | 探活；task_egress 必带 `task_id` 且资产已入任务 scope；写 audit |
| GET/POST/PATCH/DELETE | `/api/c2/providers...` | `SystemAdmin` | Provider 配置 |
| POST | `/api/c2/providers/{id}/sync` | `SystemAdmin` | 手动同步；写 audit |

没有 `/api/c2/listeners`、`/api/c2/payloads`。需要 listener/payload 时用 Sliver 客户端。

`network_path`、`egress_reservation_id`、`egress_runner_id` 不允许由 action 请求体指定；
服务端按 `webshell_connections.transport + task_id` 推导。task_egress 没有 active
panel-local reservation 时返回 409，不静默改用 direct。

`access.task_egress.enabled=false` 时，创建/修改 `transport='task_egress'` 返回 422；
已有 task_egress 连接的 probe/action 返回 409。task_egress 的失败用稳定错误码：
`egress_reservation_missing`、`egress_token_unavailable`、`egress_scope_mismatch`、
`egress_revision_changed`、`egress_capacity`。已入队动作在 dispatch 失败时落
`denied`/`failed` 状态并写 audit，不能只返回 HTTP 500。

task_egress 探活：

```json
POST /api/webshell/connections/9/probe

{"task_id": 123}
```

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
  "risk_tier": "L1",
  "network_path": "direct"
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

task_egress 动作仍只传业务参数；出口信息由服务端返回：

```json
{
  "action_id": 458,
  "status": "queued",
  "risk_tier": "L1",
  "network_path": "task_egress",
  "egress": {
    "reservation_id": "6f0c...",
    "tunnel_id": "2d1e...",
    "scope_revision": 7,
    "expires_at": "2026-12-08T10:30:00Z"
  }
}
```

### 5.6 SSE 与多实例

事件类型：

```text
session.updated   {session_id, status, last_seen_at}
action.updated    {action_id, session_id, status}
action.finished   {action_id, status, output_preview?}
approval.updated  {approval_id, status, decided_by}
```

SSE 只推摘要；完整输出走 action/artifact。

多实例：`server/broadcast.go` 是进程内 pub/sub，不能跨实例。设计要求：

- 写动作/状态后 `pg_notify('postex_events', json_build_object('type','action.updated','id',...))`；
  各实例 `LISTEN` 后转发给本地 SSE。payload 只放 ID，控制在 8 KiB 以内。
- SSE 客户端带 `Last-Event-ID`/cursor；断线后按 `postex_actions.id` 补拉。
- 不假设单实例；P1 可以单实例跑，但接口按多实例设计。
- `task_egress` 是例外：明文 token 只在 preflight 实例内存，当前只支持单实例 panel；
  多实例需要 sealed token 或 sticky routing，不能按普通多实例队列直接调度。

### 5.7 Agent / MCP 工具

| 工具 | 用途 | 默认绑定与审批 |
| --- | --- | --- |
| `access_list` | 列出可见会话 | 所有执行 Agent；无 |
| `access_get` | 会话详情 + 最近动作 | 所有执行 Agent；无 |
| `access_exec` | 执行命令 | Worker / Pentest；按风险 |
| `access_file_list` | 列目录 | Worker / Pentest；L2 |
| `access_file_read` | 读文件 | Worker / Pentest；L3 审批 |
| `access_file_write` | 写文件 | 不默认绑定；管理员显式勾选，L4 审批 |
| `access_upload` | 上传文件 | 不默认绑定；L4 审批 |
| `access_download` | 下载文件 | 默认绑定；L3 审批 |

没有 `access_close`。关闭会话是操作员在 UI 上的决定，不给 Agent。

约束：

- 只接受 `postex_session_id` / `action_id`，不接受 URL/密码/token/provider 地址。
- **`task_id` 由服务端从 agent run 上下文注入，模型不能传。** 没有任务上下文就报错；
  否则模型可以伪造 task_id 绕过 scope。
- `access_list` 的过滤条件绑定到 run 的公司/任务；不允许跨公司枚举。
- 工具描述加 untrusted-output note（复用 `mcpUntrustedNote`）。
- 输出超过阈值返回 `truncated=true` + `artifact_id`。
- 连接管理（`manage_webshell`）和 provider 管理不注册给任何 Agent。

### 5.8 权限映射

第一阶段不新增 `perm` 位，复用现有能力：

| 操作 | 权限 |
| --- | --- |
| 查看会话/动作/产物 | `View` |
| 建连接、探活、执行 L1/L2、文件读、正常关闭 | `Operate` |
| 批准 L3/L4 动作 | `ApproveTask` |
| 批准 L5 例外、unknown 对账、策略变更 | `ApprovePolicy` |
| C2 Provider、WebShell TLS insecure、`transport=task_egress`、强制 kill | `SystemAdmin` |
| 用户/角色管理 | `UserAdmin` |

附加规则：

- L4/L5 的动作，requester 不能批准自己的请求（`requester != approver`）。
- L5 需要 `ApprovePolicy` + 明确原因 + typed confirmation；单人 operator 不能放行。
- `/api/intercept/pending/{id}/decide` 的路由权限仍是 `ApproveTask`；handler 还要读取
  对应 `postex_actions.risk_tier`，L5 额外要求 `ApprovePolicy`，否则 403。
- 后续做公司级 RBAC 时，再加 `AccessRead`/`AccessWrite`/`C2Admin` 三个位。

---

## 6. WebShell 详细设计

### 6.1 连接模型

连接是“配置”，不是“授权”。一个连接：

- 属于一个公司；
- 绑定一个资产（严格模式必填；宽松模式允许先建，但动作前必须绑定）；
- 可被多个任务复用；
- 但每次动作都必须按当前 task/asset 重新校验。

字段尽量少而稳定：`url`、`shell_type`、`auth_param`、`cmd_param`、`secret`、
`encoding`、`target_os`、`cwd`、`transport`、`tls_mode`/`tls_fingerprint`。

### 6.2 P1 协议：固定 POST 表单

P1 只支持一句话表单型 WebShell：

```text
POST <url>
Content-Type: application/x-www-form-urlencoded

<auth_param>=<password>&<cmd_param>=<command>
```

- 不支持 GET、任意 method、请求模板、响应解析器、codec。
- P1 只允许 `php/asp/aspx/jsp`；`custom` 在 P2 开启。
- `secret` 是 JSONB：`{"password":"...","cookies":"...","headers":{...}}`。
- `auth_param`/`cmd_param` 只允许合法表单字段名，长度受限。
- 响应默认按 `raw` 读取；charset 由响应头 + `encoding` 决定。

P2 再支持加密型/自定义型：

- `codec` 枚举：`plain`、`behinder-aes`、`godzilla-aes`、`custom-http`。
- 不允许用户上传/执行服务端脚本作为 codec。
- 自定义 HTTP 模板必须保持变量白名单，不允许模板函数/文件读取。

### 6.3 命令执行

```text
Resolve session/connection/asset/task
  → policy gate (feature, company auth, task_asset_links, attribution)
  → resolve network_path + egress binding (task_egress only)
  → risk classify
  → approval (if needed)
  → decrypt secret
  → build fixed form request
  → target gate (scheme/host/port; direct: DNS pin; task_egress: name/scope)
  → HTTP client (DialContext: direct/task_egress; TLS verify/pin; no arbitrary proxy)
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

### 6.4 文件操作（P2）

| 动作 | Linux | Windows | 风险 |
| --- | --- | --- | --- |
| list | `ls -la <path>` | `dir /a <path>` | L2 |
| read | `cat <path>` | `type <path>` | L3 |
| write | base64 decode → file | PowerShell write bytes | L4 |
| delete | `rm -f <path>` | `del /q /f <path>` | L5 |
| mkdir | `mkdir -p <path>` | `md <path>` | L3 |
| rename | `mv -f old new` | `move /y old new` | L4 |
| upload | 4 KiB chunk + decode/append | 2 KiB chunk + PowerShell append | L4 |
| download | `base64 <path>` 4 KiB 分块 | `ReadAllBytes` + base64 分块 | L3 |

限制：

- 单次 inline 输出 1 MiB；超过走 artifact。
- `output_preview` 最多 16 KiB；控制台展示用 preview，下载用 artifact。
- 单次上传 32 MiB；更大走分块/专用下载通道。
- 路径不能为空；`list` 默认 `.`。
- 目录列表超过 5000 行要分页/截断。
- 文件写入内容放 artifact，不放 `request`。

**分块大小要按命令行长限制定**：Windows `cmd.exe` 上限约 8191 字符，base64 膨胀 33%，
所以 Windows 原块 2 KiB、Linux/POSIX 4 KiB。不要把 32 MiB 塞进一条命令。

### 6.5 OS 与编码探测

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
- 优先使用响应头 charset；没有再做探测，避免 GB18030 误判。

### 6.6 状态、并发与 cookie

很多一句话 WebShell 会 `session_start()`，PHP 会串行化同一 session 的请求。默认：

- **同一连接并发 1**；dispatcher 用 advisory lock/mutex 串行化。
- 维护 per-connection cookie jar（封在 `secret` JSON 里），否则登录态/CSRF 会丢。
- cookie jar 更新要重写 sealed secret；不要把 cookie 放进 `state`。
- `webshell_connections.cwd` 是初始值；运行期当前目录放 `postex_sessions.state.cwd`，
  `cd` 后更新。两者不要互相覆盖。
- 命令超时可配置（默认 30s）；超时标 `failed` 或 `unknown`（取决于是否已发出）。

### 6.7 证据与秘密

- `secret` 使用 `secretColumn{"webshell_connections","secret",true,""}`，列类型 JSONB。
- API list/get 只返回 `secret_set=true`，不返回密文/明文。
- 请求日志、错误信息、`postex_actions.request` 都不包含 secret。
- WebShell 的 HTTP 请求**不走 recording proxy 的原始 body 捕获**，否则密码会进 traffic blob；
  改为在 `postex` 层记录脱敏 request 摘要 + response 输出。
- 只保存 response body + request 元数据（method/url host/status/耗时），secret 字段用 `***`。
- `RotateSecretKey` 必须覆盖 `webshell_connections.secret`、`c2_providers.credential`。

### 6.8 UI

- 左栏：连接名、URL 主机、公司、资产、状态、最近使用、风险标签。
- 右栏 Tab：Console、Files、History、Evidence、Settings。
- 顶部常驻：公司授权状态、任务、资产、最后探活。Header 只显示
  `connection.transport`，不把某个 reservation 当成 session 级属性。
- `transport=task_egress` 时，Console/Action 按当前选中任务实时查询 binding，显示
  “经内网代理（按名称校验）”、reservation/tunnel/scope revision；切换任务必须重查，
  不缓存上一个任务的 reservation。
- 没有 active panel-local reservation 时禁用 Probe/Console，给“先做任务 execution
  preflight/确认资产”的引导，不自动回退 direct。`egress_token_unavailable` 显示为
  “当前 panel 实例没有该任务的出口令牌”，提示这是单实例限制。
- 写操作按钮必须显示风险等级；L4/L5 需要二次确认 + 原因。

### 6.9 P1 范围

P1 只做 panel-direct WebShell：

- 连接 CRUD + secret。
- 探活 + OS/编码（probe 不写动作账本，但仍要过公司授权 scope + target gate）。
- `exec`（只允许 L1/L2；L3+ 在 P2 审批接入前一律拒绝）。
- 目标门禁 + 资源 ACL + task_asset_links。
- 动作账本 + audit。
- 最小 Console UI。

不做文件、AI 工具、C2。文件在 P2。

---

## 7. C2 详细设计（Sliver only）

### 7.1 范围

P4 只接 Sliver，而且只接已有会话：

- Provider 配置 + 健康检查。
- 同步 session/beacon；不建 listener、不生成 payload。
- beacon 任务入队/轮询（默认）。
- interactive session 执行（补充）。
- 文件上传/下载。
- C2 UI（provider、session、task）。

不做其他 C2 provider、原生 beacon、listener 管理、payload、pivot/SOCKS。

### 7.2 Sliver 适配器映射

Sliver 的 gRPC 服务覆盖：

- `GetSessions`、`GetBeacons`
- `Ps`、`Ls`、`Pwd`、`Cd`、`Download`、`Upload`、`Terminate`、`Kill`、`Reconfigure`
- `GetBeaconTasks`、`GetBeaconTaskContent`、`CancelBeaconTask`

映射：

| Suncrow | Sliver |
| --- | --- |
| `c2_providers.credential` | operator mTLS cert/key/CA（sealed） |
| `postex_sessions`（interactive） | `GetSessions` |
| `postex_sessions`（beacon） | `GetBeacons` |
| `postex_actions`（`exec`，interactive） | session 执行 RPC（流式） |
| `postex_actions`（`exec`，beacon） | beacon task 入队 + 结果轮询 |
| `postex_actions`（`file_list`/`download`/`upload`） | `Ls`/`Download`/`Upload` |
| `postex_actions`（`task`） | `Ps`/`Pwd`/`Cd`/`Terminate`（进程）等原生 RPC + beacon task |

所有 Sliver 动作写 `network_path='provider'`，不写 egress 快照；Sliver 的出站不能算作
Access 的 `task_egress`。

`listener_name` 从 Sliver session 对象读取，只用于展示；不建 `c2_listeners` 表。
`Kill`（结束会话/implant）走控制面 `CloseSession`，不写动作账本；`Terminate`（带 `Pid`，
结束进程）是目标动作，写 `action='task'`、`provider_task_type='terminate_process'`。
`CloseSession(kill)` 映射到 Sliver `Kill`：`kill=true` 用 `Force=true`，否则 `Force=false`；
两者都不写动作账本。适配器必须区分会话生命周期和进程操作。

注意：

- Sliver 是 GPLv3。Sliver server 始终是独立进程，Suncrow 只保留窄 gRPC 客户端；
  如果生成 stub 的许可证也不能接受，把 adapter 拆成独立进程，主进程走内部 API。
- provider 凭据用 mTLS 文件，不要用“用户名密码”硬编码。
- 只读同步可以高频；写操作必须走 Suncrow 审批。

#### 7.2.1 部署形态

Sliver server 是**外部、有状态、由运维独立管理**的 C2 服务。Suncrow 不把 Sliver
做成内置容器，也不管理它的启动、停止、升级和 listener/payload 生命周期。

| 形态 | 是否推荐 | 说明 |
| --- | --- | --- |
| 外部 Sliver server（二进制/systemd） | 推荐 | 运维独立管理；Suncrow 只通过 gRPC/mTLS 连接 |
| 独立 Sliver 容器 | 可用 | 单独 compose/profile，持久化数据卷；不要并入 `suncrow` 容器 |
| Suncrow 内置/同容器 | 不做 | 生命周期、GPL、权限边界都不合适 |
| 一台 Sliver 多公司共享 | 当前不做 | `c2_providers` 必须 company-scoped |

约束：

- 默认不把 Sliver 放进主 `docker-compose.yml`；需要容器化时用独立 compose/profile，
  由运维单独部署。Suncrow 只保存 provider endpoint 和 sealed mTLS 凭据。
- 每个 provider 绑定一个公司；一个 Sliver server 可以承载多个会话，但不跨公司复用。
  需要强隔离时，一公司/一次演练一个 Sliver。
- Suncrow 只连 gRPC endpoint；listener/implant 端口由 Sliver 自己管理，Suncrow 不建
  listener、不生成/分发 payload。
- `c2_providers.credential` 只存 sealed mTLS cert/key/CA；证书轮换由运维完成，再通过
  UI 更新并写 audit。
- 如果 Sliver 跑在 Docker：数据目录必须持久化并备份，镜像 tag 固定 digest；
  gRPC 端口只对 panel 放行，不对公网开放。
- Suncrow 只把 session 同步进自己的账本；Sliver 自己的 session/history 仍是它的事实源，
  Suncrow 不备份、不迁移。
- Sliver 不可达或版本不兼容 → provider degraded，新动作 fail closed；不自动重启、
  不自动升级。

### 7.3 同步与归属

```text
sync worker (per provider)
  → provider.Sync()
  → upsert postex_sessions by (provider_id, external_id)
  → company_id = provider.company_id
  → map asset by IP/hostname (suggestion only)
  → if no asset: attribution_status=unattributed
  → emit session.updated
```

规则：

- 同步是幂等的；provider 暂时不可达不删除本地会话。
- provider 不可达 → `c2_providers.status=degraded`，所有新动作 fail closed。
- 会话超过 TTL 没心跳 → `offline/stale`，保留历史动作。
- provider 健康且连续两次同步都看不到某会话 → `closed`。
- 首次出现 → `audit_events` + SSE critical；普通心跳不写事件。
- **导入的会话默认 `unattributed`**；操作员确认资产后才能动作。
- 不猜资产；猜错比不动作更糟。

### 7.4 beacon-first 与 interactive

beacon 是默认执行模型。它异步、受 sleep/jitter 影响，适合大多数真实操作；interactive
只在已有 session 需要即时查看或短命令时使用。

| | beacon（默认） | interactive（补充） |
| --- | --- | --- |
| 执行 | `EnqueueTask` + `PollTask` | `ExecInteractive` 流式 |
| 延迟 | 受 sleep/jitter 和下一次 check-in 影响 | 低 |
| 结果 | `external_task_id` + 轮询/对账 | 直接返回/artifact |
| 并发 | provider 队列；动作按队列等待 | 受 session 限制 |
| 取消 | `CancelBeaconTask` 只保证撤销服务端队列；已投递任务可能继续执行，按真实终态记录 | 尽力停止流；running 返回 409 |
| UI | 打开 Tasks，显示 last check-in / sleep / next poll | 打开 Console |

beacon 动作生命周期：

1. dispatcher `EnqueueTask`，写 `external_task_id`，状态 `running`，写 `next_poll_at`，释放 worker。
2. 轮询到期后 `PollTask`；未完成就更新 `next_poll_at`，不要忙轮询。
3. 任务完成写结果/artifact，进入 `success`/`failed`；晚到的结果按 `external_task_id` 归并到原 action。
4. 动作超时先向 provider `GetBeaconTasks` 对账；确认任务不存在或无法查询后才 `unknown`，
   不能因为 sleep 长直接判未知。
5. `unknown` 只能人工对账，不自动重试，不新建 action 偷偷重放。

两种都写同一种 `postex_actions`，用 `session_kind` 和 `provider_task_type` 区分。
修改 beacon sleep/jitter 不在 Access 做，用 Sliver 客户端；Suncrow 只展示当前值。

### 7.5 不做 listener/payload 管理

- 不调用 `StartHTTPListener`/`StartHTTPSListener`/`StartMTLSListener`/`StartWGListener`/`StartDNSListener`。
- 不调用 `KillJob` 做 listener 管理。
- 不调用 `Generate`/`ImplantBuilds`/`DeleteImplantBuild`。
- C2 页面只显示 session 的 `listener_name`，不显示 listener 表，不提供 payload 表。

这不是“能力缺失”，而是边界：Sliver 客户端负责基础设施和 implant 生命周期，
Suncrow 负责“已有访问通道上的动作、审批、证据”。

### 7.6 C2 出站的限制

Sliver 的命令由 Sliver server/listener 发出，Suncrow 不在 dial 路径上。因此：

- 能做：公司/资产/任务/授权归属校验、风险分级、审批、账本。
- 不能做：dial-time DNS pin、逐跳 redirect 校验、目标 IP 白名单。
- 如果要更强的网络控制，把 Sliver 部署在受控网络里，由基础设施层做 egress policy；
  这不是 Suncrow 应用层能保证的。

UI 和文档必须明确这一点，不要给“C2 也经过 target gate”的假安全感。

### 7.7 与“内网代理”的边界

现有 `docs/remote-agent.md` 的内网代理（代理节点 = `worker`/`tunnel`）可以作为
WebShell 的**网络可达性层**，但不是 Access Plane 的执行层，也不是 C2 pivot：

| 路径 | 是否复用 | 设计 |
| --- | --- | --- |
| WebShell 直连 | 否 | P1 默认；`GateRenderedURL` + `PinnedDialerDirect`，保留 dial-time IP pin |
| WebShell 经内网代理 | 可选 | `transport=task_egress`；复用本任务 execution preflight 产生的 panel-local reservation + tunnel；P5 才启用 |
| C2 / Sliver | 否 | Sliver server/listener 自己出站；Suncrow 只同步已有会话 |
| target-side pivot | 否 | 现有内网代理是操作员部署的节点，不是被控主机上的 SOCKS/portfwd |

实际流程：

```text
WebShell action(task_id)
  → TaskEgress.Binding(task_id)
  → active panel-local reservation 校验
    (task/company/tunnel company/revision 一致、tunnel online、scope 命中)
  → 从 localEgressGateway 按 taskID + reservationID 取明文 token
  → AcquireEgressStream
  → dialTaskTunnel(CONNECT host:port)
  → HTTP/TLS over tunnel stream
  → Close 时 ReleaseEgressStream
```

约束：

- 不新建第二套 reservation，也不接受任意 `proxy_url`。没有任务 execution preflight
  就没有 task_egress；没有 active reservation 返回 `egress_reservation_missing`。
- 只接受 `worker_runner_id IS NULL` 且 `tasks.runner_id IS NULL` 的 panel-local
  reservation；远程 worker 的 token 不在 panel，不能给 WebShell 用。
- panel 必须启用 local egress front door 并持有该任务的 token；未启用或重启后 token
  丢失，都返回 `egress_token_unavailable`。
- reservation 属于 `task_id`，不属于 connection/session。同一连接被多个任务复用时，
  每个动作重新 binding；不能复用上一个任务的 token。
- `scope_revision` 必须与动作快照和当前 `tasks.scope_revision` 一致。scope 更新后旧动作
  `denied`，不会用新 scope 继续执行。
- probe 走同一路径，额外要求 `task_id` 且 `(task_id, asset_id)` 已在
  `task_asset_links`；没有 reservation 就失败，不静默改 direct。
- 插入时快照 reservation/tunnel/revision/expiry；dispatch 前重新校验。CONNECT 前失败
  置 `denied` 或 `failed`，CONNECT 后断流按 `failed`/`unknown`，不自动重试或改路。
- 每次 dial 用新的 `request_id`（`access:<action_id>:<uuid>`），不复用；panel 侧
  proxy access audit 记录 `requester=access:<action_id>`，能和 `postex_actions` 对上。
- 只按 host/scope 校验，不宣称 dial-time IP pin。hostname 必须命中 domain 规则；
  只有 IP literal 才能只靠 CIDR 规则命中。panel 不在本地解析目标 DNS。
- tunnel 只接受 panel 为绑定任务打开的 `proxy` 流，不监听 SOCKS/HTTP 代理端口，
  不接受任意客户端连接。
- **单实例限制**：明文 token 只在执行 preflight 的 panel 实例内存里。当前设计只支持
  单实例 panel 的 task_egress；多实例下取不到 token 就返回 `egress_token_unavailable`。
  要做多实例，必须先设计 sealed token 持久化或 sticky routing，不能静默改 direct。
- P1/P2 不启用；P5 用 `access.task_egress.enabled` 显式开启，默认仍 direct。

---

## 8. 安全模型

### 8.1 授权门禁

每次动作 insert 前和 dispatch 前各检查一次：

```text
G0. global access.enabled?  (C2 还要 c2.enabled? task_egress 还要 access.task_egress.enabled?)
G1. policy_epoch 与当前值一致?
G2. session 存在，status active/idle，attribution confirmed，asset_id 非空?
G3. session.company_id = asset.company_id?
G4. task 存在、未删除、task.company_id = session.company_id?
G5. (task_id, asset_id) 在 task_asset_links 中?
G6. 存在 active company_authorization 覆盖目标 host?
G7. provider/transport healthy?
G8. 审批已满足（或动作不需要审批）?
G9. network_path 出口可用?
    direct → 允许 pinned dial；
    task_egress → active panel-local reservation（worker_runner_id IS NULL）
                  + task/company/tunnel company/revision 一致 + tunnel healthy
                  + reservation.scope 命中 host + 本实例有 token；
    provider → Sliver 自己出站，Suncrow 不做 egress gate。
```

任何一步失败都 fail closed：

- 不执行、不排队、不重试。
- 如果动作已创建，写 `postex_actions.status=denied` + reason。
- 即使动作没有创建，也要写 `audit_events`（`postex.action.denied`）；否则无法解释
  “为什么这次点击没有产生动作”。

`task_egress` 必须同时通过 G6 和 G9：公司授权覆盖目标，且 reservation 的冻结 scope
也覆盖目标；不能只看其中一层。

`task_egress` 的 G9 只做 host/scope 校验：hostname 必须命中 domain 规则，IP literal
才能只靠 CIDR 规则命中；panel 不在本地解析目标 DNS。hostname + 仅 CIDR 的 scope 视为
无法验证，直接拒绝，不能把“tunnel 之后会再校验”当成 panel 侧已通过。

dispatch 还要求动作创建时的 `authorization_id` 仍 active 且覆盖目标；原授权撤销/过期后
不自动切换到另一条授权，动作 `denied`，重新创建并审批。

`probe`/`close`/`kill`（结束会话）不写动作账本，但 `probe` 仍要过全局开关、公司授权
scope 和 target gate；task_egress 的 probe 还必须校验 `task_id` 和 active
panel-local reservation，并要求 `(task_id, asset_id)` 已在 `task_asset_links`。
`close`/`kill` 仍要校验 session 归属和权限。控制面不等于免检。

**授权覆盖**的实现建议：新增 `db.AuthorizationCovers(ctx, companyID, host)`，复用
`parseAuthorizationScope` 的归一化规则：

- `status='active'` 且 `starts_at <= now() < ends_at`。
- `scope_snapshot` 为空：host 必须在 `company_scope` 内。
- `scope_snapshot` 非空：host 必须同时命中 snapshot 和 `company_scope`（交集上界）。
- 域名按精确/子域匹配，CIDR 按解析后的 IP 归属匹配。
- 多条 active 授权都覆盖时，取 `ends_at DESC, id DESC` 的第一条，存 id/ref/ends_at 快照。

### 8.2 风险分级与审批矩阵

| 等级 | 示例 | 人工操作 | AI 操作 |
| --- | --- | --- | --- |
| L1 识别 | `whoami`、`pwd`、`hostname`、`uname -a`、`ver` | 允许，审计 | 允许，审计 |
| L2 枚举 | `ls`、`ps`、`netstat`、`ipconfig`、`tasklist` | 允许，审计 | 允许，审计 |
| L3 读取 | 读配置/日志/源码、下载文件 | 审批 | 审批 |
| L4 变更 | 写文件、上传、改权限、运行脚本 | 审批 + 原因 | 审批 + 原因 |
| L5 高危 | 持久化、凭据读取、横向、删除/加密、关防御 | 默认拒绝；`ApprovePolicy` + 原因 + typed confirmation | 默认拒绝 |

实现建议：

- 复用 `intercept` 的 `allow/ask/deny` 规则，但风险分级独立。
- WebShell 命令保守解析：argv 解析失败/包含管道/重定向/变量替换时，至少升一级。
- 对 C2 task type 做映射，但**最终以命令内容和目标为准**。
- 未知 task type → 默认 L4/L5，不允许自动执行。
- L5 的“允许”必须是显式策略，不是“审批一次就永久允许”。
- 新增 `postex/risk.go` 的 `classifier_version`，规则变更要能追溯到动作。

### 8.3 秘密与脱敏

- WebShell `secret`、Sliver `credential` 全部 sealed JSONB。
- egress reservation token 只在执行 preflight 的 panel 实例内存；动作/审计只存
  reservation_id/tunnel_id，不落库、不进日志/SSE。多实例不共享该 token。
- API 返回 `secret_set` 布尔值，不返回密文。
- 日志/错误/SSE/动作请求中做 secret redaction。
- 轮换 key 走 `db.RotateSecretKey`；轮换 provider 凭据要写 audit。
- 备份加密；恢复后校验 AAD，不能把密文搬到别的列。
- 文件写入内容、cookie、认证头不进 `postex_actions.request`。
- 命令里的 secret 只能“尽力”脱敏；UI 必须提示操作员不要把凭据直接写进命令。

### 8.4 网络与 SSRF

WebShell：

- 只允许 `http`/`https`；拒绝 userinfo 和 query 里的密码/token 键。
- direct：host 必须解析到授权 scope 内；使用 `GateRenderedURL` + `PinnedDialerDirect`。
- task_egress：host 必须同时命中公司授权和 reservation 的冻结 scope；通过
  `TaskEgress.Dial` 出站，按名称校验，不宣称 IP pin。hostname 只按 domain 规则匹配；
  IP literal 才按 CIDR 匹配；不在 panel 本地解析目标 DNS。
- 默认 `tls_mode=verify`；`insecure` 需要 `SystemAdmin` + 指纹记录 + UI 警告。
- 不支持任意 `proxy_url`；P1 固定 direct，task_egress 只能使用服务端解析的
  panel-local reservation，且受 `access.task_egress.enabled` 控制。
- 重定向：每一跳重新 gate；跨 host 重定向不携带 body/secret。

Sliver Provider：

- `endpoint` 只允许 `https`/`grpc+tls` 或本地 unix socket。
- provider allowlist + TLS 校验/证书 pin；不允许任意重定向。
- 凭据不落日志；连接失败只记录 host/port/错误类别。

C2 出站：见 7.6，不宣称 dial-time pin。

### 8.5 产物与终端输出

- 不做 AV 扫描；`postex_artifacts` 一律视为不可信附件。
- 下载响应：`Content-Disposition: attachment`、`X-Content-Type-Options: nosniff`、
  `Content-Security-Policy: sandbox`；能独立 origin 就独立 origin。
- `filename` 来自目标/操作员，必须转义后才能拼进 `Content-Disposition`，防头注入。
- HTML/SVG/JS 不在 panel 同源内联渲染。
- 每个下载写 audit（谁、何时、哪个 artifact、company/session）。
- 终端输出 strip ANSI/OSC/C0 控制字符；xterm 开 safe mode；`<pre>` 只显示文本。
- 单次输出 1 MiB 上限；超出走 artifact。

### 8.6 审批与职责分离

- L4/L5 不能自审批；`requester != approver`。在 decide handler 写入决定前拦截。
- L5 使用 `ApprovePolicy` + 明确原因 + typed confirmation；审批人记录在
  `audit->>'approver'` + `decided_by`。
- 双人审批是未来项，需要独立审批表，不在本设计范围。
- 审批超时默认拒绝；`expires_at` + sweeper。
- 审批卡片显示：目标、公司、授权、命令/动作、风险、原因、requester、
  `network_path`；task_egress 还要显示 reservation/tunnel/scope revision/expiry 和
  “按名称校验”；文件写入显示 hash/size（不显示内容）。
- 审批通过后不自动永久放行；后续同类动作仍按策略。

### 8.7 审计与证据

每个动作至少写：

- `postex_actions`：业务证据（append-only）。
- `audit_events`：生命周期/权限/配置变更、下载、审批。
- `postex_artifacts`：文件/大输出。
- `finding_postex_actions`：报告引用。
- `activity`：任务转录里的 compact 事件。

建议的 audit action 名称：

```text
postex.provider.create / update / disable / sync
postex.connection.create / update / revoke / probe
postex.session.attach / detach / close / kill
postex.action.queued / denied / unknown / resolved
postex.artifact.download
postex.emergency_stop
```

审计字段：

- `actor_type`/`actor_id`
- `company_id`/`task_id`/`asset_id`
- `postex_session_id`/`postex_action_id`/`approval_id`/`risk_tier`
- `network_path`/`egress_reservation_id`/`egress_runner_id`/`egress_scope_revision`
- `action`/`target`
- `before`/`after`（配置变更）
- `request_id`/`remote_addr`

`postex.connection.probe` 也要带 `network_path` 和 egress 快照；probe 不写动作账本，
但必须能从 audit 解释它走了哪条出口、用了哪个 reservation。

### 8.8 生命周期、清理与急停

- **全局开关**：`access.enabled=false`；关闭后所有动作 409/403，pending 置 `denied`。
- **task_egress 开关**：`access.task_egress.enabled=false` 时，撤销相关 panel-local
  reservation、发 `egress_release`、unregister token；queued task_egress 动作 `denied`，
  不自动改 direct。
- **policy epoch**：`settings('access.policy_epoch')`；急停时 +1，
  awaiting_approval/queued/dispatching 动作全部拒绝，对应 pending 置 `denied`。
  同时撤销该任务的 panel-local egress reservation（若存在），向 tunnel 发
  `egress_release`，并从 `localEgressGateway` unregister token。
  `running` 动作不能假装撤销：beacon 任务调用 `CancelBeaconTask`，已投递任务仍可能执行，
  结果按真实终态记录。
- **公司急停**：撤销授权 → 动作立即拒绝；awaiting_approval 也置 `denied`；
  对应 pending 置 `denied`；撤销相关 task_egress reservation、发 `egress_release`、
  unregister token；可选关闭会话。
- **任务归档/删除**：只清理任务关联，不关闭会话（session 属于 connection/provider，
  可被多个任务复用）；该任务的 awaiting_approval/queued 动作和对应 pending 都置
  `timeout`，撤销 task_egress reservation、发 `egress_release` 并 unregister token；
  不静默留活口。
- **授权过期**：动作立即拒绝，对应 pending 置 `denied`，撤销 egress reservation 并
  发 `egress_release`；宽限期后关闭会话（可配置）。
- **panel 重启**：启动时 `RevokeLocalReservations` 撤销所有 `worker_runner_id IS NULL`
  的 active reservation 并清空 `localEgressGateway`；queued task_egress 动作在 dispatch
  时 `denied/egress_token_unavailable`，不自动改 direct，要求重新 preflight。
- **演练结束**：关闭会话 → 清理 artifact → 保留审计摘要。没有 listener/payload 清理，
  因为本设计不管理它们。
- **保留策略**：动作元数据默认 180 天；输出/artifact 默认 30 天；按公司/任务可配。
- **未归属会话的强制关闭**：走 `SystemAdmin` 的 force-close + audit，不写 `postex_actions`。

### 8.9 RBAC 与资源归属

当前 Suncrow 只有 `admin/operator`：

- `operator`：查看/操作授权范围内的会话，批准 L3/L4。
- `admin`：配置 provider、TLS insecure、`transport=task_egress`、批准 L5、unknown
  对账、强制 kill。
- 资源归属按 `company_id`；后续再做公司级 RBAC。

不要用 `Operate` 一把梭：能跑扫描不等于能操作 C2。后续新增
`AccessRead`/`AccessWrite`/`C2Admin` 三个位。

### 8.10 威胁模型

| 威胁 | 攻击路径 | 控制 |
| --- | --- | --- |
| 操作员账号被盗 | 直接操作 WebShell/Sliver | 短会话、L5 强确认、IP 限制、审计告警 |
| Prompt injection | 目标输出诱导 AI 执行高危命令 | untrusted boundary、只读默认、L3+ 审批、工具最小化 |
| 伪造 session/结果 | 恶意 provider 返回伪造会话 | provider allowlist、TLS pin、独立凭据、本地审批 |
| WebShell 密码泄露 | DB/日志/备份/错误信息 | sealed secret、脱敏、日志审计 |
| SSRF | 恶意 URL/重定向 | scheme/host 校验、target gate、pinned dialer、禁止任意代理 |
| 跨任务执行 | 用 A 任务的 task_id 打 B 资产 | `task_asset_links` 成员校验、session/task 公司一致 |
| 跨公司执行 | 资产/任务/provider 公司不一致 | 三处 company_id 必须一致，任何不一致 fail closed |
| 无 scope 的 conversation 绕过 | 只带 conversation_id 执行 | 直接禁止；action 必须有 task_id |
| 自审批 | requester 批准自己的 L4/L5 | decide handler 在写入前比较 requester/approver |
| 审批行被删导致动作卡死 | conversation/任务级联删除 pending | reconciler 把 `approval_id IS NULL` 的 awaiting 动作置 timeout |
| 证据被删 | 删 session/任务级联 | append-only、RESTRICT、软删除、快照 |
| 不可信产物 | 下载 HTML/SVG/恶意文件 | 附件响应、独立 origin、CSP sandbox、无内联渲染 |

---

## 9. UI / UX

### 9.1 菜单组与路由

侧边栏在 `Runtime` 之后、`Internal proxy` 之前插入独立分组 **Access**，不是 Runtime
的子项。分组顺序按 `sidebarItems` 数组，`id` 只做标识。

```text
Access                         access.enabled
  ├── Overview     /access                 View
  ├── WebShell     /access/webshell       Operate
  ├── C2           /access/c2             Operate, c2.enabled
  └── C2 Providers /access/providers      SystemAdmin
```

规则：

- `access.enabled=false` 时隐藏整个 Access 分组；System Settings 增一张
  “Access Plane” 卡片负责启用。不要显示死菜单。
- `c2.enabled=false` 时隐藏 C2；C2 Providers 仍对 SystemAdmin 可见，便于先配置再开启。
- 全局 company switcher 是硬过滤；切公司后重置 Access 过滤和选中会话，避免跨公司上下文。
- 任务/资产/公司详情不新增侧边栏项，用嵌入 tab/区块。
- 菜单计数需要扩展 `NavSubItem`：`count?: number`、`tone?: "warning"|"danger"`。
  Overview 显示待审批数，C2 显示 degraded provider 数；不要只用颜色表达。
- 图标建议：Overview `Crosshair`、WebShell `SquareTerminal`、C2 `RadioTower`、
  C2 Providers `ServerCog`。

路由表：

| 路由 | 页面 | 权限 | 可见性 |
| --- | --- | --- | --- |
| `/access` | Overview | `View` | `access.enabled` |
| `/access/webshell` | WebShell 连接与会话 | `Operate` | `access.enabled` |
| `/access/webshell/detail?id=` | WebShell 会话详情 | `Operate` | `access.enabled` |
| `/access/c2` | C2 会话 | `Operate` | `c2.enabled` |
| `/access/c2/detail?id=` | C2 会话详情 | `Operate` | `c2.enabled` |
| `/access/providers` | C2 Provider | `SystemAdmin` | `access.enabled` |
| `/access/providers/detail?id=` | Provider 详情 | `SystemAdmin` | `access.enabled` |

详情页用 `?id=`，与现有 `/function/tasks/detail?id=`、`/function/companies/detail?id=`
保持一致。过滤条件放 URL query：`kind/status/company/task/asset/risk/owner/provider/q/page`，
使用现有 `useQueryState`，保证可刷新、可分享。

深链：

- 任务详情：`/function/tasks/detail?id=...&tab=access&session=...`
- 资产/公司：`/access?asset=...`、`/access?company=...`
- 审批：`/system/intercept/approvals?tool=access_exec&action=...`
- Finding 证据：从 action 跳到 finding 详情，反向链接回 `action_id`。

**不要**再新增一个 `Sessions` tab；现有的 `Sessions` 是 main/worker 会话段。
**不要**做 Listeners/Payloads 页面。

### 9.2 全局布局

- 统一用 `PageHeader`：标题、描述、右侧 actions、可选 tabs；详情页用 `density="compact"`。
- 列表页结构：`PageHeader → AccessPostureBanner → KPI 卡片 → 过滤栏 → Card(DataTable) → 分页`。
- 详情页结构：面包屑 → `AccessSessionHeader` → `AccessContextBar` → Tabs → 内容。
- 顶部常驻上下文：公司、授权窗口、任务、资产、`network_path`。任何页面都不能只显示
  session id。
- 全局公告条 `AccessPostureBanner` 只在有异常时出现：无 active 授权、未归属会话、
  provider degraded、L5 待审批、task_egress 不可用。可关闭，但刷新后重新计算。
- 危险操作统一用 `AlertDialog`：L4/L5、kill、revoke、删除连接。L5 必须 typed
  confirmation + 原因输入。
- 所有空态用 `Empty`：图标 + 一句原因 + 一个下一步按钮；不要只显示“暂无数据”。

### 9.3 页面设计

**Access Overview**

```text
PageHeader (Refresh / New WebShell connection)
AccessPostureBanner
KPI: Active sessions | Pending approvals | Degraded providers | Unattributed sessions
FilterBar: kind/status/company/task/asset/risk/owner/search
Card > DataTable
  Target | Kind | Company | Asset | Status | Network | Risk | Last seen | Pending | Owner
```

- 行点击进入对应 session detail；行尾只放 Open、Attach asset、Close 等低频操作。
- `Network` 列显示 `direct`/`task_egress`/`provider`，不把 egress 细节塞进表格。
- 默认排序：待审批 > degraded > 最后活动倒序。

**WebShell**

两栏布局：左侧连接列表，右侧选中连接/会话。

```text
左栏 320px
  Search + status/company filter
  Connection list item:
    name | URL host | asset | status dot | transport | last used
  New connection

右栏
  Connection header: name/url host/status/transport/company/asset
  Actions: Probe / Edit / Revoke
  Tabs: Console / Files / History / Evidence / Settings
```

- 连接表单：URL、shell_type、auth_param、cmd_param、密码（只写）、编码、OS、TLS、
  资产、transport。`secret_set` 只显示“已设置”，不回显。
- `transport=task_egress` 只有 SystemAdmin 能设置；普通 operator 只读显示。
- Console 顶部：当前任务选择器 + `AccessContextBar`；没有任务时 Console 禁用，不默认
  选一个任务。
- Files：路径面包屑 + 列表 + 上传/下载/删除；每个操作显示风险等级。
- Settings：连接配置只读摘要；编辑走 dialog，保存后提示需要重新 probe。

**C2**

```text
PageHeader (Refresh / Sync all)
Provider strip: name | health | version | last sync | error
FilterBar: provider/kind/status/company/asset/search
Card > DataTable
  Host | User | Kind | Provider | Listener | Status | Last seen | Sleep | Asset | Risk
```

- beacon 是默认行：Badge 显示 `beacon`，打开 Tasks，Header 显示 sleep/jitter、last check-in、
  next poll；不伪装成实时 Console。
- interactive 行打开 Console，仅作补充；没有 active session 时不显示 Console。
- 未归属会话在 Asset 列显示“确认资产”，点击打开 attach dialog。
- 不显示 Listeners/Payloads 任何入口。

**C2 Providers**

- 表格/卡片：name、company、endpoint、TLS mode、version、health、last sync、last error。
- 操作：Test、Sync、Edit、Disable；`endpoint` 和 mTLS 凭据只写不回显。
- 详情抽屉：证书指纹、credential_set、session 数、最近同步/错误；不显示私钥。

**Session Detail**

- Header：目标、公司、资产、授权、状态、owner、`connection.transport`。
- Tabs：Tasks（C2 beacon 默认）、Console（C2 interactive）、Files、History、Evidence、Settings。
- Console 顶部固定 `AccessContextBar`：task、asset、授权、network_path、
  task_egress reservation/tunnel/revision/expiry。
- History：action 时间线，支持按 status/risk/action 过滤；unknown 行动作只显示
  “Resolve”，不显示“Retry”。
- Evidence：artifact 列表、hash、size、finding 引用、下载审计提示。

**Approvals**

- 复用现有 `/system/intercept/approvals`，不新建页面。
- `tool_name` 以 `access_` 开头时渲染 Access 卡片：company/asset/task、授权窗口、
  风险、命令摘要、requester、network_path/tunnel/reservation、文件 hash/size。
- L5 卡片显示 `ApprovePolicy` 要求和 typed confirmation；requester 看不到自己的批准按钮。
- 批准/拒绝后就地刷新 action 状态；提供“Open session”深链。

**任务 / 资产 / 公司**

- 任务详情 Tabs 增加 `Access`，放在 `Remote egress` 之后、`Interception approval` 之前。
  内容：会话数、动作数、待审批、最近 action、Open console、Add to finding。
- 资产详情增加 Access 区块：该资产上的 session、最近动作、未归属提示。
- 公司详情增加 Access 区块：授权窗口、活跃 session、待审批、degraded provider。
- Dashboard 增加 Access 卡片：Active sessions、Pending approvals、Degraded providers。

### 9.4 组件清单

优先复用现有组件，不引入新 UI 框架。

| 组件 | 用途 | 来源 |
| --- | --- | --- |
| `PageHeader` | 页面标题/动作/Tabs | 现有 |
| `StatCard` | Overview KPI | 现有 |
| `DataTable` + `TablePagination` | 会话/动作/Provider 列表 | 现有 |
| `StatusBadge` | session/action/provider 状态 | 现有 |
| `Tabs` / `Sheet` / `AlertDialog` | 详情分区、移动端详情、危险确认 | 现有 |
| `Alert` / `Empty` / `Skeleton` | 错误、空态、加载 | 现有 |
| `RequirePermission` | 前端隐藏/禁用 | 现有 |
| `AccessPostureBanner` | 全局异常提示 | 新增 |
| `AccessSessionHeader` | 目标/公司/资产/状态/动作 | 新增 |
| `AccessContextBar` | task/asset/auth/network_path/egress | 新增 |
| `AccessRiskBadge` | L1–L5 | 新增 |
| `AccessNetworkPathBadge` | direct/task_egress/provider | 新增 |
| `AccessActionComposer` | 命令/文件动作输入、风险预览、提交 | 新增 |
| `AccessActionTimeline` | 动作历史、unknown 对账 | 新增 |
| `AccessApprovalCard` | 审批卡片 | 新增，包装现有审批 |
| `AccessConnectionDialog` | WebShell 连接编辑/探活 | 新增 |
| `AccessProviderDialog` | C2 Provider 编辑/同步 | 新增 |
| `AccessFileBrowser` | 文件列表/上传/下载 | 新增 |
| `AccessEvidencePanel` | artifact/finding 证据 | 新增 |
| `AccessEmptyState` | 页面级空态 | 新增 |

### 9.5 关键交互

**执行命令**

```text
选择任务 → 输入命令 → 风险预览（L1-L5）
  → 提交（Idempotency-Key）→ 202 + action_id
  → 卡片内显示 queued/awaiting_approval/running
  → 审批通过后 SSE/轮询更新
  → 输出 preview；超限显示 artifact
```

- 提交按钮在 L3+ 显示“需要审批”，L5 显示“默认拒绝”；不是提交后才提示。
- 不在 HTTP 请求里等待执行结果；AI 用 `WaitAction`，UI 用 SSE/轮询。
- WebShell 同一 session 串行；遇到锁时显示“等待当前命令完成”，不重复提交。

**Probe**

- direct：直接 probe；task_egress：先要求选任务、资产已入 `task_asset_links`、reservation
  可用，再 probe。
- 没有 reservation / token 不在本实例 / 开关关闭：按钮禁用 + 原因 tooltip；
  不提供“改用 direct”的快捷按钮。

**Attach / Detach**

- Attach：显示自动建议 asset（IP/hostname），操作员确认后写
  `attribution_status=confirmed`；不自动确认。
- Detach：AlertDialog 说明“历史动作快照不变，新动作将拒绝”；确认后清空 asset。

**Unknown 对账**

- 只对 `ApprovePolicy` 显示 Resolve；必须填 note，选择 success/failed；不提供 Retry。
- 解决后写 audit，时间线保留 unknown 历史。

**Close / Kill**

- Close：普通确认；Kill：SystemAdmin + typed confirmation + 原因。
- 两者都不写 `postex_actions`，但必须写 audit 并刷新 session 状态。

**Add to finding**

- 选择 finding、role（primary/supporting/counter）、note；生成
  `finding_postex_actions` 引用；不复制输出正文。

**过滤与深链**

- 所有过滤写 URL；刷新/分享保持。
- 切换公司重置过滤和选中项；已打开 session 不属于新公司时回到列表并提示。
- `Cmd/Ctrl+K` 搜索页面和最近 session；不索引 secret/命令输出。

**键盘**

- `Cmd/Ctrl+Enter` 提交当前动作；`Esc` 关闭 dialog/sheet；`?` 打开快捷键帮助。
- 焦点顺序：过滤 → 列表 → 详情 → 操作；dialog 必须 focus trap。

### 9.6 状态与空态

| 状态 | UI | 下一步 |
| --- | --- | --- |
| 无 active 授权 | 顶部 Alert + “只读历史” | 打开公司授权 |
| 未归属 session | Asset 列显示“确认资产” | Attach asset |
| Provider degraded | Banner + 红色 health | Test/Sync；禁用新动作 |
| 无连接/无 session | `AccessEmptyState` | New connection / Sync |
| task_egress 关闭 | Banner + 禁用 Probe/Console | 联系 SystemAdmin 开启 |
| task_egress 无 reservation | 禁用 + 说明 | 先做任务 execution preflight |
| token 不在本实例 | 禁用 + “单实例限制” | 换到 preflight 实例或重新 preflight |
| revision 变化 | action `denied/egress_revision_changed` | 重新发起动作 |
| Action unknown | 黄色 badge + “可能已执行” | Resolve（ApprovePolicy） |
| 输出截断 | `truncated=true` + artifact | 下载 artifact |
| 无权限 | 按钮隐藏/禁用 + tooltip | 联系管理员 |
| 加载中 | Skeleton 行/卡片 | 不闪空态 |
| 请求失败 | 保留旧数据 + inline Alert | Retry |

### 9.7 响应式与可访问性

- `>=1280px`：侧边栏展开；WebShell 两栏；表格完整列。
- `768–1279px`：侧边栏收起；左栏缩到 280px；表格允许横向滚动。
- `<768px`：列表/详情堆叠；详情用全屏 `Sheet`；Console 全屏；过滤器进 Sheet。
- 颜色不能是唯一信息：风险、状态、network_path 都带文字/图标。
- 所有图标按钮有 `aria-label` + tooltip；危险按钮必须有文字。
- 终端输出 strip ANSI/OSC/C0；xterm safe mode；不把输出当 HTML。
- 所有文案走 `t()`，新增 `access.*` 翻译 key；不硬编码中文/英文。

### 9.8 设计语言与权限

- 复用 Suncrow 暗色/金色品牌、`bg-card`/`border`/`text-muted-foreground` 和现有组件。
- 风险色：L1 中性、L2 蓝、L3 琥珀、L4 橙、L5 红；同时显示 Lx 文本。
- 状态色：online 绿、idle 蓝、offline 灰、stale 琥珀、closing 橙、closed/killed 灰/红、
  unverified 灰、revoked 红。
- network_path：direct 蓝、task_egress 紫、provider 青；始终带文字。
- 权限矩阵：

| UI 操作 | 权限 |
| --- | --- |
| 查看 Overview / session / action | `View` |
| WebShell Probe / Console / 文件读 / 正常关闭 | `Operate` |
| C2 Console / 文件 / 任务 | `Operate` |
| 批准 L3/L4 | `ApproveTask` |
| 批准 L5 / unknown 对账 / 策略变更 | `ApprovePolicy` |
| C2 Provider / TLS insecure / `transport=task_egress` / 强制 kill | `SystemAdmin` |

前端隐藏不是授权；服务端仍按 8.1 再校验一次。

---

## 10. 实施路线

> 估算按 1 名后端 + 1 名前端 + 0.5 名测试/安全评审；实际以团队为准。

| 阶段 | 范围 | 退出标准 | 估算 |
| --- | --- | --- | --- |
| P0 | 执行模型与边界、0058 迁移、能力接口、开关/权限、威胁模型 | 空库/旧库迁移可执行；接口单测通过 | 1 周 |
| P1 | WebShell panel-direct：连接 CRUD、secret、探活、exec、账本、audit、最小 Console | PHP/ASPX 容器可执行；target gate 生效；secret 不出 API | 2 周 |
| P2 | WebShell 文件、artifact、异步审批、SSE、activity/finding、任务/资产 Access UI | 文件读写在 L4 审批后执行；动作可进报告 | 2–3 周 |
| P3 | Agent 工具、风险分级、自审批拦截、脱敏、终端安全、unknown 对账 | AI 只传 session id；L3+ 审批；无 secret 泄露 | 2 周 |
| P4 | Sliver adapter：provider 配置、beacon 同步/任务/轮询/取消、interactive 补充、文件、C2 UI | 实验室可列 beacon、执行 whoami、取回结果、取消 | 2–3 周 |
| P5 | 多实例、清理/保留、HA、压测 | 跨实例 SSE/队列正常；急停可用；压测达标 | 2–3 周 |

### 10.1 P1 最小闭环

只做“能安全地用”：

- 连接表 + sealed secret。
- 探活 + OS/编码。
- exec（只允许 L1/L2；L3+ 在 P2 审批接入前一律拒绝）。
- 目标门禁 + 资源 ACL + task_asset_links。
- 动作账本 + audit。
- 最小 Console UI。

不做文件、AI 工具、C2、listener/payload。

### 10.2 P2 安全闭环

- 文件 list/read/write/delete/upload/download（含分块）。
- artifact + hash。
- 异步审批 + expires_at + reconciler。
- SSE + activity。
- finding 关联。
- 任务/资产 Access UI。

### 10.3 P3 AI 闭环

- `access_*` 工具。
- 风险分级 + 审批。
- 自审批拦截 / L5 强确认。
- 脱敏/终端安全。
- unknown 对账 UI。

### 10.4 P4 Sliver 闭环

- Provider 配置 + 健康检查。
- 同步 beacon 为主，interactive 为辅。
- beacon：`EnqueueTask` → `PollTask` → 结果/artifact → 取消/对账。
- interactive：`ExecInteractive` 仅作补充。
- 文件上传/下载。
- C2 UI（beacon 默认打开 Tasks）。

### 10.5 P5 运营化

- 多实例 SSE/队列/lease。
- WebShell `task_egress`（内网代理 panel-local reservation）可选接入；默认 direct；
  只在单实例 panel 启用。多实例需要 sealed token 或 sticky routing，单独立项。
- 急停/清理向导。
- 保留/归档。
- 动作账本按月分区/归档。
- 指标/告警。

---

## 11. 测试与验收

### 11.1 单元测试

- WebShell 命令构造：Linux/Windows、路径引号、base64、分块。
- OS/encoding 探测：UTF-8/GBK/GB18030、Windows/POSIX。
- 风险分级：`whoami` L1、`ls` L2、`cat /etc/passwd` L3、`rm -rf` L5、未知命令 L4。
- Secret 脱敏：API/日志/动作 request 不含密码/cookie。
- 授权门禁：无授权、过期、越 scope、provider degraded、unattributed、资产/任务公司不一致。
- 状态机：awaiting_approval→queued→dispatching→unknown、审批超时、cancel。
- beacon 调度：enqueue 后释放 worker、`next_poll_at` 不忙轮询、重复轮询结果只终态一次、
  `CancelBeaconTask` 不假设已投递任务一定停止。
- Idempotency：同 key 同 payload 返回同一 action；同 key 不同 payload 拒绝。
- 网络路径推导：WebShell direct/task_egress、Sliver provider；请求体不能注入
  `network_path`/`proxy_url`；task_egress 缺 reservation 时拒绝。
- task_egress binding：只接受 panel-local、同公司/同任务、revision 一致的 reservation；
  remote-worker、过期、token 不在本实例、transport 已变化都拒绝。
- task_egress scope：hostname 只命中 domain 规则，IP literal 才命中 CIDR；hostname +
  CIDR-only 必须拒绝，不能在 panel 本地 DNS 解析。
- task_egress probe 要求 `task_asset_links` 已包含资产；direct probe 不要求。
- 资产合并：外键改写 + `asset_label_snapshot` 保留。

### 11.2 集成测试（PG）

- 迁移幂等；旧库升级；索引/约束。
- `company_authorizations` 窗口边界 + `scope_snapshot` 空/非空语义。
- dispatcher `SKIP LOCKED` 并发；lease 过期 → unknown。
- 审批决定跨实例 → action queued（DB reconciler，不依赖内存）。
- pending 行被删除 → awaiting 动作 timeout。
- 任务删除 → action 保留 + `task_name_snapshot`；awaiting 动作和对应 pending 都 timeout。
- 资产合并 → `webshell_connections`/`postex_sessions`/`postex_actions`/`audit_events`
  的 asset_id 重写。
- 会话软删除 → 账本/产物仍可读。
- `RotateSecretKey` 覆盖两个 JSONB secret 列。
- task_egress 只接受 panel-local reservation；remote-worker reservation 被拒绝。
- reservation 过期/撤销/重建/revision 变化 → dispatch 前 denied；已建立的流断开 →
  failed/unknown；旧 action 不复用新 reservation。
- task_egress 的 Access scope 与 reservation scope 取交集；快照写入动作和 audit。
- connection 的 transport/url/tls/asset 变更 → active session 关闭，未执行动作 denied。
- reservation 授权撤销后，即使另一条授权覆盖，旧 action 仍 denied（不漂移 authorization_id）。
- beacon 长 sleep/jitter 不误判 unknown；超时先向 provider 对账，确认任务不存在后才置 unknown。
- beacon 结果晚到、页面已关闭或 SSE 断线，仍能按 `external_task_id` 写回原 action。

### 11.3 端到端测试

- 本地 PHP WebShell 容器：exec/list/read/write/delete/upload/download。
- ASPX/GBK 测试页：编码和 OS 探测。
- panel-local tunnel + WebShell：task_egress probe/exec；panel 重启后旧 reservation
  不可用；第二个 panel 实例取不到 token 时 `egress_token_unavailable`。
- Sliver 实验室：beacon 列取、whoami、轮询、download、cancel；interactive 作为补充路径；
  不测 listener/payload 管理。
- 权限测试：operator 不能改 provider；AI 不能传 URL/密码/task_id；L5 默认拒绝。

### 11.4 安全测试

- SSRF：`http://127.0.0.1`、`file://`、重定向到内网、DNS rebinding、代理绕过。
- task_egress：伪造 `proxy_url`、跨任务复用 reservation、scope 外目标、无 reservation
  直连回退、跨公司 reservation、revision race、把“按名称校验”误报成 IP pin。
- task_egress 多实例：token 不在本实例时不能路由到有 token 的实例后静默成功，也不能
  改 direct；必须显式 `denied`。
- 路径穿越：`../../etc/passwd`、Windows ADS、符号链接。
- 跨任务：A 的 task_id 打 B 资产；A 的 session 配 B 的 task。
- 跨公司：asset.company_id/task.company_id/provider.company_id 不一致。
- 无 scope：只带 conversation_id 的动作必须被拒绝。
- 秘密泄露：API 响应、SSE、日志、错误、artifact 元数据、egress reservation token。
- 并发：同一连接两条命令交错；同一 action 重复提交。
- XSS：artifact 下载 HTML/SVG；终端输出 ANSI/OSC 注入。
- 自审批：requester 尝试批准自己的 L4/L5。
- 审批行删除：动作不能永远卡在 awaiting_approval。

### 11.5 验收清单

- [ ] 没有 active 授权时，任何动作都返回 deny。
- [ ] 没有 task_id 或资产不在 `task_asset_links` 时，任何动作都返回 deny。
- [ ] AI 工具只接受 session/action id，task_id 由 run 上下文注入。
- [ ] L3+ 动作都有 `intercept_pending` 记录；L5 默认拒绝。
- [ ] 每个动作都有 `postex_actions` 行和 audit 行。
- [ ] WebShell secret 不出现在任何 API/日志/动作请求中。
- [ ] WebShell 请求经过 target gate，重定向/DNS rebinding 被拦截。
- [ ] task_egress 无 panel-local reservation 时返回 deny，不静默改 direct。
- [ ] task_egress 动作带 reservation/tunnel/scope 快照，UI 明确“按名称校验”。
- [ ] task_egress 功能开关默认关闭；关闭时连接配置和 probe/action 都被拒绝。
- [ ] task_egress revision/transport/授权变化后旧动作 denied，不复用新 scope。
- [ ] task_egress 只在单实例 panel 启用；跨实例 token 不可用时明确拒绝。
- [ ] 崩溃/响应丢失的动作进入 `unknown`，不自动重试。
- [ ] 任务删除/资产合并后，历史动作仍能显示公司/资产/任务快照。
- [ ] 未归属 C2 会话不能执行动作。
- [ ] 报告能引用“命令 + 输出 + 哈希 + 审批人”。

---

## 12. 风险与开放问题

| 问题 | 现状/风险 | 建议 |
| --- | --- | --- |
| Provider 多租户 | 只支持 company-scoped provider | 共享 provider 单独立项；先做凭据隔离和审计模型 |
| Session ID 可枚举 | BIGSERIAL 暴露数量/顺序 | 需要时加 `public_id UUID`，不改内部主键 |
| WebShell 会话粒度 | 一连接一 active 会话 | 关闭后可新建；动作带 task 快照 |
| L5 强确认 | 单管理员可能误操作 | P3 做 requester != approver；P5 再评估双人/双因素 |
| 数据保留 | 输出可能含敏感数据 | 默认 30 天 artifact / 180 天元数据，按公司配置 |
| Sliver 许可证 | GPLv3 | 只走 gRPC 协议；若生成 stub 也不能链接，则拆独立 adapter 进程，分发前法务复核 |
| C2 出站控制 | Suncrow 不在 dial 路径 | 明确限制；强控制靠受控 egress/网络层 |
| task_egress 依赖 | 需要任务 preflight + panel-local reservation + 新鲜 tunnel reachability | 没有 reservation 直接拒绝；默认 direct；不是通用代理 |
| task_egress 多实例 | 明文 token 只在 preflight 实例内存 | P5 只支持单实例；多实例需 sealed token 或 sticky routing，单独立项 |
| 多操作员并发 | 同一会话互相打断 | 会话级 advisory lock + UI 提示 |
| 任务删除 | 动作的 task_id 会置空 | 保留 task_name_snapshot；awaiting 动作 timeout；会话不关闭 |
| 动作账本增长 | 每条命令一行，长期很大 | 按月分区/归档；preview 16 KiB，完整输出进 artifact |
| unknown 积压 | 崩溃/超时需要人工对账 | unknown badge + 告警 + 定期清理 SLA |
| 无 AV 扫描 | 下载文件可能带恶意内容 | 一律附件 + 独立 origin；需要时再接扫描器 |
| artifact 存储 | 大文件/敏感输出 | hash 命名、保留策略、GC 只标记不删行 |

---

## 13. 代码落点

| 文件/目录 | 内容 |
| --- | --- |
| `db/migrations/0058_postex_plane.sql` | 表、索引、约束、审批/审计扩展、触发器、资产合并函数重建 |
| `db/postex_sessions.go` | 会话 CRUD、归属、状态机、同步 upsert |
| `db/postex_actions.go` | 动作账本、幂等、队列 claim/lease、unknown 对账 |
| `db/postex_artifacts.go` | 产物登记、GC、下载查询 |
| `db/tasks.go` | 任务删除时结算 postex awaiting/queued 动作与对应 pending；拒绝/处理 in-flight；释放 egress |
| `db/webshell_connections.go` | 连接 CRUD、secret 读写 |
| `db/c2_sliver.go` | Provider 存储 |
| `db/access_authorization.go` | `AuthorizationCovers`（空 snapshot → company_scope；非空 → 交集） |
| `db/task_execution.go` | `ValidateLocalEgressToken` 加 task/company/tunnel-company/revision 一致性校验 |
| `db/company_authorizations.go` | `AuthorizationScope.AllowsHost`（复用 `ProxyScopeAllowsTarget`） |
| `postex/service.go` | 编排、授权、审批、入队 |
| `postex/dispatcher.go` | claim、lease、执行、unknown |
| `postex/egress.go` | `EgressBinding`/`TaskEgress` 接口与 scope 校验，不持有 token |
| `server/access_egress.go` | TaskEgress 实现：local token、ValidateLocalEgressToken、Acquire/Release、dialTaskTunnel |
| `server/local_egress.go` | token 按 task+reservation 查询；撤销时 unregister |
| `postex/approval.go` | `OnApprovalResolved`、reconciler、超时 sweeper、幂等 |
| `postex/risk.go` | L1–L5 分类 |
| `postex/webshell.go` | WebShell transport |
| `postex/target.go` | session→asset→target gate bridge |
| `postex/redact.go` | secret/输出脱敏、终端 sanitize |
| `postex/c2.go` | 窄能力接口 |
| `postex/sliver.go` | Sliver adapter |
| `intercept/approval_request.go` | 非阻塞 `Request`（创建 pending + expires_at） |
| `server/postex_api.go` | `/api/access/*` |
| `server/webshell_api.go` | `/api/webshell/*` |
| `server/c2_api.go` | `/api/c2/providers/*` |
| `server/intercept.go` | 自审批拦截 + `OnApprovalResolved` 钩子 |
| `agent/access_tools.go` | Agent 工具 |
| `agent/toolcatalog.go` | 种子/默认绑定 |
| `web/src/app/(main)/access/...` | Overview/WebShell/C2/Providers 页面 |
| `web/src/app/(main)/access/_components/...` | Access 专用组件（9.4） |
| `web/src/app/(main)/function/tasks/detail/_tabs/access-tab.tsx` | 任务详情 Access tab |
| `web/src/app/(main)/function/companies/detail/page.tsx` | 公司详情 Access 区块 |
| `web/src/navigation/sidebar/sidebar-items.ts` | Access 菜单组、count/tone |
| `web/src/lib/api.ts` / `web/src/lib/types.ts` | Access API client 与类型 |
| `web/src/i18n/...` | `access.*` 文案 |

---

## 14. 附录

### 14.1 Suncrow 代码锚点

- 架构：`docs/ARCHITECTURE.md`
- 远程 Agent：`docs/remote-agent.md`、`docs/remote-agent-status.md`
- 秘密：`db/secrets.go`
- 权限：`server/perm/perm.go`
- 路由：`server/routes.go`、`server/server.go`
- 审批：`intercept/`、`db/intercept.go`、`db/intercept_detail.go`
- 目标门禁：`intercept/target_gate.go`、`intercept/target_dial.go`
- Egress：`server/local_egress.go`、`server/egress_connector.go`、
  `db/task_execution.go`、`db/migrations/0047_egress_reservations.sql`
- 证据：`evidence/store.go`、`db/finding_traffic.go`
- 工具：`agent/tools.go`、`agent/tools_insert.go`、`agent/toolcatalog.go`
- HTTP 工具安全写法：`server/customtool.go`
- 资产合并：`db/migrations/0057_asset_canonical_key.sql`
- 任务删除：`db/tasks.go`
- SSE 广播：`server/broadcast.go`

### 14.2 WebShell 请求示例

```text
POST https://target.example/shell.php
Content-Type: application/x-www-form-urlencoded
Cookie: PHPSESSID=...

pass=<password>&cmd=whoami
```

### 14.3 0058 迁移检查清单

- [ ] 所有表/索引/约束在空库可执行。
- [ ] 旧库升级可重复执行（`IF NOT EXISTS`/`ADD COLUMN IF NOT EXISTS`）。
- [ ] `intercept_pending.expires_at` 已加，索引已建。
- [ ] `audit_events` 的 asset/session/action/approval/risk_tier/network_path/egress 列已加
      （含 `egress_scope_revision`）。
- [ ] `webshell_connections.transport` 已加，默认 `direct`，只允许 direct/task_egress。
- [ ] `postex_actions.network_path` 和 `egress_*` 快照列已加；task_egress 的非空约束、
      索引、`task_id IS NOT NULL` 约束已建；不建指向 reservation/runner 的 FK。
- [ ] `access.enabled=false`、`access.task_egress.enabled=false`、`c2.enabled=false`、
      `access.policy_epoch=0` 已写入 settings。
- [ ] `ValidateLocalEgressToken` 已加 task/company/tunnel-company/revision 一致性校验；
      `AuthorizationScope.AllowsHost` 已接线。
- [ ] `postex_actions` 的 task_egress 快照包含 reservation/tunnel/revision/expiry；
      dispatch 校验 revision/transport/授权不漂移。
- [ ] task_egress 只支持单实例 panel；多实例 token 缺失时返回 `egress_token_unavailable`。
- [ ] `suncrow_merge_duplicate_assets()` 已重建，包含四张表的 `asset_id` 重写
      （含 `audit_events`）。
- [ ] `postex_actions` 的 append-only/软删除策略已写进代码评审。
- [ ] `secretColumn` 注册了 `webshell_connections.secret`（JSONB）和
      `c2_providers.credential`（JSONB）。
- [ ] 四张表的 `updated_at` 触发器已建。
- [ ] `intercept_pending` 的 postex 行不写 `target_key`。
- [ ] 审批 reconciler / timeout sweeper 已接进 dispatcher 或独立 goroutine。
- [ ] 资产/任务/provider 公司一致性校验有集成测试。
- [ ] 迁移回滚策略（fix forward）已确认。
