package media

import (
	"context"
	"log/slog"
	"os/exec"
	"sync"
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
// changed by it. The warning goes out through logger.WarnContext with ctx,
// runChild's, so a context-aware handler sees the run's own values (#1091).
//
// gate is the one armGroupCancel returned for cmd, or nil for a command whose
// Cancel was never armed. finishChild closes it right before cmd.Wait, so from
// then on a Cancel kills the leader alone (#1087).
//
// After the reap it untracks the leader and runs sweepDescendants, which,
// once EnableDescendantSweep has turned it on, kills and reaps the
// descendants that left the group before the leader exited and were
// re-parented to this process (#962).
//
// kill is a parameter so a test can observe the leader's state at the moment
// of the kill; runChild passes killGroup.
func finishChild(ctx context.Context, cmd *exec.Cmd, gate *reapGate, kill func(pid int) error, logger *slog.Logger) error {
	pid := cmd.Process.Pid
	// INVARIANT: cmd.Wait is pid's only reaper. A SIGCHLD set to SIG_IGN or a stray
	// wait4(-1) anywhere in the process makes waitid fail ECHILD and skips the kill,
	// as does a seccomp profile denying waitid; the warning is what makes that loud.
	// The armed Cancel leans on the same invariant; if it is broken, a Cancel's
	// group kill can follow an automatic reap, with the wrapped-pid residual
	// finishchild_other.go accepts.
	err := waitExited(pid)
	if err == nil {
		// Before Wait, not after: this also kills group members holding the child's
		// output pipes, so Wait does not wait out WaitDelay on them.
		_ = kill(pid)
	}
	// Closed before the warning: a failed waitid may mean the leader is already
	// reaped, so no Cancel may signal -pid while the log handler runs.
	gate.beginReap()
	if err != nil {
		logger.WarnContext(ctx, "could not wait for the child without reaping it; its process group is not killed",
			"pid", pid, "error", err)
	}
	err = cmd.Wait()
	// After the reap: the leader's own children are re-parented here when it
	// exits, so by now every descendant that left its group is this process's
	// child, for the sweep to kill (#962). Untracked only after the reap too: an
	// unreaped leader left untracked is an orphan to a concurrent run's sweep,
	// whose Wait would steal cmd.Wait's.
	untrack(cmd)
	sweepDescendants(ctx, logger)
	return err
}

// reapGate tells an armed Cancel whether the leader may already be reaped
// (#1087). While reaping is false, cmd.Wait has not been called, and since it
// is the leader's only reaper (see finishChild's INVARIANT) the leader's pid
// is still held and -pid can only name this child's group. Cancel and
// beginReap both hold mu, so a Cancel either finishes its group kill before
// cmd.Wait is called or sees reaping set and kills the leader alone.
type reapGate struct {
	// mu serialises Cancel's kills with beginReap.
	mu sync.Mutex
	// reaping is set by beginReap, just before finishChild calls cmd.Wait.
	reaping bool
}

// beginReap closes the gate: every Cancel after it kills the leader alone. A
// nil gate, for a command armGroupCancel never saw, does nothing.
func (g *reapGate) beginReap() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.reaping = true
	g.mu.Unlock()
}

// armGroupCancel replaces cmd's Cancel, before cmd is started, with one that
// also kills the leader's process group for as long as the returned gate is
// open, so a leader stuck in uninterruptible sleep no longer leaves its group
// running until it exits (#1079, #1087). The leader is killed first and its
// result is what Cancel returns, so exec.Cmd reads a cancelled run exactly as
// it does with childCmd's leader-only Cancel; kill's error is ignored, as in
// finishChild. The gate must be handed to finishChild, which closes it before
// the reap; runChild passes killGroup as kill.
func armGroupCancel(cmd *exec.Cmd, kill func(pid int) error) *reapGate {
	gate := &reapGate{}
	cmd.Cancel = func() error {
		gate.mu.Lock()
		defer gate.mu.Unlock()
		err := cmd.Process.Kill()
		if !gate.reaping {
			_ = kill(cmd.Process.Pid)
		}
		return err
	}
	return gate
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
			uintptr(unsafe.Pointer(&siginfo)), syscall.WEXITED|syscall.WNOWAIT, 0, 0) //nolint:gosec // waitid needs the address of a siginfo_t; the 128-byte buffer outlives the call and nothing reads it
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
