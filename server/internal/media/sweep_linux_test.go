//go:build linux

// Tests for the descendant sweep (#962): with this process made a child
// subreaper, a descendant of a run that called setsid, and so left both the
// process group a group kill reaches and the session, is re-parented to this
// process when its parent exits, and runChild's finishChild kills and reaps it
// once the leader is waited for. childcmd_internal_test.go's header leaves
// such a descendant out of scope for the group kill; the sweep is what reaches
// it.
//
// Linux only: PR_SET_CHILD_SUBREAPER and /proc/self/task/<tid>/children exist
// only there. Package media, not media_test: enableDescendantSweep and the
// sweep state are unexported. The fakes and helpers are
// childcmd_internal_test.go's and selfcheck_test.go's.
//
// Not parallel, on purpose. The subreaper attribute and sweep.on are
// process-wide, and once the sweep is on finishChild kills every child of the
// test process that is not a live leader runChild is tracking — and parallel
// tests start such children all the time: a plain cmd.Start in the scenarios
// above, fakeexec's warm-up and cp in every staged fake. go test runs every
// sequential top-level test to completion before any paused parallel one
// resumes, and these subtests are sequential too, so while the sweep is on
// nothing else in the binary is starting children. The fakes are staged before
// the sweep is turned on, so fakeexec's own children are gone by then, and
// t.Cleanup turns the sweep and the subreaper attribute off again.
//
// Each descendant is a perl fork (skipped without perlPath) that calls setsid,
// sends all three streams to /dev/null, writes one line into a pipe and closes
// it, and execs a cat blocked reading a release FIFO (releaseFIFO). Its parent
// reads that pipe to EOF and dies unless the line arrived, so the descendant has
// really left the group and the session before the leader records its pid and
// goes on; without the handshake the group kill could reach it while it was
// still in the group, and a case would pass with no sweep at all.
//
// Scenarios:
//  1. the prctl needs no privilege — enableDescendantSweep, called as this
//     unprivileged test process. checks: its return (true)
//  2. a descendant that left the group with setsid is gone once a run that
//     exits normally returns — a leader that exits 0 after the handshake.
//     checks: runChild's return (nil, which also proves the handshake: a
//     grandchild that failed setsid makes the fake exit 1), and that
//     kill(pid, 0) on the recorded grandchild answers ESRCH within
//     grandchildDeadline: killed and reaped, not left a zombie, which
//     processGone would accept
//  3. the same descendant is gone once a cancelled run returns — a leader that
//     execs a five-minute sleep after the handshake, its context cancelled once
//     its pid file holds a line. checks: that runChild returns within the
//     startup deadline plus grandchildDeadline, that the pid file existed by
//     then, runChild's error (an *exec.ExitError for SIGKILL), and ESRCH for the
//     grandchild as in scenario 2
//  4. the sweep spares the leader of another run still in flight — a
//     sleepingLeader run by runChild in its own goroutine, ready before
//     scenario 2's fake runs beside it. checks: ESRCH for scenario 2's
//     grandchild, then that the other leader still runs (kill(pid, 0)
//     succeeds and /proc/<pid>/stat is not Z) and that its runChild has not
//     returned, and, once its context is cancelled, its error (SIGKILL)
//  5. untrack spares a pid reused by another run's leader — sweep.leaders
//     seeded with a sentinel pid mapping to command A, then untrack of a
//     command B carrying the same pid, as when cmd.Wait reaped A's leader and
//     the kernel handed its pid to B's before A's untrack ran. checks: that
//     sweep.leaders[pid] is still A
//  6. untrack forgets its own leader — the same seed, then untrack of A.
//     checks: that sweep.leaders has no entry for the pid
//  7. runChild tracks its leader while it runs and forgets it once it returns
//     — a sleepingLeader run by runChild, cancelled once ready. checks: that
//     sweep.leaders maps the pid the fake recorded to the run's command while
//     it runs, runChild's error (SIGKILL), and that no entry maps to that
//     command once runChild has returned
//  8. enableDescendantSweep's failures (#1114) — setSubreaper refusing, or
//     readChildren failing. checks: its return (false), the ERROR line,
//     sweep.on (false) and the real PR_GET_CHILD_SUBREAPER (0)
//  9. sweepDescendants' failures (#1114) — listOrphans failing, or reporting
//     an orphan every pass. checks: the ERROR line and reapOrphan's call count
//
// Scenarios 8 and 9 swap package variables, so they are not parallel either.
// Scenarios 5 to 7 run in parallel with the rest of the binary; none turns the
// sweep on. Scenarios 5 and 6 seed negative pids, which no real child has, so
// a leader startTracked records beside them never collides with their entries,
// and each removes its own entry in t.Cleanup. Scenario 7 looks entries up by
// command, not only by pid, so a parallel run's leader that later reuses the
// pid cannot make it pass or fail.
//
// Out of scope:
//   - A descendant that only called setpgid: it stays in the session but leaves
//     the group, and is re-parented and swept exactly as a setsid one is; setsid
//     is the stronger departure and the one the group kill misses for sure.
//   - A descendant that forks again faster than the sweep kills, which is what
//     the sweep's repeat-until-none-left loop is for: the timing is not
//     producible on demand.
//   - Which signal the sweep sends: the scenarios observe only that the
//     descendant is gone and reaped.
package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// sessionLeavingProgram is the perl program sweepingBinary's fake runs, with
// the pid file and the release FIFO (releaseFIFO) as its two arguments. It
// forks a grandchild that calls setsid, dying if it fails, sends stdin, stdout
// and stderr to /dev/null, writes "left" into a pipe, closes it and execs a cat
// blocked reading the FIFO. The parent reads the pipe to EOF and dies unless it
// got exactly that line, so the grandchild is out of the group and the session
// before the parent appends its pid to the pid file and exits 0.
//
// No single quote anywhere: the fake hands it to perl inside one.
const sessionLeavingProgram = `use POSIX ();
my ($pids, $release) = @ARGV;
pipe(my $r, my $w) or die "pipe: $!";
my $c = fork();
die "fork: $!" unless defined $c;
if ($c == 0) {
  close $r;
  POSIX::setsid() or die "setsid: $!";
  open(STDIN, "<", "/dev/null"); open(STDOUT, ">", "/dev/null"); open(STDERR, ">", "/dev/null");
  print $w "left\n"; close $w;
  exec "/bin/cat", $release; exit 1;
}
close $w;
my $said = do { local $/; <$r> };
close $r;
die "the grandchild never reported leaving the session" unless defined $said && $said eq "left\n";
open(my $p, ">>", $pids) or die "pid file: $!"; print $p "$c\n"; close $p;
exit 0;
`

// sweepingBinary stages a fake that runs sessionLeavingProgram with pidPath and
// releasePath, exits 1 if perl failed, and then runs tail. It skips the test
// where perlPath does not exist: /bin/sh has no builtin that calls setsid in a
// forked child and reports back.
func sweepingBinary(t *testing.T, pidPath, releasePath, tail string) string {
	t.Helper()

	if _, err := os.Stat(perlPath); err != nil {
		t.Skipf("%s is not available (%v); the fake needs it to call setsid", perlPath, err)
	}
	body := perlPath + " -e '" + sessionLeavingProgram + "' '" + pidPath + "' '" + releasePath + "' || exit 1\n" + tail
	binary, _ := stageSelfCheckBinary(t, "ffmpeg", body)
	return binary
}

// sweepFake is one subtest's staged fakes, written before the sweep is on so
// fakeexec's own children are gone by then.
type sweepFake struct {
	// binary is sweepingBinary's fake.
	binary string
	// pidPath is the file binary appends its grandchild's pid to.
	pidPath string
	// otherLeader is a sleepingLeader fake for scenario 4, or "" for none.
	otherLeader string
	// otherPIDPath is the file otherLeader appends its own pid to.
	otherPIDPath string
	// otherReadyPath is the file otherLeader writes one line to once running.
	otherReadyPath string
}

// requireReaped fails the test unless kill(pid, 0) answers ESRCH within
// grandchildDeadline, polling every 20ms. Stricter than processGone: a zombie
// still answers kill(pid, 0), so a descendant killed but never reaped fails
// here, and the failure names its /proc state.
func requireReaped(t *testing.T, pid int) {
	t.Helper()

	deadline := time.Now().Add(grandchildDeadline)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			state, stateErr := procState(pid)
			if stateErr != nil {
				state = "unreadable: " + stateErr.Error()
			}
			t.Errorf("grandchild %d still exists %v after runChild returned (kill(pid, 0) = %v, "+
				"/proc state %q), want it killed and reaped: it left the group and the session with "+
				"setsid, so only the descendant sweep reaches it (#962)", pid, grandchildDeadline, err, state)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// disableDescendantSweep undoes enableDescendantSweep for the rest of the test
// binary: it clears this process's subreaper attribute and sweep.on, so the
// parallel tests that resume afterwards keep their untracked children.
func disableDescendantSweep(t *testing.T) {
	t.Helper()

	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, prSetChildSubreaper, 0, 0); errno != 0 {
		t.Errorf("clearing PR_SET_CHILD_SUBREAPER: %v", errno)
	}
	sweep.mu.Lock()
	sweep.on = false
	sweep.mu.Unlock()
}

// TestRunChildSweepsDescendantsThatLeftTheGroup covers scenarios 1 to 4 in the
// file header. Not parallel; the header says why.
func TestRunChildSweepsDescendantsThatLeftTheGroup(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// tail is what the fake runs after recording its grandchild.
		tail string
		// cancel cancels the run's context once the pid file holds a line.
		cancel bool
		// otherRun runs a sleepingLeader through runChild beside this run.
		otherRun bool
	}{
		{
			name: "a run that exits normally leaves no setsid descendant behind",
			tail: "exit 0\n",
		},
		{
			// exec, so the process cancellation kills is the fake itself.
			name:   "a cancelled run leaves no setsid descendant behind",
			tail:   "exec /bin/sleep 300\n",
			cancel: true,
		},
		{
			name:     "the sweep spares the leader of another run still in flight",
			tail:     "exit 0\n",
			otherRun: true,
		},
	}

	// Staged before the sweep is on: fakeexec execs a warm-up and cp, and
	// those children must be gone before anything may sweep them.
	fakes := make([]sweepFake, len(tests))
	for i, tc := range tests {
		dir := t.TempDir()
		fakes[i].pidPath = filepath.Join(dir, "grandchild.pid")
		fakes[i].binary = sweepingBinary(t, fakes[i].pidPath, releaseFIFO(t), tc.tail)
		if tc.otherRun {
			fakes[i].otherPIDPath = filepath.Join(dir, "other.pid")
			fakes[i].otherReadyPath = filepath.Join(dir, "other.ready")
			fakes[i].otherLeader = sleepingLeader(t, fakes[i].otherPIDPath, fakes[i].otherReadyPath, "")
		}
	}

	// Scenario 1. Attributes checked: enableDescendantSweep's return.
	if !enableDescendantSweep(discardLogger()) {
		t.Fatal("enableDescendantSweep() = false, want true: PR_SET_CHILD_SUBREAPER needs no " +
			"privilege and /proc/self/task/<tid>/children is readable by its own process")
	}
	t.Cleanup(func() { disableDescendantSweep(t) })

	for i, tc := range tests {
		fake := fakes[i]
		t.Run(tc.name, func(t *testing.T) {
			// No t.Parallel, unlike the package's other subtests: the sweep is on
			// while these run, and the file header's isolation argument needs them
			// sequential.
			//
			// Attributes checked: runChild's return (nil, or SIGKILL within the
			// startup deadline plus grandchildDeadline when cancelled), kill(pid,
			// 0) on the grandchild (ESRCH); for the other run, kill(pid, 0) and
			// the /proc state of its leader, that its runChild had not returned,
			// and its error once cancelled (SIGKILL).

			// otherDone delivers the other run's error; nil when there is none.
			var otherDone chan error
			var otherPID int
			var cancelOther context.CancelFunc
			if tc.otherRun {
				var otherCtx context.Context
				otherCtx, cancelOther = context.WithCancel(t.Context())
				defer cancelOther()
				otherDone = make(chan error, 1)
				otherCmd := childCmd(otherCtx, fake.otherLeader, nil, nil)
				go func() { otherDone <- runChild(otherCtx, otherCmd, discardLogger()) }()
				waitForReady(t, fake.otherReadyPath)
				otherPID = recordedGrandchildPIDs(t, fake.otherPIDPath)[0]
			}

			if tc.cancel {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				startup := testStartupDeadline(t)
				go cancelOncePIDRecorded(ctx, cancel, fake.pidPath, startup)
				// No WaitDelay: only Cancel can end this run before the sleep does.
				cmd := childCmd(ctx, fake.binary, nil, nil)

				done := make(chan error, 1)
				go func() { done <- runChild(ctx, cmd, discardLogger()) }()

				select {
				case err := <-done:
					if _, statErr := os.Stat(fake.pidPath); statErr != nil {
						t.Fatalf("runChild returned %v before the fake recorded its grandchild (%v); "+
							"it never reached the state this case cancels", err, statErr)
					}
					requireKilledBySIGKILL(t, "runChild after cancellation", err)
				case <-time.After(time.Until(startup) + grandchildDeadline):
					t.Fatalf("runChild had not returned %v after the startup deadline, want the "+
						"cancelled leader killed", grandchildDeadline)
				}
			} else {
				cmd := childCmd(t.Context(), fake.binary, nil, nil)
				if err := runChild(t.Context(), cmd, discardLogger()); err != nil {
					t.Fatalf("runChild() = %v, want nil: the fake exits 0 once its grandchild has "+
						"reported leaving the session, and 1 if it never did", err)
				}
			}

			requireReaped(t, recordedGrandchildPIDs(t, fake.pidPath)[0])

			if !tc.otherRun {
				return
			}
			if err := syscall.Kill(otherPID, 0); err != nil {
				t.Errorf("kill(%d, 0) on the other run's leader = %v, want nil: the sweep must "+
					"spare a leader runChild is still tracking", otherPID, err)
			}
			if state, err := procState(otherPID); err == nil && state == "Z" {
				t.Errorf("the other run's leader %d is a zombie, want it running: the sweep "+
					"must spare a leader runChild is still tracking", otherPID)
			}
			select {
			case err := <-otherDone:
				t.Errorf("the other run returned %v before it was cancelled, want it still "+
					"running: the sweep must spare a leader runChild is still tracking", err)
				return
			default:
			}
			cancelOther()
			select {
			case err := <-otherDone:
				requireKilledBySIGKILL(t, "the other run's runChild after cancellation", err)
			case <-time.After(grandchildDeadline):
				t.Errorf("the other run had not returned %v after its cancellation, want its "+
					"leader killed", grandchildDeadline)
			}
		})
	}
}

// commandWithPID returns a command that was never started, carrying pid as its
// Process.Pid, which is all untrack reads of it.
func commandWithPID(pid int) *exec.Cmd {
	return &exec.Cmd{Process: &os.Process{Pid: pid}}
}

// trackedCommand returns the command sweep.leaders maps pid to, or nil, read
// under sweep.mu.
func trackedCommand(pid int) *exec.Cmd {
	sweep.mu.Lock()
	defer sweep.mu.Unlock()
	return sweep.leaders[pid]
}

// TestUntrack covers scenarios 5 and 6 in the file header.
func TestUntrack(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// pid is the sentinel pid seeded into sweep.leaders, negative so no
		// real child shares it, and distinct per case so the parallel cases
		// never touch one another's entry.
		pid int
		// sameCommand untracks the seeded command itself rather than another
		// command carrying the same pid.
		sameCommand bool
	}{
		{
			name: "untrack spares a pid reused by another run's leader",
			pid:  -9621,
		},
		{
			name:        "untrack forgets its own leader",
			pid:         -9622,
			sameCommand: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: sweep.leaders[pid] after untrack (still the
			// seeded command, or absent).
			t.Parallel()

			seeded := commandWithPID(tc.pid)
			sweep.mu.Lock()
			if sweep.leaders == nil {
				sweep.leaders = make(map[int]*exec.Cmd)
			}
			sweep.leaders[tc.pid] = seeded
			sweep.mu.Unlock()
			t.Cleanup(func() {
				sweep.mu.Lock()
				delete(sweep.leaders, tc.pid)
				sweep.mu.Unlock()
			})

			untracked := commandWithPID(tc.pid)
			if tc.sameCommand {
				untracked = seeded
			}
			untrack(untracked)

			got := trackedCommand(tc.pid)
			switch {
			case tc.sameCommand && got != nil:
				t.Errorf("sweep.leaders[%d] = %p after untracking its own command, want no entry: "+
					"a reaped leader left tracked would shield whatever reuses its pid from the sweep",
					tc.pid, got)
			case !tc.sameCommand && got != seeded:
				t.Errorf("sweep.leaders[%d] = %p after untracking another command with the same pid, "+
					"want the seeded command %p still tracked: the pid now belongs to a live leader "+
					"another run started, and the next sweep would kill it and steal its Wait",
					tc.pid, got, seeded)
			}
		})
	}
}

// TestRunChildTracksItsLeader covers scenario 7 in the file header.
func TestRunChildTracksItsLeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
	}{
		{name: "runChild tracks its leader while it runs and forgets it once it returns"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: sweep.leaders[pid] while the run is live (the
			// run's command), runChild's error (SIGKILL), and that no entry maps
			// to the run's command once runChild has returned.
			t.Parallel()

			dir := t.TempDir()
			pidPath := filepath.Join(dir, "pids")
			readyPath := filepath.Join(dir, "ready")
			binary := sleepingLeader(t, pidPath, readyPath, "")

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := childCmd(ctx, binary, nil, nil)
			done := make(chan error, 1)
			go func() { done <- runChild(ctx, cmd, discardLogger()) }()
			waitForReady(t, readyPath)
			pid := recordedGrandchildPIDs(t, pidPath)[0]

			if got := trackedCommand(pid); got != cmd {
				t.Errorf("sweep.leaders[%d] = %p while the run is live, want its command %p: "+
					"an untracked leader is an orphan to the sweep, which would kill it", pid, got, cmd)
			}

			cancel()
			select {
			case err := <-done:
				requireKilledBySIGKILL(t, "runChild after cancellation", err)
			case <-time.After(grandchildDeadline):
				t.Fatalf("runChild had not returned %v after its cancellation, want its leader killed",
					grandchildDeadline)
			}

			sweep.mu.Lock()
			defer sweep.mu.Unlock()
			for leaderPID, leader := range sweep.leaders {
				if leader == cmd {
					t.Errorf("sweep.leaders[%d] still maps to the run's command after runChild returned, "+
						"want it forgotten: a reaped leader left tracked would shield whatever reuses "+
						"its pid from the sweep", leaderPID)
				}
			}
		})
	}
}

// prGetChildSubreaper is prctl's PR_GET_CHILD_SUBREAPER option.
const prGetChildSubreaper = 37

// childSubreaper reads this process's real subreaper attribute.
func childSubreaper(t *testing.T) int32 {
	t.Helper()

	var v int32
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, prGetChildSubreaper, uintptr(unsafe.Pointer(&v)), 0); errno != 0 {
		t.Fatalf("PR_GET_CHILD_SUBREAPER: %v", errno)
	}
	return v
}

// TestEnableDescendantSweepFailures covers scenario 8 in the file header.
func TestEnableDescendantSweepFailures(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// refusePrctl fakes setSubreaper(1) failing; otherwise readChildren fails.
		refusePrctl bool
		// wantLog is the ERROR line's message.
		wantLog string
	}{
		{name: "a refused prctl leaves the sweep off", refusePrctl: true,
			wantLog: "could not make the server a child subreaper"},
		{name: "an unreadable children file leaves the sweep and the subreaper off",
			wantLog: "could not list the server's children"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the return, the ERROR line, sweep.on and
			// PR_GET_CHILD_SUBREAPER.
			realSet, realRead := setSubreaper, readChildren
			t.Cleanup(func() {
				setSubreaper, readChildren = realSet, realRead
				disableDescendantSweep(t)
			})
			if tc.refusePrctl {
				setSubreaper = func(uintptr) syscall.Errno { return syscall.EPERM }
			} else {
				readChildren = func(string) ([]byte, error) { return nil, os.ErrNotExist }
			}
			logger, logged := warningRecorder()

			if enableDescendantSweep(logger) || sweep.on {
				t.Errorf("enableDescendantSweep() true or sweep.on = %v, want both false", sweep.on)
			}
			if got := logged(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, tc.wantLog) {
				t.Errorf("log = %q, want an ERROR line %q", got, tc.wantLog)
			}
			if got := childSubreaper(t); got != 0 {
				t.Errorf("PR_GET_CHILD_SUBREAPER = %d, want 0: a subreaper with no sweep piles up zombies", got)
			}
		})
	}
}

// TestSweepDescendantsFailures covers scenario 9 in the file header.
func TestSweepDescendantsFailures(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// listErr is listOrphans' error; nil reports one orphan on every pass.
		listErr error
		// wantReaped is how many times reapOrphan must run.
		wantReaped int
		// wantLog is the end of the ERROR line.
		wantLog string
	}{
		{name: "an unlistable children file sweeps nothing", listErr: os.ErrPermission,
			wantLog: `media child descendants are not swept" error="permission denied"`},
		{name: "orphans still appearing stop the sweep at its pass bound", wantReaped: maxSweepPasses,
			wantLog: `still appearing after the sweep's last pass" passes=100`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: reapOrphan's call count and the ERROR line.
			realList, realReap := listOrphans, reapOrphan
			t.Cleanup(func() { listOrphans, reapOrphan = realList, realReap })
			// A negative pid no process has; the fake reap never signals it.
			listOrphans = func() ([]int, error) {
				if tc.listErr != nil {
					return nil, tc.listErr
				}
				return []int{-9623}, nil
			}
			reaped := 0
			reapOrphan = func(int) { reaped++ }
			logger, logged := warningRecorder()

			sweepDescendants(t.Context(), logger)

			if reaped != tc.wantReaped {
				t.Errorf("reapOrphan ran %d times, want %d", reaped, tc.wantReaped)
			}
			if got := logged(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, tc.wantLog) {
				t.Errorf("log = %q, want an ERROR line ending %q", got, tc.wantLog)
			}
		})
	}
}
