//go:build unix

// Tests for what resolveSigningKey does when the data directory cannot be
// created.
//
// A separate file, and build-tagged, because staging the condition means taking
// write permission away from a directory — and on Windows a permission bit is
// not what decides whether os.MkdirAll succeeds, so the same setup would leave
// the scenario silently testing the ordinary first run. The rest of the failure
// states a key file can be in are staged with portable calls and live in
// signingkey_test.go.
//
// It is also the one scenario in this package that the test process can be too
// privileged to reach: root ignores the mode, MkdirAll succeeds, and the key is
// persisted. That is skipped rather than worked around, because a container
// running the server as root is a real deployment and the branch below is one it
// genuinely cannot enter.
//
// Package main: see main_test.go, which records why this directory's tests
// cannot be an external package.
//
// Scenarios:
//  11. a data directory that cannot be written yields an in-memory key, warning
//     — checks: the warning text and its path attribute, that the warning names
//     the consequence for URLs issued before a restart, that
//     streaming.NewSigner accepts the returned key, and that nothing was
//     created at the key path
//
// Out of scope:
//   - A data directory that exists but cannot be written into, as opposed to one
//     that cannot be created. Both fail inside writeSigningKey and reach the
//     same warning through the same branch; staging the second would buy a
//     second path to one assertion.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveSigningKeyUnwritableDataDir covers the data directory refusing to
// be created. See scenario 11 in the file header.
func TestResolveSigningKeyUnwritableDataDir(t *testing.T) {
	// Attributes checked: the warning text and its path attribute, that the
	// warning names the consequence, that streaming.NewSigner accepts the
	// returned key, and that nothing exists at the key path.
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("running as root, which ignores the directory mode this scenario is staged with")
	}

	// The data directory itself is never created; its parent is made
	// owner-readable and owner-executable but not writable, so os.MkdirAll fails
	// with EACCES before a temporary file is ever opened. A mode on the data
	// directory would test a different branch of writeSigningKey and reach the
	// same warning.
	logger, logged := signingKeyLogger()
	cfg := signingKeyConfig(t, "")
	parent := filepath.Dir(cfg.Data.Dir)
	if parent == cfg.Data.Dir || parent == string(os.PathSeparator) {
		// Guards against signingKeyConfig ever stopping nesting the data directory
		// inside a temporary one, which would leave this chmodding something it
		// does not own.
		t.Fatalf("the data directory %s has no temporary parent to take permission from", cfg.Data.Dir)
	}
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatalf("taking write permission off %s: %v", parent, err)
	}
	// Restored before the test framework removes the tree. t.TempDir's cleanup
	// reports a removal failure as a test failure, and a directory nobody can
	// write into is one nothing can be unlinked from.
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Errorf("restoring write permission on %s: %v", parent, err)
		}
	})

	key := resolveSigningKey(t.Context(), logger, cfg)

	if !strings.Contains(logged.String(), "could not be persisted") {
		t.Errorf("the log is %s, want it to report a key it could not persist", logged.String())
	}
	if !strings.Contains(logged.String(), cfg.SigningKeyPath()) {
		t.Errorf("the log is %s, want it to name %s", logged.String(), cfg.SigningKeyPath())
	}
	// The consequence rather than the errno is what an operator can act on: this
	// server plays everything now and hands out URLs that die at the next
	// restart, which is a state worth fixing but not worth panicking about.
	if want := "stop working when it restarts"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q — an operator told only that a write failed does "+
			"not know whether playback works", logged.String(), want)
	}

	if err := signable(key); err != nil {
		t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: a data directory that "+
			"cannot be written must cost URLs at the next restart, not playback now", err)
	}
	if _, err := os.Stat(cfg.SigningKeyPath()); err == nil {
		t.Errorf("something exists at %s, want nothing: the write is what failed", cfg.SigningKeyPath())
	}
}
