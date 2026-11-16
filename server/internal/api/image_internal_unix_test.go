//go:build unix

// Tests for image.go's refuseLinkedCachedFile, the link-count check openCachedFile
// runs on the descriptor it opened, and for foreignCacheDirOwner, the owner
// predicate it holds the cache directory to (#708).
//
// Placement note: package api rather than api_test, and not driven through a
// request, because what three of these rows stage is a race. The check compares
// the stat openCachedFile took on its descriptor with a second Lstat of the name,
// and a request can only ever hand it two stats taken a moment apart on an
// unchanged directory. A fs.FileInfo is a snapshot, so taking one and then
// changing the directory before the call reproduces exactly what an unlink or
// a relink landing between the fstat and the re-stat would leave behind,
// without a timing loop. Build-tagged unix for image_unix_test.go's reason:
// every row is staged with os.Link or relies on a Stat_t.
//
// Scenarios:
//  1. the name is the inode's only link at both stats — checks: a nil error
//  2. the name was unlinked after the open — checks: errCachedFileMissing
//  3. the name now holds a different file — checks: errCachedFileMissing
//  4. the descriptor's stat read one link and the name has since been linked
//     back — checks: errCachedFileLinked by errors.Is, and that the rendered
//     error carries the link count
//  5. the owner predicate lets this process and root through and refuses
//     anybody else, failing closed on anything that is not a non-nil
//     *syscall.Stat_t — checks: the foreign flag foreignCacheDirOwner returns
//     for each row, and the uid it returns on the row with a third owner. The
//     api-local copy of internal/scanner's predicate, pinned by the same table
//     as that package's TestForeignCacheDirOwner so the two cannot drift
//
// Out of scope:
//   - A descriptor stat that already reads two links, which image_unix_test.go's
//     scenario 14 covers end to end through the handler.
//   - A Sys() that is not a *syscall.Stat_t, which no unix platform produces.
package api

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestRefuseLinkedThumbnail covers each state the cache entry can be in by the
// time the name is stat'ed again. See the file header for the scenario list and
// for why a stale snapshot stands in for the race.
func TestRefuseLinkedThumbnail(t *testing.T) {
	t.Parallel()

	const name = "im_frame.jpg"

	tests := []struct {
		// name is the subtest name, describing what happened after the open.
		name string
		// after changes dir once the descriptor's stat has been taken, standing
		// in for whatever a writer to the cache did in the window.
		after func(t *testing.T, dir string)
		// want is matched with errors.Is; nil means the check must pass.
		want error
		// wantText is a substring the rendered error must carry, if any.
		wantText string
		why      string
	}{
		{
			name:  "the only link at both stats",
			after: func(*testing.T, string) {},
			want:  nil,
			why:   "the state every frame the scanner writes is in; refusing it would serve nothing",
		},
		{
			name: "unlinked after the open",
			after: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					t.Fatalf("unlinking the frame: %v", err)
				}
			},
			want: errCachedFileMissing,
			why: "the descriptor read one link because the planted name was gone at that " +
				"moment; the inode it holds can still be a foreign file kept alive by another name",
		},
		{
			name: "replaced by a different file",
			after: func(t *testing.T, dir string) {
				path := filepath.Join(dir, name)
				// Hold the original open across the unlink, as openCachedFile's
				// descriptor does. Without it the inode is freed, and ext4 and
				// tmpfs hand its number straight to the replacement, so
				// os.SameFile would see one file where there are two. APFS does
				// not reuse the number, which is why this passed on macOS only.
				held, err := os.Open(path)
				if err != nil {
					t.Fatalf("holding the frame open: %v", err)
				}
				t.Cleanup(func() { held.Close() })
				if err := os.Remove(path); err != nil {
					t.Fatalf("unlinking the frame: %v", err)
				}
				if err := os.WriteFile(path, []byte("another inode"), 0o600); err != nil {
					t.Fatalf("writing the replacement: %v", err)
				}
			},
			want: errCachedFileMissing,
			why: "a single-link file now standing at the name says nothing about the inode the " +
				"descriptor holds, so the two have to be the same file",
		},
		{
			name: "linked back after the fstat",
			after: func(t *testing.T, dir string) {
				if err := os.Link(filepath.Join(dir, name), filepath.Join(dir, "elsewhere.jpg")); err != nil {
					t.Fatalf("linking the frame back: %v", err)
				}
			},
			want:     errCachedFileLinked,
			wantText: "has 2 links",
			why: "the unlink-then-relink race: the descriptor's count read one, and only the " +
				"re-stat sees the second name the inode has again",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned error by errors.Is, and the
			// rendered text where a row names one.
			t.Parallel()

			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("frame"), 0o600); err != nil {
				t.Fatalf("writing the frame: %v", err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("opening the cache root: %v", err)
			}
			t.Cleanup(func() { root.Close() })

			var opened fs.FileInfo
			opened, err = root.Lstat(name)
			if err != nil {
				t.Fatalf("stat'ing the frame: %v", err)
			}
			tc.after(t, dir)

			got := refuseLinkedCachedFile(root, name, opened)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("refuseLinkedCachedFile = %v, want nil: %s", got, tc.why)
				}
				return
			}
			if !errors.Is(got, tc.want) {
				t.Fatalf("refuseLinkedCachedFile = %v, want %v: %s", got, tc.want, tc.why)
			}
			if tc.wantText != "" && !strings.Contains(got.Error(), tc.wantText) {
				t.Errorf("refuseLinkedCachedFile renders as %q, want it to carry %q: %s",
					got.Error(), tc.wantText, tc.why)
			}
		})
	}
}

// otherCacheUID returns a uid that is neither this process's euid nor root's,
// for the predicate row that needs a cache directory owned by somebody else.
//
// Derived from the euid rather than written as a literal, so the row means the
// same thing on a root runner as on a developer machine. An api-local copy of
// internal/scanner's helper of the same name: test helpers do not cross
// package boundaries.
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

// TestForeignCacheDirOwner covers the predicate openCachedFile refuses a cache
// directory on when it belongs to somebody else. See scenario 5 in the file
// header.
//
// A table over Sys() values rather than staged directories: a directory owned
// by a third uid is exactly what a test process cannot create.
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
		// checkUID says whether the returned uid is part of the row's contract:
		// only on the foreign row with a real owner.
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
			why:         "the false-refusal guard: answering true here serves no thumbnail or subtitle at all",
		},
		{
			name:        "a cache directory owned by root is not foreign",
			sys:         &syscall.Stat_t{Uid: 0},
			wantForeign: false,
			why:         "the add-on's /data is created as root, and root can replace anything whoever owns the directory",
		},
		{
			name:        "a cache directory owned by a third uid is foreign and names that uid",
			sys:         &syscall.Stat_t{Uid: third},
			wantForeign: true,
			checkUID:    true,
			wantUID:     third,
			why:         "the case #708 is about: that owner can swap a cached file under its id, and the uid goes into the 500's log",
		},
		{
			name:        "a nil Sys value fails closed",
			sys:         nil,
			wantForeign: true,
			why:         "an owner that could not be determined is not an owner that is fine",
		},
		{
			name:        "a value that is not a Stat_t fails closed",
			sys:         "not a stat",
			wantForeign: true,
			why:         "a Sys() of another type has told this server nothing about the owner",
		},
		{
			name:        "a Stat_t value rather than a pointer fails closed",
			sys:         syscall.Stat_t{Uid: euid},
			wantForeign: true,
			why:         "carries this process's own uid, so only the exact pointer assertion refuses it",
		},
		{
			name:        "a nil Stat_t pointer fails closed",
			sys:         (*syscall.Stat_t)(nil),
			wantForeign: true,
			why:         "the right type with nothing behind it: dereferencing it would panic the handler",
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
