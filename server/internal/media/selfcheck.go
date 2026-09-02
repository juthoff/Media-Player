// selfcheck.go proves, once at construction, that the ffprobe or ffmpeg New
// and NewThumbnailer just resolved actually accepts the flags probeArgs and
// thumbnailArgs build — rather than deferring that discovery to the first
// scan's warning spam (an extraction-side rejection) or, worse, a full
// rescan's mass deletion (a probe-side one). See issue #208, and New's and
// NewThumbnailer's own doc comments for the consequence each side risks.
package media

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"time"
)

const (
	// selfCheckTimeout bounds each of the two argv self-checks, end to end.
	//
	// Generous rather than tight, and deliberately so: the synthetic frame
	// both checks decode is 64x64 and a tenth of a second long, so a healthy
	// binary answers in low tens of milliseconds, and this cost is paid once
	// per process start, not once per file. What ten seconds actually bounds
	// is a wedged or badly misconfigured binary, so construction fails fast
	// rather than hanging main forever — not the ordinary case, which never
	// comes close to it.
	selfCheckTimeout = 10 * time.Second

	// selfCheckSource is the -f lavfi input both self-checks read: a small,
	// short, synthetic black frame that libavdevice's lavfi virtual device
	// builds on request, rather than a file this package would have to
	// write, mux and clean up. Both ffprobe and ffmpeg open it identically,
	// and neither self-check needs -protocol_whitelist or -format_whitelist
	// to reach it: lavfi is a demuxer libavformat opens directly against the
	// filter graph, not a URL that goes through the protocol layer those two
	// flags gate, so a whitelist naming neither still admits it.
	selfCheckSource = "color=c=black:s=64x64:d=0.2"
)

// verifyProbeArgv proves that binary — the ffprobe New just resolved —
// accepts probeArgs' own resource bounds: -max_pixels, -max_alloc and
// -max_streams, the three flags #206 added. It runs exactly those three,
// and nothing else probeArgs carries, against selfCheckSource, and returns
// an error wrapping ErrProbeArgvRejected naming ffprobe's own diagnostic
// when the run fails.
//
// Deliberately narrower than probeArgs itself, rather than probeArgs run
// against a different input. -v error, -protocol_whitelist and the
// -show_* trio are old, universally supported flags this check has no
// reason to distrust; -format_whitelist is not probeArgs' to carry in the
// first place (see that function's own comment on why the probe side
// declines to narrow the demuxer). What #206 actually put at risk is the
// three resource bounds checked here, and narrowing to just them is also
// what keeps this check needing no protocol or format whitelist at all —
// selfCheckSource's own comment is why a synthetic lavfi source does not
// have to satisfy either.
func verifyProbeArgv(ctx context.Context, binary string) error {
	args := []string{
		"-v", "error",
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		"-max_streams", strconv.Itoa(maxProbeStreams),
		"-f", "lavfi",
		"-i", selfCheckSource,
	}
	return runSelfCheck(ctx, binary, args, ErrProbeArgvRejected)
}

// verifyExtractArgv is verifyProbeArgv's counterpart for the ffmpeg
// NewThumbnailer resolves, proving thumbnailArgs' own additions —
// -threads, -filter_threads, -max_pixels and -max_alloc, the four flags
// #195 added — are accepted before any file from the library is ever
// handed to it. An error wraps ErrExtractArgvRejected and names ffmpeg's
// own diagnostic.
//
// Narrower than thumbnailArgs for the same reason verifyProbeArgv is
// narrower than probeArgs: -protocol_whitelist and -format_whitelist are
// old, stable flags, and admitting a genuine MP4-family file through the
// latter would need this check to mux one first rather than read a
// synthetic frame directly, for a risk #195 never named. -nostdin,
// -hide_banner, -pix_fmt, -q:v, -ss and the scale filter shape the output
// rather than gate the argv, so they are left out too. -c:v mjpeg is kept
// even though it predates #195, because thumbnailArgs always demands it —
// a deployment without an MJPEG encoder has nothing this package can do
// for it regardless of which flag triggers the failure, so there is no
// reason to hide that from this check.
func verifyExtractArgv(ctx context.Context, binary string) error {
	args := []string{
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		"-filter_threads", "1",
		"-threads", "1",
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		"-f", "lavfi",
		"-i", selfCheckSource,
		"-frames:v", "1",
		"-f", "image2",
		"-c:v", "mjpeg",
		"-",
	}
	return runSelfCheck(ctx, binary, args, ErrExtractArgvRejected)
}

// runSelfCheck runs one self-check argv against binary and turns anything
// but a clean exit into an error wrapping rejectedErr, carrying binary's own
// first line of diagnostics — which is what lets the message name the
// specific flag or filter that was rejected, since neither ffprobe nor
// ffmpeg exposes that as anything more structured than a stderr line for an
// unrecognised option.
//
// Any non-zero exit is treated as a rejection, deliberately without trying
// to distinguish "an option was unrecognised" from any other reason a
// known-good synthetic frame might fail: whichever it is, a binary that
// cannot process its own trivial input is not one this package can run
// against a household's files either, and telling the reasons apart would
// need parsing prose whose wording the ffmpeg build chooses. A run that
// outlives selfCheckTimeout is reported the same way, through ctx.Err()
// rather than the process's own exit status, so the message says the
// binary never answered rather than naming an exit code that was never
// produced.
//
// Deliberately run as a direct exec, never through internal/memlimit's
// trampoline even when a caller configures MemoryLimit: this proves the
// argv itself is accepted, which is #208's whole concern, not that the
// configured RLIMIT_AS ceiling is survivable on this build — a related but
// distinct risk #216 already tracks as open and unmeasured against the
// add-on's real ffmpeg. Folding that into this check would make a startup
// failure ambiguous between "this binary cannot run this argv at all" and
// "the ceiling is too tight for this binary to start under", which call for
// different fixes — pin the deployment's ffmpeg build for the first, widen
// the ceiling for the second — and reporting them as one would leave an
// operator guessing which.
func runSelfCheck(ctx context.Context, binary string, args []string, rejectedErr error) error {
	ctx, cancel := context.WithTimeout(ctx, selfCheckTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// Empty rather than inherited, on the same rule Prober.run and
	// Thumbnailer.run apply to every real exec in this package: nothing this
	// check runs needs anything from the environment, and it is still a
	// process running with this one's own privileges.
	cmd.Env = []string{}

	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("%w: %s did not answer a self-test run within %s: %w",
				rejectedErr, binary, selfCheckTimeout, ctxErr)
		}
		if diagnostic := firstLine(stderr.String()); diagnostic != "" {
			return fmt.Errorf("%w (%s): %s", rejectedErr, binary, diagnostic)
		}
		return fmt.Errorf("%w (%s): %v", rejectedErr, binary, err)
	}
	return nil
}
