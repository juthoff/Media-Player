// Tests for CheckSubtitleSidecar, the check a scan makes of a subtitle file
// beside a video — Casablanca.en.srt — before it records the file as one of the
// title's tracks (issue #606).
//
// Every scenario writes a real file under a t.TempDir() root, for the reason
// sidecar_test.go gives: what is under test is the locality check, the open
// beneath the root and the size cap together.
//
// Scenarios:
//  1. a subtitle file inside the root is examined and not read — checks: the
//     returned size and modification time against the file's own, for a file
//     in a subfolder, and that a file whose content is not subtitle text at all
//     passes, since nothing here parses it
//  2. a file past the size cap is refused — checks: ErrSidecarTooLarge for one
//     byte past the cap, and success for a file exactly at it
//  3. what is not a regular file inside the root is refused — checks:
//     ErrNotRegularFile for a directory, an error for a relative path with a
//     leading .. and for an absolute one, and an error for a missing file
//  4. a cancelled caller opens nothing — checks: ctx.Err() comes back
//  5. no error carries the path — checks: every error string from the
//     scenarios above against the root and the relative path
//
// Out of scope:
//   - A symbolic link standing where the file was, and a file nobody may read
//     — subtitle_sidecar_unix_test.go, because neither is portable.
//   - Which files are subtitle sidecars and which title each belongs to —
//     internal/scanner's own tests.
package media_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// subtitleSidecarCap restates the size cap CheckSubtitleSidecar applies, from
// outside the package, on sidecarCap's terms.
const subtitleSidecarCap = 8 << 20

// sizedFile writes a file of exactly size bytes at relPath under root, sparse
// where the filesystem allows, and returns the relative path.
func sizedFile(t *testing.T, root, relPath string, size int64) string {
	t.Helper()

	rel := writeSidecar(t, root, relPath, nil)
	if err := os.Truncate(filepath.Join(root, filepath.FromSlash(rel)), size); err != nil {
		t.Fatalf("sizing %q: %v", relPath, err)
	}
	return rel
}

// TestCheckSubtitleSidecar covers scenarios 1 to 5. See the file header.
func TestCheckSubtitleSidecar(t *testing.T) {
	t.Parallel()

	t.Run("a subtitle file inside the root is examined and not read", func(t *testing.T) {
		// Attributes checked: the returned size and modification time.
		t.Parallel()

		root := t.TempDir()
		rel := writeSidecar(t, root, "Klassiker/Casablanca.en.srt", []byte("\x00\xffnot a subtitle at all"))
		stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(rel)), stamp, stamp); err != nil {
			t.Fatalf("stamping the file: %v", err)
		}

		size, modTime, err := media.CheckSubtitleSidecar(t.Context(), root, rel)
		if err != nil {
			t.Fatalf("CheckSubtitleSidecar() = %v, want nil — nothing here parses the file, so its "+
				"content cannot make it fail", err)
		}
		if size != int64(len("\x00\xffnot a subtitle at all")) {
			t.Errorf("size = %d, want the file's length", size)
		}
		if !modTime.Equal(stamp) {
			t.Errorf("modTime = %v, want %v", modTime, stamp)
		}
	})

	t.Run("a file past the size cap is refused", func(t *testing.T) {
		// Attributes checked: the error for one byte past the cap, and the size
		// for a file exactly at it.
		t.Parallel()

		root := t.TempDir()
		atCap := sizedFile(t, root, "Groß.srt", subtitleSidecarCap)
		pastCap := sizedFile(t, root, "Zu groß.srt", subtitleSidecarCap+1)

		size, _, err := media.CheckSubtitleSidecar(t.Context(), root, atCap)
		if err != nil || size != subtitleSidecarCap {
			t.Errorf("CheckSubtitleSidecar() at the cap = %d, %v; want %d, nil", size, err, subtitleSidecarCap)
		}
		_, _, err = media.CheckSubtitleSidecar(t.Context(), root, pastCap)
		if !errors.Is(err, media.ErrSidecarTooLarge) {
			t.Errorf("CheckSubtitleSidecar() one byte past the cap = %v, want ErrSidecarTooLarge", err)
		}
		assertPathFree(t, err, root, pastCap)
	})

	t.Run("what is not a regular file inside the root is refused", func(t *testing.T) {
		// Attributes checked: the error for each path, and that none names it.
		t.Parallel()

		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "Ordner.srt"), 0o755); err != nil {
			t.Fatalf("creating the directory: %v", err)
		}
		outside := writeSidecar(t, t.TempDir(), "Draußen.srt", []byte("1\n"))

		_, _, err := media.CheckSubtitleSidecar(t.Context(), root, "Ordner.srt")
		if !errors.Is(err, media.ErrNotRegularFile) {
			t.Errorf("CheckSubtitleSidecar() of a directory = %v, want ErrNotRegularFile", err)
		}
		assertPathFree(t, err, root, "Ordner.srt")

		for _, rel := range []string{"../" + outside, "/etc/hosts", "Fehlt.srt"} {
			if _, _, err := media.CheckSubtitleSidecar(t.Context(), root, rel); err == nil {
				t.Errorf("CheckSubtitleSidecar(%q) = nil, want an error", rel)
			} else {
				assertPathFree(t, err, root, rel)
			}
		}
	})

	t.Run("a cancelled caller opens nothing", func(t *testing.T) {
		// Attributes checked: the error.
		t.Parallel()

		root := t.TempDir()
		rel := writeSidecar(t, root, "Casablanca.srt", []byte("1\n"))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if _, _, err := media.CheckSubtitleSidecar(ctx, root, rel); !errors.Is(err, context.Canceled) {
			t.Errorf("CheckSubtitleSidecar() with a cancelled context = %v, want context.Canceled", err)
		}
	})
}
