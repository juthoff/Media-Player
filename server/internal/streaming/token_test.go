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
// This file also holds what the other two external test files borrow from it:
// testSigningKey, the wire-format helpers, and newSigner. streamer_test.go uses
// rawToken to forge the one token NewSigner refuses to mint — the one signed
// over an empty key.
//
// Scenarios:
//  1. a minted token round-trips every claim — checks: Claims.ItemType,
//     Claims.ItemID, Claims.Device and Claims.ExpiresAt as Verify returns them
//  2. a token minted with another key does not verify — checks: that the error
//     is ErrTokenSignature rather than ErrTokenMalformed, and that no claims
//     came back with it
//  3. a token that is not this server's shape is refused, and by the check that
//     ought to refuse it — checks, per tampered token: which of
//     ErrTokenMalformed and ErrTokenSignature Verify returns. Includes a MAC
//     one byte short, which is the assertion that pins the comparison as being
//     over the full, untruncated MAC
//  4. expiry is decided by this server's clock — checks: Verify's error one
//     second before the expiry, at the expiry second itself, and one second
//     after; and that Sign mints an already-expired token without complaint
//  5. a field carrying a delimiter round-trips unchanged — checks:
//     Claims.ItemID and Claims.Device for values containing '.', '|' and NUL
//  6. a payload with trailing bytes is refused even when the MAC is good —
//     checks: that the error is ErrTokenMalformed
//  7. a token longer than the contract's cap is refused — checks: the error for
//     the first token over MaxTokenLength, and that the longest token at or
//     under it still verifies
//  8. a signer over an empty key is refused — checks: that NewSigner returns
//     ErrUnsigned and no signer, for a nil and for an empty key
//  9. a token survives a URL path segment unescaped — checks: the token against
//     ^[A-Za-z0-9._-]+$, and that url.Parse leaves Path and EscapedPath equal
//     to the path it was given
//  10. Sign refuses claims it cannot mint — checks: the error and the empty
//     token for an invalid item type and for an empty item id
//  11. the signing key is a private copy — checks: that a token still verifies
//     after the caller zeroed the slice it passed, and that a signer built over
//     the zeroed slice refuses that same token
//
// Out of scope:
//   - The device field as authorisation. Nothing branches on it: the stream
//     endpoint carries no device credential to check it against, so it is
//     asserted as a value that round-trips and nothing more.
//   - The one-hour lifetime cap, which is applied in New where a lifetime is
//     chosen rather than in Verify. streamer_test.go covers it.
//   - How a refusal becomes a status. Serve collapses all three sentinels into
//     ErrTokenRejected, and internal/api renders that; both are asserted where
//     they happen.
package streaming_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// testSigningKey is what every scenario in this package signs with. A fixed
// value, because a token minted here is only ever verified here.
const testSigningKey = "a-stream-signing-key-of-a-reasonable-length"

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
	for _, field := range []string{string(c.ItemType), c.ItemID, c.Device} {
		b = binary.AppendUvarint(b, uint64(len(field)))
		b = append(b, field...)
	}
	return binary.AppendUvarint(b, uint64(c.ExpiresAt.Unix()))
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
// build, and streamer_test.go's fail-closed check, which needs the token an
// outsider would mint over an empty key — the one signature NewSigner will not
// produce.
func rawToken(key []byte, c streaming.Claims) string {
	return signRaw(key, wireVersion, base64.RawURLEncoding.EncodeToString(encodePayload(c)))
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
					Device:    streaming.UnpairedDevice,
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "an episode, which is the other playable kind",
				claims: streaming.Claims{
					ItemType:  library.ItemEpisode,
					ItemID:    "ep_7z9q2mv4xa",
					Device:    streaming.UnpairedDevice,
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "a named device, which pairing will supply later",
				claims: streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Device:    "wohnzimmer-fernseher",
					ExpiresAt: testExpiry,
				},
			},
			{
				name: "an empty device, which is a value the payload can carry",
				claims: streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "mv_dfx3hg2qk7",
					Device:    "",
					ExpiresAt: testExpiry,
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Claims.ItemType, Claims.ItemID, Claims.Device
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
				if got.Device != tc.claims.Device {
					t.Errorf("Claims.Device = %q, want %q", got.Device, tc.claims.Device)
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
			Device:    streaming.UnpairedDevice,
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
			Device:    streaming.UnpairedDevice,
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
		key := []byte(testSigningKey)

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
					Device:    streaming.UnpairedDevice,
					ExpiresAt: testExpiry,
				}),
				want: streaming.ErrTokenMalformed,
			},
			{
				name: "a correctly signed token naming no item",
				token: rawToken(key, streaming.Claims{
					ItemType:  library.ItemMovie,
					ItemID:    "",
					Device:    streaming.UnpairedDevice,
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
			Device:    streaming.UnpairedDevice,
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
				name: "long before it, because a clock that went backwards is not a forgery",
				now:  testExpiry.Add(-30 * 24 * time.Hour),
				want: nil,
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
		// Attributes checked: Claims.ItemID and Claims.Device for values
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
			Device:    "wohn.zimmer|fernseher\x00",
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
		if got.Device != claims.Device {
			t.Errorf("Claims.Device = %q, want %q", got.Device, claims.Device)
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
			Device:    streaming.UnpairedDevice,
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

		if _, err := signer.Verify(signRaw([]byte(testSigningKey), wireVersion, padded)); !errors.Is(err, streaming.ErrTokenMalformed) {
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
				Device:    streaming.UnpairedDevice,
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
			Device:    "wohn zimmer/fernseher",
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
					ItemID: "mv_dfx3hg2qk7", Device: streaming.UnpairedDevice, ExpiresAt: testExpiry,
				},
			},
			{
				name: "a kind of title that cannot be played",
				claims: streaming.Claims{
					ItemType: library.ItemType("series"), ItemID: "sr_dfx3hg2qk7",
					Device: streaming.UnpairedDevice, ExpiresAt: testExpiry,
				},
			},
			{
				name: "a playable kind in the wrong case",
				claims: streaming.Claims{
					ItemType: library.ItemType("Movie"), ItemID: "mv_dfx3hg2qk7",
					Device: streaming.UnpairedDevice, ExpiresAt: testExpiry,
				},
			},
			{
				name: "no item id",
				claims: streaming.Claims{
					ItemType: library.ItemMovie, Device: streaming.UnpairedDevice, ExpiresAt: testExpiry,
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

	t.Run("the signing key is a private copy", func(t *testing.T) {
		// Attributes checked: that a token still verifies after the caller zeroed
		// the slice it passed, and that a signer over the zeroed slice refuses it.
		t.Parallel()

		// The key arrives from configuration as a slice the caller owns. A signer
		// that kept the caller's slice would change what it verifies the moment
		// anything reused or wiped that buffer, and the symptom would be a run of
		// unexplained 403s rather than anything that names a cause.
		key := []byte(testSigningKey)
		signer := newSigner(t, string(key), func() time.Time { return testExpiry.Add(-time.Hour) })

		token, err := signer.Sign(streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    "mv_dfx3hg2qk7",
			Device:    streaming.UnpairedDevice,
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
}
