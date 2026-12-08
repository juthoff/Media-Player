// Tests for the paths through internal/api's five catalog operations that a
// working index never reaches: what listMovies, getMovie, listSeries, getSeries
// and getEpisode answer when a read behind them fails, and the two conversions
// in convert.go that no successful response in handlers_test.go happens to
// exercise.
//
// handlers_test.go is the subject's happy path and its 404s. This file is the
// rest of it, and it exists as a file of its own because the fixture is
// different in kind: every scenario below needs an index that answers one query
// and refuses the next, which handlers_test.go's helpers deliberately never
// build.
//
// How a read is made to fail is worth stating once, because it is not the way
// the rest of the package does it. auth_test.go and pairing_test.go cancel the
// request context, which works for them because the handler they are about to
// reach issues its first query with that context. It cannot work here. Every
// route in this file is behind the device credential, and the credential check
// runs the same context through the index first — so a cancelled one is refused
// by the middleware and the catalog handler never runs at all. It also could not
// distinguish the second query of a handler from its first, and four of the
// twelve rows below are about exactly that distinction: getEpisode has four
// reads in a row and answers 500 from each of them.
//
// So the index is damaged instead, over a second connection to the same file —
// the mechanism pairing_test.go's duplicateUserCode already uses, applied to the
// catalog's tables. A table or a column that is no longer there is what a query
// meets after a half-applied migration or a corrupted page, it fails exactly the
// one statement that names it, and it leaves every other read in the request
// working: the credential check still authenticates, and the queries a handler
// runs before the damaged one still answer. That precision is the whole point,
// and it is why each row below names the damage it does and which read it is
// meant to break.
//
// Package api_test, like the rest of the HTTP-level tests here: every scenario
// drives the real handler and the whole middleware chain through httptest, and
// asserts on what reached the wire.
//
// Failing reads — TestCatalogIndexFailures. One row per read the five operations
// issue, twelve in all:
//  1. a film listing whose table has gone — checks: the status code, Error.Code,
//     Error.Details, the absence of `items` and `total`, and the operation the
//     log names
//  2. a series listing whose table has gone — checks: the same, for `items` and
//     `total`
//  3. a film whose own row cannot be read — checks: the status code (500 rather
//     than the 404 the same route answers for an unknown identifier), Error.Code,
//     Error.Details, the absence of `title` and `mediaInfo`, that the requested
//     identifier is not echoed, and the operation the log names
//  4. a film whose media details cannot be read — checks: the same, with the
//     film's own row still readable
//  5. a film whose recorded position cannot be read — checks: the same, with the
//     film and its media details still readable
//  6. a series whose own row cannot be read — checks: as 3, for `title` and
//     `seasons`
//  7. a series whose seasons cannot be read — checks: as 6, with the series row
//     still readable
//  8. a series whose episodes cannot be read — checks: as 6, with the series and
//     its seasons still readable
//  9. an episode whose own row cannot be read — checks: as 3, for `seriesTitle`
//     and `mediaInfo`
//  10. an episode whose series cannot be read — checks: as 9, with the episode
//     row still readable
//  11. an episode whose media details cannot be read — checks: as 9, with the
//     episode and its series still readable
//  12. an episode whose recorded position cannot be read — checks: as 9, with
//     the episode, its series and its media details still readable
//
// Conversions — TestCatalogConversions:
//  13. a title whose probe recorded nothing still carries the six required media
//     fields — checks: the status code, MediaInfo.Container, VideoCodec,
//     AudioCodec, DurationSeconds, Width and Height, that all six keys are on the
//     wire rather than omitted, MediaInfo.SizeBytes, Playable and
//     PlayabilityReason, the absence of `bitrateBps` and `faststart`, and that
//     `audioTracks` and `subtitleTracks` are on the wire as empty arrays
//  14. a finished run reports what each root contributed — checks: the number
//     and order of ScanReport.Libraries, and per entry LibraryId, Name, Type,
//     FilesSeen, FilesAdded, FilesUpdated, FilesRemoved and AmbiguousSeasons,
//     including its absence from the movie root's entry
//  15. a title's description is on its detail and off the listings — checks:
//     Movie.Description, Series.Description, Season.Description,
//     EpisodeSummary.Description and Episode.Description on the three detail
//     responses for rows that carry one, the absence of the `description` key
//     on a film that carries none, a nil EpisodeSummary.Description for an
//     episode that carries none, and the key's absence from every item of the
//     two list responses whatever the rows hold (#583)
//  16. a title's genres are on its detail and on the listings — checks: the
//     `genres` array on the film detail, on every listMovies item, on the
//     series detail and every listSeries item as the rollup of its episodes,
//     or its folder's tvshow.nfo genres when no episode carries any (#619), on
//     each EpisodeSummary and on the episode detail, and the key's absence
//     wherever the row carries none, rather than null or an empty array (#600)
//  17. a title's addedAt is on the listings, a series' its newest live
//     episode's — checks: the `addedAt` text of every listMovies and listSeries
//     item and of the film and series details, in RFC 3339: the film's own
//     first-indexed time; for a series, its newest live episode's, ignoring a
//     newer episode whose file is tombstoned, or the series' own time when it
//     has no episode row at all (#1313)
//
// Out of scope:
//   - The successful reads and the 404s of all five operations, which are
//     handlers_test.go's scenarios 1 to 10.
//   - The unmatched list and the truncation flag of a scan report, which are
//     handlers_test.go's scenarios 23 and 25. Only the per-root summaries are
//     converted here, because they are the part no other fixture builds.
//   - Authentication on the twelve failing rows. auth_test.go covers which
//     credential each route demands; the requests here carry it through the
//     harness, and what they are about is what a permitted caller is told when
//     the index will not answer.
//   - A read that fails for a reason other than a missing table or column — a
//     locked database, a short read, a cancelled context. internal/api treats
//     every one of them alike, as an error that is not storage.ErrNotFound, and
//     the branch is the same one; producing a second flavour of it would assert
//     nothing further about this package.
package api_test

import (
	"database/sql"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// catalog is a seeded library together with the handler that serves it: one
// film with a position recorded against it, and one series with a season, an
// episode and a position of its own.
//
// Both title kinds in one fixture rather than one per scenario, because the
// twelve rows below differ only in what they damage and what they then ask for
// — and a fixture that held only what a row needed would let a row that damaged
// the wrong table still pass.
type catalog struct {
	// handler is the server's real handler, credentials included.
	handler http.Handler
	// path is the index file, which is what damageIndex opens a second
	// connection to.
	path string
	// movie is the seeded film.
	movie library.Movie
	// series is the seeded series.
	series library.Series
	// episode is the seeded episode of that series.
	episode library.Episode
}

// seedCatalog builds a handler over a freshly migrated index and writes one
// film and one series into it, logging through logger.
//
// The index is opened with openIndexAt rather than openIndex because the
// scenarios need its path: the damage is applied over a second connection to
// the same file, and there is no other way to reach it.
func seedCatalog(t *testing.T, logger *slog.Logger) catalog {
	t.Helper()

	db, path := openIndexAt(t)
	handler := newHandler(t, api.Options{DB: db, Logger: logger})

	films := seedRoot(t, db, "Filme", library.TypeMovie)
	movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
	seedProgress(t, db, library.ItemMovie, movie.ID, 1830.25, false)

	serien := seedRoot(t, db, "Serien", library.TypeSeries)
	series := seedSeries(t, db, serien, "Dark")
	season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
	episode := seedEpisode(t, db, serien, season, library.Episode{
		EpisodeNumber: 1, Title: "Geheimnisse",
	})
	seedProgress(t, db, library.ItemEpisode, episode.ID, 600, false)

	return catalog{handler: handler, path: path, movie: movie, series: series, episode: episode}
}

// damageIndex applies schema changes to an already-open index over a second
// connection to the same file.
//
// It is how a scenario makes exactly one of a handler's reads fail. The server's
// own pools cannot do it — the reader is opened query_only and the writer is
// only reachable through the repositories — so this opens its own connection,
// the way pairing_test.go's duplicateUserCode does and for the same reason: the
// state under test is one internal/storage will not produce.
//
// foreign_keys is left at SQLite's default of off, which is deliberate and is
// the whole reason a DROP TABLE here is surgical. With them on, dropping
// media_file would cascade into movie and episode and take the rows a scenario
// still needs to be readable; with them off, the table named is the only thing
// that goes.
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

// TestCatalogIndexFailures checks what the five catalog operations answer when
// one of the reads behind them cannot be served. See the file header for the
// scenario list.
func TestCatalogIndexFailures(t *testing.T) {
	t.Parallel()

	// One row per read the five operations issue. The damage is chosen to break
	// that read and no earlier one, which is what makes a row about the branch it
	// names rather than about the first branch in the handler: getSeries reads its
	// own row with a count(*) over season and episode, so breaking its second read
	// means removing a column only the season listing selects, not the table the
	// first read counts.
	tests := []struct {
		name string
		// damage is the schema surgery that makes the read under test fail.
		damage []string
		// target is the request path, built from the seeded fixture.
		target func(catalog) string
		// operation is the contract's operationId, which internalError records so
		// an operator reading a 500 knows which handler produced it.
		operation string
		// absent are the keys a successful answer would have carried and a failure
		// may not: a 500 that still carried half a body is a client rendering a
		// title that was never read.
		absent []string
		// echoed is the identifier the request named, which the error body may not
		// repeat. Nil for the two listings, which name none.
		echoed func(catalog) string
	}{
		{
			name:      "a film listing whose table has gone is a 500 rather than an empty library",
			damage:    []string{`DROP TABLE movie`},
			target:    func(catalog) string { return "/api/v1/movies" },
			operation: "listMovies",
			absent:    []string{"items", "total"},
		},
		{
			name:      "a series listing whose table has gone is a 500 rather than an empty library",
			damage:    []string{`DROP TABLE series`},
			target:    func(catalog) string { return "/api/v1/series" },
			operation: "listSeries",
			absent:    []string{"items", "total"},
		},
		{
			name:      "a film whose own row cannot be read is a 500, never a 404",
			damage:    []string{`DROP TABLE movie`},
			target:    func(c catalog) string { return "/api/v1/movies/" + c.movie.ID },
			operation: "getMovie",
			absent:    []string{"title", "mediaInfo"},
			echoed:    func(c catalog) string { return c.movie.ID },
		},
		{
			name:      "a film whose media details cannot be read is a 500",
			damage:    []string{`DROP TABLE media_file`},
			target:    func(c catalog) string { return "/api/v1/movies/" + c.movie.ID },
			operation: "getMovie",
			absent:    []string{"title", "mediaInfo"},
			echoed:    func(c catalog) string { return c.movie.ID },
		},
		{
			name:      "a film whose recorded position cannot be read is a 500",
			damage:    []string{`DROP TABLE progress`},
			target:    func(c catalog) string { return "/api/v1/movies/" + c.movie.ID },
			operation: "getMovie",
			absent:    []string{"title", "mediaInfo"},
			echoed:    func(c catalog) string { return c.movie.ID },
		},
		{
			name:      "a series whose own row cannot be read is a 500, never a 404",
			damage:    []string{`DROP TABLE series`},
			target:    func(c catalog) string { return "/api/v1/series/" + c.series.ID },
			operation: "getSeries",
			absent:    []string{"title", "seasons"},
			echoed:    func(c catalog) string { return c.series.ID },
		},
		{
			// The series row is read with a count(*) over season, which survives a
			// column going missing; the season listing selects folder_name, which does
			// not. That asymmetry is what puts the failure on the second read.
			name:      "a series whose seasons cannot be read is a 500",
			damage:    []string{`ALTER TABLE season DROP COLUMN folder_name`},
			target:    func(c catalog) string { return "/api/v1/series/" + c.series.ID },
			operation: "getSeries",
			absent:    []string{"title", "seasons"},
			echoed:    func(c catalog) string { return c.series.ID },
		},
		{
			// Same trick one read further along: the series row and the season
			// listing both count episodes without naming a column of one, and only
			// the episode listing selects title.
			name:      "a series whose episodes cannot be read is a 500",
			damage:    []string{`ALTER TABLE episode DROP COLUMN title`},
			target:    func(c catalog) string { return "/api/v1/series/" + c.series.ID },
			operation: "getSeries",
			absent:    []string{"title", "seasons"},
			echoed:    func(c catalog) string { return c.series.ID },
		},
		{
			name:      "an episode whose own row cannot be read is a 500, never a 404",
			damage:    []string{`DROP TABLE episode`},
			target:    func(c catalog) string { return "/api/v1/episodes/" + c.episode.ID },
			operation: "getEpisode",
			absent:    []string{"seriesTitle", "mediaInfo"},
			echoed:    func(c catalog) string { return c.episode.ID },
		},
		{
			name:      "an episode whose series cannot be read is a 500",
			damage:    []string{`DROP TABLE series`},
			target:    func(c catalog) string { return "/api/v1/episodes/" + c.episode.ID },
			operation: "getEpisode",
			absent:    []string{"seriesTitle", "mediaInfo"},
			echoed:    func(c catalog) string { return c.episode.ID },
		},
		{
			name:      "an episode whose media details cannot be read is a 500",
			damage:    []string{`DROP TABLE media_file`},
			target:    func(c catalog) string { return "/api/v1/episodes/" + c.episode.ID },
			operation: "getEpisode",
			absent:    []string{"seriesTitle", "mediaInfo"},
			echoed:    func(c catalog) string { return c.episode.ID },
		},
		{
			name:      "an episode whose recorded position cannot be read is a 500",
			damage:    []string{`DROP TABLE progress`},
			target:    func(c catalog) string { return "/api/v1/episodes/" + c.episode.ID },
			operation: "getEpisode",
			absent:    []string{"seriesTitle", "mediaInfo"},
			echoed:    func(c catalog) string { return c.episode.ID },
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
			fixture := seedCatalog(t, logger)
			damageIndex(t, fixture.path, tc.damage...)

			rec := do(t, fixture.handler, http.MethodGet, tc.target(fixture))

			// 500 with the code and no detail, and the cause in the log rather than
			// in the body: a wrapped storage error names tables, columns and
			// identifiers, all of which the contract keeps out of an error response.
			// For the three rows whose first read is the one that fails, this is also
			// the distinction that matters most — the same route answers 404 for an
			// identifier the index does not hold, and a client told 404 concludes the
			// title is gone rather than that the server could not look.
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

// TestCatalogConversions checks the two translations in convert.go that a
// library assembled by the scanner never produces. See the file header for the
// scenario list.
func TestCatalogConversions(t *testing.T) {
	t.Parallel()

	t.Run("a title whose probe recorded nothing still carries the six required media fields", func(t *testing.T) {
		// Attributes checked: the status code, MediaInfo.Container, VideoCodec,
		// AudioCodec, DurationSeconds, Width and Height, the presence of all six
		// keys on the wire, MediaInfo.SizeBytes, Playable and PlayabilityReason,
		// the absence of `bitrateBps` and `faststart`, and `audioTracks` and
		// `subtitleTracks` as empty arrays.
		t.Parallel()

		// Six fields the contract requires are nullable columns in the index,
		// because a probe that fails records whatever it managed to read. The
		// scanner drops the title for a file ffprobe refused, so this combination
		// should not reach a response — which is exactly why it is worth pinning:
		// the guard in the conversion is what stands between a row that is somehow
		// half probed and a nil dereference that would 500 a whole detail page.
		// This file is written straight through the repository rather than through
		// seedProbedFile, which fills every probe field in.
		db, _ := openIndexAt(t)
		handler := newHandler(t, api.Options{DB: db})
		films := seedRoot(t, db, "Filme", library.TypeMovie)

		file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:         films.ID,
			RelativePath:      "Unlesbar.mp4",
			SizeBytes:         4096,
			ModTime:           time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
			Playable:          false,
			PlayabilityReason: new("the probe recorded nothing about this file"),
		})
		if err != nil {
			t.Fatalf("indexing a file with no probe results: %v", err)
		}
		movie, err := db.Movies().Upsert(t.Context(), library.Movie{
			LibraryID:   films.ID,
			MediaFileID: file.ID,
			Title:       "Unlesbar",
		})
		if err != nil {
			t.Fatalf("writing the film that plays from it: %v", err)
		}

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a film with no probe results = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var body gen.Movie
		decodeJSON(t, rec, &body)

		info := body.MediaInfo
		if info.Container != "" || info.VideoCodec != "" || info.AudioCodec != "" {
			t.Errorf("MediaInfo codecs are %q/%q/%q, want three empty strings — nothing was probed",
				info.Container, info.VideoCodec, info.AudioCodec)
		}
		if info.DurationSeconds != 0 || info.Width != 0 || info.Height != 0 {
			t.Errorf("MediaInfo is %v seconds at %dx%d, want zeroes",
				info.DurationSeconds, info.Width, info.Height)
		}

		// A required field has to be on the wire whatever its value: a client
		// generated from the contract has no branch for a missing one, so the
		// fallback is what keeps an unprobed row decodable rather than fatal.
		object := decodeObject(t, rec)
		media, isObject := object["mediaInfo"].(map[string]any)
		if !isObject {
			t.Fatalf("mediaInfo is %#v, want an object", object["mediaInfo"])
		}
		for _, key := range []string{
			"container", "videoCodec", "audioCodec", "durationSeconds", "width", "height",
		} {
			if _, present := media[key]; !present {
				t.Errorf("mediaInfo omits the required key %q for a file nothing was read from: %v",
					key, media)
			}
		}
		// The two track lists are required too, and a file nothing was read from
		// has no tracks recorded: the lists are empty arrays, never null — a nil
		// slice's encoding — and never omitted.
		for _, key := range []string{"audioTracks", "subtitleTracks"} {
			tracks, isArray := media[key].([]any)
			if !isArray {
				t.Errorf("mediaInfo[%q] is %#v for a file nothing was read from, want an empty array",
					key, media[key])
				continue
			}
			if len(tracks) != 0 {
				t.Errorf("mediaInfo[%q] holds %d tracks for a file nothing was read from, want none",
					key, len(tracks))
			}
		}

		// What the index does hold is still reported, and the two genuinely
		// optional fields are still omitted rather than sent as zeroes — a
		// bitrate of 0 would be a fact the server never learned.
		if info.SizeBytes == nil || *info.SizeBytes != 4096 {
			t.Errorf("MediaInfo.SizeBytes = %v, want 4096 — the size comes from the stat, not "+
				"from the probe", info.SizeBytes)
		}
		if info.Playable {
			t.Error("MediaInfo.Playable = true for a file no probe succeeded on")
		}
		if info.PlayabilityReason == nil || *info.PlayabilityReason == "" {
			t.Errorf("MediaInfo.PlayabilityReason = %v, want the recorded reason",
				info.PlayabilityReason)
		}
		for _, key := range []string{"bitrateBps", "faststart"} {
			if value, present := media[key]; present {
				t.Errorf("mediaInfo carries %s = %v, want it omitted", key, value)
			}
		}
	})

	t.Run("a title's description is on its detail and off the listings", func(t *testing.T) {
		// Attributes checked: Movie.Description, Series.Description,
		// Season.Description, EpisodeSummary.Description and Episode.Description
		// as decoded, the presence of the `description` key on the wire for a row
		// that carries one and its absence for a row that does not, and its
		// absence from every item of listMovies and listSeries.
		t.Parallel()

		db, _ := openIndexAt(t)
		handler := newHandler(t, api.Options{DB: db})
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", library.TypeSeries)

		described := seedMovie(t, db, films, library.Movie{
			Title:       "Der dritte Mann",
			Description: new("Holly Martins kommt nach Wien."),
		})
		bare := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})

		series, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID:   shows.ID,
			FolderName:  "Dark",
			Title:       "Dark",
			Description: new("Ein Kind verschwindet in Winden."),
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}
		season, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID:      series.ID,
			Number:        1,
			FolderName:    "Staffel 01",
			NumberingMode: library.NumberingSeasonRelative,
			Description:   new("Der erste Zyklus."),
		})
		if err != nil {
			t.Fatalf("writing the season: %v", err)
		}
		pilot := seedEpisode(t, db, shows, season, library.Episode{
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
			Description: new("Ein Junge verschwindet im Wald."),
		})
		seedEpisode(t, db, shows, season, library.Episode{
			SeasonNumber: 1, EpisodeNumber: 2, Title: "Lügen",
		})

		// The film detail carries the text, decoded and on the wire.
		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+described.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the described film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var movie gen.Movie
		decodeJSON(t, rec, &movie)
		if movie.Description == nil || *movie.Description != "Holly Martins kommt nach Wien." {
			t.Errorf("Movie.Description = %v, want the stored plot", movie.Description)
		}

		// A film with none omits the key rather than sending null or an empty
		// string: the contract makes it optional, and a client's "has a plot"
		// test is the key's presence.
		rec = do(t, handler, http.MethodGet, "/api/v1/movies/"+bare.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the bare film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if value, present := decodeObject(t, rec)["description"]; present {
			t.Errorf("the bare film carries description = %v, want the key omitted", value)
		}

		// The series detail carries it at all three levels.
		rec = do(t, handler, http.MethodGet, "/api/v1/series/"+series.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var detail gen.Series
		decodeJSON(t, rec, &detail)
		if detail.Description == nil || *detail.Description != "Ein Kind verschwindet in Winden." {
			t.Errorf("Series.Description = %v, want the stored plot", detail.Description)
		}
		if len(detail.Seasons) != 1 {
			t.Fatalf("the series carries %d seasons, want 1", len(detail.Seasons))
		}
		if got := detail.Seasons[0].Description; got == nil || *got != "Der erste Zyklus." {
			t.Errorf("Season.Description = %v, want the stored plot", got)
		}
		if len(detail.Seasons[0].Episodes) != 2 {
			t.Fatalf("the season carries %d episodes, want 2", len(detail.Seasons[0].Episodes))
		}
		if got := detail.Seasons[0].Episodes[0].Description; got == nil || *got != "Ein Junge verschwindet im Wald." {
			t.Errorf("EpisodeSummary.Description = %v, want the stored plot", got)
		}
		if got := detail.Seasons[0].Episodes[1].Description; got != nil {
			t.Errorf("EpisodeSummary.Description = %q for an episode with none, want nil", *got)
		}

		// The episode detail inherits the summary's field through the contract's
		// allOf, so it has to carry the same text the season listing does.
		rec = do(t, handler, http.MethodGet, "/api/v1/episodes/"+pilot.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the episode = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var episode gen.Episode
		decodeJSON(t, rec, &episode)
		if episode.Description == nil || *episode.Description != "Ein Junge verschwindet im Wald." {
			t.Errorf("Episode.Description = %v, want the stored plot", episode.Description)
		}

		// Neither listing carries it, whatever the rows hold: the contract keeps
		// the summaries small, and a plot per tile is the detail page's to fetch.
		for _, target := range []string{"/api/v1/movies", "/api/v1/series"} {
			rec = do(t, handler, http.MethodGet, target)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d (body: %s)", target, rec.Code, http.StatusOK, rec.Body)
			}
			items, isList := decodeObject(t, rec)["items"].([]any)
			if !isList || len(items) == 0 {
				t.Fatalf("GET %s returned no items to inspect: %s", target, rec.Body)
			}
			for _, item := range items {
				if value, present := item.(map[string]any)["description"]; present {
					t.Errorf("an item of %s carries description = %v, want the key absent from a listing",
						target, value)
				}
			}
		}
	})

	t.Run("a title's genres are on its detail and on the listings", func(t *testing.T) {
		// Attributes checked: the `genres` key of the film detail, the listMovies
		// items, the series detail, the listSeries items, each EpisodeSummary and
		// the episode detail — its value where the row carries genres, its absence
		// where it carries none.
		t.Parallel()

		db, _ := openIndexAt(t)
		handler := newHandler(t, api.Options{DB: db})
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", library.TypeSeries)

		tagged := seedMovie(t, db, films, library.Movie{Title: "Der dritte Mann", Genres: []string{"Film noir", "Thriller"}})
		bare := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})

		dark, err := db.Series().Upsert(t.Context(), library.Series{LibraryID: shows.ID, FolderName: "Dark", Title: "Dark"})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}
		season, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID: dark.ID, Number: 1, FolderName: "Staffel 01", NumberingMode: library.NumberingSeasonRelative,
		})
		if err != nil {
			t.Fatalf("writing the season: %v", err)
		}
		pilot := seedEpisode(t, db, shows, season, library.Episode{
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse", Genres: []string{"Mystery", "Drama"},
		})
		plain := seedEpisode(t, db, shows, season, library.Episode{SeasonNumber: 1, EpisodeNumber: 2, Title: "Lügen"})

		// genresOf reads the `genres` key of one decoded object: the strings when
		// it is an array, nil when it is absent, and a failure for anything else
		// — null or an empty array included, which the contract never sends.
		genresOf := func(what string, object map[string]any) []string {
			t.Helper()
			value, present := object["genres"]
			if !present {
				return nil
			}
			items, isArray := value.([]any)
			if !isArray || len(items) == 0 {
				t.Errorf("%s carries genres = %#v, want a non-empty array or no key at all", what, value)
				return nil
			}
			out := make([]string, 0, len(items))
			for _, item := range items {
				text, _ := item.(string)
				out = append(out, text)
			}
			return out
		}
		get := func(target string) map[string]any {
			t.Helper()
			rec := do(t, handler, http.MethodGet, target)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d (body: %s)", target, rec.Code, http.StatusOK, rec.Body)
			}
			return decodeObject(t, rec)
		}
		expect := func(what string, got, want []string) {
			t.Helper()
			if !slices.Equal(got, want) {
				t.Errorf("%s genres = %q, want %q", what, got, want)
			}
		}

		wantMovie := map[string][]string{tagged.ID: {"Film noir", "Thriller"}, bare.ID: nil}
		for id, want := range wantMovie {
			expect("the film detail "+id, genresOf("the film detail", get("/api/v1/movies/"+id)), want)
		}
		for _, item := range get("/api/v1/movies")["items"].([]any) {
			object := item.(map[string]any)
			id, _ := object["id"].(string)
			expect("the listMovies item "+id, genresOf("a listMovies item", object), wantMovie[id])
		}

		// Tatort's one episode carries nothing, so its folder's tvshow.nfo genres
		// speak for it (#619).
		tatort, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID: shows.ID, FolderName: "Tatort", Title: "Tatort", FolderGenres: []string{"Krimi"},
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}
		tatortSeason, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID: tatort.ID, Number: 1, FolderName: "Staffel 01", NumberingMode: library.NumberingSeasonRelative,
		})
		if err != nil {
			t.Fatalf("writing the season: %v", err)
		}
		seedEpisode(t, db, shows, tatortSeason, library.Episode{SeasonNumber: 1, EpisodeNumber: 1, Title: "Taxi nach Leipzig"})

		// Dark's genres are its episodes', rolled up; Tatort's are its folder's.
		wantSeries := map[string][]string{dark.ID: {"Drama", "Mystery"}, tatort.ID: {"Krimi"}}
		for id, want := range wantSeries {
			expect("the series detail "+id, genresOf("the series detail", get("/api/v1/series/"+id)), want)
		}
		listed := get("/api/v1/series")["items"].([]any)
		if len(listed) != len(wantSeries) {
			t.Fatalf("listSeries returned %d items, want %d", len(listed), len(wantSeries))
		}
		for _, item := range listed {
			object := item.(map[string]any)
			id, _ := object["id"].(string)
			expect("the listSeries item "+id, genresOf("a listSeries item", object), wantSeries[id])
		}
		detail := get("/api/v1/series/" + dark.ID)

		wantEpisode := map[string][]string{pilot.ID: {"Mystery", "Drama"}, plain.ID: nil}
		seasons := detail["seasons"].([]any)
		for _, item := range seasons[0].(map[string]any)["episodes"].([]any) {
			object := item.(map[string]any)
			id, _ := object["id"].(string)
			expect("the EpisodeSummary "+id, genresOf("an EpisodeSummary", object), wantEpisode[id])
		}
		for id, want := range wantEpisode {
			expect("the episode detail "+id, genresOf("the episode detail", get("/api/v1/episodes/"+id)), want)
		}
	})

	t.Run("a title's addedAt is on the listings, a series' its newest live episode's", func(t *testing.T) {
		// Attributes checked: the `addedAt` key of every listMovies and listSeries
		// item and of the film and series details, as the exact RFC 3339 text on
		// the wire — the film's own first-indexed time, and for a series the time
		// its newest live episode was first indexed, ignoring a tombstoned newer
		// one, or the series' own time when it has no episode row at all.
		t.Parallel()

		db, path := openIndexAt(t)
		handler := newHandler(t, api.Options{DB: db})
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", library.TypeSeries)

		casablanca := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		dark := seedSeries(t, db, shows, "Dark")
		season := seedSeason(t, db, dark, 1, library.NumberingSeasonRelative)
		pilot := seedEpisode(t, db, shows, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
		latest := seedEpisode(t, db, shows, season, library.Episode{EpisodeNumber: 2, Title: "Lügen"})
		vanished := seedEpisode(t, db, shows, season, library.Episode{EpisodeNumber: 3, Title: "Erinnerungen"})
		empty := seedSeries(t, db, shows, "Leer")

		// Every row is written within the same second, so the times a scenario can
		// tell apart are set over a second connection — damageIndex's, used here
		// to stage timestamps rather than to break a read. The vanished episode is
		// the newest, and its file is tombstoned, so it may not count.
		damageIndex(t, path,
			`UPDATE movie SET added_at = '2026-04-02T10:30:00Z'`,
			`UPDATE series SET added_at = '2026-01-01T08:00:00Z'`,
			`UPDATE episode SET added_at = '2026-02-01T08:00:00Z' WHERE id = '`+pilot.ID+`'`,
			`UPDATE episode SET added_at = '2026-06-15T21:45:00Z' WHERE id = '`+latest.ID+`'`,
			`UPDATE episode SET added_at = '2026-09-01T08:00:00Z' WHERE id = '`+vanished.ID+`'`,
			`UPDATE media_file SET deleted_at = '2026-09-02T08:00:00Z' WHERE id = '`+vanished.MediaFileID+`'`,
		)

		get := func(target string) map[string]any {
			t.Helper()
			rec := do(t, handler, http.MethodGet, target)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d (body: %s)", target, rec.Code, http.StatusOK, rec.Body)
			}
			return decodeObject(t, rec)
		}
		// expect compares the raw `addedAt` text, so a field sent in another
		// layout or zone — still a valid date-time, but not what is stored — fails.
		expect := func(what string, object map[string]any, want string) {
			t.Helper()
			if got, present := object["addedAt"]; !present || got != want {
				t.Errorf("%s addedAt = %#v (present %t), want %q", what, got, present, want)
			}
		}

		const movieAdded = "2026-04-02T10:30:00Z"
		movies := get("/api/v1/movies")["items"].([]any)
		if len(movies) != 1 {
			t.Fatalf("listMovies returned %d items, want 1", len(movies))
		}
		expect("the listMovies item", movies[0].(map[string]any), movieAdded)
		expect("the film detail", get("/api/v1/movies/"+casablanca.ID), movieAdded)

		wantSeries := map[string]string{dark.ID: "2026-06-15T21:45:00Z", empty.ID: "2026-01-01T08:00:00Z"}
		listed := get("/api/v1/series")["items"].([]any)
		if len(listed) != len(wantSeries) {
			t.Fatalf("listSeries returned %d items, want %d", len(listed), len(wantSeries))
		}
		for _, item := range listed {
			object := item.(map[string]any)
			id, _ := object["id"].(string)
			expect("the listSeries item "+id, object, wantSeries[id])
		}
		// The detail inherits the summary's field through the contract's allOf,
		// so it says the same thing the listing does.
		expect("the series detail", get("/api/v1/series/"+dark.ID), wantSeries[dark.ID])
	})

	t.Run("a finished run reports what each root contributed", func(t *testing.T) {
		// Attributes checked: the number and order of ScanReport.Libraries, and per
		// entry LibraryId, Name, Type, FilesSeen, FilesAdded, FilesUpdated,
		// FilesRemoved and AmbiguousSeasons, including its absence for a movie root.
		t.Parallel()

		// The per-root summaries are what turn a scan report from a number into
		// something a household can act on: they say which root the additions and
		// removals happened under, and which root has seasons the scanner could not
		// classify. A stub scanner rather than a real run, for the reason
		// api.Scanner exists — reaching this state through the real one would mean
		// two mounted roots and an ffprobe.
		startedAt := time.Date(2026, 8, 16, 19, 0, 0, 0, time.UTC)
		finishedAt := startedAt.Add(4 * time.Minute)
		ambiguous := 2
		handler := newHandler(t, api.Options{Scanner: &stubScanner{current: scanner.Status{
			State:      scanner.StateCompleted,
			StartedAt:  &startedAt,
			FinishedAt: &finishedAt,
			Counts:     &scanner.Counts{FilesSeen: 412, FilesAdded: 3, FilesUpdated: 1, FilesRemoved: 2},
			Report: &scanner.Report{Libraries: []scanner.LibrarySummary{
				{
					LibraryID:    "lib_filme",
					Name:         "Filme",
					Type:         library.TypeMovie,
					FilesSeen:    120,
					FilesAdded:   1,
					FilesUpdated: 0,
					FilesRemoved: 2,
				},
				{
					LibraryID:        "lib_serien",
					Name:             "Serien",
					Type:             library.TypeSeries,
					FilesSeen:        292,
					FilesAdded:       2,
					FilesUpdated:     1,
					FilesRemoved:     0,
					AmbiguousSeasons: &ambiguous,
				},
			}},
		}}})

		rec := do(t, handler, http.MethodGet, "/api/v1/admin/scan/status")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/scan/status = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var status gen.ScanStatus
		decodeJSON(t, rec, &status)
		if status.Report == nil {
			t.Fatal("ScanStatus.Report is absent for a finished run")
		}
		if len(status.Report.Libraries) != 2 {
			t.Fatalf("the report holds %d roots, want 2 (body: %s)",
				len(status.Report.Libraries), rec.Body)
		}

		// The scanner orders the summaries by root name and the conversion copies
		// them in order, so two scans of the same collection report alike.
		films := status.Report.Libraries[0]
		if films.LibraryId != "lib_filme" || films.Name != "Filme" {
			t.Errorf("the first root is %q named %q, want lib_filme named Filme",
				films.LibraryId, films.Name)
		}
		if films.Type != gen.LibraryTypeMovie {
			t.Errorf("LibraryScanSummary.Type = %q, want %q", films.Type, gen.LibraryTypeMovie)
		}
		if films.FilesSeen != 120 || films.FilesAdded != 1 || films.FilesUpdated != 0 || films.FilesRemoved != 2 {
			t.Errorf("the movie root reports seen/added/updated/removed = %d/%d/%d/%d, want 120/1/0/2",
				films.FilesSeen, films.FilesAdded, films.FilesUpdated, films.FilesRemoved)
		}

		serien := status.Report.Libraries[1]
		if serien.LibraryId != "lib_serien" || serien.Name != "Serien" {
			t.Errorf("the second root is %q named %q, want lib_serien named Serien",
				serien.LibraryId, serien.Name)
		}
		if serien.Type != gen.LibraryTypeSeries {
			t.Errorf("LibraryScanSummary.Type = %q, want %q", serien.Type, gen.LibraryTypeSeries)
		}
		if serien.FilesSeen != 292 || serien.FilesAdded != 2 || serien.FilesUpdated != 1 || serien.FilesRemoved != 0 {
			t.Errorf("the series root reports seen/added/updated/removed = %d/%d/%d/%d, want 292/2/1/0",
				serien.FilesSeen, serien.FilesAdded, serien.FilesUpdated, serien.FilesRemoved)
		}
		if serien.AmbiguousSeasons == nil || *serien.AmbiguousSeasons != 2 {
			t.Errorf("LibraryScanSummary.AmbiguousSeasons = %v, want 2 — it is the prompt to set "+
				"the numbering mode in configuration", serien.AmbiguousSeasons)
		}

		// Asserted against the raw object: a movie root has no seasons to classify,
		// and the contract omits the field rather than sending a zero that would
		// read as "none were ambiguous".
		report, isObject := decodeObject(t, rec)["report"].(map[string]any)
		if !isObject {
			t.Fatalf("report is %#v, want an object", decodeObject(t, rec)["report"])
		}
		entries := arrayAt(t, report, "libraries")
		if len(entries) != 2 {
			t.Fatalf("report.libraries holds %d entries, want 2", len(entries))
		}
		if value, present := entries[0].(map[string]any)["ambiguousSeasons"]; present {
			t.Errorf("the movie root carries ambiguousSeasons = %v, want the key absent", value)
		}
		if got := entries[1].(map[string]any)["ambiguousSeasons"]; got != float64(2) {
			t.Errorf("the series root carries ambiguousSeasons = %v, want 2", got)
		}
	})
}
