package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// timeLayout is how timestamps are stored: RFC 3339 in UTC, to the second.
//
// It sorts lexicographically, so an index on a timestamp column orders
// correctly, and it is exactly what the API emits, so nothing converts on the
// way out. Seconds rather than nanoseconds because the contract's date-time
// fields carry no sub-second precision — storing more than is read back would
// make a value that has been round-tripped compare unequal to itself.
const timeLayout = "2006-01-02T15:04:05Z"

// writtenAtLayout is how progress.written_at is stored (#1388): like
// timeLayout, but to the millisecond and always with three digits, so the
// fixed width keeps text order equal to time order for samples a player takes
// within one second.
const writtenAtLayout = "2006-01-02T15:04:05.000Z"

// qualifyColumns returns a comma-separated column list with every column
// qualified against alias, in the order given and joined by ", ": what a join
// selects where the bare list would be ambiguous (#1400). The whitespace a
// list is laid out with is dropped, so a constant wrapped over several lines
// qualifies the same as one written on a single line.
//
//	qualifyColumns("p", "user_id, item_id") // "p.user_id, p.item_id"
func qualifyColumns(alias, columns string) string {
	// INVARIANT: columns holds bare column names only. An entry with a comma of
	// its own, such as COALESCE(a, b), would be split inside the call.
	names := strings.Split(columns, ",")
	for i, name := range names {
		names[i] = alias + "." + strings.TrimSpace(name)
	}
	return strings.Join(names, ", ")
}

// formatWrittenAt renders a client's sample time for storage, in UTC and
// truncated to the millisecond; the zero time, meaning none was sent, is NULL.
// Text order is time order only for four-digit years, a range its one caller,
// ProgressRepo.Upsert, holds at both ends before it formats anything (#1399).
func formatWrittenAt(t time.Time) sql.NullString {
	if t.IsZero() {
		return sql.NullString{}
	}
	return sql.NullString{
		String: t.UTC().Truncate(time.Millisecond).Format(writtenAtLayout),
		Valid:  true,
	}
}

// parseWrittenAt reads a stored progress.written_at back; NULL is the zero
// time. Its failure means the index row is damaged, as parseTime's does.
func parseWrittenAt(v sql.NullString) (time.Time, error) {
	if !v.Valid {
		return time.Time{}, nil
	}
	t, err := time.Parse(writtenAtLayout, v.String)
	if err != nil {
		return time.Time{}, fmt.Errorf("reading a stored sample time: %w", err)
	}
	return t, nil
}

// storedTime is t as storage keeps it: in UTC and truncated to the second, the
// one statement of that rule. formatTime renders through it, and a repository
// returns a timestamp it just wrote through it, so the value a caller gets back
// compares equal to the same row read back later.
func storedTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// formatTime renders t for storage, as storedTime has it.
func formatTime(t time.Time) string {
	return storedTime(t).Format(timeLayout)
}

// parseTime reads a stored timestamp back. Its failure means the index row is
// damaged, never that a caller passed something bad, which is what tells a
// caller this is a fault to report rather than a request to refuse.
func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		// *time.ParseError's own text includes s, so this does carry the stored
		// value out of the package despite coming from the database rather than
		// from a caller. Harmless in practice — internalError never renders an
		// error it receives, only logs it — but not a guarantee to claim here.
		return time.Time{}, fmt.Errorf("reading a stored timestamp: %w", err)
	}
	return t, nil
}

// The helpers below convert between the pointer fields of the domain types —
// where nil means the scanner has nothing to record — and the sql.Null* values
// the driver reads and writes. They exist so that no repository has to spell
// out the same four-line conversion per nullable column, of which the schema
// has more than twenty.

// nullString wraps a value for writing.
func nullString(v *string) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *v, Valid: true}
}

// stringPtr unwraps a value that was read.
func stringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

// nullInt64 wraps a value for writing.
func nullInt64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

// int64Ptr unwraps a value that was read.
func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

// nullInt wraps an int for writing. SQLite has one integer type, so int and
// int64 differ only in what the domain type declares.
func nullInt(v *int) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

// intPtr unwraps an integer that was read into an int.
func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

// nullFloat64 wraps a value for writing.
func nullFloat64(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

// float64Ptr unwraps a value that was read.
func float64Ptr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}

// nullBool wraps a value for writing. Booleans are stored as 0 or 1 under a
// CHECK constraint, SQLite having no boolean type of its own.
func nullBool(v *bool) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	n := int64(0)
	if *v {
		n = 1
	}
	return sql.NullInt64{Int64: n, Valid: true}
}

// boolPtr unwraps a stored 0 or 1 that was read.
func boolPtr(v sql.NullInt64) *bool {
	if !v.Valid {
		return nil
	}
	b := v.Int64 != 0
	return &b
}

// nullTime wraps a timestamp for writing, in the stored layout.
func nullTime(v *time.Time) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: formatTime(*v), Valid: true}
}

// timePtr unwraps a stored timestamp that was read.
func timePtr(v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, err := parseTime(v.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// queryAll runs query with args against q and returns every row it yields,
// each read by scan, in the order the query returned them — nil, not an empty
// slice, when it returned none. It is the one loop every listing that collects
// its rows into a slice shares: rows are closed before it returns, and
// rows.Err is checked once the loop has ended, so an iteration the driver cut
// short is a failure rather than a shorter result.
//
// Errors come back exactly as QueryContext, scan or rows.Err reported them,
// neither translated nor wrapped, and never beside the rows read before them.
// A listing on the reader pool wraps and translates that one error itself, in
// its own words, which covers all three exits at once; one inside a
// transaction hands it back as it is for writeTx to translate.
func queryAll[T any](ctx context.Context, q queryer, scan func(rowScanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var all []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return all, nil
}

// existingIdentity is the identity lookup the movie, series, season and episode
// Upserts share: query, run with args inside tx, selects the id and added_at
// of the row the title's natural key names, if there is one.
//
// A miss mints an id under prefix and takes now as addedAt; a hit returns the
// stored id and its parsed added_at. existed says the row was there with an id
// that is not empty, which is what replaceGenres needs to know: whether the
// title may already own genre rows. Errors come back as the driver or parseTime
// reported them, neither translated nor wrapped, for writeTx to translate.
func existingIdentity(
	ctx context.Context,
	tx *sql.Tx,
	prefix string,
	now time.Time,
	query string,
	args ...any,
) (id string, addedAt time.Time, existed bool, err error) {
	var existingID, existingAddedAt string
	err = tx.QueryRowContext(ctx, query, args...).Scan(&existingID, &existingAddedAt)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return library.NewID(prefix), now, false, nil
	case err != nil:
		return "", time.Time{}, false, err
	}
	if addedAt, err = parseTime(existingAddedAt); err != nil {
		return "", time.Time{}, false, err
	}
	return existingID, addedAt, existingID != "", nil
}
