# 资产入库钩子

资产入库钩子（asset ingest hooks）把“新资产被发现”变成一条可订阅的事件流：Suncrow
在资产写入事务中记录 durable outbox，后台单例角色异步 POST 到运营方配置的
webhook/collector。资产写入不等待 HTTP，投递失败也不会回滚资产。

管理入口：**扫描 → 配置监控 → 资产钩子**（`/scan/ingest-hooks`）。

## 1. 事件语义

- 每一条**新插入**的资产行产生一个事件：`root_domain`、`subdomain`、`ip`、`app`、
  `service` 或 `endpoint`。
- 更新已有资产不会重复产生“首次发现”事件；同一资产行的事件由唯一索引保证幂等。
- 服务/端点的 host 联动会同时产生 root/subdomain/IP 事件；钩子可按资产类型过滤，
  被动扫描器通常只订阅 `subdomain`、`service`、`endpoint`、`app`。
- 事件在同一个数据库事务里写出；资产提交成功则事件一定存在，进程崩溃后由数据库
  中的 outbox 继续投递。

## 2. 投递协议

请求：

```http
POST /your/collector HTTP/1.1
Content-Type: application/json
User-Agent: Suncrow-Ingest-Hook/1.0
X-Suncrow-Event: asset.discovered
X-Suncrow-Hook: 12
X-Suncrow-Delivery: 345
```

Body：

```json
{
  "event": "asset.discovered",
  "event_id": 456,
  "delivery_id": 345,
  "hook_id": 12,
  "hook_name": "passive-scanner",
  "sent_at": "2026-12-12T05:00:00Z",
  "asset": {
    "id": 789,
    "type": "subdomain",
    "company_id": 3,
    "domain": "api.example.com",
    "root_domain": "example.com",
    "record_type": "A",
    "record_value": ["203.0.113.10"],
    "first_seen": "2026-12-12T05:00:00Z",
    "last_seen": "2026-12-12T05:00:00Z"
  }
}
```

接收端返回任意 `2xx` 视为成功。3xx 不跟随；4xx/5xx、超时、DNS/连接失败都会按
指数退避重试（30 秒起，上限 30 分钟，默认最多 5 次，可配置 1–20 次）。

## 3. HMAC 签名

配置密钥后，请求带：

```http
X-Suncrow-Timestamp: 1765515600
X-Suncrow-Signature: sha256=<hex>
```

签名内容为：

```text
HMAC-SHA256(secret, timestamp + "." + raw_body)
```

接收端应校验时间戳窗口（建议 ±5 分钟），并使用常量时间比较。没有配置密钥时请求
不签名；生产环境建议始终配置。

## 4. 过滤与安全

- `asset_types` 为空表示全部资产类型；`company_ids` 为空表示全部企业。
- URL 必须是绝对 `http(s)` 地址，不能带 userinfo。
- 默认拒绝 loopback、link-local、未指定地址和组播；`169.254.0.0/16` 元数据地址
  始终拒绝。需要访问同机 collector 时显式设置
  `SUNCROW_INGEST_HOOK_ALLOW_LOCAL=1`，link-local 仍然拒绝。
- 不跟随重定向，避免 302 绕过 SSRF 检查。
- 额外请求头以加密 JSON 存储；`Host`、`Content-Length`、`Connection`、
  `Transfer-Encoding`、`Upgrade` 由 Suncrow 管理，不允许覆盖。
- HMAC 密钥和请求头都走 `SUNCROW_SECRET_KEY` 的 AES-GCM 密封存储，列表 API 只返回
  是否存在，不返回值。
- 投递记录保留 30 天；删除钩子会级联删除其投递记录。

## 5. 运维

- 页面提供“测试”按钮，发送一条 `test: true` 的合成事件，走完全相同的签名和 SSRF
  路径。
- “记录”查看最近 50 次投递的状态、尝试次数、HTTP 状态和错误。
- 停用钩子后不再为它创建新投递；已经进入队列的投递会标记为失败并记录原因。
- 控制面 active-passive 模式下，只有持有单例锁的实例运行 dispatcher；实例故障后
  由新 leader 继续消费 outbox。

## 6. API

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/scan/ingest-hooks` | View | 钩子列表和投递计数 |
| POST | `/api/scan/ingest-hooks` | Operate | 新建钩子 |
| PATCH | `/api/scan/ingest-hooks/{id}` | Operate | 部分更新；省略 `secret` 保持原值 |
| DELETE | `/api/scan/ingest-hooks/{id}` | Operate | 删除钩子 |
| POST | `/api/scan/ingest-hooks/{id}/test` | Operate | 发送测试事件 |
| GET | `/api/scan/ingest-hooks/{id}/deliveries` | View | 最近投递记录 |
