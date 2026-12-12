// Tests that a race-instrumented server says at startup that its media
// children run without their address-space ceiling, and that any other build
// says nothing of the kind (#17).
//
// Placement note: this file is `package main`, for the reason main_test.go
// gives — a main package cannot be imported, so only an internal test can
// reach run. It boots run through main_test.go's startServer.
//
// A file of its own, numbered from 1 rather than continuing main_test.go's
// sequence, for the reason warnaboutconfiguration_test.go gives: the subject
// decides the sequence.
//
// Scenarios:
//  1. a boot logs exactly one WARN record naming the race-instrumented build
//     when memlimit.RaceBuild is true, and none when it is false — checks: the
//     number of JSON log records whose level is WARN and whose msg contains
//     raceBuildWarning, the number of records of any level whose msg contains
//     it, and run's return value. Each build checks only its own half, so
//     `make test` and `make test-race` together cover both. Boots with no
//     library roots, so no ffprobe or ffmpeg is needed
//
// Out of scope:
//   - Whether Dispatch really skips the ceiling in a -race build: that is
//     internal/memlimit's racebuild_test.go.
package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// raceBuildWarning is the substring the startup warning about a
// race-instrumented build must carry in its msg: what makes the build
// different, so an operator who sees it knows which binary is running.
const raceBuildWarning = "race-instrumented build"

// TestRunWarnsAboutRaceBuild covers scenario 1 in the file header.
func TestRunWarnsAboutRaceBuild(t *testing.T) {
	// Attributes checked: the count of WARN records whose msg contains
	// raceBuildWarning, the count of records of any level that do, and run's
	// return value.
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	server := startServer(t, ctx,
		"--http-addr", "127.0.0.1:0",
		"--data-dir", filepath.Join(t.TempDir(), "data"),
		"--log-format", "json",
	)

	// Stopped before the log is read, so every record startup emits — before
	// or after the listener was bound — is in it.
	cancel()
	select {
	case err := <-server.done:
		if err != nil {
			t.Errorf("run() = %v after cancellation, want nil", err)
		}
	case <-time.After(shutdownTimeout + 10*time.Second):
		t.Fatalf("run() did not return within the shutdown budget (stderr: %s)", server.stderr.String())
	}

	logged := server.stderr.String()
	var warnings, mentions int
	for line := range strings.Lines(logged) {
		// record holds the two fields of a JSON log record this scenario reads.
		var record struct {
			// Level is the record's level, "WARN" for a warning.
			Level string `json:"level"`
			// Msg is the record's message.
			Msg string `json:"msg"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not a JSON record: %v", line, err)
		}
		if !strings.Contains(record.Msg, raceBuildWarning) {
			continue
		}
		mentions++
		if record.Level == "WARN" {
			warnings++
		}
	}

	want := 0
	if memlimit.RaceBuild {
		want = 1
	}
	if warnings != want || mentions != want {
		t.Errorf("the log carries %d WARN records and %d records in all mentioning %q, want %d of each "+
			"(memlimit.RaceBuild = %t): a -race build runs ffprobe and ffmpeg without their address-space "+
			"ceiling and must say so once, and any other build must not claim it does:\n%s",
			warnings, mentions, raceBuildWarning, want, memlimit.RaceBuild, logged)
	}
}
