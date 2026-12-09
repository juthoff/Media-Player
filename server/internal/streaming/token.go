package streaming

import (
	"bytes"
	"crypto/hkdf"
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
	// puts on it. internal/config keeps its own copy, maxStreamLifetime,
	// rather than importing this package for one constant; the two move
	// together by convention, not by the compiler.
	//
	// Verify reads it too, as the furthest ahead of its own clock an expiry may
	// lie, so raising it also raises how much a backward clock step can revive.
	MaxLifetime = time.Hour

	// DefaultLifetime is how long a URL lives when Options names no lifetime.
	//
	// The contract asks for "minutes, not hours": a player fetches a fresh URL
	// on every seek anyway, so a long expiry buys nothing and widens the window
	// in which a URL observed on the wire still works.
	DefaultLifetime = 5 * time.Minute

	// UnpairedHolder is what the holder slot carries when a token is minted for
	// nobody identified.
	//
	// The contract requires the payload to name a device, and states plainly
	// that this is attribution rather than authorisation: the stream endpoint
	// carries no device credential to check a token against, so Verify returns
	// the holder and Serve never branches on it.
	//
	// createStreamUrl names the device that authenticated the request, or the
	// Home Assistant user where the request came through Ingress with no device
	// behind it (ADR 0039), because that route requires one or the other. This
	// is the value left for a caller with neither to name — a route moved out
	// from behind that requirement, or a test — and it exists so that such a
	// token is attributed to nobody rather than to an empty slot or to an
	// identifier that would look real in a log.
	UnpairedHolder = "unpaired"

	// MinSigningKeyBytes is the shortest configured signing key this package
	// will sign with. Below it NewSigner refuses, and a server built over such a
	// key mints nothing and accepts nothing.
	//
	// `openssl rand -base64 32` yields 44 ASCII bytes, comfortably above it. The
	// margin is deliberate: the recipe the README recommends should never trip
	// the floor, and the value is measured as configured text rather than
	// decoded, so a threshold set at the recipe's own length would be a coin
	// toss. Bytes and not runes, which the name says and which only diverges for
	// a non-ASCII passphrase — one the entropy note below argues against anyway.
	//
	// It gates two things, and only one of them is an operator's. When nothing
	// is configured, cmd/mediaserver generates a key and passes it here — 32
	// random bytes base64-encoded to 44 characters. Raising this constant past
	// 44 would make the server refuse the key it generated for itself, on every
	// install, at boot. Any change above that number has to raise
	// cmd/mediaserver's signingKeyBytes in the same commit; a test over there
	// pins the relationship, so the drift is a red suite rather than a household
	// discovering it on the next restart.
	//
	// This is a length floor, not an entropy floor, and it cannot be anything
	// else: nothing can measure how guessable a passphrase is by looking at it.
	// A 32-character English sentence carries maybe a sixth of the entropy the
	// recipe does. What the floor buys is that the cheapest thing an operator
	// can type is no longer short enough to enumerate offline against a single
	// observed signature, which is the attack a LAN-sniffable signed URL opens.
	MinSigningKeyBytes = 32

	// keyDerivationInfo binds a derived key to this one purpose, so that the same
	// configured text used for a second purpose one day derives a different key
	// rather than the same one twice.
	//
	// It is emphatically not a rotation lever, and the version suffix should not
	// be read as one. The label is a compile-time constant in this source, so
	// anyone holding the configured value recomputes the new key from a bumped
	// label in one line: the only thing that rotates this secret is replacing the
	// configured value. Bumping the suffix invalidates outstanding URLs, which
	// expire within DefaultLifetime anyway, and needs a rebuild to do it.
	//
	// Its own v1 is unrelated to tokenVersion's: that one versions the wire
	// format, this one the key's purpose, and neither follows the other.
	keyDerivationInfo = "mediaplayer stream-url signing key v1"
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
	// Holder is who the token was issued to, for attribution only: a device
	// id, a Home Assistant user behind a prefix, or UnpairedHolder. See
	// UnpairedHolder.
	Holder string
	// ExpiresAt is when the signature stops being accepted, to the second.
	ExpiresAt time.Time
}

// Signer mints and verifies stream tokens.
//
// It is safe for concurrent use: both fields are set once by NewSigner and
// never written, and hmac.New allocates a fresh MAC per call rather than
// sharing one.
//
// Only NewSigner builds a usable one. The zero value compiles from any package,
// so it fails closed instead: Sign and Verify both return ErrUnsigned.
type Signer struct {
	// key is the HMAC secret: the derived key, never the configured text.
	// deriveKey allocates it, so it is already private to this signer — a
	// caller that reuses or zeroes the slice it passed cannot change what this
	// signer verifies. INVARIANT: nothing may assign a caller's slice here
	// without copying it first. Empty only on a Signer NewSigner did not
	// build, which is what unkeyed tests for.
	key []byte
	// now is the clock expiry is minted and checked against. Injectable so a
	// test can pin either side of an expiry boundary without sleeping.
	now func() time.Time
}

// deriveKey turns the configured text into the fixed-size HMAC key.
//
// Be clear about what this does and does not buy. It adds no entropy — HMAC
// already hashes a key longer than its block and zero-pads a shorter one, so a
// guessable passphrase costs an attacker exactly as much either way.
// MinSigningKeyBytes is what stands between a weak key and a signature, not
// this. What derivation buys is that the key handed to hmac.New is 32 uniform
// bytes bound to keyDerivationInfo whatever shape the operator configured — raw
// text, base64 and hex each become 32 uniform bytes, though of course not the
// same 32, since nothing here decodes anything — which settles for good the
// question of whether this package ought to be decoding the configured value on
// the way in. It should not, and now nothing depends on the answer.
//
// The salt is nil deliberately. There is no per-deployment value available to
// salt with, and a constant salt is public and would add nothing the constant
// info does not; inventing a configuration field to hold one would be a setting
// an operator cannot answer usefully.
func deriveKey(configured []byte) ([]byte, error) {
	// 32 because that is SHA-256's own output length, not because
	// MinSigningKeyBytes happens to be 32 as well: the two are unrelated, and
	// changing one must not follow the other.
	key, err := hkdf.Key(sha256.New, configured, nil, keyDerivationInfo, sha256.Size)
	if err != nil {
		// Structurally unreachable: hkdf.Key errors only above 255 hash lengths
		// (8160 bytes, against the 32 asked for here) or under GODEBUG
		// fips140=only for a secret below 14 bytes, which NewSigner's floor has
		// already refused. Propagated rather than ignored because New turns it
		// into a boot failure, which is right for a fault in this build.
		return nil, fmt.Errorf("streaming: deriving the signing key: %w", err)
	}
	return key, nil
}

// NewSigner returns a Signer over the key derived from key.
//
// An empty key is an error rather than a signer that produces unkeyed MACs.
// HMAC with an empty key is still a perfectly valid HMAC, so a signer built
// over one would mint and accept tokens that anyone who knows this format could
// mint too — a failure that looks exactly like success from the outside.
//
// A key shorter than MinSigningKeyBytes is refused for the same reason one step
// weaker: it would mint tokens whose MAC an attacker can reproduce by
// enumerating the key offline against one observed URL, which is a failure that
// also looks exactly like success from the outside. Refusing here rather than
// warning elsewhere is the point of the issue this closes — signing with a key
// that cannot carry a signature's weight is worse than not signing, because
// only one of the two is honest about it.
//
// The two are separate errors, ErrUnsigned and ErrKeyTooShort, so a caller can
// tell an absent key from a present one; both mean the same thing to a
// Streamer, which collapses them. Any other error is a failure to derive the
// key — a fault in this build rather than in a configuration — and New
// propagates that one rather than collapsing it.
//
// Surrounding whitespace is trimmed before the key is measured and before it is
// derived, so that a value pasted with a trailing newline is the same key as the
// one typed without it, and so that a run of spaces cannot pad a short key over
// the floor. Nothing else is decoded or normalised; deriveKey explains why that
// is harmless.
//
// That trim is load-bearing outside this package as well as inside it, which is
// worth knowing before anyone relaxes it: because it runs before the
// measurement, any key generator feeding this has to produce a value that
// cannot begin or end in whitespace. It is why cmd/mediaserver's
// generateSigningKey encodes its random bytes rather than passing them raw.
//
// now may be nil, which means time.Now.
func NewSigner(key []byte, now func() time.Time) (*Signer, error) {
	// INVARIANT: empty is checked before short, or an unset key is reported as
	// too short and sends an operator looking for a setting they never wrote;
	// and both are checked before deriveKey, which turns any input at all —
	// empty included — into 32 uniform bytes and would hide both.
	key = bytes.TrimSpace(key)
	if len(key) == 0 {
		return nil, ErrUnsigned
	}
	if len(key) < MinSigningKeyBytes {
		return nil, fmt.Errorf("streaming: a %d-byte signing key is below the %d-byte minimum: %w",
			len(key), MinSigningKeyBytes, ErrKeyTooShort)
	}
	derived, err := deriveKey(key)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &Signer{key: derived, now: now}, nil
}

// Sign returns the token asserting c.
//
// The expiry is taken from c as given; the one-hour cap is applied where a
// lifetime is chosen, in New, rather than here. Sign does not consult the clock
// at all, which is what lets a test mint a token that has already expired.
//
// Returns ErrTokenMalformed for claims it cannot mint — an invalid item type or
// an empty item identifier — and ErrUnsigned on a Signer NewSigner did not
// build, before looking at the claims at all.
func (s *Signer) Sign(c Claims) (string, error) {
	if s.unkeyed() {
		return "", ErrUnsigned
	}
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
//   - a Signer NewSigner did not build refuses first (see below), and the
//     length cap comes next, before any allocation or hashing;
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
//     anything the caller could restate, and an expiry further ahead of that
//     clock than MaxLifetime is refused as expired too, since only a clock
//     that has gone backwards produces one.
//
// Nothing here touches the filesystem, which is the other half of the
// requirement: a bad token cannot be used to probe which files exist.
//
// A Signer NewSigner did not build returns ErrUnsigned ahead of all of the
// above, whatever the token. That is not one of the three refusals rejected
// recognises: it is a fault in whoever built the signer, not a bad token.
func (s *Signer) Verify(token string) (Claims, error) {
	// Ahead of everything, the length cap included: a zero Signer would accept
	// any token signed over an empty key, and has no clock to check one with.
	if s.unkeyed() {
		return Claims{}, ErrUnsigned
	}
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

	now := s.now()
	if !now.Before(c.ExpiresAt) {
		return Claims{}, fmt.Errorf("streaming: expiry has passed: %w", ErrTokenExpired)
	}
	// No lifetime New accepts mints an expiry this far ahead, so a token that
	// shows one was minted while the clock read later than it does now — the
	// RTC-less Pi before NTP has synchronised, or after a backward step. Refusing
	// it caps what such a step can revive at MaxLifetime's window of expiries —
	// not the configured lifetime — instead of every URL captured since.
	// INVARIANT: After, not !Before — a URL minted at the full cap lands exactly
	// on this bound, and only because Issue truncates its expiry down to the second.
	if c.ExpiresAt.After(now.Add(MaxLifetime)) {
		return Claims{}, fmt.Errorf("streaming: expiry beyond the longest lifetime this server issues: %w", ErrTokenExpired)
	}
	return c, nil
}

// unkeyed reports whether s was built some other way than by NewSigner — in
// practice, as &Signer{} from outside the package, which the exported type
// cannot prevent. NewSigner always stores a sha256.Size derived key, so any other
// length marks exactly that case, and signing with an empty one would produce the
// unkeyed MAC NewSigner refuses to. A nil Signer counts too, so that it refuses
// rather than panicking.
func (s *Signer) unkeyed() bool {
	return s == nil || len(s.key) != sha256.Size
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
// identifier plus a holder of the attacker's choosing, and the only defence
// would be remembering to reject the byte at every place a field is set. The
// length prefix removes the class rather than guarding against it.
//
// The expiry is whole Unix seconds. The contract's expiresAt is a timestamp a
// client displays and compares, not a duration anything measures, so a second
// is finer than it needs to be and keeps the payload short. It is written as
// binary.AppendUvarint's minimal encoding and must stay that way, because
// decodeClaims refuses a padded one: widening it would make this function emit
// payloads its own reader rejects. That pairing is the point — one set of
// claims, one payload.
func encodeClaims(c Claims) []byte {
	var b []byte
	b = appendField(b, string(c.ItemType))
	b = appendField(b, c.ItemID)
	b = appendField(b, c.Holder)
	return binary.AppendUvarint(b, uint64(c.ExpiresAt.Unix())) //nolint:gosec // decodeClaims reverses the same bit-for-bit reinterpretation, so the round trip is exact
}

// appendField appends s as a uvarint length followed by its bytes. The prefix
// is binary.AppendUvarint's minimal encoding, which readField requires: a
// padded prefix is refused rather than read.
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
// Every varint in a payload goes through readUvarint rather than
// binary.Uvarint directly — the expiry below, and each field's length prefix
// inside readField — which is what makes the encoding canonical rather than
// merely unambiguous. Refusing trailing bytes gives each payload exactly one
// reading; refusing a padded varint is the other direction, and gives each set
// of claims exactly one payload. Without it a key holder could widen any length
// prefix or the expiry and mint two byte-distinct tokens asserting identical
// claims. See readUvarint's own doc for why that was worth closing now rather
// than deferring to whichever feature first depends on token-byte identity.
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
	holder, rest, err := readField(rest)
	if err != nil {
		return Claims{}, err
	}

	expires, n := readUvarint(rest)
	// n <= 0 covers an expiry that would not decode and one that decoded but was
	// padded alike — readUvarint folds the second into the first, so "unreadable"
	// here also means non-minimal.
	if n <= 0 {
		return Claims{}, fmt.Errorf("streaming: unreadable expiry: %w", ErrTokenMalformed)
	}
	if len(rest) != n {
		return Claims{}, fmt.Errorf("streaming: %d bytes after the payload: %w", len(rest)-n, ErrTokenMalformed)
	}

	c := Claims{
		ItemType:  library.ItemType(itemType),
		ItemID:    itemID,
		Holder:    holder,
		ExpiresAt: time.Unix(int64(expires), 0).UTC(), //nolint:gosec // reverses encodeClaims' reinterpretation; the payload is HMAC-verified, so only this server's key could mint an out-of-range value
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
//
// A padded length prefix is refused as well, and reported as unreadable rather
// than under a reason of its own: readUvarint reports both as n <= 0, and no
// caller acts on the difference. See readUvarint for why a padded prefix is
// refused at all.
func readField(b []byte) (string, []byte, error) {
	length, n := readUvarint(b)
	// n <= 0 covers a length prefix that would not decode and one that decoded but
	// was padded alike — readUvarint folds the second into the first, so
	// "unreadable" here also means non-minimal.
	if n <= 0 {
		return "", nil, fmt.Errorf("streaming: unreadable field length: %w", ErrTokenMalformed)
	}
	b = b[n:]
	if length > uint64(len(b)) {
		return "", nil, fmt.Errorf("streaming: field length beyond the payload: %w", ErrTokenMalformed)
	}
	return string(b[:length]), b[length:], nil
}

// readUvarint decodes a uvarint from the start of b, refusing a non-minimal
// (padded) encoding — issue #72.
//
// binary.Uvarint alone accepts one: 0x80 0x00 reads as the same zero a bare
// 0x00 does, just in two bytes instead of one. Left unchecked, that lets a key
// holder pad any field's length prefix or the expiry and mint two
// byte-distinct tokens that decode to identical claims. Nothing in this
// package depends on token-byte identity today, so the padding changes
// nothing here — but decodeClaims' callers cannot tell a padded token from an
// unpadded one apart from its bytes, so a future replay cache, revocation
// list or per-token limiter keyed on those bytes would under-count or
// under-block a caller who simply re-encodes the same claims padded. Closed
// here, once, rather than left for whichever of those a household's growth
// happens to add first.
//
// Re-encoding the decoded value with binary.PutUvarint and comparing the byte
// count it took against n is what catches every padding without a second
// hand-rolled decoder, and without depending on where in the encoding the
// padding sits: the minimal encoding of a value has exactly one length, so any
// longer encoding that still decodes to that value is padded by definition.
//
// The return shape matches binary.Uvarint's own, so every caller here checks
// n <= 0 and nothing more: zero for a buffer that ends mid-varint, negative
// for bytes this decoder will not accept. binary.Uvarint's own negative — it
// returns minus the number of bytes read on a 64-bit overflow, which cannot be
// fewer than ten — passes through unchanged, and a non-minimal encoding is
// reported as -1. The two therefore stay distinguishable for anyone who ever
// needs to, though nothing here does: both mean refuse the token. The value
// returned alongside a non-positive n is always zero and carries nothing.
func readUvarint(b []byte) (uint64, int) {
	v, n := binary.Uvarint(b)
	if n <= 0 {
		return 0, n
	}
	// Sized for the widest encoding of any uint64 rather than for the small values
	// this format expects: PutUvarint panics on a buffer too short for v, and v is
	// whatever the payload decoded to.
	var buf [binary.MaxVarintLen64]byte
	if binary.PutUvarint(buf[:], v) != n {
		return 0, -1
	}
	return v, n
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
