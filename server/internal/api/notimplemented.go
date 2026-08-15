package api

import (
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// notImplemented answers an operation the contract declares but this build does
// not serve.
//
// 501 rather than 404, 500 or 503: the route exists, nothing failed, and
// retrying will not help until a later build ships.
//
// operation names the contract's operationId and is reported to the caller as
// the error's detail. That is safe where an internal error's text would not be
// — it is a constant from the contract, not a value derived from the request —
// and it tells a client developer which operation they reached without their
// having to map a path back to the specification. It is not logged separately:
// the request log already carries the path and the status.
func (s *Server) notImplemented(w http.ResponseWriter, r *http.Request, operation string) {
	s.writeError(w, r, http.StatusNotImplemented, codeNotImplemented,
		"this operation is not available in this build", operation)
}

// The twelve operations below are declared by the contract and are not served
// yet. Each is one line so that implementing one is a self-contained diff, and
// so that the ones still outstanding are a single grep for notImplemented.

// StartScan starts a library scan. Not served by this build: it answers 501
// through notImplemented.
func (s *Server) StartScan(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "startScan")
}

// GetScanStatus reads the state of the current or most recent scan. Not served
// by this build: it answers 501 through notImplemented.
func (s *Server) GetScanStatus(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "getScanStatus")
}

// ListContinueWatching lists titles the viewer has started but not finished.
// Not served by this build: it answers 501 through notImplemented.
func (s *Server) ListContinueWatching(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "listContinueWatching")
}

// GetEpisode fetches one episode. Not served by this build: it answers 501
// through notImplemented.
func (s *Server) GetEpisode(w http.ResponseWriter, r *http.Request, id gen.EpisodeId) {
	s.notImplemented(w, r, "getEpisode")
}

// GetImage fetches a title's thumbnail. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	s.notImplemented(w, r, "getImage")
}

// CreateStreamUrl issues a short-lived signed URL for playing a title. Not
// served by this build: it answers 501 through notImplemented.
func (s *Server) CreateStreamUrl(w http.ResponseWriter, r *http.Request, pType gen.ItemTypePath, id gen.ItemId) {
	s.notImplemented(w, r, "createStreamUrl")
}

// ListMovies lists every indexed movie. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) ListMovies(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "listMovies")
}

// GetMovie fetches one movie. Not served by this build: it answers 501 through
// notImplemented.
func (s *Server) GetMovie(w http.ResponseWriter, r *http.Request, id gen.MovieId) {
	s.notImplemented(w, r, "getMovie")
}

// UpsertProgress records the playback position for a movie or episode. Not
// served by this build: it answers 501 through notImplemented.
func (s *Server) UpsertProgress(w http.ResponseWriter, r *http.Request, pType gen.ItemTypePath, id gen.ItemId) {
	s.notImplemented(w, r, "upsertProgress")
}

// ListSeries lists every indexed series. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) ListSeries(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "listSeries")
}

// GetSeries fetches one series with its seasons and episodes. Not served by
// this build: it answers 501 through notImplemented.
func (s *Server) GetSeries(w http.ResponseWriter, r *http.Request, id gen.SeriesId) {
	s.notImplemented(w, r, "getSeries")
}

// StreamMedia streams a title's original file, with range support. Not served
// by this build: it answers 501 through notImplemented.
func (s *Server) StreamMedia(w http.ResponseWriter, r *http.Request, token gen.StreamToken, params gen.StreamMediaParams) {
	s.notImplemented(w, r, "streamMedia")
}
