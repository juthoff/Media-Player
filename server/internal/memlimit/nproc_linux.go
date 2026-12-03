//go:build linux

package memlimit

import "syscall"

// setNprocCap lowers this process's RLIMIT_NPROC to nproc, soft and hard, each
// clamped to what this process already runs under (clampRequestedLimit), so
// the exec'd target and everything it forks can never hold more than nproc
// tasks under its real uid (#1237). Lowering a limit needs no privilege, which
// is why the child sets it here rather than the server through prlimit: that
// needs CAP_SYS_RESOURCE once the child has dropped its uid. A Getrlimit error
// leaves the request unclamped, as Dispatch does for RLIMIT_AS.
//
// Raw Getrlimit and Setrlimit calls that allocate nothing, so Dispatch can make
// them on its no-allocation path.
func setNprocCap(nproc uint64) error {
	rlim := syscall.Rlimit{Cur: nproc, Max: nproc}
	var current syscall.Rlimit
	if syscall.Getrlimit(rlimitNproc, &current) == nil {
		rlim.Cur, rlim.Max = clampRequestedLimit(nproc, current.Cur, current.Max)
	}
	return syscall.Setrlimit(rlimitNproc, &rlim)
}

// nprocSoftCap returns the soft RLIMIT_NPROC setNprocCap(nproc) would leave in
// force, without changing anything: nproc clamped the same way, or nproc as
// asked when this process's own limit cannot be read. Dispatch checks the task
// budget against it before lowering the limit (#1249), so the /proc scan that
// counts the budget still runs under the inherited limit, where the Go runtime
// can start a thread if it needs one.
func nprocSoftCap(nproc uint64) uint64 {
	var current syscall.Rlimit
	if syscall.Getrlimit(rlimitNproc, &current) != nil {
		return nproc
	}
	soft, _ := clampRequestedLimit(nproc, current.Cur, current.Max)
	return soft
}
