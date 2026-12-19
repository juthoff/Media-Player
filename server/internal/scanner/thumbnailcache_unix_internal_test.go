//go:build unix

// Tests for the root tightenCacheDir and tightenThumbnailDir hand back — or
// withhold — for the cache directory they were given (#705, #709: the root is
// the checked descriptor every later stat and write goes through).
//
// A separate file from thumbnailcache_internal_test.go, and build-tagged,
// because every row stages a permission bit, which decides nothing on Windows.
// Package scanner, not scanner_test: tightenCacheDir, tightenThumbnailDir,
// thumbnailWords and subtitleWords are all unexported — see
// thumbnailcache_internal_test.go's header for the rest of that reasoning.
//
// Scenarios:
//  1. a cache directory this process owns is handed back as a root, whether it
//     was already clean or had to be narrowed — checks: that tightenCacheDir
//     returns a non-nil *os.Root for a directory at 0750 and at 0777, for both
//     caches' words, that tightenThumbnailDir returns one for the same two
//     thumbnail rows (the wrapper hands the root back), that the root's "."
//     is the staged directory itself (os.SameFile against a stat of the path),
//     and the directory's permission bits afterwards (0750 in every case: left
//     alone, or narrowed)
//  2. a cache path that cannot be opened yields no root (#709) — checks: that
//     tightenCacheDir returns nil for a path that is not there, and for a
//     directory this process owns at 0333 (write and search, no read), whose
//     open fails; the permission bits of the 0333 directory are still 0333
//     afterwards. The 0333 row skips under root, whose open ignores the read
//     bit. Before #709 both were reported usable and the write went by path;
//     with every write going through the checked descriptor there is nothing
//     to write through when the open fails, so the cache is skipped
//  3. the two warnings that name one cached entry call it by what the cache
//     holds (#89): an image in the thumbnail cache, which holds frames and
//     composed covers alike, and a subtitle in the subtitle cache — checks,
//     per cache: the message of the loose-mode warning a 0777 directory gets,
//     and of warnForeignCacheDir's, each containing "cached image" or "cached
//     subtitle" and not "cached frame". warnForeignCacheDir is called directly,
//     for the reason the out-of-scope note below gives
//
// Out of scope:
//   - Both foreign-owner branches of tightenCacheDir: the owner check on the
//     opened descriptor's stat, and the fallback stat by path after a failed
//     open, along with the warnForeignCacheDir record each logs. Staging a
//     cache directory owned by somebody else needs a second uid, which a test
//     process cannot arrange and a root runner would ignore — the same wall
//     internal/storage's tighten_unix_test.go records for tightenDataDir. So
//     the predicate both branches ask, cachefile.ForeignOwner, is pinned as a
//     function by internal/cachefile's owner_unix_test.go, over the
//     *syscall.Stat_t a stat of such a directory would have returned, and the
//     other direction — that a directory this server owns is still handed
//     back — is the false-refusal guard scenario 1 holds.
package scanner

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// TestCacheWarningsNameTheEntryTheCacheHolds covers scenario 3 of the file
// header: the thumbnail cache holds composed season covers beside frames, so
// its warnings call an entry an image (#89).
func TestCacheWarningsNameTheEntryTheCacheHolds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// words is the cache whose warnings are written.
		words cacheWords
		// want is the phrase each warning must carry.
		want string
	}{
		{name: "thumbnail cache", words: thumbnailWords, want: "cached image"},
		{name: "subtitle cache", words: subtitleWords, want: "cached subtitle"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the msg of the loose-mode warning and of the
			// foreign-owner warning, each holding want and not "cached frame".
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "cache")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatalf("staging the cache directory: %v", err)
			}
			// An explicit chmod, so the staged mode is not the runner's umask.
			if err := os.Chmod(dir, 0o777); err != nil {
				t.Fatalf("staging the cache directory at 0777: %v", err)
			}

			var logged bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logged, nil))
			if root := tightenCacheDir(t.Context(), logger, dir, tc.words); root != nil {
				_ = root.Close()
			}
			warnForeignCacheDir(t.Context(), logger, dir, tc.words, 4242)

			var messages []string
			decoder := json.NewDecoder(&logged)
			for decoder.More() {
				var record struct {
					// Msg is the record's message.
					Msg string `json:"msg"`
				}
				if err := decoder.Decode(&record); err != nil {
					t.Fatalf("decoding a log record from %q: %v", logged.String(), err)
				}
				messages = append(messages, record.Msg)
			}
			if len(messages) != 2 {
				t.Fatalf("logged %d records, want 2 (the loose-mode warning, then the foreign-owner one): %q",
					len(messages), messages)
			}
			for _, msg := range messages {
				if !strings.Contains(msg, tc.want) || strings.Contains(msg, "cached frame") {
					t.Errorf("msg = %q, want it to name an entry as %q and never as %q: the thumbnail cache "+
						"holds composed covers beside frames (#89)", msg, tc.want, "cached frame")
				}
			}
		})
	}
}

// TestTightenCacheDirHandsBackARootOnlyForAnOpenableOwnedDirectory pins that a
// cache directory this process owns is handed back as a root on that very
// directory, whether it was clean or had to be narrowed, that
// tightenThumbnailDir hands that root back, and that a path the open refuses —
// missing, or owned without its read bit — yields no root at all (#709). See
// scenarios 1 and 2 in the file header.
func TestTightenCacheDirHandsBackARootOnlyForAnOpenableOwnedDirectory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// words picks the cache whose warnings the call would write; always
		// thumbnailWords on a row that sets viaThumbnailWrapper.
		words cacheWords
		// viaThumbnailWrapper calls tightenThumbnailDir instead of
		// tightenCacheDir, pinning that the wrapper hands the root back
		// rather than dropping it.
		viaThumbnailWrapper bool
		// skipAsRoot skips the row under euid 0, where a missing read bit
		// does not stop the open the row relies on failing.
		skipAsRoot bool
		// perm is the mode the directory is staged at; zero stages no directory
		// at all, so the open fails.
		perm os.FileMode
		// wantRoot says whether the call must hand back a root.
		wantRoot bool
		// wantPerm is the directory's permission bits afterwards; unchecked when
		// perm is zero.
		wantPerm os.FileMode
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:     "a clean thumbnail cache this process owns is handed back and left at 0750",
			words:    thumbnailWords,
			perm:     0o750,
			wantRoot: true,
			wantPerm: 0o750,
			why:      "the ordinary install: nothing to narrow and nobody else's directory",
		},
		{
			name:     "a loose thumbnail cache this process owns is handed back once narrowed to 0750",
			words:    thumbnailWords,
			perm:     0o777,
			wantRoot: true,
			wantPerm: 0o750,
			why: "a loose mode is warned about and narrowed, never refused — only a foreign owner " +
				"or a directory that cannot be opened makes the cache unusable",
		},
		{
			name:     "a clean subtitle cache this process owns is handed back and left at 0750",
			words:    subtitleWords,
			perm:     0o750,
			wantRoot: true,
			wantPerm: 0o750,
			why:      "the subtitle cache is held to the thumbnail cache's floor and the same verdict",
		},
		{
			name:     "a loose subtitle cache this process owns is handed back once narrowed to 0750",
			words:    subtitleWords,
			perm:     0o777,
			wantRoot: true,
			wantPerm: 0o750,
			why:      "the subtitle cache's loose mode is narrowed and kept, as the thumbnail cache's is",
		},
		{
			name:                "the thumbnail wrapper hands back a root on a clean cache this process owns",
			words:               thumbnailWords,
			viaThumbnailWrapper: true,
			perm:                0o750,
			wantRoot:            true,
			wantPerm:            0o750,
			why: "tightenThumbnailDir must hand back tightenCacheDir's root; dropping it would " +
				"leave thumbnailAll with nothing to write through",
		},
		{
			name:                "the thumbnail wrapper hands back a root on a loose cache this process owns",
			words:               thumbnailWords,
			viaThumbnailWrapper: true,
			perm:                0o777,
			wantRoot:            true,
			wantPerm:            0o750,
			why:                 "the wrapper's root on the narrowing path is tightenCacheDir's too",
		},
		{
			name:       "an owned cache without its read bit fails the open and yields no root",
			words:      thumbnailWords,
			perm:       0o333,
			wantRoot:   false,
			wantPerm:   0o333,
			skipAsRoot: true,
			why: "every write goes through the descriptor the check was made on (#709), and a " +
				"directory that cannot be opened has none — writing by path instead is the re-resolution " +
				"a swapped symlink escapes the check through. The open-failed branch leaves the mode as it was",
		},
		{
			name:     "a cache path that is not there yields no root",
			words:    thumbnailWords,
			wantRoot: false,
			why: "nothing was opened, so nothing was checked and there is nothing to write through; " +
				"before #709 this was reported usable and the write went by path",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether tightenCacheDir (or
			// tightenThumbnailDir) returns a root, that a returned root's "."
			// is the staged directory, and, for a staged directory, its
			// permission bits afterwards.
			t.Parallel()

			if tc.skipAsRoot && os.Geteuid() == 0 {
				t.Skip("root opens a directory whatever its read bit, so the open-failed branch is not reached")
			}

			dir := filepath.Join(t.TempDir(), "cache")
			if tc.perm != 0 {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatalf("staging the cache directory: %v", err)
				}
				// Registered after t.TempDir, so it runs before the TempDir's
				// removal: a directory without its read bit cannot be listed.
				t.Cleanup(func() {
					if err := os.Chmod(dir, 0o700); err != nil {
						t.Errorf("restoring the cache directory's mode for cleanup: %v", err)
					}
				})
				// An explicit chmod, so the staged mode is not the runner's umask.
				if err := os.Chmod(dir, tc.perm); err != nil {
					t.Fatalf("staging the cache directory at %#o: %v", tc.perm, err)
				}
			}

			var root *os.Root
			call := "tightenCacheDir"
			if tc.viaThumbnailWrapper {
				call = "tightenThumbnailDir"
				root = tightenThumbnailDir(t.Context(), storagetest.DiscardLogger(), dir)
			} else {
				root = tightenCacheDir(t.Context(), storagetest.DiscardLogger(), dir, tc.words)
			}
			if root != nil {
				t.Cleanup(func() { _ = root.Close() })
			}

			switch {
			case tc.wantRoot && root == nil:
				t.Errorf("%s(%s, %s words) = nil, want a root on the directory: %s",
					call, dir, tc.words.noun, tc.why)
			case !tc.wantRoot && root != nil:
				t.Errorf("%s(%s, %s words) = a root, want nil: %s", call, dir, tc.words.noun, tc.why)
			case root != nil:
				// The root must be the directory that was checked, not merely some
				// open directory: every later stat and write resolves under it.
				inRoot, err := root.Stat(".")
				if err != nil {
					t.Fatalf("stat of the root's own directory: %v", err)
				}
				atPath, err := os.Stat(dir)
				if err != nil {
					t.Fatalf("stat of the cache directory by path: %v", err)
				}
				if !os.SameFile(inRoot, atPath) {
					t.Errorf("%s(%s) returned a root on some other directory, want the cache "+
						"directory itself: %s", call, dir, tc.why)
				}
			}
			if tc.perm == 0 {
				return
			}
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("stat of the cache directory afterwards: %v", err)
			}
			if got := info.Mode().Perm(); got != tc.wantPerm {
				t.Errorf("cache directory mode afterwards = %#o, want %#o: %s", got, tc.wantPerm, tc.why)
			}
		})
	}
}
