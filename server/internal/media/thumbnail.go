package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

const (
	// defaultExtractBinary is what NewThumbnailer looks for on PATH when
	// ThumbnailOptions.Binary is empty. The add-on image ships ffmpeg, which is
	// where both this and defaultBinary come from.
	defaultExtractBinary = "ffmpeg"

	// defaultExtractTimeout bounds one extraction. Longer than
	// defaultProbeTimeout because the work is different in kind: a probe reads a
	// header, while this seeks into the file and decodes a frame, which over a
	// congested SMB link means pulling real data across. Still short enough that
	// a wedged mount costs a scan a minute per file rather than the whole night.
	defaultExtractTimeout = 60 * time.Second

	// maxImage bounds the JPEG ffmpeg writes. A frame scaled to thumbnailWidth
	// is tens of kilobytes; two mebibytes is room for a pathological one and
	// still small enough that thumbnailing cannot be made to swap the Pi.
	maxImage = 2 << 20

	// thumbnailWidth is the width every thumbnail is scaled to, in pixels. The
	// height follows the source's aspect ratio.
	//
	// It is a grid tile rather than a poster: the image is a frame out of the
	// film, so it is as wide as the film is. 640 is enough for a tile on a
	// retina display and small enough that a library of several thousand costs
	// tens of megabytes on the Pi's SSD rather than gigabytes.
	thumbnailWidth = 640

	// thumbnailQuality is the -q:v the MJPEG encoder is given, on its 2 (best)
	// to 31 (worst) scale. Five is visually clean at this size while keeping a
	// frame well inside maxImage.
	thumbnailQuality = 5

	// thumbnailOffsetFraction is how far into the runtime the frame is taken
	// from, as issue #8 specifies: roughly a tenth.
	//
	// Far enough in to be past a distributor card, a black lead-in or an opening
	// title, and not so far as to spoil anything. It is deliberately a fraction
	// rather than a fixed number of seconds, so that a 22-minute episode and a
	// three-hour film are both sampled somewhere representative.
	thumbnailOffsetFraction = 0.1

	// maxDecodePixels is the largest frame this package will ask a decoder to
	// build, in pixels: 4096x2160, which is DCI 4K.
	//
	// The number is a memory budget rather than a taste in formats. The
	// deployment target is a Pi 4 with one gigabyte that may be range-serving a
	// film while this runs, and every consumer format is inside this bound; what
	// falls outside is either 8K, which that machine could not play in any
	// case, or a file whose header is describing something it does not
	// contain. This paragraph is about the extraction side, where "could not
	// play anyway" is still the whole story — a missing thumbnail costs
	// nothing else. probeArgs carries the identical ceiling for the same
	// reason and at a very different cost; see #206's paragraphs in doc.go
	// and this file's own note below.
	//
	// Read carefully what this converts to in bytes, because a pixel count is not
	// one. libavcodec compares width times height against it and never multiplies
	// by bytes per pixel, so bit depth and chroma subsampling are the file's to
	// pick. Measured when this was written, on a development host rather than the
	// Pi, at 4096x2160 with the argv thumbnailArgs builds: an ordinary 8-bit 4:2:0
	// file peaks around 113 MB of resident size, and a 10-bit 4:4:4 one around
	// 304 MB. Both move with the ffmpeg build and the machine, and #205 is where
	// they are re-derived — including against the target hardware, which this
	// was not. Both are admitted, and against the Pi's one gigabyte the second
	// alone would be roughly a third of it.
	//
	// So on its own this bounds only the pathological case — the header
	// claiming a geometry no consumer file has — and not the
	// expensive-but-legitimate one. Two things narrow that residual now.
	// ExtractMemoryLimit's RLIMIT_AS ceiling, applied outside this argv by
	// internal/memlimit (#212), counts the sum a pixel count cannot see; it
	// is measured against the build the add-on ships (#216), and it is a
	// backstop rather than a decision — it kills a process already running
	// rather than skipping one. The decision itself
	// is DecodableGeometry, below, which is byte-aware on the extraction
	// side: it scales this same pixel ceiling down by pix_fmt and bit depth
	// before a process is ever forked, using the 113/304 MB pair above as
	// its own reference point (#205).
	//
	// -max_pixels itself stays exactly this number, unscaled, on both argv
	// this constant reaches. That is deliberate rather than an oversight: on
	// the extraction side it is now a redundant backstop behind
	// DecodableGeometry's decision, not the primary defense, and on the probe
	// side there is no pix_fmt to scale by yet — probing is how pix_fmt gets
	// discovered, so probeArgs cannot gate on information it does not have
	// until after the process it would gate exits. If a bound this generous
	// is ever wrong there it will be because 8K stopped being exotic, and the
	// symptom will be a title with no picture rather than anything worse —
	// which is the direction to be wrong in, for this side. probeArgs is
	// wrong in the harder direction once the same file trips its identical
	// ceiling: the 8K file that costs this package a thumbnail costs the
	// probe the title (#206).
	maxDecodePixels = 4096 * 2160

	// baselineBytesPerPixel is the reference DecodableGeometry scales its
	// byte-aware budget against, in bytes per pixel averaged over the planes:
	// an eight-bit 4:2:0 frame, which is 1.5 samples of one byte each and is
	// the format maxDecodePixels' own doc comment measures at roughly 113 MB
	// resident for a 4096x2160 frame. Scaling down from maxDecodePixels for
	// anything costlier than this, and never up for anything cheaper, is what
	// keeps that constant a ceiling rather than a floor.
	//
	// So this is what "the pixel budget" is denominated in, and moving it
	// moves every file rather than the deep ones. Lower it and an ordinary
	// 4:2:0 file — the overwhelming majority of a household's library — is
	// bounded below the pixel ceiling it has always been admitted at, taking
	// thumbnails away from files that work; raise it and every deeper format
	// is granted more pixels than the measurement behind maxDecodePixels
	// supports. It is a property of the format the measurement was taken on,
	// not a tuning knob, and it moves when that measurement is re-derived.
	baselineBytesPerPixel = 1.5

	// maxDecodeAlloc bounds any single allocation made through libavutil's
	// allocator, in bytes.
	//
	// Ninety-six mebibytes, and the number is set by the largest frame a real file
	// carries inside the pixel budget rather than by the commonest one. Not the
	// widest the budget admits arithmetically: -max_pixels bounds the product
	// alone, and alignment is what a decoder adds on top of it — H.264 pads
	// height to a multiple of sixteen plus two further lines, so a degenerate
	// 8847360x1 pads out past this ceiling and lands in #210.
	//
	// A DCI 4K yuv420p frame is around thirteen megabytes, but the planes of a
	// packed format are one allocation: at eight bytes per pixel — rgba64 or
	// ayuv64, which an uncompressed track inside a .mov can carry — 4096x2160 is
	// 70,778,880 bytes in a single block. A ceiling under that number would refuse
	// a frame maxDecodePixels admitted, which is a worse fault than the exhaustion
	// it guards against and a harder one to place: ffmpeg reports the refusal as a
	// demuxing error and exits zero, so Extract reads no start-of-image marker and
	// returns ErrNoFrame — the same answer a seek past the end of the stream
	// gives, which is a different problem with a different fix. isAllocCeilingRefusal
	// tells the two apart from the shape of ffmpeg's stderr and Extract wraps
	// ErrExtractAllocCeiling around ErrNoFrame when it recognizes this one (#210).
	//
	// What it is really there for is the allocation sites a pixel count does not
	// reach. It is a bound on absurdity rather than a tight budget; -max_pixels
	// is what actually holds the decode, and this catches a block sized from
	// something the file said.
	maxDecodeAlloc = 96 << 20

	// ThumbnailRecipe names the parameters above, and is what a caller folds
	// into a derived image identifier so that changing any of them invalidates
	// every cached image by construction.
	//
	// It is a hand-written version rather than a rendering of the constants: the
	// values are what it stands for, not what it is, and a recipe that changed
	// only because a comment moved would rescan a household's whole library for
	// nothing. Bump it when the frame this package produces would look
	// different.
	//
	// Which is narrower than "when the argv changes", and the difference is the
	// whole reason to be careful. A flag that decides which files yield a frame
	// at all — a whitelist, a resource bound — changes no pixel of any frame
	// that decodes cleanly, so bumping for one would re-extract every title in
	// every household to arrive at byte-identical images. A stream selector is
	// not always in that category, because which stream -map targets decides
	// which pixels the frame is made of: two files that both decode cleanly
	// under the old rule and the new one can still end up with different
	// pictures, if the two rules pick different streams for them.
	//
	// The precedent, so that this is not re-argued from scratch each time:
	// -threads, -filter_threads, -max_pixels and -max_alloc were all added to a
	// shipped jpeg-v1 without bumping it, for #195 — none of them touch which
	// stream gets decoded. -map 0:V:0 is not precedent for skipping a bump
	// either, and for the opposite reason: it was part of jpeg-v1 as first
	// written, when there was no cache yet to invalidate. jpeg-v2 is the first
	// change to -map's own rule with a cache already live, replacing "the
	// first stream ffmpeg finds that is not an attached picture" with "the
	// exact stream the probe already selected" (#207) — a file where the two
	// disagreed had its cached thumbnail made from the wrong stream, silently,
	// and only a bump replaces it.
	ThumbnailRecipe = "jpeg-v2"

	// mp4FamilyDemuxers is the -format_whitelist every run over a media file
	// carries, a frame's and a subtitle track's alike: the one demuxer name
	// ffmpeg gives the whole MP4 family. One constant rather than a literal at
	// each argv, so the two cannot drift apart; thumbnailArgs' own comment on
	// the flag says how the list relates to library.IndexedContainers.
	mp4FamilyDemuxers = "mov,mp4,m4a,3gp,3g2,mj2"
)

// ExtractMemoryLimit is the RLIMIT_AS ceiling a caller passes as
// ThumbnailOptions.MemoryLimit when it wants #212's aggregate bound without
// deriving its own value. Nothing applies it by default — an unset
// MemoryLimit runs ffmpeg directly. It is the extraction-side counterpart of
// ProbeMemoryLimit, and cmd/mediaserver's real caller passes this constant
// rather than a literal, the same way.
//
// Six hundred and forty mebibytes, measured the way ProbeMemoryLimit is — see
// its comment for the harness, the builds and the start-up floor (240 MiB on
// the add-on's ffmpeg 5.1, 312 on Ubuntu 24.04's 6.1). The costliest
// extractions measured are a frame from a three-hour film, whose sample index
// the mov demuxer builds on open — 400 MiB on 5.1, 448 on 6.1 — and from
// #212's sixty-four-stream 4K file: 368 MiB on 5.1, 504 on 6.1. The single
// pictures DecodableGeometry still admits cost less — HEVC at the full 8-bit
// budget and at the halved 10-bit one, 320 MiB on 5.1, at most 464 on 6.1.
// One and a quarter times 6.1's need, rounded up to a
// multiple of 64 MiB, gives this number; 5.1 alone would have allowed 512, and
// the extra 128 is so a newer base image's ffmpeg is not refused at the edge.
// 6.1 does not fail consistently near its need — an extraction can pass at
// one ceiling, fail at a higher one and pass again — which is a second reason
// not to sit close to it. TestIntegrationMemoryLimitAdmitsRealisticMultiTrack
// holds the margin over start-up.
//
// The add-on now ships Debian trixie's ffmpeg 7.1 (#1434). Its figures assume
// the memlimit trampoline's MALLOC_ARENA_MAX=1 (#1555): ffmpeg 7 decodes on
// several threads, and without that cap glibc's per-thread arenas lift 7.1 to
// 616 MiB for the 8-bit HEVC picture. With it the costliest extraction on 7.1
// is the three-hour film's 448 MiB, the HEVC pictures 360 and 352, the
// sixty-four-stream file 624, and 1.25 times the costliest real need still
// rounds up to less than this constant. Those are the Docker Desktop figures
// of 2026-12-08; the Pi gave the same, to the MiB, on 2026-12-12 (#10).
//
// Kept as its own constant rather than shared with ProbeMemoryLimit
// because the two are scaled by different concurrency, not by the same
// physical decode cost the way maxDecodePixels and maxDecodeAlloc are shared:
// defaultThumbnailConcurrency is 1 against defaultProbeConcurrency's 2, and
// the extraction pass never overlaps the probe pass (scanner/reconcile.go's
// scanRoot runs them strictly in sequence), so this constant's worst case is
// itself alone, never itself plus two of ProbeMemoryLimit. The subtitle
// conversion pass (#607) runs after both, under the same concurrency and this
// same ceiling, on the same argument.
const ExtractMemoryLimit = 640 << 20

// ExtractableContainer reports whether a container name is one Extract can grab
// a frame from.
//
// It exists so a caller can decide before forking rather than after failing.
// thumbnailArgs whitelists the MP4 family, so an extraction from anything else
// is refused by ffmpeg every time — and because a caller decides a thumbnail is
// already done by finding a cached file, a refusal leaves nothing behind and is
// retried on the next scan and every scan after it. A library holding one
// Matroska behind an .mp4 name would pay a process and two warnings for it for
// ever — this package logs ffmpeg's complaint and internal/scanner logs the
// failure that came of it.
//
// A nil container is not extractable: it means a row nobody has probed, which
// has nothing to say about what is in the file.
//
// DecodableGeometry reads nil the other way round, and the two are not an
// oversight to be tidied. A container is the file's own claim about what it is,
// so having made none it has failed the question; a geometry is a number about
// how large a frame would be, and having given none it has said nothing about
// whether that number is dangerous.
//
// The name is the one internal/media reports in Info.Container. For the MP4
// family that is taken from the file's own extension rather than from ffprobe's
// demuxer name, so this answers for the file the index holds rather than for
// whatever a resolved path turned out to be — and outside the family Container
// carries the demuxer's name verbatim, which is what makes a Matroska behind an
// .mp4 name answer false here rather than passing on its extension.
//
// It is therefore narrower than the whitelist the argv carries, and deliberately
// so. An operator who adds .mov or .3gp to scan.extensions gets files this
// server indexes and plays, whose demuxer ffmpeg would accept, but whose
// Container reads "unknown" because containerFromExtension allowlists the two
// the contract names — and they go without pictures rather than being extracted.
// That is the price of one list, library.IndexedContainer's, serving as both
// the served-field allowlist and this test, and it costs a thumbnail rather
// than correctness.
func ExtractableContainer(container *string) bool {
	return container != nil && library.IndexedContainer(*container)
}

// DecodableGeometry reports whether a frame of the given size is one this
// package will ask a decoder to build.
//
// The counterpart of ExtractableContainer, and it exists for the same reason: a
// caller can decide before forking rather than after failing, and the number it
// decides against belongs to the package that runs ffmpeg. The argv carries the
// same bound, so a file that gets past this is still refused at the decoder —
// this is what keeps a file whose header is honest about being oversized from
// costing a process at all.
//
// The two read the same stream by construction, and a caller is what makes
// that hold rather than anything checked here: width, height, pixFmt and
// bitsPerRawSample have to come from Info's fields as selectStream set them,
// and thumbnailArgs' own -map has to be built from the matching
// Info.VideoStreamIndex — the same probe-selected stream all the way through,
// never one this package or ffmpeg picks again on its own. Before #207 the
// two disagreed instead: this answered for the stream selectStream preferred
// while -map 0:V:0 asked ffmpeg to decode the first non-attached-picture
// stream in file order, and a file could carry a small default stream beside
// a large one, or a large one the probe discarded as artwork, admitted here
// and decoded there.
//
// The two are asked in different terms, because the evidence differs. A
// container names itself honestly or the file is not what it claims; a geometry
// is whatever the header says, and a header can say anything. So this answers
// for what the index was told, and -max_pixels answers for what the bitstream
// turns out to hold.
//
// Unknown geometry is decodable, which inverts ExtractableContainer's reading of
// nil and is deliberate. A container that reported no frame size has said
// nothing about how large one is, and refusing on that silence would withdraw
// pictures from files that work today; the decoder's own bound is what covers
// the case. Do not make the two predicates agree on nil — they are answering
// opposite questions about it.
//
// A zero or negative dimension is read the same way and for the same reason. It
// is not a small frame, it is a number that cannot be one, so it carries no more
// information about the real size than a missing one does — and -max_pixels
// still sees whatever the bitstream turns out to hold.
//
// pixFmt and bitsPerRawSample are Info.PixFmt and Info.BitsPerRawSample as
// the probe reported them for that same stream — the storage format a frame
// decodes into, and the source's own sample depth — and they are what turn a
// bound on pixels into a bound on bytes. They scale the admitted geometry
// down for a format the pixel count alone would flatter, so that a deeper or
// less subsampled frame is admitted at fewer pixels for the same byte cost,
// against the 113/304 MB pair maxDecodePixels' own comment measures. They
// never scale it up: an ordinary eight-bit 4:2:0 file is admitted at exactly
// the pixel ceiling it always was, and no format is ever granted more than
// maxDecodePixels however cheap it is.
//
// Nil or unrecognized pixFmt leaves the budget there too, read the same
// permissive way as an unknown geometry: a format this package's small table
// does not list costs a process that is already bounded by ExtractMemoryLimit
// and -max_pixels, so the wrong direction to err in here is withholding a
// picture this could have made, not admitting a frame it should not have. A
// caller with a depth and no format therefore gets the unscaled ceiling —
// bitsPerRawSample narrows nothing on its own, because a sample width says
// nothing about how many samples a pixel is. It is consulted only where
// pixFmt's own name does not already state the storage width, since the name
// is what libavcodec allocates against.
func DecodableGeometry(width, height *int, pixFmt *string, bitsPerRawSample *int64) bool {
	if width == nil || height == nil {
		return true
	}
	// Taken before the division below, which a zero height would panic on — and
	// a negative one would send through a negative quotient, refusing rather
	// than admitting. Probe stores only positive pairs, so this is about a row
	// that came from somewhere else.
	//
	// The height half is the whole of the effect. A non-positive width already
	// returns true through the comparison below, since the quotient cannot be
	// negative once the height is positive; it is named here for symmetry with
	// the sentence above, not because removing it would change an answer.
	if *width <= 0 || *height <= 0 {
		return true
	}
	// budgetPixels only ever shrinks from maxDecodePixels: a nil, unrecognized
	// or no-costlier-than-baseline pixFmt leaves it exactly where it started,
	// so every caller that predates pix_fmt awareness sees the identical
	// answer it always did. Named for the unit it is in, in a file whose whole
	// argument is that a pixel count and a byte count are not the same thing.
	budgetPixels := maxDecodePixels
	if pixFmt != nil {
		if bpp, ok := bytesPerPixel(*pixFmt, bitsPerRawSample); ok {
			// bpp is never <= 0 here — bytesPerPixel's own guard fails closed
			// to ok=false first — so this division cannot reach +Inf or the
			// implementation-defined int conversion that would follow it.
			if scaled := int(float64(maxDecodePixels) * baselineBytesPerPixel / bpp); scaled < budgetPixels {
				budgetPixels = scaled
			}
		}
	}
	// Division rather than *width**height <= budgetPixels, which a hostile
	// header wraps: MaxInt by MaxInt is 1 as an int, and would be admitted.
	// Truncation costs nothing here — for positive integers w <= floor(B/h) is
	// true exactly when w*h <= B, so this admits the same pairs the product
	// would, boundary included.
	return *width <= budgetPixels/(*height)
}

// jpegMagic is the start-of-image marker every JPEG begins with. It is what
// separates a frame from the nothing ffmpeg writes when it exits cleanly having
// decoded none — see Extract.
var jpegMagic = []byte{0xFF, 0xD8, 0xFF}

// isAllocCeilingRefusal reports whether stderr carries the shape a
// thumbnailArgs -max_alloc refusal leaves behind, as opposed to an ordinary
// seek landing past the end of the stream.
//
// libavutil's allocator has no channel for "I refused this on purpose" — a
// cap violation makes av_malloc return NULL exactly the way real ENOMEM
// under memory pressure does, and the caller that logs it writes the same
// strerror text, "Cannot allocate memory", glued into an otherwise ordinary
// demuxing or decoding error line: observed verbatim at a 64 MiB ceiling
// against a 4096x2160 b64a .mov as
// "[in#0/mov,mp4,m4a,3gp,3g2,mj2] Error during demuxing: Cannot allocate memory".
// ffmpeg then exits 0 having written no frame, the identical outcome a
// container that overstates its own duration produces — so requiring both
// substrings, rather than "Cannot allocate memory" alone, is what keeps this
// from firing on stderr that says nothing about an allocation at all.
//
// It is a heuristic on wording, not proof of the cap, and says so rather
// than claiming more: the #206 probe-side analogue notes that this exact
// string is also what a genuine out-of-memory condition produces, which this
// function cannot rule out from the text alone. Getting that distinction
// right would need ffmpeg to report why av_malloc returned NULL, which it
// does not. What this buys is narrower and still worth having — telling
// "something here looks like an allocation was refused" apart from "there
// was nothing wrong with the allocator, the stream just ended" (#210).
func isAllocCeilingRefusal(stderr []byte) bool {
	s := string(stderr)
	return strings.Contains(s, "Cannot allocate memory") &&
		(strings.Contains(s, "demuxing") || strings.Contains(s, "decoding"))
}

// ThumbnailOptions configures NewThumbnailer.
type ThumbnailOptions struct {
	// Binary is the ffmpeg executable. Empty means "ffmpeg", found on PATH. A
	// value containing a separator is used as the path directly.
	Binary string
	// Timeout bounds one call to Extract end to end. Zero or negative selects
	// defaultExtractTimeout.
	Timeout time.Duration
	// Logger receives what an extraction could not do but did not fail over —
	// ffmpeg's diagnostics, which name probeDescriptorPath rather than the file
	// and stop here anyway, because nothing will serve a client a sentence whose
	// wording the ffmpeg build chooses. Required.
	Logger *slog.Logger
	// MemoryLimit bounds the total virtual memory one ffmpeg run may use, on
	// the same terms as media.Options.MemoryLimit: zero disables the
	// trampoline entirely, rather than selecting a default the way a
	// non-positive Timeout does, and cmd/mediaserver passes
	// ExtractMemoryLimit, so the shipped server extracts through it. See that
	// field's own comment for the two preconditions a nonzero value carries —
	// the caller answering memlimit.Dispatch, and enforcement being
	// linux-only.
	MemoryLimit uint64
	// SkipArgvSelfCheck is ThumbnailOptions' counterpart to
	// media.Options.SkipArgvSelfCheck — see that field's own comment for what
	// it disables, why, and which two fake-binary test harnesses in this
	// repository set it. False, which every real deployment wants, runs
	// every one of NewThumbnailer's construction-time checks — the argv one,
	// the descriptor one, and, when MemoryLimit is nonzero, the
	// memory-ceiling one; cmd/mediaserver never sets this.
	SkipArgvSelfCheck bool
	// RunAs is the identity every ffmpeg child runs as, on Options.RunAs'
	// terms: the self-checks included, nil for none.
	RunAs *Identity
}

// Thumbnailer grabs a single frame out of a media file by running ffmpeg.
//
// It is safe for concurrent use, on the same terms and at the same cost as
// Prober: it holds no mutable state, and every call gets its own process and its
// own file handle. The cost is higher here — decoding a frame is not reading a
// header — so the caller bounding how many run at once matters more, not less.
//
// The binary is resolved once, by NewThumbnailer, for the reason New resolves
// ffprobe once: a deployment without ffmpeg should be one failure at startup
// rather than one per file, and a mid-scan change to PATH must not alter what a
// scan means.
type Thumbnailer struct {
	// binary is the resolved absolute path to ffmpeg.
	binary string
	// timeout bounds one extraction.
	timeout time.Duration
	// logger receives the diagnostics that do not become errors.
	logger *slog.Logger
	// trampoline is what every extraction execs through, resolved once by
	// NewThumbnailer from ThumbnailOptions.MemoryLimit — see
	// Prober.trampoline. The zero value execs ffmpeg directly.
	trampoline trampoline
	// runAs is a copy of ThumbnailOptions.RunAs, nil for none.
	runAs *Identity
	// postersUnavailable is whether NewThumbnailer's poster self-check found
	// this ffmpeg cannot run a poster graph (#87). The zero value composes, so
	// a Thumbnailer whose check was skipped runs every poster it is given.
	postersUnavailable bool
}

// NewThumbnailer resolves the ffmpeg binary and returns a Thumbnailer that uses
// it.
//
// It returns an error wrapping ErrExtractUnavailable when there is no such
// binary. That is the deployment's problem rather than any file's, and it is a
// milder one than a missing ffprobe: a server with no ffmpeg indexes its library
// normally and generates no thumbnails, where a server with no ffprobe cannot
// index at all. A nil Options.Logger is a programming error and comes back as a
// plain error.
//
// Once a binary is resolved, NewThumbnailer runs it once more, against a
// synthetic self-test frame rather than any file from the library, proving it
// accepts thumbnailArgs' own resource bounds — -threads, -filter_threads,
// -max_pixels and -max_alloc, the four flags #195 added — before a scan is
// ever started. A rejection returns an error wrapping ErrExtractArgvRejected
// instead of a Thumbnailer that looks usable and is not: an ffmpeg old enough,
// or built without a filter one of those flags touches, would otherwise reject
// every extraction it is ever given identically, which the scanner logs as a
// warning and otherwise ignores — every title in the library silently losing
// its thumbnail, one warning line per file per scan, forever (issue #208). See
// verifyExtractArgv for what the check runs and why it is narrower than
// thumbnailArgs itself, and ThumbnailOptions.SkipArgvSelfCheck for the only
// callers that should ever disable it.
//
// NewThumbnailer then runs a second, distinct self-check: that the resolved
// binary can actually open a file handed to it at /dev/fd/3, the fixed
// operand every real extraction uses in place of the file's own path. A
// rejection returns an error wrapping ErrExtractDescriptorUnusable. Only a
// failure to open that operand is a rejection — what the check hands over is
// a throwaway file holding no media, so a refusal of its content is the
// expected answer and construction proceeds on it.
//
// The counterpart to New's own descriptor check, and the milder half of it in
// the way the argv pair already divides: a deployment whose /dev/fd does not
// resolve loses every title its thumbnail here, where on the probe side it
// loses every title its row (issue #324). Construction is also the only place
// this package catches it — Extract does not recognise the same failure at
// runtime the way Probe does, for the reason
// ErrExtractDescriptorUnusable's own comment gives. See
// verifyExtractDescriptor for what it runs.
//
// Third, it runs the two poster compositions over a staged PNG and JPEG
// (verifyPosterArgv). That one does not refuse construction: an ffmpeg that
// cannot compose a poster still grabs every frame. A failure is one WARN line
// naming ffmpeg's own diagnostic, and the Thumbnailer it returns composes no
// posters (ComposesPosters, ErrPosterUnavailable) rather than failing each one
// every scan (#87).
//
// When ThumbnailOptions.MemoryLimit is nonzero, NewThumbnailer runs a last
// self-check, New's own memory-ceiling check's counterpart: that the
// resolved binary can still start once the memory-limit trampoline is
// added, not merely under a direct exec. thumbnailArgs' argv is already
// proven acceptable directly by the first check above, so a failure that
// appears only once the trampoline is added can only be the configured
// RLIMIT_AS ceiling. A rejection returns an error wrapping
// ErrExtractMemoryCeilingUnusable (issue #329).
//
// All of these checks are gated by the same ThumbnailOptions.SkipArgvSelfCheck.
// See verifyExtractMemoryCeiling for what the last runs. This process's own
// executable is resolved on the same terms New states for its own: after
// the other three checks, outside their gate, and degrading to no ceiling
// rather than refusing construction when it fails — which leaves the ceiling
// check nothing to prove, so it does not run either
// (resolveTrampolineSelf).
func NewThumbnailer(opts ThumbnailOptions) (*Thumbnailer, error) {
	binary, runAs, err := resolveBinary(opts.Logger, opts.Binary, defaultExtractBinary, ErrExtractUnavailable, opts.RunAs)
	if err != nil {
		return nil, err
	}
	postersUnavailable := false
	if !opts.SkipArgvSelfCheck {
		if err := verifyExtractArgv(context.Background(), binary, opts.Logger, runAs); err != nil {
			return nil, err
		}
		if err := verifyExtractDescriptor(context.Background(), binary, opts.Logger, runAs); err != nil {
			return nil, err
		}
		if err := verifyPosterArgv(context.Background(), binary, opts.Logger, runAs); err != nil {
			// err says what ffmpeg refused; the message says what follows.
			opts.Logger.Warn("no poster will be composed until restart; seasons and series keep the covers they have",
				"error", err)
			postersUnavailable = true
		}
	}

	// After the checks above, not before, for the reason New gives at
	// the same step: a degraded-ceiling ERROR line belongs only to a
	// constructor that is going to succeed. Outside the SkipArgvSelfCheck
	// gate for the same reason too — the Thumbnailer below needs its
	// trampoline either way.
	tr, err := armTrampolineSelf(opts.MemoryLimit, opts.Logger, subsystemExtractions, opts.RunAs, opts.SkipArgvSelfCheck,
		func(tr trampoline) error {
			return verifyExtractMemoryCeiling(context.Background(), tr, binary, opts.Logger, runAs)
		})
	if err != nil {
		return nil, err
	}

	return &Thumbnailer{
		binary:             binary,
		timeout:            timeoutOr(opts.Timeout, defaultExtractTimeout),
		logger:             opts.Logger,
		trampoline:         tr,
		runAs:              runAs,
		postersUnavailable: postersUnavailable,
	}, nil
}

// Binary returns the resolved ffmpeg path, so that a startup log line can record
// which one a scan will use.
func (t *Thumbnailer) Binary() string { return t.binary }

// Extract grabs one frame from a file and returns it as JPEG bytes.
//
// The file is named the way Probe names it and for the same reason: rootPath is
// the library root's absolute mount point, relPath the slash-relative path
// beneath it, taken separately because this package opens the file beneath that
// root. duration is the runtime the probe read, which fixes how far in the frame
// is taken from. streamIndex is Info.VideoStreamIndex as the probe recorded it —
// the caller has no video stream to hand this if that was nil, on the same rule
// isCoverArt states, and should not call Extract at all in that case.
//
// Nothing is written to disk here. ffmpeg is given no output path and writes the
// image to its standard output, so the one process in this system that parses
// bytes nobody here wrote cannot create a file anywhere — where the image ends
// up is the caller's decision and the caller's syscall.
//
// An error means there is no thumbnail for this file, which costs that file its
// image and nothing else. It is one of:
//
//   - *ExtractError, matched with errors.As, when ffmpeg ran and refused the file
//   - ErrNoFrame, when ffmpeg exited cleanly having written nothing — wrapping
//     ErrExtractAllocCeiling too, still matched by errors.Is(err, ErrNoFrame),
//     when stderr carries the shape isAllocCeilingRefusal recognizes as a
//     -max_alloc refusal rather than an ordinary past-EOF seek (#210)
//   - ErrNotRegularFile, when something other than a regular file stands where
//     the walk saw one — the last component of relPath, or a component above it
//     that has become a symbolic link out of the library root or a
//     non-directory; see Probe's own documentation for how these are folded
//     into one sentinel (issue #96 for the link, #326 for the non-directory)
//   - ErrExtractTooLarge, when ffmpeg wrote more than the cap allows
//   - ErrExtractInterrupted, when a signal killed it before it could exit
//   - ErrExtractMemoryLimitFailed, when ThumbnailOptions.MemoryLimit is set and
//     the trampoline could not apply its ceiling or could not start ffmpeg at
//     all, so nothing ever read this file
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the extraction outlived the timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, a negative stream index, a duration that names no frame, or an
//     ffmpeg that could not start
//
// No error it returns names the file, on the rule the package comment states.
// ffmpeg glues its input argument into every one of its own diagnostics —
// probeDescriptorPath these days, never the file's own path — and those are
// logged here regardless and go no further.
func (t *Thumbnailer) Extract(ctx context.Context, rootPath, relPath string, duration time.Duration, streamIndex int) ([]byte, error) {
	// The root and the stored form, checked as Probe checks them and for
	// storedName's reason: the value has been through a database, and a corrupt
	// row should be a refusal rather than a syscall.
	name, err := storedName(rootPath, relPath)
	if err != nil {
		return nil, err
	}
	// streamIndex has been through the same database and the same rule applies:
	// a negative one names no stream ffmpeg's -map could resolve, and refusing
	// it here is what stops a corrupt row from being retried, once per scan,
	// against an -map argument no file ever satisfies.
	if streamIndex < 0 {
		return nil, errors.New("media: a non-negative video stream index is required")
	}
	offset, err := thumbnailOffset(duration)
	if err != nil {
		return nil, err
	}
	// Never reaches ffmpeg's argv any more — thumbnailArgs hands it
	// probeDescriptorPath instead — so this is kept only for what a caller
	// cannot get from the descriptor alone: a name to attach to the
	// diagnostic logged below.
	path := filepath.Join(rootPath, name)

	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	// Opened here and held for the run, exactly as Probe does. The open is what
	// states the policy — a regular file, inside the root, that cannot park
	// this call on a named pipe — and the descriptor it returns is what run
	// hands ffmpeg directly, so there is no path left for a substitution to
	// win a window against.
	file, _, err := openInRoot(rootPath, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	stdout, stderr, runErr := t.run(ctx, file, offset, streamIndex)

	// The terminus for ffmpeg's diagnostics: it names its input argument —
	// probeDescriptorPath, not the file's own path — in all of them, and
	// nothing downstream of this package may see a path in any case. Only the
	// first line, because a library of broken files would otherwise fill the
	// add-on's journal.
	if diagnostics := firstLine(stderr.String()); diagnostics != "" {
		t.logger.WarnContext(ctx, "ffmpeg reported a problem", "path", path, "output", diagnostics)
	}

	if runErr != nil {
		return nil, ffmpegExit(runErr, t.trampoline)
	}

	// After the exit status, on the same precedence Probe uses: a file ffmpeg
	// refused should report that it was refused, not that its output was long.
	if stdout.overflow {
		return nil, ErrExtractTooLarge
	}
	// A clean exit is not proof of an image. ffmpeg exits 0 having written
	// nothing when the seek lands past the end of the stream — which a container
	// overstating its duration produces — so the output is checked for the JPEG
	// start-of-image marker rather than assumed. Without this the caller caches a
	// zero-byte file, and because the identifier is derived and stable, nothing
	// ever regenerates it.
	image := stdout.Bytes()
	if !bytes.HasPrefix(image, jpegMagic) {
		// A clean exit with no frame has two causes this package can tell
		// apart from stderr's shape, and only one of them: the seek landed
		// past the end of the stream, or thumbnailArgs' own -max_alloc
		// ceiling refused an allocation the decode tried to make (#210). The
		// distinction is logged at a level above the generic diagnostic
		// above so an operator scanning the journal for "why does this title
		// have no picture" is not left reading the identical ErrNoFrame line
		// for two different problems that want opposite responses — raising
		// maxDecodeAlloc fixes one and does nothing for the other.
		if isAllocCeilingRefusal(stderr.Bytes()) {
			t.logger.WarnContext(ctx, "ffmpeg produced no frame because of an allocation-ceiling refusal",
				"path", path, "maxDecodeAlloc", maxDecodeAlloc)
			return nil, fmt.Errorf("%w: %w", ErrNoFrame, ErrExtractAllocCeiling)
		}
		return nil, ErrNoFrame
	}
	// Cloned so the frame is all the caller retains: stdout's own slice would
	// pin a backing array grown toward maxImage for tens of kilobytes.
	return bytes.Clone(image), nil
}

// thumbnailOffset returns how far into a file the frame is taken from.
//
// A duration that names no frame is refused rather than clamped to zero. The
// caller has a probed runtime or it has nothing, and a nil duration reaching
// here would otherwise cache frame zero — a black lead-in or a distributor card
// on most titles — under an identifier that says the thumbnail is done.
func thumbnailOffset(duration time.Duration) (time.Duration, error) {
	if duration <= 0 {
		return 0, errors.New("media: a positive duration is required to place a frame")
	}
	return time.Duration(float64(duration) * thumbnailOffsetFraction), nil
}

// thumbnailArgs builds the argv every extraction runs, and like probeArgs it
// names no file: -i takes operand, the /dev/fd/N value for the file the
// caller has already opened, and on probeArgs' own terms it must be one this
// package derived from a descriptor index rather than anything a filename
// could reach. Thumbnailer.run satisfies that by passing what attachDescriptor
// returned for the file it just attached — see that function's own comment
// for why deriving it there, rather than each run method separately trusting
// the probeDescriptorPath constant to still name the right index, is what
// keeps thumbnailArgs' input in step with cmd.ExtraFiles (issue #325).
// verifyExtractDescriptor satisfies it the same way, one level removed: it
// hands runDescriptorSelfCheck a closure over thumbnailArgs, which that
// function calls with the operand its own attachDescriptor call derived, not
// with the constant. Nothing a library's layout could influence reaches this
// command line either way. The safety argument this comment used to make for
// a joined absolute path — that ffmpeg consumes the -i operand positionally,
// so it can never be read as an option however it begins, and that an
// absolute path cannot be read as a protocol specification — therefore
// defends nothing untrusted any longer. It is recorded for the reason
// probeArgs keeps its own now-vestigial --: it is what would have to hold
// again the day this takes a real path.
//
// -protocol_whitelist file did not go vestigial with it, and it is read the
// other way round now: operand carries no scheme, so the input is opened
// through the file protocol like any other path and dropping "file" would
// refuse every extraction outright. What the flag rules out is a demuxer
// reaching the network on a URI named inside the file's own bytes — see
// -format_whitelist below.
//
// -ss precedes -i deliberately. Before the input it is an input option and the
// demuxer seeks to the keyframe at that point; after it, ffmpeg decodes the
// whole file up to the offset and throws it away — the difference between one
// seek and reading a gigabyte across SMB for a single frame. Reading through a
// descriptor path costs nothing there: what stands behind /dev/fd/3 is the
// regular file openInRoot fstat'd, so the input is as seekable as the name
// would have been.
//
// -nostdin because this process has a standard input and ffmpeg would read it.
// -map targets streamIndex, the caller's selected video track — see the -map
// line below for why an absolute stream number rather than ffmpeg's own
// first-video-not-cover-art rule — and -frames:v 1 stops after one.
//
// -format_whitelist is -protocol_whitelist's other half. The protocol
// whitelist decides what ffmpeg may open; this decides what it may demux, which
// matters because the demuxer is chosen by content rather than by extension: a
// file the household wrote can be an ffconcat script or an HLS playlist whatever
// it is named, and either would name further paths of its own. probeArgs
// deliberately does the opposite and narrows nothing, because ADR 0005 requires
// a Matroska behind an .mp4 name to be recorded with a reason a human can act
// on — so the probe has to demux it to find out. An extraction owes nobody that
// explanation, so it can refuse everything outside the family this server
// plays.
//
// The output is "-", meaning standard output, which is what keeps ffmpeg from
// writing anywhere on this machine's disk. -f image2 has to be given explicitly
// because there is no filename for ffmpeg to infer the muxer from.
//
// Deliberately not carrying probeArgs' -max_streams. This argv also runs
// avformat_find_stream_info and would pay the identical per-stream cost a
// many-track file forces there — but nothing reaches here that has not
// already probed cleanly, and a probe is where a many-track file is refused
// (#206, #212). The count this child can be handed is bounded by the ceiling
// that gate already enforces, transitively rather than by a second flag.
func thumbnailArgs(offset time.Duration, streamIndex int, operand string) []string {
	return []string{
		// Changing anything below that alters how a frame looks — the scale, the
		// quality, the offset, the pixel format — means bumping ThumbnailRecipe.
		// Nothing enforces it, and forgetting is silent and permanent: the
		// identifier does not move, so every scan finds the old frame with a stat
		// and no file is ever regenerated.
		//
		// A flag that only decides which files yield a frame does not: the
		// whitelists and the resource bounds below leave every frame that is
		// still produced byte-identical, and bumping for one would re-extract a
		// household's whole library to arrive back where it started. -map is the
		// one exception below, on ThumbnailRecipe's own comment: which stream it
		// names decides which pixels the frame is made of, not merely whether
		// one is made at all.
		//
		// Not merely quiet: ffmpeg prints a build banner to stderr at the default
		// level, and any stderr at all is treated as a warning worth logging. A
		// chattier level means one warning per file in a scan.
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		// The filtergraph gets one thread too. -threads holds the decoder;
		// this holds the scale filter, which would otherwise spawn one per core
		// and leave "one extraction at a time" meaning one process rather than
		// one core.
		"-filter_threads", "1",
		"-protocol_whitelist", "file",
		// The demuxer is chosen by content, not by extension, so a file the
		// household wrote can be an ffconcat script or an HLS playlist whatever
		// it is named — and either would have ffmpeg open further paths of its
		// own choosing. The protocol whitelist keeps those on this filesystem;
		// this keeps them from being opened at all.
		//
		// probeArgs deliberately does not narrow the format this way, and the
		// difference is a duty rather than an oversight: ADR 0005 requires a
		// Matroska behind an .mp4 name to be reported with a reason a human can
		// act on, so the probe has to demux it to find out. An extraction owes
		// nobody an explanation — a failure costs a picture and nothing branches
		// on why — so it can refuse everything but the family this server plays.
		// Demuxer names rather than extensions, and this one string is the whole
		// MP4 family — which is why m4v does not appear in it and is still
		// accepted: ffprobe reports exactly this name for an .m4v file. So the
		// list moves with library.IndexedContainers, which
		// media.ExtractableContainer answers from, but not by copying it:
		// admitting a container there needs the demuxer that reads it named
		// here, and the two vocabularies do not line up term for term.
		"-format_whitelist", mp4FamilyDemuxers,
		// -threads and -max_pixels stand before -i and must stay there. Both are codec
		// options, so after the input they bind the MJPEG encoder instead of the
		// decoder — and ffmpeg takes them there without a word: exit zero, a
		// thumbnail on stdout, and a decode with no bound on it at all. Verified
		// rather than assumed: an over-budget file is refused with -max_pixels
		// before -i and thumbnailed cleanly with it after. There is nothing to
		// notice afterwards, which is what makes the order worth a comment.
		//
		// The same is true of the two whitelists above, on the same mechanism and
		// with a worse consequence: they are format options, so past -i they
		// configure the muxer and the input falls back to libavformat's defaults —
		// which is every demuxer and every protocol, including the network ones
		// this server must never reach. Four flags here are positional, not two.
		//
		// One thread, not one per core. defaultThumbnailConcurrency bounds how
		// many decodes run at once and says nothing about how much of the machine
		// any one of them takes — and the Pi this ships to may be range-serving a
		// film while this runs, where a stuttering stream is the worse outcome.
		"-threads", "1",
		// The unscaled pixel ceiling, not the byte-aware budget DecodableGeometry
		// answers with — this is the backstop behind that decision rather than a
		// restatement of it, applied where the bitstream rather than the header
		// decides. libavcodec refuses while setting the frame dimensions, before
		// the buffers are allocated, so an over-budget file costs a refusal
		// rather than the allocation this bound exists to prevent.
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		// A ceiling on any single block, for the allocation sites a pixel count
		// does not reach — extradata, a packet, a table sized from something the
		// file said. Unlike the two codec options above this one is global rather
		// than a codec option, so it binds from either side of -i; it is kept here
		// to hold the bounds together, not because the position carries meaning.
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		// 'f' rather than 'g': ffmpeg's duration parser refuses exponent
		// notation, which 'g' produces past four digits — so 'g' would work on
		// short files and fail on everything over about three hours.
		"-ss", strconv.FormatFloat(offset.Seconds(), 'f', 3, 64),
		"-i", operand,
		// The absolute stream ffprobe assigned the caller's selected video
		// track, not a type-relative specifier: "0:v:N" would mean the Nth
		// video stream in file order, a different number whenever a track
		// this package excludes as artwork sits ahead of the one probe.go
		// picked, or an audio track sits between them. streamIndex already
		// came from selectStream, which is what excludes cover art in the
		// first place — mapping the same index here is what keeps this the
		// stream DecodableGeometry's budget was evaluated against (#207),
		// rather than a second, weaker selection ffmpeg makes on its own.
		"-map", "0:" + strconv.Itoa(streamIndex),
		"-frames:v", "1",
		// -2 rather than -1: the height is rounded to an even number rather than
		// taken exactly from the aspect ratio, because the yuvj420p pinned below
		// is 4:2:0 and an odd dimension is refused. A 1920x803 master is the
		// shape of it — -1 derives 267 and the encode fails.
		"-vf", "scale=" + strconv.Itoa(thumbnailWidth) + ":-2",
		"-f", "image2",
		"-c:v", "mjpeg",
		// Pinned rather than negotiated. The MJPEG encoder picks its format from
		// the source, and refuses a full-range one as non-standard unless its
		// compliance level is lowered — so a file whose colour range happens to
		// be tagged full would fail an extraction that has nothing to do with
		// the range. Naming the format converts instead, which is what JPEG
		// wants in any case.
		"-pix_fmt", "yuvj420p",
		"-q:v", strconv.Itoa(thumbnailQuality),
		"-",
	}
}

// run executes ffmpeg against the already-open, already-verified file and
// returns its captured output.
//
// A non-zero exit is returned in err rather than being interpreted here, for the
// reason Prober.run gives: the caller decides what the status means.
//
// ctx already carries the per-extraction deadline. cmd.WaitDelay is what makes a
// deadline effective against a process that ignores it — killing one still
// leaves Wait blocked on the output pipes until the delay expires.
//
// file is handed to attachDescriptor through runFFmpeg and runCaptured, on the
// terms runCaptured's own comment states — it appends file to the ExtraFiles
// slice runCaptured assigns to cmd.ExtraFiles and returns the matching
// /dev/fd/N operand together, so thumbnailArgs' -i argument cannot drift from
// the index file actually occupies (issue #325). That operand carries across
// the memory-limit trampoline's own exec because os/exec leaves FD_CLOEXEC
// clear on an ExtraFiles entry and Dispatch replaces its process image in place
// rather than forking a new one. file stays the caller's: nothing here closes
// it or reads from it.
//
// The operand is not returned to Extract the way Prober.run returns its own,
// because nothing on this side matches ffmpeg's stderr against it: an
// extraction that cannot open the descriptor is caught once at construction
// by verifyExtractDescriptor and never reclassified per file — see
// ErrExtractDescriptorUnusable for why the two sides differ there.
func (t *Thumbnailer) run(ctx context.Context, file *os.File, offset time.Duration, streamIndex int) (stdout, stderr *cappedBuffer, err error) {
	return runFFmpeg(ctx, t.binary, t.trampoline, t.runAs, t.logger, file, maxImage,
		func(operand string) []string { return thumbnailArgs(offset, streamIndex, operand) })
}

// runFFmpeg is the one exec every ffmpeg run in this package goes through —
// Thumbnailer.run for a frame, SubtitleConverter's two methods for WebVTT. It
// leases the child's uid and hands the run to runCaptured, which attaches file
// as the child's descriptor, builds the argv around the operand that
// attachment yields through buildArgs, substitutes the memory-limit trampoline
// through tr.builder (a direct exec for the zero trampoline), caps both output
// streams and runs the child under ctx with an empty environment, as the
// leased identity when runAs is set (childCmd).
// stdoutLimit is the cap on what the child may print, maxImage for a frame
// and MaxWebVTTBytes for a subtitle; stderr is always capped at maxStderr.
// logger is the owner's, handed to runChild for the one diagnostic it can
// raise, a skipped group kill (#1078).
//
// The child runs as a uid leased from childUIDs for runAs, taken right before
// runCaptured builds the command and held until runCaptured returns, which is
// after runChild has waited for the child (#1111). A ctx that ends while every
// uid of the range is leased returns ctx.Err() with nothing started, alongside
// empty buffers carrying the same caps a run would have had, so a caller may
// read stderr whatever err says.
//
// A non-zero exit comes back in err uninterpreted, for the caller to classify
// through ffmpegExit — except that a cancelled or expired ctx replaces it, on
// runCaptured's terms. The operand runCaptured returns is dropped: see
// Thumbnailer.run for why nothing on the ffmpeg side reads it.
func runFFmpeg(ctx context.Context, binary string, tr trampoline, runAs *Identity, logger *slog.Logger, file *os.File,
	stdoutLimit int, buildArgs func(operand string) []string) (stdout, stderr *cappedBuffer, err error) {
	leased, release, err := childUIDs.lease(ctx, runAs)
	if err != nil {
		return &cappedBuffer{limit: stdoutLimit}, &cappedBuffer{limit: maxStderr}, err
	}
	defer release()

	stdout, stderr, _, err = runCaptured(ctx, binary, tr, leased, logger, file, stdoutLimit, buildArgs)
	return stdout, stderr, err
}

// ffmpegExit classifies a failed runFFmpeg: what a non-nil err from it means
// for the file, on the rules Extract documents.
//
// Anything but an exit status is ffmpeg having failed to start — a resolved
// path that stopped existing, a trampoline that could not exec — and is
// returned as a plain error naming the running of ffmpeg. A negative exit code
// is a signal, which is not a verdict on the rule ProbeError states: blaming a
// title for the Pi running out of memory would be wrong. When the trampoline is
// in play an ordinary positive exit is not automatically one either — see
// Prober.output's identical check — so tr.failure is asked first, which only
// ever reports one when a limit was actually configured, and comes back as
// ErrExtractMemoryLimitFailed, wrapped with the budget's name when the child
// uid's process budget was spent (#1257). What is left is ffmpeg having
// run and refused the file, an *ExtractError carrying the status and nothing
// else.
func ffmpegExit(err error, tr trampoline) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return fmt.Errorf("running ffmpeg: %w", err)
	}
	if exitErr.ExitCode() < 0 {
		return ErrExtractInterrupted
	}
	if failure := tr.failure(exitErr.ExitCode(), ErrExtractMemoryLimitFailed); failure != nil {
		return failure
	}
	return &ExtractError{ExitCode: exitErr.ExitCode()}
}
