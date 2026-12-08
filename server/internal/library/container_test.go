// Tests for IndexedContainer and IndexedContainers, the rule for which
// containers the index carries (#1464).
//
// Package library_test: both functions are exported and are the whole subject.
//
// The rule used to be a two-element list written out twice, once in
// internal/config and once in internal/media, and the two copies were kept
// equal by hand. Every use of either was an exact match of a bare name against
// that list — slices.Contains over "mp4" and "m4v" — with whatever trimming and
// lower-casing the caller wanted done beforehand. These cases pin that, so the
// functions that replace the copies decide exactly what the copies decided.
//
// Scenarios, in TestIndexedContainer:
//  1. the two names the contract's container field holds are indexed — checks:
//     IndexedContainer for mp4 and for m4v
//  2. the match is exact, so a caller keeps doing its own normalising — checks:
//     false for an upper-case name, a name with its dot, a name with
//     surrounding space
//  3. nothing else in the MP4 family is indexed, nor the family's own demuxer
//     name, nor the placeholder media reports for an unknown container —
//     checks: false for each
//  4. the empty string is not indexed — checks: false for ""
//
// And in TestIndexedContainers:
//  5. the list is mp4 and then m4v, bare and lower-case — checks: the returned
//     slice, element for element and in order, since config.Validate's message
//     names them in the order this returns
//  6. every listed name is one IndexedContainer accepts — checks: the two
//     functions against each other
//  7. the list is a copy, so no caller can change the rule — checks: that a
//     slice overwritten and appended to leaves a later call, and
//     IndexedContainer, answering as before
package library_test

import (
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestIndexedContainer covers scenarios 1 to 4. See the file header.
func TestIndexedContainer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		container string
		want      bool
	}{
		// Scenario 1.
		{name: "mp4", container: "mp4", want: true},
		{name: "m4v", container: "m4v", want: true},
		// Scenario 2. internal/media lower-cases an extension before it asks and
		// internal/config refuses an upper-case one before it asks, so neither
		// relied on a case-insensitive answer and neither gets one.
		{name: "an upper-case name", container: "MP4", want: false},
		{name: "a mixed-case name", container: "M4v", want: false},
		// Both callers strip the dot themselves; the list holds bare names.
		{name: "a name with its leading dot", container: ".mp4", want: false},
		{name: "the other name with its leading dot", container: ".m4v", want: false},
		{name: "a name with a leading space", container: " mp4", want: false},
		{name: "a name with a trailing space", container: "mp4 ", want: false},
		// Scenario 3. ffmpeg's demuxer reads all of these, which is exactly why
		// the rule is a list of its own rather than a question put to ffprobe.
		{name: "mov, which ffprobe accepts and the index does not", container: "mov", want: false},
		{name: "3gp", container: "3gp", want: false},
		{name: "m4a", container: "m4a", want: false},
		{name: "mkv", container: "mkv", want: false},
		{name: "the demuxer name ffprobe reports for the whole family", container: "mov,mp4,m4a,3gp,3g2,mj2", want: false},
		{name: "the name a Matroska file is reported under", container: "matroska,webm", want: false},
		{name: "the placeholder for a container nobody could name", container: "unknown", want: false},
		{name: "a name that only starts like an indexed one", container: "mp4v", want: false},
		{name: "a name that only ends like an indexed one", container: "xm4v", want: false},
		// Scenario 4.
		{name: "the empty string, which is what a file with no extension gives", container: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: IndexedContainer's result.
			t.Parallel()

			if got := library.IndexedContainer(tc.container); got != tc.want {
				t.Errorf("IndexedContainer(%q) = %t, want %t", tc.container, got, tc.want)
			}
		})
	}
}

// TestIndexedContainers covers scenarios 5 to 7. See the file header.
func TestIndexedContainers(t *testing.T) {
	t.Parallel()

	// want is spelled out rather than derived, in the order the two replaced
	// copies both listed the names: config.Validate joins this list into the
	// text of a startup error, so the order is part of what an operator reads.
	want := []string{"mp4", "m4v"}

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			// Scenario 5.
			name: "the list is mp4 and then m4v",
			check: func(t *testing.T) {
				// Attributes checked: the returned slice, in order.
				if got := library.IndexedContainers(); !slices.Equal(got, want) {
					t.Errorf("IndexedContainers() = %q, want %q", got, want)
				}
			},
		},
		{
			// Scenario 6.
			name: "every listed name is an indexed container",
			check: func(t *testing.T) {
				// Attributes checked: IndexedContainer for each returned name.
				for _, name := range library.IndexedContainers() {
					if !library.IndexedContainer(name) {
						t.Errorf("IndexedContainer(%q) = false for a name IndexedContainers lists", name)
					}
				}
			},
		},
		{
			// Scenario 7. Overwriting an element is what a shared backing array
			// would leak; the append is what a slice returned with spare
			// capacity over that array would leak.
			name: "changing the returned list changes nothing for the next caller",
			check: func(t *testing.T) {
				// Attributes checked: a second call's slice, and IndexedContainer
				// for a name written into the first call's slice and for the name
				// it replaced.
				first := library.IndexedContainers()
				for i := range first {
					first[i] = "mkv"
				}
				_ = append(first, "mov")

				if got := library.IndexedContainers(); !slices.Equal(got, want) {
					t.Errorf("IndexedContainers() after its result was overwritten = %q, want %q", got, want)
				}
				if library.IndexedContainer("mkv") {
					t.Errorf("IndexedContainer(%q) = true after it was written into a returned list", "mkv")
				}
				if library.IndexedContainer("mov") {
					t.Errorf("IndexedContainer(%q) = true after it was appended to a returned list", "mov")
				}
				for _, name := range want {
					if !library.IndexedContainer(name) {
						t.Errorf("IndexedContainer(%q) = false after a returned list was overwritten", name)
					}
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.check(t)
		})
	}
}
