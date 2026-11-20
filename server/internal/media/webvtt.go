package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

const (
	// WebVTTRecipe names the conversion below, and is what the scanner folds
	// into a cached subtitle's name beside the bytes themselves, so a change
	// to what the conversion produces renames every cached file by
	// construction — ThumbnailRecipe's role, on its terms. Bump it when the
	// WebVTT this package writes for an unchanged input would differ.
	WebVTTRecipe = "webvtt-v1"

	// MaxWebVTTBytes bounds the WebVTT ffmpeg writes for one track. WebVTT is a
	// near one-to-one re-serialisation of SubRip and strictly smaller than ASS
	// or tx3g once their styling and boxes drop away, so the output of a
	// sidecar inside MaxSubtitleSidecarBytes fits the same figure; an embedded
	// track has no input cap of its own, and eight mebibytes of cue text is
	// tens of hours of dialogue, past which the track is not one a household
	// wrote. One buffer of this size at the scan's conversion concurrency of
	// one is a cost the Pi carries.
	MaxWebVTTBytes = 8 << 20

	// defaultConvertTimeout bounds one conversion, on defaultExtractTimeout's
	// reasoning: pulling a subtitle track out of an interleaved MP4 means
	// seeking through the file over the share, and a wedged mount must cost a
	// scan a minute per track rather than the night.
	defaultConvertTimeout = 60 * time.Second

	// sidecarMapSpec names the one stream a sidecar file holds, by type rather
	// than by absolute index: a text subtitle file has exactly one, and the
	// demuxer numbers it zero.
	sidecarMapSpec = "0:s:0"
)

// webvttMagic is what a WebVTT file begins with, and what every conversion's
// output is checked for before it is handed back — ConvertTrack's counterpart
// to Extract's JPEG start-of-image marker. The webvtt muxer writes it in its
// header, so even a track with no cues carries it.
var webvttMagic = []byte("WEBVTT")

// sidecarDemuxers maps a sidecar's codec — the three values the scanner
// records from a file's extension, and the sidecar_subtitle table's CHECK
// admits — to the ffmpeg demuxer that reads it. The conversion names the
// demuxer rather than letting ffmpeg sniff one, and whitelists exactly that
// name, because a file called Movie.en.srt can be an ffconcat script or a
// playlist naming further paths (ADR 0019). A codec outside this map has no
// demuxer to name and is refused before anything is opened.
var sidecarDemuxers = map[string]string{
	"subrip": "srt",
	"webvtt": "webvtt",
	"ass":    "ass",
}

// SubtitleConverterOptions configures NewSubtitleConverter. Every field means
// what its ThumbnailOptions counterpart means; the two construct against the
// same ffmpeg.
type SubtitleConverterOptions struct {
	// Binary is the ffmpeg executable. Empty means "ffmpeg", found on PATH.
	Binary string
	// Timeout bounds one conversion end to end. Zero or negative selects
	// defaultConvertTimeout.
	Timeout time.Duration
	// Logger receives ffmpeg's diagnostics, which stop here. Required.
	Logger *slog.Logger
	// MemoryLimit bounds one ffmpeg run's address space through the
	// internal/memlimit trampoline, on ThumbnailOptions.MemoryLimit's terms;
	// cmd/mediaserver passes ExtractMemoryLimit, because the text demuxers hold
	// their whole input in memory and a conversion never runs beside an
	// extraction.
	MemoryLimit uint64
	// SkipArgvSelfCheck disables NewSubtitleConverter's construction-time
	// checks, for the fake-binary harnesses and nothing else — see
	// ThumbnailOptions.SkipArgvSelfCheck.
	SkipArgvSelfCheck bool
	// RunAs is the identity every ffmpeg child runs as, on Options.RunAs'
	// terms: the self-checks included, nil for none.
	RunAs *Identity
}

// SubtitleConverter turns one subtitle track — a stream inside a media file,
// or a .srt, .vtt or .ass sidecar beside one — into WebVTT by running ffmpeg
// (#607, ADR 0019). It is the one use of ffmpeg in this package besides the
// Thumbnailer's frame, and it runs on the same terms: the input reaches the
// child as a descriptor opened beneath the library root, the output comes
// back on standard output for the caller to write, and the run is bounded in
// time, output size and memory.
//
// Safe for concurrent use, as Thumbnailer is: no mutable state, one process
// and one file handle per call.
type SubtitleConverter struct {
	// binary is the resolved absolute path to ffmpeg.
	binary string
	// timeout bounds one conversion.
	timeout time.Duration
	// logger receives the diagnostics that do not become errors.
	logger *slog.Logger
	// trampoline is what every conversion execs through, resolved once by
	// NewSubtitleConverter from SubtitleConverterOptions.MemoryLimit; see
	// Thumbnailer.trampoline.
	trampoline trampoline
	// runAs is a copy of SubtitleConverterOptions.RunAs, nil for none.
	runAs *Identity
}

// NewSubtitleConverter resolves the ffmpeg binary and returns a converter that
// uses it, on NewThumbnailer's terms: a missing binary is an error wrapping
// ErrExtractUnavailable, a nil logger a plain error.
//
// Unless SkipArgvSelfCheck is set it then runs the binary once, converting a
// staged SubRip cue through the exact sidecar argv every real conversion uses
// — proving in one run that the flags are accepted, that this build carries
// the srt demuxer and the webvtt encoder and muxer, and that the /dev/fd
// operand opens. A failure is an error wrapping ErrConvertArgvRejected, so a
// deployment whose ffmpeg cannot convert at all is one refusal at startup
// rather than one warning per track per scan for ever (verifyConvertArgv).
// With a MemoryLimit it runs the ceiling check too, wrapping
// ErrConvertMemoryCeilingUnusable, on the terms NewThumbnailer documents for
// its own.
func NewSubtitleConverter(opts SubtitleConverterOptions) (*SubtitleConverter, error) {
	if opts.Logger == nil {
		return nil, errors.New("media: a logger is required")
	}

	name := opts.Binary
	if name == "" {
		name = defaultExtractBinary
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("locating %q: %w: %w", name, ErrExtractUnavailable, err)
	}
	runAs := copyIdentity(opts.RunAs)
	if !opts.SkipArgvSelfCheck {
		if err := verifyConvertArgv(context.Background(), binary, runAs); err != nil {
			return nil, err
		}
	}

	// After the check and outside its gate, as NewThumbnailer orders it: the
	// converter needs its trampoline whether or not any check ran.
	tr := resolveTrampolineSelf(opts.MemoryLimit, opts.Logger, subsystemConversions)
	// tr.armed(), not opts.MemoryLimit, as New gates it: a degraded resolution
	// zeroes tr, and the ceiling check refuses a zero trampoline outright.
	if !opts.SkipArgvSelfCheck && tr.armed() {
		if err := verifyConvertMemoryCeiling(context.Background(), tr, binary, runAs); err != nil {
			return nil, err
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultConvertTimeout
	}
	return &SubtitleConverter{
		binary:     binary,
		timeout:    timeout,
		logger:     opts.Logger,
		trampoline: tr,
		runAs:      runAs,
	}, nil
}

// Binary returns the resolved ffmpeg path, for a startup log line.
func (c *SubtitleConverter) Binary() string { return c.binary }

// ConvertTrack converts the subtitle stream streamIndex of the media file at
// relPath beneath rootPath and returns it as WebVTT bytes.
//
// rootPath and relPath are taken as Extract takes them and checked the same
// way; streamIndex is SubtitleTrack.Index, ffprobe's absolute stream number,
// which -map addresses the track by. The caller decides from
// WebVTTUnsupportedReason whether the track is one to convert at all; a
// bitmap track handed here is refused by ffmpeg like any other broken file.
//
// An error means there is no cached subtitle for this track, which costs the
// track its subtitle and nothing else. It is one of Extract's, with
// ErrConvertTooLarge in place of ErrExtractTooLarge and ErrNoWebVTT in place
// of ErrNoFrame: *ExtractError when ffmpeg refused the file, ErrNotRegularFile
// and the fs errors when it could not be opened, ErrExtractInterrupted,
// ErrExtractMemoryLimitFailed, the context errors, and a plain error for a
// root or path this package cannot vouch for or a negative stream index.
// No error names the file.
func (c *SubtitleConverter) ConvertTrack(ctx context.Context, rootPath, relPath string, streamIndex int) ([]byte, error) {
	name, err := localName(ctx, rootPath, relPath)
	if err != nil {
		return nil, err
	}
	// Checked for Extract's reason: the value has been through a database, and
	// a corrupt row should be a refusal rather than a -map no file satisfies,
	// retried once per scan.
	if streamIndex < 0 {
		return nil, errors.New("media: a non-negative subtitle stream index is required")
	}
	return c.convert(ctx, rootPath, name, func(operand string) []string {
		return webvttArgs("", "0:"+strconv.Itoa(streamIndex), operand)
	}, false)
}

// ConvertSidecar converts the subtitle file at relPath beneath rootPath —
// a .srt, .vtt or .ass beside a video — and returns it as WebVTT bytes. codec
// is what the scanner recorded for it, subrip, webvtt or ass, and names the
// demuxer the run is pinned to; any other value is refused before the file is
// opened. A .vtt is converted rather than copied, so every cached file is this
// server's own bounded output rather than bytes off the share.
//
// The file is re-opened and re-measured here rather than trusted from its row:
// CheckSubtitleSidecar capped it at scan time, a file can grow in between,
// and the text demuxers hold their whole input in memory. One past
// MaxSubtitleSidecarBytes is ErrSidecarTooLarge with no process started.
// Every other error is ConvertTrack's.
func (c *SubtitleConverter) ConvertSidecar(ctx context.Context, rootPath, relPath, codec string) ([]byte, error) {
	demuxer, ok := sidecarDemuxers[codec]
	if !ok {
		return nil, fmt.Errorf("media: no demuxer for a %q sidecar", codec)
	}
	name, err := localName(ctx, rootPath, relPath)
	if err != nil {
		return nil, err
	}
	return c.convert(ctx, rootPath, name, func(operand string) []string {
		return webvttArgs(demuxer, sidecarMapSpec, operand)
	}, true)
}

// convert opens name beneath rootPath, runs ffmpeg over it with the argv
// buildArgs builds and classifies what came back. sidecar asks for the size
// re-check ConvertSidecar documents; a media file has no cap to re-check.
func (c *SubtitleConverter) convert(ctx context.Context, rootPath, name string,
	buildArgs func(operand string) []string, sidecar bool) ([]byte, error) {
	// Kept for the diagnostic alone, as Extract keeps its own: the path never
	// reaches ffmpeg's argv.
	path := filepath.Join(rootPath, name)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	file, info, err := openInRoot(rootPath, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if sidecar && info.Size() > MaxSubtitleSidecarBytes {
		return nil, ErrSidecarTooLarge
	}

	stdout, stderr, runErr := runFFmpeg(ctx, c.binary, c.trampoline, c.runAs, file, MaxWebVTTBytes, buildArgs)

	// The terminus for ffmpeg's diagnostics, as in Extract: first line only,
	// and no further than this log.
	if diagnostics := firstLine(string(stderr.Bytes())); diagnostics != "" {
		c.logger.WarnContext(ctx, "ffmpeg reported a problem", "path", path, "output", diagnostics)
	}
	if runErr != nil {
		return nil, ffmpegExit(runErr, c.trampoline)
	}
	// After the exit status, on Extract's precedence: a refused file should
	// report that it was refused, not that its output was long.
	if stdout.overflow {
		return nil, ErrConvertTooLarge
	}
	// A clean exit is not proof of a subtitle. The output is checked for the
	// signature the webvtt muxer always writes, so that what the caller caches
	// under a name nothing regenerates is at least a WebVTT file.
	out := stdout.Bytes()
	if !bytes.HasPrefix(out, webvttMagic) {
		return nil, ErrNoWebVTT
	}
	// Cloned for Extract's reason: stdout's own slice would pin a backing
	// array grown toward MaxWebVTTBytes for a few kilobytes of cues.
	return bytes.Clone(out), nil
}

// webvttArgs builds the argv every conversion runs. Like thumbnailArgs it names
// no file: -i takes operand, the /dev/fd/N value runFFmpeg derived for the
// descriptor it attached, and the safety argument thumbnailArgs makes for that
// operand holds here unchanged.
//
// demuxer is empty for an embedded track and a sidecarDemuxers value for a
// sidecar, and it decides the input side. An embedded track keeps the
// thumbnail's MP4-family -format_whitelist, because its file already probed
// as one of those, together with -max_pixels: avformat_find_stream_info may
// decode a video frame to fill in a stream's parameters even when no video is
// mapped, and the ceiling that bounds a thumbnail's decode bounds that one
// too. A sidecar names its demuxer with -f and whitelists exactly that name —
// the demuxer is fixed, never sniffed, for the reason sidecarDemuxers gives —
// and carries no -max_pixels, since nothing in a text file decodes a picture.
// -protocol_whitelist file, -threads 1 and -max_alloc stay on both, for the
// reasons thumbnailArgs gives for each; every one of them precedes -i because
// past it they bind the output side and bound nothing.
//
// mapSpec selects the one stream the output holds — the caller's absolute
// index for an embedded track, sidecarMapSpec for a sidecar — and the output
// is the webvtt encoder into the webvtt muxer on standard output, which is
// what keeps ffmpeg from writing anywhere on this machine's disk. No -ss: a
// conversion wants the whole track.
//
// Changing anything here that alters the bytes a converted track yields means
// bumping WebVTTRecipe, on ThumbnailRecipe's rule; a flag that only decides
// which files convert at all does not.
func webvttArgs(demuxer, mapSpec, operand string) []string {
	args := []string{
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		"-protocol_whitelist", "file",
	}
	if demuxer == "" {
		args = append(args,
			"-format_whitelist", mp4FamilyDemuxers,
			"-threads", "1",
			"-max_pixels", strconv.Itoa(maxDecodePixels),
		)
	} else {
		args = append(args,
			// Two -f flags in one argv, told apart only by position: this one,
			// before -i, pins the input demuxer; the -f webvtt past it is the muxer.
			"-f", demuxer,
			"-format_whitelist", demuxer,
			"-threads", "1",
		)
	}
	return append(args,
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		"-i", operand,
		"-map", mapSpec,
		"-c:s", "webvtt",
		"-f", "webvtt",
		"-",
	)
}
