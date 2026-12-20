# Suncrow 只读 MCP Server

状态：已落地（2026-12）。

Suncrow 提供一个只读的 MCP Streamable HTTP 端点，供外部 Agent、IDE 或自动化客户端通过 15 个只读工具查询企业、三资源域资产、采集缺口、扫描作业和漏洞。它复用控制台的会话 Bearer Token，不引入第二套匿名接口。

## 端点

```text
POST /api/mcp/server
```

- 协议：MCP Streamable HTTP，JSON-RPC 2.0；
- 支持协议版本：`2025-06-18`、`2025-03-26`、`2024-11-05`；
- 响应：`POST` 返回一个 JSON-RPC 响应；`initialize` 同时返回 `Mcp-Session-Id`；
- `GET` 返回 `405`（本服务不提供 SSE 推流）；`DELETE` 返回 `204`，用于客户端结束会话；
- 鉴权：与 `/api/*` 相同，必须发送 `Authorization: Bearer <token>`；
- 权限：需要 `View` 能力；被禁用用户、已撤销会话和修改密码后的旧 token 会立即失效。

## 客户端配置

远程 MCP 客户端填写：

```json
{
  "mcpServers": {
    "suncrow": {
      "type": "http",
      "url": "http://<panel-host>:8787/api/mcp/server",
      "headers": {
        "Authorization": "Bearer <session-token>"
      }
    }
  }
}
```

Token 通过控制台登录接口 `POST /api/auth/login` 获取。当前版本不提供长期只读 API Key；如果需要在 CI 中长期使用，建议单独创建一个低权限用户并定期轮换会话，或等待后续的专用 MCP Token。

## 工具

| 工具 | 用途 |
| --- | --- |
| `suncrow_list_companies` | 列出企业、范围规则和资产计数，获取 `company_id` |
| `suncrow_asset_overview` | 企业或未归属资产的类型、质量和活跃度概览 |
| `suncrow_search_assets` | 使用与资产页相同的 DSL 分页查询资产 |
| `suncrow_get_asset_context` | 读取资产深上下文：DNS、证书、HTTP、服务、ASN/RDAP、关系、来源、扫描历史和缺口 |
| `suncrow_list_asset_families` | 按根域聚合的资产族列表 |
| `suncrow_get_asset_family` | 单个资产族的根域、子域、服务、端点和关联 IP |
| `suncrow_asset_plane_overview` | 企业、未归属或全部范围下的内网/云资源域概览：类型计数、加入状态、缺字段、网络作用域、来源健康与能力状态 |
| `suncrow_search_asset_plane` | 在单个内网/云资源域内检索主机、服务、域、身份、租户、应用与设备，返回稳定 `ref_id` |
| `suncrow_get_asset_plane_item` | 按 `ref_id` 读取单条内网/云资源的归一摘要、结构化字段、来源观测与跨域关系（不返回凭据与观测证据） |
| `suncrow_list_collection_gaps` | 查询共享资产采集缺口队列：缺失字段、截图失败或不可用、陈旧资产、来源失败与授权缺口 |
| `suncrow_list_scan_jobs` | 扫描作业列表和进度 |
| `suncrow_get_scan_job` | 单个作业、步骤、工作项、观测、候选和 artifact 元数据 |
| `suncrow_get_scan_diff` | 两个扫描作业之间的新增、变更、消失资产，包含字段级变化，可按变化类型和字段筛选 |
| `suncrow_list_findings` | 漏洞列表，支持严重度、状态、任务、企业、资产范围和关键词过滤 |
| `suncrow_get_finding` | 单个漏洞详情、报告、证据和关联资产 |

所有工具均为只读。`suncrow_search_assets` 在没有 `dsl`、`company_id`、`task_id` 或 `type` 时拒绝执行，避免外部 Agent 一次拉取整库。

## DSL 示例

```text
domain~"example.com"
status_code>=400 AND technology=nginx
port==443 AND country=="US"
first_seen>="2026-01-01" AND has_screenshot==true
scan_job_id==1234
```

完整字段与资产页搜索框一致。`type` 是独立参数，不写进 DSL。

## 安全边界

- 只读：没有创建扫描、修改资产、删除数据或执行命令的工具；
- 脱敏：`password`、`token`、`secret`、`api_key`、`authorization`、`cookie` 等键统一替换为 `***`；
- 截断：单个字符串最多 4096 个字符，数组最多 200 项，响应超过 4 MiB 时直接拒绝，要求调用方缩小查询；
- 证据：漏洞流量绑定的请求/响应头快照会被清空，与漏洞 JSON 导出的策略一致；
- 审计：每次工具调用写入 `audit_events`，动作名为 `mcp.tool.call`，记录调用者、工具名和成功/失败，不记录参数内容；
- 网络：不向目标发包；MCP 查询只读数据库和已落库的 artifact 元数据。

## curl 自检

```bash
TOKEN='<session-token>'

curl -sS http://127.0.0.1:8787/api/mcp/server \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"curl","version":"1"}}}'

curl -sS http://127.0.0.1:8787/api/mcp/server \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'

curl -sS http://127.0.0.1:8787/api/mcp/server \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"suncrow_list_companies","arguments":{"search":"示例企业"}}}'
```

## 与控制台 MCP 页面的区别

`/system/mcp` 管理的是 Suncrow Agent **消费**的外部 MCP 工具服务器（stdio/http/sse）。本页描述的 `/api/mcp/server` 是反方向：让外部 Agent **读取** Suncrow 的资产与扫描数据。两者互不影响。
