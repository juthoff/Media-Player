//go:build race

package memlimit

// RaceBuild reports whether this binary was built with -race. In a race build
// Dispatch execs its target without lowering RLIMIT_AS (issue #17): see the
// package comment's "Race builds run without the address-space ceiling"
// section. The shipped binary is never race-built, so there it is false.
const RaceBuild = true
