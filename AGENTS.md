# 仓库协作约定

## Git 提交与推送（Windows 本机）

优先使用一键脚本，它已封装下面的全部细节（fetch、落后检查、明确路径暂存、
缺失钩子绕过、GCM 凭据推送）：

```powershell
# 只推送已有提交
./scripts/git-sync.ps1

# 按明确路径提交并推送
./scripts/git-sync.ps1 -Message "fix(scan): ..." `
  -Paths "db/scan_nodes.go","web/src/app/(main)/scan/nodes/page.tsx"
```

脚本不会打印密码，也不会使用 `git add -A`；工作区的 CRLF 警告是
`core.autocrlf=true` 的正常提示，不是真实改动。

等价手工命令（脚本不可用时）：

- 提交：`git -c core.hooksPath=.git/hooks commit --no-verify -m "..."`。
- 推送凭据在 Windows 凭据管理器 `git:https://github.com`，用户名
  `LCUstiEcho`；直接 push 会因 GCM 交互拿到 401，需显式 Basic 头：

```powershell
$env:GCM_INTERACTIVE="never"
$inp = "protocol=https`nhost=github.com`n`n"
$out = $inp | git credential-manager get 2>&1
$pw = ((($out | Where-Object { $_ -like 'password=*' }) -join '') -replace '^password=','').Trim()
$b64 = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("LCUstiEcho:$pw"))
git -c core.hooksPath=.git/hooks -c "http.extraheader=Authorization: Basic $b64" -c credential.helper= push origin main
```

不要打印或提交 `$pw`。MCP GitHub 工具是只读集成（`push_files` 返回 403），
不要依赖它推送。

## 验证

- 前端：`cd web; npx tsc --noEmit`、`npx biome check <files>`、
  `$env:NEXT_EXPORT="1"; npx next build`。
- 本机没有 Go 工具链：把改动的 Go 文件 scp 到 Kali（`~/Projects/Suncrow`）再
  执行 `gofmt` / `go build ./db ./server ./cmd/...`。PG 测试使用 Kali 的
  postgres 容器和临时库；测试前先 stash Kali 工作区里与本轮无关的未提交改动。
- 部署：优先运行 `./scripts/deploy-kali.ps1`（Kali 有已跟踪的未提交改动时默认
  拒绝覆盖，需显式 `-Force`；未跟踪的 `.scan-engine-digest` 会被保留）。脚本
  会同步 `origin/main`、重建并重启 `suncrow`，最后检查容器与 `/overview`。
  等价手工命令：`git fetch origin && git reset --hard origin/main`，然后
  `docker compose build suncrow && docker compose up -d --no-deps suncrow`。
