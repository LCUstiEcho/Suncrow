<p align="center">
  <picture>
    <source srcset="web/public/logo.svg" type="image/svg+xml">
    <img src="web/public/logo.png" alt="Suncrow" width="128" height="128">
  </picture>
</p>

<h1 align="center">Suncrow</h1>

<p align="center">
  <strong>Autonomous offensive security that keeps its receipts.</strong>
</p>

<p align="center">
  Self-hosted attack-surface intelligence and AI-driven penetration testing.<br>
  A planner explores, workers run real tools, and every finding stays bound to the assets,
  requests and responses that prove it.
</p>

<p align="center">
  <img alt="Version" src="https://img.shields.io/badge/version-0.1.0--dev-06b6d4?style=flat-square">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-0284c7?style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/LCUstiEcho/Suncrow/ci.yml?branch=main&style=flat-square"></a>
  <img alt="Go 1.26.11" src="https://img.shields.io/badge/Go-1.26.11-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="PostgreSQL 16" src="https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=white">
  <img alt="Status: early development" src="https://img.shields.io/badge/status-early%20development-f59e0b?style=flat-square">
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#product-tour">Product tour</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#themes">Themes</a> ·
  <a href="#operations">Operations</a> ·
  <a href="#security">Security</a>
</p>

<p align="center">
  <a href="README.md"><strong>English</strong></a> | <a href="README.zh-CN.md">简体中文</a>
</p>

![Suncrow overview](screenshots/overview.png)

Suncrow is an independent, open-source platform for authorized security testing. It combines an
AI planner/worker runtime, a PostgreSQL-backed asset and findings model, a Docker execution
boundary, a distributed scan plane and one operator console.

> **Status: early development.** The tree already implements the agent runtime, evidence workflow,
> unified assets, the native scan plane, external asset sources, screenshots/enrichment and one-click
> install/update/reinstall flows. With `SUNCROW_CONTROL_PLANE_HA=1`, background roles coordinate
> through a PostgreSQL leader lock, so a second panel can stand by without duplicating schedulers;
> active-active task runtime and a few long-tail integrations remain roadmap work. This README
> describes what is in the tree, not a promise that every adjacent idea is finished.

## Why Suncrow

- **Evidence over guesses.** A finding is not a log line. It is tied to captured traffic,
  responses, commands and the exact assets that produced it.
- **One source of truth.** Tasks, assets, observations, findings, scan results and review state
  converge in PostgreSQL instead of being scattered across tools and spreadsheets.
- **Autonomy with brakes.** Scope checks, approval gates, budgets, kill switches, sandbox
  isolation and egress policy stay in front of autonomous actions.
- **Assets with provenance.** Every record can say where it came from — manual entry, agent,
  native scan, FOFA, ScopeSentry or import — and how it relates to the rest of the estate.
- **One product surface.** Console, API, authentication, scan controller and execution runtime
  share the same identity and configuration model.

## Product tour

The console is organized around the work an operator actually does: understand exposure, decide
what to test, run it safely, review the proof and keep the asset picture current.

### Command center

The overview brings risk, scan-plane health, host resources, asset coverage and token usage into
one screen. It is a working dashboard, not a marketing landing page: every card links to the
record behind it.

### Assets that stay attributable

The asset inventory unifies recon, scans, FOFA and agent-reported data. The overview tab shows
coverage, source mix and collection health. The family view groups root domains, subdomains,
services, endpoints and related IPs, then exposes the source mix and a detail drawer for each
family.

<p align="center">
  <img src="screenshots/assets-overview.png" alt="Asset overview" width="49%">
  <img src="screenshots/assets-families.png" alt="Asset families" width="49%">
</p>

<p align="center">
  <img src="screenshots/asset-family-detail.png" alt="Asset family detail" width="72%">
</p>

Enrichment is automatic by default and now keeps structured detail instead of only summary fields:
DNS A/AAAA/CNAME/NS/MX/TXT/SOA/SRV/CAA records with TTL, X.509 certificates, the latest HTTP
headers, redirect chain, security headers and TLS state, port-level service banners with
product/version/CPE, and ASN/organization attribution from Team Cymru's DNS interface. The asset
drawer exposes it in a Collection tab, while the agent's `get_asset_context` tool returns the same
structured context together with provenance and a gaps list. Missing values are shown as gaps with
retry state, not hidden behind a dash. Historical assets that only have the old summary fields can be
queued from the asset overview with a bounded, 7-day-cooled-down backfill.
Domain assets also get RDAP/WHOIS registration facts (registrar, status, registration/expiry
events and nameservers), so the Agent sees ownership context and not only DNS records.
Root domains also discover historical subdomains and addresses through Cert Spotter certificate
transparency and HackerTarget passive DNS. Results carry separate `ct` / `passive_dns` provenance,
never send traffic to the target, and do not turn an index retrieval time into a fresh observation.

### A scan plane you can operate

Scan jobs are first-class records with stages, work items, observations, candidates and artifacts.
Workflows are versioned Stage/Step definitions, not shell scripts pasted into a text box. Schedules
create one-shot jobs at the cadence you choose, and local/remote nodes pull work with short-lived,
single-use registration tokens.

Nodes report CPU, memory, disk and NIC telemetry. Remote build drift is surfaced with a pinned-digest
upgrade flow, offline and resource-pressure alerts use the existing notification channels, and leasing
uses effective capacity so a saturated node idles instead of taking work it cannot finish.

<p align="center">
  <img src="screenshots/scan-jobs.png" alt="Scan jobs" width="49%">
  <img src="screenshots/scan-nodes.png" alt="Scan nodes" width="49%">
</p>

<p align="center">
  <img src="screenshots/scan-workflows.png" alt="Scan workflows" width="49%">
  <img src="screenshots/scan-schedules.png" alt="Scan schedules" width="49%">
</p>

The scan plane also includes web fingerprint rules and page-content monitors, so new product
signatures and visible page changes become operator-visible signals instead of silent drift.

<p align="center">
  <img src="screenshots/scan-fingerprints.png" alt="Web fingerprints" width="49%">
  <img src="screenshots/scan-page-monitors.png" alt="Page monitors" width="49%">
</p>

### Risk calendar

The scan group includes a risk calendar that merges external vulnerability intel with internal
findings by day. A background sync (every six hours) pulls the CISA KEV catalog, recent NVD CVEs
and EPSS scores, then matches CPE/product fingerprints against the asset inventory. Matches are
advisory: the calendar points to the CVE for verification and never claims exploitation. The page
shows daily intel counts, affected assets, new KEV entries and upcoming KEV remediation deadlines;
the overview carries a seven-day summary. Operators can trigger a manual sync from the calendar.

### Findings with the proof attached

Findings carry severity, status, report state, verification state, retest history and the asset
graph that anchors them. Traffic evidence can be opened next to the finding; review actions update
the same PostgreSQL record the API and console read.

![Findings](screenshots/findings.png)

### External intelligence without losing provenance

FOFA search, preview and import run on the control plane; the API key never reaches the browser or
scan containers. Queries can be saved, cached, previewed and turned into refresh plans. Import
keeps the source run and external identifiers, and explicitly does not expand the company scope
without operator confirmation.

Hunter is available as a second connector on the same preview/import pipeline. Captured proxy
traffic can also be imported into the asset inventory, and scan candidates are deduplicated across
jobs by a normalized fingerprint while every per-job observation is kept.

App Store discovery uses the keyless iTunes Search API to find and import iOS apps. Android,
mini-program and Harmony sources can use separate authorized store connectors with encrypted keys,
or be imported manually in the same tab. An ICP connector can
query a configured provider for filing numbers, backfill a company's root domains, or accept bulk
`domain,ICP,company` records when no provider is available.

<p align="center">
  <img src="screenshots/fofa-sync.png" alt="FOFA asset sync" width="49%">
  <img src="screenshots/fofa-preview.png" alt="FOFA preview" width="49%">
</p>

### Operations in the same console

Tasks and companies stay next to the assets and findings they produce. Notifications are managed
from one Message center: push channels, chat bot, delivery records and global settings.

<p align="center">
  <img src="screenshots/tasks.png" alt="Tasks" width="49%">
  <img src="screenshots/companies.png" alt="Companies" width="49%">
</p>

![Message center](screenshots/message-center.png)

## Capabilities at a glance

| Area | What is implemented |
| --- | --- |
| AI runtime | Planner/worker execution, Anthropic and OpenAI-compatible providers, provider pool, quota-aware failover, live model tests |
| Evidence | Traffic capture/replay, request/response evidence, command output, finding retest and review state |
| Assets | Unified inventory, source provenance, asset families, DNS/HTTP enrichment, favicons, screenshots, scan history, traffic-capture import |
| Scan plane | Jobs, versioned workflows, schedules, local/remote nodes, engine packs, sealed subfinder provider keys delivered per node, fingerprintx service fingerprinting, rad Chromium browser crawling, trufflehog secret scanning, 374 native + 6,842 bundled ScopeSentry web fingerprints with AGPL provenance, page monitors, job-to-job asset diffs, cross-job candidate dedup, asynchronous asset-ingest webhooks |
| External sources | FOFA config/accounts/queries/refresh plans, Hunter search/import, App Store app discovery, ICP filing backfill, preview/import, ScopeSentry sync, external scan-result ingestion |
| Integrations | Read-only MCP server (`POST /api/mcp/server`, 11 asset/scan/finding tools) and durable asset-ingest hooks with asset-type/company filters, HMAC signing, SSRF guards and retries |
| Operations | Companies and scopes, tasks, approvals, message center, users, audit logs, backups, reinstall, active-passive control-plane coordination via `GET /api/system/control-plane` |
| Deployment | Docker Compose, one-click install/update/reinstall, single binary, remote Kali deploy script |

## Quick start

### One-click install

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
./install.sh
```

The script checks Docker, Compose v2 and buildx, creates `.env`, prepares the optional local scan
node, downloads the GeoIP country database, builds the images and waits for `/api/health`.

### Docker Compose

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
cp .env.example .env
```

Set at least:

```dotenv
POSTGRES_PASSWORD=replace-with-a-strong-password
SUNCROW_RUNNER_TOKEN=replace-with-openssl-rand-hex-32
```

Then start the stack:

```bash
docker compose up -d --build
```

Open <http://localhost:8787>. On first visit, retrieve the one-time setup token:

```bash
docker compose logs suncrow | grep "Setup token"
```

The console binds to `0.0.0.0` by default for LAN access. Set `SUNCROW_BIND_ADDR=127.0.0.1` for a
host-only install.

## Architecture

```text
Browser
  │
  ▼
Next.js console ──► Go control plane ──► PostgreSQL 16
                         │
                         ├──► agent runtime ──► Docker worker ──► egress proxy
                         ├──► scan controller ──► local / remote scan nodes
                         └──► asset enrichment (DNS, HTTP, screenshots, FOFA)
```

| Component | Responsibility |
| --- | --- |
| `cmd/suncrow` | Control plane, API, authentication, orchestration and web UI host |
| `cmd/suncrow-runner` | Docker execution broker and outbound proxy agent |
| Worker container | Per-task command execution under resource and network limits |
| Egress proxy | Scope-aware outbound traffic enforcement and audit capture |
| Scan node | Pulls signed work, runs hardened engine adapters, reports observations |
| `web/` | Next.js operator console |
| PostgreSQL 16 | Persistent source of truth for tasks, assets, evidence and findings |

The default Compose stack publishes the console on `8787`, the recording proxy on `8788` and the
proxy-agent enrollment listener on `8443`. Override the host side with `SUNCROW_PUBLISH_PORT`,
`SUNCROW_PROXY_PUBLISH_PORT` and `SUNCROW_AGENT_PUBLISH_PORT`; container-side ports stay fixed.
The runner API listens on `8789` inside the Compose network and is not published to the host.

## Themes

Suncrow ships 11 presets, each with light and dark token sets. Switch them from
**Preferences → Theme Preset**; the header button cycles light, dark and system. Presets change
colour, surfaces, radii and chart colours only — never routes, data or permissions. The choice is
stored in a cookie and applied before first paint.

| Theme | `theme_preset` | Character |
| --- | --- | --- |
| Suncrow Mono | `default` | Neutral black, white and grey |
| Suncrow Aurora | `suncrow-aurora` | Teal accents with a cool glow |
| Suncrow Citrus | `suncrow-citrus` | Light orange and friendly contrast |
| Suncrow Cyan | `suncrow-cyan` | Cool cyan on neutral surfaces |
| Suncrow Dawn | `suncrow-dawn` | Rose and peach over warm ivory |
| Suncrow Dusk | `suncrow-dusk` | Indigo and violet twilight |
| Suncrow Ember | `suncrow-ember` | Burnt clay and ember orange |
| Suncrow Gold | `suncrow-gold` | Warm copper and burnished gold |
| Suncrow Iris | `suncrow-iris` | Soft violet and rounded surfaces |
| Suncrow Jade | `suncrow-jade` | Tea green and pine |
| Suncrow Signal | `suncrow-signal` | High-contrast red-orange |

<details>
<summary><strong>Open the light/dark gallery for all 11 presets</strong></summary>

<br>

**Suncrow Gold** — the palette used throughout this README

![Suncrow Gold light and dark](screenshots/themes/suncrow-gold.png)

**Suncrow Aurora**

![Suncrow Aurora light and dark](screenshots/themes/suncrow-aurora.png)

**Suncrow Dusk**

![Suncrow Dusk light and dark](screenshots/themes/suncrow-dusk.png)

**Suncrow Jade**

![Suncrow Jade light and dark](screenshots/themes/suncrow-jade.png)

**Suncrow Dawn**

![Suncrow Dawn light and dark](screenshots/themes/suncrow-dawn.png)

**Suncrow Ember**

![Suncrow Ember light and dark](screenshots/themes/suncrow-ember.png)

**Suncrow Iris**

![Suncrow Iris light and dark](screenshots/themes/suncrow-iris.png)

**Suncrow Cyan**

![Suncrow Cyan light and dark](screenshots/themes/suncrow-cyan.png)

**Suncrow Citrus**

![Suncrow Citrus light and dark](screenshots/themes/suncrow-citrus.png)

**Suncrow Signal**

![Suncrow Signal light and dark](screenshots/themes/suncrow-signal.png)

**Suncrow Mono**

![Suncrow Mono light and dark](screenshots/themes/default.png)

</details>

## Operations

### Requirements

Docker deployment:

- Docker Engine 24+ or Docker Desktop, Compose v2 and buildx
- 4 GiB RAM plus swap recommended for the first image build
- Host ports `8787` and `8788` by default
- An Anthropic or OpenAI-compatible key for AI exploration; it can be added after first login

Local build: Go `1.26.11`, Node.js `22` and PostgreSQL 16.

### Script flows

| Script | Purpose | Key behavior |
| --- | --- | --- |
| `./install.sh` | First install | Checks Docker and buildx, creates `.env`, prepares the optional scan node, downloads GeoIP, builds and waits for `/api/health` |
| `./update.sh` | Upgrade while keeping data | Optional fast-forward pull, rebuilds services, recreates the scan node and verifies its heartbeat and build version |
| `./reinstall.sh` | Full reset | Backs up by default, requires `RESET`, removes the stack and runtime state, then runs `install.sh` |
| `./scripts/deploy-kali.ps1` | Remote Kali deploy | Verifies tracked changes and `origin/main`, rebuilds and recreates the stack and scan node, then waits for health and heartbeat |

### Configuration

All application settings use the `SUNCROW_*` namespace. The most important variables are:

| Variable | Purpose |
| --- | --- |
| `SUNCROW_BIND_ADDR` | Console bind address; default `0.0.0.0` |
| `SUNCROW_RUNNER_TOKEN` | Shared secret between control plane and runner |
| `POSTGRES_PASSWORD` | PostgreSQL password used by the Compose stack |
| `SUNCROW_SECRET_KEY` | Optional key for encrypted secrets; generated under `keys/` when empty |
| `SUNCROW_SANDBOX` | `required` by default; `off` is an explicit degraded mode |
| `SUNCROW_GEOIP_DB` | Optional MaxMind-compatible MMDB; DB-IP Lite is downloaded and updated weekly otherwise |
| `SUNCROW_ASSET_AUTO_ENRICH` | Background DNS/HTTP completion; on by default |
| `SUNCROW_DOH_RESOLVER` | Recovers real addresses over DoH when the resolver returns Clash-style fake IPs (198.18/15); defaults to `https://dns.alidns.com/resolve`, `off` disables |
| `SUNCROW_OTX_API_KEY` | Optional; enables AlienVault OTX passive DNS as an extra root-domain discovery source |
| `SUNCROW_NOISE_PROFILE` | Target-request pacing: `off`, `quiet`, `balanced` or `aggressive` |
| `SUNCROW_LLM_TRUST_FAKE_IP` | Only for Clash/Mihomo fake-IP DNS; never allows IP literals or plain HTTP |
| `SUNCROW_NVD_API_KEY` | Optional NVD API key; raises the NVD rate limit for risk-calendar syncs |
| `SUNCROW_KEV_FEED_URL` | Override the CISA KEV feed URL (default: CISA's public JSON feed) |
| `SUNCROW_NVD_FEED_URL` | Override the NVD CVE API base URL |
| `SUNCROW_EPSS_FEED_URL` | Override the FIRST EPSS API base URL |
| `SUNCROW_INGEST_HOOK_ALLOW_LOCAL` | Allow asset-ingest webhooks to reach loopback collectors; off by default, link-local/metadata addresses stay blocked |
| `SUNCROW_COLLECTOR_REGISTRY_ALLOW_LOCAL` | Allow signed collector-registry sources on loopback for local testing; off by default, link-local/metadata addresses stay blocked |

See [`.env.example`](.env.example) for the full list and [`INSTALL.md`](INSTALL.md) for deployment
details.

### Backup and reset

```bash
./scripts/backup.sh          # PostgreSQL, ./data and ./keys
./scripts/backup.sh --with-data
./reinstall.sh               # backs up, asks for RESET, then reinstalls
```

Losing `keys/` makes encrypted secrets in the database unrecoverable.

## Security

- Use Suncrow only against systems you own or are explicitly authorized to test.
- Keep the console private; do not expose it directly to the public internet.
- Treat setup tokens, `SUNCROW_RUNNER_TOKEN`, database passwords and model keys as secrets.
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
- [AI execution guardrails](docs/ai-guardrails.zh-CN.md)
- [Read-only MCP server](docs/mcp-server.zh-CN.md)
- [Asset ingest hooks](docs/asset-ingest-hooks.zh-CN.md)
- [Asset resource planes design](docs/asset-resource-planes-design.zh-CN.md) (Chinese, includes HTML preview)
- [Scan plane roadmap](docs/scan-plane-roadmap.zh-CN.md)
- [Scan content quality gates](docs/scan-content-quality.zh-CN.md)
- [Security policy](SECURITY.md)
- [Contributing](CONTRIBUTING.md)
- [Project provenance](docs/UPSTREAM.md)
- [Changelog](CHANGELOG.md)

## License and attribution

Suncrow is released under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See
[`LICENSE`](LICENSE). Copyright attribution and the exact upstream baseline are recorded in
[`NOTICE`](NOTICE). Suncrow is independently maintained and is not endorsed by or affiliated with
the upstream maintainers.

Suncrow is an offensive-security tool. Use it only within an agreed scope and rules of engagement.
