//go:build unix && !linux

package media

// holdsCapabilities is false off linux: other unixes have no capability sets
// to leak across a setuid, and the helper's root and real-uid refusals stand.
func holdsCapabilities() bool { return false }
