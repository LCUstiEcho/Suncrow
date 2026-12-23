# deploy-kali.ps1 行为契约

来源：Suncrow 主仓 `scripts/deploy-kali.ps1`（2026-12-22，commit `6a07e5a`）。脚本由 Windows PowerShell 调用，实际部署脚本经 `scp` 传到 Kali 后由远程 `bash` 执行。

## 参数

| 参数 | 默认值 | 说明 |
|:---|:---|:---|
| `-HostAlias` | `kali` | SSH 别名（`ssh -o BatchMode=yes` 使用） |
| `-RemotePath` | `~/Projects/Suncrow` | Kali 上的仓库路径 |
| `-Branch` | `main` | 部署 `origin/<Branch>` |
| `-Force` | 关闭 | 允许丢弃 Kali 上已跟踪的本地改动 |

## 本地预检

1. `ssh -o BatchMode=yes <HostAlias> "cd <RemotePath> && git status --porcelain=v1 --untracked-files=no"`；有输出且未传 `-Force` → 直接抛错 `Kali has tracked changes; commit or stash them, or rerun with -Force.`（未跟踪文件如 `.scan-engine-digest` 不在检查范围内）。
2. 失败即终止，不进入远程步骤。

## 远程步骤（顺序）

1. `git fetch origin "$BRANCH"`；`git reset --hard "origin/$BRANCH"`。
2. 磁盘检查：仓库所在分区剩余 `< 8388608 KiB`（8 GiB）→ 报错退出（提示 `docker image prune -f && docker builder prune -af`）。
3. 确保 `.env` 存在（不存在则创建空文件）。
4. 若在 git 工作树内：`build_version="$(git describe --tags --always --dirty || git rev-parse --short HEAD)"`、`build_revision="$(git rev-parse HEAD)"`，写入 `.env` 的 `SUNCROW_VERSION` / `SUNCROW_REVISION`（通过临时文件 + `mv` 原子替换）。
5. `ensure_runner_id`：若 `.env` 没有 `SUNCROW_RUNNER_ID`，尝试从运行中的 `suncrow-runner` 查询 `/v1/sandbox` 的 `runner_id` 并写回，保持旧 runner 身份。
6. 判断是否启用扫描节点：`docker compose --profile scan ps -a` 中存在 `suncrow-scan-node`，或 `.env` 的 `COMPOSE_PROFILES` 含 `scan`。若是，确保 `COMPOSE_PROFILES` 追加 `scan`。
7. 若 `SUNCROW_SCAN_PIN_LOCAL_REGISTRY=1`，确保 `COMPOSE_PROFILES` 含 `registry`。
8. 构建：
   - `docker compose build suncrow suncrow-runner sliver-server sliver-adapter`
   - `docker compose --profile build-only build suncrow-worker suncrow-egress-proxy`
   - 启用了扫描节点时：`docker compose --profile scan build suncrow-scan-node`
9. `pin_scan_engine`（仅当 `SUNCROW_SCAN_PIN_LOCAL_REGISTRY=1`）：要求 `SUNCROW_SCAN_ENGINE_IMAGE` 是带仓库名的 tag（非 `suncrow-scan-engine:*`、非 digest 形式），`registry` 服务 running；tag 并 push 本地 `suncrow-scan-engine:local` 到 `<registry>/<repo>:<tag>`，读取 `RepoDigests` 得到 `sha256:<64hex>`，写入 `SUNCROW_SCAN_ENGINE_DIGEST`、`SUNCROW_SCAN_LOCAL_ENGINE_IMAGE`，并设 `SUNCROW_SCAN_ALLOW_UNPINNED=0`。否则跳过。
10. `docker compose up -d suncrow suncrow-runner sliver-server sliver-adapter`。
11. `wait_panel`：对 `http://<panel_host>:<panel_port>/api/health` 最多 90 次尝试（每次失败 `sleep 2`，成功后再 `sleep 3` 复验一次仍为 200 才通过；约 3 分钟），失败则打印 `docker compose logs --tail=60 suncrow` 并退出。
12. `wait_sliver_server`：`sliver-server` 容器 health 为 `healthy` 且 `/run/suncrow-bootstrap/default-provider.json` 非空；最多 60 次 × `sleep 2`。
13. `wait_default_c2_provider`：查询 `c2_providers` 表（匹配 `created_by='system:c2-default-bootstrap'` 或 `lower(name)=lower('<SUNCROW_C2_DEFAULT_PROVIDER_NAME 或 Local Sliver>')`）。若 `companies` 表为空（全新安装），打印 notice 并视为成功；最多 20 次 × `sleep 2`。
14. 确认 `sliver-adapter` 状态为 `running`。
15. 若启用扫描节点：`prepare_scan_work_root` 创建 `SUNCROW_SCAN_WORK_ROOT`（默认 `/var/lib/suncrow/scan-work`）并尝试用容器把所有权改为 `65532:65532`、权限 `1777`；对 `data/scan-node-token`（若存在）改为 `65532:65532`、`600`。之后 `docker compose --profile scan up -d --no-deps --force-recreate suncrow-scan-node`，最多 40 次 × `sleep 3` 等待：容器 running、DB 行 `status='online'`、心跳 `age >= 0 && <= 90` 秒、节点 `version` 等于 `build_version`（`dev` 或空时跳过版本比对）。
16. 低内存保护：`/proc/meminfo` 的 `MemTotal < 4194304 kB`（4 GiB）时，构建前先 `docker compose stop suncrow`（以及 scan node），并注册 `restore_on_failure` trap：任何步骤失败都会尝试 `docker compose up -d suncrow suncrow-runner sliver-server sliver-adapter`（scan node 启用时再 `up -d --no-deps suncrow-scan-node`）。

## 读取的 `.env` 键（含默认值）

| 键 | 默认 | 用途 |
|:---|:---|:---|
| `SUNCROW_BIND_ADDR` | `127.0.0.1` | 面板监听地址；值为空/`0.0.0.0`/`::`/`[::]` 时健康检查改用 `127.0.0.1` |
| `SUNCROW_PUBLISH_PORT` | `8787` | 面板端口 |
| `POSTGRES_USER` | `suncrow` | 扫描节点 DB 查询 |
| `POSTGRES_DB` | `suncrow` | 扫描节点 DB 查询 |
| `SUNCROW_C2_DEFAULT_PROVIDER_NAME` | `Local Sliver` | 默认 C2 provider 名称 |
| `SUNCROW_SCAN_WORK_ROOT` | `/var/lib/suncrow/scan-work` | 扫描节点工作目录（支持 `~/` 前缀） |
| `SUNCROW_SCAN_PIN_LOCAL_REGISTRY` | `0` | 是否固定本地构建的 scan engine |
| `SUNCROW_REGISTRY_PORT` | `5000` | 本地 registry 端口 |
| `SUNCROW_SCAN_ENGINE_IMAGE` | 无 | 固定时推送的目标镜像（`<registry>/<repo>:<tag>`） |
| `SUNCROW_SCAN_LOCAL_ENGINE_IMAGE` | `127.0.0.1:<port>/<repo:tag>` | 本地 engine 镜像别名 |
| `SUNCROW_SCAN_ENGINE_DIGEST` | 无 | 固定后的 `sha256:…` digest |
| `SUNCROW_SCAN_ALLOW_UNPINNED` | 无 | 固定时被设为 `0` |
| `COMPOSE_PROFILES` | 无 | 含 `scan` 时启用扫描节点；本地固定时还要含 `registry` |
| `SUNCROW_VERSION` / `SUNCROW_REVISION` | 脚本每次写入 | 构建标识；节点 `version` 需与 `SUNCROW_VERSION` 一致 |

## 脚本最后一步

`ssh -o BatchMode=yes <HostAlias> "cd <RemotePath> && docker compose ps --format '{{.Service}} {{.Status}}'"` 打印容器状态，成功时输出 `deploy verified by remote panel health and scan-node checks`。
