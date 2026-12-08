// Package storagetest holds the index fixtures tests outside internal/storage
// share: the one-row writes they stage a file or an episode with, and the
// lookup they read a file's row back through by its path.
//
// It is test support in the way net/http/httptest is, and in the way
// internal/fakeexec is here: an ordinary package so that tests in several
// packages can share it, imported only from _test.go files and never from code
// the server ships.
//
// # Why these three exist
//
// The repositories once carried a one-row MediaFileRepo.Upsert, a one-row
// EpisodeRepo.Upsert and a MediaFileRepo.GetByLocation. Nothing the server
// ships called any of them — the scanner writes a root's rows in batches and
// reads them back a root at a time — so they were repository surface kept up
// for the sake of tests alone, and were removed (#1475). The tests of
// internal/api, internal/scanner, internal/streaming and cmd/mediaserver still
// stage one row at a time and still look one path up, and this package is
// where that convenience lives now.
//
// Every function here goes through the calls the server itself makes —
// MediaFileRepo.UpsertMany, EpisodeRepo.UpsertMany and
// MediaFileRepo.ListByLibrary — and nothing else: the package opens no
// connection of its own and reads no table directly. A fixture staged through
// it is therefore a row the scanner could have written, and a row read through
// it is one the scanner would have read.
//
// internal/storage's own tests do not import this package. They reach the same
// three forms, and a few more only they need, as methods a _test.go file in
// that package declares on the repositories themselves.
package storagetest

import (
	"context"
	"fmt"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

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
