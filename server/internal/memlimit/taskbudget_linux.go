//go:build linux

package memlimit

import (
	"os"
	"strconv"
)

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
