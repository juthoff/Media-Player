//go:build !linux

package media

import (
	"context"
	"log/slog"
	"os/exec"
)

// finishChild waits for cmd, which runChild started, and then calls kill with
// the leader's pid. The error is cmd.Wait's; kill's is ignored. The context,
// gate and logger are unused here: they exist for linux's finishChild, whose
// gate lets a Cancel kill the group early (#1087) and whose waitid step is the
// one that can fail and skip the kill (#1078), a warning it logs with the
// run's context (#1091).
//
// This is the order linux's finishChild avoids: by the time kill runs the
// leader is reaped. Its pid cannot be handed out again while any member of its
// group is alive, so -pid still names this child's group whenever there is
// anything left to kill. Only a pid that wrapped all the way round between the
// reap and the kill could name someone else's group, a race accepted here
// because every non-linux host is a developer's machine (#999).
func finishChild(_ context.Context, cmd *exec.Cmd, _ *reapGate, kill func(pid int) error, _ *slog.Logger) error {
	// Wait first: a group member still holding the child's stdout or stderr blocks
	// it until WaitDelay (forever if unset); linux's order kills that member first.
	err := cmd.Wait()
	_ = kill(cmd.Process.Pid)
	return err
}

// reapGate is empty off linux: nothing here proves a leader unreaped, so no
// Cancel kills its group early, and childCmd's leader-only Cancel stays.
type reapGate struct{}

// armGroupCancel leaves cmd's Cancel as childCmd set it and returns nil. Off
// linux a Cancel that signalled -pid could race exec's reap (#999), and with
// no waitid step there is no gate to rule that out; a stuck leader keeps its
// group running until it exits, the trade-off childCmd records (#1079).
func armGroupCancel(_ *exec.Cmd, _ func(pid int) error) *reapGate {
	return nil
}
