package scanner

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// reconcileSeries turns the indexed files under a series root into series,
// seasons and episodes.
//
// The files are grouped by their first path segment and each group is handed to
// internal/naming whole, because the numbering rules need the whole series:
// deciding how one season folder is numbered requires the previous season's
// highest number, and "previous" requires the seasons in order.
//
// Only the files that came out of the probe pass with a row are handed over. A
// file ffprobe refused is not an episode, and leaving it out of the numbering is
// the same answer as leaving it out of the index — it is already in the report,
// with a reason.
func (s *Scanner) reconcileSeries(
	ctx context.Context,
	lib library.Library,
	current map[string]library.MediaFile,
	removed []library.MediaFile,
	index rootIndex,
	summary *LibrarySummary,
) ([]finding, error) {
	var findings []finding
	ambiguous := 0

	// A series that lost an episode has changed, even though nothing below it
	// will be written this run. Driven off the rows the removal pass actually
	// deleted rather than off what the walk found: a file whose stat failed is
	// missing from current but keeps its row, and stamping its series would move
	// an updated_at that nothing behind it moved. The mapping from a file to its
	// series comes from the snapshot taken before the removal, which is the only
	// place it still exists.
	touched := make(map[string]struct{})
	for _, stored := range removed {
		if episode, wasEpisode := index.episodes[stored.ID]; wasEpisode {
			touched[episode.SeriesID] = struct{}{}
		}
	}

	folders := make(map[string][]string)
	for relPath := range current {
		folder, below, nested := strings.Cut(relPath, "/")
		if !nested {
			// A file lying directly in the series root has no series folder to
			// belong to, let alone a season one. It is never handed to
			// ParseSeries, which validates the folder name it is given and would
			// reject the entire batch along with it.
			findings = append(findings, finding{relPath, naming.ReasonNoSeasonFolder})
			continue
		}
		folders[folder] = append(folders[folder], below)
	}

	// Sorted because a map's iteration order is randomised and the log lines and
	// report entries below would otherwise vary between two scans of one
	// unchanged library. The paths within a folder need no such treatment:
	// ParseSeries takes them in any order and sorts what it returns.
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		parsed, unmatched := naming.ParseSeries(folder, folders[folder])
		for _, item := range unmatched {
			findings = append(findings, finding{item.Path, item.Reason})
		}
		if len(parsed.Seasons) == 0 {
			// Nothing below the folder could be placed, and every path is
			// accounted for in the unmatched entries above. Writing a series row
			// with no seasons would put an empty tile in the library, which the
			// prune would then remove again on the next scan.
			continue
		}

		seriesID, changed, err := s.upsertSeries(ctx, lib, parsed, index)
		if err != nil {
			return nil, err
		}
		if changed {
			touched[seriesID] = struct{}{}
		}

		// Collected across every season and written once below, rather than one
		// season at a time. An episode can move between seasons — a season
		// folder renumbered shifts its files into slots another season's files
		// still hold — and a queue scoped to one season cannot see the write
		// that would free its slot, so it would stall and report a file as a
		// duplicate of something that was about to move out of its way.
		var queue []pendingEpisode

		for _, season := range parsed.Seasons {
			if season.NumberingMode == library.NumberingAmbiguous {
				ambiguous++
				// Logged rather than reported: the contract's scan report counts
				// ambiguous seasons per root but has nowhere to name them, and
				// an operator deciding what to override needs to know which
				// season it was. No path is logged — the folder names are what
				// identify it.
				s.logger.InfoContext(ctx, "a season's episode numbering could not be classified",
					"library", lib.Name, "series", parsed.FolderName, "season", season.FolderName)
			}

			seasonID, seasonChanged, err := s.upsertSeason(ctx, seriesID, season, index)
			if err != nil {
				return nil, err
			}
			if seasonChanged {
				touched[seriesID] = struct{}{}
			}

			queue = append(queue, pendingEpisodes(seriesID, seasonID, season, current, index)...)
		}

		episodeFindings, episodeChanged, err := s.writeEpisodes(ctx, queue)
		if err != nil {
			return nil, err
		}
		findings = append(findings, episodeFindings...)
		if episodeChanged {
			touched[seriesID] = struct{}{}
		}
	}

	now := time.Now()
	for _, seriesID := range slices.Sorted(maps.Keys(touched)) {
		if err := s.db.Series().Touch(ctx, seriesID, now); err != nil {
			return nil, err
		}
	}

	if err := s.prune(ctx, lib); err != nil {
		return nil, err
	}

	summary.AmbiguousSeasons = &ambiguous
	return findings, nil
}

// upsertSeries writes a series row when it is new or its parsed detail moved,
// and returns its identifier either way.
func (s *Scanner) upsertSeries(
	ctx context.Context,
	lib library.Library,
	parsed naming.ParsedSeries,
	index rootIndex,
) (string, bool, error) {
	want := library.Series{
		LibraryID:  lib.ID,
		FolderName: parsed.FolderName,
		Title:      parsed.Title,
		Year:       parsed.Year,
	}

	have, known := index.series[parsed.FolderName]
	if known {
		want.ImageID = have.ImageID
		if have.Title == want.Title && samePtr(have.Year, want.Year) {
			return have.ID, false, nil
		}
	}

	stored, err := s.db.Series().Upsert(ctx, want)
	if err != nil {
		return "", false, err
	}
	return stored.ID, true, nil
}

// upsertSeason writes a season row when it is new or its parsed detail moved,
// and returns its identifier either way.
//
// The identifier is threaded to the episodes rather than looked up again,
// because the season row that has just been written is by definition the one
// they belong to — and a season whose folder was renamed keeps its identifier,
// so re-reading it would only be a chance to disagree.
func (s *Scanner) upsertSeason(
	ctx context.Context,
	seriesID string,
	parsed naming.ParsedSeason,
	index rootIndex,
) (string, bool, error) {
	want := library.Season{
		SeriesID:      seriesID,
		Number:        parsed.Number,
		FolderName:    parsed.FolderName,
		Title:         parsed.Title,
		NumberingMode: parsed.NumberingMode,
	}

	have, known := index.seasons[seriesID][parsed.Number]
	if known && have.FolderName == want.FolderName &&
		samePtr(have.Title, want.Title) && have.NumberingMode == want.NumberingMode {
		return have.ID, false, nil
	}

	stored, err := s.db.Seasons().Upsert(ctx, want)
	if err != nil {
		return "", false, err
	}
	return stored.ID, true, nil
}

// pendingEpisode is an episode row waiting to be written, kept with the path it
// came from so that a file which cannot be placed can be named in the report.
type pendingEpisode struct {
	// path is the file's path below the library root.
	path string
	// episode is the row as the parser resolved it.
	episode library.Episode
}

// pendingEpisodes turns one season's parsed episodes into the rows that would
// have to be written, dropping the ones the index already agrees with.
//
// It writes nothing itself. The whole series is queued before anything is
// written, because an episode can move between seasons and a queue that could
// not see the write freeing its slot would give up on it.
func pendingEpisodes(
	seriesID, seasonID string,
	parsed naming.ParsedSeason,
	current map[string]library.MediaFile,
	index rootIndex,
) []pendingEpisode {
	queue := make([]pendingEpisode, 0, len(parsed.Episodes))

	for _, parsedEpisode := range parsed.Episodes {
		file, indexed := current[parsedEpisode.Path]
		if !indexed {
			// Unreachable: only indexed paths are handed to the parser. Skipped
			// rather than assumed, because an episode with no file to play from
			// cannot be written at all.
			continue
		}

		want := library.Episode{
			SeriesID:        seriesID,
			SeasonID:        seasonID,
			MediaFileID:     file.ID,
			SeasonNumber:    parsedEpisode.SeasonNumber,
			EpisodeNumber:   parsedEpisode.EpisodeNumber,
			AbsoluteNumber:  parsedEpisode.AbsoluteNumber,
			Title:           parsedEpisode.Title,
			DurationSeconds: file.DurationSeconds,
		}

		have, known := index.episodes[file.ID]
		if known {
			// Carried rather than dropped: Upsert writes every column it is
			// given, and rewriting an episode must not throw away the thumbnail
			// a scan generated for it.
			want.ImageID = have.ImageID
			if episodeUnchanged(have, want) {
				continue
			}
		}
		queue = append(queue, pendingEpisode{parsedEpisode.Path, want})
	}
	return queue
}

// writeEpisodes writes a series' queued episodes, retrying the ones whose slot
// is still held, and reports the files that never got one.
//
// An episode slot is unique within a season, so a season whose numbering shifted
// writes rows into slots the files that have not moved yet still hold. The
// removal pass has already freed the slots of files that have gone, so what is
// left is genuinely a shift, and a shift is a chain rather than a cycle: writing
// the end of the chain first frees the next link.
//
// Which end that is depends on the direction, and the scanner cannot know it
// without modelling the whole permutation — so the passes alternate. Descending
// resolves an upward shift in one pass, ascending resolves a downward one, and
// alternating bounds a pure shift of any size at two passes instead of one per
// episode. That matters on the hardware this runs on: each write is its own
// transaction against a single writer connection, so a season of several
// thousand files retried one at a time is hours of a saturated SD card.
//
// The loop terminates whatever the numbers look like — a pass that frees no slot
// returns. What the shift argument buys is that the files reported at that point
// are genuinely unplaceable rather than victims of the order they were retried
// in.
func (s *Scanner) writeEpisodes(ctx context.Context, queue []pendingEpisode) ([]finding, bool, error) {
	changed := false

	for pass := 0; len(queue) > 0; pass++ {
		descending := pass%2 == 0
		slices.SortFunc(queue, func(a, b pendingEpisode) int {
			order := cmp.Or(
				cmp.Compare(a.episode.SeasonNumber, b.episode.SeasonNumber),
				cmp.Compare(a.episode.EpisodeNumber, b.episode.EpisodeNumber),
			)
			if descending {
				return -order
			}
			return order
		})

		var blocked []pendingEpisode
		for _, item := range queue {
			if _, err := s.db.Episodes().Upsert(ctx, item.episode); err != nil {
				// storage collapses every SQLite constraint into ErrConflict, so
				// reading it as "another file holds this slot" is only sound
				// because the series, season and media_file rows this episode
				// references were all written moments ago in this same pass.
				// That leaves the unique index on (season_id, episode_number) as
				// the only constraint a well-formed row can still violate.
				if errors.Is(err, storage.ErrConflict) {
					blocked = append(blocked, item)
					continue
				}
				return nil, changed, err
			}
			changed = true
		}

		if len(blocked) == len(queue) && !descending {
			// Neither direction freed anything, so no later pass will either.
			// The loser is recorded with the same reason internal/naming gives
			// for two files claiming one slot within a single parse, so the
			// household sees one explanation for one condition.
			findings := make([]finding, 0, len(blocked))
			for _, item := range blocked {
				findings = append(findings, finding{item.path, naming.ReasonDuplicateEpisode})
			}
			slices.SortFunc(findings, func(a, b finding) int { return cmp.Compare(a.path, b.path) })
			return findings, changed, nil
		}
		queue = blocked
	}
	return nil, changed, nil
}

// episodeUnchanged reports whether a stored episode already says what the scan
// would write.
//
// SeriesID is deliberately not compared. An episode is looked up by the file it
// plays from, and a file cannot change series without changing the folder it
// lives under — which makes it a different path, a different media_file row, and
// so a different episode altogether.
func episodeUnchanged(have, want library.Episode) bool {
	return have.SeasonID == want.SeasonID &&
		have.SeasonNumber == want.SeasonNumber &&
		have.EpisodeNumber == want.EpisodeNumber &&
		samePtr(have.AbsoluteNumber, want.AbsoluteNumber) &&
		have.Title == want.Title &&
		samePtr(have.DurationSeconds, want.DurationSeconds) &&
		samePtr(have.ImageID, want.ImageID)
}

// prune removes the season and series rows nothing points at any more.
//
// The cascade from media_file reaches an episode but not the season it hung
// from, so a season folder emptied on the mount would otherwise leave a row a
// series listing still counts. Seasons go first: a series is empty only once its
// last season has gone.
//
// This runs only for a root whose walk completed, which is what the whole of
// scanRoot's ordering guarantees — a partial walk has seen none of the episodes
// it did not reach, and every season below that point would look empty.
func (s *Scanner) prune(ctx context.Context, lib library.Library) error {
	seasons, err := s.db.Seasons().DeleteEmptyForLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}
	series, err := s.db.Series().DeleteEmptyForLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}

	if seasons > 0 || series > 0 {
		s.logger.InfoContext(ctx, "removed empty seasons and series",
			"library", lib.Name, "seasons", seasons, "series", series)
	}
	return nil
}
