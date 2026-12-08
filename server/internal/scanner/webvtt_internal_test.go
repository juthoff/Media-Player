// Tests for the arms of the subtitle conversion pass a scan cannot be driven
// into from outside: its response to a scan that is being shut down (issue
// #607), thumbnailcache_internal_test.go's scenario 2 for convertSubtitles, and
// its cache-hit lookups and writes staying inside the directory
// tightenCacheDir checked (#709), that file's scenarios 1 and 6 for
// convertSubtitles.
//
// Package scanner, not scanner_test: convertSubtitles is unexported, a context
// cancelled before the pass begins is the one thing Shutdown cannot stage at a
// chosen moment from outside, and a cache directory swapped mid-pass needs a
// fake ffmpeg that knows the cache's paths.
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
//  3. a subtitle cache directory that cannot be opened converts nothing (#709)
//     — checks, for a directory this process owns at 0333 (write and search, no
//     read; skipped under root, whose open ignores the read bit): that
//     convertSubtitles returns no error, that ffmpeg was never forked, that
//     produced stays empty, that the sidecar row names no file, and that the
//     directory is still empty. Before #709 that directory was reported usable
//     and written by path, which its write and search bits allow
//  4. the cache-hit lookup and the write go through the checked directory after
//     a mid-pass swap (#709) — checks, with the fake ffmpeg swapping a symlink
//     to another directory in at the cache path during the first conversion and
//     the third sidecar's row naming a file that exists only in that other
//     directory: the fork count (3 — the planted file is no hit), the names in
//     produced, the third row's WebVTT name, the checked directory's entries and
//     bytes, and that the other directory still holds only the planted file
//     with its planted bytes
//
// Out of scope: everything a real scan can show, which webvtt_test.go covers
// end to end. The embedded-track arm of the lookup and write in scenario 4: it
// reaches the same cache.Stat and writeAtomically lines as a sidecar, and
// staging one needs a probed track row the sidecar arm does not.
package scanner

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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
		Logger:            storagetest.DiscardLogger(),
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
		logger:               storagetest.DiscardLogger(),
	}
	indexed := map[string]library.MediaFile{
		"Casablanca (1942).mp4": mediaFileWithRuntime("mf_one", "Casablanca (1942).mp4"),
	}
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie,
		Path: mediaTree(t, "Casablanca (1942).mp4")}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := (&rootPass{scanner: s, lib: lib, indexed: indexed, produced: map[string]struct{}{}}).convertSubtitles(ctx); err != nil {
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
		Logger:            storagetest.DiscardLogger(),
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
	file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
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

	if err := (&rootPass{scanner: s, lib: lib, indexed: indexed, produced: map[string]struct{}{}}).convertSubtitles(ctx); err != nil {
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

// subtitleCue is the body every fake converter run that succeeds prints: a
// valid WebVTT file, so internal/media accepts it.
const subtitleCue = "WEBVTT\n\nNOTE cue\n"

// stageSidecars registers a library root holding one video and a sidecar per
// name in sidecars, indexes the video and the sidecars, and returns the root,
// the video's row and the indexed map convertSubtitles takes.
func stageSidecars(t *testing.T, db *storage.DB, sidecars ...string) (library.Library, library.MediaFile, map[string]library.MediaFile) {
	t.Helper()

	root := mediaTree(t, "Casablanca (1942).mp4")
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, root)
	file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID: lib.ID, RelativePath: "Casablanca (1942).mp4", SizeBytes: 1, ModTime: time.Now(),
	})
	if err != nil {
		t.Fatalf("Upsert() = %v, want nil", err)
	}
	rows := make([]library.SidecarSubtitle, 0, len(sidecars))
	for _, name := range sidecars {
		if err := os.WriteFile(filepath.Join(root, name),
			[]byte("1\n00:00:01,000 --> 00:00:02,000\nZeile\n"), 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
		rows = append(rows, library.SidecarSubtitle{MediaFileID: file.ID, RelativePath: name,
			Codec: "subrip", SizeBytes: 1, ModTime: time.Now()})
	}
	if err := db.SidecarSubtitles().Apply(t.Context(), rows, nil); err != nil {
		t.Fatalf("Apply() = %v, want nil", err)
	}
	return lib, file, map[string]library.MediaFile{"Casablanca (1942).mp4": file}
}

// sidecarNames reads every sidecar row of file back, keyed by relative path,
// with the WebVTT name each one records ("" for none).
func sidecarNames(t *testing.T, db *storage.DB, file library.MediaFile) map[string]string {
	t.Helper()

	rows, err := db.SidecarSubtitles().ListByFile(t.Context(), file.ID)
	if err != nil {
		t.Fatalf("ListByFile() = %v, want nil", err)
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.RelativePath] = ""
		if row.WebVTTName != nil {
			names[row.RelativePath] = *row.WebVTTName
		}
	}
	return names
}

// TestConvertSubtitlesSkipsACacheDirectoryItCannotOpen covers scenario 3 of
// the file header.
func TestConvertSubtitlesSkipsACacheDirectoryItCannotOpen(t *testing.T) {
	// Attributes checked: the error, the witness file, produced, the sidecar
	// row's name, and the directory's entries.
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root opens a directory whatever its read bit, so the open does not fail")
	}

	db := liveIndex(t)
	lib, file, indexed := stageSidecars(t, db, "Casablanca (1942).de.srt")

	subtitleDir := filepath.Join(t.TempDir(), "subtitles")
	if err := os.Mkdir(subtitleDir, 0o700); err != nil {
		t.Fatalf("staging the cache directory: %v", err)
	}
	// Registered before the chmod, and after t.TempDir, so it runs before the
	// TempDir's removal: a directory without its read bit cannot be listed.
	t.Cleanup(func() { _ = os.Chmod(subtitleDir, 0o700) })
	if err := os.Chmod(subtitleDir, 0o333); err != nil {
		t.Fatalf("staging the cache directory at 0333: %v", err)
	}

	converter, witness := countingConverter(t)
	s := &Scanner{
		db:                   db,
		subtitleConverter:    converter,
		subtitleDir:          subtitleDir,
		subtitleIDKey:        testImageIDKey,
		thumbnailConcurrency: defaultThumbnailConcurrency,
		logger:               storagetest.DiscardLogger(),
	}
	produced := map[string]struct{}{}

	if err := (&rootPass{scanner: s, lib: lib, indexed: indexed, produced: produced}).convertSubtitles(t.Context()); err != nil {
		t.Fatalf("convertSubtitles() = %v, want nil — a cache it cannot use is a warning, not a "+
			"failed root", err)
	}

	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Errorf("the fake ffmpeg was forked (stat of the witness = %v), want no conversion into a "+
			"cache directory that has no checked descriptor to write through", err)
	}
	if len(produced) != 0 {
		t.Errorf("produced = %v, want empty", produced)
	}
	if got := sidecarNames(t, db, file)["Casablanca (1942).de.srt"]; got != "" {
		t.Errorf("the sidecar row names %q, want nothing recorded", got)
	}
	if err := os.Chmod(subtitleDir, 0o700); err != nil {
		t.Fatalf("restoring the cache directory's read bit to list it: %v", err)
	}
	if got := cacheEntries(t, subtitleDir); len(got) != 0 {
		t.Errorf("the cache directory holds %v, want nothing: before #709 a 0333 directory was "+
			"written by path, which its write and search bits allow", got)
	}
}

// swappingConverter returns a SubtitleConverter over a script that, on its
// first run, swaps a symlink to elsewhere in at cacheDir (renaming the real
// directory to moved) and fails, and on every later run prints subtitleCue;
// and the path of the witness file each run appends one line to. The
// subtitle-side twin of swappingThumbnailer.
func swappingConverter(t *testing.T, cacheDir, moved, elsewhere string) (*media.SubtitleConverter, string) {
	t.Helper()

	dir := t.TempDir()
	witness := filepath.Join(dir, "forks")
	marker := filepath.Join(dir, "swapped")
	binary := filepath.Join(dir, "ffmpeg")
	// Absolute paths for mv and ln: internal/media runs the binary with an empty
	// environment, so there is no PATH. echo, [, : and printf are builtins.
	script := "#!/bin/sh\n" +
		"echo forked >> '" + witness + "'\n" +
		"if [ ! -e '" + marker + "' ]; then\n" +
		"  : > '" + marker + "'\n" +
		"  /bin/mv '" + cacheDir + "' '" + moved + "' || exit 2\n" +
		"  /bin/ln -s '" + elsewhere + "' '" + cacheDir + "' || exit 2\n" +
		"  exit 1\n" +
		"fi\n" +
		"printf 'WEBVTT\\n\\nNOTE cue\\n'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
		Binary:            binary,
		Logger:            storagetest.DiscardLogger(),
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewSubtitleConverter() with the fake ffmpeg = %v, want a converter", err)
	}
	return converter, witness
}

// TestConvertSubtitlesStaysInTheCheckedDirectoryAfterASwap covers scenario 4
// of the file header.
func TestConvertSubtitlesStaysInTheCheckedDirectoryAfterASwap(t *testing.T) {
	// Attributes checked: the fork count, produced, the third row's name, the
	// checked directory's entries and bytes, and the other directory's entries
	// and bytes.
	//
	// Deterministic for TestThumbnailAllStaysInTheCheckedDirectoryAfterASwap's
	// reason: with one slot the loop cannot start the second job until the
	// first, which swaps, has returned, so the third job's lookup is after the
	// swap. Jobs run in sidecar path order: de, en, fr.
	t.Parallel()

	const (
		first  = "Casablanca (1942).de.srt"
		second = "Casablanca (1942).en.srt"
		third  = "Casablanca (1942).fr.srt"
	)
	db := liveIndex(t)
	lib, file, indexed := stageSidecars(t, db, first, second, third)

	base := t.TempDir()
	cacheDir := filepath.Join(base, "subtitles")
	moved := filepath.Join(base, "moved")
	elsewhere := filepath.Join(base, "elsewhere")
	for _, dir := range []string{cacheDir, elsewhere} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("staging %s: %v", dir, err)
		}
	}

	// The third row names a file that exists only in the directory the swap
	// links in: a lookup that re-resolves the cache path finds it and calls it
	// a hit.
	planted := library.PrefixSubtitle + "_" + strings.Repeat("p", 26)
	// The cache's file names are written out here rather than taken from
	// internal/cachefile, so the test stages and expects what is on disk.
	plantedEntry := planted + ".vtt"
	plantedBytes := []byte("WEBVTT\n\nNOTE planted, never checked\n")
	if err := os.WriteFile(filepath.Join(elsewhere, plantedEntry), plantedBytes, 0o640); err != nil {
		t.Fatalf("planting the third row's file in the other directory: %v", err)
	}
	if err := db.SidecarSubtitles().RecordConversions(t.Context(), []library.SidecarSubtitle{
		{MediaFileID: file.ID, RelativePath: third, WebVTTName: &planted},
	}); err != nil {
		t.Fatalf("RecordConversions() = %v, want nil", err)
	}

	converter, witness := swappingConverter(t, cacheDir, moved, elsewhere)
	s := &Scanner{
		db:                   db,
		subtitleConverter:    converter,
		subtitleDir:          cacheDir,
		subtitleIDKey:        testImageIDKey,
		thumbnailConcurrency: 1,
		logger:               storagetest.DiscardLogger(),
	}
	produced := map[string]struct{}{}

	if err := (&rootPass{scanner: s, lib: lib, indexed: indexed, produced: produced}).convertSubtitles(t.Context()); err != nil {
		t.Fatalf("convertSubtitles() = %v, want nil", err)
	}

	// The fixture's own guard: without the swap, every assertion below is about
	// an ordinary pass.
	if info, err := os.Lstat(moved); err != nil || !info.IsDir() {
		t.Fatalf("the fake ffmpeg never staged the swap (stat of %s = %v)", moved, err)
	}

	forks, err := os.ReadFile(witness)
	if err != nil {
		t.Fatalf("reading the fake ffmpeg's witness: %v", err)
	}
	if got := strings.Count(string(forks), "forked\n"); got != 3 {
		t.Errorf("ffmpeg was forked %d times, want 3 — the third row's file exists only in the "+
			"directory swapped in at the cache path, so a lookup through the checked directory misses "+
			"it and converts; 2 means the lookup followed the path to a directory nobody checked", got)
	}

	// The second and third conversions print the same bytes, so they share one
	// name, minted from those bytes.
	converted, err := library.SubtitleID(testImageIDKey, media.WebVTTRecipe, []byte(subtitleCue))
	if err != nil {
		t.Fatalf("deriving the converted file's name: %v", err)
	}
	convertedEntry := converted + ".vtt"
	if want := map[string]struct{}{converted: {}}; !maps.Equal(produced, want) {
		t.Errorf("produced = %v, want only %v — the planted name is no hit, and nothing else was "+
			"converted", produced, want)
	}
	if got := sidecarNames(t, db, file)[third]; got != converted {
		t.Errorf("the third row names %q, want %q — the planted name was not a hit, so the row "+
			"records the conversion", got, converted)
	}

	if got := cacheEntries(t, moved); !slices.Equal(got, []string{convertedEntry}) {
		t.Errorf("the checked directory holds %v, want [%s] — every write after the swap lands in "+
			"the directory the check was made on", got, convertedEntry)
	} else if body, err := os.ReadFile(filepath.Join(moved, convertedEntry)); err != nil {
		t.Errorf("reading the converted file: %v", err)
	} else if string(body) != subtitleCue {
		t.Errorf("the converted file holds %q, want %q", body, subtitleCue)
	}

	if got := cacheEntries(t, elsewhere); !slices.Equal(got, []string{plantedEntry}) {
		t.Errorf("the directory swapped in at the cache path holds %v, want only the planted [%s] — "+
			"a write followed the path", got, plantedEntry)
	}
	if got, err := os.ReadFile(filepath.Join(elsewhere, plantedEntry)); err != nil {
		t.Errorf("reading the planted file: %v", err)
	} else if !bytes.Equal(got, plantedBytes) {
		t.Errorf("the planted file holds %q, want %q untouched", got, plantedBytes)
	}
}
