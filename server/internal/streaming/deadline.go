package streaming

import (
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	// defaultIdleTimeout bounds how long a stream may make no progress at all.
	//
	// Idle time, not total time. A two-hour film and a twenty-minute episode
	// need the same bound, and no fixed total is both long enough for the film
	// and short enough to be worth setting. Only a client that has stopped
	// reading trips this, and a paused player is not idle in this sense: the
	// browser stops reading, its receive window closes, and the write blocks —
	// which is exactly what a stalled client looks like, so the bound catches
	// both. That is deliberate. A player paused for longer than this re-requests
	// when it resumes, which it does anyway on every seek.
	defaultIdleTimeout = 2 * time.Minute

	// chunkBytes is how much is handed to one kernel-level copy before the
	// deadline is re-armed.
	//
	// Large enough that the per-chunk cost is noise — about 1,750 copies for a
	// 7 GB whole-file request — and small enough that a stall is noticed within
	// a chunk rather than at the end of the film.
	chunkBytes = 4 << 20
)

// deadlineWriter re-arms the connection's write deadline on every write.
//
// The api package's write-deadline middleware skips /stream/ entirely, because
// no single deadline suits both a JSON response and a feature film, and it
// leaves the streaming handler to set "whatever rolling deadline the handler
// that serves it decides on as it copies". This is that deadline. Without it
// nothing bounds a stream at all: there is no Server.WriteTimeout by design, so
// one dead client would pin a goroutine, a file descriptor and an SMB handle
// until the process restarts.
//
// One goroutine serves one response, so the unsupported flag needs no lock.
type deadlineWriter struct {
	// ResponseWriter is the writer being wrapped.
	http.ResponseWriter
	// rc sets the deadline on the underlying connection.
	rc *http.ResponseController
	// idle is how long a write may make no progress before the connection is
	// cut.
	idle time.Duration
	// unsupported records that the writer cannot take a deadline, so the
	// attempt is made once rather than on every chunk of every stream.
	unsupported bool
}

// newDeadlineWriter wraps w so that writes through it re-arm a write deadline.
//
// The controller is built from w as handed in rather than from anything
// unwrapped, so it reaches the real response through the api package's own
// recorder — which implements Unwrap for exactly this.
func newDeadlineWriter(w http.ResponseWriter, idle time.Duration) *deadlineWriter {
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	return &deadlineWriter{ResponseWriter: w, rc: http.NewResponseController(w), idle: idle}
}

// arm pushes the write deadline out by the idle timeout.
//
// A writer that does not support deadlines is the case under httptest. The
// stream is still served, without the bound, and the attempt is not repeated.
//
// The error is returned rather than swallowed so that Serve can log anything
// that is not ErrNotSupported: the other way this fails is a future wrapper
// added without an Unwrap method, which would quietly remove the bound from
// every stream rather than from one. Serve is the only caller that logs it —
// the two copy paths below drop it, because arming is best-effort once a
// response is under way and neither can report a failure to anyone anyway.
func (dw *deadlineWriter) arm() error {
	if dw.unsupported {
		return nil
	}
	err := dw.rc.SetWriteDeadline(time.Now().Add(dw.idle))
	if errors.Is(err, http.ErrNotSupported) {
		dw.unsupported = true
		return nil
	}
	return err
}

// Write re-arms the deadline and forwards the write.
func (dw *deadlineWriter) Write(b []byte) (int, error) {
	_ = dw.arm()
	return dw.ResponseWriter.Write(b)
}

// ReadFrom copies src in bounded chunks, re-arming the deadline before each.
//
// http.ServeContent copies a range with a single io.CopyN, which reaches the
// writer as one ReadFrom call. Forwarding that whole call would leave the
// deadline armed once for the entire film — the one phase the bound exists for
// would be the one phase it does not cover.
//
// The chunking is written the way it is for a reason that is invisible from
// here: net.sendFile peels exactly one *io.LimitedReader before it requires a
// syscall.Conn, so the obvious loop — io.CopyN over the wrapped writer — hands
// down a LimitedReader wrapping a LimitedReader, sendfile declines it, and every
// byte of the film is copied through userspace instead. That is precisely what
// the api package's recorder.ReadFrom was written to prevent. So the limit is
// peeled off here and re-applied one chunk at a time, keeping the shape
// net.sendFile recognises: a LimitedReader directly over the *os.File.
//
// The armed deadline does reach a kernel-side copy: sendfile honours the
// descriptor's write deadline, so a stalled transfer is interrupted rather than
// merely noticed afterwards.
func (dw *deadlineWriter) ReadFrom(src io.Reader) (int64, error) {
	rf, ok := dw.ResponseWriter.(io.ReaderFrom)
	if !ok {
		// No kernel-level copy to preserve, so a plain copy through Write is
		// both correct and already re-armed on every call.
		return io.Copy(writerOnly{dw}, src)
	}

	// remaining is negative when the source is unbounded, which reads naturally
	// in the loop below: only a non-negative limit is decremented and tested.
	remaining := int64(-1)
	if lr, limited := src.(*io.LimitedReader); limited {
		remaining, src = lr.N, lr.R
	}

	var total int64
	for {
		if remaining == 0 {
			return total, nil
		}
		chunk := int64(chunkBytes)
		if remaining >= 0 && remaining < chunk {
			chunk = remaining
		}

		// Dropped rather than returned, matching Write, and for a sharper reason
		// here: http.ServeContent discards whatever this returns, so aborting
		// would hand the viewer a silently truncated film in exchange for a
		// bound that has already failed. Serve logs the failure once up front,
		// which is where an operator can act on it.
		_ = dw.arm()

		// INVARIANT: one LimitedReader, directly over the source. net.sendFile
		// peels exactly one; a second makes it decline and copy through
		// userspace, which is the cost this whole loop exists to avoid.
		n, err := rf.ReadFrom(&io.LimitedReader{R: src, N: chunk})
		total += n
		if remaining >= 0 {
			remaining -= n
		}
		if err != nil {
			return total, err
		}
		// A short chunk with no error is the source running out, which for an
		// unbounded copy is the only way out of this loop.
		if n < chunk {
			return total, nil
		}
	}
}

// Unwrap returns the wrapped writer, so http.ResponseController and net/http
// can still reach the interfaces this type does not implement.
func (dw *deadlineWriter) Unwrap() http.ResponseWriter { return dw.ResponseWriter }

// Flush forwards a flush to the wrapped writer when it supports one.
func (dw *deadlineWriter) Flush() {
	if f, ok := dw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// writerOnly hides a ReadFrom method from io.Copy.
//
// Without it the fallback copy in ReadFrom above would find deadlineWriter's own
// ReadFrom and call straight back into it.
type writerOnly struct{ io.Writer }
