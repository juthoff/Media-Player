// Tests for tools/generate.sh, the codegen entrypoint behind `make generate`.
//
// Placement note: this file sits at the root of the server module rather than in
// one of the internal packages because its subject is not server behaviour — it
// is a repository-level build script. The server module is the only Go module in
// the repo and the only thing `make test` runs, so a repo-level check has to live
// here to be executed at all. It reaches outside the module for the script under
// test and skips (loudly) if the module was extracted without the surrounding
// repository. It does not read the checked-out contracts/ directory: the script
// is copied into a t.TempDir() so both branches can be exercised without writing
// anything to the working tree.
//
// Assertions use the standard library only. The server module has zero
// dependencies by design (ADR: static, cgo-free arm64 binary), so go-cmp is
// deliberately not used here.
//
// Scenarios:
//  1. contract absent — checks: exit status 0, stdout mentions "nothing to
//     generate", stderr empty, no files written
//  2. contract present, no generator wired — checks: exit status is exactly 1,
//     stderr names the contract path and issue #3, stdout empty, no files written
//  3. contract present but empty — checks: exit status 1 (presence, not content,
//     is what the guard keys on), stderr non-empty, no files written
//
// Out of scope:
//   - The generators themselves (oapi-codegen, openapi-typescript,
//     swift-openapi-generator) — wired up in issue #3; there is nothing to test.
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
)

// repoRoot walks up from the test's working directory until it finds the
// repository layout (a Makefile next to tools/generate.sh). The server module is
// nested inside the repo, so the script under test is not part of this module's
// file tree; if the module has been vendored or extracted on its own, there is
// nothing to test and the caller skips rather than fails.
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
// repository layout. The script derives its own repo root from $BASH_SOURCE, so
// the copy makes it look for contracts/openapi.yaml inside the temp dir — which
// is what lets the "contract present" branch run without adding a contract to the
// real working tree.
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

// tree lists every path under root, relative and sorted, so a test can assert
// that a run left the filesystem exactly as it found it.
func tree(t *testing.T, root string) []string {
	t.Helper()

	var paths []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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

// exitCode runs the script and reports its exit status, distinguishing a real
// non-zero exit from a failure to start the process at all.
func exitCode(t *testing.T, script, workdir string) (code int, stdout, stderr string) {
	t.Helper()

	var outBuf, errBuf bytes.Buffer
	cmd := exec.Command("bash", script)
	cmd.Dir = workdir
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	switch {
	case err == nil:
		code = 0
	default:
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running %s: %v (stderr: %s)", script, err, errBuf.String())
		}
		code = exitErr.ExitCode()
	}
	return code, outBuf.String(), errBuf.String()
}

func TestGenerateScript(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("skipping: bash not found on PATH; tools/generate.sh requires it")
	}

	tests := []struct {
		name string
		// writeContract seeds contracts/openapi.yaml with these bytes; nil means
		// the contract file is not created at all.
		writeContract []byte
		wantExit      int
		wantStdout    []string
		wantStderr    []string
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
			name:            "contract present but no generator wired — fails loudly",
			writeContract:   []byte("openapi: 3.1.0\ninfo:\n  title: Media-Player\n  version: 0.1.0\npaths: {}\n"),
			wantExit:        1,
			wantStderr:      []string{"contracts/openapi.yaml", "issue #3"},
			wantEmptyStdout: true,
		},
		{
			name:            "contract present but empty — still fails, presence is the trigger",
			writeContract:   []byte{},
			wantExit:        1,
			wantStderr:      []string{"no generator is wired up yet"},
			wantEmptyStdout: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, stdout content, stderr
			// content, and the set of paths under the staged repo root after the run.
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
			before := tree(t, root)

			code, stdout, stderr := exitCode(t, script, root)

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
			if tc.wantEmptyStdout && strings.TrimSpace(stdout) != "" {
				t.Errorf("stdout = %q, want empty: a failing run must not print to stdout", stdout)
			}
			if tc.wantEmptyStderr && strings.TrimSpace(stderr) != "" {
				t.Errorf("stderr = %q, want empty: a successful run must not print to stderr", stderr)
			}

			// Side effect: until the generators land, no run may create or remove
			// anything. A partially written generated tree is worse than none.
			after := tree(t, root)
			if !slices.Equal(before, after) {
				t.Errorf("the script changed the tree:\n before: %v\n  after: %v", before, after)
			}
		})
	}
}
