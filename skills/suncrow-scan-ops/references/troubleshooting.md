# 排障表（deploy-kali / scan node）

来源：Suncrow 主仓 `scripts/deploy-kali.ps1` 的错误分支与 `AGENTS.md`（2026-12-22，commit `6a07e5a`）。先取证，再动手；每一步引用实际命令输出。

| 现象 / 报错 | 先查什么 | 处理 |
|:---|:---|:---|
| `ssh kali failed` | `ssh -o BatchMode=yes kali true` 的退出码 | 先修 SSH 别名/密钥；脚本与复核命令都依赖免密登录 |
| `Kali has tracked changes; commit or stash them, or rerun with -Force.` | `ssh kali "cd ~/Projects/Suncrow && git status --porcelain=v1 --untracked-files=no"` | 提交/暂存这些改动，或在用户明确同意后用 `-Force`（会丢弃它们） |
| `Kali needs at least 8 GiB free under ...` | `ssh kali "df -Pk ~/Projects/Suncrow"` | 清理构建缓存（如 `docker image prune -f && docker builder prune -af`）后重试 |
| `failed to update <KEY> in .env` | 远端磁盘是否写满、`.env` 是否可读 | 释放空间/修复权限；`set_env` 用临时文件原子替换，不会留下半截 `.env` |
| `scan engine pinning failed: ...` | `docker compose ps registry` 是否 running；`SUNCROW_SCAN_ENGINE_IMAGE` 是否为 `<registry>/<repo>:<tag>` | 先启动 registry 或修正镜像名；临时不需要固定时把 `SUNCROW_SCAN_PIN_LOCAL_REGISTRY` 设为 `0`（需用户确认） |
| `panel did not answer http://<host>:<port>/api/health` | `docker compose logs --tail=60 suncrow`；`.env` 的 `SUNCROW_BIND_ADDR` / `SUNCROW_PUBLISH_PORT`；`curl` 是否从 Kali 本机访问 | 冷启动（迁移、首次 GeoIP 加载）可能超过 1 分钟，脚本已等约 3 分钟；仍失败按日志修复后重跑 |
| `bundled Sliver server did not become healthy` | `docker compose ps -q sliver-server`；`docker inspect` 的 health；`/run/suncrow-bootstrap/default-provider.json` 是否非空；`docker compose logs --tail=60 sliver-server` | 检查 sliver-server 日志与引导产物；修复后重跑脚本 |
| `warning: no default C2 provider was found` | 是否已有 company；`c2_providers` 表中是否有该 provider | 全新安装（companies 为空）只打印 notice，属正常；已有 company 时看 `suncrow` 日志中默认 C2 provider 引导失败原因 |
| `sliver-adapter is not running` | `docker compose ps sliver-adapter` 与 `docker compose logs --tail=60 sliver-adapter` | 按日志修复后重跑 |
| `scan node online` 迟迟不出现 / 退出码失败 | `docker compose --profile scan ps`；`docker compose --profile scan logs --tail=60 suncrow-scan-node`；DB 心跳行 | 依次核对下方「扫描节点清单」 |
| 扫描节点重启后反复掉线 | `scan_nodes` 的 `last_heartbeat` 与 `version` | 心跳 `age > 90s` 视为不在线；检查节点日志、资源与版本一致性 |
| 部署失败后服务不可用 | `docker compose ps`；`docker compose logs --tail=60 suncrow` | 脚本的 `restore_on_failure` 已尝试恢复旧容器；确认恢复结果后再决定是否重试 |

## 扫描节点清单

1. **容器与 profile**：`docker compose --profile scan ps` 中 `suncrow-scan-node` 为 running；`.env` 的 `COMPOSE_PROFILES` 含 `scan`（脚本会在存在旧节点时自动回填）。
2. **工作目录权限**：`SUNCROW_SCAN_WORK_ROOT`（默认 `/var/lib/suncrow/scan-work`）需可被非特权节点用户 `65532` 写入；脚本尝试 `chown -R 65532:65532` 并 `chmod 1777`。Docker 新建的 bind mount 目录常为 `root:root`，会出现 `permission denied` 而节点仍显示 online。
3. **节点 token 文件**：`data/scan-node-token` 应为 `65532:65532`、权限 `600`。
4. **engine digest**：启用本地固定（`SUNCROW_SCAN_PIN_LOCAL_REGISTRY=1`）时检查 `SUNCROW_SCAN_ENGINE_DIGEST` 为 `sha256:<64hex>`，且 `SUNCROW_SCAN_ALLOW_UNPINNED=0`。
5. **版本一致**：DB 中节点的 `version` 应等于 `build_version`；`suncrow` 镜像内的 `SUNCROW_VERSION` 来自 `.env`。不一致时重建：`docker compose --profile scan build suncrow-scan-node` 后重启节点。
6. **心跳查询**（来自脚本）：

   ```bash
   docker compose exec -T postgres psql -U <POSTGRES_USER> -d <POSTGRES_DB> -tAc \
     "SELECT status || ' ' || COALESCE(EXTRACT(EPOCH FROM (now()-last_heartbeat))::bigint, -1) || ' ' || version FROM scan_nodes WHERE kind='local' AND deleted_at IS NULL LIMIT 1"
   ```

   期望：`online <age<=90> <build_version>`。`-1` 表示从未有心跳。

## 只读观测（可选）

若已配置 Suncrow 只读 MCP：`suncrow_list_scan_jobs`、`suncrow_get_scan_job`、`suncrow_get_scan_diff` 可查看作业进度、步骤、观测与差异；它们不替代 `docker compose ps` / `/api/health` / DB 心跳这三项部署验收。
