package media

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

const (
	// boxHeaderSize is an ordinary MP4 box header: a big-endian uint32 size
	// followed by a four-byte type. The size counts the header itself.
	boxHeaderSize = 8
	// boxHeaderSize64 is the header of a box whose 32-bit size field reads 1,
	// which means the real length is a uint64 sitting after the type. That
	// length, too, counts the whole header.
	boxHeaderSize64 = 16
	// maxTopLevelBoxes bounds the walk. Offsets increase strictly, so a
	// well-formed file cannot loop, but a fragmented one is thousands of
	// moof/mdat pairs and a hostile one can be worse. A file whose moov is not
	// within the first thousand boxes is not one this walk should keep reading.
	maxTopLevelBoxes = 1024
)

// scanFaststart reports whether the moov atom precedes the media data, by
// walking the top-level box headers of an MP4 file.
//
// ffprobe does not report where moov sits, so this is read directly. Only the
// headers are touched: each one names its own length, so the walk jumps from box
// to box and never looks inside one. A file is faststart when moov is reached
// without having passed an mdat.
//
// The three answers are distinct. True and false describe a layout that exists;
// nil means there was nothing to describe — the file has no moov, ends early, or
// stops looking like MP4 partway through. Asserting false for a file with no
// moov would be a claim about a layout that is not there. A non-nil error is
// something else again, and means only that a header could not be read or that
// ctx was done: the caller logs it and treats the answer as nil.
//
// This reads bytes the household did not write, so it is deliberately
// defensive: every read is a fixed-size array on the stack, nothing is ever
// allocated from a length the file supplied, offsets only increase, a box
// claiming to run past the end ends the walk, and a type that is not four
// printable ASCII characters ends it too. The worst a crafted file achieves is
// two eight-byte reads per box up to maxTopLevelBoxes — sixteen kibibytes, and
// no allocation at all.
func scanFaststart(ctx context.Context, r io.ReaderAt, size int64) (*bool, error) {
	var (
		offset   int64
		mdatSeen bool
	)

	for range maxTopLevelBoxes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := size - offset
		if remaining < boxHeaderSize {
			return nil, nil
		}

		// Sized for the 64-bit header so that boxLength can fill the extension
		// into the same array; only the first eight bytes are read here.
		var header [boxHeaderSize64]byte
		if _, err := r.ReadAt(header[:boxHeaderSize], offset); err != nil {
			return nil, fmt.Errorf("reading a box header: %w", err)
		}
		boxType := header[4:boxHeaderSize]
		if !printableBoxType(boxType) {
			return nil, nil
		}

		length, ok := boxLength(r, &header, offset, remaining)
		if !ok {
			return nil, nil
		}

		switch string(boxType) {
		case "moov":
			faststart := !mdatSeen
			return &faststart, nil
		case "mdat":
			mdatSeen = true
		}
		// INVARIANT: every length boxLength approves is at least boxHeaderSize,
		// so the offset strictly increases and no box can be visited twice. A
		// future arm returning zero would spin here until the cap and then report
		// nil, which is a wrong answer rather than a hang — the harder kind to
		// notice.
		offset += length
	}
	// The cap, reached: nil rather than false. Having passed an mdat is not
	// evidence that a moov exists further in.
	return nil, nil
}

// boxLength resolves the declared length of the box whose first eight bytes have
// already been read into header, reading the 64-bit extension into header[8:16]
// when there is one.
//
// It reports false for any length the walk cannot trust: a box smaller than its
// own header, a 64-bit length smaller than the sixteen-byte header carrying it,
// one too large to hold in an int64, one that claims to run past the end of the
// file, a 64-bit form with too few bytes left to hold its own header, and a
// failed read of that extension.
//
// A declared size of zero means "to the end of the file", which is legal for the
// last top-level box and is where a streamed mdat usually ends up.
func boxLength(r io.ReaderAt, header *[boxHeaderSize64]byte, offset, remaining int64) (int64, bool) {
	switch declared := int64(binary.BigEndian.Uint32(header[:4])); {
	case declared == 0:
		return remaining, true

	case declared == 1:
		if remaining < boxHeaderSize64 {
			return 0, false
		}
		if _, err := r.ReadAt(header[boxHeaderSize:boxHeaderSize64], offset+boxHeaderSize); err != nil {
			return 0, false
		}
		large := binary.BigEndian.Uint64(header[boxHeaderSize:boxHeaderSize64])
		if large < boxHeaderSize64 || large > math.MaxInt64 {
			return 0, false
		}
		length := int64(large)
		if length > remaining {
			return 0, false
		}
		return length, true

	// INVARIANT: 0 and 1 are sentinels rather than lengths, so this guard has to
	// stay below them. Hoisting it to the top of the switch turns every
	// runs-to-EOF box and every 64-bit box into a malformed one, and the walk
	// starts answering nil for files that are perfectly well formed.
	case declared < boxHeaderSize:
		return 0, false

	default:
		if declared > remaining {
			return 0, false
		}
		return declared, true
	}
}

// printableBoxType reports whether the four bytes look like a box type rather
// than like the middle of something else. Every type in the format is printable
// ASCII, so this is what stops the walk from stepping through the body of a file
// that is not MP4 at all — and it makes the nil answer for such a file a
// deliberate one.
func printableBoxType(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}
