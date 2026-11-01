# Schema migrations

SQL migrations for the SQLite index. Applied in order at startup, before the server accepts a
request.

**Status: twelve migrations, all applied.** `0001_initial_schema.sql` creates the nine tables the
index is built on, `0002_device_pairing.sql` adds the two that device pairing needs — `device`
and `pairing_attempt` — `0003_decode_byte_budget.sql` adds `media_file.pix_fmt` and
`media_file.bits_per_raw_sample`, the two probe-reported fields the extraction pass's byte-aware
decode budget scales by, `0004_video_stream_index.sql` adds `media_file.video_stream_index`,
the probe-selected video stream's absolute ffprobe index, so the extraction pass maps to the exact
stream the decode-byte budget was evaluated against instead of picking one by a rule of its own
(#207), `0005_pairing_attempt_open_address.sql` adds `pairing_attempt.open_addr`, the address
that opened an attempt, which `PairingRepo.Claim` now requires a claim to match before it will hand
over a token (#83), `0006_media_file_deleted_at.sql` adds `media_file.deleted_at`, so a file
that stops being found is tombstoned rather than deleted — keeping its identifier, and the
`progress` recorded against the title it plays, available to a scan that finds it again (#98) —
along with a partial index on `deleted_at IS NOT NULL` that keeps reaping a tombstone backlog from
scanning every row under a root, and `0007_pairing_attempt_admin_issued.sql` adds
`pairing_attempt.admin_issued`, marking an attempt an operator opened, already approved, through
`issuePairing` — one neither pairing cap counts and `Claim` accepts from any address (#362),
`0008_episode_series_matches_season.sql` holds `episode.series_id` to the series of the
episode's season with a composite foreign key onto `season (id, series_id)`, reconciling any row
that had already drifted to its season's series (#321), `0009_title_descriptions.sql` adds a
nullable `description` to `movie`, `series`, `season` and `episode` for the plot text a scan reads
from the Kodi-style `.nfo` sidecar beside each title — no backfill, the next scan fills it (#583),
`0010_media_file_tags.sql` adds nine nullable `tag_*` columns to `media_file` for the
descriptive metadata a probe reads out of the file itself — title, year, genre, description, show,
season, episode, episode identifier and media kind — no backfill: a row fills when its file next
changes or on a full scan (#598), `0011_title_genres.sql` adds `movie_genre` and
`episode_genre`, one row per genre of a title in source order, each referencing its title with
`ON DELETE CASCADE` — the schema's first join tables, and no backfill: the next scan fills them
from the stored `tag_genre` or the sidecar without re-probing anything. A series has no genre table;
its genres are rolled up from its episodes' at read time (#600,
[ADR 0023](../../docs/decisions/0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md)),
and `0012_media_file_tracks.sql` adds `audio_track` and `subtitle_track`, one row per stream of a
file keyed by its ffprobe index, each referencing `media_file` with `ON DELETE CASCADE` and
soft-deleted through its own `deleted_at` when a re-probe stops finding it; `subtitle_track`
carries the `webvtt_name` the subtitle conversion will fill — no backfill: a file's tracks fill
when it next changes or on a full scan (#605,
[ADR 0019](../../docs/decisions/0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md)).
`0001` reserved the pairing tables by name and said why they were not written
yet: their shape depended on how pairing worked, which the contract settled first.

The thumbnail cache needs no table, and that is the decision `0001` was waiting on rather than an
omission. An image is addressed by an identifier derived from the file it was taken from — the
library, the relative path, the size, the modification time and the extraction recipe — so the bytes
are a file on the server's own disk named by that identifier, and the `image_id` columns `0001`
already put on `movie`, `series` and `episode` are the whole of what the index has to hold. The live
set is still enumerable when something needs it: it is those three columns, and
`internal/storage`'s `ImageRepo` is what needs it — a scan that reconciled every root reads that
union to decide which cached frames nothing points at any more.

`0001`'s own header still says the cache is outstanding, and **it must stay that way.** A migration
that has run is checksummed, and the runner refuses to start against an index whose recorded
checksum no longer matches the file — so editing that comment, however stale it reads, would stop
every server that has already applied it. The record is corrected here instead, which is what this
paragraph is for.

The same goes for `0001`'s comment on `episode`, which calls `series_id` redundant with
`season_id → season.series_id` and leaves it at that. Since `0008` the redundancy is enforced: the
index refuses an episode whose `series_id` disagrees with its season's, so every listing that
scopes by it can trust it. `0008` is also the first migration to rebuild a table that already holds
rows — create, copy, drop, rename — and its header says why that is safe inside the runner's
transaction with foreign keys on: nothing references `episode`.

## What's in here

Numbered `.sql` files, applied in filename order, plus `migrations.go`. The code that applies them
lives in [`../internal/README.md`](../internal/README.md) under `storage/`; there is no runner and no
rollback script here.

`migrations.go` is the one Go file, and it holds a single `go:embed` and nothing else. It exists
because `go:embed` cannot reach outside its own package directory, so a package under `internal/`
cannot embed files from here — the same constraint that makes the build copy `web/dist` into
`internal/webui/dist`. Embedding rather than reading from disk is what makes the add-on image work:
it contains the binary and `ffmpeg`, and no migrations directory at all.

The runner enforces the naming convention rather than trusting it. A file that is not
`NNNN_lowercase_description.sql`, or that repeats a four-digit prefix another file already uses, is
refused before anything is applied — the second case being what two branches each adding an `0003_`
would otherwise produce. Each migration is checksummed when it runs, and a checksum that later
disagrees with the file is a startup failure naming the file: that is the append-only rule below,
enforced instead of merely documented.

The reverse is refused too. An index recording a migration the binary does not carry stops startup
naming the versions it lacks. Usually that is a rollback — an older build started against an index a
newer one already migrated — and without the check that build starts perfectly happily, because every
migration it knows about is recorded and matching, so the disagreement surfaces later, inside a
request, against a table it cannot see. A branch carrying its own migrations and a renamed file land
there too, which is why the message reports what it saw rather than naming a cause.

## How it works

The database is SQLite through `modernc.org/sqlite` — pure Go, no cgo, because the add-on ships a
static `linux/arm64` binary ([ADR 0003](../../docs/decisions/0003-write-the-server-in-go.md)).

Migrations are **append-only**. An applied migration is never edited, never renumbered and never
deleted: a schema change is a new file. Editing one that has already run on the Pi leaves that
database in a state no version of the code expects, and there is no migration history to reconcile
it against. The runner holds both ends of that rule — a file that changed after it ran, and a file
the index has run that the binary no longer has — so neither can reach the Pi as a silent
inconsistency.

Every migration carries a header comment saying what it changes, why, and any backfill or ordering
constraint it depends on. That is a requirement rather than a courtesy — see
[`../../.claude/agents/doc-author.md`](../../.claude/agents/doc-author.md).

## Design

**The index is derived state, not the source of truth.** The files on the NAS are. Everything here
can be rebuilt by deleting the database and running a scan, which is why `*.db`, `*.db-shm`,
`*.db-wal` and `*.db-journal` — every name SQLite keeps beside the index — are gitignored, and why a
migration that would be genuinely painful to write can often be replaced by a rescan instead.

That is a licence for the schema, not for the data on top of it. Watch progress and resume
positions in particular: those are the one thing in the index that **cannot** be recovered from a
rescan, because nothing on disk records them. A migration that drops or rewrites them is destroying
the only copy.

## Not covered here

How the migrations are applied, and the repository layer above them, belong to `internal/storage/` —
see [`../internal/README.md`](../internal/README.md).
