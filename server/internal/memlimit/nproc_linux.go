//go:build linux

package memlimit

// setNprocCap lowers this process's RLIMIT_NPROC to nproc, soft and hard, each
// clamped to what this process already runs under (setClampedLimit), so the
// exec'd target and everything it forks can never hold more than nproc tasks
// under its real uid (#1237). Lowering a limit needs no privilege, which is why
// the child sets it here rather than the server through prlimit: that needs
// CAP_SYS_RESOURCE once the child has dropped its uid. A Getrlimit error leaves
// the request unclamped, as it does for RLIMIT_AS.
//
// It allocates nothing, so Dispatch can call it on its no-allocation path.
func setNprocCap(nproc uint64) error {
	return setClampedLimit(rlimitNproc, nproc)
}

// nprocSoftCap returns the soft RLIMIT_NPROC setNprocCap(nproc) would leave in
// force, without changing anything: the Cur of the same clampedRlimit, so nproc
// clamped the same way, or nproc as asked when this process's own limit cannot
// be read. checkTaskBudget checks the task budget against it before lowering the
// limit (#1249), so the /proc scan that counts the budget still runs under the
// inherited limit, where the Go runtime can start a thread if it needs one.
func nprocSoftCap(nproc uint64) uint64 {
	return clampedRlimit(rlimitNproc, nproc).Cur
}
