//go:build linux

// Tests that killUIDLeftovers does not take the kill helper's word for it
// (#1205). A leftover under the released uid can ptrace or seize the helper,
// make it skip kill(-1) and exit 0, so a helper that exits 0 proves nothing on
// its own. Once the helper has exited 0, killUIDLeftovers scans /proc through
// uidHasLiveProcess for any non-zombie process whose real, effective, saved or
// filesystem uid is the released one, and reports the uid clean only if there
// is none; a hit, or a /proc it cannot list, is logged at WARN and reported as
// failed, so the pool's retry-then-quarantine path (#1168) applies.
// parseUIDStatus is the scan's pure parser of one /proc/<pid>/status body.
//
// Package media, not media_test: killUIDLeftovers, the sweep state and the
// killAndSweepUID and uidHasLiveProcess seams are unexported. Scenarios 1 to 3
// and 6 run unprivileged: they replace both seams and set sweep.on under
// sweep.mu without the subreaper prctl, since with the seams replaced no child
// is started. They swap package variables, so none is parallel;
// killuid_linux_test.go's header says why the sweep's tests are not either.
// Each shortens sweepGrace, which bounds the scan's re-poll.
//
// Scenarios:
//  1. killUIDLeftovers' verdict from the helper and the scan — sweep on (or
//     off), killAndSweepUID returning nil or an error, uidHasLiveProcess
//     reporting a live process, none, or an error. Rows: helper clean but a
//     process still holds the uid (false), helper clean and no process holds
//     it (true), the scan failing (false, fail closed), the helper failing
//     (false, scan never consulted), sweep off (true, neither seam consulted).
//     checks: the return, killAndSweepUID's calls and their uid and gid,
//     uidHasLiveProcess's calls and their uid, and whether a WARN line naming
//     the uid was logged
//  2. a uid the helper reports clean but a process still holds is quarantined
//     — sweep on, a pool of its own with killUIDLeftovers as its hook, both
//     uids of {61040, 61040, 2} leased, killAndSweepUID returning nil and
//     uidHasLiveProcess reporting the first uid live. checks: that the
//     released uid is in p.quarantined and the other uid is not
//  3. parseUIDStatus — one /proc/<pid>/status body per row: the uid as the
//     real, effective, saved or filesystem uid alone, as none of them, as the
//     gid only, as a zombie's uid, a uid that is a prefix of the listed one and
//     the other way round, a malformed or missing Uid line, an empty body.
//     checks: matches and zombie
//  4. the real uidHasLiveProcess — this test process's own uid, and
//     4294967290, which no process holds. checks: found (true, then false) and
//     err (nil both times). Skipped without /proc
//  5. a sleeper left under the uid while the helper kills nothing is
//     quarantined (root only) — sweep on, a pool of its own with
//     killUIDLeftovers as its hook, both uids of {61030, 61030, 2} leased, a
//     sleep started setsid'd under the first one, killAndSweepUID replaced by one
//     that returns nil without killing anything, the real uidHasLiveProcess.
//     checks: that the sleeper is live under the uid before release, that the
//     released uid is in p.quarantined, and that a WARN line was logged. Not
//     run here off linux or off root; it compiles for every linux target
//  6. a ctx that ends stops killUIDLeftovers without blaming the helper
//     (#1206) — sweep on, killAndSweepUID replaced by one that waits for its ctx
//     and returns ctx.Err(), uidHasLiveProcess reporting nothing. Rows: a ctx
//     already cancelled, a deadline passing while the helper runs. checks: the
//     return (false: a run that did not finish proves nothing), that it
//     returned within a second (the helper's ctx is derived from the one given,
//     not from Background with killUIDTimeout), that any helper call ran under
//     a done ctx, that uidHasLiveProcess was not consulted, and that no WARN
//     line naming the uid was logged. Whether the helper runs at all for a ctx
//     already done is the implementation's choice; the rows pin only that a
//     ctx's end is not reported as a helper fault
//  7. the scan's two hardening branches (#1226) — the real uidHasLiveProcess
//     over a fake /proc tree in t.TempDir, through the procRoot seam, whose
//     entries hold a status file and a task directory. Rows: a zombie thread
//     group leader whose task directory holds other threads (live); a zombie
//     with only its own task (not live); a zombie with no task directory (not
//     live: it exited while read); a status that cannot be read for a reason
//     other than not existing (an error, fail closed); a zombie whose task
//     directory cannot be listed for such a reason (an error); an entry with no
//     status (skipped); an entry that is not a pid (skipped). checks: the live
//     verdict and whether err is nil
//
// Out of scope:
//   - A process that leaves /proc partway through the re-poll: the spec allows
//     a short bounded re-poll but does not require one, so its timing is the
//     implementation's choice; rows 1 and 3 only need the re-poll to end.
//   - The helper itself and what it kills: killuid_linux_test.go's scenarios 2
//     and 5 and killuid_test.go's killUIDExit table.
//   - What the pool does with a false hook beyond quarantining the uid:
//     uidlease_test.go's scenarios 13 to 17.
package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// unheldUID is a uid no process on a test host holds: high in the 32-bit
// range and short of the (uid_t)-1 and -2 sentinels.
const unheldUID uint32 = 4294967290

// verifyGrace is what the seam scenarios set sweepGrace to, so a scan that
// re-polls a live uid until the grace has passed keeps each row short.
const verifyGrace = 10 * time.Millisecond

// killVerifyCalls records what killUIDLeftovers asked the two seams.
type killVerifyCalls struct {
	// helper holds the uid and gid of each killAndSweepUID call.
	helper [][2]uint32
	// scanned holds the uid of each uidHasLiveProcess call.
	scanned []uint32
}

// sweepOnWithoutSubreaper sets sweep.on and sweep.logger under sweep.mu, as
// enableDescendantSweep does once its prctl and children read succeed, and
// restores both at cleanup. No subreaper: with killAndSweepUID replaced no child
// starts, so nothing is re-parented here for a sweep to reap.
func sweepOnWithoutSubreaper(t *testing.T, logger *slog.Logger) {
	t.Helper()

	sweep.mu.Lock()
	origOn, origLogger := sweep.on, sweep.logger
	sweep.on, sweep.logger = true, logger
	sweep.mu.Unlock()
	t.Cleanup(func() {
		sweep.mu.Lock()
		sweep.on, sweep.logger = origOn, origLogger
		sweep.mu.Unlock()
	})
}

// shortenSweepGrace sets sweepGrace to verifyGrace and restores it at cleanup.
func shortenSweepGrace(t *testing.T) {
	t.Helper()

	orig := sweepGrace
	sweepGrace = verifyGrace
	t.Cleanup(func() { sweepGrace = orig })
}

// stubKillVerify replaces killAndSweepUID with one returning helperErr and
// uidHasLiveProcess with one returning live(uid) and liveErr, restores both at
// cleanup, and returns what they were asked. A nil live reports no process.
func stubKillVerify(t *testing.T, helperErr error, live func(uid uint32) bool, liveErr error) *killVerifyCalls {
	t.Helper()

	calls := &killVerifyCalls{}
	origHelper, origScan := killAndSweepUID, uidHasLiveProcess
	t.Cleanup(func() { killAndSweepUID, uidHasLiveProcess = origHelper, origScan })
	killAndSweepUID = func(_ context.Context, uid, gid uint32, _ *slog.Logger) error {
		calls.helper = append(calls.helper, [2]uint32{uid, gid})
		return helperErr
	}
	uidHasLiveProcess = func(uid uint32, _ time.Time) (bool, error) {
		calls.scanned = append(calls.scanned, uid)
		if liveErr != nil {
			return false, liveErr
		}
		return live != nil && live(uid), nil
	}
	return calls
}

// TestKillUIDLeftoversVerifiesTheUIDIsEmpty covers scenario 1 in the file
// header. Not parallel: it swaps package variables.
func TestKillUIDLeftoversVerifiesTheUIDIsEmpty(t *testing.T) {
	const uid, gid uint32 = 61040, 61099
	// always reports every uid live.
	always := func(uint32) bool { return true }

	tests := []struct {
		// name is the subtest's name.
		name string
		// sweepOn is whether the descendant sweep is on.
		sweepOn bool
		// helperErr is what killAndSweepUID returns.
		helperErr error
		// live is what uidHasLiveProcess reports for a uid; nil reports none.
		live func(uint32) bool
		// scanErr is what uidHasLiveProcess returns as its error.
		scanErr error
		// want is killUIDLeftovers' return.
		want bool
		// wantHelperCalls is how many times killAndSweepUID must run.
		wantHelperCalls int
		// wantScanned is whether uidHasLiveProcess must be consulted at all.
		wantScanned bool
		// wantWarn is whether a WARN line naming the uid must be logged.
		wantWarn bool
	}{
		{
			name:            "a uid the helper reports clean but a process still holds is not clean",
			sweepOn:         true,
			live:            always,
			want:            false,
			wantHelperCalls: 1,
			wantScanned:     true,
			wantWarn:        true,
		},
		{
			name:            "a uid the helper cleared and no process holds is clean",
			sweepOn:         true,
			want:            true,
			wantHelperCalls: 1,
			wantScanned:     true,
		},
		{
			name:            "a proc that cannot be scanned fails closed",
			sweepOn:         true,
			scanErr:         errors.New("open /proc: permission denied"),
			want:            false,
			wantHelperCalls: 1,
			wantScanned:     true,
			wantWarn:        true,
		},
		{
			name:            "a helper that fails is not clean and the scan is skipped",
			sweepOn:         true,
			helperErr:       errors.New("signal: killed"),
			live:            always,
			want:            false,
			wantHelperCalls: 1,
			wantWarn:        true,
		},
		{
			name:    "with the sweep off neither seam runs and the uid is clean",
			sweepOn: false,
			live:    always,
			want:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the return, killAndSweepUID's calls with their uid
			// and gid, uidHasLiveProcess's calls with their uid, and the WARN line.
			logger, logged := warningRecorder()
			if tt.sweepOn {
				sweepOnWithoutSubreaper(t, logger)
			} else {
				sweep.mu.Lock()
				on := sweep.on
				sweep.mu.Unlock()
				if on {
					t.Fatal("the descendant sweep is on before this row, want it off: a test that turned it " +
						"on did not turn it off again")
				}
			}
			shortenSweepGrace(t)
			calls := stubKillVerify(t, tt.helperErr, tt.live, tt.scanErr)

			if got := killUIDLeftovers(t.Context(), uid, gid); got != tt.want {
				t.Errorf("killUIDLeftovers(%d, %d) = %v, want %v; helper calls %v, scans %v; log: %s",
					uid, gid, got, tt.want, calls.helper, calls.scanned, logged())
			}
			if got := len(calls.helper); got != tt.wantHelperCalls {
				t.Errorf("killAndSweepUID ran %d times, want %d", got, tt.wantHelperCalls)
			}
			for _, c := range calls.helper {
				if c != [2]uint32{uid, gid} {
					t.Errorf("killAndSweepUID called with uid, gid %v, want [%d %d]", c, uid, gid)
				}
			}
			if scanned := len(calls.scanned) > 0; scanned != tt.wantScanned {
				t.Errorf("uidHasLiveProcess consulted = %v (%d calls), want %v: the scan runs only after a "+
					"helper that exited 0, and only while the sweep is on", scanned, len(calls.scanned), tt.wantScanned)
			}
			for _, u := range calls.scanned {
				if u != uid {
					t.Errorf("uidHasLiveProcess asked about uid %d, want only %d", u, uid)
				}
			}
			warned := strings.Contains(logged(), "level=WARN") && strings.Contains(logged(), "uid=61040")
			if warned != tt.wantWarn {
				t.Errorf("WARN line naming uid %d logged = %v, want %v; log: %s", uid, warned, tt.wantWarn, logged())
			}
		})
	}
}

// TestKillUIDLeftoversStopsWithItsContext covers scenario 6 in the file
// header. Not parallel: it swaps package variables.
func TestKillUIDLeftoversStopsWithItsContext(t *testing.T) {
	const uid, gid uint32 = 61040, 61099

	tests := []struct {
		// name is the subtest's name.
		name string
		// ctx returns the context killUIDLeftovers is given.
		ctx func(t *testing.T) context.Context
	}{
		{
			name: "a ctx already cancelled",
			ctx: func(*testing.T) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
		},
		{
			name: "a deadline passing while the helper runs",
			ctx: func(t *testing.T) context.Context {
				ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
				t.Cleanup(cancel)
				return ctx
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the return, the elapsed time, the ctx error each
			// helper call saw on return, whether uidHasLiveProcess was consulted,
			// and the WARN line.
			logger, logged := warningRecorder()
			sweepOnWithoutSubreaper(t, logger)
			shortenSweepGrace(t)
			calls := stubKillVerify(t, nil, nil, nil)
			// helperCtxErrs holds, per helper call, its ctx's error once the
			// helper stopped waiting on it.
			var helperCtxErrs []error
			// A helper that never finishes on its own: only its ctx ends it, as
			// runChild ends a child whose ctx is done.
			killAndSweepUID = func(ctx context.Context, u, g uint32, _ *slog.Logger) error {
				calls.helper = append(calls.helper, [2]uint32{u, g})
				<-ctx.Done()
				helperCtxErrs = append(helperCtxErrs, ctx.Err())
				return ctx.Err()
			}

			start := time.Now()
			got := killUIDLeftovers(tt.ctx(t), uid, gid)
			took := time.Since(start)

			if got {
				t.Errorf("killUIDLeftovers(done ctx, %d, %d) = true, want false: a helper run cut short proves "+
					"nothing about the uid; log: %s", uid, gid, logged())
			}
			if took > time.Second {
				t.Errorf("killUIDLeftovers took %v, want it back within a second: the helper's ctx must come "+
					"from the one given, not from Background with killUIDTimeout (%v)", took, killUIDTimeout)
			}
			if len(calls.helper) > 1 {
				t.Errorf("killAndSweepUID ran %d times, want at most 1", len(calls.helper))
			}
			for i, err := range helperCtxErrs {
				if err == nil {
					t.Errorf("helper call %d returned with its ctx not done, want it ended by the given ctx", i)
				}
			}
			if len(calls.scanned) != 0 {
				t.Errorf("uidHasLiveProcess consulted %d times, want none: a helper run cut short is not "+
					"followed by a scan that could vouch for the uid", len(calls.scanned))
			}
			if strings.Contains(logged(), "level=WARN") && strings.Contains(logged(), "uid=61040") {
				t.Errorf("a WARN line naming uid %d was logged, want none: the caller's ctx ending is not a "+
					"helper fault; log: %s", uid, logged())
			}
		})
	}
}

// TestReleaseQuarantinesAUIDTheHelperReportsCleanButIsNot covers scenario 2 in
// the file header. Not parallel: it swaps package variables.
func TestReleaseQuarantinesAUIDTheHelperReportsCleanButIsNot(t *testing.T) {
	// Attributes checked: the released uid's and the other uid's presence in
	// p.quarantined.
	runAs := &Identity{UID: 61040, GID: 61040, UIDCount: 2}
	logger, logged := warningRecorder()
	sweepOnWithoutSubreaper(t, logger)
	shortenSweepGrace(t)
	stubKillVerify(t, nil, func(uid uint32) bool { return uid == runAs.UID }, nil)

	p := newUIDPool()
	p.beforeRelease = killUIDLeftovers
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	first, release, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("lease(%+v) = %v, want a uid of the range", *runAs, err)
	}
	other, releaseOther, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("second lease(%+v) = %v, want the other uid of the range", *runAs, err)
	}
	defer releaseOther()
	if first.UID != runAs.UID {
		t.Fatalf("first lease UID = %d, want %d, the uid the scan reports live", first.UID, runAs.UID)
	}

	release()

	p.mu.Lock()
	_, firstQuarantined := p.quarantined[first.UID]
	_, otherQuarantined := p.quarantined[other.UID]
	p.mu.Unlock()
	if !firstQuarantined {
		t.Errorf("uid %d is not quarantined after a release whose helper exited 0 with a process still "+
			"holding the uid, want it held out of the pool (#1205); log: %s", first.UID, logged())
	}
	if otherQuarantined {
		t.Errorf("uid %d, still leased and never released, is quarantined, want it untouched", other.UID)
	}
}

// statusBody returns a /proc/<pid>/status body in the kernel's layout, with
// state as its State value and uids as its Uid value; an empty uids leaves the
// Uid line out. gids is its Gid value.
func statusBody(state, uids, gids string) []byte {
	b := "Name:\tsleep\nUmask:\t0022\nState:\t" + state + "\nTgid:\t4242\nNgid:\t0\nPid:\t4242\nPPid:\t1\nTracerPid:\t0\n"
	if uids != "" {
		b += "Uid:\t" + uids + "\n"
	}
	return []byte(b + "Gid:\t" + gids + "\nFDSize:\t64\nGroups:\t\nVmRSS:\t   1024 kB\n")
}

// TestParseUIDStatus covers scenario 3 in the file header.
func TestParseUIDStatus(t *testing.T) {
	const sleeping, zombie = "S (sleeping)", "Z (zombie)"

	tests := []struct {
		// name is the subtest's name.
		name string
		// status is the /proc/<pid>/status body parsed.
		status []byte
		// uid is the uid looked for.
		uid uint32
		// wantMatches is whether any of the four uid fields is uid.
		wantMatches bool
		// wantZombie is whether the State line says zombie.
		wantZombie bool
	}{
		{name: "the real uid alone matches", status: statusBody(sleeping, "6100\t0\t0\t0", "0\t0\t0\t0"), uid: 6100, wantMatches: true},
		{name: "the effective uid alone matches", status: statusBody(sleeping, "0\t6100\t0\t0", "0\t0\t0\t0"), uid: 6100, wantMatches: true},
		{name: "the saved uid alone matches", status: statusBody(sleeping, "0\t0\t6100\t0", "0\t0\t0\t0"), uid: 6100, wantMatches: true},
		{name: "the filesystem uid alone matches", status: statusBody(sleeping, "0\t0\t0\t6100", "0\t0\t0\t0"), uid: 6100, wantMatches: true},
		{name: "a process under other uids does not match", status: statusBody(sleeping, "1000\t1000\t1000\t1000", "1000\t1000\t1000\t1000"), uid: 6100},
		{name: "a gid equal to the uid does not match", status: statusBody(sleeping, "1000\t1000\t1000\t1000", "6100\t6100\t6100\t6100"), uid: 6100},
		{name: "a zombie holding the uid matches and is a zombie", status: statusBody(zombie, "6100\t6100\t6100\t6100", "6100\t6100\t6100\t6100"), uid: 6100, wantMatches: true, wantZombie: true},
		{name: "a uid that is a prefix of the listed one does not match", status: statusBody(sleeping, "61000\t61000\t61000\t61000", "0\t0\t0\t0"), uid: 6100},
		{name: "a uid the listed one is a prefix of does not match", status: statusBody(sleeping, "6100\t6100\t6100\t6100", "0\t0\t0\t0"), uid: 61000},
		{name: "a malformed uid field does not match", status: statusBody(sleeping, "6100x\tabc\t-\t6100.0", "0\t0\t0\t0"), uid: 6100},
		{name: "a missing Uid line does not match", status: statusBody(sleeping, "", "6100\t6100\t6100\t6100"), uid: 6100},
		{name: "an empty body does not match", status: nil, uid: 6100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: matches and zombie.
			matches, isZombie := parseUIDStatus(tt.status, tt.uid)
			if matches != tt.wantMatches || isZombie != tt.wantZombie {
				t.Errorf("parseUIDStatus(%q, %d) = (matches %v, zombie %v), want (%v, %v)",
					tt.status, tt.uid, matches, isZombie, tt.wantMatches, tt.wantZombie)
			}
		})
	}
}

// TestUIDHasLiveProcessScansProc covers scenario 4 in the file header.
func TestUIDHasLiveProcessScansProc(t *testing.T) {
	if _, err := os.Stat("/proc/self/status"); err != nil {
		t.Skipf("skipping: no /proc/self/status (%v)", err)
	}

	tests := []struct {
		// name is the subtest's name.
		name string
		// uid is the uid scanned for.
		uid uint32
		// want is whether a live process must be found.
		want bool
	}{
		{name: "this test process is found under its own uid", uid: uint32(os.Getuid()), want: true},
		{name: "a uid no process holds finds nothing", uid: unheldUID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: found and err.
			found, err := uidHasLiveProcess(tt.uid, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatalf("uidHasLiveProcess(%d) error = %v, want nil: /proc is mounted and listable", tt.uid, err)
			}
			if found != tt.want {
				t.Errorf("uidHasLiveProcess(%d) = %v, want %v", tt.uid, found, tt.want)
			}
		})
	}
}

// TestReleaseQuarantinesAUIDASleeperStillHolds covers scenario 5 in the file
// header. Not parallel: it swaps package variables.
func TestReleaseQuarantinesAUIDASleeperStillHolds(t *testing.T) {
	// Attributes checked: the sleeper's presence among the live processes of
	// the uid, the uid's presence in p.quarantined after release, and the WARN
	// line.
	requireRootOnLinuxForKillUID(t)
	sleep := lookPathOrSkip(t, "sleep")
	runAs := &Identity{UID: 61030, GID: 61030, UIDCount: 2}
	killLeftoversAtCleanup(t, runAs.UID)
	killLeftoversAtCleanup(t, runAs.UID+1)

	logger, logged := warningRecorder()
	p := newUIDPool()
	p.beforeRelease = killUIDLeftovers
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	leased, release, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("lease(%+v) = %v, want a uid of the range", *runAs, err)
	}
	_, releaseOther, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("second lease(%+v) = %v, want the other uid of the range", *runAs, err)
	}
	defer releaseOther()

	// Started before the sweep is on, directly rather than through runChild,
	// so no sweep can reap it: it stands for a leftover that defeated the helper.
	sleeper := exec.Command(sleep, "300")
	sleeper.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Credential: &syscall.Credential{Uid: leased.UID, Gid: leased.GID},
	}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("starting a sleeper under uid %d: %v", leased.UID, err)
	}
	t.Cleanup(func() {
		_ = sleeper.Process.Kill()
		_ = sleeper.Wait()
	})
	deadline := time.Now().Add(grandchildDeadline)
	for !slices.ContainsFunc(liveOnly(processesOfUID(t, leased.UID)), func(p uidProcess) bool {
		return p.pid == sleeper.Process.Pid
	}) {
		if time.Now().After(deadline) {
			t.Fatalf("sleeper %d not live under uid %d %v after it started", sleeper.Process.Pid, leased.UID, grandchildDeadline)
		}
		time.Sleep(20 * time.Millisecond)
	}

	sweepOnWithoutSubreaper(t, logger)
	shortenSweepGrace(t)
	origHelper := killAndSweepUID
	t.Cleanup(func() { killAndSweepUID = origHelper })
	killAndSweepUID = func(context.Context, uint32, uint32, *slog.Logger) error { return nil }

	release()

	p.mu.Lock()
	_, quarantined := p.quarantined[leased.UID]
	p.mu.Unlock()
	if !quarantined {
		t.Errorf("uid %d is not quarantined after a release whose helper exited 0 with sleeper %d still "+
			"alive under it, want it held out of the pool (#1205); log: %s", leased.UID, sleeper.Process.Pid, logged())
	}
	if !strings.Contains(logged(), "level=WARN") {
		t.Errorf("no WARN line after a release that left sleeper %d alive under uid %d; log: %s",
			sleeper.Process.Pid, leased.UID, logged())
	}
}

// fakeProcEntry is one entry of a fake /proc tree for scenario 7.
type fakeProcEntry struct {
	// name is the directory's name under the fake root: a pid, or any other name.
	name string
	// status is the body of the entry's status file; empty with statusDir unset
	// writes no status file at all.
	status string
	// statusDir makes status a directory, so reading it fails with EISDIR, an
	// error that is neither ErrNotExist nor ESRCH.
	statusDir bool
	// tasks is the names of the thread directories under task/; nil writes no
	// task directory.
	tasks []string
	// taskFile makes task a regular file, so listing it fails with ENOTDIR.
	taskFile bool
}

// zombieStatus is a /proc/<pid>/status body of a zombie holding uid.
func zombieStatus(uid uint32) string {
	return fmt.Sprintf("Name:\tx\nState:\tZ (zombie)\nUid:\t%[1]d\t%[1]d\t%[1]d\t%[1]d\n", uid)
}

// writeFakeProc builds entries under a new temporary directory and returns it.
func writeFakeProc(t *testing.T, entries []fakeProcEntry) string {
	t.Helper()
	root := t.TempDir()
	for _, e := range entries {
		dir := filepath.Join(root, e.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
		switch {
		case e.statusDir:
			if err := os.Mkdir(filepath.Join(dir, "status"), 0o755); err != nil {
				t.Fatalf("creating the status directory: %v", err)
			}
		case e.status != "":
			if err := os.WriteFile(filepath.Join(dir, "status"), []byte(e.status), 0o644); err != nil {
				t.Fatalf("writing the status file: %v", err)
			}
		}
		switch {
		case e.taskFile:
			if err := os.WriteFile(filepath.Join(dir, "task"), nil, 0o644); err != nil {
				t.Fatalf("writing the task file: %v", err)
			}
		case e.tasks != nil:
			for _, task := range e.tasks {
				if err := os.MkdirAll(filepath.Join(dir, "task", task), 0o755); err != nil {
					t.Fatalf("creating a task directory: %v", err)
				}
			}
		}
	}
	return root
}

// TestUIDHasLiveProcessHardeningBranches covers scenario 7 in the file header.
func TestUIDHasLiveProcessHardeningBranches(t *testing.T) {
	const uid = 61060
	tests := []struct {
		// name is the subtest's name.
		name string
		// entries is the fake /proc tree.
		entries []fakeProcEntry
		// wantLive is the verdict the scan must reach.
		wantLive bool
		// wantErr is whether the scan must fail.
		wantErr bool
	}{
		{
			name:     "a zombie leader whose other threads still run is live",
			entries:  []fakeProcEntry{{name: "100", status: zombieStatus(uid), tasks: []string{"100", "101"}}},
			wantLive: true,
		},
		{
			name:    "a zombie with only its own task is not live",
			entries: []fakeProcEntry{{name: "100", status: zombieStatus(uid), tasks: []string{"100"}}},
		},
		{
			name:    "a zombie that left no task directory is not live",
			entries: []fakeProcEntry{{name: "100", status: zombieStatus(uid)}},
		},
		{
			name:    "a status that cannot be read fails the scan closed",
			entries: []fakeProcEntry{{name: "100", statusDir: true}},
			wantErr: true,
		},
		{
			name:    "a task directory that cannot be listed fails the scan closed",
			entries: []fakeProcEntry{{name: "100", status: zombieStatus(uid), taskFile: true}},
			wantErr: true,
		},
		{
			name: "a status that cannot be read fails the scan even beside a clean entry",
			entries: []fakeProcEntry{
				{name: "99", status: "Name:\tx\nState:\tS (sleeping)\nUid:\t1\t1\t1\t1\n"},
				{name: "100", statusDir: true},
			},
			wantErr: true,
		},
		{
			name:    "an entry with no status is skipped as a process that exited",
			entries: []fakeProcEntry{{name: "100"}},
		},
		{
			name:    "an entry that is not a pid is skipped",
			entries: []fakeProcEntry{{name: "sys", statusDir: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the verdict and the error.
			origRoot := procRoot
			t.Cleanup(func() { procRoot = origRoot })
			procRoot = writeFakeProc(t, tt.entries)
			replaceMountinfo(t, mountinfoWith("rw"), nil)

			live, err := uidHasLiveProcess(uid, time.Now().Add(time.Minute))

			if (err != nil) != tt.wantErr {
				t.Fatalf("uidHasLiveProcess() error = %v, want an error: %v", err, tt.wantErr)
			}
			if live != tt.wantLive {
				t.Errorf("uidHasLiveProcess() = %v, want %v", live, tt.wantLive)
			}
		})
	}
}
