// Tests for the boot refusal of a child uid range that holds one of the
// server's own uids (#1170, #1207).
//
// The per-uid kill helper (#1112) ends a lease by killing every process of the
// leased uid. Were that uid the server's own, the helper, and any media child,
// would run as the server itself, so the helper's kill would take the server
// down and a decoder exploit would own the process holding the admin token.
// kill(2) matches a target by its real or saved uid as well as its effective
// one (#1207), so a server whose real or saved uid is in the range is just as
// exposed as one whose effective uid is. config.Validate cannot see the
// process's uids, so main refuses.
//
// Scenarios:
//  1. refuseServerUIDInChildRange, a table — checks: nil when no child identity
//     is set, nil for a root server (uid 0 is never in a range, which starts
//     above zero), nil when all three uids are zero, nil for an effective uid
//     just below, just above and far from the range, nil when real, effective
//     and saved are all outside it, and an error unwrapping to
//     errChildRangeHoldsServerUID for an effective uid equal to the single uid,
//     to the first uid, to the last uid and to a middle uid of a range, a zero
//     count meaning the single uid ChildUID, and for a real or a saved uid in
//     the range, its first or its last uid included, while the effective uid is
//     outside it
//  2. The refusal's text — checks: it names runtime.childUid, so an operator
//     reading the add-on log knows what to change, and the uid value and the
//     kind (real, effective or saved) of the first uid found in the range,
//     checked in the order real, effective, saved
//  3. parseProcStatusUIDs, a table — checks: the real, effective and saved uids
//     of the Uid: line of /proc/self/status content, with the fs uid ignored and
//     three fields enough, and an error for empty content, content without a
//     Uid: line, a line of fewer than three fields, and a field that is not a
//     non-negative integer
//  4. run — checks: with the child identity set to the test process's own uid,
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

	// rangeOfFour is the child uids 2001 through 2004.
	rangeOfFour := config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4}
	// singleUID is the one child uid 2001, the count unset.
	singleUID := config.Runtime{ChildUID: 2001, ChildGID: 2001}

	tests := []struct {
		// name is the subtest's name.
		name string
		// rt is the runtime configuration.
		rt config.Runtime
		// uids stands in for the process's real, effective and saved uids.
		uids serverUIDs
		// want is whether the check must refuse.
		want bool
		// wantKind, when set, is the kind word the refusal must name: real,
		// effective or saved.
		wantKind string
		// wantUID, when non-zero, is the uid value the refusal must name.
		wantUID int
	}{
		{name: "no child identity", rt: config.Runtime{}, uids: serverUIDs{Real: 1000, Effective: 1000, Saved: 1000}},
		{name: "no child identity, every uid would be in a range", rt: config.Runtime{}, uids: serverUIDs{Real: 2001, Effective: 2001, Saved: 2001}},
		{name: "a root server", rt: rangeOfFour, uids: serverUIDs{Effective: 0}},
		{name: "all three uids zero", rt: rangeOfFour, uids: serverUIDs{Real: 0, Effective: 0, Saved: 0}},
		{name: "a server uid below the range", rt: rangeOfFour, uids: serverUIDs{Effective: 2000}},
		{name: "a server uid above the range", rt: rangeOfFour, uids: serverUIDs{Effective: 2005}},
		{name: "a server uid far from a single uid", rt: singleUID, uids: serverUIDs{Effective: 1000}},
		{name: "all three uids outside the range", rt: rangeOfFour, uids: serverUIDs{Real: 2000, Effective: 1000, Saved: 2005}},
		{name: "the single uid, count unset", rt: singleUID, uids: serverUIDs{Effective: 2001}, want: true},
		{name: "the single uid, count one", rt: config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 1}, uids: serverUIDs{Effective: 2001}, want: true},
		{name: "a zero count is one uid, not a range", rt: singleUID, uids: serverUIDs{Effective: 2002}},
		{name: "the first uid of a range", rt: rangeOfFour, uids: serverUIDs{Effective: 2001}, want: true},
		{name: "a middle uid of a range", rt: rangeOfFour, uids: serverUIDs{Effective: 2003}, want: true, wantKind: "effective", wantUID: 2003},
		{name: "the last uid of a range", rt: rangeOfFour, uids: serverUIDs{Effective: 2004}, want: true},
		{name: "a real uid in the range, effective outside", rt: rangeOfFour, uids: serverUIDs{Real: 2002, Effective: 1000, Saved: 1000}, want: true, wantKind: "real", wantUID: 2002},
		{name: "a saved uid in the range, effective outside", rt: rangeOfFour, uids: serverUIDs{Real: 1000, Effective: 1000, Saved: 2003}, want: true, wantKind: "saved", wantUID: 2003},
		{name: "a real uid at the first uid of the range", rt: rangeOfFour, uids: serverUIDs{Real: 2001, Effective: 1000, Saved: 1000}, want: true, wantKind: "real"},
		{name: "a real uid at the last uid of the range", rt: rangeOfFour, uids: serverUIDs{Real: 2004, Effective: 1000, Saved: 1000}, want: true, wantKind: "real"},
		{name: "a saved uid at the first uid of the range", rt: rangeOfFour, uids: serverUIDs{Real: 1000, Effective: 1000, Saved: 2001}, want: true, wantKind: "saved"},
		{name: "a saved uid at the last uid of the range", rt: rangeOfFour, uids: serverUIDs{Real: 1000, Effective: 1000, Saved: 2004}, want: true, wantKind: "saved"},
		{name: "a real uid in a single uid range, root effective", rt: singleUID, uids: serverUIDs{Real: 2001, Effective: 0, Saved: 0}, want: true, wantKind: "real"},
		{name: "a saved uid in a single uid range, root real and effective", rt: singleUID, uids: serverUIDs{Real: 0, Effective: 0, Saved: 2001}, want: true, wantKind: "saved"},
		{name: "all three in the range names the real uid first", rt: rangeOfFour, uids: serverUIDs{Real: 2002, Effective: 2003, Saved: 2001}, want: true, wantKind: "real", wantUID: 2002},
		{name: "effective and saved in the range names the effective uid", rt: rangeOfFour, uids: serverUIDs{Real: 1000, Effective: 2003, Saved: 2002}, want: true, wantKind: "effective", wantUID: 2003},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether an error comes back, that it unwraps to
			// errChildRangeHoldsServerUID, that its text names runtime.childUid,
			// and, where the case sets them, the kind word and the uid value.
			t.Parallel()

			err := refuseServerUIDInChildRange(tt.rt, tt.uids)

			if !tt.want {
				if err != nil {
					t.Errorf("refuseServerUIDInChildRange(%+v, %+v) = %v, want nil", tt.rt, tt.uids, err)
				}
				return
			}
			if !errors.Is(err, errChildRangeHoldsServerUID) {
				t.Fatalf("refuseServerUIDInChildRange(%+v, %+v) = %v, want an error unwrapping to "+
					"errChildRangeHoldsServerUID: kill(2) matches real and saved uids too, so a child "+
					"leased any of them can be signalled as the server", tt.rt, tt.uids, err)
			}
			if !strings.Contains(err.Error(), "runtime.childUid") {
				t.Errorf("error = %q, want it to name runtime.childUid", err)
			}
			if tt.wantKind != "" && !strings.Contains(err.Error(), tt.wantKind) {
				t.Errorf("error = %q, want it to name the %s uid", err, tt.wantKind)
			}
			if tt.wantUID != 0 && !strings.Contains(err.Error(), strconv.Itoa(tt.wantUID)) {
				t.Errorf("error = %q, want it to name the uid %d", err, tt.wantUID)
			}
		})
	}
}

// TestParseProcStatusUIDs covers scenario 3.
func TestParseProcStatusUIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// status is the /proc/self/status content handed to the parser.
		status string
		// want is the uids the parser must return when wantErr is false.
		want serverUIDs
		// wantErr is whether the parser must fail.
		wantErr bool
	}{
		{
			name:   "a full status file",
			status: "Name:\tmediaserver\nUmask:\t0022\nState:\tS (sleeping)\nPid:\t42\nPPid:\t1\nUid:\t1000\t1001\t1002\t1003\nGid:\t100\t100\t100\t100\n",
			want:   serverUIDs{Real: 1000, Effective: 1001, Saved: 1002},
		},
		{
			name:   "a root process",
			status: "Name:\tmediaserver\nUid:\t0\t0\t0\t0\nGid:\t0\t0\t0\t0\n",
			want:   serverUIDs{},
		},
		{
			name:   "the Uid line is the last line, without a newline",
			status: "Name:\tmediaserver\nUid:\t2001\t1000\t2004\t1000",
			want:   serverUIDs{Real: 2001, Effective: 1000, Saved: 2004},
		},
		{
			name:   "three fields, no fs uid, are enough",
			status: "Uid:\t1000\t1001\t1002\n",
			want:   serverUIDs{Real: 1000, Effective: 1001, Saved: 1002},
		},
		{
			name:   "the largest uid a uint32 holds",
			status: "Uid:\t4294967295\t4294967295\t4294967295\t4294967295\n",
			want:   serverUIDs{Real: 4294967295, Effective: 4294967295, Saved: 4294967295},
		},
		{name: "empty content", status: "", wantErr: true},
		{name: "no Uid line", status: "Name:\tmediaserver\nGid:\t100\t100\t100\t100\n", wantErr: true},
		{name: "a Uid line with no fields", status: "Uid:\n", wantErr: true},
		{name: "a Uid line of two fields", status: "Uid:\t1000\t1001\n", wantErr: true},
		{name: "a field that is not a number", status: "Uid:\t1000\tabc\t1002\t1003\n", wantErr: true},
		{name: "a negative field", status: "Uid:\t1000\t1001\t-1\t1003\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether an error comes back, and the Real,
			// Effective and Saved fields of the result.
			t.Parallel()

			got, err := parseProcStatusUIDs(tt.status)

			if tt.wantErr {
				if err == nil {
					t.Errorf("parseProcStatusUIDs(%q) = %+v, nil; want an error", tt.status, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseProcStatusUIDs(%q) error = %v, want nil", tt.status, err)
			}
			if got != tt.want {
				t.Errorf("parseProcStatusUIDs(%q) = %+v, want %+v", tt.status, got, tt.want)
			}
		})
	}
}

// TestRunRefusesAChildRangeHoldingTheServerUID covers scenario 4. It hands run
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
