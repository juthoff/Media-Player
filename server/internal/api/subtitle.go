package api

import (
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// GetSubtitle will serve a subtitle track's cached WebVTT file. Until it does,
// it answers the contract's NotImplemented response.
//
// The contract shipped first so the track lists in a title's media details and
// the operation that fetches what they point at could be agreed in one change;
// serving the file, with its path confinement inside the subtitle cache, is
// #609. The route is registered all the same, so the device-token check in
// front of it and the redaction of its id from the request log are already
// the ones the finished handler will sit behind.
//
// Neither id nor params is looked at, and the id is not echoed back.
func (s *Server) GetSubtitle(w http.ResponseWriter, r *http.Request, id gen.SubtitleId, params gen.GetSubtitleParams) {
	s.notImplemented(w, r, "serving subtitles is not implemented yet")
}
