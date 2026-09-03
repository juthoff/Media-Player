//go:build race

package scanner_test

// raceDeadlineScale multiplies scanDeadline for the one scenario whose
// fixture is large enough (200,000+ entries) that the race detector's own
// instrumentation overhead, not the scanner under test, can reach a bound
// sized for an un-instrumented run. Every other scenario's fixture is small
// enough that plain scanDeadline is already generous under -race too, so
// only that one scenario spends this.
const raceDeadlineScale = 4
