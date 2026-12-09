package media

import (
	"errors"
	"fmt"
)

var (
	// ErrProbeUnavailable reports that the ffprobe binary could not be found.
	// New returns it wrapped, so a caller can tell "this deployment has no
	// ffprobe" from "this file is broken" without matching on a message.
	ErrProbeUnavailable = errors.New("media: ffprobe was not found")

	// ErrOutputTooLarge reports that ffprobe printed more than this package is
	// willing to hold. A well-formed probe of a film is a few kilobytes; a
	// response large enough to hit the cap is a fact about that file's content,
	// the same way a *ProbeError is, not about the machine that ran ffprobe —
	// though this package cannot tell a file crafted to exhaust memory from one
	// that honestly has that much to describe, so it does not rule on which.
	ErrOutputTooLarge = errors.New("media: the ffprobe output exceeded the size limit")

	// ErrMalformedOutput reports that ffprobe exited cleanly and printed
	// something this package could not read as its document.
	//
	// It is distinct from ProbeError because the two call for opposite
	// responses: a refused file is a fact about that file, worth recording
	// against it, while output nobody can parse says the ffprobe on this machine
	// is not the one this package was written against — which is true of every
	// remaining file and is a reason to stop rather than to keep going.
	ErrMalformedOutput = errors.New("media: the ffprobe output could not be read")

	// ErrNotRegularFile reports that what was probed is not a regular file: a
	// directory, a device node, a socket, a named pipe, or a symbolic link
	// standing where the walk saw a file.
	//
	// It is never the verdict of a check on a path this process composed.
	// Either Probe fstats the file it opened beneath the library root — so
	// nothing outside that root was read to reach here, and the entry cannot
	// have changed back in between — or os.Root declined to resolve the name at
	// all, which is what a directory above the last component that has become a
	// link out of the root, or a non-directory, produces: openInRoot's
	// escapesRoot and intermediateNotDir recognise those refusals and report
	// them here rather than letting either read as an ordinary I/O failure
	// (issue #96 for the link, #326 for the non-directory). Nothing was opened
	// on that second path, and either way no child process was ever started for
	// the name — both are settled before ffprobe or ffmpeg is forked.
	//
	// A sentinel rather than the plain error it replaces, because the scanner has
	// to tell it apart to record ReasonNotRegularFile against the file while
	// keeping the row it already had. Matching on a message would make that
	// mapping break silently the first time the sentence is reworded.
	ErrNotRegularFile = errors.New("media: the path is not a regular file")

	// ErrProbeInterrupted reports that ffprobe was killed by a signal rather
	// than exiting on its own.
	//
	// The OOM killer on a Pi is the case that matters. It says nothing about the
	// file, so it is deliberately not a ProbeError: recording it against the file
	// would publish a verdict on a title that is very likely fine, and leave it
	// there until someone rescans.
	ErrProbeInterrupted = errors.New("media: ffprobe was killed before it finished")

	// ErrProbeMemoryLimitFailed reports that internal/memlimit's trampoline
	// could not run ffprobe at all — the RLIMIT_AS ceiling could not be
	// applied, the child uid's process budget was already spent by other
	// tasks of that uid (#1249), or the resolved ffprobe binary could not be
	// started — rather than that ffprobe ran and refused the file.
	//
	// The exit status memlimit.Dispatch leaves behind on any of these is an
	// ordinary positive one, the same shape a real refusal takes, on purpose:
	// see that package's comment for why a signal there would be worse. Probe
	// tells the two apart with memlimit.Failed before ever building a
	// ProbeError, and this is what it returns instead — a fact about the
	// machine that forked ffprobe, not about the file ffprobe was never
	// handed. Only reachable when Options.MemoryLimit is set — which the
	// shipped server does set, through cmd/mediaserver's ProbeMemoryLimit, so
	// a caller must classify this rather than treat it as a value no
	// deployment produces. A caller leaving the limit zero never runs the
	// trampoline and never sees it.
	//
	// A spent process budget comes back wrapped rather than bare, its message
	// naming the budget and the cap it was spent against (#1257), so an operator
	// can tell leftover tasks of the child uid from a deployment fault; match it
	// with errors.Is, never ==.
	ErrProbeMemoryLimitFailed = errors.New("media: the memory-limit trampoline could not run ffprobe")

	// ErrProbeMemoryCeiling reports that ffprobe ran under Options.MemoryLimit
	// and refused the file with AVERROR(ENOMEM): it ran out of the address
	// space this package granted it. ffprobe explains that refusal with a
	// complete -show_error object ("Cannot allocate memory"), which would
	// otherwise reach the caller as an explained *ProbeError, a fact about
	// the file. It is a fact about the ceiling instead (#741): an honest file
	// can need more than a ceiling grants, and ProbeMemoryLimit's doc records
	// which files and how much, so a ceiling below that refuses one this way.
	//
	// Whether ffprobe gets to explain the refusal depends on the build: on
	// arm64 (the add-on's ffmpeg 5.1, and 6.1) it does; on x86_64 6.1 it runs
	// out before printing -show_error at all, which reaches the caller as an
	// unexplained *ProbeError instead, the shape #213 already keeps.
	//
	// Probe returns it wrapped, with ffprobe's own message, in place of the
	// *ProbeError, never alongside it, so errors.As against *ProbeError does
	// not match. Only reachable when Options.MemoryLimit is set; with no
	// ceiling, ENOMEM stays an ordinary *ProbeError.
	//
	// The same code is what -max_streams' own refusal prints, and the two
	// cannot be told apart here. Under a ceiling a file carrying more streams
	// than maxProbeStreams therefore reports this too: the safe direction,
	// since a caller keeps the title rather than dropping it, the rule
	// ErrOutputTooLarge already follows.
	ErrProbeMemoryCeiling = errors.New("media: ffprobe ran out of the memory its ceiling allows")

	// ErrProbeArgvRejected reports that the ffprobe New resolved refused one
	// of the flags probeArgs builds — not a file, since New discovers this
	// once at construction, against a synthetic self-test frame, before any
	// file is ever handed to it.
	//
	// #206 added three flags young enough that an older or differently-built
	// ffprobe may reject them outright: -max_pixels and -max_alloc, from
	// libavcodec 3.4, and -max_streams. Without this check, a rejected argv
	// would fail every probe in a scan identically, which classifyProbeFailure
	// reads as dropFile, and a full rescan (removeVanished) would then delete
	// every media_file row that vanished — which, since every probe fails the
	// same way, is the whole library (issue #208).
	ErrProbeArgvRejected = errors.New("media: ffprobe rejected an argument this package requires")

	// ErrProbeDescriptorUnusable reports that ffprobe could not open
	// probeDescriptorPath — the fixed /dev/fd/3 operand every probe hands it
	// in place of the file's own path — at all, rather than that it read the
	// file there and refused its content.
	//
	// New's own construction-time check (verifyProbeDescriptor) exists to
	// catch this before a single file from the library is ever probed,
	// refusing to build a Prober rather than one that would fail every probe
	// it is ever given identically. Probe returns this sentinel itself if the
	// same failure appears anyway — on a deployment where /dev/fd stops
	// resolving between construction and a later probe — wrapped with
	// ffprobe's own -show_error message, which states the fault and names no
	// path. It first runs that same check again, whatever
	// Options.SkipArgvSelfCheck says, and returns this only when the check
	// fails too or never ran; a check that passes makes the failure the
	// file's (#784).
	//
	// Either way it is a fact about the machine that ran ffprobe rather than
	// about the file it was handed, and a caller has to treat it as one:
	// scanner.classifyProbeFailure abandons the root on it, exactly as it
	// already does for ErrProbeMemoryLimitFailed. Read instead as the
	// ordinary *ProbeError it arrives looking like, it would record an
	// explained refusal against every file in the library at once, and the
	// next full rescan would delete every title for it (issue #324).
	ErrProbeDescriptorUnusable = errors.New("media: ffprobe could not open the file descriptor it was handed")

	// ErrNotReadableByChild reports that Options.RunAs cannot read the file:
	// either its own mode says so, and Probe refused it before starting
	// ffprobe (#780), or ffprobe running as that identity could not open it
	// while the descriptor self-check, run again, could — an ACL, an
	// idmapped server-side check or a mode toggled back in between (#784).
	// Probe returns it wrapped together with fs.ErrPermission, so a
	// caller that only knows the filesystem sentinel still reads it as an
	// unreadable file.
	//
	// It exists to keep the one file apart from the machine. Without it the
	// child's re-open of /dev/fd/3 fails with EACCES, which is the exact shape
	// ErrProbeDescriptorUnusable recognises, and the scanner stops the whole
	// root over one chmod. This sentinel is a fact about one file and nothing
	// else, so scanner.classifyProbeFailure keeps that file's row, reports it,
	// and carries on with the rest of the root.
	ErrNotReadableByChild = errors.New("media: the file is not readable by the identity ffprobe runs as")

	// ErrProbeMemoryCeilingUnusable reports that Options.MemoryLimit's
	// RLIMIT_AS ceiling is too tight for the resolved ffprobe to even start
	// under internal/memlimit's trampoline — as opposed to
	// ErrProbeMemoryLimitFailed, which is the identical fact discovered later,
	// against a real file, once a scan is already under way.
	//
	// New's own construction-time check (verifyProbeMemoryCeiling) runs
	// verifyProbeArgv's already-accepted argv a second time, through the
	// trampoline this time, once MemoryLimit is nonzero: an argv already
	// proven acceptable directly that then fails only once the trampoline is
	// added can only be the ceiling, not the flags. Catching that here turns
	// a fault that would otherwise surface as ErrProbeMemoryLimitFailed on
	// the first real probe — an ordinary refusal classifyProbeFailure keeps
	// abandoning the root over, one root at a time, for as long as the
	// ceiling stays wrong — into a boot refusal instead, the same trade #208
	// made for a rejected flag (issue #329).
	//
	// Only reachable when Options.MemoryLimit is set and
	// Options.SkipArgvSelfCheck is false; a caller that skips either never
	// sees it.
	ErrProbeMemoryCeilingUnusable = errors.New("media: ffprobe could not run under the configured memory ceiling")

	// ErrExtractUnavailable reports that the ffmpeg binary could not be found.
	// NewThumbnailer returns it wrapped, the counterpart to ErrProbeUnavailable
	// and told apart from it for the same reason: it is a fact about the
	// deployment rather than about any file.
	//
	// The two are separate values even though one package ships both binaries,
	// because an image installed with only one of them is a real state and the
	// consequences differ. No ffprobe means no scan can index anything; no
	// ffmpeg means a scan indexes normally and generates no thumbnails.
	ErrExtractUnavailable = errors.New("media: ffmpeg was not found")

	// ErrExtractTooLarge reports that ffmpeg printed more image than this
	// package is willing to hold. A scaled-down single frame is tens of
	// kilobytes, so output large enough to reach the cap is a file answering
	// with something other than the thumbnail that was asked for. It costs
	// the file its thumbnail and nothing more.
	ErrExtractTooLarge = errors.New("media: the extracted image exceeded the size limit")

	// ErrNoFrame reports that ffmpeg exited cleanly and wrote nothing.
	//
	// A seek past the end of a shorter-than-advertised file is the case that
	// matters: the container's duration is what fixes the offset, and a
	// container may overstate it. It is a fact about the file rather than about
	// the machine, and it costs that file its thumbnail and nothing more.
	ErrNoFrame = errors.New("media: ffmpeg produced no frame")

	// ErrExtractAllocCeiling reports that ffmpeg exited cleanly having written
	// no frame, and that the same run's stderr carries the shape a
	// thumbnailArgs -max_alloc refusal leaves behind rather than an ordinary
	// past-EOF seek.
	//
	// av_malloc returns NULL on a cap violation and has no way to say why —
	// libavutil reports it exactly the way it would report real ENOMEM under
	// memory pressure, "Cannot allocate memory", glued into an otherwise
	// ordinary demuxing or decoding error line — so ffmpeg exits 0 having
	// decoded nothing, the identical outcome a seek landing past the end of a
	// container that overstates its own duration produces. Extract could not
	// tell the two apart until this existed: both read as ErrNoFrame, so an
	// operator watching maxDecodeAlloc refuse a legitimate 10-bit 4:4:4 frame
	// saw the same log line a shorter-than-advertised file produces, and had
	// no way to know which of "raise the ceiling" and "nothing to do here" was
	// the right response (#210, follow-up from #195).
	//
	// Always returned wrapping ErrNoFrame, never instead of it: errors.Is
	// against ErrNoFrame still matches, so any caller written before this
	// value existed keeps seeing exactly what it always saw. This is the
	// finer answer for a caller that has since been taught the difference.
	// isAllocCeilingRefusal is the heuristic that decides, and its own comment
	// states the limit it cannot resolve on wording alone: the identical
	// string also names genuine memory pressure, which this cannot rule out.
	//
	// Nothing in this package keys a cache on this value — #194, the issue
	// that would have wanted one, was closed not-planned, deliberately, so
	// that a permanently-failing file keeps being retried until a future
	// ffmpeg or bound change reaches it rather than being memoised as broken.
	// This sentinel exists so that whichever retry policy is eventually built
	// can tell "the ceiling refused this" from "this file lies about its
	// length" apart, and key on the one that a raised ceiling actually
	// invalidates.
	ErrExtractAllocCeiling = errors.New("media: ffmpeg exited with no frame after an allocation-ceiling refusal")

	// ErrExtractInterrupted reports that ffmpeg was killed by a signal rather
	// than exiting on its own.
	//
	// The counterpart to ErrProbeInterrupted, and the OOM killer on a Pi is the
	// case that matters here too — more so, because decoding a frame costs far
	// more memory than reading a header does. It says nothing about the file.
	ErrExtractInterrupted = errors.New("media: ffmpeg was killed before it finished")

	// ErrExtractMemoryLimitFailed is ErrProbeMemoryLimitFailed's counterpart
	// for Extract: internal/memlimit's trampoline could not run ffmpeg at
	// all, rather than ffmpeg having run and refused the file. Only
	// reachable when ThumbnailOptions.MemoryLimit is set, which
	// cmd/mediaserver does through ExtractMemoryLimit. It costs the file its
	// picture and nothing more, where its probe-side counterpart stops the
	// scan root: an extraction that never happened leaves the title indexed.
	// A spent process budget comes back wrapped, naming the budget, exactly as
	// for ErrProbeMemoryLimitFailed (#1257); match it with errors.Is.
	ErrExtractMemoryLimitFailed = errors.New("media: the memory-limit trampoline could not run ffmpeg")

	// ErrExtractArgvRejected is ErrProbeArgvRejected's counterpart for
	// NewThumbnailer and thumbnailArgs: the resolved ffmpeg refused one of
	// #195's four additions — -threads, -filter_threads, -max_pixels or
	// -max_alloc — against a synthetic self-test frame, before any file is
	// ever handed to it.
	//
	// Milder than its probe-side counterpart once it does happen — a
	// rejected thumbnailArgs argv costs every title its thumbnail rather than
	// its row — but no less silent without this check: media.Extract turns
	// the rejection into an *ExtractError the scanner logs as a warning and
	// otherwise ignores, one line per file per scan, forever (#194's failure
	// class, and issue #208).
	ErrExtractArgvRejected = errors.New("media: ffmpeg rejected an argument this package requires")

	// ErrExtractDescriptorUnusable is ErrProbeDescriptorUnusable's
	// counterpart for the ffmpeg NewThumbnailer resolves: its own
	// construction-time check (verifyExtractDescriptor) returns an error
	// wrapping this when ffmpeg cannot open probeDescriptorPath at all.
	//
	// Construction is the only place it is ever produced. Extract does not
	// recognise the same failure at runtime the way Probe does, for two
	// reasons that agree: ffmpeg has no -show_error, so all there is to match
	// on is a line of prose whose wording the build chooses, where ffprobe
	// hands descriptorOpenFailed a code and a message as data; and nothing
	// downstream would act on the answer, because a failed extraction costs a
	// picture and never a title (see ExtractError). What that leaves open is
	// a deployment where /dev/fd breaks only after NewThumbnailer has
	// returned: every title loses its thumbnail silently, one warning line
	// per file per scan, the same residual the argv check leaves for a binary
	// that is replaced after it passed.
	ErrExtractDescriptorUnusable = errors.New("media: ffmpeg could not open the file descriptor it was handed")

	// ErrExtractMemoryCeilingUnusable is ErrProbeMemoryCeilingUnusable's
	// counterpart for NewThumbnailer: ThumbnailOptions.MemoryLimit's
	// RLIMIT_AS ceiling is too tight for the resolved ffmpeg to even start
	// under the trampoline, caught at construction (verifyExtractMemoryCeiling)
	// rather than left to surface as ErrExtractMemoryLimitFailed on the first
	// real extraction. Milder in consequence than its probe-side counterpart
	// once it does happen, on the same terms ErrExtractArgvRejected already
	// documents: a wrong ceiling here costs every title its thumbnail, not
	// its row.
	//
	// Only reachable when ThumbnailOptions.MemoryLimit is set and
	// ThumbnailOptions.SkipArgvSelfCheck is false.
	ErrExtractMemoryCeilingUnusable = errors.New("media: ffmpeg could not run under the configured memory ceiling")

	// ErrConvertTooLarge is ErrExtractTooLarge's counterpart for a subtitle
	// conversion: ffmpeg printed more WebVTT than MaxWebVTTBytes allows. A
	// feature film's cues are a few hundred kilobytes, so output at the cap is
	// a file answering with something other than dialogue. It costs the track
	// its cached subtitle and nothing more.
	ErrConvertTooLarge = errors.New("media: the converted WebVTT exceeded the size limit")

	// ErrNoWebVTT is ErrNoFrame's counterpart for a conversion: ffmpeg exited
	// cleanly and what it printed does not begin with the WEBVTT signature. A
	// track with no cues is not this — the webvtt muxer writes its header
	// regardless, and such a file is cached — so what it reports is output that
	// is not a subtitle file at all. Caching it would serve a player something
	// a <track> element refuses, under a name nothing ever regenerates.
	ErrNoWebVTT = errors.New("media: ffmpeg produced no WebVTT")

	// ErrConvertArgvRejected is ErrExtractArgvRejected's counterpart for
	// NewSubtitleConverter: the resolved ffmpeg could not convert a staged
	// SubRip file through the argv every conversion runs — a build without the
	// srt demuxer or the webvtt encoder, or one rejecting a flag — found once
	// at construction rather than once per track per scan for ever.
	ErrConvertArgvRejected = errors.New("media: ffmpeg could not run the subtitle conversion this package requires")

	// ErrConvertMemoryCeilingUnusable is ErrExtractMemoryCeilingUnusable's
	// counterpart for NewSubtitleConverter: the configured RLIMIT_AS ceiling is
	// too tight for ffmpeg to start under the trampoline. Only reachable when
	// SubtitleConverterOptions.MemoryLimit is set and SkipArgvSelfCheck is not.
	ErrConvertMemoryCeilingUnusable = errors.New("media: ffmpeg could not convert subtitles under the configured memory ceiling")
)

// ProbeError reports that ffprobe ran and refused the file — it is not media,
// or it is media this build of ffprobe cannot demux.
//
// A file that probes cleanly but will not direct-play is not this: that is a
// verdict, carried by Info.Playable and Info.PlayabilityReason. This error means
// there was nothing to render a verdict about.
//
// Code and Message come from ffprobe's own -show_error object rather than from
// its stderr, and that is load-bearing. The scanner turns this error into an
// unmatched_file row and the contract serves that row's reason to clients, so
// what travels out has to be a bounded statement of the fault rather than a
// line of ffmpeg's own prose — which arrives with the input argument glued to
// the front ("/dev/fd/3: Invalid data found when processing input", since
// probeDescriptorPath is what the argv names these days rather than the file's
// own path) and in wording the build chooses. The -show_error object names the
// fault and nothing else, so it is safe the whole way out. Stderr is logged
// inside this package and goes no further.
type ProbeError struct {
	// ExitCode is the status ffprobe exited with, always positive. A process
	// killed by a signal never reaches this type — that is ErrProbeInterrupted,
	// because it is a fact about the machine rather than about the file.
	ExitCode int
	// Code is ffprobe's own error code: a negative errno for an operating-system
	// failure, an AVERROR otherwise. Zero when ffprobe printed no error object.
	Code int
	// Message is ffprobe's one-line description of the fault, such as "Invalid
	// data found when processing input". Empty when ffprobe printed no error
	// object — either because it failed before it had anything to report, or
	// because probeArgs' own decode bound cut it off partway through a
	// document it had already begun printing, leaving nothing to parse (#206).
	Message string
}

// Error renders the fault without disclosing which file it was, so that the
// string is safe to persist and to serve.
func (e *ProbeError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("ffprobe exited with status %d", e.ExitCode)
	}
	return "ffprobe rejected the file: " + e.Message
}

// Unexplained reports whether ffprobe refused the file without an
// explanation, as opposed to one that includes -show_error's message. This
// is the same empty-Message test Error uses to choose its fallback
// rendering; callers outside this package should ask through this method
// rather than comparing e.Message to "" themselves, so the meaning of an
// empty Message stays defined in one place.
func (e *ProbeError) Unexplained() bool { return e.Message == "" }

// averrorENOMEM is AVERROR(ENOMEM), the ProbeError.Code ffprobe reports when
// an allocation fails, which under Options.MemoryLimit is the RLIMIT_AS
// ceiling refusing it (ErrProbeMemoryCeiling). Portable for the reason
// descriptorOpenFailedCases' codes are: AVERROR(e) is -e, and Linux and
// Darwin both number ENOMEM 12. The code alone decides, not the message: a
// ceiling refusal is the safe direction to be wrong in, and libavutil's
// strerror wording is not something to depend on here.
const averrorENOMEM = -12

// descriptorOpenFailedCases maps each ProbeError.Code this package recognizes
// as a failed open of probeDescriptorPath to the one ProbeError.Message
// ffprobe's own -show_error object pairs it with — a map rather than a list
// of pairs so a second entry for the same code is a compile-time duplicate-key
// error rather than a silently-inert row: this predicate's whole premise is
// one message per errno.
//
// -2 is AVERROR(ENOENT) (issue #324, a hardened base image or a missing /proc
// mount); -13 is AVERROR(EACCES) (issue #332, an LSM/seccomp policy or a
// restrictive container profile that lets the path resolve but denies
// opening it). Both are portable despite being magic numbers, on two
// coinciding facts rather than one: AVERROR(e) is -e for a POSIX errno on
// every platform this package targets (darwin and linux/arm64), and Linux
// and Darwin both assign ENOENT 2 and EACCES 13 — a shared Unix inheritance
// POSIX itself only requires by name, not by number. Either fact alone would
// leave the other magic number unexplained.
//
// descriptorOpenFailed is this table's only reader. A further entry added
// here has to be the exact phrase libavutil's own strerror fallback prints
// for that errno, byte for byte — never ffmpeg's own prose — or the row is
// either dead weight or, worse, matches an ordinary per-file refusal and
// abandons the scan root over it.
var descriptorOpenFailedCases = map[int]string{
	-2:  "No such file or directory",
	-13: "Permission denied",
}

// descriptorOpenFailed reports whether e is ffprobe's own signal that it
// could not open probeDescriptorPath at all, rather than an ordinary refusal
// of what was inside it.
//
// Both halves of the match are load-bearing. A bare code is cheap to arrive
// at by coincidence from an unrelated fault, so the message is required
// alongside it, on the same "match the one exact phrase this failure actually
// produces rather than infer it from a broader signal" rule escapesRoot
// applies to os.Root's own unexported sentinel (issue #96).
//
// Neither phrase is ffmpeg's own prose, which is what makes requiring it
// cheap rather than brittle: av_strerror falls back to the C library's
// strerror for an errno-shaped AVERROR, and every child this package forks
// runs with an empty environment (Prober.run, runDescriptorSelfCheck), or
// through the trampoline with only a malloc arena cap (memlimit's targetEnv),
// so no locale can translate either text out from under this match.
//
// Load-bearing on the caller already holding a verified, already-open file
// handle by the time ffprobe runs against it: Probe only ever reaches output
// after openInRoot has succeeded, and verifyProbeDescriptor stages its own
// throwaway file before the exec that might report this. So neither shape can
// be a file named by a caller's relPath — no such name ever reaches ffprobe's
// argv (issues #324, #332).
//
// Neither shape is sufficient on its own at runtime, though, only necessary:
// probeArgs carries no -format_whitelist, so a file whose bytes are an HLS
// playlist or ffconcat script can itself name a segment that is missing or
// unreadable, producing one of descriptorOpenFailedCases' own pairs for a
// path nested in the file's content rather than for probeDescriptorPath. A
// true answer from this function alone cannot tell the two apart; that is
// why Prober.output also requires ffprobe's diagnostic line to name the
// operand before it reclassifies. verifyProbeDescriptor needs no such second
// check, because its own throwaway file carries no references of its own.
//
// AVERROR(EACCES) carries one residual the ENOENT half never could, on
// Linux specifically: /dev/fd/N is a magic link to the held descriptor's own
// inode, and re-opening a magic link re-runs a permission check against
// whatever that inode's mode is now — unlike ENOENT, which a magic link to
// an already-open, already-unlinkable file cannot produce no matter what
// changes after openInRoot succeeds. A permission or ACL change on the
// file itself, mid-scan, is thin ground to stand a whole-root abort on, so
// Probe no longer stands one on this answer alone: it re-runs
// checkProbeDescriptor first, and blames the file when that passes (#784).
//
// A nil e answers false, so a caller may ask before it has decided it has an
// error worth building.
func descriptorOpenFailed(e *ProbeError) bool {
	if e == nil {
		return false
	}
	// The comma-ok is load-bearing, not merely idiomatic: without it, a
	// zero-valued ProbeError (Code 0, Message "") would need entry 0 to be
	// absent from the map to read as false by luck of Go's zero value rather
	// than by the map answering "no such code". #206's cut-off-document shape
	// is exactly that zero value, and it must never abort a scan root.
	message, ok := descriptorOpenFailedCases[e.Code]
	return ok && e.Message == message
}

// ExtractError reports that ffmpeg ran and refused the file — there was no frame
// in it to grab, or none this build of ffmpeg can decode. SubtitleConverter
// returns it on the same terms, for a track or sidecar ffmpeg could not turn
// into WebVTT.
//
// It carries only the exit status, where ProbeError also carries a message.
// ffprobe has -show_error, which states a fault as data on stdout; ffmpeg has
// no equivalent and writes prose to stderr with its input argument glued into
// it — probeDescriptorPath rather than the file's own path these days, so what
// stops those lines travelling further is not that they would disclose the
// mount but that nothing here will serve a client a sentence the ffmpeg build
// chooses the wording of. They are logged inside this package and go no
// further, so what is left to report out here is the status.
//
// That costs nothing this server acts on: unlike a probe failure, which decides
// whether a file is a title at all, a failed run only ever costs a thumbnail or
// one track's cached subtitle. Nothing branches on why; the scanner branches on
// the type alone, recording a refused conversion's Error text as the track's
// unsupported reason so it is not retried until the file changes.
type ExtractError struct {
	// ExitCode is the status ffmpeg exited with, always positive. A process
	// killed by a signal never reaches this type — that is ErrExtractInterrupted.
	ExitCode int
}

// Error renders the fault without disclosing which file it was, so that the
// string is safe to log beside a title's name and to store on a subtitle row.
func (e *ExtractError) Error() string {
	return fmt.Sprintf("ffmpeg exited with status %d", e.ExitCode)
}
