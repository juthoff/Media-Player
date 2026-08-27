//go:build unix

// Tests for what walkRoot does about a library root that is not the directory it
// was configured as: one replaced by a symbolic link pointing somewhere else.
//
// A separate file, and build-tagged, because staging it needs os.Symlink — the
// same reason substitution_unix_test.go is tagged. Package scanner all the same,
// not scanner_test: walkRoot and errRootUnreadable are unexported, and see
// walk_internal_test.go's header for the rest of that reasoning and for the
// helpers this file borrows.
//
// Why this is worth its own file rather than a row in walk_internal_test.go's
// failure table. The walk checks what an entry *is* from the dirent, never
// following a link it finds inside the root — but nothing it finds inside the
// root is the root. os.Open follows symbolic links, so the one directory the
// walk opens by name rather than by discovery was, for exactly as long as it
// took to notice, whatever the link pointed at. A library root is
// operator-configured and not attacker-chosen, but the share it points at is
// writable by every device on the mount, and replacing the root's own directory
// with a link to a private share — or to "/" — costs whoever can already write
// there nothing at all. What they would get back is a server that indexes the
// target and then range-serves it to anyone the household has paired.
//
// Scenario:
//  15. a library root that is a symbolic link is refused rather than followed —
//     checks: the error against errRootUnreadable, every field of the returned
//     walkResult, the number of log records and the message the one of them
//     carries, and that neither the link, its target, nor the name of the file
//     behind it is rendered anywhere in the log
//
// Out of scope:
//   - A symbolic link found *inside* a root, which is reported as
//     ReasonNotRegularFile rather than refused, and which
//     substitution_unix_test.go covers both as a file that was always a link and
//     as one that became a link mid-scan.
//   - A link pointing at "/" specifically. It takes the same branch as any other
//     link and reaches it before anything is opened, and a test that walked the
//     whole machine if the guard ever regressed would be a worse way to find
//     that out than the one below.
package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWalkRefusesASymbolicLinkAsARoot covers the guard on the one directory the
// walk opens by name. See scenario 15 in walk_internal_test.go's file header.
//
// Not parallel, for the reason nothing in walk_internal_test.go is.
func TestWalkRefusesASymbolicLinkAsARoot(t *testing.T) {
	// Attributes checked: errors.Is(err, errRootUnreadable), every field of the
	// returned walkResult, the number of log records and their Message, Level
	// and library, and that no record renders the link, its target or the file
	// behind it.

	// A real, playable film in a directory nobody configured — the thing that
	// must never be indexed. Named so that the assertion on the log can look for
	// it by name as well as by path: a walk that followed the link would have
	// this file in walkResult.files, and a scan behind it would put "Geheim" on
	// the household's shelf and serve it to every paired device.
	const secret = "Geheim.mp4"
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, secret), []byte("0123456789ab"), 0o644); err != nil {
		t.Fatalf("writing the file behind the link: %v", err)
	}

	root := filepath.Join(t.TempDir(), "Filme")
	if err := os.Symlink(target, root); err != nil {
		t.Fatalf("staging the symbolic link where the library root should be: %v", err)
	}

	s, lib, written := walkFixture(t, root)
	result, err := s.walkRoot(t.Context(), lib)

	// Refused the same way an unreadable directory is, and deliberately so: both
	// mean the walk cannot say what is under this root, and the caller's
	// response to either has to be to leave the root's rows exactly as they
	// were. A distinct error would be a distinct branch for scanRoot to get
	// right, for no gain the household could name.
	if !errors.Is(err, errRootUnreadable) {
		t.Fatalf("walkRoot() over a symlinked root = %v, want an error matching errRootUnreadable "+
			"— os.Open follows a link, so without a check of its own the walk would open, index "+
			"and later serve whatever the link points at", err)
	}
	checkNothingWalked(t, result, "nothing behind a link standing where the root should be is "+
		"opened, walked or indexed, so there is nothing to return")

	records := budgetLog(t, written)
	if len(records) != 1 {
		t.Fatalf("the walk wrote %d log records, want exactly 1 naming why it gave up", len(records))
	}
	if want := "a library root could not be read"; records[0].Message != want {
		t.Errorf("the walk logged %q, want %q — this is the root's own guard rather than a "+
			"directory below it failing, and the two are worth telling apart",
			records[0].Message, want)
	}
	if records[0].Level != "WARN" {
		t.Errorf("the refusal was logged at %q, want WARN — a root that cannot be trusted is not "+
			"ordinary progress", records[0].Level)
	}
	if records[0].Library != lib.Name {
		t.Errorf("the refusal names the library %q, want %q", records[0].Library, lib.Name)
	}

	// The same rule every other record in this package is held to, and it has
	// one more thing to catch here: a log that rendered the link's target would
	// disclose the very path the household was not supposed to be able to reach.
	for _, hidden := range []string{root, target, secret} {
		if strings.Contains(records[0].Raw, hidden) {
			t.Errorf("the log record %q renders %q — the configured library name is what "+
				"identifies a root, and where a link pointed is not the server's to publish",
				records[0].Raw, hidden)
		}
	}
}
