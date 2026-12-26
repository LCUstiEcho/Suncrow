# Changelog

All notable changes to Suncrow are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [0.1.3] - 2026-12-26

### Added

- **Guardrail tuning and approval insight:** per-rule risk levels with an overview and filters,
  automatic approval insights and rule-tuning view, safe repeat approval with long TTL options,
  policy versioning, rule simulator and guardrail report, regression samples with candidate
  diffs, and runtime brakes with pending limits.
- **Risk verification and AI review:** controlled verification and POC validation queues with
  company authorization flow, AI review suggestions with calibration, match-strength triage,
  stale-match history, CVSS/EPSS severity display with KEV score backfill, `risk-matcher-v4`
  with structured NVD version ranges and boolean rules, and automatic external collection-gap
  convergence through a durable coordinator (5-second quiet window, 60-second maximum wait,
  leases, retries and periodic catch-up).
- **Finding cases and severity control:** parent-child issue aggregation, rule and composite
  suggestions, retest digests, reconciliation and member paging; batch issue actions, issue
  asset tree, timeline, relation graph, report templates, version diff and issue export; plus
  audited `set_finding_severity` with reason, compare-and-set semantics and write validation.
- **Agent permissions and tooling:** per-agent MCP tool allowlists, explicit
  `trusted_external` classification under sandbox, tool-scope metadata and task-run binding
  warnings, unified agent enabled/stop switch, skill attachments staged into sandbox run
  directories, goal-decomposer routing through ToolResolve with a code allowlist, select-all
  for MCP, skills and tools, gated `add_company_scope` (dry run, approval and audit), and
  chat-spawned tasks that record the sender as initiator.
- **Worker vision tools:** Worker-only `inspect_image` and `solve_captcha` behind a verified
  vision profile with bounded text results, Python verification libraries in the worker
  image, and clearer vision-check button states.
- **Scan plane improvements:** scan profiles exposed to agents, raw response bodies captured
  for fingerprint matching, node placement policies in maintenance workflows, remote node
  renaming, full-coverage workflows with passive URL downstream wiring, hardware-derived node
  concurrency from the engine envelope, actual-node placement balancing and superseded lease
  recycling.
- **Asset and company workflows:** root-domain facet for subdomain, service and endpoint
  tabs; company JSON export; unified background asset exports with polished filenames and
  workbooks; export history clearing; company asset export shortcut; auto-generated company
  authorization references and unified authorization actions.
- **OffSec review skills:** review skills for privileged access, backup resilience, NAC, MDM,
  PKI, Git platforms, VoIP, remote desktop, VPN, network devices, service mesh, virtualization,
  Kubernetes, OAuth, gateways, UEFI, realtime, cloud networking, registries, runtimes, and
  client, API, middleware, GraphQL, DNS, database, serverless and wireless security postures,
  bringing the bundled library to 71 skills.
- **Interface and localization:** unified KPI cards, page headers and responsive tables;
  paginated task findings; collapsible coverage gaps and grouped test scopes; and updated
  locale coverage including the guardrail optimization UI.

### Changed

- Scan-node concurrency defaults now derive from reported hardware and the engine envelope,
  with the built-in local node reserving half of its cores and memory for the panel,
  PostgreSQL and Docker daemon.
- Refreshed the bilingual README with current screenshots, expanded capability highlights and
  an explicit comparison against the ARTEX baseline (`8f2fd63`), and completed environment
  examples for task subnet pools and control-plane HA.

### Fixed

- Fixed risk calendar matching quality and bounded reads, paginated the risk queue with
  server-side paging, and batched read-only verification and POC validation scan jobs per
  asset.
- Fixed stuck scan jobs, superseded node leases, node startup control-plane fallback and the
  risk-verification queue deadline.
- Hardened finding-case suggestion identity, rule auto-accept and composite severity, and
  skipped global finding-case backfill on partial migration schemas.
- Fixed dashboard and issue views: finding ID display, severity column overlap, filter bar
  typography, issue stat cards, aligned task findings tables and scrollable tab lists.
- Fixed chat message echo and composer padding, filter clearing, table pagination and scroll
  containers, sidebar count badge legibility, back-button consistency and detail header
  dividers.
- Fixed PostgreSQL test isolation for split environments, gofmt/lint regressions and stale
  test payloads.
- Fixed asset merge coverage for the priority shadow score tables, coalesced external
  collection-gap refresh requests (restarting the quiet window per new request and fixing
  failure bookkeeping), and declared the worker vision tools as target-free for the target
  gate.

### Security

- Upgraded `golang.org/x/image` to v0.45.0 to address GO-2026-6222 (excessive memory
  allocation during VP8L decoding, reachable from `vision.Normalize` via `image.DecodeConfig`).
- L5 access approvals now require `ApprovePolicy`; unassigned asset-gap views are gated to
  operators; `delete_assets_by_host` requires a dry-run token and mandatory approval.
- Coverage-off is honored in final tool lists and prompts, chats without sandbox context are
  not offered sandbox-only exec tools, finding traffic evidence fails closed without caller
  task scope, and MCP connect errors are redacted and capped before persistence.

## [0.1.2] - 2026-12-20

### Added

- **Company decision and risk operations:** company decision summaries, risk composition,
  collection-gap queues with snooze/reopen actions, risk triage with independent evidence and
  human disposition, finding conversion, priority-ranking feedback, audit history and change
  event notifications.
- **Asset snapshots and change review:** frozen company asset snapshots, aggregate and
  entity-level snapshot diffs, relation context and evidence review, cross-plane relationships,
  freshness filters, ownership suggestions, archive lifecycle and background export jobs.
- **Asset governance at plane scale:** saved views, scalable facet filtering, batch ownership
  changes and tagging, CSV/JSON/XLSX export, field provenance and correction, duplicate preview
  and audited merge, company asset growth/source-mix analytics, coverage metrics and unified
  asset query normalization across HTTP and agent tools.
- **Agent goal integrity:** goal acceptance proof gating, atomic goal completion, proof
  recomputation, effective capability verification, structured binding for goals, execution
  chains and stagnation, and fail-closed handling for empty or truncated coverage frontiers.
- **Account and SSO controls:** dual sign-in with local password backup for Entra ID SSO,
  role preview, SSO diagnostics, stricter account update and session handling, and expanded
  account audit views.
- **Risk calendar and interface refinements:** adaptive wide risk layout, identifiable risk
  asset details, unified asset-plane toolbars and filter sidebars, and refreshed company and
  asset overview presentation.

### Changed

- Unified external, intranet and cloud asset-plane interactions around consistent toolbars,
  filters, pagination and export controls, and tightened the cloud-sync and intranet filter
  presentation.
- Scoped traffic-analysis tools and passive signals to the task's approved reading domain, and
  enforced live authorization and coverage lifecycle transitions for collection scope.
- Expanded deployment configuration controls, including shared build proxy/mirror arguments
  and configurable Sliver server download sources.
- Refreshed the README and documentation index to distinguish shipped capabilities from
  design proposals, and added review documents for risk, asset-plane and company workflows.

### Fixed

- Updated all five non-English dictionaries with 192 missing keys per locale, covering the
  company detail decision summary, snapshots, risk assets, collection gaps and related
  asset-governance screens. Each shipped dictionary now validates at 6,226 entries.
- Restored finding lifecycle and host attribution consistency between related views.
- Hardened interception rules against destructive primitives, quoted or escaped SQL/JSON
  keywords and alternate HTTP `DELETE` spellings.
- Fixed repeated asset appearance and inconsistent filtering across external, intranet and
  cloud views, and closed an asset-relation visibility leak during evidence review.
- Formatted Go and Web sources for CI, organized imports, and raised the Go test timeout to
  30 minutes for serialized PostgreSQL suites so CI no longer times out at the default limit.

### Security

- Coverage and goal completion now require server-confirmed evidence claims and fail closed on
  empty or truncated frontiers.
- Traffic analysis is restricted to approved task host scope, authorization is enforced against
  live scope state, and access to relation evidence respects visibility constraints.

## [0.1.1] - 2026-12-18

### Added

- **Unified resource mentions:** structured `@` references for assets, findings and companies
  across chat, task chat, workers and side questions, with permission-filtered search, immutable
  snapshots, lifecycle and failure recovery, idempotent submission, durable worker delivery,
  legacy message migration and responsive editor styling.
- **Unified asset ingest pipeline:** single `AssetIngestService` and `asset_ingest_*` migration for
  external, intranet and cloud observations; strict company/scope authorization, idempotent
  batches, snapshot manifest/stale handling, candidates/conflicts, field claims, task references
  and redacted audit; AI `ingest_asset_observations`; intranet `ingest_scan_output`; external
  `insert_assets` compatibility adapter; batch/candidate/correction/finalize HTTP APIs and
  `asset_plane`/`network_scope_id` scan import support.
- **Scan plane contracts and read APIs:** digest-pinned scan engines, 25 versioned workflows,
  scan-node lifecycle and remote deployment, `/api/scan/jobs` read-only contracts (list/detail,
  steps, work items, observations, candidates, artifacts and diffs), scheduled jobs with timezone
  handling, content library and signed sources, and engine package deduplication.
- **Three-plane asset model:** external, intranet and cloud resource planes with unified asset
  references and `owner_scope`; six external asset types; AD, Entra ID and internal-scan source
  contracts; FOFA, Hunter, App Store, ICP, ScopeSentry, traffic and agent sources; structured
  DNS/HTTP/TLS/RDAP/ASN enrichment; favicon and company-logo handling; asset families, quality
  review, health reports, and CSV/JSON/XLSX export with selectable scope.
- **Risk intelligence:** CISA KEV, NVD and EPSS-backed risk calendar, with keyword/company filtering
  and daily risk inspection in the console.
- **Native scan plane:** on-demand and scheduled jobs; local and remote scan nodes with heartbeat,
  drain, maintenance, revocation and upgrade lifecycles; 13 digest-pinned engine adapters and 25
  built-in versioned workflows; content library and signed content sources with release quality
  gates; web fingerprints, page monitors, field-level asset diffs, candidate deduplication and
  reproducible throughput/scale benchmarks.
- **Evidence enrichment in scans:** HTTP edge fingerprinting for CDN/WAF providers, browser
  challenges and provider-managed anycast edges (`edge:*`, `waf*`, `anycast-likely` tags and
  `extra.edge` evidence), plus native subdomain-takeover candidates based on observed CNAME chains,
  hosting fingerprints and NXDOMAIN/NODATA state. DNS candidates remain review evidence, never
  confirmed findings.
- **Access plane:** WebShell connections and workspace; Sliver server and adapter deployed as
  isolated containers; provider, listener, payload, session and task views; asynchronous
  post-exploitation action ledger, approval bridge, artifacts, secret redaction and audit history;
  AI access tools constrained by task scope and initiator permissions.
- **Remote execution and internal proxy:** Docker runner, per-task worker and egress proxy;
  dedicated task-network subnet pool and cleanup; internal proxy agent enrollment, mTLS
  multiplexed link, execution preflight, TaskFS, egress reservations, live scope updates,
  reachability probes and multi-hop pivot chains.
- **Legacy agent compatibility:** tunnel-only Go 1.20 compatibility agent for Windows Server 2008
  R2 SP1 and 2012 R2, with a separate module, release artifacts and CI coverage.
- **AI runtime and integrations:** provider catalog, profiles, credential pools, health checks,
  quota-aware failover and retry policy; custom agents, skills and tools; MCP client; inbound chat
  bridges; side-question workflow; ATT&CK, CWE and WSTG knowledge bases; Ghidra sidecar
  integration.
- **Read-only MCP server:** `POST /api/mcp/server` exposes eleven asset, scan and finding tools with
  secret redaction, response limits and per-call audit events.
- **Declarative extensions:** signed collection-plugin registries with Ed25519 index/entry
  signatures, quarantine and review, single-active-version rollback, digest/version/slug
  revocations and SSRF-aware fetches; durable asset-ingest hooks with asynchronous delivery,
  asset-type/company filters, HMAC signing, SSRF guards, retries and delivery history.
- **Identity and governance:** optional Microsoft Entra ID OIDC SSO with PKCE, single-tenant
  issuer/JWKS/nonce validation, explicit user-identity binding in User management, one-time
  login-code exchange and OIDC audit records; local break-glass login and JIT-disabled
  provisioning remain the defaults. Viewer read-only role, per-user session and audit views,
  approval records, task archive/restore, and active-passive control-plane leader lock are included.
- **Interface and brand:** Suncrow mark, logo and favicons; 11 theme presets with light and
  dark token sets; six interface languages (English, 简体中文, Français, Português, Türkçe, Tiếng
  Việt); redesigned login, navigation, dialogs, filters, tables and asset export workflows.
- **Operations:** one-click install, update, reinstall and backup flows; optional GeoIP database
  handling; remote Kali deployment with build, health and heartbeat verification; Suncrow
  attribution, provenance, security and contributor documentation.

### Changed

- Renamed the Go module, binaries, command directories, environment variables, Compose services,
  container images, database defaults, operator account and documentation from the imported
  upstream namespace to Suncrow.
- Replaced the project mark, favicon and interface branding with the Suncrow identity.
- Reorganized the console around operator workflows: Functions, Assets, Scan, Access, Internal
  proxy, Runtime and System; scan jobs are split into on-demand and scheduled views, and the risk
  calendar sits in the Assets group.
- Reworked console layout, density and responsiveness: viewport-bound workspaces, aligned list and
  detail headers, in-place table scrolling, compact sidebar behavior, unified dialog/select/
  textarea styling, reusable filter controls and consistent light/dark theme tokens.
- Reworked asset overview, intranet/cloud tabs, company filter with logos, asset family views,
  export dialog and risk calendar presentation while keeping existing routes, data and
  permissions unchanged.
- Documented shipped behavior, design baselines and roadmaps separately in the bilingual
  documentation index so planned work is not mistaken for delivered functionality.

### Fixed

- Enforced fail-closed behavior when spend cannot be verified, and made LLM streaming fail over
  after a `message_start` error; major context compaction is atomic and respects the profile
  output cap.
- Rejected duplicate in-flight agent intents and tightened scope, approval and budget reporting so
  operators can see why a task is blocked or which provenance was preserved.
- Hardened Docker egress and NAT64 handling, added per-task network allocation from a dedicated
  address pool, and prevented target gates from silently widening scope.
- Improved finding and observation deduplication so repeated observations merge safely without
  losing evidence, rescoring history or lifecycle state.
- Fixed asset attribution and UI overflow issues across task, finding, scan, proxy, access and
  settings pages, including table scrolling within the viewport and consistent selected states.
- Fixed the English sidebar group labels that exposed internal translation keys
  (`Access menu`, `Proxy menu`, `Runtime menu`).

### Security

- Added AES-256-GCM encrypted secret columns, target gates and pinned dialing, scope-aware egress,
  HMAC-signed ingest hooks, Ed25519-signed collection plugins, SSRF guards, mTLS remote agents,
  append-only access action records, approval flows and private vulnerability reporting policy.

## [0.1.0]

### Added

- Initial independent Suncrow import.
