// Tests for the thumbnail-cache passes whose arms a scan cannot be driven into
// from outside: the mode check on the cache directory, the extraction loop's
// response to a scan that is being shut down, and the cache writes and
// cache-hit lookups that must stay inside the directory that check was made on
// (#709).
//
// Package scanner, not scanner_test. tightenThumbnailDir and writeAtomically
// are unexported, and a directory tightenThumbnailDir cannot open yields no
// root and so an empty pass, which thumbnail_test.go's end-to-end scenarios
// cannot tell from a library with nothing to extract. thumbnailAll is
// unexported too, and its cancellation arm is the one thing an external
// scenario cannot stage: Shutdown can cancel a run at some moment and hope,
// where the pass itself can simply be handed a context that is already done.
//
// ffmpeg is a shell script. In scenarios 2 and 3 it never runs — each stops
// before an extraction is started, which is the property under test — so the
// fake only has to exist and be executable, and the suite needs no real ffmpeg
// to skip on. Scenario 6's fake does run, and is what stages the swap mid-scan.
//
// Scenarios:
//  1. a cache directory that cannot be opened is left alone and yields no root —
//     checks: that tightenThumbnailDir returns nil for a path that is a regular
//     file and for one that is not there at all, and that neither path was
//     replaced or removed
//  2. a cancelled scan extracts nothing — checks: the map thumbnailAll returns
//     is empty, and that ffmpeg was never forked. Run repeatedly: the loop's
//     select has a free slot and a closed Done channel ready at once and Go
//     picks between them at random, so one call exercises one arm and only the
//     repetition covers both
//  3. a refused image-id key stops the pass — checks: thumbnailAll returns
//     library.ErrNoImageIDKey and no images, and ffmpeg was never forked (#355)
//  4. a write lands in the directory that was checked, not in whatever a
//     symlink swapped in at its path points to (#709) — checks: the file
//     writeAtomically leaves in the checked directory (now renamed away): its
//     name, its exact bytes and its 0640 mode, that it is the only entry there
//     (no temporary left over), and that the directory now linked at the path
//     is still empty
//  5. a write that fails leaves nothing behind and names no path — checks, for a
//     root on a 0500 directory (the create fails; skipped under root) and for a
//     name already held by a non-empty directory (the rename fails): that
//     writeAtomically returns an error, that it is a *fs.PathError or an
//     *os.LinkError, that withoutPath of it does not contain the entry's name,
//     and that the directory holds exactly what it held before
//  6. a scan's cache-hit lookup and its writes go through the checked directory
//     after a mid-scan swap (#709) — checks, with the fake ffmpeg swapping a
//     symlink to another directory in at the cache path during the first
//     extraction: the number of times ffmpeg was forked (an entry that exists
//     only in the other directory is not a hit, so the third file is extracted
//     too), the image ids thumbnailAll returns, the entries and bytes in the
//     checked directory, and that the other directory still holds only the
//     planted entry with its planted bytes
//  7. createTemp names its file the way the litter sweeps look for it — checks,
//     for a frame name and a subtitle name: that the returned name is the entry
//     name, a dot and decimal digits, that it matches the temp glob
//     internal/cachefile gives its own cache (and not the other cache's), that
//     the finished entry's own name does not match that glob, that the file
//     exists in the root under that name at mode 0600, and that a second call
//     for the same entry returns a different name while the first is still
//     there
//  8. a cache directory whose descriptor cannot be stat-ed is refused (#948) —
//     checks, for both caches' words, with a cacheDirHandle whose Stat fails:
//     that checkCacheDir reports the directory unusable, that it never calls
//     Chmod, and the one record it logs: its level (WARN), its message naming
//     the cache and that nothing is cached there this scan, and its path and
//     error attributes
//
// Out of scope:
//   - A real fstat(2) failure on a descriptor just opened: a valid directory
//     descriptor has no failure mode a test can stage without a fault-injecting
//     filesystem, so scenario 8 hands checkCacheDir a stub in its place.
//   - tightenThumbnailDir's file.Chmod, the fchmod on that same descriptor. It
//     fails only for a directory this process can open but not chmod — a
//     read-only mount, or an owner other than the test process — neither of
//     which is portable staging, and the second of which a suite running as
//     root could not observe anyway.
//   - What a successful extraction caches. That is thumbnail_test.go's, driven
//     end to end with a real cache directory; scenario 6 asserts only where it
//     lands after a swap.
//   - The same swap for the subtitle cache's lookup and write in
//     convertSubtitles, which is webvtt_internal_test.go's scenario 4 (and its
//     unopenable-directory refusal that file's scenario 3).
//   - writeAtomically's Write, Chmod, Sync and Close failures on an open temp
//     file. Each needs a fault-injecting filesystem; the cleanup they share is
//     the one scenario 5's rename row exercises.
//   - createTemp's retry when a candidate name is already taken, and its
//     give-up error after createTempAttempts. The suffix is a random uint32
//     with no seam to fix it, so a collision cannot be staged short of
//     pre-creating every one of four billion names. Scenario 7's second call
//     shows only that a live temporary is not reused, which O_EXCL guarantees
//     whether or not the loop retries.
package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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
		Logger: storagetest.DiscardLogger(),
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
// tightenThumbnailDir cannot open, a regular file or nothing at all, yields no
// root and is left exactly as it was found. See scenario 1 in the file header.
func TestTightenThumbnailDirLeavesADirectoryItCannotOpen(t *testing.T) {
	// Attributes checked: the root the call returns (nil), and that the path it
	// was given is untouched afterwards.
	//
	// Since #709 every write goes through the descriptor the check was made on,
	// so a path that could not be opened has nothing to write through and the
	// pass skips the cache. What is asserted beside that is the other half of
	// the promise — that nothing is created, replaced or removed on the way to
	// giving up.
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
		if root := tightenThumbnailDir(t.Context(), storagetest.DiscardLogger(), path); root != nil {
			_ = root.Close()
			t.Errorf("tightenThumbnailDir(%s) = a root, want nil: a path that cannot be opened as a "+
				"directory has no checked descriptor to write through (#709)", path)
		}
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
		logger:               storagetest.DiscardLogger(),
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
		images, err := (&rootPass{scanner: s, lib: lib, indexed: current}).thumbnailAll(ctx)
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
		logger:               storagetest.DiscardLogger(),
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

	images, err := (&rootPass{scanner: s, lib: lib, indexed: current}).thumbnailAll(t.Context())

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

// swapCacheDir does what whoever can write a cache directory's parent can: it
// renames the directory at path away to moved and puts a symlink to elsewhere
// at path. elsewhere must already exist. The rename-then-link shape is
// sweepcache_internal_test.go's TestUnlinkStaysInTheCheckedDirectory's.
func swapCacheDir(t *testing.T, path, moved, elsewhere string) {
	t.Helper()

	// path may itself be a symlink; Lstat says which, so the link is replaced
	// rather than followed.
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat of the cache path before the swap: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			t.Fatalf("reading the cache path's link: %v", err)
		}
		if err := os.Rename(target, moved); err != nil {
			t.Fatalf("renaming the checked directory away: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("removing the old link at the cache path: %v", err)
		}
	} else if err := os.Rename(path, moved); err != nil {
		t.Fatalf("renaming the checked directory away: %v", err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatalf("linking the other directory into the cache path: %v", err)
	}
}

// TestWriteAtomicallyLandsInTheCheckedDirectory covers scenario 4 of the file
// header (#709): a write through the root tightenCacheDir handed back reaches
// the directory that root was opened on, whatever the cache path now names.
func TestWriteAtomicallyLandsInTheCheckedDirectory(t *testing.T) {
	// Attributes checked: the checked directory's entries, the written entry's
	// bytes and mode, and the other directory's entries.
	t.Parallel()

	base := t.TempDir()
	target := filepath.Join(base, "target")
	link := filepath.Join(base, "cache")
	moved := filepath.Join(base, "moved")
	elsewhere := filepath.Join(base, "elsewhere")
	for _, dir := range []string{target, elsewhere} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("staging %s: %v", dir, err)
		}
	}
	// A cache path that is itself a link, the deployment tightenCacheDir's
	// O_DIRECTORY-without-O_NOFOLLOW open exists to accept.
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("linking the cache path to its directory: %v", err)
	}

	root := tightenCacheDir(t.Context(), storagetest.DiscardLogger(), link, thumbnailWords)
	if root == nil {
		t.Fatalf("tightenCacheDir(%s) = nil, want a root on the directory it links to", link)
	}
	t.Cleanup(func() { _ = root.Close() })

	swapCacheDir(t, link, moved, elsewhere)

	data := []byte("\xff\xd8\xff\xe0 a frame written after the swap")
	if err := writeAtomically(root, orphanFrame, data); err != nil {
		t.Fatalf("writeAtomically(root, %s) = %v, want nil", orphanFrame, err)
	}

	if got := cacheEntries(t, elsewhere); len(got) != 0 {
		t.Errorf("the directory swapped in at the cache path holds %v, want nothing: the write "+
			"re-resolved the path and landed in a directory nobody checked", got)
	}
	if got := cacheEntries(t, moved); !slices.Equal(got, []string{orphanFrame}) {
		t.Fatalf("the checked directory holds %v, want exactly [%s] — the entry, and no temporary "+
			"left beside it", got, orphanFrame)
	}
	written := filepath.Join(moved, orphanFrame)
	got, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("reading the written entry: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("the written entry holds %q, want %q", got, data)
	}
	info, err := os.Stat(written)
	if err != nil {
		t.Fatalf("stat of the written entry: %v", err)
	}
	if perm := info.Mode().Perm(); perm != thumbnailFileMode {
		t.Errorf("the written entry is mode %#o, want %#o (thumbnailFileMode), set explicitly rather "+
			"than left to the umask", perm, thumbnailFileMode)
	}
}

// TestWriteAtomicallyFailsWithoutLitterOrPath covers scenario 5 of the file
// header: a write that fails at the create or at the rename leaves the
// directory as it found it, and returns an error withoutPath can strip.
func TestWriteAtomicallyFailsWithoutLitterOrPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// skipAsRoot skips the row under euid 0, which writes into a 0500
		// directory regardless.
		skipAsRoot bool
		// stage prepares dir, which the root is already open on, so that
		// writing orphanFrame into it fails.
		stage func(t *testing.T, dir string)
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:       "a directory that refuses the create",
			skipAsRoot: true,
			stage: func(t *testing.T, dir string) {
				t.Helper()
				// Registered before the chmod, so t.TempDir's removal can list
				// the directory whatever happens below.
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatalf("staging the directory at 0500: %v", err)
				}
			},
			why: "the temporary file cannot be created, so there is nothing to clean up and the " +
				"error is the create's *fs.PathError, which renders the temporary's id-derived name",
		},
		{
			name: "a name already held by a non-empty directory",
			stage: func(t *testing.T, dir string) {
				t.Helper()
				blocker := filepath.Join(dir, orphanFrame)
				if err := os.Mkdir(blocker, 0o750); err != nil {
					t.Fatalf("staging the directory at the entry's name: %v", err)
				}
				writeCacheEntry(t, blocker, "occupant")
			},
			why: "the temporary file is created and written, then the rename onto the entry's name " +
				"fails — the one failure that reaches past the temporary, so the one that proves " +
				"it is removed, and the *os.LinkError it returns renders two id-derived names",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back, its type, the text
			// withoutPath leaves of it, and the directory's entries afterwards.
			t.Parallel()

			if tc.skipAsRoot && os.Geteuid() == 0 {
				t.Skip("root creates files in a 0500 directory, so the create does not fail")
			}

			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("opening a root on the cache directory: %v", err)
			}
			t.Cleanup(func() { _ = root.Close() })
			tc.stage(t, dir)
			before := cacheEntries(t, dir)

			err = writeAtomically(root, orphanFrame, []byte("\xff\xd8\xff\xe0 a frame"))

			if err == nil {
				t.Fatalf("writeAtomically(root, %s) = nil, want an error: %s", orphanFrame, tc.why)
			}
			var pathErr *fs.PathError
			var linkErr *os.LinkError
			_, isPath := err.(*fs.PathError) //nolint:errorlint // pins a bare error, as withoutPath needs
			_, isLink := err.(*os.LinkError) //nolint:errorlint // pins a bare error, as withoutPath needs
			if !isPath && !isLink {
				t.Errorf("writeAtomically returned %T (%v), want a bare %T or %T — withoutPath strips "+
					"only those, by type assertion: %s", err, err, pathErr, linkErr, tc.why)
			}
			if stripped := withoutPath(err).Error(); strings.Contains(stripped, orphanFrame) ||
				strings.Contains(stripped, dir) {
				t.Errorf("withoutPath(err) = %q, which still names the entry or its directory — the "+
					"id is getImage's whole authentication (ADR 0010): %s", stripped, tc.why)
			}
			if got := cacheEntries(t, dir); !slices.Equal(got, before) {
				t.Errorf("the directory holds %v afterwards, want %v as before — a failed write "+
					"leaves no temporary behind: %s", got, before, tc.why)
			}
		})
	}
}

// errFstat is the error failingStatDir's Stat returns.
var errFstat = errors.New("fstat failed")

// failingStatDir is a cacheDirHandle whose Stat fails, standing in for the
// fstat(2) failure scenario 8 needs and no real descriptor can be made to give.
type failingStatDir struct {
	// chmods counts the Chmod calls, which a refused directory must never get.
	chmods int
}

// Stat fails with errFstat.
func (d *failingStatDir) Stat() (fs.FileInfo, error) { return nil, errFstat }

// Chmod records the call and succeeds.
func (d *failingStatDir) Chmod(fs.FileMode) error {
	d.chmods++
	return nil
}

// TestCheckCacheDirRefusesWhenTheStatFails covers scenario 8 of the file
// header: an owner that was never checked is not an owner that is fine (#948),
// as listOwnedRoot already holds for the sweep.
func TestCheckCacheDirRefusesWhenTheStatFails(t *testing.T) {
	t.Parallel()

	for _, words := range []cacheWords{thumbnailWords, subtitleWords} {
		t.Run(words.noun, func(t *testing.T) {
			t.Parallel()

			var logged bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logged, nil))
			dir := filepath.Join(t.TempDir(), "cache")
			handle := &failingStatDir{}

			if checkCacheDir(t.Context(), logger, handle, dir, words) {
				t.Errorf("checkCacheDir with a failing Stat = true, want false: the owner was never " +
					"checked, so nothing may be written through the root (#948)")
			}
			if handle.chmods != 0 {
				t.Errorf("Chmod called %d times, want 0: a directory refused unchecked is not tightened",
					handle.chmods)
			}

			var record struct {
				Level string `json:"level"`
				Msg   string `json:"msg"`
				Path  string `json:"path"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(logged.Bytes(), &record); err != nil {
				t.Fatalf("decoding the one log record %q: %v", logged.String(), err)
			}
			if record.Level != "WARN" {
				t.Errorf("level = %q, want WARN", record.Level)
			}
			want := "the " + words.noun + " cache directory could not be checked; nothing is cached there this scan"
			if record.Msg != want {
				t.Errorf("msg = %q, want %q", record.Msg, want)
			}
			if record.Path != dir {
				t.Errorf("path = %q, want %q", record.Path, dir)
			}
			if record.Error != errFstat.Error() {
				t.Errorf("error = %q, want %q", record.Error, errFstat.Error())
			}
		})
	}
}

// TestCreateTempNamesWhatTheLitterSweepsMatch covers scenario 7 of the file
// header: the temporary's name is the other half of the two temp globs.
func TestCreateTempNamesWhatTheLitterSweepsMatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// entry is the cache entry the temporary stands in for.
		entry string
		// glob is the litter pattern the temporary must match.
		glob string
		// otherGlob is the other cache's pattern, which it must not match.
		otherGlob string
	}{
		{
			name:      "a frame's temporary matches the thumbnail litter glob",
			entry:     orphanFrame,
			glob:      cachefile.Thumbnails.TempGlob(),
			otherGlob: cachefile.Subtitles.TempGlob(),
		},
		{
			name:      "a subtitle's temporary matches the subtitle litter glob",
			entry:     orphanSubtitle,
			glob:      cachefile.Subtitles.TempGlob(),
			otherGlob: cachefile.Thumbnails.TempGlob(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned name's shape, its match against
			// both globs, the file's presence and mode, and a second call's name.
			t.Parallel()

			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("opening a root on the cache directory: %v", err)
			}
			t.Cleanup(func() { _ = root.Close() })

			file, tempName, err := createTemp(root, tc.entry)
			if err != nil {
				t.Fatalf("createTemp(root, %s) = %v, want nil", tc.entry, err)
			}
			t.Cleanup(func() { _ = file.Close() })

			digits, ok := strings.CutPrefix(tempName, tc.entry+".")
			if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
				t.Errorf("createTemp named its file %q, want %q, a dot and decimal digits — "+
					"os.CreateTemp's shape, which the litter sweeps were written against", tempName, tc.entry)
			}
			if matched, err := filepath.Match(tc.glob, tempName); err != nil || !matched {
				t.Errorf("%q does not match %q (err %v): a temporary a crash strands would never be "+
					"swept", tempName, tc.glob, err)
			}
			if matched, _ := filepath.Match(tc.otherGlob, tempName); matched {
				t.Errorf("%q matches the other cache's glob %q too", tempName, tc.otherGlob)
			}
			if matched, _ := filepath.Match(tc.glob, tc.entry); matched {
				t.Errorf("the finished entry %q matches its own litter glob %q: a litter sweep would "+
					"unlink the cache it is meant to tidy", tc.entry, tc.glob)
			}

			info, err := os.Stat(filepath.Join(dir, tempName))
			if err != nil {
				t.Fatalf("stat of the temporary in the directory: %v", err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("the temporary is mode %#o, want 0600 until writeAtomically widens it", perm)
			}

			second, secondName, err := createTemp(root, tc.entry)
			if err != nil {
				t.Fatalf("a second createTemp(root, %s) = %v, want nil", tc.entry, err)
			}
			t.Cleanup(func() { _ = second.Close() })
			if secondName == tempName {
				t.Errorf("two createTemp calls for one entry both returned %q, want distinct names — "+
					"two workers writing one entry would share a temporary", tempName)
			}
		})
	}
}

// swappingThumbnailer returns a Thumbnailer over a script that, on its first
// run, swaps a symlink to elsewhere in at cacheDir (renaming the real directory
// to moved) and fails, and on every later run prints extractedFrame; and the
// path of the witness file each run appends one line to.
func swappingThumbnailer(t *testing.T, cacheDir, moved, elsewhere string) (*media.Thumbnailer, string) {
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
		"printf '\\377\\330\\377\\340extracted'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
		Binary: binary,
		Logger: storagetest.DiscardLogger(),
		// See idleThumbnailer: the self-checks would refuse a script.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewThumbnailer() with the fake ffmpeg = %v, want a Thumbnailer", err)
	}
	return thumbnailer, witness
}

// extractedFrame is what swappingThumbnailer's script prints on every run after
// the first: the JPEG start-of-image marker internal/media checks for, then a
// tag that tells it apart from a planted entry.
var extractedFrame = []byte("\xff\xd8\xff\xe0extracted")

// TestThumbnailAllStaysInTheCheckedDirectoryAfterASwap covers scenario 6 of the
// file header (#709): a cache path swapped to another directory mid-scan
// changes neither where the pass looks for a hit nor where it writes.
func TestThumbnailAllStaysInTheCheckedDirectoryAfterASwap(t *testing.T) {
	// Attributes checked: the fork count, the image ids returned, the checked
	// directory's entries and their bytes, and the other directory's entries
	// and bytes.
	//
	// The ordering is deterministic, not raced: with one extraction slot the
	// loop cannot take Bravo's slot until Alpha's worker returns, which is after
	// the script swapped, so Charlie's cache-hit lookup always runs after the
	// swap. Alpha's is the extraction that swaps, and fails.
	t.Parallel()

	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	moved := filepath.Join(base, "moved")
	elsewhere := filepath.Join(base, "elsewhere")
	for _, dir := range []string{cacheDir, elsewhere} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("staging %s: %v", dir, err)
		}
	}

	thumbnailer, witness := swappingThumbnailer(t, cacheDir, moved, elsewhere)
	s := &Scanner{
		thumbnailer:          thumbnailer,
		thumbnailDir:         cacheDir,
		thumbnailConcurrency: 1,
		logger:               storagetest.DiscardLogger(),
		imageIDKey:           testImageIDKey,
	}

	alpha := mediaFileWithRuntime("mf_alpha", "Alpha.mp4")
	bravo := mediaFileWithRuntime("mf_bravo", "Bravo.mp4")
	charlie := mediaFileWithRuntime("mf_charlie", "Charlie.mp4")
	current := map[string]library.MediaFile{}
	for _, file := range []library.MediaFile{alpha, bravo, charlie} {
		assertExtractable(t, file)
		current[file.RelativePath] = file
	}
	bravoID, err := thumbnailID(testImageIDKey, bravo)
	if err != nil {
		t.Fatalf("deriving Bravo's image id: %v", err)
	}
	charlieID, err := thumbnailID(testImageIDKey, charlie)
	if err != nil {
		t.Fatalf("deriving Charlie's image id: %v", err)
	}
	// Written out rather than taken from internal/cachefile, so the test stages
	// and expects the names a cache on disk has.
	bravoName := bravoID + ".jpg"
	charlieName := charlieID + ".jpg"

	// Charlie's frame exists only in the directory the swap links in: a lookup
	// that re-resolves the cache path finds it and calls it a hit.
	planted := []byte("planted, never checked")
	if err := os.WriteFile(filepath.Join(elsewhere, charlieName), planted, 0o640); err != nil {
		t.Fatalf("planting Charlie's frame in the other directory: %v", err)
	}

	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie,
		Path: mediaTree(t, "Alpha.mp4", "Bravo.mp4", "Charlie.mp4")}

	images, err := (&rootPass{scanner: s, lib: lib, indexed: current}).thumbnailAll(t.Context())
	if err != nil {
		t.Fatalf("thumbnailAll() = %v, want nil", err)
	}

	// The fixture's own guard: without the swap, every assertion below is about
	// an ordinary scan.
	if info, err := os.Lstat(moved); err != nil || !info.IsDir() {
		t.Fatalf("the fake ffmpeg never staged the swap (stat of %s = %v)", moved, err)
	}

	forks, err := os.ReadFile(witness)
	if err != nil {
		t.Fatalf("reading the fake ffmpeg's witness: %v", err)
	}
	if got := strings.Count(string(forks), "forked\n"); got != 3 {
		t.Errorf("ffmpeg was forked %d times, want 3 — Charlie's frame exists only in the directory "+
			"swapped in at the cache path, so a lookup through the checked directory misses it and "+
			"extracts; 2 means the lookup followed the path to a directory nobody checked", got)
	}

	wantImages := map[string]string{bravo.ID: bravoID, charlie.ID: charlieID}
	if !maps.Equal(images, wantImages) {
		t.Errorf("thumbnailAll() = %v, want %v — Alpha's extraction failed, the other two succeeded",
			images, wantImages)
	}

	wantMoved := []string{bravoName, charlieName}
	slices.Sort(wantMoved)
	if got := cacheEntries(t, moved); !slices.Equal(got, wantMoved) {
		t.Errorf("the checked directory holds %v, want %v — every write after the swap lands in "+
			"the directory the check was made on", got, wantMoved)
	}
	for _, name := range wantMoved {
		got, err := os.ReadFile(filepath.Join(moved, name))
		if err != nil {
			t.Errorf("reading %s from the checked directory: %v", name, err)
			continue
		}
		if !bytes.Equal(got, extractedFrame) {
			t.Errorf("%s in the checked directory holds %q, want the extracted %q", name, got, extractedFrame)
		}
	}

	if got := cacheEntries(t, elsewhere); !slices.Equal(got, []string{charlieName}) {
		t.Errorf("the directory swapped in at the cache path holds %v, want only the planted [%s] — "+
			"a write followed the path", got, charlieName)
	}
	if got, err := os.ReadFile(filepath.Join(elsewhere, charlieName)); err != nil {
		t.Errorf("reading the planted frame: %v", err)
	} else if !bytes.Equal(got, planted) {
		t.Errorf("the planted frame holds %q, want %q untouched", got, planted)
	}
}
