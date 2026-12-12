# Suncrow 声明式采集插件

> 状态：后端协议、签名校验、运行记录和管理页已落地。当前是可审计的“HTTP JSON 采集器”，
> 不是任意代码插件市场。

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

正式运行必须显式选择企业。试运行不会写入资产，也不会创建正式运行记录。

## 5. 管理页

入口：`Scan resources / Config & monitoring -> Collector plugins`。

页面支持：

- 按名称、slug、来源主机和 Key ID 搜索；
- 区分已签名和未签名插件；
- 导入 JSON 文件或直接粘贴 manifest；
- 启用/禁用、试运行、正式运行；
- 配置、轮换和删除加密凭据；
- 查看映射结果和错误摘要；
- 查看正式运行历史；
- 系统管理员登记 Ed25519 公钥。

## 6. 安全边界

- 重定向会逐跳重新校验 scheme、主机和 allowlist，不能借助 302 跳出白名单；
- 凭据只在服务端解密并注入请求 Header，API、运行结果和日志都不返回明文；
- 客户端不会执行插件中的命令、模板或脚本；
- 响应只在内存中解析，超过上限立即拒绝；
- 输出字段使用固定白名单，不支持任意 SQL/JSONPath 写入；
- 正式运行才写资产，试运行只返回预览；
- 插件结果与 FOFA、Hunter、流量导入一样保留 provenance，不伪装成直接扫描观测。

## 7. 当前限制

- 只有单次 HTTP JSON 请求，不支持分页游标、OAuth 交换和 mTLS；
- 不支持插件市场、远程索引、自动更新和撤销列表；
- 不支持响应中的二进制、文件下载或 HTML 抓取；
- 不是被动扫描钩子；当前运行需要操作员显式选择目标和触发；
- 大规模采集应使用专用连接器，而不是把采集插件当作通用爬虫。
