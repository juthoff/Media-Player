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
// storage_test.go, assertAbsent from linked_unix_test.go, and seedRoot from
// repository_test.go, which is why internal/library is imported here at all.
// What is asserted is what cmd/mediaserver gets from calling Open the way it
// does, which for these scenarios is a boot that stops rather than one that
// never finishes.
//
// Build-tagged for storage_unix_test.go's reason, and less negotiable here than
// there. syscall.Mkfifo does not exist on Windows, so an untagged version of this
// file would fail to compile rather than merely passing while proving nothing.
//
// The numbering continues storage_test.go, storage_unix_test.go,
// tighten_unix_test.go and linked_unix_test.go rather than restarting; the
// package keeps one sequence.
//
// What actually hangs is narrower than "a pipe" at three of the four paths, and
// scenario 24 exists because of it. An O_RDWR open of a FIFO does not block on
// either Linux or darwin, so a pipe this server's uid can write to is opened
// successfully and the boot carries on — the driver's unixOpen only blocks when
// that first open fails and it falls back to a read-only retry that carries no
// O_NONBLOCK, which is what a pipe denying this uid a writer produces.
// unixOpenSharedMemory has an unconditional read-only fallback of the same shape
// for the -shm path. A directory can never hang at all: EISDIR is excluded from
// that retry, so it only ever answers opaquely. Staging only a writable pipe at
// those paths would therefore be staging the one case that does not reproduce
// the bug, and a gate narrowed to "refuse what we cannot open O_RDWR|O_NONBLOCK"
// would keep such a suite green while restoring the denial of service.
//
// The rollback journal is the exception, and scenario 25 exists because of that.
// Nothing opens it O_RDWR first: the hot-journal probe that runs at the top of
// every connection's shared lock — before the write-ahead log is opened, and so
// beyond the reach of the journal mode the DSN asks for — opens the name
// read-only outright. A pipe at 0666 is enough there, and what decides whether
// it hangs is the state of the index rather than the mode of the pipe. The probe
// only opens the journal when the database already holds pages; beside a
// zero-page one it deletes the name instead, which is why scenario 22's -journal
// arm proves a silent unlink and scenario 25 has to populate the index before it
// can prove the hang.
//
// The write-ahead log is paired the same way, and scenario 22's -wal arm is the
// empty-index half of scenario 37. Neither hangs at 0666, because the driver's
// first open of that name is O_RDWR and a FIFO answers that at once; what a
// build without the gate does instead — measured on one, not assumed — is open
// the pipe and carry on, in both. When the plant goes is what separates them.
// On a first run it goes during the open, replaced by an ordinary write-ahead
// log for the database being created at that moment; beside an installed
// server's populated index it is left standing and serves as the log until the
// handle that opened it closes. Scenario 37 has that second shape, which is the
// one an operator actually has, and why it seeds a root and reads it back.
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
//  22. a named pipe at a name SQLite keeps beside the index fails the open too —
//     checks, for -wal, -shm and -journal: the error against ErrIndexNotRegular,
//     that it is not ErrIndexSymlink, that the message names that path and not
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
//     at the index that is the one mode that reaches the driver's blocking
//     read-only retry — checks: the same set as scenario 21, over a pipe staged
//     0444
//  25. a named pipe at index.db-journal beside an index that already holds pages
//     is refused rather than waited on — the plant that reproduces the hang with
//     no mode trick at all, because the hot-journal probe opens that name
//     read-only outright — checks: the error against ErrIndexNotRegular and
//     against ErrIndexSymlink, that no handle came back with it, that the
//     message names the journal rather than the configured index path, the mode
//     it names, that Open returned inside openDeadline, that neither WAL
//     companion was created, that the pipe is still there as it was staged, and
//     that the seeded root behind it reads back once the pipe is removed
//  37. a named pipe at index.db-wal beside an index that already holds pages is
//     refused rather than opened over and served from — the plant an installed
//     server actually meets, staged at the one mode that never blocks — checks:
//     the error against ErrIndexNotRegular and against ErrIndexSymlink, that no
//     handle came back with it, that the message names the write-ahead log
//     rather than the configured index path, the mode it names, that Open
//     returned inside openDeadline, that neither the shared-memory file nor the
//     rollback journal was created, that the pipe is still there as it was
//     staged, and that the seeded root behind it reads back once the pipe is
//     removed
//
// The false-positive guard for this gate is not restaged here. An ordinary file
// at any of the four paths has to keep opening, and that is scenario 18's
// (linked_unix_test.go), which opens over both companions and an empty rollback
// journal an unclean shutdown leaves behind, together with scenarios 1 to 8,
// which open over a regular index or none at all. A regular-file test that
// refused those would take every one of them red. The journal is the entry there
// that earns its place rather than following the pattern: a gate that refused
// that name for existing would turn the one crash a mount without shared memory
// can leave behind into a server that never starts again.
//
// Out of scope:
//   - A 0444 pipe at index.db-wal beside a populated index. It is deliberately
//     not staged: denying this uid a writer at that name is what reaches the
//     driver's blocking read-only retry, which is the branch scenario 24 already
//     pins through the same driver path at index.db. Staging it here would buy a
//     second copy of that hang and lose scenario 37's own finding, which is what
//     an ungated build does when nothing blocks at all.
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
//     window and what actually closes it. A pipe planted after Open has returned
//     is a different case and is staged: see seal_unix_test.go.
//   - Which of the four paths is reported when more than one is bad. indexPaths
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

	"github.com/juthoff/Media-Player/server/internal/library"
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
// value at all: no open the driver makes carries O_NONBLOCK, so a pipe it opens
// read-only suspends the call in the kernel and no timeout of the driver's own
// ends it. Which open that is differs by path — the read-only retry after a
// failed O_RDWR at the index and its WAL companions, the hot-journal probe at
// the rollback journal, which needs no retry to get there.
//
// The symptom without this bound is the package timing out ten minutes later
// with nothing on record about which call did it,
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
// The mode is a parameter and not a constant because at three of the four paths
// it decides whether the bug reproduces. A pipe this uid can write to is opened
// successfully by the driver's first open and hangs nothing; only one it cannot
// reaches the read-only retry that blocks. Scenarios 21 to 23 stage 0666 — what
// a planted pipe looks like, and far enough from anything this package writes
// that a narrowed mode afterwards could only mean something had crossed the
// gate — and scenario 24 stages the unwritable one.
//
// The rollback journal is where that stops being true, which is why scenario 25
// stages 0666 and still reproduces a hang. Nothing opens that name O_RDWR first,
// so there is no failed open to fall back from and no mode that spares it; what
// decides the outcome there is whether the database holds pages.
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
	// remove and now refuses the start over where it cannot — so what reaches this
	// gate is a plant made while that directory was still open, or one made by this
	// server's own uid. What changes is what the plant buys. A link costs the
	// household's index; a pipe costs the boot, because the driver hands the name
	// straight to open(2) and no context cancels a syscall parked in the kernel.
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

	// The three names beside the index are the easier plant for the reason
	// scenario 17 gives: SQLite checkpoints and unlinks the WAL companions when the
	// last connection closes and removes the journal when its transaction ends, so
	// they are normally absent and creating one replaces nothing and disturbs
	// nothing. They are also the worse plant. A pipe at the index is at least a
	// path somebody may notice going missing; a pipe at index.db-wal sits at a name
	// that is supposed to come and go, and it stops every boot from the moment it
	// is planted.
	// This list mirrors indexPaths in storage.go, which is the authority for what
	// the refusal walks. A path added there is refused in production and untested
	// here until it is named in this loop as well, and nothing but this sentence
	// connects the two. It mirrors the suffixes and not the whole list: the base
	// path indexPaths starts with is scenarios 21 and 24's.
	// The -journal arm is the empty-index half of scenario 25 and reddens for a
	// different reason than the rest of this loop does. With the gate absent,
	// nothing hangs here: the hot-journal probe deletes a journal it finds beside a
	// zero-page database rather than opening it, so Open succeeds and the pipe is
	// gone — which the sentinel and assertStillPipe below both catch. What hangs is
	// the same plant against a populated index, and that is scenario 25's.
	for _, companion := range []string{"-wal", "-shm", "-journal"} {
		t.Run("a named pipe at the index's "+companion+" name fails the open", func(t *testing.T) {
			// Attributes checked: the error against ErrIndexNotRegular and against
			// ErrIndexSymlink, the path its message names, that index.db itself was
			// never created, that Open returned inside openDeadline, and that the pipe
			// is still there as it was staged.
			t.Parallel()

			path := indexPath(t)
			staged := stagePipe(t, path+companion, 0o666)

			db, err := openWithDeadline(t, path)

			if !errors.Is(err, storage.ErrIndexNotRegular) {
				t.Errorf("Open() = %v, want ErrIndexNotRegular: the names SQLite uses beside the "+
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
	// neither which of the paths stopped the boot nor that what stands there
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

// TestOpenRefusesPipeAtTheJournal covers a named pipe planted at
// index.db-journal beside an index that already holds pages. See scenario 25 in
// the file header.
func TestOpenRefusesPipeAtTheJournal(t *testing.T) {
	// Attributes checked: the error against ErrIndexNotRegular and against
	// ErrIndexSymlink, that no handle came back with it, that the message names
	// the journal and not the index path the operator configured, the mode it
	// names, that Open returned inside openDeadline, that neither WAL companion
	// was created, that the pipe is still there as it was staged, and that the
	// index behind it still answers once the pipe is taken away.
	t.Parallel()

	path := indexPath(t)

	// The index is populated first, and that is the precondition rather than
	// realism for its own sake. SQLite reaches the rollback journal through the
	// hot-journal probe at the top of its shared lock, which runs before it opens
	// the write-ahead log and therefore before WAL protects the name at all; the
	// probe only opens the journal when the database already holds pages, and on
	// a zero-page one it deletes the name instead. So the plant that hangs is the
	// one made against an installed server, and a first run is not it. Migrating
	// alone would satisfy the page count — the seeded root is there so the third
	// open below has something of the household's to read back.
	first, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the first Open() = %v, want nil", err)
	}
	// Registered before the seeding below, which can Fatalf: the explicit Close
	// underneath is the one that matters — it is what leaves a populated index
	// with none of the companions standing, which is the state the plant is made
	// against — but a seedRoot that ends the test would otherwise leave both pools
	// open while t.TempDir unlinks the files under them. Closing twice is
	// harmless; not closing at all is the one path in this scenario that leaks a
	// handle.
	t.Cleanup(func() { _ = first.Close() })
	seeded := seedRoot(t, first, "Filme", "/media/filme", library.TypeMovie)
	if err := first.Close(); err != nil {
		t.Fatalf("closing the first handle: %v", err)
	}

	// 0666 rather than scenario 24's 0444, and the difference is the finding. The
	// index and the shared-memory file only park the boot when the pipe denies
	// this uid a writer, because it is the driver's read-only retry after a failed
	// O_RDWR that carries no O_NONBLOCK. The hot-journal probe opens read-only
	// outright, so a pipe anybody can write to is enough — this name is the easier
	// plant of the two, not the harder one.
	staged := stagePipe(t, path+"-journal", 0o666)

	db, err := openWithDeadline(t, path)

	if !errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular: the rollback journal is opened by the same "+
			"driver on the way to every read transaction, whatever journal mode the DSN asks for", err)
	}
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here is a "+
			"symbolic link", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}

	// The configured path is a prefix of the refused one, so the second question
	// cannot be asked as a plain Contains for scenario 22's reason: every correct
	// message contains index.db by containing index.db-journal.
	message := fmt.Sprint(err)
	if !strings.Contains(message, path+"-journal") {
		t.Errorf("Open() = %v, want the message to name %s: the path it refused is not the path the "+
			"operator gave it", err, path+"-journal")
	}
	if elsewhere := strings.ReplaceAll(message, path+"-journal", ""); strings.Contains(elsewhere, path) {
		t.Errorf("Open() = %v, want it to name %s and not %s on its own: the index is not what "+
			"stopped the boot and is not what has to be dealt with", err, path+"-journal", path)
	}
	assertNamesMode(t, err, path+"-journal")

	// Not the claim scenarios 21 to 24 make with the same two calls, because here a
	// connection did get that far: the first Open created both and Close
	// checkpointed and unlinked them. What is asserted is narrower and still worth
	// asserting — the refused Open added nothing of its own beside the index.
	assertAbsent(t, path+"-wal", "the refused Open is handed no path, so the write-ahead log the first "+
		"one left checkpointed stays gone")
	assertAbsent(t, path+"-shm", "the refused Open is handed no path, so the shared-memory file the "+
		"first one left behind stays gone")

	// The assertion that separates this refusal from what SQLite does with the
	// same plant on an empty index, which is to unlink it: what is refused here is
	// left exactly where it was found, because a boot that quietly deletes a
	// filesystem object it did not create leaves nobody anything to read.
	assertStillPipe(t, path+"-journal", staged)

	// And the index itself is untouched by the refusal it caused. This is the half
	// that reddens on a build without the gate for a reason other than the
	// deadline: with the journal ungated, the driver reaches the populated
	// database with a pipe standing at its rollback journal, and what the
	// household has configured is behind it.
	if err := os.Remove(path + "-journal"); err != nil {
		t.Fatalf("removing the staged pipe: %v", err)
	}
	third, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the third Open() = %v, want nil: taking the pipe away leaves an ordinary index "+
			"that has to open", err)
	}
	defer third.Close()

	roots, err := third.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the library roots = %v, want the index to answer", err)
	}
	if len(roots) != 1 || roots[0].ID != seeded.ID || roots[0].Name != seeded.Name {
		t.Errorf("the index holds %v afterwards, want the %q root it was seeded with: a refused boot "+
			"reads nothing and writes nothing", roots, seeded.Name)
	}
}

// TestOpenRefusesPipeAtTheWriteAheadLog covers a named pipe planted at
// index.db-wal beside an index that already holds pages — the deployment shape
// scenario 22's -wal arm inverts, and the one an installed server actually
// meets. See scenario 37 in the file header.
func TestOpenRefusesPipeAtTheWriteAheadLog(t *testing.T) {
	// Attributes checked: the error against ErrIndexNotRegular and against
	// ErrIndexSymlink, that no handle came back with it, that the message names
	// the write-ahead log and not the index path the operator configured, the
	// mode it names, that Open returned inside openDeadline, that neither the
	// shared-memory file nor the rollback journal was created, that the pipe is
	// still there as it was staged, and that the seeded root behind it reads back
	// once the pipe is removed.
	t.Parallel()

	path := indexPath(t)

	// The index is populated first, and that is the precondition rather than
	// scene-setting. Scenario 22 plants at this name on a first run, where there
	// is no database for the plant to sit in front of; what an operator has is an
	// installed server whose index holds the household's libraries, and -wal is a
	// name SQLite creates when a connection opens and checkpoints and unlinks when
	// the last one closes — so planting there replaces nothing, disturbs nothing
	// and is invisible until the next start. Close is what makes that true here:
	// it takes both WAL companions away again, leaving a populated index with this
	// name genuinely absent, which is the state a plant is made against.
	first, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the first Open() = %v, want nil", err)
	}
	// Registered before the seeding below, which can Fatalf: the explicit Close
	// underneath is the one that matters — it is what checkpoints and unlinks the
	// companions, and the plant depends on it having happened — but a seedRoot that
	// ends the test would otherwise leave both pools open while t.TempDir unlinks
	// the files under them. Closing twice is harmless; not closing at all is the
	// one path in this scenario that leaks a handle.
	t.Cleanup(func() { _ = first.Close() })
	seeded := seedRoot(t, first, "Filme", "/media/filme", library.TypeMovie)
	if err := first.Close(); err != nil {
		t.Fatalf("closing the first handle: %v", err)
	}

	// 0666, and that choice is the scenario rather than a default carried over.
	// This is the name where the driver opens O_RDWR first, which a FIFO answers
	// immediately — so 0666 is precisely the mode that does *not* hang, and on a
	// build without the gate it is the mode that used to succeed: the open went
	// through and the boot carried on over the populated index behind it, with the
	// pipe standing where it was planted for as long as the handle lived. Scenario
	// 24 already stages the writer-denying 0444 that reaches the blocking
	// read-only retry through this same driver path, so staging that here would
	// test the hang and miss this finding entirely.
	staged := stagePipe(t, path+"-wal", 0o666)

	db, err := openWithDeadline(t, path)

	if !errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular: the write-ahead log holds the same pages the "+
			"index does, and a name that is not an ordinary file is refused there whether or not "+
			"opening it would have blocked", err)
	}
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want ErrIndexNotRegular and not ErrIndexSymlink: nothing here is a "+
			"symbolic link", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}

	// The configured path is a prefix of the refused one, so the second question
	// cannot be asked as a plain Contains for scenario 22's reason: every correct
	// message contains index.db by containing index.db-wal.
	message := fmt.Sprint(err)
	if !strings.Contains(message, path+"-wal") {
		t.Errorf("Open() = %v, want the message to name %s: the path it refused is not the path the "+
			"operator gave it", err, path+"-wal")
	}
	if elsewhere := strings.ReplaceAll(message, path+"-wal", ""); strings.Contains(elsewhere, path) {
		t.Errorf("Open() = %v, want it to name %s and not %s on its own: the index is not what "+
			"stopped the boot and is not what has to be dealt with", err, path+"-wal", path)
	}
	// Narrower than the same two calls in scenarios 21 to 24, as in scenario 25: a
	// connection did get this far once, and Close checkpointed and unlinked what it
	// made. What is asserted is that the refused Open added nothing of its own —
	// the shared-memory file it would have needed to open the log, and the rollback
	// journal a write transaction would have left.
	assertAbsent(t, path+"-shm", "the refused Open is handed no path, so the shared-memory file the "+
		"first one left behind stays gone")
	assertAbsent(t, path+"-journal", "the refused Open is handed no path, so no write transaction "+
		"opens and no rollback journal is created")

	// The pipe still being there is what this scenario is for, and which assertion
	// reddens without the gate is worth writing down because it differs from every
	// other scenario in this file. Everywhere else openWithDeadline is what
	// separates a refusal from a hang; here nothing hangs — an O_RDWR open of a
	// 0666 FIFO returns at once — so the deadline is a guard against a future
	// regression rather than the discriminator, and simplifying the rest away on
	// the assumption that it is load-bearing would leave a suite that proves
	// nothing. Measured on a build with the regular-file branch taken out, Open
	// returns a nil error and a live handle in milliseconds, and by the time this
	// assertion runs the pipe is gone. What takes it is this test rather than the
	// driver, which is worth knowing before reading a mechanism into it: the
	// db != nil branch above closes the handle it should never have been handed,
	// and that last close is what unlinks whatever stands at the name, a planted
	// pipe included — the lifecycle indexPaths records. The unlink is what was
	// measured; a checkpoint into a pipe was not. Suppress that one Close on the
	// same build and the pipe is still there, carrying 0600 rather than the 0666
	// it was staged with. Not this package's doing: tightenIndexFile returns on
	// anything that is not a regular file, which scenario 13 asserts. It is the
	// driver, which gives the log the mode of the database file — measured with a
	// bare sql.Open and no internal/storage in the picture at all, where a 0666
	// pipe took 0644 beside a 0644 index. Either way the plant survives the open and goes at
	// the close of the handle that opened it, and a boot that carries on over a
	// filesystem object it did not create leaves the operator nothing to find and
	// no reason to look.
	//
	// Before assertNamesMode rather than after it, which is not cosmetic. That
	// helper lstats the staged path to read a mode out of, so on the build this
	// scenario is written against it Fatalfs on the missing pipe — ending the test
	// on a message about reading a mode, with the assertion that actually states
	// the invariant never reached and the seeded-root readback below never run.
	// Ordered this way the finding reports itself in the words of the thing that
	// went wrong, and the mode check keeps a pipe to read from.
	assertStillPipe(t, path+"-wal", staged)
	assertNamesMode(t, err, path+"-wal")

	// And the household's index is behind that plant, untouched by the refusal it
	// caused. Removing the pipe leaves an ordinary installed server, which has to
	// open and still hold what it was seeded with.
	if err := os.Remove(path + "-wal"); err != nil {
		t.Fatalf("removing the staged pipe: %v", err)
	}
	third, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the third Open() = %v, want nil: taking the pipe away leaves an ordinary index "+
			"that has to open", err)
	}
	defer third.Close()

	roots, err := third.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the library roots = %v, want the index to answer", err)
	}
	if len(roots) != 1 || roots[0].ID != seeded.ID || roots[0].Name != seeded.Name {
		t.Errorf("the index holds %v afterwards, want the %q root it was seeded with: a refused boot "+
			"reads nothing and writes nothing", roots, seeded.Name)
	}
}
