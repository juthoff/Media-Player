package media

import (
	"errors"
	"fmt"
)

var (
	// ErrProbeUnavailable reports that the ffprobe binary could not be found.
	// New returns it wrapped, so a caller can tell "this deployment has no
	// ffprobe" from "this file is broken" without matching on a message.
	ErrProbeUnavailable = errors.New("media: ffprobe was not found")

	// ErrOutputTooLarge reports that ffprobe printed more than this package is
	// willing to hold. A well-formed probe of a film is a few kilobytes; a
	// response large enough to hit the cap is a fact about that file's content,
	// the same way a *ProbeError is, not about the machine that ran ffprobe —
	// though this package cannot tell a file crafted to exhaust memory from one
	// that honestly has that much to describe, so it does not rule on which.
	ErrOutputTooLarge = errors.New("media: the ffprobe output exceeded the size limit")

	// ErrMalformedOutput reports that ffprobe exited cleanly and printed
	// something this package could not read as its document.
	//
	// It is distinct from ProbeError because the two call for opposite
	// responses: a refused file is a fact about that file, worth recording
	// against it, while output nobody can parse says the ffprobe on this machine
	// is not the one this package was written against — which is true of every
	// remaining file and is a reason to stop rather than to keep going.
	ErrMalformedOutput = errors.New("media: the ffprobe output could not be read")

	// ErrNotRegularFile reports that what was probed is not a regular file: a
	// directory, a device node, a socket, a named pipe, or a symbolic link
	// standing where the walk saw a file.
	//
	// It is a fact about a descriptor rather than the verdict of a check on a
	// name: Probe decides on an fstat of the file it opened beneath the library
	// root, so nothing outside that root was read to reach here and the entry
	// cannot have changed back in between. It covers the last component of the
	// path only — a directory above it that has become a link out of the root is
	// refused by os.Root before this can be reached, and comes back as a plain
	// error instead (issue #96).
	//
	// A sentinel rather than the plain error it replaces, because the scanner has
	// to tell it apart to record ReasonNotRegularFile against the file while
	// keeping the row it already had. Matching on a message would make that
	// mapping break silently the first time the sentence is reworded.
	ErrNotRegularFile = errors.New("media: the path is not a regular file")

	// ErrProbeInterrupted reports that ffprobe was killed by a signal rather
	// than exiting on its own.
	//
	// The OOM killer on a Pi is the case that matters. It says nothing about the
	// file, so it is deliberately not a ProbeError: recording it against the file
	// would publish a verdict on a title that is very likely fine, and leave it
	// there until someone rescans.
	ErrProbeInterrupted = errors.New("media: ffprobe was killed before it finished")

	// ErrProbeMemoryLimitFailed reports that internal/memlimit's trampoline
	// could not run ffprobe at all — the RLIMIT_AS ceiling could not be
	// applied, or the resolved ffprobe binary could not be started — rather
	// than that ffprobe ran and refused the file.
	//
	// The exit status memlimit.Dispatch leaves behind on either failure is an
	// ordinary positive one, the same shape a real refusal takes, on purpose:
	// see that package's comment for why a signal there would be worse. Probe
	// tells the two apart with memlimit.Failed before ever building a
	// ProbeError, and this is what it returns instead — a fact about the
	// machine that forked ffprobe, not about the file ffprobe was never
	// handed. Only reachable when Options.MemoryLimit is set — which the
	// shipped server does set, through cmd/mediaserver's ProbeMemoryLimit, so
	// a caller must classify this rather than treat it as a value no
	// deployment produces. A caller leaving the limit zero never runs the
	// trampoline and never sees it.
	ErrProbeMemoryLimitFailed = errors.New("media: the memory-limit trampoline could not run ffprobe")

	// ErrExtractUnavailable reports that the ffmpeg binary could not be found.
	// NewThumbnailer returns it wrapped, the counterpart to ErrProbeUnavailable
	// and told apart from it for the same reason: it is a fact about the
	// deployment rather than about any file.
	//
	// The two are separate values even though one package ships both binaries,
	// because an image installed with only one of them is a real state and the
	// consequences differ. No ffprobe means no scan can index anything; no
	// ffmpeg means a scan indexes normally and generates no thumbnails.
	ErrExtractUnavailable = errors.New("media: ffmpeg was not found")

	// ErrExtractTooLarge reports that ffmpeg printed more image than this
	// package is willing to hold. A scaled-down single frame is tens of
	// kilobytes, so output large enough to reach the cap is a file answering
	// with something other than the thumbnail that was asked for.
	ErrExtractTooLarge = errors.New("media: the extracted image exceeded the size limit")

	// ErrNoFrame reports that ffmpeg exited cleanly and wrote nothing.
	//
	// A seek past the end of a shorter-than-advertised file is the case that
	// matters: the container's duration is what fixes the offset, and a
	// container may overstate it. It is a fact about the file rather than about
	// the machine, and it costs that file its thumbnail and nothing more.
	ErrNoFrame = errors.New("media: ffmpeg produced no frame")

	// ErrExtractInterrupted reports that ffmpeg was killed by a signal rather
	// than exiting on its own.
	//
	// The counterpart to ErrProbeInterrupted, and the OOM killer on a Pi is the
	// case that matters here too — more so, because decoding a frame costs far
	// more memory than reading a header does. It says nothing about the file.
	ErrExtractInterrupted = errors.New("media: ffmpeg was killed before it finished")

	// ErrExtractMemoryLimitFailed is ErrProbeMemoryLimitFailed's counterpart
	// for Extract: internal/memlimit's trampoline could not run ffmpeg at
	// all, rather than ffmpeg having run and refused the file. Only
	// reachable when ThumbnailOptions.MemoryLimit is set, which
	// cmd/mediaserver does through ExtractMemoryLimit. It costs the file its
	// picture and nothing more, where its probe-side counterpart stops the
	// scan root: an extraction that never happened leaves the title indexed.
	ErrExtractMemoryLimitFailed = errors.New("media: the memory-limit trampoline could not run ffmpeg")
)

// ProbeError reports that ffprobe ran and refused the file — it is not media,
// or it is media this build of ffprobe cannot demux.
//
// A file that probes cleanly but will not direct-play is not this: that is a
// verdict, carried by Info.Playable and Info.PlayabilityReason. This error means
// there was nothing to render a verdict about.
//
// Code and Message come from ffprobe's own -show_error object rather than from
// its stderr, and that is load-bearing. ffprobe prefixes every stderr
// diagnostic with the absolute path it was given ("/mnt/media/Film.mp4: Invalid
// data found when processing input"), the scanner turns this error into an
// unmatched_file row, and the contract serves that row's reason to clients. The
// -show_error object names the fault without naming the file, so it is safe the
// whole way out. Stderr is logged inside this package and goes no further.
type ProbeError struct {
	// ExitCode is the status ffprobe exited with, always positive. A process
	// killed by a signal never reaches this type — that is ErrProbeInterrupted,
	// because it is a fact about the machine rather than about the file.
	ExitCode int
	// Code is ffprobe's own error code: a negative errno for an operating-system
	// failure, an AVERROR otherwise. Zero when ffprobe printed no error object.
	Code int
	// Message is ffprobe's one-line description of the fault, such as "Invalid
	// data found when processing input". Empty when ffprobe printed no error
	// object — either because it failed before it had anything to report, or
	// because probeArgs' own decode bound cut it off partway through a
	// document it had already begun printing, leaving nothing to parse (#206).
	Message string
}

// Error renders the fault without disclosing which file it was, so that the
// string is safe to persist and to serve.
func (e *ProbeError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("ffprobe exited with status %d", e.ExitCode)
	}
	return "ffprobe rejected the file: " + e.Message
}

// ExtractError reports that ffmpeg ran and refused the file — there was no frame
// in it to grab, or none this build of ffmpeg can decode.
//
// It carries only the exit status, where ProbeError also carries a message.
// ffprobe has -show_error, which names a fault on stdout without naming the
// file; ffmpeg has no equivalent, and writes its diagnostics to stderr with the
// input path glued into them. Those are logged inside this package and go no
// further, so what is left to report out here is the status.
//
// That costs nothing this server acts on: unlike a probe failure, which decides
// whether a file is a title at all, a failed extraction only ever costs a
// thumbnail. Nothing branches on why.
type ExtractError struct {
	// ExitCode is the status ffmpeg exited with, always positive. A process
	// killed by a signal never reaches this type — that is ErrExtractInterrupted.
	ExitCode int
}

// Error renders the fault without disclosing which file it was, so that the
// string is safe to log beside a title's name.
func (e *ExtractError) Error() string {
	return fmt.Sprintf("ffmpeg exited with status %d", e.ExitCode)
}
