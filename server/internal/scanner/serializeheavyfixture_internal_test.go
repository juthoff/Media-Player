// Tests for serializeHeavyFixture, the test-only gate that lets at most one
// cap-sized scenario (200k-entry floods, 5k-file folders) touch the disk at a
// time, however many of them run under t.Parallel (#620).
//
// Package scanner, not scanner_test: the helper and heavyFixtureSlot are
// unexported test code, shared by the heavy scenarios in this package.
//
// The top-level test is deliberately not parallel. A top-level test that calls
// t.Parallel waits until every sequential top-level test has finished, and then
// shares the one slot with the heavy scenarios, so it could wait minutes behind
// them. Run sequentially, it executes while no parallel top-level test is
// running, so the slot is free and the whole test takes milliseconds; the
// release check still tolerates another holder with a generous bound.
//
// Scenarios:
//  1. parallel holders never overlap — several parallel subtests each take the
//     slot, count themselves in and out while they hold it — checks: the
//     largest number of holders seen at once is exactly 1, and every holder ran
//  2. the slot is released when the holder's test ends — one or several
//     sequential subtests each take the slot and finish — checks: after each
//     one, a send into heavyFixtureSlot succeeds within releaseBound
package scanner

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// holdFor is how long each holder in scenario 1 keeps the slot, long enough
// that unserialised holders would certainly be in flight together.
const holdFor = 20 * time.Millisecond

// releaseBound is how long scenario 2 waits for a free slot before calling it
// leaked; generous so that another heavy scenario briefly holding the slot is
// not mistaken for a leak.
const releaseBound = 2 * time.Minute

// TestSerializeHeavyFixture covers scenarios 1 and 2. See the file header.
func TestSerializeHeavyFixture(t *testing.T) {
	t.Run("parallel holders never overlap", func(t *testing.T) {
		const holders = 6
		var inFlight, maxInFlight, ran atomic.Int32

		t.Run("group", func(t *testing.T) {
			for i := range holders {
				t.Run(fmt.Sprintf("holder %d", i), func(t *testing.T) {
					t.Parallel()

					serializeHeavyFixture(t)
					now := inFlight.Add(1)
					for {
						seen := maxInFlight.Load()
						if now <= seen || maxInFlight.CompareAndSwap(seen, now) {
							break
						}
					}
					time.Sleep(holdFor)
					inFlight.Add(-1)
					ran.Add(1)
				})
			}
		})

		if got := maxInFlight.Load(); got != 1 {
			t.Errorf("most holders in flight at once = %d, want 1", got)
		}
		if got := ran.Load(); got != holders {
			t.Errorf("holders that ran = %d, want %d", got, holders)
		}
	})

	tests := []struct {
		name    string
		holders int
	}{
		{name: "released after one holder ends", holders: 1},
		{name: "released after each of three holders in turn", holders: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i := range tt.holders {
				t.Run(fmt.Sprintf("holder %d", i), func(t *testing.T) {
					serializeHeavyFixture(t)
				})

				select {
				case heavyFixtureSlot <- struct{}{}:
					<-heavyFixtureSlot
				case <-time.After(releaseBound):
					t.Fatalf("slot still held %v after holder %d ended", releaseBound, i)
				}
			}
		})
	}
}
