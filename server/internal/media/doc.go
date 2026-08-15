// Package media inspects the files on the mount. Today that is one thing:
// running ffprobe over a file, once, and turning what it says into the fields
// the index holds and a verdict on whether the file can be played.
//
// Nothing here decodes, re-encodes or rewrites anything. ADR 0005 makes direct
// play the whole playback model, and the mount is read-only in any case, so this
// package reads and reports and never acts on what it finds.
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
// # Cost, and reading files nobody in the household wrote
//
// Each Probe forks a process and holds one file handle for as long as it runs,
// so the caller is what bounds concurrency. Each probe is bounded in time end to
// end, ffprobe's environment is emptied so that a compromised child inherits no
// secret, and what it prints is capped — so a file crafted to hang or to print
// gigabytes costs one slot for one timeout rather than the scan.
//
// The cap bounds what this process holds, not what ffprobe allocates while
// demuxing. A file that makes ffprobe itself exhaust memory is bounded by the
// timeout and by whatever limit the container imposes on it, not by anything
// here.
//
// The box walk applies the same caution to bytes this process reads itself: only
// fixed-size headers are read, nothing is ever allocated from a length the file
// supplied, and anything that stops looking like MP4 ends the walk with nil.
//
// Three limits are known and accepted. A file rotated by a display matrix
// reports its coded orientation, because nothing here reads the matrix. A read
// against a wedged SMB mount can block past any deadline — the timeout bounds
// ffprobe, but no context cancels a syscall stuck in the kernel. And the handle
// the box walk reads is opened before ffprobe runs, while ffprobe re-opens by
// path, so a file replaced mid-probe could have its layout and its codecs
// described from two different inodes; on a read-only mount that is close to
// theoretical.
package media
