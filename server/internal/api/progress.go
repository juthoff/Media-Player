package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// completedFraction is how much of a title has to have been watched before the
// server calls it finished on the client's behalf.
//
// The contract states that where "nearly over" becomes "finished" is a server
// decision and deliberately not part of it, so the number is chosen here. A
// proportion rather than a fixed number of seconds, because the same trailing
// minute is the closing credits of a film and a third of a short episode; at
// 95% a two-hour film is finished with six minutes left and a twenty-minute
// episode with one.
const completedFraction = 0.95

// progressUpdate is the request body of upsertProgress.
//
// It exists alongside gen.ProgressUpdate rather than instead of it because the
// generated server is the non-strict one and validates no body at all. Two
// things the contract states have to be enforced somewhere, and this is the only
// somewhere: positionSeconds is required, which a float64 field cannot express
// because an absent number and a sent zero both decode to zero, and the object
// is closed to unknown fields, which this type spells out and readBody asks the
// decoder to hold it to.
type progressUpdate struct {
	// PositionSeconds is where the viewer stopped. Nil means the field was not
	// sent, which the contract does not allow.
	PositionSeconds *float64 `json:"positionSeconds"`
	// Completed is the client's own verdict. Nil hands the decision to the
	// server.
	Completed *bool `json:"completed"`
	// WrittenAt is when the client sampled the position, by its own clock: the
	// order writes are applied in (#1388). Nil applies the write as it
	// arrives. time.Time decodes only an RFC 3339 date-time, so anything else
	// fails decodeBody and is refused like any other unreadable body.
	WrittenAt *time.Time `json:"writtenAt"`
}

// ListContinueWatching serves the titles the household has to carry on with,
// most recently played first: those started and not finished and, for every
// series last left on a finished episode, the episode that follows (ADR 0041).
//
// All of them, not a page: total counts the response itself rather than a larger
// set behind it, which is what the contract defines it to be here.
//
// One query, joined in storage. A position whose title has since been deleted
// produces no row: progress deliberately outlives a rescan that removes and
// re-creates a title, so the gap is expected and there is nothing to show for it
// until the file comes back. A position in a title under a root this boot was
// not configured with is left out the same way and for the same reason — it
// stays in the index, and comes back with the root.
func (s *Server) ListContinueWatching(w http.ResponseWriter, r *http.Request) {
	// NoLimit rather than the repository's default page: the contract has no
	// paging parameter here and defines total as how many titles are in
	// the list, so a capped query would under-report it with no way for a
	// client to discover the rest.
	watching, err := s.db.Progress().ListContinueWatching(
		r.Context(), library.HouseholdUserID, storage.NoLimit)
	if err != nil {
		s.internalError(w, r, err, "listContinueWatching")
		return
	}

	// Streamed rather than built, for the reason writeList gives.
	writeList(s, w, r, watching,
		func(item library.ContinueWatchingItem) bool { return s.configured(item.LibraryID) },
		continueWatchingItem)
}

// UpsertProgress records where playback stopped in a movie or an episode.
//
// The title is read before the position is written, for the two things the
// storage layer deliberately does not check: that the title exists, and that the
// position falls inside its runtime. Both are the API's to enforce, because
// storage is written never to refuse a position — it is the one value in the
// index that a rescan cannot rebuild, so losing a write there is worse than
// keeping a stale row. A title under a root this boot was not configured with
// counts as not existing and answers the same 404, so a client holding an old
// identifier cannot move a position the catalog no longer shows.
func (s *Server) UpsertProgress(w http.ResponseWriter, r *http.Request, pType gen.ItemTypePath, id gen.ItemId) {
	ctx := r.Context()

	itemType := library.ItemType(pType)
	if !itemType.Valid() {
		s.invalid(w, r, "the item type must be movie or episode", "type")
		return
	}

	var update progressUpdate
	if !s.decodeBody(w, r, &update, "the request body could not be read as a progress update") {
		return
	}
	if update.PositionSeconds == nil {
		s.invalid(w, r, "a playback position is required", "positionSeconds")
		return
	}

	duration, ok, err := s.runtimeOf(ctx, itemType, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.missing(w, r, "no title with that identifier")
			return
		}
		s.internalError(w, r, err, "upsertProgress")
		return
	}
	if !ok {
		// The title is indexed but carries no runtime, so there is nothing to
		// hold the position against. Storing it anyway would mean sending a
		// required durationSeconds of zero, which renders as a full progress
		// bar rather than as an unknown one.
		s.invalid(w, r, "the title has no known runtime", "")
		return
	}

	// The finite check has to come first: both bounds below are false for a NaN,
	// so one would otherwise be stored and served as a required number. It is
	// defence in depth rather than a live path — encoding/json refuses a number
	// that will not fit a float64, so neither value can arrive through Decode.
	position := *update.PositionSeconds
	if math.IsNaN(position) || math.IsInf(position, 0) || position < 0 || position > duration {
		s.invalid(w, r, "the playback position must fall within the title's runtime", "positionSeconds")
		return
	}

	// A flag the client sent wins in both directions. Sending completed:false
	// at 99% deliberately pins a title in continue-watching, which is what the
	// contract tells a client to do when it wants the answer to be its own.
	completed := position >= duration*completedFraction
	if update.Completed != nil {
		completed = *update.Completed
	}

	// Ordered by the sample time: a write older than the stored one is ignored
	// in storage and answered with the stored position, as the contract says.
	// A time before 1970 is no device's clock. Storage refuses one itself
	// (storage.ErrWrittenAtRange, #1399); checking here first, against
	// storage's own bound (#1419), is what makes the answer a 400 naming the
	// field rather than a 500. The check is not left to storage alone because
	// storage reads the zero time as "none sent": an explicit year-1 writtenAt
	// would be applied there, and is refused here.
	var writtenAt time.Time
	if update.WrittenAt != nil {
		if update.WrittenAt.Before(storage.MinWrittenAt) {
			s.invalid(w, r, "writtenAt must not be before 1970", "writtenAt")
			return
		}
		writtenAt = *update.WrittenAt
	}
	stored, err := s.db.Progress().Upsert(ctx, library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        itemType,
		ItemID:          id,
		PositionSeconds: position,
		DurationSeconds: duration,
		Completed:       completed,
		WrittenAt:       writtenAt,
	})
	if err != nil {
		s.internalError(w, r, err, "upsertProgress")
		return
	}

	s.writeJSON(w, r, http.StatusOK, progressValue(stored))
}

// runtimeOf returns the recorded runtime of a movie or an episode.
//
// itemType has to be one the caller has already validated; anything else comes
// back as an error rather than as a runtime.
//
// The second return distinguishes a title that is not indexed, which comes back
// as storage.ErrNotFound, from one that is indexed without a usable runtime — a
// row the scanner does not currently produce, since it drops the entry for a
// file ffprobe could not read. A title under a root this boot was not configured
// with comes back as storage.ErrNotFound too, so a position is never written
// against one the catalog does not show.
func (s *Server) runtimeOf(ctx context.Context, itemType library.ItemType, id string) (float64, bool, error) {
	var duration *float64

	switch itemType {
	case library.ItemMovie:
		movie, err := s.db.Movies().Get(ctx, id)
		if err != nil {
			return 0, false, err
		}
		if !s.configured(movie.LibraryID) {
			return 0, false, storage.ErrNotFound
		}
		duration = movie.DurationSeconds
	case library.ItemEpisode:
		episode, err := s.db.Episodes().Get(ctx, id)
		if err != nil {
			return 0, false, err
		}
		// An episode carries no root of its own; its series does. A scan writes the
		// series and the episode's file under the one root it walks, so this agrees
		// with the media_file root streaming and continue-watching check.
		//
		// Flattened with %v rather than wrapped: Get above only returns an episode
		// whose file is live, so its series always has a live episode and a
		// missing one is a dangling reference in the index. Wrapping would let
		// the caller read storage.ErrNotFound through it and answer 404 for
		// corruption GetEpisode answers 500 for.
		series, err := s.db.Series().Get(ctx, episode.SeriesID)
		if err != nil {
			return 0, false, fmt.Errorf("api: reading the series of episode %s: %v", id, err) //nolint:errorlint // flattened on purpose, see above
		}
		if !s.configured(series.LibraryID) {
			return 0, false, storage.ErrNotFound
		}
		duration = episode.DurationSeconds
	default:
		// Unreachable: the caller validates the type first. Failing loudly
		// rather than falling through, because the fallthrough would answer a
		// programming error with a plausible-looking 400 about a runtime.
		return 0, false, fmt.Errorf("api: unknown item type %q", itemType)
	}

	if duration == nil || *duration <= 0 {
		return 0, false, nil
	}
	return *duration, true, nil
}
