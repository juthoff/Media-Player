// Tests for internal/schedule: the daily time of day a library rescan is set
// to (#44), the next instant that time falls on, and the loop that waits for
// it and fires.
//
// Package schedule_test: ParseDaily, Daily, Run and the Clock seam are the
// whole surface, and cmd/mediaserver and internal/config reach them from
// outside, so asserting from outside proves that is enough. Run is driven
// through fakeClock, which hands the test every timer Run arms, so no scenario
// waits on the wall clock.
//
// Scenarios:
//  1. a daily time is parsed from "H:MM" or "HH:MM" — checks, per input: the
//     returned Daily's Hour and Minute and a nil error, for 03:00, 3:05, 9:30,
//     00:00, 12:00 and 23:59
//  2. anything else is refused — checks, per input: that the error is non-nil,
//     for the empty string, 24:00, 12:60, a bare hour, seconds, 3pm, a
//     surrounding space or newline, a sign, a one-digit minute, a three-digit
//     hour or minute, another separator and a fullwidth digit
//  3. a Daily renders zero-padded — checks, per value: String's result, and
//     that ParseDaily reads it back to the same Daily
//  4. Next is the first matching wall-clock instant strictly after its
//     argument — checks, per case: the returned instant (Equal) and its
//     Location, for later the same day, already passed, exactly equal, a
//     nanosecond either side, midnight, the last minute of the day, and the
//     turn of the year
//  5. Next across a spring-forward day in Europe/Berlin — checks: the first
//     result falls on 2026-03-29 and equals time.Date's own normalisation of
//     02:30 into the gap, and the Next after it is 2026-03-30 02:30
//  6. Next across a fall-back day in Europe/Berlin — checks: the first result
//     is the first 02:30 (00:30 UTC), and the Next after it is 2026-10-26
//     02:30 CET, never the second 02:30 of the same day
//  7. Run arms its first timer for the wait until the next daily time —
//     checks: the duration handed to Clock.NewTimer, and that fire has not
//     been called before the timer fires
//  8. Run fires when the timer does, then re-arms from the clock's new
//     reading — checks: the number of fire calls, that fire's context carries
//     Run's, and the second duration handed to NewTimer, computed from the
//     time the clock reads after a fire that took twenty minutes
//  9. a timer that delivers a time before the target — the wall clock was
//     stepped back under it — re-arms instead of firing early — checks: that
//     fire was not called, the second duration handed to NewTimer (the
//     delivered time to the target), then, after a delivery at the target,
//     that fire was called once and the third duration is a full day
//  10. cancelling while Run waits returns promptly and stops the timer —
//     checks: that Run returns, that the pending timer's Stop was called, and
//     that fire was never called
//  11. a cancellation that races a firing timer wins — checks, over many
//     rounds in which the timer fires and the context is cancelled inside
//     NewTimer, so both are ready before Run waits: that Run returns and fire
//     was never called
//  12. a context already cancelled before Run starts never fires — checks:
//     that Run returns and fire was never called
//  13. System is the real clock — checks: that Now is within a minute of
//     time.Now, that a one-millisecond timer delivers on C, and that Stop on a
//     long timer reports it stopped
//
// Out of scope:
//   - The time zone the server runs in. Next works in after.Location(); which
//     location cmd/mediaserver passes is that package's wiring.
//   - Trimming or case-folding "off". internal/config owns the setting's
//     spelling and hands this package only a time of day.
package schedule_test

import (
	"context"
	"sync"
	"testing"
	"time"

	// Embedded so Europe/Berlin loads on a machine without a zoneinfo
	// database, which the add-on image's static binary cannot assume either.
	_ "time/tzdata"

	"github.com/juthoff/Media-Player/server/internal/schedule"
)

// waitTimeout bounds every wait on Run's goroutine. Generous, because nothing
// in these scenarios sleeps: a wait that reaches it is a Run that never acted.
const waitTimeout = 5 * time.Second

// fakeTimer is a schedule.Timer the test fires by hand.
type fakeTimer struct {
	// c is the channel C returns. Buffered by one, so a test can leave a value
	// in it without Run receiving it yet.
	c chan time.Time
	// stopOnce guards closing stopped.
	stopOnce sync.Once
	// stopped is closed the first time Stop is called.
	stopped chan struct{}
}

// C returns the channel the test sends on to fire the timer.
func (f *fakeTimer) C() <-chan time.Time { return f.c }

// Stop records that it was called and reports the timer as stopped.
func (f *fakeTimer) Stop() bool {
	f.stopOnce.Do(func() { close(f.stopped) })
	return true
}

// wasStopped reports whether Stop has been called.
func (f *fakeTimer) wasStopped() bool {
	select {
	case <-f.stopped:
		return true
	default:
		return false
	}
}

// armed is one call Run made to Clock.NewTimer: the duration it asked for and
// the timer it was handed.
type armed struct {
	// d is the duration passed to NewTimer.
	d time.Duration
	// timer is the fakeTimer returned for it.
	timer *fakeTimer
}

// fakeClock is a schedule.Clock whose time is set by the test and whose
// timers are reported on a channel instead of running.
type fakeClock struct {
	// mu guards now.
	mu sync.Mutex
	// now is what Now returns.
	now time.Time
	// armed receives every timer NewTimer creates, in order.
	armed chan armed
	// onArm, when non-nil, runs inside NewTimer on the timer it is about to
	// return, so a scenario can act at the instant between Run arming a timer
	// and Run waiting on it. Set before Run starts and never changed after.
	onArm func(*fakeTimer)
}

// newFakeClock returns a fakeClock reading now.
func newFakeClock(now time.Time) *fakeClock {
	return &fakeClock{now: now, armed: make(chan armed, 16)}
}

// Now returns the time the test last set.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// set moves the clock to now.
func (c *fakeClock) set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// NewTimer creates a fakeTimer, runs onArm on it, and reports it, with d, on
// armed.
func (c *fakeClock) NewTimer(d time.Duration) schedule.Timer {
	timer := &fakeTimer{c: make(chan time.Time, 1), stopped: make(chan struct{})}
	if c.onArm != nil {
		c.onArm(timer)
	}
	c.armed <- armed{d: d, timer: timer}
	return timer
}

// nextArmed waits for Run's next call to NewTimer, failing the test if none
// arrives within waitTimeout.
func (c *fakeClock) nextArmed(t *testing.T) armed {
	t.Helper()

	select {
	case a := <-c.armed:
		return a
	case <-time.After(waitTimeout):
		t.Fatalf("Run armed no timer within %s", waitTimeout)
		return armed{}
	}
}

// fireRecorder is the fire callback handed to Run, recording each call and
// the context it was given.
type fireRecorder struct {
	// mu guards contexts.
	mu sync.Mutex
	// contexts holds the context of every call, in order.
	contexts []context.Context
	// calls receives once per call, after it is recorded.
	calls chan struct{}
	// during, when non-nil, runs inside each call, before it returns.
	during func()
}

// newFireRecorder returns a fireRecorder with no calls yet.
func newFireRecorder() *fireRecorder {
	return &fireRecorder{calls: make(chan struct{}, 16)}
}

// fire is the callback: it records ctx, runs during, and signals calls.
func (r *fireRecorder) fire(ctx context.Context) {
	r.mu.Lock()
	r.contexts = append(r.contexts, ctx)
	r.mu.Unlock()
	if r.during != nil {
		r.during()
	}
	r.calls <- struct{}{}
}

// count returns how many times fire has been called.
func (r *fireRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.contexts)
}

// startRun runs schedule.Run in a goroutine and returns a channel closed when
// it returns.
func startRun(ctx context.Context, at schedule.Daily, clock schedule.Clock, fire func(context.Context)) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		schedule.Run(ctx, at, clock, fire)
	}()
	return done
}

// awaitReturn fails the test unless done is closed within waitTimeout.
func awaitReturn(t *testing.T, done <-chan struct{}) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(waitTimeout):
		t.Fatalf("Run did not return within %s of its context being cancelled", waitTimeout)
	}
}

// berlin loads Europe/Berlin, the zone the two DST scenarios are written in.
func berlin(t *testing.T) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("time.LoadLocation(Europe/Berlin) = %v", err)
	}
	return loc
}

// ctxKey is the type of the value startRun's callers put in Run's context, so
// a test can tell that fire was handed that context.
type ctxKey struct{}

// TestParseDaily checks which strings ParseDaily accepts and what it reads
// them as. See the file header, scenarios 1 and 2.
func TestParseDaily(t *testing.T) {
	t.Parallel()

	accepted := []struct {
		// name is the subtest's name.
		name string
		// in is the string parsed.
		in string
		// want is the Daily it must read as.
		want schedule.Daily
	}{
		{name: "the nightly default", in: "03:00", want: schedule.Daily{Hour: 3, Minute: 0}},
		{name: "a one-digit hour", in: "3:05", want: schedule.Daily{Hour: 3, Minute: 5}},
		{name: "a one-digit hour in the morning", in: "9:30", want: schedule.Daily{Hour: 9, Minute: 30}},
		{name: "midnight", in: "00:00", want: schedule.Daily{Hour: 0, Minute: 0}},
		{name: "noon", in: "12:00", want: schedule.Daily{Hour: 12, Minute: 0}},
		{name: "the last minute of the day", in: "23:59", want: schedule.Daily{Hour: 23, Minute: 59}},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned Daily's Hour and Minute, and the
			// error.
			t.Parallel()

			got, err := schedule.ParseDaily(tc.in)
			if err != nil {
				t.Fatalf("ParseDaily(%q) = %v, want nil", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("ParseDaily(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}

	refused := []struct {
		// name is the subtest's name.
		name string
		// in is the string that must be refused.
		in string
	}{
		{name: "the empty string", in: ""},
		{name: "hour 24, which is the next day's midnight", in: "24:00"},
		{name: "minute 60", in: "12:60"},
		{name: "a bare hour", in: "3"},
		{name: "seconds", in: "03:00:00"},
		{name: "a twelve-hour clock", in: "3pm"},
		{name: "a leading space, which config trims before this sees it", in: " 03:00"},
		{name: "a trailing newline", in: "03:00\n"},
		{name: "a negative hour", in: "-1:00"},
		{name: "a plus sign", in: "+3:00"},
		{name: "a one-digit minute", in: "12:5"},
		{name: "a three-digit hour", in: "003:00"},
		{name: "a three-digit minute", in: "03:000"},
		{name: "a dot for a colon", in: "03.00"},
		{name: "a fullwidth digit", in: string(rune(0xFF10)) + "3:00"},
		{name: "off, which config handles and this never sees", in: "off"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error is non-nil.
			t.Parallel()

			if got, err := schedule.ParseDaily(tc.in); err == nil {
				t.Errorf("ParseDaily(%q) = %+v, nil; want an error", tc.in, got)
			}
		})
	}
}

// TestDailyString checks that a Daily renders as zero-padded HH:MM and reads
// back as itself. See the file header, scenario 3.
func TestDailyString(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		// name is the subtest's name.
		name string
		// in is the Daily rendered.
		in schedule.Daily
		// want is its String.
		want string
	}{
		{name: "the nightly default", in: schedule.Daily{Hour: 3, Minute: 0}, want: "03:00"},
		{name: "a one-digit minute", in: schedule.Daily{Hour: 12, Minute: 5}, want: "12:05"},
		{name: "midnight", in: schedule.Daily{Hour: 0, Minute: 0}, want: "00:00"},
		{name: "the last minute of the day", in: schedule.Daily{Hour: 23, Minute: 59}, want: "23:59"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: String's result, and ParseDaily's reading of
			// it.
			t.Parallel()

			if got := tc.in.String(); got != tc.want {
				t.Errorf("%+v.String() = %q, want %q", tc.in, got, tc.want)
			}
			back, err := schedule.ParseDaily(tc.in.String())
			if err != nil || back != tc.in {
				t.Errorf("ParseDaily(%q) = %+v, %v; want %+v, nil — a logged time must read back as "+
					"the one configured", tc.in.String(), back, err, tc.in)
			}
		})
	}
}

// TestDailyNext checks Next on ordinary days and across both of Europe/Berlin's
// 2026 clock changes. See the file header, scenarios 4 to 6.
func TestDailyNext(t *testing.T) {
	t.Parallel()

	// zone is a fixed offset with no clock changes, so the ordinary cases are
	// about the arithmetic alone, and away from UTC so a Next that worked in
	// UTC rather than after's own location lands an hour off.
	zone := time.FixedZone("UTC+1", 60*60)
	// at3 is the nightly default.
	at3 := schedule.Daily{Hour: 3, Minute: 0}

	for _, tc := range []struct {
		// name is the subtest's name.
		name string
		// at is the daily time.
		at schedule.Daily
		// after is Next's argument.
		after time.Time
		// want is the instant Next must return.
		want time.Time
	}{
		{
			name:  "later the same day",
			at:    at3,
			after: time.Date(2026, 6, 1, 1, 0, 0, 0, zone),
			want:  time.Date(2026, 6, 1, 3, 0, 0, 0, zone),
		},
		{
			name:  "already passed today, so tomorrow",
			at:    at3,
			after: time.Date(2026, 6, 1, 4, 0, 0, 0, zone),
			want:  time.Date(2026, 6, 2, 3, 0, 0, 0, zone),
		},
		{
			// Strictly after: a loop that re-armed from the instant it fired at
			// would otherwise fire again at once.
			name:  "exactly the daily time, so tomorrow",
			at:    at3,
			after: time.Date(2026, 6, 1, 3, 0, 0, 0, zone),
			want:  time.Date(2026, 6, 2, 3, 0, 0, 0, zone),
		},
		{
			name:  "a nanosecond before, so today",
			at:    at3,
			after: time.Date(2026, 6, 1, 2, 59, 59, 999999999, zone),
			want:  time.Date(2026, 6, 1, 3, 0, 0, 0, zone),
		},
		{
			name:  "a nanosecond after, so tomorrow",
			at:    at3,
			after: time.Date(2026, 6, 1, 3, 0, 0, 1, zone),
			want:  time.Date(2026, 6, 2, 3, 0, 0, 0, zone),
		},
		{
			name:  "midnight, from the last minute of the day before",
			at:    schedule.Daily{Hour: 0, Minute: 0},
			after: time.Date(2026, 6, 1, 23, 59, 0, 0, zone),
			want:  time.Date(2026, 6, 2, 0, 0, 0, 0, zone),
		},
		{
			name:  "the last minute of the day, from midnight",
			at:    schedule.Daily{Hour: 23, Minute: 59},
			after: time.Date(2026, 6, 1, 0, 0, 0, 0, zone),
			want:  time.Date(2026, 6, 1, 23, 59, 0, 0, zone),
		},
		{
			name:  "across the turn of the year",
			at:    at3,
			after: time.Date(2026, 12, 31, 23, 0, 0, 0, zone),
			want:  time.Date(2027, 1, 1, 3, 0, 0, 0, zone),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the instant Next returns and its Location.
			t.Parallel()

			got := tc.at.Next(tc.after)
			if !got.Equal(tc.want) {
				t.Errorf("%s.Next(%s) = %s, want %s", tc.at, tc.after, got, tc.want)
			}
			if got.Location() != tc.after.Location() {
				t.Errorf("%s.Next(%s) is in %s, want after's own location %s",
					tc.at, tc.after, got.Location(), tc.after.Location())
			}
		})
	}

	t.Run("across the spring-forward day, 02:30 fires once and then on the next day", func(t *testing.T) {
		// Attributes checked: the date and instant of the first Next, and the
		// instant of the Next after it.
		t.Parallel()

		loc := berlin(t)
		at := schedule.Daily{Hour: 2, Minute: 30}

		// 02:30 does not exist on 2026-03-29: the clocks go from 02:00 CET to
		// 03:00 CEST. time.Date normalises it into the gap's far side, and that
		// is the instant the scan runs at that day.
		first := at.Next(time.Date(2026, 3, 29, 0, 0, 0, 0, loc))
		if want := time.Date(2026, 3, 29, 2, 30, 0, 0, loc); !first.Equal(want) {
			t.Errorf("%s.Next(2026-03-29 00:00 Berlin) = %s, want %s", at, first, want)
		}
		if y, m, d := first.In(loc).Date(); y != 2026 || m != time.March || d != 29 {
			t.Errorf("%s.Next(2026-03-29 00:00 Berlin) = %s, want it on 2026-03-29 — a missing "+
				"wall-clock time must not skip the day", at, first)
		}

		// Re-arming from the instant it fired at must not land on the same
		// normalised 03:30 again, and must not skip a day either.
		second := at.Next(first)
		if want := time.Date(2026, 3, 30, 2, 30, 0, 0, loc); !second.Equal(want) {
			t.Errorf("%s.Next(%s) = %s, want %s", at, first, second, want)
		}
	})

	t.Run("across the fall-back day, 02:30 fires once and then on the next day", func(t *testing.T) {
		// Attributes checked: the instant of the first Next, and the instant
		// of the Next after it.
		t.Parallel()

		loc := berlin(t)
		at := schedule.Daily{Hour: 2, Minute: 30}

		// 02:30 happens twice on 2026-10-25: first in CEST (00:30 UTC), then,
		// after the clocks go back from 03:00 to 02:00, in CET (01:30 UTC).
		first := at.Next(time.Date(2026, 10, 25, 0, 0, 0, 0, loc))
		if want := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC); !first.Equal(want) {
			t.Errorf("%s.Next(2026-10-25 00:00 Berlin) = %s, want the first 02:30, %s", at, first, want)
		}

		second := at.Next(first)
		if repeat := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC); second.Equal(repeat) {
			t.Errorf("%s.Next(%s) = %s, the second 02:30 of the same day; a daily scan must run "+
				"once a day", at, first, second)
		}
		if want := time.Date(2026, 10, 26, 1, 30, 0, 0, time.UTC); !second.Equal(want) {
			t.Errorf("%s.Next(%s) = %s, want 2026-10-26 02:30 CET, %s", at, first, second, want)
		}
	})
}

// TestRun checks the loop that waits for the daily time and fires, through a
// fake clock. See the file header, scenarios 7 to 12.
func TestRun(t *testing.T) {
	t.Parallel()

	// start is where every scenario's clock begins: 01:00, two hours before
	// the nightly default.
	start := time.Date(2026, 6, 1, 1, 0, 0, 0, time.FixedZone("UTC+1", 60*60))
	// at3 is the nightly default.
	at3 := schedule.Daily{Hour: 3, Minute: 0}

	t.Run("the first timer is armed for the wait until the daily time", func(t *testing.T) {
		// Attributes checked: the duration passed to NewTimer, and the number
		// of fire calls before the timer fires.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		clock := newFakeClock(start)
		rec := newFireRecorder()
		done := startRun(ctx, at3, clock, rec.fire)

		first := clock.nextArmed(t)
		if want := 2 * time.Hour; first.d != want {
			t.Errorf("Run armed its first timer for %s, want %s — 01:00 to 03:00", first.d, want)
		}
		if got := rec.count(); got != 0 {
			t.Errorf("fire was called %d time(s) before the timer fired, want 0", got)
		}

		cancel()
		awaitReturn(t, done)
	})

	t.Run("a fired timer calls fire, then re-arms from the clock's new reading", func(t *testing.T) {
		// Attributes checked: the number of fire calls, the value fire's
		// context carries, and the duration of the second NewTimer call.
		t.Parallel()

		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "run's context"))
		clock := newFakeClock(start)
		rec := newFireRecorder()
		// The scan takes twenty minutes: the next wait must be measured from
		// when it finished, not from when the timer fired, or each night's
		// scan would start a little later than the last.
		rec.during = func() { clock.set(time.Date(2026, 6, 1, 3, 20, 0, 0, start.Location())) }
		done := startRun(ctx, at3, clock, rec.fire)

		first := clock.nextArmed(t)
		clock.set(time.Date(2026, 6, 1, 3, 0, 0, 0, start.Location()))
		first.timer.c <- clock.Now()

		select {
		case <-rec.calls:
		case <-time.After(waitTimeout):
			t.Fatalf("fire was not called within %s of the timer firing", waitTimeout)
		}
		second := clock.nextArmed(t)

		if got := rec.count(); got != 1 {
			t.Errorf("fire was called %d time(s) for one timer, want 1", got)
		}
		rec.mu.Lock()
		fired := rec.contexts[0]
		rec.mu.Unlock()
		if got := fired.Value(ctxKey{}); got != "run's context" {
			t.Errorf("fire's context carries %v, want Run's own context, whose cancellation is "+
				"what stops a scan admission at shutdown", got)
		}
		if want := 23*time.Hour + 40*time.Minute; second.d != want {
			t.Errorf("Run re-armed for %s, want %s — 03:20 to tomorrow's 03:00", second.d, want)
		}

		cancel()
		awaitReturn(t, done)
	})

	t.Run("a timer delivering a time before the target re-arms for the rest of the wait", func(t *testing.T) {
		// Attributes checked: the number of fire calls after the early
		// delivery, the duration of the second NewTimer call, and the number of
		// fire calls once a later delivery reaches the target.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		clock := newFakeClock(start)
		rec := newFireRecorder()
		done := startRun(ctx, at3, clock, rec.fire)

		// The wall clock was stepped back an hour and a half under the
		// two-hour timer: it went off at what now reads 00:30.
		first := clock.nextArmed(t)
		first.timer.c <- time.Date(2026, 6, 1, 0, 30, 0, 0, start.Location())

		second := clock.nextArmed(t)
		if got := rec.count(); got != 0 {
			t.Errorf("fire was called %d time(s) for a timer that went off before 03:00, want 0", got)
		}
		if want := 2*time.Hour + 30*time.Minute; second.d != want {
			t.Errorf("Run re-armed for %s, want %s — the delivered 00:30 to 03:00", second.d, want)
		}

		reached := time.Date(2026, 6, 1, 3, 0, 0, 0, start.Location())
		clock.set(reached)
		second.timer.c <- reached
		select {
		case <-rec.calls:
		case <-time.After(waitTimeout):
			t.Fatalf("fire was not called within %s of the timer reaching 03:00", waitTimeout)
		}
		third := clock.nextArmed(t)

		if got := rec.count(); got != 1 {
			t.Errorf("fire was called %d time(s) across one early and one on-time delivery, want 1", got)
		}
		if want := 24 * time.Hour; third.d != want {
			t.Errorf("Run re-armed for %s after firing, want %s — 03:00 to tomorrow's 03:00", third.d, want)
		}

		cancel()
		awaitReturn(t, done)
	})

	t.Run("cancelling while waiting returns promptly and stops the timer", func(t *testing.T) {
		// Attributes checked: that Run returns, that the pending timer's Stop
		// was called, and the number of fire calls.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		clock := newFakeClock(start)
		rec := newFireRecorder()
		done := startRun(ctx, at3, clock, rec.fire)

		pending := clock.nextArmed(t)
		cancel()
		awaitReturn(t, done)

		if !pending.timer.wasStopped() {
			t.Error("Run returned without stopping its pending timer; a real one would hold its " +
				"resources until it fired hours later")
		}
		if got := rec.count(); got != 0 {
			t.Errorf("fire was called %d time(s), want 0", got)
		}
	})

	t.Run("a cancellation racing a firing timer wins", func(t *testing.T) {
		// Attributes checked: that Run returns, and the number of fire calls,
		// over many rounds.
		t.Parallel()

		// onArm fires the timer and cancels the context inside NewTimer, so
		// both are ready by the time Run waits. A bare select then picks at
		// random; a Run that did not check its context after the timer fired
		// would start a scan while the server shuts down about half the time,
		// so a hundred rounds catch it all but certainly.
		for range 100 {
			ctx, cancel := context.WithCancel(t.Context())
			clock := newFakeClock(start)
			clock.onArm = func(timer *fakeTimer) {
				timer.c <- start
				cancel()
			}
			rec := newFireRecorder()
			done := startRun(ctx, at3, clock, rec.fire)

			awaitReturn(t, done)

			if got := rec.count(); got != 0 {
				t.Fatalf("fire was called %d time(s) after the context was cancelled, want 0", got)
			}
		}
	})

	t.Run("a context cancelled before Run starts never fires", func(t *testing.T) {
		// Attributes checked: that Run returns, and the number of fire calls.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		clock := newFakeClock(start)
		rec := newFireRecorder()
		done := startRun(ctx, at3, clock, rec.fire)

		// If Run armed a timer anyway, fire it: it must still not call fire.
		select {
		case a := <-clock.armed:
			a.timer.c <- clock.Now()
		case <-done:
		}
		awaitReturn(t, done)

		if got := rec.count(); got != 0 {
			t.Errorf("fire was called %d time(s) on a cancelled context, want 0", got)
		}
	})
}

// TestSystem checks that System is the real clock. See the file header,
// scenario 13.
func TestSystem(t *testing.T) {
	t.Parallel()

	t.Run("Now reads the wall clock", func(t *testing.T) {
		// Attributes checked: the distance between System.Now and time.Now.
		t.Parallel()

		if got := time.Since(schedule.System.Now()); got < -time.Minute || got > time.Minute {
			t.Errorf("System.Now() is %s away from time.Now(), want the real time", got)
		}
	})

	t.Run("a short timer delivers on C", func(t *testing.T) {
		// Attributes checked: that a value arrives on C.
		t.Parallel()

		timer := schedule.System.NewTimer(time.Millisecond)
		select {
		case <-timer.C():
		case <-time.After(waitTimeout):
			t.Fatalf("a 1ms System timer did not fire within %s", waitTimeout)
		}
	})

	t.Run("Stop on a pending timer reports it stopped", func(t *testing.T) {
		// Attributes checked: Stop's result.
		t.Parallel()

		timer := schedule.System.NewTimer(time.Hour)
		if !timer.Stop() {
			t.Error("Stop() on an hour-long System timer = false, want true")
		}
	})
}
