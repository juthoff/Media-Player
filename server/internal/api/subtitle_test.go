// Tests for internal/api's getSubtitle operation, GET /api/v1/subtitles/{id},
// as it stands before #609 serves the file: a declared route behind the device
// token that answers the contract's NotImplemented response.
//
// Every scenario drives the real handler through httptest, the harness in
// api_test.go and a real, migrated SQLite index. Nothing is seeded: the stub
// answers the same whatever the index holds, and that it does not look is part
// of what is pinned.
//
// Scenarios — TestGetSubtitle:
//  1. a paired device is told the operation is not built yet — checks: the
//     status code, the Content-Type, Error.Code, the absence of
//     Access-Control-Allow-Origin even for a request carrying an Origin, and
//     that the requested id is not echoed
//  2. a request without a device token is refused — checks: the status code and
//     Error.Code
//  3. the request log names the route and never the id — checks: the logged
//     path, and the absence of the `sb_` id from every record
//
// Out of scope:
//   - Serving the WebVTT file, its ETag, Cache-Control and the 304. Those are
//     #609's, and replace the stub this file pins.
//   - The admin token on this route. auth_test.go asserts which credential each
//     route class accepts; this route is in the device class by the contract's
//     global requirement, which contract_test.go pins.
//   - Path redaction's spellings. middleware_test.go holds redactPath to every
//     encoded and dot-segment form; this file asserts the plain one end to end.
package api_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// subtitleTarget is a getSubtitle request for a WebVTT name in the shape
// library.SubtitleID mints. No file of that name exists, which the stub never
// gets as far as finding out.
const subtitleTarget = "/api/v1/subtitles/sb_dfx3hg2qk7mw"

// TestGetSubtitle checks the getSubtitle stub. See the file header for the
// scenario list.
func TestGetSubtitle(t *testing.T) {
	t.Parallel()

	t.Run("a paired device is told the operation is not built yet", func(t *testing.T) {
		// Attributes checked: the status code, the Content-Type, Error.Code, the
		// absence of Access-Control-Allow-Origin, and that the id is not echoed.
		t.Parallel()

		// The Origin is what a page on another host would send. getSubtitle is
		// same-origin by decision (ADR 0025): a web client fetches the file with
		// its token and hands <track> a Blob URL, so no response from this route
		// may grant another origin a read.
		handler, _ := newIndexedHandler(t)
		r := newRequest(handler, http.MethodGet, subtitleTarget, "", "")
		r.Header.Set("Origin", "http://elsewhere.example")
		rec := serve(handler, r)

		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("GET a subtitle with a device token = %d, want %d (body: %s)",
				rec.Code, http.StatusNotImplemented, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_implemented"; got != want {
			t.Errorf("Error.Code = %q, want %q — a client branches on the code to tell a server "+
				"that cannot serve subtitles yet from one that has none", got, want)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want none — the route is same-origin", got)
		}
		if strings.Contains(rec.Body.String(), "sb_dfx3hg2qk7mw") {
			t.Errorf("the 501 body echoes the requested id: %s", rec.Body)
		}
	})

	t.Run("a request without a device token is refused", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		// Unlike getImage, this route inherits the device token (ADR 0025), so
		// knowing a subtitle's id is not enough to read it.
		handler, _ := newIndexedHandler(t)

		rec := doAs(t, handler, http.MethodGet, subtitleTarget, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET a subtitle with no token = %d, want %d (body: %s)",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "unauthorized"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("the request log names the route and never the id", func(t *testing.T) {
		// Attributes checked: the logged path, and the absence of the id from the
		// whole log.
		t.Parallel()

		// A subtitle id names a file cut from the household's library by its
		// bytes. It is redacted from the request log as an image id is, so a log
		// line says getSubtitle was asked for and not what (ADR 0019).
		var logged bytes.Buffer
		handler := newHandler(t, api.Options{
			Logger: slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
		})

		do(t, handler, http.MethodGet, subtitleTarget)

		record := logged.String()
		if strings.Contains(record, "sb_dfx3hg2qk7mw") {
			t.Errorf("the request log contains the subtitle id: %s", record)
		}
		if !strings.Contains(record, `"path":"/api/v1/subtitles/{id}"`) {
			t.Errorf("the request log is %s, want the path recorded as the contract's own spelling "+
				"of the route", record)
		}
	})
}

// serve delivers an already-built request through a handler and returns the
// recorded response, for a scenario that has to set a header the harness's
// own helpers do not.
func serve(handler http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}
