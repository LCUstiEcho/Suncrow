# Serverless：验证、证据与修复（verification and remediation）

配合 `SKILL.md` 与 [`serverless-review-checklist.md`](serverless-review-checklist.md) 使用。

## 1. 离线脚本的定位

`scripts/check_serverless_config.py` 只读本地模板（CloudFormation / SAM 的 YAML 或 JSON、Serverless Framework 的 `serverless.yml`），
不调用云 API、不执行模板代码、不展开 CloudFormation 内建函数（`!Ref` / `!Sub` 等会被当成「未知值」，不会被当成字面量误报）。
它输出的是**启发式候选**，不是扫描结论：

- 看得到模板里的声明，看不到部署后的真实配置、网关 / WAF / 资源策略在运行时是否拦截。
- 认不出业务语义（比如「这个公开路由本来就该公开」）。
- 规则偏保守：宁可多提示一条让人确认，也不对未验证的默认行为下结论。

因此：**先跑脚本 → 逐条人工确认（对照检查表 + 只读查询）→ 再写结论**。脚本没有报的，不代表没有问题；脚本报了的，也不等于已确认。

## 2. 脚本规则表

| 规则 | 默认严重度 | 触发条件（脚本能看到的） | 人工确认什么 |
|:---|:---|:---|:---|
| `SLS-IAM-ADMIN` | high | IAM Allow 语句同时 `Action: *` 与 `Resource: *` | 是否就是线上执行角色；能否收敛到具体动作与资源 |
| `SLS-IAM-ACTION-WILDCARD` | medium | Allow 语句的动作含通配（如 `s3:*`），但不是 `*` + `*` | 函数实际需要哪些动作；资源是否也过宽 |
| `SLS-IAM-RESOURCE-WILDCARD` | low | Allow 语句 `Resource: *` 而动作具体 | 是否可限定到 ARN / 前缀 / 条件 |
| `SLS-IAM-MANAGED-ADMIN` | high | 托管策略为 `AdministratorAccess` 等管理员类 | 是否真的需要；改成最小自定义策略 |
| `SLS-IAM-MANAGED-POWERUSER` | medium | 托管策略为 `PowerUserAccess` | 是否真的需要；能否按服务收窄 |
| `SLS-ENV-SECRET-LITERAL` | medium | 环境变量名像密钥（secret / token / password / api_key 等）且值是字面量 | 是否真实凭据（不是占位符）；改为密钥管理动态引用 / KMS；必要时轮换 |
| `SLS-FUNCTION-URL-NONE` | high | `AWS::Lambda::Url` 的 `AuthType: NONE` | 是否面向公众；handler 内是否有鉴权；改 `AWS_IAM` 或前置授权 |
| `SLS-PUBLIC-PERMISSION` | high | `AWS::Lambda::Permission` 的 `Principal: *` 且没有 `SourceArn` / `SourceAccount` / `FunctionUrlAuthType: AWS_IAM` | 是否被别的入口限制；补来源条件 |
| `SLS-ROUTE-NOAUTH` | medium / low | API Gateway V2 路由 `AuthorizationType: NONE`（medium）；REST Method `NONE` 且未开 API key（low） | 路由是否应公开；授权器 / API key / WAF 是否覆盖 |
| `SLS-LAYER-UNPINNED` | low | 层 ARN 形如 `…:layer:name`，没有 `:<version>` 后缀 | 固定层版本，避免新发布悄悄改变函数行为 |
| `SLS-RUNTIME-REVIEW` | info | runtime 在旧版列表中（如 `python3.8`、`nodejs16.x`、`go1.x`） | 对照厂商当前 runtime 支持策略核对支持期（本仓不内置 EOL 日期） |
| `SLS-LOG-RETENTION` | info | `AWS::Logs::LogGroup` 未设置 `RetentionInDays` | 是否真的有保留策略；设置保留期 |
| `SLS-HTTP-NOAUTH` | low | Serverless Framework 的 `http` / `httpApi` 事件未声明 `authorizer` | 鉴权是否在 handler、网关资源策略或 WAF 层 |
| `SLS-FUNCTION-URL` | info | Serverless Framework 函数声明了 `url` | 核对 Function URL 的 `AuthType` / authorizer 实际值 |

脚本退出码：`0` 正常；`1` 存在达到 `--fail-on` 阈值的发现（默认 `none` 不失败）；`2` 用法错误、文件解析失败或无法识别模板结构。
`--json` 输出包含 `files`、`summary`（文件数、函数数、IAM 语句数、按严重度计数）、`findings`（rule / severity / source / target / message）与 `errors`。

## 3. 只读核对命令（示例）

> 以下为只读查询命令的**示例写法**，本仓没有云账号，**未在真实环境实跑**；执行前请按所用 CLI 版本用 `--help` 或官方文档核对子命令与参数，并在授权账号 / 范围内使用。
> 不要把环境变量的值打印到终端或写进报告：只取键名（`keys(@)`）或字段名。

AWS CLI：

```bash
aws lambda get-function-configuration --function-name orders-api \
  --query '{Runtime:Runtime,Role:Role,Timeout:Timeout,MemorySize:MemorySize,VpcConfig:VpcConfig}'
aws lambda get-function-configuration --function-name orders-api \
  --query 'Environment.Variables | keys(@)'
aws lambda get-policy --function-name orders-api
aws lambda get-function-url-config --function-name orders-api
aws lambda get-function-concurrency --function-name orders-api
aws lambda list-aliases --function-name orders-api
aws iam list-attached-role-policies --role-name orders-api-role
aws iam list-role-policies --role-name orders-api-role
aws iam get-role --role-name orders-api-role --query 'Role.AssumeRolePolicyDocument'
aws logs describe-log-groups --log-group-name-prefix /aws/lambda/orders-api \
  --query 'logGroups[].{name:logGroupName,retention:retentionInDays}'
aws apigatewayv2 get-routes --api-id <api-id>
aws sqs get-queue-attributes --queue-url <queue-url> --attribute-names Policy RedrivePolicy
aws sns get-topic-attributes --topic-arn <topic-arn>
aws s3api get-bucket-notification-configuration --bucket <bucket>
```

Azure CLI / gcloud（思路相同，只读）：

```bash
az functionapp config appsettings list -g <resource-group> -n <app-name> --query "[].name"
az functionapp identity show -g <resource-group> -n <app-name>
gcloud functions describe <function-name> --region=<region> --format="yaml(serviceConfig,labels)"
gcloud functions get-iam-policy <function-name> --region=<region>
```

## 4. 证据记录与分级

| 字段 | 示例 |
|:---|:---|
| 检查项 / 规则 | `SLS-TR1` / `SLS-FUNCTION-URL-NONE` |
| 函数 / 资源 | `OrdersFn`（`Resources.OrdersFn`，脱敏后的函数名） |
| 时间（UTC） | `2026-12-23T10:00:00Z` |
| 输入 | 模板路径 + commit，或只读命令与账号别名 |
| 基线 / 实测 | 命令输出摘要（字段名与取值，不含密钥） |
| 重复次数 | 只读查询可重复；脚本结果记录运行次数与版本 |
| 结论 | `已确认（证据: …）` / `假设（待验证）` / `UNVERIFIED` |

- `已确认（证据: …）`：模板或只读输出明确显示（如 `AuthType: NONE` 且 `get-function-url-config` 返回同样的值），并且能说清影响。
- `假设（待验证）`：只有模板声明或静态推断，未核对部署后的实际配置。
- `UNVERIFIED`：尝试核对但被权限 / 环境限制，无法区分。
- `UNABLE TO CITE`：想写某条结论但没有来源；不要编造。

## 5. 常见误报核对

1. **模板不等于线上**：模板可能未部署、由参数覆盖，或部署后被手工改动；以只读查询为准，并把漂移单独记为一条。
2. **通配不等于可滥用**：`Resource: *` 配了条件键 / 权限边界 / SCP，实际可达范围可能受限；写清条件再定级。
3. **公开不等于漏洞**：面向公众的入口若 handler 内做了鉴权（令牌、签名、来源校验），不是发现；要说明鉴权在哪一层。
4. **环境变量字面量可能是占位符**：`CHANGE_ME`、`<your-key>`、`${...}`、`{{resolve:...}}` 不是明文凭据；脚本已跳过部分占位模式，仍需人工确认。
5. **runtime 旧 ≠ 已 EOL**：脚本只提示「旧版列表」，是否过支持期必须对照厂商当前文档。
6. **`Principal: *` 可能有来源限制**：有 `SourceArn` / `SourceAccount` / `FunctionUrlAuthType: AWS_IAM` 时脚本不报；人工仍要确认来源条件是否足够窄。
7. **层未钉版本**可能是团队有意跟随最新版；这仍是供应链风险，应记录并确认。
8. **函数共用角色**不一定错；只有导致权限并集明显超出用途时才作为发现。

## 6. 定级口径（建议）

| 已证明的影响 | 典型前置 | 建议区间 | 说明 |
|:---|:---|:---|:---|
| 未鉴权即可调用函数并产生业务 / 数据副作用 | 无 | 高 | 需证明入口确实匿名可达且有副作用 |
| 执行角色可管理整个账号 / 可改 IAM | 需要能改函数或事件输入 | 高 | 结合「谁能触发 / 谁能改配置」的前置条件 |
| 明文凭据进入仓库 / 模板 | 需要能读仓库 | 中 / 高 | 真实且可用的凭据按高；占位符不算 |
| 过度宽松的角色权限但无可达利用路径 | 需先拿到代码执行或注入 | 中 | 写清前置，不单独升级为高 |
| 层未固定版本 / runtime 临近 EOL | 取决于供应链或攻击前置 | 低 / 中 | 按可控性与实际暴露面定 |
| 日志保留无限期 / 未脱敏 | 需要能读日志 | 低 / 中 | 个人信息与合规影响另记 |
| 仅信息类提示（旧 runtime、未设保留期） | — | 信息 / 低 | 不作为阻塞项，除非组织基线要求 |

定级只依据**已证明**的影响与前置条件；静态推断单独写为假设，不作为高等级发现的唯一依据。

## 7. 根因修复清单

### 7.1 身份与权限

- 一函数一角色（或按最小权限集合分组）；用具体动作 + 具体资源 ARN 替代 `*` 与服务级通配。
- 移除管理员类托管策略；需要时用权限边界 / SCP 作为第二层约束，而不是放宽角色。
- 信任策略加条件：源账号、外部 ID、OIDC 的 `sub` / `aud` 条件；不出现无条件的 `*`。
- 普通业务函数不授予 `iam:*`、`iam:PassRole`、`sts:AssumeRole` 宽泛权限。

### 7.2 入口与触发器

- Function URL 用 `AWS_IAM`；必须公开时在 handler 内做鉴权（签名、令牌、来源校验）并加限流。
- `AWS::Lambda::Permission` 加 `SourceArn` / `SourceAccount`（或 `FunctionUrlAuthType: AWS_IAM`）；不用无条件的 `Principal: *`。
- 每条 API 路由指定授权器或 API key；确需公开的路由在清单里登记理由。
- 桶 / 队列 / 主题 / 事件总线策略只允许已知主体；用条件键限制来源账号 / 源 ARN。

### 7.3 配置与密钥

- 密钥用密钥管理服务 / 参数存储动态引用 + KMS；轮换已暴露的凭据（轮换优先于只改模板）。
- 环境变量只注入需要的键；不在日志、错误上报与追踪里记录敏感值。
- 层 ARN 固定 `:<version>`；依赖锁 lockfile；runtime 按支持期排期升级。
- 镜像固定 digest；启用代码签名（如厂商支持）；打包物最小化。

### 7.4 事件与代码

- 事件载荷按不可信输入校验（schema、长度、类型、枚举）；身份 / 租户字段只取自信任上下文。
- 解压前先检查压缩后大小与条目数；解压时限制解压后大小与深度。
- 参数化查询、命令白名单、路径规范化与固定根目录；URL 抓取按 `web-ssrf-review` 的 egress 控制做。
- 临时文件用每次调用唯一的名称（如随机后缀），用完即删；不把 `/tmp` 当共享可信存储。

### 7.5 并发、重试与幂等

- 对外部可触发的函数设置预留 / 最大并发、超时与内存上限。
- 异步调用配置 DLQ 或失败目标；重试次数与保留时间明确。
- 副作用用幂等键 + 唯一约束 / 条件更新（如 `UPDATE … WHERE status = 'pending'` 并检查影响行数）；不依赖「先查后写」。
- 避免函数写回自己订阅的队列 / 桶造成循环；需要时用独立队列或过滤规则。

### 7.6 网络与可观测

- 需要访问内网时放入 VPC，出站按需放行（安全组 / NAT / 私有端点）；默认不给出站全通。
- 日志组设置保留期；日志只记字段名与 id 摘要；关键函数配错误、超时与成本告警。
- 发布走版本 + 别名，保留回滚步骤；限制发布权限并开启控制面审计。

## 8. 复核与回归

- 改完后：重跑 `check_serverless_config.py`，确认原先命中的规则不再出现（或已有书面豁免）。
- 用只读查询核对部署后的实际值（`AuthType`、角色策略、日志保留期等），并把命令与输出摘要记入证据。
- 动态行为（匿名调用是否真的可达、幂等是否生效）只在**自有隔离测试账号**的测试函数上验证，先获批准；不拿生产函数做验证。
- 在报告里写明复核日期、脚本版本（git commit）与仍存在的残余风险。
