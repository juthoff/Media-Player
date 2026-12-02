package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// serverUIDs holds the three uids kill(2) matches a signal's sender against:
// the real, effective and saved user ids of the server process (#1207).
type serverUIDs struct {
	// Real is the real uid, os.Getuid().
	Real int
	// Effective is the effective uid, os.Geteuid().
	Effective int
	// Saved is the saved set-user-id, which only /proc exposes without cgo.
	Saved int
}

// currentServerUIDs returns the server process's real, effective and saved
// uids. The saved uid comes from /proc/self/status; where that cannot be read
// (off linux, or a restricted /proc) it falls back to the effective uid, the
// value a process that never used a setuid transition holds there. The
// fallback is exact only while nothing changes the process's uids before this
// runs: execve always sets the saved uid to the new effective uid.
func currentServerUIDs() serverUIDs {
	uids := serverUIDs{Real: os.Getuid(), Effective: os.Geteuid()}
	uids.Saved = uids.Effective
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return uids
	}
	parsed, err := parseProcStatusUIDs(string(status))
	if err != nil {
		return uids
	}
	return parsed
}

// parseProcStatusUIDs reads the Uid: line of a /proc/<pid>/status file, whose
// tab-separated fields are the real, effective, saved and filesystem uids. The
// filesystem uid is ignored: kill(2) never matches it. It errors when the line
// is missing, has fewer than three fields, or a field is not a non-negative
// integer.
func parseProcStatusUIDs(status string) (serverUIDs, error) {
	for line := range strings.SplitSeq(status, "\n") {
		rest, ok := strings.CutPrefix(line, "Uid:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 3 {
			return serverUIDs{}, fmt.Errorf("the Uid line %q has fewer than three fields", line)
		}
		var ids [3]int
		for i := range ids {
			n, err := strconv.ParseUint(fields[i], 10, 32)
			if err != nil {
				return serverUIDs{}, fmt.Errorf("the Uid line %q: %w", line, err)
			}
			ids[i] = int(n)
		}
		return serverUIDs{Real: ids[0], Effective: ids[1], Saved: ids[2]}, nil
	}
	return serverUIDs{}, errors.New("no Uid line in the status")
}
