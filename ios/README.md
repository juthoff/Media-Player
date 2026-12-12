# iOS client (not built yet)

Nothing here is built. This directory documents how a SwiftUI client would consume
`contracts/openapi.yaml` when M7 arrives, so that the decision recorded in
[ADR 0007](../docs/decisions/0007-openapi-as-the-shared-contract.md) — that a native client is a
drop-in rather than a rewrite — is a checkable claim rather than an assertion.

## Why `make generate` does not write anything here

The Go and TypeScript generators are command-line tools: `make generate` runs them and their output
is committed, reviewed and diffable.

`swift-openapi-generator` is not. It is a **SwiftPM build plugin**, and it runs during `swift build`,
writing into `.build/`. Its output is never committed and never enters the source tree. So there is
no `ios/` tree for `make generate` to rewrite, and there will not be one — the contract still fans
out to three languages, but only two of those fan-outs produce tracked files.

That also means no `.gitattributes` entry and no exclusion in
`.claude/hooks/allow-tracked-source-edits.sh` is needed for this directory: there is no generated
Swift for either of them to protect.

## The setup, when it is built

Three packages, all from Apple:

| Package | Version | Role |
|---|---|---|
| [`swift-openapi-generator`](https://github.com/apple/swift-openapi-generator) | 1.13.0 | Build plugin that generates types and a client |
| [`swift-openapi-runtime`](https://github.com/apple/swift-openapi-runtime) | 1.12.0 | Types the generated code is written against |
| [`swift-openapi-urlsession`](https://github.com/apple/swift-openapi-urlsession) | 1.3.1 | `URLSession` transport |

`Package.swift` wires the plugin to the target rather than to a build step:

```swift
.target(
    name: "MediaPlayerAPI",
    dependencies: [
        .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
        .product(name: "OpenAPIURLSession", package: "swift-openapi-urlsession"),
    ],
    plugins: [
        .plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")
    ]
)
```

alongside an `openapi-generator-config.yaml` in the same target directory:

```yaml
generate:
  - types
  - client
accessModifier: public
```

## Reaching the contract

The plugin looks for `openapi.yaml` (or `.json`) **inside the target's own directory**, which is the
one real friction point: the contract lives at `contracts/openapi.yaml` and must not be copied here.
A second copy is a second source of truth, and it will drift.

Two workable answers, to be decided when the client is actually built:

- **A tracked symlink** from the target directory to `../../contracts/openapi.yaml`. Git stores
  symlinks, and `.gitattributes` already normalises line endings for everything else, so this costs
  nothing. It is the option that keeps one file on disk.
- **A copy step in `make generate`**, which would make this directory the one place the build writes
  into `ios/`. Simpler to reason about on platforms that handle symlinks badly, at the cost of a
  tracked duplicate the Makefile has to keep in step.

The symlink is the better default; it is recorded as a preference, not a decision, because nothing
has exercised either yet.

## What has to be settled first

- **Authentication.** The contract specifies the pairing, issuance and revocation endpoints as of
  [#28](https://github.com/juthoff/Media-Player-archive/issues/28), so a generated Swift client gets them for
  free and the device-authorisation shape suits a TV or a phone better than a password field would.
  The server implements that flow as of [#13](https://github.com/juthoff/Media-Player-archive/issues/13), so
  what is unresolved is on this side: where a native client *stores* the token it is issued — the
  Keychain, and on which access class — and what it does when a revocation turns every subsequent
  request into a `401`.
- **Playback.** `AVPlayer` sends its own range requests and expects a stable URL. Signed stream URLs
  expire, so the client needs a policy for renewing one mid-playback.
