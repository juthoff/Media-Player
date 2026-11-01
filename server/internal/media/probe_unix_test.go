//go:build unix

// Tests for what internal/media.Probe does when the name it is given resolves
// to something other than a regular file.
//
// A separate file, and build-tagged, because staging these entries needs
// syscall.Mkfifo and os.Symlink — neither of which compiles or behaves the same
// way on Windows, so TestMain's runtime skip would come too late to help. The
// rest of the package's scenarios live in probe_test.go and stage nothing but
// ordinary files.
//
// The mount is writable by every machine on the share, so an entry the walk
// classified as a file can be a directory, a symbolic link or a named pipe by
// the time the probe reaches it. The last of those is the one that costs
// something: open(2) on a named pipe with no writer waits, and no context
// cancels a thread parked in the kernel.
//
// Package media_test: see media_test.go, which holds the fake ffprobe and the
// helpers used below.
//
// Scenarios:
//  9. nothing but a regular file is probed, whatever the name points at —
//     checks, per entry: that the error unwraps to ErrNotRegularFile, that the
//     fake ffprobe recorded no argv, and that the error text names neither the
//     root nor the entry; entries cover a named pipe, a symbolic link out of
//     the root as the final component, one pointing back inside it, a
//     directory, an intermediate directory component replaced by a symlink out
//     of the root, and one replaced by a regular file
//  10. a named pipe in place of a file does not outlive the probe's deadline —
//     checks: that every error from a long run against a name being swapped
//     between a regular file and a named pipe is nil or ErrNotRegularFile, and
//     that the run finishes inside a bound the test sets
//  11. a directory component that is a symbolic link back inside the root is
//     followed, and the file beneath it probes like any other — checks: every
//     field of the returned Info, and that ffprobe was started
//
// Out of scope:
//   - Device nodes and sockets. Both are refused by the same Mode().IsRegular()
//     test as the entries below, and staging a device node needs root.
//   - The scanner's disposition for these errors — that a file keeps its row and
//     gains a report entry — which internal/scanner asserts against its own
//     index.
package media_test

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// probeBound is how long the substitution race below is given to finish.
//
// Generous by a wide margin: the run it bounds takes under three seconds on a
// quiet machine. Anything approaching this is a probe parked in the kernel on a
// pipe with no writer, which is the regression the scenario exists to catch —
// and which without a bound would hang until the whole package's timeout
// expired.
const probeBound = 60 * time.Second

// substitutionProbes is how many probes each worker races against the renaming
// goroutine.
//
// The window the scenario is aiming at is the two syscalls between the check and
// the open, so a single probe would practically never land in it. This number
// was chosen by measurement rather than by taste: against a build whose open
// carried no O_NONBLOCK, three hundred probes on one goroutine caught the
// regression about one run in five, and this many across substitutionWorkers
// catches it on every run measured while costing a couple of seconds.
const substitutionProbes = 3000

// substitutionWorkers is how many goroutines probe at once.
//
// More than one for two reasons. It multiplies the attempts a run makes without
// multiplying the wall clock; and with more probes in flight than the machine
// has cores, a goroutine can be preempted between the check and the open, which
// is the window itself held open by the scheduler.
const substitutionWorkers = 4

// probeRun is what a run of probes against a name being substituted produced:
// the first error that was neither nil nor the expected refusal, and how often
// the expected refusal came back.
type probeRun struct {
	// err is the first unexpected error, and nil when there was none.
	err error
	// refused counts the probes that found something other than a regular file.
	refused int
	// attempts is how many probes were made in total.
	attempts int
}

// mkfifo creates a named pipe at path, failing the test rather than the
// scenario.
func mkfifo(t *testing.T, path string) {
	t.Helper()

	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatalf("creating a named pipe at %s: %v", path, err)
	}
}

// symlink creates a symbolic link at path pointing at target.
func symlink(t *testing.T, target, path string) {
	t.Helper()

	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("linking %s to %s: %v", path, target, err)
	}
}

// TestProbeEntryKind covers the entries that are not files. See scenario 9 in
// the file header.
func TestProbeEntryKind(t *testing.T) {
	t.Parallel()

	// One root holding all four, built once: the scenarios read it and never
	// write to it, and building four roots would say nothing extra.
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Geheim.mp4")
	writeFile(t, outside, notMP4)
	writeFile(t, filepath.Join(root, "Manitu.mp4"), notMP4)

	mkfifo(t, filepath.Join(root, "Pfeife.mp4"))
	symlink(t, outside, filepath.Join(root, "Ausbruch.mp4"))
	symlink(t, "Manitu.mp4", filepath.Join(root, "Verweis.mp4"))
	if err := os.Mkdir(filepath.Join(root, "Staffel 01.mp4"), 0o755); err != nil {
		t.Fatalf("creating a directory named like a media file: %v", err)
	}

	outsideDir := t.TempDir()
	writeFile(t, filepath.Join(outsideDir, "Folge.mp4"), notMP4)
	symlink(t, outsideDir, filepath.Join(root, "Aussenlager"))

	writeFile(t, filepath.Join(root, "Mauer"), notMP4)

	tests := []struct {
		name    string
		relPath string
	}{
		{
			name:    "a named pipe, which open(2) would otherwise wait on for a writer",
			relPath: "Pfeife.mp4",
		},
		{
			name:    "a symbolic link pointing out of the root",
			relPath: "Ausbruch.mp4",
		},
		{
			// The load-bearing one. os.Root refuses a link that leaves the root
			// but follows one that lands back inside it, so this entry would be
			// opened and probed as its target if the Lstat before the open ever
			// went away — and what the walk classified was a regular file, so a
			// link in its place is a substitution somebody with write access made.
			name:    "a symbolic link pointing back inside the root, which os.Root would follow",
			relPath: "Verweis.mp4",
		},
		{
			name:    "a directory carrying an indexed extension",
			relPath: "Staffel 01.mp4",
		},
		{
			// Not the last component: os.Root refuses the escape as it resolves
			// "Aussenlager", carrying neither ErrNotRegularFile nor an fs sentinel
			// of its own — openInRoot's escapesRoot is what folds this into the
			// same error as the entries above (issue #96).
			name:    "an intermediate directory component replaced by a symlink out of the root",
			relPath: "Aussenlager/Folge.mp4",
		},
		{
			// Not the last component either, but ENOTDIR rather than an escape:
			// os.Root has nothing to resolve "Folge.mp4" against once "Mauer" is
			// a regular file, and openInRoot's intermediateNotDir is what folds
			// this into the same error as the entries above (issue #326).
			name:    "an intermediate directory component replaced by a regular file",
			relPath: "Mauer/Folge.mp4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to ErrNotRegularFile,
			// that the fake ffprobe recorded no argv, and that the error text
			// names neither the root nor the entry.
			t.Parallel()

			fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
			_, err := fake.prober.Probe(t.Context(), root, tc.relPath)
			if !errors.Is(err, media.ErrNotRegularFile) {
				t.Fatalf("Probe() = %v, want it to unwrap to ErrNotRegularFile — the scanner tells "+
					"a substituted entry apart from a broken file on this sentinel alone", err)
			}
			// The name never reaching a child process is the guarantee, not an
			// optimisation: ffprobe given the name of a link out of the root would
			// read whatever it points at, and print its diagnostics about it.
			if args := fake.arguments(t); args != nil {
				t.Errorf("ffprobe ran with %v, want it never to have been started", args)
			}
			// This error becomes an unmatched_file row the contract serves.
			if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), tc.relPath) {
				t.Errorf("Probe() error = %q, want it to disclose neither the root %q nor the entry %q",
					err.Error(), root, tc.relPath)
			}
		})
	}
}

// TestProbeIntermediateLinkInsideRoot covers the admitted side of the boundary
// TestProbeEntryKind's last entry sits on. See scenario 11 in the file header.
func TestProbeIntermediateLinkInsideRoot(t *testing.T) {
	// Attributes checked: every field of the returned Info, and that the fake
	// ffprobe did record an argv.
	t.Parallel()

	// The counterpart to "an intermediate directory component replaced by a
	// symlink out of the root", and what keeps that refusal a statement about
	// leaving the library rather than about symbolic links. os.Root resolves a
	// link that lands back inside itself and refuses only the escape, and the
	// stricter rule the Lstat states — no link at all — is held against the last
	// component alone. So a household that arranges its library with links of
	// its own, a season folder standing where the files really sit, goes on
	// being indexed.
	//
	// Without this, issue #96's fix could be tightened into refusing every
	// intermediate link and nothing in this package would notice: every other
	// scenario stages either an escape or no link at all, and a library that
	// stopped being readable would be discovered by the household rather than
	// by the suite.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Serie"), 0o755); err != nil {
		t.Fatalf("creating the directory the link points at: %v", err)
	}
	writeFile(t, filepath.Join(root, "Serie", "Manitu.mp4"), notMP4)
	// Relative, so it resolves against its own directory and stays inside the
	// root however the temporary directory is named.
	symlink(t, "Serie", filepath.Join(root, "Staffel 01"))

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	got, err := fake.prober.Probe(t.Context(), root, "Staffel 01/Manitu.mp4")
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: os.Root refuses a component "+
			"that leaves the root, not one that stays inside it", err)
	}
	checkInfo(t, got, media.Info{
		Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
		DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
		VideoStreamIndex: ptr(0),
		BitrateBps:       ptr(int64(222536)), Playable: true,
		AudioTracks: []media.AudioTrack{aacTrack(1)},
	})
	// The whole Info above could be produced by a probe that never happened only
	// if the fake's document arrived from somewhere else, which it cannot — but
	// the argv is what says a child was forked for this file, which is the
	// difference between "admitted" and "refused quietly".
	if args := fake.arguments(t); args == nil {
		t.Error("ffprobe never ran, want it started for a file the root does contain")
	}
}

// TestProbeNamedPipeRace covers the window between the check and the open. See
// scenario 10 in the file header.
func TestProbeNamedPipeRace(t *testing.T) {
	// Attributes checked: every error the run produces, which must be nil or
	// ErrNotRegularFile, and that the run finishes inside probeBound.
	t.Parallel()

	// A race rather than a staged pipe, because a pipe that is already there is
	// caught by the Lstat and proves nothing about the open that follows it. What
	// this scenario is aiming at is the interval between the two: the entry is a
	// regular file when it is checked and a named pipe by the time it is opened,
	// which is what O_NONBLOCK and the stat on the descriptor exist for.
	//
	// rename(2) is atomic, so the visible name resolves to one or the other at
	// every instant and never to nothing. Each round builds its replacement under
	// a hidden name first — a hard link to the original for the file, a fresh pipe
	// for the pipe — and renames it over: moving the visible entry away to make
	// room would leave a moment where it is absent, and absent is a third answer
	// the scenario is not about.
	root := t.TempDir()
	const name = "Manitu.mp4"
	visible := filepath.Join(root, name)
	staging := filepath.Join(root, ".staging")
	// Inside the root, so that the hard link below is certain to be on the same
	// filesystem as the name it replaces. Probe is asked about one name and never
	// walks, so a hidden sibling is invisible to the scenario.
	original := filepath.Join(root, ".original")

	writeFile(t, original, notMP4)
	writeFile(t, visible, notMP4)

	// The timeout is deliberately loose — tied to probeBound itself rather than
	// an independent constant, so it can never fire before the bound that
	// actually governs this test does. It bounds the ffprobe run and the box
	// walk and can do nothing about an open parked in the kernel, so tightening
	// it below probeBound would only reintroduce the failure this pairing
	// exists to prevent: four goroutines fork against a fifth renaming as fast
	// as the filesystem allows, every other scenario in this package is running
	// beside them, and a real ffprobe process under that load can take longer
	// than a fixed handful of seconds to so much as start. A prior fixed 10s
	// value was observed to fail this way on a loaded machine (issue #161).
	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, timeout: probeBound})

	swapping := make(chan struct{})
	swapped := make(chan struct{})
	// rounds is how many substitutions the swapper completed. Only the test
	// goroutine may call Fatal, so a staging failure can only end the loop
	// quietly — and a loop that ended on round three leaves the remaining probes
	// racing a file nobody is swapping, which passes while proving nothing.
	// Reporting the count is what makes that visible rather than silent.
	rounds := make(chan int, 1)
	go func() {
		round := 0
		defer func() {
			rounds <- round
			close(swapped)
		}()

		for ; ; round++ {
			select {
			case <-swapping:
				return
			default:
			}

			if round%2 == 0 {
				if err := syscall.Mkfifo(staging, 0o644); err != nil {
					return
				}
			} else if err := os.Link(original, staging); err != nil {
				return
			}
			if err := os.Rename(staging, visible); err != nil {
				return
			}
		}
	}()

	probed := make(chan probeRun, 1)
	go func() {
		var (
			mu       sync.Mutex
			run      probeRun
			probing  sync.WaitGroup
			attempts = substitutionWorkers * substitutionProbes
		)

		for range substitutionWorkers {
			probing.Add(1)
			go func() {
				defer probing.Done()

				for range substitutionProbes {
					_, err := fake.prober.Probe(t.Context(), root, name)

					mu.Lock()
					switch {
					case err == nil:
					case errors.Is(err, media.ErrNotRegularFile):
						run.refused++
					default:
						run.err = cmp.Or(run.err, err)
					}
					stop := run.err != nil
					mu.Unlock()

					if stop {
						return
					}
				}
			}()
		}
		probing.Wait()

		// The planned total rather than a tally: a worker stops short only when
		// run.err is set, and that path fails the test before this is reported.
		run.attempts = attempts
		probed <- run
	}()

	select {
	case run := <-probed:
		close(swapping)
		<-swapped
		if run.err != nil {
			t.Fatalf("Probe() = %v, want nil or ErrNotRegularFile — the name resolves to a "+
				"regular file or to a named pipe and to nothing else", run.err)
		}
		// Reported rather than asserted on, so that a run which never met the pipe
		// is visible in the output instead of being indistinguishable from one
		// that met it every time. The substitution count is here for the same
		// reason: a swapper that gave up early is the one way this scenario can
		// pass without having tested anything.
		t.Logf("%d of %d probes found a named pipe where the name had been a file, over %d substitutions",
			run.refused, run.attempts, <-rounds)
	case <-time.After(probeBound):
		// The probes are deliberately not recovered from: one that opened the pipe
		// without O_NONBLOCK is parked in the kernel with nothing to interrupt it,
		// so those goroutines are left where they are and the process is failed
		// rather than waited on. The swapper is not parked, though, and stopping it
		// is what keeps it from staging pipes into the temporary directory while
		// cleanup is removing it — which would bury this failure under an unrelated
		// RemoveAll error.
		close(swapping)
		<-swapped
		t.Fatalf("%d probes against a name being substituted did not finish within %s — a probe "+
			"blocked in open(2) on a named pipe holds its slot until the process restarts",
			substitutionWorkers*substitutionProbes, probeBound)
	}

	// Whether any probe actually landed inside the window is deliberately not
	// asserted. It depends on the scheduler, and a test demanding that a race be
	// won is a test that fails on a quiet machine for no reason. What is asserted
	// is the invariant that holds either way.
}
