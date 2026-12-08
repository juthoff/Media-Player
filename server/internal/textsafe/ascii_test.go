// Tests for IsASCII, which reports whether a string holds nothing but ASCII
// bytes.
//
// Package textsafe_test: IsASCII is exported for internal/config's host-name
// check as well as for this package's own lookalike escape, so it is asserted
// from outside, the way config uses it.
//
// Scenarios, all in TestIsASCII:
//  1. the empty string and strings of ASCII bytes alone are ASCII — checks: the
//     returned bool, for the empty string, letters, a host name, a path, a NUL,
//     a DEL, which is the last ASCII byte, and all 128 ASCII bytes in a row
//  2. any byte from 0x80 up makes a string not ASCII, wherever it stands —
//     checks: the returned bool, for a two-byte letter alone, at the front, in
//     the middle and at the end of ASCII text, a three-byte and a four-byte
//     rune, the lone bytes 0x80 and 0xFF, which are not valid UTF-8, and a
//     no-break space
//
// Out of scope: what a caller does with the answer — config_test.go drives
// the host-name rule, escape_internal_test.go the escape's ASCII fast path.
package textsafe_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// TestIsASCII checks IsASCII at both ends of the ASCII range and at every
// position a byte outside it can stand in. See the file header.
func TestIsASCII(t *testing.T) {
	t.Parallel()

	// everyASCIIByte is the bytes 0x00 to 0x7F in order, the whole of ASCII.
	everyASCIIByte := make([]byte, 0x80)
	for i := range everyASCIIByte {
		everyASCIIByte[i] = byte(i)
	}

	tests := []struct {
		name string
		in   string
		want bool
	}{
		// True for the empty string: no byte of it is outside ASCII.
		{name: "the empty string", in: "", want: true},
		{name: "letters", in: "abc", want: true},
		{name: "a host name", in: "media-player.fritz.box", want: true},
		{name: "a path", in: "Dark/Season 01/01 - Pilot.mp4", want: true},
		{name: "a NUL", in: "\x00", want: true},
		{name: "a DEL, the last ASCII byte", in: "\x7F", want: true},
		{name: "every ASCII byte", in: string(everyASCIIByte), want: true},

		{name: "a two-byte letter alone", in: "ü", want: false},
		{name: "a two-byte letter at the front", in: "über.local", want: false},
		{name: "a two-byte letter in the middle", in: "k" + "ü" + "che.local", want: false},
		{name: "a two-byte letter at the end", in: "men" + "ü", want: false},
		{name: "a three-byte rune", in: "a" + string(rune(0x6771)) + "b", want: false},
		{name: "a four-byte rune", in: "a" + string(rune(0x1D159)) + "b", want: false},
		{name: "the first byte past ASCII, on its own", in: "\x80", want: false},
		{name: "the last byte, on its own", in: "a\xFF", want: false},
		{name: "a no-break space", in: "a" + noBreakSpace + "b", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attribute checked: the returned bool.
			t.Parallel()

			if got := textsafe.IsASCII(tc.in); got != tc.want {
				t.Errorf("IsASCII(%q) = %t, want %t", tc.in, got, tc.want)
			}
		})
	}
}
