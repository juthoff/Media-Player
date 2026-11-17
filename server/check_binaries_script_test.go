// Tests for tools/check-binaries.sh, the guard behind `make check-binaries`
// that keeps compiled executables and archives out of the git index.
//
// Like generate_script_test.go, this sits at the root of the server module
// because its subject is a repository-level script and this module is the only
// thing `make test` runs. Every scenario builds a throwaway git repository in
// t.TempDir(), copies the real script into its tools/ directory, writes and
// stages fixture files, and runs the script there. Nothing touches the real
// working tree or index.
//
// The guard's contract, as issue #23 extends it: a tracked file fails the check
// when file(1) reports a binary MIME type, when one of its lines holds an
// unbroken run of at least 120 base64 alphabet characters (an unwrapped blob),
// or when at least four of its lines are pure base64 of at least 60 characters
// (a wrapped blob). A failing run exits with status exactly 1 and names every
// offending path on stderr. Only `git ls-files` is inspected.
//
// The base64 fixtures are encoded at run time from deterministic bytes. A
// literal blob in this file would make the real guard flag the file itself, so
// no literal here comes near either threshold.
//
// Scenarios:
//  1. plain text files only: exit status 0, stderr names no fixture
//  2. a 120-character base64 run inside a shell assignment: exit status 1,
//     stderr names the script and not the clean file beside it
//  3. a 119-character base64 run: exit status 0, stderr names no fixture
//  4. an 88-character sha512 SRI value in a package-lock-shaped JSON line:
//     exit status 0, stderr names no fixture
//  5. four wrapped 76-character base64 lines: exit status 1, stderr names the
//     file and not the clean file beside it
//  6. three wrapped 76-character base64 lines: exit status 0, stderr names no
//     fixture
//  7. the scenario 2 payload in an untracked file only: exit status 0, stderr
//     names no fixture
//  8. a tracked gzip stream (the existing MIME rule, a regression guard):
//     exit status 1, stderr names the file
//  9. the scenario 2 payload plus one invalid UTF-8 byte (0xFF, no NUL), run
//     with LANG and LC_ALL set to C.UTF-8: exit status 1, stderr names the
//     file. A stray byte must not hide a payload whatever locale the caller
//     runs in. GNU grep 3.11 (checked on ubuntu:24.04) and macOS BSD grep both
//     keep such a file under C.UTF-8, so this pins the outcome rather than
//     proving the script's LC_ALL=C is load-bearing on either.
//  10. the script run in a directory that is not a git repository: exit status
//     non-zero, stderr non-empty. A failing `git ls-files` must fail the guard
//     closed rather than feed every check an empty list.
//
// Every scenario in TestCheckBinariesScript also asserts that stderr does not
// name the clean file staged beside the fixtures.
//
// Out of scope:
//   - Git history. The script reads the index by design; a blob removed from
//     the index but present in an old commit is not its concern.
//   - Every MIME type in the script's host matrix. Producing a Mach-O, ELF and
//     PE binary portably from a test is not worth it; one archive type proves
//     the MIME branch still runs alongside the new heuristics.
//   - The missing-file(1) branch. Hiding file(1) would also hide git, which
//     the script needs before it gets that far in a scrubbed PATH.
//   - Other encodings (hex, base32, base64url). Issue #23 names base64 only.
package server_test

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkBinariesFixture is one file a scenario writes into its throwaway
// repository before the script runs.
type checkBinariesFixture struct {
	// path is the file's location relative to the repository root, with
	// forward slashes, exactly as git ls-files and the script will print it.
	path string
	// body is the file's full contents.
	body []byte
	// tracked stages the file with `git add`. An untracked fixture exists on
	// disk only, which is what scenario 7 needs to prove the script reads the
	// index rather than the directory.
	tracked bool
}

// checkBinariesCleanFile is the path of an ordinary prose file staged beside
// every offender, so a scenario can assert that the script named only the
// file at fault rather than every tracked file.
const checkBinariesCleanFile = "docs/notes.md"

// checkBinariesCleanBody is the prose staged at checkBinariesCleanFile. Its
// words are short and space-separated, so no heuristic has anything to find.
const checkBinariesCleanBody = "# Notes\n\nA plain file with nothing hidden in it.\n"

// checkBinariesBytes returns n deterministic, well-spread bytes. Encoding them
// gives a base64 string that exercises the whole alphabet, including + and /,
// without the test carrying a literal blob.
func checkBinariesBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		// 131 is odd, so any 256 consecutive values of i produce every byte
		// value exactly once.
		b[i] = byte(i*131 + 7)
	}
	return b
}

// checkBinariesRun returns an unpadded base64 run of exactly n characters,
// cut from the encoding of enough deterministic bytes to cover it.
func checkBinariesRun(n int) string {
	encoded := base64.StdEncoding.EncodeToString(checkBinariesBytes(n))
	return encoded[:n]
}

// checkBinariesWrapped returns lines of pure base64 wrapped at 76 characters,
// the MIME line length. Two bytes short of a whole number of lines, so the
// last line ends in == padding as a real wrapped payload usually does.
func checkBinariesWrapped(lines int) string {
	// 57 bytes encode to exactly one 76-character line.
	encoded := base64.StdEncoding.EncodeToString(checkBinariesBytes(lines*57 - 2))
	var out strings.Builder
	for i := 0; i < len(encoded); i += 76 {
		out.WriteString(encoded[i:min(i+76, len(encoded))])
		out.WriteString("\n")
	}
	return out.String()
}

// checkBinariesGzip returns a gzip stream compressing a short text, which
// file(1) reports as application/gzip.
func checkBinariesGzip(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte("an archive is still a binary\n")); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

// checkBinariesGit runs one git command against the throwaway repository at
// dir and fails the test with git's own output if it does not succeed.
func checkBinariesGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// checkBinariesNeedTools skips the test unless every program the script runs
// is on PATH.
func checkBinariesNeedTools(t *testing.T) {
	t.Helper()

	for _, tool := range []string{"bash", "git", "file"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping: %s not found on PATH; tools/check-binaries.sh needs it", tool)
		}
	}
}

// checkBinariesCopyScript writes a copy of the real tools/check-binaries.sh
// into root's tools/ directory, without staging it.
func checkBinariesCopyScript(t *testing.T, root string) {
	t.Helper()

	source := filepath.Join(repoRoot(t), "tools", "check-binaries.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	checkBinariesWrite(t, root, checkBinariesFixture{
		path: "tools/check-binaries.sh",
		body: body,
	})
}

// checkBinariesRepo creates a git repository in a fresh temp dir holding a
// copy of the real tools/check-binaries.sh, staged as it is in the real
// repository, and returns its root.
func checkBinariesRepo(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	checkBinariesGit(t, root, "init", "-q")
	checkBinariesGit(t, root, "config", "user.name", "check-binaries test")
	checkBinariesGit(t, root, "config", "user.email", "check-binaries@example.invalid")
	checkBinariesCopyScript(t, root)
	checkBinariesGit(t, root, "add", "--", "tools/check-binaries.sh")
	return root
}

// checkBinariesWrite writes one fixture under root, creating its parent
// directories as needed.
func checkBinariesWrite(t *testing.T, root string, f checkBinariesFixture) {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(f.path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", f.path, err)
	}
	if err := os.WriteFile(path, f.body, 0o644); err != nil {
		t.Fatalf("write %s: %v", f.path, err)
	}
}

// TestCheckBinariesScript runs tools/check-binaries.sh against throwaway
// repositories holding one kind of fixture each. See the file header for the
// scenario list and what lies outside it.
func TestCheckBinariesScript(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	clean := checkBinariesFixture{
		path:    checkBinariesCleanFile,
		body:    []byte(checkBinariesCleanBody),
		tracked: true,
	}
	payload := func(n int) []byte {
		return []byte("#!/usr/bin/env bash\nPAYLOAD=\"" + checkBinariesRun(n) + "\"\necho done\n")
	}
	wrapped := func(lines int) []byte {
		return []byte("Release notes follow.\n\n" + checkBinariesWrapped(lines) + "\nEnd of notes.\n")
	}
	// The integrity value is the base64 of a 64-byte digest: 86 alphabet
	// characters and == padding, behind a hyphen that breaks the run.
	sri := base64.StdEncoding.EncodeToString(checkBinariesBytes(64))
	lockfile := []byte("{\n  \"packages\": {\n    \"node_modules/left-pad\": {\n" +
		"      \"version\": \"1.3.0\",\n" +
		"      \"resolved\": \"https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz\",\n" +
		"      \"integrity\": \"sha512-" + sri + "\"\n" +
		"    }\n  }\n}\n")
	// The payload with one byte that is not valid UTF-8 and is not NUL, so
	// a grep that judged binaries by encoding under a UTF-8 locale would skip it.
	invalidUTF8 := append(payload(120), 0xFF, '\n')
	// A UTF-8 locale for the run, as a developer's shell or a CI runner sets it.
	utf8Env := append(os.Environ(), "LANG=C.UTF-8", "LC_ALL=C.UTF-8")

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// files are written into the repository beside the staged script and
		// the clean file, which every scenario has.
		files []checkBinariesFixture
		// env is the script's environment; nil inherits the test's own.
		env []string
		// wantExit is the exact exit status the script must return.
		wantExit int
		// wantNamed are the paths stderr must mention.
		wantNamed []string
		// wantNotNamed are paths stderr must not mention, beyond the clean file
		// every scenario checks: a guard that names every tracked file sends a
		// developer looking in the wrong place.
		wantNotNamed []string
	}{
		{
			name:         "plain text files only pass",
			files:        []checkBinariesFixture{{path: "README.md", body: []byte("# Title\n\nProse.\n"), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"README.md"},
		},
		{
			name:      "a 120-character base64 run in a shell line fails naming the script",
			files:     []checkBinariesFixture{{path: "tools/install.sh", body: payload(120), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"tools/install.sh"},
		},
		{
			name:         "a 119-character base64 run passes",
			files:        []checkBinariesFixture{{path: "tools/install.sh", body: payload(119), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"tools/install.sh"},
		},
		{
			name:         "an 88-character sha512 integrity value in a lockfile passes",
			files:        []checkBinariesFixture{{path: "package-lock.json", body: lockfile, tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"package-lock.json"},
		},
		{
			name:      "four wrapped 76-character base64 lines fail naming the file",
			files:     []checkBinariesFixture{{path: "docs/release.txt", body: wrapped(4), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"docs/release.txt"},
		},
		{
			name:         "three wrapped 76-character base64 lines pass",
			files:        []checkBinariesFixture{{path: "docs/release.txt", body: wrapped(3), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/release.txt"},
		},
		{
			name:         "a base64 payload in an untracked file passes",
			files:        []checkBinariesFixture{{path: "scratch.sh", body: payload(120), tracked: false}},
			wantExit:     0,
			wantNotNamed: []string{"scratch.sh"},
		},
		{
			name:      "a tracked gzip archive fails naming the file",
			files:     []checkBinariesFixture{{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"assets/bundle.gz"},
		},
		{
			name:      "a base64 run beside an invalid UTF-8 byte fails under a UTF-8 locale",
			files:     []checkBinariesFixture{{path: "tools/stray.sh", body: invalidUTF8, tracked: true}},
			env:       utf8Env,
			wantExit:  1,
			wantNamed: []string{"tools/stray.sh"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and which fixture paths
			// stderr does and does not name.
			t.Parallel()

			root := checkBinariesRepo(t)
			for _, f := range append([]checkBinariesFixture{clean}, tc.files...) {
				checkBinariesWrite(t, root, f)
				if f.tracked {
					checkBinariesGit(t, root, "add", "--", f.path)
				}
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, tc.env)

			if code != tc.wantExit {
				t.Errorf("exit status = %d, want %d (stdout: %q, stderr: %q)", code, tc.wantExit, stdout, stderr)
			}
			for _, want := range tc.wantNamed {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to name %s", stderr, want)
				}
			}
			for _, unwanted := range append([]string{checkBinariesCleanFile}, tc.wantNotNamed...) {
				if strings.Contains(stderr, unwanted) {
					t.Errorf("stderr = %q, want it not to name %s: that file holds no payload", stderr, unwanted)
				}
			}
		})
	}
}

// TestCheckBinariesScriptOutsideRepo runs tools/check-binaries.sh in a
// directory that is not a git repository, so `git ls-files` fails. This is
// scenario 10 in the file header.
func TestCheckBinariesScriptOutsideRepo(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr is empty.
	t.Parallel()
	checkBinariesNeedTools(t)

	root := t.TempDir()
	checkBinariesCopyScript(t, root)

	// The ceiling stops git from discovering a repository that happens to
	// enclose the temp dir, and dropping GIT_DIR and GIT_WORK_TREE stops an
	// inherited one from being used, so git sees no repository at all.
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			env = append(env, kv)
		}
	}
	// Last, because exec keeps the last value of a repeated key.
	env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(root))

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	if code == 0 {
		t.Errorf("exit status = 0, want non-zero: a failing git ls-files must fail the guard (stdout: %q, stderr: %q)", stdout, stderr)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Errorf("stderr is empty, want the reason the guard could not run (exit status %d, stdout: %q)", code, stdout)
	}
}
