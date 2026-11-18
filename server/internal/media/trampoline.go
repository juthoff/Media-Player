package media

import "github.com/juthoff/Media-Player/server/internal/memlimit"

// trampoline is the one place this package decides whether a child —
// an ffprobe or ffmpeg run, or a self-check standing in for one — is exec'd
// directly or through internal/memlimit's re-exec trampoline, and how a failed
// exit is read once it was (#805). Every exec site and every check for
// Dispatch's own failure exit goes through it (Prober.output's ENOMEM ceiling
// check, which is not about Dispatch, still reads memoryLimit directly), so a self-check that must exec exactly as a real probe did
// (checkProbeDescriptor confirming Probe, #788) cannot drift from that probe's
// own exec by a hand-copied condition falling out of step.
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

// wrap returns the program and argv to exec for running binary with args:
// binary and args unchanged when t.limit is zero, otherwise t.self with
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
	if t.limit == 0 {
		return binary, args
	}
	return t.self, memlimit.Args(t.limit, binary, args)
}

// trampoline returns the trampoline p's runs exec through, built from the
// self and memoryLimit New resolved together — the zero value when the
// trampoline is disabled. Prober.run, Prober.output and Probe's descriptor
// confirmation all read it here, so they cannot disagree about it.
func (p *Prober) trampoline() trampoline {
	return trampoline{self: p.self, limit: p.memoryLimit}
}

// trampoline returns the trampoline t's extractions exec through, built from
// the self and memoryLimit NewThumbnailer resolved together.
func (t *Thumbnailer) trampoline() trampoline {
	return trampoline{self: t.self, limit: t.memoryLimit}
}

// trampoline returns the trampoline c's conversions exec through, built from
// the self and memoryLimit NewSubtitleConverter resolved together.
func (c *SubtitleConverter) trampoline() trampoline {
	return trampoline{self: c.self, limit: c.memoryLimit}
}

// failed reports whether exitCode is the trampoline's own failure — the
// ceiling could not be applied, or the real binary could not be exec'd —
// rather than the real binary's answer. memlimit.Dispatch exits positive on
// purpose for both, so read as an ordinary non-zero exit it would blame the
// file being probed or extracted for a fact about the machine.
//
// Always false when t.limit is zero: no trampoline ran, so every exit code is
// the real binary's own, even one that happens to equal Dispatch's.
func (t trampoline) failed(exitCode int) bool {
	return t.limit > 0 && memlimit.Failed(exitCode)
}
