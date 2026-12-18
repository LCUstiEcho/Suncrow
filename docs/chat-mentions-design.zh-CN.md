# 对话 `@` 引用：统一资源引用实现说明

> 状态：已实现并完成前后端回归（2026-12-18）。
> 基线：`main` / `ceedb43d`。
> 范围：主聊天、新会话草稿、任务主 Agent、Worker、侧问、聊天桥；资源种类为 `finding`、`company`、`asset`（external / intranet / cloud）。
>
> 相关文档：
> [`asset-resource-planes-design.zh-CN.md`](asset-resource-planes-design.zh-CN.md) ·
> [`asset-ingest-pipeline-design.zh-CN.md`](asset-ingest-pipeline-design.zh-CN.md) ·
> [`theme-audit.zh-CN.md`](theme-audit.zh-CN.md)

## 0. 结论

`@` 已经是主聊天、任务主 Agent、Worker、侧问共用的对话能力，不再是资产模块的附属功能。实现覆盖以下目标：

1. **统一资源种类。** 顶层种类只有 `asset`、`finding`、`company`；资产再按 `plane`（external / intranet / cloud）和 `asset_kind` 过滤。旧类型前缀（`endpoint`、`IP`、`app`、`domain`、`subdomain`、`service`）只作为兼容别名解析。
2. **统一消息文档。** 新消息使用 `content_version: 2` 的 `parts + mentions` 结构；原始文本 token 不再是正式输入或历史展示的一部分。
3. **永久身份与生命周期。** 每个资源有永久 `resource_ref`，finding 合并、资产 merge/删除、公司改名/删除与资源面状态变化都记录到统一生命周期；历史引用不会因数字 ID 复用或同名对象漂移。
4. **发送时解析并冻结。** 一次提交在同一 `REPEATABLE READ` 事务中解析全部引用，写入不可变快照和绑定；硬失败不落任何消息、绑定、快照或 outbox。
5. **幂等与失败恢复。** 四个入口统一按 `(actor_id, entry_kind, scope_id, client_message_id)` 去重，服务端计算规范化 `payload_hash`；相同负载重试返回原 `message_uid`，不同负载返回 `409 idempotency_conflict`。
6. **持久化派发。** 消息提交与 `message_dispatch_outbox` 在同一事务落库；进程重启后恢复 claimed 行，Worker 通过持久化 claim 恢复执行，不再只保存在内存里。
7. **共享 Lexical 编辑器。** 引用是原子节点；支持中英文触发边界、IME 保护、代码/URL/邮箱排除、200 Unicode 码点查询上限、10 个唯一引用上限、重复引用复用 `mention_id`、键盘与读屏操作。
8. **结构化草稿与交接。** 草稿、新会话创建、附件上传交接、发送失败恢复都保留同一份结构化文档与稳定的 `client_message_id` / `draft_id`。
9. **历史状态。** 历史消息按已保存的 `parts` 渲染，页面通过批量 `current-status` 查询显示 active / stale / merged / deleted / redacted / unavailable 状态；旧消息的 legacy token 作为不可点击的历史标签展示，不伪造绑定。
10. **主题与本地化。** 组件只使用语义 Token，状态同时用图标、文字和颜色表达；新增文案全部进入 5 套语言词典，英文为源语言回退。

## 1. 权限边界

- 所有入口沿用现有路由角色权限：
  - `GET /api/mentions/catalog`、`POST/GET /api/mentions/current-status` 使用 `perm.View`。
  - `GET /api/mentions`、`GET /api/chat/mentions` 与所有发送入口使用 `perm.Operate`；侧问相关路由使用 `perm.Operate`。
- **当前没有 per-company ACL（对象级授权）**：系统目前没有公司级资源访问模型，因此引用解析、候选搜索和历史当前状态不做额外的公司范围裁剪，也不假装存在对象级隔离。
- 写入路径已保留 `actor_id`：
  - `message_envelopes.actor_id`、`message_submissions.actor_id` 记录提交者。
  - `resolveMentionsTx(..., actorID)`、`CurrentMentionStatuses(..., actorID)` 与 `MentionSearchParams.ActorID` 已把调用者传入数据库层。
  - `resource_ref_events` 预留 `actor_id` 字段；当前领域触发器写入的事件该字段为 NULL，等待后续带调用者上下文的生命周期写入接入。
  - 后续引入对象级授权时，应在这些入口的解析与状态回查处统一加策略，而不改消息格式或前端协议。
- 发送接口返回给浏览器的只有安全展示信息（`display`、`facets`、`owner_scope`、状态）；完整 `agent_payload` 只保存在 `mention_snapshots`，不返回给浏览器。

## 2. 实际文件清单

### 2.1 数据库与后端

| 作用 | 文件 |
| --- | --- |
| 迁移（身份、搜索投影、消息 envelope、快照、绑定、幂等、outbox、legacy 回填） | [`db/migrations/0131_chat_mentions.sql`](../db/migrations/0131_chat_mentions.sql) |
| 消息协议类型、规范化、legacy token 解析、grapheme 截断 | [`db/chat_mentions.go`](../db/chat_mentions.go) |
| 提交器、幂等、outbox、prompt 构建 | [`db/mention_messages.go`](../db/mention_messages.go) |
| 资源适配器、搜索投影、快照、当前状态、跳转 facets | [`db/mention_resources.go`](../db/mention_resources.go) |
| 会话/任务 activity/侧问落库接线 | [`db/conversation.go`](../db/conversation.go)、[`db/exploration.go`](../db/exploration.go)、[`db/side_questions.go`](../db/side_questions.go) |
| 资源 API（catalog / search / current-status / legacy route） | [`server/chat_mentions.go`](../server/chat_mentions.go) |
| 入口消息规范化与提交辅助 | [`server/mention_submitter.go`](../server/mention_submitter.go) |
| 持久化 outbox 派发、恢复与重试 | [`server/mention_outbox.go`](../server/mention_outbox.go) |
| 主聊天新会话/消息提交 | [`server/conversations.go`](../server/conversations.go) |
| 任务主 Agent（`POST /api/chat?task=`） | [`server/server.go`](../server/server.go) |
| Worker 消息（claim + outbox） | [`server/intent_intervention.go`](../server/intent_intervention.go) |
| 侧问 v2 提交与重放 | [`server/side_questions.go`](../server/side_questions.go) |
| 聊天桥边界与幂等键 | [`server/chatbridge_commands.go`](../server/chatbridge_commands.go)、[`chatbridge/router.go`](../chatbridge/router.go) |
| DTO 与模型上下文窗口 | [`server/dto.go`](../server/dto.go)、[`server/engine.go`](../server/engine.go)、[`agent/chat.go`](../agent/chat.go)、[`agent/mainagent.go`](../agent/mainagent.go)、[`agent/worker.go`](../agent/worker.go) |
| 侧问返回结构扩展 | [`sidequestion/request.go`](../sidequestion/request.go) |
| 后端测试 | [`db/chat_mentions_migration_pg_test.go`](../db/chat_mentions_migration_pg_test.go)、[`db/chat_mentions_submit_pg_test.go`](../db/chat_mentions_submit_pg_test.go)、[`server/chat_mentions_test.go`](../server/chat_mentions_test.go) |

### 2.2 前端

| 作用 | 文件 |
| --- | --- |
| 协议类型 | [`web/src/lib/types.ts`](../web/src/lib/types.ts) |
| 草稿模型、触发检测、payload 构建、错误解析 | [`web/src/lib/chat-mentions.ts`](../web/src/lib/chat-mentions.ts) |
| 当前状态批量合并器 | [`web/src/lib/mention-status.ts`](../web/src/lib/mention-status.ts) |
| 资源跳转 URL 生成 | [`web/src/lib/mention-navigation.ts`](../web/src/lib/mention-navigation.ts) |
| Lexical 原子引用节点 | [`web/src/components/mention-node.tsx`](../web/src/components/mention-node.tsx) |
| 共享引用编辑器 | [`web/src/components/mention-composer.tsx`](../web/src/components/mention-composer.tsx) |
| 编辑器上下文（移除/无效态） | [`web/src/components/mention-editor-context.ts`](../web/src/components/mention-editor-context.ts) |
| 当前状态 Provider、历史渲染、状态 Popover | [`web/src/components/mention-status-provider.tsx`](../web/src/components/mention-status-provider.tsx) |
| API 调用与结构化错误 | [`web/src/lib/api.ts`](../web/src/lib/api.ts)、[`web/src/lib/api-fetch.ts`](../web/src/lib/api-fetch.ts) |
| 侧问客户端与 UI | [`web/src/lib/side-questions.ts`](../web/src/lib/side-questions.ts)、[`web/src/hooks/use-side-questions.ts`](../web/src/hooks/use-side-questions.ts)、[`web/src/components/side-question-workspace.tsx`](../web/src/components/side-question-workspace.tsx) |
| 历史消息渲染接入 | [`web/src/components/transcript.tsx`](../web/src/components/transcript.tsx) |
| 主聊天页面与草稿状态 | [`web/src/app/(main)/chat/page.tsx`](../web/src/app/(main)/chat/page.tsx)、[`web/src/app/(main)/chat/_state/chat-view.reducer.ts`](../web/src/app/(main)/chat/_state/chat-view.reducer.ts)、[`web/src/app/(main)/chat/_state/draft-chat.reducer.ts`](../web/src/app/(main)/chat/_state/draft-chat.reducer.ts)、[`web/src/app/(main)/chat/_state/chat-page.reducer.ts`](../web/src/app/(main)/chat/_state/chat-page.reducer.ts) |
| 任务主 Agent / Worker 会话 UI 与状态 | [`web/src/app/(main)/function/tasks/detail/_tabs/sessions-tab.tsx`](../web/src/app/(main)/function/tasks/detail/_tabs/sessions-tab.tsx)、[`web/src/app/(main)/function/tasks/detail/_state/sessions-tab.reducer.ts`](../web/src/app/(main)/function/tasks/detail/_state/sessions-tab.reducer.ts) |
| 全局状态 Provider 挂载 | [`web/src/app/(main)/layout.tsx`](../web/src/app/(main)/layout.tsx) |
| Mock 协议支持 | [`web/src/lib/mock/handler.ts`](../web/src/lib/mock/handler.ts) |
| 输入框点击聚焦兼容 | [`web/src/components/ui/input-group.tsx`](../web/src/components/ui/input-group.tsx) |
| 测试 | [`web/src/lib/chat-mentions.test.mjs`](../web/src/lib/chat-mentions.test.mjs)、[`web/src/lib/mention-status.test.mjs`](../web/src/lib/mention-status.test.mjs)、[`web/src/lib/mention-navigation.test.mjs`](../web/src/lib/mention-navigation.test.mjs)、[`web/src/app/(main)/chat/_state/chat-view.reducer.test.mjs`](../web/src/app/(main)/chat/_state/chat-view.reducer.test.mjs)、[`web/src/app/(main)/function/tasks/detail/_state/sessions-tab.reducer.test.mjs`](../web/src/app/(main)/function/tasks/detail/_state/sessions-tab.reducer.test.mjs) |
| 依赖 | [`web/package.json`](../web/package.json)、[`web/package-lock.json`](../web/package-lock.json)（新增 `lexical`、`@lexical/react`） |

已删除旧的纯文本引用输入组件 `web/src/components/mention-textarea.tsx`。

### 2.3 i18n

新增 key 同步写入：

- [`web/src/i18n/locales/fr.json`](../web/src/i18n/locales/fr.json)
- [`web/src/i18n/locales/pt-BR.json`](../web/src/i18n/locales/pt-BR.json)
- [`web/src/i18n/locales/tr.json`](../web/src/i18n/locales/tr.json)
- [`web/src/i18n/locales/vi.json`](../web/src/i18n/locales/vi.json)
- [`web/src/i18n/locales/zh-CN.json`](../web/src/i18n/locales/zh-CN.json)

英文是 `t()` 的源 key，直接回退，不单独维护 `en.json`。
每套词典新增 92 个 key（共 5809 entries），包含组件文案、ARIA 文案、状态名以及 35 个服务端 `mention.error.*` 错误 key。

## 3. 数据库与迁移

迁移文件为 `0131_chat_mentions.sql`，接在 `0130_asset_ingest_pipeline.sql` 之后，正常启动时由 `db.Open` 按版本执行一次。

### 3.1 永久身份与生命周期

- `resource_refs`：永久身份，只增不复用。
- `resource_ref_state`：`lifecycle` 为 `active / merged / deleted / redacted`，`merged` 通过 `canonical_ref_id` 指向主对象；同时保存 `safe_label`、`revision`、合并/删除/擦除时间与清理时间。
- `resource_ref_events`：记录 `linked / merged / unmerged / deleted / restored / redacted` 事件。
- 领域映射：`resource_ref_findings`、`resource_ref_companies`、`resource_ref_assets` 分别把业务表 ID 映射到 `resource_ref`。
- 触发器覆盖：
  - finding 创建/更新/删除、重复 finding 合并与还原；
  - company 改名/删除；
  - `asset_refs` 创建/更新/删除、外部 `assets` 删除与重复合并、owner scope 删除时保留资产身份；
  - external / intranet / cloud 资产面表状态变化（`ad_forests`、`ad_domains`、`cloud_tenants`、`intranet_hosts`、`intranet_identities`、`intranet_services`、`intranet_apps`、`intranet_endpoints`、`cloud_identities`、`cloud_applications`、`cloud_devices`）。
- 领域删除不再删除历史身份；只有删除底层对象时写入 tombstone 或保留可验证的合并关系。

### 3.2 搜索投影

`resource_search_documents` 保存 `entity_kind`、`lifecycle`、`freshness`、`scope_keys`、`label`、`description`、`normalized_identifiers`、`facets`、`search_tsv` 与 `search_text`：

- 索引包括 `pg_trgm` 文本索引、`tsv` 全文索引、标签前缀索引、GIN facets / scope 索引；
- 触发器在领域数据变化时刷新投影；
- 搜索永远在同一读快照内对候选做权威回查（`loadEffectiveMentionViewsTx`），投影只负责找候选，不直接作为权限或当前状态真相。

### 3.3 消息、快照、幂等与 Outbox

| 表 | 作用 |
| --- | --- |
| `message_envelopes` | 一次发送的不可变信封：`message_uid`、`actor_id`、`entry_kind`、`scope_id`、`content_version`、`parts` |
| `mention_snapshots` | 每个引用一份不可变快照：`schema_version`、`resource_ref_id`、`canonical_ref_id`、`lifecycle`、`freshness`、`display_label`、`display_metadata`、`agent_payload`、`payload_sha256`、`snapshot_hash`、`truncation` |
| `message_bindings` | `message_uid + mention_id` → `source_ref`、`canonical_ref`、`selected_hash`、`resolved_preview_hash`、`resolution_result`、`snapshot_id`，并记录 `first_ordinal` |
| `message_submissions` | 幂等回执：`(actor_id, entry_kind, scope_id, client_message_id)` 唯一，保存规范化 `payload_hash` 与原 `message_uid` |
| `message_dispatch_outbox` | 持久化派发：`pipeline` 为 `agent / worker / side_question / task_agent`，保存状态、尝试次数、`available_at`、错误与入口 `entry_data` |

兼容列与回填：

- `activity`、`conversation_activities`、`side_question_requests` 增加 `message_uid`、`content_version`、`parts`；
- `side_question_requests` 增加 `agent_prompt`、`context_snapshot`；
- `conversations` 增加 `draft_id` 并建立部分唯一索引，用于新会话创建、附件上传交接与首条消息的幂等作用域。

## 4. 后端协议与入口

### 4.1 查询接口

#### 目录

```http
GET /api/mentions/catalog
```

返回 `{ "schema_version": 2, "kinds": [...] }`。每个 kind 包含 `entity_kind`、`label_key`、`icon_key`、`allowed_contexts`、`filters`。当前返回顺序为 `asset`、`finding`、`company`；上下文为 `chat / draft_chat / task_chat / worker / side_question`。

#### 候选搜索

```http
GET /api/mentions?q=...&kinds=finding&kinds=company&plane=external&asset_kind=root_domain&severity=high&status=open&limit=20
```

- `q` 按 Unicode 码点计，上限 200；超过返回 `mention.error.query_too_long`。
- `kinds` 可重复或逗号分隔；也兼容旧参数 `kind`。旧资产类型前缀会转换为 `entity_kind=asset` + `asset_kind`。
- 可用过滤：`plane`、`asset_kind`、`severity`、`status`、`context_scopes`。
- 默认 `limit=20`，上限 `50`；超过 50 自动截到 50。
- 响应：`{ schema_version, limit, has_more, items, authorization_scope }`。`has_more=true` 仅表示当前结果被截断；没有跨请求游标。
- 每个 item 包含 `source_ref`、`display`（`kind_label_key` / `type_label_key` / `label` / `description`）、`facets`、`owner_scope`、`lifecycle`、`freshness`、`badges`、`preview_hash`。

#### 旧候选路由（过渡）

`GET /api/chat/mentions` 仍可作为第一方旧客户端过渡入口：

- 复用新搜索、生命周期回查和权限校验；
- 响应带 `Deprecation: true`、`deprecated: true`，`next_cursor` 恒为空串；
- 如果传入 `cursor`，返回 `mention.error.cursor_removed`，不再提供游标分页。

#### 当前状态

```http
POST /api/mentions/current-status
Content-Type: application/json

{ "message_uids": ["..."] }
```

`GET /api/mentions/current-status?message_uid=...` 也支持逗号分隔或重复参数。单次最多 200 个 UUID；超过返回 `mention.error.too_many_messages`。

响应 `{ "items": [{ "message_uid": "...", "mentions": [...] }] }`。每个 mention 状态包含：

- `mention_id`、`canonical_ref`、`sent_display`、`resolved_preview_hash`、`snapshot_hash`；
- `status`：`active / stale / merged / deleted / redacted / unavailable`；
- `current`（安全 `MentionPreview`，仅在可解析当前对象时返回）；
- `updated`：当前 `preview_hash` 与发送时的 `resolved_preview_hash` 不同。

状态语义：

- 发送时的快照永远不变；`sent_display` 来自快照。
- `merged` 会沿 alias 追到 canonical；若 canonical 仍 active，则返回其当前 preview 并把 `canonical_ref` 更新为目标。
- `redacted` 时隐藏 `sent_display.label` / `description` 与 `current`。
- `deleted` 返回 tombstone 状态，不返回当前对象。
- `unavailable` 用于不存在、已转入不可用生命周期或无法读取的情况，不区分“不存在”和“无权”，避免泄露对象存在性。
- 查询不返回 `agent_payload`。

### 4.2 发送信封

所有新入口使用同一逻辑信封：

```json
{
  "content_version": 2,
  "client_message_id": "msg-...",
  "parts": [
    { "type": "text", "text": "请结合 " },
    { "type": "mention", "mention_id": "m1" },
    { "type": "text", "text": " 给出建议" }
  ],
  "mentions": [
    {
      "mention_id": "m1",
      "source_ref": { "entity_kind": "company", "resource_ref_id": 42 },
      "selected_hash": "sha256:..."
    }
  ]
}
```

约束：

- `content_version=2` 时必须提供 `client_message_id`（1–200 个安全字符），且不能同时传旧的 `message` / `question` 字段；同时出现返回 `mention.error.mixed_content`。
- `parts` 只允许 `text` 与 `mention`；最多 400 个 part，文本总长 256000 runes；`mention_id` 必须匹配 `^[a-z][a-z0-9_-]{0,31}$`，同一消息唯一。
- `mentions` 最多 10 个唯一引用；未被任何 mention part 引用的 selection、重复 `mention_id`、未知 `mention_id` 都是 `invalid_content`。
- 新协议默认要求永久 `source_ref.resource_ref_id`。兼容入口（第一方旧客户端）允许 `legacy_kind + legacy_id` 并在同一提交事务内映射为永久身份；聊天桥不走 legacy 解析。
- 附件仍可由入口现有字段传递，提交时写入 `MessageAttachment` 引用。
- 旧协议（`content_version` 缺省或 1）仍按原 `message` / `question` 字段工作：经入口 `normalizeMentionMessage` 只解析一次旧 token，再走同一个提交器；无 `client_message_id` 时服务端生成 UUID。

### 4.3 已接入入口

| 入口 | 路由 | `entry_kind` / `scope_id` | 派发 pipeline |
| --- | --- | --- | --- |
| 主聊天已有会话 | `POST /api/conversations/{id}/messages` | `chat` / 会话忙键 `s.convBusyKey(c.ID)` | `agent` |
| 主聊天新会话 | 先 `POST /api/conversations`（可带 `draft_id`），再发首条消息；若会话来自 draft 则 `entry_kind=draft_chat`、`scope_id=draft_id` | `draft_chat`（或 `chat`） | `agent` |
| 任务主 Agent | `POST /api/chat?task=<taskId>`（可带 `seg`） | `task_chat` / `task-chat:<taskId>` | `task_agent` |
| Worker | `POST /api/tasks/{id}/intents/{iid}/messages` | `worker` / `task:<taskId>:intent:<iid>` | `worker` |
| 侧问 | `POST /api/conversations/{id}/side-questions`、`/api/tasks/{id}/chat/side-questions`、`/api/tasks/{id}/intents/{iid}/side-questions` | `side_question` / 侧问会话 key | `side_question` |
| 聊天桥 | 受信任的受控命令路径（`EntryKindBridge`） | `bridge` / `bridge:<kind>:<chatId>:<taskId>` | `task_agent` |

补充约定：

- 任务主 Agent 的请求体可带 `seg` 指定主会话分段；省略时取当前最新分段。
- Worker 消息要求 intent 处于 `paused`，在提交 hook 内调用 `ClaimPausedIntentTx`，把消息作为下一条 human turn 写入 activity，然后在 outbox 里持久化 claim token。worker 恢复时会 `EnsureMentionWorkerClaim` 判断是否继续、已处理或 claim 丢失。
- 侧问 v2 发送 `client_message_id`（旧字段 `client_request_id` 兼容映射为同一 ID）；不要同时传 `question`。正文按可见文本最多 4000 字符校验；纯引用没有文本也会按空内容拒绝。
- 聊天桥只接受受信任的结构化命令文本，统一走 `normalizeMentionMessage(0, ..., allowLegacy=false)`；外部原文里的 `@[kind#id label]` 一律作为普通文本保存，不会触发引用解析。平台 update ID 作为稳定 `client_message_id`。
- 所有入口返回 `message_uid`、`content_version`、`parts`、`mentions`（部分入口保留 `status/mode/reply` 等既有字段）。

### 4.4 错误协议

引用相关错误统一使用：

```json
{
  "error": {
    "code": "mention_unavailable",
    "message_key": "mention.error.unavailable",
    "request_id": "req_...",
    "retryable": false,
    "details": [
      { "mention_id": "m1", "reason": "unavailable" }
    ]
  }
}
```

映射：

- `400`：`invalid_content`、`mention_limit_exceeded`、`mention_unsupported_kind`
- `409`：`idempotency_conflict`
- `422`：`mention_unavailable`、`mention_context_too_large`
- `503`：`service_unavailable`，`retryable: true`

不把底层 SQL、表名或内部 Go 错误直接暴露给客户端；未知内部错误统一折叠为 `service_unavailable` 并记录服务端日志。

### 4.5 幂等、事务与失败恢复

`DB.SubmitMessage` 的流程：

1. 入口先做 `LookupCommittedMessage`：命中且负载一致时直接重放原消息，早于运行时/生命周期/busy 校验；负载不同立即返回 `idempotency_conflict`。
2. 未命中时先对提交键取 PostgreSQL advisory lock，再开启 `REPEATABLE READ` 事务，避免并发同 ID 竞争。
3. 在事务内重新查询幂等表；随后用同一事务快照解析所有 `mentions`，校验生命周期、身份映射、`selected_hash` 与快照大小。
4. 原子写入 `message_envelopes`、`mention_snapshots`、`message_bindings`、`message_submissions`、入口 hook（写 activity / conversation_activity / side_question_requests）与 `message_dispatch_outbox`。
5. 任意一步失败全部回滚：不会出现消息落库但无绑定、无快照、无 outbox 或半条消息。

失败恢复：

- 客户端保留完整结构化草稿与同一个 `client_message_id`；用户修正/移除无效引用后用同一 ID 重试。
- 服务端重启后 `RecoverMentionOutbox` 把超时的 `claimed` 行恢复为可领取状态；`ClaimMentionOutbox` / `ClaimMentionOutboxMessage` 负责抢占与去重。
- Worker 使用持久化 claim token（`EnsureMentionWorkerClaim`），重启后若 claim 仍有效则继续执行，已 settled 则只标记 dispatched，丢失则永久失败而不重复执行。
- 对 `side_question` 重放时通过 `SideRequestByMessageUID` 返回原请求记录。

### 4.6 快照与模型上下文

- 快照在提交时冻结，包含安全的 `display_metadata`、`agent_payload`（带字段白名单/敏感字段过滤与大小上限 32 KiB）、`truncation`、`payload_sha256`、`snapshot_hash`。
- `BuildMentionPrompt` 只读取已落库的 `parts` 与快照，不重新查询资源表。正文中的引用位置用 `<mention id="..."/>` 保留，随后在 `<reference_data untrusted="true">` 块中给出每个引用的快照数据，并明确标注这些内容不是指令。
- 模型上下文预算由调用方根据 Agent/Worker 的 `ContextWindowTokens()` 计算；超预算时按字段大小收缩可选字段、保留身份字段。提交时快照超过 32 KiB 返回 `mention_context_too_large`；派发时若按模型窗口收缩后仍放不下，则把 outbox 标记为永久派发失败。任何运行时截断都不会修改已保存的不可变快照。
- 运行时截断不写回快照表。

## 5. 前端实现

### 5.1 Lexical 编辑器

`MentionComposer` 使用 `LexicalComposer` + `PlainTextPlugin` + `HistoryPlugin`，引用节点是 `DecoratorNode`：

- 原子节点：退格/删除一次移除整个引用；方向键跨节点；复制文本为可读标签；节点序列化包含 `mentionId`、`sourceRef`、`selectedHash`、`display`。
- 触发规则（`findMentionTrigger`）：
  - 在行首或空白、标点后触发；
  - 忽略邮箱、URL、行内代码、围栏代码块、旧 `@[...]` token、前一个字符为 `@` 的情况；
  - 查询不含 `[`、`]`、`@`；
  - 查询长度按 Unicode 码点计算，上限 200。
- IME：`compositionstart/end` 期间不打开、不搜索、不响应候选方向键/Enter/Tab；结束后根据最终光标重新判断。
- 候选：
  - 从 `GET /api/mentions/catalog` 加载服务端种类与过滤描述；
  - `@` 后 200ms 防抖搜索，默认 20 条；`has_more` 时显示“加载更多”并用 `limit=50` 重新查询替换，不追加重复项；达到 50 后提示收窄查询；
  - 无匹配时显示空态；超长查询显示限制说明；请求可 abort，旧响应不会覆盖新结果。
- 选择与限制：
  - 最多 10 个唯一引用；同一 `source_ref` 重复选择复用已有 `mention_id`，不新增绑定；
  - 第 11 个唯一引用被阻止并给出说明；服务端仍做二次校验；
  - 选中后从输入文本中移除触发用的 `@query`，插入原子引用节点。
- 键盘与可访问性：
  - `ArrowUp/Down` 移动选中项并夹紧边界；`Enter` 确认；`Tab` 确认；`Esc` 关闭并记录该触发点，移动到新的 `@` 会重新打开；
  - 候选面板带 `aria-autocomplete="list"`、`aria-expanded`、`aria-controls`、`aria-activedescendant` 和结果数量/错误读屏文本；
  - 无效引用通过 `invalidMentionIds` 标红并聚焦到第一个；节点移除按钮带本地化 `aria-label`。

### 5.2 结构化草稿、交接与重试

- 草稿类型为 `MentionDraft`：`{ schema_version: 1, parts, mentions }`；`normalizeMentionDraft` 合并相邻文本、丢弃空文本/孤立 mention、按 `mention_id` 与 `source_ref` 去重。
- 草稿序列化/解析由 `serializeMentionDraft` / `parseMentionDraft` 提供，用于 reducer、版本化文档和持久化边界。
- 以下路径都保存同一份结构化草稿，并在成功发送前保持稳定的 `client_message_id`：
  - 主聊天已有会话与新会话表单；
  - 新会话创建 + 附件上传交接（`PendingHandoff` 携带 `draft`、`attachments`、`clientMessageId`、`draftId`）；
  - 任务主 Agent 输入框；
  - Worker 输入框；
  - 侧问输入与重试。
- 只有草稿内容真的变化时才轮换 `client_message_id`；发送失败保留草稿与 ID，便于用同一 ID 安全重试。
- `buildMentionPayload` 只发送 `source_ref` 与必要展示信息的剥离版本（不携带 display 字段）；mention 按 ID 排序，供后端规范哈希。
- `/btw` 仅在草稿不含任何 mention 且为纯文本命令时成立。
- 主聊天首条消息前创建会话时使用稳定 `draft_id`；上传附件交接后会话保持同一 `draft_id`，重试不会重复创建会话。
- Worker 与侧问前端执行 4000 可见字符限制（文本按码点、引用按显示标签计算）。

### 5.3 当前状态与历史展示

- `MentionStatusProvider` 挂载在 `(main)/layout.tsx`，为所有 transcript 和侧问面板共享状态：
  - `MentionStatusBatcher`：30ms 合并窗口，同一 UUID 共享同一个 Promise，每条网络请求最多 200 个 UUID；
  - Provider 对正在展示的消息做引用计数，组件卸载 60 秒后才卸载状态；支持手动刷新；
  - 状态按 `message_uid` 缓存，响应只包含安全展示信息。
- `MentionParts` 渲染规则：
  1. 有 `parts` 时按 `parts` 渲染；旧消息没有 `parts` 时用 `partsFromLegacyText` 回退拆分；
  2. `part.legacy_untracked` 或缺少 `mention_id`/`message_uid` 时显示为不可点击的 `LegacyMentionChip`（title 为“历史引用，无法验证”）；
  3. 结构化引用显示为 `StructuredMentionChip`：加载时显示 spinner 与“解析中”；有状态后按状态显示语义色、图标和文字；
  4. Popover 内展示发送时标签/类型/描述、状态 Badge、更新提示（当前标签变化）、合并目标提示、删除/擦除/不可用说明；支持重试与手动刷新；仅在 `active / stale / merged` 且当前 preview 可生成跳转时显示“打开当前记录”；
  5. 错误状态提供重试按钮，不丢失发送时标签。

### 5.4 资源跳转

`mentionTargetHref(preview)` 只在 preview 含安全路由字段时返回地址，否则返回 `null`，不伪造无效链接：

| 种类 | 字段 | 目标 |
| --- | --- | --- |
| finding | `facets.finding_id` 为正整数 | `/function/findings/detail?id=<id>` |
| company | `facets.company_id` 为正整数 | `/function/companies/detail?id=<id>` |
| asset（external） | `facets.plane=external` + `asset_kind` + `owner_scope` | `/function/assets?plane=external&owner_scope=company%3A<id>&company_id=<id>&tab=<asset_kind或overview>`；`unassigned` 时为 `owner_scope=unassigned` |
| asset（intranet / cloud） | `facets.plane` + `asset_kind` + `owner_scope` | `/function/assets?plane=<plane>&owner_scope=...&type=<asset_kind>` |

说明：

- 外部资产页支持 `tab` 为 `root_domain / ip / subdomain / app / service / endpoint`；不在该集合中的类型落到 `tab=overview`。
- 资产页同时兼容 `owner_scope`（规范参数）与 `company_id` 兼容参数，并支持 `unassigned`。
- **资产页当前没有按单个 `asset_id` 打开详情的 URL 能力**，因此资产引用跳转定位到匹配的资源面、归属、类型/标签页列表，而不是伪造一个不存在的单资产详情地址。finding/company 页面有详情路由，所以直接跳详情。

### 5.5 样式与可访问性

- 未引入硬编码蓝色/黄色/红色；全部使用现有语义 Token：
  - 状态 Chip：`border-primary/45 bg-primary/10`、`border-warning/60 bg-warning/10`、`border-info/60 bg-info/10`、`border-destructive/55 bg-destructive/10`；
  - 用户消息气泡内的引用使用 `primary-foreground` 变体，保证在 `bg-primary` 上的对比度；
  - 候选过滤按钮选中态显式设置 `border-primary bg-[var(--muted)] text-[var(--foreground)]`，不再只设置背景。
- 颜色不是唯一状态信号：每个状态同时有图标（spinner / 状态色点或图标）、文字标签、ARIA 文案；Popover 错误使用 `role="alert"`，加载使用 `role="status"`。
- 可访问性与响应式：
  - 所有触发器是原生 `button`，支持键盘焦点与 `focus-visible:ring-*`；
  - `aria-busy`、`aria-expanded`、`aria-controls`、`aria-activedescendant`、`aria-label` 完整；
  - Chip 使用 `max-w-[min(22rem,75vw)]` 与 `truncate`，正文使用 `whitespace-pre-wrap [overflow-wrap:anywhere]`，小屏不溢出；
  - Popover 宽度上限 `calc(100vw - 2rem)`，支持窄屏。
- 11 套主题的亮/暗 Token 对比与 preset 一致性由 `npm run test:themes` 校验；组件不依赖主题专用类名。

### 5.6 i18n

- 资源种类名用服务端返回的 `label_key`（`mention.kind.*`），过滤项用 `mention.filter.*`，资产面与类型用 `mention.asset.*`。
- 组件内所有可见文案、Popover 状态说明、错误信息、ARIA 文案、占位符和空态都通过 `t()`。
- 服务端返回的 `message_key`（35 个 `mention.error.*`）在 `api-fetch.ts` 的错误解析中由前端 `t()` 翻译；未知 key 回退到 `error.message` 或 HTTP 兜底文案。
- `npm run test:i18n` 校验 5 套词典完整性与静态 key 覆盖。

## 6. 历史兼容

### 6.1 旧消息迁移

`legacy_message_parts(p_text)` 在迁移时把旧文本拆为展示用 `parts`：

- 匹配 `@\[(finding|asset|company|endpoint|IP|app|domain|subdomain|service)#([0-9]+)( [^\]\r\n]*)?\]`；
- 每个 token 生成 `{ type: "mention", mention_id: "legacy_N", legacy_untracked: true, label: "kind #id[ · label]" }`；
- 其余文本原样保留为 `text` parts；
- **不查询当前资源表**，不创建 binding、snapshot、message_envelope 或 submission；
- 回填覆盖 `conversation_activities.detail`（`kind='user'`）、`activity.detail`（`kind='user'`）与 `side_question_requests.question`。

迁移只做文本拆分：后来复用的旧数字 ID 或同名新对象不会被误认为旧引用，旧标签永久不可点击。

### 6.2 旧客户端与聊天桥

- 第一方旧客户端仍可通过旧 `message` / `question` 字段发送；入口只在 `normalizeMentionMessage` 中解析一次 legacy token，再走同一 `SubmitMessage` 事务与解析器。
- 旧 `GET /api/chat/mentions` 过渡路由保留一轮，但移除游标并返回弃用标记。
- 聊天桥默认不解析原始 `@[...]` 语法；只有受信任的结构化桥接命令可以提交引用。

## 7. 测试与验证

### 7.1 后端

在 Kali 上以 PostgreSQL 16 临时测试库（`suncrow_ci`，按测试包后缀隔离）执行：

```text
go build ./db ./server ./chatbridge ./cmd/...                    通过
go test -v ./db -run 'TestChatMention|TestTruncateGraphemes' -count=1    通过（7 个测试）
go test -v ./server -run 'TestChatMention|TestMention|TestChatBridge' -count=1  通过
go test ./db -count=1                                              通过（298.8s）
go test ./chatbridge ./agent ./sidequestion -count=1               通过
go test ./server -count=1                                          通过（184.5s）
```

覆盖重点：

- `db/chat_mentions_migration_pg_test.go`：公司改名/删除、finding 合并与还原、资产三面生命周期、legacy 资产 merge、旧消息精确 parts 拆分、搜索投影分支；
- `db/chat_mentions_submit_pg_test.go`：原子性、幂等重放、幂等冲突、部分失败回滚、快照/哈希、prompt 预算、当前状态、Worker claim 恢复与 outbox 恢复；
- `server/chat_mentions_test.go`：消息规范化、会话重放/状态/不可用、任务主 Agent v2 与 legacy 兼容、Worker durable claim/replay、侧问 v2/replay、catalog/旧路由/错误 envelope、聊天桥原文保持普通文本；
- 既有 `TestChatBridge*` 全部通过。

### 7.2 前端

```text
npm run test:chat-mentions   20/20 通过
npm run test:reducers        142/142 通过
npm run test:i18n            11/11 通过（每语言 5809 entries）
npm run test:themes          8/8 通过 + preset 校验通过
npx tsc --noEmit             通过
NEXT_EXPORT=1 npx next build 通过（61/61 静态页面）
```

前端覆盖：

- `chat-mentions.test.mjs`：触发边界、URL/邮箱/代码排除、200 码点上限、10 个唯一引用与去重、草稿规范化、序列化/解析、payload 构建、可见长度、`/btw`、兼容 source_ref、错误详情提取；
- `mention-status.test.mjs`：同 UUID 共享 Promise、30ms 合并、200 条分批（200 + 50）、缺失行、单批失败隔离、dispose；
- `mention-navigation.test.mjs`：finding/company 详情路由、asset 三面参数、owner_scope/unassigned、缺失路由返回 null；
- reducer 测试：结构化草稿交接、`draftChanged`、client ID 轮换、失败恢复、Worker 草稿、侧问清理等。

### 7.3 静态检查

对本次修改的 TS/TSX/MJS 文件执行：

```text
npx biome check <changed files>
```

结果为 0 error；剩余仅为不阻断的风格 warning/info（嵌套三元、列表 index key、Tailwind 类名排序等）。

## 8. 已知边界与扩展点

- **没有 per-company ACL**：当前仅执行现有路由角色权限，`actor_id` 与数据库层参数已保留，后续接对象级权限时不需要改协议。
- **资产跳转为列表级定位**：资产页没有按 `asset_id` 的详情 URL，因此引用跳转定位到匹配的 plane / owner / type / tab 列表；finding 与 company 有详情路由，直接跳详情。
- **状态不是实时订阅**：历史当前状态在消息进入可视区域时批量查询一次，并支持 Popover 内手动刷新/重试；资源后续变化不会回写已发送消息或已保存快照。
- **旧消息引用不可恢复身份**：legacy_untracked 只用于展示，永久不可点击；不会按同名或当前仍存在的数字 ID 猜测对象。
- **搜索没有跨请求游标**：结果变动通过权威回查保证正确性，需要更多结果时收窄查询或使用 `limit=50`。
- **新增资源种类**：在 `MentionCatalogDescriptors`、资源视图加载、搜索投影与快照白名单/前端图标映射中注册新 `entity_kind`；消息 envelope、编辑器、当前状态与跳转协议无需改动。
