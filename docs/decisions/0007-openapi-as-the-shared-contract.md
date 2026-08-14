# 0007. OpenAPI is the contract shared across all clients

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full. Follows from
[0003](0003-write-the-server-in-go.md) and
[0004](0004-react-pwa-instead-of-native-ios.md).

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
