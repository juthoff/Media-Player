//go:build linux

package media

import "os"

// procSelfStatus is where the kernel reports this process's capability sets.
const procSelfStatus = "/proc/self/status"

// readProcSelfStatus is the reader holdsCapabilities hands capabilitiesHeld. A
// var only so a test can replace it.
var readProcSelfStatus = func() ([]byte, error) { return os.ReadFile(procSelfStatus) }

// holdsCapabilities reports whether this process has any effective capability,
// read from /proc/self/status, refusing when it cannot tell (#1169).
func holdsCapabilities() bool { return capabilitiesHeld(readProcSelfStatus) }
