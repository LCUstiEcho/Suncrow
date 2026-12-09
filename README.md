<p align="center">
  <picture>
    <source srcset="web/public/logo.svg" type="image/svg+xml">
    <img src="web/public/logo.png" alt="Suncrow" width="132" height="132">
  </picture>
</p>

<h1 align="center">Suncrow</h1>

<p align="center">
  <strong>Autonomous offensive security that keeps its receipts.</strong>
</p>

<p align="center">
  Self-hosted attack-surface intelligence and AI-driven penetration testing.<br>
  A planner explores, workers run real tools, and every finding stays bound to the assets and
  traffic that prove it.
</p>

<p align="center">
  <img alt="Version" src="https://img.shields.io/badge/version-0.1.0--dev-06b6d4?style=flat-square">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-0284c7?style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/LCUstiEcho/Suncrow/ci.yml?branch=main&style=flat-square"></a>
  <img alt="Go 1.26.11" src="https://img.shields.io/badge/Go-1.26.11-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="Status: early development" src="https://img.shields.io/badge/status-early%20development-f59e0b?style=flat-square">
</p>

<p align="center">
  <a href="#installation">Quick start</a> ·
  <a href="INSTALL.md">Install guide</a> ·
  <a href="#architecture">How it works</a> ·
  <a href="#configuration">Configuration</a> ·
  <a href="#security">Security</a>
</p>

<p align="center">
  <a href="README.md"><strong>English</strong></a> | <a href="README.zh-CN.md">简体中文</a>
</p>

Suncrow is an independent, open-source platform for authorized security testing. It combines an
AI planner/worker runtime, an evidence-backed findings workflow, a Docker execution boundary and a
single PostgreSQL source of truth behind one web console.

> **Status: early development.** The current tree provides the agent runtime, console, evidence
> model, container execution stack and a native scan plane (jobs, schedules, distributed nodes and
> AI scan tools), including egress-aware nodes, offline alerts, job-to-job asset diffs, service
> history and company drill-downs. FOFA asset-source search/import, httpx screenshots and the
> external scan-result import API are implemented; control-plane HA remains a roadmap item.
> Do not treat this README as a claim that every capability described below is finished.

## The name

**Suncrow** joins *sun* and *crow*, a nod to 金乌, the solar crow of Chinese myth. The sun stands for
the objective and the proof: clarity, exposure and one source of truth. The crow stands for the
operator: watchful, adaptive and stronger as a flock. The mark carries the same idea — four birds
circling one solar core.

## Why Suncrow

- **Evidence over guesses.** Findings are tied to captured traffic, responses or command output.
- **One source of truth.** Assets, tasks, observations and findings converge in PostgreSQL.
- **Autonomy with brakes.** Scope checks, approval gates, budgets, kill switches and sandbox
  isolation stay in front of autonomous actions.
- **One product surface.** The console, API, authentication layer and execution runtime share the
  same Suncrow identity and configuration model.
- **Open by default.** Suncrow is licensed under AGPL-3.0 and remains inspectable end to end.

## Current capabilities

- AI planning and worker execution with Anthropic or OpenAI-compatible model providers.
- Provider presets with one-screen key setup, live Chat and Agent-tool probes, and persisted
  balance / usage cards, including rolling 5-hour, weekly and monthly windows where the vendor
  exposes them. Quotas refresh every five minutes while the page is visible; chat and tool tests
  are manual.
- Quota-aware failover skips profiles with a fresh, explicitly exhausted quota until their
  reported reset time.
- Interactive tasks, agent sessions, findings, evidence and operator review workflows.
- Target scope enforcement, approval gates, run budgets and task isolation controls.
- Docker-backed execution through `suncrow-runner`, per-task workers and an egress proxy.
- Outbound proxy-agent enrollment over an mTLS link: Linux and Windows Server 2016+
  single-file agents, one-time tokens, approval, heartbeat, Windows service install and
  lifecycle audit. The tunnel data plane (HTTP CONNECT / SOCKS5) is the next slice, not
  part of this enrollment foundation.
- Traffic capture, replay and request/response evidence for provable findings.
- Recon and testing tooling packaged with the runtime, including common ProjectDiscovery tools,
  `ffuf`, `dalfox`, `sqlmap` and BBOT.
- A PostgreSQL-backed asset and findings workspace exposed through a Next.js console.
- Asset metadata enrichment: DNS records for domains and URL hosts plus HTTP status, title and
  content length; HTTP probes run under the linked task's target scope. Missing DNS/HTTP data is
  completed automatically in the background, with per-lane status and a manual retry in the asset
  drawer.
- Native scan jobs, cron schedules, isolated scan-engine images and local/remote scan nodes, plus
  scan-result ingestion for external scanners.

## Web UI

The sidebar is ordered from work → objects → automation → tools → infrastructure → settings:

- **Functions**: Overview, Chat, Tasks, Findings
- **Assets**: Assets, Companies
- **Scan**: Jobs, Schedules, Nodes, Workflows
- **Runtime**: Workspace, Browser, Traffic, Tool Execution, LLM Recording
- **Internal proxy**: Proxy nodes, Network coverage
- **System**: Model, Agent, MCP, Skill, Tools, Interception, Message center, Approval Records,
  User management, Login audit, System logs, System settings

The overview page lives at `/overview`; the old `/dashboard` path redirects there. Outbound
notifications and the inbound chat bot now share **Message center** (`/system/notify`), split into
channels, chat bot, delivery records and global settings tabs.

![Suncrow overview](screenshots/overview.png)

*Overview: cross-object status, scan plane, assets and token usage.*

![Message center](screenshots/message-center.png)

*Message center: channels, chat bot, delivery records and global settings.*

## Themes

Suncrow ships 11 theme presets, each with light and dark token sets. Switch them from
**Preferences → Theme Preset** at the bottom of the sidebar; the header button cycles light, dark
and system. Presets only change colours, surfaces, radii and chart colours — never routes, data or
permissions. The choice is stored in a cookie and applied before first paint.

| Theme | `theme_preset` | Character |
| --- | --- | --- |
| Suncrow Mono | `default` | Neutral black, white and grey; the default palette. |
| Suncrow Aurora | `suncrow-aurora` | Dark surfaces with bright teal accents and a neon glow. |
| Suncrow Citrus | `suncrow-citrus` | Orange accent with a lighter, friendlier tone. |
| Suncrow Cyan | `suncrow-cyan` | Cool cyan accent on neutral light or dark surfaces. |
| Suncrow Dawn | `suncrow-dawn` | Rose and peach morning light over warm ivory surfaces. |
| Suncrow Dusk | `suncrow-dusk` | Indigo and violet twilight with a soft periwinkle glow. |
| Suncrow Ember | `suncrow-ember` | Burnt clay and ember orange over grounded stone surfaces. |
| Suncrow Gold | `suncrow-gold` | Warm copper and gold palette that matches the burnished mark. |
| Suncrow Iris | `suncrow-iris` | Soft violet accents and rounded surfaces. |
| Suncrow Jade | `suncrow-jade` | Calm tea-green and pine tones with a cool mineral edge. |
| Suncrow Signal | `suncrow-signal` | High-contrast red-orange accents and hard edges. |

Light and dark comparisons for every preset, captured from the same page and demo data:

<details>
<summary><strong>Suncrow Mono</strong> · neutral</summary>

![Suncrow Mono light and dark comparison](screenshots/themes/default.png)

</details>

<details>
<summary><strong>Suncrow Aurora</strong> · teal glow</summary>

![Suncrow Aurora light and dark comparison](screenshots/themes/suncrow-aurora.png)

</details>

<details>
<summary><strong>Suncrow Citrus</strong> · light orange</summary>

![Suncrow Citrus light and dark comparison](screenshots/themes/suncrow-citrus.png)

</details>

<details>
<summary><strong>Suncrow Cyan</strong> · cool cyan</summary>

![Suncrow Cyan light and dark comparison](screenshots/themes/suncrow-cyan.png)

</details>

<details>
<summary><strong>Suncrow Dawn</strong> · morning rose</summary>

![Suncrow Dawn light and dark comparison](screenshots/themes/suncrow-dawn.png)

</details>

<details>
<summary><strong>Suncrow Dusk</strong> · indigo twilight</summary>

![Suncrow Dusk light and dark comparison](screenshots/themes/suncrow-dusk.png)

</details>

<details>
<summary><strong>Suncrow Ember</strong> · burnt clay</summary>

![Suncrow Ember light and dark comparison](screenshots/themes/suncrow-ember.png)

</details>

<details>
<summary><strong>Suncrow Gold</strong> · warm copper</summary>

![Suncrow Gold light and dark comparison](screenshots/themes/suncrow-gold.png)

</details>

<details>
<summary><strong>Suncrow Iris</strong> · soft violet</summary>

![Suncrow Iris light and dark comparison](screenshots/themes/suncrow-iris.png)

</details>

<details>
<summary><strong>Suncrow Jade</strong> · tea green</summary>

![Suncrow Jade light and dark comparison](screenshots/themes/suncrow-jade.png)

</details>

<details>
<summary><strong>Suncrow Signal</strong> · high contrast</summary>

![Suncrow Signal light and dark comparison](screenshots/themes/suncrow-signal.png)

</details>

## Architecture

| Component | Responsibility |
| --- | --- |
| `cmd/suncrow` | Control plane, API, authentication, orchestration and web UI host |
| `cmd/suncrow-runner` | Docker execution broker and outbound proxy agent |
| Worker container | Per-task command execution under resource and network limits |
| Egress proxy | Scope-aware outbound traffic enforcement and audit capture |
| `web/` | Next.js operator console |
| PostgreSQL 16 | Persistent source of truth for tasks, assets, evidence and findings |

The default Compose stack publishes the console on port `8787`, the recording proxy on `8788`,
and the proxy-agent enrollment/link listener on `8443`. Override the host side with
`SUNCROW_PUBLISH_PORT`, `SUNCROW_PROXY_PUBLISH_PORT` and `SUNCROW_AGENT_PUBLISH_PORT` in
`.env`; the container-side ports stay `8787`, `8788` and `8443`. Set `SUNCROW_AGENT_URL` to the
URL agents actually reach (for example `https://suncrow.hq.example:8443`) before generating an
install command. The runner API listens on `8789` inside the Compose network and is not published
to the host.

## Requirements

### Docker deployment

- Docker Engine 24+ or Docker Desktop
- Docker Compose v2
- Docker buildx
- 4 GiB RAM plus swap recommended for the first image build; 2 GiB hosts may OOM while the
  frontend, Go and scan-engine images build alongside an active browser or scan task
- Host ports `8787` and `8788` (or whatever you set in `SUNCROW_PUBLISH_PORT` and
  `SUNCROW_PROXY_PUBLISH_PORT`)
- An Anthropic or OpenAI-compatible API key for AI exploration; it can be added after first login

### Local build

- Go `1.26.11`
- Node.js `22`
- PostgreSQL 16
- A C toolchain only if your platform requires it for a dependency

The Compose stack starts PostgreSQL for you. A standalone binary or local development checkout
needs an existing PostgreSQL database.

## Installation

### Option 1: Docker Compose

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
cp .env.example .env
```

Set at least these values in `.env`:

```dotenv
POSTGRES_PASSWORD=replace-with-a-strong-password
SUNCROW_RUNNER_TOKEN=replace-with-openssl-rand-hex-32
```

Then start the stack:

```bash
docker compose up -d --build
```

Open <http://localhost:8787>. On the first visit, retrieve the one-time setup token:

```bash
docker compose logs suncrow | grep "Setup token"
```

### Option 2: one-click script

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
./install.sh
```

Choose the all-Docker path when prompted. The script creates `.env`, starts the stack and prints
the console URL. It also downloads the keyless DB-IP Lite country database and offers to build
the optional local scan node.

### Script flows

| Script | Purpose | Key behavior |
| --- | --- | --- |
| `./install.sh` | First install | Checks Docker, Compose v2, buildx and the socket; creates `.env`; prepares the scan node and records its opt-in in `COMPOSE_PROFILES`; downloads GeoIP; builds and starts; waits for `/api/health`. A failed scan-node build or start only warns and keeps the panel available. |
| `./update.sh` | Upgrade while keeping data | Optional `git pull --ff-only`; rebuilds panel, runner, worker, proxy and an enabled scan node; on hosts below 4 GiB it stops the panel/scan node first and restores them on failure; recreates the scan node and waits for its heartbeat and build version. |
| `./reinstall.sh` | Full reset | Backs up by default, requires `RESET`, removes the Compose stack, `pgdata`, `.env`, `data/`, `keys/` and scan work directories, then runs `install.sh` again. |
| `./scripts/deploy-kali.ps1` | Remote Kali deploy | Checks tracked changes, syncs `origin/main`, stops services on low-memory hosts, rebuilds images, recreates the scan node and verifies its heartbeat/version, then waits for `/api/health` HTTP 200. |

The scan-node choice is stored as `COMPOSE_PROFILES=scan` in `.env`. Keep it when
customizing the deployment: without it, removing the node container makes the next
install/update treat the node as disabled, and an `up --remove-orphans` can delete an
existing node by mistake.

### Option 3: local development

Install Go, Node.js and PostgreSQL 16, create the database, then configure the connection with
`SUNCROW_PG_*` variables or [`config.example.json`](config.example.json).

```bash
cp .env.example .env
./dev.sh
```

`dev.sh` starts the backend on `:8787`, the traffic proxy on `:8788` and the frontend development
server on `:5173`. Local development runs the executor without the production isolation boundary,
so use the Docker deployment for untrusted or realistic testing.

### Option 4: single binary

Build the backend with the exported frontend embedded:

```bash
./build.sh
./start.sh
```

Release targets and packaging options are documented in [`build.sh`](build.sh) and
[`INSTALL.md`](INSTALL.md).

### Prebuilt images

GHCR images are not published yet. Until the first release workflow runs,
`docker-compose.ghcr.yml` and `docker pull ghcr.io/lcustiecho/suncrow` will fail. Use the checkout
build above.

## Configuration

All application settings use the `SUNCROW_*` namespace. The most important variables are:

| Variable | Purpose |
| --- | --- |
| `SUNCROW_BIND_ADDR` | Console bind address; default `0.0.0.0` (LAN reachable; use `127.0.0.1` for host-only) |
| `SUNCROW_RUNNER_TOKEN` | Shared secret between the control plane and runner |
| `POSTGRES_PASSWORD` | PostgreSQL password used by the Compose stack |
| `POSTGRES_USER` / `POSTGRES_DB` | PostgreSQL identity and database name; default `suncrow` |
| `SUNCROW_SECRET_KEY` | Optional key for encrypted secrets; generated under `keys/` when empty |
| `SUNCROW_SANDBOX` | `required` by default; `off` is an explicit degraded mode |
| `SUNCROW_GEOIP_DB` | Optional MaxMind-compatible MMDB; otherwise `<data>/geoip` is auto-detected and DB-IP Lite is downloaded/updated weekly |
| `SUNCROW_ASSET_AUTO_ENRICH` | Background DNS/HTTP completion for assets; on by default, `0` disables it (manual Enrich still works) |
| `SUNCROW_NOISE_PROFILE` | Target-request pacing: `off`, `quiet`, `balanced` or `aggressive`; Compose defaults to `balanced` |
| `SUNCROW_TARGET_USER_AGENT` | Contact User-Agent used by non-`off` profiles; defaults to the Suncrow assessment label |
| `SUNCROW_LLM_PROVIDER` | Optional default model provider |
| `SUNCROW_LLM_TRUST_FAKE_IP` | Set to `1` only behind Clash/Mihomo fake-IP DNS; allows HTTPS hostnames resolving to `198.18.0.0/15` |
| `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` | Optional model credentials; can also be set in the UI |

See [`.env.example`](.env.example) for the complete list and [`INSTALL.md`](INSTALL.md) for
deployment details. `SUNCROW_LLM_TRUST_FAKE_IP` does not allow IP-literal endpoints or plain
HTTP. Leave it unset when the server does not use a transparent fake-IP proxy.

### LLM providers

Configure model profiles in **System → Model**. Select a provider, paste its key and use
**Test agent & add**; the probe proves a tool call, its result and model continuation, then records
both Chat and Tools status. Fixed hosted presets keep the rest of the form out of the way unless
you open advanced settings. Configured cards show the last Chat and Agent-tool tests, remaining
balance and any 5-hour, weekly or monthly usage windows the provider exposes. Quotas refresh every
five minutes while the page is visible; chat and tool tests remain manual. Pool routing skips a
profile with a fresh, explicitly exhausted quota until its reported reset time.

See [`docs/llm-providers.md`](docs/llm-providers.md) for the provider matrix, API contract,
OpenCode Go setup and troubleshooting.

## Docker Desktop on Windows and macOS

Docker Desktop bind mounts can fail the isolation self-test. Layer the desktop override:

```bash
docker compose -f docker-compose.yml -f docker-compose.desktop.yml up -d --build
```

Use the same `-f` pair for later commands. If you already have `keys/` and `data/`, migrate them to
the named volumes before switching; see [`INSTALL.md`](INSTALL.md#docker-desktop-on-windows-and-macos).

## Access from another machine

The console binds to `0.0.0.0` by default, so other machines on the LAN can reach
`http://<host-ip>:8787`. To keep it host-only, set the loopback address in `.env`:

```dotenv
SUNCROW_BIND_ADDR=127.0.0.1
```

```bash
docker compose up -d suncrow
```

When exposed to the LAN, restrict access with a firewall or reverse proxy. The setup token protects the first-run
claim, not the console afterward.

## Backups

Back up PostgreSQL, `./data` and `./keys` before upgrades or destructive changes:

```bash
./scripts/backup.sh
```

Use `--with-data` when you also need the task and runtime data. Losing `keys/` makes encrypted
secrets in the database unrecoverable.

## Reinstall / reset

To return an installation to a clean state:

```bash
./reinstall.sh
```

The script backs up the database, `data/`, `.env` and `keys/` under `backups/reinstall-*`, asks you to type
`RESET`, then removes the Compose containers, networks, the PostgreSQL `pgdata` volume, `data/`,
`keys/`, `.env`, `scan-work/` and the other runtime state. It finally runs `./install.sh` again.
Source files, `skills/`, `backups/` and the Docker image cache are kept.

Useful options:

```bash
./reinstall.sh --dry-run         # show what would be removed
./reinstall.sh --no-backup       # skip the automatic backup
./reinstall.sh --no-install      # reset only
./reinstall.sh --purge-external  # also remove custom roots outside the checkout
./reinstall.sh --yes             # non-interactive; use install defaults
```

This is irreversible. Keep the generated database, data and `suncrow-secrets-*.tar.gz` backups
when the old instance may still be needed.

## Security

- Use Suncrow only against systems you own or are explicitly authorized to test.
- Keep the console private; do not expose it directly to the public internet.
- Treat the setup token, `SUNCROW_RUNNER_TOKEN`, database password and model keys as secrets.
- Keep the Docker sandbox and egress policy enabled for untrusted targets.
- Review findings and captured evidence before reporting or acting on them.
- Report vulnerabilities privately as described in [`SECURITY.md`](SECURITY.md).

## Project layout

```text
cmd/                 Go entry points
agent/               Planner, worker and evidence workflow
server/              HTTP API, orchestration and authentication
sandbox/             Docker isolation and egress enforcement
db/                  PostgreSQL schema and stores
web/                 Next.js operator console
docs/                Design, operations and security documentation
skills/              Built-in agent skills
```

## Documentation

- [Installation and troubleshooting](INSTALL.md)
- [Architecture notes](docs/ARCHITECTURE.md)
- [AI execution guardrails and hardening baseline](docs/ai-guardrails.zh-CN.md)
- [Security policy](SECURITY.md)
- [Contributing](CONTRIBUTING.md)
- [Project provenance and maintenance policy](docs/UPSTREAM.md)
- [Changelog](CHANGELOG.md)

## License and attribution

Suncrow is released under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See
[`LICENSE`](LICENSE).

Suncrow is derived from an AGPL-3.0 upstream project. Copyright attribution and the exact upstream
baseline are recorded in [`NOTICE`](NOTICE). Suncrow is independently maintained and is not
endorsed by or affiliated with the upstream maintainers.

Suncrow is an offensive-security tool. Use it only within an agreed scope and rules of engagement.
