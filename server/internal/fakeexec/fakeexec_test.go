// Tests for internal/fakeexec.WriteScript, the helper that puts a stand-in
// executable on disk for a test to exec.
//
// The concern is issue #739: a script written with os.WriteFile and then
// exec'd can fail with ETXTBSY on Linux, because a fork running in parallel
// inherits the write descriptor until its own exec closes it, and execve
// refuses an inode some process still holds open for writing.
//
// Scenarios:
//
//	A. a written script holds exactly the body, is mode 0755 and runs — checks
//	   the file contents, the permission bits, and the stdout of exec'ing it
//	B. no staging file is left behind — checks that the directory holds only
//	   the one name WriteScript was given
//	C. a path in a directory that does not exist fails the test — checks that
//	   Fatalf was called, that WriteScript did not return normally, and that
//	   the message names the path
//	D. exec'ing a fresh script while other goroutines fork never fails with
//	   ETXTBSY (Linux only) — checks, per iteration, that the exec error, if
//	   any, does not unwrap to syscall.ETXTBSY
//
// Out of scope:
//   - That the staged name is exactly path + ".staged": an implementation
//     detail; B already pins that nothing extra survives.
//   - A portable stand-in for D: whether this process ever held a write
//     descriptor on the exec'd inode is not observable after the fact, and only
//     Linux reports the race as ETXTBSY.
package fakeexec_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
)

// okScript is a script whose only effect is printing "ok", so a run of it
// proves both that it exec'd and that its body is the one written.
var okScript = []byte("#!/bin/sh\necho ok\n")

// skipWithoutShell skips t where /bin/sh scripts cannot run.
func skipWithoutShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts do not exec on windows")
	}
}

// TestWriteScriptWritesRunnableFile covers scenarios A and B in the file
// header.
func TestWriteScriptWritesRunnableFile(t *testing.T) {
	t.Parallel()
	skipWithoutShell(t)

	// cases lists the bodies to write; each is run and its stdout compared.
	cases := []struct {
		// name is the subtest name.
		name string
		// body is what WriteScript is given.
		body []byte
		// wantStdout is what running the written script prints.
		wantStdout string
	}{
		{name: "echo ok", body: okScript, wantStdout: "ok\n"},
		{name: "silent", body: []byte("#!/bin/sh\nexit 0\n"), wantStdout: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "ffmpeg")

			fakeexec.WriteScript(t, path, tc.body)

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			if !bytes.Equal(got, tc.body) {
				t.Errorf("contents = %q, want %q", got, tc.body)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat %s: %v", path, err)
			}
			if perm := info.Mode().Perm(); perm != 0o755 {
				t.Errorf("mode = %o, want 755", perm)
			}

			out, err := exec.Command(path).Output()
			if err != nil {
				t.Fatalf("running %s: %v", path, err)
			}
			if string(out) != tc.wantStdout {
				t.Errorf("stdout = %q, want %q", out, tc.wantStdout)
			}

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("listing %s: %v", dir, err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if len(names) != 1 || names[0] != "ffmpeg" {
				t.Errorf("directory holds %q, want only [ffmpeg]", names)
			}
		})
	}
}

// recordingTB is a testing.TB whose Fatalf records its message and stops the
// calling goroutine instead of failing the real test, so a test can assert on
// WriteScript's failure path.
type recordingTB struct {
	testing.TB
	// fatal is the formatted message of the last Fatalf call, empty if none.
	fatal string
	// fataled reports whether Fatalf was called.
	fataled bool
}

// Helper does nothing; the recording TB has no output to attribute.
func (r *recordingTB) Helper() {}

// Fatalf records the formatted message and ends the calling goroutine, as
// testing.T's Fatalf does.
func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fataled = true
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// TestWriteScriptFailsTheTest covers scenario C in the file header.
func TestWriteScriptFailsTheTest(t *testing.T) {
	t.Parallel()

	// cases lists paths WriteScript cannot write.
	cases := []struct {
		// name is the subtest name.
		name string
		// path builds the unwritable path under a fresh temp dir.
		path func(dir string) string
	}{
		{
			name: "missing parent directory",
			path: func(dir string) string { return filepath.Join(dir, "missing", "ffmpeg") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := tc.path(t.TempDir())
			rec := &recordingTB{TB: t}
			returned := false

			done := make(chan struct{})
			go func() {
				defer close(done)
				fakeexec.WriteScript(rec, path, okScript)
				returned = true
			}()
			<-done

			if !rec.fataled {
				t.Fatalf("WriteScript(%q) did not call Fatalf", path)
			}
			if returned {
				t.Errorf("WriteScript returned normally after Fatalf")
			}
			if !strings.Contains(rec.fatal, path) {
				t.Errorf("Fatalf message %q does not name %q", rec.fatal, path)
			}
		})
	}
}

// TestWriteScriptSurvivesConcurrentForks covers scenario D in the file header.
// It is the scenario that fails against a plain os.WriteFile on Linux, and the
// only OS where the race surfaces as ETXTBSY.
func TestWriteScriptSurvivesConcurrentForks(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("ETXTBSY from a forked child holding a write fd is a Linux behaviour; GOOS is %s", runtime.GOOS)
	}
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("no true binary to fork: %v", err)
	}

	// cases sizes the race: how many goroutines fork, and how many scripts are
	// written and exec'd against them.
	cases := []struct {
		// name is the subtest name.
		name string
		// forkers is the number of goroutines exec'ing true in a loop.
		forkers int
		// iterations is the number of scripts written and run.
		iterations int
	}{
		{name: "eight forkers, two hundred scripts", forkers: 8, iterations: 200},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stop := make(chan struct{})
			var wg sync.WaitGroup
			for range tc.forkers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						select {
						case <-stop:
							return
						default:
						}
						_ = exec.Command(truePath).Run()
					}
				}()
			}
			defer wg.Wait()
			defer close(stop)

			busy := 0
			for i := range tc.iterations {
				path := filepath.Join(dir, fmt.Sprintf("ffmpeg-%d", i))
				fakeexec.WriteScript(t, path, okScript)
				err := exec.Command(path).Run()
				if errors.Is(err, syscall.ETXTBSY) {
					busy++
				}
			}
			if busy > 0 {
				t.Errorf("%d of %d exec calls failed with ETXTBSY", busy, tc.iterations)
			}
		})
	}
}
