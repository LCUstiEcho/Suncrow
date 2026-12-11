#!/usr/bin/env bash
# Build the tunnel-only compatibility agent with Go 1.20, the last toolchain
# that supports Windows Server 2008 R2 SP1 and 2012 R2.
#
#   ./scripts/build-legacy-agent.sh
#   SUNCROW_LEGACY_TARGETS="windows/amd64" ./scripts/build-legacy-agent.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

toolchain="${SUNCROW_LEGACY_GO:-go1.20.14}"
version="${SUNCROW_BUILD_VERSION:-}"
if [[ -z "$version" ]]; then
  version="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
fi
out="${SUNCROW_LEGACY_OUT:-dist}"
targets="${SUNCROW_LEGACY_TARGETS:-windows/amd64 linux/amd64}"

mkdir -p "$out"
for target in $targets; do
  goos="${target%%/*}"
  goarch="${target##*/}"
  pkg="suncrow-legacy-${goos}-${goarch}"
  bin="suncrow-runner-legacy"
  if [[ "$goos" == "windows" ]]; then
    bin="${bin}.exe"
  fi
  mkdir -p "$out/$pkg"
  echo "building $pkg ($version) with $toolchain"
  (
    cd legacy/agent
    GOTOOLCHAIN="$toolchain" GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
      go build -trimpath \
      -ldflags "-s -w -X main.version=${version}" \
      -o "$root/$out/$pkg/$bin" .
  )
  cp LICENSE "$out/$pkg/" 2>/dev/null || true
  cat >"$out/$pkg/README.txt" <<EOF
Suncrow compatibility proxy agent (${version})

Channel: legacy (Go 1.20, tunnel-only)
Supported: Windows Server 2008 R2 SP1+ x64 (incl. Core), Windows 7 SP1+,
           and Linux x86-64 with glibc 2.17+.

Install:
  Windows: .\\${bin} enroll ... --execution-mode tunnel --build-channel legacy --run=false
           .\\${bin} install-service --data-dir C:\\ProgramData\\Suncrow\\agent
           sc.exe start SuncrowAgent
  Linux:   sudo ./${bin} enroll ... --execution-mode tunnel --build-channel legacy

This build has no Docker/worker execution and no pivot listener. It speaks the
same suncrow-link/1 protocol and enforces the panel-issued egress scope.
EOF
  (
    cd "$out"
    rm -f "$pkg.zip"
    zip -qr "$pkg.zip" "$pkg"
  )
done
