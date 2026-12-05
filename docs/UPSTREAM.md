# Upstream relationship

Suncrow is an independent project derived from ARTEX. The current source tree was imported from
ARTEX commit:

```
8f2fd634be17e58995043159813642654e3c22c5
```

The ARTEX commit history is **not** included in this repository. Suncrow's own history starts from
the initial import, which keeps the repository small and the project identity independent.

## Local upstream remote

The development checkout keeps a read-only reference remote:

```bash
git remote add upstream https://github.com/BaaRai/ARTEX.git
git fetch upstream main
```

Use it to inspect or diff upstream changes:

```bash
git diff upstream/main --stat
git diff upstream/main -- path/to/file
```

## Sync policy

- Do not merge `upstream/main` into Suncrow: the histories are unrelated by design.
- If an upstream fix is needed, apply the change manually on a branch, keep the original copyright
  notice, and record the upstream commit in the commit message.
- User-facing branding is Suncrow. Internal identifiers that are expensive to rename
  (`ARTEX_*` environment variables, the `artex` compose services, the Go module path, the
  single-operator account name and database defaults) are retained during the soft-rebrand phase.
  They can be renamed later behind compatibility aliases.

## License

Both the imported code and Suncrow are AGPL-3.0. Preserve `LICENSE`, `NOTICE` and any copyright
headers when distributing or providing the software over a network.
