package media

import "strings"

// pixFmtChromaFamilies maps a small set of pix_fmt name prefixes ffmpeg
// emits for consumer video to the number of samples one pixel costs once
// chroma subsampling is accounted for: 1 for grayscale, 1.5 for 4:2:0, 2 for
// 4:2:2, 2.5/3/4 for 4:2:0, 4:2:2 and 4:4:4 with an alpha plane added, 3 for
// 4:4:4 and planar RGB without one, 4 for RGBA and other four-component
// packed forms. Fractional because the figure is an average over the planes
// — 4:2:0 holds one luma sample per pixel and one chroma pair per four of
// them, and an alpha plane adds one full-resolution sample on top of
// whichever chroma family it rides on.
//
// This is not an enumeration of ffmpeg's roughly two hundred pixel formats —
// only the families a consumer media library actually contains, plus their
// alpha-bearing counterparts. Those earn their place deliberately rather than
// as an afterthought: yuva444p is 8 bytes/pixel once ten-bit, the same figure
// maxDecodeAlloc's own comment sizes rgba64 against, and it is exactly the
// format ProRes 4444 decodes into — reachable through the same MP4-family
// whitelist as everything else here, so leaving it unlisted would leave the
// single most expensive real format at the unscaled ceiling #205 exists to
// narrow.
//
// A family that is genuinely missing stays missing rather than being
// approximated by the one it resembles: reading an unlisted format as the
// family it looks closest to would understate its real cost, where leaving
// it out only forgoes a narrowing that was never load-bearing. See
// bytesPerPixel for what "missing" resolves to.
//
// samplesPerPixel scans this in order and takes the first prefix that fits,
// so an entry beginning with another entry's whole name would have to precede
// it. None does: the depth markers that make names like yuv420p10le longer
// are read separately, by bytesPerSample, and never appear here, and no alpha
// variant added above shares a prefix with its non-alpha counterpart —
// "yuva420p" and "yuv420p" first differ at the fourth byte.
//
// A prefix does reach names outside the table, and that direction is safe by
// the same argument: "gray" matches grayf32le, "gbrp" matches gbrpf32le,
// "gbrap" matches gbrapf32le and "rgba" matches rgbaf32le, each a four-byte
// float format sharing its non-float counterpart's chroma family — one
// grayscale sample, three planar-RGB samples, four with alpha. What used to
// go wrong here was reading each as a one-byte sample instead of a four-byte
// one; bytesPerSample now corrects that from the suffix, so the family
// entries above only ever need to state samples per pixel and never the
// sample's own width.
//
// p210 and p410 are the semi-planar hardware-decode-oriented counterparts of
// yuv422p and yuv444p — 4:2:2 and 4:4:4 respectively, always ten-bit.
// "p210le"/"p210be" and "p410le"/"p410be" end in "10le"/"10be" exactly like
// any other ten-bit name, so once their chroma family is listed here,
// bytesPerSample reads their depth the same way it reads everyone else's.
var pixFmtChromaFamilies = []struct {
	// prefix is matched against the front of a pix_fmt name by samplesPerPixel.
	prefix string
	// samples is that prefix's samples per pixel, averaged over the planes.
	samples float64
}{
	{"yuv420p", 1.5}, {"yuvj420p", 1.5}, {"nv12", 1.5}, {"nv21", 1.5}, {"p010", 1.5}, {"p016", 1.5},
	{"yuv422p", 2}, {"yuvj422p", 2}, {"nv16", 2}, {"yuyv422", 2}, {"uyvy422", 2}, {"p210", 2},
	{"yuv444p", 3}, {"yuvj444p", 3}, {"nv24", 3}, {"gbrp", 3}, {"rgb24", 3}, {"bgr24", 3}, {"rgb48", 3}, {"bgr48", 3}, {"p410", 3},
	{"gray", 1}, {"grey", 1},
	{"yuva420p", 2.5}, {"yuva422p", 3}, {"yuva444p", 4},
	{"rgba", 4}, {"bgra", 4}, {"argb", 4}, {"abgr", 4}, {"gbrap", 4}, {"ayuv", 4},
}

// deepPixFmtSuffixes are the depth markers ffmpeg appends to a pix_fmt name
// once it stores more than eight bits per component: the widths it actually
// defines between nine and sixteen, plus the forty-eight- and sixty-four-bit
// packed forms a three- or four-component sixteen-bit format carries, which
// name the whole pixel rather than one sample of it. Each appears in both
// byte orders because ffmpeg names one for every format wider than a byte;
// there is no bare "10" spelling for this to match.
//
// Every one of them means two bytes per sample rather than one — a format
// above eight bits is always held in a sixteen-bit word internally, never
// packed to its true width, so nine bits and twelve cost the same to decode.
//
// bytesPerSample matches these as suffixes, which is what lets one entry
// serve every chroma family: "10le" catches yuv420p10le and yuv444p10le
// alike, and what differs between those two is read off the front of the name
// by a table of its own.
//
// The last four are the odd ones out: "48le"/"48be" and "64le"/"64be" name
// the whole pixel of a packed three- or four-component format, not one
// sample of it, and they read as two bytes per sample here only because the
// arithmetic happens to agree with pixFmtChromaFamilies — 48÷8 bits ÷ 3
// samples and 64÷8 bits ÷ 4 samples both land on two. A further whole-pixel
// width added here has to be checked against its own samples-per-pixel
// figure first, not assumed to divide out the same way.
var deepPixFmtSuffixes = []string{
	"9le", "9be", "10le", "10be", "12le", "12be", "14le", "14be", "16le", "16be",
	"48le", "48be", "64le", "64be",
}

// float32PixFmtSuffixes are the suffixes ffmpeg appends to grayf32, gbrpf32,
// gbrapf32 and rgbaf32 — its four-byte-per-sample floating-point formats, in
// both byte orders. bytesPerSample matches these ahead of deepPixFmtSuffixes
// and returns four rather than two: a float sample is twice as wide as
// anything "deep" means there, and letting a float name fall through to that
// table (or further, to bitsPerRawSample) would cost it half or all of the
// difference.
var float32PixFmtSuffixes = []string{"f32le", "f32be"}

// samplesPerPixel reads the chroma family off a pix_fmt name, as samples per
// pixel averaged over the planes.
//
// The first prefix in pixFmtChromaFamilies that fits wins, and ok is false
// when none does — the answer for a format outside the families that table
// deliberately lists, which is not the same as a format that is cheap.
func samplesPerPixel(pixFmt string) (samples float64, ok bool) {
	for _, family := range pixFmtChromaFamilies {
		if strings.HasPrefix(pixFmt, family.prefix) {
			return family.samples, true
		}
	}
	return 0, false
}

// bytesPerSample reads how many bytes one decoded component occupies: four
// for a float32 format, two for anything else wider than eight bits, one for
// eight bits or fewer. It prefers a suffix ffmpeg encodes into pixFmt itself,
// since that names the storage width libavcodec actually allocates;
// bitsPerRawSample — the source's own precision, which can differ from how
// it is stored — is only consulted when pixFmt carries neither suffix.
//
// "Carries no suffix" is read as "states nothing" rather than as "states
// eight-bit," even though a bare yuv420p is unambiguously eight-bit in
// ffmpeg's own naming. That reading is deliberately more cautious than the
// name alone requires: it is what lets a bitsPerRawSample that disagrees with
// an unmarked name — a real report of a source deeper than its storage
// format's bare name would suggest — still narrow the budget, on the same
// logic that governs unknown pixFmt everywhere else in this package: a wrong
// "cheaper than it is" costs a process already bounded elsewhere, and a wrong
// "more expensive than it is" only costs a thumbnail. An explicit suffix is
// never overridden this way — the name wins there, exactly as documented
// above — because a name that does state a width is no longer ambiguous for
// this function to be cautious about.
//
// Unlike samplesPerPixel it has no unknown answer, and needs none: a name
// carrying no marker, with nothing reported alongside it, is the eight-bit
// baseline that nearly every file in a household is. The one case worth
// telling apart — a format nothing recognized at all — is caught a step
// above, in bytesPerPixel, before any of this is multiplied into a budget.
//
// A nil, zero or negative bitsPerRawSample all read as "not reported" rather
// than as a shallow sample. parseInt stores only positive values, so the last
// two describe a row that came from somewhere other than a probe.
func bytesPerSample(pixFmt string, bitsPerRawSample *int64) float64 {
	for _, suffix := range float32PixFmtSuffixes {
		if strings.HasSuffix(pixFmt, suffix) {
			return 4
		}
	}
	for _, suffix := range deepPixFmtSuffixes {
		if strings.HasSuffix(pixFmt, suffix) {
			return 2
		}
	}
	if bitsPerRawSample != nil && *bitsPerRawSample > 8 {
		return 2
	}
	return 1
}

// bytesPerPixel estimates how many bytes libavcodec allocates per pixel for
// a frame decoded in pixFmt, corrected by bitsPerRawSample where pixFmt's
// own name does not already say. ok is false when pixFmt is empty or
// unrecognized by samplesPerPixel — callers must read that as "assume the
// baseline," never as grounds to refuse; see DecodableGeometry.
//
// It counts the picture's own samples and nothing else: not the line
// alignment a decoder pads each row to, not the reference frames held behind
// the one being returned, not the demuxer's buffers. So it is sound as a
// ratio against baselineBytesPerPixel — twice the baseline really is about
// twice the cost, which is all DecodableGeometry asks of it — and is not a
// figure for how much memory a decode will take. What bounds that total is
// ExtractMemoryLimit, from outside the process.
//
// The samples <= 0 guard below has no live case today — every row in
// pixFmtChromaFamilies is at least 1 — but it is what keeps a future zero or
// negative entry from reaching DecodableGeometry as a division by zero: a
// bpp of zero would scale the budget to +Inf, and converting that to an int
// is implementation-defined in Go, meaning a dev machine and the Pi could
// disagree about whether the result admits everything or refuses everything.
// Failing closed here instead is what makes that divergence unreachable.
func bytesPerPixel(pixFmt string, bitsPerRawSample *int64) (bpp float64, ok bool) {
	samples, ok := samplesPerPixel(pixFmt)
	if !ok || samples <= 0 {
		return 0, false
	}
	return samples * bytesPerSample(pixFmt, bitsPerRawSample), true
}
