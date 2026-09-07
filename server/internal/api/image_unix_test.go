//go:build unix

// Tests for the two states of a cached thumbnail that need a Unix filesystem to
// stage: a symbolic link standing where a frame should be, and a frame the
// server's own user cannot read.
//
// A separate, build-tagged file for roots_unix_test.go's reason: both cases are
// staged with a symlink or a mode bit, which Windows would need different setup
// for. Everything about getImage that needs neither lives in image_test.go,
// including the directory row that covers the same regular-file refusal these
// symlink rows do — this file is the half that could not be written portably,
// not a second opinion on the same staging.
//
// Package api_test, and the handler, the thumbnail-directory builder and the
// request helper all come from image_test.go and api_test.go.
//
// Scenarios:
//  10. a symbolic link standing where a cached frame should be is refused as
//     though nothing were there — checks, per link target: the status code, the
//     decoded Error.Code, and that none of the target's bytes reached the body
//  11. a cached frame the server cannot read is an internal error rather than a
//     refusal — checks: the status code, the decoded Error.Code, the absence of
//     the filesystem path from the body, and the log record's operation and
//     error attributes together with the absence of the path from it
//  12. a cache directory the server cannot search is an internal error — checks:
//     the status code, the decoded Error.Code, and the absence of the
//     filesystem path from both the body and the log record
//
// Out of scope:
//   - A named pipe under a frame's name, which the O_NONBLOCK flag on the open
//     exists for. It is refused by the same Lstat check the symlink rows below
//     exercise, one branch earlier than the flag matters, so a row for it would
//     re-assert scenario 9 while adding a mkfifo to the setup.
package api_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestGetImageRefusesSymlinkedFrame covers a link where a frame should be.
//
// os.Root refuses a path that resolves outside the directory it was opened on,
// but it follows a link whose target lands back inside — so the link pointing at
// a real frame in the same cache is the row that would pass on os.Root's
// guarantee alone, and it is the reason the handler Lstats before it opens.
// Both rows answer the ordinary 404, because what is standing under a matching
// name is not something an unauthenticated caller may learn from a status code.
func TestGetImageRefusesSymlinkedFrame(t *testing.T) {
	t.Parallel()

	// One real frame in the cache, which one of the links below points at: it is
	// what makes the two rows different cases rather than two spellings of
	// "the target does not exist".
	cached := library.NewID(library.PrefixImage)
	handler, dir := newImageEndpoint(t, nil, map[string][]byte{cached: fakeThumbnail})

	const planted = "a file the cache does not hold"
	outside := filepath.Join(dir, "..", "outside.jpg")
	if err := os.WriteFile(outside, []byte(planted), 0o600); err != nil {
		t.Fatalf("planting a file outside the thumbnail directory: %v", err)
	}

	tests := []struct {
		name string
		// id is the link's own name in the cache, without the extension.
		id string
		// target is what the link points at.
		target string
		// forbidden is the content that must not come back through the link.
		forbidden string
		why       string
	}{
		{
			name:      "a link to a frame the cache really holds",
			id:        "im_linkinside",
			target:    filepath.Join(dir, cached+thumbnailExtension),
			forbidden: string(fakeThumbnail),
			why: "os.Root admits this one — the target is inside the root it was opened on — so " +
				"the Lstat check is the only thing refusing it, and dropping that check would leave " +
				"one id serving another id's frame under its own ETag",
		},
		{
			name:      "a link out of the cache entirely",
			id:        "im_linkoutside",
			target:    outside,
			forbidden: planted,
			why: "the case os.Root refuses on its own. It is asserted anyway because the two " +
				"guarantees are separate and this is the one that would go unnoticed if the open " +
				"ever moved back to a joined path",
		},
	}

	for _, tc := range tests {
		if err := os.Symlink(tc.target, filepath.Join(dir, tc.id+".jpg")); err != nil {
			t.Fatalf("linking %s at %s: %v", tc.id, tc.target, err)
		}
	}

	// The answer every row has to match: a well-formed id naming nothing at all.
	reference := fetchImage(t, handler, library.NewID(library.PrefixImage), nil)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status code, the decoded Error.Code, the
			// body against the well-formed miss, and the absence of the link
			// target's bytes.
			t.Parallel()

			rec := fetchImage(t, handler, tc.id, nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET /api/v1/images/%s = %d, want %d (body: %s): %s",
					tc.id, rec.Code, http.StatusNotFound, rec.Body, tc.why)
			}

			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "not_found"; got != want {
				t.Errorf("Error.Code = %q, want %q", got, want)
			}
			if got, want := rec.Body.String(), reference.Body.String(); got != want {
				t.Errorf("the refusal is %s, want it identical to the answer a well-formed unknown "+
					"id gets, %s: %s", got, want, tc.why)
			}
			if strings.Contains(rec.Body.String(), tc.forbidden) {
				t.Fatalf("the response carries what the link pointed at: %s: %s", rec.Body, tc.why)
			}
		})
	}
}

// TestGetImageUnreadableFrame covers a cached frame whose mode the server's own
// user cannot read.
//
// It is the one way to reach the generic error branch on the open without
// racing the check before it, and it is a real state rather than a contrived
// one: the scanner writes each frame 0600, so a restore, an umask or a change of
// service user can leave the cache full of files this process may stat and not
// read. The answer is a 500 rather than the 404 the other refusals give, which
// is the correct division — the caller's id was right, and what failed is the
// server's own storage.
func TestGetImageUnreadableFrame(t *testing.T) {
	t.Parallel()

	// Root reads whatever it likes, so the staging below produces a readable
	// file instead and the scenario would assert nothing.
	if os.Geteuid() == 0 {
		t.Skip("running as root, which is not refused by a mode bit")
	}

	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))

	id := library.NewID(library.PrefixImage)
	dir := t.TempDir()
	frame := filepath.Join(dir, id+".jpg")
	if err := os.WriteFile(frame, fakeThumbnail, 0o000); err != nil {
		t.Fatalf("writing an unreadable cached frame: %v", err)
	}
	handler := newHandler(t, api.Options{Logger: logger, ThumbnailDir: dir})

	rec := fetchImage(t, handler, id, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET /api/v1/images/%s for an unreadable frame = %d, want %d (body: %s)",
			id, rec.Code, http.StatusInternalServerError, rec.Body)
	}

	var body gen.Error
	decodeJSON(t, rec, &body)
	if got, want := body.Code, "internal_error"; got != want {
		t.Errorf("Error.Code = %q, want %q", got, want)
	}
	if strings.Contains(rec.Body.String(), dir) {
		t.Errorf("the error body carries the thumbnail directory's path: %s", rec.Body)
	}
	// And none of the frame the open was refused: a 500 that fell back to
	// serving the bytes anyway would be a worse outcome than the failure.
	if bytes.Contains(rec.Body.Bytes(), fakeThumbnail) {
		t.Errorf("the error body carries the frame the server could not open: %s", rec.Body)
	}

	record := logged.String()
	for _, want := range []string{`"operation":"getImage"`, "permission denied"} {
		if !strings.Contains(record, want) {
			t.Errorf("the log record is %s, want it to contain %s", record, want)
		}
	}
	// withoutPath again: the errno says what went wrong, and the path it came
	// wrapped in would put the data directory's layout into the log.
	if strings.Contains(record, dir) {
		t.Errorf("the log record carries the thumbnail path: %s", record)
	}
	if strings.Contains(record, id) {
		t.Errorf("the log record carries the image id, which is this operation's whole "+
			"credential: %s", record)
	}
}

// TestGetImageUnsearchableDirectory covers a cache directory the process may
// read but not search.
//
// It is the one state that separates the two filesystem calls the handler makes
// before it opens anything: the directory itself opens, so os.OpenRoot succeeds
// and the missing-directory 404 above it does not apply, and the stat inside it
// is what fails. That is a deployment fault — a mode nothing in this server
// sets — so it answers 500 with the cause in the log rather than the 404 an
// absent directory gets, and the two must not be collapsed into each other:
// this one an operator has to fix, and the other one fixes itself on the first
// scan.
func TestGetImageUnsearchableDirectory(t *testing.T) {
	t.Parallel()

	// Root searches whatever it likes, so the mode below would refuse nothing.
	if os.Geteuid() == 0 {
		t.Skip("running as root, which is not refused by a mode bit")
	}

	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))

	id := library.NewID(library.PrefixImage)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, id+thumbnailExtension), fakeThumbnail, 0o600); err != nil {
		t.Fatalf("writing a cached frame: %v", err)
	}
	// Readable and not searchable: open(2) on the directory succeeds, and any
	// stat of a name inside it does not. Restored before the test ends, because
	// t.TempDir's own cleanup cannot remove what it cannot traverse.
	if err := os.Chmod(dir, 0o400); err != nil {
		t.Fatalf("making the thumbnail directory unsearchable: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Errorf("restoring the thumbnail directory's mode: %v", err)
		}
	})
	handler := newHandler(t, api.Options{Logger: logger, ThumbnailDir: dir})

	rec := fetchImage(t, handler, id, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET /api/v1/images/%s against an unsearchable cache = %d, want %d (body: %s)",
			id, rec.Code, http.StatusInternalServerError, rec.Body)
	}

	var body gen.Error
	decodeJSON(t, rec, &body)
	if got, want := body.Code, "internal_error"; got != want {
		t.Errorf("Error.Code = %q, want %q", got, want)
	}
	if strings.Contains(rec.Body.String(), dir) {
		t.Errorf("the error body carries the thumbnail directory's path: %s", rec.Body)
	}

	record := logged.String()
	for _, want := range []string{`"operation":"getImage"`, "permission denied"} {
		if !strings.Contains(record, want) {
			t.Errorf("the log record is %s, want it to contain %s", record, want)
		}
	}
	if strings.Contains(record, dir) {
		t.Errorf("the log record carries the thumbnail path: %s", record)
	}
}
