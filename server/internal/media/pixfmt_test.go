// Tests for internal/media's pixel-format arithmetic: samplesPerPixel,
// bytesPerSample and bytesPerPixel, which are what turn a pix_fmt name and a
// reported sample depth into the byte cost DecodableGeometry scales its budget
// by (#205).
//
// Package media rather than media_test, and it is the only file in this
// directory that is. All three subjects are unexported and there is no exported
// surface that reports a bytes-per-pixel figure — DecodableGeometry answers a
// verdict, not a number, so asserting the arithmetic through it would mean
// solving for the input from the answer and would only ever pin the handful of
// combinations the boundary happens to separate. The verdict itself is asserted
// from outside the package, in thumbnail_test.go's TestDecodableGeometry; this
// file is the table underneath it.
//
// The values are not this package's invention: they are what libavcodec
// allocates. A pix_fmt name states its chroma family and, where it has one, its
// storage depth, and a planar format above eight bits is held in a sixteen-bit
// word rather than packed to its true width — which is why every depth marker
// from nine to sixteen means two bytes and not some fraction between.
//
// Scenarios:
//  1. a pix_fmt name states how many samples a pixel costs — checks: the samples
//     returned and the ok flag, over every chroma family the table lists
//     (including the hardware-decode p210/p410 semi-planar forms #255 added),
//     for names carrying a depth suffix, for the two pairs whose prefixes could
//     shadow each other, for the four float32 families read as their non-float
//     counterpart's sample count, for a family with alpha that the table
//     deliberately does not list, for an unrecognized name and for the empty
//     string
//  2. a sample is one, two or four bytes, and the name decides before the
//     container does — checks: the bytes returned for a name with no depth
//     marker, for each shape of marker including the packed 48- and 64-bit
//     forms and the four-byte float32 forms #255 added, for a depth carried
//     only in bits_per_raw_sample on either side of the eight-bit line, for a
//     float32 name against a container reporting a bit count (which must not
//     double the suffix's own answer), for a nil, zero and negative depth, and
//     for a name and a container that disagree
//  3. the two combine into a cost per pixel, or into nothing at all — checks:
//     the bpp returned and the ok flag for the baseline, for ten-bit 4:2:0 by
//     name and by container, for ten-bit 4:4:4, for the eight-bytes-a-pixel
//     packed format maxDecodeAlloc's own comment is sized against, for
//     grayscale, for #255's p210/p410 and four float32 families, and that an
//     unrecognized name reports not-ok however deep it claims to be
//
// Out of scope:
//   - Whether a given bytes-per-pixel figure matches ffmpeg's real resident
//     size. That is a measurement against a build and a machine — #205 and #216
//     carry it — and this package's arithmetic is a ratio against a baseline,
//     which is exactly what makes it testable without one.
//   - ffmpeg's roughly two hundred pixel formats. The table is deliberately the
//     families a consumer library holds, and the scenarios above assert that
//     anything outside it reports not-ok rather than a guess.
package media

import (
	"math"
	"strconv"
	"testing"
)

// depth returns a pointer to a bits_per_raw_sample value, so that a table row
// can name one inline. The parameter is optional in ffprobe's output and so
// nilable here.
func depth(bits int64) *int64 { return &bits }

// TestSamplesPerPixel covers the chroma family a pix_fmt name states. See
// scenario 1 in the file header.
func TestSamplesPerPixel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		pixFmt      string
		wantSamples float64
		wantOK      bool
	}{
		{
			name:        "yuv420p, which nearly every file in a household is",
			pixFmt:      "yuv420p",
			wantSamples: 1.5,
			wantOK:      true,
		},
		{
			// The depth is not this function's business — it reads the family off
			// the front of the name and leaves the suffix to bytesPerSample. A
			// ten-bit 4:2:0 frame still costs 1.5 samples a pixel; what changed is
			// how large a sample is.
			name:        "yuv420p10le, where the depth belongs to the other function",
			pixFmt:      "yuv420p10le",
			wantSamples: 1.5,
			wantOK:      true,
		},
		{
			// The full-range sibling, and it needs its own table entry rather than
			// falling out of yuv420p's: the 'j' sits in the middle of the name, so
			// a prefix match on yuv420p does not reach it.
			name:        "yuvj420p, the full-range form, which no prefix of yuv420p matches",
			pixFmt:      "yuvj420p",
			wantSamples: 1.5,
			wantOK:      true,
		},
		{
			name:        "nv12, the semi-planar 4:2:0 a hardware decoder hands back",
			pixFmt:      "nv12",
			wantSamples: 1.5,
			wantOK:      true,
		},
		{
			name:        "p010le, which is 4:2:0 held ten bits deep",
			pixFmt:      "p010le",
			wantSamples: 1.5,
			wantOK:      true,
		},
		{
			name:        "yuv422p, which is two samples a pixel",
			pixFmt:      "yuv422p",
			wantSamples: 2,
			wantOK:      true,
		},
		{
			name:        "yuyv422, the packed 4:2:2 an old capture card writes",
			pixFmt:      "yuyv422",
			wantSamples: 2,
			wantOK:      true,
		},
		{
			name:        "uyvy422, the same packing in the other order",
			pixFmt:      "uyvy422",
			wantSamples: 2,
			wantOK:      true,
		},
		{
			// #255: absent from the table before this issue, so this row is the
			// difference between the correct answer and reporting not-ok at all.
			name:        "p210le, the semi-planar hardware-decode 4:2:2 form",
			pixFmt:      "p210le",
			wantSamples: 2,
			wantOK:      true,
		},
		{
			name:        "yuv444p, where no chroma is thrown away",
			pixFmt:      "yuv444p",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			name:        "yuv444p10le, the costliest format a consumer file plausibly carries",
			pixFmt:      "yuv444p10le",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			name:        "rgb24, three components and no subsampling",
			pixFmt:      "rgb24",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			// The first of the two shadowing pairs. rgb48le begins with "rgb4",
			// and so does nothing else in the table — but a table reordered to put
			// a shorter prefix first is exactly the kind of tidy that would make
			// this answer 4 through rgba. It does not, because rgb48 is listed
			// before rgba and because "rgba" is not a prefix of "rgb48le" anyway.
			name:        "rgb48le, which must not be read as the four-component rgba",
			pixFmt:      "rgb48le",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			// #255's semi-planar 4:4:4 counterpart to p210le above.
			name:        "p410le, the semi-planar hardware-decode 4:4:4 form",
			pixFmt:      "p410le",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			// #255: samplesPerPixel's answer for a float format is the same as
			// for its non-float counterpart — grayf32le costs one sample a pixel
			// exactly like gray does. Getting the sample four bytes wide instead
			// of one is bytesPerSample's job, covered in TestBytesPerSample below.
			name:        "grayf32le, which samplesPerPixel reads no differently than gray",
			pixFmt:      "grayf32le",
			wantSamples: 1,
			wantOK:      true,
		},
		{
			name:        "gbrpf32le, planar RGB at the same three samples as gbrp",
			pixFmt:      "gbrpf32le",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			name:        "rgba, which carries an alpha plane and so costs four",
			pixFmt:      "rgba",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			name:        "rgbaf32le, packed RGBA at the same four samples as rgba",
			pixFmt:      "rgbaf32le",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			name:        "gbrapf32be, planar RGBA at the same four samples as gbrap, other byte order",
			pixFmt:      "gbrapf32be",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			name:        "rgba64le, the eight-bytes-a-pixel form an uncompressed .mov can hold",
			pixFmt:      "rgba64le",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			// The second shadowing pair, and the one that would actually break:
			// gbrp is listed before gbrap, so a prefix match against gbrap10le
			// would answer 3 if the names overlapped. They do not — the fourth
			// character differs — and this row is what says so.
			name:        "gbrap10le, planar RGB with alpha, which gbrp must not claim first",
			pixFmt:      "gbrap10le",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			name:        "gbrp, planar RGB without it",
			pixFmt:      "gbrp",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			name:        "gray, one component and nothing else",
			pixFmt:      "gray",
			wantSamples: 1,
			wantOK:      true,
		},
		{
			name:        "gray10le, the same one component held deeper",
			pixFmt:      "gray10le",
			wantSamples: 1,
			wantOK:      true,
		},
		{
			// Listed, not absent: yuva420p is 4:2:0 with an alpha plane — one
			// full-resolution sample on top of the 1.5 the chroma family alone
			// costs — and its own entry catches it before any "yuv420p" prefix
			// could, since the two names first differ at the fourth byte.
			// Guessing 1.5 from the family it resembles would understate it by
			// two thirds, which is exactly why it has an entry of its own.
			name:        "yuva420p, four bytes short of matching yuv420p and priced on its own alpha plane",
			pixFmt:      "yuva420p",
			wantSamples: 2.5,
			wantOK:      true,
		},
		{
			name:        "yuva422p, the 4:2:2 alpha counterpart",
			pixFmt:      "yuva422p",
			wantSamples: 3,
			wantOK:      true,
		},
		{
			name:        "yuva444p, the 4:4:4 alpha counterpart and the costliest YUV family listed",
			pixFmt:      "yuva444p",
			wantSamples: 4,
			wantOK:      true,
		},
		{
			// Deliberately absent from the table, and this row is the assertion
			// that the absence is safe rather than a hole: a genuinely unlisted
			// sensor format reports unknown rather than being guessed at from
			// whatever it superficially resembles.
			name:   "a sensor format no consumer container carries",
			pixFmt: "bayer_bggr8",
		},
		{
			// The empty string is what reportedPixFmt already turns into a nil
			// pointer, so this is defence rather than a live path — but a table of
			// prefixes is one entry away from matching everything against it.
			name:   "the empty string, which matches no prefix rather than every one",
			pixFmt: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the samples returned by samplesPerPixel and its
			// ok flag.
			t.Parallel()

			samples, ok := samplesPerPixel(tc.pixFmt)
			if ok != tc.wantOK {
				t.Fatalf("samplesPerPixel(%q) reported ok=%t, want %t — an unrecognized format has "+
					"to be told apart from a recognized one, because the caller reads the first as "+
					"'assume the baseline' and never as grounds to refuse", tc.pixFmt, ok, tc.wantOK)
			}
			if !ok {
				// The samples returned alongside a false ok mean nothing, and
				// asserting on them would pin an implementation detail the caller
				// is documented never to read.
				return
			}
			if samples != tc.wantSamples {
				t.Errorf("samplesPerPixel(%q) = %v, want %v — this is the chroma family, and "+
					"getting it wrong scales the whole decode budget by the ratio of the two",
					tc.pixFmt, samples, tc.wantSamples)
			}
		})
	}
}

// TestBytesPerSample covers how wide one decoded component is, and which of the
// two sources says so. See scenario 2 in the file header.
func TestBytesPerSample(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		pixFmt           string
		bitsPerRawSample *int64
		want             float64
	}{
		{
			name:   "a name with no depth marker and a container that said nothing",
			pixFmt: "yuv420p",
			want:   1,
		},
		{
			name:   "ten bits little-endian, the commonest deep form",
			pixFmt: "yuv420p10le",
			want:   2,
		},
		{
			name:   "ten bits big-endian, which is the same storage width",
			pixFmt: "yuv420p10be",
			want:   2,
		},
		{
			// #255: p210le's "10le" is at the end of the name rather than
			// following a "p" marker of its own, but the suffix match does not
			// care where in the name it sits.
			name:   "p210le, whose ten-bit depth is read the same as any other name ending in 10le",
			pixFmt: "p210le",
			want:   2,
		},
		{
			// Nine bits is the smallest marker there is, and it is worth a row
			// because it is the one that proves the rule is "more than eight"
			// rather than "ten or more".
			name:   "nine bits, which is already two bytes because it will not fit in one",
			pixFmt: "yuv420p9le",
			want:   2,
		},
		{
			name:   "twelve bits",
			pixFmt: "yuv444p12le",
			want:   2,
		},
		{
			name:   "fourteen bits",
			pixFmt: "yuv422p14le",
			want:   2,
		},
		{
			name:   "sixteen bits, which is the widest a sample is held in",
			pixFmt: "yuv420p16le",
			want:   2,
		},
		{
			// The packed forms name their total rather than their per-component
			// width: rgb48 is three sixteen-bit components and rgba64 is four. A
			// rule that only looked for 9 through 16 would read both as eight-bit
			// and understate them by half.
			name:   "the packed 48-bit form, whose name states the pixel and not the sample",
			pixFmt: "rgb48be",
			want:   2,
		},
		{
			name:   "the packed 64-bit form, likewise",
			pixFmt: "rgba64le",
			want:   2,
		},
		{
			// #255: a float32 sample is twice as wide as anything deepPixFmtSuffixes
			// means by "deep" — four bytes, not two — which is why float32PixFmtSuffixes
			// is matched first rather than folded into that table.
			name:   "grayf32le, a four-byte float sample rather than a two-byte deep one",
			pixFmt: "grayf32le",
			want:   4,
		},
		{
			name:   "rgbaf32be, the other byte order",
			pixFmt: "rgbaf32be",
			want:   4,
		},
		{
			// #255: the precedence a float name has to hold against the container,
			// the same shape as the ten-bit-name-vs-eight-bit-container row below,
			// but the failure mode this guards against is different — a container
			// that reported a plausible bit count for a float format (32 does not
			// even appear on deepPixFmtSuffixes) must not be added on top of the
			// four bytes the suffix already established, or this would answer 6
			// instead of 4.
			name:             "grayf32le against a container reporting a bit count, which must not double-count",
			pixFmt:           "grayf32le",
			bitsPerRawSample: depth(32),
			want:             4,
		},
		{
			// The fallback: nothing in the name says how deep this is, so the
			// container's own figure is all there is to go on.
			name:             "a depth above eight carried only by the container",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(10),
			want:             2,
		},
		{
			name:             "nine bits from the container, one either side of the line",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(9),
			want:             2,
		},
		{
			name:             "eight bits from the container, which is the baseline",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(8),
			want:             1,
		},
		{
			// parseInt never produces either of these — it returns nil for
			// anything not strictly positive — but the value has been through a
			// database column by the time DecodableGeometry reads it, and a row
			// that came from somewhere else must not be read as deep.
			name:             "a zero depth, which no probe stores and a row could still hold",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(0),
			want:             1,
		},
		{
			name:             "a negative depth, likewise",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(-1),
			want:             1,
		},
		{
			name:             "an implausibly large depth, which is still just two bytes",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(math.MaxInt64),
			want:             2,
		},
		{
			// Precedence, and the two really do disagree on real files: a
			// ten-bit source encoded into an eight-bit stream, or the reverse.
			// The name wins because the name is what libavcodec allocates
			// against; bits_per_raw_sample is the source's precision, which is a
			// different fact about a different thing.
			name:             "a ten-bit name against a container claiming eight",
			pixFmt:           "yuv420p10le",
			bitsPerRawSample: depth(8),
			want:             2,
		},
		{
			// The reverse disagreement, which the fallback handles rather than
			// the suffix: an eight-bit storage format cannot become two bytes
			// because the source was deeper... except that it does, because
			// nothing in the name says otherwise and the container's figure is
			// then the only evidence there is. Over-estimating narrows the
			// budget, which is the direction to be wrong in.
			name:             "an eight-bit name against a container claiming twelve",
			pixFmt:           "nv12",
			bitsPerRawSample: depth(12),
			want:             2,
		},
		{
			// The depth is read off the name whether or not the family is one
			// this package recognizes — the two questions are independent, and
			// bytesPerPixel is where the unknown family stops the answer.
			name:   "a name the family table does not list, carrying a depth marker",
			pixFmt: "x2rgb10le",
			want:   2,
		},
		{
			name:   "the empty string, which carries no marker and reports the baseline",
			pixFmt: "",
			want:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the byte count bytesPerSample returns.
			t.Parallel()

			if got := bytesPerSample(tc.pixFmt, tc.bitsPerRawSample); got != tc.want {
				t.Errorf("bytesPerSample(%q, %s) = %v, want %v — this is the storage width one "+
					"component occupies, and reading a deep format as an eight-bit one halves "+
					"the cost the decode budget is scaled against",
					tc.pixFmt, showDepth(tc.bitsPerRawSample), got, tc.want)
			}
		})
	}
}

// TestBytesPerPixel covers the figure DecodableGeometry actually scales by. See
// scenario 3 in the file header.
func TestBytesPerPixel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		pixFmt           string
		bitsPerRawSample *int64
		wantBPP          float64
		wantOK           bool
	}{
		{
			// The baseline the whole budget is stated against: 1.5 bytes a pixel
			// is what maxDecodePixels' 113 MB measurement was taken on, so this
			// row is the one that fixes the scale everything else is a ratio of.
			name:    "eight-bit 4:2:0, which is the baseline",
			pixFmt:  "yuv420p",
			wantBPP: 1.5,
			wantOK:  true,
		},
		{
			name:    "ten-bit 4:2:0 by name, which is twice the baseline",
			pixFmt:  "yuv420p10le",
			wantBPP: 3,
			wantOK:  true,
		},
		{
			// The same answer reached the other way round, which is the whole
			// point of consulting bits_per_raw_sample at all: a file whose
			// pix_fmt is silent about depth costs exactly as much as one whose
			// name says it.
			name:             "ten-bit 4:2:0 by container, which must cost the same",
			pixFmt:           "yuv420p",
			bitsPerRawSample: depth(10),
			wantBPP:          3,
			wantOK:           true,
		},
		{
			name:    "eight-bit 4:2:2",
			pixFmt:  "yuv422p",
			wantBPP: 2,
			wantOK:  true,
		},
		{
			// #205's own measurement, at four times the baseline: this is the
			// frame the issue clocked at roughly 304 MB resident on a machine
			// with a gigabyte to serve a film from at the same time.
			name:    "ten-bit 4:4:4, the 304 MB frame #205 was opened on",
			pixFmt:  "yuv444p10le",
			wantBPP: 6,
			wantOK:  true,
		},
		{
			// Eight bytes a pixel, which is the figure maxDecodeAlloc's own doc
			// comment sizes its ceiling against — 4096x2160 in this format is
			// 70,778,880 bytes in a single allocation. The two constants are
			// derived from the same arithmetic, and this row is where it is
			// stated rather than assumed.
			name:    "sixteen-bit RGBA, the costliest form maxDecodeAlloc is sized against",
			pixFmt:  "rgba64le",
			wantBPP: 8,
			wantOK:  true,
		},
		{
			name:    "grayscale, which is cheaper than the baseline",
			pixFmt:  "gray",
			wantBPP: 1,
			wantOK:  true,
		},
		{
			name:    "deep grayscale, which is still under the baseline",
			pixFmt:  "gray16le",
			wantBPP: 2,
			wantOK:  true,
		},
		{
			// #255's own rows: two chroma families the table was missing (p210,
			// p410) and four it already listed but silently mis-costed at a
			// quarter of their real weight, because their prefix ("gray", "gbrp",
			// "gbrap", "rgba") matched before bytesPerSample knew to read the
			// "f32le"/"f32be" suffix as four bytes rather than one.
			name:    "p210le, 4:2:2 always-ten-bit: two samples at two bytes",
			pixFmt:  "p210le",
			wantBPP: 4,
			wantOK:  true,
		},
		{
			name:    "p410be, 4:4:4 always-ten-bit: three samples at two bytes, the same as yuv444p10le",
			pixFmt:  "p410be",
			wantBPP: 6,
			wantOK:  true,
		},
		{
			name:    "grayf32le, one sample at four bytes — a quarter of this before #255",
			pixFmt:  "grayf32le",
			wantBPP: 4,
			wantOK:  true,
		},
		{
			name:    "gbrpf32be, planar RGB at four bytes a sample",
			pixFmt:  "gbrpf32be",
			wantBPP: 12,
			wantOK:  true,
		},
		{
			name:    "gbrapf32le, planar RGBA at four bytes a sample",
			pixFmt:  "gbrapf32le",
			wantBPP: 16,
			wantOK:  true,
		},
		{
			name:    "rgbaf32be, packed RGBA at four bytes a sample, the same cost as gbrapf32",
			pixFmt:  "rgbaf32be",
			wantBPP: 16,
			wantOK:  true,
		},
		{
			// Not-ok rather than expensive, and the depth cannot change that. The
			// caller reads a false ok as "assume the baseline", so a format
			// nobody recognized costs a process that is already bounded by
			// ExtractMemoryLimit and -max_pixels rather than costing a household
			// a picture it could have had.
			name:             "an unrecognized format claiming sixteen bits, which is still unknown",
			pixFmt:           "bayer_bggr16le",
			bitsPerRawSample: depth(16),
		},
		{
			name:   "the empty string",
			pixFmt: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bpp returned by bytesPerPixel and its ok
			// flag.
			t.Parallel()

			bpp, ok := bytesPerPixel(tc.pixFmt, tc.bitsPerRawSample)
			if ok != tc.wantOK {
				t.Fatalf("bytesPerPixel(%q, %s) reported ok=%t, want %t — DecodableGeometry reads a "+
					"false ok as 'leave the budget where it was', so the two answers are not "+
					"interchangeable", tc.pixFmt, showDepth(tc.bitsPerRawSample), ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if bpp != tc.wantBPP {
				t.Errorf("bytesPerPixel(%q, %s) = %v, want %v — the decode budget is scaled by "+
					"exactly this number against a baseline of %v, so an error here moves the "+
					"ceiling by the same ratio",
					tc.pixFmt, showDepth(tc.bitsPerRawSample), bpp, tc.wantBPP, baselineBytesPerPixel)
			}
		})
	}
}

// showDepth renders an optional bits_per_raw_sample for a failure message, so
// that "no depth reported" and "a depth of zero" read differently in one.
func showDepth(bits *int64) string {
	if bits == nil {
		return "nil"
	}
	return strconv.FormatInt(*bits, 10)
}
