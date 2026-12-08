//go:build linux

// Tests that the task-budget pre-check (#1249) measures the budget against the
// soft RLIMIT_NPROC the trampoline will actually leave in force, clamped to
// what it inherited, rather than against the cap Args encoded: nprocSoftCap on
// its own, and a trampoline under a stricter inherited soft limit that refuses
// even though the cap it was asked for would have left room.
//
// Package memlimit, not memlimit_test: nprocSoftCap, countUIDTasks,
// rlimitNproc and exitProcessBudgetExhausted are unexported. Linux only by
// build tag, because rlimitNproc and nprocSoftCap are defined only there (#1258:
// only linux's checkTaskBudget calls nprocSoftCap; taskbudget_other_internal_test.go
// covers the no-op checkTaskBudget everywhere else).
//
// Scenario 20 cannot be staged with two chained trampolines, the shape
// nproc_test.go's scenario 11 uses. The outer trampoline execs into the inner
// one under the same pid, so both exclude the same pid, count the same other
// tasks and clamp to the same soft cap: the inner hop can never refuse a cap
// the outer one just applied. A helper process stands in for the outer hop
// instead: it lowers its own soft limit, which needs no privilege, and starts
// the trampoline as a child.
//
// Scenarios:
//
//  19. nprocSoftCap(n) is the soft value clampRequestedLimit(n, own soft, own
//     hard) returns for this process's own RLIMIT_NPROC, table-driven over a
//     cap of 1, one below, at and one above the own soft limit, at and one
//     above the own hard limit, and an unlimited cap. A row that would
//     overflow is left out. An unlimited own soft limit is first lowered to
//     this uid's task count plus 4096, and restored afterwards, so the rows
//     above the soft limit exist on every host and an nprocSoftCap that
//     returned n unclamped fails them. checks: the returned value. Not
//     parallel, because the staged limit is this whole process's
//
//  20. a trampoline whose inherited soft RLIMIT_NPROC leaves its uid fewer
//     than the reserve exits exitProcessBudgetExhausted, even though the cap
//     it was asked for, 65536 above that soft limit, would have left room.
//     The helper counts its uid's tasks, itself included, lowers only its own
//     soft limit to that count plus softCapRoom, and starts the trampoline.
//     The hard limit stays as inherited, so a check against the clamped hard
//     value would pass too. checks: the trampoline's exit code, relayed by the
//     helper, is exactly exitProcessBudgetExhausted, and its stdout is empty,
//     so cat never ran. Tasks this uid starts or stops elsewhere between the
//     helper's count and the trampoline's can push either way, so the
//     scenario passes on the first of three attempts that returns the code.
//     A check against the requested cap never returns it. Skipped as root,
//     which the pre-check never refuses (scenario 21), and on a host whose
//     hard limit is below the staged soft limit. Not parallel, so the
//     package's other subprocess scenarios add no tasks during the window
//
// Out of scope:
//   - nprocSoftCap when Getrlimit fails: RLIMIT_NPROC is always readable,
//     and no argument makes the read fail. That branch is read in review.
//   - runtime.GC() after the count: nothing a test can observe. It only
//     narrows the chance of a GC cycle mapping memory once the RLIMIT_AS
//     ceiling is in force.
package memlimit

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
)

// TestNprocSoftCap covers scenario 19.
func TestNprocSoftCap(t *testing.T) {
	// Not parallel: the staged soft limit is this whole process's.
	var own syscall.Rlimit
	if err := syscall.Getrlimit(rlimitNproc, &own); err != nil {
		t.Fatalf("Getrlimit(RLIMIT_NPROC) = %v", err)
	}
	if own.Cur == math.MaxUint64 {
		staged := countUIDTasks(uint32(os.Getuid()), 0) + 4096
		if staged < own.Max {
			restore := own
			if err := syscall.Setrlimit(rlimitNproc, &syscall.Rlimit{Cur: staged, Max: own.Max}); err != nil {
				t.Fatalf("lowering this process's soft RLIMIT_NPROC to %d: %v", staged, err)
			}
			// Raising a soft limit back up to the hard limit needs no privilege.
			t.Cleanup(func() {
				if err := syscall.Setrlimit(rlimitNproc, &restore); err != nil {
					t.Errorf("restoring this process's RLIMIT_NPROC to %d %d: %v", restore.Cur, restore.Max, err)
				}
			})
			own.Cur = staged
		}
	}

	type row struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the cap handed to nprocSoftCap.
		nproc uint64
	}
	tests := []row{
		{name: "a cap of 1 is kept", nproc: 1},
		{name: "a cap at the own soft limit is kept", nproc: own.Cur},
		{name: "a cap at the own hard limit is pulled down to the own soft limit", nproc: own.Max},
		{name: "an unlimited cap is pulled down to the own soft limit", nproc: math.MaxUint64},
	}
	if own.Cur >= 2 {
		tests = append(tests, row{name: "a cap one below the own soft limit is kept", nproc: own.Cur - 1})
	}
	if own.Cur < math.MaxUint64 {
		tests = append(tests, row{name: "a cap one above the own soft limit is pulled down to it", nproc: own.Cur + 1})
	}
	if own.Max < math.MaxUint64 {
		tests = append(tests, row{name: "a cap one above the own hard limit is pulled down", nproc: own.Max + 1})
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned soft cap.
			want, _ := clampRequestedLimit(tc.nproc, own.Cur, own.Max)
			if got := nprocSoftCap(tc.nproc); got != want {
				t.Errorf("nprocSoftCap(%d) = %d, want %d, the soft value setNprocCap would leave under "+
					"this process's own RLIMIT_NPROC %d %d (soft hard)", tc.nproc, got, want, own.Cur, own.Max)
			}
		})
	}
}

// softCapHelperEnv names the environment variable that turns
// TestDispatchSoftCapHelper into scenario 20's helper process; its value is
// the resolved path of cat. softCapHelperName is the -test.run pattern that
// selects the helper, anchored so it cannot match the parent test as well.
const (
	softCapHelperEnv  = "MEMLIMIT_SOFT_CAP_HELPER"
	softCapHelperName = "^TestDispatchSoftCapHelper$"
)

// softCapRoom is how far above its uid's task count the helper sets its own
// soft RLIMIT_NPROC. It is below targetTaskReserve, so the trampoline has to
// refuse, and above what a Go runtime with GOMAXPROCS=1 needs to boot and scan
// /proc, so the trampoline gets as far as the check.
const softCapRoom = 20

// Exit statuses of scenario 20's helper for its own failures. Neither collides
// with Dispatch's codes, the testing package's, or exitHelperFellThrough.
const (
	// exitSoftCapHelperNoRoom means this host's hard RLIMIT_NPROC is below the
	// soft limit the helper would stage, so the scenario cannot run here.
	exitSoftCapHelperNoRoom = 98
	// exitSoftCapHelperStartFailed means the trampoline could not be started,
	// usually because tasks started elsewhere took the staged room first.
	exitSoftCapHelperStartFailed = 97
)

// TestDispatchSoftCapHelper is the helper half of scenario 20, not a scenario
// of its own: it runs only in a subprocess TestDispatchRefusesAgainstInheritedSoftCap
// started, and skips otherwise. It lowers its own soft RLIMIT_NPROC to
// softCapRoom above its uid's task count and starts a trampoline that asks for
// a far larger cap. It exits with the trampoline's own exit code, or with one
// of its own codes above when it cannot get that far.
func TestDispatchSoftCapHelper(t *testing.T) {
	cat := os.Getenv(softCapHelperEnv)
	if cat == "" {
		t.Skip("helper process for TestDispatchRefusesAgainstInheritedSoftCap; not a scenario on its own")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	var own syscall.Rlimit
	if err := syscall.Getrlimit(rlimitNproc, &own); err != nil {
		t.Fatalf("Getrlimit(RLIMIT_NPROC) = %v", err)
	}

	soft := countUIDTasks(uint32(os.Getuid()), 0) + softCapRoom
	if soft > own.Max {
		os.Exit(exitSoftCapHelperNoRoom)
	}
	// Soft only: the hard limit stays as inherited, so only a check against
	// the clamped soft value refuses.
	if err := syscall.Setrlimit(rlimitNproc, &syscall.Rlimit{Cur: soft, Max: own.Max}); err != nil {
		t.Fatalf("lowering the helper's soft RLIMIT_NPROC to %d: %v", soft, err)
	}

	// requested alone leaves far more than the reserve above the uid's tasks.
	requested := soft + 1<<16
	ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, Args(64<<20, requested, cat, []string{"/proc/self/limits"})...)
	// GOMAXPROCS=1 keeps the trampoline's own runtime to as few threads as it
	// can boot with, inside the staged room.
	cmd.Env = []string{"GOMAXPROCS=1"}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	if err == nil {
		os.Exit(0)
	}
	// Not exitCodeOf (#1260): a trampoline that never started, usually a fork
	// refused under the staged soft cap, is an outcome the parent retries on,
	// so it has to cross as exitSoftCapHelperStartFailed. exitCodeOf would fail
	// the helper instead, and its exit 1 would no longer say what happened.
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		os.Exit(exitErr.ExitCode())
	}
	os.Exit(exitSoftCapHelperStartFailed)
}

// TestDispatchRefusesAgainstInheritedSoftCap covers scenario 20.
func TestDispatchRefusesAgainstInheritedSoftCap(t *testing.T) {
	// Attributes checked: the trampoline's exit code, relayed by the helper
	// (exactly exitProcessBudgetExhausted), and that its stdout is empty. Not
	// parallel: see scenario 20.
	if os.Getuid() == 0 {
		t.Skip("skipping: the pre-check never refuses root, whose tasks RLIMIT_NPROC does not limit")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	// outcomes records each attempt that did not return the code, for the
	// failure message.
	var outcomes []string
	for attempt := range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
		cmd := exec.CommandContext(ctx, self, "-test.run="+softCapHelperName)
		cmd.Env = append(os.Environ(), softCapHelperEnv+"="+cat)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		cancel()

		code := exitCodeOf(t, err, stderr.Bytes())
		switch code {
		case exitProcessBudgetExhausted:
			if stdout.Len() != 0 {
				t.Errorf("trampoline wrote %d bytes to stdout, want none — the target must not run once "+
					"the budget is spent:\n%s", stdout.Len(), stdout.Bytes())
			}
			t.Logf("refused on attempt %d; earlier attempts: %v", attempt+1, outcomes)
			return
		case exitSoftCapHelperNoRoom:
			t.Skip("skipping: this host's hard RLIMIT_NPROC leaves no room to stage a soft limit above " +
				"this uid's task count")
		}
		outcomes = append(outcomes, "attempt "+strconv.Itoa(attempt+1)+": exit "+strconv.Itoa(code)+
			", stdout "+strconv.Quote(stdout.String())+", stderr "+strconv.Quote(stderr.String()))
	}
	t.Errorf("no attempt exited exitProcessBudgetExhausted (%d): a trampoline under an inherited soft "+
		"RLIMIT_NPROC only %d above its uid's tasks must refuse, whatever larger cap it was asked for. "+
		"Exit 0 means it checked the requested cap and ran cat; %d means it could not be started:\n%v",
		exitProcessBudgetExhausted, softCapRoom, exitSoftCapHelperStartFailed, outcomes)
}
