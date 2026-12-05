# Contributing to Suncrow

Suncrow welcomes focused bug reports, documentation fixes, tests and implementation changes.
Search the existing issues and pull requests before opening a new one.

Do not report security vulnerabilities in a public issue. Follow
[SECURITY.md](SECURITY.md#reporting-a-vulnerability) instead.

## Issues

- Describe one problem or proposal per issue.
- Include the Suncrow version or commit, the deployment method, what you ran and what you expected.
- Remove setup tokens, passwords, API keys, target data and other sensitive material.
- For UI problems, include a sanitized screenshot and the browser version when useful.

## Pull requests

- Keep one logical change per pull request. Split storage, API, UI and security changes when they
  can be reviewed independently.
- State the problem, the behavior change and the checks you ran.
- Add or update tests when behavior changes. Keep database migrations, concurrency changes and
  security-sensitive code isolated so they can be reviewed carefully.
- Update documentation and every supported locale when changing user-facing text.
- Do not include credentials, customer data, private target data or generated build artifacts.

## Verification

Use the checks that match the area you changed:

```bash
gofmt -l .
go build ./...
go test ./... -run '^$'
```

```bash
cd web
npm run test:i18n
npx tsc --noEmit
npm run build
```

Database-backed tests require a PostgreSQL instance and the environment documented by the test.
Docker changes should also pass `docker compose config` with a valid `.env`.

## Docker image pins

The Dockerfiles and Compose files use readable tags followed by digests. When refreshing a pin,
run `docker buildx imagetools inspect <image>:<tag>`, use the top-level index digest, and confirm
that the index includes the supported architectures. Record the old and new digests in the pull
request.

## Provider support

Any OpenAI- or Anthropic-compatible endpoint should work through a model profile. Provider
convenience belongs in a neutral preset, documentation recipe or profile import, not in a vendor
logo, promotional code, hard-coded endpoint or vendor-specific environment variable.

## License

By contributing, you agree that your contribution is licensed under AGPL-3.0. Preserve
[`LICENSE`](LICENSE), [`NOTICE`](NOTICE) and existing copyright headers.
