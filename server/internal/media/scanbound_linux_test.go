//go:build linux

// Tests that the released-uid scan is bounded in time (#1225).
//
// waitUIDEmpty only checked its sweepGrace between passes, and one pass of
// uidHasLiveProcess lists all of /proc and reads every status, so a leftover
// forking toward pid_max could hold a release for far longer than the grace. The
// scan now takes a total deadline, checked between /proc entries, and gives up
// with errUIDScanDeadline once it passes, which a release treats as a failed run.
//
// Package media, not media_test: uidHasLiveProcess, waitUIDEmpty,
// uidScanTimeout and errUIDScanDeadline are unexported.
//
// Scenarios:
//  1. uidHasLiveProcess stops at its deadline — readMountinfo replaced by a
//     plain /proc mount. checks: with a deadline already passed it returns
//     errUIDScanDeadline before reporting a verdict, and with one far ahead it
//     scans /proc and reports an unused uid clean
//  2. waitUIDEmpty hands every scan one total deadline — uidScanTimeout and
//     sweepGrace shortened, uidHasLiveProcess replaced by a recorder that
//     reports the uid live. checks: every scan got the same deadline, no earlier
//     than the call plus uidScanTimeout and no later than the return plus it;
//     the call still returns live once sweepGrace has passed
//  3. a scan that hit its deadline ends the wait — the recorder returns
//     errUIDScanDeadline. checks: waitUIDEmpty returns an error wrapping it
//     after one scan, without polling again
package media

import (
	"errors"
	"testing"
	"time"
)

// TestUIDHasLiveProcessStopsAtItsDeadline covers scenario 1 in the file header.
func TestUIDHasLiveProcessStopsAtItsDeadline(t *testing.T) {
	tests := []struct {
		// name is the subtest's name.
		name string
		// deadline is the deadline the scan is handed.
		deadline time.Time
		// wantDeadline is whether the scan must give up with errUIDScanDeadline.
		wantDeadline bool
	}{
		{name: "a deadline already passed", deadline: time.Now().Add(-time.Second), wantDeadline: true},
		{name: "a deadline far ahead", deadline: time.Now().Add(time.Hour)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error and its sentinel, and that a finished
			// scan reports an unused uid clean.
			replaceMountinfo(t, mountinfoWith("rw"), nil)

			live, err := uidHasLiveProcess(unheldUID, tc.deadline)

			if errors.Is(err, errUIDScanDeadline) != tc.wantDeadline {
				t.Fatalf("uidHasLiveProcess() error = %v, want errUIDScanDeadline: %v", err, tc.wantDeadline)
			}
			if !tc.wantDeadline && err != nil {
				t.Errorf("uidHasLiveProcess() error = %v, want nil", err)
			}
			if live {
				t.Errorf("uidHasLiveProcess() = true for uid %d, which nothing holds", unheldUID)
			}
		})
	}
}

// stubScanAndTimeouts replaces uidHasLiveProcess with scan and shortens
// uidScanTimeout and sweepGrace, restoring all three at cleanup. Callers are not
// parallel: it swaps package-level state.
func stubScanAndTimeouts(t *testing.T, scan func(uid uint32, deadline time.Time) (bool, error)) {
	t.Helper()
	origScan, origTimeout, origGrace := uidHasLiveProcess, uidScanTimeout, sweepGrace
	t.Cleanup(func() { uidHasLiveProcess, uidScanTimeout, sweepGrace = origScan, origTimeout, origGrace })
	uidHasLiveProcess = scan
	uidScanTimeout = 400 * time.Millisecond
	sweepGrace = 20 * time.Millisecond
}

// TestWaitUIDEmptyHandsEveryScanOneTotalDeadline covers scenario 2 in the file
// header.
func TestWaitUIDEmptyHandsEveryScanOneTotalDeadline(t *testing.T) {
	// Attributes checked: the deadline every scan was given, and the verdict.
	var deadlines []time.Time
	stubScanAndTimeouts(t, func(_ uint32, deadline time.Time) (bool, error) {
		deadlines = append(deadlines, deadline)
		return true, nil
	})

	before := time.Now()
	live, err := waitUIDEmpty(2000)
	after := time.Now()

	if err != nil || !live {
		t.Fatalf("waitUIDEmpty() = %v, %v, want true, nil: the uid stayed live past the grace", live, err)
	}
	if len(deadlines) < 2 {
		t.Fatalf("the scan ran %d times, want at least 2: a live uid is polled until sweepGrace", len(deadlines))
	}
	for i, d := range deadlines {
		if d != deadlines[0] {
			t.Errorf("scan %d got deadline %v, want the same one as scan 0, %v: the budget is for the whole wait", i, d, deadlines[0])
		}
	}
	if d := deadlines[0]; d.Before(before.Add(uidScanTimeout)) || d.After(after.Add(uidScanTimeout)) {
		t.Errorf("deadline = %v, want within [%v, %v]: the call's start plus uidScanTimeout",
			d, before.Add(uidScanTimeout), after.Add(uidScanTimeout))
	}
}

// TestWaitUIDEmptyEndsOnAScanDeadline covers scenario 3 in the file header.
func TestWaitUIDEmptyEndsOnAScanDeadline(t *testing.T) {
	// Attributes checked: the error, and the number of scans.
	scans := 0
	stubScanAndTimeouts(t, func(uint32, time.Time) (bool, error) {
		scans++
		return false, errUIDScanDeadline
	})

	live, err := waitUIDEmpty(2000)

	if !errors.Is(err, errUIDScanDeadline) {
		t.Errorf("waitUIDEmpty() error = %v, want errUIDScanDeadline", err)
	}
	if live {
		t.Error("waitUIDEmpty() = true with an error, want false: the error is the verdict")
	}
	if scans != 1 {
		t.Errorf("the scan ran %d times, want 1: a scan that ran out of time ends the wait", scans)
	}
}
