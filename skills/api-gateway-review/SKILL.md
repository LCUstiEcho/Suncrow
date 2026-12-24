---
name: api-gateway-review
description: >
  Read-only, evidence-first review of API gateway / edge gateway and WAF security posture from
  local exports: per-route authentication and public exposure, wildcard HTTP methods,
  deny-by-default policy, upstream TLS and certificate verification, timeouts, retries on write
  methods, request body inspection, WAF enabled / block mode / managed rule sets / paranoia level
  / bypass and test-mode paths, admin API exposure and authentication, minimum TLS, HSTS, client
  certificate forwarding, rate limits, body / header / connection limits, X-Forwarded-For trust,
  identity header stripping, CORS with credentials, JWT audience / issuer / expiry / algorithm
  checks, API keys in query strings, upstream allowlists, Host header override, sensitive logging,
  debug endpoints and public metrics. Use for authorized reviews of gateways you own. Parses local
  exports only; never sends traffic, calls admin APIs, probes WAF rules or changes configuration.
---

# API 网关与 WAF 安全姿态评审（API gateway / WAF posture review）

对自有或已获书面授权的 API 网关 / 边缘网关（Kong、APISIX、Envoy、NGINX、Traefik、云 API
Gateway、云 WAF 等）做一次**只读、证据优先**的姿态评审：从路由表导出、网关 / Ingress 配置、
WAF 策略、管理面配置、TLS 与上游设置、鉴权插件与日志配置中，核对默认拒绝、逐路由鉴权、
输入过滤、上游信任与可观测性。产出：网关与路由清单、原始证据快照、姿态矩阵、风险优先级、
可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意 API 网关 / 边缘代理与 WAF 上使用；脚本只解析本地
JSON / JSONL 导出，不发送请求、不调用管理 API、不探测 WAF 规则、不做 TLS 握手、不修改配置。

## 与相邻 skill 的分工

- `web-edge-review`：HTTP 请求走私、HPP、缓存投毒 / 欺骗、Host 头与代理信任的通用方法论；
  本 skill 只看**网关 / WAF 的策略配置**（路由鉴权、WAF 模式、限流、上游校验），不重复协议级
  攻防细节。
- `cloud-network-review`：VPC / 安全组 / 负载均衡的互联网暴露；本 skill 只看承载在 LB 后面的
  网关 / WAF 策略，不重复安全组规则。
- `api-security`：内置的授权 API 攻防测试；本 skill 是配置级静态姿态评审，不替代动态测试。
- `graphql-security-review` / `grpc-security-review` / `websocket-realtime-review`：协议特定
  评审；本 skill 只评这些协议经网关转发时的路由、WAF、限流与上游信任。
- `oauth-scope-review`：OAuth 客户端与 scope；本 skill 只核对网关是否**正确校验** token 的
  audience / issuer / expiry / 算法，不评授权服务器签发策略。
- `web-authz-review`：业务越权；本 skill 只看网关层是否强制认证与是否把身份头透传给上游。
- `cicd-pipeline-review`：网关配置的 CI / GitOps 供应链；本 skill 以部署后的路由与 WAF 导出为准。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的网关、域名、API 与环境；记录网关类型 / 版本、
  环境、租户 / 项目、路由数量、导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：优先使用网关路由表只读导出、声明式配置（脱敏）、WAF 策略导出、管理 API
  只读快照、Ingress / Gateway API 清单与云控制台配置。
- **不主动探测**：不通过网关发送任何请求，不调用 admin API，不扫描 WAF 规则或尝试绕过，
  不做 TLS 握手、不测试 CORS / XFF / Host 头注入、不探测上游、不触发限流 / 重试；动态验证
  只在明确授权的隔离环境由具备执行能力的 agent 进行。
- **不执行写操作**：不新增 / 修改路由、插件、WAF 规则、证书、上游或限流策略；修复建议交
  授权方实施。
- **最小化敏感数据**：导出与报告不写 API key、Authorization header、cookie、JWT 原文、
  上游凭据、客户域名清单或请求体；使用稳定别名与脱敏摘要。
- **导出不等于生效**：策略可能被继承、覆盖或由控制面动态注入；网关版本、插件顺序与云 WAF
  托管规则可能未出现在导出中。缺字段按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，
  不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写 WAF 绕过 payload、请求
  走私序列、JWT 伪造或鉴权绕过步骤。

## Workflow

1. **范围与路由清单**
   - 列出网关类型 / 版本 / 部署方式（自建 / 托管）、环境、监听端口与域名、路由总数、
     上游服务与团队负责人；记录导出时间（UTC）与来源。
   - 标注未导出的路由、插件、WAF 托管规则与云侧配置为 `UNVERIFIED`。

2. **路由鉴权与默认策略**
   - 默认策略是否 deny-by-default；未匹配路由是否拒绝而不是转发。
   - 每条路由标注 public / 认证方式 / 授权范围；非 public 路由不得 `auth_required=false`。
   - public 路由只允许安全方法（通常 GET / HEAD），不得暴露 `/admin`、`/internal`、
     `/actuator`、`/debug`、`/management` 等敏感路径。
   - 路由 HTTP 方法显式列出，不使用 `*` / `ANY`；写方法不自动重试。

3. **上游信任与传输**
   - 上游使用 HTTPS 且校验证书与主机名；禁止 `insecureSkipVerify`。
   - 上游目标使用 allowlist，不根据客户端输入拼装任意 URL；禁止客户端 Host 覆盖上游 Host。
   - 每路由设置合理超时（≤ 300s）与 body 检查；上游 CA 与 mTLS 配置受控。
   - 网关监听最低 TLS 1.2、启用 HSTS 与 HTTP→HTTPS 重定向；客户端证书转发只在已验证后
     传递（不得透传未验证头）。

4. **WAF 策略**
   - WAF 启用且为 block 模式（非 detect / monitor / log）；启用托管规则集（如 OWASP CRS）
     并设置合理 paranoia level（≥ 2）。
   - 检查请求体 / 响应体检查、大小限制、bypass / exclusion 路径与生产 test-mode 路径。
   - WAF 规则与引擎版本更新有流程；自定义规则经过评审；告警接入监控。

5. **限额、头部与 CORS**
   - 全局与逐路由 / 逐客户端限流、请求体上限（≤ 10 MiB）、头部上限、连接数上限。
   - 仅信任明确代理 CIDR 的 `X-Forwarded-For`；剥离客户端传入的身份头（`X-User`、
     `X-Authenticated-User`、`X-Forwarded-User` 等）。
   - CORS 不允许通配来源；带 credentials 时绝不使用通配来源。
   - 管理 API 不公开、需认证、绑定 localhost 或管理网络。

6. **Token 校验、日志与部署面**
   - JWT 校验启用且检查 audience、issuer、expiry，并固定允许算法防止 alg confusion / `none`。
   - 不接受 URL query 中的 API key。
   - 访问日志不记录 Authorization / Cookie / 请求体；访问日志与审计日志启用并受保护。
   - debug / pprof / config dump 关闭；metrics / admin 端点不对公网开放。

7. **输出与交接**
   - 生成路由 × 控制矩阵、按严重度排序的候选与根因修复；交 `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、路由名 / 插件名或配置行。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把网关默认值
  当成已配置的安全控制。
- 缺失关键字段时脚本输出 `GW-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、路由数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/api-gateway-review/scripts/check_api_gateway_posture.py --input ./exports/gateway-posture.json
python skills/api-gateway-review/scripts/check_api_gateway_posture.py --input ./exports --json --fail-on high
python skills/api-gateway-review/scripts/check_api_gateway_posture.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 45 条规则覆盖路由鉴权 / public 敏感路由 / 通配方法、默认拒绝、上游 TLS 与证书校验 /
  超时 / 写重试 / body 检查、WAF 启用 / block 模式 / 托管规则 / paranoia / bypass / 生产
  test-mode / body 检查、管理 API 公开 / 无认证 / 非本地绑定、TLS 最低版本 / HSTS / 重定向 /
  客户端证书转发、限流 / 请求体 / 头部 / 连接上限、XFF 信任 / 身份头剥离 / CORS 通配与
  credentials、JWT audience / issuer / expiry / 算法、API key 进 query、上游全局校验 /
  SSRF allowlist / Host 覆盖、敏感日志 / 访问日志、调试端点与公开 metrics、完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `GW-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合网关实际路由、插件顺序、WAF 策略与业务上下文人工确认；单元
  测试 `tests/test_check_api_gateway_posture.py` 在仓库夹具上离线实跑通过，**未在真实网关 /
  WAF 上实跑**。

## References

- [`references/api-gateway-review-checklist.md`](references/api-gateway-review-checklist.md) —
  `GW-1..GW-50`：路由与默认策略、上游信任、WAF、限额 / 头部 / CORS、管理面 / token / 日志、
  输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- OWASP API Security Top 10: <https://owasp.org/API-Security/editions/2023/en/0x11-t10/>
- OWASP Web Security Testing Guide: <https://owasp.org/www-project-web-security-testing-guide/latest/>
- OWASP ModSecurity Core Rule Set: <https://owasp.org/www-project-modsecurity-core-rule-set/>
- OWASP Application Security Verification Standard: <https://owasp.org/www-project-application-security-verification-standard/>

## 维护信息

- 可执行层：`scripts/check_api_gateway_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_api_gateway_posture.py` 在仓库夹具上离线实跑通过，**未在真实 API 网关 /
  WAF 上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`web-edge-review` 侧重 HTTP 协议 / 缓存攻防，网关路由鉴权、
  WAF 模式与上游信任无专门姿态评审落点）；概念对照 OWASP API Top 10、WSTG、ASVS 与 CRS
  官方文档。未复制任何上游正文、payload 或脚本。
