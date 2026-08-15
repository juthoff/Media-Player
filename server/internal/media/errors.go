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
	// response large enough to hit the cap is a file crafted to exhaust memory,
	// not a library the scanner should keep reading.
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

	// ErrProbeInterrupted reports that ffprobe was killed by a signal rather
	// than exiting on its own.
	//
	// The OOM killer on a Pi is the case that matters. It says nothing about the
	// file, so it is deliberately not a ProbeError: recording it against the file
	// would publish a verdict on a title that is very likely fine, and leave it
	// there until someone rescans.
	ErrProbeInterrupted = errors.New("media: ffprobe was killed before it finished")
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
	// object, which happens when it fails before it has anything to report.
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
