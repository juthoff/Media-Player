//go:build linux

// Tests that a media child started under a pool uid through the trampoline runs
// with RLIMIT_NPROC capped at childProcessCap, soft and hard alike (#1237).
//
// The child sets the cap on itself, inside memlimit.Dispatch, because prlimit
// from the server fails with EPERM once the child runs as another uid. So the
// one proof that counts is a real child under a real pool uid: childCmd with a
// Credential, a trampoline carrying the cap, and the target reading its own
// /proc/self/limits after the exec.
//
// Package media, not media_test: trampoline, childCmd, childProcessCap and the
// linux test helpers in killuid_linux_test.go (requireRootOnLinuxForKillUID,
// lookPathOrSkip, killFakeDir) are unexported.
//
// Root only, since only root starts a child under another uid; CI's test job
// runs unprivileged, so this runs on a root linux host or container. The
// unprivileged half of the mechanism, the cap reaching a trampolined child at
// all, is memlimit's nproc_test.go. Not parallel, like every other root-only
// test here.
//
// The trampoline re-execs a copy of this test binary, not the binary itself:
// go test builds into a 0700 directory a pool uid cannot search
// (integration_test.go records the same obstacle), so the copy sits in a
// directory everyone can enter. The copy answers the sentinel through this
// package's own TestMain, which calls memlimit.Dispatch first (media_test.go).
//
// Scenarios:
//  1. a trampolined cat run through childCmd as uid childProcessCapUID, with a
//     512 MiB limit and childProcessCap as the trampoline's nproc — checks: the
//     run succeeds, its /proc/self/limits has exactly one Max processes line,
//     and its soft and hard values are each childProcessCap (1024), clamped
//     only by this process's own soft and hard limits, as Dispatch clamps.
//     On a root host with an unlimited or large hard limit that is "1024 1024"
//
// Out of scope:
//   - The trampoline's self as /proc/self/exe, which is what
//     resolveTrampolineSelf hands production on linux: the copy above stands in
//     for it so the pool uid can reach a binary at all.
//   - A fork refused at the cap: that is the kernel's rule once the limit is in
//     place.
//   - The constructors asking for the cap under a RunAs:
//     armtrampolineself_test.go's scenario 5.
package media

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// childProcessCapUID is the pool uid scenario 1's child runs as. No other test
// in this package uses it (61000 to 61060 are taken by the kill and lease
// tests), so no sweep or kill of theirs can reach this child.
const childProcessCapUID uint32 = 61070

// childProcessCapTimeout bounds scenario 1's child: a Go runtime boot and a cat
// of one /proc file, generous only to survive a loaded host.
const childProcessCapTimeout = 10 * time.Second

// procMaxProcesses returns the soft and hard values of the one "Max processes"
// line in a /proc/<pid>/limits body, "unlimited" read as math.MaxUint64, the
// value RLIM_INFINITY has. It fails t unless there is exactly one such line
// and both values parse.
func procMaxProcesses(t *testing.T, limits []byte) (soft, hard uint64) {
	t.Helper()

	var lines []string
	for line := range strings.Lines(string(limits)) {
		if strings.HasPrefix(line, "Max processes") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("limits has %d Max processes lines, want 1:\n%s", len(lines), limits)
	}
	// "Max processes  <soft>  <hard>  processes": the label is two words.
	fields := strings.Fields(lines[0])
	if len(fields) < 4 {
		t.Fatalf("Max processes line %q has %d fields, want at least 4", lines[0], len(fields))
	}
	return parseProcLimit(t, fields[2]), parseProcLimit(t, fields[3])
}

// parseProcLimit reads one value of a /proc/<pid>/limits line: "unlimited" as
// math.MaxUint64, anything else as a decimal uint64. It fails t otherwise.
func parseProcLimit(t *testing.T, field string) uint64 {
	t.Helper()

	if field == "unlimited" {
		return math.MaxUint64
	}
	v, err := strconv.ParseUint(field, 10, 64)
	if err != nil {
		t.Fatalf("limit value %q: %v", field, err)
	}
	return v
}

// TestTrampolinedChildUnderAPoolUIDRunsUnderTheProcessCap covers scenario 1 in
// the file header.
func TestTrampolinedChildUnderAPoolUIDRunsUnderTheProcessCap(t *testing.T) {
	// Attributes checked: the child's error, and its Max processes soft and
	// hard values.
	requireRootOnLinuxForKillUID(t)
	cat := lookPathOrSkip(t, "cat")
	cp := lookPathOrSkip(t, "cp")

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	// Copied by a cp subprocess, so this process never holds a write
	// descriptor on a file it is about to exec (fakeexec's ETXTBSY note).
	self := filepath.Join(killFakeDir(t), "media.test")
	if out, err := exec.Command(cp, exe, self).CombinedOutput(); err != nil { //nolint:gosec // test-only: cp of this test binary into the test's own temp dir, no shell
		t.Fatalf("copying the test binary to %s: %v: %s", self, err, out)
	}
	if err := os.Chmod(self, 0o755); err != nil {
		t.Fatalf("chmod 0755 on %s: %v", self, err)
	}

	own, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatalf("reading this process's /proc/self/limits: %v", err)
	}
	ownSoft, ownHard := procMaxProcesses(t, own)
	// Dispatch clamps as it does RLIMIT_AS: hard no higher than this process's
	// own hard, soft no higher than its own soft, soft never above hard.
	wantHard := min(childProcessCap, ownHard)
	wantSoft := min(childProcessCap, ownSoft, wantHard)

	tr := trampoline{self: self, limit: 512 << 20, nproc: childProcessCap}
	program, argv := tr.wrap(cat, []string{"/proc/self/limits"})

	ctx, cancel := context.WithTimeout(t.Context(), childProcessCapTimeout)
	defer cancel()
	cmd := childCmd(ctx, program, argv, &Identity{UID: childProcessCapUID, GID: childProcessCapUID})
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("trampolined cat as uid %d = %v; argv %q", childProcessCapUID, err, argv)
	}

	soft, hard := procMaxProcesses(t, out)
	if soft != wantSoft || hard != wantHard {
		t.Errorf("child's Max processes = %d %d (soft hard), want %d %d (childProcessCap %d, this "+
			"process %d %d) — a media child under a pool uid must not be able to fork without "+
			"bound (#1237):\n%s",
			soft, hard, wantSoft, wantHard, childProcessCap, ownSoft, ownHard, out)
	}
}
