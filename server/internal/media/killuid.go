//go:build unix

package media

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// killUIDSentinel is the whole argv of a kill-helper invocation (#1112): the
// server re-execs itself with exactly this one argument, under a run's leased
// child uid, to kill every process left under that uid before the uid goes
// back to the pool. Deliberately unmistakable, like memlimit's sentinel, since
// DispatchKillUID must never fire for an ordinary argv.
const killUIDSentinel = "__mediaserver_kill_uid__"

// exitKillUIDFailed and exitKillUIDRefused are the helper's failure statuses:
// kill(-1) failed for a reason other than finding nothing to kill, or the
// helper was still running as root, with a real uid other than its effective
// one, or with an effective capability, and refused to kill(-1) at all. Next to memlimit's 70 and 71
// in the sysexits range; killuid only ever reports to killUIDLeftovers' log
// line, never to a probe's verdict.
const (
	exitKillUIDFailed  = 71
	exitKillUIDRefused = 72
)

// DispatchKillUID inspects args — main passes os.Args[1:], as it does to
// memlimit.Dispatch, and so does this package's TestMain — and, when they are
// exactly the kill helper's argv, kills every process of the helper's own uid
// and exits (#1112). Any other args return at once, so it is safe to call
// unconditionally first thing in main.
//
// The helper is started through childCmd under a leased child uid, so
// kill(-1, SIGKILL) reaches every process of that uid and nothing else: the
// kernel signals each process the caller may signal, except itself and init,
// whatever the depth of the chain that left them behind.
func DispatchKillUID(args []string) {
	if len(args) != 1 || args[0] != killUIDSentinel {
		return
	}
	// kill(2) lets the sender signal a process whose uid matches its real uid
	// as well as its effective one, so a helper whose two differ (a real uid of
	// root under a setuid bit, say) would reach that uid's processes too.
	// childCmd's Credential sets both, so this only refuses a misinvocation.
	if os.Getuid() != os.Geteuid() {
		os.Exit(exitKillUIDRefused)
	}
	os.Exit(killUIDExit(os.Geteuid(), holdsCapabilities(), syscall.Kill))
}

// killUIDExit is DispatchKillUID's body after the argv check, returning the
// exit status rather than exiting. euid 0 is refused without calling kill:
// kill(-1) as root would signal every process on the machine, so a helper the
// credential switch somehow left as root must do nothing at all. So is a helper
// that holds an effective capability (capsHeld, #1169): a non-root server with
// ambient CAP_SETUID, CAP_SETGID or CAP_KILL would pass them across a non-root
// to non-root setuid and exec, and kill(-1) with CAP_KILL signals every process
// of the pid namespace. Both shipped deployments run as root, whose setuid
// drops every capability, so a helper holding any was started some other way.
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
