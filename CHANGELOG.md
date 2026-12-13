# Changelog

All notable changes to Suncrow are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed

- Renamed the Go module, binaries, command directories, environment variables, Compose services,
  container images, database defaults, operator account and documentation from the imported
  upstream namespace to Suncrow.
- Replaced the project mark, favicon and interface branding with the Suncrow identity.

### Added

- Optional Microsoft Entra ID OIDC SSO with PKCE, single-tenant issuer/JWKS/nonce validation,
  explicit user-identity binding in User management, one-time login-code exchange, and OIDC
  audit records. Local break-glass login and JIT-disabled account provisioning remain the default.
- Suncrow attribution, provenance and independent-maintenance documentation.
- Tunnel-only Go 1.20 compatibility agent for Windows Server 2008 R2 SP1 / 2012 R2,
  with separate release artifacts and CI coverage.
- Read-only MCP server at `POST /api/mcp/server` with eleven asset, scan and finding tools,
  secret redaction, response limits and per-call audit events.
- Durable asset-ingest hooks (`0099_asset_ingest_hooks.sql`): asynchronous webhook delivery,
  asset-type/company filters, HMAC signing, SSRF guards, retries and delivery history.
- Signed collection-plugin distribution (`0100_collection_plugin_registry.sql`): administrator
  configured HTTPS registries, Ed25519 index/entry signatures, quarantine and review, install,
  single-active-version rollback, digest/version/slug revocations, and SSRF-aware registry fetches.
- HTTP edge fingerprinting: httpx response headers and fingerprintx metadata now identify
  CDN/WAF providers, browser challenges and provider-managed anycast edges. Results are exposed
  as filterable `edge:*`, `waf*` and `anycast-likely` tags plus `extra.edge` evidence.
- Native subdomain-takeover evidence: DNS enrichment now stores the observed CNAME chain,
  hosting-provider fingerprint and NXDOMAIN/NODATA candidate state under `assets.extra.takeover`,
  with `takeover-candidate` filter tags. DNS evidence remains a review candidate, never a
  confirmed takeover finding.

## [0.1.0]

### Added

- Initial independent Suncrow import.
