package api

import (
	"context"
	"net/http"
	"regexp"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// subtitleExtension is the suffix the scanner's WebVTT cache writes every
// converted track under — see scanner.subtitlePath, which this package does
// not import for the reason thumbnailExtension gives.
const subtitleExtension = ".vtt"

// subtitleIDPattern is exactly the shape library.SubtitleID mints: the
// subtitle prefix, a separator and 26 characters of lowercase unpadded base32.
// It is checked here, ahead of the file it is about to name, for every reason
// imageIDPattern gives — the generated binder enforces no pattern, the
// contract's shared Id pattern admits case variants a case-insensitive
// filesystem would resolve, and the absence of '.' and '/' from the character
// set is what rules out a lexical escape from subtitleDir before os.Root is
// ever asked.
var subtitleIDPattern = regexp.MustCompile(`^` + regexp.QuoteMeta(library.PrefixSubtitle) + `_[a-z2-7]{26}$`)

// GetSubtitle serves a subtitle track's cached WebVTT file by its subtitle id.
//
// Authenticated, per ADR 0025: unlike getImage's thumbnail, a subtitle file
// carries a title's spoken dialogue, so it sits behind the device token the
// rest of the catalog does rather than treating the id as the capability. The
// web client fetches it with that token and hands <track> a Blob URL, which is
// why no Access-Control-Allow-Origin is sent here or anywhere (ADR 0019).
//
// Everything else follows GetImage, whose doc comment carries the full
// reasoning: a malformed id and an id naming no cached file answer the same
// 404; a file refused for its link count answers that 404 too, with a WARN
// that names neither the id nor the path; the ETag is the quoted id, which
// is a keyed HMAC over the converted bytes and so changes whenever they do;
// and Range, If-Range, If-Match and If-Unmodified-Since are stripped so
// http.ServeContent can answer only 200 or 304. Cache-Control is private
// rather than public because the body is no longer a public answer: a shared
// cache must not hand one device's authenticated fetch to another request.
//
// The handler itself therefore answers only 200, 304, 404 and the 500 an
// unexpected openCachedFile error produces. The operation's 400 (a duplicated
// If-None-Match, refused by the generated binding) and 401 (no valid device
// token) are answered before this handler is reached, as is the 421 the host
// check gives every operation.
//
// One index lookup is made, and only to ask which library roots the id's rows
// live under: an id every one of whose rows is under a root this boot was not
// configured with answers that same 404, as the catalog hides those titles
// (#639). An id no row names is still served. The file name is the id, which
// only the scanner can mint, so a file that exists is one some scan wrote, and
// the sweep that removes files no row references runs only after a clean scan
// of every root — so a track a rescan dropped stays servable to a paired
// device until then.
//
// params is unread for GetImage's reason: ServeContent reads If-None-Match off
// the request itself.
func (s *Server) GetSubtitle(w http.ResponseWriter, r *http.Request, id gen.SubtitleId, params gen.GetSubtitleParams) {
	s.serveCachedFile(w, r, string(id), subtitleCache(s.subtitleDir, s.db.WebVTTs().OwningLibraries))
}

// subtitleCache describes the WebVTT cache rooted at dir to serveCachedFile.
// Cache-Control is private for the reason GetSubtitle gives. The charset
// parameter is spelled out because WebVTT is UTF-8 by definition and the
// scanner writes nothing else, so a browser decoding the Blob it makes from
// the body has nothing to guess. owners is storage.WebVTTRepo.OwningLibraries.
func subtitleCache(dir string, owners func(context.Context, string) ([]string, error)) cachedFileSpec {
	return cachedFileSpec{
		owners:       owners,
		pattern:      subtitleIDPattern,
		dir:          dir,
		extension:    subtitleExtension,
		kind:         "subtitle",
		operation:    "getSubtitle",
		cacheControl: "private, " + immutableMaxAge,
		contentType:  "text/vtt; charset=utf-8",
	}
}
