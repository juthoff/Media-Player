package library

import (
	"crypto/rand"
	"strings"
)

// Identifier prefixes. The prefix makes an identifier self-describing wherever
// one turns up on its own — a log line, a URL, a thumbnail filename — and is
// never parsed on the way back in. Nothing may branch on it: an identifier is
// opaque to every consumer, including this server.
const (
	// PrefixLibrary prefixes a configured library root.
	PrefixLibrary = "lb"
	// PrefixMediaFile prefixes an indexed file on the mount.
	PrefixMediaFile = "mf"
	// PrefixMovie prefixes a movie.
	PrefixMovie = "mv"
	// PrefixSeries prefixes a series.
	PrefixSeries = "sr"
	// PrefixSeason prefixes a season of a series.
	PrefixSeason = "sn"
	// PrefixEpisode prefixes an episode of a season.
	PrefixEpisode = "ep"
	// PrefixUser prefixes a profile that playback progress belongs to.
	PrefixUser = "usr"
	// PrefixUnmatched prefixes a file the scanner could not place.
	PrefixUnmatched = "um"
	// PrefixDevice prefixes a device holding a token.
	PrefixDevice = "dv"
	// PrefixPairing prefixes a pairing attempt in flight.
	PrefixPairing = "pa"
)

// NewID returns a fresh opaque identifier carrying the given prefix, in the
// form "mv_dfx3hg2q…" — 128 bits of randomness in lowercase base32, which fits
// the contract's Id pattern of ^[A-Za-z0-9_-]{1,64}$ with room to spare.
//
// The value is random rather than derived from the file it identifies, for two
// reasons that both cost more than the lookup they save. A derived identifier
// is a reversible encoding of the library layout, and an identifier reaches the
// client and becomes a thumbnail filename — the contract goes out of its way
// never to disclose a mount point, and this would disclose it in every
// response. And a derived identifier changes when a file is renamed, which
// silently orphans that title's progress row; progress is the one thing in the
// index that a rescan cannot rebuild.
//
// Stability across a rescan therefore comes from the natural key rather than
// from the identifier: a media file is looked up by (library, relative path)
// and keeps the identifier it was first given.
//
// There is no error return because crypto/rand.Text cannot fail — it panics if
// the system entropy source is unavailable, which is not a condition this
// server could do anything useful about.
func NewID(prefix string) string {
	return prefix + "_" + strings.ToLower(rand.Text())
}
