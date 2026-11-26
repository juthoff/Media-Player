//go:build unix

// Internal tests for writeScript, the seam WriteScript delegates to, which
// execs a warm-up script once on the final inode before copying the body over
// it in place.
//
// The concern is issue #994: on macOS the first exec of a freshly created
// inode pays a security assessment of 134-279 ms, against 4-8 ms for every
// later exec of the same inode, and the cost follows the inode, not its
// contents. A fake ffprobe or ffmpeg first exec'd inside a code path's 10 s
// self-check deadline blows that deadline under load. Paying the first exec
// inside writeScript, on the inode the test will exec, moves the cost out of
// the deadline.
//
// Scenarios:
//
//  1. the warm-up runs exactly once and the body does not run before
//     writeScript returns — checks the contents of a log both scripts append
//     to: "warm\n" after writeScript, "warm\nbody\n" after one exec of path
//  2. the warmed inode is the final file — checks that the inode number the
//     warm-up recorded with ls -i equals os.Stat(path)'s Stat_t.Ino
//  3. the WriteScript contract holds through the seam — checks the file
//     contents equal body, the permission bits are 0755, and the directory
//     holds only path's base name
//  4. a failing step fails the test — for a warm-up that exits non-zero, a
//     path occupied by a non-empty directory, a warm-up staging name occupied
//     by a directory, and a warm-up that deletes the body's or its own staging
//     file, checks that Fatalf was called, that writeScript did not return
//     normally, and that the message names path and the failed step
//
// Out of scope:
//   - chmod failing after cp, and removing the body's staging file failing:
//     neither can be provoked without injecting faults into cp or the file
//     system between two adjacent calls.
//   - The macOS assessment latency itself: it depends on the host's load and
//     security configuration, so a timing assertion would be flaky; scenario 2
//     pins the mechanism the speed-up rests on.
//   - The staging names: an implementation detail; scenario 3 pins that
//     nothing extra survives.
package fakeexec

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// shQuote wraps s in single quotes for a /bin/sh script, so a temp dir path
// with spaces or metacharacters stays one word.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// TestWriteScriptWarmsUpOnceBeforeBody covers scenario 1 in the file header.
func TestWriteScriptWarmsUpOnceBeforeBody(t *testing.T) {
	t.Parallel()

	// cases lists the target names to write; each is checked the same way.
	cases := []struct {
		// name is the subtest name.
		name string
		// base is the file name of the script within the temp dir.
		base string
	}{
		{name: "ffprobe", base: "ffprobe"},
		{name: "ffmpeg", base: "ffmpeg"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, tc.base)
			logPath := filepath.Join(t.TempDir(), "run.log")
			warmUp := []byte("#!/bin/sh\necho warm >> " + shQuote(logPath) + "\n")
			body := []byte("#!/bin/sh\necho body >> " + shQuote(logPath) + "\n")

			writeScript(t, path, body, warmUp)

			if got := readLog(t, logPath); got != "warm\n" {
				t.Errorf("log after writeScript = %q, want %q", got, "warm\n")
			}

			if out, err := exec.Command(path).CombinedOutput(); err != nil {
				t.Fatalf("running %s: %v: %s", path, err, out)
			}
			if got := readLog(t, logPath); got != "warm\nbody\n" {
				t.Errorf("log after one exec = %q, want %q", got, "warm\nbody\n")
			}
		})
	}
}

// readLog returns the contents of the log at path, or "" if no script has
// written it yet.
func readLog(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(got)
}

// TestWriteScriptWarmsTheFinalInode covers scenario 2 in the file header.
func TestWriteScriptWarmsTheFinalInode(t *testing.T) {
	t.Parallel()

	// cases lists the bodies copied over the warmed inode.
	cases := []struct {
		// name is the subtest name.
		name string
		// body is what writeScript is given as the final contents.
		body []byte
	}{
		{name: "short body", body: []byte("#!/bin/sh\necho ok\n")},
		{name: "body longer than the warm-up", body: []byte("#!/bin/sh\n" + strings.Repeat("# padding\n", 200) + "echo ok\n")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "ffprobe")
			inodePath := filepath.Join(t.TempDir(), "inode")
			warmUp := []byte("#!/bin/sh\nls -i \"$0\" > " + shQuote(inodePath) + "\n")

			writeScript(t, path, tc.body, warmUp)

			recorded, err := os.ReadFile(inodePath)
			if err != nil {
				t.Fatalf("reading the inode the warm-up recorded: %v", err)
			}
			fields := strings.Fields(string(recorded))
			if len(fields) == 0 {
				t.Fatalf("warm-up recorded %q, want ls -i output", recorded)
			}
			warmed, err := strconv.ParseUint(fields[0], 10, 64)
			if err != nil {
				t.Fatalf("parsing inode from %q: %v", recorded, err)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat %s: %v", path, err)
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				t.Fatalf("stat %s: Sys() is %T, want *syscall.Stat_t", path, info.Sys())
			}
			if final := uint64(st.Ino); final != warmed {
				t.Errorf("final inode = %d, warmed inode = %d, want equal", final, warmed)
			}
		})
	}
}

// TestWriteScriptSeamKeepsContract covers scenario 3 in the file header.
func TestWriteScriptSeamKeepsContract(t *testing.T) {
	t.Parallel()

	// cases lists body and warm-up pairs; the file must end up holding body.
	cases := []struct {
		// name is the subtest name.
		name string
		// body is the final contents writeScript is given.
		body []byte
		// warmUp is the script exec'd once before body is copied in.
		warmUp []byte
	}{
		{name: "default warm-up", body: []byte("#!/bin/sh\necho ok\n"), warmUp: warmUpScript},
		{name: "body shorter than warm-up", body: []byte("#!/bin/sh\n"), warmUp: []byte("#!/bin/sh\n# a warm-up longer than the body\nexit 0\n")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "ffmpeg")

			writeScript(t, path, tc.body, tc.warmUp)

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

// internalRecordingTB is a testing.TB whose Fatalf records its message and
// stops the calling goroutine instead of failing the real test, so a test can
// assert on writeScript's failure path. It is a deliberate copy of recordingTB
// in fakeexec_test.go: sharing one would need it in a separate untagged
// internal _test.go file, because this file is unix-tagged, and the type is
// small enough that the duplication costs less than the extra file.
type internalRecordingTB struct {
	testing.TB
	// fatal is the formatted message of the last Fatalf call, empty if none.
	fatal string
	// fataled reports whether Fatalf was called.
	fataled bool
}

// Helper does nothing; the recording TB has no output to attribute.
func (r *internalRecordingTB) Helper() {}

// Fatalf records the formatted message and ends the calling goroutine, as
// testing.T's Fatalf does.
func (r *internalRecordingTB) Fatalf(format string, args ...any) {
	r.fataled = true
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// TestWriteScriptFailureFailsTheTest covers scenario 4 in the file header.
func TestWriteScriptFailureFailsTheTest(t *testing.T) {
	t.Parallel()

	// cases lists ways one step of writeScript fails, each provoked through the
	// file system or through the warm-up the seam accepts.
	cases := []struct {
		// name is the subtest name.
		name string
		// setup prepares the temp dir before writeScript runs; nil for none.
		setup func(t *testing.T, path string)
		// warmUp builds the warm-up script for the target path.
		warmUp func(path string) []byte
		// wantStep is the text naming the failed step in the Fatalf message.
		wantStep string
	}{
		{
			name:     "warm-up exits 3",
			warmUp:   func(string) []byte { return []byte("#!/bin/sh\nexit 3\n") },
			wantStep: "warming up",
		},
		{
			name: "path is a non-empty directory",
			setup: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatalf("creating directory %s: %v", path, err)
				}
				if err := os.WriteFile(filepath.Join(path, "occupant"), nil, 0o600); err != nil {
					t.Fatalf("filling directory %s: %v", path, err)
				}
			},
			warmUp:   func(string) []byte { return warmUpScript },
			wantStep: "clearing",
		},
		{
			name: "warm-up staging name is a directory",
			setup: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Mkdir(path+warmUpSuffix, 0o700); err != nil {
					t.Fatalf("creating directory %s: %v", path+warmUpSuffix, err)
				}
			},
			warmUp:   func(string) []byte { return warmUpScript },
			wantStep: "writing the warm-up staging file",
		},
		{
			name: "body staging file vanishes during the warm-up",
			warmUp: func(path string) []byte {
				return []byte("#!/bin/sh\nrm " + shQuote(path+stagedSuffix) + "\n")
			},
			wantStep: "copying",
		},
		{
			name: "warm-up staging file vanishes during the warm-up",
			warmUp: func(path string) []byte {
				return []byte("#!/bin/sh\nrm " + shQuote(path+warmUpSuffix) + "\n")
			},
			wantStep: "removing the warm-up staging file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "ffprobe")
			if tc.setup != nil {
				tc.setup(t, path)
			}
			rec := &internalRecordingTB{TB: t}
			returned := false

			done := make(chan struct{})
			go func() {
				defer close(done)
				writeScript(rec, path, []byte("#!/bin/sh\necho ok\n"), tc.warmUp(path))
				returned = true
			}()
			<-done

			if !rec.fataled {
				t.Fatalf("writeScript(%q) did not call Fatalf", path)
			}
			if returned {
				t.Errorf("writeScript returned normally after Fatalf")
			}
			if !strings.Contains(rec.fatal, path) {
				t.Errorf("Fatalf message %q does not name %q", rec.fatal, path)
			}
			if !strings.Contains(rec.fatal, tc.wantStep) {
				t.Errorf("Fatalf message %q does not name the step %q", rec.fatal, tc.wantStep)
			}
		})
	}
}
