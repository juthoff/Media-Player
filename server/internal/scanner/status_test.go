// Tests for what a run reports about itself: which roots it covered, what it
// could not reach, what it refuses to start, and what it leaves behind when it
// is stopped.
//
// Everything here is about Start's answers and Status's, rather than about the
// rows a scan writes — those are scan_test.go's and rescan_test.go's. The three
// errors Start can return are all answers about the request rather than about
// the library, which is why a scan that has begun reports its problems through
// Status.Error instead: by then the caller has already been told the run was
// accepted.
//
// Two scenarios need a run that is still going when they look at it. They get
// one by telling the fake ffprobe to dawdle, which is the closest a test can
// stand to the real thing — a mount that answers slowly.
//
// Package scanner_test: see scanner_test.go.
//
// Scenarios:
//  1. a root that cannot be read fails the run without touching the index —
//     checks: Status.State, Status.Error and that it names the library rather
//     than the mount point, the rows indexed under the failed root, the report's
//     library list, and that the other configured root was scanned anyway
//  2. a second scan is refused while one is running — checks: the error from
//     the second Start, Status.State and Status.StartedAt while it is refused,
//     and the counters of the run that was allowed to finish
//  3. a shutdown mid-run leaves the index consistent — checks: Status.State and
//     Status.Error, that the row of a file deleted from the mount is still
//     there, that the untouched rows are still there, and ErrClosed from a
//     later Start
//  4. the report describes each root separately and the run as their sum —
//     checks: LibrarySummary.Name, Type, FilesSeen, FilesAdded and
//     AmbiguousSeasons per root, the run totals against the sum of them, the
//     order and uniqueness of Report.Unmatched, that Report.Truncated is false
//     for an ordinary run, and the episode numbers of an ambiguous season
//  5. a request naming roots scans only those, and an unknown one scans nothing
//     — checks: which roots hold rows afterwards, the report's library list,
//     the number of probes, that Start returns ErrNoSuchLibrary, and that
//     Status still describes the previous run
//  6. a root past the report's cap is truncated while the count stays true —
//     checks: Status.State, len(Report.Unmatched) against the contract's
//     maxItems, Report.Truncated, the Path of the first and last entry kept and
//     the absence of the one past the cap, Counts.Unmatched as the uncapped
//     total, the unmatched_file rows the index holds, and the flag, the list,
//     the counts and the rows again after a rescan of the tidied-up root
//  7. what a macOS client leaves on the share is skipped rather than reported —
//     three sub-tests. The first checks, for a ".DS_Store", for a "._" resource
//     fork carrying its real sibling's extension and for media inside a
//     ".Trashes" directory: Status.State, Report.Unmatched, Report.Truncated,
//     the unmatched_file rows, ErrNotFound from MediaFiles().GetByLocation for
//     each of the three, the base names ffprobe was asked about,
//     Counts.FilesSeen, FilesAdded and Unmatched, LibrarySummary.FilesSeen and
//     FilesAdded, and the Movie rows — one of which is also the claim that a
//     folder with a dot in the middle of its name is descended into rather than
//     pruned. The second covers the other name the rule must not catch: a
//     library root whose own name begins with a dot is walked all the same,
//     which checks Status.State, the same counters and Movie.Title again. The
//     third is the upgrade path — a media_file row an earlier build wrote for a
//     fork is deleted by the next scan — and checks Status.State,
//     Counts.FilesSeen, FilesAdded and FilesRemoved, LibrarySummary.FilesRemoved,
//     ErrNotFound from MediaFiles().Get, MediaFiles().GetByLocation and
//     Movies().Get for the row and the tile it carried, that the removal earns
//     neither a report entry nor an unmatched_file row, that ffprobe was asked
//     about the surviving film alone, and that film's Movie.ID, Movie.Title and
//     MediaFile.ID
//
// Out of scope:
//   - The HTTP layer that will map these onto 202, 409 and 404. The operations
//     still answer 501; issue #9 is where they stop.
//   - A root that becomes unreadable partway through a walk. Reproducing it
//     needs the mount to go away mid-scan, which is an integration harness
//     rather than a scenario; what is covered here is the whole-root case,
//     which takes the same path.
//   - A whole-library scan asserting that the ordinary fixtures gained nothing
//     from #50. Every tree this package writes is dotfile-free already, so the
//     rest of the suite passing unchanged is that regression check, and a
//     seventh copy of a full scan would only restate it.
package scanner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// TestStatus checks what a run reports and what Start refuses. See the file
// header for the scenario list.
func TestStatus(t *testing.T) {
	t.Parallel()

	t.Run("a root that cannot be read fails the run without touching the index", func(t *testing.T) {
		// Attributes checked: Status.State, Status.Error and the absence of a
		// mount point in it, the media_file and movie rows under the failed root,
		// Report.Libraries, and the file added under the other root.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// An unreadable directory is never treated as an empty one. Doing so would
		// make a mount that hiccuped indistinguishable from a library somebody
		// emptied, and the removal pass would then delete every title below it.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		series := writeTree(t, "Dark/Staffel 01/01 - Anfang.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		filesBefore, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing the indexed files: %v", err)
		}
		if len(filesBefore) != 2 {
			t.Fatalf("the first scan indexed %d films, want 2", len(filesBefore))
		}

		if err := os.Chmod(films, 0o000); err != nil {
			t.Fatalf("making the library root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(films, 0o700)
		})
		// Added while the first root is unreachable, to prove the second root is
		// still scanned: refusing to scan the third root because the second one's
		// NAS is down is a mistake this server declines to make anywhere.
		writeMedia(t, series, "Dark/Staffel 01/02 - Weiter.mp4", defaultFiller)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateFailed {
			t.Errorf("Status.State = %q, want %q — a root that could not be read is not a scan "+
				"that succeeded", status.State, scanner.StateFailed)
		}
		if !strings.Contains(status.Error, "Filme") {
			t.Errorf("Status.Error = %q, want it to name the library %q: the configured name is "+
				"what an operator sees in the add-on's own options form", status.Error, "Filme")
		}
		if strings.Contains(status.Error, films) || strings.Contains(status.Error, "/") ||
			strings.Contains(status.Error, "..") {
			t.Errorf("Status.Error = %q, want no mount point and no parent segment in it: the "+
				"contract serves this string to clients", status.Error)
		}

		// Whatever the run indexed before it stopped stays indexed, and the root it
		// could not walk is left exactly as it was.
		filesAfter, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing the indexed files after the failed scan: %v", err)
		}
		if len(filesAfter) != len(filesBefore) {
			t.Fatalf("the unreachable root holds %d files, want the %d it held before — a "+
				"removal pass over a root nobody could read would empty the library",
				len(filesAfter), len(filesBefore))
		}
		for i := range filesBefore {
			if filesAfter[i].ID != filesBefore[i].ID || !filesAfter[i].UpdatedAt.Equal(filesBefore[i].UpdatedAt) {
				t.Errorf("the file %q changed across a scan that could not read its root",
					filesBefore[i].RelativePath)
			}
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("the unreachable root holds %d films, want 2 untouched", len(films))
		}

		if status.Report == nil || len(status.Report.Libraries) != 1 {
			t.Fatalf("the report covers %+v, want only the root that could be walked", status.Report)
		}
		if got := status.Report.Libraries[0].Name; got != "Serien" {
			t.Errorf("the report's only root is %q, want %q", got, "Serien")
		}
		checkCounts(t, status.Counts, counts{seen: 2, added: 1})
		if _, err := db.MediaFiles().GetByLocation(t.Context(), roots[1].ID,
			"Dark/Staffel 01/02 - Weiter.mp4"); err != nil {
			t.Errorf("the file added under the second root = %v, want it indexed: one "+
				"unreachable root must not stop the others", err)
		}
	})

	t.Run("a second scan is refused while one is running", func(t *testing.T) {
		// Attributes checked: the error from the second Start, Status.State and
		// Status.StartedAt while the first run is in flight, and the first run's
		// counters once it finishes.
		t.Parallel()

		// One scan at a time: a second scan of the same tree is the same work, and
		// the household's trigger for one is a button. The contract answers 409
		// rather than queueing.
		db := openIndex(t)
		fake := newFFprobe(t)
		fake.dawdles(t, 1)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4", "Nosferatu.mp4")
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		admitted, err := s.Start(t.Context(), scanner.Request{})
		if err != nil {
			t.Fatalf("the first Start() = %v, want the scan admitted", err)
		}
		if admitted.State != scanner.StateRunning {
			t.Fatalf("the admitted scan reports %q, want %q", admitted.State, scanner.StateRunning)
		}
		if admitted.StartedAt == nil {
			t.Fatal("the admitted scan has no StartedAt")
		}

		if _, err := s.Start(t.Context(), scanner.Request{}); !errors.Is(err, scanner.ErrScanInProgress) {
			t.Errorf("the second Start() = %v, want ErrScanInProgress — two scans of one tree "+
				"would probe every file twice and race each other's writes", err)
		}

		// The refusal changes nothing about the run in flight, which is the half a
		// caller cares about: its poll still describes the scan it started.
		during := s.Status()
		if during.State != scanner.StateRunning {
			t.Errorf("Status.State = %q after the refusal, want the first run still %q",
				during.State, scanner.StateRunning)
		}
		if during.StartedAt == nil || !during.StartedAt.Equal(*admitted.StartedAt) {
			t.Errorf("Status.StartedAt = %v after the refusal, want the first run's %v",
				during.StartedAt, admitted.StartedAt)
		}

		status := awaitScan(t, s)
		if status.State != scanner.StateCompleted {
			t.Fatalf("the first run ended %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 3, added: 3})
		if probed := len(fake.probes(t)); probed != 3 {
			t.Errorf("ffprobe ran %d times, want 3 — the refused scan must not have probed "+
				"anything of its own", probed)
		}
	})

	t.Run("a shutdown mid-run leaves the index consistent", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error after Shutdown, the
		// media_file row of a file deleted from the mount, the rows of the files
		// that did not change, and the error from a Start afterwards.
		t.Parallel()

		// A cancelled run keeps every media_file row it already wrote, because
		// each is a true statement about a file; and no root whose walk did not
		// finish reaches its removal pass, so nothing is deleted on the way out.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		deleted := mediaFileAt(t, db, roots[0].ID, "Metropolis.mp4")
		kept := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")

		// The second run has something to probe — a new file — so that it is still
		// inside the probe pass when the shutdown arrives, and something to remove,
		// so that what it did not do is observable.
		fake.dawdles(t, 5)
		removeUnder(t, films, "Metropolis.mp4")
		writeMedia(t, films, "Nosferatu.mp4", defaultFiller)

		if _, err := s.Start(t.Context(), scanner.Request{}); err != nil {
			t.Fatalf("Start() = %v, want the scan admitted", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), scanDeadline)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown() = %v, want it to return once the run has stopped — the index "+
				"is closed behind it, and a scan still writing into that handle is the one "+
				"failure this package can cause outside itself", err)
		}

		status := s.Status()
		if status.State != scanner.StateFailed {
			t.Errorf("Status.State = %q, want %q — a run cut short is never recorded as a "+
				"completed one, because the roots it did not reach were not reconciled",
				status.State, scanner.StateFailed)
		}
		if got, want := status.Error, "the scan was interrupted"; got != want {
			t.Errorf("Status.Error = %q, want %q", got, want)
		}

		if _, err := db.MediaFiles().Get(t.Context(), deleted.ID); err != nil {
			t.Errorf("the row for the file deleted from the mount = %v, want it still there: a "+
				"walk that did not finish has seen none of the files it did not reach, so "+
				"nothing may be removed on the way out", err)
		}
		if still := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4"); still.ID != kept.ID ||
			!still.UpdatedAt.Equal(kept.UpdatedAt) {
			t.Errorf("the untouched file is now %q updated %v, was %q updated %v",
				still.ID, still.UpdatedAt, kept.ID, kept.UpdatedAt)
		}

		if _, err := s.Start(t.Context(), scanner.Request{}); !errors.Is(err, scanner.ErrClosed) {
			t.Errorf("Start() after Shutdown = %v, want ErrClosed — the index is closing "+
				"behind it, so a scan admitted here would write into a handle about to go "+
				"away", err)
		}
	})

	t.Run("the report describes each root separately and the run as their sum", func(t *testing.T) {
		// Attributes checked: each LibrarySummary's Name, Type, FilesSeen,
		// FilesAdded and AmbiguousSeasons; Counts against the sum of the
		// summaries; the order and uniqueness of Report.Unmatched and each entry's
		// Reason; Report.Truncated; and the episode numbers of the ambiguous
		// season.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		writeUnder(t, films, "Notizen.txt", []byte("nichts zu sehen\n"))
		// Staffel 01 starts at 7: too high to be counting from the start of its
		// own season, and with no previous season to continue from. That is the
		// ambiguous case, and it is indexed with its numbers as written rather
		// than guessed at. Staffel 02 starts at 1 and is the ordinary case, so
		// exactly one season under this root is ambiguous.
		series := writeTree(t,
			"Babylon Berlin/Staffel 01/07 - Der Anschlag.mp4",
			"Babylon Berlin/Staffel 01/08 - Die Kanzlei.mp4",
			"Babylon Berlin/Staffel 02/01 - Zurück.mp4",
			"Babylon Berlin/Ohne Ordner.mp4",
			"Lose Datei.mp4",
		)
		// Configured deliberately out of alphabetical order: the report is ordered
		// by library name so that two scans of one collection read alike whichever
		// way the request or the configuration listed the roots.
		configured := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		)
		seriesRoot, filmRoot := configured[0], configured[1]

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}

		wantSummaries := []struct {
			name      string
			libraryID string
			kind      library.Type
			seen      int
			added     int
			ambiguous *int
		}{
			{name: "Filme", libraryID: filmRoot.ID, kind: library.TypeMovie, seen: 1, added: 1},
			{name: "Serien", libraryID: seriesRoot.ID, kind: library.TypeSeries,
				seen: 5, added: 5, ambiguous: ptr(1)},
		}
		if len(status.Report.Libraries) != len(wantSummaries) {
			t.Fatalf("the report covers %d roots, want %d ordered by library name",
				len(status.Report.Libraries), len(wantSummaries))
		}
		var summed counts
		for i, want := range wantSummaries {
			got := status.Report.Libraries[i]
			if got.Name != want.name || got.Type != want.kind || got.LibraryID != want.libraryID {
				t.Errorf("the report's root %d is %q of type %q with ID %q, want %q of type %q "+
					"with ID %q — the order is the library name, not the one the roots were "+
					"configured in", i, got.Name, got.Type, got.LibraryID, want.name, want.kind,
					want.libraryID)
			}
			if got.FilesSeen != want.seen || got.FilesAdded != want.added {
				t.Errorf("the report's %q saw %d files and added %d, want %d and %d",
					want.name, got.FilesSeen, got.FilesAdded, want.seen, want.added)
			}
			if !equal(got.AmbiguousSeasons, want.ambiguous) {
				t.Errorf("LibrarySummary{%s}.AmbiguousSeasons = %s, want %s — a non-zero count "+
					"is the household's prompt to set the mode in configuration, and a movie "+
					"root has no seasons to classify at all",
					want.name, show(got.AmbiguousSeasons), show(want.ambiguous))
			}
			summed.seen += got.FilesSeen
			summed.added += got.FilesAdded
			summed.updated += got.FilesUpdated
			summed.removed += got.FilesRemoved
		}
		summed.unmatched = 3
		checkCounts(t, status.Counts, summed)

		// One entry per path, ordered by path, so that two scans of an unchanged
		// library produce the same report — which is the only way a household can
		// tell that nothing changed.
		wantEntries := []struct {
			libraryID string
			path      string
			reason    string
		}{
			{libraryID: filmRoot.ID, path: "Notizen.txt", reason: scanner.ReasonUnplayableExtension},
			{libraryID: seriesRoot.ID, path: "Babylon Berlin/Ohne Ordner.mp4", reason: naming.ReasonNoSeasonFolder},
			{libraryID: seriesRoot.ID, path: "Lose Datei.mp4", reason: naming.ReasonNoSeasonFolder},
		}
		if len(status.Report.Unmatched) != len(wantEntries) {
			t.Fatalf("the report lists %v, want %d entries", status.Report.Unmatched, len(wantEntries))
		}
		// Three entries is the ordinary case, and the ordinary case is not a
		// truncated one: a flag set for a report that holds everything it found
		// would tell the household to distrust a complete list.
		if status.Report.Truncated {
			t.Errorf("Report.Truncated = true for a run that reported all %d of the files it "+
				"could not place, want false", len(wantEntries))
		}
		for i, want := range wantEntries {
			got := status.Report.Unmatched[i]
			if got.Path != want.path {
				t.Errorf("Report.Unmatched[%d].Path = %q, want %q", i, got.Path, want.path)
			}
			if got.Reason != want.reason {
				t.Errorf("Report.Unmatched[%d].Reason = %q, want %q", i, got.Reason, want.reason)
			}
			if got.LibraryID == nil || *got.LibraryID != want.libraryID {
				t.Errorf("Report.Unmatched[%d].LibraryID = %s, want %q — an entry that does not "+
					"say which root it came from cannot be shown beside that root",
					i, show(got.LibraryID), want.libraryID)
			}
			if got.SeenAt.IsZero() {
				t.Errorf("Report.Unmatched[%d] carries no SeenAt", i)
			}
		}

		// An ambiguous season is indexed with its numbers exactly as written:
		// subtracting an anchor that was never established would invent data, and
		// the mode is what discloses that the number may be wrong.
		babylon := seriesNamed(t, db, seriesRoot.ID, "Babylon Berlin")
		seasons := seasonsOf(t, db, babylon.ID)
		if len(seasons) != 2 {
			t.Fatalf("the series holds %d seasons, want 2", len(seasons))
		}
		if seasons[0].NumberingMode != library.NumberingAmbiguous {
			t.Errorf("Season{1}.NumberingMode = %q, want %q", seasons[0].NumberingMode,
				library.NumberingAmbiguous)
		}
		if seasons[1].NumberingMode != library.NumberingSeasonRelative {
			t.Errorf("Season{2}.NumberingMode = %q, want %q", seasons[1].NumberingMode,
				library.NumberingSeasonRelative)
		}
		episodes := episodesOf(t, db, babylon.ID)
		if len(episodes) != 3 {
			t.Fatalf("the series holds %d episodes, want 3", len(episodes))
		}
		if episodes[0].EpisodeNumber != 7 || episodes[1].EpisodeNumber != 8 {
			t.Errorf("the ambiguous season holds episodes %d and %d, want 7 and 8 as written",
				episodes[0].EpisodeNumber, episodes[1].EpisodeNumber)
		}
		if episodes[0].AbsoluteNumber != nil {
			t.Errorf("Episode.AbsoluteNumber = %s for an ambiguous season, want nil — it is "+
				"kept only where the season was resolved as absolute", show(episodes[0].AbsoluteNumber))
		}
	})

	t.Run("a request naming roots scans only those, and an unknown one scans nothing", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		series := writeTree(t, "Dark/Staffel 01/01 - Anfang.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := newScanner(t, db, fake)

		// A scan of one root is what the add-on's per-library button triggers, and
		// it must not walk the other one: the whole point is not to spin up a NAS
		// nobody asked about.
		status := runScan(t, s, scanner.Request{LibraryIDs: []string{roots[0].ID}})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, added: 1})
		if status.Report == nil || len(status.Report.Libraries) != 1 ||
			status.Report.Libraries[0].Name != "Filme" {
			t.Fatalf("the report covers %+v, want only the root that was asked for", status.Report)
		}
		if probed := fake.probedNames(t); len(probed) != 1 || probed[0] != "Casablanca.mp4" {
			t.Errorf("ffprobe was asked about %v, want only the film under the named root", probed)
		}
		untouched, err := db.MediaFiles().ListByLibrary(t.Context(), roots[1].ID)
		if err != nil {
			t.Fatalf("listing the files under the root that was not asked for: %v", err)
		}
		if len(untouched) != 0 {
			t.Errorf("the root nobody asked about holds %v, want nothing indexed", untouched)
		}

		before := s.Status()
		probesBefore := fake.probes(t)

		tests := []struct {
			name        string
			libraryIDs  []string
			description string
		}{
			{
				name:       "an identifier the index does not hold, which is a mistyped request",
				libraryIDs: []string{"lb_does_not_exist"},
			},
			{
				name:       "one root that exists beside one that does not, which is refused whole",
				libraryIDs: []string{roots[0].ID, "lb_does_not_exist"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Start returns ErrNoSuchLibrary, the number
				// of probes since the previous run, and Status.State and
				// Status.StartedAt afterwards.
				//
				// Not parallel: the subtests share one scanner and one fake, and each
				// asserts that the log did not grow.
				if _, err := s.Start(t.Context(), scanner.Request{LibraryIDs: tc.libraryIDs}); !errors.Is(err, scanner.ErrNoSuchLibrary) {
					t.Fatalf("Start() = %v, want ErrNoSuchLibrary — a caller that mistyped one "+
						"identifier asked for something this server cannot do, and reporting a "+
						"partial scan as a success hides that", err)
				}
				if gained := probesAfter(t, fake, probesBefore); len(gained) != 0 {
					t.Errorf("the refused request probed %v, want nothing walked at all", gained)
				}

				after := s.Status()
				if after.State != before.State {
					t.Errorf("Status.State = %q after a refused request, want the previous run's "+
						"%q", after.State, before.State)
				}
				if after.StartedAt == nil || before.StartedAt == nil ||
					!after.StartedAt.Equal(*before.StartedAt) {
					t.Errorf("Status.StartedAt = %v after a refused request, want the previous "+
						"run's %v — a request that was never admitted must not overwrite the "+
						"report the household is reading", after.StartedAt, before.StartedAt)
				}
			})
		}
	})

	t.Run("a root past the report's cap is truncated while the count stays true", func(t *testing.T) {
		// Attributes checked: Status.State, len(Report.Unmatched),
		// Report.Truncated, the Path of the first and last entry kept and the
		// absence of the first one dropped, Counts.Unmatched, the unmatched_file
		// rows under the root, and the same four after a second scan of the
		// tidied-up root.
		t.Parallel()

		// The shape #27 was opened for: an Extras tree full of files this server
		// does not play, producing thousands of entries where an ordinary library
		// produces none — on getScanStatus, which clients are told to poll
		// repeatedly and which copies the whole list on every one. (#50 later
		// closed off the other half of that shape, a macOS client's own dotfiles
		// and resource forks — those are never counted here at all.)
		//
		// The bound is written out as the literal rather than read from the
		// package, because scanner.maxReportUnmatched is unexported and because
		// this is the number the contract declares as ScanReport.unmatched's
		// maxItems. Stating it independently here is what makes the two have to
		// agree: a server that capped at some other number would generate clients
		// whose own validation rejects its responses.
		const reportCap = 500
		// Past the cap by enough that the overshoot cannot be an off-by-one, and
		// small enough to stay a few hundred kilobytes of temporary files.
		const extras = reportCap + 120

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		// Zero-padded and four digits wide, so that the lexicographic order the
		// report is built in is also the numeric one — which is what lets the
		// scenario below name the last entry kept and the first one dropped.
		for i := range extras {
			writeUnder(t, films, fmt.Sprintf("Extras/%04d.txt", i), []byte("nichts zu sehen\n"))
		}
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — files that cannot be classified are "+
				"counted and listed, never a reason for the run to fail", status.State,
				status.Error, scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}

		if got := len(status.Report.Unmatched); got != reportCap {
			t.Fatalf("Report.Unmatched holds %d entries, want %d — the contract declares "+
				"maxItems 500 on this list, but nothing generated enforces it, so a scanner "+
				"bug here would silently send a longer response than the contract promises",
				got, reportCap)
		}
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false for a run that could not list everything it " +
				"found, want true — without the flag a household reads a capped list as the " +
				"whole of what the scan could not place")
		}

		// The entries kept are the first five hundred by path, which is the order
		// the report is built in. Naming the boundary explicitly is what separates
		// a cap from a scan that stopped classifying files partway through.
		if got, want := status.Report.Unmatched[0].Path, "Extras/0000.txt"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q", got, want)
		}
		if got, want := status.Report.Unmatched[reportCap-1].Path,
			fmt.Sprintf("Extras/%04d.txt", reportCap-1); got != want {
			t.Errorf("Report.Unmatched[%d].Path = %q, want %q", reportCap-1, got, want)
		}
		dropped := fmt.Sprintf("Extras/%04d.txt", reportCap)
		for _, entry := range status.Report.Unmatched {
			if entry.Path == dropped {
				t.Errorf("the report carries %q, which is past the cap", dropped)
			}
		}

		// The claim the whole change rests on: the list is bounded and the count is
		// not. A client reading unmatchedCount is told how many files the scan
		// really could not place, however few of them the report can carry.
		checkCounts(t, status.Counts, counts{seen: 1, added: 1, unmatched: extras})
		if status.Counts.Unmatched == len(status.Report.Unmatched) {
			t.Errorf("Counts.Unmatched = %d, the same as the capped list — the count is the "+
				"figure a household is told to trust, and a count that stopped where the list "+
				"did would understate a pathological root by %d files",
				status.Counts.Unmatched, extras-reportCap)
		}

		// The cap bounds one response, not the index. Everything the scan could not
		// place is still recorded, so an operator who wants the whole list has
		// somewhere to get it and the next scan reconciles against all of it.
		if stored := unmatchedFor(t, db, roots[0].ID); len(stored) != extras {
			t.Errorf("the index holds %d unmatched rows, want all %d — the cap is what one "+
				"poll carries, not what the scan recorded", len(stored), extras)
		}

		// Tidied up and scanned again. The flag lives on the report a run builds
		// from scratch, so a second run over a root with nothing left to report has
		// to come back clean: a Truncated that survived into the next scan would
		// have the household chasing a list that is already complete.
		if err := os.RemoveAll(filepath.Join(films, "Extras")); err != nil {
			t.Fatalf("removing the extras: %v", err)
		}

		tidied := runScan(t, s, scanner.Request{})
		if tidied.State != scanner.StateCompleted {
			t.Fatalf("the second run ended %q (%s), want %q", tidied.State, tidied.Error,
				scanner.StateCompleted)
		}
		if tidied.Report == nil {
			t.Fatal("Status.Report = nil after the second scan")
		}
		if tidied.Report.Truncated {
			t.Error("Report.Truncated = true for a run that found nothing it could not place, " +
				"want false — the flag describes this run's report, not the previous one's")
		}
		if got := len(tidied.Report.Unmatched); got != 0 {
			t.Errorf("Report.Unmatched holds %v after the extras were removed, want none",
				tidied.Report.Unmatched)
		}
		checkCounts(t, tidied.Counts, counts{seen: 1})
		if stored := unmatchedFor(t, db, roots[0].ID); len(stored) != 0 {
			t.Errorf("the index still holds %d unmatched rows, want none", len(stored))
		}
	})

	t.Run("what a macOS client leaves on the share is skipped rather than reported", func(t *testing.T) {
		t.Parallel()

		t.Run("the artefacts beside and around a real film are neither walked nor reported", func(t *testing.T) {
			// Attributes checked: Counts.FilesSeen, FilesAdded and Unmatched;
			// LibrarySummary.FilesSeen and FilesAdded; Report.Unmatched and
			// Report.Truncated; the unmatched_file rows under the root; ErrNotFound
			// from MediaFiles().GetByLocation for each of the three artefacts; the
			// base names ffprobe was asked about; and the Movie rows the root holds.
			t.Parallel()

			// The three shapes a macOS client writing to an SMB share leaves behind,
			// staged beside the two ordinary files they have to be told apart from.
			//
			// "._Casablanca.mp4" is the one that decides the order of the walk's
			// checks rather than merely its output: it is a well-formed MP4 by the
			// same construction its real sibling is, and it carries the same
			// extension, so a walk that consulted s.indexes first would probe it,
			// index it, and hand the household the same film twice. "Best.of" is the
			// other side of the same rule — the test is on the leading dot, not on a
			// dot anywhere in the name, and a folder somebody called that is an
			// ordinary folder.
			db := openIndex(t)
			fake := newFFprobe(t)
			films := writeTree(t, "Casablanca.mp4", "Best.of/Metropolis.mp4")
			writeUnder(t, films, ".DS_Store", []byte("Bud1\x00\x00\x00\x00"))
			writeMedia(t, films, "._Casablanca.mp4", defaultFiller)
			writeMedia(t, films, ".Trashes/Ghost.mp4", defaultFiller)
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

			status := runScan(t, newScanner(t, db, fake), scanner.Request{})
			if status.State != scanner.StateCompleted {
				t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
					scanner.StateCompleted)
			}
			if status.Report == nil {
				t.Fatal("Status.Report = nil after a completed scan")
			}

			// Skipped means skipped: not counted as seen, and not counted as
			// unmatched either. A share whose every real file is shadowed by a fork
			// would otherwise report twice the library as files it could not place,
			// which is the flood #50 exists to stop.
			checkCounts(t, status.Counts, counts{seen: 2, added: 2})
			if len(status.Report.Libraries) != 1 {
				t.Fatalf("the report covers %+v, want the one root", status.Report.Libraries)
			}
			if got := status.Report.Libraries[0]; got.FilesSeen != 2 || got.FilesAdded != 2 {
				t.Errorf("the report's %q saw %d files and added %d, want 2 and 2 — the two real "+
					"films and nothing else", got.Name, got.FilesSeen, got.FilesAdded)
			}
			if len(status.Report.Unmatched) != 0 {
				t.Errorf("Report.Unmatched = %v, want none — a dotfile is an artefact of the "+
					"client that wrote it, not something the household can act on, so it earns "+
					"no entry and no reason of its own", status.Report.Unmatched)
			}
			if status.Report.Truncated {
				t.Error("Report.Truncated = true for a run with nothing to report, want false")
			}
			if stored := unmatchedFor(t, db, roots[0].ID); len(stored) != 0 {
				t.Errorf("the index holds %v, want no unmatched rows — the report is empty "+
					"because nothing was recorded, not because a cap hid it", stored)
			}

			// Nothing indexed under any of the three paths. The fork is the one that
			// matters: a row here is a second "Casablanca" on the household's shelf,
			// pointing at a few hundred bytes of metadata that will not play.
			for _, relPath := range []string{".DS_Store", "._Casablanca.mp4", ".Trashes/Ghost.mp4"} {
				if _, err := db.MediaFiles().GetByLocation(t.Context(), roots[0].ID, relPath); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("MediaFiles().GetByLocation(%q) = %v, want ErrNotFound", relPath, err)
				}
			}

			// The fake's log is what separates "skipped before the extension check"
			// from "indexed and then discarded somewhere downstream": ffprobe is
			// forked once per file the walk kept, so a name absent from this list was
			// never treated as media at all. ".Trashes/Ghost.mp4" is absent for the
			// stronger reason that its directory was never descended into.
			probed := fake.probedNames(t)
			if len(probed) != 2 || probed[0] != "Casablanca.mp4" || probed[1] != "Metropolis.mp4" {
				t.Errorf("ffprobe was asked about %v, want only [Casablanca.mp4 Metropolis.mp4] — "+
					"a fork carries its sibling's extension, so one probed here is one that "+
					"passed for real media", probed)
			}

			// Ordered by title, so the second entry is also the claim that a folder
			// with a dot in the middle of its name was descended into rather than
			// pruned.
			gotFilms := moviesUnder(t, db, roots[0].ID)
			if len(gotFilms) != 2 {
				t.Fatalf("the root holds %v, want the two real films", gotFilms)
			}
			if gotFilms[0].Title != "Casablanca" {
				t.Errorf("Movie[0].Title = %q, want %q", gotFilms[0].Title, "Casablanca")
			}
			if gotFilms[1].Title != "Metropolis" {
				t.Errorf("Movie[1].Title = %q, want %q — the film lives under \"Best.of\", and "+
					"the rule is a leading dot rather than a dot anywhere in the name",
					gotFilms[1].Title, "Metropolis")
			}
		})

		t.Run("a library root whose own name begins with a dot is walked all the same", func(t *testing.T) {
			// Attributes checked: Status.State, Counts.FilesSeen, FilesAdded and
			// Unmatched, and Movie.Title.
			t.Parallel()

			// The exemption at the top of the walk, which only became load-bearing
			// once isHidden started saying yes to anything. A household that mounted
			// its share somewhere hidden configured that path deliberately, and a
			// scan that pruned the root it was handed would report a complete run
			// over an empty library — the one failure mode indistinguishable from a
			// NAS that came back blank.
			db := openIndex(t)
			fake := newFFprobe(t)
			// Staged by hand rather than with writeTree, which names its own root:
			// the name under test here is the root's, not one of the files' below it.
			hidden := filepath.Join(t.TempDir(), ".Medien")
			if err := os.MkdirAll(hidden, 0o755); err != nil {
				t.Fatalf("staging a hidden library root: %v", err)
			}
			writeMedia(t, hidden, "Metropolis.mp4", defaultFiller)
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: hidden})

			status := runScan(t, newScanner(t, db, fake), scanner.Request{})
			if status.State != scanner.StateCompleted {
				t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
					scanner.StateCompleted)
			}
			checkCounts(t, status.Counts, counts{seen: 1, added: 1})

			gotFilms := moviesUnder(t, db, roots[0].ID)
			if len(gotFilms) != 1 || gotFilms[0].Title != "Metropolis" {
				t.Errorf("the hidden root holds %v, want the one film under it — whatever the "+
					"mount point is called, it is the path the household configured",
					gotFilms)
			}
		})

		t.Run("a row an earlier build wrote for a resource fork is removed on the next scan", func(t *testing.T) {
			// Attributes checked: Status.State; Counts.FilesSeen, FilesAdded,
			// FilesRemoved and Unmatched; LibrarySummary.FilesRemoved; ErrNotFound
			// from MediaFiles().Get, MediaFiles().GetByLocation and Movies().Get for
			// the fork's row and the tile it carried; Report.Unmatched and the
			// unmatched_file rows; the base names ffprobe was asked about; and the
			// surviving film's Movie.ID, Movie.Title and MediaFile.ID.
			t.Parallel()

			// The upgrade path, which the sibling scenarios above do not reach: they
			// prove a fork is never indexed, and this one proves a household that
			// already has one indexed gets it taken away again.
			//
			// A build that consulted the extension before the name probed
			// "._Ghost.mp4" — a fork carries its real sibling's extension — and put a
			// second Ghost on the shelf, playing from a few hundred bytes of
			// metadata. The fix removes that row without a rule of its own: a skipped
			// name reaches neither walkResult.files nor walkResult.retained, so it is
			// absent from the present set and the ordinary removal pass deletes it,
			// cascading to the tile.
			//
			// The row is written straight into the index rather than produced by a
			// first scan, because no scanner in this tree indexes a fork any more —
			// which is precisely the state being upgraded from. The fork is on disk
			// too, so the walk really does meet it and really does skip it: a scan of
			// a root the file had been deleted from would prove only that a deleted
			// file is removed.
			db := openIndex(t)
			fake := newFFprobe(t)
			films := writeTree(t, "Ghost.mp4")
			writeMedia(t, films, "._Ghost.mp4", defaultFiller)
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

			probedAt := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
			stale, err := db.MediaFiles().Upsert(t.Context(), library.MediaFile{
				LibraryID:       roots[0].ID,
				RelativePath:    "._Ghost.mp4",
				SizeBytes:       int64(len(minimalMP4(defaultFiller))),
				ModTime:         probedAt,
				Container:       ptr("mp4"),
				VideoCodec:      ptr("h264"),
				AudioCodec:      ptr("aac"),
				DurationSeconds: ptr(defaultDuration),
				Playable:        true,
				ProbedAt:        &probedAt,
			})
			if err != nil {
				t.Fatalf("seeding the row an earlier build wrote for the fork: %v", err)
			}
			// The title that row carried, which is what the household actually saw:
			// the parser made of "._Ghost.mp4" what it could.
			ghost, err := db.Movies().Upsert(t.Context(), library.Movie{
				LibraryID:   roots[0].ID,
				MediaFileID: stale.ID,
				Title:       "_Ghost",
			})
			if err != nil {
				t.Fatalf("seeding the tile the fork's row carried: %v", err)
			}

			status := runScan(t, newScanner(t, db, fake), scanner.Request{})
			if status.State != scanner.StateCompleted {
				t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
					scanner.StateCompleted)
			}
			if status.Report == nil {
				t.Fatal("Status.Report = nil after a completed scan")
			}

			// One real film seen and added, one stale row removed. The fork is not
			// counted among the files seen — it was skipped, not looked at — so a
			// removal counted here with no matching sighting is exactly the shape of
			// an upgrade tidying up after an older build.
			checkCounts(t, status.Counts, counts{seen: 1, added: 1, removed: 1})
			if len(status.Report.Libraries) != 1 {
				t.Fatalf("the report covers %+v, want the one root", status.Report.Libraries)
			}
			if got := status.Report.Libraries[0].FilesRemoved; got != 1 {
				t.Errorf("the report's %q removed %d files, want 1 — the per-root figure is what "+
					"tells a household which mount the upgrade tidied up",
					status.Report.Libraries[0].Name, got)
			}

			if _, err := db.MediaFiles().Get(t.Context(), stale.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("MediaFiles().Get() for the fork's row = %v, want ErrNotFound — skipping "+
					"a name the walk used to index is only half the fix; the row that build "+
					"already wrote has to go too", err)
			}
			if _, err := db.MediaFiles().GetByLocation(t.Context(), roots[0].ID, "._Ghost.mp4"); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("MediaFiles().GetByLocation(\"._Ghost.mp4\") = %v, want ErrNotFound", err)
			}
			if _, err := db.Movies().Get(t.Context(), ghost.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Movies().Get() for the tile the fork carried = %v, want ErrNotFound — "+
					"that tile is the second Ghost on the household's shelf, and it plays a few "+
					"hundred bytes of metadata", err)
			}

			// Removed silently, like everything else about a dotfile: an entry
			// telling the household about a file it never put there and cannot see is
			// the flood #50 exists to stop.
			if len(status.Report.Unmatched) != 0 {
				t.Errorf("Report.Unmatched = %v, want none — the fork's row went away without a "+
					"reason of its own", status.Report.Unmatched)
			}
			if stored := unmatchedFor(t, db, roots[0].ID); len(stored) != 0 {
				t.Errorf("the index holds %v, want no unmatched rows", stored)
			}
			if probed := fake.probedNames(t); len(probed) != 1 || probed[0] != "Ghost.mp4" {
				t.Errorf("ffprobe was asked about %v, want only [Ghost.mp4] — the fork is skipped "+
					"on this run as well as removed", probed)
			}

			// The removal is exactly as wide as it should be: the real film beside
			// the fork keeps the row it was indexed with this run and the tile built
			// from it.
			realFile := mediaFileAt(t, db, roots[0].ID, "Ghost.mp4")
			gotFilms := moviesUnder(t, db, roots[0].ID)
			if len(gotFilms) != 1 {
				t.Fatalf("the root holds %v, want the one real film", gotFilms)
			}
			if gotFilms[0].Title != "Ghost" {
				t.Errorf("Movie.Title = %q, want %q", gotFilms[0].Title, "Ghost")
			}
			if gotFilms[0].ID == ghost.ID {
				t.Errorf("the surviving film is %q, the identifier the fork's tile had — the "+
					"cascade took the wrong row", gotFilms[0].ID)
			}
			if gotFilms[0].MediaFileID != realFile.ID {
				t.Errorf("the surviving film plays from %q, want the real file %q",
					gotFilms[0].MediaFileID, realFile.ID)
			}
		})
	})
}
