package library

import "time"

// HouseholdUserID is the profile every paired device shares today.
//
// The value is a fixed literal rather than a minted identifier because the
// first migration inserts the row, and something has to reference it before any
// code has run. It still satisfies the contract's identifier pattern, so it can
// travel the same paths as a minted one if it ever needs to.
//
// No request carries a user: every handler that reads or writes a position
// names this constant itself, so a client can neither read nor write anyone
// else's position and does not need to know whose it is. The server never
// reads the row behind it back — it ships no profile type and no repository
// for one — so the row exists as the referent progress rows point at. Named
// profiles would change which identifier a token resolves to and nothing else.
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
	// WrittenAt is when the client sampled the position, by its own clock
	// (#1388): the order writes are applied in, so one older than the stored
	// position is ignored. The zero time means the write carried none, and is
	// applied as it arrives, keeping the stored one.
	WrittenAt time.Time
}

// ContinueWatchingItem is a title to carry on with, with enough of the title
// itself to render a row without a second request: an unfinished title, or the
// episode that follows the one a series was last left finished on (ADR 0041).
// The second kind stands at position 0 unless it had been started itself, and
// carries the finished episode's UpdatedAt.
//
// It is a read model rather than a stored one: nothing writes a
// ContinueWatchingItem, and no table holds one. Progress carries an ItemID and
// an ItemType and deliberately no reference to the row they name, so the title,
// its series and its numbers have to be joined back on at read time. Doing that
// here rather than in the caller is what keeps it one query instead of one per
// unfinished title.
//
// A position whose title has since been deleted produces no item at all. That is
// not an error: progress is written to outlive a rescan that removes and
// re-creates a row, so the gap is expected and the row is simply not shown.
type ContinueWatchingItem struct {
	// ItemType is whether ItemID names a movie or an episode.
	ItemType ItemType
	// ItemID is the title watched.
	ItemID string
	// Title is the movie's or the episode's own title.
	Title string
	// SeriesTitle is the series an episode belongs to, and nil for a movie.
	SeriesTitle *string
	// SeriesID is the id of the series an episode belongs to, and nil for a
	// movie. It is what a client groups a series' items by, to show one card
	// for the series, and what leads from that card to the series' detail.
	SeriesID *string
	// SeasonNumber is the episode's season, and nil for a movie.
	SeasonNumber *int
	// EpisodeNumber is the episode's season-relative number, and nil for a
	// movie.
	EpisodeNumber *int
	// ImageID is the title's thumbnail, and nil until a scan has generated one.
	ImageID *string
	// SeasonImageID is the cover of an episode's season: the thumbnail of the
	// season's earliest episode that has one, else the series' own. It is nil
	// for a movie and until a scan has generated either. The library holds no
	// poster art, so a cover is a borrowed frame (ADR 0041).
	SeasonImageID *string
	// PositionSeconds is how far in playback had reached.
	PositionSeconds float64
	// DurationSeconds is the runtime the position was recorded against. It comes
	// from the progress row rather than from the title, so a rescan that changes
	// a runtime cannot make a stored position render as past the end.
	DurationSeconds float64
	// UpdatedAt is when the position was last written, and the order key.
	UpdatedAt time.Time
	// LibraryID is the root the title's media file is under — the root
	// streaming checks before it serves the file, and so the one that decides
	// whether a row may be shown at all.
	LibraryID string
}

// SeriesCover is the two pictures of the season a profile is in, which a
// reader puts ahead of the ones its series row stores (ADRs 0045 and 0046).
type SeriesCover struct {
	// ImageID is that season's 16:9 cover (Season.ImageID), nil when it has
	// none.
	ImageID *string
	// PosterID is that season's portrait picture (Season.PosterID), nil when
	// it has none.
	PosterID *string
}
