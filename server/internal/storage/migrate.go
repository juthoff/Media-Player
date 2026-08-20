package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
)

// migrationNamePattern is the filename every migration must match: four digits,
// an underscore, then a lowercase description.
//
// Validating it turns the numbering convention into a mechanism instead of a
// habit. It catches the two realistic accidents — an editor leaving
// 0001_initial_schema.sql.bak beside the original, and a file named with a
// hyphen that sorts differently from its neighbours — before either can be
// half-applied to somebody's index.
var migrationNamePattern = regexp.MustCompile(`^[0-9]{4}_[a-z0-9_]+\.sql$`)

// createSchemaMigration creates the table recording what has been applied.
//
// It lives here rather than in a .sql file because it is the thing that records
// .sql files: a migration that created it would have to be recorded in a table
// that did not exist yet. This is the one statement in the server allowed to
// use IF NOT EXISTS.
//
// version is the full filename rather than a bare number, so that reading the
// table on the Pi answers "which migrations have run" directly, in the same
// vocabulary as the directory listing.
const createSchemaMigration = `
CREATE TABLE IF NOT EXISTS schema_migration (
  version    TEXT NOT NULL PRIMARY KEY,
  checksum   TEXT NOT NULL,
  applied_at TEXT NOT NULL
) STRICT`

// Applied records one migration this process ran.
type Applied struct {
	// Version is the migration's filename.
	Version string
	// Duration is how long applying it took.
	Duration time.Duration
}

// Migrate applies every migration in fsys that has not been applied yet, in
// filename order, each inside its own transaction. It returns the ones it ran,
// which is empty on every start after the first.
//
// fsys is a parameter rather than a direct reference to the embedded
// filesystem so that the failure cases — a bad filename, a duplicate prefix, a
// checksum that moved, an index recording a migration this build does not have,
// a migration that fails halfway — can be exercised against an in-memory
// filesystem without shipping broken SQL in the binary.
//
// db is the writer pool: migrations are writes, and there is exactly one of
// them running because migration happens before the server binds a listener.
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, logger *slog.Logger) ([]Applied, error) {
	if _, err := db.ExecContext(ctx, createSchemaMigration); err != nil {
		return nil, fmt.Errorf("preparing the migration table: %w", err)
	}

	names, err := migrationNames(fsys)
	if err != nil {
		return nil, err
	}

	recorded, err := recordedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}

	// Reconciled before anything is applied rather than after the loop. A build
	// that merely lags applies nothing either way, so the placement would not
	// show; a build whose set diverged — its own 0004 beside an index that
	// already ran someone else's 0002 — would otherwise write a migration into a
	// schema from a lineage it knows nothing about and report afterwards.
	//
	// Naming every version rather than the first is what tells an operator which
	// build the index came from. What the message must not do is name the cause:
	// a rollback, a diverged branch and a renamed file all arrive here
	// indistinguishable, and "started by a newer server" sends whoever renamed
	// one looking for a build that does not exist. The advice matters here for
	// the same reason it does below — the fastest thing that makes this binary
	// start is deleting the index, and that takes the watch progress with it.
	if unknown := unknownMigrations(names, recorded); len(unknown) > 0 {
		return nil, fmt.Errorf(
			"the index records migrations this build does not have (%s): it was migrated by a build "+
				"with a different set, so restore that build or the missing files rather than deleting "+
				"the index, which would take the watch progress with it",
			strings.Join(unknown, ", "))
	}

	var applied []Applied
	for _, name := range names {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("reading migration %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		checksum := hex.EncodeToString(sum[:])

		if previous, ok := recorded[name]; ok {
			if previous != checksum {
				// Refusing to start is the point. The alternative is a database
				// in a state no version of the code expects, with no history to
				// reconcile it against. Say what to do about it, because the
				// obvious workaround — delete the index and rescan — is the one
				// that destroys the watch progress a rescan cannot rebuild.
				return nil, fmt.Errorf(
					"migration %s has changed since it was applied: add a new migration instead of editing one that has run", name)
			}
			continue
		}

		started := time.Now()
		if err := applyOne(ctx, db, name, string(body), checksum); err != nil {
			return nil, err
		}
		elapsed := time.Since(started)

		// Milliseconds rather than the duration itself: slog's JSON handler
		// renders a time.Duration as a bare nanosecond count, which is not a
		// number anyone reads correctly at a glance.
		logger.InfoContext(ctx, "applied migration",
			"version", name, "duration_ms", elapsed.Milliseconds())
		applied = append(applied, Applied{Version: name, Duration: elapsed})
	}

	return applied, nil
}

// applyOne runs one migration and records it, in a single transaction.
//
// Both halves share the transaction on purpose: SQLite's DDL is transactional,
// so a failure rolls back the schema change and the tracking row together and
// "applied" cannot diverge from "recorded". That is also why the migrations
// themselves never use CREATE TABLE IF NOT EXISTS — it would make a migration
// that half-applied look like a success on the next start, which is precisely
// the state this arrangement exists to make impossible.
func applyOne(ctx context.Context, db *sql.DB, name, body, checksum string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("applying migration %s: %w", name, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once the transaction has committed

	if _, err := tx.ExecContext(ctx, body); err != nil {
		return fmt.Errorf("applying migration %s: %w", name, err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO schema_migration (version, checksum, applied_at) VALUES (?, ?, ?)`,
		name, checksum, formatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("recording migration %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing migration %s: %w", name, err)
	}
	return nil
}

// migrationNames returns the migration filenames in the order they are to be
// applied, having checked that the set is well formed.
func migrationNames(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("reading the migrations directory: %w", err)
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !migrationNamePattern.MatchString(name) {
			return nil, fmt.Errorf(
				"migration %s is not named NNNN_lowercase_description.sql", name)
		}
		names = append(names, name)
	}

	if len(names) == 0 {
		return nil, errNoMigrations
	}

	// fs.ReadDir already sorts, but ordering is a promise this function makes
	// to its caller rather than one it borrows, and this is where a reader
	// looks for it.
	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		// Two branches each adding a 0003_ is the realistic merge accident.
		// Filename order would resolve it silently, applying one and leaving
		// the other permanently pending.
		if names[i][:4] == names[i-1][:4] {
			return nil, fmt.Errorf(
				"migrations %s and %s share a number: renumber one before applying either",
				names[i-1], names[i])
		}
	}

	return names, nil
}

// recordedMigrations reads the versions already applied, mapped to the checksum
// each had when it ran.
func recordedMigrations(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT version, checksum FROM schema_migration`)
	if err != nil {
		return nil, fmt.Errorf("reading applied migrations: %w", err)
	}
	defer rows.Close()

	recorded := make(map[string]string)
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("reading applied migrations: %w", err)
		}
		recorded[version] = checksum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading applied migrations: %w", err)
	}
	return recorded, nil
}

// unknownMigrations returns the versions the database records that are not in
// names, sorted.
//
// It is the mirror of the checksum comparison in Migrate: that one catches a
// migration whose file moved under it, this one catches a migration that is not
// in the binary at all. The realistic cause is a rollback — an older build
// started against an index a newer one already migrated — and it is the worse
// of the two failures, because every migration that build knows about is
// recorded and matching, so without this it starts cleanly and the disagreement
// surfaces later, inside a request, against a table it cannot see.
//
// A linear scan over names, which is counted in single digits and read once at
// startup. Sorting matters because the result goes into an error message and a
// map's iteration order is random: the same two versions named in a different
// order on each start reads like two different faults.
func unknownMigrations(names []string, recorded map[string]string) []string {
	var unknown []string
	for version := range recorded {
		// Compared by filename, so renaming or deleting an applied migration is
		// indistinguishable from a rollback here — the append-only rule covers both.
		if !slices.Contains(names, version) {
			unknown = append(unknown, version)
		}
	}
	slices.Sort(unknown)
	return unknown
}

// errNoMigrations reports that there is nothing to apply. Every caller in this
// server passes the embedded filesystem, so an empty one means a build shipped
// without its schema — which has to fail loudly here rather than start on an
// empty database and report itself healthy.
var errNoMigrations = errors.New("storage: no migrations found")
