package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// Identity is the uid and gid every ffprobe and ffmpeg this package starts runs
// as, the memlimit trampoline in front of them included (#717). The server that
// sets it stays root; only the children drop, so a decoder exploit in a crafted
// file lands in a process that cannot read the admin token or the
// stream-signing key under the data directory.
//
// What the children still need is the file. Each one reads it through
// /dev/fd/N, and on linux opening that path re-checks the inode's own mode
// against the child's identity, the descriptor this process already holds
// notwithstanding. So Probe checks a library file's mode against this
// identity before it forks, for every uid of its range (#1158), and refuses one
// the identity cannot read with ErrNotReadableByChild: a fact about that file, which the scanner reports
// against it, rather than the unusable descriptor ffprobe would otherwise
// report and the scanner would stop the whole root for (#780).
type Identity struct {
	// UID is the child's user id.
	UID uint32
	// GID is the child's group id. The child gets no supplementary groups.
	GID uint32
	// UIDCount is how many consecutive uids, from UID on, children may run
	// as (#1111): each run leases one of UID … UID+UIDCount-1 from the
	// process-wide childUIDs pool, so two children running at once never share
	// a uid. 0 or 1 means the single UID, shared by every run, as before. GID
	// is shared across the range.
	UIDCount uint32
}

// childCmd builds the *exec.Cmd for every child this package starts: an
// exec.CommandContext of binary and args with an empty environment, and, when
// runAs is set, a Credential that runs the child as that identity with no
// supplementary groups.
//
// One builder so no exec site can forget either half. The environment is
// emptied because the stream-signing key may arrive as
// MEDIAPLAYER_STREAMING_SIGNING_KEY, and the one process here that parses bytes
// nobody in this repository wrote must not inherit it; ffprobe and ffmpeg need
// nothing from it, since binary is already an absolute path. Groups is an
// explicit empty slice to say what is meant: on linux the fork calls
// setgroups(len(Groups)) for any Credential without NoSetGroups, so even nil
// would leave the child with none of the supplementary groups it would
// otherwise inherit from this process; the empty slice states that rather
// than relying on it. A nil runAs leaves the Credential nil rather than asking
// for 0/0, because setting any Credential calls setgroups, which a non-root
// server may not.
//
// Every child also leads a process group of its own (Setpgid), so a descendant
// an exploited child forked can die with it (#779). Its Cancel kills only the
// leader; the group kill belongs to runChild, which makes it once the leader
// has exited, cancelled or not, and on linux before the leader is reaped
// (#999). A command started any other way gets no group kill at all, and on
// linux, once the sweep is on, the next run to finish kills it outright. A
// descendant that leaves the group with setsid or setpgid escapes the group
// kill; on linux, once the server has called EnableDescendantSweep, runChild's
// finishChild kills and reaps it after the run instead (#962).
//
// A leader-only Cancel has a price when the leader is stuck in uninterruptible
// (not killable) sleep, on a read from a wedged NAS for instance: SIGKILL takes
// effect only once that sleep ends, so the group's other members keep running
// until the leader actually exits, where a group-wide Cancel would have
// stopped them at once (#1079). For that long they can reach the next child
// started under the same identity, the #779 exposure. On linux runChild closes
// it: armGroupCancel replaces this Cancel with one that also kills the group
// while reapGate proves -pid still names it (#1087). Everywhere else, and for
// a command not run through runChild, the leader-only Cancel stays and the
// exposure is accepted: signalling -pid from it would reopen #999's race with
// a concurrent reap, runChild still kills the members once the leader exits,
// and the stuck leader already blocks runChild, and with it whatever slot its
// caller holds.
func childCmd(ctx context.Context, binary string, args []string, runAs *Identity) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...) //nolint:gosec // binary is ffprobe/ffmpeg as exec.LookPath resolved it at construction, or this executable as the trampoline; args are fixed flags and a /dev/fd operand, never a library path, and no shell runs
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if runAs != nil {
		cmd.SysProcAttr.Credential = &syscall.Credential{
			Uid: runAs.UID,
			Gid: runAs.GID,
			// readableBy compares Identity.GID alone because of this empty
			// list; granting supplementary groups here would make Probe refuse
			// files the child could in fact read (#780).
			Groups: []uint32{},
		}
	}
	cmd.Cancel = func() error {
		// The leader alone, never the group (#999): exec may be reaping the
		// leader concurrently, and once it is reaped -pid can name a stranger's
		// group. The leader's death wakes runChild's finishChild, which kills
		// the group while the leader is still an unreaped zombie; a leader stuck
		// in uninterruptible sleep therefore leaves the group running until it
		// exits, the trade-off childCmd's doc comment records (#1079), which
		// runChild's armGroupCancel lifts on linux (#1087). Process.Kill
		// goes through a pidfd on linux, so it cannot reach a recycled pid, and
		// it reports os.ErrProcessDone for a reaped child, the one error
		// exec.Cmd's Cancel contract reads as "already exited". On a kernel
		// without pidfd support Go falls back to kill(pid).
		return cmd.Process.Kill()
	}
	return cmd
}

// runChild starts cmd, which childCmd built, and hands it to finishChild, which
// waits for it and kills whatever is left of its process group, so a
// descendant the child forked does not outlive the run, whether it ended
// normally or was cancelled (#779). Every exec in this package goes through it
// in place of cmd.Run. The error is Start's, or else Wait's.
//
// A Start that fails forked nothing (a refused Credential, say), so there is
// no group to kill and finishChild is not reached. On linux finishChild kills
// the group before the leader is reaped, so -pid cannot name anyone else's
// group (#999); elsewhere it kills after the reap, with the residual race of a
// recycled pid that finishchild_other.go accepts.
//
// On linux runChild also arms cmd's Cancel (armGroupCancel), so a cancelled
// run kills the group at once, even while the leader is stuck, rather than
// once the leader exits (#1087).
//
// logger is told when finishChild has to skip the group kill (#1078): a Probe
// or ffmpeg run passes its owner's logger, a self-check the logger of the
// constructor that runs it (#1085).
//
// ctx is the context cmd was built with (childCmd), handed on to finishChild
// so that warning reaches a context-aware handler with the run's own values
// (#1091). It is used for nothing else: cancellation is already cmd's.
func runChild(ctx context.Context, cmd *exec.Cmd, logger *slog.Logger) error {
	gate := armGroupCancel(cmd, killGroup)
	// Never a plain cmd.Start: once the sweep is on, an untracked leader is an
	// orphan to the next finishing run, which kills it (#962).
	if err := startTracked(cmd); err != nil {
		return err
	}
	return finishChild(ctx, cmd, gate, killGroup, logger)
}

// killGroup sends SIGKILL to the process group pid leads. A group that no
// longer exists is reported as os.ErrProcessDone, so a caller can tell "nothing
// left to kill" from a refusal; its production callers, finishChild and the
// Cancel armGroupCancel installs on linux, need neither and ignore the error.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

const (
	// defaultBinary is what New looks for on PATH when Options.Binary is empty.
	// The add-on image ships ffmpeg, which is where this comes from.
	defaultBinary = "ffprobe"

	// defaultProbeTimeout bounds one file. ffprobe on a local file answers in
	// milliseconds; thirty seconds is generous even for a large file over a
	// congested SMB link, and short enough that a wedged mount costs a scan half
	// a minute per file rather than the whole night.
	defaultProbeTimeout = 30 * time.Second

	// waitDelay is how long Run waits after the context is done before closing
	// the pipes and giving up on the child. Killing a process does not unblock
	// Wait if a grandchild still holds the write end, and ffprobe has none — but
	// the delay costs nothing when it is not needed and is the difference
	// between a bounded probe and a leaked goroutine when it is.
	waitDelay = 5 * time.Second

	// unknownContainer is what Container reports for a file this package cannot
	// name: an MP4 whose extension is neither of the two the index carries, or a
	// clean probe that named no format at all. Reporting an empty string in a
	// reason served to a household would be worse than saying so.
	unknownContainer = "unknown"

	// probeDescriptorPath is the operand that names the verified descriptor
	// openInRoot returned when it is the only entry in cmd.ExtraFiles — which
	// is what every exec in this package builds today. That entry lands at
	// file descriptor 3 in the child's own table: standard input, output and
	// error always occupy 0, 1 and 2, with or without a pipe attached to them,
	// so the first ExtraFiles entry is fd 3 regardless of what Cmd.Stdout and
	// Cmd.Stderr are set to. /dev/fd/3 is what the kernel resolves back to that
	// open file rather than a name the child would have to walk for itself, so
	// what it reads is the file this package already fstat'd, not whatever the
	// same name resolves to by the time the child gets to it.
	//
	// Probe and Extract no longer read this constant: the operand their argvs
	// carry comes back from attachDescriptor, derived from the index the file
	// actually took in the slice handed to cmd.ExtraFiles (issue #325), and
	// today that is this same string. selfcheck.go's two descriptor checks do
	// still name it directly, because a check that stages exactly one
	// descriptor may state the answer rather than derive it —
	// attachdescriptor_test.go's scenario 4 is what keeps the two spellings of
	// fd 3 from parting company unnoticed.
	//
	// Both platforms this repository targets spell it the same way and reach
	// the same open file, by two different mechanisms: /dev/fd is a symlink to
	// /proc/self/fd on linux, where opening the entry re-opens the underlying
	// inode — a fresh file description, its own offset, and a fresh permission
	// check against the file's own mode — while darwin's /dev/fd entries are
	// documented as equivalent to dup(2), which hands the child this process's
	// own description and offset. Nothing here depends on which: that
	// descriptor is still at offset zero when the child is forked, because the
	// one read this package makes of it is scanFaststart's ReadAt, which runs
	// after the probe has finished and moves no offset in any case.
	//
	// Derived from a descriptor index and nothing else, and that is the point
	// of it: unlike the joined path it replaces, nothing about a file's name
	// or a library's layout can ever reach this argument — not this constant,
	// and not attachDescriptor's per-call answer either, which varies only
	// with how many descriptors the caller has already attached. So the
	// safeguards the two argv builders used to carry for a real path —
	// probeArgs' trailing --, thumbnailArgs' reliance on an absolute path for
	// its protocol-whitelist argument — no longer have anything untrusted to
	// defend against.
	//
	// What it does still carry is a protocol. There is no scheme in front of
	// it, so the child opens it through libavformat's file protocol like any
	// other path: both argvs must keep "file" in their -protocol_whitelist or
	// the input itself will not open at all.
	probeDescriptorPath = "/dev/fd/3"
)

// attachDescriptor appends file to *extraFiles — which the caller assigns to
// cmd.ExtraFiles unchanged — and returns the /dev/fd/N operand that names it
// in the child's own descriptor table. Descriptors 0-2 are always standard
// input, output and error, so entry i of ExtraFiles always lands at fd 3+i in
// the child regardless of what Cmd.Stdout and Cmd.Stderr are set to.
//
// The operand holds only for a command whose ExtraFiles is that same slice:
// appending further entries after this one is fine, since they take later
// indices, but reordering or dropping one leaves the operand naming somebody
// else's file. file stays the caller's — nothing here reads, closes
// or fstats it — and it must still be open when the child is forked, since
// that is when the descriptor is handed over.
//
// Both descriptor-taking exec sites in this package go through it —
// runCaptured (behind Prober.run and runFFmpeg) and runDescriptorSelfCheck —
// rather than each
// independently writing cmd.ExtraFiles = []*os.File{file} and separately
// trusting probeDescriptorPath to still name index 0, which is all that
// coupled the slice to the argv before. Building the slice and reading the
// matching operand through one call is what keeps them from silently
// drifting apart if a second ExtraFiles entry is ever added ahead of this
// one, the hazard issue #325 is about; today, with exactly one entry, this
// always returns probeDescriptorPath's own value.
func attachDescriptor(extraFiles *[]*os.File, file *os.File) string {
	*extraFiles = append(*extraFiles, file)
	// +2, not +3: the append just above already counts this entry, so len is
	// this entry's 1-based position and the child sees it at fd 3 + (that
	// position - 1) — descriptors 0-2 always being stdin/stdout/stderr.
	return fmt.Sprintf("/dev/fd/%d", len(*extraFiles)+2)
}

// runCaptured is the process-capture sequence every real ffprobe and ffmpeg
// run in this package goes through — Prober.run for a probe, runFFmpeg for a
// frame or a WebVTT conversion. It attaches file as the child's descriptor,
// builds the argv around the operand that attachment yields, substitutes the
// memory-limit trampoline through tr.builder (a direct exec for the zero
// trampoline), caps both output streams and runs the child under ctx with an
// empty environment, as leased when that is set (childCmd). It returns the
// captured output together with the operand the argv named file by.
//
// binary is the resolved ffprobe or ffmpeg, and buildArgs makes its argv
// around the operand: probeArgs, or the argv builder runFFmpeg was handed.
// stdoutLimit is the cap on what the child may print — maxStdout for a probe,
// maxImage for a frame, MaxWebVTTBytes for a subtitle; stderr is always capped
// at maxStderr. logger is the owner's, handed to runChild for the one
// diagnostic it can raise, a skipped group kill (#1078).
//
// leased is the identity the child runs as, already leased from childUIDs by
// the caller (#1111) — Probe for a probe, runFFmpeg for every ffmpeg run —
// never a range: this takes no lease of its own, and the caller holds its
// lease until this returns, which is after runChild has waited for the child.
//
// ctx already carries the caller's per-run deadline. cmd.WaitDelay is what
// makes a deadline effective against a process that ignores it — killing one
// still leaves Wait blocked on the output pipes until the delay expires and
// they are closed.
//
// file is handed to attachDescriptor, which appends it to the ExtraFiles
// slice this assigns to cmd.ExtraFiles and returns the /dev/fd/N operand that
// names it in the child's own descriptor table — see that function's own
// comment for why building the two together is what keeps them from drifting
// apart (issue #325). That operand is what buildArgs is called with, and it
// comes back as the third result on every return path, the failing ones
// included. file stays the caller's: nothing here closes it, reads from it, or
// moves its offset.
//
// It composes unchanged with the memory-limit trampoline, and two separate
// facts are what make that true. os/exec hands an ExtraFiles entry to the
// child with FD_CLOEXEC clear, so a further exec inherits it rather than
// closing it; and memlimit.Dispatch replaces the trampoline's own process
// image in place with a raw execve rather than forking again. So the
// descriptor this process handed the trampoline at fd 3 is the same open file
// at fd 3 once the real ffprobe or ffmpeg is running there.
//
// A non-zero exit comes back in err uninterpreted, for the caller to classify —
// except that a cancelled or expired ctx replaces it, so the caller can tell a
// deadline from a verdict. Only on the failing path: a run that finished a
// moment before the deadline produced usable output, and throwing it away
// would turn a success into a retry.
func runCaptured(ctx context.Context, binary string, tr trampoline, leased *Identity, logger *slog.Logger, file *os.File,
	stdoutLimit int, buildArgs func(operand string) []string) (stdout, stderr *cappedBuffer, operand string, err error) {
	stdout = &cappedBuffer{limit: stdoutLimit}
	stderr = &cappedBuffer{limit: maxStderr}

	var extraFiles []*os.File
	operand = attachDescriptor(&extraFiles, file)

	// The trampoline stands in for the binary only when a memory limit was
	// configured; every other caller of New, NewThumbnailer or
	// NewSubtitleConverter leaves MemoryLimit zero and gets the direct form
	// unchanged — cmd/mediaserver's real Thumbnailer and converter set one
	// (ExtractMemoryLimit), every fake-backed test in this package does not.
	// The trampoline, built through trampoline.builder, is the one place that
	// swap is decided, shared with checkProbeDescriptor so the check confirming
	// a descriptor failure execs exactly as a probe did (#788, #805, #865).
	program, args := tr.builder(binary, buildArgs)(operand)
	// childCmd empties the environment and applies the configured identity:
	// see its comment for why each.
	cmd := childCmd(ctx, program, args, leased)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	// Assigned after every attachDescriptor call above, deliberately: this
	// copies extraFiles' current header, so a later append into the same
	// variable would leave cmd holding a shorter slice than the operand
	// baked into args names.
	cmd.ExtraFiles = extraFiles

	err = runChild(ctx, cmd, logger)
	// A cancelled or expired context surfaces as a signal in err, which says
	// nothing about which of the two it was. Reporting the context's own error
	// is what lets a caller distinguish its own cancellation from the timeout;
	// see the function comment for why only the failing path asks.
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stdout, stderr, operand, ctxErr
		}
	}
	return stdout, stderr, operand, err
}

// Options configures New.
type Options struct {
	// Binary is the ffprobe executable. Empty means "ffprobe", found on PATH.
	// A value containing a separator is used as the path directly.
	Binary string
	// Timeout bounds one call to Probe end to end — the ffprobe run and the box
	// walk that follows it. Zero or negative selects defaultProbeTimeout.
	Timeout time.Duration
	// Logger receives what a probe could not do but did not fail over: ffprobe's
	// diagnostics, and an unreadable box layout. Required.
	Logger *slog.Logger
	// MemoryLimit bounds the total virtual memory one ffprobe run may use,
	// applied via internal/memlimit's re-exec trampoline. Zero disables the
	// trampoline entirely — this is not "select a default" the way a
	// non-positive Timeout is; every Probe call runs ffprobe directly, exactly
	// as it did before this field existed. cmd/mediaserver passes
	// ProbeMemoryLimit, so the shipped server probes through the trampoline;
	// zero is what an embedder or a test that asks for nothing gets, and is
	// what keeps a caller that does not answer Dispatch (below) from
	// re-execing itself instead of reaching ffprobe.
	//
	// A nonzero value has two preconditions the type alone does not carry.
	// First, the calling binary's own main (or, in a test, TestMain) must
	// call memlimit.Dispatch as its first statement — New has no way to
	// verify this, and a caller that skips it will have every probe spawn
	// itself over and over rather than ever reaching ffprobe; see
	// cmd/mediaserver's main and internal/media's own TestMain for the
	// pattern to copy. Second, the ceiling is enforced on linux only — on
	// every other GOOS the trampoline still runs but applies no bound,
	// exactly as if this were left zero, which is what keeps a developer's
	// darwin machine working unchanged.
	//
	// On linux the trampoline also sets no_new_privs on the child (#959). A
	// run that skips the trampoline does not get the bit: this left zero, a
	// non-linux host, or a degraded trampoline. See the internal/memlimit
	// package comment.
	MemoryLimit uint64
	// SkipArgvSelfCheck disables every construction-time self-check New
	// otherwise runs against the resolved binary: the argv check
	// (verifyProbeArgv, issue #208), the descriptor check
	// (verifyProbeDescriptor, issue #324), and, when MemoryLimit is nonzero,
	// the memory-ceiling check (verifyProbeMemoryCeiling, issue #329). The
	// name predates the second and third and covers them deliberately rather
	// than by oversight — a caller that stands a fake binary in ffprobe's
	// place needs all of them waived or none, so the exemption is one
	// decision. See New's own doc comment for what each check proves. False
	// is what every real deployment wants: cmd/mediaserver never sets this.
	//
	// It exists for a caller that stands ffprobe up as a fake process to
	// test its own handling of a real process's failures — a non-zero exit,
	// a signal, output past a cap — rather than to answer a self-check
	// plausibly. Two packages in this repository do exactly that:
	// internal/media's own fake-ffprobe harness (media_test.go's newFake,
	// through NewForTest) and internal/scanner's (scanner_test.go's
	// fakeFFprobe). Against either, running the real checks would fail
	// construction outright for every scenario that stages a non-zero exit
	// on purpose, and — for a fake that logs what it was asked about, the
	// way internal/scanner's does — would also record each check's own
	// synthetic invocation as a call against no real file, corrupting every
	// assertion built on that log.
	SkipArgvSelfCheck bool
	// RunAs is the identity every ffprobe child runs as, the self-checks New
	// runs included, so a configured identity that cannot run ffprobe or read
	// what it is handed fails construction rather than the first scan. Nil runs
	// the children as this process. A non-nil value needs a server privileged to
	// switch to it; see Identity.
	RunAs *Identity
}

// Prober inspects media files by running ffprobe.
//
// It is safe for concurrent use: it holds no mutable state, and every call gets
// its own process and its own file handle. That is also its cost — one process
// and one open file per call — so the caller is what bounds how many run at
// once. A scanner walking five thousand files must not start five thousand
// goroutines here.
//
// The binary is resolved once, by New. Resolving per file would turn a
// deployment without ffmpeg into one failure per file instead of one failure at
// startup, and would let a mid-scan change to PATH alter what a scan means.
type Prober struct {
	// binary is the resolved absolute path to ffprobe.
	binary string
	// timeout bounds one probe.
	timeout time.Duration
	// logger receives the diagnostics that do not become errors.
	logger *slog.Logger
	// trampoline is what every probe, and Probe's descriptor confirmation,
	// execs through: this process's own executable as resolveTrampolineSelf
	// resolved it once in New, and Options.MemoryLimit carried through
	// unchanged. The zero value — MemoryLimit left at zero, or a degraded
	// resolution — execs ffprobe directly; see Options.MemoryLimit for why
	// zero is not treated as "select a default".
	trampoline trampoline
	// runAs is a copy of Options.RunAs, nil for none.
	runAs *Identity
}

// New resolves the ffprobe binary and returns a Prober that uses it.
//
// It returns an error wrapping ErrProbeUnavailable when there is no such
// binary, which is the deployment's problem rather than any file's, and is
// worth telling apart from a library full of broken files. A nil Options.Logger
// is a programming error and comes back as a plain error.
//
// Once a binary is resolved, New runs it once more, against a synthetic
// self-test frame rather than any file from the library, proving it accepts
// probeArgs' own resource bounds — -max_pixels, -max_alloc and -max_streams,
// the three flags #206 added — before a scan is ever started. A rejection
// returns an error wrapping ErrProbeArgvRejected instead of a Prober that
// looks usable and is not: an ffprobe old enough, or built without a filter
// one of those flags touches, would otherwise reject every probe it is ever
// given identically, which a full rescan reads as every file having vanished
// and answers by deleting the library rather than merely one title (issue
// #208). See verifyProbeArgv for what the check runs and why it is narrower
// than probeArgs itself, and Options.SkipArgvSelfCheck for the only callers
// that should ever disable it.
//
// New then runs a second, distinct self-check: that the resolved binary can
// actually open a file handed to it at /dev/fd/3, the fixed operand every
// real probe uses in place of the file's own path. A deployment where that
// does not resolve — a hardened base image, a masked /proc, an ffprobe build
// that opens the operand differently — would otherwise fail every probe
// identically with a populated -show_error object, which classifyProbeFailure
// reads as an ordinary explained refusal and a rescan tombstones every title in
// the library for it, to be reaped for good if no scan restores them in time
// (issue #324). A rejection returns an error wrapping
// ErrProbeDescriptorUnusable.
//
// Only a failure to open that operand is a rejection: what the check hands
// over is a throwaway file holding no media, so a refusal of its content is
// the expected answer and construction proceeds on it. See verifyProbeDescriptor
// for what it runs.
//
// When Options.MemoryLimit is nonzero, New runs a third self-check: that the
// resolved binary can still start once the memory-limit trampoline is added,
// not merely under a direct exec. probeArgs' argv is already proven
// acceptable directly by the first check above, so a failure that appears
// only once the trampoline is added can only be the configured RLIMIT_AS
// ceiling — too tight for ffprobe to finish loading its own shared
// libraries, the failure mode #216 already names as unmeasured against the
// add-on's real build. Without this, that ceiling only surfaces later, as
// ErrProbeMemoryLimitFailed on the first real probe, one root at a time,
// for as long as it stays wrong (issue #329). A rejection returns an error
// wrapping ErrProbeMemoryCeilingUnusable.
//
// All three checks are gated by the same Options.SkipArgvSelfCheck, and all
// three run once here rather than per file, on the same argument New
// resolves the binary once. See verifyProbeMemoryCeiling for what it runs.
//
// This process's own executable — what the third check, and every later
// probe under a limit, execs through — is resolved once the first two checks
// have passed and before the third runs, but outside their gate: the Prober
// needs the answer whether or not the checks ran. A resolution that fails
// degrades to no ceiling rather than refusing construction and says so at
// ERROR, which also leaves the third check with no ceiling left to prove, so
// it does not run; see resolveTrampolineSelf for why it degrades.
func New(opts Options) (*Prober, error) {
	binary, runAs, err := resolveBinary(opts.Logger, opts.Binary, defaultBinary, ErrProbeUnavailable, opts.RunAs)
	if err != nil {
		return nil, err
	}
	if !opts.SkipArgvSelfCheck {
		if err := verifyProbeArgv(context.Background(), binary, opts.Logger, runAs); err != nil {
			return nil, err
		}
		if err := verifyProbeDescriptor(context.Background(), binary, opts.Logger, runAs); err != nil {
			return nil, err
		}
	}

	// After the two checks above rather than before them: resolving can
	// write an ERROR line about a withdrawn memory ceiling, and a constructor
	// about to fail on its argv or descriptor check has no business
	// announcing a degraded ceiling it will never apply. Outside the
	// SkipArgvSelfCheck gate, because the Prober below needs its trampoline
	// whether or not the checks ran.
	tr, err := armTrampolineSelf(opts.MemoryLimit, opts.Logger, subsystemProbes, opts.RunAs, opts.SkipArgvSelfCheck,
		func(tr trampoline) error {
			return verifyProbeMemoryCeiling(context.Background(), tr, binary, opts.Logger, runAs)
		})
	if err != nil {
		return nil, err
	}

	return &Prober{
		binary:     binary,
		timeout:    timeoutOr(opts.Timeout, defaultProbeTimeout),
		logger:     opts.Logger,
		trampoline: tr,
		runAs:      runAs,
	}, nil
}

// resolveBinary is the preamble New, NewThumbnailer and NewSubtitleConverter
// share, run before any of their self-checks: it refuses a nil logger, resolves
// name (fallback when name is empty) with exec.LookPath, and copies runAs.
//
// The lookup trusts this process's PATH, which is why the add-on's run.sh sets
// PATH to root-owned directories itself instead of inheriting it (#345).
//
// A nil logger is a programming error and comes back as a plain error that
// wraps no sentinel. A failed lookup comes back wrapping unavailable — the
// calling constructor's own ErrProbeUnavailable or ErrExtractUnavailable — and
// the lookup's own error, as "locating %q: <unavailable>: <cause>". On any
// error the path is empty and the identity nil.
func resolveBinary(logger *slog.Logger, name, fallback string, unavailable error, runAs *Identity) (string, *Identity, error) {
	if logger == nil {
		return "", nil, errors.New("media: a logger is required")
	}
	if name == "" {
		name = fallback
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		// Both causes, because an operator debugging the add-on needs to tell a
		// missing ffmpeg package from one installed without an execute bit.
		return "", nil, fmt.Errorf("locating %q: %w: %w", name, unavailable, err)
	}
	return binary, copyIdentity(runAs), nil
}

// timeoutOr returns d, or fallback when d is zero or negative: the defaulting
// every constructor applies to its Options' Timeout.
func timeoutOr(d, fallback time.Duration) time.Duration {
	if d <= 0 {
		return fallback
	}
	return d
}

// copyIdentity returns a copy of id, or nil for nil, so a caller that changes
// the Identity it configured after construction cannot change which uid a
// running scan's children get.
func copyIdentity(id *Identity) *Identity {
	if id == nil {
		return nil
	}
	c := *id
	return &c
}

// Binary returns the resolved ffprobe path, so that a startup log line can
// record which one a scan will use.
func (p *Prober) Binary() string { return p.binary }

// notReadableByChild logs msg at WARN for the file at path and returns the
// refusal Probe answers a file the child identity cannot read with: the
// pre-fork mode check, the post-failure re-fstat (#785) and the #784
// confirmation branch (#789) all go through it.
//
// The record carries path, then attrs, then the child's uid and gid. The error
// wraps both ErrNotReadableByChild and fs.ErrPermission, in that order: the
// scanner's classifyProbeFailure tests ErrNotReadableByChild ahead of
// fs.ErrPermission and depends on the double wrap, which is why every such
// refusal goes through here rather than spelling it again. Called only with
// p.runAs set; child is the identity the refused run leased from it (#1111),
// so the record names the uid the refused run held; the verdict itself covers
// every uid of the range (#1158).
func (p *Prober) notReadableByChild(ctx context.Context, child Identity, msg, path string, attrs ...any) error {
	fields := append([]any{"path", path}, attrs...)
	fields = append(fields, "childUID", child.UID, "childGID", child.GID)
	p.logger.WarnContext(ctx, msg, fields...)
	return fmt.Errorf("%w: %w", ErrNotReadableByChild, fs.ErrPermission)
}

// Probe inspects one file and returns what ffprobe read from it, together with
// a verdict on whether it can be direct-played.
//
// The file is named the way the index holds it: rootPath is the library root's
// absolute mount point, relPath the slash-relative path beneath it that the
// scanner's walk produced. They are taken separately rather than joined by the
// caller because this package opens the file beneath that root, so a component
// that has become a symbolic link out of the library cannot be read.
//
// A file that reads fine but will not play is not an error — it comes back with
// Playable false and a reason, because ADR 0005 requires such a file to be
// recorded and surfaced rather than dropped. An error means there was nothing to
// inspect at all, and it is one of:
//
//   - *ProbeError, matched with errors.As, when ffprobe ran and refused the file
//   - ErrNotRegularFile, when something other than a regular file stands where
//     the walk saw one — the last component of relPath, or a component above it
//     that has become a symbolic link out of the library root or a
//     non-directory, either of which os.Root refuses as it resolves and this
//     package folds into the same sentinel rather than reporting as a plain
//     error (issue #96 for the link, #326 for the non-directory)
//   - ErrOutputTooLarge, when ffprobe printed more than the cap allows
//   - ErrMalformedOutput, when it exited cleanly and printed something that is
//     not the document this package reads
//   - ErrProbeInterrupted, when a signal killed it before it could exit
//   - ErrProbeMemoryLimitFailed, when Options.MemoryLimit is set and the
//     trampoline could not apply its ceiling or could not start ffprobe at all,
//     so nothing ever read this file — a fact about the machine, not about it
//   - ErrProbeMemoryCeiling, when Options.MemoryLimit is set and ffprobe ran
//     out of the address space it allows, which it explains as AVERROR(ENOMEM)
//     — a fact about the ceiling, returned in place of the *ProbeError that
//     explanation would otherwise be (#741)
//   - ErrProbeDescriptorUnusable, when ffprobe could not open the descriptor
//     this call had already opened and fstat'd, so it never read this file
//     either — /dev/fd has stopped resolving and every later probe will fail
//     identically, which is why it is told apart from the *ProbeError it
//     arrives looking like (issue #324). Returned only once New's own
//     descriptor check, run again, fails too (#784)
//   - ErrNotReadableByChild, also matching fs.ErrPermission, when
//     Options.RunAs is set and the file's mode does not let that identity
//     read it, so no ffprobe was started for it (#780) — or when that
//     identity's ffprobe could not open the file while the descriptor check
//     run again passes, so something other than the mode denied it (#784)
//   - an error matching fs.ErrPermission alone, for that same last case with
//     no Options.RunAs
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the probe outlived Options.Timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, or an ffprobe that could not be started at all
//
// No error it returns names the file. The scanner records these against an
// unmatched_file row whose reason reaches clients, and the contract forbids
// disclosing a filesystem path. ffprobe's own diagnostics no longer name the
// file either — what it is handed is probeDescriptorPath — but they are still
// logged here and go no further, because the rule is about what this package
// returns rather than about what one argv happens to expose.
//
// The whole call is bounded by Options.Timeout, applied to a context derived
// from ctx, so a caller that cancels earlier still wins.
func (p *Prober) Probe(ctx context.Context, rootPath, relPath string) (Info, error) {
	if !filepath.IsAbs(rootPath) {
		return Info{}, errors.New("media: an absolute library root is required")
	}
	// The stored form: slash-relative and never escaping, as the scanner's walk
	// produces it. Checked anyway, because the value has been through a database
	// since then and a corrupt row should be a refusal rather than a syscall.
	//
	// Cleaned before the locality check, not just converted: IsLocal accepts a
	// name that stays lexically inside the root even uncleaned — a trailing
	// separator, or an internal ".." that never climbs out — and either shape
	// still reaches os.Root as a multi-component path. That resolves a
	// "regular file" component as if it needed to contain something and
	// fails with the same ENOTDIR a real substitution produces, misreading a
	// row nothing happened to as issue #326's case. Clean collapses both
	// shapes to the single name they actually mean before either predicate
	// in open.go ever sees the resulting error (issue #327).
	name := filepath.Clean(filepath.FromSlash(relPath))
	if !filepath.IsLocal(name) {
		return Info{}, errors.New("media: a path inside the library root is required")
	}
	// Never reaches ffprobe's argv any more — probeArgs hands it a /dev/fd
	// operand instead — so this is kept only for what a caller cannot get
	// from the descriptor alone: a name to attach to a diagnostic logged
	// below, and to scanFaststart's own warning.
	path := filepath.Join(rootPath, name)

	// Derived once, here rather than around the exec alone, so that the box walk
	// below is bounded by the same deadline. Its reads are individually cheap but
	// there can be a thousand of them, and over a congested mount that is where a
	// scan would otherwise overrun without ffprobe ever being slow.
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	file, stat, err := openInRoot(rootPath, name)
	if err != nil {
		return Info{}, err
	}
	defer file.Close()

	// The uid this probe's ffprobe runs as (#1111). Held until Probe returns, and handed to
	// checkProbeDescriptor below: a leased identity names one uid, so that check
	// runs as the uid that just failed without asking the pool for another.
	// Asking would wait behind every other run and, should that wait outlast the
	// deadline, read as a broken /dev/fd and stop the whole root.
	runAs, release, err := childUIDs.lease(ctx, p.runAs)
	if err != nil {
		return Info{}, fmt.Errorf("media: waiting for a free child uid: %w", err)
	}
	defer release()

	// On the descriptor's own fstat rather than the name, for the reason
	// openInRoot's last check gives. Ahead of the fork: once ffprobe runs, a
	// refusal here would come back as ErrProbeDescriptorUnusable and cost the
	// whole root rather than this file (#780).
	//
	// Judged against every uid of the configured range, not the leased one
	// (#1158): leasing is lowest-free-first, so a verdict that followed the lease
	// would pass a 0600 file for the quiet scan that always gets the first uid
	// and refuse it under concurrency. p.runAs is the range; runAs is one uid of
	// it and only names the uid the log record reports.
	if runAs != nil && !readableByEveryUID(stat, *p.runAs) {
		return Info{}, p.notReadableByChild(ctx, *runAs, "the file is not readable by every uid of the range ffprobe runs as (group or other read bits are needed); it is kept and reported",
			path, "mode", stat.Mode().Perm().String())
	}

	output, err := p.output(ctx, file, path, runAs)
	if err != nil {
		// The check above is a moment before the fork, and the share is
		// writable: a chmod in between fails ffprobe's re-open exactly as a
		// broken /dev/fd does. Asked again of the same descriptor, so a mode
		// that now denies the child is still this file's fault, not the root's.
		if runAs != nil && errors.Is(err, ErrProbeDescriptorUnusable) {
			if now, statErr := file.Stat(); statErr == nil && !readableByEveryUID(now, *p.runAs) {
				return Info{}, p.notReadableByChild(ctx, *runAs, "the file stopped being readable by every uid of the range ffprobe runs as while it was probed; it is kept and reported",
					path, "mode", now.Mode().Perm().String())
			}
		}
		// A mode that still reads as allowed does not clear the file: a
		// toggle the re-fstat missed, an NFSv4 deny ACE or an idmapped
		// server-side check denies the child just the same. So the machine is
		// asked instead — New's own descriptor check, against a throwaway file
		// of its own — and only a machine that fails it too stops the root.
		// One that passes has a working /dev/fd, and the failure was this
		// file's (#784). The check spends what is left of this probe's deadline,
		// so one that runs out of it keeps the error that stops the root. It
		// execs the way this probe did, through the trampoline under a memory
		// limit, so a fault only that path has is not cleared by a direct run
		// (#788).
		if errors.Is(err, ErrProbeDescriptorUnusable) && checkProbeDescriptor(ctx, p.trampoline, p.binary, p.logger, runAs) == nil {
			if runAs != nil {
				return Info{}, p.notReadableByChild(ctx, *runAs, "the identity ffprobe runs as could not open the file although the descriptor self-check passes; it is kept and reported",
					path)
			}
			p.logger.WarnContext(ctx, "ffprobe could not open the file although the descriptor self-check passes; it is kept and reported",
				"path", path)
			return Info{}, fmt.Errorf("media: ffprobe could not open the file it was handed: %w", fs.ErrPermission)
		}
		return Info{}, err
	}

	isMP4 := isMP4Family(output.Format.FormatName)
	container := output.Format.FormatName
	switch {
	case isMP4:
		// One demuxer serves the whole MP4 family, so ffprobe cannot tell an
		// .mp4 from an .m4v and the extension is the only thing that can. Taken
		// from the stored name rather than from anything the filesystem
		// resolved, so it describes the file the index names.
		container = containerFromExtension(name)
	case container == "":
		container = unknownContainer
	}
	// There is no third arm: a non-MP4 file keeps ffprobe's demuxer name
	// verbatim, comma list and all, and that string reaches the household as
	// "unsupported container: matroska,webm".

	// MP4 only; the walk describes no other format. It never fails a probe
	// either: not knowing where moov sits is a nil field, not a broken file.
	//
	// Positional reads only from here: on darwin /dev/fd/3 is a dup(2) of this
	// descriptor, so the child just run may have moved its offset.
	var faststart *bool
	if isMP4 {
		faststart, err = scanFaststart(ctx, file, stat.Size())
		if err != nil {
			p.logger.WarnContext(ctx, "could not read the file's box layout", "path", path, "error", err)
			faststart = nil
		}
	}

	video := selectStream(output.Streams, "video", isCoverArt)
	audio := selectStream(output.Streams, "audio", nil)

	info := Info{
		Container:       &container,
		VideoCodec:      reportedCodec(video),
		AudioCodec:      reportedCodec(audio),
		DurationSeconds: durationOf(output, video),
		BitrateBps:      parseInt(output.Format.BitRate),
		Faststart:       faststart,
	}
	// Both or neither: a width without a height describes no frame.
	if video != nil && video.Width > 0 && video.Height > 0 {
		width, height := video.Width, video.Height
		info.Width, info.Height = &width, &height
	}
	// Independent of each other, unlike Width and Height: bits_per_raw_sample
	// is absent from ffprobe's output far more often than pix_fmt is, and a
	// pix_fmt alone already says something about decode cost.
	if video != nil {
		info.PixFmt = reportedPixFmt(video)
		info.BitsPerRawSample = parseInt(video.BitsPerRawSample)
		// The index joins them for the same reason and one step further: a
		// stream with neither a stated geometry nor a nameable codec is still
		// one -map can target, so long as ffprobe named its number. A document
		// that omitted the number is the one case this does not carry forward —
		// video.Index is nil there too, and Info.VideoStreamIndex stays nil with
		// it rather than defaulting to a stream this package never confirmed.
		info.VideoStreamIndex = video.Index
	}
	info.Playable, info.PlayabilityReason = verdict(isMP4, container, video, audio)
	info.AudioTracks = audioTracks(output.Streams)
	info.SubtitleTracks = subtitleTracks(output.Streams)
	// After the verdict and independent of it: what a file says about itself
	// has no bearing on whether it plays.
	applyTags(&info, output.Format.Tags)

	return info, nil
}

// output runs ffprobe and decodes what it printed.
//
// The failure modes are kept apart here so that Probe reads as the happy path:
// a process that would not run at all; a run the machine broke rather than the
// file, which is a signal, a trampoline that never reached ffprobe, or an
// operand ffprobe could not open; a process that ran and rejected the file;
// output past the size cap; and output that is not the document this package
// expects. Everything before the cap takes precedence over it — a rejected
// file should report why it was rejected, not that its error output was long,
// and a machine-level fault should report itself rather than either.
//
// file is the descriptor openInRoot already verified, and is what ffprobe
// actually reads: run attaches it to cmd.ExtraFiles and hands back the
// operand the argv named it by, and it is that returned operand — not the
// probeDescriptorPath constant — this matches ffprobe's own diagnostic line
// against when deciding whether a failed open was the descriptor itself
// (issue #325). path is never handed to ffprobe at all and is here for
// the log line alone — which is the one place a real name is still wanted,
// since ffprobe's own diagnostics now say /dev/fd/3, and that identifies
// nothing in a scan of five thousand files. It must go no further than that
// line: nothing returned from here may carry it.
//
// runAs is the identity Probe leased for this run (#1111), handed to run.
func (p *Prober) output(ctx context.Context, file *os.File, path string, runAs *Identity) (probeOutput, error) {
	stdout, stderr, operand, runErr := p.run(ctx, file, runAs)

	// The terminus for ffprobe's diagnostics: it glues its input argument —
	// operand, not the file's own path — into every one of them, and errors
	// from here become rows served to clients. Only the first line is kept,
	// because a library of broken files would otherwise write eight
	// kibibytes each into the add-on's journal. Also read below, to decide
	// whether an open failure is about operand itself rather than a name
	// nested inside the file's own content.
	diagnostics := firstLine(string(stderr.Bytes()))
	if diagnostics != "" {
		p.logger.WarnContext(ctx, "ffprobe reported a problem", "path", path, "output", diagnostics)
	}

	var output probeOutput
	// Decoding before inspecting runErr, because a failed run is exactly where
	// the -show_error object lives. A body that will not parse is not worth
	// reporting on this path; the exit status already says the file was refused.
	decodeErr := json.Unmarshal(stdout.Bytes(), &output)

	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return probeOutput{}, fmt.Errorf("running ffprobe: %w", runErr)
		}
		// A signal is not a verdict. ExitCode reports -1 for a process killed by
		// one, and a scan that recorded "exited with status -1" against the file
		// would blame a title for the Pi running out of memory.
		if exitErr.ExitCode() < 0 {
			return probeOutput{}, ErrProbeInterrupted
		}
		// Nor, when the trampoline is in play, is an ordinary positive exit
		// automatically one either — memlimit.Dispatch's own failure paths
		// exit positive on purpose (see that package's comment), so a
		// mis-applied ceiling or a stale binary path would otherwise read as
		// this file's own refusal and delete its row on the next scan. Only
		// checked when a limit was actually configured: cmd/mediaserver's
		// real Prober sets one (ProbeMemoryLimit), but a Prober built with
		// Options.MemoryLimit left at zero — every caller before #212, and
		// every fake-backed test in this package today — never reaches
		// ffprobe's own exit codes through this branch at all.
		if failure := p.trampoline.failure(exitErr.ExitCode(), ErrProbeMemoryLimitFailed); failure != nil {
			return probeOutput{}, failure
		}
		probeErr := &ProbeError{ExitCode: exitErr.ExitCode()}
		if decodeErr == nil && output.Error != nil {
			probeErr.Code = output.Error.Code
			probeErr.Message = output.Error.String
		}
		// Recognised ahead of the plain *ProbeError return below: this shape
		// means ffprobe could not open probeDescriptorPath itself, on a file
		// this call already holds open and fstat'd — a fact about the
		// deployment, not about that file. New's own construction-time check
		// (verifyProbeDescriptor) exists to catch this before a scan ever
		// starts; this is the same recognition applied to a probe that
		// reaches it anyway, so the scanner can abort the root instead of
		// reading it as an explained refusal (issue #324).
		//
		// descriptorOpenFailed alone is not enough: probeArgs deliberately
		// carries no -format_whitelist (see that function's own comment), so
		// the demuxer is chosen by content, and a file whose bytes are an
		// HLS playlist or ffconcat script naming a segment that is missing,
		// or present but unreadable, fails with one of the exact shapes
		// descriptorOpenFailedCases lists — AVERROR(ENOENT), or
		// AVERROR(EACCES) since #332 — for a name nested inside the file,
		// not for the descriptor operand itself. ffprobe glues whichever
		// name actually failed to open onto the front of its own diagnostic
		// line, so requiring that line to name operand — the same value run
		// just handed ffprobe via attachDescriptor, not the
		// probeDescriptorPath constant, so this still matches correctly even
		// if a second ExtraFiles entry ever shifts it off /dev/fd/3 — is
		// what tells "the operand itself" apart from "something the file's
		// content pointed at". verifyExtractDescriptor has only stderr too,
		// but needs no operand test: its throwaway file's content names
		// nothing.
		if descriptorOpenFailed(probeErr) && strings.HasPrefix(diagnostics, operand+":") {
			return probeOutput{}, fmt.Errorf("%w: %s", ErrProbeDescriptorUnusable, probeErr.Message)
		}
		// Recognised ahead of the plain *ProbeError return for the same reason
		// as the descriptor case above: an explained refusal is read as a fact
		// about the file, and this one is a fact about the RLIMIT_AS ceiling
		// this Prober put on ffprobe (#741). Only this Prober knows a ceiling
		// was set at all, so the decision is made here rather than by a caller.
		if p.trampoline.armed() && probeErr.Code == averrorENOMEM {
			p.logger.WarnContext(ctx, "ffprobe ran out of the memory its ceiling allows; the file is kept",
				"path", path, "limitMiB", p.trampoline.limit>>20, "output", probeErr.Message)
			return probeOutput{}, fmt.Errorf("%w: %s", ErrProbeMemoryCeiling, probeErr.Message)
		}
		return probeOutput{}, probeErr
	}

	if stdout.overflow {
		return probeOutput{}, ErrOutputTooLarge
	}
	if decodeErr != nil {
		return probeOutput{}, fmt.Errorf("%w: %w", ErrMalformedOutput, decodeErr)
	}
	return output, nil
}

// pathFree wraps a filesystem error with what was being attempted, keeping the
// filename out of it.
//
// An *fs.PathError renders as "open /mnt/media/Film.mp4: permission denied", and
// every error this package returns may end up in an unmatched_file row the
// contract serves to clients. Unwrapping to the bare syscall error drops the
// path while keeping what callers match on: errors.Is against fs.ErrNotExist and
// fs.ErrPermission still holds.
func pathFree(op string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("%s: %w", op, pathErr.Err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// firstLine returns the first line of s with surrounding space removed.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// containerFromExtension derives the container name from the file's own
// extension, lowercased and without the dot.
//
// Only the two the index carries are accepted. The extension is the one piece of
// a filename that reaches a required contract field, and the field is documented
// as holding mp4 or m4v; anything else would put arbitrary bytes from a
// filename in front of whoever renders it. The scanner filters on the same two
// extensions, so the fallback is unreachable in production.
//
// The two are library.IndexedContainer's, the only two values Info.Container
// may take for a file the server will serve: ffprobe cannot distinguish them,
// so the extension supplies the answer, which makes that function the
// allowlist that keeps a filename fragment out of a served field. The rule is
// library's rather than this package's because internal/config checks
// scan.extensions against it at startup (#199) and has no other reason to
// import a package that shells out to ffprobe.
func containerFromExtension(path string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if library.IndexedContainer(ext) {
		return ext
	}
	return unknownContainer
}

// durationOf prefers the container's runtime over the video track's, because the
// container's is what a player's scrub bar shows. It falls back to the track for
// the files whose container header reports nothing.
func durationOf(output probeOutput, video *probeStream) *float64 {
	if d := parseFloat(output.Format.Duration); d != nil {
		return d
	}
	if video != nil {
		return parseFloat(video.Duration)
	}
	return nil
}
