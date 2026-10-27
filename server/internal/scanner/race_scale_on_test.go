//go:build race

package scanner_test

// raceDeadlineScale multiplies scanDeadline under -race. Several scenarios
// build fixtures sized to reach a production cap — a walk past
// maxWalkedFiles, a flood that spends the pruned-byte budget, a series
// folder past its file cap — and run in parallel with each other. The race
// detector's instrumentation slows every one of them at once, so a bound
// sized for an un-instrumented run trips on a scan that is slow, not hung.
const raceDeadlineScale = 4
