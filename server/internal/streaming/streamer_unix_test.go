//go:build unix

// Tests for what internal/streaming.Serve does when the file behind a token has
// become a named pipe.
//
// A separate file, and build-tagged, because staging one needs syscall.Mkfifo,
// which does not exist on Windows. The rest of the entries a stored path can
// resolve to — a directory, a symbolic link either side of the root, a path that
// climbs out of it — are staged with portable calls and live in streamer_test.go.
//
// A pipe is the one substitution that costs more than a refusal. open(2) on it
// waits for a writer; no context reaches openInRoot, the write deadline is not
// armed until Serve holds the descriptor, and the server sets no WriteTimeout by
// design — so a single request would hold a goroutine, a descriptor and an SMB
// handle until the process restarts. That is why every assertion below is made
// inside a bound: a regression here does not fail, it hangs.
//
// Package streaming_test: see streamer_test.go, which holds the index, the
// fixture builder and the request helper used below.
//
// Scenarios:
//  12. a named pipe in place of an indexed file is refused rather than served —
//     checks: that Serve returns ErrFileGone, that it wrote no bytes, that the
//     error text names no path, and that it returned at all inside the bound
//
// Out of scope:
//   - The race between the Lstat and the open, which internal/media covers with
//     a renaming goroutine. Both packages open through the same two steps, and
//     reproducing the window twice would buy one more scheduler-dependent test
//     rather than one more guarantee.
package streaming_test

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// serveBound is how long Serve is given to refuse a named pipe.
//
// It is refusing without touching the disk beyond two stats, so this is three
// orders of magnitude more than the work needs. The number is only there so that
// an open without O_NONBLOCK fails this test in a second rather than parking a
// goroutine until `go test` gives up on the whole package.
const serveBound = time.Second

// servedResponse is what one bounded Serve produced, carried back off the
// goroutine that ran it.
type servedResponse struct {
	// rec is the recorder Serve wrote to, or wrote nothing to.
	rec *httptest.ResponseRecorder
	// err is what Serve returned.
	err error
}

// TestServeNamedPipe covers a named pipe standing where an indexed file was.
// See scenario 12 in the file header.
func TestServeNamedPipe(t *testing.T) {
	// Attributes checked: that Serve returns ErrFileGone, that the response body
	// is empty, that the error text names neither the root nor the stored path,
	// and that the call returned inside serveBound.
	t.Parallel()

	// No writer is ever opened on this pipe, which is the case that matters: a
	// household emptying a folder over SMB cannot produce one, but anything with
	// write access to the share can, and open(2) with no writer is what waits.
	const relPath = "Ein Film (2019).mp4"
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, relPath), 0o644); err != nil {
		t.Fatalf("creating a named pipe below the library root: %v", err)
	}

	db := openIndex(t)
	stored := seedRoot(t, db, root)
	movie := indexMovie(t, db, stored, indexFile(t, db, stored, relPath, true, nil), "Ein Film")
	stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

	// Minted directly, because Issue stats the mount and would refuse this title
	// before signing anything. The scenario is about the token that was minted
	// while the file was still a file.
	token := mintToken(t, library.ItemMovie, movie.ID)

	responses := make(chan servedResponse, 1)
	go func() {
		rec, err := serve(t, stream, token, nil)
		responses <- servedResponse{rec: rec, err: err}
	}()

	select {
	case got := <-responses:
		if !errors.Is(got.err, streaming.ErrFileGone) {
			t.Fatalf("Serve() = %v, want ErrFileGone — a token whose file has become a pipe is "+
				"as dead as one whose file has gone", got.err)
		}
		if got.rec.Body.Len() != 0 {
			t.Errorf("Serve() wrote %d bytes, want none", got.rec.Body.Len())
		}
		// The error text reaches the add-on log, and the contract forbids
		// disclosing a fragment of the mount's layout in anything served or
		// recorded.
		if strings.Contains(got.err.Error(), relPath) || strings.Contains(got.err.Error(), root) {
			t.Errorf("Serve() = %v, want an error naming no path", got.err)
		}
	case <-time.After(serveBound):
		// Not recovered from on purpose: the goroutine above is parked in the
		// kernel with nothing to interrupt it, which is the whole point of the
		// failure.
		t.Fatalf("Serve() did not return within %s — an open(2) on a named pipe with no writer "+
			"holds the goroutine, the descriptor and the mount handle until the process restarts",
			serveBound)
	}
}
