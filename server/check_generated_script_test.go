// Tests for tools/check-generated.sh, the guard behind `make check-generated`
// that CI runs to prove the committed generated trees still match the contract
// (issue #36).
//
// Like generate_script_test.go and check_binaries_script_test.go, this sits at
// the root of the server module because its subject is a repository-level
// script and this module is the only thing `make test` runs. Every scenario
// builds a throwaway git repository in t.TempDir(), commits one file in each
// generated tree plus an unrelated README.md, copies the real script into its
// tools/ directory, and writes a stub tools/generate.sh in place of the real
// one. The stub is what stands in for a regeneration: it mutates the tree the
// way a contract drift would, then exits with a chosen status. Nothing touches
// the real working tree, and no real generator runs.
//
// The guard's contract, as issue #36 states it: from the repository root the
// script derives from its own location, empty both generated trees so a file
// the generator no longer writes cannot survive, run tools/generate.sh, fail
// if that fails, then ask `git status --porcelain --untracked-files=all` about
// server/internal/api/gen and packages/api-client/src/generated. A clean
// answer prints "check-generated: generated trees match the contract" on
// stdout and exits 0; anything else lists the changed paths and the diff on
// stderr, advises `make generate`, and exits exactly 1.
//
// Scenarios (TestCheckGeneratedScript, then
// TestCheckGeneratedScriptWithoutContract, TestCheckGeneratedScriptOutsideRepo
// and TestCheckGeneratedScriptRefusesSymlinkedTree):
// Every stub but scenario 9's starts by writing both committed files back
// with identical content, as a matching regeneration would, because the guard
// has emptied the trees before it runs. Scenario 8 has no stub: it runs the
// real generator.
//
//  1. the stub rewrites both trees with identical content: exit status 0,
//     stderr empty, stdout holds the match line
//  2. the stub changes the Go tree's gen.go: exit status 1, stderr names
//     server/internal/api/gen/gen.go, carries the changed line and advises
//     `make generate`, stdout lacks the match line
//  3. the stub changes the TypeScript tree's schema.ts: exit status 1, stderr
//     names packages/api-client/src/generated/schema.ts, carries the changed
//     line and advises `make generate`, stdout lacks the match line
//  4. the stub adds an untracked file inside the Go tree: exit status 1,
//     stderr names it and advises `make generate`, stdout lacks the match line
//  5. the stub writes gen.go only, so the committed schema.ts is no longer
//     generated: exit status 1, stderr names schema.ts and advises
//     `make generate`, stdout lacks the match line
//  6. a committed extra file inside the TypeScript tree that the stub does not
//     write: exit status 1, stderr names it and advises `make generate`. A
//     stale or hand-added file must not survive regeneration unnoticed.
//  7. the stub also changes README.md, outside both trees: exit status 0,
//     stderr empty, stdout holds the match line
//  8. no contracts/openapi.yaml, beside the real tools/generate.sh instead of
//     a stub: exit status 1, stderr holds the generator's own line naming the
//     contract and not the advice to run `make generate`, stdout lacks the
//     match line. The guard has no contract check of its own; it relies on the
//     generator refusing to run without one, so the two are run together.
//  9. the stub exits 1 without writing anything: exit status non-zero, stdout
//     lacks the match line. A generator that failed proves nothing about the
//     trees, so the guard must not report them as matching.
//  10. the script run in a directory that is not a git repository, beside the
//     contract and a stub that exits 0: exit status non-zero, stderr
//     non-empty. A failing `git status` must fail the guard closed rather than
//     read as no changes.
//  11. packages/api-client/src replaced by a symlink to a directory outside
//     the repository: exit status 1, stderr names the symlink, and the file
//     outside is still there. Emptying a tree must never follow a link out.
//
// Out of scope:
//   - The real generators. What they produce is checked offline in
//     generated_output_test.go; this file pins only how the guard reacts to
//     what a regeneration left behind.
//   - The Makefile target and the CI step: `make check-generated` is a one-line
//     delegation, and its CI wiring is scenario 13 of ci_workflow_test.go.
package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkGeneratedMatchLine is the line the guard prints on stdout when neither
// generated tree changed.
const checkGeneratedMatchLine = "check-generated: generated trees match the contract"

// checkGeneratedAdvice is the fix the guard points a developer at when a tree
// drifted.
const checkGeneratedAdvice = "make generate"

// checkGeneratedGoFile is the committed file in the Go generated tree, as git
// prints it.
const checkGeneratedGoFile = "server/internal/api/gen/gen.go"

// checkGeneratedTSFile is the committed file in the TypeScript generated tree,
// as git prints it.
const checkGeneratedTSFile = "packages/api-client/src/generated/schema.ts"

// checkGeneratedGoBody is the committed content of checkGeneratedGoFile.
const checkGeneratedGoBody = "// Code generated by the check-generated test. DO NOT EDIT.\n\npackage gen\n"

// checkGeneratedTSBody is the committed content of checkGeneratedTSFile.
const checkGeneratedTSBody = "// Generated by the check-generated test. Do not edit.\nexport interface paths {}\n"

// checkGeneratedReadmeBody is the committed content of README.md, the file
// outside both trees.
const checkGeneratedReadmeBody = "# Fixture\n\nNot generated.\n"

// checkGeneratedContract is the contract path the guard requires, as git
// prints it.
const checkGeneratedContract = "contracts/openapi.yaml"

// checkGeneratedContractBody is the committed content of the fixture
// contract. The stub generators never read it; the guard only checks it is
// there.
const checkGeneratedContractBody = "openapi: 3.1.0\n"

// checkGeneratedStubHeader opens every stub tools/generate.sh: strict mode and
// the repository root, resolved from the stub's own location the way the real
// script resolves it, so the stub edits the throwaway repository whatever the
// guard's working directory.
const checkGeneratedStubHeader = "#!/usr/bin/env bash\nset -euo pipefail\n" +
	"root=$(cd -- \"$(dirname -- \"${BASH_SOURCE[0]}\")/..\" && pwd)\n"

// checkGeneratedWriteLine returns a stub line that overwrites path, relative
// to the repository root, with body through a quoted heredoc, so body reaches
// the file byte for byte. body must end in a newline.
func checkGeneratedWriteLine(path, body string) string {
	return "cat > \"$root/" + path + "\" <<'FIXTURE'\n" + body + "FIXTURE\n"
}

// checkGeneratedNeedTools skips the test unless bash and git, the two programs
// the guard runs, are on PATH.
func checkGeneratedNeedTools(t *testing.T) {
	t.Helper()

	for _, tool := range []string{"bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping: %s not found on PATH; tools/check-generated.sh needs it", tool)
		}
	}
}

// checkGeneratedStage writes a copy of the real tools/check-generated.sh and
// a stub tools/generate.sh, holding checkGeneratedStubHeader then stub, into
// root's tools/ directory.
func checkGeneratedStage(t *testing.T, root, stub string) {
	t.Helper()

	source := filepath.Join(repoRoot(t), "tools", "check-generated.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	checkBinariesWrite(t, root, checkBinariesFixture{path: "tools/check-generated.sh", body: body})
	checkBinariesWrite(t, root, checkBinariesFixture{
		path: "tools/generate.sh",
		body: []byte(checkGeneratedStubHeader + stub),
	})
}

// checkGeneratedRegenerate is the stub body of a regeneration that matches
// what checkGeneratedRepo commits: both generated files written again with
// identical content.
var checkGeneratedRegenerate = checkGeneratedWriteLine(checkGeneratedGoFile, checkGeneratedGoBody) +
	checkGeneratedWriteLine(checkGeneratedTSFile, checkGeneratedTSBody)

// checkGeneratedRepo creates a git repository in a fresh temp dir, commits the
// two generated fixtures, README.md, the contract (when withContract) and any
// extra fixtures beside the real guard and the given stub generator, and
// returns its root.
func checkGeneratedRepo(t *testing.T, stub string, withContract bool, extra ...checkBinariesFixture) string {
	t.Helper()

	root := t.TempDir()
	checkBinariesGit(t, root, "init", "-q")
	checkBinariesGit(t, root, "config", "user.name", "check-generated test")
	checkBinariesGit(t, root, "config", "user.email", "check-generated@example.invalid")
	checkBinariesGit(t, root, "config", "commit.gpgsign", "false")
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkGeneratedGoFile, body: []byte(checkGeneratedGoBody)})
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkGeneratedTSFile, body: []byte(checkGeneratedTSBody)})
	checkBinariesWrite(t, root, checkBinariesFixture{path: "README.md", body: []byte(checkGeneratedReadmeBody)})
	if withContract {
		checkBinariesWrite(t, root, checkBinariesFixture{path: checkGeneratedContract, body: []byte(checkGeneratedContractBody)})
	}
	for _, fixture := range extra {
		checkBinariesWrite(t, root, fixture)
	}
	checkGeneratedStage(t, root, stub)
	checkBinariesGit(t, root, "add", "-A")
	checkBinariesGit(t, root, "commit", "-q", "-m", "fixture")
	return root
}

// TestCheckGeneratedScript runs tools/check-generated.sh against throwaway
// repositories whose stub generator leaves one kind of change behind. See the
// file header for the scenario list.
func TestCheckGeneratedScript(t *testing.T) {
	t.Parallel()
	checkGeneratedNeedTools(t)

	// goDrift and tsDrift are the lines a drifted regeneration writes, distinct
	// from anything committed, so stderr carrying one proves the diff is shown.
	const goDrift = "func Drifted() {}"
	const tsDrift = "export interface drifted {}"
	const untracked = "server/internal/api/gen/extra.go"
	const stale = "packages/api-client/src/generated/stale.ts"

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// stub is the body of tools/generate.sh after checkGeneratedStubHeader.
		stub string
		// extra are fixtures committed beside the standard ones.
		extra []checkBinariesFixture
		// wantExit is the exact exit status the guard must return; -1 means
		// any non-zero status.
		wantExit int
		// wantMatchLine is whether stdout must hold checkGeneratedMatchLine;
		// when false, stdout must not hold it.
		wantMatchLine bool
		// wantEmptyStderr is whether stderr must be empty.
		wantEmptyStderr bool
		// wantStderr are substrings stderr must hold: the changed paths, the
		// changed line and the advice.
		wantStderr []string
	}{
		{
			name:            "both trees rewritten with identical content pass",
			stub:            checkGeneratedRegenerate,
			wantExit:        0,
			wantMatchLine:   true,
			wantEmptyStderr: true,
		},
		{
			name: "a changed Go tree file fails naming it",
			stub: checkGeneratedRegenerate +
				checkGeneratedWriteLine(checkGeneratedGoFile, checkGeneratedGoBody+goDrift+"\n"),
			wantExit:   1,
			wantStderr: []string{checkGeneratedGoFile, goDrift, checkGeneratedAdvice},
		},
		{
			name: "a changed TypeScript tree file fails naming it",
			stub: checkGeneratedRegenerate +
				checkGeneratedWriteLine(checkGeneratedTSFile, checkGeneratedTSBody+tsDrift+"\n"),
			wantExit:   1,
			wantStderr: []string{checkGeneratedTSFile, tsDrift, checkGeneratedAdvice},
		},
		{
			name:       "a new untracked file inside a tree fails naming it",
			stub:       checkGeneratedRegenerate + checkGeneratedWriteLine(untracked, "package gen\n"),
			wantExit:   1,
			wantStderr: []string{untracked, checkGeneratedAdvice},
		},
		{
			name:       "a tracked generated file the generator no longer writes fails naming it",
			stub:       checkGeneratedWriteLine(checkGeneratedGoFile, checkGeneratedGoBody),
			wantExit:   1,
			wantStderr: []string{checkGeneratedTSFile, checkGeneratedAdvice},
		},
		{
			name:       "a committed extra file inside a tree fails naming it",
			stub:       checkGeneratedRegenerate,
			extra:      []checkBinariesFixture{{path: stale, body: []byte("export {};\n")}},
			wantExit:   1,
			wantStderr: []string{stale, checkGeneratedAdvice},
		},
		{
			name:            "a change outside both trees passes",
			stub:            checkGeneratedRegenerate + checkGeneratedWriteLine("README.md", checkGeneratedReadmeBody+"Edited.\n"),
			wantExit:        0,
			wantMatchLine:   true,
			wantEmptyStderr: true,
		},
		{
			name:     "a failing generator fails the check",
			stub:     "exit 1\n",
			wantExit: -1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, whether stdout holds the
			// match line, stderr content.
			t.Parallel()

			root := checkGeneratedRepo(t, tc.stub, true, tc.extra...)

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-generated.sh"), root, nil)

			switch {
			case tc.wantExit == -1 && code == 0:
				t.Errorf("exit status = 0, want non-zero (stdout: %q, stderr: %q)", stdout, stderr)
			case tc.wantExit != -1 && code != tc.wantExit:
				t.Errorf("exit status = %d, want %d (stdout: %q, stderr: %q)", code, tc.wantExit, stdout, stderr)
			}
			if got := strings.Contains(stdout, checkGeneratedMatchLine); got != tc.wantMatchLine {
				t.Errorf("stdout = %q, holds %q: %t, want %t", stdout, checkGeneratedMatchLine, got, tc.wantMatchLine)
			}
			if tc.wantEmptyStderr && stderr != "" {
				t.Errorf("stderr = %q, want it empty: a passing run reports nothing there", stderr)
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr, want)
				}
			}
		})
	}
}

// TestCheckGeneratedScriptWithoutContract runs tools/check-generated.sh in a
// repository that has no contracts/openapi.yaml, beside a copy of the real
// tools/generate.sh. This is scenario 8 in the file header.
func TestCheckGeneratedScriptWithoutContract(t *testing.T) {
	// Attributes checked: process exit status, whether stdout holds the match
	// line, stderr holding the generator's refusal, and stderr lacking the
	// drift advice.
	t.Parallel()
	checkGeneratedNeedTools(t)

	root := checkGeneratedRepo(t, checkGeneratedRegenerate, false)
	// The real generator replaces the committed stub. It sits outside both
	// generated trees, so the swap itself is nothing the guard reports, and it
	// looks for the contract before any prerequisite, so no toolchain is needed.
	source := filepath.Join(repoRoot(t), "tools", "generate.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	checkBinariesWrite(t, root, checkBinariesFixture{path: "tools/generate.sh", body: body})

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-generated.sh"), root, nil)

	if code != 1 {
		t.Errorf("exit status = %d, want 1 (stdout: %q, stderr: %q)", code, stdout, stderr)
	}
	if strings.Contains(stdout, checkGeneratedMatchLine) {
		t.Errorf("stdout = %q, want it without %q: nothing was regenerated", stdout, checkGeneratedMatchLine)
	}
	// The generator's own line, not the guard's: a generator that succeeded
	// without a contract would leave the trees emptied, and the guard's drift
	// report names the contract too.
	if refusal := "generate: " + checkGeneratedContract; !strings.Contains(stderr, refusal) {
		t.Errorf("stderr = %q, want it to contain %q", stderr, refusal)
	}
	if strings.Contains(stderr, checkGeneratedAdvice) {
		t.Errorf("stderr = %q, want it without %q: the trees were never compared",
			stderr, checkGeneratedAdvice)
	}
}

// TestCheckGeneratedScriptRefusesSymlinkedTree replaces packages/api-client/src,
// a directory on the TypeScript tree's path, with a symlink to a directory
// outside the repository that holds a generated/ subdirectory, then runs the
// guard. This is scenario 11 in the file header.
func TestCheckGeneratedScriptRefusesSymlinkedTree(t *testing.T) {
	// Attributes checked: process exit status, stderr naming the symlink, and
	// whether the file outside the repository still exists.
	t.Parallel()
	checkGeneratedNeedTools(t)

	root := checkGeneratedRepo(t, checkGeneratedRegenerate, true)
	outside := t.TempDir()
	victim := filepath.Join(outside, "generated", "keep.ts")
	checkBinariesWrite(t, outside, checkBinariesFixture{path: "generated/keep.ts", body: []byte("export {};\n")})
	link := filepath.Join(root, "packages", "api-client", "src")
	if err := os.RemoveAll(link); err != nil {
		t.Fatalf("remove %s: %v", link, err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("skipping: cannot create a symlink here: %v", err)
	}

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-generated.sh"), root, nil)

	if code != 1 {
		t.Errorf("exit status = %d, want 1 (stdout: %q, stderr: %q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "symlink") {
		t.Errorf("stderr = %q, want it to name the symlink it refused", stderr)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("stat %s after the run: %v — the guard emptied a directory outside the repository", victim, err)
	}
}

// TestCheckGeneratedScriptOutsideRepo runs tools/check-generated.sh in a
// directory that is not a git repository, beside a stub generator that
// succeeds, so `git status` fails. This is scenario 10 in the file header.
func TestCheckGeneratedScriptOutsideRepo(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr is empty.
	t.Parallel()
	checkGeneratedNeedTools(t)

	// The contract is staged as a checkout has it; the stub generator never
	// reads it, so the run reaches `git status`, the failure this scenario is
	// about.
	root := t.TempDir()
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkGeneratedContract, body: []byte(checkGeneratedContractBody)})
	checkGeneratedStage(t, root, "exit 0\n")

	// As in TestCheckBinariesScriptOutsideRepo: the ceiling stops git from
	// discovering an enclosing repository, and dropping GIT_DIR and
	// GIT_WORK_TREE stops an inherited one from being used.
	env := scrubbedEnv(os.Environ(), []string{"GIT_DIR", "GIT_WORK_TREE"},
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(root))

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-generated.sh"), root, env)

	checkBinariesWantFailClosed(t, code, stdout, stderr, "a failing git status must fail the guard")
}
