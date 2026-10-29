// Tests for the two thumbnail-cache passes whose failure arms a scan cannot be
// driven into from outside: the mode check on the cache directory, and the
// extraction loop's response to a scan that is being shut down.
//
// Package scanner, not scanner_test. tightenThumbnailDir is unexported and
// reports nothing to its caller — a directory it cannot open is logged and left
// as it is, deliberately, so thumbnail_test.go's end-to-end scenarios have
// nothing to assert on for that arm. thumbnailAll is unexported too, and its
// cancellation arm is the one thing an external scenario cannot stage: Shutdown
// can cancel a run at some moment and hope, where the pass itself can simply be
// handed a context that is already done.
//
// ffmpeg is a shell script that never runs. Every scenario below stops before
// an extraction is started, which is the property under test — so the fake only
// has to exist and be executable, and the suite needs no real ffmpeg to skip on.
//
// Scenarios:
//  1. a cache directory that cannot be opened is left alone rather than failing
//     the scan — checks: that tightenThumbnailDir returns without panicking for
//     a path that is a regular file and for one that is not there at all, and
//     that neither path was replaced or removed
//  2. a cancelled scan extracts nothing — checks: the map thumbnailAll returns
//     is empty, and that ffmpeg was never forked. Run repeatedly: the loop's
//     select has a free slot and a closed Done channel ready at once and Go
//     picks between them at random, so one call exercises one arm and only the
//     repetition covers both
//  3. a refused image-id key stops the pass — checks: thumbnailAll returns
//     library.ErrNoImageIDKey and no images, and ffmpeg was never forked (#355)
//
// Out of scope:
//   - The file.Stat tightenThumbnailDir makes of a descriptor it has just
//     opened successfully. fstat(2) on a valid directory descriptor has no
//     failure mode a test can stage without a fault-injecting filesystem.
//   - tightenThumbnailDir's file.Chmod, the fchmod on that same descriptor. It
//     fails only for a directory this process can open but not chmod — a
//     read-only mount, or an owner other than the test process — neither of
//     which is portable staging, and the second of which a suite running as
//     root could not observe anyway.
//   - What a successful extraction caches. That is thumbnail_test.go's, driven
//     end to end with a real cache directory.
package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// idleThumbnailer returns a Thumbnailer over a script that would fail if it ever
// ran, and the path of the witness file it would create.
//
// The script is deliberately useless: no scenario in this file reaches an
// extraction, and a fake that could succeed would let one quietly start passing
// for the wrong reason. The witness is what says so out loud.
func idleThumbnailer(t *testing.T) (*media.Thumbnailer, string) {
	t.Helper()

	dir := t.TempDir()
	witness := filepath.Join(dir, "forks")
	binary := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(binary,
		[]byte("#!/bin/sh\necho forked >> '"+witness+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
		Binary: binary,
		Logger: discardingLogger(),
		// The script rejects everything it is handed, so every self-check
		// would refuse this binary at construction — which is the point of
		// those checks and not what any scenario here is about.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewThumbnailer() with the fake ffmpeg = %v, want a Thumbnailer", err)
	}
	return thumbnailer, witness
}

// TestTightenThumbnailDirLeavesADirectoryItCannotOpen pins that a cache path
// tightenThumbnailDir cannot open, a regular file or nothing at all, is left
// exactly as it was found.
func TestTightenThumbnailDirLeavesADirectoryItCannotOpen(t *testing.T) {
	// Attributes checked: that the call returns, and that the path it was given
	// is untouched afterwards.
	//
	// There is no return value: thumbnailAll already treats a cache it cannot
	// use as a scan that produces no images rather than one that fails, and a
	// permissions problem here is no different. What is asserted is the other
	// half of that promise — that nothing is created, replaced or removed on
	// the way to giving up.
	t.Parallel()

	dir := t.TempDir()

	// A regular file where a directory is expected. O_DIRECTORY refuses it at
	// tightenThumbnailDir's os.OpenFile, the same call a path that is not there
	// at all fails, and it is easier to stage than a mode the test process must
	// not already be able to ignore.
	file := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(file, []byte("cache\n"), 0o640); err != nil {
		t.Fatalf("staging the file standing where a cache directory would be: %v", err)
	}
	absent := filepath.Join(dir, "absent")

	for _, path := range []string{file, absent} {
		tightenThumbnailDir(t.Context(), discardingLogger(), path)
	}

	info, err := os.Lstat(file)
	if err != nil {
		t.Fatalf("the file standing where a cache directory would be is gone: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("the path is now %s, want it left as the regular file it was — a directory this "+
			"pass cannot open is not one for it to replace", info.Mode())
	}
	if _, err := os.Lstat(absent); !os.IsNotExist(err) {
		t.Errorf("stat of the absent path = %v, want it still absent: this pass creates nothing, "+
			"which is thumbnailAll's own MkdirAll's job", err)
	}
}

// TestThumbnailAllExtractsNothingForACancelledScan pins that a scan whose
// context is already cancelled forks no ffmpeg and returns no images, even for
// rows the pass would otherwise extract from.
func TestThumbnailAllExtractsNothingForACancelledScan(t *testing.T) {
	// Attributes checked: the size of the map thumbnailAll returns, and whether
	// the fake ffmpeg was ever forked.
	t.Parallel()

	thumbnailer, witness := idleThumbnailer(t)
	cacheDir := filepath.Join(t.TempDir(), "thumbnails")
	s := &Scanner{
		thumbnailer:          thumbnailer,
		thumbnailDir:         cacheDir,
		thumbnailConcurrency: defaultThumbnailConcurrency,
		logger:               discardingLogger(),
		// A valid key, so the loop reaches the cancellation check under test
		// rather than stopping at a refused one first.
		imageIDKey: testImageIDKey,
	}

	// Two rows the pass would otherwise extract from, so a break on the first
	// entry is a break rather than a loop that ran out of work. Checked against
	// all four of the pass's skip reasons: a fixture that tripped one of the four
	// skips above the cancellation check would make this scenario assert
	// nothing at all.
	current := map[string]library.MediaFile{
		"Casablanca (1942).mp4": mediaFileWithRuntime("mf_one", "Casablanca (1942).mp4"),
		"Metropolis (1927).mp4": mediaFileWithRuntime("mf_two", "Metropolis (1927).mp4"),
	}
	for _, file := range current {
		assertExtractable(t, file)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie,
		Path: mediaTree(t, "Casablanca (1942).mp4", "Metropolis (1927).mp4")}

	// Repeated because the select above the check picks at random between a
	// free slot and the closed Done channel: one call proves one arm, and both
	// arms have to reach the same verdict — which is the property, not an
	// accident of which one Go happened to take.
	const attempts = 64
	for range attempts {
		images, err := s.thumbnailAll(ctx, lib, current)
		if err != nil {
			t.Fatalf("thumbnailAll() = %v, want a cancelled scan to return no error", err)
		}
		if len(images) != 0 {
			t.Fatalf("thumbnailAll() cached %d frames for a cancelled scan, want none — a shutdown "+
				"must not leave the cache holding frames no row will ever name", len(images))
		}
	}

	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Errorf("the fake ffmpeg was forked during a cancelled scan (stat of the witness = %v) — "+
			"the whole point of breaking is not to start work the drain window has no time for",
			err)
	}
}

// TestThumbnailAllStopsAtARefusedKey pins that a Scanner whose image-id key
// library.ImageID refuses returns that refusal from thumbnailAll, extracts
// nothing and forks no ffmpeg. See the file header's scenario 3.
func TestThumbnailAllStopsAtARefusedKey(t *testing.T) {
	// Attributes checked: the error against library.ErrNoImageIDKey, the size of
	// the map thumbnailAll returns, and whether the fake ffmpeg was ever forked.
	t.Parallel()

	thumbnailer, witness := idleThumbnailer(t)
	// Built literally rather than through New, which would refuse the nil
	// key — this is the state New exists to rule out, staged directly.
	s := &Scanner{
		thumbnailer:          thumbnailer,
		thumbnailDir:         filepath.Join(t.TempDir(), "thumbnails"),
		thumbnailConcurrency: defaultThumbnailConcurrency,
		logger:               discardingLogger(),
	}

	current := map[string]library.MediaFile{
		"Casablanca (1942).mp4": mediaFileWithRuntime("mf_one", "Casablanca (1942).mp4"),
		"Metropolis (1927).mp4": mediaFileWithRuntime("mf_two", "Metropolis (1927).mp4"),
	}
	for _, file := range current {
		assertExtractable(t, file)
	}
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie,
		Path: mediaTree(t, "Casablanca (1942).mp4", "Metropolis (1927).mp4")}

	images, err := s.thumbnailAll(t.Context(), lib, current)

	if !errors.Is(err, library.ErrNoImageIDKey) {
		t.Errorf("thumbnailAll() under a nil key = %v, want ErrNoImageIDKey — a pass that cannot "+
			"name a frame must say so, or scanRoot lets the sweep run over frames nothing protected", err)
	}
	if len(images) != 0 {
		t.Errorf("thumbnailAll() under a nil key returned %d images, want none", len(images))
	}
	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Errorf("the fake ffmpeg was forked under a refused key (stat of the witness = %v), want "+
			"the loop to stop before any extraction", err)
	}
}
