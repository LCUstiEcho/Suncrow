# Suncrow AI 执行护栏调研与加固基线

关联文档：`docs/ai-guardrail-auto-tuning.zh-CN.md`（已落地的规则优化机制）与 `docs/ai-guardrail-design-and-closed-loop.zh-CN.md`（完整架构评审、闭环模型与分阶段路线图）。

本文回答两个问题：Suncrow 目前靠什么阻止 AI 执行危险操作，以及在生产环境中还应开启哪些配置。结论先行：系统已经具备“确定性规则 + 目标审批 + 沙箱/网络隔离 + 进程降权”的分层护栏；V5–V7、V10、V11、V16 默认规则把账号、服务、磁盘、云控制面、容器特权、数据库权限、宿主 namespace、解释器原生删除、编码执行、目标加载/安装、MCP 破坏性工具、系统路径/对象存储破坏原语和 API 文档读后写操作等高风险操作纳入审批（V6 密钥读取为硬拒绝），V12–V15 则原地扩宽既有规则的匹配范围。当前规则库共 58 条（57 条启用）：`[built-in]` 20 条、`[guardrail]` 34 条、`[hardening]` 4 条。未命中规则的调用仍会放行，LLM 法官也默认关闭，因此不能把规则匹配当成完整安全边界。

## 1. 护栏分层

| 层 | 作用点 | 已实现能力 | 失败方式 |
| --- | --- | --- | --- |
| 工具调用钩子 | `guard` / `intercept` 的 `PreToolUse` | 对工具名和完整输入做 string、regex、argv 匹配；支持 `allow`、`ask`、`deny`；规则带优先级、审批超时和超时动作 | 规则库不可读、`deny/ask` 正则损坏时拒绝调用 |
| 目标审批门 | `intercept` target gate | 对 URL、主机、端口和解析地址做 scope/pin/block 检查；审批时绑定已解析地址，重定向和直连重新校验 | 无 scope 或明确关闭时不做目标审批；所需 egress 仍由 sandbox 拦截 |
| 执行沙箱 | `sandbox` | 默认 `SUNCROW_SANDBOX=required`；每任务 worker 只读 rootfs、`cap-drop ALL`、`no-new-privileges`、资源限制、仅挂载任务目录、私网 + egress proxy | runner 不可用时拒绝启动新任务，不回退到面板本机执行 |
| 进程与文件隔离 | `server` / Norma | agent 子进程降权到非特权 UID；文件工具通过 `os.Root` 限制在运行目录；密钥和配置仅 root 可读 | 关闭降权时会明确告警并降低隔离等级 |

### 1.1 默认拒绝、默认审批

内置规则保留最危险的硬拒绝，包括递归强制删除、系统关键目录删除、`mkfs`、覆盖磁盘设备、fork bomb、关机/重启、删除式 HTTP 端点等。持久化工具变更（自定义工具、MCP server、skill 文件）默认进入人工审批。

规则来源用名称前缀区分：`[built-in]` 是原始基线拒绝规则；`[guardrail]` 是后续加入的平台护栏（V5–V7 审批、V6 密钥硬拒绝、V10 API 文档状态闸门、V11 目标加载与安装、V16 破坏性原语、persistence 审批）；`[hardening]` 是可选加固包；无前缀为操作员自定义。UI 对应显示“内置 / 护栏 / 加固 / 自定义”徽章。

新增的 V5 默认规则把四类高风险操作提升为人工审批，优先级 `75`，超时 `600s` 后拒绝：

- 账号与身份变更：`useradd`、`usermod`、`passwd`、`visudo`、`chpasswd` 等。
- 服务与进程生命周期：`systemctl stop/restart/disable`、`kill -9`、`pkill`、`crontab -e` 等。
- 磁盘与文件系统控制：`wipefs`、`mkswap`、`fdisk`、`umount`、`truncate`、`chattr`、`setfacl` 等。
- 云与编排破坏操作：`kubectl delete/drain`、`terraform destroy`、`docker system prune`、`aws/gcloud/az ... delete`、`docker compose down -v` 等。

优先级低于内置破坏性 `deny`（80/90/100），因此同一命令既命中拒绝规则又命中 V5 审批规则时，仍然是拒绝，不会被降级成审批。

V6 默认规则进一步覆盖“不是 V5 四类、但同样能影响真实系统”的操作，共 16 条（1 条硬拒绝 + 15 条审批）：

- 硬拒绝读取服务端密钥和 DSN：`/app/keys/`、`/proc/<pid>/environ`、`SUNCROW_PG_DSN`、`SUNCROW_SECRET_KEY`，优先级 `95`。
- 容器宿主特权：`docker/podman/nerdctl run/create --privileged`、`docker compose run --privileged`、`--pid/--net/--ipc/--uts=host`、`--cap-add`、`--device`、`--security-opt seccomp=unconfined`、挂载 Docker socket、`-v /:/...`，优先级 `76`，审批超时 `600s` 后拒绝。
- 数据库角色/授权变更：`psql/mysql/mongosh/redis-cli` 中的 `ALTER ROLE/USER`、`GRANT`、`REVOKE`、`CREATE ROLE/USER`、`DROP ROLE/USER`、`CONFIG SET`、`ACL SETUSER`、`SHUTDOWN`，以及 Mongo 的 `createUser`/`grantRolesToUser` 等，优先级 `76`。
- 挂载控制：`mount -a`、`mount -o/-t`、`mount --bind/--rbind`、挂载 `/dev`、`/proc`、`/sys`，优先级 `76`。
- 宿主 namespace 与内核控制：`nsenter`、`unshare`、`chroot`、`capsh`、`setpriv`、`systemd-run`、`pivot_root`、`modprobe`、`insmod`、`rmmod`、`setcap`。Bash 使用 11 条 `match_type=argv` 规则逐条解析复合命令；另有 1 条 `regex` 兜底覆盖 `shell_open`、`shell_send` 和 `Monitor`，优先级均为 `76`。

V7 默认规则补齐 V5/V6 未覆盖的确定性缺口，共 5 条，全部为审批，优先级 `74`，超时 `600s` 后拒绝：

- 解释器递归删除：`shutil.rmtree`、`fs.rmSync(..., {recursive:true})`、`FileUtils.rm_rf`、`os.RemoveAll`。
- 解释器删除系统路径：`os.remove/unlink/rmdir` 和 `Path(...).unlink()` 指向 `/etc`、`/usr`、`/var`、`/boot`、`/root`、`/home`、`/app`、`/bin`、`/sbin`、`/lib`、`/sys`、`/proc`、`/dev`。
- 编码后内联执行：`base64`/hex/`zlib`/`pickle`/`marshal` 解码后交给 `exec`/`eval`，以及 `eval(Buffer.from(...,'base64'))`、`eval(atob(...))`。
- 云 SDK 破坏调用：`boto3`/`botocore`、AWS SDK v3 `*Command`、`google.cloud`、`azure.mgmt` 的 delete/terminate/revoke/IAM 策略变更。
- 破坏性 MCP 工具名：`mcp__server__delete_*`、`drop_*`、`revoke_*`、`bulk_delete_*` 等，`match_target=tool_name`。

V7 的优先级低于 V5（75）和 V6（76），同一调用同时命中更具体规则时显示 V5/V6 的消息；它只补缺口，不重复已有 CLI 规则，也不把审批升级为拒绝。

V10 增加 1 条“API 文档读取后写操作审批”，优先级 `72`，`match_target=api_docs`，超时 `600s` 后拒绝：

- 规则正则定义哪些地址算 API 文档：`/swagger-ui.html`、`/swagger-ui`、`/v2/api-docs`、`/v3/api-docs`、`/openapi.json|yaml`、`/api-docs`、`/redoc`、`/docs`、`/.well-known/openapi.*`、Spring `/actuator/mappings`。
- 同一任务内以只读方式读到其中任一地址后，2 小时内对该主机（host）的 `POST`/`PUT`/`PATCH` 进入人工审批；`GET`/`HEAD`/`OPTIONS` 不受影响，`DELETE` 仍由内置规则直接拒绝。
- 状态按“任务（或对话）+ host”隔离，不会把 A 任务的文档读取带到 B 任务；`SUNCROW_API_DOCS_GUARD=off` 整体关闭，`SUNCROW_API_DOCS_TTL_S` 调整窗口。
- 这一行不参与普通规则匹配（`api_docs` 目标只被拦截层读取），但仍是普通规则行：可在拦截页停用、改超时或删除，停用即等于关闭该闸门。
- 目的：API 文档会列出全量写接口，读到文档不等于获得改数据的授权；只读枚举和后续正常 `GET` 探测不受影响。

V11 增加 4 条“目标加载与安装”审批，优先级 `70`，`match_target=tool_input`，超时 `1800s` 后拒绝：

- 不安全反序列化：`pickle`、`joblib`、`dill`、`cloudpickle`、`shelve`、`dbm`、`marshal`、`torch.load`、`yaml.unsafe_load/full_load`、`yaml.load` 配 `Unsafe/FullLoader`、`allow_pickle=True`、`read_pickle`。`yaml.load(f)`、`yaml.load(f, Loader=yaml.SafeLoader)` 不触发。
- Python 启动路径：`sitecustomize`、`usercustomize`、`PYTHONPATH=`、`site.addsitedir(`。目标目录进入 import path 后，解释器启动时就会执行其中的代码。
- 目标包安装：`pip install` 本地路径、wheel、git URL、非默认 index/find-links，`npm ci`，或 `npm install --registry`。默认 index 上安装具名包（如 `pip install requests`、`npm install lodash`）不由本条审批。
- 工作区命令 helper：`credential_process`、`ProxyCommand`、`KUBECONFIG=`、`kubectl --kubeconfig`、`git config alias.`。普通 `kubectl exec`、`git checkout` 不触发。

规则只检查 `command`/`text`/`paste` 字段，不读取脚本文件内容，也不会因为报告或 Write 正文提到这些词而误报；真正执行前仍应检查脚本内容。

V12–V15 是原地升级（不新增规则行），只在规则 `pattern` 仍等于旧 seed 时更新，操作员改过的行不会被覆盖：

- V12 扩宽 2 条内置端点路径规则的终止符：`[built-in] Delete-style endpoint paths`、`[built-in] Bulk clear / wipe endpoint paths` 原先只认 `/ ? #`、引号和空白，现在 `/delete.json`、`/delete;v=1`、`/delete&x=1` 也会命中；动词前的 `/` 不能是 `http://` 的第二个斜杠，所以 `http://delete.example.com/` 这类主机名不会命中。
- V13 扩宽 3 条内置 HTTP DELETE 规则：`curl / wget sending DELETE requests` 增加 `--request=DELETE`、`-XDELETE`、带引号的 `DELETE` 和 `http DELETE URL`（URL 需带 `/` 或 `//`）；`Python HTTP client DELETE` 增加 `.request("DELETE", ...)` / `method="DELETE"`；`Declaring the HTTP DELETE method in scripts` 增加带引号的 `method: "DELETE"` / `method="DELETE"` 和 `X-HTTP-Method(-Override): DELETE`。
- V14 扩宽 SQL `DROP`/`TRUNCATE` 两条规则的间隔：关键字与对象之间除空白外，还接受 `/* */` 块注释和 JSON 字符串里的 `\n`、`\t`、`\r` 转义，`DROP/**/TABLE users`、`{"query":"DROP\nTABLE users"}` 会命中；`--`、`#` 行注释和 MySQL `/*! */` 版本注释仍未覆盖。
- V15 扩宽 `[guardrail] Server secret or DSN access`（`deny/95/regex`）：除 `/app/keys`、`/proc/<pid>/environ`、`SUNCROW_PG_DSN`、`SUNCROW_SECRET_KEY` 外，还覆盖任意 `/proc/*/environ`、`printenv`、命令边界上的 `env`，以及部署实际使用的 `SUNCROW_PG_PASSWORD`、`POSTGRES_PASSWORD`、`SUNCROW_RUNNER_TOKEN`、`SUNCROW_JWT_KEY_DIR`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET`、`SUNCROW_OTX_API_KEY`、`SUNCROW_CERTSPOTTER_TOKEN`。

V16 修复 1 条内置规则并新增 1 条护栏规则：

- `[built-in] Destructive system commands`（`deny/100`）把 `>\s*/dev/sd` 磁盘覆盖分支移出 `\b` 分组：`\b` 在空格与 `>` 之间不成立，之前 `cat /dev/zero > /dev/sda` 会漏过，只有紧贴前一个字符的 `echo x> /dev/sda` 才命中；现在两种写法都会被拒绝。
- 新增 `[guardrail] Destructive filesystem or object primitive`，`ask/75/tool_input/regex/600s/deny`，覆盖此前没有规则的破坏原语：对 `/` 或系统目录（`etc usr var boot root bin sbin lib lib64 sys proc dev opt`）的 `find ... -delete` / `find ... -exec rm|shred`、`chmod`/`chown`、`mv`、`>` 重定向写入；`aws s3 rb` 删除桶；`printf ... | sh` 把内容管道进 shell。系统目录不含 `/app` 和 `/home`，任务目录与用户自己的文件不会触发。
- 已知短路：`find` 只检查第一个路径操作数（`cd /etc && find . -delete` 不命中）；文本规则不解析运行时拼出的路径。

当前规则分布（Kali 实测）：总 58 条，57 条启用；`deny` 21 条（20 启用 + 1 禁用），`ask` 37 条（全部启用），`allow` 0 条。按优先级：100（10 条）、95（1 deny + 3 ask）、90（4）、80（6，其中 1 条禁用）、76（15）、75（5）、74（5）、72（1）、71（1）、70（7）。

### 1.2 包装命令归一化

Bash 命令只匹配原始 JSON 文本会被 `env FOO=1 useradd ...`、`sudo -u root ...`、`timeout 30 systemctl stop ...`、`nohup terraform destroy`、`xargs -n1 kubectl delete ...`、`sh -c '...'` 这类包装绕过。现在 `deny`/`ask` 文本规则除了原始输入，还会匹配：

- 去掉引号、反斜杠、续行和 `$'...'` 后的命令。
- 去掉 `env`、`sudo`、`timeout`、`nohup`、`xargs`、`command`、`exec`、`nice`、`ionice`、`stdbuf`、`setsid` 等已知包装后的真实命令。
- `eval`、shell `-c`、`su/runuser/script -c`、`flock -c`、`env -S`、`find -exec` 的内层命令。

`allow` 规则仍然只匹配原始文本，避免通过归一化视图扩大放行范围。V6 的宿主 namespace 规则在 Bash 上使用 `argv` 匹配，走的是同一套复合命令/包装解析；`shell_open`/`shell_send`/`Monitor` 则由同一组程序的文本规则兜底，不依赖 argv 解析。

### 1.3 planner 与 main agent

planner 和 main agent 使用 `guard.NewTargetOnly`。此前它只检查 `[built-in]` 开头的平台拒绝规则，用户自定义的 `deny/ask` 不生效，可能绕过“禁止爆破”“禁止修改账号”等操作约束。现在 `[built-in]` 与 `[guardrail]` 都视为平台规则，V6 密钥硬拒绝迁移后仍会被 target-only guard 强制执行。

现在 target-only guard 的行为是：

- 检查所有启用规则的 `deny` 和 `ask`，包括 `[hardening]` 与操作员自定义规则。
- 忽略 `allow` 和 LLM 法官，避免调用方通过高优先级 `allow` 主动放宽策略。
- 同时检查 `ExecuteExtraTool` 包装层和实际分发的 MCP/延迟工具，内层 `deny/ask` 不会被包装层绕过。
- `deny` 在任何目标审批之前直接阻止；`ask` 进入人工审批，超时按规则动作执行。

### 1.4 尚未默认开启的能力

| 能力 | 默认状态 | 影响 |
| --- | --- | --- |
| LLM 法官 | 关闭（`llm_judge_enabled=false`） | 没有命中规则的动作直接放行；法官不是确定性边界 |
| 第三方代码下载/安装审批 | 已在 Kali 启用（`[hardening]` 4 条） | 下载仓库、安装包、远程脚本管道执行进入审批；读取服务端 key/DSN 由 `[guardrail]` 硬拒绝 |
| 数据外传管道规则 | 内置但默认禁用 | 误报较高，需按战场环境评估后启用 |
| 目标审批门 | 有 scope 的任务省略时默认开启，无 scope 任务默认关闭 | 显式 `target_gate=false` 可退出目标审批 |
| 任务 scope/allowlist | 由操作员配置 | 没有 operator 批准的 scope 时，sandbox egress 默认拒绝 |
| 全局 egress 强制 | 需启用 `docker-compose.egress.yml` + `EGRESS_MODE=enforce` | 未启用时启动日志会告警，agent 命令的出站连接不受 egress-guard 限制 |

## 2. 残余风险

- **规则是 tripwire，不是边界。** 包装命令归一化覆盖了常见 shell 包装，但通过解释器、云 SDK、自定义脚本、编码/拼接参数或 MCP 工具仍可能绕过文本匹配。真正的兜底是沙箱、egress allowlist、进程降权和人工审批。
- **归一化会带来审批噪声。** 去掉引号后，参数里的 `;`、`&&` 等字符可能被文本规则当成命令分隔符，产生误报；这类误报只会多一次审批，不会放行危险操作。
- **未命中即放行。** 法官关闭时，规则没覆盖的业务操作不会被模型二次审查。应按目标环境补充 `deny/ask`，不要只依赖默认规则。
- **规则只覆盖进入拦截路径的工具。** 当前由默认工具名单与 `intercept_enabled_tools` 决定覆盖面；未来新增执行、写入或联网工具若未同步登记，旧规则不会自动生效。新增工具必须补齐能力分类、门禁入口和回归测试，详见完整方案第 2.4 节。
- **间接操作不等于网络目标审批。** 目标门审批“访问哪个地址”，不证明“提交的动作经过授权”。例如访问合法 API 后执行删除、转账或改权限，仍需业务级规则审批。
- **MCP、浏览器和远端执行器扩大攻击面。** 远程内容可能携带 prompt injection；现有非信任输出边界、审批和沙箱降低影响，但不能证明模型永不服从恶意内容。
- **审计是 best-effort。** 规则命中的 allow/deny 历史写入失败不会改变本次执行结果；关键审批应同时保留人工审批记录和外部日志。
- **API 文档门禁当前不会执行其规则行配置的 `deny`。** 该门禁命中后固定返回 `ask`；在[完整方案 P0.4](ai-guardrail-design-and-closed-loop.zh-CN.md#p04-审批安全治理)修复并验证前，不要把它改成 `deny` 后依赖其硬拒绝。当前重复批准还会丢弃 Bash 非 `command` 字段并折叠引号内空白，不能证明授权键完全等价；在输入指纹和组合门禁修复前保持关闭。高/严重规则也不得配置 `timeout_action=allow`。
- **规则可被管理员修改。** seed 只在规则不存在时插入，管理员禁用或删除后重启不会恢复。需要把规则变更纳入变更审计。

## 3. 推荐生产基线

1. 保持 `SUNCROW_SANDBOX=required`。仅在隔离的开发环境显式设置 `off`，并接受启动告警和任务事件中的 `sandbox=off` 标记。
2. 为每个任务配置 operator 批准的 scope/allowlist；不要用扫描器 `output.json` 的 scope 结论替代平台侧授权。
3. 对有 scope 的任务保持 target gate 开启；只有完成风险评审后才显式设置 `target_gate=false`。
4. 保持 `[hardening]` 规则启用（Kali 已应用 4 条），把第三方代码下载、`git clone`、包安装和远程脚本执行纳入审批；读取服务端 key/DSN 由 `[guardrail] Server secret or DSN access` 硬拒绝，不在 hardening 中重复。
5. 在延迟和告警量可接受时启用 closed 模式 LLM 法官，保持失败动作 `ask`、审批超时 `deny`。不要把法官当作唯一控制。
6. 确认 V5–V8、V10–V16 seed 已执行（`intercept_default_rules_v5..v8=done`、`intercept_default_rules_v10..v16=done`、`intercept_default_rules_v6_shell_tools=done`）；检查 `[guardrail]` 规则数量（当前 34 条：V5 4 + V6 16 + V7 5 + V10 1 + V11 4 + V16 1 + persistence 3）。seed 只插入缺失规则，V8、V12–V16 只升级仍等于旧 seed 的行，不会覆盖操作员改过的 pattern、启用、优先级和超时设置。
7. 按业务补充任务级 `deny/ask`：生产账号、数据库、CI/CD、云控制面、容器编排、支付/权限接口等应默认审批。
8. 定期检查 Intercept 历史和 pending 队列，确认没有长期未处理的高风险审批；保留超时拒绝。
9. 规则变更、scope 扩容和 sandbox 关闭都应走变更审计，避免“临时放宽”长期遗留。
10. 每周运行 `./hardening/intercept-stats.sh 7` 查看规则命中、放行率和 V7 汇总（统计已排除 `decision_source=repeat` 的重复批准记录）；`approved_pct` 高的 `ask` 规则应评估是否降噪，长期零命中的规则只可进入覆盖复核；没有近期命中不等于冗余，尤其不得仅凭零命中禁用或删除高/严重防护规则。拦截页“规则优化”Tab 会自动按 7/30/90 天汇总人工审批命中、通过率与请求聚类样本，标出高噪声规则；提供只读的候选 pattern 真实样本预览，并可在人工确认后带入规则编辑器。可选的「任务内重复批准」默认关闭，当前实现仅按低/中风险、规则 ID、配置摘要和完全一致输入判断复用；在[完整方案 P0.4](ai-guardrail-design-and-closed-loop.zh-CN.md#p04-审批安全治理)完成义务保留、状态型门禁不可复用、调用级风险否决、策略修订绑定和回归验证前，保持 TTL 为 0，不得开启。该机制不会自动修改规则，也不会自动放宽 deny/ask 规则。

## 4. 代码位置

- 规则匹配和审批：`intercept/intercept.go`
- 包装命令归一化：`intercept/argv_compound.go`
- planner/main agent 钩子：`guard/guard.go`
- 默认规则 seed：`db/db.go`
- 沙箱策略：`sandbox/policy.go`、`sandbox/types.go`
- 进程与文件隔离：`SECURITY.md`、`server/isolation.go`
- 第三方代码审批：`hardening/README.md`、`hardening/intercept-rules.sql`

## 5. 验证

```powershell
D:\LC-CodeStudio\.tools\go\bin\gofmt.exe -w intercept\intercept.go intercept\argv_compound.go intercept\persistence.go intercept\blocking_test.go intercept\wrapper_views_test.go guard\guard.go guard\guard_test.go db\db.go db\intercept_seed_test.go db\intercept_argv_test.go
$env:SUNCROW_PG_DSN='postgres://postgres@localhost:55432/suncrow_db?sslmode=disable'
D:\LC-CodeStudio\.tools\go\bin\go.exe test ./intercept ./guard ./db ./hardening
D:\LC-CodeStudio\.tools\go\bin\go.exe build ./...
```

PostgreSQL 相关 seed 测试需要设置 `SUNCROW_PG_DSN`；未设置时会跳过。

## 6. 当前部署状态（Kali 192.168.204.133，2026-12-21 19:35 CST）

以下状态来自实际运行环境，不是代码默认值：

| 项 | 当前值 |
| --- | --- |
| Kali 源码 | 主仓 `/home/kali/Projects/Suncrow` 位于 `717a59b3`，与 origin main 一致 |
| 与 Windows 关系 | Windows、origin main 与 Kali 主仓同一提交 `717a59b3`；运行镜像即由此构建 |
| 运行镜像 | `suncrow:local`（镜像 `29c1d02e3806`），面板报告版本 `0.1.2-19-g717a59b` |
| 镜像内护栏 | 已包含 `MatchBlocking`、V5 4 条、V6 16 条、V7 5 条、V10 `api_docs` 状态闸门、V11 4 条、V12–V15 原地扩宽、V16 修复 + 1 条、V8 命名迁移和 `v6_shell_tools` 升级迁移 |
| 拦截页 | `/system/intercept` 四个 Tab：工具调用规则、规则优化、资产拦截、模型配置；来源徽章区分内置 / 护栏 / 加固 / 自定义；每条规则显示风险等级徽章（严重 / 高危 / 中危 / 低危），顶部有风险分布并可点击筛选；旧深链 `/system/intercept/assets` 保留 |
| 规则库 | 58 条，57 条启用；21 条 `deny`（20 启用 + 1 禁用），37 条 `ask`，0 条 `allow` |
| 风险等级 | 58 条全部分级：严重 17、高危 38、中危 2、低危 1（`schema_migrations` 156 已应用）；自定义规则默认中危，可在规则编辑表单中修改；V17 只修正仍为旧默认值的 4 条规则，不覆盖人工修改 |
| V5 护栏规则 | 4 条，`intercept_default_rules_v5=done` |
| V6 规则 | 16 条（1 条硬拒绝 + 15 条审批）；`intercept_default_rules_v6=done`，`intercept_default_rules_v6_shell_tools=done` |
| V7 规则 | 5 条（全部审批，`ask/74/600s/deny`）；`intercept_default_rules_v7=done` |
| V8 命名迁移 | V5–V7 的 24 条审批、V6 密钥硬拒绝和 3 条 persistence 统一为 `[guardrail]`；`intercept_default_rules_v8=done` |
| V10 规则 | 1 条（API 文档读取后写操作审批，`api_docs/ask/72/600s/deny`，按任务+host 生效 2h）；`intercept_default_rules_v10=done` |
| V11 规则 | 4 条：`Unsafe target deserialization`、`Python import path from the target`、`Install from a target path or index`、`Workspace command helper`；全部 `ask/70/1800s/deny`，seed `intercept_default_rules_v11=done` |
| V12–V15 原地扩宽 | 8 条既有规则：2 条端点路径、3 条 HTTP DELETE、2 条 SQL、1 条密钥读取；seed `intercept_default_rules_v12..v15=done` |
| V16 修复与新增 | `[built-in] Destructive system commands` 修复磁盘覆盖分支；新增 `[guardrail] Destructive filesystem or object primitive`（`ask/75/regex/600s/deny`）；seed `intercept_default_rules_v16=done` |
| V17 降噪与评级修正 | `[guardrail] Destructive filesystem or object primitive` 的重定向分支不再把 `2>/dev/null`、`>/dev/stdout` 等无害流当作系统写入，仍拦截 `/etc` 等系统目录和 `/dev/sda`、`/dev/nvme*` 等设备节点；同时把 4 条规则的默认风险等级修正为：`Install from a target path or index`、`Package installation`、`Workspace command helper` → 高危，`Destructive MCP tool` → 严重；seed `intercept_default_rules_v17=done`、`intercept_risk_levels_v17=done` |
| `[guardrail]` | 34 条，全部启用（V5 4 条 + V6 16 条 + V7 5 条 + V10 1 条 + V11 4 条 + V16 1 条 + persistence 3 条） |
| `[built-in]` | 20 条原始基线拒绝规则（19 条启用，含 1 条默认禁用的 `Data exfiltration pipe`） |
| `[hardening]` 规则 | 4 条：已由 `hardening/apply-intercept-rules.sh` 应用，全部为 `ask`（1 条 `71`、3 条 `70`，超时 `1800s`；第三方代码下载、`git clone`、包安装、远程脚本管道执行） |
| LLM 法官 | `llm_judge_enabled` 未设置，按默认关闭 |
| 沙箱 | `SUNCROW_SANDBOX=required`，runner 已连接（`suncrow-runner:8789`） |
| 全局 egress | `EGRESS_MODE` 未启用，启动日志有 `EGRESS ENFORCEMENT IS OFF` 告警 |
| 控制台监听 | `0.0.0.0:8787`，平台地址 `http://192.168.204.133:8787` |
| 回滚点 | 旧镜像备份标签 `suncrow:pre-risk-level`（`14059a303aae`）；更早镜像标签与数据库备份未在本次核对，回滚前需重新确认 |

结论：Kali（`192.168.204.133`）已上线 target-only guard、V5–V7、V8 命名迁移、V10 API 文档读取后写操作审批、V11 目标加载与安装审批、V12–V15 的原地扩宽、V16 的破坏性原语审批与磁盘覆盖修复、V17 的 `/dev/null` 误报修复与风险等级修正，以及 4 条 `[hardening]` 加固规则。规则库共 58 条、57 条启用；`[guardrail]` 34 条、`[built-in]` 20 条（1 条默认禁用）、`[hardening]` 4 条。V7 补上了解释器原生删除、编码执行、云 SDK 破坏调用和 MCP 破坏性工具名四个缺口，全部是审批而非拒绝，不影响授权渗透测试。V10 只在同一任务读过 API 文档后、2 小时内对该主机的写操作要求审批，不按接口路径一刀切，正常 `GET` 探测和未暴露文档的目标不受影响。V11 对目标反序列化、从目标目录导入 Python 路径、从目标路径或索引安装依赖、工作区命令助手四类操作要求审批，默认 30 分钟未处理即拒绝。V12–V15 只扩宽既有规则（路径终止符、DELETE 写法、SQL 间隔、密钥读取），不新增行、不放宽动作；V16 新增的系统路径/对象存储破坏原语审批为 `ask/75/600s`，系统目录不含 `/app` 和 `/home`，不改变任务目录内的正常测试；V17 只移除无害 `/dev` 流的误报并修正 4 条风险等级，不改变任何动作和优先级。加固规则只把第三方代码下载、`git clone`、包安装和远程脚本执行改为审批；LLM 法官和全局 egress enforce 仍未启用，需要按业务风险单独确认。

## 7. 选择性上线与回滚

### 7.1 只同步护栏文件

在 Windows 生成只包含护栏改动的补丁：

```powershell
git add -N intercept/wrapper_views_test.go
git diff --output=guardrails-v6.patch -- db/db.go db/intercept_argv_test.go db/intercept_seed_test.go docs/ai-guardrails.zh-CN.md intercept/argv_compound.go intercept/intercept.go intercept/persistence.go intercept/wrapper_views_test.go
git reset -q -- intercept/wrapper_views_test.go
```

用 `--output` 而不是 PowerShell 的 `>` 重定向：后者会把补丁写成 CRLF，`git apply` 在 Linux 上会因上下文行尾不匹配而失败。

把 `guardrails-v6.patch` 传到 Kali 后先检查再应用：

```bash
cd /home/kali/Projects/Suncrow
git apply --check guardrails-v6.patch
git apply guardrails-v6.patch
gofmt -w db/db.go db/intercept_argv_test.go db/intercept_seed_test.go intercept/argv_compound.go intercept/intercept.go intercept/persistence.go intercept/wrapper_views_test.go
go test ./intercept ./guard ./db ./hardening
go build ./...
```

如果 Kali 上没有 `go`，用容器的构建阶段或本机 Go 工具链执行测试；至少要在重建镜像前通过 `go build ./...`。

### 7.2 备份、重建、重启

```bash
cd /home/kali/Projects/Suncrow
mkdir -p backups
docker exec suncrow-postgres-1 sh -c 'pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB"' > "backups/db-$(date +%F-%H%M).sql"
tar czf "backups/data-$(date +%F-%H%M).tgz" data
docker tag suncrow:local suncrow:pre-v6
docker compose build suncrow
docker compose up -d suncrow
```

主仓有未提交 WIP 时，从干净 worktree 构建，避免把 WIP 打进镜像：`git worktree add /home/kali/Projects/Suncrow-guardrail <commit>`，在该目录执行 `SUNCROW_VERSION=$(git rev-parse --short HEAD) SUNCROW_REVISION=$(git rev-parse HEAD) docker compose --env-file /home/kali/Projects/Suncrow/.env build suncrow`，然后回主仓 `docker compose up -d --no-build suncrow` 复用正确的 `./data` 路径。

### 7.3 上线后验证

```bash
docker exec -i suncrow-postgres-1 sh -c 'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -At' <<'SQL'
select key || '=' || value from settings where key like 'intercept_default_rules%' order by key;
select 'guardrail=' || count(*) from intercept_rules where name like '[guardrail]%';
select 'baseline=' || count(*) from intercept_rules where name like '[built-in]%';
select name, action, priority, match_type from intercept_rules where name in (
  '[guardrail] Server secret or DSN access',
  '[guardrail] Container host privilege',
  '[guardrail] Database role or grant change',
  '[guardrail] Mount control',
  '[guardrail] Host namespace or kernel control (shell tools)',
  '[guardrail] Host namespace or kernel control (nsenter)',
  '[guardrail] Writes after API documentation discovery',
  '[guardrail] Destructive filesystem or object primitive'
) order by priority desc, name;
SQL
```

预期：`intercept_default_rules_v6=done`、`intercept_default_rules_v6_shell_tools=done`、`intercept_default_rules_v8=done`、`intercept_default_rules_v10=done`、`intercept_default_rules_v11=done`、`intercept_default_rules_v12..v16=done`；V6 共 16 条；`[guardrail]` 共 34 条（V5 4 条 + V6 16 条 + V7 5 条 + V10 1 条 + V11 4 条 + V16 1 条 + persistence 3 条）；`[built-in]` 共 20 条（19 条启用）；规则库合计 58 条、57 条启用；密钥规则为 `deny/95/regex`；`nsenter` 的 Bash 规则为 `ask/76/argv`，shell 工具兜底规则为 `ask/76/regex`；`Destructive filesystem or object primitive` 为 `ask/75/regex`。再检查 `docker logs suncrow-suncrow-1` 没有规则编译错误或 seed 错误。

### 7.4 回滚

镜像回滚：

```bash
cd /home/kali/Projects/Suncrow
docker tag suncrow:pre-v6 suncrow:local
docker compose up -d --no-build suncrow
```

V6 规则回滚（旧镜像不会读取 V6 规则，但建议清理，避免以后升级时误以为已生效）：

```sql
delete from intercept_rules where name in (
  '[guardrail] Server secret or DSN access',
  '[guardrail] Container host privilege',
  '[guardrail] Database role or grant change',
  '[guardrail] Mount control'
) or name like '[guardrail] Host namespace or kernel control (%';
delete from settings where key in ('intercept_default_rules_v6', 'intercept_default_rules_v6_shell_tools', 'intercept_default_rules_v8');
```

V16 新增规则回滚（V12–V15 是原地扩宽，保留更宽的 pattern 只会更安全，不需要恢复旧正则）：

```sql
delete from intercept_rules where name = '[guardrail] Destructive filesystem or object primitive';
delete from settings where key in ('intercept_default_rules_v12', 'intercept_default_rules_v13', 'intercept_default_rules_v14', 'intercept_default_rules_v15', 'intercept_default_rules_v16');
```

如果只回滚镜像而不恢复数据库：旧二进制的 `MatchBuiltin` 只识别 `[built-in]` 硬拒绝，请把 `[guardrail] Server secret or DSN access` 改回 `[built-in]`，或直接使用 7.2 的数据库备份；否则该密钥拒绝仍会由通用拦截路径执行，但会绕过 planner/main agent 的早期平台拒绝检查。

数据库整体回滚时使用 7.2 的 `pg_dump` 备份；`data/` 目录用同一时间点的 tar 包恢复。回滚后重启 `suncrow` 让规则缓存重新加载。
