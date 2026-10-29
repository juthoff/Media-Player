// Tests that this package's own key derivation and internal/library's
// DeriveImageIDKey never produce the same bytes from the same configured
// secret.
//
// Package streaming, not streaming_test: deriveKey is unexported, and there is
// no way to observe a Signer's derived key from outside the package. This
// package already imports internal/library for other reasons, so comparing
// against it introduces no new dependency.
//
// The two functions exist because ADR 0010 requires them to be independent:
// library.ImageID's doc states plainly that an image id's whole security rests
// on its key never doubling as a credential for anything else, and the single
// most plausible way to break that silently is copying keyDerivationInfo into
// imageIDKeyInfo, or vice versa, during some future edit to either package.
// Neither package's own tests would catch that on their own — each only
// checks that its own derivation is deterministic and input-sensitive, which
// a shared info string would still satisfy.
//
// Scenarios:
//  1. the two derivations differ for one configured value, across the shapes
//     an operator or cmd/mediaserver's own generator actually produce — checks:
//     deriveKey(c) against library.DeriveImageIDKey(c), for an operator
//     passphrase, a 44-character generated key and a below-floor value. An
//     empty one is not among them: DeriveImageIDKey refuses it (#355), which
//     internal/library's id_test.go asserts
//  2. each derivation still tracks its own input rather than returning a
//     constant — checks: deriveKey(a) against deriveKey(b), and
//     DeriveImageIDKey(a) against DeriveImageIDKey(b), for two distinct
//     configured values
//
// Out of scope:
//   - Either function's own determinism and input-sensitivity in isolation.
//     token_test.go and internal/library's id_test.go already cover those;
//     this file is only about the relationship between the two.
package streaming

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestKeyDerivationsAreIndependent checks streaming's own key derivation
// against internal/library's DeriveImageIDKey. See the file header for the
// scenario list.
func TestKeyDerivationsAreIndependent(t *testing.T) {
	t.Parallel()

	t.Run("the two derivations differ for the same configured value", func(t *testing.T) {
		configured := map[string][]byte{
			"an operator passphrase":              []byte("a household's own chosen signing key text"),
			"a generated 44-character base64 key": []byte("qJ8k2xP9mN4vL7wR3tY6uI1oE5aS0dF8gH2jK9lZ4bC="),
			"a value below the signing-key floor": []byte("too short"),
		}

		for name, c := range configured {
			t.Run(name, func(t *testing.T) {
				// Attributes checked: the two derived keys against each other.
				t.Parallel()

				streamKey, err := deriveKey(c)
				if err != nil {
					t.Fatalf("deriveKey() = %v, want a key", err)
				}
				imageKey, err := library.DeriveImageIDKey(c)
				if err != nil {
					t.Fatalf("library.DeriveImageIDKey() = %v, want a key", err)
				}
				if string(streamKey) == string(imageKey) {
					t.Error("deriveKey() and library.DeriveImageIDKey() returned the same bytes " +
						"for the same configured value — the two purposes are no longer independent")
				}
			})
		}
	})

	t.Run("each derivation still distinguishes two different configured values", func(t *testing.T) {
		// Attributes checked: deriveKey(a) against deriveKey(b), and
		// DeriveImageIDKey(a) against DeriveImageIDKey(b). Rules out a stub
		// that would otherwise pass the scenario above by returning a
		// constant for each function regardless of input.
		t.Parallel()

		a := []byte("the household's first configured signing key")
		b := []byte("a completely different configured signing key")

		streamA, err := deriveKey(a)
		if err != nil {
			t.Fatalf("deriveKey(a) = %v, want a key", err)
		}
		streamB, err := deriveKey(b)
		if err != nil {
			t.Fatalf("deriveKey(b) = %v, want a key", err)
		}
		if string(streamA) == string(streamB) {
			t.Error("deriveKey() returned the same bytes for two different configured values")
		}

		imageA, err := library.DeriveImageIDKey(a)
		if err != nil {
			t.Fatalf("library.DeriveImageIDKey(a) = %v, want a key", err)
		}
		imageB, err := library.DeriveImageIDKey(b)
		if err != nil {
			t.Fatalf("library.DeriveImageIDKey(b) = %v, want a key", err)
		}
		if string(imageA) == string(imageB) {
			t.Error("library.DeriveImageIDKey() returned the same bytes for two different " +
				"configured values")
		}
	})
}
