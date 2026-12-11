<#
.SYNOPSIS
  Build the Go 1.20 tunnel-only compatibility agent.
.DESCRIPTION
  Requires a Go 1.20 toolchain. If the current Go is 1.21+, GOTOOLCHAIN can
  download go1.20.14 automatically. Override the binary with
  $env:SUNCROW_LEGACY_GO (for example, C:\Go1.20\bin\go.exe).
.EXAMPLE
  ./scripts/build-legacy-agent.ps1
#>
[CmdletBinding()]
param(
  [string]$Targets = 'windows/amd64,linux/amd64',
  [string]$Output = 'dist',
  [string]$Version = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
  $go = if ($env:SUNCROW_LEGACY_GO) { $env:SUNCROW_LEGACY_GO } else { 'go' }
  $toolchain = if ($env:SUNCROW_LEGACY_TOOLCHAIN) { $env:SUNCROW_LEGACY_TOOLCHAIN } else { 'go1.20.14' }
  if (-not $Version) {
    $Version = (git describe --tags --always --dirty 2>$null)
    if (-not $Version) { $Version = 'dev' }
  }
  $outDir = Join-Path $root $Output
  New-Item -ItemType Directory -Force -Path $outDir | Out-Null

  foreach ($target in ($Targets -split ',')) {
    $target = $target.Trim()
    if (-not $target) { continue }
    $parts = $target -split '/'
    $goos = $parts[0]
    $goarch = $parts[1]
    $pkg = "suncrow-legacy-$goos-$goarch"
    $bin = 'suncrow-runner-legacy'
    if ($goos -eq 'windows') { $bin += '.exe' }
    $pkgDir = Join-Path $outDir $pkg
    New-Item -ItemType Directory -Force -Path $pkgDir | Out-Null
    $binary = Join-Path $pkgDir $bin

    Write-Host "building $pkg ($Version) with $toolchain"
    Push-Location (Join-Path $root 'legacy\agent')
    try {
      $env:GOTOOLCHAIN = $toolchain
      $env:GOOS = $goos
      $env:GOARCH = $goarch
      $env:CGO_ENABLED = '0'
      & $go build -trimpath -ldflags "-s -w -X main.version=$Version" -o $binary .
      if ($LASTEXITCODE -ne 0) { throw "go build failed for $target" }
    } finally {
      Pop-Location
      Remove-Item Env:GOTOOLCHAIN,Env:GOOS,Env:GOARCH,Env:CGO_ENABLED -ErrorAction SilentlyContinue
    }

    $readme = @"
Suncrow compatibility proxy agent ($Version)

Channel: legacy (Go 1.20, tunnel-only)
Supported: Windows Server 2008 R2 SP1+ x64 (incl. Core), Windows 7 SP1+.

This build has no Docker/worker execution and no pivot listener. It speaks the
same suncrow-link/1 protocol and enforces the panel-issued egress scope.
"@
    Set-Content -LiteralPath (Join-Path $pkgDir 'README.txt') -Value $readme -Encoding utf8
    $zip = Join-Path $outDir "$pkg.zip"
    if (Test-Path $zip) { Remove-Item -LiteralPath $zip -Force }
    Compress-Archive -Path $pkgDir -DestinationPath $zip -CompressionLevel Optimal
  }
} finally {
  Pop-Location
}
