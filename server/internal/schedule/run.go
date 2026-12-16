package schedule

import (
	"context"
	"time"
)

// Timer is a pending wake-up: C delivers once when it fires, and Stop cancels
// it. It is the part of *time.Timer that Run uses, as an interface so a test
// can fire one by hand.
type Timer interface {
	// C returns the channel that receives the time when the timer fires.
	C() <-chan time.Time
	// Stop cancels the timer, reporting whether it was still pending.
	Stop() bool
}

// Clock is where Run reads the time and arms its timers. System is the real
// one; a test passes its own.
type Clock interface {
	// Now returns the current time, in the location Next should work in.
	Now() time.Time
	// NewTimer arms a timer that fires once, d from now.
	NewTimer(d time.Duration) Timer
}

// System is the real clock: time.Now, in the process's local zone, and
// time.NewTimer.
var System Clock = systemClock{}

// systemClock is System's type.
type systemClock struct{}

// Now returns time.Now.
func (systemClock) Now() time.Time { return time.Now() }

// NewTimer returns a time.NewTimer wrapped as a Timer.
func (systemClock) NewTimer(d time.Duration) Timer { return systemTimer{time.NewTimer(d)} }

// systemTimer adapts *time.Timer, whose channel is a field, to Timer.
type systemTimer struct {
	// timer is the wrapped timer.
	timer *time.Timer
}

// C returns the wrapped timer's channel.
func (t systemTimer) C() <-chan time.Time { return t.timer.C }

// Stop stops the wrapped timer.
func (t systemTimer) Stop() bool { return t.timer.Stop() }

// Run calls fire at at, every day, until ctx is done, and then returns.
//
// fire runs on Run's own goroutine, with ctx, and the next wait is measured
// from the clock's reading after it returns, so a slow fire neither overlaps
// the next one nor moves it. Once ctx is done fire is never called again, even
// when the timer went off at the same moment: a run that starts while the
// server shuts down would only be cut short. A timer that went off before the
// wall clock reached the target — the clock was stepped back under it — is
// re-armed for the rest of the wait rather than fired early.
func Run(ctx context.Context, at Daily, clock Clock, fire func(context.Context)) {
	now := clock.Now()
	target := at.Next(now)
	for ctx.Err() == nil {
		timer := clock.NewTimer(target.Sub(now))
		var fired time.Time
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case fired = <-timer.C():
		}
		// Both can be ready together, and select picks between them at random.
		if ctx.Err() != nil {
			return
		}
		// A timer delivers the wall-clock time it fired at, which is the reading
		// the target has to be compared with.
		// INVARIANT: target carries no monotonic reading (Next builds it with
		// time.Date), so Before and Sub compare wall clocks; one made with
		// now.Add would compare elapsed time and silence this check. See the
		// time package's "Monotonic Clocks".
		if fired.Before(target) {
			now = fired
			continue
		}
		fire(ctx)
		now = clock.Now()
		target = at.Next(now)
	}
}
