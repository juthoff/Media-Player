// Package fakeexec stages stand-in executables for tests — the fake ffprobe
// and ffmpeg shell scripts internal/media and internal/scanner exec in place of
// the real tools.
//
// It is test support in the way net/http/httptest is: an ordinary package so
// that tests in several packages can share it, imported only from _test.go
// files and never from code the server ships.
//
// # Why writing the script is not one os.WriteFile
//
// Linux refuses to execve a file that any process holds open for writing, and
// answers ETXTBSY ("text file busy"). os.WriteFile holds exactly such a
// descriptor while it writes, and tests in these packages run in parallel and
// fork subprocesses all the time. A fork that lands inside that window hands
// the child a copy of the descriptor, which the child keeps until its own exec
// closes it — O_CLOEXEC acts at exec, not at fork. If the test execs its script
// in that gap, the exec fails, and the test fails with a message about the code
// under test rather than about the harness. darwin has no such rule, so the
// failure shows only on Linux CI. See golang/go#22315 and #739.
//
// WriteScript closes the window by never opening the executable for writing in
// this process at all: the body is written to a staging name, and a cp
// subprocess creates the real file. The descriptor on the inode that will be
// exec'd lives only inside cp, and this process's forks cannot inherit what
// this process never had. A hard link would not do, because it shares the
// staged file's inode, and an open write descriptor on the inode is the whole
// of what ETXTBSY tests for.
//
// # Why the script is exec'd once before it is returned
//
// darwin assesses an executable the first time a given inode is exec'd
// (syspolicyd, amfid, XProtect and any endpoint-security client take part), and
// a test pays that wait inside whatever deadline its first exec runs under.
// Measured on a developer laptop for #994: 134–279 ms for the first exec of a
// fresh script against 4–8 ms for every later one. The cost is per inode, not
// per content (a fresh copy of an already-run script pays it again), and only a
// direct exec pays it (`sh script` reads the file and does not). With hundreds
// of fakes created by parallel packages, the assessments queue, and a fake's
// first exec — internal/media's self-checks, under a 10 s deadline — could wait
// past it.
//
// So WriteScript creates the inode from a placeholder that does nothing, execs
// it once, and only then copies the real body over that same inode: cp
// truncates and rewrites an existing file in place, and an inode already
// assessed stays assessed. The caller gets a file whose contents are exactly
// the body, whose body has never run, and whose first exec is the cheap one.
// The cp-only rule above still holds: this process opens neither the
// placeholder nor the body for writing on the exec'd inode. On Linux the
// warm-up buys nothing and costs one fork, and it runs there too so that one
// code path is the one CI exercises.
package fakeexec

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"testing"
)

// scriptMode is the mode a staged script ends up with: owner read-write-exec,
// and read-exec for everyone else, which is what os.WriteFile(…, 0o755) used to
// ask for at every call site this package replaced.
const scriptMode os.FileMode = 0o755

// stagedSuffix names the file the body is written to before cp copies it into
// place. Beside the target rather than in a separate directory, so that the
// target's directory is the only one a caller has to provide and t.TempDir's
// cleanup removes a staging file left behind by a failure.
const stagedSuffix = ".staged"

// warmUpSuffix names the file the placeholder is written to before cp creates
// the target from it, beside the target for the same reason as stagedSuffix.
const warmUpSuffix = ".warmup"

// warmUpScript is the placeholder WriteScript execs once on the target's inode
// before the body replaces it. It does nothing, so the warm-up has no effect a
// test could observe beyond the assessment it exists to pay for.
var warmUpScript = []byte("#!/bin/sh\nexit 0\n")

// WriteScript stages body as an executable at path, with mode 0755, without
// this process ever holding a write descriptor on the file that will be
// exec'd, and with the inode's first exec already paid for. See the package
// documentation for the race that rules out os.WriteFile and for the darwin
// cost the warm-up absorbs.
//
// Every failure ends the test through t.Fatalf, naming the step and the path,
// because a test whose fake is missing has nothing left to assert.
//
// It needs cp on PATH, which every Unix host this repository's tests run on
// carries, and /bin/sh for the warm-up. The staging files are removed before
// WriteScript returns.
func WriteScript(t testing.TB, path string, body []byte) {
	t.Helper()
	writeScript(t, path, body, warmUpScript)
}

// writeScript is WriteScript with the placeholder as a parameter, so a test in
// this package can give it a warm-up whose run is observable. warmUp is placed
// at path and exec'd once; body is then copied over the same inode.
func writeScript(t testing.TB, path string, body, warmUp []byte) {
	t.Helper()

	staged := path + stagedSuffix
	warmUpStaged := path + warmUpSuffix
	// 0600: the staging files are never exec'd, so they need no execute bit,
	// and the descriptors these writes hold are harmless for the same reason.
	if err := os.WriteFile(staged, body, 0o600); err != nil {
		t.Fatalf("fakeexec: writing the staging file for %s: %v", path, err)
	}
	if err := os.WriteFile(warmUpStaged, warmUp, 0o600); err != nil {
		t.Fatalf("fakeexec: writing the warm-up staging file for %s: %v", path, err)
	}
	// Cleared first so that cp always creates a fresh inode. Over an existing
	// file cp truncates and rewrites it in place, and that inode may be one a
	// descriptor already reaches — or, over a symbolic link, somebody else's.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("fakeexec: clearing %s before copying into place: %v", path, err)
	}
	copyInto(t, warmUpStaged, path)
	// The one exec darwin assesses (package documentation). The placeholder is
	// this package's own, so a failure is the host's, and a test that cannot
	// exec a script has nothing left to assert either.
	if out, err := exec.Command(path).CombinedOutput(); err != nil {
		t.Fatalf("fakeexec: warming up %s: %v: %s", path, err, out)
	}
	// Into the existing file on purpose, unlike the copy above: cp truncates and
	// rewrites in place, so the inode just assessed is the one that carries the
	// body. Nothing else can reach it — this function created it and the
	// warm-up child has exited.
	copyInto(t, staged, path)
	if err := os.Remove(staged); err != nil {
		t.Fatalf("fakeexec: removing the staging file for %s: %v", path, err)
	}
	if err := os.Remove(warmUpStaged); err != nil {
		t.Fatalf("fakeexec: removing the warm-up staging file for %s: %v", path, err)
	}
}

// copyInto copies src to path with a cp subprocess, so the write descriptor on
// path lives only in cp, then sets scriptMode. It fails t on either step.
func copyInto(t testing.TB, src, path string) {
	t.Helper()
	if out, err := exec.Command("cp", src, path).CombinedOutput(); err != nil { //nolint:gosec // test support only: cp on paths the calling test chose, with no shell
		t.Fatalf("fakeexec: copying %s into place: %v: %s", path, err, out)
	}
	// By path, which opens no descriptor. A copy that creates path gets the
	// staging file's 0600 less the umask, so the execute bits are set here; a
	// copy over an existing path keeps that file's mode in every cp we know of,
	// but that is cp's behaviour, not a promise, so the chmod runs then too.
	if err := os.Chmod(path, scriptMode); err != nil {
		t.Fatalf("fakeexec: making %s executable: %v", path, err)
	}
}
