// Tests for how internal/streaming resolves a title to bytes: the second kind of
// title, a mount that is not there, and an index that contradicts itself.
//
// Package streaming_test, driving Issue and Serve. The three steps under test —
// the movie-or-episode dispatch, the two lookups that reach a file's root, and
// the open beneath that root — are unexported and reached the way a request
// reaches them, with the index and the mount staged to say what a scenario needs
// them to say.
//
// Two of those states are ones internal/storage will not produce. A movie whose
// media file has left the index, or whose root has, is what the schema's foreign
// keys exist to prevent; damageIndex writes it anyway over a second connection,
// because the guarantee worth having is about what happens when they have failed
// to. locate says what that guarantee is: an inconsistent index must not be
// answered with a 404, because presenting corruption as an empty shelf is how it
// goes unnoticed. It formats those two failures with %v rather than %w for
// exactly that reason, and scenario 4 is what holds the verb in place.
//
// The index harness, the fixture builder, the streamer builder and the request
// helper live in streamer_test.go; the token helpers in token_test.go.
//
// Scenarios:
//  1. an episode plays through the same path a film does — checks: the /stream/
//     prefix on Grant.URL, the status code, Content-Length and the bytes on the
//     wire against the bytes on disk; and that the same identifier restated as a
//     movie resolves nothing
//  2. a title whose root cannot be entered is refused at both ends — checks, per
//     staged root: NotPlayableError.Reason and that no Grant came back from
//     Issue, and ErrFileGone and an empty body from Serve
//  3. an index that contradicts itself is a fault rather than an empty shelf —
//     checks, per damaged read: that Issue and Serve both return an error that
//     is neither storage.ErrNotFound, ErrTitleNotFound, ErrFileGone nor a
//     *NotPlayableError, the sentence naming which read failed, and that Serve
//     wrote no bytes
//  4. a title whose identifier the index has lost is refused rather than signed
//     — checks: that Issue returns an error wrapping ErrTokenMalformed, that it
//     is neither ErrTitleNotFound nor a *NotPlayableError, and that no Grant
//     came back
//
// Out of scope:
//   - An item type this server does not serve, which streamer_test.go covers at
//     Issue. It cannot arrive through Serve: a signed payload carrying one is
//     refused by decodeClaims before Serve reads it, which token_test.go asserts.
//   - A media file whose row is present but unreadable for some reason other
//     than a missing table. The three reads are what the scenarios below name,
//     and how SQLite came to refuse one changes nothing about the answer.
package streaming_test

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/streaming"

	// The driver internal/storage opens the index with, imported here for its
	// registration so that damageIndex can open a second connection to the same
	// file without depending on which packages the test binary happens to link.
	_ "modernc.org/sqlite"
)

// damageIndex applies statements to an already-open index over a second
// connection to the same file.
//
// It is how a scenario stages a state internal/storage will not produce: the
// server's reader pool is opened query_only and its writer is reachable only
// through the repositories, so neither can drop a table or rewrite a primary
// key. internal/api's catalog tests open a second connection for the same reason
// and in the same way.
//
// foreign_keys is left at SQLite's default of off, which is the whole reason a
// statement here is surgical: with them on, dropping media_file would cascade
// into movie and take the row the scenario still needs to be readable.
//
// busy_timeout so this connection waits for the writer pool's lock rather than
// failing the moment the server happens to hold it.
func damageIndex(t *testing.T, path string, statements ...string) {
	t.Helper()

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening a second connection to the index: %v", err)
	}
	t.Cleanup(func() {
		if err := raw.Close(); err != nil {
			t.Errorf("closing the second connection: %v", err)
		}
	})

	for _, statement := range statements {
		if _, err := raw.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("applying %q to the index: %v", statement, err)
		}
	}
}

// seedSeriesRoot reconciles one configured series root into the index.
//
// seedRoot in streamer_test.go declares a movie root, and nothing in this
// package branches on the type — but an episode under a root labelled "Filme"
// is a fixture that reads as a mistake, and a reader should not have to check
// whether it is one.
func seedSeriesRoot(t *testing.T, db *storage.DB, path string) library.Library {
	t.Helper()

	stored, err := db.Libraries().Sync(t.Context(), []library.Library{{
		Name: "Serien",
		Type: library.TypeSeries,
		Path: path,
	}})
	if err != nil {
		t.Fatalf("seeding a series root: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("Sync returned %d roots, want 1", len(stored))
	}
	return stored[0]
}

// seedEpisode writes the series, season and episode rows a scan would leave for
// one file, and returns the episode.
func seedEpisode(t *testing.T, db *storage.DB, root library.Library, file library.MediaFile) library.Episode {
	t.Helper()

	series, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID:  root.ID,
		FolderName: "Tatort",
		Title:      "Tatort",
	})
	if err != nil {
		t.Fatalf("indexing a series: %v", err)
	}
	season, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID:      series.ID,
		Number:        1,
		FolderName:    "Staffel 01",
		NumberingMode: library.NumberingSeasonRelative,
	})
	if err != nil {
		t.Fatalf("indexing a season: %v", err)
	}
	episode, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
		SeriesID:      series.ID,
		SeasonID:      season.ID,
		MediaFileID:   file.ID,
		SeasonNumber:  season.Number,
		EpisodeNumber: 3,
		Title:         "Der Fall",
	})
	if err != nil {
		t.Fatalf("indexing an episode: %v", err)
	}
	return episode
}

// TestResolve checks how a title becomes bytes when it is an episode, when the
// mount is not there, and when the index disagrees with itself. See the file
// header for the scenario list.
func TestResolve(t *testing.T) {
	t.Parallel()

	t.Run("an episode plays through the same path a film does", func(t *testing.T) {
		// Attributes checked: Grant.URL's prefix, the status code, Content-Length,
		// the body against the file on disk, and the error for the same identifier
		// restated as a movie.
		t.Parallel()

		// An episode carries no library of its own, so it reaches its root through
		// the media file the same way a movie does — but it reaches the media file
		// differently, and that dispatch is the one thing about playing a series
		// that is not shared with playing a film.
		const relPath = "Tatort/Staffel 01/003 Der Fall.mp4"
		content := mediaBytes(1024)

		db := openIndex(t)
		root := seedSeriesRoot(t, db, t.TempDir())
		writeUnder(t, root.Path, relPath, content)
		episode := seedEpisode(t, db, root, indexFile(t, db, root, relPath, true, nil))
		stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

		grant, err := stream.Issue(t.Context(), library.ItemEpisode, episode.ID, streaming.UnpairedDevice)
		if err != nil {
			t.Fatalf("Issue() for an episode = %v, want a grant", err)
		}
		if !strings.HasPrefix(grant.URL, "/stream/") {
			t.Errorf("Grant.URL = %q, want it rooted at the contract's /stream/", grant.URL)
		}

		rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the episode", err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("Serve() answered %d, want %d", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
			t.Errorf("Content-Length = %q, want %q", got, strconv.Itoa(len(content)))
		}
		if !bytes.Equal(rec.Body.Bytes(), content) {
			t.Errorf("Serve() wrote %d bytes, want the %d on disk", rec.Body.Len(), len(content))
		}

		// The item type is signed alongside the identifier and looked up together
		// with it, so an episode's identifier asked for as a movie is nothing —
		// the mirror of the assertion streamer_test.go makes the other way round.
		rec, err = serve(t, stream, mintToken(t, library.ItemMovie, episode.ID), nil)
		if !errors.Is(err, streaming.ErrFileGone) {
			t.Errorf("Serve() = %v for an episode identifier signed as a movie, want ErrFileGone", err)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("Serve() wrote %d bytes for a refused token, want none", rec.Body.Len())
		}
	})

	t.Run("a title whose root cannot be entered is refused at both ends", func(t *testing.T) {
		tests := []struct {
			name string
			// relPath is what the index holds for the file.
			relPath string
			// removeRoot is whether the mount itself is taken away before the call.
			removeRoot bool
		}{
			{
				// The SMB share unmounted, the NAS asleep, the directory renamed:
				// from here they are one thing, a root that will not open.
				name:       "the whole mount has gone",
				relPath:    "Ein Film (2019).mp4",
				removeRoot: true,
			},
			{
				// The stored path is written by this server's own walk and is
				// documented as never escaping its root, so this is a corrupt row
				// rather than a live path — and it has to become an ordinary refusal
				// rather than a syscall against whatever it names.
				name:    "a stored path climbing out of the root",
				relPath: "../Geheim.mp4",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: NotPlayableError.Reason and the absent Grant from
				// Issue, and ErrFileGone and the empty body from Serve.
				t.Parallel()

				db := openIndex(t)
				root := seedRoot(t, db, t.TempDir())
				writeUnder(t, root.Path, "Ein Film (2019).mp4", mediaBytes(64))
				file := indexFile(t, db, root, tc.relPath, true, nil)
				movie := indexMovie(t, db, root, file, "Ein Film")
				stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})
				if tc.removeRoot {
					if err := os.RemoveAll(root.Path); err != nil {
						t.Fatalf("taking the mount away: %v", err)
					}
				}

				// A 409 at issue time: the title is indexed and the client asking for
				// it was not wrong, so what it learns is that the file is not there.
				grant, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
				var notPlayable *streaming.NotPlayableError
				if !errors.As(err, &notPlayable) {
					t.Fatalf("Issue() = %v, want a *NotPlayableError", err)
				}
				if want := "the file is no longer on the mount"; notPlayable.Reason != want {
					t.Errorf("NotPlayableError.Reason = %q, want %q", notPlayable.Reason, want)
				}
				if grant != (streaming.Grant{}) {
					t.Errorf("Issue() returned %+v alongside the error", grant)
				}

				// A 404 at play time, for the same condition and deliberately not the
				// same status: a caller holding a valid token learns the URL is dead
				// and nothing about the mount behind it.
				rec, err := serve(t, stream, mintToken(t, library.ItemMovie, movie.ID), nil)
				if !errors.Is(err, streaming.ErrFileGone) {
					t.Fatalf("Serve() = %v, want ErrFileGone", err)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
				}
				if strings.Contains(err.Error(), root.Path) || strings.Contains(err.Error(), tc.relPath) {
					t.Errorf("Serve() = %v, want an error naming no path", err)
				}
			})
		}
	})

	t.Run("an index that contradicts itself is a fault rather than an empty shelf", func(t *testing.T) {
		// One row per read locate issues. The damage is chosen to break that read
		// and no earlier one, so a row is about the branch it names: the title's own
		// row, the media file it points at, and the root that file lives under.
		tests := []struct {
			name string
			// damage is the statement that makes exactly one of the three reads
			// fail.
			damage string
			// wantMessage is the sentence naming which read it was, which is what
			// tells an operator reading the add-on log where the index is broken.
			wantMessage string
		}{
			{
				name:        "the title's own row cannot be read",
				damage:      "DROP TABLE movie",
				wantMessage: "reading a movie",
			},
			{
				// A column rather than the whole table, since issue #98:
				// MovieRepo.Get now joins media_file to exclude a title whose
				// file is tombstoned, so dropping that table breaks the first
				// read and this row would be about "reading a movie" again
				// rather than about the read it names. The join only touches
				// mf.id and mf.deleted_at; the standalone read selects every
				// column, so taking one the join never names is what puts the
				// failure on the second read and nowhere else — the same
				// surgery internal/storage's catalog_failures_test.go uses to
				// separate a series' own read from its season listing.
				name:        "the file the title plays from cannot be read",
				damage:      "ALTER TABLE media_file DROP COLUMN container",
				wantMessage: "streaming: reading the file a title references",
			},
			{
				name:        "the root the file lives under cannot be read",
				damage:      "DROP TABLE library",
				wantMessage: "streaming: reading the root a file lives under",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Issue's and Serve's errors are none of
				// storage.ErrNotFound, ErrTitleNotFound, ErrFileGone or a
				// *NotPlayableError; the sentence naming the failed read; and that
				// Serve wrote no bytes.
				t.Parallel()

				const relPath = "Ein Film (2019).mp4"
				db, path := openIndexOnDisk(t)
				root := seedRoot(t, db, t.TempDir())
				writeUnder(t, root.Path, relPath, mediaBytes(64))
				movie := indexMovie(t, db, root, indexFile(t, db, root, relPath, true, nil), "Ein Film")
				stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

				// Minted before the damage, which is the sequence this is about: the
				// client held a good token, and the index changed underneath it.
				token := mintToken(t, library.ItemMovie, movie.ID)
				damageIndex(t, path, tc.damage)

				grant, issueErr := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
				if grant != (streaming.Grant{}) {
					t.Errorf("Issue() returned %+v over a broken index", grant)
				}
				rec, serveErr := serve(t, stream, token, nil)
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes over a broken index, want none", rec.Body.Len())
				}

				for _, call := range []struct {
					name string
					err  error
				}{
					{name: "Issue()", err: issueErr},
					{name: "Serve()", err: serveErr},
				} {
					if call.err == nil {
						t.Fatalf("%s = nil over a broken index, want an error", call.name)
					}
					// Every one of these is a status the api package renders as an
					// answer about the library rather than about the server. A broken
					// index is neither: it has to fall through to a 500 and a log line.
					if errors.Is(call.err, storage.ErrNotFound) {
						t.Errorf("%s = %v, want an error that is not storage.ErrNotFound: the "+
							"sentinel is flattened out with %%v so corruption cannot be read as a "+
							"missing row", call.name, call.err)
					}
					if errors.Is(call.err, streaming.ErrTitleNotFound) {
						t.Errorf("%s = %v, want an error that is not ErrTitleNotFound", call.name, call.err)
					}
					if errors.Is(call.err, streaming.ErrFileGone) {
						t.Errorf("%s = %v, want an error that is not ErrFileGone", call.name, call.err)
					}
					var notPlayable *streaming.NotPlayableError
					if errors.As(call.err, &notPlayable) {
						t.Errorf("%s = %v, want an error that is not a *NotPlayableError", call.name, call.err)
					}
					if !strings.Contains(call.err.Error(), tc.wantMessage) {
						t.Errorf("%s = %v, want it to name the read that failed: %q",
							call.name, call.err, tc.wantMessage)
					}
				}
			})
		}
	})

	t.Run("a title whose identifier the index has lost is refused rather than signed", func(t *testing.T) {
		// Attributes checked: that Issue's error wraps ErrTokenMalformed, that it is
		// neither ErrTitleNotFound nor a *NotPlayableError, and that no Grant came
		// back.
		t.Parallel()

		// A row whose primary key is the empty string is another state the schema
		// should make impossible, and it is the one that reaches Sign with claims it
		// cannot mint: everything before it — the lookup, the playability check, the
		// stat on the mount — succeeds. What must not happen is a Grant carrying a
		// URL nothing can redeem, which is what dropping the error here would
		// produce.
		const relPath = "Ein Film (2019).mp4"
		db, path := openIndexOnDisk(t)
		root := seedRoot(t, db, t.TempDir())
		writeUnder(t, root.Path, relPath, mediaBytes(64))
		indexMovie(t, db, root, indexFile(t, db, root, relPath, true, nil), "Ein Film")
		stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

		damageIndex(t, path, "UPDATE movie SET id = ''")

		grant, err := stream.Issue(t.Context(), library.ItemMovie, "", streaming.UnpairedDevice)
		if !errors.Is(err, streaming.ErrTokenMalformed) {
			t.Fatalf("Issue() = %v, want the refusal Sign returns for claims it cannot mint", err)
		}
		if errors.Is(err, streaming.ErrTitleNotFound) {
			t.Errorf("Issue() = %v, want an error that is not ErrTitleNotFound: the row was found",
				err)
		}
		var notPlayable *streaming.NotPlayableError
		if errors.As(err, &notPlayable) {
			t.Errorf("Issue() = %v, want an error that is not a *NotPlayableError: the file plays",
				err)
		}
		if grant != (streaming.Grant{}) {
			t.Errorf("Issue() returned %+v alongside the error", grant)
		}
	})
}
