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
// comment), so the scenario skips everywhere else, and wherever either binary
// is missing.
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
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/scanner"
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
	requireLinuxFFmpeg(t)

	// Between ffprobe's start-up floor (240-256 MiB) and what this fixture's
	// header read needs (392-448 MiB), as internal/media's
	// TestMeasureMemoryCeiling measured both.
	const ceiling = 320 << 20

	films := t.TempDir()
	encodeFontsMatroska(t, filepath.Join(films, memoryCeilingFilm))

	db := openIndex(t)
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	extensions := []string{".mkv"}

	unlimited, err := media.New(media.Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("media.New() = %v, want a Prober", err)
	}
	first := runScan(t, scannerFrom(t, scanner.Options{
		DB: db, Prober: unlimited, Extensions: extensions, Logger: discardLogger(),
	}), scanner.Request{})
	if first.State != scanner.StateCompleted {
		t.Fatalf("first scan Status.State = %q (%s), want %q", first.State, first.Error, scanner.StateCompleted)
	}
	indexed := liveFile(t, db, roots[0].ID, memoryCeilingFilm)

	bounded, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: ceiling})
	if err != nil {
		t.Skipf("skipping: this ffprobe cannot start under %d MiB (media.New() = %v)", ceiling>>20, err)
	}
	rescan := runScan(t, scannerFrom(t, scanner.Options{
		DB: db, Prober: bounded, Extensions: extensions, Logger: discardLogger(),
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

// requireLinuxFFmpeg skips the calling test unless it runs on linux, where
// RLIMIT_AS is enforced, with both ffmpeg and ffprobe on PATH.
func requireLinuxFFmpeg(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: the memory-limit trampoline only enforces on linux")
	}
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}
}

// encodeFontsMatroska writes a two-second 1080p H.264/AAC Matroska carrying
// fifty mebibytes of attached fonts, five files of ten, to path — the shape of
// internal/media's attachmentsFixture, which the matroska demuxer reads into
// memory whole while it opens the file. A build that cannot produce it skips
// the test rather than failing it.
func encodeFontsMatroska(t *testing.T, path string) {
	t.Helper()

	fonts := t.TempDir()
	font := make([]byte, 10<<20)
	for i := range font {
		font[i] = byte(i * 7)
	}
	args := []string{
		"-nostdin", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-map", "0:v", "-map", "1:a",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac",
	}
	for i := range 5 {
		fontPath := filepath.Join(fonts, fmt.Sprintf("Schrift%d.ttf", i))
		if err := os.WriteFile(fontPath, font, 0o600); err != nil {
			t.Fatalf("writing attachment %d: %v", i, err)
		}
		args = append(args, "-attach", fontPath,
			fmt.Sprintf("-metadata:s:t:%d", i), "mimetype=application/x-truetype-font")
	}
	args = append(args, path)

	cmd := exec.CommandContext(t.Context(), "ffmpeg", args...)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		t.Skipf("skipping: this ffmpeg could not produce the fixture (%v): %s", err, diagnostics.String())
	}
}
