//go:build !linux

package memlimit

import "syscall"

// setNoNewPrivs does nothing off linux, where no_new_privs does not exist and
// Dispatch never calls it; it is defined so Dispatch's linux branch compiles
// on every GOOS.
func setNoNewPrivs() syscall.Errno {
	return 0
}
