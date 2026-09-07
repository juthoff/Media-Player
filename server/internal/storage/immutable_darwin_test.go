//go:build darwin

// Tests for the boot Open refuses over a data directory it could not narrow.
//
// The refusal this covers has two halves, and only one of them is hard to stage.
// Where the mode cannot be read at all the open fails, the fallback judges the
// path instead, and any non-root runner can arrange that with one chmod — that is
// scenario 30, in storage_unix_test.go, and it needs nothing from this file. What
// is left, and what this file exists for, is the other half: a directory this
// process can read, finds writable, and cannot repair. Three routes lead there —
// a second uid, which a test process cannot arrange and a root runner would
// ignore; a filesystem that accepts a chmod and keeps the mode it was mounted
// with, such as exFAT or a CIFS mount with a forced dmask, which a test cannot
// mount; and an immutable flag, which needs no privilege at all.
//
// The third is what this file uses. chflags(2) with UF_IMMUTABLE — `chflags uchg`
// — is settable by the owner of the file, makes fchmod answer EPERM while leaving
// the mode exactly as staged, and is reversible by the same call. Everything it
// touches is inside t.TempDir, so no system directory is involved and there is no
// difference between a root runner and an ordinary one, which is what makes it a
// better trade than the /tmp route tighten_unix_test.go declines.
//
// Build-tagged darwin and not unix, which is the cost of it. Linux's equivalent
// is chattr +i, and setting FS_IMMUTABLE_FL needs CAP_LINUX_IMMUTABLE — a
// unix-tagged version of this file would fail on any CI runner that is not root
// with that capability, and skipping there would leave a scenario that only ever
// skips. So this covers its half of the refusal on a developer machine and not in
// CI — which is survivable precisely because it is no longer the only coverage
// the refusal has. Scenario 30 reaches ErrDataDirWritable end to end on every
// non-root runner, scenario 38 pins the decision this file stages — which of the
// two modes answers once the chmod has been tried — on synthetic modes and no
// filesystem at all, scenario 26 pins the predicate that decision is made of,
// and scenarios 27 and 31 pin the two ways a directory must *not* be refused.
//
// Package storage_test, continuing the external package storage_test.go
// establishes and reusing capturingLogger, indexPerm and assertAbsent. Going
// through Open rather than calling tightenDataDir directly is the stronger
// assertion here and the reason for the external package: what is in question is
// not whether the function returns an error but whether that error stops the boot
// before anything is created, and ErrDataDirWritable is exported so the sentinel
// is reachable from outside.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  29. a data directory this process cannot narrow refuses the start — checks:
//     the error against ErrDataDirWritable, that no handle came back with it, the
//     warning that the tightening failed, the directory and the whole mode named
//     in the message, the shell-quoted directory in the remediation command, the
//     directory's permission bits afterwards, and that no index was created
//
// Out of scope:
//   - Every reason a chmod can fail other than the flag staged here. What decides
//     the refusal is the mode that survived and never the chmod's own error, so
//     EPERM from an ownership this test cannot arrange and EPERM from an immutable
//     flag reach the same branch by the same route; staging a second errno would
//     re-run this scenario rather than add one.
//   - A filesystem that accepts the chmod and changes nothing — the exFAT and
//     CIFS case ErrDataDirWritable's own documentation names. It reaches the same
//     read-back with the same answer, and a test cannot mount one.
//   - The immutable flag on the index rather than on the data directory. That
//     stages the failing-chmod branch of tightenIndexFile, and it is scenario 67 in
//     tighten_immutable_darwin_test.go rather than here: reaching that function
//     from this external package means going through Open, which would have to open
//     an immutable database file for writing and would fail at the driver instead
//     of at the branch. In-package and calling it directly is what makes it a
//     scenario at all.
package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// ufImmutable is UF_IMMUTABLE from <sys/stat.h>: the owner-settable flag that
// makes a file or directory unmodifiable, which `chflags uchg` sets.
//
// Written out rather than imported. The standard library's syscall package
// exports Chflags on darwin but none of the flag values to pass it, and the
// package that does have them, golang.org/x/sys/unix, is an indirect dependency
// of this module — importing it from a test would promote it to a direct one and
// change go.mod for a single constant. The value is part of the darwin ABI and
// has not moved since 4.4BSD; a wrong one would not go unnoticed either, because
// the chmod would then succeed and the scenario would fail on its own
// tightening-failed assertion rather than passing quietly.
const ufImmutable = 0x00000002

// TestOpenRefusesWritableDataDir covers a data directory anyone on the machine
// can create a name in, which this server tried to narrow and could not. See
// scenario 29 in the file header.
func TestOpenRefusesWritableDataDir(t *testing.T) {
	// Attributes checked: the error against ErrDataDirWritable, that no handle came
	// back with it, the warning that the tightening failed, the directory and whole
	// mode named in the message, the shell-quoted directory in the remediation
	// command, the directory's permission bits afterwards, and that no index was
	// created.
	t.Parallel()

	// Staged at 0777 with an explicit Chmod after MkdirAll, for the umask reason
	// scenario 9 records — and here the Chmod has to come before the flag, because
	// an immutable directory is one nothing can chmod, this test included.
	logger, logged := capturingLogger()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatalf("staging the data directory: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("setting the data directory to 0777: %v", err)
	}
	if err := syscall.Chflags(dir, ufImmutable); err != nil {
		// Skipped rather than failed. The flag is a filesystem feature and not every
		// volume a developer checks out onto carries one — a case-sensitive disk
		// image, a network share, a container bind mount — and a test that cannot
		// stage its precondition has found nothing about the subject.
		t.Skipf("chflags uchg on %s: %v — this filesystem carries no immutable flag, so the one "+
			"portable-enough way to stage a chmod that fails is unavailable here", dir, err)
	}
	// Registered the instant the flag is set and before the first assertion, never
	// after them. Cleanups run last-in-first-out, so this fires ahead of
	// t.TempDir's own removal; without it a t.Fatalf below would leave an immutable
	// directory that RemoveAll cannot delete, and every later run on this machine
	// would inherit the litter.
	t.Cleanup(func() { _ = syscall.Chflags(dir, 0) })

	path := filepath.Join(dir, "index.db")
	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: logger})

	if !errors.Is(err, storage.ErrDataDirWritable) {
		t.Fatalf("Open() = %v, want ErrDataDirWritable: a directory anyone on this machine can "+
			"create a name in is one where a rollback journal planted at index.db-journal is played "+
			"back into the index on the next start and then deletes itself", err)
	}
	// No assertion here that the answer is neither planted-path sentinel, though
	// the ordering it would describe is real. Nothing is planted in this directory
	// and nothing can be — UF_IMMUTABLE is precisely the flag that stops an entry
	// being created — so refusePlantedIndex would find four ENOENTs and return nil
	// whichever order the two checks ran in, and the assertion could not fail. That
	// ordering is pinned where it can be: scenario 30 plants a dangling link inside
	// its 0333 directory, which the owner is free to do, and scenario 20 covers the
	// same question from the other side.
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil: the point of the refusal is that "+
			"nothing above this package is handed an index it cannot vouch for", err)
		db.Close()
	}

	// The failed chmod, asserted so that this scenario cannot pass for the wrong
	// reason. Without it a build where the flag silently did nothing and the chmod
	// succeeded would have to fail some other assertion to be noticed; this is what
	// says the directory reached the read-back still open because the repair was
	// refused, which is the state the scenario is named for.
	if want := "tightening the data directory failed"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: the errno is what tells an operator whether "+
			"this is an ownership problem or a filesystem with no modes to set", logged.String(), want)
	}
	// Directory and mode as one contiguous pair, for the reason scenario 14 gives.
	// cmd/mediaserver prints this error to stderr rather than through the logger,
	// so this sentence stands alone in front of whoever has to fix it, and a mode
	// with no path beside it is not something they can act on.
	//
	// The whole mode rather than the octal the warning above uses: the refusal
	// prints what refusePlantedIndex prints, so that a sticky directory is
	// distinguishable from a plain one — which is the case dataDirRefuseMask
	// explains is not an exemption.
	if want := dir + " is drwxrwxrwx"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: the warning names the mode as found "+
			"and this names the mode still there, which is the one a chmod has to change", err, want)
	}

	// Unchanged, which is the whole precondition read back. A directory at 0750
	// here would mean the chmod had worked after all and the refusal had come from
	// somewhere else entirely.
	if got, want := indexPerm(t, dir), os.FileMode(0o777); got != want {
		t.Errorf("the data directory is mode %#o afterwards, want the %#o it was staged with: the "+
			"refusal is decided by the mode that survived, so a mode that did not survive is a "+
			"different scenario", got, want)
	}
	// The single-quoted path inside the remediation command, and inside the command
	// rather than anywhere in the message: the sentence above it names the
	// directory bare on purpose, so a check for the path alone passes on that
	// occurrence and never reaches the command. %q is what this used to be, and it
	// quotes for Go rather than for sh — scenario 35 covers the path with a space
	// in it that makes the difference visible.
	if want := "chmod g-w,o-w '" + dir + "'"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: this is the one string in the package "+
			"written to be pasted into a terminal", err, want)
	}

	// Belt and braces here rather than load-bearing, which is worth being honest
	// about: UF_IMMUTABLE stops an entry being created in this directory at all, so
	// this assertion holds whether or not the refusal exists and cannot fail on its
	// own. It is scenario 30 that earns the same line — there the owner genuinely
	// can create index.db, so a boot that carried on would leave one behind. Kept
	// because the claim is still one worth stating at both sites.
	assertAbsent(t, path, "the directory is refused before the index is created, and a boot that "+
		"stops must not leave a database behind in a directory anyone can write to")
}
