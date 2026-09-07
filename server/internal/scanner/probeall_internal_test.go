// Tests for probeAll, the bounded fan-out that turns a walk's file list into one
// probeResult per path — and, on the two failures that are the machine's rather
// than a file's, into nothing at all.
//
// Package scanner, not scanner_test. probeAll, probeResult and the disposition
// switch it drives are all unexported, and the three behaviours below have no
// distinguishable effect from outside: a root abandoned because ffprobe is
// broken and a root abandoned because the scan was shut down both surface as one
// failed library in Status, and a file forgotten because it has gone leaves the
// index looking exactly as it would had the file never been indexed. Driving it
// directly is what tells those apart.
//
// The Scanner here is a struct literal with no index behind it, because probeAll
// touches none: every database write in a scan happens afterwards, on the
// caller's goroutine, which is the property that makes this pass safe to run
// concurrently in the first place.
//
// ffprobe is a shell script, the same choice scanner_internal_test.go's
// probeScript makes and for the same reason: what this package drives is a
// process, and a stubbed Prober would prove the stub. There is no ffprobe
// dependency to skip on — the fakes are written by the test.
//
// Scenarios:
//  1. a cancelled scan probes nothing and reports the cancellation — checks:
//     the returned error against context.Canceled, that the returned map is
//     nil, and that the fake ffprobe was never forked. Run repeatedly on
//     purpose: the loop's select has both a free slot and a closed Done channel
//     ready at once and Go picks between them at random, so a single call
//     exercises one arm or the other and only the repetition covers both.
//  2. an ffprobe this package cannot parse abandons the whole root — checks:
//     the returned error against media.ErrMalformedOutput, and that the
//     returned map is nil rather than a partial one. This is the disposition
//     that must not be read as a wave of per-file refusals: every file in the
//     root would fail identically, and reporting them individually is what
//     turns a broken deployment into an emptied library on the next full scan.
//  3. a file that has gone since the walk saw it is forgotten silently —
//     checks: the returned error is nil, the result's indexed and present flags
//     are both false, and its reason is empty. The one outcome that deletes a
//     row and writes no report entry.
//  4. a healthy probe of a real file comes back indexed and present — checks:
//     the error, the result's indexed and present flags, and that the probed
//     container reached the result. The control the three above are only
//     meaningful against.
//
// Out of scope:
//   - Which files reach targets. needsProbe decides that and is at 100% through
//     the rescan scenarios in rescan_test.go.
//   - The classification itself. classifyProbeFailure is asserted on directly
//     in probe_internal_test.go, one case at a time; what is under test here is
//     what probeAll then does with each disposition.
package scanner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// proberPrinting stands ffprobe up as a script that prints stdout verbatim and
// exits zero, and returns a Prober over it.
//
// probeScript in scanner_internal_test.go does the same for one canned, valid
// document; this takes the document as a parameter so a scenario can hand
// ffprobe's place to something that prints what no parser can read. The payload
// lives in a file rather than inside the script for the reason probeScript
// gives: no amount of shell quoting can then corrupt it.
func proberPrinting(t *testing.T, stdout string) *media.Prober {
	t.Helper()

	dir := t.TempDir()
	payload := filepath.Join(dir, "stdout")
	if err := os.WriteFile(payload, []byte(stdout), 0o644); err != nil {
		t.Fatalf("staging the fake ffprobe's output: %v", err)
	}

	binary := filepath.Join(dir, "ffprobe")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ncat '"+payload+"'\n"), 0o755); err != nil {
		t.Fatalf("staging the fake ffprobe: %v", err)
	}

	prober, err := media.New(media.Options{
		Binary: binary,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// The script exits zero whatever it is handed, so the self-check would
		// pass regardless — skipped for consistency with every other
		// fake-ffprobe construction in this package.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.New() with the fake ffprobe = %v, want a Prober", err)
	}
	return prober
}

// probeOnly builds a Scanner with nothing but what probeAll reads.
//
// No index and no thumbnailer: probeAll writes nothing and extracts nothing, so
// giving it either would only invite a scenario to assert on a pass that never
// ran.
func probeOnly(t *testing.T, prober *media.Prober) *Scanner {
	t.Helper()

	return &Scanner{
		prober:           prober,
		probeConcurrency: defaultProbeConcurrency,
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestProbeAllOnACancelledScan(t *testing.T) {
	// Attributes checked: the returned error against context.Canceled, that the
	// returned map is nil, and the number of times ffprobe was forked.
	t.Parallel()

	root := mediaTree(t, "Casablanca (1942).mp4", "Metropolis (1927).mp4")
	// A witness rather than an assertion about timing: the script appends a
	// line per fork, so an empty file after every attempt below is the proof
	// that a cancelled scan starts no processes at all.
	forks := filepath.Join(t.TempDir(), "forks")
	binary := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(binary,
		[]byte("#!/bin/sh\necho forked >> '"+forks+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("staging the fake ffprobe: %v", err)
	}
	prober, err := media.New(media.Options{
		Binary:            binary,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.New() with the fake ffprobe = %v, want a Prober", err)
	}
	s := probeOnly(t, prober)

	targets := []walkedFile{
		{relPath: "Casablanca (1942).mp4"},
		{relPath: "Metropolis (1927).mp4"},
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Repeated because the loop's select has two ready cases and Go chooses
	// between them uniformly at random: one call proves one arm. Every call has
	// to reach the same verdict whichever arm it took, which is the property
	// worth stating — the two are alternative routes to one decision, not two
	// behaviours. Cheap: no process is ever started, so this is a few dozen
	// map allocations.
	const attempts = 64
	for range attempts {
		results, err := s.probeAll(ctx, root, targets)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("probeAll() on a cancelled scan = %v, want context.Canceled — a scan being "+
				"shut down must report the cancellation rather than a root that would not read", err)
		}
		if results != nil {
			t.Fatalf("probeAll() returned %d results alongside its error, want nil: a partial map "+
				"read as complete would delete every path missing from it", len(results))
		}
	}

	if _, err := os.Stat(forks); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the fake ffprobe was forked despite the scan being cancelled before it started "+
			"(stat of the witness file = %v); a cancelled scan should cost no processes at all", err)
	}
}

func TestProbeAllAbandonsTheRootOnAMachineFault(t *testing.T) {
	// Attributes checked: the returned error against media.ErrMalformedOutput,
	// and that the returned map is nil.
	t.Parallel()

	// An ffprobe that is not the one this package was written against. Every
	// file in the root fails identically, which is what makes this the root's
	// failure rather than any file's.
	s := probeOnly(t, proberPrinting(t, "this is not the JSON ffprobe prints\n"))
	root := mediaTree(t, "Casablanca (1942).mp4", "Metropolis (1927).mp4")

	results, err := s.probeAll(t.Context(), root, []walkedFile{
		{relPath: "Casablanca (1942).mp4"},
		{relPath: "Metropolis (1927).mp4"},
	})
	if !errors.Is(err, media.ErrMalformedOutput) {
		t.Fatalf("probeAll() against an unparseable ffprobe = %v, want media.ErrMalformedOutput", err)
	}
	if results != nil {
		t.Errorf("probeAll() returned %d results alongside its error, want nil — the caller "+
			"abandons the root on this error, and a map surviving alongside it is a map "+
			"somebody will eventually read as the whole account of the mount", len(results))
	}
}

func TestProbeAllForgetsAFileThatHasGone(t *testing.T) {
	// Attributes checked: the returned error, and the result's indexed,
	// present and reason fields for the vanished path.
	t.Parallel()

	// One real file and one name with nothing behind it — the state a walk
	// leaves when the household deletes a file between the two passes. The
	// walk's classification is deliberately not re-checked before the probe,
	// so this is the only place the difference is discovered.
	root := mediaTree(t, "Casablanca (1942).mp4")
	s := probeOnly(t, proberPrinting(t, cannedProbeDocument))

	results, err := s.probeAll(t.Context(), root, []walkedFile{
		{relPath: "Casablanca (1942).mp4"},
		{relPath: "Metropolis (1927).mp4"},
	})
	if err != nil {
		t.Fatalf("probeAll() = %v, want nil: one file having gone is not the machine's failure", err)
	}

	gone, reported := results["Metropolis (1927).mp4"]
	if !reported {
		t.Fatalf("probeAll() returned no result for the deleted file; the map has to account for "+
			"every target, or applyProbes reads the absence as \"not probed\" and carries a "+
			"stored row forward for a file that is not there. Got %d results", len(results))
	}
	if gone.indexed || gone.present {
		t.Errorf("the deleted file came back indexed=%v present=%v, want both false — its row "+
			"has to go, which is what present being false is", gone.indexed, gone.present)
	}
	if gone.reason != "" {
		t.Errorf("the deleted file came back with reason %q, want empty: a file the household "+
			"deleted is not something to report back to them", gone.reason)
	}

	still, probed := results["Casablanca (1942).mp4"]
	if !probed || !still.indexed || !still.present {
		t.Errorf("the file that is still there came back probed=%v indexed=%v present=%v, want "+
			"all three true — one file vanishing must not cost its neighbours their rows",
			probed, still.indexed, still.present)
	}
	if still.info.Container == nil {
		t.Errorf("the healthy probe returned no container; probeAll has to carry the probed " +
			"info through, not merely the fact that the probe succeeded")
	}
}
