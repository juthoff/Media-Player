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
//  11. a tracked plain-text file then deleted from the working tree: exit
//     status 0, stderr does not name the clean file (a regression guard).
//  12. a tracked plain-text file made unreadable (mode 000) after staging:
//     exit status exactly 1, stderr carrying the guard's own "check-binaries:
//     the base64 scan failed" reason, not only grep's message. A grep that cannot
//     read a file must fail the guard closed rather than report nothing found
//     (issue #792). Skipped as root, which reads the file regardless of its mode.
//  13. the script run with a PATH holding every program it needs except grep:
//     exit status exactly 1, stderr carrying the guard's own "check-binaries:
//     the MIME scan failed" reason, since the MIME pass is the first to run
//     grep (#830). A grep that cannot run must fail the guard closed too (#792).
//     The PATH is a temp dir of symlinks to the real bash, sh, git, file and
//     xargs and nothing else, so no grep is reachable through it.
//  14. one tree holding the scenario 8 gzip stream, the scenario 2 payload and
//     the scenario 5 wrapped lines, each in its own file: exit status 1, stderr
//     names all three files and not the clean file beside them. Every pass
//     reports its offenders before the script exits, so one offender never
//     hides another found by a different pass.
//  15. a tracked dangling symlink whose link text (the blob git stores for a
//     mode-120000 entry) is a 120-character base64 run: exit status 1, stderr
//     names the link. The link text is tracked content like any file's body, and a
//     dangling link is neither a regular file nor anything file(1) reads past
//     inode/symlink, so only a check of the stored text can see it (#829).
//  16. a tracked dangling symlink whose link text is a 119-character base64
//     run: exit status 0, stderr does not name the link.
//  17. a tracked symlink pointing at the clean file, live and with short link
//     text: exit status 0, stderr does not name the link (a regression guard).
//  18. a tracked dangling symlink whose link text is four wrapped 76-character
//     base64 lines (newlines inside the link text): exit status 1, stderr names
//     the link. Skipped where the host refuses a link text holding a newline.
//  19. the same with three wrapped lines: exit status 0, stderr does not name
//     the link.
//  20. a staged symlink whose 120-character link text is removed from the
//     working tree before the run: exit status 1, stderr names the link, so
//     the pass reads the index blob rather than the working tree.
//  21. the script run with a PATH like scenario 13's, grep included, whose
//     file(1) is a stub that prints one plausible text/plain line and exits 1:
//     exit status exactly 1, stderr carrying the guard's own "check-binaries:
//     the MIME scan failed" reason. A file(1) that fails must fail the MIME pass
//     closed rather than pass as "no binary found" (#830).
//  22. the same PATH whose xargs is a stub that exits 1 without running
//     anything: exit status exactly 1, stderr carrying the same MIME reason as
//     scenario 21. The base64 passes run xargs too and already fail with their
//     own reason, so only the MIME reason proves the MIME pass noticed (#830).
//  23. the scenario 8 gzip stream tracked at the top-level path "-": exit
//     status 1, stderr names "./-". file(1) and grep read stdin for a bare "-"
//     operand even after --, so without the script's rewrite to "./-" the file
//     would be inspected as empty and pass every check.
//  24. the scenario 2 payload tracked at the top-level path "-": exit status 1,
//     stderr names "./-", for the same reason, through the base64 pass.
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
	// linkTo, when non-empty, makes the fixture a symbolic link whose link
	// text is linkTo, written in place of body. The target need not exist, so
	// a scenario can stage a dangling link, which git stores at mode 120000
	// with the link text as its blob. A host that refuses a linkTo holding a
	// newline skips the scenario rather than failing it.
	linkTo string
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
// directories as needed. A fixture with linkTo set becomes a symbolic link
// to linkTo rather than a file holding body.
func checkBinariesWrite(t *testing.T, root string, f checkBinariesFixture) {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(f.path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", f.path, err)
	}
	if f.linkTo != "" {
		if err := os.Symlink(f.linkTo, path); err != nil {
			if strings.Contains(f.linkTo, "\n") {
				t.Skipf("skipping: the host refuses a symlink whose link text holds a newline: %v", err)
			}
			t.Fatalf("symlink %s -> %s: %v", f.path, f.linkTo, err)
		}
		return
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
		// removeAfterStaging are fixture paths deleted from the working tree
		// once every fixture is staged, leaving only their index entries.
		removeAfterStaging []string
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
		{
			name: "an archive, an unwrapped run and wrapped lines in one tree fail naming all three",
			files: []checkBinariesFixture{
				{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true},
				{path: "tools/install.sh", body: payload(120), tracked: true},
				{path: "docs/release.txt", body: wrapped(4), tracked: true},
			},
			wantExit:  1,
			wantNamed: []string{"assets/bundle.gz", "tools/install.sh", "docs/release.txt"},
		},
		{
			name:      "a tracked dangling symlink whose link text is a 120-character base64 run fails naming the link",
			files:     []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(120), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"assets/link"},
		},
		{
			name:         "a tracked dangling symlink whose link text is a 119-character base64 run passes",
			files:        []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(119), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"assets/link"},
		},
		{
			name: "a tracked symlink to the clean file passes",
			// linkTo is relative to docs/, so it resolves to checkBinariesCleanFile
			// and the link is live; keep the two in step.
			files:        []checkBinariesFixture{{path: "docs/notes-link.md", linkTo: "notes.md", tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/notes-link.md"},
		},
		{
			name:      "a tracked dangling symlink whose link text is four wrapped base64 lines fails naming the link",
			files:     []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesWrapped(4), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"assets/link"},
		},
		{
			name:         "a tracked dangling symlink whose link text is three wrapped base64 lines passes",
			files:        []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesWrapped(3), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"assets/link"},
		},
		{
			name:               "a staged symlink with a 120-character run removed from the working tree fails naming it",
			files:              []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(120), tracked: true}},
			removeAfterStaging: []string{"assets/link"},
			wantExit:           1,
			wantNamed:          []string{"assets/link"},
		},
		{
			name:      "a gzip stream tracked at the top-level path - fails naming ./-",
			files:     []checkBinariesFixture{{path: "-", body: checkBinariesGzip(t), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"./-"},
		},
		{
			name:      "a 120-character base64 run tracked at the top-level path - fails naming ./-",
			files:     []checkBinariesFixture{{path: "-", body: payload(120), tracked: true}},
			wantExit:  1,
			wantNamed: []string{"./-"},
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
			for _, p := range tc.removeAfterStaging {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
					t.Fatalf("remove %s: %v", p, err)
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

	checkBinariesWantFailClosed(t, code, stdout, stderr, "a failing git ls-files must fail the guard")
}

// checkBinariesWantFailClosed fails the test unless a run of the script failed
// closed: a non-zero exit status and a non-empty stderr saying why. why names
// the condition that should have stopped the guard, for the failure message.
// Scenarios that pin the exact status or the guard's own wording assert those
// on top of this.
func checkBinariesWantFailClosed(t *testing.T, code int, stdout, stderr, why string) {
	t.Helper()

	if code == 0 {
		t.Errorf("exit status = 0, want non-zero: %s (stdout: %q, stderr: %q)", why, stdout, stderr)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Errorf("stderr is empty, want the reason the guard could not run (exit status %d, stdout: %q)", code, stdout)
	}
}

// checkBinariesBase64Reason is the start of the script's own message for a
// base64 scan whose grep could not read a file or could not run, as opposed to
// a message grep printed on its own behalf or the guard's other reasons (a
// missing file(1) also starts "check-binaries:").
const checkBinariesBase64Reason = "check-binaries: the base64 scan failed"

// checkBinariesMIMEReason is the start of the script's own message for a MIME
// pass whose file(1) or xargs failed, as opposed to the base64 passes' reason
// in checkBinariesBase64Reason, which an xargs failure would also produce.
const checkBinariesMIMEReason = "check-binaries: the MIME scan failed"

// checkBinariesWantGuardFailure fails the test unless a run failed closed with
// exit status exactly 1 and stderr carrying reason, the guard's own message
// for the pass that should have stopped it. why names the condition, for the
// failure message.
func checkBinariesWantGuardFailure(t *testing.T, code int, stdout, stderr, reason, why string) {
	t.Helper()

	checkBinariesWantFailClosed(t, code, stdout, stderr, why)
	if code != 1 {
		t.Errorf("exit status = %d, want exactly 1 (stdout: %q, stderr: %q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, reason) {
		t.Errorf("stderr = %q, want the guard's own %q reason, not only the failing tool's message: %s", stderr, reason, why)
	}
}

// checkBinariesScrubbedEnv returns a bin dir holding a symlink to each of the
// real tools, found on the test's PATH, and the test's environment with PATH
// replaced by that dir alone. It skips the test when a tool is missing.
// Symlinks keep each program's own name as argv[0], which a multi-call binary
// such as busybox dispatches on. The script's own shebang is not used: exitCode
// starts bash from the test's PATH and hands it the script, so env(1) is not
// needed in the bin dir.
func checkBinariesScrubbedEnv(t *testing.T, tools []string) (bin string, env []string) {
	t.Helper()

	bin = t.TempDir()
	for _, tool := range tools {
		target, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("skipping: %s not found on PATH; tools/check-binaries.sh needs it", tool)
		}
		if err := os.Symlink(target, filepath.Join(bin, tool)); err != nil {
			t.Fatalf("symlink %s: %v", tool, err)
		}
	}

	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	env = append(env, "PATH="+bin)
	return bin, env
}

// TestCheckBinariesScriptUnreadable runs tools/check-binaries.sh against a
// repository where one tracked plain-text file cannot be read from the working
// tree after staging. These are scenarios 11 and 12 in the file header.
func TestCheckBinariesScriptUnreadable(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	// checkBinariesBrokenFile is the tracked fixture each scenario breaks.
	const checkBinariesBrokenFile = "docs/broken.md"

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// breakFile damages the staged fixture at path in the working tree.
		breakFile func(t *testing.T, path string)
		// skipAsRoot skips the scenario under euid 0, where file modes do not
		// stop a read and the damage would not take effect.
		skipAsRoot bool
		// wantPass is true when the script must exit 0 and false when it must
		// exit non-zero with a reason on stderr.
		wantPass bool
	}{
		{
			name: "a tracked file deleted from the working tree passes",
			breakFile: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove %s: %v", path, err)
				}
			},
			wantPass: true,
		},
		{
			name: "a tracked file grep cannot read fails closed",
			breakFile: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatalf("chmod %s: %v", path, err)
				}
				// Restore the mode so t.TempDir's removal is not refused.
				t.Cleanup(func() {
					if err := os.Chmod(path, 0o644); err != nil {
						t.Errorf("restore mode of %s: %v", path, err)
					}
				})
			},
			skipAsRoot: true,
			wantPass:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and stderr (empty or not,
			// and whether it names the clean file).
			t.Parallel()
			if tc.skipAsRoot && os.Geteuid() == 0 {
				t.Skip("skipping: root reads a file whatever its mode")
			}

			root := checkBinariesRepo(t)
			for _, f := range []checkBinariesFixture{
				{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody), tracked: true},
				{path: checkBinariesBrokenFile, body: []byte("# Broken\n\nPlain prose.\n"), tracked: true},
			} {
				checkBinariesWrite(t, root, f)
				checkBinariesGit(t, root, "add", "--", f.path)
			}
			tc.breakFile(t, filepath.Join(root, filepath.FromSlash(checkBinariesBrokenFile)))

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, nil)

			if tc.wantPass {
				if code != 0 {
					t.Errorf("exit status = %d, want 0 (stdout: %q, stderr: %q)", code, stdout, stderr)
				}
				if strings.Contains(stderr, checkBinariesCleanFile) {
					t.Errorf("stderr = %q, want it not to name %s: that file holds no payload", stderr, checkBinariesCleanFile)
				}
				return
			}
			checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesBase64Reason, "a file grep cannot read must fail the guard")
		})
	}
}

// TestCheckBinariesScriptNoGrep runs tools/check-binaries.sh with a PATH that
// holds every program the script runs except grep. This is scenario 13 in the
// file header.
func TestCheckBinariesScriptNoGrep(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr carries the
	// guard's own reason.
	t.Parallel()
	checkBinariesNeedTools(t)

	root := checkBinariesRepo(t)
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
	checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

	_, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "file", "xargs"})

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesMIMEReason, "a grep that cannot run must fail the guard")
}

// TestCheckBinariesScriptMIMEFailure runs tools/check-binaries.sh with a
// scrubbed PATH in which one tool the MIME pass pipes through is a stub that
// exits 1. These are scenarios 21 and 22 in the file header.
func TestCheckBinariesScriptMIMEFailure(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// stub is the tool replaced in the bin dir; every other tool the script
		// runs stays a symlink to the real one.
		stub string
		// body is the stub's full contents, a #!/bin/sh script.
		body string
		// why names the failure the guard must notice, for the failure message.
		why string
	}{
		{
			name: "a file(1) that exits 1 after printing a text line fails the MIME pass closed",
			stub: "file",
			body: "#!/bin/sh\necho 'tools/check-binaries.sh: text/plain'\nexit 1\n",
			why:  "a failing file(1) must fail the MIME pass",
		},
		{
			name: "an xargs that exits 1 fails the MIME pass closed",
			stub: "xargs",
			body: "#!/bin/sh\nexit 1\n",
			why:  "a failing xargs must fail the MIME pass",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr carries
			// the guard's own MIME-scan reason.
			t.Parallel()

			root := checkBinariesRepo(t)
			checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
			checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

			var tools []string
			for _, tool := range []string{"bash", "sh", "git", "grep", "file", "xargs"} {
				if tool != tc.stub {
					tools = append(tools, tool)
				}
			}
			bin, env := checkBinariesScrubbedEnv(t, tools)
			if err := os.WriteFile(filepath.Join(bin, tc.stub), []byte(tc.body), 0o755); err != nil {
				t.Fatalf("write %s stub: %v", tc.stub, err)
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

			checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesMIMEReason, tc.why)
		})
	}
}
