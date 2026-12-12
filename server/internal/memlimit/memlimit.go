// Package memlimit bounds the total virtual memory one child process — an
// ffprobe or ffmpeg this server forks — may use, by re-executing the calling
// binary as a trampoline that applies an RLIMIT_AS ceiling to itself before
// replacing its own process image with the real target.
//
// # Why a trampoline
//
// Go's os/exec carries no hook for a syscall between fork and exec: Cmd's
// SysProcAttr has no rlimit field on any platform (checked against the
// standard library's source directly), and the two Linux-only alternatives —
// a cgroup memory.max applied through Cmd.SysProcAttr's cgroup-FD fields, or
// a container-level limit imposed by whatever runs the add-on — are either
// unbuilt or unverifiable from this codebase: cgroup v2 needs a pre-created
// cgroup this package cannot assume exists, and the add-on image in
// deploy/addon/ sets no container-level limit, so there is none to rely on.
//
// A re-exec sidesteps both problems. RLIMIT_AS is set with the plain standard
// library — syscall.Setrlimit, syscall.Rlimit and syscall.RLIMIT_AS are all
// portable across the platforms this matters for — and rlimits are inherited
// across exec(2) by design, which is the entire mechanism the classic
// "ulimit -v N; exec real-program" shell idiom relies on. This package is
// that idiom without a shell: the calling binary re-execs itself with a
// sentinel argv recognisable by Dispatch, which sets the limit on itself and
// then replaces its own image with the real target — same PID throughout, so
// nothing about os/exec's own cancellation or output plumbing changes on the
// caller's side of the fork.
//
// The re-exec has a cost, and it is accepted. The trampoline inherits the
// server's own RLIMIT_AS and has to boot a whole Go runtime under it before
// it can lower the limit, so a server limit has to leave room for that second
// boot (deploy/addon/README.md, "Sizing an address-space limit"). Replacing
// the trampoline with util-linux prlimit, a shell's ulimit, or a small C
// helper was considered and rejected in
// docs/decisions/0035-keep-the-memlimit-trampoline-in-go.md: the first two
// break Failed's exit-code contract, and the third adds a second toolchain.
// Saving that boot is only worth it for a server limit below 1 GiB, and such
// a limit saves no resident memory.
//
// # What was verified before this shipped
//
// RLIMIT_AS is not settable on darwin — syscall.Setrlimit(RLIMIT_AS, ...)
// returns EINVAL there, confirmed directly, which is why Dispatch enforces
// only on GOOS "linux" and proceeds unbounded everywhere else: a developer's
// darwin machine keeps working exactly as before, and the Pi the add-on ships
// to is linux/arm64. On real linux/arm64 (verified with Docker, since this
// package was written on a darwin host), the limit is correctly inherited
// across an exec into a genuinely different binary — not merely by a process
// that continues running — and a libc malloc-based allocator (the pattern
// ffmpeg's own allocator uses) degrades gracefully under the ceiling: malloc
// returns NULL, the caller reports its own failure and exits with an ordinary
// non-zero status, not a signal.
//
// That refusal shape is not, on its own, enough to make internal/media treat
// it as a fact about the file. Dispatch's own failures — the ceiling could
// not be applied, or the real target could not be started at all — also exit
// with an ordinary positive status, because a signal-based failure here would
// abort the whole scan root over what may be nothing but a stale binary path.
// Positive alone is not distinguishing, so internal/media does not classify
// on exit code shape alone: it asks Failed, below, and treats a match as a
// fact about the machine rather than about the file it was probing.
//
// # No new privileges, for trampolined children only
//
// On linux, Dispatch also sets no_new_privs right before its execve (#959),
// so a target can never gain privileges through a setuid, setgid or
// file-capability binary, including one on a runtime mount such as /media or
// /share, which the add-on image's own setuid strip (#778) does not reach. Go's
// SysProcAttr has no field for the bit, so only the trampoline can set it. A
// child started without the trampoline does not get it: an internal/media run
// with MemoryLimit 0, any run on a non-linux host, and a run whose trampoline
// is degraded. Every child the shipped configuration starts goes through the
// trampoline.
//
// # A process cap, for pool-uid children only
//
// On linux, Dispatch also lowers RLIMIT_NPROC, soft and hard, to the nproc
// Args encoded (#1237), so a target running under one of internal/media's pool
// uids cannot fork toward pid_max and leave the release scan of that uid more
// processes than it can check. The server cannot set it for the child: prlimit
// on a process that has dropped to another uid needs CAP_SYS_RESOURCE, which a
// default root container lacks. A zero nproc leaves the limit alone, and
// internal/media passes one only for a child it runs under a configured
// identity: RLIMIT_NPROC counts every task of the real uid, so on a child
// sharing the server's own uid it would count everything else that user runs.
// The same children that go without no_new_privs go without the cap.
//
// Before lowering the cap, Dispatch checks that it leaves room for the target
// (#1249). When every child shares one uid, a child an exploited file took over
// can leave detached tasks behind that hold most of the cap, and every later
// target would then fail its first thread or fork with EAGAIN and exit as if
// it were refusing the file. So Dispatch counts, from /proc, the tasks other
// processes of its real uid already hold. If the cap leaves fewer than
// targetTaskReserve, it exits with exitProcessBudgetExhausted, which Failed
// recognises, instead of exec'ing. A pool uid is proven empty before reuse
// and always passes. A root trampoline skips the check, as the kernel skips
// the limit.
//
// # Two callers, one seam
//
// cmd/mediaserver's main calls Dispatch as its first statement, before
// applying the process umask, for the same reason the umask lives there
// rather than in a package under internal/: only the entry point owns the
// process. (The stream-signing key is provisioned in cmd/mediaserver too, but
// on a different argument — see that package's own comment; a bound on this
// process's memory and a floor on file permissions are both properties of
// the process, where the key is a policy choice about what to warn a
// household about.) internal/media's own TestMain calls Dispatch too, for the
// same reason on the test side: go test's own binary is what os.Executable()
// resolves to inside a test, so proving the mechanism against a real ffprobe
// needs the test binary to answer the sentinel the same way mediaserver does.
//
// # Race builds run without the address-space ceiling
//
// Inside a test the trampoline is the test binary itself, so under
// `go test -race` it is race-instrumented. Dispatch allocates nothing between
// lowering RLIMIT_AS and the execve, but the race runtime sometimes fails an
// allocation of its own in that window (which one is not pinned down: the
// instrumentation, a background worker), dying as `fatal error: runtime:
// cannot allocate memory` before the target ever starts: one run in 150 of the self-check scenarios on linux/arm64, and a
// different internal/media, scanner or cmd/mediaserver test failing
// `make test-race` in CI each time (#17). So when RaceBuild is set, Dispatch
// skips that one Setrlimit and still does everything else: the task budget,
// the RLIMIT_NPROC cap, no_new_privs and the raw execve. The tests that
// assert the ceiling really bounds ffprobe or ffmpeg skip under -race and run
// in `make test`. The shipped binary is never race-built; mediaserver warns at
// startup if one is.
//
// # Two gaps against syscall.Exec, accepted rather than open
//
// Dispatch's linux path (below) ends in a raw execve rather than a call to
// the standard library's syscall.Exec, and that raw call knowingly forgoes
// two things syscall.Exec would otherwise do on its own. Both were flagged
// during #212's review and investigated again for #218; this section is
// that investigation's conclusion, not a placeholder for one — the two gaps
// are permanently accepted for Dispatch's actual call site, not left open.
//
// Using syscall.Exec itself was the first thing checked, since it would
// close both for free if it worked. It does not: syscall.Exec converts its
// three string arguments to raw pointers internally, and that conversion
// allocates. Dispatch does the equivalent conversion before calling
// Setrlimit specifically so nothing below the ceiling can allocate — see the
// comment at that conversion, in Dispatch itself — and calling syscall.Exec
// after Setrlimit would redo the conversion on the wrong side of that line,
// turning an ordinary exec failure into a fatal runtime error the moment the
// ceiling is tight enough to matter. That is a worse failure than either gap
// below, so the raw call stays.
//
// The first gap is runtime_BeforeExec/AfterExec's execLock (see
// golang.org/issue/19546), which serialises an exec against a concurrent
// OS-thread creation elsewhere in the runtime. Dispatch cannot take it:
// runtime exposes it to syscall alone, through a //go:linkname push that
// names "syscall" as the only permitted puller (verified directly against
// runtime/proc.go), and reaching it anyway would mean this package's own
// pull-side linkname onto unexported runtime state — a dependency on
// internals the Go project has deliberately not extended past syscall,
// unstable across toolchains, and a pattern nothing else in this codebase
// uses. runtime.LockOSThread(), the fix the shape of this problem suggests,
// is not a substitute: it pins the calling goroutine to its OS thread so a
// preemption cannot move it mid-sequence, but it never touches execLock and
// so places no obstacle in front of another M's newosproc — adopting it
// would read as having closed the gap while closing nothing. What actually
// bounds the risk is the call site instead: Dispatch runs as literally the
// first statement of a freshly re-exec'd, single-purpose child's main (see
// cmd/mediaserver's own comment on that call) or TestMain, before any
// goroutine of this program's own has run, let alone started a new OS
// thread — the only thread creation racing Dispatch's own window is
// whatever the Go runtime does on its own initiative (sysmon, a GC worker),
// the same exposure any other very-early-main exec would carry, trampoline
// or not.
//
// The second gap is restoring RLIMIT_NOFILE to what it was before the
// syscall package's own init() raised it (syscall/rlimit.go, upstream).
// That original value lives only in an unexported package variable
// (origRlimitNofile) syscall.Exec reads directly; nothing outside syscall
// can read it back without the same unowned linkname reliance rejected
// above, and Dispatch cannot recompute it either, because by the time
// Dispatch runs this process's own init has already overwritten the soft
// limit it would need to report. The practical exposure is smaller than
// that sounds: os/exec's own child-launch path restores RLIMIT_NOFILE to
// the ultimate ancestor's pre-raise value for every child it forks and
// execs, including the trampoline itself, unrelated to this package — so
// the trampoline's own init() re-raises from the true original, and it is
// only that re-raise, several exec hops closer than it looks, that
// Dispatch's raw execve leaves unwound. The real target inherits a wider
// soft file-descriptor ceiling than its own parent got natively — a
// resource-accounting nuance, still capped by its own hard limit either
// way, for a probe or extract child that opens a handful of files.
package memlimit

import (
	"os"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"
)

// sentinel marks a trampoline invocation. It is deliberately unmistakable —
// no real filename or flag collides with it — because Dispatch's entire
// safety property rests on never firing for an ordinary argv.
const sentinel = "__mediaserver_memlimit_trampoline__"

// The positions of the trampoline argv's fixed header, shared by Args, which
// writes it, and Dispatch, which reads it back (#1252): a layout change made on
// one side only would hand Dispatch a limit as a binary path, or the reverse.
// The target's own argv follows the header, from argBinary on, since the binary
// is also the target's argv[0].
const (
	// argSentinel is where sentinel sits, marking a trampoline invocation.
	argSentinel = iota
	// argLimit is where the RLIMIT_AS ceiling sits, in decimal bytes.
	argLimit
	// argNproc is where the RLIMIT_NPROC cap sits, in decimal; 0 means none.
	argNproc
	// argBinary is where the resolved target binary sits, and where the
	// target's own argv starts.
	argBinary
	// argvHeaderLen is how many elements the header holds: the shortest argv
	// Dispatch accepts as a trampoline invocation.
	argvHeaderLen
)

// exitSetrlimitFailed and exitExecFailed are the statuses Dispatch exits with
// when the trampoline itself cannot do its job — a sentinel argv too short to
// carry a limit, a cap and a binary, an unparseable limit or cap, a ceiling or
// process cap the kernel would not apply, or a target that could not be
// started.
// Both are ordinary, positive exit codes, on purpose: a signal-shaped failure
// here would abort the whole scan root over what may be nothing but a stale
// binary path, and a positive one at least reaches internal/media as
// something Failed can recognise and treat as a machine fact rather than a
// verdict on the file that was being probed. See Failed's own comment for
// what a caller has to do with that distinction — a positive exit alone is
// not enough, because the real ffprobe or ffmpeg also exits positive on an
// ordinary refusal.
// 70 and 71 were picked from the sysexits.h range (EX_SOFTWARE, EX_OSERR)
// rather than from ffmpeg's own space, because a collision would be read the
// expensive way round: a real refusal landing on one of these would be taken
// for a machine fault and abort the whole scan root. ffprobe exits 0 or 1 and
// nothing else. ffmpeg can exit with an AVERROR, which the kernel truncates to
// the low byte of a negative number — an AVERROR(errno) therefore arrives as
// 256 minus that errno, which would need errno 186 or 185 to collide where
// linux defines nothing above 133, and an FFERRTAG arrives as the two's
// complement of the tag's own leading byte, which is 0xF8 or an ASCII letter
// for every tag libavutil defines and so never the 0xBA or 0xB9 a collision
// would take.
const (
	exitSetrlimitFailed = 70
	exitExecFailed      = 71
)

// targetEnv is the whole environment Dispatch hands the real target: one
// variable, never anything this process inherited (see Dispatch).
//
// MALLOC_ARENA_MAX=1 keeps glibc to its main malloc arena (#1555). glibc gives
// each thread that allocates concurrently an arena of its own, and each arena
// reserves up to 64 MiB of address space on a 64-bit build however little of
// it is used. ffmpeg 7's command line runs the demuxer, decoder, filtergraph
// and muxer on threads of their own, so under the RLIMIT_AS ceiling this
// package applies those reservations, not memory used, decided whether a run
// fitted: extracting a frame of 4K HEVC needed 616 MiB on Debian trixie's
// ffmpeg 7.1 and 360 MiB with this one arena, while its peak resident set
// stayed at 95 MiB either way (deploy/addon/README.md, "The ffmpeg build").
// One arena costs lock contention between those threads, which is nothing
// next to decoding one frame. On ffmpeg 5.1, whose command line is single
// threaded, and on a libc that is not glibc, the variable changes nothing.
//
// INVARIANT: no LANG, LC_* or LANGUAGE here. internal/media's
// descriptorOpenFailed matches strerror's untranslated English in the
// target's stderr.
var targetEnv = []string{"MALLOC_ARENA_MAX=1"}

// exitProcessBudgetExhausted is the status Dispatch exits with, on linux, when
// the process cap it is about to apply leaves the target fewer than
// targetTaskReserve tasks because other processes of the same real uid already
// hold the rest (#1249) — a leftover of an earlier child, when every child
// shares one uid. Exec'ing anyway would start a target whose first thread or
// fork fails with EAGAIN, and whose positive exit would blame the file. It is
// a fact about the machine, so Failed recognises it like the two above.
// 72 is clear of ffmpeg's codes on the same reckoning: an AVERROR(errno) would
// need errno 184, and an FFERRTAG lands on 8 or in 134–191.
const exitProcessBudgetExhausted = 72

// Failed reports whether exitCode is one Dispatch's own failure paths
// produce, as opposed to one the real target — ffprobe or ffmpeg — exited
// with on its own account.
//
// A caller that ran a probe or extraction through Args must check this
// before building a per-file verdict from the exit status: Dispatch fails
// with an ordinary positive code precisely so a caller does not have to tell
// a signal apart from an exit (see the package comment), but that also means
// a positive code alone does not say which side produced it. internal/media
// checks Failed and, when it matches, reports a fact about the machine — the
// same disposition an unreadable trampoline binary or a wedged mount already
// gets — rather than dropping the title the file would otherwise have become.
//
// An exhausted task budget (exitProcessBudgetExhausted) is one of those codes
// too: the target was never exec'd, because the machine had no room for it.
func Failed(exitCode int) bool {
	switch exitCode {
	case exitSetrlimitFailed, exitExecFailed, exitProcessBudgetExhausted:
		return true
	}
	return false
}

// ProcessBudgetExhausted reports whether exitCode is the one Dispatch exits
// with when the process cap it was about to apply left the target no room among
// the tasks its real uid already holds (#1249), rather than any other of
// Failed's codes. It implies Failed, and like Failed it only means that when the
// child really ran through the trampoline.
//
// A caller that already classified the exit as Failed asks this to say which
// machine fact it hit (#1257): a spent task budget points an operator at
// leftover processes of the child uid, where a refused ceiling or an
// unstartable binary points at the deployment.
func ProcessBudgetExhausted(exitCode int) bool {
	return exitCode == exitProcessBudgetExhausted
}

// Args builds the argv a caller passes to exec.CommandContext in place of
// binary and args directly, so that the process started is the trampoline
// rather than the real target:
//
//	cmd := exec.CommandContext(ctx, self, memlimit.Args(limitBytes, nproc, binary, args)...)
//
// self must be the calling program's own executable, and must itself call
// Dispatch with the arguments it was started with. On linux that is
// "/proc/self/exe" rather than a path resolved once and cached: the kernel
// re-resolves that symlink on every open, so an add-on upgrade replacing the
// binary in place cannot leave every later exec pointing at a deleted inode.
// os.Executable() is the fallback everywhere else; internal/media's
// resolveTrampolineSelf is the pattern to copy.
//
// binary must already be a resolved path: Dispatch hands it to the kernel
// directly, which does no PATH search and cannot run a shell builtin.
//
// limitBytes is the RLIMIT_AS ceiling in bytes. Zero is a caller error — on
// linux it makes the eventual exec fail outright, since no process can run
// inside a zero-byte address space — and Args does not itself validate that,
// because the zero case belongs to whoever decides whether the trampoline is
// used at all; see internal/media's Options.MemoryLimit.
//
// nproc is the RLIMIT_NPROC cap, soft and hard, Dispatch applies on linux
// before the exec; zero leaves RLIMIT_NPROC as inherited. See "A process cap,
// for pool-uid children only" in the package comment for who should pass one.
func Args(limitBytes, nproc uint64, binary string, args []string) []string {
	var header [argvHeaderLen]string
	header[argSentinel] = sentinel
	header[argLimit] = strconv.FormatUint(limitBytes, 10)
	header[argNproc] = strconv.FormatUint(nproc, 10)
	header[argBinary] = binary
	out := make([]string, 0, argvHeaderLen+len(args))
	out = append(out, header[:]...)
	return append(out, args...)
}

// clampRequestedLimit narrows a requested limit on one resource to whatever
// this process already runs under for it, returning the (soft, hard) pair the
// Setrlimit should actually be asked to set — never requested itself
// unclamped, when curSoft or curHard already reads tighter. clampedRlimit is
// its one caller outside tests: Dispatch's RLIMIT_AS ceiling and setNprocCap's
// RLIMIT_NPROC cap both go through it (#1250).
//
// curSoft and curHard are this process's own Cur and Max, exactly as
// syscall.Getrlimit already read them for the resource; requested is the
// limit Args encoded, unclamped. The two clamp for different reasons. hard is
// bounded by curHard because an unprivileged process may lower a hard limit
// but never raise it again, so asking to raise it would fail the whole
// trampoline with EPERM the moment this process already runs under a
// stricter one — for RLIMIT_AS a unit file's LimitAS=, a container's
// --memory-swap, or a future cgroup limit of exactly the kind the package
// comment says may arrive later. soft is bounded by curSoft on a different
// reason: an operator who already runs this process under a tighter Cur (a
// unit file's LimitAS= with no matching hard limit, say) made that limit
// deliberately, and Setrlimit would otherwise happily raise it back to
// requested without complaint, since raising Cur below Max needs no
// privilege at all — this is the bug #212's review caught and fixed, and the
// reason this arithmetic is pulled out into its own tested function rather
// than left inline in Dispatch.
//
// The two clamps run independently, against different operands, so a soft
// value already at or below its own clamp can still end up above hard once
// hard has been narrowed further — soft is bounded by the final hard as
// well, since Setrlimit rejects Cur > Max with EINVAL outright and
// Dispatch cannot rely on the kernel's own Cur <= Max invariant alone to
// keep the pair valid after two independent narrowings.
//
// RLIM_INFINITY is ^uint64(0) (syscall.Rlimit's Cur and Max are both
// uint64), so an unbounded curSoft or curHard sorts above any requested
// value and these unsigned compares need no special case for it.
func clampRequestedLimit(requested, curSoft, curHard uint64) (soft, hard uint64) {
	hard = min(requested, curHard)
	soft = min(requested, curSoft, hard)
	return soft, hard
}

// clampedRlimit returns the limit setClampedLimit asks the kernel for:
// requested as soft and hard, each narrowed by clampRequestedLimit to what
// this process already runs under for resource. Max as well as Cur, because
// rlimits survive exec: lowering the hard limit too denies the exec'd target
// the right to raise its own limit back. A Getrlimit error leaves requested
// unclamped rather than failing: the Setrlimit that follows then either
// succeeds or returns EPERM, which the caller already treats as a failure.
//
// Raw Getrlimit on a stack value, allocating nothing, so Dispatch can call it
// on its no-allocation path.
func clampedRlimit(resource int, requested uint64) syscall.Rlimit {
	rlim := syscall.Rlimit{Cur: requested, Max: requested}
	var current syscall.Rlimit
	if syscall.Getrlimit(resource, &current) == nil {
		rlim.Cur, rlim.Max = clampRequestedLimit(requested, current.Cur, current.Max)
	}
	return rlim
}

// setClampedLimit lowers this process's limit on resource to requested, soft
// and hard, clamped to what it already runs under (clampedRlimit): the one
// Getrlimit, clamp, Setrlimit sequence Dispatch's RLIMIT_AS ceiling and
// setNprocCap's RLIMIT_NPROC cap share (#1250). Allocates nothing.
func setClampedLimit(resource int, requested uint64) error {
	rlim := clampedRlimit(resource, requested)
	return syscall.Setrlimit(resource, &rlim)
}

// Dispatch inspects args — a caller passes os.Args[1:] or the test
// equivalent — and, if it is a trampoline invocation built by Args, applies
// the encoded RLIMIT_AS ceiling to the current process (on linux only; see
// the package comment) and replaces the process image with the real target.
// A nonzero nproc in the invocation also lowers RLIMIT_NPROC on linux (see
// setNprocCap), after checking that the cap leaves the target room
// (checkTaskBudget). It never returns on that path: either the exec succeeds,
// in which case this process is no longer running Go code, or it does not, in
// which case Dispatch exits with exitSetrlimitFailed, exitExecFailed or
// exitProcessBudgetExhausted — see Failed for what a caller must do with those.
//
// The ceiling actually applied is the lower of limitBytes and whatever this
// process already runs under — a unit file's LimitAS=, a container's own
// bound — soft and hard each clamped against their own counterpart; see
// clampRequestedLimit, which does that clamping and owns the reasoning for
// why each side clamps against what it does. A process whose own limits
// cannot be read is the one case neither clamp covers: limitBytes is then
// asked for as encoded, and a hard limit already below it fails the
// trampoline with exitSetrlimitFailed rather than leaving the child
// unbounded.
//
// So a caller cannot assume the child got exactly what Args encoded; it can
// assume the child got no more than that.
//
// When args is not a trampoline invocation — it is empty, or its first element
// is not exactly the sentinel — Dispatch returns immediately and does nothing,
// which is what makes it safe to call unconditionally as the first statement
// of main or TestMain regardless of how the program was actually started. An
// argv that does open with the sentinel but is too short to carry a limit, a
// cap and a binary exits exitSetrlimitFailed instead of returning, the same
// status an unparseable limit or cap gets.
//
// Dispatch writes nothing to stdout or stderr on any path — those file
// descriptors are inherited from the parent's exec.Cmd, the same pipe
// internal/media's cappedBuffer captures as the real binary's own
// diagnostics — and it hands the real target targetEnv as its whole
// environment unconditionally, nothing this process inherited, matching
// internal/media's own cmd.Env = []string{} on the hop that spawns the
// trampoline in the first place: the stream-signing key arrives through the
// environment precisely so a command line staying world-readable does not
// leak it, and nothing in this package's own argv — a limit, a resolved path,
// the file being probed — is a secret. targetEnv's one variable, an arena cap
// for glibc's malloc, is there because the ceiling counts reserved address
// space (#1555).
func Dispatch(args []string) {
	if len(args) == 0 || args[argSentinel] != sentinel {
		return
	}
	// INVARIANT: nothing below may print. fds 1 and 2 are the parent's exec.Cmd
	// pipes, read as ffprobe's own JSON and diagnostics — a debug line here
	// corrupts a probe rather than explaining it.
	// A sentinel argv too short to carry a limit, a cap and a binary is a
	// trampoline invocation gone wrong, not an ordinary one (#1248): falling
	// through would run the program itself, whose own refusal a caller would
	// read as the target's verdict on the file rather than as Failed.
	if len(args) < argvHeaderLen {
		os.Exit(exitSetrlimitFailed)
	}
	// Fatal even off linux, where no ceiling would ever be applied: an argv
	// this package did not build is not one to exec blindly.
	limitBytes, err := strconv.ParseUint(args[argLimit], 10, 64)
	if err != nil {
		os.Exit(exitSetrlimitFailed)
	}
	nproc, err := strconv.ParseUint(args[argNproc], 10, 64)
	if err != nil {
		os.Exit(exitSetrlimitFailed)
	}
	binary := args[argBinary]
	// argv[0] is the program name. Unlike exec.Command, the raw exec below
	// prepends nothing, so the target has to repeat at the head of its own
	// argv — which args[argBinary:] already is, since args[argBinary] is binary
	// itself.
	execArgs := args[argBinary:]

	// Every conversion syscall.Exec would otherwise do internally happens
	// here, before the limit is applied, and nothing below this point may
	// allocate. A Go process's own reserved address space is already well
	// above any ceiling this package would ever be asked to apply, so
	// Setrlimit succeeds and leaves the runtime instantly over its own
	// budget — any further allocation this process makes, including the ones
	// syscall.Exec would make on the caller's behalf, fails as a fatal
	// runtime error rather than as the ordinary exec failure this function
	// promises. Converting first and calling the syscall directly closes
	// that window rather than merely narrowing it.
	argv0, err := syscall.BytePtrFromString(binary)
	if err != nil {
		os.Exit(exitExecFailed)
	}
	argvp, err := syscall.SlicePtrFromStrings(execArgs)
	if err != nil {
		os.Exit(exitExecFailed)
	}
	// SlicePtrFromStrings returns len+1 entries, the last execve's NULL
	// terminator, so &envvp[0] below points at a terminated environment.
	envvp, err := syscall.SlicePtrFromStrings(targetEnv)
	if err != nil {
		os.Exit(exitExecFailed)
	}

	if runtime.GOOS == "linux" {
		// no_new_privs, set below, is a per-thread attribute, so this goroutine
		// must stay on the thread that gets it until the execve (#959). This is
		// not the execLock gap the package comment describes; it closes nothing
		// there.
		runtime.LockOSThread()
		// The task budget before the cap (#1249): with every child sharing one
		// uid, a leftover may already hold most of the cap, and a target exec'd
		// into what is left fails its first thread or fork with EAGAIN and
		// exits as if refusing the file. Checked before setNprocCap lowers the
		// limit, so its /proc scan can still start a thread if the runtime
		// wants one, and before the RLIMIT_AS ceiling, since it allocates; it
		// ends with a GC, so nothing after it allocates.
		checkTaskBudget(nproc)
		// The process cap next (#1237): it allocates nothing either, but the
		// order keeps every Setrlimit ahead of the one that leaves the runtime
		// over its own budget.
		if nproc > 0 && setNprocCap(nproc) != nil {
			os.Exit(exitSetrlimitFailed)
		}
		// The ceiling, soft and hard, never raising an existing hard limit: an
		// unprivileged process may lower RLIMIT_AS but never raise it again, so
		// asking for limitBytes unconditionally would fail with EPERM the
		// moment this process already runs under a stricter ceiling — a unit
		// file's LimitAS=, a container's --memory-swap, or a future cgroup limit
		// of exactly the kind this package's own comment says may arrive later.
		// setClampedLimit reads the current limit first and clamps
		// (clampRequestedLimit) rather than assume nothing tighter is set.
		//
		// A race build skips the ceiling (#17): its runtime cannot survive
		// the window below under it. See the package comment's "Race builds
		// run without the address-space ceiling".
		if !RaceBuild && setClampedLimit(syscall.RLIMIT_AS, limitBytes) != nil {
			os.Exit(exitSetrlimitFailed)
		}
		// From here on, nothing may run that could allocate: raw execve
		// rather than syscall.Exec, which would redo the conversions above
		// and reintroduce exactly the window this sequencing exists to
		// close. RawSyscall is the correct call on linux specifically — the
		// standard library's own syscall.Exec uses it there too, and reaches
		// for a libc-mediated form instead on darwin and the other platforms
		// this branch never runs on.
		//
		// Two things syscall.Exec also does are knowingly skipped here:
		// runtime_BeforeExec/AfterExec's execLock, and the syscall
		// package's own init() restoring RLIMIT_NOFILE to what it was
		// before Go raised it at process start. Both live behind
		// unexported stdlib symbols this package cannot reach, and both
		// are permanently accepted for Dispatch's call site rather than
		// left as open work — see the package comment's "Two gaps
		// against syscall.Exec" section for why each is closed out this
		// way instead of fixed.
		//
		// no_new_privs goes on immediately before the execve (#959), so the
		// target can never gain privileges through a setuid, setgid or
		// file-capability binary on a runtime mount. A failed prctl is a
		// target this process will not start, like a failed execve.
		if setNoNewPrivs() != 0 {
			os.Exit(exitExecFailed)
		}
		//nolint:gosec // execve needs raw pointers to the argv and envp arrays built above; see the comment for why syscall.Exec is not used
		_, _, errno := syscall.RawSyscall(syscall.SYS_EXECVE,
			uintptr(unsafe.Pointer(argv0)),
			uintptr(unsafe.Pointer(&argvp[0])),
			uintptr(unsafe.Pointer(&envvp[0])))
		if errno != 0 {
			os.Exit(exitExecFailed)
		}
		// unreachable: a successful execve replaces this process image.
	}

	// Every other GOOS proceeds unbounded rather than failing: RLIMIT_AS is
	// not settable on darwin (verified — Setrlimit returns EINVAL there), and
	// failing a developer's local probe over a bound that only the deployment
	// target can enforce would make the package a liability off linux rather
	// than a no-op. No ceiling is applied on this path, so the allocation
	// window above does not apply either — the ordinary library call is fine.
	if err := syscall.Exec(binary, execArgs, targetEnv); err != nil { //nolint:gosec // execs this process's own command line, which internal/media's trampoline builds; whoever sets it could run the program directly, and no shell runs
		os.Exit(exitExecFailed)
	}
	// unreachable: syscall.Exec replaces this process image on success.
}
