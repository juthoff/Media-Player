// Tests for what a caller of internal/media sees when the ffprobe or ffmpeg it
// resolved cannot open probeDescriptorPath — the fixed /dev/fd/3 operand every
// probe and every extraction is handed in place of the file's own path (issues
// #324 and #332).
//
// The failure this file is about is a fact about the deployment rather than
// about any file: /dev/fd not resolving, a hardened base image, a missing /proc
// mount. It costs nothing to tell apart and everything to get wrong, because
// what a deployment in that state produces is a populated -show_error object
// per file, identically, for every file in the library — and internal/scanner
// reads an explained refusal as this file is not media and lets the next full
// rescan delete its row. Every title in the library, for one broken mount
// namespace.
//
// Package media_test, deliberately: what is under test here is the exported
// surface a caller actually reaches — New, NewThumbnailer, Probe and the two
// sentinels — and the point of #324's fix is that internal/scanner can tell
// this apart from outside. selfcheck_test.go covers the mechanism underneath
// from inside the package, and errors_test.go covers the predicate that decides.
//
// The fakes here are two-phase, which is what lets a scenario reach the second
// self-check at all: New runs verifyProbeArgv before verifyProbeDescriptor, so
// a fake that failed every invocation would never get past the first and would
// be asserting on ErrProbeArgvRejected instead. Each script below therefore
// exits cleanly for the argv check — recognised by "lavfi", which only that
// check's synthetic source argv carries — and answers the descriptor check the
// way a broken deployment would.
//
// Scenarios:
//  1. New refuses to construct when the resolved ffprobe cannot open the
//     descriptor — checks: that no Prober came back, that the error unwraps to
//     ErrProbeDescriptorUnusable and not to ErrProbeArgvRejected, and that the
//     message carries ffprobe's own -show_error text
//  2. New still constructs when the same ffprobe merely refuses the throwaway
//     file's content — checks: the error is nil and a Prober came back. The
//     falsifying case for scenario 1: four zero bytes are not media, so a check
//     that rejected on any failure would refuse to boot everywhere
//  3. NewThumbnailer refuses to construct when the resolved ffmpeg cannot open
//     the descriptor — checks: that no Thumbnailer came back, and that the error
//     unwraps to ErrExtractDescriptorUnusable and not to ErrExtractArgvRejected
//  4. NewThumbnailer still constructs when the same ffmpeg merely refuses the
//     content — checks: the error is nil and a Thumbnailer came back
//  5. SkipArgvSelfCheck exempts the descriptor check as well as the argv one —
//     checks: that NewForTest and NewThumbnailerForTest both succeed against the
//     rejecting fakes from scenarios 1 and 3. internal/scanner's own fake-ffprobe
//     harness sets that field from outside this package and would otherwise stop
//     being able to build a Prober at all
//  6. Probe reclassifies the same shape when it appears at runtime rather than at
//     construction — checks: that the error unwraps to ErrProbeDescriptorUnusable,
//     that it is *not* a *media.ProbeError, that Info came back zero, and that
//     the message discloses neither the root nor the file name, for both
//     AVERROR(ENOENT) and AVERROR(EACCES)
//  7. a probe failure that only resembles a failed open is still a *ProbeError —
//     checks: errors.As against *media.ProbeError, ProbeError.Code and .Message,
//     and that the error does not unwrap to ErrProbeDescriptorUnusable, for an
//     ordinary content refusal, for AVERROR(ENOENT) under different wording, for
//     that wording under a different code, and for each of AVERROR(ENOENT) and
//     AVERROR(EACCES)'s exact code and message naming a path nested in the
//     file's own content (an HLS playlist or ffconcat script) rather than
//     probeDescriptorPath itself — the case descriptorOpenFailed alone cannot
//     tell apart from a genuine failed open, which is why Probe also requires
//     the stderr line to name the operand
//
// Out of scope:
//   - Extract's runtime behaviour for this failure. *ExtractError carries only
//     an exit status — ffmpeg has no -show_error equivalent — so there is no
//     structured signal to recognise later the way descriptorOpenFailed
//     recognises one for a probe. ErrExtractDescriptorUnusable's own doc comment
//     records that residual, and scenario 3 covers the one place it is caught.
//   - What internal/scanner does with scenario 6's error, which is the whole
//     point of it but is that package's own to assert:
//     internal/scanner/probe_internal_test.go pins it as abortRoot.
//   - A machine where /dev/fd genuinely does not resolve. See selfcheck_test.go's
//     out-of-scope note: it cannot be produced portably, and the fakes here
//     synthesize exactly what such a machine makes the two binaries print.
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// The two canned answers a deployment that cannot resolve /dev/fd produces.
// ffprobe states the fault as data, in the -show_error object probeArgs asks
// for; ffmpeg has no equivalent and writes prose to stderr with the operand
// glued to the front.
const (
	descriptorFailureJSON   = `{"error":{"code":-2,"string":"No such file or directory"}}`
	descriptorFailureStderr = "/dev/fd/3: No such file or directory"
)

// The EACCES-shaped counterparts to descriptorFailureJSON and
// descriptorFailureStderr — the narrower fault #332 added recognising, where
// an LSM/seccomp policy or a restrictive container profile lets /dev/fd
// resolve but denies opening it.
const (
	eaccesFailureJSON   = `{"error":{"code":-13,"string":"Permission denied"}}`
	eaccesFailureStderr = "/dev/fd/3: Permission denied"
)

// stageTwoPhaseFake writes a #!/bin/sh script that passes New's or
// NewThumbnailer's argv self-check and then answers the descriptor self-check
// with descriptorPhase.
//
// The two checks are told apart by "lavfi", which appears in the argv self-check
// alone: it runs against a synthetic lavfi source, while the descriptor check
// runs probeArgs or thumbnailArgs unmodified against the throwaway file at fd 3.
// Matching on the source rather than on a flag keeps the split stable against
// either argv gaining or losing bounds later.
//
// descriptorPhase is spliced into the generated sh script verbatim, and its
// two callers below interpolate canned JSON/stderr text into single-quoted sh
// strings with no escaping — a value carrying an apostrophe would break the
// fake rather than fail the assertion it drives. Neither canned value does.
func stageTwoPhaseFake(t *testing.T, name, descriptorPhase string) string {
	t.Helper()

	dir := t.TempDir()
	binary := filepath.Join(dir, name)
	script := "#!/bin/sh\n" +
		"for arg in \"$@\"; do\n" +
		"\tif [ \"$arg\" = 'lavfi' ]; then exit 0; fi\n" +
		"done\n" +
		descriptorPhase
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("staging the two-phase fake %s: %v", name, err)
	}
	return binary
}

// descriptorRejectingProbe is an ffprobe that cannot open the operand it is
// handed. Scenarios 1 and 5 share it.
func descriptorRejectingProbe(t *testing.T) string {
	t.Helper()

	return stageTwoPhaseFake(t, "ffprobe",
		"printf '%s' '"+descriptorFailureJSON+"'\nexit 1\n")
}

// descriptorRejectingExtract is the ffmpeg counterpart. Scenarios 3 and 5 share
// it.
func descriptorRejectingExtract(t *testing.T) string {
	t.Helper()

	return stageTwoPhaseFake(t, "ffmpeg",
		"printf '%s\\n' '"+descriptorFailureStderr+"' >&2\nexit 1\n")
}

// TestNewRefusesAnUnusableDescriptor covers scenarios 1 and 2 in the file
// header.
//
// Built with media.New rather than through newFake, for the reason
// TestNewArgvSelfCheck gives: the self-checks are exactly what media.NewForTest
// exists to skip, and skipping them here would leave nothing under test.
func TestNewRefusesAnUnusableDescriptor(t *testing.T) {
	t.Parallel()

	t.Run("an ffprobe that cannot open the descriptor fails New", func(t *testing.T) {
		// Attributes checked: that no Prober came back, that the error unwraps
		// to ErrProbeDescriptorUnusable and not to ErrProbeArgvRejected, and
		// that the message carries ffprobe's own diagnostic.
		t.Parallel()

		binary := descriptorRejectingProbe(t)

		prober, err := media.New(media.Options{Binary: binary, Logger: discardLogger()})

		if prober != nil {
			t.Error("New() returned a Prober alongside the error: one that fails every probe it " +
				"is ever given is worse than none at all, because a full rescan reads that as the " +
				"whole library having vanished (issue #324)")
		}
		if !errors.Is(err, media.ErrProbeDescriptorUnusable) {
			t.Fatalf("New() = %v, want it to unwrap to ErrProbeDescriptorUnusable", err)
		}
		// Distinguished from the first self-check, not merely from success: the
		// fake exits cleanly for the argv check on purpose, so an error naming
		// the argv would mean this scenario never reached the check it is about.
		if errors.Is(err, media.ErrProbeArgvRejected) {
			t.Errorf("New() = %v, want it to unwrap to ErrProbeDescriptorUnusable alone — the two "+
				"checks call for different fixes, so a caller must be able to tell a rejected flag "+
				"from an unresolvable operand", err)
		}
		if !strings.Contains(err.Error(), "No such file or directory") {
			t.Errorf("New() = %v, want the message to carry ffprobe's own -show_error text", err)
		}
	})

	t.Run("an ffprobe that only refuses the throwaway file's content succeeds", func(t *testing.T) {
		// Attributes checked: that New returns no error and a Prober. This is
		// what every healthy machine produces — the check hands the binary four
		// zero bytes, which are not media — so a check that read any failure as
		// a rejection would refuse to construct everywhere.
		t.Parallel()

		binary := stageTwoPhaseFake(t, "ffprobe",
			`printf '%s' '{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}'`+
				"\nexit 1\n")

		prober, err := media.New(media.Options{Binary: binary, Logger: discardLogger()})

		if err != nil {
			t.Fatalf("New() = %v, want nil: refusing four zero bytes proves the descriptor opened, "+
				"which is all the check asks", err)
		}
		if prober == nil {
			t.Error("New() returned no Prober and no error")
		}
	})
}

// TestNewThumbnailerRefusesAnUnusableDescriptor covers scenarios 3 and 4 in the
// file header.
func TestNewThumbnailerRefusesAnUnusableDescriptor(t *testing.T) {
	t.Parallel()

	t.Run("an ffmpeg that cannot open the descriptor fails NewThumbnailer", func(t *testing.T) {
		// Attributes checked: that no Thumbnailer came back, and that the error
		// unwraps to ErrExtractDescriptorUnusable and not to
		// ErrExtractArgvRejected.
		t.Parallel()

		binary := descriptorRejectingExtract(t)

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
			Binary: binary,
			Logger: discardLogger(),
		})

		if thumbnailer != nil {
			t.Error("NewThumbnailer() returned a Thumbnailer alongside the error: one that fails " +
				"every extraction identically costs every title its thumbnail and says so only as " +
				"a warning per file per scan")
		}
		if !errors.Is(err, media.ErrExtractDescriptorUnusable) {
			t.Fatalf("NewThumbnailer() = %v, want it to unwrap to ErrExtractDescriptorUnusable", err)
		}
		if errors.Is(err, media.ErrExtractArgvRejected) {
			t.Errorf("NewThumbnailer() = %v, want it to unwrap to ErrExtractDescriptorUnusable "+
				"alone — the fake accepts the argv check on purpose, so naming that one would mean "+
				"the descriptor check was never reached", err)
		}
	})

	t.Run("an ffmpeg that only refuses the throwaway file's content succeeds", func(t *testing.T) {
		// Attributes checked: that NewThumbnailer returns no error and a
		// Thumbnailer, for the reason its probe-side counterpart gives.
		t.Parallel()

		binary := stageTwoPhaseFake(t, "ffmpeg",
			"printf '%s\\n' '/dev/fd/3: Invalid data found when processing input' >&2\nexit 1\n")

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
			Binary: binary,
			Logger: discardLogger(),
		})

		if err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: refusing four zero bytes proves the "+
				"descriptor opened", err)
		}
		if thumbnailer == nil {
			t.Error("NewThumbnailer() returned no Thumbnailer and no error")
		}
	})
}

// TestSkipArgvSelfCheckExemptsTheDescriptorCheck covers scenario 5 in the file
// header.
func TestSkipArgvSelfCheckExemptsTheDescriptorCheck(t *testing.T) {
	// Attributes checked: that NewForTest and NewThumbnailerForTest — which set
	// Options.SkipArgvSelfCheck and ThumbnailOptions.SkipArgvSelfCheck and
	// change nothing else — return a Prober and a Thumbnailer against the very
	// binaries scenarios 1 and 3 prove New and NewThumbnailer refuse.
	//
	// Not a restatement of those scenarios from the other side: the field is
	// public API because internal/scanner's fake-ffprobe harness needs the same
	// exemption from outside this package, and a descriptor check placed outside
	// the guard would break every one of that package's scans without any test
	// in this one noticing.
	t.Parallel()

	t.Run("New", func(t *testing.T) {
		t.Parallel()

		binary := descriptorRejectingProbe(t)

		prober, err := media.NewForTest(media.Options{Binary: binary, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("NewForTest() = %v, want a Prober: SkipArgvSelfCheck must exempt both "+
				"self-checks, or internal/scanner's own fake-backed scans stop building one at all", err)
		}
		if prober == nil {
			t.Error("NewForTest() returned no Prober and no error")
		}
	})

	t.Run("NewThumbnailer", func(t *testing.T) {
		t.Parallel()

		binary := descriptorRejectingExtract(t)

		thumbnailer, err := media.NewThumbnailerForTest(media.ThumbnailOptions{
			Binary: binary,
			Logger: discardLogger(),
		})
		if err != nil {
			t.Fatalf("NewThumbnailerForTest() = %v, want a Thumbnailer, for the same reason", err)
		}
		if thumbnailer == nil {
			t.Error("NewThumbnailerForTest() returned no Thumbnailer and no error")
		}
	})
}

// TestProbeReportsAnUnusableDescriptor covers scenario 6 in the file header:
// the same failure appearing after construction, on a deployment where /dev/fd
// stops resolving between New and a later probe.
func TestProbeReportsAnUnusableDescriptor(t *testing.T) {
	// Attributes checked: that the error unwraps to ErrProbeDescriptorUnusable,
	// that errors.As against *media.ProbeError does not match, that Info came
	// back zero, and that the message discloses neither the root nor the file
	// name.
	//
	// The negative assertion is the load-bearing one. internal/scanner's
	// classifyProbeFailure reaches its *media.ProbeError case for anything that
	// matches it, and an explained ProbeError is dropFile — the file loses its
	// index row on the next reconcile pass. A build that returned this shape as
	// a plain ProbeError would satisfy every other assertion here and still be
	// bug #324.
	t.Parallel()

	root, rel := mediaFile(t, "Winnetou.mp4", notMP4)
	// Exactly what a real ffprobe prints when the operand it was handed cannot
	// be opened: AVERROR(ENOENT) in the -show_error object probeArgs asks for,
	// with the stderr line naming the operand rather than the file.
	fake := newFake(t, fakeOptions{
		stdout: descriptorFailureJSON,
		stderr: descriptorFailureStderr + "\n",
		exit:   1,
	})

	info, err := fake.prober.Probe(t.Context(), root, rel)

	if !errors.Is(err, media.ErrProbeDescriptorUnusable) {
		t.Fatalf("Probe() = %v, want it to unwrap to ErrProbeDescriptorUnusable: this file was "+
			"opened and fstat'd beneath the root before ffprobe ran, so ffprobe failing to open "+
			"the descriptor it was handed is a fact about the machine and not about the file", err)
	}
	var probeErr *media.ProbeError
	if errors.As(err, &probeErr) {
		t.Errorf("Probe() = %v, want it not to be a *media.ProbeError — internal/scanner drops the "+
			"file's index row for any refusal ffprobe explains, and this one explains nothing "+
			"about the file (issue #324)", err)
	}
	if info != (media.Info{}) {
		t.Errorf("Probe() info = %+v, want the zero Info: nothing was learned about the file", info)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Winnetou") {
		t.Errorf("Probe() error = %q, want it to disclose neither the root %q nor the file name — "+
			"this string reaches a scan report", err.Error(), root)
	}
}

// TestProbeReportsAnUnusableDescriptorForEACCES covers the same scenario 6 as
// TestProbeReportsAnUnusableDescriptor above, for the EACCES shape #332
// added: an LSM/seccomp policy or a restrictive container profile that lets
// /dev/fd resolve but denies opening it, reported through the same runtime
// path rather than only at construction.
func TestProbeReportsAnUnusableDescriptorForEACCES(t *testing.T) {
	// Attributes checked: the same three as TestProbeReportsAnUnusableDescriptor.
	t.Parallel()

	root, rel := mediaFile(t, "Winnetou.mp4", notMP4)
	fake := newFake(t, fakeOptions{
		stdout: eaccesFailureJSON,
		stderr: eaccesFailureStderr + "\n",
		exit:   1,
	})

	info, err := fake.prober.Probe(t.Context(), root, rel)

	if !errors.Is(err, media.ErrProbeDescriptorUnusable) {
		t.Fatalf("Probe() = %v, want it to unwrap to ErrProbeDescriptorUnusable: this file was "+
			"opened and fstat'd beneath the root before ffprobe ran, so ffprobe being denied the "+
			"descriptor it was handed is a fact about the machine and not about the file (#332)", err)
	}
	var probeErr *media.ProbeError
	if errors.As(err, &probeErr) {
		t.Errorf("Probe() = %v, want it not to be a *media.ProbeError — internal/scanner drops the "+
			"file's index row for any refusal ffprobe explains, and this one explains nothing "+
			"about the file", err)
	}
	if info != (media.Info{}) {
		t.Errorf("Probe() info = %+v, want the zero Info: nothing was learned about the file", info)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Winnetou") {
		t.Errorf("Probe() error = %q, want it to disclose neither the root %q nor the file name — "+
			"this string reaches a scan report", err.Error(), root)
	}
}

// TestProbeStillReportsNeighbouringRefusalsAsProbeErrors covers scenario 7 in
// the file header: the three shapes that look like a failed open in one respect
// each and must keep costing the file its row.
func TestProbeStillReportsNeighbouringRefusalsAsProbeErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stdout is the -show_error document the fake prints.
		stdout string
		// stderr is the diagnostic line the fake writes, mirroring what ffprobe
		// glues its input operand onto. Empty for every case that does not need
		// one to make its point.
		stderr string
		// wantCode and wantMessage are what ProbeError should carry through.
		wantCode    int
		wantMessage string
	}{
		{
			// The ordinary case, and by far the most common: this file is not
			// media. It must stay a *ProbeError, or nothing is ever removed
			// from the index again.
			name:        "an ordinary content refusal",
			stdout:      `{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}`,
			wantCode:    -1094995529,
			wantMessage: "Invalid data found when processing input",
		},
		{
			// AVERROR(ENOENT) reaches ffprobe from places that are not an open
			// of the operand. Matching on the code alone would abort a scan
			// root for this one.
			name:        "AVERROR(ENOENT) under different wording",
			stdout:      `{"error":{"code":-2,"string":"Invalid argument"}}`,
			wantCode:    -2,
			wantMessage: "Invalid argument",
		},
		{
			// The mirror: matching on the wording alone would abort a scan root
			// for this one.
			name:        "the failed-open wording under a different code",
			stdout:      `{"error":{"code":-22,"string":"No such file or directory"}}`,
			wantCode:    -22,
			wantMessage: "No such file or directory",
		},
		{
			// The exact code and message descriptorOpenFailed matches — but for
			// a name nested inside the file's own content (an HLS playlist or
			// ffconcat script naming a segment that does not exist), not for
			// probeDescriptorPath itself. probeArgs carries no
			// -format_whitelist, so the demuxer is chosen by content and this
			// shape is reachable from a crafted or simply broken file. Without
			// requiring the stderr line to name the operand, this file alone
			// would abort the whole scan root.
			name:        "AVERROR(ENOENT) naming a path nested in the file, not the operand",
			stdout:      `{"error":{"code":-2,"string":"No such file or directory"}}`,
			stderr:      "segment001.ts: No such file or directory\n",
			wantCode:    -2,
			wantMessage: "No such file or directory",
		},
		{
			// The EACCES counterpart, and the likelier of the two in practice: a
			// playlist naming a segment the server's own permissions cannot read
			// is a more plausible occurrence than one naming a segment that does
			// not exist at all.
			name:        "AVERROR(EACCES) naming a path nested in the file, not the operand",
			stdout:      `{"error":{"code":-13,"string":"Permission denied"}}`,
			stderr:      "segment001.ts: Permission denied\n",
			wantCode:    -13,
			wantMessage: "Permission denied",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: errors.As against *media.ProbeError,
			// ProbeError.Code and .Message, and that the error does not unwrap
			// to ErrProbeDescriptorUnusable.
			t.Parallel()

			root, rel := mediaFile(t, "Winnetou.mp4", notMP4)
			fake := newFake(t, fakeOptions{stdout: tc.stdout, stderr: tc.stderr, exit: 1})

			_, err := fake.prober.Probe(t.Context(), root, rel)

			var probeErr *media.ProbeError
			if !errors.As(err, &probeErr) {
				t.Fatalf("Probe() = %v, want a *media.ProbeError: ffprobe read the file and said "+
					"what was wrong with it, which is a verdict on the file", err)
			}
			if errors.Is(err, media.ErrProbeDescriptorUnusable) {
				t.Errorf("Probe() = %v, want it not to unwrap to ErrProbeDescriptorUnusable: "+
					"reading this as a broken deployment would abandon the scan root over one "+
					"file's own refusal", err)
			}
			if probeErr.Code != tc.wantCode {
				t.Errorf("ProbeError.Code = %d, want %d", probeErr.Code, tc.wantCode)
			}
			if probeErr.Message != tc.wantMessage {
				t.Errorf("ProbeError.Message = %q, want %q — this string is persisted as the "+
					"file's reason and served to clients", probeErr.Message, tc.wantMessage)
			}
		})
	}
}
