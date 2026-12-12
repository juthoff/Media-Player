// Tests for Options.MemoryLimit and ThumbnailOptions.MemoryLimit: the
// internal/memlimit trampoline #212 added to bound a probe or extraction
// child's total virtual memory, on top of the per-stream/per-allocation
// bounds #206 already carries.
//
// Package media_test: see media_test.go, which also holds the fake ffprobe
// and TestMain's own Dispatch call — required for the trampoline to reach a
// real target at all when os.Executable() resolves to this test binary.
//
// RLIMIT_AS enforcement itself is platform-specific — verified by hand
// against real linux/arm64 (see internal/memlimit's package comment for how,
// since this repository has no CI to run it on Linux) rather than assumed
// here. What these scenarios own is what this package's own code is
// responsible for: that the trampoline is invoked only when a caller asks
// for it and reaches a real target correctly when it does, and that an
// ordinary ffprobe refusal still reaches Probe as a *media.ProbeError once
// the trampoline is in front of it. What happens when the trampoline itself
// cannot start ffprobe at all — ErrProbeMemoryLimitFailed, and
// classifyProbeFailure's abortRoot-not-dropFile disposition for it — is
// internal/scanner's own test to make, since classifyProbeFailure is
// unexported there.
//
// Scenarios:
//  1. a nonzero MemoryLimit correctly threads self and the trampoline argv
//     through to a real exec, round-tripping through this test binary as the
//     trampoline — checks: Probe succeeds against the fake harness and
//     returns the fake's own canned result, which is only possible if self,
//     the sentinel and the stripped-down argv Dispatch hands to the fake all
//     agree with each other. Extract's own trampoline hop is not repeated
//     here: it is the same mechanism against the same Dispatch, exercised
//     end to end against real ffmpeg by scenario 3 below
//  2. leaving MemoryLimit unset never invokes the trampoline — checks: the
//     fake ffprobe's recorded argv is exactly probeArgs, at the length
//     probeArgs itself has — proof no sentinel, limit or self path was
//     prepended, which the trampolined shape in scenario 1 could not have
//     produced by accident
//  3. a generous MemoryLimit leaves an ordinary probe and an ordinary
//     extraction unaffected — checks: Probe and Extract both succeed through
//     the trampoline hop, against real ffprobe/ffmpeg; and that the two
//     constants a real caller relies on are not themselves zero, which would
//     pass every other scenario here while shipping the trampoline disabled
//  4. a limit ffprobe cannot even start under is caught at construction,
//     before any file is ever probed — checks: New returns an error wrapping
//     media.ErrProbeMemoryCeilingUnusable, not
//     media.ErrProbeInterrupted (the signal-based classification that is for
//     a per-probe failure, not a construction-time self-check). Scenario 8
//     below is Extract's counterpart. Before issue #329 added
//     verifyProbeMemoryCeiling, this same ceiling only surfaced later, as a
//     *media.ProbeError or media.ErrProbeMemoryLimitFailed against a real
//     file — see #329 for why construction is the better place to catch it.
//  5. the trampoline itself failing to reach ffprobe at all — a resolved
//     binary path that stops existing between New and Probe, standing in for
//     a stale path or a package removed mid-run — surfaces as
//     media.ErrProbeMemoryLimitFailed rather than as a *media.ProbeError.
//     This is the discrimination scanner/probe.go's classifyProbeFailure
//     depends on to route a machine fault to abortRoot instead of dropFile;
//     nothing else in this file exercises it, because scenarios 1-4 all give
//     Dispatch a real target to reach.
//  6. scenario 5's counterpart for Extract — a resolved ffmpeg path that
//     stops existing between NewThumbnailer and Extract surfaces as
//     media.ErrExtractMemoryLimitFailed rather than as a *media.ExtractError.
//     Nothing else in this file proves ErrExtractMemoryLimitFailed is ever
//     actually produced; scanner/thumbnail.go's own comment on why it treats
//     that error like any other per-file Extract failure, rather than
//     aborting the pass, only makes sense once the error can be shown to
//     occur at all.
//  7. the trampoline's Setrlimit call actually lands on the child running
//     under it, not merely on the argv it was handed — checks, against the
//     fake harness with fakeOptions.recordUlimitV, that an unset MemoryLimit
//     leaves the child's own "ulimit -v" reading "unlimited" and that a
//     nonzero one leaves it reading no more than the requested ceiling. This
//     is #220's answer to a gap scenario 2 above cannot close on its own:
//     memlimit.Dispatch reproduces the wrapped argv byte-for-byte after
//     stripping its own sentinel prefix, so a regression that silently
//     trampolined every probe regardless of MemoryLimit would still pass
//     scenario 2's argv-shape check. Linux-only, like scenario 4's
//     TestIntegrationMemoryLimitRefusesCleanly below, because RLIMIT_AS is
//     not settable on darwin at all (see internal/memlimit's package
//     comment) — unlike that scenario, this one needs no real ffprobe or
//     ffmpeg on PATH, only a linux kernel to enforce the limit, since it runs
//     against the fake. The nonzero half is skipped under -race, where the
//     trampoline applies no ceiling (memlimit.RaceBuild, #17); the unset half
//     still runs.
//  8. scenario 4's counterpart for NewThumbnailer/Extract — a limit ffmpeg
//     cannot even start under is caught at construction, wrapping
//     media.ErrExtractMemoryCeilingUnusable.
//  9. the shipped ProbeMemoryLimit and ExtractMemoryLimit admit a realistic
//     multi-track film and keep headroom over the binary's own start-up cost
//     (#216) — checks, against real ffprobe/ffmpeg: Probe of the realistic
//     fixture (1080p H.264, eight AAC, eight mov_text) returns err nil,
//     len(Info.AudioTracks) 8 and len(Info.SubtitleTracks) 8 under
//     ProbeMemoryLimit; Extract of a frame of it returns err nil under
//     ExtractMemoryLimit; and New and NewThumbnailer both still construct at
//     four fifths of their constant, so each keeps at least 25% over the
//     floor its construction self-check (#329) measures. No assertion sits
//     near a measured need: ffmpeg 6.1's extraction is non-monotonic close to
//     its edge, and a margin that tight would be flaky in CI.
//  10. an ffprobe that runs out of address space under the trampoline is not
//     the file's own refusal (#741) — against the fake harness, which prints
//     the -show_error object a real ffprobe prints for AVERROR(ENOMEM) and
//     exits 1. Checks, under MemoryLimit 64 MiB: errors.Is(err,
//     media.ErrProbeMemoryCeiling) true, errors.As(err, *media.ProbeError)
//     false, err.Error() naming neither the root nor the file, and exactly one
//     ceiling WARN record, carrying limitMiB=64 (other WARN records, such as
//     a diagnostic the child printed, are not counted). Checks the two
//     neighbours that must stay ordinary refusals: the same ENOMEM document
//     with MemoryLimit 0 is still a *media.ProbeError with Code -12, and an
//     explained refusal with
//     another code (AVERROR_INVALIDDATA) under 64 MiB is still a
//     *media.ProbeError with that code; neither matches
//     ErrProbeMemoryCeiling, and neither logs a limitMiB attribute.
//  11. scenario 10 against real ffprobe — checks, for a Matroska carrying 50
//     MiB of attached fonts (the measurement harness's attachmentsFixture,
//     which needs 392-448 MiB to probe): Probe returns err nil with no
//     MemoryLimit, and under a 320 MiB Prober returns either an error matching
//     media.ErrProbeMemoryCeiling (arm64, where ffprobe explains the refusal as
//     ENOMEM) or an unexplained *media.ProbeError (CI's x86_64 ffmpeg 6.1, which
//     runs out before printing -show_error), never an explained
//     *media.ProbeError. The ENOMEM mapping itself is pinned by scenario 10's
//     fake, which does not depend on the build. Linux-only,
//     like scenario 4; skipped when New itself cannot start at 320 MiB (the
//     start-up floor is 240-256 MiB), and failed outright when 320 MiB admits
//     the fixture, since the scenario then proves nothing.
//  12. a 64-stream file the shipped ProbeMemoryLimit refuses is not the file's
//     own refusal (#1581) — checks, against real ffprobe, for the measurement
//     harness's streamCopiedAttack and then distinctlyEncodedAttack (600-624
//     MiB on ffmpeg 7.1): Probe returns err nil with no MemoryLimit, and under
//     ProbeMemoryLimit an error of one of scenario 11's two correct shapes,
//     never an explained *media.ProbeError. Linux-only, like scenario 4;
//     skipped at the first file the build admits (ffmpeg 5.1 and CI's 6.1).
//
// Scenarios 4, 7's nonzero half, 8, 11 and 12 assert that the ceiling really
// bounds a child, so they skip under -race (skipIfRaceBuild): a race build's
// trampoline applies none (memlimit.RaceBuild, #17). `make test` runs them.
//
// Out of scope:
//   - Proving RLIMIT_AS actually bounds a real decode's memory, as opposed to
//     merely preventing ffprobe from starting at all. That needs a fixture
//     complex enough to survive process startup and still exceed the
//     ceiling, which is what #216's real-build re-derivation is for.
//   - internal/memlimit's own mechanics (the sentinel, Dispatch's argv
//     parsing, the raw exec) — internal/memlimit/memlimit_test.go covers
//     those directly.
//   - classifyProbeFailure's disposition for ErrProbeMemoryLimitFailed
//     (abortRoot, never dropFile) — classifyProbeFailure is unexported to
//     internal/scanner, so that assertion belongs to that package's own
//     tests: see TestClassifyProbeFailureAbortsRootOnMachineFault in
//     internal/scanner/probe_internal_test.go.
package media_test

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
)

func TestMemoryLimitThreadsThroughToRealTarget(t *testing.T) {
	// Attributes checked: that Probe and Extract, given a nonzero MemoryLimit
	// pointed at the fake harness, still return the fake's own canned result —
	// which only happens if self (this test binary), the sentinel, the
	// encoded limit and the stripped-down argv Dispatch hands onward all agree
	// with what Args built and what the fake script expects to see. A break
	// anywhere in that chain — self resolved wrong, the limit mis-encoded, the
	// prefix not stripped correctly — surfaces here as the fake never running
	// at all, not as a subtly wrong argument.
	t.Parallel()

	probeFake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	prober, err := media.NewForTest(media.Options{
		Binary: probeFake.prober.Binary(), Logger: discardLogger(), MemoryLimit: 64 << 20,
	})
	if err != nil {
		t.Fatalf("NewForTest() = %v, want a Prober", err)
	}
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	got, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion through the trampoline", err)
	}
	if got.Container == nil || *got.Container != "mp4" {
		t.Errorf("Probe() returned %+v, want the fake's own canned container \"mp4\" — the fake "+
			"never ran, or ran with the wrong argv", got)
	}
}

func TestMemoryLimitFailedTrampolineYieldsErrProbeMemoryLimitFailed(t *testing.T) {
	// Attributes checked: that when Dispatch itself cannot reach the real
	// target — here, a binary path that resolved cleanly at New but stopped
	// existing by the time Probe ran, standing in for a stale path or a
	// package removed mid-run — Probe returns media.ErrProbeMemoryLimitFailed,
	// not a *media.ProbeError. This is the one assertion the rest of this file
	// never makes: scenarios 1, 3 and 4 all give Dispatch a real target to
	// reach, so none of them exercise the branch classifyProbeFailure relies
	// on to route a machine fault to abortRoot instead of dropFile.
	t.Parallel()

	// newFake stages the script in this test's own t.TempDir, so the removal
	// below cannot disturb a scenario running in parallel.
	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	binary := fake.prober.Binary()
	// 64 MiB is arbitrary: only a nonzero MemoryLimit matters here, since
	// nothing ever runs under the ceiling this scenario applies.
	prober, err := media.NewForTest(media.Options{Binary: binary, Logger: discardLogger(), MemoryLimit: 64 << 20})
	if err != nil {
		t.Fatalf("NewForTest() = %v, want a Prober", err)
	}
	// Removed after New, which requires the path to resolve, and by removal
	// rather than a bad path so ENOENT lands on Dispatch's own execve —
	// exitExecFailed — instead of on the parent's exec of self.
	if err := os.Remove(binary); err != nil {
		t.Fatalf("removing the fake binary = %v, want it gone before Probe runs", err)
	}

	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	_, err = prober.Probe(t.Context(), root, rel)
	if !errors.Is(err, media.ErrProbeMemoryLimitFailed) {
		t.Fatalf("Probe() = %v, want it to unwrap to media.ErrProbeMemoryLimitFailed: the "+
			"trampoline never reached a real target, which must not read as the file's own refusal", err)
	}
	if _, ok := errors.AsType[*media.ProbeError](err); ok {
		t.Errorf("Probe() = %v, want it not to be a *media.ProbeError: that shape would route to "+
			"dropFile for a machine fault that has nothing to do with this file", err)
	}
}

func TestMemoryLimitFailedTrampolineYieldsErrExtractMemoryLimitFailed(t *testing.T) {
	// Attributes checked: Extract's counterpart to
	// TestMemoryLimitFailedTrampolineYieldsErrProbeMemoryLimitFailed above —
	// that a resolved ffmpeg path removed between NewThumbnailer and Extract
	// surfaces as media.ErrExtractMemoryLimitFailed, not a
	// *media.ExtractError. Nothing else in this file, or in scanner/thumbnail.go's
	// own comment about why that error does not stop the extraction pass,
	// proves the error is ever actually produced.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{})
	binary := fake.thumbnailer.Binary()
	thumbnailer, err := media.NewThumbnailerForTest(
		media.ThumbnailOptions{Binary: binary, Logger: discardLogger(), MemoryLimit: 64 << 20})
	if err != nil {
		t.Fatalf("NewThumbnailerForTest() = %v, want a Thumbnailer", err)
	}
	if err := os.Remove(binary); err != nil {
		t.Fatalf("removing the fake binary = %v, want it gone before Extract runs", err)
	}

	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	_, err = thumbnailer.Extract(t.Context(), root, rel, time.Second, defaultStreamIndex)
	if !errors.Is(err, media.ErrExtractMemoryLimitFailed) {
		t.Fatalf("Extract() = %v, want it to unwrap to media.ErrExtractMemoryLimitFailed: the "+
			"trampoline never reached a real target, which must not read as the file's own refusal", err)
	}
	if _, ok := errors.AsType[*media.ExtractError](err); ok {
		t.Errorf("Extract() = %v, want it not to be a *media.ExtractError: that shape would read as "+
			"a machine fault having something to do with this file, which it does not", err)
	}
}

// enomemShowError is the -show_error object a real ffprobe prints when its
// header read runs out of address space: AVERROR(ENOMEM), which is -12.
const enomemShowError = `{"error":{"code":-12,"string":"Cannot allocate memory"}}`

// ceilingWarning is the message of the WARN record Probe writes when ffprobe
// ran out of the address space its ceiling allows (#741).
const ceilingWarning = "ffprobe ran out of the memory its ceiling allows; the file is kept"

// TestMemoryCeilingRefusalIsNotTheFilesFault covers scenario 10 (#741).
func TestMemoryCeilingRefusalIsNotTheFilesFault(t *testing.T) {
	// Attributes checked: errors.Is(err, media.ErrProbeMemoryCeiling),
	// errors.As(err, *media.ProbeError) and that ProbeError's Code,
	// err.Error() against the root and the file name, and the WARN records
	// Options.Logger received, by count and by their limitMiB attribute.
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// memoryLimit is Options.MemoryLimit for the Prober under test.
		memoryLimit uint64
		// stdout is the -show_error document the fake prints before exiting 1.
		stdout string
		// wantCeiling says the error must match ErrProbeMemoryCeiling and not be
		// a *media.ProbeError; false says the opposite.
		wantCeiling bool
		// wantCode is the *media.ProbeError's Code when wantCeiling is false.
		wantCode int
	}{
		{
			name:        "ENOMEM under a configured ceiling is the ceiling, not the file",
			memoryLimit: 64 << 20,
			stdout:      enomemShowError,
			wantCeiling: true,
		},
		{
			// With no ceiling configured, nothing this server imposed can have
			// caused the ENOMEM, so it stays ffprobe's own explained refusal.
			name:        "ENOMEM with no ceiling configured stays an explained refusal",
			memoryLimit: 0,
			stdout:      enomemShowError,
			wantCode:    -12,
		},
		{
			// The ceiling must not widen into every explained refusal under it:
			// a file that is not media still has to lose its row.
			name:        "another explained refusal under a ceiling stays an explained refusal",
			memoryLimit: 64 << 20,
			stdout:      `{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}`,
			wantCode:    -1094995529,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			logger, logged := recordingLogger()
			binary, _, _, _ := stageFakeBinary(t, "ffprobe", fakeOptions{stdout: tt.stdout, exit: 1})
			prober, err := media.NewForTest(media.Options{
				Binary: binary, Logger: logger, MemoryLimit: tt.memoryLimit,
			})
			if err != nil {
				t.Fatalf("NewForTest() = %v, want a Prober", err)
			}
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)

			_, err = prober.Probe(t.Context(), root, rel)
			if err == nil {
				t.Fatal("Probe() = nil, want an error: the fake exited 1 with a -show_error object")
			}

			var probeErr *media.ProbeError
			isProbeErr := errors.As(err, &probeErr)
			isCeiling := errors.Is(err, media.ErrProbeMemoryCeiling)
			warnings := warnLines(logged())

			if !tt.wantCeiling {
				if isCeiling {
					t.Errorf("Probe() = %v, want it not to match media.ErrProbeMemoryCeiling", err)
				}
				if !isProbeErr {
					t.Fatalf("Probe() = %v (%T), want a *media.ProbeError: an explained refusal the "+
						"ceiling did not cause is still the file's own", err, err)
				}
				if probeErr.Code != tt.wantCode {
					t.Errorf("ProbeError.Code = %d, want %d", probeErr.Code, tt.wantCode)
				}
				for _, line := range warnings {
					if strings.Contains(line, "limitMiB=") {
						t.Errorf("logged %q, want no limitMiB attribute: no ceiling was blamed", line)
					}
				}
				return
			}

			if !isCeiling {
				t.Errorf("Probe() = %v, want it to match media.ErrProbeMemoryCeiling: ffprobe ran out "+
					"of the address space this server granted it, which says nothing about the file", err)
			}
			if isProbeErr {
				t.Errorf("Probe() = %v, want it not to be a *media.ProbeError: that shape is an "+
					"explained refusal, and the scanner tombstones an indexed title for one", err)
			}
			if msg := err.Error(); strings.Contains(msg, root) || strings.Contains(msg, rel) {
				t.Errorf("Probe() error = %q, want it to name neither %q nor %q: it reaches clients", msg, root, rel)
			}
			// Only the ceiling's own record is counted: any other WARN, such as
			// a line the child printed to stderr that Probe logs as ffprobe's
			// own diagnostic, says nothing about the ceiling. (A race build's
			// trampoline used to print the runtime's "cannot allocate memory"
			// here; since #17 it applies no ceiling at all.)
			var ceilingWarnings []string
			for _, line := range warnings {
				if strings.Contains(line, ceilingWarning) {
					ceilingWarnings = append(ceilingWarnings, line)
				}
			}
			if len(ceilingWarnings) != 1 || !strings.Contains(ceilingWarnings[0], "limitMiB=64") {
				t.Errorf("WARN records = %q, want exactly one %q, carrying limitMiB=64 — the log line is "+
					"the operator's only sign the ceiling, not the file, refused the probe", warnings, ceilingWarning)
			}
		})
	}
}

// warnLines returns the lines of a recordingLogger's text output that slog
// wrote at WARN.
func warnLines(logged string) []string {
	var warnings []string
	for line := range strings.SplitSeq(logged, "\n") {
		if strings.Contains(line, "level=WARN") {
			warnings = append(warnings, line)
		}
	}
	return warnings
}

// TestIntegrationMemoryCeilingRefusalIsNotTheFilesFault covers scenario 11
// (#741).
func TestIntegrationMemoryCeilingRefusalIsNotTheFilesFault(t *testing.T) {
	// Attributes checked: Probe's err with no MemoryLimit; under 320 MiB, that
	// err is media.ErrProbeMemoryCeiling or a *media.ProbeError with
	// Unexplained() true, never an explained *media.ProbeError.
	t.Parallel()
	skipIfRaceBuild(t)
	realffmpeg.RequireLinuxX264(t)

	// Between the start-up floor (240-256 MiB) and what the fixture's header
	// read needs (392-448 MiB), measured by TestMeasureMemoryCeiling.
	const ceiling = 320 << 20
	fixture := attachmentsFixture(t)

	unlimited, err := media.New(media.Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}
	if _, err := unlimited.Probe(t.Context(), fixture.root, fixture.rel); err != nil {
		t.Fatalf("Probe() with no MemoryLimit = %v, want the fixture probed cleanly: without that, "+
			"a refusal under the ceiling below proves nothing about the ceiling", err)
	}

	bounded, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: ceiling})
	if err != nil {
		t.Skipf("skipping: this ffprobe cannot start under %d MiB (New() = %v)", ceiling>>20, err)
	}
	_, err = bounded.Probe(t.Context(), fixture.root, fixture.rel)
	if err == nil {
		t.Fatalf("Probe() under %d MiB = nil, want a refusal: the fixture was measured to need "+
			"392-448 MiB, so this build no longer reproduces #741 and the scenario proves nothing", ceiling>>20)
	}
	requireCeilingRefusalShape(t, fixture.name, ceiling, err)
}

// TestIntegrationManyStreamProbeRefusalIsNotTheFilesFault covers scenario 12
// (#1581).
func TestIntegrationManyStreamProbeRefusalIsNotTheFilesFault(t *testing.T) {
	// Attributes checked, per fixture: Probe's err with no MemoryLimit; under
	// media.ProbeMemoryLimit, that err is media.ErrProbeMemoryCeiling or a
	// *media.ProbeError with Unexplained() true.
	t.Parallel()
	skipIfRaceBuild(t)
	realffmpeg.RequireLinuxX264(t)

	unlimited, err := media.New(media.Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}
	bounded, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: media.ProbeMemoryLimit})
	if err != nil {
		t.Fatalf("New(MemoryLimit: ProbeMemoryLimit) = %v, want a Prober: it is the shipped ceiling", err)
	}

	// Builders, not fixtures, and no subtests: a build that admits the cheap
	// first file skips the whole test before the 64 encodes of the second.
	for _, build := range []func() measureFixture{
		func() measureFixture { return streamCopiedAttack(t) },
		func() measureFixture { return distinctlyEncodedAttack(t, 2) },
	} {
		fixture := build()
		if _, err := unlimited.Probe(t.Context(), fixture.root, fixture.rel); err != nil {
			t.Fatalf("%s: Probe() with no MemoryLimit = %v, want the fixture probed cleanly: without that, "+
				"a refusal under ProbeMemoryLimit proves nothing about the ceiling", fixture.name, err)
		}

		_, err := bounded.Probe(t.Context(), fixture.root, fixture.rel)
		if err == nil {
			t.Skipf("skipping: this ffprobe admits %q under %d MiB, so that file has no refusal to check",
				fixture.name, media.ProbeMemoryLimit>>20)
		}
		requireCeilingRefusalShape(t, fixture.name, media.ProbeMemoryLimit, err)
	}
}

// requireCeilingRefusalShape fails the test unless err, what Probe returned for
// the named fixture under limit bytes, is a refusal the scanner keeps the title
// for.
func requireCeilingRefusalShape(t *testing.T, fixture string, limit uint64, err error) {
	t.Helper()

	// Two shapes are correct, and which one a run gets depends on the build,
	// not on this package. On arm64 (ffmpeg 5.1, 6.1 and the add-on's 7.1) ffprobe
	// explains the refusal as AVERROR(ENOMEM), which Probe turns into
	// ErrProbeMemoryCeiling. On CI's x86_64 6.1 it runs out before it can
	// print -show_error at all, the unexplained *ProbeError #213 already keeps.
	// Either way the scanner keeps the title. The one wrong shape is an
	// explained *ProbeError, which is #741 itself: it drops the title.
	var probeErr *media.ProbeError
	switch {
	case errors.Is(err, media.ErrProbeMemoryCeiling):
		t.Logf("%s: Probe() under %d MiB = %v: explained ENOMEM, recognised as the ceiling", fixture, limit>>20, err)
	case errors.As(err, &probeErr) && probeErr.Unexplained():
		t.Logf("%s: Probe() under %d MiB = %v: unexplained refusal, already kept since #213", fixture, limit>>20, err)
	case errors.As(err, &probeErr):
		t.Errorf("%s: Probe() under %d MiB = %v (Code %d), want media.ErrProbeMemoryCeiling or an unexplained "+
			"*media.ProbeError: the scanner tombstones an indexed title for an explained refusal", fixture,
			limit>>20, err, probeErr.Code)
	default:
		t.Errorf("%s: Probe() under %d MiB = %v, want media.ErrProbeMemoryCeiling or an unexplained "+
			"*media.ProbeError — anything else is not the refusal this scenario is about", fixture, limit>>20, err)
	}
}

func TestMemoryLimitUnsetNeverInvokesTrampoline(t *testing.T) {
	// Attributes checked: that the fake ffprobe's recorded argv is exactly
	// probeArgs, at probeArgs' own length — proof nothing was prepended,
	// which is the shape every trampolined invocation in scenario 1 has and
	// every direct one does not.
	t.Parallel()

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	if _, err := fake.prober.Probe(t.Context(), root, rel); err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}

	got := fake.arguments(t)
	want := probeArgsFor(t, root, rel)
	if len(got) != len(want) {
		t.Fatalf("ffprobe ran with %d arguments %v, want %d %v: Options.MemoryLimit was left at "+
			"its zero value, which must disable the trampoline entirely rather than merely leave "+
			"it unenforced", len(got), got, len(want), want)
	}
}

// TestMemoryLimitTrampolineAppliesRealUlimit covers scenario 7.
func TestMemoryLimitTrampolineAppliesRealUlimit(t *testing.T) {
	// Attributes checked: what the fake's own "ulimit -v" reads back as, not
	// merely what argv it was called with. TestMemoryLimitUnsetNeverInvokesTrampoline
	// above only proves argv shape, which memlimit.Dispatch reproduces
	// byte-for-byte after stripping its own sentinel prefix — a regression
	// that silently defaulted MemoryLimit to ProbeMemoryLimit (always
	// trampolined, even when unset) would still leave that argv looking
	// exactly as expected. This is the one assertion in this file that would
	// catch it.
	t.Parallel()
	requireLinux(t)

	t.Run("unset MemoryLimit leaves the child's own ulimit untouched", func(t *testing.T) {
		t.Parallel()

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, recordUlimitV: true})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		if _, err := fake.prober.Probe(t.Context(), root, rel); err != nil {
			t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
		}

		if got := fake.ulimitV(t); got != "unlimited" {
			t.Errorf(`ulimit -v inside the untrampolined child = %q, want "unlimited": `+
				"Options.MemoryLimit was left at its zero value, which must leave RLIMIT_AS "+
				"untouched, not merely omit it from argv", got)
		}
	})

	t.Run("nonzero MemoryLimit bounds the child's own ulimit", func(t *testing.T) {
		t.Parallel()
		skipIfRaceBuild(t)

		// 128 MiB divides evenly by the 1 KiB blocks ulimit -v reports in, so
		// the expected reading is exact rather than merely bounded above, as
		// long as this process itself runs under no tighter pre-existing
		// limit — the same assumption TestIntegrationMemoryLimitRefusesCleanly
		// below makes about its own ceiling.
		const limitBytes = 128 << 20
		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, recordUlimitV: true})
		prober, err := media.NewForTest(media.Options{
			Binary: fake.prober.Binary(), Logger: discardLogger(), MemoryLimit: limitBytes,
		})
		if err != nil {
			t.Fatalf("NewForTest() = %v, want a Prober", err)
		}

		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		if _, err := prober.Probe(t.Context(), root, rel); err != nil {
			t.Fatalf("Probe() = %v, want a probe that ran to completion through the trampoline", err)
		}

		got := fake.ulimitV(t)
		if got == "unlimited" {
			t.Fatal(`ulimit -v inside the trampolined child = "unlimited", want a bounded reading: ` +
				"a nonzero Options.MemoryLimit must actually reach Setrlimit, not merely be encoded into argv")
		}
		gotKiB, err := strconv.ParseUint(got, 10, 64)
		if err != nil {
			t.Fatalf("ulimit -v inside the trampolined child = %q, want a decimal count of 1 KiB blocks: %v", got, err)
		}
		// <=, not ==: a test runner whose own environment already runs under a
		// tighter RLIMIT_AS than limitBytes would correctly clamp lower still
		// (see internal/memlimit's Getrlimit clamp, and clampRequestedLimit's
		// own unit test in internal/memlimit for that arithmetic in
		// isolation) — what this scenario owns is that the ceiling was applied
		// at all, not the exact value a CI runner's own limits happen to allow.
		if wantKiB := uint64(limitBytes) / 1024; gotKiB > wantKiB {
			t.Errorf("ulimit -v inside the trampolined child = %d KiB, want at most %d KiB (%d bytes): "+
				"MemoryLimit did not bound the child's own RLIMIT_AS", gotKiB, wantKiB, limitBytes)
		}
	})
}

// requireLinux skips the calling test unless the RLIMIT_AS enforcement
// internal/memlimit applies is meaningful — verified only on linux (see that
// package's comment for why darwin's Setrlimit(RLIMIT_AS, ...) cannot enforce
// anything at all). Narrower than realffmpeg.RequireLinux: a scenario built
// on the fake harness needs no real ffprobe or ffmpeg on PATH, only a linux
// kernel to actually apply the limit it asks for.
func requireLinux(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: the memory-limit trampoline only enforces on linux")
	}
}

// skipIfRaceBuild skips the calling test under -race. A race build's
// trampoline applies no RLIMIT_AS ceiling (memlimit.RaceBuild, #17), so a
// scenario asserting that the ceiling really bounds a child cannot hold there;
// `make test` runs it.
func skipIfRaceBuild(t *testing.T) {
	t.Helper()

	if memlimit.RaceBuild {
		t.Skip("skipping: a race build's trampoline applies no address-space ceiling (#17); make test runs this")
	}
}

func TestIntegrationMemoryLimitAdmitsOrdinaryWork(t *testing.T) {
	// Attributes checked: that Probe and Extract both succeed through the
	// trampoline hop against real ffprobe/ffmpeg, given a limit generous
	// enough for ordinary small-file work — proving argv, stdout and stderr
	// all survive the re-exec faithfully, not merely that the mechanism
	// exists. Also that the two constants cmd/mediaserver actually wires in
	// are themselves nonzero: a re-derivation (#216) that lands on zero would
	// silently disable the trampoline in production while leaving every
	// scenario in this file green, since a Probe/Extract call given
	// MemoryLimit 0 behaves identically to one that was never trampolined.
	t.Parallel()
	realffmpeg.RequireLinuxX264(t)

	if media.ProbeMemoryLimit == 0 {
		t.Fatal("media.ProbeMemoryLimit is 0, want it nonzero: a caller passing this constant would " +
			"unknowingly run every probe unbounded, the exact regression #212 exists to prevent")
	}
	if media.ExtractMemoryLimit == 0 {
		t.Fatal("media.ExtractMemoryLimit is 0, want it nonzero, for the same reason")
	}

	prober, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: media.ProbeMemoryLimit})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}
	thumbnailer, err := media.NewThumbnailer(
		media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: media.ExtractMemoryLimit})
	if err != nil {
		t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer", err)
	}

	root, rel := encode(t, "Manitu.mp4", append(h264AAC(), "-movflags", "+faststart")...)

	if _, err := prober.Probe(t.Context(), root, rel); err != nil {
		t.Errorf("Probe() = %v, want a probe that ran to completion through the trampoline", err)
	}
	if _, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, defaultStreamIndex); err != nil {
		t.Errorf("Extract() = %v, want a frame extracted through the trampoline", err)
	}
}

// TestIntegrationMemoryLimitAdmitsRealisticMultiTrack covers scenario 9.
func TestIntegrationMemoryLimitAdmitsRealisticMultiTrack(t *testing.T) {
	// Attributes checked: Probe's err, len(Info.AudioTracks) and
	// len(Info.SubtitleTracks) for the realistic fixture under
	// ProbeMemoryLimit; Extract's err for it under ExtractMemoryLimit; and
	// New's and NewThumbnailer's err at four fifths of their constant. A
	// re-derivation (#216) that set either constant below what a household's
	// film needs, or so close to the start-up floor that a slightly heavier
	// ffmpeg build could no longer start under it, fails here.
	t.Parallel()
	realffmpeg.RequireLinuxX264(t)

	fixture := realisticFixture(t)

	t.Run("Probe reads every track of the realistic film under ProbeMemoryLimit", func(t *testing.T) {
		t.Parallel()

		prober, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: media.ProbeMemoryLimit})
		if err != nil {
			t.Fatalf("New(MemoryLimit: ProbeMemoryLimit) = %v, want a Prober", err)
		}
		info, err := prober.Probe(t.Context(), fixture.root, fixture.rel)
		if err != nil {
			t.Fatalf("Probe() = %v, want the realistic film probed under ProbeMemoryLimit (%d MiB)",
				err, media.ProbeMemoryLimit>>20)
		}
		if got := len(info.AudioTracks); got != 8 {
			t.Errorf("len(Info.AudioTracks) = %d, want the 8 AAC tracks the fixture muxed", got)
		}
		if got := len(info.SubtitleTracks); got != 8 {
			t.Errorf("len(Info.SubtitleTracks) = %d, want the 8 mov_text tracks the fixture muxed", got)
		}
	})

	t.Run("Extract takes a frame of the realistic film under ExtractMemoryLimit", func(t *testing.T) {
		t.Parallel()

		thumbnailer, err := media.NewThumbnailer(
			media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: media.ExtractMemoryLimit})
		if err != nil {
			t.Fatalf("NewThumbnailer(MemoryLimit: ExtractMemoryLimit) = %v, want a Thumbnailer", err)
		}
		if _, err := thumbnailer.Extract(
			t.Context(), fixture.root, fixture.rel, 500*time.Millisecond, defaultStreamIndex); err != nil {
			t.Errorf("Extract() = %v, want a frame of the realistic film under ExtractMemoryLimit (%d MiB)",
				err, media.ExtractMemoryLimit>>20)
		}
	})

	// margins is the construction-headroom table: each entry starts one real
	// binary under four fifths of the constant that bounds it.
	margins := []struct {
		// name says which constructor and constant the subtest exercises.
		name string
		// limit is four fifths of the shipped constant, in bytes.
		limit uint64
		// construct builds the Prober or Thumbnailer under limit and returns
		// its construction error.
		construct func(limit uint64) error
	}{
		{
			name:  "New starts under four fifths of ProbeMemoryLimit",
			limit: media.ProbeMemoryLimit * 4 / 5,
			construct: func(limit uint64) error {
				_, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: limit})
				return err
			},
		},
		{
			name:  "NewThumbnailer starts under four fifths of ExtractMemoryLimit",
			limit: media.ExtractMemoryLimit * 4 / 5,
			construct: func(limit uint64) error {
				_, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: limit})
				return err
			},
		},
	}
	for _, tt := range margins {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if err := tt.construct(tt.limit); err != nil {
				t.Errorf("construction at %d MiB = %v, want it to succeed: the shipped constant keeps "+
					"less than 25%% headroom over this ffmpeg build's own start-up cost", tt.limit>>20, err)
			}
		})
	}
}

func TestIntegrationMemoryLimitRefusesCleanly(t *testing.T) {
	// Attributes checked: that a limit far below what ffprobe needs even to
	// start is now caught at construction — New's own verifyProbeMemoryCeiling
	// self-check (issue #329) — rather than surfacing later against a real
	// file. Before #329, this scenario proved the refusal at Probe() time; the
	// whole point of that issue is that the same ceiling is unusable before
	// any file is ever probed, so New() itself must fail here, wrapping
	// ErrProbeMemoryCeilingUnusable.
	t.Parallel()
	realffmpeg.RequireLinux(t)
	skipIfRaceBuild(t)

	// Well below the shared-library floor a real ffprobe build needs just to
	// start: measured at 240 MiB on the add-on's ffmpeg 5.1 and 256 MiB on
	// Ubuntu 24.04's 6.1 (#216 — see ProbeMemoryLimit's own comment).
	const tooSmall = 8 << 20
	_, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: tooSmall})
	if err == nil {
		t.Fatal("New() = nil, want an error: a limit this far below what ffprobe needs to start " +
			"should be caught at construction, not leave a Prober whose first Probe call discovers it")
	}
	if !errors.Is(err, media.ErrProbeMemoryCeilingUnusable) {
		t.Errorf("New() = %v, want an error wrapping media.ErrProbeMemoryCeilingUnusable", err)
	}
	if errors.Is(err, media.ErrProbeInterrupted) {
		t.Errorf("New() = %v, want it not to unwrap to ErrProbeInterrupted: that classification is "+
			"for a per-probe signal, not a construction-time self-check refusal", err)
	}
}

func TestIntegrationExtractMemoryLimitRefusesCleanly(t *testing.T) {
	// Extract's counterpart to TestIntegrationMemoryLimitRefusesCleanly:
	// NewThumbnailer's own verifyExtractMemoryCeiling self-check (issue #329)
	// catches the same too-tight ceiling at construction, wrapping
	// ErrExtractMemoryCeilingUnusable.
	t.Parallel()
	realffmpeg.RequireLinux(t)
	skipIfRaceBuild(t)

	const tooSmall = 8 << 20
	_, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: tooSmall})
	if err == nil {
		t.Fatal("NewThumbnailer() = nil, want an error: a limit this far below what ffmpeg needs to " +
			"start should be caught at construction, not leave a Thumbnailer whose first Extract call " +
			"discovers it")
	}
	if !errors.Is(err, media.ErrExtractMemoryCeilingUnusable) {
		t.Errorf("NewThumbnailer() = %v, want an error wrapping media.ErrExtractMemoryCeilingUnusable", err)
	}
}

// probeArgsFor recomputes the exact argv Probe would build for root/rel with
// no trampoline in play, so TestMemoryLimitUnsetNeverInvokesTrampoline can
// compare lengths without depending on probeArgs' own unexported shape.
func probeArgsFor(t *testing.T, root, rel string) []string {
	t.Helper()

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	if _, err := fake.prober.Probe(t.Context(), root, rel); err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	return fake.arguments(t)
}
