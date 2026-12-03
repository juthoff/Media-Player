package memlimit

import (
	"bytes"
	"strconv"
)

// targetTaskReserve is how many tasks of its uid the target must still be
// able to start under the process cap for Dispatch to exec it at all (#1249):
// an ffprobe's decoder threads on the 4-core Pi the add-on ships to, ffmpeg's
// -threads 1 pipeline with its demuxer, filter and muxer threads, and margin.
// Far below internal/media's childProcessCap, so a pool uid, which release
// proves empty before reuse, always passes.
const targetTaskReserve uint64 = 32

// budgetExhausted reports whether a process cap of limit, with others tasks of
// the same real uid already running outside this process, leaves the target
// fewer than targetTaskReserve tasks of its own. A target exec'd anyway would
// start, then fail its first thread creation or fork with EAGAIN and exit
// positive, which internal/media would read as a verdict on the file rather
// than as a fact about the machine.
//
// Written as a subtraction so no others near the top of uint64 can wrap.
func budgetExhausted(limit, others uint64) bool {
	return others >= limit || limit-others < targetTaskReserve
}

// parseTaskStatus reads the two fields countUIDTasks needs from a
// /proc/<pid>/status body: the real uid, the first of the Uid: line's four
// fields and the one RLIMIT_NPROC counts a task against, and the Threads:
// line's task count. ok is false unless both lines are present and parse.
//
// Pure, so it builds and is tested on every GOOS even though only linux has a
// /proc to read.
func parseTaskStatus(status []byte) (realUID uint32, threads uint64, ok bool) {
	var haveUID, haveThreads bool
	for line := range bytes.Lines(status) {
		fields := bytes.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch string(fields[0]) {
		case "Uid:":
			uid, err := strconv.ParseUint(string(fields[1]), 10, 32)
			if err != nil {
				return 0, 0, false
			}
			realUID, haveUID = uint32(uid), true
		case "Threads:":
			n, err := strconv.ParseUint(string(fields[1]), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			threads, haveThreads = n, true
		}
	}
	if !haveUID || !haveThreads {
		return 0, 0, false
	}
	return realUID, threads, true
}
