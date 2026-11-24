//go:build unix

// Tests for the owner check on the two cache directories (#705): the predicate
// that decides whether a cache directory belongs to somebody this server cannot
// trust, and the root tightenCacheDir and tightenThumbnailDir hand back — or
// withhold — for the cache they were given (#709: the root is the checked
// descriptor every later stat and write goes through).
//
// A separate file from thumbnailcache_internal_test.go, and build-tagged,
// because the predicate's input is a *syscall.Stat_t, which only unix has. A
// row for it in an untagged file would not compile on Windows, and a mode bit
// decides nothing there anyway. Package scanner, not scanner_test:
// foreignCacheDirOwner, tightenCacheDir, tightenThumbnailDir, thumbnailWords
// and subtitleWords are all unexported — see thumbnailcache_internal_test.go's
// header for the rest of that reasoning.
//
// This mirrors internal/storage's foreignDataDirOwner and its
// TestForeignDataDirOwner (tighten_unix_test.go, scenario 44): the same owner
// rule — this process or root is fine, anybody else is not — and the same
// fail-closed stance on a Sys() value that names no owner. A cache directory
// somebody else owns can be chmod-ed back open by that somebody the moment
// after this server narrowed it, so the mode check alone vouches for nothing.
//
// Scenarios:
//  1. the owner predicate lets this process and root through and refuses
//     anybody else, failing closed on anything that is not a *syscall.Stat_t —
//     checks: the foreign flag foreignCacheDirOwner returns for each row, and
//     the uid it returns on the row with a third owner
//  2. a cache directory this process owns is handed back as a root, whether it
//     was already clean or had to be narrowed — checks: that tightenCacheDir
//     returns a non-nil *os.Root for a directory at 0750 and at 0777, for both
//     caches' words, that tightenThumbnailDir returns one for the same two
//     thumbnail rows (the wrapper hands the root back), that the root's "."
//     is the staged directory itself (os.SameFile against a stat of the path),
//     and the directory's permission bits afterwards (0750 in every case: left
//     alone, or narrowed)
//  3. a cache path that cannot be opened yields no root (#709) — checks: that
//     tightenCacheDir returns nil for a path that is not there, and for a
//     directory this process owns at 0333 (write and search, no read), whose
//     open fails; the permission bits of the 0333 directory are still 0333
//     afterwards. The 0333 row skips under root, whose open ignores the read
//     bit. Before #709 both were reported usable and the write went by path;
//     with every write going through the checked descriptor there is nothing
//     to write through when the open fails, so the cache is skipped
//
// Out of scope:
//   - Both foreign-owner branches of tightenCacheDir: the owner check on the
//     opened descriptor's stat, and the fallback stat by path after a failed
//     open, along with the warnForeignCacheDir record each logs. Staging a
//     cache directory owned by somebody else needs a second uid, which a test
//     process cannot arrange and a root runner would ignore — the same wall
//     internal/storage's tighten_unix_test.go records for tightenDataDir. So
//     scenario 1 pins the predicate as a function, over the *syscall.Stat_t a
//     stat of such a directory would have returned, and the other direction —
//     that a directory this server owns is still handed back — is the
//     false-refusal guard scenario 2 holds.
package scanner

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// otherCacheUID returns a uid that is neither this process's euid nor root's,
// for the predicate row that needs a cache directory owned by somebody else.
//
// Derived from the euid rather than written as a literal, so the row built on
// it means the same thing on a root runner, where the euid is 0, as on a
// developer machine, where any fixed number might happen to be the account
// running the tests. A scanner-local copy of internal/storage's otherUID:
// test helpers do not cross package boundaries.
func otherCacheUID() uint32 {
	euid := uint32(os.Geteuid())
	for _, candidate := range []uint32{euid + 1, euid + 2} {
		if candidate != 0 && candidate != euid {
			return candidate
		}
	}
	// Unreachable: neither candidate is the euid, and at most one of two
	// consecutive values can wrap to 0.
	return 1
}

// TestForeignCacheDirOwner covers the predicate tightenCacheDir withholds a cache
// directory on when it belongs to somebody else. See scenario 1 in the file
// header.
//
// A table over Sys() values rather than staged directories: a directory owned
// by a third uid is exactly what a test process cannot create, so the only way
// to put that row in front of the predicate at all is to hand it the
// *syscall.Stat_t a stat of one would have returned.
func TestForeignCacheDirOwner(t *testing.T) {
	t.Parallel()

	euid := uint32(os.Geteuid())
	third := otherCacheUID()

	tests := []struct {
		// name is the subtest's title.
		name string
		// sys is what fs.FileInfo.Sys() would hand the predicate.
		sys any
		// wantForeign is the verdict the row expects.
		wantForeign bool
		// checkUID says whether the returned uid is part of the row's contract.
		// It is only on the foreign row with a real owner: on the rows that are
		// let through the uid is read by nobody, and on the fail-closed rows
		// there is no owner to report.
		checkUID bool
		// wantUID is the owner the row expects back when checkUID is set.
		wantUID uint32
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:        "a cache directory owned by this process is not foreign",
			sys:         &syscall.Stat_t{Uid: euid},
			wantForeign: false,
			why: "the directory this server's own MkdirAll created, and the false-refusal guard: " +
				"answering true here leaves every install without thumbnails or subtitles",
		},
		{
			name:        "a cache directory owned by root is not foreign",
			sys:         &syscall.Stat_t{Uid: 0},
			wantForeign: false,
			why: "the add-on's /data is created by the supervisor as root, and root can replace " +
				"anything on the machine whoever owns the directory — refusing it buys nothing",
		},
		{
			name:        "a cache directory owned by a third uid is foreign and names that uid",
			sys:         &syscall.Stat_t{Uid: third},
			wantForeign: true,
			checkUID:    true,
			wantUID:     third,
			why: "the case issue 705 is about: whoever owns the directory can chmod it back open " +
				"after this server narrowed it, so the mode check alone vouches for nothing. The " +
				"uid goes into the warning so an operator knows whose directory it is",
		},
		{
			name:        "a nil Sys value fails closed",
			sys:         nil,
			wantForeign: true,
			why: "an owner that could not be determined is not an owner that is fine — the stance " +
				"internal/storage's foreignDataDirOwner takes for the data directory",
		},
		{
			name:        "a value that is not a Stat_t fails closed",
			sys:         "not a stat",
			wantForeign: true,
			why: "a filesystem or platform that hands back something else has told this server " +
				"nothing about the owner, and letting it through is the open branch the check exists " +
				"to remove",
		},
		{
			name:        "a Stat_t value rather than a pointer fails closed",
			sys:         syscall.Stat_t{Uid: euid},
			wantForeign: true,
			why: "carries this process's own uid, so a predicate that read the owner out of any " +
				"Stat_t-shaped value would let it through — what Sys() returns on unix is a pointer, " +
				"and the assertion is on exactly that type",
		},
		{
			name:        "a nil Stat_t pointer fails closed",
			sys:         (*syscall.Stat_t)(nil),
			wantForeign: true,
			why: "the right type with nothing behind it: a predicate that asserted the type and then " +
				"dereferenced would panic the scan, and one that treated it as uid 0 would let it through",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the foreign flag foreignCacheDirOwner returns
			// and, on the row with a third owner, the uid it hands back.
			t.Parallel()

			uid, foreign := foreignCacheDirOwner(tc.sys)

			if foreign != tc.wantForeign {
				t.Fatalf("foreignCacheDirOwner(%#v) = _, %t, want %t (euid %d): %s",
					tc.sys, foreign, tc.wantForeign, euid, tc.why)
			}
			if tc.checkUID && uid != tc.wantUID {
				t.Errorf("foreignCacheDirOwner(%#v) = %d, _, want %d: %s", tc.sys, uid, tc.wantUID, tc.why)
			}
		})
	}
}

// TestTightenCacheDirHandsBackARootOnlyForAnOpenableOwnedDirectory pins that a
// cache directory this process owns is handed back as a root on that very
// directory, whether it was clean or had to be narrowed, that
// tightenThumbnailDir hands that root back, and that a path the open refuses —
// missing, or owned without its read bit — yields no root at all (#709). See
// scenarios 2 and 3 in the file header.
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
				root = tightenThumbnailDir(t.Context(), discardingLogger(), dir)
			} else {
				root = tightenCacheDir(t.Context(), discardingLogger(), dir, tc.words)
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
