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
// #1223 makes that kill atomic: a same-uid leftover could seize the helper
// process, and one that keeps forking and exiting slips past the /proc scan
// that checks the helper's word. So runKillHelper instead runs
// killUIDInThread, which drops one locked OS thread of this process alone to
// the uid with raw setresgid and setresuid, calls kill(-1, SIGKILL) there
// through killUIDExit's guard, lets that thread die, and restores the dumpable
// bit the uid change cleared; runKillHelper then runs sweepDescendants to reap
// what the kill re-parented here. No helper process is left for a leftover to
// kill or ptrace.
//
// Package media, not media_test: childUIDs, the sweep state, childCmd,
// runChild and killUIDInThread are unexported. TestMain (media_test.go)
// answers the helper's sentinel, which is what makes /proc/self/exe a kill
// helper inside a test.
//
// Scenarios 2, 3 and 5, and scenario 6's rows marked root only, are root only,
// since only root starts a child under another uid; CI's test job runs as an
// unprivileged user, so they run on a root linux host or container. None is
// parallel: scenarios 2 and 5 turn the sweep on, whose isolation argument is
// sweep_linux_test.go's header, scenarios 2 and 3 lease from the process-wide
// childUIDs, which uidleasecallers_test.go swaps in its own non-parallel
// tests, and scenario 6 changes a thread's credentials and reads every
// thread's. Their fakes are staged before the sweep is on, so fakeexec's own
// children are gone by then.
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
//  4. holdsCapabilities reads /proc/self/status through readProcSelfStatus
//     (#1169) — checks: the verdict for this process (false unprivileged) and for a replaced reader returning a zero and a non-zero CapEff
//  5. a leftover that loops kill -9 -1 under its uid no longer defeats the
//     release (#1223; root only; before #1223 it killed every helper and got
//     the uid quarantined, #1168) — a pool of its own with killUIDLeftovers as
//     its hook, both uids of {61020, 61020, 2} leased, a killer under the
//     first, orphaned to init by a setsid'd launcher before the sweep is
//     turned on so that no sweep can reach it (a runChild leader's own sweep
//     would kill it as an orphan first), which, once armed and firing, loops
//     kill -9 -1 under its uid. Skipped where this process is the killer's
//     parent, as pid 1 of a container without --init is. checks: that the released uid is not in the pool's
//     quarantine, that no live process of the uid is left (the killer itself
//     was killed), and that a lease with the other uid held returns the
//     released UID within a short deadline. Not run here off linux or off
//     root; it compiles for every linux target
//  6. killUIDInThread kills exactly the uid's processes from a thread of this
//     process, and leaves this process as it found it (#1223) — a table, every
//     row with a sleeper canary under this process's own uid and, as root, a
//     setsid'd sleeper bystander under 61051. Rows: a leftover under 61050
//     that forks its next generation and exits, over and over, so its pid
//     never stays put (root only); 61050 with nothing left under it, kill's
//     ESRCH (root only); uid 0 (any user: the uid 0 refusal must come before
//     any setresuid); 61050 from an unprivileged caller, whose setresgid fails
//     (non-root only). checks: the returned error (nil, or non-nil for uid 0
//     and the unprivileged caller), that no live process of the uid is left
//     after a nil return and, since one /proc scan can miss every generation
//     of the hopper, that its ready file, which each generation rewrites, is
//     not written again within killGateWindow of being removed after the
//     kill, that the canary and the bystander are still live
//     (the kill reached only uid X, and nothing at all when refused), that
//     PR_GET_DUMPABLE reads the same before and after, and that within
//     grandchildDeadline every thread in /proc/self/task shows the Uid and Gid
//     lines this process had before (the thread that changed uid died rather
//     than going back to the runtime's pool). That the call returns at all
//     shows the caller survived its own kill(-1)
//
// Out of scope:
//   - The helper as root, or a failing kill: killuid_test.go's killUIDExit
//     table. A helper whose exec fails is logged at WARN and reported
//     as failed to the pool (uidlease_test.go's scenarios 13 to 17 cover what
//     the pool does with that); scenarios 2 and 5's failure messages carry the
//     log.
//   - The helper's 5 s timeout: a kill(-1) returns at once, and holding the
//     helper up would need a seam the spec does not have.
//   - A leftover that tgkills the locked thread while it holds the uid: the
//     window is one kill(-1) syscall, and the plan accepts the server restart
//     it would cost (ADR 0033); no unit test can aim a signal into it.
//   - killUIDInThread's kill(-1) failing for a reason other than ESRCH: only a
//     kernel fault produces one; killUIDExit's table maps it.
//   - A concurrent sibling run under another uid of the range surviving the
//     kill: kill(-1) as a non-root uid reaches only that uid's processes,
//     which is the kernel's rule, not this package's.
package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// TestHoldsCapabilitiesReadsProcSelfStatus covers scenario 4 in the file
// header. Not parallel: it swaps the package-level reader.
func TestHoldsCapabilitiesReadsProcSelfStatus(t *testing.T) {
	// Attributes checked: the verdict through the real seam and through a
	// replaced one.
	if _, err := os.Stat(procSelfStatus); err != nil {
		t.Skipf("skipping: no %s (%v)", procSelfStatus, err)
	}
	if os.Geteuid() != 0 && holdsCapabilities() {
		t.Error("holdsCapabilities() = true for an unprivileged test binary, want false: " +
			"its /proc/self/status shows a CapEff of zero")
	}

	orig := readProcSelfStatus
	t.Cleanup(func() { readProcSelfStatus = orig })
	readProcSelfStatus = func() ([]byte, error) { return []byte("CapEff:\t0000000000000000\n"), nil }
	if holdsCapabilities() {
		t.Error("holdsCapabilities() = true with a CapEff of zero from the reader, want false")
	}
	readProcSelfStatus = func() ([]byte, error) { return []byte("CapEff:\t0000000000000001\n"), nil }
	if !holdsCapabilities() {
		t.Error("holdsCapabilities() = false with a non-zero CapEff from the reader, want true")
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

// TestReleaseKillsALeftoverThatKillsEveryProcessOfItsUID covers scenario 5 in
// the file header.
func TestReleaseKillsALeftoverThatKillsEveryProcessOfItsUID(t *testing.T) {
	// Attributes checked: the uid's absence from the pool's quarantine after
	// release, the live processes of the uid after release, and the UID of the
	// next lease with the other uid held.
	requireRootOnLinuxForKillUID(t)
	sleep := lookPathOrSkip(t, "sleep")
	runAs := &Identity{UID: 61020, GID: 61020, UIDCount: 2}

	dir := killFakeDir(t)
	killer := filepath.Join(dir, "killer")
	launcher := filepath.Join(dir, "launcher")
	ready := filepath.Join(dir, "ready")
	armed := filepath.Join(dir, "armed")
	firing := filepath.Join(dir, "firing")
	// The killer waits for the armed file, writes the firing file, then
	// signals every process of its uid in a loop: whatever starts under the uid
	// afterwards dies at once, as a kill helper process did before #1223.
	// kill(-1) never signals its caller's thread group, and the server's leader
	// thread stays root, so the thread kill is out of its reach.
	fakeexec.WriteScript(t, killer, []byte("#!/bin/sh\n"+
		"echo $$ > '"+ready+".tmp'\n"+
		"mv '"+ready+".tmp' '"+ready+"'\n"+
		"while [ ! -e '"+armed+"' ]; do\n"+
		"\t'"+sleep+"' 0.05\n"+
		"done\n"+
		": > '"+firing+"'\n"+
		"while :; do\n"+
		"\tkill -9 -1\n"+
		"done\n"))
	killLeftoversAtCleanup(t, runAs.UID)
	killLeftoversAtCleanup(t, runAs.UID+1)

	// A pool of its own, so a quarantine a regression would provoke never
	// reaches the process-wide childUIDs.
	p := newUIDPool()
	p.beforeRelease = killUIDLeftovers
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	leased, release, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("lease(%+v) = %v, want a uid of the range", *runAs, err)
	}
	other, releaseOther, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("second lease(%+v) = %v, want the other uid of the range", *runAs, err)
	}
	defer releaseOther()

	// The killer must be out of the descendant sweep's reach, or the sweep
	// that follows any kill would take it and the scenario would prove nothing
	// about the kill: a launcher started directly, before the sweep is on,
	// backgrounds it and exits, so it is orphaned while this process is not yet
	// a subreaper and goes to init. A runChild leader would not do: with the
	// sweep on, its run's own sweep kills the orphaned killer at once. It
	// stands for a leftover of the leased uid's last run all the same.
	fakeexec.WriteScript(t, launcher, []byte("#!/bin/sh\n"+
		"'"+killer+"' </dev/null >/dev/null 2>&1 &\n"+
		"exit 0\n"))
	launch := exec.Command(launcher)
	launch.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Credential: &syscall.Credential{Uid: leased.UID, Gid: leased.GID},
	}
	if err := launch.Run(); err != nil {
		t.Fatalf("running the killer's launcher under uid %d: %v", leased.UID, err)
	}
	if !waitUntil(func() bool { _, err := os.Stat(ready); return err == nil }) {
		t.Fatalf("the killer under uid %d wrote no ready file within %v", leased.UID, grandchildDeadline)
	}
	// The killer writes its own pid, through a rename, so the file is whole.
	raw, err := os.ReadFile(ready)
	if err != nil {
		t.Fatalf("reading the killer's ready file: %v", err)
	}
	killerPID, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("the killer's ready file %q holds no pid: %v", raw, err)
	}
	if !isLiveUnder(t, leased.UID, killerPID) {
		t.Fatalf("the killer %d is not live under uid %d once ready, want it running", killerPID, leased.UID)
	}
	if ppid := parentOf(t, killerPID); ppid == os.Getpid() {
		t.Skipf("skipping: this process (pid %d) is the orphaned killer's parent, as pid 1 of a container "+
			"is, so the descendant sweep would kill the killer and the scenario would prove nothing; run "+
			"under an init, such as docker run --init", os.Getpid())
	}

	logger, logged := warningRecorder()
	if !enableDescendantSweep(logger) {
		t.Fatalf("enableDescendantSweep() = false, want true; log: %s", logged())
	}
	t.Cleanup(func() { disableDescendantSweep(t) })
	if err := os.WriteFile(armed, nil, 0o644); err != nil {
		t.Fatalf("arming the killer: %v", err)
	}
	// Released only once the killer is in its loop: released earlier, a kill
	// helper process would get its kill(-1) in first and the scenario would
	// prove nothing about a leftover that defeats one.
	if !waitUntil(func() bool { _, err := os.Stat(firing); return err == nil }) {
		t.Fatalf("the killer under uid %d wrote no firing file within %v of being armed", leased.UID, grandchildDeadline)
	}

	release()

	p.mu.Lock()
	_, quarantined := p.quarantined[leased.UID]
	p.mu.Unlock()
	if quarantined {
		t.Errorf("uid %d is quarantined after a release whose leftover loops kill -9 -1, want it back in "+
			"the pool: the kill runs on a thread of this process, which the leftover cannot kill (#1223); "+
			"log: %s", leased.UID, logged())
	}
	if live := liveOnly(processesOfUID(t, leased.UID)); len(live) != 0 {
		t.Errorf("live processes of uid %d after release = %v, want none: the killer is itself a process of "+
			"the uid, so the release's kill(-1) must take it (#1223); log: %s", leased.UID, live, logged())
	}

	// The other uid is held, so the only uid this lease can take is the one
	// just released; it must not have to wait for it.
	shortCtx, shortCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer shortCancel()
	got, releaseGot, err := p.lease(shortCtx, runAs)
	if err != nil {
		t.Fatalf("lease with uid %d held after the release = %v, want the released uid %d at once; log: %s",
			other.UID, err, leased.UID, logged())
	}
	defer releaseGot()
	if got.UID != leased.UID {
		t.Errorf("lease after the release UID = %d, want %d (the other uid %d is still held)",
			got.UID, leased.UID, other.UID)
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

// prGetDumpable is prctl's PR_GET_DUMPABLE option. The syscall package does
// not export it.
const prGetDumpable = 3

// inThreadUID is the uid scenario 6 kills under.
const inThreadUID uint32 = 61050

// inThreadBystanderUID is the uid of scenario 6's bystander, which no row's
// kill may reach.
const inThreadBystanderUID uint32 = 61051

// readDumpable returns this process's dumpable bit, prctl(PR_GET_DUMPABLE).
// The bit belongs to the mm, so any thread reads the same value.
func readDumpable(t *testing.T) uintptr {
	t.Helper()

	v, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prGetDumpable, 0, 0)
	if errno != 0 {
		t.Fatalf("prctl(PR_GET_DUMPABLE): %v", errno)
	}
	return v
}

// credLines returns the Uid: and Gid: lines of one /proc status body, trimmed
// and joined, so two threads compare equal only if all eight ids do.
func credLines(status []byte) string {
	var uids, gids string
	for line := range strings.Lines(string(status)) {
		switch {
		case strings.HasPrefix(line, "Uid:"):
			uids = strings.TrimSpace(line)
		case strings.HasPrefix(line, "Gid:"):
			gids = strings.TrimSpace(line)
		}
	}
	return uids + " | " + gids
}

// selfCredLines returns credLines of /proc/self/status, the thread group
// leader's credentials.
func selfCredLines(t *testing.T) string {
	t.Helper()

	raw, err := os.ReadFile(procSelfStatus)
	if err != nil {
		t.Fatalf("reading %s: %v", procSelfStatus, err)
	}
	return credLines(raw)
}

// threadsWithOtherCreds returns, for every thread of this process whose
// /proc/self/task/<tid>/status credLines differ from want, its tid mapped to
// those lines. A thread that exits while it is read is skipped.
func threadsWithOtherCreds(t *testing.T, want string) map[string]string {
	t.Helper()

	tasks, err := os.ReadDir(taskDir)
	if err != nil {
		t.Fatalf("listing %s: %v", taskDir, err)
	}
	odd := map[string]string{}
	for _, task := range tasks {
		raw, err := os.ReadFile(filepath.Join(taskDir, task.Name(), "status"))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			t.Fatalf("reading the status of thread %s: %v", task.Name(), err)
		}
		if got := credLines(raw); got != want {
			odd[task.Name()] = got
		}
	}
	return odd
}

// waitUntil calls cond every 20ms until it reports true or grandchildDeadline
// has passed, and returns its last answer.
func waitUntil(cond func() bool) bool {
	deadline := time.Now().Add(grandchildDeadline)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// parentOf returns the PPid of pid from /proc/<pid>/status.
func parentOf(t *testing.T, pid int) int {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		t.Fatalf("reading the status of %d: %v", pid, err)
	}
	for line := range strings.Lines(string(raw)) {
		if value, found := strings.CutPrefix(line, "PPid:"); found {
			ppid, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				t.Fatalf("the PPid line of %d, %q: %v", pid, line, err)
			}
			return ppid
		}
	}
	t.Fatalf("no PPid line in the status of %d", pid)
	return 0
}

// isLiveUnder reports whether pid is a live, non-zombie process of uid.
func isLiveUnder(t *testing.T, uid uint32, pid int) bool {
	t.Helper()

	return slices.ContainsFunc(liveOnly(processesOfUID(t, uid)), func(p uidProcess) bool { return p.pid == pid })
}

// startSleeperAs starts sleep 300 in a session of its own, under cred, or
// under this process's own credentials for a nil cred, kills and reaps it at
// cleanup, and returns its pid.
func startSleeperAs(t *testing.T, sleep string, cred *syscall.Credential) int {
	t.Helper()

	cmd := exec.Command(sleep, "300")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: cred}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting a sleeper under %+v: %v", cred, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

// startForkHopper leaves, under uid, a leftover that starts its next
// generation in the background and exits, over and over, so no pid of it
// lives longer than one fork and an exec: the shape that slips between a
// /proc scan's listing and its reads (#1223). Every generation rewrites the
// ready file, whose path it returns, so a removed ready file that comes back
// proves a generation survived where a single scan could miss it. It returns
// once the ready file exists and a scan has listed a live process of the uid;
// a single scan can miss every generation, so it scans until one does. At
// cleanup a kill(-1) under the uid stops it, whatever the code under test did,
// and every process of the uid is then killed and reaped.
func startForkHopper(t *testing.T, uid uint32) string {
	t.Helper()

	sh := lookPathOrSkip(t, "sh")
	dir := killFakeDir(t)
	hopper := filepath.Join(dir, "hopper")
	ready := filepath.Join(dir, "ready")
	// No apostrophe in any path: t.TempDir puts none there.
	fakeexec.WriteScript(t, hopper, []byte("#!/bin/sh\n"+
		": > '"+ready+"'\n"+
		"'"+hopper+"' </dev/null >/dev/null 2>&1 &\n"+
		"exit 0\n"))
	cred := &syscall.Credential{Uid: uid, Gid: uid}
	// Registered first so it runs last, once the kill below has stopped the
	// hopping and only reaping is left.
	killLeftoversAtCleanup(t, uid)
	t.Cleanup(func() {
		stop := exec.Command(sh, "-c", "kill -9 -1")
		stop.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: cred}
		_ = stop.Run()
	})

	first := exec.Command(hopper)
	first.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: cred}
	if err := first.Start(); err != nil {
		t.Fatalf("starting the hopper under uid %d: %v", uid, err)
	}
	// The first generation exits as soon as it has started the second.
	_ = first.Wait()
	if !waitUntil(func() bool { _, err := os.Stat(ready); return err == nil }) {
		t.Fatalf("the hopper under uid %d wrote no ready file within %v", uid, grandchildDeadline)
	}
	if !waitUntil(func() bool { return len(liveOnly(processesOfUID(t, uid))) > 0 }) {
		t.Fatalf("no scan within %v listed a live process of uid %d after the hopper started, want a "+
			"generation of it: without one this row proves nothing about the kill", grandchildDeadline, uid)
	}
	return ready
}

// TestKillUIDInThread covers scenario 6 in the file header. Not parallel: it
// changes a thread's credentials and reads every thread's.
func TestKillUIDInThread(t *testing.T) {
	if _, err := os.Stat(taskDir); err != nil {
		t.Skipf("skipping: no %s (%v)", taskDir, err)
	}
	root := os.Geteuid() == 0

	tests := []struct {
		// name is the subtest's name.
		name string
		// uid is the uid, and the gid, killUIDInThread is given.
		uid uint32
		// rootOnly skips the row off root: only root starts a leftover under
		// another uid or can change a thread's uid at all.
		rootOnly bool
		// unprivilegedOnly skips the row as root, where the uid change succeeds.
		unprivilegedOnly bool
		// leftover is whether a fork-and-exit hopper runs under uid first.
		leftover bool
		// wantErr is whether killUIDInThread must return an error.
		wantErr bool
	}{
		{
			name:     "a leftover that forks and exits over and over under the uid is killed",
			uid:      inThreadUID,
			rootOnly: true,
			leftover: true,
		},
		{
			name:     "a uid with nothing left under it is success",
			uid:      inThreadUID,
			rootOnly: true,
		},
		{
			name:    "uid 0 is refused and kills nothing",
			uid:     0,
			wantErr: true,
		},
		{
			name:             "a caller that cannot change its uid fails closed",
			uid:              inThreadUID,
			unprivilegedOnly: true,
			wantErr:          true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the returned error, the live processes of the
			// uid, the canary's and the bystander's liveness, PR_GET_DUMPABLE
			// before and after, and every thread's Uid and Gid lines.
			if tt.rootOnly {
				requireRootOnLinuxForKillUID(t)
			}
			if tt.unprivilegedOnly && root {
				t.Skip("skipping: as root the uid change succeeds, so there is no failure to fail closed on")
			}
			sleep := lookPathOrSkip(t, "sleep")

			// The canary shares this process's uid: a kill(-1) that ran as that
			// uid, or as root, would take it. The bystander is a second leased
			// uid's process, which only a kill beyond uid X reaches.
			canary := startSleeperAs(t, sleep, nil)
			var bystander int
			if root {
				killLeftoversAtCleanup(t, inThreadBystanderUID)
				bystander = startSleeperAs(t, sleep, &syscall.Credential{Uid: inThreadBystanderUID, Gid: inThreadBystanderUID})
			}
			var ready string
			if tt.leftover {
				ready = startForkHopper(t, tt.uid)
			}
			wantCreds := selfCredLines(t)
			dumpableBefore := readDumpable(t)

			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			err := killUIDInThread(ctx, tt.uid, tt.uid)

			if (err != nil) != tt.wantErr {
				t.Errorf("killUIDInThread(%d, %d) = %v, want an error: %v", tt.uid, tt.uid, err, tt.wantErr)
			}
			if err == nil && tt.uid != 0 {
				if !waitUntil(func() bool { return len(liveOnly(processesOfUID(t, tt.uid))) == 0 }) {
					t.Errorf("live processes of uid %d %v after killUIDInThread returned nil = %v, want none: "+
						"kill(-1) as the uid reaches every one of them in one call, however fast they fork",
						tt.uid, grandchildDeadline, liveOnly(processesOfUID(t, tt.uid)))
				}
			}
			// A scan can miss a hopper that survived, so the hopper's own ready
			// file is the proof: removed after the kill, any generation still
			// running writes it again within milliseconds.
			if tt.leftover && err == nil {
				if rmErr := os.Remove(ready); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					t.Fatalf("removing the hopper's ready file: %v", rmErr)
				}
				time.Sleep(killGateWindow)
				if _, statErr := os.Stat(ready); statErr == nil {
					t.Errorf("the hopper under uid %d wrote its ready file again %v after killUIDInThread returned "+
						"nil, want it gone: a generation survived the kill", tt.uid, killGateWindow)
				}
			}
			if !isLiveUnder(t, uint32(os.Getuid()), canary) {
				t.Errorf("the canary %d under this process's own uid %d is gone after killUIDInThread(%d), want it "+
					"alive: the kill must reach only uid %d, and nothing when it refuses", canary, os.Getuid(), tt.uid, tt.uid)
			}
			if root && !isLiveUnder(t, inThreadBystanderUID, bystander) {
				t.Errorf("the bystander %d under uid %d is gone after killUIDInThread(%d), want it alive: a "+
					"second leased uid's processes are out of the kill's reach", bystander, inThreadBystanderUID, tt.uid)
			}
			if after := readDumpable(t); after != dumpableBefore {
				t.Errorf("PR_GET_DUMPABLE after killUIDInThread(%d) = %d, want %d as before: the uid change "+
					"clears the bit for the whole process, so the caller must restore it", tt.uid, after, dumpableBefore)
			}
			var odd map[string]string
			if !waitUntil(func() bool { odd = threadsWithOtherCreds(t, wantCreds); return len(odd) == 0 }) {
				t.Errorf("threads with credentials other than this process's %q %v after killUIDInThread(%d) = %v, "+
					"want none: the thread that changed uid must die, never go back to the runtime",
					wantCreds, grandchildDeadline, tt.uid, odd)
			}
		})
	}
}
