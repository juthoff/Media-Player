// Tests for Probe's reading of a trampoline failure on the question #1257
// raised: when the trampoline refused to exec ffprobe because its uid's task
// budget was already spent (memlimit's exit 72, #1249), the error Probe returns
// has to say so rather than read exactly like a ceiling that could not be
// applied (70) or an ffprobe that could not be started (71), or an operator
// cannot tell the three apart. thumbnail_internal_test.go asks the same of
// ffmpegExit; this file asks it of Prober.output, end to end through Probe.
//
// Package media, not media_test: the Prober a deployment probes with carries
// childProcessCap only when it was built with a RunAs (armTrampolineSelf), and
// a child under a Credential cannot even fork off root (uidleasecallers_test.go
// says why). So each scenario builds its Prober through NewForTest with a
// MemoryLimit and then sets the trampoline the way New would have under a
// RunAs: self replaced by a stand-in, as SetTrampolineSelfForTest does, and
// nproc set to the row's cap. The stand-in is selfcheck_test.go's
// exitingBinary, a #!/bin/sh fake that exits with the chosen status without
// starting anything, which is what memlimit.Dispatch does on each of its own
// failures. No real ffprobe is needed, and the scenarios run wherever
// selfcheck_test.go's fakes do.
//
// Scenarios (TestProbeNamesTheTrampolineFailure):
//  1. a trampoline armed with childProcessCap whose run exits 72 is reported as
//     an exhausted process budget that still unwraps to
//     ErrProbeMemoryLimitFailed (#1257) — checks: errors.Is(err,
//     ErrProbeMemoryLimitFailed), err != ErrProbeMemoryLimitFailed, that
//     err.Error() contains "process budget" and childProcessCap in decimal
//     (1024), and that errors.As finds no *ProbeError in it
//  2. the same trampoline whose run exits 71, an ffprobe that could not be
//     exec'd, is still exactly ErrProbeMemoryLimitFailed, as before #1257 —
//     checks: err == ErrProbeMemoryLimitFailed, so no budget is named
//  3. a trampoline armed without a process cap, as New builds it with no
//     RunAs, whose run exits 72 is the bare sentinel too: Dispatch checks no
//     budget without a cap, so the 72 cannot be the spent budget's — checks:
//     err == ErrProbeMemoryLimitFailed
//
// Out of scope:
//   - Which codes are the trampoline's own at all, and the wording for a cap
//     other than childProcessCap: trampoline.failed and trampoline.failure, in
//     trampoline_internal_test.go.
//   - A trampoline that cannot reach a real ffprobe at all, through the real
//     Dispatch: memorylimit_test.go's
//     TestMemoryLimitFailedTrampolineYieldsErrProbeMemoryLimitFailed.
//   - Dispatch really exiting 72 for a uid holding most of its cap:
//     internal/memlimit's taskbudget_internal_test.go stages that.
package media

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestProbeNamesTheTrampolineFailure covers scenarios 1 to 3 in the file
// header.
func TestProbeNamesTheTrampolineFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the process cap the Prober's trampoline carries:
		// childProcessCap as New sets it under a RunAs, 0 as it leaves it
		// without one.
		nproc uint64
		// exit is the status the stand-in trampoline exits with.
		exit int
		// check asserts on what Probe returned.
		check func(t *testing.T, err error)
	}{
		{
			name:  "a spent task budget names the process budget and keeps the sentinel",
			nproc: childProcessCap,
			exit:  72,
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, ErrProbeMemoryLimitFailed) {
					t.Fatalf("Probe() = %v, want it to unwrap to ErrProbeMemoryLimitFailed: "+
						"internal/scanner stops the root on that sentinel, a machine fault "+
						"rather than this file's", err)
				}
				if err == ErrProbeMemoryLimitFailed {
					t.Errorf("Probe() is the bare ErrProbeMemoryLimitFailed, want it wrapped with " +
						"the exhausted process budget (#1257)")
				}
				if !strings.Contains(err.Error(), "process budget") {
					t.Errorf("Probe() = %q, want it to name the exhausted process budget, so an "+
						"operator can tell leftover tasks of the child uid from a deployment fault", err)
				}
				if wantCap := strconv.FormatUint(childProcessCap, 10); !strings.Contains(err.Error(), wantCap) {
					t.Errorf("Probe() = %q, want it to name the cap %s the budget was spent against", err, wantCap)
				}
				var probeErr *ProbeError
				if errors.As(err, &probeErr) {
					t.Errorf("Probe() = %v, want no *ProbeError in it: ffprobe never ran, so the "+
						"file was not refused and its row must not be dropped", err)
				}
			},
		},
		{
			name:  "an ffprobe the trampoline could not exec is still the bare sentinel",
			nproc: childProcessCap,
			exit:  71,
			check: func(t *testing.T, err error) {
				t.Helper()
				// Identity, not errors.Is: only the spent budget gains a wrapper.
				if err != ErrProbeMemoryLimitFailed {
					t.Errorf("Probe() = %v, want exactly ErrProbeMemoryLimitFailed, unwrapped: "+
						"exit 71 is not a spent process budget", err)
				}
			},
		},
		{
			name:  "a 72 under a trampoline with no process cap is the bare sentinel",
			nproc: 0,
			exit:  72,
			check: func(t *testing.T, err error) {
				t.Helper()
				if err != ErrProbeMemoryLimitFailed {
					t.Errorf("Probe() = %v, want exactly ErrProbeMemoryLimitFailed, unwrapped: "+
						"Dispatch checks no budget without a cap, so the 72 is not the budget's", err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whatever tc.check names, on the error Probe
			// returns when its trampoline exits tc.exit.
			t.Parallel()

			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "Das Boot.mkv"), []byte("not media"), 0o644); err != nil {
				t.Fatalf("writing the fixture: %v", err)
			}
			// ffprobe itself is never reached: the stand-in trampoline exits
			// before exec'ing anything. It only has to resolve for New.
			binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
			self, _ := exitingBinary(t, "trampoline", "", "", tc.exit)
			prober, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), MemoryLimit: 64 << 20})
			if err != nil {
				t.Fatalf("NewForTest() = %v, want a Prober", err)
			}
			if !prober.trampoline.armed() {
				t.Fatalf("NewForTest() trampoline = %+v, want it armed by MemoryLimit: an unarmed "+
					"one execs ffprobe directly and this scenario proves nothing", prober.trampoline)
			}
			prober.SetTrampolineSelfForTest(self)
			prober.trampoline.nproc = tc.nproc

			_, err = prober.Probe(t.Context(), root, "Das Boot.mkv")

			tc.check(t, err)
		})
	}
}
