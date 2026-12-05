# Project provenance

Suncrow is independently maintained. Its Git history starts with the initial Suncrow import and
does not include the upstream project's commit history.

Copyright attribution and the exact upstream baseline are recorded in [`NOTICE`](../NOTICE).
Preserve that file, `LICENSE` and any copyright headers when distributing Suncrow or providing it
over a network.

`NOTICE` is the only project file that retains the upstream product name. Do not reintroduce
upstream branding, module paths, service names, environment-variable prefixes or account defaults
elsewhere in the repository.

## Maintenance policy

- Do not merge the upstream reference remote into Suncrow; the histories are unrelated by design.
- Apply upstream fixes manually so each change can be reviewed against Suncrow's architecture.
- Record the upstream commit in the commit message when an upstream fix is carried over.
- Product names, module paths, binaries, environment variables, database defaults and container
  identities are owned by Suncrow and are not compatibility aliases for the upstream project.
