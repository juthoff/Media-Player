// Tests for what a scan does with a file ffprobe could not read because it ran
// out of the memory ceiling this server set (#741): the title stays.
//
// Under Options.MemoryLimit, an ffprobe whose header read needs more address
// space than RLIMIT_AS allows exits non-zero, in one of two shapes depending on
// the build. On arm64 (the add-on's ffmpeg 5.1, and 6.1) it prints a full
// -show_error object — AVERROR(ENOMEM), "Cannot allocate memory" — which used
// to arrive here as an explained *media.ProbeError; classifyProbeFailure turned
// that into dropFile, so a rescan tombstoned a title the household could still
// watch. On CI's x86_64 6.1 it runs out before it can print -show_error at all,
// the unexplained shape #213 already keeps. The ceiling is a fact about this
// server, not about the file, and either way the title must stay.
//
// Package scanner_test: see scanner_test.go. Unlike every other scenario in this
// package, this one runs real ffprobe and real ffmpeg, because the claim is
// about what a real ffprobe reports under a real RLIMIT_AS; the fake cannot say
// that. RLIMIT_AS enforces only on linux (see internal/memlimit's package
// comment), so the scenario skips everywhere else, wherever either binary is
// missing, and on a build without libx264. The gate and the fixture are
// internal/realffmpeg's, shared with internal/media.
//
// Scenarios (TestMemoryCeilingRefusalKeepsAnIndexedTitle):
//  1. a film indexed without a ceiling survives a full rescan whose prober runs
//     out of its ceiling on it — checks: Status.State of both scans, the
//     MediaFile's ID and nil DeletedAt after the rescan, the number of films
//     the root lists, and the root's report entries by Path and Reason
//     (exactly the film, with scanner.ReasonProbeMemoryCeiling or, on a build
//     that cannot explain the refusal, scanner.ReasonProbeRefusalUnexplained)
//
// Out of scope:
//   - classifyProbeFailure's mapping on its own, which probe_internal_test.go
//     asserts by direct call, and the tier the reason ranks in, which
//     status_internal_test.go asserts.
//   - internal/media's recognition of the ENOMEM refusal, which its own
//     memorylimit_test.go covers against the fake and against real ffprobe.
package scanner_test

import (
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// memoryCeilingFilm is the fixture's name under the library root: a title the
// movie naming rules place, with an extension the scanner is configured for.
const memoryCeilingFilm = "Schriften (2020).mkv"

// TestMemoryCeilingRefusalKeepsAnIndexedTitle covers scenario 1 in the file
// header.
func TestMemoryCeilingRefusalKeepsAnIndexedTitle(t *testing.T) {
	// Attributes checked: Status.State of both scans; MediaFile.ID and
	// MediaFile.DeletedAt after the rescan; len(Movies().List); and the
	// report entries' Path and Reason.
	t.Parallel()
	realffmpeg.RequireLinuxX264(t)
	if memlimit.RaceBuild {
		t.Skip("skipping: a race build's trampoline applies no address-space ceiling (#17); make test runs this")
	}

	// Between ffprobe's start-up floor (240-256 MiB) and what this fixture's
	// header read needs (392-448 MiB), as internal/media's
	// TestMeasureMemoryCeiling measured both.
	const ceiling = 320 << 20

	films := t.TempDir()
	realffmpeg.EncodeFontsMatroska(t, filepath.Join(films, memoryCeilingFilm))

	db := openIndex(t)
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	extensions := []string{".mkv"}

	unlimited, err := media.New(media.Options{Logger: storagetest.DiscardLogger()})
	if err != nil {
		t.Fatalf("media.New() = %v, want a Prober", err)
	}
	first := runScan(t, scannerFrom(t, scanner.Options{
		DB: db, Prober: unlimited, Extensions: extensions, Logger: storagetest.DiscardLogger(),
	}), scanner.Request{})
	if first.State != scanner.StateCompleted {
		t.Fatalf("first scan Status.State = %q (%s), want %q", first.State, first.Error, scanner.StateCompleted)
	}
	indexed := liveFile(t, db, roots[0].ID, memoryCeilingFilm)

	bounded, err := media.New(media.Options{Logger: storagetest.DiscardLogger(), MemoryLimit: ceiling})
	if err != nil {
		t.Skipf("skipping: this ffprobe cannot start under %d MiB (media.New() = %v)", ceiling>>20, err)
	}
	rescan := runScan(t, scannerFrom(t, scanner.Options{
		DB: db, Prober: bounded, Extensions: extensions, Logger: storagetest.DiscardLogger(),
	}), scanner.Request{Full: true})
	if rescan.State != scanner.StateCompleted {
		t.Fatalf("rescan Status.State = %q (%s), want %q — one file the ceiling refused is not a "+
			"failed scan", rescan.State, rescan.Error, scanner.StateCompleted)
	}

	// liveFile fails the test on a tombstoned row: the bug this scenario is about.
	kept := liveFile(t, db, roots[0].ID, memoryCeilingFilm)
	if kept.ID != indexed.ID {
		t.Errorf("MediaFile.ID = %q after the rescan, want %q — the row must be the one the first "+
			"scan wrote, not a re-minted one", kept.ID, indexed.ID)
	}
	if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
		t.Errorf("the root lists %d films after the rescan, want 1 — a probe this server's own "+
			"ceiling cut short is no reason to take the title away", len(movies))
	}

	report := unmatchedFor(t, db, roots[0].ID)
	if len(report) != 1 || report[0].Path != memoryCeilingFilm {
		t.Fatalf("the root reports %v, want exactly %q", unmatchedPairs(report), memoryCeilingFilm)
	}
	// Which of the two kept reasons a run reports depends on the ffmpeg build:
	// arm64 explains the refusal as ENOMEM (ReasonProbeMemoryCeiling); CI's
	// x86_64 6.1 runs out before it prints -show_error, the unexplained shape
	// (ReasonProbeRefusalUnexplained). Any other reason means the film was
	// read as at fault.
	switch report[0].Reason {
	case scanner.ReasonProbeMemoryCeiling, scanner.ReasonProbeRefusalUnexplained:
	default:
		t.Errorf("UnmatchedFile.Reason = %q, want %q or %q — ffprobe's own \"Cannot allocate memory\" "+
			"reads as the file's fault, which it is not", report[0].Reason,
			scanner.ReasonProbeMemoryCeiling, scanner.ReasonProbeRefusalUnexplained)
	}
}
