package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// CreateStreamUrl issues a short-lived signed URL for playing a title.
//
// A signed URL rather than a bearer header because a video element and AVPlayer
// both want a plain URL they can hand to the platform, and intercepting their
// requests to attach a header is a great deal of machinery to avoid. The URL it
// returns is a credential until it expires, which is why nothing here logs the
// response, and why the 200 is marked no-store: a request authorised by the Home
// Assistant identity carries no Authorization header, which is what otherwise
// keeps a shared cache from storing the answer (#1585).
//
// Whether the file is playable, and whether it is still on the mount, are both
// settled here rather than at play time — the contract puts them here so that a
// client never hands a dead URL to a video element.
func (s *Server) CreateStreamUrl(w http.ResponseWriter, r *http.Request, pType gen.ItemTypePath, id gen.ItemId) { //nolint:revive // var-naming: gen.ServerInterface fixes this name, generated from the createStreamUrl operationId
	itemType := library.ItemType(pType)
	if !itemType.Valid() {
		// A 404 rather than the 400 upsertProgress answers for the same
		// parameter. That operation declares a 400 and is validating a body in
		// any case; this one declares 200, 401, 404 and 409, and a kind of title
		// this server does not have cannot name a title — which is what a 404
		// says.
		s.missing(w, r, "no title with that identifier")
		return
	}

	// The holder the token is issued to is attribution, not authorisation: the
	// stream endpoint carries no device credential to check a signed URL
	// against, so nothing downstream branches on this. It is recorded because a
	// token that named nobody would make a log line about playback say nothing
	// about who was playing.
	//
	// This route requires a device token or a Home Assistant identity, so the
	// context always carries one of them. A Home Assistant user has no device
	// (ADR 0039), so the slot names the user, behind a prefix no device id
	// starts with. The fallback is what a route moved out from behind that
	// requirement would get, and it is the constant that meant "nobody" before
	// pairing existed rather than an identifier that would look real in a log.
	//
	// INVARIANT: authenticate attaches a user or a device, never both, so no
	// test pins this order. User first: the identity decides (ADR 0039).
	holder := streaming.UnpairedHolder
	if user, ok := ingressUserFromContext(r.Context()); ok {
		holder = homeAssistantHolderPrefix + user.UserID
	} else if authenticated, ok := deviceFromContext(r.Context()); ok {
		holder = authenticated.ID
	}

	grant, err := s.stream.Issue(r.Context(), itemType, id, holder)

	var notPlayable *streaming.NotPlayableError
	switch {
	case err == nil:
		itemType := gen.ItemType(itemType)
		w.Header().Set("Cache-Control", "no-store")
		s.writeJSON(w, r, http.StatusOK, gen.StreamUrl{
			Url:       grant.URL,
			ExpiresAt: grant.ExpiresAt,
			ItemType:  &itemType,
			ItemId:    &id,
		})
	case errors.Is(err, streaming.ErrTitleNotFound):
		s.missing(w, r, "no title with that identifier")
	case errors.As(err, &notPlayable):
		// The recorded verdict is the message, which is what the contract asks
		// for. internal/media builds it from a fixed set of prefixes naming
		// containers and codecs, so it carries no path and no identifier.
		s.writeError(w, r, http.StatusConflict, codeNotPlayable, notPlayable.Reason, "")
	default:
		s.internalError(w, r, err, "createStreamUrl")
	}
}

// StreamMedia serves a title's original file, with range support.
//
// The response is written by internal/streaming, which owns everything that
// succeeds — 200, 206 and 304 — because http.ServeContent needs the raw writer
// to produce them. This function owns everything that fails, so the contract's
// error shape stays defined in one place; every error below is raised before a
// byte of the body has been written.
//
// The token is never logged and never echoed. internalError records the
// operation and a path the request log has already redacted, and the errors
// internal/streaming returns are constant sentences by construction.
func (s *Server) StreamMedia(w http.ResponseWriter, r *http.Request, token gen.StreamToken, _ gen.StreamMediaParams) {
	// The gen.StreamMediaParams the generated wrapper binds is deliberately
	// unused, hence its blank name. The Range header is judged in
	// internal/streaming, which reads r.Header directly because it needs
	// If-Range as well — and because http.ServeContent parses the raw header
	// again regardless of what was bound here.
	err := s.stream.Serve(w, r, token)

	var badRange *streaming.RangeError
	switch {
	case err == nil:
		return
	case errors.Is(err, streaming.ErrTokenRejected):
		// One answer for a malformed, a badly signed and an expired token.
		// Distinguishing them would tell a forger whether the structure they
		// guessed was right, and the client's next step is the same either way.
		s.writeError(w, r, http.StatusForbidden, codeForbidden,
			"the stream URL is not valid or has expired", "")
	case errors.Is(err, streaming.ErrFileGone):
		s.missing(w, r, "the file is no longer available")
	case errors.As(err, &badRange):
		// The contract requires the actual length here so a client can correct
		// itself. A length is not a path or an identifier, so it is safe to
		// send; the header goes out before the body because writeError commits
		// the status.
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", badRange.Size))
		s.writeError(w, r, http.StatusRequestedRangeNotSatisfiable, codeInvalidRequest,
			"the requested range cannot be served", "Range")
	default:
		s.internalError(w, r, err, "streamMedia")
	}
}
