// Tests that a boot announces itself with one record naming the build it is
// running: the version-control revision the binary was built from, and whether
// the tree it was built from had uncommitted changes.
//
// Placement note: this file is `package main`, for the reason main_test.go
// gives — a main package cannot be imported, so only an internal test can
// reach run. It boots run through main_test.go's startServer, as
// racebuild_test.go does.
//
// A file of its own, numbered from 1 rather than continuing main_test.go's
// sequence, for the reason warnaboutconfiguration_test.go gives: the subject
// decides the sequence.
//
// Scenarios:
//  1. a boot logs exactly one INFO record whose msg is "starting", carrying a
//     "revision" and a "modified" attribute — checks: the number of JSON log
//     records whose msg is startingMessage, that record's level, the presence
//     of each of the two keys, and run's return value. Boots with no library
//     roots, so no ffprobe or ffmpeg is needed
//
// Out of scope:
//   - The values of revision and modified. They come from the build
//     information the toolchain embeds, which differs between `go test`, a
//     developer's `go build` and the release pipeline, and in a test binary may
//     carry no version-control stamp at all; the scenario pins that the keys
//     are always there, so an operator's log always says which build it was.
//   - Where in startup the record falls relative to the other lines: nothing
//     about the order is specified.
package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startingMessage is the msg of the record a boot announces itself with.
const startingMessage = "starting"

// TestRunLogsStarting covers scenario 1 in the file header.
func TestRunLogsStarting(t *testing.T) {
	// Attributes checked: the count of records whose msg is startingMessage,
	// that record's level, whether it carries the keys revision and modified,
	// and run's return value.
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	server := startServer(t, ctx,
		"--http-addr", "127.0.0.1:0",
		"--data-dir", filepath.Join(t.TempDir(), "data"),
		"--log-format", "json",
	)

	// Stopped before the log is read, so every record startup emits is in it.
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
	var starting []map[string]any
	for line := range strings.Lines(logged) {
		record := map[string]any{}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not a JSON record: %v", line, err)
		}
		if record["msg"] == startingMessage {
			starting = append(starting, record)
		}
	}

	if len(starting) != 1 {
		t.Fatalf("the log carries %d records whose msg is %q, want 1 — a boot names the build it is "+
			"running once, so an operator reading the log knows which binary wrote the rest:\n%s",
			len(starting), startingMessage, logged)
	}
	record := starting[0]
	if record["level"] != "INFO" {
		t.Errorf("the %q record is at level %v, want INFO", startingMessage, record["level"])
	}
	for _, key := range []string{"revision", "modified"} {
		if _, ok := record[key]; !ok {
			t.Errorf("the %q record carries no %q attribute, want one — got %v", startingMessage, key, record)
		}
	}
}
