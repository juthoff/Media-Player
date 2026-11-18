//go:build unix

// Tests for the index paths Open refuses for where they point rather than for
// what stands at them.
//
// A separate file from storage_unix_test.go, whose header states that a
// permission bit is what every scenario in it stages: these stage a symbolic
// link and assert that no database was opened through it, which is a different
// subject with a different failure. It is one of the two places in this package
// where Open refuses a path for what is at it rather than because it could not
// be created — nonregular_unix_test.go is the other, for the paths that are not
// ordinary files at all — while scenario 7's unwritable parent is the
// disk-shaped failure and a different question again.
//
// A hard link is here too, as the one link Open does not refuse: it is
// reported and the start goes on (#127). Scenarios 244 to 246 are that half,
// and the only ones in this file whose boot does not stop.
//
// Package storage_test, continuing the external package storage_test.go
// establishes and reusing its helpers: what is asserted is what cmd/mediaserver
// gets from calling Open the way it does, which for scenarios 16 to 20 is a
// boot that stops and for 244 to 246 is a boot that goes on with a warning.
//
// Build-tagged for storage_unix_test.go's reason. A symbolic link is what
// scenarios 16 to 20 stage, and creating one on Windows needs a privilege a test
// runner does not have — an untagged version of this file would fail there for a
// reason that has nothing to do with the subject. The hard-link scenarios need
// the tag on their own account: the link count Open reads is syscall.Stat_t's.
//
// The numbering continues storage_test.go, storage_unix_test.go and
// tighten_unix_test.go rather than restarting; the package keeps one sequence.
//
// Scenarios:
//  16. a symbolic link where the index goes fails the open rather than being
//     followed — checks: the error against ErrIndexSymlink, that it is not
//     ErrIndexNotRegular, that no handle came back with it, that the link's
//     target was never created, and that the path is still a link pointing where
//     it did
//  17. a symbolic link at a name SQLite keeps beside the index fails the open
//     too — checks, for -wal, -shm and -journal: the error against
//     ErrIndexSymlink, that it
//     is not ErrIndexNotRegular, that the message names the companion rather
//     than the index path the operator configured, that the link's target was
//     never created, and that index.db itself was never created either
//  18. the files an unclean shutdown leaves beside the index are not refused,
//     and what the index held is still there afterwards — checks: that Open
//     succeeds over an index that already has both WAL companions and an empty
//     rollback journal beside it, that the index it returns answers, and that a
//     library root seeded before the staging reads back unchanged. The journal
//     is what keeps the regular-file gate from being widened into "refuse this
//     name outright", which would turn the one crash a mount without shared
//     memory can leave behind into a server that never starts again; the seeded
//     root is what would notice a gate that started acting on journal content
//     rather than on file type
//  19. an index path this process cannot check at all fails the open rather than
//     being handed to SQLite anyway — checks: the error against fs.ErrPermission,
//     that it is neither ErrIndexSymlink nor ErrIndexNotRegular, that the message
//     says which step stopped and names the path it stopped on, and that no
//     handle came back with it
//  20. a boot the planted link stops still narrows the data directory it was
//     planted in — checks: the error against ErrIndexSymlink, the directory's
//     permission bits afterwards, and the warning text with its mode attribute
//  244. an index with a second hard link is reported and still opened — checks:
//     that Open returns a handle and no error, and that the log carries a
//     level=WARN record saying "more than one hard link" whose path attribute is
//     the index path and whose links attribute is 2
//  245. a second hard link at a name SQLite keeps beside the index is reported
//     against that name — checks, for -wal, -shm and -journal: that Open returns
//     a handle and no error, and that the warning's path attribute is exactly the
//     companion path rather than the index path the operator configured, with
//     links=2
//  246. an ordinary index says nothing about hard links — checks: that a reopen
//     of an index nothing else links to succeeds and that no log record mentions
//     a hard link
//  249. every linked name gets its own warning (#799) — checks: that Open over
//     an index.db and an index.db-wal that each have a second hard link returns
//     a handle and no error, and that the log carries exactly two "more than
//     one hard link" records, one whose path attribute is the index and one
//     whose path attribute is the -wal file. A warnLinkedIndex that returned
//     after its first warning passes every row of 244 and 245 and fails here
//
// Out of scope:
//   - The race between the check and SQLite's own open. The driver takes a path
//     and not a descriptor, so the two are separate resolutions by construction;
//     refusePlantedIndex documents the window and what actually closes it, and
//     there is no way to stage it that would not be staging the test's own
//     timing. A link planted after Open has returned is a different case and is
//     staged: see seal_unix_test.go.
//   - Refusing a hard link. One is reported (scenarios 244 and 245) and never
//     refused: a hard-link snapshot of the data directory, such as cp -al,
//     leaves the live index with a second link as an ordinary matter, and a
//     server that would not start after every snapshot is the worse failure. A link count above 2 is the
//     same branch with a different number and is not staged separately.
//   - A regular file another user planted and owns. It is not distinguishable
//     from the index by file type, which is all the refusal reads. Unlike
//     cmd/mediaserver's signing key no owner check is made here, because an index
//     restored under the wrong uid is a plausible ordinary state rather than a
//     forgery.
//   - A symbolic link in a parent component, which is followed on purpose: a
//     /data pointing at whichever volume the household has is an ordinary
//     deployment. See tightenDataDir.
//   - A named pipe, a directory or any other non-regular file at these paths.
//     That is a different failure with a sentinel of its own — SQLite has no
//     O_NONBLOCK, so such a path hangs the boot rather than ending it — and
//     nonregular_unix_test.go covers it, including the bound that keeps a
//     regression there from timing the package out instead of naming itself.
package storage_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// danglingLink plants a symbolic link at path, pointing at a name in a
// directory of its own that nothing creates.
//
// Dangling on purpose, and it is what makes scenario 16 an assertion rather
// than an observation: SQLite opens the main database O_RDWR|O_CREAT after
// resolving the name, so a target that exists afterwards can only be a link
// that was followed. A target staged as a real file would leave "it was
// written through" and "it was there already" indistinguishable.
//
// The target sits in a second t.TempDir rather than beside the link, the way a
// planted one would point somewhere its author already had, and so that
// creating it cannot be mistaken for the index's own directory filling up.
func danglingLink(t *testing.T, path string) string {
	t.Helper()

	target := filepath.Join(t.TempDir(), "somebody-elses.db")
	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("planting a symbolic link at %s: %v", path, err)
	}
	return target
}

// assertAbsent fails the test if there is anything at path, naming what the
// caller expected the absence to prove.
//
// os.Lstat rather than os.Stat: what these scenarios ask is whether an entry
// was created at all, and a link to a target that is still missing would make
// os.Stat answer "not there" about a name that is very much there.
func assertAbsent(t *testing.T, path, why string) {
	t.Helper()

	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Lstat(%s) = %v, want it not to be there: %s", path, err, why)
	}
}

// TestOpenRefusesLinkedIndex covers a symbolic link planted at the index and at
// each of its WAL companions. See scenarios 16 and 17 in the file header.
func TestOpenRefusesLinkedIndex(t *testing.T) {
	t.Parallel()

	t.Run("a symbolic link where the index goes fails the open", func(t *testing.T) {
		// Attributes checked: the error against ErrIndexSymlink and against
		// ErrIndexNotRegular, that no handle came back with it, that the link's
		// target was never created, and that the path is still a link pointing
		// where it did.
		t.Parallel()

		// The precondition is a data directory somebody else can write into, which
		// is what tightenDataDir exists to remove — and now refuses the start over
		// where it cannot. What is left for this scenario is the narrower case: a
		// link planted while the directory was still open, or one planted by this
		// server's own uid, either of which is already there on a boot that
		// otherwise looks correct. Followed, it is an arbitrary file create-and-write
		// as this server's uid: SQLite resolves the name before it opens it, so the
		// O_NOFOLLOW the driver passes lands on the target and does nothing.
		path := indexPath(t)
		target := danglingLink(t, path)

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})

		if !errors.Is(err, storage.ErrIndexSymlink) {
			t.Errorf("Open() = %v, want ErrIndexSymlink: an index that is a link is refused rather "+
				"than followed", err)
		}
		// The order of the two refusals asserted rather than inferred. A link is not
		// a regular file either, so a regular-file test placed first would answer
		// every planted link with the general sentinel and quietly retire this one;
		// nonregular_unix_test.go's scenarios 21 and 23 pin the same order from the
		// other side.
		if errors.Is(err, storage.ErrIndexNotRegular) {
			t.Errorf("Open() = %v, want ErrIndexSymlink and not ErrIndexNotRegular: a link is not a "+
				"regular file either, and the specific answer is the one checked first", err)
		}
		if db != nil {
			t.Errorf("Open() returned a handle alongside %v, want nil: there is no database to serve", err)
			db.Close()
		}

		// The whole scenario. A target that exists afterwards is a link that was
		// followed, and this assertion is what fails on a build without the check.
		assertAbsent(t, target, "following the link would write the household's index into a file "+
			"somebody else chose")
		assertAbsent(t, target+"-wal", "the write-ahead log is derived from the resolved name, so it "+
			"lands beside the target rather than beside the link")

		// Left exactly as it was found, like every other path this package refuses.
		// It may be an operator's mistake that a delete would destroy, and it is
		// evidence either way.
		got, err := os.Readlink(path)
		if err != nil {
			t.Fatalf("os.Readlink(%s) = %v, want the link still there", path, err)
		}
		if got != target {
			t.Errorf("%s points at %s afterwards, want the %s it was planted with: nothing here "+
				"rewrites what it refused to follow", path, got, target)
		}
	})

	// The two WAL companions are the easier plant precisely because they are normally
	// absent: SQLite checkpoints and unlinks both when the last connection closes,
	// so creating one replaces nothing and disturbs nothing.
	//
	// Both are already refused by the driver, which derives their names from the
	// resolved main path and hands them to an open carrying O_NOFOLLOW. That
	// refusal arrives as "unable to open database file", after index.db has been
	// created, and it is a property of the driver version go.mod pins rather than
	// of this package. These subtests are what make it this package's own: a driver
	// upgrade, a downgrade or a swap cannot quietly take it away without going red
	// here.
	//
	// The rollback journal is the third arm and the one whose redness comes from
	// somewhere else. A dangling link there is not followed even with the gate
	// removed: the probe for a hot journal stats the name, a link to nothing
	// answers ENOENT, and the driver concludes there is no journal and carries on.
	// So assertAbsent on the target is not what carries this arm the way it
	// carries scenario 16 — the sentinel and the handle are, because without the
	// gate Open succeeds. It is named here because indexPaths walks it, which is
	// the rule nonregular_unix_test.go states for its own loop.
	for _, companion := range []string{"-wal", "-shm", "-journal"} {
		t.Run("a symbolic link where SQLite keeps its "+companion+" file fails the open", func(t *testing.T) {
			// Attributes checked: the error against ErrIndexSymlink, the path its
			// message names, that it is not ErrIndexNotRegular, that the link's target
			// was never created, and that index.db itself was never created.
			t.Parallel()

			path := indexPath(t)
			target := danglingLink(t, path+companion)

			db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})

			if !errors.Is(err, storage.ErrIndexSymlink) {
				t.Errorf("Open() = %v, want ErrIndexSymlink: the files SQLite keeps beside the "+
					"index hold the same pages it does", err)
			}
			// The branch order at the companion positions, pinned from the link side
			// as scenario 16 pins it at the index path. A link is not a regular file
			// either, so a regular-file test placed first would answer this scenario
			// with the general sentinel.
			if errors.Is(err, storage.ErrIndexNotRegular) {
				t.Errorf("Open() = %v, want ErrIndexSymlink and not ErrIndexNotRegular: a link is "+
					"the specific answer and is the one checked first", err)
			}
			if db != nil {
				t.Errorf("Open() returned a handle alongside %v, want nil", err)
				db.Close()
			}

			// The one thing the sentinel cannot carry: which of the paths
			// stopped the boot. Here they differ — the operator configured index.db
			// and the file to deal with is the one beside it — so a message that
			// named the configured path instead would satisfy every other assertion
			// in this subtest while sending an operator to a file that is fine.
			// fmt.Sprint rather than err.Error(), so that a nil error reports above
			// rather than panicking here.
			if got := fmt.Sprint(err); !strings.Contains(got, path+companion) {
				t.Errorf("Open() = %v, want the message to name %s: the path it refused is not the "+
					"path the operator gave it", err, path+companion)
			}

			assertAbsent(t, target, "nothing is written through a planted companion either")
			// What separates this from the driver's own refusal, which happens far
			// enough in that the index is already there.
			assertAbsent(t, path, "the refusal runs before SQLite is handed the path, so the index "+
				"is not created and then abandoned")
		})
	}
}

// TestOpenNarrowsBeforeRefusing covers the order the two startup checks run in.
// See scenario 20 in the file header.
func TestOpenNarrowsBeforeRefusing(t *testing.T) {
	// Attributes checked: the error against ErrIndexSymlink, the data directory's
	// permission bits afterwards, and the warning text with its mode attribute.
	t.Parallel()

	// The only assertion that pins tightenDataDir ahead of the link check, and
	// the ordering is the load-bearing half of the defence rather than a detail:
	// narrowing the directory is what stops anything being planted there again,
	// while refusing the link only declines to follow the one already there. Swap
	// the two calls and every other scenario in this package still passes — this
	// one goes red, because a boot that stops without narrowing leaves the
	// directory just as plantable for the next boot.
	//
	// Staged at 0777 with an explicit Chmod after MkdirAll, for the umask reason
	// scenario 9 records.
	logger, logged := capturingLogger()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("setting the data directory to 0777: %v", err)
	}
	path := filepath.Join(dir, "index.db")
	danglingLink(t, path)

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})

	if !errors.Is(err, storage.ErrIndexSymlink) {
		t.Fatalf("Open() = %v, want ErrIndexSymlink", err)
	}
	if db != nil {
		db.Close()
	}

	if got, want := indexPerm(t, dir), fs.FileMode(0o750); got != want {
		t.Errorf("the data directory is mode %#o after a refused boot, want %#o: the boot stops, and "+
			"the narrowing that keeps the next one from being planted still has to have happened",
			got, want)
	}
	// The mode as it was found. A directory that stood open is what made the link
	// plantable, and whoever reads this line is the one who can judge what else
	// in there was reachable.
	if want := "mode=0777"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to carry %q", logged.String(), want)
	}
}

// TestOpenAcceptsCompanionsLeftBehind covers an index whose write-ahead log and
// shared-memory file are already on disk. See scenario 18 in the file header.
func TestOpenAcceptsCompanionsLeftBehind(t *testing.T) {
	// Attributes checked: that Open succeeds, that the index it returns answers a
	// query, and that the library root seeded before the companions were staged
	// reads back with the identifier and name it was given.
	t.Parallel()

	// The false-positive guard. A power cut on a Pi with no UPS leaves both
	// companions beside the index, and they are still there on the next boot —
	// so a check that read their presence as suspicious would turn one power cut
	// into a server that never starts again. What is refused is the file type,
	// never the fact that a path exists.
	path := indexPath(t)
	first, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the first Open() = %v, want nil", err)
	}
	// Registered before the seeding below, which can Fatalf: the explicit Close
	// underneath is the one that matters — this scenario stages companions by hand
	// afterwards, and it is that Close which takes away the ones the first handle
	// made — but a seedRoot that ends the test would otherwise leave both pools
	// open while t.TempDir unlinks the files under them. Closing twice is
	// harmless; not closing at all is the one path here that leaks a handle.
	t.Cleanup(func() { _ = first.Close() })
	// Seeded before the Close that unlinks the companions, as scenarios 25 and 37
	// do. Without it this scenario is only a false-positive guard: it proves the
	// gate does not refuse a harmless leftover, and would stay green whatever the
	// index came back holding. The root below is what makes the same test an
	// integrity guard as well — what would notice a gate that started acting on a
	// journal's content rather than on its file type, which is the shape of the
	// replay #134 is about.
	seeded := seedRoot(t, first, "Filme", "/media/filme", library.TypeMovie)
	if err := first.Close(); err != nil {
		t.Fatalf("closing the first handle: %v", err)
	}
	// Staged by hand rather than by killing the first process: Close is what
	// checkpoints and unlinks them, so a clean shutdown never leaves one. Empty
	// files are what SQLite itself recovers from — an empty write-ahead log holds
	// no committed frames, and the shared-memory file is rebuilt from it.
	//
	// Empty is also the only thing safe to stage at the journal, and for a
	// different reason than at the other two. The hot-journal probe opens a journal
	// it finds beside a populated database and reads its first byte; on a file of
	// no length that read comes back short, which the driver maps to success with
	// the byte left zero, and a zero first byte is what says the journal is not
	// hot. Anything else staged there would put this scenario through a rollback
	// of pages it invented. What is being guarded
	// against here is a gate that refused the name for existing at all, which would
	// turn the one crash a shmem-less mount can leave behind into a server that
	// never starts again — so the file has to be there, and has to be empty.
	for _, companion := range []string{"-wal", "-shm", "-journal"} {
		if err := os.WriteFile(path+companion, nil, 0o600); err != nil {
			t.Fatalf("staging %s: %v", companion, err)
		}
	}

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open() = %v, want nil: an unclean shutdown leaves these behind and the "+
			"next boot has to open over them", err)
	}
	defer db.Close()

	if _, err := db.Users().Household(t.Context()); err != nil {
		t.Errorf("reading the household profile = %v, want the index to answer", err)
	}

	// Both assertions, because they are different claims: the one above says the
	// index answers at all, this one says it answers with what was put into it.
	roots, err := db.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the library roots = %v, want the index to answer", err)
	}
	if len(roots) != 1 || roots[0].ID != seeded.ID || roots[0].Name != seeded.Name {
		t.Errorf("the index holds %v afterwards, want the %q root it was seeded with: opening over "+
			"an empty journal recovers nothing, so nothing of the household's may change", roots,
			seeded.Name)
	}
}

// TestOpenRefusesUncheckableIndex covers an index path this process cannot lstat
// at all — the branch ahead of both refusals, between "not there", which is the
// ordinary case, and anything found to be planted. See scenario 19 in the file
// header.
func TestOpenRefusesUncheckableIndex(t *testing.T) {
	// Attributes checked: the error against fs.ErrPermission and against both
	// index sentinels, the step and the path its message names, and that no handle
	// came back with it.
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("skipping: running as root, which can search a directory with no execute bit")
	}

	// A data directory readable but not searchable is what a half-applied
	// ownership change on the add-on's /data leaves behind, and it is the one
	// lstat failure that is neither absence nor a link. The read bit is kept
	// deliberately: os.MkdirAll is a no-op on a directory that already exists and
	// tightenDataDir can still open and stat it, so the boot gets as far as the
	// check and stops there rather than earlier for a different reason. The
	// explicit Chmod is what makes the mode real, because os.Mkdir's is masked by
	// the process umask.
	//
	// 0600 also clears tightenDataDir's own test — group-write and other are
	// already off — so nothing widens the directory back before the lstat runs.
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o600); err != nil {
		t.Fatalf("staging a data directory with no search bit: %v", err)
	}
	if err := os.Chmod(dir, 0o600); err != nil {
		t.Fatalf("setting the staged data directory to 0600: %v", err)
	}
	t.Cleanup(func() {
		// Restored so the temporary directory can be walked and removed whatever
		// the scenario did inside it.
		_ = os.Chmod(dir, 0o700)
	})

	path := filepath.Join(dir, "index.db")
	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err == nil {
		db.Close()
		t.Fatal("Open() = nil, want an index path that cannot be checked to fail the open: a path " +
			"this process cannot even stat is not one it may assume is not a link")
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}

	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Open() = %v, want an error that unwraps to fs.ErrPermission: what stopped it is "+
			"the lstat, and the reason has to survive being wrapped", err)
	}
	// A path that could not be read is not a path that was found to be planted.
	// Reporting one as the other would send an operator looking for a file that is
	// not there, and would spend one of this package's two boot-stopping sentinels
	// on a permission bit. This branch has to match neither of them.
	if errors.Is(err, storage.ErrIndexSymlink) {
		t.Errorf("Open() = %v, want it not to be ErrIndexSymlink: nothing here was found to be a "+
			"symbolic link, only unreadable", err)
	}
	if errors.Is(err, storage.ErrIndexNotRegular) {
		t.Errorf("Open() = %v, want it not to be ErrIndexNotRegular: the lstat never returned a "+
			"mode to judge, which is not the same as judging one and finding it wrong", err)
	}
	// Which is what separates this from the driver's own refusal. Handing the path
	// to SQLite regardless would fail too, as "unable to open database file", which
	// names neither the step nor the path.
	if want := "checking the index path"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to say %q: the step that stopped is the half an "+
			"operator cannot infer", err, want)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("Open() = %v, want the message to name %s", err, path)
	}
}

// hardLinkWarningText is the phrase the hard-link warning carries, and the one
// thing scenarios 244 to 246 look for to tell that record from the other
// warnings Open may log over the same start.
const hardLinkWarningText = "more than one hard link"

// hardLinkFromElsewhere makes path a second hard link to an empty file in a
// directory of its own, and returns that file's path.
//
// The other name sits in a second t.TempDir rather than beside path, the way a
// backup tool's snapshot directory or a planter's own copy would, so the link
// count Open reads is 2 because of a name outside the data directory — which is
// the whole of what makes it worth saying. Empty because it is the one content
// every staged name accepts: SQLite treats an empty index.db as a new database,
// and scenario 18 records why an empty companion is safe beside a populated one.
func hardLinkFromElsewhere(t *testing.T, path string) string {
	t.Helper()

	source := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(source, nil, 0o600); err != nil {
		t.Fatalf("staging the file to link from: %v", err)
	}
	if err := os.Link(source, path); err != nil {
		t.Fatalf("hard-linking %s to %s: %v", path, source, err)
	}
	return source
}

// textAttr renders attr the way slog's text handler writes it inside a record,
// key=value with the value quoted only when the handler would quote it.
//
// Rendered by the handler itself rather than spelled out here, because whether a
// path is quoted depends on what is in it: t.TempDir keeps spaces from a subtest
// name, and a hand-rolled rule would pass or fail on how the subtest was titled
// rather than on what Open logged. Time, level and message are dropped so the
// output is the attribute alone.
func textAttr(attr slog.Attr) string {
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
				return slog.Attr{}
			}
			return a
		},
	})
	slog.New(handler).Info("", attr)
	return strings.TrimSpace(buf.String())
}

// hardLinkRecord returns the one log line carrying hardLinkWarningText, failing
// the test if there is none or more than one.
//
// One line rather than the whole log, so that a path or a link count asserted
// afterwards is asserted on the warning itself and cannot be satisfied by a
// tighten record that happens to name the same file.
func hardLinkRecord(t *testing.T, log string) string {
	t.Helper()

	var found []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, hardLinkWarningText) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("the log has %d records saying %q, want exactly 1; the log is:\n%s",
			len(found), hardLinkWarningText, log)
	}
	return found[0]
}

// assertHasAttr fails the test unless record carries attr as one whole
// key=value field.
//
// Padded with spaces on both sides so the match is the whole field: without the
// trailing one, path=/x/index.db would be found inside path=/x/index.db-wal and
// a warning naming the companion would pass as one naming the index.
func assertHasAttr(t *testing.T, record string, attr slog.Attr, why string) {
	t.Helper()

	if want := textAttr(attr); !strings.Contains(" "+record+" ", " "+want+" ") {
		t.Errorf("the warning is %s, want it to carry %s: %s", record, want, why)
	}
}

// TestOpenReportsHardLinkedIndex covers a second hard link at the index and at
// each of the names SQLite keeps beside it. See scenarios 244 and 245 in the
// file header.
func TestOpenReportsHardLinkedIndex(t *testing.T) {
	t.Parallel()

	// A hard link is not a different file type, so refusePlantedIndex cannot see
	// it and must not be taught to: a hard-link snapshot such as cp -al leaves
	// exactly this behind on every run. What is left is to say so, because the other name is a
	// second way into the household's index that no mode on this directory
	// governs.
	tests := []struct {
		// name is the subtest title, read as the scenario it stages.
		name string
		// suffix is appended to the index path to give the name that is linked:
		// empty for index.db itself, otherwise the companion SQLite keeps beside it.
		suffix string
		// prime opens and closes the index once before the link is staged.
		// Companions are staged beside an index that already holds a schema, as
		// scenario 18 stages them: a clean Close unlinks -wal and -shm, so a linked
		// companion is only ever there because something put it there between two
		// starts. The index row cannot be primed, because os.Link refuses a name
		// that already exists.
		prime bool
		// pathWhy is the reason the path attribute must be exactly this name,
		// reported when it is not.
		pathWhy string
	}{
		{
			name:    "an index with a second hard link is reported and still opened",
			suffix:  "",
			prime:   false,
			pathWhy: "the operator is told which file has the second name",
		},
		// The companion rows assert the companion's own path for the reason scenario
		// 17 asserts it in its message: index.db is fine here, and a warning naming
		// it would send the operator to the one file with nothing to find.
		{
			name:    "a second hard link at the -wal file is reported against that file",
			suffix:  "-wal",
			prime:   true,
			pathWhy: "the file with the second name is the -wal companion, not the index the operator configured",
		},
		{
			name:    "a second hard link at the -shm file is reported against that file",
			suffix:  "-shm",
			prime:   true,
			pathWhy: "the file with the second name is the -shm companion, not the index the operator configured",
		},
		{
			name:    "a second hard link at the -journal file is reported against that file",
			suffix:  "-journal",
			prime:   true,
			pathWhy: "the file with the second name is the -journal companion, not the index the operator configured",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: that Open returns a handle and no error, and the
			// warning record's level, path attribute and links attribute.
			t.Parallel()

			path := indexPath(t)
			if tt.prime {
				primeIndex(t, path)
			}
			linked := path + tt.suffix
			hardLinkFromElsewhere(t, linked)
			logger, logged := capturingLogger()

			db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
			if err != nil {
				t.Fatalf("Open() = %v, want nil: a hard link is reported, never refused", err)
			}
			defer db.Close()

			record := hardLinkRecord(t, logged.String())
			if !strings.Contains(record, "level=WARN") {
				t.Errorf("the record is %s, want level=WARN: a second name for the index is something "+
					"an operator has to look at", record)
			}
			assertHasAttr(t, record, slog.String("path", linked), tt.pathWhy)
			assertHasAttr(t, record, slog.Int("links", 2), "one name here and one elsewhere, and the "+
				"count is what tells a backup's one extra name from more")
		})
	}
}

// TestOpenQuietOverUnlinkedIndex covers the ordinary index, which nothing else
// links to. See scenario 246 in the file header.
func TestOpenQuietOverUnlinkedIndex(t *testing.T) {
	// Attributes checked: that the reopen returns no error, and that no log record
	// mentions a hard link.
	t.Parallel()

	// The false-positive guard, and a reopen rather than a first open so that the
	// index and whatever Close leaves beside it are already on disk when the check
	// runs. A check that counted links wrongly — reading the directory's count, or
	// warning at 1 — would warn on every start of every install and train the
	// operator to skip the line that matters.
	path := indexPath(t)
	primeIndex(t, path)
	logger, logged := capturingLogger()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
	if err != nil {
		t.Fatalf("Open() = %v, want nil", err)
	}
	defer db.Close()

	if strings.Contains(logged.String(), "hard link") {
		t.Errorf("the log is %s, want nothing about a hard link: nothing else links to this index",
			logged.String())
	}
}

// TestOpenReportsEveryHardLinkedName covers scenario 249 in the file header.
func TestOpenReportsEveryHardLinkedName(t *testing.T) {
	// Attributes checked: that Open returns a handle and no error, the number of
	// hard-link records, and each one's path attribute.
	t.Parallel()

	// Not primed, for the reason TestOpenReportsHardLinkedIndex's index row is not:
	// os.Link refuses a name that already exists. An empty -wal beside an empty
	// index is one SQLite opens over.
	path := indexPath(t)
	names := []string{path, path + "-wal"}
	for _, name := range names {
		hardLinkFromElsewhere(t, name)
	}
	logger, logged := capturingLogger()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})
	if err != nil {
		t.Fatalf("Open() = %v, want nil: a hard link is reported, never refused", err)
	}
	defer db.Close()

	var records []string
	for line := range strings.Lines(logged.String()) {
		if strings.Contains(line, hardLinkWarningText) {
			records = append(records, strings.TrimSpace(line))
		}
	}
	if len(records) != len(names) {
		t.Fatalf("the log has %d records saying %q, want %d, one per linked name; the log is:\n%s",
			len(records), hardLinkWarningText, len(names), logged.String())
	}
	for i, name := range names {
		assertHasAttr(t, records[i], slog.String("path", name), "each linked name is reported against "+
			"itself, in the order warnLinkedIndex walks the names")
	}
}
