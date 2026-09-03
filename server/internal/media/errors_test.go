// Tests for descriptorOpenFailed, the predicate that separates "ffprobe could
// not open probeDescriptorPath at all" from "ffprobe read what was behind it
// and refused the content" (issues #324 and #332).
//
// Package media, not media_test: descriptorOpenFailed is unexported, and every
// exported route to it — Prober.output's reclassification, verifyProbeDescriptor's
// own rejection — reaches it only after a child process has run, which would
// make a wrong answer here indistinguishable from a fault in the fake standing
// in for that child. The predicate is a pure function over two fields and is
// worth pinning on its own; descriptorunusable_test.go is where the same
// distinction is asserted through New and Probe.
//
// What makes this worth a test of its own rather than an inlined comparison:
// both halves of each pair's conjunction are load-bearing and neither is
// obvious. Matching a code alone would misread any unrelated AVERROR sharing
// it as a broken deployment and abort a scan root for it; matching a message
// alone would do the same for any build whose prose happens to coincide. Each
// row below fails if either half of its pair is dropped.
//
// Scenarios:
//  1. ffprobe's own failed-open shapes are recognised — checks: descriptorOpenFailed
//     returns true for Code -2 with Message "No such file or directory"
//     (AVERROR(ENOENT)) and for Code -13 with Message "Permission denied"
//     (AVERROR(EACCES))
//  2. a refusal that is not a failed open is not recognised — checks: the return
//     for an ordinary content refusal, for each pair's code under the other's
//     message, for each pair's message under an unrelated code, for a
//     zero-valued ProbeError, for a Message-less error carrying only a code,
//     and for a message differing only in case or trailing space
//  3. a nil *ProbeError is not recognised — checks: the return for nil, which is
//     what Prober.output would pass if it ever called this before building the
//     error
//
// Out of scope:
//   - ProbeError.ExitCode, which the predicate deliberately ignores: ffprobe's
//     exit status for a failed open is not fixed across builds, and output has
//     already established the run failed by the time this is asked.
//   - What callers do with a true answer, which descriptorunusable_test.go and
//     internal/scanner's probe_internal_test.go own.
package media

import "testing"

// TestProbeErrorUnexplained covers ProbeError.Unexplained, the exported
// counterpart to this file's unexported predicates: it reports whether
// ffprobe's refusal came with -show_error's own explanation, the same
// empty-Message test Error uses to choose its fallback rendering.
func TestProbeErrorUnexplained(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  ProbeError
		want bool
	}{
		{
			name: "a Message-less error is unexplained",
			err:  ProbeError{ExitCode: 1},
			want: true,
		},
		{
			name: "an error carrying -show_error's Message is explained",
			err:  ProbeError{ExitCode: 1, Code: -1094995529, Message: "Invalid data found when processing input"},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attribute checked: Unexplained's return, against ProbeError.Message.
			t.Parallel()

			if got := tc.err.Unexplained(); got != tc.want {
				t.Errorf("ProbeError{Message: %q}.Unexplained() = %t, want %t", tc.err.Message, got, tc.want)
			}
		})
	}
}

// TestDescriptorOpenFailed covers the predicate itself. See the file header.
func TestDescriptorOpenFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  *ProbeError
		want bool
	}{
		{
			// The shape a real ffprobe prints into -show_error when the operand
			// it was handed cannot be opened: AVERROR(ENOENT) is -2 on every
			// platform this package targets, and libavutil renders it with
			// strerror's own POSIX wording.
			name: "AVERROR(ENOENT) with libavutil's own wording is a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2, Message: "No such file or directory"},
			want: true,
		},
		{
			// The shape an LSM/seccomp policy or a restrictive container profile
			// produces: the /dev/fd path resolves but open() itself is denied.
			// AVERROR(EACCES) is -13 on every platform this package targets,
			// rendered the same libavutil-falls-back-to-strerror way ENOENT is.
			name: "AVERROR(EACCES) with libavutil's own wording is a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -13, Message: "Permission denied"},
			want: true,
		},
		{
			// The overwhelmingly common real refusal, and the one that must keep
			// costing the file its row rather than aborting the root.
			name: "an ordinary content refusal is not a failed open",
			err: &ProbeError{
				ExitCode: 1,
				Code:     -1094995529,
				Message:  "Invalid data found when processing input",
			},
			want: false,
		},
		{
			// ENOENT reaches ffprobe from places that are not an open of the
			// operand — a missing font file behind a filter, say. Without the
			// message half, this row would abort a scan root over one file.
			name: "the right code under a different message is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2, Message: "Invalid argument"},
			want: false,
		},
		{
			// The mirror: a build whose prose for some unrelated fault happens to
			// coincide. Without the code half, this row would abort a scan root
			// on wording alone.
			name: "the right message under a different code is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -22, Message: "No such file or directory"},
			want: false,
		},
		{
			// The EACCES pair, on the same rule: neither half alone may abort a
			// scan root.
			name: "the right EACCES code under a different message is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -13, Message: "Invalid argument"},
			want: false,
		},
		{
			name: "the right EACCES message under a different code is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -22, Message: "Permission denied"},
			want: false,
		},
		{
			// The cross: each pair's own code paired with the other's own
			// message, rather than either half alone or an unrelated third
			// value. A predicate that matched any recognized code against any
			// recognized message, rather than the two as a pair, would pass
			// every row above this one.
			name: "AVERROR(ENOENT)'s code under AVERROR(EACCES)'s message is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2, Message: "Permission denied"},
			want: false,
		},
		{
			name: "AVERROR(EACCES)'s code under AVERROR(ENOENT)'s message is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -13, Message: "No such file or directory"},
			want: false,
		},
		{
			// What output builds when ffprobe exits non-zero having printed no
			// -show_error object at all — probeArgs' own decode bound cutting the
			// document off is the case that produces it (#206). Zero is not -2,
			// so it must not read as a failed open.
			name: "a ProbeError with no error object at all is not a failed open",
			err:  &ProbeError{ExitCode: 1},
			want: false,
		},
		{
			name: "the code alone, with no message, is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2},
			want: false,
		},
		{
			// Pinned deliberately: the comparison is exact rather than folded or
			// trimmed, so a future build that reworded even this much would be
			// treated as an ordinary refusal rather than silently matched.
			name: "a message differing only in case is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2, Message: "no such file or directory"},
			want: false,
		},
		{
			name: "a message differing only by trailing space is not a failed open",
			err:  &ProbeError{ExitCode: 1, Code: -2, Message: "No such file or directory "},
			want: false,
		},
		{
			name: "a nil error is not a failed open",
			err:  nil,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: descriptorOpenFailed's return, against
			// ProbeError.Code and ProbeError.Message.
			t.Parallel()

			if got := descriptorOpenFailed(tc.err); got != tc.want {
				t.Errorf("descriptorOpenFailed(%#v) = %t, want %t — a true answer aborts the "+
					"scan root and removes nothing, a false one lets the failure be read as this "+
					"file's own refusal and costs it its index row (issues #324 and #332)", tc.err, got, tc.want)
			}
		})
	}
}
