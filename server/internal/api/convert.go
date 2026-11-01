package api

import (
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// This file is the per-item translation between what the index stores and what
// the contract serves, kept apart from the handlers so each of those reads as
// query then write. The list envelopes are the exception and stay in the
// handlers: items and total are assembled where the rows are counted.
//
// Two shapes recur and are worth naming once. Optional fields are pointers on
// both sides and are copied straight across, so a value the index does not hold
// is omitted from the response rather than sent as a zero — the contract draws
// that distinction deliberately in several places, and "null duration" means
// "not probed" while zero would mean "instantaneous". Required arrays are
// materialised even when empty, because a nil slice encodes as JSON null and
// every list in the contract is required.

// device converts a paired device for a response.
//
// It carries no token and no hash, because library.Device holds neither: the
// value a request is authenticated against never leaves internal/storage, so
// there is nothing here for a careless field to disclose.
//
// Both timestamps are optional on both sides and copied straight across. A null
// pairedAt is what distinguishes a device that has been approved and has not
// collected its token from one that really paired, and a null lastSeenAt is what
// says a device has made no request since — which, for a device that paired and
// then went quiet, is the signal that it is the one to revoke.
func deviceResponse(d library.Device) gen.Device {
	return gen.Device{
		Id:         d.ID,
		Name:       d.Name,
		PairedAt:   d.PairedAt,
		LastSeenAt: d.LastSeenAt,
	}
}

// genresBody converts a title's genres for a response: nil for none, so the
// field is omitted rather than sent as an empty array, which the contract's
// minItems forbids.
func genresBody(genres []string) *gen.Genres {
	if len(genres) == 0 {
		return nil
	}
	return &genres
}

// movieSummary converts a movie for a list response.
//
// Description is left off on purpose: the contract keeps a listing's items
// small, and a plot is the detail page's to fetch, through movieDetail. Genres
// are a few short words, and what a list filters by, so they stay on.
func movieSummary(movie library.Movie) gen.MovieSummary {
	return gen.MovieSummary{
		Id:              movie.ID,
		LibraryId:       movie.LibraryID,
		Title:           movie.Title,
		Year:            movie.Year,
		DurationSeconds: movie.DurationSeconds,
		ImageId:         movie.ImageID,
		Genres:          genresBody(movie.Genres),
	}
}

// movieDetail converts a movie, the file it was probed from and any recorded
// position into a detail response.
//
// progress is nil when the household has not started the film, which is what the
// contract's omitted field means.
func movieDetail(movie library.Movie, file library.MediaFile, progress *library.Progress) gen.Movie {
	return gen.Movie{
		Id:              movie.ID,
		LibraryId:       movie.LibraryID,
		Title:           movie.Title,
		Year:            movie.Year,
		DurationSeconds: movie.DurationSeconds,
		ImageId:         movie.ImageID,
		Genres:          genresBody(movie.Genres),
		Description:     movie.Description,
		MediaInfo:       mediaInfo(file),
		Progress:        progressBody(progress),
		AddedAt:         movie.AddedAt,
		UpdatedAt:       movie.UpdatedAt,
	}
}

// seriesSummary converts a series for a list response.
//
// Description is left off for the reason movieSummary gives; seriesDetail
// carries it. Genres stay on, as they do there.
func seriesSummary(series library.Series) gen.SeriesSummary {
	return gen.SeriesSummary{
		Id:           series.ID,
		LibraryId:    series.LibraryID,
		Title:        series.Title,
		Year:         series.Year,
		ImageId:      series.ImageID,
		Genres:       genresBody(series.Genres),
		SeasonCount:  series.SeasonCount,
		EpisodeCount: series.EpisodeCount,
	}
}

// seriesDetail assembles a series with its seasons and their episodes.
//
// episodes is every episode of the series in one slice, ordered by season and
// then by episode number, which is how storage returns them and the order the
// contract requires. Grouping here rather than querying per season is what keeps
// a series of twelve seasons three queries rather than fourteen; the lookup is
// built from the seasons rather than from the episodes so that a season with no
// episodes still appears, empty, as the contract's required array.
func seriesDetail(series library.Series, seasons []library.Season, episodes []library.Episode) gen.Series {
	bySeason := make(map[string][]gen.EpisodeSummary, len(seasons))
	for _, season := range seasons {
		bySeason[season.ID] = []gen.EpisodeSummary{}
	}
	// The seasons are the authority. An episode whose SeasonID is not among them
	// lands in a bucket nothing reads, so it leaves the response with no error
	// and no log line — which the season_id foreign key should make impossible,
	// and which is why the two reads have to stay a superset relationship.
	for _, episode := range episodes {
		bySeason[episode.SeasonID] = append(bySeason[episode.SeasonID], episodeSummary(episode))
	}

	converted := make([]gen.Season, 0, len(seasons))
	for _, season := range seasons {
		converted = append(converted, gen.Season{
			Id:            season.ID,
			SeriesId:      season.SeriesID,
			Number:        season.Number,
			Title:         season.Title,
			Description:   season.Description,
			NumberingMode: gen.NumberingMode(season.NumberingMode),
			EpisodeCount:  season.EpisodeCount,
			Episodes:      bySeason[season.ID],
		})
	}

	return gen.Series{
		Id:           series.ID,
		LibraryId:    series.LibraryID,
		Title:        series.Title,
		Year:         series.Year,
		ImageId:      series.ImageID,
		Genres:       genresBody(series.Genres),
		Description:  series.Description,
		SeasonCount:  series.SeasonCount,
		EpisodeCount: series.EpisodeCount,
		Seasons:      converted,
		AddedAt:      series.AddedAt,
		UpdatedAt:    series.UpdatedAt,
	}
}

// episodeSummary converts an episode for a season listing.
//
// EpisodeNumber is copied rather than computed: the scanner resolved it against
// the season's numbering mode when it wrote the row, so what is stored is
// already the season-relative number, with the number as written kept alongside
// in AbsoluteNumber where the file's folder was numbered absolutely. That folder
// normally gave the season its mode too, but a season row relabelled by a
// winning folder can list episodes that still carry one, so AbsoluteNumber is
// copied as stored, never derived from the season's mode.
//
// Unlike the movie and series summaries it carries Description: an episode
// summary only ever appears inside a series detail, which is a detail page,
// not a listing.
func episodeSummary(episode library.Episode) gen.EpisodeSummary {
	return gen.EpisodeSummary{
		Id:              episode.ID,
		SeriesId:        episode.SeriesID,
		SeasonId:        episode.SeasonID,
		SeasonNumber:    episode.SeasonNumber,
		EpisodeNumber:   episode.EpisodeNumber,
		AbsoluteNumber:  episode.AbsoluteNumber,
		Title:           episode.Title,
		DurationSeconds: episode.DurationSeconds,
		ImageId:         episode.ImageID,
		Genres:          genresBody(episode.Genres),
		Description:     episode.Description,
	}
}

// episodeDetail converts an episode, its series title, the file it was probed
// from and any recorded position into a detail response.
func episodeDetail(episode library.Episode, seriesTitle string, file library.MediaFile, progress *library.Progress) gen.Episode {
	return gen.Episode{
		Id:              episode.ID,
		SeriesId:        episode.SeriesID,
		SeasonId:        episode.SeasonID,
		SeasonNumber:    episode.SeasonNumber,
		EpisodeNumber:   episode.EpisodeNumber,
		AbsoluteNumber:  episode.AbsoluteNumber,
		Title:           episode.Title,
		DurationSeconds: episode.DurationSeconds,
		ImageId:         episode.ImageID,
		Genres:          genresBody(episode.Genres),
		Description:     episode.Description,
		SeriesTitle:     seriesTitle,
		MediaInfo:       mediaInfo(file),
		Progress:        progressBody(progress),
		AddedAt:         episode.AddedAt,
		UpdatedAt:       episode.UpdatedAt,
	}
}

// mediaInfo converts what ffprobe read from a file.
//
// Six of the contract's fields are required and all six are nullable columns in
// the index, because a probe that fails records what it managed to read. The
// combination cannot arise for a title that is served: the scanner drops the
// entry for a file ffprobe refused, so a movie or an episode row only exists
// where the probe succeeded. The dereferences are still guarded — a required
// field sent as a zero is a wrong number, and a nil dereference is a 500 for a
// whole detail page.
func mediaInfo(file library.MediaFile) gen.MediaInfo {
	size := file.SizeBytes
	return gen.MediaInfo{
		Container:         derefOr(file.Container, ""),
		VideoCodec:        derefOr(file.VideoCodec, ""),
		AudioCodec:        derefOr(file.AudioCodec, ""),
		DurationSeconds:   derefOr(file.DurationSeconds, 0),
		Width:             derefOr(file.Width, 0),
		Height:            derefOr(file.Height, 0),
		BitrateBps:        file.BitrateBps,
		SizeBytes:         &size,
		Faststart:         file.Faststart,
		Playable:          file.Playable,
		PlayabilityReason: file.PlayabilityReason,
	}
}

// progressBody converts a recorded position, passing nil through so that a title
// nobody has started carries no progress field at all.
func progressBody(progress *library.Progress) *gen.Progress {
	if progress == nil {
		return nil
	}
	body := progressValue(*progress)
	return &body
}

// progressValue converts a recorded position.
func progressValue(progress library.Progress) gen.Progress {
	return gen.Progress{
		ItemType:        gen.ItemType(progress.ItemType),
		ItemId:          progress.ItemID,
		PositionSeconds: progress.PositionSeconds,
		DurationSeconds: progress.DurationSeconds,
		Completed:       progress.Completed,
		UpdatedAt:       progress.UpdatedAt,
	}
}

// continueWatchingItem converts one unfinished title.
func continueWatchingItem(item library.ContinueWatchingItem) gen.ContinueWatchingItem {
	return gen.ContinueWatchingItem{
		ItemType:        gen.ItemType(item.ItemType),
		ItemId:          item.ItemID,
		Title:           item.Title,
		SeriesTitle:     item.SeriesTitle,
		SeasonNumber:    item.SeasonNumber,
		EpisodeNumber:   item.EpisodeNumber,
		ImageId:         item.ImageID,
		PositionSeconds: item.PositionSeconds,
		DurationSeconds: item.DurationSeconds,
		UpdatedAt:       item.UpdatedAt,
	}
}

// scanStatus converts the scanner's view of a run.
//
// The two types were built to match, so this is a field copy rather than a
// translation. The one asymmetry is the counters: the scanner holds them in a
// Counts that is nil until a run has happened, and the contract carries them as
// five separately optional fields whose absence means "no run to count" — which
// is not the same as five zeroes.
func scanStatus(status scanner.Status) gen.ScanStatus {
	body := gen.ScanStatus{
		State:            gen.ScanState(status.State),
		StartedAt:        status.StartedAt,
		FinishedAt:       status.FinishedAt,
		CurrentLibraryId: status.CurrentLibraryID,
		Report:           scanReport(status.Report),
	}
	if counts := status.Counts; counts != nil {
		// Safe to point into: Status hands out its own copy of the counters, so
		// these five addresses cannot alias a run in flight.
		body.FilesSeen = &counts.FilesSeen
		body.FilesAdded = &counts.FilesAdded
		body.FilesUpdated = &counts.FilesUpdated
		body.FilesRemoved = &counts.FilesRemoved
		body.UnmatchedCount = &counts.Unmatched
	}
	if status.Error != "" {
		body.Error = &status.Error
	}
	return body
}

// scanReport converts a finished run's detail, passing nil through so that a run
// still in flight carries no report.
//
// Truncated is copied rather than derived. Recomputing it from the list's length
// would call a run that found exactly the cap's worth of unplaceable files
// truncated, and would go on being wrong in the same direction if either side
// ever moved its bound. The total that contradicts such a list is not here
// either: it rides on ScanStatus as unmatchedCount, sourced from the run's
// counters.
func scanReport(report *scanner.Report) *gen.ScanReport {
	if report == nil {
		return nil
	}

	libraries := make([]gen.LibraryScanSummary, 0, len(report.Libraries))
	for _, summary := range report.Libraries {
		libraries = append(libraries, gen.LibraryScanSummary{
			LibraryId:        summary.LibraryID,
			Name:             summary.Name,
			Type:             gen.LibraryType(summary.Type),
			FilesSeen:        summary.FilesSeen,
			FilesAdded:       summary.FilesAdded,
			FilesUpdated:     summary.FilesUpdated,
			FilesRemoved:     summary.FilesRemoved,
			AmbiguousSeasons: summary.AmbiguousSeasons,
		})
	}

	unmatched := make([]gen.UnmatchedFile, 0, len(report.Unmatched))
	for _, file := range report.Unmatched {
		seenAt := file.SeenAt
		unmatched = append(unmatched, gen.UnmatchedFile{
			LibraryId: file.LibraryID,
			Path:      file.Path,
			Reason:    file.Reason,
			SeenAt:    &seenAt,
		})
	}

	return &gen.ScanReport{Libraries: libraries, Unmatched: unmatched, Truncated: report.Truncated}
}

// derefOr returns what p points at, or fallback when it points at nothing.
func derefOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}
