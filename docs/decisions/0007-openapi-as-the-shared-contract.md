# 0007. OpenAPI is the contract shared across all clients

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full. Follows from
[0003](0003-write-the-server-in-go.md) and
[0004](0004-react-pwa-instead-of-native-ios.md).
Corrected 2026-08-18 for
[#37](https://github.com/juthoff/Media-Player-archive/issues/37): the decision stands,
but statements of fact in it do not — see **Corrections** at the end.
Extended by [0031](0031-serve-the-web-client-outside-the-contract.md), which
keeps the embedded web client's static files out of the contract.

## Context

The server is Go, the client is TypeScript, and a Swift client is a plausible
future addition. Those three cannot share source code. What they can share is
the shape of the API — endpoint paths, request and response types, error codes —
and that shape is the thing most likely to drift, because nothing in a
hand-written client fails when the server changes underneath it.

The failure mode is specific and familiar: an endpoint gains a field, the server
compiles, the client compiles, and the mismatch shows up as a blank screen at
runtime. Every language in this project has a type system capable of catching
that, if something tells it what to expect.

## Decision

`contracts/openapi.yaml` is the single source of truth for the API. Every client
is generated from it:

| Target | Generator | Output |
|---|---|---|
| Go server | `oapi-codegen` | request/response types and handler interfaces |
| TypeScript client | `openapi-typescript` | `packages/api-client/` |
| Swift client *(future)* | `swift-openapi-generator` | `ios/` |

`make generate` regenerates all three. An API change starts in the YAML, never
in a handler or a fetch call. Generated trees are committed, reviewed alongside
the contract change that produced them, and never hand-edited.

## Alternatives considered and rejected

- **Hand-written types on both sides.** Free to start, and wrong within a month.
  Nothing enforces agreement, and the divergence surfaces at runtime.
- **gRPC or Protobuf.** Stronger contract and better codegen, but browsers need
  a gRPC-Web proxy, and plain HTTP range requests — the core of
  [0005](0005-direct-play-only.md) — do not fit the model. The streaming
  endpoint has to be ordinary HTTP regardless.
- **Generating the spec from Go annotations.** Makes the Go server the source of
  truth and the spec a by-product, so the contract can only be reviewed after
  the implementation exists. Contract-first inverts that deliberately.
- **tRPC or a similar TypeScript-native scheme.** Requires TypeScript on both
  ends, which [0003](0003-write-the-server-in-go.md) rules out.

## Consequences

- Changing an endpoint means editing the YAML and running `make generate`. The
  compilers then point at every call site that needs updating — the drift is
  caught at build time in all three languages.
- The prose in the contract is the API reference every generated client
  inherits, so every operation, schema, property and response carries a
  description.
- Generated output is committed. A clone builds without running the generators,
  and a diff shows what a contract change actually did to each client.
- `server/internal/api/gen/` and `packages/api-client/` are off-limits to hand
  edits. `.claude/hooks/allow-tracked-source-edits.sh` declines to auto-approve
  writes there, so an accidental edit prompts instead of passing silently — a
  speed bump rather than a lock.
- A native iOS client becomes UI work rather than a rewrite, which is what keeps
  [0004](0004-react-pwa-instead-of-native-ios.md) reversible.

## Corrections

Corrected 2026-08-18 for
[#37](https://github.com/juthoff/Media-Player-archive/issues/37). The decision above
stands: `contracts/openapi.yaml` is still the single source of truth and every
client is still generated from it. Three statements of fact about the generated
output and the guard around it were wrong when they were written — the record
was transcribed from the project README's planning-time table, and when the
generators were actually wired the README was corrected and this record was
not.

- **"`make generate` regenerates all three", with the Swift client's output
  given as `ios/`.** `swift-openapi-generator` is used here as a SwiftPM build
  plugin rather than a command-line step: it runs during `swift build` and
  writes into `.build/`, so it commits nothing, and there is no generated
  `ios/` tree for `make generate` to rewrite. `tools/generate.sh` has two
  steps, not three — the contract still fans out to three languages, but only
  two of those fan-outs produce tracked files.
  [`ios/README.md`](../../ios/README.md) covers the Swift side.
- **"`packages/api-client/`" as the TypeScript client's output.** The generated
  tree is `packages/api-client/src/generated/`; the rest of that package is
  hand-written, because none of it is derivable from the contract.
  [`api-client/README.md`](../../packages/api-client/README.md) has the split
  path by path.
- **"`server/internal/api/gen/` and `packages/api-client/` are off-limits to
  hand edits", with the hook declining to auto-approve writes there.** The hook
  matches `server/internal/api/gen/**` and
  `packages/api-client/src/generated/**` only. The hand-written half of
  `packages/api-client/` is ordinary tracked source and is auto-approved like
  any other tracked file. The boundary the hook actually draws is the one
  [`architecture.md`](../architecture.md) states.
