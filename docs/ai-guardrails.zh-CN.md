# Suncrow AI 执行护栏调研与加固基线

本文回答两个问题：Suncrow 目前靠什么阻止 AI 执行危险操作，以及在生产环境中还应开启哪些配置。结论先行：系统已经具备“确定性规则 + 目标审批 + 沙箱/网络隔离 + 进程降权”的分层护栏，但默认策略主要拦截极端破坏操作；未命中规则的调用仍会放行，LLM 法官也默认关闭。因此不能把现有正则规则当成完整安全边界。

## 1. 护栏分层

| 层 | 作用点 | 已实现能力 | 失败方式 |
| --- | --- | --- | --- |
| 工具调用钩子 | `guard` / `intercept` 的 `PreToolUse` | 对工具名和完整输入做 string、regex、argv 匹配；支持 `allow`、`ask`、`deny`；规则带优先级、审批超时和超时动作 | 规则库不可读、`deny/ask` 正则损坏时拒绝调用 |
| 目标审批门 | `intercept` target gate | 对 URL、主机、端口和解析地址做 scope/pin/block 检查；审批时绑定已解析地址，重定向和直连重新校验 | 无 scope 或明确关闭时不做目标审批；所需 egress 仍由 sandbox 拦截 |
| 执行沙箱 | `sandbox` | 默认 `SUNCROW_SANDBOX=required`；每任务 worker 只读 rootfs、`cap-drop ALL`、`no-new-privileges`、资源限制、仅挂载任务目录、私网 + egress proxy | runner 不可用时拒绝启动新任务，不回退到面板本机执行 |
| 进程与文件隔离 | `server` / Norma | agent 子进程降权到非特权 UID；文件工具通过 `os.Root` 限制在运行目录；密钥和配置仅 root 可读 | 关闭降权时会明确告警并降低隔离等级 |

### 1.1 默认拒绝、默认审批

内置规则保留最危险的硬拒绝，包括递归强制删除、系统关键目录删除、`mkfs`、覆盖磁盘设备、fork bomb、关机/重启、删除式 HTTP 端点等。持久化工具变更（自定义工具、MCP server、skill 文件）默认进入人工审批。

新增的 V5 默认规则把四类高风险操作提升为人工审批，优先级 `75`，超时 `600s` 后拒绝：

- 账号与身份变更：`useradd`、`usermod`、`passwd`、`visudo`、`chpasswd` 等。
- 服务与进程生命周期：`systemctl stop/restart/disable`、`kill -9`、`pkill`、`crontab -e` 等。
- 磁盘与文件系统控制：`wipefs`、`mkswap`、`fdisk`、`umount`、`truncate`、`chattr`、`setfacl` 等。
- 云与编排破坏操作：`kubectl delete/drain`、`terraform destroy`、`docker system prune`、`aws/gcloud/az ... delete`、`docker compose down -v` 等。

优先级低于内置破坏性 `deny`（80/90/100），因此同一命令既命中拒绝规则又命中 V5 审批规则时，仍然是拒绝，不会被降级成审批。

### 1.2 planner 与 main agent

planner 和 main agent 使用 `guard.NewTargetOnly`。此前它只检查 `[built-in]` 开头的内置拒绝规则，用户自定义的 `deny/ask` 不生效，可能绕过“禁止爆破”“禁止修改账号”等操作约束。

现在 target-only guard 的行为是：

- 检查所有启用规则的 `deny` 和 `ask`，包括 `[hardening]` 与操作员自定义规则。
- 忽略 `allow` 和 LLM 法官，避免调用方通过高优先级 `allow` 主动放宽策略。
- 同时检查 `ExecuteExtraTool` 包装层和实际分发的 MCP/延迟工具，内层 `deny/ask` 不会被包装层绕过。
- `deny` 在任何目标审批之前直接阻止；`ask` 进入人工审批，超时按规则动作执行。

### 1.3 尚未默认开启的能力

| 能力 | 默认状态 | 影响 |
| --- | --- | --- |
| LLM 法官 | 关闭（`llm_judge_enabled=false`） | 没有命中规则的动作直接放行；法官不是确定性边界 |
| 第三方代码下载/安装审批 | 需手动运行 `hardening/apply-intercept-rules.sh` | 下载仓库、安装包、远程脚本管道执行默认不额外审批 |
| 数据外传管道规则 | 内置但默认禁用 | 误报较高，需按战场环境评估后启用 |
| 目标审批门 | 有 scope 的任务省略时默认开启，无 scope 任务默认关闭 | 显式 `target_gate=false` 可退出目标审批 |
| 任务 scope/allowlist | 由操作员配置 | 没有 operator 批准的 scope 时，sandbox egress 默认拒绝 |

## 2. 残余风险

- **正则是 tripwire，不是边界。** 通过解释器、云 SDK、自定义脚本、编码/拼接参数或 MCP 工具可以绕过文本匹配。真正的兜底是沙箱、egress allowlist、进程降权和人工审批。
- **未命中即放行。** 法官关闭时，规则没覆盖的业务操作不会被模型二次审查。应按目标环境补充 `deny/ask`，不要只依赖默认规则。
- **间接操作不等于网络目标审批。** 目标门审批“访问哪个地址”，不证明“提交的动作经过授权”。例如访问合法 API 后执行删除、转账或改权限，仍需业务级规则审批。
- **MCP、浏览器和远端执行器扩大攻击面。** 远程内容可能携带 prompt injection；现有非信任输出边界、审批和沙箱降低影响，但不能证明模型永不服从恶意内容。
- **审计是 best-effort。** 规则命中的 allow/deny 历史写入失败不会改变本次执行结果；关键审批应同时保留人工审批记录和外部日志。
- **规则可被管理员修改。** seed 只在规则不存在时插入，管理员禁用或删除后重启不会恢复。需要把规则变更纳入变更审计。

## 3. 推荐生产基线

1. 保持 `SUNCROW_SANDBOX=required`。仅在隔离的开发环境显式设置 `off`，并接受启动告警和任务事件中的 `sandbox=off` 标记。
2. 为每个任务配置 operator 批准的 scope/allowlist；不要用扫描器 `output.json` 的 scope 结论替代平台侧授权。
3. 对有 scope 的任务保持 target gate 开启；只有完成风险评审后才显式设置 `target_gate=false`。
4. 运行 `hardening/apply-intercept-rules.sh`，把第三方代码下载、`git clone`、包安装和远程脚本执行纳入审批；其中读取服务端 key/DSN 的规则是硬拒绝。
5. 在延迟和告警量可接受时启用 closed 模式 LLM 法官，保持失败动作 `ask`、审批超时 `deny`。不要把法官当作唯一控制。
6. 按业务补充任务级 `deny/ask`：生产账号、数据库、CI/CD、云控制面、容器编排、支付/权限接口等应默认审批。
7. 定期检查 Intercept 历史和 pending 队列，确认没有长期未处理的高风险审批；保留超时拒绝。
8. 规则变更、scope 扩容和 sandbox 关闭都应走变更审计，避免“临时放宽”长期遗留。

## 4. 代码位置

- 规则匹配和审批：`intercept/intercept.go`
- planner/main agent 钩子：`guard/guard.go`
- 默认规则 seed：`db/db.go`
- 沙箱策略：`sandbox/policy.go`、`sandbox/types.go`
- 进程与文件隔离：`SECURITY.md`、`server/isolation.go`
- 第三方代码审批：`hardening/README.md`、`hardening/intercept-rules.sql`

## 5. 验证

```powershell
D:\LC-CodeStudio\.tools\go\bin\gofmt.exe -w intercept\intercept.go intercept\blocking_test.go guard\guard.go guard\guard_test.go db\db.go db\intercept_seed_test.go
D:\LC-CodeStudio\.tools\go\bin\go.exe test ./intercept ./guard ./db
D:\LC-CodeStudio\.tools\go\bin\go.exe build ./...
```

PostgreSQL 相关 seed 测试需要设置 `SUNCROW_PG_DSN`；未设置时会跳过。
