# 远程执行节点（Agent）设计

状态：设计稿 v1.1（可实施契约）。更新：2026-12-06。本文统一描述单租户、
多公司、多网段场景下的远程执行能力。

本文中的代码标识保持英文；业务术语使用中文。文中“公司”指资产图里已有的
`companies` 行，不引入“子公司”实体。

## 0. 范围与非目标

### 0.1 范围

- 一套 Suncrow 控制面，单租户，内部团队使用。
- 多个目标公司，每个公司可以有一个或多个内网网段。
- 任务（task）是唯一工作单元，不引入项目（project）或评估（engagement）。
- 操作员可以手动把 agent 放进目标公司网络，用于建立执行点。
- agent 只出站连接控制面，不开入站编排端口。
- agent 同时支持 Linux 和 Windows；平台差异不改变 link 协议、任务模型和 scope 语义。

### 0.2 非目标

- 多租户 SaaS、计费、自助注册。
- 把 Web 控制台暴露到公网的内网穿透。
- 通用 C2 / implant 框架。
- 自动跨 agent 迁移任务。
- 默认提供 agent 上的任意交互式 shell。
- 独立的“子公司”“网段”“项目”数据模型。

## 1. 背景与现状差距

Suncrow 现有的执行链是“面板拨 runner”：

- 单一 runner 地址：`SUNCROW_RUNNER_URL` 在启动时读取一次
  （`cmd/suncrow/main.go:275`、`sandbox/types.go:117`）。
- 面板通过 HTTP 直接调用 runner 的 `:8789`
  （`sandbox/client.go`），runner 必须对面板可达。
- 面板和 runner 默认共享 `./data/tasks`
  （`docker-compose.yml:131`），远端部署后文件管理、上传、截图会失效。
- 录制代理在面板侧，sandbox worker 只走 egress proxy；
  远端执行点的 HTTP 流量不会进入现有录制链路。
- scope 随每次 exec 下发，由 runner 侧 egress proxy 执行
  （`agent/sandbox.go:126`、`sandbox/policy.go:311`），这部分设计是正确的，应保留。

因此，远程执行不是“加一个隧道”就结束，而是要把执行点、证据、工作区、身份和
调度一起补齐。

## 2. 需求

### 2.1 功能需求

1. 操作员可以为一个公司创建一个 agent，并手动部署到该公司网络。
2. agent 只出站连接控制面，不需要在目标网络开放入站端口。
3. 每个 agent 有独立身份，可批准、排水、吊销，不使用全局共享密钥。
4. 任务只能调度到同公司的在线 agent，并在启动后粘住该 agent。
5. 一个公司可以有多个 agent，用标签区分办公网、工厂网、云上 VPC 等。
6. scope 在执行点强制，agent 不能扩大 scope。
7. 证据在流量发生地采集，面板只接收可校验的对象。
8. 任务工作区在远端可用，文件管理、上传、截图不因远端部署失效。
9. 断线、agent 崩溃、面板重启后，任务状态可恢复且不产生重复执行。
10. 操作员能看到“哪些公司的哪些网段现在可测、哪些缺口、哪些越界”。

### 2.2 非功能需求

- **失败关闭**：没有本地降级，没有 best-effort 执行。
- **可审计**：注册、批准、连接、分配、排水、升级、吊销都有记录。
- **可扩展**：几十个公司、上百个 agent、每个 agent 多个并发任务。
- **可运维**：版本、容量、证书、磁盘、时钟偏差、采集积压都可见。
- **可测试**：有 fake agent、断线注入、重复 exec、scope 收窄等测试。
- **跨平台**：Linux 和 Windows 行为一致；平台差异集中在构建、服务、Docker 端点、
  路径、密钥存储和升级。

### 2.3 硬约束

- 一个 agent 只属于一个公司。
- 一个任务只属于一个公司。
- 任务启动后绑定一个 agent，不自动迁移。
- 不引入 `sites`、`projects`、`engagements`、`subsidiaries`、`tenant_id`。

## 3. 术语与实体

| 术语 | 含义 |
| --- | --- |
| Panel | Suncrow 控制面。持有 PostgreSQL、UI、LLM 密钥和任务状态。 |
| Agent | 长期执行节点，复用 `suncrow-runner`，增加 link 模式。 |
| Worker | agent 为单个任务创建的临时容器，不是部署单元。 |
| Task | 唯一工作单元，属于一个公司，运行期间绑定一个 agent。 |
| Company | 资产图里的 `companies` 行，是唯一组织实体。 |
| Label | agent 的调度标签，例如 `network=office`、`region=cn-east`。 |
| Link | agent 主动发起的、双向认证的控制连接。 |

### 3.1 实体关系

```text
Company (companies)
  ├── Assets (company_id)
  ├── Scope (company_id)
  ├── Agents (company_id)
  │     └── Reachability (runner_id, cidr)
  └── Tasks (company_id, runner_id)
        └── Evidence (task_id, company_id)
```

### 3.2 公司层级

公司默认是扁平列表。如果需要集团汇总，只在 `companies` 上加可选
`parent_id`，不引入新表。执行、调度、scope 仍然只看 `company_id`。

## 4. 设计不变量

以下规则不可协商，任何实现变更都必须保持：

1. agent 只出站，不向控制面或目标网络暴露编排端口。
2. 一个 agent 只属于一个公司；A 公司的任务不能跑在 B 公司的 agent 上。
3. 每个 agent 独立证书，不使用跨主机共享的 agent 密钥。
4. 注册必须显式：token → `pending` → 操作员批准 → `online`。
5. 任务启动时绑定 agent，不静默迁移。
6. scope 按任务冻结，并在 agent 的 egress proxy 强制执行。
7. 证据在流量发生地采集，面板不伪造、不推断未收到的证据。
8. agent 不创建任意隧道，只执行任务范围内的 exec 和已批准、会过期的 pivot。
9. 所有状态变化可审计。
10. 失败关闭，不本地降级。

## 5. 总体架构

```text
                    ┌────────────── Panel ──────────────┐
                    │ RunnerHub   Router   Scheduler    │
                    │ TaskFS      Evidence  PivotCtl    │
                    └──────▲───────────────┬────────────┘
                           │ mTLS 反连      │ 无入站
        ┌──────────────────┴──┐         ┌──▼─────────────────┐
        │ Agent A（公司甲）     │         │ Agent B（公司乙）    │
        │ link agent          │         │ ...                │
        │ docker / k8s        │         └────────────────────┘
        │ ├ task worker       │
        │ ├ egress proxy      │
        │ ├ capture proxy     │
        │ ├ pivot (SOCKS5)    │
        │ └ browser           │
        └─────────────────────┘
```

四个平面分开：

| 平面 | 职责 |
| --- | --- |
| 控制面 | 注册、心跳、任务下发、scope 更新、吊销、调度 |
| 数据面 | exec RPC、文件、日志、大对象传输 |
| 采集面 | MITM/PCAP、证据哈希、回传 |
| pivot 面 | SOCKS5/端口转发，只服务 scope 内目标 |
| 工具面 | 决定每个工具在 panel 还是 agent 执行；远端工具必须靠近目标 |

### 5.1 工具执行位置

远端 agent 上线后，最大的风险不是链路，而是“工具还在 panel 上跑”。必须显式规定：

| 工具/能力 | 执行位置 | 原因 |
| --- | --- | --- |
| Bash | agent worker | 必须在目标网络执行 |
| Read / Write / Edit / List | agent 工作区（经 TaskFS） | 必须和 Bash 读写同一份工作区 |
| WebFetch | agent 侧 fetch 服务 | 面板到不了公司内网 |
| custom HTTP tool | agent 侧 fetch 服务 | 同上 |
| Browser / Playwright MCP | agent 侧浏览器 | 面板 Chromium 到不了内网 |
| stdio MCP | agent 侧 MCP supervisor | 子进程必须在执行点 |
| HTTP MCP | 按 server 配置：panel 或 agent | 内网 MCP 只能在 agent |
| planner / LLM / DB / report / notify | panel | 不需要目标网络 |
| OSINT enrichment | panel | 访问的是公网数据源 |

P1 必须先落 Bash + TaskFS；WebFetch / browser / MCP 的 agent 侧执行可以分阶段，
但在它们完成前，远端任务不能声称具备这些能力，UI 要明确降级。

## 6. 公司与 agent 模型

### 6.1 公司

- 复用 `companies`，不新增组织表。
- `company_scope` 继续作为授权范围。
- 可选 `parent_id` 用于集团汇总。

### 6.2 agent

- 必须绑定 `company_id`。
- 用 `labels` 表达网段和位置，例如：
  `{"network":"office","region":"cn-east"}`。
- 一个公司可以有多个 agent；一个 agent 只服务一个公司。
- agent 是一个持续运行的进程，不是每个任务启动一个；但部署可以是一次测试窗口的
  临时节点，不必长期常驻。
- 同一公司的多个 agent 通过 `capacity` 和标签参与调度。

### 6.3 任务

- `tasks.company_id` 已存在。
- 新增 `tasks.runner_id`。
- 调度器写入 `runner_id` 是候选绑定；`prepare` 接受并进入 `dispatched` 后粘住。
- P1 不允许已 dispatch/running 的任务改派；`prepare` 在创建容器前被拒绝时，
  才允许清绑定重新排队并审计。
- 跨公司任务不允许；需要集团级测试时拆成多个任务，在报告层汇总。

## 7. agent 生命周期

```text
pending ──approve──▶ approved ──link──▶ online ──drain──▶ draining ──▶ offline
   │                     │                  │                              │
   └────reject───────────┴──revoke──────────┴──────────revoke──────────────┘
                                                   revoked (terminal)
```

| 状态 | 含义 | 允许操作 |
| --- | --- | --- |
| `pending` | 记录已创建；可能尚未 enroll，或证书请求已提交等待批准。 | 生成 token、批准（仅已 enroll）、拒绝 |
| `approved` | 证书已签发，允许连接。 | 连接、吊销 |
| `online` | link 正常，心跳新鲜。 | 运行任务、排水、吊销、升级 |
| `draining` | 不接受新任务，已有任务完成或取消。 | 取消任务、升级、吊销 |
| `offline` | 心跳超时。 | 重连、吊销 |
| `revoked` | 证书和会话失效，身份终止。 | 无；重新注册新 agent |

批准只能由面板侧操作员完成，agent 不能把自己从 `pending` 变成 `approved`。

`status` 是运行时/链路状态，`desired_state` 是操作员意图（active/
draining/revoked）。掉线只改 `status=offline`，不改 `desired_state`；重连后按
`desired_state` 恢复为 `online` 或 `draining`，避免排水意图被一次断线抹掉。

## 8. 身份与注册

### 8.1 创建 agent 记录

操作员在面板创建：

```text
name       = "company-a-office"
company_id = 101
labels     = {"network":"office","region":"cn-east"}
capacity   = 2
```

面板生成一次性 enrollment token：

- 256 位随机值，只存 SHA-256 哈希，校验用常量时间比较；
- TTL 15 分钟，单次使用；
- 绑定 agent 记录和 `company_id`；
- 使用、过期或吊销后立即失效。

### 8.2 Bootstrap

操作员把命令复制到目标公司主机：

```bash
sudo ./suncrow-runner enroll \
  --panel https://suncrow.hq.example:8443 \
  --ca-fingerprint sha256:... \
  --token-file /dev/stdin \
  --data-dir /var/lib/suncrow/agent
```

agent 本地生成密钥对，私钥不出主机；发送 CSR 和 token。面板校验 token，
签发客户端证书：

- URI SAN `urn:suncrow:agent:<uuid>`；
- 90 天有效期；
- 面板 CA 签发；
- 不允许代表其他 agent。

证书、私钥、CA 存放在 `--data-dir`，权限 `0600`。

### 8.3 轮换与吊销

- 到期前 30 天开始续期，使用当前证书做 mTLS 认证。
- 续期时签发新 serial，旧 serial 保留短暂重叠窗口。
- 吊销写入 `revoked_at`，作废 serial，并关闭活动 link。
- 每次连接都检查数据库中的 serial；CRL 作为纵深防御，不是权威来源。
- 吊销不删除任务历史和证据。

## 9. 链路协议

### 9.1 传输

- TLS 1.3 + mTLS。
- agent 到面板一条出站 TCP，默认 8443。
- 支持 HTTP CONNECT 代理、定制 CA、SNI。
- agent 必须校验证书或 bootstrap 时固定的 CA 指纹。

### 9.2 握手

```text
Agent → Panel: Hello {
  agent_id, epoch, version, labels, capacity, backend
}
Panel → Agent: Welcome {
  session_id, heartbeat_seconds, max_streams, protocol_version
}
```

- `epoch` 是单调递增的启动计数；新 epoch 取代旧会话。
- `protocol_version` 协商；主版本不匹配拒绝连接。
- `backend` 为 `docker` 或 `kubernetes`。

### 9.3 多路复用与流类型

握手后使用 yamux 多路复用。下表的“流类型”是逻辑分类；`rpc`、`file`、`tool`
都承载标准 HTTP/1.1 请求，因此现有 runner HTTP API 和 `sandbox.Client` 的
请求形状不变。协议细节见 41 节。

| 流类型 | 用途 |
| --- | --- |
| `rpc` | 复用现有 runner HTTP API：`/v1/health`、`/v1/tasks/{id}/exec` 等 |
| `file` | 工作区 HTTP API：`/v1/tasks/{id}/fs/...` |
| `tool` | fetch、browser、MCP 的 HTTP API 或原始双向流 |
| `log` | 执行输出、采集状态流 |
| `pivot` | 已批准的 SOCKS5 或端口转发 |

现有 runner HTTP API 保持向后兼容，只做增量字段和新增命名空间。面板替换传输层：
自定义 `DialContext` 把 `http://<runner_uuid>.agent.invalid` 映射到该 agent 的
yamux 流；`sandbox.Client` 的 `Health/Exec/Kill/Delete` 签名不变，只增加可选构造器。

### 9.4 心跳与重连

- 应用层心跳每 5 秒，携带健康、容量、版本。
- 连续 2 次丢失标记 `offline`，5 秒宽限期后暂停任务（总计约 15 秒）。
- 重连指数退避：1 秒到 60 秒，带 jitter。
- 重连后按 label 接管容器，恢复暂停任务。
- 在途 exec 结果写本地 spool，重连后回传。

### 9.5 幂等

每个 `ExecRequest` 带 `exec_id`（UUID）。agent：

- 在任务生命周期内按 `exec_id` 去重，结果索引持久化到任务删除；
- 重试返回缓存结果；
- 同一个 `exec_id` 不启动第二个进程。

这样面板重试不会造成重复副作用。

### 9.6 控制消息

链路不只承载请求/响应。以下控制消息必须能由 panel 主动下发，并有 ack：

| 消息 | 作用 |
| --- | --- |
| `scope_update` | 任务 scope 变更；agent 立即更新 egress policy 并关闭越界连接 |
| `drain` | 停止接收新任务，已有任务继续 |
| `revoke` | 立即关闭链路并拒绝重连 |
| `kill_task` / `delete_task` | 终止或清理指定任务容器 |
| `rotate_cert` | 触发证书轮换 |
| `reachability_probe` | 请求重新上报或探活可达网段 |

控制消息带单调序号；agent 断线重连后从最后 ack 序号继续。不能依赖“下一次 exec”
才生效，否则 scope 收窄和吊销会留下窗口。

## 10. 任务调度

### 10.1 资格

一个 agent 对任务可用，必须同时满足：

- `tasks.company_id` 非空（远程任务不允许无公司任务）；
- `runners.company_id = tasks.company_id`；
- 状态 `online`（或允许收尾的 `draining`）；
- 标签匹配；
- 任务的 CIDR scope 被该 runner 的新鲜 `runner_reachability` 覆盖；domain scope
  至少能解析到 scope 内地址。无法确认时进入 preflight 阻断，不静默调度；
- 运行中任务数小于 `capacity`；
- 证书有效且未吊销。

### 10.2 绑定

- 调度器在 `prepare` 前写入 `tasks.runner_id`，作为候选绑定。
- `prepare` 接受并进入 `dispatched` 后绑定生效；任务留在该 agent，直到完成或取消。
- agent 掉线只暂停任务，不迁移。
- P1 不支持已 dispatch/running 的改派；P2 才支持显式改派 + 工作区快照，并明确
  提示容器状态丢失。
- 如果 `prepare` 在创建容器前被拒绝（容量/能力/授权/目标不可达），可以清除
  `runner_id` 并重新排队，必须写审计；一旦 dispatch 或容器已创建，就不再自动改派。

### 10.3 无可用 agent

任务进入队列或暂停，并带明确原因：

```text
no_runner: no online agent for company=101 labels={"network":"factory"}
```

UI 必须展示原因和 bootstrap 入口，不能静默等待。

### 10.4 容量与并发

- `capacity` 表示最大并发任务/容器数。
- 调度器按公司、标签、容量过滤，再按负载最低选择。
- 一个公司的任务不能占满其他公司的 agent，因为 agent 本身就按公司隔离。

## 11. 网络模型

### 11.1 三层连通性

| 层 | 路径 | 归属 |
| --- | --- | --- |
| 控制层 | agent → 面板，出站 TLS | 本文设计 |
| 执行层 | agent → 目标网段 | 公司路由、ACL、agent 放置 |
| 操作层 | 操作员 → 面板 | 总部内网/VPN |

link 只解决控制层。它不会让 agent 凭空到达所有网段。

### 11.2 可达性

agent 启动时上报：

- 接口地址；
- 路由表；
- 操作员声明的网段；
- 对少量关键目标的探活结果。

写入 `runner_reachability`：

```sql
runner_reachability(
  runner_id UUID,
  cidr CIDR,
  source TEXT,              -- reported | declared | probe
  last_verified_at TIMESTAMPTZ,
  latency_ms INT
)
```

不要上报默认路由、loopback、link-local、multicast 作为“可达网段”；默认路由不是
覆盖声明。`declared` 只是声明，不等于已验证；调度和 preflight 只使用未过期
（默认 24 小时）的 `probe`/`reported` 记录。

不要对整段做 aggressive 扫描来“证明可达”。用路由信息、少量探活和任务失败反馈
维护可信度。

### 11.3 pivot

如果 agent 到不了某个网段：

1. 把 agent 放到能路由的主机；或
2. 从能到达的 agent 建一个已批准的 pivot。

pivot 只允许本机 egress proxy 连接，不对外监听，带 CIDR allowlist 和过期时间。

## 12. 授权范围与出站控制

### 12.1 三个概念

| 概念 | 含义 | 来源 |
| --- | --- | --- |
| 授权范围 scope | 允许测哪些域名/CIDR | `company_scope` |
| 可达性 reachability | 当前 agent 实际能到哪些网段 | agent 上报 + 探活 |
| 覆盖缺口 gap | 授权了但没有 agent 能到 | scope − reachability |

### 12.2 执行规则

- 面板在任务开始时冻结 scope。
- 冻结时取 `company_scope` 与授权 `scope_snapshot`（非空时）的交集，写入现有
  `task_scope_egress`，并递增 `tasks.scope_revision`。
- 冻结后公司 scope 的变化不自动影响运行中的任务；只有操作员显式改 scope 时才
  更新快照、递增 revision，并通过控制消息下发。
- 授权快照为空时按当前 `company_scope` 执行；快照非空时只能缩小，不能借任务扩大。
- 每次 exec 都携带 `scope_domains` 和 `scope_cidrs`。
- agent 的 egress proxy 拒绝默认、DNS pinning，并阻止 metadata、loopback、
  RFC1918（除非在 scope 内）。
- scope 收窄时，新连接立即拒绝；已有连接在下一次策略检查时关闭。
- agent 不能扩大 scope，只有面板能改，且每次修改都审计。

### 12.3 授权记录

scope 是“允许打哪里”，授权是“谁允许打、什么时候有效”。两者不能混为一谈。
去掉项目层，不代表不需要授权记录：

```sql
CREATE TABLE company_authorizations (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    authorized_by     TEXT NOT NULL,
    authorization_ref TEXT NOT NULL,
    starts_at         TIMESTAMPTZ NOT NULL,
    ends_at           TIMESTAMPTZ NOT NULL,
    status            TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active','expired','revoked')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

以上只示意授权时间窗；完整字段以 19 节和 45 节为准。任务冻结 scope 时按 12.2
取交集，`scope_snapshot` 是上限，不是展示字段。其形状为：

```json
{"domains": ["example.com"], "cidrs": ["10.10.0.0/16"]}
```

空对象表示不额外限制，只受当前 `company_scope` 约束。

任务启动时检查：该公司存在 `active` 且在时间窗内的授权。过期、撤销或缺失时，
任务拒绝启动或暂停，并记录审计。授权不是项目，不引入 engagement。

## 13. 采集与证据

采集面必须和执行面在一起：

```text
worker → capture proxy（MITM/记录） → egress proxy（scope/pin/audit） → 目标
```

- 采集代理复用 `traffic` 的 MITM 能力，按任务下发 CA。
- HTTP(S) 请求/响应正文归档；raw TCP 可选 PCAP，BPF 限制在任务 scope。
- 证据按 SHA-256 内容寻址。agent 本地存 blob，向面板流式发送 manifest。
- blob 上传可断点续传、去重；面板校验哈希后，finding 才能引用。
- 数据不出网模式：blob 留在 agent，面板只收签名 manifest 和脱敏摘要。

### 13.1 与现有 traffic/evidence 的衔接

现有 `traffic` 录制代理和 `traffic_evidence_snapshots`、`finding_traffic_bindings`
仍在 panel 侧。远端采集不能另起一套孤立证据库，必须复用同一套表和 UI：

- agent capture 产生与 `traffic` 兼容的请求/响应记录；
- 本地存 blob，manifest 带 `task_id`、`sequence`、`sha256`、`size`、
  `content_type`、`captured_at`、`agent_id`、`agent_cert_serial`；
- panel 按 manifest 校验并写入现有 evidence/traffic 表；
- finding 绑定只接受已校验的 snapshot id；
- panel 侧 recording proxy 继续服务 panel 本地工具（LLM、enrichment、本地任务）；
- 远端 WebFetch/browser 也走 agent capture，不再假装经过 panel 代理。

每个任务一个 capture CA，worker 信任它；agent 保存 CA 私钥，任务结束销毁。
manifest 由 agent 证书签名，panel 记录 agent serial 和序号，防止重放。

## 14. 工作区与文件

当前面板直接读 `data/tasks`，远端 agent 会打破这个假设。引入 `TaskFS`：

- local backend：保持现有行为；
- remote backend：通过 HTTP over stream 的 `/v1/tasks/{id}/fs/...` 接口操作；
- 任务运行时以 agent 为源，面板保留只读镜像/缓存；
- 文件浏览、上传、下载、截图都走 `TaskFS`；
- 任务结束归档工作区和证据，或在数据不出网模式保留本地 + manifest。

**TaskFS 是 P1 前置，不是 P2 优化。** 现有 `agent/filetools.go` 直接对 panel 的
`TaskDir` 做 `os.OpenRoot`；远端 agent 下，Read/Write/Edit 会写到 panel，Bash 却
写到 agent，工作区会分裂。P1 必须实现 `TaskFS` 远端后端，不能以“远端禁用文件
工具”作为 P1 完成标准。不能静默让文件工具写 panel。上传、下载、截图、
`ask_operator` 附件都要走 TaskFS。

## 15. 失败语义

| 事件 | 行为 |
| --- | --- |
| link 断开 | 在途 exec 继续到超时；结果本地 spool；15 秒后暂停任务 |
| agent 崩溃 | 容器按 label 保留；重启后接管；孤儿清理显式执行 |
| agent 被吊销 | 活动 link 关闭；绑定任务暂停或 `needs_attention`；不迁移、不本地执行 |
| 面板重启 | agent 重连；会话重建；exec 重试使用 `exec_id` |
| 重复 exec | 返回缓存结果，不启动第二个进程 |
| 证书过期 | 新连接拒绝；在途任务不杀；提前 30 天告警 |
| 磁盘满 | 任务失败并给出明确原因；保护 agent 状态和审计日志 |
| 时钟偏差 | 证书操作超过 5 分钟拒绝；任务时间戳使用面板时间 |

## 16. 运维

- **标签**：`network=office|factory|vpc`、`region=...`、`tier=...`。
- **容量**：最大并发任务/容器数，调度器遵守。
- **排水**：停止接收新任务，等已有任务结束，再升级。
- **升级**：签名 manifest、固定镜像 digest、失败回滚；任务运行中不静默自升级。
- **健康**：版本、后端健康、磁盘、时钟偏差、采集积压、link RTT。
- **熔断**：吊销 agent，关闭 link，必要时终止其容器。

## 17. 安全

- agent 优先使用 rootless Docker 或 Kubernetes。
- agent 主机是高价值目标：专用用户、无 host network、worker 只读根文件系统、
  seccomp/AppArmor，防火墙只允许面板 link。
- 任务密钥每次 exec 下发，短期有效，不在 agent 持久化。
- 一个任务不能读另一个任务的工作区或网络。
- 审计日志追加写，并回传面板。
- agent 镜像和二进制签名，按 digest 固定。

## 18. 跨平台支持（Linux / Windows）

agent 是代理工具的基础能力，Linux 和 Windows 都必须是一等公民。平台差异集中在
以下位置，不改变控制面协议。

**交付形态：单文件。** 每个平台一个静态可执行文件，Windows 为
`suncrow-runner.exe`，Linux 为 `suncrow-runner`；`CGO_ENABLED=0`，不依赖
Go/Python/Node 运行时，不需要单独的配置文件。首次运行在数据目录生成证书、密钥、
工作区和日志；bootstrap 通过命令行参数或一次性 token 完成。

唯一的外部运行时依赖是 Docker（或 Kubernetes）和 worker/egress 镜像。它们不编进
agent 二进制：镜像体积大、更新频繁，混在一起会让签名和回滚变复杂。离线环境用
`docker load` 导入镜像 tar 包。

### 18.1 支持矩阵

| 平台 | 架构 | 优先级 | 说明 |
| --- | --- | --- | --- |
| Linux | amd64 / arm64 | P1 | 默认部署形态 |
| Windows | amd64 | P1 | Windows 10/11 21H2+ 用 Docker Desktop/WSL2；Server 2019+ 需 WSL2+Docker Engine（自行验证）或 Linux 跳板机 |
| Windows | arm64 | 后续 | 先出构建，验证后声明支持 |
| macOS | — | 不支持 agent | 仅开发调试 |

### 18.2 构建与发布

- `CGO_ENABLED=0`，静态二进制，Windows 产物为 `suncrow-runner.exe`。
- 平台代码用 build tags 隔离：`//go:build windows` / `//go:build !windows`。
- 发布矩阵与现有 release workflow 对齐：`linux/amd64`、`linux/arm64`、
  `windows/amd64`。
- Windows 二进制做 Authenticode 签名；Linux 提供校验和与签名 manifest。
- 单文件交付：不附带 DLL、脚本或运行库；服务安装/卸载用同一个二进制的
  `service install` / `service uninstall` 子命令完成。
- 默认不生成“每 agent 定制二进制”。bootstrap 用一次性 token，保持二进制可复用、
  可签名、可升级。确有需要时再加可选的嵌入式 bootstrap，但不作为默认路径。

### 18.3 服务集成

- Linux：systemd unit，`Restart=always`，`KillSignal=SIGTERM`。
- Windows：Windows Service（`golang.org/x/sys/windows/svc`），提供
  `install / start / stop / uninstall` 子命令或 MSI。
- 优雅退出：Linux 用 `SIGTERM`，Windows 用 `SERVICE_CONTROL_STOP`；两者都先停止
  接收新任务、排水、关闭 link。
- 服务账户：优先专用低权限账户。Docker Desktop 场景必须使用安装并运行 Docker
  Desktop 的同一用户上下文，`LocalSystem` 不计为受支持配置；原生 Windows Docker
  Engine 只适用于 P3 的 Windows worker。
- Windows Service 用该账户运行，并在 `doctor` 中验证 npipe 可访问；不能只凭
  “服务已启动”判定 Docker 可用。

### 18.4 Docker 端点

- Linux：`unix:///var/run/docker.sock`。
- Windows：`npipe:////./pipe/docker_engine`；解析 `DOCKER_HOST` 和
  `SUNCROW_DOCKER_SOCK`。
- 现有 `sandbox/docker.go` 只 dial `unix`，需要抽象 `dialDocker(ctx, endpoint)`；
  Windows 端用 `go-winio` 的 npipe dialer，并用 build tag 隔离。
- P1 只接受本地 `unix://` 或 `npipe://`；`tcp://` Docker 端点直接拒绝，避免
  agent 把宿主机 Docker 暴露成远程控制面。
- P1 只支持 Docker Desktop + WSL2 的 Linux 容器；worker 仍是 Linux 镜像，`bash`
  可用。Windows Server 原生 Docker Engine 默认只跑 Windows 容器，不能运行 P1 的
  Linux worker；需要原生 Windows 容器时走 P3 的 Windows worker。
- Docker Desktop 只适用于 Windows 10/11 客户端；Windows Server 不要假设 Docker
  Desktop 可用，需 WSL2+Docker Engine（自行验证）或改用 Linux 跳板机。
- Windows 容器 / PowerShell 专用工具不在 P1。需要时增加
  `suncrow-worker-windows` 镜像和 `backend=windows-container` 能力，单独验收。

### 18.5 路径与文件

- 容器内路径保持 POSIX（`/workspace`），主机路径用 `filepath`。
- Docker bind `Source` 在 Windows 上使用 `D:/...` 形式；不要用
  `filepath.ToSlash` 处理容器路径。
- `TaskFS` 必须防穿越：根目录约束、拒绝 UNC 逃逸、ADS（`file:stream`）、保留设备名、
  reparse point / 符号链接。
- 长路径：必要时使用 `\\?\` 前缀；部署文档要求启用 `LongPathsEnabled`。

### 18.6 证书与密钥

- Linux：文件 `0600`，目录 `0700`。
- Windows：用 ACL 限制到服务 SID；私钥可选 DPAPI 保护；不能依赖 `chmod`。
- 默认目录：Linux `/var/lib/suncrow/agent`；Windows `%ProgramData%\Suncrow\agent`。

### 18.7 进程与工具

- 默认 worker 是 Linux 容器；扫描 Windows 目标不受影响。
- 需要 PowerShell / .NET / AD 工具时，必须使用 Windows worker 或 native exec；
  不要让模型误以为 Windows agent 上一定有 `bash`。
- 若后续支持 native exec，argv 和 shell 语义必须显式区分 `cmd.exe` / PowerShell
  与 bash，不做隐式翻译。

### 18.8 网络与安全

- 只出站；Windows Firewall 只需出站规则，不开入站。
- 支持 Basic 认证的 HTTP CONNECT 代理；NTLM 代理暂不支持，需在文档中写明。
- 二进制签名以减少 AV/EDR 误报；仍可能被拦截，提供 allowlist 指引。
- agent 不是通用 C2；link 只服务 Suncrow 的注册、任务和已批准 pivot。

### 18.9 升级

- Linux：下载临时文件、校验签名、原子 rename、重启 systemd。
- Windows：停止服务 → 替换二进制 → 启动服务；保留上一版本用于回滚。
- 任务运行中不升级；先排水。

### 18.10 测试矩阵

- Linux：Docker e2e、link 重连、证书轮换、scope 收窄。
- Windows：npipe 连接、Docker Desktop 用户上下文、路径映射、服务生命周期、ACL、
  link 重连。
- 跨平台：Windows agent 跑任务、证据回传、`TaskFS` 路径穿越测试。
- CI：`windows-latest` 跑单元测试；Docker e2e 仍在 Linux runner。

### 18.11 多 agent 同机共存

允许一台主机放多个 agent（例如同一跳板机服务两个公司），但必须命名空间隔离：

- 容器名、网络名、volume 名加 agent UUID 前缀；
- 工作区根目录按 agent UUID 分开；
- capture CA、browser profile、MCP 进程、临时端口互不共享；
- 任一 agent 的吊销或删除不得影响另一个；
- 调度器仍按 `company_id` 隔离，不能因为同机就跨公司调度。

如果做不到这些隔离，就明确禁止同机多 agent，而不是“理论上可以”。

## 19. 数据模型

```sql
CREATE TABLE runners (
    id                UUID PRIMARY KEY,
    name              TEXT NOT NULL,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    labels            JSONB NOT NULL DEFAULT '{}',
    status            TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending','approved','online','draining','offline','revoked')),
    desired_state     TEXT NOT NULL DEFAULT 'active'
                        CHECK (desired_state IN ('active','draining','revoked')),
    version           TEXT,
    platform          TEXT NOT NULL DEFAULT '',
    backend           TEXT NOT NULL DEFAULT ''
                        CHECK (backend IN ('','docker','kubernetes')),
    capabilities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    capacity          INT NOT NULL DEFAULT 1,
    cert_fingerprint  TEXT,
    cert_serial       TEXT,
    cert_not_after    TIMESTAMPTZ,
    secret_public_key TEXT NOT NULL DEFAULT '',
    last_epoch        BIGINT NOT NULL DEFAULT 0 CHECK (last_epoch >= 0),
    control_seq       BIGINT NOT NULL DEFAULT 0 CHECK (control_seq >= 0),
    drain_reason      TEXT NOT NULL DEFAULT '',
    revoked_reason    TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    last_error        TEXT NOT NULL DEFAULT '',
    last_error_at     TIMESTAMPTZ,
    last_seen_at      TIMESTAMPTZ,
    enrolled_at       TIMESTAMPTZ,
    approved_at       TIMESTAMPTZ,
    revoked_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE runner_enrollments (
    id          BIGSERIAL PRIMARY KEY,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    token_hash  TEXT NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    used_from   TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Every issued certificate, including rotated ones. serial是吊销和审计的权威键。
CREATE TABLE runner_certificates (
    serial       TEXT PRIMARY KEY,
    runner_id    UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    fingerprint  TEXT NOT NULL,
    not_before   TIMESTAMPTZ NOT NULL,
    not_after    TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_runner_certificates_runner ON runner_certificates(runner_id, not_after DESC);
CREATE INDEX idx_runner_certificates_expiry ON runner_certificates(not_after)
    WHERE revoked_at IS NULL;

CREATE TABLE runner_reachability (
    runner_id        UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    cidr             CIDR NOT NULL,
    source           TEXT NOT NULL CHECK (source IN ('reported','declared','probe')),
    last_verified_at TIMESTAMPTZ,
    latency_ms       INT,
    detail           JSONB NOT NULL DEFAULT '{}',
    PRIMARY KEY (runner_id, cidr, source)
);
CREATE INDEX idx_runner_reachability_cidr
    ON runner_reachability USING GIST (cidr inet_ops);

CREATE TABLE company_authorizations (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    authorized_by     TEXT NOT NULL,
    authorization_ref TEXT NOT NULL,
    starts_at         TIMESTAMPTZ NOT NULL,
    ends_at           TIMESTAMPTZ NOT NULL,
    status            TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active','expired','revoked')),
    document_url      TEXT NOT NULL DEFAULT '',
    scope_snapshot    JSONB NOT NULL DEFAULT '{}',
    revoked_by        TEXT NOT NULL DEFAULT '',
    revoked_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at),
    UNIQUE (company_id, authorization_ref)
);
CREATE INDEX idx_company_authorizations_active
    ON company_authorizations (company_id, ends_at DESC)
    WHERE status = 'active';

CREATE TABLE runner_quotas (
    runner_id        UUID PRIMARY KEY REFERENCES runners(id) ON DELETE CASCADE,
    max_tasks        INT NOT NULL DEFAULT 1 CHECK (max_tasks >= 1),
    max_cpu_millis   INT CHECK (max_cpu_millis >= 0),
    max_memory_bytes BIGINT CHECK (max_memory_bytes >= 0),
    max_disk_bytes   BIGINT CHECK (max_disk_bytes >= 0),
    max_network_mbps INT CHECK (max_network_mbps >= 0)
);

-- 控制消息的持久化 outbox：seq 在 agent 维度单调递增，重连后按 agent 上报的
-- last_control_seq 重放。
CREATE TABLE runner_control_outbox (
    id          BIGSERIAL PRIMARY KEY,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    seq         BIGINT NOT NULL CHECK (seq > 0),
    kind        TEXT NOT NULL,
    payload     JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    acked_at    TIMESTAMPTZ,
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT now() + interval '7 days',
    UNIQUE (runner_id, seq)
);
CREATE INDEX idx_runner_control_pending ON runner_control_outbox(runner_id, seq)
    WHERE acked_at IS NULL;

-- 通用审计。server_logs 是运行日志，不是审计，不能拿它替代。
CREATE TABLE audit_events (
    id          BIGSERIAL PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_type  TEXT NOT NULL CHECK (actor_type IN ('user','agent','system')),
    actor_id    TEXT NOT NULL DEFAULT '',
    company_id  BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    runner_id   UUID REFERENCES runners(id) ON DELETE SET NULL,
    task_id     BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    action      TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    before      JSONB,
    after       JSONB,
    request_id  TEXT NOT NULL DEFAULT '',
    remote_addr TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_audit_events_time ON audit_events(occurred_at DESC);
CREATE INDEX idx_audit_events_company ON audit_events(company_id, occurred_at DESC);
CREATE INDEX idx_audit_events_runner ON audit_events(runner_id, occurred_at DESC);
CREATE INDEX idx_audit_events_task ON audit_events(task_id, occurred_at DESC);

CREATE TABLE user_company_access (
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('admin','operator','reviewer','viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, company_id)
);

ALTER TABLE tasks ADD COLUMN runner_id UUID REFERENCES runners(id) ON DELETE RESTRICT;
ALTER TABLE tasks ADD COLUMN runner_bound_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN scope_revision BIGINT NOT NULL DEFAULT 0
    CHECK (scope_revision >= 0);
ALTER TABLE tasks ADD COLUMN scope_frozen_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN execution_state TEXT NOT NULL DEFAULT 'unbound'
    CHECK (execution_state IN (
        'unbound','queued','assigned','dispatched','running',
        'paused_runner_offline','needs_attention','done'
    ));
ALTER TABLE tasks ADD COLUMN required_capabilities TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX idx_tasks_runner ON tasks(runner_id) WHERE runner_id IS NOT NULL;
CREATE INDEX idx_tasks_execution_state ON tasks(execution_state)
    WHERE deleted_at IS NULL AND execution_state IN ('queued','assigned','dispatched','running','paused_runner_offline','needs_attention');

```

`tasks.status` 继续表示用户可见的生命周期（created/running/paused/done/failed/
timeout）；`tasks.execution_state` 只表示执行编排位置（unbound/queued/assigned/
dispatched/running/paused_runner_offline/needs_attention/done）。两者不要互相覆盖，
UI 组合展示，调度器只写 `execution_state` 和 `runner_id`。

上面的 DDL 是最终形态；大表落地时按 45.4 的 nullable → 回填 → `NOT VALID` →
`VALIDATE` 分步执行，不要在一个事务里直接给百万行 `tasks` 加带 CHECK 的列。
远端任务的冻结 egress 继续复用现有 `task_scope_egress`，不新建第二套 scope 表。

可选：`ALTER TABLE companies ADD COLUMN parent_id BIGINT REFERENCES companies(id);`

不引入 `sites`、`projects`、`engagements`、`subsidiaries`、`tenant_id`。

## 20. API

面板：

```text
POST   /api/runners
POST   /api/runners/{id}/enrollment-token
GET    /api/runners
GET    /api/runners/{id}
PATCH  /api/runners/{id}
POST   /api/runners/{id}/approve
POST   /api/runners/{id}/reject
POST   /api/runners/{id}/drain
POST   /api/runners/{id}/revoke
POST   /api/runners/{id}/rotate-cert
GET    /api/runners/{id}/audit

GET    /api/companies/{id}/summary
GET    /api/companies/{id}/runners
GET    /api/companies/{id}/coverage
GET    /api/companies/{id}/authorizations
POST   /api/companies/{id}/authorizations
POST   /api/companies/{id}/authorizations/{authorization_id}/revoke

GET    /api/tasks/{id}/execution
POST   /api/tasks/{id}/execution/retry
```

agent：

```text
POST   /v1/agent/enroll        (one-time token, TLS)
POST   /v1/agent/renew         (mTLS)
GET    /v1/agent/link          (mTLS upgrade, then yamux)
```

link 内部：现有 runner HTTP API 保持兼容，并增加：

```text
POST   /v1/tasks/{id}/prepare
POST   /v1/tasks/{id}/release
GET    /v1/tasks/{id}/fs/...
POST   /v1/tasks/{id}/fetch
GET    /v1/tasks/{id}/evidence/manifests
GET    /v1/tasks/{id}/evidence/blobs/{sha256}
```

字段级契约、错误码和幂等规则见 43 节。

## 21. UI 设计

### 21.1 信息架构

现有 `功能 → 企业`（`/function/companies`）是唯一组织入口，不再新增
“子公司”或“网段”菜单。

```text
功能
├── 资产
├── 企业                      ← 唯一组织入口
│   ├── 列表（卡片带执行覆盖徽标）
│   └── 详情 /function/companies/[id]
│       ├── 概览
│       ├── 资产
│       ├── 授权范围
│       ├── 执行节点
│       ├── 覆盖视图
│       └── 任务
├── 任务
└── 系统
    └── 执行节点 /system/runners（跨公司运维）
```

### 21.2 企业列表页

每张公司卡片增加只读执行摘要：

```text
公司 A
12 资产 · 3 项范围
执行: 2 在线 / 3 节点 · 覆盖 3/4 网段 · 1 个缺口
[打开] [管理执行]
```

现有企业切换器继续选择当前公司；全局执行页和任务创建都遵循该选择。

### 21.3 企业详情

| Tab | 内容 | 复用 |
| --- | --- | --- |
| 概览 | 资产数、范围数、在线 agent、覆盖率、运行任务、证书告警 | 新 summary |
| 资产 | 按 `company_id` 过滤的资产 | 现有资产组件 |
| 授权范围 | 域名/IP/CIDR/ICP/关键词 | 现有 scope 编辑器 |
| 执行节点 | 该公司的 agent、标签、容量、可达 CIDR、心跳、证书、bootstrap、批准/排水/吊销 | 新增 |
| 覆盖视图 | 授权 vs 可达，缺口和越界 | 新增，派生 |
| 任务 | 该公司任务；创建时预填公司 | 现有任务列表 |

“执行节点” tab 的新增 agent 向导：

1. 公司已由页面固定；
2. 填名称、标签、容量；
3. 复制带一次性 token 的 bootstrap 命令；
4. 等 agent 出现 `pending` 后批准。

### 21.4 覆盖视图

```text
网段              授权   可达 agent        状态
10.10.0.0/16      是     a-office          ● 已覆盖
10.20.0.0/16      是     —                 ▲ 缺口：无在线 agent
172.16.0.0/16     否     a-cloud           ! 超出授权，egress 会拒绝
```

缺口行动作“生成安装命令”；越界行跳转 scope 编辑器。覆盖视图是派生视图，
不是网段 CRUD。

### 21.5 全局执行节点页

跨公司运维视图：所有 agent 的 link 健康、版本、证书到期、容量、排水、吊销、升级。
它不创建公司，也不替代企业页。

### 21.6 落地方式

阶段 1：在企业列表卡片上打开 `Sheet`，放执行节点和覆盖视图，不新增企业详情路由；
全局运维页使用 `/system/runners`。
阶段 2：规模上来后迁移到 `/function/companies/[id]` 详情页；API 形状不变。
字段、状态和交互契约见 44 节。

## 22. 代码落点

| 模块 | 改动 |
| --- | --- |
| `link/`（新增） | TLS 握手、HTTP upgrade、yamux 会话、帧编解码、控制消息、版本协商、golden fixtures |
| `cmd/suncrow-runner` | `enroll/run/service/status/doctor/version` 子命令；link 模式下本地 API 只监听 loopback 或 named pipe |
| `agent/link`（新增） | 连接循环、epoch、心跳、控制流、重连退避、spool 回放 |
| `agent/taskfs`（新增） | 远端工作区 HTTP 服务、根目录约束、配额、Windows 路径规则 |
| `agent/fetch`（新增） | agent 侧 WebFetch/custom HTTP，复用 pinned dialer 和 capture |
| `agent/browser`、`agent/mcp`（新增） | per-task browser/MCP supervisor，P2 落地 |
| `sandbox/client.go` | 增加 `NewClientWithDialer`；`ExecRequest` 增加 `exec_id/retry_safe/secret_lease_id/scope_revision` |
| `sandbox/runner.go` | 增加 `TokenVerifier` 接口和 `prepare/release/fs/fetch/evidence` 路由；旧静态 token 路径保留 |
| `server/sandbox.go` | 保留 `SandboxClient` 四个方法；新增 `TaskPreparer/TaskFSClient/FetchClient` 可选接口，由 Router 实现 |
| `server/runnerhub.go`（新增） | 在线会话注册表、epoch 接管、心跳、控制 outbox、证书状态 |
| `server/runner_api.go`（新增） | runner 管理、enrollment、approve/drain/revoke、授权记录 API |
| `server/runner_router.go`（新增） | 按 task 绑定选择 client，缓存每 agent 连接，聚合健康状态 |
| `server/engine.go` | 任务启动前绑定 runner、检查授权和能力；健康检查按公司/agent 聚合 |
| `server/manager.go` | 任务创建/排队/启动/暂停/删除写 `execution_state`，并校验 `company_id`/授权 |
| `cmd/suncrow/main.go` | 远程模式启动独立 link listener（默认 `:8443`），与 8787 管理端口分离 |
| `server/server.go` | 注册 `/api/runners`、公司 summary/coverage、授权、task execution 路由 |
| `agent/filetools.go` | 从直接 `os.OpenRoot(TaskDir)` 改为 `TaskFS` 接口；远端任务禁止本地写 |
| `agent/webfetch.go` | P2 把 WebFetch/custom HTTP 路由到 agent fetch，不再走 panel dialer |
| `server/sharedbrowser.go` | P2 把 browser 任务路由到 agent browser/CDP，panel 只保留本地工具 |
| `server/assembly.go` | P2 在 agent 侧启动 stdio MCP supervisor，panel 不再跳过远端 MCP |
| `sandbox/docker.go` | 抽象 `dialDocker`，支持 unix/npipe，拒绝 tcp Docker 端点 |
| `sandbox/policy.go` | 保留 scope 执行；后续增加 upstream SOCKS5 支持 |
| `traffic` | 抽出可复用的 MITM/采集组件，供 agent 侧 capture 使用 |
| `db` | 迁移 0038–0042：runner、授权、证据、secret lease、RBAC、审计；见 45 节 |
| `web` | 企业卡片摘要、执行 Sheet/详情 tab、覆盖视图、`/system/runners`、任务 preflight |

新增 Go 依赖至少包括 `github.com/hashicorp/yamux`（多路复用）和
`github.com/Microsoft/go-winio`（Windows npipe）；两者都必须进入 SBOM 和
许可证评审，不能因为“只是传输库”跳过。

## 23. 实施路线

### P0：验证（约 1 周）

- 用 chisel/gost 手工打通 panel → agent → 内网目标。
- 验证 Docker、egress、scope 在远端行为一致。
- 不进入产品主链路。

### P1：远程执行底座（6–8 周，3 人并行；2 人约 10–11 周）

- link 协议、mTLS、enroll/approve/revoke。
- `runners` 注册表、`tasks.runner_id`、Router。
- 任务粘住 agent、断线暂停、重连恢复、exec 幂等。
- 控制消息：`scope_update`、`drain`、`revoke`、`kill_task`、`delete_task`。
- 任务级 secret lease：短期有效、env/文件注入、任务结束/吊销即清除。
- `TaskFS` 远端后端；不能以“远端禁用文件工具”作为 P1 替代。
- Bash 与 Read/Write/Edit 共用 agent 工作区。
- 任务启动时检查 `company_authorizations`。
- Windows：npipe Docker 端点、Docker Desktop 用户上下文、Service 安装、路径/ACL、
  服务生命周期。
- 公司列表执行摘要 + 执行节点 Sheet（最小 UI）。

验收：

- 两个公司、两个 agent，任务不串。
- agent 掉线 15 秒内任务暂停，无本地执行。
- 重连后同一容器被接管，重试 exec 返回同一结果。
- agent 无面板侧入站监听端口。
- Windows agent 完成一次远端任务、断线重连和服务重启。
- 文件工具和 Bash 看到同一份工作区。
- 授权过期/撤销后任务拒绝启动。
- `scope_update` 后越界连接在一个 exec 周期内被关闭。

任务拆解、依赖顺序和逐项完成标准见 46 节。

### P2：采集与远端工具（3–4 周）

- agent 侧 capture proxy、证据内容寻址、manifest 回传。
- agent 侧 WebFetch / custom HTTP / browser / MCP supervisor。
- 证据接入现有 `traffic`/`evidence` 表，finding 绑定只接受校验过的 snapshot。
- 企业详情页（阶段 2）和覆盖历史；P1 已有最小覆盖 Sheet。

验收：

- 远端 Bash 的 HTTP 流量可在 UI 看到并绑定 finding。
- 证据哈希校验通过；报告只引用已校验对象。
- 远端 WebFetch/browser 能访问内网目标，且仍受 scope 约束。
- 远端文件上传/下载/截图可用（依赖 P1 的 TaskFS）。

### P3：pivot 与多站点运维（3–4 周）

- SOCKS5/端口转发 pivot，egress 链式上游，scope 不绕过。
- 全局执行节点页的容量趋势、升级编排、告警收敛；多站点调度增强。

验收：

- 越界 pivot 目标被拒绝。
- 审计能看到完整路由。
- 一个公司多个 agent 可并行调度。

## 24. 验收测试清单

1. 两个公司、两个 agent：A 的任务不会落到 B。
2. agent 离线：15 秒内暂停，不发生本地执行。
3. 重连：同一容器被接管，重复 exec 幂等。
4. 吊销：活动 link 关闭，新连接拒绝。
5. scope 收窄：一次 exec 内新连接被拒绝。
6. 证据：报告只引用哈希校验通过的 blob。
7. 无入站端口：agent 只有 loopback/Unix socket/named pipe 本地 API。
8. 未 dispatch 的改派：必须显式操作并审计；P1 禁止运行中改派。
9. 证书：提前 30 天续期；过期拒绝新连接。
10. 覆盖视图：缺口、越界、已覆盖三种状态正确。
11. 文件工具与 Bash 共用同一工作区（TaskFS 为 P1 前置）。
12. 授权缺失/过期/撤销时任务拒绝启动。
13. Windows：npipe 连接、Docker Desktop 用户上下文、Service 生命周期、路径映射、ACL 通过。
14. 控制消息：scope_update/drain/revoke 不依赖下一次 exec。
15. 多 agent 同机：容器、网络、工作区、CA、临时端口互不冲突。

## 25. 待确认与已确认前提

1. **已确认**：IT 能在测试窗口提供一台受支持主机并部署 agent；能部署即视为
   允许 agent 出站连接 panel 的 `8443`。实际连通仍由 `doctor` 实测，但不再
   作为业务待确认项。
2. 公司接口人是否会登录平台；决定 RBAC 是否在 P1 就做。
3. 是否存在完全隔离的网段，需要离线 store-and-forward？
4. Windows agent 的最低版本，以及测试窗口主机是否允许 Docker Desktop/WSL2；
   原生 Docker Engine 不运行 P1 的 Linux worker。
5. 是否需要 Windows worker（PowerShell/.NET/AD 工具），还是 Linux worker 网络扫描已足够？
6. 证据是否允许集中到总部，还是必须“数据不出公司网络”？

第 1 项已确认；其余五项在 47 节给出了默认假设和“假设不成立时改哪一节”。
默认假设不阻塞 P1 主干；如果业务答案相反，只改对应边界，不推翻 link、
任务绑定和 scope 模型。

## 26. 决策记录

| 编号 | 决策 | 理由 |
| --- | --- | --- |
| ADR-001 | 复用 `companies`，不引入子公司实体 | 资产、scope、任务、agent 共用一个 `company_id` |
| ADR-002 | agent 只出站，不开入站 | 降低攻击面，适配 NAT/防火墙 |
| ADR-003 | 一个 agent 一个公司，一个任务一个公司 | 防止 scope 和证据串环境 |
| ADR-004 | 任务粘住 agent，不自动迁移 | 容器和工作区在远端，静默迁移会丢状态 |
| ADR-005 | 证据在 agent 采集 | 远端流量到不了面板侧录制代理 |
| ADR-006 | scope 在 agent 强制执行 | 面板不是唯一信任边界 |
| ADR-007 | 不做项目/评估层 | 当前场景以任务为唯一工作单元 |
| ADR-008 | 原生 link，不用 chisel/gost/Stowaway 做底座 | 它们是隧道工具，不含注册、调度、证据语义 |
| ADR-009 | 企业页是唯一组织入口 | 避免两套组织模型和两套权限 |
| ADR-010 | Linux/Windows 都是一等公民 | 代理工具的基本要求；平台差异集中在 18 节 |
| ADR-011 | 工具执行位置显式化 | 面板到不了内网，WebFetch/browser/MCP 必须能在 agent 跑 |
| ADR-012 | TaskFS 是 P1 前置 | 否则文件工具写 panel、Bash 写 agent，工作区分裂 |
| ADR-013 | 授权与 scope 分离 | scope 是“能打哪”，授权是“谁允许、何时有效” |
| ADR-014 | P1 不支持任务改派 | 容器和工作区在远端，静默迁移会丢状态 |

## 27. 设计审查：缺口与处理

### 27.1 审查方法

按代码路径逐项对照，而不是只看文档：

- 执行入口：`agent/sandbox.go`、`sandbox/client.go`、`sandbox/policy.go`
- 工具位置：`agent/webfetch.go`、`agent/filetools.go`、`server/sharedbrowser.go`、
  `server/assembly.go`、`server/customtool.go`
- 平台差异：`sandbox/docker.go`（只 dial `unix`）、`build.sh`、`release.yml`
- 证据链路：`traffic`、`traffic_evidence_snapshots`、`finding_traffic_bindings`
- 部署假设：`docker-compose.yml` 的共享 `./data/tasks`

### 27.2 P0：不补就无法上线

| # | 缺口 | 影响 | 处理 |
| --- | --- | --- | --- |
| 1 | 面板侧 WebFetch / browser / custom HTTP / stdio MCP 到不了公司内网 | 远端任务只剩 Bash，浏览器和 HTTP 证据能力缺失 | 5.1 工具执行位置；P2 落 agent 侧工具 |
| 2 | 文件工具直接写 panel 的 `TaskDir` | Bash 写 agent、Read/Write 写 panel，工作区分裂 | 14 节：TaskFS 进 P1，不以禁用文件工具作为完成标准 |
| 3 | 远端证据没有接入现有 `traffic`/`evidence` 表 | 证据进不了 UI、报告、finding 绑定 | 13.1 节：兼容记录 + manifest + 校验入库 |
| 4 | 去掉项目层后没有授权记录 | 内网测试缺少合规依据，scope 被误当成授权 | 12.3 节 + `company_authorizations` |
| 5 | Windows 只有文字承诺 | npipe、路径、ACL、Service 未验证，agent 可能跑不起来 | 18 节 + P1 验收 |
| 6 | scope 收窄/吊销依赖下一次 exec | 存在越界窗口 | 9.6 控制消息 + ack |
| 7 | panel 录制代理 CA 与 agent capture CA 未区分 | 信任链和证据归属不清 | 13.1 节：每任务 CA，任务结束销毁 |
| 8 | 面板可能仍在本地执行工具 | `SUNCROW_SANDBOX=required` 被绕过 | 5.1 节 + 保持 fail closed |

### 27.3 P1：上线前应补齐

| # | 缺口 | 影响 | 处理 |
| --- | --- | --- | --- |
| 9 | 任务凭据如何下发到 agent 未定义 | 远端 exec 拿不到 API key/密码 | 设计 per-exec secret bundle，短期有效、不落盘 |
| 10 | MCP / browser 在 agent 侧的生命周期 | 子进程、配置、健康、清理 | P2；先禁用并明确报错 |
| 11 | 多 agent 同机命名冲突 | 容器/网络/CA/端口互相踩 | 18.11 命名空间规则；做不到就禁止同机 |
| 12 | 只有任务数容量，没有 CPU/内存/磁盘配额 | 一个任务可占满 agent | `runner_quotas` + admission control |
| 13 | 任务改派没有机制 | 工作区/容器状态会丢 | P1 明确不支持；P2 再做快照/恢复 |
| 14 | Windows 升级/回滚细节 | 文件锁、服务停止、签名校验 | 18.9 + 签名 manifest + 保留上一版本 |
| 15 | RBAC 未定义 | 谁能批准 agent、改 scope、看证据 | P1 最小 admin/operator/viewer；子公司登录再扩展 |
| 16 | 数据生命周期未定义 | 保留、删除、备份、法务保留 | 按 `company_id` 的保留策略；agent 工作区备份 |
| 17 | 被攻陷 agent 的威胁模型 | 可伪造结果/证据 | 残余风险；签名、序号、交叉验证、审计告警 |
| 18 | 现有单 runner 部署的兼容 | 升级后旧部署不可用 | feature flag；保留 `SUNCROW_RUNNER_URL` 路径 |
| 19 | 完全隔离网段 | 无法实时连接 | 待确认；P3 做 store-and-forward |
| 20 | 协议版本兼容 | 混合版本 panel/agent | 主版本不匹配拒绝；发布支持矩阵 |
| 21 | 任务取消/删除的远端收尾 | 容器、证据、spool 残留 | 15 节 + `kill_task`/`delete_task` |
| 22 | 内网 DNS / NTLM 代理 | 解析失败或认证失败 | 文档化：split DNS、HTTP Basic；NTLM 暂不支持 |
| 23 | Windows worker | PowerShell/.NET/AD 工具跑不了 | 待确认；Linux worker 网络扫描已覆盖大部分场景 |
| 24 | 观测与告警 | agent 离线、采集积压无人知 | P1 最小指标/审计/离线告警；P3 做完整每公司视图和容量趋势 |
| 25 | 证据 manifest 签名与重放 | 证据可被替换/重放 | 13.1：agent 证书签名 + 单调序号 + panel 记录 |
| 26 | 面板单点 | 面板挂了全部停 | 明确非目标；先做备份/恢复 |

### 27.4 残余风险

这些不是靠设计文档能消除的，必须写进部署和运营要求：

- **被攻陷的 agent 可以撒谎。** 哈希只证明“收到的是这份内容”，不证明“内容是真的”。
  需要签名、序号、交叉验证和异常审计，不能把 agent 当完全可信。
- **agent 主机是高价值目标。** rootless Docker 降低影响，但不是完整沙箱；主机被控
  等于该公司的执行点被控。
- **Docker Desktop 不是服务器级运行时。** 休眠、升级、WSL2 重启都会断；适合测试
  窗口，不适合长期节点。长期部署优先 Linux + Docker Engine。
- **网络可达性会漂移。** 路由、ACL、VPN 变化会让“昨天能打”今天不能打；覆盖视图
  必须持续更新，不能当成静态配置。
- **AV/EDR 可能拦截。** 签名降低误报，但不能保证；需要 allowlist 和人工介入路径。
- **Windows 路径/权限边界多。** ADS、UNC、reparse point、长路径、ACL 都要测试，
  不能只靠 `filepath.Clean`。

### 27.5 结论

方案的主干是成立的：反连 agent、任务绑定、scope 在执行点、证据在执行点、企业页
统一组织模型。但“远端工具执行位置”和“TaskFS”是原方案里最容易导致上线后不可用
的两个缺口，已经前置到 P1；授权记录、控制消息、Windows 验收和证据管线也已补齐。

25 节的第 1 个问题已确认：能部署 agent 即视为允许出站到 panel。其余五项已在
47 节转成默认假设和变更边界，不再阻塞协议与 P1 拆解。进入实现前只需业务方
确认剩余默认假设；不确认的项按默认值执行，并在验收记录中标注。

## 28. 工具执行平面（详细）

### 28.1 路由模型

每个工具声明一个执行位置，panel 不猜测：

| 位置 | 含义 | 例子 |
| --- | --- | --- |
| `panel` | 不需要目标网络，访问公网或本地 DB | LLM、planner、report、notify、OSINT |
| `agent` | 需要目标网络，但不能进 worker 容器 | fetch、browser、stdio MCP、PCAP |
| `worker` | 必须在任务容器里执行 | Bash、脚本工具、Python |

工具注册表增加 `execution` 字段；任务创建时做 preflight：

- 任务需要的工具集合 → 需要的 agent 能力集合；
- agent 上报 `capabilities`（`exec`、`taskfs`、`fetch`、`browser`、`mcp`、`pcap`）；
- 能力不匹配时，任务在开始前失败或排队，不能跑到一半才发现。

### 28.2 fetch

agent 侧 `fetch` 服务提供 WebFetch 和 custom HTTP 的等价能力：

- 复用 `intercept.PinnedDialer` 的语义：解析、scope 校验、连接固定 IP；
- 走 agent 的 egress policy，不用 panel 的代理；
- 重定向逐跳检查；
- 请求/响应交给 agent capture，写入证据链路；
- 支持 `HTTP_PROXY` / `HTTPS_PROXY`（Basic 认证），NTLM 暂不支持；
- 面板通过 HTTP over stream 的 `/v1/tasks/{id}/fetch` 发送调用，agent 返回结构化结果。

### 28.3 browser

agent 侧浏览器是 per-agent 服务，不是 panel 的共享 Chromium：

- 每个任务独立 profile，任务结束归档或销毁；
- 只信任该任务的 capture CA；
- 通过 CDP 代理把截图、DOM、控制台、网络事件回传 panel；
- 操作员接管通过 `cdp` 流，一次只允许一个持锁者；
- 浏览器进程绑定任务生命周期，任务取消/删除时强制结束；
- 没有浏览能力的 agent 必须在 preflight 阶段拒绝 browser 任务。

### 28.4 MCP

agent 侧 MCP supervisor：

- stdio MCP 在 agent 上以子进程运行，per-task 或 per-agent 作用域；
- HTTP MCP 按 server 配置选择 panel 或 agent；内网地址只能在 agent；
- MCP 配置和凭据按任务下发，不写入 agent 全局配置；
- 工具列表在连接时缓存并带版本；panel 合并到任务工具目录；
- 子进程崩溃、超时、输出超限都要有明确错误，不能静默重连循环；
- 任务结束时终止所有子进程，清理临时目录和端口。

### 28.5 custom tools

- `script` / `python` 类型继续在 worker 内运行；
- `http` 类型走 agent `fetch`；
- 面板本地执行只允许 `panel` 类型工具；
- 任何工具都不允许在 panel 上“兜底”执行目标网络请求。

### 28.6 降级规则

- agent 能力不足：任务开始前失败，错误写 `missing_capability`。
- 浏览器/MCP 不可用：UI 明确标记“该 agent 不支持”，不自动换到 panel。
- fetch 不可用：WebFetch 工具在该任务中隐藏，而不是调用失败后才提示。

## 29. 凭据下发

### 29.1 原则

- 面板只下发任务级凭据，不下发面板全局密钥。
- 凭据不写 agent 磁盘、不进命令行、不进日志、不进证据。
- 每次 exec 一个短期 lease；任务结束、超时、吊销时立即失效。

### 29.2 Bundle

agent 在 enroll 时额外生成一对 X25519 密钥，专门用于 secret 加密；公钥登记到
`runners.secret_public_key`，私钥存 `<data-dir>/identity/secret.key`，不出主机。
证书密钥只用于 mTLS 签名，**不能拿 ECDSA 公钥当 X25519 用**。

panel 用该 X25519 公钥做混合加密（X25519 + HKDF + AES-256-GCM），bundle 包含：

```json
{
  "lease_id": "uuid",
  "task_id": "42",
  "runner_id": "uuid",
  "issued_at": "...",
  "expires_at": "...",
  "items": [
    {"name": "API_TOKEN", "kind": "env", "value": "..."},
    {"name": "client.pfx", "kind": "file", "value": "base64..."}
  ]
}
```

agent 在内存中解密；`env` 注入 exec 环境，`file` 写入 tmpfs/临时目录并在 exec 后删除。

### 29.3 生命周期

- 面板记录 `secret_leases`：谁、哪个任务、哪个 agent、哪些 secret、何时过期。
- 任务暂停超过 TTL 时，lease 失效；恢复时重新签发。
- 吊销 agent 或任务取消时，发送 `revoke_secrets` 控制消息，agent 立即清除内存中的值。
- secret 密钥轮换与证书轮换分开：换 X25519 密钥后必须重新登记公钥，旧 lease
  立即失效并重新签发。
- agent 启动时扫描并删除上次崩溃残留的 secret 临时文件；Linux 优先 tmpfs，
  Windows 用受 ACL 保护的临时目录。
- 审计只记录 `lease_id` / `secret_id`，不记录值。

### 29.4 注入与脱敏

- 优先 env；不要把 secret 拼进 shell 命令行。
- env 对同主机 root/调试工具可见；高敏感凭据优先 file 型注入，并限制容器权限。
- 文件型 secret 用 `0600`（Linux）或 ACL（Windows），exec 后删除。
- agent 日志、exec 输出、证据采集都要对已知 secret 值做脱敏。
- 模型可见的工具输出必须经过脱敏，不能把 secret 回显给 LLM。

### 29.5 数据模型

```sql
CREATE TABLE secret_leases (
    id          UUID PRIMARY KEY,
    task_id     BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE RESTRICT,
    secret_ids  JSONB NOT NULL,
    issued_at   TIMESTAMPTZ NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ
);
```

## 30. TaskFS 详细设计

### 30.1 目录布局

```text
Linux:   <data-dir>/tasks/<task_id>/     # 默认 /var/lib/suncrow/agent/tasks/<task_id>/
Windows: <data-dir>\tasks\<task_id>\     # 默认 %ProgramData%\Suncrow\agent\tasks\<task_id>\

<task_id>/
├── main/            # 默认工作目录
├── i<run_id>/       # 每次 intent 的运行目录
├── uploads/         # 操作员上传
├── evidence/        # 采集 blob / manifest
└── tmp/             # 临时文件，任务结束清理
```

worker 只挂载 `<task_id>` 到 `/workspace`，容器内路径保持 POSIX。

Kubernetes backend：agent 必须挂载与 worker 相同的 data PVC 到
`<data-dir>/tasks`，TaskFS 直接操作该 PVC；worker pod 用 `subPath=<task_id>`
挂载 `/workspace`。如果 agent 无法挂载该 PVC，就不要声称支持远端文件工具，
preflight 直接拒绝 `taskfs` 能力。

远端模式下，panel 只把“任务相对路径”发给 agent；`SandboxRunInfo.TaskDir` 仅用于
在 panel 侧计算相对路径，不把 panel 主机路径写进 `ExecRequest.Workdir`。

### 30.2 操作

HTTP over stream 上的 `/v1/tasks/{id}/fs/...` 接口提供：

- `Stat`、`List`、`Walk`、`OpenRead`、`OpenWrite`、`Rename`、`Remove`、`Mkdir`；
- 分块 1 MiB，带 offset 和 sha256，可断点续传；
- 读支持 `Range`，写支持 `atomic`（临时文件 + fsync + rename）；
- 大文件设置上限；超过上限直接拒绝，不静默截断。

### 30.3 一致性

- 任务运行时 agent 是唯一源；panel 只读镜像。
- 面板写入（上传、文件工具）通过 TaskFS，带 per-path advisory lock。
- Bash 不受 TaskFS 锁控制，可能和文件工具并发写；panel 检测 mtime/size/hash 变化，
  冲突时提示而不是覆盖。
- 任务暂停时允许操作员写入；任务运行时写操作必须显式确认。

### 30.4 安全

- 根目录约束，拒绝 `..`、绝对路径逃逸、UNC、ADS、设备名、reparse point、符号链接；
- Windows 长路径使用 `\\?\`；
- 文件权限：Linux `0640/0660` 按执行组；Windows ACL 限制到服务账户；
- 工作区不可执行（`noexec` 或等价策略），脚本通过解释器运行。

### 30.5 配额与性能

- 每任务最大字节数、最大文件数、最大单文件；
- agent 磁盘水位低于阈值时拒绝新任务；
- 列表分页、批量 stat、压缩传输；
- 多个文件流并发有上限，避免占满 link。

## 31. 证据完整性与链

### 31.1 Manifest

```json
{
  "task_id": "42",
  "agent_id": "uuid",
  "agent_cert_serial": "...",
  "sequence": 17,
  "prev_manifest_hash": "...",
  "manifest_hash": "...",
  "captured_at": "...",
  "items": [
    {"sha256": "...", "size": 1234, "kind": "http_exchange", "content_type": "..."}
  ],
  "signature_alg": "ECDSA-P256-SHA256",
  "signature": "..."
}
```

`manifest_hash` 是对“去掉 `signature` 字段后的 JSON”做 RFC 8785/JCS 规范化再
SHA-256；agent 用证书私钥对 `manifest_hash` 签名。panel 用已登记证书验签，
检查 serial 未吊销，并把 `manifest_hash` 与原序写入数据库。

证据由 panel 拉取：`GET /v1/tasks/{id}/evidence/manifests?after_seq=N` 和
`GET /v1/tasks/{id}/evidence/blobs/{sha256}`。panel 验签/验哈希/入库后，通过
`evidence_ack` 控制消息回执；agent 收到回执才允许删除本地 manifest。

### 31.2 防重放

- `sequence` 单调递增，`prev_manifest_hash` 形成哈希链；
- agent 持久化每个任务的最后 sequence；重启后继续递增，不重置；
- panel 记录每个任务最后接受的 sequence；
- 重复、跳号超出窗口、链断裂都拒绝并告警；
- panel 收到后回执并记录 receipt hash，agent 才能删除本地 manifest。
- blob 在 panel 校验并落盘后才允许 agent GC；未 ack 的 blob 不能因为任务结束就删。

### 31.3 入库映射

- `evidence_blobs(sha256 PK, size, storage, created_at)`
- `evidence_manifests(id, task_id, runner_id, sequence, prev_hash, signature, created_at)`
- `evidence_snapshot_map(manifest_id, item_sha256, snapshot_id)`
- 现有 `traffic_evidence_snapshots` 和 `finding_traffic_bindings` 继续作为 UI/报告入口；
  通过 mapping 表把远端 item 绑定到 snapshot。

P1 默认 `storage='panel'`，blob 落在 panel 的
`<data-dir>/evidence/blobs/<sha[:2]>/<sha256>`；对象存储接入后只改 blob store
实现，不改 manifest/mapping。`storage='agent'` 只用于“数据不出网”模式，此时
panel 只有摘要，finding 绑定必须带“证据未集中”状态。

### 31.4 完整性与真实性

- 哈希和签名证明“内容没被替换”，不证明“内容是真的”；
- 被攻陷 agent 可以伪造请求/响应；panel 需要交叉验证（目标侧日志、独立探针、人工复核）；
- 报告中标注证据来源 agent 和采集方式，不把远端证据当成绝对真相。

### 31.5 保留与导出

- 按公司配置保留期；
- 导出包含 blob + manifest + 验签结果；
- 法务保留阻止 GC；
- 删除采用 tombstone + 引用计数，不物理删除仍被 finding 引用的 blob。

## 32. 调度、队列与配额

### 32.1 队列状态

```text
unbound → queued → assigned → dispatched → running → done
                        │          │
                        │          ├── paused_runner_offline
                        │          └── needs_attention
                        └── （prepare 失败且未 dispatch 可清绑定重新排队）
```

`finishing` 是请求内瞬态，不单独持久化；如果要展示“收尾中”，由 `running` +
前端派生，不新增枚举。每次状态变化写审计；`queued` 必须带原因
（无 agent、容量不足、授权无效、能力不匹配）。

### 32.2 容量向量

agent 不只按任务数：

- `max_tasks`
- `max_cpu_millis`
- `max_memory_bytes`
- `max_disk_bytes`
- `max_network_mbps`（可选）

任务声明资源需求；调度器做向量加法，放不下就排队。

`runners.capacity` 是调度器看到的并发上限；`runner_quotas.max_tasks` 是 agent
侧硬上限，必须满足 `capacity <= max_tasks`。两者不一致时以更小值为准。

### 32.3 公平性

- 每公司最大并发；
- 每 agent 最大并发；
- 全局最大并发；
- 队列按等待时间 aging，避免小公司饿死；
- 不支持抢占；资源在任务创建时预留。

### 32.4 排水与改派

- `draining` agent 不再接新任务；
- 已排队但未 dispatch 的任务，可改派到同公司兼容 agent，必须显式操作并审计；
- 已 dispatch/running 的任务不改派，等完成或操作员取消；
- P1 不支持运行中任务改派；P2 再做工作区快照和容器状态恢复。
- 任务暂停时释放调度 reservation，但保留容器和工作区；恢复时重新 `prepare`，
  重新做容量/能力检查，避免暂停任务长期占用容量。

## 33. 任务生命周期与控制

### 33.1 消息

| 消息 | 方向 | 作用 |
| --- | --- | --- |
| `prepare` / `release` | panel → agent（HTTP） | 预留/释放任务容量，下发 scope/capabilities |
| `accepted` / `rejected` | agent → panel（HTTP） | 接受或拒绝（容量/能力/授权） |
| `exec` | panel → agent（HTTP） | 执行一次命令，带 `exec_id` |
| `exec_result` | agent → panel（HTTP） | 结果、退出码、耗时、截断标志 |
| `cancel` / `cancelled` | 双向 | 取消并清理 |
| `delete_task` | panel → agent（control） | 删除任务容器/网络/临时文件 |
| `reconcile` | panel → agent（control） | 断线后对齐容器和 exec 状态 |
| `heartbeat` | agent → panel（control） | 健康、容量、版本 |
| `control` | panel → agent（control） | scope/drain/revoke/rotate |

### 33.2 幂等与重试

- `exec_id` 在任务生命周期内唯一；agent 持久化结果索引，重启后仍可查。
- 标记 `retry_safe`：
  - 读操作、扫描、查询：可重试；
  - 写操作、利用、反弹 shell：不可自动重试。
- 不可重试的 exec 在 `dispatched` 后断线，panel 标记 `needs_attention`，不自动重跑。
- 重连后先 `reconcile`，再决定返回缓存结果还是人工确认。

### 33.3 取消与清理

- 取消先发送 `cancel`，agent 终止进程树/容器；
- Linux 用进程组 + SIGTERM/SIGKILL；Windows 用 Job Object；
- 等待宽限期后强制清理；
- 清理容器、网络、临时文件、secret lease、浏览器进程、MCP 子进程；
- 证据先 finalize，再清理工作区（按保留策略）。

### 33.4 孤儿回收

- agent 启动时按 label 扫描自己的容器/网络；
- 有对应任务且未删除 → 接管；
- 无对应任务 → 进入 `orphaned`，等待 panel 确认；
- 超过宽限期且 panel 不可达 → 本地记录并停止，不自动删除证据。

## 34. 主机准备与多 agent

### 34.1 主机基线

| 项 | Linux | Windows |
| --- | --- | --- |
| 版本 | 主流 x86_64/arm64 发行版 | Windows 10/11 21H2+（Docker Desktop）；Server 2019+ 需 WSL2+Docker Engine 或 Linux 跳板机 |
| 资源 | 4 vCPU / 8 GB / 100 GB SSD 起 | 同上 |
| 容器 | Docker Engine 24+（P1）；Kubernetes 后端不进入 P1 验收 | Docker Desktop/WSL2（P1）；原生 Docker Engine 只适用于 P3 Windows worker |
| 时间 | NTP/chrony 同步 | w32time 同步 |
| 网络 | 出站 8443 到 panel，无入站 | 出站 8443 到 panel，无入站 |
| 账户 | 专用用户 + docker 组 | Docker Desktop 同一用户 + `docker-users`；`LocalSystem` 不受支持 |

### 34.2 多 agent 同机

- 所有容器/网络/volume 名称加 `<agent_uuid>` 前缀；
- 工作区、CA、browser profile、MCP 端口按 agent 隔离；
- 一个 agent 的吊销/删除不影响另一个；
- 同机 agent 必须属于不同公司时，额外验证工作区和证据不可互读；
- 做不到隔离就禁止同机，不做“理论支持”。

### 34.3 Docker Desktop 注意事项

- 休眠、WSL2 重启、Docker Desktop 升级都会断链；
- bind mount 性能和权限与 Linux 不同；
- Docker Desktop 只适合测试窗口/受控跳板机，不适合长期生产执行节点；长期节点
  优先 Linux + Docker Engine。
- Docker Desktop 依赖用户会话；用户注销或会话断开后可能不可用。P1 的 Windows
  执行节点必须在测试窗口内保持该用户会话，不能把“服务已启动”当成 Docker 可用。

### 34.4 临时测试窗口 Agent

默认不要求每个子公司常驻 agent。测试开始前由 IT 提供一台受支持的主机或跳板机，
在测试窗口内临时安装 agent；测试结束后排空、吊销并卸载。这样不需要默认建设
DMZ relay，也不需要长期维护每家公司到总部的通道。

前提只有一条：IT 能在这台主机上部署 agent。能部署就视为已经允许 agent 出站
连接 panel 的 `8443`，不再单独论证 VPN、SD-WAN 或 DMZ。

运行前仍要实测两件事，确认的是事实，不是重新讨论“要不要”：

- agent 到 panel `8443` 实际可达；
- agent 到本次 scope 的目标网段实际可达。

panel 实测失败时，按部署/网络故障处理，不启动任务，不回退本地执行；目标不可达
时，preflight 直接拒绝，必须缩小 scope 或更换主机位置后才能启动。

#### 34.4.1 测试前准备

IT 在测试窗口开始前完成：

| 项 | 要求 |
| --- | --- |
| 主机 | 受支持的 Linux 或 Windows，x86_64/arm64 |
| 容器 | Linux：Docker Engine 24+；Windows 10/11：Docker Desktop/WSL2（P1，Linux 容器，保持用户会话）；Server 2019+：WSL2+Docker Engine 或 Linux 跳板机 |
| 时间 | 已同步 NTP，偏差在允许范围内 |
| 出站 | 能访问 panel 的 `8443`；能部署 agent 即视为已开通，实际连通由 `doctor` 校验 |
| 路由 | 能到达本次 scope 的目标网段 |
| 入站 | 不开放任何编排端口；agent 只出站 |
| 账户 | 专用账户；Docker 权限最小化 |

主机准备好后，用 `doctor` 实测并把结果上报 panel，不靠口头确认：

```text
suncrow-runner doctor --check panel,egress,docker,clock,disk
suncrow-runner doctor --check route --to 10.20.0.0/16
```

`route` 检查只做连通性探测，不代表该网段已授权；授权仍由任务的
`company_authorization` 和 scope 决定。

#### 34.4.2 安装与接入

1. 在企业页为该 `company_id` 创建 runner，标签写明临时属性，例如
   `deployment=ephemeral`、`site=company-a-office`、`network=10.20.0.0/16`。
2. 生成一次性 enrollment token；token 绑定该 runner 和公司，短 TTL。
3. 把 `suncrow-runner` / `suncrow-runner.exe` 单文件复制到主机，执行 `enroll`。
4. 操作员在 panel 批准；agent 建立 mTLS link 并进入 `online`。
5. 创建任务前跑 preflight：agent 在线、证书有效、Docker 可用、目标可达、
   磁盘充足、scope 非空。
6. 任务启动后粘住该 runner；断线时任务暂停，不自动迁移，不降级到本地执行。

临时节点同样必须有 `company_id`，不能做成“无公司归属的公共跳板”。同一台机器
如果要在另一个测试窗口服务另一家公司，必须重新 enroll 一个新的 agent 身份，
不能复用旧证书、`data-dir` 或任务工作区。

#### 34.4.3 测试结束与清理

测试结束后按固定顺序收尾，不能直接关机：

1. panel 将该 runner 置为 `draining`，不再接受新任务。
2. 等待运行中的任务结束或由操作员取消；确认证据已 finalize 并上传。
3. `revoke` 该 runner，证书和会话立即失效。
4. 停止并卸载服务；如果本次是临时节点且不再保留数据，在卸载时直接加 `--purge`：
   - Linux：`suncrow-runner service uninstall --purge`；
   - Windows：`suncrow-runner.exe service uninstall --purge`。
5. 如果卸载时没有 purge，则手动清理数据目录：
   - 需要保留本地审计时，先导出再清理；
   - 不需要保留时删除整个 `data-dir`，并确认任务工作区、证据缓存、证书和
     `agent.json` 都已删除；
   - 不能只删二进制而留下证书和任务数据。
6. 在 panel 保留 runner 的吊销记录和审计，不删除历史任务与证据引用。

复用主机前必须确认：旧 `data-dir` 已清理、旧容器/网络/volume 已删除、旧证据
没有残留。做不到隔离就换一台机器，不做“理论上清理干净”。

## 35. 威胁模型与 RBAC

### 35.1 信任边界

| 对象 | 信任级别 | 说明 |
| --- | --- | --- |
| panel | 高 | 持有 DB、CA、LLM 密钥 |
| agent | 中 | 执行点，可能被攻陷；证书可吊销 |
| worker | 低 | 运行不可信工具/目标交互 |
| target | 不可信 | 输出按不可信数据处理 |

### 35.2 威胁与缓解

| 威胁 | 缓解 | 残余风险 |
| --- | --- | --- |
| token 被盗/重放 | 一次性、短 TTL、绑定公司、TLS | 主机被控后可抢用 |
| 恶意 agent 注册 | 操作员批准、证书、审计 | 内部人员风险 |
| agent 被攻陷 | 最小权限、rootless、吊销、证据签名 | 可伪造结果 |
| MITM | mTLS、TLS 1.3、证书固定 | CA 泄漏 |
| 跨公司访问 | company_id 隔离、标签、测试 | 代码缺陷 |
| SSRF 到 panel | link 只允许注册/任务，不做任意代理 | 协议漏洞 |
| 供应链 | 签名镜像/二进制、SBOM、digest | 上游被投毒 |
| DoS | 流上限、配额、背压、限速 | 大规模洪泛 |

### 35.3 RBAC

| 角色 | 权限 |
| --- | --- |
| `admin` | agent 批准/吊销、证书、系统设置、所有公司 |
| `operator` | 创建任务、改 scope、批准 pivot、查看本公司证据 |
| `reviewer` | 只读 findings/证据/报告 |
| `viewer` | 只读任务和资产 |

公司级访问用 `user_company_access(user_id, company_id, role)`。没有授权记录的公司，
operator 不能启动任务。所有特权操作写审计。

现状注意：现有登录仍只认 `auth.password_hash` 和 subject `Suncrow`，
`users` 表尚未接入登录。P1 先把当前登录账户映射为全局 `admin`，并落
`user_roles/user_company_access` 表；公司接口人登录后再启用 per-user 角色。
不要在没有登录迁移的情况下假装已经有多用户 RBAC。

`user_roles` 为空时，现有单账户登录按 admin 处理；一旦写入第一条 `user_roles`，
就必须显式授权，不能再靠“空表即 admin”兜底。

审计写入与状态变更必须在同一数据库事务内；不能先改状态再异步补审计，否则
回滚或崩溃会留下“改了但没记录”的窗口。agent 侧审计追加写本地文件，重连后
回传 panel，失败时保留本地并告警。

`audit_events.before/after` 只存脱敏后的字段；token、secret、请求正文、证书私钥
不得进入审计。

## 36. 数据生命周期与备份

### 36.1 保留

- 任务工作区：默认 30 天；
- 证据 blob：默认 180 天；
- 审计：默认 1 年；
- 公司可配置；法务保留优先。

### 36.2 删除与 GC

- 任务删除 → tombstone；面板和 agent 分别清理；
- evidence blob 用引用计数，仍被 finding 引用时不物理删除；
- agent 工作区删除前确认证据已上传或本地保留策略允许；
- `runner_control_outbox` 只 GC 已 ack 且超过 7 天的行；未 ack 的保留到重放或人工处理；
- 删除操作审计，支持按公司批量清理。
- 有 runner、授权或证据历史的公司不能硬删除；先归档公司，保留 runner、审计和
  证据链引用，避免外键约束把“删公司”变成不可解释的失败。

### 36.3 备份与恢复

- 面板：PostgreSQL + `keys/` + evidence manifest + 对象存储；
- agent：证书/私钥、CA、未上传证据、任务工作区（可选）；
- 恢复后 agent 重连，panel 校验 epoch/serial，重新 `reconcile`；
- CA 私钥丢失视为灾难：已签发 agent 需要重新注册。

## 37. 兼容、离线与发布

### 37.1 兼容

- 功能开关 `SUNCROW_REMOTE_AGENTS=1`；
- 现有 `SUNCROW_RUNNER_URL` 单 runner 路径保持可用；
- 远端模式下健康检查从“全局单 runner”改为“按任务绑定 runner”；没有本地
  runner 时，`runner_id` 非空的任务仍可运行，`runner_id` 为空的任务明确拒绝；
- 新表迁移可回滚；旧任务 `runner_id` 为空时走本地 runner；
- 面板和 agent 协议主版本必须一致，次版本支持 N-1；
- 发布支持矩阵，禁止未测试组合。

### 37.2 离线/隔离网络

如果公司网络完全不能实时连总部：

- agent 本地队列保存任务和结果；
- 结果打包为签名 bundle（manifest + blob + 审计）；
- 通过人工介质导入 panel；
- 限制：不能实时控制、scope 变更延迟、证据时间窗需人工确认。

这是 P3 选项，不是默认路径。

### 37.3 发布

- 二进制：Linux/Windows 签名，校验和，SBOM；
- 镜像：digest 固定，签名，离线 tar；
- 回滚：保留上一版本；Windows 先停服务再替换；
- 升级前必须 drain。

## 38. 可观测性

### 38.1 指标

- link：up/down、RTT、心跳年龄、重连次数；
- 任务：running/queued、exec 延迟、失败率、取消率；
- 采集：capture 积压、上传延迟、blob 大小；
- 资源：CPU/内存/磁盘、容器数、镜像占用；
- 安全：scope 拒绝、认证失败、证书到期、manifest 验签失败。

### 38.2 日志与追踪

- 结构化 JSON，带 `task_id` / `agent_id` / `exec_id`；
- agent 本地环形缓冲，重连后补传；
- secret 值脱敏；
- 审计日志追加写，独立于普通日志。

### 38.3 告警

- agent 离线 > 5 分钟；
- 证书 < 30 天；
- 磁盘 > 85%；
- capture 积压 > 阈值；
- manifest 验签失败/链断裂；
- 同一公司连续 scope 拒绝。

## 39. 测试矩阵

| 类型 | 内容 |
| --- | --- |
| 单元 | 路径校验、manifest 验签、调度器、控制消息、secret 解密 |
| 集成 | 两公司两 agent、断线重连、重复 exec、scope 收窄、文件工具、reachability/preflight |
| Windows | npipe、Docker Desktop 用户上下文、Service 生命周期、路径/ACL、长路径、Job Object |
| 混沌 | agent 中途崩溃、网络分区、时钟偏差、磁盘满、证书过期 |
| 负载 | 50 agent / 500 任务 / GB 级证据 / link 吞吐 |
| 安全 | token 重放、恶意 agent、跨公司访问、路径穿越、UNC/ADS、manifest 篡改 |
| CI | Linux Docker e2e；windows-latest 单元/路径/服务测试；跨平台构建 |

## 40. 需求追踪矩阵

| 需求 | 设计 | 验收 |
| --- | --- | --- |
| 手动放置 agent | 8、18、34 | agent 注册/批准/上线 |
| 只出站 | 4、9、11 | 无入站端口 |
| 每 agent 独立身份 | 8 | 证书轮换/吊销 |
| 任务不串公司 | 6、10、32 | 两公司两 agent 测试 |
| 任务粘住 agent | 10、33 | 断线暂停/重连恢复 |
| scope 执行点强制 | 12、29 | scope 收窄测试 |
| 证据执行点采集 | 13、31 | 哈希/签名/入库 |
| 远端文件可用 | 30 | TaskFS 测试 |
| 远端工具可用 | 28 | fetch/browser/MCP 测试 |
| Linux/Windows | 18、34、39 | Windows 验收 |
| 覆盖视图 | 21、11 | 缺口/越界/已覆盖 |
| 授权与审计 | 12、35、36 | 过期拒绝/审计查询 |
| link 线格式与握手 | 41 | golden fixture、101/relay、重连 |
| agent 单文件与 CLI | 42 | enroll/service/doctor/ACL |
| API 字段与错误码 | 43 | 契约测试、幂等、错误码 |
| UI 状态与权限 | 44 | 卡片/Sheet/覆盖/preflight |
| 迁移与回滚 | 45 | 0037→0042、旧二进制兼容 |
| P1 依赖与工期 | 46 | 退出标准逐项验收 |
| 默认假设 | 47 | 业务确认记录 |
| 隧道选型 | 48 | 不引入 chisel/gost/Stowaway 的评审记录 |

## 41. 链路协议与线格式

本节是 link 的实现契约。目标不是发明一个新隧道，而是把“mTLS + yamux + HTTP”
固定下来，使现有 runner API、`sandbox.Client` 和错误语义可以原样复用。

### 41.1 传输模式

只允许两种传输，二者承载相同的 yamux 会话：

| 模式 | 用途 | 要求 |
| --- | --- | --- |
| `https-upgrade` | 默认；穿过公司防火墙、Nginx/Envoy 等 L7 代理 | 代理必须支持 HTTP/1.1 `101 Switching Protocols`，关闭响应缓冲，空闲超时大于 1 小时 |
| `tls-yamux` | DMZ relay 只做 L4 转发，或代理不支持 101 | relay 只做 TCP/SNI 透传，不终止 mTLS |

ALPN：`https-upgrade` 使用 `http/1.1`，`tls-yamux` 使用 `suncrow-link/1`；
两者都不启用 HTTP/2。

禁止在 DMZ relay 终止 mTLS 后用自定义头“声明”agent 身份。relay 必须是 L4
透传；否则 panel 看到的不是 agent 证书，身份链就断了。

link 入口是独立监听（默认 `:8443`）或反向代理，不复用 `cmd/suncrow` 默认的
`127.0.0.1:8787` 管理端口；不要把管理端口暴露给公司网络。

P1 假定 panel 单实例：在线会话和 link_token 在进程内。多 panel 副本需要共享
会话路由或粘性连接，不在 P1 范围；不要在没有会话路由时水平扩容。

### 41.2 TLS 与证书

- 默认 TLS 1.3；仅兼容旧代理时显式降到 TLS 1.2，TLS 1.1 及以下禁止。
- 双向认证：agent 出示客户端证书，panel 出示服务端证书。
- agent 校验证书链，并固定 bootstrap 时记录的信任锚指纹
  `sha256:<hex>`；默认是内部 panel CA 证书，若 panel 使用公开证书则固定
  服务端 SPKI。不允许 `--insecure-skip-verify`。
- agent 证书：
  - 密钥：ECDSA P-256；
  - URI SAN：`urn:suncrow:agent:<uuid>`；
  - CN：agent 名称，仅用于展示；
  - 有效期 90 天；
  - 由 panel 的 runner CA 签发。
- panel 校验 URI SAN、serial、`runner_certificates` 状态和 `runners.status`；
  任一不匹配都拒绝，不依赖 CN。
- 证书轮换使用当前 mTLS 连接发起；旧证书保留 24 小时重叠窗口。

### 41.3 握手

`https-upgrade` 握手：

```http
GET /v1/agent/link HTTP/1.1
Host: suncrow.hq.example:8443
Connection: Upgrade
Upgrade: suncrow-link/1
X-Suncrow-Agent: 0f4f7d9e-...
X-Suncrow-Epoch: 7
X-Suncrow-Protocol: 1.0
```

panel 返回：

```http
HTTP/1.1 101 Switching Protocols
Connection: Upgrade
Upgrade: suncrow-link/1
X-Suncrow-Session: 5b2c...
X-Suncrow-Protocol: 1.0
X-Suncrow-Heartbeat: 5
X-Suncrow-Max-Streams: 64
```

101 之后立即进入 yamux，不再发送 HTTP 报文。`tls-yamux` 模式跳过 HTTP 报文，
TLS 握手后直接进入 yamux；它只适用于 panel 明确开启的 L4 入口。

`X-Suncrow-Agent/Epoch` 只用于日志和早期拒绝；身份以客户端证书和 Hello 为准，
代理删掉这两个头不影响协议正确性。

握手超时 10 秒。panel 在 101 之前完成证书和 runner 状态检查；epoch 在 Hello
之后检查。101 之前的任何失败都返回普通 HTTP 错误，不建立 yamux。

### 41.4 Hello / Welcome

agent 建立 yamux 后，先开一条 `control` 原始流，发送 Hello：

```json
{
  "type": "hello",
  "protocol": "1.0",
  "agent_id": "0f4f7d9e-...",
  "epoch": 7,
  "boot_id": "2d1a...",
  "version": "1.8.0",
  "backend": "docker",
  "labels": {"network": "office", "region": "cn-east"},
  "capacity": 2,
  "capabilities": ["exec", "taskfs", "fetch"],
  "last_control_seq": 412,
  "started_at": "2026-12-06T10:00:00Z"
}
```

panel 返回 Welcome：

```json
{
  "type": "welcome",
  "protocol": "1.0",
  "session_id": "5b2c...",
  "link_token": "<256-bit-base64url>",
  "heartbeat_seconds": 5,
  "max_streams": 64,
  "max_frame_bytes": 1048576,
  "server_time": "2026-12-06T10:00:01Z"
}
```

规则：

- `agent_id` 必须与证书 URI SAN 一致，否则 `cert_identity_mismatch`。
- 每个会话只允许一条 `control` 流；重复打开按协议错误关闭，不并行处理控制消息。
- `epoch` 单调递增；新 epoch 接管旧会话，旧会话收到 `session_superseded` 后关闭。
- `epoch` 在 `<data-dir>/state/epoch` 持久化并 fsync；克隆数据目录会造成
  epoch 冲突，必须重新 enroll，不能靠复制身份“多开”。
- `last_control_seq` 让 panel 从 outbox 重放未确认控制消息。
- `backend` 为 `docker` 或 `kubernetes`；`capabilities` 是能力协商的唯一来源。
- `link_token` 只存在于本次会话内存中，用于 HTTP-over-stream 的
  `Authorization: Bearer`；重连后换新值；不写日志、不写审计、不落盘。

### 41.5 会话与流

yamux 参数：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `MaxStreamWindowSize` | 1 MiB | 大文件/证据传输吞吐 |
| `KeepAliveInterval` | 30s | 链路级保活 |
| `ConnectionWriteTimeout` | 10s | 防止写阻塞拖死会话 |
| `AcceptBacklog` | 256 | 允许突发建流 |
| `EnableKeepAlive` | true | 与业务心跳分开 |

流的逻辑类型：

| 类型 | 发起方 | 内容 |
| --- | --- | --- |
| `http` | panel | 标准 HTTP/1.1：health、exec、prepare、fs、fetch、evidence |
| `control` | agent 建立，双向 | Hello/Welcome、控制消息、ack、心跳 |
| `log` | agent 或 panel | 执行输出尾部、采集状态 |
| `cdp` | panel | 浏览器 CDP 双向流，P2 |
| `pivot` | panel | 已批准 SOCKS5/端口转发，P3 |

`http` 流不写自定义前导；agent 侧用 `bufio.Reader.Peek(4)` 判断：

- 前 4 字节为 `SCRL`：按 41.6 的原始流处理；
- 否则按 HTTP/1.1 交给 `http.ServeConn`。

实现时用 `bufferedConn` 包装 yamux 流，保证 `Peek` 过的字节仍能被
`http.ServeConn` 读到；不要先 `Read` 掉前 4 字节再直接把裸流交出去。

这样 panel 的 `sandbox.Client` 只需要替换 `DialContext`，请求和响应仍是标准
HTTP，现有路由、状态码、JSON 解析和测试都可以复用。

### 41.6 HTTP over stream

panel 侧每个 runner 一个 `sandbox.Client`：

```text
baseURL = http://<runner_uuid>.agent.invalid
transport.DialContext -> session.OpenStream()
transport.DisableKeepAlives = true
```

- 一个 HTTP 请求占一条 yamux 流，响应结束即关闭；不做跨请求 keep-alive。
- panel 必须等 Welcome 后再发 HTTP；Welcome 之前的流一律拒绝。
- `Host` 固定为 `<runner_uuid>.agent.invalid`，agent 不解析该域名。
- 只使用 HTTP/1.1；link 入口关闭 HTTP/2，避免 `101` 与 h2 的歧义。
- 请求头上限 16 KiB，URL 上限 4 KiB。
- JSON 请求体上限 8 MiB；文件/证据走流式 body，不受此限制。
- 每个请求带 `X-Suncrow-Request-ID`，用于 panel、agent 日志关联。
- `Authorization: Bearer <link_token>` 由 panel 注入；agent 用常量时间比较。
- agent 返回 `429` 时带 `Retry-After`，panel 不立即重试。

agent 侧的 HTTP 路由：

```text
GET    /v1/health
POST   /v1/tasks/{id}/prepare
POST   /v1/tasks/{id}/release
POST   /v1/tasks/{id}/exec
POST   /v1/tasks/{id}/kill
DELETE /v1/tasks/{id}
GET    /v1/tasks/{id}/fs/stat
GET    /v1/tasks/{id}/fs/list
GET    /v1/tasks/{id}/fs/walk
GET    /v1/tasks/{id}/fs/read
PUT    /v1/tasks/{id}/fs/write
POST   /v1/tasks/{id}/fs/mkdir
POST   /v1/tasks/{id}/fs/rename
DELETE /v1/tasks/{id}/fs
POST   /v1/tasks/{id}/fetch
GET    /v1/tasks/{id}/evidence/manifests
GET    /v1/tasks/{id}/evidence/blobs/{sha256}
```

### 41.7 原始流前导与帧

原始流（control/log/cdp/pivot）先发送前导：

```text
magic[4]   = "SCRL"
version    = u8 (1)
kind       = u8 (1=control, 2=log, 3=cdp, 4=pcap, 5=pivot)
flags      = u16
json_len   = u32
json       = UTF-8 JSON，最大 64 KiB
```

之后是帧；Hello 是 control 流前导后的第一帧 `DATA`（JSON）。所有整数使用大端：

```text
length     = u32  // payload 长度，最大 1 MiB
type       = u8   // 1=DATA, 2=ACK, 3=ERROR, 4=PING, 5=PONG, 6=CLOSE
flags      = u8
reserved   = u16
payload    = length bytes
```

- `DATA`：上层协议字节；control 流里是 JSON 控制消息。
- `ACK`：确认收到某个控制 `seq` 或流级消息。
- `ERROR`：JSON `{code,message,retryable,details}`。
- `PING/PONG`：原始流级保活，不替代业务心跳。
- `CLOSE`：优雅关闭；随后关闭 yamux 流。
- TLS 已提供完整性，不额外做 CRC；但文件/证据仍用 SHA-256 内容寻址。

### 41.8 控制消息

`control` 流上的每条消息：

```json
{
  "v": 1,
  "seq": 413,
  "id": "9f2a...",
  "type": "scope_update",
  "sent_at": "2026-12-06T10:02:00Z",
  "body": {}
}
```

agent 回 ack：

```json
{
  "v": 1,
  "seq": 413,
  "id": "9f2a...",
  "type": "ack",
  "status": "applied",
  "applied_seq": 413,
  "error": null
}
```

投递语义：

- `seq` 从 1 开始，0 表示“尚未收到任何控制消息”。
- **at-least-once**，按 `seq` 严格递增处理。
- panel 在数据库事务内 `SELECT ... FOR UPDATE` 锁 `runners` 行，递增
  `runners.control_seq`，再写 `runner_control_outbox`；并发请求不会拿到同一个 seq。
- agent 记录 `last_control_seq`；重连 Hello 带上它，panel 重放未 ack 的消息。
- agent 收到跳号时返回 `control_out_of_order`，不执行后续消息；panel 重放缺口。
- 同一 `id` 重复投递按幂等处理，返回 `duplicate` 并 ack。
- outbox 保留 7 天；agent 的 `last_control_seq` 早于保留窗口时，panel 先发
  `state_snapshot`（当前任务、scope、reservation、lease），再恢复正常增量。

控制类型：

| `type` | body | 说明 |
| --- | --- | --- |
| `scope_update` | `task_id, scope_domains, scope_cidrs, revision` | 立即更新 egress policy，关闭越界连接 |
| `drain` | `reason` | 停止接新任务，已有任务继续 |
| `revoke` | `reason` | 立即关闭链路并拒绝重连 |
| `kill_task` | `task_id, reason` | 终止进程树/容器 |
| `delete_task` | `task_id, purge_workspace` | 清理容器、工作区、临时文件 |
| `rotate_cert` | `not_after` | 触发证书轮换 |
| `reachability_probe` | `targets, timeout_ms` | 重新探活并上报 |
| `revoke_secrets` | `lease_ids` | 清除内存中的 secret |
| `evidence_ack` | `task_id, sequence, manifest_hash` | panel 已验签入库，agent 可 GC |
| `reconcile` | `task_ids, exec_ids, reservations` | 断线后对齐容器、exec、reservation |
| `state_snapshot` | `tasks, scopes, reservations, leases` | outbox 过期后的全量对齐 |

`scope_update.revision` 每个任务单调递增。`ExecRequest` 带 `scope_revision`；
agent 拒绝低于已应用 revision 的 exec，防止旧请求把 scope 改回去。

`state_snapshot` 超过 64 KiB 时必须按 `snapshot_id + part/total` 分片，每片单独
ack；agent 收齐后再应用，避免半截状态。

### 41.9 心跳、超时与重连

| 项 | 值 | 行为 |
| --- | --- | --- |
| 业务心跳 | 5s | 带版本、容量、负载、磁盘、采集积压 |
| 失联判定 | 连续 2 次 | 标记 `offline`（约 10s） |
| 暂停宽限 | 5s | 之后暂停任务，不迁移（总计约 15s） |
| yamux keepalive | 30s | 只判断 TCP 会话 |
| 握手 | 10s | 超时关闭 |
| enroll | 15s | 超时重试，token 不重复使用 |
| HTTP 空闲 | 60s | 单请求超时由任务决定 |
| 重连退避 | 1s–60s | 指数退避 + 20% jitter |
| 时钟偏差 | 5 分钟 | 超过拒绝证书操作 |

心跳 body 至少包含：

```json
{
  "running_tasks": 1,
  "capacity": 2,
  "cpu_millis": 1200,
  "memory_bytes": 734003200,
  "disk_free_bytes": 85899345920,
  "capture_backlog": 0,
  "clock_skew_ms": 42,
  "version": "1.8.0",
  "capabilities": ["exec", "taskfs", "fetch"]
}
```

重连顺序：

1. TLS + 101；
2. Hello（含 `epoch`、`last_control_seq`）；
3. panel 校验证书/状态/epoch；
4. Welcome；
5. 重放控制消息；
6. `reconcile`：对齐容器、reservation、exec 缓存；
7. 恢复暂停任务。

### 41.10 限额与背压

- 每会话最大流数默认 64；每任务最大并发流 16。
- 每 agent 最大并发 exec 由 `capacity` 和 `runner_quotas` 共同决定。
- agent 磁盘水位低于 10% 时拒绝 `prepare`，返回 `runner_disk_low`。
- panel 在 `prepare` 阶段做 admission，不在 exec 阶段才发现容量不足。
- 大文件按 1 MiB 分块；HTTP body 流式传输，不整包进内存。
- 超过上限直接拒绝，不静默截断；截断只允许出现在明确的日志字段并带
  `truncated=true`。

### 41.11 版本协商

- `protocol` 使用 `major.minor`；panel 和 agent 主版本必须一致。
- 次版本支持 N-1：panel 可以接受低一个次版本的 agent，但能力以 agent 上报为准。
- 主版本不匹配：HTTP `426 Upgrade Required`，body 带
  `{code:"protocol_major_mismatch", min_supported, max_supported}`。
- 未知的 `capabilities` 条目忽略；任务要求的未知能力在 `prepare` 阶段拒绝。
- 所有帧、Hello、Welcome、控制消息都有 golden fixture；协议改动必须更新
  fixture 和 39 节测试矩阵。

### 41.12 最小握手时序

```text
Agent                         Panel
  |---- TLS 1.3 mTLS ----------->|
  |---- GET /v1/agent/link ------>|
  |<--- 101 + session headers ----|
  |==== yamux session ============|
  |---- control stream ---------->|
  |---- Hello ------------------->|
  |<--- Welcome + link_token -----|
  |<--- HTTP /v1/health ----------|
  |---- 200 OK ------------------>|
  |<--- control scope_update -----|
  |---- ack --------------------->|
```

## 42. Agent 单文件交付契约

### 42.1 产物边界

agent 是**单个可执行文件**，不是把所有运行时都塞进一个文件：

| 内容 | 是否在二进制内 | 说明 |
| --- | --- | --- |
| link、TLS、yamux、控制循环 | 是 | Go 静态链接 |
| TaskFS、fetch、本地 API | 是 | 同一个进程 |
| Docker/Kubernetes 客户端 | 是 | 通过 socket/API 调用 |
| worker / egress / capture 镜像 | 否 | 外部镜像，按 digest 固定 |
| 浏览器、MCP server | 否 | 外部镜像或宿主机进程，P2 |
| CA 证书、agent 证书、私钥 | 否 | 首次 enroll 生成，存数据目录 |

构建参数：

```text
CGO_ENABLED=0
GOOS=linux   GOARCH=amd64|arm64  -> suncrow-runner
GOOS=windows GOARCH=amd64        -> suncrow-runner.exe
```

不依赖 Go/Python/Node 运行时，不需要 DLL、脚本或用户编辑的配置文件。唯一外部
运行时依赖是 Docker（或 Kubernetes）和 worker/egress 镜像。

发布时 worker/egress 镜像必须写 digest（`image@sha256:...`）；`latest` 或可变 tag
只允许开发环境，否则 agent 升级后行为和证据不可复现。

P1 的远端 agent 以**主机服务/进程**运行，直接访问主机 Docker socket；现有
`docker-compose.yml` 里的 `suncrow-runner` 容器继续服务 panel 本地/单 runner
模式。两者可以共用代码，但不要把远端 agent 塞进需要共享 `./data/tasks` 的
compose 容器里。

### 42.2 数据目录

`--data-dir` 是**该 agent 自己的根目录**。同机多 agent 必须使用不同目录；
不要靠同一个目录里的子目录区分，否则 ACL、锁和清理会互相影响。

Linux 默认：`/var/lib/suncrow/agent`
Windows 默认：`%ProgramData%\Suncrow\agent`

```text
<data-dir>/
├── agent.json                 # 非敏感状态，0600/ACL
├── identity/
│   ├── agent.crt
│   ├── agent.key              # 0600/ACL，DPAPI 可选
│   ├── secret.key             # X25519，0600/ACL
│   └── panel-ca.pem
├── state/
│   ├── epoch                   # 单调递增
│   ├── control.seq             # 最后应用的 control seq
│   ├── reservations.json       # prepare 预留，重启恢复
│   └── local.token             # 本地管理 API
├── tasks/<task_id>/
│   ├── main/
│   ├── i<run_id>/
│   ├── uploads/
│   ├── evidence/
│   └── tmp/
├── evidence/
│   ├── manifests/
│   └── blobs/<sha256[:2]>/<sha256>
├── spool/exec/                 # 断线期间的 exec 结果
├── logs/
├── browser/                    # P2，per-task profile
└── mcp/                        # P2，per-task 临时配置
```

`agent.json` 只存非敏感状态，示例：

```json
{
  "schema": 1,
  "agent_id": "0f4f7d9e-...",
  "panel_url": "https://suncrow.hq.example:8443",
  "ca_fingerprint": "sha256:...",
  "transport": "https-upgrade",
  "runtime": {
    "backend": "docker",
    "docker_endpoint": "unix:///var/run/docker.sock",
    "workspace_root": "/var/lib/suncrow/agent/tasks",
    "worker_image": "suncrow-worker@sha256:...",
    "egress_image": "suncrow-egress@sha256:..."
  },
  "labels": {"network": "office"},
  "capacity": 2,
  "epoch": 7,
  "enrolled_at": "2026-12-06T10:00:00Z",
  "cert_not_after": "2027-03-06T10:00:00Z"
}
```

enrollment token 不写入 `agent.json`，不写入服务参数，不写入日志。私钥永远
不离开主机；panel 只保存证书、serial 和 fingerprint。

### 42.3 子命令

```text
suncrow-runner enroll    # 一次性注册，写证书和 agent.json
suncrow-runner run       # 前台运行 link（默认）
suncrow-runner service   # install|uninstall|start|stop|status
suncrow-runner status    # 本机状态，--json 供支持使用
suncrow-runner doctor    # 网络、证书、Docker、磁盘、时钟、路由自检
suncrow-runner version
```

兼容性：不带子命令时等价于 `run`，保持现有 `cmd/suncrow-runner` 的启动方式。
`run` 在 `agent.json` 不存在时失败，不自动 enroll，避免误把未注册节点接入。

`doctor` 的检查项可组合：

```text
suncrow-runner doctor --check panel,egress,docker,clock,disk
suncrow-runner doctor --check route --to 10.20.0.0/16
```

`route` 检查只验证到目标网段的连通性，不改变授权；没有
`company_authorization` 的任务仍然不能启动。`doctor` 退出码非 0 时，UI 的
preflight 必须显示对应阻断原因，不能只显示“agent 在线”。

### 42.4 参数与环境变量

优先级：命令行 > 环境变量 > `agent.json` > 默认值。

| 参数 | 环境变量 | 用于 | 说明 |
| --- | --- | --- | --- |
| `--panel` | `SUNCROW_PANEL_URL` | enroll | 例如 `https://panel:8443` |
| `--ca-fingerprint` | `SUNCROW_PANEL_CA_FINGERPRINT` | enroll | `sha256:<hex>`，必填 |
| `--token` | `SUNCROW_ENROLL_TOKEN` | enroll | 一次性 token；不落盘 |
| `--token-file` | `SUNCROW_ENROLL_TOKEN_FILE` | enroll | 推荐，避免 shell history |
| `--token-stdin` | — | enroll | 从 stdin 读，适合自动化 |
| `--data-dir` | `SUNCROW_AGENT_DATA_DIR` | 全部 | agent 根目录 |
| `--name` | `SUNCROW_AGENT_NAME` | enroll | 展示名，3–64 字符 |
| `--label` | `SUNCROW_AGENT_LABELS` | enroll | 可重复，`k=v` |
| `--capacity` | `SUNCROW_AGENT_CAPACITY` | enroll | 1–64，默认 1 |
| `--transport` | `SUNCROW_LINK_TRANSPORT` | run | `https-upgrade`/`tls-yamux` |
| `--proxy` | `HTTPS_PROXY` | run | HTTP CONNECT，Basic 认证 |
| `--backend` | `SUNCROW_RUNNER_BACKEND` | run | `docker`（P1）/ `kubernetes`（代码路径，P1 不验收） |
| `--docker-endpoint` | `DOCKER_HOST` / `SUNCROW_DOCKER_SOCK` | run | `unix://` 或 `npipe://` |
| `--worker-image` | `SUNCROW_WORKER_IMAGE` | run | 默认固定 digest，不以 `latest` 部署 |
| `--egress-image` | `SUNCROW_EGRESS_PROXY_IMAGE` | run | 默认固定 digest |
| `--workspace-root` | `SUNCROW_WORKSPACE_ROOT` | run | 默认 `<data-dir>/tasks`；K8s PVC 挂载点 |
| `--audit-root` | `SUNCROW_AUDIT_ROOT` | run | 默认 `<data-dir>/audit` |
| `--task-dns` | `SUNCROW_TASK_DNS` | run | worker DNS，逗号分隔；不是安全边界 |
| `--http-addr` | `SUNCROW_AGENT_HTTP_ADDR` | run | 默认 `127.0.0.1:8789`；`off` 关闭 |
| `--log-level` | `SUNCROW_LOG_LEVEL` | run | `debug` / `info` / `warn` / `error` |
| `--log-format` | `SUNCROW_LOG_FORMAT` | run | `json` / `text` |
| `--service-name` | `SUNCROW_SERVICE_NAME` | service | 默认 `SuncrowRunner` |
| `--check` | — | doctor | 逗号分隔：`panel,egress,docker,clock,disk,route` |
| `--to` | — | doctor | `route` 检查的目标 CIDR |

不支持 `--insecure` / `--skip-verify`。需要内网自签 CA 时，用
`--ca-fingerprint` 固定，而不是关闭校验。

`enroll` 缺少 `--ca-fingerprint` 直接失败；`run` 从 `agent.json` 读取，缺失也
失败。没有“先连上再补信任”的路径。

### 42.5 enroll 流程

```bash
sudo ./suncrow-runner enroll \
  --panel https://suncrow.hq.example:8443 \
  --ca-fingerprint sha256:... \
  --token-file /dev/stdin \
  --data-dir /var/lib/suncrow/agent \
  --name company-a-office \
  --label network=office \
  --capacity 2
```

步骤：

1. 生成本地 ECDSA P-256 密钥和 CSR，另生成 X25519 secret 密钥对；两个私钥都
   不离开主机。
2. 通过 TLS 调用 `POST /v1/agent/enroll`，提交 token、CSR、secret 公钥、版本、
   labels、capacity。
3. panel 校验 token 哈希、TTL、单次使用和绑定的 `runner_id`。
4. panel 签发证书，写入 `runner_certificates`，标记 token 已用；runner 仍为
   `pending`，不能建立 link。
5. agent 写入 `agent.crt`、`agent.key`、`panel-ca.pem`、`agent.json`，退出码 0，
   提示“等待操作员批准”。
6. 操作员批准后，agent 的 `run` 循环从 403 变为 101，状态进入 `online`。

token 已用、过期或不匹配时，enroll 失败且不覆盖已有身份。已存在 `agent.json`
时 enroll 默认拒绝；轮换用 `POST /v1/agent/renew`，不要重新 enroll。

### 42.6 服务安装

先完成 `enroll` 并确认 `agent.json` 存在，再安装服务；服务启动只读状态，不接受
token 参数。`service install` 可以接收 `--backend/--docker-endpoint/--worker-image`
等运行参数，并写入 `agent.json.runtime`；服务命令行只保留 `run --data-dir ...`，
避免 Windows 服务命令行过长和敏感参数泄漏。

Linux：

```bash
sudo ./suncrow-runner service install \
  --data-dir /var/lib/suncrow/agent
sudo systemctl status suncrow-runner
```

生成的 unit 关键项：

```ini
[Service]
ExecStart=/usr/local/bin/suncrow-runner run --data-dir /var/lib/suncrow/agent
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStopSec=45
NoNewPrivileges=true
```

Windows：

```powershell
.\suncrow-runner.exe service install --data-dir "C:\ProgramData\Suncrow\agent"
.\suncrow-runner.exe service start
```

Windows Service 关键点：

- 服务名默认 `SuncrowRunner`，显示名 `Suncrow Remote Runner`。
- 可执行路径使用当前二进制的绝对路径（不硬编码 `/usr/local/bin`），和
  `--data-dir` 一起写入服务配置；token 绝不写入服务参数。
- Docker Desktop 场景的服务账户必须是运行 Docker Desktop 的同一用户，
  `LocalSystem` 不接受；原生 Windows Docker Engine（P3 Windows worker）才使用
  专用账户 + `docker-users` 组。
- 停止时先 drain 30 秒，再关闭 link；超时后强制退出。
- `service uninstall` 不删除数据目录；`--purge` 才删除，且二次确认。

### 42.7 本地管理面

link 模式下本地 HTTP API 只监听 loopback（默认 `127.0.0.1:8789`），或者关闭。
它不用于 panel 调用，只用于本机运维：

```text
GET  /v1/health
GET  /v1/status
POST /v1/drain
POST /v1/reload
```

本地 API 使用 `<data-dir>/state/local.token`，权限 0600/ACL；每次启动可轮换。
Windows 可选 named pipe `\\.\pipe\suncrow-runner-<uuid>`，不开放 TCP。

### 42.8 日志与退出码

日志为结构化 JSON，默认写 `<data-dir>/logs/agent.log` 和 stderr；secret 值、
token、私钥、请求正文中的凭据必须脱敏。审计事件独立追加写，不混在普通日志。

| 退出码 | 含义 |
| --- | --- |
| 0 | 正常 |
| 2 | 参数/配置错误 |
| 3 | enroll 失败（token 过期/已用/不匹配） |
| 4 | 认证失败（证书/CA/serial） |
| 5 | Docker/Kubernetes 不可用 |
| 6 | 磁盘不足或数据目录不可写 |
| 7 | 协议版本不兼容 |
| 8 | 服务安装/启动失败 |

### 42.9 升级与回滚

- 发布物：二进制 + sha256 + 签名 manifest + SBOM。
- 升级 manifest 由 release key 签名；agent 内置对应公钥，不能接受“panel 说
  这个包可信”但不验签的包。
- 升级前必须 `drain`，任务运行中不静默替换。
- Linux：下载到临时文件，校验签名，原子 rename，重启 systemd。
- Windows：停止服务，替换 `suncrow-runner.exe`，保留 `.old`，启动并 `doctor`；
  失败则回滚 `.old`。
- P1 只做手动/脚本升级；自动更新是 P3，且必须签名、固定版本、可回滚。

## 43. API 契约

### 43.1 通用约定

- 面板 API 沿用现有登录态/Token 中间件；新增接口只增加角色检查，不另建认证体系。
- agent 接口只接受 mTLS；`/v1/agent/enroll` 是唯一允许“有 token、无客户端证书”的入口。
- 时间统一 RFC 3339 UTC；ID 统一字符串，UUID 不暴露数据库自增细节。
- JSON 请求体上限 8 MiB；文件/证据走流式 body。
- 列表分页：`limit` 默认 50、最大 200；`cursor` 为不透明字符串；响应返回
  `next_cursor`，没有更多时为 `null`。
- 条件更新：`GET` 返回 `ETag`；`PATCH`/`approve` 可带 `If-Match`，不匹配返回 409。
- 幂等：
  - `approve`、`drain`、`revoke` 对已处于目标状态的 runner 返回 200，不报错；
  - `enrollment-token` 每次生成新 token，并使旧 token 失效；
  - `exec` 用 body 内的 `exec_id` 去重，见 43.5。
- 错误体：

```json
{
  "error": "human readable",
  "code": "runner_offline",
  "retryable": true,
  "details": {},
  "request_id": "req-..."
}
```

现有 `{"error": "..."}` 客户端仍可读取 `error` 字段；`code` 是新增的机器可读字段。

### 43.2 Runner DTO

```json
{
  "id": "0f4f7d9e-...",
  "name": "company-a-office",
  "company_id": 101,
  "status": "online",
  "desired_state": "active",
  "labels": {"network": "office", "region": "cn-east"},
  "capacity": 2,
  "running_tasks": 1,
  "quota": {"max_tasks": 2, "max_cpu_millis": 4000, "max_memory_bytes": 8589934592, "max_disk_bytes": 107374182400},
  "version": "1.8.0",
  "backend": "docker",
  "platform": "linux/amd64",
  "capabilities": ["exec", "taskfs", "fetch"],
  "cert_serial": "3a:...",
  "cert_fingerprint": "sha256:...",
  "cert_not_after": "2027-03-06T10:00:00Z",
  "last_seen_at": "2026-12-06T10:02:00Z",
  "last_error": "",
  "last_epoch": 7,
  "reachability": [
    {"cidr": "10.10.0.0/16", "source": "declared", "last_verified_at": "...", "latency_ms": 12}
  ],
  "created_at": "2026-12-06T09:00:00Z"
}
```

创建请求：

```json
{
  "company_id": 101,
  "name": "company-a-office",
  "labels": {"network": "office"},
  "capacity": 2
}
```

校验：

- `company_id` 必须存在；
- `name` 3–64 字符，同一公司内唯一；
- `labels` 最多 16 个键值，键/值各 1–64 字符；
- `capacity` 1–64；
- 未给 `quota` 时，`quota.max_tasks` 默认等于 `capacity`；其余资源上限为空表示
  不额外限制；
- 创建后状态为 `pending`，不自动生成 token；token 由单独接口生成。

### 43.3 面板接口

| 方法/路径 | 请求 | 响应 | 说明 |
| --- | --- | --- | --- |
| `POST /api/runners` | 创建请求 | 201 RunnerDTO | 需要 admin |
| `GET /api/runners` | `company_id,status,label,limit,cursor` | `{items,next_cursor}` | 跨公司运维 |
| `GET /api/runners/{id}` | — | RunnerDTO + `audit_tail` | 详情 |
| `PATCH /api/runners/{id}` | `{name?,labels?,capacity?,quota?}` | RunnerDTO | 运行中改容量只影响新任务 |
| `POST /api/runners/{id}/enrollment-token` | `{}` | `{token,expires_at,command_linux,command_windows}` | token 只显示一次 |
| `POST /api/runners/{id}/approve` | `{expected_cert_serial?,note?}` | RunnerDTO | pending；approved/online 幂等 |
| `POST /api/runners/{id}/reject` | `{reason}` | RunnerDTO | 终态，作废 token/证书 |
| `POST /api/runners/{id}/drain` | `{reason}` | RunnerDTO | 立即停止接新任务 |
| `POST /api/runners/{id}/revoke` | `{reason}` | RunnerDTO | 关闭 link，吊销证书 |
| `POST /api/runners/{id}/rotate-cert` | `{}` | `{queued:true}` | 通过控制消息触发 |
| `GET /api/runners/{id}/audit` | `limit,cursor` | `{items,next_cursor}` | 审计事件 |

`PATCH` 不允许改 `company_id`；`capacity` 不能低于当前运行任务数；labels 变更只
影响新调度，已绑定任务不重算；`quota.max_tasks` 必须 `>= capacity`。

`drain` 写 `desired_state=draining` 并停止新任务；`revoke` 写
`desired_state=revoked`，是终态，重连也不恢复。

`approve` 对 `approved/online` 幂等返回 200；对 `pending` 要求已有
`cert_serial`，否则返回 409 `runner_not_enrolled`；对 `draining/revoked`
返回 409。`approve` 不会把已吊销节点复活。

`reject` 只用于 `pending`；作废 token、吊销已签发的证书并进入 `revoked`，不删除
审计和已产生的 enrollment 记录。

`enrollment-token` 的 `command_linux` 示例：

```bash
sudo ./suncrow-runner enroll --panel https://panel:8443 \
  --ca-fingerprint sha256:... --token-file /dev/stdin \
  --data-dir /var/lib/suncrow/agent --name company-a-office
```

`command_windows` 使用 `suncrow-runner.exe` 和 Windows 数据目录。token 只在
响应中出现一次，不写入审计、日志或浏览器本地存储。

### 43.4 公司与授权接口

```text
GET  /api/companies/{id}/summary
GET  /api/companies/{id}/runners
GET  /api/companies/{id}/coverage
GET  /api/companies/{id}/authorizations
POST /api/companies/{id}/authorizations
POST /api/companies/{id}/authorizations/{authorization_id}/revoke
```

`summary`：

```json
{
  "company_id": 101,
  "assets": 12,
  "scope_rules": 3,
  "runners": {"online": 2, "total": 3, "pending": 1},
  "coverage": {"covered": 3, "gaps": 1, "overreach": 0},
  "tasks": {"running": 2, "queued": 1, "paused": 0},
  "authorization": {"status": "active", "ends_at": "2026-12-31T00:00:00Z"},
  "alerts": ["cert_expiring:0f4f7d9e"]
}
```

`coverage`：

```json
{
  "company_id": 101,
  "rows": [
    {
      "cidr": "10.10.0.0/16",
      "authorized": true,
      "runner_ids": ["0f4f7d9e-..."],
      "status": "covered",
      "last_verified_at": "2026-12-06T10:00:00Z"
    },
    {
      "cidr": "10.20.0.0/16",
      "authorized": true,
      "runner_ids": [],
      "status": "gap",
      "last_verified_at": null
    },
    {
      "cidr": "172.16.0.0/16",
      "authorized": false,
      "runner_ids": ["..."],
      "status": "overreach",
      "last_verified_at": "..."
    }
  ]
}
```

授权创建请求：

```json
{
  "authorized_by": "张三",
  "authorization_ref": "SEC-2026-0123",
  "starts_at": "2026-12-01T00:00:00Z",
  "ends_at": "2026-12-31T23:59:59Z",
  "document_url": "https://...",
  "scope_snapshot": {}
}
```

校验：

- `ends_at > starts_at`；
- 同一公司 `authorization_ref` 唯一；
- 创建/撤销需要 admin 或该公司 operator；
- 任务启动时只认 `active` 且 `now()` 在窗口内的记录；
- 撤销写 `revoked_at/revoked_by`，不删除历史。

### 43.5 任务执行接口

```text
GET  /api/tasks/{id}/execution
POST /api/tasks/{id}/execution/retry
```

`GET` 响应：

```json
{
  "task_id": "42",
  "company_id": 101,
  "runner_id": "0f4f7d9e-...",
  "execution_state": "running",
  "scope_revision": 17,
  "required_capabilities": ["exec", "taskfs"],
  "missing_capabilities": [],
  "last_error": null
}
```

`retry` 只允许 `needs_attention` 且 `retry_safe=true` 的执行；否则 409，返回
`exec_not_retry_safe`。

### 43.6 Agent 接口

`POST /v1/agent/enroll`：

```json
{
  "token": "...",
  "csr_pem": "-----BEGIN CERTIFICATE REQUEST-----...",
  "secret_pubkey": "<base64-x25519-public-key>",
  "version": "1.8.0",
  "labels": {"network": "office"},
  "capacity": 2,
  "platform": "linux/amd64"
}
```

响应：

```json
{
  "runner_id": "0f4f7d9e-...",
  "cert_pem": "-----BEGIN CERTIFICATE-----...",
  "ca_pem": "-----BEGIN CERTIFICATE-----...",
  "cert_not_after": "2027-03-06T10:00:00Z",
  "status": "pending"
}
```

`POST /v1/agent/renew`：mTLS + 新 CSR，响应同 enroll，但不返回 token，不改
`runner_id`。`GET /v1/agent/link`：见 41.3。

### 43.7 Runner 内部接口

`POST /v1/tasks/{id}/prepare`：

```json
{
  "company_id": 101,
  "scope_domains": ["example.com"],
  "scope_cidrs": ["10.10.0.0/16"],
  "scope_revision": 17,
  "required_capabilities": ["exec", "taskfs"],
  "resources": {"cpu_millis": 1000, "memory_bytes": 1073741824, "disk_bytes": 5368709120},
  "ttl_seconds": 300
}
```

响应：

```json
{
  "accepted": true,
  "reservation_id": "uuid",
  "expires_at": "...",
  "capabilities": ["exec", "taskfs"],
  "reason": ""
}
```

拒绝时按错误码返回 HTTP 400/409/429/507：`runner_scope_invalid`=400、
`runner_busy`=429、`runner_disk_low`=507，其余=409。`release` 释放 reservation；
过期 reservation 自动回收。同一 `task_id + scope_revision` 重复 `prepare` 返回
同一个 reservation，不重复占容量。第一次 `exec` 把 reservation 转为 running；
任务结束/取消/暂停时释放，暂停恢复需重新 `prepare`。

`POST /v1/tasks/{id}/exec` 在现有 `ExecRequest` 上增量：

```json
{
  "argv": ["bash", "-c", "..."],
  "workdir": "/workspace",
  "timeout_ms": 60000,
  "env": {},
  "scope_domains": ["example.com"],
  "scope_cidrs": ["10.10.0.0/16"],
  "exec_id": "uuid",
  "retry_safe": false,
  "secret_lease_id": "uuid",
  "scope_revision": 17
}
```

规则：

- `exec_id` 必填；同一任务生命周期内去重，结果索引持久化到任务删除；重试返回
  缓存结果并带 `"replayed": true`。
- `retry_safe=false` 的 exec 在 dispatch 后断线，panel 标 `needs_attention`，
  不自动重跑。
- `scope_revision` 低于 agent 已应用值时返回 409 `stale_scope_revision`。
- `secret_lease_id` 只引用 panel 已下发的 lease，agent 不接受明文 secret 扩展。

`GET /v1/tasks/{id}/fs/...`：

- 路径一律是任务相对路径，例如 `main/report.txt`；
- 返回 `ETag`（sha256 + size + mtime）、`X-Suncrow-Sha256`、`X-Suncrow-Size`；
- 写入必须带 `X-Suncrow-Sha256`，支持 `If-Match`；冲突返回 409；
- `Range` 读取、1 MiB 分块、原子写（临时文件 + fsync + rename）；
- 超出配额返回 413 `taskfs_quota_exceeded`，不截断。

`POST /v1/tasks/{id}/fetch`：

```json
{
  "method": "GET",
  "url": "https://intranet.example/api",
  "headers": {"Accept": "application/json"},
  "body_base64": "",
  "timeout_ms": 30000,
  "follow_redirects": true
}
```

响应包含 `status`、`headers`、`body_base64`、`truncated`、`capture_id`。超过
8 MiB 的响应应改用文件下载接口，不把大 body 塞进 JSON。

证据接口是 panel 拉取，不是 agent 推送：

```text
GET /v1/tasks/{id}/evidence/manifests?after_seq=17
GET /v1/tasks/{id}/evidence/blobs/{sha256}
```

panel 验签、验哈希、写库后，通过 `evidence_ack` 控制消息告诉 agent 可以 GC。

### 43.8 错误码

| `code` | HTTP | 含义 | 可重试 |
| --- | --- | --- | --- |
| `runner_not_found` | 404 | runner 不存在 | 否 |
| `runner_not_enrolled` | 409 | 尚无证书，不能批准 | 否 |
| `runner_offline` | 409 | 无活动 link | 是 |
| `runner_busy` | 429 | 容量不足 | 是 |
| `runner_disk_low` | 507 | 磁盘不足 | 是 |
| `runner_capability_missing` | 409 | 能力不匹配 | 否 |
| `runner_scope_invalid` | 400 | scope 格式/范围非法 | 否 |
| `runner_target_unreachable` | 409 | agent 无法到达 scope 目标或缺少新鲜可达性 | 否 |
| `runner_scope_violation` | 403 | 出站被 scope 拒绝 | 否 |
| `runner_protocol_mismatch` | 426 | 协议主版本不兼容 | 否 |
| `runner_cert_revoked` | 403 | 证书已吊销 | 否 |
| `cert_identity_mismatch` | 403 | Hello 与证书 SAN 不一致 | 否 |
| `control_out_of_order` | 409 | 控制消息跳号 | 是 |
| `task_unbound` | 409 | 任务未绑定 runner | 否 |
| `task_already_bound` | 409 | 已绑定其他 runner | 否 |
| `company_required` | 409 | 远程任务缺少 `company_id` | 否 |
| `authorization_missing` | 403 | 无有效授权 | 否 |
| `authorization_expired` | 403 | 授权过期/撤销 | 否 |
| `taskfs_path_invalid` | 400 | 路径穿越/非法路径 | 否 |
| `taskfs_not_found` | 404 | 文件不存在 | 否 |
| `taskfs_conflict` | 409 | ETag/并发写冲突 | 否 |
| `taskfs_quota_exceeded` | 413 | 超出配额 | 否 |
| `exec_not_retry_safe` | 409 | 不可安全重试 | 否 |
| `exec_in_progress` | 409 | 同 exec_id 正在执行 | 是 |
| `stale_scope_revision` | 409 | scope revision 过期 | 否 |
| `manifest_replay` | 409 | 证据序号重放 | 否 |
| `manifest_broken_chain` | 409 | 哈希链断裂 | 否 |

### 43.9 一次任务启动的调用顺序

```text
UI/API: create task
  -> panel: check company_authorizations
  -> panel: freeze scope, compute required_capabilities
  -> scheduler: choose runner by company/labels/capacity/reachability
  -> panel: write tasks.runner_id, execution_state=assigned
  -> agent: POST /v1/tasks/{id}/prepare
  -> panel: execution_state=dispatched
  -> agent: POST /v1/tasks/{id}/exec (exec_id)
  -> panel: execution_state=running
  -> agent: result + evidence
  -> panel: execution_state=done / paused_runner_offline / needs_attention
```

任何一步失败都不回退到 panel 本地执行；错误进入 `last_error`，UI 展示原因和
可执行动作（重试、补授权、装 agent；仅未 dispatch 时可重新选 runner，已 dispatch
不换）。

## 44. UI 契约

### 44.1 路由与导航

```text
/function/companies                 企业列表 + 执行摘要
/function/companies?company=101     打开某公司的执行 Sheet（阶段 1）
/function/companies/[id]            企业详情（阶段 2，API 不变）
/system/runners                     跨公司执行节点运维
```

侧边栏只增加 `系统 → 执行节点`，不增加“子公司”“网段”“执行节点管理”等重复入口。
企业页仍是唯一组织入口。

### 44.2 企业列表卡片

每张卡片保留现有名称/Logo/资产数/范围数，并增加只读执行摘要：

```text
公司 A
12 资产 · 3 项范围
执行  2 在线 / 3 节点 · 覆盖 3/4 网段 · 1 个缺口
[打开] [管理执行]
```

字段与状态：

| 字段 | 来源 | 空值/异常 |
| --- | --- | --- |
| 在线/总节点 | `summary.runners` | 0/0 显示“未配置执行节点” |
| 覆盖 | `summary.coverage.covered / (covered+gaps)` | 无授权范围显示“未设置范围” |
| 缺口 | `summary.coverage.gaps` | >0 用警示色，可点进覆盖视图 |
| 越界 | `summary.coverage.overreach` | >0 用危险色，跳 scope 编辑器 |
| 授权 | `summary.authorization` | 缺失/过期显示“授权无效”，禁止新建任务 |

卡片不显示 token、证书指纹、内网 IP 明细；这些只在 Sheet/详情和全局运维页。

### 44.3 企业执行 Sheet

阶段 1 使用 `Sheet`，宽度不小于 720px；三个 tab：

| Tab | 内容 | 空状态 |
| --- | --- | --- |
| 执行节点 | 该公司 runner 列表、创建向导、批准/排水/吊销 | “还没有执行节点” + 创建按钮 |
| 覆盖视图 | 授权 vs 可达矩阵 | “先添加 scope 或执行节点” |
| 授权 | `company_authorizations` 列表、新建、撤销 | “没有有效授权，任务不能启动” |

阶段 2 迁移到企业详情页时，tab 名称和字段不变。

### 44.4 执行节点表

| 列 | 内容 | 交互 |
| --- | --- | --- |
| 名称 | `name` | 点开详情 |
| 状态 | `pending/approved/online/draining/offline/revoked` | 颜色 + tooltip 原因 |
| 意图 | `active/draining/revoked` | 与状态分开展示，避免“离线=没排水” |
| 标签 | `network=office` 等 chips | 过滤 |
| 后端 | `docker/kubernetes` | 只读 |
| 平台 | `platform` | 只读 |
| 版本 | `version` | 低于最低版本标黄 |
| 容量 | `running_tasks/capacity` | 进度条 |
| 心跳 | `last_seen_at` | 超过 15s 标黄，超过 60s 标红 |
| 证书 | `cert_not_after` | <30 天标黄，过期标红 |
| 可达 | `reachability` 数量 | 点开 CIDR 列表 |
| 操作 | 批准/排水/吊销/轮换 | 按状态和权限显示 |

操作规则：

- `pending`：批准、拒绝；批准前展示证书 fingerprint 和 serial。
- `online`：排水、吊销、轮换；排水需填原因。
- `draining`：取消任务、吊销；不显示“批准”。
- `offline`：吊销、查看原因；不显示“运行任务”。
- `revoked`：只读；重新接入必须新建 runner。

所有破坏性操作二次确认；吊销确认框必须显示公司名和“将立即断开该节点”。

### 44.5 新增执行节点向导

步骤 1：基本信息

- 名称（必填，3–64）；
- 标签键值（最多 16 个，预置 `network=office|factory|vpc` 建议）；
- 容量（1–64，默认 1）；
- 公司固定为当前企业，不可在本页改。

步骤 2：安装命令

- OS tab：Linux / Windows；
- 展示 41/42 节的 enroll 命令；
- token 过期倒计时（15 分钟），只显示一次；
- 复制按钮；复制后仍可再次复制，但关闭 Sheet 后不再显示；
- 提示“命令包含一次性 token，不要发到群聊/工单”。

步骤 3：等待并批准

- 轮询 `GET /api/companies/{id}/runners`，出现 `pending` 后展示；
- 展示 agent 上报的版本、平台、labels、证书 fingerprint；
- 操作员点“批准”后状态变为 `approved`，agent 重连后 `online`；
- 失败/超时展示 `doctor` 命令和常见原因（8443 不通、CA 指纹错、Docker 未启动）。

### 44.6 覆盖视图

```text
网段              授权   可达 agent        最近验证       状态
10.10.0.0/16      是     a-office         2 分钟前       ● 已覆盖
10.20.0.0/16      是     —                —              ▲ 缺口
172.16.0.0/16     否     a-cloud          5 分钟前       ! 超出授权
```

规则：

- 覆盖视图是派生视图，不提供“网段 CRUD”；
- 缺口行操作“生成安装命令”，跳到新增向导并预填标签；
- 越界行操作“去授权范围”，跳到 scope 编辑器；
- `last_verified_at` 超过 24 小时标灰，提示“可达性可能已变化”；
- 不把“路由表里有”当成“已验证可达”，两者分开显示。

### 44.7 全局执行节点页

`/system/runners`：

- 过滤器：公司、状态、版本、标签、证书到期；
- 表格列与 44.4 相同，增加“公司”列；
- 批量操作只允许排水，不允许批量吊销；
- 顶部汇总：在线/总数、离线、待批准、证书 <30 天、采集积压；
- 每行链接到企业执行 Sheet 和审计；
- 该页不创建公司、不改 scope，避免成为第二个组织入口。

### 44.8 任务创建 preflight

任务创建/启动前展示“执行预检”：

```text
公司：A
范围：3 个域名 / 1 个 CIDR
执行节点：auto（可用：a-office, a-factory）
需要能力：exec, taskfs, fetch
结果：可启动
```

阻断状态：

| 条件 | 展示 | 动作 |
| --- | --- | --- |
| 无在线 runner | `no_runner` + 原因 | 打开企业执行 Sheet / 生成安装命令 |
| 标签不匹配 | `no_matching_runner` | 显示可用标签 |
| 容量不足 | `runner_busy` | 排队或稍后重试 |
| 能力缺失 | `missing_capability` | 列出缺什么，禁止启动 |
| 授权无效 | `authorization_invalid` | 跳授权 tab |
| scope 为空 | `scope_empty` | 跳 scope 编辑器 |
| 目标不可达 | `target_unreachable` | 显示不可达 CIDR/域名，换节点或补路由 |

禁止“先启动再报错”。preflight 通过后才写 `tasks.runner_id`。

### 44.9 状态与权限

页面必须覆盖：

- loading：骨架屏，不显示 0 作为真实值；
- empty：说明为什么空、下一步做什么；
- error：错误码、可重试按钮、请求 ID；
- stale：数据时间戳和刷新按钮；
- forbidden：说明需要 admin/operator，不显示灰色按钮伪装可用。

权限：

| 角色 | 企业页 | 执行节点 | 批准/吊销 | 任务 |
| --- | --- | --- | --- | --- |
| `admin` | 全部公司 | 全部 | 是 | 全部 |
| `operator` | 授权公司 | 授权公司 | 否 | 创建/控制 |
| `reviewer` | 授权公司 | 只读 | 否 | 只读 |
| `viewer` | 授权公司 | 只读 | 否 | 只读 |

### 44.10 文案与可访问性

- 统一使用“执行节点”“授权范围”“覆盖缺口”“可达性”，不要混用“代理/隧道/跳板”。
- 状态颜色不能是唯一信息，必须同时有文字/图标。
- token 倒计时用 `aria-live="polite"`，但不要每秒播报。
- 复制命令、批准、吊销都可用键盘完成；焦点在 Sheet 内闭环。
- 新增文案进入 `web/src/i18n/locales`，不在组件里硬编码中文/英文。

### 44.11 UI 验收

1. 两个公司、三个节点时，卡片摘要与全局页数字一致。
2. pending 节点批准后 5 秒内变为 online，无需刷新整页。
3. token 关闭 Sheet 后不可再次获取；复制内容可直接执行。
4. 无 runner 的公司创建任务被阻断，并给出可执行的补救入口。
5. 覆盖缺口/越界/已覆盖三种状态颜色和文字同时可辨。
6. operator 看不到批准/吊销按钮；直接调用 API 返回 403。
7. 断线后节点 15 秒内变黄/红，任务显示 `paused_runner_offline`。

## 45. 数据库迁移与回滚

### 45.1 现有迁移机制

必须按现有 `db` 包的规则落地，不引入第二套迁移工具：

- 文件：`db/migrations/NNNN_slug.sql`，`NNNN` 连续、只追加；
- `db.Open` 在 schema advisory lock 下按版本顺序执行；
- 每个文件在**独立事务**中执行，并写 `schema_migrations(version,name,checksum)`；
- 已应用文件的 checksum 不可变；改动会被启动检查拒绝；
- 没有 down migration；回滚靠“向前修复 + 旧版本兼容 + 功能开关”，不是删列。

当前最新版本是 `0037_asset_enrichment.sql`。远程执行从 `0038` 开始。

### 45.2 迁移文件顺序

| 文件 | 内容 | 是否阻塞旧版本 |
| --- | --- | --- |
| `0038_remote_runners.sql` | 19 节的 `runners`、`runner_enrollments`、`runner_certificates`、`runner_reachability`、`runner_quotas`、`runner_control_outbox`、`audit_events`；`tasks.runner_id/runner_bound_at/scope_revision/scope_frozen_at/execution_state/required_capabilities` | 否，全部新增/nullable |
| `0039_company_authorizations.sql` | `company_authorizations` 及索引 | 否 |
| `0040_remote_evidence.sql` | `evidence_blobs`、`evidence_manifests`、`evidence_snapshot_map`；`traffic_evidence_snapshots` 增量列 | 否，新列 nullable |
| `0041_secret_leases.sql` | `secret_leases` | 否 |
| `0042_runner_rbac.sql` | `user_roles`、`user_company_access`；初始 admin 种子 | 否 |

`0038` 先建 `runners`，再 `ALTER TABLE tasks`，保证外键可解析。不要把这些表拆到
多个互相依赖的文件里；一个事务失败时只回滚该文件，前面的版本保留。

### 45.3 关键 DDL

`0038` 的 `runners/enrollments/certificates/reachability/quotas/control_outbox/
audit_events/tasks` 以 19 节为准。补充约束：

```sql
ALTER TABLE runners
    ADD CONSTRAINT runners_capacity_ck CHECK (capacity BETWEEN 1 AND 64);
ALTER TABLE runners
    ADD CONSTRAINT runners_labels_object_ck CHECK (jsonb_typeof(labels) = 'object');
ALTER TABLE runners
    ADD CONSTRAINT runners_capabilities_array_ck CHECK (jsonb_typeof(capabilities) = 'array');
ALTER TABLE runners
    ADD CONSTRAINT runners_id_company_uq UNIQUE (id, company_id);

CREATE UNIQUE INDEX uq_runners_company_name
    ON runners (company_id, lower(name))
    WHERE status <> 'revoked';

CREATE UNIQUE INDEX uq_runner_enrollments_token
    ON runner_enrollments (token_hash);

CREATE INDEX idx_runner_enrollments_live
    ON runner_enrollments (expires_at)
    WHERE used_at IS NULL;

ALTER TABLE tasks
    ADD CONSTRAINT tasks_remote_company_ck
    CHECK (runner_id IS NULL OR company_id IS NOT NULL);
ALTER TABLE tasks
    ADD CONSTRAINT tasks_runner_company_fk
    FOREIGN KEY (runner_id, company_id) REFERENCES runners(id, company_id);
```

`0039`：

```sql
CREATE TABLE evidence_blobs (
    sha256      TEXT PRIMARY KEY,
    size        BIGINT NOT NULL CHECK (size >= 0),
    media_type  TEXT NOT NULL DEFAULT '',
    storage     TEXT NOT NULL CHECK (storage IN ('panel','agent')),
    runner_id   UUID REFERENCES runners(id) ON DELETE SET NULL,
    agent_path  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at  TIMESTAMPTZ,
    CHECK (storage <> 'agent' OR (runner_id IS NOT NULL AND agent_path <> ''))
);

CREATE TABLE evidence_manifests (
    id             UUID PRIMARY KEY,
    task_id        BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    runner_id      UUID NOT NULL REFERENCES runners(id) ON DELETE RESTRICT,
    sequence       BIGINT NOT NULL CHECK (sequence > 0),
    prev_hash      TEXT NOT NULL DEFAULT '',
    manifest_hash  TEXT NOT NULL,
    signature      TEXT NOT NULL,
    signature_alg  TEXT NOT NULL DEFAULT 'ECDSA-P256-SHA256',
    received_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (task_id, runner_id, sequence)
);
CREATE INDEX idx_evidence_manifests_task
    ON evidence_manifests (task_id, sequence DESC);

CREATE TABLE evidence_snapshot_map (
    manifest_id   UUID NOT NULL REFERENCES evidence_manifests(id) ON DELETE CASCADE,
    item_sha256   TEXT NOT NULL REFERENCES evidence_blobs(sha256),
    snapshot_id   TEXT NOT NULL REFERENCES traffic_evidence_snapshots(id),
    PRIMARY KEY (manifest_id, item_sha256)
);

ALTER TABLE traffic_evidence_snapshots
    ADD COLUMN task_id BIGINT REFERENCES tasks(id) ON DELETE SET NULL;
ALTER TABLE traffic_evidence_snapshots
    ADD COLUMN runner_id UUID REFERENCES runners(id) ON DELETE SET NULL;
ALTER TABLE traffic_evidence_snapshots
    ADD COLUMN origin TEXT NOT NULL DEFAULT 'panel';
ALTER TABLE traffic_evidence_snapshots
    ADD CONSTRAINT traffic_evidence_origin_ck CHECK (origin IN ('panel','agent'));
ALTER TABLE traffic_evidence_snapshots
    ADD COLUMN manifest_id UUID REFERENCES evidence_manifests(id) ON DELETE SET NULL;
CREATE INDEX idx_traffic_evidence_task
    ON traffic_evidence_snapshots (task_id, captured_at DESC)
    WHERE task_id IS NOT NULL;
```

`0040`：

```sql
CREATE TABLE secret_leases (
    id          UUID PRIMARY KEY,
    task_id     BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE RESTRICT,
    secret_ids  JSONB NOT NULL,
    issued_at   TIMESTAMPTZ NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    CHECK (expires_at > issued_at)
);
CREATE INDEX idx_secret_leases_task ON secret_leases (task_id, expires_at DESC);
CREATE INDEX idx_secret_leases_live ON secret_leases (expires_at)
    WHERE revoked_at IS NULL;
```

`0041`：

```sql
CREATE TABLE user_roles (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    role    TEXT NOT NULL CHECK (role IN ('admin','operator','reviewer','viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE user_company_access (
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('admin','operator','reviewer','viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, company_id)
);

-- 首个本地用户/break-glass 账户成为 admin；已有部署由运维显式补角色。
INSERT INTO user_roles (user_id, role)
SELECT id, 'admin' FROM users
WHERE is_break_glass = true
ON CONFLICT (user_id) DO NOTHING;
```

19 节里的 `user_company_access` 与本段一致；以本段为迁移落地版本。

### 45.4 约束、索引与锁

- `tasks` 可能很大。`ADD COLUMN ... DEFAULT` 在 PostgreSQL 11+ 是元数据操作，
  但带 `CHECK` 的 `ALTER TABLE` 会扫描全表。对 `execution_state`：
  1. 先加 nullable 列；
  2. 分批回填 `unbound`；
  3. 加 `CHECK ... NOT VALID`；
  4. `VALIDATE CONSTRAINT` 放到低峰期。
- `CREATE INDEX` 在迁移事务内会持写锁。`tasks` 超过约 50 万行时，把索引放到
  维护窗口；不要在本项目里直接写 `CREATE INDEX CONCURRENTLY`，因为当前
  migration runner 每文件包事务，`CONCURRENTLY` 会失败。
- `traffic_evidence_snapshots` 只加 nullable 列，不重写表；旧查询不受影响。
- `evidence_*`、`secret_leases`、`runner_*` 都是新表，不阻塞现有业务。
- 所有新增外键都明确 `ON DELETE` 行为：审计/证据不因删任务而丢历史，工作区/临时
  数据才允许级联；需要保留历史的用 `SET NULL`/`RESTRICT`，不要依赖默认行为。

### 45.5 回填与兼容

- 旧任务 `runner_id` 保持 `NULL`，`execution_state='unbound'`；执行时走现有
  单 runner/本地路径。
- 旧 `traffic_evidence_snapshots` 的 `origin` 回填为 `panel`；`task_id/runner_id`
  允许为空，UI 按“历史证据”展示。
- `runner_certificates` 从空开始；已存在的单 runner 部署不需要伪造证书。
- `audit_events` 从空开始，不尝试从 `server_logs` 反向生成审计。
- `user_company_access` 为空时，P1 只有全局 admin 可操作；不要默认把所有用户
  变成 admin。

### 45.6 回滚策略

采用 expand/contract，而不是 down migration：

1. **发布前**：迁移只加表、加 nullable 列、加索引；旧二进制仍可启动。
2. **功能开关**：`SUNCROW_REMOTE_AGENTS=0` 时读写路径不碰新表；旧
   `SUNCROW_RUNNER_URL` 路径保留。
3. **回滚**：部署上一版二进制即可；新表/新列留着不用的成本可接受。
4. **修复**：迁移失败时不要手改 `schema_migrations`；新增 `0042_...` 向前修复。
5. **收缩**：至少跨一个发布周期后，才允许删除废弃列/表；删除前确认没有
   finding、报告、审计引用。

禁止的操作：

- 修改已发布的 migration 文件；
- 在回滚脚本里 `DROP TABLE runners` / `DROP COLUMN runner_id`；
- 用 `TRUNCATE` 清理 evidence/audit 来“回滚”；
- 让旧二进制因为新列 `NOT NULL` 而无法插入。

### 45.7 迁移后验证

```sql
SELECT version, name, checksum FROM schema_migrations ORDER BY version;

SELECT count(*) FROM tasks WHERE execution_state = 'unbound';
SELECT count(*) FROM tasks WHERE runner_id IS NOT NULL AND runner_id NOT IN (SELECT id FROM runners);

SELECT runner_id, seq, count(*)
FROM runner_control_outbox
GROUP BY runner_id, seq
HAVING count(*) > 1;

SELECT count(*) FROM evidence_snapshot_map m
LEFT JOIN evidence_blobs b ON b.sha256 = m.item_sha256
WHERE b.sha256 IS NULL;

SELECT count(*) FROM traffic_evidence_snapshots WHERE origin NOT IN ('panel','agent');
```

预期：无孤儿外键、无重复 `(runner_id,seq)`、无悬空 evidence mapping、`origin`
只有 `panel/agent`。

### 45.8 迁移测试

- 从 `0037` 的数据库快照升级到 `0042`，再重复 `Open` 两次，确认幂等。
- 用旧二进制连接新库，确认启动、任务、证据查询不受影响。
- 故意改一个已应用 migration 的 checksum，确认启动拒绝且不继续执行。
- 在 `0038` 中途注入失败，确认只回滚该文件，`0037` 仍在。
- 在 `tasks` 50 万行、`traffic_evidence_snapshots` 100 万行的数据集上测锁时间。
- Windows PostgreSQL 客户端不是目标；迁移只在 panel 侧执行。

## 46. P1 实施拆解与依赖顺序

### 46.1 假设与产能

- 3 名后端/全栈 + 1 名前端 + 1 名测试/安全，按 8 周排（含缓冲）；
- 2 人投入约 10–11 周；1 人投入不建议，P1 会被 Windows 和 TaskFS 拖成串行；
- P1 不含 capture/browser/MCP/pivot；这些在 P2/P3；
- 每个任务以“可演示 + 可测试 + 有审计”为完成，不以“代码合并”为完成。

### 46.2 依赖图

```text
P1-01 协议 spike
  └─ P1-02 link 包/帧
       └─ P1-03 身份/CA/enroll
            └─ P1-04 link server
                 └─ P1-05 link client
                      └─ P1-06 HTTP-over-stream
                           ├─ P1-09 router
                           │    └─ P1-10 绑定/prepare
                           │         └─ P1-11 exec 幂等
                           │              └─ P1-13 重连/reconcile
                           ├─ P1-14 TaskFS agent
                           │    └─ P1-15 TaskFS panel
                           └─ P1-12 控制 outbox

P1-07 DB 迁移
  └─ P1-08 runner API
       ├─ P1-16 授权
       ├─ P1-17 RBAC
       ├─ P1-21 企业 UI
       └─ P1-22 全局 UI

P1-18 Windows npipe
  └─ P1-19 Windows service/ACL
       └─ P1-20 Windows cancel/upgrade

全部 -> P1-23 preflight -> P1-24 观测/P1-25 secret -> P1-26 测试 -> P1-27 发布
```

### 46.3 任务清单

| ID | 工作项 | 依赖 | 人日 | 完成标准 |
| --- | --- | --- | --- | --- |
| P1-01 | link 协议 spike：mTLS + 101 + yamux + HTTP-over-stream | — | 3 | 两进程传 1 GB 文件不 OOM；Nginx 101 通过；断线可重连 |
| P1-02 | `link` 包：帧、前导、版本、golden fixture、fuzz | P1-01 | 3 | 截断/超长/跳号测试通过；协议 fixture 入库 |
| P1-03 | 身份：CA、CSR、enroll、证书表、token 哈希 | P1-02 | 5 | token 重放/过期/错配拒绝；证书可轮换/吊销 |
| P1-04 | link server：upgrade、会话表、epoch、心跳、限额 | P1-03 | 5 | 新 epoch 接管旧会话；max streams 生效 |
| P1-05 | link client：enroll 后连接、退避、控制流、状态文件 | P1-03 | 5 | 断网 5 分钟恢复；重启 epoch 递增 |
| P1-06 | HTTP-over-stream：listener/dialer、session token、超时 | P1-04/05 | 4 | `sandbox.Client` 无改动调用 health/exec |
| P1-07 | 迁移 0038–0042 + 迁移测试 | — | 3 | 0037→0042 幂等；旧二进制可启动 |
| P1-08 | runner API：创建/token/approve/drain/revoke/audit | P1-07 | 4 | API 测试覆盖状态机；token 只显示一次 |
| P1-09 | Router：按 `tasks.runner_id` 选 client、缓存、健康/可达性聚合 | P1-06/08 | 4 | 两公司两 agent 不串；离线/目标不可达原因可见 |
| P1-10 | 绑定/prepare：调度、容量、reachability、`execution_state`、错误原因 | P1-09 | 5 | 无 runner/目标不可达不启动；prepare 拒绝有 code |
| P1-11 | exec 幂等：`exec_id`、结果缓存、spool、重放 | P1-10 | 4 | 同 exec_id 不跑第二次；断线结果可回传 |
| P1-12 | 控制 outbox：seq、ack、重放、scope_update/drain/revoke/kill/delete | P1-08/10 | 4 | scope 收窄不等下一次 exec；outbox 过期走 snapshot |
| P1-13 | 重连/reconcile：接管容器、暂停/恢复、needs_attention | P1-11/12 | 5 | agent 崩溃重启接管；不可重试不自动重跑 |
| P1-14 | TaskFS agent：根约束、stat/list/read/write/rename/delete、配额 | P1-06 | 6 | 路径穿越/UNC/ADS/符号链接测试通过 |
| P1-15 | TaskFS panel：接口、远端 adapter、filetools/上传/下载/截图 | P1-14 | 5 | Bash 与文件工具同一工作区；不再写 panel |
| P1-16 | 授权：`company_authorizations`、检查、API、审计 | P1-08 | 3 | 缺失/过期/撤销拒绝启动 |
| P1-17 | 最小 RBAC：当前登录账户映射 admin；落 `user_roles/user_company_access` | P1-08 | 4 | 特权 API 需 admin；公司级登录未启用时明确降级 |
| P1-18 | Windows Docker npipe：endpoint 解析、Docker Desktop 用户上下文、build tags、测试 | P1-06 | 3 | `npipe:////./pipe/docker_engine` 可 Ping/Exec；LocalSystem 明确失败 |
| P1-19 | 服务化 + doctor/status：Linux systemd + Windows Service/ACL/路径 | P1-18 | 5 | 两端服务重启自恢复；doctor 能报 panel/egress/docker/clock/disk/route |
| P1-20 | Windows 取消/升级：Job Object、停止替换、回滚 | P1-19 | 3 | 取消杀进程树；升级失败回滚 `.old` |
| P1-21 | 企业 UI：卡片摘要、执行 Sheet、向导、覆盖视图 | P1-08/16 | 6 | 44.11 的 1–5 通过 |
| P1-22 | 全局 UI：`/system/runners`、过滤、排水、审计入口 | P1-08/21 | 3 | 跨公司视图与卡片数字一致 |
| P1-23 | 任务 preflight：可用性、能力、授权、目标可达、阻断原因 | P1-10/21 | 3 | 无 runner/缺能力/目标不可达不启动，给补救入口 |
| P1-24 | 审计/观测/最小保留：audit_events、指标、日志、告警、工作区 GC | P1-08/17 | 4 | 注册/批准/连接/分配/排水/吊销可查；删除有审计 |
| P1-25 | secret lease：混合加密、env/文件注入、吊销、脱敏 | P1-08/10 | 4 | 值不落 agent 磁盘/日志/证据；任务结束即失效 |
| P1-26 | 测试矩阵：两公司两 agent、断线、重复 exec、scope、Windows、安全 | 全部 | 6 | 24 节 15 条全部通过或有明确豁免 |
| P1-27 | 发布/文档：feature flag、迁移指南、临时节点 runbook、签名产物 | P1-26 | 3 | 可回滚发布；值班能按 runbook 完成临时节点安装、排空、吊销和清理 |

合计约 112 人日；3 人并行约 7.5 周，含评审和缓冲约 8 周。Windows Docker
Desktop 用户会话和 reachability 现场验证若需要独立环境，按 +3–5 人日重估。

### 46.4 周排期

| 周 | 主线 | 并行 |
| --- | --- | --- |
| W1 | P1-01/02/03/07 | 迁移评审、UI 线框 |
| W2 | P1-04/05/06/08 | Windows npipe 预研 |
| W3 | P1-09/10/11/16 | 企业 UI 骨架 |
| W4 | P1-12/13/14/17 | Windows Service/ACL |
| W5 | P1-15/18/19/21/25 | preflight、审计 |
| W6 | P1-20/22/23/24 | 安全测试、混沌测试 |
| W7 | P1-26/27 | 发布演练、回滚演练 |
| W8 | 缓冲 | 只修 P1 阻塞缺陷，不加新功能 |

### 46.5 P1 退出标准

必须同时满足：

1. 两公司、两 agent，任务不串公司；A 的任务不会落到 B。
2. agent 断线 15 秒内任务暂停，panel 不发生本地执行。
3. 重连接管同一容器；重复 `exec_id` 返回同一结果。
4. scope 收窄通过控制消息生效，不依赖下一次 exec。
5. 文件工具与 Bash 看到同一工作区；远端不再写 panel 的 `TaskDir`。
6. 授权缺失/过期/撤销时任务拒绝启动。
7. Windows agent 完成一次远端任务、断线重连、服务重启；Docker Desktop 用户会话保持。
8. 面板和 agent 都没有向目标网络新增入站编排端口。
9. 审计能回答“谁在什么时候批准/分配/收窄/吊销了什么”。
10. 回滚到上一版二进制后，旧任务和旧证据仍可读。
11. 临时节点完成一次 `enroll → approve → drain → revoke → purge`，主机上不残留证书、任务数据或容器。

### 46.6 P1 明确不做

- 运行中任务迁移/改派（P1 仅允许 prepare 失败且未 dispatch 的重新排队）；
- Kubernetes backend 的 P1 验收（代码路径可保留，但不进入 P1 退出标准）；
- 浏览器、MCP、PCAP、pivot；
- Windows 容器 / PowerShell worker；
- 完全隔离网络的 store-and-forward；
- 多租户、子公司、项目/评估实体；
- 自动升级和自动扩缩容；
- 公网暴露面板。

这些不是“以后顺手做”，而是有独立前置条件的 P2/P3，不能混进 P1 验收。

## 47. 待确认项的默认假设与变更边界

25 节的问题中，第 1 项已确认；其余五项不阻塞 P1 开工。以下是默认假设；业务方
确认相反时，只改对应边界，不推翻 link、任务绑定、scope 和执行点证据模型。

### 47.0 这一节到底在说什么

47 节不是让你现在做六个技术选型，而是把六个“如果不知道答案，设计就会卡住”
的业务问题逐个收敛成可执行边界。第 1 项已经确认，其余五项先写成**默认答案**：

- 先按默认答案把 P1 设计完，不因为等答案停工；
- 以后业务方说“不是这样”，只改对应的边界，不推翻整个方案；
- 每个默认答案都写清楚“答反了要改哪里”，避免实现到一半才发现前提不成立。

六个问题可以归成四类：

| 类别 | 问题 | 本质 |
| --- | --- | --- |
| 总部连通 | 1（已确认） | 能部署 agent，即允许出站到 panel |
| 目标可达 | 3 | agent 所在主机能否路由到目标网段 |
| 谁来用 | 2 | 只有总部操作，还是子公司的人也要登录 |
| 执行环境与证据 | 4、5、6 | Windows 上跑什么、证据能不能出公司网络 |

默认假设不是事实，也不是替业务方做决定；它只是“没有新信息时，工程上先按这个做”。

| # | 问题 | 结论/默认假设 | 如果相反，改哪里 |
| --- | --- | --- | --- |
| 1 | 测试窗口主机与总部连通（已确认） | IT 能在这台主机上部署 agent，即视为允许出站连接 panel 的 `8443`。不要求常驻 agent，不默认使用 DMZ relay | 无需改；若 `doctor` 实测失败，按部署/网络故障处理，不新增产品分支 |
| 2 | 公司接口人是否登录 | 默认不登录；P1 只有总部单账户 admin | 35/43/44 的 RBAC；启用 `user_company_access` 和公司级登录 |
| 3 | 是否有完全隔离网段 | 默认没有“连 IT 提供的机器都无法到达”的网段；P1 要求实时 link | 37.2 store-and-forward 升级为 P1 阻塞项；完全隔离的公司在 UI 标为“仅离线导入”，不进入实时调度 |
| 4 | Windows 最低版本/Docker | Windows 10/11 21H2+ 用 Docker Desktop/WSL2；Server 2019+ 需 WSL2+Docker Engine（自行验证）或 Linux 跳板机。原生 Docker Engine 只跑 Windows 容器，不能跑 P1 Linux worker | 18.4/34.3；若业务要求原生 Windows 容器，P1 增加 Windows worker，工期重估 |
| 5 | 是否需要 Windows worker | 默认不需要；Linux worker 做网络扫描，agent 可在 Windows 上跑 Linux 容器 | 18.7/28；需要 PowerShell/.NET/AD 时新增 `backend=windows-container`，P3 |
| 6 | 证据是否集中总部 | 默认集中到 panel，按公司保留期；支持后续“数据不出网” | 13/31/36；若默认不集中，P1 只能存 manifest+摘要，证据 UI 需单独降级 |

### 47.1 默认假设的验收含义

- 假设 1 已确认：能部署 agent 即视为 panel 出站已开通；实际连通由 `doctor`
  校验。失败时按部署/网络故障处理，不启动任务，不退回本地执行。
- 假设 2 不成立：P1 的 RBAC 不能只做全局角色，必须把公司级授权和登录一起验收；
  P1-17 从 4 人日增加到约 8 人日。
- 假设 3 不成立：该公司的任务不能进入 P1 实时调度；UI 必须显示“离线导入”
  而不是一直排队。
- 假设 4 不成立：如果业务要求原生 Windows 容器，不能只改验收，必须增加 P3
  Windows worker；原生 Docker Engine 不能运行 P1 的 Linux worker，P1-18/19/20
  需要重估。
- 假设 5 不成立：Windows worker 是独立镜像、独立工具链、独立验收，不得复用
  Linux worker 的验收结论。
- 假设 6 不成立：证据链仍可验签，但 blob 留在 agent；panel 只能展示摘要，
  finding 绑定需要“证据可用性”状态，不能假装 blob 已入库。

### 47.2 现在只剩两个业务问题

第 1 项已确认，不再占用决策；下面两项直接决定 P1 边界：

- **2. 子公司的人要不要自己登录 Suncrow？**
   - A. 不要，只有总部操作（默认）；
   - B. 要，子公司接口人也要看任务/证据。

- **3. 证据能不能集中到总部？**
   - A. 能，HTTP 正文、截图、PCAP 存 panel（默认）；
   - B. 不能，原始证据必须留在公司网络，只允许摘要/哈希出网。

如果 2、3 都选 A，P1 按当前设计直接开工。选 B 时，按 47 节表格改对应章节，
不需要重写 link、任务绑定和 scope 模型。

### 47.3 设计冻结检查表

开工前逐项打勾：

- [ ] 单租户、复用 `companies`、任务为唯一工作单元；
- [ ] 一个 agent 一个公司，一个任务绑定一个 agent；
- [ ] 能部署 agent 即视为 panel 出站已开通；`doctor` 实测失败按部署故障处理；
- [ ] 测试窗口 agent 有 enroll → approve → drain → revoke → purge 流程；
- [ ] agent 只出站，mTLS + yamux，不开入站；
- [ ] Linux/Windows 都是一等公民，单文件交付；
- [ ] scope 在执行点强制，证据在执行点采集；
- [ ] TaskFS 是 P1 前置，不允许文件工具静默写 panel；
- [ ] 授权与 scope 分离，任务启动检查授权；
- [ ] 企业页唯一组织入口，`/system/runners` 只做跨公司运维；
- [ ] 迁移可回滚，旧二进制可启动；
- [ ] P1 退出标准可测试、可演示、可审计。

## 48. 隧道项目借鉴与不采用理由

`chisel`、`gost`、`Stowaway` 都解决“把流量从 A 送到 B”，但都不解决 Suncrow
需要的身份、公司隔离、任务绑定、scope、证据和审计。结论：**P0 可以用它们做
连通性验证，产品底座不引入。**

### 48.1 评估维度

| 维度 | 要求 |
| --- | --- |
| 反连/NAT | agent 主动出站，目标网络不开入站 |
| 多路复用 | 一条连接承载 exec、文件、日志、证据，不建大量端口 |
| 身份 | 每 agent 独立证书，可批准/吊销/轮换 |
| 调度语义 | 任务绑定公司/agent，断线暂停不迁移 |
| scope | 执行点强制，目标 CIDR/域名白名单 |
| 证据 | 采集点、哈希、签名、重放保护 |
| 运维 | Linux/Windows 单文件、服务化、可观测 |
| 合规 | 许可证与 AGPL-3.0 分发方式兼容 |

### 48.2 chisel

**优点**

- Go 单文件，部署简单；
- 基于 yamux 的多路复用，和本方案选型一致；
- 反向隧道/端口转发成熟，适合 P0 快速验证 panel → agent → 内网目标；
- 代码量相对小，容易读懂。

**不足**

- 它是通用隧道，不含 agent 注册、批准、吊销、证书生命周期；
- 没有公司/任务/scope 语义，无法阻止 A 公司任务打到 B 公司；
- 没有证据采集、manifest、finding 绑定；
- 没有任务粘住、断线暂停、exec 幂等、控制 outbox。

**用法**：只在 P0 手工验证“公司防火墙是否允许反连、yamux 是否能过代理”。
不把 chisel 二进制、配置或管理面带进产品。

### 48.3 gost

**优点**

- 协议和代理形态非常全（HTTP/SOCKS/端口转发/链式代理等）；
- 适合做网络路径和代理能力的参考实现；
- 运维人员熟悉，排障资料多。

**不足**

- 功能面太大，配置和攻击面都大；
- 不是为“受控执行节点”设计，缺少 agent 身份和任务语义；
- 把 gost 当底座会把“任意代理”能力暴露给模型/操作员，违背最小权限；
- 版本/插件/配置组合多，难以做固定安全基线。

**用法**：借鉴链式代理、上游代理、健康检查的思路；不把 gost 作为默认
agent 运行时或对外功能。

### 48.4 Stowaway

**优点**

- 明确为渗透场景设计，多级节点、管理端/代理端模型值得参考；
- 对“操作员如何管理多个跳板/节点”有产品化启发；
- 反连和节点拓扑的思路和本方案一致。

**不足**

- 项目较老，维护活跃度、依赖安全、Windows 支持都需要重新验证；
- 它的目标偏“通用渗透 C2/隧道”，不是“公司隔离 + 任务 + 证据”；
- 直接嵌入会把它的协议、权限模型和 UI 带进来，和 Suncrow 的企业/任务模型冲突；
- 许可证和 AGPL-3.0 的兼容性必须在引入前单独评审。

**用法**：借鉴节点树、层级管理和操作员视图；不直接复用代码或协议。

### 48.5 本方案实际借鉴了什么

| 借鉴点 | 来源 | 在 Suncrow 的落地 |
| --- | --- | --- |
| yamux 多路复用 | chisel/通用 Go 生态 | `link` 包直接使用 yamux |
| 反连 + 重连退避 | chisel/Stowaway | agent 只出站，1s–60s 退避 |
| 单文件 agent | chisel | Linux/Windows 静态二进制 |
| 多级节点/拓扑 | Stowaway | 多 agent、标签、pivot（P3） |
| 链式/上游代理 | gost | egress upstream SOCKS5（P3） |

没有借鉴的：任意端口转发、任意协议代理、通用 C2 指令、节点自升级、无审计的
交互式 shell。这些都不符合“任务范围内执行”的边界。

### 48.6 如果一定要接 chisel/gost

只允许两种方式：

1. **P0 验证**：临时手工启动，不进入发布物，不接面板 API；
2. **外部运维工具**：由网络/运维团队在公司侧维护，Suncrow 只把它当成一条
   已存在的 L4 路径，不读取其配置、不依赖其 API。

禁止：把 chisel/gost 作为 `suncrow-runner` 的子进程、把它的监听端口暴露给
任务容器、让模型通过工具启动任意隧道。那会把 scope 和审计绕过去。

### 48.7 最终决策

- 传输层使用 `hashicorp/yamux`，协议、身份、调度、scope、证据由 Suncrow 自己实现；
- 不 vendor chisel/gost/Stowaway；
- P0 只验证网络路径，P1 直接落 41 节的 link；
- 任何引入第三方隧道代码的提议，都必须重新过 48.1 的评估和许可证评审。

## 49. 结论与下一步

### 49.1 结论

方案可行，且不需要引入“项目/子公司/租户”模型：

- 公司继续用 `companies`，任务用 `company_id + runner_id`；
- agent 只出站，mTLS + yamux，Linux/Windows 单文件；
- 任务启动后粘住 agent，断线暂停、不迁移、不本地降级；
- scope 在 agent egress 强制执行，证据在 agent 采集、panel 验签入库；
- 企业页是唯一组织入口，`/system/runners` 只做跨公司运维；
- TaskFS 是 P1 前置，不能允许文件工具写 panel、Bash 写 agent。

### 49.2 最大的五个风险

1. **TaskFS 工作量被低估。** 它不是一个文件下载接口，而是文件工具、Bash、上传、
   下载、截图共用的工作区语义；P1 必须留足测试时间。
2. **Windows 不是“编译通过”就算支持。** Docker Desktop 用户会话、npipe、Service、
   ACL、长路径、Job Object 都要在真实 Windows 主机验收。
3. **scope 更新链路不能只靠下一次 exec。** 控制 outbox/ack 是 P0 级语义，不是优化。
4. **授权记录不能省。** 去掉项目层后，`company_authorizations` 是合规依据；
   没有它，scope 会被误当成授权。
5. **远端工具能力必须显式降级。** P1 没有 fetch/browser/MCP 时，UI 要隐藏或
   报 `missing_capability`，不能偷偷回 panel 执行。

### 49.3 下一步

1. 业务方确认 47 节剩余五个默认假设；第 1 项已确认，不再讨论。
2. 冻结 41 节协议和 43 节 API；先写 golden fixture 和 fake agent。
3. 按 46 节启动 P1-01/02/03/07 四条并行线：
   - link spike；
   - link 包/帧；
   - 身份/CA/enroll；
   - 迁移与 runner 注册表。
4. P1-01 通过后再写生产 link server/client；不要先写 UI。
5. P1-26 的 15 条验收全部通过后，才允许把远端 agent 接入真实公司网络。



