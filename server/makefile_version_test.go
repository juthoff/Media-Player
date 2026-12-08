// Tests for the root Makefile's VERSION stamping (#91): every build target links
// the server with `-X main.version=$(VERSION)`, so a built binary answers
// `--version` and the health probe with the version it was built from rather
// than with "(development build)".
//
// Placement note, same as makefile_cgo_test.go's: the subject is a
// repository-level build file, and the server module is the only Go module
// `make test` runs, so the test sits at the module root and skips if the module
// was extracted without the surrounding repository.
//
// Scenarios:
//  1. `make print-version` against an included copy of the real Makefile, run
//     from a temporary directory — checks: the VERSION line equals the
//     add-on's `version:` from deploy/addon/config.yaml, "+", the short HEAD
//     commit, and "-dirty" exactly when the working tree differs from HEAD;
//     running from elsewhere proves the git and config paths resolve against
//     the Makefile's own location, not the caller's working directory
//  2. `make VERSION=9.9.9-test print-version` — checks: the VERSION line is
//     the command-line value, so a release pipeline can pin it
//  3. `make -n VERSION=9.9.9-test build-server build-linux-arm64
//     build-linux-amd64` — checks: each of the three `go build` lines (bin/
//     mediaserver, -linux-arm64, -linux-amd64) carries
//     `-X main.version=9.9.9-test`
//  4. `make build-server VERSION=e2e-91 BIN_DIR=<temp>`, then the built
//     binary's `--version` — checks: stdout is `mediaserver e2e-91`, proving
//     the -X symbol path actually reaches main.version
//  5. `make print-version` as in scenario 1, with VERSION=from-env-91 added to
//     make's environment — checks: the VERSION line is still the computed
//     default from scenario 1, not from-env-91, so a generic VERSION exported
//     by a shell or CI job never reaches the binary
//
// Every scenario skips when `make` is not on PATH; scenarios 1 and 5 also skip when
// `git` is not.
//
// Caching note: scenarios 1 and 5 depend on git state (HEAD, the tree's cleanliness),
// which Go's test cache cannot see because git runs as a subprocess. After a
// commit or an edit, rerun with `-count=1` to get a real answer rather than a
// replayed pass.
package server_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// requireMake skips the calling test when GNU make is not on PATH, since every
// scenario here drives the Makefile through it.
func requireMake(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
}

// versionSeenByRecipe runs `make [args...] print-version` from a temporary
// directory holding a Makefile that only `include`s the real one and adds a
// target echoing VERSION, and returns the value that target printed.
func versionSeenByRecipe(t *testing.T, args ...string) string {
	t.Helper()

	return versionSeenByRecipeWithEnv(t, nil, args...)
}

// versionSeenByRecipeWithEnv is versionSeenByRecipe with make's environment set
// to env; a nil env inherits the test process's environment unchanged.
func versionSeenByRecipeWithEnv(t *testing.T, env []string, args ...string) string {
	t.Helper()

	realMakefile := filepath.Join(makefileRoot(t), "Makefile")
	dir := t.TempDir()
	body := "include " + realMakefile + "\n\nprint-version:\n\t@echo VERSION=$(VERSION)\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(body), 0o644); err != nil {
		t.Fatalf("write temp Makefile: %v", err)
	}

	cmd := exec.Command("make", append(args, "print-version")...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make %s print-version: %v\noutput:\n%s", strings.Join(args, " "), err, out)
	}

	const prefix = "VERSION="
	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if value, ok := strings.CutPrefix(line, prefix); ok {
			return value
		}
	}
	t.Fatalf("make %s print-version produced no %q line, got:\n%s", strings.Join(args, " "), prefix, out)
	return ""
}

// addonVersion returns the unquoted `version:` value from the add-on manifest
// at deploy/addon/config.yaml under root — the release number VERSION builds on.
func addonVersion(t *testing.T, root string) string {
	t.Helper()

	path := filepath.Join(root, "deploy", "addon", "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "version:"); ok {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	t.Fatalf("%s has no top-level version: line", path)
	return ""
}

// expectedDefaultVersion computes what VERSION should default to for the
// checkout at root: the add-on version, "+", the short HEAD commit, and
// "-dirty" when `git diff --quiet HEAD --` reports a difference.
func expectedDefaultVersion(t *testing.T, root string) string {
	t.Helper()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("skipping: git is not on PATH")
	}

	head, err := exec.Command("git", "-C", root, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		t.Skipf("skipping: git rev-parse --short HEAD failed (not a git checkout?): %v", err)
	}
	want := addonVersion(t, root) + "+" + strings.TrimSpace(string(head))

	err = exec.Command("git", "-C", root, "diff", "--quiet", "HEAD", "--").Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		want += "-dirty"
	default:
		t.Fatalf("git diff --quiet HEAD --: %v", err)
	}
	return want
}

// TestMakeVersionDefaultsToAddonVersionPlusCommit pins VERSION's default when
// nothing sets it. See scenario 1 in the file header.
func TestMakeVersionDefaultsToAddonVersionPlusCommit(t *testing.T) {
	t.Parallel()
	requireMake(t)

	want := expectedDefaultVersion(t, makefileRoot(t))
	if got := versionSeenByRecipe(t); got != want {
		t.Errorf("plain `make print-version`, run outside the repository root, saw VERSION=%q, want %q "+
			"(deploy/addon/config.yaml's version, \"+\", the short HEAD commit, \"-dirty\" if the tree "+
			"differs from HEAD)", got, want)
	}
}

// TestMakeVersionCommandLineOverride pins that a command-line VERSION replaces
// the computed default. See scenario 2 in the file header.
func TestMakeVersionCommandLineOverride(t *testing.T) {
	t.Parallel()
	requireMake(t)

	if got, want := versionSeenByRecipe(t, "VERSION=9.9.9-test"), "9.9.9-test"; got != want {
		t.Errorf("`make VERSION=9.9.9-test print-version` saw VERSION=%q, want %q", got, want)
	}
}

// TestMakeVersionIgnoresEnvironmentVariable pins that a VERSION exported in
// make's environment does not replace the computed default. See scenario 5 in
// the file header.
func TestMakeVersionIgnoresEnvironmentVariable(t *testing.T) {
	t.Parallel()
	requireMake(t)

	want := expectedDefaultVersion(t, makefileRoot(t))
	env := append(os.Environ(), "VERSION=from-env-91")
	if got := versionSeenByRecipeWithEnv(t, env); got != want {
		t.Errorf("`make print-version` with VERSION=from-env-91 in the environment saw VERSION=%q, want %q "+
			"(the computed default: only a command-line VERSION may replace it)", got, want)
	}
}

// TestMakeVersionStampedIntoEveryBuildTarget dry-runs the three binary targets
// and checks each `go build` line links the version in. See scenario 3 in the
// file header.
func TestMakeVersionStampedIntoEveryBuildTarget(t *testing.T) {
	t.Parallel()
	requireMake(t)

	root := makefileRoot(t)
	cmd := exec.Command("make", "-n", "VERSION=9.9.9-test",
		"build-server", "build-linux-arm64", "build-linux-amd64")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n build-server build-linux-arm64 build-linux-amd64: %v\noutput:\n%s", err, out)
	}

	// goBuildLines holds every dry-run line that invokes `go build`.
	var goBuildLines []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.Contains(line, " build ") && strings.Contains(line, "-o ") {
			goBuildLines = append(goBuildLines, line)
		}
	}

	tests := []struct {
		// name is the subtest name, the make target under check.
		name string
		// output is the suffix that identifies the target's `-o` argument.
		output string
	}{
		{name: "build-server", output: "/mediaserver "},
		{name: "build-linux-arm64", output: "/mediaserver-linux-arm64 "},
		{name: "build-linux-amd64", output: "/mediaserver-linux-amd64 "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var line string
			for _, l := range goBuildLines {
				if strings.Contains(l, tt.output) {
					line = l
					break
				}
			}
			if line == "" {
				t.Fatalf("no `go build ... -o ...%s` line in the dry run, got:\n%s", tt.output, out)
			}
			if want := "-X main.version=9.9.9-test"; !strings.Contains(line, want) {
				t.Errorf("%s's go build line lacks %q:\n%s", tt.name, want, line)
			}
		})
	}
}

// TestMakeBuildServerBinaryReportsStampedVersion builds the real binary into a
// temporary BIN_DIR and asks it for its version. See scenario 4 in the file
// header.
func TestMakeBuildServerBinaryReportsStampedVersion(t *testing.T) {
	t.Parallel()
	requireMake(t)

	root := makefileRoot(t)
	binDir := t.TempDir()
	build := exec.Command("make", "build-server", "VERSION=e2e-91", "BIN_DIR="+binDir)
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build-server VERSION=e2e-91 BIN_DIR=%s: %v\noutput:\n%s", binDir, err, out)
	}

	var stdout, stderr bytes.Buffer
	run := exec.Command(filepath.Join(binDir, "mediaserver"), "--version")
	run.Stdout = &stdout
	run.Stderr = &stderr
	if err := run.Run(); err != nil {
		t.Fatalf("mediaserver --version: %v\nstderr:\n%s", err, stderr.String())
	}

	if got, want := strings.TrimSpace(stdout.String()), "mediaserver e2e-91"; got != want {
		t.Errorf("a binary built by `make build-server VERSION=e2e-91` reports %q on --version, want %q", got, want)
	}
}
