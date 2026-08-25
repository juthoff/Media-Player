// The crafted fixture behind TestIntegrationProbeDecodeBound, in its own file
// because building it is unusually elaborate for this package's test helpers:
// every other hand-crafted layout in faststart_test.go is a handful of
// top-level box headers, where this one is a real, if minimal, moov tree.
//
// The fault it stages is narrow and deliberate: a stsd entry that names no
// avcC. mov.c reads geometry straight from a VisualSampleEntry's own width and
// height fields for a track whose sample entry it recognises, so leaving both
// at zero here is what keeps ffprobe's ordinary path from ever answering the
// question — the only source left is the bitstream, and avc1 without avcC has
// none of MPEG-4's length-prefixed framing to fall back on before it, so mov.c
// hands the demuxer the raw stream unmodified and lets a decoder read the
// start codes for itself. That combination is what forces
// avformat_find_stream_info to fall through to try_decode_frame.
//
// Everything else in the tree is boilerplate a real muxer would also write,
// kept to the smallest form each box's fixed layout allows: one track, one
// sample, one chunk.
//
// Worth the weight even though an ordinary, honestly-muxed file above the
// same ceiling turns out to be refused too (integration_test.go's
// TestIntegrationHonestOversizedFile) — that discovery does not make this
// fixture redundant, because the two prove different things. The honest file
// shows the bound bites where the container already knows its own geometry;
// this one is the sharper case, proving the bound bites on the path #206 was
// actually written against, where geometry is unknowable without a decode —
// and, once the frame is shrunk back inside budget, that the same path still
// admits a file rather than refusing everything that reaches it
// (TestIntegrationProbeAdmitsInsideBudget).
//
// Package media_test: box and concat come from media_test.go and ftyp from
// faststart_test.go, which is why nothing below computes a box length for
// itself.
package media_test

import "encoding/binary"

// zeroGeometryEntryType is the sample entry this fixture registers its track
// under. avc1 with no avcC child turned out to be enough on its own — see the
// file comment for what that leaves the demuxer holding. avc3, whose entry type
// announces in-band parameter sets rather than leaving them to be inferred,
// would have stated the same thing more explicitly and changes nothing here.
const zeroGeometryEntryType = "avc1"

// u32 renders a four-byte big-endian field, which is what every fixed-width
// field in an ISO/IEC 14496-12 box is.
func u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

// u16 is the same for a two-byte field — a sample entry's width and height
// among them, which is where this fixture's crafted zeros go.
func u16(v uint16) []byte {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, v)
	return b
}

// buildZeroGeometryMoov assembles the moov tree around one video track whose
// sample entry declares no width, no height and no avcC, and one sample of
// elementarySize bytes sitting at chunkOffset in the file that follows.
//
// Two-pass by construction rather than iterative: no box's size depends on the
// value stco carries, only its own payload does, so the same tree built twice
// — once to measure, once with the real offset — lands on an identical length
// both times. Callers rely on that: they measure with chunkOffset 0 first.
func buildZeroGeometryMoov(chunkOffset, elementarySize uint32) []byte {
	// Fixed-point, per ISO/IEC 14496-12: 0x00010000 is 1.0 in 16.16 (rate,
	// matrix a/d, and the sample entry's 72-dpi resolutions below), 0x0100 is
	// 1.0 in 8.8 (volume), and the matrix's third column is 2.30 — hence
	// 0x40000000 for unity there rather than 0x00010000. tkhd's own trailing
	// width/height pair is 16.16 too, unlike the sample entry's plain u16
	// pair further down, which is the crafted zero this fixture is for.
	mvhd := concat(
		u32(0), u32(0), u32(0), // version+flags, creation_time, modification_time
		u32(1000), u32(1000), // timescale, duration
		u32(0x00010000),     // rate
		u16(0x0100), u16(0), // volume, reserved
		u32(0), u32(0), // reserved x2
		u32(0x00010000), u32(0), u32(0), // matrix row 1
		u32(0), u32(0x00010000), u32(0), // matrix row 2
		u32(0), u32(0), u32(0x40000000), // matrix row 3
		u32(0), u32(0), u32(0), u32(0), u32(0), u32(0), // pre_defined x6
		u32(2), // next_track_ID
	)

	tkhd := concat(
		u32(0x00000007), // version+flags: enabled, in movie, in preview
		u32(0), u32(0),  // creation_time, modification_time
		u32(1),         // track_ID
		u32(0),         // reserved
		u32(1000),      // duration
		u32(0), u32(0), // reserved x2
		u16(0), u16(0), // layer, alternate_group
		u16(0), u16(0), // volume, reserved
		u32(0x00010000), u32(0), u32(0),
		u32(0), u32(0x00010000), u32(0),
		u32(0), u32(0), u32(0x40000000), // matrix
		u32(0), u32(0), // width, height — the crafted fault, carried here too
	)

	mdhd := concat(
		u32(0),         // version+flags
		u32(0), u32(0), // creation_time, modification_time
		u32(1000), u32(1000), // timescale, duration
		// 0x55c4 is "und": three ISO-639-2 letters, each minus 0x60, packed
		// five bits apiece into the low fifteen.
		u16(0x55c4), u16(0), // language "und", pre_defined
	)

	hdlr := concat(
		u32(0), u32(0), // version+flags, pre_defined
		[]byte("vide"),
		u32(0), u32(0), u32(0), // reserved x3
		[]byte{0}, // name: empty, null-terminated
	)

	vmhd := concat(u32(1), u16(0), u16(0), u16(0), u16(0)) // version+flags=1, graphicsmode, opcolor x3
	dref := concat(u32(0), u32(1), box("url ", u32(1)))    // one self-contained entry
	dinf := box("dinf", dref)

	// The sample entry itself. width and height are the crafted fault this
	// fixture exists to stage, and the absence of a child avcC box is the
	// other half of it — together they are what leaves geometry unanswered by
	// anything but a decode.
	avc1 := box(zeroGeometryEntryType, concat(
		make([]byte, 6), u16(1), // SampleEntry: reserved, data_reference_index
		u16(0), u16(0), // pre_defined, reserved
		u32(0), u32(0), u32(0), // pre_defined2 x3
		u16(0), u16(0), // width, height
		u32(0x00480000), u32(0x00480000), // horizresolution, vertresolution
		u32(0),           // reserved
		u16(1),           // frame_count
		make([]byte, 32), // compressorname
		u16(0x0018),      // depth
		u16(0xFFFF),      // pre_defined
	))
	stsd := box("stsd", concat(u32(0), u32(1), avc1))
	stts := box("stts", concat(u32(0), u32(1), u32(1), u32(1000)))
	stsc := box("stsc", concat(u32(0), u32(1), u32(1), u32(1), u32(1)))
	// The second field is sample_size, and zero is what makes the per-sample
	// table that follows authoritative; non-zero would mean every sample is
	// that long, and there would be no table to read a real size from.
	stsz := box("stsz", concat(u32(0), u32(0), u32(1), u32(elementarySize)))
	stco := box("stco", concat(u32(0), u32(1), u32(chunkOffset)))
	stbl := box("stbl", concat(stsd, stts, stsc, stsz, stco))

	minf := box("minf", concat(box("vmhd", vmhd), dinf, stbl))
	mdia := box("mdia", concat(box("mdhd", mdhd), box("hdlr", hdlr), minf))
	trak := box("trak", concat(box("tkhd", tkhd), mdia))
	return box("moov", concat(box("mvhd", mvhd), trak))
}

// buildZeroGeometryFixture lays out ftyp, the moov tree above and an mdat
// holding elementary verbatim, in that order — the ordinary, not-faststart
// layout, which is all this needs since nothing here tests Faststart.
//
// elementary is expected to be a raw H.264 Annex-B stream (start codes, SPS
// and PPS in-band) — the shape ffmpeg's own "-f h264" muxer writes, and the
// one an avcC-less avc1 track commits the demuxer to reading.
func buildZeroGeometryFixture(elementary []byte) []byte {
	// Pass one measures moov at a placeholder offset; nothing above sizes a
	// box from stco's value, only from its presence, so a second pass with
	// the real offset reproduces an identical length.
	measured := buildZeroGeometryMoov(0, uint32(len(elementary)))
	// +8 skips mdat's own header: stco carries the offset of the sample data
	// itself, not of the box holding it.
	mdatOffset := uint32(len(ftyp) + len(measured) + 8)
	moov := buildZeroGeometryMoov(mdatOffset, uint32(len(elementary)))
	if len(moov) != len(measured) {
		panic("buildZeroGeometryMoov: size changed between the two passes")
	}
	return concat(ftyp, moov, box("mdat", elementary))
}
