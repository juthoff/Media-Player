package media

import (
	"fmt"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// trampoline is the one place this package decides whether a child —
// an ffprobe or ffmpeg run, or a self-check standing in for one — is exec'd
// directly or through internal/memlimit's re-exec trampoline, and how a failed
// exit is read once it was (#805). Every exec site, every check for Dispatch's
// own failure exit and every "is a ceiling in force?" question — Prober.output
// reading an ffprobe ENOMEM as the ceiling's included (#838) — goes through it,
// so a self-check that must exec exactly as a real probe did
// (checkProbeDescriptor confirming Probe, #788) cannot drift from that probe's
// own exec by a hand-copied condition falling out of step. A site that execs
// directly still goes through it, as the zero value (see builder, #865);
// runSelfCheck is the one deliberate exception, and its comment says why.
//
// Prober, Thumbnailer and SubtitleConverter each hold one in their trampoline
// field, exactly as armTrampolineSelf returned it at construction:
// resolveTrampolineSelf sets self and limit together, and armTrampolineSelf
// adds nproc only to an armed one, so none of the three can be set apart.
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
	// nproc is the RLIMIT_NPROC cap memlimit.Dispatch applies with the
	// ceiling: childProcessCap for a child run under a configured identity,
	// zero otherwise (armTrampolineSelf, #1237). Ignored when limit is zero.
	nproc uint64
}

// childProcessCap is the RLIMIT_NPROC cap, soft and hard, every trampolined
// child run under a pool uid gets (#1237), so a leftover that forks toward
// pid_max is stopped at this many tasks of its uid, threads included. ffmpeg's
// own threads stay far below it on the 4-core Pi the add-on ships to.
//
// INVARIANT: counted per uid, not per child: with Identity.UIDCount 0 or 1 every
// concurrent child shares one uid and with it these 1024 tasks. When leftovers
// hold so many that a new child would have no room, the trampoline refuses to
// exec it, and failed reports that as the trampoline's own failure (#1249).
// So this cap must stay far above memlimit's 32-task reserve, or every child
// would be refused.
// ADR 0033 states this value; changing it amends that decision.
const childProcessCap uint64 = 1024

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
	return t.self, memlimit.Args(t.limit, t.nproc, binary, args)
}

// builder returns the program-and-argv builder an exec site hands its
// operand to once attachDescriptor has said which /dev/fd/N the child's file
// landed on: buildArgs makes binary's own argv around that operand, and t.wrap
// decides what is actually exec'd. It is the one shape every descriptor-taking
// exec site in this package builds through — runCaptured for every real probe
// (Prober.run), extraction and conversion (runFFmpeg), and
// runDescriptorSelfCheck's three callers — so a site that execs directly says
// so by passing the zero trampoline rather than by skipping wrap (#865).
//
// The returned closure calls buildArgs exactly once per call, with the operand
// it was given, and caches nothing.
//
//	build := trampoline{}.builder("/usr/bin/ffmpeg", func(operand string) []string {
//		return []string{"-i", operand}
//	})
//	program, argv := build("/dev/fd/3")
//	// program == "/usr/bin/ffmpeg", argv == []string{"-i", "/dev/fd/3"}
func (t trampoline) builder(binary string, buildArgs func(operand string) []string) func(operand string) (program string, argv []string) {
	return func(operand string) (string, []string) {
		return t.wrap(binary, buildArgs(operand))
	}
}

// failed reports whether exitCode is the trampoline's own failure — the
// ceiling or process cap could not be applied, the cap left the real binary
// no room among its uid's tasks (#1249), or the real binary could not be
// exec'd — rather than the real binary's answer. memlimit.Dispatch exits
// positive on purpose for both, so read as an ordinary non-zero exit it would
// blame the file being probed or extracted for a fact about the machine.
//
// Always false when t is not armed: no trampoline ran, so every exit code is
// the real binary's own, even one that happens to equal Dispatch's.
func (t trampoline) failed(exitCode int) bool {
	return t.armed() && memlimit.Failed(exitCode)
}

// failure turns an exit code failed recognises into the error a caller
// returns for it, and returns nil for every other code: sentinel itself
// (ErrProbeMemoryLimitFailed or ErrExtractMemoryLimitFailed) for a ceiling or
// cap that could not be applied or a binary that could not be exec'd, and for
// a spent task budget (#1249) sentinel wrapped with a message naming the
// budget and t.nproc, so an operator can tell leftover tasks of the child uid
// from a deployment fault (#1257). errors.Is(err, sentinel) holds either way,
// so every caller that classifies on the sentinel is unaffected; nothing
// should compare it with ==.
//
// The budget is named only when t carries a process cap: Dispatch checks no
// budget without one, so a 72 then cannot be the spent budget's, and the bare
// sentinel makes no claim about it.
func (t trampoline) failure(exitCode int, sentinel error) error {
	if !t.failed(exitCode) {
		return nil
	}
	if t.nproc > 0 && memlimit.ProcessBudgetExhausted(exitCode) {
		// t.nproc is the cap asked for. Dispatch checks the budget against it
		// clamped to the inherited soft RLIMIT_NPROC (memlimit's nprocSoftCap),
		// which may be lower, so the message says "requested".
		return fmt.Errorf("%w: the child uid's process budget is spent: other tasks of that uid "+
			"leave the binary too little room under its requested RLIMIT_NPROC cap of %d", sentinel, t.nproc)
	}
	return sentinel
}
