// Tests for the one arm of the subtitle conversion pass a scan cannot be
// driven into from outside: its response to a scan that is being shut down
// (issue #607), thumbnailcache_internal_test.go's scenario 2 for convertSubtitles.
//
// Package scanner, not scanner_test: convertSubtitles is unexported, and a
// context cancelled before the pass begins is the one thing Shutdown cannot
// stage at a chosen moment from outside.
//
// Scenarios:
//  1. a cancelled scan converts nothing — checks: that convertSubtitles returns
//     no error, that ffmpeg was never forked, and that no cache directory was
//     created
//  2. a scan cancelled part way through keeps what it converted — checks: that
//     convertSubtitles returns no error when the scan is cancelled the moment
//     its first conversion is logged, that the first sidecar's row names its
//     file and the second's does not, and that the fake was forked once. A
//     name cannot be recomputed from the row, so a run that lost it would
//     repeat the conversion
//
// Out of scope: everything a real scan can show, which webvtt_test.go covers
// end to end.
package scanner

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// idleConverter returns a SubtitleConverter over a script that would fail if
// it ever ran, and the path of the witness file it would create — on
// idleThumbnailer's terms.
func idleConverter(t *testing.T) (*media.SubtitleConverter, string) {
	t.Helper()

	dir := t.TempDir()
	witness := filepath.Join(dir, "forks")
	binary := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(binary,
		[]byte("#!/bin/sh\necho forked >> '"+witness+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
		Binary:            binary,
		Logger:            discardingLogger(),
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewSubtitleConverter() with the fake ffmpeg = %v, want a converter", err)
	}
	return converter, witness
}

// TestConvertSubtitlesDoesNothingForACancelledScan pins that a scan whose
// context is already cancelled forks no ffmpeg, writes nothing and creates no
// cache directory.
func TestConvertSubtitlesDoesNothingForACancelledScan(t *testing.T) {
	// Attributes checked: the error, the witness file, and the cache directory.
	t.Parallel()

	converter, witness := idleConverter(t)
	subtitleDir := filepath.Join(t.TempDir(), "subtitles")
	s := &Scanner{
		subtitleConverter:    converter,
		subtitleDir:          subtitleDir,
		subtitleIDKey:        testImageIDKey,
		thumbnailConcurrency: defaultThumbnailConcurrency,
		logger:               discardingLogger(),
	}
	indexed := map[string]library.MediaFile{
		"Casablanca (1942).mp4": mediaFileWithRuntime("mf_one", "Casablanca (1942).mp4"),
	}
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie,
		Path: mediaTree(t, "Casablanca (1942).mp4")}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := s.convertSubtitles(ctx, lib, indexed, map[string]struct{}{}); err != nil {
		t.Fatalf("convertSubtitles() = %v, want a cancelled scan to return no error", err)
	}
	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Errorf("the fake ffmpeg was forked during a cancelled scan (stat of the witness = %v)", err)
	}
	if _, err := os.Stat(subtitleDir); !os.IsNotExist(err) {
		t.Errorf("stat of the cache directory = %v, want it never created for a cancelled scan", err)
	}
}

// countingConverter returns a SubtitleConverter over a script that prints a
// valid WebVTT body and appends one line to a witness file per run, so a
// scenario can count its forks.
func countingConverter(t *testing.T) (*media.SubtitleConverter, string) {
	t.Helper()

	dir := t.TempDir()
	witness := filepath.Join(dir, "forks")
	binary := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(binary,
		[]byte("#!/bin/sh\necho forked >> '"+witness+"'\nprintf 'WEBVTT\\n\\nNOTE cue\\n'\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
		Binary:            binary,
		Logger:            discardingLogger(),
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewSubtitleConverter() with the fake ffmpeg = %v, want a converter", err)
	}
	return converter, witness
}

// TestConvertSubtitlesKeepsWhatACancelledScanFinished pins that a scan
// cancelled after its first conversion still records that conversion's name,
// and starts no second one. See the file header's scenario 2.
func TestConvertSubtitlesKeepsWhatACancelledScanFinished(t *testing.T) {
	// Attributes checked: the error, each sidecar row's name, and the fork
	// count.
	t.Parallel()

	db := liveIndex(t)
	root := mediaTree(t, "Casablanca (1942).mp4")
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, root)
	for _, name := range []string{"Casablanca (1942).de.srt", "Casablanca (1942).en.srt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("1\n00:00:01,000 --> 00:00:02,000\nZeile\n"), 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	file, err := db.MediaFiles().Upsert(t.Context(), library.MediaFile{
		LibraryID: lib.ID, RelativePath: "Casablanca (1942).mp4", SizeBytes: 1, ModTime: time.Now(),
	})
	if err != nil {
		t.Fatalf("Upsert() = %v, want nil", err)
	}
	sidecars := []library.SidecarSubtitle{
		{MediaFileID: file.ID, RelativePath: "Casablanca (1942).de.srt", Codec: "subrip", SizeBytes: 1, ModTime: time.Now()},
		{MediaFileID: file.ID, RelativePath: "Casablanca (1942).en.srt", Codec: "subrip", SizeBytes: 1, ModTime: time.Now()},
	}
	if err := db.SidecarSubtitles().Apply(t.Context(), sidecars, nil); err != nil {
		t.Fatalf("Apply() = %v, want nil", err)
	}

	// Cancelled by the first "converted a subtitle" line, which a worker
	// writes after the file is on disk and before it gives its slot back —
	// so the loop meets a done context before it can start the second job.
	ctx, cancel := context.WithCancel(t.Context())
	handler := &cancelOnLine{prefix: "converted a subtitle", fire: cancel}
	converter, witness := countingConverter(t)
	s := &Scanner{
		db:                   db,
		subtitleConverter:    converter,
		subtitleDir:          filepath.Join(t.TempDir(), "subtitles"),
		subtitleIDKey:        testImageIDKey,
		thumbnailConcurrency: defaultThumbnailConcurrency,
		logger:               slog.New(handler),
	}
	indexed := map[string]library.MediaFile{"Casablanca (1942).mp4": file}

	if err := s.convertSubtitles(ctx, lib, indexed, map[string]struct{}{}); err != nil {
		t.Fatalf("convertSubtitles() = %v, want a cancelled scan to return no error", err)
	}
	if !handler.hasFired() {
		t.Fatal("the cancelling line was never logged, so the scenario cancelled nothing")
	}

	rows, err := db.SidecarSubtitles().ListByFile(t.Context(), file.ID)
	if err != nil {
		t.Fatalf("ListByFile() = %v, want nil", err)
	}
	if len(rows) != 2 || rows[0].WebVTTName == nil || rows[1].WebVTTName != nil {
		t.Errorf("after the cancelled pass the rows are %+v, want the first named and the second not", rows)
	}
	forks, err := os.ReadFile(witness)
	if err != nil || string(forks) != "forked\n" {
		t.Errorf("the fake ffmpeg's witness holds %q (%v), want exactly one fork", forks, err)
	}
}
