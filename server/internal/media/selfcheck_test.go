// Tests for the descriptor half of selfcheck.go: runDescriptorSelfCheck, and
// the two checks built on it that New and NewThumbnailer run once at
// construction — verifyProbeDescriptor and verifyExtractDescriptor (issues
// #324 and #332).
//
// What these three exist to catch is a deployment where /dev/fd does not
// resolve, so that ffprobe cannot open probeDescriptorPath at all and fails
// every probe in a library identically with a populated -show_error object.
// The asymmetry that makes them worth testing carefully is that only one shape
// of failure is a rejection: the throwaway file the check hands the child holds
// four zero bytes, so a healthy binary is *expected* to fail on the content and
// that failure must not stop construction. A check that rejected on any
// non-zero exit would refuse to boot on every machine, and one that rejected on
// none would be inert — every scenario below is chosen so that one of those two
// mistakes fails it.
//
// Package media, not media_test: all three are unexported. The exported
// consequences — New and NewThumbnailer refusing to construct, Probe
// reclassifying the same shape at runtime — are asserted from outside the
// package in descriptorunusable_test.go, which is the file to read for what a
// caller sees. This one is about the mechanism underneath.
//
// A #!/bin/sh script written into t.TempDir() stands in for ffprobe and ffmpeg,
// the same mechanism media_test.go's own fake harness uses and for the same
// reason: what is being tested is how a real child process's exit status,
// stdout and stderr are read, so replacing the child with an interface would
// replace the part being relied on. The two scenarios that run the machine's
// real ffprobe and ffmpeg skip when those are not on PATH, following
// integration_test.go's requireTools.
//
// Scenarios:
//  1. the throwaway file arrives at fd 3, readable from the start — checks: the
//     child's own byte count of /dev/fd/3 on stdout (4), the stderr returned,
//     timedOut, and err. Falsifiable twice over: a build that stopped setting
//     cmd.ExtraFiles leaves the child unable to open it at all, and one that
//     stopped rewinding the file leaves it reading zero bytes past the four just
//     written
//  2. a binary that exits non-zero is reported as a failed run, not a timeout —
//     checks: err, timedOut, and that stdout and stderr are still returned so
//     the callers have something to inspect
//  3. a binary that never answers is reported as a timeout — checks: timedOut,
//     and that err unwraps to context.DeadlineExceeded
//  4. the builder's program runs with the builder's argv — checks: the number
//     of times the builder is called (once), the operand it is handed
//     (probeDescriptorPath), the argv the program the builder named recorded
//     (["--wrapped", probeDescriptorPath]), and err. The builder returns a fake
//     of its own standing in for a memory-limit trampoline's program, so a
//     runner that exec'd anything but the builder's program, or built the
//     program and the argv from two separate calls, fails it (#837)
//  5. verifyProbeDescriptor accepts a binary that exits cleanly — checks: the
//     returned error is nil
//  6. verifyProbeDescriptor accepts every failure that is not a failed open —
//     checks: the returned error is nil for an ordinary -show_error content
//     refusal, for output that is not JSON at all, for JSON carrying no error
//     object, and for each of AVERROR(ENOENT) and AVERROR(EACCES)'s code
//     under an unrelated message and message under an unrelated code — the
//     pairing itself, including the cross between the two, is errors_test.go's
//     TestDescriptorOpenFailed's to prove, since this check only ever
//     delegates to descriptorOpenFailed
//  7. verifyProbeDescriptor rejects ffprobe's own failed-open shapes — checks:
//     for both AVERROR(ENOENT) and AVERROR(EACCES), that the error unwraps to
//     ErrProbeDescriptorUnusable, and that its message carries ffprobe's own
//     -show_error text
//  8. verifyProbeDescriptor rejects a binary that never answers — checks: the
//     error unwraps to ErrProbeDescriptorUnusable and to context.DeadlineExceeded
//  9. verifyProbeDescriptor runs probeArgs(probeDescriptorPath) unmodified —
//     checks: the argv the child recorded, element by element, against
//     probeArgs(probeDescriptorPath), and that the operand is its last element.
//     What this check proves is that the operand resolves, so narrowing the argv
//     the way verifyProbeArgv narrows probeArgs would silently test a different
//     command line than the one every real probe runs
//  10. verifyExtractDescriptor accepts a clean exit and every failure that is not
//     a failed open — checks: the returned error is nil for a clean exit, for an
//     ordinary refusal, for empty stderr, and for a stderr whose *later* line
//     carries the failed-open wording — the check reads the first line only, and
//     that bound is pinned rather than assumed
//  11. verifyExtractDescriptor rejects ffmpeg's own failed-open line — checks:
//     the error unwraps to ErrExtractDescriptorUnusable, for the line a real
//     ffmpeg prints with the operand glued to the front and for the bare
//     sentence on its own
//  12. verifyExtractDescriptor rejects a binary that never answers — checks: the
//     error unwraps to ErrExtractDescriptorUnusable and to context.DeadlineExceeded
//  13. verifyExtractDescriptor runs thumbnailArgs(0, 0, probeDescriptorPath)
//     unmodified — checks: the recorded argv against
//     thumbnailArgs(0, 0, probeDescriptorPath), and that the operand is the
//     argument following -i, for the reason scenario 9 gives
//  14. this machine's real ffprobe and ffmpeg both pass their descriptor
//     self-check — checks: the error returned by each against the binary found
//     on PATH. This is the scenario that would go red if the check ever became
//     the boot failure #324 exists to prevent, and it is also the only place a
//     real decoder is asked what it makes of four zero bytes behind /dev/fd/3
//  15. checkProbeDescriptor execs through an armed trampoline — checks: err,
//     and the argv the trampoline's program recorded, element by element,
//     against memlimit.Args(limit, 0, binary, probeArgs(probeDescriptorPath)). The
//     program is a fake standing in for tr.self and binary does not exist, so
//     a check that exec'd binary directly fails to start, and one that wrapped
//     any argv but probeArgs around the staged operand fails the comparison
//     (#788, #837)
//  16. checkProbeDescriptor names a spent task budget when its trampoline
//     stand-in exits 72 (#1257) — table-driven over a trampoline armed with
//     childProcessCap exiting 72 and 71, and one armed with no process cap
//     exiting 72. checks: errors.Is(err, errDescriptorCheckNotStarted) for
//     every row, since no ffprobe ran to clear the machine; and whether
//     err.Error() contains "process budget" and childProcessCap in decimal
//     (1024) — only for 72 under the cap. Falsified by a check that dropped
//     trampoline.failure's wrapper for the bare sentinel, and by one that
//     named the budget for any trampoline failure
//
// Out of scope:
//   - runDescriptorSelfCheck's staging failures, and the two callers' handling
//     of them: descriptorstaging_unix_test.go owns those, staging the
//     os.CreateTemp one by pointing TMPDIR at a directory that is not there.
//     Its own header records why the Write and Seek paths beside it stay
//     unreached.
//   - A deployment where /dev/fd genuinely does not resolve, which is what all
//     of this exists for and which cannot be produced portably from a test: it
//     needs a container built without /proc or /dev/fd. The fakes above
//     synthesize the exact output such a deployment makes ffprobe and ffmpeg
//     print, which is the part this package actually reads.
//   - verifyProbeArgv and verifyExtractArgv, the other half of this file, which
//     media_test.go's TestNewArgvSelfCheck and thumbnail_test.go's
//     TestNewThumbnailerArgvSelfCheck already cover through New and
//     NewThumbnailer (#208).
package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// discardLogger is this file's own copy of media_test.go's helper of the same
// name: that one lives in package media_test, invisible from here, and every
// scenario in this file needs somewhere to send the staging-failure warning
// verifyProbeDescriptor and verifyExtractDescriptor can now log.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// The two canned stdout documents the probe-side scenarios are built from,
// written the way a real ffprobe prints -show_error: one field for AVERROR's
// numeric code, one for the sentence libavutil renders it as.
const (
	// failedOpenJSON is what ffprobe prints when the operand it was handed
	// cannot be opened at all. AVERROR(ENOENT) is -2, and this is the whole
	// signal #324 turns on.
	failedOpenJSON = `{"error":{"code":-2,"string":"No such file or directory"}}`
	// eaccesOpenJSON is failedOpenJSON's counterpart for the narrower fault
	// #332 added recognising: the operand resolves but an LSM/seccomp policy
	// or a restrictive container profile denies opening it. AVERROR(EACCES)
	// is -13.
	eaccesOpenJSON = `{"error":{"code":-13,"string":"Permission denied"}}`
	// contentRefusalJSON is what it prints for the ordinary case: it opened
	// the descriptor, read what was behind it, and refused the bytes. This is
	// what four zero bytes actually produce, so it is the shape the check must
	// let through.
	contentRefusalJSON = `{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}`
)

// failedOpenStderr is ffmpeg's counterpart to failedOpenJSON: it has no
// -show_error equivalent, so what it prints for a failed open is a line of its
// own prose with the operand glued to the front.
const failedOpenStderr = probeDescriptorPath + ": No such file or directory\n"

// stageSelfCheckBinary writes a #!/bin/sh script standing in for ffprobe or
// ffmpeg and returns its path together with the file it records its argv into,
// one argument per line.
//
// body is appended verbatim after the argv-recording line, so a scenario writes
// only what makes it different from the others: what to print, on which stream,
// and what to exit with. The recording runs first and unconditionally, so an
// argv assertion holds even for a scenario whose body exits non-zero.
func stageSelfCheckBinary(t *testing.T, name, body string) (binary, argvPath string) {
	t.Helper()

	dir := t.TempDir()
	argvPath = filepath.Join(dir, "argv.txt")
	binary = filepath.Join(dir, name)

	script := "#!/bin/sh\n" +
		fmt.Sprintf("for arg in \"$@\"; do printf '%%s\\n' \"$arg\"; done > '%s'\n", argvPath) +
		body
	fakeexec.WriteScript(t, binary, []byte(script))
	return binary, argvPath
}

// exitingBinary is the common shape of the scenarios below: a fake that prints
// a canned stdout and stderr and exits with a chosen status.
//
// stdout and stderr are interpolated into a single-quoted sh string below with
// no escaping: a canned value containing an apostrophe breaks the generated
// script rather than failing the assertion it was meant to drive. Every value
// used in this file today is a JSON document or an ffmpeg-style diagnostic
// line, neither of which happens to carry one — keep it that way, or quote.
func exitingBinary(t *testing.T, name, stdout, stderr string, exit int) (binary, argvPath string) {
	t.Helper()

	var body strings.Builder
	if stdout != "" {
		fmt.Fprintf(&body, "printf '%%s' '%s'\n", stdout)
	}
	if stderr != "" {
		fmt.Fprintf(&body, "printf '%%s' '%s' >&2\n", stderr)
	}
	fmt.Fprintf(&body, "exit %d\n", exit)
	return stageSelfCheckBinary(t, name, body.String())
}

// unresponsiveBinary is a fake that never answers, for the two timeout
// scenarios.
//
// "exec sleep" rather than a plain "sleep": exec replaces the shell's own
// process image, so the process the context's cancellation kills is the one
// holding the output pipes. A forked sleep would outlive its parent still
// holding them, and the run would then wait out cmd.WaitDelay rather than
// returning as soon as the deadline fires.
func unresponsiveBinary(t *testing.T, name string) string {
	t.Helper()

	binary, _ := stageSelfCheckBinary(t, name, "exec sleep 30\n")
	return binary
}

// directBuild returns the builder runDescriptorSelfCheck takes for a
// scenario about the runner itself rather than about any argv: it execs binary
// directly, as an unarmed trampoline's wrap would, with a fixed argv that
// ignores the operand it is handed. Shared with descriptorstaging_unix_test.go,
// which carries no build constraint this file lacks.
func directBuild(binary string) func(string) (string, []string) {
	return func(string) (string, []string) { return binary, []string{"-v", "error"} }
}

// recordedSelfCheckArgv reads back the argv a fake wrote, and fails the test
// rather than returning nothing when the fake never ran at all — every caller
// here has already asserted the run happened.
func recordedSelfCheckArgv(t *testing.T, argvPath string) []string {
	t.Helper()

	raw, err := os.ReadFile(argvPath)
	if err != nil {
		t.Fatalf("reading the recorded argv: %v — the fake never ran", err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// requireRealBinary skips the calling test unless name is on PATH, and returns
// the resolved path. The same rule integration_test.go's requireTools applies:
// a machine without ffmpeg installed is a machine these scenarios have nothing
// to say about, not a failure.
func requireRealBinary(t *testing.T, name string) string {
	t.Helper()

	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("skipping: %s is not on PATH", name)
	}
	return path
}

// TestRunDescriptorSelfCheckHandsTheFileToTheChild covers the shared runner's
// own wiring. See scenarios 1 to 4 in the file header.
func TestRunDescriptorSelfCheckHandsTheFileToTheChild(t *testing.T) {
	t.Parallel()

	t.Run("the throwaway file arrives at fd 3 readable from the start", func(t *testing.T) {
		// Attributes checked: stdout, stderr, timedOut and err. The child counts
		// the bytes it can read from the descriptor rather than being told how
		// many there are, so the number that comes back is a statement about
		// what actually arrived.
		t.Parallel()

		// wc reads /dev/fd/3 to end of file through a redirection the shell
		// performs itself, so the count is the child's own observation. Four is
		// the whole file: anything less means the descriptor was handed over
		// still positioned past the bytes runDescriptorSelfCheck wrote, and an
		// error instead of a count means it never arrived.
		binary, _ := stageSelfCheckBinary(t, "ffprobe",
			"wc -c <&3\nprintf '%s' 'a diagnostic line' >&2\nexit 0\n")

		stdout, stderr, timedOut, err := runDescriptorSelfCheck(t.Context(), descriptorCheckContent, directBuild(binary), discardLogger(), nil)

		if err != nil {
			t.Fatalf("runDescriptorSelfCheck() err = %v, want nil: the fake exits 0", err)
		}
		if timedOut {
			t.Error("runDescriptorSelfCheck() timedOut = true, want false: the fake answers at once")
		}
		if got := strings.TrimSpace(string(stdout)); got != "4" {
			t.Errorf("the child read %q bytes from %s, want \"4\" — the four zero bytes "+
				"runDescriptorSelfCheck writes reach it only through cmd.ExtraFiles, and only "+
				"if the file was rewound before the exec", got, probeDescriptorPath)
		}
		if got := string(stderr); got != "a diagnostic line" {
			t.Errorf("runDescriptorSelfCheck() stderr = %q, want the fake's own line — "+
				"verifyExtractDescriptor reads its whole verdict out of this", got)
		}
	})

	t.Run("a binary that exits non-zero is a failed run rather than a timeout", func(t *testing.T) {
		// Attributes checked: err, timedOut, and that stdout and stderr survive
		// the failure — both callers read their verdict out of one or the other
		// after the run has already failed.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffprobe", contentRefusalJSON, "refused\n", 1)

		stdout, stderr, timedOut, err := runDescriptorSelfCheck(t.Context(), descriptorCheckContent, directBuild(binary), discardLogger(), nil)

		if err == nil {
			t.Fatal("runDescriptorSelfCheck() err = nil, want a failure: the fake exits 1")
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Errorf("runDescriptorSelfCheck() err = %v, want an *exec.ExitError: a non-zero exit "+
				"is the child's own answer, not a fault in starting it", err)
		}
		if timedOut {
			t.Error("runDescriptorSelfCheck() timedOut = true, want false: the deadline never fired, " +
				"and reporting it as a timeout would make both callers reject a binary that answered")
		}
		if got := string(stdout); got != contentRefusalJSON {
			t.Errorf("runDescriptorSelfCheck() stdout = %q, want the fake's document %q — "+
				"verifyProbeDescriptor decodes its verdict out of exactly this", got, contentRefusalJSON)
		}
		if got := string(stderr); got != "refused\n" {
			t.Errorf("runDescriptorSelfCheck() stderr = %q, want the fake's own line", got)
		}
	})

	t.Run("a binary that never answers is a timeout", func(t *testing.T) {
		// Attributes checked: timedOut, and that err unwraps to
		// context.DeadlineExceeded rather than to the child's exit status.
		//
		// The caller's own deadline is what fires: runDescriptorSelfCheck
		// derives its ceiling from the context it is given, so a short one here
		// reaches the same branch selfCheckTimeout would after ten seconds
		// without spending them.
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		binary := unresponsiveBinary(t, "ffprobe")

		_, _, timedOut, err := runDescriptorSelfCheck(ctx, descriptorCheckContent, directBuild(binary), discardLogger(), nil)

		if !timedOut {
			t.Error("runDescriptorSelfCheck() timedOut = false, want true: the fake outlives its " +
				"deadline, and a caller told the run merely failed would read a killed process's " +
				"empty output as a clean descriptor")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("runDescriptorSelfCheck() err = %v, want it to unwrap to "+
				"context.DeadlineExceeded — the context's own error, not the signal that killed "+
				"the child", err)
		}
	})

	t.Run("the builder's program runs with the builder's argv", func(t *testing.T) {
		// Attributes checked: how many times the builder is called, the operand
		// it is handed, the argv the builder's own program recorded, and err.
		// The program is a fake of the builder's choosing rather than one the
		// caller passes alongside it, standing in for the memory-limit
		// trampoline's program: a runner that exec'd any other binary leaves
		// argvPath unwritten, and one that asked the builder twice — once for
		// the program, once for the argv — fails the call count.
		t.Parallel()

		program, argvPath := exitingBinary(t, "trampoline", "", "", 0)

		var calls int
		var gotOperand string
		build := func(operand string) (string, []string) {
			calls++
			gotOperand = operand
			return program, []string{"--wrapped", operand}
		}

		_, _, _, err := runDescriptorSelfCheck(t.Context(), descriptorCheckContent, build, discardLogger(), nil)

		if err != nil {
			t.Fatalf("runDescriptorSelfCheck() err = %v, want nil: the builder's program exits 0", err)
		}
		if calls != 1 {
			t.Errorf("the builder was called %d times, want exactly 1 — a caller wrapping through "+
				"the trampoline should pay for one tr.wrap per run (#837)", calls)
		}
		if gotOperand != probeDescriptorPath {
			t.Errorf("the builder was handed operand %q, want %q — the one attachDescriptor "+
				"derives for the single file staged", gotOperand, probeDescriptorPath)
		}
		got := recordedSelfCheckArgv(t, argvPath)
		want := []string{"--wrapped", probeDescriptorPath}
		if !slices.Equal(got, want) {
			t.Errorf("the builder's program ran with argv %q, want the builder's own %q", got, want)
		}
	})
}

// TestVerifyProbeDescriptorAcceptsAnythingButAFailedOpen covers the accept half
// of the probe-side check. See scenarios 5 and 6 in the file header.
func TestVerifyProbeDescriptorAcceptsAnythingButAFailedOpen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stdout is the document the fake prints, and exit its status.
		stdout string
		exit   int
	}{
		{
			// The one shape that is not a failure at all. A binary reaching
			// this against four zero bytes would be unusual, but a check that
			// only tolerated failures would reject it.
			name:   "a clean exit",
			stdout: `{"format":{"format_name":"data"}}`,
			exit:   0,
		},
		{
			// What four zero bytes actually produce: the descriptor opened,
			// and what was behind it is not media. This is the row that fails
			// if the check ever rejects on any non-zero exit — which would
			// refuse to boot on every healthy machine.
			name:   "an ordinary content refusal",
			stdout: contentRefusalJSON,
			exit:   1,
		},
		{
			// probeArgs' own decode bound can cut the document off before it
			// parses (#206), leaving nothing to read a verdict out of. Proving
			// the descriptor opened is all this check asks, and a body nobody
			// can parse does not disprove it.
			name:   "output that is not JSON at all",
			stdout: "ffprobe version 6.1\n",
			exit:   1,
		},
		{
			name:   "a document carrying no error object",
			stdout: `{"format":{}}`,
			exit:   1,
		},
		{
			name:   "empty output",
			stdout: "",
			exit:   1,
		},
		{
			// The two halves of descriptorOpenFailed, each dropped in turn:
			// neither the wording alone nor the code alone may be enough, or
			// an unrelated fault stops the whole deployment from booting.
			name:   "the failed-open message under a different code",
			stdout: `{"error":{"code":-22,"string":"No such file or directory"}}`,
			exit:   1,
		},
		{
			name:   "AVERROR(ENOENT) under a different message",
			stdout: `{"error":{"code":-2,"string":"Invalid argument"}}`,
			exit:   1,
		},
		{
			name:   "the EACCES failed-open message under a different code",
			stdout: `{"error":{"code":-22,"string":"Permission denied"}}`,
			exit:   1,
		},
		{
			name:   "AVERROR(EACCES) under a different message",
			stdout: `{"error":{"code":-13,"string":"Invalid argument"}}`,
			exit:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error verifyProbeDescriptor returns.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffprobe", tc.stdout, "", tc.exit)

			if err := verifyProbeDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
				t.Errorf("verifyProbeDescriptor() = %v, want nil — only a failure to open %s "+
					"itself may stop New from constructing; every other outcome is what a "+
					"throwaway file holding no media is expected to produce",
					err, probeDescriptorPath)
			}
		})
	}
}

// TestVerifyProbeDescriptorRejectsAFailedOpen covers the reject half. See
// scenarios 7 and 8 in the file header.
func TestVerifyProbeDescriptorRejectsAFailedOpen(t *testing.T) {
	t.Parallel()

	t.Run("ffprobe's own failed-open shape", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// ErrProbeDescriptorUnusable, and that its message carries ffprobe's
		// own -show_error text so an operator can see what was reported.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffprobe", failedOpenJSON, "", 1)

		err := verifyProbeDescriptor(t.Context(), binary, discardLogger(), nil)

		if !errors.Is(err, ErrProbeDescriptorUnusable) {
			t.Fatalf("verifyProbeDescriptor() = %v, want it to unwrap to "+
				"ErrProbeDescriptorUnusable: a binary that cannot open %s would otherwise fail "+
				"every probe in the library identically, which a rescan reads as every title "+
				"having vanished (issue #324)", err, probeDescriptorPath)
		}
		if !strings.Contains(err.Error(), "No such file or directory") {
			t.Errorf("verifyProbeDescriptor() = %v, want the message to carry ffprobe's own "+
				"diagnostic", err)
		}
	})

	t.Run("ffprobe's own EACCES failed-open shape", func(t *testing.T) {
		// Attributes checked: the same two as the ENOENT subtest above, against
		// the LSM/seccomp-shaped failure #332 added recognising: that the error
		// unwraps to ErrProbeDescriptorUnusable, and that its message carries
		// ffprobe's own -show_error text.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffprobe", eaccesOpenJSON, "", 1)

		err := verifyProbeDescriptor(t.Context(), binary, discardLogger(), nil)

		if !errors.Is(err, ErrProbeDescriptorUnusable) {
			t.Fatalf("verifyProbeDescriptor() = %v, want it to unwrap to "+
				"ErrProbeDescriptorUnusable: a binary denied permission to open %s would otherwise "+
				"fail every probe in the library identically, which a rescan reads as every title "+
				"having vanished (issue #332)", err, probeDescriptorPath)
		}
		if !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("verifyProbeDescriptor() = %v, want the message to carry ffprobe's own "+
				"diagnostic", err)
		}
	})

	t.Run("a binary that never answers", func(t *testing.T) {
		// Attributes checked: that the error unwraps to both
		// ErrProbeDescriptorUnusable and context.DeadlineExceeded — the first is
		// what New refuses on, the second is what says why.
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		binary := unresponsiveBinary(t, "ffprobe")

		err := verifyProbeDescriptor(ctx, binary, discardLogger(), nil)

		if !errors.Is(err, ErrProbeDescriptorUnusable) {
			t.Fatalf("verifyProbeDescriptor() = %v, want it to unwrap to "+
				"ErrProbeDescriptorUnusable: a wedged binary must fail construction fast rather "+
				"than hang main forever", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("verifyProbeDescriptor() = %v, want it to also unwrap to "+
				"context.DeadlineExceeded, which is what distinguishes a binary that never "+
				"answered from one that answered with a failed open", err)
		}
	})
}

// TestVerifyProbeDescriptorRunsProbeArgsUnmodified covers scenario 9 in the
// file header.
func TestVerifyProbeDescriptorRunsProbeArgsUnmodified(t *testing.T) {
	// Attributes checked: the argv the child recorded, element by element,
	// against probeArgs(probeDescriptorPath), and that the operand is its last
	// element. Pinned as a whole rather than by the operand alone: what this
	// check proves is that the command line every real probe
	// runs can open its operand, so any divergence — a narrowed flag list, a
	// substituted path — makes the check answer for a command line nothing else
	// ever runs.
	t.Parallel()

	binary, argvPath := exitingBinary(t, "ffprobe", contentRefusalJSON, "", 1)

	if err := verifyProbeDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
		t.Fatalf("verifyProbeDescriptor() = %v, want nil for an ordinary content refusal", err)
	}

	got := recordedSelfCheckArgv(t, argvPath)
	want := probeArgs(probeDescriptorPath)
	if !slices.Equal(got, want) {
		t.Errorf("the descriptor self-check ran with argv\n\t%q\nwant probeArgs(probeDescriptorPath)\n\t%q", got, want)
	}
	// Stated separately as well, because it is the one element the whole check
	// is about and a reader should not have to diff two long lists to see that
	// it was there.
	if len(got) == 0 || got[len(got)-1] != probeDescriptorPath {
		t.Errorf("the descriptor self-check's last argument = %q, want %q — the operand whose "+
			"resolution is the entire subject of this check", got, probeDescriptorPath)
	}
}

// TestCheckProbeDescriptorExecsThroughAnArmedTrampoline covers scenario 15 in
// the file header.
func TestCheckProbeDescriptorExecsThroughAnArmedTrampoline(t *testing.T) {
	// Attributes checked: err, and the argv the stand-in for tr.self recorded,
	// element by element, against memlimit.Args(limit, 0, binary,
	// probeArgs(probeDescriptorPath)). The stand-in exits 0 without exec'ing
	// anything, so the check passing at all proves it was the program run.
	t.Parallel()

	self, argvPath := exitingBinary(t, "trampoline", "", "", 0)
	// Never created: only the trampoline's argv names it.
	binary := filepath.Join(t.TempDir(), "ffprobe")
	const limit = 64 << 20
	tr := trampoline{self: self, limit: limit}

	if err := checkProbeDescriptor(t.Context(), tr, binary, discardLogger(), nil); err != nil {
		t.Fatalf("checkProbeDescriptor() = %v, want nil: the trampoline stand-in exits 0, so a "+
			"failure means the check exec'd something other than tr.self (#788)", err)
	}

	got := recordedSelfCheckArgv(t, argvPath)
	want := memlimit.Args(limit, 0, binary, probeArgs(probeDescriptorPath))
	if !slices.Equal(got, want) {
		t.Errorf("the trampoline ran with argv\n\t%q\nwant memlimit.Args(limit, 0, binary, "+
			"probeArgs(probeDescriptorPath))\n\t%q — the confirmation must exec exactly as the "+
			"probe it confirms did (#788)", got, want)
	}
}

// TestCheckProbeDescriptorNamesASpentProcessBudget covers scenario 16 in the
// file header.
func TestCheckProbeDescriptorNamesASpentProcessBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the process cap the trampoline carries: childProcessCap as
		// a Prober built with a RunAs has it, 0 as one built without.
		nproc uint64
		// exit is the status the stand-in for tr.self exits with.
		exit int
		// wantBudget is whether the error must name the spent process budget
		// and its cap.
		wantBudget bool
	}{
		{name: "a spent task budget names the process budget", nproc: childProcessCap, exit: 72, wantBudget: true},
		{name: "a binary the trampoline could not exec names no budget", nproc: childProcessCap, exit: 71, wantBudget: false},
		{name: "a 72 under a trampoline with no process cap names no budget", nproc: 0, exit: 72, wantBudget: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: errors.Is(err, errDescriptorCheckNotStarted),
			// and whether err.Error() contains "process budget" and
			// childProcessCap in decimal.
			t.Parallel()

			self, _ := exitingBinary(t, "trampoline", "", "", tc.exit)
			// Never created: the stand-in exits before exec'ing anything.
			binary := filepath.Join(t.TempDir(), "ffprobe")
			tr := trampoline{self: self, limit: 64 << 20, nproc: tc.nproc}

			err := checkProbeDescriptor(t.Context(), tr, binary, discardLogger(), nil)

			if !errors.Is(err, errDescriptorCheckNotStarted) {
				t.Fatalf("checkProbeDescriptor() = %v, want it to unwrap to errDescriptorCheckNotStarted: "+
					"the trampoline never ran ffprobe, so nothing cleared the machine (#788)", err)
			}
			wantCap := strconv.FormatUint(childProcessCap, 10)
			if got := strings.Contains(err.Error(), "process budget"); got != tc.wantBudget {
				t.Errorf("checkProbeDescriptor() = %q; names the process budget = %t, want %t: only "+
					"Dispatch's exit 72 under a process cap is a spent budget (#1257)", err, got, tc.wantBudget)
			}
			if tc.wantBudget && !strings.Contains(err.Error(), wantCap) {
				t.Errorf("checkProbeDescriptor() = %q, want it to name the cap %s the budget was "+
					"spent against", err, wantCap)
			}
		})
	}
}

// TestVerifyExtractDescriptorAcceptsAnythingButAFailedOpen covers the accept
// half of the extract-side check. See scenario 10 in the file header.
func TestVerifyExtractDescriptorAcceptsAnythingButAFailedOpen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stderr is what the fake prints as diagnostics, and exit its status.
		// ffmpeg has no -show_error, so stderr is the only signal there is.
		stderr string
		exit   int
	}{
		{
			name:   "a clean exit",
			stderr: "",
			exit:   0,
		},
		{
			// What four zero bytes actually produce, refused by thumbnailArgs'
			// own -format_whitelist. The row that fails if the check ever
			// rejects on any non-zero exit.
			name:   "an ordinary content refusal",
			stderr: probeDescriptorPath + ": Invalid data found when processing input\n",
			exit:   1,
		},
		{
			name:   "a failure with nothing on stderr at all",
			stderr: "",
			exit:   1,
		},
		{
			// The bound the check actually applies, pinned rather than assumed:
			// it reads the first line only. A build that prefixed its output
			// with an unrelated warning would put the failed-open sentence out
			// of reach, and that limitation should be visible here rather than
			// discovered on a deployment.
			name: "the failed-open wording on a later line only",
			stderr: "Warning: something else happened first\n" +
				probeDescriptorPath + ": No such file or directory\n",
			exit: 1,
		},
		{
			// Suffix, not substring: the sentence has to end the line. A file
			// whose own name happened to contain it mid-line is not a failed
			// open — and since the operand is a fixed path, nothing legitimate
			// puts it there.
			name:   "the failed-open wording mid-line rather than at the end",
			stderr: "No such file or directory was expected here: continuing\n",
			exit:   1,
		},
		{
			// A deliberate asymmetry with the probe side, not an oversight:
			// descriptorOpenFailedCases gained AVERROR(EACCES) for #332, but no
			// "Permission denied" suffix was added here, because ffmpeg's stderr
			// prose carries no errno to corroborate against — the same
			// loader-false-positive risk the ENOENT case above already accepts
			// for this check. An ffmpeg denied the open still constructs
			// NewThumbnailer and costs a household its thumbnails, never a row.
			name:   "AVERROR(EACCES)'s wording is not recognized here",
			stderr: probeDescriptorPath + ": Permission denied\n",
			exit:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error verifyExtractDescriptor returns.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", tc.stderr, tc.exit)

			if err := verifyExtractDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
				t.Errorf("verifyExtractDescriptor() = %v, want nil — only a failure to open %s "+
					"itself may stop NewThumbnailer from constructing", err, probeDescriptorPath)
			}
		})
	}
}

// TestVerifyExtractDescriptorRejectsAFailedOpen covers scenarios 11 and 12 in
// the file header.
func TestVerifyExtractDescriptorRejectsAFailedOpen(t *testing.T) {
	t.Parallel()

	t.Run("the line a real ffmpeg prints, with the operand glued to the front", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// ErrExtractDescriptorUnusable.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffmpeg", "", failedOpenStderr, 1)

		err := verifyExtractDescriptor(t.Context(), binary, discardLogger(), nil)

		if !errors.Is(err, ErrExtractDescriptorUnusable) {
			t.Fatalf("verifyExtractDescriptor() = %v, want it to unwrap to "+
				"ErrExtractDescriptorUnusable: an ffmpeg that cannot open %s costs every title "+
				"in the library its thumbnail, one warning line per file per scan, forever "+
				"(issue #324)", err, probeDescriptorPath)
		}
	})

	t.Run("the bare sentence with no operand in front of it", func(t *testing.T) {
		// Attributes checked: the same, for a build that words the line
		// without the prefix. The check is a suffix match rather than an
		// equality precisely so this still counts.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffmpeg", "", "No such file or directory\n", 1)

		if err := verifyExtractDescriptor(t.Context(), binary, discardLogger(), nil); !errors.Is(err, ErrExtractDescriptorUnusable) {
			t.Errorf("verifyExtractDescriptor() = %v, want it to unwrap to "+
				"ErrExtractDescriptorUnusable: the operand prefix is the build's choice, the "+
				"sentence at the end is libavutil's", err)
		}
	})

	t.Run("a binary that never answers", func(t *testing.T) {
		// Attributes checked: that the error unwraps to both
		// ErrExtractDescriptorUnusable and context.DeadlineExceeded.
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		binary := unresponsiveBinary(t, "ffmpeg")

		err := verifyExtractDescriptor(ctx, binary, discardLogger(), nil)

		if !errors.Is(err, ErrExtractDescriptorUnusable) {
			t.Fatalf("verifyExtractDescriptor() = %v, want it to unwrap to "+
				"ErrExtractDescriptorUnusable", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("verifyExtractDescriptor() = %v, want it to also unwrap to "+
				"context.DeadlineExceeded", err)
		}
	})
}

// TestVerifyExtractDescriptorRunsThumbnailArgsUnmodified covers scenario 13 in
// the file header.
func TestVerifyExtractDescriptorRunsThumbnailArgsUnmodified(t *testing.T) {
	// Attributes checked: the recorded argv against
	// thumbnailArgs(0, 0, probeDescriptorPath), and that probeDescriptorPath
	// follows -i in it. Same reasoning as the probe
	// side: a narrowed argv would answer for a command line no real extraction
	// ever runs.
	t.Parallel()

	binary, argvPath := exitingBinary(t, "ffmpeg", "",
		probeDescriptorPath+": Invalid data found when processing input\n", 1)

	if err := verifyExtractDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
		t.Fatalf("verifyExtractDescriptor() = %v, want nil for an ordinary content refusal", err)
	}

	got := recordedSelfCheckArgv(t, argvPath)
	want := thumbnailArgs(0, 0, probeDescriptorPath)
	if !slices.Equal(got, want) {
		t.Errorf("the descriptor self-check ran with argv\n\t%q\nwant thumbnailArgs(0, 0, probeDescriptorPath)\n\t%q", got, want)
	}
	// ffmpeg takes its input as the argument after -i rather than as the last
	// one, so the operand is named here explicitly for the same reason the
	// probe side names its last argument.
	if i := slices.Index(got, "-i"); i < 0 || i+1 >= len(got) || got[i+1] != probeDescriptorPath {
		t.Errorf("the descriptor self-check's -i operand is missing or is not %q in %q — "+
			"the operand whose resolution is the entire subject of this check",
			probeDescriptorPath, got)
	}
}

// TestDescriptorSelfCheckAcceptsRealBinaries covers scenario 14 in the file
// header: both checks against whatever ffprobe and ffmpeg this machine has.
func TestDescriptorSelfCheckAcceptsRealBinaries(t *testing.T) {
	t.Parallel()

	t.Run("ffprobe", func(t *testing.T) {
		// Attributes checked: the error verifyProbeDescriptor returns for the
		// real binary. It is expected to fail on the content — four zero bytes
		// are not media — and expected not to be rejected for it, which is the
		// distinction no fake can prove is drawn the way a real ffprobe
		// actually reports things.
		t.Parallel()

		binary := requireRealBinary(t, "ffprobe")

		if err := verifyProbeDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
			t.Errorf("verifyProbeDescriptor(%s) = %v, want nil: this machine's ffprobe can open "+
				"%s, and refusing four zero bytes behind it is not a reason to fail "+
				"construction — a real ffprobe failing this check would make it the boot failure "+
				"#324 exists to prevent", binary, err, probeDescriptorPath)
		}
	})

	t.Run("ffmpeg", func(t *testing.T) {
		// Attributes checked: the error verifyExtractDescriptor returns for the
		// real binary, on the same reasoning.
		t.Parallel()

		binary := requireRealBinary(t, "ffmpeg")

		if err := verifyExtractDescriptor(t.Context(), binary, discardLogger(), nil); err != nil {
			t.Errorf("verifyExtractDescriptor(%s) = %v, want nil: this machine's ffmpeg can open "+
				"%s, and refusing four zero bytes behind it is not a reason to fail "+
				"construction", binary, err, probeDescriptorPath)
		}
	})
}
