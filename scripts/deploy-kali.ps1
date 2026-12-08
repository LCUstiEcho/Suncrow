<#
.SYNOPSIS
  Sync the Kali deployment to origin/main and rebuild the suncrow container.
.DESCRIPTION
  - Refuses to discard tracked local changes on the Kali host unless -Force.
  - Preserves untracked files such as .scan-engine-digest.
  - Resets Kali to origin/<Branch>, rebuilds suncrow and restarts it.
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

$scanNodeRunning = "$(ssh -o BatchMode=yes $HostAlias "cd $RemotePath && docker compose ps --format '{{.Service}} {{.State}}' | grep -q '^suncrow-scan-node running$' && echo yes || true")".Trim()

ssh -o BatchMode=yes $HostAlias "cd $RemotePath && git fetch origin $Branch && git reset --hard origin/$Branch && docker compose build suncrow && docker compose up -d --no-deps suncrow"
if ($LASTEXITCODE -ne 0) {
  throw 'Kali deploy failed'
}
if ($scanNodeRunning -eq 'yes') {
  ssh -o BatchMode=yes $HostAlias "cd $RemotePath && docker compose --profile scan build suncrow-scan-node && docker compose --profile scan up -d --no-deps suncrow-scan-node"
  if ($LASTEXITCODE -ne 0) {
    throw 'Kali scan-node deploy failed'
  }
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
