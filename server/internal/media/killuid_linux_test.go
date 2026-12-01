//go:build linux

// Tests that releasing a range lease kills everything the run left under its
// uid (#1112). The descendant sweep (sweep_linux_test.go) kills one generation
// of setsid'd orphans per pass and stops at maxSweepPasses, so a chain deeper
// than that outlives the run. On linux the process-wide childUIDs pool runs
// killUIDLeftovers before a leased uid goes back: while the sweep is on, it
// execs this binary (/proc/self/exe) in its kill-helper mode under that uid,
// through childCmd and runChild, and the helper's kill(-1, SIGKILL) reaches
// every process of the uid in one call, whatever the depth; the helper run's
// own sweep then reaps what the kill re-parented here.
//
// Package media, not media_test: childUIDs, the sweep state, childCmd and
// runChild are unexported. TestMain (media_test.go) answers the helper's
// sentinel, which is what makes /proc/self/exe a kill helper inside a test.
//
// Scenarios 2 and 3 are root only, since only root starts a child under
// another uid; CI's test job runs as an unprivileged user, so they run on a
// root linux host or container. Neither is parallel: scenario 2 turns the
// sweep on, whose isolation argument is sweep_linux_test.go's header, and both
// lease from the process-wide childUIDs, which uidleasecallers_test.go swaps
// in its own non-parallel tests. Their fakes are staged before the sweep is
// on, so fakeexec's own children are gone by then.
//
// Scenarios:
//  1. the process-wide pool carries the hook on linux — checks:
//     childUIDs.beforeRelease is non-nil. Runs unprivileged too, so CI notices
//     a pool built without it even where scenario 2 skips
//  2. a setsid'd chain deeper than maxSweepPasses leaves nothing under the uid
//     once its lease is released (the issue's done-when) — sweep on, a lease
//     of {61000, 61000, 2} from childUIDs, a /bin/sh leader run through
//     childCmd and runChild under the leased uid that starts a chain of
//     killChainDepth processes, each starting the next with setsid and then
//     sleeping, and exits once the deepest one has written a ready file.
//     checks: runChild's return (nil, so the chain was complete), that live
//     processes of the uid remain after runChild returned (the sweep alone
//     cannot reach a chain this deep, so the scenario is not passing on the
//     sweep), and, after release, that no process of the uid, live or zombie,
//     is left within grandchildDeadline; the sweep's log goes into the
//     failure message
//  3. with the sweep off, release runs no helper — sweep off, a lease of
//     {61010, 61010, 2} from childUIDs, a leader that starts one setsid'd
//     sleeper and exits once it has left the session. checks: that the
//     sleeper is still alive killGateWindow after release returned. The
//     sleeper is killed and reaped at cleanup
//
// Out of scope:
//   - The helper as root, or a failing kill: killuid_test.go's killUIDExit
//     table. A helper whose exec fails only logs at WARN; scenario 2's
//     failure message carries the log.
//   - The helper's 5 s timeout: a kill(-1) returns at once, and holding the
//     helper up would need a seam the spec does not have.
//   - A concurrent sibling run under another uid of the range surviving the
//     kill: kill(-1) as a non-root uid reaches only that uid's processes,
//     which is the kernel's rule, not this package's.
package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
)

// killChainDepth is how many setsid'd processes scenario 2's chain holds: half
// as many again as maxSweepPasses, so the sweep alone leaves a third of them.
const killChainDepth = 150

// killGateWindow is how long scenario 3 watches its sleeper after release.
// release runs any helper synchronously, so a kill would already have landed
// by the time it returns; the window is margin for its exit to show in /proc.
const killGateWindow = 300 * time.Millisecond

// uidProcess is one process /proc lists under a given uid.
type uidProcess struct {
	// pid is the process id.
	pid int
	// state is the State line's one-letter code, "Z" for a zombie.
	state string
}

// processesOfUID lists every process whose real, effective, saved or
// filesystem uid is uid, from /proc/<pid>/status. A process that exits while
// it is read is skipped.
func processesOfUID(t *testing.T, uid uint32) []uidProcess {
	t.Helper()

	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatalf("listing /proc: %v", err)
	}
	want := strconv.FormatUint(uint64(uid), 10)
	var found []uidProcess
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "status"))
		if err != nil {
			continue
		}
		var state string
		owned := false
		for line := range strings.Lines(string(raw)) {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			switch fields[0] {
			case "State:":
				state = fields[1]
			case "Uid:":
				for _, f := range fields[1:] {
					if f == want {
						owned = true
					}
				}
			}
		}
		if owned {
			found = append(found, uidProcess{pid: pid, state: state})
		}
	}
	return found
}

// liveOnly returns the processes of procs that are not zombies.
func liveOnly(procs []uidProcess) []uidProcess {
	var live []uidProcess
	for _, p := range procs {
		if p.state != "Z" {
			live = append(live, p)
		}
	}
	return live
}

// killLeftoversAtCleanup kills and, where they are this process's children,
// reaps every process of uid still there when t ends, so a failing scenario
// leaves no sleepers behind for the next one. Inside a container this test
// binary is pid 1, which every orphan is re-parented to.
func killLeftoversAtCleanup(t *testing.T, uid uint32) {
	t.Helper()

	t.Cleanup(func() {
		for _, p := range processesOfUID(t, uid) {
			_ = syscall.Kill(p.pid, syscall.SIGKILL)
			var status syscall.WaitStatus
			_, _ = syscall.Wait4(p.pid, &status, 0, nil)
		}
	})
}

// requireRootOnLinuxForKillUID skips t unless this process is root: only root
// starts a child under another uid.
func requireRootOnLinuxForKillUID(t *testing.T) {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("skipping: only root can start a child under another uid, and the kill helper runs " +
			"under the leased one")
	}
}

// killFakeDir returns a fresh directory a child under any uid can enter and
// write to, as scenario 6 of uidleasecallers_test.go stages its fake.
func killFakeDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.Chmod(filepath.Dir(dir), 0o755); err != nil {
		t.Fatalf("chmod 0755 on %s: %v", filepath.Dir(dir), err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("chmod 0777 on %s: %v", dir, err)
	}
	return dir
}

// lookPathOrSkip returns name's absolute path, or skips t: the fakes run with
// an empty environment, so every tool is named by absolute path.
func lookPathOrSkip(t *testing.T, name string) string {
	t.Helper()

	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("skipping: no %s to build the fake with (%v)", name, err)
	}
	return path
}

// TestChildUIDsCarriesTheKillHook covers scenario 1 in the file header.
func TestChildUIDsCarriesTheKillHook(t *testing.T) {
	// Attributes checked: childUIDs.beforeRelease.
	if childUIDs.beforeRelease == nil {
		t.Fatal("childUIDs.beforeRelease = nil, want killUIDLeftovers: without it a released uid " +
			"goes back with whatever its run left running under it (#1112)")
	}
}

// TestReleaseKillsAChainDeeperThanTheSweep covers scenario 2 in the file
// header.
func TestReleaseKillsAChainDeeperThanTheSweep(t *testing.T) {
	// Attributes checked: runChild's return, the live processes of the uid
	// after runChild, and every process of the uid after release.
	requireRootOnLinuxForKillUID(t)
	setsid := lookPathOrSkip(t, "setsid")
	sleep := lookPathOrSkip(t, "sleep")
	runAs := &Identity{UID: 61000, GID: 61000, UIDCount: 2}

	dir := killFakeDir(t)
	chain := filepath.Join(dir, "chain")
	leader := filepath.Join(dir, "leader")
	ready := filepath.Join(dir, "ready")
	// Each level starts the next in a session of its own, then execs sleep,
	// so it stays the next level's parent and the chain is one generation per
	// level. No apostrophe in any path: t.TempDir and LookPath put none there.
	fakeexec.WriteScript(t, chain, []byte("#!/bin/sh\n"+
		"n=$1\n"+
		"if [ \"$n\" -gt 0 ]; then\n"+
		"\t'"+setsid+"' '"+chain+"' $((n - 1)) </dev/null >/dev/null 2>&1 &\n"+
		"else\n"+
		"\t: > '"+ready+"'\n"+
		"fi\n"+
		"exec '"+sleep+"' 300\n"))
	fakeexec.WriteScript(t, leader, []byte("#!/bin/sh\n"+
		"'"+setsid+"' '"+chain+"' "+strconv.Itoa(killChainDepth-1)+" </dev/null >/dev/null 2>&1 &\n"+
		"i=0\n"+
		"while [ ! -e '"+ready+"' ]; do\n"+
		"\ti=$((i + 1))\n"+
		"\t[ \"$i\" -gt 600 ] && exit 1\n"+
		"\t'"+sleep+"' 0.05\n"+
		"done\n"+
		"exit 0\n"))
	killLeftoversAtCleanup(t, runAs.UID)

	logger, logged := warningRecorder()
	if !enableDescendantSweep(logger) {
		t.Fatalf("enableDescendantSweep() = false, want true; log: %s", logged())
	}
	t.Cleanup(func() { disableDescendantSweep(t) })

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	leased, release, err := childUIDs.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("childUIDs.lease(%+v) = %v, want a uid of the range", *runAs, err)
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()

	if err := runChild(ctx, childCmd(ctx, leader, nil, leased), logger); err != nil {
		t.Fatalf("runChild(leader) = %v, want nil: the leader exits 0 once the deepest of the %d "+
			"processes has written its ready file, and 1 if it never does; log: %s", err, killChainDepth, logged())
	}
	if live := liveOnly(processesOfUID(t, leased.UID)); len(live) == 0 {
		t.Fatalf("no live process of uid %d after the leader's run, want the part of the %d-deep "+
			"chain the sweep's %d passes cannot reach: without it this scenario proves nothing about "+
			"the helper; log: %s", leased.UID, killChainDepth, maxSweepPasses, logged())
	}

	release()
	released = true

	deadline := time.Now().Add(grandchildDeadline)
	for {
		left := processesOfUID(t, leased.UID)
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d processes of uid %d (%d live) still there %v after its lease was released, "+
				"want none: the release must kill(-1) under the uid and the helper's sweep reap what it "+
				"re-parented (#1112); first few: %v; log: %s", len(left), leased.UID, len(liveOnly(left)),
				grandchildDeadline, left[:min(len(left), 5)], logged())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestReleaseRunsNoHelperWhileTheSweepIsOff covers scenario 3 in the file
// header.
func TestReleaseRunsNoHelperWhileTheSweepIsOff(t *testing.T) {
	// Attributes checked: the sleeper's presence among the live processes of
	// the uid, killGateWindow after release.
	requireRootOnLinuxForKillUID(t)
	setsid := lookPathOrSkip(t, "setsid")
	sleep := lookPathOrSkip(t, "sleep")
	runAs := &Identity{UID: 61010, GID: 61010, UIDCount: 2}

	sweep.mu.Lock()
	on := sweep.on
	sweep.mu.Unlock()
	if on {
		t.Fatal("the descendant sweep is on before this scenario, want it off: a test that turned it " +
			"on did not turn it off again")
	}

	dir := killFakeDir(t)
	sleeper := filepath.Join(dir, "sleeper")
	leader := filepath.Join(dir, "leader")
	ready := filepath.Join(dir, "ready")
	// The sleeper writes ready only once setsid has run, so the leader's
	// group kill cannot reach it.
	fakeexec.WriteScript(t, sleeper, []byte("#!/bin/sh\n"+
		": > '"+ready+"'\n"+
		"exec '"+sleep+"' 300\n"))
	fakeexec.WriteScript(t, leader, []byte("#!/bin/sh\n"+
		"'"+setsid+"' '"+sleeper+"' </dev/null >/dev/null 2>&1 &\n"+
		"i=0\n"+
		"while [ ! -e '"+ready+"' ]; do\n"+
		"\ti=$((i + 1))\n"+
		"\t[ \"$i\" -gt 600 ] && exit 1\n"+
		"\t'"+sleep+"' 0.05\n"+
		"done\n"+
		"exit 0\n"))
	killLeftoversAtCleanup(t, runAs.UID)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	leased, release, err := childUIDs.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("childUIDs.lease(%+v) = %v, want a uid of the range", *runAs, err)
	}
	if err := runChild(ctx, childCmd(ctx, leader, nil, leased), discardLogger()); err != nil {
		release()
		t.Fatalf("runChild(leader) = %v, want nil: the leader exits 0 once its sleeper has left the "+
			"session, and 1 if it never does", err)
	}
	if live := liveOnly(processesOfUID(t, leased.UID)); len(live) != 1 {
		release()
		t.Fatalf("live processes of uid %d after the leader's run = %v, want exactly the sleeper",
			leased.UID, live)
	}

	release()

	time.Sleep(killGateWindow)
	if live := liveOnly(processesOfUID(t, leased.UID)); len(live) != 1 {
		t.Errorf("live processes of uid %d %v after release = %v, want the sleeper still running: "+
			"with the descendant sweep off nothing would reap what a helper's kill re-parents here, "+
			"so the release must run no helper", leased.UID, killGateWindow, live)
	}
}
