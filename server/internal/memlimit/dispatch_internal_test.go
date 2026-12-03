// Tests for the two argv conversions Dispatch performs before it applies any
// ceiling — syscall.BytePtrFromString on the target path, and
// syscall.SlicePtrFromStrings on the target's own argv — for what Dispatch
// does when either refuses or the nproc field will not parse, and for what it
// does with an argv that opens with its sentinel but stops short of the four
// fields an invocation carries.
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
// Scenario 12 goes through the same helper child for a different reason. Its
// truncated argvs hold no NUL and could cross an exec, but handed to this test
// binary directly they reach TestMain's own Dispatch — and a Dispatch that
// falls through on them, which is the very regression scenario 12 exists to
// catch, would return into m.Run and run this whole suite again inside the
// child, whose own subprocesses would do the same: a fork bomb rather than a
// failed assertion. Built inside the helper instead, a fall-through reaches the
// helper's own os.Exit(exitHelperFellThrough) and stops there.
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
//  12. an argv that starts with the exact sentinel but carries fewer than the
//     four fields an invocation needs fails closed rather than falling through
//     to the normal program (#1248), table-driven over the sentinel alone, the
//     sentinel and limit, and the sentinel, limit and nproc — each a prefix of
//     a real Args argv — checks: the subprocess's exit code is exactly
//     exitSetrlimitFailed, not 0 and not exitExecFailed, and that Failed
//     recognises it. A Dispatch that only compared the sentinel once four
//     fields were present would return here, which the helper reports as
//     exitHelperFellThrough. Runs on every platform: the length check sits
//     before the linux-only block
//
// Out of scope:
//   - Dispatch's error branch after syscall.SlicePtrFromStrings(nil).
//     Unreachable rather than untested: SlicePtrFromStrings returns an error
//     only from inside its loop over the strings it was given, and the argument
//     at that call site is the nil literal written into Dispatch itself. No
//     input exists for a scenario to supply.
//   - Dispatch's whole runtime.GOOS == "linux" block — setClampedLimit's
//     Getrlimit, clamp and Setrlimit and its exitSetrlimitFailed exit, the raw
//     execve and its exitExecFailed exit.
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

// helperEnv names the environment variable that turns TestDispatchArgvHelper
// from an inert skip into the trampoline child a scenario below is measuring,
// and helperName is the -test.run pattern that selects it. Anchored, so it
// cannot also match the parent test that spawns it.
const (
	helperEnv  = "MEMLIMIT_ARGV_HELPER"
	helperName = "^TestDispatchArgvHelper$"
)

// The argv shapes the helper knows how to build. None is passed to it directly
// — a NUL byte cannot cross the exec, and a truncated sentinel argv that
// crossed it would land in TestMain's own Dispatch, where a fall-through
// re-runs the suite — so each is a name the child resolves into a real argv on
// its own side of the fork.
const (
	// modeNULInBinary is scenario 6: a target path holding a NUL byte.
	modeNULInBinary = "nul-in-binary"
	// modeNULInArg is scenario 7: an argument after the target holding a NUL
	// byte.
	modeNULInArg = "nul-in-arg"
	// modeSentinelOnly is scenario 12's one-field argv: the sentinel alone.
	modeSentinelOnly = "sentinel-only"
	// modeSentinelLimit is scenario 12's two-field argv: the sentinel and the
	// limit.
	modeSentinelLimit = "sentinel-limit"
	// modeSentinelLimitNproc is scenario 12's three-field argv: the sentinel,
	// the limit and the nproc cap, stopping just short of the binary.
	modeSentinelLimitNproc = "sentinel-limit-nproc"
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
// almost immediately — the conversion or the argv check fails before any
// syscall is attempted — so this is generous only to survive a loaded CI host,
// and short enough that a child which somehow fell through into the test suite
// fails the run instead of hanging it.
const helperTimeout = 10 * time.Second

// exitCodeOf returns the exit status of a subprocess that ran and finished with
// err and printed out: 0 when err is nil, the *exec.ExitError's ExitCode
// otherwise (-1 for a child a signal killed). Any other error, such as a child
// that never started, fails t at once, naming err and out. It is the one copy
// of the run, errors.As, ExitCode sequence the subprocess scenarios in this
// file, nproc_linux_internal_test.go, taskbudget_internal_test.go and
// memlimit_test.go share (#1254, #1260); memlimit_test.go reaches it as
// ExitCodeOf through export_test.go. TestDispatchSoftCapHelper alone keeps its
// own copy, because it relays a child that never started as an exit code
// rather than failing. A caller passes nil for out when it did not capture
// output.
func exitCodeOf(t testing.TB, err error, out []byte) int {
	t.Helper()

	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("subprocess error = %v, want an *exec.ExitError; output: %s", err, out)
	}
	return exitErr.ExitCode()
}

// runArgvHelper runs TestDispatchArgvHelper in a subprocess of self, the test
// binary, with helperEnv set to mode, and returns its exit status (exitCodeOf,
// so 0 for a clean exit) and its combined stdout and stderr, bounded by
// helperTimeout. The output is captured rather than discarded: Dispatch
// promises to write nothing to either descriptor on any path, so anything there
// belongs in a failure message, as the helper's own diagnostics or as a
// Dispatch that broke that promise.
func runArgvHelper(t *testing.T, self, mode string) (code int, out []byte) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, self, "-test.run="+helperName)
	cmd.Env = append(os.Environ(), helperEnv+"="+mode)
	out, err := cmd.CombinedOutput()
	return exitCodeOf(t, err, out), out
}

// TestDispatchArgvHelper is the child half of scenarios 6, 7 and 12, not a
// scenario of its own: it runs only in a subprocess a scenario spawned, and
// skips immediately otherwise. It builds, inside the child, the argv its mode
// names — one whose target path or trailing argument holds a NUL, which cannot
// cross an exec boundary, or a sentinel-led prefix of a real Args argv, which
// must not reach TestMain's Dispatch — and hands it to the real Dispatch.
func TestDispatchArgvHelper(t *testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		t.Skip("helper process for TestDispatchFailsClosedOnUnconvertibleArgv and " +
			"TestDispatchFailsClosedOnShortTrampolineArgv; not a scenario on its own")
	}

	// The ceiling is never applied on any path — the conversions and the argv
	// check all run before any Setrlimit — so this value is not a measured one;
	// it only has to be something Args encodes and ParseUint accepts.
	const limit = 64 << 20

	switch mode {
	case modeNULInBinary:
		Dispatch(Args(limit, 0, "/bin/echo\x00truncated", nil))
	case modeNULInArg:
		Dispatch(Args(limit, 0, "/bin/echo", []string{"nul\x00inside"}))
	case modeSentinelOnly:
		Dispatch(Args(limit, 0, "/bin/echo", nil)[:1])
	case modeSentinelLimit:
		Dispatch(Args(limit, 0, "/bin/echo", nil)[:2])
	case modeSentinelLimitNproc:
		Dispatch(Args(limit, 0, "/bin/echo", nil)[:3])
	default:
		t.Fatalf("%s=%q, want one of %q, %q, %q, %q or %q", helperEnv, mode,
			modeNULInBinary, modeNULInArg, modeSentinelOnly, modeSentinelLimit, modeSentinelLimitNproc)
	}

	// Unreachable for a correct Dispatch: every argv shape above opens with the
	// sentinel, and Dispatch never returns from one. Exiting rather than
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

			got, out := runArgvHelper(t, self, tc.mode)
			if got == 0 {
				t.Fatalf("subprocess exited 0, want exitExecFailed (%d) for an argv holding a NUL byte; output: %s",
					exitExecFailed, out)
			}
			if got != exitExecFailed {
				if got == exitHelperFellThrough {
					t.Fatalf("Dispatch returned from a trampoline invocation instead of exiting; output: %s", out)
				}
				t.Errorf("subprocess exit code = %d, want exitExecFailed (%d); output: %s",
					got, exitExecFailed, out)
			}
			if !Failed(got) {
				t.Errorf("Failed(%d) = false, want true: Dispatch's own failures must be distinguishable from the target's",
					got)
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
			// TestDispatchFailsClosedOnUnparseableLimit does for the limit.
			argv := Args(64<<20, 512, echo, []string{"reached"})
			argv[argNproc] = tc.nproc

			ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
			defer cancel()
			out, err := exec.CommandContext(ctx, self, argv...).CombinedOutput()

			got := exitCodeOf(t, err, out)
			if got == 0 {
				t.Fatalf("subprocess exited 0, want exitSetrlimitFailed (%d) for nproc %q; output: %s",
					exitSetrlimitFailed, tc.nproc, out)
			}
			if got != exitSetrlimitFailed {
				t.Errorf("subprocess exit code = %d, want exitSetrlimitFailed (%d) for nproc %q — "+
					"an unparseable cap must fail as an unparseable limit does; output: %s",
					got, exitSetrlimitFailed, tc.nproc, out)
			}
		})
	}
}

// TestDispatchFailsClosedOnShortTrampolineArgv covers scenario 12.
func TestDispatchFailsClosedOnShortTrampolineArgv(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// mode selects the truncated argv the helper child builds and hands to
		// Dispatch.
		mode string
	}{
		{name: "the sentinel alone", mode: modeSentinelOnly},
		{name: "the sentinel and a limit", mode: modeSentinelLimit},
		{name: "the sentinel, a limit and an nproc cap but no binary", mode: modeSentinelLimitNproc},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the subprocess's exit code (exactly
			// exitSetrlimitFailed, so neither 0 nor exitExecFailed), and that
			// Failed recognises it.
			t.Parallel()

			got, out := runArgvHelper(t, self, tc.mode)
			if got == 0 {
				t.Fatalf("subprocess exited 0, want exitSetrlimitFailed (%d) for a sentinel argv short of four fields; output: %s",
					exitSetrlimitFailed, out)
			}
			if got == exitHelperFellThrough {
				t.Fatalf("Dispatch returned from a sentinel argv short of four fields instead of exiting "+
					"exitSetrlimitFailed (%d); output: %s", exitSetrlimitFailed, out)
			}
			if got == exitExecFailed {
				t.Errorf("subprocess exit code = exitExecFailed (%d), want exitSetrlimitFailed (%d): "+
					"a short argv must fail on its shape, not on an exec of whatever field came last; output: %s",
					got, exitSetrlimitFailed, out)
			} else if got != exitSetrlimitFailed {
				t.Errorf("subprocess exit code = %d, want exitSetrlimitFailed (%d); output: %s",
					got, exitSetrlimitFailed, out)
			}
			if !Failed(got) {
				t.Errorf("Failed(%d) = false, want true: a short trampoline argv must fail as Dispatch's own failure",
					got)
			}
		})
	}
}
