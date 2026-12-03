// Tests that a child started through the trampoline runs under the
// RLIMIT_NPROC cap Args encoded, soft and hard alike (#1237).
//
// Package memlimit_test, so the child is this test binary re-invoked through
// memlimit_test.go's TestMain, the same seam cmd/mediaserver's main gives the
// real trampoline, as nonewprivs_test.go does. The child execs cat on its own
// /proc/self/limits: after the exec cat is the process the cap has to be on,
// so the kernel's own answer for the target is what is read, not the
// trampoline's.
//
// The cap is clamped like RLIMIT_AS (clampRequestedLimit): it can lower what
// this test process already runs under, never raise it. The expectation is
// therefore worked out from this process's own Max processes line, so the
// scenario holds on a host whose hard limit is already below the requested
// cap. On a typical host, unprivileged with an unlimited or large hard limit
// and a uid holding few tasks, it reads exactly "512 512".
//
// The cap is also sized against the trampoline's own pre-check (#1249), which
// refuses a cap that leaves the target less than memlimit.TargetTaskReserve
// tasks beyond what its uid already holds: each scenario asks for at least
// twice the reserve plus a margin above this uid's current task count, so a
// shared CI uid that already runs many tasks still sees the cap applied rather
// than refused. A host whose own limit leaves no such room skips instead; the
// refusal itself is scenario 16's (taskbudget_internal_test.go).
//
// Scenarios:
//
//  10. a trampolined child runs under the RLIMIT_NPROC cap Args encoded —
//     table-driven: a cap of 512, or more when this uid's task count needs it,
//     shows Max processes soft and hard each equal to clampRequestedLimit(cap,
//     this process's soft, this process's hard); a
//     cap of 0 leaves RLIMIT_NPROC alone, so soft and hard equal this
//     process's own. checks: that the child's /proc/self/limits has exactly
//     one Max processes line, and its soft and hard values. Linux only: the
//     cap and /proc/self/limits are linux's and Dispatch sets the cap only
//     there; the test skips elsewhere. Runs unprivileged: lowering one's own
//     limit needs no privilege
//
//  11. a cap above the RLIMIT_NPROC hard limit the trampoline already runs
//     under is clamped to that limit, not raised to the request — staged with
//     two trampolines chained: the first lowers RLIMIT_NPROC to a stricter cap
//     and execs this test binary again, whose TestMain runs the second, which
//     asks for twice that cap and execs cat on /proc/self/limits. checks: that
//     the child exits 0 and its Max processes soft and hard equal what the
//     first hop left. Without the clamp an unprivileged run fails with EPERM
//     and a root run, which may raise a hard limit, shows the doubled request.
//     Linux only, as scenario 10
//
//  21. a root trampoline applies a cap of 2 and execs its target, never
//     refusing for the task budget (#1249), since the kernel does not hold
//     root to RLIMIT_NPROC. checks: the child exits 0 and its Max processes
//     soft and hard equal clampRequestedLimit(2, this process's soft, this
//     process's hard). Runs only as root on linux and skips otherwise; as any
//     other uid the same argv is scenario 16's refusal
//
// Out of scope:
//   - Off linux the cap is ignored; nothing there can read it back, and the
//     argv layout that carries it is scenario 8's.
//   - A fork actually refused at the cap: that is the kernel's rule once the
//     limit is in place, not Dispatch's.
//   - A Setrlimit that fails: no unprivileged argv makes a lowered RLIMIT_NPROC
//     fail, and the clamp keeps the request at or below the current hard limit.
package memlimit_test

import (
	"context"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// maxProcesses returns the soft and hard values of the one "Max processes"
// line in a /proc/<pid>/limits body, "unlimited" read as math.MaxUint64, the
// value RLIM_INFINITY has. It fails t unless there is exactly one such line
// and both values parse.
func maxProcesses(t *testing.T, limits []byte) (soft, hard uint64) {
	t.Helper()

	var lines []string
	for line := range strings.Lines(string(limits)) {
		if strings.HasPrefix(line, "Max processes") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("limits has %d Max processes lines, want 1:\n%s", len(lines), limits)
	}
	// "Max processes  <soft>  <hard>  processes": the label is two words.
	fields := strings.Fields(lines[0])
	if len(fields) < 4 {
		t.Fatalf("Max processes line %q has %d fields, want at least 4", lines[0], len(fields))
	}
	return parseLimit(t, fields[2]), parseLimit(t, fields[3])
}

// parseLimit reads one value of a /proc/<pid>/limits line: "unlimited" as
// math.MaxUint64, anything else as a decimal uint64. It fails t otherwise.
func parseLimit(t *testing.T, field string) uint64 {
	t.Helper()

	if field == "unlimited" {
		return math.MaxUint64
	}
	v, err := strconv.ParseUint(field, 10, 64)
	if err != nil {
		t.Fatalf("limit value %q: %v", field, err)
	}
	return v
}

// taskRoom returns the number of tasks this test process's real uid holds right
// now, itself included, and room, the smallest cap these scenarios ask for so
// the trampoline's task-budget pre-check (#1249) leaves it applied: that count
// plus twice memlimit.TargetTaskReserve plus a margin of 64, so tasks the uid
// gains between this count and the trampoline's own do not tip it into a
// refusal. Off linux the count is 0, but every caller has skipped by then.
func taskRoom() (tasks, room uint64) {
	tasks = memlimit.CountUIDTasks(uint32(os.Getuid()), 0)
	return tasks, tasks + 2*memlimit.TargetTaskReserve + 64
}

// skipWithoutRoom skips t when appliedSoft, the soft cap a scenario's
// trampoline will apply once clamped to this host's own limit, leaves no room
// for the target beyond the tasks this uid already holds: the trampoline then
// refuses rather than applies the cap, which is scenario 16's to check, not
// this file's. Root is never skipped, since the pre-check does not count root's
// tasks.
func skipWithoutRoom(t *testing.T, appliedSoft, tasks uint64) {
	t.Helper()

	if os.Getuid() != 0 && appliedSoft < tasks+2*memlimit.TargetTaskReserve {
		t.Skipf("skipping: this host's RLIMIT_NPROC leaves a cap of %d, too little above the %d tasks this "+
			"uid holds for the trampoline to apply it rather than refuse", appliedSoft, tasks)
	}
}

// TestDispatchClampsRLimitNprocToInheritedHardLimit covers scenario 11.
func TestDispatchClampsRLimitNprocToInheritedHardLimit(t *testing.T) {
	// Attributes checked: the chained child's exit status and its Max processes
	// soft and hard values.
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: RLIMIT_NPROC is set only on linux, and /proc/self/limits is linux's")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	own, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatalf("reading this process's /proc/self/limits: %v", err)
	}
	ownSoft, ownHard := maxProcesses(t, own)
	tasks, room := taskRoom()

	// stricter is the first hop's cap: low enough to sit below the second
	// hop's request, high enough that the Go runtime of the re-exec'd test
	// binary can still start its threads under it on a shared CI uid, and
	// that neither hop's task-budget pre-check (#1249) refuses it. A host
	// already stricter than this keeps its own hard limit, which the second
	// hop's request still exceeds.
	stricter := min(max(4096, room), ownHard)
	skipWithoutRoom(t, min(stricter, ownSoft), tasks)
	requested := 2 * stricter
	// The first hop lowers hard to stricter and soft to no more than that or
	// its own; the second must leave both exactly there.
	wantHard := stricter
	wantSoft := min(stricter, ownSoft)

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	// The first hop's ceiling is RLIM_INFINITY, which the RLIMIT_AS clamp turns
	// into this process's own, so the re-exec'd Go binary starts unbounded; the
	// second hop's only has to admit cat, as in TestDispatchSetsRLimitNproc.
	inner := memlimit.Args(64<<20, requested, cat, []string{"/proc/self/limits"})
	argv := memlimit.Args(math.MaxUint64, stricter, self, inner)
	out, err := exec.CommandContext(ctx, self, argv...).Output()
	if err != nil {
		t.Fatalf("chained subprocess = %v, want exit 0 — a cap of %d above the inherited hard limit %d "+
			"must be clamped to it, not refused:\n%s", err, requested, stricter, out)
	}

	soft, hard := maxProcesses(t, out)
	if soft != wantSoft || hard != wantHard {
		t.Errorf("child's Max processes = %d %d (soft hard), want %d %d: a cap of %d under an inherited "+
			"hard limit of %d must never raise it (this process: %d %d):\n%s",
			soft, hard, wantSoft, wantHard, requested, stricter, ownSoft, ownHard, out)
	}
}

// TestDispatchSkipsTaskBudgetAsRoot covers scenario 21.
func TestDispatchSkipsTaskBudgetAsRoot(t *testing.T) {
	// Attributes checked: the child's exit status and its Max processes soft
	// and hard values.
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: RLIMIT_NPROC is set only on linux, and /proc/self/limits is linux's")
	}
	if os.Getuid() != 0 {
		t.Skip("skipping: only a root trampoline skips the task-budget check")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	own, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatalf("reading this process's /proc/self/limits: %v", err)
	}
	ownSoft, ownHard := maxProcesses(t, own)
	// A cap of 2 is below memlimit.TargetTaskReserve on its own, so a check
	// that ran for root would refuse it whatever root's task count.
	const nprocCap = 2
	wantHard := min(nprocCap, ownHard)
	wantSoft := min(nprocCap, ownSoft, wantHard)

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	argv := memlimit.Args(64<<20, nprocCap, cat, []string{"/proc/self/limits"})
	out, err := exec.CommandContext(ctx, self, argv...).Output()
	if err != nil {
		t.Fatalf("subprocess = %v, want exit 0 — a root trampoline must not refuse a cap of %d for "+
			"the task budget, since the kernel does not limit root's tasks:\n%s", err, nprocCap, out)
	}

	soft, hard := maxProcesses(t, out)
	if soft != wantSoft || hard != wantHard {
		t.Errorf("child's Max processes = %d %d (soft hard), want %d %d for a cap of %d "+
			"(this process: %d %d):\n%s", soft, hard, wantSoft, wantHard, nprocCap, ownSoft, ownHard, out)
	}
}

// TestDispatchSetsRLimitNproc covers scenario 10.
func TestDispatchSetsRLimitNproc(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: RLIMIT_NPROC is set only on linux, and /proc/self/limits is linux's")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	own, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatalf("reading this process's /proc/self/limits: %v", err)
	}
	ownSoft, ownHard := maxProcesses(t, own)
	tasks, room := taskRoom()

	// nprocCap is 512, or more when this uid already holds so many tasks that
	// the trampoline's task-budget pre-check (#1249) would refuse 512.
	nprocCap := max(512, room)
	// clampedHard and clampedSoft are what nprocCap must come out as here:
	// hard no higher than this process's own hard, soft no higher than its own
	// soft, and soft never above hard — clampRequestedLimit's rule.
	clampedHard := min(nprocCap, ownHard)
	clampedSoft := min(nprocCap, ownSoft, clampedHard)
	skipWithoutRoom(t, clampedSoft, tasks)

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the RLIMIT_NPROC cap handed to Args.
		nproc uint64
		// wantSoft and wantHard are the child's Max processes values.
		wantSoft, wantHard uint64
	}{
		{
			name:     "a cap of 512 or above the uid's task count is the child's soft and hard limit",
			nproc:    nprocCap,
			wantSoft: clampedSoft,
			wantHard: clampedHard,
		},
		{
			name:     "a cap of 0 leaves the inherited limit alone",
			nproc:    0,
			wantSoft: ownSoft,
			wantHard: ownHard,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the child's Max processes soft and hard values.
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
			defer cancel()
			// As in TestDispatchReachesRealTarget, the ceiling only has to admit cat.
			argv := memlimit.Args(64<<20, tc.nproc, cat, []string{"/proc/self/limits"})
			out, err := exec.CommandContext(ctx, self, argv...).Output()
			if err != nil {
				t.Fatalf("subprocess = %v", err)
			}

			soft, hard := maxProcesses(t, out)
			if soft != tc.wantSoft || hard != tc.wantHard {
				t.Errorf("child's Max processes = %d %d (soft hard), want %d %d for a cap of %d "+
					"(this process: %d %d) — a media child under a pool uid must not be able to "+
					"fork without bound (#1237):\n%s",
					soft, hard, tc.wantSoft, tc.wantHard, tc.nproc, ownSoft, ownHard, out)
			}
		})
	}
}
