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
//     the logger was told nothing (an empty log)
//  16. a stray reaper makes waitid fail ECHILD (#1078) — a leader exiting 0
//     and one exiting 3, each reaped with wait4(pid) before finishChild runs,
//     the way a stray wait4 or a SIGCHLD set to SIG_IGN would. checks, per
//     case: the number of times kill is called (never), the log (exactly one
//     line, carrying level=WARN, the message, pid=<the leader's pid> and the
//     waitid error "no child processes"), and finishChild's return (Wait's own
//     error, which unwraps to ECHILD, never nil)
//
// Out of scope:
//   - EINTR during the wait: not producible on demand from a test.
package media

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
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
	}{
		{
			name: "a leader that exits normally",
			tail: "exit 0\n",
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
			// log left empty.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			killGrandchildrenOnCleanup(t, pidPath)
			binary := forkingBinary(t, "ffmpeg", pidPath, true, tc.tail)

			cmd := childCmd(t.Context(), binary, nil, nil)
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
			err := finishChild(cmd, func(pid int) error {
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
	}{
		{name: "a leader that exited 0 and was reaped elsewhere", exit: 0},
		{name: "a leader that exited 3 and was reaped elsewhere", exit: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of kill calls, the log's lines and
			// what the one line carries, and finishChild's return.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", tc.exit)
			cmd := childCmd(t.Context(), binary, nil, nil)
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
			err := finishChild(cmd, func(pid int) error {
				kills = append(kills, pid)
				return nil
			}, logger)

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
