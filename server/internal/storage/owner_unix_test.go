//go:build unix

// Tests for the owner check refusePlantedIndex makes on the index and the three
// names SQLite uses beside it (#706): an ordinary file at one of them owned by a
// uid that is neither this process's nor root's is refused with
// ErrIndexForeignOwner, by cachefile.ForeignOwner's rule.
//
// Placement note: package storage, for snapshot_unix_test.go's reason — the
// subject is unexported, and a file owned by a third uid is exactly what a test
// process cannot create. The only way to put that row in front of the check at
// all is to hand it the snapshot entry an lstat of one would have returned, so
// the entries are synthetic: an indexPathStat whose info is ownerStubInfo,
// carrying a chosen mode and a chosen Sys() value. Scenario 259 is the one
// exception, a real file chowned away, and so runs only as root.
//
// Build-tagged for linked_unix_test.go's reasons: the owner is read out of
// syscall.Stat_t, which is unix's. Reuses otherUID, stageDataDir and
// stageIndexFile from tighten_unix_test.go.
//
// The numbering continues the package's one sequence, after scenario 252.
//
// Scenarios:
//  253. ordinary files owned by this process at all four names are let through
//     — checks: refusePlantedIndex's error is nil
//  254. ordinary files owned by root at all four names are let through —
//     checks: refusePlantedIndex's error is nil, root being exempt as in
//     cachefile.ForeignOwner
//  255. an ordinary file owned by a third uid at index.db, -wal, -shm or
//     -journal, the other three absent, is refused — checks, one row per name:
//     the error against ErrIndexForeignOwner, that its message names that
//     entry's own path as ": <path> —", the owner as "uid <owner>", and the
//     remedy as "chown <euid>"
//  256. an owner that cannot be read fails closed — checks, for a nil Sys(), a
//     nil *syscall.Stat_t and a Sys() of another type: the error against
//     ErrIndexForeignOwner and the path its message names. Not the "uid" or
//     "chown" text: with no Stat_t there is no owner to report, so the uid the
//     message carries is a placeholder and asserting it would pin a meaningless
//     number
//  257. a link or a named pipe owned by a third uid keeps its own sentinel —
//     checks: the error against ErrIndexSymlink or ErrIndexNotRegular, and that
//     it is not ErrIndexForeignOwner
//  258. absent entries ahead of a foreign one are skipped rather than ending
//     the check — checks: a third-uid -journal behind three absent names is
//     refused with ErrIndexForeignOwner, its message naming -journal
//  259. Open refuses a real index.db chowned to another uid (root only) —
//     checks: the error against ErrIndexForeignOwner, that no handle came back,
//     and that the message names index.db as ": <path> —" and "uid 65534"
//  260. an index.db this process owns does not mask a third-uid companion —
//     checks: an owned index.db beside a third-uid -shm is refused with
//     ErrIndexForeignOwner, its message naming -shm, the third uid and
//     "chown <euid>"
//  261. of two third-uid entries the first in indexPaths order is the one
//     reported — checks: third-uid -wal and -journal are refused with
//     ErrIndexForeignOwner, its message naming -wal and not -journal
//  262. refuseForeignIndexFile's remedy pastes safely into a shell — checks,
//     for a path holding a single quote: the error against
//     ErrIndexForeignOwner, and that the message carries "chown <euid> "
//     followed by shellQuote(path) as one command
//
// Coverage: happy path 253 and 254; boundary 258 (absent entries first), 260
// (owned and foreign mixed) and 261 (two foreign); failure modes 255, 256, 257
// and 259; the message text an operator acts on 255, 260 and 262. Side effects:
// none, refusePlantedIndex and refuseForeignIndexFile only build an error, and
// Open's handle is scenario 259's.
//
// Out of scope:
//   - A third-uid file at these names staged through Open on a non-root
//     runner: an unprivileged process cannot chown a file away, which is why
//     scenarios 253 to 258, 260 and 261 are synthetic and scenario 259 skips
//     there.
//   - The post-reader re-check in Open, which calls the same refusePlantedIndex
//     over a fresh snapshot; it gains the owner check by construction, and
//     staging a chown between the two is staging the test's own timing.
//   - warnLinkedIndex, which reads only ordinary files the refusal let through
//     and is unchanged by this check.
package storage

import (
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

// ownerStubInfo is an fs.FileInfo whose mode and Sys() value a scenario
// chooses, standing in for an lstat of a file the test process could not
// create.
type ownerStubInfo struct {
	// mode is what Mode() reports: the file type the refusal's first two
	// branches read.
	mode fs.FileMode
	// sys is what Sys() reports: where the owner check reads the uid from.
	sys any
}

// Name returns a fixed base name; the refusal reads the entry's path instead.
func (s ownerStubInfo) Name() string { return "stub" }

// Size returns zero; nothing in the refusal reads it.
func (s ownerStubInfo) Size() int64 { return 0 }

// Mode returns the chosen mode.
func (s ownerStubInfo) Mode() fs.FileMode { return s.mode }

// ModTime returns the zero time; nothing in the refusal reads it.
func (s ownerStubInfo) ModTime() time.Time { return time.Time{} }

// IsDir reports whether the chosen mode is a directory's.
func (s ownerStubInfo) IsDir() bool { return s.mode.IsDir() }

// Sys returns the chosen value.
func (s ownerStubInfo) Sys() any { return s.sys }

// ownedRegular returns an ordinary 0600 file's info owned by uid.
func ownedRegular(uid uint32) *ownerStubInfo {
	return &ownerStubInfo{mode: 0o600, sys: &syscall.Stat_t{Uid: uid}}
}

// ownerSnapshot builds a snapshot over indexPaths(path), one entry per name in
// that order: entries[i] is the info for the i-th name, and a nil entry is
// absent, carrying the fs.ErrNotExist an lstat of a missing name returns.
func ownerSnapshot(path string, entries [4]*ownerStubInfo) []indexPathStat {
	names := indexPaths(path)
	snap := make([]indexPathStat, 0, len(names))
	for i, p := range names {
		if entries[i] == nil {
			snap = append(snap, indexPathStat{
				path: p,
				err:  &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist},
			})
			continue
		}
		snap = append(snap, indexPathStat{path: p, info: *entries[i]})
	}
	return snap
}

// TestRefusePlantedIndexOwner covers the owner check over synthetic snapshot
// entries. See scenarios 253 to 258, 260 and 261 in the file header.
func TestRefusePlantedIndexOwner(t *testing.T) {
	t.Parallel()

	euid := uint32(os.Geteuid())
	third := otherUID(euid)
	// Never read from disk: every entry is synthetic.
	path := filepath.Join("/", "data", "index.db")
	names := indexPaths(path)

	tests := []struct {
		// name is the subtest title, read as the scenario it checks.
		name string
		// entries is the info at each of indexPaths' names; nil is absent.
		entries [4]*ownerStubInfo
		// wantErr is the sentinel refusePlantedIndex must answer with; nil means
		// no error.
		wantErr error
		// notErr is a sentinel the answer must not match, or nil for none.
		notErr error
		// wantPathIndex is the position in indexPaths of the entry the message
		// must name, read only when wantErr is non-nil.
		wantPathIndex int
		// afterPath is the text the message must carry right after the path; empty
		// means " —". ErrIndexNotRegular's message puts the mode there instead.
		afterPath string
		// notPathIndex is the position in indexPaths of an entry the message must
		// not name, or 0 for none: index.db's own path is a prefix of every other
		// name, so it could never be asserted absent anyway.
		notPathIndex int
		// wantOwnerText says whether the message must name the third uid as the
		// owner and "chown <euid>" as the remedy.
		wantOwnerText bool
	}{
		{
			name: "files owned by this process at all four names are let through",
			entries: [4]*ownerStubInfo{
				ownedRegular(euid), ownedRegular(euid), ownedRegular(euid), ownedRegular(euid),
			},
			wantErr: nil,
		},
		{
			name: "files owned by root at all four names are let through",
			entries: [4]*ownerStubInfo{
				ownedRegular(0), ownedRegular(0), ownedRegular(0), ownedRegular(0),
			},
			wantErr: nil,
		},
		{
			name:          "an index.db owned by a third uid is refused",
			entries:       [4]*ownerStubInfo{ownedRegular(third), nil, nil, nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 0,
			wantOwnerText: true,
		},
		{
			name:          "an index.db-wal owned by a third uid is refused",
			entries:       [4]*ownerStubInfo{nil, ownedRegular(third), nil, nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 1,
			wantOwnerText: true,
		},
		{
			name:          "an index.db-shm owned by a third uid is refused",
			entries:       [4]*ownerStubInfo{nil, nil, ownedRegular(third), nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 2,
			wantOwnerText: true,
		},
		{
			name:          "an index.db-journal owned by a third uid is refused",
			entries:       [4]*ownerStubInfo{nil, nil, nil, ownedRegular(third)},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 3,
			wantOwnerText: true,
		},
		{
			name:          "a nil Sys value fails closed",
			entries:       [4]*ownerStubInfo{{mode: 0o600, sys: nil}, nil, nil, nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 0,
		},
		{
			name:          "a nil Stat_t pointer fails closed",
			entries:       [4]*ownerStubInfo{{mode: 0o600, sys: (*syscall.Stat_t)(nil)}, nil, nil, nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 0,
		},
		{
			name:          "a Sys value that is not a Stat_t fails closed",
			entries:       [4]*ownerStubInfo{{mode: 0o600, sys: "not a stat"}, nil, nil, nil},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 0,
		},
		{
			name: "a link owned by a third uid is still refused as a link",
			entries: [4]*ownerStubInfo{
				{mode: fs.ModeSymlink | 0o777, sys: &syscall.Stat_t{Uid: third}}, nil, nil, nil,
			},
			wantErr:       ErrIndexSymlink,
			notErr:        ErrIndexForeignOwner,
			wantPathIndex: 0,
		},
		{
			name: "a named pipe owned by a third uid is still refused as not regular",
			entries: [4]*ownerStubInfo{
				nil, {mode: fs.ModeNamedPipe | 0o666, sys: &syscall.Stat_t{Uid: third}}, nil, nil,
			},
			wantErr:       ErrIndexNotRegular,
			notErr:        ErrIndexForeignOwner,
			wantPathIndex: 1,
			afterPath:     " is ",
		},
		{
			name: "absent names ahead of a foreign -journal are skipped and -journal is refused",
			entries: [4]*ownerStubInfo{
				nil, nil, nil, {mode: 0o644, sys: &syscall.Stat_t{Uid: third}},
			},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 3,
		},
		{
			name: "an index.db this process owns does not mask a third-uid -shm",
			entries: [4]*ownerStubInfo{
				ownedRegular(euid), nil, ownedRegular(third), nil,
			},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 2,
			wantOwnerText: true,
		},
		{
			name: "of a third-uid -wal and -journal the first in indexPaths order is reported",
			entries: [4]*ownerStubInfo{
				nil, ownedRegular(third), nil, ownedRegular(third),
			},
			wantErr:       ErrIndexForeignOwner,
			wantPathIndex: 1,
			notPathIndex:  3,
			wantOwnerText: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the error against wantErr and notErr and, when
			// refused, the path its message names and, on third-uid rows, the
			// owner uid and the chown remedy it carries.
			t.Parallel()

			err := refusePlantedIndex(ownerSnapshot(path, tt.entries))

			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("refusePlantedIndex() = %v, want nil (euid %d): this process and root "+
						"are the two owners cachefile.ForeignOwner lets through", err, euid)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("refusePlantedIndex() = %v, want %v (euid %d, third uid %d)",
					err, tt.wantErr, euid, third)
			}
			if tt.notErr != nil && errors.Is(err, tt.notErr) {
				t.Errorf("refusePlantedIndex() = %v, want it not to be %v: the file type is the "+
					"diagnosis and is checked before the owner", err, tt.notErr)
			}
			// fmt.Sprint rather than err.Error(), so that a nil error reports above
			// rather than panicking here. ": <path> —" so that a message naming a
			// longer name such as index.db-wal does not pass for index.db.
			msg := fmt.Sprint(err)
			afterPath := tt.afterPath
			if afterPath == "" {
				afterPath = " —"
			}
			if want := ": " + names[tt.wantPathIndex] + afterPath; !strings.Contains(msg, want) {
				t.Errorf("refusePlantedIndex() = %v, want the message to contain %q, naming the "+
					"entry that was refused", err, want)
			}
			if tt.notPathIndex != 0 && strings.Contains(msg, names[tt.notPathIndex]) {
				t.Errorf("refusePlantedIndex() = %v, want the message not to name %s: the walk "+
					"stops at the first refusal in indexPaths order", err, names[tt.notPathIndex])
			}
			if !tt.wantOwnerText {
				return
			}
			if want := fmt.Sprintf("uid %d", third); !strings.Contains(msg, want) {
				t.Errorf("refusePlantedIndex() = %v, want the message to contain %q, naming whose "+
					"file it is", err, want)
			}
			if want := fmt.Sprintf("chown %d", euid); !strings.Contains(msg, want) {
				t.Errorf("refusePlantedIndex() = %v, want the message to contain %q, the remedy "+
					"naming this server's uid", err, want)
			}
		})
	}
}

// TestOpenRefusesForeignOwnedIndex covers Open refusing a real index.db that
// belongs to another uid. See scenario 259 in the file header.
//
// Root only: chowning a file to another uid is what an unprivileged process
// cannot do, which is the reason scenarios 253 to 258, 260 and 261 are
// synthetic.
func TestOpenRefusesForeignOwnedIndex(t *testing.T) {
	// Attributes checked: the error against ErrIndexForeignOwner, that no handle
	// came back with it, and the path and owner uid its message names.
	if os.Geteuid() != 0 {
		t.Skip("needs root to chown the staged index.db to another uid")
	}
	t.Parallel()

	// 65534, the overflow uid "nobody": never root's, and never this process's,
	// which is root's here.
	const foreign = 65534
	dir := stageDataDir(t, 0o700)
	path := filepath.Join(dir, "index.db")
	stageIndexFile(t, path, 0o600)
	if err := os.Lchown(path, foreign, -1); err != nil {
		t.Fatalf("chowning %s to uid %d: %v", path, foreign, err)
	}

	db, err := Open(t.Context(), Options{Path: path, Logger: slog.New(slog.DiscardHandler)})

	if !errors.Is(err, ErrIndexForeignOwner) {
		t.Errorf("Open() = %v, want ErrIndexForeignOwner: an index another uid owns can be "+
			"rewritten by that uid behind this server's back", err)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}
	msg := fmt.Sprint(err)
	if want := ": " + path + " —"; !strings.Contains(msg, want) {
		t.Errorf("Open() = %v, want the message to contain %q", err, want)
	}
	if want := fmt.Sprintf("uid %d", foreign); !strings.Contains(msg, want) {
		t.Errorf("Open() = %v, want the message to contain %q", err, want)
	}
}

// TestRefuseForeignIndexFileQuotesChownTarget covers the remedy the refusal
// prints for a path a shell would misread unquoted. See scenario 262 in the
// file header.
func TestRefuseForeignIndexFileQuotesChownTarget(t *testing.T) {
	// Attributes checked: the error against ErrIndexForeignOwner, and that its
	// message carries "chown <euid> " and the shell-quoted path as one command.
	t.Parallel()

	euid := os.Geteuid()
	// Never read from disk: refuseForeignIndexFile only formats the path. The
	// single quote is the one byte shellQuote has to close and reopen around.
	path := filepath.Join("/", "data", "it's", "index.db")
	// Pinned literally as well, so that this test fails if shellQuote itself
	// stops producing a shell-safe word rather than agreeing with it whatever
	// it returns.
	if got, want := shellQuote(path), `'/data/it'\''s/index.db'`; got != want {
		t.Fatalf("shellQuote(%s) = %s, want %s", path, got, want)
	}

	err := refuseForeignIndexFile(path, otherUID(uint32(euid)))

	if !errors.Is(err, ErrIndexForeignOwner) {
		t.Errorf("refuseForeignIndexFile() = %v, want ErrIndexForeignOwner", err)
	}
	// The euid and the quoted path as one command, not merely somewhere in the
	// message: the sentence naming the file carries the path bare, so a check
	// for the path alone would pass on that occurrence and never reach the
	// command.
	if want := fmt.Sprintf("chown %d %s", euid, shellQuote(path)); !strings.Contains(fmt.Sprint(err), want) {
		t.Errorf("refuseForeignIndexFile() = %v, want the message to contain %q: this is a string "+
			"meant to be pasted into a shell, and unquoted the single quote opens a string that "+
			"swallows the rest of the line", err, want)
	}
}
