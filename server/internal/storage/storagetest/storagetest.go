// Package storagetest holds the index fixtures tests outside internal/storage
// share: the scratch index a test opens and the logger that records nothing,
// the one-row writes a test stages a file or an episode with, and the lookup
// it reads a file's row back through by its path.
//
// It is test support in the way net/http/httptest is, and in the way
// internal/fakeexec is here: an ordinary package so that tests in several
// packages can share it, imported only from _test.go files and never from code
// the server ships.
//
// # The scratch index
//
// Open and OpenAt are how a test gets an index: a real, migrated SQLite file,
// opened through storage.Open with a logger that discards, and closed by a
// cleanup that reports a failed Close on the test. Open puts the file in a
// temporary directory of the test's own. OpenAt takes the path instead, for a
// scenario that reads the same file over a connection of its own, or that
// opens an index an earlier handle has already written.
//
// Both are for a scenario that needs an index and is not about opening one. A
// test that reads what Open logged, that closes the index itself to stage one
// that will not answer, or that has to have it closed before a helper
// returns, calls storage.Open and says why.
//
// DiscardLogger is the logger Open and OpenAt hand storage.Open. It is
// exported for the constructors a test builds beside its index — a scanner, a
// streamer, an authenticator — which each require a logger most scenarios
// never read.
//
// # The one-row fixtures
//
// The repositories once carried a one-row MediaFileRepo.Upsert, a one-row
// EpisodeRepo.Upsert and a MediaFileRepo.GetByLocation. Nothing the server
// ships called any of them — the scanner writes a root's rows in batches and
// reads them back a root at a time — so they were repository surface kept up
// for the sake of tests alone, and were removed (#1475). Tests across the
// server — internal/storage's own among them — still stage one row at a time
// and still look one path up, and this package is where that convenience lives
// now, once (#1550).
//
// UpsertMediaFile, UpsertEpisode and MediaFileByLocation go through the calls
// the server itself makes — MediaFileRepo.UpsertMany, EpisodeRepo.UpsertMany
// and MediaFileRepo.ListByLibrary — and nothing else: none of them reads a
// table directly or reaches the index over a connection of its own. A fixture
// staged through one is therefore a row the scanner could have written, and a
// row read through one is a row the scanner would have read.
//
// internal/storage's own external tests import this package for the three
// one-row forms too, so each has one definition (#1550). They still open their
// index through helpers of their own — Open is their subject — and reach the
// few more forms only they need as methods a _test.go file in that package
// declares on the repositories themselves.
package storagetest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// indexFileName is the name Open gives the index file inside the temporary
// directory it creates.
const indexFileName = "index.db"

// DiscardLogger returns a logger that records nothing.
//
// It is a text handler over io.Discard at slog's default level, not
// slog.DiscardHandler: a record at Info or above is still resolved and
// formatted before it is dropped, so the attributes of a record a test logs —
// a LogValuer's LogValue among them — run as they do under the server's own
// handler.
func DiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Open opens a migrated, empty index in a temporary directory of the test's
// own and closes it when the test ends.
//
// It is OpenAt for a path the caller has no use for. Each call takes a new
// directory from t.TempDir, so two calls in one test yield two unrelated
// indexes.
func Open(t testing.TB) *storage.DB {
	t.Helper()

	return OpenAt(t, filepath.Join(t.TempDir(), indexFileName))
}

// OpenAt opens the index at path, creating and migrating it when the file is
// not there yet, and closes it when the test ends.
//
// A failure to open ends the test through t.Fatalf. The Close is registered
// with t.Cleanup, since the helper returns long before the test does, and a
// Close that fails is reported through t.Errorf. The index is opened under
// t.Context, which is cancelled before that cleanup runs; storage.Open reads
// its context only while it opens, and Close takes none.
func OpenAt(t testing.TB, path string) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: DiscardLogger()})
	if err != nil {
		t.Fatalf("opening the index at %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index at %s: %v", path, err)
		}
	})
	return db
}

// UpsertMediaFile writes one file's row and returns it as stored, carrying its
// identifier and timestamps.
//
// It is MediaFileRepo.UpsertMany for a batch of one, so that call's contract
// holds: a path the index already holds under the root keeps its identifier, a
// tombstoned row at it is resurrected, and the file's tracks are replaced only
// when TracksProbed is set. A failure returns the zero MediaFile and
// UpsertMany's error unchanged.
func UpsertMediaFile(ctx context.Context, db *storage.DB, file library.MediaFile) (library.MediaFile, error) {
	stored, err := db.MediaFiles().UpsertMany(ctx, []library.MediaFile{file})
	if err != nil {
		return library.MediaFile{}, err
	}
	return stored[0], nil
}

// UpsertEpisode writes one episode's row, keyed on the media file it plays
// from, and returns it as stored.
//
// It is EpisodeRepo.UpsertMany for a batch of one, with that row's own outcome
// turned back into an error: a taken (season, episode number) slot, or any
// other constraint the row violates, comes back as the zero Episode and an
// error wrapping storage.ErrConflict, and nothing is written. A failure of the
// call itself returns UpsertMany's error unchanged.
func UpsertEpisode(ctx context.Context, db *storage.DB, episode library.Episode) (library.Episode, error) {
	results, err := db.Episodes().UpsertMany(ctx, []library.Episode{episode})
	if err != nil {
		return library.Episode{}, err
	}
	if err := results[0].Err; err != nil {
		return library.Episode{}, fmt.Errorf("writing an episode: %w", err)
	}
	return results[0].Episode, nil
}

// MediaFileByLocation returns the file at a path under a root, without its
// tracks, or an error wrapping storage.ErrNotFound when the root holds no row
// at that path.
//
// It reads the root through MediaFileRepo.ListByLibrary and picks the one row
// out, so it is unfiltered on deleted_at exactly as that listing is: a
// tombstoned row comes back, with its DeletedAt set, which is what lets a
// scenario tell a file that was tombstoned from one that was never indexed or
// has been reaped. Reading the whole root to find one row is a cost a test can
// afford and the server never pays, which is why this is here and not on the
// repository.
func MediaFileByLocation(ctx context.Context, db *storage.DB, libraryID, relativePath string) (library.MediaFile, error) {
	files, err := db.MediaFiles().ListByLibrary(ctx, libraryID)
	if err != nil {
		return library.MediaFile{}, err
	}
	for _, file := range files {
		if file.RelativePath == relativePath {
			return file, nil
		}
	}
	return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", storage.ErrNotFound)
}
