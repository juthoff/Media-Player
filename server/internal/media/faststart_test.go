// Tests for the box walk behind Info.Faststart: whether the moov atom precedes
// the media data, read out of the file's own top-level box headers.
//
// ffprobe does not report where moov sits, so this is the one thing the package
// reads for itself, and the one place it parses bytes the household did not
// write. Every scenario therefore holds the ffprobe document constant and varies
// only the file, which is the opposite of probe_test.go.
//
// The layouts are built byte by byte rather than muxed by ffmpeg, because half
// of them are malformed on purpose and no muxer will produce those. The three
// answers are distinct and all three are asserted: true and false describe a
// layout that exists, nil means there was none to describe.
//
// Package media_test: see media_test.go, which holds the box builders and the
// fake ffprobe used below.
//
// Scenarios:
//  1. a well-formed file reports where its moov sits — checks: Info.Faststart
//     for moov before mdat, for the ftyp/wide/mdat/moov layout an Apple muxer
//     writes, for a free box in between, for a 64-bit mdat, and for a file with
//     no mdat at all
//  2. a file the walk cannot trust reports nothing rather than guessing —
//     checks: Info.Faststart for an mdat with no moov behind it, an empty file,
//     a header cut short, a box smaller than its own header, a 64-bit length
//     smaller than its own header, a 64-bit box with too few bytes left to hold
//     that header at all, a 64-bit length too large to hold in an int64, a
//     64-bit length claiming to run past the end of the file, a type that is not
//     four printable characters, and a 32-bit box claiming to run past the end
//     of the file
//  3. the walk is bounded — checks: Info.Faststart for a file whose moov sits
//     behind more boxes than the walk will read
//  4. the walk only runs for the container it describes — checks:
//     Info.Faststart for a Matroska document over a file whose bytes are a
//     valid faststart MP4 layout
//
// Out of scope:
//   - Everything else in Info, which probe_test.go covers. The scenarios here
//     assert one field.
//   - Reading inside a box. The walk never does, which is what keeps a crafted
//     file to a bounded number of eight-byte reads.
package media_test

import (
	"encoding/binary"
	"math"
	"testing"
)

// rawBox builds a box with a length field this test chooses, so that a malformed
// one can be expressed. box, box64 and boxToEOF in media_test.go build the
// well-formed cases.
func rawBox(size uint32, typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], size)
	copy(out[4:8], typ)
	return append(out, payload...)
}

// rawBox64 builds a 64-bit box whose largesize this test chooses, for the case
// where that length is smaller than the header carrying it.
func rawBox64(largesize uint64, typ string, payload []byte) []byte {
	out := make([]byte, 16, 16+len(payload))
	binary.BigEndian.PutUint32(out[:4], 1)
	copy(out[4:8], typ)
	binary.BigEndian.PutUint64(out[8:16], largesize)
	return append(out, payload...)
}

// ftyp is the brand box every MP4 opens with. Its contents do not matter to a
// walk that only reads headers, so one plausible value serves every layout.
var ftyp = box("ftyp", []byte("isomiso2avc1mp41"))

// repeatBoxes builds n eight-byte boxes of the given type, for the scenario
// about how far the walk will read.
func repeatBoxes(typ string, n int) []byte {
	out := make([]byte, 0, n*8)
	for range n {
		out = append(out, box(typ, nil)...)
	}
	return out
}

// TestFaststart drives the box walk through Probe. See the file header for the
// scenario list.
func TestFaststart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		document string
		layout   []byte
		want     *bool
	}{
		{
			name:   "moov ahead of the media data is what lets playback start immediately",
			layout: concat(ftyp, box("moov", []byte("metadata")), box("mdat", []byte("media"))),
			want:   ptr(true),
		},
		{
			name:   "the ftyp, wide, mdat, moov layout an Apple muxer writes is not faststart",
			layout: concat(ftyp, box("wide", nil), box("mdat", []byte("media")), box("moov", []byte("metadata"))),
			want:   ptr(false),
		},
		{
			name:   "a free box between the two does not change the answer",
			layout: concat(ftyp, box("free", make([]byte, 32)), box("moov", []byte("metadata")), box("mdat", []byte("media"))),
			want:   ptr(true),
		},
		{
			name: "a 64-bit mdat is skipped by its large length, not by its 32-bit one",
			// The 32-bit field reads 1 here, so a walk that trusted it would step
			// forward by nothing and never reach the moov behind it.
			layout: concat(ftyp, box64("mdat", make([]byte, 64)), box("moov", []byte("metadata"))),
			want:   ptr(false),
		},
		{
			name:   "a file that is nothing but metadata is trivially faststart",
			layout: box("moov", []byte("metadata")),
			want:   ptr(true),
		},
		{
			name: "media data with no metadata behind it describes no layout",
			// A box declaring length zero runs to the end of the file, so nothing
			// can follow it. There is no moov, and false would assert a position
			// for one that is not there.
			layout: concat(ftyp, boxToEOF("mdat", []byte("media"))),
			want:   nil,
		},
		{
			name:   "an mdat with no moov anywhere reports nothing",
			layout: concat(ftyp, box("mdat", []byte("media"))),
			want:   nil,
		},
		{
			name:   "an empty file reports nothing",
			layout: nil,
			want:   nil,
		},
		{
			name:   "a header cut short reports nothing",
			layout: []byte{0x00, 0x00, 0x00, 0x20, 'f'},
			want:   nil,
		},
		{
			name: "a box smaller than its own header ends the walk",
			// Three bytes cannot hold the eight-byte header the length is measured
			// from, so advancing by it would move backwards into the header.
			layout: concat(rawBox(3, "ftyp", nil), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name:   "a 64-bit length smaller than its own header ends the walk",
			layout: concat(rawBox64(8, "mdat", make([]byte, 32)), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name: "a 64-bit box with too few bytes left to hold that header ends the walk",
			// Twelve bytes in total: enough for the eight-byte header that
			// announces the 64-bit form, and four short of the sixteen the real
			// length would have to be read out of. Reading it anyway is how a
			// truncated file would hand the walk a length nobody wrote.
			layout: rawBox(1, "mdat", make([]byte, 4)),
			want:   nil,
		},
		{
			name: "a 64-bit length too large to hold in an int64 ends the walk",
			// The one length that is not merely wrong but unrepresentable.
			// Converting it would wrap to a negative offset, and the walk would
			// then step backwards through bytes it has already read.
			layout: concat(rawBox64(math.MaxUint64, "mdat", make([]byte, 32)), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name: "a 64-bit length claiming to run past the end of the file is not followed",
			// The 64-bit twin of the 32-bit case below, and it needs its own
			// row: the two lengths are read from different places and checked
			// against remaining by different arms.
			layout: concat(rawBox64(1<<30, "mdat", make([]byte, 32)), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name: "a type that is not four printable characters ends the walk",
			// This is what stops the walk stepping through the body of a file that
			// is not MP4 at all, and it is why such a file answers nil deliberately
			// rather than by accident.
			layout: concat(rawBox(16, "\x00\x01\x02\x03", make([]byte, 8)), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name: "a box claiming to run past the end of the file is not followed",
			// A length taken on trust here is how a crafted file would move the
			// walk somewhere it never read.
			layout: concat(rawBox(1<<20, "ftyp", []byte("short")), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name: "a moov behind more boxes than the walk will read is not found",
			// Two thousand against a thousand-box cap. A file whose metadata is
			// that far in is not one worth reading to the end of.
			layout: concat(ftyp, repeatBoxes("free", 2000), box("moov", []byte("metadata"))),
			want:   nil,
		},
		{
			name:     "a container that is not MP4 is never walked, whatever its bytes look like",
			document: probeJSON(mkvFormat, h264Stream, aacStream),
			layout:   concat(ftyp, box("moov", []byte("metadata")), box("mdat", []byte("media"))),
			want:     nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.Faststart, and that a layout the walk
			// refuses to read never fails the probe.
			t.Parallel()

			document := tc.document
			if document == "" {
				document = minimalMP4JSON
			}
			fake := newFake(t, fakeOptions{stdout: document})

			root, rel := mediaFile(t, "Manitu.mp4", tc.layout)
			got, err := fake.prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion: an unreadable "+
					"box layout is a nil field, not a broken file", err)
			}
			if !equal(got.Faststart, tc.want) {
				t.Errorf("Info.Faststart = %s, want %s", show(got.Faststart), show(tc.want))
			}
		})
	}
}
