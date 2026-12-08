//go:build unix

// Tests for the states of the signing key that only a Unix filesystem can be put
// into: a data directory that cannot be created and one that cannot be written
// into, a symbolic link standing where the key file should be, a named pipe
// standing there instead, and a key file belonging to somebody else.
//
// A separate file, and build-tagged, because staging any of them is what Windows
// does differently. A permission bit is not what decides whether os.MkdirAll
// succeeds there, neither planting a link nor making a FIFO is something an
// unprivileged process can do, and file ownership is not a uid at all, so the
// same setup would leave every scenario silently testing the ordinary first run.
// The rest of the failure states a key file can be in are staged with portable
// calls and live in signingkey_test.go.
//
// Every scenario here is also one the test process can be too privileged to
// reach: root ignores a directory mode, root owns nothing it cannot chmod, and
// root's euid matches the uid of the system files scenarios 15 and 16 borrow.
// Those are skipped rather than worked around, because a container running the
// server as root is a real deployment and the branches they cover are ones such
// a deployment genuinely cannot enter.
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
//     checks: the warning text and its path attribute, that the warning names
//     MEDIAPLAYER_STREAMING_SIGNING_KEY and the thumbnail cost of a key held only
//     in memory (the words "thumbnail" and "ffmpeg"), that replacing the link with
//     its key is offered only for a target the operator can account for, that the
//     link's target kept both its permission bits and its contents, that the key
//     path is still
//     a link and nothing was persisted over it, that streaming.NewSigner accepts
//     the returned key, and that the returned key is not what the target holds
//  13. a named pipe at the key path costs a warning rather than the boot —
//     checks: that resolveSigningKey returns inside a deadline, the warning text
//     and its path attribute, that the pipe is still a pipe with the permission
//     bits it was staged with, that nothing was persisted over it, and that
//     streaming.NewSigner accepts the returned key
//  14. a data directory that exists and cannot be written into names the step
//     that failed — checks: the warning text and its path attribute, that the
//     error attribute names the temporary file rather than the directory, that
//     streaming.NewSigner accepts the returned key, and that nothing was created
//     at the key path
//  15. a key file belonging to another user is refused rather than trusted —
//     checks: the warning text and its path attribute, that the warning names
//     MEDIAPLAYER_STREAMING_SIGNING_KEY and the thumbnail cost (the words
//     "thumbnail" and "ffmpeg"), that it offers a chown only for a file the
//     operator can account for and never unconditionally, that the file kept its
//     permission bits, size and modification time, that nothing was persisted
//     over it, that streaming.NewSigner accepts the returned key, and that the
//     returned key is not what the file holds
//  16. a key file whose mode cannot be narrowed is reported twice — checks: the
//     readable-beyond-its-owner warning and its mode attribute, the second
//     warning saying the tightening itself failed, that the error attribute does
//     not repeat the path the line already carries, and that the file's mode is
//     unchanged
//
// Out of scope:
//   - The EMLINK half of the branch scenario 12 covers. O_NOFOLLOW answers ELOOP
//     on Linux and Darwin and EMLINK on the BSDs, so no platform this project
//     builds or tests on produces the second errno; the branch matches both and
//     only the first is verified here. That half is documented as unverified
//     rather than claimed as tested, and what the scenario does assert — that the
//     link was not followed — is the part that would break either way.
//   - internal/storage's tightenIndexFile, which makes the same chmod-that-failed
//     decision scenario 16 covers here. That is its package's to test.
package main

import (
	"bytes"
	"fmt"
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
	// Attributes checked: the warning text and its path attribute, that the
	// warning names the environment variable, "thumbnail" and "ffmpeg", the
	// target's permission bits and contents afterwards, that the key path is still a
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

	// What the line tells an operator to do about it, beyond replacing the link.
	// A key held only in memory costs more than the URLs outstanding at a
	// restart: thumbnail ids are derived from the signing key, so every boot on a
	// fresh one re-mints all of them and the next scan re-extracts the whole
	// library with ffmpeg — on a Raspberry Pi, hours. The environment variable is
	// the way out that does not depend on the file at all.
	for _, tc := range []struct {
		name, want, why string
	}{
		{"names the environment variable", "MEDIAPLAYER_STREAMING_SIGNING_KEY",
			"a key supplied through the environment is the fix that survives a data directory nobody trusts"},
		{"names the thumbnail cost", "thumbnail",
			"an in-memory key re-mints every thumbnail id at each boot"},
		{"names the re-extraction", "ffmpeg",
			"the cost of a re-minted thumbnail id is the next scan re-extracting the library"},
		{"makes the replacement conditional", "only if you can account for",
			"copying a planted link's target into place adopts a key somebody else chose"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(logged.String(), tc.want) {
				t.Errorf("the log is %s, want it to say %q: %s", logged.String(), tc.want, tc.why)
			}
		})
	}
	// The old advice offered the replacement unconditionally, which is the same
	// adoption the foreign-owner line now refuses to recommend.
	if unwanted := "replace it with the key itself, or delete it"; strings.Contains(logged.String(), unwanted) {
		t.Errorf("the log is %s, want no unconditional %q", logged.String(), unwanted)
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

// TestResolveSigningKeyUnwritableExistingDataDir covers a data directory that is
// already there and refuses to be written into. See scenario 14 in the file
// header.
func TestResolveSigningKeyUnwritableExistingDataDir(t *testing.T) {
	// Attributes checked: the warning text and its path attribute, the step
	// named in its error attribute, that streaming.NewSigner accepts the
	// returned key, and that nothing exists at the key path.
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("running as root, which ignores the directory mode this scenario is staged with")
	}

	// The near neighbour of scenario 11 and deliberately not a second path to
	// the same assertion: there the directory could not be created, here it
	// exists and os.MkdirAll returns nil on it, so the failure happens four
	// statements later at os.CreateTemp. The two reach the same warning and
	// carry different error attributes, and that difference is what tells an
	// operator whether to look at the data directory or at what is inside it.
	logger, logged := signingKeyLogger()
	cfg := signingKeyConfig(t, "")
	if err := os.MkdirAll(cfg.Data.Dir, dataDirMode); err != nil {
		t.Fatalf("creating the data directory: %v", err)
	}
	// Readable and traversable but not writable, so the glob above the create
	// still runs and only the create itself is refused.
	if err := os.Chmod(cfg.Data.Dir, 0o500); err != nil {
		t.Fatalf("taking write permission off %s: %v", cfg.Data.Dir, err)
	}
	// Restored before the test framework removes the tree. t.TempDir's cleanup
	// reports a removal failure as a test failure, and a directory nobody can
	// write into is one nothing can be unlinked from.
	t.Cleanup(func() {
		if err := os.Chmod(cfg.Data.Dir, 0o700); err != nil {
			t.Errorf("restoring write permission on %s: %v", cfg.Data.Dir, err)
		}
	})

	key := resolveSigningKey(t.Context(), logger, cfg)

	got := logged.String()
	if !strings.Contains(got, "could not be persisted") {
		t.Errorf("the log is %s, want it to report a key it could not persist", got)
	}
	if !strings.Contains(got, cfg.SigningKeyPath()) {
		t.Errorf("the log is %s, want it to name %s", got, cfg.SigningKeyPath())
	}
	if want := "creating the signing key file"; !strings.Contains(got, want) {
		t.Errorf("the log is %s, want its error attribute to name %q — the step is the whole "+
			"difference between this and a data directory that could not be created", got, want)
	}
	if unwanted := "creating the data directory"; strings.Contains(got, unwanted) {
		t.Errorf("the log is %s, want no %q: the directory is there, and pointing an operator at "+
			"it would send them past the thing that actually failed", got, unwanted)
	}

	if err := signable(key); err != nil {
		t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: a data directory "+
			"that cannot be written into must cost URLs at the next restart, not playback now", err)
	}
	if _, err := os.Stat(cfg.SigningKeyPath()); err == nil {
		t.Errorf("something exists at %s, want nothing: the write is what failed", cfg.SigningKeyPath())
	}
}

// foreignRegularFile returns the path of a readable regular file on this machine
// that belongs to a user this process is not, together with its permission bits.
//
// The one state in this file that cannot be staged at all. A file owned by
// another user needs a second uid to create and chown is a privilege the test
// process does not have, so the file is borrowed rather than made: every Unix
// carries root-owned, world-readable configuration files, and openSigningKey
// only ever opens what it is given O_RDONLY. Nothing in either scenario writes.
//
// The candidates are checked rather than assumed — regular (an *fs.PathError
// from a missing one, or a symlink, would fail scenarios that are not about
// either), readable, and owned by somebody else. The whole test is skipped when
// none qualifies, which is also what happens under root: root's euid matches
// these files' owner, so the branch under test is one a root deployment cannot
// enter anyway.
//
// The root skip is doubled deliberately. Scenario 16 asks a chmod to be refused,
// and a chmod that succeeded would be this test modifying a system file — so
// "no candidate is foreign to me" and "I am root" are both refused here rather
// than left to the caller to remember.
func foreignRegularFile(t *testing.T) (string, fs.FileMode) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("running as root, which owns the system files this scenario borrows and could " +
			"chmod them; a key file owned by another user is a state root cannot be in")
	}

	for _, candidate := range []string{"/etc/hosts", "/etc/services", "/etc/protocols", "/etc/passwd"} {
		info, err := os.Lstat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) == os.Geteuid() {
			continue
		}
		file, err := os.Open(candidate)
		if err != nil {
			continue
		}
		file.Close()
		return candidate, info.Mode().Perm()
	}

	t.Skip("no readable regular file owned by another user was found to borrow")
	return "", 0
}

// TestLoadOrCreateSigningKeyForeignOwner covers a key file belonging to somebody
// other than the user this server runs as. See scenario 15 in the file header.
func TestLoadOrCreateSigningKeyForeignOwner(t *testing.T) {
	// Attributes checked: the warning text and its path attribute, that the
	// warning names the environment variable, "thumbnail" and "ffmpeg", that it
	// says "only if you can account for it" and not the unconditional "Either
	// give the file to the user this server runs as", the file's permission
	// bits, size and modification time afterwards, that nothing was
	// persisted, that streaming.NewSigner accepts the returned key, and that the
	// returned key is not the file's contents.
	t.Parallel()

	// O_NOFOLLOW stops the key being a link to somebody else's file; on its own
	// it does nothing about somebody else's file written straight to this path,
	// which is what a data directory this server did not create makes possible.
	// The distinction matters more than it looks: an attacker who can only
	// delete the key costs the household the URLs outstanding at the next
	// restart, while one who can choose it forges every URL this server will
	// ever issue.
	//
	// Driven through loadOrCreateSigningKey rather than resolveSigningKey
	// because the path is the subject: this file is somewhere on the system
	// rather than inside a data directory a test owns, and this branch is
	// precisely the one that returns without writing anything anywhere.
	path, staged := foreignRegularFile(t)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the borrowed file", path, err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the borrowed file: %v", err)
	}
	logger, logged := signingKeyLogger()

	key := loadOrCreateSigningKey(t.Context(), logger, path)

	// Its own line rather than the unreadable-key one, because the instruction
	// differs: this is a well-formed key that the wrong person may have chosen.
	// A chown fixes it only when the operator can account for the file — one
	// they restored themselves under the wrong ownership; handing over a file
	// somebody else planted would make their key this server's.
	if want := "belongs to another user and has not been trusted"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q", logged.String(), want)
	}
	if !strings.Contains(logged.String(), path) {
		t.Errorf("the log is %s, want it to name %s", logged.String(), path)
	}

	// What the line tells an operator to do about it. The same environment
	// variable and thumbnail cost the symbolic-link line names, for the same
	// reason, and a chown offered only on condition: an unconditional "give the
	// file to the user this server runs as" is an instruction to adopt a key
	// whoever owns it chose.
	for _, tc := range []struct {
		name, want, why string
	}{
		{"names the environment variable", "MEDIAPLAYER_STREAMING_SIGNING_KEY",
			"a key supplied through the environment is the fix that does not depend on this file"},
		{"names the thumbnail cost", "thumbnail",
			"an in-memory key re-mints every thumbnail id at each boot"},
		{"names the re-extraction", "ffmpeg",
			"the cost of a re-minted thumbnail id is the next scan re-extracting the library"},
		{"makes the chown conditional", "only if you can account for it",
			"a chown is only safe on a file the operator knows they put there"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(logged.String(), tc.want) {
				t.Errorf("the log is %s, want it to say %q: %s", logged.String(), tc.want, tc.why)
			}
		})
	}
	if unwanted := "Either give the file to the user this server runs as"; strings.Contains(logged.String(), unwanted) {
		t.Errorf("the log is %s, want no %q: an unconditional chown hands this server a key "+
			"whoever owns the file chose", logged.String(), unwanted)
	}
	if strings.Contains(logged.String(), generatedKeyRecord) {
		t.Errorf("the log is %s, want no key persisted over a file this server does not own",
			logged.String())
	}

	// Left exactly as it is, like every other file this function refuses: it may
	// be a key an operator restored under the wrong ownership, which a chown
	// fixes once they have accounted for it, and which a delete would destroy.
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the borrowed file still there", path, err)
	}
	if got := after.Mode().Perm(); got != staged {
		t.Errorf("%s is mode %#o afterwards, want the %#o it was found at: a file this server "+
			"refused to read is not one it narrows", path, got, staged)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("%s is %d bytes at %s afterwards, want the %d bytes at %s it was found as",
			path, after.Size(), after.ModTime(), before.Size(), before.ModTime())
	}

	// Playback still works for as long as this process lives, which is why the
	// refusal degrades rather than exits.
	if err := signable(key); err != nil {
		t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: a key file somebody "+
			"else owns must cost the household a restart's worth of URLs, not playback", err)
	}
	// Asserted as an inequality and reported as neither value, exactly as the
	// symbolic-link scenario does: signing with a key somebody else chose is the
	// whole failure this refusal exists to prevent.
	if bytes.Equal(key, bytes.TrimSpace(stored)) {
		t.Error("loadOrCreateSigningKey() returned the contents of a file owned by another user; " +
			"whoever owns it could forge every stream URL this server issues")
	}
}

// TestTightenSigningKeyChmodRefused covers the fchmod that fails after the read
// succeeded. See scenario 16 in the file header.
func TestTightenSigningKeyChmodRefused(t *testing.T) {
	// Attributes checked: the readable-beyond-its-owner warning and its mode
	// attribute, the second warning reporting the failed tightening, that the
	// error attribute does not repeat the path the line already carries, and
	// that the file's mode is unchanged.
	t.Parallel()

	// Unreachable through loadOrCreateSigningKey by construction: openSigningKey
	// refuses a file this server does not own before tightenSigningKey is ever
	// called, and a file it does own is one it can always fchmod. So the
	// descriptor is handed over directly, which is also the shape the function
	// takes precisely so that no path is resolved a second time.
	path, staged := foreignRegularFile(t)
	if staged&nonOwnerPermBits == 0 {
		t.Skipf("%s is mode %#o, which is already private; this scenario needs a file with "+
			"non-owner bits for tightenSigningKey to have anything to narrow", path, staged)
	}

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening the borrowed file: %v", err)
	}
	t.Cleanup(func() { file.Close() })
	logger, logged := signingKeyLogger()

	tightenSigningKey(t.Context(), logger, file, path)

	got := logged.String()
	// Reporting comes first and is the point: repairing the mode in silence
	// would hide that the file has been sitting readable, possibly read already.
	if want := "readable beyond its owner"; !strings.Contains(got, want) {
		t.Errorf("the log is %s, want it to say %q", got, want)
	}
	if want := "mode=" + fmt.Sprintf("%#o", staged); !strings.Contains(got, want) {
		t.Errorf("the log is %s, want it to carry %q — the mode is what says how exposed the key "+
			"has been", got, want)
	}
	// The second line, and the one this scenario exists for. A repair that
	// failed silently would leave a server that has reported a problem and
	// looks as though it fixed it.
	if want := "tightening the stream-URL signing key failed"; !strings.Contains(got, want) {
		t.Fatalf("the log is %s, want it to say %q", got, want)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(got), "\n") {
		if !strings.Contains(line, "tightening the stream-URL signing key failed") {
			continue
		}
		// os.File.Chmod fails with an *fs.PathError whose message embeds the
		// path, and this line already carries it in an attribute of its own.
		// withoutPath is what keeps it from appearing twice.
		if n := strings.Count(line, path); n != 1 {
			t.Errorf("the failure line is %s, which names %s %d times, want once: the path "+
				"attribute is where it belongs and the errno is what the error attribute adds",
				line, path, n)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the borrowed file still there", path, err)
	}
	if got := info.Mode().Perm(); got != staged {
		t.Errorf("%s is mode %#o afterwards, want the %#o it was found at — this scenario needs "+
			"the chmod to have been refused, and a mode that moved means it was not",
			path, got, staged)
	}
}
