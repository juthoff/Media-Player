// Tests for readUvarint, the decoder every varint in a token payload goes
// through: a field's length prefix and the expiry alike.
//
// Placement note: this is `package streaming` rather than `package
// streaming_test`, which most test files in this package are, and the reason is
// that readUvarint is unexported and has no exported surface of its own.
// Verify reaches it — token_test.go's scenario 16 drives exactly that path
// end to end — but only ever with a payload assembled to reach one branch at a
// time, which cannot say what the decoder returns for the encodings no payload
// this server signs would ever carry. The two files are the same property at
// two layers: this one pins the decoder's contract, that one pins that a token
// carrying a padded varint is refused.
//
// The encodings below are written out as literal bytes rather than built with
// binary.AppendUvarint or a padding helper. That is deliberate, and it is the
// same reasoning token_test.go records for encodePayload: a test that
// constructs its input with the same primitive the subject decodes it with
// proves the two agree, not that either is right. A hand-written 0x85 0x00 is
// an independent statement that this byte pair is a two-byte spelling of five.
//
// Scenarios:
//  1. a minimal encoding decodes to its value — checks: readUvarint's value and
//     n per encoding, and that binary.AppendUvarint reproduces the input bytes
//     exactly, which is what "minimal" means
//  2. a padded encoding is refused — checks, per encoding: that readUvarint
//     returns n == -1 and a zero value, and that plain binary.Uvarint still
//     reads it as the padded value in the full number of bytes, which is what
//     the pre-fix decoder did and what makes each row a real alternative
//     encoding rather than garbage
//  3. an encoding binary.Uvarint itself refuses fails the same way — checks,
//     per encoding: readUvarint's n against binary.Uvarint's own n, and that
//     the value is zero
//
// Out of scope:
//   - What a refused varint becomes at the token layer. readUvarint reports
//     n <= 0 and says nothing about ErrTokenMalformed; readField and
//     decodeClaims turn it into one, and token_test.go asserts that.
package streaming

import (
	"encoding/binary"
	"math"
	"testing"
)

// TestReadUvarint checks which varint encodings this package accepts as a
// spelling of a number and which it refuses. See the file header for the
// scenario list.
func TestReadUvarint(t *testing.T) {
	t.Parallel()

	t.Run("a minimal encoding decodes to its value", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			in   []byte
			// want is the value the encoding spells.
			want uint64
			// wantN is how many of in's bytes the varint occupies, which is
			// not always len(in): a length prefix is followed by the field it
			// measures.
			wantN int
		}{
			{
				name:  "zero, the shortest value there is and the length of an empty device",
				in:    []byte{0x00},
				want:  0,
				wantN: 1,
			},
			{
				name:  "one hundred and twenty-seven, the largest single-byte value",
				in:    []byte{0x7f},
				want:  127,
				wantN: 1,
			},
			{
				name:  "one hundred and twenty-eight, the smallest value needing two bytes",
				in:    []byte{0x80, 0x01},
				want:  128,
				wantN: 2,
			},
			{
				// A length prefix in situ: the decoder has to stop at the end
				// of the varint rather than consume what it measures.
				name:  "a length of five followed by the five bytes it measures",
				in:    []byte{0x05, 'm', 'o', 'v', 'i', 'e'},
				want:  5,
				wantN: 1,
			},
			{
				// 2026-03-01T20:30:00Z, the expiry token_test.go mints
				// against. The shape of the one varint in a payload that is
				// not a length: five bytes, and nothing about it is a boundary
				// except that it is the real thing.
				name:  "a plausible expiry in whole Unix seconds",
				in:    []byte{0xc8, 0xc3, 0x92, 0xcd, 0x06},
				want:  1772397000,
				wantN: 5,
			},
			{
				// The longest encoding that is still canonical. Nothing this
				// package signs reaches it — a length prefix is bounded by
				// MaxTokenLength and an expiry by the calendar — but it is the
				// upper edge of what the decoder must accept, and the only
				// value whose canonical form is ten bytes long.
				name: "the largest uint64, whose canonical encoding is the longest one",
				in: []byte{
					0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01,
				},
				want:  math.MaxUint64,
				wantN: 10,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: readUvarint's value and n, and the bytes
				// binary.AppendUvarint produces for that value.
				t.Parallel()

				got, n := readUvarint(tc.in)
				if got != tc.want {
					t.Errorf("readUvarint() value = %d, want %d", got, tc.want)
				}
				if n != tc.wantN {
					t.Errorf("readUvarint() n = %d, want %d", n, tc.wantN)
				}

				// The other half of "minimal": the canonical encoding of this
				// value is these bytes and no others. Without it a row could
				// assert a decoding that is correct and non-minimal at once,
				// which is precisely the state this function exists to refuse.
				if canonical := binary.AppendUvarint(nil, tc.want); string(canonical) != string(tc.in[:tc.wantN]) {
					t.Errorf("the canonical encoding of %d is %x, but this row calls %x minimal",
						tc.want, canonical, tc.in[:tc.wantN])
				}
			})
		}
	})

	t.Run("a padded encoding is refused", func(t *testing.T) {
		t.Parallel()

		// Every row here is a second, longer spelling of a number that already
		// has a shorter one. binary.Uvarint reads all of them without
		// complaint, which is the whole of issue #72: a key holder could pad
		// any length prefix or the expiry and mint two byte-distinct tokens
		// carrying identical claims.
		tests := []struct {
			name string
			in   []byte
			// padded is the value binary.Uvarint alone reads out of in — the
			// value the pre-fix decoder would have accepted. Asserted, so that
			// a row cannot quietly become a malformed encoding that would be
			// refused for some other reason and still pass.
			padded uint64
		}{
			{
				name:   "zero padded to two bytes, the encoding the issue names",
				in:     []byte{0x80, 0x00},
				padded: 0,
			},
			{
				name:   "five padded to two bytes, which is a field length one byte too long",
				in:     []byte{0x85, 0x00},
				padded: 5,
			},
			{
				name:   "five padded to three bytes",
				in:     []byte{0x85, 0x80, 0x00},
				padded: 5,
			},
			{
				name:   "the largest single-byte value padded to two bytes",
				in:     []byte{0xff, 0x00},
				padded: 127,
			},
			{
				name:   "a two-byte value padded to three, so the padding is not only of a small one",
				in:     []byte{0x80, 0x81, 0x00},
				padded: 128,
			},
			{
				// Ten bytes is the longest a varint may be, so this is the
				// most padding binary.Uvarint itself will still accept: one
				// more byte and it reports an overflow instead, which is
				// scenario 3's business.
				name: "zero padded to ten bytes, the longest padding there is",
				in: []byte{
					0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00,
				},
				padded: 0,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: readUvarint's n and value, and what plain
				// binary.Uvarint reads out of the same bytes.
				t.Parallel()

				// The guard first: if the standard decoder ever stopped
				// accepting these bytes, the row below would pass for a reason
				// that has nothing to do with the check under test.
				stdlib, stdlibN := binary.Uvarint(tc.in)
				if stdlibN != len(tc.in) || stdlib != tc.padded {
					t.Fatalf("binary.Uvarint(%x) = (%d, %d), want (%d, %d) — this row is meant to be "+
						"a padded spelling the standard decoder accepts", tc.in, stdlib, stdlibN,
						tc.padded, len(tc.in))
				}

				got, n := readUvarint(tc.in)
				if n != -1 {
					t.Errorf("readUvarint(%x) n = %d, want -1: %d has a shorter encoding, so these "+
						"bytes are a second spelling of it", tc.in, n, tc.padded)
				}
				if got != 0 {
					t.Errorf("readUvarint(%x) value = %d, want 0 alongside the refusal", tc.in, got)
				}
			})
		}
	})

	t.Run("an encoding binary.Uvarint itself refuses fails the same way", func(t *testing.T) {
		t.Parallel()

		// These were already refused before readUvarint existed, and they are
		// here so that adding the minimality check did not change what happens
		// to them: n is passed straight through, so a caller cannot tell a
		// truncation from an overflow and does not need to.
		tests := []struct {
			name string
			in   []byte
			// wantN is binary.Uvarint's own signal: 0 when the buffer ran out
			// mid-varint, and the negative count of bytes read on an overflow.
			wantN int
		}{
			{
				name:  "an empty buffer, which is a payload with nothing left in it",
				in:    nil,
				wantN: 0,
			},
			{
				name:  "a single continuation byte with nothing after it",
				in:    []byte{0x80},
				wantN: 0,
			},
			{
				name:  "a run of continuation bytes that never terminates",
				in:    []byte{0x80, 0x80, 0x80},
				wantN: 0,
			},
			{
				// Ten bytes whose last carries more than the one bit left over
				// after nine groups of seven, so the value does not fit in 64.
				name: "an encoding that overflows sixty-four bits",
				in: []byte{
					0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02,
				},
				wantN: -10,
			},
			{
				name: "eleven bytes, which is past the longest a varint may be",
				in: []byte{
					0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80,
				},
				wantN: -11,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: readUvarint's n against binary.Uvarint's
				// own n for the same bytes, and that the value is zero.
				t.Parallel()

				if _, stdlibN := binary.Uvarint(tc.in); stdlibN != tc.wantN {
					t.Fatalf("binary.Uvarint(%x) n = %d, want %d — this row is meant to be an "+
						"encoding the standard decoder already refuses", tc.in, stdlibN, tc.wantN)
				}

				got, n := readUvarint(tc.in)
				if n != tc.wantN {
					t.Errorf("readUvarint(%x) n = %d, want %d passed through unchanged", tc.in, n, tc.wantN)
				}
				if got != 0 {
					t.Errorf("readUvarint(%x) value = %d, want 0 alongside the refusal", tc.in, got)
				}
			})
		}
	})
}
