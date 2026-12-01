package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// prSetChildSubreaper is prctl's PR_SET_CHILD_SUBREAPER option. The syscall
// package does not export it.
const prSetChildSubreaper = 36

// maxSweepPasses bounds sweepDescendants' repeat-until-empty loop. Each pass
// kills the orphans re-parented so far, which re-parents their own children
// for the next pass, so a chain of n generations takes n passes; a descendant
// forking faster than the sweep kills would otherwise hold it for ever.
const maxSweepPasses = 100

// taskDir is where the kernel lists this process's threads, each with a
// children file naming the children that thread is parent of.
const taskDir = "/proc/self/task"

// sweep is the descendant sweep's state (#962). A tracked leader is a live
// child runChild started and finishChild has not yet reaped; every other child
// of this process is, once on is set, an orphan a media child left behind,
// re-parented here because this process is a child subreaper.
var sweep struct {
	// mu guards on and leaders, and is held across a tracked cmd.Start, so a
	// sweep's snapshot either sees a new leader tracked or does not see it at
	// all.
	mu sync.Mutex
	// on is set by enableDescendantSweep once the prctl and the children file
	// both work; while it is false sweepDescendants does nothing.
	on bool
	// leaders maps the pid of each live tracked leader to its command, so
	// untrack forgets a pid only for the command that started it: once
	// cmd.Wait has reaped a leader, its pid can be handed to a new leader
	// before the old run's untrack runs.
	leaders map[int]*exec.Cmd
	// reapMu serialises whole sweeps, so two finishing runs never both Wait
	// the same orphan. Held outside mu: a Wait on an orphan stuck in
	// uninterruptible sleep never holds up a Start, but it does hold up every
	// other sweep, and with it every finishing run's return.
	reapMu sync.Mutex
}

// enableOnce makes EnableDescendantSweep's prctl happen at most once.
var enableOnce sync.Once

// sweepGrace is how long one sweep waits, from its start, for the orphans it
// killed to exit before it leaves the rest to the next sweep (#1113). Long
// enough that an ordinary killed orphan is reaped within its own run, so its
// re-parented children are swept in that run too; short enough that an orphan
// stuck in uninterruptible sleep costs each run at most this much. A var only
// so sweep_linux_test.go can shorten it.
var sweepGrace = 100 * time.Millisecond

// reapPollInterval is how long a sweep sleeps between two rounds of
// reapIfExited while killed orphans are still pending.
const reapPollInterval = 2 * time.Millisecond

// setSubreaper, readChildren, listOrphans, killOrphan and reapIfExited are
// seams: only sweep_linux_test.go replaces them, to reach failures an
// unprivileged test cannot induce (#1114, #1113).

// setSubreaper sets (on = 1) or clears (on = 0) this process's
// PR_SET_CHILD_SUBREAPER attribute, returning prctl's errno (0 on success).
var setSubreaper = func(on uintptr) syscall.Errno {
	_, _, errno := syscall.Syscall(syscall.SYS_PRCTL, prSetChildSubreaper, on, 0)
	return errno
}

// readChildren reads one thread's children file.
var readChildren = os.ReadFile

// listOrphans is the lister sweepDescendants calls on each pass.
var listOrphans = untrackedChildren

// killOrphan sends SIGKILL to the orphan pid. The pid cannot have been
// recycled: the orphan is this process's own unreaped child, and only a sweep,
// serialised by reapMu, reaps it.
var killOrphan = func(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// reapIfExited reaps the orphan pid if it has exited, without waiting
// (wait4 with WNOHANG on that pid alone, never P_ALL), and reports whether it
// is gone. An ECHILD means something else already reaped it, which is gone too.
var reapIfExited = func(pid int) bool {
	var status syscall.WaitStatus
	got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
	return got == pid || errors.Is(err, syscall.ECHILD)
}

// EnableDescendantSweep makes this process a child subreaper and turns the
// descendant sweep on, so a process a media child forked that left the
// child's process group with setsid or setpgid is still killed and reaped
// once the run ends (#962). Only cmd/mediaserver uses it: its main arms it and
// its run calls it, before the first child starts; later calls do nothing.
//
// Once it is on, every child of this process that runChild is not tracking is
// killed after each run: every child must start through runChild. A test
// binary, which starts other children in parallel, must not call it. A
// failure is logged at ERROR and leaves the sweep off; the server keeps
// running with the group kill alone.
func EnableDescendantSweep(logger *slog.Logger) {
	enableOnce.Do(func() { enableDescendantSweep(logger) })
}

// enableDescendantSweep is EnableDescendantSweep without the sync.Once, so a
// test can turn the sweep on (and off again) itself. It reports whether the
// sweep is on.
func enableDescendantSweep(logger *slog.Logger) bool {
	if errno := setSubreaper(1); errno != 0 {
		logger.Error("could not make the server a child subreaper; media child descendants that leave their process group are not swept",
			"error", errno)
		return false
	}
	// One read up front: a kernel without CONFIG_PROC_CHILDREN has no children
	// file, and finding that out on every run would log the same ERROR each
	// time.
	if _, err := readChildren(filepath.Join(taskDir, strconv.Itoa(os.Getpid()), "children")); err != nil {
		// Undone, or escaped descendants would be re-parented here with no
		// sweep to reap them, and pile up as zombies init used to reap.
		_ = setSubreaper(0)
		logger.Error("could not list the server's children; media child descendants that leave their process group are not swept",
			"error", err)
		return false
	}
	sweep.mu.Lock()
	sweep.on = true
	sweep.mu.Unlock()
	return true
}

// startTracked starts cmd and records its pid as a live tracked leader, both
// under sweep.mu, so no concurrent sweep can take the new leader for an orphan.
func startTracked(cmd *exec.Cmd) error {
	sweep.mu.Lock()
	defer sweep.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	if sweep.leaders == nil {
		sweep.leaders = make(map[int]*exec.Cmd)
	}
	sweep.leaders[cmd.Process.Pid] = cmd
	return nil
}

// untrack forgets cmd's leader as a tracked leader. finishChild calls it once
// cmd.Wait has reaped the leader. Only cmd's own entry is removed: by then the
// pid may already belong to a leader another run started, which must stay
// tracked or the next sweep would kill it and steal its Wait. A command never
// tracked is ignored.
func untrack(cmd *exec.Cmd) {
	sweep.mu.Lock()
	if sweep.leaders[cmd.Process.Pid] == cmd {
		delete(sweep.leaders, cmd.Process.Pid)
	}
	sweep.mu.Unlock()
}

// sweepDescendants kills and reaps every child of this process that is not a
// tracked leader, pass after pass until one finds no fresh orphan, at most
// maxSweepPasses, and logs at ERROR when that bound is reached or the children
// cannot be listed. It does nothing while the sweep is off.
//
// It never blocks on an orphan (#1113). Each pass SIGKILLs the orphans it has
// not killed yet, then polls every killed one with reapIfExited until all are
// reaped or sweepGrace, measured from the sweep's start, has passed. Reaping
// re-parents an orphan's own children here, so the next pass finds them. An
// orphan that has not exited by then, one stuck in uninterruptible sleep on a
// wedged mount, is not fresh in a later pass, is logged at WARN once the sweep
// ends, and stays this process's child for the next sweep to try again. So
// reapMu is never held across a blocking wait, and every run returns in
// bounded time.
//
// Each orphan is reaped by its own pid. Never waitid(P_ALL): that would also
// reap the tracked leaders out from under os/exec. An orphan's pid cannot be
// recycled before it is reaped, since this process is its parent and only a
// sweep, serialised by reapMu, reaps it.
//
// An orphan is anyone's: a descendant re-parented here while its own run is
// still going is swept by whichever run finishes next. ffprobe and ffmpeg fork
// nothing, so that is moot for them; a program that works through forked
// helpers must not be run through runChild.
func sweepDescendants(ctx context.Context, logger *slog.Logger) {
	// INVARIANT: lock order is reapMu then sweep.mu (untrackedChildren takes mu
	// inside it); never sweep while holding mu, and never hold mu across a Wait.
	sweep.reapMu.Lock()
	defer sweep.reapMu.Unlock()
	deadline := time.Now().Add(sweepGrace)
	// killed holds every orphan this sweep has sent SIGKILL to, reaped or not;
	// pending the ones not yet reaped.
	killed := map[int]bool{}
	var pending []int
	defer func() {
		if len(pending) > 0 {
			logger.WarnContext(ctx, "killed media child descendants did not exit within the grace period; left for the next sweep",
				"pids", pending, "grace", sweepGrace)
		}
	}()
	for range maxSweepPasses {
		orphans, err := listOrphans()
		if err != nil {
			logger.ErrorContext(ctx, "could not list the server's children; media child descendants are not swept",
				"error", err)
			return
		}
		fresh := 0
		for _, pid := range orphans {
			if killed[pid] {
				continue
			}
			killed[pid] = true
			killOrphan(pid)
			pending = append(pending, pid)
			fresh++
		}
		if fresh == 0 {
			return
		}
		pending = reapPending(pending, deadline)
	}
	logger.ErrorContext(ctx, "media child descendants were still appearing after the sweep's last pass",
		"passes", maxSweepPasses)
}

// reapPending polls reapIfExited for every pid in pending until each has been
// reaped or deadline has passed, and returns the ones still not reaped. It
// polls at least once, however late it is called.
func reapPending(pending []int, deadline time.Time) []int {
	for {
		pending = slices.DeleteFunc(pending, reapIfExited)
		if len(pending) == 0 || !time.Now().Before(deadline) {
			return pending
		}
		time.Sleep(reapPollInterval)
	}
}

// untrackedChildren returns the children of every thread of this process that
// are not tracked leaders, or nil while the sweep is off. It reads under
// sweep.mu, which a tracked Start also holds.
//
// Every thread, not just one: os/exec forks from whichever thread it runs on,
// and an orphan is re-parented to some thread of the subreaper. The kernel
// documents the children file as possibly missing a child created or exiting
// while it is read; the next pass, or the next run's sweep, picks it up.
func untrackedChildren() ([]int, error) {
	sweep.mu.Lock()
	defer sweep.mu.Unlock()
	if !sweep.on {
		return nil, nil
	}
	tasks, err := os.ReadDir(taskDir)
	if err != nil {
		return nil, err
	}
	var orphans []int
	for _, task := range tasks {
		raw, err := readChildren(filepath.Join(taskDir, task.Name(), "children"))
		if errors.Is(err, os.ErrNotExist) {
			// The thread exited between the listing and the read.
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, field := range strings.Fields(string(raw)) {
			pid, err := strconv.Atoi(field)
			if err != nil {
				return nil, fmt.Errorf("children of task %s: %w", task.Name(), err)
			}
			if _, tracked := sweep.leaders[pid]; !tracked {
				orphans = append(orphans, pid)
			}
		}
	}
	return orphans, nil
}
