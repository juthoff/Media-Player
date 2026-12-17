// Package schedule decides when something that happens once a day happens
// next, and waits for it: the nightly library rescan (#44) is its one user.
//
// It holds no knowledge of scans. A Daily is a wall-clock time of day, "03:00",
// parsed from the text the configuration carries; Next turns it into the next
// instant in a given location; Run waits for that instant and calls back, again
// and again, until its context ends. cmd/mediaserver supplies the callback that
// starts a scan, and internal/config parses the setting with ParseDaily so an
// invalid value fails the boot with the setting's name.
//
// # Why a time of day rather than a cron expression
//
// One run a day is the whole requirement: a scan is incremental, so running it
// more often buys little, and a household that wants a file seen sooner presses
// Rescan. A time of day needs no dependency, reads the same in a YAML file and
// on the Home Assistant add-on form, and can be checked there with a short
// pattern. A cron expression would need a parser this repository would have to
// add or write, for flexibility nobody has asked for.
//
// # Wall clock, not elapsed time
//
// The time is a wall-clock time in the server's local zone, which is what a
// person setting "03:00" means. Next therefore works in its argument's
// location, through the two daylight-saving changes a year:
//
//   - On a spring-forward day the time may not exist. The run happens anyway,
//     that day, at the instant time.Date normalises the missing time to — 02:30
//     in a zone that skips from 02:00 to 03:00 runs at 03:30.
//   - On a fall-back day the time may happen twice. The run happens at the
//     first, and the second is skipped: a daily run is once per calendar day.
//
// Run measures each wait from a fresh reading of the clock, after the previous
// callback has returned, so a scan that takes an hour does not push the next
// night's start later. A timer counts elapsed time, though, and the wall clock
// can step under it — a Raspberry Pi has no real-time clock and corrects its
// time over the network — so Run compares the wall-clock time the timer fired
// at with the target and waits out the rest when it has not been reached yet.
// A clock stepped forward makes a run late, never early, and none is lost.
//
// # Testing
//
// The Clock interface is the seam: Run reads the time and arms its timers only
// through it, so a test drives every wait by hand and never sleeps. System is
// the real clock.
package schedule
