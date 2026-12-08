//go:build unix

// Tests for what a scan does about an entry under a library root that is not a
// regular file — one that stops being a file between the walk that found it and
// the probe that reads it, and one that was never a file to begin with and is
// named like something the walk otherwise skips.
//
// A separate file, and build-tagged, because staging any of it needs
// syscall.Mkfifo and symbolic links. The scenarios in scan_test.go and
// rescan_test.go change the tree between two scans, which is a different
// subject: the first two here change it during one, through the hook
// fakeFFprobe.afterProbing installs.
//
// The ordering is deterministic rather than merely likely, and it is worth
// stating exactly why, because the reason changed. probeAll starts the files the
// walk found in the order the walk found them, behind a semaphore of
// ProbeConcurrency slots; and the hook runs before the fake ffprobe exits, so
// the file it fires on is still holding its slot while the substitution happens.
// Installing the hook on the first ProbeConcurrency files therefore stops every
// later probe from starting until one of them has finished, and each of those
// hooks performs every substitution the scenario needs. Whichever finishes
// first, the mount has already changed before any of the files it changed can be
// reached. That is why the hooks below sit on the files the walk reaches first
// and the substituted ones on files it reaches later, and why there is no sleep
// anywhere in this file.
//
// What that order is, though, is no longer something a name can decide. The walk
// reads a directory in bounded batches and takes whatever order the filesystem
// hands back — see walkRoot's own doc comment for why it gave up the lexical
// order filepath.WalkDir promised, and why nothing downstream needed it. So
// these scenarios ask the mount what the order will be, through walkOrder below,
// and hand out the roles afterwards: the file the walk will reach first becomes
// the trigger, and the substitutions are staged on files it will reach later.
// That rests on exactly the assumption walkRoot documents as its working
// condition — that an unchanged directory comes back in the same order across
// two reads on the same live mount — and it is the honest place to rest, because
// the alternative is a test that passes when the filesystem happens to agree
// with the alphabet and silently proves nothing when it does not. If the
// assumption ever fails here, the argv assertion fails loudly rather than
// quietly passing.
//
// Package scanner_test: see scanner_test.go for the index, the tree builders,
// the fake ffprobe and the counters.
//
// Scenarios:
//  1. a file substituted between the walk and the probe is reported rather than
//     followed — checks: the report entries' Path and Reason for a named pipe
//     and for a symbolic link out of the root, that neither has a media_file
//     row, that the fake ffprobe's argv log names neither of them, that the
//     untouched files are indexed with their movie rows, the five counters, and
//     that no reason in the report carries a path separator
//  2. two named pipes do not take the probe pool with them — checks:
//     Status.State after a run whose two substituted files fill the whole probe
//     pool, the report entries for both, and that a second Start is admitted
//     rather than refused with ErrScanInProgress
//  3. a dot-named symbolic link or named pipe is reported as what it is rather
//     than skipped for what it is called — checks: the report entries' Path and
//     Reason for a ".AppleDouble" link pointing out of the root and for a "._"
//     named pipe carrying a real film's extension, that an ordinary dotfile
//     beside them earns no entry at all, the number of unmatched_file rows,
//     ErrNotFound from storagetest.MediaFileByLocation for all three, the base names
//     ffprobe was asked about, the three counters, and the Movie rows
//  4. an already-indexed file replaced by a symbolic link mid-probe keeps its
//     row — checks: the report entry's Path and Reason, that the file's
//     MediaFile.ID, ProbedAt and DurationSeconds are exactly what the first scan
//     wrote, the five counters, and that its movie survives (#250)
//
// Out of scope:
//   - The window between the check and the open inside one probe.
//     internal/media reproduces that with a renaming goroutine, against the two
//     stats and the O_NONBLOCK open that close it; from here it is one
//     indistinguishable error.
//   - An ordinarily named file substituted before the walk rather than after it,
//     which rescan_test.go covers as an ordinary symbolic link — including the
//     walk-time half of scenario 4's own asymmetry, where an indexed file is
//     replaced between two scans rather than mid-probe.
package scanner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// scannerWithConcurrency builds a Scanner whose probe pool is a size the
// scenario chose, and shuts it down when the test ends.
//
// The size is stated rather than defaulted because it is half of what makes the
// ordering above deterministic: the hooks have to cover every slot in the pool.
// Roots is defaulted, through the same indexedRootPaths scannerFrom uses, to
// every root the index holds when this is called.
func scannerWithConcurrency(t *testing.T, db *storage.DB, fake *fakeFFprobe, concurrency int) *scanner.Scanner {
	t.Helper()

	s, err := scanner.New(scanner.Options{
		DB:               db,
		Prober:           fake.prober(t),
		Extensions:       indexedExtensions,
		Logger:           storagetest.DiscardLogger(),
		ProbeConcurrency: concurrency,
		ImageIDKey:       testImageIDKey,
		Roots:            indexedRootPaths(t, db),
	})
	if err != nil {
		t.Fatalf("scanner.New() = %v, want a Scanner", err)
	}
	t.Cleanup(func() {
		// Not t.Context(), for the reason scannerFor records: that one is
		// cancelled just before the cleanups run, and Shutdown would then return
		// without waiting for the run it just cancelled.
		ctx, cancel := context.WithTimeout(context.Background(), scanDeadline)
		defer cancel()

		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("shutting the scanner down: %v", err)
		}
	})
	return s
}

// pipeOver renders the shell that puts a named pipe where the file at path is.
//
// Staged under a name of its own and renamed into place rather than removed and
// recreated: rename(2) is atomic, so the name resolves to a file or to a pipe at
// every instant and never to nothing. That matters because "nothing" is a
// different disposition — the scan forgets the file rather than reporting it —
// so a hook that left even a moment's gap would make the scenario prove
// something other than what it claims. Two hooks running at once want two
// staging names for the same reason.
func pipeOver(path, staging string) string {
	return fmt.Sprintf("mkfifo '%s'\nmv '%s' '%s'\n", staging, staging, path)
}

// linkOver renders the shell that puts a symbolic link to target where the file
// at path is, staged and renamed for the reason pipeOver records.
func linkOver(target, path, staging string) string {
	return fmt.Sprintf("ln -s '%s' '%s'\nmv '%s' '%s'\n", target, staging, staging, path)
}

// under joins a slash-separated relative path onto a root, for building the
// absolute paths a shell script needs.
func under(root, relPath string) string {
	return filepath.Join(root, filepath.FromSlash(relPath))
}

// walkOrder returns the order the scan's walk will meet a flat root's entries
// in, as base names.
//
// Read the way the walk itself reads it: (*os.File).ReadDir, which — unlike
// os.ReadDir, the package-level function that sorts and that filepath.WalkDir
// used internally — returns entries in whatever order the filesystem hands them
// back. For a directory this small the walk takes the whole listing in its first
// batch, so this is the same sequence, from the same syscall, against the same
// unchanged directory a moment before the scan runs.
//
// Every caller here is a flat fixture on purpose. Nesting would make this a
// claim about the traversal's own depth-first order as well as the filesystem's,
// and none of these scenarios needs a subdirectory to say what it is saying.
func walkOrder(t *testing.T, root string) []string {
	t.Helper()

	dir, err := os.Open(root)
	if err != nil {
		t.Fatalf("opening the fixture root to learn what order it will be walked in: %v", err)
	}
	// Deferred rather than registered with t.Cleanup, and deliberately: this
	// handle must not outlive the helper — the scan opens the root again for
	// itself, and a descriptor left over from here would be one this test was
	// holding for no reason.
	defer dir.Close()

	entries, err := dir.ReadDir(-1)
	if err != nil {
		t.Fatalf("reading the fixture root to learn what order it will be walked in: %v", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// reportEntry returns the report entry for one path under a root, failing the
// test when the scan recorded none.
func reportEntry(t *testing.T, db *storage.DB, libraryID, relPath string) library.UnmatchedFile {
	t.Helper()

	for _, entry := range unmatchedFor(t, db, libraryID) {
		if entry.Path == relPath {
			return entry
		}
	}
	t.Fatalf("the scan report holds no entry for %q — a file the scan could not read must be "+
		"recorded rather than dropped, or the household has no way to find out it is missing", relPath)
	return library.UnmatchedFile{}
}

// TestSubstitutedFile covers a mount that changes while a scan is probing it.
// See scenario 1 in the file header.
func TestSubstitutedFile(t *testing.T) {
	// Attributes checked: the two report entries' Path and Reason, ErrNotFound
	// from storagetest.MediaFileByLocation for both, the fake ffprobe's argv log, the
	// untouched files' media_file and movie rows, the five counters, and that no
	// reason carries a path separator.
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	root := writeTree(t,
		"Anfang (2001).mp4",
		"Casablanca (1942).mp4",
		"Metropolis (1927).mp4",
		"Zwei Pfeifen (2020).mp4",
		"Zwielicht (1996).mp4",
	)

	// The roles come from the order the mount will hand these five names back,
	// not from the names themselves — see the file header. With one probe slot
	// the pass is strictly sequential, so the only thing a role needs is a
	// position: the first file probed is the trigger, and anything after it is
	// still on disk unprobed when the trigger's hook runs.
	order := walkOrder(t, root)
	if len(order) != 5 {
		t.Fatalf("the fixture root holds %d entries, want the 5 that were written", len(order))
	}
	trigger, pipe, link := order[0], order[1], order[2]
	untouched := []string{trigger, order[3], order[4]}
	// The file the link points at is a real, playable MP4 outside the library.
	// If anything ever followed the link, the scan would index a title from a
	// directory nobody configured — which is the outcome the argv assertion
	// below rules out at the only place it could happen, the child process.
	outside := writeMedia(t, t.TempDir(), "Geheim.mp4", defaultFiller)

	fake.afterProbing(t, trigger,
		pipeOver(under(root, pipe), under(root, ".staging-pipe"))+
			linkOver(outside, under(root, link), under(root, ".staging-link")))

	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	// One slot, so the pool is strictly sequential: no probe after the trigger's
	// can start until the trigger's own has returned, and the hook has run by
	// then.
	status := runScan(t, scannerWithConcurrency(t, db, fake, 1), scanner.Request{})

	if status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q — a file that changed under the scan is one "+
			"file's problem, not the library's", status.State, status.Error, scanner.StateCompleted)
	}

	for _, relPath := range []string{pipe, link} {
		entry := reportEntry(t, db, roots[0].ID, relPath)
		if entry.Reason != scanner.ReasonNotRegularFile {
			t.Errorf("the report entry for %q reads %q, want %q", relPath, entry.Reason,
				scanner.ReasonNotRegularFile)
		}
		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, relPath); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("storagetest.MediaFileByLocation(%q) = %v, want ErrNotFound — nothing was read, "+
				"so there is nothing to record about it", relPath, err)
		}
	}

	// The assertion the rest of the scenario rests on. ffprobe is a child process
	// handed a filename; a name that resolves outside the library reaching it is
	// the whole exposure, and the log is one line per invocation.
	for _, probed := range fake.probes(t) {
		if name := filepath.Base(probed); name == pipe || name == link {
			t.Errorf("ffprobe was asked about %q, want it never to have been started for a file "+
				"that is no longer a regular file", name)
		}
	}

	// The other three are ordinary files that never changed, and a scan that
	// reported two substitutions by giving up on the root would pass every
	// assertion above.
	for _, relPath := range untouched {
		file := mediaFileAt(t, db, roots[0].ID, relPath)
		if file.ProbedAt == nil {
			t.Errorf("the indexed file %q has no ProbedAt, want the probe that wrote it", relPath)
		}
	}
	if films := moviesUnder(t, db, roots[0].ID); len(films) != 3 {
		t.Errorf("the library holds %d films, want the 3 whose files were still files", len(films))
	}

	checkCounts(t, status.Counts, counts{seen: 5, added: 3, unmatched: 2})

	// Every reason in this package is a constant precisely so that no path
	// reaches a client through one; UnmatchedFile.Path already names the file.
	for _, entry := range unmatchedFor(t, db, roots[0].ID) {
		if strings.Contains(entry.Reason, "/") {
			t.Errorf("the report entry for %q reads %q, want a reason carrying no path",
				entry.Path, entry.Reason)
		}
	}
}

// TestFileReplacedBySymlinkMidProbe covers the probe-time half of the
// asymmetry doc.go's "Nothing is dropped silently" section documents for an
// indexed file replaced by a symbolic link between two scans. See scenario 4 in
// the file header.
//
// rescan_test.go's "an indexed file replaced by a symbolic link has its row
// withdrawn at walk time" is the other half: there, the walk's own lstat
// already sees the link and withdraws the row before any probe runs, the same
// way a vanished file's row is withdrawn. Here the walk still sees a regular
// file — nothing on disk has changed yet when it runs — and only the second
// scan's own probe, opening the file a moment later, meets the link instead.
// classifyProbeFailure's media.ErrNotRegularFile arm (probe.go) keeps the row
// on that narrower evidence, on the same rule as an unreadable file. Staging
// that window deterministically, rather than hoping a real race lands inside
// it, needs the afterProbing hook above and a single probe slot: the
// substitution has to land after the walk has already classified the target as
// regular and before the target's own probe opens it, which is exactly the
// ordering TestSubstitutedFile above already relies on for a file that had no
// row to begin with.
func TestFileReplacedBySymlinkMidProbe(t *testing.T) {
	// Attributes checked: the report entry's Path and Reason, that the file's
	// MediaFile.ID, ProbedAt and DurationSeconds are exactly what the first scan
	// wrote, the five counters, and that its movie survives.
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	root := writeTree(t, "Anfang (2001).mp4", "Casablanca (1942).mp4")
	// A real, playable MP4 outside the library, so a link that was followed by
	// mistake would be caught the same way TestSubstitutedFile's argv assertion
	// catches it — though this scenario never reaches ffprobe on the target at
	// all, since internal/media refuses it on the descriptor before ffprobe is
	// ever forked.
	outside := writeMedia(t, t.TempDir(), "Geheim.mp4", defaultFiller)

	// The roles come from the order the walk will meet these two names in, not
	// from the names — see walkOrder's own doc. Read once, before either scan:
	// nothing on disk changes until the second scan's own hook fires, and the
	// assumption walkOrder rests on — an unchanged directory hands back the same
	// order across two reads on the same live mount — covers both scans' walks
	// equally.
	order := walkOrder(t, root)
	if len(order) != 2 {
		t.Fatalf("the fixture root holds %d entries, want the 2 that were written", len(order))
	}
	trigger, target := order[0], order[1]

	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	first := runScan(t, newScanner(t, db, fake), scanner.Request{})
	checkCounts(t, first.Counts, counts{seen: 2, added: 2})
	before := mediaFileAt(t, db, roots[0].ID, target)
	if before.ProbedAt == nil {
		t.Fatalf("the file the first scan indexed has no ProbedAt, want the probe that wrote it")
	}

	// With one probe slot the second scan's pass is strictly sequential: no probe
	// after the trigger's can start until the trigger's own has returned, and the
	// hook — substituting a link for the target's file — has run by then, while
	// the target itself is still on disk, unprobed.
	fake.afterProbing(t, trigger, linkOver(outside, under(root, target), under(root, ".staging-link")))

	// Full, because nothing on disk differs from what the first scan already
	// recorded until the hook fires mid-scan — an incremental rescan's own
	// needsProbe would skip the target and this scenario could never reach the
	// probe-time window at all. Forcing every file to be reprobed is the same
	// lever doc.go's "Change detection is size and modification time" section
	// names for "a full scan was requested"; it changes nothing about what the
	// walk itself classifies the target as, only whether the probe pass looks at
	// it again.
	second := runScan(t, scannerWithConcurrency(t, db, fake, 1), scanner.Request{Full: true})
	if second.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q — a file substituted for a link mid-probe is that "+
			"file's problem, not the root's", second.State, second.Error, scanner.StateCompleted)
	}

	entry := reportEntry(t, db, roots[0].ID, target)
	if entry.Reason != scanner.ReasonNotRegularFile {
		t.Errorf("the report entry for %q reads %q, want %q", target, entry.Reason, scanner.ReasonNotRegularFile)
	}

	after := mediaFileAt(t, db, roots[0].ID, target)
	// DurationSeconds is a *float64, so the two are compared by value rather than
	// by address: two reads of the identical row never share a pointer, and
	// comparing the pointers themselves would fail this check on every unchanged
	// row rather than only a genuinely rewritten one.
	if after.ID != before.ID || after.ProbedAt == nil || before.ProbedAt == nil ||
		!after.ProbedAt.Equal(*before.ProbedAt) ||
		after.DurationSeconds == nil || before.DurationSeconds == nil ||
		*after.DurationSeconds != *before.DurationSeconds {
		t.Errorf("the indexed file after the second scan = %+v, want the first scan's row (%+v) "+
			"untouched — a substitution the probe catches keeps whatever the index already held, on "+
			"the same rule as an unreadable file", after, before)
	}

	if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
		t.Errorf("the library holds %d films, want both — a substitution the probe catches must not "+
			"cost the title that was there this morning", len(films))
	}

	// seen counts both names: the walk itself still classified the target as an
	// ordinary regular file, and it is only the probe a moment later that meets
	// the link — unlike the walk-time scenario in rescan_test.go, where the link
	// is already there when the walk runs and the count excludes it.
	checkCounts(t, second.Counts, counts{seen: 2, updated: 1, unmatched: 1})
}

// TestSubstitutedPipesFreeThePool covers a scan whose every probe slot lands on
// a named pipe. See scenario 2 in the file header.
func TestSubstitutedPipesFreeThePool(t *testing.T) {
	// Attributes checked: Status.State, the report entries for both pipes, and
	// the error from a second Start.
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	root := writeTree(t,
		"Anfang (2001).mp4",
		"Auftakt (2003).mp4",
		"Casablanca (1942).mp4",
		"Metropolis (1927).mp4",
		"Zwei Pfeifen (2020).mp4",
		"Zwielicht (1996).mp4",
	)

	// The roles come from the order the mount will hand these six names back —
	// see the file header. Two slots this time, so the triggers have to be the
	// first two files the walk found: between them they occupy the whole pool,
	// and no third probe can start until one of them has finished and run its
	// hook.
	order := walkOrder(t, root)
	if len(order) != 6 {
		t.Fatalf("the fixture root holds %d entries, want the 6 that were written", len(order))
	}
	firstTrigger, secondTrigger := order[0], order[1]
	firstPipe, secondPipe := order[2], order[3]

	// Both triggers perform both substitutions, each through staging names of its
	// own. Either one finishing is what frees the first slot, so whichever it is,
	// the mount has already changed before the third probe starts.
	for index, trigger := range []string{firstTrigger, secondTrigger} {
		fake.afterProbing(t, trigger,
			pipeOver(under(root, firstPipe), under(root, fmt.Sprintf(".staging-%d-1", index)))+
				pipeOver(under(root, secondPipe), under(root, fmt.Sprintf(".staging-%d-2", index))))
	}

	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	// Two, stated rather than defaulted: it is production's own ProbeConcurrency,
	// and it is exactly the number of pipes this scenario substitutes. Before
	// issue #56 both slots would have been taken by an open(2) waiting for a
	// writer that never comes, the run would never leave the running state, and
	// every later scan would be refused with ErrScanInProgress for the life of
	// the process.
	s := scannerWithConcurrency(t, db, fake, 2)

	status := awaitBounded(t, s, scanner.Request{})
	if status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}
	for _, relPath := range []string{firstPipe, secondPipe} {
		if entry := reportEntry(t, db, roots[0].ID, relPath); entry.Reason != scanner.ReasonNotRegularFile {
			t.Errorf("the report entry for %q reads %q, want %q", relPath, entry.Reason,
				scanner.ReasonNotRegularFile)
		}
	}

	// The symptom the issue was reported as. A run that never finishes holds the
	// flag Start admits against, so the household's scan button answers 409
	// forever and the library freezes at whatever the last completed run indexed.
	second := awaitBounded(t, s, scanner.Request{})
	if second.State != scanner.StateCompleted {
		t.Errorf("the second run ended %q (%s), want %q", second.State, second.Error,
			scanner.StateCompleted)
	}
}

// TestDotNamedIrregularEntriesAreReported covers the order the walk's file
// classification asks its questions in. See scenario 3 in the file header.
func TestDotNamedIrregularEntriesAreReported(t *testing.T) {
	// Attributes checked: the report entries' Path and Reason for the dot-named
	// symbolic link and the dot-named named pipe, the absence of any entry for the
	// ordinary dotfile, len(unmatched_file rows), ErrNotFound from
	// storagetest.MediaFileByLocation for all three, the fake ffprobe's base names,
	// Counts.FilesSeen, FilesAdded and Unmatched, and the Movie rows.
	t.Parallel()

	// The regression guard for what #50 nearly cost. Skipping a dotfile outright
	// is the whole point of that issue, but "what an entry is" has to outrank
	// "what it is called": a link named ".AppleDouble" is a name a macOS share is
	// full of and a link is the one entry here that can lead out of the root, so
	// the household has to be told it exists rather than have it disappear into
	// the same silence a ".DS_Store" earns. Moving the hidden-name test back to
	// the top of walk.go's switch looks like a harmless simplification and would
	// make both of these vanish without a word; this scenario is what turns red
	// when it happens.
	const (
		film    = "Casablanca (1942).mp4"
		link    = ".AppleDouble"
		pipe    = "._Casablanca (1942).mp4"
		dotfile = ".DS_Store"
	)

	db := openIndex(t)
	fake := newFFprobe(t)
	root := writeTree(t, film)

	// A real, playable MP4 in a directory nobody configured, so that the link is a
	// route out of the library rather than a dangling name. Anything that followed
	// it would put "Geheim" on the household's shelf, and the argv assertion below
	// is what rules that out at the only place it could happen.
	outside := t.TempDir()
	writeMedia(t, outside, "Geheim.mp4", defaultFiller)
	if err := os.Symlink(outside, filepath.Join(root, link)); err != nil {
		t.Fatalf("staging the dot-named symbolic link: %v", err)
	}
	// Named as a resource fork of the real film, so it carries an indexed
	// extension too: this one entry is therefore ahead of both the hidden-name
	// test and the extension test in the switch, and a report entry reading
	// ReasonNotRegularFile is the proof of both orderings at once.
	if err := syscall.Mkfifo(filepath.Join(root, pipe), 0o644); err != nil {
		t.Fatalf("staging the dot-named named pipe: %v", err)
	}
	// The contrast: an ordinary regular dotfile, which stays silent.
	writeUnder(t, root, dotfile, []byte("Bud1\x00\x00\x00\x00"))

	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	status := runScan(t, newScanner(t, db, fake), scanner.Request{})

	if status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q — an entry that is not a file is that "+
			"entry's problem, not the library's", status.State, status.Error, scanner.StateCompleted)
	}

	for _, relPath := range []string{link, pipe} {
		entry := reportEntry(t, db, roots[0].ID, relPath)
		if entry.Reason != scanner.ReasonNotRegularFile {
			t.Errorf("the report entry for %q reads %q, want %q — a name is a weaker claim than "+
				"a file type when the question is whether the entry could lead outside the root",
				relPath, entry.Reason, scanner.ReasonNotRegularFile)
		}
	}

	// Exactly two: the ordinary dotfile beside them is still skipped in silence,
	// which is the half of #50 this scenario must not undo. reportEntry above
	// would fail on an absent entry but says nothing about an extra one.
	stored := unmatchedFor(t, db, roots[0].ID)
	if len(stored) != 2 {
		t.Errorf("the index holds %v, want the link and the pipe alone — a %q is an artefact of "+
			"the client that wrote it and earns no entry", stored, dotfile)
	}

	// All three were rejected by the walk, so no probe ran and no row exists —
	// unlike a file the probe read whose name will not parse, which is both.
	for _, relPath := range []string{link, pipe, dotfile} {
		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, relPath); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("storagetest.MediaFileByLocation(%q) = %v, want ErrNotFound — nothing was read, "+
				"so there is nothing to record about it", relPath, err)
		}
	}

	// ffprobe is a child process handed a filename. A pipe reaching it parks the
	// probe in open(2) with no writer to free it, and a name resolving outside the
	// library is the exposure the link exists to represent; the log is one line
	// per invocation, so the film alone is the whole claim.
	probed := fake.probedNames(t)
	if !slices.Equal(probed, []string{film}) {
		t.Errorf("ffprobe was asked about %v, want only [%s] — neither a named pipe nor a link "+
			"out of the root is media, whatever it is called", probed, film)
	}

	checkCounts(t, status.Counts, counts{seen: 1, added: 1, unmatched: 2})

	gotFilms := moviesUnder(t, db, roots[0].ID)
	if len(gotFilms) != 1 || gotFilms[0].Title != "Casablanca" {
		t.Errorf("the root holds %v, want the one real film — a scan that reported the two "+
			"irregular entries by giving up on the root would satisfy every assertion above",
			gotFilms)
	}
}

// awaitBounded starts a scan and waits for it to leave the running state, giving
// up after hangDeadline rather than waiting for the whole package's timeout.
//
// The wait runs on a goroutine of its own and the bound is a select, because the
// failure this file is about does not fail — it hangs. A probe parked in open(2)
// on a named pipe has nothing to interrupt it, so a poll loop on this goroutine
// would take the package's timeout and print a stack instead of a scenario.
func awaitBounded(t *testing.T, s *scanner.Scanner, req scanner.Request) scanner.Status {
	t.Helper()

	if _, err := s.Start(t.Context(), req); err != nil {
		t.Fatalf("Start() = %v, want the scan admitted — a run that never finished would refuse "+
			"this one with ErrScanInProgress", err)
	}

	// Buffered, so that the goroutine can finish and be collected even after the
	// bound below has already failed the test.
	finished := make(chan scanner.Status, 1)
	go func() {
		for {
			status := s.Status()
			if status.State != scanner.StateRunning {
				finished <- status
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	select {
	case status := <-finished:
		return status
	case <-time.After(hangDeadline):
		t.Fatalf("the scan was still running after %s — a probe blocked on a named pipe holds "+
			"its slot, and the run it belongs to, until the process restarts", hangDeadline)
		return scanner.Status{}
	}
}
