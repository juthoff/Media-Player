//go:build !race

package scanner_test

// raceDeadlineScale is 1 outside a -race build: see the race-tagged sibling
// file's doc comment on this constant for what it scales and why.
const raceDeadlineScale = 1
