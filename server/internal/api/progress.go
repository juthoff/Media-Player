package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"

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
}

// ListContinueWatching serves the titles the household has started and not
// finished, most recently played first.
//
// All of them, not a page: total counts the response itself rather than a larger
// set behind it, which is what the contract defines it to be here.
//
// One query, joined in storage. A position whose title has since been deleted
// produces no row: progress deliberately outlives a rescan that removes and
// re-creates a title, so the gap is expected and there is nothing to show for it
// until the file comes back.
func (s *Server) ListContinueWatching(w http.ResponseWriter, r *http.Request) {
	// NoLimit rather than the repository's default page: the contract has no
	// paging parameter here and defines total as how many titles are in
	// progress, so a capped query would under-report it with no way for a
	// client to discover the rest.
	watching, err := s.db.Progress().ListContinueWatching(
		r.Context(), library.HouseholdUserID, storage.NoLimit)
	if err != nil {
		s.internalError(w, r, err, "listContinueWatching")
		return
	}

	items := make([]gen.ContinueWatchingItem, 0, len(watching))
	for _, item := range watching {
		items = append(items, continueWatchingItem(item))
	}
	s.writeJSON(w, r, http.StatusOK, gen.ContinueWatchingList{Items: items, Total: len(items)})
}

// UpsertProgress records where playback stopped in a movie or an episode.
//
// The title is read before the position is written, for the two things the
// storage layer deliberately does not check: that the title exists, and that the
// position falls inside its runtime. Both are the API's to enforce, because
// storage is written never to refuse a position — it is the one value in the
// index that a rescan cannot rebuild, so losing a write there is worse than
// keeping a stale row.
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

	stored, err := s.db.Progress().Upsert(ctx, library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        itemType,
		ItemID:          id,
		PositionSeconds: position,
		DurationSeconds: duration,
		Completed:       completed,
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
// file ffprobe could not read.
func (s *Server) runtimeOf(ctx context.Context, itemType library.ItemType, id string) (float64, bool, error) {
	var duration *float64

	switch itemType {
	case library.ItemMovie:
		movie, err := s.db.Movies().Get(ctx, id)
		if err != nil {
			return 0, false, err
		}
		duration = movie.DurationSeconds
	case library.ItemEpisode:
		episode, err := s.db.Episodes().Get(ctx, id)
		if err != nil {
			return 0, false, err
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
