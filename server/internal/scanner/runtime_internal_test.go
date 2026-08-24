// Tests for the one thing in this package that cannot be reached from outside
// it: the bound runtimeOf puts on a probed runtime before converting it.
//
// Package scanner, not scanner_test, and that is the exception rather than a
// slip. Every other test file here drives the package through New, Start and
// Status, which is what proves the API the rest of the server uses. This one
// cannot: a non-positive runtime, NaN and either infinity are all refused by
// internal/media's parseFloat before they could reach a column, so no probe can
// produce them and no scan can carry one in. They reach runtimeOf only from a
// row written by some other build, or by a future change to what the index
// accepts, and a bound nothing can test is a bound nobody can rely on.
//
// A positive runtime shorter than a nanosecond is unreachable for a different
// and weaker reason: parseFloat accepts it, and what keeps it out is only that
// ffprobe prints six decimals, so the smallest runtime it can report is a
// thousand nanoseconds. That is why the floor is tested here too rather than
// treated as impossible.
//
// What is reachable end to end is a runtime large enough to overflow the
// conversion — parseFloat accepts any positive finite number, because a duration
// is not something it can second-guess. That is the family the last three rows
// below exist for, and it is the one a container can produce by describing
// itself.
//
// Scenarios:
//  1. the values that name a frame convert exactly — checks: the reported
//     usability and the Duration, over a nil runtime, zero, a negative, an
//     ordinary runtime, a fractional one, one too short to round to a
//     nanosecond, exactly one nanosecond, NaN, both infinities, the largest
//     runtime that still converts, the first one past it, and one no container
//     could mean
//
// Out of scope:
//   - What the offset inside that duration is, which is internal/media's
//     thumbnailOffset and is covered by the argv pin there.
package scanner

import (
	"math"
	"testing"
	"time"
)

// TestRuntimeOf covers the bound on a probed runtime.
//
// See scenario 1 in the file header.
func TestRuntimeOf(t *testing.T) {
	t.Parallel()

	// The first float64 at or above which the conversion is no longer defined.
	// float64 cannot hold math.MaxInt64 — it rounds up to 2^63 — so this is one
	// nanosecond-worth past the largest Duration rather than exactly it, which
	// is the boundary the strict comparison in runtimeOf turns on.
	overflowSeconds := float64(math.MaxInt64) / float64(time.Second)
	// The largest runtime that does convert: the float64 immediately below it.
	largestSeconds := math.Nextafter(overflowSeconds, 0)

	tests := []struct {
		name    string
		seconds *float64
		want    time.Duration
		usable  bool
	}{
		{name: "a row that was never probed", seconds: nil},
		{name: "a runtime of zero", seconds: ptrTo(0.0)},
		{name: "a negative runtime", seconds: ptrTo(-1.0)},
		{
			name:    "an ordinary film",
			seconds: ptrTo(5460.5),
			want:    5460500 * time.Millisecond,
			usable:  true,
		},
		{
			name:    "a runtime shorter than a second",
			seconds: ptrTo(0.25),
			want:    250 * time.Millisecond,
			usable:  true,
		},
		{
			// The floor, and the reason it is a nanosecond rather than "more
			// than zero seconds": this converts to a zero Duration, which
			// internal/media then refuses — a warning per scan, for ever, for a
			// file this function would have called usable. No container reports
			// such a runtime, ffprobe printing six decimals, so it is refused
			// here to keep the claim in the name exact rather than because
			// anything produces it.
			name:    "a runtime too short to round to a nanosecond",
			seconds: ptrTo(1e-12),
		},
		{
			name:    "a runtime of exactly one nanosecond",
			seconds: ptrTo(1e-9),
			want:    time.Nanosecond,
			usable:  true,
		},
		// Unreachable through a scan — parseFloat refuses all three before they
		// can reach a column — and asserted anyway, because the row has been
		// through SQLite since then and the bound is the last thing standing.
		{name: "a runtime that is not a number", seconds: ptrTo(math.NaN())},
		{name: "an infinite runtime", seconds: ptrTo(math.Inf(1))},
		{name: "a negatively infinite runtime", seconds: ptrTo(math.Inf(-1))},
		{
			// The assertion that makes the conversion architecture-independent.
			// Past this point arm64 saturates to the largest Duration and amd64
			// wraps to the smallest, so the same file would be skipped on a
			// developer's machine and seeked to nonsense on the Pi.
			name:    "the largest runtime that still converts",
			seconds: &largestSeconds,
			want:    time.Duration(largestSeconds * float64(time.Second)),
			usable:  true,
		},
		{
			name:    "the first runtime that does not",
			seconds: &overflowSeconds,
		},
		{name: "a runtime no container could mean", seconds: ptrTo(1e30)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the runtime is reported usable, and
			// the Duration returned with it.
			t.Parallel()

			got, usable := runtimeOf(tc.seconds)
			if usable != tc.usable {
				t.Fatalf("runtimeOf() usable = %v, want %v", usable, tc.usable)
			}
			if got != tc.want {
				t.Errorf("runtimeOf() = %v, want %v", got, tc.want)
			}
			// A refused runtime reports the zero Duration rather than whatever
			// the conversion would have produced, so a caller that ignored the
			// flag would seek to the start rather than somewhere undefined.
			if !usable && got != 0 {
				t.Errorf("runtimeOf() = %v for a refused runtime, want 0", got)
			}
		})
	}
}

// ptrTo returns a pointer to v, which is how an optional column is spelled.
func ptrTo[T any](v T) *T { return &v }
