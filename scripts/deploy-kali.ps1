<#
.SYNOPSIS
  Sync the Kali deployment to origin/main and rebuild the local images.
.DESCRIPTION
  - Refuses to discard tracked local changes on the Kali host unless -Force.
  - Preserves untracked files such as .scan-engine-digest.
  - Resets Kali to origin/<Branch>, rebuilds the panel, runner and task images.
  - Rebuilds and restarts an installed scan node, whether running or stopped.
  - On hosts under 4 GiB RAM, stops the panel/node during the build.
  - Verifies the container is running and /overview returns HTTP 200.
.EXAMPLE
  ./scripts/deploy-kali.ps1
.EXAMPLE
  ./scripts/deploy-kali.ps1 -Force
#>
[CmdletBinding()]
param(
  [string]$HostAlias = 'kali',
  [string]$RemotePath = '~/Projects/Suncrow',
  [string]$Branch = 'main',
  [switch]$Force
)

$ErrorActionPreference = 'Stop'

$dirty = ssh -o BatchMode=yes $HostAlias "cd $RemotePath && git status --porcelain=v1 --untracked-files=no"
if ($LASTEXITCODE -ne 0) {
  throw "ssh $HostAlias failed"
}
if ($dirty -and -not $Force) {
  throw "Kali has tracked changes; commit or stash them, or rerun with -Force.`n$dirty"
}

$remoteDeploy = @'
set -euo pipefail
case "$REMOTE_PATH" in
  "~/"*) cd "$HOME/${REMOTE_PATH:2}" ;;
  *) cd "$REMOTE_PATH" ;;
esac
git fetch origin "$BRANCH"
git reset --hard "origin/$BRANCH"

# Stamp the commit that is about to be built. docker-compose.yml forwards
# SUNCROW_VERSION/SUNCROW_REVISION from .env into the image, so without this the
# panel keeps reporting whatever version install.sh or update.sh wrote last.
set_env(){
  key="$1"
  value="$2"
  tmp="$(mktemp .env.XXXXXX)"
  awk -v k="$key" -v v="$value" '
    $0 ~ "^" k "=" { print k "=" v; found=1; next }
    { print }
    END { if (!found) print k "=" v }
  ' .env > "$tmp"
  chmod --reference=.env "$tmp" 2>/dev/null || true
  mv "$tmp" .env
}

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  build_version="$(git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD)"
  build_revision="$(git rev-parse HEAD 2>/dev/null || true)"
  if [ -f .env ]; then
    set_env SUNCROW_VERSION "$build_version"
    if [ -n "$build_revision" ]; then
      set_env SUNCROW_REVISION "$build_revision"
    fi
    echo "build identity: ${build_version} $(printf '%.12s' "$build_revision")"
  fi
fi

scan_node=0
if docker compose --profile scan ps -a --format '{{.Service}}' 2>/dev/null | grep -qx 'suncrow-scan-node'; then
  scan_node=1
fi
if grep -Eq '^COMPOSE_PROFILES=.*scan' .env 2>/dev/null; then
  scan_node=1
fi

low_memory=0
mem_kb="$(awk '/^MemTotal:/{print $2; exit}' /proc/meminfo 2>/dev/null || true)"
case "$mem_kb" in
  ''|*[!0-9]*) mem_kb=0 ;;
esac
if [ "$mem_kb" -gt 0 ] && [ "$mem_kb" -lt 4194304 ]; then
  low_memory=1
fi

restore_on_failure(){
  status=$?
  if [ "$status" -ne 0 ]; then
    echo "deploy failed; restoring the previous containers" >&2
    docker compose up -d suncrow suncrow-runner || true
    if [ "$scan_node" -eq 1 ]; then
      docker compose --profile scan up -d --no-deps suncrow-scan-node || true
    fi
  fi
  exit "$status"
}

if [ "$low_memory" -eq 1 ]; then
  echo "low-memory host ($((mem_kb / 1024)) MiB): stopping the panel and scan node before the build"
  trap restore_on_failure EXIT
  docker compose stop suncrow || true
  if [ "$scan_node" -eq 1 ]; then
    docker compose --profile scan stop suncrow-scan-node || true
  fi
fi

docker compose build suncrow suncrow-runner
docker compose --profile build-only build suncrow-worker suncrow-egress-proxy
if [ "$scan_node" -eq 1 ]; then
  docker compose --profile scan build suncrow-scan-node
fi

docker compose up -d suncrow suncrow-runner
if [ "$scan_node" -eq 1 ]; then
  docker compose --profile scan up -d --no-deps suncrow-scan-node
  scan_ready=0
  for attempt in 1 2 3 4 5 6 7 8 9 10 11 12; do
    if docker compose --profile scan ps --format '{{.Service}} {{.State}}' | grep -q '^suncrow-scan-node running$'; then
      sleep 2
      if docker compose --profile scan ps --format '{{.Service}} {{.State}}' | grep -q '^suncrow-scan-node running$'; then
        scan_ready=1
        break
      fi
    fi
    sleep 2
  done
  if [ "$scan_ready" -ne 1 ]; then
    docker compose --profile scan logs --tail=60 suncrow-scan-node >&2 || true
    exit 1
  fi
fi
'@
$remoteDeploy = $remoteDeploy.Replace("`r`n", "`n")
$encodedDeploy = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($remoteDeploy))
ssh -o BatchMode=yes $HostAlias "echo $encodedDeploy | base64 -d | REMOTE_PATH='$RemotePath' BRANCH='$Branch' bash -s"
if ($LASTEXITCODE -ne 0) {
  throw 'Kali deploy failed'
}

ssh -o BatchMode=yes $HostAlias "cd $RemotePath && docker compose ps --format '{{.Service}} {{.Status}}'"
if ($LASTEXITCODE -ne 0) {
  throw 'Kali container status check failed'
}

$healthy = $false
for ($attempt = 1; $attempt -le 20; $attempt++) {
  $code = "$(ssh -o BatchMode=yes $HostAlias "curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8787/overview")".Trim()
  if ($LASTEXITCODE -eq 0 -and $code -eq '200') {
    $healthy = $true
    break
  }
  Start-Sleep -Seconds 2
}
if (-not $healthy) {
  throw 'Kali health check failed: /overview did not return 200'
}
Write-Host 'overview HTTP 200'
