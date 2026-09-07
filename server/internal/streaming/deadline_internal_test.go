// Tests for the two methods deadlineWriter carries so that wrapping a response
// takes nothing away from it: Unwrap and Flush.
//
// Placement note: this is `package streaming` rather than `package
// streaming_test`, which every other test file in this package is, and the
// reason is that neither method is reachable from outside. A deadlineWriter is
// built inside Serve and handed to http.ServeContent, which neither unwraps its
// writer nor flushes it — so driving Serve, which is how deadline_test.go
// reaches everything else about this type, cannot reach these two at all. They
// exist for the layer above and below net/http rather than for the copy in the
// middle: Unwrap is what lets http.ResponseController resolve an interface this
// wrapper does not implement, and Flush is what stops the wrapper hiding a
// Flusher that the wrapped writer does implement. Both are one-line methods
// whose whole content is a promise to something else, and the only honest way to
// check a promise like that is to make the something else keep it — which is why
// scenario 1 goes through a real http.ResponseController rather than comparing
// pointers alone.
//
// Scenarios:
//  1. an http.ResponseController reaches the connection through the wrapper —
//     checks: what Unwrap returns against the writer that was wrapped, the error
//     SetWriteDeadline answered with, and the deadline the wrapped writer
//     recorded
//  2. a flush reaches a writer that supports one — checks:
//     httptest.ResponseRecorder.Flushed
//  3. a flush against a writer that supports none is a no-op — checks: that the
//     call returns, and that the wrapped writer saw no write and no header
//
// Out of scope:
//   - Arming, and what a client gets out of a stream the deadline bounds, which
//     deadline_test.go covers through Serve.
//   - The chunked copy, the shape it hands each chunk down in and the fallback
//     through Write, which readfrom_internal_test.go covers from inside this
//     package — none of it is observable in a response, which is why it is
//     asserted there rather than through Serve. connWriter is shared with that
//     file, which writes through it to count the deadlines a fallback copy arms.
package streaming

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// connWriter is a response writer that can take a write deadline, which is what
// a real net/http connection is and what an http.ResponseController is looking
// for as it unwraps.
type connWriter struct {
	// header is the response header map, so the type is a complete
	// http.ResponseWriter.
	header http.Header
	// body is everything written through it.
	body bytes.Buffer
	// code is the status it was given, zero until WriteHeader is called.
	code int
	// deadline is the last deadline armed on it.
	deadline time.Time
	// armed counts the deadlines set, so a scenario can tell one from none.
	armed int
	// writes counts the calls to Write, which readfrom_internal_test.go puts
	// against armed: the fallback copy has to re-arm the deadline once per write
	// rather than once for the whole film.
	writes int
}

// Header returns the response header map.
func (w *connWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

// Write counts the call and appends to the recorded body.
func (w *connWriter) Write(b []byte) (int, error) {
	w.writes++
	return w.body.Write(b)
}

// WriteHeader records the status.
func (w *connWriter) WriteHeader(code int) { w.code = code }

// SetWriteDeadline records the deadline, the way the connection under a real
// response does.
func (w *connWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	w.armed++
	return nil
}

// TestDeadlineWriterPassthrough checks that wrapping a response writer takes
// nothing away from it. See the file header for the scenario list.
func TestDeadlineWriterPassthrough(t *testing.T) {
	t.Parallel()

	t.Run("an http.ResponseController reaches the connection through the wrapper", func(t *testing.T) {
		// Attributes checked: Unwrap's return against the wrapped writer, the error
		// from SetWriteDeadline, and connWriter.deadline.
		t.Parallel()

		// Without Unwrap, a controller built over this wrapper falls through to
		// ErrNotSupported and the bound this whole file exists for is silently gone
		// — which is exactly the failure arm reports and Serve logs, one layer up.
		conn := &connWriter{}
		dw := newDeadlineWriter(conn, time.Minute)

		if got := dw.Unwrap(); got != http.ResponseWriter(conn) {
			t.Errorf("Unwrap() = %#v, want the writer that was wrapped", got)
		}

		want := time.Now().Add(time.Hour)
		if err := http.NewResponseController(dw).SetWriteDeadline(want); err != nil {
			t.Fatalf("SetWriteDeadline() through the wrapper = %v, want nil", err)
		}
		if w := conn.armed; w != 1 {
			t.Errorf("the connection was armed %d times, want 1", w)
		}
		if !conn.deadline.Equal(want) {
			t.Errorf("the connection recorded %s, want %s", conn.deadline, want)
		}
	})

	t.Run("a flush reaches a writer that supports one", func(t *testing.T) {
		// Attributes checked: httptest.ResponseRecorder.Flushed.
		t.Parallel()

		rec := httptest.NewRecorder()
		newDeadlineWriter(rec, time.Minute).Flush()

		if !rec.Flushed {
			t.Error("Flush() did not reach the wrapped writer: a wrapper that swallows a flush " +
				"turns a streamed response into a buffered one")
		}
	})

	t.Run("a flush against a writer that supports none is a no-op", func(t *testing.T) {
		// Attributes checked: that the call returns, and that the wrapped writer
		// recorded no body and no status.
		t.Parallel()

		// A wrapper that panicked here would take down the goroutine serving the
		// film rather than the flush, and net/http calls Flush on a writer it has
		// only ever seen as an http.Flusher.
		conn := &connWriter{}
		newDeadlineWriter(conn, time.Minute).Flush()

		if conn.body.Len() != 0 || conn.code != 0 {
			t.Errorf("Flush() wrote %d bytes and status %d to a writer that cannot flush, want neither",
				conn.body.Len(), conn.code)
		}
	})
}
