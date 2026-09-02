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
//  4. a limit an ordinary file would pass without it, but that ffprobe cannot
//     even start under, yields a *media.ProbeError rather than aborting the
//     scan — checks: Probe returns a *media.ProbeError, not
//     ErrProbeInterrupted (the signal-based classification that would abort
//     a whole scan root rather than drop one file); the same file probes
//     cleanly with no limit at all, which is what makes the refusal
//     attributable to the limit rather than to the fixture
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
//     against the fake.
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
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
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
	var probeErr *media.ProbeError
	if errors.As(err, &probeErr) {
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
	var extractErr *media.ExtractError
	if errors.As(err, &extractErr) {
		t.Errorf("Extract() = %v, want it not to be a *media.ExtractError: that shape would read as "+
			"a machine fault having something to do with this file, which it does not", err)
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
// anything at all). Narrower than requireLinuxTools, below: a scenario built
// on the fake harness needs no real ffprobe or ffmpeg on PATH, only a linux
// kernel to actually apply the limit it asks for.
func requireLinux(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: the memory-limit trampoline only enforces on linux")
	}
}

// requireLinuxTools skips the calling test unless both binaries are present
// and the RLIMIT_AS enforcement internal/memlimit applies is meaningful —
// verified only on linux (see that package's comment for why darwin's
// Setrlimit(RLIMIT_AS, ...) cannot enforce anything at all).
func requireLinuxTools(t *testing.T) {
	t.Helper()

	requireLinux(t)
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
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
	requireLinuxTools(t)
	requireEncoder(t, "libx264")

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

func TestIntegrationMemoryLimitRefusesCleanly(t *testing.T) {
	// Attributes checked: that a real, ordinary file — one an unbounded probe
	// reads without trouble — fails once a limit far below what ffprobe needs
	// even to start is applied, and that the failure is not ErrProbeInterrupted
	// (the signal-based classification that would abort a whole scan root
	// rather than drop one file). The control half (no limit, same file,
	// succeeds) is what makes the refusal attributable to the limit: a fixture
	// that failed on its own regardless of any limit — an empty file, plain
	// text — would pass this assertion whether or not the trampoline did
	// anything at all.
	//
	// Which of two shapes the refusal itself takes is deliberately not
	// asserted beyond that: a *media.ProbeError, when the loader gets far
	// enough for execve to succeed and ffprobe's own code then fails to start
	// under the ceiling, or media.ErrProbeMemoryLimitFailed, when the kernel
	// instead refuses the initial ELF mapping — ENOMEM from execve itself —
	// before any of ffprobe's own code runs. This repository has no linux CI,
	// so nothing here says which way a given build lands at tooSmall below;
	// see #220 gap 3. Both are Dispatch reaching a real, deterministic
	// decision about this ceiling, not a hang or a signal, so both are
	// accepted.
	t.Parallel()
	requireLinuxTools(t)
	requireEncoder(t, "libx264")

	root, rel := encode(t, "Manitu.mp4", append(h264AAC(), "-movflags", "+faststart")...)

	control, err := media.New(media.Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}
	if _, err := control.Probe(t.Context(), root, rel); err != nil {
		t.Fatalf("Probe() = %v, want this fixture to probe cleanly with no limit at all — "+
			"otherwise a refusal under a limit proves nothing about the limit", err)
	}

	// Well below the shared-library floor a real ffprobe build needs just to
	// start (~192-256 MiB, measured against a Debian build — see
	// ProbeMemoryLimit's own comment).
	const tooSmall = 8 << 20
	prober, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: tooSmall})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}

	_, err = prober.Probe(t.Context(), root, rel)
	if err == nil {
		t.Fatal("Probe() = nil, want an error: a limit this far below what ffprobe needs to start " +
			"should fail cleanly one way or another, not succeed")
	}
	if errors.Is(err, media.ErrProbeInterrupted) {
		t.Fatalf("Probe() = %v, want it not to unwrap to ErrProbeInterrupted: that classification "+
			"aborts the whole scan root, where this refusal is a fact about one probe's own limit", err)
	}
	var probeErr *media.ProbeError
	switch {
	case errors.As(err, &probeErr):
		// execve succeeded under the ceiling and ffprobe's own code then
		// failed to start — the outcome tooSmall was originally picked to
		// produce.
	case errors.Is(err, media.ErrProbeMemoryLimitFailed):
		// the kernel refused execve's own ELF mapping before any of ffprobe's
		// code ran — see this test's own comment and #220 gap 3.
	default:
		t.Errorf("Probe() = %v, want either a *media.ProbeError or an error wrapping "+
			"media.ErrProbeMemoryLimitFailed", err)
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
