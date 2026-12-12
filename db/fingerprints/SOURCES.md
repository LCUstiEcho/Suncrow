# Bundled fingerprint data sources

## ScopeSentry fingerprint pack

- Upstream: <https://github.com/Autumn-27/ScopeSentry>
- Upstream commit: `d770b7a137ec2de15816fea4bd561f49cf486db2`
- Upstream file: `internal/constants/assets/fingerprint`
- Upstream SHA-256: `40c6f03d54fd11356a0c95e6105853ce32bb87a5a4286634d77b2acc2865b25f`
- Rules in upstream export: 6,843
- Rules in this pack: 6,842 (1 rule has only a generic three-letter `lua` header)
- Generated file: `db/fingerprints/scopesentry_fingerprints.json.gz`
- Pack revision: `r2` (bump when conversion/filter rules change)
- Generated payload SHA-256: `a79a2a0d249e80263975549b90e51b0bd365f563ddefcab86dbb63175ec449dd`
- Generator: `scripts/import-scopesentry-fingerprints.py`

The generator parses each rule's YAML into a bounded expression tree and
removes only over-broad single-condition leftovers (for example `server`,
`index`, `login` and a bare `lua`). Short Chinese title strings are preserved;
it does not rewrite product logic.

### License

ScopeSentry states that all branches are AGPL-3.0 with additional terms:

1. Commercial use requires a separate commercial license.
2. Companies, organizations and for-profit entities must obtain a commercial
   license before using, distributing or modifying the software.
3. Individuals and non-profit organizations may use it under AGPL-3.0.
4. Commercial licensing contact: rainy-autumn@outlook.com.

The full AGPL-3.0 text is in the repository root `LICENSE`. The bundled pack is
distributed under the same AGPL-3.0 terms and keeps the upstream attribution and
source URL in every database row (`source`, `source_url`, `license`, `package`,
`package_version`).

### Regenerating

```bash
git clone https://github.com/Autumn-27/ScopeSentry /tmp/ScopeSentry
git -C /tmp/ScopeSentry checkout d770b7a137ec2de15816fea4bd561f49cf486db2
python scripts/import-scopesentry-fingerprints.py \
  /tmp/ScopeSentry/internal/constants/assets/fingerprint \
  db/fingerprints/scopesentry_fingerprints.json.gz \
  --commit d770b7a137ec2de15816fea4bd561f49cf486db2
```
