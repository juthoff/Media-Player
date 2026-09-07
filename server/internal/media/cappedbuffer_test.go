// Tests for cappedBuffer, the writer os/exec copies ffprobe's and ffmpeg's
// output into.
//
// Its whole design is that a write never fails. os/exec copies a child's output
// in a goroutine that stops at the first write error, so a writer that refused
// to accept more would leave the child blocked on a full pipe until WaitDelay
// killed it — a memory bound turned into a stall. What it does instead is retain
// the first limit bytes, discard the rest, and record that it did, so the caller
// can reject the truncated result afterwards with ErrOutputTooLarge.
//
// Package media, not media_test: the type and its overflow flag are unexported.
// The exported consequence — ErrOutputTooLarge coming back from a probe or an
// extraction whose output ran past the cap — is probe_test.go's and
// thumbnail_test.go's to assert, and both drive it with kibibyte-aligned filler.
// This file is about the byte-level arithmetic underneath, which alignment
// hides: a single write that straddles the limit is the case a child printing
// one long line produces and no aligned fixture ever reaches.
//
// Scenarios:
//  1. a write that fits is retained whole — checks: the count returned, the
//     error, Bytes(), and overflow
//  2. a write that exactly fills the buffer is not an overflow — checks: the
//     same four, for the boundary itself
//  3. a write that straddles the limit retains the prefix and records the rest
//     as lost — checks: the count returned (the whole length, not the part
//     kept), the error, Bytes() against the prefix, and overflow
//  4. a write against a full buffer is discarded whole — checks: the count, the
//     error, that Bytes() is unchanged, and overflow
//  5. a zero-length write against a full buffer is not an overflow — checks:
//     overflow after it, because a write that discarded nothing must not fail an
//     otherwise complete probe
//  6. a buffer with no room at all retains nothing — checks: Bytes() and
//     overflow for a zero limit
//
// Out of scope:
//   - Concurrent writes. os/exec copies each stream in one goroutine and joins
//     it before Run returns, so there is never a second writer.
package media

import (
	"bytes"
	"testing"
)

// TestCappedBufferWrite covers scenarios 1 to 4 and 6 in the file header.
func TestCappedBufferWrite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		limit int
		// writes are applied in order to one buffer.
		writes [][]byte
		// wantRetained is Bytes() afterwards, wantOverflow the flag, and
		// wantCounts the value each Write returned in turn.
		wantRetained []byte
		wantOverflow bool
		wantCounts   []int
	}{
		{
			name:         "a write that fits is retained whole",
			limit:        16,
			writes:       [][]byte{[]byte("Manitu")},
			wantRetained: []byte("Manitu"),
			wantOverflow: false,
			wantCounts:   []int{6},
		},
		{
			// The boundary itself. Off by one here and every probe whose output
			// happens to land exactly on the cap is reported as truncated.
			name:         "a write that exactly fills the buffer is not an overflow",
			limit:        6,
			writes:       [][]byte{[]byte("Manitu")},
			wantRetained: []byte("Manitu"),
			wantOverflow: false,
			wantCounts:   []int{6},
		},
		{
			// The case kibibyte-aligned filler never produces: one write with
			// room for part of it. The prefix is kept because it is still the
			// front of the document, and overflow is what stops anyone trying
			// to parse it.
			name:         "a write that straddles the limit keeps the prefix and records the loss",
			limit:        4,
			writes:       [][]byte{[]byte("Manitu")},
			wantRetained: []byte("Mani"),
			wantOverflow: true,
			wantCounts:   []int{6},
		},
		{
			// The count is the whole length either way: os/exec's copy loop
			// treats a short count as a failed write and stops draining the
			// pipe, which is the stall this type exists to avoid.
			name:         "a write against a full buffer is discarded whole",
			limit:        6,
			writes:       [][]byte{[]byte("Manitu"), []byte(" und Abahachi")},
			wantRetained: []byte("Manitu"),
			wantOverflow: true,
			wantCounts:   []int{6, 13},
		},
		{
			name:         "a buffer with no room at all retains nothing",
			limit:        0,
			writes:       [][]byte{[]byte("Manitu")},
			wantRetained: nil,
			wantOverflow: true,
			wantCounts:   []int{6},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the count and error each Write returned,
			// Bytes() afterwards, and the overflow flag.
			t.Parallel()

			b := &cappedBuffer{limit: tc.limit}
			for i, write := range tc.writes {
				n, err := b.Write(write)
				if err != nil {
					t.Fatalf("Write(%q) = %v, want nil: a writer that refused would leave the "+
						"child blocked on a pipe nobody is draining", write, err)
				}
				if n != tc.wantCounts[i] {
					t.Errorf("Write(%q) = %d, want %d — os/exec reads a short count as a failed "+
						"write and stops copying", write, n, tc.wantCounts[i])
				}
			}
			if got := b.Bytes(); !bytes.Equal(got, tc.wantRetained) {
				t.Errorf("Bytes() = %q, want %q", got, tc.wantRetained)
			}
			if b.overflow != tc.wantOverflow {
				t.Errorf("overflow = %t, want %t — it is the only thing that tells a truncated "+
					"document from a complete one", b.overflow, tc.wantOverflow)
			}
		})
	}
}

// TestCappedBufferEmptyWriteAgainstAFullBuffer covers scenario 5 in the file
// header.
func TestCappedBufferEmptyWriteAgainstAFullBuffer(t *testing.T) {
	// Attributes checked: the count, the error and the overflow flag after a
	// zero-length write against a buffer with no room left.
	//
	// io.Writer permits a zero-length write, and one against a full buffer
	// discarded nothing. Letting it set overflow would fail an otherwise
	// complete probe on a write that carried no bytes.
	t.Parallel()

	b := &cappedBuffer{limit: 6}
	if _, err := b.Write([]byte("Manitu")); err != nil {
		t.Fatalf("Write() = %v, want nil", err)
	}

	n, err := b.Write(nil)

	if err != nil {
		t.Fatalf("Write(nil) = %v, want nil", err)
	}
	if n != 0 {
		t.Errorf("Write(nil) = %d, want 0", n)
	}
	if b.overflow {
		t.Error("overflow = true after a zero-length write, want false — nothing was discarded, " +
			"and ErrOutputTooLarge would throw away a document that is complete")
	}
}
