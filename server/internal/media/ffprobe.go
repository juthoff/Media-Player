package media

import (
	"context"
	"math"
	"os/exec"
	"strconv"
)

const (
	// maxStdout bounds the JSON ffprobe prints. A film's probe is a few
	// kilobytes; four mebibytes is room for a file with an implausible number of
	// streams and still small enough that a scan cannot be made to swap.
	maxStdout = 4 << 20
	// maxStderr bounds the diagnostics, which are only ever logged. One line is
	// the usual case.
	maxStderr = 8 << 10
)

// probeArgs builds the command line for one file.
//
// -show_error is what makes the failure path usable: without it a rejected file
// yields an empty JSON object on stdout and the reason only on stderr, where it
// arrives with the absolute path glued to the front. With it, the reason comes
// back as data that names no path.
//
// -protocol_whitelist file stops a demuxer from opening a URI. A crafted dref
// box is the case usually named, and it is already inert — ffmpeg has gated
// external references behind enable_drefs, off by default, for years. The live
// case is sniffing: ffprobe picks a demuxer by content, not by extension, so a
// file called Film.mp4 whose bytes are an HLS playlist reaches the HLS demuxer
// and would otherwise make the Pi fetch an attacker-chosen host on every scan.
//
// Deliberately not narrowing further with -format_whitelist. Refusing to demux
// anything but MP4 would turn a Matroska file behind an .mp4 name into an opaque
// exit status, and ADR 0005 requires such a file to be recorded with a reason a
// human can act on — which needs ffprobe to say what it actually is.
//
// The trailing -- guards a filename that begins with a dash. It is the second
// line of defence rather than the first: Probe requires an absolute root and a
// local name, so the path it joins is absolute and can neither start with a dash
// nor be read as a protocol prefix, and that holds on every ffmpeg version
// rather than only the ones that honour --.
//
// Deliberately not using -show_entries to trim the output. Its selector syntax
// is version-sensitive enough to fail open — a mistyped selector silently omits
// a field rather than erroring — and the output cap already bounds the risk this
// would address.
func probeArgs(path string) []string {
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
		"--", path,
	}
}

// probeOutput is ffprobe's JSON document, narrowed to what this package reads.
//
// Everything else is ignored on purpose: format.filename repeats the path this
// package works to keep out of its errors, format.tags.major_brand is discussed
// in the package comment, format.size is what the scanner's own stat already
// knows, and coded_width/coded_height carry macroblock padding rather than the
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
}

// probeStream is one track.
type probeStream struct {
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
	// Disposition is the set of flags the muxer attached to the track.
	Disposition probeDisposition `json:"disposition"`
}

// probeDisposition is the narrowed disposition block. Its fields are JSON
// numbers, zero or one, rather than booleans.
type probeDisposition struct {
	// Default marks the track a player should pick when it has a choice.
	Default int `json:"default"`
	// AttachedPic marks a video track that is really cover art.
	AttachedPic int `json:"attached_pic"`
	// StillImage marks a track holding a single frame, which some muxers set on
	// cover art instead of AttachedPic.
	StillImage int `json:"still_image"`
}

// run executes ffprobe against one file and returns its captured output.
//
// A non-zero exit is returned in err rather than being interpreted here: the
// caller reads the status out of it and builds the ProbeError, because the
// reason for the failure is in the stdout it also receives.
//
// ctx already carries the per-probe deadline, applied by Probe so that the box
// walk shares it. cmd.WaitDelay is what makes a deadline effective against a
// process that ignores it — killing one still leaves Wait blocked on the output
// pipes until the delay expires and they are closed.
func (p *Prober) run(ctx context.Context, path string) (stdout, stderr *cappedBuffer, err error) {
	stdout = &cappedBuffer{limit: maxStdout}
	stderr = &cappedBuffer{limit: maxStderr}

	cmd := exec.CommandContext(ctx, p.binary, probeArgs(path)...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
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
			return stdout, stderr, ctxErr
		}
	}
	return stdout, stderr, err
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
