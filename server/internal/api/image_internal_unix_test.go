//go:build unix

// Tests for image.go's refuseLinkedCachedFile, the link-count check openCachedFile
// runs on the descriptor it opened.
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
//
// Out of scope:
//   - A descriptor stat that already reads two links, which image_unix_test.go's
//     scenario 14 covers end to end through the handler.
//   - A Sys() that is not a *syscall.Stat_t, which no unix platform produces.
//   - The owner predicate openCachedFile holds the cache directory to (#708),
//     cachefile.ForeignOwner, whose table is internal/cachefile's
//     owner_unix_test.go; image_internal_test.go's scenarios 11 to 13 cover
//     what the handler does with its answer.
package api

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
