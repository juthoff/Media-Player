// Tests for ffmpegExit, the one function that reads a failed runFFmpeg's exit
// status for Extract and ConvertTrack, on the question #1257 raised: when the
// trampoline refused to exec ffmpeg because its uid's task budget was already
// spent (memlimit's exit 72, #1249), the error has to say so rather than read
// exactly like a ceiling that could not be applied (70) or an ffmpeg that could
// not be started (71), or an operator cannot tell the three apart.
//
// Package media, not media_test: ffmpegExit and trampoline are unexported, and
// no exported path can make memlimit.Dispatch exit 72 on demand — that needs a
// uid already holding most of its cap, which taskbudget_internal_test.go stages
// in memlimit itself.
//
// ffmpegExit reads its error with errors.As into an *exec.ExitError, so each
// scenario hands it a real one: selfcheck_test.go's exitingBinary, a #!/bin/sh
// fake that exits with the chosen status, run once. The exit status is all
// ffmpegExit reads, so nothing else about the child matters here.
//
// Scenarios:
//  1. an armed trampoline whose child exited 72 is reported as an exhausted
//     process budget that still unwraps to ErrExtractMemoryLimitFailed (#1257)
//     — checks: errors.Is(err, ErrExtractMemoryLimitFailed), that err.Error()
//     contains "process budget" and the cap, childProcessCap in decimal, and
//     that errors.As finds no *ExtractError in it
//  2. an armed trampoline whose child exited 70 is still exactly
//     ErrExtractMemoryLimitFailed, as before #1257 — checks: err ==
//     ErrExtractMemoryLimitFailed
//  3. an unarmed trampoline's 72 is ffmpeg's own refusal, since no trampoline
//     ran to produce it — checks: errors.As finds an *ExtractError with
//     ExitCode 72, and errors.Is(err, ErrExtractMemoryLimitFailed) is false
//
// Out of scope:
//   - A signal, a child that never started and an ordinary refusal through
//     Extract itself: thumbnail_test.go's TestExtractInterrupted,
//     TestExtractStartFailure and TestExtractRejectedFile cover them.
//   - Which codes are the trampoline's own at all: trampoline.failed and
//     trampoline.failure, in trampoline_internal_test.go.
package media

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// TestFFmpegExitNamesTheTrampolineFailure covers scenarios 1 to 3 in the file
// header.
func TestFFmpegExitNamesTheTrampolineFailure(t *testing.T) {
	t.Parallel()

	// armed is a trampoline as armTrampolineSelf returns it for a child run
	// under a configured identity: a limit and childProcessCap. ffmpegExit
	// never execs self, so a stand-in path is enough.
	armed := trampoline{self: "/proc/self/exe", limit: 1, nproc: childProcessCap}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// tr is the trampoline ffmpegExit reads the exit status against.
		tr trampoline
		// exit is the status the fake child exits with.
		exit int
		// check asserts on what ffmpegExit returned.
		check func(t *testing.T, err error)
	}{
		{
			name: "an armed trampoline's spent task budget names the process budget and keeps the sentinel",
			tr:   armed,
			exit: 72,
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, ErrExtractMemoryLimitFailed) {
					t.Fatalf("ffmpegExit() = %v, want it to unwrap to ErrExtractMemoryLimitFailed: "+
						"the scanner's handling of a trampoline failure keys on that sentinel", err)
				}
				if !strings.Contains(err.Error(), "process budget") {
					t.Errorf("ffmpegExit() = %q, want it to name the exhausted process budget, "+
						"so an operator can tell it from a ceiling that could not be applied", err)
				}
				if wantCap := strconv.FormatUint(childProcessCap, 10); !strings.Contains(err.Error(), wantCap) {
					t.Errorf("ffmpegExit() = %q, want it to name the cap %s the budget was spent against", err, wantCap)
				}
				var extractErr *ExtractError
				if errors.As(err, &extractErr) {
					t.Errorf("ffmpegExit() = %v, want no *ExtractError in it: ffmpeg never ran, "+
						"so the file was not refused", err)
				}
			},
		},
		{
			name: "an armed trampoline's refused ceiling is still the bare sentinel",
			tr:   armed,
			exit: 70,
			check: func(t *testing.T, err error) {
				t.Helper()
				// Identity, not errors.Is: only the budget case gains a wrapper.
				if err != ErrExtractMemoryLimitFailed {
					t.Errorf("ffmpegExit() = %v, want exactly ErrExtractMemoryLimitFailed, unwrapped", err)
				}
			},
		},
		{
			name: "an unarmed trampoline's 72 is ffmpeg's own refusal",
			tr:   trampoline{},
			exit: 72,
			check: func(t *testing.T, err error) {
				t.Helper()
				var extractErr *ExtractError
				if !errors.As(err, &extractErr) {
					t.Fatalf("ffmpegExit() = %v, want an *ExtractError: no trampoline ran, "+
						"so every exit status is ffmpeg's own", err)
				}
				if extractErr.ExitCode != 72 {
					t.Errorf("ffmpegExit() ExitCode = %d, want 72", extractErr.ExitCode)
				}
				if errors.Is(err, ErrExtractMemoryLimitFailed) {
					t.Errorf("ffmpegExit() = %v, want it not to unwrap to ErrExtractMemoryLimitFailed "+
						"with no trampoline armed", err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whatever tc.check names, on the error
			// ffmpegExit returns for a real *exec.ExitError with tc.exit.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", tc.exit)
			runErr := exec.CommandContext(t.Context(), binary).Run()
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != tc.exit {
				t.Fatalf("running the fake = %v, want an *exec.ExitError with code %d", runErr, tc.exit)
			}

			tc.check(t, ffmpegExit(runErr, tc.tr))
		})
	}
}
