//go:build !race

package scanner_test

// raceDeadlineScale is 1 outside a -race build: see its doc comment in
// race_scale_on_test.go for what it scales and why.
const raceDeadlineScale = 1
