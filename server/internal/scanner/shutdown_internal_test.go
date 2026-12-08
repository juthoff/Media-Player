// Tests for Shutdown's own deadline: the arm that gives up waiting on a run
// rather than the one that waits for it.
//
// Package scanner, not scanner_test, and that is what makes the scenario
// deterministic rather than a race. Driven from outside, reaching this arm means
// betting a short context deadline against however long a real run's goroutines
// take to unwind after cancel() — a run that happens to finish first makes the
// test flaky instead of reliably exercising the branch, which is what
// scanner.go's own comment on the case says. Reached from inside, the Scanner is
// a struct literal whose done channel is simply never closed, so the only case
// the select can take is the caller's own expiry.
//
// A struct literal rather than New for that reason and no other: what Shutdown
// reads is s.closed, s.done and s.cancel, and the whole scenario is about what
// it does when the first of those never fires.
//
// Scenarios:
//  1. a caller whose deadline expires before the run unwinds gets its own
//     context's error back — checks: the error Shutdown returns against
//     context.Canceled, that the run's context was cancelled on the way,
//     and that the Scanner recorded itself closed
//  2. a Scanner that never started a run returns immediately — checks: the
//     error is nil and that the run's context was still cancelled. The nil-done
//     arm, and the control the first scenario is only meaningful against
//
// Out of scope:
//   - The arm that waits for a real run to finish, which is what every scan
//     scenario in scanner_test.go already exercises through its own registered
//     shutdown.
package scanner

import (
	"context"
	"errors"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

func TestShutdownStopsWaitingWhenTheCallerGivesUp(t *testing.T) {
	// Attributes checked: the returned error, whether cancel was called, and
	// Scanner.closed.
	t.Parallel()

	// Never closed. A real run closes it last of all, after the terminal state
	// is written; a run that has not got there yet is exactly what this arm is
	// about, and a channel nobody closes is that state held still.
	done := make(chan struct{})
	cancelled := false
	s := &Scanner{
		done:   done,
		cancel: func() { cancelled = true },
		logger: storagetest.DiscardLogger(),
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := s.Shutdown(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Shutdown() = %v, want context.Canceled — the wait is best-effort in one "+
			"direction, and a caller whose deadline expired has to be told the run is still "+
			"going rather than that it stopped", err)
	}
	if !cancelled {
		t.Error("Shutdown() returned without cancelling the run's own context; the cancel is what " +
			"makes the wait finite, and skipping it leaves a scan writing into an index the " +
			"caller is about to close")
	}

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if !closed {
		t.Error("Shutdown() left the Scanner accepting new scans; a caller that gave up waiting " +
			"still asked for a shutdown, and Start has to refuse from here on")
	}
}

func TestShutdownReturnsAtOnceWithNoRunInFlight(t *testing.T) {
	// Attributes checked: the returned error and whether cancel was called.
	t.Parallel()

	cancelled := false
	s := &Scanner{cancel: func() { cancelled = true }, logger: storagetest.DiscardLogger()}

	// A live context, so a nil error here can only mean the nil-done arm
	// returned rather than a deadline expiring.
	if err := s.Shutdown(t.Context()); err != nil {
		t.Errorf("Shutdown() = %v, want nil: a Scanner with no run in flight has nothing to "+
			"wait for", err)
	}
	if !cancelled {
		t.Error("Shutdown() returned without cancelling the run's own context, which it owes " +
			"whether or not a run is in flight")
	}
}
