package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// ListMovies serves every indexed film under a configured root, ordered by
// title.
//
// The empty library identifier asks storage for every root in the index at
// once rather than for one: the contract has no library filter, because a
// household browsing its films does not think about which mount they came from.
// That includes roots this boot was not configured with, which are left out
// here rather than in the query (see configured); with no paging, total still
// counts exactly what is listed.
func (s *Server) ListMovies(w http.ResponseWriter, r *http.Request) {
	movies, err := s.db.Movies().List(r.Context(), "")
	if err != nil {
		s.internalError(w, r, err, "listMovies")
		return
	}

	items := make([]gen.MovieSummary, 0, len(movies))
	for _, movie := range movies {
		if !s.configured(movie.LibraryID) {
			continue
		}
		items = append(items, movieSummary(movie))
	}
	s.writeJSON(w, r, http.StatusOK, gen.MovieList{Items: items, Total: len(items)})
}

// GetMovie serves one film with its probed media details and the household's
// position in it.
//
// Four reads, and only the first can 404 — for a film the index does not
// hold, or one under a root this boot was not configured with, which answers
// the same. A film with no recorded position is the ordinary case rather than a
// failure, so a missing progress row is folded into an omitted field instead of
// an error.
//
// The file with its tracks and the sidecars beside it are two separate reads,
// not one snapshot. A scan committing between them can pair an older track list
// with a newer sidecar list; both are states the index really held, and the
// next request sees them agree, so it is not worth a transaction spanning two
// repositories.
func (s *Server) GetMovie(w http.ResponseWriter, r *http.Request, id gen.MovieId) {
	ctx := r.Context()

	movie, err := s.db.Movies().Get(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.missing(w, r, "no movie with that identifier")
			return
		}
		s.internalError(w, r, err, "getMovie")
		return
	}
	if !s.configured(movie.LibraryID) {
		s.missing(w, r, "no movie with that identifier")
		return
	}

	file, err := s.db.MediaFiles().GetWithTracks(ctx, movie.MediaFileID)
	if err != nil {
		s.internalError(w, r, err, "getMovie")
		return
	}

	sidecars, err := s.db.SidecarSubtitles().ListByFile(ctx, file.ID)
	if err != nil {
		s.internalError(w, r, err, "getMovie")
		return
	}

	progress, err := s.progressFor(ctx, library.ItemMovie, movie.ID)
	if err != nil {
		s.internalError(w, r, err, "getMovie")
		return
	}

	s.writeJSON(w, r, http.StatusOK, movieDetail(movie, file, sidecars, progress))
}

// progressFor reads the household's position in a title, returning nil rather
// than an error when there is none.
//
// Every detail response carries progress as an optional field, so the one
// storage error worth distinguishing here is the one that is not an error at
// all: a title nobody has started.
func (s *Server) progressFor(ctx context.Context, itemType library.ItemType, itemID string) (*library.Progress, error) {
	progress, err := s.db.Progress().Get(ctx, library.HouseholdUserID, itemType, itemID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &progress, nil
}
