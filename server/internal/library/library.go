package library

import "time"

// Type is what a configured library root holds. Each root declares its own
// type, so the scanner never has to infer movie-versus-series from the shape of
// a path.
type Type string

const (
	// TypeMovie is a root whose immediate children are films.
	TypeMovie Type = "movie"
	// TypeSeries is a root whose immediate children are series folders.
	TypeSeries Type = "series"
)

// Valid reports whether t is one of the two declared types. Anything else is a
// configuration mistake, not a kind of library this server might grow.
func (t Type) Valid() bool {
	return t == TypeMovie || t == TypeSeries
}

// Library is one configured root of the media collection: a mount point, what
// it holds, and the name the household knows it by.
//
// A root's identity is its path. The configuration file has no identifier
// field, so reconciling configuration against the index matches on Path and
// mints an ID for a root it has not seen before.
type Library struct {
	// ID is the opaque identifier other rows reference. It is minted once, the
	// first time this root is reconciled, and outlives edits to Name.
	ID string
	// Name is the display name from configuration. It reaches the client in a
	// scan report, so it is user-authored text rather than an identifier.
	Name string
	// Type is what the root holds, declared rather than inferred.
	Type Type
	// Path is the absolute mount point. It is never exposed through the API:
	// the contract discloses paths relative to a root and nothing above one.
	Path string
	// CreatedAt is when this root was first reconciled into the index.
	CreatedAt time.Time
	// UpdatedAt is when its configured name or type last changed.
	UpdatedAt time.Time
}
