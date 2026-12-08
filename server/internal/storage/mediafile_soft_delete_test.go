// Tests for the soft-delete half of internal/storage: MediaFileRepo's
// Tombstone, TombstoneMany, ClearTombstones and ReapTombstoned, and the
// tombstone filter every read path a household can reach gained alongside them
// — MovieRepo, EpisodeRepo, SeasonRepo, SeriesRepo and ProgressRepo.
//
// This is issue #98 and docs/decisions/0011. The whole of that decision is that
// a file the walk stops finding is marked rather than deleted, so the row that
// keeps its identifier — and with it every progress row joinable through the
// title playing from it — survives a mount being offline. Two obligations fall
// out of that and both are asserted here rather than described:
//
//   - Nothing a household can see may change. A tombstoned file's title has to
//     disappear from every listing exactly as it did when the cascade deleted
//     it outright, which means one filtered read per repository, each of which
//     is a separate query somebody has to have remembered to write.
//   - The scanner's own reads must stay unfiltered, because they are what
//     decides whether to resurrect a row at all. MediaFileRepo.Get,
//     MediaFileByLocation, ListByLibrary and MeasureByLibrary, MovieRepo's
//     ListIncludingTombstoned and EpisodeRepo's ListByLibraryIncludingTombstoned
//     are pinned here for that reason — a filter added to any of them would be
//     invisible to every other test in this package and would silently turn a
//     resurrection into a brand-new title.
//
// Scenarios 158 and 162 back-date deleted_at through runDirect rather than
// waiting: the stored layout is RFC 3339 to the second, so two calls inside one
// test are otherwise indistinguishable, and the reaping window this file
// asserts against is thirty days wide.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  154. a tombstone marks the row and changes nothing else about it — checks:
//     MediaFile.DeletedAt after TombstoneMany, and that ID, CreatedAt,
//     RelativePath, SizeBytes, ModTime, Container, VideoCodec, DurationSeconds,
//     Width, Height, Faststart, Playable, PlayabilityReason, ProbedAt and
//     UpdatedAt all read back as they were written
//  155. tombstoning a row that is already marked, or an identifier the index
//     never held, is not an error and moves nothing — checks: the error from
//     each call, and DeletedAt before and against after for the marked row
//  156. a file that comes back is resurrected in place rather than indexed
//     again — checks: the returned MediaFile.ID and CreatedAt against the
//     original, DeletedAt, that UpdatedAt moved, that the refreshed SizeBytes
//     and Container were stored, and that MeasureByLibrary still counts one row
//  157. ClearTombstones resurrects a row without re-probing it — checks:
//     DeletedAt after the call, ID, CreatedAt, UpdatedAt and SizeBytes
//     unchanged across it, the error for an empty batch and for an identifier
//     the index never held, and that a live row is left alone
//  158. every read the scanner reconciles from stays unfiltered — checks:
//     MediaFileRepo.Get, MediaFileByLocation, ListByLibrary and MeasureByLibrary
//     against a tombstoned row, MovieRepo.ListIncludingTombstoned and
//     EpisodeRepo.ListByLibraryIncludingTombstoned against theirs
//  159. a film whose file is tombstoned leaves every listing a household can
//     reach — checks: ErrNotFound from MovieRepo.Get, the identifiers
//     MovieRepo.List returns with and without a library filter, and that a
//     second film under the same root is untouched
//  160. an episode whose file is tombstoned leaves every listing a household can
//     reach — checks: ErrNotFound from EpisodeRepo.Get, the identifiers
//     ListBySeason and ListBySeries return, Season.EpisodeCount and
//     Series.EpisodeCount, and that a sibling episode is untouched
//  161. a season and series with only tombstoned episodes are hidden, not
//     pruned — checks: the season numbers SeasonRepo.ListBySeries reports and
//     their EpisodeCount, the count SeasonRepo.DeleteEmptyForLibrary returns
//     while the episode rows stand and again after ReapTombstoned has taken
//     them, ErrNotFound from SeriesRepo.Get, what SeriesRepo.List and
//     ListIncludingTombstoned return, Series.SeasonCount and EpisodeCount on
//     the hidden series, the surviving episode row count, and what
//     SeriesRepo.DeleteEmptyForLibrary removes once the seasons have gone
//  162. continue-watching drops a title whose file is tombstoned and takes it
//     back when the file returns — checks: the ItemIDs ListContinueWatching
//     returns before the tombstone, after it, and after the resurrection, that
//     ProgressRepo.Get still answers throughout, and that ListUnfinished never
//     drops the row
//  163. reaping removes only what has been marked long enough, and fires the
//     cascade the tombstone deferred — checks: the count ReapTombstoned
//     returns, which media_file rows survive it, ErrNotFound from
//     MovieRepo.Get and MediaFileRepo.Get for the reaped one,
//     ListIncludingTombstoned afterwards, that the progress row is still
//     readable through ProgressRepo.Get, and that ListContinueWatching does
//     not carry it
//  164. reaping a batch that spans reapChunkSize's own boundary still removes
//     every eligible row and stops — checks: the count ReapTombstoned returns
//     for a batch of exactly one chunk, one chunk plus a remainder, and two
//     chunks plus a remainder, that MeasureByLibrary counts the root back down
//     to the one spared file for each, and that a file left out of the batch
//     survives every one of the three runs
//  167. ReapTombstonedIDs removes exactly the named rows that are tombstoned
//     under the named root, however recently, and fires their cascade (#375) —
//     checks: the count it returns, ErrNotFound from MediaFiles().Get for the
//     reaped row, the episode identifiers ListByLibraryIncludingTombstoned
//     returns afterwards, and the DeletedAt of a named live row, a named
//     tombstoned row under another root, and an unnamed tombstoned row; the
//     count and error for a nil, an empty and an unknown-only batch; and the
//     count it returns, MeasureByLibrary's count afterwards and the first and
//     last ids for a batch one past idChunkSize
//  168. ReapOldestTombstonedToFit on a root exactly at both ceilings reaps
//     nothing (#376) — checks: the count and error it returns, the DeletedAt
//     of every tombstone and every live row, and MeasureByLibrary's count
//     afterwards
//  169. a root over the row ceiling loses exactly its oldest tombstones —
//     checks: the count returned, ErrNotFound from MediaFiles().Get for the
//     two oldest, DeletedAt on the two newer, DeletedAt nil on every live row,
//     and MeasureByLibrary's count afterwards; the fixture's oldest-first
//     order agrees with neither insertion order nor id order
//  170. a root over the byte ceiling loses the oldest-first prefix rather than
//     the fewest rows, measured in bytes rather than characters — checks: the
//     count returned, ErrNotFound for the two short oldest rows, DeletedAt on
//     the two long newer ones, the live row's DeletedAt, and
//     MeasureByLibrary's path bytes afterwards; the fixture's "ü" paths are
//     guarded so a character count would see the root as within the ceiling
//  171. a root over both ceilings reaps as many as the stricter one needs —
//     checks: the count returned, ErrNotFound for the three oldest, and
//     DeletedAt on the newest
//  172. a root whose live rows alone exceed a ceiling reaps nothing, for the
//     row and for the byte ceiling — checks: the count and error returned,
//     DeletedAt on every tombstone, and MeasureByLibrary's count afterwards
//  173. another root's older tombstones are never taken — checks: the count
//     returned, MeasureByLibrary's count and every tombstone's DeletedAt for
//     the other root, and ErrNotFound for the asked-about root's two oldest
//  174. a reaped row fires the cascade a kept tombstone does not — checks:
//     ErrNotFound from Movies().Get for a reaped file's film, and the film
//     identifiers Movies().ListIncludingTombstoned returns afterwards
//  175. a prefix longer than idChunkSize is reaped in full and in order —
//     checks: the count returned, MeasureByLibrary's count afterwards,
//     ErrNotFound for the first, the 1000th and the 1001st id in id order, DeletedAt on the
//     1002nd and the last, and the live row's DeletedAt
//  176. a tie on deleted_at reaps the smaller identifier first — checks: the
//     count returned, ErrNotFound for the smaller id, and DeletedAt on the
//     larger one that was inserted first
//  177. a tombstone the caller spares is passed over for the next oldest —
//     checks: the count returned, ErrNotFound for the two oldest unspared,
//     DeletedAt on the spared one and the newest, and MeasureByLibrary's count
//     afterwards
//  178. a root that would only fit by reaping spared tombstones loses none —
//     checks: the count and error returned, DeletedAt on every tombstone, and
//     MeasureByLibrary's count afterwards
//  268. ClearTombstones resurrects a batch that spans idChunkSize's
//     boundary in full and touches nothing else (#1477) — checks, for a batch
//     of exactly one chunk, one chunk plus one and two chunks plus one: the
//     error, how many rows the root holds afterwards, a nil DeletedAt on every
//     named row with the batch positions of any left marked, every other
//     column of every row under the root against what it read as before the
//     call, the unchanged DeletedAt of a tombstoned row left out of the batch,
//     and the nil DeletedAt of a live row left out of it
//
// Out of scope:
//   - How long mediaFileReapAfter is. It is an unexported constant in
//     internal/scanner, so the window itself is that package's to assert; every
//     scenario here passes ReapTombstoned an explicit cutoff.
//   - SeasonRepo.Get and SeasonRepo.ListByLibrary, both of which are unfiltered
//     on live episodes while ListBySeries is filtered. Neither has a non-test
//     caller anywhere in the tree, so there is no behaviour a household can
//     reach through either to assert against; asserting the inconsistency
//     itself would pin a shape nothing depends on. Worth revisiting the moment
//     either gains a caller.
//   - A tombstoned row's cached thumbnail. Tombstoning does not touch
//     movie/episode.image_id; ImageRepo.ReferencedIDs instead stops counting
//     a tombstoned title's identifier (#374), which image_test.go pins, and
//     internal/scanner's thumbnail tests are where the sweep is driven.
//   - Failure paths of the four new methods — a closed pool, a refused
//     statement. index_failures_test.go's scenarios 136 and 137 already cover
//     Tombstone and TombstoneMany that way, and ClearTombstones and
//     ReapTombstoned reach the identical writeTx-and-translate path; a fourth
//     and fifth copy of the same staging would assert the wrapper, not the
//     method.
package storage_test

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// tombstoneBase is the instant scenarios that back-date a tombstone treat as
// "when the scan stopped finding it". Well in the past, so that a cutoff
// written relative to it is unambiguous whatever the clock says while the test
// runs.
const tombstoneBase = "2026-01-10T09:00:00Z"

// tombstoneLater is tombstoneBase a fortnight on, for the second of two rows a
// reaping scenario has to separate.
const tombstoneLater = "2026-01-24T09:00:00Z"

// seedProbedFile indexes a file with every probe-derived column populated and
// returns it as stored.
//
// seedFile writes only the location and stat fields, which is what a walk knows.
// The tombstone scenarios need more than that: "the tombstone changed nothing
// else" is only a claim worth making against a row that had something else to
// change, and an UPDATE that clobbered a column would otherwise be writing null
// over null.
func seedProbedFile(t *testing.T, db *storage.DB, libraryID, relativePath string) library.MediaFile {
	t.Helper()

	probed := time.Date(2026, 2, 1, 8, 30, 0, 0, time.UTC)
	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:         libraryID,
		RelativePath:      relativePath,
		SizeBytes:         734003200,
		ModTime:           time.Date(2026, 1, 5, 21, 45, 0, 0, time.UTC),
		Container:         new("mp4"),
		VideoCodec:        new("h264"),
		AudioCodec:        new("aac"),
		DurationSeconds:   new(5432.5),
		Width:             new(1920),
		Height:            new(1080),
		PixFmt:            new("yuv420p"),
		BitsPerRawSample:  new(int64(8)),
		VideoStreamIndex:  new(0),
		BitrateBps:        new(int64(4_500_000)),
		Faststart:         new(true),
		Playable:          false,
		PlayabilityReason: new("staged: so the reason column is not null either"),
		ProbedAt:          &probed,
	})
	if err != nil {
		t.Fatalf("indexing the probed file %q: %v", relativePath, err)
	}
	return stored
}

// seedFiles indexes count already-tombstoned files under a root in one
// UpsertMany call and returns their identifiers.
//
// A loop of seedFile-then-Tombstone calls opens one write transaction per
// row, which is fine at the scale every other scenario in this file needs but
// not at the four-figure counts reapChunkSize's own boundary is measured
// against. UpsertMany writes the whole batch inside a single transaction
// instead — and, deliberately unlike every non-test caller of it, is handed
// rows whose DeletedAt is already set: upsertMediaFileOne writes whatever
// deleted_at a MediaFile carries (see mediafile_repo.go's own comment on why
// that column is in the unconditional SET clause), so seeding count rows and
// tombstoning them is the one call UpsertMediaFile's ordinary contract
// never exercises, but that this package's own repository never refuses
// either.
func seedFiles(t *testing.T, db *storage.DB, libraryID string, count int, deletedAt time.Time) []string {
	t.Helper()

	files := make([]library.MediaFile, count)
	for i := range files {
		files[i] = library.MediaFile{
			LibraryID:    libraryID,
			RelativePath: "Chunk-" + strconv.Itoa(i) + ".mp4",
			SizeBytes:    4096,
			ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
			DeletedAt:    &deletedAt,
		}
	}
	stored, err := db.MediaFiles().UpsertMany(t.Context(), files)
	if err != nil {
		t.Fatalf("seeding %d already-tombstoned files: %v", count, err)
	}
	ids := make([]string, len(stored))
	for i, file := range stored {
		ids[i] = file.ID
	}
	return ids
}

// backdateTombstone marks a row gone at a fixed instant, through a connection of
// the test's own.
//
// TombstoneMany stamps time.Now(), and the stored layout is RFC 3339 to the
// second, so two rows marked inside one test are indistinguishable and a cutoff
// between them cannot be written. Staging the column directly is the only way to
// separate them without sleeping, and it writes exactly what the repository
// would have written.
func backdateTombstone(t *testing.T, path, id, at string) {
	t.Helper()

	runDirect(t, path,
		`UPDATE media_file SET deleted_at = '`+at+`' WHERE id = '`+id+`'`)
}

// deletedAt reads one row's DeletedAt back, failing the test when the row has
// gone.
func deletedAt(t *testing.T, db *storage.DB, id string) *time.Time {
	t.Helper()

	file, err := db.MediaFiles().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("reading the file %q back: %v", id, err)
	}
	return file.DeletedAt
}

// movieIDs is the identifiers a film listing returned, in the order it returned
// them.
func movieIDs(movies []library.Movie) []string {
	ids := make([]string, 0, len(movies))
	for _, movie := range movies {
		ids = append(ids, movie.ID)
	}
	return ids
}

// episodeIDs is the identifiers an episode listing returned, in order.
func episodeIDs(episodes []library.Episode) []string {
	ids := make([]string, 0, len(episodes))
	for _, episode := range episodes {
		ids = append(ids, episode.ID)
	}
	return ids
}

// watchingIDs is the item identifiers a continue-watching listing returned, in
// order.
func watchingIDs(items []library.ContinueWatchingItem) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ItemID)
	}
	return ids
}

// TestMediaFileSoftDelete covers tombstoning, resurrection and reaping in
// MediaFileRepo. See the file header for the scenario list.
func TestMediaFileSoftDelete(t *testing.T) {
	t.Parallel()

	t.Run("a tombstone marks the row and changes nothing else about it", func(t *testing.T) {
		// Attributes checked: MediaFile.DeletedAt, and ID, CreatedAt,
		// RelativePath, SizeBytes, ModTime, Container, VideoCodec,
		// DurationSeconds, Width, Height, Faststart, Playable,
		// PlayabilityReason, ProbedAt and UpdatedAt against what was written.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		before := seedProbedFile(t, db, root.ID, "Manitu.mp4")

		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{before.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		after, err := db.MediaFiles().Get(t.Context(), before.ID)
		if err != nil {
			t.Fatalf("Get() after the tombstone = %v, want the row", err)
		}
		if after.DeletedAt == nil {
			t.Fatal("MediaFile.DeletedAt is nil after TombstoneMany(); the row was not marked")
		}

		// The whole row, field by field: the statement is an UPDATE with one
		// column in its SET clause, and the failure this guards against is a
		// second column creeping into it — a tombstone that also cleared the
		// probe results would cost a full re-probe of the file over SMB the
		// moment it came back.
		if after.ID != before.ID {
			t.Errorf("MediaFile.ID = %q, want %q unchanged", after.ID, before.ID)
		}
		if !after.CreatedAt.Equal(before.CreatedAt) {
			t.Errorf("MediaFile.CreatedAt = %v, want %v unchanged", after.CreatedAt, before.CreatedAt)
		}
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("MediaFile.UpdatedAt = %v, want %v unchanged — deleted_at is when the scan "+
				"stopped finding the file, and updated_at is when its contents last changed; a "+
				"tombstone that moved the second would make the two indistinguishable",
				after.UpdatedAt, before.UpdatedAt)
		}
		if after.RelativePath != before.RelativePath {
			t.Errorf("MediaFile.RelativePath = %q, want %q", after.RelativePath, before.RelativePath)
		}
		if after.SizeBytes != before.SizeBytes {
			t.Errorf("MediaFile.SizeBytes = %d, want %d", after.SizeBytes, before.SizeBytes)
		}
		if !after.ModTime.Equal(before.ModTime) {
			t.Errorf("MediaFile.ModTime = %v, want %v", after.ModTime, before.ModTime)
		}
		if !equalPtr(after.Container, before.Container) {
			t.Errorf("MediaFile.Container = %v, want %v", showPtr(after.Container), showPtr(before.Container))
		}
		if !equalPtr(after.VideoCodec, before.VideoCodec) {
			t.Errorf("MediaFile.VideoCodec = %v, want %v", showPtr(after.VideoCodec), showPtr(before.VideoCodec))
		}
		if !equalPtr(after.DurationSeconds, before.DurationSeconds) {
			t.Errorf("MediaFile.DurationSeconds = %v, want %v",
				showPtr(after.DurationSeconds), showPtr(before.DurationSeconds))
		}
		if !equalPtr(after.Width, before.Width) || !equalPtr(after.Height, before.Height) {
			t.Errorf("MediaFile frame is %vx%v, want %vx%v", showPtr(after.Width), showPtr(after.Height),
				showPtr(before.Width), showPtr(before.Height))
		}
		if !equalPtr(after.Faststart, before.Faststart) {
			t.Errorf("MediaFile.Faststart = %v, want %v", showPtr(after.Faststart), showPtr(before.Faststart))
		}
		if after.Playable != before.Playable {
			t.Errorf("MediaFile.Playable = %v, want %v", after.Playable, before.Playable)
		}
		if !equalPtr(after.PlayabilityReason, before.PlayabilityReason) {
			t.Errorf("MediaFile.PlayabilityReason = %v, want %v",
				showPtr(after.PlayabilityReason), showPtr(before.PlayabilityReason))
		}
		if after.ProbedAt == nil || before.ProbedAt == nil || !after.ProbedAt.Equal(*before.ProbedAt) {
			t.Errorf("MediaFile.ProbedAt = %v, want %v", after.ProbedAt, before.ProbedAt)
		}
	})

	t.Run("tombstoning a marked row or an unknown identifier moves nothing", func(t *testing.T) {
		// Attributes checked: the error from each of the four calls, the marked
		// row's DeletedAt against its back-dated value, and the DeletedAt of a
		// row nobody named.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		marked := seedFile(t, db, root.ID, "Manitu.mp4")
		untouched := seedFile(t, db, root.ID, "Casablanca.mp4")

		// Back-dated so that a restamp is visible: TombstoneMany writes
		// time.Now(), which without this would land inside the same second as
		// the value it replaced and prove nothing either way.
		backdateTombstone(t, path, marked.ID, tombstoneBase)
		staged := deletedAt(t, db, marked.ID)
		if staged == nil {
			t.Fatalf("the staged tombstone did not take; DeletedAt is nil for %q", marked.ID)
		}

		// A scan of a mount that is simply still offline reaches both of these
		// on every run. Neither is a fault, and neither may restart the
		// retention window ReapTombstoned measures against.
		for _, tc := range []struct {
			name string
			call func() error
		}{
			{"Tombstone on a row already marked", func() error {
				return db.MediaFiles().Tombstone(t.Context(), marked.ID)
			}},
			{"TombstoneMany on a row already marked", func() error {
				return db.MediaFiles().TombstoneMany(t.Context(), []string{marked.ID})
			}},
			{"Tombstone on an identifier the index never held", func() error {
				return db.MediaFiles().Tombstone(t.Context(), "mf_never_indexed")
			}},
			{"TombstoneMany on an identifier the index never held", func() error {
				return db.MediaFiles().TombstoneMany(t.Context(), []string{"mf_never_indexed"})
			}},
		} {
			if err := tc.call(); err != nil {
				t.Errorf("%s = %v, want nil — a scan reporting what it did not find has nothing "+
					"to report about a row that already says so", tc.name, err)
			}
		}

		if got := deletedAt(t, db, marked.ID); got == nil || !got.Equal(*staged) {
			t.Errorf("MediaFile.DeletedAt = %v after four repeat tombstones, want %v — a mount "+
				"offline for ten days has to read as ten days unconfirmed, not as reset to zero "+
				"by every scan that ran while it stayed offline", got, staged)
		}
		if got := deletedAt(t, db, untouched.ID); got != nil {
			t.Errorf("MediaFile{%s}.DeletedAt = %v for a row nobody named, want nil",
				untouched.ID, got)
		}
	})

	t.Run("a file that comes back is resurrected in place rather than indexed again", func(t *testing.T) {
		// Attributes checked: the returned MediaFile.ID and CreatedAt against
		// the original, DeletedAt, UpdatedAt against the original, the refreshed
		// SizeBytes and Container read back through MediaFileByLocation, and
		// MeasureByLibrary's count for the root.
		t.Parallel()

		// This is issue #98's own "done when", stated as directly as this
		// package can state it: a scan that finds the file's (library,
		// relative_path) again resurrects the row rather than inserting a new
		// one, and the identifier it hands back is the one progress was
		// recorded against.
		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		original := seedProbedFile(t, db, root.ID, "Manitu.mp4")

		backdateTombstone(t, path, original.ID, tombstoneBase)
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{original.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		// updated_at is stored to the second, so a write inside the same second
		// as the original's is genuinely indistinguishable from one that never
		// happened. One second is the whole cost of pinning that a resurrection
		// rewrites the row rather than merely finding it — the same bargain
		// repository_test.go's continue-watching ordering already makes.
		time.Sleep(1100 * time.Millisecond)

		// What a probe pass hands Upsert: a value built from the walk and the
		// probe, carrying no identifier and no DeletedAt of its own. The
		// resurrection is a side effect of the ordinary write, not a separate
		// call, which is what makes it impossible for the scanner to forget.
		returned, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:    root.ID,
			RelativePath: "Manitu.mp4",
			SizeBytes:    999_000_000,
			ModTime:      time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC),
			Container:    new("m4v"),
			Playable:     true,
		})
		if err != nil {
			t.Fatalf("Upsert() at the tombstoned path = %v, want nil", err)
		}

		if returned.ID != original.ID {
			t.Errorf("MediaFile.ID = %q, want %q — a fresh identifier is exactly what strands "+
				"the progress recorded against the title this file plays", returned.ID, original.ID)
		}
		if !returned.CreatedAt.Equal(original.CreatedAt) {
			t.Errorf("MediaFile.CreatedAt = %v, want %v — the row is reused, so when it first "+
				"entered the index has not changed", returned.CreatedAt, original.CreatedAt)
		}
		if returned.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %v on the returned row, want nil — the file is back",
				returned.DeletedAt)
		}
		if !returned.UpdatedAt.After(original.UpdatedAt) {
			t.Errorf("MediaFile.UpdatedAt = %v, want it past %v — the row was rewritten",
				returned.UpdatedAt, original.UpdatedAt)
		}

		// Read back rather than trusted from the return value: the ON CONFLICT
		// SET clause is hand-kept, and a deleted_at left out of it would still
		// let the returned value look right.
		stored, err := storagetest.MediaFileByLocation(t.Context(), db, root.ID, "Manitu.mp4")
		if err != nil {
			t.Fatalf("MediaFileByLocation() after the resurrection = %v, want the row", err)
		}
		if stored.DeletedAt != nil {
			t.Errorf("the stored DeletedAt = %v, want nil — the returned value said the row was "+
				"live while the row itself is still marked gone", stored.DeletedAt)
		}
		if stored.SizeBytes != 999_000_000 {
			t.Errorf("MediaFile.SizeBytes = %d, want the re-probed 999000000 — resurrection "+
				"refreshes every field the probe supplies", stored.SizeBytes)
		}
		if stored.Container == nil || *stored.Container != "m4v" {
			t.Errorf("MediaFile.Container = %v, want m4v", showPtr(stored.Container))
		}

		if count, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil || count != 1 {
			t.Errorf("MeasureByLibrary() count = %d, %v, want 1, nil — a resurrection that inserted a "+
				"second row beside the first is exactly the double-indexed path "+
				"media_file_location_unique exists to prevent", count, err)
		}
	})

	t.Run("ClearTombstones resurrects a row without re-probing it", func(t *testing.T) {
		// Attributes checked: DeletedAt after the call, ID, CreatedAt, UpdatedAt
		// and SizeBytes across it, the error for an empty batch and for an
		// identifier the index never held, and a live row's DeletedAt afterwards.
		t.Parallel()

		// The residue Upsert's own resurrection cannot reach: a file that comes
		// back byte-for-byte identical needs no probe, so nothing ever calls
		// Upsert for it and deleted_at would otherwise stay set on a file the
		// walk plainly found.
		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		marked := seedProbedFile(t, db, root.ID, "Manitu.mp4")
		live := seedFile(t, db, root.ID, "Casablanca.mp4")

		backdateTombstone(t, path, marked.ID, tombstoneBase)

		if err := db.MediaFiles().ClearTombstones(t.Context(), nil); err != nil {
			t.Errorf("ClearTombstones(nil) = %v, want nil — a scan where nothing came back "+
				"reaches this with an empty set, and an UPDATE with an empty IN list does not "+
				"parse", err)
		}
		// Both an unknown identifier and one that is already live, in the same
		// batch as the marked row: the scanner reports what it found present,
		// which is not an assertion about any of their prior states.
		if err := db.MediaFiles().ClearTombstones(t.Context(),
			[]string{marked.ID, live.ID, "mf_never_indexed"}); err != nil {
			t.Fatalf("ClearTombstones() = %v, want nil", err)
		}

		after, err := db.MediaFiles().Get(t.Context(), marked.ID)
		if err != nil {
			t.Fatalf("Get() after ClearTombstones() = %v, want the row", err)
		}
		if after.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %v, want nil — the file is back", after.DeletedAt)
		}
		if after.ID != marked.ID || !after.CreatedAt.Equal(marked.CreatedAt) {
			t.Errorf("the resurrected row is {%s, %v}, want {%s, %v} — clearing a tombstone "+
				"touches deleted_at and nothing else", after.ID, after.CreatedAt,
				marked.ID, marked.CreatedAt)
		}
		if !after.UpdatedAt.Equal(marked.UpdatedAt) {
			t.Errorf("MediaFile.UpdatedAt = %v, want %v unchanged — nothing about the file's "+
				"contents changed, so a scan that moved this would report a re-probe that never "+
				"happened", after.UpdatedAt, marked.UpdatedAt)
		}
		if after.SizeBytes != marked.SizeBytes {
			t.Errorf("MediaFile.SizeBytes = %d, want %d unchanged", after.SizeBytes, marked.SizeBytes)
		}
		if got := deletedAt(t, db, live.ID); got != nil {
			t.Errorf("MediaFile{%s}.DeletedAt = %v for a row that was never marked, want nil",
				live.ID, got)
		}
	})

	t.Run("every read the scanner reconciles from stays unfiltered", func(t *testing.T) {
		// Attributes checked: MediaFileRepo.Get, MediaFileByLocation, ListByLibrary and
		// MeasureByLibrary against a tombstoned row, MovieRepo.
		// ListIncludingTombstoned and EpisodeRepo.
		// ListByLibraryIncludingTombstoned against theirs.
		t.Parallel()

		// A regression pin, not a behaviour claim. Every one of these could be
		// "fixed" to filter deleted_at and every household-facing test in this
		// package would still pass — and the scanner would then never see the
		// row it has to resurrect, would index a second one beside it, and #98
		// would be silently undone.
		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		file := seedFile(t, db, films.ID, "Manitu.mp4")
		movie := seedMovie(t, db, films.ID, file.ID, "Der Schuh des Manitu")
		dark := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)
		episode := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse")

		if err := db.MediaFiles().TombstoneMany(t.Context(),
			[]string{file.ID, episode.MediaFileID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		if got, err := db.MediaFiles().Get(t.Context(), file.ID); err != nil || got.ID != file.ID {
			t.Errorf("MediaFiles().Get() for a tombstoned row = %+v, %v; want the row — the scan "+
				"reads it to decide whether to resurrect it", got, err)
		}
		if got, err := storagetest.MediaFileByLocation(t.Context(), db, films.ID, "Manitu.mp4"); err != nil ||
			got.ID != file.ID {
			t.Errorf("MediaFileByLocation() for a tombstoned row = %+v, %v; want the row — "+
				"this is the lookup that decides whether a walked file needs probing", got, err)
		}
		listed, err := db.MediaFiles().ListByLibrary(t.Context(), films.ID)
		if err != nil || len(listed) != 1 || listed[0].ID != file.ID {
			t.Errorf("MediaFiles().ListByLibrary() = %+v, %v; want the one tombstoned row — the "+
				"removal pass diffs the walk against this list, and a row missing from it is a "+
				"row nothing can ever bring back", listed, err)
		}
		if count, bytes, err := db.MediaFiles().MeasureByLibrary(t.Context(), films.ID); err != nil ||
			count != 1 || bytes != int64(len("Manitu.mp4")) {
			t.Errorf("MediaFiles().MeasureByLibrary() = %d, %d, %v; want 1, %d, nil — it is the one "+
				"reading loadRoot bounds the listing above by, in rows and in path bytes, so it has "+
				"to agree with ListByLibrary on what a root holds and charge the tombstoned row, "+
				"whose path ListByLibrary still decodes, too (#524)", count, bytes, err, len("Manitu.mp4"))
		}

		films2, err := db.Movies().ListIncludingTombstoned(t.Context(), films.ID)
		if err != nil || len(films2) != 1 || films2[0].ID != movie.ID {
			t.Errorf("Movies().ListIncludingTombstoned() = %v, %v; want the film whose file is "+
				"tombstoned — loadRoot's snapshot is what carries its ImageID forward on a "+
				"resurrection", movieIDs(films2), err)
		}
		episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), shows.ID)
		if err != nil || len(episodes) != 1 || episodes[0].ID != episode.ID {
			t.Errorf("Episodes().ListByLibraryIncludingTombstoned() = %v, %v; want the episode "+
				"whose file is tombstoned", episodeIDs(episodes), err)
		}
	})
}

// TestTombstonedTitlesAreHidden covers the filtered reads a household reaches a
// title through. See the file header for the scenario list.
func TestTombstonedTitlesAreHidden(t *testing.T) {
	t.Parallel()

	t.Run("a film whose file is tombstoned leaves every listing", func(t *testing.T) {
		// Attributes checked: ErrNotFound from Movies().Get, the identifiers
		// Movies().List returns with and without a library filter, and the
		// surviving film's ID.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		gone := seedMovie(t, db, root.ID, seedFile(t, db, root.ID, "Manitu.mp4").ID,
			"Der Schuh des Manitu")
		kept := seedMovie(t, db, root.ID, seedFile(t, db, root.ID, "Casablanca.mp4").ID,
			"Casablanca")

		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.MediaFileID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		if _, err := db.Movies().Get(t.Context(), gone.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Movies().Get() for a film whose file is tombstoned = %v, want ErrNotFound — "+
				"the API renders that as a 404, which is what the household saw before #98 too", err)
		}
		// Both shapes of the query, because the tombstone join has to survive
		// the WHERE clause the library filter appends after it.
		for _, tc := range []struct {
			name      string
			libraryID string
		}{
			{"every root", ""},
			{"one root", root.ID},
		} {
			listed, err := db.Movies().List(t.Context(), tc.libraryID)
			if err != nil {
				t.Fatalf("Movies().List(%s) = %v, want nil", tc.name, err)
			}
			if !slices.Equal(movieIDs(listed), []string{kept.ID}) {
				t.Errorf("Movies().List(%s) returned %v, want only %q — a film whose file the "+
					"mount no longer has is a tile that plays nothing", tc.name,
					movieIDs(listed), kept.ID)
			}
		}
	})

	t.Run("an episode whose file is tombstoned leaves every listing", func(t *testing.T) {
		// Attributes checked: ErrNotFound from Episodes().Get, the identifiers
		// ListBySeason and ListBySeries return, Season.EpisodeCount and
		// Series.EpisodeCount.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)
		gone := seedEpisode(t, db, root.ID, dark.ID, season.ID, 1, 1, "Geheimnisse")
		kept := seedEpisode(t, db, root.ID, dark.ID, season.ID, 1, 2, "Lügen")

		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.MediaFileID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		if _, err := db.Episodes().Get(t.Context(), gone.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Episodes().Get() for an episode whose file is tombstoned = %v, want "+
				"ErrNotFound", err)
		}
		bySeason, err := db.Episodes().ListBySeason(t.Context(), season.ID)
		if err != nil {
			t.Fatalf("ListBySeason() = %v, want nil", err)
		}
		if !slices.Equal(episodeIDs(bySeason), []string{kept.ID}) {
			t.Errorf("ListBySeason() returned %v, want only %q", episodeIDs(bySeason), kept.ID)
		}
		bySeries, err := db.Episodes().ListBySeries(t.Context(), dark.ID)
		if err != nil {
			t.Fatalf("ListBySeries() = %v, want nil", err)
		}
		if !slices.Equal(episodeIDs(bySeries), []string{kept.ID}) {
			t.Errorf("ListBySeries() returned %v, want only %q", episodeIDs(bySeries), kept.ID)
		}

		// The counts are correlated subqueries rather than stored columns, and
		// each had to gain the same join: a season claiming two episodes and
		// listing one is the shape a household reads as a missing file.
		seasons, err := db.Seasons().ListBySeries(t.Context(), dark.ID)
		if err != nil || len(seasons) != 1 {
			t.Fatalf("Seasons().ListBySeries() = %v, %v; want the one season", seasons, err)
		}
		if seasons[0].EpisodeCount != 1 {
			t.Errorf("Season.EpisodeCount = %d, want 1 — only the episode whose file is still "+
				"live counts", seasons[0].EpisodeCount)
		}
		if got, err := db.Seasons().Get(t.Context(), season.ID); err != nil || got.EpisodeCount != 1 {
			t.Errorf("Seasons().Get().EpisodeCount = %d, %v; want 1, nil", got.EpisodeCount, err)
		}
		series, err := db.Series().Get(t.Context(), dark.ID)
		if err != nil {
			t.Fatalf("Series().Get() = %v, want the series", err)
		}
		if series.EpisodeCount != 1 {
			t.Errorf("Series.EpisodeCount = %d, want 1 — seriesColumns' own count had to gain the "+
				"same join season's did", series.EpisodeCount)
		}
		if series.SeasonCount != 1 {
			t.Errorf("Series.SeasonCount = %d, want 1 — the season still holds a live episode",
				series.SeasonCount)
		}
	})

	t.Run("a season and series with only tombstoned episodes are hidden, not pruned", func(t *testing.T) {
		// Attributes checked: the season numbers ListBySeries reports and their
		// EpisodeCount, the count DeleteEmptyForLibrary returns while the
		// episode rows stand and again after ReapTombstoned has taken them,
		// ErrNotFound from Series().Get, what Series().List and
		// ListIncludingTombstoned return, and Series.SeasonCount and
		// EpisodeCount on the hidden series.
		t.Parallel()

		// The two halves of #98 that pull in opposite directions, and the seam
		// between them. An episode row must survive its file being tombstoned,
		// or the identifier a resurrection depends on is gone — so
		// SeasonRepo.DeleteEmptyForLibrary deliberately still means "no episode
		// rows at all" and prunes nothing here. But a season nothing under it
		// can play must not reach a household either — so the hiding is a
		// read-time filter on ListBySeries, Series().Get and Series().List
		// instead. Only ReapTombstoned finally removes the episode rows, and
		// only then does the prune have anything to take.
		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		one := seedSeason(t, db, dark.ID, 1)
		two := seedSeason(t, db, dark.ID, 2)

		// Staffel 01 loses two of its three files and keeps one; Staffel 02
		// loses its only one. That asymmetry is what tells "no live episode"
		// apart from "some episode is tombstoned".
		firstGone := seedEpisode(t, db, root.ID, dark.ID, one.ID, 1, 1, "Geheimnisse")
		secondGone := seedEpisode(t, db, root.ID, dark.ID, one.ID, 1, 2, "Lügen")
		survivor := seedEpisode(t, db, root.ID, dark.ID, one.ID, 1, 3, "Vergangenheit")
		lonely := seedEpisode(t, db, root.ID, dark.ID, two.ID, 2, 1, "Dunkelheit")

		if err := db.MediaFiles().TombstoneMany(t.Context(),
			[]string{firstGone.MediaFileID, secondGone.MediaFileID, lonely.MediaFileID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		seasons, err := db.Seasons().ListBySeries(t.Context(), dark.ID)
		if err != nil {
			t.Fatalf("ListBySeries() = %v, want nil", err)
		}
		if len(seasons) != 1 || seasons[0].Number != 1 {
			t.Fatalf("Dark's seasons are %v, want only Staffel 01 — Staffel 02 has nothing live "+
				"under it and a season two of whose three files are tombstoned still has", seasons)
		}
		if seasons[0].EpisodeCount != 1 {
			t.Errorf("Season{1}.EpisodeCount = %d, want 1 — the two tombstoned episodes still "+
				"have rows, and this count must not carry them", seasons[0].EpisodeCount)
		}
		// Nothing pruned, deliberately: taking Staffel 02 here would fire
		// season's own cascade onto the episode row that carries the identifier
		// a resurrection needs, in the same scan that tombstoned its file.
		if removed, err := db.Seasons().DeleteEmptyForLibrary(t.Context(), root.ID); err != nil ||
			removed != 0 {
			t.Errorf("DeleteEmptyForLibrary() = %d, %v; want 0, nil — every season still holds "+
				"episode rows, and pruning one on the strength of a tombstone would destroy the "+
				"identifiers #98 exists to keep", removed, err)
		}

		// The last live episode goes. The series itself now has nothing
		// playable under it, and disappears from the API's own listing.
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{survivor.MediaFileID}); err != nil {
			t.Fatalf("the second TombstoneMany() = %v, want nil", err)
		}
		if seasons, err := db.Seasons().ListBySeries(t.Context(), dark.ID); err != nil || len(seasons) != 0 {
			t.Errorf("Dark's seasons are %v, %v; want none listed once nothing under them is live",
				seasons, err)
		}
		if _, err := db.Series().Get(t.Context(), dark.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Series().Get() for a series with no live episode = %v, want ErrNotFound", err)
		}
		if all, err := db.Series().List(t.Context(), root.ID); err != nil || len(all) != 0 {
			t.Errorf("Series().List() = %v, %v; want none — a series a household cannot play "+
				"anything from is a tile that opens on an empty page", all, err)
		}

		// The scanner's own snapshot still sees it, which is what lets a rescan
		// tell a series whose files merely vanished from a genuinely new one.
		hidden, err := db.Series().ListIncludingTombstoned(t.Context(), root.ID)
		if err != nil || len(hidden) != 1 || hidden[0].ID != dark.ID {
			t.Fatalf("Series().ListIncludingTombstoned() = %v, %v; want the hidden series", hidden, err)
		}
		if hidden[0].SeasonCount != 0 || hidden[0].EpisodeCount != 0 {
			t.Errorf("the hidden series reports %d seasons and %d episodes, want 0 and 0 — both "+
				"counts filter on a live media file, so a row nothing can play contributes to "+
				"neither", hidden[0].SeasonCount, hidden[0].EpisodeCount)
		}

		// The retention window elapses and the rows are reaped for good. Only
		// now does the cascade take the episodes, and only now does the prune
		// have a season to remove — the deferral, not a cancellation.
		reaped, err := db.MediaFiles().ReapTombstoned(t.Context(), root.ID, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatalf("ReapTombstoned() = %v, want nil", err)
		}
		if reaped != 4 {
			t.Fatalf("ReapTombstoned() reaped %d rows, want all four", reaped)
		}
		if got := countRows(t, path, "episode"); got != 0 {
			t.Errorf("%d episode rows survive the reap, want 0 — the cascade from media_file is "+
				"what tombstoning deferred, not what it cancelled", got)
		}
		if removed, err := db.Seasons().DeleteEmptyForLibrary(t.Context(), root.ID); err != nil ||
			removed != 2 {
			t.Errorf("DeleteEmptyForLibrary() after the reap = %d, %v; want 2, nil — both seasons "+
				"are genuinely empty now", removed, err)
		}
		if removed, err := db.Series().DeleteEmptyForLibrary(t.Context(), root.ID); err != nil ||
			removed != 1 {
			t.Errorf("Series().DeleteEmptyForLibrary() = %d, %v; want 1, nil — a series is empty "+
				"once its last season has gone", removed, err)
		}
	})

	t.Run("continue-watching drops a tombstoned title and takes it back when the file returns",
		func(t *testing.T) {
			// Attributes checked: the ItemIDs ListContinueWatching returns at
			// three points, ProgressRepo.Get throughout, and what ListUnfinished
			// returns alongside each.
			t.Parallel()

			// Before #98 the cascade removed the movie row outright, so
			// ListContinueWatching's own movie join dropped the position on its
			// own. The movie row now survives a tombstone, so without the fourth
			// join this row would stay on the household's shelf pointing at
			// something that no longer plays.
			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := seedFile(t, db, root.ID, "Manitu.mp4")
			movie := seedMovie(t, db, root.ID, file.ID, "Der Schuh des Manitu")
			seedProgress(t, db, library.ItemMovie, movie.ID, 1800.25, false)

			before, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 10)
			if err != nil {
				t.Fatalf("ListContinueWatching() before the tombstone = %v, want nil", err)
			}
			if !slices.Equal(watchingIDs(before), []string{movie.ID}) {
				t.Fatalf("ListContinueWatching() returned %v before the tombstone, want %q — the "+
					"rest of this scenario would prove nothing", watchingIDs(before), movie.ID)
			}

			backdateTombstone(t, path, file.ID, tombstoneBase)

			during, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 10)
			if err != nil {
				t.Fatalf("ListContinueWatching() with the file tombstoned = %v, want nil", err)
			}
			if len(during) != 0 {
				t.Errorf("ListContinueWatching() returned %v with the title's file tombstoned, "+
					"want none — the movie row survives the tombstone, so the media_file join is "+
					"the only thing standing between the household and a tile that plays nothing",
					watchingIDs(during))
			}
			// Nothing was lost, only hidden: the position is the one thing a
			// rescan cannot rebuild.
			if got, err := db.Progress().Get(t.Context(), library.HouseholdUserID,
				library.ItemMovie, movie.ID); err != nil || got.PositionSeconds != 1800.25 {
				t.Errorf("Progress().Get() with the file tombstoned = %+v, %v; want the position "+
					"still recorded", got, err)
			}
			if unfinished, err := db.Progress().ListUnfinished(t.Context(),
				library.HouseholdUserID, 10); err != nil || len(unfinished) != 1 {
				t.Errorf("ListUnfinished() = %v, %v; want the one position — it joins nothing, so "+
					"a tombstone must not reach it", unfinished, err)
			}

			// The mount comes back and the scan walks the file again.
			resurrected, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
				LibraryID:    root.ID,
				RelativePath: "Manitu.mp4",
				SizeBytes:    4096,
				ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
			})
			if err != nil {
				t.Fatalf("Upsert() at the returning path = %v, want nil", err)
			}
			if resurrected.ID != file.ID {
				t.Fatalf("the returning file was minted %q, want %q — without the identifier the "+
					"position cannot come back either", resurrected.ID, file.ID)
			}

			after, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 10)
			if err != nil {
				t.Fatalf("ListContinueWatching() after the resurrection = %v, want nil", err)
			}
			if !slices.Equal(watchingIDs(after), []string{movie.ID}) {
				t.Errorf("ListContinueWatching() returned %v after the file came back, want %q — "+
					"this is the whole of what #98 buys: the household resumes where it paused, "+
					"rather than starting the film again", watchingIDs(after), movie.ID)
			}
			if after[0].PositionSeconds != 1800.25 {
				t.Errorf("the recovered row is at %v seconds, want 1800.25", after[0].PositionSeconds)
			}
		})

	t.Run("reaping removes only what has been marked long enough, and fires the cascade",
		func(t *testing.T) {
			// Attributes checked: the count ReapTombstoned returns, which rows
			// MediaFiles().Get still answers for, ErrNotFound for the reaped file
			// and its movie, Movies().ListIncludingTombstoned afterwards, the
			// progress row through Progress().Get, and ListContinueWatching.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

			old := seedFile(t, db, root.ID, "Manitu.mp4")
			oldFilm := seedMovie(t, db, root.ID, old.ID, "Der Schuh des Manitu")
			recent := seedFile(t, db, root.ID, "Casablanca.mp4")
			recentFilm := seedMovie(t, db, root.ID, recent.ID, "Casablanca")
			live := seedFile(t, db, root.ID, "Metropolis.mp4")
			liveFilm := seedMovie(t, db, root.ID, live.ID, "Metropolis")

			seedProgress(t, db, library.ItemMovie, oldFilm.ID, 900, false)

			// Two tombstones a fortnight apart, and a cutoff between them: the
			// assertion is that the age matters, not merely that the column is
			// set. A reap that ignored `before` would take both.
			backdateTombstone(t, path, old.ID, tombstoneBase)
			backdateTombstone(t, path, recent.ID, tombstoneLater)
			cutoff, err := time.Parse(time.RFC3339, "2026-01-17T09:00:00Z")
			if err != nil {
				t.Fatalf("parsing the cutoff: %v", err)
			}

			reaped, err := db.MediaFiles().ReapTombstoned(t.Context(), root.ID, cutoff)
			if err != nil {
				t.Fatalf("ReapTombstoned() = %v, want nil", err)
			}
			if reaped != 1 {
				t.Fatalf("ReapTombstoned() reaped %d rows, want the one marked before the cutoff",
					reaped)
			}

			if _, err := db.MediaFiles().Get(t.Context(), old.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("MediaFiles().Get() for the reaped file = %v, want ErrNotFound — reaping "+
					"is the real DELETE tombstoning defers, not a second marking", err)
			}
			// The cascade the tombstone deliberately did not fire.
			if _, err := db.Movies().Get(t.Context(), oldFilm.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Movies().Get() for the reaped film = %v, want ErrNotFound", err)
			}
			remaining, err := db.Movies().ListIncludingTombstoned(t.Context(), root.ID)
			if err != nil {
				t.Fatalf("ListIncludingTombstoned() = %v, want nil", err)
			}
			if !slices.Equal(movieIDs(remaining), []string{recentFilm.ID, liveFilm.ID}) {
				t.Errorf("ListIncludingTombstoned() returned %v, want %v — the cascade took the "+
					"reaped film's row and nothing else", movieIDs(remaining),
					[]string{recentFilm.ID, liveFilm.ID})
			}

			// Marked, but not for long enough, and never marked at all.
			if got := deletedAt(t, db, recent.ID); got == nil {
				t.Error("the file marked after the cutoff lost its DeletedAt; the reap rewrote a " +
					"row it had no business touching")
			}
			if got := deletedAt(t, db, live.ID); got != nil {
				t.Errorf("MediaFile{%s}.DeletedAt = %v for a row that was never marked, want nil "+
					"— a reap that dropped its deleted_at IS NOT NULL test would delete the whole "+
					"root", live.ID, got)
			}

			// Reaping orphans the position exactly as the old immediate cascade
			// already did — it defers that cost by up to the retention window
			// rather than creating it. The row is still in the index and still
			// correct; there is simply nothing left to render it against.
			if got, err := db.Progress().Get(t.Context(), library.HouseholdUserID,
				library.ItemMovie, oldFilm.ID); err != nil || got.PositionSeconds != 900 {
				t.Errorf("Progress().Get() after the reap = %+v, %v; want the position still "+
					"there — progress carries no foreign key precisely so a title's row going "+
					"cannot take it", got, err)
			}
			watching, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 10)
			if err != nil {
				t.Fatalf("ListContinueWatching() after the reap = %v, want nil", err)
			}
			if len(watching) != 0 {
				t.Errorf("ListContinueWatching() returned %v after the reap, want none — the "+
					"title's own row is gone, so COALESCE(m.media_file_id, e.media_file_id) is "+
					"NULL and mf.id IS NOT NULL is what has to catch it", watchingIDs(watching))
			}
		})

	t.Run("reaping a batch that spans reapChunkSize's own boundary still removes every eligible row",
		func(t *testing.T) {
			// Attributes checked: the count ReapTombstoned returns for each batch
			// size, MeasureByLibrary's count afterwards, and that a file left out
			// of every batch survives all three runs.
			for _, tc := range []struct {
				name string
				size int
			}{
				// reapChunkSize is 500 and unexported; each case is named against
				// it rather than against the literal so a reader does not have to
				// cross-reference mediafile_repo.go to see what each is testing.
				{name: "exactly one chunk", size: 500},
				{name: "one chunk plus a remainder", size: 501},
				{name: "two chunks plus a remainder", size: 1001},
			} {
				t.Run(tc.name, func(t *testing.T) {
					// Not t.Parallel(): each case seeds and reaps hundreds to
					// thousands of rows, and the three together are still far
					// cheaper run one after another than the pool contention three
					// concurrent batches this size would put on the single writer
					// connection.
					db := openIndex(t)
					root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

					ids := seedFiles(t, db, root.ID, tc.size, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
					kept := seedFile(t, db, root.ID, "Bleibt.mp4")

					reaped, err := db.MediaFiles().ReapTombstoned(t.Context(), root.ID, time.Now())
					if err != nil {
						t.Fatalf("ReapTombstoned() over a %d-row batch = %v, want nil", tc.size, err)
					}
					if reaped != tc.size {
						t.Fatalf("ReapTombstoned() reaped %d rows of a %d-row batch, want all of "+
							"them — a chunk boundary the loop got wrong would stop short or loop "+
							"forever instead", reaped, tc.size)
					}

					remaining, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID)
					if err != nil {
						t.Fatalf("MeasureByLibrary() after the reap = %v, want nil", err)
					}
					if remaining != 1 {
						t.Errorf("MeasureByLibrary() count = %d after reaping the whole batch, want 1 — "+
							"only the file left out of it", remaining)
					}
					if _, err := db.MediaFiles().Get(t.Context(), ids[0]); !errors.Is(err, storage.ErrNotFound) {
						t.Errorf("MediaFiles().Get() for the first id in the batch = %v, want "+
							"ErrNotFound", err)
					}
					if _, err := db.MediaFiles().Get(t.Context(), ids[len(ids)-1]); !errors.Is(err, storage.ErrNotFound) {
						t.Errorf("MediaFiles().Get() for the last id in the batch = %v, want "+
							"ErrNotFound — a chunk boundary the LIMIT got wrong would leave the "+
							"tail of the batch behind", err)
					}
					if got := deletedAt(t, db, kept.ID); got != nil {
						t.Errorf("MediaFile.DeletedAt = %v for the file left out of the batch, "+
							"want nil — it was never tombstoned, and a reap scoped only by "+
							"library_id and deleted_at must leave it alone", got)
					}
				})
			}
		})

	t.Run("ReapTombstonedIDs removes only the named tombstoned rows under the root", func(t *testing.T) {
		// Attributes checked: the count ReapTombstonedIDs returns, ErrNotFound
		// from MediaFiles().Get for the reaped row, the episode identifiers
		// Episodes().ListByLibraryIncludingTombstoned returns afterwards, and
		// the DeletedAt of every row the call had to leave alone.
		t.Parallel()

		// The scanner's early reap (#375): a slot a fresh file wants is held
		// by an episode whose file a scan tombstoned, perhaps seconds ago. Every
		// row here is marked with time.Now(), so a reap that still applied the
		// retention window would take none of them.
		db := openIndex(t)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		dark := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)

		reaped := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse")
		live := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen")
		unnamed := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, 3, "Vergangenheit")
		elsewhere := seedFile(t, db, films.ID, "Manitu.mp4")

		if err := db.MediaFiles().TombstoneMany(t.Context(),
			[]string{reaped.MediaFileID, unnamed.MediaFileID, elsewhere.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		// Named: the one row that qualifies, a live row, a tombstoned row under
		// another root, and an identifier the index never held.
		count, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), shows.ID,
			[]string{reaped.MediaFileID, live.MediaFileID, elsewhere.ID, "mf_never_indexed"})
		if err != nil {
			t.Fatalf("ReapTombstonedIDs() = %v, want nil", err)
		}
		if count != 1 {
			t.Errorf("ReapTombstonedIDs() reaped %d rows, want 1 — only one named row is both "+
				"tombstoned and under the root asked about", count)
		}

		if _, err := db.MediaFiles().Get(t.Context(), reaped.MediaFileID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get() for the reaped row = %v, want ErrNotFound", err)
		}
		// The cascade is the point: the episode row is what holds
		// episode_number_unique, and a reap that left it would free nothing.
		episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), shows.ID)
		if err != nil {
			t.Fatalf("ListByLibraryIncludingTombstoned() = %v, want nil", err)
		}
		if got, want := episodeIDs(episodes), []string{live.ID, unnamed.ID}; !slices.Equal(got, want) {
			t.Errorf("the root's episodes after the reap are %v, want %v — the cascade takes the "+
				"reaped file's episode and nothing else", got, want)
		}

		if got := deletedAt(t, db, live.MediaFileID); got != nil {
			t.Errorf("MediaFile.DeletedAt = %v for the named live row, want nil and the row kept — "+
				"naming a row is not a reason to delete it; being tombstoned is", got)
		}
		if got := deletedAt(t, db, unnamed.MediaFileID); got == nil {
			t.Error("the unnamed tombstoned row lost its DeletedAt; it was not asked about")
		}
		if got := deletedAt(t, db, elsewhere.ID); got == nil {
			t.Error("the named tombstoned row under another root lost its DeletedAt; the call is " +
				"scoped to the root it names")
		}
	})

	t.Run("ReapTombstonedIDs over no identifiers, or only unknown ones, reaps nothing", func(t *testing.T) {
		// Attributes checked: the count and error ReapTombstonedIDs returns for
		// each batch, and the DeletedAt of the tombstoned row none of them names.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		marked := seedFile(t, db, root.ID, "Manitu.mp4")
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{marked.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		// A scan whose writeEpisodes stalled on nothing reapable reaches this
		// with an empty set, and a DELETE with an empty IN list does not parse.
		for _, tc := range []struct {
			name string
			ids  []string
		}{
			{name: "nil", ids: nil},
			{name: "empty", ids: []string{}},
			{name: "unknown only", ids: []string{"mf_never_indexed"}},
		} {
			count, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), root.ID, tc.ids)
			if err != nil || count != 0 {
				t.Errorf("ReapTombstonedIDs(%s) = %d, %v; want 0, nil", tc.name, count, err)
			}
		}
		if got := deletedAt(t, db, marked.ID); got == nil {
			t.Error("the tombstoned row nobody named lost its DeletedAt")
		}
	})

	t.Run("ReapTombstonedIDs reaps a batch one past idChunkSize in full", func(t *testing.T) {
		// Attributes checked: the count ReapTombstonedIDs returns,
		// MeasureByLibrary's count afterwards, ErrNotFound for the first and
		// last ids of the batch, and the DeletedAt of the live row left out of it.
		t.Parallel()

		// idChunkSize is 500 and unexported; a batch of 501 makes a
		// chunked IN list issue a second statement, and an unchunked one bind
		// past the limit the chunking exists for.
		const size = 501

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		ids := seedFiles(t, db, root.ID, size, time.Now())
		kept := seedFile(t, db, root.ID, "Bleibt.mp4")

		count, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), root.ID, ids)
		if err != nil {
			t.Fatalf("ReapTombstonedIDs() over %d ids = %v, want nil", size, err)
		}
		if count != size {
			t.Errorf("ReapTombstonedIDs() reaped %d rows of %d, want all of them", count, size)
		}
		if remaining, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil || remaining != 1 {
			t.Errorf("MeasureByLibrary() count = %d, %v after the reap; want 1, nil — only the live file "+
				"left out of the batch", remaining, err)
		}
		if _, err := db.MediaFiles().Get(t.Context(), ids[0]); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get() for the first id = %v, want ErrNotFound", err)
		}
		if _, err := db.MediaFiles().Get(t.Context(), ids[size-1]); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get() for the last id = %v, want ErrNotFound — a chunk "+
				"boundary the loop got wrong would leave the tail behind", err)
		}
		if got := deletedAt(t, db, kept.ID); got != nil {
			t.Errorf("MediaFile.DeletedAt = %v for the file left out of the batch, want nil", got)
		}
	})
}

// reapTombstone is one tombstoned row a TestReapOldestTombstonedToFit fixture
// stages.
type reapTombstone struct {
	// id is the identifier the row is restaged under, so that id order is fixed
	// by the fixture rather than by library.NewID's randomness.
	id string
	// path is the row's relative path under its root.
	path string
	// at is the RFC 3339 deleted_at the row is staged with.
	at string
}

// reapStaggered is four equal-length tombstones, listed in insertion order.
//
// Oldest first they are mf_reap_c, mf_reap_b, mf_reap_d, mf_reap_a. The two
// oldest, {b, c}, are neither the first two inserted {b, a} nor the last two
// {d, c}, neither the two smallest identifiers {a, b} nor the two largest
// {c, d}, and not the two newest {a, d} either — so a reap that ordered by
// rowid, by id or by deleted_at descending takes a different pair than the
// one these scenarios demand.
var reapStaggered = []reapTombstone{
	{id: "mf_reap_b", path: "Tomb-B.mp4", at: "2026-01-02T09:00:00Z"},
	{id: "mf_reap_a", path: "Tomb-A.mp4", at: "2026-01-04T09:00:00Z"},
	{id: "mf_reap_d", path: "Tomb-D.mp4", at: "2026-01-03T09:00:00Z"},
	{id: "mf_reap_c", path: "Tomb-C.mp4", at: "2026-01-01T09:00:00Z"},
}

// reapGenerous is a byte ceiling no fixture here comes near, for the scenarios
// that are about the row ceiling alone.
const reapGenerous = int64(1) << 40

// seedTombstones indexes each row under its pinned identifier and deleted_at,
// in the order given, and returns them as stored.
//
// Restaged through runDirect because Upsert mints its own identifier, and an
// ordering claim against random identifiers is one that passes or fails by
// luck. The identifier is rewritten before anything references the row, so no
// foreign key has anything to follow.
func seedTombstones(t *testing.T, db *storage.DB, path, libraryID string, rows []reapTombstone) []library.MediaFile {
	t.Helper()

	stored := make([]library.MediaFile, 0, len(rows))
	for _, row := range rows {
		file := seedFile(t, db, libraryID, row.path)
		runDirect(t, path, `UPDATE media_file SET id = '`+row.id+`', deleted_at = '`+row.at+
			`' WHERE id = '`+file.ID+`'`)
		restaged, err := db.MediaFiles().Get(t.Context(), row.id)
		if err != nil {
			t.Fatalf("reading the restaged tombstone %q back: %v", row.id, err)
		}
		if restaged.DeletedAt == nil {
			t.Fatalf("the restaged row %q is not tombstoned", row.id)
		}
		stored = append(stored, restaged)
	}
	return stored
}

// seedLive indexes count live files under a root and returns them as stored.
func seedLive(t *testing.T, db *storage.DB, libraryID string, count int) []library.MediaFile {
	t.Helper()

	files := make([]library.MediaFile, count)
	for i := range files {
		files[i] = seedFile(t, db, libraryID, "Live-"+strconv.Itoa(i)+".mp4")
	}
	return files
}

// pathBytes is the UTF-8 byte length of every row's relative path, summed —
// the quantity MeasureByLibrary reports as path bytes and maxBytes bounds.
func pathBytes(files ...library.MediaFile) int64 {
	var total int64
	for _, file := range files {
		total += int64(len(file.RelativePath))
	}
	return total
}

// fileIDs is the identifiers of a set of files, in the order given.
func fileIDs(files ...library.MediaFile) []string {
	ids := make([]string, len(files))
	for i, file := range files {
		ids[i] = file.ID
	}
	return ids
}

// expectReaped reports every identifier MediaFiles().Get still answers for.
func expectReaped(t *testing.T, db *storage.DB, ids ...string) {
	t.Helper()

	for _, id := range ids {
		if _, err := db.MediaFiles().Get(t.Context(), id); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get(%q) = %v, want ErrNotFound — the row should have been reaped",
				id, err)
		}
	}
}

// expectTombstoned reports every identifier that is gone or no longer marked.
func expectTombstoned(t *testing.T, db *storage.DB, ids ...string) {
	t.Helper()

	for _, id := range ids {
		file, err := db.MediaFiles().Get(t.Context(), id)
		if err != nil {
			t.Errorf("MediaFiles().Get(%q) = %v, want the tombstoned row kept", id, err)
			continue
		}
		if file.DeletedAt == nil {
			t.Errorf("MediaFile{%s}.DeletedAt = nil, want it still set — a reap does not resurrect", id)
		}
	}
}

// expectLive reports every identifier that is gone or has been marked.
func expectLive(t *testing.T, db *storage.DB, ids ...string) {
	t.Helper()

	for _, id := range ids {
		file, err := db.MediaFiles().Get(t.Context(), id)
		if err != nil {
			t.Errorf("MediaFiles().Get(%q) = %v, want the live row untouched", id, err)
			continue
		}
		if file.DeletedAt != nil {
			t.Errorf("MediaFile{%s}.DeletedAt = %v, want nil", id, file.DeletedAt)
		}
	}
}

// expectCount reports a root whose row count, as MeasureByLibrary reads it,
// is not want.
func expectCount(t *testing.T, db *storage.DB, libraryID string, want int) {
	t.Helper()

	if got, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), libraryID); err != nil || got != want {
		t.Errorf("MeasureByLibrary(%s) count = %d, %v; want %d, nil", libraryID, got, err, want)
	}
}

// TestReapOldestTombstonedToFit covers the early reap loadRoot runs on a root
// over maxIndexedFiles or maxIndexedBytes (#376). See scenarios 168 through
// 176 in the file header.
func TestReapOldestTombstonedToFit(t *testing.T) {
	t.Parallel()

	t.Run("a root exactly at both ceilings reaps nothing", func(t *testing.T) {
		// Attributes checked: the count and error returned, every row's
		// DeletedAt, and MeasureByLibrary's count afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		live := seedLive(t, db, root.ID, 2)
		tombs := seedTombstones(t, db, path, root.ID, reapStaggered)

		maxRows := len(live) + len(tombs)
		maxBytes := pathBytes(live...) + pathBytes(tombs...)
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, maxRows, maxBytes, nil)
		if err != nil || reaped != 0 {
			t.Errorf("ReapOldestTombstonedToFit() at exactly %d rows and %d bytes = %d, %v; want 0, nil "+
				"— both ceilings are inclusive, and a young tombstone is only worth taking early "+
				"when keeping it would refuse the root", maxRows, maxBytes, reaped, err)
		}
		expectTombstoned(t, db, fileIDs(tombs...)...)
		expectLive(t, db, fileIDs(live...)...)
		expectCount(t, db, root.ID, maxRows)
	})

	t.Run("a root over the row ceiling loses exactly its oldest tombstones", func(t *testing.T) {
		// Attributes checked: the count returned, ErrNotFound for the two
		// oldest, DeletedAt on the two newer, DeletedAt nil on every live row,
		// and MeasureByLibrary's count afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		live := seedLive(t, db, root.ID, 5)
		seedTombstones(t, db, path, root.ID, reapStaggered)

		// Nine rows against a ceiling of seven: two have to go, and which two
		// is the whole claim — see reapStaggered for why only oldest-first
		// picks {c, b}.
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 7, reapGenerous, nil)
		if err != nil {
			t.Fatalf("ReapOldestTombstonedToFit() = %v, want nil", err)
		}
		if reaped != 2 {
			t.Errorf("ReapOldestTombstonedToFit() reaped %d rows, want 2 — the fewest that bring nine "+
				"rows within a ceiling of seven", reaped)
		}
		expectReaped(t, db, "mf_reap_c", "mf_reap_b")
		expectTombstoned(t, db, "mf_reap_d", "mf_reap_a")
		expectLive(t, db, fileIDs(live...)...)
		expectCount(t, db, root.ID, 7)
	})

	t.Run("a root over the byte ceiling loses the oldest-first prefix, counted in bytes", func(t *testing.T) {
		// Attributes checked: the count returned, ErrNotFound for the two short
		// oldest rows, DeletedAt on the two long newer ones, the live row's
		// DeletedAt, and MeasureByLibrary's path bytes afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		live := seedFile(t, db, root.ID, "Lüge-"+strings.Repeat("ü", 20)+".mp4")
		// Oldest first: mf_reap_b and mf_reap_c are short, mf_reap_a and
		// mf_reap_d long. The two oldest are neither the first nor the last
		// two inserted, nor the two smallest or largest identifiers. Removing
		// either long row alone would free more bytes than the two short ones
		// together, so a reap that minimised rows takes one row here and
		// oldest-first takes two.
		tombs := seedTombstones(t, db, path, root.ID, []reapTombstone{
			{id: "mf_reap_a", path: "Über-lange-Geschichte.mp4", at: "2026-01-03T09:00:00Z"},
			{id: "mf_reap_b", path: "ü-1.mp4", at: "2026-01-01T09:00:00Z"},
			{id: "mf_reap_d", path: "Übermorgen-noch-länger.mp4", at: "2026-01-04T09:00:00Z"},
			{id: "mf_reap_c", path: "ü-2.mp4", at: "2026-01-02T09:00:00Z"},
		})
		oldest, second := tombs[1], tombs[3]

		total := pathBytes(live) + pathBytes(tombs...)
		maxBytes := total - pathBytes(oldest, second)
		runes := utf8.RuneCountInString(live.RelativePath)
		for _, tomb := range tombs {
			runes += utf8.RuneCountInString(tomb.RelativePath)
		}
		if int64(runes) > maxBytes {
			t.Fatalf("the fixture spells %d runes against a %d-byte ceiling, so a reap that counted "+
				"characters would reap too and the scenario no longer tells the two apart",
				runes, maxBytes)
		}

		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 100, maxBytes, nil)
		if err != nil {
			t.Fatalf("ReapOldestTombstonedToFit() = %v, want nil", err)
		}
		if reaped != 2 {
			t.Errorf("ReapOldestTombstonedToFit() reaped %d rows over a %d-byte ceiling on %d bytes, "+
				"want 2 — the two oldest, short as they are, rather than the one long row that "+
				"would fit in fewer deletes", reaped, maxBytes, total)
		}
		expectReaped(t, db, oldest.ID, second.ID)
		expectTombstoned(t, db, "mf_reap_a", "mf_reap_d")
		expectLive(t, db, live.ID)
		if _, got, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil || got != maxBytes {
			t.Errorf("MeasureByLibrary() path bytes after the reap = %d, %v; want %d, nil", got, err, maxBytes)
		}
	})

	t.Run("a root over both ceilings reaps as many as the stricter needs", func(t *testing.T) {
		// Attributes checked: the count returned, ErrNotFound for the three
		// oldest, and DeletedAt on the newest.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		live := seedLive(t, db, root.ID, 2)
		tombs := seedTombstones(t, db, path, root.ID, reapStaggered)

		// Six rows against five needs one reap; the byte ceiling is set so the
		// three oldest have to go and two do not suffice.
		threeOldest := pathBytes(tombs[3], tombs[0], tombs[2])
		maxBytes := pathBytes(live...) + pathBytes(tombs...) - threeOldest
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 5, maxBytes, nil)
		if err != nil {
			t.Fatalf("ReapOldestTombstonedToFit() = %v, want nil", err)
		}
		if reaped != 3 {
			t.Errorf("ReapOldestTombstonedToFit() reaped %d rows, want 3 — the row ceiling is met after "+
				"one, but the root is not within both until the byte ceiling is met too", reaped)
		}
		expectReaped(t, db, "mf_reap_c", "mf_reap_b", "mf_reap_d")
		expectTombstoned(t, db, "mf_reap_a")
		expectLive(t, db, fileIDs(live...)...)
	})

	t.Run("a root whose live rows alone exceed a ceiling reaps nothing", func(t *testing.T) {
		// Attributes checked: the count and error returned for each ceiling,
		// DeletedAt on every tombstone, and MeasureByLibrary's count afterwards.
		t.Parallel()

		for _, tc := range []struct {
			name     string
			maxRows  func(live []library.MediaFile) int
			maxBytes func(live []library.MediaFile) int64
		}{
			{
				name:     "rows",
				maxRows:  func(live []library.MediaFile) int { return len(live) - 1 },
				maxBytes: func([]library.MediaFile) int64 { return reapGenerous },
			},
			{
				name:     "bytes",
				maxRows:  func([]library.MediaFile) int { return 100 },
				maxBytes: func(live []library.MediaFile) int64 { return pathBytes(live...) - 1 },
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the count and error returned, every
				// tombstone's DeletedAt, and MeasureByLibrary's count.
				t.Parallel()

				db, path := openPairingIndex(t)
				root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
				live := seedLive(t, db, root.ID, 3)
				tombs := seedTombstones(t, db, path, root.ID, reapStaggered)

				// Reaping every tombstone would still leave the root refused,
				// so taking any of them early buys nothing and costs a
				// household the thirty days #98 promised.
				reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID,
					tc.maxRows(live), tc.maxBytes(live), nil)
				if err != nil || reaped != 0 {
					t.Errorf("ReapOldestTombstonedToFit() with the live rows alone over the %s ceiling "+
						"= %d, %v; want 0, nil", tc.name, reaped, err)
				}
				expectTombstoned(t, db, fileIDs(tombs...)...)
				expectCount(t, db, root.ID, len(live)+len(tombs))
			})
		}
	})

	t.Run("a spared tombstone is passed over for the next oldest", func(t *testing.T) {
		// Attributes checked: the count returned, ErrNotFound for the two
		// oldest unspared tombstones, DeletedAt still set on the spared one and
		// the newest, and MeasureByLibrary's count afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		seedLive(t, db, root.ID, 5)
		seedTombstones(t, db, path, root.ID, reapStaggered)

		// Tomb-C is the oldest, but a walk that just found it present is about
		// to resurrect it: reaping it would cost its identifiers for space the
		// same scan takes straight back.
		spare := func(relativePath string) bool { return relativePath == "Tomb-C.mp4" }
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 7, reapGenerous, spare)
		if err != nil || reaped != 2 {
			t.Fatalf("ReapOldestTombstonedToFit() = %d, %v; want 2, nil", reaped, err)
		}
		expectReaped(t, db, "mf_reap_b", "mf_reap_d")
		expectTombstoned(t, db, "mf_reap_c", "mf_reap_a")
		expectCount(t, db, root.ID, 7)
	})

	t.Run("a root that only fits by reaping spared tombstones loses none", func(t *testing.T) {
		// Attributes checked: the count and error returned, DeletedAt on every
		// tombstone, and MeasureByLibrary's count afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		seedLive(t, db, root.ID, 5)
		tombs := seedTombstones(t, db, path, root.ID, reapStaggered)

		// Nine rows against six needs three gone, and with two spared only two
		// are eligible: the root is refused whatever happens, so nothing goes.
		spare := func(relativePath string) bool {
			return relativePath == "Tomb-C.mp4" || relativePath == "Tomb-A.mp4"
		}
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 6, reapGenerous, spare)
		if err != nil || reaped != 0 {
			t.Errorf("ReapOldestTombstonedToFit() = %d, %v; want 0, nil", reaped, err)
		}
		expectTombstoned(t, db, fileIDs(tombs...)...)
		expectCount(t, db, root.ID, 9)
	})

	t.Run("another root's older tombstones are never taken", func(t *testing.T) {
		// Attributes checked: the count returned, MeasureByLibrary's count for
		// the other root and its tombstones' DeletedAt, and ErrNotFound for the
		// asked-about root's two oldest.
		t.Parallel()

		db, path := openPairingIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		seedLive(t, db, films.ID, 5)
		seedTombstones(t, db, path, films.ID, reapStaggered)
		// Older than anything under films and with smaller identifiers, so a
		// selection that forgot its library_id filter would reach these first.
		others := seedTombstones(t, db, path, shows.ID, []reapTombstone{
			{id: "mf_aaa_2", path: "Dark/Staffel 01/E02.mp4", at: "2025-12-02T09:00:00Z"},
			{id: "mf_aaa_1", path: "Dark/Staffel 01/E01.mp4", at: "2025-12-01T09:00:00Z"},
		})

		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), films.ID, 7, reapGenerous, nil)
		if err != nil || reaped != 2 {
			t.Errorf("ReapOldestTombstonedToFit() = %d, %v; want 2, nil", reaped, err)
		}
		expectReaped(t, db, "mf_reap_c", "mf_reap_b")
		expectTombstoned(t, db, fileIDs(others...)...)
		expectCount(t, db, shows.ID, len(others))
	})

	t.Run("a reaped row fires the cascade a kept tombstone does not", func(t *testing.T) {
		// Attributes checked: ErrNotFound from Movies().Get for a reaped
		// file's film, and the film identifiers ListIncludingTombstoned
		// returns afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		live := seedFile(t, db, root.ID, "Metropolis.mp4")
		tombs := seedTombstones(t, db, path, root.ID, reapStaggered)

		films := make(map[string]library.Movie, len(tombs)+1)
		films[live.ID] = seedMovie(t, db, root.ID, live.ID, "Metropolis")
		for _, tomb := range tombs {
			films[tomb.ID] = seedMovie(t, db, root.ID, tomb.ID, "Film "+tomb.ID)
		}

		// Five rows against three: the two oldest go, and their films with them.
		if reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 3,
			reapGenerous, nil); err != nil || reaped != 2 {
			t.Fatalf("ReapOldestTombstonedToFit() = %d, %v; want 2, nil", reaped, err)
		}

		if _, err := db.Movies().Get(t.Context(), films["mf_reap_c"].ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Movies().Get() for the reaped file's film = %v, want ErrNotFound", err)
		}
		listed, err := db.Movies().ListIncludingTombstoned(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListIncludingTombstoned() = %v, want nil", err)
		}
		got := movieIDs(listed)
		slices.Sort(got)
		want := []string{films[live.ID].ID, films["mf_reap_d"].ID, films["mf_reap_a"].ID}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("ListIncludingTombstoned() returned %v, want %v — the cascade takes the reaped "+
				"files' films, and a kept tombstone's film has to survive for a resurrection to "+
				"carry its ImageID forward", got, want)
		}
	})

	t.Run("a prefix longer than idChunkSize is reaped in full and in order", func(t *testing.T) {
		// Attributes checked: the count returned, MeasureByLibrary's count
		// afterwards, ErrNotFound for the first, the 1000th and the 1001st id in id order,
		// DeletedAt on the 1002nd and the last, and the live row's DeletedAt.
		t.Parallel()

		// idChunkSize, which this reap chunks its identifiers by, is
		// 500 and unexported: 1001 is two chunks plus a
		// remainder. Every tombstone shares one deleted_at, so the order inside
		// the prefix is decided by id alone, and a chunk that restarted its
		// ordering would take the wrong rows at a boundary.
		const tombstones, want = 1201, 1001

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		ids := seedFiles(t, db, root.ID, tombstones, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		live := seedFile(t, db, root.ID, "Bleibt.mp4")
		slices.Sort(ids)

		maxRows := tombstones + 1 - want
		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, maxRows, reapGenerous, nil)
		if err != nil {
			t.Fatalf("ReapOldestTombstonedToFit() = %v, want nil", err)
		}
		if reaped != want {
			t.Errorf("ReapOldestTombstonedToFit() reaped %d rows, want %d — a chunk boundary the loop "+
				"got wrong stops short or overshoots", reaped, want)
		}
		expectCount(t, db, root.ID, maxRows)
		expectReaped(t, db, ids[0], ids[want-2], ids[want-1])
		expectTombstoned(t, db, ids[want], ids[len(ids)-1])
		expectLive(t, db, live.ID)
	})

	t.Run("a tie on deleted_at reaps the smaller identifier first", func(t *testing.T) {
		// Attributes checked: the count returned, ErrNotFound for the smaller
		// id, and DeletedAt on the larger one, which was inserted first.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		seedTombstones(t, db, path, root.ID, []reapTombstone{
			{id: "mf_tie_b", path: "Tie-B.mp4", at: tombstoneBase},
			{id: "mf_tie_a", path: "Tie-A.mp4", at: tombstoneBase},
		})

		reaped, err := db.MediaFiles().ReapOldestTombstonedToFit(t.Context(), root.ID, 1, reapGenerous, nil)
		if err != nil || reaped != 1 {
			t.Fatalf("ReapOldestTombstonedToFit() = %d, %v; want 1, nil", reaped, err)
		}
		expectReaped(t, db, "mf_tie_a")
		expectTombstoned(t, db, "mf_tie_b")
	})
}

// filesByID reads every row under a root, tombstoned ones included, keyed on
// its identifier — the whole of what ClearTombstones could have moved, for a
// scenario comparing the root before a call against the root after it.
func filesByID(t *testing.T, db *storage.DB, libraryID string) map[string]library.MediaFile {
	t.Helper()

	files, err := db.MediaFiles().ListByLibrary(t.Context(), libraryID)
	if err != nil {
		t.Fatalf("listing the files under %q: %v", libraryID, err)
	}
	byID := make(map[string]library.MediaFile, len(files))
	for _, file := range files {
		byID[file.ID] = file
	}
	return byID
}

// TestClearTombstonesPastOneChunk covers scenario 268: a batch of identifiers
// longer than one IN list holds is resurrected in full, and no row outside it
// moves. See the file header.
//
// It pins what ClearTombstones does today, ahead of #1477 routing its chunk
// loop through a shared helper. Each case names a batch size against the
// boundary rather than against 500, so the three still fall on, one past and
// two-and-one past it if the chunk size changes.
func TestClearTombstonesPastOneChunk(t *testing.T) {
	t.Parallel()

	// chunk is how many identifiers ClearTombstones binds into one UPDATE.
	const chunk = storage.IDChunkSize

	for _, tc := range []struct {
		// name is the subtest's name: the batch size, said against the boundary.
		name string
		// count is how many tombstoned identifiers the call is handed.
		count int
	}{
		// A final chunk that is exactly full: the one shape where the loop ends
		// on the cached placeholder list rather than a shorter one.
		{name: "exactly one chunk", count: chunk},
		// The smallest batch that needs a second statement, of one identifier.
		{name: "one past a chunk", count: chunk + 1},
		// A full chunk that is neither the first statement nor the last.
		{name: "two chunks and a remainder", count: 2*chunk + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := openIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			ids := seedFiles(t, db, root.ID, tc.count, time.Now())
			// Two rows the batch does not name, one in each state: an UPDATE whose
			// IN list was dropped or widened would clear the first, and one that
			// wrote anything but NULL would mark the second.
			unnamed := seedFile(t, db, root.ID, "Bleibt-weg.mp4")
			tombstone(t, db, unnamed.ID)
			live := seedFile(t, db, root.ID, "Bleibt.mp4")

			before := filesByID(t, db, root.ID)
			if len(before) != tc.count+2 {
				t.Fatalf("the root holds %d rows before the call, want %d — the fixture is not "+
					"what the scenario describes", len(before), tc.count+2)
			}
			unnamedBefore := before[unnamed.ID].DeletedAt
			if unnamedBefore == nil {
				t.Fatal("the tombstoned row left out of the batch is not tombstoned before the call")
			}

			if err := db.MediaFiles().ClearTombstones(t.Context(), ids); err != nil {
				t.Fatalf("ClearTombstones() over %d ids = %v, want nil", tc.count, err)
			}

			after := filesByID(t, db, root.ID)
			if len(after) != len(before) {
				t.Fatalf("the root holds %d rows after ClearTombstones(), want the same %d — "+
					"clearing a tombstone neither adds nor removes a row", len(after), len(before))
			}

			// Every named row is live again. The positions are the ones in the
			// batch, which is what places a miss against a chunk boundary.
			named := make(map[string]bool, len(ids))
			var stillMarked []int
			for i, id := range ids {
				named[id] = true
				got, ok := after[id]
				if !ok {
					t.Fatalf("the row at batch position %d (%s) is gone after ClearTombstones()", i, id)
				}
				if got.DeletedAt != nil {
					stillMarked = append(stillMarked, i)
				}
			}
			if len(stillMarked) > 0 {
				t.Errorf("ClearTombstones() left %d of %d named rows tombstoned, at batch positions "+
					"%d to %d — a chunk boundary the loop got wrong leaves a whole group, or the "+
					"tail, marked", len(stillMarked), tc.count,
					stillMarked[0], stillMarked[len(stillMarked)-1])
			}

			// Nothing else about any row moved: a named row differs from what it
			// was by its DeletedAt alone, and an unnamed one not at all.
			var changed []string
			for id, want := range before {
				got := after[id]
				if named[id] {
					want.DeletedAt, got.DeletedAt = nil, nil
				}
				if !reflect.DeepEqual(got, want) {
					changed = append(changed, want.RelativePath)
				}
			}
			if len(changed) > 0 {
				slices.Sort(changed)
				t.Errorf("%d rows read back differently after ClearTombstones() beyond a named "+
					"row's DeletedAt, the first %q — clearing a tombstone touches deleted_at on "+
					"the rows it names and nothing else", len(changed), changed[0])
			}

			if got := after[unnamed.ID].DeletedAt; got == nil || !got.Equal(*unnamedBefore) {
				t.Errorf("MediaFile.DeletedAt = %v for the tombstoned row left out of the batch, "+
					"want %v unchanged", showPtr(got), *unnamedBefore)
			}
			if got := after[live.ID].DeletedAt; got != nil {
				t.Errorf("MediaFile.DeletedAt = %v for the live row left out of the batch, want nil", got)
			}
		})
	}
}

// equalPtr reports whether two optional values agree, counting nil as a value.
// The probe-derived fields use nil for "nothing recorded", which is a different
// fact from a zero, so a comparison that dereferenced blindly would report the
// two as equal.
func equalPtr[T comparable](got, want *T) bool {
	switch {
	case got == nil && want == nil:
		return true
	case got == nil || want == nil:
		return false
	}
	return *got == *want
}

// showPtr renders an optional value for a failure message.
func showPtr[T any](p *T) any {
	if p == nil {
		return "nil"
	}
	return *p
}
