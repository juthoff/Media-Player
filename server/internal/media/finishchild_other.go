//go:build !linux

package media

import "os/exec"

// finishChild waits for cmd, which runChild started, and then calls kill with
// the leader's pid. The error is cmd.Wait's; kill's is ignored.
//
// This is the order linux's finishChild avoids: by the time kill runs the
// leader is reaped. Its pid cannot be handed out again while any member of its
// group is alive, so -pid still names this child's group whenever there is
// anything left to kill. Only a pid that wrapped all the way round between the
// reap and the kill could name someone else's group, a race accepted here
// because every non-linux host is a developer's machine (#999).
func finishChild(cmd *exec.Cmd, kill func(pid int) error) error {
	// Wait first: a group member still holding the child's stdout or stderr blocks
	// it until WaitDelay (forever if unset); linux's order kills that member first.
	err := cmd.Wait()
	_ = kill(cmd.Process.Pid)
	return err
}
