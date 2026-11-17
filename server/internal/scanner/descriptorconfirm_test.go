// Tests for what a full rescan does when one file's probe comes back looking
// like a broken /dev/fd (#784).
//
// internal/media reports ffprobe failing to open its /dev/fd/3 operand as
// media.ErrProbeDescriptorUnusable, and classifyProbeFailure stops the scan of
// the whole root for it, because a broken /dev/fd fails every file alike. But a
// share writer can make one file alone fail that way — a mode toggle the
// re-fstat misses, an NFSv4 ACL, an idmapped check — and then one file stops
// its root. internal/media now confirms the failure by re-running its
// descriptor self-check against a throwaway file; when that passes, the file is
// reported as unreadable and the rest of the root is scanned.
//
// Package scanner_test: see scanner_test.go. The fake ffprobe there reads which
// file it was handed out of the bytes behind /dev/fd/3, so the self-check's
// four-byte throwaway reads as unnamedFixture, and a file staged under its
// refused directory gets that file's content on stdout and a stderr line
// naming the operand — which is exactly ffprobe's descriptor failure when the
// content is a failed-open -show_error object.
//
// Scenarios (TestRescanConfirmsAnUnusableDescriptor), each a two-film library
// indexed by a first scan and then rescanned in full with the descriptor
// failure staged for one film:
//  1. the self-check's throwaway is answered normally, so the failure is the
//     film's — checks: Status.State and Status.Error of the rescan (completed,
//     empty), the film's MediaFile.ID afterwards (the same row, live), the
//     root's report entries by Path and Reason (exactly the film, with
//     scanner.ReasonUnreadableFile), and that the other film is still live
//  2. the self-check's throwaway is refused the same way, so /dev/fd is broken
//     — checks: Status.State of the rescan (failed), and that both films'
//     rows are still live under their first-scan IDs. The falsifying case for
//     scenario 1: a scan that read every descriptor failure as one file's
//     would pass it. Already satisfied before #784, and kept as its guard
//
// Out of scope:
//   - How internal/media decides, which its own descriptorconfirm_test.go
//     covers, including under a child identity.
//   - classifyProbeFailure's mapping on its own, which probe_internal_test.go
//     asserts by direct call.
package scanner_test

import (
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// The two films of the library the scenarios rescan. confirmedFilm is the one
// the descriptor failure is staged for, confirmedNeighbour the one left alone.
const (
	confirmedFilm      = "Der Himmel über Berlin (1987).mp4"
	confirmedNeighbour = "Lola rennt (1998).mp4"
)

// descriptorFailureDocument is the -show_error object ffprobe prints when it
// cannot open its operand: AVERROR(ENOENT) with the C library's wording.
const descriptorFailureDocument = `{"error":{"code":-2,"string":"No such file or directory"}}`

// failsToOpenDescriptor makes the fake answer a probe of baseName with
// ffprobe's descriptor failure. The fake's refused path already writes the
// stderr line naming the operand, so only the document needs staging.
func (f *fakeFFprobe) failsToOpenDescriptor(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "refused", baseName), []byte(descriptorFailureDocument))
}

// TestRescanConfirmsAnUnusableDescriptor covers scenarios 1 and 2 in the file
// header.
func TestRescanConfirmsAnUnusableDescriptor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// selfCheckFails is whether the self-check's throwaway file is refused
		// with the descriptor failure too, as on a deployment whose /dev/fd is
		// broken.
		selfCheckFails bool
	}{
		{
			name:           "a descriptor failure the self-check does not reproduce costs only its file",
			selfCheckFails: false,
		},
		{
			name:           "a descriptor failure the self-check reproduces still stops the root (already satisfied, guard)",
			selfCheckFails: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Status.State and Status.Error of the rescan;
			// both films' MediaFile.ID and DeletedAt after it; and, when the
			// rescan completes, the report entries' Path and Reason.
			t.Parallel()

			db := openIndex(t)
			fake := newFFprobe(t)
			films := writeTree(t, confirmedFilm, confirmedNeighbour)
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
			s := newScanner(t, db, fake)

			first := runScan(t, s, scanner.Request{})
			if first.State != scanner.StateCompleted {
				t.Fatalf("first scan Status.State = %q (%s), want %q", first.State, first.Error,
					scanner.StateCompleted)
			}
			film := liveFile(t, db, roots[0].ID, confirmedFilm)
			neighbour := liveFile(t, db, roots[0].ID, confirmedNeighbour)

			fake.failsToOpenDescriptor(t, confirmedFilm)
			if tc.selfCheckFails {
				fake.failsToOpenDescriptor(t, unnamedFixture)
			}

			rescan := runScan(t, s, scanner.Request{Full: true})

			if tc.selfCheckFails {
				if rescan.State != scanner.StateFailed {
					t.Errorf("rescan Status.State = %q (%s), want %q — the self-check failed the "+
						"same way, so /dev/fd is broken and every file in the root would follow",
						rescan.State, rescan.Error, scanner.StateFailed)
				}
				// liveFileID fails the test on a missing or tombstoned row.
				liveFileID(t, db, film.ID)
				liveFileID(t, db, neighbour.ID)
				return
			}

			if rescan.State != scanner.StateCompleted || rescan.Error != "" {
				t.Fatalf("rescan Status.State = %q, Status.Error = %q, want %q and empty — the "+
					"self-check opened /dev/fd/3, so one file's failed open must not stop the scan "+
					"of its root (#784)", rescan.State, rescan.Error, scanner.StateCompleted)
			}
			if kept := liveFile(t, db, roots[0].ID, confirmedFilm); kept.ID != film.ID {
				t.Errorf("MediaFile.ID = %q after the rescan, want %q — the row the first scan "+
					"wrote, kept", kept.ID, film.ID)
			}
			report := unmatchedFor(t, db, roots[0].ID)
			if len(report) != 1 || report[0].Path != confirmedFilm {
				t.Fatalf("the root reports %v, want exactly %q", unmatchedPairs(report), confirmedFilm)
			}
			if report[0].Reason != scanner.ReasonUnreadableFile {
				t.Errorf("UnmatchedFile.Reason = %q, want %q", report[0].Reason,
					scanner.ReasonUnreadableFile)
			}
			if kept := liveFile(t, db, roots[0].ID, confirmedNeighbour); kept.ID != neighbour.ID {
				t.Errorf("MediaFile.ID = %q for the neighbour after the rescan, want %q",
					kept.ID, neighbour.ID)
			}
		})
	}
}
