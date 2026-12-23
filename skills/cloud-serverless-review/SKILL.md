---
name: cloud-serverless-review
description: >
  Security review of serverless and FaaS workloads (AWS Lambda, Azure Functions, Google Cloud
  Functions / Cloud Run functions, Alibaba Cloud Function Compute, Cloudflare Workers and comparable):
  event-source trust boundaries, execution-role least privilege, environment variables and secrets,
  layers and dependency supply chain, trigger authentication (HTTP APIs, function URLs, queues,
  buckets, schedules), concurrency / retry / idempotency, network egress and logging. Works from
  exported IaC (SAM / CloudFormation / serverless.yml) or scoped read-only cloud access, with an
  offline template checker script. Use when asked to review a serverless function, its triggers or
  its execution role. Not for Kubernetes or container workloads (use cloud-container-review), not
  for review of non-serverless infrastructure (use cloud-iac-review), not for application source
  review (use codeaudit).
---

# 云 Serverless / FaaS 安全评审

对组织自有的 serverless / FaaS 工作负载做一次「入口事件 × 执行身份 × 依赖 × 出站 × 可观测」的授权评审。
覆盖 AWS Lambda、Azure Functions、Google Cloud Functions / Cloud Run functions、Alibaba Cloud Function Compute、
Cloudflare Workers 等函数计算形态；不绑定云厂商，也不依赖 Suncrow。
产出：函数与事件源清单、事件源信任矩阵、函数-权限矩阵、带证据的发现清单（已确认 / 待验证）、修复建议与复核方式。
本 skill 只做配置、模板与代码层面的评审；**不触发函数，不修改触发器、角色与并发配置**。

## 与相邻 skill 的分工

- `cloud-iac-review`：基础设施变更（Terraform / CloudFormation / Bicep / Pulumi / Helm / Kustomize / Ansible）的合并前评审。本 skill 聚焦 serverless 语义：事件源信任边界、触发器鉴权、执行角色、层与发布、并发与重试；模板中与 serverless 无关的资源（网络、存储桶策略等）交回 `cloud-iac-review` / `cloud-storage-review`。
- `cloud-iam-review`：云账号级 IAM 权限路径与最小权限评审。本 skill 只评审「函数执行角色」这一条身份链（谁触发、以什么身份执行、能访问什么），账号内的全局权限组合分析交给 `cloud-iam-review`。
- `cloud-container-review`：托管 K8s / 容器工作负载。函数以容器镜像交付不改变评审边界：函数语义仍按本 skill，镜像与 Pod 层交 `cloud-container-review`。
- `cloud-storage-review`：对象存储 / 文件共享本身的暴露与加固；本 skill 只看「函数对存储的读写权限与事件触发」。
- `codeaudit`：白盒源码审计。需要从源码证明「事件字段进入 sink」时用其方法；本 skill 负责事件结构与配置层证据。
- `web-authz-review` / `web-injection-review` / `web-ssrf-review`：函数暴露的 HTTP 入口若构成 Web 应用，测试方法交这些 skill；本 skill 只看入口的鉴权声明与事件结构信任边界。
- Suncrow 环境：发现的普通 finding 交回 `vuln-triage` 研判、`pentest-report` 出报告；本 skill 不写 finding 状态、不调用写接口。

## 授权与安全边界

- **需要**：云账号 / 订阅 / 项目与函数清单、目标环境（dev / staging / prod）、评审范围、只读凭据或导出的模板 / 配置、时间窗与联系人。
- **只读优先**：优先使用仓库里的 IaC 模板、导出的函数配置、策略 JSON 与日志配置；有只读凭据时只用各云厂商的只读查询命令（见 [`references/verification-and-remediation.md`](references/verification-and-remediation.md)）。
- **不触发函数**：不向生产或共享环境的函数发送事件（就算自称「无害」，对真实事件源也是副作用）；不修改触发器、环境变量、预留并发、层或版本。
- **动态验证只在自有隔离测试账号**：用自己部署的测试函数与专用测试事件源，先获批准、约定速率与停止条件；不在他人的函数或真实队列 / 主题上做重放、压测或注入。
- **数据保护**：报告不粘贴环境变量的值、密钥、完整账号 id / ARN（可脱敏为 `arn:aws:lambda:…:function:orders-api`）或事件载荷中的个人数据；只引用变量名、字段名与是否引用了密钥管理服务。

## Workflow

1. **盘点函数与事件源**（产出函数清单 + 事件源清单）
   - 列出每个函数：名称 / 逻辑 id、runtime、handler、区域、环境、版本 / 别名、打包方式（zip / 镜像）。
   - 列出每个事件源：HTTP API / REST API / Function URL、对象存储事件、消息队列 / 主题、定时触发器、数据库事件、事件总线、其他函数调用。
   - 标明每个事件的**输入是否可由外部控制**：公网 HTTP 入口，以及匿名或跨账号可写的存储桶 / 队列 / 事件总线，其事件载荷必须按不可信输入处理。

2. **事件结构信任边界**
   - 事件字段（headers、query、body、对象 key、消息属性、context / 身份声明）进入 handler 后是否被当作可信数据：直接拼 SQL / 命令 / 路径 / URL / 模板，或直接赋给权限字段。
   - 事件源是否允许匿名或跨账号投递；是否存在「谁都能往队列里写，函数无条件相信消息」。
   - 载荷大小、压缩、嵌套深度、数组长度是否有上限；解析是否可能放大资源消耗。

3. **执行身份与最小权限**
   - 每个函数绑定的执行角色 / 服务账号 / 托管身份：允许的动作与资源范围、是否含 `*` 或服务级通配（`s3:*`）、是否绑定了管理员类托管策略。
   - 信任策略是否过宽（任意主体可代入该角色）；是否存在跨账号 `iam:PassRole` 路径。
   - 一个角色是否被多个函数共用（权限并集放大）；权限是否与触发器用途匹配（只读函数不应有写权限）。

4. **配置、密钥与依赖**
   - 环境变量的密钥来源：明文写进模板 / 仓库，还是密钥管理服务 / 参数存储的动态引用（如 `{{resolve:secretsmanager:…}}`）与 KMS 加密。
   - 层 / 依赖：层 ARN 是否固定版本、依赖是否锁定（lockfile）、runtime 是否已过厂商支持期。
   - 代码包与镜像：是否固定版本 / digest、是否签名或校验；`/tmp` 与临时文件是否残留敏感数据、是否会被并发调用复用到可预测路径。

5. **触发器鉴权与入口暴露**
   - Function URL 的鉴权类型（`NONE` 即允许匿名调用）、CORS；API Gateway / HTTP API 路由的授权器、API key、资源策略、WAF。
   - 无鉴权入口是否真的面向公众；handler 内是否自行校验令牌 / 签名 / 来源。
   - 对象存储 / 队列 / 主题 / 事件总线的资源策略是否允许匿名或跨账号写入、投递。

6. **并发、重试与滥用**
   - 预留并发 / 最大并发、超时、内存与配额；是否存在由外部输入触发的无界并发或长耗时路径（成本与可用性风险）。
   - 重试语义：异步调用与事件源映射的重试、死信队列（DLQ）、幂等键；「至少一次」投递下重复副作用是否安全。
   - 事件循环递归（函数写回自己订阅的队列 / 桶）、重放、配额耗尽。

7. **网络与出站**
   - 是否在 VPC / 子网 / 安全组中、是否有 NAT 出口、出站是否受限；是否可能访问内网管理面或云元数据地址（`169.254.169.254` 等）。
   - 外部依赖是否走白名单 / 私有端点；URL 抓取类输入交 `web-ssrf-review` 深化。

8. **日志、审计与可观测**
   - 日志组是否设置保留期、是否记录事件载荷中的敏感字段、是否启用 tracing / 指标 / 告警。
   - 版本与别名：发布权限是否受限、是否可回滚、是否启用代码签名。

9. **可执行检查（离线）**：对 SAM / CloudFormation / Serverless Framework 模板先跑仓库自带脚本，把输出当作**候选**交人工确认（见下一节）。

10. **输出与复核**：每条发现写 `file:line`（或只读命令输出）、资源 / 函数、问题、影响、前置条件、修复示例、严重度、是否阻塞发布；修复后重新导出配置或重跑脚本核对，未确认写 `UNVERIFIED`。

## 可执行检查（离线脚本）

本 skill 附带只读、离线的模板检查脚本 [`scripts/check_serverless_config.py`](scripts/check_serverless_config.py)：只解析本地文件，不调用云 API、不执行模板、不展开 CloudFormation 内建函数，没有网络与写操作。

```bash
# 单个模板（CloudFormation / SAM YAML / JSON，或 Serverless Framework serverless.yml）
python skills/cloud-serverless-review/scripts/check_serverless_config.py --template path/to/template.yaml

# 扫描一个目录里已知的模板文件名（template.y[a]ml、*.template.y[a]ml、serverless.y[a]ml 等）
python skills/cloud-serverless-review/scripts/check_serverless_config.py --template ./infra

# 机器可读输出；在 CI 里只对 high 及以上失败
python skills/cloud-serverless-review/scripts/check_serverless_config.py --template template.yaml --json --fail-on high

# 打印全部规则 id、默认严重度与说明
python skills/cloud-serverless-review/scripts/check_serverless_config.py --list-rules
```

- 退出码：`0` 正常；`1` 存在达到 `--fail-on` 阈值的发现（默认 `none`，即不因此失败）；`2` 用法错误、文件解析失败或无法识别模板结构。
- `--list-rules` 打印 `RULES` 注册表（规则 id、默认严重度、说明）；`SLS-ROUTE-NOAUTH` 在 HTTP API 路由为 `medium`、在未开 API key 的 REST Method 为 `low`。
- 脚本输出**只是启发式候选**（规则见 [`references/verification-and-remediation.md`](references/verification-and-remediation.md) §2）：例如「Principal `*`」「AuthType `NONE`」「Action `*` + Resource `*`」「环境变量名像密钥且是字面量」。必须结合部署后的实际配置与业务语义确认，不能直接当结论。
- 脚本覆盖不到的项（事件结构信任边界、日志脱敏、并发与重试语义、订阅循环等）按 [`references/serverless-review-checklist.md`](references/serverless-review-checklist.md) 人工评审。

## Evidence and Uncertainty

- 证据引用：模板 `file:line` 与资源逻辑 id（如 `Resources.OrdersFn.Properties.Policies[0]`）、导出的函数配置字段、只读 CLI 输出、策略 JSON 片段（脱敏）。
- 区分 `已确认（证据: …）`（模板 / 配置 / 只读输出明确显示）与 `假设（待验证）`（如「部署时该变量可能被参数覆盖」）；无法确认写 `UNVERIFIED`，没有来源写 `UNABLE TO CITE`。
- 不把「模板里写了 `AuthType: NONE`」直接等同于「线上已公开可调用」：先说明部署状态与是否有网关 / WAF / 资源策略拦截；线上确认需要只读查询。
- 不编造资源 id、ARN、runtime 支持日期或云厂商默认行为；不确定的默认值写 `假设（待验证）` 并给出查证方式（官方文档条目或只读查询）。

## Verification

- [ ] 函数清单、事件源清单与「输入是否外部可控」已列出。
- [ ] 事件结构信任边界（载荷进入 handler 后的去向）有结论或 `不适用`。
- [ ] 每个执行角色的允许动作 × 资源范围、通配与管理员类策略已检查；共用角色已说明。
- [ ] 密钥来源、层 / 依赖固定、runtime 支持期已检查（不确定的写 `UNVERIFIED`）。
- [ ] 触发器鉴权（Function URL / 路由 / 资源策略 / 事件源）有结论；公开入口已说明理由。
- [ ] 并发、超时、重试、DLQ、幂等与循环风险已检查。
- [ ] 出站与网络、日志保留与脱敏已检查。
- [ ] 若运行了检查脚本：记录了命令、输入文件与输出摘要，候选发现已逐条人工确认或标注 `UNVERIFIED`。
- [ ] 报告不含环境变量值、密钥、完整账号 id 或个人数据；未触发生产函数。

## References

- [`references/serverless-review-checklist.md`](references/serverless-review-checklist.md) — 事件源、执行身份、配置与密钥、触发器鉴权、并发与重试、网络、日志的逐项检查表与发现模板。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 离线脚本的规则说明、只读 CLI 核对命令、证据分级、误报核对、定级与根因修复清单。
- [`scripts/check_serverless_config.py`](scripts/check_serverless_config.py) — 离线模板检查脚本（CloudFormation / SAM / Serverless Framework）。

外部文档（概念映射，以官方最新版本为准）：

- OWASP Serverless Top 10 — <https://owasp.org/www-project-serverless-top-10/>
- OWASP Cloud Native Application Security Top 10 — <https://owasp.org/www-project-cloud-native-application-security-top-10/>
- OWASP Web Security Testing Guide — <https://owasp.org/www-project-web-security-testing-guide/>
- Security in AWS Lambda — <https://docs.aws.amazon.com/lambda/latest/dg/lambda-security.html>
- Securing Azure Functions — <https://learn.microsoft.com/en-us/azure/azure-functions/security-concepts>
- Cloud Run functions security overview — <https://docs.cloud.google.com/functions/docs/securing/overview>

## 维护信息

- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与检查表为自研，**未在真实云账号上实跑**；`scripts/check_serverless_config.py` 有单元测试（`tests/test_serverless_config_checker.py`），在仓库夹具模板上离线实跑通过。无上游文本或脚本复制；外部文档只作概念映射并链接官方页面。
- 上游来源：选题方向参考 B（`performing-serverless-function-security-review` 等，reference only, no text copied）。
