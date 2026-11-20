// Tests for the wiring between New/NewThumbnailer and the memory-ceiling
// self-check they run when a memory limit is configured (issue #329).
//
// memoryceilingselfcheck_test.go proves what verifyProbeMemoryCeiling and
// verifyExtractMemoryCeiling do once called. What is left, and what this file
// is about, is whether they are called at all: the check exists so that an
// RLIMIT_AS ceiling too tight for the resolved binary to start under is found at
// construction rather than one root at a time, against real files, as
// ErrProbeMemoryLimitFailed. A constructor that skipped it would leave exactly
// the failure #329 exists to prevent, and nothing about that is loud.
//
// The gate is the limit itself: with MemoryLimit left at zero there is no
// trampoline for any real probe either, so there would be nothing to prove. Each
// half below is therefore asserted twice — once with a limit and once without —
// against the same binary, so that "the check ran" and "the check did not run"
// are told apart by the configuration rather than by the fake.
//
// The refusing fake counts its own invocations and fails from the third, which
// pins the order New and NewThumbnailer document: the argv check, then the
// descriptor check, then the ceiling check. A constructor that reordered them
// would fail this test with the wrong sentinel rather than silently, which is
// the point of naming the sentinel in the assertion.
//
// The gate has a second half the limit alone does not describe:
// SkipArgvSelfCheck exempts the ceiling check along with the other two, while
// the resolution of this process's own executable that the trampoline execs
// through sits deliberately outside that gate — the Prober and the Thumbnailer
// need their trampoline whether or not any check ran, and a build that
// moved the resolution inside the gate would leave every skipped-check caller
// with a configured limit it silently never applies. Scenarios 4 and 8 below
// pin both halves at once, against a fake that fails however it is invoked.
//
// Package media, not media_test: the fakes, discardLogger and the argv builders
// are selfcheck_test.go's and memoryceilingselfcheck_test.go's, and the ordering
// this depends on is an internal one. The trampoline reaches the fake because
// this package's own TestMain answers memlimit.Dispatch — see media_test.go.
//
// Scenarios:
//  1. New runs the ceiling check when a limit is configured — checks: that a
//     binary failing only its third invocation fails New with an error unwrapping
//     to ErrProbeMemoryCeilingUnusable, that the binary's own diagnostic is in
//     it, and that no Prober came back
//  2. New skips the ceiling check when no limit is configured — checks: that the
//     same binary constructs cleanly, proving the third invocation never
//     happened
//  3. New accepts a binary that starts cleanly under the ceiling — checks: that
//     the error is nil and a Prober came back, so that scenario 1's refusal is
//     not merely the trampoline failing for every binary
//  4. New skips the ceiling check under SkipArgvSelfCheck yet still arms the
//     trampoline — checks: that construction succeeds against a binary failing
//     from its first invocation, that the fake's invocation file was never
//     written, Prober.trampoline.self, that what it names exists, and
//     Prober.trampoline.limit
//  5. NewThumbnailer runs the ceiling check when a limit is configured — checks:
//     the same attributes as scenario 1 against ErrExtractMemoryCeilingUnusable
//  6. NewThumbnailer skips the ceiling check when no limit is configured —
//     checks: the same attributes as scenario 2
//  7. NewThumbnailer accepts a binary that starts cleanly under the ceiling —
//     checks: the same attributes as scenario 3
//  8. NewThumbnailer skips the ceiling check under SkipArgvSelfCheck yet still
//     arms the trampoline — checks: the same attributes as scenario 4, against
//     Thumbnailer.trampoline.self and Thumbnailer.trampoline.limit
//
// Out of scope:
//   - Real RLIMIT_AS enforcement, which memorylimit_test.go's linux-gated
//     scenarios own against real ffprobe and ffmpeg.
//   - What each check runs, which memoryceilingselfcheck_test.go's scenario 6
//     pins argument by argument.
//   - That a failed resolution of this process's own executable degrades to no
//     ceiling and says so at ERROR (resolveTrampolineSelf's os.Executable
//     branch). Nothing injects a resolver, and neither /proc/self/exe on linux
//     nor os.Executable elsewhere can be made to fail for a live test binary,
//     so the branch — and with it the "no ERROR line when an earlier check
//     fails" property the resolution's position after the argv and descriptor
//     checks buys — is unreachable from here.
package media

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
)

// ceilingLimit is the MemoryLimit every scenario below configures. Any nonzero
// value serves: what is being tested is that a limit was set at all, and the
// fakes never allocate anything.
const ceilingLimit = 64 << 20

// countingBinary writes a #!/bin/sh script that exits cleanly until its
// failFrom'th invocation and fails from there on, printing diagnostic to
// stderr. It returns the script's path and the path it keeps its count at.
//
// The count lives in a file beside the script rather than in the shell, because
// the invocations it has to span are separate processes — and the third of them
// is not even a direct child of this one, being exec'd by memlimit's trampoline
// after it has replaced its own process image. That file not existing is how
// scenarios 4 and 8 state "never invoked at all": a check that ran and had its
// error swallowed is indistinguishable from one that never ran, if the only
// evidence read back is what the constructor returned.
//
// diagnostic is interpolated into a single-quoted sh string with no escaping,
// on the same rule exitingBinary states: a value containing an apostrophe
// breaks the script rather than failing an assertion.
func countingBinary(t *testing.T, name string, failFrom int, diagnostic string) (binary, countPath string) {
	t.Helper()

	dir := t.TempDir()
	countPath = filepath.Join(dir, "invocations")
	binary = filepath.Join(dir, name)

	script := fmt.Sprintf(`#!/bin/sh
runs=$(cat '%[1]s' 2>/dev/null || echo 0)
runs=$((runs+1))
printf '%%s\n' "$runs" > '%[1]s'
if [ "$runs" -ge %[2]d ]; then
	printf '%%s\n' '%[3]s' >&2
	exit 1
fi
exit 0
`, countPath, failFrom, diagnostic)

	fakeexec.WriteScript(t, binary, []byte(script))
	return binary, countPath
}

// assertNeverInvoked fails the test unless countPath does not exist, which for
// a countingBinary means its script never ran: the count file is written on
// every invocation, including the first.
func assertNeverInvoked(t *testing.T, countPath, what string) {
	t.Helper()

	if _, err := os.Stat(countPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat(%s) = %v, want it not to exist: %s, so the binary must never have "+
			"been started at all", countPath, err, what)
	}
}

// assertTrampolineArmed fails the test unless tr.self names an existing file
// and tr.limit is the configured ceiling.
//
// Both fields are asserted because resolveTrampolineSelf returns them as one
// trampoline value: a degraded resolution returns the zero trampoline, and
// Prober.run and Thumbnailer.run gate on its limit alone, so a self that
// survived with a zeroed limit — or a limit that survived with an empty self
// — is a half-applied bound rather than either of the two states this package
// has.
func assertTrampolineArmed(t *testing.T, tr trampoline, constructor string) {
	t.Helper()

	if tr.self == "" {
		t.Errorf("%s left trampoline.self empty, want this process's own executable: the resolution sits "+
			"outside the SkipArgvSelfCheck gate precisely because the trampoline execs through "+
			"it whether or not the construction-time checks ran", constructor)
	} else if _, err := os.Stat(tr.self); err != nil {
		t.Errorf("%s resolved trampoline.self to %q, which os.Stat reports as %v — the trampoline execs "+
			"this path on every run under a limit", constructor, tr.self, err)
	}
	if tr.limit != ceilingLimit {
		t.Errorf("%s carried a trampoline.limit of %d, want %d: skipping the self-checks must not "+
			"also withdraw the bound the caller configured", constructor, tr.limit, uint64(ceilingLimit))
	}
}

// ceilingDiagnostic is what a binary that cannot start under a tight RLIMIT_AS
// actually prints — the loader failing to map a shared object, which is the
// shape #216 named as the risk and #329 turned into a startup check.
const ceilingDiagnostic = "ffmpeg: error while loading shared libraries: libavcodec.so: failed to map segment"

// TestNewRunsTheMemoryCeilingSelfCheck covers scenarios 1 to 4 in the file
// header.
func TestNewRunsTheMemoryCeilingSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("a ceiling the binary cannot start under fails construction", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// ErrProbeMemoryCeilingUnusable, that it carries the binary's own
		// diagnostic, and that no Prober came back with it.
		t.Parallel()

		binary, _ := countingBinary(t, "ffprobe", 3, ceilingDiagnostic)

		prober, err := New(Options{Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit})

		if !errors.Is(err, ErrProbeMemoryCeilingUnusable) {
			t.Fatalf("New() = %v, want it to unwrap to ErrProbeMemoryCeilingUnusable: a ceiling "+
				"too tight for ffprobe to start under otherwise surfaces one root at a time, as "+
				"ErrProbeMemoryLimitFailed against real files, for as long as it stays wrong "+
				"(issue #329)", err)
		}
		if !strings.Contains(err.Error(), "failed to map segment") {
			t.Errorf("New() = %v, want the message to carry the binary's own diagnostic — it is "+
				"what tells an operator to widen the ceiling rather than pin a different build", err)
		}
		if prober != nil {
			t.Error("New() returned a Prober alongside its error, want nil: a Prober that cannot " +
				"run ffprobe would fail every file in the library identically")
		}
	})

	t.Run("no configured limit runs no ceiling check", func(t *testing.T) {
		// Attributes checked: the error New returns for the identical binary
		// with MemoryLimit left at zero, and that a Prober came back.
		//
		// The same fake that fails above constructs here, which can only happen
		// if its third invocation never took place: with no limit configured
		// there is no trampoline for a real probe either, so there is nothing
		// the check would prove.
		t.Parallel()

		binary, _ := countingBinary(t, "ffprobe", 3, ceilingDiagnostic)

		prober, err := New(Options{Binary: binary, Logger: discardLogger()})

		if err != nil {
			t.Fatalf("New() = %v, want nil: with no memory limit configured the ceiling check "+
				"must not run, and this fake only fails once it has been invoked a third time", err)
		}
		if prober == nil {
			t.Error("New() = nil, nil, want a Prober")
		}
	})

	t.Run("a binary that starts under the ceiling constructs", func(t *testing.T) {
		// Attributes checked: the error and the Prober, for a fake that exits
		// cleanly however it is invoked.
		//
		// Without this, the refusal above would be satisfied by a trampoline
		// that failed for every binary there is.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffprobe", "", "", 0)

		prober, err := New(Options{Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit})

		if err != nil {
			t.Fatalf("New() = %v, want nil: the fake exits 0 for any argv, trampolined or not", err)
		}
		if prober == nil {
			t.Error("New() = nil, nil, want a Prober")
		}
	})

	t.Run("skipping the self-checks skips the ceiling check but still arms the trampoline", func(t *testing.T) {
		// Attributes checked: the error and Prober New returned, that the fake's
		// invocation file was never written, Prober.trampoline.self, that what
		// it names exists, and Prober.trampoline.limit.
		//
		// failFrom 1 rather than 3: this fake fails however it is invoked, so
		// no check of any kind can have run against it if construction
		// succeeded. The scenarios above cannot say this — their fake answers
		// the first two checks cleanly by design, so "the ceiling check was
		// skipped" is all they can distinguish.
		t.Parallel()

		binary, countPath := countingBinary(t, "ffprobe", 1, ceilingDiagnostic)

		prober, err := NewForTest(Options{
			Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit,
		})

		if err != nil {
			t.Fatalf("NewForTest() = %v, want nil: Options.SkipArgvSelfCheck exempts the ceiling "+
				"check along with the argv and descriptor checks, and this fake fails every "+
				"invocation there is", err)
		}
		if prober == nil {
			t.Fatal("NewForTest() = nil, nil, want a Prober")
		}
		assertNeverInvoked(t, countPath, "Options.SkipArgvSelfCheck was set")
		assertTrampolineArmed(t, prober.trampoline, "NewForTest()")
	})
}

// TestNewThumbnailerRunsTheMemoryCeilingSelfCheck covers scenarios 5 to 8 in
// the file header.
func TestNewThumbnailerRunsTheMemoryCeilingSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("a ceiling the binary cannot start under fails construction", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// ErrExtractMemoryCeilingUnusable, that it carries the binary's own
		// diagnostic, and that no Thumbnailer came back with it.
		t.Parallel()

		binary, _ := countingBinary(t, "ffmpeg", 3, ceilingDiagnostic)

		thumbnailer, err := NewThumbnailer(ThumbnailOptions{
			Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit,
		})

		if !errors.Is(err, ErrExtractMemoryCeilingUnusable) {
			t.Fatalf("NewThumbnailer() = %v, want it to unwrap to "+
				"ErrExtractMemoryCeilingUnusable (issue #329)", err)
		}
		if !strings.Contains(err.Error(), "failed to map segment") {
			t.Errorf("NewThumbnailer() = %v, want the message to carry the binary's own "+
				"diagnostic", err)
		}
		if thumbnailer != nil {
			t.Error("NewThumbnailer() returned a Thumbnailer alongside its error, want nil")
		}
	})

	t.Run("no configured limit runs no ceiling check", func(t *testing.T) {
		// Attributes checked: the error and the Thumbnailer, for the identical
		// binary with MemoryLimit left at zero.
		t.Parallel()

		binary, _ := countingBinary(t, "ffmpeg", 3, ceilingDiagnostic)

		thumbnailer, err := NewThumbnailer(ThumbnailOptions{Binary: binary, Logger: discardLogger()})

		if err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: with no memory limit configured the "+
				"ceiling check must not run", err)
		}
		if thumbnailer == nil {
			t.Error("NewThumbnailer() = nil, nil, want a Thumbnailer")
		}
	})

	t.Run("a binary that starts under the ceiling constructs", func(t *testing.T) {
		// Attributes checked: the error and the Thumbnailer, for a fake that
		// exits cleanly however it is invoked.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)

		thumbnailer, err := NewThumbnailer(ThumbnailOptions{
			Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit,
		})

		if err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: the fake exits 0 for any argv", err)
		}
		if thumbnailer == nil {
			t.Error("NewThumbnailer() = nil, nil, want a Thumbnailer")
		}
	})

	t.Run("skipping the self-checks skips the ceiling check but still arms the trampoline", func(t *testing.T) {
		// Attributes checked: the error and Thumbnailer NewThumbnailer
		// returned, that the fake's invocation file was never written,
		// Thumbnailer.trampoline.self, that what it names exists, and
		// Thumbnailer.trampoline.limit. See the probe-side scenario for why the fake
		// fails from its first invocation here.
		t.Parallel()

		binary, countPath := countingBinary(t, "ffmpeg", 1, ceilingDiagnostic)

		thumbnailer, err := NewThumbnailerForTest(ThumbnailOptions{
			Binary: binary, Logger: discardLogger(), MemoryLimit: ceilingLimit,
		})

		if err != nil {
			t.Fatalf("NewThumbnailerForTest() = %v, want nil: ThumbnailOptions.SkipArgvSelfCheck "+
				"exempts the ceiling check along with the argv and descriptor checks, and this "+
				"fake fails every invocation there is", err)
		}
		if thumbnailer == nil {
			t.Fatal("NewThumbnailerForTest() = nil, nil, want a Thumbnailer")
		}
		assertNeverInvoked(t, countPath, "ThumbnailOptions.SkipArgvSelfCheck was set")
		assertTrampolineArmed(t, thumbnailer.trampoline, "NewThumbnailerForTest()")
	})
}
