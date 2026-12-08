// Tests for the four pure functions every credential in this package is built
// out of: the two code generators, the normaliser an approver's typing goes
// through, and the hash and comparison the index and the admin token are matched
// with.
//
// Package auth rather than package auth_test, and deliberately so. None of these
// is exported, and none of them can be: newUserCode, formatUserCode,
// normalizeUserCode, newSecret, hash and equal are the pieces the exported flow
// is assembled from, and exporting one so a test could reach it would widen the
// surface that handles a credential in order to look at it. Everything reachable
// from outside is asserted from outside in service_test.go, which says so.
//
// What is being pinned here is mostly arithmetic that has no other witness. An
// alphabet of thirty-one characters still produces a code that looks right, and
// a normaliser that folded O onto 0 would still let every honest approval
// through; both would quietly cost the user code the entropy the contract bounds
// it by. The assertions are therefore on the numbers rather than on examples.
//
// Scenarios:
//  1. the user-code alphabet is exactly the 32 unambiguous characters — checks:
//     len(userCodeAlphabet), that it holds no duplicate, that it excludes I, L,
//     O and U, and that every character of it is legal in the contract's
//     userCode pattern
//  2. a generated user code is eight characters from that alphabet — checks:
//     the length of newUserCode's result, that every character is in
//     userCodeAlphabet, and that a thousand codes are not all the same value
//  3. a formatted code is what the contract will accept back — checks: the
//     hyphen positions formatUserCode produces, its result against
//     ^[A-Za-z0-9 -]{8,32}$, and formatting of a code shorter than one group
//  4. normalising a formatted code returns the code that was formatted —
//     checks: normalizeUserCode(formatUserCode(c)) against c, over generated
//     codes and over the two spacings a person actually types
//  5. normalisation strips spaces and hyphens and nothing else — checks, per
//     case: the returned string, including the underscore and full stop that
//     survive and therefore cannot match a stored code
//  6. a secret carries the entropy the contract asks of it — checks: the length
//     of newSecret's result, its characters against ^[A-Za-z0-9_-]{22,256}$,
//     and that a thousand of them are distinct
//  7. a hash is stable, distinct and never the credential — checks: two hashes
//     of one input, the hashes of two inputs, the length and hex-decodability
//     of the digest, and that the digest differs from the input
//  8. equal reports a match in a way that does not depend on length — checks:
//     the result for equal values, for values differing in one byte, for values
//     of different lengths, and for two empty strings
//
// Out of scope:
//   - That hash is SHA-256 in particular. Recomputing the digest here would
//     restate the implementation rather than check it; what callers depend on is
//     that it is stable, injective in practice and not reversible by reading it,
//     and those are asserted above. The choice itself is argued in hash.go.
//   - The distribution of newUserCode beyond "not constant". A statistical test
//     of crypto/rand belongs to crypto/rand; what this package can get wrong is
//     the reduction onto the alphabet, and scenario 1 pins the property — a
//     power-of-two length — that makes the reduction unbiased.
package auth

import (
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// contractUserCode is the pattern the contract puts on PairingApproval.userCode.
// Restated here rather than read from the document, so that a code this server
// displays but would not accept back fails in this package rather than at the
// one moment a person is standing at the device.
var contractUserCode = regexp.MustCompile(`^[A-Za-z0-9 -]{8,32}$`)

// contractDeviceCode is the pattern the contract puts on PairingClaim.deviceCode
// and, through it, on everything newSecret mints. Restated for the same reason.
var contractDeviceCode = regexp.MustCompile(`^[A-Za-z0-9_-]{22,256}$`)

// TestCodes checks the generators, the normaliser and the two credential
// primitives. See the file header for the scenario list.
func TestCodes(t *testing.T) {
	t.Parallel()

	t.Run("the user-code alphabet is exactly the 32 unambiguous characters", func(t *testing.T) {
		// Attributes checked: len(userCodeAlphabet), the absence of a repeated
		// character, the absence of I, L, O and U, and every character against the
		// contract's userCode pattern.
		t.Parallel()

		// Thirty-two is not a taste: eight characters drawn from it is exactly the
		// 40 bits the contract requires, and a power of two is what lets a random
		// byte be reduced onto the alphabet without bias. Thirty-one characters
		// would produce codes that look identical and carry 39.6 bits, unevenly.
		if got, want := len(userCodeAlphabet), 32; got != want {
			t.Errorf("len(userCodeAlphabet) = %d, want %d — eight characters from it is what "+
				"makes a user code the 40 bits the contract requires, and a power of two is what "+
				"makes the reduction in newUserCode unbiased", got, want)
		}

		seen := make(map[rune]bool, len(userCodeAlphabet))
		for _, c := range userCodeAlphabet {
			if seen[c] {
				t.Errorf("userCodeAlphabet repeats %q, so it carries fewer than %d distinct "+
					"characters and every code drawn from it is short of 40 bits", c, len(userCodeAlphabet))
			}
			seen[c] = true
		}

		// The four Crockford leaves out. I and L are read as 1, O as 0, and U is
		// what turns a code into a word nobody wants to read across a room.
		for _, confusable := range "ILOU" {
			if strings.ContainsRune(userCodeAlphabet, confusable) {
				t.Errorf("userCodeAlphabet contains %q, which a person reading a code off a "+
					"screen confuses with another character in it", confusable)
			}
		}

		// A character legal here and illegal in the contract would make a perfectly
		// good pairing fail on approval, roughly one time in eight.
		for _, c := range userCodeAlphabet {
			if !contractUserCode.MatchString(strings.Repeat(string(c), userCodeLength)) {
				t.Errorf("a code of eight %q is not accepted by the contract's userCode "+
					"pattern, so this server can display a code it would refuse", c)
			}
		}
	})

	t.Run("a generated user code is eight characters from that alphabet", func(t *testing.T) {
		// Attributes checked: the length of newUserCode's result, the membership of
		// each character in userCodeAlphabet, and the number of distinct results
		// over a thousand calls.
		t.Parallel()

		const draws = 1000
		distinct := make(map[string]bool, draws)

		for range draws {
			code := newUserCode()
			if got, want := len(code), userCodeLength; got != want {
				t.Fatalf("len(newUserCode()) = %d, want %d", got, want)
			}
			for _, c := range code {
				if !strings.ContainsRune(userCodeAlphabet, c) {
					t.Fatalf("newUserCode() = %q, which contains %q — a character outside the "+
						"alphabet is one the contract's pattern may refuse", code, c)
				}
			}
			distinct[code] = true
		}

		// Not a distribution test: what this rules out is a generator that returns
		// a constant or reduces every byte onto the same character, which is the
		// failure that leaves every attempt colliding with every other.
		if len(distinct) < draws/2 {
			t.Errorf("%d calls to newUserCode() produced %d distinct codes, want most of them "+
				"distinct over a space of 32^%d", draws, len(distinct), userCodeLength)
		}
	})

	t.Run("a formatted code is what the contract will accept back", func(t *testing.T) {
		// Attributes checked: formatUserCode's output for a full-length code, for
		// one shorter than a group and for an empty one, and each against the
		// contract's userCode pattern.
		t.Parallel()

		tests := []struct {
			name string
			code string
			want string
		}{
			{
				name: "a full-length code is broken into two groups of four",
				code: "KRPD9F4T",
				want: "KRPD-9F4T",
			},
			{
				name: "a code shorter than one group is unhyphenated",
				code: "KRP",
				want: "KRP",
			},
			{
				name: "a code of exactly one group gains no trailing hyphen",
				code: "KRPD",
				want: "KRPD",
			},
			{
				name: "an empty code formats to nothing rather than to a hyphen",
				code: "",
				want: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the formatted string, and — for a code of the
				// length this package mints — the contract's userCode pattern.
				t.Parallel()

				got := formatUserCode(tc.code)
				if got != tc.want {
					t.Errorf("formatUserCode(%q) = %q, want %q — the grouping is what a person "+
						"reads four characters at a time", tc.code, got, tc.want)
				}
				if len(tc.code) == userCodeLength && !contractUserCode.MatchString(got) {
					t.Errorf("formatUserCode(%q) = %q, which the contract's userCode pattern "+
						"refuses; the server would be displaying a code it cannot be given back",
						tc.code, got)
				}
			})
		}
	})

	t.Run("normalising a formatted code returns the code that was formatted", func(t *testing.T) {
		// Attributes checked: normalizeUserCode(formatUserCode(c)) against c over
		// generated codes, and against the two spacings a person types.
		t.Parallel()

		// The round trip is the whole flow in miniature: what is stored is a hash
		// of the raw code, what is displayed is the formatted one, and what is
		// approved is whatever the person typed. If these three do not agree, every
		// pairing fails and nothing says why.
		for range 100 {
			raw := newUserCode()
			if got := normalizeUserCode(formatUserCode(raw)); got != raw {
				t.Fatalf("normalizeUserCode(formatUserCode(%q)) = %q, want the code back "+
					"unchanged — the hash the index holds is of the raw code", raw, got)
			}
		}

		raw := "KRPD9F4T"
		typed := []string{"KRPD-9F4T", "krpd 9f4t", "KRPD 9F4T", "krpd-9f4t", "k r p d 9 f 4 t"}
		for _, entry := range typed {
			if got := normalizeUserCode(entry); got != raw {
				t.Errorf("normalizeUserCode(%q) = %q, want %q — a person retyping a code should "+
					"succeed whichever way they space it", entry, got, raw)
			}
		}
	})

	t.Run("normalisation strips spaces and hyphens and nothing else", func(t *testing.T) {
		t.Parallel()

		// The rule is narrow on purpose. Folding O onto 0, or dropping punctuation
		// generally, would shrink the space a code is drawn from — which is the one
		// thing the entropy floor bounds it against — so a code carrying anything
		// else keeps it and therefore fails to match, which is the correct outcome
		// and the one worth pinning.
		tests := []struct {
			name string
			in   string
			want string
		}{
			{
				name: "lower case is raised",
				in:   "krpd9f4t",
				want: "KRPD9F4T",
			},
			{
				name: "leading and trailing spaces go with the rest",
				in:   "  KRPD 9F4T  ",
				want: "KRPD9F4T",
			},
			{
				name: "an underscore survives, so a code carrying one cannot match",
				in:   "KRPD_9F4T",
				want: "KRPD_9F4T",
			},
			{
				name: "a full stop survives for the same reason",
				in:   "KRPD.9F4T",
				want: "KRPD.9F4T",
			},
			{
				name: "a tab is not a space and is not stripped",
				in:   "KRPD\t9F4T",
				want: "KRPD\t9F4T",
			},
			{
				name: "a letter outside the alphabet is raised rather than folded",
				in:   "ilou",
				want: "ILOU",
			},
			{
				name: "an empty code normalises to nothing",
				in:   "",
				want: "",
			},
			{
				name: "a code of only separators normalises to nothing",
				in:   " - - ",
				want: "",
			},
			{
				name: "a byte that is not UTF-8 becomes the replacement character",
				in:   "KR\xffPD",
				want: "KR" + string(utf8.RuneError) + "PD",
			},
			{
				name: "so does one in a code that also loses a separator and is raised",
				in:   "kr-\xff",
				want: "KR" + string(utf8.RuneError),
			},
			{
				name: "a replacement character already in the code is kept as it is",
				in:   "KR" + string(utf8.RuneError),
				want: "KR" + string(utf8.RuneError),
			},
			{
				name: "and is kept after a separator has been removed",
				in:   "k-r" + string(utf8.RuneError),
				want: "KR" + string(utf8.RuneError),
			},
			{
				name: "each byte of a sequence cut short becomes one replacement character",
				in:   "kr\xe2\x82",
				want: "KR" + string(utf8.RuneError) + string(utf8.RuneError),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the string normalizeUserCode returns.
				t.Parallel()

				if got := normalizeUserCode(tc.in); got != tc.want {
					t.Errorf("normalizeUserCode(%q) = %q, want %q — the contract specifies "+
						"upper-casing with spaces and hyphens removed and nothing else stripped",
						tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("a secret carries the entropy the contract asks of it", func(t *testing.T) {
		// Attributes checked: the length of newSecret's result, its characters
		// against the contract's deviceCode pattern, and the number of distinct
		// values over a thousand calls.
		t.Parallel()

		// newSecret mints both the device code and the device token. The contract
		// asks the same of each — at least 128 bits from a cryptographic source —
		// and the pattern is what a client's own validation will hold it to.
		const draws = 1000
		distinct := make(map[string]bool, draws)

		for range draws {
			secret := newSecret()
			if !contractDeviceCode.MatchString(secret) {
				t.Fatalf("newSecret() = %q, which the contract's deviceCode pattern refuses; a "+
					"generated client validating its own request would never send it", secret)
			}
			// 22 base32 characters is 110 bits. The floor is 128, so a shorter
			// secret is short of the contract whatever the pattern allows.
			if len(secret) < 26 {
				t.Fatalf("len(newSecret()) = %d, want at least 26 — fewer base32 characters "+
					"than that is under the contract's 128-bit floor", len(secret))
			}
			distinct[secret] = true
		}

		if len(distinct) != draws {
			t.Errorf("%d calls to newSecret() produced %d distinct values, want all of them "+
				"distinct — a repeated device token would authenticate two devices as one",
				draws, len(distinct))
		}
	})

	t.Run("a hash is stable, distinct and never the credential", func(t *testing.T) {
		// Attributes checked: two hashes of one input, the hashes of two inputs,
		// the length and hex-decodability of a digest, and the digest against the
		// input it was taken of.
		t.Parallel()

		const credential = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"

		// Stability is what makes a lookup work at all: the value stored at pairing
		// time has to be the value computed on the request months later.
		first, second := hash(credential), hash(credential)
		if first != second {
			t.Errorf("hash(%q) returned %q then %q, want the same digest — the index matches a "+
				"presented credential by looking its hash up", credential, first, second)
		}

		if other := hash(credential + "x"); other == first {
			t.Errorf("hash returned %q for two different credentials, which would authenticate "+
				"one device's token as another's", other)
		}

		// Hex rather than raw bytes, because the column is TEXT. A digest that was
		// not hex would still store and still match, and would break the moment
		// anything read the column with a tool.
		raw, err := hex.DecodeString(first)
		if err != nil {
			t.Fatalf("hash(%q) = %q, which is not hex: %v", credential, first, err)
		}
		if got, want := len(raw), 32; got != want {
			t.Errorf("hash produced %d bytes, want %d — anything shorter is a digest with room "+
				"for a collision somebody could look for", got, want)
		}

		// The one failure that would leave the stored value usable as a credential.
		if first == credential {
			t.Error("hash returned its input; the index would then hold the token itself")
		}
		// An empty credential still hashes rather than passing through, which is
		// what makes Service.Admin's separate emptiness check the guard rather than
		// an accident of this function.
		if hash("") == "" {
			t.Error("hash(\"\") = \"\", want a digest — an empty credential must not hash to an " +
				"empty column value")
		}
	})

	t.Run("equal reports a match in a way that does not depend on length", func(t *testing.T) {
		t.Parallel()

		// equal is used for the admin token, the one credential compared against a
		// value this process holds rather than looked up. Both sides are hashed
		// first precisely so the comparison is always over two 32-byte digests: the
		// different-length case below is the one that would otherwise return early
		// and make the configured token's length observable.
		tests := []struct {
			name       string
			presented  string
			configured string
			want       bool
		}{
			{
				name:       "the configured token is accepted",
				presented:  "test-admin-token-of-a-reasonable-length",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       true,
			},
			{
				name:       "a token differing in one byte is refused",
				presented:  "test-admin-token-of-a-reasonable-lengtH",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       false,
			},
			{
				name:       "a token differing only in its first byte is refused",
				presented:  "Test-admin-token-of-a-reasonable-length",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       false,
			},
			{
				name:       "a prefix of the configured token is refused",
				presented:  "test-admin",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       false,
			},
			{
				name:       "a token longer than the configured one is refused",
				presented:  "test-admin-token-of-a-reasonable-length-and-then-some",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       false,
			},
			{
				name:       "an empty token against a configured one is refused",
				presented:  "",
				configured: "test-admin-token-of-a-reasonable-length",
				want:       false,
			},
			{
				name:       "two empty strings match, which is why Service.Admin checks emptiness first",
				presented:  "",
				configured: "",
				want:       true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the boolean equal returns.
				t.Parallel()

				if got := equal(tc.presented, tc.configured); got != tc.want {
					t.Errorf("equal(%q, %q) = %t, want %t", tc.presented, tc.configured, got, tc.want)
				}
			})
		}
	})
}
