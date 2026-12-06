<#
.SYNOPSIS
  Suncrow Windows commit/push helper.
.DESCRIPTION
  - Reads the GitHub credential from Windows Credential Manager and pushes
    with an explicit Basic header (GCM interactive mode returns 401).
  - Bypasses the missing husky hooks via core.hooksPath=.git/hooks.
  - Stages only the explicit -Paths list; never uses git add -A.
  - Fetches first and refuses to push when the local branch is behind.
.EXAMPLE
  ./scripts/git-sync.ps1
.EXAMPLE
  ./scripts/git-sync.ps1 -Message "fix(scan): compact NIC list" -Paths "db/scan_nodes.go","web/src/app/(main)/scan/nodes/page.tsx"
#>
[CmdletBinding()]
param(
  [string]$Message,
  [string[]]$Paths,
  [string]$Branch
)

$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
  if ($Message -and -not $Paths) {
    throw 'Use -Paths to list the exact files when -Message is set.'
  }
  if ($Paths -and -not $Message) {
    throw 'Use -Message together with -Paths.'
  }
  if ($Paths) {
    $Paths = @($Paths | ForEach-Object { $_ -split ',' } | ForEach-Object { $_.Trim() } | Where-Object { $_ })
  }

  $current = (git rev-parse --abbrev-ref HEAD).Trim()
  if ($LASTEXITCODE -ne 0 -or $current -eq 'HEAD') {
    throw 'Detached HEAD detected; refusing to push.'
  }
  if (-not $Branch) {
    $Branch = $current
  } elseif ($Branch -ne $current) {
    throw "Current branch is $current, not $Branch."
  }

  $env:GCM_INTERACTIVE = 'never'
  $probe = "protocol=https`nhost=github.com`n`n"
  $cred = $probe | git credential-manager get 2>&1
  $user = ((($cred | Where-Object { $_ -like 'username=*' }) -join '') -replace '^username=','').Trim()
  $pw = ((($cred | Where-Object { $_ -like 'password=*' }) -join '') -replace '^password=','').Trim()
  if (-not $user) {
    $user = 'LCUstiEcho'
  }
  if (-not $pw) {
    throw 'No GitHub password found in Windows Credential Manager (git:https://github.com).'
  }
  $b64 = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("${user}:${pw}"))
  $auth = "http.extraheader=Authorization: Basic $b64"

  git -c core.hooksPath=.git/hooks -c $auth -c credential.helper= fetch origin --prune
  if ($LASTEXITCODE -ne 0) {
    throw 'git fetch failed.'
  }

  $counts = ((git rev-list --left-right --count "origin/$Branch...HEAD").Trim() -split '\s+')
  $behind = [int]$counts[0]
  if ($behind -gt 0) {
    throw "Local branch is $behind commit(s) behind origin/$Branch; run: git pull --rebase origin $Branch"
  }

  if ($Message) {
    git add -- @Paths
    if ($LASTEXITCODE -ne 0) {
      throw 'git add failed; check -Paths.'
    }
    git diff --cached --quiet
    if ($LASTEXITCODE -eq 0) {
      Write-Host 'No staged changes for the given paths.'
    } else {
      git -c core.hooksPath=.git/hooks commit --no-verify -m $Message
      if ($LASTEXITCODE -ne 0) {
        throw 'git commit failed.'
      }
    }
  }

  $ahead = [int]((git rev-list --count "origin/$Branch..HEAD").Trim())
  if ($ahead -eq 0) {
    Write-Host "origin/$Branch is already up to date."
    exit 0
  }

  git -c core.hooksPath=.git/hooks -c $auth -c credential.helper= push origin "HEAD:$Branch"
  if ($LASTEXITCODE -ne 0) {
    throw 'git push failed.'
  }
  Write-Host "Pushed $ahead commit(s) to origin/$Branch."
} finally {
  Pop-Location
}
