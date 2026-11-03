//go:build unix

// The CheckSubtitleSidecar scenarios that need a symbolic link or a file mode,
// kept apart from subtitle_sidecar_test.go because neither is portable (issue
// #606).
//
// Scenarios:
//  1. a symbolic link standing where the subtitle file was is refused —
//     checks: ErrNotRegularFile for a link to a readable file inside the root,
//     and that the error names no path
//  2. a file nobody may read is refused — checks: an error other than
//     ErrSidecarTooLarge for a mode-000 file, so the scanner can tell it from a
//     fact about the file's content
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestCheckSubtitleSidecarRefusesSymlink is scenario 1. See the file header.
func TestCheckSubtitleSidecarRefusesSymlink(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	target := writeSidecar(t, root, "echt.srt", []byte("1\n"))
	if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, "Film.srt")); err != nil {
		t.Fatalf("linking the subtitle file: %v", err)
	}

	_, _, err := media.CheckSubtitleSidecar(t.Context(), root, "Film.srt")

	if !errors.Is(err, media.ErrNotRegularFile) {
		t.Fatalf("CheckSubtitleSidecar() over a symbolic link = %v, want ErrNotRegularFile", err)
	}
	assertPathFree(t, err, root, "Film.srt")
}

// TestCheckSubtitleSidecarRefusesUnreadable is scenario 2. See the file header.
func TestCheckSubtitleSidecarRefusesUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root opens a mode-000 file, so it cannot be made unreadable")
	}

	root := t.TempDir()
	rel := writeSidecar(t, root, "Gesperrt.srt", []byte("1\n"))
	if err := os.Chmod(filepath.Join(root, rel), 0); err != nil {
		t.Fatalf("making the file unreadable: %v", err)
	}

	_, _, err := media.CheckSubtitleSidecar(t.Context(), root, rel)

	if err == nil || errors.Is(err, media.ErrSidecarTooLarge) {
		t.Fatalf("CheckSubtitleSidecar() of a mode-000 file = %v, want an error that is not "+
			"ErrSidecarTooLarge", err)
	}
	assertPathFree(t, err, root, rel)
}
