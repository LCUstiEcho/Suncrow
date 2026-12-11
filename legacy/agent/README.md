# Suncrow legacy agent

Go 1.20 tunnel-only agent for Windows Server 2008 R2 SP1 / 2012 R2 (Windows
6.1/6.3) and other hosts that cannot run the modern module. Go 1.21 dropped
support for those Windows versions, and the main module also uses newer
standard-library APIs, so this directory is a separate module.

It carries copies of:

- `link/` — the `suncrow-link/1` wire protocol and pinned-TLS upgrade client.
- `egress/` — the task scope policy plus HTTP CONNECT / SOCKS5 stream handling.

`link/compat_test.go` fails when the upstream `link` package changes without a
matching update here. Keep both copies identical (whitespace is normalized).

## Build

```bash
./scripts/build-legacy-agent.sh          # windows/amd64 + linux/amd64
SUNCROW_LEGACY_TARGETS=windows/amd64 ./scripts/build-legacy-agent.sh
```

The script defaults to `GOTOOLCHAIN=go1.20.14`. Outputs land in
`dist/suncrow-legacy-<os>-<arch>.zip`.

## Scope

Supported: `enroll`, `link`, `install-service`, `uninstall-service`, `version`.
Not supported: worker execution, TaskFS, Docker/Kubernetes backends, pivot
listeners, and remote runner HTTP. The panel rejects a legacy node with
`execution_mode=worker`; enroll rejects non-legacy channels.
