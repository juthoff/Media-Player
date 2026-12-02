// Tests for the memory-ceiling half of selfcheck.go: runTrampolineSelfCheck,
// and the checks built on it that New, NewThumbnailer and NewSubtitleConverter
// run once at construction when a memory limit is configured —
// verifyProbeMemoryCeiling, verifyExtractMemoryCeiling (issue #329) and
// verifyConvertMemoryCeiling.
//
// What these exist to catch is a configured RLIMIT_AS ceiling too
// tight for the resolved ffprobe/ffmpeg to even start under
// internal/memlimit's trampoline — a fact that, without this check, would
// otherwise surface only later, against a real file, as
// ErrProbeMemoryLimitFailed/ErrExtractMemoryLimitFailed or a
// *ProbeError/*ExtractError.
//
// The mechanism under test here is the plumbing — that self, the sentinel
// and the argv survive the round trip through memlimit.Dispatch (this
// package's own TestMain answers it, see media_test.go) — not RLIMIT_AS
// enforcement itself, which is platform-specific and covered by
// memorylimit_test.go's linux-gated integration scenarios instead. A fake
// #!/bin/sh script standing in for the real target behaves identically
// whether exec'd directly or through the trampoline, which is exactly what
// lets these scenarios run on every platform: what they can prove is that
// the right binary, with the right argv, is what the trampoline actually
// reaches — not what a real RLIMIT_AS ceiling does to it.
//
// Package media, not media_test: the checks and runTrampolineSelfCheck are
// unexported. New's and NewThumbnailer's own construction-time behaviour —
// refusing to build when the ceiling is too tight — is asserted from outside
// the package by memorylimit_test.go's TestIntegrationMemoryLimitRefusesCleanly
// and TestIntegrationExtractMemoryLimitRefusesCleanly, against real ffprobe
// and ffmpeg, linux-only.
//
// Scenarios:
//  1. runTrampolineSelfCheck actually execs self, not binary directly —
//     checks: a self that does not exist fails the check even when binary
//     itself would accept it cleanly, which only happens if self is what
//     gets exec'd
//  2. runTrampolineSelfCheck reaches binary through Dispatch with args
//     intact — checks: the fake's own recorded argv against args unmodified,
//     proving the sentinel, limit and cap Dispatch strips off do not leak into
//     what the real target sees
//  3. runTrampolineSelfCheck accepts a binary that exits cleanly through the
//     trampoline — checks: the returned error is nil
//  4. runTrampolineSelfCheck rejects a binary that exits non-zero — checks:
//     the error unwraps to rejectedErr and its message carries the binary's
//     own diagnostic
//  5. runTrampolineSelfCheck rejects a binary that never answers — checks:
//     the error unwraps to rejectedErr and to context.DeadlineExceeded, and
//     its text is exactly "<rejectedErr>: <binary> did not answer a
//     memory-ceiling self-test run within <selfCheckTimeout>: context deadline
//     exceeded" (pinned byte for byte ahead of issue #1090)
//  6. verifyProbeMemoryCeiling, verifyExtractMemoryCeiling and
//     verifyConvertMemoryCeiling run their respective argv unmodified —
//     checks: the recorded argv against probeArgvSelfCheckArgs() for probe
//     and extractArgvSelfCheckArgs() for extract and convert, the same argv
//     verifyProbeArgv/verifyExtractArgv already run directly, so a failure
//     that appears only through the trampoline can be read as the ceiling
//     and nothing else
//  7. this machine's real ffprobe and ffmpeg both pass their memory-ceiling
//     self-check under a generous limit — checks: the error returned by
//     each against the binary found on PATH, skipped when either is absent
//  8. resolveTrampolineSelf returns one trampoline value — checks: the zero
//     trampoline{} for a zero limit; for a nonzero limit, tr.self non-empty
//     and existing per os.Stat, and tr.limit equal to the limit passed in
//  9. a disabled trampoline is rejected before anything runs —
//     runTrampolineSelfCheck given trampoline{} or a resolved self with a zero
//     limit, and each of verifyProbeMemoryCeiling, verifyExtractMemoryCeiling
//     and verifyConvertMemoryCeiling given trampoline{} — checks: the error is
//     non-nil and unwraps to the check's own sentinel, and the fake binary's
//     argv file does not exist, so binary was never exec'd directly in the
//     trampoline's place (#836)
//
// Out of scope:
//   - Real RLIMIT_AS enforcement — memorylimit_test.go's linux-gated
//     scenarios own that, against real ffprobe/ffmpeg.
//   - verifyProbeArgv, verifyExtractArgv, verifyProbeDescriptor and
//     verifyExtractDescriptor — the other two selfcheck.go halves, already
//     covered by TestNewArgvSelfCheck, TestNewThumbnailerArgvSelfCheck and
//     selfcheck_test.go respectively.
package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// resolveTrampolineForTest resolves an armed trampoline through this test
// binary's own executable, the exact code path New/NewThumbnailer use — see
// resolveTrampolineSelf's own comment — and returns it whole, self and limit
// together, as the checks under test take it. limitBytes is the ceiling it
// carries: the scenarios in this file assert what the trampoline reaches and
// with what argv, never what a real RLIMIT_AS ceiling does to it, so any
// nonzero value serves them except scenario 7's deliberately generous one.
func resolveTrampolineForTest(t *testing.T, limitBytes uint64) trampoline {
	t.Helper()

	tr := resolveTrampolineSelf(limitBytes, discardLogger(), "test")
	if tr.self == "" || tr.limit == 0 {
		t.Fatal("resolveTrampolineSelf returned a disabled trampoline — this test binary's own " +
			"executable could not be resolved, so nothing below can exec through it")
	}
	return tr
}

// testCeiling is the ceiling scenarios 1 to 6 arm their trampoline with. Its
// value carries no meaning — see resolveTrampolineForTest — beyond being
// nonzero, which is what turns the trampoline on at all.
const testCeiling = 64 << 20

func TestResolveTrampolineSelf(t *testing.T) {
	// Attributes checked: scenario 8. The returned trampoline as a whole for a
	// zero limit; for a nonzero one, tr.self non-empty and naming a file
	// os.Stat finds, and tr.limit equal to the limit passed in — the two
	// fields one value carries, so a limit can never travel without the self
	// it applies through.
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// limitBytes is the ceiling passed to resolveTrampolineSelf.
		limitBytes uint64
		// wantDisabled is whether the zero trampoline must come back.
		wantDisabled bool
	}{
		{name: "a zero limit resolves nothing and returns the zero trampoline", limitBytes: 0, wantDisabled: true},
		{name: "a nonzero limit arms the trampoline with this executable", limitBytes: 64 << 20},
		{name: "a one-byte limit is carried through unchanged", limitBytes: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tr := resolveTrampolineSelf(tc.limitBytes, discardLogger(), "test")
			if tc.wantDisabled {
				if tr != (trampoline{}) {
					t.Errorf("resolveTrampolineSelf(%d) = %+v, want the zero trampoline: no ceiling "+
						"was asked for, so nothing may be resolved", tc.limitBytes, tr)
				}
				return
			}
			if tr.self == "" {
				t.Errorf("resolveTrampolineSelf(%d).self is empty, want this test binary's own "+
					"executable", tc.limitBytes)
			} else if _, err := os.Stat(tr.self); err != nil {
				t.Errorf("resolveTrampolineSelf(%d).self = %q, which os.Stat reports as %v — the "+
					"trampoline execs this path on every run under a limit", tc.limitBytes, tr.self, err)
			}
			if tr.limit != tc.limitBytes {
				t.Errorf("resolveTrampolineSelf(%d).limit = %d, want the limit passed in", tc.limitBytes, tr.limit)
			}
		})
	}
}

func TestRunTrampolineSelfCheckGoesThroughSelf(t *testing.T) {
	// Attributes checked: scenario 1. A self that does not exist must fail
	// the check even though binary itself accepts any argv cleanly — the
	// only way that happens is if self, not binary, is what runTrampolineSelfCheck
	// actually execs.
	t.Parallel()

	binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
	missingSelf := binary + "-does-not-exist"

	tr := trampoline{self: missingSelf, limit: testCeiling}
	err := runTrampolineSelfCheck(t.Context(), tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
	if err == nil {
		t.Fatal("runTrampolineSelfCheck() = nil, want an error: self does not exist, so the run " +
			"could not have gone through it — a nil error here would mean binary was exec'd directly")
	}
	if !errors.Is(err, ErrProbeMemoryCeilingUnusable) {
		t.Errorf("runTrampolineSelfCheck() = %v, want it to unwrap to ErrProbeMemoryCeilingUnusable", err)
	}
}

func TestRunTrampolineSelfCheckReachesBinaryWithArgsIntact(t *testing.T) {
	// Attributes checked: scenario 2. The fake's own recorded argv, compared
	// element by element against the args this call was given — proof
	// Dispatch's sentinel, encoded limit and process cap are stripped off before the real
	// target ever sees them, and nothing else is added or dropped along the
	// way.
	t.Parallel()

	tr := resolveTrampolineForTest(t, testCeiling)
	binary, argvPath := exitingBinary(t, "ffprobe", "", "", 0)
	args := probeArgvSelfCheckArgs()

	if err := runTrampolineSelfCheck(t.Context(), tr, binary, args, ErrProbeMemoryCeilingUnusable, discardLogger(), nil); err != nil {
		t.Fatalf("runTrampolineSelfCheck() = %v, want nil: the fake exits 0 for any argv", err)
	}

	got := recordedSelfCheckArgv(t, argvPath)
	if !slices.Equal(got, args) {
		t.Errorf("the fake recorded argv %v, want exactly %v: the trampoline round trip must leave "+
			"the real target's own argv untouched", got, args)
	}
}

func TestRunTrampolineSelfCheckAcceptsAHealthyRun(t *testing.T) {
	// Attributes checked: scenario 3. A binary that exits cleanly through the
	// trampoline passes, the accept half of the same gate scenario 4 below
	// checks the reject half of.
	t.Parallel()

	tr := resolveTrampolineForTest(t, testCeiling)
	binary, _ := exitingBinary(t, "ffprobe", "", "", 0)

	if err := runTrampolineSelfCheck(t.Context(), tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil); err != nil {
		t.Errorf("runTrampolineSelfCheck() = %v, want nil", err)
	}
}

func TestRunTrampolineSelfCheckRejectsAFailedRun(t *testing.T) {
	// Attributes checked: scenario 4. Standing in for a real ffprobe/ffmpeg
	// that cannot even start once memlimit's RLIMIT_AS ceiling is applied —
	// this fake fails identically whether trampolined or not, which is
	// exactly why the plumbing, not real enforcement, is what this file can
	// prove.
	t.Parallel()

	tr := resolveTrampolineForTest(t, testCeiling)
	binary, _ := exitingBinary(t, "ffprobe", "", "error while loading shared libraries: libavcodec.so", 1)

	err := runTrampolineSelfCheck(t.Context(), tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
	if !errors.Is(err, ErrProbeMemoryCeilingUnusable) {
		t.Fatalf("runTrampolineSelfCheck() = %v, want it to unwrap to ErrProbeMemoryCeilingUnusable", err)
	}
	if !strings.Contains(err.Error(), "error while loading shared libraries") {
		t.Errorf("runTrampolineSelfCheck() = %v, want the message to carry the binary's own diagnostic", err)
	}
}

func TestRunTrampolineSelfCheckRejectsATimeout(t *testing.T) {
	// Attributes checked: scenario 5, on the same 50ms-deadline pattern
	// selfcheck_test.go's own timeout scenarios use. errors.Is against
	// rejectedErr and context.DeadlineExceeded, and err.Error() byte for byte:
	// the sentinel, the binary's path, the "did not answer a memory-ceiling
	// self-test run within" wording, selfCheckTimeout (not the caller's
	// shorter deadline that fired) and the deadline error — the text issue
	// #1090's shared helper must leave unchanged.
	t.Parallel()

	tr := resolveTrampolineForTest(t, testCeiling)
	binary := unresponsiveBinary(t, "ffprobe")

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	err := runTrampolineSelfCheck(ctx, tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
	if !errors.Is(err, ErrProbeMemoryCeilingUnusable) {
		t.Errorf("runTrampolineSelfCheck() = %v, want it to unwrap to ErrProbeMemoryCeilingUnusable", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("runTrampolineSelfCheck() = %v, want it to unwrap to context.DeadlineExceeded", err)
	}
	if err == nil {
		return
	}
	want := fmt.Sprintf("%v: %s did not answer a memory-ceiling self-test run within %s: %v",
		ErrProbeMemoryCeilingUnusable, binary, selfCheckTimeout, context.DeadlineExceeded)
	if got := err.Error(); got != want {
		t.Errorf("runTrampolineSelfCheck() message = %q, want exactly %q: issue #1090's shared "+
			"helper must keep it byte-identical", got, want)
	}
}

func TestVerifyMemoryCeilingRunsTheArgvSelfCheckArgsUnmodified(t *testing.T) {
	// Attributes checked: scenario 6. verifyProbeMemoryCeiling,
	// verifyExtractMemoryCeiling and verifyConvertMemoryCeiling must run the
	// identical argv verifyProbeArgv/verifyExtractArgv already proved
	// acceptable directly — the convert check reuses the extract argv —
	// anything else would mean a failure through the trampoline could be the
	// argv rather than the ceiling, defeating the whole point of #329.
	t.Parallel()

	t.Run("probe", func(t *testing.T) {
		t.Parallel()

		tr := resolveTrampolineForTest(t, testCeiling)
		binary, argvPath := exitingBinary(t, "ffprobe", "", "", 0)

		if err := verifyProbeMemoryCeiling(t.Context(), tr, binary, discardLogger(), nil); err != nil {
			t.Fatalf("verifyProbeMemoryCeiling() = %v, want nil: the fake exits 0 for any argv", err)
		}
		got := recordedSelfCheckArgv(t, argvPath)
		if want := probeArgvSelfCheckArgs(); !slices.Equal(got, want) {
			t.Errorf("verifyProbeMemoryCeiling ran with argv %v, want exactly probeArgvSelfCheckArgs() %v", got, want)
		}
	})

	t.Run("extract", func(t *testing.T) {
		t.Parallel()

		tr := resolveTrampolineForTest(t, testCeiling)
		binary, argvPath := exitingBinary(t, "ffmpeg", "", "", 0)

		if err := verifyExtractMemoryCeiling(t.Context(), tr, binary, discardLogger(), nil); err != nil {
			t.Fatalf("verifyExtractMemoryCeiling() = %v, want nil: the fake exits 0 for any argv", err)
		}
		got := recordedSelfCheckArgv(t, argvPath)
		if want := extractArgvSelfCheckArgs(); !slices.Equal(got, want) {
			t.Errorf("verifyExtractMemoryCeiling ran with argv %v, want exactly extractArgvSelfCheckArgs() %v", got, want)
		}
	})

	t.Run("convert", func(t *testing.T) {
		t.Parallel()

		tr := resolveTrampolineForTest(t, testCeiling)
		binary, argvPath := exitingBinary(t, "ffmpeg", "", "", 0)

		if err := verifyConvertMemoryCeiling(t.Context(), tr, binary, discardLogger(), nil); err != nil {
			t.Fatalf("verifyConvertMemoryCeiling() = %v, want nil: the fake exits 0 for any argv", err)
		}
		got := recordedSelfCheckArgv(t, argvPath)
		if want := extractArgvSelfCheckArgs(); !slices.Equal(got, want) {
			t.Errorf("verifyConvertMemoryCeiling ran with argv %v, want exactly extractArgvSelfCheckArgs() %v", got, want)
		}
	})
}

func TestMemoryCeilingSelfCheckAcceptsRealBinaries(t *testing.T) {
	// Attributes checked: scenario 7 — the machine's own real ffprobe and
	// ffmpeg, found on PATH, both pass their memory-ceiling self-check under
	// a limit generous enough that no real build should ever fail it. This is
	// the scenario that would go red if the check ever became the boot
	// failure #329 exists to prevent on an ordinary, healthy deployment.
	t.Parallel()

	// Generous rather than realistic: darwin, where this suite mostly runs,
	// does not enforce RLIMIT_AS at all (see internal/memlimit's package
	// comment), so this proves the plumbing accepts a real binary rather
	// than proving any particular ceiling is survivable — memorylimit_test.go's
	// linux-gated scenarios own that.
	const generous = 512 << 20

	t.Run("ffprobe", func(t *testing.T) {
		t.Parallel()

		binary := requireRealBinary(t, "ffprobe")
		tr := resolveTrampolineForTest(t, generous)
		if err := verifyProbeMemoryCeiling(t.Context(), tr, binary, discardLogger(), nil); err != nil {
			t.Errorf("verifyProbeMemoryCeiling() = %v, want nil against this machine's real ffprobe", err)
		}
	})

	t.Run("ffmpeg", func(t *testing.T) {
		t.Parallel()

		binary := requireRealBinary(t, "ffmpeg")
		tr := resolveTrampolineForTest(t, generous)
		if err := verifyExtractMemoryCeiling(t.Context(), tr, binary, discardLogger(), nil); err != nil {
			t.Errorf("verifyExtractMemoryCeiling() = %v, want nil against this machine's real ffmpeg", err)
		}
	})
}

func TestMemoryCeilingSelfCheckRejectsADisabledTrampoline(t *testing.T) {
	// Attributes checked: scenario 9. The returned error — non-nil and
	// unwrapping to the check's own sentinel — and whether the fake binary's
	// argv file exists at all. A zero limit makes wrap exec binary directly,
	// so a check that ran anyway would pass without ever crossing the
	// trampoline it exists to prove; refusing up front, before any exec, is
	// the only answer that cannot be mistaken for a ceiling that held (#836).
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// tr builds the trampoline handed to the check; a func so the
		// resolved-self case can resolve inside its own subtest.
		tr func(t *testing.T) trampoline
		// check is the call under test, given tr and the fake binary.
		check func(ctx context.Context, tr trampoline, binary string) error
		// wantErr is the sentinel the returned error must unwrap to.
		wantErr error
	}{
		{
			name: "runTrampolineSelfCheck rejects the zero trampoline",
			tr:   func(*testing.T) trampoline { return trampoline{} },
			check: func(ctx context.Context, tr trampoline, binary string) error {
				return runTrampolineSelfCheck(ctx, tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
			},
			wantErr: ErrProbeMemoryCeilingUnusable,
		},
		{
			name: "runTrampolineSelfCheck rejects a resolved self with a zero limit",
			tr: func(t *testing.T) trampoline {
				return trampoline{self: resolveTrampolineForTest(t, testCeiling).self, limit: 0}
			},
			check: func(ctx context.Context, tr trampoline, binary string) error {
				return runTrampolineSelfCheck(ctx, tr, binary, probeArgvSelfCheckArgs(), ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
			},
			wantErr: ErrProbeMemoryCeilingUnusable,
		},
		{
			name: "verifyProbeMemoryCeiling rejects the zero trampoline",
			tr:   func(*testing.T) trampoline { return trampoline{} },
			check: func(ctx context.Context, tr trampoline, binary string) error {
				return verifyProbeMemoryCeiling(ctx, tr, binary, discardLogger(), nil)
			},
			wantErr: ErrProbeMemoryCeilingUnusable,
		},
		{
			name: "verifyExtractMemoryCeiling rejects the zero trampoline",
			tr:   func(*testing.T) trampoline { return trampoline{} },
			check: func(ctx context.Context, tr trampoline, binary string) error {
				return verifyExtractMemoryCeiling(ctx, tr, binary, discardLogger(), nil)
			},
			wantErr: ErrExtractMemoryCeilingUnusable,
		},
		{
			name: "verifyConvertMemoryCeiling rejects the zero trampoline",
			tr:   func(*testing.T) trampoline { return trampoline{} },
			check: func(ctx context.Context, tr trampoline, binary string) error {
				return verifyConvertMemoryCeiling(ctx, tr, binary, discardLogger(), nil)
			},
			wantErr: ErrConvertMemoryCeilingUnusable,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// A fake that exits 0 for any argv: were binary exec'd directly,
			// the check would pass and the argv file would exist.
			binary, argvPath := exitingBinary(t, "ffmpeg", "", "", 0)

			err := tc.check(t.Context(), tc.tr(t), binary)
			if err == nil {
				t.Error("check() = nil, want an error: a disabled trampoline proves nothing about the ceiling")
			} else if !errors.Is(err, tc.wantErr) {
				t.Errorf("check() = %v, want it to unwrap to %v", err, tc.wantErr)
			}
			if _, statErr := os.Stat(argvPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("the fake binary recorded a run (os.Stat(argv file) = %v, want not-exist): "+
					"a disabled trampoline must be refused before binary is ever exec'd", statErr)
			}
		})
	}
}
