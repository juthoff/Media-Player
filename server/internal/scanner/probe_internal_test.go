// Tests for classifyProbeFailure: the branch where a single probe failure stops
// a scan root instead of costing one file's row, and the branch that decides
// whether a refusal ffprobe returned costs the file its row at all.
//
// Package scanner, not scanner_test, for the same reason runtime_internal_test.go
// is: classifyProbeFailure and disposition are both unexported, and no public
// entry point (New, Start, Status) exposes the disposition a given error
// classifies to directly — only its downstream effect on the index, which would
// make a wrong classification here indistinguishable from an unrelated bug in
// the removal pass.
//
// Scenarios:
//  1. media.ErrProbeInterrupted, media.ErrMalformedOutput and
//     media.ErrProbeMemoryLimitFailed each classify as abortRoot, with no report
//     reason — checks: the disposition and reason returned, for all three. They
//     share one switch case in probe.go on the same reasoning (a machine fault,
//     not a file fault), and #212 added the third to a case that previously held
//     only the first two; this is the test that would have caught it landing on
//     dropFile or keepFile instead, which is not obvious from reading the switch
//     alone since every other case in it does exactly that.
//  2. a *media.ProbeError is dropped only when ffprobe explained the refusal —
//     checks: the disposition and the reason returned, for a bare non-zero exit
//     carrying no -show_error object and for one carrying a Code and a Message.
//     The two shapes are one switch case in probe.go and differ only in fields
//     that are zero either way for the second reading, so nothing else in this
//     package would notice the split collapsing back: #213 is the regression
//     where every ProbeError was dropFile, and -max_pixels' own message-less
//     refusal (#206) therefore deleted an already-indexed file's row on the
//     next scan.
//  3. media.ErrOutputTooLarge, media.ErrNotRegularFile, fs.ErrPermission,
//     media.ErrNotReadableByChild (wrapped with fs.ErrPermission, as
//     internal/media returns it, #780), media.ErrProbeMemoryCeiling (wrapped,
//     as internal/media returns it, #741) and context.DeadlineExceeded each
//     classify as keepFile with their own constant reason — checks: the
//     disposition and reason returned, for each. ErrNotReadableByChild's row
//     also matches fs.ErrPermission, so its reason being its own rather than
//     ReasonUnreadableFile proves its case comes first. None of the six says
//     anything about the title that was there before the
//     probe failed, so all six are kept rather than dropped; each is its own
//     switch case in probe.go and would otherwise go untested by anything
//     shorter than an end-to-end scan (rescan_test.go drives some of them that
//     way, but not as a direct-call assertion on the classification itself).
//  4. media.ErrProbeDescriptorUnusable classifies as abortRoot, with no report
//     reason — checks: the disposition and reason returned, for the wrapped
//     value internal/media actually produces rather than for the bare sentinel,
//     and the same for a *media.ProbeError carrying the neighbouring shapes that
//     must keep being dropped. Its own switch case in probe.go, placed ahead of
//     the errors.As arm on purpose: ffprobe reports a failed open of /dev/fd/3
//     as a populated -show_error object, so before #324 this arrived here as an
//     ordinary explained refusal and every file in the root was dropped for it —
//     which the next full rescan turns into the removal of the entire library.
//  5. context.Canceled classifies as abortRoot rather than as the per-file
//     timeout beside it — checks: the disposition and reason returned, for the
//     bare sentinel and for a wrapped one. Its case sits first in probe.go's
//     switch precisely so a scan being shut down is never read as thousands of
//     files individually refusing; falling through to the
//     context.DeadlineExceeded case below it would file one report entry per
//     file for a shutdown nobody's library caused.
//  6. an ENOENT is believed only once the file is confirmed gone — checks: the
//     disposition and reason returned for fs.ErrNotExist against a path that
//     still exists on disk (abortRoot) and against one that does not
//     (forgetFile). This is the one disposition that deletes a row and writes
//     no report entry, so the Lstat behind it is the whole of what stops a
//     replaced or unexecutable ffprobe from silently emptying a root.
//  7. an error this package does not recognise keeps the file — checks: the
//     disposition and reason returned for a plain errors.New value. probe.go's
//     default arm: it cannot be reached through a real ffprobe, since every
//     failure internal/media reports classifies into one of the cases above,
//     but the safe default it encodes is what a future internal/media error
//     value would land on, and "safe" here means "does not delete a title".
//  8. media.ErrUIDRangeQuarantined classifies as abortRoot, with no report
//     reason (#1206) — checks: the disposition and reason returned, for the
//     bare sentinel and for the value Probe wraps it in ("media: waiting for a
//     free child uid: %w"). Every uid of the range quarantined is the machine's
//     fault and fails every file of the root alike; before #1206 it fell to the
//     default arm and filed one unreadable-file report per file.
//
// Out of scope: none. Every arm of the switch is asserted on directly. A
// scan-level test of the quarantined range: a Scanner probes through a
// concrete *media.Prober, and nothing outside internal/media can quarantine
// its uid pool, so the classification here is the whole of what this package
// decides.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

func TestClassifyProbeFailureAbortsRootOnMachineFault(t *testing.T) {
	// Attributes checked: disposition and reason, for each of the three errors
	// probe.go's abortRoot case groups together. A disposition value prints as a
	// bare int, so failures below name abortRoot explicitly rather than relying
	// on %v to say what was expected.
	t.Parallel()

	for _, err := range []error{
		media.ErrProbeInterrupted,
		media.ErrMalformedOutput,
		media.ErrProbeMemoryLimitFailed,
	} {
		disposition, reason := classifyProbeFailure(err, "/library/Movies/Example.mp4")
		if disposition != abortRoot {
			t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want abortRoot (%d): a machine "+
				"fault must stop the scan root, not be read as a file's own refusal", err, disposition, abortRoot)
		}
		if reason != "" {
			t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want empty: abortRoot carries no "+
				"report entry", err, reason)
		}
	}
}

// TestClassifyProbeFailureAbortsRootOnAQuarantinedUIDRange covers scenario 8
// in the file header.
func TestClassifyProbeFailureAbortsRootOnAQuarantinedUIDRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// err is the probe failure classified.
		err error
	}{
		{name: "the bare sentinel aborts the root", err: media.ErrUIDRangeQuarantined},
		{
			name: "the wrapped error Probe returns aborts the root",
			err:  fmt.Errorf("media: waiting for a free child uid: %w", media.ErrUIDRangeQuarantined),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the disposition and the reason.
			t.Parallel()

			disposition, reason := classifyProbeFailure(tc.err, "/library/Filme/Beispiel.mp4")
			if disposition != abortRoot {
				t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want abortRoot (%d): every child "+
					"uid quarantined fails every file of the root alike, and reading it per file files "+
					"one report entry per title", tc.err, disposition, abortRoot)
			}
			if reason != "" {
				t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want empty: abortRoot carries no "+
					"report entry", tc.err, reason)
			}
		})
	}
}

// TestClassifyProbeFailureAbortsRootOnAnUnusableDescriptor covers scenario 4 in
// the file header: the case #324 added, and the one shape of probe failure that
// arrives looking exactly like a file's own explained refusal.
func TestClassifyProbeFailureAbortsRootOnAnUnusableDescriptor(t *testing.T) {
	// Attributes checked: the disposition and reason returned, for the wrapped
	// error internal/media really produces and for the bare sentinel, against
	// the two neighbouring shapes that must stay dropFile.
	//
	// The wrapped value is the one that matters. internal/media returns
	// fmt.Errorf("%w: %s", ErrProbeDescriptorUnusable, message) rather than the
	// sentinel itself, so a classification written as an equality comparison
	// instead of errors.Is would pass against the bare value and drop every file
	// in the root in production.
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want disposition
		// wantName is the disposition constant's own name, for a failure
		// message a reader can act on without counting iota.
		wantName   string
		wantReason string
	}{
		{
			name: "the wrapped error internal/media returns aborts the root",
			err: fmt.Errorf("%w: %s", media.ErrProbeDescriptorUnusable,
				"No such file or directory"),
			want:     abortRoot,
			wantName: "abortRoot",
			// Empty: abortRoot removes nothing and records nothing, because
			// there is nothing true to say about this file. Every other file in
			// the root would fail identically.
			wantReason: "",
		},
		{
			name:       "the bare sentinel aborts the root too",
			err:        media.ErrProbeDescriptorUnusable,
			want:       abortRoot,
			wantName:   "abortRoot",
			wantReason: "",
		},
		{
			// The control. ffprobe reports a failed open of /dev/fd/3 through
			// the same -show_error object it reports a bad file through, so the
			// two arrive at this function looking alike — and the new case must
			// not have widened into the one below it, or nothing is ever
			// removed from the index again.
			name: "an ordinary explained refusal still drops the file",
			err: &media.ProbeError{
				ExitCode: 1,
				Code:     -1094995529,
				Message:  "Invalid data found when processing input",
			},
			want:       dropFile,
			wantName:   "dropFile",
			wantReason: "ffprobe rejected the file: Invalid data found when processing input",
		},
		{
			// The near miss on the other side: internal/media leaves a refusal
			// carrying AVERROR(ENOENT) under different wording as a plain
			// *ProbeError, and this function must go on treating it as the
			// file's own explained refusal rather than as a broken deployment.
			name: "AVERROR(ENOENT) under different wording still drops the file",
			err: &media.ProbeError{
				ExitCode: 1,
				Code:     -2,
				Message:  "Invalid argument",
			},
			want:       dropFile,
			wantName:   "dropFile",
			wantReason: "ffprobe rejected the file: Invalid argument",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the disposition and the reason.
			t.Parallel()

			disposition, reason := classifyProbeFailure(tc.err, "/library/Filme/Beispiel.mp4")
			if disposition != tc.want {
				t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want %s (%d) — the "+
					"difference is between stopping one scan root and deleting every title in "+
					"the library on the next full rescan (issue #324)",
					tc.err, disposition, tc.wantName, tc.want)
			}
			if reason != tc.wantReason {
				t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want %q — this string is "+
					"persisted in unmatched_file.reason and served to clients",
					tc.err, reason, tc.wantReason)
			}
		})
	}
}

func TestClassifyProbeFailureOnProbeError(t *testing.T) {
	// Attributes checked: the disposition and the reason returned, for each of
	// the two shapes a *media.ProbeError arrives in. A disposition value prints
	// as a bare int, so the failures below name the constant explicitly rather
	// than relying on %v to say what was expected.
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want disposition
		// wantName is the disposition constant's own name, for a failure
		// message a reader can act on without counting iota.
		wantName   string
		wantReason string
	}{
		{
			name: "a refusal ffprobe did not explain keeps the file",
			// The exact value internal/media builds when ffprobe exits
			// non-zero having printed no -show_error object: probeArgs'
			// -max_pixels and -max_alloc ceilings cut the document off
			// before it is parseable, so Code and Message are left at
			// their zero values (#206). An honestly oversized file — real
			// 8K content — produces this, which is why #213 stopped
			// reading it as the file's own fault.
			err:        &media.ProbeError{ExitCode: 1},
			want:       keepFile,
			wantName:   "keepFile",
			wantReason: ReasonProbeRefusalUnexplained,
		},
		{
			name: "a refusal ffprobe explained still drops the file",
			err: &media.ProbeError{
				ExitCode: 1,
				Code:     -1094995529,
				Message:  "Invalid data found when processing input",
			},
			want:     dropFile,
			wantName: "dropFile",
			// ffprobe read the file and said what was wrong with it, so
			// the reason is its own text rather than one of this
			// package's constants. Unchanged by #213: narrowing what is
			// dropped must not stop a file that really is not media from
			// losing its row.
			wantReason: "ffprobe rejected the file: Invalid data found when processing input",
		},
		{
			name: "a Code with no Message keeps the file too",
			// The rule keys on Message alone, not on Code: Error() itself
			// would still fall back to the bare, unactionable exit status
			// for this shape, so it earns the same treatment as one with no
			// Code either — dropping it here would reopen #213 for a
			// narrower case ffprobe could plausibly still produce.
			err:        &media.ProbeError{ExitCode: 1, Code: -22},
			want:       keepFile,
			wantName:   "keepFile",
			wantReason: ReasonProbeRefusalUnexplained,
		},
		{
			name: "a Message with no Code still drops the file",
			err: &media.ProbeError{
				ExitCode: 1,
				Message:  "Invalid data found when processing input",
			},
			want:       dropFile,
			wantName:   "dropFile",
			wantReason: "ffprobe rejected the file: Invalid data found when processing input",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the disposition and the reason.
			t.Parallel()

			disposition, reason := classifyProbeFailure(tc.err, "/library/Filme/Beispiel.mp4")
			if disposition != tc.want {
				t.Errorf("classifyProbeFailure(%#v, ...) disposition = %d, want %s (%d) — the "+
					"difference is whether an already-indexed title survives the scan that "+
					"could not probe it", tc.err, disposition, tc.wantName, tc.want)
			}
			if reason != tc.wantReason {
				t.Errorf("classifyProbeFailure(%#v, ...) reason = %q, want %q — this string is "+
					"persisted in unmatched_file.reason and served to clients",
					tc.err, reason, tc.wantReason)
			}
		})
	}
}

// TestClassifyProbeFailureKeepsFileForItsOwnFaults covers the four keepFile
// cases besides the ProbeError shapes above: a fault attributable to the file
// itself, or one too transient to blame it for, either way not a reason to
// lose its row.
func TestClassifyProbeFailureKeepsFileForItsOwnFaults(t *testing.T) {
	// Attributes checked: the disposition and the reason, for each error.
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantReason string
	}{
		{
			name: "output too large to parse keeps the file",
			// internal/media cannot tell a file crafted to exhaust memory
			// from one that honestly has that much to describe.
			err:        media.ErrOutputTooLarge,
			wantReason: ReasonProbeOutputTooLarge,
		},
		{
			name: "a file substituted by something not regular keeps the file",
			// A symbolic link, named pipe, device node or directory in the
			// probed file's place says nothing about the title that was
			// there this morning.
			err:        media.ErrNotRegularFile,
			wantReason: ReasonNotRegularFile,
		},
		{
			name:       "a permission refusal keeps the file",
			err:        fs.ErrPermission,
			wantReason: ReasonUnreadableFile,
		},
		{
			name: "a file the media tools' account cannot read keeps the file with its own reason",
			// #780: wrapped exactly as internal/media returns it, so it also
			// matches fs.ErrPermission — the row above. It must be told apart
			// ahead of that case, or the household is told the server cannot
			// read a file the server itself reads fine.
			err:        fmt.Errorf("%w: %w", media.ErrNotReadableByChild, fs.ErrPermission),
			wantReason: ReasonNotReadableByChild,
		},
		{
			name: "an ffprobe that ran out of its memory ceiling keeps the file",
			// #741: ffprobe reports ENOMEM through a full -show_error object,
			// which used to arrive as an explained *media.ProbeError and drop
			// an indexed title. The ceiling is this server's, not the file's.
			err:        fmt.Errorf("%w: Cannot allocate memory", media.ErrProbeMemoryCeiling),
			wantReason: ReasonProbeMemoryCeiling,
		},
		{
			name: "a per-file probe timeout keeps the file",
			// The per-probe deadline, not the scan's — distinct from the
			// context.Canceled case TestClassifyProbeFailureAbortsRootOnMachineFault
			// covers, which stops the whole root instead.
			err:        context.DeadlineExceeded,
			wantReason: ReasonProbeTimedOut,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			disposition, reason := classifyProbeFailure(tc.err, "/library/Filme/Beispiel.mp4")
			if disposition != keepFile {
				t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want keepFile (%d): none of "+
					"these say anything about the title that was there this morning",
					tc.err, disposition, keepFile)
			}
			if reason != tc.wantReason {
				t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want %q — this string is "+
					"persisted in unmatched_file.reason and served to clients", tc.err, reason, tc.wantReason)
			}
		})
	}
}

// TestClassifyProbeFailureAbortsRootOnCancellation covers scenario 5: the case
// probe.go deliberately puts first in its switch.
func TestClassifyProbeFailureAbortsRootOnCancellation(t *testing.T) {
	// Attributes checked: the disposition and the reason, for the bare sentinel
	// and for a wrapped one.
	//
	// The wrapped value matters for the same reason it does for
	// ErrProbeDescriptorUnusable above: internal/media does not promise to hand
	// the sentinel back untouched, and a classification written as an equality
	// comparison would fall through to the per-file timeout case below it and
	// file one unmatched_file row per file in the library for a shutdown.
	t.Parallel()

	for _, err := range []error{
		context.Canceled,
		fmt.Errorf("probing %s: %w", "Filme/Beispiel.mp4", context.Canceled),
	} {
		disposition, reason := classifyProbeFailure(err, "/library/Filme/Beispiel.mp4")
		if disposition != abortRoot {
			t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want abortRoot (%d) — a scan "+
				"being shut down is not a statement about any file, and reading it as one costs "+
				"a report entry per file in the root", err, disposition, abortRoot)
		}
		if reason != "" {
			t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want empty: abortRoot carries no "+
				"report entry", err, reason)
		}
	}
}

// TestClassifyProbeFailureOnMissingFile covers scenario 6: the only disposition
// that removes a row without saying anything about why.
//
// Driven against a real directory rather than an invented path, because the
// branch is a real os.Lstat and the whole point of the case is that the answer
// depends on what is actually on disk rather than on what the error said.
func TestClassifyProbeFailureOnMissingFile(t *testing.T) {
	// Attributes checked: the disposition and the reason, for a path that
	// exists and for one that does not.
	t.Parallel()

	dir := t.TempDir()
	present := filepath.Join(dir, "Casablanca (1942).mp4")
	if err := os.WriteFile(present, smallMP4(), 0o644); err != nil {
		t.Fatalf("staging the file that is still there: %v", err)
	}
	absent := filepath.Join(dir, "Metropolis (1927).mp4")

	tests := []struct {
		name string
		path string
		want disposition
		// wantName is the constant's own name, so a failure reads as more than
		// a pair of iota values.
		wantName string
	}{
		{
			// ENOENT from something other than the file: an ffprobe binary
			// removed or replaced mid-scan reports the same errno through
			// exec. Believing it would delete a row for a file that is still
			// on the mount — and, repeated across the root, empty the library.
			name:     "an ENOENT for a file that is still there aborts the root",
			path:     present,
			want:     abortRoot,
			wantName: "abortRoot",
		},
		{
			// The ordinary case: the household deleted the file between the
			// walk and the probe. Its row goes, and no report entry is written
			// because there is nothing for anyone to act on.
			name:     "an ENOENT for a file that has gone forgets it",
			path:     absent,
			want:     forgetFile,
			wantName: "forgetFile",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the disposition and the reason.
			t.Parallel()

			disposition, reason := classifyProbeFailure(fs.ErrNotExist, tc.path)
			if disposition != tc.want {
				t.Errorf("classifyProbeFailure(fs.ErrNotExist, %q) disposition = %d, want %s (%d) "+
					"— the Lstat is what tells a deleted file apart from a broken deployment, "+
					"and getting it wrong empties a root in silence",
					tc.path, disposition, tc.wantName, tc.want)
			}
			if reason != "" {
				t.Errorf("classifyProbeFailure(fs.ErrNotExist, %q) reason = %q, want empty: "+
					"neither of these two dispositions writes a report entry", tc.path, reason)
			}
		})
	}
}

// TestClassifyProbeFailureOnAnUnrecognisedError covers scenario 7: probe.go's
// default arm.
//
// It cannot be reached through a real ffprobe — every failure internal/media
// reports classifies into one of the named cases — which is exactly why the
// default is worth pinning: it is what a value added to internal/media, and not
// added here, would land on, and the only acceptable answer is the one that
// costs the household nothing.
func TestClassifyProbeFailureOnAnUnrecognisedError(t *testing.T) {
	// Attributes checked: the disposition and the reason.
	t.Parallel()

	err := errors.New("a failure mode internal/media does not have yet")

	disposition, reason := classifyProbeFailure(err, "/library/Filme/Beispiel.mp4")
	if disposition != keepFile {
		t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want keepFile (%d) — an error "+
			"this package cannot explain says nothing about the file, so the default must be the "+
			"one that keeps the title rather than the one that deletes it",
			err, disposition, keepFile)
	}
	if reason != ReasonUnreadableFile {
		t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want %q", err, reason, ReasonUnreadableFile)
	}
}
