// Tests for internal/streaming's stream token: what Signer mints, what Verify
// accepts back, and which of the three refusals a bad token earns.
//
// Package streaming_test, from outside the package. NewSigner, Sign, Verify,
// Claims and the three sentinels are the whole surface a token has, and every
// scenario below is reachable through it. Where a scenario needs a token this
// server would never mint — a payload that is not base64, a MAC one byte short,
// a signature computed over an empty key — the test assembles one itself from
// the format doc.go documents rather than reaching inside the package. That
// duplication is the point: rawToken is a second, independent statement of the
// wire format, so changing the format has to be a deliberate act on both sides
// rather than a silent one on one.
//
// The key those tokens are signed with is restated here on the same terms. The
// configured text is not the HMAC key — it is run through HKDF first — so a
// hand-assembled token has to derive it too, and derivedKey does that from the
// hash, the label and the length written out rather than borrowed.
//
// This file also holds what the other two external test files borrow from it:
// testSigningKey, shortSigningKey, the wire-format helpers, derivedKey and
// newSigner. streamer_test.go uses rawToken to forge the tokens NewSigner
// refuses to mint — the ones signed over a key it will not build a signer on.
//
// Scenarios:
//  1. a minted token round-trips every claim — checks: Claims.ItemType,
//     Claims.ItemID, Claims.Holder and Claims.ExpiresAt as Verify returns them
//  2. a token minted with another key does not verify — checks: that the error
//     is ErrTokenSignature rather than ErrTokenMalformed, and that no claims
//     came back with it
//  3. a token that is not this server's shape is refused, and by the check that
//     ought to refuse it — checks, per tampered token: which of
//     ErrTokenMalformed and ErrTokenSignature Verify returns. Includes a MAC
//     one byte short, which is the assertion that pins the comparison as being
//     over the full, untruncated MAC
//  4. expiry is decided by this server's clock — checks: Verify's error one
//     second before the expiry, at the expiry second itself, one second after
//     and a month after; Verify's error with the clock exactly MaxLifetime
//     behind the expiry, one second further behind, and a month behind, which
//     is the bound that stops a clock stepped backwards reviving a token; and
//     that Sign mints an already-expired token without complaint
//  5. a field carrying a delimiter round-trips unchanged — checks:
//     Claims.ItemID and Claims.Holder for values containing '.', '|' and NUL
//  6. a payload with trailing bytes is refused even when the MAC is good —
//     checks: that the error is ErrTokenMalformed
//  7. a token longer than the contract's cap is refused — checks: the error for
//     the first token over MaxTokenLength, and that the longest token at or
//     under it still verifies
//  8. a signer over an empty key is refused — checks: that NewSigner returns
//     ErrUnsigned and no signer, for a nil and for an empty key
//  9. a key below the minimum is refused, and the minimum itself is not —
//     checks, per key length: that NewSigner returns ErrKeyTooShort and not
//     ErrUnsigned and no signer below the floor, that the message carries both
//     the key's length and the minimum, and that a key of exactly
//     MinSigningKeyBytes mints a token that verifies — including one whose
//     byte length and rune count diverge, which pins the floor as measured in
//     bytes rather than runes
//  10. the HMAC key is derived from the configured text — checks: that a token
//     signed with the configured text used directly as the key is
//     ErrTokenSignature, and that the same payload signed with the
//     independently derived key verifies
//  11. a token survives a URL path segment unescaped — checks: the token against
//     ^[A-Za-z0-9._-]+$, and that url.Parse leaves Path and EscapedPath equal
//     to the path it was given
//  12. Sign refuses claims it cannot mint — checks: the error and the empty
//     token for an invalid item type and for an empty item id
//  13. the derived key is independent of the caller's buffer — checks: that a
//     token still verifies after the caller zeroed the slice it passed, and
//     that a signer built over the zeroed slice refuses that same token
//  14. surrounding whitespace is trimmed before the key is measured — checks,
//     per key: which sentinel NewSigner returns for a key one byte short
//     carrying a trailing newline and for a key of nothing but spaces, that it
//     is not the other sentinel, and that a key of exactly MinSigningKeyBytes
//     wrapped in whitespace mints a token the signer over its trimmed form
//     verifies, and the other way round
//  15. a payload that runs out mid-field is refused rather than read past —
//     checks, per truncated payload: that Verify returns ErrTokenMalformed and
//     that no claims came back. Every one of them is correctly signed, so the
//     parser is the only thing that can refuse them
//  16. a payload spelling one of its varints the long way is refused — checks:
//     that the canonical payload verifies to every claim, and then, per padded
//     payload: that the token differs from the canonical one byte for byte,
//     that binary.Uvarint alone still reads the padding as the same number, and
//     that Verify returns ErrTokenMalformed and no claims
//  17. a Signer that NewSigner did not build refuses to sign or verify —
//     checks: that Sign on &Signer{} returns ErrUnsigned and no token; per
//     token (one signed over an empty key, one signed over the derived test
//     key, one over the length cap), that Verify on &Signer{} returns
//     ErrUnsigned and no claims without panicking; and that a nil *Signer
//     gets ErrUnsigned from both rather than a panic
//
// Out of scope:
//   - The holder field as authorisation. Nothing branches on it: the stream
//     endpoint carries no device credential to check it against, so it is
//     asserted as a value that round-trips and nothing more.
//   - The one-hour lifetime cap as New applies it, where a lifetime is chosen.
//     streamer_test.go covers it. Verify's own use of MaxLifetime, as the
//     furthest ahead of its clock an expiry may lie, is scenario 4.
//   - How a refusal becomes a status. Serve collapses all three sentinels into
//     ErrTokenRejected, and internal/api renders that; both are asserted where
//     they happen.
package streaming_test

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// testSigningKey is what every scenario in this package signs with. A fixed
// value, because a token minted here is only ever verified here. Long enough to
// clear MinSigningKeyBytes, because everything that expects a working signer
// depends on it doing so.
const testSigningKey = "a-stream-signing-key-of-a-reasonable-length"

// shortSigningKey is a configured key below MinSigningKeyBytes: what an
// operator types when they read the setting as a password rather than as a key.
// Nothing in this package will sign with it, which is what the scenarios using
// it are about.
const shortSigningKey = "zu-kurz"

// wireVersion is the prefix doc.go documents, restated here so that a token
// assembled by hand does not borrow the constant it is meant to check.
const wireVersion = "v1"

// testExpiry is the expiry every scenario that does not care about the clock
// mints against. Whole seconds, because that is the resolution the payload
// carries.
var testExpiry = time.Date(2026, 3, 1, 20, 30, 0, 0, time.UTC)

// newSigner returns a Signer over key, failing the test rather than the
// scenario when one cannot be built.
func newSigner(t *testing.T, key string, now func() time.Time) *streaming.Signer {
	t.Helper()

	signer, err := streaming.NewSigner([]byte(key), now)
	if err != nil {
		t.Fatalf("NewSigner() = %v, want a signer", err)
	}
	return signer
}

// encodePayload renders claims as the token payload: three length-prefixed
// fields followed by the expiry as whole Unix seconds.
//
// Written out here rather than borrowed, so that a change to the encoding shows
// up as a failing test rather than as two copies agreeing with each other.
func encodePayload(c streaming.Claims) []byte {
	var b []byte
	for _, field := range []string{string(c.ItemType), c.ItemID, c.Holder} {
		b = binary.AppendUvarint(b, uint64(len(field)))
		b = append(b, field...)
	}
	return binary.AppendUvarint(b, uint64(c.ExpiresAt.Unix()))
}

// derivedKey recomputes the key a Signer actually signs with: HKDF-SHA256 over
// the configured text, no salt, bound to the label this package binds it to,
// cut to the hash's own length.
//
// Written out here rather than borrowed, for the reason encodePayload records:
// two copies that agree because they are one copy prove nothing. The label in
// particular is not a rotation lever, but bumping its version still
// invalidates every URL signed under the old one, so a change to it has to
// show up as a failing test rather than as a silent flag day.
//
// Every hand-assembled token that is meant to verify goes through here. The
// ones that are not — the forgeries in scenario 10 and in streamer_test.go —
// sign over the configured text itself, which is precisely what makes them
// forgeries.
func derivedKey(t *testing.T, configured string) []byte {
	t.Helper()

	key, err := hkdf.Key(sha256.New, []byte(configured), nil,
		"mediaplayer stream-url signing key v1", 32)
	if err != nil {
		t.Fatalf("deriving the signing key: %v", err)
	}
	return key
}

// signRaw assembles a token out of a version and an already-encoded payload
// section, signing whatever it is handed.
//
// It takes the payload as a string rather than as bytes so that a scenario can
// present a payload section that is not base64 at all, which is a branch Verify
// has and Sign cannot produce.
func signRaw(key []byte, version, payloadSection string) string {
	signed := version + "." + payloadSection
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// rawToken mints a token for claims without going through Sign.
//
// Two scenarios need it: one that signs a payload this package would refuse to
// build, and streamer_test.go's fail-closed checks, which need the tokens an
// outsider would mint over the keys NewSigner will not build a signer on — an
// empty one and one below the minimum.
func rawToken(key []byte, c streaming.Claims) string {
	return signRaw(key, wireVersion, base64.RawURLEncoding.EncodeToString(encodePayload(c)))
}

// padUvarint spells v as a varint of exactly size bytes, which for any size
// beyond the value's own is a padded encoding.
//
// It is what an attacker with the signing key — or a second implementation of
// this format that was careless about it — would produce: the low seven bits
// of v go in the first byte, the next seven in the second and so on, with the
// continuation bit set on every byte but the last. A value needing fewer
// groups than size simply contributes zero bits to the extra ones, which is
// exactly why binary.Uvarint reads it back as v and why refusing it takes a
// deliberate check.
//
// Written out here rather than borrowed, for the reason encodePayload records.
// Nothing in the package produces these bytes, so there is nothing to borrow
// from in any case.
func padUvarint(v uint64, size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(v>>(7*uint(i)))&0x7f | 0x80
	}
	b[size-1] &^= 0x80
	return b
}

// sections splits a token into its three parts, failing the test if it does not
// have three.
func sections(t *testing.T, token string) []string {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("a minted token has %d sections, want 3", len(parts))
	}
	return parts
}

// bend returns s with the byte at i replaced by a different character from the
// token's own alphabet.
//
// Staying inside the alphabet is what makes the tampering meaningful: the token
// keeps its shape, so whichever check refuses it is the check under test rather
// than the split.
func bend(s string, i int) string {
	b := []byte(s)
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	return string(b)
}

// TestSigner checks what a stream token asserts and what it takes to have one
// refused. See the file header for the scenario list.
func TestSigner(t *testing.T) {
	t.Parallel()

	t.Run("a minted token round-trips every claim", func(t *testing.T) {
		t.Parallel()

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })

		tests := []struct {
			name   string
			claims streaming.Claims
		}{
			{
				name: "a movie for the unpaired device",
				claims: streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "an episode, which is the other playable kind",
				claims: streaming.Claims{
					ItemType:  library.ItemEpisode,
					ItemID:    "ep_7z9q2mv4xa",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "a named device, which pairing will supply later",
				claims: streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Holder:    "wohnzimmer-fernseher",
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "an empty device, which is a value the payload can carry",
				claims: streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Holder:    "",
					ExpiresAt: testExpiry,
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Claims.ItemType, Claims.ItemID, Claims.Holder
				// and Claims.ExpiresAt as Verify returns them.
				t.Parallel()

				token, err := signer.Sign(tc.claims)
				if err != nil {
					t.Fatalf("Sign() = %v, want a token", err)
				}

				got, err := signer.Verify(token)
				if err != nil {
					t.Fatalf("Verify() = %v, want the claims back", err)
				}
				if got.ItemType != tc.claims.ItemType {
					t.Errorf("Claims.ItemType = %q, want %q", got.ItemType, tc.claims.ItemType)
				}
				if got.ItemID != tc.claims.ItemID {
					t.Errorf("Claims.ItemID = %q, want %q", got.ItemID, tc.claims.ItemID)
				}
				if got.Holder != tc.claims.Holder {
					t.Errorf("Claims.Holder = %q, want %q", got.Holder, tc.claims.Holder)
				}
				// Equal rather than ==, because the payload carries Unix seconds and
				// the value comes back in UTC however it went in.
				if !got.ExpiresAt.Equal(tc.claims.ExpiresAt) {
					t.Errorf("Claims.ExpiresAt = %s, want %s", got.ExpiresAt, tc.claims.ExpiresAt)
				}
			})
		}
	})

	t.Run("a token minted with another key does not verify", func(t *testing.T) {
		// Attributes checked: that Verify returns ErrTokenSignature rather than
		// ErrTokenMalformed, and that no claims came back with it.
		t.Parallel()

		// Two signers over two keys is the whole threat model: the format is
		// public, so what stops anyone minting a URL is the key and nothing else.
		mine := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		theirs := newSigner(t, "a-different-key-of-a-reasonable-length", nil)

		token, err := theirs.Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		got, err := mine.Verify(token)
		if !errors.Is(err, streaming.ErrTokenSignature) {
			t.Errorf("Verify() = %v, want ErrTokenSignature — the shape is this server's, "+
				"only the key is not", err)
		}
		if got != (streaming.Claims{}) {
			t.Errorf("Verify() returned %+v alongside the error", got)
		}
	})

	t.Run("a token that is not this server's shape is refused", func(t *testing.T) {
		t.Parallel()

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		valid, err := signer.Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}
		parts := sections(t, valid)

		// The MAC decoded, so a scenario can present one of the wrong length. A
		// shortened MAC is the row this whole table exists for: hmac.Equal over
		// four bytes compares four bytes and reports a match, so a signature that
		// is merely a prefix of the real one must be refused on its length before
		// it is ever compared.
		mac, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decoding the signature of a minted token: %v", err)
		}
		encode := base64.RawURLEncoding.EncodeToString
		// The derived key, not the configured text: the rows below have to be
		// correctly signed so that only the payload parser can refuse them, and a
		// MAC over the text itself would be refused a step earlier as a forgery.
		key := derivedKey(t, testSigningKey)

		tests := []struct {
			name  string
			token string
			want  error
		}{
			{
				name:  "an empty string, which is what an absent path segment looks like",
				token: "",
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a token with the signature section removed",
				token: parts[0] + "." + parts[1],
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a token with a fourth section appended",
				token: valid + ".AAAA",
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a version this server has never minted",
				token: bend(valid, 1),
				want:  streaming.ErrTokenMalformed,
			},
			{
				// Refused on the version before the MAC is even computed. The
				// prefix is inside the signature as well, so a v2 with different
				// rules cannot be reached by relabelling a v1 token either way.
				name:  "a v1 token relabelled as a later version",
				token: "v2." + parts[1] + "." + parts[2],
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a flipped byte in the payload",
				token: parts[0] + "." + bend(parts[1], 0) + "." + parts[2],
				want:  streaming.ErrTokenSignature,
			},
			{
				name:  "a flipped byte in the signature",
				token: parts[0] + "." + parts[1] + "." + bend(parts[2], 0),
				want:  streaming.ErrTokenSignature,
			},
			{
				name:  "a signature one byte short, which must not verify as a prefix",
				token: parts[0] + "." + parts[1] + "." + encode(mac[:len(mac)-1]),
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a signature one byte long",
				token: parts[0] + "." + parts[1] + "." + encode(append(append([]byte(nil), mac...), 0)),
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a signature that is not base64 at all",
				token: parts[0] + "." + parts[1] + ".!!!!",
				want:  streaming.ErrTokenMalformed,
			},
			{
				// Everything below here is correctly signed with this server's own
				// key, so only the payload parser can refuse it. They are the shapes
				// a bug in this package could mint, and the reason decodeClaims
				// validates what it reads instead of trusting the signature.
				name:  "a correctly signed payload that is not base64",
				token: signRaw(key, wireVersion, "!!!!"),
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a correctly signed empty payload",
				token: signRaw(key, wireVersion, ""),
				want:  streaming.ErrTokenMalformed,
			},
			{
				name:  "a correctly signed field claiming to run past the payload",
				token: signRaw(key, wireVersion, encode([]byte{200, 1, 'm'})),
				want:  streaming.ErrTokenMalformed,
			},
			{
				name: "a correctly signed payload with no expiry after the fields",
				token: signRaw(key, wireVersion, encode([]byte{
					5, 'm', 'o', 'v', 'i', 'e', 2, 'm', 'v', 0,
				})),
				want: streaming.ErrTokenMalformed,
			},
			{
				name: "a correctly signed item type that is not a playable kind",
				token: rawToken(key, streaming.Claims{
					ItemType:  library.ItemType("series"),
					ItemID:    "sr_dfx3hg2qk7",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				}),
				want: streaming.ErrTokenMalformed,
			},
			{
				name: "a correctly signed token naming no item",
				token: rawToken(key, streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				}),
				want: streaming.ErrTokenMalformed,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: which sentinel Verify returns, and that no
				// claims came back with it.
				t.Parallel()

				got, err := signer.Verify(tc.token)
				if !errors.Is(err, tc.want) {
					t.Errorf("Verify() = %v, want %v", err, tc.want)
				}
				if got != (streaming.Claims{}) {
					t.Errorf("Verify() returned %+v alongside the error", got)
				}
			})
		}
	})

	t.Run("expiry is decided by this server's clock", func(t *testing.T) {
		t.Parallel()

		// Sign never consults the clock, which is what lets this mint a token that
		// has already expired without waiting for anything. Every row below
		// verifies the same token against a different pinned now.
		token, err := newSigner(t, testSigningKey, nil).Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		tests := []struct {
			name string
			now  time.Time
			want error
		}{
			{
				name: "a second before the expiry, which still plays",
				now:  testExpiry.Add(-time.Second),
				want: nil,
			},
			{
				name: "the expiry second itself, which does not",
				now:  testExpiry,
				want: streaming.ErrTokenExpired,
			},
			{
				name: "a second after the expiry",
				now:  testExpiry.Add(time.Second),
				want: streaming.ErrTokenExpired,
			},
			{
				name: "long after the expiry, which is a URL off an old log file",
				now:  testExpiry.Add(30 * 24 * time.Hour),
				want: streaming.ErrTokenExpired,
			},
			{
				name: "exactly one lifetime before it, which is how a token at the cap is minted",
				now:  testExpiry.Add(-streaming.MaxLifetime),
				want: nil,
			},
			{
				name: "a second further back, which no lifetime this server issues reaches",
				now:  testExpiry.Add(-streaming.MaxLifetime - time.Second),
				want: streaming.ErrTokenExpired,
			},
			{
				name: "long before it, because a clock stepped backwards must not revive a token",
				now:  testExpiry.Add(-30 * 24 * time.Hour),
				want: streaming.ErrTokenExpired,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Verify's error against a pinned clock, and
				// Claims.ItemID when it accepts.
				t.Parallel()

				got, err := newSigner(t, testSigningKey, func() time.Time { return tc.now }).Verify(token)
				if !errors.Is(err, tc.want) {
					t.Fatalf("Verify() = %v, want %v", err, tc.want)
				}
				if tc.want == nil && got.ItemID != "mv_dfx3hg2qk7" {
					t.Errorf("Claims.ItemID = %q, want the identifier that was signed", got.ItemID)
				}
			})
		}
	})

	t.Run("a field carrying a delimiter round-trips unchanged", func(t *testing.T) {
		// Attributes checked: Claims.ItemID and Claims.Holder for values
		// containing '.', '|' and NUL.
		t.Parallel()

		// This is the length-prefix test. Under any delimiter-joined encoding one
		// of these values would be re-read as a shorter field plus a neighbour of
		// the sender's choosing — '.' is the token's own section separator, '|' is
		// what a hand-rolled payload would reach for, and NUL is what a C-string
		// boundary would end at. The length prefix removes the class rather than
		// guarding against it, and this fails loudly if that ever changes.
		claims := streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_a.b|c\x00d.movie",
			Holder:    "wohn.zimmer|fernseher\x00",
			ExpiresAt: testExpiry,
		}

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		token, err := signer.Sign(claims)
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		got, err := signer.Verify(token)
		if err != nil {
			t.Fatalf("Verify() = %v, want the claims back", err)
		}
		if got.ItemID != claims.ItemID {
			t.Errorf("Claims.ItemID = %q, want %q", got.ItemID, claims.ItemID)
		}
		if got.Holder != claims.Holder {
			t.Errorf("Claims.Holder = %q, want %q", got.Holder, claims.Holder)
		}
	})

	t.Run("a payload with trailing bytes is refused", func(t *testing.T) {
		// Attributes checked: that Verify returns ErrTokenMalformed for a payload
		// carrying one byte more than it needs.
		t.Parallel()

		// Built by decoding a real token's payload, appending a byte and re-signing
		// with the same key, so the MAC is valid and the canonical-form check is
		// the only thing left that can catch it. Without it a set of claims would
		// have more than one encoding, and anything that ever counted or cached
		// tokens by value would quietly disagree with itself.
		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		valid, err := signer.Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		payload, err := base64.RawURLEncoding.DecodeString(sections(t, valid)[1])
		if err != nil {
			t.Fatalf("decoding the payload of a minted token: %v", err)
		}
		padded := base64.RawURLEncoding.EncodeToString(append(payload, 0))

		if _, err := signer.Verify(signRaw(derivedKey(t, testSigningKey), wireVersion, padded)); !errors.Is(err, streaming.ErrTokenMalformed) {
			t.Errorf("Verify() = %v, want ErrTokenMalformed — a correctly signed payload with a "+
				"trailing byte is a second encoding of one set of claims", err)
		}
	})

	t.Run("a token longer than the contract's cap is refused", func(t *testing.T) {
		// Attributes checked: Verify's error for the first token over
		// MaxTokenLength, and that the longest token at or under it still verifies.
		t.Parallel()

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })

		// Grown a byte at a time rather than guessed at, because base64 does not
		// produce every length: what matters is the pair either side of the cap,
		// whatever identifier lengths happen to land there.
		var longest, first string
		for n := 1; n <= 4000 && first == ""; n++ {
			token, err := signer.Sign(streaming.Claims{
				ItemType:  library.ItemMovie,
				ItemID:    "mv_" + strings.Repeat("a", n),
				Holder:    streaming.UnpairedHolder,
				ExpiresAt: testExpiry,
			})
			if err != nil {
				t.Fatalf("Sign() = %v, want a token", err)
			}
			if len(token) <= streaming.MaxTokenLength {
				longest = token
				continue
			}
			first = token
		}
		if longest == "" || first == "" {
			t.Fatalf("no pair of tokens straddling the %d-byte cap was built", streaming.MaxTokenLength)
		}

		if _, err := signer.Verify(longest); err != nil {
			t.Errorf("Verify() = %v for a token of %d bytes, want it accepted at or under the "+
				"%d-byte cap", err, len(longest), streaming.MaxTokenLength)
		}
		if _, err := signer.Verify(first); !errors.Is(err, streaming.ErrTokenMalformed) {
			t.Errorf("Verify() = %v for a token of %d bytes, want ErrTokenMalformed", err, len(first))
		}
	})

	t.Run("a signer over an empty key is refused", func(t *testing.T) {
		t.Parallel()

		// An HMAC over an empty key is a perfectly valid HMAC. A signer built over
		// one would mint and accept tokens anyone who knows this format could mint
		// too, which is a failure that looks exactly like success from the outside.
		tests := []struct {
			name string
			key  []byte
		}{
			{name: "a nil key, which is an unset configuration value", key: nil},
			{name: "an empty key, which is an environment variable set to nothing", key: []byte{}},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that NewSigner returns ErrUnsigned and no
				// signer.
				t.Parallel()

				signer, err := streaming.NewSigner(tc.key, nil)
				if !errors.Is(err, streaming.ErrUnsigned) {
					t.Errorf("NewSigner() = %v, want ErrUnsigned", err)
				}
				if signer != nil {
					t.Error("NewSigner() returned a signer alongside the error")
				}
			})
		}
	})

	t.Run("a Signer that NewSigner did not build refuses to sign or verify", func(t *testing.T) {
		t.Parallel()

		// Signer is exported, so &streaming.Signer{} compiles anywhere. Its key is
		// empty, and an HMAC over an empty key is the very MAC NewSigner refuses
		// to sign with above — so the zero value has to refuse on its own, not
		// only by never being handed out.
		claims := streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		}

		t.Run("Sign", func(t *testing.T) {
			// Attributes checked: that Sign returns ErrUnsigned and no token.
			t.Parallel()

			token, err := (&streaming.Signer{}).Sign(claims)
			if !errors.Is(err, streaming.ErrUnsigned) {
				t.Errorf("Sign() on a zero Signer = %v, want ErrUnsigned", err)
			}
			if token != "" {
				t.Error("Sign() on a zero Signer returned a token")
			}
		})

		tests := []struct {
			name  string
			token string
		}{
			{
				name:  "a token signed over an empty key, which is what the zero value would mint",
				token: rawToken(nil, claims),
			},
			{
				// A refusal placed after the MAC check would report ErrTokenSignature
				// here, so this case is what pins the zero-value check ahead of it.
				name:  "a token minted by a working signer",
				token: rawToken(derivedKey(t, testSigningKey), claims),
			},
			{
				// Over the cap, so the refusal has to come ahead of the length
				// check as well, or this case reports ErrTokenMalformed.
				name:  "a token longer than the contract's cap",
				token: strings.Repeat("A", streaming.MaxTokenLength+1),
			},
		}

		for _, tc := range tests {
			t.Run("Verify "+tc.name, func(t *testing.T) {
				// Attributes checked: that Verify returns ErrUnsigned and no
				// claims, and that it returns at all rather than panicking on
				// the zero value's missing clock.
				t.Parallel()

				var (
					got streaming.Claims
					err error
				)
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Fatalf("Verify() on a zero Signer panicked: %v", r)
						}
					}()
					got, err = (&streaming.Signer{}).Verify(tc.token)
				}()
				if !errors.Is(err, streaming.ErrUnsigned) {
					t.Errorf("Verify() on a zero Signer = %v, want ErrUnsigned", err)
				}
				if got != (streaming.Claims{}) {
					t.Errorf("Verify() on a zero Signer returned claims %+v", got)
				}
			})
		}

		t.Run("a nil Signer", func(t *testing.T) {
			// Attributes checked: that Sign and Verify on a nil *Signer both
			// return ErrUnsigned rather than panicking on the field read.
			t.Parallel()

			var signer *streaming.Signer
			if _, err := signer.Sign(claims); !errors.Is(err, streaming.ErrUnsigned) {
				t.Errorf("Sign() on a nil Signer = %v, want ErrUnsigned", err)
			}
			if _, err := signer.Verify(rawToken(nil, claims)); !errors.Is(err, streaming.ErrUnsigned) {
				t.Errorf("Verify() on a nil Signer = %v, want ErrUnsigned", err)
			}
		})
	})

	t.Run("a key below the minimum is refused, and the minimum itself is not", func(t *testing.T) {
		t.Parallel()

		// One step weaker than the empty key above, and refused for the same
		// reason: a key short enough to enumerate offline against a single
		// observed URL mints signatures an attacker can reproduce, which is a
		// failure that also looks exactly like success from the outside. Both
		// rows either side of the floor are here because a threshold nobody
		// tests in both directions is a threshold that can move by one without
		// anything noticing.
		tests := []struct {
			name string
			key  []byte
			// want is the sentinel NewSigner has to return, or nil when the key
			// is long enough to sign with.
			want error
			// diverges marks a row whose key must have fewer runes than bytes,
			// so that the row keeps telling a byte-counted floor from a
			// rune-counted one. The subtest fails outright if such a key ever
			// stops diverging, rather than letting the row quietly turn into a
			// copy of the plain-ASCII one.
			diverges bool
		}{
			{
				name: "a single byte, which is the shortest key that is not absent",
				key:  []byte("k"),
				want: streaming.ErrKeyTooShort,
			},
			{
				name: "one byte under the minimum, which is the nearest refusal",
				key:  []byte(strings.Repeat("k", streaming.MinSigningKeyBytes-1)),
				want: streaming.ErrKeyTooShort,
			},
			{
				name: "exactly the minimum, which is the nearest acceptance",
				key:  []byte(strings.Repeat("k", streaming.MinSigningKeyBytes)),
				want: nil,
			},
			{
				// A key's rune count is never more than its byte count, so the
				// only key the two measures disagree on is one whose bytes clear
				// the floor and whose runes do not. A rune-counted check would
				// refuse this key; the floor is an entropy bound on the HMAC
				// input, which is bytes, so it has to be accepted. "é" is two
				// bytes in UTF-8: half the minimum of them is the minimum in
				// bytes and half of it in runes.
				name:     "exactly the minimum in bytes but half of it in runes, which is measured in bytes",
				key:      []byte(strings.Repeat("é", streaming.MinSigningKeyBytes/2)),
				want:     nil,
				diverges: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: which sentinel NewSigner returns, that a
				// refusal is not ErrUnsigned, that its message carries both
				// lengths, and that an accepted key round-trips a token.
				t.Parallel()

				if tc.diverges && len(tc.key) == utf8.RuneCount(tc.key) {
					t.Fatalf("key of %d bytes has %d runes, want fewer runes than bytes: the row "+
						"no longer tells a byte-counted floor from a rune-counted one",
						len(tc.key), utf8.RuneCount(tc.key))
				}

				signer, err := streaming.NewSigner(tc.key, func() time.Time {
					return testExpiry.Add(-time.Hour)
				})
				if !errors.Is(err, tc.want) {
					t.Fatalf("NewSigner() over a key of %d bytes = %v, want %v", len(tc.key), err, tc.want)
				}

				if tc.want != nil {
					if signer != nil {
						t.Error("NewSigner() returned a signer alongside the error")
					}
					// A present key that is too short is not an absent one. The
					// two are separate sentinels so that a caller — and the
					// startup warning an operator reads — can say which of the
					// two conditions it is looking at.
					if errors.Is(err, streaming.ErrUnsigned) {
						t.Errorf("NewSigner() = %v, want an error that is not ErrUnsigned: the key is "+
							"present, only too short", err)
					}
					// Both numbers, so an operator reading the failure learns
					// what they configured and what it has to reach.
					for _, want := range []string{
						strconv.Itoa(len(tc.key)),
						strconv.Itoa(streaming.MinSigningKeyBytes),
					} {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("NewSigner() = %v, want the message to carry %q", err, want)
						}
					}
					return
				}

				// The other half of the threshold: a key at the floor is not
				// merely accepted, it signs.
				claims := streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				}
				token, err := signer.Sign(claims)
				if err != nil {
					t.Fatalf("Sign() = %v, want a token", err)
				}
				got, err := signer.Verify(token)
				if err != nil {
					t.Fatalf("Verify() = %v, want the claims back", err)
				}
				if got.ItemID != claims.ItemID {
					t.Errorf("Claims.ItemID = %q, want %q", got.ItemID, claims.ItemID)
				}
			})
		}
	})

	t.Run("the HMAC key is derived from the configured text", func(t *testing.T) {
		// Attributes checked: that Verify returns ErrTokenSignature for a token
		// signed with the configured text used directly as the key, and that the
		// same payload signed with the independently derived key verifies.
		t.Parallel()

		// This is the only scenario in the package that fails if the derivation
		// is removed. Everything else signs through Signer on both sides, so it
		// would go on passing over the configured text as the key; the two
		// tokens below differ in nothing but which key signed them, so exactly
		// one of them can verify and which one is the whole assertion.
		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		payload := base64.RawURLEncoding.EncodeToString(encodePayload(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		}))

		configured := signRaw([]byte(testSigningKey), wireVersion, payload)
		if _, err := signer.Verify(configured); !errors.Is(err, streaming.ErrTokenSignature) {
			t.Errorf("Verify() = %v for a token signed with the configured text as the key, want "+
				"ErrTokenSignature — the configured text is not the signing key", err)
		}

		derived := signRaw(derivedKey(t, testSigningKey), wireVersion, payload)
		got, err := signer.Verify(derived)
		if err != nil {
			t.Fatalf("Verify() = %v for a token signed with the derived key, want the claims back: "+
				"the derivation this test states and the one the package performs have parted "+
				"company", err)
		}
		if got.ItemID != "mv_dfx3hg2qk7" {
			t.Errorf("Claims.ItemID = %q, want the identifier that was signed", got.ItemID)
		}
	})

	t.Run("a token survives a URL path segment unescaped", func(t *testing.T) {
		// Attributes checked: the token against ^[A-Za-z0-9._-]+$, and that
		// url.Parse leaves Path and EscapedPath equal to the path it was given.
		t.Parallel()

		// The claims carry the characters that would need escaping if they reached
		// the URL as themselves, so this says something about the encoding rather
		// than about the identifiers that happened to be signed.
		token, err := newSigner(t, testSigningKey, nil).Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_a/b+c=d?e#f g",
			Holder:    "wohn zimmer/fernseher",
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		if safe := regexp.MustCompile(`^[A-Za-z0-9._-]+$`); !safe.MatchString(token) {
			t.Errorf("the token %q contains a character that has to be escaped in a URL path "+
				"segment; base64url without padding exists so that it does not", token)
		}

		// r.PathValue hands the handler the decoded segment, so a token that had to
		// be escaped would arrive as something other than what was minted.
		path := "/stream/" + token
		u, err := url.Parse("http://media.local" + path)
		if err != nil {
			t.Fatalf("parsing a stream URL: %v", err)
		}
		if u.Path != path {
			t.Errorf("url.Parse().Path = %q, want %q", u.Path, path)
		}
		if u.EscapedPath() != path {
			t.Errorf("url.Parse().EscapedPath() = %q, want %q — the token needed escaping",
				u.EscapedPath(), path)
		}
	})

	t.Run("Sign refuses claims it cannot mint", func(t *testing.T) {
		t.Parallel()

		// Both are programming errors rather than caller input, and both would
		// otherwise mint a token that Verify then refuses on the way back in — a
		// URL that fails at play time instead of at issue time.
		tests := []struct {
			name   string
			claims streaming.Claims
		}{
			{
				name: "no item type at all",
				claims: streaming.Claims{
					ItemID: "mv_dfx3hg2qk7", Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
			},
			{
				name: "a kind of title that cannot be played",
				claims: streaming.Claims{
					ItemType: library.ItemType("series"), ItemID: "sr_dfx3hg2qk7",
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
			},
			{
				name: "a playable kind in the wrong case",
				claims: streaming.Claims{
					ItemType: library.ItemType("Movie"), ItemID: "mv_dfx3hg2qk7",
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
			},
			{
				name: "no item id",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
			},
		}

		signer := newSigner(t, testSigningKey, nil)
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Sign returns ErrTokenMalformed and an
				// empty token.
				t.Parallel()

				token, err := signer.Sign(tc.claims)
				if !errors.Is(err, streaming.ErrTokenMalformed) {
					t.Errorf("Sign() = %v, want ErrTokenMalformed", err)
				}
				if token != "" {
					t.Errorf("Sign() = %q alongside the error, want no token", token)
				}
			})
		}
	})

	t.Run("the derived key is independent of the caller's buffer", func(t *testing.T) {
		// Attributes checked: that a token still verifies after the caller zeroed
		// the slice it passed, and that a signer over the zeroed slice refuses it.
		t.Parallel()

		// The configured text arrives as a slice the caller owns, and the key the
		// signer holds is derived from it. What this proves is that the derived
		// key is a value of its own rather than a view onto that buffer: a signer
		// still reading the caller's slice would change what it verifies the
		// moment anything reused or wiped it, and the symptom would be a run of
		// unexplained 403s rather than anything that names a cause.
		//
		// Zeroing leaves the slice at its original length, so it still clears
		// MinSigningKeyBytes and the second signer below is one NewSigner will
		// build — over a different key, which is the point.
		key := []byte(testSigningKey)
		signer := newSigner(t, string(key), func() time.Time { return testExpiry.Add(-time.Hour) })

		token, err := signer.Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Holder:    streaming.UnpairedHolder,
			ExpiresAt: testExpiry,
		})
		if err != nil {
			t.Fatalf("Sign() = %v, want a token", err)
		}

		clear(key)
		if _, err := signer.Verify(token); err != nil {
			t.Errorf("Verify() = %v after the caller zeroed its own key slice, want the token "+
				"still accepted", err)
		}

		// The other half: the zeroing did happen, so this is not a test that passes
		// because nothing changed.
		zeroed, err := streaming.NewSigner(key, func() time.Time { return testExpiry.Add(-time.Hour) })
		if err != nil {
			t.Fatalf("NewSigner() over the zeroed slice = %v, want a signer", err)
		}
		if _, err := zeroed.Verify(token); !errors.Is(err, streaming.ErrTokenSignature) {
			t.Errorf("Verify() = %v against a signer over the zeroed slice, want ErrTokenSignature",
				err)
		}
	})

	t.Run("surrounding whitespace is trimmed before the key is measured", func(t *testing.T) {
		t.Parallel()

		// The configured value reaches this package through a YAML file, an
		// environment variable or somebody's clipboard, and every one of those
		// carries a trailing newline sooner or later. Two things follow, and both
		// are rows below: a newline must not be the byte that lifts a short key
		// over the floor, and a run of spaces must not count as a key at all.
		// Trimming before the measurement is what makes the length in the refusal
		// the same length an operator can count.
		tests := []struct {
			name string
			key  string
			// want is the sentinel NewSigner has to return, or nil when the key
			// survives the trim long enough to sign with.
			want error
			// notWant is the sentinel it must not be, so that a row proves which
			// of the two checks refused the key rather than only that one did.
			notWant error
		}{
			{
				name:    "a key one byte short with a trailing newline, which measures the minimum raw",
				key:     strings.Repeat("k", streaming.MinSigningKeyBytes-1) + "\n",
				want:    streaming.ErrKeyTooShort,
				notWant: streaming.ErrUnsigned,
			},
			{
				name:    "a key of nothing but spaces, which is a setting nobody filled in",
				key:     strings.Repeat(" ", streaming.MinSigningKeyBytes),
				want:    streaming.ErrUnsigned,
				notWant: streaming.ErrKeyTooShort,
			},
			{
				name: "exactly the minimum wrapped in whitespace at both ends",
				key:  " \n" + strings.Repeat("k", streaming.MinSigningKeyBytes) + " \n",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: which sentinel NewSigner returns, that it is
				// not the other one, that no signer came back with it, and — for the
				// key that is accepted — that a token minted over the padded form
				// verifies against the trimmed form and the other way round.
				t.Parallel()

				clock := func() time.Time { return testExpiry.Add(-time.Hour) }
				padded, err := streaming.NewSigner([]byte(tc.key), clock)
				if !errors.Is(err, tc.want) {
					t.Fatalf("NewSigner() over a key of %d raw bytes = %v, want %v",
						len(tc.key), err, tc.want)
				}

				if tc.want != nil {
					if padded != nil {
						t.Error("NewSigner() returned a signer alongside the error")
					}
					if errors.Is(err, tc.notWant) {
						t.Errorf("NewSigner() = %v, want an error that is not %v — the two conditions "+
							"send an operator to different settings", err, tc.notWant)
					}
					return
				}

				// The two signers are the same key or they are not, and nothing
				// short of a token crossing between them says which. Both
				// directions, because a Signer that trimmed on the way in but not
				// on the way out would pass one of them.
				trimmed := newSigner(t, strings.TrimSpace(tc.key), clock)
				claims := streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Holder:    streaming.UnpairedHolder,
					ExpiresAt: testExpiry,
				}

				crossings := []struct {
					name         string
					mint, verify *streaming.Signer
				}{
					{name: "minted padded, verified trimmed", mint: padded, verify: trimmed},
					{name: "minted trimmed, verified padded", mint: trimmed, verify: padded},
				}
				for _, crossing := range crossings {
					token, err := crossing.mint.Sign(claims)
					if err != nil {
						t.Fatalf("Sign() = %v, want a token", err)
					}
					got, err := crossing.verify.Verify(token)
					if err != nil {
						t.Errorf("Verify() = %v for a token %s, want the claims back: the padded key "+
							"and the trimmed one are meant to be one key", err, crossing.name)
						continue
					}
					if got.ItemID != claims.ItemID {
						t.Errorf("Claims.ItemID = %q for a token %s, want %q",
							got.ItemID, crossing.name, claims.ItemID)
					}
				}
			})
		}
	})

	t.Run("a payload that runs out mid-field is refused rather than read past", func(t *testing.T) {
		t.Parallel()

		// Every payload below is correctly signed with this server's own derived
		// key, which is what makes the parser the only thing left that can refuse
		// them. That is not a hypothetical shape: a payload is only parsed after the
		// MAC has verified, so the reader is never looking at anything an outsider
		// composed — but a key holder is, and this server signs whatever encodeClaims
		// produced. A length prefix that overruns its own payload must come back as
		// a refusal rather than as a slice out of range, which would be a panic in
		// the goroutine serving a request.
		//
		// field renders one length-prefixed field the way the wire format defines
		// it, written out here rather than borrowed for the reason encodePayload is.
		field := func(s string) []byte {
			return append(binary.AppendUvarint(nil, uint64(len(s))), s...)
		}
		concat := func(parts ...[]byte) []byte {
			var b []byte
			for _, part := range parts {
				b = append(b, part...)
			}
			return b
		}

		tests := []struct {
			name    string
			payload []byte
		}{
			{
				name:    "an empty payload, which has not even a first length",
				payload: nil,
			},
			{
				name:    "an item type and nothing after it",
				payload: field("movie"),
			},
			{
				name:    "an item id with no device after it",
				payload: concat(field("movie"), field("mv_dfx3hg2qk7")),
			},
			{
				name:    "three fields and no expiry",
				payload: concat(field("movie"), field("mv_dfx3hg2qk7"), field(streaming.UnpairedHolder)),
			},
			{
				// The length says nine bytes follow and five do. Read without the
				// check, this is a slice past the end of the payload.
				name:    "a field claiming to be longer than the payload carrying it",
				payload: append(binary.AppendUvarint(nil, 9), "movie"...),
			},
		}

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		key := derivedKey(t, testSigningKey)

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Verify returns ErrTokenMalformed, and that
				// no claims came back with it.
				t.Parallel()

				token := signRaw(key, wireVersion, base64.RawURLEncoding.EncodeToString(tc.payload))
				claims, err := signer.Verify(token)
				if !errors.Is(err, streaming.ErrTokenMalformed) {
					t.Fatalf("Verify() = %v, want ErrTokenMalformed", err)
				}
				if claims != (streaming.Claims{}) {
					t.Errorf("Verify() returned %+v alongside the error", claims)
				}
			})
		}
	})

	t.Run("a payload spelling one of its varints the long way is refused", func(t *testing.T) {
		t.Parallel()

		// The regression for issue #72, at the layer a token actually arrives
		// at. Every payload below is correctly signed with this server's own
		// derived key and decodes — under a plain binary.Uvarint — to claims
		// identical to the canonical payload beside it, differing only in how
		// many bytes one of its varints takes to say the same number. Before
		// the minimality check they verified, which meant a set of claims had
		// as many spellings as it had varints to pad: a key holder could mint
		// two byte-distinct tokens asserting exactly the same thing. Nothing
		// in this package counts tokens by value today, so nothing here would
		// have noticed — a replay cache, a revocation list or a per-token
		// limiter would have, by under-counting.
		//
		// field renders one length-prefixed field the way the wire format
		// defines it, written out here rather than borrowed for the reason
		// encodePayload is.
		field := func(s string) []byte {
			return append(binary.AppendUvarint(nil, uint64(len(s))), s...)
		}
		concat := func(parts ...[]byte) []byte {
			var b []byte
			for _, part := range parts {
				b = append(b, part...)
			}
			return b
		}

		const itemID = "mv_dfx3hg2qk7"
		expiry := uint64(testExpiry.Unix())
		expiryBytes := binary.AppendUvarint(nil, expiry)

		tests := []struct {
			name string
			// claims is what both spellings assert. The canonical encoding of
			// it is built in the loop and has to verify, which is what makes
			// the padded payload beside it a second spelling of these claims
			// rather than merely a payload that fails to parse.
			claims streaming.Claims
			// payload is the same claims with one varint padded.
			payload []byte
			// varint is that padded varint on its own, and value the number it
			// spells, so a row can prove the padding is an encoding the
			// standard decoder accepts rather than a corruption.
			varint []byte
			value  uint64
		}{
			{
				name: "the item type's length padded to two bytes",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
				payload: concat(padUvarint(5, 2), []byte("movie"),
					field(itemID), field(streaming.UnpairedHolder), expiryBytes),
				varint: padUvarint(5, 2),
				value:  5,
			},
			{
				name: "the item id's length padded to two bytes",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
				payload: concat(field("movie"), padUvarint(uint64(len(itemID)), 2), []byte(itemID),
					field(streaming.UnpairedHolder), expiryBytes),
				varint: padUvarint(uint64(len(itemID)), 2),
				value:  uint64(len(itemID)),
			},
			{
				name: "the device's length padded to three bytes",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
				payload: concat(field("movie"), field(itemID),
					padUvarint(uint64(len(streaming.UnpairedHolder)), 3),
					[]byte(streaming.UnpairedHolder), expiryBytes),
				varint: padUvarint(uint64(len(streaming.UnpairedHolder)), 3),
				value:  uint64(len(streaming.UnpairedHolder)),
			},
			{
				// The issue's own example, in situ: an empty device is a
				// length of zero, and 0x80 0x00 is the two-byte spelling of
				// it. Scenario 1 already proves the empty device is a value
				// the payload can carry, so this row is padding and nothing
				// else.
				name: "an empty device's zero length padded to two bytes",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: "", ExpiresAt: testExpiry,
				},
				payload: concat(field("movie"), field(itemID), padUvarint(0, 2), expiryBytes),
				varint:  padUvarint(0, 2),
				value:   0,
			},
			{
				// The expiry is the one varint carrying no length prefix, so
				// it is read by decodeClaims directly rather than through
				// readField — a separate call site, and one a fix applied to
				// only the field reader would have missed.
				name: "the expiry padded by one byte",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
				payload: concat(field("movie"), field(itemID), field(streaming.UnpairedHolder),
					padUvarint(expiry, len(expiryBytes)+1)),
				varint: padUvarint(expiry, len(expiryBytes)+1),
				value:  expiry,
			},
			{
				name: "the expiry padded to ten bytes, the longest a varint may be",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, ItemID: itemID,
					Holder: streaming.UnpairedHolder, ExpiresAt: testExpiry,
				},
				payload: concat(field("movie"), field(itemID), field(streaming.UnpairedHolder),
					padUvarint(expiry, 10)),
				varint: padUvarint(expiry, 10),
				value:  expiry,
			},
		}

		signer := newSigner(t, testSigningKey, func() time.Time { return testExpiry.Add(-time.Hour) })
		key := derivedKey(t, testSigningKey)
		encode := base64.RawURLEncoding.EncodeToString

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the claims Verify returns for the
				// canonical payload, the two payloads against each other, what
				// binary.Uvarint reads out of the padded varint, and the
				// sentinel and claims Verify returns for the padded payload.
				t.Parallel()

				// The canonical spelling first. Without it a row could pass
				// because the payload it built was malformed in some way that
				// has nothing to do with the padding.
				canonical := encodePayload(tc.claims)
				got, err := signer.Verify(signRaw(key, wireVersion, encode(canonical)))
				if err != nil {
					t.Fatalf("Verify() = %v for the canonical spelling of these claims, want them back",
						err)
				}
				if got.ItemType != tc.claims.ItemType || got.ItemID != tc.claims.ItemID ||
					got.Holder != tc.claims.Holder || !got.ExpiresAt.Equal(tc.claims.ExpiresAt) {
					t.Fatalf("Verify() = %+v for the canonical spelling, want %+v", got, tc.claims)
				}

				// The padding is a longer way of writing the same number, not
				// a corruption: this is what the pre-fix decoder read out of
				// it, and it is why the two payloads carry identical claims.
				if v, n := binary.Uvarint(tc.varint); v != tc.value || n != len(tc.varint) {
					t.Fatalf("binary.Uvarint(%x) = (%d, %d), want (%d, %d) — the padded varint is "+
						"meant to be a second spelling the standard decoder accepts",
						tc.varint, v, n, tc.value, len(tc.varint))
				}
				if string(tc.payload) == string(canonical) {
					t.Fatal("the padded payload is byte-identical to the canonical one, so this row " +
						"pads nothing")
				}

				padded, err := signer.Verify(signRaw(key, wireVersion, encode(tc.payload)))
				if !errors.Is(err, streaming.ErrTokenMalformed) {
					t.Errorf("Verify() = %v for a correctly signed payload spelling one varint in "+
						"%d bytes instead of %d, want ErrTokenMalformed — one set of claims must "+
						"have one encoding", err, len(tc.payload), len(canonical))
				}
				if padded != (streaming.Claims{}) {
					t.Errorf("Verify() returned %+v alongside the error", padded)
				}
			})
		}
	})
}
