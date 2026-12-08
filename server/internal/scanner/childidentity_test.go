// Tests for what a scan does with a library file the media tools' own
// unprivileged account cannot read (#780): the file is reported, the title
// stays, and the rest of the root is scanned.
//
// Since #717 every ffprobe runs as media.Options.RunAs. A file that identity
// cannot read — a 0600 file on the share, which the server itself reads fine —
// used to come back from internal/media as ErrProbeDescriptorUnusable, and
// classifyProbeFailure aborts the whole root for that sentinel: one private
// file stopped its library from ever being scanned again. internal/media now
// refuses such a file itself, from the mode it fstat'd, with
// ErrNotReadableByChild, and this package keeps the file with
// ReasonNotReadableByChild.
//
// Package scanner_test: see scanner_test.go. The Prober is built exactly as
// scanner_test.go's fake harness builds one, plus RunAs. No child is ever
// started under that identity — the refusal comes first — so the scenario needs
// neither root nor a real ffprobe.
//
// Scenarios (TestScanKeepsAFileTheChildCannotRead):
//  1. a film indexed by a scan with no child identity, then made 0600 and
//     rescanned in full under a child identity of 65534/65534 — checks:
//     Status.State and Status.Error of the rescan (completed, empty: the root
//     did not abort), the MediaFile's ID afterwards (the same row, live), the
//     root's report entries by Path and Reason (exactly the film, with
//     scanner.ReasonNotReadableByChild), and that the fake ffprobe was not
//     asked about the film again
//
// Out of scope:
//   - classifyProbeFailure's mapping on its own, which probe_internal_test.go
//     asserts by direct call, and the tier the reason ranks in, which
//     status_internal_test.go asserts.
//   - internal/media's own decision, which its readable_internal_test.go and
//     readable_test.go cover.
package scanner_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// childIdentityFilm is the fixture's name under the library root.
const childIdentityFilm = "Das Boot (1981).mp4"

// TestScanKeepsAFileTheChildCannotRead covers scenario 1 in the file header.
func TestScanKeepsAFileTheChildCannotRead(t *testing.T) {
	// Attributes checked: Status.State and Status.Error of the rescan;
	// MediaFile.ID after it; the report entries' Path and Reason; and the
	// fake ffprobe's log.
	t.Parallel()

	child := media.Identity{UID: 65534, GID: 65534}
	if uint32(os.Getuid()) == child.UID || uint32(os.Getgid()) == child.GID {
		t.Skip("skipping: this process runs as the overflow uid or gid, so the fixture's owner " +
			"or group class would be the child's own")
	}

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, childIdentityFilm)
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

	first := runScan(t, newScanner(t, db, fake), scanner.Request{})
	if first.State != scanner.StateCompleted {
		t.Fatalf("first scan Status.State = %q (%s), want %q", first.State, first.Error, scanner.StateCompleted)
	}
	indexed := liveFile(t, db, roots[0].ID, childIdentityFilm)
	probedBefore := fake.probes(t)

	// Readable by this process, which owns it, and by nobody else: what a
	// file copied onto the share under a restrictive umask looks like.
	if err := os.Chmod(filepath.Join(films, childIdentityFilm), 0o600); err != nil {
		t.Fatalf("chmod 0600 on the film: %v", err)
	}
	dropped, err := media.New(media.Options{
		Binary: fake.binary,
		Logger: storagetest.DiscardLogger(),
		RunAs:  &child,
		// As fakeFFprobe.proberWithTimeout: the self-checks would log calls
		// against no real file.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.New(RunAs: %+v) with the fake ffprobe = %v, want a Prober", child, err)
	}

	rescan := runScan(t, scannerWith(t, db, dropped, storagetest.DiscardLogger()),
		scanner.Request{Full: true})

	if rescan.State != scanner.StateCompleted || rescan.Error != "" {
		t.Fatalf("rescan Status.State = %q, Status.Error = %q, want %q and empty — one file the "+
			"media tools' account cannot read must not stop the scan of its root (#780)",
			rescan.State, rescan.Error, scanner.StateCompleted)
	}
	// liveFile fails the test on a missing or tombstoned row.
	if kept := liveFile(t, db, roots[0].ID, childIdentityFilm); kept.ID != indexed.ID {
		t.Errorf("MediaFile.ID = %q after the rescan, want %q — the row the first scan wrote, kept",
			kept.ID, indexed.ID)
	}
	report := unmatchedFor(t, db, roots[0].ID)
	if len(report) != 1 || report[0].Path != childIdentityFilm {
		t.Fatalf("the root reports %v, want exactly %q", unmatchedPairs(report), childIdentityFilm)
	}
	if report[0].Reason != scanner.ReasonNotReadableByChild {
		t.Errorf("UnmatchedFile.Reason = %q, want %q — the server can read this file, so telling "+
			"the household it could not be read points at the wrong fix", report[0].Reason,
			scanner.ReasonNotReadableByChild)
	}
	if after := probesAfter(t, fake, probedBefore); len(after) != 0 {
		t.Errorf("the fake ffprobe was asked about %v during the rescan, want nothing: the "+
			"refusal is decided before any child is started", after)
	}
}
