//go:build unix

// Tests for openInRoot refusing a library root that is no longer the directory
// configured at its path.
//
// The walk checks the root once per scan (internal/scanner, #279), but Probe and
// Extract reopen it by name for every file, after that check has run, so a root
// swapped for a symbolic link mid-scan would have them probe and cache a frame of
// whatever stands at the same relative path wherever the link points. openInRoot
// therefore makes the same Lstat-and-SameFile check internal/streaming makes per
// request (#351).
//
// Package media, not media_test: openInRoot and sameDirectory are unexported.
//
// Scenarios:
//  1. a root replaced by a symbolic link to a directory holding a regular file at
//     the same relative path is refused — checks: openInRoot returns
//     ErrNotRegularFile and no file
//  2. a descriptor opened on one directory is not taken for another — checks:
//     sameDirectory reports false for an Lstat of one directory and a root opened
//     on a different one, and true when both describe the same directory
package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenInRootRefusesASymlinkedRoot is scenario 1. See the file header.
func TestOpenInRootRefusesASymlinkedRoot(t *testing.T) {
	t.Parallel()

	// One base for everything, because the root itself is renamed aside below and
	// a renamed TempDir would escape the test's own cleanup.
	base := t.TempDir()
	root := filepath.Join(base, "Filme")
	decoy := filepath.Join(base, "Anderswo")
	for _, dir := range []string{root, decoy} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("staging a directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Film.mp4"), []byte("film"), 0o644); err != nil {
			t.Fatalf("staging a film: %v", err)
		}
	}
	if err := os.Rename(root, filepath.Join(base, "Filme (vorher)")); err != nil {
		t.Fatalf("moving the configured root aside: %v", err)
	}
	if err := os.Symlink(decoy, root); err != nil {
		t.Fatalf("linking the configured root to the decoy: %v", err)
	}

	file, _, err := openInRoot(root, "Film.mp4")
	if file != nil {
		file.Close()
		t.Error("openInRoot() returned a file from behind a symlinked root, want none")
	}
	if !errors.Is(err, ErrNotRegularFile) {
		t.Errorf("openInRoot() with the root replaced by a symlink = %v, want ErrNotRegularFile", err)
	}
}

// TestSameDirectory is scenario 2. See the file header.
func TestSameDirectory(t *testing.T) {
	t.Parallel()

	checkedDir := t.TempDir()
	otherDir := t.TempDir()
	checked, err := os.Lstat(checkedDir)
	if err != nil {
		t.Fatalf("Lstat of the checked directory: %v", err)
	}

	tests := []struct {
		name   string
		opened string
		want   bool
	}{
		{name: "the directory that was checked", opened: checkedDir, want: true},
		{name: "a different directory", opened: otherDir, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := os.OpenRoot(tt.opened)
			if err != nil {
				t.Fatalf("opening the root: %v", err)
			}
			defer r.Close()

			if got := sameDirectory(checked, r); got != tt.want {
				t.Errorf("sameDirectory() = %t, want %t", got, tt.want)
			}
		})
	}
}
