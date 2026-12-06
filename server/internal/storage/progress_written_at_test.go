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
// on its title, so scenarios 1 to 9 seed no title: the rule is about the
// progress row alone. Scenario 10 reads through ListEpisodesBySeries, which
// joins on the episode, so it seeds a series with two episodes.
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
//  10. ListEpisodesBySeries reads every field back, WrittenAt included, for a
//     position stored with a writtenAt and one stored without — checks: UserID,
//     ItemType, ItemID, PositionSeconds, DurationSeconds, Completed, UpdatedAt
//     and WrittenAt of each listed row, against what was written (#1400: the
//     prefixed column list that query selects must keep scanProgress's order)
//  11. a writtenAt one millisecond before 1970 is refused and no row is created
//     — checks: Upsert's error against ErrWrittenAtRange with errors.Is, and
//     Get's error against ErrNotFound afterwards (#1399)
//  12. a writtenAt before year 1 in UTC, whose stored text would not be fixed
//     width, is refused the same way — checks: as 11
//  13. a refused writtenAt over an existing row, stamped or not, leaves it
//     untouched — checks: Upsert's error against ErrWrittenAtRange, and
//     PositionSeconds, Completed and WrittenAt read back through Get as the
//     stored row's
//  14. exactly 1970-01-01T00:00:00Z, the lower bound, is accepted — checks:
//     the returned and the read-back PositionSeconds and WrittenAt
//  15. MinWrittenAt, the lower bound storage and the handler both compare
//     against, is 1970-01-01T00:00:00Z — checks: storage.MinWrittenAt with
//     Equal against a time built here, not from the constant (#1419)
//
// Scenarios 11 to 14 run their own index each, like the rest: the lower bound
// on WrittenAt is storage's to hold, not only the handler's, because the text
// comparison that orders writes is time order only for four-digit years.
// Scenario 15 opens no index. Scenarios 11 and 14 already pin Upsert's
// behaviour on either side of 1970, so together with 15 they pin it on either
// side of MinWrittenAt, and no scenario repeats them against the constant.
//
// Out of scope:
//   - The handler that turns a request's writtenAt into Progress.WrittenAt and
//     the status it answers a stale write with; handlers_test.go covers both.
//   - The migration on its own. It has no Go declarations; these scenarios are
//     what exercise its column, as repository_test.go's header explains for
//     every other migration.
package storage_test

import (
	"errors"
	"strconv"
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

// TestProgressWrittenAtListEpisodesBySeries checks that ListEpisodesBySeries
// reads every Progress field back as written, WrittenAt included. See the file
// header, scenario 10.
func TestProgressWrittenAtListEpisodesBySeries(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
	dark := seedSeries(t, db, serien.ID, "Dark")
	season := seedSeason(t, db, dark.ID, 1)

	// Every numeric field differs between the rows and from each other, so a
	// column list whose order no longer matches scanProgress's reads a wrong
	// value into some field rather than an equal one by chance.
	tests := []struct {
		name string
		// episode is the episode's number in season 1, which also names it.
		episode int
		// position is the PositionSeconds written.
		position float64
		// duration is the DurationSeconds written.
		duration float64
		// completed is the Completed flag written.
		completed bool
		// writtenAt is the WrittenAt written; the zero time sends none.
		writtenAt time.Time
	}{
		{
			name:      "a position stored with a writtenAt reads it back to the millisecond",
			episode:   1,
			position:  1800,
			duration:  2700,
			completed: true,
			writtenAt: writtenAtBase,
		},
		{
			name:     "a position stored without a writtenAt reads back the zero time",
			episode:  2,
			position: 600,
			duration: 3000,
		},
	}

	// written maps each episode's identifier to what Upsert answered for it,
	// whose UpdatedAt is the stored one the listing must repeat.
	written := make(map[string]library.Progress, len(tests))
	// episodeIDs is each scenario's episode identifier, by scenario name.
	episodeIDs := make(map[string]string, len(tests))
	for _, tc := range tests {
		episode := seedEpisode(t, db, serien.ID, dark.ID, season.ID, 1, tc.episode,
			"Folge "+strconv.Itoa(tc.episode))
		stored, err := db.Progress().Upsert(t.Context(), library.Progress{
			UserID:          library.HouseholdUserID,
			ItemType:        library.ItemEpisode,
			ItemID:          episode.ID,
			PositionSeconds: tc.position,
			DurationSeconds: tc.duration,
			Completed:       tc.completed,
			WrittenAt:       tc.writtenAt,
		})
		if err != nil {
			t.Fatalf("Upsert() for episode %d = %v, want nil", tc.episode, err)
		}
		written[episode.ID] = stored
		episodeIDs[tc.name] = episode.ID
	}

	listed, err := db.Progress().ListEpisodesBySeries(t.Context(), library.HouseholdUserID, dark.ID)
	if err != nil {
		t.Fatalf("ListEpisodesBySeries() = %v, want nil", err)
	}
	byID := make(map[string]library.Progress, len(listed))
	for _, progress := range listed {
		byID[progress.ItemID] = progress
	}
	if len(listed) != len(tests) || len(byID) != len(tests) {
		t.Fatalf("ListEpisodesBySeries() returned %+v, want the %d positions recorded in Dark", listed, len(tests))
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: UserID, ItemType, ItemID, PositionSeconds,
			// DurationSeconds, Completed, UpdatedAt and WrittenAt of the listed row.
			id := episodeIDs[tc.name]
			got, ok := byID[id]
			if !ok {
				t.Fatalf("ListEpisodesBySeries() does not list episode %d (%q)", tc.episode, id)
			}

			if got.UserID != library.HouseholdUserID {
				t.Errorf("UserID = %q, want %q", got.UserID, library.HouseholdUserID)
			}
			if got.ItemType != library.ItemEpisode {
				t.Errorf("ItemType = %q, want %q", got.ItemType, library.ItemEpisode)
			}
			if got.ItemID != id {
				t.Errorf("ItemID = %q, want %q", got.ItemID, id)
			}
			if got.PositionSeconds != tc.position {
				t.Errorf("PositionSeconds = %v, want %v", got.PositionSeconds, tc.position)
			}
			if got.DurationSeconds != tc.duration {
				t.Errorf("DurationSeconds = %v, want %v", got.DurationSeconds, tc.duration)
			}
			if got.Completed != tc.completed {
				t.Errorf("Completed = %t, want %t", got.Completed, tc.completed)
			}
			if want := written[id].UpdatedAt; got.UpdatedAt.IsZero() || !got.UpdatedAt.Equal(want) {
				t.Errorf("UpdatedAt = %v, want the stored %v", got.UpdatedAt, want)
			}
			if want := storedWrittenAt(tc.writtenAt); !got.WrittenAt.Equal(want) {
				t.Errorf("WrittenAt = %v, want %v", got.WrittenAt, want)
			}
		})
	}
}

// writtenAtEpoch is the earliest WrittenAt storage accepts, 1970-01-01T00:00:00Z
// (#1399).
var writtenAtEpoch = time.Unix(0, 0).UTC()

// TestProgressWrittenAtRange checks that Upsert refuses a WrittenAt before
// 1970 with ErrWrittenAtRange and writes nothing. See the file header,
// scenarios 11 to 13.
func TestProgressWrittenAtRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stored is the write already stored before the refused one; nil seeds
		// no row.
		stored *progressWrite
		// refused is the write Upsert must refuse.
		refused progressWrite
	}{
		{
			name:    "a writtenAt one millisecond before 1970 is refused and no row is created",
			refused: progressWrite{position: 120, writtenAt: writtenAtEpoch.Add(-time.Millisecond)},
		},
		{
			// Go renders year -1 as "-0001", five characters where the layout
			// has four, so its text no longer sorts as its time does.
			name:    "a writtenAt before year 1 is refused and no row is created",
			refused: progressWrite{position: 120, writtenAt: time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)},
		},
		{
			// The stored row differs from the refused write in every checked
			// field, so a write that landed even partly shows up.
			name:    "a refused writtenAt over an existing stamped row leaves it untouched",
			stored:  &progressWrite{position: 600, completed: true, writtenAt: writtenAtBase},
			refused: progressWrite{position: 120, writtenAt: writtenAtEpoch.Add(-time.Millisecond)},
		},
		{
			// Over an unstamped row the ordering rule would apply the write, so
			// only the refusal keeps this row as it was: the stamped case above
			// is held by the ordering alone even without the range check.
			name:    "a refused writtenAt over an existing unstamped row leaves it untouched",
			stored:  &progressWrite{position: 600, completed: true},
			refused: progressWrite{position: 120, writtenAt: writtenAtEpoch.Add(-time.Millisecond)},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Upsert's error against ErrWrittenAtRange; then
			// Get's error against ErrNotFound when nothing was stored, or the
			// read-back PositionSeconds, Completed and WrittenAt when a row was.
			t.Parallel()

			db := openIndex(t)
			if tc.stored != nil {
				upsertWritten(t, db, *tc.stored)
			}

			// Called directly rather than through upsertWritten, which fails
			// the test on the error this scenario expects.
			_, err := db.Progress().Upsert(t.Context(), library.Progress{
				UserID:          library.HouseholdUserID,
				ItemType:        library.ItemMovie,
				ItemID:          orderedItemID,
				PositionSeconds: tc.refused.position,
				DurationSeconds: 5400,
				Completed:       tc.refused.completed,
				WrittenAt:       tc.refused.writtenAt,
			})
			if !errors.Is(err, storage.ErrWrittenAtRange) {
				t.Errorf("Upsert() written at %v = %v, want ErrWrittenAtRange", tc.refused.writtenAt, err)
			}

			if tc.stored == nil {
				read, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, orderedItemID)
				if !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("Get() after the refused write = %+v, %v; want ErrNotFound", read, err)
				}
				return
			}

			read := readWritten(t, db)
			if read.PositionSeconds != tc.stored.position {
				t.Errorf("Get() PositionSeconds = %v, want the stored %v", read.PositionSeconds, tc.stored.position)
			}
			if read.Completed != tc.stored.completed {
				t.Errorf("Get() Completed = %t, want the stored %t", read.Completed, tc.stored.completed)
			}
			if want := storedWrittenAt(tc.stored.writtenAt); !read.WrittenAt.Equal(want) {
				t.Errorf("Get() WrittenAt = %v, want the stored %v", read.WrittenAt, want)
			}
		})
	}
}

// TestProgressWrittenAtEpoch checks that Upsert accepts the lower bound itself,
// 1970-01-01T00:00:00Z. See the file header, scenario 14.
func TestProgressWrittenAtEpoch(t *testing.T) {
	t.Parallel()

	t.Run("exactly 1970-01-01T00:00:00Z is accepted and stored", func(t *testing.T) {
		// Attributes checked: the returned and the read-back PositionSeconds and
		// WrittenAt of a write stamped with the epoch.
		t.Parallel()

		db := openIndex(t)
		returned := upsertWritten(t, db, progressWrite{position: 120, writtenAt: writtenAtEpoch})
		read := readWritten(t, db)

		for _, got := range []struct {
			what     string
			progress library.Progress
		}{
			{"Upsert() returned", returned},
			{"Get() read back", read},
		} {
			if got.progress.PositionSeconds != 120 {
				t.Errorf("%s PositionSeconds = %v, want 120", got.what, got.progress.PositionSeconds)
			}
			if !got.progress.WrittenAt.Equal(writtenAtEpoch) {
				t.Errorf("%s WrittenAt = %v, want %v", got.what, got.progress.WrittenAt, writtenAtEpoch)
			}
		}
	})
}

// TestProgressMinWrittenAt checks that the exported lower bound on WrittenAt
// is the first moment of 1970. See the file header, scenario 15.
func TestProgressMinWrittenAt(t *testing.T) {
	t.Parallel()

	t.Run("MinWrittenAt is 1970-01-01T00:00:00Z", func(t *testing.T) {
		// Attributes checked: storage.MinWrittenAt, compared with Equal so its
		// location does not matter, only the instant.
		t.Parallel()

		// Built from a calendar date rather than time.Unix(0, 0), the form the
		// constant replaces, so the two are independent.
		want := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		if !storage.MinWrittenAt.Equal(want) {
			t.Errorf("storage.MinWrittenAt = %v, want %v", storage.MinWrittenAt, want)
		}
	})
}
