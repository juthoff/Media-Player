// Tests for memlimit.Args and memlimit.Dispatch.
//
// Package memlimit_test: TestMain, in this file, is what every scenario here
// relies on — it gives this test binary the same trampoline seam a real
// caller has.
//
// Dispatch's success path replaces the process image, which never returns —
// so the only way to observe it is from outside the process it runs in.
// TestMain is what makes that possible: called with the sentinel argv Args
// built, this test binary becomes the trampoline itself, exactly as
// cmd/mediaserver's main and internal/media's own TestMain do. A subprocess
// spawned from a scenario below is therefore not a fake standing in for the
// mechanism; it is the mechanism, running for real.
//
// RLIMIT_AS enforcement itself is not asserted here. It is platform-specific
// (verified separately, by hand, against real linux/arm64 — see the package
// comment) and proven end to end against a real ffprobe in
// internal/media/memorylimit_test.go, which is where a refusal actually
// matters. What this file owns is the mechanism Dispatch is responsible for
// on every platform: recognising its own sentinel, leaving anything else
// alone, and reaching the real target with its arguments intact — or failing
// closed, with a distinguishable exit, when it cannot.
//
// Scenarios:
//
//  1. an argv Args did not build is left alone — checks: Dispatch returns
//     rather than exiting or exec'ing, for a nil and an empty argv, a short
//     one that opens with an ordinary word, and two whose first element merely
//     resembles the sentinel — one element alone and one at the full four
//     (sentinel, limit, nproc, binary) — proving the comparison against
//     args[0] is exact rather than a prefix match whatever the argv's length.
//     The one-element near-miss also pins that exactness below four elements,
//     where a sentinel-led argv must fail closed instead (scenario 12,
//     dispatch_internal_test.go)
//
//  2. a trampoline invocation reaches its real target with its arguments
//     intact — checks: a subprocess built from Args exec's into /bin/echo and
//     its stdout is exactly the given arguments
//
//  3. an unparseable limit fails closed — checks: the subprocess exits with
//     exitSetrlimitFailed, distinguishable via Failed, rather than hanging or
//     exec'ing anyway
//
//  4. a target that cannot be started fails closed the same way — checks: the
//     subprocess exits with exitExecFailed, distinguishable via Failed
//
//  5. clampRequestedLimit's own arithmetic, table-driven over a tighter
//     existing soft limit, a tighter existing hard limit, neither, and both
//     at once — checks: the (soft, hard) pair returned for each, including
//     that soft never ends up above hard once hard has been narrowed
//     further than soft was on its own. Run directly against the pure
//     function rather than through Dispatch and a real Getrlimit, which is
//     what makes this scenario runnable on every platform, this test binary
//     included, without staging a real pre-existing rlimit — see the point
//     this closes below.
//
//  8. Args lays its argv out as the sentinel, the decimal RLIMIT_AS limit, the
//     decimal RLIMIT_NPROC cap, the binary and then the binary's own arguments
//     (#1237), table-driven over a cap with arguments, a zero cap (leave
//     RLIMIT_NPROC alone) and no arguments at all — checks: argv's length,
//     every element after the first, element for element, and that the first
//     is the same sentinel whatever the values, so it is a constant and not
//     one of them. Scenarios 9 and 10 (dispatch_internal_test.go,
//     nproc_test.go) prove Dispatch reads the cap from where Args puts it.
//
//  13. Failed recognises exactly Dispatch's own exit codes, table-driven over
//     0, 1, 69, 70, 71, 72 and 73 — checks: the returned bool, true for 70
//     (the limit, cap or argv was refused), 71 (the target could not be
//     started) and 72 (the uid's task budget was already spent, #1249), false
//     for success, an ordinary refusal and the codes either side of the range.
//     Run against the literal codes rather than the unexported constants, so a
//     constant renumbered by mistake fails here instead of moving with it
//
//  22. ProcessBudgetExhausted singles out the one Failed code that means the
//     uid's task budget was already spent (#1257), table-driven over 0, 1,
//     69, 70, 71, 72 and 73 — checks: the returned bool, true for 72 alone,
//     false for the two other codes Failed recognises (70, 71), for success,
//     an ordinary refusal and the codes either side of the range. Literal
//     codes, as scenario 13, so a renumbered constant fails here too
//
//  23. the real target runs with exactly one environment variable,
//     MALLOC_ARENA_MAX=1, and nothing the trampoline itself inherited (#1555),
//     table-driven over a trampoline started with an empty environment, one
//     carrying MEDIAPLAYER_STREAMING_SIGNING_KEY and an unrelated variable, and
//     one already carrying a different MALLOC_ARENA_MAX — checks: the target's
//     environment, as `env` prints it, line for line. One arena keeps ffmpeg
//     7's per-thread malloc arenas from reserving address space the RLIMIT_AS
//     ceiling has to pay for; the signing key must never reach ffprobe or
//     ffmpeg
//
// Out of scope:
//   - RLIMIT_AS actually bounding anything. See the package comment and
//     internal/media/memorylimit_test.go, above.
//   - Setrlimit actually applying the RLIMIT_AS ceiling setClampedLimit
//     computed: reproducing a pre-existing rlimit to
//     drive that end to end requires a limit already in place before the
//     test binary starts, which is a fact about the test runner's own
//     environment rather than something a scenario here can stage (verified
//     by hand instead — see the package comment's "What was verified before
//     this shipped"). clampRequestedLimit's own arithmetic, the part #212's
//     review actually found a bug in, is covered directly by scenario 5
//     instead, which needs no such staging.
package memlimit_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// subprocessTimeout bounds every scenario below that spawns a real
// subprocess. Generous relative to what any of them should take — a bare
// exec or an immediate exit — and short enough that a Dispatch which
// regressed to falling through instead of exiting (running this whole suite
// again, in a child, forever) fails the test rather than hanging the run.
const subprocessTimeout = 10 * time.Second

// TestMain gives this test binary the trampoline seam a real caller has.
// Every subprocess a scenario below spawns is this same binary, re-invoked;
// without this, Dispatch's sentinel would never be recognised and every
// scenario that spawns a subprocess would simply run the test suite again.
func TestMain(m *testing.M) {
	memlimit.Dispatch(os.Args[1:])
	os.Exit(m.Run())
}

// TestDispatchIgnoresNonTrampolineArgs covers scenario 1.
func TestDispatchIgnoresNonTrampolineArgs(t *testing.T) {
	// Attributes checked: that Dispatch returns rather than exiting, for argv
	// shapes that resemble but do not match a trampoline invocation. Run
	// in-process — a Dispatch that wrongly exec'd or exited here would take
	// the whole test binary down with it, which is itself the failure.
	t.Parallel()

	for _, args := range [][]string{
		nil,
		{},
		{"too", "short"},
		// A near-miss sentinel on its own. A sentinel-led argv this short fails
		// closed (scenario 12), so this is what proves that only the exact
		// sentinel does: a prefix match here would exit 70 and take the test
		// binary down with it.
		{"__mediaserver_memlimit_trampoline__not_quite"},
		// The same near-miss at the full four elements an invocation carries
		// (sentinel, limit, nproc, binary), every field after the first well
		// formed, so nothing but the inexact sentinel stands between this argv
		// and an exec of /bin/echo.
		{"__mediaserver_memlimit_trampoline__not_quite", "134217728", "0", "/bin/echo"},
	} {
		memlimit.Dispatch(args)
	}
}

// TestDispatchReachesRealTarget covers scenario 2.
func TestDispatchReachesRealTarget(t *testing.T) {
	// Attributes checked: that a subprocess given a trampoline invocation
	// exec's into the real binary rather than merely reporting success, and
	// that the real binary's own argv is exactly what was asked for.
	t.Parallel()

	echo, err := exec.LookPath("echo")
	if err != nil {
		t.Skip("skipping: no echo on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	// The ceiling only has to admit a dynamically linked echo; what it bounds is
	// not what this asserts (see the file comment), so it is not a measured value.
	argv := memlimit.Args(64<<20, 0, echo, []string{"trampoline", "worked"})
	out, err := exec.CommandContext(ctx, self, argv...).Output()
	if err != nil {
		t.Fatalf("subprocess = %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "trampoline worked" {
		t.Errorf("subprocess printed %q, want %q", got, "trampoline worked")
	}
}

// TestDispatchGivesTargetOnlyOneMallocArena covers scenario 23.
func TestDispatchGivesTargetOnlyOneMallocArena(t *testing.T) {
	t.Parallel()

	envBinary, err := exec.LookPath("env")
	if err != nil {
		t.Skip("skipping: no env on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	// want is the target's whole environment, whatever the trampoline was
	// started with.
	want := []string{"MALLOC_ARENA_MAX=1"}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// trampolineEnv is the environment the trampoline subprocess itself is
		// started with.
		trampolineEnv []string
	}{
		{
			name:          "a trampoline started with no environment",
			trampolineEnv: []string{},
		},
		{
			name: "a trampoline carrying the signing key and another variable passes neither on",
			trampolineEnv: []string{
				"MEDIAPLAYER_STREAMING_SIGNING_KEY=secret",
				"FOO=bar",
			},
		},
		{
			name:          "a trampoline carrying its own MALLOC_ARENA_MAX passes on only the one arena",
			trampolineEnv: []string{"MALLOC_ARENA_MAX=8"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the target's environment as env prints it, one
			// variable per line, compared line for line.
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
			defer cancel()
			// The ceiling only has to admit a dynamically linked env, as in
			// scenario 2; it is not a measured value.
			cmd := exec.CommandContext(ctx, self, memlimit.Args(64<<20, 0, envBinary, nil)...)
			cmd.Env = tc.trampolineEnv
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("subprocess = %v", err)
			}
			got := strings.Fields(string(out))
			if !slices.Equal(got, want) {
				t.Errorf("target environment = %q, want exactly %q", got, want)
			}
		})
	}
}

// TestDispatchFailsClosedOnUnparseableLimit covers scenario 3.
func TestDispatchFailsClosedOnUnparseableLimit(t *testing.T) {
	// Attributes checked: that a limit Args never produces (Args itself only
	// ever writes a decimal FormatUint) still exits with exitSetrlimitFailed
	// rather than exec'ing anyway — the parse failure has to be fatal, not
	// ignored, because a caller that reaches Dispatch believes a bound is
	// about to be applied. Built from Args itself, with the limit argument
	// overwritten afterwards, rather than a hand-spelled sentinel: the two
	// have no other tie to each other, and a rename of the unexported const
	// would leave a hand-spelled copy silently wrong.
	t.Parallel()

	echo, err := exec.LookPath("echo")
	if err != nil {
		t.Skip("skipping: no echo on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	argv := memlimit.Args(64<<20, 0, echo, nil)
	argv[1] = "not-a-number"

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	got := memlimit.ExitCodeOf(t, exec.CommandContext(ctx, self, argv...).Run(), nil)
	if got == 0 {
		t.Fatal("subprocess exited 0, want a non-zero exit for an unparseable limit")
	}
	if !memlimit.Failed(got) {
		t.Errorf("subprocess exit code = %d, want one memlimit.Failed recognises", got)
	}
}

// TestDispatchFailsClosedOnUnstartableTarget covers scenario 4.
func TestDispatchFailsClosedOnUnstartableTarget(t *testing.T) {
	// Attributes checked: that a trampoline invocation naming a target that
	// does not exist exits with exitExecFailed rather than falling through —
	// a fall-through here would have the subprocess run this whole test suite
	// again, as a child of itself.
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	argv := memlimit.Args(64<<20, 0, "/nonexistent/binary-memlimit-test", nil)
	got := memlimit.ExitCodeOf(t, exec.CommandContext(ctx, self, argv...).Run(), nil)
	if got == 0 {
		t.Fatal("subprocess exited 0, want a non-zero exit for a target that does not exist")
	}
	if !memlimit.Failed(got) {
		t.Errorf("subprocess exit code = %d, want one memlimit.Failed recognises", got)
	}
}

// TestFailed covers scenario 13.
func TestFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// exitCode is the child's exit status handed to Failed.
		exitCode int
		// want is what Failed must return.
		want bool
	}{
		{name: "success is the target's own", exitCode: 0, want: false},
		{name: "an ordinary refusal is the target's own", exitCode: 1, want: false},
		{name: "the code below Dispatch's range is the target's own", exitCode: 69, want: false},
		{name: "a refused limit, cap or argv is Dispatch's", exitCode: 70, want: true},
		{name: "a target that could not be started is Dispatch's", exitCode: 71, want: true},
		{name: "a task budget already spent is Dispatch's", exitCode: 72, want: true},
		{name: "the code above Dispatch's range is the target's own", exitCode: 73, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := memlimit.Failed(tc.exitCode); got != tc.want {
				t.Errorf("Failed(%d) = %t, want %t", tc.exitCode, got, tc.want)
			}
		})
	}
}

// TestProcessBudgetExhausted covers scenario 22.
func TestProcessBudgetExhausted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// exitCode is the child's exit status handed to ProcessBudgetExhausted.
		exitCode int
		// want is what ProcessBudgetExhausted must return.
		want bool
	}{
		{name: "success is not a spent budget", exitCode: 0, want: false},
		{name: "an ordinary refusal is not a spent budget", exitCode: 1, want: false},
		{name: "the code below Dispatch's range is not a spent budget", exitCode: 69, want: false},
		{name: "a refused limit, cap or argv is Dispatch's but not a spent budget", exitCode: 70, want: false},
		{name: "a target that could not be started is Dispatch's but not a spent budget", exitCode: 71, want: false},
		{name: "a task budget already spent is the spent budget", exitCode: 72, want: true},
		{name: "the code above Dispatch's range is not a spent budget", exitCode: 73, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := memlimit.ProcessBudgetExhausted(tc.exitCode); got != tc.want {
				t.Errorf("ProcessBudgetExhausted(%d) = %t, want %t", tc.exitCode, got, tc.want)
			}
		})
	}
}

// TestArgsLayout covers scenario 8.
func TestArgsLayout(t *testing.T) {
	t.Parallel()

	// sentinel is what Args puts first for one arbitrary set of values; every
	// row must lead with the same string, which is what makes it a marker
	// Dispatch can recognise rather than one of the values.
	sentinel := memlimit.Args(1, 1, "/bin/true", nil)[0]

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// limit is the RLIMIT_AS ceiling handed to Args.
		limit uint64
		// nproc is the RLIMIT_NPROC cap handed to Args.
		nproc uint64
		// binary is the target path handed to Args.
		binary string
		// args is the target's own argv handed to Args.
		args []string
		// wantTail is every element Args must return after the sentinel.
		wantTail []string
	}{
		{
			name:     "a process cap and arguments follow the limit in that order",
			limit:    512 << 20,
			nproc:    1024,
			binary:   "/usr/bin/ffprobe",
			args:     []string{"-v", "error", "/dev/fd/3"},
			wantTail: []string{"536870912", "1024", "/usr/bin/ffprobe", "-v", "error", "/dev/fd/3"},
		},
		{
			name:     "a zero process cap is encoded as 0, not dropped",
			limit:    64 << 20,
			nproc:    0,
			binary:   "/bin/cat",
			args:     []string{"/proc/self/limits"},
			wantTail: []string{"67108864", "0", "/bin/cat", "/proc/self/limits"},
		},
		{
			name:     "no arguments leaves the binary last",
			limit:    1,
			nproc:    18446744073709551615,
			binary:   "/bin/echo",
			args:     nil,
			wantTail: []string{"1", "18446744073709551615", "/bin/echo"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: len(argv), argv[0] against the sentinel, and
			// argv[1:] element for element.
			t.Parallel()

			argv := memlimit.Args(tc.limit, tc.nproc, tc.binary, tc.args)

			if len(argv) != len(tc.wantTail)+1 {
				t.Fatalf("Args(%d, %d, %q, %q) = %q (%d elements), want %d elements",
					tc.limit, tc.nproc, tc.binary, tc.args, argv, len(argv), len(tc.wantTail)+1)
			}
			if argv[0] != sentinel {
				t.Errorf("Args(...)[0] = %q, want the sentinel %q every invocation starts with", argv[0], sentinel)
			}
			if !slices.Equal(argv[1:], tc.wantTail) {
				t.Errorf("Args(%d, %d, %q, %q)[1:] = %q, want %q: limit, then nproc, then binary and its args",
					tc.limit, tc.nproc, tc.binary, tc.args, argv[1:], tc.wantTail)
			}
		})
	}
}
