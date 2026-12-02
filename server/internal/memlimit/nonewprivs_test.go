// Tests that a child started through the trampoline runs with no_new_privs
// set (#959).
//
// Package memlimit_test, so the child is this test binary re-invoked through
// memlimit_test.go's TestMain, the same seam cmd/mediaserver's main gives the
// real trampoline. The child execs cat on its own /proc/self/status: after the
// exec, cat is the process the bit has to be on, so it reads the kernel's own
// answer for the target rather than for the trampoline.
//
// Scenarios:
//  1. a trampolined child shows "NoNewPrivs:\t1" in /proc/self/status —
//     checks: that exactly one NoNewPrivs line is printed and that its value is
//  1. Linux only: the flag and /proc are linux's, and Dispatch sets it only
//     there; the test skips elsewhere.
//
// Out of scope:
//   - A child started without the trampoline (MemoryLimit 0, a non-linux host,
//     a degraded trampoline). It does not get the bit, by decision on #959; the
//     package comment records the gap.
package memlimit_test

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// TestDispatchSetsNoNewPrivs covers scenario 1.
func TestDispatchSetsNoNewPrivs(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: no_new_privs and /proc/self/status are linux's")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	// As in TestDispatchReachesRealTarget, the ceiling only has to admit cat.
	argv := memlimit.Args(64<<20, 0, cat, []string{"/proc/self/status"})
	out, err := exec.CommandContext(ctx, self, argv...).Output()
	if err != nil {
		t.Fatalf("subprocess = %v", err)
	}

	var values []string
	for line := range strings.Lines(string(out)) {
		if value, ok := strings.CutPrefix(line, "NoNewPrivs:"); ok {
			values = append(values, strings.TrimSpace(value))
		}
	}
	if len(values) != 1 {
		t.Fatalf("/proc/self/status has %d NoNewPrivs lines, want 1:\n%s", len(values), out)
	}
	if values[0] != "1" {
		t.Errorf("NoNewPrivs = %s, want 1: a trampolined child must not gain privileges through "+
			"a setuid, setgid or file-capability binary (#959)", values[0])
	}
}
