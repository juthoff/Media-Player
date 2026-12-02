// Tests for the boot refusal of a child uid range that holds the server's own
// uid (#1170).
//
// The per-uid kill helper (#1112) ends a lease by killing every process of the
// leased uid. Were that uid the server's own, the helper, and any media child,
// would run as the server itself, so the helper's kill would take the server
// down and a decoder exploit would own the process holding the admin token.
// config.Validate cannot see the process's uid, so main refuses.
//
// Scenarios:
//  1. refuseServerUIDInChildRange, a table — checks: nil when no child identity
//     is set, nil for a root server (uid 0 is never in a range, which starts
//     above zero), nil for a server uid just below, just above and far from the
//     range, and an error unwrapping to errChildRangeHoldsServerUID for a server
//     uid equal to the single uid, to the first uid, to the last uid and to a
//     middle uid of a range, a zero count meaning the single uid ChildUID
//  2. The refusal's text — checks: it names runtime.childUid, so an operator
//     reading the add-on log knows what to change
//  3. run — checks: with the child identity set to the test process's own uid,
//     run returns the sentinel and never calls ready, before any child starts;
//     skipped for a root test process, whose uid no range can hold
package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
)

// TestRefuseServerUIDInChildRange covers scenarios 1 and 2.
func TestRefuseServerUIDInChildRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// rt is the runtime configuration.
		rt config.Runtime
		// euid stands in for os.Geteuid().
		euid int
		// want is whether the check must refuse.
		want bool
	}{
		{name: "no child identity", rt: config.Runtime{}, euid: 1000},
		{name: "a root server", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 0},
		{name: "a server uid below the range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 2000},
		{name: "a server uid above the range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 2005},
		{name: "a server uid far from a single uid", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001}, euid: 1000},
		{name: "the single uid, count unset", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001}, euid: 2001, want: true},
		{name: "the single uid, count one", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 1}, euid: 2001, want: true},
		{name: "a zero count is one uid, not a range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001}, euid: 2002},
		{name: "the first uid of a range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 2001, want: true},
		{name: "a middle uid of a range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 2003, want: true},
		{name: "the last uid of a range", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}, euid: 2004, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether an error comes back, that it unwraps to
			// errChildRangeHoldsServerUID, and that its text names runtime.childUid.
			t.Parallel()

			err := refuseServerUIDInChildRange(tt.rt, tt.euid)

			if !tt.want {
				if err != nil {
					t.Errorf("refuseServerUIDInChildRange(%+v, %d) = %v, want nil", tt.rt, tt.euid, err)
				}
				return
			}
			if !errors.Is(err, errChildRangeHoldsServerUID) {
				t.Fatalf("refuseServerUIDInChildRange(%+v, %d) = %v, want an error unwrapping to "+
					"errChildRangeHoldsServerUID: a child running as the server itself defeats the "+
					"uid separation", tt.rt, tt.euid, err)
			}
			if !strings.Contains(err.Error(), "runtime.childUid") {
				t.Errorf("error = %q, want it to name runtime.childUid", err)
			}
		})
	}
}

// TestRunRefusesAChildRangeHoldingTheServerUID covers scenario 3. It hands run
// the process's own uid through a private environment and binds no listener;
// run refuses before it installs any process-global state, so nothing leaks
// into the tests beside it.
func TestRunRefusesAChildRangeHoldingTheServerUID(t *testing.T) {
	euid := os.Geteuid()
	if euid <= 0 {
		t.Skip("a root server's uid is in no child range; the range starts above zero")
	}
	uid := strconv.Itoa(euid)
	env := map[string]string{
		"MEDIAPLAYER_RUNTIME_CHILD_UID": uid,
		"MEDIAPLAYER_RUNTIME_CHILD_GID": uid,
	}
	lookup := func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}

	var stdout, stderr syncBuffer
	err := run(t.Context(),
		[]string{"--http-addr", "127.0.0.1:0", "--data-dir", filepath.Join(t.TempDir(), "data")},
		lookup, &stdout, &stderr, func(net.Addr) {
			t.Error("the listener was bound although the child uid is the server's own")
		})

	// Attributes checked: run's error unwraps to the sentinel, and ready never ran.
	if !errors.Is(err, errChildRangeHoldsServerUID) {
		t.Fatalf("run() = %v, want an error unwrapping to errChildRangeHoldsServerUID (stderr: %s)",
			err, stderr.String())
	}
}
