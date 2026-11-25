//go:build unix

// Tests for the permissions Open leaves on the data directory and on the index
// inside it.
//
// A separate file, and build-tagged, because a permission bit is what every
// scenario below stages and asserts on — and on Windows a permission bit is not
// what decides either outcome. The same setup there would neither produce a
// world-readable directory nor be repaired by a chmod, so an untagged version of
// this file would pass on that platform while asserting nothing at all. The rest
// of what Open does is portable and lives in storage_test.go.
//
// Package storage_test, continuing the external package storage_test.go
// establishes and reusing its helpers: what is being asserted is what
// cmd/mediaserver gets from calling Open the way it does.
//
// Scenarios:
//  9. a data directory that already exists world-readable, with an index already
//     in it, is reported and
//     tightened — checks: that Open returned no error at all, the permission bits
//     on the directory afterwards, that its owner and group bits survived, and
//     the warning text with its path and mode attributes. The Open() = nil check
//     is not scaffolding for the ones after it: tightenDataDir can now fail the
//     boot, and this is the only end-to-end guard that an ordinary directory it
//     *can* narrow still starts. Simplifying it away would leave a refusal one
//     bit too wide to be caught anywhere but tighten_unix_test.go's scenario 27
//  10. the index and the files SQLite keeps beside it are not readable beyond
//     their owner — checks, for a fresh index and for one that was already at
//     0644: the permission bits on index.db and on the -wal and -shm files
//     beside it, that at least one of those two companions was there to be
//     checked at all, the warning text with its path and mode attributes, and
//     that the index is still usable afterwards
//  30. a data directory this process cannot read is judged over its path rather
//     than waved through — checks: the error against ErrDataDirWritable, that it
//     is neither ErrIndexSymlink nor ErrIndexNotRegular even with a link planted
//     at the index, that no handle came back with it, the warning that the
//     directory could not be opened, the path and mode named in the message, the
//     shell-quoted directory in the remediation command, and that the planted
//     link's target was never created. A mode of 0333 was the way past the whole
//     refusal: create-and-traverse for everybody and readable by nobody, so the
//     descriptor the mode is normally read through never opens, and a branch that
//     answered that with a warning alone let everything behind it proceed. The
//     planted link is what makes the ordering assertion falsifiable — with an
//     empty directory refusePlantedIndex returns nil whichever order the two
//     checks run in, so the pair of sentinel assertions could not fail
//  31. a data directory this process cannot read but nobody can write is started
//     over — checks: that Open returned no error, that the index it returns
//     answers a query, the warning that the directory could not be opened, and
//     the directory's permission bits afterwards. The false-refusal guard for the
//     fallback scenario 30 pins the refusing half of: 0311 fails the same open
//     that 0333 does and must still start, which is what stops the fallback being
//     "simplified" into an unconditional refusal on a failed open
//  33. a data directory reached through a symbolic link whose target cannot be
//     opened is started over — checks: that Open returned no error, that it is
//     not ErrDataDirWritable, that the index answers a query, the warning that
//     the directory could not be opened, and that the path is still a link. The
//     regression test for the fallback's own bug, which read the link's mode
//     instead of its target's; see the note below on which platform it
//     discriminates on
//  241. a first run in a data directory that was already standing open warns
//     about nothing — checks: that Open returned no error, that no level=WARN
//     record was written at all, and a level=INFO record carrying the
//     directory's path and mode=0777. Issue 734: no index name existed, so there
//     was nothing in the directory to have been exposed
//  242. a fresh install warns about nothing — checks: that Open on a path under
//     a new directory returned no error and that no level=WARN record was
//     written. Before #737, under the usual 022 umask SQLite created index.db
//     and its companions at 0644, which is exactly the four false warnings issue
//     734 reports; they now start at 0600 (scenario 248), so this stands as the
//     guard that a fresh install stays quiet should that creation ever fail
//  248. a fresh install creates every index file owner-only — checks: that Open
//     on a path under a new directory returned no error, that index.db, -wal and
//     -shm are mode 0600 afterwards, and that no record says an index file this
//     start created was narrowed: a file that needed narrowing was group-readable
//     between its creation and tightenIndex, the window issue 737 closes. The
//     same 077-umask caveat as 242 applies
//  263. a signing key left in an open data directory whose index is gone makes
//     the start not a first run (#736) — checks: that Open, handed the key's
//     path in Options.PriorState, returned no error, a level=WARN record saying
//     the directory is open to the rest of this machine, a level=WARN record
//     carrying its path and mode=0777, and that no level=INFO record says the
//     directory is being set up for the first time
//  264. a thumbnail cache directory left the same way does the same (#736) —
//     checks: as 263, with a directory rather than a file at a PriorState path
//  265. a dangling symbolic link at a PriorState path does the same (#736) —
//     checks: as 263. The link's target does not exist, so os.Stat would call
//     the path absent; this is the guard that the check is os.Lstat
//  266. PriorState paths none of which exist leave the start a first run (#736)
//     — checks: that Open returned no error, that no level=WARN record was
//     written at all, and a level=INFO record carrying the directory's path and
//     mode=0777: the false-positive guard for 263 to 265
//  267. anyPresent, called directly, answers for the cases Open's scenarios do
//     not reach (#736) — checks: its return value for a nil and an empty list
//     (false), a present file listed after two absent paths (true, so the loop
//     does not stop at the first absent one), only absent paths (false), and a
//     path whose parent component is a regular file (true). That last path makes
//     os.Lstat fail with ENOTDIR rather than fs.ErrNotExist, which the subtest
//     asserts before calling anyPresent; it is the guard that an unanswered
//     question falls to the side that still warns. Build-tagged with the rest of
//     this file because ENOTDIR is that case's whole point and is a unix error
//
// Out of scope:
//   - An index this process can neither stat nor chmod. That failure is a warning
//     and Open still returns a usable handle, which is the design; staging one
//     means an ownership a test process cannot arrange without being root, and a
//     root runner ignores the mode.
//   - A data directory this process can neither open *nor* stat, so that its mode
//     goes entirely unread. That stays a warning and Open still returns a handle,
//     and staging it needs the same second uid: an unreadable directory alone is
//     not enough, because the fallback scenario 30 covers reads the mode over the
//     path instead.
//   - A data directory whose mode is read, found writable by somebody else and
//     survives the chmod. That is no longer the sentence above and must not be
//     folded back into it: it fails the open with ErrDataDirWritable rather than
//     costing a warning, because a directory anyone can create a name in is a
//     standing ability to replace what this process is about to read, not a leak
//     that has already happened. Out of scope *here* for a staging reason rather
//     than a design one — a chmod that fails on a directory this process can read
//     needs an immutable flag, which scenario 29 in immutable_darwin_test.go uses
//     and which only darwin gives a test for free; the decision behind it is
//     scenario 38, in tighten_unix_test.go, which stages no filesystem and runs
//     anywhere. The other half of that refusal, where the mode cannot be read at
//     all, needs nothing special and is scenario 30 below.
//   - Every state one of the four index paths can be in that SQLite does not
//     put it in — a symbolic link, a named pipe, a file already owner-only — as
//     far as the tightening is concerned. The mode of anything Open creates is
//     the driver's default less the process umask, which is not a mode this file
//     can stage, so tighten_unix_test.go calls tightenIndexFile directly and
//     covers all of them there. What Open does with a symbolic link before it
//     opens anything is a different subject and lives in linked_unix_test.go;
//     what it does with a named pipe or a directory at those paths is
//     nonregular_unix_test.go's.
package storage_test

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// capturingLogger returns a logger writing into a buffer the caller reads back.
//
// storage_test.go's discardLogger is right for every scenario that is about what
// Open does; these two are as much about what it says, because a mode repaired
// in silence hides that the index has been standing open — possibly since the
// install, possibly read already — behind a server that now looks correct. It
// lives here rather than beside discardLogger because nothing outside this file
// reads a log record back.
func capturingLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

// indexPerm returns the permission bits at path, failing the test if there is
// nothing there.
func indexPerm(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the file to be there", path, err)
	}
	return info.Mode().Perm()
}

// TestOpenTightensDataDir covers a data directory that was already standing open
// before this server first ran. See scenario 9 in the file header.
func TestOpenTightensDataDir(t *testing.T) {
	// Attributes checked: that Open returned no error, the permission bits on the
	// data directory afterwards, that its owner and group bits are unchanged, and
	// the warning text with its path and mode attributes.
	t.Parallel()

	// A directory that already exists is the ordinary case rather than the
	// exception — the add-on's /data is a mount this server never created — and
	// os.MkdirAll is a no-op on one whatever mode it is handed. The explicit
	// Chmod after it is what makes the 0777 real: MkdirAll's mode is masked by
	// the process umask, so a runner with a umask of 022 would stage 0755 and
	// this scenario would assert nothing about the world bits it is named for.
	// signingkey_test.go's stageKeyFile documents the same trap for files.
	logger, logged := capturingLogger()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("setting the data directory to 0777: %v", err)
	}
	// An index already there, which is what makes this the warning case. A
	// directory with no index name in it is a first run, and since issue 734 that
	// narrowing is reported at info — scenario 241 below. Empty, because a
	// zero-length file is a valid empty database, and 0600 so the index itself
	// adds no warning of its own to the log this scenario reads.
	index := filepath.Join(dir, "index.db")
	if err := os.WriteFile(index, nil, 0o600); err != nil {
		t.Fatalf("staging the index: %v", err)
	}
	if err := os.Chmod(index, 0o600); err != nil {
		t.Fatalf("setting the staged index to 0600: %v", err)
	}

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   index,
		Logger: logger,
	})
	if err != nil {
		// Not merely the precondition for the assertions below. tightenDataDir
		// refuses the boot over a directory it could not narrow, and this is the
		// end-to-end guard that one it *can* narrow still starts — a refusal placed
		// one bit too wide would stop an ordinary host here, and behind the add-on
		// supervisor that is a restart loop rather than a message.
		t.Fatalf("Open() = %v, want nil: a data directory this process can narrow is one it has "+
			"narrowed, and the start has to go on", err)
	}
	defer db.Close()

	perm := indexPerm(t, dir)
	if perm&0o007 != 0 {
		t.Errorf("the data directory is mode %#o afterwards, want no permissions for others: it holds "+
			"the index of what the household watches and the stream-URL signing key", perm)
	}
	// Group *read* survives and group *write* does not, which is dataDirMode's
	// own 0750 read backwards. Asserted as an exact mode rather than as another
	// mask, because both halves matter: clearing more would widen nothing but
	// would take away the group access the directory grants on purpose, and
	// clearing less would leave a directory somebody else can write into — which
	// is the precondition for planting the very symbolic links the rest of this
	// package refuses to follow.
	if want := fs.FileMode(0o750); perm != want {
		t.Errorf("the data directory is mode %#o afterwards, want %#o: group read is kept and group "+
			"write is not", perm, want)
	}

	if want := "open to the rest of this machine"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q", logged.String(), want)
	}
	if !strings.Contains(logged.String(), dir) {
		t.Errorf("the log is %s, want it to name %s", logged.String(), dir)
	}
	// The mode as it was found, not as it is now. Repairing it is the smaller
	// half of the job: whoever reads this line is the only one who can judge
	// whether the signing key in that directory has to be replaced, and they
	// cannot judge it from a mode the server has already corrected.
	if want := "mode=0777"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to carry %q", logged.String(), want)
	}
}

// TestOpenRefusesUnreadableDataDir covers the mode that used to walk past the
// refusal entirely. See scenario 30 in the file header.
//
// Through Open rather than by calling tightenDataDir directly, and that is the
// point of putting it in this file: what the bypass actually bought was a boot
// that carried on to open an index in a directory anyone could plant in, so the
// assertion worth making is that the boot stops and nothing is created. The
// companion at 0311, which reaches the same branch and must *not* refuse, has no
// route through Open — a directory with no write bit for its owner is one SQLite
// cannot create index.db-shm in — so it is scenario 31 in tighten_unix_test.go.
func TestOpenRefusesUnreadableDataDir(t *testing.T) {
	// Attributes checked: the error against ErrDataDirWritable, that it is neither
	// ErrIndexSymlink nor ErrIndexNotRegular, that no handle came back with it, the
	// warning that the directory could not be opened, the path and mode named in
	// the message, and that no index was created.
	t.Parallel()

	// 0333: write and search for group and for others, and no read bit anywhere.
	// It is the cheapest bypass in the package's history — one chmod by whoever
	// owns the directory — because it does not defeat the check, it prevents it.
	// The O_RDONLY|O_DIRECTORY open needs a read bit this mode gives nobody, so the
	// descriptor the mode is normally read through never exists, while every one of
	// the four index names stays plantable by anyone on the machine. A planted
	// index.db-journal is a *regular* file, so refusePlantedIndex passes it, and
	// SQLite plays a hot journal back into the index before it has even read the
	// journal mode.
	//
	// Explicit Chmod after MkdirAll for the umask reason scenario 9 records; here
	// it matters twice over, since a umask of 022 would stage 0311 and turn this
	// into scenario 31, which asserts the opposite outcome.
	const staged fs.FileMode = 0o333
	if os.Geteuid() == 0 {
		t.Skip("running as root, whose open of an unreadable directory succeeds: the branch this " +
			"scenario exists for is never reached, and Open would tighten 0333 to 0310 — 0333 &^ " +
			"0027, which clears other-search along with the write bits — and start normally, so a " +
			"pass here would mean nothing")
	}
	logger, logged := capturingLogger()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, staged); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, staged); err != nil {
		t.Fatalf("setting the data directory to %#o: %v", staged, err)
	}
	// Widened again before t.TempDir removes it, which happens after this because
	// cleanups run last-in-first-out. os.RemoveAll opens a directory to list what
	// is in it, and this one denies read to everybody including its owner, so
	// without this the scenario would fail in the framework's teardown over a path
	// none of its assertions mention.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// A dangling symbolic link planted where the index goes, which is what makes
	// the ordering assertion below falsifiable rather than decorative. The owner
	// has write and search at 0333, so this is exactly the plant the mode admits.
	// Without it refusePlantedIndex would find four ENOENTs and return nil whatever
	// order the two checks ran in, and a test for the ordering could not fail.
	path := filepath.Join(dir, "index.db")
	planted := filepath.Join(t.TempDir(), "somebody-elses.db")
	if err := os.Symlink(planted, path); err != nil {
		t.Fatalf("planting a symbolic link at the index path: %v", err)
	}

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})

	if !errors.Is(err, storage.ErrDataDirWritable) {
		t.Fatalf("Open() = %v, want ErrDataDirWritable: a directory whose mode this process cannot "+
			"read is not a directory it may assume is safe, and 0333 leaves every index name "+
			"plantable while making the mode unreadable — answering that with a warning and a "+
			"handle is the whole bypass", err)
	}
	// Now a real assertion about ordering, because there genuinely is a planted
	// link here for the later check to find. tightenDataDir runs before
	// refusePlantedIndex on purpose: the open directory is the cause and the
	// planted path only the symptom, and clearing the symptom on a directory that
	// is still open buys exactly one boot. Swap the two calls and this line goes
	// red with ErrIndexSymlink.
	//
	// It matters more here than anywhere else in the package. The file this mode
	// really admits is a regular index.db-journal, which refusePlantedIndex does
	// not refuse at all — so for the attack this refusal exists to stop there is no
	// second line of defence behind it, and a link is merely the version of the
	// plant a test can detect.
	if errors.Is(err, storage.ErrIndexSymlink) || errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrDataDirWritable and neither planted-path sentinel: the "+
			"directory is judged first because it is the cause, and refusing the link instead "+
			"would leave the next boot just as plantable", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil: the boot has to stop, not carry "+
			"on with an index it cannot vouch for", err)
		db.Close()
	}

	// The warning survives the fallback rather than being replaced by it. The open
	// genuinely failed and the errno is what tells an operator why, so the refusal
	// is an addition to that line and not a substitute — and asserting it is also
	// what proves this scenario reached the fallback branch rather than the
	// ordinary one.
	// Matched from "the data directory" rather than on the shorter phrase after it:
	// tightenIndexFile warns that the *index* "could not be opened to check its
	// permissions" in nearly identical words, so the short form is satisfied by a
	// line about a different subject.
	if want := storage.DataDirOpenFailed; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: the refusal is reached through a failed open, "+
			"and the errno is the operator's only clue why", logged.String(), want)
	}
	// The whole mode rather than the permission bits: d-wx-wx-wx is what a stat of
	// this directory reports, and it is what says the read bit is missing rather
	// than merely that the write bits are present.
	if want := dir + " is d-wx-wx-wx"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: cmd/mediaserver prints this to stderr "+
			"rather than through the logger, so it is the one place the operator is told which "+
			"directory and which mode", err, want)
	}
	// Single-quoted, and asserted inside the command rather than anywhere in the
	// message, because the sentence above it names the directory bare on purpose.
	// %q would quote this for Go and not for sh, leaving $, a backtick and ! live
	// inside the double quotes it emits; scenario 35 covers the space that makes
	// the difference visible.
	if want := "chmod g-w,o-w '" + dir + "'"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: the remediation command is written to "+
			"be pasted into a terminal", err, want)
	}

	// The whole of what the bypass bought, asserted through the link's target
	// rather than through the index path — which now has a planted link standing at
	// it, so the path itself is meant to exist. SQLite opens the main database
	// O_RDWR|O_CREAT after resolving the name, so a target that exists afterwards
	// is a link that was followed, and a build without the fallback follows it.
	assertAbsent(t, planted, "the directory is judged before any index name is looked at, so the "+
		"boot stops before SQLite resolves the link, and a database written through it would be "+
		"one this server was never asked to create")
}

// stageUnreadableDataDir creates a data directory at mode and returns it,
// arranging for the mode to be widened again before the test framework tries to
// remove it.
//
// The restore is not tidiness. Both callers stage a directory with no read bit,
// and os.RemoveAll has to open a directory to list what is in it — so without it
// a scenario fails in t.TempDir's cleanup, reporting a permission error about a
// path none of its assertions mention. Cleanups run last-in-first-out, so this
// one lands ahead of the removal.
//
// The explicit Chmod after MkdirAll is the umask trap scenario 9 records.
func stageUnreadableDataDir(t *testing.T, mode fs.FileMode) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, mode); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatalf("setting the staged data directory to %#o: %v", mode, err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

// TestOpenAcceptsUnreadableDataDir covers the other half of the fallback scenario
// 30 pins: a directory whose mode cannot be read and which nobody can write to
// anyway. See scenario 31 in the file header.
func TestOpenAcceptsUnreadableDataDir(t *testing.T) {
	// Attributes checked: that Open returned no error, that the index it returns
	// answers a query, the warning that the directory could not be opened, and the
	// directory's permission bits afterwards.
	t.Parallel()

	// The false-refusal guard for the fallback. 0311 is search-and-execute for
	// everybody and read for nobody, so the O_RDONLY|O_DIRECTORY open fails exactly
	// as it does on scenario 30's 0333 and the fallback runs — and then finds no
	// write bit for anyone but the owner, which is a directory nobody can plant in
	// and so a boot that has to go on.
	//
	// Without it, "unreadable" and "refused" are indistinguishable from the tests,
	// and the cheapest way to make scenario 30 pass is an unconditional refusal on
	// a failed open. That would stop every host that locked its data directory down
	// hardest, which is the opposite of the intent.
	//
	// End to end rather than by calling tightenDataDir directly, and the reason is
	// worth recording because the first version of this scenario got it wrong. It
	// claimed SQLite could not create index.db-shm in a directory with no read bit;
	// creating a file needs write and search and no read at all, and 0311's owner
	// digit is -wx, which has both. Open succeeds here, the index is usable, and the
	// end-to-end form is the stronger assertion — a refusal costs a household its
	// server, so the guarantee worth pinning is that the server starts.
	const staged fs.FileMode = 0o311
	if os.Geteuid() == 0 {
		t.Skip("running as root, whose open of a 0311 directory succeeds: the fallback this " +
			"scenario is named for is never reached, and the assertions below would be about the " +
			"ordinary path instead")
	}
	logger, logged := capturingLogger()
	dir := stageUnreadableDataDir(t, staged)

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(dir, "index.db"),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("Open() = %v, want nil: a mode this process cannot read is not a mode anyone can "+
			"write, and refusing every directory whose bits went unread would stop the hosts that "+
			"locked theirs down hardest", err)
	}
	defer db.Close()

	// Not just a handle but a working one. The directory denies read to everybody,
	// which is a state nothing else in the suite starts a server in.
	if _, err := db.Users().Household(t.Context()); err != nil {
		t.Errorf("Users().Household() = %v, want the profile the first migration inserts: an "+
			"unreadable directory is one SQLite can still create and open an index in", err)
	}

	// Asserted so the scenario cannot pass by never reaching the fallback at all.
	// This warning is the only evidence the open failed; without it a 0311 that
	// somehow opened would take the ordinary path and satisfy everything above
	// while testing nothing.
	if want := storage.DataDirOpenFailed; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: the fallback runs only behind a failed open, "+
			"and this line is what says it did", logged.String(), want)
	}

	// Unrepaired, because there is no descriptor left to repair anything through:
	// the fallback reads a mode over the path and judges it, and that is all it
	// does.
	if got := indexPerm(t, dir); got != staged {
		t.Errorf("the data directory is mode %#o afterwards, want the %#o it was staged with", got, staged)
	}
}

// TestOpenAcceptsLinkedDataDir covers a data directory reached through a symbolic
// link whose target this process cannot open. See scenario 33 in the file header.
func TestOpenAcceptsLinkedDataDir(t *testing.T) {
	// Attributes checked: that Open returned no error, that the error is not
	// ErrDataDirWritable, that the index it returns answers a query, the warning
	// that the directory could not be opened, and that the path is still a link.
	t.Parallel()

	// The regression test for the fallback's own bug. Reading the mode over the
	// path is what stops a 0333 directory walking past the refusal, but the first
	// version read it with os.Lstat — which does not follow the symbolic link the
	// open above it follows on purpose. On Linux a link's own mode is lrwxrwxrwx
	// whatever the umask, so the predicate saw two write bits, and every symlinked
	// /data whose target this process could not open refused the boot: a restart
	// loop behind the add-on supervisor, advising a chmod that follows the link and
	// so can never change what an lstat reports.
	//
	// 0311 on the target is what makes the two versions differ. The open fails for
	// want of a read bit, so the fallback runs; the target is writable by nobody but
	// its owner, so the answer has to be a working server; and the link in front of
	// it is wide open, so an lstat-based fallback refuses instead.
	//
	// It discriminates on Linux and not on this machine, which is worth stating
	// plainly rather than implying. Darwin reports a symbolic link's own mode as
	// 0755, which carries no write bit for group or other, so the predicate declines
	// it and the buggy version returns nil here too — confirmed by flipping the call
	// back to os.Lstat and re-running, where this scenario stayed green. So on
	// darwin it is documentation, and on the platform the add-on ships to it is the
	// test that fails. That asymmetry is the argument for having it rather than
	// against: darwin is where the bug was written.
	const staged fs.FileMode = 0o311
	if os.Geteuid() == 0 {
		t.Skip("running as root, whose open of a 0311 directory succeeds: the fallback this " +
			"scenario is named for is never reached")
	}
	logger, logged := capturingLogger()
	target := stageUnreadableDataDir(t, staged)
	// The link in its own directory rather than beside its target, the shape a
	// /data pointing at whichever volume the household has actually takes.
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("planting a symbolic link at the data directory's path: %v", err)
	}

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(link, "index.db"),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("Open() = %v, want nil: the link points at a directory only its owner can write "+
			"to, and the mode of a symbolic link is not the mode of the directory behind it", err)
	}
	defer db.Close()

	// Named explicitly rather than left to the check above, because this is the
	// sentinel the bug produced and the one a reader of this scenario looks for.
	if errors.Is(err, storage.ErrDataDirWritable) {
		t.Errorf("Open() = %v, want no refusal: lrwxrwxrwx is what every symbolic link on Linux "+
			"reports and says nothing whatever about the directory behind it", err)
	}
	if _, err := db.Users().Household(t.Context()); err != nil {
		t.Errorf("Users().Household() = %v, want the profile the first migration inserts", err)
	}

	if want := storage.DataDirOpenFailed; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: the fallback runs only behind a failed open, "+
			"and this scenario is about what the fallback reads there", logged.String(), want)
	}
	// Still a link afterwards. Nothing here replaces the configured path with the
	// volume behind it, and a link quietly turned into a directory would be a
	// deployment silently rewritten.
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the link still there", link, err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symbolic link: a /data pointing at the household's volume is "+
			"followed, never replaced", link)
	}
}

// TestOpenTightensIndex covers the index file and the two files SQLite keeps
// beside it under WAL. The rollback journal is the fourth path Open walks and is
// not staged here: it exists only while a write transaction is open, so by the
// time the tightening runs there is nothing at that name to narrow. See scenario
// 10 in the file header.
func TestOpenTightensIndex(t *testing.T) {
	t.Parallel()

	t.Run("a fresh index and the files SQLite keeps beside it are owner-only", func(t *testing.T) {
		// Attributes checked: the permission bits on index.db, on index.db-wal and
		// index.db-shm where they exist, and the number of those two that existed.
		t.Parallel()

		// SQLite creates all three of these itself, at its own default of 0644 less
		// the process umask, and no DSN option changes that — which is why the mode
		// has to be applied after the fact and is worth asserting at all.
		path := indexPath(t)
		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		// Closed after the assertions rather than before them. SQLite checkpoints
		// the write-ahead log and unlinks both companions when the last connection
		// closes, so asserting after a Close would leave the two paths carrying the
		// same pages the index does with nothing to check.
		defer db.Close()

		if perm := indexPerm(t, path); perm&0o077 != 0 {
			t.Errorf("the index is mode %#o, want it readable by nobody but its owner", perm)
		}

		examined := 0
		for _, suffix := range []string{"-wal", "-shm"} {
			companion := path + suffix
			info, err := os.Stat(companion)
			if err != nil {
				// Both exist only while a connection is open, and which of them a
				// given driver has materialised by now is the driver's business. A
				// missing one is skipped here for the reason tightenIndex skips it: it
				// is the ordinary case, not a fault.
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("os.Stat(%s) = %v", companion, err)
				}
				continue
			}
			examined++
			if perm := info.Mode().Perm(); perm&0o077 != 0 {
				t.Errorf("%s is mode %#o, want it readable by nobody but its owner: the write-ahead log "+
					"holds the same pages the index does, and tightening index.db alone would satisfy "+
					"the sentence and none of the point", filepath.Base(companion), perm)
			}
		}
		// The skip above is a hole this closes. It is written to tolerate a driver
		// that has not materialised a given companion yet, and on its own it also
		// tolerates a driver that materialises neither — in which case the loop
		// asserts nothing and the scenario's own name stops being true. One of the
		// two has to have been there for the assertion above to have happened at
		// all.
		if examined == 0 {
			t.Error("neither index.db-wal nor index.db-shm was there while the connection was open, " +
				"so nothing in the loop above ran: the write-ahead log holds the same pages the index " +
				"does and this scenario exists to check it")
		}
	})

	t.Run("an index that arrived readable beyond its owner is reported and tightened", func(t *testing.T) {
		// Attributes checked: the warning text and its path and mode attributes,
		// the permission bits on index.db afterwards, and that the index is still
		// usable.
		t.Parallel()

		// A zero-length file is a valid empty SQLite database, so staging one is
		// enough to have Open find an index rather than create one — which is what
		// a restore from a backup, or an install that predates this change, looks
		// like. The explicit Chmod is again what makes the 0644 real: os.WriteFile
		// applies the process umask to the mode it is given, and a runner with a
		// umask of 077 would otherwise stage the 0600 this scenario asserts is
		// wrong.
		const staged fs.FileMode = 0o644
		logger, logged := capturingLogger()
		path := indexPath(t)
		if err := os.WriteFile(path, nil, staged); err != nil {
			t.Fatalf("staging the index file: %v", err)
		}
		if err := os.Chmod(path, staged); err != nil {
			t.Fatalf("setting the staged index to %#o: %v", staged, err)
		}

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		defer db.Close()

		if perm := indexPerm(t, path); perm&0o077 != 0 {
			t.Errorf("the index is mode %#o afterwards, want it readable by nobody but its owner", perm)
		}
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
		// Path and mode asserted as one contiguous pair rather than as two
		// substrings, and that is not tidiness. Open tightens four paths whose
		// names share a prefix, so a search for the index's path alone is satisfied
		// by a warning about index.db-wal, and a search for mode=0644 alone by a
		// warning about any of them — on a runner with a loose umask SQLite
		// creates both companions at 0644 and both are warned about, so the two
		// separate checks could pass with the index itself never named. The space
		// before mode= is what makes the record the index's own.
		//
		// The mode it was found at is what says how long the exposure ran: a file
		// at 0644 has been readable for as long as it has been there, and the
		// warning is the only place that fact survives the repair.
		if want := "path=" + path + " mode=0644"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q", logged.String(), want)
		}

		// Tightening happens after Migrate and must not cost the caller the handle
		// it asked for. Nothing in it can fail the boot, and a household without a
		// media server is not an acceptable answer to a permission bit.
		if _, err := db.Users().Household(t.Context()); err != nil {
			t.Errorf("Users().Household() = %v, want the profile the first migration inserts: "+
				"tightening the index must not cost the handle", err)
		}
	})
}

// TestOpenFirstRunWarnsAboutNothing covers what a first start says about the
// permissions it repairs. See scenarios 241, 242 and 248 in the file header.
func TestOpenFirstRunWarnsAboutNothing(t *testing.T) {
	t.Parallel()

	t.Run("a first run in a data directory already standing open warns about nothing", func(t *testing.T) {
		// Attributes checked: that Open returned no error, that no level=WARN record
		// was written, and a level=INFO record carrying the directory's path and
		// mode=0777.
		t.Parallel()

		// Scenario 9's directory without scenario 9's index: an empty /data the
		// household made before the first start. The explicit Chmod for the umask
		// reason scenario 9 records.
		logger, logged := capturingLogger()
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatalf("staging the data directory: %v", err)
		}
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatalf("setting the data directory to 0777: %v", err)
		}

		db, err := storage.Open(t.Context(), storage.Options{
			Path:   filepath.Join(dir, "index.db"),
			Logger: logger,
		})
		if err != nil {
			t.Fatalf("Open() = %v, want nil: a directory this process can narrow is narrowed", err)
		}
		defer db.Close()

		if warned := storage.RecordsAt(logged, slog.LevelWarn); len(warned) != 0 {
			t.Errorf("the log has WARN records %q, want none: no index name existed before this "+
				"start, so neither the directory nor anything this start created in it had anything "+
				"in it to have been exposed", warned)
		}
		want := "path=" + dir + " mode=0777"
		if !storage.RecordCarrying(storage.RecordsAt(logged, slog.LevelInfo), want) {
			t.Errorf("the log is %s, want a level=INFO record carrying %q: the narrowing is still "+
				"reported, only not as a fault", logged.String(), want)
		}
	})

	t.Run("a fresh install warns about nothing", func(t *testing.T) {
		// Attributes checked: that Open returned no error, and that no level=WARN
		// record was written.
		t.Parallel()

		// The issue as reported: a new data directory, which MkdirAll creates at
		// 0750 less the umask, and an index with its -wal and -shm. Every one of
		// those is this start's own.
		logger, logged := capturingLogger()
		path := filepath.Join(t.TempDir(), "fresh", "index.db")

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		defer db.Close()

		if warned := storage.RecordsAt(logged, slog.LevelWarn); len(warned) != 0 {
			t.Errorf("the log has WARN records %q, want none: every file was created by this start "+
				"moments earlier, and warning about each is four false alarms on every install", warned)
		}
	})

	t.Run("a fresh install creates every index file owner-only", func(t *testing.T) {
		// Attributes checked: that Open returned no error, the mode of index.db,
		// index.db-wal and index.db-shm afterwards, and the absence of the record
		// tightenIndexFile writes when it narrows a file this start created.
		t.Parallel()

		logger, logged := capturingLogger()
		path := filepath.Join(t.TempDir(), "fresh", "index.db")

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		defer db.Close()

		for _, name := range []string{path, path + "-wal", path + "-shm"} {
			info, err := os.Lstat(name)
			if err != nil {
				t.Fatalf("Lstat(%s) = %v, want the file the writer's open created", name, err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("%s is mode %#o, want 0600", name, got)
			}
		}
		if narrowed := "narrowing an index file this start created"; strings.Contains(logged.String(), narrowed) {
			t.Errorf("the log is %s, want no %q record: a file that had to be narrowed was readable "+
				"by the server's group from its creation until then (#737)", logged.String(), narrowed)
		}
	})
}

// TestOpenPriorStateIsNotFirstRun covers a data directory whose index is gone
// but whose other state is not. See scenarios 263 to 266 in the file header.
func TestOpenPriorStateIsNotFirstRun(t *testing.T) {
	t.Parallel()

	// firstRunText is the part of tightenDataDir's info record that says the
	// directory held nothing of the server's own, which is exactly the claim a
	// surviving signing key or cache makes false.
	const firstRunText = "for the first time"

	tests := []struct {
		// name is the subtest's title.
		name string
		// stage puts something at, or nothing at, the PriorState paths inside dir
		// and returns the PriorState list Open is handed.
		stage func(t *testing.T, dir string) []string
		// warns is whether the directory's exposure must be a level=WARN record
		// rather than the first run's level=INFO one.
		warns bool
	}{
		{
			name: "a signing key left beside a deleted index makes the start not a first run",
			stage: func(t *testing.T, dir string) []string {
				key := filepath.Join(dir, "stream-signing.key")
				if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
					t.Fatalf("staging the signing key: %v", err)
				}
				return []string{key, filepath.Join(dir, "thumbnails"), filepath.Join(dir, "subtitles")}
			},
			warns: true,
		},
		{
			name: "a thumbnail cache left beside a deleted index makes the start not a first run",
			stage: func(t *testing.T, dir string) []string {
				thumbs := filepath.Join(dir, "thumbnails")
				if err := os.Mkdir(thumbs, 0o700); err != nil {
					t.Fatalf("staging the thumbnail cache: %v", err)
				}
				return []string{filepath.Join(dir, "stream-signing.key"), thumbs, filepath.Join(dir, "subtitles")}
			},
			warns: true,
		},
		{
			// A dangling link is what os.Stat reports as not existing and os.Lstat
			// does not: only Lstat sees that something was put there.
			name: "a dangling symbolic link at a prior-state path makes the start not a first run",
			stage: func(t *testing.T, dir string) []string {
				key := filepath.Join(dir, "stream-signing.key")
				if err := os.Symlink(filepath.Join(dir, "nowhere"), key); err != nil {
					t.Fatalf("staging the dangling link: %v", err)
				}
				return []string{key, filepath.Join(dir, "thumbnails"), filepath.Join(dir, "subtitles")}
			},
			warns: true,
		},
		{
			name: "prior-state paths that do not exist leave the start a first run",
			stage: func(t *testing.T, dir string) []string {
				return []string{
					filepath.Join(dir, "stream-signing.key"),
					filepath.Join(dir, "thumbnails"),
					filepath.Join(dir, "subtitles"),
				}
			},
			warns: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: that Open returned no error; when warns, a
			// level=WARN record saying the directory is open to the rest of this
			// machine and carrying its path and mode=0777, and no level=INFO record
			// with the first-run text; otherwise no level=WARN record at all and a
			// level=INFO record carrying the path and mode=0777.
			t.Parallel()

			// Scenario 241's 0777 directory with no index name in it, and the
			// explicit Chmod for the umask reason scenario 9 records.
			logger, logged := capturingLogger()
			dir := filepath.Join(t.TempDir(), "data")
			if err := os.MkdirAll(dir, 0o777); err != nil {
				t.Fatalf("staging the data directory: %v", err)
			}
			if err := os.Chmod(dir, 0o777); err != nil {
				t.Fatalf("setting the data directory to 0777: %v", err)
			}
			prior := tt.stage(t, dir)

			db, err := storage.Open(t.Context(), storage.Options{
				Path:       filepath.Join(dir, "index.db"),
				Logger:     logger,
				PriorState: prior,
			})
			if err != nil {
				t.Fatalf("Open() = %v, want nil: a directory this process can narrow is narrowed", err)
			}
			defer db.Close()

			attrs := "path=" + dir + " mode=0777"
			warned := storage.RecordsAt(logged, slog.LevelWarn)
			if !tt.warns {
				if len(warned) != 0 {
					t.Errorf("the log has WARN records %q, want none: none of %q existed, so this is a "+
						"first run with nothing in the directory to have been exposed", warned, prior)
				}
				if !storage.RecordCarrying(storage.RecordsAt(logged, slog.LevelInfo), attrs) {
					t.Errorf("the log is %s, want a level=INFO record carrying %q", logged.String(), attrs)
				}
				return
			}

			if !storage.RecordCarrying(warned, "open to the rest of this machine") {
				t.Errorf("the log is %s, want a level=WARN record saying the directory is open to the "+
					"rest of this machine: the server's own state was in it before this start", logged.String())
			}
			if !storage.RecordCarrying(warned, attrs) {
				t.Errorf("the log is %s, want a level=WARN record carrying %q", logged.String(), attrs)
			}
			if storage.RecordCarrying(storage.RecordsAt(logged, slog.LevelInfo), firstRunText) {
				t.Errorf("the log is %s, want no level=INFO record saying %q: something at %q was "+
					"already there", logged.String(), firstRunText, prior)
			}
		})
	}
}

// TestAnyPresent covers the prior-state check on its own, for the inputs
// TestOpenPriorStateIsNotFirstRun does not stage. See scenario 267 in the file
// header.
func TestAnyPresent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// stage creates whatever the case needs inside dir and returns the paths
		// anyPresent is handed.
		stage func(t *testing.T, dir string) []string
		// want is what anyPresent must return for those paths.
		want bool
	}{
		{
			name:  "a nil list has nothing present",
			stage: func(*testing.T, string) []string { return nil },
			want:  false,
		},
		{
			name:  "an empty list has nothing present",
			stage: func(*testing.T, string) []string { return []string{} },
			want:  false,
		},
		{
			name: "only absent paths have nothing present",
			stage: func(_ *testing.T, dir string) []string {
				return []string{filepath.Join(dir, "stream-signing.key"), filepath.Join(dir, "thumbnails")}
			},
			want: false,
		},
		{
			name: "a present file listed after absent paths is still found",
			stage: func(t *testing.T, dir string) []string {
				key := filepath.Join(dir, "stream-signing.key")
				if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
					t.Fatalf("staging the signing key: %v", err)
				}
				return []string{filepath.Join(dir, "thumbnails"), filepath.Join(dir, "subtitles"), key}
			},
			want: true,
		},
		{
			// A regular file where a directory is expected makes os.Lstat fail with
			// ENOTDIR, not fs.ErrNotExist: the question went unanswered, and an
			// unanswered question must count as present.
			name: "a path os.Lstat cannot answer for counts as present",
			stage: func(t *testing.T, dir string) []string {
				file := filepath.Join(dir, "thumbnails")
				if err := os.WriteFile(file, []byte("not a directory"), 0o600); err != nil {
					t.Fatalf("staging the regular file: %v", err)
				}
				under := filepath.Join(file, "frame.jpg")
				_, err := os.Lstat(under)
				if err == nil || errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("os.Lstat(%s) = %v, want an error other than fs.ErrNotExist: "+
						"otherwise this case does not reach the branch it is named for", under, err)
				}
				return []string{under}
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: anyPresent's return value.
			t.Parallel()

			paths := tt.stage(t, t.TempDir())
			if got := storage.AnyPresent(paths); got != tt.want {
				t.Errorf("anyPresent(%q) = %v, want %v", paths, got, tt.want)
			}
		})
	}
}
