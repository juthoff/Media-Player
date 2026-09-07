// Tests for two refusals internal/api produces that no other scenario reaches:
// the scanner declining an unscoped empty root on its own account, and a body
// whose second document is one the decoder would otherwise have accepted.
//
// Both are last lines of defence. The transport refuses an unscoped
// allowEmptyRoot before the scanner is ever asked, and handlers_test.go asserts
// that; this file asserts what happens when the scanner refuses it anyway,
// which is what an operator would see if the two guards ever disagreed. The
// same file asserts that two documents in one body are refused, using a second
// document the decoder itself rejects; this one uses a second document the
// decoder accepts, which is the only case where dropping the guard would change
// what the server stored rather than only which error it named.
//
// Scenarios:
//  1. an empty root the scanner refuses is a bad request rather than a failure
//     — checks: the status code, the decoded Error.Code and Error.Details, that
//     the scanner was asked exactly once and with what, and that the scanner's
//     own sentence did not reach the body
//  2. a trailing empty document is refused on both body-taking operations —
//     checks: the status code and Error.Code on each, the position stored
//     afterwards, and the requests the scanner was handed
//
// Out of scope:
//   - The transport's own empty-root guard, the size limit, unknown fields and
//     the truncated body, all of which handlers_test.go covers.
//   - Which reason readBody recorded for the trailing document. The wire cannot
//     tell, which is why body_internal_test.go asserts it from inside.
package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// TestLastLineRefusals checks the two guards nothing else reaches. See the file
// header for the scenario list.
func TestLastLineRefusals(t *testing.T) {
	t.Parallel()

	t.Run("an empty root the scanner refuses is a bad request rather than a failure", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, the
		// number of requests the scanner was asked for and their AllowEmptyRoot and
		// LibraryIDs, and the absence of the scanner's own wording from the body.
		t.Parallel()

		// The request below names a root, so the transport's own guard admits it
		// and the scanner is genuinely reached. A scanner that refuses it anyway —
		// which the real one does whenever it resolves the named roots to none —
		// must produce the same 400 the transport would have, and not the 500 that
		// an unrecognised refusal would fall through to. An operator told the
		// server broke, when what happened is that it declined to empty their
		// library, would go looking in the wrong place.
		stub := &stubScanner{startErr: scanner.ErrUnscopedEmptyRoot}
		handler := newHandler(t, api.Options{Scanner: stub})

		rec := send(t, handler, http.MethodPost, "/api/v1/admin/scan",
			`{"libraryIds":["lb_x7a2"],"allowEmptyRoot":true}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST a scan the scanner refuses = %d, want %d (body: %s)",
				rec.Code, http.StatusBadRequest, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "invalid_request"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if body.Details == nil || *body.Details != "libraryIds" {
			t.Errorf("Error.Details = %v, want %q — the field at fault is the one the client can "+
				"change", body.Details, "libraryIds")
		}

		// The scanner having been asked is what separates this from the transport
		// guard handlers_test.go covers: the same answer, arrived at one layer
		// further in.
		asked := stub.asked()
		if len(asked) != 1 {
			t.Fatalf("the scanner was asked %d times, want once — this request passes the "+
				"transport's own guard", len(asked))
		}
		if !asked[0].AllowEmptyRoot || strings.Join(asked[0].LibraryIDs, ",") != "lb_x7a2" {
			t.Errorf("the scanner was handed %+v, want the named root with the flag set", asked[0])
		}

		// The sentinel's text names the scanner package and its own rule. It is an
		// internal sentence and the response carries the contract's instead.
		if strings.Contains(rec.Body.String(), "scanner:") {
			t.Errorf("the response quotes the scanner's own error: %s", rec.Body)
		}
	})

	t.Run("a trailing empty document is refused on both body-taking operations", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code on both operations,
		// the position stored afterwards, and the requests the scanner was handed.
		t.Parallel()

		// An empty second document is the one kind the decoder has no complaint
		// about: it carries no field the probe could call unknown, so without the
		// trailing-content guard the body below would be read as an ordinary write
		// of position 1 and the client's second document would disappear. What is
		// asserted is that nothing was stored, not merely that something was
		// refused.
		handler, movieID := newProgressEndpoint(t)
		assertRefusedBody(t, send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID,
			`{"positionSeconds":1}{}`), "PUT a position followed by an empty document")
		if position := storedPosition(t, handler, movieID); position != nil {
			t.Errorf("a body with a trailing document stored %v; a client that sent two "+
				"documents has a bug, and acting on the first would hide it", position)
		}

		// The same shape against the operation whose body is optional, where the
		// alternative reading is worse: a first document nobody may act on becoming
		// a scan of every root.
		scanHandler, stub := newScanEndpoint(t)
		assertRefusedBody(t, send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan",
			`{"full":true} null`), "POST a scan request followed by a null document")
		if asked := stub.asked(); len(asked) != 0 {
			t.Errorf("the scanner was asked for %+v; a body carrying two documents names no one "+
				"scan to run", asked)
		}
	})
}
