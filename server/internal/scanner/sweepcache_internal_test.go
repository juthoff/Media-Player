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
//  4. a cache directory owned by neither this server nor root is not swept
//     (#708), for the thumbnail and the subtitle cache alike — checks: that an
//     unreferenced, well-named entry and a half-written one both survive, that
//     exactly one WARN record is logged, that its message says the cache was
//     not swept and names which cache, that its owner_uid attribute is the
//     injected uid, and that the cache directory's path appears nowhere in it
//  5. a cache directory this server owns is still swept, for both caches —
//     checks: that both staged entries are gone and that no WARN record is
//     logged. The guard row that keeps scenario 4's refusal from being
//     satisfied by a sweep that never runs at all
//  6. the boot-time litter sweep leaves a foreign-owned cache directory alone
//     and still clears one this server owns, for both temp globs (#708) —
//     checks: the count sweepLitter returns (0 foreign, 1 owned) and whether
//     the half-written entry is still in the directory afterwards
//  7. readOwnedCacheDir lists an owned directory and refuses a foreign one —
//     checks: the entry names in order (sorted by name), errors.Is
//     fs.ErrNotExist for a missing directory, a *foreignCacheDirError carrying
//     the injected uid whose Error() names that uid and not the path, no
//     entries returned with it, and a non-nil error that is not a
//     *foreignCacheDirError for a regular file standing at the path
//  8. an unlink after the listing lands in the directory that was checked, not
//     in whatever is renamed into place at its path (#769) — checks: that a
//     half-written entry in the directory a symlink swapped in at the path
//     points to survives removeLitter, and that the checked directory's copy,
//     now under another name, is gone
//
// A directory owned by a third uid cannot be staged by a test process, so
// scenarios 4 to 7 stand the owner predicate in — through Scanner.ownerCheckOverride
// or as sweepLitter's and readOwnedCacheDir's own parameter — rather than
// chowning anything; what cachefile.ForeignOwner itself answers for a real stat
// is internal/cachefile's owner_unix_test.go's subject.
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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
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

// The subtitle cache's counterparts of orphanFrame and orphanLitter, under the
// width library.SubtitleID produces.
const (
	orphanSubtitle       = library.PrefixSubtitle + "_bbbbbbbbbbbbbbbbbbbbbbbbbb.vtt"
	orphanSubtitleLitter = library.PrefixSubtitle + "_dddddddddddddddddddddddddd.vtt.4021"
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

// foreignTestUID is the owner scenario 4 says its cache directory has: neither
// root nor any euid a test runner plausibly has.
const foreignTestUID = 4242

// TestSweepCacheSkipsAForeignOwnedDirectory covers scenarios 4 and 5 of the
// file header: a cache directory owned by a third uid is neither listed for
// orphans nor cleared of litter (#708), and one this server owns still is.
func TestSweepCacheSkipsAForeignOwnedDirectory(t *testing.T) {
	t.Parallel()

	// cache is one of the two caches sweepCache serves, spelled as each sweep
	// recognises its entries.
	type cache struct {
		// noun is the word the sweep's log lines use for the cache.
		noun string
		// orphan is a finished entry no row references.
		orphan string
		// litter is a half-written entry writeAtomically would leave.
		litter string
		// sweep places dir on the Scanner as this cache and runs its sweep.
		sweep func(s *Scanner, ctx context.Context, dir string)
	}
	thumbnails := cache{
		noun:   "thumbnail",
		orphan: orphanFrame,
		litter: orphanLitter,
		sweep: func(s *Scanner, ctx context.Context, dir string) {
			s.thumbnailDir = dir
			s.sweepThumbnails(ctx, nil)
		},
	}
	subtitles := cache{
		noun:   "subtitle",
		orphan: orphanSubtitle,
		litter: orphanSubtitleLitter,
		sweep: func(s *Scanner, ctx context.Context, dir string) {
			s.subtitleDir = dir
			s.sweepSubtitles(ctx, nil)
		},
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// cache is the cache the row sweeps.
		cache cache
		// ownerUID and foreign are what the stood-in owner predicate answers.
		ownerUID uint32
		foreign  bool
		// why goes into every failure message.
		why string
	}{
		{
			name: "a foreign-owned thumbnail cache is not swept", cache: thumbnails,
			ownerUID: foreignTestUID, foreign: true,
			why: "#705 stopped writing into a directory a third uid owns; listing it for " +
				"orphans and unlinking from it acts on whatever that owner chose to put there",
		},
		{
			name: "a foreign-owned subtitle cache is not swept", cache: subtitles,
			ownerUID: foreignTestUID, foreign: true,
			why: "the subtitle cache is held to the thumbnail cache's owner rule (#705, #708)",
		},
		{
			name: "a thumbnail cache this server owns is still swept", cache: thumbnails,
			ownerUID: uint32(os.Geteuid()), foreign: false,
			why: "the guard row: the refusal must be about the owner, not a sweep that no longer runs",
		},
		{
			name: "a subtitle cache this server owns is still swept", cache: subtitles,
			ownerUID: uint32(os.Geteuid()), foreign: false,
			why: "the guard row for the subtitle cache",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: which staged entries survive, the WARN records
			// logged, and each one's message, owner_uid and raw text.
			t.Parallel()

			cacheDir := t.TempDir()
			writeCacheEntry(t, cacheDir, tc.cache.orphan)
			writeCacheEntry(t, cacheDir, tc.cache.litter)

			var logged bytes.Buffer
			s := sweeper(t, liveIndex(t), "")
			s.logger = slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
			s.ownerCheckOverride = func(any) (uint32, bool) { return tc.ownerUID, tc.foreign }

			tc.cache.sweep(s, t.Context(), cacheDir)

			got := cacheEntries(t, cacheDir)
			warns := warnRecords(t, &logged)
			if !tc.foreign {
				if len(got) != 0 {
					t.Errorf("the cache holds %v, want both unreferenced entries gone: %s", got, tc.why)
				}
				if len(warns) != 0 {
					t.Errorf("the sweep logged %d WARN records (%v), want none: %s", len(warns), warns, tc.why)
				}
				return
			}

			want := []string{tc.cache.orphan, tc.cache.litter}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("the cache holds %v, want %v untouched: %s", got, want, tc.why)
			}
			if len(warns) != 1 {
				t.Fatalf("the sweep logged %d WARN records (%v), want exactly one saying the %s cache "+
					"was not swept: %s", len(warns), warns, tc.cache.noun, tc.why)
			}
			warn := warns[0]
			msg, _ := warn.fields["msg"].(string)
			if !strings.Contains(msg, "not swept") || !strings.Contains(msg, tc.cache.noun) {
				t.Errorf("the WARN message is %q, want it to say the %s cache was not swept", msg, tc.cache.noun)
			}
			if uid, ok := warn.fields["owner_uid"].(float64); !ok || uid != float64(tc.ownerUID) {
				t.Errorf("the WARN record's owner_uid is %v, want %d", warn.fields["owner_uid"], tc.ownerUID)
			}
			if strings.Contains(warn.raw, cacheDir) {
				t.Errorf("the WARN record %s carries the cache directory's path %q, want it left out",
					warn.raw, cacheDir)
			}
		})
	}
}

// alwaysForeign is an owner predicate standing in for a cache directory a third
// uid owns: it answers foreignTestUID and foreign whatever it is asked about.
func alwaysForeign(any) (uint32, bool) { return foreignTestUID, true }

// alwaysOwned is an owner predicate standing in for a cache directory this
// process owns: it answers the euid and not foreign whatever it is asked about.
func alwaysOwned(any) (uint32, bool) { return uint32(os.Geteuid()), false }

// TestSweepLitterSkipsAForeignOwnedDirectory covers scenario 6 of the file
// header: the boot-time litter pass is held to the owner rule sweepCache is
// (#708), and a directory this server owns is still cleared.
func TestSweepLitterSkipsAForeignOwnedDirectory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// tempGlob is the cache's half-written pattern sweepLitter is handed.
		tempGlob string
		// litter is a half-written entry matching tempGlob.
		litter string
		// foreign is the owner predicate stood in for the directory.
		foreign ownerPredicate
		// wantRemoved is the count sweepLitter must return.
		wantRemoved int
		// why goes into every failure message.
		why string
	}{
		{
			name:     "a foreign-owned thumbnail cache keeps its litter",
			tempGlob: cachefile.Thumbnails.TempGlob(),
			litter:   orphanLitter, foreign: alwaysForeign, wantRemoved: 0,
			why: "unlinking from a directory a third uid owns acts on whatever that owner put there",
		},
		{
			name:     "a foreign-owned subtitle cache keeps its litter",
			tempGlob: cachefile.Subtitles.TempGlob(),
			litter:   orphanSubtitleLitter, foreign: alwaysForeign, wantRemoved: 0,
			why: "the subtitle cache's litter pass is held to the thumbnail cache's owner rule",
		},
		{
			name:     "a thumbnail cache this server owns is cleared of litter",
			tempGlob: cachefile.Thumbnails.TempGlob(),
			litter:   orphanLitter, foreign: alwaysOwned, wantRemoved: 1,
			why: "the guard row: the refusal must be about the owner, not a pass that no longer runs",
		},
		{
			name:     "a subtitle cache this server owns is cleared of litter",
			tempGlob: cachefile.Subtitles.TempGlob(),
			litter:   orphanSubtitleLitter, foreign: alwaysOwned, wantRemoved: 1,
			why: "the guard row for the subtitle cache",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the count sweepLitter returns, and whether the
			// half-written entry is still in the directory.
			t.Parallel()

			cacheDir := t.TempDir()
			writeCacheEntry(t, cacheDir, tc.litter)

			removed := sweepLitter(cacheDir, tc.tempGlob, tc.foreign)

			if removed != tc.wantRemoved {
				t.Errorf("sweepLitter = %d, want %d: %s", removed, tc.wantRemoved, tc.why)
			}
			want := []string{tc.litter}
			if tc.wantRemoved > 0 {
				want = []string{}
			}
			if got := cacheEntries(t, cacheDir); !slices.Equal(got, want) {
				t.Errorf("the cache holds %v afterwards, want %v: %s", got, want, tc.why)
			}
		})
	}
}

// TestReadOwnedCacheDir covers scenario 7 of the file header: the listing both
// sweeps share, and the refusal it hands sweepCache and sweepLitter.
func TestReadOwnedCacheDir(t *testing.T) {
	t.Parallel()

	t.Run("an owned directory is listed sorted by name", func(t *testing.T) {
		// Attributes checked: the error, and the entry names in order.
		t.Parallel()

		dir := t.TempDir()
		// Written out of order so a listing that dropped the sort could only
		// match by the filesystem's own luck.
		for _, name := range []string{"c", "a", "b"} {
			writeCacheEntry(t, dir, name)
		}

		root, entries, err := readOwnedCacheDir(dir, alwaysOwned)
		if err != nil {
			t.Fatalf("readOwnedCacheDir = %v, want nil for a directory this server owns", err)
		}
		defer root.Close()
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if want := []string{"a", "b", "c"}; !slices.Equal(names, want) {
			t.Errorf("readOwnedCacheDir listed %v, want %v — sorted by name, as os.ReadDir sorts", names, want)
		}
	})

	t.Run("a missing directory is reported as not existing", func(t *testing.T) {
		// Attributes checked: errors.Is(err, fs.ErrNotExist), and no entries.
		t.Parallel()

		_, entries, err := readOwnedCacheDir(filepath.Join(t.TempDir(), "absent"), alwaysOwned)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("readOwnedCacheDir = %v, want an error matching fs.ErrNotExist — sweepCache "+
				"stays silent on exactly that error, the ordinary state of a cache never filled", err)
		}
		if entries != nil {
			t.Errorf("readOwnedCacheDir listed %v for a missing directory, want nothing", entries)
		}
	})

	t.Run("a foreign-owned directory is refused with its owner's uid and no path", func(t *testing.T) {
		// Attributes checked: the error's type and uid, its rendered text, and
		// that no entries come back with it.
		t.Parallel()

		dir := t.TempDir()
		writeCacheEntry(t, dir, orphanFrame)

		_, entries, err := readOwnedCacheDir(dir, alwaysForeign)
		var refused *foreignCacheDirError
		if !errors.As(err, &refused) {
			t.Fatalf("readOwnedCacheDir = %v, want a *foreignCacheDirError", err)
		}
		if refused.uid != foreignTestUID {
			t.Errorf("the refusal carries uid %d, want %d — the owner is what an operator chowns", refused.uid, foreignTestUID)
		}
		msg := err.Error()
		if !strings.Contains(msg, fmt.Sprint(foreignTestUID)) {
			t.Errorf("the refusal renders as %q, want it to name uid %d", msg, foreignTestUID)
		}
		if strings.Contains(msg, dir) {
			t.Errorf("the refusal renders as %q, which carries the cache directory's path %q", msg, dir)
		}
		if entries != nil {
			t.Errorf("readOwnedCacheDir listed %v alongside the refusal, want nothing", entries)
		}
	})

	t.Run("a regular file at the path is an error but not an owner refusal", func(t *testing.T) {
		// Attributes checked: a non-nil error that is not a *foreignCacheDirError.
		t.Parallel()

		notADir := filepath.Join(t.TempDir(), "cache")
		if err := os.WriteFile(notADir, []byte("cache\n"), 0o640); err != nil {
			t.Fatalf("staging the file standing where the cache would be: %v", err)
		}

		_, _, err := readOwnedCacheDir(notADir, alwaysOwned)
		if err == nil {
			t.Fatal("readOwnedCacheDir = nil for a regular file, want the listing's error")
		}
		var refused *foreignCacheDirError
		if errors.As(err, &refused) {
			t.Errorf("readOwnedCacheDir = %v, a *foreignCacheDirError for a file this server owns — "+
				"sweepCache would log an owner fault where the fault is the path's type", err)
		}
	})
}

// TestUnlinkStaysInTheCheckedDirectory covers scenario 8 of the file header.
// removeLitter stands for both unlink sites: sweepCache unlinks through the
// same handle readOwnedCacheDir returns, and only removeLitter can be handed a
// listing with a swap staged between the two.
func TestUnlinkStaysInTheCheckedDirectory(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	elsewhere := filepath.Join(base, "elsewhere")
	for _, dir := range []string{cacheDir, elsewhere} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("staging %s: %v", dir, err)
		}
		writeCacheEntry(t, dir, orphanLitter)
	}

	root, entries, err := readOwnedCacheDir(cacheDir, alwaysOwned)
	if err != nil {
		t.Fatalf("readOwnedCacheDir = %v, want nil for a directory this server owns", err)
	}
	defer root.Close()

	// The swap: whoever can write the parent renames the checked directory away
	// and puts a link to another directory at its path.
	moved := filepath.Join(base, "moved")
	if err := os.Rename(cacheDir, moved); err != nil {
		t.Fatalf("renaming the checked directory away: %v", err)
	}
	if err := os.Symlink(elsewhere, cacheDir); err != nil {
		t.Fatalf("linking the other directory into its place: %v", err)
	}

	removeLitter(root, entries, cachefile.Thumbnails.TempGlob())

	if got := cacheEntries(t, elsewhere); !slices.Equal(got, []string{orphanLitter}) {
		t.Errorf("the other directory holds %v afterwards, want [%s]: the unlink followed the "+
			"path to a directory nobody checked", got, orphanLitter)
	}
	if got := cacheEntries(t, moved); len(got) != 0 {
		t.Errorf("the checked directory holds %v afterwards, want nothing: its litter was listed "+
			"and is what the unlink was for", got)
	}
}

// logRecord is one JSON record a slog.JSONHandler wrote: the line as written,
// and the same line decoded.
type logRecord struct {
	// raw is the line exactly as the handler wrote it.
	raw string
	// fields is raw decoded, keyed by attribute name.
	fields map[string]any
}

// warnRecords decodes every record logged into buf and returns the ones at
// WARN.
func warnRecords(t *testing.T, buf *bytes.Buffer) []logRecord {
	t.Helper()

	var warns []logRecord
	for line := range strings.Lines(buf.String()) {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log line %q: %v", line, err)
		}
		if fields["level"] == slog.LevelWarn.String() {
			warns = append(warns, logRecord{raw: line, fields: fields})
		}
	}
	return warns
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
