package scanner

import (
	"testing"
	"time"
)

// heavyFixtureSlot is the one slot every cap-sized scenario in this test
// binary takes turns holding. Capacity one: a send acquires it, a receive
// releases it.
//
// It exists for #620. The scenarios built to cross a production cap — the
// 200,000-entry walk and pruned-budget floods, the 5,000-file series folders —
// are each disk-bound, and run together under t.Parallel they contend for the
// same disk: measured on a dev Mac, one that takes 25 seconds alone took 129
// beside the others, and the two 5,000-file ones went from 8 seconds to 63,
// past the per-scan deadline a scenario allows. One at a time, each costs what
// it costs alone, while every other scenario in the package stays parallel.
//
// Package-level, and in this internal package rather than in scanner_test,
// because both packages compile into one test binary: export_test.go hands the
// same slot to the external scenarios, so internal and external holders queue
// on one channel.
var heavyFixtureSlot = make(chan struct{}, 1)

// serializeHeavyFixture blocks until t holds heavyFixtureSlot, and releases it
// when t and its subtests have finished.
//
// Call it from a leaf scenario, right after t.Parallel, before building the
// fixture — the fixture's own construction is most of the contention. Never
// call it from a parent whose parallel subtests call it too: the parent keeps
// the slot until its cleanup, which waits on those subtests, which wait on the
// slot.
//
// Waiting here costs no scenario its scan deadline: scanDeadline starts inside
// runScan, after the slot is held. Taking the slot before t.TempDir and the
// index register their own cleanups also matters: cleanups run last-in first
// out, so the fixture is deleted — as disk-bound as building it — while the
// slot is still held, and only then does the next scenario start.
func serializeHeavyFixture(t testing.TB) {
	t.Helper()

	queued := time.Now()
	heavyFixtureSlot <- struct{}{}
	held := time.Now()
	// The scenario's own reported time includes the wait, so -v says which is
	// which: a scenario creeping toward its deadline shows up in "held", one
	// merely queued behind the others in "waited".
	t.Cleanup(func() {
		t.Logf("heavy-fixture slot: waited %s, held %s",
			held.Sub(queued).Round(time.Millisecond), time.Since(held).Round(time.Millisecond))
		<-heavyFixtureSlot
	})
}
