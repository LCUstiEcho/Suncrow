# Bundled wordlist sources

Suncrow keeps a small curated starter pack in this directory and downloads the
larger balanced packs during the `Dockerfile.scan-engine` build. Every downloaded
artifact is pinned to a commit and verified with SHA-256.

## SecLists

- Upstream: https://github.com/danielmiessler/SecLists
- Pinned commit: `d5bda8ae2d59ef644dec34d6da5e76f78d62f807`
- License: MIT, copyright (c) 2018 Daniel Miessler
- License copy: `LICENSE.SecLists-MIT.txt`

| Image path | Upstream path | Lines | SHA-256 |
|---|---|---:|---|
| `/opt/suncrow/wordlists/subdomains-top20k.txt` | `Discovery/DNS/subdomains-top1million-20000.txt` | 20,000 | `685fad386d19c3b7ecbcd18645606bc5c47a3b2339fa3d79f44c46bd9e79c1ef` |
| `/opt/suncrow/wordlists/directories-raft-small.txt` | `Discovery/Web-Content/raft-small-directories.txt` | 20,115 | `06e1ac7b390c17eb9e0da416d0599c785a1541813daa95b01c676bc92d55185f` |

The scan node exposes these as the `balanced` wordlist profile. The `small`
profile remains the default so a routine scan does not accidentally become a
20,000-path or 20,000-label brute-force run.
