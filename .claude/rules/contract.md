---
paths:
  - "contracts/**"
  - "server/internal/api/gen/**"
  - "packages/api-client/src/generated/**"
---

# The API contract and its generated trees

- **`contracts/openapi.yaml` is the only place the API is defined.** Two trees are generated from
  it, committed, and never hand-edited: `server/internal/api/gen/` and
  `packages/api-client/src/generated/`.
- **Change an endpoint by editing the contract, running `make generate`, and committing the contract
  and both regenerated trees together.** A spec change is never split from its generated output,
  and generated output is never committed without the spec change that produced it.
- **`make generate` needs `npm ci` to have run first** — the TypeScript generator is a workspace
  devDependency, not something the script installs.
- **Every new operation, schema, property and response carries a description.** That prose is the
  API reference every generated client inherits.
- **A contract change is never server-only or frontend-only.** The TypeScript client regenerates
  with the Go server types, so an issue that needs one is a full `/next-issue` run, not a
  `/next-server-issue` or `/next-frontend-issue` one.
- **Generated trees are never reviewed, tested or documented as code.** Findings against them are
  findings against the contract; a hand-edit to one is a blocking review finding.
