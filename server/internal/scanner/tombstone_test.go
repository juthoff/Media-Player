// Tests for what a scan does about a file that goes away and comes back: the
// soft-delete lifecycle issue #98 put in place of the hard delete that used to
// cascade a vanished file's title — and its progress — out of the index.
//
// The whole of #98 is one promise: a mount that is merely offline must not cost
// the household anything it cannot get back. So removeVanished tombstones a
// media_file row rather than deleting it, every read a household reaches a
// title by filters on deleted_at instead, applyProbes resurrects a row whose
// path the walk sees again, and MediaFileRepo.ReapTombstoned is the only thing
// that ever fires the cascade — thirty days later, for a file nobody brought
// back. The scenarios below walk that lifecycle end to end against the real
// index, the real directory tree and the real fake-ffprobe child process every
// other scenario in this package uses; see scanner_test.go for the helpers.
//
// Package scanner_test: see scanner_test.go. Nothing unexported is reached for
// — the claims here are all visible through the repositories a handler reads
// and the Status a client polls.
//
// Scenarios (TestVanishedFilesAreTombstonedAndResurrected):
//  1. a film that vanishes and returns keeps its identifier and its progress —
//     checks: MediaFile.ID and DeletedAt across all three scans, Movie.ID,
//     Movies().Get and Movies().List while the file is gone and once it is
//     back, Counts.FilesRemoved and FilesUpdated, the stored Progress row, and
//     whether ListContinueWatching carries the film
//  2. repeated scans of a still-absent file report it removed once — checks:
//     Counts.FilesRemoved and LibrarySummary.FilesRemoved on the scan that
//     loses the file and on the two that follow it, and that MediaFile.
//     DeletedAt does not move on the repeats
//  3. a season whose only episode vanishes is hidden and comes back whole —
//     checks: Series().List and Series().Get, Seasons().ListBySeries against
//     Seasons().Get, Episodes().Get, then the same Series.ID, Season.ID,
//     Season.EpisodeCount, Episode.ID and MediaFile.ID once the file returns
//  4. reaping is a one-way door — checks: ReapTombstoned's returned count,
//     ErrNotFound from MediaFiles().Get, Movies().ListIncludingTombstoned for
//     the cascade, the freshly minted MediaFile.ID and Movie.ID after the file
//     comes back, and that the Progress row against the old title still reads
//     while ListContinueWatching no longer carries it
//  5. a file that comes back byte-for-byte identical is resurrected without
//     being re-probed — checks: the fake ffprobe's log across the third scan,
//     MediaFile.ID, DeletedAt, UpdatedAt and ProbedAt, Counts.FilesAdded and
//     FilesUpdated, Movies().Get, ListContinueWatching, and the untouched
//     second film's MediaFile.ID, DeletedAt and UpdatedAt
//  6. a returning file whose probe fails benignly is resurrected anyway —
//     checks: MediaFile.DeletedAt, ID and SizeBytes, the report entry's Path
//     and Reason, Movies().Get, and Counts.FilesUpdated
//
// Scenarios (TestAgedTombstonesAreReapedFromARootTheEmptyRootGuardRefuses):
//  7. a root the empty-root guard refuses still reaps its aged tombstones —
//     checks: Status.State and Status.Error, ErrNotFound from MediaFiles().Get
//     for the year-old row, and the guarded row's MediaFile.ID and DeletedAt
//
// Out of scope:
//   - The thirty-day window itself. mediaFileReapAfter is unexported and there
//     is no clock to wind forward, so every scenario here that needs an aged
//     tombstone stages one with backdateTombstone and, where it needs the reap
//     to have already happened, drives ReapTombstoned directly.
//   - What a tombstone does to a cached thumbnail, which thumbnail_test.go
//     drives — the frame outlives the tombstone and is only released by the
//     reap's cascade.
//   - The storage layer's own tombstone contract (Tombstone, TombstoneMany,
//     ClearTombstones, ReapTombstoned in isolation), which
//     internal/storage/mediafile_soft_delete_test.go drives.
//   - The empty-root guard's own rules, which rescan_test.go's TestEmptiedRoot
//     drives. Scenario 7 uses the refusal only as the setup for the reap that
//     runs in front of it.
package scanner_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// watchedPosition is how far into a title the scenarios below record somebody
// as having watched. An arbitrary number, but a specific one: what is being
// asserted is that this exact value survives a mount going away and coming
// back, so a zero or a round number that could also be a default would prove
// less than it looks.
const watchedPosition = 421.5

// recordProgress writes a playback position for the household profile against
// one title and returns it as stored.
//
// Progress is the one thing in the index a rescan cannot rebuild, so it is what
// #98 is ultimately protecting: the identifier a position names has to survive
// the file behind it disappearing, or the household loses the only copy of
// where it was. Every scenario here that makes that claim writes its position
// through this.
func recordProgress(t *testing.T, db *storage.DB, itemType library.ItemType, itemID string) library.Progress {
	t.Helper()

	stored, err := db.Progress().Upsert(t.Context(), library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        itemType,
		ItemID:          itemID,
		PositionSeconds: watchedPosition,
		DurationSeconds: defaultDuration,
	})
	if err != nil {
		t.Fatalf("recording playback progress against %q: %v", itemID, err)
	}
	return stored
}

// continueWatchingPosition returns the position ListContinueWatching reports
// for one title, and nil when the shelf does not carry it at all.
//
// The distinction is the whole point: the join in that query drops a title
// whose media_file row is tombstoned, so "not on the shelf" is what a household
// sees while the mount is away, and "on the shelf at the position it was left
// at" is what it must see once the mount is back. A pointer rather than a bool
// plus a float so that one call answers both halves.
func continueWatchingPosition(t *testing.T, db *storage.DB, itemID string) *float64 {
	t.Helper()

	items, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, storage.NoLimit)
	if err != nil {
		t.Fatalf("listing continue-watching: %v", err)
	}
	for _, item := range items {
		if item.ItemID == itemID {
			return &item.PositionSeconds
		}
	}
	return nil
}

// TestVanishedFilesAreTombstonedAndResurrected checks the soft-delete lifecycle
// a file goes through when it leaves the mount and comes back. See the file
// header for the scenario list.
func TestVanishedFilesAreTombstonedAndResurrected(t *testing.T) {
	t.Parallel()

	t.Run("a film that vanishes and returns keeps its identifier and its progress", func(t *testing.T) {
		// Attributes checked: MediaFile.ID and MediaFile.DeletedAt after each of
		// the three scans; Movie.ID; Movies().Get and Movies().List while the
		// file is absent and once it is back; Counts.FilesRemoved and
		// FilesUpdated; the stored Progress row's PositionSeconds; and whether
		// ListContinueWatching carries the film.
		t.Parallel()

		// The round trip #98 exists for, in its simplest form: a NAS that goes
		// away between two scans and comes back before the third. Two films
		// rather than one because a root that walks to nothing is refused
		// outright by a different guard, so the second film is what keeps this
		// scenario about the removal pass rather than about that refusal.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		original := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		film := movieNamed(t, db, roots[0].ID, "Casablanca")
		recordProgress(t, db, library.ItemMovie, film.ID)

		if got := continueWatchingPosition(t, db, film.ID); got == nil || *got != watchedPosition {
			t.Fatalf("continue-watching reports %s for the film before it vanished, want %v — the "+
				"rest of this scenario is about that position surviving, so it has to be there "+
				"first", show(got), watchedPosition)
		}

		removeUnder(t, films, "Casablanca.mp4")
		vanished := runScan(t, s, scanner.Request{})
		checkCounts(t, vanished.Counts, counts{seen: 1, removed: 1})

		// Marked, not deleted. Every read a household reaches the title by has
		// to behave exactly as it did when the row was cascaded away — the
		// household must not be shown a tile that plays nothing — while the row
		// itself, and the identifier progress was recorded against, stay put.
		gone := tombstonedFile(t, db, original.ID)
		if gone.RelativePath != "Casablanca.mp4" {
			t.Errorf("the tombstoned row is for %q, want %q — the tombstone must not move the "+
				"row it marks", gone.RelativePath, "Casablanca.mp4")
		}
		if _, err := db.Movies().Get(t.Context(), film.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Movies().Get() while the file is tombstoned = %v, want %v — a title whose "+
				"file the mount no longer has must read as unknown, not as found-but-unplayable",
				err, storage.ErrNotFound)
		}
		if listed := moviesUnder(t, db, roots[0].ID); len(listed) != 1 {
			t.Errorf("Movies().List() = %v while one film's file is tombstoned, want only the "+
				"film still on the mount", listed)
		}
		if got := continueWatchingPosition(t, db, film.ID); got != nil {
			t.Errorf("continue-watching still offers the film at %v while its file is gone — the "+
				"shelf is what a household taps to resume, so a row here is a tap that fails", *got)
		}

		// The mount comes back. The bytes are the ones the first scan indexed,
		// but the file is newly written, so its modification time has moved and
		// the scan re-probes it — which is the ordinary Upsert route to
		// clearing deleted_at, as distinct from scenario 5's byte-for-byte
		// return, which never reaches a probe at all.
		writeMedia(t, films, "Casablanca.mp4", defaultFiller)
		returned := runScan(t, s, scanner.Request{})
		checkCounts(t, returned.Counts, counts{seen: 2, updated: 1})

		back := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		if back.ID != original.ID {
			t.Errorf("MediaFile.ID = %q after the file came back, want %q — a returning file that "+
				"is re-minted rather than resurrected strands every progress row recorded "+
				"against the title it played", back.ID, original.ID)
		}

		if again, err := db.Movies().Get(t.Context(), film.ID); err != nil {
			t.Errorf("Movies().Get(%q) = %v, want the film back — the movie row was never "+
				"deleted, only hidden behind its file's tombstone", film.ID, err)
		} else if again.Title != film.Title {
			t.Errorf("Movie.Title = %q after the file came back, want %q", again.Title, film.Title)
		}
		if listed := moviesUnder(t, db, roots[0].ID); len(listed) != 2 {
			t.Errorf("Movies().List() = %v after the file came back, want both films", listed)
		}

		stored, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, film.ID)
		if err != nil {
			t.Fatalf("Progress().Get() after the round trip = %v, want the position still there", err)
		}
		if stored.PositionSeconds != watchedPosition {
			t.Errorf("Progress.PositionSeconds = %v, want %v — the one thing in this index that "+
				"cannot be rebuilt from the files", stored.PositionSeconds, watchedPosition)
		}
		if got := continueWatchingPosition(t, db, film.ID); got == nil || *got != watchedPosition {
			t.Errorf("continue-watching reports %s for the returned film, want %v — the whole of "+
				"#98 is that the household resumes where it left off rather than starting over",
				show(got), watchedPosition)
		}
	})

	t.Run("repeated scans of a still-absent file report it removed once", func(t *testing.T) {
		// Attributes checked: Counts.FilesRemoved and Report.Libraries[0].
		// FilesRemoved on the scan that loses the file and on the two that
		// follow it, and MediaFile.DeletedAt across those two.
		t.Parallel()

		// A mount that stays offline is scanned again and again. removeVanished
		// partitions an already-tombstoned, still-absent row into survivors
		// rather than into removed, precisely so this figure does not climb by
		// one on every scan of a library whose state has not moved since the
		// scan before — a household watching the report would otherwise be told
		// something is being lost every few minutes.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		original := liveFile(t, db, roots[0].ID, "Casablanca.mp4")

		removeUnder(t, films, "Casablanca.mp4")

		first := runScan(t, s, scanner.Request{})
		checkCounts(t, first.Counts, counts{seen: 1, removed: 1})
		if first.Report == nil || len(first.Report.Libraries) != 1 {
			t.Fatalf("Status.Report = %+v after the scan that lost the file, want one library "+
				"summary", first.Report)
		}
		if got := first.Report.Libraries[0].FilesRemoved; got != 1 {
			t.Errorf("LibrarySummary.FilesRemoved = %d on the scan that lost the file, want 1", got)
		}
		marked := tombstonedFile(t, db, original.ID)

		// Two more scans, with the file still absent and nothing else changed.
		for i, label := range []string{"the first repeat", "the second repeat"} {
			repeat := runScan(t, s, scanner.Request{})
			checkCounts(t, repeat.Counts, counts{seen: 1})
			if repeat.Report == nil || len(repeat.Report.Libraries) != 1 {
				t.Fatalf("Status.Report = %+v on %s, want one library summary", repeat.Report, label)
			}
			if got := repeat.Report.Libraries[0].FilesRemoved; got != 0 {
				t.Errorf("LibrarySummary.FilesRemoved = %d on %s (scan %d after the removal), want "+
					"0 — the row was already tombstoned and is still absent, so nothing about its "+
					"state moved this run", got, label, i+2)
			}

			// The timestamp is pinned to the first absence rather than pushed
			// forward on every repeat. Without that pin, a mount left offline
			// would never see deleted_at cross the retention window, and a
			// genuinely deleted file's row would sit in the index for ever.
			still := tombstonedFile(t, db, original.ID)
			if !still.DeletedAt.Equal(*marked.DeletedAt) {
				t.Errorf("MediaFile.DeletedAt = %v on %s, want %v unchanged — a tombstone that "+
					"moves forward on every scan of an offline mount is one the reap can never "+
					"act on", *still.DeletedAt, label, *marked.DeletedAt)
			}
		}
	})

	t.Run("a season whose only episode vanishes is hidden and comes back whole", func(t *testing.T) {
		// Attributes checked: Series().List and Series().Get for the emptied
		// series; Seasons().ListBySeries against Seasons().Get for its one
		// season; Episodes().Get; and, once the file returns, the same
		// Series.ID, Season.ID, Season.EpisodeCount, Episode.ID,
		// Episode.EpisodeNumber and MediaFile.ID.
		// series is deliberately shadowed nowhere here: the fixture root is
		// named seriesRoot so that "series" keeps meaning the row.
		t.Parallel()

		// The season is the interesting row. Its every episode is tombstoned, so
		// nothing under it can play — but the episode ROWS are still there, each
		// carrying the identifier a resurrection depends on, so
		// SeasonRepo.DeleteEmptyForLibrary must not prune it. What keeps it out
		// of the household's sight in the meantime is a read-time filter, not a
		// deletion, and this scenario pins the difference: hidden by
		// ListBySeries, still answering to Get.
		//
		// A second series is in the fixture only so the root does not walk to
		// nothing once Dark's one file goes; the empty-root guard is a different
		// scenario's subject.
		db := openIndex(t)
		fake := newFFprobe(t)
		seriesRoot := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Der Tatortreiniger (2011)/Staffel 01/01 - Der Fluch.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: seriesRoot})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 {
			t.Fatalf("the first scan gave Dark %d seasons, want 1", len(seasons))
		}
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 1 {
			t.Fatalf("the first scan gave Dark %d episodes, want 1", len(episodes))
		}
		season, episode := seasons[0], episodes[0]
		file := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")

		removeUnder(t, seriesRoot, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		vanished := runScan(t, s, scanner.Request{})
		checkCounts(t, vanished.Counts, counts{seen: 1, removed: 1})

		tombstonedFile(t, db, file.ID)
		if listed := seriesUnder(t, db, roots[0].ID); len(listed) != 1 || listed[0].ID != seriesNamed(t, db, roots[0].ID, "Der Tatortreiniger (2011)").ID {
			t.Errorf("Series().List() = %v while Dark's only file is tombstoned, want only the "+
				"series that still has one", listed)
		}
		if _, err := db.Series().Get(t.Context(), dark.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Series().Get(%q) = %v, want %v — a series with no live episode is not one a "+
				"household can open", dark.ID, err, storage.ErrNotFound)
		}
		if hidden := seasonsOf(t, db, dark.ID); len(hidden) != 0 {
			t.Errorf("Seasons().ListBySeries() = %v while every episode under the season is "+
				"tombstoned, want none — a season that plays nothing must not reach a client",
				hidden)
		}
		if _, err := db.Episodes().Get(t.Context(), episode.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Episodes().Get(%q) = %v, want %v", episode.ID, err, storage.ErrNotFound)
		}

		// Hidden, not deleted — the claim the whole scenario turns on.
		// SeasonRepo.Get is deliberately unfiltered, so it is what says the row
		// is still there to come back to. Pruning it here would have fired
		// season's own ON DELETE CASCADE onto the episode row below it and
		// destroyed the identifier the resurrection needs, in the very scan
		// that tombstoned the file.
		if survived, err := db.Seasons().Get(t.Context(), season.ID); err != nil {
			t.Fatalf("Seasons().Get(%q) = %v, want the row still there — DeleteEmptyForLibrary "+
				"prunes a season with no episode ROWS, never one whose rows are merely "+
				"tombstoned", season.ID, err)
		} else if survived.Number != season.Number {
			t.Errorf("Season.Number = %d, want %d unchanged", survived.Number, season.Number)
		}

		writeMedia(t, seriesRoot, "Dark/Staffel 01/01 - Geheimnisse.mp4", defaultFiller)
		returned := runScan(t, s, scanner.Request{})
		checkCounts(t, returned.Counts, counts{seen: 2, updated: 1})

		if again := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"); again.ID != file.ID {
			t.Errorf("MediaFile.ID = %q after the episode came back, want %q", again.ID, file.ID)
		}
		if again := seriesNamed(t, db, roots[0].ID, "Dark"); again.ID != dark.ID {
			t.Errorf("Series.ID = %q after the episode came back, want %q — the series row was "+
				"hidden, never rebuilt", again.ID, dark.ID)
		}
		backSeasons := seasonsOf(t, db, dark.ID)
		if len(backSeasons) != 1 {
			t.Fatalf("Seasons().ListBySeries() = %v after the episode came back, want the one "+
				"season visible again", backSeasons)
		}
		if backSeasons[0].ID != season.ID {
			t.Errorf("Season.ID = %q after the episode came back, want %q", backSeasons[0].ID, season.ID)
		}
		if backSeasons[0].EpisodeCount != 1 {
			t.Errorf("Season.EpisodeCount = %d, want 1 — the count reads live episodes, so it is "+
				"what says the season is whole again", backSeasons[0].EpisodeCount)
		}
		backEpisodes := episodesOf(t, db, dark.ID)
		if len(backEpisodes) != 1 {
			t.Fatalf("Episodes().ListBySeries() = %v after the episode came back, want one",
				backEpisodes)
		}
		if backEpisodes[0].ID != episode.ID {
			t.Errorf("Episode.ID = %q after it came back, want %q — the episode row outlived the "+
				"tombstone, so nothing had to be minted for it", backEpisodes[0].ID, episode.ID)
		}
		if backEpisodes[0].EpisodeNumber != episode.EpisodeNumber {
			t.Errorf("Episode.EpisodeNumber = %d, want %d unchanged",
				backEpisodes[0].EpisodeNumber, episode.EpisodeNumber)
		}
	})

	t.Run("reaping is a one-way door", func(t *testing.T) {
		// Attributes checked: ReapTombstoned's returned count; ErrNotFound from
		// MediaFiles().Get for the reaped row; Movies().ListIncludingTombstoned
		// before and after the reap, for the cascade; the MediaFile.ID and
		// Movie.ID the file gets when it comes back; and that Progress().Get
		// still answers for the old title while ListContinueWatching does not
		// carry it.
		t.Parallel()

		// Every scenario above is about the resurrection window staying open.
		// This is what it costs when the window closes: the reap fires the
		// cascade removeVanished deliberately deferred, and there is no way
		// back. ADR 0011 accepts that — a file gone for a full retention window
		// is a file gone — and the point of pinning it here is that the loss is
		// bounded and named rather than surprising: a fresh identifier, and a
		// progress row that is orphaned rather than an error.
		db, indexPath := openIndexAt(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		original := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		film := movieNamed(t, db, roots[0].ID, "Casablanca")
		recordProgress(t, db, library.ItemMovie, film.ID)

		removeUnder(t, films, "Casablanca.mp4")
		runScan(t, s, scanner.Request{})
		tombstonedFile(t, db, original.ID)

		before, err := db.Movies().ListIncludingTombstoned(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing every movie row before the reap: %v", err)
		}
		if len(before) != 2 {
			t.Fatalf("the index holds %d movie rows before the reap, want both — a tombstoned "+
				"file's title is hidden, not deleted, which is what the reap below changes",
				len(before))
		}

		// The retention window elapses. Staged rather than waited out:
		// mediaFileReapAfter is thirty days, unexported, and there is no clock
		// to wind forward, so the tombstone is back-dated through a connection
		// of the test's own and the reap is then driven directly with a cutoff
		// that sits after it.
		backdateTombstone(t, indexPath, original.ID, time.Now().Add(-365*24*time.Hour))
		reaped, err := db.MediaFiles().ReapTombstoned(t.Context(), roots[0].ID, time.Now())
		if err != nil {
			t.Fatalf("ReapTombstoned() = %v, want nil", err)
		}
		if reaped != 1 {
			t.Fatalf("ReapTombstoned() reaped %d rows, want the one year-old tombstone — the rest "+
				"of this scenario turns on the cascade it fires", reaped)
		}

		if _, err := db.MediaFiles().Get(t.Context(), original.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get(%q) after the reap = %v, want %v — the row is gone for "+
				"good, which is the whole difference between a tombstone and a reap",
				original.ID, err, storage.ErrNotFound)
		}
		after, err := db.Movies().ListIncludingTombstoned(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing every movie row after the reap: %v", err)
		}
		if len(after) != 1 || after[0].ID == film.ID {
			t.Errorf("the index holds %v after the reap, want only the film still on the mount — "+
				"ON DELETE CASCADE fires on the real DELETE the reap issues, taking the title "+
				"with the file", after)
		}

		// The household puts the file back, a month too late.
		writeMedia(t, films, "Casablanca.mp4", defaultFiller)
		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 1})

		reborn := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		if reborn.ID == original.ID {
			t.Errorf("MediaFile.ID = %q after a reaped file came back, want a freshly minted one "+
				"— nothing was left to resurrect, so this row is new by definition", reborn.ID)
		}
		rebornFilm := movieNamed(t, db, roots[0].ID, "Casablanca")
		if rebornFilm.ID == film.ID {
			t.Errorf("Movie.ID = %q after a reaped file came back, want a freshly minted one — "+
				"identifiers are minted rather than derived from a path, so a title the cascade "+
				"took never comes back as itself", rebornFilm.ID)
		}

		// Orphaned, not an error. progress.item_id deliberately carries no
		// foreign key, so the position outlives the title it named — the row
		// is still readable, it simply names nothing any listing will join.
		stranded, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, film.ID)
		if err != nil {
			t.Fatalf("Progress().Get() for the reaped title = %v, want the row still readable — "+
				"the reap must not take the household's viewing history with it", err)
		}
		if stranded.PositionSeconds != watchedPosition {
			t.Errorf("Progress.PositionSeconds = %v, want %v unchanged",
				stranded.PositionSeconds, watchedPosition)
		}
		if got := continueWatchingPosition(t, db, film.ID); got != nil {
			t.Errorf("continue-watching still offers the reaped title at %v — the row it names is "+
				"gone, so the shelf has nothing to render and must drop it", *got)
		}
		if got := continueWatchingPosition(t, db, rebornFilm.ID); got != nil {
			t.Errorf("continue-watching offers the re-minted title at %v — no position was ever "+
				"recorded against this identifier, and a rescan must not invent one", *got)
		}
	})

	t.Run("a file that comes back byte-for-byte identical is resurrected without being re-probed", func(t *testing.T) {
		// Attributes checked: the base names the fake ffprobe was asked about
		// across the third scan; MediaFile.ID, DeletedAt, UpdatedAt and
		// ProbedAt; Counts.FilesAdded and FilesUpdated; Movies().Get;
		// ListContinueWatching's position; and the untouched second film's
		// MediaFile.ID, DeletedAt and UpdatedAt.
		t.Parallel()

		// This is the residue case applyProbes' own resurrection pass exists
		// for. needsProbe only asks whether size or modification time moved, so
		// a file that comes back exactly as it left never becomes a probe
		// target, upsertMediaFileOne's deleted_at-clearing write never runs for
		// it, and without ClearTombstones the row would stay marked gone on a
		// file the walk plainly just found — and would eventually be reaped.
		//
		// os.Rename out of the root and back, rather than a delete and a
		// rewrite: it is the same inode either way, so the size and the
		// nanosecond modification time the row was written from are exactly the
		// ones the third walk sees. A rewritten file would move mtime and quietly
		// turn this into scenario 1.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		original := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		control := liveFile(t, db, roots[0].ID, "Metropolis.mp4")
		film := movieNamed(t, db, roots[0].ID, "Casablanca")
		recordProgress(t, db, library.ItemMovie, film.ID)

		inRoot := filepath.Join(films, "Casablanca.mp4")
		stashed := filepath.Join(t.TempDir(), "Casablanca.mp4")
		if err := os.Rename(inRoot, stashed); err != nil {
			t.Fatalf("moving the film out of the library root: %v", err)
		}

		vanished := runScan(t, s, scanner.Request{})
		checkCounts(t, vanished.Counts, counts{seen: 1, removed: 1})
		tombstonedFile(t, db, original.ID)

		if err := os.Rename(stashed, inRoot); err != nil {
			t.Fatalf("moving the film back into the library root: %v", err)
		}

		// The instrument the central claim rests on: the fake's log only ever
		// grows, so what it gains across the third scan is exactly what that
		// scan forked ffprobe for.
		beforeReturn := fake.probes(t)
		returned := runScan(t, s, scanner.Request{})
		checkCounts(t, returned.Counts, counts{seen: 2})

		if probed := probesAfter(t, fake, beforeReturn); len(probed) != 0 {
			t.Errorf("the scan that resurrected the film asked ffprobe about %v, want nothing — "+
				"a file that returns byte-for-byte identical needs no probe, and re-probing it "+
				"would make every mount coming back cost a full re-read of the library over SMB",
				probed)
		}

		back := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		if back.ID != original.ID {
			t.Errorf("MediaFile.ID = %q after the file came back, want %q", back.ID, original.ID)
		}
		// UpdatedAt and ProbedAt are what separate the two routes out of a
		// tombstone. ClearTombstones writes deleted_at and nothing else; an
		// Upsert would move both of these. If either has moved, the row was
		// rewritten rather than resurrected, whatever the identifier says.
		if !back.UpdatedAt.Equal(original.UpdatedAt) {
			t.Errorf("MediaFile.UpdatedAt = %v after the resurrection, want %v unchanged — a "+
				"moved timestamp means the row went through an Upsert, which is the path this "+
				"scenario exists to prove was not taken", back.UpdatedAt, original.UpdatedAt)
		}
		if back.ProbedAt == nil || original.ProbedAt == nil || !back.ProbedAt.Equal(*original.ProbedAt) {
			t.Errorf("MediaFile.ProbedAt = %s after the resurrection, want %s unchanged — the "+
				"stored probe is still the first scan's, because no second one ever ran",
				show(back.ProbedAt), show(original.ProbedAt))
		}

		if again, err := db.Movies().Get(t.Context(), film.ID); err != nil {
			t.Errorf("Movies().Get(%q) = %v, want the film back", film.ID, err)
		} else if again.ID != film.ID {
			t.Errorf("Movie.ID = %q, want %q", again.ID, film.ID)
		}
		if got := continueWatchingPosition(t, db, film.ID); got == nil || *got != watchedPosition {
			t.Errorf("continue-watching reports %s for the returned film, want %v",
				show(got), watchedPosition)
		}

		// The control. Nothing was ever done to this film, so a resurrection
		// pass that reached wider than the one path it was given would show up
		// here as a moved timestamp or a cleared marker on a row that never
		// needed either.
		stillThere := liveFileID(t, db, control.ID)
		if stillThere.RelativePath != control.RelativePath {
			t.Errorf("the untouched film's RelativePath = %q, want %q",
				stillThere.RelativePath, control.RelativePath)
		}
		if !stillThere.UpdatedAt.Equal(control.UpdatedAt) {
			t.Errorf("the untouched film's MediaFile.UpdatedAt = %v, want %v unchanged — nothing "+
				"about the neighbour changed, so nothing about its row should have",
				stillThere.UpdatedAt, control.UpdatedAt)
		}
	})

	t.Run("a returning file whose probe fails benignly is resurrected anyway", func(t *testing.T) {
		// Attributes checked: MediaFile.DeletedAt, MediaFile.ID and
		// MediaFile.SizeBytes; the report entry's Path and Reason;
		// Movies().Get; and Counts.FilesUpdated.
		t.Parallel()

		// The second residue case. Here the file did change enough to be
		// re-probed — so needsProbe says yes and the file becomes a target —
		// but the probe comes back as an unexplained refusal, which is kept
		// rather than dropped: result.present is true, result.indexed is false,
		// and applyProbes carries the stored, still-tombstoned row forward
		// verbatim. Nothing in the probe-or-no-probe pass clears deleted_at on
		// that route either, so the resurrection pass has to.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		original := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		film := movieNamed(t, db, roots[0].ID, "Casablanca")

		removeUnder(t, films, "Casablanca.mp4")
		vanished := runScan(t, s, scanner.Request{})
		checkCounts(t, vanished.Counts, counts{seen: 1, removed: 1})
		tombstonedFile(t, db, original.ID)

		// Back at a different size, so this walk's stat pair disagrees with the
		// stored one and needsProbe is true. The fake identifies a file by a
		// marker written into its own bytes at creation, so the rewritten file
		// still answers to the same base name.
		writeMedia(t, films, "Casablanca.mp4", defaultFiller*4)
		fake.refusesOpaquely(t, "Casablanca.mp4")

		returned := runScan(t, s, scanner.Request{})
		if returned.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a refusal ffprobe did not explain is not "+
				"a failed scan", returned.State, returned.Error, scanner.StateCompleted)
		}
		checkCounts(t, returned.Counts, counts{seen: 2, unmatched: 1})

		back := liveFile(t, db, roots[0].ID, "Casablanca.mp4")
		if back.ID != original.ID {
			t.Errorf("MediaFile.ID = %q after the file came back, want %q — an unexplained "+
				"refusal says nothing about whether the file is there, and the walk plainly "+
				"found it", back.ID, original.ID)
		}
		// Resurrected, not re-indexed. The probe produced nothing to write, so
		// the row is the one the first scan wrote — right down to a size the
		// file on disk no longer has.
		if back.SizeBytes != original.SizeBytes {
			t.Errorf("MediaFile.SizeBytes = %d, want %d — the row was kept, not rewritten, so a "+
				"refused probe must not have moved a single probe-derived column",
				back.SizeBytes, original.SizeBytes)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Casablanca.mp4" {
			t.Fatalf("the root reports %v, want the one file ffprobe refused opaquely", report)
		}
		if report[0].Reason != scanner.ReasonProbeRefusalUnexplained {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the refusal named no fault to blame "+
				"the file for", report[0].Reason, scanner.ReasonProbeRefusalUnexplained)
		}

		if again, err := db.Movies().Get(t.Context(), film.ID); err != nil {
			t.Errorf("Movies().Get(%q) = %v, want the film back — the file is on the mount again, "+
				"and a probe this server could not interpret is no reason to keep the title "+
				"hidden", film.ID, err)
		} else if again.ID != film.ID {
			t.Errorf("Movie.ID = %q, want %q", again.ID, film.ID)
		}
	})
}

// TestAgedTombstonesAreReapedFromARootTheEmptyRootGuardRefuses checks that the
// reap scanRoot runs ahead of everything else still runs for a root that then
// fails. See the file header for the scenario list.
func TestAgedTombstonesAreReapedFromARootTheEmptyRootGuardRefuses(t *testing.T) {
	t.Parallel()

	// Attributes checked: Status.State and Status.Error; ErrNotFound from
	// MediaFiles().Get for the year-old row; and the MediaFile.ID and
	// DeletedAt of the row the guard protected.

	// scanRoot runs ReapTombstoned before loadRoot, before the empty-root
	// guard, before removeVanished and before the report — deliberately, and
	// this is what that ordering buys. Reaping acts only on a deleted_at some
	// earlier, already-vetted scan committed plus a full retention window of
	// nobody bringing the file back; nothing about this walk finding the root
	// empty bears on that. Fold the reap in behind the guard and a root whose
	// tombstones alone push its row count past maxIndexedFiles could never
	// reach the pass that would relieve it.
	db, indexPath := openIndexAt(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Casablanca.mp4")
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	s := newScanner(t, db, fake)

	runScan(t, s, scanner.Request{})
	protected := liveFile(t, db, roots[0].ID, "Casablanca.mp4")

	// A row an earlier scan indexed at a path nothing on disk has corresponded
	// to since, tombstoned a year ago. Seeded directly because the point is its
	// age, and no call this package exposes can produce a deleted_at older than
	// the moment it was made.
	longGone := seedIndexedRow(t, db, roots[0].ID, "Nie wieder gesehen.mp4")
	backdateTombstone(t, indexPath, longGone.ID, time.Now().Add(-365*24*time.Hour))

	// And now the mount goes: the walk finds nothing, the index still holds a
	// live row, and the walk was not truncated — the guard's own trigger,
	// exactly as it looks when a CIFS mount has not come back after a reboot.
	removeUnder(t, films, "Casablanca.mp4")

	status := runScan(t, s, scanner.Request{})

	if status.State != scanner.StateFailed {
		t.Fatalf("Status.State = %q (%s), want %q — a root that walks to nothing has to fail "+
			"loudly rather than reconcile itself away", status.State, status.Error,
			scanner.StateFailed)
	}
	if !strings.Contains(status.Error, "allowEmptyRoot") {
		t.Errorf("Status.Error = %q, want it to name allowEmptyRoot — this sentence is where an "+
			"operator finds out what actually gets past the refusal", status.Error)
	}
	if !strings.Contains(status.Error, "Filme") {
		t.Errorf("Status.Error = %q, want it to name the Filme root", status.Error)
	}
	if strings.Contains(status.Error, films) {
		t.Errorf("Status.Error = %q, want it to disclose no mount point — this string is served "+
			"to clients and the contract forbids an absolute path in one", status.Error)
	}

	// The reap ran anyway. It sits ahead of every pass this run abandoned, so a
	// root that refuses to reconcile still lets go of what it is no longer owed
	// a resurrection window for.
	if _, err := db.MediaFiles().Get(t.Context(), longGone.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("MediaFiles().Get(%q) = %v, want %v — a row tombstoned a year ago is owed no "+
			"further resurrection window, and this root refusing to reconcile says nothing "+
			"about it", longGone.ID, err, storage.ErrNotFound)
	}

	// And the row the guard exists to protect is untouched: not tombstoned, not
	// reaped, exactly as the last successful scan left it. The two are asserted
	// together on purpose — a change that reaped by age alone, without the
	// library and deleted_at filters, would take this one too.
	survivor := liveFileID(t, db, protected.ID)
	if survivor.RelativePath != protected.RelativePath {
		t.Errorf("the protected row's RelativePath = %q, want %q",
			survivor.RelativePath, protected.RelativePath)
	}
}
