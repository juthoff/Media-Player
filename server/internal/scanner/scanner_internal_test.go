// Tests for the two accounts scanAll keeps of a run's root failures, and for
// the discriminator scanRoot marks them with.
//
// failures is every root that failed and becomes Status.Error; blocking is the
// subset of it that leaves the thumbnail cache unsafe to sweep. A root whose
// scan gave up before its first database write joins the first list and not the
// second, which is issue #201: a household with one drive unplugged used to
// reclaim no cache byte on any other root for as long as it stayed unplugged.
// This file covers the conservative direction of that split — a root that
// failed *after* it had begun writing must still stop the sweep — because
// nothing else can.
//
// Package scanner, not scanner_test, and for the reason sweep_internal_test.go
// gives about its own subject: the case is not reachable from outside. Every
// root a Request can name is one storage minted a row for, so every write it
// makes succeeds; there is no way to ask the exported surface for a root that
// walks, probes, and then fails on its first Upsert. What produces one here is
// a library.Library whose identifier names no row in the library table, handed
// straight to scanAll. The connection runs with foreign_keys on — see
// internal/storage's dsn — and media_file.library_id references library(id), so
// that root's first write is a constraint violation and every pass before it
// runs exactly as it would on a real mount. Nothing is stubbed and no storage
// call is faked: the failure is the schema's own.
//
// thumbnail_test.go's scenarios 21, 33 and 34 are the other direction, driven
// end to end from outside against real roots that fail before they write.
// sweepable's own table, in sweep_internal_test.go, is the rule those verdicts
// are then judged by.
//
// ffprobe is a shell script here as it is there, injected through the public
// media.Options{Binary: ...} field, because the roots below have to be walked
// and probed for real before the write that fails. There is no ffmpeg: the
// orphan each scenario stages is written into the cache directory by hand,
// which is what makes "the sweep ran" and "the sweep did not run" the only two
// things that can have happened to it.
//
// Scenarios:
//  1. a root that failed after its first write keeps the sweep from running —
//     checks: the failure string scanAll returns and that it names the failed
//     root, and that the staged orphan is still in the cache directory
//  2. the same run without that root sweeps the orphan — checks: the failure
//     string is empty, and that the staged orphan is gone
//  3. a failure at the first write is not marked untouched, and one at the walk
//     is — checks: errors.As against *rootUntouchedError for each of the two
//     failures, and that neither call is mistaken for the other
//  4. a walk failure whose own fallback index read also fails (#253) — checks:
//     errors.As against *rootUntouchedError on scanRoot's own return, and that
//     produced gained nothing
//  5. a standalone loadRoot failure on its ordinary, non-fallback path (#253) —
//     the same two checks as scenario 4, forced instead with a walk that
//     succeeds
//
// Out of scope:
//   - Which frames protectIndexed spares, and the produced set generally.
//     thumbnail_test.go's scenarios 33 and 34 drive that against a real cache.
//   - Status.State and Status.Error, which are run's to write and
//     status_test.go's to assert on. scanAll's own return is what this file
//     reads, because the split it makes is invisible in either of those.
package scanner

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// unregisteredLibraryID is the identifier of the root whose every write fails.
//
// It has the shape a real one has — the library prefix and the digest width —
// so that nothing between here and the schema rejects it for being malformed,
// and it is a run of one letter, which no digest of anything produces. What
// makes the root fail is the one thing this value is: no row in the library
// table carries it.
var unregisteredLibraryID = library.PrefixLibrary + "_" + strings.Repeat("z", 26)

// stagedOrphanID is the identifier the orphan frame is staged under: a name no
// scan will ever mint, over a digest of nothing but one repeated letter.
//
// It is deliberately not derived from a fixture. An identifier taken from a
// real file would become a live frame's the day that fixture's size changed,
// and the scenario would silently stop being about an orphan at all.
var stagedOrphanID = library.PrefixImage + "_" + strings.Repeat("a", 26)

// cannedProbeDocument is what the fake ffprobe prints for every file: an
// ordinary playable H.264/AAC MP4 with a runtime, in the shape a real ffprobe
// produces — format numbers as JSON strings, stream dimensions as JSON numbers.
//
// One document for the whole library, because no scenario here turns on what a
// probe said. What they turn on is that the probe pass succeeded, so that the
// failure below it is the write and not the read.
const cannedProbeDocument = `{"programs":[],"streams":[` +
	`{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
	`"width":320,"height":240,"duration":"1500.000000",` +
	`"disposition":{"default":1,"attached_pic":0,"still_image":0}},` +
	`{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
	`"duration":"1500.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}` +
	`],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"1500.000000",` +
	`"size":"112","bit_rate":"222536"}}`

// probeScript stands ffprobe up as a shell script in the test's own temporary
// directory and returns its path.
//
// A child process rather than an injected interface, the same choice
// scanner_test.go's fake makes and for the same reason: what the scanner drives
// is a process. This one is much smaller than that fake because nothing here
// asks it to refuse a file, dawdle, or answer differently per file — it prints
// one document and exits. The document lives in a file of its own rather than
// inside the script, so that no amount of shell quoting can corrupt it.
func probeScript(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	document := filepath.Join(dir, "document.json")
	if err := os.WriteFile(document, []byte(cannedProbeDocument), 0o644); err != nil {
		t.Fatalf("staging the fake ffprobe's document: %v", err)
	}

	binary := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\ncat '" + document + "'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("staging the fake ffprobe: %v", err)
	}
	return binary
}

// mp4Box builds a top-level MP4 box: a big-endian uint32 length covering the
// header as well, then the four-character type, then the payload.
func mp4Box(typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	return append(out, payload...)
}

// smallMP4 returns the bytes of a small, well-formed, faststart MP4: brand,
// then moov, then a filler mdat.
//
// The layout is what internal/media reads itself, without ffprobe, to decide
// whether playback can begin before the whole file has arrived. A file of
// arbitrary bytes would leave that unanswered, and while no scenario here
// asserts on it, a fixture that only half exists is one the next scenario
// cannot reuse. It is about a hundred bytes: nothing in this repository commits
// library content.
func smallMP4() []byte {
	var out []byte
	out = append(out, mp4Box("ftyp", []byte("isomiso2avc1mp41"))...)
	out = append(out, mp4Box("moov", make([]byte, 8))...)
	out = append(out, mp4Box("mdat", make([]byte, 64))...)
	return out
}

// mediaTree writes a small MP4 at each of the given names in a fresh temporary
// directory and returns that directory.
func mediaTree(t *testing.T, names ...string) string {
	t.Helper()

	root := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(root, name), smallMP4(), 0o644); err != nil {
			t.Fatalf("writing the fixture %s: %v", name, err)
		}
	}
	return root
}

// blockingFixture is everything a scenario in this file drives: a Scanner over
// a real index, the index itself, and the thumbnail cache with one orphan
// already in it.
type blockingFixture struct {
	// scanner is the Scanner under test, built as a struct literal.
	scanner *Scanner
	// db is the migrated index behind it.
	db *storage.DB
	// cacheDir is the thumbnail cache, holding exactly the staged orphan.
	cacheDir string
}

// newBlockingFixture builds that, and registers the index's own close.
//
// The Scanner is a struct literal rather than a New: New would demand nothing
// these scenarios do not already supply, but it would also mint a context and a
// cancel this file has no Shutdown to reach, and scanAll is called directly
// here rather than through a run. ctx is set explicitly because scanAll reads
// s.ctx.Err() before each root and would otherwise dereference a nil one.
//
// SQLite is embedded, so this is the real driver against a real file — which is
// not incidental here but the whole mechanism: the foreign key that fails the
// unregistered root below is the schema's, and a stubbed repository would prove
// the stub.
//
// thumbnailer is left nil on purpose. This deployment generates no frames, so
// nothing this run does can add to produced or to the referenced set, and the
// staged orphan's fate is decided by one thing only: whether the sweep ran.
func newBlockingFixture(t *testing.T) blockingFixture {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})

	prober, err := media.New(media.Options{
		Binary: probeScript(t), Logger: logger,
		// probeScript always exits 0, so the self-check would pass here
		// regardless — skipped anyway, for consistency with every other
		// fake-ffprobe construction in this package. See
		// media.Options.SkipArgvSelfCheck's own comment.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.New() with the fake ffprobe = %v, want a Prober", err)
	}

	// Created here rather than by the scanner, which only ever makes it when it
	// has a frame to put in it — and this Scanner has no thumbnailer at all.
	// The mode is the one the scanner would have used.
	cacheDir := filepath.Join(t.TempDir(), "thumbnails")
	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		t.Fatalf("staging the thumbnail cache: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, stagedOrphanID+".jpg"),
		[]byte("stale\n"), 0o640); err != nil {
		t.Fatalf("staging the orphaned frame: %v", err)
	}

	return blockingFixture{
		scanner: &Scanner{
			db:                   db,
			prober:               prober,
			extensions:           map[string]struct{}{".mp4": {}},
			logger:               logger,
			probeConcurrency:     defaultProbeConcurrency,
			thumbnailDir:         cacheDir,
			thumbnailConcurrency: defaultThumbnailConcurrency,
			ctx:                  context.Background(),
			// What New would have insisted on, so a scenario reaching
			// protectSurvivors or untouched with real rows tests what it
			// means to rather than a refused key.
			imageIDKey: testImageIDKey,
		},
		db:       db,
		cacheDir: cacheDir,
	}
}

// healthyRoot stores one movie root over a mount holding one film, and returns
// it as the index minted it.
func healthyRoot(t *testing.T, db *storage.DB) library.Library {
	t.Helper()

	roots, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: "Filme", Type: library.TypeMovie, Path: mediaTree(t, "Casablanca.mp4")},
	})
	if err != nil {
		t.Fatalf("seeding the movie root: %v", err)
	}
	if len(roots) != 1 {
		t.Fatalf("Sync returned %d roots, want 1", len(roots))
	}
	if roots[0].ID == unregisteredLibraryID {
		t.Fatalf("the index minted %q for the healthy root, which is the identifier this file "+
			"uses for the one that has no row; the scenarios would be scanning the same "+
			"library twice", roots[0].ID)
	}
	return roots[0]
}

// unregisteredRoot is a root over a real mount whose identifier names no row in
// the library table, so that every pass of its scan runs for real and its first
// write is a foreign-key violation.
func unregisteredRoot(t *testing.T) library.Library {
	t.Helper()

	return library.Library{
		ID:   unregisteredLibraryID,
		Name: "Kaputt",
		Type: library.TypeMovie,
		Path: mediaTree(t, "Metropolis.mp4"),
	}
}

// orphanSurvived reports whether the staged frame is still in the cache.
func orphanSurvived(t *testing.T, fixture blockingFixture) bool {
	t.Helper()

	_, err := os.Stat(filepath.Join(fixture.cacheDir, stagedOrphanID+".jpg"))
	switch {
	case err == nil:
		return true
	case errors.Is(err, os.ErrNotExist):
		return false
	}
	t.Fatalf("stat on the staged orphan: %v", err)
	return false
}

// TestScanAllSweepBlocking covers the conservative direction of #201's split:
// a root that failed once it had already written still stops the sweep. See
// the file header for the scenario list.
func TestScanAllSweepBlocking(t *testing.T) {
	t.Parallel()

	t.Run("a root that failed after its first write keeps the sweep from running", func(t *testing.T) {
		// Attributes checked: the failure string scanAll returned and that it
		// names the failed root, and whether the staged orphan is still in the
		// cache directory.
		t.Parallel()

		// The direction that must never regress. rootUntouchedError promises
		// something specific — that this root wrote nothing, so the referenced
		// set read at sweep time is as true about its half of the library as the
		// last successful scan left it. A root that failed at or after
		// applyProbes cannot promise that: it may have upserted rows, removed
		// others, or written half a set of titles, and the frames belonging to
		// what it half-did are named by nothing yet. Sweeping on that set would
		// delete them.
		//
		// So the wrapping has to be narrow, and the cheapest way to widen it by
		// accident is to wrap at the top of scanRoot, or to append to blocking
		// from the wrong branch. This scenario is what fails when either happens.
		fixture := newBlockingFixture(t)
		roots := []library.Library{healthyRoot(t, fixture.db), unregisteredRoot(t)}

		_, failure := fixture.scanner.scanAll(roots, scanMode{everyRoot: true})

		// The precondition and the first half of the claim at once: the run has
		// to have failed, and to have failed for the root whose writes cannot
		// land. A run that completed would mean the write succeeded after all,
		// and everything below would be asserting about a sweep nothing blocked.
		if failure == "" {
			t.Fatal("scanAll() reported no failure over a root whose identifier names no " +
				"library row; its first Upsert has to violate the foreign key on " +
				"media_file.library_id, or this scenario is staging nothing")
		}
		if !strings.Contains(failure, "Kaputt") {
			t.Fatalf("scanAll() reported %q, want it to name the Kaputt root — the failure has "+
				"to be that root's rather than something else the run tripped over", failure)
		}

		if !orphanSurvived(t, fixture) {
			t.Error("the sweep collected the staged orphan though a root failed after it had " +
				"begun writing; that root's own half-written work is named by no row yet, so a " +
				"sweep judged on the referenced set deletes exactly the frames it just made")
		}
	})

	t.Run("the same run without that root sweeps the orphan", func(t *testing.T) {
		// Attributes checked: the failure string scanAll returned, and whether
		// the staged orphan is still in the cache directory.
		t.Parallel()

		// The control, and it is not decoration: without it the scenario above
		// passes just as well against a scanner that never sweeps at all — a
		// misconfigured cache directory, a referenced set that would not read, a
		// sweep accidentally disabled. What this says is that everything else
		// about the fixture is sweep-eligible, so the one difference between the
		// two runs really is the failed root.
		fixture := newBlockingFixture(t)
		roots := []library.Library{healthyRoot(t, fixture.db)}

		_, failure := fixture.scanner.scanAll(roots, scanMode{everyRoot: true})

		if failure != "" {
			t.Fatalf("scanAll() over a healthy root reported %q, want no failure", failure)
		}
		if orphanSurvived(t, fixture) {
			t.Error("a clean run over every root left the staged orphan behind; the fixture is " +
				"not sweep-eligible to begin with, so the scenario beside this one proves " +
				"nothing about what a failed root costs")
		}
	})

	t.Run("a failure at the first write is not marked untouched, and one at the walk is", func(t *testing.T) {
		// Attributes checked: errors.As against *rootUntouchedError for the
		// error scanRoot returns from an unregistered root and for the one it
		// returns from a root that cannot be read.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// The discriminator itself, both ways round in one place. The two
		// scenarios above read it through what survived on disk, which is the
		// consequence that matters; this reads the mark scanAll actually
		// branches on, so that a regression is reported where it happened rather
		// than as a missing file three passes later.
		fixture := newBlockingFixture(t)
		healthy := healthyRoot(t, fixture.db)

		var untouched *rootUntouchedError

		// produced is passed and then ignored: what it gains is
		// thumbnail_test.go's subject, and this Scanner has no thumbnailer to
		// put anything in it.
		_, _, _, writeErr := fixture.scanner.scanRoot(
			fixture.scanner.ctx, unregisteredRoot(t), scanMode{}, map[string]struct{}{})
		if writeErr == nil {
			t.Fatal("scanRoot() over a root whose identifier names no library row returned no " +
				"error; there is nothing to classify")
		}
		if errors.As(writeErr, &untouched) {
			t.Errorf("scanRoot() marked a foreign-key violation on its first Upsert as "+
				"untouched: %v — everything from applyProbes onward may already have written, "+
				"so wrapping it licenses a sweep against a referenced set that has not caught "+
				"up with what this root did", writeErr)
		}

		// The other arm, for contrast rather than for coverage — scenario 34 in
		// thumbnail_test.go drives it end to end. Asserting both here is what
		// stops the check above from passing against a build that stopped
		// wrapping anything at all.
		if err := os.Chmod(healthy.Path, 0o000); err != nil {
			t.Fatalf("making the movie root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(healthy.Path, 0o700)
		})

		_, _, _, walkErr := fixture.scanner.scanRoot(
			fixture.scanner.ctx, healthy, scanMode{}, map[string]struct{}{})
		if walkErr == nil {
			t.Fatal("scanRoot() over a root with no read bit returned no error; there is " +
				"nothing to classify")
		}
		if !errors.As(walkErr, &untouched) {
			t.Errorf("scanRoot() did not mark a walk that would not start as untouched: %v — "+
				"that root wrote nothing, and blocking the sweep for it means a household with "+
				"one drive unplugged reclaims no cache byte on any other root until it comes "+
				"back (#201)", walkErr)
		}
	})

	t.Run("a walk failure whose own fallback index read also fails is left bare, and produced is untouched", func(t *testing.T) {
		// Attributes checked: errors.As against *rootUntouchedError for the
		// error scanRoot returns, and that produced gained nothing.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// scanRoot's first bare exit (#253): the walk fails, and the plain
		// ListByLibrary read it falls back on — reaching for nothing more
		// than a cached-but-untitled frame to spare, since loadRoot's own
		// full read is not needed for that — fails too. Forced here by
		// making the walk fail the ordinary way, an unreadable root, the
		// same trick the discriminator scenario above uses, and then
		// closing the index so the fallback read that follows has nothing
		// to answer with. With both reads gone, there is nothing left to
		// protect a frame by, so the error must come back bare rather than
		// wrapped in rootUntouchedError, and produced must gain nothing.
		fixture := newBlockingFixture(t)
		healthy := healthyRoot(t, fixture.db)

		if err := os.Chmod(healthy.Path, 0o000); err != nil {
			t.Fatalf("making the movie root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up
			// whatever the scenario did inside it.
			_ = os.Chmod(healthy.Path, 0o700)
		})
		if err := fixture.db.Close(); err != nil {
			t.Fatalf("closing the index ahead of the fallback read: %v", err)
		}

		var untouched *rootUntouchedError
		produced := map[string]struct{}{}
		_, _, _, err := fixture.scanner.scanRoot(fixture.scanner.ctx, healthy, scanMode{}, produced)
		if err == nil {
			t.Fatal("scanRoot() over an unreadable root with a closed index returned no " +
				"error; there is nothing to classify")
		}
		if errors.As(err, &untouched) {
			t.Errorf("scanRoot() marked a walk failure whose fallback index read also "+
				"failed as untouched: %v — that read is exactly what would have told this "+
				"function what to protect, so wrapping it here promises a sweep can run "+
				"safely around this root when nothing here backs that promise", err)
		}
		if len(produced) != 0 {
			t.Errorf("scanRoot() added %d entries to produced though nothing was ever read "+
				"to protect by; want it left empty", len(produced))
		}
	})

	t.Run("a standalone loadRoot failure on its ordinary path is left bare, and produced is untouched", func(t *testing.T) {
		// Attributes checked: errors.As against *rootUntouchedError for the
		// error scanRoot returns, and that produced gained nothing.
		t.Parallel()

		// scanRoot's second bare exit (#253): the walk succeeds, but
		// loadRoot's own read — the one thing every wrap site downstream
		// needs in hand to protect a frame by — fails on its own path
		// rather than the walk's fallback one. Forced by closing the
		// index once the root is registered but before scanRoot runs, so
		// the walk (filesystem only, no index access) still completes
		// cleanly and loadRoot's own first query, MeasureByLibrary, is what
		// fails. With loadRoot's own read gone, there is nothing left to
		// protect a frame by, so the error must come back bare rather
		// than wrapped in rootUntouchedError, and produced must gain
		// nothing.
		fixture := newBlockingFixture(t)
		healthy := healthyRoot(t, fixture.db)

		if err := fixture.db.Close(); err != nil {
			t.Fatalf("closing the index ahead of loadRoot: %v", err)
		}

		var untouched *rootUntouchedError
		produced := map[string]struct{}{}
		_, _, _, err := fixture.scanner.scanRoot(fixture.scanner.ctx, healthy, scanMode{}, produced)
		if err == nil {
			t.Fatal("scanRoot() over a healthy root with a closed index returned no error; " +
				"there is nothing to classify")
		}
		if errors.As(err, &untouched) {
			t.Errorf("scanRoot() marked a standalone loadRoot failure as untouched: %v — "+
				"loadRoot's own read is the one thing every wrap site needs in hand, so its "+
				"own failure must leave nothing to protect by", err)
		}
		if len(produced) != 0 {
			t.Errorf("scanRoot() added %d entries to produced though loadRoot never got far "+
				"enough to read anything to protect by; want it left empty", len(produced))
		}
	})
}
