// export_test.go holds the log-reading helpers and the log-message constant
// both halves of this package's tests use, and exposes them to the external
// storage_test package.
//
// The in-package tests in tighten_unix_test.go call tightenIndexFile and
// tightenDataDir directly; storage_unix_test.go reaches the same functions
// through Open from package storage_test. Both read the level of a record back
// out of a slog.TextHandler, and until this file each side carried its own copy
// of the loop that does it — a _test.go file in package storage_test cannot see
// an unexported helper, and the one that can is the in-package file the
// external one has no access to. Declared here rather than in
// tighten_unix_test.go because that file is build-tagged unix and this one is
// not, and an untagged export of a tagged declaration stops compiling the day
// the package is tested anywhere else.
//
// It also re-exports the id-list chunk size, for the scenarios that seed a
// batch one past it.
//
// The second half of the file is the repository methods only this package's
// tests call (#1475): the one-row writes they stage a fixture with, and the
// reads they check a row through. Nothing the server ships called any of them
// — the scanner writes and tombstones in batches, and the API reads through
// the filtered listings — so they were taken off the repositories and live
// here, declared on the same receivers, which is why no test in this directory
// had to change to keep using them. Each upsert runs the very body its batch
// counterpart runs per row, Tombstone issues the UPDATE TombstoneMany issues
// for one id, and each read selects through the column list and
// scan function the shipped reads share, so a scenario that goes through one
// of these still exercises shipped code. Tests in other packages cannot see a
// _test.go file; the three of these they need have their own form in
// internal/storage/storagetest, built on the exported batch calls.
//
// The _test.go suffix keeps all of it out of every non-test build.
package storage

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// dataDirOpenFailed is the warning tightenDataDir logs when it cannot open the
// data directory, matched by every scenario on either side of the package
// boundary that reaches the fallback behind it.
//
// It starts at "the data directory" rather than at the phrase after it, and that
// is the whole reason it is a constant instead of a literal at each site.
// tightenIndexFile warns that "the index could not be opened to check its
// permissions" in otherwise identical words, so a matcher beginning at "could
// not be opened" is satisfied by a line about a different file — and in a
// scenario whose subject is the directory, that is a matcher which can pass
// while the directory was never examined at all.
const dataDirOpenFailed = "the data directory could not be opened"

// DataDirOpenFailed exposes dataDirOpenFailed to the external storage_test
// package, so both halves of the tests match the one copy (#735).
const DataDirOpenFailed = dataDirOpenFailed

// RecordsAt exposes recordsAt to the external storage_test package.
var RecordsAt = recordsAt

// RecordCarrying exposes recordCarrying to the external storage_test package.
var RecordCarrying = recordCarrying

// AnyPresent exposes anyPresent to the external storage_test package, so
// scenario 267 in storage_unix_test.go can reach the cases Open's own scenarios
// 263 to 266 cannot stage through a data directory: a path os.Lstat fails on
// for a reason other than its absence, an empty list, and a present path
// listed after absent ones (#736).
var AnyPresent = anyPresent

// TombstoneManyChunkSize exposes tombstoneManyChunkSize to the external
// storage_test package, so a scenario about a batch one past a chunk of ids
// sizes it from the constant the chunking reads rather than restating its
// value, and keeps straddling the boundary if that value ever moves (#1477).
const TombstoneManyChunkSize = tombstoneManyChunkSize

// recordsAt returns the lines in a text-handler log written at level.
//
// The level is the whole of issue 734: the same repair is right on a fresh
// install and on a restored backup, and what differs is whether it is worth an
// operator's attention. A substring check on the message cannot tell those
// apart, so scenarios 235 to 243 read the level slog.TextHandler writes as
// level=INFO or level=WARN at the front of each record.
func recordsAt(logged *bytes.Buffer, level slog.Level) []string {
	var found []string
	for _, line := range strings.Split(logged.String(), "\n") {
		if strings.Contains(line, "level="+level.String()+" ") {
			found = append(found, line)
		}
	}
	return found
}

// recordCarrying reports whether any of records contains want.
//
// Used with a path-and-mode pair, for scenario 14's reason: the four index
// names share a prefix, so the pair is what makes a record the one about the
// path the scenario staged.
func recordCarrying(records []string, want string) bool {
	for _, record := range records {
		if strings.Contains(record, want) {
			return true
		}
	}
	return false
}

// Upsert writes one file, minting an identifier for one the index has not seen
// at that location and reusing the existing one otherwise — the one-row form
// of UpsertMany, for a scenario staging a single row.
//
// It runs upsertMediaFileOne, the body UpsertMany runs per row, in a
// transaction of its own, so UpsertMany's contract — the identifier and
// created_at surviving a re-probe, a tombstoned row resurrected, the tracks
// synced when TracksProbed is set — is what a scenario observes through it.
func (r *MediaFileRepo) Upsert(ctx context.Context, file library.MediaFile) (library.MediaFile, error) {
	var stored library.MediaFile

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		stored, err = upsertMediaFileOne(ctx, tx, file, time.Now())
		return err
	})
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("writing an indexed file: %w", err)
	}
	return stored, nil
}

// GetByLocation returns the file at a path under a root, without its tracks,
// or ErrNotFound.
//
// Deliberately unfiltered on deleted_at, as ListByLibrary is: it is how a
// scenario reads a tombstoned row back by the path it was indexed at.
func (r *MediaFileRepo) GetByLocation(ctx context.Context, libraryID, relativePath string) (library.MediaFile, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE library_id = ? AND relative_path = ?`,
		libraryID, relativePath)

	file, err := scanMediaFile(row)
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	return file, nil
}

// Tombstone marks one file as no longer found — the one-row form of
// TombstoneMany, for a scenario staging a single vanished file. Tombstoning
// one that is not there, or one already tombstoned, is not an error.
func (r *MediaFileRepo) Tombstone(ctx context.Context, id string) error {
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// AND deleted_at IS NULL for TombstoneMany's reason: a repeat call must
		// not move the timestamp of the first absence.
		_, err := tx.ExecContext(ctx,
			`UPDATE media_file SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`,
			formatTime(time.Now()), id)
		return err
	})
	if err != nil {
		return fmt.Errorf("tombstoning an indexed file: %w", err)
	}
	return nil
}

// Upsert writes one episode, keyed on the media file it plays from — the
// one-row form of UpsertMany, for a scenario staging a single row.
//
// It runs upsertOne, the body UpsertMany runs per row, in a transaction of its
// own. Unlike UpsertMany, a conflict takes the whole call with it: the
// transaction rolls back, nothing is written, and the error wraps ErrConflict.
func (r *EpisodeRepo) Upsert(ctx context.Context, episode library.Episode) (library.Episode, error) {
	var stored library.Episode

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		stored, err = upsertOne(ctx, tx, episode, time.Now())
		return err
	})
	if err != nil {
		return library.Episode{}, fmt.Errorf("writing an episode: %w", err)
	}
	return stored, nil
}

// ListBySeason returns a season's episodes, ordered by resolved episode
// number rather than by filename, excluding one whose file is currently
// tombstoned — the per-season slice of ListBySeries, filtered on the same
// terms, for a scenario that has a season identifier in hand.
func (r *EpisodeRepo) ListBySeason(ctx context.Context, seasonID string) ([]library.Episode, error) {
	return r.list(ctx, `e.season_id = ?`, `
		SELECT `+episodeSelectColumns+`
		FROM episode e
		JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		WHERE e.season_id = ?
		ORDER BY e.episode_number`,
		seasonID)
}

// Get returns one season by identifier, or ErrNotFound.
//
// Deliberately unfiltered on tombstone state, unlike ListBySeries: a season
// whose episode rows are all tombstoned still comes back from here, with the
// live-only EpisodeCount seasonColumns computes. That is what a scenario reads
// it for — to tell "the row is gone" from "nothing under it currently plays",
// which the filtered listing answers the same way.
func (r *SeasonRepo) Get(ctx context.Context, id string) (library.Season, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+seasonColumns+` FROM season s WHERE s.id = ?`, id)

	season, err := scanSeason(row)
	if err != nil {
		return library.Season{}, fmt.Errorf("reading a season: %w", translate(err))
	}
	return season, nil
}

// ListByLibrary returns every season under a root with its EpisodeCount,
// grouped by series and ordered by season number within each —
// ListByLibraryLean with the count, and the reference the scenarios hold that
// leaner listing's rows and order against.
//
// Unfiltered on tombstone state, like ListByLibraryLean: it lists every season
// row under the root, with only its EpisodeCount reading live episodes.
func (r *SeasonRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.Season, error) {
	return r.list(ctx, scanSeason,
		`SELECT `+seasonColumns+` FROM season s
		  WHERE s.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
		  ORDER BY s.series_id, s.number`,
		libraryID)
}

// ListUnfinished returns a profile's unfinished positions, most recently
// watched first, at most limit of them, as the progress table alone can
// answer it.
//
// It joins nothing, so unlike ListContinueWatching it does not drop a position
// whose title has gone or whose file is tombstoned (#98) — which is what a
// scenario reads it for: to show a position is still recorded while the shelf
// leaves it out. A zero limit selects the package's default page size and
// NoLimit returns every row, on ListContinueWatching's terms.
func (r *ProgressRepo) ListUnfinished(ctx context.Context, userID string, limit int) ([]library.Progress, error) {
	if limit == 0 {
		limit = defaultContinueWatchingLimit
	}

	all, err := queryAll(ctx, r.db.reader, scanProgress,
		`SELECT `+progressColumns+` FROM progress
		 WHERE user_id = ? AND completed = 0
		 ORDER BY updated_at DESC
		 LIMIT ?`,
		userID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}
	return all, nil
}

// User is a row of the user table: a profile that playback progress belongs
// to. Only tests read one. The server never does — every handler names
// library.HouseholdUserID itself — so the type lives here rather than in
// internal/library.
type User struct {
	// ID is the opaque identifier progress rows reference.
	ID string
	// Name is the display name of the profile.
	Name string
	// CreatedAt is when the profile was created.
	CreatedAt time.Time
}

// UserRepo reads the profiles playback progress belongs to, for the scenarios
// that check the row the first migration inserts.
//
// It has no write method, and that is not an omission. The one profile that
// exists is inserted by the first migration, precisely so that nothing has to
// create it at startup and progress has a referent from the moment the schema
// does.
type UserRepo struct {
	// db is the open index.
	db *DB
}

// Users returns the repository for profiles.
func (db *DB) Users() *UserRepo { return &UserRepo{db: db} }

// Household returns the single profile every paired device shares today, the
// row library.HouseholdUserID names.
func (r *UserRepo) Household(ctx context.Context) (User, error) {
	return r.Get(ctx, library.HouseholdUserID)
}

// Get returns one profile by identifier, or ErrNotFound.
func (r *UserRepo) Get(ctx context.Context, id string) (User, error) {
	var (
		user      User
		createdAt string
	)
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT id, name, created_at FROM user WHERE id = ?`, id).
		Scan(&user.ID, &user.Name, &createdAt)
	if err != nil {
		return User{}, fmt.Errorf("reading a profile: %w", translate(err))
	}

	if user.CreatedAt, err = parseTime(createdAt); err != nil {
		return User{}, fmt.Errorf("reading a profile: %w", err)
	}
	return user, nil
}
