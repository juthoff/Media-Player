//go:build unix

// Tests for the interval between the dirent walkRoot classified an interior
// entry from and the open it performs on that entry a few lines later — the one
// window a walk that had already decided "this is a directory" can still be made
// to open something else entirely.
//
// A separate file, and build-tagged, because staging either substitution needs
// os.Symlink or syscall.Mkfifo. Package scanner all the same, not scanner_test,
// for the reason walk_unix_internal_test.go's own header gives: walkRoot,
// walkResult, ReasonSubtreeUnreadable and every fixture helper below are
// unexported, and from outside the package none of this is reachable except
// through a full scan that would drown the claim in probing.
//
// Why this is not walk_unix_internal_test.go's, and not substitution_unix_test.go's
// either. Both of those are about an entry that was already what it is when the
// dirent was read: the walk reads entry.Type() from the dirent, never follows a
// link to answer that question, and reports a link it finds as a link — scenarios
// 15 and 26-32 there, and the full-scan versions there. Every one of those
// entries is refused before openDirInRoot is ever called. What none of them can
// state is what happens to an entry whose dirent said "directory" and which was
// something else by the time the open reached it, because reaching that branch
// at all requires entry.IsDir() to have read true first. That is a race, and a
// race is what the two scenarios below are.
//
// What the race is aimed at, and why it was worth closing. A directory swapped
// for a symbolic link pointing out of the library root, in the gap between the
// dirent read and the open, was followed by the path-based os.Open the walk used
// to do — and everything under whatever the link pointed at was then enumerated,
// indexed under an in-root relative path, and afterwards range-served to every
// paired device. Swapped for a named pipe with no writer instead, that same open
// waited for a writer that never comes, and no context cancels a thread already
// parked in the kernel: walkRoot checks ctx.Err() once per turn of its loop, not
// inside a blocked syscall, so the scan would hold Scanner's single-flight
// admission until the process restarted. The mount is writable by every machine
// on the share, so both substitutions cost whoever can already write there one
// rename loop.
//
// Both are closed by the same three-step shape: one *os.Root established over
// lib.Path for the whole walk, every interior directory opened through it by a
// root-relative name — which refuses to resolve past a symbolic link that leaves
// the root at any component — with O_NONBLOCK and O_DIRECTORY on the final
// component, so that what is checked is what the kernel actually resolved during
// the open itself, not a name it was told to open.
//
// The shape of the scenarios, and the precedent they are built to. Both mirror
// internal/media's TestProbeNamedPipeRace, which closed the identical window for
// a probed regular file: a background goroutine substitutes one entry over and
// over while several goroutines hammer the subject, every result is folded into
// one run, and the whole thing is bounded by a wall clock the test sets so that
// a subject parked in the kernel fails loudly instead of hanging until the
// package's own timeout expires. The counts are smaller than that test's — a
// walk is a whole recursive traversal where a probe is a single open.
//
// One thing that test did not need and these two do: an interval wide enough to
// be landed in. A probe's own window is the two syscalls between its Lstat and
// its open, and rename(2) puts the substitute there in one step. Neither holds
// here — the substitution below takes two steps, so the entry is absent between
// them — and a walk that opened an entry a microsecond after reading its dirent
// would meet that absence every time and the substitute never, while reporting
// the interval as entered. swapPaddingDirs is what makes the interval real, out
// of the traversal's own depth-first shape rather than out of any timing; see
// its own doc, because without it both scenarios below pass against a build
// with neither the confinement nor the O_NONBLOCK they exist to state.
//
// Substituted by removing the entry and creating the replacement, not by
// renaming one over the other. rename(2) is atomic and TestProbeNamedPipeRace
// uses it for exactly that reason, but it cannot replace a directory with a
// non-directory or the other way round — the kernel answers ENOTDIR or EISDIR —
// and a directory is one half of every swap here. The moment the name is absent
// is not a gap in the scenario: an open that finds nothing is the same "the
// dirent said directory and the open did not get one" branch, reported the same
// way, and it is counted with the rest.
//
// Three outcomes are legitimate for any one walk, and which one a walk got is
// the filesystem's business rather than this file's:
//
//   - The entry was a real, empty directory when it was read and still one when
//     it was opened. The walk descends into it, finds nothing, and reports
//     nothing about it at all.
//   - The dirent itself read the substitute — DT_LNK or DT_FIFO — so the walk
//     classified it as an irregular entry before any open happened. That is the
//     unchanged path walk_unix_internal_test.go already owns; here it is counted,
//     not asserted on.
//   - The dirent read a directory and the open did not produce one: refused for
//     escaping the root, resolved to something that was not a directory, or
//     found nothing there. This is the window itself, and it is reported exactly
//     as an interior directory that could not be opened always was — one
//     walkResult.skipped path and one ReasonSubtreeUnreadable finding naming it.
//
// The third of those is also the measurement. A run that reported none of them
// never entered the window at all and proved nothing, so the count is logged at
// the end of both scenarios — reported rather than asserted on, for
// TestProbeNamedPipeRace's own reason: whether a race is won depends on the
// scheduler, and a test that demands one be won fails on a quiet machine for no
// reason. What is asserted is the invariant that holds however the race fell.
//
// Nothing here is parallel, for the reason nothing else in this package's walk
// tests is — and with more reason than most: both scenarios deliberately run
// more walking goroutines than a small machine has cores, so that one can be
// preempted between the dirent read and the open, which is the window held open
// by the scheduler rather than by luck.
//
// Scenarios:
//  33. a directory substituted for a link out of the root, between the dirent
//     and the open, is never followed — checks: the error every walk returned,
//     len(walkResult.files) with the relPath of its one entry,
//     walkResult.truncated, walkResult.retained, walkResult.hiddenDirs, the
//     path and reason of the one finding a substituted walk records,
//     walkResult.skipped against that same path, and that neither the file
//     behind the link nor the directory holding it appears in any of those or
//     in anything the walk logged
//  34. a directory substituted for a named pipe with no writer does not park the
//     walk — checks: that every walk returned inside swapBound, and the same
//     error, files, truncated, retained, hiddenDirs, finding and skipped
//     attributes as scenario 33
//
// Out of scope:
//   - A symbolic link, a named pipe or any other irregular entry that was
//     already there when the dirent was read. That is the classification's own
//     claim, and scenarios 15 and 26-32 in walk_unix_internal_test.go and
//     substitution_unix_test.go's full-scan scenarios make it end to end. Here
//     it is one of the three legitimate outcomes a round can fall into, counted
//     rather than restated.
//   - The root's own open. os.OpenRoot(lib.Path) accepts no flags, so
//     establishing the *os.Root retains exactly the blocking-open exposure the
//     os.Open it replaced already had; doc.go records that as an accepted
//     residual, and a scenario asserting it would be asserting the state rather
//     than a guarantee. A symbolic link standing where the configured root
//     should be is a different claim again and is scenario 15's.
//   - Demanding that either race actually be won on a given run. See the
//     paragraph above about what is logged instead.
//   - What a scan then does with the ReasonSubtreeUnreadable finding and the
//     skipped prefix a substituted round produces — that the subtree's
//     previously-indexed rows survive the removal pass. That is scanRoot's
//     layer and status_test.go's, and scenarios 11, 16 and 17 in
//     walk_internal_test.go already state the walk-level half against a
//     deterministic fixture.
package scanner

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// swapBound is how long a whole run of walks against a substituted entry is
// given to finish.
//
// Generous by a wide margin: both runs take a couple of seconds on a quiet
// machine, race detector included. Anything approaching this is a walk parked in
// the kernel opening a named pipe that has no writer, which is scenario 34's
// whole subject — and which without a bound would hang until the package's own
// timeout expired, burying the failure in a stack dump of every other test.
const swapBound = 30 * time.Second

// swapWalks is how many walks each worker races against the substituting
// goroutine.
//
// The window is the handful of instructions between the batched dirent read and
// the open that follows it, so a single walk would practically never land in it.
// Smaller than TestProbeNamedPipeRace's own count by a factor of four, because a
// walk opens a root, reads it in batches and opens a subdirectory where a probe
// opens one file: this many across swapWorkers keeps both scenarios to a couple
// of seconds while entering the window on every run measured, which is what the
// count logged at the end of each is there to show.
const swapWalks = 750

// swapWorkers is how many goroutines walk at once.
//
// More than one for two reasons, both TestProbeNamedPipeRace's. It multiplies
// the attempts a run makes without multiplying its wall clock; and with more
// walks in flight than the machine has cores, a goroutine can be preempted
// between the dirent read and the open, which is the window held open by the
// scheduler rather than waited for.
const swapWorkers = 4

// swapEntryName is the entry both scenarios substitute — a directory when the
// walk reads it and something else by the time the walk opens it.
//
// It carries no extension this server indexes, deliberately: what the walk does
// with it must turn on what it is and never on what it is called, and a name
// that could be read as media would leave a reader wondering which decided it.
const swapEntryName = "Ausfahrt"

// swapFilmName is the one ordinary, indexable film beside it.
//
// It is what makes "the walk carried on regardless" observable rather than
// assumed: whichever of the three outcomes a round fell into, this file comes
// back indexed exactly as it would from a root nobody was writing to, so
// len(walkResult.files) is exactly one on every walk of both scenarios. That
// same count is the sharpest falsifier either scenario has — a walk that
// followed the link would report two, the second of them the file behind it
// under an in-root path.
const swapFilmName = "Casablanca (1942).mp4"

// swapPaddingDirs is how many empty directories stand in the root beside the
// substituted entry, and it is the whole difference between a scenario that
// enters the interval and one that only appears to.
//
// The substitution takes two steps — the directory is removed and the
// replacement is created, because rename(2) cannot put a symbolic link or a
// named pipe where a directory is (see this file's header) — so an entry whose
// dirent read "directory" is one step from being absent and two from being the
// substitute. A walk that opened the entry a microsecond after reading its
// dirent can therefore only ever meet the first of those, and a run made of
// such walks reports the interval as entered while never once having opened
// what the substitution is actually about. That run passes against a build with
// no confinement and no O_NONBLOCK at all, which makes it worse than no
// scenario.
//
// What closes it is the traversal's own shape rather than any timing. walkRoot
// reads a directory in batches and then descends into a subdirectory the moment
// it meets one, exploring it to its end before it looks at any of its parent's
// remaining entries — so every one of these directories standing ahead of the
// substituted entry in the root's batch is opened, read to its end and closed
// while that entry's dirent sits pending behind them. Empty, because what is
// wanted is the syscalls and not the entries: an empty directory costs an open,
// two reads and a close, contributes nothing to walkResult, and leaves both
// scenarios' counts exactly as they would be over a root of two entries.
//
// Sixteen is chosen so that the interval is comfortably longer than one
// substitution round rather than measured against one: the two are then
// uncorrelated, and each of the three outcomes is reached on every run. They are
// created before the substituted entry ever exists and named to sort ahead of
// it, so that a filesystem handing entries back in creation order and one
// handing them back sorted both put them where they do some good.
const swapPaddingDirs = 16

// buildSwapRoot writes the root both scenarios walk: one indexable film, the
// padding above, and nothing else. The substituted entry is not created here —
// the swapping goroutine owns it for the whole of the run.
func buildSwapRoot(t *testing.T, root string) {
	t.Helper()

	writeWalkableFile(t, filepath.Join(root, swapFilmName))
	for i := range swapPaddingDirs {
		mustMkdirAll(t, filepath.Join(root, fmt.Sprintf("%04d", i)))
	}
}

// swapKind is which of the three legitimate outcomes one walk fell into. See
// this file's header for what each of them means and why all three are allowed.
type swapKind int

const (
	// swapClean is a walk that met a real, empty directory and descended into
	// it, reporting nothing about it at all.
	swapClean swapKind = iota
	// swapWindow is a walk whose dirent read a directory and whose open did not
	// produce one — the interval this file exists for.
	swapWindow
	// swapClassified is a walk whose dirent read the substitute itself, so the
	// unchanged irregular-entry classification claimed it before any open.
	swapClassified
)

// swapOutcome is what one walk over the substituted root produced.
type swapOutcome struct {
	// err is the error the walk returned. walkRoot promises errRootUnreadable,
	// ctx.Err or nil, and neither of the first two is reachable over a root
	// nothing is doing anything to.
	err error
	// escaped renders where the file behind the link surfaced, and is empty
	// when it did not surface at all — which is the only answer either
	// scenario may produce.
	escaped string
	// unexpected renders an outcome that was none of the three the
	// substitution allows, and is empty when it was one of them.
	unexpected string
	// kind is which of the three it was, and is meaningless unless both
	// strings above are empty.
	kind swapKind
}

// swapRun is what a whole run of walks against a substituted entry produced: the
// first thing that went wrong, and how the rest of them fell out.
type swapRun struct {
	// err is the first unexpected error any walk returned, and nil when there
	// was none.
	err error
	// escaped is the first sighting of the file behind the link, rendered for
	// the failure message.
	escaped string
	// unexpected is the first outcome that was none of the three allowed.
	unexpected string
	// clean, window and classified count the walks that fell into each of the
	// three. window is the one worth reading: a run reporting none of them
	// never entered the interval either scenario is about.
	clean, window, classified int
	// attempts is how many walks were made in total.
	attempts int
	// rounds is how many substitutions the swapping goroutine completed. Only
	// the test goroutine may call Fatal, so a staging failure can only end that
	// loop quietly — and a loop that ended on round three leaves the remaining
	// walks racing an entry nobody is substituting, which passes while proving
	// nothing. Reporting the count is what makes that visible.
	rounds int
}

// fold adds one walk's outcome to the run, keeping the first of anything that
// went wrong.
func (run *swapRun) fold(outcome swapOutcome) {
	switch {
	case outcome.err != nil:
		run.err = cmp.Or(run.err, outcome.err)
	case outcome.escaped != "":
		run.escaped = cmp.Or(run.escaped, outcome.escaped)
	case outcome.unexpected != "":
		run.unexpected = cmp.Or(run.unexpected, outcome.unexpected)
	case outcome.kind == swapClean:
		run.clean++
	case outcome.kind == swapWindow:
		run.window++
	case outcome.kind == swapClassified:
		run.classified++
	}
}

// stop reports whether the run has already found something worth failing on, so
// that the remaining walks need not be made.
func (run *swapRun) stop() bool {
	return run.err != nil || run.escaped != "" || run.unexpected != ""
}

// swapWalkedPaths is the relative path of every file one walk would index,
// which is what an escape renders in the failure message.
func swapWalkedPaths(result walkResult) []string {
	paths := make([]string, 0, len(result.files))
	for _, file := range result.files {
		paths = append(paths, file.relPath)
	}
	return paths
}

// swapCanary looks for the file behind the link, and the directory holding it,
// everywhere one walk could have put either — and returns where it was found, or
// the empty string.
//
// Every list is searched rather than only walkResult.files, and the log with
// them, because a walk that had followed the link could disclose what it found
// through any of them: a file indexed under an in-root path, a finding for
// something below the target it could not place, a subtree below the target it
// then failed to read, a dot-named directory inside the target, or a WARN line
// naming the path that failed. The target's own directory is searched for as
// well as the file's name, because a relative path built from a followed link is
// the one shape that could carry a piece of the mount layout into a value the
// contract promises never discloses one.
func swapCanary(result walkResult, log string, needles []string) string {
	for _, needle := range needles {
		for _, path := range swapWalkedPaths(result) {
			if strings.Contains(path, needle) {
				return fmt.Sprintf("walkResult.files holds %q", path)
			}
		}
		for _, item := range result.findings {
			if strings.Contains(item.path, needle) {
				return fmt.Sprintf("a %q finding names %q", item.reason, item.path)
			}
		}
		for _, path := range result.retained {
			if strings.Contains(path, needle) {
				return fmt.Sprintf("walkResult.retained holds %q", path)
			}
		}
		for _, path := range result.skipped {
			if strings.Contains(path, needle) {
				return fmt.Sprintf("walkResult.skipped holds %q", path)
			}
		}
		for path := range result.hiddenDirs {
			if strings.Contains(path, needle) {
				return fmt.Sprintf("walkResult.hiddenDirs holds %q", path)
			}
		}
		if strings.Contains(log, needle) {
			return fmt.Sprintf("the log renders %q", needle)
		}
	}
	return ""
}

// classifySwap decides which of the three legitimate outcomes one walk fell
// into, or renders what it did instead.
//
// entry is the substituted directory's own relative path below the root, which
// is also the only path in this fixture any outcome can name: the root holds
// exactly two entries, and the other one is a film that is never touched.
func classifySwap(result walkResult, err error, log, entry string, needles []string) swapOutcome {
	if err != nil {
		return swapOutcome{err: err}
	}
	if escaped := swapCanary(result, log, needles); escaped != "" {
		return swapOutcome{escaped: escaped}
	}

	// Everything that holds whichever way the race fell, stated before the
	// three outcomes are told apart. The file count is the sharpest of them:
	// this root holds one indexable film and one entry that is never a file,
	// so a second walked file is something the walk reached by following
	// rather than by walking.
	switch {
	case result.truncated:
		return swapOutcome{unexpected: fmt.Sprintf("the walk reported itself truncated over a root of "+
			"%d entries", swapPaddingDirs+2)}
	case !slices.Equal(swapWalkedPaths(result), []string{swapFilmName}):
		return swapOutcome{unexpected: fmt.Sprintf("the walk indexed %v", swapWalkedPaths(result))}
	case len(result.retained) != 0:
		return swapOutcome{unexpected: fmt.Sprintf("the walk retained %v", result.retained)}
	case len(result.hiddenDirs) != 0:
		return swapOutcome{unexpected: fmt.Sprintf("the walk recorded hidden directories %v", result.hiddenDirs)}
	}

	// Which outcome it was is decided entirely by what the walk said about the
	// one substituted entry, because nothing else in this root can say anything
	// at all.
	switch {
	case len(result.findings) == 0:
		if len(result.skipped) != 0 {
			return swapOutcome{unexpected: fmt.Sprintf("the walk skipped %v while recording no finding "+
				"for it — every skip owes a finding, or the report never names what the removal pass "+
				"was told to leave alone", result.skipped)}
		}
		return swapOutcome{kind: swapClean}

	case len(result.findings) != 1 || result.findings[0].path != entry:
		return swapOutcome{unexpected: fmt.Sprintf("the walk recorded findings %v, want at most one "+
			"naming %q", result.findings, entry)}

	case result.findings[0].reason == ReasonSubtreeUnreadable:
		// The window itself. The finding alone is not enough: removeVanished
		// protects this subtree's previously-indexed rows by prefix, and a
		// prefix that never reached walkResult.skipped protects nothing.
		if !slices.Equal(result.skipped, []string{entry}) {
			return swapOutcome{unexpected: fmt.Sprintf("the walk skipped %v alongside its "+
				"%q finding, want exactly [%q]", result.skipped, ReasonSubtreeUnreadable, entry)}
		}
		return swapOutcome{kind: swapWindow}

	case result.findings[0].reason == ReasonNotRegularFile:
		// The dirent read the substitute itself, so nothing was opened and
		// nothing was pruned — a classified entry is not a skipped subtree, and
		// recording it as one would suspend the removal pass for a prefix that
		// is not a directory at all.
		if len(result.skipped) != 0 {
			return swapOutcome{unexpected: fmt.Sprintf("the walk skipped %v alongside its %q "+
				"finding, want nothing", result.skipped, ReasonNotRegularFile)}
		}
		return swapOutcome{kind: swapClassified}

	default:
		return swapOutcome{unexpected: fmt.Sprintf("the walk reported %q as %q, which is none of the "+
			"three outcomes a substituted entry can produce", entry, result.findings[0].reason)}
	}
}

// startSwapping alternates the entry at path between a real, empty directory and
// whatever substitute puts there, in its own goroutine, and returns a function
// that stops it and reports how many substitutions it completed.
//
// Removed and recreated rather than renamed over: see this file's header for why
// rename(2) cannot do it when a directory is one half of the swap, and why the
// moment the name is absent costs the scenarios nothing.
//
// The returned function waits for the goroutine to be finished before it returns,
// which is what keeps the loop from staging entries into a temporary directory
// that t.TempDir's cleanup is already removing — an unrelated RemoveAll error
// would bury whichever failure stopped the run.
func startSwapping(path string, substitute func(string) error) func() int {
	stop := make(chan struct{})
	rounds := make(chan int, 1)

	go func() {
		round := 0
		defer func() { rounds <- round }()

		for ; ; round++ {
			select {
			case <-stop:
				return
			default:
			}

			// A remove that finds nothing is not a failure: this loop's own
			// previous turn is the only thing that ever puts an entry here.
			// Anything else is a staging failure, and the only thing a
			// goroutine that may not call Fatal can do about one is stop and
			// let the round count report it.
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return
			}
			var err error
			if round%2 == 0 {
				err = substitute(path)
			} else {
				err = os.Mkdir(path, 0o755)
			}
			if err != nil {
				return
			}
		}
	}()

	return func() int {
		close(stop)
		return <-rounds
	}
}

// runSwapRace walks root from several goroutines at once while one entry of it
// is being substituted, and returns what every walk produced.
//
// hazard names what a run that never finishes would mean, for the failure
// message the bound produces.
//
// The walks are deliberately not recovered from on that path, the way
// TestProbeNamedPipeRace's probes are not: a walk that opened a named pipe
// without O_NONBLOCK is parked in the kernel with nothing left to interrupt it,
// so those goroutines are left where they are and the process is failed rather
// than waited on.
func runSwapRace(t *testing.T, root, entry, hazard string, substitute func(string) error, needles []string) swapRun {
	t.Helper()

	ctx := t.Context()

	// One fixture per worker, built here rather than inside the goroutines.
	// walkFixture takes *testing.T, and the buffer it hands back is written by
	// walkRoot and read straight afterwards by the same goroutine that called
	// it, so no buffer is ever touched by two goroutines at once.
	type walker struct {
		scanner *Scanner
		lib     library.Library
		written *bytes.Buffer
	}
	walkers := make([]walker, swapWorkers)
	for i := range walkers {
		s, lib, written := walkFixture(t, root)
		walkers[i] = walker{scanner: s, lib: lib, written: written}
	}

	stopSwapping := startSwapping(filepath.Join(root, entry), substitute)

	walked := make(chan swapRun, 1)
	go func() {
		var (
			mu      sync.Mutex
			run     swapRun
			walking sync.WaitGroup
		)

		for _, w := range walkers {
			walking.Add(1)
			go func() {
				defer walking.Done()

				for range swapWalks {
					w.written.Reset()
					result, err := w.scanner.walkRoot(ctx, w.lib)
					outcome := classifySwap(result, err, w.written.String(), entry, needles)

					mu.Lock()
					run.fold(outcome)
					stop := run.stop()
					mu.Unlock()

					if stop {
						return
					}
				}
			}()
		}
		walking.Wait()

		// The planned total rather than a tally: a worker stops short only once
		// the run already holds something that fails the test.
		run.attempts = swapWorkers * swapWalks
		walked <- run
	}()

	select {
	case run := <-walked:
		run.rounds = stopSwapping()
		return run
	case <-time.After(swapBound):
		// The swapper is not parked even when a walk is, and stopping it is
		// what keeps the failure below from being buried under a cleanup error.
		rounds := stopSwapping()
		t.Fatalf("%d walks against an entry being substituted %d times did not finish within %s — %s",
			swapWorkers*swapWalks, rounds, swapBound, hazard)
		return swapRun{}
	}
}

// checkSwapRun states everything both scenarios share: no walk failed, no walk
// produced an outcome the substitution does not allow, and the run really did
// substitute rather than quietly giving up on its third round.
func checkSwapRun(t *testing.T, run swapRun) {
	t.Helper()

	if run.err != nil {
		t.Fatalf("walkRoot() = %v, want nil — this root is never unreadable and nothing cancels the "+
			"walk, so the only errors walkRoot promises are both out of reach; an error here is the "+
			"substitution being reported as the whole root having failed, which would leave every "+
			"title under it untouched by the scan", run.err)
	}
	if run.unexpected != "" {
		t.Fatalf("a walk over the substituted root produced an outcome the substitution does not "+
			"allow: %s. A directory that turned into something else between the dirent and the open "+
			"is reported exactly as an interior directory that could not be opened always was — one "+
			"skipped path and one %q finding naming it — and everything else in the root is walked "+
			"as if it were not there", run.unexpected, ReasonSubtreeUnreadable)
	}
	if run.rounds == 0 {
		t.Fatalf("the substituting goroutine completed no rounds at all, so %d walks raced an entry "+
			"nobody was changing — every one of them passed without testing anything", run.attempts)
	}
}

// TestWalkConfinesADirectorySubstitutedForALinkOutOfTheRoot covers the window
// between the dirent read and the open, on the substitution that used to end in
// a root escape. See scenario 33 in this file's header.
//
// Not parallel, for the reason nothing in this package's walk tests is, and for
// one of its own: this scenario deliberately runs more walking goroutines than a
// small machine has cores so that one can be preempted inside the window, and
// tests running beside it would be competing for exactly the scheduling this is
// trying to provoke.
func TestWalkConfinesADirectorySubstitutedForALinkOutOfTheRoot(t *testing.T) {
	// Attributes checked: the error every walk returned, len(walkResult.files)
	// with the relPath of its one entry, walkResult.truncated,
	// walkResult.retained, walkResult.hiddenDirs, the path and reason of the one
	// finding a substituted walk records, walkResult.skipped against that same
	// path, and that neither the file behind the link nor the directory holding
	// it appears in any of those or in anything the walk logged.

	// A real, playable film in a directory nobody configured — walk_unix_internal_test.go's
	// own canary, reused rather than reinvented because it is built for exactly
	// this assertion. The link points at the directory holding it rather than at
	// the file itself: what a followed open would give the walk is a directory
	// to descend into, and "Ausfahrt/Geheim.mp4" in walkResult.files is then the
	// household's shelf carrying a title off a share nobody named, served to
	// every paired device.
	canary := linkTarget(t)
	outside := filepath.Dir(canary)

	root := t.TempDir()
	buildSwapRoot(t, root)

	// os.Symlink directly rather than mustSymlink: the substituting goroutine is
	// not the test's own, and only the test goroutine may call Fatal. A staging
	// failure ends that loop instead, and the round count checkSwapRun asserts on
	// is what makes an early exit visible.
	run := runSwapRace(t, root, swapEntryName,
		"a walk that followed the link would be enumerating whatever it pointed at, which is "+
			"unbounded and not this root",
		func(path string) error { return os.Symlink(outside, path) },
		[]string{linkTargetName, outside})

	checkSwapRun(t, run)

	// The falsifier, and the whole of what the *os.Root buys. entry.IsDir() is
	// read from the dirent and never follows a link, so this entry was a genuine
	// directory at the moment the walk classified it — and the path-based
	// os.Open a few lines later followed whatever stood there by the time it
	// ran, unconditionally. Every interior open now resolves through one *os.Root
	// scoped to lib.Path, which refuses an escaping link at each component it
	// resolves rather than checking a name that could change afterwards.
	if run.escaped != "" {
		t.Fatalf("the file behind the link surfaced from a walk of a root it does not lie under: %s. "+
			"The walk classified this entry as a directory from its dirent and opened it a few lines "+
			"later; an open that resolves the name afresh follows whatever is standing there by then, "+
			"and what it indexes is served to every paired device", run.escaped)
	}

	// Reported rather than asserted on, so that a run which never entered the
	// window is visible in the output instead of indistinguishable from one that
	// entered it on every walk — and so is a swapper that gave up early, which is
	// the one way this scenario could pass having tested nothing. Which of the
	// three a given walk fell into is the scheduler's business, and a test
	// demanding that a race be won fails on a quiet machine for no reason.
	t.Logf("%d of %d walks found the entry substituted between the dirent and the open, %d read the "+
		"substitute from the dirent itself and %d met a real directory, over %d substitutions",
		run.window, run.attempts, run.classified, run.clean, run.rounds)
}

// TestWalkDoesNotBlockOnADirectorySubstitutedForANamedPipe covers the same
// window on the substitution that used to end in a walk parked in the kernel.
// See scenario 34 in this file's header.
//
// The bound is the assertion here rather than a safety net, which is what makes
// this a scenario of its own rather than a second substitute passed to the one
// above: an escaping link is refused promptly however the open is written, so
// scenario 33 would pass unchanged against a build with no O_NONBLOCK on it. A
// named pipe with no writer is the entry that tells those two builds apart, and
// it tells them apart by not returning at all.
//
// Not parallel, for the reasons scenario 33 is not.
func TestWalkDoesNotBlockOnADirectorySubstitutedForANamedPipe(t *testing.T) {
	// Attributes checked: that every walk returned inside swapBound, the error
	// every walk returned, len(walkResult.files) with the relPath of its one
	// entry, walkResult.truncated, walkResult.retained, walkResult.hiddenDirs,
	// the path and reason of the one finding a substituted walk records, and
	// walkResult.skipped against that same path.

	root := t.TempDir()
	buildSwapRoot(t, root)

	// syscall.Mkfifo directly rather than the mkfifo helper internal/media's own
	// substitution test carries: that one takes *testing.T and fails the test,
	// and this runs on the substituting goroutine, which may not.
	//
	// The bound inside runSwapRace is what states the guarantee. A walk that
	// opened this pipe without O_NONBLOCK is waiting for a writer that will never
	// come, past the point ctx.Err() can do anything about it — walkRoot checks
	// it once per turn of its loop, not inside a syscall already parked in the
	// kernel — so the run simply never completes, and failing on the clock is the
	// only way a test can say so.
	run := runSwapRace(t, root, swapEntryName,
		"a walk parked in open(2) on a named pipe with no writer holds Scanner's single-flight "+
			"admission for every other root until the process restarts",
		func(path string) error { return syscall.Mkfifo(path, 0o644) },
		nil)

	checkSwapRun(t, run)

	// Reported rather than asserted on, for scenario 33's reason. The middle
	// count is the one that matters here: those are the walks that really did
	// call open(2) on a named pipe, which is the syscall the whole scenario is
	// bounding.
	t.Logf("%d of %d walks found the entry substituted between the dirent and the open, %d read the "+
		"named pipe from the dirent itself and %d met a real directory, over %d substitutions",
		run.window, run.attempts, run.classified, run.clean, run.rounds)
}
