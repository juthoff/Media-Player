---
paths:
  - "server/**"
---

# Go server

- **`gofmt`-clean and `go -C server vet ./...` clean** before a change is called done.
- **No cgo.** The add-on ships a static `linux/arm64` binary, so SQLite goes through
  `modernc.org/sqlite` and every Go invocation runs with `CGO_ENABLED=0`. A dependency that needs
  cgo is a deployment break, not a style choice; prove the cross-build with
  `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server build ./...`.
- **Add `-race` when the change touches concurrency** (the scanner, any worker pool, state shared
  between the scan and serve paths) via `make test-race`, the one cgo-enabled target.
- **Paths are confined to their library root.** `filepath.Join` cleans `..` but does not confine;
  anything derived from a request, a database row or a filename needs a containment check. This is
  the highest-value bug class in the codebase.
- **A signed stream URL is a credential until it expires.** Never log one, and never log a full
  request URI on the stream route.
- **Nothing is read fully into memory to serve it.** The target is a 1 GB Raspberry Pi; media is
  range-served from disk. The NAS mount is read-only, so caches (thumbnails) live on the Pi's SSD.
- **Contract-first.** Any change to the HTTP surface starts in `contracts/openapi.yaml`, then
  `make generate`. `server/internal/api/gen/` is never hand-edited, and a contract change is never
  server-only because the TypeScript client regenerates with it.
- **Every declaration is documented**, exported and unexported — each `func`, `type`, `const`, `var`
  and struct field carries a doc comment starting with the identifier's own name — plus a package
  comment on the `package` clause or in `doc.go`. Go packages use that package comment instead of a
  README (`docs/README.md`, exceptions).
- **A migration under `server/migrations/` carries a header comment** saying what it changes and why.
- **Tests are table-driven with named subtests**, use `t.TempDir`, `httptest` and a real SQLite file,
  and skip when `ffprobe` is absent. Module source is read with `go -C server doc <pkg>`.
