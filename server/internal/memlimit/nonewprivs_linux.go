//go:build linux

package memlimit

import "syscall"

// prSetNoNewPrivs is PR_SET_NO_NEW_PRIVS from linux/prctl.h, which package
// syscall does not name.
const prSetNoNewPrivs = 38

// setNoNewPrivs sets no_new_privs on the calling thread and returns the
// prctl's errno, zero on success. The bit survives execve, so a target exec'd
// from this thread can never gain privileges through a setuid, setgid or
// file-capability binary (#959). It is per thread: the caller locks itself to
// its OS thread first, so the execve runs on the thread that has the bit.
//
// A raw syscall that allocates nothing, so Dispatch can make it below its
// ceiling.
func setNoNewPrivs() syscall.Errno {
	_, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0)
	return errno
}
