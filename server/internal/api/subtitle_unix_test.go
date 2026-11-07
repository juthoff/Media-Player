//go:build unix

// Tests for the states of a cached subtitle that need a Unix filesystem to
// stage: a symbolic link, a named pipe or a hard link standing where a WebVTT
// file should be.
//
// A separate, build-tagged file for image_unix_test.go's reason: every case
// here is staged with a link or a special file, which Windows would need
// different setup for. Package api_test; the endpoint builder, the request
// helpers (fetchSubtitle, serve) and the id minter come from subtitle_test.go.
//
// Scenarios, numbered on from subtitle_test.go's:
//  12. a symbolic link standing where a cached file should be is refused as
//     though nothing were there — checks, per link target: the status code,
//     Error.Code, the body against the well-formed miss, and that none of the
//     target's bytes reached the body
//  13. a named pipe standing where a cached file should be is refused rather
//     than waited on — checks: that the request returns at all within a bound,
//     the status code, and the body against the well-formed miss
//  14. a cached file with more than one hard link is refused as though nothing
//     were there, and says so in the log — checks: the status code, Error.Code,
//     the body against the well-formed miss, the absence of the linked bytes
//     from the body, a WARN record from getSubtitle naming the hard link, and
//     the absence of the id and the cache path from the log
//
// Out of scope:
//   - An unreadable file and an unsearchable cache directory. Both are the
//     generic error branch of the open path getSubtitle shares with getImage,
//     which image_unix_test.go stages for getImage. Should getSubtitle ever
//     stop sharing it, the branch either reaches is still the same 500 the
//     regular-file directory scenario in subtitle_test.go already pins.
//   - The unlink-and-relink race on the link count, which a request cannot
//     stage deterministically.
package api_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// TestGetSubtitleRefusesSymlinkedFile covers a link where a cached file should
// be.
//
// os.Root follows a link whose target lands back inside the directory it was
// opened on, so the link to a real file in the same cache is the row that
// would pass on os.Root's guarantee alone. Both rows answer the ordinary 404.
func TestGetSubtitleRefusesSymlinkedFile(t *testing.T) {
	t.Parallel()

	cached := mintedSubtitleID(t)
	handler, dir := newSubtitleEndpoint(t, nil, map[string][]byte{cached: fakeSubtitle})

	const planted = "a file the cache does not hold"
	outside := filepath.Join(filepath.Dir(dir), "outside.vtt")
	if err := os.WriteFile(outside, []byte(planted), 0o600); err != nil {
		t.Fatalf("planting a file outside the subtitle directory: %v", err)
	}

	tests := []struct {
		// name is the subtest name, describing where the link points.
		name string
		// id is the link's own name in the cache, without the extension.
		id string
		// target is what the link points at.
		target string
		// forbidden is the content that must not come back through the link.
		forbidden string
	}{
		{
			name:      "a link to a file the cache really holds",
			id:        mintedSubtitleID(t),
			target:    filepath.Join(dir, cached+subtitleExtension),
			forbidden: string(fakeSubtitle),
		},
		{
			name:      "a link out of the cache entirely",
			id:        mintedSubtitleID(t),
			target:    outside,
			forbidden: planted,
		},
	}
	for _, tc := range tests {
		if err := os.Symlink(tc.target, filepath.Join(dir, tc.id+subtitleExtension)); err != nil {
			t.Fatalf("linking %s at %s: %v", tc.id, tc.target, err)
		}
	}

	reference := fetchSubtitle(t, handler, mintedSubtitleID(t), nil)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status code, Error.Code, the body against
			// the well-formed miss, and the absence of the target's bytes.
			t.Parallel()

			rec := fetchSubtitle(t, handler, tc.id, nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET /api/v1/subtitles/%s naming a symlink = %d, want %d (body: %s)",
					tc.id, rec.Code, http.StatusNotFound, rec.Body)
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "not_found"; got != want {
				t.Errorf("Error.Code = %q, want %q", got, want)
			}
			if got, want := rec.Body.String(), reference.Body.String(); got != want {
				t.Errorf("the refusal is %s, want it identical to the answer a well-formed unknown "+
					"id gets, %s", got, want)
			}
			if strings.Contains(rec.Body.String(), tc.forbidden) {
				t.Fatalf("the response carries what the link pointed at: %s", rec.Body)
			}
		})
	}
}

// TestGetSubtitleRefusesNamedPipe covers a FIFO where a cached file should be.
//
// Opening a FIFO for reading blocks until a writer appears, and nothing in the
// middleware reaches into a blocked open(2) to interrupt it. A handler that
// opened before checking what it was opening would park the request forever,
// so the request runs on its own goroutine and the test gives up waiting after
// a bound rather than hanging the suite.
func TestGetSubtitleRefusesNamedPipe(t *testing.T) {
	t.Parallel()

	handler, dir := newSubtitleEndpoint(t, nil, nil)
	id := mintedSubtitleID(t)
	if err := syscall.Mkfifo(filepath.Join(dir, id+subtitleExtension), 0o600); err != nil {
		t.Fatalf("planting a named pipe where a cached subtitle belongs: %v", err)
	}
	reference := fetchSubtitle(t, handler, mintedSubtitleID(t), nil)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		// Built without t, so nothing here touches the test from a goroutine
		// that may outlive it if the handler never returns.
		r := newRequest(handler, http.MethodGet, "/api/v1/subtitles/"+id, "", "")
		done <- serve(handler, r)
	}()

	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("GET for a named pipe did not return within 5s; the handler is blocked opening it")
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/subtitles/%s naming a FIFO = %d, want %d (body: %s)",
			id, rec.Code, http.StatusNotFound, rec.Body)
	}
	if got, want := rec.Body.String(), reference.Body.String(); got != want {
		t.Errorf("the refusal is %s, want it identical to the answer a well-formed unknown id "+
			"gets, %s", got, want)
	}
}

// TestGetSubtitleRefusesHardLinkedFile covers a cached file whose inode has
// more than one name.
//
// A hard link is a regular file in every field a stat reads, so the symlink
// refusal does nothing against one. Someone able to write to the cache could
// link any file on the same device under a derivable name and have it served
// as WebVTT. The answer is the ordinary 404, with a WARN so an operator learns
// of a link count nothing in this server produces.
func TestGetSubtitleRefusesHardLinkedFile(t *testing.T) {
	t.Parallel()

	// A logger of this test's own: the buffer is not safe for the concurrent
	// writers a shared one across parallel tests would have.
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler, dir := newSubtitleEndpoint(t, logger, nil)

	// The outside file sits beside the cache, on the same device, since
	// os.Link fails with EXDEV across devices.
	const secret = "bytes of a file the cache never held"
	outside := filepath.Join(filepath.Dir(dir), "signing.key")
	if err := os.WriteFile(outside, []byte(secret), 0o600); err != nil {
		t.Fatalf("planting a file outside the subtitle directory: %v", err)
	}
	id := mintedSubtitleID(t)
	if err := os.Link(outside, filepath.Join(dir, id+subtitleExtension)); err != nil {
		t.Fatalf("hard-linking %s into the cache: %v", outside, err)
	}

	reference := fetchSubtitle(t, handler, mintedSubtitleID(t), nil)
	rec := fetchSubtitle(t, handler, id, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/subtitles/%s naming a hard-linked file = %d, want %d (body: %s)",
			id, rec.Code, http.StatusNotFound, rec.Body)
	}
	var body gen.Error
	decodeJSON(t, rec, &body)
	if got, want := body.Code, "not_found"; got != want {
		t.Errorf("Error.Code = %q, want %q", got, want)
	}
	if got, want := rec.Body.String(), reference.Body.String(); got != want {
		t.Errorf("the refusal is %s, want it identical to the answer a well-formed unknown id "+
			"gets, %s", got, want)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("the response carries the linked file's bytes: %s", rec.Body)
	}

	// The handler's own record rather than any WARN: the request log records
	// every 4xx at WARN too, the reference miss's included, so a level match
	// alone would pass with the handler's warning deleted.
	if !hasHardLinkWarning(t, logged.Bytes()) {
		t.Errorf("the log is %s, want a WARN record from getSubtitle about the hard link", logged.String())
	}
	record := logged.String()
	if strings.Contains(record, dir) {
		t.Errorf("the log carries the subtitle path: %s", record)
	}
	if strings.Contains(record, id) {
		t.Errorf("the log carries the subtitle id: %s", record)
	}
}

// hasHardLinkWarning reports whether log, one JSON record per line, holds a
// WARN record attributed to getSubtitle whose message or error mentions a hard
// link.
//
// Parsed rather than searched as a string, so that the level, the operation
// and the wording must all sit on the same record — three substrings spread
// over the request log's line and some other record would otherwise pass.
func hasHardLinkWarning(t *testing.T, log []byte) bool {
	t.Helper()

	lines := bufio.NewScanner(bytes.NewReader(log))
	for lines.Scan() {
		var record map[string]any
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil {
			t.Fatalf("a log line is not JSON: %q: %v", lines.Text(), err)
		}
		if record["level"] != "WARN" || record["operation"] != "getSubtitle" {
			continue
		}
		msg, _ := record["msg"].(string)
		cause, _ := record["error"].(string)
		if strings.Contains(msg+" "+cause, "hard link") {
			return true
		}
	}
	return false
}
