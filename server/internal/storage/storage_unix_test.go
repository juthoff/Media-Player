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
//  9. a data directory that already exists world-readable is reported and
//     tightened — checks: the permission bits on the directory afterwards, that
//     its owner and group bits survived, and the warning text with its path and
//     mode attributes
//  10. the index and the files SQLite keeps beside it are not readable beyond
//     their owner — checks, for a fresh index and for one that was already at
//     0644: the permission bits on index.db and on the -wal and -shm files
//     beside it, that at least one of those two companions was there to be
//     checked at all, the warning text with its path and mode attributes, and
//     that the index is still usable afterwards
//
// Out of scope:
//   - A data directory or an index this process can neither stat nor chmod.
//     Every one of those failures is a warning and Open still returns a usable
//     handle, which is the design; staging one means an ownership a test process
//     cannot arrange without being root, and a root runner ignores the mode.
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
	// Attributes checked: the permission bits on the data directory afterwards,
	// that its owner and group bits are unchanged, and the warning text with its
	// path and mode attributes.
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

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(dir, "index.db"),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("Open() = %v, want nil", err)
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
		if want := "readable beyond its owner"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to say %q", logged.String(), want)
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
