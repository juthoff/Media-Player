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
