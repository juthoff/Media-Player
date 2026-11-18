//go:build unix

// Tests for the one lstat pass Open's startup checks share: statIndexPaths,
// which takes it, and refusePlantedIndex and warnLinkedIndex, which read it
// rather than the disk (#798).
//
// Placement note: package storage, for tighten_unix_test.go's reason — every
// subject is unexported, and the property under test is which answer a check
// reads, which Open cannot show from outside: from there a snapshot and a
// second lstat taken a microsecond apart are indistinguishable. Calling the
// checks with a snapshot and then changing the disk underneath it is the only
// way to tell the two apart.
//
// Build-tagged for linked_unix_test.go's reasons: a symbolic link is what
// scenarios 250 and 251 stage, and the link count scenario 252 reads is
// syscall.Stat_t's. Reuses stageIndexFile from tighten_unix_test.go and
// recordingHandler with attrString from seal_unix_test.go. linked_unix_test.go's
// hardLinkWarningText and hardLinkFromElsewhere are package storage_test's and
// out of reach here, so the warning is told apart by its level and attributes
// rather than its text.
//
// The numbering continues the package's one sequence, after scenario 249.
//
// Scenarios:
//  250. one snapshot entry per index name, in indexPaths order, not following
//     links — checks: the number of entries, each entry's path against
//     indexPaths, and for a regular index.db that info is non-nil and err nil,
//     for a symbolic link at -wal that info.Mode() carries fs.ModeSymlink, and for
//     the absent -shm and -journal that err is fs.ErrNotExist
//  251. refusePlantedIndex rules on the snapshot it is given, not on the disk —
//     checks: (a) a snapshot of a clean directory answers nil even after a link
//     is planted at -wal, while a fresh snapshot of the same directory is
//     refused with ErrIndexSymlink; (b) a snapshot taken with the link at -wal
//     answers ErrIndexSymlink naming the -wal path, as ": <path> —", even after
//     the link is removed, while a fresh snapshot answers nil
//  252. warnLinkedIndex reads the link count the snapshot recorded — checks:
//     (a) a snapshot taken while index.db had a second hard link still yields
//     exactly one WARN record, with path=index.db and links=2, after the second
//     link is removed; (b) a snapshot taken before a second link was added
//     yields no WARN record
//
// Out of scope:
//   - Open's own wiring of the snapshots: existingIndexPaths reads one taken
//     before os.MkdirAll, refusePlantedIndex and warnLinkedIndex share a second
//     taken after tightenDataDir, and the post-reader re-check takes a third.
//     From outside the package a shared snapshot and separate lstats answer the
//     same on any disk a test can hold still, and staging a change between them
//     would be staging the test's own timing — the window refusePlantedIndex
//     documents.
//   - existingIndexPaths' rule over a snapshot: TestExistingIndexPaths in
//     tighten_unix_test.go (scenario 240) already pins it, and now reaches it
//     through statIndexPaths.
//   - An lstat that fails for a reason other than absence, as a snapshot
//     entry: scenario 240's unsearchable-parent row and scenario 19 cover what
//     the checks do with it.
package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStatIndexPaths covers the snapshot itself. See scenario 250 in the file
// header.
func TestStatIndexPaths(t *testing.T) {
	t.Parallel()

	// One staging serves every row: the rows are the four entries of a single
	// snapshot, so each is judged in the same call that produced its neighbours.
	path := filepath.Join(t.TempDir(), "index.db")
	stageIndexFile(t, path, 0o600)
	// Dangling, so that a snapshot which followed the link would report the
	// -wal entry as absent rather than as a link, and fail here visibly.
	if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), path+"-wal"); err != nil {
		t.Fatalf("planting a symbolic link at %s-wal: %v", path, err)
	}

	snap := statIndexPaths(path)

	names := indexPaths(path)
	if len(snap) != len(names) {
		t.Fatalf("statIndexPaths(%s) has %d entries, want %d, one per name in indexPaths: %v",
			path, len(snap), len(names), snap)
	}

	tests := []struct {
		// name is the subtest title, read as the scenario it checks.
		name string
		// index is the entry's position, which must be the name's position in
		// indexPaths.
		index int
		// kind is what the entry must report: "regular", "symlink" or "absent".
		kind string
	}{
		{name: "the index itself is a regular file with no error", index: 0, kind: "regular"},
		{name: "the -wal link is reported as a link rather than followed", index: 1, kind: "symlink"},
		{name: "the absent -shm carries ErrNotExist", index: 2, kind: "absent"},
		{name: "the absent -journal carries ErrNotExist", index: 3, kind: "absent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the entry's path, and its info and err as kind
			// requires.
			t.Parallel()

			entry := snap[tt.index]
			if entry.path != names[tt.index] {
				t.Errorf("entry %d has path %s, want %s: the snapshot is in indexPaths order, which "+
					"is the order the refusal reports in", tt.index, entry.path, names[tt.index])
			}

			switch tt.kind {
			case "regular":
				if entry.err != nil || entry.info == nil || !entry.info.Mode().IsRegular() {
					t.Errorf("entry %d = {info: %v, err: %v}, want a regular file's info and no error",
						tt.index, entry.info, entry.err)
				}
			case "symlink":
				if entry.err != nil || entry.info == nil || entry.info.Mode()&fs.ModeSymlink == 0 {
					t.Errorf("entry %d = {info: %v, err: %v}, want a symbolic link's info and no error: "+
						"an lstat, so a planted link is seen as one rather than as its target",
						tt.index, entry.info, entry.err)
				}
			case "absent":
				if !errors.Is(entry.err, fs.ErrNotExist) {
					t.Errorf("entry %d has err %v, want fs.ErrNotExist: absence is the ordinary case "+
						"and every check skips it by that error", tt.index, entry.err)
				}
			default:
				t.Fatalf("unknown kind %q in the table", tt.kind)
			}
		})
	}
}

// TestRefusePlantedIndexReadsTheSnapshot covers the refusal ruling on the
// snapshot it is handed. See scenario 251 in the file header.
func TestRefusePlantedIndexReadsTheSnapshot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest title, read as the scenario it checks.
		name string
		// linkAtSnapshot says whether -wal is a symbolic link when the snapshot is
		// taken. The row then flips it: a link is removed, an absent name gets one.
		linkAtSnapshot bool
		// wantSnapErr is what refusePlantedIndex must answer over the snapshot
		// taken before the flip; nil means no error.
		wantSnapErr error
		// wantFreshErr is what it must answer over a fresh snapshot taken after the
		// flip. It proves the flip is real, without which the row above would also
		// pass for a change the refusal could never have seen.
		wantFreshErr error
	}{
		{
			name:           "a link planted after the snapshot is not seen",
			linkAtSnapshot: false,
			wantSnapErr:    nil,
			wantFreshErr:   ErrIndexSymlink,
		},
		{
			name:           "a link removed after the snapshot is still refused",
			linkAtSnapshot: true,
			wantSnapErr:    ErrIndexSymlink,
			wantFreshErr:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: refusePlantedIndex's error over the old snapshot
			// against wantSnapErr, the path its message names when it refuses, and
			// its error over a fresh snapshot against wantFreshErr.
			t.Parallel()

			path := filepath.Join(t.TempDir(), "index.db")
			wal := path + "-wal"
			target := filepath.Join(t.TempDir(), "elsewhere")
			if tt.linkAtSnapshot {
				if err := os.Symlink(target, wal); err != nil {
					t.Fatalf("planting a symbolic link at %s: %v", wal, err)
				}
			}
			snap := statIndexPaths(path)
			if tt.linkAtSnapshot {
				if err := os.Remove(wal); err != nil {
					t.Fatalf("removing the link at %s: %v", wal, err)
				}
			} else {
				if err := os.Symlink(target, wal); err != nil {
					t.Fatalf("planting a symbolic link at %s: %v", wal, err)
				}
			}

			err := refusePlantedIndex(snap)

			if !errors.Is(err, tt.wantSnapErr) {
				t.Errorf("refusePlantedIndex(snapshot) = %v, want %v: the check rules on the snapshot "+
					"it is given, whatever the disk says now", err, tt.wantSnapErr)
			}
			if tt.wantSnapErr != nil {
				// The path as the refusal formats it, ": <path> —", so that a message
				// naming some longer name such as index.db-wal2 does not pass.
				// fmt.Sprint rather than err.Error(), so that a nil error reports above
				// rather than panicking here.
				if want := ": " + wal + " —"; !strings.Contains(fmt.Sprint(err), want) {
					t.Errorf("refusePlantedIndex() = %v, want the message to contain %q, naming the "+
						"entry that was a link", err, want)
				}
			}
			if err := refusePlantedIndex(statIndexPaths(path)); !errors.Is(err, tt.wantFreshErr) {
				t.Errorf("refusePlantedIndex(fresh snapshot) = %v, want %v", err, tt.wantFreshErr)
			}
		})
	}
}

// TestWarnLinkedIndexReadsTheSnapshot covers the hard-link warning reading the
// link count the snapshot recorded. See scenario 252 in the file header.
func TestWarnLinkedIndexReadsTheSnapshot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest title, read as the scenario it checks.
		name string
		// secondLinkAtSnapshot says whether index.db has a second hard link when
		// the snapshot is taken. The row then flips it: the second link is
		// removed, or one is added.
		secondLinkAtSnapshot bool
		// wantWarnings is the number of WARN records warnLinkedIndex must log.
		wantWarnings int
		// wantLinks is the links attribute the one WARN record must carry, when
		// wantWarnings is 1.
		wantLinks string
	}{
		{
			name:                 "a second link removed after the snapshot is still reported",
			secondLinkAtSnapshot: true,
			wantWarnings:         1,
			wantLinks:            "2",
		},
		{
			name:                 "a second link added after the snapshot is not reported",
			secondLinkAtSnapshot: false,
			wantWarnings:         0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the number of WARN records, and for the one record
			// its path and links attributes.
			t.Parallel()

			path := filepath.Join(t.TempDir(), "index.db")
			stageIndexFile(t, path, 0o600)
			other := filepath.Join(t.TempDir(), "elsewhere")
			if tt.secondLinkAtSnapshot {
				if err := os.Link(path, other); err != nil {
					t.Fatalf("hard-linking %s to %s: %v", other, path, err)
				}
			}
			snap := statIndexPaths(path)
			if tt.secondLinkAtSnapshot {
				if err := os.Remove(other); err != nil {
					t.Fatalf("removing the second link %s: %v", other, err)
				}
			} else {
				if err := os.Link(path, other); err != nil {
					t.Fatalf("hard-linking %s to %s: %v", other, path, err)
				}
			}
			handler := &recordingHandler{}

			warnLinkedIndex(t.Context(), slog.New(handler), snap)

			warnings := handler.atLevel(slog.LevelWarn)
			if len(warnings) != tt.wantWarnings {
				t.Fatalf("warnLinkedIndex() logged %d WARN records, want %d: the check reads the link "+
					"count the snapshot recorded rather than the disk", len(warnings), tt.wantWarnings)
			}
			if tt.wantWarnings == 0 {
				return
			}
			if got := attrString(warnings[0], "path"); got != path {
				t.Errorf("the warning's path = %q, want %q", got, path)
			}
			if got := attrString(warnings[0], "links"); got != tt.wantLinks {
				t.Errorf("the warning's links = %q, want %q: the count the snapshot recorded",
					got, tt.wantLinks)
			}
		})
	}
}
