package media

import (
	"log/slog"
	"os"
	"runtime"
)

// The names New, NewThumbnailer and NewSubtitleConverter identify themselves
// by when they call armTrampolineSelf, whose resolveTrampolineSelf reports
// whichever it was given as the "subsystem" attribute of its degradation log
// line — the one line an operator gets for a memory ceiling that was
// withdrawn.
//
// Constants rather than a literal at each call site, so the spelling an
// operator greps the journal for is written once and getting it wrong is a
// compile error rather than a word nothing matches.
const (
	// subsystemProbes is New's name for itself: the ffprobe side.
	subsystemProbes = "probes"
	// subsystemExtractions is NewThumbnailer's: the ffmpeg side.
	subsystemExtractions = "extractions"
	// subsystemConversions is NewSubtitleConverter's: the same ffmpeg, run
	// for WebVTT rather than for a frame.
	subsystemConversions = "conversions"
)

// resolveTrampolineSelf resolves the path New, NewThumbnailer and
// NewSubtitleConverter hand internal/memlimit's trampoline to re-exec — this
// process's own executable — and returns it together with the ceiling to
// apply through it, as the one trampoline value the constructor stores. A zero
// limitBytes is a caller that asked for no ceiling at all: nothing is
// resolved and the zero trampoline comes back.
//
// It degrades rather than fails: an os.Executable() error here is a fact
// about the container — a linux host with no /proc mounted, or a platform
// where the call is unsupported — rather than a programming fault, and "the
// trampoline's own path could not be resolved" is no more a reason to refuse
// a boot than a missing ffprobe or ffmpeg is — which cmd/mediaserver already
// degrades over rather than exiting on. What comes back instead disables the
// trampoline for this instance (the zero trampoline, exactly as a zero
// Options, ThumbnailOptions or SubtitleConverterOptions MemoryLimit does), and the
// logger is told why, and which construction it happened under. A binary
// replaced under a live process is not one of those errors: os.Executable
// still answers, with a path that no longer resolves, which is the case the
// next paragraph exists to survive.
//
// /proc/self/exe rather than os.Executable()'s own resolution, on linux
// specifically: an add-on upgrade that replaces the binary in place while
// this process is still running leaves os.Executable()'s answer — already
// resolved to a path — pointing at a deleted inode, and every subsequent
// exec of that cached path fails. /proc/self/exe is a magic symlink the
// kernel re-resolves on every open, immune to the rename-and-replace an
// upgrade performs. Every other platform, and a linux host with no /proc
// mounted, falls back to os.Executable().
func resolveTrampolineSelf(limitBytes uint64, logger *slog.Logger, subsystem string) trampoline {
	if limitBytes == 0 {
		return trampoline{}
	}
	if runtime.GOOS == "linux" {
		if _, err := os.Lstat("/proc/self/exe"); err == nil {
			return trampoline{self: "/proc/self/exe", limit: limitBytes}
		}
	}
	resolved, err := os.Executable()
	if err != nil {
		// Error, not Warn: this degrades a bound #212 exists to enforce, and
		// nothing on getServerInfo or getHealth surfaces the degraded state
		// today, so the log line is the only signal an operator gets.
		logger.Error(
			"resolving this process's own executable for the memory-limit trampoline failed; "+
				"will run without #212's aggregate memory bound",
			"subsystem", subsystem, "error", err)
		// INVARIANT: self and limit are zeroed together. trampoline.wrap gates
		// on limit alone, and would exec "" otherwise.
		return trampoline{}
	}
	return trampoline{self: resolved, limit: limitBytes}
}

// armTrampolineSelf is the one step New, NewThumbnailer and
// NewSubtitleConverter each take to get the trampoline they store: it resolves
// it through resolveTrampolineSelf and then, unless skipCheck is set, proves it
// with verify — the constructor's own verify*MemoryCeiling, bound to its
// binary and identity. A verify error comes back unchanged with the zero
// trampoline, for the constructor to return as its own failure.
//
// verify runs only on an armed trampoline, gated on tr.armed() rather than on
// limitBytes: a resolution that degraded zeroes tr, and every
// verify*MemoryCeiling refuses a zero trampoline outright, so gating on what
// was asked for would fail construction instead of degrading.
//
// runAs is the constructor's own options' RunAs. A non-nil one, a construction
// that runs its children under a configured identity, gives an armed
// trampoline childProcessCap as its nproc (#1237), before verify runs, so the
// self-check execs exactly the argv every real run will. Taking the identity
// rather than a bool decided at each call site (#1251) leaves the call sites no
// adjacent bools to swap with skipCheck.
//
// INVARIANT: RunAs never covers the server's own uids (cmd/mediaserver's
// refuseServerUIDInChildRange); otherwise the cap would count the server's tasks.
func armTrampolineSelf(limitBytes uint64, logger *slog.Logger, subsystem string, runAs *Identity, skipCheck bool, verify func(trampoline) error) (trampoline, error) {
	tr := resolveTrampolineSelf(limitBytes, logger, subsystem)
	if runAs != nil && tr.armed() {
		tr.nproc = childProcessCap
	}
	if skipCheck || !tr.armed() {
		return tr, nil
	}
	if err := verify(tr); err != nil {
		return trampoline{}, err
	}
	return tr, nil
}
