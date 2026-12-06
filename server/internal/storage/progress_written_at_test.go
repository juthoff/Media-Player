// Tests for ProgressRepo.Upsert's ordering of writes by the moment the client
// sampled the position, Progress.WrittenAt (#1388).
//
// A client reports its position every few seconds and gives up on a request
// that hangs; one it gave up on can still land after a newer one, and without
// an order key it would put the position back. The rule under test: a write is
// applied unless both it and the stored row carry a WrittenAt and its own is
// the older; a write without one is applied as it arrives and keeps the stored
// one; a WrittenAt ahead of the server's clock is read as the server's present.
// The
// stored form is fixed-width UTC milliseconds, so two times inside one
// millisecond are a tie, and a tie applies.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir(),
// one index per subtest so no two share a row. Progress carries no foreign key
// on its title, so no title is seeded: the rule is about the progress row alone.
//
// Scenarios:
//  1. an older writtenAt is ignored and Upsert returns the stored row — checks:
//     the returned PositionSeconds, Completed, WrittenAt and UpdatedAt, and
//     PositionSeconds, Completed and WrittenAt read back through Get
//  2. a writtenAt one millisecond older is ignored — checks: the same
//     attributes as 1, at the smallest difference the stored form can hold
//  3. a newer writtenAt applies — checks: the returned and the read-back
//     PositionSeconds, Completed and WrittenAt
//  4. an equal writtenAt applies — checks: as 3
//  5. an earlier time inside the same millisecond is a tie and applies —
//     checks: as 3
//  6. a write without writtenAt applies over one stored with it, and keeps the
//     stored writtenAt — checks: as 3, WrittenAt read back as the first's
//  7. a write with writtenAt applies over one stored without it — checks: as 3
//  8. neither write carries a writtenAt, so the last write wins — checks: as 3
//  9. a writtenAt ahead of the server's clock is stored as the server's
//     present, so the next write sampled now still applies — checks: the
//     returned and read-back WrittenAt of the future write against the clock
//     around the call, and the PositionSeconds and WrittenAt a write sampled
//     afterwards leaves behind
//
// Out of scope:
//   - The handler that turns a request's writtenAt into Progress.WrittenAt and
//     the status it answers a stale write with; handlers_test.go covers both.
//   - The migration on its own. It has no Go declarations; these scenarios are
//     what exercise its column, as repository_test.go's header explains for
//     every other migration.
package storage_test

import (
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// writtenAtBase is the moment the ordering scenarios measure from: in the past,
// so no clamping applies, and carrying a millisecond fraction, so a store that
// kept only seconds would make the one-millisecond scenarios tie.
var writtenAtBase = time.Date(2025, 8, 14, 20, 15, 0, 250*int(time.Millisecond), time.UTC)

// orderedItemID is the film every ordering scenario writes against. Progress
// carries no foreign key on its title, so it need not be indexed.
const orderedItemID = "mv_written_at"

// storedWrittenAt is what a WrittenAt looks like after a round trip: UTC,
// truncated to the millisecond. The zero time stays zero, standing for a row
// stored without one.
func storedWrittenAt(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Millisecond)
}

// progressWrite is one Upsert a scenario makes against orderedItemID.
type progressWrite struct {
	// position is the PositionSeconds written.
	position float64
	// completed is the Completed flag written.
	completed bool
	// writtenAt is the WrittenAt written; the zero time sends none.
	writtenAt time.Time
}

// upsertWritten writes one position for the household profile against
// orderedItemID and returns what Upsert answered, failing the test if the
// write errors.
func upsertWritten(t *testing.T, db *storage.DB, w progressWrite) library.Progress {
	t.Helper()

	stored, err := db.Progress().Upsert(t.Context(), library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        library.ItemMovie,
		ItemID:          orderedItemID,
		PositionSeconds: w.position,
		DurationSeconds: 5400,
		Completed:       w.completed,
		WrittenAt:       w.writtenAt,
	})
	if err != nil {
		t.Fatalf("Upsert() of position %v written at %v = %v, want nil", w.position, w.writtenAt, err)
	}
	return stored
}

// readWritten reads orderedItemID's stored position back through Get.
func readWritten(t *testing.T, db *storage.DB) library.Progress {
	t.Helper()

	read, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, orderedItemID)
	if err != nil {
		t.Fatalf("Get() = %v, want the stored position", err)
	}
	return read
}

// TestProgressWrittenAtOrdering checks that Upsert applies writes in the order
// their WrittenAt gives. See the file header for the scenario list.
func TestProgressWrittenAtOrdering(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// first is the write already stored.
		first progressWrite
		// second is the write that arrives after it.
		second progressWrite
		// want is what must be stored afterwards, and what the second Upsert
		// must return: second when it applies, first when it is ignored.
		want progressWrite
		// ignored is whether the second write must leave the row untouched,
		// which also means Upsert returns the first write's UpdatedAt.
		ignored bool
	}{
		{
			// The finished flag rides along to show the whole row is kept, not
			// only the position: a late in-progress write must not unmark a
			// title the viewer finished afterwards.
			name:    "an older writtenAt is ignored and the stored row returned",
			first:   progressWrite{position: 600, completed: true, writtenAt: writtenAtBase},
			second:  progressWrite{position: 120, writtenAt: writtenAtBase.Add(-time.Second)},
			want:    progressWrite{position: 600, completed: true, writtenAt: writtenAtBase},
			ignored: true,
		},
		{
			name:    "a writtenAt one millisecond older is ignored",
			first:   progressWrite{position: 600, writtenAt: writtenAtBase},
			second:  progressWrite{position: 120, writtenAt: writtenAtBase.Add(-time.Millisecond)},
			want:    progressWrite{position: 600, writtenAt: writtenAtBase},
			ignored: true,
		},
		{
			name:   "a newer writtenAt applies",
			first:  progressWrite{position: 600, writtenAt: writtenAtBase},
			second: progressWrite{position: 900, completed: true, writtenAt: writtenAtBase.Add(time.Second)},
			want:   progressWrite{position: 900, completed: true, writtenAt: writtenAtBase.Add(time.Second)},
		},
		{
			name:   "an equal writtenAt applies",
			first:  progressWrite{position: 600, writtenAt: writtenAtBase},
			second: progressWrite{position: 900, writtenAt: writtenAtBase},
			want:   progressWrite{position: 900, writtenAt: writtenAtBase},
		},
		{
			// Both store as .250: the stored form holds milliseconds, so the
			// sub-millisecond order is not one the server can see.
			name:   "an earlier time inside the same millisecond is a tie and applies",
			first:  progressWrite{position: 600, writtenAt: writtenAtBase.Add(600 * time.Microsecond)},
			second: progressWrite{position: 900, writtenAt: writtenAtBase.Add(100 * time.Microsecond)},
			want:   progressWrite{position: 900, writtenAt: writtenAtBase},
		},
		{
			// The stored writtenAt stays: clearing it would let a late,
			// older stamped write land over this one afterwards.
			name:   "a write without writtenAt applies over one stored with it and keeps its writtenAt",
			first:  progressWrite{position: 600, writtenAt: writtenAtBase},
			second: progressWrite{position: 120},
			want:   progressWrite{position: 120, writtenAt: writtenAtBase},
		},
		{
			name:   "a write with writtenAt applies over one stored without it",
			first:  progressWrite{position: 600},
			second: progressWrite{position: 120, writtenAt: writtenAtBase.Add(-24 * time.Hour)},
			want:   progressWrite{position: 120, writtenAt: writtenAtBase.Add(-24 * time.Hour)},
		},
		{
			name:   "neither write carries a writtenAt, so the last write wins",
			first:  progressWrite{position: 600},
			second: progressWrite{position: 120},
			want:   progressWrite{position: 120},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned PositionSeconds, Completed and
			// WrittenAt (and UpdatedAt for an ignored write), and the same three
			// read back through Get.
			t.Parallel()

			db := openIndex(t)
			first := upsertWritten(t, db, tc.first)
			returned := upsertWritten(t, db, tc.second)
			read := readWritten(t, db)

			wantWrittenAt := storedWrittenAt(tc.want.writtenAt)
			for _, got := range []struct {
				what     string
				progress library.Progress
			}{
				{"the second Upsert() returned", returned},
				{"Get() read back", read},
			} {
				if got.progress.PositionSeconds != tc.want.position {
					t.Errorf("%s PositionSeconds = %v, want %v", got.what, got.progress.PositionSeconds, tc.want.position)
				}
				if got.progress.Completed != tc.want.completed {
					t.Errorf("%s Completed = %t, want %t", got.what, got.progress.Completed, tc.want.completed)
				}
				if !got.progress.WrittenAt.Equal(wantWrittenAt) {
					t.Errorf("%s WrittenAt = %v, want %v", got.what, got.progress.WrittenAt, wantWrittenAt)
				}
			}

			// An ignored write touches nothing, so continue-watching's order key
			// stays where the write that counted put it.
			if tc.ignored && !returned.UpdatedAt.Equal(storedTime(first.UpdatedAt)) {
				t.Errorf("the ignored Upsert() returned UpdatedAt %v, want the stored row's %v",
					returned.UpdatedAt, storedTime(first.UpdatedAt))
			}
		})
	}
}

// TestProgressWrittenAtClamp checks that a WrittenAt ahead of the server's
// clock is stored as the server's present. See the file header, scenario 9.
func TestProgressWrittenAtClamp(t *testing.T) {
	t.Parallel()

	t.Run("a future writtenAt is clamped to the server's present", func(t *testing.T) {
		// Attributes checked: the returned and the read-back WrittenAt of a write
		// an hour ahead, against the clock read around the call; and the
		// PositionSeconds and WrittenAt stored after a write sampled afterwards.
		t.Parallel()

		db := openIndex(t)

		// A device whose clock runs an hour fast. Stored as it is, that time
		// would outrank every write any other device makes for the next hour.
		before := time.Now()
		future := upsertWritten(t, db, progressWrite{position: 600, writtenAt: before.Add(time.Hour)})
		after := time.Now()

		for _, got := range []struct {
			what      string
			writtenAt time.Time
		}{
			{"the future Upsert() returned", future.WrittenAt},
			{"Get() read back", readWritten(t, db).WrittenAt},
		} {
			if got.writtenAt.Before(storedWrittenAt(before)) || got.writtenAt.After(after) {
				t.Errorf("%s WrittenAt = %v, want the server's clock at the write, between %v and %v",
					got.what, got.writtenAt, storedWrittenAt(before), after)
			}
		}

		// Sampled no earlier than the clamped value was taken, so it is at
		// least equal to it and applies; unclamped, the stored hour-ahead time
		// would have it ignored.
		sampled := time.Now()
		upsertWritten(t, db, progressWrite{position: 120, writtenAt: sampled})

		read := readWritten(t, db)
		if read.PositionSeconds != 120 {
			t.Errorf("Get() PositionSeconds = %v after a write sampled now, want 120 — the "+
				"hour-ahead write was stored unclamped and locks out every later one", read.PositionSeconds)
		}
		if want := storedWrittenAt(sampled); !read.WrittenAt.Equal(want) {
			t.Errorf("Get() WrittenAt = %v, want %v", read.WrittenAt, want)
		}
	})
}
