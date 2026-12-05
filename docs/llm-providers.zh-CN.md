# LLM 服务商、连接检测与额度

Suncrow 在 **系统 → LLM** 中管理模型配置。每条配置保存 Agent 与任务实际使用的协议格式、端点、
模型、凭据、代理、请求限制和故障转移策略。API Key 在服务端加密保存，不会返回浏览器。

服务商选择器包含订阅套餐、模型厂商、聚合平台和本地运行时。对于已知服务商，Suncrow 会预填
端点、推荐模型和专用请求头，大多数托管服务商无需展开完整表单即可完成配置。

## 快速接入

1. 打开 **系统 → LLM**，点击 **创建**。
2. 选择服务商。带有固定托管端点和推荐模型的预设会进入单屏配置：填入 API Key，点击
   **测试并添加**。
3. 测试使用与真实 Agent 调用相同的端点校验、代理和流式设置；只有测试成功才会创建配置。
4. 需要更换模型、自定义端点、代理、请求头、重试策略或轮询优先级时，进入 **高级设置**。
5. 新配置不会自动生效。需要作为默认模型时，在卡片上点击 **设为生效**。

自定义 OpenAI 兼容端点、本地 Ollama、Bedrock 网关以及 URL 不完整的预设会有意打开完整表单。

## 卡片显示内容

- **连接状态**：最近一次真实测试结果、延迟和相对检测时间。
- **余额**：服务商公开账户余额或剩余点数。
- **额度窗口**：服务商返回的 5 小时、周、月、模型专属、Token 或点数额度，并显示已用百分比
  进度条与重置倒计时。
- **轮询健康度**：原有故障转移熔断状态继续单独显示，不与实时服务商检测混在一起。
- **不支持额度查询**：作为说明信息显示，不视为连接失败。部分服务商只允许登录控制台查看账单。

卡片内的刷新按钮只重新检测当前服务商的连接与额度。

## 手动与定时检测

- **检测全部连接**：测试所有配置，不修改已有额度结果。
- **刷新全部额度**：读取所有公开余额/用量接口，不发送模型补全请求。
- 页面可见时每 **5 分钟**自动刷新连接与额度；后台标签页不会持续请求，切回页面时可立即触发
  下一轮刷新。
- 后端批量检测最多 4 个并发、单次最多 100 条配置。
- 检测结果保存在 `llm_provider_checks`，重启后仍可读取。编辑配置后会清除旧结果，避免把过期
  余额或健康状态当成当前状态。

## 额度支持范围

各厂商的账单 API 与返回格式不同，因此额度覆盖范围取决于服务商；所有已配置服务商都支持连接
检测。当前额度支持：

| 服务商 | 余额 / 点数 | 用量窗口 |
| --- | --- | --- |
| DeepSeek | 人民币与美元余额 | — |
| Kimi / Moonshot 国内与国际版 | 账户余额 | — |
| OpenRouter | 剩余已购点数 | — |
| StepFun PAYG | 账户余额 | — |
| Command Code | 额外美元余额 | 5 小时、周、套餐点数 |
| ModelScope | 魔粒余额 | — |
| Ollama Cloud | 已购余额 | 月度包含额度 |
| 小米 PAYG | 账户余额 | — |
| 小米 Token Plan | — | 点数额度与周期 |
| AiHubMix | 账户余额 | — |
| OpenCode Go | — | 5 小时、周、月 |
| 智谱 / Z.ai PAYG | 账户余额 | — |
| 智谱 / Z.ai Coding Plan | — | 5 小时、周、MCP |
| MiniMax Coding Plan | — | 5 小时、周、模型专属 |
| Kimi Code | — | 5 小时、周、月 |
| Synthetic | — | 5 小时、周、订阅请求数 |
| OpenCode Zen | 仅控制台链接 | — |
| StepFun 套餐 | 仅控制台链接 | — |
| SiliconFlow | 仅控制台链接 | — |

其他预设仍支持连接检测。如果厂商调整账单接口，卡片会显示错误，并清除上一次额度结果，避免把
过期余额或用量当成当前数据；下一次刷新成功后会自动恢复。

## OpenCode Go

OpenCode Go 预设使用：

```text
Base URL: https://opencode.ai/inference/go/openai/v1
Session header: x-opencode-session
```

请使用具备 OpenCode Go 有效订阅工作区中的 Console 个人 API Key（`oc_sk_…`）。除非 OpenCode
更改 API，否则应保留预设的 Base URL 和 Session Header。额度查询读取
`https://opencode.ai/zen/go/v1/usage`，接口返回时会显示滚动 5 小时、周和月窗口。

## API

控制台使用两个需要认证的接口：

```http
GET /api/llm/checks
```

返回所有配置最近一次持久化的检测结果。

```http
POST /api/llm/checks
Content-Type: application/json

{"ids": [1, 2], "mode": "both"}
```

- 省略或传空 `ids` 表示检测全部配置。
- `mode` 为 `both`、`connection` 或 `quota`。
- `unchecked` 表示尚无检测结果。
- 额度状态为 `unsupported` 表示服务商没有公开账单接口，不代表 API Key 无效。

## 安全说明

- 凭据始终留在服务端，检测响应不包含密钥。
- 连接与额度请求复用 Suncrow 的 URL 校验、SSRF 防护、重定向策略、代理支持和 TLS 校验。
- 检测不发送提示词，也不消耗补全 Token；但额度请求会调用厂商账单 API，可能受厂商限流影响。
- 默认阻止明文 HTTP 端点与私网目标，除非部署环境显式允许该路由。

## 排查

### `endpoint URL host is not allowed`

Base URL 未通过 Suncrow 网络校验。请检查拼写、私网/回环地址、明文 HTTP，或解析到非公网地址的
DNS 覆盖。使用 Clash/Mihomo fake-IP DNS 时，只有在明确需要时才设置
`SUNCROW_LLM_TRUST_FAKE_IP=1`。

### 连接正常但额度失败

模型 API 与账单 API 可能需要不同权限。确认 Key 属于同一组织或工作区，并具备账单/用量读取权限。
对于没有公开接口的服务商，额度显示 `unsupported` 属于正常结果。

### OpenCode Go 连接失败

确认 Key 是 OpenCode Console 个人 Key、工作区拥有有效的 Go 订阅、Base URL 为上方预设地址，
并且高级设置中仍保留 `x-opencode-session`。
