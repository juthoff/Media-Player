// Tests for the root Makefile's CGO_ENABLED override/export precedence — the
// property ADR 0003 depends on: SQLite goes through modernc.org/sqlite rather
// than a cgo driver, so a cgo dependency has to fail at build time here rather
// than surface only at cross-compile time on the Pi.
//
// Placement note, same as generate_script_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is not
// server behaviour, it is a repository-level build file, and the server module
// is the only Go module `make test` runs. It reaches outside the module for
// the Makefile under test and skips (loudly) if the module was extracted
// without the surrounding repository.
//
// This does not fall under generate_script_test.go's "Makefile targets" line
// in its own Out of scope section — that line is about the remaining targets
// shelling out to go/npm/git/file, which a unit test could only re-implement.
// CGO_ENABLED's precedence is different in kind: a single variable's resolved
// value, not a target's behaviour, and the Makefile's own comment above
// `override CGO_ENABLED := 0` already documents that the two-line form is
// load-bearing against a specific, previously-broken alternative (a plain
// assignment, or the combined `override export CGO_ENABLED := 0` single-line
// form, which loses to a command-line override under GNU make 3.81 — see that
// comment for why). Nothing else in this repository pins that claim.
//
// Scenarios:
//  1. `make CGO_ENABLED=1 print-cgo`, against an included copy of the real
//     Makefile — checks: the recipe's own shell sees CGO_ENABLED=0, not 1,
//     proving the override wins over a command-line reassignment for an
//     ordinary target invocation
//  2. `make print-cgo`, no override attempted — checks: CGO_ENABLED=0 as the
//     unconditional baseline, so scenario 1 is read as "still 0 despite the
//     override attempt" rather than "0 because nothing tried to change it"
//
// Both scenarios drive a throwaway `include`-only Makefile rather than the
// checked-out one directly: the real Makefile's default goal is `help`, and its
// other targets shell out to go/npm/the working tree in ways this test has no
// reason to invoke. `include` pulls in every variable definition — the
// override/export lines this test is actually about — without running any of
// that.
package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makefileRoot walks up from the test's working directory until it finds a
// Makefile, the same way generate_script_test.go's repoRoot locates
// tools/generate.sh — skipping rather than failing if the server module has
// been checked out without the surrounding repository. It needs no
// tools/generate.sh; repoRoot's comment says why the two finders stay apart
// (#987).
func makefileRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Skip("skipping: no Makefile found above the module root — the server " +
				"module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}

// cgoSeenByRecipe runs `make [args...] print-cgo` against a temporary
// Makefile that does nothing but `include` the real one and add a target
// echoing the CGO_ENABLED value that target's own recipe shell actually sees —
// the same mechanism every real recipe line runs under, including
// test-server's — and returns that value.
func cgoSeenByRecipe(t *testing.T, args ...string) string {
	t.Helper()

	realMakefile := filepath.Join(makefileRoot(t), "Makefile")
	dir := t.TempDir()
	body := "include " + realMakefile + "\n\nprint-cgo:\n\t@echo CGO_ENABLED=$$CGO_ENABLED\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(body), 0o644); err != nil {
		t.Fatalf("write temp Makefile: %v", err)
	}

	cmd := exec.Command("make", append(args, "print-cgo")...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make %s print-cgo: %v\noutput:\n%s", strings.Join(args, " "), err, out)
	}

	const prefix = "CGO_ENABLED="
	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if value, ok := strings.CutPrefix(line, prefix); ok {
			return value
		}
	}
	t.Fatalf("make %s print-cgo produced no %q line, got:\n%s", strings.Join(args, " "), prefix, out)
	return ""
}

// TestMakeCGOEnabledSurvivesCommandLineOverride pins the property the
// Makefile's own comment above `override CGO_ENABLED := 0` claims: a
// command-line reassignment loses to it. See scenario 1 in the file header.
func TestMakeCGOEnabledSurvivesCommandLineOverride(t *testing.T) {
	t.Parallel()

	if got, want := cgoSeenByRecipe(t, "CGO_ENABLED=1"), "0"; got != want {
		t.Errorf("a recipe run via `make CGO_ENABLED=1 print-cgo` saw CGO_ENABLED=%s, want %s — "+
			"the override/export precedence at the top of the Makefile is no longer keeping a "+
			"command-line reassignment from reaching an ordinary target's recipe, which would let "+
			"`make CGO_ENABLED=1 test` (or any other default-toolchain target) silently build with "+
			"cgo enabled, defeating ADR 0003's no-cgo constraint", got, want)
	}
}

// TestMakeCGOEnabledDefaultsToDisabled is the baseline scenario 1 is read
// against: CGO_ENABLED is 0 with nothing attempting to change it, so scenario
// 1 demonstrates the override winning rather than merely nothing having tried
// to lose. See scenario 2 in the file header.
func TestMakeCGOEnabledDefaultsToDisabled(t *testing.T) {
	t.Parallel()

	if got, want := cgoSeenByRecipe(t), "0"; got != want {
		t.Errorf("a recipe run via plain `make print-cgo` saw CGO_ENABLED=%s, want %s", got, want)
	}
}
