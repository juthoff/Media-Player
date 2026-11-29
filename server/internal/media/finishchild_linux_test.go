//go:build linux

// Tests for finishChild's linux order (#999): the leader's process group is
// killed while the leader is an exited but unreaped zombie, so its pid cannot
// have been handed to anyone else, and only then does cmd.Wait reap it.
//
// Linux only because the order is: elsewhere finishChild reaps first and kills
// after, the residual race childcmd_internal_test.go's header records. The
// kill func finishChild takes is the seam; the one passed here looks at
// /proc/<pid>/stat at the moment it is called and then kills the group for
// real, so the scenario observes both the timing and the effect. Package
// media, not media_test: finishChild and killGroup are unexported. The fakes
// and helpers are childcmd_internal_test.go's.
//
// Scenarios:
//  15. on linux the group kill runs while the leader is an unreaped zombie — a
//     leader that exits 0 after forking a detached grandchild, and one that
//     execs a five-minute sleep and is killed with cmd.Process.Kill once its
//     pid file holds a line. checks, per case: the number of times kill is
//     called (once), the state field /proc/<pid>/stat reported to it (Z),
//     finishChild's return (nil, or an *exec.ExitError for SIGKILL), and that
//     the grandchild is gone afterwards (requireGrandchildrenGone), and that
//     the logger was told nothing (an empty log). A third case, the exiting
//     leader with its Cancel armed by armGroupCancel, also checks that
//     finishChild closed the gate (gate.reaping true) and that a Cancel after
//     it never calls the gate's kill func (requireGateClosed, #1087); the
//     other cases pass a nil gate, which must not panic
//  16. a stray reaper makes waitid fail ECHILD (#1078) — a leader exiting 0
//     and one exiting 3, each reaped with wait4(pid) before finishChild runs,
//     the way a stray wait4 or a SIGCHLD set to SIG_IGN would. checks, per
//     case: the number of times kill is called (never), the log (exactly one
//     line, carrying level=WARN, the message, pid=<the leader's pid> and the
//     waitid error "no child processes"), and finishChild's return (Wait's own
//     error, which unwraps to ECHILD, never nil). A third case, the leader
//     exiting 0 with its Cancel armed, also checks that the gate is closed on
//     this failed-waitid path too and that a later Cancel never calls the
//     gate's kill func (requireGateClosed): the leader may already be reaped,
//     so -pid may name a stranger's group (#1087)
//  17. a Cancel armed by armGroupCancel kills the group at once while the gate
//     is open (#1087) — a leader that forked a detached grandchild and execs a
//     five-minute sleep, cancelled directly once its pid file holds a line,
//     with nothing waiting on it yet. checks: Cancel's return (nil), the pids
//     kill was called with (exactly one, cmd.Process.Pid), that /proc/<pid>/stat
//     was readable when it was (the leader not yet reaped), that the grandchild
//     is gone before anything reaps the leader (requireGrandchildrenGone), and
//     then finishChild's return (an *exec.ExitError for SIGKILL) and its log
//     (empty)
//  18. once beginReap has closed the gate, the armed Cancel kills the leader
//     only (#1087) — the same leader, with gate.beginReap called before
//     Cancel. checks: Cancel's return (nil), the pids kill was called with
//     (none), Wait's error (SIGKILL), and that the grandchild is still running
//     throughout cancelSparesGroupGrace: kill(pid, 0) succeeds and processGone
//     reports false
//  19. runChild with a cancelled context leaves no grandchild behind — the same
//     leader, its context cancelled once its pid file holds a line. checks:
//     that runChild returns within the startup deadline plus
//     grandchildDeadline, its error (an *exec.ExitError for SIGKILL), the
//     grandchild gone (requireGrandchildrenGone), and the logger told nothing
//     (an empty log)
//  20. the skipped-group-kill warning carries the caller's context (#1091) —
//     the leader of scenario 16, exiting 0 and reaped with wait4(pid) before
//     finishChild runs, handed a context carrying runCtxMarker under
//     runCtxKey and warningRecorder's logger wrapped in ctxMarkHandler. checks:
//     the number of log lines (one), and that line carrying level=WARN,
//     skippedKillWarning and ctxmark=<runCtxMarker>, the value runCtxKey
//     resolved to in the context the handler received
//
// Out of scope:
//   - EINTR during the wait: not producible on demand from a test.
//   - A Cancel racing finishChild's beginReap from another goroutine: the
//     interleaving is not producible on demand; scenarios 17 and 18 pin the
//     two sides of the gate it decides between.
//   - That runChild arms the gate at all, observed end to end: scenario 19
//     passes with or without it, since finishChild kills the group as soon as
//     the cancelled leader exits; only a leader stuck in uninterruptible sleep
//     (#1079) would tell them apart, and a test cannot produce one.
package media

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// skippedKillWarning is the message finishChild logs when waitid fails and the
// group kill is skipped (#1078).
const skippedKillWarning = "could not wait for the child without reaping it; its process group is not killed"

// TestFinishChildKillsGroupWhileLeaderIsZombie covers scenario 15 in the file
// header.
func TestFinishChildKillsGroupWhileLeaderIsZombie(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// tail is what the fake runs after forking its grandchild.
		tail string
		// killLeader kills the leader with cmd.Process.Kill once its pid file
		// holds a line, before finishChild is called.
		killLeader bool
		// armed arms cmd's Cancel with armGroupCancel and hands finishChild
		// its gate; otherwise finishChild gets a nil gate.
		armed bool
	}{
		{
			name: "a leader that exits normally",
			tail: "exit 0\n",
		},
		{
			name:  "a leader that exits normally with its Cancel armed",
			tail:  "exit 0\n",
			armed: true,
		},
		{
			// exec, so the process killed is the fake itself, still running.
			name:       "a leader killed while it runs",
			tail:       "exec /bin/sleep 300\n",
			killLeader: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of kill calls, the /proc state
			// each saw, finishChild's return, the grandchild gone, and the
			// log left empty; for the armed case, gate.reaping and the
			// gate's kill calls after a later Cancel.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			killGrandchildrenOnCleanup(t, pidPath)
			binary := forkingBinary(t, "ffmpeg", pidPath, true, tc.tail)

			cmd := childCmd(t.Context(), binary, nil, nil)
			var gate *reapGate
			var gateKills func() []int
			if tc.armed {
				gate, gateKills = armRecordingCancel(cmd)
			}
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			if tc.killLeader {
				// The pid file holds a whole line once the grandchild is forked.
				waitForReady(t, pidPath)
				if err := cmd.Process.Kill(); err != nil {
					t.Fatalf("killing the leader: %v", err)
				}
			}

			// states is the leader's /proc state at each kill call, or the
			// read's error text when /proc no longer had it.
			var states []string
			logger, logged := warningRecorder()
			err := finishChild(t.Context(), cmd, gate, func(pid int) error {
				state, readErr := procState(pid)
				if readErr != nil {
					state = "unreadable: " + readErr.Error()
				}
				states = append(states, state)
				return killGroup(pid)
			}, logger)

			if got := logged(); got != "" {
				t.Errorf("finishChild logged %q, want nothing: the warning is for a failed "+
					"waitid, and here waitid succeeded", got)
			}

			if len(states) != 1 {
				t.Fatalf("kill was called %d times (states %q), want once", len(states), states)
			}
			if states[0] != "Z" {
				t.Errorf("the leader's /proc state when its group was killed = %q, want %q: the "+
					"group kill must run after the leader exits and before Wait reaps it, while "+
					"its pid cannot name anyone else (#999)", states[0], "Z")
			}
			if tc.killLeader {
				requireKilledBySIGKILL(t, "finishChild after Kill", err)
			} else if err != nil {
				t.Errorf("finishChild() = %v, want nil for a leader that exited 0", err)
			}

			requireGrandchildrenGone(t, pidPath)
			if tc.armed {
				requireGateClosed(t, cmd, gate, gateKills)
			}
		})
	}
}

// TestFinishChildWarnsWhenAStrayReaperBeatsIt covers scenario 16 in the file
// header.
func TestFinishChildWarnsWhenAStrayReaperBeatsIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// exit is the status the fake exits with before the stray reap.
		exit int
		// armed arms cmd's Cancel with armGroupCancel and hands finishChild
		// its gate; otherwise finishChild gets a nil gate.
		armed bool
	}{
		{name: "a leader that exited 0 and was reaped elsewhere", exit: 0},
		{name: "a leader that exited 3 and was reaped elsewhere", exit: 3},
		{name: "a leader with its Cancel armed that exited 0 and was reaped elsewhere", exit: 0, armed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of kill calls, the log's lines and
			// what the one line carries, and finishChild's return; for the
			// armed case, gate.reaping and the gate's kill calls after a later
			// Cancel.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", tc.exit)
			cmd := childCmd(t.Context(), binary, nil, nil)
			var gate *reapGate
			var gateKills func() []int
			if tc.armed {
				gate, gateKills = armRecordingCancel(cmd)
			}
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			pid := cmd.Process.Pid

			// The stray reaper: wait4 on this pid alone, so no other parallel
			// test's child is taken. It blocks until the fake has exited.
			var status syscall.WaitStatus
			if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
				t.Fatalf("reaping the fake behind finishChild's back: %v", err)
			}

			// kills is every pid the kill func was handed. finishChild calls it
			// on this goroutine, before it returns, so no lock is needed.
			var kills []int
			logger, logged := warningRecorder()
			err := finishChild(t.Context(), cmd, gate, func(pid int) error {
				kills = append(kills, pid)
				return nil
			}, logger)
			if tc.armed {
				requireGateClosed(t, cmd, gate, gateKills)
			}

			if len(kills) != 0 {
				t.Errorf("kill was called with %v, want never: once waitid has failed, -pid may "+
					"already name a stranger's group (#999)", kills)
			}

			if err == nil {
				t.Error("finishChild() = nil, want Wait's own error for a child already reaped")
			} else if !errors.Is(err, syscall.ECHILD) {
				t.Errorf("finishChild() = %v (%T), want Wait's error, which unwraps to ECHILD",
					err, err)
			}

			log := logged()
			if log == "" {
				t.Fatal("finishChild logged nothing, want one warning: a skipped group kill " +
					"must not pass silently (#1078)")
			}
			lines := strings.Split(strings.TrimSuffix(log, "\n"), "\n")
			if len(lines) != 1 {
				t.Fatalf("finishChild logged %q, want exactly one line", log)
			}
			for _, want := range []string{
				"level=WARN",
				skippedKillWarning,
				"pid=" + strconv.Itoa(pid),
				"no child processes",
			} {
				if !strings.Contains(lines[0], want) {
					t.Errorf("finishChild's log line %q does not contain %q", lines[0], want)
				}
			}
		})
	}
}

// armRecordingCancel arms cmd's Cancel with armGroupCancel, before cmd is
// started, and a kill func that only records the pids it is handed. It returns
// the gate and a func reading those pids. The test calls Cancel itself, on its
// own goroutine, and the context is not done before the leader is reaped, so
// exec never calls Cancel concurrently and no lock is needed.
func armRecordingCancel(cmd *exec.Cmd) (*reapGate, func() []int) {
	var pids []int
	gate := armGroupCancel(cmd, func(pid int) error {
		pids = append(pids, pid)
		return nil
	})
	return gate, func() []int { return pids }
}

// requireGateClosed checks, after finishChild has returned, that it closed
// gate (gate.reaping is true) and that a Cancel now never reaches the group
// kill: gateKills, armRecordingCancel's reader, stays empty. Cancel's own
// return is not checked; it is Process.Kill's on a reaped leader.
func requireGateClosed(t *testing.T, cmd *exec.Cmd, gate *reapGate, gateKills func() []int) {
	t.Helper()
	gate.mu.Lock()
	reaping := gate.reaping
	gate.mu.Unlock()
	if !reaping {
		t.Error("gate.reaping = false after finishChild returned, want true: finishChild must " +
			"close the gate before the reap on every path, or a later Cancel may signal -pid " +
			"after the leader is reaped (#1087)")
	}
	_ = cmd.Cancel()
	if got := gateKills(); len(got) != 0 {
		t.Errorf("Cancel after finishChild called the group kill with %v, want never: the "+
			"leader is reaped, so -pid may name a stranger's group (#999, #1087)", got)
	}
}

// cancelKill is one call scenario 17's and 18's kill func saw.
type cancelKill struct {
	// pid is the pid the kill func was handed.
	pid int
	// state is the leader's /proc state at the moment of the call, or
	// unreadableState and the read's error when /proc no longer had it.
	state string
}

// unreadableState prefixes cancelKill.state when /proc/<pid>/stat could not be
// read, which for the leader means it had already been reaped.
const unreadableState = "unreadable: "

// TestArmGroupCancel covers scenarios 17 and 18 in the file header.
func TestArmGroupCancel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// closeGate calls gate.beginReap before Cancel, as finishChild does
		// right before it reaps.
		closeGate bool
	}{
		{name: "an open gate makes Cancel kill the group before anything reaps the leader"},
		{name: "a gate closed by beginReap makes Cancel kill the leader only", closeGate: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Cancel's return, the pids kill was called
			// with and the /proc state each saw, the grandchild gone (open
			// gate) or still running (closed gate), the reaping call's error
			// (SIGKILL), and, for the open gate, finishChild's log left empty.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			killGrandchildrenOnCleanup(t, pidPath)
			// exec, so the process Cancel kills is the fake itself, still
			// running, with its grandchild in the group it leads.
			binary := forkingBinary(t, "ffmpeg", pidPath, true, "exec /bin/sleep 300\n")

			cmd := childCmd(t.Context(), binary, nil, nil)
			// kills is every call the kill func saw. Cancel is called on this
			// goroutine below, and the context is not done before the leader
			// is reaped, so exec never calls Cancel from its own.
			var kills []cancelKill
			gate := armGroupCancel(cmd, func(pid int) error {
				state, readErr := procState(pid)
				if readErr != nil {
					state = unreadableState + readErr.Error()
				}
				kills = append(kills, cancelKill{pid: pid, state: state})
				return killGroup(pid)
			})
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			// reaped is set once a reaping call is about to run; until then the
			// deferred kill and Wait reap the fake whatever fails below.
			reaped := false
			defer func() {
				if !reaped {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			// The pid file holds a whole line once the grandchild is forked.
			waitForReady(t, pidPath)
			grandchild := recordedGrandchildPIDs(t, pidPath)[0]
			pid := cmd.Process.Pid

			if tc.closeGate {
				gate.beginReap()
			}
			if err := cmd.Cancel(); err != nil {
				t.Errorf("Cancel() = %v, want nil: the leader was running and was killed", err)
			}

			pids := make([]int, 0, len(kills))
			for _, k := range kills {
				pids = append(pids, k.pid)
			}

			if tc.closeGate {
				if len(pids) != 0 {
					t.Errorf("kill was called with %v, want never: once beginReap has run, Wait may "+
						"be reaping the leader and -pid may name a stranger's group (#999)", pids)
				}
				reaped = true
				requireKilledBySIGKILL(t, "Wait after Cancel", cmd.Wait())

				deadline := time.Now().Add(cancelSparesGroupGrace)
				for time.Now().Before(deadline) {
					if err := syscall.Kill(grandchild, 0); err != nil || processGone(grandchild) {
						t.Fatalf("grandchild %d gone after Cancel (kill(pid, 0) = %v), want it still "+
							"running: with the gate closed Cancel must kill the leader only and leave "+
							"the group to finishChild (#1087)", grandchild, err)
					}
					time.Sleep(10 * time.Millisecond)
				}
				return
			}

			if want := []int{pid}; !slices.Equal(pids, want) {
				t.Errorf("kill was called with %v, want exactly %v: with the gate open Cancel must "+
					"kill the leader's group itself, not leave it for the reap (#1087)", pids, want)
			}
			if len(kills) == 1 && strings.HasPrefix(kills[0].state, unreadableState) {
				t.Errorf("the leader's /proc state when Cancel killed its group = %q, want it readable: "+
					"nothing had reaped the leader yet, so -pid could name no one else's group (#999)",
					kills[0].state)
			}
			// Before any reap: the group kill must have come from Cancel.
			requireGrandchildrenGone(t, pidPath)

			logger, logged := warningRecorder()
			reaped = true
			requireKilledBySIGKILL(t, "finishChild after Cancel", finishChild(t.Context(), cmd, gate, killGroup, logger))
			if got := logged(); got != "" {
				t.Errorf("finishChild logged %q, want nothing: waitid succeeded on the killed leader", got)
			}
		})
	}
}

// TestRunChildCancelledKillsTheGroup covers scenario 19 in the file header.
func TestRunChildCancelledKillsTheGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// tail is what the fake runs after forking its grandchild.
		tail string
	}{
		{
			// exec, so the process cancellation kills is the fake itself.
			name: "a leader still running beside its detached grandchild",
			tail: "exec /bin/sleep 300\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that runChild returns in time, its error
			// (SIGKILL), the grandchild gone, and the log left empty.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			killGrandchildrenOnCleanup(t, pidPath)
			binary := forkingBinary(t, "ffmpeg", pidPath, true, tc.tail)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			startup := testStartupDeadline(t)
			go cancelOncePIDRecorded(ctx, cancel, pidPath, startup)
			// No WaitDelay: only Cancel can end this run before the sleep does.
			cmd := childCmd(ctx, binary, nil, nil)

			logger, logged := warningRecorder()
			done := make(chan error, 1)
			go func() { done <- runChild(ctx, cmd, logger) }()

			select {
			case err := <-done:
				if _, statErr := os.Stat(pidPath); statErr != nil {
					t.Fatalf("runChild returned %v before the fake recorded its grandchild (%v); it "+
						"never reached the state this case cancels", err, statErr)
				}
				requireKilledBySIGKILL(t, "runChild after cancellation", err)
			case <-time.After(time.Until(startup) + grandchildDeadline):
				t.Fatalf("runChild had not returned %v after the startup deadline, want the "+
					"cancelled leader killed", grandchildDeadline)
			}

			requireGrandchildrenGone(t, pidPath)
			// Read only after done delivered, so runChild's writes happen before.
			if got := logged(); got != "" {
				t.Errorf("runChild logged %q, want nothing: waitid succeeded on the killed leader", got)
			}
		})
	}
}

// runCtxKey is the type of the key runCtxMarker is planted under in the
// context a scenario hands finishChild or a self-check. A defined type, per
// context's own rule, so nothing else in the test binary can collide with it.
type runCtxKey struct{}

// runCtxMarker is the value planted under runCtxKey. Its content is arbitrary;
// a handler can only see it if the caller's context reached it.
const runCtxMarker = "the run's own context"

// TestFinishChildWarnsWithTheCallersContext covers scenario 20 in the file
// header.
func TestFinishChildWarnsWithTheCallersContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// exit is the status the fake exits with before the stray reap.
		exit int
	}{
		{name: "a leader that exited 0 and was reaped elsewhere", exit: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of log lines, and that line's
			// level, message and ctxMarkKey value.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", tc.exit)
			cmd := childCmd(t.Context(), binary, nil, nil)
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			// The stray reaper, as in scenario 16: wait4 on this pid alone.
			var status syscall.WaitStatus
			if _, err := syscall.Wait4(cmd.Process.Pid, &status, 0, nil); err != nil {
				t.Fatalf("reaping the fake behind finishChild's back: %v", err)
			}

			recorder, logged := warningRecorder()
			logger := slog.New(ctxMarkHandler{inner: recorder.Handler()})
			ctx := context.WithValue(t.Context(), runCtxKey{}, runCtxMarker)
			// finishChild's return is scenario 16's subject, not this one's.
			_ = finishChild(ctx, cmd, nil, func(int) error { return nil }, logger)

			log := logged()
			lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
			// Split returns [""] for an empty log, so len alone would pass on silence.
			if log == "" || len(lines) != 1 {
				t.Fatalf("finishChild logged %q, want exactly one line: the skipped "+
					"group kill's warning (#1078)", log)
			}
			if !strings.Contains(lines[0], "level=WARN") {
				t.Errorf("the line %q does not carry level=WARN", lines[0])
			}
			if !strings.Contains(lines[0], skippedKillWarning) {
				t.Errorf("the line %q does not carry %q", lines[0], skippedKillWarning)
			}
			if want := ctxMarkKey + "=" + strconv.Quote(runCtxMarker); !strings.Contains(lines[0], want) {
				t.Errorf("the line %q does not carry %s: finishChild must log through "+
					"WarnContext with the run's context, so a handler reading a request or "+
					"trace identifier from it still sees it (#1091)", lines[0], want)
			}
		})
	}
}
