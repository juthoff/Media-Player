//go:build unix

// Tests for the interval between the os.Lstat(lib.Path) guard rootdir.Open runs
// for walkRoot and the descriptor os.OpenRoot goes on to produce — the window
// #279 closes for the root's own establishment, the same class of TOCTOU #236
// already closed for every directory beneath it. rootdir's TestEnter states the
// comparison deterministically; this states that walkRoot honours it.
//
// A separate file, and build-tagged, for substitution_unix_test.go's own
// reason: the fixture below alternates the root's own directory in place
// from a second goroutine while several others walk it, and only a live race
// can land inside a window this narrow — two syscalls (the Lstat and the open
// behind os.OpenRoot) with nothing between them that yields deliberately.
// Package scanner, not scanner_test, for walk_internal_test.go's own reason:
// walkRoot, walkResult, errRootUnreadable and walkFixture are all unexported.
//
// What this is not. walk_root_confinement_unix_test.go's own scenarios 33 and
// 34 close the identical class of window one level down — between the dirent
// an interior directory's entry was read from and the open that follows it —
// and that file's own "Out of scope" explicitly leaves the root's own open
// for this one: os.OpenRoot(lib.Path) resolves the configured root by name
// exactly like os.Open would, with no flags of its own to guard against a
// substitution between the Lstat above it and the open itself succeeding.
// walk_unix_internal_test.go's scenario 15 is a different claim again: a root
// that is already a symbolic link when the walk's own Lstat runs, caught by
// that Lstat's own IsDir check. Neither states what happens when the root is
// a genuine, readable directory at Lstat time and something else — a symlink,
// or simply a different directory — by the time the open a few lines later
// resolves the same name afresh.
//
// The shape of the fixture, and why it needs no symbolic link at all. Two
// real directories can be swapped for one another atomically with a single
// rename(2), each holding the identical film, so that a walk landing on
// either side of the swap — or in the brief moment between the outgoing
// occupant's film being removed and the incoming occupant's rename landing,
// which reads as a real, momentarily empty root — reports one of two
// unremarkable results and cannot be told which occupant it actually saw.
// What can be told apart from the outside is only ever one of two things:
// the Lstat and the descriptor os.OpenRoot went on to produce agreed, and the
// walk completed exactly as it would over an untouched root, or they disagreed
// and walkRoot refused with errRootUnreadable. Nothing else in this fixture can produce that error —
// the root path is never absent (the swap replaces its content, not its
// existence), it is always a directory, and once establishment has
// succeeded the walk holds an open descriptor a later swap cannot
// invalidate — so every occurrence of errRootUnreadable here is, by
// construction, the confinement check rootdir.Open makes for walkRoot firing.
//
// Scenario:
//  35. a library root swapped for a different real directory between the
//     os.Lstat guard and the descriptor os.OpenRoot produces
//     is refused rather than opened — checks: every walk's error against nil
//     or errRootUnreadable and nothing else, a successful walk's
//     walkResult.files, walkResult.truncated, walkResult.retained,
//     walkResult.skipped, walkResult.hiddenDirs and walkResult.findings, and
//     that the swap really ran rather than quietly giving up
//
// Out of scope:
//   - A root swapped for a symbolic link rather than for another directory.
//     os.SameFile compares device and inode, not file type, so either
//     substitute is caught by the identical comparison — this fixture uses a
//     directory because it can be swapped atomically with no absence window
//     to correlate against the walk's own timing, where a symlink would need
//     the two-step remove-then-create substitution_unix_test.go's own header
//     explains. Scenario 15 already states the file-type half of this guard's
//     reasoning against a symlinked root.
//   - Demanding that the race actually be won on a given run, for the same
//     reason walk_root_confinement_unix_test.go's own scenarios do not.
package scanner

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// rootSwapBound is how long a whole run of walks against a root being swapped
// for another directory is given to finish.
//
// Generous by the same margin walk_root_confinement_unix_test.go's swapBound
// is: nothing here can park a walk in the kernel the way an unwritten named
// pipe can, so a run approaching this bound is not expected, but a live race
// gets a wall clock rather than the package's own timeout regardless, for the
// same reason every bounded race in this package gets one.
const rootSwapBound = 30 * time.Second

// rootSwapWalks is how many walks each worker races against the swapping
// goroutine, sized the same as walk_root_confinement_unix_test.go's
// swapWalks for the same reason: the window is a handful of instructions, so
// a single walk would practically never land in it.
const rootSwapWalks = 750

// rootSwapWorkers is how many goroutines walk at once — more than one
// machine core, so that one can be preempted between the Lstat guard and the
// open a few lines later, which is the window held open by the scheduler
// rather than by luck, the same reasoning walk_root_confinement_unix_test.go's
// swapWorkers rests on.
const rootSwapWorkers = 4

// rootSwapFilmName is the one file every occupant directory holds, so a
// successful walk over either side of the swap reports the identical,
// unremarkable result and neither occupant can be distinguished from the
// outside — only whether the walk's own establishment agreed with itself.
const rootSwapFilmName = "Film.mp4"

// buildRootSwapOccupant writes a fresh directory at dir holding one playable
// film, ready to be renamed over the walked root.
func buildRootSwapOccupant(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, rootSwapFilmName), []byte(depthMediaBody), 0o644)
}

// startRootSwapping alternates the directory standing at root for a fresh one
// of its own, in its own goroutine, and returns a function that stops it and
// reports how many swaps it completed.
//
// root is never absent and never anything but a directory. Each round builds
// the next occupant under staging, removes the current occupant's own film
// from root — which is what lets the rename below put the next occupant
// there, since rename(2) refuses to replace a non-empty directory — and only
// then renames the next occupant over root, atomically. A directory of its
// own for the built occupant, rather than building it directly at its final
// name, is what keeps a round's own build failure from ever leaving a
// half-written directory at root itself.
//
// syscall.Rename directly, not os.Rename: os.Rename's own doc promises it
// "returns an error" when newpath already exists and is a directory, and
// file_unix.go's rename enforces that portably by Lstat-ing newpath first —
// a guard aimed at platforms (Windows among them) that cannot replace a
// directory atomically at all, not a limitation of rename(2) itself. Calling
// through to the syscall directly is what this loop needs: POSIX rename(2)
// does replace an existing directory with another, atomically, as long as
// the destination is empty — which root always is by the time this call
// runs, emptied of its own film by the line above.
//
// Only the test goroutine may call Fatal, so a staging failure — the build
// under staging, the file removal, or the rename itself — ends the loop
// quietly rather than failing it from here; the round count the returned
// function reports is what makes an early exit visible.
func startRootSwapping(root, staging string) func() int {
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

			next := filepath.Join(staging, fmt.Sprintf("occupant-%04d", round))
			if err := buildRootSwapOccupant(next); err != nil {
				return
			}
			// A remove that finds nothing is not a failure: the first round
			// meets a root nobody has put a film in yet.
			if err := os.Remove(filepath.Join(root, rootSwapFilmName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return
			}
			if err := syscall.Rename(next, root); err != nil {
				return
			}
		}
	}()

	return func() int {
		close(stop)
		return <-rounds
	}
}

// rootSwapOutcome is what one walk over the swapped root produced.
type rootSwapOutcome struct {
	// err is the first error the walk returned that was not errRootUnreadable
	// — walkRoot promises errRootUnreadable, ctx.Err or nil for this fixture,
	// and nothing here cancels the walk.
	err error
	// unexpected renders a successful walk whose result was neither of the
	// two unremarkable shapes this fixture can produce.
	unexpected string
	// refused is whether this walk hit errRootUnreadable rather than
	// completing — the window this file exists to state. Meaningless unless
	// both fields above are empty.
	refused bool
}

// rootSwapRun is what a whole run of walks against a swapped root produced.
type rootSwapRun struct {
	// err is the first unexpected error any walk returned, and nil when
	// there was none.
	err error
	// unexpected is the first successful walk whose result matched neither
	// unremarkable shape.
	unexpected string
	// matched and refused count the walks that fell into each of the two
	// legitimate outcomes: matched is a walk whose Lstat and whose opened
	// descriptor agreed, refused is one where they did not.
	matched, refused int
	// attempts is how many walks were made in total.
	attempts int
	// rounds is how many swaps the swapping goroutine completed. A run that
	// completed none raced a root nobody was changing and proved nothing.
	rounds int
}

// fold adds one walk's outcome to the run, keeping the first of anything
// that went wrong.
func (run *rootSwapRun) fold(outcome rootSwapOutcome) {
	switch {
	case outcome.err != nil:
		run.err = cmp.Or(run.err, outcome.err)
	case outcome.unexpected != "":
		run.unexpected = cmp.Or(run.unexpected, outcome.unexpected)
	case outcome.refused:
		run.refused++
	default:
		run.matched++
	}
}

// stop reports whether the run has already found something worth failing on,
// so the remaining walks need not be made.
func (run *rootSwapRun) stop() bool {
	return run.err != nil || run.unexpected != ""
}

// classifyRootSwap decides which of the two legitimate outcomes one walk
// fell into, or renders what it did instead.
//
// A walk refused with errRootUnreadable is not inspected further here: this
// fixture's root is never absent and never anything but a directory, so the
// only way this sentinel is reachable at all is the confinement check this
// file exists to state, and every path that returns it already hands back
// the zero walkResult (see walk.go) — a claim scenario 15 already tests
// directly against that same sentinel.
func classifyRootSwap(result walkResult, err error) rootSwapOutcome {
	if err != nil {
		if errors.Is(err, errRootUnreadable) {
			return rootSwapOutcome{refused: true}
		}
		return rootSwapOutcome{err: err}
	}

	// swapWalkedPaths is walk_root_confinement_unix_test.go's own helper,
	// reused rather than restated: both files are package scanner, and it
	// does exactly what this check needs — the relPath of every file the
	// walk would index. Two shapes are legitimate, not one: the swapping
	// goroutine's own film removal and its rename-in of the next occupant
	// are two separate steps (see startRootSwapping), so a walk can land in
	// the moment between them and read root as a real, momentarily empty
	// directory — a state as ordinary as any other point in the swap and no
	// sign that establishment disagreed with itself.
	files := swapWalkedPaths(result)
	validShape := len(files) == 0 || (len(files) == 1 && files[0] == rootSwapFilmName)

	switch {
	case result.truncated:
		return rootSwapOutcome{unexpected: "a walk over a one-file root reported itself truncated"}
	case len(result.retained) != 0:
		return rootSwapOutcome{unexpected: fmt.Sprintf("the walk retained %v, want nothing", result.retained)}
	case len(result.skipped) != 0:
		return rootSwapOutcome{unexpected: fmt.Sprintf("the walk skipped %v, want nothing", result.skipped)}
	case len(result.hiddenDirs) != 0:
		return rootSwapOutcome{unexpected: fmt.Sprintf("the walk recorded hidden directories %v, want none", result.hiddenDirs)}
	case len(result.findings) != 0:
		return rootSwapOutcome{unexpected: fmt.Sprintf("the walk recorded findings %v, want none", result.findings)}
	case !validShape:
		return rootSwapOutcome{unexpected: fmt.Sprintf("the walk indexed %v, want [] or [%s]", files, rootSwapFilmName)}
	}
	return rootSwapOutcome{}
}

// runRootSwapRace walks root from several goroutines at once while its own
// directory is being swapped for a fresh one, and returns what every walk
// produced.
//
// Modeled on walk_root_confinement_unix_test.go's own runSwapRace: one
// fixture per worker built ahead of time, the walking goroutines folding
// their outcomes under one lock, and a select against rootSwapBound so a
// hazard this fixture does not expect to produce — a walk that never
// returns — fails loudly rather than burying the run in the package's own
// timeout.
func runRootSwapRace(t *testing.T, root, staging string) rootSwapRun {
	t.Helper()

	ctx := t.Context()

	type walker struct {
		scanner *Scanner
		lib     library.Library
	}
	walkers := make([]walker, rootSwapWorkers)
	for i := range walkers {
		s, lib, _ := walkFixture(t, root)
		walkers[i] = walker{scanner: s, lib: lib}
	}

	stopSwapping := startRootSwapping(root, staging)

	walked := make(chan rootSwapRun, 1)
	go func() {
		var (
			mu      sync.Mutex
			run     rootSwapRun
			walking sync.WaitGroup
		)

		for _, w := range walkers {
			walking.Add(1)
			go func() {
				defer walking.Done()

				for range rootSwapWalks {
					result, err := w.scanner.walkRoot(ctx, w.lib)
					outcome := classifyRootSwap(result, err)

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

		// The planned total rather than a tally: a worker stops short only
		// once the run already holds something that fails the test.
		run.attempts = rootSwapWorkers * rootSwapWalks
		walked <- run
	}()

	select {
	case run := <-walked:
		run.rounds = stopSwapping()
		return run
	case <-time.After(rootSwapBound):
		rounds := stopSwapping()
		t.Fatalf("%d walks against a root being swapped %d times did not finish within %s — a walk "+
			"parked or looping over this fixture is not expected, so this bound is a safety net "+
			"rather than the guarantee under test",
			rootSwapWorkers*rootSwapWalks, rounds, rootSwapBound)
		return rootSwapRun{}
	}
}

// TestWalkConfinesARootSwappedBetweenLstatAndOpen covers the window between
// the os.Lstat guard rootdir.Open runs for walkRoot and the descriptor
// os.OpenRoot goes on to produce. See scenario 35 in this file's header.
//
// Not parallel, for the reason nothing in this package's walk tests is, and
// with more reason than most: this scenario deliberately runs more walking
// goroutines than a small machine has cores so that one can be preempted
// inside the window, and tests running beside it would be competing for
// exactly the scheduling this is trying to provoke.
func TestWalkConfinesARootSwappedBetweenLstatAndOpen(t *testing.T) {
	// Attributes checked: every walk's error against nil or errRootUnreadable
	// and nothing else, a successful walk's walkResult.files,
	// walkResult.truncated, walkResult.retained, walkResult.skipped,
	// walkResult.hiddenDirs and walkResult.findings, and that the swap really
	// ran rather than quietly giving up.

	base := t.TempDir()
	root := filepath.Join(base, "Filme")
	staging := filepath.Join(base, "staging")
	if err := os.Mkdir(staging, 0o755); err != nil {
		t.Fatalf("staging the swap directory: %v", err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("staging the fixture root: %v", err)
	}

	run := runRootSwapRace(t, root, staging)

	if run.err != nil {
		t.Fatalf("walkRoot() = %v, want nil or errRootUnreadable — this root is never absent and "+
			"never anything but a directory, so no other failure is reachable; an error here means "+
			"the walk's own establishment mistook a live swap for one of those", run.err)
	}
	if run.unexpected != "" {
		t.Fatalf("a walk over the swapped root produced an outcome the fixture does not allow: %s",
			run.unexpected)
	}
	if run.rounds == 0 {
		t.Fatalf("the swapping goroutine completed no rounds at all, so %d walks raced a root "+
			"nobody was changing — every one of them passed without testing anything", run.attempts)
	}

	// Reported rather than asserted on, for walk_root_confinement_unix_test.go's
	// own reason: whether a race is won depends on the scheduler, and a test
	// that demands one be won fails on a quiet machine for no reason. What is
	// asserted above is the invariant that holds however the race falls —
	// every walk either saw one consistent directory throughout its own
	// establishment or was refused, and nothing else in this fixture can
	// produce the refusal, so a nonzero count here is the confinement check
	// actually firing rather than merely compiling.
	t.Logf("%d of %d walks found the root swapped between the Lstat guard and the open, %d saw one "+
		"consistent directory throughout, over %d swaps", run.refused, run.attempts, run.matched, run.rounds)
}
