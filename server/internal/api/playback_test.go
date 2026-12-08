// Tests for the paths through internal/api's playback operations that a working
// index and a mounted file never reach: what upsertProgress and
// listContinueWatching answer when a read or a write behind them fails, what a
// position written against a title with no usable runtime is told, and what
// streamMedia answers when the index cannot say which file a good token names.
//
// handlers_test.go owns the progress happy path, the completion threshold and
// the six refusals a malformed body earns; stream_test.go owns issuing a URL and
// serving the bytes behind it, including its 403, 404 and 416. This file is the
// remainder — the branches those two files cannot reach, because reaching them
// means an index that answers one query and refuses the next.
//
// How a read is made to fail is catalog_test.go's mechanism, and its header
// explains why it has to be this one: every route below is behind a credential,
// and the credential check runs the request's own context through the index
// first, so a cancelled context is refused by the middleware before a handler
// runs. The index is damaged instead, over a second connection to the same file,
// with each row naming the table it removes and the read that removal is meant to
// break. damageIndex is shared with that file rather than copied.
//
// The runtime rows need no damage at all. A title indexed without a usable
// runtime is a state the scanner does not currently produce — it drops the entry
// for a file ffprobe could not read — but it is one row away in the schema, and
// the guard against it is what stands between a client and a required
// durationSeconds of zero, which renders as a full progress bar rather than an
// unknown one.
//
// Package api_test, like the rest of the HTTP-level tests here: every scenario
// drives the real handler and the whole middleware chain through httptest and
// asserts on what reached the wire. The one branch that cannot be reached through
// a request at all — runtimeOf's guard against a kind of title upsertProgress has
// already refused — is asserted from inside the package, in
// progress_internal_test.go, which says why.
//
// Failing reads and writes — TestProgressIndexFailures. One row per query the two
// progress operations issue:
//  1. continue-watching whose progress table has gone — checks: the status code,
//     Error.Code, Error.Details, the absence of `items` and `total`, and the
//     operation the log names
//  2. a position for a film whose row cannot be read — checks: the status code
//     (500 rather than the 404 the same route answers for an unknown identifier),
//     Error.Code, Error.Details, the absence of `positionSeconds`,
//     `durationSeconds` and `completed`, that the identifier is not echoed, and
//     the operation the log names
//  3. a position for an episode whose row cannot be read — checks: the same, for
//     the other arm of the same dispatch
//  4. a position that cannot be stored once the runtime is known — checks: the
//     same, with the title's own row still readable
//
// Runtimes — TestProgressRuntimeGuards:
//  5. a film indexed with no runtime at all — checks: the status code,
//     Error.Code, that Error.Details names no field, and that
//     continue-watching is still empty afterwards
//  6. a film whose recorded runtime is zero — checks: the same
//  7. an episode whose recorded runtime is negative — checks: the same
//  8. a position against a film the index does not hold — checks: the status code
//     (404 rather than the 500 of row 2), Error.Code, and that the identifier is
//     not echoed
//  9. an episode's position is held against the episode's own runtime — checks:
//     the status code, Progress.ItemType, ItemId, PositionSeconds,
//     DurationSeconds and Completed, and the position read back through getEpisode
//
// Playback — TestStreamMediaIndexFailure:
//  10. a good token whose file row cannot be read — checks: the status code (500
//     rather than the 403 a bad token earns or the 404 a vanished file earns),
//     Error.Code, Error.Details, the absence of the ETag and Content-Range headers
//     that a served response carries, that neither the token nor the fixture's
//     bytes reach the body, that the token reaches no log record, and the
//     operation the log names
//
// Out of scope:
//   - Everything handlers_test.go and stream_test.go already cover: the stored
//     position, the completion threshold, the ordering of continue-watching, the
//     body guards, and the 403, 404, 409 and 416 of the two playback operations.
//   - Authentication on these rows. auth_test.go covers which credential each
//     route demands; the requests here carry it through the harness, and what they
//     are about is what a permitted caller is told when the index will not answer.
//   - A read that fails for a reason other than a missing table — a locked
//     database, a short read, a cancelled context. This package treats every one
//     of them alike, as an error that is not storage.ErrNotFound, so a second
//     flavour would assert nothing further.
//   - A position that is NaN or infinite. encoding/json refuses a number that
//     will not fit a float64, so neither can arrive through a request; the check
//     in upsertProgress is defence in depth and shares its statement with the
//     bounds check, which rows 5 to 7 and handlers_test.go's own table drive.
package api_test

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// playback is a seeded library together with the handler that serves it: one
// film with real bytes behind it under a real root, and one episode of one
// season of one series.
//
// Both title kinds in one fixture, for the reason catalog's does it: the rows
// below differ only in what they damage and what they then ask for, and a
// fixture holding only what a row needs would let a row that damaged the wrong
// table still pass. The film's file is genuinely written, because the stream row
// has to get as far as a signed URL before the damage is applied — Issue stats
// the mount, and a row pointing at nothing would be refused with a 409 before
// anything under test ran.
type playback struct {
	// handler is the server's real handler, credentials included.
	handler http.Handler
	// path is the index file, which is what damageIndex opens a second
	// connection to.
	path string
	// movie is the seeded film, the one with bytes on disk.
	movie library.Movie
	// episode is the seeded episode.
	episode library.Episode
	// body is what the film's file contains.
	body []byte
}

// seedPlayback builds a handler over a freshly migrated index, writes one film
// and one episode into it and puts the film's bytes on disk, logging through
// logger.
//
// The index is opened with openIndexAt rather than openIndex because the
// scenarios need its path: the damage is applied over a second connection to the
// same file, and there is no other way to reach it.
func seedPlayback(t *testing.T, logger *slog.Logger) playback {
	t.Helper()

	db, path := openIndexAt(t)
	dir := t.TempDir()
	films := seedRootAt(t, db, "Filme", library.TypeMovie, dir)

	// seedMovie names the file after the title, so the bytes have to land at the
	// path it composed rather than at one chosen here.
	movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
	body := fixtureBody()
	if err := os.WriteFile(filepath.Join(dir, "Casablanca.mp4"), body, 0o644); err != nil {
		t.Fatalf("writing the bytes the signed URL will serve: %v", err)
	}

	// The series root needs no directory: nothing streams the episode, and the
	// progress operations read the index alone.
	serien := seedRoot(t, db, "Serien", library.TypeSeries)
	series := seedSeries(t, db, serien, "Dark")
	season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
	episode := seedEpisode(t, db, serien, season, library.Episode{
		EpisodeNumber: 1, Title: "Geheimnisse",
	})

	handler := newHandler(t, api.Options{
		DB:       db,
		Logger:   logger,
		Streamer: newStreamer(t, db, testSigningKey, nil, logger),
	})
	return playback{handler: handler, path: path, movie: movie, episode: episode, body: body}
}

// TestProgressIndexFailures checks what the two progress operations answer when
// one of the queries behind them cannot be served. See the file header for the
// scenario list.
func TestProgressIndexFailures(t *testing.T) {
	t.Parallel()

	// One row per query the two operations issue. The damage is chosen to break
	// that query and no earlier one, which is what makes a row about the branch it
	// names: the last row drops the progress table alone, so the title is still
	// read successfully and the failure can only be the write.
	tests := []struct {
		name string
		// damage is the schema surgery that makes the query under test fail.
		damage []string
		method string
		// target is the request path, built from the seeded fixture.
		target func(playback) string
		// body is the request body, empty for the listing.
		body string
		// operation is the contract's operationId, which internalError records so
		// an operator reading a 500 knows which handler produced it.
		operation string
		// absent are the keys a successful answer would have carried and a failure
		// may not.
		absent []string
		// echoed is the identifier the request named, which the error body may not
		// repeat. Nil for the listing, which names none.
		echoed func(playback) string
	}{
		{
			name:      "continue-watching whose table has gone is a 500 rather than nothing started",
			damage:    []string{`DROP TABLE progress`},
			method:    http.MethodGet,
			target:    func(playback) string { return "/api/v1/continue-watching" },
			operation: "listContinueWatching",
			absent:    []string{"items", "total"},
		},
		{
			name:      "a position for a film whose row cannot be read is a 500, never a 404",
			damage:    []string{`DROP TABLE movie`},
			method:    http.MethodPut,
			target:    func(p playback) string { return "/api/v1/progress/movie/" + p.movie.ID },
			body:      `{"positionSeconds":120}`,
			operation: "upsertProgress",
			absent:    []string{"positionSeconds", "durationSeconds", "completed"},
			echoed:    func(p playback) string { return p.movie.ID },
		},
		{
			name:      "a position for an episode whose row cannot be read is a 500, never a 404",
			damage:    []string{`DROP TABLE episode`},
			method:    http.MethodPut,
			target:    func(p playback) string { return "/api/v1/progress/episode/" + p.episode.ID },
			body:      `{"positionSeconds":120}`,
			operation: "upsertProgress",
			absent:    []string{"positionSeconds", "durationSeconds", "completed"},
			echoed:    func(p playback) string { return p.episode.ID },
		},
		{
			// The title is read first and is left intact, so this is the write and
			// nothing else. It is the one row here whose branch is reached with a
			// runtime already in hand.
			name:      "a position that cannot be stored is a 500",
			damage:    []string{`DROP TABLE progress`},
			method:    http.MethodPut,
			target:    func(p playback) string { return "/api/v1/progress/movie/" + p.movie.ID },
			body:      `{"positionSeconds":120}`,
			operation: "upsertProgress",
			absent:    []string{"positionSeconds", "durationSeconds", "completed"},
			echoed:    func(p playback) string { return p.movie.ID },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status code, Error.Code, Error.Details, the
			// absence of the keys a success would have carried, that the requested
			// identifier is not echoed, and the operation the log names.
			t.Parallel()

			// An index per row, because a row damages the schema and every other row
			// still needs to read it.
			logger, recorded := capturingLogger()
			fixture := seedPlayback(t, logger)
			damageIndex(t, fixture.path, tc.damage...)

			rec := send(t, fixture.handler, tc.method, tc.target(fixture), tc.body)

			// 500 with the code and no detail, and the cause in the log rather than in
			// the body: a wrapped storage error names tables, columns and identifiers,
			// all of which the contract keeps out of an error response. For the two
			// rows whose title read is the one that fails, this is also the distinction
			// that matters most — the same route answers 404 for an identifier the
			// index does not hold, and a client told 404 concludes the title is gone
			// rather than that the server could not look.
			assertInternalError(t, rec, recorded, tc.operation)
			assertAbsent(t, rec, tc.absent...)

			if tc.echoed != nil {
				if identifier := tc.echoed(fixture); strings.Contains(rec.Body.String(), identifier) {
					t.Errorf("the failure echoes the identifier it was given: %s", rec.Body)
				}
			}
		})
	}
}

// TestProgressRuntimeGuards checks what upsertProgress does with a title whose
// runtime it cannot hold a position against, and that it holds one against the
// runtime the index actually records. See the file header for the scenario list.
func TestProgressRuntimeGuards(t *testing.T) {
	t.Parallel()

	t.Run("a title the index holds no usable runtime for is refused", func(t *testing.T) {
		t.Parallel()

		// The scanner drops the entry for a file ffprobe could not read, so none of
		// these three rows is a state a scan produces today. They are one nullable
		// column away in the schema, and what the guard buys is the difference
		// between an unknown progress bar and a full one: durationSeconds is
		// required on the response, so storing a position against a runtime of zero
		// would send zero, and every client would render the title as finished.
		tests := []struct {
			name string
			// seed writes the title the row is about and returns the path a position
			// for it is written to.
			seed func(t *testing.T, db *storage.DB) string
		}{
			{
				name: "a film whose row records no runtime at all",
				seed: func(t *testing.T, db *storage.DB) string {
					t.Helper()

					// Written through the repository rather than through seedMovie,
					// which fills a missing runtime in — which is the whole state
					// under test here.
					films := seedRoot(t, db, "Filme", library.TypeMovie)
					file := seedProbedFile(t, db, films.ID, "Ohne Laufzeit.mp4", 0)
					movie, err := db.Movies().Upsert(t.Context(), library.Movie{
						LibraryID:   films.ID,
						MediaFileID: file.ID,
						Title:       "Ohne Laufzeit",
					})
					if err != nil {
						t.Fatalf("writing a film with no recorded runtime: %v", err)
					}
					return "/api/v1/progress/movie/" + movie.ID
				},
			},
			{
				name: "a film whose recorded runtime is zero",
				seed: func(t *testing.T, db *storage.DB) string {
					t.Helper()

					films := seedRoot(t, db, "Filme", library.TypeMovie)
					movie := seedMovie(t, db, films, library.Movie{
						Title:           "Null Sekunden",
						DurationSeconds: new(0.0),
					})
					return "/api/v1/progress/movie/" + movie.ID
				},
			},
			{
				name: "an episode whose recorded runtime is negative",
				seed: func(t *testing.T, db *storage.DB) string {
					t.Helper()

					serien := seedRoot(t, db, "Serien", library.TypeSeries)
					series := seedSeries(t, db, serien, "Dark")
					season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
					episode := seedEpisode(t, db, serien, season, library.Episode{
						EpisodeNumber:   1,
						Title:           "Minus",
						DurationSeconds: new(-1.0),
					})
					return "/api/v1/progress/episode/" + episode.ID
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code, that Error.Details
				// names no field, and that continue-watching is still empty afterwards.
				t.Parallel()

				db := openIndex(t)
				handler := newHandler(t, api.Options{DB: db})
				target := tc.seed(t, db)

				rec := send(t, handler, http.MethodPut, target, `{"positionSeconds":10}`)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("PUT a position against a title with no usable runtime = %d, want %d "+
						"(body: %s)", rec.Code, http.StatusBadRequest, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				// No detail, unlike every other 400 this operation gives: the request
				// named no field that was wrong. Details of "positionSeconds" would
				// send a client to correct a position that was perfectly good.
				if body.Details != nil {
					t.Errorf("Error.Details = %q, want none — the fault is in the index rather "+
						"than in a field the client sent", *body.Details)
				}

				// Nothing was written. A row stored here would surface with a
				// durationSeconds of zero, which is the outcome the guard exists to
				// prevent, and it would keep surfacing on every listing thereafter.
				var list gen.ContinueWatchingList
				decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/continue-watching"), &list)
				if len(list.Items) != 0 {
					t.Errorf("continue-watching holds %v after a refused write, want nothing",
						list.Items)
				}
			})
		}
	})

	t.Run("a position against a film the index does not hold is a 404", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, and that the identifier is
		// not echoed.
		t.Parallel()

		// The counterpart to the film row in TestProgressIndexFailures, and the
		// reason the two are worth having side by side: the same route, the same
		// read and the same handler branch, answering 404 when the index simply
		// holds no such film and 500 when it could not look. A client told 404
		// stops asking; a client told 500 retries.
		handler, _ := newIndexedHandler(t)

		const unknown = "mv_1a4f88e0"
		rec := send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+unknown,
			`{"positionSeconds":10}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("PUT against an unknown film = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if strings.Contains(rec.Body.String(), unknown) {
			t.Errorf("the 404 body echoes the identifier that was asked for: %s", rec.Body)
		}
	})

	t.Run("an episode's position is held against the episode's own runtime", func(t *testing.T) {
		// Attributes checked: the status code, Progress.ItemType, ItemId,
		// PositionSeconds, DurationSeconds and Completed, and the position read back
		// through getEpisode.
		t.Parallel()

		// A runtime that is not the fixture default, so that the duration on the
		// response can only have come from this episode's own row. Twenty-five
		// minutes: an episode rather than a film, which is the point of reading the
		// runtime from the episode table at all.
		const episodeRuntime = 1500.0

		handler, db := newIndexedHandler(t)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, serien, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		episode := seedEpisode(t, db, serien, season, library.Episode{
			EpisodeNumber:   1,
			Title:           "Geheimnisse",
			DurationSeconds: new(episodeRuntime),
		})

		rec := send(t, handler, http.MethodPut, "/api/v1/progress/episode/"+episode.ID,
			`{"positionSeconds":600}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT a position into an episode = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var stored gen.Progress
		decodeJSON(t, rec, &stored)
		if stored.ItemType != gen.ItemTypeEpisode || stored.ItemId != episode.ID {
			t.Errorf("Progress names %q %q, want the episode that was written to",
				stored.ItemType, stored.ItemId)
		}
		if stored.PositionSeconds != 600 {
			t.Errorf("Progress.PositionSeconds = %v, want 600", stored.PositionSeconds)
		}
		if stored.DurationSeconds != episodeRuntime {
			t.Errorf("Progress.DurationSeconds = %v, want the episode's own %v — the runtime "+
				"comes from the episode row, which is the half of the dispatch a film never "+
				"reaches", stored.DurationSeconds, episodeRuntime)
		}
		// Ten minutes into twenty-five is nowhere near the threshold, so the server
		// leaves it in progress and the episode stays in continue-watching.
		if stored.Completed {
			t.Error("Progress.Completed = true 600 seconds into a 1500-second episode")
		}

		var served gen.Episode
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/episodes/"+episode.ID), &served)
		if served.Progress == nil || served.Progress.PositionSeconds != 600 {
			t.Errorf("the episode reports %v, want the position that was just written",
				served.Progress)
		}
	})
}

// TestStreamMediaIndexFailure checks what streamMedia answers when a token
// verifies and the index cannot then say which file it names. See the file
// header for the scenario list.
func TestStreamMediaIndexFailure(t *testing.T) {
	t.Parallel()

	t.Run("a good token whose file row cannot be read is a 500", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, the absence
		// of the ETag and Content-Range headers, that neither the token nor the
		// file's bytes reach the body, that the token reaches no log record, and the
		// operation the log names.
		t.Parallel()

		// The URL is issued before the damage, because Issue resolves the same file
		// row and would otherwise refuse it. What is under test is the second
		// resolution, at play time: internal/streaming flattens the sentinel out of
		// a media_file read that fails, precisely so that this cannot be rendered as
		// a 404 — an empty shelf where the truth is a broken index.
		logger, recorded := capturingLogger()
		fixture := seedPlayback(t, logger)

		rec := do(t, fixture.handler, http.MethodGet,
			"/api/v1/items/movie/"+fixture.movie.ID+"/stream-url")
		if rec.Code != http.StatusOK {
			t.Fatalf("createStreamUrl = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var issued gen.StreamUrl
		decodeJSON(t, rec, &issued)
		token := strings.TrimPrefix(issued.Url, "/stream/")

		// The movie table is left alone, so the token still resolves to a file
		// identifier and the read that fails is the one that turns that identifier
		// into a row.
		damageIndex(t, fixture.path, `DROP TABLE media_file`)

		played := do(t, fixture.handler, http.MethodGet, issued.Url)

		// 500 rather than the 403 a token that does not verify earns or the 404 a
		// file that has left the mount earns. All three are indistinguishable to a
		// client that only reads the status, which is why the branch is worth
		// pinning: a household whose index is broken should see the server report a
		// fault rather than tell them their library has gone.
		assertInternalError(t, played, recorded, "streamMedia")

		// Nothing of the file was written. Both headers are set by internal/streaming
		// only once it holds an open descriptor, so their absence is what proves the
		// refusal was raised before a byte of the body — which is the promise
		// StreamMedia's own documentation makes about every error it renders.
		for _, header := range []string{"ETag", "Content-Range"} {
			if value := played.Header().Get(header); value != "" {
				t.Errorf("the failure carries %s = %q, want the header absent: it is set from the "+
					"open file, and no file was opened", header, value)
			}
		}
		if body := played.Body.Bytes(); len(body) >= len(fixture.body) {
			t.Errorf("the failure body is %d bytes, want the error shape rather than the "+
				"%d-byte file", len(body), len(fixture.body))
		}

		// The URL that was issued is a bearer credential until it expires, and a 500
		// is the response most likely to be pasted into a bug report.
		if strings.Contains(played.Body.String(), token) {
			t.Errorf("the failure body echoes the stream token: %s", played.Body)
		}
		if record := recorded.String(); strings.Contains(record, token) {
			t.Errorf("a log record contains the stream token: %s", record)
		}
	})
}
