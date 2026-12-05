# Suncrow · 金乌

**Self-hosted attack-surface intelligence and AI-driven offensive security.**

Suncrow is an independent, open-source project built on the ARTEX codebase. The goal is a
single product with:

- an AI planner/worker runtime that explores, validates and records findings;
- a shared asset graph (domains, subdomains, IPs, services, endpoints);
- evidence-bound findings with captured request/response proof;
- a scan plane that can run native nodes and connect to external scanners;
- one UI, one authentication layer and one PostgreSQL source of truth.

> **Status: early development.** The current tree imports the ARTEX core as a starting point.
> Rebranding is in progress and the unified scan plane described above is a roadmap, not a
> completed feature. Do not treat this README as a claim that every capability is implemented.

## Project principles

- **Evidence over guesses.** A finding is only as strong as the traffic, response or command
  output that supports it.
- **One fact source.** Assets, scan runs, findings and AI exploration all converge in PostgreSQL.
- **Autonomy with brakes.** Scope rules, approval gates, budgets and sandbox isolation stay in
  front of every autonomous action.
- **Open by default.** Suncrow is licensed under AGPL-3.0. Improvements stay inspectable.

## Current base

Suncrow started from ARTEX commit
[`8f2fd634`](https://github.com/BaaRai/ARTEX/commit/8f2fd634be17e58995043159813642654e3c22c5).
The ARTEX history is intentionally **not** part of this repository; the `upstream` remote is kept
locally for reference and diffing. See [`NOTICE`](NOTICE) and [`docs/UPSTREAM.md`](docs/UPSTREAM.md).

## Run it

The imported backend still uses the original internal service and environment names during the
soft-rebrand phase (`artex` containers, `ARTEX_*` variables). That is deliberate: it keeps the
upstream reference usable while the product identity changes.

```bash
git clone https://github.com/LCUstiEcho/Suncrow.git
cd Suncrow
cp .env.example .env
# Set POSTGRES_PASSWORD and ARTEX_RUNNER_TOKEN in .env.
docker compose up -d --build
```

Open `http://localhost:8787`. On first run, find the setup token with:

```bash
docker compose logs artex | grep "Setup token"
```

See [`INSTALL.md`](INSTALL.md) for Docker Desktop, WSL, reverse-proxy and troubleshooting notes.

## License and attribution

Suncrow is released under the **GNU Affero General Public License v3.0 (AGPL-3.0)**; see
[`LICENSE`](LICENSE).

This project is based on [ARTEX](https://github.com/BaaRai/ARTEX), Copyright (C) Autumn-27 and
contributors, also licensed under AGPL-3.0. Suncrow is an independent project and is not endorsed
by or affiliated with the ARTEX maintainers. See [`NOTICE`](NOTICE) for the full attribution.

Suncrow is an offensive-security tool. Use it only against systems you own or are explicitly
authorized to test, within the agreed scope and rules of engagement.
