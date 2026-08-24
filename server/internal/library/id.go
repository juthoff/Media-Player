package library

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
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
	// PrefixImage prefixes a thumbnail generated from a file.
	PrefixImage = "im"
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

// ImageID returns the identifier of the thumbnail derived from one file, in the
// form "im_dfx3hg2q…" — the same shape NewID produces, and likewise inside the
// contract's Id pattern of ^[A-Za-z0-9_-]{1,64}$.
//
// It is the one identifier in this package that is derived rather than minted,
// and the two objections NewID raises against derived identifiers are worth
// answering rather than passing over.
//
// The first is that a derived identifier encodes the library layout, and an
// identifier reaches the client and becomes a filename. That objection is about
// a reversible encoding; this is a hash, so the relative path goes in and
// nothing about the mount comes back out.
//
// The second is that a derived identifier changes when the file is renamed,
// which orphans the progress recorded against the title. Progress is keyed on
// the movie or episode identifier and never on the image, so nothing is
// stranded here: a renamed file costs a regenerated thumbnail, which is a
// disposable cache entry and the correct outcome rather than a loss.
//
// What it buys is what issue #8 asks for. The identifier is computable from a
// row the scanner already holds, without opening the file — so a rescan decides
// whether a thumbnail is already cached with a stat, and runs no ffmpeg for a
// library nothing has touched.
//
// recipe names the extraction parameters the image was produced with. Folding it
// into the hash is what makes a change to those parameters invalidate every
// cached image by construction, instead of leaving a library split across two
// generations of thumbnail with no way to tell them apart.
//
// The inputs are length-prefixed rather than concatenated, so that no two
// distinct tuples can hash the same bytes — without it a library identifier
// ending in a digit and a path beginning with one would collide with the pair
// that splits at the other place.
func ImageID(recipe, libraryID, relPath string, sizeBytes, modTimeUnixNano int64) string {
	sum := sha256.New()
	// hash.Hash guarantees Write never returns an error, which is what lets the
	// eight-byte fields go in through a scratch array rather than binary.Write.
	var field [8]byte
	number := func(v uint64) {
		binary.BigEndian.PutUint64(field[:], v)
		sum.Write(field[:])
	}
	for _, text := range []string{recipe, libraryID, relPath} {
		number(uint64(len(text)))
		sum.Write([]byte(text))
	}
	// No length prefix on these two, unlike the strings above: they are eight
	// bytes each, so the boundary is positional. That is what keeps the whole
	// preimage unambiguous without a delimiter.
	number(uint64(sizeBytes))
	number(uint64(modTimeUnixNano))

	// The leading 128 bits, which is what NewID carries and enough that a
	// household library cannot collide by accident. Unpadded so the value stays
	// inside the contract's character set, which has no "=".
	digest := sum.Sum(nil)[:16]
	return PrefixImage + "_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest))
}
