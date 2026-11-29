//go:build unix

// Tests for the one outcome the descriptor self-check has that says nothing
// about ffprobe or ffmpeg at all: a check this process could not stage.
//
// runDescriptorSelfCheck has to create a throwaway file before it can hand
// anything to a child at /dev/fd/3. When that fails, the deployment was never
// asked the question — so the answer is neither "the binary can open the
// operand" nor "it cannot", and treating it as a rejection would turn a
// read-only or missing temporary directory into a boot failure. What happens
// instead is the rule resolveTrampolineSelf states for its own degradation:
// proceed, and log, because #324's protection is now silently withdrawn and the
// log line is the only signal an operator gets.
//
// Staged by pointing TMPDIR at a directory that is not there, which is what
// os.TempDir reads on every unix and what os.CreateTemp joins its pattern onto.
// That is a process-wide setting, so these scenarios are deliberately not
// parallel — t.Setenv enforces it, and Go's own runner keeps every parallel test
// in this binary from starting until the sequential ones have finished.
//
// Package media, not media_test: all three subjects are unexported.
//
// Scenarios:
//  1. runDescriptorSelfCheck reports a check it could not stage — checks: that
//     the error unwraps to errDescriptorCheckNotStaged, that timedOut is false,
//     that it names what it was trying to do, and that the binary was never
//     started
//  2. verifyProbeDescriptor lets construction proceed and says so — checks: that
//     the returned error is nil, and that the log carries the withdrawn check
//  3. verifyExtractDescriptor does the same for ffmpeg — checks: the same two
//
// Out of scope:
//   - The other two staging failures in runDescriptorSelfCheck, writing the
//     four bytes and rewinding the file. A rewind of a fresh regular file
//     opened O_RDWR has no failure mode to stage, and reaching the write needs a
//     process-wide RLIMIT_FSIZE or a filesystem with no space left — the first
//     would race every other test in this binary and the second cannot be built
//     without root. Both return the same wrapped errDescriptorCheckNotStaged
//     with timedOut false that scenario 1 already pins the callers' handling of.
package media

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unstageableTempDir points TMPDIR at a directory that does not exist, for the
// remainder of the calling test, and returns nothing: what matters is the
// setting, not the path.
//
// The directory named is inside the test's own temporary tree and simply never
// created, so nothing outside this test can be affected by it and no cleanup of
// its own is needed.
func unstageableTempDir(t *testing.T) {
	t.Helper()

	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "kein-verzeichnis"))
}

// warningRecorder returns a logger and a function reading back everything it
// was told. Not synchronised: each recorder serves one sequential scenario
// (here, in finishchild_linux_test.go, and in selfchecklogger_linux_test.go's
// child process), and the checks under test log from the calling goroutine.
func warningRecorder() (*slog.Logger, func() string) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewTextHandler(buf, nil)), buf.String
}

// TestRunDescriptorSelfCheckCannotStageTheThrowawayFile covers scenario 1 in the
// file header.
func TestRunDescriptorSelfCheckCannotStageTheThrowawayFile(t *testing.T) {
	// Attributes checked: err, timedOut, the text the error renders, and whether
	// the fake recorded an argv at all.

	binary, argvPath := exitingBinary(t, "ffprobe", "", "", 0)
	unstageableTempDir(t)

	stdout, stderr, timedOut, err := runDescriptorSelfCheck(t.Context(), descriptorCheckContent,
		directBuild(binary), discardLogger(), nil)

	if !errors.Is(err, errDescriptorCheckNotStaged) {
		t.Fatalf("runDescriptorSelfCheck() = %v, want it to unwrap to errDescriptorCheckNotStaged "+
			"— it is the only thing that tells \"the deployment answered and failed\" from \"the "+
			"deployment was never asked\", and the two callers behave differently on it", err)
	}
	if timedOut {
		t.Error("runDescriptorSelfCheck() timedOut = true, want false: no deadline fired, and a " +
			"caller reading this as a timeout would reject a binary it never ran")
	}
	if !strings.Contains(err.Error(), "creating a throwaway descriptor") {
		t.Errorf("runDescriptorSelfCheck() = %v, want the message to say which step could not be "+
			"staged", err)
	}
	if len(stdout) != 0 || len(stderr) != 0 {
		t.Errorf("runDescriptorSelfCheck() stdout = %q, stderr = %q, want both empty: nothing ran",
			stdout, stderr)
	}
	if _, statErr := os.Stat(argvPath); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("the fake recorded an argv at %s, want it never to have started — the throwaway "+
			"file is staged before the exec precisely so a deployment that cannot provide one "+
			"costs no process", argvPath)
	}
}

// TestDescriptorChecksProceedWhenTheyCannotBeStaged covers scenarios 2 and 3 in
// the file header.
func TestDescriptorChecksProceedWhenTheyCannotBeStaged(t *testing.T) {
	tests := []struct {
		name string
		// binaryName is what the fake is called, and verify the check that runs
		// against it.
		binaryName string
		verify     func(t *testing.T, binary string, logger *slog.Logger) error
		// wantInLog is the wording the withdrawn check has to be logged under.
		wantInLog string
	}{
		{
			name:       "ffprobe",
			binaryName: "ffprobe",
			verify: func(t *testing.T, binary string, logger *slog.Logger) error {
				t.Helper()
				return verifyProbeDescriptor(t.Context(), binary, logger, nil)
			},
			wantInLog: "proceeding without proof ffprobe can read it",
		},
		{
			name:       "ffmpeg",
			binaryName: "ffmpeg",
			verify: func(t *testing.T, binary string, logger *slog.Logger) error {
				t.Helper()
				return verifyExtractDescriptor(t.Context(), binary, logger, nil)
			},
			wantInLog: "proceeding without proof ffmpeg can read it",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error the check returns, and what the
			// logger was told. Not parallel: the subtests share TMPDIR through
			// the process they run in.

			binary, _ := exitingBinary(t, tc.binaryName, "", "", 0)
			logger, logged := warningRecorder()
			unstageableTempDir(t)

			if err := tc.verify(t, binary, logger); err != nil {
				t.Fatalf("the descriptor check = %v, want nil — a temporary directory this "+
					"process cannot write is a fact about the container, not about %s, and "+
					"refusing to construct over it would stop a server that would otherwise "+
					"run perfectly", err, tc.binaryName)
			}
			if got := logged(); !strings.Contains(got, tc.wantInLog) {
				t.Errorf("the log recorded %q, want %q in it: this is the one outcome that "+
					"leaves #324's protection withdrawn without anything else saying so",
					got, tc.wantInLog)
			}
		})
	}
}
