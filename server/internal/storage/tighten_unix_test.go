//go:build unix

// Tests for tightenIndexFile, the function that decides what internal/storage
// does with each of the four paths the index lives in.
//
// Placement note: this is the second file in the package written as `package
// storage` rather than `package storage_test`, and it is in-package for the
// reason dsn_test.go's header gives — the subject is unexported, and the only
// way to reach it from outside is through Open, which puts SQLite in the middle
// of every scenario. That costs more here than it looks. The paths Open walks
// are created by the driver, at the driver's own default less the process
// umask, so a runner with a umask of 077 hands the function nothing to narrow
// and every scenario about narrowing passes without asserting anything.
// Calling tightenIndexFile directly takes both the driver and the umask out of
// the loop: every mode below is staged by this file with an explicit chmod, so
// each scenario means the same thing on every runner.
//
// Build-tagged for storage_unix_test.go's reason. A permission bit, a symbolic
// link and a named pipe are what these scenarios stage, and none of the three
// decides anything on Windows — an untagged version of this file would pass
// there while proving nothing.
//
// The numbering continues storage_test.go and storage_unix_test.go rather than
// restarting, because scenarios 9 and 10 are the other half of this subject:
// they cover what Open leaves behind, and these cover what the function they
// go through does with each state a path can be in.
//
// Scenarios:
//  11. a path that is not there is skipped in silence — checks: that nothing at
//     all was logged
//  12. a symbolic link is refused rather than followed — checks: the warning
//     text and its path attribute, that the link's target kept its permission
//     bits, and that the path is still a symbolic link. Open now refuses such a
//     path before this function is reached with one (scenario 16); this covers
//     the guard that stays because the two checks are separate resolutions and a
//     link can arrive between them
//  13. a named pipe returns instead of parking in the kernel — checks: that the
//     call returns inside a deadline, the pipe's permission bits afterwards,
//     and that nothing was logged. Open now refuses such a path before this
//     function is reached with one (scenario 21); this covers the guard that
//     stays, because the two checks are separate resolutions of the same name
//     and a pipe can arrive between them
//  14. a regular file readable beyond its owner is reported and narrowed —
//     checks: the warning text with its path and mode attributes, and the
//     permission bits afterwards
//  15. a file already owner-only is left exactly as it is — checks: the
//     permission bits afterwards and that nothing was logged
//
// Out of scope:
//   - The chmod that fails after the open succeeded. Staging it needs a file
//     this process may open and may not chmod, which means a second uid: a test
//     process cannot arrange one, and a root runner would ignore it if it could.
//   - The fstat that fails on a descriptor already opened. There is no state a
//     test can put a live descriptor into that makes it fail, and the branch
//     returns in silence by design.
//   - Whether SQLite materialises the -wal and -shm files at all, and whether
//     Open reaches this function for each of them. That is scenario 10's, in
//     storage_unix_test.go, where a real index is opened.
package storage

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
)

// tightenDeadline bounds scenario 13. It is generous because the call it bounds
// takes microseconds when it works at all: what is being separated is "returned"
// from "never returns", not fast from slow.
const tightenDeadline = 5 * time.Second

// tightenLogger returns a logger writing into a buffer the caller reads back.
//
// Half of what tightenIndexFile does is say something, and the two scenarios
// that assert on silence are as load-bearing as the two that assert on a
// warning: a line for every absent write-ahead log would be a line on every
// ordinary start, and a reader who learns to skip it skips the planted symbolic
// link with it.
func tightenLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

// stageIndexFile writes a regular file at path with mode.
//
// The explicit Chmod after the write is not redundant. os.WriteFile applies the
// process umask to the mode it is given, so a runner with a umask of 077 would
// turn the 0644 scenario 14 needs into the 0600 scenario 15 asserts is already
// correct — and both would pass while testing neither.
// cmd/mediaserver/signingkey_test.go's stageKeyFile records the same trap.
func stageIndexFile(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()

	if err := os.WriteFile(path, []byte("not really a database"), mode); err != nil {
		t.Fatalf("staging the index file: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("setting the staged index file to %#o: %v", mode, err)
	}
}

// permOf returns the permission bits at path without following a link, failing
// the test if there is nothing there.
//
// Lstat rather than Stat, because two scenarios stage something that is not a
// regular file and one of them is a symbolic link whose target must be reported
// separately from the link itself.
func permOf(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the entry to be there", path, err)
	}
	return info.Mode().Perm()
}

// tightenWithDeadline calls tightenIndexFile on its own goroutine and fails the
// test if it has not returned in time.
//
// A regression in the O_NONBLOCK flag does not produce a wrong value, it
// produces no value at all: open(2) on a named pipe waits for a writer, no
// context cancels a syscall parked in the kernel, and the symptom is this
// package timing out ten minutes later with nothing on record about which call
// did it. The deadline turns that into a named failure in a few seconds, which
// is the difference between a test that reports the bug and a test that only
// suffers from it.
//
// The goroutine is deliberately not waited for on the failure path. It is parked
// in the kernel by then and nothing can retrieve it; the test has already said
// so.
func tightenWithDeadline(t *testing.T, logger *slog.Logger, path string) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		tightenIndexFile(logger, path)
	}()

	select {
	case <-done:
	case <-time.After(tightenDeadline):
		t.Fatalf("tightenIndexFile(%s) had not returned after %s: open(2) on a named pipe with no "+
			"writer waits for one, so a boot would hang here rather than cost a warning", path, tightenDeadline)
	}
}

// TestTightenIndexFile covers each state one of the four index paths can be in
// when the function reaches it. See the file header for the scenario list and
// for why this test is in-package.
func TestTightenIndexFile(t *testing.T) {
	t.Parallel()

	t.Run("a path that is not there is skipped in silence", func(t *testing.T) {
		// Attributes checked: that nothing was logged.
		t.Parallel()

		// This is the ordinary case rather than the exception, and it is why the
		// silence is worth an assertion of its own. The write-ahead log and the
		// shared-memory file exist only while a connection is open and the rollback
		// journal only while a write transaction is, so the function is handed a path
		// that is not there on most starts; a warning for each would be three lines
		// of noise per boot, and a reader who learns to skip them skips scenario 12's
		// planted symbolic link along with them.
		logger, logged := tightenLogger()
		absent := filepath.Join(t.TempDir(), "index.db-wal")

		tightenIndexFile(logger, absent)

		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: a write-ahead log that is not there is the "+
				"ordinary case, and a line per boot for it is what makes the warnings unreadable", got)
		}
	})

	t.Run("a symbolic link is refused rather than followed", func(t *testing.T) {
		// Attributes checked: the warning text and its path attribute, the link
		// target's permission bits afterwards, and that the path is still a
		// symbolic link.
		t.Parallel()

		// The precondition for this is a data directory somebody else can write
		// into, which is exactly what tightenDataDir exists to remove — but it runs
		// on a directory that may have been standing open since the install, so the
		// link may already be there. Following it would have this function relax a
		// file of the planter's choosing, on behalf of a server that never read it.
		// The target is therefore staged outside the directory being tightened, the
		// way a planted one would point at something its author already owns, and
		// its mode is set explicitly so that a 0644 left behind means the chmod
		// never reached it.
		const staged fs.FileMode = 0o644
		logger, logged := tightenLogger()
		target := filepath.Join(t.TempDir(), "somebody-elses.db")
		stageIndexFile(t, target, staged)

		link := filepath.Join(t.TempDir(), "index.db")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("planting a symbolic link at the index path: %v", err)
		}

		tightenIndexFile(logger, link)

		// Reported rather than repaired, and reported as a failed open rather than
		// as its own kind of event: what an operator does about a planted index is
		// the same thing they do about any path here this process cannot check.
		if want := "could not be opened to check its permissions"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: a refused open is the only evidence that "+
				"O_NOFOLLOW did anything", logged.String(), want)
		}
		if !strings.Contains(logged.String(), link) {
			t.Errorf("the log is %s, want it to name %s", logged.String(), link)
		}

		if got := permOf(t, target); got != staged {
			t.Errorf("the link target is mode %#o afterwards, want the %#o it was staged with: an "+
				"fchmod cannot be pointed at anything but what was opened, and nothing was opened", got, staged)
		}
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("os.Lstat(%s) = %v, want the link still there", link, err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("%s is no longer a symbolic link; nothing here removes or replaces what it "+
				"refused to follow", link)
		}
	})

	t.Run("a named pipe returns instead of parking in the kernel", func(t *testing.T) {
		// Attributes checked: that the call returns inside tightenDeadline, the
		// pipe's permission bits afterwards, and that nothing was logged.
		t.Parallel()

		// A pipe where the write-ahead log goes is among the cheapest denials of
		// service in the tree, because that path is usually absent and nothing
		// notices a new entry at it — index.db-journal is cheaper still, for the
		// reason indexPaths gives, and this function meets either the same way.
		// O_NONBLOCK is what makes the open return rather than wait for a writer
		// that will never come; the IsRegular gate after it is what keeps
		// the mode of something that is not a file from being rewritten. The pipe is
		// staged world-readable and world-writable, with an explicit chmod because
		// mkfifo's mode is masked by the umask exactly as os.WriteFile's is, so a
		// mode of 0600 afterwards would say the gate had been crossed.
		const staged fs.FileMode = 0o666
		logger, logged := tightenLogger()
		pipe := filepath.Join(t.TempDir(), "index.db-wal")
		if err := syscall.Mkfifo(pipe, uint32(staged)); err != nil {
			t.Fatalf("staging a named pipe at the write-ahead log's path: %v", err)
		}
		if err := os.Chmod(pipe, staged); err != nil {
			t.Fatalf("setting the staged pipe to %#o: %v", staged, err)
		}

		tightenWithDeadline(t, logger, pipe)

		if got := permOf(t, pipe); got != staged {
			t.Errorf("the named pipe is mode %#o afterwards, want the %#o it was staged with: what "+
				"the stat describes is the descriptor, and a pipe has no mode worth repairing", got, staged)
		}
		// Silent on purpose, the way tightenSigningKey is: the open succeeded, so
		// there is no fault to report, and there is nothing here to narrow.
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: the open succeeded and there is no mode to repair", got)
		}
	})

	t.Run("a regular file readable beyond its owner is reported and narrowed", func(t *testing.T) {
		// Attributes checked: the warning text with its path and mode attributes,
		// and the permission bits afterwards.
		t.Parallel()

		// 0644 is what SQLite creates these files at, less the umask, and what an
		// index restored from a backup or carried over from an install predating
		// this change arrives as. Reporting comes before repairing and is half the
		// point: a file at this mode has been readable for as long as it has been
		// there, and the repair is the only thing that would otherwise erase that.
		const staged fs.FileMode = 0o644
		logger, logged := tightenLogger()
		path := filepath.Join(t.TempDir(), "index.db")
		stageIndexFile(t, path, staged)

		tightenIndexFile(logger, path)

		if want := "readable beyond its owner"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q", logged.String(), want)
		}
		// Path and mode asserted as one contiguous attribute pair rather than as two
		// substrings. This function is called once per path and all four paths share
		// a prefix, so a check for the path alone is satisfied by a warning about
		// index.db-wal, and a check for mode=0644 alone by a warning about any of
		// them.
		if want := "path=" + path + " mode=0644"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q: the mode it was found at is what says how "+
				"long the exposure ran", logged.String(), want)
		}

		if got, want := permOf(t, path), fs.FileMode(indexFileMode); got != want {
			t.Errorf("the index is mode %#o afterwards, want %#o: the write-ahead log holds the same "+
				"pages the index does", got, want)
		}
	})

	t.Run("a file already owner-only is left exactly as it is", func(t *testing.T) {
		// Attributes checked: the permission bits afterwards, and that nothing was
		// logged.
		t.Parallel()

		// The mode is asked a question — can anyone but the owner get in — rather
		// than compared against indexFileMode, so a file an operator deliberately
		// left at 0400 is not churned toward 0600 either. 0400 is staged for that
		// reason: it clears the check without matching the constant, so a rewritten
		// gate that forces the mode shows up as a changed bit rather than as a
		// coincidence.
		const staged fs.FileMode = 0o400
		logger, logged := tightenLogger()
		path := filepath.Join(t.TempDir(), "index.db")
		stageIndexFile(t, path, staged)

		tightenIndexFile(logger, path)

		if got := permOf(t, path); got != staged {
			t.Errorf("the index is mode %#o afterwards, want the %#o it was staged with: a file "+
				"already closed to everyone else is not a problem to repair", got, staged)
		}
		// The silence is the assertion. Warning about a file that is already private
		// would report a problem nobody has, on every start, for the life of the
		// install.
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: nobody but the owner could read it to begin with", got)
		}
	})
}
