// Tests for the rolling write deadline internal/streaming.Serve puts under a
// stream, and for the chunked copy that re-arms it.
//
// Package streaming_test, driving Serve rather than the unexported
// deadlineWriter, because the writer is only ever built inside Serve and the
// thing worth proving is what a client sees: a film copied down in bounded
// pieces with a fresh deadline in front of each, and a stream still served when
// no deadline can be set at all. The seam every scenario needs is the one
// argument Serve already takes — the ResponseWriter — so nothing is stubbed
// beyond the connection itself.
//
// httptest's own recorder is the reason these scenarios need a writer of their
// own. It answers neither SetWriteDeadline nor ReaderFrom, so under it the
// deadline is absorbed as unsupported and the copy falls back to a plain
// io.Copy: the two paths that carry the whole point of deadline.go are exactly
// the two it cannot reach. wireWriter answers both, the way a real
// *net.TCPConn-backed response does, and records what it was asked.
//
// The index harness, the fixture builder and the token helpers live in
// streamer_test.go and token_test.go.
//
// Scenarios:
//  1. a whole-file copy reaches the wire in bounded chunks — checks: the length
//     of every ReadFrom the connection saw, the number of write deadlines armed,
//     the status code, Content-Length and the body against the file on disk
//  2. a range shorter than one chunk is copied in one — checks: the chunk
//     lengths, the status code, Content-Range and the body
//  3. a file truncated mid-copy ends the copy short rather than looping —
//     checks: what Serve returned, the chunk lengths, Content-Length and the
//     number of bytes that reached the wire
//  4. a client that goes away mid-copy stops the copy — checks: what Serve
//     returned, the number of chunks attempted, and the bytes that did reach the
//     wire
//  5. a writer that refuses a deadline is warned about once and served anyway —
//     checks: the number of log records, the record's level, message and error,
//     the number of SetWriteDeadline attempts, the status code and the body
//  6. a writer that cannot take a deadline at all is asked once and not again —
//     checks: the number of SetWriteDeadline attempts, that nothing was logged,
//     the status code and the body
//  7. the deadline armed is the idle timeout the Streamer was built with —
//     checks, per configured timeout: every armed deadline against the interval
//     either side of the call
//
// Out of scope:
//   - Whether the kernel honours the deadline. sendfile taking a descriptor's
//     write deadline is net's guarantee, not this package's, and reproducing it
//     needs a socket that stops reading rather than a unit test.
//   - deadlineWriter.Unwrap and deadlineWriter.Flush, which nothing in the copy
//     path calls: http.ServeContent neither unwraps its writer nor flushes it.
//     They are covered from inside the package in deadline_internal_test.go.
//   - The shape each chunk is handed down in. A LimitedReader wrapping a second
//     LimitedReader makes net.sendFile decline and copy the whole film through
//     userspace, and produces exactly the responses asserted below while doing
//     it — so it is asserted from inside the package, in
//     readfrom_internal_test.go, where the reader itself can be inspected.
//   - The fallback copy through Write, which every other test file in this
//     package already takes incidentally — httptest's recorder is not an
//     io.ReaderFrom — and which readfrom_internal_test.go asserts on directly.
package streaming_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// wireChunk is how much deadline.go hands to one copy before re-arming the
// deadline.
//
// Restated here rather than borrowed, for the reason token_test.go restates the
// wire format: two copies that agree because they are one copy prove nothing.
// The size is a judgement about how soon a stalled transfer is noticed, so
// changing it should be a deliberate act on both sides.
const wireChunk = 4 << 20

// streamFileSize is how big the film every chunking scenario is served from is.
//
// One chunk and a half, which is the smallest size that proves three things at
// once: that a full chunk is handed down whole, that the remainder is trimmed to
// what is left rather than overrun, and that the loop then stops instead of
// asking for a chunk beyond the end.
const streamFileSize = wireChunk + wireChunk/2

// errDeadlineRefused is what a connection that cannot take a deadline for some
// reason other than not supporting them answers with.
//
// Not http.ErrNotSupported, which is the one failure deadline.go absorbs: this
// is the other one, a wrapper somewhere below with no Unwrap method, which would
// silently take the bound off every stream on the server.
var errDeadlineRefused = errors.New("the connection would not take a deadline")

// errClientGone is what a write answers with once the player has closed the tab.
var errClientGone = errors.New("the client stopped reading")

// wireWriter stands in for the connection a real stream is written to.
//
// It answers the two interfaces httptest's recorder does not — SetWriteDeadline,
// which is what http.ResponseController reaches for, and ReaderFrom, which is
// what net.sendFile is reached through — and records every call, because what
// the connection was asked for is the whole subject of this file. Everything
// else is the recorder's, so a scenario still reads the status, the headers and
// the body the ordinary way.
//
// One goroutine serves one response, so nothing here is guarded.
type wireWriter struct {
	// ResponseRecorder answers everything below the two methods this adds.
	*httptest.ResponseRecorder
	// deadlineErr is what SetWriteDeadline answers. Nil is a connection that
	// takes the deadline.
	deadlineErr error
	// deadlines is every deadline armed, in the order they were armed.
	deadlines []time.Time
	// chunks is how many bytes each ReadFrom copied, in order. A refused chunk
	// records a zero, so the length is the number of copies attempted.
	chunks []int64
	// hook runs before the nth chunk is copied, with n counting from one. It is
	// how a scenario makes the world change mid-transfer: returning an error is
	// the client going away, and changing the file underneath is a truncation.
	hook func(chunk int) error
}

// SetWriteDeadline records the deadline and answers whatever the scenario
// configured.
func (w *wireWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return w.deadlineErr
}

// ReadFrom copies one chunk, standing in for the kernel-level copy a real
// connection performs.
func (w *wireWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.hook != nil {
		if err := w.hook(len(w.chunks) + 1); err != nil {
			w.chunks = append(w.chunks, 0)
			return 0, err
		}
	}
	n, err := io.Copy(w.ResponseRecorder, src)
	w.chunks = append(w.chunks, n)
	return n, err
}

// serveToWire drives one GET at a streamer, writing to w rather than to a bare
// recorder.
//
// The request carries the test's own context, matching serve in streamer_test.go
// and for the same reason.
func serveToWire(t *testing.T, stream *streaming.Streamer, w *wireWriter, token string, header http.Header) error {
	t.Helper()

	r := httptest.NewRequest(http.MethodGet, "/stream/"+token, nil).WithContext(t.Context())
	for name, values := range header {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	return stream.Serve(w, r, token)
}

// newWire returns a wireWriter over a fresh recorder.
func newWire() *wireWriter {
	return &wireWriter{ResponseRecorder: httptest.NewRecorder()}
}

// TestStreamDeadline checks how a stream is copied down and what bounds it. See
// the file header for the scenario list.
func TestStreamDeadline(t *testing.T) {
	t.Parallel()

	t.Run("a whole-file copy reaches the wire in bounded chunks", func(t *testing.T) {
		// Attributes checked: the length of every ReadFrom, the number of armed
		// deadlines, the status code, Content-Length and the body.
		t.Parallel()

		// The bound exists for exactly this phase. Forwarding ServeContent's single
		// io.CopyN whole would arm the deadline once for the entire film, so a
		// client that stopped reading after the first packet would hold the
		// goroutine, the descriptor and the SMB handle behind it for as long as the
		// process lived.
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		w := newWire()
		if err := serveToWire(t, p.stream, w, p.token(t), nil); err != nil {
			t.Fatalf("Serve() = %v, want the film", err)
		}

		want := []int64{wireChunk, streamFileSize - wireChunk}
		if !slices.Equal(w.chunks, want) {
			t.Errorf("the connection was handed chunks of %v bytes, want %v", w.chunks, want)
		}
		// One in Serve, before anything is written, and one before each chunk.
		if len(w.deadlines) != len(want)+1 {
			t.Errorf("%d write deadlines were armed, want %d: one up front and one per chunk",
				len(w.deadlines), len(want)+1)
		}
		if w.Code != http.StatusOK {
			t.Errorf("Serve() answered %d, want %d", w.Code, http.StatusOK)
		}
		if got := w.Header().Get("Content-Length"); got != strconv.Itoa(streamFileSize) {
			t.Errorf("Content-Length = %q, want %q", got, strconv.Itoa(streamFileSize))
		}
		// Compared by length and by a hash-free spot check rather than byte for
		// byte, because a mismatched multi-megabyte diff is unreadable and the
		// chunk boundary is the only place this copy could go wrong.
		if w.Body.Len() != streamFileSize {
			t.Fatalf("Serve() wrote %d bytes, want the %d on disk", w.Body.Len(), streamFileSize)
		}
		body := w.Body.Bytes()
		for _, at := range []int{0, wireChunk - 1, wireChunk, streamFileSize - 1} {
			if body[at] != p.content[at] {
				t.Errorf("byte %d on the wire is %d, want %d: the chunks were reassembled wrong",
					at, body[at], p.content[at])
			}
		}
	})

	t.Run("a range shorter than one chunk is copied in one", func(t *testing.T) {
		// Attributes checked: the chunk lengths, the status code, Content-Range and
		// the body.
		t.Parallel()

		// The ordinary seek: a player asks for a kilobyte in the middle of a film,
		// and the chunking must not turn that into anything but one copy.
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		w := newWire()
		header := http.Header{"Range": []string{"bytes=1048576-1049575"}}
		if err := serveToWire(t, p.stream, w, p.token(t), header); err != nil {
			t.Fatalf("Serve() = %v, want the range", err)
		}

		if want := []int64{1000}; !slices.Equal(w.chunks, want) {
			t.Errorf("the connection was handed chunks of %v bytes, want %v", w.chunks, want)
		}
		if w.Code != http.StatusPartialContent {
			t.Errorf("Serve() answered %d, want %d", w.Code, http.StatusPartialContent)
		}
		wantRange := "bytes 1048576-1049575/" + strconv.Itoa(streamFileSize)
		if got := w.Header().Get("Content-Range"); got != wantRange {
			t.Errorf("Content-Range = %q, want %q", got, wantRange)
		}
		if got, want := w.Body.Bytes(), p.content[1048576:1049576]; string(got) != string(want) {
			t.Errorf("Serve() wrote %d bytes, want the 1000 at offset 1048576", len(got))
		}
	})

	t.Run("a file truncated mid-copy ends the copy short rather than looping", func(t *testing.T) {
		// Attributes checked: what Serve returned, the chunk lengths,
		// Content-Length and the number of bytes on the wire.
		t.Parallel()

		// The mount is writable by anyone on the share, so a film can lose its tail
		// between the stat that sized the response and the copy that fills it.
		// Serve says so in as many words: the short body is what nothing can
		// prevent. What is asserted here is that the loop notices and stops, rather
		// than asking for a chunk that will never arrive.
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		onDisk := filepath.Join(p.root.Path, filepath.FromSlash(p.relPath))

		w := newWire()
		w.hook = func(chunk int) error {
			if chunk == 2 {
				if err := os.Truncate(onDisk, wireChunk); err != nil {
					t.Errorf("truncating the film between chunks: %v", err)
				}
			}
			return nil
		}
		if err := serveToWire(t, p.stream, w, p.token(t), nil); err != nil {
			t.Fatalf("Serve() = %v, want nil: ServeContent discards its own copy error", err)
		}

		// A second chunk was still asked for — the loop cannot know the file has
		// shrunk until it reads nothing — and the zero it returned is what ends it.
		if want := []int64{wireChunk, 0}; !slices.Equal(w.chunks, want) {
			t.Errorf("the connection was handed chunks of %v bytes, want %v", w.chunks, want)
		}
		// The length was promised from the stat that also produced the entity tag,
		// so it still describes the file the response was approved against.
		if got := w.Header().Get("Content-Length"); got != strconv.Itoa(streamFileSize) {
			t.Errorf("Content-Length = %q, want %q: the length comes from the stat, not the copy",
				got, strconv.Itoa(streamFileSize))
		}
		if w.Body.Len() != wireChunk {
			t.Errorf("Serve() wrote %d bytes, want the %d that were still there", w.Body.Len(), wireChunk)
		}
	})

	t.Run("a client that goes away mid-copy stops the copy", func(t *testing.T) {
		// Attributes checked: what Serve returned, the number of chunks attempted,
		// and the bytes that reached the wire.
		t.Parallel()

		// A household closing the tab is the common case, not an exceptional one.
		// It has to end the copy — the loop must not go on asking for chunks a dead
		// socket will refuse one after another — and it must not be reported:
		// http.ServeContent discards whatever the copy returns, so there is no error
		// left to hand back even in principle.
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		w := newWire()
		w.hook = func(chunk int) error {
			if chunk == 2 {
				return errClientGone
			}
			return nil
		}
		if err := serveToWire(t, p.stream, w, p.token(t), nil); err != nil {
			t.Fatalf("Serve() = %v, want nil: a client hanging up is not this server's error", err)
		}

		if want := []int64{wireChunk, 0}; !slices.Equal(w.chunks, want) {
			t.Errorf("the connection was handed chunks of %v bytes, want %v: the copy should stop "+
				"at the first refusal", w.chunks, want)
		}
		if w.Body.Len() != wireChunk {
			t.Errorf("Serve() wrote %d bytes, want the %d written before the client went away",
				w.Body.Len(), wireChunk)
		}
	})

	t.Run("a writer that refuses a deadline is warned about once and served anyway", func(t *testing.T) {
		// Attributes checked: the number of log records, the record's level, message
		// and error, the number of SetWriteDeadline attempts, the status code and
		// the body length.
		t.Parallel()

		// A refusal that is not ErrNotSupported means a wrapper was added below this
		// without an Unwrap method, which takes the bound off every stream on the
		// server rather than off one. It is worth a line an operator can act on —
		// and worth exactly one line per request, not one per chunk, or a single
		// long film would fill the add-on log with the same sentence.
		var logged strings.Builder
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		stream := newStreamer(t, streaming.Options{
			DB:         p.db,
			Logger:     slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			SigningKey: []byte(testSigningKey),
		})

		w := newWire()
		w.deadlineErr = errDeadlineRefused
		if err := serveToWire(t, stream, w, mintToken(t, library.ItemMovie, p.movie.ID), nil); err != nil {
			t.Fatalf("Serve() = %v, want the film: a deadline that cannot be set costs the bound, "+
				"not the stream", err)
		}

		record := logged.String()
		if got := strings.Count(record, "\n"); got != 1 {
			t.Fatalf("New() logged %d records, want 1: %s", got, record)
		}
		for _, want := range []string{
			`"level":"WARN"`,
			"could not set a write deadline on a stream",
			errDeadlineRefused.Error(),
		} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record does not carry %q: %s", want, record)
			}
		}
		// Still attempted per chunk: only ErrNotSupported latches the writer off.
		// The dropped attempts are what the single log line above is worth having.
		if len(w.deadlines) != 3 {
			t.Errorf("%d write deadlines were attempted, want 3: one up front and one per chunk",
				len(w.deadlines))
		}
		if w.Code != http.StatusOK {
			t.Errorf("Serve() answered %d, want %d", w.Code, http.StatusOK)
		}
		if w.Body.Len() != streamFileSize {
			t.Errorf("Serve() wrote %d bytes, want the %d on disk", w.Body.Len(), streamFileSize)
		}
	})

	t.Run("a writer that cannot take a deadline at all is asked once and not again", func(t *testing.T) {
		// Attributes checked: the number of SetWriteDeadline attempts, that nothing
		// was logged, the status code and the body length.
		t.Parallel()

		// This is the case under httptest and behind any writer that does not reach
		// a connection. It is not a fault and not worth a line, and asking again on
		// every chunk of every stream would be a syscall-shaped no-op 1,750 times
		// per film.
		var logged strings.Builder
		p := seedPlayable(t, "Ein langer Film (2019).mp4", mediaBytes(streamFileSize))
		stream := newStreamer(t, streaming.Options{
			DB:         p.db,
			Logger:     slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			SigningKey: []byte(testSigningKey),
		})

		w := newWire()
		w.deadlineErr = http.ErrNotSupported
		if err := serveToWire(t, stream, w, mintToken(t, library.ItemMovie, p.movie.ID), nil); err != nil {
			t.Fatalf("Serve() = %v, want the film", err)
		}

		if len(w.deadlines) != 1 {
			t.Errorf("%d write deadlines were attempted, want 1: a writer that says it cannot take "+
				"one should not be asked twice", len(w.deadlines))
		}
		if logged.Len() != 0 {
			t.Errorf("Serve() logged %s, want nothing: an unsupported deadline is not a fault",
				logged.String())
		}
		if w.Code != http.StatusOK {
			t.Errorf("Serve() answered %d, want %d", w.Code, http.StatusOK)
		}
		if w.Body.Len() != streamFileSize {
			t.Errorf("Serve() wrote %d bytes, want the %d on disk", w.Body.Len(), streamFileSize)
		}
	})

	t.Run("the deadline armed is the idle timeout the Streamer was built with", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// idle is what Options carries.
			idle time.Duration
			// want is the interval that has to appear on the connection.
			want time.Duration
		}{
			{
				// Two minutes, which is deadline.go's own default. Restated rather
				// than borrowed: it is a judgement about how long a stream may make
				// no progress, and it is unexported, so a change to it should have to
				// be made twice.
				name: "no timeout at all, which means the default",
				want: 2 * time.Minute,
			},
			{
				name: "a timeout of its own",
				idle: 45 * time.Second,
				want: 45 * time.Second,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: every armed deadline against the interval
				// measured either side of the call.
				t.Parallel()

				p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(2048))
				stream := newStreamer(t, streaming.Options{
					DB:          p.db,
					SigningKey:  []byte(testSigningKey),
					IdleTimeout: tc.idle,
				})

				w := newWire()
				// Bracketed rather than pinned to a fake clock: deadline.go reads
				// time.Now directly, and the only thing worth asserting is the
				// interval, which the bracket establishes to within the call.
				before := time.Now()
				if err := serveToWire(t, stream, w, mintToken(t, library.ItemMovie, p.movie.ID), nil); err != nil {
					t.Fatalf("Serve() = %v, want the film", err)
				}
				after := time.Now()

				if len(w.deadlines) != 2 {
					t.Fatalf("%d write deadlines were armed, want 2: one up front and one for the "+
						"single chunk", len(w.deadlines))
				}
				for i, deadline := range w.deadlines {
					if deadline.Before(before.Add(tc.want)) || deadline.After(after.Add(tc.want)) {
						t.Errorf("deadline %d is %s past the call, want %s",
							i, deadline.Sub(before), tc.want)
					}
				}
			})
		}
	})
}
