//go:build linux

package memlimit

import (
	"os"
	"runtime"
	"strconv"
	"syscall"
)

// checkTaskBudget exits exitProcessBudgetExhausted when the process cap nproc,
// as setNprocCap will clamp it (nprocSoftCap), leaves the target fewer than
// targetTaskReserve tasks because other processes of this real uid already hold
// the rest (#1249). It returns, and Dispatch goes on to apply the cap, in every
// other case: nproc zero, which applies no cap, and a root trampoline, which the
// kernel does not hold to RLIMIT_NPROC in the initial namespace (nor a process
// with CAP_SYS_RESOURCE or CAP_SYS_ADMIN, which a pool uid has dropped, so this
// check does not ask).
//
// It allocates, through countUIDTasks' /proc scan, so Dispatch must call it
// before the RLIMIT_AS ceiling, and before setNprocCap so the runtime can still
// start a thread if it wants one. Before returning it runs a GC: the scan leaves
// a few KB of garbage per pid, enough on a crowded /proc to start a GC cycle
// that could still be running, and mapping memory, once the ceiling is in
// force, where a failed mmap is a fatal runtime error on stderr rather than an
// exit Failed knows. Finishing any such cycle here, while the ceiling is still
// the inherited one, leaves nothing after it to allocate.
func checkTaskBudget(nproc uint64) {
	if nproc == 0 || syscall.Getuid() == 0 {
		return
	}
	uid := uint32(syscall.Getuid()) //nolint:gosec // a uid is a 32-bit value the kernel hands back as int
	if budgetExhausted(nprocSoftCap(nproc), countUIDTasks(uid, os.Getpid())) {
		os.Exit(exitProcessBudgetExhausted)
	}
	runtime.GC()
}

// countUIDTasks returns how many tasks, threads included, the processes in
// /proc whose real uid is uid hold, leaving out process self: the count
// RLIMIT_NPROC compares against, minus the trampoline's own threads, which
// collapse into the one target task at execve.
//
// An entry that cannot be read or parsed is skipped rather than failing the
// count: a process that exited mid-listing, or one /proc's hidepid hides.
// hidepid gates on ptrace access, not on uid, so it does hide a process of the
// reader's own uid once that process has made itself non-dumpable
// (PR_SET_DUMPABLE 0): under hidepid=1 or above a leftover can keep its tasks
// out of this count on purpose. Skipping can only undercount, so Dispatch
// falls back to exec'ing as it did before #1249 and never refuses a budget
// that was not spent. An unlistable /proc counts 0 for the same reason.
//
// Tasks of uid outside this pid namespace are invisible here; ADR 0033
// requires the child range not to collide with a uid used elsewhere.
func countUIDTasks(uid uint32, self int) uint64 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var total uint64
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == self {
			continue
		}
		status, err := os.ReadFile("/proc/" + entry.Name() + "/status")
		if err != nil {
			continue
		}
		// Listing /proc yields thread-group leaders only, never their other
		// threads, so adding each leader's Threads: counts every task once.
		if realUID, threads, ok := parseTaskStatus(status); ok && realUID == uid {
			total += threads
		}
	}
	return total
}
