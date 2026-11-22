// Tests for the helpers that turn ffprobe's format.tags into Info's descriptive
// fields: the case-insensitive lookup, the one-line cleaning, and the two number
// readers that treat anything they cannot vouch for as absent.
//
// Package media, not media_test: every helper here is unexported, and Probe
// exercises them only in combination — probe_test.go's TestProbeTags covers
// that surface, and this file covers the edges one helper at a time.
//
// Scenarios:
//  1. tagValue finds a key whatever its case, prefers the exact lowercase
//     spelling, settles two other spellings by byte order rather than by map
//     order, and reports a value that is not a JSON string as absent — checks:
//     the returned text and the found flag
//  2. cleanTagLine is cleanDescription with every whitespace run collapsed to
//     one space, cut to maxTagLineRunes — checks: the returned text for
//     newlines, tabs, control and bidi characters, text that is blank once
//     cleaned, and lines past the cap in single- and multi-byte characters
//  3. tagYear reads the year a date tag starts with — checks: the year (or nil)
//     for a bare year, an ISO date, an RFC 3339 timestamp, surrounding space,
//     an undelimited date, a short number, text, and a year out of range
//  4. boundedTagInt reads a plain decimal within bounds — checks: the value (or
//     nil) at both bounds, just past them, with a sign, with leading zeros,
//     with a fraction, with surrounding space, and for a number too large for
//     an int
//
// Out of scope:
//   - Which tag feeds which Info field, which TestProbeTags covers through Probe.
package media

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// rawTags builds a tags map from key/value pairs, each value already JSON.
func rawTags(pairs ...string) map[string]json.RawMessage {
	tags := make(map[string]json.RawMessage, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		tags[pairs[i]] = json.RawMessage(pairs[i+1])
	}
	return tags
}

// intPointer renders an optional int for a failure message.
func intPointer(p *int) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

// TestTagValue covers the lookup. See scenario 1 in the file header.
func TestTagValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tags      map[string]json.RawMessage
		key       string
		want      string
		wantFound bool
	}{
		{
			name:      "the lowercase key ffprobe's mov demuxer prints",
			tags:      rawTags("title", `"Der Schuh des Manitu"`),
			key:       "title",
			want:      "Der Schuh des Manitu",
			wantFound: true,
		},
		{
			// Matroska and some taggers spell their keys in capitals, and the
			// issue asks for the match not to care.
			name:      "an uppercase key is the same tag",
			tags:      rawTags("TITLE", `"Manitu"`),
			key:       "title",
			want:      "Manitu",
			wantFound: true,
		},
		{
			name:      "the exact lowercase spelling wins over another one",
			tags:      rawTags("TITLE", `"upper"`, "title", `"lower"`, "Title", `"mixed"`),
			key:       "title",
			want:      "lower",
			wantFound: true,
		},
		{
			// Without the lowercase key there is no spelling the issue prefers,
			// so the answer has to come from something other than Go's map
			// order: the byte-wise smallest key, which puts capitals first.
			name:      "two other spellings are settled by byte order",
			tags:      rawTags("Title", `"mixed"`, "TITLE", `"upper"`),
			key:       "title",
			want:      "upper",
			wantFound: true,
		},
		{
			name:      "a key that is not there is absent",
			tags:      rawTags("genre", `"Comedy"`),
			key:       "title",
			wantFound: false,
		},
		{
			name:      "no tags at all",
			tags:      nil,
			key:       "title",
			wantFound: false,
		},
		{
			// ffprobe prints every tag as a string, but the document is decoded
			// from a child process reading bytes nobody here wrote. A number
			// where text belongs is a tag this package cannot read, not a reason
			// to lose the probe.
			name:      "a value that is not a JSON string is absent",
			tags:      rawTags("title", `42`),
			key:       "title",
			wantFound: false,
		},
		{
			name:      "an object where text belongs is absent",
			tags:      rawTags("title", `{"nested":"x"}`),
			key:       "title",
			wantFound: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned text and the found flag.
			t.Parallel()

			// Run repeatedly: a lookup that leaned on map iteration order would
			// pass some runs of the tie-breaking rows and fail others.
			for range 50 {
				got, found := tagValue(tc.tags, tc.key)
				if found != tc.wantFound || got != tc.want {
					t.Fatalf("tagValue(%q) = (%q, %t), want (%q, %t)", tc.key, got, found, tc.want, tc.wantFound)
				}
			}
		})
	}
}

// TestCleanTagLine covers the one-line cleaning. See scenario 2 in the file
// header.
func TestCleanTagLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "ordinary text is unchanged", raw: "Der Schuh des Manitu", want: "Der Schuh des Manitu"},
		{name: "surrounding space is trimmed", raw: "  Manitu \t", want: "Manitu"},
		{name: "a newline becomes a space", raw: "Der Schuh\ndes Manitu", want: "Der Schuh des Manitu"},
		{name: "a run of whitespace becomes one space", raw: "Der \t\n Schuh", want: "Der Schuh"},
		{name: "a carriage return is dropped with the other controls", raw: "Der\r Schuh", want: "Der Schuh"},
		{name: "a bidi override is dropped", raw: "Der \u202eSchuh", want: "Der Schuh"},
		{name: "text that is blank once cleaned is empty", raw: " \u202e\n\t ", want: ""},
		// A line is capped far below a description: nothing a household calls a
		// title or a show runs to kilobytes, and a scan holds a root's rows at once.
		{
			name: "a line past the cap is cut to it",
			raw:  strings.Repeat("a", maxTagLineRunes+50),
			want: strings.Repeat("a", maxTagLineRunes),
		},
		{
			name: "the cap counts characters, not bytes",
			raw:  strings.Repeat("é", maxTagLineRunes+50),
			want: strings.Repeat("é", maxTagLineRunes),
		},
		{
			name: "a cut that lands after a space leaves no trailing space",
			raw:  strings.Repeat("a", maxTagLineRunes-1) + " bcd",
			want: strings.Repeat("a", maxTagLineRunes-1),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned text.
			t.Parallel()

			if got := cleanTagLine(tc.raw); got != tc.want {
				t.Errorf("cleanTagLine(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// TestTagYear covers the date reader. See scenario 3 in the file header.
func TestTagYear(t *testing.T) {
	t.Parallel()

	year := func(v int) *int { return &v }
	tests := []struct {
		name string
		raw  string
		want *int
	}{
		{name: "a bare year", raw: "2001", want: year(2001)},
		{name: "an ISO date", raw: "2001-07-19", want: year(2001)},
		{name: "an RFC 3339 timestamp", raw: "2001-07-19T07:00:00Z", want: year(2001)},
		{name: "a date and time with a space", raw: "2001-07-19 07:00:00", want: year(2001)},
		{name: "surrounding space", raw: " 2001 ", want: year(2001)},
		{name: "the first year the naming package accepts", raw: "1888", want: year(1888)},
		{name: "the last year the naming package accepts", raw: "2999", want: year(2999)},
		// Eight digits could be a date or a very large year, and guessing
		// which would store a confident wrong answer.
		{name: "an undelimited date is ambiguous", raw: "20010719", want: nil},
		{name: "a two-digit year", raw: "01", want: nil},
		{name: "ffprobe's N/A", raw: "N/A", want: nil},
		{name: "text before the year", raw: "c. 2001", want: nil},
		{name: "a year before film", raw: "1700", want: nil},
		{name: "a year past the naming package's bound", raw: "3000", want: nil},
		{name: "nothing at all", raw: "", want: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the year, or nil.
			t.Parallel()

			if got := tagYear(tc.raw); !sameInt(got, tc.want) {
				t.Errorf("tagYear(%q) = %s, want %s", tc.raw, intPointer(got), intPointer(tc.want))
			}
		})
	}
}

// TestBoundedTagInt covers the number reader. See scenario 4 in the file
// header.
func TestBoundedTagInt(t *testing.T) {
	t.Parallel()

	value := func(v int) *int { return &v }
	tests := []struct {
		name   string
		raw    string
		lo, hi int
		want   *int
	}{
		{name: "the lower bound", raw: "0", lo: 0, hi: 9999, want: value(0)},
		{name: "the upper bound", raw: "9999", lo: 0, hi: 9999, want: value(9999)},
		{name: "just below the lower bound", raw: "0", lo: 1, hi: 9999, want: nil},
		{name: "just past the upper bound", raw: "10000", lo: 0, hi: 9999, want: nil},
		{name: "leading zeros", raw: "007", lo: 0, hi: 9999, want: value(7)},
		{name: "surrounding space", raw: " 3 ", lo: 0, hi: 9999, want: value(3)},
		// strconv.Atoi accepts a sign; a season or episode number never has one.
		{name: "a plus sign", raw: "+3", lo: 0, hi: 9999, want: nil},
		{name: "a minus sign", raw: "-1", lo: 0, hi: 9999, want: nil},
		{name: "a fraction", raw: "1.5", lo: 0, hi: 9999, want: nil},
		{name: "text", raw: "abc", lo: 0, hi: 9999, want: nil},
		{name: "nothing at all", raw: "", lo: 0, hi: 9999, want: nil},
		{name: "a number too large for an int", raw: "99999999999999999999999", lo: 0, hi: 9999, want: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the value, or nil.
			t.Parallel()

			if got := boundedTagInt(tc.raw, tc.lo, tc.hi); !sameInt(got, tc.want) {
				t.Errorf("boundedTagInt(%q, %d, %d) = %s, want %s",
					tc.raw, tc.lo, tc.hi, intPointer(got), intPointer(tc.want))
			}
		})
	}
}

// sameInt reports whether two optional ints agree, counting nil as a value.
func sameInt(got, want *int) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}
