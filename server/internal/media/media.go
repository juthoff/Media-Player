package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// defaultBinary is what New looks for on PATH when Options.Binary is empty.
	// The add-on image ships ffmpeg, which is where this comes from.
	defaultBinary = "ffprobe"

	// defaultProbeTimeout bounds one file. ffprobe on a local file answers in
	// milliseconds; thirty seconds is generous even for a large file over a
	// congested SMB link, and short enough that a wedged mount costs a scan half
	// a minute per file rather than the whole night.
	defaultProbeTimeout = 30 * time.Second

	// waitDelay is how long Run waits after the context is done before closing
	// the pipes and giving up on the child. Killing a process does not unblock
	// Wait if a grandchild still holds the write end, and ffprobe has none — but
	// the delay costs nothing when it is not needed and is the difference
	// between a bounded probe and a leaked goroutine when it is.
	waitDelay = 5 * time.Second

	// unknownContainer is what Container reports for a file this package cannot
	// name: an MP4 whose extension is neither of the two the index carries, or a
	// clean probe that named no format at all. Reporting an empty string in a
	// reason served to a household would be worse than saying so.
	unknownContainer = "unknown"
)

// Options configures New.
type Options struct {
	// Binary is the ffprobe executable. Empty means "ffprobe", found on PATH.
	// A value containing a separator is used as the path directly.
	Binary string
	// Timeout bounds one call to Probe end to end — the ffprobe run and the box
	// walk that follows it. Zero or negative selects defaultProbeTimeout.
	Timeout time.Duration
	// Logger receives what a probe could not do but did not fail over: ffprobe's
	// diagnostics, and an unreadable box layout. Required.
	Logger *slog.Logger
}

// Prober inspects media files by running ffprobe.
//
// It is safe for concurrent use: it holds no mutable state, and every call gets
// its own process and its own file handle. That is also its cost — one process
// and one open file per call — so the caller is what bounds how many run at
// once. A scanner walking five thousand files must not start five thousand
// goroutines here.
//
// The binary is resolved once, by New. Resolving per file would turn a
// deployment without ffmpeg into one failure per file instead of one failure at
// startup, and would let a mid-scan change to PATH alter what a scan means.
type Prober struct {
	// binary is the resolved absolute path to ffprobe.
	binary string
	// timeout bounds one probe.
	timeout time.Duration
	// logger receives the diagnostics that do not become errors.
	logger *slog.Logger
}

// New resolves the ffprobe binary and returns a Prober that uses it.
//
// It returns an error wrapping ErrProbeUnavailable when there is no such
// binary, which is the deployment's problem rather than any file's, and is
// worth telling apart from a library full of broken files. A nil Options.Logger
// is a programming error and comes back as a plain error.
func New(opts Options) (*Prober, error) {
	if opts.Logger == nil {
		return nil, errors.New("media: a logger is required")
	}

	name := opts.Binary
	if name == "" {
		name = defaultBinary
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		// Both causes, because an operator debugging the add-on needs to tell a
		// missing ffmpeg package from one installed without an execute bit.
		return nil, fmt.Errorf("locating %q: %w: %w", name, ErrProbeUnavailable, err)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}

	return &Prober{binary: binary, timeout: timeout, logger: opts.Logger}, nil
}

// Binary returns the resolved ffprobe path, so that a startup log line can
// record which one a scan will use.
func (p *Prober) Binary() string { return p.binary }

// Probe inspects one file and returns what ffprobe read from it, together with
// a verdict on whether it can be direct-played.
//
// The file is named the way the index holds it: rootPath is the library root's
// absolute mount point, relPath the slash-relative path beneath it that the
// scanner's walk produced. They are taken separately rather than joined by the
// caller because this package opens the file beneath that root, so a component
// that has become a symbolic link out of the library cannot be read.
//
// A file that reads fine but will not play is not an error — it comes back with
// Playable false and a reason, because ADR 0005 requires such a file to be
// recorded and surfaced rather than dropped. An error means there was nothing to
// inspect at all, and it is one of:
//
//   - *ProbeError, matched with errors.As, when ffprobe ran and refused the file
//   - ErrNotRegularFile, when something other than a regular file stands where
//     the walk saw one — the last component of relPath only; see below
//   - ErrOutputTooLarge, when ffprobe printed more than the cap allows
//   - ErrMalformedOutput, when it exited cleanly and printed something that is
//     not the document this package reads
//   - ErrProbeInterrupted, when a signal killed it before it could exit
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the probe outlived Options.Timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, or an ffprobe that could not be started at all
//
// One kind of substitution has no entry of its own there: a directory along
// relPath that has become a link out of the root. os.Root refuses it as it
// resolves, so nothing outside the library is read, but the refusal carries
// neither ErrNotRegularFile nor an fs sentinel and so arrives as a plain error.
// The scanner then records the file as unreadable rather than as substituted —
// both true, and not the more useful of the two. Issue #96.
//
// No error it returns names the file. The scanner records these against an
// unmatched_file row whose reason reaches clients, and the contract forbids
// disclosing a filesystem path; ffprobe's own diagnostics, which do name the
// file, are logged here and go no further.
//
// The whole call is bounded by Options.Timeout, applied to a context derived
// from ctx, so a caller that cancels earlier still wins.
func (p *Prober) Probe(ctx context.Context, rootPath, relPath string) (Info, error) {
	if !filepath.IsAbs(rootPath) {
		return Info{}, errors.New("media: an absolute library root is required")
	}
	// The stored form: slash-relative and never escaping, as the scanner's walk
	// produces it. Checked anyway, because the value has been through a database
	// since then and a corrupt row should be a refusal rather than a syscall.
	name := filepath.FromSlash(relPath)
	if !filepath.IsLocal(name) {
		return Info{}, errors.New("media: a path inside the library root is required")
	}
	// An absolute root joined with a local name is absolute, which is what the
	// trailing -- in probeArgs relies on: it can neither begin with a dash nor be
	// read as a protocol prefix.
	path := filepath.Join(rootPath, name)

	// Derived once, here rather than around the exec alone, so that the box walk
	// below is bounded by the same deadline. Its reads are individually cheap but
	// there can be a thousand of them, and over a congested mount that is where a
	// scan would otherwise overrun without ffprobe ever being slow.
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	file, stat, err := openInRoot(rootPath, name)
	if err != nil {
		return Info{}, err
	}
	defer file.Close()

	output, err := p.output(ctx, path)
	if err != nil {
		return Info{}, err
	}

	isMP4 := isMP4Family(output.Format.FormatName)
	container := output.Format.FormatName
	switch {
	case isMP4:
		// One demuxer serves the whole MP4 family, so ffprobe cannot tell an
		// .mp4 from an .m4v and the extension is the only thing that can. Taken
		// from the stored name rather than from anything the filesystem
		// resolved, so it describes the file the index names.
		container = containerFromExtension(name)
	case container == "":
		container = unknownContainer
	}
	// There is no third arm: a non-MP4 file keeps ffprobe's demuxer name
	// verbatim, comma list and all, and that string reaches the household as
	// "unsupported container: matroska,webm".

	// MP4 only; the walk describes no other format. It never fails a probe
	// either: not knowing where moov sits is a nil field, not a broken file.
	var faststart *bool
	if isMP4 {
		faststart, err = scanFaststart(ctx, file, stat.Size())
		if err != nil {
			p.logger.Warn("could not read the file's box layout", "path", path, "error", err)
			faststart = nil
		}
	}

	video := selectStream(output.Streams, "video", isCoverArt)
	audio := selectStream(output.Streams, "audio", nil)

	info := Info{
		Container:       &container,
		VideoCodec:      reportedCodec(video),
		AudioCodec:      reportedCodec(audio),
		DurationSeconds: durationOf(output, video),
		BitrateBps:      parseInt(output.Format.BitRate),
		Faststart:       faststart,
	}
	// Both or neither: a width without a height describes no frame.
	if video != nil && video.Width > 0 && video.Height > 0 {
		width, height := video.Width, video.Height
		info.Width, info.Height = &width, &height
	}
	info.Playable, info.PlayabilityReason = verdict(isMP4, container, video, audio)

	return info, nil
}

// output runs ffprobe and decodes what it printed.
//
// The four failure modes are kept apart here so that Probe reads as the happy
// path: a process that would not run at all, a process that ran and rejected the
// file, output past the size cap, and output that is not the document this
// package expects. The first two take precedence over the cap — a rejected file
// should report why it was rejected, not that its error output was long.
func (p *Prober) output(ctx context.Context, path string) (probeOutput, error) {
	stdout, stderr, runErr := p.run(ctx, path)

	// The terminus for ffprobe's diagnostics: it glues the absolute path into
	// every one of them, and errors from here become rows served to clients. Only
	// the first line is kept, because a library of broken files would otherwise
	// write eight kibibytes each into the add-on's journal.
	if diagnostics := firstLine(string(stderr.Bytes())); diagnostics != "" {
		p.logger.Warn("ffprobe reported a problem", "path", path, "output", diagnostics)
	}

	var output probeOutput
	// Decoding before inspecting runErr, because a failed run is exactly where
	// the -show_error object lives. A body that will not parse is not worth
	// reporting on this path; the exit status already says the file was refused.
	decodeErr := json.Unmarshal(stdout.Bytes(), &output)

	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return probeOutput{}, fmt.Errorf("running ffprobe: %w", runErr)
		}
		// A signal is not a verdict. ExitCode reports -1 for a process killed by
		// one, and a scan that recorded "exited with status -1" against the file
		// would blame a title for the Pi running out of memory.
		if exitErr.ExitCode() < 0 {
			return probeOutput{}, ErrProbeInterrupted
		}
		probeErr := &ProbeError{ExitCode: exitErr.ExitCode()}
		if decodeErr == nil && output.Error != nil {
			probeErr.Code = output.Error.Code
			probeErr.Message = output.Error.String
		}
		return probeOutput{}, probeErr
	}

	if stdout.overflow {
		return probeOutput{}, ErrOutputTooLarge
	}
	if decodeErr != nil {
		return probeOutput{}, fmt.Errorf("%w: %w", ErrMalformedOutput, decodeErr)
	}
	return output, nil
}

// pathFree wraps a filesystem error with what was being attempted, keeping the
// filename out of it.
//
// An *fs.PathError renders as "open /mnt/media/Film.mp4: permission denied", and
// every error this package returns may end up in an unmatched_file row the
// contract serves to clients. Unwrapping to the bare syscall error drops the
// path while keeping what callers match on: errors.Is against fs.ErrNotExist and
// fs.ErrPermission still holds.
func pathFree(op string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("%s: %w", op, pathErr.Err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// firstLine returns the first line of s with surrounding space removed.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// containerFromExtension derives the container name from the file's own
// extension, lowercased and without the dot.
//
// Only the two the index carries are accepted. The extension is the one piece of
// a filename that reaches a required contract field, and the field is documented
// as holding mp4 or m4v; anything else would put arbitrary bytes from a
// filename in front of whoever renders it. The scanner filters on the same two
// extensions, so the fallback is unreachable in production.
func containerFromExtension(path string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if slices.Contains(indexedContainers, ext) {
		return ext
	}
	return unknownContainer
}

// durationOf prefers the container's runtime over the video track's, because the
// container's is what a player's scrub bar shows. It falls back to the track for
// the files whose container header reports nothing.
func durationOf(output probeOutput, video *probeStream) *float64 {
	if d := parseFloat(output.Format.Duration); d != nil {
		return d
	}
	if video != nil {
		return parseFloat(video.Duration)
	}
	return nil
}
