//go:build darwin

// Test for the one branch of tightenIndexFile that needs a file this process may
// open and may not chmod: the fchmod that fails after the mode has already been
// reported.
//
// It is the file half of what immutable_darwin_test.go stages for the data
// directory, and it lives apart from both neighbours for a reason each of them
// records. tighten_unix_test.go cannot hold it, because the only privilege-free
// way to make an fchmod fail is darwin's chflags and that file is tagged unix.
// immutable_darwin_test.go cannot hold it either, because that one is external
// and reaching tightenIndexFile from outside means going through Open — which
// would have to open an immutable database file for writing, so the scenario
// would fail at the driver rather than at the branch it is aiming for.
//
// Both of those files used to put this branch out of scope, on the argument that
// it decides between a warning and a warning and is not worth a
// platform-specific test. The argument still holds as far as it goes; what has
// changed is the price. chflags uchg is already in the package, already skips
// cleanly on a volume without the flag, and the branch is the last uncovered
// statement in the function — so the test is four lines of staging rather than a
// new mechanism, and the alternative is a coverage gap that has to be explained
// on every report instead.
//
// What it costs is honest and unchanged: on Linux this file does not build, so
// storage.go's failed-chmod warning is covered on a developer machine and not in
// CI, exactly as scenario 29 is.
//
// Package storage, continuing tighten_unix_test.go: the subject is unexported,
// and calling it directly is what takes SQLite and the process umask out of the
// scenario so the staged mode means the same thing on every runner.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  67. an index file this process may open and may not narrow is reported twice
//     and left alone — checks: the warning that the file was reachable with its
//     path and mode attributes, the warning that the tightening failed, and the
//     permission bits afterwards
//
// Out of scope:
//   - Every reason an fchmod can fail other than the flag staged here. What the
//     function does about it is the same warning by the same route, so a second
//     errno would re-run this scenario rather than add one. Scenario 29 makes the
//     same note for the directory.
package storage

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// ufImmutableFile is UF_IMMUTABLE from <sys/stat.h>, the owner-settable flag
// `chflags uchg` sets. It is immutable_darwin_test.go's ufImmutable under a
// different name: that constant belongs to the external test package and this
// file is in the internal one, so the value is written out twice rather than
// exported across the boundary for a single scenario. Its declaration there
// records why the literal is written out at all rather than imported.
const ufImmutableFile = 0x00000002

// TestTightenIndexFileCannotNarrow covers an index reachable by somebody else
// that this process cannot repair. See scenario 67 in the file header.
func TestTightenIndexFileCannotNarrow(t *testing.T) {
	// Attributes checked: the exposure warning with its path and mode attributes, the
	// warning that the tightening failed, and the file's permission bits afterwards.
	t.Parallel()

	// 0644 staged with an explicit chmod, for the umask reason scenario 14 records,
	// and the chmod before the flag because an immutable file is one nothing can
	// chmod — this test included.
	logger, logged := tightenLogger()
	path := filepath.Join(t.TempDir(), "index.db")
	stageIndexFile(t, path, 0o644)
	if err := syscall.Chflags(path, ufImmutableFile); err != nil {
		// Skipped rather than failed, for scenario 29's reason: the flag is a
		// filesystem feature, and a test that cannot stage its precondition has found
		// nothing about the subject.
		t.Skipf("chflags uchg on %s: %v — this filesystem carries no immutable flag, so the one "+
			"privilege-free way to stage an fchmod that fails is unavailable here", path, err)
	}
	// Registered the instant the flag is set and before the first assertion.
	// Cleanups run last-in-first-out, so this fires ahead of t.TempDir's own
	// removal; without it a failed assertion would leave an immutable file that
	// RemoveAll cannot delete.
	t.Cleanup(func() { _ = syscall.Chflags(path, 0) })

	tightenIndexFile(t.Context(), logger, path, true)

	// Both warnings, and both are load-bearing. The first is what says the mode was
	// judged rather than the open having failed; the second is what says the repair
	// was attempted and refused, which is the branch this file exists for. Without
	// the second, a build where the flag silently did nothing would pass here.
	if want := "the index was reachable by somebody other than its owner"; !strings.Contains(
		logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: a file this process cannot narrow is still a "+
			"file whose exposure an operator has to be told about", logged.String(), want)
	}
	if want := "tightening the index failed"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to say %q: the errno is what tells an operator whether "+
			"this is an ownership problem or a filesystem with no modes to set", logged.String(), want)
	}
	// The path and the mode as found, so the line names a file rather than reporting
	// an exposure in the abstract.
	if want := "path=" + path; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to carry %q", logged.String(), want)
	}
	if want := "mode=0644"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log is %s, want it to carry %q: the mode as found is what says how far the "+
			"exposure went", logged.String(), want)
	}

	// Unchanged, which is the precondition read back. 0600 here would mean the
	// chmod had worked after all and the scenario had covered nothing — and this
	// function never fails a boot, so the mode is the only place that shows.
	if got, want := permOf(t, path), os.FileMode(0o644); got != want {
		t.Errorf("the index is mode %#o afterwards, want the %#o it was staged with: nothing here "+
			"repairs a file this process does not control, and nothing here refuses the start "+
			"over one either", got, want)
	}
}
