// Tests that a race-instrumented build leaves RLIMIT_AS alone and every other
// build applies it (#17).
//
// Under `go test -race` the trampoline is this race-instrumented test binary,
// and once Dispatch lowers RLIMIT_AS the race runtime sometimes fails an
// allocation of its own before execve, dying with "fatal error: runtime:
// cannot allocate memory" (about one run in 150 on linux; the exact
// allocation is not pinned down, see the package comment).
// memlimit.RaceBuild says which kind of build this is, and Dispatch skips only
// the RLIMIT_AS step when it is true.
//
// Package memlimit_test, so the child is this test binary re-invoked through
// memlimit_test.go's TestMain, as nproc_test.go does. The child execs cat on
// its own /proc/self/limits, so what is read is the kernel's answer for the
// target after the exec, not the trampoline's.
//
// Scenarios:
//
//  24. one Dispatch hop with a 64 MiB ceiling and an RLIMIT_NPROC cap of 0
//     applies the ceiling exactly when memlimit.RaceBuild is false — checks:
//     the child exits 0 and its /proc/self/limits has exactly one Max address
//     space line whose soft value is 67108864 in a build without -race, and
//     equal to this test process's own soft Max address space value in a
//     -race build, where the ceiling must be left untouched. Linux only: the
//     ceiling and /proc/self/limits are linux's; the test skips elsewhere.
//     Each build checks only its own half, so `make test` and `make
//     test-race` together cover both
//
// Out of scope:
//   - The rest of Dispatch in a -race build (task budget, RLIMIT_NPROC cap,
//     no_new_privs, the environment): unchanged by RaceBuild, and already
//     pinned by scenarios 10, 11, 21, 23 and nonewprivs_test.go, which run
//     under `make test-race` too.
//   - The hard Max address space value: setClampedLimit lowers soft and hard
//     together, and the soft value alone distinguishes applied from skipped.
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

// raceBuildCeiling is the RLIMIT_AS ceiling scenario 24 hands Args: 64 MiB,
// enough for cat and, as the literal 67108864 below, what a build without
// -race must show as the child's soft Max address space value.
const raceBuildCeiling = 64 << 20

// maxAddressSpaceSoft returns the soft value of the one "Max address space"
// line in a /proc/<pid>/limits body, "unlimited" read as math.MaxUint64 by
// parseLimit. It fails t unless there is exactly one such line and its soft
// value parses.
func maxAddressSpaceSoft(t *testing.T, limits []byte) uint64 {
	t.Helper()

	var lines []string
	for line := range strings.Lines(string(limits)) {
		if strings.HasPrefix(line, "Max address space") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("limits has %d Max address space lines, want 1:\n%s", len(lines), limits)
	}
	// "Max address space  <soft>  <hard>  bytes": the label is three words.
	fields := strings.Fields(lines[0])
	if len(fields) < 5 {
		t.Fatalf("Max address space line %q has %d fields, want at least 5", lines[0], len(fields))
	}
	return parseLimit(t, fields[3])
}

// TestDispatchAppliesAddressSpaceCeilingUnlessRaceBuild covers scenario 24.
func TestDispatchAppliesAddressSpaceCeilingUnlessRaceBuild(t *testing.T) {
	// Attributes checked: the child's exit status and the soft value of its
	// Max address space line.
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: RLIMIT_AS is read back from /proc/self/limits, which is linux's")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("skipping: no cat on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	own, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatalf("reading this process's /proc/self/limits: %v", err)
	}
	ownSoft := maxAddressSpaceSoft(t, own)

	// want is what this build must show: the ceiling itself without -race,
	// this process's own soft value, untouched, with it. The literal rather
	// than raceBuildCeiling, so the expectation does not move with the input.
	want, why := uint64(67108864), "a build without -race must apply the 64 MiB ceiling"
	if memlimit.RaceBuild {
		want, why = ownSoft, "a -race build must leave RLIMIT_AS as it inherited it, since the race "+
			"runtime cannot start under a media child's ceiling (#17)"
	}

	ctx, cancel := context.WithTimeout(t.Context(), subprocessTimeout)
	defer cancel()
	// An RLIMIT_NPROC cap of 0 leaves that limit and its task budget alone, so
	// the only limit this hop can change is the one under test.
	argv := memlimit.Args(raceBuildCeiling, 0, cat, []string{"/proc/self/limits"})
	out, err := exec.CommandContext(ctx, self, argv...).Output()
	if err != nil {
		t.Fatalf("subprocess = %v, want exit 0 (memlimit.RaceBuild = %t):\n%s", err, memlimit.RaceBuild, out)
	}

	if got := maxAddressSpaceSoft(t, out); got != want {
		t.Errorf("child's soft Max address space = %d, want %d (memlimit.RaceBuild = %t, this process: %d) "+
			"— %s:\n%s", got, want, memlimit.RaceBuild, ownSoft, why, out)
	}
}
