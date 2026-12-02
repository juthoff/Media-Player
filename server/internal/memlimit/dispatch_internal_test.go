// Tests for the two argv conversions Dispatch performs before it applies any
// ceiling — syscall.BytePtrFromString on the target path, and
// syscall.SlicePtrFromStrings on the target's own argv — and for what Dispatch
// does when either refuses.
//
// Package memlimit, not memlimit_test, for the same reason
// clamp_internal_test.go is: the assertion needs a name only this package has.
// Both of Dispatch's conversion failures exit with exitExecFailed, and so does
// an unstartable target; memlimit_test.go can only ask the exported Failed,
// which answers true for exitSetrlimitFailed just as readily and therefore
// cannot tell a conversion that failed closed apart from a limit that would not
// parse. Naming the constant directly is what makes these scenarios say which
// of the two failures actually happened. (This file still runs inside the test
// binary memlimit_test.go's TestMain owns — the two test packages link into one
// binary — so the trampoline seam every subprocess below relies on is that same
// TestMain, not a second one.)
//
// A NUL byte is the only input that makes either conversion fail, and a NUL
// byte cannot be delivered to a subprocess: execve's own argv and environ are
// NUL-terminated C strings, so os/exec rejects such an argument in the parent
// before the child ever starts. The child therefore has to build the offending
// argv itself, in code, from Args — which is why these two scenarios spawn a
// helper test by name and steer it with an environment variable rather than
// passing the argv across, as memlimit_test.go's own scenarios can.
//
// Scenarios:
//
//  6. a target path containing a NUL byte fails closed — checks: the
//     subprocess's exit code is exactly exitExecFailed, that Failed recognises
//     it, and that it is not 0 — a conversion that silently truncated at the
//     NUL instead of refusing would exec the real /bin/echo and exit 0, which
//     is the failure this scenario exists to catch
//
//  7. an argument after the target containing a NUL byte fails closed the same
//     way — checks: the same three attributes, one conversion later. The target
//     path itself is clean here, so BytePtrFromString succeeds and only
//     SlicePtrFromStrings refuses, which is what distinguishes this case from
//     scenario 6 rather than merely repeating it
//
//  9. an unparseable RLIMIT_NPROC field fails closed exactly as an unparseable
//     limit does (#1237), table-driven over a word, a negative number and a
//     value past uint64 — checks: the subprocess's exit code is exactly
//     exitSetrlimitFailed, not 0 and not exitExecFailed. An argv built by Args
//     with only its nproc element overwritten, so a Dispatch that read the cap
//     from any other position, or did not parse it, would take that field for
//     the binary and fail the exec with exitExecFailed instead — or ignore it
//     and run /bin/echo, exiting 0. Unlike scenarios 6 and 7 the bad value
//     holds no NUL, so it crosses the exec and no helper child is needed. Runs
//     on every platform: the parse is fatal off linux too, as the limit's is
//
// Out of scope:
//   - Dispatch's error branch after syscall.SlicePtrFromStrings(nil).
//     Unreachable rather than untested: SlicePtrFromStrings returns an error
//     only from inside its loop over the strings it was given, and the argument
//     at that call site is the nil literal written into Dispatch itself. No
//     input exists for a scenario to supply.
//   - Dispatch's whole runtime.GOOS == "linux" block — Getrlimit, the
//     clampRequestedLimit call, Setrlimit and its exitSetrlimitFailed exit,
//     the raw execve and its exitExecFailed exit.
//     runtime.GOOS is a compile-time constant, so on a darwin host that block
//     is dead code in the binary under test and no argv can enter it. See the
//     package comment for why the gate is there at all (Setrlimit returns
//     EINVAL for RLIMIT_AS on darwin) and for the by-hand linux/arm64
//     verification that stands in for it.
//   - RLIMIT_AS actually bounding an allocation, unchanged from
//     memlimit_test.go's own note: that is internal/media's to prove, against a
//     real ffprobe.
package memlimit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

// helperEnv names the environment variable that turns
// TestDispatchUnconvertibleArgvHelper from an inert skip into the trampoline
// child a scenario below is measuring, and helperName is the -test.run pattern
// that selects it. Anchored, so it cannot also match the parent test that
// spawns it.
const (
	helperEnv  = "MEMLIMIT_UNCONVERTIBLE_ARGV"
	helperName = "^TestDispatchUnconvertibleArgvHelper$"
)

// The two argv shapes the helper knows how to build. Neither can be passed to
// it directly — that is the whole reason the helper exists — so each is a name
// the child resolves into a real argv on its own side of the fork.
const (
	modeNULInBinary = "nul-in-binary"
	modeNULInArg    = "nul-in-arg"
)

// exitHelperFellThrough is what the helper exits with if Dispatch returns
// instead of exiting or exec'ing. It is deliberately neither of Dispatch's own
// codes and neither of the testing package's (1 for a failed test, 2 for a
// panic), so a Dispatch that regressed to falling through is reported as that
// specific regression rather than as an ordinary failed assertion — and, more
// importantly, so the helper can never reach m.Run's own suite and start
// spawning children of itself.
const exitHelperFellThrough = 99

// helperTimeout bounds each subprocess below. Every one of them should exit
// almost immediately — the conversion fails before any syscall is attempted —
// so this is generous only to survive a loaded CI host, and short enough that a
// child which somehow fell through into the test suite fails the run instead of
// hanging it.
const helperTimeout = 10 * time.Second

// TestDispatchUnconvertibleArgvHelper is the child half of scenarios 6 and 7,
// not a scenario of its own: it runs only in a subprocess a scenario spawned,
// and skips immediately otherwise. It builds — inside the child, since a NUL
// byte cannot cross an exec boundary — an argv whose target path or whose
// trailing argument holds a NUL, and hands it to the real Dispatch.
func TestDispatchUnconvertibleArgvHelper(t *testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		t.Skip("helper process for TestDispatchFailsClosedOnUnconvertibleArgv; not a scenario on its own")
	}

	// The ceiling is never applied on either path — both conversions run before
	// any Setrlimit — so this value is not a measured one; it only has to be
	// something Args encodes and ParseUint accepts.
	const limit = 64 << 20

	switch mode {
	case modeNULInBinary:
		Dispatch(Args(limit, 0, "/bin/echo\x00truncated", nil))
	case modeNULInArg:
		Dispatch(Args(limit, 0, "/bin/echo", []string{"nul\x00inside"}))
	default:
		t.Fatalf("%s=%q, want one of %q or %q", helperEnv, mode, modeNULInBinary, modeNULInArg)
	}

	// Unreachable for a correct Dispatch: both argv shapes above are trampoline
	// invocations, and Dispatch never returns from one. Exiting rather than
	// returning is what keeps a regression from reaching m.Run and re-running
	// this whole suite — with helperEnv still set — inside the child.
	os.Exit(exitHelperFellThrough)
}

// TestDispatchFailsClosedOnUnconvertibleArgv covers scenarios 6 and 7.
func TestDispatchFailsClosedOnUnconvertibleArgv(t *testing.T) {
	// Attributes checked: the subprocess's exit code (exactly exitExecFailed,
	// and not 0), and that Failed recognises it as Dispatch's own failure rather
	// than the target's.
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	tests := []struct {
		name string
		mode string
	}{
		{
			// BytePtrFromString, the first conversion: the target path itself is
			// unconvertible, so nothing later in Dispatch runs at all.
			name: "a target path containing a NUL byte",
			mode: modeNULInBinary,
		},
		{
			// SlicePtrFromStrings, the second: the target path converts cleanly
			// and only the argv behind it refuses, so this reaches one conversion
			// further than the case above rather than repeating it.
			name: "an argument after the target containing a NUL byte",
			mode: modeNULInArg,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
			defer cancel()

			cmd := exec.CommandContext(ctx, self, "-test.run="+helperName)
			cmd.Env = append(os.Environ(), helperEnv+"="+tc.mode)
			// Captured rather than discarded: Dispatch promises to write nothing
			// to either descriptor on any path, so anything here belongs in the
			// failure message — it is either the helper's own diagnostics or a
			// Dispatch that broke that promise.
			out, err := cmd.CombinedOutput()

			if err == nil {
				t.Fatalf("subprocess exited 0, want exitExecFailed (%d) for an argv holding a NUL byte; output: %s",
					exitExecFailed, out)
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("subprocess error = %v, want an *exec.ExitError; output: %s", err, out)
			}
			if got := exitErr.ExitCode(); got != exitExecFailed {
				if got == exitHelperFellThrough {
					t.Fatalf("Dispatch returned from a trampoline invocation instead of exiting; output: %s", out)
				}
				t.Errorf("subprocess exit code = %d, want exitExecFailed (%d); output: %s",
					got, exitExecFailed, out)
			}
			if !Failed(exitErr.ExitCode()) {
				t.Errorf("Failed(%d) = false, want true: Dispatch's own failures must be distinguishable from the target's",
					exitErr.ExitCode())
			}
		})
	}
}

// TestDispatchFailsClosedOnUnparseableNproc covers scenario 9.
func TestDispatchFailsClosedOnUnparseableNproc(t *testing.T) {
	t.Parallel()

	echo, err := exec.LookPath("echo")
	if err != nil {
		t.Skip("skipping: no echo on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is written over the RLIMIT_NPROC element of an Args argv.
		nproc string
	}{
		{name: "a word", nproc: "not-a-number"},
		{name: "a negative number", nproc: "-1"},
		{name: "a value past uint64", nproc: "18446744073709551616"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the subprocess's exit code, exactly
			// exitSetrlimitFailed.
			t.Parallel()

			// Built from Args and then overwritten, as
			// TestDispatchFailsClosedOnUnparseableLimit does for the limit:
			// index 2 is where Args puts the cap, after the sentinel and limit.
			argv := Args(64<<20, 512, echo, []string{"reached"})
			argv[2] = tc.nproc

			ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
			defer cancel()
			out, err := exec.CommandContext(ctx, self, argv...).CombinedOutput()

			if err == nil {
				t.Fatalf("subprocess exited 0, want exitSetrlimitFailed (%d) for nproc %q; output: %s",
					exitSetrlimitFailed, tc.nproc, out)
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("subprocess error = %v, want an *exec.ExitError; output: %s", err, out)
			}
			if got := exitErr.ExitCode(); got != exitSetrlimitFailed {
				t.Errorf("subprocess exit code = %d, want exitSetrlimitFailed (%d) for nproc %q — "+
					"an unparseable cap must fail as an unparseable limit does; output: %s",
					got, exitSetrlimitFailed, tc.nproc, out)
			}
		})
	}
}
