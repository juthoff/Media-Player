//go:build unix

// Tests for what internal/media's Thumbnailer.ComposePoster does when the name
// it is given resolves to something other than a regular file.
//
// A separate file, and build-tagged, for the reason thumbnail_unix_test.go is:
// the mkfifo and symlink helpers come from probe_unix_test.go, which carries the
// same tag. A poster is a file the household wrote into the share, so it can be
// a link or a named pipe by the time a scan reaches it, exactly as a video can.
//
// Package media_test: see media_test.go for the fake ffmpeg and the helpers,
// and poster_test.go for the rest of ComposePoster's scenarios.
//
// Scenarios (continuing poster_test.go's):
//  12. nothing but a regular file is composed, whatever the name points at —
//     checks, per entry: that the error unwraps to ErrNotRegularFile, that the
//     fake ffmpeg recorded no argv, and that the error text names neither the
//     root nor the entry; entries cover a named pipe, a symbolic link out of
//     the root, one pointing back inside it, a directory carrying an image
//     extension, and a season folder replaced by a symbolic link out of the
//     root
//
// Out of scope:
//   - The substitution race and an intermediate replaced by a regular file:
//     ComposePoster reaches the same openInRoot Extract does, and
//     thumbnail_unix_test.go and probe_unix_test.go assert that mechanism; what
//     is left to establish here is that ComposePoster goes through it at all.
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestComposePosterEntryKind covers scenario 12 in the file header.
func TestComposePosterEntryKind(t *testing.T) {
	t.Parallel()

	// One root holding every entry, built once: the scenarios only read it.
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "fremd.jpg")
	writeFile(t, outside, encodeJPEG(t, gradient(20, 30)))
	writeFile(t, filepath.Join(root, "poster.jpg"), encodeJPEG(t, gradient(20, 30)))

	mkfifo(t, filepath.Join(root, "season01-poster.jpg"))
	symlink(t, outside, filepath.Join(root, "season02-poster.jpg"))
	symlink(t, "poster.jpg", filepath.Join(root, "season03-poster.jpg"))
	if err := os.Mkdir(filepath.Join(root, "season04-poster.png"), 0o755); err != nil {
		t.Fatalf("creating a directory named like a poster: %v", err)
	}
	outsideDir := t.TempDir()
	writeFile(t, filepath.Join(outsideDir, "poster.jpg"), encodeJPEG(t, gradient(20, 30)))
	symlink(t, outsideDir, filepath.Join(root, "Season 05"))

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// relPath is the entry ComposePoster is asked for.
		relPath string
	}{
		{
			name:    "a named pipe, which open(2) would otherwise wait on for a writer",
			relPath: "season01-poster.jpg",
		},
		{
			name:    "a symbolic link pointing out of the root",
			relPath: "season02-poster.jpg",
		},
		{
			// os.Root follows a link that lands back inside the root, so only
			// the Lstat before the open refuses this one.
			name:    "a symbolic link pointing back inside the root",
			relPath: "season03-poster.jpg",
		},
		{
			name:    "a directory carrying an image extension",
			relPath: "season04-poster.png",
		},
		{
			name:    "a season folder replaced by a symbolic link out of the root",
			relPath: "Season 05/poster.jpg",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to ErrNotRegularFile,
			// that the fake ffmpeg recorded no argv, and that the error text
			// names neither the root nor the entry.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			cover, err := fake.thumbnailer.ComposePoster(t.Context(), root, tc.relPath)
			if !errors.Is(err, media.ErrNotRegularFile) {
				t.Fatalf("ComposePoster() = %v, want it to unwrap to ErrNotRegularFile", err)
			}
			if cover != nil {
				t.Errorf("ComposePoster() returned %d bytes alongside the error, want none", len(cover))
			}
			// ffmpeg handed a link out of the root would decode whatever it points
			// at, and this server would cache and serve the result as a cover.
			if args := fake.arguments(t); args != nil {
				t.Errorf("ffmpeg ran with %v, want it never started", args)
			}
			if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), tc.relPath) {
				t.Errorf("ComposePoster() error = %q, want it to disclose neither the root %q nor the "+
					"entry %q", err.Error(), root, tc.relPath)
			}
		})
	}
}
