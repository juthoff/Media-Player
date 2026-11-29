package media

import (
	"log/slog"
	"os/exec"
	"syscall"
	"unsafe"
)

// pPID is waitid's P_PID idtype: wait for the one child whose pid is given.
// The syscall package does not export it.
const pPID = 1

// finishChild waits for cmd, which runChild started, and calls kill with the
// leader's pid once the leader has exited but before it is reaped, then reaps
// it. The error is cmd.Wait's; kill's is ignored, since a group with nothing
// left in it is the usual answer and there is nothing to do about the others.
//
// While the leader is an unreaped zombie its pid cannot be handed out again,
// so -pid still names this child's group, even when nothing is left in it to
// kill (#999). waitExited blocks until that state without reaping, so the
// reap stays cmd.Wait's. If waitExited fails, the kill is skipped rather than
// made after a reap that might already have happened, and cmd.Wait still runs
// so the child is reaped and its pipes drained. logger gets one warning per
// skipped kill (#1078), since a skip leaves the group's descendants running
// (#779); the returned error stays Wait's, so the run's own verdict is not
// changed by it.
//
// kill is a parameter so a test can observe the leader's state at the moment
// of the kill; runChild passes killGroup.
func finishChild(cmd *exec.Cmd, kill func(pid int) error, logger *slog.Logger) error {
	pid := cmd.Process.Pid
	// INVARIANT: cmd.Wait is pid's only reaper. A SIGCHLD set to SIG_IGN or a stray
	// wait4(-1) anywhere in the process makes waitid fail ECHILD and skips the kill,
	// as does a seccomp profile denying waitid; the warning is what makes that loud.
	if err := waitExited(pid); err != nil {
		logger.Warn("could not wait for the child without reaping it; its process group is not killed",
			"pid", pid, "error", err)
	} else {
		// Before Wait, not after: this also kills group members holding the child's
		// output pipes, so Wait does not wait out WaitDelay on them.
		_ = kill(pid)
	}
	return cmd.Wait()
}

// waitExited blocks until the child pid has exited, without reaping it:
// waitid(P_PID, pid, WEXITED|WNOWAIT), retried when a signal interrupts it.
// The Go runtime installs its signal handlers with SA_RESTART, so the kernel
// normally restarts an interrupted waitid; the EINTR retry is a guard.
//
// Raw syscall rather than golang.org/x/sys, which would change go.mod. The
// siginfo_t the kernel fills is 128 bytes on every linux architecture, held
// here as 16 uint64s so the buffer is 8-byte aligned; nothing here reads it.
func waitExited(pid int) error {
	var siginfo [16]uint64
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(unsafe.Pointer(&siginfo)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch errno {
		case syscall.EINTR:
			continue
		case 0:
			return nil
		default:
			return errno
		}
	}
}
