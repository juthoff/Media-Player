package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"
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

	// ThumbnailRecipe names the parameters above, and is what a caller folds
	// into a derived image identifier so that changing any of them invalidates
	// every cached image by construction.
	//
	// It is a hand-written version rather than a rendering of the constants: the
	// values are what it stands for, not what it is, and a recipe that changed
	// only because a comment moved would rescan a household's whole library for
	// nothing. Bump it when the frame this package produces would look
	// different.
	ThumbnailRecipe = "jpeg-v1"
)

// ExtractableContainer reports whether a container name is one Extract can grab
// a frame from.
//
// It exists so a caller can decide before forking rather than after failing.
// thumbnailArgs whitelists the MP4 family, so an extraction from anything else
// is refused by ffmpeg every time — and because a caller decides a thumbnail is
// already done by finding a cached file, a refusal leaves nothing behind and is
// retried on the next scan and every scan after it. A library holding one
// Matroska behind an .mp4 name would pay a process and a warning for it for
// ever.
//
// A nil container is not extractable: it means a row nobody has probed, which
// has nothing to say about what is in the file.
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
// That is the price of one constant serving as both the served-field allowlist
// and this test, and it costs a thumbnail rather than correctness.
func ExtractableContainer(container *string) bool {
	return container != nil && slices.Contains(indexedContainers, *container)
}

// jpegMagic is the start-of-image marker every JPEG begins with. It is what
// separates a frame from the nothing ffmpeg writes when it exits cleanly having
// decoded none — see Extract.
var jpegMagic = []byte{0xFF, 0xD8, 0xFF}

// ThumbnailOptions configures NewThumbnailer.
type ThumbnailOptions struct {
	// Binary is the ffmpeg executable. Empty means "ffmpeg", found on PATH. A
	// value containing a separator is used as the path directly.
	Binary string
	// Timeout bounds one call to Extract end to end. Zero or negative selects
	// defaultExtractTimeout.
	Timeout time.Duration
	// Logger receives what an extraction could not do but did not fail over —
	// ffmpeg's diagnostics, which name the file and so go no further. Required.
	Logger *slog.Logger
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
func NewThumbnailer(opts ThumbnailOptions) (*Thumbnailer, error) {
	if opts.Logger == nil {
		return nil, errors.New("media: a logger is required")
	}

	name := opts.Binary
	if name == "" {
		name = defaultExtractBinary
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		// Both causes, for the reason New gives: an operator debugging the
		// add-on needs to tell a missing package from one installed without an
		// execute bit.
		return nil, fmt.Errorf("locating %q: %w: %w", name, ErrExtractUnavailable, err)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultExtractTimeout
	}

	return &Thumbnailer{binary: binary, timeout: timeout, logger: opts.Logger}, nil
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
// is taken from.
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
//   - ErrNoFrame, when ffmpeg exited cleanly having written nothing
//   - ErrNotRegularFile, when something other than a regular file stands where
//     the walk saw one
//   - ErrExtractTooLarge, when ffmpeg wrote more than the cap allows
//   - ErrExtractInterrupted, when a signal killed it before it could exit
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the extraction outlived the timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, a duration that names no frame, or an ffmpeg that could not start
//
// One kind of substitution has no entry of its own there, exactly as it has none
// in Probe's list and for the same reason: a directory along relPath that has
// become a link out of the root is refused by os.Root as it resolves, so nothing
// outside the library is read, but the refusal carries neither ErrNotRegularFile
// nor an fs sentinel and arrives as a plain error. Issue #96.
//
// No error it returns names the file, on the rule the package comment states.
// ffmpeg glues the input path into every one of its own diagnostics, so those
// are logged here and go no further.
func (t *Thumbnailer) Extract(ctx context.Context, rootPath, relPath string, duration time.Duration) ([]byte, error) {
	if !filepath.IsAbs(rootPath) {
		return nil, errors.New("media: an absolute library root is required")
	}
	// The stored form, checked for the reason Probe checks it: the value has
	// been through a database, and a corrupt row should be a refusal rather than
	// a syscall.
	name := filepath.FromSlash(relPath)
	if !filepath.IsLocal(name) {
		return nil, errors.New("media: a path inside the library root is required")
	}
	offset, err := thumbnailOffset(duration)
	if err != nil {
		return nil, err
	}
	// An absolute root joined with a local name is absolute, which is what makes
	// the argv in thumbnailArgs safe without a -- terminator. See there.
	path := filepath.Join(rootPath, name)

	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	// Opened here and held for the run, exactly as Probe does. The open is what
	// states the policy — a regular file, inside the root, that cannot park this
	// call on a named pipe — and ffmpeg re-opening the same path afterwards is
	// the hole issue #95 tracks for ffprobe, unchanged in kind by being a second
	// binary.
	file, _, err := openInRoot(rootPath, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	stdout, stderr, runErr := t.run(ctx, path, offset)

	// The terminus for ffmpeg's diagnostics: it names the input file in all of
	// them, and nothing downstream of this package may see a path. Only the first
	// line, because a library of broken files would otherwise fill the add-on's
	// journal.
	if diagnostics := firstLine(string(stderr.Bytes())); diagnostics != "" {
		t.logger.Warn("ffmpeg reported a problem", "path", path, "output", diagnostics)
	}

	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return nil, fmt.Errorf("running ffmpeg: %w", runErr)
		}
		// A signal is not a verdict, on the rule ProbeError states: ExitCode
		// reports -1 for a process killed by one, and blaming a title for the Pi
		// running out of memory would be wrong.
		if exitErr.ExitCode() < 0 {
			return nil, ErrExtractInterrupted
		}
		return nil, &ExtractError{ExitCode: exitErr.ExitCode()}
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
	if len(image) < len(jpegMagic) || !bytes.HasPrefix(image, jpegMagic) {
		return nil, ErrNoFrame
	}
	// Copied out of the buffer, which the caller has no reason to know is shared
	// with anything, and which is the whole retained cost of this call.
	return append([]byte(nil), image...), nil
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

// thumbnailArgs builds the command line for one extraction.
//
// The safety argument differs from probeArgs' and is worth stating, because the
// conclusion is the same but the reason is not. ffprobe takes its input as a
// trailing operand, so a -- terminator is what keeps a path from being read as a
// flag. ffmpeg has no such terminator — it would be parsed as a filename — and
// needs none: the path is the operand of -i and is consumed by that flag
// positionally, so it can never be read as an option however it begins. What
// remains is a path that could be taken for a protocol specification, and that
// is closed by -protocol_whitelist file together with the path being absolute:
// an absolute root joined with a local name begins with a separator, which no
// protocol prefix does.
//
// -ss precedes -i deliberately. Before the input it is an input option and the
// demuxer seeks to the keyframe at that point; after it, ffmpeg decodes the
// whole file up to the offset and throws it away — the difference between one
// seek and reading a gigabyte across SMB for a single frame.
//
// -nostdin because this process has a standard input and ffmpeg would read it.
// -map 0:V:0 to take the first video track that is not an attached picture —
// capital V is what excludes cover art, which sits at pts 0 and would leave the
// seek landing past it — and -frames:v 1 to stop after one.
//
// -format_whitelist is the other half of the safety argument above. The protocol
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
func thumbnailArgs(path string, offset time.Duration) []string {
	return []string{
		// Changing anything below — a flag here, or any of the thumbnail
		// constants it renders — means bumping ThumbnailRecipe. Nothing enforces
		// it, and forgetting is silent and permanent: the identifier does not
		// move, so every scan finds the old frame with a stat and no file is ever
		// regenerated.
		// Not merely quiet: ffmpeg prints a build banner to stderr at the default
		// level, and any stderr at all is treated as a warning worth logging. A
		// chattier level means one warning per file in a scan.
		"-hide_banner",
		"-v", "error",
		"-nostdin",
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
		// list moves with indexedContainers, which media.ExtractableContainer
		// answers from, but not by copying it: admitting a container there needs
		// the demuxer that reads it named here, and the two vocabularies do not
		// line up term for term.
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2",
		// 'f' rather than 'g': ffmpeg's duration parser refuses exponent
		// notation, which 'g' produces past four digits — so 'g' would work on
		// short files and fail on everything over about three hours.
		"-ss", strconv.FormatFloat(offset.Seconds(), 'f', 3, 64),
		"-i", path,
		// Capital V, which selects the first video stream that is not an
		// attached picture — lowercase v would include one. A file carrying
		// cover art ahead of the feature would otherwise have the artwork
		// chosen, and since a still sits at pts 0 the seek below would land
		// past it and the run would produce no frame at all. internal/media
		// already refuses cover art on the probe side, in isCoverArt, for the
		// same reason muxers disagree about how to mark it.
		"-map", "0:V:0",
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

// run executes ffmpeg against one file and returns its captured output.
//
// A non-zero exit is returned in err rather than being interpreted here, for the
// reason Prober.run gives: the caller decides what the status means.
//
// ctx already carries the per-extraction deadline. cmd.WaitDelay is what makes a
// deadline effective against a process that ignores it — killing one still
// leaves Wait blocked on the output pipes until the delay expires.
func (t *Thumbnailer) run(ctx context.Context, path string, offset time.Duration) (stdout, stderr *cappedBuffer, err error) {
	stdout = &cappedBuffer{limit: maxImage}
	stderr = &cappedBuffer{limit: maxStderr}

	cmd := exec.CommandContext(ctx, t.binary, thumbnailArgs(path, offset)...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	// An empty environment, for the reason Prober.run gives at length: the
	// stream-signing key arrives through the environment precisely because a
	// command line is world-readable, and handing it to a process that parses
	// bytes nobody here wrote would undo that. The binary is already an absolute
	// path, so not even PATH is needed.
	cmd.Env = []string{}

	err = cmd.Run()
	// A cancelled or expired context surfaces as a signal in err, which says
	// nothing about which of the two it was. Only on the failing path: an
	// extraction that finished a moment before the deadline produced a usable
	// image, and throwing it away would turn a success into a retry.
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stdout, stderr, ctxErr
		}
	}
	return stdout, stderr, err
}
