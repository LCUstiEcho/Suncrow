# Suncrow 声明式采集插件

> 状态：后端协议、签名校验、运行记录、签名注册源、隔离目录、管理员审核、撤销和内置定时同步已落地。
> 当前是可审计的“HTTP JSON 采集器”分发体系，不是任意代码插件市场。

## 1. 设计目标

资产收集需要不断接入新的商业 API、企业内部接口和授权商店。直接允许节点执行第三方脚本会绕过
授权范围、出网审计和结果契约，因此 Suncrow 采用声明式协议：

- 插件是一份 JSON manifest，不是可执行文件；
- 一次运行只允许一个 HTTP JSON 动作；
- 请求必须命中 `egress.allow_hosts`；
- 限制目标数、响应大小、超时和每分钟请求数；
- 只把 `field_map` 声明的字段写入资产库；
- 已签名插件使用 Ed25519 校验；
- 未签名插件只能显式确认后导入，且默认禁用、只能试运行；
- 正式运行统一写入 `asset_provenance.source_kind = collector`。

## 2. Manifest

```json
{
  "schema": "suncrow.collector/v1",
  "slug": "example-feed",
  "name": "Example Feed",
  "version": "1.0.0",
  "description": "Authorized asset feed",
  "license": "Operator-provided",
  "source_url": "https://api.example.com/docs",
  "egress": {
    "allow_hosts": ["api.example.com"],
    "allow_http": false,
    "max_requests_per_minute": 30,
    "timeout_seconds": 20
  },
  "inputs": ["domain"],
  "outputs": ["domain", "url", "app_name", "bundle_id"],
  "action": {
    "type": "http_json",
    "method": "GET",
    "url_template": "https://api.example.com/v1/search?q={target}",
    "credential_headers": [
      {
        "header": "Authorization",
        "secret": "token",
        "prefix": "Bearer "
      },
      {
        "header": "X-API-Key",
        "secret": "api_key"
      }
    ],
    "results_path": "data.items",
    "field_map": {
      "domain": "host",
      "url": "url",
      "app_name": "name",
      "bundle_id": "bundle_id"
    }
  },
  "limits": {
    "max_targets_per_run": 50,
    "max_response_bytes": 2097152
  }
}
```

### 2.1 约束

- `schema` 必须是 `suncrow.collector/v1`；
- `slug` 为 2–64 位小写字母、数字、点、下划线或连字符；
- `action.type` 当前只支持 `http_json`；
- `action.method` 只支持 `GET` / `POST`；
- `url_template` 必须包含 `{target}`、`{domain}` 或 `{ip}`；
- 默认只允许 HTTPS；只有 `egress.allow_http = true` 时才允许 HTTP；
- 单次最多 500 个目标，响应上限最大 8 MiB；
- `field_map` 至少映射一个资产身份字段：`domain`、`ip`、`url`、`app_name` 或 `bundle_id`；
- `Authorization`、`Cookie`、`X-API-Key`、`Proxy-Authorization` 不允许把明文写在公开 manifest 中；
  只能通过 `credential_headers` 引用逻辑密钥名。

`credential_headers` 只声明“哪个 Header 使用哪个逻辑密钥”，签名清单中永远没有密钥值。
操作员在插件管理页单独录入凭据，服务端使用实例密钥进行 AES-256-GCM 加密后再写入
`scan_collection_plugin_credentials`。管理 API 只返回字段名，不返回明文。

当前只支持把凭据注入 HTTP Header。需要 OAuth 交换、mTLS 或把密钥放进 query string 的数据源
仍应使用专用连接器；不要把长期密钥直接写进 `url_template`，它会进入插件库和签名摘要。

## 3. 签名

签名覆盖 manifest 规范化后的 canonical JSON：

1. 去掉 `name`、`version` 等字段两端空白；
2. 小写 `slug` 和 `action.type`，大写 `action.method`；
3. 填充默认限速、超时、目标数和响应大小；
4. 使用确定性 JSON 编码后 SHA-256；
5. 使用 Ed25519 对 canonical JSON 签名，结果以 base64 保存。

服务端只保存公钥。私钥必须留在发布方，不应上传到 Suncrow。

### 3.1 签名索引

注册源指向一份 `suncrow.collector-index/v1` 文档。发布方先对每个 manifest 单独签名，再对整个
索引文档签名：

```json
{
  "schema": "suncrow.collector-index/v1",
  "name": "Example collector registry",
  "generated_at": "2026-12-12T00:00:00Z",
  "entries": [
    {
      "manifest": {
        "schema": "suncrow.collector/v1",
        "slug": "example-feed",
        "name": "Example Feed",
        "version": "1.0.0"
      },
      "signature": "base64-ed25519-signature-of-manifest",
      "key_id": "release-2026"
    }
  ],
  "signature": "base64-ed25519-signature-of-index",
  "key_id": "release-2026"
}
```

索引签名覆盖规范化后的整个文档（去掉 `signature` 和 `key_id`，并规范化所有 manifest）。
启用 `require_signature` 时，索引签名、每个条目的签名和 `key_id` 缺一不可。

同步后的条目进入隔离目录，状态为 `pending`。只有 SystemAdmin 审核为 `approved` 后才能安装。
`auto_approve` 仅在索引信封和条目都已签名时生效，不会放宽未签名条目。

### 3.2 撤销列表

注册源可以同时提供 `suncrow.collector-revocations/v1` 文档：

```json
{
  "schema": "suncrow.collector-revocations/v1",
  "generated_at": "2026-12-12T00:00:00Z",
  "revocations": [
    {
      "slug": "example-feed",
      "version": "1.0.0",
      "manifest_sha256": "64-hex-characters",
      "reason": "credential leak",
      "severity": "critical"
    }
  ],
  "signature": "base64-ed25519-signature",
  "key_id": "release-2026"
}
```

撤销支持三种粒度：

- 只写 `version`：撤销该 Slug 的指定版本；
- 只写 `manifest_sha256`：只撤销完全匹配的清单；
- 两者都写：同时匹配版本和摘要；
- 两者都为空：非法，必须至少指定一个。

撤销在索引同步、安装和每次运行前都会重新检查。匹配的已安装插件会立即禁用并记录
`revoked_at` / `revoked_reason`。撤销后的插件不能启用、导入或运行。管理员也可以在本地直接创建
撤销记录，来源标记为 `local`。

### 3.3 版本切换与回滚

同一个 Slug 只允许一个启用版本。安装新版本并选择“立即启用”时，旧版本会自动禁用；回滚只需
重新启用目标旧版本。版本清单摘要不可变：相同 `slug@version` 出现不同摘要会被拒绝。

### 3.4 定时同步

每个注册源可以配置独立的同步周期（`sync_interval_minutes`）：

- `0`：仅手动同步；
- `15..10080`：每 15 分钟到 7 天自动同步一次，管理页提供每小时、6 小时、12 小时、每天和每周预设；
- 自动同步在同一次任务里刷新签名索引和撤销列表；
- 调度器以 active-passive 单例运行，并用 PostgreSQL 行锁原子领取到期注册源，多控制面切换时不会重复执行同一时间槽；
- 注册源列表返回 `next_sync_at`、`last_attempt_at` 和 `last_status`，管理页展示成功、失败、下次同步时间和最近错误；
- 手动“同步索引”和“同步撤销”按钮始终保留，用于立即重试。

## 4. API

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/scan/collection-plugins` | View | 列出插件 |
| `POST` | `/api/scan/collection-plugins/import` | Operate | 导入 manifest 和可选签名 |
| `PATCH` | `/api/scan/collection-plugins/{id}` | Operate | 启用或禁用 |
| `GET` | `/api/scan/collection-plugins/{id}/runs` | View | 运行记录 |
| `POST` | `/api/scan/collection-plugins/{id}/run` | Operate | 试运行或正式运行 |
| `GET` | `/api/scan/collection-plugins/{id}/credentials` | View | 查看已配置字段名，不返回值 |
| `PUT` | `/api/scan/collection-plugins/{id}/credentials` | Operate | 新增或轮换凭据，留空字段保持原值 |
| `DELETE` | `/api/scan/collection-plugins/{id}/credentials` | Operate | 删除该插件的全部凭据 |
| `GET` | `/api/scan/collection-plugins/keys` | SystemAdmin | 列出签名公钥 |
| `POST` | `/api/scan/collection-plugins/keys` | SystemAdmin | 登记签名公钥 |
| `GET` | `/api/scan/collection-plugins/sources` | View | 列出注册源 |
| `POST` | `/api/scan/collection-plugins/sources` | SystemAdmin | 新增注册源 |
| `PATCH` | `/api/scan/collection-plugins/sources/{id}` | SystemAdmin | 修改注册源 |
| `POST` | `/api/scan/collection-plugins/sources/{id}/delete` | SystemAdmin | 删除注册源 |
| `POST` | `/api/scan/collection-plugins/sources/{id}/sync` | SystemAdmin | 同步签名索引 |
| `POST` | `/api/scan/collection-plugins/sources/{id}/sync-revocations` | SystemAdmin | 同步撤销列表 |
| `GET` | `/api/scan/collection-plugins/catalog?source_id=&status=` | View | 查看隔离目录 |
| `POST` | `/api/scan/collection-plugins/catalog/{id}/review` | SystemAdmin | 批准或拒绝目录条目 |
| `POST` | `/api/scan/collection-plugins/catalog/{id}/install` | SystemAdmin | 安装目录条目 |
| `GET` | `/api/scan/collection-plugins/revocations` | View | 查看撤销记录 |
| `POST` | `/api/scan/collection-plugins/revocations` | SystemAdmin | 本地撤销 |

正式运行必须显式选择企业。试运行不会写入资产，也不会创建正式运行记录。

## 5. 管理页

入口：`Scan resources / Config & monitoring -> Collector plugins`。

页面支持：

- 插件清单、插件目录、注册源、撤销四个工作区；
- 按名称、slug、来源主机和 Key ID 搜索；
- 区分已签名和未签名插件；
- 配置 HTTPS 注册源、自动同步周期并手动重试索引和撤销列表；
- 查看下次同步时间、最近尝试结果和错误原因；
- 审核目录条目、查看清单摘要、安装并选择是否立即启用；
- 查看插件来源（手动 / 注册源）和撤销状态；
- 创建本地撤销，支持按版本、摘要或整个 Slug；
- 导入 JSON 文件或直接粘贴 manifest；
- 启用/禁用、试运行、正式运行；
- 配置、轮换和删除加密凭据；
- 查看映射结果和错误摘要；
- 查看正式运行历史；
- 系统管理员登记 Ed25519 公钥。

## 6. 安全边界

- 重定向会逐跳重新校验 scheme、主机和 allowlist，不能借助 302 跳出白名单；
- 注册源客户端默认拒绝 loopback、link-local 和云元数据地址；只有
  `SUNCROW_COLLECTOR_REGISTRY_ALLOW_LOCAL=1` 时才允许 loopback 测试源；
- 注册源、目录、撤销和审核动作都会写入 `scan_collection_plugin_audit`；
- 凭据只在服务端解密并注入请求 Header，API、运行结果和日志都不返回明文；
- 客户端不会执行插件中的命令、模板或脚本；
- 响应只在内存中解析，超过上限立即拒绝；
- 输出字段使用固定白名单，不支持任意 SQL/JSONPath 写入；
- 正式运行才写资产，试运行只返回预览；
- 插件结果与 FOFA、Hunter、流量导入一样保留 provenance，不伪装成直接扫描观测。

## 7. 当前限制

- 只有单次 HTTP JSON 请求，不支持分页游标、OAuth 交换和 mTLS；
- 支持管理员配置的签名远程索引、隔离审核、版本切换和撤销，但不提供匿名公共市场，也不下载可执行代码；
- 注册源已支持内置定时同步，但不会替操作员自动批准未签名条目或绕过审核；
- 不支持响应中的二进制、文件下载或 HTML 抓取；
- 不是被动扫描钩子；当前运行需要操作员显式选择目标和触发；
- 大规模采集应使用专用连接器，而不是把采集插件当作通用爬虫。
