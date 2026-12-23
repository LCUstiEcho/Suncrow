---
name: suncrow-scan-ops
description: >
  Deploy, verify, troubleshoot and roll back the Suncrow control plane and its local scan node on the
  operator's Kali host using the Suncrow repository's own deploy scripts. Use when asked to deploy or
  redeploy Suncrow, check whether the panel and scan node are healthy, diagnose a failed deployment,
  or roll back a Suncrow commit. Not for triaging findings or producing reports.
---

# Suncrow 部署与扫描节点运维（operator host）

用于把 Suncrow 的 `origin/<branch>` 部署到 operator 的 Kali 主机，并验证面板、bundled Sliver 与本地扫描节点真的可用。命令与阈值全部取自 Suncrow 主仓 `AGENTS.md` 与 `scripts/deploy-kali.ps1`（对照 commit `6a07e5a`，2026-12-22 静态核对；尚未在目标环境实跑）。

## 适用前提

- Windows 开发机：在 Suncrow 主仓 checkout 根目录的 PowerShell 中运行脚本。
- Kali 主机：SSH 别名 `kali` 可免密登录（`ssh -o BatchMode=yes kali true` 成功），Docker Compose 可用。
- Kali 上的仓库路径默认 `~/Projects/Suncrow`，分支默认 `main`（脚本参数 `-HostAlias` / `-RemotePath` / `-Branch` 可改）。
- 不要在命令、日志或提交里回显 token、密码或 `.env` 内容。

## Workflow

1. **确认要部署的提交与远端状态**

   ```powershell
   git fetch origin
   git log -1 --oneline origin/main
   # 检查 Kali 是否有已跟踪的本地改动（非空 = 脚本默认会拒绝覆盖）
   ssh -o BatchMode=yes kali "cd ~/Projects/Suncrow && git status --porcelain=v1 --untracked-files=no"
   # 检查远端剩余磁盘（脚本要求 >= 8388608 KiB，即 8 GiB）
   ssh -o BatchMode=yes kali "df -Pk ~/Projects/Suncrow | tail -1"
   ```

   `git status` 输出非空时：先让用户决定是提交/暂存这些改动，还是明确同意 `-Force` 丢弃它们。**没有用户明确同意，禁止给脚本加 `-Force`。**

2. **执行部署脚本**（只做这一步就覆盖了同步、构建、启动、健康检查与节点恢复）

   ```powershell
   ./scripts/deploy-kali.ps1
   # 仅在用户明确同意丢弃 Kali 已跟踪改动时：
   # ./scripts/deploy-kali.ps1 -Force
   ```

   脚本行为契约（顺序、等待阈值、失败恢复、`.env` 键）见 [`references/deploy-contract.md`](references/deploy-contract.md)。要点：

   - 先 `git fetch origin <branch>` 再 `git reset --hard origin/<branch>`，并把 `SUNCROW_VERSION` / `SUNCROW_REVISION` 写入 Kali 的 `.env`。
   - 重建 `suncrow`、`suncrow-runner`、`sliver-server`、`sliver-adapter`（以及仅构建的 `suncrow-worker`、`suncrow-egress-proxy`）；若启用了 scan profile，还会重建并重启 `suncrow-scan-node`。
   - 等待 `http://<SUNCROW_BIND_ADDR>:<SUNCROW_PUBLISH_PORT>/api/health` 返回 200（默认 `127.0.0.1:8787`，冷启动最长约 3 分钟），随后检查 Sliver 健康、默认 C2 provider、`sliver-adapter` 运行状态。
   - 低内存主机（`MemTotal < 4 GiB`）构建期间会先停掉 panel 与 scan node，失败时自动恢复旧容器；这是设计行为，不要中断它。

3. **核对脚本最终输出**

   成功路径应依次出现 `panel health OK`、`bundled Sliver server health OK`、`sliver-adapter running`；启用了扫描节点时还应出现 `scan node online (heartbeat <N>s ago, version <v>)`，最后以 `deploy verified by remote panel health and scan-node checks` 结束。
   出现 `warning: no default C2 provider was found` 时：若这是全新安装（还没有 company），脚本会提前打印 notice 并以成功结束；已有 company 却找不到 provider 才需要排查。

4. **独立复核（不能只看脚本退出码）**

   ```powershell
   # 容器状态
   ssh -o BatchMode=yes kali "cd ~/Projects/Suncrow && docker compose ps --format '{{.Service}} {{.Status}}'"
   # 面板健康（应输出 200）
   ssh -o BatchMode=yes kali "cd ~/Projects/Suncrow && curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/api/health"
   # 本地扫描节点心跳（期望：online <age<=90> <version>）
   ssh -o BatchMode=yes kali 'cd ~/Projects/Suncrow && docker compose exec -T postgres psql -U suncrow -d suncrow -tAc "SELECT status || '' '' || COALESCE(EXTRACT(EPOCH FROM (now()-last_heartbeat))::bigint, -1) || '' '' || version FROM scan_nodes WHERE kind=''local'' AND deleted_at IS NULL LIMIT 1"'
   ```

   若 `.env` 改过 `POSTGRES_USER` / `POSTGRES_DB` / `SUNCROW_BIND_ADDR` / `SUNCROW_PUBLISH_PORT`，把上面命令里的默认值换成实际值。版本应等于本次构建的 `build_version`（通常为 `git describe --tags --always --dirty` 或短 sha）。
   如配置了 Suncrow 只读 MCP，可再用 `suncrow_list_scan_jobs` / `suncrow_get_scan_job` 查看扫描作业是否能正常推进。

5. **失败时排障**

   按脚本报错信息对号入座，完整对照表见 [`references/troubleshooting.md`](references/troubleshooting.md)。先收集证据再改配置：

   - 面板未通过健康检查：`ssh kali "cd ~/Projects/Suncrow && docker compose logs --tail=60 suncrow"`。
   - Sliver 不健康或 adapter 未运行：查看 `sliver-server` / `sliver-adapter` 的 `docker compose logs --tail=60`。
   - 扫描节点未 online：看 `docker compose --profile scan logs --tail=60 suncrow-scan-node`，并核对工作目录权限、token 文件权限、`COMPOSE_PROFILES` 是否含 `scan`、engine digest 是否固定。
   - 磁盘不足：脚本会拒绝启动；让用户清理构建缓存（如 `docker image prune -f && docker builder prune -af`）后重试。

6. **回滚**

   - 脚本失败时会自动尝试恢复上一组容器（`restore_on_failure`）；先确认失败原因，不要急于重复执行。
   - 仅需手工重跑 panel 的等价命令（来自 `AGENTS.md`）：`git fetch origin && git reset --hard origin/main`，然后 `docker compose build suncrow && docker compose up -d --no-deps suncrow`（在 Kali 的仓库目录执行）。
   - 回退到旧提交属于变更决策：先让用户确认目标 commit，再在 Kali 上 `git reset --hard <old-sha>` 并按上一行重建启动；下次部署脚本仍会回到 `origin/<Branch>`。

7. **本地改动验证回路（开发场景）**

   Windows 本机没有 Go 工具链：把改动的 Go 文件同步到 Kali（`~/Projects/Suncrow`）后执行 `gofmt` 与 `go build ./db ./server ./cmd/...`；前端在本机 `cd web` 后跑 `npx tsc --noEmit`、`npx biome check <files>`、`$env:NEXT_EXPORT="1"; npx next build`。
   提交并推送用 `./scripts/git-sync.ps1`（只推送）或 `./scripts/git-sync.ps1 -Message "..." -Paths "a","b"`（明确路径提交并推送；不使用 `git add -A`）。

## Evidence and Uncertainty

- 每个结论都要引用来源：命令原文输出、容器名/状态、HTTP 状态码、DB 行，或 `scripts/deploy-kali.ps1` / `AGENTS.md` 的具体行号。不能只写「部署成功」。
- 部署是否成功只能由健康检查 + 容器状态 +（如启用）节点心跳三项共同确认；脚本退出码为 0 但复核项缺失时，写 `UNVERIFIED` 并说明缺哪一项。
- SSH 不通、health 无响应或 `psql` 查询为空时，写 `UNVERIFIED: <原因>`，不要猜测状态或版本号。
- 脚本会 `git reset --hard`、重建并重启容器；`-Force` 会丢弃 Kali 上的已跟踪改动。执行这些动作前必须有用户的明确指令或确认。
- 不要编造 `.env` 值、密码、token 或日志内容；需要时让用户提供或自己用只读命令读取后只引用必要的非敏感字段。

## Verification

完成部署或排障后，逐项确认并记录（含验证时间）：

- [ ] `deploy-kali.ps1` 退出码为 0，且输出包含 `deploy verified by remote panel health and scan-node checks`。
- [ ] `docker compose ps` 中 `suncrow`、`suncrow-runner`、`sliver-server`、`sliver-adapter` 为 running/healthy；启用了 scan 时 `suncrow-scan-node` 为 running。
- [ ] `/api/health` 返回 200。
- [ ] 扫描节点查询返回 `online`、`age <= 90`、`version` 与本次 `build_version` 一致。
- [ ] 失败恢复场景下，旧容器已恢复且服务可访问；把失败原因与修复动作写入报告。
- [ ] 记录 Suncrow 提交 sha 与验证日期；主仓脚本或阈值变更后同步更新本 skill 的「维护信息」。

## 可执行检查（离线脚本）

[`scripts/check_deploy_config.py`](scripts/check_deploy_config.py) 是本 skill 自带的只读、离线预检脚本：扫描本地 `docker-compose*.yml` 与 `.env` 的部署默认值，不执行 `docker compose`、不连接主机、不修改文件（Compose 解析需要 PyYAML）。

```bash
python skills/suncrow-scan-ops/scripts/check_deploy_config.py --path docker-compose.yml --path .env
python skills/suncrow-scan-ops/scripts/check_deploy_config.py --path ./deploy --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别 Compose / `.env`。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果；密钥值不会打印。
- 输出只是**启发式候选**，必须结合部署拓扑、密钥管理与 operator 的实机核对人工确认；单元测试 `tests/test_check_deploy_config.py` 在仓库夹具上离线实跑通过，**未在真实部署主机实跑**。

## References

- [`references/deploy-contract.md`](references/deploy-contract.md) — `deploy-kali.ps1` 的步骤、等待阈值、`.env` 键与失败恢复契约。
- [`references/troubleshooting.md`](references/troubleshooting.md) — 按报错/现象定位的排障表（含扫描节点常见故障）。

## 维护信息

- 可执行层：`scripts/check_deploy_config.py` 自研离线只读脚本；单元测试 `tests/test_check_deploy_config.py` 在仓库夹具上实跑通过，**未在真实部署主机实跑**；下列验证状态针对方法论本身。
- 职责：Suncrow 专属运维（唯一保留 `suncrow-` 前缀的 skill：离开 Suncrow 不成立）。
- 对照基准：Suncrow 主仓 commit `6a07e5a`（2026-12-22）的 `AGENTS.md` 与 `scripts/deploy-kali.ps1` 静态核对。
- 验证状态：**尚未在 operator 的 Kali 主机上实跑**；首次真实部署后在此记录验证日期与结果，并相应修订正文。
