//go:build unix

// Tests for the three functions that decide what internal/storage does with a
// mode: tightenIndexFile, for each of the four paths the index lives in,
// tightenDataDir, for the directory holding them, and plantableDataDir, the
// predicate the second of those refuses a boot on.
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
// tightenDataDir arrives here for a second reason on top of that one. It now
// returns an error, and Open — the only route to it from outside — collapses
// two different answers into the same observation: an Open that succeeded says
// the function returned nil, or that it was never reached, and nothing outside
// the package can tell those apart. Scenario 27 asserts on the returned value
// itself, which is the only place that distinction exists.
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
// Two scenarios about tightenDataDir are deliberately *not* here, and it is worth
// saying where they went. Scenarios 31 and 33 are the fallback's two false-refusal
// guards, and both assert that a start goes ahead — which is a claim about the
// server and not about this function, so both are end-to-end in
// storage_unix_test.go. The first version of 31 lived here on the argument that
// SQLite could not create an index in a directory with no read bit; that was
// simply false — creating a file needs write and search, and 0311's owner digit
// has both — and Open was observed to succeed. Where a scenario can be stated as
// "the household still has a media server", that is the stronger place to state
// it.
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
//  26. the mode predicate answers the write bits and nothing else — checks:
//     what plantableDataDir returns for the two intended modes, for a
//     root-owned mount at 0755, for each write bit alone and for both together,
//     and for three modes carrying the directory, setgid and sticky bits above
//     the permission ones
//  27. a data directory this process can narrow is narrowed, and the start goes
//     on — checks: the error tightenDataDir returned, the directory's permission
//     bits afterwards, and the warning text with its path and mode attributes.
//     This is the false-refusal guard at the level where the returned error is
//     visible; scenario 9 is its end-to-end half and cannot see it
//  28. a data directory already private is left exactly as it is — checks: the
//     error tightenDataDir returned, the permission bits afterwards, and that
//     nothing was logged. Scenario 15 pins the same silence for a file, and
//     nothing pinned it for the directory
//  32. a data directory reached through a symbolic link is narrowed, not refused
//     — checks: the error tightenDataDir returned, the permission bits on the
//     link's *target* afterwards, that the path is still a link pointing where it
//     did, and that the warning's path attribute names the link the operator
//     configured rather than the volume behind it
//  34. the bits above the permission bits are carried across a repair — checks:
//     the whole mode afterwards including the sticky bit, and that the warning's
//     mode attribute reports the permission bits without it. Row 11 of scenario 26
//     leans on this behaviour and nothing was testing it
//  35. the remediation command quotes a path a shell would otherwise split —
//     checks: the error against ErrDataDirWritable, and the single-quoted
//     directory inside the chmod the message tells an operator to run
//  36. a data directory this process can neither open nor stat is left alone —
//     checks: the error tightenDataDir returned, and the warning that the
//     directory could not be opened. Staged by taking the search bit off the
//     parent, and reachable only by calling the function directly: through Open
//     the MkdirAll above it fails first
//
// Out of scope:
//   - The chmod that fails after the open succeeded, for an index file. Staging
//     it needs a file this process may open and may not chmod, and there are two
//     routes: a second uid, which a test process cannot arrange and a root runner
//     would ignore, or an immutable flag, which is darwin's for free and Linux's
//     only with a capability. Scenario 29 takes the second route for the data
//     directory, where that branch decides whether the boot happens at all. Here
//     it decides between a warning and a warning, which is not worth a
//     platform-specific test.
//   - The fstat that fails on a descriptor already opened, before the chmod.
//     There is no state a test can put a live descriptor into that makes it fail,
//     and the branch returns in silence by design.
//   - The fstat that fails after the chmod, for the same reason. It is named
//     separately all the same, because it is the one branch in either function
//     where a mode that cannot be read refuses the boot rather than being let
//     through: by then a mode has been judged wrong and a repair attempted that
//     nobody can confirm, so the pre-chmod mode is what answers.
//   - One half of the refusal: a data directory this process can *read* and
//     cannot chmod, so that a mode found writable survives the repair. That is
//     the half needing something a test cannot ordinarily arrange, and the three
//     routes are worth keeping apart. A second uid is beyond a test process. A
//     filesystem that accepts a chmod and keeps the mode it was mounted with —
//     exFAT, a CIFS mount with a forced dmask — is not something a test can
//     mount. What does work is an immutable flag: chflags uchg needs no privilege
//     on darwin, while Linux's chattr +i needs CAP_LINUX_IMMUTABLE, so scenario
//     29 in immutable_darwin_test.go covers this half on a developer machine and
//     not in CI. The other half needs none of that and is not out of scope at
//     all: a directory this process cannot read fails its own open, and any
//     non-root runner can stage one with a chmod. That is scenario 30, in
//     storage_unix_test.go, with 31 below as its false-refusal guard — so the
//     refusal is covered portably where it is cheapest to reach, and only the
//     survived-chmod path is left to darwin. Pointing the function at a sticky
//     system directory such as /tmp is still declined: it would stage the state
//     on an ordinary runner and chmod /tmp on a root one, which is the trade
//     nonregular_unix_test.go refuses for /dev, and worse here, because
//     t.TempDir lives under /tmp on Linux and on darwin /tmp is a symbolic link
//     the O_DIRECTORY open follows on purpose.
//   - Nothing about the branch where neither the open nor the stat can answer:
//     that is scenario 36, and the claim that used to stand here — that it needs
//     a second uid — was simply wrong. Taking the search bit off the *parent* is
//     enough, costs one chmod, and needs no privilege at all.
//   - Whether SQLite materialises the -wal and -shm files at all, and whether
//     Open reaches this function for each of them. That is scenario 10's, in
//     storage_unix_test.go, where a real index is opened.
package storage

import (
	"bytes"
	"errors"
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

// dataDirOpenFailed is the warning tightenDataDir logs when it cannot open the
// directory, matched by every scenario that reaches the fallback behind it.
//
// It starts at "the data directory" rather than at the phrase after it, and that
// is the whole reason it is a constant instead of a literal at each site.
// tightenIndexFile warns that "the index could not be opened to check its
// permissions" in otherwise identical words, so a matcher beginning at "could
// not be opened" is satisfied by a line about a different file — and in a
// scenario whose subject is the directory, that is a matcher which can pass
// while the directory was never examined at all.
const dataDirOpenFailed = "the data directory could not be opened"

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

// stageDataDir creates a data directory at mode inside a temporary one of its
// own and returns its path.
//
// A "data" directory under t.TempDir rather than t.TempDir itself, because the
// mode of the temporary directory is the toolchain's to choose and chmodding it
// would leave the test framework's own cleanup walking a tree it had narrowed
// underneath itself.
//
// The explicit Chmod after MkdirAll is stageIndexFile's trap in its other form:
// MkdirAll applies the process umask to the mode it is given, so a runner with a
// umask of 022 would stage the 0755 that scenario 26 records as *not* plantable
// where scenario 27 needs a 0777 that is — and the scenario would pass while
// asserting nothing about the bits it is named for. storage_unix_test.go's
// scenario 9 records the same trap for the directory it stages through Open.
func stageDataDir(t *testing.T, mode fs.FileMode) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, mode); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatalf("setting the staged data directory to %#o: %v", mode, err)
	}
	// Widened again on the way out, before t.TempDir's own removal, which runs
	// after this because cleanups are last-in-first-out. Scenario 31 stages a mode
	// with no read bit at all, and os.RemoveAll has to open a directory to list
	// what is in it — so without this a scenario would fail in the framework's
	// teardown, reporting a permission error about a path its assertions never
	// mention. Unconditional rather than only for the unreadable modes: a restore
	// that runs when it was not needed costs one syscall, and one that is
	// conditional is one somebody has to remember to extend.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

// linkToDataDir plants a symbolic link pointing at dir, in a temporary directory
// of its own, and returns the link's path.
//
// The link lives somewhere other than beside its target on purpose. What it
// stands for is a /data that is a symbolic link to whichever volume the household
// actually has — the deployment tightenDataDir documents and follows deliberately
// — and a link beside its own target would not be that shape.
func linkToDataDir(t *testing.T, dir string) string {
	t.Helper()

	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("planting a symbolic link at the data directory's path: %v", err)
	}
	return link
}

// modeOf returns the whole mode at path — the type bit and setuid, setgid and
// sticky included — without following a link.
//
// permOf beside it answers most scenarios, and answers them better, because
// Perm() is what the two masks in this package are written against. This exists
// for the one scenario that is about the bits Perm() throws away: tightenDataDir
// carries setuid, setgid and sticky across a repair, and a helper that masks them
// off cannot tell whether it did.
func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the entry to be there", path, err)
	}
	return info.Mode()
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
		// The context carries the log record and bounds nothing, which is worth
		// saying here because this is the one call site where something that does
		// bound it sits three lines away. Cancelling it does not unpark an open(2)
		// waiting on a writer — that is what O_NONBLOCK inside is for — and it does
		// not silence a late warning either, because slog hands the context to the
		// handler and never consults Err(). The select below is the only deadline.
		tightenIndexFile(t.Context(), logger, path)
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

		tightenIndexFile(t.Context(), logger, absent)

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

		tightenIndexFile(t.Context(), logger, link)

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

		tightenIndexFile(t.Context(), logger, path)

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

		tightenIndexFile(t.Context(), logger, path)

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

// TestPlantableDataDir covers the predicate that decides whether a data
// directory's mode is worth stopping a boot over. See scenario 26 in the file
// header.
//
// A table rather than a staged directory, and no filesystem at all, because the
// question is about the mask and not about any host: several of the rows below
// are combinations no chmod on a test runner would produce, and three of them
// carry bits above the permission ones that only an fs.FileMode literal can
// supply.
func TestPlantableDataDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		mode fs.FileMode
		want bool
		// why says what the row buys, and goes into the failure message. Each of
		// these is a different argument rather than a different number, and a
		// failure that reported only "0755: got true, want false" would leave the
		// next reader to rediscover which of the two masks is which.
		why string
	}{
		{
			name: "a directory this server created is not plantable",
			mode: 0o700,
			want: false,
			why: "MkdirAll asks for 0750 and a umask only ever subtracts, so a directory this " +
				"process made cannot trip the refusal — refusing here would be a restart loop on a " +
				"fresh checkout",
		},
		{
			name: "dataDirMode itself is not plantable",
			mode: 0o750,
			want: false,
			why: "0750 is the mode tightenDataDir narrows to, so answering true here would refuse " +
				"every boot after the first successful repair",
		},
		{
			name: "a root-owned mount at 0755 is not plantable",
			mode: 0o755,
			want: false,
			why: "read and traverse for others is not the ability to create a name. This is the row " +
				"that goes red if the refusal is ever widened back to dataDirTightenMask, which " +
				"would stop an ordinary root-owned /data over a bit that lets a neighbour list " +
				"filenames — and the chmod that would clear it answers EPERM, so the loop never ends",
		},
		{
			name: "group write alone is plantable",
			mode: 0o770,
			want: true,
			why:  "anyone in the group can put a rollback journal at index.db-journal",
		},
		{
			name: "group write beside other read is plantable",
			mode: 0o775,
			want: true,
			why:  "the other-read bit neither adds to nor excuses the group-write one",
		},
		{
			name: "other write alone is plantable",
			mode: 0o707,
			want: true,
			why:  "a group with nothing at all does not make up for everyone else having write",
		},
		{
			name: "both write bits are plantable",
			mode: 0o777,
			want: true,
			why:  "0777 is the mode scenarios 9, 20 and 27 stage, and the obvious case has to answer",
		},
		{
			name: "group and other write without either read is plantable",
			mode: 0o722,
			want: true,
			why: "write without read is the whole attack rather than a lesser form of it — planting " +
				"a journal needs no ability to read the directory",
		},
		{
			name: "other write without other read is plantable",
			mode: 0o702,
			want: true,
			why:  "the same argument with only one of the two bits set",
		},
		{
			name: "the directory bit above an intended mode is masked off",
			mode: fs.ModeDir | 0o750,
			want: false,
			why: "the shape every caller actually passes — a mode straight off a Stat, type bits " +
				"and all — rather than the bare octal the rows above use. It cannot fail while " +
				"the mask stays inside the permission bits, and it is here so that a future mask " +
				"reaching above them is caught by a row instead of by a household",
		},
		{
			name: "setgid is not a write bit",
			mode: fs.ModeDir | fs.ModeSetgid | 0o750,
			want: false,
			why: "tightenDataDir carries setgid across a repair on purpose, so a mode that has it " +
				"and is otherwise correct must not then be refused",
		},
		{
			name: "sticky is not an exemption",
			mode: fs.ModeDir | fs.ModeSticky | 0o777,
			want: true,
			why: "+t stops somebody unlinking a file that is not theirs and does nothing about " +
				"creating one, and index.db-journal is a name that normally does not exist for " +
				"there to be anything to unlink",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: what plantableDataDir returns for this mode.
			t.Parallel()

			if got := plantableDataDir(tc.mode); got != tc.want {
				t.Errorf("plantableDataDir(%v) = %t, want %t: %s", tc.mode, got, tc.want, tc.why)
			}
		})
	}
}

// TestTightenDataDir covers the two states a data directory can be in that leave
// the start going. See scenarios 27 and 28 in the file header, and the header's
// out-of-scope list for the third — a directory the chmod does not fix — which
// only immutable_darwin_test.go can stage.
func TestTightenDataDir(t *testing.T) {
	t.Parallel()

	t.Run("a data directory this process can narrow is narrowed and the start goes on", func(t *testing.T) {
		// Attributes checked: the error tightenDataDir returned, the directory's
		// permission bits afterwards, and the warning text with its path and mode
		// attributes.
		t.Parallel()

		// The guard against a false refusal, taken at the level where the returned
		// error exists. Scenario 9 stages the same 0777 directory and asserts that
		// Open answers nil, which is the end-to-end form of this claim and the
		// stronger one — but Open answers nil both when this function returned nil
		// and when it was never reached, so it cannot tell a working repair from a
		// deleted check. This can, and it is what keeps the ordinary case — a
		// directory this process owns and can chmod — from being turned into a
		// restart loop by a refusal placed one bit too wide.
		const staged fs.FileMode = 0o777
		logger, logged := tightenLogger()
		dir := stageDataDir(t, staged)

		if err := tightenDataDir(t.Context(), logger, dir); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: the directory was narrowed, so there is "+
				"nothing left to refuse over — a household losing its media server to a mode this "+
				"server has already corrected is the failure this assertion exists to stop", dir, err)
		}

		// The exact mode rather than another mask, for scenario 9's reason: clearing
		// more would take away the group access dataDirMode grants on purpose, and
		// clearing less would leave a directory somebody else can write into.
		if got, want := permOf(t, dir), fs.FileMode(dataDirMode); got != want {
			t.Errorf("the data directory is mode %#o afterwards, want %#o: group read is kept and "+
				"group write is not", got, want)
		}

		if want := "open to the rest of this machine"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: repairing the mode is the smaller half of "+
				"the job, and a repair nobody was told about erases the evidence instead", logged.String(), want)
		}
		// Path and mode as one contiguous attribute pair, for scenario 14's reason.
		// The mode is the one the directory was *found* at rather than the one it now
		// has: whoever reads this line is the only one who can judge whether the
		// stream-URL signing key beside the index has to be replaced, and a mode the
		// server has already corrected tells them nothing about how long the exposure
		// ran.
		if want := "path=" + dir + " mode=0777"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q: the mode as found is what says how long "+
				"the exposure ran", logged.String(), want)
		}
	})

	t.Run("a data directory already private is left exactly as it is", func(t *testing.T) {
		// Attributes checked: the error tightenDataDir returned, the permission bits
		// afterwards, and that nothing was logged.
		t.Parallel()

		// 0700 rather than dataDirMode's own 0750, for the reason scenario 15 stages
		// 0400 rather than indexFileMode: it clears the check without matching the
		// constant, so a rewrite that forced the mode instead of clearing bits shows
		// up as a changed bit rather than as a coincidence. An operator who shut the
		// group out deliberately does not get it let back in.
		const staged fs.FileMode = 0o700
		logger, logged := tightenLogger()
		dir := stageDataDir(t, staged)

		if err := tightenDataDir(t.Context(), logger, dir); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: nobody but the owner could get into it to "+
				"begin with", dir, err)
		}

		if got := permOf(t, dir); got != staged {
			t.Errorf("the data directory is mode %#o afterwards, want the %#o it was staged with: "+
				"bits are cleared here and never forced, so a directory an operator deliberately "+
				"closed to the group is not churned back open to it", got, staged)
		}
		// The silence is the assertion, and scenario 15 only pins it for a file.
		// Warning about a directory that is already private would report a problem
		// nobody has, on every start, for the life of the install — and a reader who
		// learns to skip that line skips the one about the directory that is genuinely
		// standing open.
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: nobody but the owner could get into it to begin "+
				"with, and there was nothing to narrow", got)
		}
	})

	t.Run("a data directory reached through a symbolic link is narrowed, not refused", func(t *testing.T) {
		// Attributes checked: the error tightenDataDir returned, the permission bits
		// on the link's target afterwards, that the path is still a link pointing
		// where it did, and the warning's path attribute.
		t.Parallel()

		// A /data that is a symbolic link to whichever volume the household actually
		// has is an ordinary deployment rather than an attack, and the open at the top
		// of the function omits O_NOFOLLOW deliberately so that it keeps working. This
		// is the scenario that says so: the link is followed, the directory behind it
		// is the one repaired, and nothing about the arrangement is refused.
		const staged fs.FileMode = 0o777
		logger, logged := tightenLogger()
		target := stageDataDir(t, staged)
		link := linkToDataDir(t, target)

		if err := tightenDataDir(t.Context(), logger, link); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: a data directory behind a symbolic link is "+
				"the deployment this function is written to follow, not one to refuse", link, err)
		}

		// The target and not the link. An fchmod goes to what the descriptor opened,
		// and what it opened is the directory on the other side — so a link left at
		// its own mode proves nothing either way, while a target still at 0777 would
		// mean the repair never landed.
		if got, want := permOf(t, target), fs.FileMode(dataDirMode); got != want {
			t.Errorf("the link's target is mode %#o afterwards, want %#o: the descriptor opened the "+
				"directory behind the link, and that is the one with a mode worth repairing", got, want)
		}
		// Left exactly as it was found, like every other path this package touches
		// without owning.
		if got := modeOf(t, link); got&fs.ModeSymlink == 0 {
			t.Errorf("%s is mode %v afterwards, want it still a symbolic link: nothing here replaces "+
				"the link with the directory it pointed at", link, got)
		}
		if got, err := os.Readlink(link); err != nil || got != target {
			t.Errorf("os.Readlink(%s) = %s, %v, want %s: nothing here rewrites where it points",
				link, got, err, target)
		}

		// The path the operator configured, never the one it resolved to. Whoever
		// reads this line has --data-dir in front of them and a message naming the
		// volume behind the link sends them to a path they never typed.
		if want := "path=" + link + " mode=0777"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q: the warning names the directory as it was "+
				"configured", logged.String(), want)
		}
	})

	t.Run("the bits above the permission bits are carried across a repair", func(t *testing.T) {
		// Attributes checked: the whole mode afterwards including the sticky bit, and
		// the warning's mode attribute.
		t.Parallel()

		// The assertion that makes dataDirRefuseMask's paragraph about the sticky bit
		// and tightenDataDir's `keep` line mean something. Perm() masks the sticky,
		// setgid and setuid bits off, so a repair that narrowed the permission bits
		// alone would silently unstick a shared directory or un-setgid one an operator
		// set up for group inheritance — a change nobody asked for, reported by a line
		// saying only that the mode was tightened.
		//
		// Sticky rather than setgid because it is the one of the three a test process
		// can always set on a directory it owns; setgid on a directory whose group it
		// does not belong to is refused on Linux, and the `keep` line handles all
		// three the same way.
		const staged = fs.ModeSticky | 0o777
		logger, logged := tightenLogger()
		dir := stageDataDir(t, staged)

		if err := tightenDataDir(t.Context(), logger, dir); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: 0777 narrows to 0750 and what is left is "+
				"not plantable", dir, err)
		}

		// The whole mode and not permOf, which is the point: permOf would report 0750
		// for a repair that dropped the sticky bit and for one that kept it.
		if got, want := modeOf(t, dir), fs.ModeDir|fs.ModeSticky|fs.FileMode(dataDirMode); got != want {
			t.Errorf("the data directory is mode %v afterwards, want %v: the permission bits are "+
				"narrowed and the sticky bit an operator set is not collateral", got, want)
		}
		// The reported mode is Perm()-based, so it does not carry the sticky bit even
		// though the directory does. Asserted so that the warning and the repair are
		// pinned to different views of the mode on purpose rather than by accident.
		if want := "mode=0777"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q: the attribute reports the permission bits "+
				"as found, which is what an operator compares against", logged.String(), want)
		}
	})

	t.Run("the remediation command quotes a path a shell would otherwise split", func(t *testing.T) {
		// Attributes checked: the error against ErrDataDirWritable, and the
		// shell-quoted directory inside the chmod the message tells an operator to run.
		t.Parallel()

		// The refusal's message is the one string in this package written to be pasted
		// into a terminal, and a data directory under /Volumes/My Media is an ordinary
		// place for a household to put one. Unquoted, the command it prints chmods two
		// paths, neither of which is this one, and the operator is told the refusal
		// persists. %q is the tempting fix and the wrong one — it quotes for Go, and
		// inside the double quotes it emits a $, a backtick and a ! are all still live.
		const staged fs.FileMode = 0o333
		if os.Geteuid() == 0 {
			t.Skip("running as root, whose open of a 0333 directory succeeds: no refusal is " +
				"produced and there is no message to inspect")
		}
		logger, _ := tightenLogger()
		// Not stageDataDir, which puts the directory straight under t.TempDir: the
		// space has to be in a parent component, the way /Volumes/My Media has it.
		//
		// The parent is created separately and at its own mode. One MkdirAll of the
		// whole path applies the staged mode to every component it creates, which
		// would leave "My Media" itself at 0333 — unreadable, so t.TempDir's RemoveAll
		// could not list it, and the scenario would fail in teardown over a directory
		// whose mode it never meant to stage.
		parent := filepath.Join(t.TempDir(), "My Media")
		if err := os.Mkdir(parent, 0o700); err != nil {
			t.Fatalf("staging the parent directory with a space in its name: %v", err)
		}
		dir := filepath.Join(parent, "data")
		if err := os.Mkdir(dir, staged); err != nil {
			t.Fatalf("staging the data directory: %v", err)
		}
		if err := os.Chmod(dir, staged); err != nil {
			t.Fatalf("setting the staged data directory to %#o: %v", staged, err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		err := tightenDataDir(t.Context(), logger, dir)

		if !errors.Is(err, ErrDataDirWritable) {
			t.Fatalf("tightenDataDir(%s) = %v, want ErrDataDirWritable: a space in the path changes "+
				"nothing about the mode", dir, err)
		}
		// The quoted form inside the command, not merely the path somewhere in the
		// message — the sentence above the command names the directory bare on
		// purpose, so a check for the path alone passes on that occurrence and never
		// looks at the command at all.
		if want := "chmod g-w,o-w '" + dir + "'"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to carry %q: this is the one string here meant "+
				"to be pasted into a shell, and unquoted it names two paths that are not this "+
				"directory", err, want)
		}
	})

	t.Run("a data directory this process can neither open nor stat is left alone", func(t *testing.T) {
		// Attributes checked: the error tightenDataDir returned, and the warning that
		// the directory could not be opened.
		t.Parallel()

		// The branch where the fallback has nothing to answer with either. Staged by
		// taking the search bit off the *parent*, which needs no second uid: without
		// it neither the open nor the stat can resolve the last component, so the mode
		// goes wholly unread and the only honest answer is to warn and carry on.
		//
		// Refusing here would refuse mostly directories that are fine, and the state
		// that slips through — search-but-not-read for this uid together with write
		// for everybody — has no deployment anyone can name. Reachable only by calling
		// the function directly, which is half of why it is worth a scenario: through
		// Open the MkdirAll above it fails first, so this branch is not on any path a
		// caller can take.
		if os.Geteuid() == 0 {
			t.Skip("running as root, who needs no search bit: both the open and the stat succeed " +
				"and the directory is judged normally")
		}
		logger, logged := tightenLogger()
		parent := t.TempDir()
		dir := filepath.Join(parent, "data")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("staging the data directory: %v", err)
		}
		// 0644 on the parent: readable, and with no execute bit for anyone, so no
		// syscall can resolve a name inside it.
		if err := os.Chmod(parent, 0o644); err != nil {
			t.Fatalf("taking the search bit off the parent: %v", err)
		}
		// Restored before t.TempDir's removal and before stageDataDir-style child
		// cleanups, which is what last-in-first-out gives: nothing can unlink the
		// child while the parent denies search.
		t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })

		if err := tightenDataDir(t.Context(), logger, dir); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: a mode that could not be read is not a mode "+
				"found wanting, and there is nothing here to refuse on", dir, err)
		}

		if want := dataDirOpenFailed; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: the errno is the only thing this branch has "+
				"to offer an operator", logged.String(), want)
		}
	})
}
