# Schema migrations

SQL migrations for the SQLite index. Applied in order at startup, before the server accepts a
request.

**Status: empty.** The index schema arrives with M1; the scanner that fills it, with M2.

## What's in here

Numbered `.sql` files, applied in filename order. Nothing else — no runner, no rollback scripts. The
code that applies them lives in [`../internal/README.md`](../internal/README.md) under `storage/`.

## How it works

The database is SQLite through `modernc.org/sqlite` — pure Go, no cgo, because the add-on ships a
static `linux/arm64` binary ([ADR 0003](../../docs/decisions/0003-write-the-server-in-go.md)).

Migrations are **append-only**. An applied migration is never edited, never renumbered and never
deleted: a schema change is a new file. Editing one that has already run on the Pi leaves that
database in a state no version of the code expects, and there is no migration history to reconcile
it against.

Every migration carries a header comment saying what it changes, why, and any backfill or ordering
constraint it depends on. That is a requirement rather than a courtesy — see
[`../../.claude/agents/doc-author.md`](../../.claude/agents/doc-author.md).

## Design

**The index is derived state, not the source of truth.** The files on the NAS are. Everything here
can be rebuilt by deleting the database and running a scan, which is why `*.db`, `*.db-shm` and
`*.db-wal` are gitignored and why a migration that would be genuinely painful to write can often be
replaced by a rescan instead.

That is a licence for the schema, not for the data on top of it. Watch progress and resume
positions in particular: those are the one thing in the index that **cannot** be recovered from a
rescan, because nothing on disk records them. A migration that drops or rewrites them is destroying
the only copy.

## Not covered here

How the migrations are applied, and the repository layer above them, belong to `internal/storage/` —
see [`../internal/README.md`](../internal/README.md).
