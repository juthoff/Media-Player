//go:build unix

// The one ReadSidecar scenario that needs a symbolic link, kept apart from
// sidecar_test.go because creating one is not portable (issue #583).
//
// Scenarios:
//  1. a symbolic link standing where the sidecar was is refused — checks:
//     ErrNotRegularFile for a link to a readable file inside the root, so a
//     link planted on the share cannot have the scanner read text from
//     anywhere the link points, and that the error names no path
//
// Out of scope:
//   - A link in an intermediate component — openInRoot's own tests
//     (open_unix_test.go) prove os.Root refuses those, and ReadSidecar opens
//     through nothing else.
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestReadSidecarRefusesSymlink is scenario 1. See the file header.
func TestReadSidecarRefusesSymlink(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	target := writeSidecar(t, root, "echt.nfo", []byte(`<movie><plot>Ein Satz.</plot></movie>`))
	if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, "Film.nfo")); err != nil {
		t.Fatalf("linking the sidecar: %v", err)
	}

	got, err := media.ReadSidecar(t.Context(), root, "Film.nfo")

	if !errors.Is(err, media.ErrNotRegularFile) {
		t.Fatalf("ReadSidecar() over a symbolic link = %+v, %v; want ErrNotRegularFile", got, err)
	}
	assertPathFree(t, err, root, "Film.nfo")
}
