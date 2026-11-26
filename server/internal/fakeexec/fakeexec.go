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

// WriteScript stages body as an executable at path, with mode 0755, without
// this process ever holding a write descriptor on the file that will be
// exec'd. See the package documentation for the race that rules out
// os.WriteFile.
//
// Every failure ends the test through t.Fatalf, naming the step and the path,
// because a test whose fake is missing has nothing left to assert.
//
// It needs cp on PATH, which every Unix host this repository's tests run on
// carries. The staging file is removed before WriteScript returns.
func WriteScript(t testing.TB, path string, body []byte) {
	t.Helper()

	staged := path + stagedSuffix
	// 0600: the staging file is never exec'd, so it needs no execute bit, and
	// the descriptor this write holds is harmless for the same reason.
	if err := os.WriteFile(staged, body, 0o600); err != nil {
		t.Fatalf("fakeexec: writing the staging file for %s: %v", path, err)
	}
	// Cleared first so that cp always creates a fresh inode. Over an existing
	// file cp truncates and rewrites it in place, and that inode may be one a
	// descriptor already reaches — or, over a symbolic link, somebody else's.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("fakeexec: clearing %s before copying into place: %v", path, err)
	}
	if out, err := exec.Command("cp", staged, path).CombinedOutput(); err != nil { //nolint:gosec // test support only: cp on paths the calling test chose, with no shell
		t.Fatalf("fakeexec: copying %s into place: %v: %s", path, err, out)
	}
	// By path, which opens no descriptor. cp gave the copy the staging file's
	// 0600 less the umask, so the execute bits are set here.
	if err := os.Chmod(path, scriptMode); err != nil {
		t.Fatalf("fakeexec: making %s executable: %v", path, err)
	}
	if err := os.Remove(staged); err != nil {
		t.Fatalf("fakeexec: removing the staging file for %s: %v", path, err)
	}
}
