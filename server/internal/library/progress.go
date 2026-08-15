package library

import "time"

// HouseholdUserID is the profile every paired device shares today.
//
// The value is a fixed literal rather than a minted identifier because the
// first migration inserts the row, and something has to reference it before any
// code has run. It still satisfies the contract's identifier pattern, so it can
// travel the same paths as a minted one if it ever needs to.
const HouseholdUserID = "usr_household"

// ItemType is a kind of title that can be played, and therefore a kind of title
// that can carry playback progress. A series or a season is neither.
type ItemType string

const (
	// ItemMovie is progress against a film.
	ItemMovie ItemType = "movie"
	// ItemEpisode is progress against an episode.
	ItemEpisode ItemType = "episode"
)

// Valid reports whether t is one of the two playable kinds.
func (t ItemType) Valid() bool {
	return t == ItemMovie || t == ItemEpisode
}

// User is a profile that playback progress belongs to.
//
// No request carries a user: the server resolves which profile a request
// belongs to from the token that authenticated it, so a client can neither read
// nor write anyone else's position and does not need to know whose it is.
// Today there is one household profile, so every paired device shares a
// continue-watching row. Named profiles would change which user a token
// resolves to and nothing else.
type User struct {
	// ID is the opaque identifier progress rows reference.
	ID string
	// Name is the display name of the profile.
	Name string
	// CreatedAt is when the profile was created.
	CreatedAt time.Time
}

// Progress is how far into a title a profile has watched.
//
// This is the one thing in the index that a rescan cannot rebuild: nothing on
// disk records it. Everything else here is derived state that can be thrown
// away and regenerated from the files, which is why progress is the value every
// schema and storage decision around it is made to protect.
type Progress struct {
	// UserID is the profile this position belongs to.
	UserID string
	// ItemType is whether ItemID names a movie or an episode.
	ItemType ItemType
	// ItemID is the title watched. It deliberately holds no reference to the
	// row it names: a rescan can delete and re-create a movie or episode, and
	// progress has to outlive that.
	ItemID string
	// PositionSeconds is how far in playback had reached. Whoever writes a
	// position is responsible for keeping it within the title's runtime; the
	// schema checks only that it is not negative, deliberately, because a
	// rescan can change a runtime underneath a position already stored.
	PositionSeconds float64
	// DurationSeconds is the title's runtime, repeated here so a client can
	// render a progress bar without a second request.
	DurationSeconds float64
	// Completed is whether the title counts as finished. Completed titles are
	// excluded from continue-watching. Where the line falls between "nearly
	// over" and "finished" is a server decision, deliberately not part of the
	// API contract.
	Completed bool
	// UpdatedAt is when the position was last written. Continue-watching is
	// ordered by this, most recent first.
	UpdatedAt time.Time
}
