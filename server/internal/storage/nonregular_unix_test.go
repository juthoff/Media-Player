//go:build unix

// Tests for the index paths Open refuses for what stands at them rather than
// for where they point.
//
// A separate file from linked_unix_test.go, whose scenarios all stage a
// symbolic link and ask whether anything was written through it. These stage a
// named pipe and a directory, and what they ask is whether the boot ends at all.
// The two refusals share a loop in refusePlantedIndex and very little else: a
// link is followed, and what it costs is the household's index written into a
// file somebody else chose, every boot from now on; a pipe is followed nowhere,
// and what it costs is a boot that stops inside the kernel — behind the add-on
// supervisor, a container that hangs with an empty log. Different costs, different
// sentinels, and so a file of their own.
//
// Package storage_test, continuing the external package storage_test.go
// establishes and reusing its helpers: discardLogger and indexPath from
// storage_test.go, and assertAbsent from linked_unix_test.go. What is asserted is
// what cmd/mediaserver gets from calling Open the way it does, which for these
// scenarios is a boot that stops rather than one that never finishes.
//
// Build-tagged for storage_unix_test.go's reason, and less negotiable here than
// there. syscall.Mkfifo does not exist on Windows, so an untagged version of this
// file would fail to compile rather than merely passing while proving nothing.
//
// The numbering continues storage_test.go, storage_unix_test.go,
// tighten_unix_test.go and linked_unix_test.go rather than restarting; the
// package keeps one sequence.
//
// What actually hangs is narrower than "a pipe", and scenario 24 exists because
// of it. An O_RDWR open of a FIFO does not block on either Linux or darwin, so a
// pipe this server's uid can write to is opened successfully and the boot carries
// on — the driver's unixOpen only blocks when that first open fails and it falls
// back to a read-only retry that carries no O_NONBLOCK, which is what a pipe
// denying this uid a writer produces. unixOpenSharedMemory has an unconditional
// read-only fallback of the same shape for the -shm path. A directory can never
// hang at all: EISDIR is excluded from that retry, so it only ever answers
// opaquely. Staging only a writable pipe would therefore be staging the one case
// that does not reproduce the bug, and a gate narrowed to "refuse what we cannot
// open O_RDWR|O_NONBLOCK" would keep such a suite green while restoring the
// denial of service.
//
// So the deadline is deliberately not the only assertion that reddens on a build
// without the gate, and that is a design constraint rather than a preference. No
// scenario below asserts which syscall stopped, or that one stopped at all — the
// deadline separates "returned" from "never returns", and the sentinel, the file
// mode in the message, the absent index and its absent companions, and the
// untouched pipe are what say the refusal happened where it was meant to.
//
// Scenarios:
//  21. a named pipe where the index goes fails the open rather than parking in
//     it — checks: the error against ErrIndexNotRegular, that it is not
//     ErrIndexSymlink, that no handle came back with it, that the message names
//     the path and the mode found at it, that Open returned inside openDeadline,
//     that neither companion was created beside it, and that the path is still a
//     named pipe at the mode it was staged with
//  22. a named pipe where SQLite keeps its companions fails the open too —
//     checks, for -wal and for -shm: the error against ErrIndexNotRegular, that
//     it is not ErrIndexSymlink, that the message names the companion and not
//     the index path the operator configured, that index.db itself was never
//     created, that Open returned inside openDeadline, and that the pipe is
//     still there as it was staged
//  23. a directory where the index goes is refused by the same gate — checks:
//     the error against ErrIndexNotRegular, that it is not ErrIndexSymlink, that
//     no handle came back with it, that the message names the path and the mode,
//     that neither companion was created beside it, and that a marker file
//     staged inside the directory beforehand is still there with the path still
//     a directory
//  24. a named pipe this process cannot open for writing is refused as well —
//     the one mode that reaches the driver's blocking read-only retry, and so
//     the only scenario here that reproduces the hang on a build without the
//     gate — checks: the same set as scenario 21, over a pipe staged 0444
//
// The false-positive guard for this gate is not restaged here. An ordinary file
// at any of the three paths has to keep opening, and that is scenario 18's
// (linked_unix_test.go), which opens over both companions an unclean shutdown
// leaves behind, together with scenarios 1 to 8, which open over a regular index
// or none at all. A regular-file test that refused those would take every one of
// them red.
//
// Out of scope:
//   - Sockets. The same gate covers one — it asks whether the mode is a regular
//     file, not which kind of thing it is instead — and staging one would add no
//     branch: open(2) on a socket answers ENXIO immediately, so it carries none
//     of the hang risk that makes a FIFO worth a scenario. It is also awkward
//     where it is least useful: sun_path is 104 bytes on darwin, and a
//     t.TempDir under /var/folders routinely spends 70 to 90 of them before the
//     filename.
//   - Device nodes, for the gate's part, and emphatically not by pointing
//     Options.Path at /dev/null instead of creating one. filepath.Dir of that is
//     /dev, so Open would run tightenDataDir against it, find 0755 failing the
//     perm&0o027 test, and attempt a chmod 0750 on /dev. That fails harmlessly on
//     an ordinary runner and succeeds on a root CI container, which is not a
//     trade worth making to cover a branch a FIFO already proves.
//   - The race between the check and SQLite's own open, which is unchanged by
//     file type. The driver takes a path and not a descriptor, so the two are
//     separate resolutions by construction; refusePlantedIndex documents the
//     window and what actually closes it.
//   - index.db-journal, which every connection asks to avoid by taking WAL, and
//     which indexPaths leaves out for a reason that belongs to the tightening
//     rather than to this check.
//   - Which of the three paths is reported when more than one is bad. indexPaths
//     fixes the order and the loop returns on the first, so a non-regular
//     index.db beside a symlinked -wal answers ErrIndexNotRegular and never
//     mentions the link. Nothing claims an ordering across paths — only across
//     the two branches within one, which scenarios 16, 21 and 23 pin — so there
//     is no invariant here to protect.
package storage_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// openDeadline bounds every Open below. It is generous because what it separates
// is "returned" from "never returns" rather than fast from slow, and wider than
// tighten_unix_test.go's tightenDeadline because it bounds more: a whole Open is
// a MkdirAll, a chmod, and — on a build without the regular-file gate — a driver
// open and a full migration, where tightenDeadline bounds a single open(2) and an
// fchmod.
//
// Redeclared rather than shared with that file. tightenDeadline is unexported and
// these scenarios are outside the package, and a second constant is cheaper than
// exporting a test bound or moving three scenarios in-package to reach it.
const openDeadline = 10 * time.Second

// openWithDeadline calls storage.Open on its own goroutine and fails the test if
// it has not returned in time.
//
// A missing regular-file gate does not produce a wrong value, it produces no
// value at all: the driver's read-only retry carries no O_NONBLOCK, so a pipe
// that denies this uid a writer suspends the call in the kernel, and no timeout
// of the driver's own ends it. The symptom without this bound is the package
// timing out ten minutes later with nothing on record about which call did it,
// which is the difference between a test that reports the bug and a test that
// only suffers from it. This is the external-package twin of
// tighten_unix_test.go's tightenWithDeadline.
//
// t.Context() is passed for symmetry with every other Open in this package and
// buys nothing here: cancelling a context does not return a thread from the
// kernel, which is exactly why the bound has to be a goroutine and a select.
//
// The channel is buffered so that a call which returns after the deadline has
// somewhere to put its answer and the goroutine can end, rather than leaking on a
// send nobody will ever receive. Nothing waits for it and any handle it produces
// is dropped: by then the test has already failed, and a goroutine parked in the
// kernel cannot be retrieved to close one anyway.
//
// Scenario 23 goes through it too, where a directory cannot park anything. It
// costs that scenario nothing and keeps one call shape across the file.
//
// The leak on the timeout path is invisible to cleanup and worth saying so once.
// After t.Fatalf, t.TempDir's RemoveAll unlinks the very pipe the abandoned
// goroutine is blocked on and succeeds; an open(2) already parked is not woken by
// the unlink, so the goroutine stays there and nothing reports it. Harmless — the
// binary exits regardless — but the day this package gains a goroutine-leak check
// it will be the first thing that check finds.
func openWithDeadline(t *testing.T, path string) (*storage.DB, error) {
	t.Helper()

	type outcome struct {
		db  *storage.DB
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		done <- outcome{db: db, err: err}
	}()

	select {
	case got := <-done:
		return got.db, got.err
	case <-time.After(openDeadline):
		t.Fatalf("Open(%s) had not returned after %s: SQLite passes no O_NONBLOCK, so a path that is "+
			"not a regular file suspends the boot in the kernel rather than ending it", path, openDeadline)
		// Unreachable: t.Fatalf ends the goroutine. The compiler needs it anyway.
		return nil, nil
	}
}

// stagePipe plants a named pipe at path in the given mode and returns that mode,
// so that a scenario can assert the same value back rather than repeating a
// literal.
//
// The mode is a parameter and not a constant because it decides whether the bug
// reproduces. A pipe this uid can write to is opened successfully by the driver's
// first open and hangs nothing; only one it cannot reaches the read-only retry
// that blocks. Scenarios 21 to 23 stage 0666 — what a planted pipe looks like,
// and far enough from anything this package writes that a narrowed mode
// afterwards could only mean something had crossed the gate — and scenario 24
// stages the unwritable one.
//
// The explicit Chmod after the mkfifo is not redundant. mkfifo's mode is masked
// by the process umask exactly as os.WriteFile's is — the trap
// tighten_unix_test.go's stageIndexFile records — so a runner with a umask of 077
// would stage 0600, and the assertion that the pipe still carries the bits it was
// given would then pass on a mode this file never chose. It is also what makes
// scenario 24's 0444 mean what it says rather than whatever the umask allowed.
//
// tighten_unix_test.go stages its own pipe inline rather than calling this. That
// file is package storage and this one package storage_test — the same boundary
// openDeadline records for itself — so the duplication is the boundary's, not a
// missed extraction.
func stagePipe(t *testing.T, path string, staged fs.FileMode) fs.FileMode {
	t.Helper()

	// uint32 of an fs.FileMode is only correct for the low nine bits: Go's
	// ModeSetuid is 1<<23 and not the syscall's S_ISUID, so a staged mode carrying
	// anything but permission bits would reach mkfifo as nonsense. os.Chmod
	// translates properly, which is why it takes the same value raw.
	if err := syscall.Mkfifo(path, uint32(staged)); err != nil {
		t.Fatalf("staging a named pipe at %s: %v", path, err)
	}
	if err := os.Chmod(path, staged); err != nil {
		t.Fatalf("setting the staged pipe to %#o: %v", staged, err)
	}
	return staged
}

// assertStillPipe fails the test if path is no longer the named pipe it was
// staged as, or no longer carries the mode it was staged with.
//
// This package leaves what it refuses exactly as it found it, and both halves of
// that are worth asserting: the file type, because a refusal that deleted or
// replaced the entry would destroy what may be an operator's own mistake, and the
// mode, because a narrowed one would mean the tightening had chmodded something
// its own regular-file test exists to keep it off — tightenIndexFile does open a
// pipe successfully, through O_NONBLOCK, and then declines to touch it.
// Either way the pipe is the evidence, and evidence a boot cleans up is evidence
// nobody gets to read.
func assertStillPipe(t *testing.T, path string, staged fs.FileMode) {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the named pipe still there", path, err)
	}
	if info.Mode()&fs.ModeNamedPipe == 0 {
		t.Errorf("%s is %s afterwards, want it still a named pipe: nothing here removes or replaces "+
			"what it refused to open", path, info.Mode())
	}
	if got := info.Mode().Perm(); got != staged {
		t.Errorf("%s is mode %#o afterwards, want the %#o it was staged with: the refusal reads the "+
			"file type and touches nothing", path, got, staged)
	}
}

// assertNamesMode fails the test if the error does not carry the file mode found
// at path, which is the half of the diagnosis the sentinel cannot express.
//
// Derived from the staged path rather than compared against a literal, so that a
// scenario changing what it stages cannot leave this asserting the old answer.
//
// It is worth its own helper because it is the only assertion covering the mode
// at all: refusePlantedIndex formats it into the message, and both that function
// and this file call it the whole diagnosis — drwx says a directory stands where
// the index goes, prw- says somebody left a pipe there, and the two have
// different fixes — yet dropping it from the format string would otherwise leave
// every scenario in this package green.
func assertNamesMode(t *testing.T, err error, path string) {
	t.Helper()

	info, lstatErr := os.Lstat(path)
	if lstatErr != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the staged path still there to read its mode from", path, lstatErr)
	}
	if got := fmt.Sprint(err); !strings.Contains(got, info.Mode().String()) {
		t.Errorf("Open() = %v, want the message to say %s: the sentinel says the path is not an "+
			"ordinary file and only the mode says which kind of thing it is instead", err, info.Mode())
	}
}

// TestOpenRefusesPipeAtTheIndex covers a named pipe planted where the index
// itself goes. See scenario 21 in the file header.
func TestOpenRefusesPipeAtTheIndex(t *testing.T) {
	// Attributes checked: the error against ErrIndexNotRegular and against
	// ErrIndexSymlink, that no handle came back with it, the path and mode its
	// message names, that Open returned inside openDeadline, that neither
	// companion was created, and that the path is still a named pipe at the mode
	// it was staged with.
	t.Parallel()

	// The precondition is the same one every planted path in this package needs: a
	// data directory somebody else can write into, which tightenDataDir exists to
	// remove but warns about and carries on from where it cannot chmod. What
	// changes is what the plant buys. A link costs the household's index; a pipe
	// costs the boot, because the driver hands the name straight to open(2) and no
	// context cancels a syscall parked in the kernel.
	//
	// Staged writable, which is the plant an operator is likeliest to find and the
	// one that does not hang: the driver's first open succeeds on it. Scenario 24
	// stages the mode that does hang. Both have to be refused, and refusing on the
	// file type rather than on what an open would do is what makes them one branch.
	path := indexPath(t)
	staged := stagePipe(t, path, 0o666)

	db, err := openWithDeadline(t, path)

	if !errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular: an index that is not an ordinary file is "+
			"refused rather than handed to a driver that would wait on it", err)
	}
	// The two sentinels must not collapse into one another. A regular-file test
	// answers a link as well, so reporting a pipe as a link — or the reverse, which
	// scenario 16 pins from its side — would spend the specific answer on the
	// general case and send an operator looking for the wrong thing.
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here is a "+
			"symbolic link, and what an operator does about a pipe is not what they do about a link", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil: there is no database to serve", err)
		db.Close()
	}

	// The one thing the sentinel cannot carry. An operator reading this line has to
	// be able to go and look at the thing that stopped the boot, and on a machine
	// with more than one library there is more than one index to choose from.
	// fmt.Sprint rather than err.Error(), so that a nil error reports above rather
	// than panicking here.
	if got := fmt.Sprint(err); !strings.Contains(got, path) {
		t.Errorf("Open() = %v, want the message to name %s: the refusal is only actionable if it "+
			"says which path it stopped on", err, path)
	}
	assertNamesMode(t, err, path)

	// Nothing was created on the way out. The gate runs before the driver is handed
	// the path, so unlike every driver-side failure it leaves no half-made index
	// behind — and unlike the sentinel, this holds on a platform where the
	// unguarded build errors rather than hangs.
	assertAbsent(t, path+"-wal", "the refusal runs before SQLite is handed the path, so nothing "+
		"is created beside what it refused")
	assertAbsent(t, path+"-shm", "the refusal runs before SQLite is handed the path, so nothing "+
		"is created beside what it refused")
	assertStillPipe(t, path, staged)
}

// TestOpenRefusesUnwritablePipeAtTheIndex covers the pipe that actually hangs: one
// this process cannot open for writing. See scenario 24 in the file header.
func TestOpenRefusesUnwritablePipeAtTheIndex(t *testing.T) {
	// Attributes checked: the same set as scenario 21, over a pipe staged 0444.
	t.Parallel()

	// The mode is the scenario. A pipe at 0666 is opened O_RDWR by the driver's
	// first attempt and does not block on either Linux or darwin, which is why
	// scenario 21 returns promptly even on a build with the gate removed. Denying
	// this uid a writer is what makes that first open fail and sends the driver
	// into the read-only retry that carries no O_NONBLOCK and waits for a writer
	// nobody will ever provide.
	//
	// So this is the one scenario in the file that reproduces the reported bug
	// rather than the class it belongs to, and it is here to stop the gate being
	// narrowed later to "refuse what we cannot open O_RDWR|O_NONBLOCK" — a change
	// that would leave 21, 22 and 23 green and put the hang straight back.
	path := indexPath(t)
	staged := stagePipe(t, path, 0o444)

	db, err := openWithDeadline(t, path)

	if !errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular: this is the mode that parks the driver in "+
			"the kernel, and reading the file type is what refuses it before anything waits", err)
	}
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here is a "+
			"symbolic link", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil: there is no database to serve", err)
		db.Close()
	}
	if got := fmt.Sprint(err); !strings.Contains(got, path) {
		t.Errorf("Open() = %v, want the message to name %s", err, path)
	}
	assertNamesMode(t, err, path)

	assertAbsent(t, path+"-wal", "the refusal runs before SQLite is handed the path")
	assertAbsent(t, path+"-shm", "the refusal runs before SQLite is handed the path")
	assertStillPipe(t, path, staged)
}

// TestOpenRefusesPipeAtTheCompanions covers a named pipe planted where SQLite
// keeps the two files it uses beside the index under WAL. See scenario 22 in the
// file header.
func TestOpenRefusesPipeAtTheCompanions(t *testing.T) {
	t.Parallel()

	// The two companions are the easier plant for the reason scenario 17 gives:
	// SQLite checkpoints and unlinks both when the last connection closes, so they
	// are normally absent and creating one replaces nothing and disturbs nothing.
	// They are also the worse plant. A pipe at the index is at least a path
	// somebody may notice going missing; a pipe at index.db-wal sits at a name that
	// is supposed to come and go, and it stops every boot from the moment it is
	// planted.
	// This list mirrors indexPaths in storage.go, which is the authority for what
	// the refusal walks. A fourth path added there is refused in production and
	// untested here until it is named in this loop as well, and nothing but this
	// sentence connects the two.
	for _, companion := range []string{"-wal", "-shm"} {
		t.Run("a named pipe where SQLite keeps its "+companion+" file fails the open", func(t *testing.T) {
			// Attributes checked: the error against ErrIndexNotRegular and against
			// ErrIndexSymlink, the path its message names, that index.db itself was
			// never created, that Open returned inside openDeadline, and that the pipe
			// is still there as it was staged.
			t.Parallel()

			path := indexPath(t)
			staged := stagePipe(t, path+companion, 0o666)

			db, err := openWithDeadline(t, path)

			if !errors.Is(err, storage.ErrIndexNotRegular) {
				t.Errorf("Open() = %v, want ErrIndexNotRegular: the two files SQLite keeps beside the "+
					"index are opened by the same driver and hold the same pages it does", err)
			}
			// The branch order is pinned at the index path by scenarios 16, 21 and 23;
			// the companions run through the same loop body and are pinned here.
			if errors.Is(err, storage.ErrIndexSymlink) {
				t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here "+
					"is a symbolic link", err)
			}
			if db != nil {
				t.Errorf("Open() returned a handle alongside %v, want nil", err)
				db.Close()
			}

			// Here the configured path and the refused one differ, and the file an
			// operator has to deal with is the one beside the index rather than the one
			// they wrote in the configuration. A message naming index.db would satisfy
			// every other assertion here while sending them to a file that is fine.
			//
			// The companion's name has the configured path as a prefix, so the second
			// half of that cannot be asked as a plain Contains — every correct message
			// contains index.db by containing index.db-wal. Taking the companion's
			// occurrences out first is what makes the remaining question the real one.
			message := fmt.Sprint(err)
			if !strings.Contains(message, path+companion) {
				t.Errorf("Open() = %v, want the message to name %s: the path it refused is not the "+
					"path the operator gave it", err, path+companion)
			}
			if elsewhere := strings.ReplaceAll(message, path+companion, ""); strings.Contains(elsewhere, path) {
				t.Errorf("Open() = %v, want it to name %s and not %s on its own: the index is not what "+
					"stopped the boot and is not what has to be dealt with", err, path+companion, path)
			}

			// What separates this from every driver-side failure, and the assertion that
			// would still be doing work if the sentinel above were ever widened. The
			// driver's own refusals all happen after the main database has been created;
			// a check that runs before it is handed the path leaves nothing behind.
			assertAbsent(t, path, "the refusal runs before SQLite is handed the path, so the index is "+
				"not created and then abandoned")
			assertNamesMode(t, err, path+companion)
			assertStillPipe(t, path+companion, staged)
		})
	}
}

// TestOpenRefusesDirectoryAtTheIndex covers a directory standing where the index
// goes — the other member of the class, and the one that arrives by accident.
// See scenario 23 in the file header.
func TestOpenRefusesDirectoryAtTheIndex(t *testing.T) {
	// Attributes checked: the error against ErrIndexNotRegular and against
	// ErrIndexSymlink, that no handle came back with it, the path and mode its
	// message names, that neither companion was created, and that the marker file
	// staged inside the directory is still there with the path still a directory.
	t.Parallel()

	// Unlike the pipes above, this is a configuration mistake before it is an
	// attack: a data path given one component too short, or a container mount
	// pointed at index.db itself, and the directory is created by whatever made the
	// mount rather than planted by anyone.
	//
	// It is also where the behaviour changed. This used to reach SQLite and come
	// back as an opaque "unable to open database file", which tells an operator
	// neither which of the three paths stopped the boot nor that what stands there
	// is a directory. Nothing named index.db was created on that path — the
	// directory already holds the name — but the driver got far enough to try, and
	// the two assertAbsent calls below are what say this refusal does not. A named
	// refusal that reports the path and the mode is the whole point of the gate.
	path := indexPath(t)
	// No explicit Chmod after this one, unlike every other staging in this file:
	// nothing below asserts the directory's own mode, only that it is still a
	// directory and still holds what was put in it.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("staging a directory where the index goes: %v", err)
	}
	// Staged inside beforehand so that "nothing was written through it" is an
	// assertion rather than an observation: a directory that is still empty
	// afterwards proves only that nothing was added, while a file that is still
	// there with its contents proves nothing was written over either.
	marker := filepath.Join(path, "somebody-elses.txt")
	const contents = "whatever this mount was actually for"
	if err := os.WriteFile(marker, []byte(contents), 0o600); err != nil {
		t.Fatalf("staging a marker file inside the directory: %v", err)
	}

	db, err := openWithDeadline(t, path)

	if !errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular: a directory where the index goes is refused "+
			"by name rather than reaching the driver and coming back opaque", err)
	}
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here is a "+
			"symbolic link, only a directory", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil: there is no database to serve", err)
		db.Close()
	}
	if got := fmt.Sprint(err); !strings.Contains(got, path) {
		t.Errorf("Open() = %v, want the message to name %s", err, path)
	}
	// The mode matters more here than anywhere else in the file: a directory is the
	// member of this class that arrives by accident, and it is the mode rather than
	// the sentinel that tells an operator they mounted something at the wrong path.
	assertNamesMode(t, err, path)

	assertAbsent(t, path+"-wal", "the refusal runs before SQLite is handed the path, so the driver "+
		"never gets far enough to put a write-ahead log beside the directory")
	assertAbsent(t, path+"-shm", "the refusal runs before SQLite is handed the path, so the driver "+
		"never gets far enough to put a shared-memory file beside the directory")

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("os.Lstat(%s) = %v, want the directory still there", path, err)
	}
	if !info.IsDir() {
		t.Errorf("%s is %s afterwards, want it still a directory: nothing here replaces what it "+
			"refused to open", path, info.Mode())
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) = %v, want the marker file still there: whatever the mount was for "+
			"is still in it", marker, err)
	}
	if string(got) != contents {
		t.Errorf("%s reads %q afterwards, want the %q it was staged with", marker, got, contents)
	}
}
