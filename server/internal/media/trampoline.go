package media

import "github.com/juthoff/Media-Player/server/internal/memlimit"

// trampoline is the one place this package decides whether a child —
// an ffprobe or ffmpeg run, or a self-check standing in for one — is exec'd
// directly or through internal/memlimit's re-exec trampoline, and how a failed
// exit is read once it was (#805). Every exec site and every check for
// Dispatch's own failure exit goes through it (Prober.output's ENOMEM ceiling
// check, which is not about Dispatch, asks only armed and reads the limit
// directly for its log line), so a
// self-check that must exec exactly as a real probe did (checkProbeDescriptor
// confirming Probe, #788) cannot drift from that probe's own exec by a
// hand-copied condition falling out of step.
//
// Prober, Thumbnailer and SubtitleConverter each hold one in their trampoline
// field, exactly as resolveTrampolineSelf returned it at construction, so self
// and limit cannot be set apart from each other.
//
// The zero value means a direct exec and no trampoline failure codes: a Prober,
// Thumbnailer or SubtitleConverter built with its MemoryLimit left at zero, or
// one whose resolveTrampolineSelf degraded, carries exactly that.
type trampoline struct {
	// self is the path the trampoline re-execs — this process's own
	// executable, as resolveTrampolineSelf resolved it. Ignored when limit is
	// zero, so a set self with no limit still execs directly.
	self string
	// limit is the RLIMIT_AS ceiling in bytes memlimit.Dispatch applies before
	// exec'ing the real binary. Zero disables the trampoline entirely.
	limit uint64
}

// armed reports whether t routes a child through the trampoline at all: true
// exactly when t.limit is nonzero, whatever t.self holds. It is the one
// spelling of that question — wrap and failed ask it, the constructors (New,
// NewThumbnailer, NewSubtitleConverter) gate their ceiling self-check on it,
// runTrampolineSelfCheck refuses a t that is not, and Prober.output reads an
// ENOMEM as the ceiling's only when it is — so what "armed" means can change
// in one place.
//
//	trampoline{}.armed()                                 // false
//	trampoline{self: "/proc/self/exe", limit: 1}.armed() // true
func (t trampoline) armed() bool {
	return t.limit > 0
}

// wrap returns the program and argv to exec for running binary with args:
// binary and args unchanged when t is not armed, otherwise t.self with
// memlimit.Args wrapping binary's own path and argv, which memlimit.Dispatch
// unpacks and execs in place once it has applied the ceiling.
//
// See memlimit's package comment for why a re-exec is what applies the bound
// at all, and internal/media/doc.go for what it closes (#212). The descriptor
// a caller attached at fd 3 survives the extra hop: os/exec hands it over with
// FD_CLOEXEC clear and Dispatch replaces its own image with a raw execve.
//
//	program, argv := trampoline{}.wrap("/usr/bin/ffprobe", []string{"-v", "error"})
//	// program == "/usr/bin/ffprobe", argv == []string{"-v", "error"}
func (t trampoline) wrap(binary string, args []string) (program string, argv []string) {
	if !t.armed() {
		return binary, args
	}
	return t.self, memlimit.Args(t.limit, binary, args)
}

// failed reports whether exitCode is the trampoline's own failure — the
// ceiling could not be applied, or the real binary could not be exec'd —
// rather than the real binary's answer. memlimit.Dispatch exits positive on
// purpose for both, so read as an ordinary non-zero exit it would blame the
// file being probed or extracted for a fact about the machine.
//
// Always false when t is not armed: no trampoline ran, so every exit code is
// the real binary's own, even one that happens to equal Dispatch's.
func (t trampoline) failed(exitCode int) bool {
	return t.armed() && memlimit.Failed(exitCode)
}
