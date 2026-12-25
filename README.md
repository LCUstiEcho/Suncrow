<p align="center">
  <picture>
    <source srcset="docs/assets/readme-hero-scope.webp" type="image/webp">
    <img src="docs/assets/readme-hero-scope.png" alt="Suncrow — evidence-backed autonomous pentesting, from external surface to intranet and cloud." width="1280">
  </picture>
</p>

<h1 align="center">Suncrow</h1>

<p align="center">
  <strong>Evidence-backed autonomous pentesting, from external surface to intranet and cloud.</strong>
</p>

<p align="center">
  Self-hosted attack-surface intelligence, AI-driven testing, a native scan plane, guarded access
  operations and a traceable evidence chain in one operator console.
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-0284c7?style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/LCUstiEcho/Suncrow/ci.yml?branch=main&style=flat-square"></a>
  <a href="https://github.com/LCUstiEcho/Suncrow/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/LCUstiEcho/Suncrow?style=flat-square"></a>
  <a href="https://suncrow.vercel.app"><img alt="Live demo on Vercel" src="https://img.shields.io/badge/Live%20demo-Vercel-000000?style=flat-square&logo=vercel&logoColor=white"></a>
  <img alt="Status: active development" src="https://img.shields.io/badge/status-active%20development-06b6d4?style=flat-square">
  <img alt="Go 1.26.12" src="https://img.shields.io/badge/Go-1.26.12-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="PostgreSQL 16" src="https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=white">
</p>

<p align="center">
  <a href="https://suncrow.vercel.app">Live demo</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#why-suncrow">Why Suncrow</a> ·
  <a href="#comparison">Compare</a> ·
  <a href="#highlights">Highlights</a> ·
  <a href="#product-map">Product map</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#themes">Themes</a> ·
  <a href="#contribute">Contribute</a> ·
  <a href="#security">Security</a> ·
  <a href="#disclaimer">Disclaimer</a> ·
  <a href="docs/README.md">Docs</a>
</p>

<p align="center">
  <a href="README.md"><strong>English</strong></a> | <a href="README.zh-CN.md">简体中文</a>
</p>

[![Suncrow operator overview](screenshots/v2/overview.png)](https://suncrow.vercel.app)

<p align="center"><sub>Click the screenshot to open the interactive mock demo. All demo data is synthetic.</sub></p>

Suncrow is an independently maintained, open-source platform for authorized security testing. It
keeps the whole engagement loop in one place: map the attack surface, decide what to test, run
pinned tools under explicit guardrails, keep raw request/response evidence, review findings, and
manage access actions through the same scope, approval and audit model.

<p align="center">
  <strong>3 asset planes</strong> · <strong>13 pinned scan engines</strong> · <strong>29 built-in workflows</strong> · <strong>15 read-only MCP tools</strong> · <strong>71 bundled skills</strong> · <strong>11 themes</strong> · <strong>6 languages</strong>
</p>

> [!NOTE]
> Suncrow is under active development. The AI runtime, unified three-plane asset model, risk triage
> and company decision views, native scan plane, Access plane, proxy/remote-agent stack and console
> are implemented on `main`. Broader intranet/cloud collector coverage, active-active control-plane
> coordination and some long-tail integrations remain active work. Design baselines and roadmaps
> are labeled separately in the [documentation index](docs/README.md).

> [!CAUTION]
> Suncrow is an offensive-security platform for lawful, authorized testing only. Do not use it
> against any system, account, network, cloud tenant, directory, or data without explicit
> authorization. Read [Disclaimer and prohibited use](#disclaimer) before deployment.

<a id="release-highlights"></a>

## Current highlights

These capabilities are shipped on `main`; v0.1.3 is the latest tagged release. See the
[changelog](CHANGELOG.md) and [releases](https://github.com/LCUstiEcho/Suncrow/releases) for full
delivery history, artifacts and checksums.

- **Risk intelligence becomes an operating loop.** CISA KEV, NVD and EPSS feed a risk calendar and
  triage queue where evidence grade stays separate from human disposition. `risk-matcher-v4`
  preserves NVD version bounds and AND/OR/NOT logic, compares versions structurally instead of by
  prefix, and backfills legacy NVD rules. External collection gaps now converge from committed
  facts through a durable coordinator with a 5-second quiet window, 60-second maximum wait, leases
  and retries. Intranet and cloud automatic convergence remain deferred; their existing manual
  refresh path is unchanged.
- **Three asset planes, one governed inventory.** External, intranet and cloud observations flow
  through one ingest pipeline and are joined by `asset_refs` and `owner_scope`. Saved views,
  scalable facets, tags, batch ownership, field provenance and correction, duplicate previews,
  audited merges, archive lifecycle, entry-priority scoring, company snapshots, structured diffs
  and collection-gap queues make the inventory operable after discovery.
- **Evidence-backed autonomy, end to end.** The planner/worker loop and dual graphs are reinforced
  by proof-gated goals, atomic proof writes, evidence-change recomputation, capability and
  coverage checks, finding cases, optimistic reports, retest history, scoped traffic analysis and
  list-summary queries with batch traffic counts. Worker-only `inspect_image` and `solve_captcha`
  tools use a separately verified vision profile, stay inside the task working directory or
  TaskFS, and return bounded text instead of injecting raw images into the agent transcript.
- **A native scan plane, not just ad-hoc commands.** 13 digest-pinned engines and 29 built-in
  versioned workflows cover discovery, crawling, HTTP probing, ports, services, screenshots,
  secrets, takeover and vulnerability candidates. Jobs, schedules, local/remote nodes, signed
  content sources, web fingerprints, page monitors, field-level diffs and reproducible benchmarks
  share one durable execution model.
- **Guarded access and reachability.** WebShell and Sliver C2 actions pass through scope checks,
  risk levels, approvals, an append-only action ledger, artifact handling, redaction and audit.
  Docker isolation, per-task subnet pools, scope-aware egress, mTLS proxy agents, TaskFS,
  reservations, live scope updates and multi-hop pivot chains extend that model into intranet work.
- **Agent permissions are explicit.** Per-agent Skill, MCP and tool bindings are visible and
  enforceable, with bulk select/clear controls, tool-scope metadata, per-agent MCP visibility and
  fail-closed task-context checks. Severity changes use compare-and-set semantics with a reason and
  audit trail instead of silent overwrites.
- **Built for team operations.** Entra ID OIDC with PKCE and local break-glass login, role preview,
  SSO diagnostics, read-only Viewer access, per-user sessions and audit, async export jobs,
  backups, active-passive leader lock, 11 light/dark themes and six interface languages sit in the
  same console as the testing workflow.

## The name

**Suncrow** joins *sun* and *crow*, inspired by 金乌, the solar crow of Chinese myth. The sun stands
for clarity and proof; the crow stands for watchful, adaptive operators working as a flock. The
mark carries the same idea: four birds circling one solar core.

<a id="why-suncrow"></a>

## Why Suncrow

![Suncrow operator loop: see the surface, plan testing, guard execution, capture evidence, review and deliver](docs/assets/operator-loop.png)

*One console carries an engagement from attack-surface visibility to verifiable delivery, without losing scope, approvals or evidence along the way.*

1. **Evidence first — and proof-gated autonomy.** Findings stay bound to assets, requests and
   responses, traffic captures, command output and retest history, with finding cases and bilingual
   reports. Agent goals are verified against current task evidence: the server writes proof
   atomically, recomputes it when evidence changes, reopens goals whose proof no longer holds, and
   records audited operator confirmation only for criteria that cannot be checked automatically.
2. **From risk intelligence to a disposition loop.** The risk calendar doubles as a triage queue —
   start review, complete, ignore, close or reopen — with explicit risk–asset–finding links and
   evidence grade kept separate from human status. Company pages turn risk, coverage, gaps and
   recent change into a decision summary, while structured snapshot diffs and change alerts show
   what moved.
3. **Three asset planes, one attribution and governance model.** External, intranet and cloud assets
   remain separate observation planes joined by unified `asset_refs`, `owner_scope`, one ingest
   pipeline and cross-plane exports. Entry-priority scoring, saved views, tags, batch ownership,
   field provenance, merge previews, archive lifecycle and collection-gap tasks make the inventory
   operable at scale.
4. **A scan plane operators can actually run.** Jobs, schedules, versioned workflows, local and
   remote nodes, 13 pinned engines, 29 built-in workflows, content packages, page monitors and
   field-level diffs share one durable execution model.
5. **Access actions live under the same guardrails.** WebShell and Sliver C2 actions use scope
   checks, risk levels, asynchronous approvals, an append-only action ledger, artifacts, redaction
   and audit history instead of bypassing the platform.
6. **Isolation and network control are part of the architecture.** Required Docker sandboxing,
   per-task internal networks from a dedicated IP pool, scope-aware egress, mTLS remote agents,
   TaskFS, reservations and live scope updates are not optional add-ons.
7. **Extensible without forking.** Anthropic/OpenAI-compatible provider pools, custom agents,
   71 bundled skills, custom tools, MCP client and a 15-tool read-only MCP server, signed declarative
   collector plugins and durable asset-ingest hooks share the same control plane.
8. **Built for daily operations.** Entra ID OIDC SSO with local fallback password login, role
   preview, SSO diagnostics, read-only Viewer role, per-user audit, approval records, background
   export jobs, backups and active-passive leader lock sit next to 11 light/dark themes and six
   interface languages.

<a id="comparison"></a>

## Suncrow compared with its ARTEX baseline

The upstream baseline already ships the planner/worker loop, the shared asset graph plus per-task
exploration graph, evidence-bound findings, scope and approval controls, sandboxing, an MCP client
and skills. Suncrow preserves those strengths. This table focuses on what has been added on top.

> [!NOTE]
> Baseline: ARTEX commit `8f2fd634be17e58995043159813642654e3c22c5` (5 Dec 2026), the exact import
> recorded in [`NOTICE`](NOTICE). This is a product-evolution comparison against that baseline,
> not a claim about newer ARTEX commits, unrelated forks or a security benchmark.

| Area | ARTEX baseline (`8f2fd63`) | Suncrow `main` | What this improves |
| --- | --- | --- | --- |
| **Evidence and autonomy** | Planner → workers → two graphs, evidence-bound findings, scope, budgets, approvals and sandbox. | Keeps that loop; adds atomic proof-gated goals, recomputation on evidence change, capability/coverage claim checks, finding cases, optimistic reports, scoped traffic analysis and verified Worker vision tools. | Fewer unproven findings or falsely completed goals. |
| **Assets and companies** | Shared asset graph, per-task exploration graph, company ownership and external asset sync. | Three resource planes, unified `asset_refs` / `owner_scope`, one ingest pipeline, saved views, priority scoring, provenance, audited merge, snapshots, structured diffs, coverage and collection gaps. | Inventory can scale beyond one task graph while remaining attributable. |
| **Risk operations** | No dedicated KEV/NVD/EPSS calendar, match model or triage queue in this baseline. | Risk calendar and triage queue, explicit risk–asset–finding closure, `risk-matcher-v4` with structured NVD rules, and automatic external-gap convergence. | Prioritize real exposure and prove closure instead of leaving a list unowned. |
| **Native scanning** | Agent/tool-driven scanning and ingest; no native scan-plane package. | 13 digest-pinned engines, 29 built-in workflows, jobs and schedules, local/remote nodes, signed content, fingerprints, page monitors, field diffs and benchmarks. | Repeatable coverage and scale without hand-written shell pipelines. |
| **Access and intranet reach** | Sandbox, egress controls, proxy pool and approvals; no WebShell/Sliver access plane or remote link/proxy-agent stack. | WebShell and Sliver actions behind approvals, an append-only ledger and redaction; remote proxy agents with mTLS, TaskFS, reservations and multi-hop pivots. | Post-exploitation and intranet reach reuse the same scope and audit model. |
| **Governance** | Local auth, users/permissions, approval records and chat bridge; identity-source columns exist, but there is no complete OIDC sign-in flow. | Entra ID OIDC with PKCE and local break-glass login, role preview and diagnostics, Viewer role, per-user session/audit, async export jobs and active-passive leader lock. | Team-ready access control and traceability. |
| **Interface** | Original ARTEX console, five theme presets and six locales. | Operator-first navigation, 11 light/dark presets, six locales, unified `@` mentions, saved views, responsive tables/dialogs and background jobs. | Lower operational friction; this is UX value, not a claim of extra attack primitives. |

<a id="highlights"></a>

## Engineering highlights

Suncrow is independently evolved from the ARTEX baseline recorded in [`NOTICE`](NOTICE) and
[`docs/UPSTREAM.md`](docs/UPSTREAM.md). It is not a rebrand or theme swap: the product model,
storage, execution paths, integrations and console are developed in this tree.

| Area | Shipped in current `main` |
| --- | --- |
| **Product and UX** | Suncrow identity, logo and favicons; 11 theme presets with light/dark token sets; six locales; unified `@` mentions for assets, findings and companies across chat, task chat, workers and side questions; operator-first navigation (Risk → Findings → Assets → Companies), responsive tables, dialogs, filters, saved views and background export jobs with progress, cancel, retry and download. |
| **Evidence and AI runtime** | Evidence-linked reports with finding cases, optimistic report versioning and restricted triage mode; server-verified goal acceptance with atomic proof writes and proof recomputation; capability and coverage claims re-derived from task evidence; host-scoped traffic analysis tools; `set_finding_severity` with reason, compare-and-set and audit; Worker-only `inspect_image` / `solve_captcha` through verified vision profiles; provider catalog, profiles, credential pools, health checks, quota-aware failover and retry policy; custom agents, 71 bundled skills, custom tools; MCP client and a 15-tool read-only MCP server; inbound chat bridges; human side-question workflow; ATT&CK, CWE and WSTG knowledge bases; Ghidra sidecar. |
| **Asset intelligence** | External / intranet / cloud resource planes with unified references, ownership and ingest (company/scope checks, idempotent batches, snapshots, conflicts); six external asset types; AD, Entra ID, internal-scan, FOFA, Hunter, App Store, ICP, ScopeSentry, traffic and agent sources; structured DNS/HTTP/TLS/RDAP/ASN enrichment; favicon and company-logo handling; explainable entry-priority scoring with operator feedback; relation evidence review, field provenance, merge previews and audited merges, archive lifecycle, collection-gap queue with automatic external reconciliation, company analytics, snapshots, structured diffs, change alerts and scoped CSV/JSON/XLSX exports; signed declarative collector plugins with registries, quarantine and revocation, plus durable HMAC-signed ingest hooks. |
| **Risk operations and enterprise decisions** | CISA KEV / NVD / EPSS risk calendar and triage queue with optimistic concurrency and explicit risk–asset–finding links; evidence grade kept separate from manual status; stale-match history; company decision summary for risk, coverage, gaps and change; asset-detail risk context; deduplicated change alerts; `risk-matcher-v4` preserves NVD version ranges and boolean structure and upgrades old rules; external collection-gap reconciliation uses persisted debounce state, leases, retries and periodic catch-up; finding summaries avoid long evidence columns, aggregate current-page traffic counts and keep list, counts, asset tree, exports and MCP on one facts model. |
| **Scan plane** | 13 digest-pinned engines and 29 built-in workflows (the console lists built-in, custom and auto-generated workflows together); on-demand and scheduled jobs; local/remote nodes with heartbeats, drain/maintenance/revocation and upgrades; content library, signed content sources and release quality gates; web fingerprints, page monitors, field-level diffs, candidate dedup and reproducible benchmarks. |
| **Access plane** | WebShell connections and workspace; Sliver server plus adapter as isolated containers; provider, listener, payload, session and task views; asynchronous post-exploitation action ledger, approval bridge, artifacts, secret redaction and audit; AI access tools constrained by task scope and initiator permissions. |
| **Remote execution and proxy** | Docker runner, per-task worker and egress proxy; dedicated task subnet pool, sandbox management view, container status/resource use and task-level rebuild/cleanup; internal proxy agents with one-click enrollment; mTLS link; execution preflight, TaskFS, egress reservations, live scope updates, reachability probes and multi-hop pivot chains; Go 1.20 tunnel-only agent for Windows Server 2008 R2/2012 R2. |
| **Governance and operations** | Microsoft Entra ID OIDC SSO with local fallback password login, role preview and SSO diagnostics, viewer role, per-user session and audit views; AES-256-GCM secret columns; target gate and pinned dialing; approval records; task archive/restore; active-passive control-plane leader lock; one-click install, update, reinstall, backup and GeoIP flows. |

## Product map

The console is organized around operator work, not backend packages.

| Navigation group | What is inside |
| --- | --- |
| **Functions** | Overview, Chat with unified `@` resource mentions, and Tasks. |
| **Assets** | Risk (risk calendar and triage queue), Findings with evidence and reports, Assets (external/intranet/cloud planes, families, gaps and snapshots), and Companies with decision summaries and authorization scopes. |
| **Scan** | On-demand jobs, scheduled jobs, scan nodes, config & monitoring (content library, page monitors, collector plugins, ingest hooks), and workflows. |
| **Access** | Access plane overview, WebShell workspace and C2 server/session control. |
| **Proxy** | Proxy nodes (enrollment, execution/egress roles, reachability) and network coverage. |
| **Runtime** | Workspace, traffic capture, tool execution, LLM recording and browser. |
| **System** | Model, Agent, MCP, Skill, Tools, Sandbox, Interception, Message center, Approval Records, User management, System logs and System Settings. |

## Product tour

> [!IMPORTANT]
> Every screenshot below uses synthetic demo data only — no real targets, accounts, credentials or
> business information. The tour was refreshed against the current `main` navigation in Suncrow
> Gold. Full-size light/dark comparisons for every theme are included in the
> [theme gallery](#themes).

**Core loop — plan, explore, verify and report**

<p align="center">
  <img src="screenshots/v2/tasks.png" alt="Task list with status, goal progress and findings" width="49%">
  <img src="screenshots/v2/task-graph.png" alt="Per-task exploration graph linking goals, intents, facts and findings" width="49%">
</p>

![Finding detail with severity, triage status, finding case, retest and linked evidence](screenshots/v2/finding-detail.png)

*Goals, intents, facts and findings remain inspectable in the exploration graph, while the finding
page binds status, retest history and raw evidence into one review surface.*

**Asset intelligence and company scope**

<p align="center">
  <img src="screenshots/v2/assets-overview.png" alt="Asset overview" width="49%">
  <img src="screenshots/v2/assets-families.png" alt="Asset families" width="49%">
</p>

![Asset family detail](screenshots/v2/asset-family-detail.png)

<p align="center">
  <img src="screenshots/v2/companies.png" alt="Companies and authorization scopes" width="49%">
  <img src="screenshots/v2/findings.png" alt="Cross-task findings with severity and triage state" width="49%">
</p>

<details>
<summary><strong>Scan plane: jobs, nodes, workflows, monitoring and fingerprints</strong></summary>
<br>

<p align="center">
  <img src="screenshots/v2/scan-jobs.png" alt="Scan jobs" width="49%">
  <img src="screenshots/v2/scan-nodes.png" alt="Scan nodes" width="49%">
</p>

<p align="center">
  <img src="screenshots/v2/scan-workflows.png" alt="Scan workflows" width="49%">
  <img src="screenshots/v2/scan-schedules.png" alt="Scan schedules" width="49%">
</p>

<p align="center">
  <img src="screenshots/v2/scan-fingerprints.png" alt="Web fingerprints" width="49%">
  <img src="screenshots/v2/scan-page-monitors.png" alt="Page monitors" width="49%">
</p>

</details>

<details>
<summary><strong>Agent control, MCP, asset sources and message delivery</strong></summary>
<br>

<p align="center">
  <img src="screenshots/v2/agents.png" alt="Agent list with per-agent skills, MCP servers and tool counts" width="49%">
  <img src="screenshots/v2/mcp.png" alt="Read-only Suncrow MCP server and per-agent tool visibility" width="49%">
</p>

<p align="center">
  <img src="screenshots/v2/fofa-sync.png" alt="FOFA asset sync" width="49%">
  <img src="screenshots/v2/fofa-preview.png" alt="FOFA preview" width="49%">
</p>

![Message center](screenshots/v2/message-center.png)

</details>

## Architecture

![Suncrow component architecture: operator surfaces enter the Next.js and Go control plane, backed by PostgreSQL and three isolated execution surfaces for runtime and proxy, native scanning, and governed access](docs/assets/architecture.png)

*Read the diagram from the operator edge inward: one control plane coordinates shared state and three isolated execution surfaces, while scope checks, pinned dialing, risk policy, approvals, redaction and audit stay on every path.*

The diagram is the 10,000-foot view. For the goal → finding execution flow, storage model,
package map and trust boundaries, see [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

| Component | Responsibility |
| --- | --- |
| `web/` | Next.js 16 / React 19 operator console, statically exported and embedded into the Go binary for packaged builds. |
| `cmd/suncrow`, `server/` | Go control plane: HTTP API, authentication and SSO, SSE, orchestration, approvals, background singletons and HA leader lock. |
| `db/` | PostgreSQL 16 schema, forward-only migrations, encrypted secret columns, three-plane asset stores, evidence and audit persistence. |
| `agent/`, `sandbox/`, `cmd/suncrow-runner` | Planner/worker runtime, per-task Docker worker and scope-aware egress proxy, with a dedicated task-network address pool. |
| `scan/`, `cmd/suncrow-scan-node` | Scan job/workflow scheduler, signed work leases, engine adapters, content packages, node lifecycle and artifacts. |
| `link/`, `egress/`, `agent/linkclient`, `legacy/agent` | Internal proxy enrollment, mTLS multiplexed link, TaskFS, reservations, reachability, pivot chains and the legacy tunnel-only agent. |
| `postex/`, `server/access*`, `sliver-*` | Access-plane service, WebShell transport, action ledger, approval dispatcher and Sliver server/adapter integration. |
| `traffic/`, `evidence/`, `intercept/`, `report/` | Recording/replay/rewrite proxy, evidence archive, deterministic target guardrails and finding reports. |
| `mcphttp/`, `notify/`, `scan/collector`, `scan/assetsource`, `knowledge/` | MCP client/server plumbing, notification channels, declarative collectors, external asset connectors and ATT&CK/CWE/WSTG knowledge. |

The default Compose stack publishes the console on `8787`, the recording proxy on `8788` and the
proxy-agent enrollment listener on `8443`. The runner API listens on `8789` inside the Compose
network and is not published to the host.

<a id="quick-start"></a>

## Quick start

> **Live demo:** Try the console at <https://suncrow.vercel.app>. The Vercel deployment runs in
> mock mode with synthetic data; it does not connect to a backend or contain real targets. Use the
> self-hosted installation below for a full deployment.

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

Start the stack:

```bash
docker compose up -d --build
```

The built-in local scan node is an optional `scan` Compose profile; enable it with
`docker compose --profile scan up -d --build` (the one-click installer asks and enables it
by default).

Open <http://localhost:8787>. On first visit, retrieve the one-time setup token:

```bash
docker compose logs suncrow | grep "Setup token"
```

The console binds to `0.0.0.0` by default for LAN access. Set `SUNCROW_BIND_ADDR=127.0.0.1` for a
host-only install. See [`INSTALL.md`](INSTALL.md) for Docker Desktop, rootless Podman, local build
and troubleshooting details.

## Themes

Suncrow ships 11 presets, each with light and dark token sets. Switch them from
**Preferences → Theme Preset**; the header button cycles light, dark and system. Presets change
colour and visual surfaces only, never routes, data or permissions. The choice is stored in a
cookie and applied before first paint.

| Theme | `theme_preset` | Character |
| --- | --- | --- |
| Suncrow Mono | `default` | Neutral black, white and grey |
| Suncrow Aurora | `suncrow-aurora` | Teal accents with a cool glow |
| Suncrow Citrus | `suncrow-citrus` | Tangerine over warm cream |
| Suncrow Cyan | `suncrow-cyan` | Cool cyan on neutral surfaces |
| Suncrow Dawn | `suncrow-dawn` | Rose and peach over warm ivory |
| Suncrow Dusk | `suncrow-dusk` | Indigo and violet twilight |
| Suncrow Ember | `suncrow-ember` | Burnt clay and ember orange |
| Suncrow Gold | `suncrow-gold` | Warm copper and burnished gold |
| Suncrow Iris | `suncrow-iris` | Violet with cool mint |
| Suncrow Jade | `suncrow-jade` | Tea green and pine |
| Suncrow Signal | `suncrow-signal` | Vermilion over warm charcoal |

<details>
<summary><strong>Open the light/dark gallery for all 11 presets</strong></summary>

<br>

**Suncrow Gold** — the palette used throughout this README

![Suncrow Gold light and dark](screenshots/v2/themes/suncrow-gold.png)

**Suncrow Aurora**

![Suncrow Aurora light and dark](screenshots/v2/themes/suncrow-aurora.png)

**Suncrow Dusk**

![Suncrow Dusk light and dark](screenshots/v2/themes/suncrow-dusk.png)

**Suncrow Jade**

![Suncrow Jade light and dark](screenshots/v2/themes/suncrow-jade.png)

**Suncrow Dawn**

![Suncrow Dawn light and dark](screenshots/v2/themes/suncrow-dawn.png)

**Suncrow Ember**

![Suncrow Ember light and dark](screenshots/v2/themes/suncrow-ember.png)

**Suncrow Iris**

![Suncrow Iris light and dark](screenshots/v2/themes/suncrow-iris.png)

**Suncrow Cyan**

![Suncrow Cyan light and dark](screenshots/v2/themes/suncrow-cyan.png)

**Suncrow Citrus**

![Suncrow Citrus light and dark](screenshots/v2/themes/suncrow-citrus.png)

**Suncrow Signal**

![Suncrow Signal light and dark](screenshots/v2/themes/suncrow-signal.png)

**Suncrow Mono**

![Suncrow Mono light and dark](screenshots/v2/themes/default.png)

</details>

## Operations

### Requirements

- Docker Engine 24+ or Docker Desktop, Compose v2 and buildx
- 4 GiB RAM plus swap recommended for the first image build
- Host ports `8787`, `8788` and `8443` available by default
- An Anthropic or OpenAI-compatible key for AI exploration; it can be added after first login
- Local build: Go `1.26.12`, Node.js `22` and PostgreSQL 16

### Recommended VM configuration

Suncrow is a set of Go services plus PostgreSQL; the memory-heavy parts are the first image build
and the per-task sandbox / scan-engine containers. A dedicated x86_64 Linux VM (Ubuntu 22.04+,
Debian 12 or Kali) running Docker Engine 24+ on an SSD-backed filesystem is the recommended
deployment target.

| Scenario | vCPU | Memory | Disk | Notes |
| --- | --- | --- | --- | --- |
| Evaluation / single operator | 4 | 8 GiB + 4 GiB swap | 80 GiB SSD | Built-in local scan node derives its capacity from hardware; swap absorbs the first build peak |
| Small team / production (recommended) | 8 | 16 GiB | 160 GiB SSD | Several concurrent tasks, local and remote scan nodes, risk-calendar sync and AI review |
| Heavy / multi-node | 16 | 32 GiB or more | 320 GiB SSD | Panel and PostgreSQL stay here; offload scan engines to remote nodes as task volume grows |

- **Build headroom:** the first build compiles the web console, the Go binaries and the scan toolbox.
  Below 4 GiB RAM the update and Kali deploy helpers stop the panel and scan node during the build
  and rely on swap; `install.sh` warns but keeps running.
- **Per-task cost:** the Docker sandbox caps each task worker at 2 GiB RAM and 512 PIDs, and each
  local scan engine defaults to `1g` memory / 2 CPUs. `SUNCROW_SCAN_CONCURRENCY=0` (the default)
  derives slots from the node's reported hardware and that engine envelope: remote nodes keep an
  eighth of the cores (at least one) and a quarter of memory (at least 1 GiB) for the host, while
  the built-in local node keeps half because it shares the host with the panel and PostgreSQL.
   A 4 vCPU remote node reporting about 3.8 GiB RAM gets 2 slots, while 8 vCPU / 16 GiB
   gets 7. Set a positive `SUNCROW_SCAN_CONCURRENCY` only to pin a fixed ceiling.
- **Disk:** container images are large (panel ≈ 6 GB, scan engine ≈ 1.5 GB, worker, runner, Sliver
  and PostgreSQL ≈ 1.5 GB together). Keep at least 20 GiB free for rebuilds and image updates, on
  top of `./data`, `./keys` and the PostgreSQL volume. The Kali deploy script refuses to start a
  build with less than 8 GiB free under the checkout.
- **Network:** outbound HTTPS to the LLM API, the GeoIP database and the optional NVD/KEV/EPSS feeds;
  a fixed public address is only needed for remote scan nodes and proxy agents.

### Scripts

| Script | Purpose | Key behavior |
| --- | --- | --- |
| `./install.sh` | First install | Checks Docker and buildx, creates `.env`, prepares the optional local scan node, downloads GeoIP, builds and waits for `/api/health` |
| `./update.sh` | Upgrade while keeping data | Optional fast-forward pull, rebuilds services, recreates the scan node and verifies heartbeat and build version |
| `./reinstall.sh` | Full reset | Backs up by default, requires `RESET`, removes the stack and runtime state, then runs `install.sh` |
| `./scripts/deploy-kali.ps1` | Remote Kali deployment | Verifies tracked changes and `origin/main`, rebuilds the stack and scan node, then waits for health and heartbeat |

### Configuration

Application settings use the `SUNCROW_*` namespace; the Compose stack adds the `POSTGRES_*`
database variables.

| Variable | Purpose |
| --- | --- |
| `SUNCROW_BIND_ADDR` | Console bind address; default `0.0.0.0` |
| `SUNCROW_RUNNER_TOKEN` | Shared secret between control plane and runner |
| `POSTGRES_PASSWORD` | PostgreSQL password used by the Compose stack |
| `SUNCROW_SECRET_KEY` | Optional key for encrypted secrets; generated under `keys/` when empty |
| `SUNCROW_SANDBOX` | `required` by default; `off` is an explicit degraded mode |
| `SUNCROW_ASSET_AUTO_ENRICH` | Background DNS/HTTP completion; on by default |
| `SUNCROW_TASK_SUBNET_POOL` | Dedicated IPv4 pool for per-task internal networks; default `10.200.0.0/16` |
| `SUNCROW_CONTROL_PLANE_HA` | Enables PostgreSQL leader-lock coordination for active-passive control planes |
| `SUNCROW_NOISE_PROFILE` | Target-request pacing: `off`, `quiet`, `balanced` or `aggressive` |
| `SUNCROW_GEOIP_DB` | Optional MaxMind-compatible MMDB; otherwise DB-IP Lite is downloaded weekly |

See [`.env.example`](.env.example) for the complete list and [`docs/OPS.md`](docs/OPS.md) for
production operations.

### Docker Desktop on Windows and macOS

Docker Desktop bind mounts can defeat the agent isolation self-test. Layer the named-volume desktop
overlay:

```bash
docker compose -f docker-compose.yml -f docker-compose.desktop.yml up -d --build
```

Use the same `-f` pair for logs, updates and shutdown. Docker Engine in WSL2 has the same constraint
when the checkout lives under `/mnt/c`; move the checkout to the WSL2 filesystem. Back up `./keys`
and `./data` before migrating an existing installation. See [`INSTALL.md`](INSTALL.md) for details.

<a id="backups"></a>

### Backups and reset

```bash
./scripts/backup.sh          # PostgreSQL, ./data and ./keys
./scripts/backup.sh --with-data
./reinstall.sh               # backs up, asks for RESET, then reinstalls
```

Losing `keys/` makes encrypted secrets in the database unrecoverable.

## Develop and verify

The repository includes a local verification runner mirroring CI:

```bash
./scripts/verify.sh          # fast Go, web and script checks
./scripts/verify.sh --full   # adds race tests and the static web build
```

Manual checks:

```bash
go build ./...
go test -p 1 -timeout 30m ./...

cd web
npm ci
npm run test:i18n
npx tsc --noEmit
npm run build:static
```

Database-backed Go tests use `SUNCROW_PG_DSN` and skip when it is unset. Docker, migration,
security and release packaging changes have additional CI jobs; see
[`.github/workflows/ci.yml`](.github/workflows/ci.yml) and [`CONTRIBUTING.md`](CONTRIBUTING.md).

<a id="contribute"></a>

## Contribute

**Suncrow is looking for maintainers and long-term contributors.** The project is intentionally
modular: most meaningful work can be owned end to end without touching the entire stack.

### Where help matters most

- **Intranet and cloud asset planes:** AD/Entra collection coverage, network scopes, identity and
  permission relationships, and snapshot reliability.
- **Scan content and engines:** new digest-pinned engine adapters, workflows, fingerprint packs,
  wordlists, quality gates and reproducible benchmarks.
- **Access plane:** WebShell and Sliver workflows, safe action templates, auditability, and
  additional provider adapters once real demand is clear.
- **Remote agents and proxy:** cross-platform reliability, Windows compatibility validation,
  reachability, egress enforcement, pivot chains and recovery tests.
- **AI runtime and integrations:** provider compatibility, MCP tools and clients, agent/skill
  authoring, knowledge packs, chat bridges and evaluation harnesses.
- **Frontend and accessibility:** theme polish, information density, large-table ergonomics,
  dialogs, keyboard navigation, mobile behavior and translations across all six locales.
- **Docs and reproducibility:** runnable examples, deployment recipes, sanitized screenshots,
  migration notes, troubleshooting and test infrastructure.

### What makes a great contribution

- Keep one logical change per pull request and explain the problem, behavior change and checks.
- Add or update tests when behavior changes; isolate migrations, concurrency and security changes.
- Update documentation and every supported locale for user-facing copy.
- Prefer small, reviewable improvements. For larger work, open an issue or draft PR first so the
  design can be discussed before implementation.
- Never include credentials, customer data, private target data or generated build artifacts.

Read [`CONTRIBUTING.md`](CONTRIBUTING.md) or [`CONTRIBUTING.zh-CN.md`](CONTRIBUTING.zh-CN.md) for
development setup, verification commands and review expectations. Report vulnerabilities privately
according to [`SECURITY.md`](SECURITY.md).

## Documentation

Start at the [documentation index](docs/README.md) (also available in
[简体中文](docs/README.zh-CN.md)), which separates shipped guides from design baselines and
roadmaps.

- [Installation and troubleshooting](INSTALL.md)
- [Operations guide](docs/OPS.md)
- [Architecture notes](docs/ARCHITECTURE.md)
- [AI execution guardrails](docs/ai-guardrails.zh-CN.md)
- [Asset resource planes design](docs/asset-resource-planes-design.zh-CN.md)
- [Unified asset ingest pipeline](docs/asset-ingest-pipeline-design.zh-CN.md)
- [Asset and company optimization](docs/asset-company-optimization-design.zh-CN.md)
- [Asset entry prioritization](docs/asset-entry-prioritization-design.zh-CN.md)
- [Risk / asset / company optimization](docs/risk-asset-company-review-and-optimization.zh-CN.md)
- [Risk calendar review and triage](docs/risk-calendar-review-and-optimization.zh-CN.md)
- [Findings page review](docs/findings-page-review-and-optimization.zh-CN.md)
- [Declarative collector plugins](docs/collection-plugins.zh-CN.md)
- [Read-only MCP server](docs/mcp-server.zh-CN.md)
- [Internal proxy and remote agent status](docs/remote-agent-status.md)
- [Access plane design v2](docs/c2-webshell-design-v2.zh-CN.md)
- [Scan plane roadmap](docs/scan-plane-roadmap.zh-CN.md)
- [Contributing guide](CONTRIBUTING.md)
- [Security policy](SECURITY.md)
- [Changelog](CHANGELOG.md)
- [Project provenance](docs/UPSTREAM.md)

## Project layout

```text
cmd/                 Control plane, runner, scan node, egress proxy and helper binaries
agent/               Planner, workers, tool catalog, MCP and remote-agent client
assetplane/          Intranet/cloud asset collectors and normalized models
postex/              Access-plane ledger, approvals, artifacts, WebShell and Sliver adapter
scan/                Scan contracts, engines, workflows, sources, content and ingest
server/              HTTP API, orchestration, auth/SSO, approvals and SSE
db/                  PostgreSQL schema, migrations and stores
traffic/             Recording/replay/rewrite proxy and traffic archive
sandbox/             Docker isolation and scope-aware egress enforcement
web/                 Next.js operator console
docs/                Guides, designs, roadmaps and reference material
screenshots/         Demo screenshots and theme comparisons
skills/              Built-in agent skills
```

<a id="security"></a>

## Security

- Use Suncrow only against systems you own or are explicitly authorized to test.
- Keep the console private; do not expose it directly to the public internet.
- Treat setup tokens, `SUNCROW_RUNNER_TOKEN`, database passwords, operator bundles and model keys
  as secrets.
- Keep the Docker sandbox and egress policy enabled for untrusted targets.
- Review findings, captured evidence and approval requests before reporting or acting on them.
- Report vulnerabilities privately as described in [`SECURITY.md`](SECURITY.md).

This list is a deployment and reporting summary. The full legal, operational, and prohibited-use
boundaries are described in [Disclaimer and prohibited use](#disclaimer).

## License and attribution

Suncrow is released under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See
[`LICENSE`](LICENSE). Copyright attribution and the exact upstream baseline are recorded in
[`NOTICE`](NOTICE). Suncrow is independently maintained and is not endorsed by or affiliated with
the upstream maintainers.

<a id="disclaimer"></a>

## Disclaimer and prohibited use

> [!CAUTION]
> **Suncrow is an offensive-security platform intended only for lawful, authorized security
> testing.** Possession of the software, documentation, API keys, scan results, or credentials
> does not grant permission to access, scan, or test any third-party system, account, network,
> application, cloud tenant, directory, or data. If you do not own the target or do not have
> explicit, documented authorization, do not use Suncrow against it.

### Authorized use and user responsibility

- Use Suncrow only on systems you own or are explicitly authorized to test. Obtain written
  authorization before testing where required, and strictly observe the agreed scope, time window,
  testing methods, rate limits, data-handling rules, rules of engagement, and disclosure terms.
- You are solely responsible for determining whether your deployment and actions are lawful in
  every relevant jurisdiction and comply with applicable laws, regulations, contracts, terms of
  service, industry rules, and internal policies.
- You are responsible for verifying every target, scope rule, approval, credential, asset source,
  AI-generated action, and output before execution or disclosure. Keep human review and recorded
  approvals for consequential actions.
- The project maintainers do not verify your authorization and cannot grant permission to test
  any target on your behalf.

### No warranty

- Suncrow is provided **"AS IS" and "AS AVAILABLE"**, without warranties of any kind, whether
  express, implied, statutory, or otherwise, including warranties of title, merchantability,
  fitness for a particular purpose, non-infringement, accuracy, completeness, availability,
  security, compatibility, or uninterrupted and error-free operation.
- No guarantee is made that Suncrow will detect every vulnerability, asset, misconfiguration,
  permission issue, relationship, or exposure, or that its results, fingerprints, reports, risk
  scores, AI suggestions, or third-party data are accurate, current, complete, or free of false
  positives and false negatives.
- Scanning and exploitation may cause service degradation, rate limiting, account lockouts, data
  modification or loss, unexpected third-party effects, or legal and contractual consequences.
  Test carefully in controlled environments, back up important data, start with conservative
  settings, and monitor the target and your own deployment.
- Some features depend on third-party engines, templates, wordlists, data feeds, AI providers,
  APIs, and services. Their availability, behavior, terms, licenses, and accuracy are outside the
  project's control.

### Limitation of liability

- To the maximum extent permitted by applicable law, the authors, maintainers, contributors,
  copyright holders, and distributors of Suncrow are not liable for any direct, indirect,
  incidental, special, consequential, exemplary, or punitive damages, or for any loss of profits,
  revenue, data, goodwill, business, or opportunity, arising from or related to the use, misuse,
  inability to use, performance, or reliance on Suncrow, its outputs, or third-party components.
- This includes, without limitation, claims arising from unauthorized or unlawful testing,
  unauthorized access, data disclosure or loss, service interruption, system damage, regulatory
  penalties, third-party claims, or decisions made based on automated results or AI output.
- Nothing in this disclaimer excludes or limits liability that cannot be excluded or limited under
  applicable law.

### Prohibited use

The following activities are **strictly prohibited** and are not supported or endorsed by the
project:

- Unauthorized scanning, probing, enumeration, fuzzing, exploitation, credential attacks,
  password cracking, session hijacking, privilege escalation, lateral movement, persistence,
  defense evasion, data access, exfiltration, alteration, deletion, or disruption against any
  system, network, application, device, account, cloud tenant, identity directory, or data.
- Exceeding an authorized scope, time window, testing method, rate limit, or rules of engagement;
  hiding, forging, or destroying audit logs and evidence; impersonating another person or entity;
  or using Suncrow to conceal unauthorized activity.
- Deploying access agents, proxy nodes, WebShells, C2 sessions, or other persistence mechanisms on
  systems outside the authorized scope.
- Creating, distributing, or operating malware, ransomware, botnets, phishing, spam,
  denial-of-service attacks, cryptomining, traffic interception, or any other activity that
  endangers public safety, national security, public interests, or the lawful rights of others.
- Attacking critical information infrastructure, government, financial, healthcare, energy,
  transportation, telecommunications, or other high-impact systems without full legal and written
  authorization.
- Violating privacy, data-protection, trade-secret, confidentiality, export-control, or other
  applicable laws; processing personal data, sensitive data, or state secrets without lawful
  authority; or infringing any party's intellectual property or contractual rights.
- Removing, hiding, or altering copyright, license, attribution, or `NOTICE` notices; misusing
  Suncrow's or third parties' names, logos, or trademarks; falsely claiming affiliation,
  sponsorship, or endorsement; or redistributing Suncrow in violation of `LICENSE` or third-party
  licenses.
- Using third-party APIs, data sources, models, or services—including FOFA, Hunter, App Store,
  ICP, ScopeSentry, LLM providers, GeoIP, and vulnerability data feeds—without valid
  authorization, without complying with their terms, or in a way that bypasses quotas, billing,
  access controls, or rate limits.
- Treating automated findings, screenshots, AI output, or reports as sole proof for attribution,
  accusations, legal action, or disclosure without independent human verification.
- Any other illegal, unauthorized, deceptive, or harmful purpose.

### Third-party services, content, and trademarks

- Optional integrations and bundled or downloaded content remain subject to their own licenses,
  terms of service, acceptable-use policies, and privacy policies. You are responsible for
  reviewing those terms before connecting accounts, uploading data, or using the integration.
- Suncrow is independently maintained and is not affiliated with, sponsored by, or endorsed by the
  upstream project, integration providers, tool authors, or trademark owners. All third-party
  names, logos, and brands belong to their respective owners.
- Third-party scans, templates, fingerprints, wordlists, skills, content packages, and imports
  may be incomplete, outdated, or subject to additional restrictions. Validate rights, licenses,
  and safety before use or redistribution.

### AI, automation, and sensitive data

- AI features can make mistakes, follow unintended paths, disclose data to configured providers,
  consume credits, or take unsafe actions. Do not grant access or autonomy beyond what you can
  monitor and justify. Review prompts, provider settings, tool permissions, approvals, and logs.
- Never submit real credentials, API keys, customer data, target secrets, or unredacted evidence
  to public issues, pull requests, screenshots, shared logs, or external services without lawful
  authorization and appropriate safeguards.
- Protect your deployment: keep it off the public internet, restrict access, use least privilege,
  rotate secrets and keys, maintain backups, and review security advisories in
  [`SECURITY.md`](SECURITY.md).

### License relationship and legal notice

- This disclaimer describes operational and legal boundaries for using the project; it does not
  replace or modify the **GNU Affero General Public License v3.0 (AGPL-3.0)** or any third-party
  license. If there is a conflict between this document and an applicable license or mandatory
  law, the license and applicable law control.
- Nothing in this document is legal advice. Consult qualified legal counsel for your jurisdiction,
  authorization, data handling, and compliance obligations before deploying or using Suncrow.
