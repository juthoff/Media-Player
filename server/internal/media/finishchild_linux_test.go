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
//     the grandchild is gone afterwards (requireGrandchildrenGone)
//
// Out of scope:
//   - waitid failing with anything but EINTR, after which finishChild skips the
//     kill: it fails only for a pid that is not this process's child, which a
//     started exec.Cmd always is.
//   - EINTR during the wait: not producible on demand from a test.
package media

import (
	"path/filepath"
	"testing"
)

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
			// each saw, finishChild's return, and the grandchild gone.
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
			err := finishChild(cmd, func(pid int) error {
				state, readErr := procState(pid)
				if readErr != nil {
					state = "unreadable: " + readErr.Error()
				}
				states = append(states, state)
				return killGroup(pid)
			})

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
