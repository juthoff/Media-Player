// Tests for the branches of internal/api's body reading that no response can
// distinguish: a second JSON document that decodes cleanly, which readBody
// reports as errTrailingContent rather than as a decoder error, and a body
// refused for its declared type, which it reports as errNotJSON.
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
// The same holds for a body that is not declared as JSON: on the wire it is the
// same 400, and only errNotJSON says that the refusal was about the declared type
// rather than about the document, which may have been a perfectly good one.
//
// Scenarios:
//  1. a second document is refused, and reported as what it was — checks, per
//     body: whether readBody returned an error, whether it unwraps to
//     errTrailingContent, the value decoded from the first document, and that
//     nothing was written to the response writer
//  2. a body is read only when it is declared as JSON, and an empty one is no
//     body under any type — checks, per body and Content-Type: the error
//     returned (errNotJSON, io.EOF or none), the target's LibraryIDs, Full and
//     AllowEmptyRoot against what it held before the call, and that nothing was
//     written to the response writer
//  3. the hand-written body types carry exactly the contract's names, none of
//     which fold together — checks, per type: each field's json tag name in
//     field order, and every pair of them under strings.EqualFold
//
// Out of scope:
//   - The size limit, the unknown-field rule and the empty-body case. All three
//     are reachable through both body-taking operations and are asserted there,
//     in handlers_test.go's TestRequestBodyGuards; scenario 2 touches an empty
//     body only as the case the type check must leave alone.
//   - baseWriter, whose effect — net/http being told to stop reading a refused
//     body — is asserted through the oversized-body scenarios in the same file.
package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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
			r.Header.Set("Content-Type", "application/json")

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

// TestReadBodyContentType checks that readBody reads a body only when it is
// declared as JSON, and that a body with nothing in it is no body whatever it is
// declared as. See the file header for why this test is in-package.
func TestReadBodyContentType(t *testing.T) {
	t.Parallel()

	// sent is an ordinary scan request, and every field it sets differs from
	// seeded below, so a target that was decoded into is told apart from one that
	// was left alone on every field rather than on one.
	const sent = `{"libraryIds":["lb_sent"],"full":true,"allowEmptyRoot":true}`

	tests := []struct {
		name string
		// contentType is the Content-Type header sent; empty sends none.
		contentType string
		// body is what arrives on the wire.
		body string
		// wantErr is the error readBody must return, nil where it must accept.
		wantErr error
	}{
		{
			// The reported bug: a browser's fetch with a string body and no explicit
			// type declares this, and the body was read as JSON anyway.
			name:        "a JSON body declared as text",
			contentType: "text/plain;charset=UTF-8",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			name:    "a JSON body with no declared type at all",
			body:    sent,
			wantErr: errNotJSON,
		},
		{
			// A form post is the request a page on another origin can send without
			// asking first, which is the reason the type is checked at all.
			name:        "a JSON body declared as a form",
			contentType: "application/x-www-form-urlencoded",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			name:        "a JSON body declared as multipart",
			contentType: "multipart/form-data; boundary=x",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			// A structured-syntax suffix is a different media type that happens to be
			// JSON underneath, and this API declares exactly one.
			name:        "a JSON body under a +json suffix",
			contentType: "application/vnd.api+json",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			// mime.ParseMediaType still hands back application/json alongside the
			// error for this one, so only a check that honours the error refuses it.
			name:        "a JSON type whose parameters do not parse",
			contentType: "application/json; charset",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			name:        "a type with nothing after its slash",
			contentType: "application/",
			body:        sent,
			wantErr:     errNotJSON,
		},
		{
			// Refused for its type before the decoder could call it a syntax error,
			// so the log says what was actually wrong first.
			name:        "a form-encoded body declared as a form",
			contentType: "application/x-www-form-urlencoded",
			body:        `deviceName=Kitchen+tablet`,
			wantErr:     errNotJSON,
		},
		{
			// Leading whitespace is not content, but what follows it is.
			name:        "a JSON body behind leading whitespace, declared as text",
			contentType: "text/plain",
			body:        " \t\r\n" + sent,
			wantErr:     errNotJSON,
		},
		{
			// A form feed is whitespace to Go but not to JSON, so it is content.
			name:    "a form feed with no declared type",
			body:    "\f",
			wantErr: errNotJSON,
		},
		{
			name:        "a JSON body declared as JSON",
			contentType: "application/json",
			body:        sent,
		},
		{
			// A media type is case-insensitive and may carry parameters.
			name:        "a JSON body declared as JSON in another case, with a charset",
			contentType: "Application/JSON; charset=utf-8",
			body:        sent,
		},
		{
			// The bodiless startScan: a client that sends nothing declares nothing.
			name:    "an empty body with no declared type",
			wantErr: io.EOF,
		},
		{
			name:        "an empty body declared as text",
			contentType: "text/plain",
			wantErr:     io.EOF,
		},
		{
			name:        "an empty body declared as JSON",
			contentType: "application/json",
			wantErr:     io.EOF,
		},
		{
			name:    "a body of JSON whitespace with no declared type",
			body:    " \t\r\n",
			wantErr: io.EOF,
		},
		{
			name:        "a body of JSON whitespace declared as text",
			contentType: "text/plain;charset=UTF-8",
			body:        " \t\r\n",
			wantErr:     io.EOF,
		},
		{
			name:        "a body of JSON whitespace declared as JSON",
			contentType: "application/json",
			body:        " \t\r\n",
			wantErr:     io.EOF,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned error against tc.wantErr, the
			// target's LibraryIDs, Full and AllowEmptyRoot, and the status and body
			// of the response writer readBody was handed.
			t.Parallel()

			server, _ := testServer(t)
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/v1/admin/scan", strings.NewReader(tc.body))
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}

			seeded := scanRequest{LibraryIDs: []string{"lb_seeded"}}
			body := seeded
			body.LibraryIDs = slices.Clone(seeded.LibraryIDs)
			err := server.readBody(rec, r, &body)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("readBody(%q as %q) = %v, want it accepted", tc.body, tc.contentType, err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Fatalf("readBody(%q as %q) = %v, want an error that unwraps to %v",
					tc.body, tc.contentType, err, tc.wantErr)
			}

			if tc.wantErr == nil {
				if !slices.Equal(body.LibraryIDs, []string{"lb_sent"}) || !body.Full || !body.AllowEmptyRoot {
					t.Errorf("an accepted body decoded to %+v, want what was sent: %s", body, sent)
				}
			} else if !slices.Equal(body.LibraryIDs, seeded.LibraryIDs) ||
				body.Full != seeded.Full || body.AllowEmptyRoot != seeded.AllowEmptyRoot {
				// The type is checked before decoding, so a refused body has no
				// chance to have filled in half of what a caller then acts on.
				t.Errorf("a refused body left the target as %+v, want it untouched at %+v",
					body, seeded)
			}

			if rec.Body.Len() != 0 || len(rec.Result().Header) != 0 || rec.Code != http.StatusOK {
				t.Errorf("readBody wrote status %d, %q with headers %v; the response to a refusal "+
					"is the caller's to write", rec.Code, rec.Body, rec.Result().Header)
			}
		})
	}
}

// TestHandWrittenBodyNames checks the JSON names of the request bodies this
// package declares itself rather than taking from gen. It is in-package because
// both types are unexported.
func TestHandWrittenBodyNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// body is a value of the hand-written type readBody decodes into.
		body any
		// want is the contract's property set for that body, in declaration order.
		want []string
	}{
		{name: "scanRequest", body: scanRequest{}, want: []string{"libraryIds", "full", "allowEmptyRoot"}},
		{name: "progressUpdate", body: progressUpdate{}, want: []string{"positionSeconds", "completed", "writtenAt"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: each field's json tag name, in field order, and
			// every pair of them under case folding.
			t.Parallel()

			// The contract test pins the schema's property names and that none fold
			// together, but these two types restate those names by hand in their
			// tags. readBody binds a name in any case (#99), so a tag that drifted
			// from the contract, or two that folded together, would change what a
			// body binds without the contract saying so.
			typ := reflect.TypeOf(tc.body)
			var names []string
			for field := range typ.Fields() {
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				names = append(names, name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("%s's json names are %v, want exactly the contract's %v", tc.name, names, tc.want)
			}
			for i, name := range names {
				for _, other := range names[i+1:] {
					if strings.EqualFold(name, other) {
						t.Errorf("%s tags both %q and %q, which the decoder cannot tell apart",
							tc.name, name, other)
					}
				}
			}
		})
	}
}
