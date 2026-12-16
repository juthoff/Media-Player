// Tests for the daily library rescan run wires up from scan.schedule (#44):
// scheduledScan, which admits one scan and logs what became of it, and
// startScanSchedule, which runs schedule.Run in the background around it.
//
// Package main, for main_test.go's reason: a main package cannot be imported.
// Both functions take the scanner through scanStarter, so a stub stands in for
// a real Scanner and no scenario needs an index; startScanSchedule takes a
// schedule.Clock, so a fake one hands the test every timer it arms and no
// scenario waits on the wall clock. run's own wiring of the two is in
// main_test.go, scenarios 28 to 30.
//
// Scenarios:
//  1. an admitted scheduled scan is logged at INFO — checks: the number of
//     Start calls and the Request each was given, the level and message of
//     the line logged, and that nothing says the scan was skipped or refused
//  2. a scan already running is skipped, not refused — checks: the number of
//     Start calls, that the line is INFO and says the scheduled scan was
//     skipped because one is already running, and that no WARN line was
//     logged
//  3. any other refusal is a warning carrying its cause — checks: the number
//     of Start calls, the level and message of the line, its error attribute,
//     and that no line claims the scan started
//  4. a context already ended when Start answers silences a refusal only —
//     checks, per answer: that nothing at all is logged for context.Canceled,
//     that a nil error (an admitted scan) is still logged at INFO as started,
//     and that ErrScanInProgress is still logged at INFO as skipped with no
//     WARN, since it is asked first
//  5. starting the schedule announces it — checks: the level and message of
//     the line startScanSchedule logs before it returns, its at attribute
//     (03:00) and the start of its next attribute (the next 03:00 after the
//     clock's reading)
//  6. the first timer is armed for the wait until the daily time, and firing
//     it starts one scan — checks: the duration of the first NewTimer call,
//     the number of Start calls after the timer fires, that the schedule
//     re-arms after it, and that stop stops the pending timer
//  7. once stop returns, a firing timer starts nothing — checks: that stop
//     returns within the bound, that the pending timer's Stop was called, and
//     the number of Start calls after the timer channel is sent on
//  8. a cancelled parent context ends the schedule too — checks: that stop
//     still returns within the bound, and that no scan was started
//
// Out of scope:
//   - When the timer fires and how the next wait is computed, which
//     internal/schedule's own tests pin against Run directly.
//   - A real Scanner's refusals. scanner's own tests hold when Start returns
//     ErrScanInProgress; this file pins what the scheduled path does with it.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/schedule"
)

// scheduleWaitTimeout bounds every wait on the schedule's goroutine. Nothing
// here sleeps, so reaching it means the goroutine never acted.
const scheduleWaitTimeout = 5 * time.Second

// stubStarter is a scanStarter that records each Start and answers with err.
type stubStarter struct {
	// mu guards requests.
	mu sync.Mutex
	// requests holds the Request of every call, in order.
	requests []scanner.Request
	// err is what every call returns.
	err error
	// started receives once per call, after it is recorded.
	started chan struct{}
}

// newStubStarter returns a stubStarter whose every Start returns err.
func newStubStarter(err error) *stubStarter {
	return &stubStarter{err: err, started: make(chan struct{}, 16)}
}

// Start records req and returns the stub's error.
func (s *stubStarter) Start(_ context.Context, req scanner.Request) (scanner.Status, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	s.started <- struct{}{}
	return scanner.Status{}, s.err
}

// calls returns a copy of every Request Start was given so far.
func (s *stubStarter) calls() []scanner.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]scanner.Request(nil), s.requests...)
}

// isEmptyRequest reports whether req is the ordinary unscoped, incremental
// request: every root, nothing forced. Compared field by field, so a nil and
// an empty LibraryIDs both count as "every root".
func isEmptyRequest(req scanner.Request) bool {
	return len(req.LibraryIDs) == 0 && !req.Full && !req.AllowEmptyRoot
}

// scheduleTimer is a schedule.Timer the test fires by hand.
type scheduleTimer struct {
	// c is the channel C returns. Unbuffered, so a non-blocking send after
	// stop reaches nothing once the schedule's goroutine has gone.
	c chan time.Time
	// stopOnce guards closing stopped.
	stopOnce sync.Once
	// stopped is closed the first time Stop is called.
	stopped chan struct{}
}

// C returns the channel the test sends on to fire the timer.
func (f *scheduleTimer) C() <-chan time.Time { return f.c }

// Stop records that it was called and reports the timer as stopped.
func (f *scheduleTimer) Stop() bool {
	f.stopOnce.Do(func() { close(f.stopped) })
	return true
}

// wasStopped reports whether Stop has been called.
func (f *scheduleTimer) wasStopped() bool {
	select {
	case <-f.stopped:
		return true
	default:
		return false
	}
}

// scheduleArm is one call to scheduleClock.NewTimer: the duration asked for
// and the timer handed back.
type scheduleArm struct {
	// d is the duration passed to NewTimer.
	d time.Duration
	// timer is the scheduleTimer returned for it.
	timer *scheduleTimer
}

// scheduleClock is a schedule.Clock that always reads now and reports every
// timer it creates on armed instead of running it.
type scheduleClock struct {
	// now is what Now returns. Never changed once the clock is built.
	now time.Time
	// armed receives every timer NewTimer creates, in order.
	armed chan scheduleArm
}

// newScheduleClock returns a scheduleClock reading now.
func newScheduleClock(now time.Time) *scheduleClock {
	return &scheduleClock{now: now, armed: make(chan scheduleArm, 16)}
}

// Now returns the clock's fixed reading.
func (c *scheduleClock) Now() time.Time { return c.now }

// NewTimer creates a scheduleTimer and reports it, with d, on armed.
func (c *scheduleClock) NewTimer(d time.Duration) schedule.Timer {
	timer := &scheduleTimer{c: make(chan time.Time), stopped: make(chan struct{})}
	c.armed <- scheduleArm{d: d, timer: timer}
	return timer
}

// nextArm waits for the schedule's next call to NewTimer, failing the test if
// none arrives within scheduleWaitTimeout.
func (c *scheduleClock) nextArm(t *testing.T) scheduleArm {
	t.Helper()

	select {
	case a := <-c.armed:
		return a
	case <-time.After(scheduleWaitTimeout):
		t.Fatalf("the schedule armed no timer within %s", scheduleWaitTimeout)
		return scheduleArm{}
	}
}

// fireTimer sends on timer's channel, failing the test if the schedule does
// not receive it within scheduleWaitTimeout.
func fireTimer(t *testing.T, timer *scheduleTimer, at time.Time) {
	t.Helper()

	select {
	case timer.c <- at:
	case <-time.After(scheduleWaitTimeout):
		t.Fatalf("the schedule did not wait on its timer within %s", scheduleWaitTimeout)
	}
}

// awaitStop calls stop in a goroutine and fails the test unless it returns
// within scheduleWaitTimeout.
func awaitStop(t *testing.T, stop func()) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		stop()
	}()
	select {
	case <-done:
	case <-time.After(scheduleWaitTimeout):
		t.Fatalf("stop() did not return within %s", scheduleWaitTimeout)
	}
}

// scheduleStart is where every startScanSchedule scenario's clock reads:
// 01:00, two hours before the nightly default, at a fixed offset away from
// UTC so a next attribute rendered in UTC would not match.
var scheduleStart = time.Date(2026, 6, 1, 1, 0, 0, 0, time.FixedZone("UTC+1", 60*60))

// at0300 is the nightly default.
var at0300 = schedule.Daily{Hour: 3, Minute: 0}

// TestScheduledScan checks what scheduledScan logs for each answer Start can
// give, on a live and on an ended context. See the file header, scenarios 1 to
// 4.
func TestScheduledScan(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		// name is the subtest's name.
		name string
		// err is what Start returns.
		err error
		// cancelled, when true, cancels the context scheduledScan is given
		// before it runs: the server shutting down as the run came due.
		cancelled bool
		// silent, when true, requires that nothing at all was logged.
		silent bool
		// want are substrings the log must carry.
		want []string
		// unwanted are substrings the log must not carry.
		unwanted []string
	}{
		{
			name:     "an admitted scan is logged at INFO",
			want:     []string{"level=INFO", "started the scheduled scan"},
			unwanted: []string{"level=WARN", "skipped", "not started"},
		},
		{
			// A scan someone started by hand, or a startup scan still walking a
			// large share, is not a fault: tonight's rescan is simply covered.
			name:     "a scan already running is skipped at INFO",
			err:      fmt.Errorf("starting: %w", scanner.ErrScanInProgress),
			want:     []string{"level=INFO", "skipped the scheduled scan", "already running"},
			unwanted: []string{"level=WARN", "started the scheduled scan"},
		},
		{
			name: "any other refusal is a warning carrying its cause",
			err:  errors.New("the index is closed"),
			want: []string{"level=WARN", `msg="the scheduled scan was not started"`,
				`error="the index is closed"`},
			unwanted: []string{"started the scheduled scan", "skipped"},
		},
		{
			// Shutdown cancelled the admission: nothing went wrong, so a WARN
			// would send an operator looking for a fault that is not there.
			name:      "a refusal because the context ended is not logged",
			err:       context.Canceled,
			cancelled: true,
			silent:    true,
		},
		{
			// Only a refusal is silenced by an ended context: a scan Start did
			// admit is running, and the log says so.
			name:      "an admitted scan on an already-ended context is still reported",
			cancelled: true,
			want:      []string{"level=INFO", "started the scheduled scan"},
			unwanted:  []string{"level=WARN"},
		},
		{
			// ErrScanInProgress is checked before ctx.Err(), so the skip is
			// still reported during shutdown.
			name:      "a scan already running is still reported on an ended context",
			err:       scanner.ErrScanInProgress,
			cancelled: true,
			want:      []string{"level=INFO", "skipped the scheduled scan"},
			unwanted:  []string{"level=WARN", "started the scheduled scan"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of Start calls and each Request,
			// whether anything was logged, and the substrings the logged line
			// does and does not carry.
			t.Parallel()

			starter := newStubStarter(tc.err)
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelled {
				cancel()
			}

			scheduledScan(ctx, starter, logger)

			calls := starter.calls()
			if len(calls) != 1 {
				t.Fatalf("scheduledScan called Start %d time(s), want 1", len(calls))
			}
			if !isEmptyRequest(calls[0]) {
				t.Errorf("scheduledScan asked for %+v, want the empty Request — every root, "+
					"incrementally, so an unmounted share is still refused rather than emptied", calls[0])
			}
			got := buf.String()
			if tc.silent && got != "" {
				t.Errorf("scheduledScan logged %q, want nothing at all", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("scheduledScan logged %q, want it to contain %q", got, want)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(got, unwanted) {
					t.Errorf("scheduledScan logged %q, want it not to contain %q", got, unwanted)
				}
			}
		})
	}
}

// TestStartScanSchedule checks the background schedule run starts: what it
// announces, that its timer starts a scan, and that stop ends it for good.
// See the file header, scenarios 5 to 8.
func TestStartScanSchedule(t *testing.T) {
	t.Parallel()

	t.Run("starting the schedule announces it", func(t *testing.T) {
		// Attributes checked: the level and message of the line logged before
		// startScanSchedule returns, and its at and next attributes.
		t.Parallel()

		clock := newScheduleClock(scheduleStart)
		var log syncBuffer
		stop := startScanSchedule(t.Context(), at0300, clock, newStubStarter(nil),
			slog.New(slog.NewTextHandler(&log, nil)))
		defer awaitStop(t, stop)

		got := log.String()
		if !strings.Contains(got, "level=INFO") || !strings.Contains(got, "scheduled a daily library scan") {
			t.Errorf("startScanSchedule logged %q, want an INFO line saying it scheduled a daily "+
				"library scan", got)
		}
		if !strings.Contains(got, "at=03:00") && !strings.Contains(got, `at="03:00"`) {
			t.Errorf("startScanSchedule logged %q, want at=03:00, the configured time of day", got)
		}
		// slog renders a time.Time in its own location, so the next scan is
		// read in the server's local time, as the setting is written.
		if !strings.Contains(got, "next=2026-06-01T03:00:00") {
			t.Errorf("startScanSchedule logged %q, want next=2026-06-01T03:00:00…, the first 03:00 "+
				"after the clock's 01:00", got)
		}
	})

	t.Run("a firing timer starts one scan, and the schedule re-arms", func(t *testing.T) {
		// Attributes checked: the duration of the first NewTimer call, the
		// number of Start calls after the timer fires, that a second timer is
		// armed, and that stop stops it.
		t.Parallel()

		clock := newScheduleClock(scheduleStart)
		starter := newStubStarter(nil)
		stop := startScanSchedule(t.Context(), at0300, clock, starter, slog.New(slog.DiscardHandler))

		first := clock.nextArm(t)
		if want := 2 * time.Hour; first.d != want {
			t.Errorf("the schedule armed its first timer for %s, want %s — 01:00 to 03:00", first.d, want)
		}
		if got := len(starter.calls()); got != 0 {
			t.Errorf("Start was called %d time(s) before the timer fired, want 0", got)
		}

		fireTimer(t, first.timer, scheduleStart.Add(2*time.Hour))
		select {
		case <-starter.started:
		case <-time.After(scheduleWaitTimeout):
			t.Fatalf("no scan was started within %s of the timer firing", scheduleWaitTimeout)
		}
		second := clock.nextArm(t)

		awaitStop(t, stop)
		if got := len(starter.calls()); got != 1 {
			t.Errorf("Start was called %d time(s) for one timer, want 1", got)
		}
		if !second.timer.wasStopped() {
			t.Error("stop() returned without stopping the pending timer")
		}
	})

	t.Run("once stop returns, a firing timer starts nothing", func(t *testing.T) {
		// Attributes checked: that stop returns, that the pending timer's Stop
		// was called, and the number of Start calls after the timer is sent on.
		t.Parallel()

		clock := newScheduleClock(scheduleStart)
		starter := newStubStarter(nil)
		stop := startScanSchedule(t.Context(), at0300, clock, starter, slog.New(slog.DiscardHandler))

		pending := clock.nextArm(t)
		awaitStop(t, stop)

		if !pending.timer.wasStopped() {
			t.Error("stop() returned without stopping the pending timer")
		}
		// stop waited for the goroutine to exit, so nothing is left to receive
		// this; a schedule still running would start a scan on a server whose
		// scanner is about to be shut down.
		select {
		case pending.timer.c <- scheduleStart.Add(2 * time.Hour):
			t.Error("something still received from the timer after stop() returned")
		default:
		}
		if got := len(starter.calls()); got != 0 {
			t.Errorf("Start was called %d time(s) after stop() returned, want 0", got)
		}
	})

	t.Run("a cancelled parent context ends the schedule too", func(t *testing.T) {
		// Attributes checked: that stop returns, and the number of Start calls.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		clock := newScheduleClock(scheduleStart)
		starter := newStubStarter(nil)
		stop := startScanSchedule(ctx, at0300, clock, starter, slog.New(slog.DiscardHandler))

		clock.nextArm(t)
		cancel()
		awaitStop(t, stop)

		if got := len(starter.calls()); got != 0 {
			t.Errorf("Start was called %d time(s) on a cancelled schedule, want 0", got)
		}
	})
}
