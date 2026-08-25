// Package media inspects the files on the mount. Two things: running ffprobe
// over a file, once, and turning what it says into the fields the index holds
// and a verdict on whether the file can be played; and running ffmpeg over it to
// grab the single frame a scan caches as that title's thumbnail.
//
// Nothing here re-encodes or rewrites anything on the mount. ADR 0005 makes
// direct play the whole playback model and the mount is read-only in any case,
// so this package reads and reports; the one thing it produces is a thumbnail,
// which is a new image handed back to the caller rather than a change to
// anything it read. ADR 0005 names that as the sole use of ffmpeg here.
//
// # What one probe learns
//
// Probe returns an Info: container, video and audio codec, duration, frame
// size, bitrate, a faststart flag, and the verdict. Those fields mirror the
// probe-derived half of library.MediaFile, so the scanner copies them across
// and stamps its own ProbedAt — which is why Info has no timestamp of its own
// and this package needs no clock.
//
// Every field but Playable and its reason is a pointer, and nil means the file
// reports nothing. That is a real state rather than a defensive one: a container
// can omit its bitrate, and the schema makes those columns nullable precisely so
// that an honest "unknown" is expressible. Nothing here synthesises a value it
// was not told — a bitrate is not computed from size over duration.
//
// # Where the container name comes from
//
// One demuxer in ffmpeg covers the entire MP4 family, and it reports itself as
// "mov,mp4,m4a,3gp,3g2,mj2" for every member. So ffprobe cannot tell an .mp4
// from an .m4v, and the file's own extension is the only thing that can. When
// the format name lists "mp4" among its members, the extension is what Container
// reports; when it does not, Container carries the format name verbatim and the
// file is not playable.
//
// The extension is allowlisted rather than passed through. It is the one piece
// of a filename that reaches a required field of the API, and a field the
// contract describes as holding mp4 or m4v should not be able to hold whatever
// followed the last dot.
//
// It is taken from the relative path the caller supplied — the name the index
// holds — and never from anything the filesystem resolved on the way to the
// bytes. So a file swapped for a link to something else still reports the
// container of the name it is indexed under, rather than of whatever was read.
//
// format.tags.major_brand would let a QuickTime file hiding behind an .mp4 name
// be spotted. It is deliberately not consulted: such a file, if it holds H.264
// and AAC, plays in Safari exactly like any other, so acting on the brand would
// flag a file that works.
//
// # Faststart is read, not fixed
//
// ffprobe does not report where the moov atom sits, so scanFaststart walks the
// top-level box headers directly. moov before mdat means playback can begin
// before the whole file has been read, which over a network mount is the
// difference between starting now and starting after the file has streamed
// through once.
//
// It is recorded and nothing more. Fixing it means rewriting the file, and the
// NAS is mounted read-only by design (ADR 0001). A file whose layout could not
// be read reports nil rather than false, because false would assert a layout
// that is not there.
//
// # The playability verdict
//
// The library is expected to be uniformly H.264 or HEVC video with AAC audio in
// MP4. Anything else is still indexed, but comes back with Playable false and a
// reason, so that it surfaces in a scan report instead of failing under a
// viewer's finger. The rules run in a fixed order — container, then the video
// track, then the audio track — because a file can break several at once and the
// reason it reports has to be the same on every ffprobe build.
//
// Two selection rules do most of the work. A video stream that is cover art is
// skipped, so a file carrying only artwork and a soundtrack reads as having no
// video rather than as a still image; and where a file offers several audio
// tracks, the one the muxer marked default decides the verdict, so a second
// AC-3 track cannot condemn a file whose primary AAC track plays.
//
// Reason strings are persisted in media_file.playability_reason and served in
// the 409 that getStreamUrl returns, which makes them API text: they live
// together in verdict.go, they name only identifiers out of ffprobe's own
// tables, and they never contain a filename.
//
// # Opening a file
//
// Probe is given a library root and a relative path rather than one absolute
// path, because it opens the file beneath that root with os.Root instead of
// composing a path and checking it afterwards. The mount is writable by anyone
// on the share, and a check validates the path this process composed while the
// kernel resolves the one on disk — every component of which could have become a
// symbolic link since the scanner's walk classified it. os.Root refuses an escape
// at each component as it resolves, which is a guarantee a check cannot
// reconstruct. internal/streaming opens the same files the same way, for the same
// reasons, on the read side.
//
// Three steps, doing three different jobs:
//
// The lstat states the policy. Only a regular file is probed, which refuses a
// directory, a device node, a socket, a named pipe and a symbolic link as the
// final component — including one pointing back inside the root, which os.Root
// would otherwise follow, since it refuses only an escape. What the walk saw was
// a regular file, so anything else standing in its place is a substitution.
//
// The open bounds the call. It carries O_NONBLOCK, because open(2) on a named
// pipe waits for a writer and no context cancels a syscall stuck in the kernel:
// with two probe slots, two substituted pipes would take both for the life of the
// process and every later scan would be refused as one already running. On a
// regular file the flag does nothing to the reads that follow.
//
// The fstat decides. The lstat above is advisory by construction — the entry can
// change between the two — so what the verdict is actually taken on is the
// descriptor, not the name. That is what closes the window rather than narrowing
// it: whatever was substituted in between, what gets probed is a regular file
// inside the root, or the probe fails with ErrNotRegularFile.
//
// # One frame, and what fixes which
//
// Extract seeks a tenth of the way into the runtime and takes one frame, scales
// it and returns it as JPEG bytes. A tenth is far enough in to be past a black
// lead-in, a distributor card or an opening title, and not so far as to give
// anything away; a fraction rather than a fixed number of seconds, so a
// twenty-minute episode and a three-hour film are both sampled somewhere
// representative.
//
// The runtime comes from the caller, which read it from the probe. A file that
// reported none is refused rather than sampled at zero: the offset is the whole
// of what makes the frame worth having, and an identifier derived from the file
// is stable, so a frame taken at the wrong place would be cached for ever rather
// than corrected on the next scan.
//
// ThumbnailRecipe names those parameters, and exists so that a caller can fold
// it into the identifier it stores. Changing the offset, the scale or the
// quality means bumping it, which invalidates every cached image by construction
// instead of leaving a library split between two generations with no way to tell
// them apart.
//
// Not every argv change does. A flag that decides which files yield a frame at
// all — a whitelist, a stream selector, a resource bound — leaves every frame
// that is still produced byte-identical, so bumping for one would re-extract a
// household's whole library to arrive back where it started.
//
// The bytes come back on ffmpeg's standard output rather than through a path it
// was given. So the one process here that parses bytes nobody in this repository
// wrote is never able to create a file: where the image ends up is the caller's
// decision and the caller's syscall.
//
// A clean exit is not taken as proof of an image. ffmpeg exits zero having
// written nothing when the seek lands past the end of the stream, which a
// container overstating its duration produces, so the output is checked for the
// JPEG start-of-image marker instead.
//
// # Errors
//
// The outcomes are not interchangeable, because the response to each differs. No
// ffprobe on the machine is New's problem, reported once, wrapping
// ErrProbeUnavailable. A file ffprobe refuses is a *ProbeError from Probe, and
// belongs recorded against that file. Output that will not parse
// (ErrMalformedOutput) or exceeds the cap (ErrOutputTooLarge), and an ffprobe
// killed by a signal (ErrProbeInterrupted), say nothing about the file and
// everything about the machine — they are reasons to stop a scan, not to blame a
// title. And a file that probes cleanly but will not direct-play is not an error
// at all: it is a verdict.
//
// No error leaving this package names the file, including the filesystem ones —
// an *fs.PathError renders the absolute path, so Probe unwraps it to the bare
// cause, which keeps errors.Is against fs.ErrNotExist working while dropping the
// mount layout.
//
// ProbeError carries ffprobe's own -show_error object rather than its stderr,
// and that choice is load-bearing. ffprobe prefixes every stderr line with the
// absolute path it was handed; the scanner turns a ProbeError into an
// unmatched_file row; and the contract serves that row's reason to clients.
// Passing stderr through would publish the mount layout. The -show_error object
// names the fault and nothing else, so it is safe the whole way out. Stderr is
// logged here and goes no further.
//
// The extraction side has the same shape and one asymmetry. No ffmpeg on the
// machine is NewThumbnailer's problem, wrapping ErrExtractUnavailable; a file
// ffmpeg refuses is an *ExtractError; output past the cap is ErrExtractTooLarge,
// an ffmpeg killed by a signal is ErrExtractInterrupted, and a clean exit that
// produced no frame is ErrNoFrame.
//
// The asymmetry is that ExtractError carries an exit status and nothing else,
// where ProbeError carries a description. ffmpeg has no -show_error, so there is
// no path-free account of the fault to be had — every line it writes has the
// input path glued to the front. That costs nothing, because nothing acts on
// why: a probe failure decides whether a file is a title at all, while a failed
// extraction only ever costs a picture. It also means the rule above holds here
// by construction rather than by care.
//
// # Cost, and reading files nobody in the household wrote
//
// Each Probe forks a process and holds one file handle for as long as it runs,
// so the caller is what bounds concurrency. Each Extract does the same and costs
// far more while it does: a probe reads a header, where an extraction seeks into
// the file and decodes a frame, which is why it carries its own and longer
// deadline and why internal/scanner runs one at a time against two probes. That
// one is a core rather than a process: the decoder and the filtergraph are each
// held to a single thread, so a concurrency of one means one core of decoding
// and scaling rather than a child free to take every core the Pi has.
//
// Each probe is bounded in time end to end, ffprobe's environment is emptied so
// that a compromised child inherits no secret, and what it prints is capped — so
// a file crafted to hang or to print gigabytes costs one slot for one timeout
// rather than the scan.
//
// The two binaries are given deliberately different input policies, and the
// difference is a duty rather than an oversight. Both are held to
// -protocol_whitelist file, so neither can be steered onto the network. Only the
// extraction also carries -format_whitelist: a demuxer is chosen by content, so
// a file the household wrote can be an ffconcat script or an HLS playlist
// whatever it is named. The probe cannot refuse those, because ADR 0005 requires
// a file this server will not play to be recorded with a reason a human can act
// on, and finding the reason means demuxing it. An extraction owes nobody that
// explanation — a failure costs a picture and nothing branches on why — so it
// refuses everything outside the family this server plays.
//
// The frame size is the second term of the same asymmetry. A probe must read a
// geometry and report it, however implausible, because that number is a fact
// about the file the contract serves; an extraction may decline to act on it.
// One budget is stated once and asked twice — by internal/scanner before it
// forks anything, through DecodableGeometry, and by the decoder itself through
// -max_pixels, which refuses before the frame buffers exist. The two ask on
// different evidence: the first on what the header claimed, the second on what
// the bitstream turned out to hold.
//
// The output cap bounds what this process holds, not what ffprobe allocates
// while demuxing. A file that makes ffprobe itself exhaust memory is bounded by
// the timeout and by whatever limit the container imposes on it, not by anything
// here.
//
// ffmpeg, which is the one of the two that decodes, is bounded further. It is
// held to one decode thread and one filter thread, to a picture no larger than
// maxDecodePixels, and to maxDecodeAlloc for any single block — so the
// allocation an oversized geometry would ask for is refused rather than
// attempted. What none of that bounds is the process's total resident size: a
// thousand allocations inside the ceiling still add up, and nothing here counts
// them (#204).
//
// The box walk applies the same caution to bytes this process reads itself: only
// fixed-size headers are read, nothing is ever allocated from a length the file
// supplied, and anything that stops looking like MP4 ends the walk with nil.
//
// Four limits are known and accepted. A frame inside the pixel budget can still
// be expensive to decode, for two reasons that compound. The budget is counted in
// pixels, so bit depth and chroma are the file's to pick and one frame's cost
// varies several times over inside it (#205); and -max_pixels bounds one picture
// while -max_alloc bounds one block, so neither bounds the reference list behind
// them. A 4K stream with a deep buffer costs hundreds of megabytes in many
// separate allocations on a machine that has a gigabyte — the total nothing
// counts, as above. The deadline bounds only how long it is held. A file
// rotated by a display matrix reports its coded orientation, because nothing
// here reads the matrix. A read against a wedged SMB mount can block past any
// deadline — the timeout bounds
// ffprobe, and O_NONBLOCK bounds the open, but no context cancels a syscall
// already stuck in the kernel.
//
// And ffprobe re-opens by path. This package opens the file beneath its library
// root and decides on the descriptor it got, then hands ffprobe the same path as
// an argument — but the child resolves that path itself, following a symbolic
// link at every component, with none of the root scoping applied here. A
// substitution winning the window between this package's fstat and the child's
// open therefore has ffprobe describe a different inode, possibly one outside the
// root, and its codecs, duration, frame size and bitrate would be recorded
// against a file that is still in the library. What cannot be affected is the
// size, the box layout behind Faststart and the container name: those come from
// the verified descriptor and from the stored name. Closing the rest means
// handing the descriptor to the child as /dev/fd/N, which changes the argv this
// package documents and needs proving against the ffmpeg build the add-on ships;
// issue #95 is where that goes.
//
// Extract has the same hole and a worse consequence. It opens under the root the
// same way and hands ffmpeg the same path, so a substitution winning the same
// window has a frame decoded out of a different inode — and unlike a probe's
// codec fields, that frame is written into the cache and is what the household
// is shown as the title's picture. The identifier it is cached under is derived
// from the file the index names, so nothing later notices the disagreement.
// Handing the child a descriptor closes both at once, which is why issue #95 is
// one issue rather than two.
//
// One reporting gap goes with it. ErrNotRegularFile covers the final path
// component; an intermediate directory that has become a link out of the root
// fails further down, in a way the scanner cannot currently tell from an
// unreadable file, so the household is told the wrong one of two true things.
// Issue #96 is where that is settled.
package media
