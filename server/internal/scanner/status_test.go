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
//
// Out of scope:
//   - The HTTP layer that will map these onto 202, 409 and 404. The operations
//     still answer 501; issue #9 is where they stop.
//   - A root that becomes unreadable partway through a walk. Reproducing it
//     needs the mount to go away mid-scan, which is an integration harness
//     rather than a scenario; what is covered here is the whole-root case,
//     which takes the same path.
package scanner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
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

		// The shape #27 was opened for: an Extras tree, or a pile of .AppleDouble
		// resource forks, producing thousands of entries where an ordinary library
		// produces none — on getScanStatus, which clients are told to poll
		// repeatedly and which copies the whole list on every one.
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
}
