# 0015. Seal the index pools once Open has filled them

## Status

Accepted 2026-10-28, for [#125](https://github.com/juthoff/Media-Player-archive/issues/125). Extends
[0009](0009-refuse-to-start-rather-than-boot-a-doubtful-index.md), which stands: the server still
refuses to start over a doubtful index, and this record settles how long the check that refusal rests
on is allowed to be the only one.

## Context

0009's gate `lstat`s `index.db` and the three names SQLite keeps beside it before the first open,
and its **Consequences** accept that the check and the driver's open are two resolutions of one name,
with a window between them. That was written as though the open happened once. It did not: both
connection pools opened connections lazily, so a reader created for a request hours after boot
resolved the same four names again, with nothing checking them. A symbolic link planted after
startup was followed by that connection, and a named pipe parked its open in the kernel.

At the shared-memory file the pipe is worse than one hung request. `modernc.org/sqlite` opens `-shm`
while holding a unix mutex shared by the whole process, so a parked open there stalls every SQLite
open and close in the binary — the whole service, not one connection. A fresh connection also runs
the hot-journal probe again, which is the content gap 0009 accepts only because it is confined to
startup.

The driver takes a path and never a descriptor, so there is no way to hand it the file the gate
vouched for.

## Decision

**After `Open` returns, nothing in the process hands the driver the index path again.**

`Open` builds both pools from a connector of its own (`sealedConnector`, in
`server/internal/storage/connector.go`) and opens every connection either pool will ever hold before
it returns: one writer, and every reader the bound allows, each given a first read so that its
write-ahead log is open and its hot-journal probe has run. It counts the connections each pool holds,
fails if either is short, runs 0009's check again and requires `index.db` to still be the very file
the writer opened — so that a swap landing during the migration refuses the boot instead of leaving
the readers on another file — and then seals both connectors. A sealed connector answers every later
request for a connection with `ErrIndexReopenRefused`, without touching the filesystem, lowers that
pool's ceiling to the connections it still holds so that later requests queue for one, and logs the
first refusal per pool at Error.

So that ordinary traffic does not spend connections the pool can no longer replace, every connection
strips cancellation from the context it hands the driver. A cancelled request's statement runs to
completion instead of being interrupted, because the driver marks an interrupted connection invalid
and `database/sql` discards it. `database/sql` itself still honours the cancellation: the caller
stops waiting and a transaction still rolls back.

## Alternatives considered and rejected

- **Re-check the path before a late open.** It is still two resolutions of one name, so it narrows
  the window without moving it out of the running process. It cannot bound the failure that matters
  most either: a pipe planted between the re-check and the open still parks that open in the kernel,
  and at `-shm` it parks holding the driver's process-wide mutex. And the late connection would run
  the hot-journal probe again. Refusing to open after startup at all removes all three.
- **Hand the driver `/proc/self/fd/N` for a descriptor the gate opened.** This was #125's own
  suggestion, and it does not work with the pinned driver. `modernc.org/sqlite` canonicalises the
  main database's name by `lstat`ing and `readlink`ing every element of it, so `/proc/self/fd/N`
  resolves straight back to the real name, and the `-wal` and `-shm` names are derived from that
  resolved path.
- **A descriptor-based VFS of our own.** The writer needs a VFS that writes, locks and maps shared
  memory, and writing one in Go against this driver is not practical — for a window the directory
  control from 0009 already narrows.

## Consequences

- **The window 0009 accepts is `Open` and nothing after it.** Inside it a plant still lands: a link
  or another index swapped in at `index.db` while the writer migrates reaches the readers opened
  afterwards, and only the second check before the seal turns that into a refused boot — a swap
  undone before that check runs goes unseen. A pipe at `-shm`, or at the `-shm` beside a link's target, still
  stalls the whole process. After it, what SQLite still does by name is lookups and unlinks, not
  opens: the writer stats `index.db`, so a swap there after boot makes its next write fail
  `SQLITE_READONLY_DBMOVED` — a loud failure rather than a redirect — and the last close at shutdown
  unlinks `-wal` and `-shm`.
- **A lost connection costs availability until restart.** A connection either pool loses is never
  replaced. The request that finds the pool short gets `ErrIndexReopenRefused`, which a handler
  answers as a 500; the pool's ceiling then drops to what it holds, so the requests after it wait
  rather than fail, and serving runs with that much less concurrency. A writer pool that loses its
  only connection fails every write. That is 0009's trade at a smaller scale: a server that is visibly short
  of something rather than one quietly acting on a name it can no longer vouch for. The restart that
  mends it runs every startup check again first.
- **Every reader is paid for from boot.** The reader bound is no longer a ceiling the pool may never
  reach. Each reader holds its connection, a descriptor on the index and one on the write-ahead log
  from startup onwards.
- **A cancelled statement is not abandoned.** A request that gives up mid-statement leaves SQLite to
  finish it, and a cancelled scan or a graceful shutdown waits for the statement in flight the same
  way: any lock wait inside it bounded by `busy_timeout`, plus however long the statement itself
  takes. The driver only ever interrupted a statement's first step, so less is lost than it sounds.
