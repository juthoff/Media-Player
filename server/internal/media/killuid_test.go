//go:build unix

// Tests for the per-uid kill's guard (#1112, #1223): the decision, given the
// calling thread's euid and capabilities, whether kill(-1, SIGKILL) may run just
// before a leased uid goes back to childUIDs, so the kill reaches every process
// the run left under that uid however deep its setsid'd chain, where the
// descendant sweep stops at maxSweepPasses.
//
// killUIDExit is that whole decision, given an euid, a capability flag and a
// kill seam. What the kill does to real processes is killuid_linux_test.go's.
//
// Package media, not media_test: killUIDExit is unexported.
//
// Scenarios:
//  1. killUIDExit decides from the euid and kill's answer — a table over a
//     recording kill. checks, per case: the exit code, and kill's calls (pid
//     and signal, in order):
//     a. euid 0 → 72, kill never called: a thread still running as root must
//     never kill(-1), which would signal every process on the host
//     b. euid 2001, kill answers nil → 0, kill called once with (-1, SIGKILL)
//     c. euid 2001, kill answers ESRCH (nothing left under the uid) → 0, one
//     call
//     d. euid 2001, kill answers EPERM → 71, one call
//  3. capabilitiesHeld reports whether the thread has any effective capability
//     (#1169) — a table over an injected reader of a status file. checks:
//     the verdict for a zero CapEff (false), a non-zero one, a status with no
//     CapEff line, empty and malformed values, and a read error (all true:
//     fail closed). killUIDExit's table (scenario 1) adds that a caller told it
//     holds capabilities exits 72 without calling kill
//
// Scenario 2, DispatchKillUID leaving other invocations alone, is gone with
// DispatchKillUID (#1233); the numbering is kept so the references to
// scenarios 3 onward in other files still hold.
//
// Out of scope:
//   - Which exit code each errno other than ESRCH maps to beyond EPERM: the
//     spec names one non-zero code for every other error, and EPERM stands for
//     them.
package media

import (
	"errors"
	"slices"
	"syscall"
	"testing"
)

// killCall is one call killUIDExit made to its kill seam.
type killCall struct {
	// pid is the pid kill was called with.
	pid int
	// sig is the signal kill was called with.
	sig syscall.Signal
}

// TestKillUIDExit covers scenario 1 in the file header.
func TestKillUIDExit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// euid is the effective uid killUIDExit is told it runs as.
		euid int
		// capsHeld is whether killUIDExit is told the process holds an effective
		// capability.
		capsHeld bool
		// killErr is what the kill seam answers.
		killErr error
		// wantExit is the exit code killUIDExit must return.
		wantExit int
		// wantCalls is every call the kill seam must see, in order.
		wantCalls []killCall
	}{
		{
			name:     "a helper still running as root refuses and kills nothing",
			euid:     0,
			wantExit: 72,
		},
		{
			name:      "a helper under a child uid kills every process of that uid",
			euid:      2001,
			wantExit:  0,
			wantCalls: []killCall{{pid: -1, sig: syscall.SIGKILL}},
		},
		{
			name:      "nothing left under the uid is success",
			euid:      2001,
			killErr:   syscall.ESRCH,
			wantExit:  0,
			wantCalls: []killCall{{pid: -1, sig: syscall.SIGKILL}},
		},
		{
			name:      "a refused kill is a failure",
			euid:      2001,
			killErr:   syscall.EPERM,
			wantExit:  71,
			wantCalls: []killCall{{pid: -1, sig: syscall.SIGKILL}},
		},
		{
			name:     "a helper holding an effective capability refuses and kills nothing",
			euid:     2001,
			capsHeld: true,
			wantExit: 72,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exit code, and the kill seam's calls.
			t.Parallel()

			var calls []killCall
			kill := func(pid int, sig syscall.Signal) error {
				calls = append(calls, killCall{pid: pid, sig: sig})
				return tc.killErr
			}

			got := killUIDExit(tc.euid, tc.capsHeld, kill)

			if got != tc.wantExit {
				t.Errorf("killUIDExit(%d) = %d, want %d", tc.euid, got, tc.wantExit)
			}
			if !slices.Equal(calls, tc.wantCalls) {
				t.Errorf("killUIDExit(%d) called kill with %v, want %v: kill(-1, SIGKILL) once under a "+
					"child uid, and never as root, where -1 is every process on the host", tc.euid, calls, tc.wantCalls)
			}
		})
	}
}

// TestCapabilitiesHeld covers scenario 3 in the file header.
func TestCapabilitiesHeld(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// status is what the injected reader returns.
		status string
		// readErr is the error the injected reader returns.
		readErr error
		// want is whether capabilitiesHeld must report a capability.
		want bool
	}{
		{name: "no capabilities", status: "Name:\tx\nCapInh:\t0000000000000000\nCapEff:\t0000000000000000\nCapBnd:\t000001ffffffffff\n", want: false},
		{name: "a full set", status: "CapEff:\t000001ffffffffff\n", want: true},
		{name: "one capability", status: "Name:\tx\nCapEff:\t0000000000000020\nCapAmb:\t0000000000000000\n", want: true},
		{name: "a capability only in another set", status: "CapPrm:\t0000000000000020\nCapEff:\t0000000000000000\nCapBnd:\t0000000000000020\n", want: false},
		{name: "the line is missing", status: "Name:\tx\nCapPrm:\t0000000000000000\n", want: true},
		{name: "an empty file", status: "", want: true},
		{name: "a malformed value", status: "CapEff:\tnot-hex\n", want: true},
		{name: "an empty value", status: "CapEff:\t\n", want: true},
		{name: "a value too long for 64 bits", status: "CapEff:\t10000000000000000\n", want: true},
		{name: "a read error", readErr: errors.New("no /proc"), want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the verdict; every failure to learn the set is a
			// capability held.
			t.Parallel()

			got := capabilitiesHeld(func() ([]byte, error) { return []byte(tc.status), tc.readErr })

			if got != tc.want {
				t.Errorf("capabilitiesHeld(%q, %v) = %v, want %v: only a CapEff of zero proves the "+
					"helper holds nothing, and a status it cannot read or parse must refuse", tc.status, tc.readErr, got, tc.want)
			}
		})
	}
}
