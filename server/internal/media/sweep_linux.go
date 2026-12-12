package media

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	// reapMu serialises whole sweeps, so each orphan has one sweep killing and
	// reaping it and no other sweep can reap a pid this one is still about to
	// signal. Held outside mu, so a sweep never holds up a Start; a sweep holds
	// it for at most sweepGrace of waiting, never across a blocking wait (#1113).
	reapMu sync.Mutex
	// logger is the one enableDescendantSweep was given, set with on and
	// guarded by mu; killUIDLeftovers logs through it.
	logger *slog.Logger
}

// killUIDTimeout bounds one kill run, kill and sweep. kill(-1) is a single
// syscall; this is a backstop.
const killUIDTimeout = 5 * time.Second

// childUIDBeforeRelease is childUIDs' beforeRelease on linux (#1112).
var childUIDBeforeRelease = killUIDLeftovers

// childUIDOnQuarantine is childUIDs' onQuarantine on linux (#1168).
var childUIDOnQuarantine = logQuarantinedUID

// logQuarantinedUID logs at ERROR that uid is out of the pool: its kill helper
// failed maxReleaseAttempts times running, so whatever its last run left under
// it may still be alive (#1168). The pool only calls it after a hook that ran,
// which needs the sweep, so sweep.logger is set.
func logQuarantinedUID(uid uint32) {
	sweep.mu.Lock()
	logger := sweep.logger
	sweep.mu.Unlock()
	if logger == nil {
		return
	}
	logger.Error("quarantined a child uid: its kill helper keeps failing, so a leftover process may be alive under it; it is not leased again until a helper run succeeds",
		"uid", uid, "attempts", maxReleaseAttempts)
}

// killUIDLeftovers kills every process still running under uid once the run
// that leased it has finished, before the uid goes back to the pool (#1112).
// A descendant that left its run's process group, at any depth and however
// fast it forks, would otherwise still be there when the next run leases the
// uid, and could ptrace or signal that run's child.
//
// It kills from a thread of this process that has become uid and gid
// (killUIDInThread, #1223): kill(-1, SIGKILL) as that uid reaches exactly its
// processes, with no helper process for a leftover to ptrace, seize or kill, and
// a sweep then reaps what the kill re-parented here. It does nothing, and
// reports success, while the descendant sweep is off, since without the
// subreaper nothing would reap them.
//
// It reports whether the uid is clean. A kill that could not be made, such as
// a server that is not root, is logged at WARN and reported as failed (#1168),
// so the pool retries and then quarantines the uid rather than handing it to
// the next run with the leftover alive.
//
// A kill that succeeds is still checked (#1205): this process scans /proc
// afterwards and reports the uid clean only if no live process holds it, with
// the same WARN and failed verdict otherwise. The scan lists then reads, so it
// is defence in depth, not the proof: the kill is. A scan that cannot read
// /proc fails closed.
//
// parent bounds the run (#1206): the kill's timeout is derived from it, so a
// lease retrying a quarantined uid under a caller's deadline never outlasts that
// deadline. A parent that ends before the kill succeeds reports the uid not
// clean, without a WARN: the kill did not fail, the caller stopped waiting.
// A release passes context.Background(), since the run it follows may already
// have a done ctx, and a done ctx would stop the kill first.
func killUIDLeftovers(parent context.Context, uid, gid uint32) bool {
	sweep.mu.Lock()
	on, logger := sweep.on, sweep.logger
	sweep.mu.Unlock()
	if !on {
		return true
	}
	if parent.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, killUIDTimeout)
	defer cancel()
	if err := killAndSweepUID(ctx, uid, gid, logger); err != nil {
		if parent.Err() != nil {
			return false
		}
		logger.WarnContext(ctx, "could not kill the processes left under a released child uid; the pool retries it and then quarantines the uid",
			"uid", uid, "error", err)
		return false
	}
	if parent.Err() != nil {
		return false
	}
	// The kill's success is only a claim, see the doc comment (#1205).
	live, err := waitUIDEmpty(uid)
	if err != nil {
		logger.WarnContext(ctx, "could not check that a released child uid is empty; the pool retries it and then quarantines the uid",
			"uid", uid, "error", err)
		return false
	}
	if live {
		logger.WarnContext(ctx, "the kill helper exited 0 but a process still runs under a released child uid; the pool retries it and then quarantines the uid",
			"uid", uid)
		return false
	}
	return true
}

// killAndSweepUID kills every process of uid from a thread of this process that
// has become uid and gid (killUIDInThread, #1223), then sweeps what the kill
// re-parented here. It was runKillHelper while a re-exec'd helper process did
// the kill (#1233). A var only so a test can make the kill falsely succeed
// (#1205).
//
// uid is used as is, never leased again: the finishing run's lease holds it
// until this returns, so no other run is under it when kill(-1) fires.
var killAndSweepUID = func(ctx context.Context, uid, gid uint32, logger *slog.Logger) error {
	if err := killUIDInThread(ctx, uid, gid); err != nil {
		return err
	}
	sweepDescendants(ctx, logger)
	return nil
}

// uidHasLiveProcess reports whether any process that is not a zombie holds uid
// as its real, effective, saved or filesystem uid, read from every
// /proc/<pid>/status. A process that exits while it is read is skipped; any
// other read error, such as a hidepid=1 mount refusing it, fails the scan
// rather than hiding the process. A zombie status only means the thread group
// leader is dead: a leader that exited alone leaves its other threads running,
// so a zombie with more threads than itself counts as live. A var only so a
// test can replace it (#1205).
//
// It refuses to scan at all while /proc hides other uids' processes
// (procHidesOtherUIDs, #1224): such a scan would report every uid clean.
//
// The scan is bounded (#1225): it checks deadline before every entry, not just
// between passes, and returns errUIDScanDeadline once it has passed, so a uid
// holding tens of thousands of processes cannot hold a release for a whole pass.
// It reads /proc in batches of procReadBatch entries rather than listing it
// whole, so the listing never sits in memory all at once.
var uidHasLiveProcess = func(uid uint32, deadline time.Time) (bool, error) {
	if hidden, err := procHidesUIDs(); err != nil {
		return false, err
	} else if hidden {
		return false, errProcHidesUIDs
	}
	if !time.Now().Before(deadline) {
		return false, errUIDScanDeadline
	}
	dir, err := os.Open(procRoot)
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	for {
		entries, readErr := dir.ReadDir(procReadBatch)
		for _, e := range entries {
			if !time.Now().Before(deadline) {
				return false, errUIDScanDeadline
			}
			if live, err := procEntryHoldsUID(e.Name(), uid); err != nil || live {
				return live, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return false, nil
		}
		if readErr != nil {
			return false, readErr
		}
	}
}

// procRoot is the directory uidHasLiveProcess scans for pid directories. A var
// only so a test can point it at a fake tree (#1226); the mount check
// (readMountinfo) still reads the real mountinfo.
var procRoot = "/proc"

// procReadBatch is how many /proc entries uidHasLiveProcess reads at a time.
const procReadBatch = 256

// errUIDScanDeadline is what uidHasLiveProcess returns when its deadline passes
// before it has looked at every process: the scan cannot say the uid is clean,
// and a release treats it as a failed run (#1225).
var errUIDScanDeadline = errors.New("the scan of /proc for a released uid ran out of time")

// uidScanTimeout is the total time waitUIDEmpty gives every scan of one release
// together, polls included (#1225). Far above the time a pass takes on a Pi with
// a few hundred processes, well short of what a uid forking toward pid_max would
// otherwise cost. A var only so a test can shorten it.
var uidScanTimeout = time.Second

// procEntryHoldsUID reports whether the /proc entry name, a pid directory or
// not, is a live process holding uid, by the rules uidHasLiveProcess states. An
// entry that is not a pid, or that exits while it is read, holds nothing.
func procEntryHoldsUID(name string, uid uint32) (bool, error) {
	if _, err := strconv.Atoi(name); err != nil {
		return false, nil
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, name, "status")) //nolint:gosec // name parsed as an integer just above, so it holds no separator and cannot leave procRoot
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	matches, zombie := parseUIDStatus(raw, uid)
	if !matches {
		return false, nil
	}
	if !zombie {
		return true, nil
	}
	tasks, err := os.ReadDir(filepath.Join(procRoot, name, "task"))
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ESRCH) {
		return false, err
	}
	return len(tasks) > 1, nil
}

// errProcHidesUIDs is what uidHasLiveProcess returns while /proc is mounted
// hidepid=2 (invisible) or hidepid=4 (ptraceable), which hide the processes of
// other uids from the scan: it could not tell a clean uid from a busy one, so it
// reports neither (#1224).
var errProcHidesUIDs = errors.New("/proc is mounted with hidepid=2 or 4, so a scan cannot see the processes of other uids")

// mountinfoPath is where the kernel lists this process's mounts and their
// superblock options.
const mountinfoPath = "/proc/self/mountinfo"

// readMountinfo reads mountinfoPath. A var only so a test can replace it (#1224).
var readMountinfo = func() ([]byte, error) { return os.ReadFile(mountinfoPath) }

// procHidesUIDs reports whether the /proc mount hides other uids' processes,
// read through readMountinfo. A mountinfo that cannot be read is an error, so
// the scan fails closed rather than assuming /proc is plain.
func procHidesUIDs() (bool, error) {
	raw, err := readMountinfo()
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", mountinfoPath, err)
	}
	return procHidesOtherUIDs(raw), nil
}

// procHidesOtherUIDs reports whether the last proc filesystem mounted at /proc
// in mountinfo carries a hidepid superblock option of 2 or invisible, or 4 or
// ptraceable. hidepid=1 (noaccess) hides nothing from the listing: it refuses
// the status reads, which uidHasLiveProcess already fails closed on. The option
// is a superblock one, so it is read from the fields after the " - " separator
// (fstype, source, super options), never from the per-mount options before it. A
// line that does not parse is skipped, and a later /proc mount over an earlier
// one decides.
func procHidesOtherUIDs(mountinfo []byte) bool {
	hidden := false
	for line := range strings.Lines(string(mountinfo)) {
		before, after, found := strings.Cut(strings.TrimSpace(line), " - ")
		if !found {
			continue
		}
		head := strings.Fields(before)
		tail := strings.Fields(after)
		// head: mount id, parent id, major:minor, root, mount point, options...;
		// tail: fstype, source, super options.
		if len(head) < 5 || head[4] != "/proc" || len(tail) < 3 || tail[0] != "proc" {
			continue
		}
		hidden = false
		for opt := range strings.SplitSeq(tail[2], ",") {
			switch opt {
			case "hidepid=2", "hidepid=invisible", "hidepid=4", "hidepid=ptraceable":
				hidden = true
			}
		}
	}
	return hidden
}

// parseUIDStatus reads one /proc/<pid>/status body and reports whether any of
// its four Uid: fields (real, effective, saved, filesystem) is uid, and whether
// its State: line says zombie. A body with no well-formed Uid: line matches
// nothing.
func parseUIDStatus(status []byte, uid uint32) (matches, zombie bool) {
	want := strconv.FormatUint(uint64(uid), 10)
	for line := range strings.Lines(string(status)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "State:":
			zombie = strings.HasPrefix(fields[1], "Z")
		case "Uid:":
			// Set and never cleared: a body with more than one Uid: line matches
			// when any of them does.
			if slices.Contains(fields[1:], want) {
				matches = true
			}
		}
	}
	return matches, zombie
}

// waitUIDEmpty scans /proc for a live process of uid, and while it finds one
// scans again every reapPollInterval until sweepGrace has passed: a process the
// kill just made can take a moment to leave /proc. It reports whether one
// was still there at the end, or the scan's error.
//
// Two deadlines (#1225): sweepGrace ends the polling, checked between passes,
// and uidScanTimeout, started with the call, is handed to every scan, which
// gives up mid-pass with errUIDScanDeadline once it has passed. So the whole
// wait is bounded however many processes the uid holds, and a scan that ran out
// of time is an error, never a clean verdict.
func waitUIDEmpty(uid uint32) (bool, error) {
	start := time.Now()
	deadline := start.Add(sweepGrace)
	scanDeadline := start.Add(uidScanTimeout)
	for {
		live, err := uidHasLiveProcess(uid, scanDeadline)
		if err != nil || !live || !time.Now().Before(deadline) {
			return live, err
		}
		time.Sleep(reapPollInterval)
	}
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
// is gone. ECHILD, no such child, also counts as gone: nothing else in this
// process reaps an orphan, so it is defensive, but a pid that is not our child
// is one no later poll could ever reap either.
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
	// Said once, at startup (#1224): the sweep still works, but every release
	// check would fail on a /proc that hides other uids, so every child uid ends
	// up quarantined and the range is refused. Better the operator learns why now
	// than from the first scan.
	if hidden, err := procHidesUIDs(); err != nil {
		logger.Error("could not read the server's mounts; a /proc that hides other uids (hidepid=2) would go unnoticed",
			"error", err)
	} else if hidden {
		logger.Error("/proc is mounted with hidepid=2 or 4, so the server cannot see the processes of other uids: no released child uid can be proven empty and every one will be quarantined; mount /proc without hidepid or with hidepid=0 or 1",
			"mountinfo", mountinfoPath)
	}
	sweep.mu.Lock()
	sweep.on = true
	sweep.logger = logger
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
	// inside it); never sweep while holding mu, and never hold mu across a reap.
	sweep.reapMu.Lock()
	defer sweep.reapMu.Unlock()
	// One deadline for the whole sweep, not one per pass: a grace per pass would
	// let stuck orphans cost a finishing run up to maxSweepPasses times sweepGrace.
	deadline := time.Now().Add(sweepGrace)
	// pending holds the orphans this sweep has sent SIGKILL to and not yet
	// reaped. A reaped one is dropped, so its pid, should a new orphan be given
	// it within this sweep, is fresh again.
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
			// A killed orphan still listed is not fresh: else one stuck orphan would
			// keep every pass going to maxSweepPasses and its false ERROR.
			if slices.Contains(pending, pid) {
				continue
			}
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
		for field := range strings.FieldsSeq(string(raw)) {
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
