// Tests for the one branch of internal/api's body reading that no response can
// distinguish: a second JSON document that decodes cleanly, which readBody
// reports as errTrailingContent rather than as a decoder error.
//
// Placement note: this file is `package api` rather than `package api_test`.
// Every refusal readBody produces is the same 400 on the wire, so from outside
// the package a body refused as trailing content and one refused by the decoder
// are indistinguishable — which is exactly the distinction the sentinel exists
// to make, since only one of the two is a body encoding/json would otherwise
// have accepted in silence. handlers_test.go asserts the wire behaviour, this
// file asserts which reason was recorded.
//
// The second document has to be one the decoder is happy to read into an empty
// struct: `{}` and `null` are the whole of that set, because readBody's probe
// has DisallowUnknownFields set, so any second document carrying a field is
// refused by the decoder itself and reported as itself. Without the sentinel,
// `{"positionSeconds":1}{}` would decode to a position of 1 and the second
// document would vanish.
//
// Scenarios:
//  1. a second document is refused, and reported as what it was — checks, per
//     body: whether readBody returned an error, whether it unwraps to
//     errTrailingContent, the value decoded from the first document, and that
//     nothing was written to the response writer
//
// Out of scope:
//   - The size limit, the unknown-field rule and the empty-body case. All three
//     are reachable through both body-taking operations and are asserted there,
//     in handlers_test.go's TestRequestBodyGuards.
//   - baseWriter, whose effect — net/http being told to stop reading a refused
//     body — is asserted through the oversized-body scenarios in the same file.
package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestReadBodyTrailingContent checks which reason a second document is refused
// with. See the file header for why this test is in-package.
func TestReadBodyTrailingContent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// body is what arrives on the wire.
		body string
		// wantErr is whether readBody must refuse it at all.
		wantErr bool
		// wantTrailing is whether the refusal must unwrap to errTrailingContent
		// rather than to whatever the decoder said.
		wantTrailing bool
		// wantFull is what the first document must have decoded to, so that a
		// refusal is shown to be about the second document rather than the first.
		wantFull bool
	}{
		{
			name:     "one document, which is the ordinary request",
			body:     `{"full":true}`,
			wantFull: true,
		},
		{
			// The case the sentinel exists for. An empty object decodes into the
			// probe without complaint, so nothing but this branch refuses it — and a
			// client that sent one meant something by it.
			name:         "a second document that is an empty object",
			body:         `{"full":true} {}`,
			wantErr:      true,
			wantTrailing: true,
			wantFull:     true,
		},
		{
			// The other value that decodes into an empty struct. JSON null is a
			// document rather than the absence of one, and it arrives here from a
			// client that serialised a nil value it did not mean to send.
			name:         "a second document that is null",
			body:         `{"full":true} null`,
			wantErr:      true,
			wantTrailing: true,
			wantFull:     true,
		},
		{
			// Reported as itself rather than as the sentinel, which is what puts the
			// decoder's own sentence — the field it did not know — into the log.
			name:     "a second document carrying fields, which the decoder refuses itself",
			body:     `{"full":true}{"full":false}`,
			wantErr:  true,
			wantFull: true,
		},
		{
			// Not a second document at all but a first one that stops short, and it
			// must not be mistaken for a clean end.
			name:    "a body that stops partway through its only document",
			body:    `{"full":`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether an error came back, whether it unwraps to
			// errTrailingContent, the decoded scanRequest.Full, and the status and
			// body of the response writer readBody was handed.
			t.Parallel()

			server, _ := testServer(t)
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/v1/admin/scan", strings.NewReader(tc.body))

			var body scanRequest
			err := server.readBody(rec, r, &body)

			switch {
			case tc.wantErr && err == nil:
				t.Fatalf("readBody(%q) = nil, want a refusal — a document the server would not "+
					"read must not be discarded in silence", tc.body)
			case !tc.wantErr && err != nil:
				t.Fatalf("readBody(%q) = %v, want it accepted", tc.body, err)
			}
			if got := errors.Is(err, errTrailingContent); got != tc.wantTrailing {
				t.Errorf("errors.Is(%v, errTrailingContent) = %t, want %t — a read that failed "+
					"partway is logged as what it was, and a clean second document as trailing "+
					"content", err, got, tc.wantTrailing)
			}
			if body.Full != tc.wantFull {
				t.Errorf("the first document decoded to Full = %t, want %t", body.Full, tc.wantFull)
			}

			// readBody writes nothing itself: the writer is taken only so that
			// http.MaxBytesReader can tell net/http to stop reading a refused body,
			// and answering the refusal belongs to the caller.
			if rec.Body.Len() != 0 || len(rec.Result().Header) != 0 {
				t.Errorf("readBody wrote %q with headers %v; the response to a refusal is the "+
					"caller's to write", rec.Body, rec.Result().Header)
			}
			if rec.Code != http.StatusOK {
				t.Errorf("readBody committed status %d; nothing may go out before the caller "+
					"decides what the refusal is", rec.Code)
			}
		})
	}
}
