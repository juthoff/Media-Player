package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Daily is a time of day, to the minute, that something happens at once a
// day. The zero value is midnight.
type Daily struct {
	// Hour is the hour, 0 to 23.
	Hour int
	// Minute is the minute, 0 to 59.
	Minute int
}

// ParseDaily reads s as a 24-hour time of day: one or two digits of hour, a
// colon, and exactly two digits of minute, from 0:00 to 23:59.
//
// Nothing around the time is tolerated — no space, no sign, no seconds, no
// "pm" — because the caller is a configuration loader that trims what a person
// typed before it gets here, and anything left over is a value that would
// otherwise be read as something its writer did not mean. Only ASCII digits
// count: strconv.Atoi alone would let a sign through, so each byte is checked.
func ParseDaily(s string) (Daily, error) {
	hour, minute, ok := strings.Cut(s, ":")
	if !ok || len(hour) < 1 || len(hour) > 2 || len(minute) != 2 || !asciiDigits(hour) || !asciiDigits(minute) {
		return Daily{}, fmt.Errorf("%q is not a time of day such as 03:00", s)
	}
	// Neither can fail: both are one or two ASCII digits.
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if h > 23 || m > 59 {
		return Daily{}, fmt.Errorf("%q is not a time of day between 00:00 and 23:59", s)
	}
	return Daily{Hour: h, Minute: m}, nil
}

// asciiDigits reports whether s is made of the ASCII digits 0 to 9 alone.
func asciiDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// String renders d as zero-padded HH:MM, the form ParseDaily reads back.
func (d Daily) String() string {
	return fmt.Sprintf("%02d:%02d", d.Hour, d.Minute)
}

// Next returns the first instant strictly after after whose wall clock, in
// after's own location, reads d — once per calendar day.
//
// A day on which d already came at or before after is done, even if the same
// wall-clock time comes round again later that day, which it does once a year
// when the clocks go back; the run then waits for the next day. A day on which
// d does not exist, because the clocks skip over it, still has its run, at the
// instant time.Date normalises the missing time to. The package doc gives the
// reasons for both.
func (d Daily) Next(after time.Time) time.Time {
	loc := after.Location()
	year, month, day := after.Date()
	// Two days are always enough: the first day that has not had its run is
	// either after's own or the one after it.
	for offset := 0; ; offset++ {
		if first := d.firstOn(year, month, day+offset, loc); first.After(after) {
			return first
		}
	}
}

// firstOn returns the earliest instant on the given date in loc whose wall
// clock reads d. day may overflow the month; time.Date normalises it.
//
// time.Date alone does not answer this. Where the clocks go back and d happens
// twice, it picks one of the two without promising which, so the instant is
// worked out from each UTC offset the zone uses around that time instead, and
// the earliest one that really reads d is taken. Where the clocks skip over d
// no offset gives it, and time.Date's own normalisation is the answer.
func (d Daily) firstOn(year int, month time.Month, day int, loc *time.Location) time.Time {
	normalised := time.Date(year, month, day, d.Hour, d.Minute, 0, 0, loc)
	// The wall-clock reading written as if it were UTC: subtracting a zone's
	// offset from it gives the instant that reads d in that offset.
	wall := time.Date(year, month, day, d.Hour, d.Minute, 0, 0, time.UTC)
	wantYear, wantMonth, wantDay := wall.Date()

	var earliest time.Time
	// Twelve hours either side covers every daylight-saving change, none of
	// which shifts by more than a few hours. A zone that jumped the date line
	// and skipped a whole day (Samoa, 2011) yields no match here and falls
	// through to normalised, which Next then rejects or accepts like any day.
	for _, probe := range []time.Time{normalised.Add(-12 * time.Hour), normalised, normalised.Add(12 * time.Hour)} {
		_, offset := probe.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		y, m, dd := candidate.Date()
		if y != wantYear || m != wantMonth || dd != wantDay || candidate.Hour() != d.Hour || candidate.Minute() != d.Minute {
			continue
		}
		if earliest.IsZero() || candidate.Before(earliest) {
			earliest = candidate
		}
	}
	if earliest.IsZero() {
		return normalised
	}
	return earliest
}
