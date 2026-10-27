//go:build unix

// Tests for the interval between enterRoot's own check of a configured root's
// path and the descriptor os.OpenRoot goes on to produce for it — the root-level
// counterpart of the window openInRoot already closes for the file beneath it by
// statting the descriptor it opened.
//
// A separate file, and build-tagged, because the fixture alternates the root's
// own directory in place with rename(2) from a second goroutine while several
// others serve from it, and only a live race can land inside a window this
// narrow: a check on the root's path and the open behind os.OpenRoot, with
// nothing between them that yields deliberately. Modeled on the scanner's
// walk_root_swap_unix_test.go, which states the same guard for walkRoot.
//
// Package streaming_test: nothing here needs an unexported name. The window is
// reached the way a request reaches it — a correctly signed token for a title
// whose root is being swapped — and the harness lives in streamer_test.go, with
// the signing key in token_test.go.
//
// The shape of the fixture, and why it needs no symbolic link. Two real
// directories can be swapped atomically with one rename(2), each holding the
// identical film, so a request landing on either side of the swap plays the same
// bytes and cannot be told which occupant it saw. The one moment between the
// outgoing occupant's film being removed and the incoming occupant's rename
// landing reads as a root with the film missing, which is ErrFileGone for an
// ordinary reason. So exactly two outcomes are legitimate: the fixture bytes, or
// ErrFileGone with nothing written. Anything else — another error, a partial or
// different body, bytes alongside a refusal — is a failure this fixture cannot
// produce legitimately. What it cannot catch is a missing guard: with identical
// occupants, a request that opened the swapped-in directory serves the same
// bytes as one that did not, so this states the invariant around the guard
// rather than the guard itself. root_internal_unix_test.go's scenario 6 holds
// the comparison to account deterministically.
//
// Scenarios, numbered on from roots_unix_test.go's:
//  5. a configured root swapped for a different real directory while requests
//     are being served is either served whole or refused — checks: every
//     Serve's error against nil or ErrFileGone and nothing else, a successful
//     Serve's body against the fixture bytes, a refused Serve's body against
//     nothing, and that the swap really ran rather than quietly giving up
//
// Out of scope:
//   - A root replaced by a symbolic link, which scenario 4 in
//     roots_unix_test.go states deterministically; os.SameFile compares device
//     and inode, not file type, so a directory swap exercises the identical
//     comparison without a remove-then-create absence window.
//   - Demanding that a refusal actually be observed on a given run: whether the
//     race is won depends on the scheduler. The count is logged instead.
//   - Telling a refusal from the guard apart from a refusal for the momentarily
//     missing film. Both are ErrFileGone by design — a caller learns whether it
//     can play the title and nothing more about the mount — so this states the
//     invariant that holds however the race falls rather than proving the guard
//     fired.
package streaming_test

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// rootSwapBound is how long a whole run of requests against a root being
// swapped is given to finish.
//
// Nothing here can park a request — the film is always a regular file or
// absent — so a run approaching this is not expected; a live race gets a wall
// clock of its own anyway, so a hang fails loudly rather than in the package's
// own timeout.
const rootSwapBound = 30 * time.Second

// rootSwapServes is how many requests each worker races against the swapping
// goroutine. Fewer than the scanner's walks per worker, because every request
// here also makes its index queries, but enough that a window a handful of
// syscalls wide gets landed in on an ordinary machine.
const rootSwapServes = 300

// rootSwapWorkers is how many goroutines serve at once — more than one core can
// run, so one can be preempted between the root check and the open, holding the
// window open by scheduling rather than luck. The same count the scanner's
// walk_root_swap_unix_test.go uses for the same reason.
const rootSwapWorkers = 4

// rootSwapFilmName is the one file every occupant directory holds, under the
// relative path the index records for the title.
const rootSwapFilmName = "Film.mp4"

// buildRootSwapOccupant writes a fresh directory at dir holding the film with
// exactly content, ready to be renamed over the configured root. dir must not
// exist yet. It returns an error rather than failing the test because the
// swapping goroutine calls it, and only the test goroutine may call Fatal.
func buildRootSwapOccupant(dir string, content []byte) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, rootSwapFilmName), content, 0o644)
}

// startRootSwapping alternates the directory standing at root for a fresh one
// holding content, in its own goroutine, and returns a function that stops it
// and reports how many swaps it completed.
//
// Each round builds the next occupant under staging, removes the current
// occupant's film from root — rename(2) refuses to replace a non-empty
// directory — and only then renames the next occupant over root, atomically.
// Building under staging rather than at root is what keeps a failed build from
// leaving a half-written directory where requests are being served.
//
// syscall.Rename rather than os.Rename: os.Rename refuses portably when the
// destination is an existing directory, a guard for platforms that cannot
// replace one atomically, while POSIX rename(2) does so as long as the
// destination is empty, which root is by then.
//
// staging must be on the same filesystem as root, or every rename fails with
// EXDEV. Only the test goroutine may call Fatal, so any failure here ends the
// loop quietly; the round count is what makes an early exit visible. The
// returned function must be called exactly once, since it closes the stop
// channel.
func startRootSwapping(root, staging string, content []byte) func() int {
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
			if err := buildRootSwapOccupant(next, content); err != nil {
				return
			}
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

// rootSwapRun is what a whole run of requests against a swapped root produced.
type rootSwapRun struct {
	// unexpected renders the first request whose outcome was neither of the
	// two legitimate ones, and is empty when there was none.
	unexpected string
	// served and refused count the requests that fell into each legitimate
	// outcome: the fixture bytes in full, or ErrFileGone with nothing written.
	served, refused int
	// attempts is how many requests were planned in total.
	attempts int
	// rounds is how many swaps the swapping goroutine completed. A run with
	// none raced a root nobody was changing and proved nothing.
	rounds int
}

// classifyRootSwapServe renders one request's outcome when it was neither
// legitimate one, and reports whether it was a refusal otherwise.
//
// The two legitimate outcomes are ErrFileGone with an empty body and nil with
// a body equal to content. ErrFileGone after any bytes counts as unexpected,
// because it breaks Serve's own promise that every error is raised before a
// byte is written.
func classifyRootSwapServe(body []byte, err error, content []byte) (unexpected string, refused bool) {
	switch {
	case errors.Is(err, streaming.ErrFileGone):
		if len(body) != 0 {
			return fmt.Sprintf("Serve() returned ErrFileGone after writing %d bytes", len(body)), false
		}
		return "", true
	case err != nil:
		return fmt.Sprintf("Serve() = %v, want nil or ErrFileGone", err), false
	case !bytes.Equal(body, content):
		return fmt.Sprintf("Serve() wrote %d bytes that are not the %d-byte fixture", len(body), len(content)), false
	}
	return "", false
}

// runRootSwapRace serves token from several goroutines at once while root's
// own directory is being swapped, and returns what every request produced.
//
// The workers fold their outcomes under one lock and stop at the first
// unexpected one, and a select against rootSwapBound turns a request that never
// returns into a failure of its own. On that failure the workers are told to
// abandon the run before the next request, so none starts against an index the
// test's cleanup is closing; a request already parked inside Serve cannot be
// recalled, and is what the failure reports.
//
// root must already hold an occupant built from content, and token must name
// the film inside it; staging is handed to startRootSwapping and carries its
// same-filesystem requirement.
func runRootSwapRace(t *testing.T, stream *streaming.Streamer, token, root, staging string, content []byte) rootSwapRun {
	t.Helper()

	stopSwapping := startRootSwapping(root, staging, content)

	abandon := make(chan struct{})
	finished := make(chan rootSwapRun, 1)
	go func() {
		var (
			mu      sync.Mutex
			run     rootSwapRun
			serving sync.WaitGroup
		)

		for range rootSwapWorkers {
			serving.Add(1)
			go func() {
				defer serving.Done()

				for range rootSwapServes {
					select {
					case <-abandon:
						return
					default:
					}

					rec, err := serve(t, stream, token, nil)
					unexpected, refused := classifyRootSwapServe(rec.Body.Bytes(), err, content)

					mu.Lock()
					switch {
					case unexpected != "":
						run.unexpected = cmp.Or(run.unexpected, unexpected)
					case refused:
						run.refused++
					default:
						run.served++
					}
					stop := run.unexpected != ""
					mu.Unlock()

					if stop {
						return
					}
				}
			}()
		}
		serving.Wait()

		run.attempts = rootSwapWorkers * rootSwapServes
		finished <- run
	}()

	select {
	case run := <-finished:
		run.rounds = stopSwapping()
		return run
	case <-time.After(rootSwapBound):
		close(abandon)
		rounds := stopSwapping()
		t.Fatalf("%d requests against a root being swapped %d times did not finish within %s",
			rootSwapWorkers*rootSwapServes, rounds, rootSwapBound)
		return rootSwapRun{}
	}
}

// TestServeUnderARootSwappedMidRequest covers requests landing in the window
// between enterRoot's check of a configured root's own path and the descriptor
// os.OpenRoot produces. See scenario 5 in this file's header.
//
// Not parallel: it deliberately runs several serving goroutines beside the
// swapping one so one can be preempted inside the window, and parallel tests
// beside it would compete for exactly that scheduling.
func TestServeUnderARootSwappedMidRequest(t *testing.T) {
	// Attributes checked: every Serve's error against nil or ErrFileGone and
	// nothing else, a successful Serve's body against the fixture bytes, a
	// refused Serve's body against nothing, and the swap's round count.

	base := t.TempDir()
	root := filepath.Join(base, "Filme")
	staging := filepath.Join(base, "staging")
	if err := os.Mkdir(staging, 0o755); err != nil {
		t.Fatalf("staging the swap directory: %v", err)
	}

	content := mediaBytes(4096)
	if err := buildRootSwapOccupant(root, content); err != nil {
		t.Fatalf("staging the configured root: %v", err)
	}

	db := openIndex(t)
	lib := seedRoot(t, db, root)
	movie := indexMovie(t, db, lib, indexFile(t, db, lib, rootSwapFilmName, true, nil), "Ein Film")
	stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

	// Minted before the swap starts, while the film is certainly there: Issue
	// refuses a missing file, and a race that began with a failed Issue would
	// test nothing.
	grant, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
	if err != nil {
		t.Fatalf("Issue() before the swap = %v, want a grant", err)
	}
	token := strings.TrimPrefix(grant.URL, "/stream/")

	run := runRootSwapRace(t, stream, token, root, staging, content)

	if run.unexpected != "" {
		t.Fatalf("a request against the swapped root produced an outcome the fixture does not allow: %s",
			run.unexpected)
	}
	if run.rounds == 0 {
		t.Fatalf("the swapping goroutine completed no rounds, so %d requests raced a root nobody "+
			"was changing", run.attempts)
	}

	// Logged rather than asserted: whether the race is won depends on the
	// scheduler, and a refusal from the guard and one for the momentarily missing
	// film are the same ErrFileGone, so the count cannot show the guard fired.
	t.Logf("%d of %d requests were refused with ErrFileGone, %d served the fixture in full, over %d swaps",
		run.refused, run.attempts, run.served, run.rounds)
}
