package media

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"strconv"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

const (
	// maxStdout bounds the JSON ffprobe prints. A film's probe is a few
	// kilobytes; four mebibytes is room for a file with an implausible number of
	// streams and still small enough that a scan cannot be made to swap.
	maxStdout = 4 << 20
	// maxStderr bounds the diagnostics, which are only ever logged. One line is
	// the usual case.
	maxStderr = 8 << 10
	// maxProbeStreams bounds how many streams one file may make
	// avformat_find_stream_info open a decoder for in a single probe.
	//
	// Sixty-four, chosen against real content rather than derived: the widest
	// legitimate track count a household's library plausibly carries is a
	// UHD disc rip with several dubs, several commentary tracks and a couple
	// of dozen subtitle languages, comfortably inside this — not a number
	// meant to be tight.
	//
	// -max_pixels and -max_alloc bound what one stream's decode may cost;
	// neither bounds how many streams pay that cost in the same probe. A
	// container naming many zero-geometry tracks, each individually inside
	// both ceilings, still forces one decode and one allocation per track —
	// #205 measured a single in-budget 4K decode at 113-304 MB resident, so a
	// handful of such tracks exceeds the Pi's one gigabyte well under any
	// stream count generous enough to admit real content. This flag raises
	// that bar; it does not close it, because the tracks admitted under it
	// can still each sit near the per-stream ceiling. What closes it is a
	// bound on the process rather than on any stream or block inside it, and
	// that now exists: ProbeMemoryLimit's RLIMIT_AS ceiling, applied outside
	// this argv by internal/memlimit (#212). The sum is held there; this
	// number only decides how many terms may be in it.
	//
	// Not a number meant to be tight, but well below the default it replaces:
	// ffprobe's own -max_streams default is 1000, high enough at 4K to be no
	// bound at all on a machine this size.
	//
	// Verified rather than assumed: a file carrying more streams than this
	// ceiling is refused before any decode is attempted, with a proper
	// -show_error object ("Cannot allocate memory", ffprobe's own wording for
	// the refusal) rather than the opaque exit status -max_pixels and
	// -max_alloc's own refusal produces — the household sees an intelligible
	// reason for this one. Measured against real ffprobe, not merely accepted:
	// 64 in-budget 4K streams peak around 1.4 GB resident, so the ceiling
	// narrows the exposure by roughly 15x against the 1000-stream default
	// rather than bounding it under the Pi's own gigabyte — #212 carries the
	// measurement. That figure is ffprobe 9.0.1's; the add-on's ffmpeg 5.1
	// peaks at 439 MiB for the same shape, and ProbeMemoryLimit bounds it
	// either way (#216).
	maxProbeStreams = 64
)

// ProbeMemoryLimit is the RLIMIT_AS ceiling a caller passes as
// Options.MemoryLimit when it wants #212's aggregate bound without deriving
// its own value. Nothing applies it by default — an unset MemoryLimit runs
// ffprobe directly, with no trampoline at all. cmd/mediaserver is the one
// real caller and passes this constant rather than a literal.
//
// Five hundred and twelve mebibytes, measured rather than reasoned (#216,
// 2026-11-16): memoryceilingmeasure_test.go run inside the add-on image
// (deploy/addon: Debian bookworm's dynamically linked ffmpeg 5.1, linux/arm64,
// pinned to the Pi's four cores), and again against Ubuntu 24.04's ffmpeg 6.1,
// the build CI runs. Start-up alone costs 240 MiB on 5.1 and 256 MiB on 6.1:
// ffprobe cannot finish loading its own shared libraries under that, before a
// single byte of any file is read. The rule is the larger of that floor times
// one and a half and the costliest real file's need times one and a quarter,
// rounded up to a multiple of 64 MiB, capped at 512 because two probes run at
// once on a one-gigabyte Pi. TestIntegrationMemoryLimitAdmitsRealisticMultiTrack
// holds the margin over start-up.
//
// The costliest real file is not a large picture but a Matroska carrying
// fifty mebibytes of attached fonts, as anime releases do: the demuxer reads
// every attachment while it opens the file, and that needs 392 MiB on 5.1 and
// up to 448 on 6.1. A film with eight audio and eight subtitle tracks needs
// 248 MiB, and three hours of one — whose sample index the mov demuxer builds
// on open — no more. So 384 would have refused the font-heavy file. That
// refusal no longer costs the title (#741): Probe reports it as
// ErrProbeMemoryCeiling (or, on x86_64 6.1, as the unexplained refusal the
// scanner already kept), which the scanner keeps and reports, rather than as
// the explained *ProbeError it drops for. It still costs the file its fresh
// metadata until the ceiling admits it, so the margin matters. 512 admits it
// with 30% headroom on 5.1 and about 14% on 6.1, whose outcome near its need
// is not even monotonic: it can pass at one ceiling and fail at a higher one.
//
// It does not refuse #212's aggregate attack, and no ceiling that admits real
// files could: sixty-four in-budget 4K streams probe under 304 MiB on 5.1 and
// 320 on 6.1, frame count and stream-copying making no difference. What the
// ceiling does is bound that file at itself. #212's own figure of 1.4 GB
// resident was taken with ffprobe 9.0.1 at about 21.5 MB a stream; the
// shipped 5.1 peaks at 439 MiB for the same shape unbounded, about 7 MB a
// stream. That unbounded resident figure exceeds the address space the
// bounded run needs because a bounded ffprobe does not get the decoder threads
// and malloc arenas an unbounded one spreads across its cores; it adapts
// rather than fails. A change of base image or ffmpeg build means running the
// harness again (deploy/addon/README.md, "The ffmpeg build").
//
// defaultProbeConcurrency lets two probes run at once, and probeAll never
// overlaps with the extraction pass (scanner/reconcile.go's scanRoot runs
// them strictly in sequence) — so the worst case this constant contributes is
// two of itself, not this plus ExtractMemoryLimit.
const ProbeMemoryLimit = 512 << 20

// probeArgs builds the argv every probe runs, and it names no file. operand
// is the /dev/fd/N value for the file Probe has already opened and fstat'd,
// and it must be one this package derived from a descriptor index rather than
// anything a filename could reach — that obligation is what the paragraphs
// below still rest on now that it is a parameter instead of the
// probeDescriptorPath constant baked in. Prober.run satisfies it by passing
// back exactly what attachDescriptor returned for the file it attached, and
// runDescriptorSelfCheck (probeArgs is itself a valid buildArgs there) the
// same way — so the argv and cmd.ExtraFiles are built from one call rather
// than agreeing by convention (issue #325); ProbeArgsForTest passes the
// probeDescriptorPath constant instead, since it builds no ExtraFiles slice
// of its own to derive an operand from. Either way, nothing about a
// library's layout reaches this command line.
//
// -show_error is what makes the failure path usable. Without it a rejected
// file yields an empty JSON object on stdout and the reason only on stderr, as
// one line of prose whose wording is the ffmpeg build's to choose — nothing a
// *ProbeError could be built from without parsing text this package does not
// own. With it the reason arrives as data: a code and a string, which is what
// the scanner persists and the contract serves. That it also names no path is
// no longer this flag's doing, since stderr now names the descriptor operand
// too; the rule that stderr stops here stands on its own terms. See
// ProbeError.
//
// -protocol_whitelist file stops a demuxer from opening a URI. A crafted dref
// box is the case usually named, and it is already inert — ffmpeg has gated
// external references behind enable_drefs, off by default, for years. The live
// case is sniffing: ffprobe picks a demuxer by content, not by extension, so a
// file called Film.mp4 whose bytes are an HLS playlist reaches the HLS demuxer
// and would otherwise make the Pi fetch an attacker-chosen host on every scan.
// The list cannot shrink to nothing, either: operand carries no scheme, so
// the input itself is opened through the file protocol like any other path,
// and dropping "file" would refuse every probe outright.
//
// Deliberately not narrowing further with -format_whitelist. Refusing to demux
// anything but MP4 would turn a Matroska file behind an .mp4 name into an opaque
// exit status, and ADR 0005 requires such a file to be recorded with a reason a
// human can act on — which needs ffprobe to say what it actually is.
//
// -max_pixels bounds the one place ffprobe itself decodes. avformat_find_stream_info
// opens a codec for a video stream as a routine part of filling in the fields
// show_streams reports — not only as a fallback for a geometry the container
// withheld, which is the trigger #206 was written against, but for a stream
// whose width and height are already known from the container's own metadata.
// Verified rather than assumed: an ordinary, honestly-muxed file above the
// ceiling below is refused exactly like a crafted one, because the same open
// is attempted either way and carried no bound of its own before this —
// max_pixels defaults to INT_MAX, not to any figure this package chose. A
// crafted VisualSampleEntry that declares no width or height, with a real SPS
// carried in-band, is what #206 names, but it is one way of reaching this
// open rather than the only one.
//
// -max_alloc is not the same kind of bound, and maxDecodeAlloc's own comment
// already draws the distinction this one inherits: it is not scoped to the
// decode at all, but to any single block libavutil's allocator hands out
// anywhere in the process — extradata, a packet, an index table sized from a
// count the file claims. It is carried here for the same reason it is carried
// there: a pixel count alone does not reach every allocation site a crafted
// header can drive.
//
// So the two flags cost more than #206 states: an honest file whose frame
// sits above maxDecodePixels — real 8K content is the case, not a fictional
// one — now fails to probe at all, where before it probed successfully at the
// price of an unbounded decode. That is a harder consequence than the
// equivalent bound costs on the extraction side, where the same ceiling costs
// a picture and leaves the title indexed; here it costs the title — for a
// file never indexed, reported as an unmatched file. #213 narrows what it
// costs a title this library already held: -max_pixels and -max_alloc's own
// refusal is verified to come back with an empty Message — the document
// ffprobe was printing cut off before -show_error's object, leaving nothing
// to parse — and scanner.classifyProbeFailure reads that exact shape as
// reason to keep the file's row rather than let the reconcile pass remove
// it, on the evidence that the refusal cannot be told apart from an honest
// oversized file's. The -format_whitelist
// paragraph above is the sharpest way to see what is still lost: a Matroska
// behind an .mp4 name that also happens to be honestly oversized still gets
// the unactionable refusal that paragraph declines to produce by other means
// — only the row it costs is spared, not the reason a human could act on.
// Accepted deliberately for #206 rather than overlooked: the unbounded decode
// this closes was never conditional on the file being crafted, so leaving it
// open for honest content would have left the exact resource exhaustion #206
// exists to stop, just reachable by a real library instead of only an
// attacker — #213 is what keeps that acceptance from also costing an
// already-indexed title its row. #195 carried the pixel/alloc pair for the
// extraction side's decode; #206 is where the probe side got the same two, at
// the same values, so that a budget stated once is asked the same way
// everywhere it applies.
//
// maxProbeStreams bounds a dimension neither of the above touches: how many
// streams one file can make that open happen for, in one probe. It narrows
// that gap without closing it — every stream it admits may still sit near the
// per-stream ceiling — and what bounds their sum is ProbeMemoryLimit's
// process-wide RLIMIT_AS ceiling, which internal/memlimit applies around this
// whole argv rather than inside it (#212).
//
// The trailing -- no longer guards against anything a file's own name could
// put in front of it — operand is a value this package derived from a
// descriptor index, not one the library's layout can influence, so it can
// neither begin with a dash nor be read as a protocol prefix regardless. It
// stays for the same reason a caller keeps a check that happens to be
// unreachable today: the day probeArgs takes a real path again, -- is what
// makes that change safe rather than a silent regression.
//
// All three bounds above must stand in front of that terminator, for a reason
// simpler and stricter than thumbnailArgs' equivalent placement rule: -- stops
// option parsing outright, so anything after it is read as another input
// filename rather than as a flag at all — a codec option, a format option or
// -max_alloc's process-wide global alike, unlike thumbnailArgs' -i, which only
// closes one of two option scopes. Verified rather than assumed: moving any of
// the three past -- fails the whole command line with "provided as input
// filename".
//
// Deliberately not using -show_entries to trim the output. Its selector syntax
// is version-sensitive enough to fail open — a mistyped selector silently omits
// a field rather than erroring — and the output cap already bounds the risk this
// would address.
func probeArgs(operand string) []string {
	return []string{
		// Not merely quiet: ffmpeg's tools print a build banner to stderr at the
		// default level, and output treats any stderr at all as a warning worth
		// logging. A chattier level means one warning per file in a scan.
		"-v", "error",
		"-print_format", "json",
		"-show_error",
		"-show_format",
		"-show_streams",
		"-protocol_whitelist", "file",
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		"-max_streams", strconv.Itoa(maxProbeStreams),
		"--", operand,
	}
}

// probeOutput is ffprobe's JSON document, narrowed to what this package reads.
//
// Everything else is ignored on purpose: format.filename is probeDescriptorPath
// rather than the file's own name, since the child is handed a descriptor, so
// it identifies nothing and is skipped for being useless rather than, as it
// once was, for being the mount layout this package keeps out of its errors.
// Of format.tags only the descriptive keys applyTags names are read, and of a
// stream's tags only language and title; major_brand is discussed in the
// package comment. format.size is what the scanner's own stat already knows,
// and coded_width/coded_height carry macroblock padding rather than the
// display size.
type probeOutput struct {
	// Error is present only when ffprobe failed, and is the whole reason
	// -show_error is passed.
	Error *probeError `json:"error"`
	// Format describes the container.
	Format probeFormat `json:"format"`
	// Streams are the tracks, in the order ffprobe found them.
	Streams []probeStream `json:"streams"`
}

// probeError is ffprobe's -show_error object.
type probeError struct {
	// Code is a negative errno for an operating-system failure (-2 for a missing
	// file), and an AVERROR otherwise.
	Code int `json:"code"`
	// String is the one-line description, free of any filename.
	String string `json:"string"`
}

// probeFormat is the container half of the document.
type probeFormat struct {
	// FormatName is the demuxer's name, and for the MP4 family it is a
	// comma-separated list of everything that demuxer handles.
	FormatName string `json:"format_name"`
	// Duration is the container's runtime in seconds. ffprobe prints every
	// numeric format field as a JSON string, so this is text.
	Duration string `json:"duration"`
	// BitRate is the overall bitrate in bits per second, likewise as text, and
	// absent for a container that reports none.
	BitRate string `json:"bit_rate"`
	// Tags is the container's metadata, which applyTags reads the descriptive
	// fields out of. Raw values rather than strings: ffprobe prints every tag as
	// text, but a value of any other JSON type would otherwise fail the whole
	// document's decode, and a file's own metadata is not worth its probe.
	Tags map[string]json.RawMessage `json:"tags"`
}

// probeStream is one track.
type probeStream struct {
	// Index is ffprobe's own absolute stream number, stable across track types
	// within one file — the same number -map addresses a stream by. It is not
	// the same thing as a track's position within Streams, and the two must
	// never be conflated even though they agree today: Streams is ffprobe's
	// own order and nothing here filters it, so index and position coincide
	// for every real ffprobe run this package has seen, but nothing enforces
	// that they must, and only Index is the number -map actually resolves.
	//
	// A pointer, unlike Width and Height beside it, because zero is not a
	// sentinel here — it is the ordinary index of a file's first stream, the
	// commonest case there is. A document missing the field entirely decodes
	// as nil rather than as stream zero, which is the difference between
	// admitting no video stream to map and admitting the wrong one silently.
	Index *int `json:"index"`
	// CodecType is "video", "audio", "subtitle" or "data".
	CodecType string `json:"codec_type"`
	// CodecName is the codec, such as h264 or aac. ffprobe prints "none" for a
	// track whose codec it does not recognise.
	CodecName string `json:"codec_name"`
	// CodecTagString is the four-character container tag, which is where an
	// encrypted track announces itself. It is four raw bytes out of the file, so
	// it is only ever compared and never copied into an Info.
	CodecTagString string `json:"codec_tag_string"`
	// Width is the display frame width, after any cropping the container asks
	// for. It is absent for a non-video track.
	Width int `json:"width"`
	// Height is the display frame height.
	Height int `json:"height"`
	// Duration is this track's own runtime in seconds, as text, used when the
	// container reports none.
	Duration string `json:"duration"`
	// PixFmt is the storage pixel format libavcodec decodes this stream into,
	// such as yuv420p or yuv444p10le. Empty for a non-video track or one
	// ffprobe could not identify.
	PixFmt string `json:"pix_fmt"`
	// BitsPerRawSample is the source sample depth, printed as text like every
	// other numeric field ffprobe emits. Frequently absent even for an
	// ordinary 8-bit stream — the codec has to report it, and many do not.
	BitsPerRawSample string `json:"bits_per_raw_sample"`
	// Channels is an audio track's channel count, printed as a JSON number like
	// Width and Height. Absent for any other kind of track.
	Channels int `json:"channels"`
	// Disposition is the set of flags the muxer attached to the track.
	Disposition probeDisposition `json:"disposition"`
	// Tags is the track's own metadata, of which only language and title are
	// read. Raw values for the reason probeFormat.Tags gives.
	Tags map[string]json.RawMessage `json:"tags"`
}

// probeDisposition is the narrowed disposition block. Its fields are JSON
// numbers, zero or one, rather than booleans.
type probeDisposition struct {
	// Default marks the track a player should pick when it has a choice.
	Default int `json:"default"`
	// Forced marks a subtitle track meant to be shown even when subtitles are
	// off — typically only the lines spoken in another language. It is read
	// off audio tracks too, where it is merely recorded.
	Forced int `json:"forced"`
	// HearingImpaired marks a subtitle track written for deaf and
	// hard-of-hearing viewers. Only subtitle tracks read it, together with
	// Captions.
	HearingImpaired int `json:"hearing_impaired"`
	// Captions marks a closed-caption track. Only subtitle tracks read it, and
	// they count it as HearingImpaired (#632).
	Captions int `json:"captions"`
	// AttachedPic marks a video track that is really cover art.
	AttachedPic int `json:"attached_pic"`
	// StillImage marks a track holding a single frame, which some muxers set on
	// cover art instead of AttachedPic.
	StillImage int `json:"still_image"`
}

// run executes ffprobe against the already-open, already-verified file and
// returns its captured output together with the operand its argv named that
// file by.
//
// A non-zero exit is returned in err rather than being interpreted here: the
// caller reads the status out of it and builds the ProbeError, because the
// reason for the failure is in the stdout it also receives.
//
// ctx already carries the per-probe deadline, applied by Probe so that the box
// walk shares it. cmd.WaitDelay is what makes a deadline effective against a
// process that ignores it — killing one still leaves Wait blocked on the output
// pipes until the delay expires and they are closed.
//
// file is handed to attachDescriptor, which appends it to the ExtraFiles
// slice this assigns to cmd.ExtraFiles and returns the /dev/fd/N operand that
// names it in the child's own descriptor table — see that function's own
// comment for why building the two together is what keeps them from
// drifting apart (issue #325). That operand is what probeArgs is built
// around, and it comes back as the third result on every return path, the
// failing ones included: output needs it precisely when the run failed, to
// tell an ffprobe that could not open the operand itself apart from one that
// could not open a name the file's own content pointed at. file stays the
// caller's: nothing here closes it, reads from it, or moves its offset.
//
// It composes unchanged with the memory-limit trampoline below, and two
// separate facts are what make that true. os/exec hands an ExtraFiles entry to
// the child with FD_CLOEXEC clear, so a further exec inherits it rather than
// closing it; and memlimit.Dispatch replaces the trampoline's own process
// image in place with a raw execve rather than forking again. So the
// descriptor this process handed the trampoline at fd 3 is the same open file
// at fd 3 once the real ffprobe is running there.
func (p *Prober) run(ctx context.Context, file *os.File) (stdout, stderr *cappedBuffer, operand string, err error) {
	stdout = &cappedBuffer{limit: maxStdout}
	stderr = &cappedBuffer{limit: maxStderr}

	var extraFiles []*os.File
	operand = attachDescriptor(&extraFiles, file)

	// The trampoline stands in for ffprobe only when a memory limit was
	// configured; every other caller of New leaves memoryLimit zero and gets
	// the direct form unchanged. See memlimit's own package comment for why a
	// re-exec is what applies the bound at all, and internal/media/doc.go for
	// what it closes (#212).
	binary, args := p.binary, probeArgs(operand)
	if p.memoryLimit > 0 {
		binary, args = p.self, memlimit.Args(p.memoryLimit, p.binary, args)
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	// Assigned after every attachDescriptor call above, deliberately: this
	// copies extraFiles' current header, so a later append into the same
	// variable would leave cmd holding a shorter slice than the operand
	// baked into args names.
	cmd.ExtraFiles = extraFiles
	// An empty environment, not an inherited one. The stream-signing key arrives
	// as MEDIAPLAYER_STREAMING_SIGNING_KEY precisely because a command line is
	// world-readable, and handing it to the one process in this system that
	// parses bytes nobody here wrote would undo that. ffprobe needs nothing from
	// the environment: the binary was already resolved to an absolute path, so
	// not even PATH is required.
	cmd.Env = []string{}

	err = cmd.Run()
	// A cancelled or expired context surfaces as a signal in err, which says
	// nothing about which of the two it was. Reporting the context's own error
	// is what lets a caller distinguish its own cancellation from the timeout.
	// Only on the failing path: a probe that finished cleanly a moment before the
	// deadline produced a usable document, and throwing it away would turn a
	// success into a retry.
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stdout, stderr, operand, ctxErr
		}
	}
	return stdout, stderr, operand, err
}

// cappedBuffer accumulates the first limit bytes written to it and silently
// discards the rest, recording that it did.
//
// Writes never fail, and that is the whole design. os/exec copies a child's
// output in a goroutine that stops at the first write error, so a writer that
// refused to accept more would leave the child blocked on a full pipe until
// WaitDelay killed it — turning a memory bound into a stall. Discarding keeps
// the pipe draining, and overflow lets the caller reject the truncated result
// afterwards.
type cappedBuffer struct {
	// limit is the most this buffer will retain.
	limit int
	// buf holds what was retained.
	buf []byte
	// overflow records that something was discarded, which means buf is a
	// prefix and cannot be parsed as a whole document.
	overflow bool
}

// Write retains what fits and discards the remainder, always reporting the full
// length as written.
func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - len(b.buf); room > 0 {
		if len(p) <= room {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:room]...)
			b.overflow = true
		}
	} else if len(p) > 0 {
		// The length test is not redundant: io.Writer permits a zero-length
		// write, and one against a full buffer discarded nothing. Letting it set
		// overflow would fail an otherwise complete probe.
		b.overflow = true
	}
	return len(p), nil
}

// Bytes returns what was retained.
//
// Only safe once the command has finished: until Run returns, the os/exec copy
// goroutine may still be writing. Run does not return until it has joined that
// goroutine, on the WaitDelay path as well, so there is nothing to synchronise
// afterwards.
func (b *cappedBuffer) Bytes() []byte { return b.buf }

// parseFloat reads one of ffprobe's numeric strings as a positive number of
// seconds, returning nil for everything else.
//
// Leniency is deliberate: ffprobe prints "N/A" for a value it could not
// determine, and prints nothing at all for a field the container omits. Neither
// is a fault worth failing a probe over — the corresponding column is nullable
// exactly so that it can say nothing.
func parseFloat(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return nil
	}
	return &v
}

// parseInt reads one of ffprobe's numeric strings as a positive integer,
// returning nil for everything else. See parseFloat for why it does not fail.
func parseInt(s string) *int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return nil
	}
	return &v
}
