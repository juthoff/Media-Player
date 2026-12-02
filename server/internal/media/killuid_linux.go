//go:build linux

package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// procSelfStatus is where the kernel reports this process's capability sets.
const procSelfStatus = "/proc/self/status"

// procThreadStatus is the same report for the calling thread alone. A thread
// that dropped its uids has dropped its capabilities too, which the process-wide
// file does not show.
const procThreadStatus = "/proc/thread-self/status"

// prctlGetDumpable and prctlSetDumpable are prctl's PR_GET_DUMPABLE and
// PR_SET_DUMPABLE options. The syscall package does not export them.
const (
	prctlGetDumpable = 3
	prctlSetDumpable = 4
)

// killUIDThreadAttempts bounds how many fresh goroutines killUIDInThread tries
// before it gives up on finding one that is not on the main thread.
const killUIDThreadAttempts = 8

// errKillUIDMainThread reports that the kill goroutine was placed on the main
// thread, which the Go runtime never terminates and which is the thread group's
// leader, whose credentials every signal to the process is checked against. The
// goroutine changed nothing before reporting it.
var errKillUIDMainThread = errors.New("the kill goroutine ran on the main thread")

// readProcSelfStatus is the reader holdsCapabilities hands capabilitiesHeld. A
// var only so a test can replace it.
var readProcSelfStatus = func() ([]byte, error) { return os.ReadFile(procSelfStatus) }

// holdsCapabilities reports whether this process has any effective capability,
// read from /proc/self/status, refusing when it cannot tell (#1169).
func holdsCapabilities() bool { return capabilitiesHeld(readProcSelfStatus) }

// holdsThreadCapabilities reports whether the calling thread has any effective
// capability, read from /proc/thread-self/status and refusing when it cannot tell.
func holdsThreadCapabilities() bool {
	return capabilitiesHeld(func() ([]byte, error) { return os.ReadFile(procThreadStatus) })
}

// dumpable returns the process's PR_GET_DUMPABLE value, or false when prctl fails.
func dumpable() (value uintptr, ok bool) {
	got, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prctlGetDumpable, 0, 0)
	return got, errno == 0
}

// setDumpable sets the process's PR_SET_DUMPABLE value to value.
func setDumpable(value uintptr) {
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prctlSetDumpable, value, 0)
}

// killUIDInThread kills every process of uid from a thread of this process
// that has become uid, so no helper process exists for a leftover to hijack
// (#1223). Only the kernel decides what is reached: kill(-1, SIGKILL) from a
// thread whose real, effective and saved uid are all uid signals each process
// of that uid and no other, skipping the caller's own process.
//
// A new goroutine locks itself to its OS thread, switches that thread alone
// with raw setresgid and setresuid (never syscall.Setresuid, which changes
// every thread), and calls kill(-1). It never unlocks, so Go terminates the
// thread when the goroutine returns and the de-privileged thread is never
// reused. The thread clears the process-wide dumpable bit itself, before it
// switches, rather than relying on the uid change to do it (that depends on
// fs.suid_dumpable), so a leftover cannot ptrace the thread; the bit is put
// back only once the thread is gone from /proc, and never if it does not go.
// Kills run one at a time (killMu): the bit is shared, so a second kill's
// restore would otherwise re-open the first one's thread to ptrace. The thread
// also drops its supplementary groups. A uid of root is refused before
// anything changes, and a thread that still holds a capability after the switch
// kills nothing (killUIDExit). A failed switch, such as a server that is not
// root, fails closed with an error and signals nothing.
//
// While the thread holds uid, a process of uid, a leftover or one outside this
// pid namespace sharing the uid number, can tgkill that one thread, and SIGKILL
// to any thread ends the process: the window is one kill(-1) call, and the cost
// is a restart by the supervisor (ADR 0033).
func killUIDInThread(ctx context.Context, uid, gid uint32) error {
	if uid == 0 {
		return errors.New("refusing to kill the processes of uid 0")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	killMu.Lock()
	defer killMu.Unlock()
	saved, ok := dumpable()
	var err error
	for range killUIDThreadAttempts {
		var tid int
		tid, err = killOnFreshThread(uid, gid)
		if errors.Is(err, errKillUIDMainThread) {
			continue
		}
		if ok && waitThreadGone(tid) {
			setDumpable(saved)
		}
		return err
	}
	return err
}

// killMu serialises killUIDInThread: the dumpable bit it clears and restores
// belongs to the whole process.
var killMu sync.Mutex

// threadGoneTimeout bounds how long killUIDInThread waits for the kill thread to
// leave /proc/self/task.
const threadGoneTimeout = 2 * time.Second

// waitThreadGone polls until thread tid of this process is gone, and reports
// whether it went within threadGoneTimeout.
func waitThreadGone(tid int) bool {
	path := "/proc/self/task/" + strconv.Itoa(tid)
	deadline := time.Now().Add(threadGoneTimeout)
	for {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

// killOnFreshThread runs killOnLockedThread on a new goroutine and waits for
// it, so the locked thread ends with the goroutine. It returns the thread's id
// along with the result.
func killOnFreshThread(uid, gid uint32) (int, error) {
	type outcome struct {
		tid int
		err error
	}
	result := make(chan outcome, 1)
	go func() {
		tid, err := killOnLockedThread(uid, gid)
		result <- outcome{tid, err}
	}()
	got := <-result
	return got.tid, got.err
}

// killOnLockedThread locks the calling goroutine to its thread for good,
// becomes uid and gid on that thread alone, and runs the kill. It is only
// called from killOnFreshThread's goroutine, which must return afterwards. It
// returns the thread's id.
func killOnLockedThread(uid, gid uint32) (int, error) {
	runtime.LockOSThread()
	tid := syscall.Gettid()
	if tid == syscall.Getpid() {
		return tid, errKillUIDMainThread
	}
	return tid, switchAndKill(uid, gid)
}

// switchAndKill clears the dumpable bit, drops the supplementary groups,
// becomes uid and gid on the calling, locked thread, and runs the kill.
func switchAndKill(uid, gid uint32) error {
	setDumpable(0)
	if _, _, errno := syscall.RawSyscall(syscall.SYS_SETGROUPS, 0, 0, 0); errno != 0 {
		return fmt.Errorf("setgroups: %w", errno)
	}
	if _, _, errno := syscall.RawSyscall(syscall.SYS_SETRESGID, uintptr(gid), uintptr(gid), uintptr(gid)); errno != 0 {
		return fmt.Errorf("setresgid %d: %w", gid, errno)
	}
	if _, _, errno := syscall.RawSyscall(syscall.SYS_SETRESUID, uintptr(uid), uintptr(uid), uintptr(uid)); errno != 0 {
		return fmt.Errorf("setresuid %d: %w", uid, errno)
	}
	if got, _, _ := syscall.RawSyscall(syscall.SYS_GETEUID, 0, 0, 0); uint32(got) != uid {
		return fmt.Errorf("the kill thread has euid %d after switching to %d", got, uid)
	}
	switch killUIDExit(int(uid), holdsThreadCapabilities(), syscall.Kill) {
	case 0:
		return nil
	case exitKillUIDRefused:
		return errors.New("the kill thread still holds a capability, so kill(-1) was refused")
	default:
		return errors.New("kill(-1, SIGKILL) failed")
	}
}
