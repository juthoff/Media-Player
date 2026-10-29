// Tests for sweepThumbnails' refusals and for the one entry shape removeLitter
// declines to unlink.
//
// Package scanner, not scanner_test, and unlike sweep_test.go — which drives the
// exported litter pass the way cmd/mediaserver does — every scenario here is
// about a branch the sweep takes and reports to nobody. sweepThumbnails returns
// nothing on purpose: a cache it could not read breaks nothing, so there is no
// value for an end-to-end scenario to assert on, only the directory afterwards.
// Reaching those branches means handing the pass an index that will not answer
// and a cache directory that is not one, neither of which a Scanner built
// through New can be made to hold.
//
// The index is real — SQLite is embedded, so a closed *storage.DB is the genuine
// failure rather than a stub of one — and the cache is a real directory of real
// files, because what the sweep decides on is entry names and entry types.
//
// Scenarios:
//  1. an index that will not say which frames are in use sweeps nothing —
//     checks: that the staged orphan is still in the cache afterwards
//  2. a cache directory that is not a directory is left alone — checks: that
//     the file standing in its place is unchanged, and is still a regular file
//  3. an entry that is not a regular file is never unlinked — checks: which of
//     an orphaned frame, a directory named exactly like one, a half-written
//     frame and a directory named exactly like one survive the sweep
//
// Out of scope:
//   - sweepThumbnails' ctx.Err() break, the mid-sweep cancellation inside its
//     unlink loop. It needs a cancellation landing after the referenced-set
//     read and before the loop's first regular entry: an already-cancelled
//     context fails the ReferencedIDs read instead and returns before the
//     cache is ever listed, and there is no seam between the two to release a
//     gate at. A wall-clock race would make the scenario flaky rather than
//     reliable.
//   - Which frames are orphaned, which is the index's question and is driven end
//     to end in thumbnail_test.go.
package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// The four shapes a cache directory can hold, spelled with the identifier width
// library.ImageID produces so the sweep's own prefix-and-suffix test recognises
// them. Only the two regular files are the sweep's to take.
const (
	orphanFrame     = library.PrefixImage + "_bbbbbbbbbbbbbbbbbbbbbbbbbb.jpg"
	frameShapedDir  = library.PrefixImage + "_cccccccccccccccccccccccccc.jpg"
	orphanLitter    = library.PrefixImage + "_dddddddddddddddddddddddddd.jpg.4021"
	litterShapedDir = library.PrefixImage + "_eeeeeeeeeeeeeeeeeeeeeeeeee.jpg.7788"
)

// liveIndex opens a real, migrated index and closes it when the test ends.
func liveIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: discardingLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db
}

// sweeper builds a Scanner that has nothing but a cache directory and an index.
//
// No thumbnailer: this deployment generates no frames, so nothing the sweep
// spares can have come from this run, and the fate of every entry below is
// decided by the referenced set and the entry's own type alone.
func sweeper(t *testing.T, db *storage.DB, cacheDir string) *Scanner {
	t.Helper()

	// imageIDKey as New would insist, so a scenario that grows into deriving
	// an id meets a valid key rather than a refusal.
	return &Scanner{db: db, thumbnailDir: cacheDir, logger: discardingLogger(), imageIDKey: testImageIDKey}
}

func TestSweepThumbnailsKeepsEverythingWhenTheIndexWillNotAnswer(t *testing.T) {
	// Attributes checked: whether the staged orphan is still in the cache.
	//
	// The read comes first precisely so that a failure here deletes nothing: an
	// index that would not answer presents as an empty referenced set, and an
	// empty referenced set is every frame in the cache.
	t.Parallel()

	cacheDir := t.TempDir()
	writeCacheEntry(t, cacheDir, orphanFrame)

	sweeper(t, closedIndex(t), cacheDir).sweepThumbnails(t.Context(), nil)

	if got := cacheEntries(t, cacheDir); !slices.Equal(got, []string{orphanFrame}) {
		t.Errorf("the cache holds %v, want the frame it held before — an index that will not say "+
			"which frames are in use must not be read as saying none of them are", got)
	}
}

func TestSweepThumbnailsLeavesACacheDirectoryThatIsNotOne(t *testing.T) {
	// Attributes checked: that the path is still there, and still a regular
	// file.
	t.Parallel()

	// A regular file where the cache directory should be. os.ReadDir refuses it
	// with something other than the "not there yet" a deployment with no ffmpeg
	// legitimately has, so this is the arm that says so in the log rather than
	// the one that says nothing.
	notADir := filepath.Join(t.TempDir(), "thumbnails")
	if err := os.WriteFile(notADir, []byte("cache\n"), 0o640); err != nil {
		t.Fatalf("staging the file standing where the cache would be: %v", err)
	}

	sweeper(t, liveIndex(t), notADir).sweepThumbnails(t.Context(), nil)

	info, err := os.Lstat(notADir)
	if err != nil {
		t.Fatalf("the file standing where the cache would be is gone: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("the path is now %s, want the regular file it was: a cache the sweep cannot read "+
			"is not a cache for it to rebuild", info.Mode())
	}
}

func TestSweepThumbnailsUnlinksOnlyRegularFiles(t *testing.T) {
	// Attributes checked: which of the four staged entries survive.
	//
	// The two directories are named exactly as a finished frame and a
	// half-written one, so nothing but the type check tells them apart from the
	// two files beside them. Neither is this package's to remove: the sweep's
	// licence is over the cache it wrote, not over everything that shares the
	// directory holding it.
	t.Parallel()

	cacheDir := t.TempDir()
	writeCacheEntry(t, cacheDir, orphanFrame)
	writeCacheEntry(t, cacheDir, orphanLitter)
	for _, name := range []string{frameShapedDir, litterShapedDir} {
		if err := os.Mkdir(filepath.Join(cacheDir, name), 0o750); err != nil {
			t.Fatalf("staging the directory named %q: %v", name, err)
		}
	}

	// An empty index, so no identifier is referenced and nothing was produced
	// this run: every one of the four is an orphan by the sweep's own rule, and
	// only their types decide what happens next.
	sweeper(t, liveIndex(t), cacheDir).sweepThumbnails(t.Context(), nil)

	want := []string{frameShapedDir, litterShapedDir}
	if got := cacheEntries(t, cacheDir); !slices.Equal(got, want) {
		t.Errorf("the cache holds %v, want %v — the two regular orphans go and the two "+
			"directories stay, whatever they are called", got, want)
	}
}

// writeCacheEntry puts an empty file at name inside dir.
//
// Empty because nothing here reads a byte: every decision the sweep makes is
// about the name and the type.
func writeCacheEntry(t *testing.T, dir, name string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o640); err != nil {
		t.Fatalf("staging %s: %v", name, err)
	}
}

// cacheEntries lists a cache directory, sorted, so two listings compare.
func cacheEntries(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}
