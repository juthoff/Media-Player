//go:build unix

// Tests for the three states of the signing key that only a Unix filesystem can
// be put into: a data directory that cannot be created, a symbolic link standing
// where the key file should be, and a named pipe standing there instead.
//
// A separate file, and build-tagged, because staging any of them is what Windows
// does differently. A permission bit is not what decides whether os.MkdirAll
// succeeds there, and neither planting a link nor making a FIFO is something an
// unprivileged process can do, so the same setup would leave all three scenarios
// silently testing the ordinary first run. The rest of the failure states a key
// file can be in are staged with portable calls and live in signingkey_test.go.
//
// Scenario 11 is also the one scenario in this package that the test process can
// be too privileged to reach: root ignores the mode, MkdirAll succeeds, and the
// key is persisted. That is skipped rather than worked around, because a
// container running the server as root is a real deployment and the branch it
// covers is one such a deployment genuinely cannot enter.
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
//  12. a key file that is a symbolic link is refused rather than followed —
//     checks: the warning text and its path attribute, that the link's target
//     kept both its permission bits and its contents, that the key path is still
//     a link and nothing was persisted over it, that streaming.NewSigner accepts
//     the returned key, and that the returned key is not what the target holds
//  13. a named pipe at the key path costs a warning rather than the boot —
//     checks: that resolveSigningKey returns inside a deadline, the warning text
//     and its path attribute, that the pipe is still a pipe with the permission
//     bits it was staged with, that nothing was persisted over it, and that
//     streaming.NewSigner accepts the returned key
//
// Out of scope:
//   - A data directory that exists but cannot be written into, as opposed to one
//     that cannot be created. Both fail inside writeSigningKey and reach the
//     same warning through the same branch; staging the second would buy a
//     second path to one assertion.
//   - The EMLINK half of the branch scenario 12 covers. O_NOFOLLOW answers ELOOP
//     on Linux and Darwin and EMLINK on the BSDs, so no platform this project
//     builds or tests on produces the second errno; the branch matches both and
//     only the first is verified here. That half is documented as unverified
//     rather than claimed as tested, and what the scenario does assert — that the
//     link was not followed — is the part that would break either way.
//   - The chmod that fails after the open succeeded, in tightenSigningKey and in
//     internal/storage's tightenIndexFile alike. Both warn and carry on, and
//     staging one needs a file this process may open and may not chmod — which
//     means a second uid, something a test process cannot arrange and a root
//     runner would ignore if it could.
//   - The errForeignSigningKey branch, for the same reason one step further on:
//     a key file owned by another user needs a second uid to create, and chown
//     to one is a privilege the test process does not have. What the branch does
//     once entered is a warning and a generated in-memory key, which scenarios 11
//     and 12 already pin the shape of.
package main

import (
	"bytes"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/config"
)

// signingKeyDeadline bounds scenario 13. It is generous because the call it
// bounds takes microseconds when it works at all: what is being separated is
// "returned" from "never returns", not fast from slow.
const signingKeyDeadline = 5 * time.Second

// resolveWithDeadline calls resolveSigningKey on its own goroutine and fails the
// test if it has not returned in time.
//
// A regression in openSigningKey's O_NONBLOCK does not produce a wrong key, it
// produces no key at all: open(2) on a named pipe waits for a writer, no context
// cancels a syscall parked in the kernel, and the symptom is this package timing
// out ten minutes later with nothing on record about which call did it — which
// is also exactly what the server would do at boot. The deadline turns that into
// a named failure in a few seconds.
//
// The goroutine is deliberately not waited for on the failure path. It is parked
// in the kernel by then and nothing can retrieve it; the test has already said
// so.
func resolveWithDeadline(t *testing.T, logger *slog.Logger, cfg config.Config) []byte {
	t.Helper()

	// Taken on this goroutine so that the one below does nothing but the call
	// under test.
	ctx := t.Context()

	var key []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		key = resolveSigningKey(ctx, logger, cfg)
	}()

	select {
	case <-done:
	case <-time.After(signingKeyDeadline):
		t.Fatalf("resolveSigningKey() had not returned after %s: open(2) on a named pipe with no "+
			"writer waits for one, and a boot parked there is the one failure this design does not "+
			"otherwise permit", signingKeyDeadline)
	}
	return key
}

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

// TestResolveSigningKeySymlink covers a symbolic link planted where the key file
// should be. See scenario 12 in the file header.
func TestResolveSigningKeySymlink(t *testing.T) {
	// Attributes checked: the warning text and its path attribute, the target's
	// permission bits and contents afterwards, that the key path is still a
	// symbolic link and that no key was persisted, that streaming.NewSigner
	// accepts the returned key, and that the returned key is not the target's
	// contents.
	t.Parallel()

	// What a link at this path costs is not a leak of the key but a replacement
	// of it: a data directory somebody else can write into — a loose umask, a
	// bind mount from a host path — is one where a link at stream-signing.key
	// hands this server a key of their choosing, and every stream URL it will
	// ever issue is then forgeable. So the target is staged outside the data
	// directory, the way a planted one would point at something the person who
	// planted it already owns.
	const staged fs.FileMode = 0o644
	logger, logged := signingKeyLogger()
	cfg := signingKeyConfig(t, "")
	target := filepath.Join(t.TempDir(), "planted.key")
	if err := os.WriteFile(target, []byte(storedSigningKey), staged); err != nil {
		t.Fatalf("staging the link target: %v", err)
	}
	// os.WriteFile applies the process umask to the mode it is given, so the 0644
	// this scenario proves was never touched has to be set explicitly; see
	// stageKeyFile, which records the same trap.
	if err := os.Chmod(target, staged); err != nil {
		t.Fatalf("setting the link target to %#o: %v", staged, err)
	}
	// signingKeyConfig hands back a data directory that does not exist yet, which
	// is what makes "nothing was written" an assertion elsewhere. os.Symlink does
	// not create one on the way, so this scenario has to.
	if err := os.MkdirAll(cfg.Data.Dir, dataDirMode); err != nil {
		t.Fatalf("creating the data directory: %v", err)
	}
	if err := os.Symlink(target, cfg.SigningKeyPath()); err != nil {
		t.Fatalf("planting a symbolic link at the key path: %v", err)
	}

	key := resolveSigningKey(t.Context(), logger, cfg)

	// A link here is somebody's doing rather than a fault — nothing in this tree
	// ever creates one — so it is reported as its own thing, with its own
	// instruction, rather than as a file that could not be read.
	if want := "is a symbolic link and has not been followed"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q", logged.String(), want)
	}
	if !strings.Contains(logged.String(), cfg.SigningKeyPath()) {
		t.Errorf("the log is %s, want it to name %s", logged.String(), cfg.SigningKeyPath())
	}

	// The fchmod tightenSigningKey would otherwise have reached is the second
	// half of what O_NOFOLLOW buys: a chmod resolving this path again would
	// relax a file of somebody else's choosing on behalf of a server that never
	// read it.
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("os.Stat(the link target) = %v, want it still there", err)
	}
	if got := info.Mode().Perm(); got != staged {
		t.Errorf("the link target is mode %#o afterwards, want the %#o it was staged with: nothing "+
			"should have reached it at all", got, staged)
	}
	if got := readKeyFile(t, target); !bytes.Equal(got, []byte(storedSigningKey)) {
		t.Errorf("the link target is %d bytes afterwards, want the %d it was staged with",
			len(got), len(storedSigningKey))
	}

	// Still a link, and nothing written over it. The branch returns before
	// anything is created on purpose: renaming a generated key onto this path
	// would repair, in silence, the very thing the warning has just asked a
	// person to look at.
	link, err := os.Lstat(cfg.SigningKeyPath())
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the link still there", cfg.SigningKeyPath(), err)
	}
	if link.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symbolic link; removing it is a decision for whoever reads the "+
			"warning, not one this server takes for them", cfg.SigningKeyPath())
	}
	if strings.Contains(logged.String(), generatedKeyRecord) {
		t.Errorf("the log is %s, want no key persisted: what is at that path was left alone",
			logged.String())
	}

	// Playback still works for as long as this process lives, which is why the
	// refusal degrades rather than exits.
	if err := signable(key); err != nil {
		t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: a planted link must cost "+
			"the household a restart's worth of URLs, not playback", err)
	}
	// Asserted as an inequality and reported as neither value. The target holds a
	// key somebody else chose, and signing with it is the whole failure this
	// refusal exists to prevent; the returned one is live. Neither belongs in a
	// failure message.
	if bytes.Equal(key, []byte(storedSigningKey)) {
		t.Error("resolveSigningKey() returned the contents of the link's target; the server would be " +
			"signing every stream URL with a key somebody else planted")
	}
}

// TestResolveSigningKeyNamedPipe covers a named pipe standing where the key file
// should be. See scenario 13 in the file header.
func TestResolveSigningKeyNamedPipe(t *testing.T) {
	// Attributes checked: that resolveSigningKey returns inside
	// signingKeyDeadline, the warning text and its path attribute, the pipe's
	// type and permission bits afterwards, that no key was persisted, and that
	// streaming.NewSigner accepts the returned key.
	t.Parallel()

	// This is the one failure resolveSigningKey's design does not otherwise
	// permit. Every other state degrades to a key held in memory and a warning,
	// but open(2) on a FIFO with no writer waits for one, and a boot parked in
	// that syscall never reaches the point where anything is logged at all — no
	// context cancels it, no timeout in the server covers it, and the household
	// gets a server that is neither up nor down. O_NONBLOCK is what makes the open
	// return, and the IsRegular gate after it is what turns the result into an
	// error the caller already has a branch for.
	//
	// The mode is set explicitly after mkfifo because mkfifo's argument is masked
	// by the process umask exactly as os.WriteFile's is; see stageKeyFile. A mode
	// of 0600 afterwards would say tightenSigningKey had reached something that is
	// not a key.
	const staged fs.FileMode = 0o666
	logger, logged := signingKeyLogger()
	cfg := signingKeyConfig(t, "")
	if err := os.MkdirAll(cfg.Data.Dir, dataDirMode); err != nil {
		t.Fatalf("creating the data directory: %v", err)
	}
	if err := syscall.Mkfifo(cfg.SigningKeyPath(), uint32(staged)); err != nil {
		t.Fatalf("staging a named pipe at the key path: %v", err)
	}
	if err := os.Chmod(cfg.SigningKeyPath(), staged); err != nil {
		t.Fatalf("setting the staged pipe to %#o: %v", staged, err)
	}

	key := resolveWithDeadline(t, logger, cfg)

	// Reported as a file that could not be read rather than as its own kind of
	// event. A pipe here is not a key and never was, and the instruction to
	// whoever reads the line — look at what is at that path — is the same one an
	// unreadable file gets.
	if !strings.Contains(logged.String(), "could not be read") {
		t.Errorf("the log is %s, want it to report a key it could not read", logged.String())
	}
	if !strings.Contains(logged.String(), cfg.SigningKeyPath()) {
		t.Errorf("the log is %s, want it to name %s", logged.String(), cfg.SigningKeyPath())
	}

	// Left exactly as it is, like every other path this function refuses.
	// Renaming a generated key over it would repair, in silence, the very thing
	// the warning has just asked a person to look at.
	info, err := os.Lstat(cfg.SigningKeyPath())
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the pipe still there", cfg.SigningKeyPath(), err)
	}
	if info.Mode()&fs.ModeNamedPipe == 0 {
		t.Errorf("%s is no longer a named pipe; what is at that path was somebody's doing and is "+
			"theirs to remove", cfg.SigningKeyPath())
	}
	if got := info.Mode().Perm(); got != staged {
		t.Errorf("the named pipe is mode %#o afterwards, want the %#o it was staged with: nothing "+
			"here narrows something that is not a key", got, staged)
	}
	if strings.Contains(logged.String(), generatedKeyRecord) {
		t.Errorf("the log is %s, want no key persisted: what is at that path was left alone",
			logged.String())
	}

	// Playback still works for as long as this process lives, which is the whole
	// reason the refusal degrades rather than exits.
	if err := signable(key); err != nil {
		t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: a pipe at the key path "+
			"must cost the household a restart's worth of URLs, not the boot", err)
	}
}
