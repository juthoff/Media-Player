package streaming

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

const (
	// tokenVersion prefixes every token and is covered by the signature.
	//
	// Inside the MAC rather than outside it so that a v2 with different rules —
	// a different payload layout, a different hash — cannot be reached by
	// rewriting the prefix of a v1 token, and a v1 token cannot be replayed as a
	// v2 one. It costs nothing and it is the difference between a versioned
	// format and a decorated one.
	tokenVersion = "v1"

	// tokenSections is how many dot-separated parts a token has: version,
	// payload, signature.
	tokenSections = 3

	// MaxTokenLength is the longest token this server will look at, matching the
	// contract's maxLength for the parameter.
	//
	// Checked before anything else, because every later step allocates: an
	// unauthenticated caller should not be able to make the server base64-decode
	// a megabyte to be told no.
	MaxTokenLength = 1024

	// MaxLifetime is the longest a signed URL may live, the cap the contract
	// puts on it.
	MaxLifetime = time.Hour

	// DefaultLifetime is how long a URL lives when Options names no lifetime.
	//
	// The contract asks for "minutes, not hours": a player fetches a fresh URL
	// on every seek anyway, so a long expiry buys nothing and widens the window
	// in which a URL observed on the wire still works.
	DefaultLifetime = 5 * time.Minute

	// UnpairedDevice is what the device slot carries when a token is minted for
	// no identified device.
	//
	// The contract requires the payload to name a device, and states plainly
	// that this is attribution rather than authorisation: the stream endpoint
	// carries no device credential to check a token against, so Verify returns
	// the device and Serve never branches on it.
	//
	// createStreamUrl names the device that authenticated the request, because
	// that route requires a device token. This is the value left for a caller
	// with no device to name — a route moved out from behind that requirement,
	// or a test — and it exists so that such a token is attributed to nobody
	// rather than to an empty slot or to an identifier that would look real in a
	// log.
	UnpairedDevice = "unpaired"
)

// tokenEncoding is unpadded base64url: every byte it produces is legal in a URL
// path segment, so a token needs no escaping and survives r.PathValue
// byte-for-byte. Padding is dropped because '=' would have to be escaped.
//
// Strict, which matters for the signature. A 32-byte MAC encodes to 43
// characters, the last of which carries two bits the decoder would otherwise
// discard — so four distinct spellings of a token would decode to the same MAC
// and all four would verify. Nothing today counts tokens, but a replay cache or
// a revocation list keyed on the string would be bypassable four ways per token.
var tokenEncoding = base64.RawURLEncoding.Strict()

// Claims is what a stream token asserts: which title it plays, for whom, and
// until when.
//
// It is the whole payload. Nothing else is signed, and nothing outside it is
// trusted at stream time — in particular the file's location is looked up from
// the index by identifier rather than carried in the token, so a token cannot
// name a path.
type Claims struct {
	// ItemType is the kind of title, which is signed alongside the identifier
	// so that a token minted for a movie cannot resolve an episode that happens
	// to share one.
	ItemType library.ItemType
	// ItemID is the title this token plays.
	ItemID string
	// Device is who the token was issued to, for attribution only. See
	// UnpairedDevice.
	Device string
	// ExpiresAt is when the signature stops being accepted, to the second.
	ExpiresAt time.Time
}

// Signer mints and verifies stream tokens.
//
// It is safe for concurrent use: both fields are set once by NewSigner and
// never written, and hmac.New allocates a fresh MAC per call rather than
// sharing one.
type Signer struct {
	// key is the HMAC secret. It is a private copy, so a caller that reuses or
	// zeroes the slice it passed cannot change what this signer verifies.
	key []byte
	// now is the clock expiry is minted and checked against. Injectable so a
	// test can pin either side of an expiry boundary without sleeping.
	now func() time.Time
}

// NewSigner returns a Signer over key.
//
// An empty key is an error rather than a signer that produces unkeyed MACs.
// HMAC with an empty key is still a perfectly valid HMAC, so a signer built
// over one would mint and accept tokens that anyone who knows this format could
// mint too — a failure that looks exactly like success from the outside.
//
// now may be nil, which means time.Now.
func NewSigner(key []byte, now func() time.Time) (*Signer, error) {
	if len(key) == 0 {
		return nil, ErrUnsigned
	}
	if now == nil {
		now = time.Now
	}
	return &Signer{key: bytes.Clone(key), now: now}, nil
}

// Sign returns the token asserting c.
//
// The expiry is taken from c as given; the one-hour cap is applied where a
// lifetime is chosen, in New, rather than here. Sign does not consult the clock
// at all, which is what lets a test mint a token that has already expired.
func (s *Signer) Sign(c Claims) (string, error) {
	if !c.ItemType.Valid() {
		return "", fmt.Errorf("streaming: signing a token for item type %q: %w", c.ItemType, ErrTokenMalformed)
	}
	if c.ItemID == "" {
		return "", fmt.Errorf("streaming: signing a token with no item id: %w", ErrTokenMalformed)
	}

	signed := tokenVersion + "." + tokenEncoding.EncodeToString(encodeClaims(c))
	return signed + "." + tokenEncoding.EncodeToString(s.mac(signed)), nil
}

// Verify returns the claims a token asserts, or an error saying why it was
// refused.
//
// The order of the checks below is the security property, not a style choice,
// and each step is placed where it is for a reason the contract states:
//
//   - the length cap comes first, before any allocation or hashing;
//   - the MAC is required to be exactly sha256.Size bytes before it is
//     compared. hmac.Equal would refuse a truncated one anyway — it is
//     ConstantTimeCompare, which returns 0 on a length mismatch — so this
//     states the requirement rather than implementing it, and classifies a
//     short signature as malformed instead of as a failed comparison. It is
//     here because "over the full, untruncated MAC" is a property the contract
//     asks for by name, and a property that holds only through a detail of
//     another package is one nobody notices losing;
//   - the signature is checked before the payload is decoded, so a forged
//     payload never reaches the parser;
//   - the expiry is evaluated against this server's clock, never against
//     anything the caller could restate.
//
// Nothing here touches the filesystem, which is the other half of the
// requirement: a bad token cannot be used to probe which files exist.
func (s *Signer) Verify(token string) (Claims, error) {
	if len(token) > MaxTokenLength {
		return Claims{}, fmt.Errorf("streaming: token of %d bytes: %w", len(token), ErrTokenMalformed)
	}

	parts := strings.Split(token, ".")
	if len(parts) != tokenSections {
		return Claims{}, fmt.Errorf("streaming: token in %d sections: %w", len(parts), ErrTokenMalformed)
	}
	if parts[0] != tokenVersion {
		return Claims{}, fmt.Errorf("streaming: unknown token version: %w", ErrTokenMalformed)
	}

	sig, err := tokenEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, fmt.Errorf("streaming: undecodable signature: %w", ErrTokenMalformed)
	}
	if len(sig) != sha256.Size {
		return Claims{}, fmt.Errorf("streaming: signature of %d bytes: %w", len(sig), ErrTokenMalformed)
	}

	signed := token[:len(parts[0])+1+len(parts[1])]
	if !hmac.Equal(sig, s.mac(signed)) {
		return Claims{}, ErrTokenSignature
	}

	// INVARIANT: below the MAC check. Hoisting this decode above it feeds a
	// forged payload to the parser, and no test in this package would fail.
	payload, err := tokenEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, fmt.Errorf("streaming: undecodable payload: %w", ErrTokenMalformed)
	}
	c, err := decodeClaims(payload)
	if err != nil {
		return Claims{}, err
	}

	if !s.now().Before(c.ExpiresAt) {
		return Claims{}, ErrTokenExpired
	}
	return c, nil
}

// mac returns the HMAC-SHA256 of the signed portion of a token — everything up
// to and including the payload, so the version prefix is covered.
func (s *Signer) mac(signed string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(signed))
	return m.Sum(nil)
}

// encodeClaims renders c as the token payload.
//
// Every variable-length field is length-prefixed rather than separated by a
// delimiter. That is what makes the encoding unambiguous by construction: with
// a delimiter, an identifier containing that byte could be re-read as a shorter
// identifier plus a device of the attacker's choosing, and the only defence
// would be remembering to reject the byte at every place a field is set. The
// length prefix removes the class rather than guarding against it.
//
// The expiry is whole Unix seconds. The contract's expiresAt is a timestamp a
// client displays and compares, not a duration anything measures, so a second
// is finer than it needs to be and keeps the payload short.
func encodeClaims(c Claims) []byte {
	var b []byte
	b = appendField(b, string(c.ItemType))
	b = appendField(b, c.ItemID)
	b = appendField(b, c.Device)
	return binary.AppendUvarint(b, uint64(c.ExpiresAt.Unix()))
}

// appendField appends s as a uvarint length followed by its bytes.
func appendField(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// decodeClaims reads a payload back.
//
// It rejects trailing bytes, so a payload cannot carry a field this version
// does not read: an appended field would otherwise be signed, ignored, and
// invisible to everything that looks at the token.
//
// That is unambiguity, not canonicality. binary.Uvarint accepts a non-minimal
// encoding — 0x80 0x00 reads as zero in two bytes — so a key holder can pad any
// length prefix or the expiry and mint two distinct tokens for identical
// claims. Nothing depends on token equality today; anything that starts to, a
// replay cache or a count, needs a minimality check here first.
//
// The item type is validated here rather than by the caller. It arrives from a
// signed payload, so an invalid one means this server minted it, but a switch
// downstream that fell through on an unknown type would be a worse place to
// find that out.
func decodeClaims(payload []byte) (Claims, error) {
	rest := payload

	itemType, rest, err := readField(rest)
	if err != nil {
		return Claims{}, err
	}
	itemID, rest, err := readField(rest)
	if err != nil {
		return Claims{}, err
	}
	device, rest, err := readField(rest)
	if err != nil {
		return Claims{}, err
	}

	expires, n := binary.Uvarint(rest)
	if n <= 0 {
		return Claims{}, fmt.Errorf("streaming: unreadable expiry: %w", ErrTokenMalformed)
	}
	if len(rest) != n {
		return Claims{}, fmt.Errorf("streaming: %d bytes after the payload: %w", len(rest)-n, ErrTokenMalformed)
	}

	c := Claims{
		ItemType:  library.ItemType(itemType),
		ItemID:    itemID,
		Device:    device,
		ExpiresAt: time.Unix(int64(expires), 0).UTC(),
	}
	if !c.ItemType.Valid() {
		return Claims{}, fmt.Errorf("streaming: token item type %q: %w", c.ItemType, ErrTokenMalformed)
	}
	if c.ItemID == "" {
		return Claims{}, fmt.Errorf("streaming: token with no item id: %w", ErrTokenMalformed)
	}
	return c, nil
}

// readField reads one length-prefixed field and returns it with what follows.
//
// The length is checked against what is actually there before it is used to
// slice, so a payload claiming a field longer than itself is refused rather
// than panicking.
func readField(b []byte) (string, []byte, error) {
	length, n := binary.Uvarint(b)
	if n <= 0 {
		return "", nil, fmt.Errorf("streaming: unreadable field length: %w", ErrTokenMalformed)
	}
	b = b[n:]
	if length > uint64(len(b)) {
		return "", nil, fmt.Errorf("streaming: field length beyond the payload: %w", ErrTokenMalformed)
	}
	return string(b[:length]), b[length:], nil
}

// rejected reports whether err is one of the three reasons a token does not
// verify, all of which Serve answers identically. Anything else from Verify
// would be a fault in this package rather than a bad token, and must not be
// laundered into a 403.
func rejected(err error) bool {
	return errors.Is(err, ErrTokenMalformed) ||
		errors.Is(err, ErrTokenSignature) ||
		errors.Is(err, ErrTokenExpired)
}
