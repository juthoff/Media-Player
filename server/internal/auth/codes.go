package auth

import (
	"crypto/rand"
	"strings"
)

const (
	// userCodeAlphabet is what a displayed pairing code is drawn from.
	//
	// Crockford's base32 alphabet: the digits and the upper-case letters, less
	// I, L, O and U. The first three are what a person confuses with 1, 1 and 0
	// when reading a code off a screen from across a room; U is excluded because
	// it is the one that turns a code into a word nobody wants to read out.
	//
	// Its length is load-bearing twice over. Thirty-two characters is what makes
	// eight of them the 40 bits the contract requires, and it is a power of two,
	// which is what lets a random byte be reduced onto it without bias — 256 is
	// an exact multiple of 32, so every character is equally likely and there is
	// no rejection loop to get subtly wrong.
	//
	// Every character is also legal in the contract's userCode pattern,
	// ^[A-Za-z0-9 -]{8,32}$. A code this server displayed but would not accept
	// back is a flow that fails only once a person is standing at the device.
	userCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

	// userCodeLength is how many characters a displayed code carries. Eight, at
	// five bits each, is the 40 the contract asks for.
	userCodeLength = 8

	// userCodeGroup is how many characters go between the hyphens a code is
	// displayed with. Purely cosmetic — normalisation strips hyphens, so
	// KRPD-9F4T and krpd 9f4t are the same code — and worth it because a person
	// reading four characters at a time makes fewer mistakes than one reading
	// eight.
	userCodeGroup = 4
)

// newUserCode returns a fresh unhyphenated code for a device to display.
func newUserCode() string {
	random := make([]byte, userCodeLength)
	// crypto/rand.Read fills the slice or panics; it cannot return a short read
	// or an error, and a machine with no entropy source is not a condition this
	// server could do anything useful about.
	rand.Read(random)

	code := make([]byte, userCodeLength)
	// The reduction below is unbiased only because 256 is an exact multiple of the
	// alphabet's length; see userCodeAlphabet.
	for i, b := range random {
		code[i] = userCodeAlphabet[int(b)%len(userCodeAlphabet)]
	}
	return string(code)
}

// formatUserCode renders a code for a person to read, hyphenated into groups.
//
// The hyphens never reach storage or a comparison — normalizeUserCode removes
// them — so this is a display concern and stays at the edge that displays it.
func formatUserCode(code string) string {
	var out strings.Builder
	out.Grow(len(code) + len(code)/userCodeGroup)
	for i, c := range code {
		if i > 0 && i%userCodeGroup == 0 {
			out.WriteByte('-')
		}
		out.WriteRune(c)
	}
	return out.String()
}

// normalizeUserCode prepares a code an approver retyped for comparison.
//
// Upper-cased, with spaces and hyphens removed and nothing else stripped, which
// is exactly what the contract specifies. The rule is narrow on purpose: a wider
// one — folding O onto 0, say — would shrink the space the code is drawn from,
// which is the one thing the entropy floor bounds it against. This widens what a
// person may type without widening what matches.
func normalizeUserCode(code string) string {
	var out strings.Builder
	out.Grow(len(code))
	for _, c := range code {
		if c == ' ' || c == '-' {
			continue
		}
		out.WriteRune(c)
	}
	return strings.ToUpper(out.String())
}

// newSecret returns a fresh secret carrying at least 128 bits from a
// cryptographic source.
//
// It mints both the device code and the device token, which have the same
// requirement and differ only in how long they live. rand.Text returns 26
// base32 characters — 130 bits — which is unpadded, unambiguous in a JSON body,
// legal in the contract's deviceCode pattern and long enough for its 22-to-256
// bound.
func newSecret() string {
	return rand.Text()
}
