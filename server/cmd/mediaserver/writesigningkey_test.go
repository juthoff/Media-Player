// Tests for writeSigningKey, the create-and-rename that puts a generated
// signing key on disk.
//
// A file of its own, and driven directly rather than through resolveSigningKey.
// Two of the three scenarios cannot be reached from there at all: the sweep runs
// before a key is written and leaves nothing behind for the caller to observe,
// and a directory standing at the key path is refused by openSigningKey long
// before anything would be written over it. Testing them through the caller
// would mean asserting on a warning about a step that never ran.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run.
//
// Nothing here renders a key into a failure message, which is signingkey_test.go's
// rule and holds for the same reason: a t.Errorf carrying a live signing key puts
// a working credential into CI output, where it outlives the process that
// generated it by however long the log is kept.
//
// Scenarios:
//  1. a key is persisted at owner-only permissions — checks: the returned
//     error, that the file's contents are byte-for-byte what was handed over,
//     its permission bits, and that no temporary file was left beside it
//  2. temporary files an earlier crashed boot left are collected, and their
//     neighbours are not — checks: that both staged stream-signing-*.key files
//     are gone, that an unrelated file and an operator's own backup are
//     untouched, and that the new key still landed
//  3. a directory standing where the key file goes is reported and leaves
//     nothing behind — checks: that an error came back naming the step that
//     failed, that neither path is repeated inside it, that the directory is
//     still a directory, and that the temporary file was removed on the way out
//
// Out of scope:
//   - The four writes between os.CreateTemp and os.Rename that can fail on their
//     own — the fchmod, the write, the fsync and the close. Each operates on a
//     descriptor this function has just created in a directory it has just
//     proved writable, so reaching one needs a filesystem fault (ENOSPC, EIO)
//     that no portable staging can produce and that writeSigningKey offers no
//     seam to inject. Named rather than left silent: writeSigningKey's error
//     returns from tmp.Chmod, tmp.Write, tmp.Sync and the final tmp.Close.
//   - A data directory that cannot be created or cannot be written into. Both
//     need a mode the test process must not already be able to ignore, so they
//     are in signingkey_unix_test.go behind a build tag and a root check.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// leftoverKeyTemporaries returns every stream-signing-*.key still in dir.
//
// The shape writeSigningKey creates before renaming, and therefore the shape
// nothing may be left at once it has returned — on the path that succeeded
// because the rename consumed it, and on every path that failed because the
// deferred removal took it. One of those files holds live key material.
func leftoverKeyTemporaries(t *testing.T, dir string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, signingKeyTempPattern))
	if err != nil {
		t.Fatalf("globbing %s in %s: %v", signingKeyTempPattern, dir, err)
	}
	return matches
}

// TestWriteSigningKey covers persisting a generated key. See the file header for
// the scenario list.
func TestWriteSigningKey(t *testing.T) {
	t.Parallel()

	t.Run("a key is persisted at owner-only permissions", func(t *testing.T) {
		// Attributes checked: the returned error, the file's contents and
		// permission bits, and that no temporary file survived.
		t.Parallel()

		// The data directory does not exist yet, which is what a fresh install
		// looks like: writeSigningKey creates it itself rather than depending on
		// storage.Open having gone first.
		dir := filepath.Join(t.TempDir(), "data")
		path := filepath.Join(dir, signingKeyFile)
		key := generateSigningKey()

		if err := writeSigningKey(path, key); err != nil {
			t.Fatalf("writeSigningKey() = %v, want nil", err)
		}

		if got := readKeyFile(t, path); !bytes.Equal(got, key) {
			t.Errorf("the persisted key is %d bytes and differs from the %d handed over; the next "+
				"boot would sign with something this one never issued a URL under", len(got), len(key))
		}
		if got := keyFileMode(t, path); got != signingKeyFileMode {
			t.Errorf("the key file is %#o, want %#o — it is a credential, so nobody but the owner "+
				"reads it, including the group dataDirMode still lets onto the directory",
				got, signingKeyFileMode)
		}
		if left := leftoverKeyTemporaries(t, dir); len(left) != 0 {
			t.Errorf("%v survived a successful write; the rename is what consumes the temporary "+
				"file, and one left behind holds a live key nothing owns", left)
		}
	})

	t.Run("temporary files an earlier crashed boot left are collected, and their neighbours are not", func(t *testing.T) {
		// Attributes checked: that both staged temporaries are gone, that the
		// two neighbours are untouched, and that the new key landed.
		t.Parallel()

		// A power cut or a SIGKILL between the create and the rename runs no
		// deferred call, so this function's own cleanup cannot reach the residue
		// of the process that died. Without the sweep every crashed boot would
		// leave another orphan holding real key material, unowned and never
		// collected.
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, dataDirMode); err != nil {
			t.Fatalf("creating the data directory: %v", err)
		}
		orphans := []string{"stream-signing-123456.key", "stream-signing-abcdef.key"}
		// Neither of these is the shape this function creates. index.db is the
		// index sitting in the same directory; the .old is what an operator does
		// by hand before replacing a key, and losing it to a boot-time sweep
		// would be the server destroying somebody's backup of a credential.
		neighbours := map[string]string{
			"index.db":                 "not a key",
			"stream-signing.key.old":   "an operator's own copy",
			"stream-signing.key.other": "another one",
		}
		for _, name := range orphans {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("half a key"), 0o600); err != nil {
				t.Fatalf("staging %s: %v", name, err)
			}
		}
		for name, contents := range neighbours {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatalf("staging %s: %v", name, err)
			}
		}

		path := filepath.Join(dir, signingKeyFile)
		key := generateSigningKey()
		if err := writeSigningKey(path, key); err != nil {
			t.Fatalf("writeSigningKey() = %v, want nil", err)
		}

		for _, name := range orphans {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				t.Errorf("%s is still in the data directory; nothing else ever collects a key file "+
					"a dead process left half written", name)
			}
		}
		for name, contents := range neighbours {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Errorf("os.ReadFile(%s) = %v, want it untouched: the sweep takes only what this "+
					"function itself creates", name, err)
				continue
			}
			if string(got) != contents {
				t.Errorf("%s reads %q, want %q unchanged", name, got, contents)
			}
		}
		if got := readKeyFile(t, path); !bytes.Equal(got, key) {
			t.Errorf("the persisted key is %d bytes and differs from the %d handed over",
				len(got), len(key))
		}
		if left := leftoverKeyTemporaries(t, dir); len(left) != 0 {
			t.Errorf("%v survived; the sweep runs before the create, so what is left afterwards "+
				"is this call's own temporary file", left)
		}
	})

	t.Run("a directory standing where the key file goes is reported and leaves nothing behind", func(t *testing.T) {
		// Attributes checked: the returned error and the step it names, that
		// neither path is repeated inside it, that the directory survived, and
		// that no temporary file was left holding a live key.
		t.Parallel()

		// A rename is atomic within a directory and is what rules out the
		// zero-length key file a power cut would otherwise leave. What it cannot
		// do is replace a directory — so this is the one step of the sequence
		// that a state on disk, rather than a filesystem fault, can fail.
		dir := filepath.Join(t.TempDir(), "data")
		path := filepath.Join(dir, signingKeyFile)
		if err := os.MkdirAll(path, dataDirMode); err != nil {
			t.Fatalf("staging a directory where the key file goes: %v", err)
		}

		err := writeSigningKey(path, generateSigningKey())

		if err == nil {
			t.Fatal("writeSigningKey() = nil, want the rename refused: a directory is not something " +
				"a key file can replace")
		}
		if want := "moving the signing key into place"; !strings.Contains(err.Error(), want) {
			t.Errorf("writeSigningKey() = %v, want it to name the step that failed (%q) — the four "+
				"steps before it fail differently and are fixed differently", err, want)
		}
		// os.Rename fails with an *os.LinkError naming both paths, and the
		// caller already logs the key path in its own attribute. withoutPath is
		// what keeps the line from carrying it a second time.
		if got := err.Error(); strings.Contains(got, path) || strings.Contains(got, dir) {
			t.Errorf("writeSigningKey() = %v, want neither %s nor %s inside it: the warning that "+
				"reports this already carries the path in an attribute of its own", err, path, dir)
		}

		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			t.Errorf("os.Stat(%s) = %v, %v, want the directory still there: a failed write leaves "+
				"what it found alone", path, info, statErr)
		}
		if left := leftoverKeyTemporaries(t, dir); len(left) != 0 {
			t.Errorf("%v survived a failed write; on every error return that file is holding a "+
				"live key that must not be left behind", left)
		}
	})
}
