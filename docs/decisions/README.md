# Architecture decision records

One file per decision, numbered in the order they were taken. Each records the
context that forced a choice, the choice itself, the alternatives that were
rejected and why, and the consequences accepted along with it.

These seven were all taken during planning, before any code existed, and were
first written down as the rationale table in the [project README](../../README.md).
They are transcribed here in full so that the reasoning survives independently
of the README's summary.

| # | Decision |
|---|---|
| [0001](0001-server-does-not-run-on-the-nas.md) | The server does not run on the NAS |
| [0002](0002-run-as-a-home-assistant-add-on.md) | Run as a Home Assistant add-on on a Raspberry Pi 4 |
| [0003](0003-write-the-server-in-go.md) | Write the server in Go, not TypeScript |
| [0004](0004-react-pwa-instead-of-native-ios.md) | Ship a React PWA instead of a native iOS app |
| [0005](0005-direct-play-only.md) | Direct play only — never transcode |
| [0006](0006-lan-only-plain-http.md) | LAN-only over plain HTTP |
| [0007](0007-openapi-as-the-shared-contract.md) | OpenAPI is the contract shared across all clients |

## Writing a new one

Copy the section headings from any existing record:

```markdown
# NNNN. Title in the imperative

## Status
## Context
## Decision
## Alternatives considered and rejected
## Consequences
```

Number sequentially, never renumber, and never edit a decision after it is
accepted. A decision that no longer holds gets a new record that supersedes it;
both then carry a line in their **Status** section pointing at the other.
