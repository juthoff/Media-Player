//go:build unix

// Tests for the four functions that decide what internal/storage does with a
// mode: tightenIndexFile, for each of the four paths the index lives in,
// tightenDataDir, for the directory holding them, plantableDataDir, the
// predicate the second of those refuses a boot on, and plantableAfterRepair,
// which decides which mode that predicate is put to once the chmod has been
// tried.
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
// there while proving nothing. Scenario 39 stages none of the three and belongs
// behind the tag all the same: what it reads is a chmod command and two mount
// options, advice that means nothing on a system with no modes to advise about.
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
//  38. the decision after the chmod is taken on the mode that stands — checks:
//     whether plantableAfterRepair refuses and, where it does, the mode it
//     names, for a repair that worked, one that changed nothing, one that took
//     only some of the bits, a directory another process widened afterwards,
//     and three failed read-backs. This is the survived-chmod refusal covered
//     on the platform the add-on ships to; scenario 29 stages the same answer
//     through a real filesystem, and only darwin can run it
//  39. the remediation text is spelled from the constants it advises on —
//     checks: the symbolic chmod against dataDirRefuseMask, and the dmask and
//     fmask mount options against dataDirMode and indexFileMode. Scenario 35
//     pins the quoting of that same command and asserts nothing about which
//     bits it names, so a mask that moved without the message moving was green
//  40. the repair mask still holds the value cmd/mediaserver writes out as its
//     umask floor — checks: dataDirTightenMask against 0o027, and that it stays
//     the complement of dataDirMode. The floor and the repair are the same bits
//     on purpose, so a file created under the floor needs no repair from here;
//     the value is shared and the constant is not, which leaves a literal in
//     another directory tracking a constant derived in this one
//  43. the warning names the exposure the mode actually carries — checks: the
//     advice returned for a read-only mode, a write-only one, one carrying both,
//     and the execute-only mode that fires the tightening and means neither
//  44. the owner predicate lets this process and root through and nobody else —
//     checks: the foreign flag foreignDataDirOwner returns for a directory owned
//     by this process's euid, by root, and by a third uid, and the uid it hands
//     back for that third one; and that it fails closed — foreign — for a nil
//     Sys() and for two values that are not a *syscall.Stat_t
//  45. the owner refusal names both uids and the command that clears it —
//     checks: the error against ErrDataDirWritable, the owner's uid as "owned by
//     uid <owner>,", this process's euid as "(uid <euid>)", the command as
//     "chown <euid> <shell-quoted directory>", and the --data-dir alternative.
//     Each uid is anchored on its surrounding words because a root runner's euid
//     is 0, which a bare substring check finds anywhere
//  235. a loose index file this start created is narrowed at info, not warned
//     about — checks: the permission bits afterwards, an INFO record carrying
//     the path and mode=0644, that no WARN record was written, and that the log
//     never says the file has been "readable for as long as" it has been there.
//     The fresh-install case of issue 734: SQLite created the file moments
//     earlier, so there is no exposure to report
//  236. a loose index file that was there before this start still warns —
//     checks: a WARN record carrying the path and mode=0644, and the readable
//     advice exposureAdvice gives for that mode. The guard that 235's quieter
//     line is reserved for files this process made
//  237. a loose data directory on a first run is narrowed at info — checks, for
//     0755 and 0777 owned by this process: the error tightenDataDir returned,
//     the mode 0750 afterwards, an INFO record carrying the path and the mode as
//     found, that no WARN record was written, and that the log never tells the
//     operator to "treat what is in it as exposed"
//  238. a loose data directory on a later run still warns — checks, for the same
//     two modes: the error, the mode 0750 afterwards, and a WARN record saying
//     the directory is "open to the rest of this machine"
//  239. a first run does not soften the refusal — checks: that a 0333 directory
//     handed over with firstRun set still answers ErrDataDirWritable. The quieter
//     log level is about a mode this server can narrow; the refusal is about one
//     it cannot, and a first run is when a plant is easiest to leave
//  240. which index names were there before Open touched anything — checks, per
//     row, the set of indexPaths existingIndexPaths reports as present: none for
//     an empty directory, exactly index.db and index.db-wal when those two are
//     staged, none when the parent directory does not exist, and all four when
//     the parent cannot be searched, because an lstat that fails for any reason
//     but absence counts as present
//  243. a loose index file missing from the snapshot but owned by somebody else
//     still warns — checks: the permission bits afterwards, a WARN record
//     carrying the path and mode=0644, the readable advice exposureAdvice gives
//     for that mode, and that no INFO record was written. A name planted between
//     existingIndexPaths' lstat and the directory's narrowing is absent from the
//     snapshot too, and this process did not create it. Staging a file owned by
//     another uid needs os.Chown, so this runs only as root and is skipped
//     otherwise — on an ordinary runner the owner comparison is reached only on
//     its this-process side, by scenario 235
//  247. the index-file owner predicate lets only this process through — checks:
//     the answer ownedByThisProcess gives for a file owned by this process's
//     euid, by a third uid, and by root (its own only on a root runner), and that it
//     fails closed — not owned — for a nil Sys(), a nil *syscall.Stat_t and a
//     value that is not one. The rows scenario 243 can stage only as root, and
//     the ones no stat can stage at all (#735)
//
// Out of scope:
//   - The owner check wired into tightenDataDir end to end. Staging a data
//     directory owned by somebody else needs a second uid, which a test process
//     cannot arrange and a root runner would ignore — the same wall the chmod
//     notes below run into. So scenarios 44 and 45 pin the predicate and the
//     message as functions, and the other direction — that a directory this
//     server owns still boots once the check is in — is held by the existing
//     false-refusal guards: 9, 31 and 33 end to end in storage_unix_test.go, and
//     27, 28 and 32 here, every one of which stages a directory this process
//     owns and expects no refusal. The two `return refuseForeignDataDir(dir,
//     uid)` statements in tightenDataDir, one on the descriptor path and one on
//     the open-failed fallback, are therefore the ones no scenario reaches. Every
//     other branch of that fallback is reached without one: the stat that fails
//     by scenario 36, the clean mode let through by 31 and 33, and the writable
//     mode refused by 30.
//   - The chmod that fails after the open succeeded, for an index file. Staging
//     it needs a file this process may open and may not chmod, and there are two
//     routes: a second uid, which a test process cannot arrange and a root runner
//     would ignore, or an immutable flag, which is darwin's for free and Linux's
//     only with a capability. That is scenario 67, in
//     tighten_immutable_darwin_test.go, which cannot live behind this file's unix
//     tag for exactly that reason. It stayed out of scope here for longer than the
//     others on the argument that it decides between a warning and a warning and
//     is not worth a platform-specific test; what changed is the price rather than
//     the argument, since scenario 29 had already brought chflags into the package
//     and the branch was the last uncovered statement in the function.
//   - The fstat that fails on a descriptor already opened, before the chmod:
//     the `return nil` under `found, err := file.Stat()`, which is the one
//     statement in tightenDataDir no scenario reaches besides the two owner
//     refusals above, and with them the reason the function measures below
//     100%. The
//     branch returns in silence by design, and there is no state a test can put a
//     live descriptor into that makes it fail. That is a claim about fstat(2)
//     rather than about this package, and it is worth spelling out because
//     "unreachable" is otherwise indistinguishable from "not tried": os.File.Stat
//     is fstat on a descriptor this function opened three statements earlier and
//     still holds, and fstat's whole error set on a directory descriptor is
//     EBADF, EFAULT, EIO and EOVERFLOW. The first is a descriptor already closed
//     and the second a bad buffer, neither of which a caller can arrange from
//     outside; the third needs a failing device and the fourth a size no
//     directory has. What is left is a filesystem that answers EIO on demand,
//     which means FUSE, and mounting one is not something a test in this package
//     may do. Anything that happens to the *path* after the open — unlinked,
//     replaced, its parent sealed — reaches the descriptor not at all, which is
//     the property the open was chosen for in the first place.
//     The fstat *after* the chmod stood here beside it for the same reason until
//     scenario 38, which reaches that one as a decision over two modes rather
//     than through a descriptor at all — which is worth having, because it is the
//     one branch in either function where a mode that cannot be read refuses the
//     boot rather than being let through.
//   - One half of the refusal, staged through a real filesystem: a data directory
//     this process can *read* and cannot chmod, so that a mode found writable
//     survives the repair. The decision behind it is scenario 38, below; what is
//     out of scope here is reaching it the long way. That is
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
//     survived-chmod path *through a real filesystem* is left to darwin. The
//     decision that path turns on is scenario 38, which stages no filesystem at
//     all and so runs everywhere this package does. Pointing the function at a
//     sticky system directory such as /tmp is still declined: it would stage
//     the state on an ordinary runner and chmod /tmp on a root one, which is
//     the trade nonregular_unix_test.go refuses for /dev, and worse here,
//     because t.TempDir lives under /tmp on Linux and on darwin /tmp is a
//     symbolic link the O_DIRECTORY open follows on purpose.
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
	"fmt"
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
		tightenIndexFile(t.Context(), logger, path, true)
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

		tightenIndexFile(t.Context(), logger, absent, true)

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

		tightenIndexFile(t.Context(), logger, link, true)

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

		tightenIndexFile(t.Context(), logger, path, true)

		// The advice rather than the lead, because the lead is the same sentence for
		// every mode the tightening fires on and the advice is not. A staged 0644 is
		// readable by others and writable by none, so the message has to carry the
		// past-read half and not the standing-write one — asserting only that it
		// warned would pass on either.
		if want := "having been readable"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: the staged mode is readable by others",
				logged.String(), want)
		}
		if unwanted := "open to change"; strings.Contains(logged.String(), unwanted) {
			t.Errorf("the log is %s, want it not to say %q: nobody but the owner could write the "+
				"staged mode, and telling an operator otherwise sends them after a breach that did "+
				"not happen", logged.String(), unwanted)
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

		tightenIndexFile(t.Context(), logger, path, true)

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

// TestPlantableAfterRepair covers the decision tightenDataDir takes once the
// chmod has been attempted: which of the two modes it is holding answers, and
// whether that mode stops the boot. See scenario 38 in the file header.
//
// A table for scenario 26's reason and for one of its own. Reaching this branch
// through a filesystem needs a chmod that fails on a directory this process can
// still read, which nothing but darwin's immutable flag lets a test stage — the
// file header's out-of-scope notes record the three routes and why the other
// two are closed. So scenario 29 covers it on a developer machine and covered
// it nowhere else. Half the rows below are states no chmod on a runner would
// produce, and the row a failed read-back stages is one the whole suite reached
// on no platform at all.
func TestPlantableAfterRepair(t *testing.T) {
	t.Parallel()

	// errRestat stands for every reason an fstat can fail on a descriptor this
	// process already holds. plantableAfterRepair tests it against nil and reads
	// nothing else out of it — the errno decides nothing here, exactly as the
	// chmod's own error decides nothing above — so a sentinel of this file's own
	// is more honest than dressing a syscall.Errno up as something the code
	// consults.
	errRestat := errors.New("the read-back failed")

	tests := []struct {
		name string
		// found is the mode read before the chmod, survived the mode read after
		// it. The caller passes a zero survived with a non-nil restatErr, having
		// no mode to pass: os.File.Stat returns a nil FileInfo alongside its
		// error. The rows that set both are staging an input the caller cannot
		// produce, on purpose.
		found, survived fs.FileMode
		restatErr       error
		wantMode        fs.FileMode
		wantPlantable   bool
		// why says what the row buys, for the reason scenario 26's does: each of
		// these is a different argument rather than a different number.
		why string
	}{
		{
			name:  "a repair that worked is not refused",
			found: 0o777, survived: 0o750,
			wantPlantable: false,
			why: "the ordinary case, and the one a mistake here turns into a restart loop: judging " +
				"the mode as found would refuse every boot after a repair this server had just " +
				"made succeed",
		},
		{
			name:  "a repair that changed nothing is refused at the mode that stands",
			found: 0o777, survived: 0o777,
			wantMode: 0o777, wantPlantable: true,
			why: "the exFAT and CIFS case ErrDataDirWritable names, and the one scenario 29 needs " +
				"an immutable flag to stage: the chmod is accepted, the mode is unchanged, and " +
				"index.db-journal is still a name anyone on the machine can create",
		},
		{
			name:  "a repair that took only some of the bits is refused at what is left",
			found: 0o777, survived: 0o770,
			wantMode: 0o770, wantPlantable: true,
			why: "the mode goes into a sentence telling an operator what to chmod, and the row " +
				"above cannot tell the two apart because there they are equal. Naming 0777 for a " +
				"directory now at 0770 sends them after bits that are already gone",
		},
		{
			name:  "a directory widened after the chmod is refused at the wider mode",
			found: 0o755, survived: 0o777,
			wantMode: 0o777, wantPlantable: true,
			why: "the direction that costs something: what was found is not plantable, so a " +
				"function judging that instead would hand back a handle over a directory another " +
				"process opened to everyone between the chmod and the read-back",
		},
		{
			name:  "a read-back that failed refuses the mode already found wanting",
			found: 0o777, survived: 0, restatErr: errRestat,
			wantMode: 0o777, wantPlantable: true,
			why: "the branch no test on any platform reached. A repair whose result cannot be seen " +
				"is not a repair, and the caller has no mode to pass here — so a function reading " +
				"survived takes the zero, finds it private, and lets a directory found wide open " +
				"through in silence",
		},
		{
			name:  "a read-back that failed on a root-owned mount refuses nothing",
			found: 0o755, survived: 0, restatErr: errRestat,
			wantPlantable: false,
			why: "the false-refusal guard on that same branch. Reaching it means only that the " +
				"wider mask was dirty, and 0755 trips that without anybody but root being able to " +
				"create a name — refusing every unreadable read-back is a restart loop on an " +
				"ordinary /data this process cannot chmod either",
		},
		{
			name:  "a read-back that failed does not consult the mode it could not read",
			found: 0o777, survived: 0o750, restatErr: errRestat,
			wantMode: 0o777, wantPlantable: true,
			why: "the answer comes from found because restatErr is set, not because the zero the " +
				"caller passes happens to be harmless. This is what keeps that zero from becoming " +
				"load-bearing the day somebody passes the last mode they saw instead",
		},
		{
			name:  "a read-back that failed refuses nothing on a mode that was never plantable",
			found: 0o755, survived: 0o777, restatErr: errRestat,
			wantPlantable: false,
			why: "the mirror of the row above, so the axis is guarded both ways as the two rows " +
				"before it are: a function reaching for survived under an error would find 0777, " +
				"refuse, and turn an unreadable read-back on an ordinary mount into a boot that " +
				"never happens",
		},
		{
			name:  "the bits above the permission bits reach the message intact",
			found: fs.ModeDir | fs.ModeSticky | 0o777, survived: fs.ModeDir | fs.ModeSticky | 0o777,
			wantMode: fs.ModeDir | fs.ModeSticky | 0o777, wantPlantable: true,
			why: "not the mask, which is scenario 26's — what this pins is that the whole mode is " +
				"handed on rather than Perm()'d, because refuseWritableDataDir prints dtrwxrwxrwx " +
				"where a plain directory prints drwxrwxrwx, and an operator shown a bare 0777 " +
				"cannot tell that theirs was the case dataDirRefuseMask considered",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether plantableAfterRepair refuses, and where
			// it does, the mode it names.
			t.Parallel()

			mode, plantable := plantableAfterRepair(tc.found, tc.survived, tc.restatErr)

			if plantable != tc.wantPlantable {
				t.Fatalf("plantableAfterRepair(%v, %v, %v) = _, %t, want %t: %s",
					tc.found, tc.survived, tc.restatErr, plantable, tc.wantPlantable, tc.why)
			}
			// Asserted only where it refuses. Beside a false the mode is not
			// something any caller reads — tightenDataDir tests the boolean and
			// returns nil — so pinning it would freeze a detail into the contract
			// that a later "return whichever mode you judged" would trip for no
			// reader's benefit.
			if !tc.wantPlantable {
				return
			}
			if mode != tc.wantMode {
				t.Errorf("plantableAfterRepair(%v, %v, %v) = %v, want %v: %s",
					tc.found, tc.survived, tc.restatErr, mode, tc.wantMode, tc.why)
			}
		})
	}
}

// TestTightenDataDir covers the states a data directory can be in when the
// function reaches it: scenarios 27, 28, 32, 34, 35 and 36 in the file header.
// The state this test cannot stage — readable, writable and beyond this process
// to chmod — is scenario 38 as a decision and scenario 29 as a boot, and only
// immutable_darwin_test.go can stage the second.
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

		if err := tightenDataDir(t.Context(), logger, dir, false); err != nil {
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

		if err := tightenDataDir(t.Context(), logger, dir, false); err != nil {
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

		if err := tightenDataDir(t.Context(), logger, link, false); err != nil {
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

		if err := tightenDataDir(t.Context(), logger, dir, false); err != nil {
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

		err := tightenDataDir(t.Context(), logger, dir, false)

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

		if err := tightenDataDir(t.Context(), logger, dir, false); err != nil {
			t.Fatalf("tightenDataDir(%s) = %v, want nil: a mode that could not be read is not a mode "+
				"found wanting, and there is nothing here to refuse on", dir, err)
		}

		if want := dataDirOpenFailed; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: the errno is the only thing this branch has "+
				"to offer an operator", logged.String(), want)
		}
	})
}

// TestDataDirTightenMaskValue covers the value cmd/mediaserver's process umask
// mirrors. See scenario 40 in the file header.
//
// Its own function, for the reason TestRefuseWritableDataDir below gives about
// its own: it stages no filesystem, so hanging it off a scenario that needs a
// chmod would let a root runner skip the drift check away with it.
//
// It asserts a literal rather than reaching for cmd/mediaserver's constant,
// which it cannot see — that package is a main and its tests are forced into
// package main, so nothing there can import this one's unexported constants
// either. Both ends therefore pin the same stated number independently, which is
// the shape withoutpath_test.go already records for a value duplicated rather
// than shared: tested twice, with neither test reaching across.
func TestDataDirTightenMaskValue(t *testing.T) {
	t.Parallel()

	t.Run("the repair mask is the value the process umask floor mirrors", func(t *testing.T) {
		// Attributes checked: dataDirTightenMask against the literal
		// cmd/mediaserver writes out, and against the complement of dataDirMode.
		t.Parallel()

		// The number cmd/mediaserver's processUmask is written as. Spelled here
		// rather than derived from dataDirRefuseMask, because deriving it would
		// re-state the constant's own definition and go green on exactly the
		// change this is here to catch: widening the refusal moves the derived
		// value, and the floor in the other directory would not move with it.
		const floor fs.FileMode = 0o027

		if dataDirTightenMask != floor {
			t.Errorf("dataDirTightenMask = %#o, want %#o — cmd/mediaserver's processUmask is that "+
				"number written out as a literal so the floor under everything the process creates "+
				"and the repair this package applies agree. Moving this constant without moving "+
				"that one leaves files created below the floor for this pass to find",
				dataDirTightenMask, floor)
		}

		// The relation that makes the value the right one rather than a number
		// two places happen to share: what is cleared is what dataDirMode does
		// not grant. If the directory this server wants ever stops being 0750,
		// the floor is wrong even when both literals still read 0o027.
		if want := fs.FileMode(0o777) &^ dataDirMode; dataDirTightenMask != want {
			t.Errorf("dataDirTightenMask = %#o, want %#o — it is dataDirMode read backwards, and "+
				"cmd/mediaserver's floor mirrors it on that basis. A dataDirMode that moved without "+
				"this moving would leave the floor describing a mode nothing wants",
				dataDirTightenMask, want)
		}
	})
}

// TestRefuseWritableDataDir covers the one part of the refusal's message that
// this package also decides in code: the modes it tells an operator to set. See
// scenario 39 in the file header.
//
// Its own function and not a subtest of TestTightenDataDir, because it stages no
// filesystem at all. refuseWritableDataDir is handed a path and a mode and hands
// back the error, so there is no directory to chmod, no descriptor to open and
// no root runner to skip for. Scenario 35 asserts on the same message and has to
// do all three, which is what makes it the wrong place to hang this: a runner
// that skips that scenario would take the drift check with it.
func TestRefuseWritableDataDir(t *testing.T) {
	t.Parallel()

	// One directory and one mode, neither of which decides anything below. Both
	// are named the way an operator would recognise them rather than left as
	// placeholders, because a failure prints the whole message.
	const dir = "/data"
	const found = fs.ModeDir | 0o777

	t.Run("the remediation text is spelled from the constants it advises on", func(t *testing.T) {
		// Attributes checked: the symbolic chmod against dataDirRefuseMask, and the
		// dmask and fmask mount options against dataDirMode and indexFileMode.
		t.Parallel()

		msg := refuseWritableDataDir(dir, found).Error()

		// The chmod's symbolic form, derived here rather than restated. Nothing in the
		// package turns 0o022 into "g-w,o-w" — the message spells it by hand — so this
		// table is the whole of what stands between dataDirRefuseMask moving and a
		// remediation naming the wrong bits. Clear clauses and not set ones, because
		// clearing is the only direction this message ever advises: every bit in the
		// mask is one the operator has to take away.
		symbolicClear := func(m fs.FileMode) string {
			classes := []struct {
				ch    rune
				shift uint
			}{{'u', 6}, {'g', 3}, {'o', 0}}
			bits := []struct {
				ch   rune
				mask fs.FileMode
			}{{'r', 4}, {'w', 2}, {'x', 1}}
			var clauses []string
			for _, c := range classes {
				for _, b := range bits {
					if m&(b.mask<<c.shift) != 0 {
						clauses = append(clauses, fmt.Sprintf("%c-%c", c.ch, b.ch))
					}
				}
			}
			return strings.Join(clauses, ",")
		}

		if want := "chmod " + symbolicClear(dataDirRefuseMask); !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want the command to be %q: the chmod an operator pastes has "+
				"to clear every bit the refusal fires on, and this message names them by hand — a "+
				"mask that moved without the text moving leaves them running a command that changes "+
				"nothing they were refused over", msg, want)
		}

		// The mount options are formatted from the constants at the call site, so what
		// is left to get wrong is the rendering. Built independently here — four octal
		// digits, dmask first, one comma, no space — because %o where %04o was meant,
		// or the two the wrong way round, is a remount that fails or quietly sets the
		// wrong floor while both constants are perfectly correct.
		if want := fmt.Sprintf("dmask=%04o,fmask=%04o",
			0o777&^dataDirMode, 0o777&^indexFileMode); !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want the remount to be %q: dmask and fmask name the bits a "+
				"mount takes away, so each is the complement of the mode this server would have "+
				"narrowed the path to itself", msg, want)
		}
	})
}

// TestExposureAdvice covers what the tightening tells an operator to assume. See
// scenario 43 in the file header.
//
// Its own function and no filesystem, for scenario 39's reason: the subject is a
// decision over a mode, so a test that staged a file to reach it would be
// staging a file to reach a switch statement.
func TestExposureAdvice(t *testing.T) {
	t.Parallel()

	t.Run("the warning names the exposure the mode actually carries", func(t *testing.T) {
		// Attributes checked, per row: whether the returned advice mentions having
		// been readable, having been open to change, or both.
		t.Parallel()

		// The rows are the four shapes nonOwnerPermBits fires on, and they differ in
		// what an operator has to do rather than in which bit is set. The 0620 row is
		// the one the old message got wrong: it said "readable" of a file nobody else
		// could read, and left unsaid the thing that actually mattered about it.
		tests := []struct {
			name  string
			perm  fs.FileMode
			read  bool
			write bool
			why   string
		}{
			{
				name:  "group-read",
				perm:  0o640,
				read:  true,
				write: false,
				why:   "the ordinary case: SQLite's own 0644 less a 0027 umask, which is what a fresh index arrives at",
			},
			{
				name:  "group-write-only",
				perm:  0o620,
				read:  false,
				write: true,
				why:   "the mode the old message got backwards: it said readable of a file nobody else could read, and said nothing about the thing that actually mattered",
			},
			{
				name:  "other-write",
				perm:  0o602,
				read:  false,
				write: true,
				why:   "the same from the other class, and the pair says the halves are read off the bits rather than off which class set them",
			},
			{
				name:  "execute-only",
				perm:  0o011,
				read:  false,
				write: false,
				why:   "in nonOwnerPermBits and in neither half: an execute bit on a database file grants no read and no write, so there is nothing to assume and the repair is a tidy-up",
			},
			{
				name:  "world",
				perm:  0o666,
				read:  true,
				write: true,
				why:   "both halves, and the row that says they are joined rather than one replacing the other",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				got := exposureAdvice(tt.perm)

				if gotRead := strings.Contains(got, "having been readable"); gotRead != tt.read {
					t.Errorf("exposureAdvice(%#o) mentions a past read = %t, want %t — %s: %s",
						tt.perm, gotRead, tt.read, tt.why, got)
				}
				if gotWrite := strings.Contains(got, "open to change"); gotWrite != tt.write {
					t.Errorf("exposureAdvice(%#o) mentions a standing write = %t, want %t — %s: %s",
						tt.perm, gotWrite, tt.write, tt.why, got)
				}
			})
		}
	})
}

// otherUID returns a uid that is neither this process's euid nor root's, for
// the scenarios that need a directory owned by somebody else.
//
// Derived from the euid rather than written as a literal, so the rows built on
// it mean the same thing on a root runner, where the euid is 0 and the
// literal 0 is the add-on's own /data, as on a developer machine, where any
// fixed number might happen to be the account running the tests. avoid is a
// further uid the result must not equal, for a caller that wants its owner to
// be told apart from a value it already prints.
func otherUID(avoid uint32) uint32 {
	euid := uint32(os.Geteuid())
	for _, candidate := range []uint32{euid + 1, euid + 2, euid + 3} {
		if candidate != 0 && candidate != euid && candidate != avoid {
			return candidate
		}
	}
	// Unreachable: three consecutive values cannot all collide with two.
	return 1
}

// TestForeignDataDirOwner covers the predicate tightenDataDir refuses a boot on
// when the data directory belongs to somebody else. See scenario 44 in the file
// header.
//
// A table over Sys() values rather than staged directories, for scenario 26's
// reason and for one of its own: a directory owned by a third uid is exactly
// what a test process cannot create, so the only way to put that row in front
// of the predicate at all is to hand it the *syscall.Stat_t a stat of one would
// have returned.
func TestForeignDataDirOwner(t *testing.T) {
	t.Parallel()

	euid := uint32(os.Geteuid())
	third := otherUID(euid)

	tests := []struct {
		name string
		// sys is what fs.FileInfo.Sys() would hand the predicate.
		sys         any
		wantForeign bool
		// checkUID says whether the returned uid is part of the row's contract.
		// It is only on the foreign row with a real owner: on the rows that are
		// let through the uid is read by nobody, and on the fail-closed rows
		// there is no owner to report.
		checkUID bool
		wantUID  uint32
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:        "a directory owned by this process is not foreign",
			sys:         &syscall.Stat_t{Uid: euid},
			wantForeign: false,
			why: "the directory this server created on its first boot, and the false-refusal " +
				"guard: answering true here is a restart loop on every install",
		},
		{
			name:        "a directory owned by root is not foreign",
			sys:         &syscall.Stat_t{Uid: 0},
			wantForeign: false,
			why: "the add-on's /data is created by the supervisor as root, and root can replace " +
				"anything on the machine whoever owns the directory — refusing it buys nothing " +
				"and stops every add-on install from booting",
		},
		{
			name:        "a directory owned by a third uid is foreign and names that uid",
			sys:         &syscall.Stat_t{Uid: third},
			wantForeign: true,
			checkUID:    true,
			wantUID:     third,
			why: "the case issue 138 is about: whoever owns the directory can chmod it back open " +
				"after this server narrowed it, so the mode check alone vouches for nothing. The " +
				"uid goes into the refusal so an operator knows whose directory it is",
		},
		{
			name:        "a nil Sys value fails closed",
			sys:         nil,
			wantForeign: true,
			why: "an owner that could not be determined is not an owner that is fine — the same " +
				"stance openSigningKey takes for the key beside the index",
		},
		{
			name:        "a value that is not a Stat_t fails closed",
			sys:         "not a stat",
			wantForeign: true,
			why: "a filesystem or platform that hands back something else has told this server " +
				"nothing about the owner, and letting it through is the open branch the check exists " +
				"to remove",
		},
		{
			name:        "a Stat_t value rather than a pointer fails closed",
			sys:         syscall.Stat_t{Uid: euid},
			wantForeign: true,
			why: "carries this process's own uid, so a predicate that read the owner out of any " +
				"Stat_t-shaped value would let it through — what Sys() returns on unix is a pointer, " +
				"and the assertion is on exactly that type",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the foreign flag foreignDataDirOwner returns and,
			// on the row with a third owner, the uid it hands back.
			t.Parallel()

			uid, foreign := foreignDataDirOwner(tc.sys)

			if foreign != tc.wantForeign {
				t.Fatalf("foreignDataDirOwner(%#v) = _, %t, want %t (euid %d): %s",
					tc.sys, foreign, tc.wantForeign, euid, tc.why)
			}
			if tc.checkUID && uid != tc.wantUID {
				t.Errorf("foreignDataDirOwner(%#v) = %d, _, want %d: %s", tc.sys, uid, tc.wantUID, tc.why)
			}
		})
	}
}

// TestOwnedByThisProcess covers the predicate tightenIndexFile uses to decide
// whether a loose index file missing from the snapshot is this start's own. See
// scenario 247 in the file header.
//
// A table over Sys() values, for TestForeignDataDirOwner's reason: a file owned
// by a third uid is what a test process cannot create, and a nil or foreign Sys()
// is what no stat on either platform hands back.
func TestOwnedByThisProcess(t *testing.T) {
	t.Parallel()

	euid := uint32(os.Geteuid())
	third := otherUID(euid)

	tests := []struct {
		name string
		// sys is what fs.FileInfo.Sys() would hand the predicate.
		sys  any
		want bool
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name: "a file owned by this process is its own",
			sys:  &syscall.Stat_t{Uid: euid},
			want: true,
			why:  "the file SQLite created moments earlier on a fresh install, which is narrowed at info",
		},
		{
			name: "a file owned by a third uid is not",
			sys:  &syscall.Stat_t{Uid: third},
			want: false,
			why:  "a name planted between existingIndexPaths' lstat and the directory's narrowing; it warns",
		},
		{
			name: "a file owned by root is not, unlike the data directory",
			sys:  &syscall.Stat_t{Uid: 0},
			want: euid == 0, // a root runner's own file
			why: "root is exempt in foreignDataDirOwner because the supervisor creates /data, but " +
				"nothing but this server creates an index file, so a root-owned one is not this start's",
		},
		{
			name: "a nil Sys value fails closed",
			sys:  nil,
			want: false,
			why:  "an owner that could not be read counts as somebody else, as in foreignDataDirOwner",
		},
		{
			name: "a nil Stat_t pointer fails closed",
			sys:  (*syscall.Stat_t)(nil),
			want: false,
			why:  "the typed nil the assertion succeeds on; reading Uid through it would panic",
		},
		{
			name: "a value that is not a Stat_t fails closed",
			sys:  "not a stat",
			want: false,
			why:  "a platform that hands back something else has said nothing about the owner",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the answer ownedByThisProcess returns.
			t.Parallel()

			if got := ownedByThisProcess(tc.sys); got != tc.want {
				t.Errorf("ownedByThisProcess(%#v) = %t, want %t (euid %d): %s", tc.sys, got, tc.want, euid, tc.why)
			}
		})
	}
}

// TestRefuseForeignDataDir covers the message a boot is refused with when the
// data directory belongs to somebody else. See scenario 45 in the file header.
//
// No filesystem, for TestRefuseWritableDataDir's reason: the function is handed
// a path and a uid and hands back the error, so there is nothing to stage and
// no root runner to skip for.
func TestRefuseForeignDataDir(t *testing.T) {
	t.Parallel()

	t.Run("the owner refusal names both uids and the command that clears it", func(t *testing.T) {
		// Attributes checked: the error against ErrDataDirWritable, "owned by uid
		// <owner>,", "(uid <euid>)", "chown <euid> <shell-quoted directory>", and
		// the --data-dir alternative.
		t.Parallel()

		// A space in a parent component, for scenario 35's reason: the command in
		// this message is the one meant to be pasted into a shell, and unquoted it
		// names two paths that are not this directory.
		const dir = "/Volumes/My Media/data"
		euid := os.Geteuid()
		// Kept away from 1 as well as from the euid and root, so that the decimal
		// owner is not a substring of anything incidental in the message.
		owner := otherUID(1)

		err := refuseForeignDataDir(dir, owner)

		if !errors.Is(err, ErrDataDirWritable) {
			t.Fatalf("refuseForeignDataDir(%s, %d) = %v, want ErrDataDirWritable: cmd/mediaserver tells "+
				"a refused data directory apart by that sentinel, and a directory somebody else can "+
				"chmod back open is the same refusal as one already open", dir, owner, err)
		}
		msg := err.Error()

		// Each uid anchored on the words around it, never as a bare decimal: on a
		// root runner — the container this refusal exists for — the euid is 0,
		// and "0" is a substring of almost any message, so a bare check could
		// not fail there.
		if want := fmt.Sprintf("owned by uid %d,", owner); !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want it to contain %q: an operator has to know "+
				"whose directory it is before they can decide whether that is expected", msg, want)
		}
		if want := fmt.Sprintf("(uid %d)", euid); !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want it to contain %q: the fix is to make the two "+
				"match, and a message naming only one leaves the other to be looked up", msg, want)
		}

		// The euid and the quoted directory as one command, not merely somewhere in
		// the message — the sentence naming the directory may well carry it bare,
		// so a check for the path alone passes on that occurrence and never looks
		// at the command, and the chown has to name the uid this server runs as.
		if want := fmt.Sprintf("chown %d %s", euid, shellQuote(dir)); !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want it to contain %q: this is a string meant to be "+
				"pasted into a shell, unquoted it names two paths that are not this directory, "+
				"and chowned to any other uid it leaves the refusal standing", msg, want)
		}

		if want := "--data-dir"; !strings.Contains(msg, want) {
			t.Errorf("the refusal is %s, want it to mention %s: pointing the server at a directory "+
				"it owns is the alternative for an operator who cannot chown this one", msg, want)
		}
	})
}

// TestTightenIndexFileFirstSeen covers whether a loose index file is worth a
// warning, which depends on whether it was there before this start. See
// scenarios 235 and 236 in the file header.
func TestTightenIndexFileFirstSeen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		existedBefore bool
		// wantLevel is the level the narrowing is reported at.
		wantLevel slog.Level
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:          "a loose file this start created is narrowed at info",
			existedBefore: false,
			wantLevel:     slog.LevelInfo,
			why: "SQLite created this file moments earlier at its own 0644 less the umask, so " +
				"nobody has had a chance to read it — a warning here fires on every fresh install " +
				"and teaches an operator to skip the line that matters",
		},
		{
			name:          "a loose file that was there before this start still warns",
			existedBefore: true,
			wantLevel:     slog.LevelWarn,
			why: "a restored backup or an install predating the tightening has been readable for " +
				"as long as it has been there, and the warning is the only place that survives the repair",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the permission bits afterwards, the level of the
			// record carrying path and mode=0644, the absence of the other level, and
			// whether the readable advice appears.
			t.Parallel()

			const staged fs.FileMode = 0o644
			logger, logged := tightenLogger()
			path := filepath.Join(t.TempDir(), "index.db")
			stageIndexFile(t, path, staged)

			tightenIndexFile(t.Context(), logger, path, tc.existedBefore)

			if got, want := permOf(t, path), fs.FileMode(indexFileMode); got != want {
				t.Errorf("the index is mode %#o afterwards, want %#o: the level of the report changes, "+
					"the repair does not", got, want)
			}

			pair := "path=" + path + " mode=0644"
			if !recordCarrying(recordsAt(logged, tc.wantLevel), pair) {
				t.Errorf("the log is %s, want a level=%s record carrying %q: %s",
					logged.String(), tc.wantLevel, pair, tc.why)
			}

			advice := "readable for as long as"
			if tc.existedBefore {
				if !strings.Contains(logged.String(), advice) {
					t.Errorf("the log is %s, want it to say %q: %s", logged.String(), advice, tc.why)
				}
				return
			}
			if warned := recordsAt(logged, slog.LevelWarn); len(warned) != 0 {
				t.Errorf("the log has WARN records %q, want none: %s", warned, tc.why)
			}
			if strings.Contains(logged.String(), advice) {
				t.Errorf("the log is %s, want it not to say %q: %s", logged.String(), advice, tc.why)
			}
		})
	}
}

// TestTightenIndexFileForeignOwner covers the owner check that keeps a file
// missing from the snapshot from being taken for one this start created. See
// scenario 243 in the file header.
func TestTightenIndexFileForeignOwner(t *testing.T) {
	t.Parallel()

	t.Run("a loose file absent from the snapshot but owned by somebody else still warns", func(t *testing.T) {
		// Attributes checked: the permission bits afterwards, a level=WARN record
		// carrying path and mode=0644, the readable advice, and that no level=INFO
		// record was written.
		t.Parallel()

		// existedBefore=false is what a name planted after existingIndexPaths ran
		// looks like: the lstat found nothing, so the snapshot cannot vouch for it.
		// What can is the owner — everything this start created is this process's
		// own — so a file belonging to another uid is the planter's and is warned
		// about as found. Only root can hand a file to another uid, and only root
		// can then fchmod it, which is the deployment this branch is written for.
		if os.Geteuid() != 0 {
			t.Skip("staging a file owned by another uid needs os.Chown, which only root may do; " +
				"run the package as root to reach this branch")
		}
		const staged fs.FileMode = 0o644
		logger, logged := tightenLogger()
		path := filepath.Join(t.TempDir(), "index.db")
		stageIndexFile(t, path, staged)
		owner := otherUID(0)
		if err := os.Chown(path, int(owner), -1); err != nil {
			t.Fatalf("handing the staged index to uid %d: %v", owner, err)
		}

		tightenIndexFile(t.Context(), logger, path, false)

		if got, want := permOf(t, path), fs.FileMode(indexFileMode); got != want {
			t.Errorf("the index is mode %#o afterwards, want %#o: whose file it is changes what is "+
				"said, not the repair", got, want)
		}
		pair := "path=" + path + " mode=0644"
		if !recordCarrying(recordsAt(logged, slog.LevelWarn), pair) {
			t.Errorf("the log is %s, want a level=WARN record carrying %q: a file owned by uid %d "+
				"was not created by this process, whatever the snapshot says", logged.String(), pair, owner)
		}
		if want := "having been readable"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q: a file somebody else left is one to treat "+
				"as exposed", logged.String(), want)
		}
		if noted := recordsAt(logged, slog.LevelInfo); len(noted) != 0 {
			t.Errorf("the log has INFO records %q, want none: the quieter line is reserved for files "+
				"this process made, and this one belongs to uid %d", noted, owner)
		}
	})
}

// TestTightenDataDirFirstRun covers whether narrowing a loose data directory is
// worth a warning, which depends on whether this is the server's first run in
// it. See scenarios 237 and 238 in the file header.
func TestTightenDataDirFirstRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		staged   fs.FileMode
		firstRun bool
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:     "a 0755 directory on a first run is narrowed at info",
			staged:   0o755,
			firstRun: true,
			why: "an ordinary directory made under a 022 umask before the server ever wrote into " +
				"it — there is nothing in it to have been exposed",
		},
		{
			name:     "a 0777 directory on a first run is narrowed at info",
			staged:   0o777,
			firstRun: true,
			why: "the widest mode this process can still narrow; on a first run the index and the " +
				"signing key have not been written yet, so there is nothing to treat as exposed",
		},
		{
			name:     "a 0755 directory on a later run still warns",
			staged:   0o755,
			firstRun: false,
			why: "an index already lives in it, and whoever reads this line is the only one who can " +
				"judge whether the signing key beside it needs replacing",
		},
		{
			name:     "a 0777 directory on a later run still warns",
			staged:   0o777,
			firstRun: false,
			why:      "the same judgement over the widest mode",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error tightenDataDir returned, the mode
			// afterwards, the level of the record carrying path and the mode as found,
			// and on a first run that no WARN record was written and that the
			// exposure advice is absent.
			t.Parallel()

			logger, logged := tightenLogger()
			dir := stageDataDir(t, tc.staged)

			if err := tightenDataDir(t.Context(), logger, dir, tc.firstRun); err != nil {
				t.Fatalf("tightenDataDir(%s, firstRun=%t) = %v, want nil: the directory is this "+
					"process's own and narrows to 0750", dir, tc.firstRun, err)
			}
			if got, want := permOf(t, dir), fs.FileMode(dataDirMode); got != want {
				t.Errorf("the data directory is mode %#o afterwards, want %#o: the level of the report "+
					"changes, the repair does not", got, want)
			}

			pair := fmt.Sprintf("path=%s mode=%#o", dir, tc.staged)
			if !tc.firstRun {
				warned := recordsAt(logged, slog.LevelWarn)
				if !recordCarrying(warned, pair) || !recordCarrying(warned, "open to the rest of this machine") {
					t.Errorf("the log is %s, want a level=WARN record saying the directory is open to "+
						"the rest of this machine and carrying %q: %s", logged.String(), pair, tc.why)
				}
				return
			}
			if !recordCarrying(recordsAt(logged, slog.LevelInfo), pair) {
				t.Errorf("the log is %s, want a level=INFO record carrying %q: the narrowing is still "+
					"reported, only not as a fault — %s", logged.String(), pair, tc.why)
			}
			if warned := recordsAt(logged, slog.LevelWarn); len(warned) != 0 {
				t.Errorf("the log has WARN records %q, want none: %s", warned, tc.why)
			}
			if unwanted := "treat what is in it as exposed"; strings.Contains(logged.String(), unwanted) {
				t.Errorf("the log is %s, want it not to say %q: %s", logged.String(), unwanted, tc.why)
			}
		})
	}
}

// TestTightenDataDirFirstRunStillRefuses covers the refusal a first run must
// not soften. See scenario 239 in the file header.
func TestTightenDataDirFirstRunStillRefuses(t *testing.T) {
	t.Parallel()

	t.Run("an unreadable writable directory is refused on a first run too", func(t *testing.T) {
		// Attributes checked: the error tightenDataDir returned, against
		// ErrDataDirWritable.
		t.Parallel()

		// 0333 through the fallback, scenario 30's mode: no descriptor opens, the
		// mode read over the path is writable by everybody, and nothing about a first
		// run makes a directory anybody can plant index.db-journal in safe to boot.
		if os.Geteuid() == 0 {
			t.Skip("running as root, whose open of a 0333 directory succeeds: no refusal is " +
				"produced, first run or not")
		}
		logger, _ := tightenLogger()
		dir := stageDataDir(t, 0o333)

		if err := tightenDataDir(t.Context(), logger, dir, true); !errors.Is(err, ErrDataDirWritable) {
			t.Fatalf("tightenDataDir(%s, firstRun=true) = %v, want ErrDataDirWritable: the first run "+
				"quiets the report of a mode this server can narrow, never the refusal of one it "+
				"cannot — and a first run is when a plant is easiest to leave", dir, err)
		}
	})
}

// TestExistingIndexPaths covers which of the index names Open records as
// already there before it creates anything. See scenario 240 in the file header.
func TestExistingIndexPaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stage prepares the directory and returns the index path to ask about.
		stage func(t *testing.T) string
		// want lists the suffixes, appended to the index path, that must be
		// reported present; every other name in indexPaths must not be.
		want []string
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name: "an empty directory has no index names",
			stage: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "index.db")
			},
			want: nil,
			why:  "the fresh-install case: every file this start creates is its own, and none is worth a warning",
		},
		{
			name: "the staged names and only those are present",
			stage: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "index.db")
				stageIndexFile(t, path, 0o600)
				stageIndexFile(t, path+"-wal", 0o600)
				return path
			},
			want: []string{"", "-wal"},
			why: "a restart after a crash leaves the index and its log behind, and each is judged " +
				"on whether it was there, not on whether its neighbour was",
		},
		{
			name: "a parent directory that does not exist has no index names",
			stage: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing", "index.db")
			},
			want: nil,
			why:  "a fresh checkout under make run, where Open's MkdirAll creates the data directory itself",
		},
		{
			name: "a parent that cannot be searched counts every name as present",
			stage: func(t *testing.T) string {
				if os.Geteuid() == 0 {
					t.Skip("running as root, who needs no search bit: every lstat answers ENOENT")
				}
				parent := filepath.Join(t.TempDir(), "sealed")
				if err := os.Mkdir(parent, 0o700); err != nil {
					t.Fatalf("staging the parent directory: %v", err)
				}
				if err := os.Chmod(parent, 0o600); err != nil {
					t.Fatalf("taking the search bit off the parent: %v", err)
				}
				t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
				return filepath.Join(parent, "index.db")
			},
			want: []string{"", "-wal", "-shm", "-journal"},
			why: "an lstat that fails for any reason but absence cannot vouch that the name is " +
				"new, so it errs towards the warning rather than towards silence",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: for each of the four indexPaths, whether
			// existingIndexPaths reports it present.
			t.Parallel()

			path := tc.stage(t)
			want := make(map[string]bool, len(tc.want))
			for _, suffix := range tc.want {
				want[path+suffix] = true
			}

			got := existingIndexPaths(statIndexPaths(path))

			for _, p := range indexPaths(path) {
				if got[p] != want[p] {
					t.Errorf("existingIndexPaths(%s)[%s] = %t, want %t (whole result %v): %s",
						path, p, got[p], want[p], got, tc.why)
				}
			}
		})
	}
}
