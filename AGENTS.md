# 仓库协作约定

## Git 提交与推送（Windows 本机）

本仓库在 Windows 上 `core.hooksPath=web/.husky/_`，但该目录没有生成钩子，
`git commit` / `git push` 会报 `cannot spawn web/.husky/_/pre-commit`
（或 `prepare-commit-msg` / `pre-push`）。用下面的方式绕过缺失钩子：

- 提交：`git -c core.hooksPath=.git/hooks commit --no-verify -m "..."`。
- 只暂存明确路径，不要 `git add -A`（工作区有大量 CRLF 噪音）。

推送凭据存放在 Windows 凭据管理器 `git:https://github.com`，用户名
`LCUstiEcho`。直接 push 时 GCM 交互会拿到 401；改用显式 Basic 头：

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
- 部署：Kali 上 `git fetch origin && git reset --hard origin/main`，然后
  `docker compose build suncrow && docker compose up -d --no-deps suncrow`。
  保留未跟踪的 `.scan-engine-digest`。
