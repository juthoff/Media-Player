//go:build unix

// Tests that the startup self-checks prove every uid of the child range (#1161).
//
// Each self-check runs a child, and under a pool that leases the lowest free uid
// a boot-time check always ran as the range's first uid, so a user-namespace
// uid_map covering that uid only passed boot and failed mid-scan. The checks now
// run once per uid of the range, each pinned to one uid by a UIDCount 1 identity
// that passes through the pool without waiting (uidlease.go).
//
// A non-root test cannot start a child under another uid: a Credential makes the
// fork fail with EPERM. So the per-uid fan-out is pinned at the helper, with a
// check that records the identity it was handed, and each entry point is pinned
// to go through that helper by the error it returns off root, which names the
// first uid of the range. What a child under each uid really does is scenario 5,
// root on linux only.
//
// Package media, not media_test: eachChildUID and the self-check runners are
// unexported.
//
// Scenarios:
//  1. eachChildUID runs the check once per uid of a range — 2001..2004.
//     checks: the identities handed over are 2001, 2002, 2003, 2004 in order,
//     each with the range's GID and UIDCount 1
//  2. a failure names the uid and stops the loop — a check failing for 2003
//     only. checks: the error unwraps to the check's own error and its text
//     names uid 2003; the check was never run for 2004
//  3. a single uid or no identity runs once, unchanged — nil, UIDCount 0 and 1.
//     checks: one run; the identity handed over is the one passed in (nil for
//     nil); a failure comes back as the check's own error, not wrapped
//  4. the refusing entry points go through the helper — verifyProbeArgv,
//     verifyExtractArgv, verifyConvertArgv, verifyPosterArgv and the three
//     memory-ceiling checks,
//     off root with a range. checks: the error text names uid 2001, the first
//     the child could not be started as
//  5. a real child runs as every uid — root on linux only. New with a fake
//     ffprobe that logs id -u, which runs the argv check and then the
//     descriptor check. checks: the log holds the four uids of the range once
//     per check, argv check first; with the fake failing for 2003 only, New
//     fails with an error that unwraps to ErrProbeArgvRejected and names 2003,
//     and the log stops there
//
// Out of scope:
//   - verifyProbeDescriptor and verifyExtractDescriptor off root: both let a
//     child that never started through (verifyProbeArgv, run first as the same
//     identity, refuses it), so no error names the uid. Scenario 5 proves the
//     probe-side one runs per uid.
//   - The runners' own behaviour per run: selfcheck_test.go, runselfcheck_test.go
//     and descriptorconfirm_test.go.
//   - Probe's descriptor confirmation, which hands checkProbeDescriptor its
//     already-leased single uid and so runs once: uidleasecallers_test.go.
package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
)

// errSelfCheckUIDStub is what the recording checks return for the uid they are
// told to fail.
var errSelfCheckUIDStub = errors.New("stub self-check refused")

// TestEachChildUIDRunsOncePerUID covers scenario 1 in the file header.
func TestEachChildUIDRunsOncePerUID(t *testing.T) {
	runAs := &Identity{UID: 2001, GID: 3001, UIDCount: 4}
	var got []Identity

	err := eachChildUID(runAs, func(id *Identity) error {
		got = append(got, *id)
		return nil
	})

	if err != nil {
		t.Fatalf("eachChildUID() = %v, want nil", err)
	}
	var want []Identity
	for uid := uint32(2001); uid <= 2004; uid++ {
		want = append(want, Identity{UID: uid, GID: 3001, UIDCount: 1})
	}
	if !slices.Equal(got, want) {
		t.Errorf("identities handed to the check = %+v, want %+v", got, want)
	}
}

// TestEachChildUIDNamesTheFailingUID covers scenario 2 in the file header.
func TestEachChildUIDNamesTheFailingUID(t *testing.T) {
	runAs := &Identity{UID: 2001, GID: 3001, UIDCount: 4}
	var ran []uint32

	err := eachChildUID(runAs, func(id *Identity) error {
		ran = append(ran, id.UID)
		if id.UID == 2003 {
			return errSelfCheckUIDStub
		}
		return nil
	})

	if !errors.Is(err, errSelfCheckUIDStub) {
		t.Fatalf("eachChildUID() = %v, want an error unwrapping to the check's own", err)
	}
	if !strings.Contains(err.Error(), "2003") {
		t.Errorf("eachChildUID() = %q, want it to name uid 2003", err)
	}
	if want := []uint32{2001, 2002, 2003}; !slices.Equal(ran, want) {
		t.Errorf("the check ran for uids %v, want %v: a failure stops the loop", ran, want)
	}
}

// TestEachChildUIDSingleUIDRunsOnce covers scenario 3 in the file header.
func TestEachChildUIDSingleUIDRunsOnce(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// runAs is the identity the loop is given.
		runAs *Identity
	}{
		{name: "no identity", runAs: nil},
		{name: "UIDCount 0", runAs: &Identity{UID: 2001, GID: 3001, UIDCount: 0}},
		{name: "UIDCount 1", runAs: &Identity{UID: 2001, GID: 3001, UIDCount: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the run count, the identity handed over, and
			// that a failure is returned as the check's own error.
			var handed []*Identity

			err := eachChildUID(tc.runAs, func(id *Identity) error {
				handed = append(handed, id)
				return errSelfCheckUIDStub
			})

			if err != errSelfCheckUIDStub {
				t.Errorf("eachChildUID() = %v, want the check's own error, unwrapped", err)
			}
			if len(handed) != 1 || handed[0] != tc.runAs {
				t.Errorf("the check was handed %v, want exactly one run with %p", handed, tc.runAs)
			}
		})
	}
}

// TestEverySelfCheckGoesThroughEveryUID covers scenario 4 in the file header.
func TestEverySelfCheckGoesThroughEveryUID(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("skipping: as root the child starts under every uid, so there is no failure to name")
	}
	runAs := &Identity{UID: 2001, GID: 2001, UIDCount: 4}
	binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
	tr := trampoline{self: binary, limit: 1 << 30}

	tests := []struct {
		// name is the subtest's name.
		name string
		// run drives the entry point as runAs.
		run func(ctx context.Context) error
	}{
		{"verifyProbeArgv", func(ctx context.Context) error { return verifyProbeArgv(ctx, binary, discardLogger(), runAs) }},
		{"verifyExtractArgv", func(ctx context.Context) error { return verifyExtractArgv(ctx, binary, discardLogger(), runAs) }},
		{"verifyConvertArgv", func(ctx context.Context) error { return verifyConvertArgv(ctx, binary, discardLogger(), runAs) }},
		{"verifyPosterArgv", func(ctx context.Context) error { return verifyPosterArgv(ctx, binary, discardLogger(), runAs) }},
		{"verifyProbeMemoryCeiling", func(ctx context.Context) error {
			return verifyProbeMemoryCeiling(ctx, tr, binary, discardLogger(), runAs)
		}},
		{"verifyExtractMemoryCeiling", func(ctx context.Context) error {
			return verifyExtractMemoryCeiling(ctx, tr, binary, discardLogger(), runAs)
		}},
		{"verifyConvertMemoryCeiling", func(ctx context.Context) error {
			return verifyConvertMemoryCeiling(ctx, tr, binary, discardLogger(), runAs)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error text names the first uid.
			err := tc.run(t.Context())

			if err == nil || !strings.Contains(err.Error(), "2001") {
				t.Errorf("%s() = %v, want an error naming uid 2001: it must run per uid of the range", tc.name, err)
			}
		})
	}
}

// TestNewProvesEveryUIDOfTheRange covers scenario 5 in the file header.
func TestNewProvesEveryUIDOfTheRange(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("skipping: a child under another uid is only staged on linux, this is %s", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		t.Skip("skipping: only root can start a child under another uid")
	}
	id, err := exec.LookPath("id")
	if err != nil {
		t.Fatalf("no id binary to record the child's uid with: %v", err)
	}
	runAs := &Identity{UID: 2001, GID: 2001, UIDCount: 4}

	tests := []struct {
		// name is the subtest's name.
		name string
		// failUID is the uid the fake refuses, or 0 for none.
		failUID uint32
		// wantUIDs is the uids the log must hold, one line per run in order.
		wantUIDs []string
	}{
		{name: "every uid passes", wantUIDs: []string{
			"2001", "2002", "2003", "2004", // the argv check
			"2001", "2002", "2003", "2004", // the descriptor check
		}},
		{name: "a failing uid fails construction and names it", failUID: 2003, wantUIDs: []string{"2001", "2002", "2003"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the uids the fake saw, and New's error.
			binDir := t.TempDir()
			for _, dir := range []string{filepath.Dir(binDir), binDir} {
				if err := os.Chmod(dir, 0o755); err != nil {
					t.Fatalf("chmod 0755 on %s: %v", dir, err)
				}
			}
			if err := os.Chmod(binDir, 0o777); err != nil {
				t.Fatalf("chmod 0777 on %s: %v", binDir, err)
			}
			binary := filepath.Join(binDir, "ffprobe")
			runLog := filepath.Join(binDir, "runs.log")
			// Created here, world-writable, and not by the fake's first run: that run is
			// uid 2001, so under the usual 022 umask it would own a 0644 file the other
			// uids of the range cannot append to, and their runs would vanish from the
			// log (#1234). An explicit Chmod, as WriteFile's mode is cut by the umask.
			if err := os.WriteFile(runLog, nil, 0o666); err != nil {
				t.Fatalf("creating the run log %s: %v", runLog, err)
			}
			if err := os.Chmod(runLog, 0o666); err != nil {
				t.Fatalf("chmod 0666 on %s: %v", runLog, err)
			}
			// Single-quoted paths: t.TempDir and LookPath put no apostrophe in one.
			script := "#!/bin/sh\n" +
				"uid=\"$('" + id + "' -u)\"\n" +
				"printf '%s\\n' \"$uid\" >> '" + runLog + "'\n" +
				"if [ \"$uid\" = '" + fmt.Sprint(tc.failUID) + "' ]; then\n" +
				"\techo refused >&2\n" +
				"\texit 1\n" +
				"fi\n" +
				"exit 0\n"
			fakeexec.WriteScript(t, binary, []byte(script))

			_, err := New(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})

			raw, readErr := os.ReadFile(runLog)
			if readErr != nil {
				t.Fatalf("reading the fake's run log: %v", readErr)
			}
			seen := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if !slices.Equal(seen, tc.wantUIDs) {
				t.Errorf("the fake ran as uids %v, want %v (New() = %v)", seen, tc.wantUIDs, err)
			}
			if tc.failUID == 0 {
				if err != nil {
					t.Errorf("New() = %v, want a Prober", err)
				}
				return
			}
			if !errors.Is(err, ErrProbeArgvRejected) || !strings.Contains(err.Error(), fmt.Sprint(tc.failUID)) {
				t.Errorf("New() = %v, want ErrProbeArgvRejected naming uid %d", err, tc.failUID)
			}
		})
	}
}
