//go:build unix

// Tests for what internal/streaming.Serve does when the file behind a token is a
// regular file it is not allowed to open.
//
// A separate file, and build-tagged, because staging one needs a mode bit that
// only means this on a Unix filesystem: on Windows a chmod toggles the read-only
// attribute and does nothing to a read, so the same fixture there would open
// happily and assert nothing. The other entries a stored path can resolve to
// live in streamer_test.go, and the named pipe in streamer_unix_test.go.
//
// This is the one refusal that comes after the file has passed every check
// openInRoot makes about what it is. It is a regular file, it is inside the
// root, and it is still not served — and the answer has to be the same
// ErrFileGone as a file that is simply not there, because telling a caller
// holding a valid token that the file exists but is unreadable says something
// about the mount they have no business knowing. openInRoot states that in as
// many words: every failure is ErrFileGone, including a permission error.
//
// The index harness, the fixture builder and the request helper live in
// streamer_test.go.
//
// Scenarios:
//  1. a file the server may not open is refused as though it were not there —
//     checks: that Serve returns ErrFileGone, that the error is not something
//     more specific about permissions, that no bytes were written, and that the
//     error text names no path
//
// Out of scope:
//   - The same condition at issue time. statInRoot only stats, and a stat of a
//     file inside a readable directory succeeds whatever the file's own mode is,
//     so Issue hands out a URL and Serve is where it is refused. That is the
//     documented division: the check at issue time is advisory, and Serve
//     re-decides on the descriptor it opens.
package streaming_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// TestServeUnreadableFile covers a regular file inside its root that the server
// is not permitted to read. See the file header for the scenario list.
func TestServeUnreadableFile(t *testing.T) {
	// Attributes checked: that Serve returns ErrFileGone, that the error text
	// names neither the root nor the stored path, and that no bytes were written.
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("running as root, which is permitted to open a file whatever its mode says")
	}

	const relPath = "Ein Film (2019).mp4"
	p := seedPlayable(t, relPath, mediaBytes(64))

	// The mount is writable by anyone on the share, so a mode that was readable
	// when the scan indexed and probed the file need not still be by the time a
	// token for it is redeemed.
	onDisk := filepath.Join(p.root.Path, filepath.FromSlash(relPath))
	if err := os.Chmod(onDisk, 0); err != nil {
		t.Fatalf("taking the read permission off the film: %v", err)
	}
	// Restored so that the temporary directory can be removed at the end of the
	// test on platforms that need the file readable to unlink it.
	t.Cleanup(func() {
		if err := os.Chmod(onDisk, 0o644); err != nil {
			t.Errorf("restoring the film's mode: %v", err)
		}
	})

	rec, err := serve(t, p.stream, mintToken(t, library.ItemMovie, p.movie.ID), nil)
	if !errors.Is(err, streaming.ErrFileGone) {
		t.Fatalf("Serve() = %v, want ErrFileGone", err)
	}
	// Not the underlying permission error: what came back has to be this
	// package's own sentence, or the api package renders a 500 for a file the
	// contract says is a 404.
	if errors.Is(err, os.ErrPermission) {
		t.Errorf("Serve() = %v, want an error that does not disclose why the open failed", err)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
	}
	if strings.Contains(err.Error(), relPath) || strings.Contains(err.Error(), p.root.Path) {
		t.Errorf("Serve() = %v, want an error naming no path", err)
	}
}
