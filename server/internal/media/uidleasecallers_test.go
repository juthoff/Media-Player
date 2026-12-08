//go:build unix

// Tests that every exec site leases its child's uid from childUIDs (#1157).
//
// uidlease_test.go pins the pool itself; this file pins its callers. A runAs
// whose UIDCount is above 1 names a range, and each child must run as one uid
// of it that no other running child holds: Probe takes its lease before the
// pre-fork readability check and holds it until it returns. The check itself
// does not follow the lease: it judges every uid of the range (#1158), so the
// verdict on a file never depends on which uid a run happened to get;
// runFFmpeg (Thumbnailer, SubtitleConverter, whose childCmd runs inside
// runCaptured), runAndReportSelfCheck (behind runSelfCheck and
// runTrampolineSelfCheck) and runDescriptorSelfCheck lease right before
// childCmd and release once their child is done.
//
// Probe hands its leased identity, UIDCount 1, to checkProbeDescriptor, the
// #784 confirmation it runs after a descriptor failure, so the confirmation's
// own runDescriptorSelfCheck lease passes straight through the pool: asking
// the pool for a second uid while Probe still holds its first would wait
// behind every other run, and a wait that outlasts the deadline reads as a
// broken /dev/fd and stops the whole root.
//
// What a non-root test can observe: a Credential makes the fork fail with
// EPERM (setgroups is called for any Credential), so no child under a leased
// uid ever runs off root, and an ffprobe that never ran cannot report the
// descriptor failure the confirmation follows. The lease is observed instead
// through the verdict Probe reaches from it, and through a full pool, which a
// caller that leases waits on until its context ends. The confirmation path
// is scenario 6, root on linux only.
//
// Package media, not media_test: childUIDs, the self-check runners and
// runFFmpeg are unexported. Every test swaps childUIDs for a fresh pool
// (swapChildUIDs) and so none calls t.Parallel: the swap is process-wide.
//
// Scenarios:
//  1. Probe judges readability against every uid of the range, not the leased
//     one (#1158) — a file owned by this process, a runAs range {euid-1,
//     euid}, run once with the pool empty (euid-1 is leased) and once with
//     euid-1 held by the test (euid, the owner, is leased). checks: a 0600
//     file makes the error unwrap to ErrNotReadableByChild in both runs; a
//     0644 file, and a 0640 file whose group is the runAs GID, do not; with
//     an empty pool the pool hands euid-1 out again afterwards. Skipped for
//     euid 0 or 1, where euid-1 is root or wraps
//  2. every caller waits for a free uid — Probe, Extract, ConvertSidecar,
//     runSelfCheck, runTrampolineSelfCheck and runDescriptorSelfCheck with
//     every uid of the range held by the test and a short deadline. checks,
//     per caller: the error unwraps to context.DeadlineExceeded, and the fake
//     binary recorded no argv, so no child was started
//  3. every caller returns its uid — the same callers with one uid of the
//     range free, called twice. checks, per caller: neither call's error
//     unwraps to context.DeadlineExceeded (a leaked lease would make the
//     second wait), and the test can lease the free uid afterwards
//  4. a Probe lease wait ends with the probe's context — every uid held, the
//     file refusable under the range's own uids. checks, for a caller that
//     cancels and for Options.Timeout passing: the error unwraps to
//     context.Canceled or context.DeadlineExceeded respectively, not to
//     ErrNotReadableByChild nor to *ProbeError, and the fake recorded no argv
//  5. a single uid or no identity is not leased — every uid of a range held
//     by the test. checks: Probe with no RunAs succeeds and its fake records
//     its argv; Probe, Extract and runDescriptorSelfCheck under UIDCount 1
//     and 0 of the same first uid return an error that does not unwrap to
//     context.DeadlineExceeded. runDescriptorSelfCheck under UIDCount 1 is
//     the pool-level half of scenario 6: it is what Probe's confirmation runs
//     as
//  6. Probe's descriptor confirmation runs under Probe's own lease — root on
//     linux only, since it needs a child that actually runs under a leased
//     uid. A range of two, the lower uid held by the test, so Probe leases the
//     upper one and the range is then full; a fake ffprobe that fails its
//     first run with the descriptor failure and answers every later run.
//     checks: the fake logged exactly two runs, both under the upper uid;
//     the error unwraps to ErrNotReadableByChild and fs.ErrPermission and not
//     to ErrProbeDescriptorUnusable nor context.DeadlineExceeded; and the
//     pool hands the upper uid out again afterwards. Falsified by a
//     confirmation that asks the pool for the range: it would wait on the
//     full range until the probe's deadline, run the fake once, and keep
//     ErrProbeDescriptorUnusable
//
// Out of scope:
//   - Scenario 6 off root, faked: the probe's own fork is refused under a
//     Credential, so it returns a start error rather than the descriptor
//     failure, and checkProbeDescriptor is never reached. Not staged with a
//     seam either, since the claim is what the kernel ran the child as. CI's
//     test job runs as the non-root runner user, so scenario 6 skips there
//     and runs only on a root linux host or container.
//   - Probe releasing its lease on every return path: covered by scenario 3
//     for the paths a non-root test reaches, and by scenario 6's final lease
//     for the confirmation path.
//   - The pool's own semantics (lowest free first, waking, idempotent
//     release): uidlease_test.go.
package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
)

// callerWait is the deadline a caller gets when it is expected to wait on a
// full pool: long enough for everything before the lease, short so the suite
// stays fast.
const callerWait = 300 * time.Millisecond

// leaseRange is the runAs range scenarios 2 to 5 lease from: two uids no test
// file is owned by, so readableBy decides by the other bits alone.
var leaseRange = Identity{UID: 61000, GID: 61000, UIDCount: 2}

// errLeaseSelfCheck is the rejectedErr the self-check runners are handed.
var errLeaseSelfCheck = errors.New("lease self-check rejected")

// probeDocument is a valid ffprobe answer, so a probe whose fake runs
// succeeds.
const probeDocument = `{"format":{"format_name":"matroska,webm"},"streams":[]}`

// swapChildUIDs replaces childUIDs with a fresh pool for the rest of t and
// returns it, restoring the process-wide one at cleanup.
func swapChildUIDs(t *testing.T) *uidPool {
	t.Helper()

	saved := childUIDs
	pool := newUIDPool()
	childUIDs = pool
	t.Cleanup(func() { childUIDs = saved })
	return pool
}

// stageReadableRoot is stageExecSiteRoot with both files made 0644, so the
// pre-fork readableBy check passes for any uid and a probe reaches its fork.
func stageReadableRoot(t *testing.T) string {
	t.Helper()

	root := stageExecSiteRoot(t)
	for _, name := range []string{"film.mp4", "film.srt"} {
		if err := os.Chmod(filepath.Join(root, name), 0o644); err != nil {
			t.Fatalf("chmod 0644 on %s: %v", name, err)
		}
	}
	return root
}

// requireNotStarted fails the test if the fake whose argv file is argvPath
// ever ran.
func requireNotStarted(t *testing.T, argvPath string) {
	t.Helper()

	if _, err := os.Stat(argvPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the fake recorded an argv at %s (stat: %v), want it never started: a caller "+
			"waiting for a uid must not fork", argvPath, err)
	}
}

// leaseCaller is one exec site driven through the entry point that reaches
// it, for scenarios 2 and 3.
type leaseCaller struct {
	// name is the caller, used as the subtest's name.
	name string
	// binaryName is what the fake is called.
	binaryName string
	// stdout is what the fake prints before it exits 0.
	stdout string
	// run drives the caller under ctx against binary as runAs, with its file
	// under root, and returns its error.
	run func(t *testing.T, ctx context.Context, root, binary string, runAs *Identity) error
}

// leaseCallers lists every exec site that must lease a uid.
func leaseCallers() []leaseCaller {
	return []leaseCaller{
		{
			name: "Probe", binaryName: "ffprobe", stdout: probeDocument,
			run: func(t *testing.T, ctx context.Context, root, binary string, runAs *Identity) error {
				t.Helper()
				p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("New() = %v, want a Prober", err)
				}
				_, err = p.Probe(ctx, root, "film.mp4")
				return err
			},
		},
		{
			name: "Thumbnailer.Extract", binaryName: "ffmpeg",
			run: func(t *testing.T, ctx context.Context, root, binary string, runAs *Identity) error {
				t.Helper()
				th, err := NewThumbnailerForTest(ThumbnailOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer", err)
				}
				_, err = th.Extract(ctx, root, "film.mp4", time.Minute, 0)
				return err
			},
		},
		{
			name: "SubtitleConverter.ConvertSidecar", binaryName: "ffmpeg",
			run: func(t *testing.T, ctx context.Context, root, binary string, runAs *Identity) error {
				t.Helper()
				c, err := NewSubtitleConverterForTest(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewSubtitleConverter() = %v, want a SubtitleConverter", err)
				}
				_, err = c.ConvertSidecar(ctx, root, "film.srt", "subrip")
				return err
			},
		},
		{
			name: "runSelfCheck", binaryName: "ffprobe",
			run: func(t *testing.T, ctx context.Context, _, binary string, runAs *Identity) error {
				t.Helper()
				return runSelfCheck(ctx, binary, []string{"-version"}, errLeaseSelfCheck, discardLogger(), runAs)
			},
		},
		{
			// The fake stands in for the trampoline's program, which is what
			// is exec'd; the binary it would wrap is never reached.
			name: "runTrampolineSelfCheck", binaryName: "trampoline",
			run: func(t *testing.T, ctx context.Context, root, binary string, runAs *Identity) error {
				t.Helper()
				tr := trampoline{self: binary, limit: 1 << 30}
				return runTrampolineSelfCheck(ctx, tr, filepath.Join(root, "ffprobe"), []string{"-version"},
					errLeaseSelfCheck, discardLogger(), runAs)
			},
		},
		{
			name: "runDescriptorSelfCheck", binaryName: "ffprobe",
			run: func(t *testing.T, ctx context.Context, _, binary string, runAs *Identity) error {
				t.Helper()
				_, _, _, err := runDescriptorSelfCheck(ctx, descriptorCheckContent, directBuild(binary), discardLogger(), runAs)
				return err
			},
		},
	}
}

// TestProbeJudgesReadabilityAgainstEveryUIDOfTheRange covers scenario 1 in the
// file header.
func TestProbeJudgesReadabilityAgainstEveryUIDOfTheRange(t *testing.T) {
	euid := os.Geteuid()
	if euid < 2 {
		t.Skipf("euid %d: the range below it would start at root or wrap, and root reads any mode", euid)
	}
	egid := uint32(os.Getegid())

	tests := []struct {
		// name is the subtest's name.
		name string
		// mode is the file's mode; the file is owned by this process (euid).
		mode os.FileMode
		// gid is the runAs GID: egid makes the range's other uid a group member.
		gid uint32
		// holdFirst is whether the test holds euid-1, so Probe must lease euid.
		holdFirst bool
		// wantNotReadable is whether Probe must refuse the file as unreadable.
		wantNotReadable bool
	}{
		{name: "a 0600 file is refused when the uid below the owner is leased", mode: 0o600, gid: leaseRange.GID, wantNotReadable: true},
		{name: "a 0600 file is refused when the owner's own uid is leased", mode: 0o600, gid: leaseRange.GID, holdFirst: true, wantNotReadable: true},
		{name: "a 0644 file is not refused when the uid below the owner is leased", mode: 0o644, gid: leaseRange.GID},
		{name: "a 0644 file is not refused when the owner's own uid is leased", mode: 0o644, gid: leaseRange.GID, holdFirst: true},
		{name: "a 0640 file in the range's group is not refused when the uid below the owner is leased", mode: 0o640, gid: egid},
		{name: "a 0640 file in the range's group is not refused when the owner's own uid is leased", mode: 0o640, gid: egid, holdFirst: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the error unwraps to
			// ErrNotReadableByChild, and the uid the pool hands out afterwards.
			runAs := &Identity{UID: uint32(euid - 1), GID: tc.gid, UIDCount: 2}
			pool := swapChildUIDs(t)
			if tc.holdFirst {
				held, release := mustLease(t, pool, runAs)
				defer release()
				if held.UID != runAs.UID {
					t.Fatalf("the test leased UID %d, want %d", held.UID, runAs.UID)
				}
			}
			root := stageExecSiteRoot(t) // owned by this process
			if err := os.Chmod(filepath.Join(root, "film.mp4"), tc.mode); err != nil {
				t.Fatalf("chmod %v: %v", tc.mode, err)
			}
			binary, _ := exitingBinary(t, "ffprobe", probeDocument, "", 0)
			p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}

			_, err = p.Probe(t.Context(), root, "film.mp4")

			if got := errors.Is(err, ErrNotReadableByChild); got != tc.wantNotReadable {
				t.Errorf("Probe() = %v; unwraps to ErrNotReadableByChild = %v, want %v: the file is "+
					"%#o and owned by uid %d, and the verdict must hold for every uid of the range "+
					"%d..%d, not the leased one",
					err, got, tc.wantNotReadable, tc.mode, euid, runAs.UID, runAs.UID+1)
			}
			if !tc.holdFirst {
				leased, release := mustLease(t, pool, runAs)
				defer release()
				if leased.UID != runAs.UID {
					t.Errorf("lease after Probe UID = %d, want %d: Probe kept its uid", leased.UID, runAs.UID)
				}
			}
		})
	}
}

// TestEveryCallerWaitsForAFreeUID covers scenario 2 in the file header.
func TestEveryCallerWaitsForAFreeUID(t *testing.T) {
	for _, tc := range leaseCallers() {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error unwraps to context.DeadlineExceeded,
			// and the fake recorded no argv.
			pool := swapChildUIDs(t)
			for range leaseRange.UIDCount {
				_, release := mustLease(t, pool, &leaseRange)
				defer release()
			}
			root := stageReadableRoot(t)
			binary, argvPath := exitingBinary(t, tc.binaryName, tc.stdout, "", 0)
			ctx, cancel := context.WithTimeout(t.Context(), callerWait)
			defer cancel()

			err := tc.run(t, ctx, root, binary, &leaseRange)

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s with every uid of %+v leased = %v, want an error unwrapping to "+
					"context.DeadlineExceeded: it must wait for a free uid until its context ends",
					tc.name, leaseRange, err)
			}
			requireNotStarted(t, argvPath)
		})
	}
}

// TestEveryCallerReturnsItsUID covers scenario 3 in the file header.
func TestEveryCallerReturnsItsUID(t *testing.T) {
	for _, tc := range leaseCallers() {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: neither call's error unwraps to
			// context.DeadlineExceeded, and the free uid can be leased after.
			pool := swapChildUIDs(t)
			_, releaseHeld := mustLease(t, pool, &leaseRange)
			defer releaseHeld()
			root := stageReadableRoot(t)
			binary, _ := exitingBinary(t, tc.binaryName, tc.stdout, "", 0)

			for call := 1; call <= 2; call++ {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				err := tc.run(t, ctx, root, binary, &leaseRange)
				cancel()
				if errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("%s call %d = %v, want no wait: with one uid free, only a lease the "+
						"previous call kept could make it wait", tc.name, call, err)
				}
			}
			_, release := mustLease(t, pool, &leaseRange)
			release()
		})
	}
}

// TestProbeLeaseWaitEndsWithItsContext covers scenario 4 in the file header.
func TestProbeLeaseWaitEndsWithItsContext(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// timeout is Options.Timeout, zero for the default.
		timeout time.Duration
		// cancelAfter cancels the caller's context this long into the wait,
		// zero for never.
		cancelAfter time.Duration
		// want is the context error Probe's error must unwrap to.
		want error
	}{
		{name: "a caller that cancels ends the wait", cancelAfter: blockWindow, want: context.Canceled},
		{name: "the probe timeout ends the wait", timeout: blockWindow, want: context.DeadlineExceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error unwraps to tc.want and not to
			// ErrNotReadableByChild or *ProbeError, and the fake recorded no argv.
			pool := swapChildUIDs(t)
			for range leaseRange.UIDCount {
				_, release := mustLease(t, pool, &leaseRange)
				defer release()
			}
			root := stageExecSiteRoot(t) // 0600: refused by every uid of the range
			binary, argvPath := exitingBinary(t, "ffprobe", probeDocument, "", 0)
			p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: &leaseRange, Timeout: tc.timeout})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelAfter > 0 {
				stop := time.AfterFunc(tc.cancelAfter, cancel)
				defer stop.Stop()
			}

			_, err = p.Probe(ctx, root, "film.mp4")

			if !errors.Is(err, tc.want) {
				t.Errorf("Probe() = %v, want an error unwrapping to %v: the lease comes first, so "+
					"a full pool ends with the probe's context", err, tc.want)
			}
			if errors.Is(err, ErrNotReadableByChild) {
				t.Errorf("Probe() = %v, want no readability verdict: none can be reached without a lease", err)
			}
			var probeErr *ProbeError
			if errors.As(err, &probeErr) {
				t.Errorf("Probe() = %v, want no *ProbeError: ffprobe must not have run", err)
			}
			requireNotStarted(t, argvPath)
		})
	}
}

// TestSingleUIDIsNotLeased covers scenario 5 in the file header.
func TestSingleUIDIsNotLeased(t *testing.T) {
	callers := leaseCallers()
	probe, extract, descriptorCheck := callers[0], callers[1], callers[5]
	if descriptorCheck.name != "runDescriptorSelfCheck" {
		t.Fatalf("leaseCallers()[5] is %q, want runDescriptorSelfCheck: the table was reordered", descriptorCheck.name)
	}

	t.Run("Probe with no identity runs its child", func(t *testing.T) {
		// Attributes checked: Probe's error (nil) and the fake's recorded argv.
		pool := swapChildUIDs(t)
		for range leaseRange.UIDCount {
			_, release := mustLease(t, pool, &leaseRange)
			defer release()
		}
		root := stageReadableRoot(t)
		binary, argvPath := exitingBinary(t, "ffprobe", probeDocument, "", 0)

		if err := probe.run(t, t.Context(), root, binary, nil); err != nil {
			t.Errorf("Probe() with no RunAs = %v, want nil", err)
		}
		if _, err := os.Stat(argvPath); err != nil {
			t.Errorf("the fake recorded no argv (%v), want it to have run", err)
		}
	})

	tests := []struct {
		// name is the subtest's name.
		name string
		// caller is the exec site driven.
		caller leaseCaller
		// count is the UIDCount of the runAs it is driven as.
		count uint32
	}{
		{name: "Probe under UIDCount 1 does not wait", caller: probe, count: 1},
		{name: "Probe under UIDCount 0 does not wait", caller: probe, count: 0},
		{name: "Extract under UIDCount 1 does not wait", caller: extract, count: 1},
		{name: "Extract under UIDCount 0 does not wait", caller: extract, count: 0},
		// The identity Probe hands its descriptor confirmation (scenario 6).
		{name: "runDescriptorSelfCheck under UIDCount 1 does not wait", caller: descriptorCheck, count: 1},
		{name: "runDescriptorSelfCheck under UIDCount 0 does not wait", caller: descriptorCheck, count: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error does not unwrap to
			// context.DeadlineExceeded.
			pool := swapChildUIDs(t)
			for range leaseRange.UIDCount {
				_, release := mustLease(t, pool, &leaseRange)
				defer release()
			}
			root := stageReadableRoot(t)
			binary, _ := exitingBinary(t, tc.caller.binaryName, tc.caller.stdout, "", 0)
			ctx, cancel := context.WithTimeout(t.Context(), callerWait)
			defer cancel()
			runAs := &Identity{UID: leaseRange.UID, GID: leaseRange.GID, UIDCount: tc.count}

			err := tc.caller.run(t, ctx, root, binary, runAs)

			if errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s = %v, want no wait: a single uid is shared, never leased", tc.name, err)
			}
		})
	}
}

// confirmProbeTimeout is the Options.Timeout scenario 6's Prober gets: ample
// for two runs of a shell script, and the bound on how long a confirmation
// that wrongly waits on the pool holds the test up before it fails.
const confirmProbeTimeout = 5 * time.Second

// stageUIDRecordingConfirmFake writes a fake ffprobe into dir that appends
// "run <uid>" to a log beside itself on every invocation, the uid being what
// id -u reports for its own process; fails its first invocation with the
// descriptor failure; and answers every later one with probeDocument. It
// returns the script's path and the log's. id is the absolute path of the id
// binary, since the child starts with no PATH. The marker separating the first
// run from the rest lives in dir, so dir must be writable by the child.
func stageUIDRecordingConfirmFake(t *testing.T, dir, id string) (binary, runLog string) {
	t.Helper()

	binary = filepath.Join(dir, "ffprobe")
	runLog = filepath.Join(dir, "runs.log")
	marker := filepath.Join(dir, "failed-once")
	// Paths are single-quoted, and t.TempDir and LookPath put no apostrophe in
	// one; failedOpenJSON and failedOpenStderr carry none either.
	script := "#!/bin/sh\n" +
		"printf 'run %s\\n' \"$('" + id + "' -u)\" >> '" + runLog + "'\n" +
		"if [ -e '" + marker + "' ]; then\n" +
		"\tprintf '%s' '" + probeDocument + "'\n" +
		"\texit 0\n" +
		"fi\n" +
		": > '" + marker + "'\n" +
		"printf '%s' '" + failedOpenJSON + "'\n" +
		"printf '%s' '" + failedOpenStderr + "' >&2\n" +
		"exit 1\n"
	fakeexec.WriteScript(t, binary, []byte(script))
	return binary, runLog
}

// TestProbeConfirmsTheDescriptorUnderItsOwnLease covers scenario 6 in the file
// header.
func TestProbeConfirmsTheDescriptorUnderItsOwnLease(t *testing.T) {
	// Attributes checked: the fake's logged runs and the uid of each, the
	// error's sentinels, and the uid the pool hands out after Probe returns.
	//
	// Root, because only root can start a child under another uid; linux,
	// because a darwin root's t.TempDir is a per-user directory the child
	// cannot enter to run the fake (see integration_test.go's
	// requireRootOnLinux, which lives in package media_test).
	if runtime.GOOS != "linux" {
		t.Skipf("skipping: a child under another uid is only staged on linux, this is %s", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		t.Skip("skipping: only root can start a child under another uid, and without one ffprobe " +
			"never runs to fail on the descriptor")
	}
	id, err := exec.LookPath("id")
	if err != nil {
		t.Fatalf("no id binary to record the child's uid with: %v", err)
	}

	pool := swapChildUIDs(t)
	held, releaseHeld := mustLease(t, pool, &leaseRange)
	defer releaseHeld()
	probeUID := held.UID + 1 // the range's only other uid, so Probe's lease fills it
	root := stageReadableRoot(t)
	binDir := t.TempDir()
	for _, dir := range []string{filepath.Dir(binDir), binDir} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatalf("chmod 0755 on %s: %v", dir, err)
		}
	}
	// Writable as well as traversable: the fake, running as the leased uid,
	// writes its run log and its marker here.
	if err := os.Chmod(binDir, 0o777); err != nil {
		t.Fatalf("chmod 0777 on the fake's directory: %v", err)
	}
	binary, runLog := stageUIDRecordingConfirmFake(t, binDir, id)
	p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: &leaseRange, Timeout: confirmProbeTimeout})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}

	_, err = p.Probe(t.Context(), root, "film.mp4")

	raw, readErr := os.ReadFile(runLog)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		t.Fatalf("reading the fake's run log: %v", readErr)
	}
	wantRun := fmt.Sprintf("run %d", probeUID)
	if got, want := strings.Split(strings.TrimRight(string(raw), "\n"), "\n"), []string{wantRun, wantRun}; !slices.Equal(got, want) {
		t.Errorf("the fake logged %q, want %q: the probe and its descriptor confirmation must both "+
			"run, and both as the uid Probe leased (#1111, #784)", got, want)
	}
	if !errors.Is(err, ErrNotReadableByChild) {
		t.Errorf("Probe() = %v, want it to unwrap to ErrNotReadableByChild: the confirmation passed, "+
			"so the failed open was this file's", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Probe() = %v, want it to unwrap to fs.ErrPermission as well", err)
	}
	if errors.Is(err, ErrProbeDescriptorUnusable) {
		t.Errorf("Probe() = %v, want it not to unwrap to ErrProbeDescriptorUnusable: a confirmation "+
			"that waited on the full range would keep it, and stop the whole root over one file", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Probe() = %v, want no deadline: the confirmation must not wait for the pool", err)
	}
	leased, release := mustLease(t, pool, &leaseRange)
	defer release()
	if leased.UID != probeUID {
		t.Errorf("lease after Probe UID = %d, want %d: Probe kept its uid past its return", leased.UID, probeUID)
	}
}
