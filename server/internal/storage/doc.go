// Package storage owns the SQLite index: opening it, migrating it, and reading
// and writing it through one repository per table.
//
// Two repositories are the exception, and name the rule by breaking it:
// ImageRepo answers for the thumbnail cache, which deliberately has no table.
// What the index holds of it is the image_id column on movie, series and
// episode, so the repository is over that set rather than over a row. WebVTTRepo
// does the same for the subtitle cache (#607), over the webvtt_name columns of
// subtitle_track and sidecar_subtitle.
//
// The three genre join tables, movie_genre, episode_genre and series_genre, are
// the other way round: tables with no repository of their own. A title's genres
// are part of the title, so MovieRepo, EpisodeRepo and SeriesRepo write them in
// the same transaction as the title's row and read them back with it. What
// series_genre holds is not what a client sees, though: it is the series
// folder's tvshow.nfo genres, Series.FolderGenres, and SeriesRepo rolls a
// series' visible genres up from its live episodes' genres on every read,
// falling back to those folder genres only when the rollup names nothing
// (genre_repo.go, ADR 0023, ADR 0024).
//
// The track tables, audio_track and subtitle_track, are the same: a file's
// tracks are part of its probe, so MediaFileRepo writes them in the upsert that
// writes a probed file's row, and GetWithTracks reads the live ones back
// (track_repo.go, #605). They differ from the genre tables in being soft-deleted
// like media_file itself: a track a re-probe no longer finds is retired rather
// than dropped, and only reaping the file removes it. subtitle_track carries two
// columns the subtitle conversion writes through SubtitleTrackRepo after the
// fact: webvtt_name, which no probe sets, and unsupported_reason, which a probe
// sets to its codec verdict and the conversion to a failure ffmpeg reported. The
// track sync clears the name and replaces the reason only when the file's size
// or modification time has moved, so a recorded failure is not retried until the
// bytes change (subtitle_track_repo.go, #607).
//
// sidecar_subtitle, the subtitle files a scan found beside a video (#606), is
// a track table that is not part of the probe, and so has a repository of its
// own: SidecarSubtitleRepo, whose one writer is the scanner's discovery pass,
// which hands it a root's whole set of changes in one Apply. MediaFileRepo's
// track sync never reaches it, so a re-probe of the video leaves those rows
// alone. Its webvtt_name and unsupported_reason are the conversion's, written
// through RecordConversions and cleared by Apply when the sidecar's fingerprint
// moves. Its rows are hard-deleted rather than soft-deleted — nothing would
// reap a retired one, and a share anyone can write to could leave one behind
// per rename per scan — and reaping the file takes them with it by cascade
// (sidecar_subtitle_repo.go, migration 0013).
//
// Nothing above this package sees a database handle, a SQL string or a driver
// error. Repositories take a context and return the domain types from
// internal/library, so the layers above are written against what the index
// holds rather than against how it is stored.
//
// # Two pools over one file
//
// SQLite has a single writer. The obvious arrangement — one *sql.DB pinned to a
// single connection — serialises reads behind writes as well, which is fine
// while nothing writes and wrong the moment a scan does: a multi-second write
// transaction would stall every metadata read behind it, and the library page
// would hang for as long as the scan's longest transaction.
//
// Under WAL a reader does not need the write lock at all. So there are two
// pools over the same file: a writer limited to one connection, and a small
// reader pool opened query_only. The pragma is what makes the split a mechanism
// rather than a convention — a write issued on the reader fails immediately,
// during a test, instead of quietly taking the write lock in production.
//
// Every read goes through DB.reader; every write, and every read-then-write,
// goes through DB.writeTx.
//
// # Permissions
//
// The index records what the household watches, so neither it nor the
// directory holding it is left open to the rest of the machine. Neither
// guarantee can be made by creating them: os.MkdirAll's mode is masked by the
// process umask and is a no-op on a directory that already exists — which is
// the normal case, since the add-on's /data is a mount this server never made —
// and SQLite creates the database, its write-ahead log, its shared-memory file
// and, where a mount cannot give WAL that shared memory, its rollback journal
// itself, at its own 0644 less that same umask, with no DSN option to say
// otherwise. The one exception is index.db on a fresh install: Open creates it
// empty at 0600 just before SQLite's first open, and the write-ahead log and
// shared-memory file copy that mode when SQLite makes them (#737). The narrowing
// below still covers everything else.
//
// So Open narrows what it finds instead. The directory is done on every start;
// the index and the names beside it only after migrating, which is the earliest
// point at which the write-ahead log and its shared-memory file exist. Bits are
// cleared rather than modes forced, because forcing dataDirMode onto a directory
// somebody deliberately left at 0700 would widen it. What the directory loses is
// everything belonging to anyone else, plus group-write — dataDirMode grants the
// group read and traverse and no more, and group-write is the precondition for
// everything the rest of this package refuses to open — a link to follow, a pipe
// to wait on, and a rollback journal to be played back. If either write bit is
// still standing once that pass has run, the start stops. The files are
// narrowed to indexFileMode, stricter than the directory on purpose: walking
// the directory is not reading the history. The WAL companions exist only while
// a connection is open, and the rollback journal only while a write transaction
// is, so a missing one is expected rather than reported — and the journal is
// normally missing even here, which is why a single pass is not what protects
// it.
//
// Everything is narrowed through the descriptor it was opened on, never through
// its path: os.Stat and os.Chmod each resolve the name again, so the pair is
// both a symbolic link to follow and a window between the mode reported and the
// mode repaired. The files are opened O_NOFOLLOW, because nothing legitimate
// puts a link where the index goes. The directory is not — a /data that is a
// symbolic link to whichever volume the household has is an ordinary
// deployment, and SQLite has followed it already. cmd/mediaserver holds the
// stream-URL signing key in the same directory to the same rules.
//
// A loose mode on something this start created is noted at info level, not
// warned about: Open records which index names existed before it touched
// anything, and only those carry the "treat it as exposed" warning. On a first
// run, with no index name there yet, the same goes for the directory. A
// warning that fires on every fresh install would teach a household to ignore
// the one that matters — a loose file that was already there.
//
// One of the two can fail the boot, and which one is the whole of the rule. An
// index this process cannot chmod costs a warning naming the mode it found, and
// startup carries on: a file readable beyond its owner is a leak that has
// already happened, and refusing to start does not un-read it. A directory that
// is still writable by somebody else once the chmod has been tried returns
// ErrDataDirWritable instead of a handle: that is not a past event but a
// standing ability to replace the index, its journal and the signing key under
// this server between one syscall and the next. What decides is the mode that
// survived, never the chmod's own error — a filesystem with no modes to set
// accepts the call and changes nothing. A directory this process cannot open to
// read the mode through is judged over its path instead, because unreadable is a
// mode an attacker can pick: 0333 blocks the read and leaves every one of these
// names plantable. A directory owned by neither this process nor root returns
// the same error whatever its mode, because no chmod takes away its owner's own
// write bit — the host directory bind-mounted into a container that runs this
// server as root. That owner rule is cachefile.ForeignOwner, the one the
// scanner and the HTTP layer hold the two cache directories to.
//
// # A planted index
//
// What is on those same paths does stop the boot. Before the first open, Open
// lstats the index and the three names SQLite uses beside it: a symbolic link at
// any of them returns ErrIndexSymlink instead of a handle, and anything else
// there that is not an ordinary file — a named pipe, a directory, a socket, a
// device node — returns ErrIndexNotRegular. The rollback journal is on that list
// although every connection asks for WAL, because the probe that looks for a
// hot journal runs before WAL is opened and so cannot be called off by it. The
// asymmetry with the paragraph above is deliberate, and it runs between the
// files and the directory rather than between modes and paths: a mode on the
// index that this process cannot change costs a warning, while what is planted
// at one of these names — and a directory left open for anyone to plant in —
// costs the whole of the start.
//
// The two refusals are one lstat and two sentinels, because they cost different
// things. Following a link means writing the household's index into a file
// somebody else chose, as this server's uid, on every boot from then on. A pipe
// is followed nowhere at all: SQLite passes no O_NONBLOCK and has no
// regular-file gate, so an open that reaches a pipe read-only waits for a writer
// that never comes, and no context cancels a syscall parked in the kernel. At
// the index that takes a pipe denying this uid a writer, so that the driver's
// first O_RDWR open fails and it retries read-only; at the rollback journal the
// hot-journal probe opens read-only outright and any pipe will do. That is the
// sharper half of the two — a boot that stops is at least a boot that says so,
// while a boot that hangs is a container the supervisor never brings up and an
// empty log to explain it. Refusing before the open is what turns the second
// into the first.
//
// An ordinary file at one of those names owned by a uid that is neither this
// process nor root returns ErrIndexForeignOwner (#706): its owner can widen it
// and rewrite it whatever mode this server sets, which is the reason a data
// directory with such an owner is refused above. The usual cause is an index
// restored under the wrong uid, and the message names the chown that mends it.
//
// A hard link at one of those names is the exception. It is an ordinary file
// by type, and an index with a second link is also what a link-based backup
// snapshot such as cp -al leaves behind. So Open logs a warning naming the
// linked file and its link count, and goes on to open it (#127).
//
// The check is taken here rather than left to the driver, which appears to do
// it and does not. modernc.org/sqlite passes O_NOFOLLOW on every file it opens,
// the journal's read-only probe included, but it resolves the main database's
// name element by element first, so the flag is applied to the link's target;
// the names beside it are derived from that resolved name and do reach a refused
// open, which surfaces as "unable to open database file" after the index has
// already been created. The database is followed, the names beside it are
// refused opaquely, and both behaviours belong to the driver version go.mod pins
// rather than to this package. Nor does the driver have a regular-file gate of
// its own, and what it does with a pipe is not to refuse it but to wait on it.
//
// It narrows the exposure without closing it, and the difference is worth
// knowing. The driver takes a path and never a descriptor, so the check and the
// open are two resolutions of one name — something planted once and met by
// every boot becomes a window an attacker has to hit. That window is Open and
// nothing after it: every connection either pool will hold is opened there,
// and the pools are then sealed, so once Open returns nothing in the process
// resolves these names to open them again (see sealedConnector). After it,
// SQLite only looks a name up — a link swapped in at the index makes the next
// write fail SQLITE_READONLY_DBMOVED rather than follow it — and unlinks the two
// WAL companions at the last close. Inside it, a plant still lands — one still
// standing once the readers are open is caught by a second check before the
// seal, which also requires the index to be the very file the writer opened,
// and refuses the boot — and a pipe at the shared-memory file parks its open
// while holding the driver's process-wide mutex, stalling every SQLite open and
// close in the process. The seal's price is availability: a connection a pool
// loses is not replaced, the pool's ceiling drops to what it still holds, and
// the shortfall costs concurrency until a restart; see [ADR 0015]. What removes the
// attack instead of narrowing it is the group-write the directory loses above,
// and that control does not fail quietly: a /data still writable by somebody
// else after the chmod refuses the start.
//
// It has to, because the gate above reads the file type and nothing else, and
// one of these four names can be planted with an ordinary file. A rollback
// journal that looks hot — the right magic, a chosen checksum seed, a non-zero
// first byte — is played back into index.db by the probe named above and then
// unlinks itself, leaving pages somebody else chose, written by this server's own
// uid, and no evidence. The gate cannot tell that file from the empty one an
// unclean shutdown leaves behind, and refusing the name outright would turn one
// power cut on a mount without shared memory into a server that never starts
// again. Taking away the ability to put it there is the control that works.
//
// # Why either of these refuses a boot
//
// A planted path and a writable data directory are both a deliberate exception
// to a rule internal/config states and most of this tree follows: the add-on
// supervisor restarts a container that exits, so refusing to start over a bad
// input turns one wrong value into a restart loop. That package says so in its
// own comment and again on Streaming.SigningKey and Admin.Token, and follows it
// further than is comfortable — config.Validate deliberately does not check the
// signing key's minimum length, because a check there would be a boot failure,
// and the refusal is left to the point of signing instead. cmd/mediaserver's
// newProber and warnAboutConfiguration decline to fail the boot for the same
// reason. What the two exceptions spend is availability, which is exactly what
// that rule protects, and naming it is the point: a trade rather than a cost
// nobody noticed.
//
// Where the line falls is not severity but whether carrying on would mean acting
// on something this process cannot vouch for. It is narrower than that sentence
// sounds, and the bound belongs with it: what departs is the file *type* and
// the owner at those four names, and the directory's write bits and owner, and
// nothing else. Everything else still warns and continues, confined to its own
// half — a mode on the index itself that this process cannot repair, a library
// root it cannot read, a missing admin token, a signing key below the floor.
// An index left readable by somebody else is a leak that has already happened;
// a directory left writable by them is a standing ability to replace what this
// server reads next.
//
// Recorded as [ADR 0009], which holds the alternatives that were rejected and
// the consequences accepted. The argument is made here because this is where a
// reader of the code meets it; the record is what survives a rewrite of any one
// comment, and is why tightenDataDir and refusePlantedIndex point here for the
// argument and keep only what is theirs.
//
// # Errors
//
// Callers match on ErrNotFound and ErrConflict, never on a message and never on
// a driver type. Driver errors are translated by SQLite result code, because
// message text is not part of any API.
//
// Where that translation happens is a boundary rather than a call site, and
// there are three of them. writeTx translates a write's begin, its body and
// its commit, so a repository writing through it does not call translate
// itself; a single-row read translates its own scan, which is what turns
// sql.ErrNoRows into ErrNotFound; and a listing translates every exit its
// query can take — the initial QueryContext, each row's scan, and rows.Err
// once its loop has ended. EpisodeRepo.UpsertMany translates a row's own
// error alongside these; that is a call site rather than a fourth boundary,
// because the error is recorded into a result rather than returned to one of
// the three above — see translate's own comment for why. A listing that can run
// inside a transaction, such as attemptsByUserCode, hands its own errors back
// untranslated on purpose and lets writeTx's boundary do it instead of its own;
// a caller running it on the reader pool, PreviewByUserCode, translates itself.
//
// The third of those decides nothing reachable today, and is kept for the
// shape rather than for an answer: none of a listing's three exits is
// sql.ErrNoRows, because an empty listing is an empty slice rather than a
// miss, and a SELECT violates no constraint — so translate hands back
// whatever it was given at each of them. It is there so that no read leaves a
// repository by a route that has not been through it, and so that the listing
// written next is copied from a body where the funnel is already in place at
// every exit rather than only the last one. What a listing's query or rows.Err
// reports is left as the driver phrased it; what a row's scan reports is
// usually the same, except where the scan is a per-table helper that also
// calls parseTime, whose failure is a timestamp the helper could not read
// rather than anything the driver said. Either way it is wrapped only in the
// name of the step, and falls under the rule below for anything this package
// does not recognise.
//
// ErrIndexSymlink and ErrIndexNotRegular are the third and fourth sentinels and
// are neither of those two. Both belong to startup rather than to a request, so
// nothing above this package matches on either in a handler; they are exported
// because the refusals they name are this package's own guarantee and have to
// be assertable as such from outside. Two rather than one because a link and a
// pipe are not the same thing to be told about — see A planted index, which
// argues the difference at length. ErrIndexForeignOwner is the fifth sentinel,
// and a third refusal at those four names: an ordinary file whose owner is
// neither this process nor root, told apart because its repair is a chown
// rather than a removal.
//
// ErrDataDirWritable is the sixth, and belongs to startup for the same reason.
// It reports the directory rather than anything at these four names: the mode
// that lets somebody plant one of them, still standing after Open tried to clear
// it. It is the earliest of the four refusals, so a host where that mode could
// not be cleared is told about the directory — the cause rather than the
// symptom. Where it is cleared, which is the ordinary case even for a directory
// that arrived wide open, there is nothing to refuse and a plant is reported as
// itself.
//
// ErrIndexReopenRefused is the seventh, and the one of these five that is not
// confined to startup: it is what a sealed pool answers a request for a
// connection it no longer has. Nothing above this package matches on it — a
// handler meets it as an ordinary fault and answers 500 — and its text names no
// path, so it is safe to log beside a request; the path is in the Error record
// the refusal writes once per pool.
//
// ErrWrittenAtRange is the eighth, and the only one that refuses a value a
// caller passed in rather than reporting the index or the pool: a
// Progress.WrittenAt before MinWrittenAt (1970), which ProgressRepo.Upsert
// turns away before it writes anything (#1399). With Upsert's clamp of a
// future one to the server's present, it keeps every stored
// progress.written_at inside the four-digit years its fixed-width text
// ordering depends on. It arrives wrapped only in the name of the step and its
// text names nothing of the schema. No handler meets it today: the API checks
// the same range first, against MinWrittenAt (#1419), so that a client is
// answered 400 with the field named. The handler's check stays its own rather
// than a mapping of this error, because an explicit year-1 writtenAt is the
// zero time, which Upsert reads as "none sent" and would apply.
//
// ErrNotFound is the only sentinel safe to render to a client as it stands —
// it always arrives bare, and its message adds nothing to say. ErrConflict is
// safe to match on with errors.Is but not to render: translate wraps it around
// the driver's own text so an operator can tell which constraint fired, and
// that text names a table or column ("UNIQUE constraint failed:
// media_file.library_id") the contract forbids in a response body just as
// surely as an unrecognised error's. A handler answering a conflict writes its
// own fixed message; it does not pass ErrConflict's through.
//
// Anything else that leaves this package may carry the same kind of driver
// text. Open's errors, the four startup refusal sentinels' among them, can
// carry the index path and the file mode or owner uid found at it as well, and
// ErrDataDirWritable's and ErrIndexForeignOwner's carry a shell command on
// top. The contract forbids an error body from disclosing a filesystem path or
// a database identifier, so an unrecognised error belongs in a log and a fixed
// message belongs in the response. Do not pass one through.
//
// # Time
//
// Timestamps are stored as RFC 3339 in UTC, which sorts lexicographically and
// is the form the API emits, so nothing converts on the way out. Values are
// truncated to the second: the contract's date-time fields carry no sub-second
// precision, and storing more than is read back makes a round-tripped value
// compare unequal to itself.
//
// The one exception is media_file.mtime_unix_nano, an integer of nanoseconds.
// It is never rendered, only compared: it is half of the pair that decides
// whether a file needs re-probing, and truncating it would hide an edit made
// within the same second as the last scan.
//
// [ADR 0009]: https://github.com/juthoff/Media-Player/blob/main/docs/decisions/0009-refuse-to-start-rather-than-boot-a-doubtful-index.md
// [ADR 0015]: https://github.com/juthoff/Media-Player/blob/main/docs/decisions/0015-seal-the-index-pools-once-open-has-filled-them.md
package storage
