// Package media inspects the files on the mount. Five things: running ffprobe
// over a file, once, and turning what it says into the fields the index holds
// and a verdict on whether the file can be played; running ffmpeg over it to
// grab the single frame a scan caches as that title's thumbnail; running
// ffmpeg once more over a subtitle track — a stream inside the file, or a
// .srt, .vtt or .ass sidecar beside it — to produce the WebVTT a scan caches
// for the player (SubtitleConverter, #607); reading the plot and the <genre>
// elements out of the Kodi-style .nfo sidecar beside a title (ReadSidecar);
// and opening a subtitle sidecar, without reading a byte of it, for the size
// and modification time a rescan compares (CheckSubtitleSidecar, #606). The
// last two live here rather than in the scanner because they open the file on
// the same root-confined terms the first three do — see openInRoot — and a
// further copy of that policy is the thing to avoid.
//
// Nothing here re-encodes or rewrites anything on the mount. ADR 0005 makes
// direct play the whole playback model and the mount is read-only in any case,
// so this package reads and reports; the two things it produces are a
// thumbnail and a WebVTT file, each new bytes handed back to the caller rather
// than a change to anything it read. ADR 0005 names the frame as the sole use
// of ffmpeg here, and ADR 0019 adds the subtitle conversion as the one
// exception: text cues re-serialised once at scan time, never a picture or a
// sound re-encoded.
//
// # What one probe learns
//
// Probe returns an Info: container, video and audio codec, duration, frame
// size, bitrate, a faststart flag, and the verdict — and three further fields
// nothing serves to a client, which are there for what a frame of the file
// would cost this machine and which stream it would be taken from: the storage
// pixel format, the source sample depth, and the selected video stream's own
// ffprobe index. Those fields mirror the probe-derived half of
// library.MediaFile, so the scanner copies them across and stamps its own
// ProbedAt — which is why Info has no timestamp of its own and this package
// needs no clock.
//
// Info also lists every audio and subtitle track with an index, language,
// title, default and forced flags, for audio a channel count and for subtitles
// a hearing-impaired flag read off either the hearing_impaired or the captions
// disposition, or off an eia_608 closed-caption codec, which arrives with
// neither (tracks.go, #604, #630, #632, #633) — the tracks a player will let a
// viewer choose between (ADR 0019). Those lists mirror library.AudioTrack and
// library.SubtitleTrack, which the scanner stores per file (#605). A track's
// language and title are untrusted text from the share like any tag, so a
// title is cleaned to one line and a language that is not a two- or
// three-letter code, optionally with a script and a region, or is und or zxx,
// is nil. A language that is one comes back in naming.LanguageCode's canonical
// form, so a file's deu and ger tracks both read de (#623) and a pt-br one
// pt-BR (#625).
//
// The same probe also reads what the file says about itself. ffprobe's
// -show_format already prints the container's metadata as format.tags, so
// nine descriptive fields — title, year, genre, description, show, season,
// episode, episode identifier and media kind, the iTunes atoms ©nam through
// stik — cost no second process (tags.go, #598). This package records them and
// decides nothing from them; internal/scanner is what indexes from them, giving
// a usable tag precedence over the .nfo sidecar and the path, field by field
// (#599, ADR 0021). A tag is untrusted text from the share, so it is cleaned the way a
// sidecar plot is, a number is range-checked, and anything that does not
// survive either is nil rather than a failed probe. No tag reaches
// PlayabilityReason.
//
// Every scalar field but Playable and its reason is a pointer, and nil means
// the file reports nothing. That is a real state rather than a defensive one: a container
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
// be spotted. It is deliberately not consulted, though the descriptive tags
// beside it now are: such a file, if it holds H.264 and AAC, plays in Safari
// exactly like any other, so acting on the brand would flag a file that works.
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
// Each listed audio track also gets a verdict of its own, from the same audio
// rules in the same words. It is information alongside the file's verdict,
// never an input to it: an AAC track behind an AC-3 default does not make the
// file playable, because the player would start on the default and play no
// sound (ADR 0019). Subtitle tracks carry no verdict here and never affect the
// file's.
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
// That refusal arrives without a sentinel anything here can match on. It is an
// *fs.PathError, so it looks like an ordinary filesystem failure, but its cause
// is os's own unexported errPathEscapes — neither fs.ErrNotExist nor
// fs.ErrPermission, and no exported value to compare against. So it is
// recognised explicitly, by the one phrase it renders as, and reported as
// ErrNotRegularFile: an intermediate directory that has become a link out of
// the root stands on the same footing as a substituted final component, rather
// than leaving the household told that a substitution merely could not be read
// (issue #96). An intermediate directory replaced by a non-directory instead of
// a link gets the same treatment, matched on syscall.ENOTDIR rather than on a
// message (issue #326).
//
// The root itself is checked before any of that. The walk confirms it once per
// scan (#279), but every probe reopens it by name afterwards, and os.OpenRoot
// follows a symbolic link — so a root swapped for one mid-scan would have its
// files probed and their frames cached from wherever the link points. openInRoot
// opens the root through internal/rootdir, which refuses one that is not a
// directory by lstat or whose opened descriptor is not the directory that lstat
// saw, and reports either as ErrNotRegularFile: the file the walk classified is
// not the one that would be opened. internal/streaming makes the identical check
// per request (#351).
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
// And that descriptor is what ffprobe or ffmpeg actually reads. It reaches the
// child over cmd.ExtraFiles, and the argv names it by the /dev/fd/N operand
// attachDescriptor derives from the index it took in that slice — /dev/fd/3
// today, which the kernel resolves back to that open file rather than
// walking a name for itself. Nothing downstream of the fstat above re-opens
// anything by name, so the file this package decided on is the file the child
// describes or takes a frame from — not whatever the stored name happens to
// resolve to by the time the child gets to it.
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
// all — a whitelist, a resource bound — leaves every frame that is still
// produced byte-identical, so bumping for one would re-extract a household's
// whole library to arrive back where it started.
//
// A stream selector is not in that class, and used to be listed as though it
// were. Which stream -map targets decides which pixels the frame is made of, so
// two files that decode cleanly under both the old rule and the new one can
// still end up with different pictures where the two rules disagree about them.
// jpeg-v2 is that case and the first of it: -map asks for the exact stream the
// probe selected, by its ffprobe index, in place of the first stream ffmpeg
// finds that is not an attached picture (#207). A file where the two disagreed
// had its cached thumbnail made from the wrong stream, silently, and only the
// bump replaces it. See ThumbnailRecipe for the precedent in full.
//
// # A cover from a poster
//
// ComposePoster is the Thumbnailer's second picture (ADR 0043). It takes a
// season's poster file, a still image the household put in the library, and
// returns a 640x360 JPEG: the whole poster, scaled to fit and centred, over a
// blurred, enlarged copy of itself, so a portrait poster fills a 16:9 card
// without being cropped. PosterRecipe names that composition as ThumbnailRecipe
// names a frame's, under a name of its own.
//
// ComposePortraitPoster is the third (ADR 0046), from the same poster file and
// for a card that is itself portrait: a 480x720 JPEG of the poster cropped to
// its largest centred 2:3 region, with nothing added around it, under
// PortraitPosterRecipe. Everything said of ComposePoster below holds for it;
// only the filter graph differs.
//
// ComposeEmbeddedPortrait is the fourth (#111, ADR 0047): the same portrait,
// made of the cover art a video file carries instead of a poster file beside
// it. A probe records where that picture is, Info.CoverStreamIndex, the first
// attached picture that is a JPEG or a PNG, which is how an MP4 or M4V covr
// atom reads; a caller passes the number back, and the argv
// (embeddedPortraitArgs) maps it. It reads a video, so it demuxes the MP4
// family as Extract does and applies no MaxPosterBytes, and it skips ffmpeg's
// stream analysis, which would open a decoder for the feature and the audio.
// The decoder allow list is still a poster's, so an index that names anything
// but a JPEG or PNG picture is refused. It carries EmbeddedPortraitRecipe, and
// has no startup check of its own: the demuxer, the two decoders and the graph
// are each proven by a check that already runs, and it composes nothing where
// the poster check failed. What follows is said of a poster file; of it, the
// guards hold for an embedded cover and the demuxer list and size cap do not.
//
// It is the same run in every respect that guards one: the poster is opened
// inside the library root and handed over as a descriptor, the child is the
// unprivileged, memory-bounded one, the output is capped and checked for the
// JPEG marker, and no error names the file. What differs is the argv
// (posterArgs), which admits the JPEG and PNG demuxers and decoders and nothing
// else, and a cap on the poster's own size (MaxPosterBytes) taken from the
// descriptor before anything runs. The poster's bytes are decoded and thrown
// away; what a caller caches was encoded here.
//
// That size cap is checked once, on the opened descriptor, and is an accepted
// risk past that point (#88): ffmpeg reads the descriptor itself, so a writer
// on the share who appends to the poster after the check can make it read more
// than MaxPosterBytes. The run stays bounded all the same — by its timeout,
// the child's memory ceiling, -max_pixels and -max_alloc on what is decoded,
// and the cap on what is written — so the cost is time on one run, paid by a
// scan, to someone who could already write any file into the library. Handing
// ffmpeg a length-limited pipe instead would close it at the price of a second
// way of passing input, which a pipe re-opened as /dev/fd/N under the child's
// own uid would also have to survive.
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
// belongs recorded against that file. Output past the cap (ErrOutputTooLarge) is
// attributable to the file the same way — ffprobe read it and had that much to
// say — but the scanner keeps the file's existing row rather than treating that
// as grounds to remove the title: deleting a title the household may still be
// able to watch is the worse thing to be wrong about. Output that will not parse
// (ErrMalformedOutput) and an ffprobe killed by a signal (ErrProbeInterrupted) are
// a different case: they say nothing about the file and everything about the
// machine — reasons to stop a scan, not to blame a title. ErrProbeMemoryLimitFailed
// belongs to that group and is the one member of it that is not about ffprobe at
// all: internal/memlimit's trampoline could not apply its ceiling, or could not
// start the binary, so no file was ever read and the next file would fail
// identically (#212). ErrProbeMemoryCeiling sits between a *ProbeError and that
// machine group: ffprobe did run and explained its refusal, AVERROR(ENOMEM), but
// under Options.MemoryLimit what it explained is the ceiling, so it is returned
// in place of the *ProbeError and the scanner keeps the title rather than
// blaming it (#741). And a file that probes cleanly but will not direct-play is
// not an error at all: it is a verdict.
//
// ErrProbeArgvRejected is not one of Probe's own outcomes at all: New returns
// it, once, if the resolved ffprobe refuses probeArgs' own resource bounds
// against a synthetic self-test frame — see New's own doc comment and
// selfcheck.go. It exists so that an ffprobe too old, or too differently
// built, to run this package's argv fails a deployment at startup rather
// than at the first scan's first file, and — because a rejected probeArgs
// argv fails identically for every file — rather than at a full rescan's
// mass deletion of a library whose every probe just started failing (#208).
//
// ErrProbeDescriptorUnusable is a machine-level fault of the same family and
// the one that arrives wearing a file's clothes: ffprobe reports a failed
// open of probeDescriptorPath through the very -show_error object it reports
// a corrupt file through, so nothing about the shape says the deployment
// rather than the title. New catches it at construction against the same
// synthetic self-test the argv check uses (selfcheck.go), and Probe
// recognises it again at runtime for a /dev/fd that stops resolving later —
// which is what lets scanner.classifyProbeFailure stop the root instead of
// recording an explained refusal against every file at once and letting the
// next full rescan delete them all (#324). ErrExtractDescriptorUnusable is
// its extraction-side counterpart and exists only at construction: ffmpeg's
// failed open is prose rather than data, and one that slips past costs
// pictures rather than titles.
//
// ErrProbeMemoryCeilingUnusable exists only at construction too, and only
// when Options.MemoryLimit is nonzero: New reruns the same argv the argv
// check already proved acceptable directly, this time through
// internal/memlimit's trampoline, so a failure that appears only once the
// trampoline is added can be read as the configured RLIMIT_AS ceiling and
// nothing else. Without it, that ceiling only surfaces later, against a real
// file, as ErrProbeMemoryLimitFailed — the identical fact, discovered one
// scan root at a time instead of once at boot (#329).
// ErrExtractMemoryCeilingUnusable is its extraction-side counterpart, on the
// same terms ErrExtractArgvRejected already stands to ErrProbeArgvRejected:
// milder once it happens, since a wrong ceiling costs every title its
// thumbnail rather than its row.
//
// ErrNotRegularFile belongs to the file's side of that split, and is the one
// outcome no child process is ever started for: whatever stands in the file's
// place is refused before ffprobe is forked, whether that is the last component
// or a directory above it that now leaves the root. What reaches the household
// names the file the probe was for and never the component that escaped. This
// package has no vocabulary for that difference and the scanner has one reason
// for both, so the two are answered identically on purpose rather than for want
// of the information.
//
// No error leaving this package names the file, including the filesystem ones —
// an *fs.PathError renders the absolute path, so Probe unwraps it to the bare
// cause, which keeps errors.Is against fs.ErrNotExist working while dropping the
// mount layout.
//
// ProbeError carries ffprobe's own -show_error object rather than its stderr,
// and that choice is load-bearing. The scanner turns a ProbeError into an
// unmatched_file row, and the contract serves that row's reason to clients, so
// what may travel is a bounded statement of the fault rather than a line of
// prose the ffmpeg build writes as it likes. Publishing the mount layout used
// to be the sharpest version of that argument and is no longer available:
// ffprobe prefixes its stderr with the input argument it was handed, which is
// probeDescriptorPath. The rest of the argument is untouched, and the rule it
// produced — the -show_error object goes out, stderr is logged here and goes no
// further — is deliberately stated about this package rather than about what
// one argv happens to expose.
//
// The extraction side has the same shape and one asymmetry. No ffmpeg on the
// machine is NewThumbnailer's problem, wrapping ErrExtractUnavailable; a file
// ffmpeg refuses is an *ExtractError; output past the cap is ErrExtractTooLarge,
// an ffmpeg killed by a signal is ErrExtractInterrupted, a trampoline that could
// not run ffmpeg at all is ErrExtractMemoryLimitFailed, and a clean exit that
// produced no frame is ErrNoFrame — wrapping ErrExtractAllocCeiling too, on top
// of it rather than instead of it, when stderr carries the shape of a
// thumbnailArgs -max_alloc refusal rather than an ordinary seek past the end of
// the stream (#210). ErrExtractArgvRejected is
// ErrProbeArgvRejected's own counterpart: NewThumbnailer returns it, once, if
// the resolved ffmpeg refuses thumbnailArgs' own resource bounds against the
// same kind of synthetic self-test frame. Milder in what it costs when it
// happens — a rejected thumbnailArgs argv costs every title its thumbnail
// rather than its row — but no less silent without the check: every warning
// line the scanner would otherwise log, forever, is instead one failed
// construction an operator sees once (#208).
//
// The poster compositions get the same treatment, stopping short of a refusal
// (#87): an ffmpeg that cannot run a poster's filter graph is one warning at
// construction, and the Thumbnailer it builds returns ErrPosterUnavailable from
// every composition without running anything, since the frames it grabs are
// worth having without them.
//
// The asymmetry is that ExtractError carries an exit status and nothing else,
// where ProbeError carries a description when ffprobe got far enough to print
// one. ffmpeg has no -show_error, so there is no account of the fault to be
// had as data — every line it writes is prose, with its input argument glued
// to the front. That costs little on the extraction side, because nothing acts
// on why: a failed extraction only ever costs a picture. On the probe side it
// costs more than it once did: #206's decode bound can cut ffprobe off partway
// through the document it had begun printing, which leaves Code and Message
// both zero and Error() falling back to the bare exit status — a probe failure
// decides whether a file is a title at all. Since #213 the household no longer
// gets that bare number for it, though: scanner.classifyProbeFailure reads an
// empty Message as reason to keep the file rather than report the number, so
// the only class of refusal ExtractError's asymmetry describes now reaches a
// client is the one ffprobe did explain. ExtractError's simplicity means the
// rule above holds for it by construction rather than by care: a bare exit
// status was never going to carry a path in the first place.
//
// The subtitle conversion reuses the extraction side's errors where they mean
// the same thing — ErrExtractUnavailable, *ExtractError, ErrExtractInterrupted,
// ErrExtractMemoryLimitFailed — and has its own where they do not:
// ErrConvertTooLarge past MaxWebVTTBytes, ErrNoWebVTT for a clean exit whose
// output lacks the WEBVTT signature, ErrSidecarTooLarge for a sidecar grown past
// MaxSubtitleSidecarBytes since the scan measured it, and ErrConvertArgvRejected
// and ErrConvertMemoryCeilingUnusable from NewSubtitleConverter's construction
// checks. Here the type is acted on: the scanner records the four that describe
// the bytes as the track's unsupported reason, so a track ffmpeg refused is not
// converted again until its file changes. That is safe for the same reason as
// above — none of their texts carries a path.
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
// that a compromised child inherits no secret (under the memlimit trampoline it
// holds one malloc arena cap and nothing else, #1555), and what it prints is
// capped — so a file crafted to hang or to print gigabytes costs one slot for one timeout
// rather than the scan.
//
// A configured Identity goes one step further than the empty environment: the
// child, and the memlimit trampoline in front of it, runs as that uid and gid
// with no supplementary groups, so a decoder exploit lands in a process that
// cannot read what root owns under the data directory (#717, ADR 0033). Every
// exec here, construction self-checks included, is built by childCmd, which is
// what keeps a new exec site from forgetting either half. The price is that
// the file must be readable by that identity, since the child's re-open of
// /dev/fd/N is checked against the inode's own mode; see Identity. Probe
// checks that mode itself before it forks, and refuses a file the identity
// cannot read with ErrNotReadableByChild, so one unreadable file is reported
// as itself rather than as the machine fault ErrProbeDescriptorUnusable
// describes (#780). Where Identity.UIDCount names a range, the check holds for
// every uid of it, not for the uid the run leased: leasing is lowest-free-first,
// so a verdict that followed the lease would pass an owner-only file in a quiet
// scan and refuse it under concurrency (#1158). The construction self-checks
// prove the range the same way: each runs once per uid of it, pinned to that uid
// by a single-uid identity, so a host that cannot run a child as the range's
// third uid fails at boot naming it instead of mid-scan (#1161).
//
// Each child also leads a process group of its own, and the whole group is
// killed once the leader exits, cancelled or not (runChild), so a process an
// exploited child forked under that uid cannot outlive the run and reach the
// next child (#779). On linux that kill lands before the leader is reaped, so
// the group's id cannot have been handed to anyone else (#999), and
// cancelling a run kills the group at once, even while the leader is stuck in
// uninterruptible sleep on a wedged NAS read (#1087). Elsewhere cancelling
// kills the leader alone, so such a leader leaves the rest of its group
// running until it exits, a trade-off childCmd records and accepts (#1079). A
// descendant that leaves the group with setsid or setpgid escapes that kill,
// so on linux the server also makes itself a child subreaper
// (EnableDescendantSweep): such a descendant is re-parented to the server once
// the child exits, and after every run the server kills and reaps each of its
// children that is not a live leader runChild is tracking (#962). That makes
// runChild the only way a child of the server may start, since anything else
// is swept. Concurrent children cannot reach each other once Identity.UIDCount
// names a range: every run leases its own uid from childUIDs for its lifetime
// (#1111). Before a leased uid goes back to the pool, a thread of the server
// itself that has become that uid alone (killUIDInThread) kills every process
// of it in one kill(-1, SIGKILL), whatever the depth, so nothing a run left
// behind meets the next run to lease it (#1112, #1223). There is no helper
// process for a leftover to ptrace, seize or kill: the uid change makes the
// process non-dumpable, and the thread ends with the kill. The kill refuses,
// signalling nothing, for uid 0 or when the thread still holds an effective
// capability, which a non-root server's ambient CAP_KILL would otherwise let
// kill(-1) reach the whole pid namespace with (#1169). An earlier version
// re-exec'd the server as a helper process for this kill; that helper, its entry
// point and its sentinel are gone (#1223, #1233).
//
// A kill that cannot be made, such as one from a server that is not root, is
// not taken as success. A failed release retries the kill up to
// maxReleaseAttempts runs and then quarantines the uid: no lease takes it, and
// a later lease that finds nothing else free runs the kill on it once more
// and takes it only if that run succeeds. That retry runs under the lease's own
// context, so it stops with the caller's deadline, and a quarantined uid is
// retried at most once per quarantineRetryInterval (#1206). A range whose every
// uid is quarantined, or not yet due, fails its lease at once with
// ErrUIDRangeQuarantined instead of waiting (#1168), which a scan reads as a
// fault of the machine and stops the root on. Single-uid leases never run the
// helper. cgroup.kill and pidfd were not chosen: the add-on has no delegated
// cgroupfs, and a pidfd needs the pid of the very process that must not be
// missed (ADR 0033).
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
// refuses everything outside the family this server plays. A poster run is held
// to the same two flags with a list of its own, the two still-image demuxers,
// and to -codec_whitelist beside them: a frame run still refuses a still image,
// and a poster run refuses a film.
//
// The frame size used to be a second asymmetry between the two: a probe read
// a geometry and reported it however implausible, because that number is a
// fact about the file the contract serves, while an extraction could decline
// to act on it. #206 narrowed that gap rather than closing it.
// avformat_find_stream_info opens a codec for a video stream as a routine part
// of answering show_streams — not only when the container withheld the
// geometry, which is the crafted case #206 was written against, but for a
// stream whose width and height it already has — and that open carried no
// bound of its own. So a probe now declines too, above the same ceiling
// thumbnailArgs' own -max_pixels enforces on the extraction side —
// probeArgs' copy asks the decoder the identical question, on what the
// bitstream turns out to hold. DecodableGeometry is not part of this symmetry —
// it gates an extraction on what the header already claimed, before anything
// is forked, and a probe has no equivalent cheap gate available to it: the
// geometry DecodableGeometry reads is one a probe produces, so a file with no
// successful probe has none for it to read.
//
// It is asked in different units, too, and that is the second half of the
// same asymmetry. -max_pixels counts pixels on both argvs and can count
// nothing else, because libavcodec compares width times height against it and
// never multiplies by bytes per pixel. DecodableGeometry has the pix_fmt and
// the sample depth beside the geometry, so it scales that same ceiling by
// what a pixel of this particular format costs (#205) — which is available to
// it for exactly the reason the gate itself is: a probe already ran and said
// so.
//
// What is not symmetric is the cost of losing, and that asymmetry is sharper
// than it looks from the pixel budget alone. The extraction side pays for its
// ceiling with a missing picture and an indexed title — maxDecodePixels' own
// comment used to name that as the direction to be wrong in, before #206; see
// its comment for why that is no longer the whole story. The probe side pays
// with the title itself: reported as an unmatched file for one never indexed;
// for one this library already held, since #213 it is kept instead —
// scanner.classifyProbeFailure recognises this refusal's own empty-Message
// shape, distinct from an ordinary explained refusal, and leaves the row alone
// rather than letting the reconcile pass remove it. That reason also comes
// with less than the "reason a human can act on" the -format_whitelist
// paragraph above promises: #206's refusal can cut ffprobe off partway through
// the document it had begun printing, in which case ProbeError carries no
// message at all (see the Errors section above) — the same shape #213 now
// reads as a reason to keep the row rather than as license to drop it. Worse,
// and accepted anyway: the unbounded decode this closes was never conditional
// on the file being crafted. Real 8K content is the case that would hit it,
// not a fictional one, and leaving that path open would have left #206's
// exposure reachable by an honest library rather than only by an attacker —
// #213 bounds that exposure to a report rather than a deletion for anything
// already indexed.
//
// The output cap bounds what this process holds, not what ffprobe allocates
// while demuxing. Part of that demux is itself a decode, and that part is no
// longer unbounded: probeArgs carries -max_pixels, at the same ceiling
// thumbnailArgs' own copy enforces, for the same reason (#206). -max_alloc
// rides alongside it but is not the same kind of bound — like its
// thumbnailArgs counterpart, it is not scoped to the decode at all, but to
// any single block libavutil's allocator hands out anywhere in the process,
// so an index sized from a count the file claims or an edit list built from
// one is bounded too. A third, -max_streams, bounds how many streams may each
// pay that cost in one probe — it caps the sum rather than any single term
// in it, and only narrows the ceiling rather than bringing it under the Pi's
// own memory; see the residual below. What none of the three bounds is a
// file that exhausts ffprobe's memory some other way nothing here has a name
// for yet.
//
// ffmpeg decodes as its whole purpose rather than incidentally to describing
// a file, and is bounded differently rather than strictly further: it is
// held to one decode thread and one filter thread, and to maxDecodeAlloc for
// any single block, but carries no stream-count ceiling of its own — nothing
// unprobed is ever handed to it, so probeArgs' -max_streams is what bounds
// the count reaching this child too, transitively. -max_pixels is what
// refuses the allocation an oversized geometry would otherwise ask for,
// before the buffers exist; -max_alloc's own residual is the one named next.
//
// What none of the three per-flag bounds reaches is the process's own total
// virtual memory: a thousand allocations inside every ceiling above still add
// up, and no flag in either argv counts them. internal/memlimit closes that
// gap from outside both argvs rather than inside either — a re-exec
// trampoline applies an RLIMIT_AS ceiling (ProbeMemoryLimit, ExtractMemoryLimit)
// to the child's whole process before handing it the real binary. A refusal
// caused by the sum rather than by any one term is meant to take the
// identical shape a -max_alloc refusal already does, and internal/memlimit's
// own Failed check exists because that shape is not automatic: the trampoline
// can fail to apply the ceiling at all, or fail to start the real binary, and
// both of those also exit positive rather than by signal, on purpose — so
// this package tells the two apart before ever building a *ProbeError, and a
// trampoline failure is treated as a fact about the machine (#212, and
// scanner/probe.go's classifyProbeFailure) rather than about the file that
// never actually reached ffprobe.
//
// A nonzero Options.MemoryLimit, ThumbnailOptions.MemoryLimit or
// SubtitleConverterOptions.MemoryLimit is a request for that ceiling, not a
// guarantee of it. The trampoline execs this process's own binary, and New,
// NewThumbnailer and NewSubtitleConverter resolve that path once at
// construction; when it cannot be resolved — a linux host with no /proc
// mounted, or a platform where os.Executable is unsupported; a binary
// replaced under a live process is not this case, since /proc/self/exe is
// preferred precisely to survive it — the ceiling is withdrawn rather than the
// constructor refused: the limit the Prober, Thumbnailer or SubtitleConverter
// carries is zeroed together with the path, every later run goes under a
// direct exec with no aggregate bound, and the only signal is one ERROR line
// written at construction, since nothing on getServerInfo or getHealth
// reports the degraded state. resolveTrampolineSelf is the mechanism and says
// why it degrades instead of failing.
//
// The same trampoline caps how many tasks a child run under a configured
// identity may hold (#1237): with a RunAs set, it lowers RLIMIT_NPROC to
// childProcessCap, soft and hard, before the exec, so a leftover forking toward
// pid_max stops there and a release's /proc scan of the uid stays short. A
// child the trampoline does not wrap, by the withdrawal above or a zero
// MemoryLimit, gets no cap, and neither does a child with no RunAs, which
// shares the server's uid and with it every task that uid runs. ADR 0033 is
// where the cap is decided.
//
// internal/memlimit's ceiling narrows what #204 first raised for the
// extraction child and what #206's -max_streams could only narrow, in turn,
// for the probe child — it does not close either completely. A file whose real
// memory need is genuinely at the ceiling still fails, and where it fails
// decides what the failure costs.
// The ceiling is not an event of its own: an allocation simply cannot be
// satisfied inside libav*, and a build whose allocator reports that the way a
// malloc failure is meant to be reported exits non-zero — which arrives here as
// an ordinary *ProbeError and costs the title, exactly as any other refusal
// does (the shape verified on real linux/arm64; see internal/memlimit's package
// comment). A build that aborts instead arrives as a signal and routes to
// abortRoot as it did before #212. What the ceiling buys on either path is that
// a single child is bounded well below what the kernel OOM killer's target
// selection otherwise leaves to chance — RLIMIT_AS ensures resident size can
// no longer exceed it. That is not the same as excluding the OOM killer by
// construction: defaultProbeConcurrency lets two probes overlap, so the
// stated worst case is two ProbeMemoryLimit ceilings at once, and neither
// constant is derived from how much RAM the deployment target actually has
// to give — a wrong-shaped derivation could still exhaust the machine, just
// through more children rather than one large one. Both ceilings are now
// measured against the add-on's own ffmpeg build (#216), derived from the
// shared-library floor and from what real files need rather than from the
// Pi's RAM; see ProbeMemoryLimit's own comment.
//
// RLIMIT_AS counts address space rather than resident size, which is why
// that build matters as much as it does: a shared library mapped but never
// touched still counts against the ceiling, so the practical floor a real
// ffmpeg needs just to start is set by how many it links, not by anything
// this package asks it to decode.
//
// The box walk applies the same caution to bytes this process reads itself: only
// fixed-size headers are read, nothing is ever allocated from a length the file
// supplied, and anything that stops looking like MP4 ends the walk with nil.
//
// Three limits are known and accepted. A frame inside the pixel budget can
// still be expensive to decode, for two reasons that compound. Both
// -max_pixels flags count pixels and can count nothing else, so wherever a
// bound is stated to a child rather than decided before forking one, bit depth
// and chroma are still the file's to pick and one frame's cost varies several
// times over inside the same ceiling — DecodableGeometry closes that only for
// a file whose header is honest about its geometry, and only on the extraction
// side, since it reads fields a probe has to have produced first (#205). And
// -max_pixels bounds one picture while -max_alloc bounds one block, so neither
// bounds the reference list behind them. A 4K stream with a deep buffer costs
// hundreds of megabytes in many separate allocations on a machine that has a
// gigabyte — the total nothing per-flag bound counts, as above.
// internal/memlimit's RLIMIT_AS ceiling is what catches the sum instead, on
// both children. Its value is measured against the add-on's ffmpeg 5.1 and
// Ubuntu 24.04's 6.1 (#216), so a household running a build meaningfully
// different from those is not fully covered by a number chosen for them; the
// harness in memoryceilingmeasure_test.go re-derives it. The deadline bounds
// only how long any of this is held.
//
// A file rotated by a display matrix reports its coded orientation, because
// nothing here reads the matrix.
//
// A read against a wedged SMB mount can block past any deadline — the timeout
// bounds ffprobe, and O_NONBLOCK bounds the open, but no context cancels a
// syscall already stuck in the kernel.
//
// Neither probe nor extraction re-opens by path any longer — issue #95, which
// this section listed as a fourth limit until it was closed by handing the
// child probeDescriptorPath instead of a path it would resolve for itself, on
// the descriptor the fstat above already verified. What that closed was the
// same hole in both: a substitution winning the window between this package's
// fstat and a re-resolved open would have had ffprobe describe, or ffmpeg
// decode, a different inode than the one this package had just checked —
// possibly one outside the root — and for Extract the worse of the two
// consequences, since the frame taken from it is written into the cache under
// an identifier nothing later checks against what was actually read. Proven
// against a real ffprobe and a real ffmpeg rather than only argued from how
// /dev/fd resolves: TestIntegrationProbeSurvivesPathSubstitution and
// TestIntegrationExtractSurvivesPathSubstitution each swap the file for one of
// a different, distinguishing geometry once this package has already opened
// it — timed on the child process actually starting rather than on a sleep —
// and require the original's geometry to be what came back anyway.
package media
