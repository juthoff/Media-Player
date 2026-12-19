// selfcheck.go proves, once at construction, that the ffprobe or ffmpeg New
// and NewThumbnailer just resolved can actually run what this package is
// about to ask of it — rather than deferring that discovery to the first
// scan's warning spam (an extraction-side failure) or, worse, a full
// rescan's mass deletion (a probe-side one). See New's and NewThumbnailer's
// own doc comments for the consequence each side risks.
//
// Three independent things are proved, each in a pair of checks. That the
// flags probeArgs and thumbnailArgs build are accepted at all (verifyProbeArgv,
// verifyExtractArgv — issue #208); that the operand those argvs name,
// probeDescriptorPath, resolves to the descriptor the child is handed
// (verifyProbeDescriptor, verifyExtractDescriptor — issue #324); and, when a
// memory ceiling is configured, that the resolved binary can still start
// under it (verifyProbeMemoryCeiling, verifyExtractMemoryCeiling — issue
// #329). All three fail identically for every file in a library, which is
// why all three are worth a process's whole startup rather than a per-file
// discovery. One of them also runs later: Probe repeats the probe-side
// descriptor check, as checkProbeDescriptor, to confirm a descriptor failure
// is the machine's before it stops a root over it (#784) — through the
// memory-limit trampoline when its probes go through it (#788).
//
// A fourth, verifyPosterArgv, proves the poster compositions' own argv
// (#87). It is the one that never refuses construction: an ffmpeg that cannot
// compose a poster still grabs every frame, so its failure is a warning and a
// Thumbnailer that composes no posters.
//
// Every check also runs as the child identity, and where that identity names a
// range of uids it runs once per uid of it (eachChildUID, #1161): the pool would
// lease the lowest free uid to a boot-time check every time, so only that uid
// would ever be proved to run a child, and a host that refuses another would
// fail mid-scan instead of at boot. A run is tens of milliseconds, so the cost
// is the range's size times the checks a constructor runs, paid once per
// start.

package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// errDescriptorCheckNotStaged wraps a runDescriptorSelfCheck failure that
// happened before anything was ever exec'd — the throwaway file could not be
// created, written or rewound. verifyProbeDescriptor (through
// checkProbeDescriptor) and verifyExtractDescriptor match it with errors.Is to tell "the deployment
// answered and failed" apart from "the deployment was never asked": the
// second says nothing about whether ffprobe or ffmpeg can open /dev/fd, and
// is logged and let through rather than treated as a rejection, on the same
// "degrade rather than fail construction over a fact about the container"
// rule resolveTrampolineSelf applies elsewhere in this package.
// checkProbeDescriptor passes it up instead: for Probe, a check that never ran
// clears nothing (#784).
var errDescriptorCheckNotStaged = errors.New("media: could not stage the descriptor self-check")

// errDescriptorCheckNotStarted wraps a checkProbeDescriptor run whose child
// never reached an exit status of its own — exec found no binary, fork or
// setgroups failed, a signal killed it, or, under a memory limit, the
// trampoline exited with one of memlimit.Failed's codes (#788) — so ffprobe
// never answered whether it could open anything. verifyProbeDescriptor lets it
// through, because verifyProbeArgv has already run as the same identity and
// refuses construction for it; Probe does not, because for Probe a check that
// never ran clears nothing (#784).
var errDescriptorCheckNotStarted = errors.New("media: could not start the descriptor self-check")

const (
	// selfCheckTimeout bounds each self-check run, end to end: the argv
	// checks (verifyProbeArgv, verifyExtractArgv, verifyConvertArgv), the two
	// descriptor checks (verifyProbeDescriptor, verifyExtractDescriptor) and
	// each of verifyPosterArgv's two compositions of a 20x30 picture, which
	// only warns where it runs out.
	//
	// Generous rather than tight, and deliberately so: the argv checks decode
	// a synthetic frame that is 64x64 and a tenth of a second long, and the
	// descriptor checks read four bytes from a local temp file, so a healthy
	// binary answers either in low tens of milliseconds, and this cost is
	// paid once per process start, not once per file. What ten seconds
	// actually bounds is a wedged or badly misconfigured binary, so
	// construction fails fast rather than hanging main forever — not the
	// ordinary case, which never comes close to it. Nor do the tests' fake
	// binaries come close: on darwin the first exec of a fresh executable
	// waits on an OS assessment, and under a loaded parallel suite those
	// waits queued past this bound, so fakeexec.WriteScript pays that exec
	// itself before a fake is ever handed to a self-check (#994).
	//
	// checkProbeDescriptor also pays it once per descriptor failure Probe
	// confirms (#784), within that probe's own deadline.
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

// childUIDIdentities returns the identity each uid of runAs's range runs a
// self-check as (#1161): one {UID: u, GID: runAs.GID, UIDCount: 1} per uid of
// UID … UID+UIDCount-1, in order. An identity naming a single uid (UIDCount 0 or
// 1) and a nil one come back as themselves, a list of one, so a deployment
// without a range runs each check exactly once as before.
//
// A UIDCount 1 identity passes through childUIDs.lease at once, neither waiting
// for a free uid nor running the pool's before-release hook (uidlease.go), which
// is what lets a check be pinned to one uid the pool would not hand out next.
// The loop runs in uint64 so a range ending at the top of the uint32 space does
// not wrap; Validate holds the range inside it, but this does not assume that.
func childUIDIdentities(runAs *Identity) []*Identity {
	if runAs == nil || runAs.UIDCount <= 1 {
		return []*Identity{runAs}
	}
	ids := make([]*Identity, 0, runAs.UIDCount)
	for u := uint64(runAs.UID); u < uint64(runAs.UID)+uint64(runAs.UIDCount) && u <= math.MaxUint32; u++ {
		ids = append(ids, &Identity{UID: uint32(u), GID: runAs.GID, UIDCount: 1})
	}
	return ids
}

// eachChildUID runs check once for every identity childUIDIdentities returns for
// runAs and stops at the first error, so a startup self-check proves that every
// uid of the child range can run a child rather than only the first one the pool
// would lease (#1161). For a single uid or no identity that is one run, and its
// error comes back as it is. For a range the error is wrapped with the uid that
// failed, so an operator reads which uid of the range the host will not run.
//
// Only the checks that start a child under the identity go through it: every
// self-check does, since proving the identity is what each of them adds to the
// binary's own argv, descriptor or ceiling question. None is purely about the
// binary, so none is kept single.
func eachChildUID(runAs *Identity, check func(id *Identity) error) error {
	ids := childUIDIdentities(runAs)
	for _, id := range ids {
		if err := check(id); err != nil {
			if len(ids) == 1 {
				return err
			}
			return fmt.Errorf("child uid %d of the range %d–%d: %w", id.UID, ids[0].UID, ids[len(ids)-1].UID, err)
		}
	}
	return nil
}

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
//
// runAs, like every self-check's, is the identity real probes will run as, so
// a configured identity this server cannot switch to fails here, at boot. When
// runAs names a range the check runs once per uid of it, as every self-check
// does, and a failure names the uid (eachChildUID, #1161).
// logger, like every self-check's, is the constructor's own: it is told when
// the run's process-group kill had to be skipped (#1078, #1085).
func verifyProbeArgv(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return runSelfCheck(ctx, binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, logger, id)
	})
}

// probeArgvSelfCheckArgs builds the argv verifyProbeArgv runs directly and
// verifyProbeMemoryCeiling runs a second time through the memory-limit
// trampoline — the same flags, so that a failure appearing only once the
// trampoline is added can be read as the ceiling and nothing else. See
// verifyProbeArgv's own comment for why each flag is here.
func probeArgvSelfCheckArgs() []string {
	return []string{
		"-v", "error",
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
		"-max_streams", strconv.Itoa(maxProbeStreams),
		"-f", "lavfi",
		"-i", selfCheckSource,
	}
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
func verifyExtractArgv(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return runSelfCheck(ctx, binary, extractArgvSelfCheckArgs(), ErrExtractArgvRejected, logger, id)
	})
}

// extractArgvSelfCheckArgs is probeArgvSelfCheckArgs' counterpart for
// verifyExtractArgv and verifyExtractMemoryCeiling. See verifyExtractArgv's
// own comment for why each flag is here.
func extractArgvSelfCheckArgs() []string {
	return []string{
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
// operator guessing which. verifyProbeMemoryCeiling and
// verifyExtractMemoryCeiling are where the second question is asked, as
// their own checks, precisely so the two stay distinguishable (issue #329).
//
// logger is handed to runChild, which warns through it when the run's group
// kill is skipped (#1078); it is the constructor's own, so a skip during
// construction is not lost (#1085).
func runSelfCheck(ctx context.Context, binary string, args []string, rejectedErr error, logger *slog.Logger, runAs *Identity) error {
	return runAndReportSelfCheck(ctx, binary, binary, args, "self-test run", rejectedErr, logger, runAs)
}

// runAndReportSelfCheck is the run-and-report core runSelfCheck and
// runTrampolineSelfCheck share (#1090): it execs program with argv under
// selfCheckTimeout and turns anything but a clean exit into an error wrapping
// rejectedErr, in one of three shapes. A run that outlived its deadline says
// binary "did not answer a <run> within" selfCheckTimeout and wraps ctx.Err();
// otherwise the error carries binary's first line of stderr, or, when there is
// none, wraps runChild's own error.
//
// binary is what the messages name, and is distinct from program because a
// trampolined run execs this process's own executable, not binary: the
// operator needs to read which ffprobe or ffmpeg failed, not that the
// trampoline did. run is the noun phrase the timeout message uses, the one
// place the two callers' errors differ.
//
// The duration named is selfCheckTimeout itself even when a shorter deadline
// on ctx is what fired, as it was before the two were shared.
//
// logger is runChild's, as runSelfCheck's is.
//
// The check runs as a uid leased from childUIDs for runAs, as a real run does
// (#1111); a wait for one that outlasts the deadline is a fourth shape, saying
// so and wrapping both rejectedErr and ctx.Err().
func runAndReportSelfCheck(ctx context.Context, binary, program string, argv []string, run string, rejectedErr error, logger *slog.Logger, runAs *Identity) error {
	ctx, cancel := context.WithTimeout(ctx, selfCheckTimeout)
	defer cancel()

	leased, release, err := childUIDs.lease(ctx, runAs)
	if err != nil {
		return fmt.Errorf("%w (%s): waiting for a free child uid: %w", rejectedErr, binary, err)
	}
	defer release()

	// childCmd, as every real exec in this package: an empty environment and
	// the identity real runs get, so the check proves what they will need. A
	// trampolined run loses nothing by it: memlimit.Dispatch hands the real
	// target the same fixed environment whatever it inherited (one malloc
	// arena cap, #1555, the same for the check and the real run), and the
	// identity applies to the trampoline, whose execve the real target inherits it
	// through.
	cmd := childCmd(ctx, program, argv, leased)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := runChild(ctx, cmd, logger); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("%w: %s did not answer a %s within %s: %w",
				rejectedErr, binary, run, selfCheckTimeout, ctxErr)
		}
		if diagnostic := firstLine(stderr.String()); diagnostic != "" {
			return fmt.Errorf("%w (%s): %s", rejectedErr, binary, diagnostic)
		}
		return fmt.Errorf("%w (%s): %w", rejectedErr, binary, err)
	}
	return nil
}

// descriptorCheckContent is what the two descriptor self-checks stage behind
// /dev/fd/3: four zero bytes, not media of any kind. See
// runDescriptorSelfCheck for why that is the right content for them.
var descriptorCheckContent = []byte{0, 0, 0, 0}

// convertCheckContent is the SubRip file verifyConvertArgv stages: one cue,
// enough for the srt demuxer to parse, the subrip decoder to decode and the
// webvtt encoder and muxer to write — the four pieces a real conversion
// needs, proven in one run.
const convertCheckContent = "1\n00:00:00,000 --> 00:00:01,000\nself-check\n"

// verifyConvertArgv is verifyExtractArgv's counterpart for the ffmpeg
// NewSubtitleConverter resolves. Rather than a synthetic frame it runs the
// sidecar conversion argv itself, with the srt demuxer, over a staged one-cue
// SubRip file handed over at /dev/fd/3 — so one run proves the argv is
// accepted, the demuxer and the webvtt encoder exist in this build, and the
// descriptor operand opens, which is why the converter has no separate
// descriptor check. Any failure is a rejection wrapping ErrConvertArgvRejected
// and carrying ffmpeg's first diagnostic line: unlike the descriptor checks,
// there is no content refusal to tolerate here, because the content is a
// valid subtitle a working build converts.
//
// The exit status is all that is judged, not the output: a build that exits
// cleanly is trusted to have written WebVTT, which every real conversion
// checks for itself (ErrNoWebVTT). That is what lets a stand-in binary that
// answers any argv with exit 0 construct a converter, as it constructs a
// Thumbnailer.
func verifyConvertArgv(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return verifyConvertArgvAs(ctx, binary, logger, id)
	})
}

// verifyConvertArgvAs is verifyConvertArgv for one identity, naming a single uid
// or none: the check eachChildUID runs once per uid of a range (#1161).
// Everything verifyConvertArgv's comment says about what it runs and rejects
// describes this function.
func verifyConvertArgvAs(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	// The zero trampoline: a direct exec, as for the extraction side. The
	// ceiling is verifyConvertMemoryCeiling's to prove.
	build := trampoline{}.builder(binary, func(operand string) []string {
		return webvttArgs(sidecarDemuxers["subrip"], sidecarMapSpec, operand)
	})
	// The run is the sidecar conversion itself, so a build that cannot convert
	// is refused on the exit status alone — see the function comment.
	_, stderr, timedOut, runErr := runDescriptorSelfCheck(ctx, []byte(convertCheckContent), build, logger, runAs)
	switch {
	case runErr == nil:
		return nil
	case timedOut:
		return fmt.Errorf("%w: %s did not answer a conversion self-test within %s: %w",
			ErrConvertArgvRejected, binary, selfCheckTimeout, runErr)
	case errors.Is(runErr, errDescriptorCheckNotStaged):
		// The deployment was never asked, on the same rule the descriptor
		// checks apply: a throwaway file this process could not create says
		// nothing about ffmpeg, and is reported as what it is.
		return fmt.Errorf("%w: %w", ErrConvertArgvRejected, runErr)
	}
	if diagnostic := firstLine(string(stderr)); diagnostic != "" {
		return fmt.Errorf("%w (%s): %s", ErrConvertArgvRejected, binary, diagnostic)
	}
	return fmt.Errorf("%w (%s): %w", ErrConvertArgvRejected, binary, runErr)
}

// posterCheckWidth and posterCheckHeight are the size of the PNG
// verifyPosterArgv stages: a small portrait, the usual shape of a poster, large
// enough that neither graph's crop reaches its one-pixel floor.
const (
	posterCheckWidth  = 20
	posterCheckHeight = 30
)

// posterCheck is one of verifyPosterArgv's runs: a poster graph and the
// picture it is fed.
type posterCheck struct {
	// args is posterArgs or portraitPosterArgs.
	args func(operand string) []string
	// content is the staged poster, a PNG or a JPEG.
	content []byte
}

// posterChecks returns verifyPosterArgv's two runs: the cover's graph over a
// PNG and the portrait's over a JPEG, both a blank posterCheckWidth by
// posterCheckHeight picture encoded here, so the check carries no binary
// fixture. Between them they feed both demuxers and both decoders a poster run
// admits (stillImageDemuxers, stillImageDecoders) as well as both graphs, and
// the mjpeg encoder writes each result.
func posterChecks() ([]posterCheck, error) {
	picture := image.NewGray(image.Rect(0, 0, posterCheckWidth, posterCheckHeight))
	var asPNG, asJPEG bytes.Buffer
	if err := png.Encode(&asPNG, picture); err != nil {
		return nil, fmt.Errorf("encoding the poster self-check PNG: %w", err)
	}
	if err := jpeg.Encode(&asJPEG, picture, nil); err != nil {
		return nil, fmt.Errorf("encoding the poster self-check JPEG: %w", err)
	}
	return []posterCheck{
		{args: posterArgs, content: asPNG.Bytes()},
		{args: portraitPosterArgs, content: asJPEG.Bytes()},
	}, nil
}

// verifyPosterArgv is verifyConvertArgv's counterpart for the poster
// compositions NewThumbnailer's Thumbnailer runs (#87): the frame argv check
// proves -vf scale and the four resource bounds, but not the split, crop,
// boxblur, overlay and sidedata filters or the png_pipe and jpeg_pipe demuxers
// a poster graph names. It runs posterArgs and then portraitPosterArgs, argv
// for argv as a composition runs them, over a staged PNG and a staged JPEG
// (posterChecks) handed over at /dev/fd/3, once per uid of runAs. Directly,
// not through the memory-limit trampoline, as every argv check runs.
//
// The exit status is all that is judged, as verifyConvertArgv judges it: every
// real composition checks its own output for a JPEG, and a stand-in binary
// that answers any argv with exit 0 must still construct a Thumbnailer that
// composes. A failure wraps ErrPosterUnavailable and carries ffmpeg's first
// diagnostic line, for the one warning NewThumbnailer logs; it never refuses
// construction.
//
// A check that proved nothing returns nil, so posters stay on and fail one at
// a time if they must, rather than off until the next restart: one that could
// not be staged, which never asked ffmpeg, on the rule verifyExtractDescriptor
// applies, and one that outlived selfCheckTimeout, which a Pi under boot load
// can reach once without anything being wrong with its ffmpeg. Either is
// logged once, and stops the check there.
func verifyPosterArgv(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	checks, err := posterChecks()
	if err == nil {
		err = eachChildUID(runAs, func(id *Identity) error {
			for _, check := range checks {
				if err := verifyPosterArgvAs(ctx, binary, check.content, check.args, logger, id); err != nil {
					return err
				}
			}
			return nil
		})
	} else {
		err = fmt.Errorf("%w: %w", errPosterCheckInconclusive, err)
	}
	if errors.Is(err, errPosterCheckInconclusive) {
		logger.Warn("the poster self-check proved nothing; posters will be composed without proof ffmpeg can",
			"error", err)
		return nil
	}
	return err
}

// errPosterCheckInconclusive wraps a verifyPosterArgvAs outcome that says
// nothing about ffmpeg: a check that could not be staged, or that did not
// answer in time. verifyPosterArgv logs it and lets posters stay on.
var errPosterCheckInconclusive = errors.New("media: the poster self-check was inconclusive")

// verifyPosterArgvAs is verifyPosterArgv for one identity and one of the two
// graphs, args. Everything verifyPosterArgv's comment says about what it runs
// and rejects describes this function; an inconclusive check comes back
// wrapping errPosterCheckInconclusive, for verifyPosterArgv to log once.
func verifyPosterArgvAs(
	ctx context.Context,
	binary string,
	content []byte,
	args func(operand string) []string,
	logger *slog.Logger,
	runAs *Identity,
) error {
	// The zero trampoline: a direct exec, as every argv check's. The ceiling
	// is verifyExtractMemoryCeiling's to prove.
	build := trampoline{}.builder(binary, args)
	_, stderr, timedOut, runErr := runDescriptorSelfCheck(ctx, content, build, logger, runAs)
	switch {
	case runErr == nil:
		return nil
	case timedOut:
		return fmt.Errorf("%w: %s did not answer within %s: %w",
			errPosterCheckInconclusive, binary, selfCheckTimeout, runErr)
	case errors.Is(runErr, errDescriptorCheckNotStaged):
		return fmt.Errorf("%w: %w", errPosterCheckInconclusive, runErr)
	}
	if diagnostic := firstLine(string(stderr)); diagnostic != "" {
		return fmt.Errorf("%w (%s): %s", ErrPosterUnavailable, binary, diagnostic)
	}
	return fmt.Errorf("%w (%s): %w", ErrPosterUnavailable, binary, runErr)
}

// verifyConvertMemoryCeiling is verifyExtractMemoryCeiling's counterpart for
// NewSubtitleConverter, run when SubtitleConverterOptions.MemoryLimit is
// nonzero. It runs the same synthetic-frame argv the extraction ceiling check
// runs, because what it proves is that this ffmpeg starts under the ceiling
// at all, not which argv it is given. An error wraps
// ErrConvertMemoryCeilingUnusable.
func verifyConvertMemoryCeiling(ctx context.Context, tr trampoline, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return runTrampolineSelfCheck(ctx, tr, binary, extractArgvSelfCheckArgs(), ErrConvertMemoryCeilingUnusable, logger, id)
	})
}

// verifyProbeMemoryCeiling proves that the resolved ffprobe can still start
// under tr — the exact trampoline Prober.run builds its own exec through once
// it is armed — before any file from the library is ever probed
// through it.
//
// It runs probeArgvSelfCheckArgs' own argv a second time, through
// runTrampolineSelfCheck this time rather than runSelfCheck: verifyProbeArgv
// has already proven that exact argv is accepted directly, so a failure that
// only appears once the trampoline is added can be read as the ceiling and
// nothing else, with no need to parse ffprobe's own wording to tell the two
// apart. An error wraps ErrProbeMemoryCeilingUnusable.
//
// Only called when tr.armed() — an unarmed tr (no MemoryLimit, or a
// degraded resolution) runs no trampoline for any real probe either, so there
// is nothing this check would prove, and runTrampolineSelfCheck rejects one
// outright.
func verifyProbeMemoryCeiling(ctx context.Context, tr trampoline, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return runTrampolineSelfCheck(ctx, tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, logger, id)
	})
}

// verifyExtractMemoryCeiling is verifyProbeMemoryCeiling's counterpart for
// the ffmpeg NewThumbnailer resolves, run when ThumbnailOptions.MemoryLimit
// is nonzero. An error wraps ErrExtractMemoryCeilingUnusable.
func verifyExtractMemoryCeiling(ctx context.Context, tr trampoline, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return runTrampolineSelfCheck(ctx, tr, binary, extractArgvSelfCheckArgs(), ErrExtractMemoryCeilingUnusable, logger, id)
	})
}

// runTrampolineSelfCheck is runSelfCheck's counterpart for a check that must
// go through internal/memlimit's trampoline rather than exec binary
// directly — tr is exactly the trampoline field Prober, Thumbnailer and
// SubtitleConverter wrap their own real execs with, so this runs args under
// the identical mechanism a real probe, extraction or conversion would.
//
// A tr that is not armed is refused with an error wrapping rejectedErr
// before anything is exec'd: wrap would run binary directly, so the check
// would pass without proving anything about the ceiling.
//
// Any failure is reported as rejectedErr, deliberately without first asking
// memlimit.Failed whether Dispatch's own machinery produced it or the real
// binary did once it started: args is already known-accepted by an ordinary
// direct run (that is what verifyProbeArgv/verifyExtractArgv proved before
// this ever runs), so anything that fails it now — Dispatch unable to apply
// the ceiling, the real binary killed while starting under it, or the real
// binary exiting non-zero once it has — is a fact about tr and binary's
// combination that a caller cannot run against either, and rejectedErr's own
// doc comment is what tells an operator which of the two this is.
//
// logger is runChild's, as runSelfCheck's is.
func runTrampolineSelfCheck(ctx context.Context, tr trampoline, binary string, args []string, rejectedErr error, logger *slog.Logger, runAs *Identity) error {
	// An unarmed tr makes wrap exec binary directly, so the run below would
	// pass without ever crossing the trampoline and prove nothing about the
	// ceiling. Refused before anything is exec'd rather than left to
	// armTrampolineSelf's tr.armed() gate.
	if !tr.armed() {
		return fmt.Errorf("%w (%s): no memory ceiling to check: the trampoline is disabled, so the run would exec the binary directly",
			rejectedErr, binary)
	}

	program, argv := tr.wrap(binary, args)
	return runAndReportSelfCheck(ctx, binary, program, argv, "memory-ceiling self-test run", rejectedErr, logger, runAs)
}

// stageDescriptorCheckFile creates the throwaway file a descriptor self-check
// hands its child, writes content into it and rewinds it, returning it open
// and on disk for the caller to close and remove. Every failure wraps
// errDescriptorCheckNotStaged and leaves nothing behind.
//
// With a child identity the file is made 0644 rather than os.CreateTemp's
// 0600. The child re-opens /dev/fd/3, and on linux that open is checked against
// the inode's mode for the child's own uid, so a file only this process can
// read would fail the check for a reason no real library file has to share. An
// other-readable file is exactly what a real probe under that identity needs,
// so the check proves that and nothing stricter. The content is a fixed
// synthetic test input, so nothing is disclosed by the wider mode.
func stageDescriptorCheckFile(content []byte, runAs *Identity) (*os.File, error) {
	f, err := os.CreateTemp("", "mediaplayer-descriptor-check-*")
	if err != nil {
		return nil, fmt.Errorf("creating a throwaway descriptor for the self-check: %w: %w", errDescriptorCheckNotStaged, err)
	}
	fail := func(step string, err error) (*os.File, error) {
		f.Close()
		os.Remove(f.Name())
		return nil, fmt.Errorf("%s the throwaway descriptor: %w: %w", step, errDescriptorCheckNotStaged, err)
	}
	if runAs != nil {
		if err := f.Chmod(0o644); err != nil {
			return fail("opening up", err)
		}
	}
	if _, err := f.Write(content); err != nil {
		return fail("writing the content of", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fail("rewinding", err)
	}
	return f, nil
}

// verifyProbeDescriptor proves that binary can open a file handed to it at
// /dev/fd/3 — probeDescriptorPath, the fixed operand every real Probe call
// uses in place of the file's own path — before any file from the library is
// ever probed through it.
//
// Without this, a deployment where /dev/fd does not resolve (a hardened base
// image, a missing /proc mount, an ffprobe build that opens the operand
// differently) fails every probe identically with a populated -show_error
// object. classifyProbeFailure reads that as an ordinary explained refusal,
// and a rescan tombstones every title in the library for it, to be reaped if
// no scan restores them in time — the same failure class #208's argv check
// exists to catch, one operand over (issue #324).
//
// Runs probeArgs unmodified against a throwaway file's content, through
// runDescriptorSelfCheck: what this proves is whether the *operand* resolves
// at all, not whether any flag is accepted, so narrowing the argv the way
// verifyProbeArgv does would test the wrong thing. probeArgs is called inside
// the builder, so runDescriptorSelfCheck derives the operand from its own
// attachDescriptor call and builds the argv around that same value —
// the two can no longer disagree about which fd the throwaway file landed on
// (issue #325).
//
// Two failures are rejections and nothing else is. An error wraps
// ErrProbeDescriptorUnusable when ffprobe's own -show_error object carries
// the failed-open shape descriptorOpenFailed recognises, and again when the
// binary does not answer inside selfCheckTimeout — the second on
// runSelfCheck's own rule that construction must fail fast rather than hang
// main. Every other outcome returns nil and lets New proceed: an ordinary
// content refusal is what four bytes of nothing are expected to produce and
// is itself proof the descriptor opened. A check that could not be staged at
// all — a throwaway file this process could not create — also returns nil,
// on the same "degrade rather than fail construction over a fact about the
// container, not the binary" rule resolveTrampolineSelf applies, but it is
// logged first: unlike an ordinary content refusal, this leaves #324's
// protection silently withdrawn, and logger is what lets an operator notice.
// A child that never reached an exit status returns nil as well, unlogged:
// verifyProbeArgv has already run as the same identity and refuses that case.
func verifyProbeDescriptor(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return verifyProbeDescriptorAs(ctx, binary, logger, id)
	})
}

// verifyProbeDescriptorAs is verifyProbeDescriptor for one identity, naming a
// single uid or none: the check eachChildUID runs once per uid of a range
// (#1161). Everything verifyProbeDescriptor's comment says about what it runs,
// rejects and lets through describes this function.
func verifyProbeDescriptorAs(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	err := checkProbeDescriptor(ctx, trampoline{}, binary, logger, runAs)
	switch {
	case errors.Is(err, errDescriptorCheckNotStaged):
		logger.Warn(
			"could not stage the /dev/fd self-check; proceeding without proof ffprobe can read it",
			"error", err)
		return nil
	case errors.Is(err, errDescriptorCheckNotStarted):
		// See the function comment: verifyProbeArgv's to refuse.
		return nil
	}
	return err
}

// checkProbeDescriptor is verifyProbeDescriptor without its leniencies: a check
// that could not be staged, or whose child could not be started, comes back as
// an error wrapping errDescriptorCheckNotStaged or errDescriptorCheckNotStarted
// rather than as nil. New can afford to proceed on either; Probe, asking whether
// a descriptor failure it just saw is the machine's or one file's (#784),
// cannot — a check that never ran has proved nothing, and only nil may clear
// the machine. Everything verifyProbeDescriptor's comment says about what the
// check runs and what it rejects describes this function.
//
// tr is Prober.run's own (Prober.trampoline), and the check execs through
// tr.wrap exactly as the probe it confirms did, so a fault only the trampoline
// path has — fd 3 lost across its execve, the #218 class — fails the check too
// rather than being cleared by a direct run that never crosses it (#788). An
// exit code tr.failure reports is Dispatch's own failure, not ffprobe's
// answer, and wraps errDescriptorCheckNotStarted, naming a spent task budget
// when that was the failure (#1257). verifyProbeDescriptor passes
// the zero trampoline: New's check stays direct, and the trampoline is
// verifyProbeMemoryCeiling's to prove.
//
// logger is runChild's: New's when verifyProbeDescriptor calls this, the
// Prober's own when Probe does.
func checkProbeDescriptor(ctx context.Context, tr trampoline, binary string, logger *slog.Logger, runAs *Identity) error {
	build := tr.builder(binary, probeArgs)
	stdout, _, timedOut, runErr := runDescriptorSelfCheck(ctx, descriptorCheckContent, build, logger, runAs)
	if runErr == nil {
		return nil
	}
	if timedOut {
		return fmt.Errorf("%w: %s did not answer a descriptor self-test within %s: %w",
			ErrProbeDescriptorUnusable, binary, selfCheckTimeout, runErr)
	}
	if errors.Is(runErr, errDescriptorCheckNotStaged) {
		return runErr
	}
	// The one failure that is no ExitError although the child ran: it exited 0
	// and something it left behind held its output open past WaitDelay (on
	// linux only a descendant that left the group, since finishChild kills the
	// group before Wait). A clean exit is a descriptor that opened.
	if errors.Is(runErr, exec.ErrWaitDelay) {
		return nil
	}
	// A child that never started, or that a signal killed before it could
	// exit (ExitCode reports -1 then), answered nothing about /dev/fd.
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() < 0 {
		return fmt.Errorf("%w: %w", errDescriptorCheckNotStarted, runErr)
	}
	// Nor did one the trampoline failed to hand over: Dispatch exits positive
	// on purpose, and read as a plain non-zero exit below it would clear the
	// machine without ffprobe ever having run.
	if failure := tr.failure(exitErr.ExitCode(), errDescriptorCheckNotStarted); failure != nil {
		return fmt.Errorf("%w: the memory-limit trampoline could not run %s: %w", failure, binary, runErr)
	}
	var out probeOutput
	if json.Unmarshal(stdout, &out) == nil && out.Error != nil {
		// ExitCode is deliberately left zero: this value exists only to feed
		// descriptorOpenFailed's Code/Message pair and is discarded right
		// after, never logged or returned, so it does not inherit
		// ProbeError.ExitCode's "always positive" field doc.
		probeErr := &ProbeError{Code: out.Error.Code, Message: out.Error.String}
		if descriptorOpenFailed(probeErr) {
			return fmt.Errorf("%w (%s): %s", ErrProbeDescriptorUnusable, binary, probeErr.Message)
		}
	}
	// Any other failure shape — malformed output, a plain non-zero exit — is
	// exactly what a throwaway file with no real media is expected to
	// produce, and proves the descriptor opened regardless. New proceeds on
	// it, and Probe reads it as a working /dev/fd that clears the machine
	// (#784).
	return nil
}

// verifyExtractDescriptor is verifyProbeDescriptor's counterpart for the
// ffmpeg NewThumbnailer resolves, proving it can open a file handed to it at
// /dev/fd/3 before any file from the library is ever extracted from it. It
// runs thumbnailArgs at a zero offset and stream index, built inside a builder
// so runDescriptorSelfCheck can pass it the operand its own attachDescriptor
// call derived — neither the offset nor the stream index decides anything
// here: no frame is ever produced, and what is being proved is the operand
// rather than the picture.
//
// Unlike ffprobe, ffmpeg has no -show_error equivalent: what it prints on a
// failed open is a line of its own prose with the operand glued to the
// front, "/dev/fd/3: No such file or directory" — the stderr text
// ProbeError's own doc comment gives as the reason the probe side reports
// the -show_error object instead. A suffix match on that line is what this
// check has in place of descriptorOpenFailed's structured Code/Message pair,
// and the tail it matches is the C library's strerror rather than ffmpeg's
// own wording, on a child given no environment — so no locale can translate
// it out from under the match.
//
// That line does travel into the returned error, where nothing this package
// returns from Extract ever carries ffmpeg's prose. The rule ExtractError's
// doc comment states is about what may reach a client: this error fails
// construction at startup, for an operator to read, and is never persisted
// as an unmatched_file reason — and what it names is the fixed operand
// rather than anything the library's layout supplied.
//
// Rejections are the same two verifyProbeDescriptor's comment lists: this
// shape, and a binary that does not answer inside selfCheckTimeout. Any
// other failure — the unrecognised format four zero bytes are, refused by
// thumbnailArgs' own -format_whitelist, or a check that could not be staged
// at all — returns nil and lets NewThumbnailer proceed; a staging failure is
// logged first, on the same rule verifyProbeDescriptor documents.
func verifyExtractDescriptor(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	return eachChildUID(runAs, func(id *Identity) error {
		return verifyExtractDescriptorAs(ctx, binary, logger, id)
	})
}

// verifyExtractDescriptorAs is verifyExtractDescriptor for one identity, naming
// a single uid or none: the check eachChildUID runs once per uid of a range
// (#1161). Everything verifyExtractDescriptor's comment says about what it runs,
// rejects and lets through describes this function.
func verifyExtractDescriptorAs(ctx context.Context, binary string, logger *slog.Logger, runAs *Identity) error {
	// The zero trampoline: a direct exec, as verifyProbeDescriptor's. The
	// ceiling is verifyExtractMemoryCeiling's to prove.
	build := trampoline{}.builder(binary, func(operand string) []string { return thumbnailArgs(0, 0, operand) })
	_, stderr, timedOut, runErr := runDescriptorSelfCheck(ctx, descriptorCheckContent, build, logger, runAs)
	if runErr == nil {
		return nil
	}
	if timedOut {
		return fmt.Errorf("%w: %s did not answer a descriptor self-test within %s: %w",
			ErrExtractDescriptorUnusable, binary, selfCheckTimeout, runErr)
	}
	if errors.Is(runErr, errDescriptorCheckNotStaged) {
		logger.Warn(
			"could not stage the /dev/fd self-check; proceeding without proof ffmpeg can read it",
			"error", runErr)
		return nil
	}
	// First line only, and with no errno to corroborate it the way
	// descriptorOpenFailed has: a shared-library loader failure ends in this
	// same sentence too ("...: cannot open shared object file: No such file
	// or directory"), and would read as a rejection here. Narrower than the
	// probe side's Code+Message pair because that is all ffmpeg gives this
	// check — no -show_error equivalent exists to name what actually failed
	// to open.
	//
	// Narrower still since #332: descriptorOpenFailedCases gained
	// AVERROR(EACCES) but no "Permission denied" suffix was added here — not
	// an oversight, but the same false-positive risk the paragraph above
	// already argues against, applying more strongly to this wording than to
	// ENOENT's: a non-executable binary, a denied dlopen, or a denied temp
	// write can all end a build's stderr in the same sentence, with nothing
	// here to corroborate it against. An ffmpeg denied the open still
	// constructs and still costs a household its thumbnails, never a row.
	if diagnostic := firstLine(string(stderr)); strings.HasSuffix(diagnostic, "No such file or directory") {
		return fmt.Errorf("%w (%s): %s", ErrExtractDescriptorUnusable, binary, diagnostic)
	}
	// Any other failure shape is exactly what a throwaway file with no real
	// media is expected to produce (an unrecognised format, refused by
	// thumbnailArgs' own -format_whitelist), and proves the descriptor
	// opened regardless, except for a child that never started, which
	// verifyExtractArgv, run first as the same identity, has already refused.
	return nil
}

// runDescriptorSelfCheck execs a throwaway file's check, with the program and
// its argv both built by build around whatever operand the file actually
// landed on — the same wiring Prober.run and Thumbnailer.run use for every
// real probe and extraction, down to building the ExtraFiles slice through
// attachDescriptor and deriving the argv from its answer rather than from a
// constant a caller hopes still matches (issue #325) — and returns what the
// child printed, so checkProbeDescriptor, verifyExtractDescriptor,
// verifyConvertArgv and verifyPosterArgv can each read the one shape of
// failure they are looking for out of it.
//
// build returns the program as well as the argv so a caller going through
// the memory-limit trampoline (checkProbeDescriptor) can hand back tr.wrap's
// answer whole, wrapping once per run (#837). Every caller makes it with
// trampoline.builder, a direct one with the zero trampoline (#865). build is
// called exactly once. attachDescriptor's answer is always
// probeDescriptorPath's own string for the single entry staged here, but
// nothing here assumes that; a second entry staged ahead of this one would
// still get the argv it actually needs.
//
// The file's content is content: for the two descriptor checks
// descriptorCheckContent, four zero bytes that are not media of any kind, and
// deliberately so — what those prove is that the descriptor itself opens, not
// that its content decodes, and an ordinary content refusal is success for
// either caller's purposes, the same way it would be if the file genuinely
// held four bytes of noise. verifyConvertArgv stages a real SubRip cue
// instead, because what it proves is the conversion itself. The file is
// rewound before the exec, so the child reads the content rather than
// end-of-file on a platform where /dev/fd hands over this process's own
// offset (see probeDescriptorPath). Bounded by selfCheckTimeout, the same
// ceiling runSelfCheck applies, since a binary that never answers here is the
// same "construction must fail fast" case that timeout already exists for.
//
// All four returns carry something a caller needs. Whatever the child printed
// comes back on both streams even when the run failed, because that output is
// the only evidence either caller has to classify it by. timedOut separates a
// binary that never answered from one that exited non-zero, which matters
// because only the first is a rejection on its own. err is non-nil both for a
// failed run and for a check that could not be staged at all — a throwaway
// file this process could not create, write or rewind, before build's program
// was ever exec'd — and a caller tells the two apart with errors.Is against
// errDescriptorCheckNotStaged, since only the latter means the deployment
// itself was never asked anything.
//
// logger is runChild's, as runSelfCheck's is.
func runDescriptorSelfCheck(ctx context.Context, content []byte, build func(operand string) (program string, argv []string), logger *slog.Logger, runAs *Identity) (stdout, stderr []byte, timedOut bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, selfCheckTimeout)
	defer cancel()

	// A leased uid, as runAndReportSelfCheck's (#1111). A wait that outlasts
	// the deadline is reported as a timeout: nothing answered in time.
	leased, release, err := childUIDs.lease(ctx, runAs)
	if err != nil {
		return nil, nil, true, err
	}
	defer release()

	f, err := stageDescriptorCheckFile(content, leased)
	if err != nil {
		return nil, nil, false, err
	}
	defer os.Remove(f.Name())
	// Held open across runChild below: ExtraFiles hands the child this
	// descriptor at fork, so closing it any earlier leaves nothing at
	// /dev/fd/3 for the child to open.
	defer f.Close()

	// Attached, and the argv built around the operand this returns, before
	// cmd exists — build needs that operand as its own argument, so the
	// order here is not incidental the way it reads in Prober.run and
	// Thumbnailer.run, where cmd.ExtraFiles is assigned after the fact.
	var extraFiles []*os.File
	operand := attachDescriptor(&extraFiles, f)

	program, argv := build(operand)
	cmd := childCmd(ctx, program, argv, leased)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	cmd.WaitDelay = waitDelay
	cmd.ExtraFiles = extraFiles

	if runErr := runChild(ctx, cmd, logger); runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return outBuf.Bytes(), errBuf.Bytes(), true, ctxErr
		}
		return outBuf.Bytes(), errBuf.Bytes(), false, runErr
	}
	return outBuf.Bytes(), errBuf.Bytes(), false, nil
}
