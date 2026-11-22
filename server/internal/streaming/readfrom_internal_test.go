// Tests for the copy at the centre of deadline.go: the shape deadlineWriter
// hands to each kernel-level copy, and the fallback through Write it takes for a
// writer that cannot copy for itself.
//
// Package streaming, not streaming_test, and that placement is the point of the
// file rather than a convenience. The shape a copy is handed cannot be seen from
// outside at all: net.sendFile peels exactly one *io.LimitedReader before it
// requires a syscall.Conn, so a second wrap makes it decline and copy every byte
// of every film through userspace — while producing a byte-identical HTTP
// response. Status, Content-Range, Content-Length and the bytes on the wire are
// all the same either way, so deadline_test.go, driving Serve from outside, can
// see chunk lengths (scenario 1's boundary is also visible that way) but not the
// shape itself: the identity of the reader inside the limit, its syscall.Conn-
// ness, or a partial chunk's accounting, none of which a wireWriter.hook can
// stage. deadline.go states the invariant in a comment of its own — "one
// LimitedReader, directly over the source" — and this file is what holds it:
// every source a copy is handed is recorded and inspected before it is consumed,
// by dynamic type and by identity.
//
// The fallback is here for the neighbouring reason. writerOnly exists only to
// hide deadlineWriter's own ReadFrom from io.Copy, so that the fallback does not
// call straight back into itself; without it scenario 7 is not a failing
// assertion but a stack overflow. Every other test file in this package takes
// that path incidentally, through httptest's recorder; deadline_test.go names
// what a client gets out of it, and this file names what the writer received.
//
// The response writer the fast-path scenarios use answers no SetWriteDeadline,
// which is deliberate: arm latches that off after one attempt and absorbs it, so
// the copy is observed without a deadline in the way. What interval is armed,
// and what a writer that refuses one is told, is deadline_test.go's subject.
//
// connWriter, which scenario 7 writes through, is declared in
// deadline_internal_test.go and counts its writes for this file's benefit.
// Scenario 8 needs a writer that starts refusing partway through, which nothing
// there wants, so haltingWriter is declared below.
//
// Scenarios:
//  1. a bounded copy is handed one LimitedReader per chunk, directly over the
//     source — checks: the number of copies, each copy's io.LimitedReader.N, the
//     dynamic type of each source, the identity of the reader inside it against
//     the source that was handed in, and the total and error ReadFrom returned
//  2. the file a stream is really served from keeps the shape net.sendFile
//     requires — checks: the dynamic type handed down, that the reader inside it
//     is not a second *io.LimitedReader, and that it satisfies syscall.Conn
//  3. a length that is an exact multiple of the chunk stops without asking for
//     another — checks: the number of copies, the copy's limit, the total, and
//     the number of bytes drawn out of the source
//  4. a source that is not limited at all is chunked too and ends when it runs
//     out — checks: the number of copies, the limit re-applied, the reader inside
//     it, the total and the error
//  5. a length of zero makes no copy at all — checks: the number of copies and
//     the total ReadFrom returned
//  6. a copy that fails ends the transfer and reports the bytes that got through
//     — checks: the total, the error it unwraps to, and the number of copies
//     attempted
//  7. a writer that cannot copy for itself is written to instead, with a deadline
//     before each write — checks: the bytes the wrapped writer received, the
//     number of writes, the number of deadlines armed against it, the total, and
//     that writerOnly answers no ReadFrom
//  8. a fallback copy to a writer that stops accepting bytes ends at the first
//     refusal — checks: the total, the error it unwraps to, the number of writes
//     attempted and the number of deadlines armed
//
// Out of scope:
//   - Whether the kernel actually uses sendfile, and whether it honours the
//     deadline once it does. Both are net's guarantees rather than this
//     package's, and reaching them needs a real socket that stops reading. What
//     is in scope is the one precondition this package controls: the shape the
//     reader is in when net gets it.
//   - The interval armed, the warning a refused deadline earns and the latch that
//     stops a writer being asked twice — deadline_test.go, which drives Serve and
//     can see what a client gets out of it.
//   - Unwrap and Flush, which no copy path calls; deadline_internal_test.go.
package streaming

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// errClientHungUp is what a copy answers with once the player has closed the tab.
//
// One value shared by both refusing fakes and matched with errors.Is rather than
// by message, so scenarios 6 and 8 assert that the refusal the writer gave is the
// one ReadFrom handed back up — not merely that something failed. deadline_test.go
// declares its own errClientGone for the same condition; the two carry different
// text so a failure names which fake produced it.
var errClientHungUp = errors.New("the client stopped reading mid-chunk")

// sendfileCall is what one copy was handed, recorded before it consumed it.
//
// Recorded rather than asserted in place because an *io.LimitedReader is drawn
// down to zero by the copy that reads it: N has to be read first, and the reader
// inside it kept, or there is nothing left to compare afterwards.
type sendfileCall struct {
	// srcType is the dynamic type of the reader the copy was given, which is the
	// first thing net.sendFile switches on.
	srcType string
	// limit is the LimitedReader's N as handed down, and zero when the copy was
	// given something that was not a LimitedReader at all — which srcType is what
	// tells the two apart.
	limit int64
	// inner is the reader inside that LimitedReader, kept so a scenario can
	// compare it against the source it handed in. Nil when the copy was given
	// something that was not a LimitedReader at all.
	inner io.Reader
	// innerType is inner's dynamic type, so a failure message can name what was
	// found rather than only that it was wrong.
	innerType string
}

// sendfileWriter is a response writer that copies for itself, the way a
// *net.TCPConn-backed response does, and records the shape of every reader it
// was handed.
//
// It answers no SetWriteDeadline: arming is not this file's subject, and a
// writer that cannot take a deadline is absorbed after one attempt, which keeps
// it out of the way of what is.
//
// One goroutine drives one copy, so nothing here is guarded.
type sendfileWriter struct {
	// header is the response header map, so the type is a complete
	// http.ResponseWriter.
	header http.Header
	// calls is one entry per ReadFrom, in the order they arrived.
	calls []sendfileCall
	// failAt is the one-based copy that refuses, or zero for a writer that takes
	// everything.
	failAt int
	// failAfter is how many bytes that copy takes before it refuses, so a
	// scenario can tell a partial chunk from none at all.
	failAfter int64
}

// Header returns the response header map.
func (w *sendfileWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

// Write discards the bytes and reports them written. Nothing here goes through
// Write — a writer that implements ReadFrom is copied to through ReadFrom — but
// the method is what makes this an http.ResponseWriter.
func (w *sendfileWriter) Write(b []byte) (int, error) { return len(b), nil }

// WriteHeader is a no-op: no scenario in this file writes a status.
func (w *sendfileWriter) WriteHeader(int) {}

// ReadFrom records the shape of src and then drains it, standing in for the
// kernel-level copy a real connection performs.
//
// The recording happens before a byte is read, because draining an
// *io.LimitedReader takes its N to zero: what a scenario inspects afterwards is
// the recorded call, never the reader. When this is the copy failAt names, it
// takes failAfter bytes and then answers errClientHungUp, which is how a client
// closing the tab part-way through a chunk is staged.
func (w *sendfileWriter) ReadFrom(src io.Reader) (int64, error) {
	call := sendfileCall{srcType: fmt.Sprintf("%T", src)}
	if lr, ok := src.(*io.LimitedReader); ok {
		call.limit, call.inner = lr.N, lr.R
		call.innerType = fmt.Sprintf("%T", lr.R)
	}
	w.calls = append(w.calls, call)

	if w.failAt == len(w.calls) {
		n, err := io.CopyN(io.Discard, src, w.failAfter)
		if err != nil {
			// failAfter is staged by the scenario, not supplied by the code under
			// test: a source too short to give up that many bytes is a broken
			// fixture, not a case ReadFrom needs to handle.
			panic(fmt.Sprintf("sendfileWriter: failAfter %d exceeds what the source could supply: %v",
				w.failAfter, err))
		}
		return n, errClientHungUp
	}
	return io.Copy(io.Discard, src)
}

// limits returns the N of every copy in order, which is the chunking as the
// connection saw it.
func (w *sendfileWriter) limits() []int64 {
	got := make([]int64, 0, len(w.calls))
	for _, call := range w.calls {
		got = append(got, call.limit)
	}
	return got
}

// endlessReader is a source that never runs out, so a scenario sets the length
// being copied with the limit alone rather than with a fixture.
//
// The bytes are never filled in and never looked at: every scenario using it
// asserts on lengths and shapes, and the copy discards what it reads.
type endlessReader struct {
	// read is how many bytes have been drawn from it, which an *io.LimitedReader
	// bounds exactly — it trims the buffer to what is left before reading.
	read int64
}

// Read fills nothing and reports the whole buffer consumed. It never answers an
// error, so nothing but an exhausted limit can end a copy from it — which is what
// makes scenario 3's boundary an assertion rather than a coincidence.
func (r *endlessReader) Read(p []byte) (int, error) {
	r.read += int64(len(p))
	return len(p), nil
}

// finiteReader is a source of a fixed length that is not an *io.LimitedReader.
//
// http.ServeContent never produces one — it copies with io.CopyN, which is a
// LimitedReader by construction — so this is the one source shape nothing
// driving Serve can reach, and the arm of ReadFrom that handles it is asserted
// by nothing else.
type finiteReader struct {
	// left is how many bytes it will still answer with before EOF.
	left int64
}

// Read answers up to what is left and then EOF.
func (r *finiteReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.left {
		n = r.left
	}
	r.left -= n
	return int(n), nil
}

// haltingWriter accepts one write and refuses every one after it, which is what
// a connection whose client has closed the tab does.
//
// It answers SetWriteDeadline, so a scenario can put the number of deadlines
// armed against the number of writes that armed them — including the write that
// was refused.
type haltingWriter struct {
	// header is the response header map.
	header http.Header
	// accepted is how many bytes it took before it started refusing.
	accepted int
	// writes counts every call, the refused ones included.
	writes int
	// armed counts the deadlines set on it.
	armed int
}

// Header returns the response header map.
func (w *haltingWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

// Write takes the first buffer and answers errClientHungUp for every one after it,
// reporting no bytes written so that io.Copy stops rather than retrying.
func (w *haltingWriter) Write(b []byte) (int, error) {
	w.writes++
	if w.writes > 1 {
		return 0, errClientHungUp
	}
	w.accepted += len(b)
	return len(b), nil
}

// WriteHeader is a no-op: no scenario in this file writes a status.
func (w *haltingWriter) WriteHeader(int) {}

// SetWriteDeadline records that a deadline was armed.
func (w *haltingWriter) SetWriteDeadline(time.Time) error {
	w.armed++
	return nil
}

// TestDeadlineWriterReadFrom checks the shape every chunk reaches the connection
// in. See the file header for the scenario list.
func TestDeadlineWriterReadFrom(t *testing.T) {
	t.Parallel()

	t.Run("a bounded copy is handed one LimitedReader per chunk, directly over the source", func(t *testing.T) {
		// Attributes checked: the number of copies, each copy's
		// io.LimitedReader.N, the dynamic type of each source, the identity of the
		// reader inside it, and ReadFrom's own return.
		t.Parallel()

		// Two chunks and a half: the smallest length that shows a full chunk handed
		// down whole, a remainder trimmed to what is left, and the loop stopping
		// rather than asking for a chunk beyond the end.
		source := &endlessReader{}
		w := &sendfileWriter{}
		dw := newDeadlineWriter(w, time.Minute)

		const length = 2*chunkBytes + chunkBytes/2
		total, err := dw.ReadFrom(&io.LimitedReader{R: source, N: length})
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want the whole length copied", err)
		}
		if total != length {
			t.Errorf("ReadFrom() copied %d bytes, want %d", total, length)
		}

		want := []int64{chunkBytes, chunkBytes, chunkBytes / 2}
		if got := w.limits(); !slices.Equal(got, want) {
			t.Fatalf("the connection was handed limits of %v, want %v", got, want)
		}
		for i, call := range w.calls {
			// The type net.sendFile looks for. Anything else and it declines before
			// it has peeled anything at all.
			if call.srcType != "*io.LimitedReader" {
				t.Errorf("copy %d was handed a %s, want a *io.LimitedReader", i, call.srcType)
			}
			// The invariant this whole file exists for, asserted by identity rather
			// than by type: the reader inside the limit has to be the source itself.
			// A LimitedReader wrapping a LimitedReader would satisfy a type check on
			// the outer one and still make net.sendFile decline, which costs nothing
			// visible in the response and every byte of the film through userspace.
			if call.inner != io.Reader(source) {
				t.Errorf("copy %d was handed a limit over a %s, want one directly over the source: "+
					"net.sendFile peels exactly one *io.LimitedReader and declines the second",
					i, call.innerType)
			}
		}
	})

	t.Run("the file a stream is really served from keeps the shape net.sendFile requires", func(t *testing.T) {
		// Attributes checked: the dynamic type handed down, that the reader inside
		// it is not a second *io.LimitedReader, and that it satisfies syscall.Conn.
		t.Parallel()

		// The production shape rather than a stand-in: Serve hands http.ServeContent
		// a pinnedFile, and ServeContent copies a range with io.CopyN, which is what
		// arrives here as a limit over that pinnedFile. pinnedFile embeds *os.File
		// so that SyscallConn is promoted — streamer.go says so in as many words —
		// and this is the assertion that holds both halves of that arrangement
		// together.
		content := bytes.Repeat([]byte("Film"), 800)
		path := filepath.Join(t.TempDir(), "Ein Film (2019).mp4")
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("writing the fixture: %v", err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("opening the fixture: %v", err)
		}
		t.Cleanup(func() {
			if err := f.Close(); err != nil {
				t.Errorf("closing the fixture: %v", err)
			}
		})

		w := &sendfileWriter{}
		dw := newDeadlineWriter(w, time.Minute)
		size := int64(len(content))
		total, err := dw.ReadFrom(&io.LimitedReader{R: pinnedFile{File: f, size: size}, N: size})
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want the file copied", err)
		}
		if total != size {
			t.Errorf("ReadFrom() copied %d bytes, want %d", total, size)
		}
		if len(w.calls) != 1 {
			t.Fatalf("the connection saw %d copies, want 1 for a file under one chunk", len(w.calls))
		}

		call := w.calls[0]
		if call.srcType != "*io.LimitedReader" {
			t.Errorf("the copy was handed a %s, want a *io.LimitedReader", call.srcType)
		}
		if _, doubled := call.inner.(*io.LimitedReader); doubled {
			t.Fatalf("the copy was handed a limit over another limit (%s): net.sendFile peels one "+
				"and declines the second, sending the whole film through userspace", call.innerType)
		}
		// What net.sendFile asserts on once it has peeled: a source it can get a
		// raw descriptor out of. A wrapper that hid it — an io.SectionReader, say —
		// would fail here and nowhere else in the suite.
		if _, ok := call.inner.(syscall.Conn); !ok {
			t.Errorf("the reader under the limit is a %s, which is no syscall.Conn: net.sendFile "+
				"cannot take a descriptor from it and falls back to a userspace copy", call.innerType)
		}
	})

	t.Run("a length that is an exact multiple of the chunk stops without asking for another", func(t *testing.T) {
		// Attributes checked: the number of copies, the copy's limit, the total, and
		// the bytes drawn out of the source.
		t.Parallel()

		// The boundary the loop's first line exists for. The source has no end, so
		// nothing but the exhausted limit can stop this: a loop that asked for one
		// more chunk would get a whole one back and copy 4 MiB the client never
		// asked for.
		source := &endlessReader{}
		w := &sendfileWriter{}
		dw := newDeadlineWriter(w, time.Minute)

		total, err := dw.ReadFrom(&io.LimitedReader{R: source, N: chunkBytes})
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want the chunk copied", err)
		}
		if total != chunkBytes {
			t.Errorf("ReadFrom() copied %d bytes, want %d", total, chunkBytes)
		}
		if want := []int64{chunkBytes}; !slices.Equal(w.limits(), want) {
			t.Errorf("the connection was handed limits of %v, want %v — a copy after the limit ran "+
				"out sends bytes nothing asked for", w.limits(), want)
		}
		if source.read != chunkBytes {
			t.Errorf("%d bytes were drawn from the source, want %d", source.read, chunkBytes)
		}
	})

	t.Run("a source that is not limited at all is chunked too and ends when it runs out", func(t *testing.T) {
		// Attributes checked: the number of copies, the limit re-applied, the reader
		// inside it, the total and the error.
		t.Parallel()

		// Nothing driving Serve can reach this arm: http.ServeContent copies with
		// io.CopyN, so the source always arrives limited. It is still the arm that
		// decides what an unbounded copy does, and a loop that read the missing
		// limit as zero rather than as "no limit" would send an empty body here.
		const length = 1000
		source := &finiteReader{left: length}
		w := &sendfileWriter{}
		dw := newDeadlineWriter(w, time.Minute)

		total, err := dw.ReadFrom(source)
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want the source drained", err)
		}
		if total != length {
			t.Errorf("ReadFrom() copied %d bytes, want the %d the source had", total, length)
		}
		// A full chunk is applied even though the source holds far less: the limit
		// is what bounds one copy, not what the source is expected to answer with.
		if want := []int64{chunkBytes}; !slices.Equal(w.limits(), want) {
			t.Fatalf("the connection was handed limits of %v, want %v", w.limits(), want)
		}
		if w.calls[0].inner != io.Reader(source) {
			t.Errorf("the copy was handed a limit over a %s, want one directly over the source",
				w.calls[0].innerType)
		}
	})

	t.Run("a length of zero makes no copy at all", func(t *testing.T) {
		// Attributes checked: the number of copies and the total ReadFrom returned.
		t.Parallel()

		// http.ServeContent hands this down for an empty file — a *io.LimitedReader
		// whose N is already zero. The loop's first line has to answer without
		// asking the writer for anything: a copy of a zero-length chunk is still a
		// ReadFrom call the writer would have to be prepared for and be visible in
		// nothing this file can otherwise reach.
		source := &endlessReader{}
		w := &sendfileWriter{}
		dw := newDeadlineWriter(w, time.Minute)

		total, err := dw.ReadFrom(&io.LimitedReader{R: source, N: 0})
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want no error for an already-exhausted limit", err)
		}
		if total != 0 {
			t.Errorf("ReadFrom() copied %d bytes, want 0", total)
		}
		if len(w.calls) != 0 {
			t.Errorf("the connection saw %d copies, want 0: nothing to copy needs no call at all",
				len(w.calls))
		}
	})

	t.Run("a copy that fails ends the transfer and reports the bytes that got through", func(t *testing.T) {
		// Attributes checked: the total, the error it unwraps to, and the number of
		// copies attempted.
		t.Parallel()

		// A household closing the tab mid-film. The loop must stop at the first
		// refusal rather than offering chunk after chunk to a dead socket, and the
		// bytes the failing copy did manage have to be in the total — they are on
		// the wire whether or not the copy that carried them finished.
		const partial = 100
		source := &endlessReader{}
		w := &sendfileWriter{failAt: 2, failAfter: partial}
		dw := newDeadlineWriter(w, time.Minute)

		total, err := dw.ReadFrom(&io.LimitedReader{R: source, N: 2*chunkBytes + chunkBytes/2})
		if !errors.Is(err, errClientHungUp) {
			t.Fatalf("ReadFrom() = %v, want the refusal the connection answered with", err)
		}
		if want := int64(chunkBytes + partial); total != want {
			t.Errorf("ReadFrom() reported %d bytes copied, want %d: the whole first chunk plus the "+
				"part of the second that got through", total, want)
		}
		if len(w.calls) != 2 {
			t.Errorf("the connection saw %d copies, want 2: the loop should stop at the first refusal",
				len(w.calls))
		}
	})
}

// TestDeadlineWriterFallbackCopy checks the copy taken for a writer that cannot
// copy for itself. See the file header for the scenario list.
func TestDeadlineWriterFallbackCopy(t *testing.T) {
	t.Parallel()

	t.Run("a writer that cannot copy for itself is written to instead, with a deadline before each write", func(t *testing.T) {
		// Attributes checked: the bytes the wrapped writer received, the number of
		// writes, the number of deadlines armed, the total, and that writerOnly
		// answers no ReadFrom.
		t.Parallel()

		// Two things are at stake and neither is visible in a response. The copy has
		// to reach the writer through Write, which is what re-arms the deadline —
		// forwarding a whole film through one call would leave a stalled client
		// bounded by nothing. And it must not find deadlineWriter's own ReadFrom on
		// the way: without writerOnly this scenario is not a failed assertion but a
		// stack overflow, because the fallback would call straight back into itself.
		//
		// The payload is wrapped in a limit so that io.Copy uses its own buffer.
		// A *bytes.Reader is an io.WriterTo, and io.Copy would hand the whole
		// payload down in a single Write — which would leave "one deadline per
		// write" true for one write and prove nothing.
		//
		// The payload also has to be several times io.Copy's 32 KiB buffer
		// (io.copyBuffer): anything smaller arrives in one Write and asserts nothing.
		payload := bytes.Repeat([]byte("Ein langer Film"), 8192)
		src := &io.LimitedReader{R: bytes.NewReader(payload), N: int64(len(payload))}

		conn := &connWriter{}
		dw := newDeadlineWriter(conn, time.Minute)
		if _, ok := any(writerOnly{dw}).(io.ReaderFrom); ok {
			t.Fatal("writerOnly answers ReadFrom: io.Copy would find deadlineWriter's own and " +
				"recurse into it rather than copying through Write")
		}

		total, err := dw.ReadFrom(src)
		if err != nil {
			t.Fatalf("ReadFrom() = %v, want the payload copied", err)
		}
		if total != int64(len(payload)) {
			t.Errorf("ReadFrom() copied %d bytes, want %d", total, len(payload))
		}
		if !bytes.Equal(conn.body.Bytes(), payload) {
			t.Errorf("the writer received %d bytes, want the %d that were copied",
				conn.body.Len(), len(payload))
		}
		if conn.writes < 2 {
			t.Fatalf("the writer saw %d writes, want several: a payload delivered in one call "+
				"says nothing about a deadline being re-armed per write", conn.writes)
		}
		if conn.armed != conn.writes {
			t.Errorf("%d deadlines were armed for %d writes, want one each: a write that re-arms "+
				"nothing leaves a stalled client bounded by nothing", conn.armed, conn.writes)
		}
	})

	t.Run("a fallback copy to a writer that stops accepting bytes ends at the first refusal", func(t *testing.T) {
		// Attributes checked: the total, the error it unwraps to, the number of
		// writes attempted and the number of deadlines armed.
		t.Parallel()

		// Write forwards what the writer answered rather than absorbing it, which is
		// what lets io.Copy stop: a refusal swallowed here would turn a client that
		// has gone away into a copy that runs to the end of the film against a
		// socket nobody is reading.
		//
		// Over io.Copy's 32 KiB buffer for the reason scenario 7 gives: without a
		// second Write there is no refusal to make, and "want 2" is unreachable.
		payload := bytes.Repeat([]byte("Ein langer Film"), 8192)
		src := &io.LimitedReader{R: bytes.NewReader(payload), N: int64(len(payload))}

		conn := &haltingWriter{}
		dw := newDeadlineWriter(conn, time.Minute)

		total, err := dw.ReadFrom(src)
		if !errors.Is(err, errClientHungUp) {
			t.Fatalf("ReadFrom() = %v, want the refusal the writer answered with", err)
		}
		if conn.accepted == 0 {
			t.Fatal("the writer accepted nothing at all, so the scenario proves nothing about " +
				"stopping at a later refusal")
		}
		if total != int64(conn.accepted) {
			t.Errorf("ReadFrom() reported %d bytes copied, want the %d the writer took",
				total, conn.accepted)
		}
		if conn.writes != 2 {
			t.Errorf("the writer saw %d writes, want 2: the copy should stop at the first refusal",
				conn.writes)
		}
		// Armed before the write rather than after it, so the refused write was
		// bounded too — which is the whole point of arming before the call that can
		// block rather than after it.
		if conn.armed != conn.writes {
			t.Errorf("%d deadlines were armed for %d writes, want one each", conn.armed, conn.writes)
		}
	})
}
