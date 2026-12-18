// Tests for the nine operations internal/api serves against the index: the two
// listings, the three detail responses, continue-watching, the progress write
// and the two admin scan operations.
//
// Every scenario drives the real handler through httptest and a real, migrated
// SQLite index in a t.TempDir(), seeded through the same repositories the
// scanner writes with. Nothing is mocked below the handler: these operations are
// a query and a conversion with no logic in between, so a fake repository would
// only prove that the fake returned what the test put into it. What is worth
// pinning is the shape that reaches the wire — which fields are present, which
// are omitted, and what order a list comes back in — and that only exists once
// a row has been through SQLite.
//
// The scanner is the exception and is a stub, because every branch the two admin
// handlers have is a sentinel Start returns; api.Scanner exists so that reaching
// them needs neither a mount nor an ffprobe.
//
// One file rather than four beside movies.go, series.go, progress.go and
// scan.go: the seeding helpers are shared by all of them, and a series with
// progress recorded against one of its episodes is one fixture, not two.
//
// The harness — newHandler, do, decodeJSON, openIndex and the scanner stub —
// lives in api_test.go.
//
// Films — TestMovieHandlers:
//  1. an index with no films answers with an empty array — checks: the status
//     code, the whole body, and that `items` decodes as an array rather than
//     null
//  2. films come back ordered by title — checks: the order of
//     MovieSummary.Title, Total against len(Items), and Id, LibraryId, Year,
//     DurationSeconds and ImageId, including a row that omits the thumbnail
//  3. a film carries what was probed from its file — checks: Movie.Id, Title,
//     Year, DurationSeconds and AddedAt, all eleven fields of MediaInfo, and the
//     absence of the `progress` key
//  4. a film carries a position once one has been recorded — checks:
//     Progress.ItemType, ItemId, PositionSeconds, DurationSeconds and Completed
//  5. a film the index does not hold is a 404 that does not echo the identifier
//     — checks: the status code, Error.Code, Error.Details, and that the
//     requested identifier appears nowhere in the body
//
// Series — TestSeriesHandlers:
//  6. series come back ordered by title with the counts they actually have —
//     checks: the empty-index body, the order of SeriesSummary.Title, Id,
//     SeasonCount, EpisodeCount and Total
//  7. a series serves its seasons and episodes in the order the contract
//     requires — checks: Season.Number, SeriesId, NumberingMode and
//     EpisodeCount; EpisodeSummary.EpisodeNumber, AbsoluteNumber, SeasonNumber
//     and Title within a season-relative season and within an absolutely
//     numbered one whose rows were written in neither order; that a season with
//     no episodes still carries an array; and Series.SeasonCount and
//     EpisodeCount
//  8. a series the index does not hold is a 404 — checks: the status code and
//     Error.Code
//  9. an episode carries its series title and its media details — checks:
//     Episode.SeriesTitle, SeriesId, SeasonId, SeasonNumber, EpisodeNumber,
//     AbsoluteNumber and Title, MediaInfo.Container and DurationSeconds, and
//     Progress
//  10. an episode the index does not hold is a 404 — checks: the status code and
//     Error.Code
//  37. a series' episodes carry the positions recorded in them — checks:
//     EpisodeSummary.Progress ItemType, ItemId, PositionSeconds and Completed
//     on a part-watched and on a finished episode, and the absence of the
//     `progress` key on an untouched one (#1329)
//
// Progress — TestProgressHandlers:
//  11. nothing started answers with an empty array — checks: the status code and
//     the whole body
//  12. continue-watching is the unfinished titles, most recent first — checks:
//     the order of ContinueWatchingItem.ItemId; ItemType, Title, SeriesTitle,
//     SeasonNumber, EpisodeNumber, PositionSeconds, DurationSeconds and
//     UpdatedAt per row; Total; and the absence of both the finished title and
//     the one whose row has been deleted
//  13. a position is stored and the last write wins — checks: the status code,
//     Progress.ItemType, ItemId, PositionSeconds, DurationSeconds and UpdatedAt,
//     and the position read back through getMovie after a second write
//  14. the server decides completion unless the client does — checks:
//     Progress.Completed for four positions around the threshold and for an
//     explicit verdict either way
//  15. a completing write takes the title out of continue-watching — checks:
//     the identifiers listContinueWatching returns before and after
//  16. a progress write the server will not act on is refused — checks, per
//     row: the status code, Error.Code and Error.Details; and that no refused
//     write left a position behind
//  17. a position against a title the index does not hold is a 404 — checks: the
//     status code, Error.Code, and that the identifier is not echoed
//  38. a write sampled before the stored one is answered with the stored
//     position — checks, for a newer sample, a late older one and a newer one
//     again: the status code, Progress.PositionSeconds, and the position read
//     back through getMovie (#1388)
//  39. a writtenAt is read only when it is a date-time from 1970 on — checks,
//     per value: the status code, Error.Code when refused, and whether a
//     position was stored; two RFC 3339 forms and the first moment of 1970 are
//     accepted, a word, a bare date, an impossible month, an empty string, a
//     number, a time before 1970 and one before year 1 in UTC are refused
//     (#1388)
//  40. an episode names its series and its season's cover, and a film omits
//     both — checks: the `seriesId` and `seasonImageId` of the episode row on
//     the wire, and that the film row carries neither key (#54)
//  41. a finished episode puts the next one in continue-watching at position 0
//     — checks: the one row's `itemId`, that `positionSeconds` is on the wire
//     as 0, `durationSeconds`, `seriesId`, and Total (#54)
//
// Scanning — TestScanHandlers:
//  18. a request the scanner accepts is answered without waiting for it —
//     checks, per body: the status code, ScanStatus.State, and the LibraryIDs,
//     Full and AllowEmptyRoot of the scanner.Request the handler passed on
//  19. a scan the scanner refuses is reported as the contract says — checks,
//     per sentinel: the status code, Error.Code, and that nothing from the
//     underlying error reaches the body
//  20. a scan request the server will not act on is refused — checks, per row:
//     the status code, Error.Code, Error.Details, that the scanner was never
//     asked, and that a list one short of the bound is accepted; the rows
//     include the destructive flag sent without the roots it applies to
//  21. an idle server reports no counters, no report and no error — checks:
//     ScanStatus.State and the absence of all ten optional keys
//  22. a run in flight reports its counters and where it has got to — checks:
//     State, the five counters, CurrentLibraryId, StartedAt, and the absence of
//     `report` and `finishedAt`
//  23. a finished run reports arrays even when it found nothing — checks:
//     State, FinishedAt, and that `report.libraries` and `report.unmatched`
//     decode as arrays rather than null
//  24. a failed run says why — checks: State and Error
//  25. a report that hit its cap says so, and the count stays the true total —
//     checks, per fixture: ScanReport.Truncated, that the `report.truncated` key
//     is on the wire in both of its states and carries the verdict the scanner
//     recorded, the length of `report.unmatched`, and ScanStatus.UnmatchedCount
//     against the run's own counter rather than against that length
//
// Request bodies — TestRequestBodyGuards. Every operation that takes one goes
// through the same reader, so its rules are asserted once against
// upsertProgress and startScan, and the declared-type rule against all seven:
//  26. a body past the limit is refused even though it would otherwise be
//     accepted — checks, on both operations: the status code, Error.Code, the
//     position stored afterwards, and the requests the scanner was handed
//  27. a refused body is never quoted back — checks, per body and per
//     operation: the status code, Error.Code, Error.Details, and that nothing
//     the request carried appears in the response
//  28. two documents in one body are refused and neither takes effect — checks,
//     on both operations: the status code, Error.Code, the position stored
//     afterwards, and the requests the scanner was handed
//  29. a body that is only whitespace means nothing was sent — checks:
//     startScan's status code, ScanStatus.State and the LibraryIDs, Full and
//     AllowEmptyRoot it passed on; and upsertProgress's status code,
//     Error.Code and Error.Details, and that no position was stored
//  30. a body that stops partway is refused by both operations — checks: the
//     status code, Error.Code, the position stored afterwards, and the requests
//     the scanner was handed
//  31. a body is read only when it is declared as JSON — checks, per
//     Content-Type and per body-reading operation (startPairing, claimPairing,
//     previewPairing, approvePairing, issuePairing, upsertProgress, startScan):
//     the status code, Error.Code when refused, and whether a stored position, a
//     scan request or an issued device followed
//  32. a scan body with nothing in it is no body whatever it is declared as —
//     checks, per body and Content-Type: the status code, ScanStatus.State, and
//     the LibraryIDs, Full and AllowEmptyRoot the scanner was handed; or, for a
//     stray brace, the refusal and that the scanner was never asked
//
// Track lists (#608) — in TestMovieHandlers and TestSeriesHandlers, asserted on
// the decoded wire object so that presence and absence of each key are what is
// checked:
//  33. a film lists its audio tracks in stream order with their verdicts —
//     checks, per entry of `mediaInfo.audioTracks`: index, codec, language,
//     title, channels, default, forced, playable and playabilityReason, the
//     absence of every optional key the index holds nothing for, and the order
//  34. a film lists its embedded subtitles, then its sidecars — checks, per
//     entry of `mediaInfo.subtitleTracks`: source, index, codec, language,
//     title, default, forced, hearingImpaired, id and unsupportedReason for a
//     converted, an unsupported and a pending embedded track and a forced and
//     an SDH sidecar; the order; the absence of `index` and `title` on a
//     sidecar; and that no sidecar's relative path appears anywhere in the body
//  35. a file probed before tracks were recorded answers empty track lists —
//     checks: that `audioTracks` and `subtitleTracks` are on the wire as `[]`,
//     not null and not absent
//  36. an episode carries its track lists — checks: the one audio track and the
//     one sidecar subtitle of an episode's file, field by field, and that the
//     sidecar's relative path is not in the body
//
// Out of scope:
//   - NaN and infinite positions, which upsertProgress guards against. JSON
//     cannot carry either, so nothing can reach that branch through a request;
//     the guard is there because the value is a float64 from an untrusted body.
//   - Storage failing mid-request, which every handler answers with a 500. The
//     index is embedded and a repository error needs a broken database rather
//     than a fixture, and errors.go already pins that an internal error's cause
//     stays in the log — asserted here for startScan, where a stub can produce
//     one.
//   - Authentication on the two admin operations, and on the nine below it.
//     auth_test.go covers which credential each route demands; the requests here
//     carry it through the harness and are about what a permitted caller gets.
package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// defaultRuntime is the runtime a seeded title carries when a scenario does not
// care what it is. 5400 seconds is an hour and a half, so the 95% completion
// threshold lands on 5130 rather than on a value that reads as arbitrary.
const defaultRuntime = 5400.0

// maxScanLibrariesInContract is the maxItems the contract puts on
// ScanRequest.libraryIds. It is restated here because the handler's own
// constant is unexported and these scenarios assert from outside the package —
// which is the point: a limit only one of the two knows about is not a limit
// the contract describes.
const maxScanLibrariesInContract = 64

// serverMaxRequestBody is the largest JSON body any body-taking operation
// accepts. Unlike the bound above it is the server's own choice rather than the
// contract's, and it is restated here because the package's constant is
// unexported. The bodies built from it go comfortably past it rather than one
// byte over: what is under test is that a bound exists at all, since the
// decoder reads a whole value into memory before it looks at a single field.
const serverMaxRequestBody = 64 << 10

// newIndexedHandler builds a handler over an empty index and returns both, so a
// scenario can seed what it is about to request.
func newIndexedHandler(t *testing.T) (http.Handler, *storage.DB) {
	t.Helper()

	db := openIndex(t)
	return newHandler(t, api.Options{DB: db}), db
}

// send delivers one request with a body through a handler and returns the
// recorded response. A body is declared as JSON, as every client of this API
// declares it, and an empty one is declared as nothing. do covers the requests
// that carry none.
func send(t *testing.T, handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	return sendTyped(t, handler, method, target, body, bodyContentType(body))
}

// sendTyped delivers one request with a body declared as contentType, carrying
// whatever credential its target requires. An empty contentType sends the body
// with no Content-Type header at all.
//
// It is send with the one thing a client could get wrong about a body that
// still decodes: what it says the body is.
func sendTyped(t *testing.T, handler http.Handler, method, target, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newRequest(handler, method, target, body, contentType))
	return rec
}

// sendAs sends one request with a body, presenting exactly the credential it is
// given rather than the one its target would normally carry. The body is
// declared as JSON whenever there is one.
func sendAs(t *testing.T, handler http.Handler, method, target, body, authorization string) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(method, target, body, bodyContentType(body))
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// decodeObject parses a response body as a bare JSON object.
//
// It is how the scenarios assert on presence rather than on value: a pointer
// field decodes to nil for both "absent" and "null", and the contract
// distinguishes them — an omitted duration means "not probed" where a null one
// would be a field the server sent. The same applies to a required array, which
// must never arrive as null.
func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var body map[string]any
	decodeJSON(t, rec, &body)
	return body
}

// arrayAt returns the array stored under key, failing the test when the value is
// anything else — a JSON null included, which is what a nil Go slice encodes as
// and what no required array in the contract may be.
func arrayAt(t *testing.T, object map[string]any, key string) []any {
	t.Helper()

	array, isArray := object[key].([]any)
	if !isArray {
		t.Fatalf("%q is %#v, want an array: every list the contract declares is required, and a "+
			"nil slice encodes as null", key, object[key])
	}
	return array
}

// seedRoot reconciles one library root into the index, at a path that does not
// exist.
//
// Nothing here reads the mount: these scenarios serve metadata out of the index,
// and a path that cannot be opened is a fair description of the machine a unit
// test runs on. A scenario that does need a file behind the root asks for one
// with seedRootAt.
func seedRoot(t *testing.T, db *storage.DB, name string, kind library.Type) library.Library {
	t.Helper()

	return seedRootAt(t, db, name, kind, "/media/"+strings.ToLower(name))
}

// seedRootAt reconciles one library root into the index at a given path.
func seedRootAt(t *testing.T, db *storage.DB, name string, kind library.Type, path string) library.Library {
	t.Helper()

	synced, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: name, Type: kind, Path: path},
	})
	if err != nil {
		t.Fatalf("seeding the library root %q: %v", name, err)
	}
	return synced[0]
}

// seedProbedFile indexes one file with the probe results a served title always
// carries.
//
// Every probe-derived field is set, because the scanner writes a title only for
// a file ffprobe read successfully — there is no served title whose media
// details are half empty — and because a detail response is where a nil would
// surface as a zero.
func seedProbedFile(t *testing.T, db *storage.DB, libraryID, relativePath string, duration float64) library.MediaFile {
	t.Helper()

	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:       libraryID,
		RelativePath:    relativePath,
		SizeBytes:       1_234_567_890,
		ModTime:         time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		Container:       new("mp4"),
		VideoCodec:      new("h264"),
		AudioCodec:      new("aac"),
		DurationSeconds: new(duration),
		Width:           new(1920),
		Height:          new(1080),
		BitrateBps:      new(int64(8_000_000)),
		Faststart:       new(true),
		Playable:        true,
		ProbedAt:        new(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatalf("indexing %q: %v", relativePath, err)
	}
	return stored
}

// seedMovie indexes a film and the file it plays from, filling in everything
// about the film that follows from the root it is under.
//
// A film with no runtime is given one, because the scanner copies the probed
// duration onto the title row and a film without one is not a film this server
// serves: upsertProgress has nothing to hold a position against.
func seedMovie(t *testing.T, db *storage.DB, root library.Library, movie library.Movie) library.Movie {
	t.Helper()

	if movie.DurationSeconds == nil {
		movie.DurationSeconds = new(defaultRuntime)
	}
	file := seedProbedFile(t, db, root.ID, movie.Title+".mp4", *movie.DurationSeconds)

	movie.LibraryID = root.ID
	movie.MediaFileID = file.ID
	stored, err := db.Movies().Upsert(t.Context(), movie)
	if err != nil {
		t.Fatalf("writing the movie %q: %v", movie.Title, err)
	}
	return stored
}

// seedSeries writes a series under a root, keyed on its folder.
func seedSeries(t *testing.T, db *storage.DB, root library.Library, title string) library.Series {
	t.Helper()

	stored, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID:  root.ID,
		FolderName: title,
		Title:      title,
	})
	if err != nil {
		t.Fatalf("writing the series %q: %v", title, err)
	}
	return stored
}

// seriesRowByID returns one series under a root by identifier, whether or not
// anything under it is currently playable.
//
// It exists because SeriesRepo.Get is a household-facing read and excludes a
// series with no live episode (#98), while a seeding helper needs the row as
// the table holds it. ListIncludingTombstoned is the same read the scanner
// makes, for the same reason.
func seriesRowByID(t *testing.T, db *storage.DB, libraryID, seriesID string) library.Series {
	t.Helper()

	all, err := db.Series().ListIncludingTombstoned(t.Context(), libraryID)
	if err != nil {
		t.Fatalf("reading the series under %q: %v", libraryID, err)
	}
	for _, series := range all {
		if series.ID == seriesID {
			return series
		}
	}
	t.Fatalf("the index holds no series %q under the root %q", seriesID, libraryID)
	return library.Series{}
}

// seedSeason writes a numbered season with its resolved numbering mode, which is
// what the scanner records once it has read the folder's episode numbers
// together.
func seedSeason(t *testing.T, db *storage.DB, series library.Series, number int, mode library.NumberingMode) library.Season {
	t.Helper()

	stored, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID:      series.ID,
		Number:        number,
		FolderName:    fmt.Sprintf("Staffel %02d", number),
		NumberingMode: mode,
	})
	if err != nil {
		t.Fatalf("writing season %d of %q: %v", number, series.Title, err)
	}
	return stored
}

// seedEpisode indexes a file and writes an episode playing from it.
//
// The file is named after the number as written on it — the absolute one where
// there is one — so that the order the files were indexed in is the order a
// directory listing would give, and not the order the response has to be in.
//
// The runtime is filled in for the reason seedMovie's is.
func seedEpisode(t *testing.T, db *storage.DB, root library.Library, season library.Season, episode library.Episode) library.Episode {
	t.Helper()

	if episode.DurationSeconds == nil {
		episode.DurationSeconds = new(defaultRuntime)
	}
	written := episode.EpisodeNumber
	if episode.AbsoluteNumber != nil {
		written = *episode.AbsoluteNumber
	}
	// The series folder is read back rather than passed in, so that the path is
	// the one the walk would have found and stays unique across two series that
	// number their episodes alike. A file's natural key is its root and its path.
	//
	// ListIncludingTombstoned rather than Series().Get, since issue #98:
	// SeriesRepo.Get now excludes a series with no episode whose media file is
	// live, which is exactly the state a series is in when this helper is
	// writing its first episode. The unfiltered listing is the scanner's own
	// read for the same reason — a series whose rows are not yet, or no longer,
	// playable still exists — and this helper is the same kind of writer.
	series := seriesRowByID(t, db, root.ID, season.SeriesID)
	file := seedProbedFile(t, db, root.ID,
		fmt.Sprintf("%s/%s/%03d %s.mp4", series.FolderName, season.FolderName, written, episode.Title),
		*episode.DurationSeconds)

	episode.SeriesID = season.SeriesID
	episode.SeasonID = season.ID
	episode.SeasonNumber = season.Number
	episode.MediaFileID = file.ID
	stored, err := storagetest.UpsertEpisode(t.Context(), db, episode)
	if err != nil {
		t.Fatalf("writing the episode %q: %v", episode.Title, err)
	}
	return stored
}

// seedProgress records a playback position for the household profile, which is
// the profile every request resolves to today.
func seedProgress(t *testing.T, db *storage.DB, itemType library.ItemType, itemID string, position float64, completed bool) library.Progress {
	t.Helper()

	stored, err := db.Progress().Upsert(t.Context(), library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        itemType,
		ItemID:          itemID,
		PositionSeconds: position,
		DurationSeconds: defaultRuntime,
		Completed:       completed,
	})
	if err != nil {
		t.Fatalf("recording progress against %q: %v", itemID, err)
	}
	return stored
}

// seedTracks records a probe's audio and embedded subtitle tracks against an
// already indexed file, and then the WebVTT conversion's result for every
// subtitle track that carries a WebVTTName.
//
// It goes through the same two writers a scan does, in the same order: the
// probe's write, which carries the track lists and never a WebVTT name, and the
// conversion's own batch, which names the cached file. A track whose
// UnsupportedReason is set keeps it from the probe's write, as a bitmap codec's
// verdict does. The file is read back and written again unchanged apart from
// its tracks, so its fingerprint does not move and nothing the probe wrote is
// cleared.
func seedTracks(t *testing.T, db *storage.DB, mediaFileID string, audio []library.AudioTrack, subtitles []library.SubtitleTrack) {
	t.Helper()

	file, err := db.MediaFiles().Get(t.Context(), mediaFileID)
	if err != nil {
		t.Fatalf("reading back the file %q: %v", mediaFileID, err)
	}
	file.AudioTracks, file.SubtitleTracks, file.TracksProbed = audio, subtitles, true
	if _, err := storagetest.UpsertMediaFile(t.Context(), db, file); err != nil {
		t.Fatalf("recording the tracks of %q: %v", file.RelativePath, err)
	}

	var conversions []library.TrackConversion
	for _, track := range subtitles {
		if track.WebVTTName != nil {
			conversions = append(conversions, library.TrackConversion{
				MediaFileID: mediaFileID, StreamIndex: track.Index, WebVTTName: track.WebVTTName,
			})
		}
	}
	if err := db.SubtitleTracks().RecordConversions(t.Context(), conversions); err != nil {
		t.Fatalf("recording the conversions of %q: %v", file.RelativePath, err)
	}

	// The fixture is checked before any scenario leans on it, so a seeding
	// mistake fails here rather than as a missing track in a response.
	stored, err := db.MediaFiles().GetWithTracks(t.Context(), mediaFileID)
	if err != nil {
		t.Fatalf("reading back the tracks of %q: %v", file.RelativePath, err)
	}
	if len(stored.AudioTracks) != len(audio) || len(stored.SubtitleTracks) != len(subtitles) {
		t.Fatalf("the index holds %d audio and %d subtitle tracks for %q, want %d and %d",
			len(stored.AudioTracks), len(stored.SubtitleTracks), file.RelativePath, len(audio), len(subtitles))
	}
	named := 0
	for _, track := range stored.SubtitleTracks {
		if track.WebVTTName != nil {
			named++
		}
	}
	if named != len(conversions) {
		t.Fatalf("the index names %d converted subtitle tracks for %q, want %d",
			named, file.RelativePath, len(conversions))
	}
}

// seedSidecars records subtitle files found beside an indexed file, through
// the discovery pass's writer, and then the conversion's result for each one
// that carries a WebVTTName or an UnsupportedReason — the two fields Apply
// clears rather than writes.
//
// The fingerprint every sidecar is given is fixed, because nothing here
// compares one; the scanner is what reads it. It is written into the caller's
// slice, so a scenario that reuses one sees the seeded size and time.
func seedSidecars(t *testing.T, db *storage.DB, sidecars []library.SidecarSubtitle) {
	t.Helper()

	var converted []library.SidecarSubtitle
	for i := range sidecars {
		sidecars[i].SizeBytes = 2048
		sidecars[i].ModTime = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
		if sidecars[i].WebVTTName != nil || sidecars[i].UnsupportedReason != nil {
			converted = append(converted, sidecars[i])
		}
	}
	if err := db.SidecarSubtitles().Apply(t.Context(), sidecars, nil); err != nil {
		t.Fatalf("recording sidecar subtitles: %v", err)
	}
	if err := db.SidecarSubtitles().RecordConversions(t.Context(), converted); err != nil {
		t.Fatalf("recording sidecar subtitle conversions: %v", err)
	}

	// As in seedTracks, the fixture is checked before a scenario leans on it.
	for _, sidecar := range sidecars {
		stored, err := db.SidecarSubtitles().ListByFile(t.Context(), sidecar.MediaFileID)
		if err != nil {
			t.Fatalf("reading back the sidecars of %q: %v", sidecar.MediaFileID, err)
		}
		found := false
		for _, row := range stored {
			if row.RelativePath == sidecar.RelativePath {
				found = (row.WebVTTName != nil) == (sidecar.WebVTTName != nil)
			}
		}
		if !found {
			t.Fatalf("the index does not hold the sidecar %q as seeded: %+v", sidecar.RelativePath, stored)
		}
	}
}

// mediaInfoTracks returns the track list stored under key in a detail
// response's `mediaInfo`, as the decoded wire objects, failing the test when
// either is missing or the list is anything but an array.
//
// Read from the wire rather than from a generated type, so that an optional
// key the server omitted and one it sent as null stay distinguishable, as the
// contract distinguishes them.
func mediaInfoTracks(t *testing.T, rec *httptest.ResponseRecorder, key string) []any {
	t.Helper()

	media, isObject := decodeObject(t, rec)["mediaInfo"].(map[string]any)
	if !isObject {
		t.Fatalf("mediaInfo is not an object in %s", rec.Body)
	}
	return arrayAt(t, media, key)
}

// assertWireTracks compares a decoded track list against the objects it
// should hold, entry by entry and key by key: a key the server omitted, a key
// it sent that the entry should not carry, and a value that differs are each
// reported on their own, with the entry's position.
//
// Numbers are float64 in want, which is what encoding/json decodes every JSON
// number into.
func assertWireTracks(t *testing.T, list string, got []any, want []map[string]any) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("%s holds %d entries, want %d: %v", list, len(got), len(want), got)
	}
	for i := range min(len(got), len(want)) {
		entry, isObject := got[i].(map[string]any)
		if !isObject {
			t.Errorf("%s[%d] is %#v, want an object", list, i, got[i])
			continue
		}
		for key, value := range want[i] {
			sent, present := entry[key]
			switch {
			case !present:
				t.Errorf("%s[%d] omits %q, want %#v", list, i, key, value)
			case !reflect.DeepEqual(sent, value):
				t.Errorf("%s[%d].%s = %#v, want %#v", list, i, key, sent, value)
			}
		}
		for key, sent := range entry {
			if _, expected := want[i][key]; !expected {
				t.Errorf("%s[%d] carries %q = %#v, want it omitted — the index holds nothing for "+
					"it, and an optional key is left out rather than sent empty", list, i, key, sent)
			}
		}
	}
}

// TestMovieHandlers checks listMovies and getMovie. See the file header for the
// scenario list.
func TestMovieHandlers(t *testing.T) {
	t.Parallel()

	t.Run("an index with no films answers with an empty array", func(t *testing.T) {
		// Attributes checked: the status code, that `items` is an array rather than
		// null, and `total`.
		t.Parallel()

		// A fresh install serves this before any scan has run, and the client
		// renders it. `items: null` would be a type error in three generated
		// clients at once for a state every deployment passes through.
		handler, _ := newIndexedHandler(t)

		rec := do(t, handler, http.MethodGet, "/api/v1/movies")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/movies = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if got, want := strings.TrimSpace(rec.Body.String()), `{"items":[],"total":0}`; got != want {
			t.Errorf("the body is %s, want %s", got, want)
		}
		if items := arrayAt(t, decodeObject(t, rec), "items"); len(items) != 0 {
			t.Errorf("items holds %d entries, want none", len(items))
		}
	})

	t.Run("films come back ordered by title", func(t *testing.T) {
		// Attributes checked: the order of MovieSummary.Title, Total against
		// len(Items), and Id, LibraryId, Year, DurationSeconds and ImageId.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)

		// Written in an order no listing should reproduce.
		seedMovie(t, db, films, library.Movie{Title: "Der Schuh des Manitu", Year: new(2001)})
		seedMovie(t, db, films, library.Movie{Title: "Casablanca", Year: new(1942)})
		avatar := seedMovie(t, db, films, library.Movie{
			Title:           "Avatar",
			Year:            new(2009),
			DurationSeconds: new(9360.5),
			ImageID:         new("img_avatar"),
		})

		rec := do(t, handler, http.MethodGet, "/api/v1/movies")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/movies = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var list gen.MovieList
		decodeJSON(t, rec, &list)

		titles := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			titles = append(titles, item.Title)
		}
		want := []string{"Avatar", "Casablanca", "Der Schuh des Manitu"}
		if strings.Join(titles, " | ") != strings.Join(want, " | ") {
			t.Fatalf("the listing is %v, want %v — the contract orders it by title, and the "+
				"client renders the tiles in the order they arrive", titles, want)
		}
		// The contract describes total as how many films are in the index, and this
		// listing is not paged, so anything else is a client showing a count that
		// disagrees with what is on the screen.
		if list.Total != len(list.Items) {
			t.Errorf("MovieList.Total = %d, want %d", list.Total, len(list.Items))
		}

		first := list.Items[0]
		if first.Id != avatar.ID {
			t.Errorf("MovieSummary.Id = %q, want %q", first.Id, avatar.ID)
		}
		if first.LibraryId != films.ID {
			t.Errorf("MovieSummary.LibraryId = %q, want %q", first.LibraryId, films.ID)
		}
		if first.Year == nil || *first.Year != 2009 {
			t.Errorf("MovieSummary.Year = %v, want 2009", first.Year)
		}
		if first.DurationSeconds == nil || *first.DurationSeconds != 9360.5 {
			t.Errorf("MovieSummary.DurationSeconds = %v, want 9360.5 — it is repeated onto the "+
				"summary so a tile needs no request of its own", first.DurationSeconds)
		}
		if first.ImageId == nil || *first.ImageId != "img_avatar" {
			t.Errorf("MovieSummary.ImageId = %v, want img_avatar", first.ImageId)
		}
		// A film with no thumbnail omits the field rather than sending null, which
		// is what the contract specifies and what every row says today, since no
		// scan generates thumbnails yet.
		if list.Items[1].ImageId != nil {
			t.Errorf("MovieSummary.ImageId = %v for a film with no thumbnail, want it omitted",
				list.Items[1].ImageId)
		}
	})

	t.Run("a film carries what was probed from its file", func(t *testing.T) {
		// Attributes checked: Movie.Id, Title, Year, DurationSeconds and AddedAt,
		// every field of MediaInfo, and the absence of the `progress` key.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{
			Title:           "Der Schuh des Manitu",
			Year:            new(2001),
			DurationSeconds: new(5432.5),
		})

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var body gen.Movie
		decodeJSON(t, rec, &body)

		if body.Id != movie.ID {
			t.Errorf("Movie.Id = %q, want %q", body.Id, movie.ID)
		}
		if body.Title != "Der Schuh des Manitu" {
			t.Errorf("Movie.Title = %q, want the indexed title", body.Title)
		}
		if body.Year == nil || *body.Year != 2001 {
			t.Errorf("Movie.Year = %v, want 2001", body.Year)
		}
		if body.DurationSeconds == nil || *body.DurationSeconds != 5432.5 {
			t.Errorf("Movie.DurationSeconds = %v, want 5432.5", body.DurationSeconds)
		}
		if body.AddedAt.IsZero() {
			t.Error("Movie.AddedAt is the zero time")
		}

		// The six required fields of mediaInfo are all nullable columns, and the
		// conversion guards each dereference. A zero here would be a wrong number
		// presented as a fact — 0x0 for a film that is 1920x1080.
		info := body.MediaInfo
		if info.Container != "mp4" || info.VideoCodec != "h264" || info.AudioCodec != "aac" {
			t.Errorf("MediaInfo codecs are %q/%q/%q, want mp4/h264/aac",
				info.Container, info.VideoCodec, info.AudioCodec)
		}
		if info.DurationSeconds != 5432.5 {
			t.Errorf("MediaInfo.DurationSeconds = %v, want 5432.5 — this one comes from the probe "+
				"rather than from the title row", info.DurationSeconds)
		}
		if info.Width != 1920 || info.Height != 1080 {
			t.Errorf("MediaInfo frame size = %dx%d, want 1920x1080", info.Width, info.Height)
		}
		if info.BitrateBps == nil || *info.BitrateBps != 8_000_000 {
			t.Errorf("MediaInfo.BitrateBps = %v, want 8000000", info.BitrateBps)
		}
		if info.SizeBytes == nil || *info.SizeBytes != 1_234_567_890 {
			t.Errorf("MediaInfo.SizeBytes = %v, want 1234567890", info.SizeBytes)
		}
		if info.Faststart == nil || !*info.Faststart {
			t.Errorf("MediaInfo.Faststart = %v, want true — it decides whether playback can begin "+
				"before the whole file is reachable", info.Faststart)
		}
		if !info.Playable {
			t.Error("MediaInfo.Playable = false for a film the scanner indexed")
		}
		if info.PlayabilityReason != nil {
			t.Errorf("MediaInfo.PlayabilityReason = %v, want nothing for a file that plays",
				info.PlayabilityReason)
		}

		// A film nobody has started omits progress rather than sending a position
		// of zero, which a client would render as a resume prompt at the beginning.
		if _, present := decodeObject(t, rec)["progress"]; present {
			t.Error("the response carries a progress key for a film nobody has started")
		}
	})

	t.Run("a film carries a position once one has been recorded", func(t *testing.T) {
		// Attributes checked: Progress.ItemType, ItemId, PositionSeconds,
		// DurationSeconds and Completed.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		seedProgress(t, db, library.ItemMovie, movie.ID, 1830.25, false)

		var body gen.Movie
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID), &body)

		if body.Progress == nil {
			t.Fatal("Movie.Progress is absent for a film with a recorded position")
		}
		if body.Progress.ItemType != gen.ItemTypeMovie {
			t.Errorf("Progress.ItemType = %q, want %q", body.Progress.ItemType, gen.ItemTypeMovie)
		}
		if body.Progress.ItemId != movie.ID {
			t.Errorf("Progress.ItemId = %q, want %q", body.Progress.ItemId, movie.ID)
		}
		if body.Progress.PositionSeconds != 1830.25 {
			t.Errorf("Progress.PositionSeconds = %v, want 1830.25", body.Progress.PositionSeconds)
		}
		if body.Progress.DurationSeconds != defaultRuntime {
			t.Errorf("Progress.DurationSeconds = %v, want %v — it is the runtime the position was "+
				"recorded against", body.Progress.DurationSeconds, defaultRuntime)
		}
		if body.Progress.Completed {
			t.Error("Progress.Completed = true for a position a third of the way in")
		}
	})

	t.Run("a film lists its audio tracks in stream order with their verdicts", func(t *testing.T) {
		// Attributes checked, per entry of mediaInfo.audioTracks: index, codec,
		// language, title, channels, default, forced, playable and
		// playabilityReason; the absence of every optional key the index holds
		// nothing for; and the order.
		t.Parallel()

		// Two tracks a German household meets on one file: the English original
		// the muxer marked default and the browser plays, and a German AC-3 dub it
		// cannot. The verdict is per track, so a client offers only the first —
		// and the file itself stays playable, which is ADR 0019's rule. Recorded
		// out of stream order, so the response's order is the index's and not the
		// order they were written.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		seedTracks(t, db, movie.MediaFileID, []library.AudioTrack{
			{
				Index: 2, Codec: new("ac3"), Language: new("de"), Title: new("Deutsch"),
				Channels: new(6), Playable: false,
				PlayabilityReason: new("audio codec ac3 is not supported for direct play"),
			},
			{
				Index: 1, Codec: new("aac"), Language: new("en"), Channels: new(2),
				Default: true, Playable: true,
			},
		}, nil)

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		assertWireTracks(t, "audioTracks", mediaInfoTracks(t, rec, "audioTracks"), []map[string]any{
			{
				"index": 1.0, "codec": "aac", "language": "en", "channels": 2.0,
				"default": true, "forced": false, "playable": true,
			},
			{
				"index": 2.0, "codec": "ac3", "language": "de", "title": "Deutsch", "channels": 6.0,
				"default": false, "forced": false, "playable": false,
				"playabilityReason": "audio codec ac3 is not supported for direct play",
			},
		})
	})

	t.Run("a film lists its embedded subtitles, then its sidecars", func(t *testing.T) {
		// Attributes checked, per entry of mediaInfo.subtitleTracks: source,
		// index, codec, language, title, default, forced, hearingImpaired, id and
		// unsupportedReason; the order; the absence of index and title on a
		// sidecar; and the absence of every sidecar's relative path from the body.
		t.Parallel()

		// One of each state the contract names. A converted mov_text track is
		// selectable and carries its WebVTT name as its id; a PGS track is a
		// bitmap the conversion cannot turn into text and says so; a subrip track
		// not converted yet carries neither, which is the pending state. Two
		// sidecars follow, a forced one already converted and an SDH one pending,
		// in path order whatever order they were found in. A sidecar has no stream
		// index and no title tag, so the keys are absent rather than zero, and its
		// relative path is a fact about the household's disk a client has no use
		// for.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		seedTracks(t, db, movie.MediaFileID, nil, []library.SubtitleTrack{
			{Index: 5, Codec: new("subrip"), Language: new("fr"), HearingImpaired: true},
			{
				Index: 4, Codec: new("hdmv_pgs_subtitle"), Language: new("de"), Forced: true,
				UnsupportedReason: new("subtitle codec hdmv_pgs_subtitle is a bitmap format"),
			},
			{
				Index: 3, Codec: new("mov_text"), Language: new("en"), Title: new("English"),
				Default: true, WebVTTName: new("sb_movtext3k8q"),
			},
		})
		const (
			sdhPath    = "Casablanca.en.sdh.srt"
			forcedPath = "Casablanca.en.forced.srt"
		)
		seedSidecars(t, db, []library.SidecarSubtitle{
			{
				MediaFileID: movie.MediaFileID, RelativePath: sdhPath, Codec: "subrip",
				Language: new("en"), HearingImpaired: true,
			},
			{
				MediaFileID: movie.MediaFileID, RelativePath: forcedPath, Codec: "subrip",
				Language: new("en"), Forced: true, WebVTTName: new("sb_forced7w2m"),
			},
		})

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		assertWireTracks(t, "subtitleTracks", mediaInfoTracks(t, rec, "subtitleTracks"), []map[string]any{
			{
				"source": "embedded", "index": 3.0, "codec": "mov_text", "language": "en",
				"title": "English", "default": true, "forced": false, "hearingImpaired": false,
				"id": "sb_movtext3k8q",
			},
			{
				"source": "embedded", "index": 4.0, "codec": "hdmv_pgs_subtitle", "language": "de",
				"default": false, "forced": true, "hearingImpaired": false,
				"unsupportedReason": "subtitle codec hdmv_pgs_subtitle is a bitmap format",
			},
			{
				"source": "embedded", "index": 5.0, "codec": "subrip", "language": "fr",
				"default": false, "forced": false, "hearingImpaired": true,
			},
			{
				"source": "sidecar", "codec": "subrip", "language": "en",
				"default": false, "forced": true, "hearingImpaired": false, "id": "sb_forced7w2m",
			},
			{
				"source": "sidecar", "codec": "subrip", "language": "en",
				"default": false, "forced": false, "hearingImpaired": true,
			},
		})
		for _, path := range []string{sdhPath, forcedPath} {
			if strings.Contains(rec.Body.String(), path) {
				t.Errorf("the response carries the sidecar's relative path %q: %s", path, rec.Body)
			}
		}
	})

	t.Run("a file probed before tracks were recorded answers empty track lists", func(t *testing.T) {
		// Attributes checked: that mediaInfo.audioTracks and
		// mediaInfo.subtitleTracks are on the wire as empty arrays, not null and
		// not absent.
		t.Parallel()

		// seedMovie writes the file without a track set, which is the state of
		// every row indexed before track storage existed until a full scan
		// re-probes it. Both lists are required, so a nil slice — null on the
		// wire — would be a type error in three generated clients.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		for _, want := range []string{`"audioTracks":[]`, `"subtitleTracks":[]`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("the body is %s, want it to carry %s", rec.Body, want)
			}
		}
		for _, key := range []string{"audioTracks", "subtitleTracks"} {
			if tracks := mediaInfoTracks(t, rec, key); len(tracks) != 0 {
				t.Errorf("mediaInfo.%s holds %d entries, want none", key, len(tracks))
			}
		}
	})

	t.Run("a film the index does not hold is a 404 that does not echo the identifier", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, and the
		// absence of the requested identifier from the body.
		t.Parallel()

		handler, _ := newIndexedHandler(t)

		// The identifier came from the caller. Reflecting it back is how an error
		// body becomes a way to probe what a server holds, and the contract forbids
		// a database identifier in one outright.
		const unknown = "mv_2f9c4d1e"
		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+unknown)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET an unknown film = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q — a client branches on the code, never on the "+
				"message", got, want)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %v, want nothing", *body.Details)
		}
		if strings.Contains(rec.Body.String(), unknown) {
			t.Errorf("the 404 body echoes the identifier that was asked for: %s", rec.Body)
		}
	})
}

// TestSeriesHandlers checks listSeries, getSeries and getEpisode. See the file
// header for the scenario list.
func TestSeriesHandlers(t *testing.T) {
	t.Parallel()

	t.Run("series come back ordered by title with the counts they actually have", func(t *testing.T) {
		// Attributes checked: the order of SeriesSummary.Title, SeasonCount,
		// EpisodeCount, Total, and the empty-index shape of `items`.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		// Synced before the first request, which is when the harness reads the
		// configured roots; a root with nothing under it still lists no series.
		root := seedRoot(t, db, "Serien", library.TypeSeries)

		empty := do(t, handler, http.MethodGet, "/api/v1/series")
		if got, want := strings.TrimSpace(empty.Body.String()), `{"items":[],"total":0}`; got != want {
			t.Errorf("an index with no series answers %s, want %s", got, want)
		}

		dark := seedSeries(t, db, root, "Dark")
		darkFirst := seedSeason(t, db, dark, 1, library.NumberingSeasonRelative)
		darkSecond := seedSeason(t, db, dark, 2, library.NumberingSeasonRelative)
		seedEpisode(t, db, root, darkFirst, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
		seedEpisode(t, db, root, darkSecond, library.Episode{EpisodeNumber: 1, Title: "Beginnings and Endings"})

		reiniger := seedSeries(t, db, root, "Der Tatortreiniger")
		reinigerFirst := seedSeason(t, db, reiniger, 1, library.NumberingSeasonRelative)
		seedEpisode(t, db, root, reinigerFirst, library.Episode{EpisodeNumber: 1, Title: "Der Fluch"})

		var list gen.SeriesList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/series"), &list)

		if len(list.Items) != 2 {
			t.Fatalf("the listing holds %d series, want 2", len(list.Items))
		}
		if list.Items[0].Title != "Dark" || list.Items[1].Title != "Der Tatortreiniger" {
			t.Errorf("the listing is %q then %q, want them ordered by title",
				list.Items[0].Title, list.Items[1].Title)
		}
		if list.Total != len(list.Items) {
			t.Errorf("SeriesList.Total = %d, want %d", list.Total, len(list.Items))
		}
		// The counts are subqueries against the rows that exist rather than stored
		// columns, so what a tile shows is what a scan actually indexed.
		if list.Items[0].SeasonCount != 2 || list.Items[0].EpisodeCount != 2 {
			t.Errorf("Dark reports %d seasons and %d episodes, want 2 and 2",
				list.Items[0].SeasonCount, list.Items[0].EpisodeCount)
		}
		if list.Items[1].SeasonCount != 1 || list.Items[1].EpisodeCount != 1 {
			t.Errorf("Der Tatortreiniger reports %d seasons and %d episodes, want 1 and 1",
				list.Items[1].SeasonCount, list.Items[1].EpisodeCount)
		}
		if list.Items[0].Id != dark.ID {
			t.Errorf("SeriesSummary.Id = %q, want %q", list.Items[0].Id, dark.ID)
		}
	})

	t.Run("a series serves its seasons and episodes in the order the contract requires", func(t *testing.T) {
		// Attributes checked: Season.Number, NumberingMode and EpisodeCount, the
		// EpisodeSummary.EpisodeNumber and AbsoluteNumber inside each season, and
		// that an empty season still carries an array.
		t.Parallel()

		// The second season is the case this whole scenario exists for. Its files
		// are numbered 61, 62 and 63 — absolute numbers continuing from a first
		// season that ended at 60 — and the contract serves episodeNumber as the
		// season-relative 1, 2 and 3 with the number as written kept alongside. The
		// scanner resolved that when it wrote the rows, so the ordering the handler
		// has to produce is by the resolved number and not by the filename; the
		// rows are inserted here in neither order to tell the two apart.
		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, root, "Dark")

		first := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		seedEpisode(t, db, root, first, library.Episode{EpisodeNumber: 2, Title: "Lügen"})
		seedEpisode(t, db, root, first, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})

		second := seedSeason(t, db, series, 2, library.NumberingAbsolute)
		seedEpisode(t, db, root, second, library.Episode{
			EpisodeNumber: 2, AbsoluteNumber: new(62), Title: "Dunkle Materie",
		})
		seedEpisode(t, db, root, second, library.Episode{
			EpisodeNumber: 1, AbsoluteNumber: new(61), Title: "Anfänge",
		})
		seedEpisode(t, db, root, second, library.Episode{
			EpisodeNumber: 3, AbsoluteNumber: new(63), Title: "Ewig währt am längsten",
		})

		// A folder the household created and has not filled yet. It is a season the
		// index holds, so it is served — with an empty array rather than with null,
		// which is the one thing that differs from a season that has episodes.
		//
		// FINDING (#98): this stopped being true when SeasonRepo.ListBySeries
		// gained its live-episode filter. That filter is there to hide a season
		// whose every episode's media file is tombstoned, which is right, but it
		// is written as "EXISTS a live episode" and so also hides a season with
		// no episode rows at all — a case tombstoning has nothing to do with.
		// The contract says getSeries "Returns a series together with every
		// season", and docs/decisions/0011 promises "Nothing in the contract or
		// the API surface changed", so this assertion is left as it was rather
		// than relaxed. The filter wants to be "no episode rows, OR at least one
		// live episode"; SeriesRepo.Get and List carry the same bug one level
		// up, where a series with seasons but no episodes now answers 404.
		seedSeason(t, db, series, 3, library.NumberingAmbiguous)

		rec := do(t, handler, http.MethodGet, "/api/v1/series/"+series.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var body gen.Series
		decodeJSON(t, rec, &body)

		if len(body.Seasons) != 3 {
			t.Fatalf("the series holds %d seasons, want 3 — the third is a folder the household "+
				"created and has not filled yet, and the contract serves every season the index "+
				"holds. See the FINDING note above the seedSeason call: SeasonRepo.ListBySeries' "+
				"live-episode filter hides a season with no episode rows at all, not only one "+
				"whose episodes are tombstoned", len(body.Seasons))
		}
		for i, season := range body.Seasons {
			if season.Number != i+1 {
				t.Errorf("Seasons[%d].Number = %d, want %d — the seasons are ordered by number",
					i, season.Number, i+1)
			}
			if season.SeriesId != series.ID {
				t.Errorf("Seasons[%d].SeriesId = %q, want %q", i, season.SeriesId, series.ID)
			}
		}
		if got, want := body.Seasons[0].NumberingMode, gen.SeasonRelative; got != want {
			t.Errorf("Seasons[0].NumberingMode = %q, want %q", got, want)
		}
		if got, want := body.Seasons[1].NumberingMode, gen.Absolute; got != want {
			t.Errorf("Seasons[1].NumberingMode = %q, want %q — a client shows the household how "+
				"the folder was read", got, want)
		}

		seasonOne := body.Seasons[0]
		if seasonOne.EpisodeCount != 2 || len(seasonOne.Episodes) != 2 {
			t.Fatalf("season 1 reports %d episodes and carries %d, want 2 and 2",
				seasonOne.EpisodeCount, len(seasonOne.Episodes))
		}
		if seasonOne.Episodes[0].Title != "Geheimnisse" || seasonOne.Episodes[1].Title != "Lügen" {
			t.Errorf("season 1 is %q then %q, want them by episode number rather than by the "+
				"order they were indexed", seasonOne.Episodes[0].Title, seasonOne.Episodes[1].Title)
		}
		if seasonOne.Episodes[0].AbsoluteNumber != nil {
			t.Errorf("EpisodeSummary.AbsoluteNumber = %v in a season-relative folder, want it "+
				"omitted", seasonOne.Episodes[0].AbsoluteNumber)
		}

		seasonTwo := body.Seasons[1]
		if len(seasonTwo.Episodes) != 3 {
			t.Fatalf("season 2 carries %d episodes, want 3", len(seasonTwo.Episodes))
		}
		wantAbsolute := []int{61, 62, 63}
		for i, episode := range seasonTwo.Episodes {
			if episode.EpisodeNumber != i+1 {
				t.Errorf("season 2, position %d: EpisodeNumber = %d, want %d — the absolutely "+
					"numbered season is served in season-relative order",
					i, episode.EpisodeNumber, i+1)
			}
			if episode.AbsoluteNumber == nil || *episode.AbsoluteNumber != wantAbsolute[i] {
				t.Errorf("season 2, position %d: AbsoluteNumber = %v, want %d — the number as "+
					"written on the file is kept so the household can find it again",
					i, episode.AbsoluteNumber, wantAbsolute[i])
			}
			if episode.SeasonNumber != 2 {
				t.Errorf("season 2, position %d: SeasonNumber = %d, want 2", i, episode.SeasonNumber)
			}
		}
		if seasonTwo.Episodes[0].Title != "Anfänge" {
			t.Errorf("season 2 opens with %q, want the episode written as 61", seasonTwo.Episodes[0].Title)
		}

		if body.Seasons[2].EpisodeCount != 0 {
			t.Errorf("the empty season reports %d episodes, want 0", body.Seasons[2].EpisodeCount)
		}
		// Asserted against the raw object: a nil slice and an empty one both decode
		// into an empty Go slice, and only one of them is what the contract's
		// required array allows on the wire.
		wantEpisodes := []int{2, 3, 0}
		for i, season := range arrayAt(t, decodeObject(t, rec), "seasons") {
			episodes := arrayAt(t, season.(map[string]any), "episodes")
			if len(episodes) != wantEpisodes[i] {
				t.Errorf("seasons[%d].episodes holds %d entries, want %d",
					i, len(episodes), wantEpisodes[i])
			}
		}

		if body.SeasonCount != 3 || body.EpisodeCount != 5 {
			t.Errorf("Series reports %d seasons and %d episodes, want 3 and 5",
				body.SeasonCount, body.EpisodeCount)
		}
	})

	t.Run("a series the index does not hold is a 404", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		handler, _ := newIndexedHandler(t)

		rec := do(t, handler, http.MethodGet, "/api/v1/series/sr_7d41b0c2")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET an unknown series = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("a series' episodes carry the positions recorded in them", func(t *testing.T) {
		// Attributes checked: EpisodeSummary.Progress ItemType, ItemId,
		// PositionSeconds and Completed on a part-watched and a finished episode,
		// and the absence of the `progress` key on an untouched one (#1329).
		t.Parallel()

		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, root, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		finished := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
		watching := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 2, Title: "Lügen"})
		untouched := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 3, Title: "Gestern und heute"})
		seedProgress(t, db, library.ItemEpisode, finished.ID, defaultRuntime, true)
		seedProgress(t, db, library.ItemEpisode, watching.ID, 600, false)

		rec := do(t, handler, http.MethodGet, "/api/v1/series/"+series.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET a series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var body gen.Series
		decodeJSON(t, rec, &body)
		if len(body.Seasons) != 1 || len(body.Seasons[0].Episodes) != 3 {
			t.Fatalf("the series lists %+v, want one season of three episodes", body.Seasons)
		}
		episodes := body.Seasons[0].Episodes

		// A completed episode is the one continue-watching cannot report, so it
		// has to come back here with its verdict for a client to offer the next.
		if got := episodes[0].Progress; got == nil || !got.Completed || got.ItemId != finished.ID ||
			got.ItemType != gen.ItemTypeEpisode || got.PositionSeconds != defaultRuntime {
			t.Errorf("the finished episode's Progress = %+v, want a completed position in %q", got, finished.ID)
		}
		if got := episodes[1].Progress; got == nil || got.Completed || got.ItemId != watching.ID ||
			got.PositionSeconds != 600 {
			t.Errorf("the part-watched episode's Progress = %+v, want an unfinished 600 in %q", got, watching.ID)
		}

		// Untouched is the key's absence, not a zero position a client would
		// render as a started episode.
		wireSeasons := arrayAt(t, decodeObject(t, rec), "seasons")
		wireEpisodes := arrayAt(t, wireSeasons[0].(map[string]any), "episodes")
		wireUntouched := wireEpisodes[2].(map[string]any)
		if wireUntouched["id"] != untouched.ID {
			t.Fatalf("the third episode is %v, want %q", wireUntouched["id"], untouched.ID)
		}
		if got, present := wireUntouched["progress"]; present {
			t.Errorf("the untouched episode carries progress %v, want the key omitted", got)
		}
	})

	t.Run("an episode carries its series title and its media details", func(t *testing.T) {
		// Attributes checked: Episode.SeriesTitle, SeriesId, SeasonId,
		// SeasonNumber, EpisodeNumber, AbsoluteNumber, MediaInfo.Container and
		// DurationSeconds, and Progress.
		t.Parallel()

		// The series title is fetched for this response alone. A player opened
		// straight from a continue-watching row has to be able to name the series
		// without a second request, which is what the contract requires it for.
		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, root, "Dark")
		season := seedSeason(t, db, series, 2, library.NumberingAbsolute)
		episode := seedEpisode(t, db, root, season, library.Episode{
			EpisodeNumber:   1,
			AbsoluteNumber:  new(61),
			Title:           "Anfänge",
			DurationSeconds: new(2820.0),
		})
		seedProgress(t, db, library.ItemEpisode, episode.ID, 600, false)

		rec := do(t, handler, http.MethodGet, "/api/v1/episodes/"+episode.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET an episode = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var body gen.Episode
		decodeJSON(t, rec, &body)

		if body.SeriesTitle != "Dark" {
			t.Errorf("Episode.SeriesTitle = %q, want %q", body.SeriesTitle, "Dark")
		}
		if body.SeriesId != series.ID || body.SeasonId != season.ID {
			t.Errorf("Episode names series %q and season %q, want %q and %q",
				body.SeriesId, body.SeasonId, series.ID, season.ID)
		}
		if body.SeasonNumber != 2 || body.EpisodeNumber != 1 {
			t.Errorf("Episode is S%02dE%02d, want S02E01", body.SeasonNumber, body.EpisodeNumber)
		}
		if body.AbsoluteNumber == nil || *body.AbsoluteNumber != 61 {
			t.Errorf("Episode.AbsoluteNumber = %v, want 61", body.AbsoluteNumber)
		}
		if body.Title != "Anfänge" {
			t.Errorf("Episode.Title = %q, want the indexed title", body.Title)
		}
		if body.MediaInfo.Container != "mp4" || body.MediaInfo.DurationSeconds != 2820 {
			t.Errorf("MediaInfo is %q at %v seconds, want mp4 at 2820",
				body.MediaInfo.Container, body.MediaInfo.DurationSeconds)
		}
		if body.Progress == nil || body.Progress.PositionSeconds != 600 {
			t.Errorf("Episode.Progress = %v, want the recorded position of 600", body.Progress)
		}
		if body.Progress != nil && body.Progress.ItemType != gen.ItemTypeEpisode {
			t.Errorf("Progress.ItemType = %q, want %q", body.Progress.ItemType, gen.ItemTypeEpisode)
		}
	})

	t.Run("an episode carries its track lists", func(t *testing.T) {
		// Attributes checked: the one entry of mediaInfo.audioTracks and the one
		// of mediaInfo.subtitleTracks, field by field, and the absence of the
		// sidecar's relative path from the body.
		t.Parallel()

		// getEpisode builds its media details through the same conversion as
		// getMovie but reads its file through its own handler, so a list wired
		// into one and not the other is the failure this guards against. The
		// sidecar sits beside the episode file deep in the series tree, which is
		// the path that must not reach the response.
		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, root, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		episode := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})

		file, err := db.MediaFiles().Get(t.Context(), episode.MediaFileID)
		if err != nil {
			t.Fatalf("reading back the episode's file: %v", err)
		}
		sidecarPath := strings.TrimSuffix(file.RelativePath, ".mp4") + ".de.srt"
		seedTracks(t, db, episode.MediaFileID, []library.AudioTrack{
			{Index: 1, Codec: new("aac"), Language: new("de"), Channels: new(2), Default: true, Playable: true},
		}, nil)
		seedSidecars(t, db, []library.SidecarSubtitle{{
			MediaFileID: episode.MediaFileID, RelativePath: sidecarPath, Codec: "subrip",
			Language: new("de"), WebVTTName: new("sb_geheim4p9x"),
		}})

		rec := do(t, handler, http.MethodGet, "/api/v1/episodes/"+episode.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET an episode = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		assertWireTracks(t, "audioTracks", mediaInfoTracks(t, rec, "audioTracks"), []map[string]any{{
			"index": 1.0, "codec": "aac", "language": "de", "channels": 2.0,
			"default": true, "forced": false, "playable": true,
		}})
		assertWireTracks(t, "subtitleTracks", mediaInfoTracks(t, rec, "subtitleTracks"), []map[string]any{{
			"source": "sidecar", "codec": "subrip", "language": "de",
			"default": false, "forced": false, "hearingImpaired": false, "id": "sb_geheim4p9x",
		}})
		if strings.Contains(rec.Body.String(), sidecarPath) {
			t.Errorf("the response carries the sidecar's relative path %q: %s", sidecarPath, rec.Body)
		}
	})

	t.Run("an episode the index does not hold is a 404", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		handler, _ := newIndexedHandler(t)

		rec := do(t, handler, http.MethodGet, "/api/v1/episodes/ep_9b3ca104")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET an unknown episode = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})
}

// TestProgressHandlers checks listContinueWatching and upsertProgress. See the
// file header for the scenario list.
func TestProgressHandlers(t *testing.T) {
	t.Parallel()

	t.Run("nothing started answers with an empty array", func(t *testing.T) {
		// Attributes checked: that `items` is an array rather than null, and
		// `total`.
		t.Parallel()

		handler, _ := newIndexedHandler(t)

		rec := do(t, handler, http.MethodGet, "/api/v1/continue-watching")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/continue-watching = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
		if got, want := strings.TrimSpace(rec.Body.String()), `{"items":[],"total":0}`; got != want {
			t.Errorf("the body is %s, want %s", got, want)
		}
	})

	t.Run("continue-watching is the unfinished titles, most recent first", func(t *testing.T) {
		// Attributes checked: the order of ContinueWatchingItem.ItemId, and per row
		// ItemType, Title, SeriesTitle, SeasonNumber, EpisodeNumber,
		// PositionSeconds and DurationSeconds; Total; and the absence of the
		// finished title and of the one whose row has been deleted.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)

		manitu := seedMovie(t, db, films, library.Movie{Title: "Der Schuh des Manitu"})
		casablanca := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		series := seedSeries(t, db, serien, "Dark")
		season := seedSeason(t, db, series, 2, library.NumberingAbsolute)
		episode := seedEpisode(t, db, serien, season, library.Episode{
			EpisodeNumber: 1, AbsoluteNumber: new(61), Title: "Anfänge",
		})

		seedProgress(t, db, library.ItemMovie, manitu.ID, 1830.25, false)
		// The order key is stored to the second, because the contract's date-time
		// fields carry no sub-second precision. Two rows written inside one second
		// are genuinely tied, so letting the clock move is the only way to assert
		// the order a household actually sees.
		time.Sleep(1100 * time.Millisecond)
		seedProgress(t, db, library.ItemEpisode, episode.ID, 600, false)

		// Neither of these may appear: one is finished, and the other names a film
		// that is not in the index. Progress deliberately carries no foreign key so
		// that a position survives a rescan, so the second row is an ordinary state
		// rather than corruption — there is simply nothing to show for it.
		seedProgress(t, db, library.ItemMovie, casablanca.ID, defaultRuntime, true)
		seedProgress(t, db, library.ItemMovie, "mv_1a4f88e0", 42, false)

		rec := do(t, handler, http.MethodGet, "/api/v1/continue-watching")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET continue-watching = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var list gen.ContinueWatchingList
		decodeJSON(t, rec, &list)

		if len(list.Items) != 2 {
			t.Fatalf("continue-watching holds %d rows, want 2 (body: %s)", len(list.Items), rec.Body)
		}
		if list.Total != len(list.Items) {
			t.Errorf("ContinueWatchingList.Total = %d, want %d", list.Total, len(list.Items))
		}
		if list.Items[0].ItemId != episode.ID || list.Items[1].ItemId != manitu.ID {
			t.Fatalf("the rows are %q then %q, want the most recently played first",
				list.Items[0].ItemId, list.Items[1].ItemId)
		}

		// An episode row carries enough to render "Dark — S02E01 Anfänge" without a
		// request per row, which is the whole reason this is a joined read model.
		watched := list.Items[0]
		if watched.ItemType != gen.ItemTypeEpisode {
			t.Errorf("ItemType = %q, want %q", watched.ItemType, gen.ItemTypeEpisode)
		}
		if watched.Title != "Anfänge" {
			t.Errorf("Title = %q, want the episode's own title", watched.Title)
		}
		if watched.SeriesTitle == nil || *watched.SeriesTitle != "Dark" {
			t.Errorf("SeriesTitle = %v, want Dark", watched.SeriesTitle)
		}
		if watched.SeasonNumber == nil || *watched.SeasonNumber != 2 {
			t.Errorf("SeasonNumber = %v, want 2", watched.SeasonNumber)
		}
		if watched.EpisodeNumber == nil || *watched.EpisodeNumber != 1 {
			t.Errorf("EpisodeNumber = %v, want the season-relative 1", watched.EpisodeNumber)
		}
		if watched.PositionSeconds != 600 || watched.DurationSeconds != defaultRuntime {
			t.Errorf("the row is at %v of %v seconds, want 600 of %v",
				watched.PositionSeconds, watched.DurationSeconds, defaultRuntime)
		}
		if watched.UpdatedAt.IsZero() {
			t.Error("UpdatedAt is the zero time, and it is what the list is ordered by")
		}

		// A film has no series and no numbers, and the three fields are omitted
		// rather than sent as nulls or zeroes — a client renders the row without
		// knowing which kind of title it holds.
		film := list.Items[1]
		if film.ItemType != gen.ItemTypeMovie || film.Title != "Der Schuh des Manitu" {
			t.Errorf("the second row is a %q titled %q, want a movie titled Der Schuh des Manitu",
				film.ItemType, film.Title)
		}
		if film.SeriesTitle != nil || film.SeasonNumber != nil || film.EpisodeNumber != nil {
			t.Errorf("the movie row carries series %v, season %v and episode %v; want none of the "+
				"three", film.SeriesTitle, film.SeasonNumber, film.EpisodeNumber)
		}
		rows := arrayAt(t, decodeObject(t, rec), "items")
		for _, key := range []string{"seriesTitle", "seasonNumber", "episodeNumber"} {
			if _, present := rows[1].(map[string]any)[key]; present {
				t.Errorf("the movie row carries a %q key, want it omitted", key)
			}
		}

		body := rec.Body.String()
		if strings.Contains(body, casablanca.ID) {
			t.Error("a finished title is listed; completed titles are excluded rather than sorted " +
				"to the bottom")
		}
		if strings.Contains(body, "mv_1a4f88e0") {
			t.Error("a position whose title has been removed is listed; there is nothing to render " +
				"for it until a scan brings the file back")
		}
	})

	t.Run("an episode names its series and its season's cover, and a film omits both", func(t *testing.T) {
		// Attributes checked: `seriesId` and `seasonImageId` on the episode row,
		// read off the wire, and the absence of both keys on the film row.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)

		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca", ImageID: new(mintedImageID(t))})
		series := seedSeries(t, db, serien, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		// The season's first episode's frame is its cover; the watched second
		// episode's own frame is a different one, so the cover is not the item's
		// imageId repeated.
		cover := mintedImageID(t)
		seedEpisode(t, db, serien, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse", ImageID: new(cover)})
		watched := seedEpisode(t, db, serien, season, library.Episode{
			EpisodeNumber: 2, Title: "Lügen", ImageID: new(mintedImageID(t)),
		})

		seedProgress(t, db, library.ItemMovie, movie.ID, 300, false)
		seedProgress(t, db, library.ItemEpisode, watched.ID, 600, false)

		rec := do(t, handler, http.MethodGet, "/api/v1/continue-watching")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET continue-watching = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		rows := make(map[string]map[string]any)
		for _, row := range arrayAt(t, decodeObject(t, rec), "items") {
			object, _ := row.(map[string]any)
			id, _ := object["itemId"].(string)
			rows[id] = object
		}

		episode, listed := rows[watched.ID]
		if !listed {
			t.Fatalf("continue-watching does not list the watched episode %q (body: %s)", watched.ID, rec.Body)
		}
		if got := episode["seriesId"]; got != series.ID {
			t.Errorf("the episode row's seriesId = %v, want its series %q", got, series.ID)
		}
		if got := episode["seasonImageId"]; got != cover {
			t.Errorf("the episode row's seasonImageId = %v, want the season's first frame %q", got, cover)
		}

		film, listed := rows[movie.ID]
		if !listed {
			t.Fatalf("continue-watching does not list the film %q (body: %s)", movie.ID, rec.Body)
		}
		for _, key := range []string{"seriesId", "seasonImageId"} {
			if value, present := film[key]; present {
				t.Errorf("the film row carries %q = %v, want the key omitted", key, value)
			}
		}
	})

	t.Run("a finished episode puts the next one in continue-watching at position 0", func(t *testing.T) {
		// Attributes checked: the one row's `itemId`, `positionSeconds` present
		// as 0, `durationSeconds`, `seriesId`; and Total.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, serien, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		first := seedEpisode(t, db, serien, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
		next := seedEpisode(t, db, serien, season, library.Episode{EpisodeNumber: 2, Title: "Lügen"})

		seedProgress(t, db, library.ItemEpisode, first.ID, defaultRuntime, true)

		rec := do(t, handler, http.MethodGet, "/api/v1/continue-watching")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET continue-watching = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		body := decodeObject(t, rec)
		rows := arrayAt(t, body, "items")
		if len(rows) != 1 {
			t.Fatalf("continue-watching holds %d rows, want only the episode after the finished one (body: %s)",
				len(rows), rec.Body)
		}
		if body["total"] != float64(1) {
			t.Errorf("total = %v, want 1", body["total"])
		}
		row, _ := rows[0].(map[string]any)
		if row["itemId"] != next.ID {
			t.Errorf("the row is %v, want the next episode %q", row["itemId"], next.ID)
		}
		// Required, so on the wire as 0 rather than omitted.
		if position, present := row["positionSeconds"]; !present || position != float64(0) {
			t.Errorf("positionSeconds = %v (present %t), want 0 for an episode not yet started", position, present)
		}
		if row["durationSeconds"] != defaultRuntime {
			t.Errorf("durationSeconds = %v, want the episode's runtime %v", row["durationSeconds"], defaultRuntime)
		}
		if row["seriesId"] != series.ID {
			t.Errorf("seriesId = %v, want %q", row["seriesId"], series.ID)
		}
	})

	t.Run("a position is stored and the last write wins", func(t *testing.T) {
		// Attributes checked: the status code, Progress.ItemType, ItemId,
		// PositionSeconds, DurationSeconds and UpdatedAt, and the position read back
		// through getMovie after a second write.
		t.Parallel()

		// A client reports its position every few seconds, so the same request
		// arrives over and over. (user, item type, item id) is the table's primary
		// key, which makes that one row rather than a row per report.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		target := "/api/v1/progress/movie/" + movie.ID

		rec := send(t, handler, http.MethodPut, target, `{"positionSeconds":120}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT a position = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var stored gen.Progress
		decodeJSON(t, rec, &stored)
		if stored.ItemType != gen.ItemTypeMovie || stored.ItemId != movie.ID {
			t.Errorf("Progress names %q %q, want the movie that was written to",
				stored.ItemType, stored.ItemId)
		}
		if stored.PositionSeconds != 120 {
			t.Errorf("Progress.PositionSeconds = %v, want 120", stored.PositionSeconds)
		}
		// The runtime comes from the index rather than from the request: the client
		// does not send one, and the contract requires the field so a progress bar
		// can be drawn from this response alone.
		if stored.DurationSeconds != defaultRuntime {
			t.Errorf("Progress.DurationSeconds = %v, want the indexed %v",
				stored.DurationSeconds, defaultRuntime)
		}
		if stored.UpdatedAt.IsZero() {
			t.Error("Progress.UpdatedAt is the zero time")
		}

		second := send(t, handler, http.MethodPut, target, `{"positionSeconds":240.5}`)
		if second.Code != http.StatusOK {
			t.Fatalf("the second PUT = %d, want %d (body: %s)", second.Code, http.StatusOK, second.Body)
		}
		var overwritten gen.Progress
		decodeJSON(t, second, &overwritten)
		if overwritten.PositionSeconds != 240.5 {
			t.Errorf("Progress.PositionSeconds = %v after the second write, want 240.5",
				overwritten.PositionSeconds)
		}

		var film gen.Movie
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID), &film)
		if film.Progress == nil || film.Progress.PositionSeconds != 240.5 {
			t.Errorf("the film reports %v, want the one position the two writes left behind",
				film.Progress)
		}
	})

	t.Run("the server decides completion unless the client does", func(t *testing.T) {
		t.Parallel()

		// Where "nearly over" becomes "finished" is a server decision that the
		// contract deliberately leaves out of itself, so the threshold is only
		// observable here. A proportion rather than a fixed trailing minute: the
		// same minute is the closing credits of a film and a third of a short
		// episode.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)

		tests := []struct {
			name string
			// body is the progress update as a client would send it.
			body string
			want bool
		}{
			{
				name: "a position short of the threshold is still in progress",
				body: `{"positionSeconds":5129}`,
				want: false,
			},
			{
				name: "the threshold itself counts as finished",
				body: `{"positionSeconds":5130}`,
				want: true,
			},
			{
				name: "the very end of the film counts as finished",
				body: `{"positionSeconds":5400}`,
				want: true,
			},
			{
				name: "the start of the film does not",
				body: `{"positionSeconds":0}`,
				want: false,
			},
			{
				name: "a client that says it has finished is believed",
				body: `{"positionSeconds":10,"completed":true}`,
				want: true,
			},
			{
				// Somebody who stopped on the closing credits and means to come back
				// to them. The client knows that and the server cannot.
				name: "a client that says it has not finished is believed",
				body: `{"positionSeconds":5400,"completed":false}`,
				want: false,
			},
		}

		for i, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Progress.Completed.
				t.Parallel()

				// A film per row, so that one row's verdict cannot be read off a
				// position another row wrote.
				movie := seedMovie(t, db, films, library.Movie{
					Title:           fmt.Sprintf("Film %d", i),
					DurationSeconds: new(defaultRuntime),
				})

				rec := send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movie.ID, tc.body)
				if rec.Code != http.StatusOK {
					t.Fatalf("PUT %s = %d, want %d (body: %s)",
						tc.body, rec.Code, http.StatusOK, rec.Body)
				}

				var stored gen.Progress
				decodeJSON(t, rec, &stored)
				if stored.Completed != tc.want {
					t.Errorf("Progress.Completed = %t for %s, want %t",
						stored.Completed, tc.body, tc.want)
				}
			})
		}
	})

	t.Run("a completing write takes the title out of continue-watching", func(t *testing.T) {
		// Attributes checked: the identifiers listContinueWatching returns before
		// and after the write.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
		target := "/api/v1/progress/movie/" + movie.ID

		send(t, handler, http.MethodPut, target, `{"positionSeconds":600}`)

		var started gen.ContinueWatchingList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/continue-watching"), &started)
		if len(started.Items) != 1 || started.Items[0].ItemId != movie.ID {
			t.Fatalf("continue-watching holds %v, want the film that was started", started.Items)
		}

		// Watching to the end is how a row leaves the list, and it is the only way:
		// nothing else removes one.
		if rec := send(t, handler, http.MethodPut, target, `{"positionSeconds":5400}`); rec.Code != http.StatusOK {
			t.Fatalf("finishing the film = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var finished gen.ContinueWatchingList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/continue-watching"), &finished)
		if len(finished.Items) != 0 {
			t.Errorf("continue-watching still holds %v after the film was finished", finished.Items)
		}
	})

	t.Run("a progress write the server will not act on is refused", func(t *testing.T) {
		t.Parallel()

		// The generated server is the non-strict one and validates no body at all,
		// so every row below is a rule that exists only in this handler. Each is
		// answered before anything is written: a position outside the runtime is a
		// bug in the client, and storing it would render as a bar past its own end.
		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		movie := seedMovie(t, db, films, library.Movie{
			Title:           "Casablanca",
			DurationSeconds: new(defaultRuntime),
		})
		target := "/api/v1/progress/movie/" + movie.ID

		tests := []struct {
			name   string
			target string
			body   string
			// wantDetails is the field the response names as being at fault, or
			// empty where the handler names none. It never carries the value.
			wantDetails string
		}{
			{
				name:        "a kind of title that cannot be played",
				target:      "/api/v1/progress/series/sr_7d41b0c2",
				body:        `{"positionSeconds":10}`,
				wantDetails: "type",
			},
			{
				name:   "a body that is not JSON",
				target: target,
				body:   `positionSeconds=10`,
			},
			{
				name:        "no position at all, which the contract requires",
				target:      target,
				body:        `{"completed":false}`,
				wantDetails: "positionSeconds",
			},
			{
				// The object is closed, so a client sending a field this server does
				// not know is told rather than having it silently dropped — the
				// alternative is a feature that appears to work and records nothing.
				name:   "a field the contract does not declare",
				target: target,
				body:   `{"positionSeconds":10,"resumeToken":"abc"}`,
			},
			{
				name:        "a position no player can seek to",
				target:      target,
				body:        `{"positionSeconds":-1}`,
				wantDetails: "positionSeconds",
			},
			{
				name:        "a position past the end of the film",
				target:      target,
				body:        `{"positionSeconds":5400.5}`,
				wantDetails: "positionSeconds",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code and Error.Details.
				t.Parallel()

				rec := send(t, handler, http.MethodPut, tc.target, tc.body)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("PUT %s = %d, want %d (body: %s)",
						tc.body, rec.Code, http.StatusBadRequest, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				switch {
				case tc.wantDetails == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want nothing", *body.Details)
				case tc.wantDetails != "" && (body.Details == nil || *body.Details != tc.wantDetails):
					t.Errorf("Error.Details = %v, want %q — it names the field and never quotes "+
						"its value", body.Details, tc.wantDetails)
				}
			})
		}

		// Nothing was written by any of them: the film is still one nobody has
		// started.
		var film gen.Movie
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID), &film)
		if film.Progress != nil {
			t.Errorf("a refused write left %v behind", film.Progress)
		}
	})

	t.Run("a position against a title the index does not hold is a 404", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, and that the identifier
		// is not echoed.
		t.Parallel()

		// The title is read before the position is written, for the two things
		// storage deliberately does not check — that the title exists, and that the
		// position falls inside its runtime. Storage is written never to refuse a
		// position, because it is the one value a rescan cannot rebuild.
		handler, _ := newIndexedHandler(t)

		const unknown = "ep_5c02fa77"
		rec := send(t, handler, http.MethodPut, "/api/v1/progress/episode/"+unknown,
			`{"positionSeconds":10}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("PUT against an unknown title = %d, want %d (body: %s)",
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

	t.Run("a write sampled before the stored one is answered with the stored position", func(t *testing.T) {
		// Attributes checked: the status code and Progress.PositionSeconds of each
		// PUT, and the position read back through getMovie after each.
		t.Parallel()

		// A request the client gave up on can land after the one that replaced
		// it (#1388). Ordered by when the client sampled the position, the late
		// one is ignored — and answered 200 with what is stored, because from the
		// client's side nothing went wrong: a newer position is already there.
		handler, movieID := newProgressEndpoint(t)
		target := "/api/v1/progress/movie/" + movieID

		steps := []struct {
			name string
			// body is the progress update as a client would send it.
			body string
			// want is the position the response and the index must hold after it.
			want float64
		}{
			{
				name: "the newer sample, arriving first",
				body: `{"positionSeconds":600,"writtenAt":"2026-08-14T20:15:00.250Z"}`,
				want: 600,
			},
			{
				name: "an older sample, arriving late",
				body: `{"positionSeconds":120,"writtenAt":"2026-08-14T20:14:59.250Z"}`,
				want: 600,
			},
			{
				name: "a sample newer than the stored one",
				body: `{"positionSeconds":900,"writtenAt":"2026-08-14T20:15:01.250Z"}`,
				want: 900,
			},
		}

		// In sequence rather than as parallel subtests: each step's verdict
		// depends on the one before it.
		for _, step := range steps {
			rec := send(t, handler, http.MethodPut, target, step.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT %s (%s) = %d, want %d (body: %s)",
					step.body, step.name, rec.Code, http.StatusOK, rec.Body)
			}

			var answered gen.Progress
			decodeJSON(t, rec, &answered)
			if answered.PositionSeconds != step.want {
				t.Errorf("PUT %s (%s): Progress.PositionSeconds = %v, want the stored %v",
					step.body, step.name, answered.PositionSeconds, step.want)
			}
			if stored := storedPosition(t, handler, movieID); stored == nil || stored.PositionSeconds != step.want {
				t.Errorf("after %s the film reports %v, want position %v", step.name, stored, step.want)
			}
		}
	})

	t.Run("a writtenAt is read only when it is a date-time", func(t *testing.T) {
		t.Parallel()

		// The two accepted rows are the control: they show the field is read at
		// all, so a refusal below is about the value rather than about an
		// undeclared field in a closed body.
		tests := []struct {
			name string
			// writtenAt is the JSON value sent for the field.
			writtenAt string
			// want is the status the PUT must answer.
			want int
		}{
			{name: "an RFC 3339 time in UTC with milliseconds", writtenAt: `"2026-08-14T20:15:00.250Z"`, want: http.StatusOK},
			{name: "an RFC 3339 time with an offset", writtenAt: `"2026-08-14T22:15:00+02:00"`, want: http.StatusOK},
			{name: "a word", writtenAt: `"yesterday"`, want: http.StatusBadRequest},
			{name: "a date without a time", writtenAt: `"2026-08-14"`, want: http.StatusBadRequest},
			{name: "a month that does not exist", writtenAt: `"2026-13-01T00:00:00Z"`, want: http.StatusBadRequest},
			{name: "an empty string", writtenAt: `""`, want: http.StatusBadRequest},
			{name: "a number of milliseconds", writtenAt: `1786738500250`, want: http.StatusBadRequest},
			// Before 1970 no client clock is; year 0000 with an offset is a year
			// before 1 in UTC, which would not fit the stored fixed width.
			{name: "a time before 1970", writtenAt: `"1969-12-31T23:59:59.999Z"`, want: http.StatusBadRequest},
			{name: "a time before year 1 in UTC", writtenAt: `"0000-01-01T00:00:00+01:00"`, want: http.StatusBadRequest},
			{name: "the first moment of 1970", writtenAt: `"1970-01-01T00:00:00Z"`, want: http.StatusOK},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code when refused, and
				// whether a position was stored.
				t.Parallel()

				handler, movieID := newProgressEndpoint(t)
				body := `{"positionSeconds":120,"writtenAt":` + tc.writtenAt + `}`
				rec := send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID, body)

				if tc.want == http.StatusBadRequest {
					assertRefusedBody(t, rec, "PUT "+body)
					if stored := storedPosition(t, handler, movieID); stored != nil {
						t.Errorf("a refused write left %v behind", stored)
					}
					return
				}
				if rec.Code != tc.want {
					t.Fatalf("PUT %s = %d, want %d (body: %s)", body, rec.Code, tc.want, rec.Body)
				}
				if stored := storedPosition(t, handler, movieID); stored == nil || stored.PositionSeconds != 120 {
					t.Errorf("after PUT %s the film reports %v, want position 120", body, stored)
				}
			})
		}
	})
}

// TestScanHandlers checks startScan and getScanStatus. See the file header for
// the scenario list.
func TestScanHandlers(t *testing.T) {
	t.Parallel()

	t.Run("a request the scanner accepts is answered without waiting for it", func(t *testing.T) {
		t.Parallel()

		// 202 rather than 200: a scan of a household library takes minutes, and the
		// response describes the run that was just admitted rather than the one that
		// has finished. getScanStatus is the rest of that conversation.
		startedAt := time.Date(2026, 8, 16, 19, 0, 0, 0, time.UTC)

		tests := []struct {
			name string
			body string
			want scanner.Request
		}{
			{
				name: "no body at all, which is an incremental scan of everything",
				want: scanner.Request{},
			},
			{
				name: "an empty object, which means the same",
				body: `{}`,
				want: scanner.Request{},
			},
			{
				name: "a full scan of one named root",
				body: `{"full":true,"libraryIds":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}, Full: true},
			},
			{
				// The two flags are separate fields because they mean opposite
				// things about damage: full re-reads files, this one deletes the
				// rows of a root that walked to nothing. Asking for one must not
				// hand the scanner the other.
				name: "an empty root confirmed for the one root the request names",
				body: `{"allowEmptyRoot":true,"libraryIds":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}, AllowEmptyRoot: true},
			},
			{
				// #99 (ADR 0018) accepted encoding/json's case-insensitive name matching on a
				// closed body rather than tightening it. These rows pin that it binds,
				// so a decoder that matched exactly would fail here instead of quietly
				// refusing what the contract's ScanRequest says is accepted.
				name: "a field name sent in lower case",
				body: `{"allowemptyroot":true,"libraryIds":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}, AllowEmptyRoot: true},
			},
			{
				name: "every field name sent in another case",
				body: `{"FULL":true,"LibraryIDS":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}, Full: true},
			},
			{
				// Both spellings land on the same field, and the later one wins the
				// way encoding/json documents. The two orders together show that it is
				// position that decides, not which key happens to match exactly.
				name: "the same field twice, the mis-cased copy last",
				body: `{"allowEmptyRoot":false,"allowemptyroot":true,"libraryIds":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}, AllowEmptyRoot: true},
			},
			{
				name: "the same field twice, the exactly cased copy last",
				body: `{"allowemptyroot":true,"allowEmptyRoot":false,"libraryIds":["lb_x7a2"]}`,
				want: scanner.Request{LibraryIDs: []string{"lb_x7a2"}},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, ScanStatus.State, and the
				// LibraryIDs, Full and AllowEmptyRoot of the scanner.Request the
				// handler passed on.
				t.Parallel()

				stub := &stubScanner{startStatus: scanner.Status{
					State:     scanner.StateRunning,
					StartedAt: &startedAt,
					Counts:    &scanner.Counts{},
				}}
				handler := newHandler(t, api.Options{Scanner: stub})

				rec := send(t, handler, http.MethodPost, "/api/v1/admin/scan", tc.body)
				if rec.Code != http.StatusAccepted {
					t.Fatalf("POST %q = %d, want %d (body: %s)",
						tc.body, rec.Code, http.StatusAccepted, rec.Body)
				}

				var status gen.ScanStatus
				decodeJSON(t, rec, &status)
				if status.State != gen.Running {
					t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Running)
				}

				asked := stub.asked()
				if len(asked) != 1 {
					t.Fatalf("the scanner was asked %d times, want once", len(asked))
				}
				if got := asked[0]; got.Full != tc.want.Full ||
					got.AllowEmptyRoot != tc.want.AllowEmptyRoot ||
					strings.Join(got.LibraryIDs, ",") != strings.Join(tc.want.LibraryIDs, ",") {
					t.Errorf("the scanner was handed %+v, want %+v — a handler that conflated the "+
						"two flags would turn a request to re-probe into one that empties a "+
						"root, which is the mistake #65 split them to prevent", got, tc.want)
				}
			})
		}
	})

	t.Run("a scan the scanner refuses is reported as the contract says", func(t *testing.T) {
		t.Parallel()

		// The sentinels are the only branches these handlers have, and each maps to
		// a different status: a client that gets 409 polls the run already going,
		// one that gets 404 fixes its request, and one that gets 500 can do neither.
		tests := []struct {
			name       string
			err        error
			wantStatus int
			wantCode   string
		}{
			{
				name:       "a second scan while one is running",
				err:        scanner.ErrScanInProgress,
				wantStatus: http.StatusConflict,
				wantCode:   "scan_in_progress",
			},
			{
				name:       "a root the index does not hold",
				err:        scanner.ErrNoSuchLibrary,
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				// The process is on its way out, so there is no state a client could
				// act on differently and the contract declares no 503 here.
				name:       "a server that is shutting down",
				err:        scanner.ErrClosed,
				wantStatus: http.StatusInternalServerError,
				wantCode:   "internal_error",
			},
			{
				name:       "the index refusing to say which roots exist",
				err:        errors.New("resolving the libraries to scan: no such table: library"),
				wantStatus: http.StatusInternalServerError,
				wantCode:   "internal_error",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code, and that nothing
				// from the underlying error reached the body.
				t.Parallel()

				handler := newHandler(t, api.Options{Scanner: &stubScanner{startErr: tc.err}})

				rec := send(t, handler, http.MethodPost, "/api/v1/admin/scan", `{}`)
				if rec.Code != tc.wantStatus {
					t.Fatalf("POST a scan = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if body.Code != tc.wantCode {
					t.Errorf("Error.Code = %q, want %q", body.Code, tc.wantCode)
				}
				// An internal failure's cause names tables, columns and identifiers,
				// all of which the contract forbids in an error body. It goes to the
				// log and the caller gets a fixed sentence.
				if strings.Contains(rec.Body.String(), "no such table") {
					t.Errorf("the response carries the underlying error: %s", rec.Body)
				}
			})
		}
	})

	t.Run("a scan request the server will not act on is refused", func(t *testing.T) {
		t.Parallel()

		// The body is optional, so an absent one is the ordinary request. Anything
		// present and unreadable is refused rather than treated as absent: a body
		// somebody meant to send and got wrong must not quietly become a scan of the
		// whole collection, which is this server's most expensive operation.
		tooMany := make([]string, 0, maxScanLibrariesInContract+1)
		for i := range cap(tooMany) {
			tooMany = append(tooMany, fmt.Sprintf(`"lb_%04d"`, i))
		}

		tests := []struct {
			name string
			body string
			// wantDetails is the field the response names, or empty where it names
			// none.
			wantDetails string
		}{
			{
				name: "a body that is not JSON",
				body: `{"full":`,
			},
			{
				name: "a field the contract does not declare",
				body: `{"deep":true}`,
			},
			{
				name:        "more roots than the contract allows",
				body:        `{"libraryIds":[` + strings.Join(tooMany, ",") + `]}`,
				wantDetails: "libraryIds",
			},
			{
				name:        "the same root named twice",
				body:        `{"libraryIds":["lb_x7a2","lb_x7a2"]}`,
				wantDetails: "libraryIds",
			},
			{
				// An absent libraryIds means every configured root, and the
				// outage this flag exists for — a NAS that did not come back —
				// is exactly the one where every root walks to nothing at once.
				// Unscoped, it is the single request that can empty the index.
				name:        "an empty root confirmed for no named root",
				body:        `{"allowEmptyRoot":true}`,
				wantDetails: "libraryIds",
			},
			{
				// A mis-cased name binds (#99, ADR 0018), so it must meet every check the
				// exactly cased one does. Details is the contract's spelling, not
				// the key the client sent, and a name that stopped binding would
				// turn each of these into an unknown-field refusal with no details.
				name:        "an empty root confirmed in lower case for no named root",
				body:        `{"allowemptyroot":true}`,
				wantDetails: "libraryIds",
			},
			{
				name:        "more roots than the contract allows, under a mis-cased name",
				body:        `{"LIBRARYIDS":[` + strings.Join(tooMany, ",") + `]}`,
				wantDetails: "libraryIds",
			},
			{
				name:        "the same root named twice, under a mis-cased name",
				body:        `{"LibraryIds":["lb_x7a2","lb_x7a2"]}`,
				wantDetails: "libraryIds",
			},
			{
				// The fold is over case only: a name one letter away from a declared
				// field is as unknown as any other.
				name: "a near miss on a declared name that is not just its case",
				body: `{"allowEmptyRoots":true,"libraryIds":["lb_x7a2"]}`,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code, Error.Details, and
				// that the scanner was never asked for anything.
				t.Parallel()

				stub := &stubScanner{}
				handler := newHandler(t, api.Options{Scanner: stub})

				rec := send(t, handler, http.MethodPost, "/api/v1/admin/scan", tc.body)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST %.40s = %d, want %d (body: %s)",
						tc.body, rec.Code, http.StatusBadRequest, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				switch {
				case tc.wantDetails == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want nothing", *body.Details)
				case tc.wantDetails != "" && (body.Details == nil || *body.Details != tc.wantDetails):
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.wantDetails)
				}
				if asked := stub.asked(); len(asked) != 0 {
					t.Errorf("the scanner was asked for %+v; a refused request must not reach it", asked)
				}
			})
		}

		// One below the bound is accepted, so that the limit is the contract's and
		// not an off-by-one of its own.
		allowed := tooMany[:maxScanLibrariesInContract]
		stub := &stubScanner{startStatus: scanner.Status{State: scanner.StateRunning}}
		rec := send(t, newHandler(t, api.Options{Scanner: stub}), http.MethodPost,
			"/api/v1/admin/scan", `{"libraryIds":[`+strings.Join(allowed, ",")+`]}`)
		if rec.Code != http.StatusAccepted {
			t.Errorf("POST %d roots = %d, want %d (body: %s)",
				len(allowed), rec.Code, http.StatusAccepted, rec.Body)
		}
	})

	t.Run("an idle server reports no counters, no report and no error", func(t *testing.T) {
		// Attributes checked: ScanStatus.State and the absence of the eight optional
		// keys.
		t.Parallel()

		// Scan state is held in the scanner rather than in the index, so a restart
		// answers idle — which is what the contract defines idle to mean. Absent
		// counters mean "no run to count", which is not the same as five zeroes, and
		// only the absence of the keys expresses that.
		handler := newHandler(t, api.Options{
			Scanner: &stubScanner{current: scanner.Status{State: scanner.StateIdle}},
		})

		rec := do(t, handler, http.MethodGet, "/api/v1/admin/scan/status")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the scan status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		var status gen.ScanStatus
		decodeJSON(t, rec, &status)
		if status.State != gen.Idle {
			t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Idle)
		}

		body := decodeObject(t, rec)
		for _, key := range []string{
			"filesSeen", "filesAdded", "filesUpdated", "filesRemoved", "unmatchedCount",
			"report", "error", "startedAt", "finishedAt", "currentLibraryId",
		} {
			if value, present := body[key]; present {
				t.Errorf("an idle status carries %q = %v, want it omitted", key, value)
			}
		}
	})

	t.Run("a run in flight reports its counters and where it has got to", func(t *testing.T) {
		// Attributes checked: State, the five counters, CurrentLibraryId, StartedAt,
		// and the absence of `report` and `finishedAt`.
		t.Parallel()

		startedAt := time.Date(2026, 8, 16, 19, 0, 0, 0, time.UTC)
		handler := newHandler(t, api.Options{Scanner: &stubScanner{current: scanner.Status{
			State:            scanner.StateRunning,
			StartedAt:        &startedAt,
			CurrentLibraryID: new("lb_x7a2"),
			Counts: &scanner.Counts{
				FilesSeen: 412, FilesAdded: 3, FilesUpdated: 1, FilesRemoved: 0, Unmatched: 2,
			},
		}}})

		rec := do(t, handler, http.MethodGet, "/api/v1/admin/scan/status")
		var status gen.ScanStatus
		decodeJSON(t, rec, &status)

		if status.State != gen.Running {
			t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Running)
		}
		counters := map[string]struct {
			got  *int
			want int
		}{
			"filesSeen":      {status.FilesSeen, 412},
			"filesAdded":     {status.FilesAdded, 3},
			"filesUpdated":   {status.FilesUpdated, 1},
			"filesRemoved":   {status.FilesRemoved, 0},
			"unmatchedCount": {status.UnmatchedCount, 2},
		}
		for name, counter := range counters {
			if counter.got == nil || *counter.got != counter.want {
				t.Errorf("ScanStatus.%s = %v, want %d", name, counter.got, counter.want)
			}
		}
		if status.CurrentLibraryId == nil || *status.CurrentLibraryId != "lb_x7a2" {
			t.Errorf("ScanStatus.CurrentLibraryId = %v, want the root being walked",
				status.CurrentLibraryId)
		}
		if status.StartedAt == nil || !status.StartedAt.Equal(startedAt) {
			t.Errorf("ScanStatus.StartedAt = %v, want %v", status.StartedAt, startedAt)
		}

		body := decodeObject(t, rec)
		for _, key := range []string{"report", "finishedAt"} {
			if _, present := body[key]; present {
				t.Errorf("a running status carries %q; the report only exists once the run does", key)
			}
		}
	})

	t.Run("a finished run reports arrays even when it found nothing", func(t *testing.T) {
		// Attributes checked: State, FinishedAt, and that report.libraries and
		// report.unmatched are arrays rather than null.
		t.Parallel()

		// A scan of a library where nothing had changed is the common case, and its
		// report is two empty lists. They have to arrive as arrays: both are
		// required in the contract, and a nil Go slice encodes as null.
		startedAt := time.Date(2026, 8, 16, 19, 0, 0, 0, time.UTC)
		finishedAt := startedAt.Add(4 * time.Minute)
		handler := newHandler(t, api.Options{Scanner: &stubScanner{current: scanner.Status{
			State:      scanner.StateCompleted,
			StartedAt:  &startedAt,
			FinishedAt: &finishedAt,
			Counts:     &scanner.Counts{FilesSeen: 412},
			Report:     &scanner.Report{},
		}}})

		rec := do(t, handler, http.MethodGet, "/api/v1/admin/scan/status")
		var status gen.ScanStatus
		decodeJSON(t, rec, &status)

		if status.State != gen.Completed {
			t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Completed)
		}
		if status.FinishedAt == nil || !status.FinishedAt.Equal(finishedAt) {
			t.Errorf("ScanStatus.FinishedAt = %v, want %v", status.FinishedAt, finishedAt)
		}
		if status.Report == nil {
			t.Fatal("ScanStatus.Report is absent for a finished run")
		}

		body := decodeObject(t, rec)
		report, isObject := body["report"].(map[string]any)
		if !isObject {
			t.Fatalf("report is %#v, want an object", body["report"])
		}
		for _, key := range []string{"libraries", "unmatched"} {
			if entries := arrayAt(t, report, key); len(entries) != 0 {
				t.Errorf("report.%s holds %d entries, want none", key, len(entries))
			}
		}
	})

	t.Run("a failed run says why", func(t *testing.T) {
		// Attributes checked: State and Error.
		t.Parallel()

		// The message names the library rather than its mount point: no message
		// this server produces carries an absolute filesystem path.
		const reason = "library root unreachable: Serien"
		handler := newHandler(t, api.Options{Scanner: &stubScanner{current: scanner.Status{
			State:  scanner.StateFailed,
			Counts: &scanner.Counts{},
			Report: &scanner.Report{},
			Error:  reason,
		}}})

		var status gen.ScanStatus
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/admin/scan/status"), &status)

		if status.State != gen.Failed {
			t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Failed)
		}
		if status.Error == nil || *status.Error != reason {
			t.Errorf("ScanStatus.Error = %v, want %q — a failed run with no reason gives the "+
				"household nothing to act on", status.Error, reason)
		}
	})

	t.Run("a report that hit its cap says so, and the count stays the true total", func(t *testing.T) {
		t.Parallel()

		// The two halves of #27 as they reach a client. The scanner caps
		// Report.Unmatched at five hundred entries so that a pathological root — an
		// Extras tree full of files this server does not play — cannot make this
		// response unbounded, and leaves Counts.Unmatched as the uncapped total so
		// that the household is still told how many files the scan could not place.
		// Both have to survive the conversion: a Truncated dropped here is a capped
		// list a client reads as complete, and an unmatchedCount recomputed from the
		// list would understate the root by however much it overshot.
		//
		// A stub scanner rather than a real run, because what is under test is the
		// conversion. internal/scanner's status_test.go drives the same claim
		// through a real scan of a real root with six hundred unplaceable files.
		startedAt := time.Date(2026, 8, 16, 19, 0, 0, 0, time.UTC)
		finishedAt := startedAt.Add(11 * time.Minute)

		tests := []struct {
			name string
			// truncated is the verdict the scanner recorded.
			truncated bool
			// listed is how many entries the report carries.
			listed int
			// total is Counts.Unmatched, which is what unmatchedCount is sourced
			// from and is never the length of the list above.
			total int
		}{
			{
				name:      "an ordinary run, whose list is the whole of what it found",
				truncated: false,
				listed:    2,
				total:     2,
			},
			{
				// Deliberately far shorter than the scanner's cap of 500: the conversion
				// has to copy Truncated, and a fixture whose own length implied the flag
				// could not tell copying from deriving.
				name:      "a run whose list was cut off at the cap",
				truncated: true,
				listed:    3,
				total:     1247,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ScanReport.Truncated, the presence and value of
				// the `truncated` key in the encoded report, the length of
				// `report.unmatched`, and ScanStatus.UnmatchedCount.
				t.Parallel()

				seenAt := startedAt.Add(time.Minute)
				unmatched := make([]library.UnmatchedFile, 0, tc.listed)
				for i := range tc.listed {
					unmatched = append(unmatched, library.UnmatchedFile{
						LibraryID: new("lb_x7a2"),
						Path:      fmt.Sprintf("Extras/%04d.txt", i),
						Reason:    "the file's extension is not one this server plays",
						SeenAt:    seenAt,
					})
				}

				handler := newHandler(t, api.Options{Scanner: &stubScanner{current: scanner.Status{
					State:      scanner.StateCompleted,
					StartedAt:  &startedAt,
					FinishedAt: &finishedAt,
					Counts:     &scanner.Counts{FilesSeen: 3120, Unmatched: tc.total},
					Report:     &scanner.Report{Unmatched: unmatched, Truncated: tc.truncated},
				}}})

				rec := do(t, handler, http.MethodGet, "/api/v1/admin/scan/status")
				if rec.Code != http.StatusOK {
					t.Fatalf("GET the scan status = %d, want %d (body: %s)",
						rec.Code, http.StatusOK, rec.Body)
				}

				var status gen.ScanStatus
				decodeJSON(t, rec, &status)
				if status.Report == nil {
					t.Fatal("ScanStatus.Report is absent for a finished run")
				}
				if status.Report.Truncated != tc.truncated {
					t.Errorf("ScanReport.Truncated = %t, want %t — this is the only thing that "+
						"tells a client whether the list it received is the whole of what the "+
						"scan could not place", status.Report.Truncated, tc.truncated)
				}
				if got := len(status.Report.Unmatched); got != tc.listed {
					t.Errorf("report.unmatched holds %d entries, want the %d the run listed",
						got, tc.listed)
				}

				// A required boolean has to be on the wire in both of its states. If
				// the field were ever omitted when false, a client could not tell a
				// complete list from a server too old to say, and would have to guess.
				report, isObject := decodeObject(t, rec)["report"].(map[string]any)
				if !isObject {
					t.Fatalf("report is %#v, want an object", decodeObject(t, rec)["report"])
				}
				raw, present := report["truncated"]
				if !present {
					t.Fatalf("the encoded report carries no %q key: it is required in the "+
						"contract, and a client cannot default what it never received", "truncated")
				}
				if raw != tc.truncated {
					t.Errorf("report.truncated = %#v, want %t", raw, tc.truncated)
				}

				// unmatchedCount comes from the run's counters and not from the list,
				// which is what keeps it true when the list is capped.
				if status.UnmatchedCount == nil || *status.UnmatchedCount != tc.total {
					t.Fatalf("ScanStatus.UnmatchedCount = %v, want %d — the count is what a "+
						"household is told to trust when the report says it was truncated",
						status.UnmatchedCount, tc.total)
				}
				if tc.truncated && *status.UnmatchedCount == len(status.Report.Unmatched) {
					t.Errorf("ScanStatus.UnmatchedCount = %d, the same as the capped list — a "+
						"count derived from the list would report %d files where the scan found %d",
						*status.UnmatchedCount, tc.listed, tc.total)
				}
			})
		}
	})
}

// newProgressEndpoint builds a handler over an index holding one film, and
// returns it with that film's identifier.
//
// The film is what makes a refusal observable: upsertProgress reads the title
// before it writes, so a body the server would not read has to leave the film
// with no position at all rather than with a wrong one.
func newProgressEndpoint(t *testing.T) (http.Handler, string) {
	t.Helper()

	handler, db := newIndexedHandler(t)
	movie := seedMovie(t, db, seedRoot(t, db, "Filme", library.TypeMovie),
		library.Movie{Title: "Casablanca"})
	return handler, movie.ID
}

// newScanEndpoint builds a handler over a scanner that admits every scan, and
// returns the stub so a scenario can assert whether a request ever reached it.
func newScanEndpoint(t *testing.T) (http.Handler, *stubScanner) {
	t.Helper()

	stub := &stubScanner{startStatus: scanner.Status{State: scanner.StateRunning}}
	return newHandler(t, api.Options{Scanner: stub}), stub
}

// storedPosition returns the position recorded against a film, or nil when
// nobody has started it.
//
// It reads back through getMovie rather than through the index, so what is
// asserted is what a client would be told next — a write that was refused and
// stored anyway is only a bug once somebody can see it.
func storedPosition(t *testing.T, handler http.Handler, movieID string) *gen.Progress {
	t.Helper()

	var film gen.Movie
	decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/movies/"+movieID), &film)
	return film.Progress
}

// assertRefusedBody checks that a response is the 400 the contract describes
// for a body the server would not read. what names the request in a failure.
func assertRefusedBody(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("%s = %d, want %d (body: %s)", what, rec.Code, http.StatusBadRequest, rec.Body)
	}

	var body gen.Error
	decodeJSON(t, rec, &body)
	if got, want := body.Code, "invalid_request"; got != want {
		t.Errorf("%s: Error.Code = %q, want %q — a client branches on the code, never on the "+
			"message", what, got, want)
	}
}

// assertNoEcho checks that a response carries nothing the request put in it,
// and that it names no field either. operation names the one under test.
func assertNoEcho(t *testing.T, rec *httptest.ResponseRecorder, marker, operation string) {
	t.Helper()

	if strings.Contains(rec.Body.String(), marker) {
		t.Errorf("%s: the refusal quotes what was sent: %.200s", operation, rec.Body)
	}

	var body gen.Error
	decodeJSON(t, rec, &body)
	if body.Details != nil {
		t.Errorf("%s: Error.Details = %q, want nothing — a body that would not decode at all has "+
			"no one field to blame", operation, *body.Details)
	}
}

// TestRequestBodyGuards checks the rules both body-taking operations share. See
// the file header for the scenario list.
func TestRequestBodyGuards(t *testing.T) {
	t.Parallel()

	t.Run("a body past the limit is refused even though it would otherwise be accepted", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code on both operations,
		// the position stored afterwards, and the requests the scanner was handed.
		t.Parallel()

		// Both bodies below are valid, closed and within every bound the two
		// handlers check, so the only thing standing between them and being acted
		// on is the size limit — which is the point. Nothing downstream of the
		// decoder could refuse them: it reads a whole value into a growing buffer
		// before it examines one field, so an unknown-field check never sees a
		// megabyte of declared fields and a maxItems check never sees a single
		// enormous string. On a Pi with a gigabyte of memory that is the
		// difference between a bad request and a server that stops answering.

		// The same position, repeated until the body is twice the limit. Every key
		// is one the type declares, and encoding/json takes the last of them, so
		// without the limit this is an ordinary write of 1.
		repeated := strings.Repeat(`"positionSeconds":1,`, serverMaxRequestBody/10)
		handler, movieID := newProgressEndpoint(t)
		rec := send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID,
			`{`+repeated+`"positionSeconds":1}`)
		assertRefusedBody(t, rec, "PUT an oversized position")
		if position := storedPosition(t, handler, movieID); position != nil {
			t.Errorf("an oversized body stored %v; it was refused before it was read", position)
		}

		// One library identifier, two hundred thousand characters long. It is a
		// list of one against a bound of sixty-four, and it names no root, so
		// without the limit the scanner is handed it and goes looking.
		scanHandler, stub := newScanEndpoint(t)
		rec = send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan",
			`{"libraryIds":["`+strings.Repeat("lb", serverMaxRequestBody)+`"]}`)
		assertRefusedBody(t, rec, "POST an oversized scan request")
		if asked := stub.asked(); len(asked) != 0 {
			t.Errorf("the scanner was asked for %+v; a body that was never read names no scan", asked)
		}
	})

	t.Run("a refused body is never quoted back", func(t *testing.T) {
		t.Parallel()

		// The decoder's own error quotes the input that offended it — an unknown
		// field is reported by name — and the input is the caller's. Reflecting it
		// back is how an error body becomes a way to probe a server, and on an
		// oversized body it would also double what the request cost to refuse. The
		// cause goes to the log; the caller gets a fixed sentence and no detail.
		const marker = "padding0"

		tests := []struct {
			name string
			// progressBody and scanBody are the same offence written in each
			// operation's own schema, so that in both cases the marker is the first
			// thing the decoder has to complain about.
			progressBody string
			scanBody     string
		}{
			{
				name:         "a body past the limit, which is never read to its end",
				progressBody: `{"positionSeconds":1,"x":"` + strings.Repeat(marker, serverMaxRequestBody/4),
				scanBody:     `{"full":true,"x":"` + strings.Repeat(marker, serverMaxRequestBody/4),
			},
			{
				name:         "a field name the server does not know, which the decoder repeats",
				progressBody: `{"positionSeconds":1,"` + strings.Repeat(marker, 128) + `":true}`,
				scanBody:     `{"` + strings.Repeat(marker, 128) + `":true}`,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code, Error.Details, and
				// the absence of the marker from the response body.
				t.Parallel()

				handler, movieID := newProgressEndpoint(t)
				rec := send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID,
					tc.progressBody)
				assertRefusedBody(t, rec, "PUT "+tc.name)
				assertNoEcho(t, rec, marker, "upsertProgress")

				scanHandler, _ := newScanEndpoint(t)
				rec = send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan", tc.scanBody)
				assertRefusedBody(t, rec, "POST "+tc.name)
				assertNoEcho(t, rec, marker, "startScan")
			})
		}
	})

	t.Run("two documents in one body are refused and neither takes effect", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code on both operations,
		// the position stored afterwards, and the requests the scanner was handed.
		t.Parallel()

		// A client that sends two positions in one request has a bug, and keeping
		// either of them would hide it: the two differ, so whichever survived would
		// be a position nobody reported and the other would be lost silently.
		handler, movieID := newProgressEndpoint(t)
		assertRefusedBody(t, send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID,
			`{"positionSeconds":1}{"positionSeconds":2}`), "PUT two positions at once")
		if position := storedPosition(t, handler, movieID); position != nil {
			t.Errorf("a doubled body stored %v; neither document may take effect", position)
		}

		// Both halves are requests startScan would accept on their own, and they
		// ask for opposite things — so what is refused here is the second document
		// rather than anything wrong inside either.
		scanHandler, stub := newScanEndpoint(t)
		assertRefusedBody(t, send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan",
			`{"full":false}{"full":true}`), "POST two scan requests at once")
		if asked := stub.asked(); len(asked) != 0 {
			t.Errorf("the scanner was asked for %+v; a body carrying two requests names no one "+
				"scan to run", asked)
		}
	})

	t.Run("a body that is only whitespace means nothing was sent", func(t *testing.T) {
		// Attributes checked: startScan's status code, ScanStatus.State and the
		// LibraryIDs, Full and AllowEmptyRoot it passed on; upsertProgress's
		// status code, Error.Code and Error.Details, and the position stored
		// afterwards.
		t.Parallel()

		// Both operations see the same empty stream, and it means opposite things.
		// The scan body is optional, so nothing sent is the ordinary request — an
		// incremental scan of everything — while a progress update carrying no
		// position is not a progress update at all.
		const blank = "  \n\t  "

		scanHandler, stub := newScanEndpoint(t)
		rec := send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan", blank)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST a blank scan request = %d, want %d (body: %s)",
				rec.Code, http.StatusAccepted, rec.Body)
		}
		var status gen.ScanStatus
		decodeJSON(t, rec, &status)
		if status.State != gen.Running {
			t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Running)
		}
		asked := stub.asked()
		if len(asked) != 1 {
			t.Fatalf("the scanner was asked %d times, want once", len(asked))
		}
		if asked[0].Full || asked[0].AllowEmptyRoot || len(asked[0].LibraryIDs) != 0 {
			t.Errorf("the scanner was handed %+v, want an incremental scan of every root — a "+
				"body nobody sent must not turn into the one request that can empty the index",
				asked[0])
		}

		handler, movieID := newProgressEndpoint(t)
		rec = send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID, blank)
		assertRefusedBody(t, rec, "PUT a blank position")
		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want nothing — a body that would not decode at all has "+
				"no one field to blame", *body.Details)
		}
		if position := storedPosition(t, handler, movieID); position != nil {
			t.Errorf("a blank body stored %v", position)
		}
	})

	t.Run("a body that stops partway is refused by both operations", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code on both operations,
		// the position stored afterwards, and the requests the scanner was handed.
		t.Parallel()

		// The distinction the scan handler turns on: nothing sent is io.EOF and is
		// the ordinary request, while a body that starts and stops short is
		// io.ErrUnexpectedEOF. Reading the second as the first would turn a request
		// somebody meant to send and got wrong into a scan of the whole collection,
		// which is the most expensive thing this server does.
		const truncated = `{"positionSeconds":`

		handler, movieID := newProgressEndpoint(t)
		assertRefusedBody(t, send(t, handler, http.MethodPut, "/api/v1/progress/movie/"+movieID,
			truncated), "PUT a truncated position")
		if position := storedPosition(t, handler, movieID); position != nil {
			t.Errorf("a truncated body stored %v", position)
		}

		scanHandler, stub := newScanEndpoint(t)
		assertRefusedBody(t, send(t, scanHandler, http.MethodPost, "/api/v1/admin/scan", truncated),
			"POST a truncated scan request")
		if asked := stub.asked(); len(asked) != 0 {
			t.Errorf("the scanner was asked for %+v; a truncated body must not become a scan of "+
				"everything", asked)
		}
	})

	t.Run("a body is read only when it is declared as JSON", func(t *testing.T) {
		t.Parallel()

		// Every body below is one its operation accepts when it is declared as
		// JSON, so the declared type is the only thing that can refuse it. A body
		// declared as text or as a form is what a page on another origin can send
		// without the browser asking the server first, which on the two pairing
		// routes is a caller with no credential at all.
		types := []struct {
			name string
			// contentType is the Content-Type header sent; empty sends none.
			contentType string
			// wantRead is whether the body must reach the operation.
			wantRead bool
		}{
			{name: "no Content-Type at all", contentType: ""},
			{name: "text/plain, which a fetch with a string body declares", contentType: "text/plain;charset=UTF-8"},
			{name: "a form encoding", contentType: "application/x-www-form-urlencoded"},
			{name: "a multipart form", contentType: "multipart/form-data; boundary=x"},
			{name: "a JSON type whose parameters do not parse", contentType: "application/json; charset"},
			{name: "a type with nothing after its slash", contentType: "application/"},
			{name: "a +json suffix, which is another media type", contentType: "application/vnd.api+json"},
			{name: "application/json", contentType: "application/json", wantRead: true},
			{name: "application/json in another case, with a charset", contentType: "Application/JSON; charset=utf-8", wantRead: true},
		}

		for _, endpoint := range bodyEndpoints() {
			for _, tc := range types {
				t.Run(endpoint.name+", "+tc.name, func(t *testing.T) {
					// Attributes checked: the status code, Error.Code when refused,
					// and whether the request took effect.
					t.Parallel()

					op := endpoint.build(t)
					rec := sendTyped(t, op.handler, op.method, op.target, op.body, tc.contentType)

					if !tc.wantRead {
						assertRefusedBody(t, rec, endpoint.name+" declared as "+quote(tc.contentType))
						if op.tookEffect != nil && op.tookEffect(t) {
							t.Errorf("%s took effect from a body it refused", endpoint.name)
						}
						return
					}
					if rec.Code != op.accepted {
						t.Fatalf("%s declared as %q = %d, want %d (body: %s)",
							endpoint.name, tc.contentType, rec.Code, op.accepted, rec.Body)
					}
					if op.tookEffect != nil && !op.tookEffect(t) {
						t.Errorf("%s answered %d and took no effect", endpoint.name, rec.Code)
					}
				})
			}
		}
	})

	t.Run("a field name in another case binds as the declared one", func(t *testing.T) {
		t.Parallel()

		// #99 (ADR 0018) accepted encoding/json's case-insensitive name matching on every closed
		// body rather than tightening it. Every field below except startScan's is one
		// the operation cannot answer its success status without, so an upper-cased
		// name that no longer bound would be refused or would miss. startScan's
		// {"full":true} succeeds with or without its field; TestScanHandlers' accepted
		// rows show the mis-cased name reaching the scanner.
		for _, endpoint := range bodyEndpoints() {
			t.Run(endpoint.name, func(t *testing.T) {
				// Attributes checked: the status code, and whether the request took
				// effect.
				t.Parallel()

				op := endpoint.build(t)
				body := upperKeys(t, op.body)
				rec := send(t, op.handler, op.method, op.target, body)
				if rec.Code != op.accepted {
					t.Fatalf("%s with %s = %d, want %d (body: %s)",
						endpoint.name, body, rec.Code, op.accepted, rec.Body)
				}
				if op.tookEffect != nil && !op.tookEffect(t) {
					t.Errorf("%s answered %d and took no effect", endpoint.name, rec.Code)
				}
			})
		}
	})

	t.Run("a scan body with nothing in it is no body whatever it is declared as", func(t *testing.T) {
		t.Parallel()

		// startScan's body is optional, and a client that sends none declares no
		// type for it — so the type check must not turn the ordinary request, an
		// incremental scan of everything, into a refusal. Content is what the check
		// is about, and whitespace is not content.
		tests := []struct {
			name string
			// body is what arrives on the wire.
			body string
			// contentType is the Content-Type header sent; empty sends none.
			contentType string
			// wantScan is whether the scanner must be handed the default scan.
			wantScan bool
		}{
			{name: "an empty body with no declared type", wantScan: true},
			{name: "an empty body declared as text", contentType: "text/plain;charset=UTF-8", wantScan: true},
			{name: "an empty body declared as JSON", contentType: "application/json", wantScan: true},
			{name: "a whitespace body with no declared type", body: " \t\r\n", wantScan: true},
			{name: "a whitespace body declared as text", body: " \t\r\n", contentType: "text/plain;charset=UTF-8", wantScan: true},
			{name: "a whitespace body declared as JSON", body: " \t\r\n", contentType: "application/json", wantScan: true},
			{name: "a stray brace declared as JSON", body: "}", contentType: "application/json"},
			{name: "a stray brace with no declared type", body: "}"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, ScanStatus.State, and the
				// LibraryIDs, Full and AllowEmptyRoot of the request the scanner was
				// handed; or the refusal and that the scanner was never asked.
				t.Parallel()

				handler, stub := newScanEndpoint(t)
				rec := sendTyped(t, handler, http.MethodPost, "/api/v1/admin/scan", tc.body, tc.contentType)

				if !tc.wantScan {
					assertRefusedBody(t, rec, "POST "+tc.name)
					if asked := stub.asked(); len(asked) != 0 {
						t.Errorf("the scanner was asked for %+v by a body it refused", asked)
					}
					return
				}

				if rec.Code != http.StatusAccepted {
					t.Fatalf("POST %s = %d, want %d (body: %s)", tc.name, rec.Code, http.StatusAccepted, rec.Body)
				}
				var status gen.ScanStatus
				decodeJSON(t, rec, &status)
				if status.State != gen.Running {
					t.Errorf("ScanStatus.State = %q, want %q", status.State, gen.Running)
				}
				asked := stub.asked()
				if len(asked) != 1 {
					t.Fatalf("the scanner was asked %d times, want once", len(asked))
				}
				if asked[0].Full || asked[0].AllowEmptyRoot || len(asked[0].LibraryIDs) != 0 {
					t.Errorf("the scanner was handed %+v, want an incremental scan of every root",
						asked[0])
				}
			})
		}
	})
}

// bodyOperation is one request with an otherwise-valid body, aimed at an
// operation that reads one, on a handler built for that request alone.
type bodyOperation struct {
	// handler is the handler the request goes to.
	handler http.Handler
	// method and target address the operation.
	method, target string
	// body is one the operation accepts when it is declared as JSON.
	body string
	// accepted is the status the operation answers that body with once it has
	// been read.
	accepted int
	// tookEffect reports whether the request left something behind, and is nil
	// where the operation leaves nothing this file can read back.
	tookEffect func(t *testing.T) bool
}

// upperKeys returns body, a JSON object, with every top-level name upper-cased,
// failing the test if body is not an object.
//
// Only the names change. The values are carried through as raw JSON, since a
// device code is matched exactly and upper-casing one would make a valid body a
// wrong one; nested objects keep their names too. The names come back sorted
// rather than in body's order. Two names that upper-case alike would collapse
// into one, so a body carrying them fails the test rather than quietly
// shrinking.
func upperKeys(t *testing.T, body string) string {
	t.Helper()

	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}
	upper := make(map[string]json.RawMessage, len(fields))
	for name, value := range fields {
		upper[strings.ToUpper(name)] = value
	}
	if len(upper) != len(fields) {
		t.Fatalf("%s has names that differ only in case; upper-casing them would drop one", body)
	}
	out, err := json.Marshal(upper)
	if err != nil {
		t.Fatalf("encoding %v: %v", upper, err)
	}
	return string(out)
}

// bodyEndpoint is an operation that reads a request body.
type bodyEndpoint struct {
	// name is the operation's name in the contract.
	name string
	// build sets up a fresh handler and returns a request to the operation.
	build func(t *testing.T) bodyOperation
}

// bodyEndpoints lists every operation that reads a request body.
//
// A fresh handler per request keeps the pairing routes' per-address rate limit
// and the global cap on open attempts out of what each request is answered with.
func bodyEndpoints() []bodyEndpoint {
	return []bodyEndpoint{
		{
			name: "startPairing",
			build: func(t *testing.T) bodyOperation {
				return bodyOperation{
					handler:  newHandler(t, api.Options{}),
					method:   http.MethodPost,
					target:   "/api/v1/pairing",
					body:     `{"deviceName":"Kitchen tablet"}`,
					accepted: http.StatusCreated,
				}
			},
		},
		{
			name: "claimPairing",
			build: func(t *testing.T) bodyOperation {
				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")
				return bodyOperation{
					handler:  handler,
					method:   http.MethodPost,
					target:   "/api/v1/pairing/claim",
					body:     `{"deviceCode":` + quote(session.DeviceCode) + `}`,
					accepted: http.StatusAccepted,
				}
			},
		},
		{
			// An approver route, so the JSON-only rule is what keeps a page
			// elsewhere from posting text/plain to it under the household's Home
			// Assistant session without a preflight (approverPatterns, ADR 0038).
			// It reads the device's name back, so it needs a waiting attempt to
			// answer 200, as approvePairing does.
			name: "previewPairing",
			build: func(t *testing.T) bodyOperation {
				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")
				return bodyOperation{
					handler:  handler,
					method:   http.MethodPost,
					target:   "/api/v1/admin/pairing/preview",
					body:     `{"userCode":` + quote(session.UserCode) + `}`,
					accepted: http.StatusOK,
				}
			},
		},
		{
			name: "approvePairing",
			build: func(t *testing.T) bodyOperation {
				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")
				return bodyOperation{
					handler:  handler,
					method:   http.MethodPost,
					target:   "/api/v1/admin/pairing/approve",
					body:     `{"userCode":` + quote(session.UserCode) + `}`,
					accepted: http.StatusOK,
				}
			},
		},
		{
			name: "issuePairing",
			build: func(t *testing.T) bodyOperation {
				handler := newHandler(t, api.Options{})
				return bodyOperation{
					handler:  handler,
					method:   http.MethodPost,
					target:   "/api/v1/admin/pairing",
					body:     `{"deviceName":"Hallway display"}`,
					accepted: http.StatusCreated,
					// An issue mints its device on the spot, so a body that took
					// effect is one more device than the harness paired.
					tookEffect: func(t *testing.T) bool {
						return listedDevices(t, handler).Total > 1
					},
				}
			},
		},
		{
			name: "upsertProgress",
			build: func(t *testing.T) bodyOperation {
				handler, movieID := newProgressEndpoint(t)
				return bodyOperation{
					handler: handler,
					method:  http.MethodPut,
					target:  "/api/v1/progress/movie/" + movieID,
					// Every field, so that every name ProgressUpdate declares is
					// sent through the matrices below, the mis-cased one included.
					body:     `{"positionSeconds":120,"completed":false,"writtenAt":"2026-08-14T20:15:00.250Z"}`,
					accepted: http.StatusOK,
					tookEffect: func(t *testing.T) bool {
						return storedPosition(t, handler, movieID) != nil
					},
				}
			},
		},
		{
			name: "startScan",
			build: func(t *testing.T) bodyOperation {
				handler, stub := newScanEndpoint(t)
				return bodyOperation{
					handler:  handler,
					method:   http.MethodPost,
					target:   "/api/v1/admin/scan",
					body:     `{"full":true}`,
					accepted: http.StatusAccepted,
					tookEffect: func(*testing.T) bool {
						return len(stub.asked()) != 0
					},
				}
			},
		},
	}
}
