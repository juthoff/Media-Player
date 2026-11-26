package library

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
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
	// PrefixSubtitle prefixes a WebVTT file converted from a subtitle track.
	PrefixSubtitle = "sb"
)

// NewID returns a fresh opaque identifier carrying the given prefix, in the
// form "mv_dfx3hg2q…" — 128 bits of randomness in lowercase base32, which fits
// the contract's Id pattern with room to spare.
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
// form "im_dfx3hg2q…": the prefix, a separator and exactly 26 characters of
// lowercase unpadded base32, 29 characters in all. NewID happens to produce the
// same shape today, but only this function fixes the length — crypto/rand.Text
// promises at least 128 bits, not exactly 26 characters.
// That exact shape is what internal/api checks a requested image id against
// before opening a file (#364), so the 16-byte truncation and the lowercasing
// below are load-bearing rather than cosmetic: an id that drifted from either
// would be minted here and refused there.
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
// What it also carries, since ADR 0010, is the whole of getImage's
// authentication. That operation is declared security: [], because an <img> tag
// cannot send a bearer header, so this value is the only thing between an
// unauthenticated caller on the LAN and a thumbnail. It is also the name the
// cached frame is stored under, so a listing of the cache directory yields
// every live one — ADR 0012 records why that is accepted rather than hidden
// behind a second derived name.
//
// That is why the hash is keyed rather than plain. An earlier version of this
// function hashed libraryID on the theory that a value minted by crypto/rand
// rather than derived from anything on the share was itself the secret — but
// libraryID is a required field on every summary a paired device receives, so
// any device that has made one authenticated call already holds it, and could
// then compute the id of a file it was never shown from nothing more than that
// file's path, size and modification time, all readable from the share alone.
// A revoked device's already-learned libraryID keeps working forever, since
// nothing here can be rotated per device. key is what actually closes that: it
// is derived (DeriveImageIDKey) from the same configured secret
// streaming.NewSigner derives its own key from, and no API response ever
// discloses it, so producing a valid id at all — for any file, ever shown or
// not — requires holding that secret rather than merely having called this API
// once.
//
// key must be what DeriveImageIDKey returned, and anything that is not
// sha256.Size bytes is refused with ErrNoImageIDKey and no identifier.
// hmac.New itself accepts a nil or empty key — and zero-pads a short one, so
// nil, empty and all-zero keys mint the very same ids — which would go on
// returning well-formed identifiers anyone could recompute from a path, a size
// and a modification time: the state the paragraph above exists to rule out,
// reached silently, since such an identifier looks like any other. The test is
// the one streaming.Signer applies to its own key, and like that one it checks
// a length rather than an origin: a raw configured secret that happened to be
// exactly 32 bytes would pass. ValidateImageIDKey is that test on its own, which
// scanner.New applies before it builds a Scanner, so a refusal surfaces at
// startup rather than at the first file.
//
// It also has to be the key the last scan used. Every identifier moves when the
// key does, so rotating the configured secret re-extracts the whole thumbnail
// cache on the next scan, invalidates every imageId already handed to a client,
// and leaves the old frames on disk until a scan clean enough to sweep collects
// them. Survivable — a thumbnail is a cache, and progress is keyed on the title
// rather than on the image — but it is what rotating a signing key costs
// outside internal/streaming, where it is not otherwise apparent that it costs
// anything at all.
//
// The digest is truncated to 128 bits rather than to something shorter. A key
// makes the truncated bits themselves unpredictable without it; shortening them
// further would only narrow the space a key holder's own ids live in, which
// buys nothing since a key holder was never the caller this length limits.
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
func ImageID(key []byte, recipe, libraryID, relPath string, sizeBytes, modTimeUnixNano int64) (string, error) {
	// An unkeyed HMAC is still a valid HMAC, so the refusal has to be made
	// here rather than left to hmac.New.
	if err := ValidateImageIDKey(key); err != nil {
		return "", err
	}
	sum := hmac.New(sha256.New, key)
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
	// preimage unambiguous without a delimiter. The int64-to-uint64 conversion is
	// one-to-one, so a negative (pre-1970) mtime still hashes distinctly.
	number(uint64(sizeBytes))       //nolint:gosec // a bit-for-bit reinterpretation into the hash preimage, one-to-one by design
	number(uint64(modTimeUnixNano)) //nolint:gosec // as above: a negative mtime must hash distinctly, which the reinterpretation keeps

	return PrefixImage + "_" + encodeDigest(sum.Sum(nil)), nil
}

// SubtitleID returns the name of the cached WebVTT file holding content, in
// the form "sb_dfx3hg2q…" — ImageID's shape under PrefixSubtitle, for the same
// reasons: it is joined onto a cache directory to make a filename, and it is
// the shape the operation serving a subtitle will hold a request to.
//
// Unlike an image id it is derived from the converted bytes rather than from
// the source's identity, which is what ADR 0019 and migration 0013 ask for.
// A row holds the name its last conversion minted, so a rescan decides whether
// the work is done by reading the row and stat-ing the file, never by deriving
// anything; what content addressing buys is that two identical sidecars share
// one cached file, and that a sidecar which goes away and comes back converts
// to the name it had.
//
// It is keyed, under a key of its own, for the reason ADR 0019 gives: a plain
// hash of the cue text would let anyone holding a public subtitle file confirm
// that the household owns the title it belongs to, by computing the name and
// asking for it. key must be what DeriveSubtitleIDKey returned, and anything
// else is refused with ErrNoSubtitleIDKey, as ImageID refuses its key.
//
// recipe names the conversion the bytes came out of, so that a change to
// ffmpeg's arguments renames every cached file by construction. Both inputs
// are length-prefixed, as ImageID's are, so a recipe ending in the first bytes
// of the content cannot collide with the pair that splits elsewhere.
func SubtitleID(key []byte, recipe string, content []byte) (string, error) {
	if err := ValidateSubtitleIDKey(key); err != nil {
		return "", err
	}
	sum := hmac.New(sha256.New, key)
	var field [8]byte
	for _, part := range [][]byte{[]byte(recipe), content} {
		binary.BigEndian.PutUint64(field[:], uint64(len(part)))
		sum.Write(field[:])
		sum.Write(part)
	}
	return PrefixSubtitle + "_" + encodeDigest(sum.Sum(nil)), nil
}

// encodeDigest renders the leading 128 bits of a digest as the 26 characters of
// lowercase unpadded base32 that follow a derived identifier's prefix.
//
// 128 bits is what NewID carries and enough that a household library cannot
// collide by accident. Unpadded so the value stays inside the contract's
// character set, which has no "=".
func encodeDigest(digest []byte) string {
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:16]))
}

// ErrNoImageIDKey is what ImageID returns for a key DeriveImageIDKey could not
// have produced, and what DeriveImageIDKey returns for an empty configured
// value. Either way an id would have been minted that anyone can recompute, so
// the caller gets this instead of one; match it with errors.Is.
var ErrNoImageIDKey = errors.New("library: no usable image-id key")

// ErrNoSubtitleIDKey is ErrNoImageIDKey's counterpart for SubtitleID and
// DeriveSubtitleIDKey: a key the derivation could not have produced, or an
// empty secret to derive one from.
var ErrNoSubtitleIDKey = errors.New("library: no usable subtitle-id key")

// ValidateImageIDKey reports whether ImageID would accept key, returning nil if
// it would and an error wrapping ErrNoImageIDKey if it would not. It is the
// whole of ImageID's refusal, exported so a caller holding a key for later —
// scanner.New — can apply the identical rule up front instead of restating it
// or minting a throwaway id to find out.
//
// The test is the length, sha256.Size, which is what DeriveImageIDKey returns;
// see ImageID for what that does and does not rule out. Only the length goes
// into the error, never the bytes, since the key is a secret.
func ValidateImageIDKey(key []byte) error {
	return validateKey(key, ErrNoImageIDKey)
}

// ValidateSubtitleIDKey reports whether SubtitleID would accept key, on
// ValidateImageIDKey's terms, wrapping ErrNoSubtitleIDKey when it would not.
func ValidateSubtitleIDKey(key []byte) error {
	return validateKey(key, ErrNoSubtitleIDKey)
}

// validateKey is the one rule both derived identifiers hold their key to: it
// is sha256.Size bytes, which is what the derivations return. refusal is the
// sentinel the caller's error wraps.
func validateKey(key []byte, refusal error) error {
	if len(key) != sha256.Size {
		return fmt.Errorf("%w: a %d-byte key, want %d", refusal, len(key), sha256.Size)
	}
	return nil
}

// imageIDKeyInfo binds a derived key to this one purpose, the same role
// streaming's own keyDerivationInfo plays for its key: the same configured
// secret produces a different derived key here than it does there, so a key
// derived for one purpose is not a shortcut to the other even though both
// ultimately trace back to one configured value.
//
// The literal calls itself a salt; it is HKDF's info string, and the salt
// DeriveImageIDKey passes is nil for the reason streaming's own deriveKey
// gives — there is no per-deployment value to salt with. The wording is fixed
// by what it has already produced rather than by what it describes: every
// image id in every index was minted under this exact byte sequence, so
// correcting the word would move all of them.
//
// The v1 is not a rotation lever either, on keyDerivationInfo's reasoning: the
// label is a constant in this source, so anyone holding the configured secret
// recomputes a bumped key in one line. Bumping it costs more here than it does
// there, which is worth knowing before anyone tries — a stream URL expires
// within its lifetime anyway, whereas every image id is minted under this
// label, so see ImageID for what moving the key actually costs.
const imageIDKeyInfo = "mediaplayer image-id salt v1"

// DeriveImageIDKey derives the key ImageID signs with, from the same raw
// configured text streaming.NewSigner derives its own signing key from
// (resolveSigningKey in cmd/mediaserver, before either package sees it).
//
// It returns sha256.Size bytes and is deterministic, which is the property the
// cache rests on: cmd/mediaserver derives this again on every boot, so the same
// configured value has to produce the same key or a restart would look to the
// next scan like a library whose every thumbnail had gone missing. Treat the
// result as the secret it is — nothing logs it, stores it or serves it.
//
// It does not enforce streaming.MinSigningKeyBytes, which is a division of
// labour rather than a claim that a short secret is harmless here. An image id
// is a truncated MAC over a tuple most of which a share reader already knows,
// so a guessable configured value is a target here much as it is for a
// signature. The floor is applied where refusing still achieves something —
// streaming.NewSigner refuses to sign at all, and resolveSigningKey warns as it
// passes the value on — and this function runs downstream of both, on whatever
// they let through. Failing closed here would trade a weak image id for a
// server that will not boot, which is the worse of the two. The floor's other
// half is applied in cmd/mediaserver rather than here, because this package
// does not import streaming: below the floor that command builds no
// thumbnailer, so a scan still derives ids through this function to protect
// cached frames from the sweep but mints no new one for a list response. Ids
// already stored keep being served as they were until the key is replaced,
// which re-keys the whole cache on the next scan.
//
// configured is never empty in practice — cmd/mediaserver resolves either an
// operator's value or a generated one — so a caller reaching this with nothing
// is a fault in this build rather than a configuration an operator can produce.
// It is refused with ErrNoImageIDKey all the same: HKDF over an empty secret
// and the public info string below is a key anyone can compute, and one of
// exactly the length ImageID accepts. The value is not trimmed, unlike
// streaming.NewSigner's, because trimming would move the key — and so every
// stored image id — for any deployment whose secret carries whitespace.
//
// Beyond that refusal, hkdf.Key's own errors are unreachable in this build: it
// errors only above 255 hash lengths (8160 bytes, against the 32 asked for
// here) or under GODEBUG fips140=only for a secret below 14 bytes, and nothing
// here sets that mode. Note what does not hold, though, unlike in streaming's
// own deriveKey, whose comment this otherwise mirrors: no floor has refused a
// short secret by this point, so a FIPS-only build over a short configured
// value is the one shape that could reach the second branch. Either error is
// returned rather than ignored so cmd/mediaserver can treat it as the boot
// fault it would be rather than mint unkeyed image ids with nothing to say why.
func DeriveImageIDKey(configured []byte) ([]byte, error) {
	return deriveKey(configured, imageIDKeyInfo, "image-id", ErrNoImageIDKey)
}

// subtitleIDKeyInfo binds the subtitle-id key to its purpose, as
// imageIDKeyInfo binds the image key to its own. The two labels differ so that
// the two derived keys do, which is what keeps holding one capability from
// being a shortcut to the other: an image id and a subtitle id are each the
// whole of their operation's authentication. Fixed by what it has produced
// from the first conversion on, for imageIDKeyInfo's reason.
const subtitleIDKeyInfo = "mediaplayer subtitle-id v1"

// DeriveSubtitleIDKey derives the key SubtitleID signs with, from the same
// configured text DeriveImageIDKey derives the image key from, on the same
// terms — deterministic, sha256.Size bytes, and refused for an empty secret
// with ErrNoSubtitleIDKey. Everything DeriveImageIDKey says about the floor it
// does not enforce and about what rotating the secret costs holds here too:
// a new secret renames every cached subtitle on the next scan.
func DeriveSubtitleIDKey(configured []byte) ([]byte, error) {
	return deriveKey(configured, subtitleIDKeyInfo, "subtitle-id", ErrNoSubtitleIDKey)
}

// deriveKey is the one derivation both keys share: HKDF over configured under
// the info label, refused for an empty secret with the caller's sentinel.
// purpose names the key in the wrapping of hkdf.Key's own, unreachable errors.
func deriveKey(configured []byte, info, purpose string, refusal error) ([]byte, error) {
	if len(configured) == 0 {
		return nil, fmt.Errorf("%w: deriving it from an empty secret", refusal)
	}
	// nil salt and a sha256.Size output, exactly as streaming's deriveKey does
	// it: nothing per-deployment to salt with, and the 32 is SHA-256's own.
	key, err := hkdf.Key(sha256.New, configured, nil, info, sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("library: deriving the %s key: %w", purpose, err)
	}
	return key, nil
}
