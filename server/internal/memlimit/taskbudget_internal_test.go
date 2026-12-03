// Tests for the task-budget pre-check Dispatch runs, for a nonzero
// RLIMIT_NPROC cap, just before it lowers the limit (#1249): the arithmetic
// that decides whether the
// cap still leaves the target room, the /proc/<pid>/status parse it counts
// with, the count itself, and the exit a trampoline makes instead of exec'ing
// a target that would start with no room to fork.
//
// Package memlimit, not memlimit_test, for the same reason
// dispatch_internal_test.go is: budgetExhausted, parseTaskStatus,
// countUIDTasks and exitProcessBudgetExhausted are unexported. The subprocess
// scenario still runs inside the test binary memlimit_test.go's TestMain owns,
// so the trampoline it spawns is that TestMain's Dispatch.
//
// Scenarios:
//
//  14. budgetExhausted refuses a cap that leaves the target fewer than its
//     reserve of 32 tasks, table-driven over a cap far above the uid's tasks,
//     the uid's tasks plus the reserve landing exactly on the cap, one task
//     more, a cap equal to and one below the reserve with no other task, an
//     unlimited cap, others equal to the cap, and others at and near
//     math.MaxUint64 — checks: the returned bool. The last rows catch an
//     others+reserve that wraps past zero and reads as room to spare
//
//  15. parseTaskStatus reads a /proc/<pid>/status body's real uid and thread
//     count, table-driven over a realistic body whose real uid differs from
//     its effective, saved and filesystem uids, a body with no Threads line,
//     one with no Uid line, one whose Uid line carries no fields, one whose
//     Threads value is not a number, and an empty body — checks: ok, and for
//     the realistic body realUID (the first Uid field, the one RLIMIT_NPROC
//     counts by, not the effective uid 0 beside it) and threads
//
//  16. a trampoline whose applied cap leaves its uid no room exits
//     exitProcessBudgetExhausted instead of exec'ing the target — a cap of 2,
//     under a uid that already holds this test process's own threads —
//     checks: the subprocess's exit code is exactly exitProcessBudgetExhausted,
//     Failed recognises it, and the subprocess wrote nothing to stdout, so cat
//     never ran. Linux only, as the cap is; skipped as root, whose tasks
//     RLIMIT_NPROC does not limit and the pre-check therefore does not count
//
//  17. countUIDTasks sums the Threads of every task its uid holds, table-driven
//     over this process's own uid with no pid excluded and a uid no task can
//     hold — checks: the returned count is at least this process's own
//     Threads, read from /proc/self/status beforehand, for the first, and
//     exactly 0 for math.MaxUint32, which the kernel never assigns. Linux
//     only; off linux the count is 0 for any uid, checked as well
//
//  18. countUIDTasks leaves the pid it is told to skip out of the count —
//     staged by locking 128 extra OS threads into this process, so excluding
//     it has to drop the count by far more than anything else the uid starts
//     or stops between two scans — checks: the count with this pid excluded is
//     at least 64 below the count with nothing excluded, on one of three
//     attempts. Not parallel: the extra threads must be gone before
//     nproc_test.go's scenarios size their caps against this uid's count.
//     Linux only
//
// Out of scope:
//   - An unreadable or vanished /proc entry: no unprivileged test can make one
//     appear on demand between a readdir and an open; the skip is countUIDTasks'
//     own error handling, read in review.
//   - The pre-check for uid 0 here: root cannot be entered or left from a
//     test, so scenario 16 skips there. A run as root covers the skip instead,
//     as scenario 21 (nproc_test.go). The clamped soft cap the check measures
//     against is scenarios 19 and 20's (nproc_linux_internal_test.go).
//   - Whether the pre-check allocates or creates threads under the tight cap:
//     scenario 16 only passes if the trampoline reaches its exit, so a runtime
//     that died trying to start an OS thread shows up there as a wrong code.
package memlimit

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBudgetExhausted covers scenario 14.
func TestBudgetExhausted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// limit is the applied soft RLIMIT_NPROC cap.
		limit uint64
		// others is the number of tasks the uid already holds, the trampoline
		// excluded.
		others uint64
		// want is what budgetExhausted must return.
		want bool
	}{
		{name: "a cap far above the uid's tasks leaves room", limit: 1024, others: 0, want: false},
		{name: "the uid's tasks plus the reserve landing exactly on the cap leaves room", limit: 1024, others: 992, want: false},
		{name: "one task more than that is exhausted", limit: 1024, others: 993, want: true},
		{name: "a cap equal to the reserve with no other task leaves room", limit: 32, others: 0, want: false},
		{name: "a cap below the reserve is exhausted even with no other task", limit: 31, others: 0, want: true},
		{name: "an unlimited cap leaves room", limit: math.MaxUint64, others: 4096, want: false},
		{name: "others equal to the cap is exhausted", limit: 1024, others: 1024, want: true},
		{name: "others just below math.MaxUint64 does not wrap into room", limit: math.MaxUint64, others: math.MaxUint64 - 1, want: true},
		{name: "others at math.MaxUint64 does not wrap into room", limit: math.MaxUint64, others: math.MaxUint64, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := budgetExhausted(tc.limit, tc.others); got != tc.want {
				t.Errorf("budgetExhausted(%d, %d) = %t, want %t", tc.limit, tc.others, got, tc.want)
			}
		})
	}
}

// realisticStatus is a /proc/<pid>/status body as linux writes it, trimmed to
// the lines around the two parseTaskStatus reads, for a process whose real uid
// is 1000 and whose effective, saved and filesystem uids are 0 — a setuid
// program's shape, where the effective uid is the wrong one to count by.
const realisticStatus = "Name:\tcat\n" +
	"Umask:\t0022\n" +
	"State:\tR (running)\n" +
	"Tgid:\t4242\n" +
	"Ngid:\t0\n" +
	"Pid:\t4242\n" +
	"PPid:\t4100\n" +
	"TracerPid:\t0\n" +
	"Uid:\t1000\t0\t0\t0\n" +
	"Gid:\t1000\t1000\t1000\t1000\n" +
	"FDSize:\t64\n" +
	"Groups:\t1000 \n" +
	"NStgid:\t4242\n" +
	"NSpid:\t4242\n" +
	"VmPeak:\t    2368 kB\n" +
	"Threads:\t7\n" +
	"SigQ:\t0/15420\n" +
	"NoNewPrivs:\t1\n"

// TestParseTaskStatus covers scenario 15.
func TestParseTaskStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// status is the /proc/<pid>/status body handed to parseTaskStatus.
		status string
		// wantOK is the ok parseTaskStatus must return.
		wantOK bool
		// wantUID and wantThreads are the values it must return; checked only
		// when wantOK is true.
		wantUID     uint32
		wantThreads uint64
	}{
		{
			name:        "the real uid, not the effective one, and the thread count",
			status:      realisticStatus,
			wantOK:      true,
			wantUID:     1000,
			wantThreads: 7,
		},
		{
			name:   "no Threads line",
			status: strings.Replace(realisticStatus, "Threads:\t7\n", "", 1),
			wantOK: false,
		},
		{
			name:   "no Uid line",
			status: strings.Replace(realisticStatus, "Uid:\t1000\t0\t0\t0\n", "", 1),
			wantOK: false,
		},
		{
			name:   "a Uid line with no fields",
			status: strings.Replace(realisticStatus, "Uid:\t1000\t0\t0\t0\n", "Uid:\n", 1),
			wantOK: false,
		},
		{
			name:   "a Threads value that is not a number",
			status: strings.Replace(realisticStatus, "Threads:\t7\n", "Threads:\tmany\n", 1),
			wantOK: false,
		},
		{
			name:   "an empty body",
			status: "",
			wantOK: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ok, and realUID and threads when ok.
			t.Parallel()

			uid, threads, ok := parseTaskStatus([]byte(tc.status))

			if ok != tc.wantOK {
				t.Fatalf("parseTaskStatus(...) ok = %t, want %t (uid %d, threads %d) for:\n%s",
					ok, tc.wantOK, uid, threads, tc.status)
			}
			if !tc.wantOK {
				return
			}
			if uid != tc.wantUID {
				t.Errorf("parseTaskStatus(...) realUID = %d, want %d: RLIMIT_NPROC counts by the real uid, "+
					"the Uid line's first field", uid, tc.wantUID)
			}
			if threads != tc.wantThreads {
				t.Errorf("parseTaskStatus(...) threads = %d, want %d", threads, tc.wantThreads)
			}
		})
	}
}

// TestDispatchRefusesExhaustedTaskBudget covers scenario 16.
func TestDispatchRefusesExhaustedTaskBudget(t *testing.T) {
	// Attributes checked: the subprocess's exit code (exactly
	// exitProcessBudgetExhausted), that Failed recognises it, and that its
	// stdout is empty.
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: RLIMIT_NPROC is set only on linux, and the task count reads linux's /proc")
	}
	if os.Getuid() == 0 {
		t.Skip("skipping: RLIMIT_NPROC does not limit root, so the trampoline does not count root's tasks")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
	defer cancel()
	// A cap of 2 is below the reserve on its own, and this test process's own
	// threads already belong to the same uid, so no count could leave room.
	argv := Args(64<<20, 2, cat, []string{"/proc/self/limits"})
	cmd := exec.CommandContext(ctx, self, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()

	if err == nil {
		t.Fatalf("subprocess exited 0, want exitProcessBudgetExhausted (%d): a cap of 2 leaves the target no "+
			"room under a uid already holding this test process, so cat must not run; stdout:\n%s",
			exitProcessBudgetExhausted, stdout.Bytes())
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("subprocess error = %v, want an *exec.ExitError; stderr: %s", err, stderr.Bytes())
	}
	got := exitErr.ExitCode()
	if got != exitProcessBudgetExhausted {
		t.Errorf("subprocess exit code = %d, want exitProcessBudgetExhausted (%d) for a cap that leaves "+
			"the uid no room; stderr: %s", got, exitProcessBudgetExhausted, stderr.Bytes())
	}
	if !Failed(got) {
		t.Errorf("Failed(%d) = false, want true: a spent task budget is a fact about the machine, "+
			"not the target's verdict on the file", got)
	}
	if stdout.Len() != 0 {
		t.Errorf("subprocess wrote %d bytes to stdout, want none — the target must not run once the "+
			"budget is spent:\n%s", stdout.Len(), stdout.Bytes())
	}
}

// ownThreads returns the Threads value of this process's /proc/self/status,
// parsed here rather than by parseTaskStatus so the scenarios that compare
// against it do not lean on the parse they are checking beside. It fails t
// unless exactly one Threads line holds a decimal number.
func ownThreads(t *testing.T) uint64 {
	t.Helper()

	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatalf("reading /proc/self/status: %v", err)
	}
	var values []string
	for line := range strings.Lines(string(status)) {
		if value, ok := strings.CutPrefix(line, "Threads:"); ok {
			values = append(values, strings.TrimSpace(value))
		}
	}
	if len(values) != 1 {
		t.Fatalf("/proc/self/status has %d Threads lines, want 1:\n%s", len(values), status)
	}
	n, err := strconv.ParseUint(values[0], 10, 64)
	if err != nil {
		t.Fatalf("Threads value %q: %v", values[0], err)
	}
	return n
}

// TestCountUIDTasks covers scenario 17 on linux.
func TestCountUIDTasks(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: countUIDTasks reads linux's /proc; TestCountUIDTasksOffLinux covers other hosts")
	}
	// floor is read before any count, and a Go process does not give up its
	// threads on its own, so every count below sees at least this many of ours.
	floor := ownThreads(t)

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// uid is the real uid handed to countUIDTasks.
		uid uint32
		// self is the pid countUIDTasks must skip.
		self int
		// wantAtLeast and wantAtMost bound the returned count.
		wantAtLeast, wantAtMost uint64
	}{
		{
			// pid 0 names no process, so nothing is excluded.
			name:        "this process's uid with no pid excluded counts at least this process's threads",
			uid:         uint32(os.Getuid()),
			self:        0,
			wantAtLeast: floor,
			wantAtMost:  math.MaxUint64,
		},
		{
			// uid_t -1 is the kernel's invalid uid; no task can hold it.
			name:        "a uid no task can hold counts nothing",
			uid:         math.MaxUint32,
			self:        0,
			wantAtLeast: 0,
			wantAtMost:  0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned count against its bounds.
			t.Parallel()

			got := countUIDTasks(tc.uid, tc.self)
			if got < tc.wantAtLeast || got > tc.wantAtMost {
				t.Errorf("countUIDTasks(%d, %d) = %d, want between %d and %d (this process: %d threads)",
					tc.uid, tc.self, got, tc.wantAtLeast, tc.wantAtMost, floor)
			}
		})
	}
}

// TestCountUIDTasksOffLinux covers scenario 17 off linux.
func TestCountUIDTasksOffLinux(t *testing.T) {
	// Attributes checked: the returned count, exactly 0.
	t.Parallel()

	if runtime.GOOS == "linux" {
		t.Skip("skipping: TestCountUIDTasks covers linux")
	}
	if got := countUIDTasks(uint32(os.Getuid()), 0); got != 0 {
		t.Errorf("countUIDTasks(own uid, 0) = %d on %s, want 0: only linux has the /proc it counts",
			got, runtime.GOOS)
	}
}

// lockExtraThreads makes this process hold n more OS threads until the test
// ends, each pinned by a goroutine locked to it and parked on a channel, and
// registers a cleanup that releases them and waits for the thread count to
// fall back. A goroutine that exits while locked takes its thread with it, so
// the release ends the threads rather than leaving them idle.
func lockExtraThreads(t *testing.T, n int) {
	t.Helper()

	before := ownThreads(t)
	release := make(chan struct{})
	var locked sync.WaitGroup
	locked.Add(n)
	for range n {
		go func() {
			runtime.LockOSThread()
			locked.Done()
			<-release
		}()
	}
	// Each goroutine holds its own thread once it has locked it, so when all n
	// have, n distinct threads exist besides whatever ran before.
	locked.Wait()

	t.Cleanup(func() {
		close(release)
		// slack is room for idle threads the runtime started while the locked
		// ones were parked, which it keeps.
		const slack = 16
		deadline := time.Now().Add(helperTimeout)
		for ownThreads(t) > before+slack {
			if time.Now().After(deadline) {
				t.Errorf("this process still holds %d threads after releasing %d, want at most %d: "+
					"leftover threads would skew the caps nproc_test.go sizes against this uid's count",
					ownThreads(t), n, before+slack)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

// TestCountUIDTasksExcludesSelf covers scenario 18.
func TestCountUIDTasksExcludesSelf(t *testing.T) {
	// Attributes checked: the gap between the count with nothing excluded and
	// the count with this process's pid excluded. Not parallel: see scenario 18.
	if runtime.GOOS != "linux" {
		t.Skip("skipping: countUIDTasks reads linux's /proc")
	}

	// extra is how many threads this process gains for the scenario, and
	// extra/2 the gap excluding it must open: whatever else the uid starts or
	// stops between two back-to-back scans is far below that.
	const extra = 128
	lockExtraThreads(t, extra)

	uid := uint32(os.Getuid())
	var all, withoutSelf uint64
	for range 3 {
		all = countUIDTasks(uid, 0)
		withoutSelf = countUIDTasks(uid, os.Getpid())
		if withoutSelf+extra/2 <= all {
			return
		}
	}
	t.Errorf("countUIDTasks(%d, own pid) = %d, countUIDTasks(%d, 0) = %d: excluding this process, which "+
		"holds at least %d threads, must drop the count by at least %d", uid, withoutSelf, uid, all,
		extra, extra/2)
}
