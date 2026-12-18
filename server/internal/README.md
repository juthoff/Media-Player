# Server internals

Everything the server actually does, split so that the domain holds no I/O and the I/O holds no
domain rules. `internal/` means nothing outside this module can import any of it — the API surface
of this repository is the HTTP contract, not a Go package tree.

Some of these are placeholders. The table says what each package is *for*, not what it currently
contains.

## The packages

| Package | Responsibility | Status |
|---|---|---|
| `addrgroup/` | The key an address is counted by under a per-address-group cap: an IPv6 /64, or a single IPv4 address. | real |
| `api/` | HTTP handlers, implementing the interfaces generated from the contract. | real |
| `api/gen/` | Request/response types, `ServerInterface`, and a `net/http` mux. **Generated** by oapi-codegen. | generated |
| `auth/` | Device tokens and the pairing flow that issues them, plus the admin token. | real |
| `cachefile/` | The layout of the thumbnail and subtitle caches: an entry's name from its id, the id shape that may name one, the pattern a half-written entry matches, and the owner rule a directory this server writes into is held to. **No I/O.** | real |
| `config/` | Library roots, paths and secrets, as supplied by the add-on options. | real |
| `contracttest/` | Test support only: finds `contracts/openapi.yaml` through the link `server/testdata/openapi.yaml`, whose path lies inside the module, parses it and reads a mapping's keys for the contract checks of `api/`, `scanner/` and the module root, and holds the path it resolves from each of them to staying inside the module (#33). Imported from `_test.go` files, never from shipped code. | real |
| `fakeexec/` | Test support only: stages the stand-in `ffprobe`/`ffmpeg` scripts tests exec, without the `text file busy` race `os.WriteFile` has on Linux. Imported from `_test.go` files, never from shipped code. | real |
| `hostname/` | The rules for the name a request addresses the server by: ASCII-only lowercasing and the spelling names are compared in, the LAN-only zones public DNS cannot answer for, and which configured names sit under a public top-level domain. **No I/O.** | real |
| `library/` | The domain: movies, series, seasons, episodes. **No I/O.** | real |
| `media/` | `ffprobe` and `ffmpeg` wrappers — metadata inspection, thumbnail extraction, a season poster composed into a 16:9 cover, and subtitle conversion to WebVTT. | real |
| `memlimit/` | A re-exec trampoline that bounds a child process's total virtual memory. | real |
| `naming/` | Path and episode-number parsing, including the per-season absolute-versus-relative detection, and the rules for which names collide as lookalikes. Its text-safety helpers are `textsafe/`'s. | real |
| `realffmpeg/` | Test support only: the linux-plus-real-binaries skip gates and the 50 MiB-fonts Matroska the memory-ceiling tests of `media/` and `scanner/` share. Imported from `_test.go` files, never from shipped code. | real |
| `rootdir/` | Opens a library root or the thumbnail cache as an `*os.Root`, refusing one that is a symlink or not the directory its Lstat saw. | real |
| `scanner/` | The incremental walk: reconcile what is on disk against what is in the index, convert each text subtitle track once, compose each season's poster file into a cover (ADR 0043), and sweep the thumbnail and subtitle caches. | real |
| `storage/` | SQLite, migrations and repositories. | real |
| `storage/storagetest/` | Test support only: the scratch index and the discarding logger that the tests of `api/`, `auth/`, `scanner/`, `streaming/` and `cmd/mediaserver` share, and the one-row file and episode writes and the lookup of a file's row by path they stage and read with, built on `storage/`'s batch calls. Imported from `_test.go` files, never from shipped code. | real |
| `streaming/` | HTTP range serving and HMAC-signed stream URLs. | real |
| `textsafe/` | Makes untrusted text safe to show: strips control, bidi-formatting and other invisible characters from display text, tests whether what is left draws anything, folds a name to what it looks like for the lookalike rules, and escapes a reported path so no such character is lost or hidden. **No I/O, no parsing.** | real |
| `webui/` | `go:embed` of the built web assets, and the handler that serves them. | real |

## How it fits together

```
  cmd/mediaserver
        │  wiring only
        ├──► memlimit/                 (answers the trampoline before anything else runs)
        ▼
      api/  ────implements────►  api/gen.ServerInterface   (generated from the contract)
        │
        ├──► auth/ ──────► storage/   (check a token, run the pairing flow)
        ├──► scanner/ ──► media/ ──► memlimit/   (ffprobe/ffmpeg, and the trampoline that bounds them)
        │        └─────► naming/    (path and episode parsing)
        │        └─────► storage/   (reconcile against the index)
        ├──► streaming/ ──► storage/  (resolve an id to a path, then serve bytes)
        ├──► storage/                 (metadata reads)
        ├──► webui/                   (the embedded PWA)
        └──► config/                  (read once at startup, passed down)

      library/  ─── types and shared rules only; imported by the packages above, imports none of them
      rootdir/  ─── opens a confined directory for api/, scanner/, media/ and streaming/; imports nothing internal
      addrgroup/ ── the address-group key for api/'s connection cap and storage/'s pairing cap; imports nothing internal
      cachefile/ ── the cache layout for scanner/ and api/, and the owner rule those two and storage/ ask; imports library/ alone
      hostname/ ─── host-name spelling and the LAN-only zones for api/'s host check, config/ and cmd/mediaserver/; imports nothing internal
      textsafe/ ─── strips, folds and escapes untrusted text for naming/, scanner/, media/, api/ and config/; imports nothing internal
      contracttest/ ─ finds and parses the contract for api/, scanner/ and module-root tests only; imports nothing internal
      fakeexec/ ─── stand-in executables for media/ and scanner/ tests only; imports nothing internal
      realffmpeg/ ─ real-ffmpeg skip gates and fixtures for media/ and scanner/ tests only; imports nothing internal
      storage/storagetest/ ─ scratch index and fixtures for api/, auth/, scanner/, streaming/ and cmd/mediaserver tests only; imports storage/ and library/
```

One arrow is missing from that diagram rather than unbuilt: `getImage` and `getSubtitle` read a
cached file straight off the filesystem — the two directories `cmd/mediaserver` hands both `api/`
and `scanner/`, which are the only state those two share without `storage/` between them (issue
#196). What a file in one of them is called is `cachefile/`'s to say, and both sides ask it: the
scanner for the name it writes an entry under and the names its sweep may unlink, the handler for
the name an id in a request opens, which it gets only for an id of the shape the minter produces.
One function builds that name, so the writer, the sweep and the routes cannot come to disagree
about an extension or a prefix, and a test in `scanner/` holds the two ends together by serving a
real scan's caches through the real handler. The image route is unauthenticated because an `<img>`
tag cannot send a bearer header, and issue #26 settled in
[ADR 0010](../../docs/decisions/0010-image-ids-are-the-capability.md) that the id's own 128 bits are
the capability instead.
Everything else is wired: `cmd/mediaserver` hands `api/` the open index, the scanner, the streamer
and the authenticator, `startScan` is what asks the scanner to run, `createStreamUrl` and
`streamMedia` are what ask the streamer to mint a signed URL and serve the bytes behind it, and the
six pairing operations are what drive `auth/`.

`auth/` and `streaming/` are the two halves of one problem, split by what a client can carry.
`streaming/` secures the bytes with a signature inside a URL, because a video element will not
attach a header; `auth/` secures the rest with a bearer token, because the rest is fetched by code
that will. Neither knows about the other, and `api/` is where a request that has been authenticated
by one is attributed to a token minted by it in the other. Thumbnails are the one case that belongs
to neither package: an `<img>` tag will not attach a header either, and the answer there is not a
third mechanism but the absence of one — the id in the path is already unguessable, so `getImage`
is exempt in `api/`'s own route table
([ADR 0010](../../docs/decisions/0010-image-ids-are-the-capability.md)).

The direction is the design. `library/` is the vocabulary every other package speaks and it performs
no I/O, so it can be exercised without a filesystem, a database or an HTTP server. Because it
imports nothing internal, it is also where a rule lives that two packages must agree on and must
not import each other for: which numbering modes an operator may force
(`NumberingMode.Overridable`, asked by `config/` and again by `scanner/`, whose options never
depend on `config/`) and which containers the index carries (`IndexedContainer`, asked by `config/`
and by `media/`, which `config/` has no other reason to import). `hostname/` is a leaf for the same
reason: `config/` normalises an allowed host name and `api/` matches a request's name against it,
neither imports the other, and a spelling or a LAN-only zone the two disagreed on would lock an
operator out by the name they had just added
([ADR 0017](../../docs/decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md)).
`config/` is read once and passed down rather than reached for, so nothing below it depends on
where its values came from.

`api/` implements `api/gen.ServerInterface` — one method per `operationId`. When the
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
directive at the sibling. The copy step is not incidental. The directive is `all:dist` over a
tracked `.gitkeep`, so a tree with no web build still compiles and embeds no client. `webui/`
serves whatever path it is handed; `api/` decides which paths reach it — GET and HEAD on the
fallback route only, never under `/api/`, `/healthz` or `/stream/` — which is why the client needs
no entry in `openPatterns` and no place in the contract
([ADR 0031](../../docs/decisions/0031-serve-the-web-client-outside-the-contract.md)).

**`streaming/` gets the raw `ResponseWriter`.** The Go generator is configured as a non-strict
server precisely for this: `http.ServeContent` writes the 200, 206 and 304 itself and needs the
writer directly, which a strict server's typed response envelope owns. See
[`../../tools/README.md`](../../tools/README.md).

**`streaming/` writes only what succeeds.** Every refusal — a rejected token, a file gone from the
mount, an unsatisfiable range — comes back to `api/` as an error and is rendered there in the
contract's error shape, so that shape is defined in one place and `streaming/` never imports
`api/gen/`. That holds even mid-copy: `http.ServeContent` returns nothing and discards its own copy
error, so there is no error to report after the handoff and every error `Serve` can return is raised
before a byte is written.

## No READMEs below this point

Individual packages here document themselves with a package comment — in a `doc.go` where the
package spans several files, on the `package` clause itself where it does not, as `memlimit/` does.
That is the idiomatic Go place for it, which `go doc` and every editor already read. A README beside it would be a second
copy that drifts. This file covers the set of them and the direction they depend in; the packages
cover their own contents.

That is one of the exceptions to the repository's directory-README convention. The others, and the
convention itself, are in [`../../docs/README.md`](../../docs/README.md).
