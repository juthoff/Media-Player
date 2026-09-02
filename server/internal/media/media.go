package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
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

	// probeDescriptorPath is the argument Probe and Extract hand ffprobe and
	// ffmpeg in place of the file's own path. cmd.ExtraFiles puts the verified
	// descriptor openInRoot returned at index 0, which lands at file descriptor
	// 3 in the child's own table — standard input, output and error always
	// occupy 0, 1 and 2, with or without a pipe attached to them, so an
	// ExtraFiles slice of one is always 3 regardless of what Cmd.Stdout and
	// Cmd.Stderr are set to. /dev/fd/3 is what the kernel resolves back to that
	// open file rather than a name the child would have to walk for itself, so
	// what it reads is the file this package already fstat'd, not whatever the
	// same name resolves to by the time the child gets to it.
	//
	// Both platforms this repository targets spell it the same way and reach
	// the same open file, by two different mechanisms: /dev/fd is a symlink to
	// /proc/self/fd on linux, where opening the entry re-opens the underlying
	// inode — a fresh file description, its own offset, and a fresh permission
	// check against the file's own mode — while darwin's /dev/fd entries are
	// documented as equivalent to dup(2), which hands the child this process's
	// own description and offset. Nothing here depends on which: that
	// descriptor is still at offset zero when the child is forked, because the
	// one read this package makes of it is scanFaststart's ReadAt, which runs
	// after the probe has finished and moves no offset in any case.
	//
	// A fixed string rather than one built per call, and that is the point of
	// it: unlike the joined path it replaces, nothing about a file's name or a
	// library's layout can ever reach this argument, so the safeguards the two
	// argv builders used to carry for a real path — probeArgs' trailing --,
	// thumbnailArgs' reliance on an absolute path for its protocol-whitelist
	// argument — no longer have anything untrusted to defend against.
	//
	// What it does still carry is a protocol. There is no scheme in front of
	// it, so the child opens it through libavformat's file protocol like any
	// other path: both argvs must keep "file" in their -protocol_whitelist or
	// the input itself will not open at all.
	probeDescriptorPath = "/dev/fd/3"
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
	// MemoryLimit bounds the total virtual memory one ffprobe run may use,
	// applied via internal/memlimit's re-exec trampoline. Zero disables the
	// trampoline entirely — this is not "select a default" the way a
	// non-positive Timeout is; every Probe call runs ffprobe directly, exactly
	// as it did before this field existed. cmd/mediaserver passes
	// ProbeMemoryLimit, so the shipped server probes through the trampoline;
	// zero is what an embedder or a test that asks for nothing gets, and is
	// what keeps a caller that does not answer Dispatch (below) from
	// re-execing itself instead of reaching ffprobe.
	//
	// A nonzero value has two preconditions the type alone does not carry.
	// First, the calling binary's own main (or, in a test, TestMain) must
	// call memlimit.Dispatch as its first statement — New has no way to
	// verify this, and a caller that skips it will have every probe spawn
	// itself over and over rather than ever reaching ffprobe; see
	// cmd/mediaserver's main and internal/media's own TestMain for the
	// pattern to copy. Second, the ceiling is enforced on linux only — on
	// every other GOOS the trampoline still runs but applies no bound,
	// exactly as if this were left zero, which is what keeps a developer's
	// darwin machine working unchanged.
	MemoryLimit uint64
	// SkipArgvSelfCheck disables the argv self-check New otherwise runs once
	// against the resolved binary — see New's own doc comment and
	// verifyProbeArgv for what that check does and why it exists (issue
	// #208). False is what every real deployment wants: cmd/mediaserver
	// never sets this.
	//
	// It exists for a caller that stands ffprobe up as a fake process to
	// test its own handling of a real process's failures — a non-zero exit,
	// a signal, output past a cap — rather than to answer a self-check
	// plausibly. Two packages in this repository do exactly that:
	// internal/media's own fake-ffprobe harness (media_test.go's newFake,
	// through NewForTest) and internal/scanner's (scanner_test.go's
	// fakeFFprobe). Against either, running the real check would fail
	// construction outright for every scenario that stages a non-zero exit
	// on purpose, and — for a fake that logs what it was asked about, the
	// way internal/scanner's does — would also record the self-check's own
	// synthetic invocation as a call against no real file, corrupting every
	// assertion built on that log.
	SkipArgvSelfCheck bool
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
	// self is this process's own executable, resolved once by New when
	// memoryLimit is nonzero — it is the trampoline run builds invoke instead
	// of binary directly. On linux it is "/proc/self/exe" rather than a path
	// resolved once, which is what survives an add-on upgrade replacing the
	// binary mid-run; see resolveTrampolineSelf. Empty when the trampoline is
	// disabled.
	self string
	// memoryLimit is Options.MemoryLimit, carried through unchanged. Zero
	// disables the trampoline; see that field's comment for why this is not
	// treated as "select a default".
	memoryLimit uint64
}

// New resolves the ffprobe binary and returns a Prober that uses it.
//
// It returns an error wrapping ErrProbeUnavailable when there is no such
// binary, which is the deployment's problem rather than any file's, and is
// worth telling apart from a library full of broken files. A nil Options.Logger
// is a programming error and comes back as a plain error.
//
// Once a binary is resolved, New runs it once more, against a synthetic
// self-test frame rather than any file from the library, proving it accepts
// probeArgs' own resource bounds — -max_pixels, -max_alloc and -max_streams,
// the three flags #206 added — before a scan is ever started. A rejection
// returns an error wrapping ErrProbeArgvRejected instead of a Prober that
// looks usable and is not: an ffprobe old enough, or built without a filter
// one of those flags touches, would otherwise reject every probe it is ever
// given identically, which a full rescan reads as every file having vanished
// and answers by deleting the library rather than merely one title (issue
// #208). See verifyProbeArgv for what the check runs and why it is narrower
// than probeArgs itself, and Options.SkipArgvSelfCheck for the only callers
// that should ever disable it.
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
	if !opts.SkipArgvSelfCheck {
		if err := verifyProbeArgv(context.Background(), binary); err != nil {
			return nil, err
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}

	self, memoryLimit := resolveTrampolineSelf(opts.MemoryLimit, opts.Logger, "probes")

	return &Prober{
		binary:      binary,
		timeout:     timeout,
		logger:      opts.Logger,
		self:        self,
		memoryLimit: memoryLimit,
	}, nil
}

// resolveTrampolineSelf resolves this process's own executable for
// internal/memlimit's trampoline, when limitBytes is nonzero, for both New
// and NewThumbnailer.
//
// It degrades rather than fails: an os.Executable() error here is a fact
// about the container (no /proc, or a binary deleted out from under a live
// process) rather than a programming fault, and New/NewThumbnailer must not
// turn "the trampoline's own path could not be resolved" into a boot refusal
// the same way they already decline to over a missing ffprobe or ffmpeg —
// what's returned instead disables the trampoline for this instance (a zero
// memoryLimit, same as an Options.MemoryLimit of zero), and the logger is
// told why. what names the caller in that log line, e.g. "probes" or
// "extractions".
//
// /proc/self/exe rather than os.Executable()'s own resolution, on linux
// specifically: an add-on upgrade that replaces the binary in place while
// this process is still running leaves os.Executable()'s answer — already
// resolved to a path — pointing at a deleted inode, and every subsequent
// exec of that cached path fails. /proc/self/exe is a magic symlink the
// kernel re-resolves on every open, immune to the rename-and-replace an
// upgrade performs. Every other platform, and a linux host with no /proc
// mounted, falls back to os.Executable().
func resolveTrampolineSelf(limitBytes uint64, logger *slog.Logger, what string) (self string, memoryLimit uint64) {
	if limitBytes == 0 {
		return "", 0
	}
	if runtime.GOOS == "linux" {
		if _, err := os.Lstat("/proc/self/exe"); err == nil {
			return "/proc/self/exe", limitBytes
		}
	}
	resolved, err := os.Executable()
	if err != nil {
		// Error, not Warn: this degrades a bound #212 exists to enforce, and
		// nothing on getServerInfo or getHealth surfaces the degraded state
		// today, so the log line is the only signal an operator gets.
		logger.Error(
			"resolving this process's own executable for the memory-limit trampoline failed; "+
				"will run without #212's aggregate memory bound",
			"subsystem", what, "error", err)
		// INVARIANT: self and memoryLimit are zeroed together. Prober.run and
		// Thumbnailer.run gate on memoryLimit alone, and would exec "" otherwise.
		return "", 0
	}
	return resolved, limitBytes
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
//     the walk saw one — the last component of relPath, or a component above it
//     that has become a symbolic link out of the library root, which os.Root
//     refuses as it resolves and this package folds into the same sentinel
//     rather than reporting as a plain error (issue #96)
//   - ErrOutputTooLarge, when ffprobe printed more than the cap allows
//   - ErrMalformedOutput, when it exited cleanly and printed something that is
//     not the document this package reads
//   - ErrProbeInterrupted, when a signal killed it before it could exit
//   - ErrProbeMemoryLimitFailed, when Options.MemoryLimit is set and the
//     trampoline could not apply its ceiling or could not start ffprobe at all,
//     so nothing ever read this file — a fact about the machine, not about it
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the probe outlived Options.Timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, or an ffprobe that could not be started at all
//
// No error it returns names the file. The scanner records these against an
// unmatched_file row whose reason reaches clients, and the contract forbids
// disclosing a filesystem path. ffprobe's own diagnostics no longer name the
// file either — what it is handed is probeDescriptorPath — but they are still
// logged here and go no further, because the rule is about what this package
// returns rather than about what one argv happens to expose.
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
	// Never reaches ffprobe's argv any more — probeArgs hands it
	// probeDescriptorPath instead — so this is kept only for what a caller
	// cannot get from the descriptor alone: a name to attach to a diagnostic
	// logged below, and to scanFaststart's own warning.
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

	output, err := p.output(ctx, file, path)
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
	//
	// Positional reads only from here: on darwin /dev/fd/3 is a dup(2) of this
	// descriptor, so the child just run may have moved its offset.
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
	// Independent of each other, unlike Width and Height: bits_per_raw_sample
	// is absent from ffprobe's output far more often than pix_fmt is, and a
	// pix_fmt alone already says something about decode cost.
	if video != nil {
		info.PixFmt = reportedPixFmt(video)
		info.BitsPerRawSample = parseInt(video.BitsPerRawSample)
		// The index joins them for the same reason and one step further: a
		// stream with neither a stated geometry nor a nameable codec is still
		// one -map can target, so long as ffprobe named its number. A document
		// that omitted the number is the one case this does not carry forward —
		// video.Index is nil there too, and Info.VideoStreamIndex stays nil with
		// it rather than defaulting to a stream this package never confirmed.
		info.VideoStreamIndex = video.Index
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
//
// file is the descriptor openInRoot already verified, and is what ffprobe
// actually reads: it reaches the child at fd 3 and the argv names it as
// probeDescriptorPath. path is never handed to ffprobe at all and is here for
// the log line alone — which is the one place a real name is still wanted,
// since ffprobe's own diagnostics now say /dev/fd/3, and that identifies
// nothing in a scan of five thousand files. It must go no further than that
// line: nothing returned from here may carry it.
func (p *Prober) output(ctx context.Context, file *os.File, path string) (probeOutput, error) {
	stdout, stderr, runErr := p.run(ctx, file)

	// The terminus for ffprobe's diagnostics: it glues its input argument —
	// probeDescriptorPath, not the file's own path — into every one of them,
	// and errors from here become rows served to clients. Only the first line
	// is kept, because a library of broken files would otherwise write eight
	// kibibytes each into the add-on's journal.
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
		// Nor, when the trampoline is in play, is an ordinary positive exit
		// automatically one either — memlimit.Dispatch's own failure paths
		// exit positive on purpose (see that package's comment), so a
		// mis-applied ceiling or a stale binary path would otherwise read as
		// this file's own refusal and delete its row on the next scan. Only
		// checked when a limit was actually configured: cmd/mediaserver's
		// real Prober sets one (ProbeMemoryLimit), but a Prober built with
		// Options.MemoryLimit left at zero — every caller before #212, and
		// every fake-backed test in this package today — never reaches
		// ffprobe's own exit codes through this branch at all.
		if p.memoryLimit > 0 && memlimit.Failed(exitErr.ExitCode()) {
			return probeOutput{}, ErrProbeMemoryLimitFailed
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
