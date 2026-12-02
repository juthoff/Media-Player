//go:build linux

// Tests that a /proc mounted with hidepid=2 (invisible) or hidepid=4
// (ptraceable) makes the released-uid scan fail closed (#1224).
//
// uidHasLiveProcess lists /proc and reads each status, so on such a mount it
// cannot see the processes of other uids and would report every uid clean. The
// option is read from the /proc mount's superblock options in
// /proc/self/mountinfo, through the readMountinfo seam, so the scenarios run on
// any linux host and as any user.
//
// Package media, not media_test: procHidesOtherUIDs, readMountinfo and
// uidHasLiveProcess are unexported.
//
// Scenarios:
//  1. procHidesOtherUIDs reads the /proc mount's hidepid option — a table over
//     mountinfo text. checks: true for hidepid=2, invisible, 4 and ptraceable;
//     false for no option, hidepid=0, off, 1 and noaccess (hidepid=1 only
//     refuses the reads, which uidHasLiveProcess already fails closed on), no
//     /proc mount at all, a /proc/sys mount or a non-proc filesystem at /proc
//     carrying the option, and the option only among the per-mount options; the
//     last /proc mount wins, whichever way round the two lines are
//  2. uidHasLiveProcess refuses to scan a hidden /proc — readMountinfo replaced.
//     checks: an error wrapping errProcHidesUIDs for a mount with hidepid=2, and
//     an error for a mountinfo that cannot be read (fail closed); the scan
//     goes ahead for a clean mount
//  3. enableDescendantSweep says so at ERROR when /proc hides other uids —
//     readMountinfo replaced, the subreaper and children seams stubbed as
//     sweep_linux_test.go does. checks: the log names hidepid and the sweep is
//     still turned on, since the server runs fine and only its release checks
//     fail
package media

import (
	"errors"
	"strings"
	"syscall"
	"testing"
)

// mountinfoWith returns two mountinfo lines around a /proc mount whose
// superblock options are superOpts, so a case names only what it varies.
func mountinfoWith(superOpts string) string {
	return "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
		"23 22 0:21 / /proc rw,nosuid,nodev,noexec,relatime shared:12 - proc proc " + superOpts + "\n" +
		"24 23 0:21 /sys /proc/sys ro,nosuid shared:12 - proc proc rw\n"
}

// TestProcHidesOtherUIDs covers scenario 1 in the file header.
func TestProcHidesOtherUIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// mountinfo is the /proc/self/mountinfo text read.
		mountinfo string
		// want is whether other uids are hidden.
		want bool
	}{
		{name: "hidepid=2", mountinfo: mountinfoWith("rw,hidepid=2"), want: true},
		{name: "hidepid=invisible", mountinfo: mountinfoWith("rw,hidepid=invisible"), want: true},
		{name: "hidepid=4", mountinfo: mountinfoWith("rw,hidepid=4"), want: true},
		{name: "hidepid=ptraceable", mountinfo: mountinfoWith("rw,hidepid=ptraceable,gid=100"), want: true},
		{name: "no hidepid option", mountinfo: mountinfoWith("rw")},
		{name: "hidepid=0", mountinfo: mountinfoWith("rw,hidepid=0")},
		{name: "hidepid=off", mountinfo: mountinfoWith("rw,hidepid=off")},
		{name: "hidepid=1", mountinfo: mountinfoWith("rw,hidepid=1")},
		{name: "hidepid=noaccess", mountinfo: mountinfoWith("rw,hidepid=noaccess")},
		{name: "no /proc mount", mountinfo: "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,hidepid=2\n"},
		{
			name:      "only /proc/sys carries the option",
			mountinfo: "23 22 0:21 / /proc rw - proc proc rw\n24 23 0:21 /sys /proc/sys ro - proc proc rw,hidepid=2\n",
		},
		{name: "a non-proc filesystem at /proc", mountinfo: "23 22 0:21 / /proc rw - tmpfs tmpfs rw,hidepid=2\n"},
		{name: "the option only among the per-mount options", mountinfo: "23 22 0:21 / /proc rw,hidepid=2 - proc proc rw\n"},
		{
			name:      "a later /proc mount without the option wins",
			mountinfo: "23 22 0:21 / /proc rw - proc proc rw,hidepid=2\n30 22 0:30 / /proc rw - proc proc rw\n",
		},
		{
			name:      "a later /proc mount with the option wins",
			mountinfo: "23 22 0:21 / /proc rw - proc proc rw\n30 22 0:30 / /proc rw - proc proc rw,hidepid=2\n",
			want:      true,
		},
		{name: "an empty file", mountinfo: ""},
		{name: "a line with no separator", mountinfo: "garbage /proc\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the verdict.
			t.Parallel()

			if got := procHidesOtherUIDs([]byte(tc.mountinfo)); got != tc.want {
				t.Errorf("procHidesOtherUIDs(%q) = %v, want %v", tc.mountinfo, got, tc.want)
			}
		})
	}
}

// replaceMountinfo makes readMountinfo return raw, err until the test ends.
// Callers are not parallel: it swaps a package-level seam.
func replaceMountinfo(t *testing.T, raw string, err error) {
	t.Helper()
	orig := readMountinfo
	t.Cleanup(func() { readMountinfo = orig })
	readMountinfo = func() ([]byte, error) { return []byte(raw), err }
}

// unusedUID is a uid no process of the test host holds, so a scan that does go
// ahead reports it clean.
const unusedUID = 4294967290

// TestUIDHasLiveProcessRefusesAHiddenProc covers scenario 2 in the file header.
func TestUIDHasLiveProcessRefusesAHiddenProc(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// mountinfo and readErr are what readMountinfo returns.
		mountinfo string
		readErr   error
		// wantHidden is whether the error must wrap errProcHidesUIDs.
		wantHidden bool
		// wantErr is whether the scan must fail at all.
		wantErr bool
	}{
		{name: "hidepid=2", mountinfo: mountinfoWith("rw,hidepid=2"), wantHidden: true, wantErr: true},
		{name: "mountinfo unreadable", readErr: syscall.EIO, wantErr: true},
		{name: "a clean mount", mountinfo: mountinfoWith("rw")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error and its sentinel, and that a clean
			// mount reports an unused uid clean.
			replaceMountinfo(t, tc.mountinfo, tc.readErr)

			live, err := uidHasLiveProcess(unusedUID)

			if (err != nil) != tc.wantErr {
				t.Fatalf("uidHasLiveProcess() error = %v, want an error: %v", err, tc.wantErr)
			}
			if errors.Is(err, errProcHidesUIDs) != tc.wantHidden {
				t.Errorf("uidHasLiveProcess() error = %v, want it to wrap errProcHidesUIDs: %v", err, tc.wantHidden)
			}
			if live {
				t.Errorf("uidHasLiveProcess() = true for uid %d, which nothing holds", uint32(unusedUID))
			}
		})
	}
}

// TestEnableDescendantSweepLogsAHiddenProc covers scenario 3 in the file
// header.
func TestEnableDescendantSweepLogsAHiddenProc(t *testing.T) {
	origSub, origChildren := setSubreaper, readChildren
	t.Cleanup(func() {
		setSubreaper, readChildren = origSub, origChildren
		sweep.mu.Lock()
		sweep.on, sweep.logger = false, nil
		sweep.mu.Unlock()
	})
	setSubreaper = func(uintptr) syscall.Errno { return 0 }
	readChildren = func(string) ([]byte, error) { return nil, nil }
	replaceMountinfo(t, mountinfoWith("rw,hidepid=2"), nil)
	logger, logged := warningRecorder()

	on := enableDescendantSweep(logger)

	if !on {
		t.Error("enableDescendantSweep() = false, want the sweep on: the server runs, only its release checks fail")
	}
	if got := logged(); !strings.Contains(got, "hidepid") || !strings.Contains(got, "ERROR") {
		t.Errorf("log = %q, want an ERROR naming hidepid", got)
	}
}
