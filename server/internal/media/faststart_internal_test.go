// Tests for the two things the box walk does that no file on disk can make it
// do: give up because its caller's context is done, and give up because a read
// it was promised bytes for came back with an error instead.
//
// faststart_test.go drives every other case through Probe against a real file,
// which is the right surface for a layout question — but a real file cannot
// answer either of these. os.File.ReadAt fails only when the bytes are not
// there, and the size the walk is given comes from the same fstat the caller
// already made, so a well-formed fixture and its size never disagree. What is
// needed here is a reader that has been told to refuse, and a context that was
// cancelled before the walk started.
//
// Package media, not media_test: scanFaststart is unexported, and there is no
// exported path that can hand it a reader.
//
// Scenarios:
//  1. a cancelled context ends the walk before it reads anything — checks: that
//     the error is context.Canceled, that no layout came back with it, and that
//     the reader was never asked for a byte
//  2. a header that cannot be read is an error rather than an answer — checks:
//     that the error unwraps to the reader's own, that its text says a box header
//     was being read, and that no layout came back with it
//  3. a 64-bit length extension that cannot be read ends the walk without
//     failing the probe — checks: the layout (nil) and the error (nil), and that
//     the extension really was read for, at the offset following the header.
//     The asymmetry with scenario 2 is the point: a header that will not read
//     leaves the walk unable to continue, while a length it cannot trust is one
//     more untrustworthy box among the several faststart_test.go already covers
//
// Out of scope:
//   - Every layout a file can actually hold, which faststart_test.go covers
//     through Probe.
//   - Info.Faststart itself, for the same reason.
package media

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
)

// errBoxReadRefused is what the reader below fails with, so that the wrapping
// scanFaststart applies can be matched rather than compared as text.
var errBoxReadRefused = errors.New("the mount stopped answering")

// scriptedReaderAt serves bytes from data up to failFrom and refuses everything
// at or past it, recording every offset it was asked for.
//
// It stands in for a mount that stops answering partway through a file, which
// is the failure scanFaststart's error return exists for: a scan over SMB reads
// a thousand headers per file, and the box walk is where a disappearing share
// is first noticed.
type scriptedReaderAt struct {
	// data is what a permitted read is served from.
	data []byte
	// failFrom is the first offset a read is refused at. A negative value
	// refuses nothing.
	failFrom int64
	// offsets records every offset asked for, in the order they were asked.
	offsets []int64
}

// ReadAt records the offset and then either refuses or serves from data.
func (r *scriptedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.offsets = append(r.offsets, off)
	if r.failFrom >= 0 && off >= r.failFrom {
		return 0, errBoxReadRefused
	}
	if off < 0 || off >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// sixtyFourBitHeader is the first eight bytes of a box in the 64-bit form: a
// 32-bit size field reading 1, then the type. The real length lives in the
// eight bytes after it, which is what scenario 3 refuses to serve.
var sixtyFourBitHeader = []byte{0x00, 0x00, 0x00, 0x01, 'm', 'd', 'a', 't'}

// TestScanFaststartCancelledContext covers scenario 1 in the file header.
func TestScanFaststartCancelledContext(t *testing.T) {
	// Attributes checked: the error, the layout, and the offsets the reader was
	// asked for.
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reader := &scriptedReaderAt{data: sixtyFourBitHeader, failFrom: -1}

	faststart, err := scanFaststart(ctx, reader, 64)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scanFaststart() = %v, want context.Canceled — the walk is bounded by the same "+
			"deadline the probe is, and a caller that cancelled has to hear its own error back", err)
	}
	if faststart != nil {
		t.Errorf("scanFaststart() layout = %t, want nil: a walk that never ran describes nothing", *faststart)
	}
	if len(reader.offsets) != 0 {
		t.Errorf("the reader was asked for offsets %v, want none — the context is checked at the "+
			"top of the loop precisely so a cancelled scan costs a congested mount no reads",
			reader.offsets)
	}
}

// TestScanFaststartUnreadableHeader covers scenario 2 in the file header.
func TestScanFaststartUnreadableHeader(t *testing.T) {
	// Attributes checked: that the error unwraps to errBoxReadRefused, the text
	// it renders, and the layout.
	t.Parallel()

	reader := &scriptedReaderAt{failFrom: 0}

	faststart, err := scanFaststart(t.Context(), reader, 64)

	if !errors.Is(err, errBoxReadRefused) {
		t.Fatalf("scanFaststart() = %v, want it to unwrap to the reader's own error — Probe logs "+
			"this and nothing else says the mount went away", err)
	}
	if got, want := err.Error(), "reading a box header: "+errBoxReadRefused.Error(); got != want {
		t.Errorf("scanFaststart() = %q, want %q", got, want)
	}
	if faststart != nil {
		t.Errorf("scanFaststart() layout = %t, want nil alongside an error", *faststart)
	}
}

// TestScanFaststartUnreadableLengthExtension covers scenario 3 in the file
// header.
func TestScanFaststartUnreadableLengthExtension(t *testing.T) {
	// Attributes checked: the layout, the error, and the offsets the reader was
	// asked for.
	//
	// Sixty-four is a size with room for the sixteen-byte header the 32-bit
	// field's value of 1 announces, so the walk gets past the remaining-bytes
	// guard and really does attempt the extension read this refuses.
	t.Parallel()

	reader := &scriptedReaderAt{data: sixtyFourBitHeader, failFrom: boxHeaderSize}

	faststart, err := scanFaststart(t.Context(), reader, 64)

	if err != nil {
		t.Fatalf("scanFaststart() = %v, want nil: a length that could not be read is a box the "+
			"walk cannot trust, which ends it — it is not a failure to report", err)
	}
	if faststart != nil {
		t.Errorf("scanFaststart() layout = %t, want nil: no moov was reached, and false would "+
			"assert a position for one that was never found", *faststart)
	}
	if want := []int64{0, boxHeaderSize}; !slices.Equal(reader.offsets, want) {
		t.Errorf("the reader was asked for offsets %v, want %v — the second is the 64-bit length "+
			"extension, and a walk that never asked for it would be trusting a length nobody read",
			reader.offsets, want)
	}
}
