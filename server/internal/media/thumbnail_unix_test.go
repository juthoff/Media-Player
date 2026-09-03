//go:build unix

// Tests for what internal/media.Extract does when the name it is given resolves
// to something other than a regular file.
//
// A separate file, and build-tagged, for the reason probe_unix_test.go is:
// staging these entries needs syscall.Mkfifo and os.Symlink, neither of which
// compiles or behaves the same way on Windows, so TestMain's runtime skip would
// come too late to help. The mkfifo and symlink helpers below come from that
// file, which carries the same tag.
//
// The concern is the mount's, not this package's: the share is writable by every
// machine on it, so an entry the walk classified as a file can be a directory, a
// link or a named pipe by the time an extraction reaches it. A named pipe is the
// one that costs something — open(2) on one with no writer waits, and no context
// cancels a thread parked in the kernel — and a scan that grabs frames holds a
// second process open per file, so the same hole would cost twice as much here.
//
// Package media_test: see media_test.go for the fake ffmpeg and the helpers, and
// thumbnail_test.go for the rest of Extract's scenarios.
//
// Scenarios:
//  23. nothing but a regular file is extracted from, whatever the name points at
//     — checks, per entry: that the error unwraps to ErrNotRegularFile, that
//     the fake ffmpeg recorded no argv, and that the error text names neither
//     the root nor the entry; entries cover a named pipe, a symbolic link out
//     of the root as the final component, one pointing back inside it, a
//     directory, an intermediate directory component replaced by a symlink
//     out of the root, and one replaced by a regular file
//
// Out of scope:
//   - The substitution race probe_unix_test.go drives. Both calls reach the same
//     openInRoot, so the window and the O_NONBLOCK that closes it are one
//     mechanism asserted once; what is left to establish here is that Extract
//     goes through it at all, which the entries below do.
//   - Device nodes and sockets, refused by the same Mode().IsRegular() test and
//     needing root to stage.
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestExtractEntryKind covers the entries that are not files. See scenario 23 in
// the file header.
func TestExtractEntryKind(t *testing.T) {
	t.Parallel()

	// One root holding all four, built once: the scenarios read it and never write
	// to it, and building four roots would say nothing extra.
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Geheim.mp4")
	writeFile(t, outside, notMP4)
	writeFile(t, filepath.Join(root, "Manitu.mp4"), notMP4)

	mkfifo(t, filepath.Join(root, "Pfeife.mp4"))
	symlink(t, outside, filepath.Join(root, "Ausbruch.mp4"))
	symlink(t, "Manitu.mp4", filepath.Join(root, "Verweis.mp4"))
	if err := os.Mkdir(filepath.Join(root, "Staffel 01.mp4"), 0o755); err != nil {
		t.Fatalf("creating a directory named like a media file: %v", err)
	}

	outsideDir := t.TempDir()
	writeFile(t, filepath.Join(outsideDir, "Folge.mp4"), notMP4)
	symlink(t, outsideDir, filepath.Join(root, "Aussenlager"))

	writeFile(t, filepath.Join(root, "Mauer"), notMP4)

	tests := []struct {
		name    string
		relPath string
	}{
		{
			name:    "a named pipe, which open(2) would otherwise wait on for a writer",
			relPath: "Pfeife.mp4",
		},
		{
			name:    "a symbolic link pointing out of the root",
			relPath: "Ausbruch.mp4",
		},
		{
			// The load-bearing one. os.Root refuses a link that leaves the root but
			// follows one that lands back inside it, so this entry would be opened
			// and decoded as its target if the Lstat before the open ever went away
			// — and what the walk classified was a regular file, so a link in its
			// place is a substitution somebody with write access made.
			name:    "a symbolic link pointing back inside the root, which os.Root would follow",
			relPath: "Verweis.mp4",
		},
		{
			name:    "a directory carrying an indexed extension",
			relPath: "Staffel 01.mp4",
		},
		{
			// Not the last component: os.Root refuses the escape as it resolves
			// "Aussenlager", carrying neither ErrNotRegularFile nor an fs sentinel
			// of its own — openInRoot's escapesRoot is what folds this into the
			// same error as the entries above (issue #96).
			name:    "an intermediate directory component replaced by a symlink out of the root",
			relPath: "Aussenlager/Folge.mp4",
		},
		{
			// Not the last component either, but ENOTDIR rather than an escape:
			// os.Root has nothing to resolve "Folge.mp4" against once "Mauer" is
			// a regular file, and openInRoot's intermediateNotDir is what folds
			// this into the same error as the entries above (issue #326).
			name:    "an intermediate directory component replaced by a regular file",
			relPath: "Mauer/Folge.mp4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to ErrNotRegularFile, that
			// the fake ffmpeg recorded no argv, and that the error text names
			// neither the root nor the entry.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			_, err := fake.thumbnailer.Extract(t.Context(), root, tc.relPath, defaultRuntime, defaultStreamIndex)
			if !errors.Is(err, media.ErrNotRegularFile) {
				t.Fatalf("Extract() = %v, want it to unwrap to ErrNotRegularFile", err)
			}
			// The name never reaching a child process is the guarantee rather than
			// an optimisation: ffmpeg given the name of a link out of the root would
			// decode whatever it points at, and this server would cache the frame.
			if args := fake.arguments(t); args != nil {
				t.Errorf("ffmpeg ran with %v, want it never to have been started", args)
			}
			if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), tc.relPath) {
				t.Errorf("Extract() error = %q, want it to disclose neither the root %q nor the "+
					"entry %q", err.Error(), root, tc.relPath)
			}
		})
	}
}
