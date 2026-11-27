// Tests for tools/generate.sh, the codegen entrypoint behind `make generate`.
//
// Placement note: this file sits at the root of the server module rather than in
// one of the internal packages because its subject is not server behaviour — it
// is a repository-level build script. The server module is the only Go module in
// the repo and the only thing `make test` runs, so a repo-level check has to live
// here to be executed at all. It reaches outside the module for the script under
// test and skips (loudly) if the module was extracted without the surrounding
// repository. It does not read the checked-out contracts/ directory: the script
// is copied into a t.TempDir() so every branch can be exercised without writing
// anything to the working tree.
//
// The script's exit contract, as its own header states it: 0 when there is no
// contract to generate from, 0 when both generators ran, 1 when a prerequisite is
// missing or a generator failed. The scenarios below cover the two zeros' first
// case and all of the ones that do not require a generator to run.
//
// Assertions use the standard library only. That is a preference here rather than
// a constraint — the module does have dependencies (the generated
// std-http-server code binds header and query parameters through
// github.com/oapi-codegen/runtime, and gopkg.in/yaml.v3 parses the contract in
// contract_test.go). ADR 0003 forbids cgo, not dependencies; it anticipates
// modernc.org/sqlite by name. Nothing in this file needs more than os/exec and
// strings, so no assertion library is pulled in for its sake.
//
// Scenarios:
//  1. contract absent — checks: exit status 0, stdout mentions "nothing to
//     generate", stderr empty, the staged tree is unchanged
//  2. contract present, go missing — checks: exit status is exactly 1, stderr
//     names the go prerequisite and neither of the other two, stdout empty, tree
//     unchanged
//  3. contract present, npm missing — checks: exit status is exactly 1 rather
//     than the 127 a bash "command not found" would produce, stderr names npm and
//     neither of the other two, stdout empty, tree unchanged
//  4. contract present, node_modules missing — checks: exit status 1, stderr
//     names 'npm ci' and neither of the other two, stdout empty, tree unchanged
//  5. contract present, all three prerequisites missing — checks: exit status 1,
//     stderr names all three from the one run, stdout empty, tree unchanged. This
//     is the case that pins the script's "check everything before running
//     anything" property: a script that bailed on the first missing prerequisite
//     would pass 2, 3 and 4 and fail only here.
//
// Every scenario additionally asserts that server/internal/api/gen/ was not
// created in the staged tree, so a run that failed its prerequisite check cannot
// have written half a generated tree on the way out.
//
// Out of scope:
//   - The generators themselves. No scenario here reaches them: either there is
//     no contract, or a prerequisite is missing, and the runs that scrub PATH
//     could not invoke a toolchain even if they got that far. What the generators
//     produced is checked, offline, in generated_output_test.go.
//   - The Makefile targets: `make generate` is a one-line `bash tools/generate.sh`
//     delegation, and the remaining targets shell out to go/npm/git/file, which a
//     unit test could only re-implement.
//   - server/cmd/mediaserver: a stub main that prints one line; asserting on that
//     string would pin scaffolding, not behaviour.
package server_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each of the three prerequisite messages is identified by the fix it points at —
// a download page for each of the two executables, the command for the
// dependency tree — rather than by its whole sentence. Rewording the advice
// should not fail a test; dropping the pointer, which is the only part a
// developer can act on, should.
//
// They are also what tells the three messages apart, which is what lets a
// scenario assert that the script named the one prerequisite it is missing and
// stayed quiet about the two it has.
const (
	goPrerequisite          = "go.dev/dl"
	npmPrerequisite         = "nodejs.org"
	nodeModulesPrerequisite = "npm ci"
)

// repoRoot walks up from the test's working directory until it finds the
// repository layout (a Makefile next to tools/generate.sh). The server module is
// nested inside the repo, so the script under test is not part of this module's
// file tree; if the module has been vendored or extracted on its own, there is
// nothing to test and the caller skips rather than fails.
//
// It is one of two root finders, on purpose (#987). makefileRoot, which every
// repository document read goes through (readRepoFile), needs only a Makefile;
// this one also requires tools/generate.sh, because the script and contract
// tests that call it stage that file, and it skips with its own message. Kept
// apart so neither set of callers changes when it skips.
func repoRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		_, mkErr := os.Stat(filepath.Join(dir, "Makefile"))
		_, shErr := os.Stat(filepath.Join(dir, "tools", "generate.sh"))
		if mkErr == nil && shErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Skip("skipping: tools/generate.sh not found above the module root — " +
				"the server module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}

// stageScript copies tools/generate.sh into a throwaway tree that mimics the
// repository layout. The script derives its own repo root from $BASH_SOURCE and
// cds into it, so the copy makes it look for contracts/openapi.yaml and
// node_modules/ inside the temp dir — which is what lets the "contract present"
// branches run without adding a contract to the real working tree.
func stageScript(t *testing.T) (root, script string) {
	t.Helper()

	source := filepath.Join(repoRoot(t), "tools", "generate.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}

	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tools"), 0o755); err != nil {
		t.Fatalf("mkdir tools: %v", err)
	}
	script = filepath.Join(root, "tools", "generate.sh")
	if err := os.WriteFile(script, body, 0o755); err != nil {
		t.Fatalf("write %s: %v", script, err)
	}
	return root, script
}

// stubNodeModules stages an executable at the path the script probes for the
// TypeScript generator. Its contents are irrelevant: the script tests it with
// `[ -x ]` and never runs it in any scenario here, because either the go
// prerequisite fails first or the contract is absent. Staging it is what lets a
// scenario isolate one missing prerequisite from the other.
func stubNodeModules(t *testing.T, root string) {
	t.Helper()

	dir := filepath.Join(root, "node_modules", ".bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "openapi-typescript"), nil, 0o755); err != nil {
		t.Fatalf("write openapi-typescript stub: %v", err)
	}
}

// stubPATH builds a directory to point the script's PATH at, holding stand-ins
// for exactly the named executables and nothing else — so a scenario can vary go
// and npm independently. Without this, whether `command -v go` succeeds would
// depend on the machine running the test, and on CI it always would: a Go
// toolchain is what is running this file.
//
// The directory is never empty, even when a scenario wants nothing found. The
// script resolves its own repo root through `dirname` before it checks any
// prerequisite, so a truly empty PATH would fail there with "command not found"
// instead of reaching the branch under test. Everything else the script runs
// before exiting — echo, printf, command, cd, pwd, [ — is a bash builtin.
func stubPATH(t *testing.T, tools ...string) string {
	t.Helper()

	realDirname, err := exec.LookPath("dirname")
	if err != nil {
		t.Skip("skipping: dirname not found on PATH; tools/generate.sh needs it to locate its own root")
	}

	dir := t.TempDir()
	if err := os.Symlink(realDirname, filepath.Join(dir, "dirname")); err != nil {
		t.Fatalf("symlink dirname: %v", err)
	}
	for _, tool := range tools {
		// `command -v` only tests for an executable of that name, and no scenario
		// gets as far as invoking one, so an empty file with the execute bit is a
		// sufficient — and hermetic — stand-in for a real toolchain.
		if err := os.WriteFile(filepath.Join(dir, tool), nil, 0o755); err != nil {
			t.Fatalf("write %s stub: %v", tool, err)
		}
	}
	return dir
}

// tree lists every path under root, relative and sorted, so a test can assert
// that a run left the filesystem exactly as it found it.
func tree(t *testing.T, root string) []string {
	t.Helper()

	var paths []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if rel != "." {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	slices.Sort(paths)
	return paths
}

// exitCode runs the script under the bash first on the test process's PATH and
// reports its exit status, as exitCodeWith does with "bash".
func exitCode(t *testing.T, script, workdir string, env []string) (code int, stdout, stderr string) {
	t.Helper()

	return exitCodeWith(t, "bash", script, workdir, env)
}

// exitCodeWith runs the script under the interpreter bash, a name exec looks up
// or a path, and reports its exit status, distinguishing a real non-zero exit
// from a failure to start the process at all.
//
// A nil env inherits the test process's environment, which is what a caller that
// does not care about PATH wants. A non-nil env replaces it wholesale, which is
// how a scenario hides `go` or `npm` from the script: exec resolves bash against
// the test process's own PATH when the command is built, not against cmd.Env, so
// scrubbing the child's environment can neither make the interpreter unfindable
// nor pick a different one. A caller that needs a particular bash, such as the
// macOS /bin/bash 3.2, passes its path here instead.
//
// The run is bound to the test's context so a script that wedges — a generator
// prompting for input, an npm call reaching for the network — is killed when the
// test finishes, rather than hanging until the package-level timeout takes the
// whole run down with a stack dump instead of a failure.
func exitCodeWith(t *testing.T, bash, script, workdir string, env []string) (code int, stdout, stderr string) {
	t.Helper()

	var outBuf, errBuf bytes.Buffer
	cmd := exec.CommandContext(t.Context(), bash, script)
	cmd.Dir = workdir
	cmd.Env = env
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	// Writing into a bytes.Buffer makes exec copy through a pipe on a goroutine,
	// and Wait blocks until that copy ends — which a grandchild holding the write
	// end open would postpone indefinitely, killing the script notwithstanding.
	// WaitDelay bounds it. Generous, because it must never fire on a healthy run.
	cmd.WaitDelay = 30 * time.Second

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running %s: %v (stderr: %s)", script, err, errBuf.String())
		}
		return exitErr.ExitCode(), outBuf.String(), errBuf.String()
	}
	return 0, outBuf.String(), errBuf.String()
}

// TestGenerateScript exercises tools/generate.sh against a staged copy of the
// repository layout. See the file header for the scenario list and for why no
// scenario ever invokes a real generator.
func TestGenerateScript(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("skipping: bash not found on PATH; tools/generate.sh requires it")
	}

	// The smallest document that is a contract. The script tests for the file's
	// presence, never its content, so nothing here needs to resemble the real
	// surface — and a scenario that staged the real one would be asserting on a
	// file it did not control.
	minimalContract := []byte("openapi: 3.1.0\ninfo:\n  title: Media-Player\n  version: 0.1.0\npaths: {}\n")

	tests := []struct {
		name string
		// writeContract seeds contracts/openapi.yaml with these bytes; nil means
		// the contract file is not created at all.
		writeContract []byte
		// nodeModules stages node_modules/.bin/openapi-typescript in the staged
		// root, satisfying the second prerequisite.
		nodeModules bool
		// scrubPATH replaces the child's environment with a PATH pointing at a
		// stub directory, hiding whatever toolchain the developer machine has.
		// Only the contract-absent scenario leaves it false: that run exits before
		// any prerequisite is looked at, so it is worth proving in the environment
		// a developer would actually invoke `make generate` from.
		scrubPATH bool
		// onPATH names the executables that stub directory holds. Ignored unless
		// scrubPATH is set.
		onPATH     []string
		wantExit   int
		wantStdout []string
		wantStderr []string
		// wantStderrAbsent is what makes a single-prerequisite scenario mean
		// something: without it, "go is missing" would also pass on a run that
		// reported all three prerequisites as missing.
		wantStderrAbsent []string
		// The other stream must be empty: a success message on stderr or a
		// failure message on stdout would misreport the outcome to `make`.
		wantEmptyStdout bool
		wantEmptyStderr bool
	}{
		{
			name:            "contract absent — reports nothing to generate and succeeds",
			writeContract:   nil,
			wantExit:        0,
			wantStdout:      []string{"nothing to generate"},
			wantEmptyStderr: true,
		},
		{
			name:             "contract present, go missing — fails naming go only",
			writeContract:    minimalContract,
			nodeModules:      true,
			scrubPATH:        true,
			onPATH:           []string{"npm"},
			wantExit:         1,
			wantStderr:       []string{"missing prerequisites", goPrerequisite},
			wantStderrAbsent: []string{npmPrerequisite, nodeModulesPrerequisite},
			wantEmptyStdout:  true,
		},
		{
			// npm is the prerequisite the script used to probe for by running it:
			// with node_modules staged but npm off PATH it reached the generator
			// step and died at 127 with a bash "command not found", breaking the
			// exit contract its own header states. Asserting the status is exactly
			// 1 is what holds that closed.
			name:             "contract present, npm missing — fails naming npm only",
			writeContract:    minimalContract,
			nodeModules:      true,
			scrubPATH:        true,
			onPATH:           []string{"go"},
			wantExit:         1,
			wantStderr:       []string{"missing prerequisites", npmPrerequisite},
			wantStderrAbsent: []string{goPrerequisite, nodeModulesPrerequisite},
			wantEmptyStdout:  true,
		},
		{
			name:             "contract present, node_modules missing — fails naming npm ci only",
			writeContract:    minimalContract,
			nodeModules:      false,
			scrubPATH:        true,
			onPATH:           []string{"go", "npm"},
			wantExit:         1,
			wantStderr:       []string{"missing prerequisites", nodeModulesPrerequisite},
			wantStderrAbsent: []string{goPrerequisite, npmPrerequisite},
			wantEmptyStdout:  true,
		},
		{
			name:          "contract present, all three prerequisites missing — fails naming all three",
			writeContract: minimalContract,
			nodeModules:   false,
			scrubPATH:     true,
			onPATH:        nil,
			wantExit:      1,
			wantStderr: []string{
				"missing prerequisites",
				goPrerequisite,
				npmPrerequisite,
				nodeModulesPrerequisite,
			},
			wantEmptyStdout: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, stdout content, stderr
			// content, the set of paths under the staged repo root after the run,
			// and the absence of server/internal/api/gen/ in it.
			t.Parallel()

			root, script := stageScript(t)
			if tc.writeContract != nil {
				if err := os.MkdirAll(filepath.Join(root, "contracts"), 0o755); err != nil {
					t.Fatalf("mkdir contracts: %v", err)
				}
				contract := filepath.Join(root, "contracts", "openapi.yaml")
				if err := os.WriteFile(contract, tc.writeContract, 0o644); err != nil {
					t.Fatalf("write %s: %v", contract, err)
				}
			}
			if tc.nodeModules {
				stubNodeModules(t, root)
			}
			var env []string
			if tc.scrubPATH {
				env = []string{"PATH=" + stubPATH(t, tc.onPATH...)}
			}
			before := tree(t, root)

			code, stdout, stderr := exitCode(t, script, root, env)

			if code != tc.wantExit {
				t.Errorf("exit status = %d, want %d (stdout: %q, stderr: %q)", code, tc.wantExit, stdout, stderr)
			}
			for _, want := range tc.wantStdout {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout = %q, want it to contain %q", stdout, want)
				}
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr, want)
				}
			}
			for _, unwanted := range tc.wantStderrAbsent {
				if strings.Contains(stderr, unwanted) {
					t.Errorf("stderr = %q, want it not to mention %q: that prerequisite is satisfied, "+
						"and naming it sends a developer to fix the wrong thing", stderr, unwanted)
				}
			}
			if tc.wantEmptyStdout && strings.TrimSpace(stdout) != "" {
				t.Errorf("stdout = %q, want empty: a failing run must not print to stdout", stdout)
			}
			if tc.wantEmptyStderr && strings.TrimSpace(stderr) != "" {
				t.Errorf("stderr = %q, want empty: a successful run must not print to stderr", stderr)
			}

			// Side effect: none of these runs reaches a generator, so none of them
			// may create or remove anything. A partially written generated tree is
			// worse than none — it pairs Go types built from the new contract with
			// TypeScript types still built from the old one.
			after := tree(t, root)
			if !slices.Equal(before, after) {
				t.Errorf("the script changed the tree:\n before: %v\n  after: %v", before, after)
			}
			// Called out separately from the tree comparison because it is the
			// specific damage the script's check-both-first ordering exists to
			// prevent, and it should fail by name when it happens.
			genTree := filepath.Join(root, "server", "internal", "api", "gen")
			if _, err := os.Stat(genTree); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("os.Stat(%s) = %v, want a not-exist error: the run never got past its "+
					"prerequisite check, so it must not have started writing the Go output tree",
					genTree, err)
			}
		})
	}
}
