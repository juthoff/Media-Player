package api

import (
	"errors"
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// ListSeries serves every indexed series under a configured root, ordered by
// title.
//
// The season and episode counts come back from the same query as the rows,
// which is why a list of a hundred series is still one query. A series under a
// root this boot was not configured with is left out, as ListMovies leaves out
// a film, and the list is streamed as ListMovies streams its own.
//
// A second query, also one whatever the number of series, reads the cover and
// the portrait of the season the household is in for each, which
// withCurrentCover puts ahead of what the row stores (ADRs 0045 and 0046).
func (s *Server) ListSeries(w http.ResponseWriter, r *http.Request) {
	all, err := s.db.Series().List(r.Context(), "")
	if err != nil {
		s.internalError(w, r, err, "listSeries")
		return
	}

	covers, err := s.db.Progress().ListCurrentSeasonCovers(r.Context(), library.HouseholdUserID, "")
	if err != nil {
		s.internalError(w, r, err, "listSeries")
		return
	}

	writeList(s, w, r, all,
		func(series library.Series) bool { return s.configured(series.LibraryID) },
		func(series library.Series) gen.SeriesSummary {
			return seriesSummary(withCurrentCover(series, covers))
		})
}

// withCurrentCover returns series carrying the cover and the portrait of the
// season the household is in, where covers — ProgressRepo.ListCurrentSeasonCovers'
// answer — has them for it, and series as it is otherwise (ADRs 0045 and
// 0046). Each picture is put ahead on its own: a season with a cover and no
// portrait, which is every postered season until the first scan after the
// portrait was introduced, leaves the portrait as the series row stores it,
// which may be another season's. They are chosen here, when a series
// is read, because they move with what the household watches and no scan runs
// in between.
func withCurrentCover(series library.Series, covers map[string]library.SeriesCover) library.Series {
	cover := covers[series.ID]
	if cover.ImageID != nil {
		series.ImageID = cover.ImageID
	}
	if cover.PosterID != nil {
		series.PosterID = cover.PosterID
	}
	return series
}

// GetSeries serves one series with its seasons and every episode inside them.
//
// Five queries whatever the size of the series: the series row, its seasons in
// number order, all of its episodes in one call ordered by season and then by
// episode number, every position the household has recorded in those
// episodes (#1329), and the cover and portrait of the season the household is
// in (ADRs 0045 and 0046). Asking for each season's episodes, or each episode's
// position, separately would be the obvious shape and would put a query per
// season or per episode on a database with one writer and an SD card
// underneath it.
//
// The order the contract requires is the order the index already holds. The
// scanner resolved each season's numbering mode when it wrote the rows, so
// episode_number is the season-relative number and sorting by it is sorting by
// the resolved number — which is not what sorting the filenames would give for
// an absolutely numbered season.
//
// A series under a root this boot was not configured with answers the 404 an
// unknown one does.
func (s *Server) GetSeries(w http.ResponseWriter, r *http.Request, id gen.SeriesId) {
	ctx := r.Context()

	series, err := s.db.Series().Get(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.missing(w, r, "no series with that identifier")
			return
		}
		s.internalError(w, r, err, "getSeries")
		return
	}
	if !s.configured(series.LibraryID) {
		s.missing(w, r, "no series with that identifier")
		return
	}

	seasons, err := s.db.Seasons().ListBySeries(ctx, series.ID)
	if err != nil {
		s.internalError(w, r, err, "getSeries")
		return
	}

	episodes, err := s.db.Episodes().ListBySeries(ctx, series.ID)
	if err != nil {
		s.internalError(w, r, err, "getSeries")
		return
	}

	positions, err := s.db.Progress().ListEpisodesBySeries(ctx, library.HouseholdUserID, series.ID)
	if err != nil {
		s.internalError(w, r, err, "getSeries")
		return
	}

	// The listing's rule, so the detail's image is the card's.
	covers, err := s.db.Progress().ListCurrentSeasonCovers(ctx, library.HouseholdUserID, series.ID)
	if err != nil {
		s.internalError(w, r, err, "getSeries")
		return
	}

	s.writeJSON(w, r, http.StatusOK, seriesDetail(withCurrentCover(series, covers), seasons, episodes, positions))
}

// GetEpisode serves one episode with its probed media details and the
// household's position in it.
//
// The series is fetched for its title, which the contract requires on an
// episode so that a player opened straight from a continue-watching row can name
// the series without a second request — and for its root, since an episode
// carries none of its own: one under a root this boot was not configured with
// answers the 404 an unknown episode does, before its file, sidecars or
// position is read.
func (s *Server) GetEpisode(w http.ResponseWriter, r *http.Request, id gen.EpisodeId) {
	ctx := r.Context()

	episode, err := s.db.Episodes().Get(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.missing(w, r, "no episode with that identifier")
			return
		}
		s.internalError(w, r, err, "getEpisode")
		return
	}

	series, err := s.db.Series().Get(ctx, episode.SeriesID)
	if err != nil {
		s.internalError(w, r, err, "getEpisode")
		return
	}
	if !s.configured(series.LibraryID) {
		s.missing(w, r, "no episode with that identifier")
		return
	}

	file, err := s.db.MediaFiles().GetWithTracks(ctx, episode.MediaFileID)
	if err != nil {
		s.internalError(w, r, err, "getEpisode")
		return
	}

	// A separate read from the tracks, for the reason GetMovie gives.
	sidecars, err := s.db.SidecarSubtitles().ListByFile(ctx, file.ID)
	if err != nil {
		s.internalError(w, r, err, "getEpisode")
		return
	}

	progress, err := s.progressFor(ctx, library.ItemEpisode, episode.ID)
	if err != nil {
		s.internalError(w, r, err, "getEpisode")
		return
	}

	s.writeJSON(w, r, http.StatusOK, episodeDetail(episode, series.Title, file, sidecars, progress))
}
