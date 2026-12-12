//go:build !race

package memlimit

// RaceBuild reports whether this binary was built with -race. It is false
// here, so Dispatch applies the RLIMIT_AS ceiling; race_on.go holds the race
// build's value and the package comment explains the difference (issue #17).
const RaceBuild = false
