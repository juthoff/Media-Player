//go:build unix

package media

import (
	"errors"
	"strconv"
	"strings"
	"syscall"
)

// exitKillUIDFailed and exitKillUIDRefused are killUIDExit's failure verdicts,
// kept as exit-status numbers from when the kill ran in a re-exec'd helper
// process (#1112, retired by #1223 and #1233): kill(-1) failed for a reason
// other than finding nothing to kill, or the caller was still root or held an
// effective capability and refused to kill(-1) at all. They are never an exit
// status now: killUIDInThread maps them to errors for killUIDLeftovers' log
// line, never to a probe's verdict.
const (
	exitKillUIDFailed  = 71
	exitKillUIDRefused = 72
)

// killUIDExit is the guard in front of the per-uid kill: it decides, from the
// calling thread's effective uid and capabilities, whether kill(-1, SIGKILL) may
// run, and returns the verdict as a status (0, exitKillUIDFailed or
// exitKillUIDRefused) rather than an error so its table of cases stays small.
// euid 0 is refused without calling kill:
// kill(-1) as root would signal every process on the machine, so a thread the
// credential switch somehow left as root must do nothing at all. So is a thread
// that holds an effective capability (capsHeld, #1169): a non-root server with
// ambient CAP_SETUID, CAP_SETGID or CAP_KILL would keep them across a non-root
// to non-root setuid, and kill(-1) with CAP_KILL signals every process
// of the pid namespace. Both shipped deployments run as root, whose setuid
// drops every capability, so a thread holding any was set up some other way.
// ESRCH, no other process of the uid, is success.
func killUIDExit(euid int, capsHeld bool, kill func(pid int, sig syscall.Signal) error) int {
	if euid == 0 || capsHeld {
		return exitKillUIDRefused
	}
	if err := kill(-1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return exitKillUIDFailed
	}
	return 0
}

// capEffPrefix starts the line of /proc/self/status that holds the effective
// capability set, as a hex mask.
const capEffPrefix = "CapEff:"

// capabilitiesHeld reports whether the status file read returns shows any
// effective capability (#1169). It fails closed: a status that cannot be read,
// has no CapEff line, or has a CapEff that is not a 64-bit hex mask reports a
// capability held, since only a CapEff of zero proves the helper holds none.
func capabilitiesHeld(read func() ([]byte, error)) bool {
	raw, err := read()
	if err != nil {
		return true
	}
	for line := range strings.Lines(string(raw)) {
		value, found := strings.CutPrefix(line, capEffPrefix)
		if !found {
			continue
		}
		mask, err := strconv.ParseUint(strings.TrimSpace(value), 16, 64)
		return err != nil || mask != 0
	}
	return true
}
