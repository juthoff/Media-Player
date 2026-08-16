# Server internals

Everything the server actually does, split so that the domain holds no I/O and the I/O holds no
domain rules. `internal/` means nothing outside this module can import any of it — the API surface
of this repository is the HTTP contract, not a Go package tree.

Some of these are placeholders. The table says what each package is *for*, not what it currently
contains.

## The packages

| Package | Responsibility | Status |
|---|---|---|
| `api/` | HTTP handlers, implementing the interfaces generated from the contract. | metadata served |
| `api/gen/` | Request/response types, `ServerInterface`, and a `net/http` mux. **Generated** by oapi-codegen. | generated |
| `config/` | Library roots, paths and secrets, as supplied by the add-on options. | real |
| `library/` | The domain: movies, series, seasons, episodes. **No I/O.** | real |
| `media/` | `ffprobe` and `ffmpeg` wrappers — metadata inspection and thumbnail extraction. | probe only |
| `naming/` | Path and episode-number parsing, including the per-season absolute-versus-relative detection. | real |
| `scanner/` | The incremental walk: reconcile what is on disk against what is in the index. | real |
| `storage/` | SQLite, migrations and repositories. | real |
| `streaming/` | HTTP range serving and HMAC-signed stream URLs. | empty |
| `webui/` | `go:embed` of the built web assets. | empty |

## How it fits together

```
  cmd/mediaserver
        │  wiring only
        ▼
      api/  ────implements────►  api/gen.ServerInterface   (generated from the contract)
        │
        ├──► scanner/ ──► media/    (ffprobe)
        │        └─────► naming/    (path and episode parsing)
        │        └─────► storage/   (reconcile against the index)
        ├──► streaming/ ──► storage/  (resolve an id to a path, then serve bytes)
        ├──► storage/                 (metadata reads)
        ├──► webui/                   (the embedded PWA)
        └──► config/                  (read once at startup, passed down)

      library/  ─── types only; imported by the packages above, imports none of them
```

Two arrows in that diagram are not built yet. `api/ ──► streaming/` and `api/ ──► webui/` are the
three operations still answering `501`: `createStreamUrl` and `streamMedia` need `streaming/`, which
is empty, and `getImage` needs thumbnails no scan generates. Everything else is wired —
`cmd/mediaserver` hands `api/` the open index and the scanner, and `startScan` is what asks the
scanner to run.

The direction is the design. `library/` is the vocabulary every other package speaks and it performs
no I/O, so it can be exercised without a filesystem, a database or an HTTP server. `config/` is read
once and passed down rather than reached for, so nothing below it depends on where its values came
from.

`api/` implements `api/gen.ServerInterface` — thirteen methods, one per `operationId`. When the
contract gains an operation, `make generate` adds a method to that interface and the compiler points
at the handler that does not exist yet. That is the whole mechanism by which a contract change
propagates.

## Design

**`api/gen/` is generated and never hand-edited.** It is rewritten in full on every `make generate`.
The correct edit is always to `contracts/openapi.yaml`. Nothing prevents a hand-edit — the
convention is held up by four things that must be kept in step:
`.claude/hooks/allow-tracked-source-edits.sh` declines to auto-approve writes there, `.gitattributes`
marks it `linguist-generated`, `.gitignore` names it in its "deliberately NOT ignored" block, and
[`../../docs/architecture.md`](../../docs/architecture.md) says so.

**`webui/` embeds rather than serves from disk.** `go:embed` cannot reach outside its own package
directory, which is why `make build-web` copies `web/dist` to `webui/dist` instead of pointing the
directive at the sibling. The copy step is not incidental.

**`streaming/` gets the raw `ResponseWriter`.** The Go generator is configured as a non-strict
server precisely for this: `http.ServeContent` and the 206/416/304 responses need the writer
directly, and a strict server's typed response envelope owns it. See
[`../../tools/README.md`](../../tools/README.md).

## No READMEs below this point

Individual packages here document themselves with a `doc.go` package comment — the idiomatic Go
place for it, which `go doc` and every editor already read. A README beside it would be a second
copy that drifts. This file covers the set of them and the direction they depend in; the packages
cover their own contents.

That is one of the three exceptions to the repository's directory-README convention. The other two,
and the convention itself, are in [`../../docs/README.md`](../../docs/README.md).
