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
//  7. a series folder past the numbering cap completes and commits its capped
//     rows — checks: Status.State and Status.Error, Counts.FilesSeen, FilesAdded,
//     FilesUpdated and Unmatched, Report.Truncated and len(Report.Unmatched), the
//     Path and Reason of the report's first entry, the unmatched_file rows under
//     the root — their number, the Path and Reason of the first and last file
//     kept, and the absence of the first one dropped — the media_file row of a
//     file past the cap, the Season and Episode rows of the neighbouring series
//     folder, and all of it again after a rescan that changed nothing, compared
//     as whole sets rather than as counts
//  8. what a macOS client leaves on the share is skipped rather than reported —
//     three sub-tests. The first checks, for a ".DS_Store", for a "._" resource
//     fork carrying its real sibling's extension and for media inside a
//     ".Trashes" directory: Status.State, Report.Unmatched, Report.Truncated,
//     the unmatched_file rows, ErrNotFound from storagetest.MediaFileByLocation for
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
//     ErrNotFound from MediaFiles().Get, storagetest.MediaFileByLocation and
//     Movies().Get for the row and the tile it carried, that the removal earns
//     neither a report entry nor an unmatched_file row, that ffprobe was asked
//     about the surviving film alone, and that film's Movie.ID, Movie.Title and
//     MediaFile.ID
//  9. a root past the walk's own bound stops rather than growing without limit
//     — checks: Status.State and Status.Error, Counts.FilesSeen, FilesAdded,
//     FilesRemoved and Unmatched, Report.Truncated and len(Report.Unmatched),
//     the unmatched_file row count, that one of those rows carries
//     ReasonWalkTruncated and that its Path is empty, that a media_file row
//     seeded at a path the walk never visits on disk survives the run rather
//     than being read as vanished from the mount, and that ffprobe was never
//     invoked at all. The fixture holds no file with an indexed extension at
//     all, deliberately: walkRoot no longer promises a fixed visiting order
//     (see its own doc comment for why), so a scenario that needs one specific
//     file to land on one specific side of the cut can no longer arrange that
//     by naming it — the filesystem decides the order, not this file. Holding
//     out every indexed extension sidesteps that: FilesSeen stays 0 whichever
//     order the walk visits the junk in. That also makes this the one scenario
//     in which a truncated root walks to FilesSeen == 0 with rows already under
//     it, which is what puts the empty-root guard's own !truncated term under
//     test: a root whose entire budget went to findings is not a library
//     somebody emptied, and reading it as one would fail the run and take the
//     whole scan's thumbnail sweep down with it. The junk extension is
//     deliberately not one this server indexes, so the scenario proves the
//     truncating branch itself (scanner.maxWalkedFiles and scanner.maxWalkedBytes,
//     and scanRoot skipping removeVanished for a truncated root) without
//     paying for two hundred thousand probes.
//  10. an unreadable subdirectory is skipped while the rest of the root
//     reconciles — checks: Status.State and Status.Error, Report.Truncated
//     (false — this is not a whole-root truncation), Counts.FilesSeen,
//     FilesAdded and FilesRemoved, the one unmatched row carrying
//     ReasonSubtreeUnreadable and the subdirectory's own relative path, that a
//     media_file row under the skipped subdirectory survives the run
//     untouched, that a media_file row for a film genuinely removed elsewhere
//     in the same root is deleted in the same scan, and that ffprobe was
//     asked about only the films the walk could still see. #57 and #235 share
//     this proof: an unreadable interior directory here, an over-deep one for
//     #235, both scope to the one subtree rather than the whole root.
//  11. an over-deep subdirectory is skipped while the rest of the root
//     reconciles — the same claim as scenario 10 for the other cause, and the
//     one #235 exists for. Checks: Status.State and Status.Error,
//     Report.Truncated, Counts.FilesSeen, FilesAdded and FilesRemoved, the one
//     unmatched row carrying ReasonSubtreeTooDeep and the whole relative path
//     of the over-deep directory, that a media_file row under that directory
//     survives the run untouched, that a row for a film genuinely removed
//     elsewhere in the same root is deleted in the same scan, and the base
//     names ffprobe was asked about
//  12. one scan skipping subtrees for both causes reports both — checks:
//     Status.State, Report.Truncated, Counts.FilesSeen, FilesAdded, FilesRemoved
//     and Unmatched, both unmatched rows as path-and-reason pairs, that the
//     media_file row under each skipped subtree survives, that the genuinely
//     vanished row elsewhere is still deleted, and the base names ffprobe was
//     asked about
//  13. the rows a skip protected are reconciled again once the subtree can be
//     read — checks, across three scans: Status.State of each, Counts.FilesSeen,
//     FilesAdded, FilesUpdated, FilesRemoved and Unmatched of each, the
//     unmatched rows after the skipping scan and after the recovering one,
//     ErrNotFound for the row of a file deleted while its directory was
//     unreadable, the surviving row's ID and RelativePath, and the paths
//     ffprobe was asked about on the recovering scan
//  14. a root whose only content sits behind a skipped subtree completes rather
//     than being refused as emptied — checks: Status.State, Status.Error and
//     that it names neither the library nor allowEmptyRoot, Counts.FilesSeen,
//     FilesAdded, FilesRemoved and Unmatched, the one unmatched row's Path and
//     Reason, and the ID and RelativePath of the row under the skipped subtree
//  15. a series root keeps its series, seasons and episodes across a skipped
//     season folder — checks: Status.State, Report.Truncated, Counts.FilesSeen,
//     FilesUpdated and FilesRemoved, the one unmatched row's Path and Reason,
//     the number of Series rows and the ID of the one of them, the Number and
//     NumberingMode of both Season rows, and the ID, SeasonNumber and
//     EpisodeNumber of all three Episode rows against what the first scan wrote
//  16. one unrelated skipped subtree does not excuse a root that lost its
//     content some other way — scenario 14's counterpart, and the mass-deletion
//     path a guard suppressed by the mere existence of a skip would open.
//     Checks: Status.State, Status.Error and that it names the library and
//     allowEmptyRoot while carrying no mount point, Counts.FilesRemoved, the ID
//     and RelativePath of both media_file rows the run must not have deleted,
//     the number of Movie rows under the root, and the unmatched rows the
//     refused run left behind
//  17. a top-level directory renamed to a dot-prefix keeps its rows while
//     everything else reconciles — #238's own positive case, and scenario 16's
//     counterpart: the identical walk shape, but with the one piece of
//     evidence (a dot-prefixed sibling with the missing name) that turns a
//     refusal into a completed scan. Checks: Status.State and Status.Error,
//     Counts.FilesSeen, FilesAdded, FilesRemoved and Unmatched, the ID and
//     RelativePath of the renamed folder's surviving row, the one unmatched
//     row's Path and Reason, and the number of Movie rows left — proving a
//     folder genuinely deleted in the very same scan is still reaped
//  18. a series root's whole series folder keeps its seasons and episodes
//     across a dot-rename — the series-root variant of scenario 17. Checks:
//     Status.State, Counts.FilesSeen, FilesRemoved and Unmatched, the one
//     unmatched row's Path and Reason, the number of Series rows and the ID
//     of the surviving one, and the Number of both surviving Season rows
//  19. a season folder renamed to a dot-prefix keeps its rows while the rest
//     of its series reconciles — the nested case scenarios 17 and 18 do not
//     reach, one level below a library root's own direct children, with a
//     genuinely deleted season in the same series still reaped in the same
//     scan. Checks: Status.State, Counts.FilesSeen, FilesRemoved and
//     Unmatched, the one unmatched row's Path and Reason, the ID and
//     RelativePath of the renamed season's surviving row, and the number
//     of Season rows left
//  20. a rename to an unrelated dot-name is not protected — the accepted-gap
//     counterpart to scenario 17: an exact name match is what the evidence
//     is, not any dot-prefixed sibling appearing nearby. Checks: Status.State,
//     Counts.FilesRemoved, and the number of Movie rows left
//  21. a stray dot-sibling does not protect a file deleted from a folder
//     that still has content — falsifies a build with scanRoot's activeDirs
//     removed entirely, which scenarios 17 through 20 all pass unchanged
//     against, since every one of them makes its target directory produce
//     no live path at all. Checks: Status.State, Counts.FilesSeen,
//     FilesRemoved and Unmatched, that the deleted episode's row is gone,
//     the ID of the surviving episode's row, and the Number of the one
//     surviving Season
//  22. two directories renamed in one scan are each reported once, in path
//     order — falsifies a report that collapses several rename findings
//     into one, drops all but the first, or writes them in whatever order
//     renamedDirs' map iteration happened to produce. Checks: Status.State,
//     Counts.FilesSeen, FilesRemoved and Unmatched, both unmatched rows'
//     Path and Reason in report order, that both protected rows survive,
//     and the number of Movie rows left
//  23. a subtree already skipped as unreadable is not also reported as
//     renamed — a coincidental dot-sibling beside an unreadable directory
//     must not be misattributed to the rename mechanism's own aggregate
//     WARN. Checks: Status.State, Counts.Unmatched, the one unmatched
//     row's Path and Reason, that the skip WARN was logged and the rename
//     WARN was not, and Counts.FilesRemoved
//  24. a flood of skipped subtrees that spends the walk's separate pruned-byte
//     sub-budget skips removal for the rest of the root too, and says so —
//     #283's own end-to-end claim, and the correction of what this scenario
//     asserted for #239. Once that budget has run out, the subtrees pruned
//     past it are missing from walkResult.skipped, so a row still sitting
//     under one of them is indistinguishable from a row whose file left the
//     mount — and reconciling anyway deletes the first kind. The scan now
//     skips removeVanished for the whole root, the same coarse response a
//     truncated walk gets, and records one pathless
//     ReasonPruneBudgetExhausted entry saying why. What #239 still owns here
//     is everything either side of that: the run completes rather than
//     failing, and the films actually on disk are indexed normally. Checks:
//     Status.State and Status.Error, Counts.FilesSeen, FilesAdded,
//     FilesUpdated, FilesRemoved (0) and Unmatched, the RelativePath of three
//     rows the run must leave standing — a film genuinely deleted at the top
//     level, one under a flood child the budget never protected, and one
//     still on disk — the number of unmatched rows reading
//     ReasonPruneBudgetExhausted and the Path the one of them carries, and
//     that the pruned-budget WARN was logged
//  25. a dot-rename and a genuine deletion both survive a spent pruned-byte
//     budget without either being misattributed by the other's evidence —
//     #284(a) and (b), and what scenario 24 does not itself say: it proves
//     the removal pass does not run, not that the dot-rename pass — the other
//     thing walkResult.prunedIncomplete gates — stays correctly silent too.
//     One directory here really was renamed to its own dot-prefix, evidence
//     the walk saw and then lost to the same budget scenario 24's flood
//     spends; another really was deleted, with an unrelated dot-prefixed
//     directory sitting elsewhere in the same root, naming neither of them,
//     for the coincidence #284(b) is about. Checks: Status.State and
//     Status.Error, Counts.FilesSeen and Unmatched, that both rows survive
//     untouched, that neither of them nor anything else earns a
//     ReasonDirectoryRenamed entry, the number of unmatched rows reading
//     ReasonPruneBudgetExhausted, and that the pruned-budget WARN fired while
//     the dot-rename WARN did not
//  26. a skip-flood that only spends the pruned-byte sub-budget still reaches
//     errRootEmptied — #284(c). Before #239 split the walk's one budget in
//     two, a flood large enough to spend it always set walkResult.truncated,
//     and this guard's own !walked.truncated term kept it from ever reaching
//     the emptyRootRisk check below it. A flood that spends only the new
//     sub-budget does not set walked.truncated, so this same guard is
//     reachable through it for the first time — an undocumented
//     StateCompleted -> StateFailed change scenario 14 and scenario 16 do not
//     themselves cover, since neither one's fixture ever spends this
//     sub-budget. Checks: Status.State and Status.Error, that it names the
//     library and allowEmptyRoot while carrying no mount point, Counts (all
//     zero), the ID and RelativePath of the one row the refused run must not
//     have touched, and that the pruned-budget WARN was logged
//  27. a lookalike pair survives a report full of junk — #425 end to end: a
//     rescan adds a twin that draws like an indexed episode beside an Extras
//     tree larger than the report's cap, whose paths sort ahead of the pair's.
//     Checks: Status.State and Status.Error, Counts.FilesSeen, FilesAdded and
//     Unmatched, len(Report.Unmatched), Report.Truncated, the Path and Reason
//     of the two leading entries and of the first junk entry after them, and
//     the truncation WARN log's per-tier keys — every one present — and counts
//  28. a lookalike series folder past the numbering cap keeps a truncation row
//     that reads apart from its twin's name — #444 end to end: "Dark" plus a
//     combining grapheme joiner, with one file past the cap, beside a plain
//     "Dark". Checks: Status.State, the Reason of the unmatched_file row at the
//     escaped twin name (ReasonSeriesFolderTruncated), that no unmatched_file
//     row and no Report.Unmatched entry carries the raw twin name, and the
//     Reason of the rows of the first file below the twin and of the plain
//     folder's file (naming.ReasonConfusableSeriesFolder)
//  29. a lookalike series folder's flood keeps its twin's one row in the
//     report — #458 end to end: "Dark" with a combining grapheme joiner
//     inside it, holding six hundred files whose escaped rows sort first,
//     beside a plain "Dark" holding one. Checks: Status.State and
//     Status.Error, Counts.Unmatched, len(Report.Unmatched),
//     Report.Truncated, and that the plain folder's file is in the report
//     under naming.ReasonConfusableSeriesFolder
//  30. a library no longer configured is neither walked nor allowed to hold
//     back the sweep — #349's own reproduction: a root synced on an earlier
//     boot keeps its row, because LibraryRepo.Sync never deletes one, and an
//     unscoped scan by a Scanner configured without it must leave it alone
//     while still counting as a scan of every root. Checks: Status.State and
//     Status.Error, Report.Libraries' one LibraryID, that no Report.Unmatched
//     entry names the dropped root, Counts, the names ffprobe and ffmpeg were
//     asked about, ErrNotFound from storagetest.MediaFileByLocation for a file
//     added under the dropped root, the ID, UpdatedAt and DeletedAt of the
//     dropped root's media_file rows and the ID of its Movie row, that its
//     cached frame survived, that the superseded frame of the configured root
//     was swept, and the one log record naming the dropped root — its level,
//     and that neither it nor any other record carries the root's path
//  31. a request naming a library no longer configured is refused whole —
//     checks, for the dropped root alone and beside a configured one: that
//     Start returns ErrNoSuchLibrary, that ffprobe ran no more, and
//     Status.State and Status.StartedAt against the previous run's
//  32. a Roots entry is matched by its cleaned spelling and by nothing looser —
//     a table over a trailing separator, a redundant "." segment, the empty
//     string alone and beside the root, the root's parent and a symbolic link
//     to the root. Checks: Status.State, the names ffprobe was asked about,
//     Report.Libraries, and the media_file rows under the root
//
// Out of scope:
//   - A library row whose own path cleans to ".", against a Roots entry of "".
//     The two would compare equal if the empty string were cleaned rather than
//     ignored, but a row like that would make the scan walk the test's working
//     directory, so scenario 32 states the empty string's half alone: on its
//     own, and beside a real root, it trusts nothing.
//   - The HTTP layer that maps these onto 202, 409 and 404. That mapping ships
//     (#9) and is internal/api's subject; what is pinned here is the state and
//     error a run produces, which the handlers only translate.
//   - A root that becomes unreadable partway through a walk. Reproducing it
//     needs the mount to go away mid-scan, which is an integration harness
//     rather than a scenario; what is covered here is the whole-root case,
//     which takes the same path.
//   - A whole-library scan asserting that the ordinary fixtures gained nothing
//     from #50. Every tree this package writes is dotfile-free already, so the
//     rest of the suite passing unchanged is that regression check, and a
//     seventh copy of a full scan would only restate it.
//   - The shape of the prefix match a skipped subtree's rows are protected by:
//     which paths count as below one and which merely start with the same
//     bytes. Every scenario here holds one skipped subtree and rows plainly
//     inside or plainly outside it, so all of them would pass against a bare
//     strings.HasPrefix. reconcile_internal_test.go's table is where that is
//     stated, against underSkippedSubtree directly — including scanRoot's own
//     rename loop, which consults the same function rather than a bare
//     skippedSet[path] lookup. The one shape where the two would diverge —
//     a hiddenDirs entry left below a skipped prefix by walkResult.skipped's
//     partial-batch case — needs a mount that fails mid-read to reproduce,
//     which is the same integration-harness territory the second bullet
//     above already puts out of scope.
//   - A file that keeps an episode slot another file's new number wants
//     because the skip kept it out of the write queue was the same kind of
//     gap (#268); that one is fixed too — writeEpisodes reports
//     ReasonEpisodeSlotHeld rather than naming.ReasonDuplicateEpisode for the
//     file it blocks — and the case that proves it lives in
//     series_internal_test.go's TestWriteEpisodesReportsExcludedFileNotDuplicate,
//     not here, since the fixtures in this file hold no season whose
//     numbering depends on a neighbour. A season whose numbering mode is
//     recomputed without the neighbouring season a skip hid from ParseSeries
//     was the same kind of gap too (#267); that one is fixed — reconcileSeries
//     is handed scanRoot's skippedSet and treats a folder with a skip under it
//     as truncated — and the case that proves it lives in
//     series_internal_test.go's TestReconcileSeriesTruncatedAnchor rather
//     than here, for the same reason.
package scanner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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
		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[1].ID,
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

		ctx, cancel := context.WithTimeout(t.Context(), scanDeadline)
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

	t.Run("a library no longer configured is neither walked nor allowed to hold back the sweep", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Report.Libraries'
		// LibraryID, the LibraryID of every Report.Unmatched entry, Counts, the
		// names ffprobe and ffmpeg were asked about, ErrNotFound for the file
		// added under the dropped root, the ID, UpdatedAt and DeletedAt of its
		// media_file rows and the ID of its Movie row, its cached frame, the
		// superseded frame, and the log records naming it.
		t.Parallel()

		// #349. Removing a library from the configuration does not remove its
		// row — LibraryRepo.Sync never deletes one — so the index goes on listing
		// a root the operator has taken away. The first scan below runs while
		// both are configured; the second is the next boot, configured with the
		// films alone. Both roots then change, so that a walk of the dropped one
		// would be visible in the probe log and in a new row, and the configured
		// root's one film is re-encoded at a new size, stranding the frame it
		// used to have: a sweep that ran takes it, one held back by a root it
		// mistook for unscanned leaves it.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, "Casablanca.mp4")
		archive := writeTree(t, "Nosferatu.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Archiv", Type: library.TypeMovie, Path: archive},
		)
		filmRoot, archiveRoot := roots[0], roots[1]

		first := runScan(t, scannerFrom(t, scanner.Options{
			DB: db, Prober: probe.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(), Thumbnailer: ffmpeg.thumbnailer(t),
			ThumbnailDir: cacheDir, Roots: []string{films, archive},
		}), scanner.Request{})
		if first.State != scanner.StateCompleted {
			t.Fatalf("the first scan ended %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		archiveFrame := derivedImageID(t, db, archiveRoot.ID, "Nosferatu.mp4")
		superseded := derivedImageID(t, db, filmRoot.ID, "Casablanca.mp4")
		for _, id := range []string{archiveFrame, superseded} {
			if !cachedFrameExists(t, cacheDir, id) {
				t.Fatalf("the first scan cached no frame at %q; there is nothing for the second "+
					"one to keep or to sweep", id)
			}
		}
		archiveFiles, err := db.MediaFiles().ListByLibrary(t.Context(), archiveRoot.ID)
		if err != nil {
			t.Fatalf("listing the files under the archive: %v", err)
		}
		archiveMovies := moviesUnder(t, db, archiveRoot.ID)
		if len(archiveFiles) != 1 || len(archiveMovies) != 1 {
			t.Fatalf("the first scan left %d files and %d films under the archive, want 1 and 1",
				len(archiveFiles), len(archiveMovies))
		}

		writeMedia(t, archive, "Metropolis.mp4", defaultFiller)
		writeFile(t, filepath.Join(films, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))
		probesBefore := probe.probes(t)
		extractionsBefore := ffmpeg.extractions(t)

		s, recorder := recordingScannerFrom(t, scanner.Options{
			DB: db, Prober: probe.prober(t), Extensions: indexedExtensions,
			Thumbnailer: ffmpeg.thumbnailer(t), ThumbnailDir: cacheDir,
			Roots: []string{films},
		})
		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted || status.Error != "" {
			t.Fatalf("Status.State = %q (%q), want %q with no error — a root nobody configured "+
				"is not one the scan failed to reach", status.State, status.Error,
				scanner.StateCompleted)
		}
		if status.Report == nil || len(status.Report.Libraries) != 1 ||
			status.Report.Libraries[0].LibraryID != filmRoot.ID {
			t.Fatalf("the report covers %+v, want the configured root %q alone", status.Report, filmRoot.ID)
		}
		for _, entry := range status.Report.Unmatched {
			if entry.LibraryID != nil && *entry.LibraryID == archiveRoot.ID {
				t.Errorf("Report.Unmatched carries %q under the dropped root, want nothing from a "+
					"root that was never walked", entry.Path)
			}
		}
		checkCounts(t, status.Counts, counts{seen: 1, updated: 1})

		if gained := probesAfter(t, probe, probesBefore); !slices.Equal(gained, []string{"Casablanca.mp4"}) {
			t.Errorf("the rescan probed %v, want only the re-encoded film — the dropped root's "+
				"new file must not be read at all", gained)
		}
		if gained := extractionsAfter(t, ffmpeg, extractionsBefore); !slices.Equal(gained, []string{"Casablanca.mp4"}) {
			t.Errorf("the rescan extracted frames from %v, want only the re-encoded film", gained)
		}
		if _, err := storagetest.MediaFileByLocation(t.Context(), db, archiveRoot.ID, "Metropolis.mp4"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("the file added under the dropped root = %v, want ErrNotFound — indexing it "+
				"would put a library the operator removed back on the household's shelves", err)
		}

		// Left exactly as the first scan wrote it: a root that was not walked has
		// told the scan nothing, so nothing under it may be updated or marked gone.
		archiveAfter, err := db.MediaFiles().ListByLibrary(t.Context(), archiveRoot.ID)
		if err != nil {
			t.Fatalf("listing the files under the archive after the rescan: %v", err)
		}
		if len(archiveAfter) != len(archiveFiles) {
			t.Fatalf("the archive holds %d files, want the %d it held before", len(archiveAfter),
				len(archiveFiles))
		}
		for i, was := range archiveFiles {
			got := archiveAfter[i]
			if got.ID != was.ID || !got.UpdatedAt.Equal(was.UpdatedAt) || got.DeletedAt != nil {
				t.Errorf("MediaFile{%s} under the archive is now ID %q updated %v deleted %v, want "+
					"it untouched", was.RelativePath, got.ID, got.UpdatedAt, got.DeletedAt)
			}
		}
		if movies := moviesUnder(t, db, archiveRoot.ID); len(movies) != 1 || movies[0].ID != archiveMovies[0].ID {
			t.Errorf("the archive holds films %+v, want only %q", movies, archiveMovies[0].ID)
		}

		// The sweep ran — the dropped root does not count against "every root" —
		// and it still spared the frame the dropped root's row names.
		if !cachedFrameExists(t, cacheDir, archiveFrame) {
			t.Errorf("the sweep took %q, which Movie{Nosferatu}.ImageID still names", archiveFrame)
		}
		if cachedFrameExists(t, cacheDir, superseded) {
			t.Errorf("the superseded frame %q is still cached, want it swept — a root left out of "+
				"the configuration must not make an unscoped scan read as a partial one", superseded)
		}

		named := recordsNamingLibrary(t, recorder, "Archiv")
		if len(named) != 1 {
			t.Fatalf("the log holds %d records naming the dropped root, want exactly one: the "+
				"skip, said once per run", len(named))
		}
		if named[0].Level != slog.LevelInfo.String() {
			t.Errorf("the skip was logged at %s, want %s — a root the operator removed is a "+
				"configuration fact, not a fault", named[0].Level, slog.LevelInfo.String())
		}
		if strings.Contains(named[0].Raw, archive) {
			t.Errorf("the skip record %s carries the root's path, want only its name", named[0].Raw)
		}
		if strings.Contains(recorder.written(), archive) {
			t.Errorf("the log carries the dropped root's path %q, want it nowhere", archive)
		}
	})

	t.Run("a request naming a library no longer configured is refused whole", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		archive := writeTree(t, "Nosferatu.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Archiv", Type: library.TypeMovie, Path: archive},
		)
		filmRoot, archiveRoot := roots[0], roots[1]
		s, recorder := recordingScannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Roots: []string{films},
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		before := s.Status()
		probesBefore := fake.probes(t)
		skipsBefore := len(recordsNamingLibrary(t, recorder, "Archiv"))

		tests := []struct {
			name       string
			libraryIDs []string
		}{
			{
				name:       "the dropped root alone, whose row the index still lists",
				libraryIDs: []string{archiveRoot.ID},
			},
			{
				name:       "a configured root beside the dropped one, which is refused whole",
				libraryIDs: []string{filmRoot.ID, archiveRoot.ID},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Start returns ErrNoSuchLibrary, the number
				// of probes since the previous run, the number of log records naming
				// the dropped root, and Status.State and Status.StartedAt afterwards.
				//
				// Not parallel: the subtests share one scanner and one fake, and each
				// asserts that the log did not grow.
				if _, err := s.Start(t.Context(), scanner.Request{LibraryIDs: tc.libraryIDs}); !errors.Is(err, scanner.ErrNoSuchLibrary) {
					t.Fatalf("Start() = %v, want ErrNoSuchLibrary — a root this boot was not "+
						"configured with is one the server does not have, whatever the index "+
						"still lists", err)
				}
				if gained := probesAfter(t, fake, probesBefore); len(gained) != 0 {
					t.Errorf("the refused request probed %v, want nothing walked at all", gained)
				}
				if skips := len(recordsNamingLibrary(t, recorder, "Archiv")); skips != skipsBefore {
					t.Errorf("the log holds %d records naming the dropped root after a refused "+
						"request, want the %d the admitted run left — a refused Start skipped "+
						"nothing and has nothing to say about it", skips, skipsBefore)
				}

				after := s.Status()
				if after.State != before.State {
					t.Errorf("Status.State = %q after a refused request, want the previous run's "+
						"%q", after.State, before.State)
				}
				if after.StartedAt == nil || before.StartedAt == nil ||
					!after.StartedAt.Equal(*before.StartedAt) {
					t.Errorf("Status.StartedAt = %v after a refused request, want the previous "+
						"run's %v", after.StartedAt, before.StartedAt)
				}
			})
		}
	})

	t.Run("a Roots entry is matched by its cleaned spelling and by nothing looser", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// roots spells the Scanner's configured Roots for a library whose row
			// holds films.
			roots func(t *testing.T, films string) []string
			// trusted is whether that spelling names the row.
			trusted bool
		}{
			{
				name: "a trailing separator, which cleans away",
				roots: func(_ *testing.T, films string) []string {
					return []string{films + string(filepath.Separator)}
				},
				trusted: true,
			},
			{
				name: "a redundant dot segment, which cleans away",
				roots: func(_ *testing.T, films string) []string {
					return []string{filepath.Dir(films) + string(filepath.Separator) + "." +
						string(filepath.Separator) + filepath.Base(films)}
				},
				trusted: true,
			},
			{
				name: "the empty string beside the root, which is ignored rather than fatal",
				roots: func(_ *testing.T, films string) []string {
					return []string{"", films}
				},
				trusted: true,
			},
			{
				name: "the empty string alone, which names no directory",
				roots: func(_ *testing.T, _ string) []string {
					return []string{""}
				},
				trusted: false,
			},
			{
				name: "the root's parent, which a prefix test would accept",
				roots: func(_ *testing.T, films string) []string {
					return []string{filepath.Dir(films)}
				},
				trusted: false,
			},
			{
				name: "a symbolic link to the root, which is not resolved",
				roots: func(t *testing.T, films string) []string {
					link := filepath.Join(t.TempDir(), "Filme")
					// Skipped rather than failed where the host refuses
					// symlinks, the way the package's other symlink cases sit
					// behind a unix build tag.
					if err := os.Symlink(films, link); err != nil {
						t.Skipf("this host cannot create a symlink: %v", err)
					}
					return []string{link}
				},
				trusted: false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Status.State, the names ffprobe was asked
				// about, Report.Libraries, and the media_file rows under the root.
				t.Parallel()

				db := openIndex(t)
				fake := newFFprobe(t)
				films := writeTree(t, "Casablanca.mp4")
				roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
				s := scannerFrom(t, scanner.Options{
					DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
					Logger: storagetest.DiscardLogger(), Roots: tc.roots(t, films),
				})

				status := runScan(t, s, scanner.Request{})
				if status.State != scanner.StateCompleted {
					t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
						scanner.StateCompleted)
				}
				if status.Report == nil {
					t.Fatal("Status.Report = nil after a completed scan")
				}
				indexed, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
				if err != nil {
					t.Fatalf("listing the files under the root: %v", err)
				}

				if tc.trusted {
					if probed := fake.probedNames(t); !slices.Equal(probed, []string{"Casablanca.mp4"}) {
						t.Errorf("ffprobe was asked about %v, want the root's one film — this "+
							"spelling names the root once cleaned", probed)
					}
					if len(status.Report.Libraries) != 1 || status.Report.Libraries[0].LibraryID != roots[0].ID {
						t.Errorf("Report.Libraries = %+v, want the root %q alone",
							status.Report.Libraries, roots[0].ID)
					}
					if len(indexed) != 1 {
						t.Errorf("the root holds %d indexed files, want 1", len(indexed))
					}
					return
				}
				if probed := fake.probes(t); len(probed) != 0 {
					t.Errorf("ffprobe was asked about %v, want nothing — this spelling is not the "+
						"root's path, and matching is exact after cleaning", probed)
				}
				if len(status.Report.Libraries) != 0 {
					t.Errorf("Report.Libraries = %+v, want none", status.Report.Libraries)
				}
				if len(indexed) != 0 {
					t.Errorf("the root holds %v, want nothing indexed", indexed)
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

	t.Run("a run that both truncates and fails still logs what it dropped", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Report.Truncated,
		// and the run-completion WARN log's message, the presence of its five
		// per-tier keys, and their counts.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// #262's run-completion WARN log is deliberately checked ahead of the
		// failure branch in scanner.go's run, and guarded on report itself
		// rather than on that ordering, precisely so a run that truncated on
		// one root and then failed on another still logs what it dropped
		// rather than losing the signal to the failure (#293). This scenario
		// is the regression for that: two roots, one truncated and fully
		// reconciled, the other unreadable — an ordinary root failure, which
		// scanAll continues past rather than aborting the run for, so both
		// roots are always reached whichever order they are walked in.
		const reportCap = 500
		const extras = reportCap + 120

		truncated := writeTree(t)
		for i := range extras {
			writeUnder(t, truncated, fmt.Sprintf("Extras/%04d.txt", i), []byte("nichts zu sehen\n"))
		}
		unreadable := writeTree(t, "Nosferatu.mp4")

		db := openIndex(t)
		fake := newFFprobe(t)
		// Seeded before the scanner is built, because the Roots it is built with
		// are the rows the index holds at that moment — see indexedRootPaths.
		seedRoots(t, db,
			library.Library{Name: "Extras", Type: library.TypeMovie, Path: truncated},
			library.Library{Name: "Unreadable", Type: library.TypeMovie, Path: unreadable})
		s, recorder := recordingScanner(t, db, fake)

		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatalf("making the second root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever
			// the scenario did inside it.
			_ = os.Chmod(unreadable, 0o700)
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q — a root that could not be read is not a "+
				"scan that succeeded", status.State, status.Error, scanner.StateFailed)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil for a run whose readable root fully reconciled before " +
				"the other failed — the readable root's report must survive the failure")
		}
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false, want true — the readable root offered more than " +
				"the report's cap regardless of the other root's failure")
		}

		// A run that truncated on one root and then failed on another must not
		// lose this signal to the failure.
		attrs := decodeDropLog(t, findDropLog(t, recorder))
		want := droppedByTierLog{Ordinary: extras - reportCap}
		if attrs != want {
			t.Errorf("the drop-count log records %+v, want %+v — every one of the %d files past "+
				"the cap is ReasonUnplayableExtension junk, tierOrdinary alone",
				attrs, want, extras-reportCap)
		}
	})

	t.Run("a lookalike pair survives a report full of junk", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen,
		// FilesAdded and Unmatched, len(Report.Unmatched), Report.Truncated,
		// the Path and Reason of Report.Unmatched[0], [1] and [2], and the
		// truncation WARN log's five per-tier keys and counts.
		t.Parallel()

		// #425 end to end. A lookalike pair is the only thing that tells a
		// household why episode 2 stopped changing, and it sits under "Dark/
		// Season 01", which sorts after "Dark/Extras". While the lookalike
		// reasons fell through to ordinary junk, the Extras tree below won
		// every slot of a full report on path alone and both rows of the pair
		// were dropped; tierLookalike is what puts them at the head instead.
		const reportCap = 500
		const extras = reportCap + 120

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		// The twin draws exactly like episodeTwo — see rescan_test.go for why
		// it is spelt with a grapheme joiner — and the Extras tree is written in
		// the same rescan, so the pair and the flood compete for one report.
		writeMedia(t, series, "Dark/Season 01/"+episodeTwoTwin, defaultFiller)
		for i := range extras {
			writeUnder(t, series, fmt.Sprintf("Dark/Extras/%04d.txt", i), []byte("nichts zu sehen\n"))
		}

		status = runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: extras + 2})
		if got := len(status.Report.Unmatched); got != reportCap {
			t.Fatalf("Report.Unmatched holds %d entries, want %d", got, reportCap)
		}
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false for a run that offered more than the cap, want true")
		}

		// Twin first: its escaped path sorts ahead of episodeTwo's, the order
		// rescan_test.go's lookalike scenario reports the pair in.
		want := []library.UnmatchedFile{
			{Path: "Dark/Season 01/" + episodeTwoTwinEscaped, Reason: naming.ReasonConfusableEpisode},
			{Path: "Dark/Season 01/" + episodeTwo, Reason: scanner.ReasonConfusableEpisodeIndexed},
			{Path: "Dark/Extras/0000.txt", Reason: scanner.ReasonUnplayableExtension},
		}
		for i, w := range want {
			got := status.Report.Unmatched[i]
			if got.Path != w.Path || got.Reason != w.Reason {
				t.Errorf("Report.Unmatched[%d] = %q (%q), want %q (%q) — both claimants of a "+
					"lookalike slot lead a report full of junk, ahead of the junk (#425)",
					i, got.Path, got.Reason, w.Path, w.Reason)
			}
		}

		attrs := decodeDropLog(t, findDropLog(t, recorder))
		wantDropped := droppedByTierLog{Ordinary: extras + 2 - reportCap}
		if attrs != wantDropped {
			t.Errorf("the drop-count log records %+v, want %+v — the junk pays for the pair, and "+
				"the lookalike tier loses nothing", attrs, wantDropped)
		}
	})

	t.Run("a series folder past the numbering cap completes and commits its capped rows", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen,
		// FilesAdded, FilesUpdated and Unmatched, Report.Truncated and
		// len(Report.Unmatched), the Path and Reason of the truncation entry, the
		// unmatched_file rows under the root — their number, the Path and Reason
		// of the first and last one kept, and the absence of the first one
		// dropped — the media_file row of a file past the cap, the Series, Season
		// and Episode rows of the neighbouring folder, and every one of those
		// again after an untouched rescan.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		// The shape #51 was opened for: one series folder holding far more files
		// than a single call into internal/naming will take. Handing the whole of
		// it over is what the 1 GB Pi cannot afford, so the scan hands over the
		// first five thousand and says so — and the claim worth making end to end
		// is that it then *finishes*: the run reaches StateCompleted and the five
		// thousand and one report rows are committed, rather than the process
		// dying somewhere in the middle with the index half written.
		//
		// The bound is written out as a literal rather than read from the
		// package, because scanner.maxSeriesFolderFiles is unexported and because
		// stating it independently here is what makes the two have to agree.
		// series_internal_test.go covers the arithmetic around it; this covers
		// what a real scan of a real root does when it is crossed.
		const folderCap = 5000
		// Past the cap by enough that the overshoot cannot be an off-by-one, and
		// small enough that the fixture stays five thousand empty inodes rather
		// than anything with bytes in it.
		const junk = folderCap + 120
		// The report's own cap, which this root also crosses. Restated for the
		// same reason as scenario 6 above: it is the contract's maxItems.
		const reportCap = 500

		db := openIndex(t)
		fake := newFFprobe(t)

		// A neighbour under the same root, small and perfectly ordinary. The cap
		// is per folder rather than per root, so a series that would be indexed
		// beside a pathological one has to still be indexed — a bound that took
		// the whole root down with it would be a worse failure than the one it
		// replaced.
		series := writeTree(t, "Babylon Berlin/Staffel 01/01 - Anfang.mp4")
		// Zero-length and zero-padded: the fake ffprobe answers from a canned
		// document rather than from the bytes, so the files need no content, and
		// five digits make the lexicographic order the numeric one — which is
		// what lets the assertions below name the last file kept and the first
		// one dropped. They lie directly in the series folder, with no season
		// folder above them, which is both what a dumping ground looks like and
		// what gives every one of them a report entry naming it.
		for i := range junk {
			writeUnder(t, series, fmt.Sprintf("Dark/%05d.mp4", i), nil)
		}

		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		// Sixteen at a time rather than the default two: this root forks the fake
		// ffprobe once per file, and that one setting is the difference between a
		// scenario that costs six seconds and one that costs eighteen. Measured
		// rather than guessed, and thirty-two buys nothing further — past this
		// the run is bounded by the index's single writer rather than by the
		// children. It changes nothing the scenario asserts on: probeFiles bounds
		// the fan-out, it does not order it, and every result comes back keyed by
		// path.
		s := scannerFrom(t, scanner.Options{
			DB:               db,
			Prober:           fake.prober(t),
			Extensions:       indexedExtensions,
			Logger:           storagetest.DiscardLogger(),
			ProbeConcurrency: 16,
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a folder too large to number is a "+
				"folder to bound, never a reason for the run to fail or to stop before it has "+
				"written what it did index", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}

		// Every file is still walked, probed and indexed. The cap bounds one call
		// into internal/naming, not what the library holds: a file past it has a
		// row and can be played from, it simply has no episode number yet.
		checkCounts(t, status.Counts, counts{
			seen:      junk + 1,
			added:     junk + 1,
			unmatched: folderCap + 1,
		})
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false for a run whose list of unplaceable files was " +
				"itself capped, want true")
		}
		if got := len(status.Report.Unmatched); got != reportCap {
			t.Fatalf("Report.Unmatched holds %d entries, want %d", got, reportCap)
		}
		// The report is sorted by path and the folder's own name is a prefix of
		// every file below it, so the truncation entry sorts ahead of all of them
		// — which is where a household reading a capped list needs it to be.
		if got, want := status.Report.Unmatched[0].Path, "Dark"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q — the entry that explains the "+
				"whole folder must not itself be pushed off the end of the capped list", got, want)
		}
		if got, want := status.Report.Unmatched[0].Reason,
			scanner.ReasonSeriesFolderTruncated; got != want {
			t.Errorf("Report.Unmatched[0].Reason = %q, want %q", got, want)
		}

		// The done-when condition of #51: the rows are actually in the index
		// afterwards. ReplaceForLibrary writes the whole of one root's report in a
		// single transaction, so a bound that produced more rows than that
		// transaction could commit would leave a run that looked complete and an
		// index that held none of it.
		stored := unmatchedFor(t, db, roots[0].ID)
		if len(stored) != folderCap+1 {
			t.Fatalf("the index holds %d unmatched rows, want %d — the report's cap bounds one "+
				"poll, and the folder's cap bounds one parse; neither bounds what the scan "+
				"recorded", len(stored), folderCap+1)
		}
		byPath := make(map[string]string, len(stored))
		for _, row := range stored {
			byPath[row.Path] = row.Reason
		}
		if got, want := byPath["Dark"], scanner.ReasonSeriesFolderTruncated; got != want {
			t.Errorf("the unmatched row for %q reads %q, want %q — one entry for the folder is "+
				"the whole of what a household is told about the files past the cap",
				"Dark", got, want)
		}
		// The boundary, named on both sides. The files handed over are the
		// folder's first five thousand by path; the very next one is absent from
		// the report entirely, which is the tradeoff the reason text describes.
		for _, kept := range []string{
			fmt.Sprintf("Dark/%05d.mp4", 0),
			fmt.Sprintf("Dark/%05d.mp4", folderCap-1),
		} {
			if got, want := byPath[kept], naming.ReasonNoSeasonFolder; got != want {
				t.Errorf("the unmatched row for %q reads %q, want %q — this file was inside the "+
					"cap and should have been handed to the parser", kept, got, want)
			}
		}
		for _, dropped := range []string{
			fmt.Sprintf("Dark/%05d.mp4", folderCap),
			fmt.Sprintf("Dark/%05d.mp4", junk-1),
		} {
			if reason, found := byPath[dropped]; found {
				t.Errorf("the index holds an unmatched row for %q reading %q — a file past the "+
					"cap is covered by the one folder entry, not reported individually",
					dropped, reason)
			}
		}

		// Past the cap is not out of the library. The file has a media_file row
		// like any other; what it lacks is a season and an episode number.
		if file := mediaFileAt(t, db, roots[0].ID, fmt.Sprintf("Dark/%05d.mp4", junk-1)); file.ID == "" {
			t.Error("the file past the cap has an empty media_file identifier, want a real row — " +
				"bounding the numbering must not un-index the file")
		}

		// The neighbour, indexed as if the pathological folder beside it were not
		// there.
		neighbour := seriesNamed(t, db, roots[0].ID, "Babylon Berlin")
		if got := seasonsOf(t, db, neighbour.ID); len(got) != 1 {
			t.Errorf("the neighbouring series holds %d seasons, want 1 — one folder over the "+
				"cap must not cost the rest of the root its numbering", len(got))
		}
		if got := episodesOf(t, db, neighbour.ID); len(got) != 1 {
			t.Errorf("the neighbouring series holds %d episodes, want 1", len(got))
		}

		// Nothing on the mount has changed, so the second run has to reach the
		// same answer file for file. Which files survive a cap is decided by a
		// sort rather than by a map's iteration order, and without that sort this
		// is where it would show: two scans of one unchanged library disagreeing
		// about which half of a folder the household is missing.
		rescan := runScan(t, s, scanner.Request{})
		if rescan.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", rescan.State, rescan.Error,
				scanner.StateCompleted)
		}
		if rescan.Report == nil {
			t.Fatal("Status.Report = nil after the rescan")
		}
		checkCounts(t, rescan.Counts, counts{
			seen:      junk + 1,
			unmatched: folderCap + 1,
		})

		// The whole set rather than the count: a bound that kept five thousand
		// arbitrary files would produce the same total on every run and a
		// different library each time.
		before := unmatchedPairs(stored)
		after := unmatchedPairs(unmatchedFor(t, db, roots[0].ID))
		if len(after) != len(before) {
			t.Fatalf("the rescan left %d unmatched rows, want the first run's %d",
				len(after), len(before))
		}
		for i := range before {
			if after[i] != before[i] {
				t.Fatalf("unmatched row %d reads %q after the rescan and %q after the first run "+
					"— a rescan of an untouched library must truncate to exactly the same files, "+
					"or the household is shown a different set of missing episodes every night",
					i, after[i], before[i])
			}
		}
		if got, want := reportPaths(rescan.Report.Unmatched), reportPaths(status.Report.Unmatched); !slices.Equal(got, want) {
			t.Errorf("the rescan's report lists different paths from the first run's over an "+
				"unchanged library:\nfirst  %v\nrescan %v", want, got)
		}
		if !rescan.Report.Truncated {
			t.Error("Report.Truncated = false on the rescan of a root that is still past both " +
				"caps, want true")
		}
	})

	t.Run("a capped lookalike series folder's truncation row is escaped like its files", func(t *testing.T) {
		// Attributes checked: Status.State, the Reason of the unmatched_file row
		// at lookalikeSeriesFolderEscaped, the absence of any row and any report
		// entry at the raw lookalikeSeriesFolder, and the Reason of the rows of
		// the first file below the capped twin and of the plain folder's one file.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		// #444 end to end. The twin is "Dark" plus a combining grapheme joiner,
		// which the ordinary escape leaves as written: a decomposed spelling
		// would be the commoner twin, but APFS folds it into the composed name
		// on disk, and a zero-width-space twin is already told apart. Only the
		// twin is past the cap, so its truncation row is the one bare folder
		// name in the report — and the one row a household would read as plain
		// "Dark" without the fix.
		//
		// Restated as a literal for the reason the scenario above gives.
		const folderCap = 5000

		db := openIndex(t)
		fake := newFFprobe(t)

		series := writeTree(t, "Dark/Season 01/01 - Pilot.mp4")
		for i := range folderCap + 1 {
			writeUnder(t, series, fmt.Sprintf("%s/%05d.mp4", lookalikeSeriesFolder, i), nil)
		}

		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		// Sixteen at a time for the reason the scenario above measured.
		s := scannerFrom(t, scanner.Options{
			DB:               db,
			Prober:           fake.prober(t),
			Extensions:       indexedExtensions,
			Logger:           storagetest.DiscardLogger(),
			ProbeConcurrency: 16,
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}

		byPath := make(map[string]string)
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			byPath[row.Path] = row.Reason
		}

		// The files below both spellings are lookalike rows already; the
		// truncation row has to read the same way they do.
		for path, want := range map[string]string{
			"Dark/Season 01/01 - Pilot.mp4":             naming.ReasonConfusableSeriesFolder,
			lookalikeSeriesFolderEscaped + "/00000.mp4": naming.ReasonConfusableSeriesFolder,
		} {
			if got := byPath[path]; got != want {
				t.Errorf("the unmatched row for %q reads %q, want %q", path, got, want)
			}
		}
		if got, want := byPath[lookalikeSeriesFolderEscaped], scanner.ReasonSeriesFolderTruncated; got != want {
			t.Errorf("the unmatched row for %q reads %q, want %q — the capped twin's truncation row "+
				"has to spell out the joiner, as every file below the twin does", lookalikeSeriesFolderEscaped, got, want)
		}
		if reason, found := byPath[lookalikeSeriesFolder]; found {
			t.Errorf("the index holds an unmatched row at the raw twin name reading %q — it draws "+
				"exactly like %q, so the household cannot tell which folder was capped", reason, "Dark")
		}
		for _, entry := range status.Report.Unmatched {
			if entry.Path == lookalikeSeriesFolder {
				t.Errorf("Report.Unmatched carries the raw twin name under %q, want it escaped as %q",
					entry.Reason, lookalikeSeriesFolderEscaped)
			}
		}
	})

	t.Run("a lookalike series folder's flood keeps its twin's one row in the report", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.Unmatched,
		// len(Report.Unmatched), Report.Truncated, and that the plain folder's
		// one file is in Report.Unmatched under naming.ReasonConfusableSeriesFolder.
		t.Parallel()

		// #458 end to end. The twin spells "Dark" with a combining grapheme
		// joiner inside it, so its escaped rows sort ahead of "Dark/": six
		// hundred of them fill the report before the plain folder's one file
		// is offered, and capped row by row the household is warned about a
		// lookalike folder whose twin the report never names.
		//
		// Restated as a literal for the reason the cap scenario above gives.
		const reportCap = 500
		const twinFiles = 600
		const pilot = "Dark/Season 01/01 - Pilot.mp4"
		twin := "Dar" + combiningGraphemeJoiner + "k"

		db := openIndex(t)
		fake := newFFprobe(t)

		series := writeTree(t, pilot)
		for i := range twinFiles {
			writeUnder(t, series, fmt.Sprintf("%s/%05d.mp4", twin, i), nil)
		}

		seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		// Sixteen at a time for the reason the numbering-cap scenario measured.
		s := scannerFrom(t, scanner.Options{
			DB:               db,
			Prober:           fake.prober(t),
			Extensions:       indexedExtensions,
			Logger:           storagetest.DiscardLogger(),
			ProbeConcurrency: 16,
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Report == nil || status.Counts == nil {
			t.Fatal("Status.Report or Status.Counts = nil after a completed scan")
		}
		if got, want := status.Counts.Unmatched, twinFiles+1; got != want {
			t.Errorf("Counts.Unmatched = %d, want %d — every file below both spellings is withheld", got, want)
		}
		if got := len(status.Report.Unmatched); got != reportCap {
			t.Errorf("Report.Unmatched holds %d entries, want %d", got, reportCap)
		}
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false for a run that offered more than the cap, want true")
		}

		found := false
		for _, entry := range status.Report.Unmatched {
			if entry.Path == pilot && entry.Reason == naming.ReasonConfusableSeriesFolder {
				found = true
			}
		}
		if !found {
			t.Errorf("Report.Unmatched carries no %q row under %q — the twin's flood pushed the one "+
				"folder it is a lookalike of out of the report, leaving a warning with nothing to "+
				"compare it against (#458)", pilot, naming.ReasonConfusableSeriesFolder)
		}
	})

	t.Run("what a macOS client leaves on the share is skipped rather than reported", func(t *testing.T) {
		t.Parallel()

		t.Run("the artefacts beside and around a real film are neither walked nor reported", func(t *testing.T) {
			// Attributes checked: Counts.FilesSeen, FilesAdded and Unmatched;
			// LibrarySummary.FilesSeen and FilesAdded; Report.Unmatched and
			// Report.Truncated; the unmatched_file rows under the root; ErrNotFound
			// from storagetest.MediaFileByLocation for each of the three artefacts; the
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
				if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, relPath); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("storagetest.MediaFileByLocation(%q) = %v, want ErrNotFound", relPath, err)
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
			// from MediaFiles().Get, storagetest.MediaFileByLocation and Movies().Get for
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
			// The size the fork on disk really has, so the seeded row describes
			// it exactly rather than approximately. Built from the same helper
			// that wrote it a moment ago, because the file carries its own name
			// now and a literal here would drift the first time that changes.
			forkSize := int64(len(minimalMP4(t, "._Ghost.mp4", defaultFiller)))
			stale, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
				LibraryID:       roots[0].ID,
				RelativePath:    "._Ghost.mp4",
				SizeBytes:       forkSize,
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

			// Tombstoned rather than deleted since #98 — the row survives so that
			// a file the mount merely hid can come back — but the consequence
			// the household sees is unchanged: the fork's tile is gone.
			tombstonedFile(t, db, stale.ID)
			if byPath, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "._Ghost.mp4"); err != nil {
				t.Errorf("storagetest.MediaFileByLocation(\"._Ghost.mp4\") = %v, want the marked row", err)
			} else if byPath.DeletedAt == nil {
				t.Errorf("the fork's row at %q is not marked gone — skipping a name the walk used "+
					"to index is only half the fix; the row that build already wrote has to stop "+
					"carrying a tile too", "._Ghost.mp4")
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

	t.Run("a root past the walk's own bound stops rather than growing without limit", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen,
		// FilesAdded, FilesRemoved and Unmatched, Report.Truncated and
		// len(Report.Unmatched), the number of unmatched_file rows under the
		// root, the presence of one carrying ReasonWalkTruncated and its Path,
		// that a media_file row seeded at a path the walk never visits on disk
		// survives the run with a nil DeletedAt, that a second row tombstoned a
		// year ago is reaped by the same run, and the base names ffprobe was
		// asked about.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		// The bound is written out as a literal for the same reason scenario 7's
		// is: scanner.maxWalkedFiles is unexported, and restating it here is what
		// makes the two have to agree.
		const walkCap = 200_000
		const junk = walkCap + 130
		// The report's own cap, which this root also crosses. Restated for the
		// same reason scenario 6 and 7's are: it is the contract's maxItems.
		const reportCap = 500

		// ".txt", deliberately not one of indexedExtensions: a file this server
		// would never play still spends the walk's budget (it becomes a finding,
		// same as any other unplayable file), but it is never handed to ffprobe.
		// Proving the truncating branch at its real, two-hundred-thousand-entry
		// scale is only affordable because nothing here forks a child process —
		// see the assertion on fake.probedNames below.
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "Filme"), 0o755); err != nil {
			t.Fatalf("creating the fixture directory: %v", err)
		}
		for i := range junk {
			name := filepath.Join(root, "Filme", fmt.Sprintf("%06d.txt", i))
			if err := os.WriteFile(name, nil, 0o644); err != nil {
				t.Fatalf("writing fixture file %d of %d: %v", i, junk, err)
			}
		}
		// Deliberately no real, playable film anywhere in this fixture. Once
		// the walk stopped promising a fixed order across a batched, hand-rolled
		// traversal (see walkRoot's own doc comment), naming a single file so it
		// sorts past the cut is no longer a lever this test can pull — the
		// filesystem, not this file, decides the order entries are visited in.
		// What the test needs instead is a shape where no order the walk could
		// visit these in ever produces an indexed extension: nothing here has
		// one. That is what makes this root the shape the empty-root guard's
		// !truncated term exists for: the whole budget goes to findings, and the
		// run arrives at that guard with FilesSeen == 0 and rows already under
		// the root. A guard that read those two facts as "the library has been
		// emptied" would fail the run, and the assertions below on Status.State
		// and on ffprobe never being invoked are what hold it to the other
		// reading.

		db, indexPath := openIndexAt(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// A row an earlier, uncapped scan indexed. Nothing on disk needs to
		// correspond to it, and deliberately nothing does: the claim under
		// test is that a truncated walk never calls removeVanished at all,
		// which does not depend on whether this specific path exists on the
		// mount, only on whether the walk got far enough to say either way —
		// and a path the walk was never going to find on disk in the first
		// place is the cleanest way to be sure of that regardless of the
		// order the walk happens to visit the fixture's real files in.
		probedAt := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
		survivor, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:       roots[0].ID,
			RelativePath:    "Filme/zzz-not-walked.mp4",
			SizeBytes:       1024,
			ModTime:         probedAt,
			Container:       ptr("mp4"),
			VideoCodec:      ptr("h264"),
			AudioCodec:      ptr("aac"),
			DurationSeconds: ptr(defaultDuration),
			Playable:        true,
			ProbedAt:        &probedAt,
		})
		if err != nil {
			t.Fatalf("seeding the row an earlier, uncapped scan would have written: %v", err)
		}

		// A second row, tombstoned long enough ago to be well past the thirty-day
		// reaping window, to pin the one pass a truncated walk deliberately does
		// NOT skip (#98). removeVanished is withheld from such a root because
		// its judgement depends on this walk having seen everything; the reap's
		// does not — it acts only on a deleted_at some earlier, complete scan
		// already committed, plus thirty days of nobody bringing the file back.
		// Which is why scanRoot runs it before loadRoot rather than inside the
		// completeness-gated switch, and why that ordering is worth an
		// assertion: gate the reap on the walk and a root whose tombstones alone
		// push it past maxIndexedFiles can never reach the pass that would
		// relieve the count.
		reapable, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:       roots[0].ID,
			RelativePath:    "Filme/zzz-long-gone.mp4",
			SizeBytes:       1024,
			ModTime:         probedAt,
			Container:       ptr("mp4"),
			VideoCodec:      ptr("h264"),
			AudioCodec:      ptr("aac"),
			DurationSeconds: ptr(defaultDuration),
			Playable:        true,
			ProbedAt:        &probedAt,
		})
		if err != nil {
			t.Fatalf("seeding the row a much earlier scan tombstoned: %v", err)
		}
		backdateTombstone(t, indexPath, reapable.ID, time.Now().Add(-365*24*time.Hour))

		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a root too large to hold in memory at "+
				"once is a root to bound, never a reason for the run to fail. A root that spent "+
				"its whole budget on findings before reaching anything indexable arrives here "+
				"with FilesSeen == 0 and rows already under it, and must still not be read as a "+
				"library somebody emptied", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty on a completed run", status.Error)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}

		// FilesSeen and FilesAdded are 0: nothing in the fixture has an indexed
		// extension, so this holds regardless of what order the walk visits
		// the junk in. That pair, arriving at a root the index already holds
		// rows for, is what the empty-root guard's !truncated term is for —
		// without it this run fails as an emptied library instead of
		// completing. removed is the other property this scenario exists to
		// pin: a truncated walk must not read the seeded row below as gone
		// from the mount.
		//
		// unmatched is walkCap-dirsInFixture+1. The walk's budget counts every
		// entry it visits, not only the ones that end up in a finding, so the
		// root itself and "Filme" each spend a slot before any file does; the
		// remaining walkCap-dirsInFixture entries are all junk files and all
		// become findings; and the entry that overflows the budget adds the one
		// row that names the truncation.
		const dirsInFixture = 2 // the root itself, and "Filme"
		const wantUnmatched = walkCap - dirsInFixture + 1
		checkCounts(t, status.Counts, counts{seen: 0, added: 0, removed: 0, unmatched: wantUnmatched})
		if !status.Report.Truncated {
			t.Error("Report.Truncated = false, want true — the root held more than the walk will hold")
		}
		if got := len(status.Report.Unmatched); got != reportCap {
			t.Fatalf("Report.Unmatched holds %d entries, want %d — the contract's own cap on top "+
				"of the walk's", got, reportCap)
		}

		stored := unmatchedFor(t, db, roots[0].ID)
		if len(stored) != wantUnmatched {
			t.Fatalf("the index holds %d unmatched rows, want %d — the walk's own budget shared "+
				"between the two directories and the junk findings, plus the one row that names "+
				"the truncation, and every one of them has to have reached ReplaceForLibrary's "+
				"transaction for it to have committed at all", len(stored), wantUnmatched)
		}
		var truncation *library.UnmatchedFile
		for i := range stored {
			if stored[i].Reason == scanner.ReasonWalkTruncated {
				truncation = &stored[i]
				break
			}
		}
		if truncation == nil {
			t.Fatal("no unmatched row carries ReasonWalkTruncated — the walk grew past its bound " +
				"without ever saying so")
		}
		if truncation.Path != "" {
			t.Errorf("the truncation row's Path = %q, want empty — no single file is responsible "+
				"for a root that was simply too large", truncation.Path)
		}

		// The row this scenario exists to pin: a truncated walk skips the
		// removal pass entirely, so a file the run never got far enough to see
		// is not read as one that left the mount. Fetched by identifier rather
		// than by path, so the assertion fails loudly if the row were deleted
		// and something else re-minted a row at the same path instead of
		// leaving this one alone.
		if got := liveFileID(t, db, survivor.ID); got.RelativePath != survivor.RelativePath {
			t.Errorf("the surviving row's RelativePath = %q, want %q", got.RelativePath, survivor.RelativePath)
		}

		// And the year-old tombstone is gone: the reap runs on this root even
		// though the removal pass above did not. The two are asserted together
		// deliberately — a change that folded the reap back into the switch
		// beside removeVanished would leave the row above untouched, which is
		// right, and this one standing, which is not.
		if _, err := db.MediaFiles().Get(t.Context(), reapable.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get(%q) = %v, want %v — a row tombstoned a year ago by some "+
				"earlier, complete scan is owed no further resurrection window, and this walk "+
				"being cut short says nothing about it", reapable.ID, err, storage.ErrNotFound)
		}

		// The claim the fixture's extension exists to make: ffprobe was never
		// invoked at all. A flood of files this server cannot play was bounded
		// on findings alone, at the walk, before the probe pass — which is the
		// only reason a scenario at this scale is affordable.
		if probed := fake.probedNames(t); len(probed) != 0 {
			t.Errorf("ffprobe was asked about %v, want nothing — every fixture here has an "+
				"extension this server does not index", probed)
		}
	})

	t.Run("an unreadable subdirectory is skipped while the rest of the root reconciles", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Report.Truncated,
		// Counts.FilesSeen, FilesAdded and FilesRemoved, the one unmatched row
		// naming the skipped subdirectory, that a media_file row under that
		// subdirectory survives untouched, and that a media_file row for a
		// film genuinely removed elsewhere in the same root is deleted in the
		// same scan.
		//
		// #57 and #235 share this proof: whichever cause skips a subtree — an
		// unreadable interior directory here, an over-deep one for #235 — the
		// removal pass still runs for everything else in the root during the
		// same scan, rather than the whole root being given up on the way a
		// truncation still is.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		root := t.TempDir()
		writeMedia(t, root, "Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, "Metropolis (1927).mp4", defaultFiller)
		closed := filepath.Join(root, "Serien")
		if err := os.MkdirAll(closed, 0o755); err != nil {
			t.Fatalf("creating the subdirectory: %v", err)
		}
		writeMedia(t, root, "Serien/Dark.mp4", defaultFiller)
		if err := os.Chmod(closed, 0o000); err != nil {
			t.Fatalf("making %q unreadable: %v", filepath.Base(closed), err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// The row this scenario exists to pin as protected: seeded under the
		// subdirectory the walk cannot open this run, so nothing about it is
		// re-confirmed one way or the other.
		probedAt := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
		shielded, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:       roots[0].ID,
			RelativePath:    "Serien/Dark.mp4",
			SizeBytes:       1024,
			ModTime:         probedAt,
			Container:       ptr("mp4"),
			VideoCodec:      ptr("h264"),
			AudioCodec:      ptr("aac"),
			DurationSeconds: ptr(defaultDuration),
			Playable:        true,
			ProbedAt:        &probedAt,
		})
		if err != nil {
			t.Fatalf("seeding the row under the subdirectory the walk will not open: %v", err)
		}

		// The row this scenario exists to pin as removed: elsewhere in the
		// same root, unrelated to the skip, and genuinely gone from disk. If
		// this scan reconciled nothing but the skip it would still be here
		// afterwards.
		vanished, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:       roots[0].ID,
			RelativePath:    "Vanished (1999).mp4",
			SizeBytes:       1024,
			ModTime:         probedAt,
			Container:       ptr("mp4"),
			VideoCodec:      ptr("h264"),
			AudioCodec:      ptr("aac"),
			DurationSeconds: ptr(defaultDuration),
			Playable:        true,
			ProbedAt:        &probedAt,
		})
		if err != nil {
			t.Fatalf("seeding the row for a film genuinely removed elsewhere in the root: %v", err)
		}

		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — an unreadable interior directory is "+
				"scoped to that one subtree, never a reason for the whole run to fail",
				status.State, status.Error, scanner.StateCompleted)
		}
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty on a completed run", status.Error)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		if status.Report.Truncated {
			t.Error("Report.Truncated = true, want false — an unreadable interior directory is " +
				"not a whole-root truncation")
		}

		// FilesSeen and FilesAdded count the two films the walk could still
		// see; FilesRemoved is the one row genuinely gone from the mount,
		// proving the removal pass ran rather than being skipped for the
		// whole root the way a truncation skips it.
		checkCounts(t, status.Counts, counts{seen: 2, added: 2, removed: 1, unmatched: 1})

		stored := unmatchedFor(t, db, roots[0].ID)
		if len(stored) != 1 {
			t.Fatalf("the index holds %d unmatched rows, want exactly 1", len(stored))
		}
		if stored[0].Reason != scanner.ReasonSubtreeUnreadable {
			t.Errorf("the unmatched row's Reason = %q, want %q", stored[0].Reason, scanner.ReasonSubtreeUnreadable)
		}
		if stored[0].Path != "Serien" {
			t.Errorf("the unmatched row's Path = %q, want %q — the subdirectory's own relative "+
				"path, not any file inside it", stored[0].Path, "Serien")
		}

		// The row this scenario exists to pin: a subtree the walk could not
		// open must not be read as having lost the file below it.
		// Unmarked as well as present: a subtree the walk never opened must not
		// be read as one that lost its files, and since #98 "read as lost" is a
		// deleted_at rather than a missing row.
		if got := liveFileID(t, db, shielded.ID); got.RelativePath != shielded.RelativePath {
			t.Errorf("the shielded row's RelativePath = %q, want %q", got.RelativePath, shielded.RelativePath)
		}

		// The row this scenario exists to pin the other way: reconciliation
		// still happens for the rest of the root in the same scan.
		tombstonedFile(t, db, vanished.ID)

		// ffprobe was asked about the two films it could still see and never
		// about the one behind the unreadable directory.
		probed := fake.probedNames(t)
		slices.Sort(probed)
		want := []string{"Casablanca (1942).mp4", "Metropolis (1927).mp4"}
		if !slices.Equal(probed, want) {
			t.Errorf("ffprobe was asked about %v, want %v", probed, want)
		}
	})

	t.Run("an over-deep subdirectory is skipped while the rest of the root reconciles", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Report.Truncated,
		// Counts.FilesSeen, FilesAdded, FilesUpdated, FilesRemoved and
		// Unmatched, the one unmatched row's Reason and Path, that a
		// media_file row below the over-deep directory survives the run, that
		// a row for a film genuinely removed elsewhere in the same root is
		// deleted in the same scan, and the base names ffprobe was asked about.
		//
		// Scenario 10's claim for the other cause, and the one #235 exists to
		// make. Worth its own scenario rather than a second arm of that one,
		// because the two arrive at the skip through different code entirely:
		// an unreadable directory fails an open the walk attempted, while an
		// over-deep one is never opened at all — the bound is checked before
		// the open, so that a directory the walk refuses to descend into never
		// costs a file descriptor. Only the treatment afterwards is shared, and
		// "these two converge" is exactly what a test has to state rather than
		// assume.
		t.Parallel()

		root := t.TempDir()
		writeMedia(t, root, "Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, "Metropolis (1927).mp4", defaultFiller)
		// A real film at the bottom of the chain, so that "ffprobe was never
		// asked about it" is a claim about a file that is really there rather
		// than about a path that never existed.
		tooDeep := overDeepChain(t, root, "Tief")
		writeMedia(t, root, tooDeep+"/Der Film (2001).mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// The row this scenario exists to pin as protected: below the
		// directory the walk refuses to open, so nothing about it is
		// re-confirmed one way or the other this run.
		shielded := seedIndexedRow(t, db, roots[0].ID, tooDeep+"/Der Film (2001).mp4")
		// And the row it exists to pin as still removed: elsewhere in the same
		// root, unrelated to the skip, and genuinely gone from disk.
		vanished := seedIndexedRow(t, db, roots[0].ID, "Vanished (1999).mp4")

		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — one directory nesting past the walk's "+
				"depth bound says nothing about the rest of the root, so it is skipped rather "+
				"than a reason for the run to fail", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty on a completed run", status.Error)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		if status.Report.Truncated {
			t.Error("Report.Truncated = true, want false — an over-deep subtree is skipped, not a " +
				"whole-root truncation: the difference is that the removal pass still runs for " +
				"everything else in the root")
		}

		checkCounts(t, status.Counts, counts{seen: 2, added: 2, removed: 1, unmatched: 1})

		stored := unmatchedFor(t, db, roots[0].ID)
		if len(stored) != 1 {
			t.Fatalf("the index holds %d unmatched rows, want exactly 1 — %v",
				len(stored), unmatchedPairs(stored))
		}
		if stored[0].Reason != scanner.ReasonSubtreeTooDeep {
			t.Errorf("the unmatched row's Reason = %q, want %q — an operator's answer to a "+
				"directory that nests too deep is to flatten it, which is a different action "+
				"from fixing a permission bit", stored[0].Reason, scanner.ReasonSubtreeTooDeep)
		}
		if stored[0].Path != tooDeep {
			t.Errorf("the unmatched row's Path = %q, want %q — the whole relative path of the "+
				"directory that was left as it was, so the household can find it",
				stored[0].Path, tooDeep)
		}

		if got := liveFileID(t, db, shielded.ID); got.RelativePath != shielded.RelativePath {
			t.Errorf("the shielded row's RelativePath = %q, want %q",
				got.RelativePath, shielded.RelativePath)
		}

		// A film genuinely gone elsewhere in the root must still be reconciled
		// during a scan that also skips an over-deep subtree.
		tombstonedFile(t, db, vanished.ID)

		probed := fake.probedNames(t)
		want := []string{"Casablanca (1942).mp4", "Metropolis (1927).mp4"}
		if !slices.Equal(probed, want) {
			t.Errorf("ffprobe was asked about %v, want %v — nothing below a skipped directory is "+
				"walked, statted or probed", probed, want)
		}
	})

	t.Run("one scan skipping subtrees for both causes reports both", func(t *testing.T) {
		// Attributes checked: Status.State, Report.Truncated, Counts.FilesSeen,
		// FilesAdded, FilesUpdated, FilesRemoved and Unmatched, both unmatched
		// rows as path-and-reason pairs, that the media_file row below each
		// skipped subtree survives, that the genuinely vanished row elsewhere
		// is still deleted, and the base names ffprobe was asked about.
		//
		// Scenarios 10 and 11 each hold one skipped subtree, so both would
		// pass against a walk that could only ever record one — a single
		// prefix rather than a list, or a report that dropped every skip after
		// the first. Two subtrees, of two different causes, in one root is
		// what separates "the mechanism works" from "the mechanism scales past
		// one", and a household's share reaches that the first time a second
		// folder loses its read bit.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		root := t.TempDir()
		writeMedia(t, root, "Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, "Serien/Dark.mp4", defaultFiller)
		tooDeep := overDeepChain(t, root, "Tief")
		writeMedia(t, root, tooDeep+"/Der Film (2001).mp4", defaultFiller)
		makeUnreadableDir(t, filepath.Join(root, "Serien"))

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		unreadableRow := seedIndexedRow(t, db, roots[0].ID, "Serien/Dark.mp4")
		tooDeepRow := seedIndexedRow(t, db, roots[0].ID, tooDeep+"/Der Film (2001).mp4")
		vanished := seedIndexedRow(t, db, roots[0].ID, "Vanished (1999).mp4")

		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — two skipped subtrees are two scoped "+
				"skips", status.State, status.Error, scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		if status.Report.Truncated {
			t.Error("Report.Truncated = true, want false")
		}

		checkCounts(t, status.Counts, counts{seen: 1, added: 1, removed: 1, unmatched: 2})

		// Compared as pairs rather than as a count, because the failure worth
		// catching is the one where both rows arrive and one of them carries
		// the other's reason.
		gotPairs := unmatchedPairs(unmatchedFor(t, db, roots[0].ID))
		wantPairs := unmatchedPairs([]library.UnmatchedFile{
			{Path: "Serien", Reason: scanner.ReasonSubtreeUnreadable},
			{Path: tooDeep, Reason: scanner.ReasonSubtreeTooDeep},
		})
		if !slices.Equal(gotPairs, wantPairs) {
			t.Errorf("the index holds the unmatched rows %v, want %v — one entry per skipped "+
				"subtree, each naming the cause that actually applied to it", gotPairs, wantPairs)
		}

		for _, protected := range []library.MediaFile{unreadableRow, tooDeepRow} {
			if got := liveFileID(t, db, protected.ID); got.RelativePath != protected.RelativePath {
				t.Errorf("the protected row's RelativePath = %q, want %q",
					got.RelativePath, protected.RelativePath)
			}
		}

		// Two skips in one root must not switch the removal pass off for the
		// rest of it.
		tombstonedFile(t, db, vanished.ID)

		probed := fake.probedNames(t)
		want := []string{"Casablanca (1942).mp4"}
		if !slices.Equal(probed, want) {
			t.Errorf("ffprobe was asked about %v, want %v", probed, want)
		}
	})

	t.Run("the rows a skip protected are reconciled again once the subtree can be read", func(t *testing.T) {
		// Attributes checked, across three scans: Status.State of each,
		// Counts.FilesSeen, FilesAdded, FilesUpdated, FilesRemoved and
		// Unmatched of each, the unmatched rows after the skipping scan and
		// after the recovering one, ErrNotFound for the row of a file deleted
		// while its directory was unreadable, the ID and RelativePath of the
		// row that is still there, and the paths ffprobe was asked about on
		// the recovering scan.
		//
		// The claim the other scenarios cannot make: the protection is a
		// deferral, not an amnesty. A skipped subtree's rows survive because
		// this run could not say anything about them — so the moment a run
		// can, they have to be reconciled like any others, including the one
		// whose file really did leave while nobody could look. Without this,
		// every scenario here would still pass against an implementation that
		// remembered a subtree as skipped for ever.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		root := t.TempDir()
		writeMedia(t, root, "Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, "Serien/Dark.mp4", defaultFiller)
		writeMedia(t, root, "Serien/Gone (1998).mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		} else {
			checkCounts(t, first.Counts, counts{seen: 3, added: 3})
		}
		dark := mediaFileAt(t, db, roots[0].ID, "Serien/Dark.mp4")
		gone := mediaFileAt(t, db, roots[0].ID, "Serien/Gone (1998).mp4")

		// The subdirectory loses its read bit — a permission change, a mount
		// that came back wrong, whichever. Nothing below it is walked this run.
		closed := filepath.Join(root, "Serien")
		makeUnreadableDir(t, closed)

		skipping := runScan(t, s, scanner.Request{})
		if skipping.State != scanner.StateCompleted {
			t.Fatalf("the skipping Status.State = %q (%s), want %q", skipping.State, skipping.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, skipping.Counts, counts{seen: 1, added: 0, removed: 0, unmatched: 1})
		if pairs := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); len(pairs) != 1 ||
			pairs[0] != "Serien: "+scanner.ReasonSubtreeUnreadable {
			t.Fatalf("the skipping scan left the unmatched rows %v, want the one naming the "+
				"unreadable subtree", pairs)
		}

		// The read bit comes back, and one of the two files behind it really
		// did leave while nobody could see. Both changes at once, deliberately:
		// this is the run that has to tell the two rows apart, and it has no
		// memory of the skip to help it.
		probesBefore := fake.probes(t)
		if err := os.Chmod(closed, 0o755); err != nil {
			t.Fatalf("restoring the subdirectory's permissions: %v", err)
		}
		removeUnder(t, root, "Serien/Gone (1998).mp4")

		recovered := runScan(t, s, scanner.Request{})
		if recovered.State != scanner.StateCompleted {
			t.Fatalf("the recovering Status.State = %q (%s), want %q", recovered.State,
				recovered.Error, scanner.StateCompleted)
		}
		// FilesRemoved is the whole point: the row the skip protected last run
		// is tombstoned this run, because this run really did look.
		checkCounts(t, recovered.Counts, counts{seen: 2, added: 0, updated: 0, removed: 1, unmatched: 0})
		if rows := unmatchedFor(t, db, roots[0].ID); len(rows) != 0 {
			t.Errorf("the index holds the unmatched rows %v after the subtree became readable, "+
				"want none — the finding describes this run, and this run could read it",
				unmatchedPairs(rows))
		}

		// A file that left while its directory was unreadable is reconciled by
		// the first run that can read it, or the row outlives the library.
		tombstonedFile(t, db, gone.ID)
		if got := liveFileID(t, db, dark.ID); got.RelativePath != dark.RelativePath {
			t.Errorf("the surviving row's RelativePath = %q, want %q — the same row the first "+
				"scan wrote, not one re-minted at the same path", got.RelativePath, dark.RelativePath)
		}

		// Neither surviving file changed on disk, so a subtree coming back
		// costs nothing over SMB beyond the walk itself. A recovery that
		// re-probed everything behind the skip would turn one permission blip
		// into a full re-read of that part of the library.
		if probed := probesAfter(t, fake, probesBefore); len(probed) != 0 {
			t.Errorf("ffprobe was asked about %v on the recovering scan, want nothing — the files "+
				"behind the skip kept their size and modification time, and change detection "+
				"never stopped applying to them", probed)
		}
	})

	t.Run("a root whose only content sits behind a skipped subtree completes rather than being refused", func(t *testing.T) {
		// Attributes checked: Status.State, Status.Error and that it names
		// neither the library nor allowEmptyRoot, Counts.FilesSeen, FilesAdded,
		// FilesRemoved and Unmatched, the one unmatched row's Path and Reason,
		// and the ID and RelativePath of the row below the skipped subtree.
		//
		// The interaction between the skip and the empty-root guard, which is
		// the one place the two could quietly cancel each other out. The guard
		// refuses a scan whose walk found nothing while the index holds rows,
		// because on this deployment that is far likelier to be a mount that
		// has not come back than a library somebody emptied. A root whose only
		// content sits behind one unreadable directory reaches it with exactly
		// that pair of facts and is nothing like empty — the walk simply never
		// got to look. Refusing it would fail the whole run before the finding
		// this scan produced was ever written, which trades the one thing #57
		// and #235 exist to preserve for the refusal a genuinely empty root
		// gets.
		//
		// The suppression is narrow, and scenario 16 is its other half. What
		// makes this root safe to proceed with is not that a skip happened but
		// that every row the index holds lies below the skipped subtree, so
		// nothing outside it is at risk and removeVanished protects what is
		// inside it. A skip covering none of the missing rows would prove
		// nothing about them, and scanRoot refuses that case rather than this
		// one. Neither scenario is worth much without the other: a guard that
		// suppressed on any skip at all passes here and empties a library
		// there, and one that never suppressed fails here.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// Nothing else at all in the root: no film beside the directory, no
		// second folder. That is what makes FilesSeen == 0 while rows exist,
		// which is the shape the guard keys on.
		root := t.TempDir()
		writeMedia(t, root, "Serien/Dark.mp4", defaultFiller)
		makeUnreadableDir(t, filepath.Join(root, "Serien"))

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		shielded := seedIndexedRow(t, db, roots[0].ID, "Serien/Dark.mp4")

		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a root whose only content sits behind a "+
				"skipped subtree walks to no files seen without being empty, and refusing it "+
				"would discard the very finding the skip exists to record",
				status.State, status.Error, scanner.StateCompleted)
		}
		// Named specifically rather than only checking the state, because this
		// is the sentence a household would be shown if the guard fired: it
		// tells them to rescan with allowEmptyRoot, which would then really
		// empty the library the moment the directory became readable again.
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty — an unreadable subtree is not an emptied root",
				status.Error)
		}
		if strings.Contains(status.Error, "allowEmptyRoot") {
			t.Errorf("Status.Error = %q, want no mention of allowEmptyRoot — telling a household "+
				"to confirm this root is empty would have them delete every title behind a "+
				"directory nobody could read", status.Error)
		}

		checkCounts(t, status.Counts, counts{seen: 0, added: 0, removed: 0, unmatched: 1})

		// The finding is committed rather than lost with the refusal, which is
		// what the guard's suppression buys: the household is told which part
		// of the library was left as it was.
		stored := unmatchedFor(t, db, roots[0].ID)
		if len(stored) != 1 {
			t.Fatalf("the index holds %d unmatched rows, want exactly 1 — %v",
				len(stored), unmatchedPairs(stored))
		}
		if stored[0].Path != "Serien" || stored[0].Reason != scanner.ReasonSubtreeUnreadable {
			t.Errorf("the unmatched row = {%q, %q}, want {%q, %q}",
				stored[0].Path, stored[0].Reason, "Serien", scanner.ReasonSubtreeUnreadable)
		}

		// Completing the scan must not cost the row that refusing it protected —
		// and since #98 that means unmarked, not merely present.
		if got := liveFileID(t, db, shielded.ID); got.RelativePath != shielded.RelativePath {
			t.Errorf("the shielded row's RelativePath = %q, want %q",
				got.RelativePath, shielded.RelativePath)
		}
	})

	t.Run("a series root keeps its series, seasons and episodes across a skipped season folder", func(t *testing.T) {
		// Attributes checked: Status.State, Report.Truncated, Counts.FilesSeen,
		// FilesAdded, FilesUpdated, FilesRemoved and Unmatched, the one
		// unmatched row's Path and Reason, the number of Series rows and the ID
		// of the one of them, the Number and NumberingMode of both Season rows,
		// and the ID, SeasonNumber and EpisodeNumber of all three Episode rows
		// against what the first scan wrote.
		//
		// A movie root loses a row and a tile when a skip goes wrong. A series
		// root loses more: the episode cascades from the media_file row, the
		// season is then empty and the prune at the end of reconcileSeries
		// deletes it, and a series whose last season went with it is deleted
		// too — three tables' worth of rows, and every bit of watch progress
		// recorded against them, gone because one folder lost its read bit for
		// one scan. That chain is only interrupted at its first link, by the
		// media_file row surviving, so it is worth stating that the whole chain
		// really does hold.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		root := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Weiter.mp4",
			"Dark/Staffel 02/01 - Neu.mp4",
		)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, dark.ID)
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(seasonsBefore) != 2 || len(episodesBefore) != 3 {
			t.Fatalf("the first scan wrote %d seasons and %d episodes, want 2 and 3 — the rest of "+
				"this scenario is about what survives them", len(seasonsBefore), len(episodesBefore))
		}

		// A skipped subtree was a third cause of what #230 fixed for its other
		// two. reconcileSeries's own doc names maxSeriesFolderFiles and a
		// truncated walk as the causes that can leave a file present on the
		// mount, keeping its row, and never reaching ParseSeries; a subtree
		// skipped by #57 or #235 has the same shape — a season hidden behind
		// the skip drops out of the series-wide numbering carry-forward, so a
		// *visible* season's NumberingMode could be recomputed without the
		// neighbour whose highest episode number it keys on. That gap is #267,
		// closed by reconcileSeries taking scanRoot's skippedSet alongside
		// walkTruncated; see TestReconcileSeriesTruncatedAnchor in
		// series_internal_test.go for the case that proves it. #268 tracked a
		// related but separate consequence, now fixed too: a file below the
		// skip that holds an episode slot another file's new number wants
		// cannot move, so the shift stalls and writeEpisodes reports
		// ReasonEpisodeSlotHeld — not naming.ReasonDuplicateEpisode — for the
		// file it blocks; see
		// TestWriteEpisodesReportsExcludedFileNotDuplicate, this file's
		// sibling in series_internal_test.go, for the case that proves it.
		// This fixture deliberately holds neither shape: both seasons are
		// plainly season-relative and independent, so the assertions below
		// are about survival alone and
		// stay true regardless of either gap.
		closed := filepath.Join(root, "Dark", "Staffel 02")
		makeUnreadableDir(t, closed)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		if status.Report.Truncated {
			t.Error("Report.Truncated = true, want false")
		}
		checkCounts(t, status.Counts, counts{seen: 2, added: 0, updated: 0, removed: 0, unmatched: 1})

		if pairs := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); len(pairs) != 1 ||
			pairs[0] != "Dark/Staffel 02: "+scanner.ReasonSubtreeUnreadable {
			t.Errorf("the index holds the unmatched rows %v, want the one naming the season "+
				"folder that could not be read", pairs)
		}

		// The series itself, by identifier: a series deleted and rebuilt under
		// a new one would leave every client's bookmark pointing at nothing,
		// which a count alone would not catch.
		all := seriesUnder(t, db, roots[0].ID)
		if len(all) != 1 {
			t.Fatalf("the root holds %d series after the skipping scan, want 1", len(all))
		}
		if all[0].ID != dark.ID {
			t.Errorf("the series' ID = %q, want %q — the series was deleted and rebuilt rather "+
				"than left alone", all[0].ID, dark.ID)
		}

		// The season the walk could not read, specifically. Its episode kept
		// its media_file row, so the season is not empty, so the prune at the
		// end of reconcileSeries leaves it standing — the middle link of the
		// chain this scenario exists to check.
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != len(seasonsBefore) {
			t.Fatalf("the series holds %d seasons after the skipping scan, want %d — a season "+
				"whose folder could not be read still has its episodes, so the prune has nothing "+
				"to collect", len(seasons), len(seasonsBefore))
		}
		for i := range seasonsBefore {
			if seasons[i].ID != seasonsBefore[i].ID || seasons[i].Number != seasonsBefore[i].Number {
				t.Errorf("season %d is {%q, %d} after the skipping scan and was {%q, %d} before",
					i, seasons[i].ID, seasons[i].Number, seasonsBefore[i].ID, seasonsBefore[i].Number)
			}
			if seasons[i].NumberingMode != seasonsBefore[i].NumberingMode {
				t.Errorf("season %d is numbered %q after the skipping scan and was %q before — a "+
					"season nobody could read is not a season whose numbering changed",
					seasons[i].Number, seasons[i].NumberingMode, seasonsBefore[i].NumberingMode)
			}
		}

		// And the episodes, including the one behind the skip. Compared by
		// identifier and by the pair a client orders a season on, because an
		// episode re-minted at the same number is still a bookmark broken.
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != len(episodesBefore) {
			t.Fatalf("the series holds %d episodes after the skipping scan, want %d — the one "+
				"behind the unreadable folder plays from a media_file row the removal pass left "+
				"alone, and an episode cascades from that row",
				len(episodes), len(episodesBefore))
		}
		for i := range episodesBefore {
			if episodes[i].ID != episodesBefore[i].ID ||
				episodes[i].SeasonNumber != episodesBefore[i].SeasonNumber ||
				episodes[i].EpisodeNumber != episodesBefore[i].EpisodeNumber {
				t.Errorf("episode %d is {%q, S%02dE%02d} after the skipping scan and was "+
					"{%q, S%02dE%02d} before", i,
					episodes[i].ID, episodes[i].SeasonNumber, episodes[i].EpisodeNumber,
					episodesBefore[i].ID, episodesBefore[i].SeasonNumber, episodesBefore[i].EpisodeNumber)
			}
		}
	})

	t.Run("one unrelated skipped subtree does not excuse a root that lost its content some other way", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, that the error
		// names the library and allowEmptyRoot and carries no mount point,
		// Counts.FilesRemoved, the ID and RelativePath of both media_file rows
		// the run must not have deleted, the number of Movie rows under the
		// root, and the unmatched rows the refused run left behind.
		//
		// The most important scenario in this file, and the one every other
		// scenario about a skipped subtree would pass without. Scenario 14
		// establishes that a skip suppresses the empty-root refusal; this one
		// establishes the limit of that, and the gap between the two is a
		// whole library.
		//
		// The attack it drives is cheap and needs no credential beyond write
		// access to the share, which every device on the LAN has by design:
		//
		//   1. Plant a chain of empty directories deep enough to trip
		//      maxWalkDepth. It holds nothing, costs a few dozen mkdir calls,
		//      and produces exactly one entry in walkResult.skipped.
		//   2. Delete the real media folder outright — not renamed, not
		//      hidden, genuinely gone. The walk's account of the root is
		//      empty because there is truly nothing left to find there.
		//
		// A guard suppressed by walkResult.skipped merely being non-empty
		// would read step 1 as covering for step 2, run the removal pass, and
		// delete every media_file row under the root — cascading to every
		// movie or episode that played from one, and stranding every bit of
		// watch progress recorded against them. On an ordinary scan, with no
		// allowEmptyRoot anywhere near the request. Nothing about the skipped
		// chain says anything whatsoever about the rows it took down.
		//
		// Deletion rather than a dot-rename deliberately: scanRoot now
		// recognises a top-level folder renamed to a dot-prefix as exactly
		// that, provided the walk sees the dot-prefixed sibling — see the
		// scenario below this one. A genuine deletion leaves no such sibling
		// for the walk to find, so it stays exactly what it always was: the
		// one case this guard cannot resolve except by refusing, because
		// "the library was emptied" and "the library moved out from under me
		// some other way this run cannot name" produce the identical walk.
		t.Parallel()

		// The library as the household really has it: a folder of films below
		// the configured root, indexed by an ordinary scan.
		root := t.TempDir()
		writeMedia(t, root, deletedLibraryFolder+"/Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, deletedLibraryFolder+"/Metropolis (1927).mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		// Recording rather than discarding, because of the one precondition
		// this scenario cannot observe through the index: a refused root never
		// reaches ReplaceForLibrary, so the finding naming the over-deep chain
		// is never committed and nothing in the database says the walk skipped
		// anything at all. Without the log, a scan refused because it produced
		// no skip whatsoever would satisfy every assertion below — which is
		// precisely the old behaviour this scenario exists to distinguish from
		// the new one.
		s, recorder := recordingScanner(t, db, fake)

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		casablanca := mediaFileAt(t, db, roots[0].ID, deletedLibraryFolder+"/Casablanca (1942).mp4")
		metropolis := mediaFileAt(t, db, roots[0].ID, deletedLibraryFolder+"/Metropolis (1927).mp4")
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Fatalf("the first scan indexed %d films, want 2 — the rest of this scenario is "+
				"about whether the next scan deletes them", len(films))
		}

		// Step 1. Empty, unrelated, and nowhere near the films: nothing the
		// index holds lies below it, which is the whole point — it is a skip
		// that explains nothing.
		overDeepChain(t, root, "Tief")

		// Step 2. Gone — not moved, not hidden, not recoverable from anything
		// the walk could see. No dot-prefixed sibling is left behind for
		// scanRoot's rename check to find, so nothing here can tell this
		// apart from the ordinary case of a household deleting a folder it
		// no longer wants, which is what makes the guard's own conservatism
		// the only thing standing between this and the removal pass.
		removeDirUnder(t, root, deletedLibraryFolder)

		status := runScan(t, s, scanner.Request{})

		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q — a walk that found no files while the "+
				"index holds rows the walk's own skips do not account for must be refused, not "+
				"reconciled. One over-deep directory holding nothing says nothing about %q and %q, "+
				"and treating it as though it did deletes them both",
				status.State, status.Error, scanner.StateFailed,
				casablanca.RelativePath, metropolis.RelativePath)
		}
		// The sentence the household is shown is load-bearing: it is where an
		// operator whose habit was "run a full scan" finds out that the habit
		// no longer reaches this, and what does.
		if !strings.Contains(status.Error, "Filme") {
			t.Errorf("Status.Error = %q, want it to name the library %q", status.Error, "Filme")
		}
		if !strings.Contains(status.Error, "allowEmptyRoot") {
			t.Errorf("Status.Error = %q, want it to name allowEmptyRoot — the refusal is only "+
				"tolerable because it says how to override it for a root that really is empty",
				status.Error)
		}
		if strings.Contains(status.Error, root) || strings.Contains(status.Error, "/") {
			t.Errorf("Status.Error = %q, want no mount point in it: the contract serves this "+
				"string to clients", status.Error)
		}

		// The rows themselves, by identifier: this is the damage the refusal
		// exists to prevent, and a count alone would not catch rows deleted
		// and re-minted.
		for _, protected := range []library.MediaFile{casablanca, metropolis} {
			got, err := db.MediaFiles().Get(t.Context(), protected.ID)
			if err != nil {
				t.Errorf("MediaFiles().Get(%q) = %v, want the row for %q — the file is still on "+
					"the mount and the scan that could not see it must leave its row alone",
					protected.ID, err, protected.RelativePath)
				continue
			}
			if got.RelativePath != protected.RelativePath {
				t.Errorf("the protected row's RelativePath = %q, want %q",
					got.RelativePath, protected.RelativePath)
			}
		}
		// And the tiles that play from them, which is what the household would
		// actually notice going missing: the schema cascades from media_file,
		// so a row deleted here takes its film with it.
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("the root holds %d films after the refused scan, want 2 — deleting a "+
				"media_file row cascades to the film that played from it, and no later scan can "+
				"put back the progress recorded against it", len(films))
		}

		// Counts is the run's own account of the same claim. A refused root
		// contributes nothing to the run's totals, so every one of them is
		// zero — FilesRemoved most of all.
		checkCounts(t, status.Counts, counts{})

		// The refusal costs this run its report, including the finding naming
		// the over-deep chain: scanRoot returns before ReplaceForLibrary, so
		// the previous scan's report stands rather than being half-replaced.
		// That is a real trade and worth pinning rather than discovering — the
		// household is told the root looks empty, which is the more urgent of
		// the two things this scan learned, and the chain is still there to be
		// reported by whichever scan next completes.
		if rows := unmatchedFor(t, db, roots[0].ID); len(rows) != 0 {
			t.Errorf("the index holds the unmatched rows %v after the refused scan, want none — "+
				"the previous scan's report is left intact rather than half-replaced, and this "+
				"root's previous scan had nothing to report", unmatchedPairs(rows))
		}

		// The precondition, asserted last because it is what makes everything
		// above a claim about the new guard rather than about the old one.
		// The refusal has to have happened *despite* the walk having skipped a
		// subtree — a refusal reached with an empty walkResult.skipped would
		// prove only that the guard still fires when there is nothing to
		// suppress it, which was never in doubt. The aggregate skip warning is
		// the only trace the run left of it, since the refusal cost the report
		// that would otherwise have named the chain.
		var skipped bool
		for _, record := range recorder.warnings(t) {
			if record.Message == "one or more subtrees were skipped rather than walked in this scan" {
				skipped = true
			}
		}
		if !skipped {
			t.Error("the refused run logged no skipped subtree — the fixture is supposed to trip " +
				"the walk's depth bound, so the refusal above was reached with nothing to suppress " +
				"it and this scenario proved nothing about a skip excusing a missing library")
		}
	})

	t.Run("a top-level directory renamed to a dot-prefix keeps its rows while everything else reconciles", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen,
		// FilesAdded, FilesRemoved and Unmatched, the ID and RelativePath of
		// the renamed folder's surviving row, that the genuinely deleted
		// folder's row is gone, the one unmatched row's Path and Reason, and
		// the number of Movie rows left under the root.
		//
		// #238 itself: the positive case scenario 16 exists to be distinguished
		// from. A folder renamed to a dot-prefix produces the identical walk
		// scenario 16 refuses over — no file, no finding, no retained path
		// under its old name — but this time the walk also sees a dot-prefixed
		// sibling with that exact name, which is the one piece of evidence
		// scenario 16's fixture never has. That evidence is what turns a
		// refusal into a completed scan that leaves the renamed folder's rows
		// standing, and a genuinely deleted folder elsewhere in the very same
		// scan is still reaped normally — proof this is a precise exception,
		// not a blanket one.
		t.Parallel()

		root := t.TempDir()
		writeMedia(t, root, "Alien (1979)/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Other Title/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Vanished Title/Movie.mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		alien := mediaFileAt(t, db, roots[0].ID, "Alien (1979)/Movie.mp4")
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 3 {
			t.Fatalf("the first scan indexed %d films, want 3", len(films))
		}

		renameUnder(t, root, "Alien (1979)", ".Alien (1979)")
		removeDirUnder(t, root, "Vanished Title")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a renamed top-level directory is "+
				"protected, not a reason to refuse the scan", status.State, status.Error,
				scanner.StateCompleted)
		}

		// FilesSeen is 1: the walk finds Other Title's film alone. Alien's is
		// hidden behind its own dot-prefix and Vanished Title's is simply gone.
		// FilesAdded is 0 — Other Title was already indexed and is unchanged —
		// FilesRemoved is 1, Vanished Title's, proving the removal pass still
		// runs normally everywhere this new protection does not reach — and
		// Unmatched is 1: the protection is silent toward removeVanished but
		// not toward the report, which is what the assertion below checks.
		checkCounts(t, status.Counts, counts{seen: 1, added: 0, removed: 1, unmatched: 1})

		if len(status.Report.Unmatched) != 1 {
			t.Fatalf("Report.Unmatched has %d entries, want 1", len(status.Report.Unmatched))
		}
		if got, want := status.Report.Unmatched[0].Path, "Alien (1979)"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q — the entry names the protected "+
				"directory itself, not any file under it", got, want)
		}
		if got, want := status.Report.Unmatched[0].Reason, scanner.ReasonDirectoryRenamed; got != want {
			t.Errorf("Report.Unmatched[0].Reason = %q, want %q", got, want)
		}

		got, err := db.MediaFiles().Get(t.Context(), alien.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get(%q) = %v, want the row for %q — a directory the walk "+
				"finds renamed to its own dot-prefix must not be read as one that lost its files",
				alien.ID, err, alien.RelativePath)
		} else if got.RelativePath != alien.RelativePath {
			t.Errorf("the protected row's RelativePath = %q, want %q — it is left exactly as it "+
				"was, not rewritten to the name on disk now", got.RelativePath, alien.RelativePath)
		}

		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("the root holds %d films after the scan, want 2 — Alien's and Other "+
				"Title's survive, Vanished Title's is reaped with the rest of the removal pass",
				len(films))
		}
	})

	t.Run("a series root's whole series folder keeps its seasons and episodes across a dot-rename", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.FilesSeen, FilesRemoved
		// and Unmatched, the one unmatched row's Path and Reason, the number
		// of Series rows and the ID of the surviving one, and the Number of
		// both surviving Season rows.
		//
		// The series-root variant of the scenario above: a series folder is a
		// top-level directory too, so the same protection reaches it, and the
		// same three-table cascade scenario 15 traces for an unreadable season
		// applies here for a renamed series — episode, then season, then
		// series itself, each surviving only because the one below it did.
		t.Parallel()

		root := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 02/01 - Neu.mp4",
		)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, dark.ID)
		if len(seasonsBefore) != 2 {
			t.Fatalf("the first scan wrote %d seasons, want 2", len(seasonsBefore))
		}

		renameUnder(t, root, "Dark", ".Dark")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 0, removed: 0, unmatched: 1})

		if len(status.Report.Unmatched) != 1 {
			t.Fatalf("Report.Unmatched has %d entries, want 1", len(status.Report.Unmatched))
		}
		if got, want := status.Report.Unmatched[0].Path, "Dark"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q", got, want)
		}
		if got, want := status.Report.Unmatched[0].Reason, scanner.ReasonDirectoryRenamed; got != want {
			t.Errorf("Report.Unmatched[0].Reason = %q, want %q", got, want)
		}

		all := seriesUnder(t, db, roots[0].ID)
		if len(all) != 1 || all[0].ID != dark.ID {
			t.Fatalf("the root holds series %v after the scan, want just {%q} — a renamed series "+
				"folder must not be deleted and rebuilt under a new identifier", all, dark.ID)
		}
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != len(seasonsBefore) {
			t.Errorf("the series holds %d seasons after the scan, want %d — both keep the "+
				"episodes that keep their media_file rows, so the prune has nothing to collect",
				len(seasons), len(seasonsBefore))
		}
	})

	t.Run("a season folder renamed to a dot-prefix keeps its rows while the rest of its series reconciles", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.FilesSeen, FilesRemoved
		// and Unmatched, the one unmatched row's Path and Reason, the ID and
		// RelativePath of the renamed season's surviving row, and the
		// number of Season rows left.
		//
		// The nested case scenario 18 does not reach: a season folder is not
		// one of a library root's own direct children. Unlike scenario 18,
		// where the whole series is renamed and the match is only found by
		// climbing past the season below it, this one matches at the
		// renamed season's own level directly — its series, Dark, is active
		// throughout because Staffel 02 is still there under its own name.
		t.Parallel()

		root := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 02/01 - Neu.mp4",
			"Dark/Staffel 03/01 - Ende.mp4",
		)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, dark.ID)
		if len(seasonsBefore) != 3 {
			t.Fatalf("the first scan wrote %d seasons, want 3", len(seasonsBefore))
		}
		staffel01 := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/01 - Anfang.mp4")

		renameUnder(t, root, "Dark/Staffel 01", "Dark/.Staffel 01")
		removeDirUnder(t, root, "Dark/Staffel 03")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a renamed season is protected, not a "+
				"reason to refuse the scan", status.State, status.Error, scanner.StateCompleted)
		}

		// FilesSeen is 1: only Staffel 02's episode is walked. Staffel 01's
		// is hidden behind its own dot-prefix and Staffel 03's is simply
		// gone. FilesRemoved is 1 — Staffel 03's episode — proving the
		// removal pass still runs normally one level below where this
		// protection reaches, and Unmatched is 1 for the same reason
		// scenarios 17 and 18 report one: the protection names itself in
		// the report even though it is silent toward removeVanished.
		checkCounts(t, status.Counts, counts{seen: 1, removed: 1, unmatched: 1})

		if len(status.Report.Unmatched) != 1 {
			t.Fatalf("Report.Unmatched has %d entries, want 1", len(status.Report.Unmatched))
		}
		if got, want := status.Report.Unmatched[0].Path, "Dark/Staffel 01"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q — the entry names the renamed "+
				"season, not the series above it or the episode inside it", got, want)
		}
		if got, want := status.Report.Unmatched[0].Reason, scanner.ReasonDirectoryRenamed; got != want {
			t.Errorf("Report.Unmatched[0].Reason = %q, want %q", got, want)
		}

		got, err := db.MediaFiles().Get(t.Context(), staffel01.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get(%q) = %v, want the row for %q — a season the walk finds "+
				"renamed to its own dot-prefix must not be read as one that lost its files",
				staffel01.ID, err, staffel01.RelativePath)
		} else if got.RelativePath != staffel01.RelativePath {
			t.Errorf("the protected row's RelativePath = %q, want %q", got.RelativePath,
				staffel01.RelativePath)
		}

		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 2 {
			t.Errorf("the series holds %d seasons after the scan, want 2 — Staffel 01's and "+
				"Staffel 02's survive, Staffel 03's is pruned with its last episode gone",
				len(seasons))
		}
	})

	t.Run("a rename to an unrelated dot-name is not protected", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.FilesRemoved, and the
		// number of Movie rows left.
		//
		// Locks in the accepted gap doc.go now states: the evidence is an
		// exact match on the missing folder's own name, not any dot-prefixed
		// sibling appearing nearby. A folder renamed to something that no
		// longer carries its original name is reaped exactly as if it had
		// been deleted outright.
		t.Parallel()

		root := t.TempDir()
		writeMedia(t, root, "Alien (1979)/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Other Title/Movie.mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}

		renameUnder(t, root, "Alien (1979)", ".disabled")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, removed: 1})

		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 {
			t.Errorf("the root holds %d films after the scan, want 1 — a dot-name that does not "+
				"match the missing folder's own name gives it no protection", len(films))
		}
	})

	t.Run("a stray dot-sibling does not protect a file deleted from a folder that still has content", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.FilesSeen, FilesRemoved
		// and Unmatched, that the deleted episode's row is gone, the ID of
		// the surviving episode's row, and the Number of the one surviving
		// Season.
		//
		// Not a rename: ".Staffel 01" is present from the very first scan,
		// alongside "Staffel 01" itself — a sync tool's stray, or leftover
		// from some earlier state of the share, not evidence of anything
		// moving. What is under test is scanRoot's activeDirs, the half of
		// the mechanism scenarios 17 through 19 never falsify: every one of
		// them deletes or renames a directory that ends up producing no
		// live path at all, so a build with activeDirs removed entirely —
		// treating every ancestor as inactive — would still pass all four.
		// Here "Staffel 01" keeps one live episode throughout, which is
		// exactly the case activeDirs exists to recognise: a directory that
		// plainly still has content under its own name is never a rename
		// candidate, dot-sibling or not, so the file actually deleted from
		// inside it is reaped like any other.
		t.Parallel()

		root := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Weiter.mp4",
		)
		if err := os.MkdirAll(filepath.Join(root, "Dark", ".Staffel 01"), 0o755); err != nil {
			t.Fatalf("creating the stray dot-sibling: %v", err)
		}

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		kept := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/01 - Anfang.mp4")

		removeUnder(t, root, "Dark/Staffel 01/02 - Weiter.mp4")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, removed: 1, unmatched: 0})

		got, err := db.MediaFiles().Get(t.Context(), kept.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get(%q) = %v, want the surviving episode's row — a stray "+
				"dot-sibling must not pin a folder that still has live content", kept.ID, err)
		} else if got.RelativePath != kept.RelativePath {
			t.Errorf("the surviving row's RelativePath = %q, want %q", got.RelativePath,
				kept.RelativePath)
		}

		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 || seasons[0].Number != 1 {
			t.Errorf("the series holds seasons %v after the scan, want just season 1 — the "+
				"deleted episode's own season row is unaffected by the stray dot-sibling",
				seasons)
		}
	})

	t.Run("two directories renamed in one scan are each reported once, in path order", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.FilesSeen, FilesRemoved
		// and Unmatched, both unmatched rows' Path and Reason in report
		// order, that both protected rows survive, and the number of Movie
		// rows left.
		//
		// Every one of scenarios 17 through 21 protects exactly one
		// directory, so none of them can tell a report that names each
		// protected directory once apart from one that collapses several
		// into one entry, drops all but the first, or writes them in
		// whatever order a map's iteration happened to produce this run.
		// dedupeFindings' own sort is what pins the order asserted below;
		// this scenario is what puts more than one rename finding in front
		// of it to sort.
		t.Parallel()

		root := t.TempDir()
		writeMedia(t, root, "Alien (1979)/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Blade Runner (1982)/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Other Title/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Lose Datei.mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := scannerFrom(t, scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(),
		})

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 4 {
			t.Fatalf("the first scan indexed %d films, want 4", len(films))
		}
		alien := mediaFileAt(t, db, roots[0].ID, "Alien (1979)/Movie.mp4")
		bladeRunner := mediaFileAt(t, db, roots[0].ID, "Blade Runner (1982)/Movie.mp4")

		renameUnder(t, root, "Alien (1979)", ".Alien (1979)")
		renameUnder(t, root, "Blade Runner (1982)", ".Blade Runner (1982)")
		removeUnder(t, root, "Lose Datei.mp4")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}

		// FilesSeen is 1: Other Title's film alone, since both renamed
		// directories are hidden and the bare top-level file is simply
		// gone. FilesRemoved is 1 for that bare file — exercised here with
		// the rename mechanism actually enabled (hiddenDirs non-empty),
		// which no scenario that removes a bare top-level file otherwise
		// does. Unmatched is 2, one entry per protected directory, not per
		// row underneath either of them.
		checkCounts(t, status.Counts, counts{seen: 1, removed: 1, unmatched: 2})

		if len(status.Report.Unmatched) != 2 {
			t.Fatalf("Report.Unmatched has %d entries, want 2", len(status.Report.Unmatched))
		}
		wantPaths := []string{"Alien (1979)", "Blade Runner (1982)"}
		for i, want := range wantPaths {
			if got := status.Report.Unmatched[i].Path; got != want {
				t.Errorf("Report.Unmatched[%d].Path = %q, want %q", i, got, want)
			}
			if got := status.Report.Unmatched[i].Reason; got != scanner.ReasonDirectoryRenamed {
				t.Errorf("Report.Unmatched[%d].Reason = %q, want %q", i, got, scanner.ReasonDirectoryRenamed)
			}
		}

		for _, row := range []library.MediaFile{alien, bladeRunner} {
			got, err := db.MediaFiles().Get(t.Context(), row.ID)
			if err != nil {
				t.Errorf("MediaFiles().Get(%q) = %v, want the row for %q", row.ID, err, row.RelativePath)
			} else if got.RelativePath != row.RelativePath {
				t.Errorf("the protected row's RelativePath = %q, want %q", got.RelativePath, row.RelativePath)
			}
		}

		if films := moviesUnder(t, db, roots[0].ID); len(films) != 3 {
			t.Errorf("the root holds %d films after the scan, want 3 — both renamed titles "+
				"survive, the deleted bare file's does not", len(films))
		}
	})

	t.Run("a subtree already skipped as unreadable is not also reported as renamed", func(t *testing.T) {
		// Attributes checked: Status.State, Counts.Unmatched, the one
		// unmatched row's Path and Reason, that no aggregate dot-rename
		// WARN was logged even though the aggregate skip WARN was, and
		// Counts.FilesRemoved.
		//
		// Not a rename: "Staffel 01" loses its read bit, and a dot-prefixed
		// sibling with its exact name happens to sit beside it the whole
		// time — a coincidence a real share can produce (a sync tool's own
		// staging copy, alongside a permission slip on the real folder),
		// not evidence of anything moving. What is under test is the
		// underSkippedSubtree check in scanRoot's rename loop: without it,
		// an unreadable-but-coincidentally-dot-shadowed directory would be
		// double-counted into renamedDirs and its aggregate WARN. This
		// fixture's own path happens to be an exact skippedSet member, the
		// same case a bare skippedSet[path] lookup already caught, so
		// dedupeFindings' first-wins rule keeps the report itself correct
		// either way here — walked.findings' own ReasonSubtreeUnreadable
		// entry wins the collision. The WARN is the only place the check's
		// absence would show for this exact fixture; a shallower skipped
		// ancestor with a deeper mismatched row would also lose a report
		// entry to the same collision, but reproducing that needs the
		// mid-read partial-batch case walkResult.skipped documents, which
		// is integration-harness territory this file already puts out of
		// scope.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		root := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 02/01 - Neu.mp4",
		)
		if err := os.MkdirAll(filepath.Join(root, "Dark", ".Staffel 01"), 0o755); err != nil {
			t.Fatalf("creating the coincidental dot-sibling: %v", err)
		}
		makeUnreadableDir(t, filepath.Join(root, "Dark", "Staffel 01"))

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		// Seeded directly rather than by an earlier scan: nothing behind an
		// unreadable directory can be indexed by any scan, this one
		// included, so an earlier row is the only way this fixture gets
		// one — the same reason the two-skipped-subtrees scenario above
		// seeds its rows this way too.
		seedIndexedRow(t, db, roots[0].ID, "Dark/Staffel 01/01 - Anfang.mp4")
		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error,
				scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, added: 1, removed: 0, unmatched: 1})

		if len(status.Report.Unmatched) != 1 {
			t.Fatalf("Report.Unmatched has %d entries, want 1", len(status.Report.Unmatched))
		}
		if got, want := status.Report.Unmatched[0].Path, "Dark/Staffel 01"; got != want {
			t.Errorf("Report.Unmatched[0].Path = %q, want %q", got, want)
		}
		if got, want := status.Report.Unmatched[0].Reason, scanner.ReasonSubtreeUnreadable; got != want {
			t.Errorf("Report.Unmatched[0].Reason = %q, want %q — an unreadable directory keeps "+
				"its own reason even when a dot-sibling happens to sit beside it", got, want)
		}

		warnings := recorder.warnings(t)
		var sawSkip, sawRename bool
		for _, w := range warnings {
			switch w.Message {
			case "one or more subtrees were skipped rather than walked in this scan":
				sawSkip = true
			case "one or more directories were protected as dot-renamed rather than reconciled as removed":
				sawRename = true
			}
		}
		if !sawSkip {
			t.Error("no warning logged for the skipped subtree — the fixture is supposed to " +
				"trip it, so the rest of this scenario proves nothing about a spurious rename " +
				"warning being absent")
		}
		if sawRename {
			t.Error("a dot-rename warning was logged for a directory that was only ever " +
				"unreadable — the skippedSet check that keeps renamedDirs to this mechanism's " +
				"own protections did not hold")
		}
	})

	t.Run("a flood of skipped subtrees that spends the pruned-byte sub-budget skips removal for the rest of the root too, and says so", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen,
		// FilesAdded, FilesUpdated, FilesRemoved and Unmatched, the
		// RelativePath of three previously-indexed rows this run must leave
		// standing — one genuinely deleted at the top level, one under a flood
		// child the sub-budget never protected, one still on disk — the number
		// of unmatched rows carrying ReasonPruneBudgetExhausted and the Path
		// the one of them carries, and that the pruned-budget WARN was logged.
		//
		// #283's own end-to-end claim, and it reverses what this scenario
		// asserted for #239. #239 established that spending the separate
		// pruned-byte sub-budget must not truncate the walk, and this scenario
		// then went one step too far with it: it pinned an unrelated
		// previously-indexed row as *removed*, which reads the walk as a
		// complete account of a root it is not one of. Once chargePruned's
		// budget has run out, the tipping subtree and everything pruned past it
		// are gone from walkResult.skipped, so nothing downstream can tell a
		// row that genuinely left the mount from one still sitting under a
		// prune the walk never recorded — and removeVanished would delete the
		// second kind, stranding its title and the progress recorded against
		// it. #283's fix is the coarse answer a truncated walk already gets:
		// removal is skipped for the whole root, and one pathless
		// ReasonPruneBudgetExhausted entry tells the household why nothing was
		// removed. What survives from #239 is everything else — the run
		// completes, the walk is not truncated, the two films on disk are
		// indexed and probed normally.
		//
		// Report.Truncated is deliberately not checked here: this fixture's
		// tens of thousands of findings run straight past maxReportUnmatched
		// on their own, which sets that flag for a reason that has nothing to
		// do with this scenario — Counts.Unmatched, unaffected by that cap,
		// is where the true total belongs, and it is checked below instead.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		root := t.TempDir()
		writeMedia(t, root, "Casablanca (1942).mp4", defaultFiller)
		writeMedia(t, root, "Metropolis (1927).mp4", defaultFiller)
		flood := skipFloodChain(t, root, "Tief")

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// The row that carries the whole-root half of the claim. It sits at
		// the top level of the root, where no skipped prefix can ever cover
		// it, and the file behind it really is gone — so it is exactly the row
		// a scan that still ran its removal pass would delete. Surviving is
		// therefore only explicable by the pass not running at all, which is
		// what makes this assertion falsifiable rather than a restatement of
		// the prefix protection scenarios 10 and 11 already cover.
		vanished := seedIndexedRow(t, db, roots[0].ID, "Vanished (1999).mp4")
		// The row #283 was filed for, and the concrete shape of what the
		// whole-root skip buys: it sits under one of the flood's own children,
		// named past the count the sub-budget could protect, so no entry in
		// walkResult.skipped stands for it and the walk has no idea whether
		// what is under there is still on the mount. Which children the walk
		// actually protected is whatever order the filesystem handed them back
		// in rather than the order they were created, so a single index past
		// the count is a demonstration and not a proof on its own — the
		// vanished row above is what proves removal was skipped wholesale, and
		// this is what shows what that protects.
		unprotected := seedIndexedRow(t, db, roots[0].ID,
			flood.childPath(t, flood.protected+500)+"/Verschollen (1963).mp4")
		// And the row that must survive for the ordinary reason: an unchanged
		// film an earlier scan already indexed, which this run confirms is
		// still there.
		survivor := seedIndexedRow(t, db, roots[0].ID, "Metropolis (1927).mp4")

		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a flood of skipped subtrees spends only "+
				"its own sub-budget, never the whole-root one, so the run must complete rather "+
				"than fail", status.State, status.Error, scanner.StateCompleted)
		}

		// removed is 0 where it used to be 1, and unmatched carries one entry
		// more than the flood's own findings: the pathless
		// ReasonPruneBudgetExhausted entry that stands for the removal pass
		// this run declined to run. Everything else is what #239 already
		// pinned — the two films on disk are seen, one added and one updated.
		checkCounts(t, status.Counts, counts{
			seen: 2, added: 1, updated: 1, removed: 0, unmatched: flood.protected + 1,
		})

		for _, kept := range []struct {
			what string
			row  library.MediaFile
		}{
			{"a film genuinely deleted at the top level of the root", vanished},
			{"a row under a flood child the sub-budget never protected", unprotected},
			{"a film still sitting on disk", survivor},
		} {
			got, err := db.MediaFiles().Get(t.Context(), kept.row.ID)
			if err != nil {
				t.Errorf("MediaFiles().Get(%q) = %v, want the row for %s to survive — a scan whose "+
					"pruned-byte sub-budget ran out cannot tell which subtrees it pruned without "+
					"recording, so it removes nothing from that root at all",
					kept.row.ID, err, kept.what)
				continue
			}
			if got.RelativePath != kept.row.RelativePath {
				t.Errorf("the surviving row for %s has RelativePath %q, want %q",
					kept.what, got.RelativePath, kept.row.RelativePath)
			}
		}

		// Read from the index rather than from Status.Report: the report's own
		// list stops at maxReportUnmatched entries long before this fixture's
		// findings run out, and what is being counted here is the run's whole
		// account of the root. Exactly one, because the entry stands for the
		// root's removal pass rather than for any of the subtrees that spent
		// the budget — one per skipped child would be tens of thousands of
		// copies of the same sentence.
		var pruneRows []library.UnmatchedFile
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			if row.Reason == scanner.ReasonPruneBudgetExhausted {
				pruneRows = append(pruneRows, row)
			}
		}
		if len(pruneRows) != 1 {
			t.Fatalf("the report carries %d entries reading %q, want exactly 1 — this is the only "+
				"place a household is told why nothing was removed from this root",
				len(pruneRows), scanner.ReasonPruneBudgetExhausted)
		}
		if pruneRows[0].Path != "" {
			t.Errorf("the pruned-budget entry names the path %q, want none — no single file or "+
				"subtree is responsible for it, the same convention ReasonWalkTruncated follows",
				pruneRows[0].Path)
		}

		var sawPrunedBudget bool
		for _, w := range recorder.warnings(t) {
			if w.Message == "a library root pruned more subtrees than this scan will individually protect" {
				sawPrunedBudget = true
			}
		}
		if !sawPrunedBudget {
			t.Error("no warning logged for the pruned-byte sub-budget — the fixture is supposed " +
				"to spend it, and a run that never did would leave every row above standing for " +
				"the ordinary reason, proving nothing about what happens once it does")
		}
	})

	t.Run("a dot-rename and a genuine deletion both survive a spent pruned-byte budget without either being misattributed by the other's evidence", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Counts.FilesSeen
		// and Unmatched, that the renamed directory's row and the genuinely
		// deleted directory's row both survive untouched, that neither of
		// them — nor anything else — earns a ReasonDirectoryRenamed entry,
		// the number of unmatched rows reading ReasonPruneBudgetExhausted,
		// and that the pruned-budget WARN fired while the dot-rename WARN
		// did not.
		//
		// #284(a) and (b). scanRoot's dot-rename pass and its removeVanished
		// call are gated on the identical !walked.prunedIncomplete condition
		// (reconcile.go), so once chargePruned's budget is spent the two are
		// skipped together, wholesale, never per directory. This fixture
		// holds one directory that really was renamed to its own
		// dot-prefix — the walk saw the evidence, only to lose it to the
		// same flood scenario 24 already spends the budget with — and one
		// that really was deleted, with an unrelated dot-prefixed directory
		// sitting elsewhere in the root, naming neither the renamed
		// directory nor the deleted one. A build that consulted
		// walkResult.hiddenDirs per directory instead of gating the whole
		// pass on the flag could get either wrong: crediting the rename
		// because its own evidence happened to survive the flood, or
		// crediting the deletion because reconcile.go's climb in the rename
		// loop matched it against the unrelated dot-sibling by mistake —
		// reopening #238 through the pruned budget rather than through the
		// original unconditional-deletion bug it was filed for. What
		// actually happens is coarser and safer than either: both rows are
		// left standing by the whole-root skip, and the report says only
		// that the removal pass did not run — never that either directory
		// was recognised as a rename.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		root := t.TempDir()
		writeMedia(t, root, "Alien (1979)/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Vanished Title/Movie.mp4", defaultFiller)
		writeMedia(t, root, "Other Title/Movie.mp4", defaultFiller)

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s, recorder := recordingScanner(t, db, fake)

		if first := runScan(t, s, scanner.Request{}); first.State != scanner.StateCompleted {
			t.Fatalf("the first Status.State = %q (%s), want %q", first.State, first.Error,
				scanner.StateCompleted)
		}
		alien := mediaFileAt(t, db, roots[0].ID, "Alien (1979)/Movie.mp4")
		vanished := mediaFileAt(t, db, roots[0].ID, "Vanished Title/Movie.mp4")
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 3 {
			t.Fatalf("the first scan indexed %d films, want 3", len(films))
		}

		// Real evidence for a real rename.
		renameUnder(t, root, "Alien (1979)", ".Alien (1979)")
		// A real deletion, with no dot-sibling of its own anywhere in the root.
		removeDirUnder(t, root, "Vanished Title")
		// The coincidence #284(b) is about: a dot-prefixed directory sitting in
		// the same root as both, naming neither of them — the same kind of
		// artefact a macOS client leaves behind on an ordinary share.
		if err := os.MkdirAll(filepath.Join(root, ".Spotlight-V100"), 0o755); err != nil {
			t.Fatalf("creating the unrelated dot-sibling: %v", err)
		}

		// Spends the walk's pruned-byte sub-budget, which is what puts every
		// directory above beyond the dot-rename pass's own reach.
		flood := skipFloodChain(t, root, "Tief")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a walk that still sees Other Title's film "+
				"and only overspends the pruned-byte sub-budget must complete, not fail",
				status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, unmatched: flood.protected + 1})

		var pruneRows, renameRows int
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			switch row.Reason {
			case scanner.ReasonPruneBudgetExhausted:
				pruneRows++
			case scanner.ReasonDirectoryRenamed:
				renameRows++
			}
		}
		if pruneRows != 1 {
			t.Fatalf("the index holds %d rows reading %q, want exactly 1", pruneRows,
				scanner.ReasonPruneBudgetExhausted)
		}
		if renameRows != 0 {
			t.Errorf("the index holds %d rows reading %q, want none — the dot-rename pass is "+
				"skipped wholesale once the pruned-byte budget is spent, not run selectively per "+
				"directory, so not even the directory that really was renamed earns this reason "+
				"this run", renameRows, scanner.ReasonDirectoryRenamed)
		}

		for _, kept := range []struct {
			what string
			row  library.MediaFile
		}{
			{"the directory that was really renamed to its own dot-prefix", alien},
			{"the directory that was really deleted, beside an unrelated dot-sibling elsewhere", vanished},
		} {
			got, err := db.MediaFiles().Get(t.Context(), kept.row.ID)
			if err != nil {
				t.Errorf("MediaFiles().Get(%q) = %v, want the row for %s to survive — a scan whose "+
					"pruned-byte budget ran out removes nothing from this root at all",
					kept.row.ID, err, kept.what)
				continue
			}
			if got.RelativePath != kept.row.RelativePath {
				t.Errorf("the surviving row for %s has RelativePath %q, want %q",
					kept.what, got.RelativePath, kept.row.RelativePath)
			}
		}

		var sawPrunedBudget, sawRename bool
		for _, w := range recorder.warnings(t) {
			switch w.Message {
			case "a library root pruned more subtrees than this scan will individually protect":
				sawPrunedBudget = true
			case "one or more directories were protected as dot-renamed rather than reconciled as removed":
				sawRename = true
			}
		}
		if !sawPrunedBudget {
			t.Error("no warning logged for the pruned-byte sub-budget — the fixture is supposed " +
				"to spend it, and the rest of this scenario proves nothing about the dot-rename " +
				"pass being skipped along with it otherwise")
		}
		if sawRename {
			t.Error("a dot-rename warning was logged even though the pruned-byte budget was " +
				"spent — reconcile.go's own !walked.prunedIncomplete gate did not hold")
		}
	})

	t.Run("a skip-flood that only spends the pruned-byte sub-budget still reaches errRootEmptied", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, that it names the
		// library and allowEmptyRoot while carrying no mount point, Counts (all
		// zero), the ID and RelativePath of the one row the refused run must
		// not have touched, and that the pruned-budget WARN was logged.
		//
		// #284(c). Before #239 split the walk's one whole-root budget into
		// maxWalkedBytes and the separate maxPrunedBytes sub-budget, a flood
		// large enough to spend either of them set walkResult.truncated — and
		// scanRoot's empty-root guard is gated on !walked.truncated, so a
		// truncated walk never reached the emptyRootRisk check this scenario is
		// about. A flood that spends only the new sub-budget leaves
		// walked.truncated false (see reconcile.go's own comment on why
		// walked.prunedIncomplete is deliberately not a fourth gate on this
		// same guard), so it reaches that check for the first time: an
		// undocumented StateCompleted -> StateFailed change neither scenario 14
		// nor scenario 16 covers, since neither one's fixture ever spends this
		// sub-budget rather than the whole-root one.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		root := t.TempDir()
		// Nowhere near the flood, deliberately: which of the flood's own
		// children the sub-budget actually protects is whatever order the
		// filesystem hands them back in, not the order they were created
		// (skipFloodTree.childPath's own doc), so a row seeded under one of
		// them would only demonstrate this guard, never prove it reaches this
		// check on every run. A bare top-level path the walk will never find
		// on disk at all is what scenario 16's own deletedLibraryFolder rests
		// on for the identical reason, and what this scenario needs here:
		// no skipped prefix the flood produces is ever a top-level filename,
		// so underSkippedSubtree can never protect it regardless of order.
		skipFloodChain(t, root, "Tief")

		db := openIndex(t)
		fake := newFFprobe(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		// Seeded directly rather than by an earlier scan: the point is a row
		// the walk will not confirm one way or the other, which a real scan
		// of this root — nothing on it plays — could never produce itself.
		vanished := seedIndexedRow(t, db, roots[0].ID, "Verschollen (1963).mp4")

		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q — a walk that saw no indexed file at all, "+
				"while the flood it also saw only spent the pruned-byte sub-budget rather than "+
				"truncating, must be refused the same as any other root the walk cannot vouch for "+
				"as truly empty",
				status.State, status.Error, scanner.StateFailed)
		}
		if !strings.Contains(status.Error, "Filme") {
			t.Errorf("Status.Error = %q, want it to name the library %q", status.Error, "Filme")
		}
		if !strings.Contains(status.Error, "allowEmptyRoot") {
			t.Errorf("Status.Error = %q, want it to name allowEmptyRoot — the refusal is only "+
				"tolerable because it says how to override it for a root that really is empty",
				status.Error)
		}
		if strings.Contains(status.Error, root) || strings.Contains(status.Error, "/") {
			t.Errorf("Status.Error = %q, want no mount point in it: the contract serves this "+
				"string to clients", status.Error)
		}

		checkCounts(t, status.Counts, counts{})

		// A refused root is left exactly as it was — the row is still there and
		// still unmarked, which since #98 is the half a bare Get no longer
		// covers.
		if got := liveFileID(t, db, vanished.ID); got.RelativePath != vanished.RelativePath {
			t.Errorf("the row's RelativePath = %q, want %q", got.RelativePath, vanished.RelativePath)
		}

		var sawPrunedBudget bool
		for _, w := range recorder.warnings(t) {
			if w.Message == "a library root pruned more subtrees than this scan will individually protect" {
				sawPrunedBudget = true
			}
		}
		if !sawPrunedBudget {
			t.Error("no warning logged for the pruned-byte sub-budget — the fixture is supposed " +
				"to spend it, and a refusal reached without spending it would prove only that the " +
				"guard still fires for an ordinary empty root")
		}
	})
}

// deletedLibraryFolder is the media folder of the fixture below, deleted
// outright rather than moved, hidden or otherwise recoverable from the walk's
// own account of the root.
const deletedLibraryFolder = "Kino"

// walkDepthCap restates scanner.maxWalkDepth, which is unexported.
//
// Written out here for the reason scenario 9's walkCap is: the two have to
// agree, and a test that read the constant could not notice them drifting
// apart. A change to the bound fails overDeepChain's own guard below rather
// than silently building a chain the walk descends into happily.
const walkDepthCap = 64

// overDeepChain writes a chain of directories below top that reaches one level
// past the walk's depth bound, and returns the relative path of the one
// directory the walk will refuse to open.
//
// A directory's depth is one for the library root plus one per segment of its
// relative path, so the first directory whose relative path holds walkDepthCap
// segments is the first the walk will not descend into. Everything above it is
// walked normally, which is what lets a scenario put an over-deep subtree in a
// root that is otherwise an ordinary library.
func overDeepChain(t *testing.T, root, top string) string {
	t.Helper()

	segments := []string{top}
	for len(segments) < walkDepthCap {
		segments = append(segments, fmt.Sprintf("d%02d", len(segments)))
	}
	relPath := strings.Join(segments, "/")
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(relPath)), 0o755); err != nil {
		t.Fatalf("creating the over-deep chain below %q: %v", top, err)
	}
	return relPath
}

// maxPrunedBytesRestated restates scanner.maxPrunedBytes, which is
// unexported. Written out here for the reason walkDepthCap is: this scenario
// needs to spend it deliberately, and a test that read the constant back out
// of the package could not notice the two drifting apart.
const maxPrunedBytesRestated = 64 << 20

// maxWalkedFilesRestated restates scanner.maxWalkedFiles, for the same
// reason maxPrunedBytesRestated does — this fixture must stay comfortably
// under it, or the entry-count bound would stop the walk before the
// pruned-byte sub-budget ever ran out.
const maxWalkedFilesRestated = 200_000

// skipFloodPathMax is the longest absolute path skipFloodChain will risk
// writing, held well inside the 1,024 bytes of the strictest platform the
// server is built for — the same bound walk_internal_test.go's own skipFlood
// fixture holds itself to, and for the same reason.
const skipFloodPathMax = 1_000

// skipFloodTree is the fixture skipFloodChain built, in the terms a scenario
// needs to reason about it: how many of the flood's children the sub-budget
// protected, and enough of the layout to name any one of them by relative
// path.
type skipFloodTree struct {
	// relChain is the relative path, slash-separated, of the deepest directory
	// the walk will still open — the one every flood child sits directly
	// inside.
	relChain string
	// nameLen is how many bytes each flood child's name is padded to, which is
	// what makes every one of them cost the sub-budget the same.
	nameLen int
	// children is how many were created, always more than protected.
	children int
	// protected is how many of them fit inside scanner.maxPrunedBytes. A
	// finding is only ever raised for a subtree the walk can also protect (see
	// skipSubtree's own doc), so this — not children — is how many
	// ReasonSubtreeTooDeep findings the walk will report.
	protected int
}

// childPath names the nth flood child as a relative path below the library
// root, which is the form the index stores and the walk's own skipped set
// holds.
//
// Named rather than created here: every child already exists on disk, and what
// a scenario needs from this is a path to seed an indexed row under. n past
// protected is a child the sub-budget did not stretch to — with the caveat
// that the walk charges children in whatever order the filesystem hands them
// back, not the order they were created in, so "past protected" is a
// demonstration of the shape rather than a guarantee about that one child.
func (f skipFloodTree) childPath(t *testing.T, n int) string {
	t.Helper()

	if n < 0 || n >= f.children {
		t.Fatalf("the fixture holds children 0 to %d and was asked for %d — a path to a child "+
			"that was never created is a row the walk never pruned anything for", f.children-1, n)
	}
	return f.relChain + "/" + fmt.Sprintf("%0*d", f.nameLen, n)
}

// skipFloodChain writes a chain of walkDepthCap-1 directories below top — the
// deepest the walk will still open — and then floods it with enough children
// one level too deep to open that their relative paths alone spend well past
// scanner.maxPrunedBytes, without coming close to scanner.maxWalkedFiles.
//
// Every segment of the chain and every child's own name is padded to the
// same length, so that every child costs the same against the sub-budget —
// walk_internal_test.go's own skipFlood fixture uses the identical
// arrangement, and for the same reason: which child the walk happens to
// charge last is the filesystem's business, not this scenario's, and a
// fixture spent several times over rather than built to the exact boundary
// does not need to know.
func skipFloodChain(t *testing.T, root, top string) skipFloodTree {
	t.Helper()

	// A directory's depth is one for the library root plus one per segment of
	// its relative path (overDeepChain's own comment), and the walk still
	// opens a directory at depth walkDepthCap but refuses one at
	// walkDepthCap+1. So the chain below stops one segment short of
	// overDeepChain's own boundary — walkDepthCap-1 segments, depth
	// walkDepthCap — which is the deepest directory the walk still opens;
	// every child created inside it sits at depth walkDepthCap+1 and is what
	// gets skipped.
	nameLen := (skipFloodPathMax - len(root) - 1 - (walkDepthCap - 1)) / walkDepthCap
	if nameLen < 4 {
		t.Skipf("this scenario needs paths of %d segments inside %d bytes, and the temporary "+
			"directory %q already spends %d of them — there is no room left to build the fixture in",
			walkDepthCap, skipFloodPathMax, root, len(root))
	}

	segments := []string{top}
	for len(segments) < walkDepthCap-1 {
		segments = append(segments, fmt.Sprintf("%0*d", nameLen, len(segments)))
	}
	relChain := strings.Join(segments, "/")
	deepest := filepath.Join(root, filepath.FromSlash(relChain))
	if err := os.MkdirAll(deepest, 0o755); err != nil {
		t.Fatalf("creating the skip-flood chain below %q: %v", top, err)
	}

	// Computed from the chain actually built rather than restated as
	// walkDepthCap*nameLen, because top itself is not padded to nameLen —
	// assuming it were used to undercount how many children the budget
	// protects.
	perChild := len(relChain) + 1 + nameLen
	// A thousand children past the boundary rather than built to it exactly:
	// this scenario is about what a scan does with the rest of the root once
	// the sub-budget is spent, not about the boundary itself, which
	// walk_internal_test.go already covers. The excess is what gives a
	// scenario children to seed a row under that the budget plainly did not
	// stretch to.
	children := maxPrunedBytesRestated/perChild + 1_000
	if entries := children + walkDepthCap; entries >= maxWalkedFilesRestated {
		t.Fatalf("spending the %d-byte pruned sub-budget at %d bytes a flood child takes %d "+
			"entries, which is past the %d-entry budget — the entry count would stop this walk "+
			"before the byte one ever ran out",
			maxPrunedBytesRestated, perChild, entries, maxWalkedFilesRestated)
	}

	for i := range children {
		name := fmt.Sprintf("%0*d", nameLen, i)
		if err := os.Mkdir(filepath.Join(deepest, name), 0o755); err != nil {
			t.Fatalf("creating flood child %d of the skip-flood fixture: %v", i, err)
		}
	}
	// Integer division floors, which is exactly right here: perChild*protected
	// is the largest multiple that still fits inside maxPrunedBytesRestated,
	// so the (protected+1)th child is the one whose charge crosses it — billed
	// and then refused, same as walk_internal_test.go's own tree.overflowAt-1.
	return skipFloodTree{
		relChain:  relChain,
		nameLen:   nameLen,
		children:  children,
		protected: maxPrunedBytesRestated / perChild,
	}
}

// makeUnreadableDir takes every permission off a directory and gives them back
// when the test ends, so that the temporary tree can still be removed.
//
// Registered with t.Cleanup rather than deferred by the caller, because this
// returns long before the scenario does.
func makeUnreadableDir(t *testing.T, path string) {
	t.Helper()

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("making %q unreadable: %v", filepath.Base(path), err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// seedIndexedRow writes the media_file row an earlier scan would have left at a
// path, so that a scenario can state whether this run removes it.
//
// Written through the index rather than by scanning, because the point of every
// caller is a row whose path this run's walk will not confirm one way or the
// other — which is precisely what a scan cannot be made to produce on demand.
// The probe-derived fields are plausible rather than meaningful: nothing reads
// them back, and a row with none of them set would be a shape a real scan never
// writes.
func seedIndexedRow(t *testing.T, db *storage.DB, libraryID, relPath string) library.MediaFile {
	t.Helper()

	probedAt := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	row, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:       libraryID,
		RelativePath:    relPath,
		SizeBytes:       1024,
		ModTime:         probedAt,
		Container:       ptr("mp4"),
		VideoCodec:      ptr("h264"),
		AudioCodec:      ptr("aac"),
		DurationSeconds: ptr(defaultDuration),
		Playable:        true,
		ProbedAt:        &probedAt,
	})
	if err != nil {
		t.Fatalf("seeding the row an earlier scan would have written at %q: %v", relPath, err)
	}
	return row
}

// dropLogMessage is the message of the WARN a run logs when its report came
// back truncated, the one place Report.droppedByTier surfaces.
const dropLogMessage = "the scan report dropped unmatched entries past its cap"

// droppedByTierLog is the per-tier drop counts that WARN carries, one field per
// tier status.go declares.
type droppedByTierLog struct {
	// RootEscape is the count for tierRootEscape.
	RootEscape int `json:"rootEscape"`
	// ProbeCeiling is the count for tierProbeCeiling.
	ProbeCeiling int `json:"probeCeiling"`
	// Operational is the count for tierOperational.
	Operational int `json:"operational"`
	// Lookalike is the count for tierLookalike (#425).
	Lookalike int `json:"lookalike"`
	// Ordinary is the count for tierOrdinary.
	Ordinary int `json:"ordinary"`
}

// dropLogKeys returns the JSON key of every droppedByTierLog field, in tier
// order. Read off the struct tags rather than listed again, so a tier added to
// droppedByTierLog is checked for presence without a second list to update.
func dropLogKeys() []string {
	fields := reflect.TypeFor[droppedByTierLog]()
	keys := make([]string, 0, fields.NumField())
	for i := range fields.NumField() {
		keys = append(keys, fields.Field(i).Tag.Get("json"))
	}
	return keys
}

// TestDropLogKeysMatchTierLogKeys holds droppedByTierLog to the keys run logs:
// decodeDropLog checks the WARN only for the fields that struct declares, so a
// tier added to tierLogKeys without a field here would otherwise go unchecked.
func TestDropLogKeysMatchTierLogKeys(t *testing.T) {
	t.Parallel()

	got, want := dropLogKeys(), scanner.TierLogKeys[:]
	if !slices.Equal(got, want) {
		t.Errorf("droppedByTierLog declares keys %q, want %q in tier order — "+
			"every tier run logs needs a field there", got, want)
	}
}

// findDropLog returns the truncation WARN the recorder holds, failing the test
// when there is none.
func findDropLog(t *testing.T, recorder *logRecorder) logRecord {
	t.Helper()

	for _, w := range recorder.warnings(t) {
		if w.Message == dropLogMessage {
			return w
		}
	}
	t.Fatal("no WARN log records the per-tier drop count for a run whose report was truncated")
	return logRecord{}
}

// decodeDropLog decodes the per-tier counts out of a truncation WARN and fails
// the test for every tier key the record leaves out. The presence check is the
// point: decoding into droppedByTierLog alone reads a missing key as zero, so
// a tier scanner.go's run forgot to log would pass every count asserted as 0.
func decodeDropLog(t *testing.T, record logRecord) droppedByTierLog {
	t.Helper()

	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(record.Raw), &keys); err != nil {
		t.Fatalf("decoding the drop-count log line %q: %v", record.Raw, err)
	}
	for _, key := range dropLogKeys() {
		if _, ok := keys[key]; !ok {
			t.Errorf("the drop-count log line %q has no %q field — every tier has to be named, "+
				"since this log is the only place the breakdown surfaces", record.Raw, key)
		}
	}

	var counts droppedByTierLog
	if err := json.Unmarshal([]byte(record.Raw), &counts); err != nil {
		t.Fatalf("decoding the drop-count log line %q: %v", record.Raw, err)
	}
	return counts
}

// written returns everything the Scanner has logged so far, as the raw lines it
// wrote them in, for a claim about the whole log — that a path appears nowhere
// in it — rather than about any one decoded record.
func (r *logRecorder) written() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.buf.String()
}

// recordsNamingLibrary returns every record the Scanner has written so far, at
// any level, whose "library" attribute is name, in the order it wrote them.
//
// Every level, unlike logRecorder.warnings, because the skip of a root that is
// no longer configured is logged at info (#349). Each line is decoded into a map
// rather than into logRecord, so that a record carrying an attribute logRecord
// types differently cannot fail the read; only Level, Message, Library and Raw
// are filled in on what comes back.
func recordsNamingLibrary(t *testing.T, recorder *logRecorder, name string) []logRecord {
	t.Helper()

	var found []logRecord
	for _, line := range strings.Split(recorder.written(), "\n") {
		if line == "" {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		if named, _ := fields["library"].(string); named != name {
			continue
		}
		level, _ := fields["level"].(string)
		message, _ := fields["msg"].(string)
		found = append(found, logRecord{Level: level, Message: message, Library: name, Raw: line})
	}
	return found
}
