// Package scanner reconciles the files on the mount against the index.
//
// It is the one place the other three parts of the indexing problem meet:
// internal/naming turns a path into a title and an episode number, internal/media
// turns a file into what ffprobe read from it, and internal/storage holds the
// result. This package walks the configured roots, decides what has changed, and
// writes the difference.
//
// The index is derived state. Everything it holds can be rebuilt by deleting the
// database and scanning again — with the single exception of playback progress,
// which nothing on disk records. That is why the schema goes out of its way to
// let a title be deleted and re-created without taking its progress row with it,
// and why this package can be as willing to delete as it is.
//
// What survives that is the row, not the link to it. An identifier is minted
// rather than derived from a path, so a title only keeps its own across a rescan
// because the media_file row it hangs off was looked up by (library, relative
// path) and found. Delete that row and the progress recorded against the title
// outlives a title that no later scan will recreate. Every removal this package
// makes is therefore a removal it has to be sure of, which is what the empty-root
// refusal below is for.
//
// # Which root is scanned
//
// The index is not evidence of configuration. LibraryRepo.Sync never deletes a
// row, so a root an earlier boot was given stays in the index after the
// operator has removed it, and walking it would run ffprobe and ffmpeg against
// files nobody configured. resolveRoots therefore tests every row against
// Options.Roots before a request is even matched; those two declarations carry
// how membership is decided and what a request naming such a row gets back.
//
// As in internal/streaming, the check and the open are the same path: a kept
// row carries the cleaned form it was tested in, and that is the string the
// walk opens. A row that is skipped is left exactly as it was — neither walked
// nor tombstoned nor reaped, since all three happen per scanned root.
//
// # One scan at a time, in the background
//
// Start admits a scan, launches it and returns. A second Start while one is
// running is refused with ErrScanInProgress rather than queued: a second scan of
// the same tree is the same work, and the household's trigger for one is a
// button.
//
// A run belongs to the process rather than to whatever asked for it, so the
// Scanner holds its own context and Shutdown is what cancels it. Deriving a run
// from an HTTP request's context would cancel the scan the instant the response
// was written.
//
// Status reports on the run in flight and on the most recent one after it, and
// every value it hands out is a copy. There is deliberately no scan-state table:
// the contract defines the idle state as "no scan is running and none has run
// since the server started", so a restart is meant to return there.
//
// # What the walk decides
//
// Each root is walked by hand rather than with filepath.WalkDir: a directory is
// opened once and read in bounded batches, which answers "is this a directory"
// without a stat and never holds a whole listing at once. A file is statted only
// when its extension is one the configuration lists or a subtitle file's, so a
// root full of artwork and other sidecar files costs a couple of directory
// reads per directory and nothing more. Two kinds of sidecar are collected
// rather than reported as files this server cannot play.
//
// The one sidecar that is read is a Kodi-style .nfo: the walk collects those
// by name, and once the removal pass has run a pass of its own (readSidecars)
// reads each one's plot and genres and hands them to the title passes as the
// title's description and genres — keyed to the media file sharing its base
// name, or to the series or season folder for tvshow.nfo and season.nfo (#583,
// ADR 0016). A movie's or an episode's own .nfo supplies that title's genres
// (#600, ADR 0023), and a series' tvshow.nfo the folder genres its series falls
// back to when no episode names any (#619, ADR 0024); a season.nfo's genres are
// dropped. A description or genre the media file embeds outranks its own .nfo;
// see "Where a title's fields come from" below.
//
// The other is a subtitle file — a .srt, .vtt or .ass beside a video, recorded
// as one of that file's tracks (#606, ADR 0019). Each costs the walk one lstat,
// for the size and modification time a rescan compares, and a pass after the
// removal pass (discoverSubtitles) matches it to the media file sharing its
// base name, either exactly (Casablanca.srt) or once up to two tags are taken
// off: a language naming.LanguageCode accepts, region and script included
// (Casablanca.en.srt, Casablanca.pt-BR.srt), and a forced, sdh or cc flag
// (Casablanca.en.forced.srt, Casablanca.de.sdh.srt), which set the track's
// Forced and HearingImpaired (#625). A name matches byte for byte first and in
// Unicode NFC failing that, so a subtitle a Mac wrote decomposed over SMB still
// finds its precomposed video, and a .nfo too. Anything else is an orphan and
// is dropped without a report entry; there is no folder-level subtitle the way
// there is a tvshow.nfo. A matched file is opened — beneath its root, through
// internal/media, and never read — only when it is new to the index, when its
// fingerprint disagrees with the stored row or the walk could not take one, or
// on a full scan; the open is what proves it is a regular file inside the
// root, and a file over the size cap loses its row.
// One that cannot be opened keeps whatever row an earlier scan stored, with a
// debug line per file and one aggregate warning per root, never a finding and
// never a failed scan: it is not media, and its video plays either way. A
// title records at most maxSubtitleSidecarsPerFile of them, the first in path
// order, so the cut is the same every scan. A stored row the walk did not see
// is deleted only after a complete walk — not truncated, not short of its
// pruned-byte budget, and not under a skipped subtree — on the same terms
// removeVanished keeps for media files.
//
// An ordinary file or directory whose name starts with "." is never descended
// into or reported on: a ".DS_Store" or a "._" AppleDouble resource fork is what
// a macOS client leaves beside every real file on an SMB share, and reporting
// one per real file would drown the report in entries nobody can act on. A
// configured root is exempt from its own name: a share mounted somewhere hidden
// is a path the household chose, and pruning it would report a clean run over a
// library that was never looked at.
//
// Symbolic links are never followed. A link out of the root would produce a
// stored path that is not below it, and a link back into the root a cycle the
// walk has no defence against; both are reported as what they are instead. That
// classification is made before the leading dot is consulted, so a dot-named
// link or device node is reported rather than skipped: what an entry is outranks
// what it is called, and only ordinary files are dropped in silence.
//
// That ordering reaches the entry itself and nothing under it. A directory
// whose own name starts with "." is pruned on its name alone — never opened,
// so nothing inside it is ever classified, irregular or not. A symbolic link
// planted inside a genuinely dot-named directory (".AppleDouble/evil" pointing
// at "/etc", say) is therefore never walked and never reported, unlike the
// identical link sitting at ".AppleDouble" itself, which reaches the
// classification above because the walk meets it before any directory has to
// be opened to find it. Accepted rather than fixed (#226): closing it would
// mean opening every hidden directory to look for exactly this, which is the
// AppleDouble-flood reading and reporting this whole exclusion exists to avoid
// in the first place. Nothing about containment turns on it — internal/streaming's
// own os.OpenRoot and filepath.IsLocal checks refuse the escape regardless of
// whether this package ever noticed it coming — what is lost is only the one
// detection signal a household could otherwise have read about it.
//
// The root itself failing to read aborts the whole root, and the root is left
// exactly as the index already had it. Treating an unreadable root as an empty
// one would make a mount that hiccuped indistinguishable from a library
// somebody emptied, and the removal pass would then delete every title below it.
// An interior directory failing the same way does not carry the same weight: a
// single permission bit several levels down says nothing about the rest of the
// root, so only that one subtree is skipped — never opened or read, its own
// relative path recorded and one finding naming it, while the walk continues
// with everything else exactly as if that directory were not there. What the
// household actually feels is the rows below it standing untouched: the
// removal pass is told which subtrees were skipped and leaves them alone,
// because a directory the walk could not open is not a directory whose files
// have gone. Everything outside it is reconciled in the same scan as usual.
//
// A root that would visit more than maxWalkedFiles entries stops there instead
// of failing, with one entry to say so, and everything before that point is
// reconciled as usual. A second bound, maxWalkedBytes, stops it on the same
// terms when the paths those entries spell run to more bytes than the walk will
// hold — the axis a count cannot reach, since a count assumes something about
// how long a name is and a share's names are written by whoever can write to
// it. Both produce the same single entry and the same handling; only the
// warning in the log says which. Both get the same protection an unreadable
// root gets for the rows it could not account for: the removal pass is skipped
// for that root entirely, rather than reading everything past the cut as gone
// from the mount. The empty-root refusal below is suspended for it too, since a
// root that spent its budget before reaching a file this server indexes has
// seen nothing and is not thereby empty.
//
// Skipping the removal pass for a root that stays over either of those two
// bounds, scan after scan, has a side effect neither one closes by itself
// (#233): nothing else in an ordinary scan prunes a root's stale rows, so one
// kept truncated or kept short on its pruned-byte budget can accumulate them
// without limit, even though no single scan ever indexes more than
// maxWalkedFiles files. reconcile.go's own loadRoot is where that gets
// closed, with a bound of its own rather than by changing either of these: past
// maxIndexedFiles rows, or maxIndexedBytes of path across them, already
// indexed, it refuses to read the table at all — see errRootIndexTooLarge —
// rather than materialize an ever-larger slice and map into memory on every
// scan that follows. Tombstones count against that bound, since the read
// includes them, so before refusing, loadRoot reaps just enough of the root's
// oldest tombstones to fit, never one whose path this walk found present
// again (ADR 0014, #376). Tombstones the walk did not find again therefore
// never keep a root refused. Live rows are another matter. Unlike the two bounds just above, an
// ordinary rescan does not get a root whose live rows are over past it on its
// own: nothing below loadRoot runs for a root that trips it, so nothing
// removeVanished would otherwise prune is ever pruned, and the root stays
// refused until whatever kept it truncated is cleared from the share or its
// excess rows are pruned directly.
//
// A third bound, maxWalkedIrregular, protects part of the one finding this
// package exists to produce against a root escape attempt: a symbolic link or
// other non-regular entry is classified, and its own reporting decision made,
// before either bound above ever gates that classification — charged against
// maxWalkedBytes not at all, and against maxWalkedFiles only afterward, once
// the decision is already made — so a flood of irregular entries cannot
// exhaust either budget cheaply (it still costs maxWalkedFiles the same
// volume an ordinary flood would, once that charge catches up), and an
// irregular entry the walk does reach is classified whatever either budget
// already held at that moment. It stops short of guaranteeing the entry is
// reached at all: ordinary file or
// path-byte volume ahead of it can still exhaust maxWalkedFiles or
// maxWalkedBytes first, exactly as if this bound did not exist, so this is
// narrower protection than it may sound — see "Known and accepted limits"
// below for the fuller accounting. It needs its own bound only so that an
// attacker cannot flood the root with irregular entries instead and grow the
// report without limit. Unlike the two bounds above, tripping it does not
// stop the walk: past it, no new per-entry finding is added for each further
// irregular entry — one pathless, aggregate ReasonIrregularEntriesTruncated
// finding stands in for the lot instead, added once per root rather than once
// per entry (#270) — but everything else continues exactly as if the bound
// did not exist, and the removal pass and empty-root refusal both still run
// normally for that root. The charge against maxWalkedFiles afterward is what
// keeps a large enough flood of irregular entries from running the walk
// forever instead of merely running past this bound's own, scoped response.
//
// A fourth bound, maxWalkDepth, stops the walk from holding more directories
// open at once than it will — the axis none of the other three can see, since
// a chain of directories costs one entry and no path bytes per level while the
// walk holds every level of it open at once. Its response is scoped the same
// way maxWalkedIrregular's is, and for the same reason: both are cheap for
// whoever can already write to the share to trip and say nothing about the
// rest of the root, so neither gets a whole-root response. maxWalkDepth skips
// the one over-deep directory, its rows protected the same way an unreadable
// interior directory's are, and the rest of the root is walked and reconciled
// normally in the same scan — never a whole-root truncation over what a few
// dozen nested, otherwise-empty directories cost whoever can already write to
// the share to produce.
//
// A root that walks cleanly but finds nothing where the index holds files is
// refused for the same reason and is the likelier shape of it here: a Home
// Assistant network-storage mount that has not come back is a directory that
// exists, is readable, and is empty.
//
// AllowEmptyRoot on the request is how an operator says a root really was
// emptied, and it names the roots it applies to. It is separate from a full scan
// because a full scan is expensive and repeatable while this is neither: it
// deletes every row under the root the removal pass can still reach — every
// one not sitting under a subtree the walk could not enumerate, and not
// under a directory this scan itself protected as dot-renamed rather than
// reaped — takes every title with it, and strands the viewing history that
// pointed at them. It reaches neither exception: a household that wants a
// protected directory's rows gone still has to make the walk see them as
// gone first, by clearing whatever it is that is protecting them. It reaches
// nothing whatever on a root whose walk was truncated or whose pruned-byte
// budget ran out, since the removal pass those deletions would happen in is
// skipped for such a root before the flag is ever consulted: the flag says a
// root is empty, and neither of those scans is one that could have found
// that out.
//
// Both exclusions are permanent, not a gap awaiting a fix (#241, following up
// #238 and #283). AllowEmptyRoot is already the destructive override; giving
// it a second, sharper edge that reaches into a skip- or rename-protected
// prefix, or into a root a pruned-byte budget left with no trustworthy
// account of what it pruned, would mean threading a more dangerous override
// through mechanisms that exist specifically to withhold judgement where the
// walk cannot tell a live directory from a gone one. That is a bigger
// commitment than the flag's one job warrants, especially since a safe path
// to the same result already exists: clear whatever is doing the protecting —
// rename the directory back if it is genuinely a rename that should stand, or
// delete the offending unreadable, over-deep or dot-named directory from the
// share directly — and rerun the scan, which then either finds the root
// genuinely empty and reconciles it under AllowEmptyRoot as usual, or finds
// the directory's own content and reconciles that instead. No request field,
// however named, will make AllowEmptyRoot itself reach further than that.
//
// What the walk classified is never trusted by the time the file is probed. The
// share is writable by the household and a scan takes minutes; between the two, a
// file can become a symbolic link to something outside the root, whose contents
// would then be indexed under an in-root path, or a named pipe, whose open would
// never return.
//
// The re-check lives where the open lives rather than here. internal/media opens
// the file beneath its library root, refuses anything that is not a regular file
// on the descriptor it got, and cannot be made to wait on a pipe — so a name that
// became a link out of the root is not read, and a name that became a pipe does
// not take a probe slot with it. Checking here as well would assert the same
// policy in two places and close it in neither.
//
// A directory gets the identical treatment from the walk itself: every
// directory open, root and interior alike, resolves through a single
// os.Root scoped to the library root and refuses anything that is not a
// directory on the descriptor it got, so a name the walk classified as a
// directory but that became a link out of the root, or a pipe, in the gap
// before the open is never descended into and never blocks the scan on it.
//
// # Change detection is size and modification time
//
// A file is handed to ffprobe when it is new, when its recorded size or
// modification time disagrees with the mount, when a previous run indexed it
// without ever probing it, or when the request asked for a full scan. Otherwise
// nothing about it is written at all — not the row, not its timestamp, not its
// identifier.
//
// A probed file's audio and subtitle tracks are written with its row, in the
// same transaction, so an unchanged file keeps the tracks its last probe found
// and a re-probed one never reads back beside the previous probe's set.
//
// A subtitle file beside a video is held to the same pair, against its own row
// rather than the video's: an unchanged one is not opened again and its row is
// not written, and a changed one is examined whether or not the video beside it
// changed. The two kinds of subtitle never reach each other's rows — a re-probe
// replaces the embedded tracks wholesale and leaves the sidecar ones alone. A
// full scan opens every one again, and is the one way an unchanged sidecar's
// row is written: when its stored language or flags are not what the running
// build reads off its name (#623, #625; see sameLabel).
//
// The cached WebVTT of a subtitle track follows the same pair one step on
// (#607). A converted file is named by its own bytes, so the row holds the
// name and the pass that converts (convertSubtitles) decides with one stat
// whether the work is done; the storage layer clears the name, and any
// recorded conversion failure, in the same transaction that records a moved
// fingerprint — a changed media file's embedded tracks, a changed sidecar — so
// a reconversion follows a change and nothing else. A full scan re-probes an
// unchanged file and converts nothing, but for a sidecar it relabels: that
// write clears the name too, and the reconversion lands on the name it had.
//
// The two are compared as a pair because neither is trustworthy alone across
// SMB: a NAS-side copy can preserve the modification time, and its granularity
// is coarse enough to hide two edits within a second. A restore that preserves
// both will read as unchanged, and a full scan is the way out of that.
//
// "Nearly free" means no probes, and no writes to any file or title row — not a
// row rewritten, not a timestamp moved, not an identifier re-minted. It does not
// mean no I/O and it does not mean no writes at all: a no-op rescan still reads
// every directory and stats every media and subtitle file over the network,
// reads every .nfo, reads the root's stored subtitle rows once each for the
// discovery and the conversion pass, stats every cached subtitle a row names,
// and still rewrites the root's whole unmatched set, because that set is
// replaced rather than reconciled. It opens no subtitle file, forks no ffmpeg
// and writes no subtitle row.
//
// # The order the passes run in
//
// Per root: walk, load what the index holds, probe what changed, write those
// rows, remove the files that have gone, cache a thumbnail for each file that
// has none, read the .nfo sidecars, write the titles, prune what nothing points
// at, record the subtitle files, convert the subtitle tracks that have no
// cached WebVTT yet, and record the unmatched set last. None of those commutes
// but the subtitle passes, which follow the titles only so that a fault writing
// them cannot cost the root its titles; the conversion follows the discovery
// so that the sidecar rows it converts are this scan's.
//
// Two passes are not per root. Once every root has either been reconciled or
// failed in a way that is known to have changed nothing about it, and the run
// has not been cancelled, the thumbnail cache and then the subtitle cache are
// swept — and they can only run there, because no root can tell whether a
// name belongs to a title or a track under another one. The question each
// answers has no answer until the last root has finished.
//
// Removal before titles is what makes a renumbered season work. An episode slot
// is unique within a season, so a file that has gone has to give its slot up
// before another file can take it. The removal pass only tombstones it, and
// its episode row keeps the slot, but the pass also names it as confirmed gone,
// and the title write reaps it the moment a present file stalls on that slot
// (#375). What is left after that is a shift: a season
// whose numbering moved carries every episode with it, into slots the files that
// have not moved yet still hold. A shift is a chain rather than a cycle, so
// writing from the end of it frees the next link — and because the scanner
// cannot know which end that is, the retry passes alternate direction. Whatever
// still cannot be placed once neither direction frees anything is reported.
//
// The whole series is queued before any of it is written, because an episode can
// move between seasons and a queue scoped to one season could not see the write
// that would free its slot.
//
// The unmatched set last, and in one transaction, so that a root which failed
// anywhere above leaves the previous scan's report intact rather than a
// half-erased one.
//
// # Nothing is dropped silently
//
// Every file below a root comes back indexed, reported, or both. A wrong
// extension, a symbolic link, a file that could not be read, a file ffprobe
// refused, a name with no leading episode number, a season slot a same-scan
// duplicate already claimed, or a season slot a stale row this scan's own
// protections left standing already holds: all of these land in the report.
// A row does not always survive alongside that entry, and which reason it was does not by itself
// say which: a wrong extension, and a non-regular entry — a symbolic link, a
// device node, a socket, a named pipe — the walk itself finds in a file's
// place withdraw a row from an earlier scan before a probe is ever
// attempted, the same way a vanished file's row is withdrawn; so does a
// probe's own refusal once it runs, but only when ffprobe explained it —
// since #213 a refusal it did not explain leaves the row standing instead,
// on the same evidence the Thumbnails section below describes. The identical
// non-regular substitution
// is gentler when the walk misses it and the probe catches it instead: the
// row is kept, on the same rule as an unreadable file — a substitution says
// nothing about the title that was there this morning, so a race landing in
// that narrow window costs a report entry but not the row. A file the walk
// could not examine at all is kept the same way, retained rather than
// dropped. And a name that fails to parse — no leading episode number, or a
// season slot a same-scan duplicate already claimed — never puts a row at
// risk in the first place: naming is judged only after the walk and the
// probe already counted the file present, so its media_file row exists
// before the name is ever tried and survives regardless of what the name
// says. A season slot a stale row this scan's own protections left standing
// already holds is a related but distinct case, and is not a naming failure
// at all: writeEpisodes discovers it only after the name parsed and the
// write itself collided, against a row the removal pass could not touch
// (maxSeriesFolderFiles' own cap, a removal pass scanRoot skipped outright,
// or a subtree the walk skipped — see writeEpisodes' own doc), or against the
// old row of a file naming withheld or rejected this scan that a renumber of
// its season left in a slot it no longer contends for (#427), or against the
// old row of a sibling writeEpisodes did queue and try to renumber, whose own
// write was blocked, directly or further up the chain, by one of those rows —
// a holder the scan touched but could not renumber, which is why the reason's
// text does not call it untouched (#468). The outcome is identical to the
// naming case just above — the row is never at risk, because it is the write
// that failed rather than anything about the name — but the mechanism is not,
// which is why the two are two different reasons, ReasonEpisodeSlotHeld and
// naming.ReasonDuplicateEpisode, in two different report tiers rather than
// one (#268). What being
// indexed and being reported never rule out, between them, is each other —
// what they do rule out is a file that is neither: no row, no report entry,
// gone in a way nothing downstream can detect. The
// five exceptions below are the only place that
// happens on purpose. A library that is quietly smaller than the disk it
// came from gives the household no way to discover what is missing.
//
// There are five exceptions, and all of them are deliberate. An ordinary file or
// directory whose name starts with "." is dropped where the walk finds it,
// for the reason given above: it is an artefact of the client that wrote it
// rather than something the household put there, and there is nothing to be
// told about it. Dropped is not free, though, and the first exception compounds
// the third: a silently dropped name still spends a slot of the walk's own
// bound, so a share deep enough in resource forks can truncate a root on
// entries its report will never name. And a file that disappears
// between the walk and its probe is dropped with no report entry, because
// naming it would tell the household about a file that is no longer there,
// which the next scan could not corroborate. And a root that crossed the walk's
// own bound leaves out everything past the cut with one entry to say so instead
// of one per file, since a bound that reported per file would produce the flood
// it exists to prevent.
//
// The fourth is like the third, and newer: an irregular entry past
// maxWalkedIrregular. The walk still classifies it — the count that bound
// keeps is not fooled — but past that count it stops appending a
// ReasonNotRegularFile finding for each further one, so an entry withdrawn by
// a symbolic link landing past the cut leaves no row and no finding of its
// own. What used to stand in its place was only one aggregate WARN line in
// the scan's own log, never anything the household read — a real, if narrow,
// drop in what the API surfaced (#270, flagged during #231's own review).
// #270 closed it the same way the third exception is already closed: one
// pathless ReasonIrregularEntriesTruncated finding, added once per root at
// the point the aggregate WARN line already fires, stands in for every entry
// past the cap the way the third exception's own ReasonWalkTruncated stands
// in for everything past the walk's own bound — a household reading a full
// report now has the same signal an operator's logs already carried, even
// though it still cannot say which entry among however many landed past the
// cap was the one worth noticing. See maxWalkedIrregular's own doc for why a
// bound protecting a security-relevant signal costs part of that same signal
// once it is spent, and reasons.go's ReasonIrregularEntriesTruncated for the
// aggregate finding's own doc.
//
// The fifth is a file whose embedded media kind is one this server does not
// play — music, an audiobook, a music video, a podcast (#601). Its media_file
// row is kept, so an unchanged file is not probed again only to be skipped
// again, but it gets no title and no report entry: the household tagged it as
// what it is, and a share holding a music-video collection beside its films
// would otherwise bury every real finding under one row per clip. What stands
// in for the entry is an Info line naming the file and its kind, written each
// time the file is probed (see routeFiles).
//
// The series folder's bound is not a sixth, and what it costs a file depends
// on whether that file already had an episode number. One an earlier, smaller
// scan already numbered keeps that number and stays playable; one that is new
// this run is indexed all the same but never reaches the parser to be given a
// number at all, and so is exactly as unreachable to a client as a file that
// was never probed. The entry naming the folder is what tells the household
// part of it went unnumbered — it does not distinguish the two cases, because
// doing so per file would be the flood the bound exists to avoid.
//
// The per-folder cap on ReasonEpisodeSlotHeld findings is not a sixth either,
// and its shape mirrors the series folder bound just above rather than
// either walk-time exception: nothing about whether a blocked file's row
// survives changes past maxEpisodeSlotHeldFindings — it already lost the
// write to writeEpisodes' own retry loop, for the same slot-collision reason
// whichever finding names it, and keeps whatever row an earlier scan already
// gave it either way. What changes past the cap is only whether that loss is
// named individually or folded into the one ReasonEpisodeSlotHeldTruncated
// entry naming the folder instead — a report-shape cap on a write that was
// already lost, not a new way to lose one (#298). A per-root cap,
// maxRootEpisodeSlotHeldFindings, sits on top of it for the same reason and
// with the same effect on rows (#464). Reasons.go's
// ReasonEpisodeSlotHeldTruncated and series.go's maxEpisodeSlotHeldFindings
// have the fuller account of what a dot-rename plus a same-numbered
// replacement folder could do to a report before this cap existed.
//
// A skipped subtree is not a sixth either, and for the opposite reason to the
// series folder's: nothing below it is dropped, because nothing below it was
// ever looked at. The directory itself is named by an entry saying which of
// the two it was — unreadable, or nested too deep to descend into — and every
// row already indexed under it stays exactly as it was, playable and
// untouched. What goes unsaid is whatever changed down there while the walk
// could not see it, which no scan could report without reading the directory;
// the first scan that can read it reports it then. What it does cost outside
// itself is the numbering of the seasons that were enumerated: the series
// folder above it is parsed as though it were truncated, so a season that
// would have chained its anchor off the hidden one comes back ambiguous
// instead — see "Known and accepted limits" below.
//
// A subtree pruned past maxPrunedBytes is not a sixth either, and since #283
// not even the near miss it used to be. Past that budget the walk stops
// recording what it prunes, so such a subtree gets no entry naming it — but
// nothing under it is dropped from the index in exchange, because a record
// that may be silently partial is not one this package will reconcile
// against: the removal pass is skipped for the whole root, and one entry
// saying the root went a scan without one stands for every subtree past the
// budget, the same bargain the walk's own truncation makes.
//
// A directory renamed to a dot-prefix gets a version of that same protection,
// at any depth, but only when the walk can actually tell a rename from a
// deletion. Both leave the identical absence — no file, no finding, no
// retained path under the name the index still has — because a dot-named
// directory is dropped where the walk finds it, per the first exception
// above, before anything about it beyond its own path is ever recorded. What
// tells the two apart is that path: a rename leaves a same-named,
// dot-prefixed sibling behind for the walk to see, in the same place, and a
// genuine deletion leaves nothing at all. Only the first case is protected. A
// household that actually removes a folder still has it reaped, the same as
// always, at whatever depth it sits; a folder that only lost its name — to a
// household's own sync tool, or to whoever else can write to the share —
// keeps its rows until the name is put back or found some other way. A
// season folder renamed inside an otherwise untouched series is reached the
// same way a renamed series folder itself is: the series still being live
// elsewhere does not excuse the one season that is not, and the search for
// a dot-prefixed sibling climbs past an active ancestor rather than stopping
// at it.
//
// Two gaps remain, both accepted rather than fixed. A rename to an unrelated
// dot-name is invisible to this: "Alien (1979)" to ".disabled" leaves no
// ".Alien (1979)" for the walk to find, and the two names are not compared
// for any relationship beyond an exact match — fixing it would mean
// comparing directory contents rather than names, the same network cost
// identity by path was chosen to avoid in the first place. And a
// dot-prefixed directory that predates the deletion it is mistaken for the
// product of a rename protects a genuinely deleted sibling indefinitely: the
// evidence is "does a matching dot-name exist right now", not "did one just
// appear", so a share that has always carried, say, a stray ".Kino" will
// keep "Kino"'s rows for ever once "Kino" itself is actually removed — a
// title that stays listed, unplayable, until the name is put back or found
// some other way. The report does say so, every scan, the same as a genuine
// rename would — a ReasonDirectoryRenamed entry naming "Kino" — but the
// entry cannot itself distinguish an actual rename from this gap, since
// nothing this package observes ever could. Telling those apart would need
// the walk to remember more than one scan's own account of the root — out
// of scope for what a single walk can observe.
//
// The second of those two gaps is confirmed permanent rather than an open
// question (#242, following up #238 and its sibling #241). Telling a
// coincidental stray dot-name apart from an actual rename needs the walk to
// remember more than one scan's own account of the root — whether the same
// dot-sibling was already there last scan, or how long a protected pairing
// has held — and this package keeps no state across scans to compare
// against: no scan counter, no timestamp, nothing a later run could read
// back and reason from. Adding that would mean committing new persisted,
// per-directory state to a package that today reasons entirely from one
// walk's own observations, to catch a household's share having always
// coincidentally carried a stray dot-name — a real schema decision, not a
// fix this package's existing bookkeeping already affords, and
// disproportionate to how rarely the gap actually fires. The
// household-facing signal a title stuck this way already produces — listed,
// unplayable, no different in appearance from a rename genuinely still
// pending — already says something is wrong; what it cannot say is which of
// the two this is. The safe answer is the same either way, and the same one
// #241 already documents for AllowEmptyRoot's own protected prefixes: clear
// whatever is doing the protecting — delete or rename away the offending
// dot-named directory — and rescan. No later wording of
// ReasonDirectoryRenamed, and no amount of scrutiny of a single walk's own
// account of the root, will manage what the mechanism collecting it cannot.
//
// The reasons are persisted in unmatched_file.reason and served to clients, so
// they are API text. None of them contains a mount point. Most carry the
// file's own path, always relative to the root it was found under; the walk's
// own whole-root truncation and a path that turned out not to be relative at
// all carry no path; a series folder's truncation, its writeEpisodes call
// having blocked more files on a held episode slot than one report will name
// individually, an unreadable interior directory, an over-deep one, and a
// directory found dot-renamed each carry a directory's own relative path
// rather than any one file's — the folder or subtree the condition
// describes, not something inside it, since nothing inside was ever
// enumerated to have a path of its own this run.
//
// One file can fail in more than one way, and one root's report shows it once:
// the first reason wins, in walk-then-probe-then-parse order, because "the file
// could not be read" is more actionable than "it has no leading episode number".
//
// # When ffprobe is missing
//
// A Scanner built with no Prober is legal, and every scan against it fails
// immediately with a reason, before anything is walked and without changing a
// row. That is the deliberate half of the decision: cmd/mediaserver warns at
// startup rather than refusing to run, because the add-on supervisor restarts a
// container that exits — so refusing to start over a missing ffmpeg package
// would turn a broken image into a restart loop, and would take an
// already-indexed library away from a household that can still watch it.
//
// # Thumbnails
//
// A frame is grabbed from each file with ffmpeg and cached on the server's own
// disk, because the mount is read-only. Which frame is internal/media's
// business; what this package decides is which files are worth asking about and
// what a failure costs. The cached file is named by the image id itself, which
// since ADR 0010 is the capability that fetches it — so a listing of the cache
// is a listing of live capabilities, and ADR 0012 records why that is accepted
// rather than hidden behind a second name. The file's name, and the subtitle
// cache's below, is internal/cachefile's to give: this package writes and
// sweeps by it and internal/api serves by it, so the two cannot name a file
// differently.
//
// The identifier is derived rather than minted — from the library, the relative
// path, the size, the modification time and the extraction recipe — so it is
// computable from a row this package already holds, and whether the work is
// already done is one stat rather than a column to keep in step. That is the
// whole of why a rescan is still nearly free: an unchanged file yields the
// identifier it yielded last time, the cached file is found, and no ffmpeg runs.
// It is self-healing in the same stroke, because a cache somebody emptied is
// simply a stat that misses — though only as far as the next extraction
// succeeds. One that fails leaves the row pointing at a file that is not there,
// which is the better of the two available wrongs.
//
// The pass runs over every file still present rather than only the ones this
// scan probed, and that is deliberate. A library indexed before thumbnails
// existed has unchanged rows and an empty cache, and so has one whose extraction
// failed last time; none of those is ever a probe target, so tying the two
// together would make a backfill cost a full re-probe of the library over the
// network. As it is, an ordinary incremental scan fills them in. The first scan
// after an upgrade therefore takes markedly longer than the walk alone would
// suggest, which is a one-off.
//
// One extraction at a time, where two files are probed at once. A probe reads a
// header and waits on the network; a decode is this machine's CPU and memory,
// on hardware that may be serving a film at the same time. And one core at a
// time rather than one process: the decoder and the filtergraph are each held to
// a single thread, which is what makes that concurrency bound mean what it says.
//
// How many decodes run is bounded here; how large one may be is bounded in
// internal/media, and asked twice, in different terms each time. The skip
// before anything is forked reads pix_fmt and bit depth alongside geometry,
// so it scales with bytes per pixel rather than pixel count alone (#205); the
// decoder's own refusal, once a file's header understates itself, still only
// ever sees the pixel count, because probing is how those other two fields
// are discovered in the first place. The first is why an honest oversized
// file's extraction costs nothing at all; the second is why a header cannot
// be believed.
//
// "Costs nothing at all" is narrower than it reads, since #206: it describes
// the extraction skip once a row exists to skip extraction for, not the file's
// whole cost. internal/media's probe carries the identical ceiling now, so an
// honestly oversized file may never reach a successful probe at all. Since
// #213, though, that no longer costs an already-indexed title its row the way
// it first did: classifyProbeFailure recognises -max_pixels/-max_alloc's own
// refusal by its empty-Message shape — the document ffprobe was printing cut
// off before -show_error's object, leaving nothing to parse — and keeps
// rather than drops the file, reporting it instead. Only a refusal ffprobe
// actually explains still costs a row. See #206's and #213's paragraphs in
// internal/media's doc.go.
//
// The skip reads the geometry of the stream the probe selected, and ffmpeg is
// asked to map that exact stream by its ffprobe index rather than to pick one
// of its own — media_file.video_stream_index is what carries the index across
// the two passes. Before #207 the extraction pass chose independently instead,
// mapping the first video stream that was not an attached picture, which was
// not always the stream the probe preferred: a muxer's default flag and a
// still-image flag ffmpeg does not honour here could each send the two
// passes to different streams, so this skip bounded one stream's decode while
// a different one, sometimes unbounded, was the one actually forked.
//
// A failure costs a thumbnail and never a title. It is logged and not recorded
// against the file: the unmatched set describes files the scan could not place,
// and a title whose frame grab failed is indexed, playable and placed — putting
// it there would tell the household a working film was a problem. The row keeps
// whatever image it already had, on the same rule keepFile follows.
//
// A file whose probe read no duration is skipped rather than guessed at. The
// runtime is what places the frame, and an identifier is stable, so a frame
// taken at the wrong offset would be cached for ever rather than corrected.
//
// A file whose declared frame is too large is skipped on the same terms, and
// silently for the same reason. Too large in bytes rather than in pixels: the
// row's pix_fmt and sample depth are read beside its width and height, so of
// two files declaring the same frame the deeper or less subsampled one is
// admitted at fewer pixels than its neighbour. One that declares no size at
// all is not skipped: a missing dimension says nothing about how large a frame
// would be, and the decoder's own bound is what covers it. A missing or
// unrecognised pix_fmt is read the same permissive way, which is why a library
// indexed before those two columns existed keeps every picture it had until it
// is next probed. All of that reads the opposite way round from the container
// check beside it, deliberately, and internal/media says so where somebody
// would otherwise make the two agree.
//
// A series has no file of its own and borrows its earliest episode's image,
// keeping it for as long as that image is still one of its episodes' —
// otherwise an intermittent failure would move a series' picture back and forth
// and write the row every time. What an episode has, for this purpose, is what
// its row will carry rather than what this scan extracted, so a failed
// extraction does not move a series any more than it moves the episode.
//
// A run that produced nothing at all for a series leaves the stored image
// standing, which is the file-level rule above applied one level up. It has to
// be said separately because a series does not reach that rule through the same
// path an episode does, and getting it wrong blanks every series in the library
// the first time a deployment loses its ffmpeg.
//
// The cache is swept, and what makes that safe is a scan-wide fact rather than a
// per-root one. A frame is collected when no movie, series or episode row names
// it any more — which is what a changed file leaves behind, since a new
// identifier abandons the old entry rather than replacing it — along with any
// half-written frame a killed process left at that name plus a suffix.
//
// A frame also survives if this run produced it. Every file on the mount is
// extracted from, but only one that parses into a title gets a row to name it,
// so a file the scan could not place has a real frame and no reference — and
// collecting it would mean extracting it again on the next scan, and the one
// after that. A root whose scan failed at its walk, its empty-root guard or a
// probe pass — each before any database write, and each with its index rows
// still readable independently of what failed — gets the same protection a
// different way: it never reaches extraction this run, so its own untitled
// frames are added on its behalf from those rows instead of from anything
// just produced. A root that reconciled but left one file unconfirmed — under
// a subtree the walk skipped, or present only because the walk retained its
// path after failing to stat it — gets the same protection for that file alone,
// the same way: it was never handed to extraction this run either, so its
// frame is added on its behalf rather than left to look abandoned. A walk
// that stopped at one of its own bounds is the widest form of that same case
// rather than a different one: the removal pass does not run there at all, so
// every row past the cut is one this run neither found present nor deleted,
// and every one of them has its frame spared on that same reasoning. A root
// whose pruned-byte budget ran out is that same widest form without the walk
// ever being cut short — the removal pass is withheld from it too, for a
// doubt about what was pruned rather than about what was reached, and every
// row this run did not carry forward keeps its frame for the same reason.
//
// A season's cover is cached beside the frames and swept with them (ADR 0043).
// In a series library the walk sets aside poster.<ext> in a season folder and
// season<NN>-poster.<ext> or season-specials-poster.<ext> in a series folder
// instead of reporting them, and a season asks for its cover as its row is
// written: the cover's identifier comes from the poster's own path, size and
// modification time, a cached one costs a stat, and only a miss has
// internal/media compose it. Nothing is composed for a poster no season asks
// about, so planted posters cost no ffmpeg run. The season row names the
// cover; a poster that has gone clears it, one that could not be read leaves
// it, and a scan that cannot say which posters exist — a truncated walk —
// leaves every stored cover alone. A server with no ffmpeg knows its posters
// and cannot compose them: a poster that is there keeps its row's image. See
// covers in poster.go.
//
// A season only embedded tags name has no folder of its own on its row, and
// takes the poster of the folder its episodes sit in all the same: a library
// whose season folders are named "1 Season" is placed by its tags, and each
// folder's cover.jpg is that season's. It does so only where every episode of
// the season sits directly in that one folder, no other season claims it or
// has an episode there, and the folder's name does not declare a season
// itself. See
// seasonPosterFolders.
//
// A series' own poster is read the same way (ADR 0044): poster.<ext>,
// folder.<ext> or cover.<ext> directly in the series folder, in that order of
// preference, which a season folder accepts too. Its cover is the series'
// image in place of the frame a series otherwise borrows from an episode, and
// the cover of every season of it that no poster of its own reaches.
//
// A series with no poster of its own stores the cover of the first poster
// among its seasons instead, regular seasons in ascending number and the
// specials last, before it borrows a frame (ADR 0045). Which season's cover a
// series shows as the household watches on is not the scan's: the API chooses
// it when the series is read.
//
// Every poster is composed twice (ADR 0046): into the 16:9 cover a row's
// ImageID names, and into a 2:3 portrait its PosterID names, each cached under
// its own identifier and resolved for a season and a series alike. The cover
// decides: a poster whose cover is refused is not tried for its portrait, and
// one whose portrait alone fails keeps its cover.
//
// In a movie library the walk sets aside a film's poster (ADR 0047):
// <video name>-poster.<ext> beside the video, and poster, folder or cover
// .<ext> in a folder below the root, which only that folder's one film takes.
// A video that is on the mount and that the scan could build no title from, an
// unreadable one or one whose first probe failed without saying why, counts as
// a film of its folder too (#114), so a film does not take the folder's poster
// for the one scan its sibling is missing from.
// The nearer, the stem's, decides as a season's folder poster does. A film in
// a series root, a file tagged Movie, has the first of the two alone (#113):
// poster, folder and cover there are the series' and the season's, and so is
// season<NN>-poster in the series folder, whatever film sits beside it. Since
// the walk runs before any probe says which file is a film, every other
// -poster image in a series root is set aside as a film's, and one no film
// asks for is named in the log rather than reported as an unmatched file. A film's
// poster is composed into the portrait alone, which its row's PosterID names:
// its ImageID stays its frame, so no 16:9 cover is made for it.
//
// A film no poster file reaches takes the cover art its own video carries
// (#111, ADR 0047): the attached picture the probe recorded on its row as
// CoverStreamIndex, an MP4 or M4V covr atom, composed into the same portrait
// under media.EmbeddedPortraitRecipe and an identifier derived from the
// video's path, size and modification time. So it is composed once, found
// with one stat after that, and composed again only when the file changes; a
// film without a cover costs nothing. A poster file that is there decides even
// when it is refused, and the embedded cover is then not asked. A film in a
// series root takes its embedded cover on the same terms; an episode's is
// never read. A root with no poster file opens the cache all the same where
// one of its films carries a cover.
//
// A poster the walk saw and no series, season or film of the scan asked for,
// one in a folder that is no indexed season or numbered for a season the
// series does not have, or a film's folder poster in a folder of several
// films, is named at INFO once the root's titles are written: "a poster
// matched no indexed title", at most twenty a root. A poster a nearer one took
// precedence over is not named.
//
// A root with posters, or with a film whose embedded cover was asked about,
// logs one line when its pass ends, "resolved posters":
// how many it saw, how many covers were composed, found cached, refused or
// kept, how many series, season and movie rows a picture reached (#86), and
// how many of those films took an embedded cover. A poster
// that cannot be judged warns with its reason. A composed cover logs nothing
// of its own, so that line is what tells a poster that was used from one the
// scan never saw.
//
// The set of live identifiers is otherwise read from the image columns of the
// movie, series, episode and season rows and never from what the run just
// extracted. A title whose file nobody touched,
// or whose extraction failed, keeps the identifier it already had without a
// frame being produced for it this time; a sweep that asked the run instead of
// the index would delete exactly those pictures.
//
// Three things have to hold before anything is deleted, and each closes a
// different way of collecting a frame that is still wanted. The run has to have
// covered every configured root, because a scan of some of them is not a
// statement about the library. A row this boot was not configured with does not
// count against that: it is never scanned at all, and its titles' frames stay
// safe because the live set is read from every title row, scanned or not. No
// root's failure may have left something this run cannot account for: one
// that failed before writing anything, with its index rows still readable,
// left its half of the index exactly as the last scan wrote it and had those
// rows protect its own untitled frames on the way out — a walk, the empty-root guard or a probe pass, in that shape. Anything
// else still blocks: a root whose own index read is what failed, because that
// read is the one thing the protection above needs and there is then nothing
// to derive it from, on the same footing as a root that failed after it may
// already have written something. And the run must not have been cancelled,
// which is not implied by the other two: a cancellation landing after the
// last root has already succeeded leaves no failure behind at all.
//
// A sweep that cannot run costs disk and nothing else, so it never fails the
// scan. Every title still has its picture, every row still points at a real
// file, and the index the run just wrote is entirely correct.
//
// A run that does not qualify says which clause stopped it, because a scan that
// reports success while the cache grows is otherwise a state nothing connects:
// an operator who scans one library at a time never sweeps, and neither does
// one whose root's own index read failed, or whose root failed after it may
// have already written something this run cannot untangle from what the index
// now shows. A cache directory that does not exist yet is the one silent case,
// being the ordinary state of a deployment with no ffmpeg.
//
// # Subtitles
//
// Every text subtitle track a file carries — a mov_text stream the probe
// listed, or a .srt, .vtt or .ass sidecar the discovery pass recorded — is
// converted to WebVTT with ffmpeg and cached on the server's own disk, in a
// directory of its own beside the thumbnails (#607, ADR 0019). How a track is
// converted is internal/media's business; what this package decides is which
// tracks are asked about, what a failure costs, and when the work is done.
//
// Unlike a frame, a converted subtitle is named by its own bytes under a key of
// its own, not by the file it came from. The name cannot be recomputed from a
// row, so the row carries it, and "the work is done" is the row naming a file
// that is still in the cache — one stat per track per scan. What takes the
// identifier's place as the change signal is the storage layer: a media file
// whose size or modification time moved loses its tracks' names in the same
// transaction that records the new pair, and a sidecar whose pair moved loses
// its own the same way, so the pass converts exactly what changed and, for an
// untouched library, nothing. A full scan re-probes every file and converts
// none but the sidecars it relabels, which matters because pulling one track
// out of an interleaved MP4 can mean reading across much of it over the
// network. Content addressing
// buys two things in return: two identical sidecars share one cached file, and
// a sidecar that goes away and comes back converts to the name it had.
//
// A bitmap track — PGS, DVD, DVB — cannot become text without OCR. The probe
// records why on the track's row, in the vocabulary a file's own playability
// reason uses, and the conversion pass skips it on the codec alone rather than
// on that column, so a row from before the column existed is never forked for
// either, and a verdict a later build has widened does not hold a track back
// (#676). A track ffmpeg refuses — or whose output is not WebVTT, runs past
// the cap, or whose sidecar has grown past its own — keeps no name and has
// "conversion failed: …" recorded in the same column, on both tables, and is
// not asked again until its file changes and the storage layer clears the
// reason with the name (conversionFailure). Retrying it every scan would hand
// a file planted on the share a real cost per track per scan. A failure that
// says nothing about the track — a deadline, a signal, a share that would not
// open — records nothing and is asked again next scan, on the same judgement
// as a frame that could not be grabbed. Either way it is logged without its
// would-be name, which is the capability that fetches the file.
//
// A root's results are written once its conversions are done, in one
// transaction per table. A scan cancelled part way through still writes what
// its workers finished, under a context of its own bounded by
// conversionWriteGrace, because a name lost there is a conversion repeated.
//
// The sidecars a root records are bounded twice, per title and in total bytes
// per root (maxSubtitleSidecarsPerFile, maxSubtitleSidecarBytesPerRoot),
// since each one recorded is a conversion the scan runs and a file the cache
// holds; the embedded tracks are bounded by the probe's own stream ceiling.
// Conversions run under the thumbnail pass's concurrency and memory ceiling,
// for its reasons. The sweep is the thumbnail sweep's twin over the second
// directory, with its referenced set read from both subtitle tables and the
// names a retired track once held deliberately left out of it.
//
// # Known and accepted limits
//
// A file's identity is its path. Renaming a file is a removal and an
// addition, which mints a new identifier and orphans the playback progress
// recorded against the old one. The alternative — deriving an identifier
// from content — costs a full read of every file on every scan, over the
// network.
//
// Should the new name be one ParseMovie or ParseSeries rejects, and the file
// carry no tag that places it anyway, that new identifier never gets a movie or
// episode built for it — it is indexed all the same, because ffprobe read it
// before the name was ever tried, and reported all the same, because the name
// failed. The two are not in
// tension with each other; it is the same state a duplicate episode slot
// already leaves its loser in, not a gap the rename introduces.
//
// A directory's rename to a dot-prefix is the one shape of that same problem
// this package protects against, at whatever depth it happens, because that
// is where the walk can tell a rename from a deletion — a dot-prefixed
// sibling with the exact missing name in the exact missing place is what
// makes the difference. Two narrower gaps remain, both accepted rather than
// fixed. A rename to an unrelated dot-name — "Alien (1979)" to ".disabled" —
// leaves no ".Alien (1979)" for the walk to find, and the two names are not
// compared for any relationship beyond an exact match; fixing it would need
// comparing directory contents rather than names, the same network cost
// identity by path was chosen to avoid in the first place. And a
// dot-prefixed directory that predates the deletion it is mistaken for the
// product of a rename protects a genuinely-removed sibling forever, since
// the evidence is only ever "does a matching name exist now" — telling that
// apart from an actual rename would need the walk to remember more than one
// scan's own account of the root, which this package keeps no state to do.
// Confirmed a permanent limit rather than a deferred fix (#242); the fuller
// rationale is above, in the two-gaps paragraph.
//
// A season row is keyed by (series, number), not by folder, so a folder
// rename that wins an already-indexed season number away from another folder
// — naming.beatsClaim's tie-break, a plain "Season N" over a "Staffel NN" —
// updates that row's FolderName in place rather than minting a new season.
// The losing folder's files never moved, so the removal pass that would
// otherwise free an episode's slot never runs for them either: their
// media_file and episode rows survive untouched, fully playable under the
// winning folder's new FolderName, at the same time as being reported
// naming.ReasonDuplicateSeasonFolder for having lost the claim. A household
// can see a title playing normally in a row the same scan's report calls a
// duplicate. Withdrawing those episodes on this signal was considered and
// declined: beatsClaim's tie-break is a naming-convention preference between
// two folder names, not a judgement about which folder's content is correct,
// so deleting the losing folder's episode rows — and any resume progress
// keyed to them — on a file that never changed is not obviously the safer
// reading either, and the only existing withdrawal path (the removal pass's
// delete-on-disappearance, driven by a file's own path changing) does not
// reach this case at all. Accepted rather than fixed on that basis; pinned by
// rescan_test.go's own regression scenario for a folder rename that collides
// with an already-indexed season (#333).
//
// The relabel carries the winning folder's NumberingMode as well as its
// FolderName, so the losing folder's surviving rows can keep the
// AbsoluteNumber they were written with under a season now stored as
// season-relative. Their EpisodeNumber is still the season-relative slot they
// play in, and no reader derives one field from the other. This is not a
// season write that committed ahead of a failed episode write: a rescan of the
// unchanged tree reproduces it exactly. It clears once the winning folder goes,
// the season taking the losing folder's mode again. If the losing folder goes
// instead, its files are tombstoned rather than deleted: their rows drop out of
// every listing at once but keep their slots, AbsoluteNumber and all, until the
// reap — thirty days on, or in the first scan a present file claims one of
// those slots (ADR 0011, ADR 0013, #375). Accepted with the rest of #333.
// Scenario 21 in series_internal_test.go pins the unchanged reconcile and the
// winning folder's removal; the losing folder's removal follows from the
// tombstone rules rather than from a test of its own (#467).
//
// That in-place update is exactly what a folder named to win the tie-break by
// its choice of invisible bytes would exploit — "Season\r01" sorts before
// "Season 01" — so when the winning name has a lookalike that renders the
// same, naming withholds the season instead: every claimant's files are
// reported naming.ReasonConfusableSeasonFolder and nothing is written for the
// number, leaving the indexed FolderName and its episodes as the previous scan
// left them (#399). So it does when a titled winner's title differs from
// another claimant's only by letters of another script, or is itself spliced
// from two scripts; naming decides that too, and no step here changes (#502).
//
// The same holds one level down. A file added beside an indexed episode under
// a name that renders the same — "02 - Lügen.mp4" with a combining grapheme
// joiner spliced before its diaeresis, which sorts first — would win that
// episode's slot on bytes alone, so naming withholds the slot instead: both
// files are reported naming.ReasonConfusableEpisode, nothing is queued for the
// slot, and the indexed episode's row — its ID, its MediaFileID and its title
// — stays as the previous scan left it. An incremental and a full rescan reach
// the same answer, so pressing "rescan everything" never hands the slot to the
// lookalike either (#419). A twin differing only by its extension or by the
// padding on its number — "02 - Lügen.m4v" or "002 - Lügen.mp4" — is withheld
// the same way, and the indexed row stays just the same (#423). So is one
// differing only by the separator after its number or punctuation at the edge
// of its title, "02 - Lügen-.mp4", which the app shows under the same title
// (#429). So is one whose title differs only by letters of another script,
// "02  Lügеn.mp4" with a Cyrillic е, or a winner whose own title is spliced
// from two scripts; naming decides both, and no step here changes (#439).
// Keeping the row means keeping its slot too: if the same scan
// renumbers the season, a sibling whose new number lands on that slot is
// blocked by the withheld row and reported ReasonEpisodeSlotHeld, not as a
// duplicate of a file it never shared a number with (#427).
//
// And it holds one level up, where there is no tie-break to win but the same
// two-names-one-rendering problem: two series folders spelled "Die Anfänge",
// one decomposed as a Mac writes it over SMB and one precomposed, would
// otherwise index as two series under one name. Two distinct names share no
// number to fight over, so neither spelling is trusted over the other:
// naming.ClaimSeriesFolders withholds every folder in the group, each file
// below each of them is reported naming.ReasonConfusableSeriesFolder,
// reconcileSeries hands none of them to naming.ParseSeries, and nothing is
// written for either spelling. A series an earlier scan indexed under one of
// them keeps its row, its episodes and their IDs, but takes no updates while
// the collision stands — a file added below it meanwhile is reported rather
// than indexed until the twin is gone (#414). Only the series folders this
// scan reached are compared, never the names already indexed, so a folder
// genuinely renamed to a lookalike spelling of its old name is indexed as a
// rename rather than withheld; the cost is that a lookalike the walk never
// reached — past a truncated walk, or inside a skipped subtree — goes unseen,
// and the folder that was reached is indexed as though alone. Numbering
// overrides still match a series folder's name byte for byte, so one keyed by
// either spelling applies to that spelling only; while the pair is withheld it
// applies to neither, and logUnmatchedOverrides does not log it as unmatched,
// since the report already says why the series went unwritten.
//
// The removal pass is driven by the walk, so on its own it would read a file
// renamed or moved inside any withheld scope — a series folder, a season or an
// episode slot — as gone, and tombstone the episode row and the progress
// against it while its new path, withheld with everything else there, earned
// nothing in its place. So scanRoot builds the series plan before that pass,
// and a vanished row backing an episode inside a scope this scan withheld is
// kept instead: under a withheld series folder, under an indexed spelling since
// renamed to a third lookalike of it, or at a season number or episode slot
// naming.ParseSeries reported withheld (#443; see seriesPlan.holds). The
// trade is deliberate. A file genuinely deleted inside a withheld scope stays
// listed, and fails to play, until the collision is resolved; one moved out of
// it into a series or season that is not withheld is listed at both places
// meanwhile. Two lookalikes planted beside an indexed series reach further:
// still colliding with each other once the household deletes the original
// outright, they keep the whole deleted series listed, cached frames and all,
// until one of them goes. Either beats losing an episode and its progress to a
// rename the household cannot see the cause of. An operator hears of it from
// one WARN per series root, counts only — series, seasons, slots and rows
// kept, never names, since the names are what draw alike (see logWithheld).
// Once the twin is gone nothing is withheld, the next scan tombstones whatever
// really left, and from then its slot is freed like any tombstoned row's: in
// the first scan a present file claims it — the same scan, for a file renamed
// while keeping its number — and otherwise once the retention window has run
// (#375).
//
// Withholding alone would leave the household with report rows that draw alike,
// or, for a winner withheld only for mixing scripts, rows under one reason with
// nothing marking the file the index holds, and either way no way to tell which
// file to keep (#534). So the claimant whose file already backs an episode — at
// any of the three levels — is reported under
// ReasonConfusableEpisodeIndexed, ReasonConfusableSeasonFolderIndexed or
// ReasonConfusableSeriesFolderIndexed instead of its base reason, and every
// lookalike row's path is escaped through textsafe.EscapeLookalikePath rather
// than the textsafe.EscapeControlAndBidi every other row takes: the lookalike
// form writes out whatever the two names differ by, so each keeps a row that
// reads apart from the other (#424; see incumbentReason and dedupeFindings).
// A withheld series folder too large to number takes it for its truncation
// row as well (#444; see escapesAsLookalike), and so does an ordinary row whose
// path draws, segment by segment, like a surviving lookalike row's in the same
// root's report — a symlink named like a claimant plus a variation selector,
// or the unreadable row of a withheld folder beside its twin's truncation row
// — so it cannot sit beside that row drawn identically (#494; see
// dedupeFindings). Two ordinary rows that draw like each other, with no
// lookalike row between them, keep the ordinary form. The lookalike rows, base
// and Indexed at every level, rank ahead of ordinary unmatched files in a
// capped report,
// so a flood of unparseable files beside a lookalike pair cannot push its
// explanation out (#425; see unmatchedPriority). Within that tier the cap
// keeps or drops a collision's claimants together, by the naming.Collision
// each row carries, so a report never shows one claimant of a group without
// the rest (#458; see addUnmatched).
//
// Peak memory still scales with the largest root — the walk's file list, the
// index's rows for that root held in more than one live copy as the reconcile
// pass proceeds, and a whole series folder handed to the parser in one go
// because the numbering rules need it (maxWalkedFiles' own doc has the full
// per-stage accounting) — but the three things this package accumulates
// itself are now bounded rather than open-ended. A root that would visit more
// than maxWalkedFiles entries, or spell more than maxWalkedBytes of file path
// across them — each path measured as wide as its report row could be
// written, escapes and all — stops with one ReasonWalkTruncated finding; a
// series folder that would hand more than maxSeriesFolderFiles paths to one
// naming.ParseSeries call is truncated to that many, with one
// ReasonSeriesFolderTruncated finding naming the folder; and a root whose
// index already holds more than maxIndexedFiles rows, or more than
// maxIndexedBytes of path across them — the one of the three that bounds what
// a prior scan left behind rather than what this one visits or groups — has
// loadRoot reap just enough of its oldest tombstones the walk did not find
// again to fit (#376), and refuse the read outright if that cannot, with
// errRootIndexTooLarge
// rather than a finding, since by the time it would fire nothing has been
// read to name a folder or a file from (#233, #524). An operator who wants the Go
// runtime to apply a soft ceiling of its own rather than rely on this
// reasoning can set one — see config.Runtime.MemoryLimitMiB, which bounds
// this process and not the ffprobe children beside it.
//
// These two walk bounds are one bound in two variables, and the second exists
// because the first is an assumption rather than a guarantee. maxWalkedFiles
// reasons from a worst-case byte cost per entry, which holds for a household's
// real filenames and not for a mount anyone can write long names to: nested
// far enough, an entry can reach the walk's own ceiling of maxWalkDepth
// components — a ceiling the walk sets itself rather than one it trusts
// PATH_MAX to impose — and cost about fifty-five times what that figure
// assumes on disk alone, so a plausible count of them would exhaust the
// machine without the count ever being reached. maxWalkedBytes is what
// makes the assumption unnecessary. It charges each ordinary file path at the
// width a report could write it at — the wider of the two forms,
// textsafe.EscapeLookalikePath's, read off textsafe.EscapedLookalikeWidth, on
// every root, since a movie root can hold a series of TV-Show-tagged files
// whose rows are lookalike claimants too (#547, #601) — without building the
// string, rather than at its width on disk — up to six times as
// much for a name made of control bytes — so the escaped copy the report
// keeps beside the raw one is inside the bound rather than up to six times
// past it (#493). maxPrunedBytes charges a pruned subtree's path the
// same way: such a row is
// ordinary, but it takes the lookalike form when it draws
// like a lookalike row's path (#494), and any number of distinct names can
// draw like one claimant.
//
// Those two bounds leave a narrower gap of their own, only partly closed. A
// symbolic link or other non-regular entry — the one thing this package can
// find that a root escape attempt would look like, and the only signal it
// ever produces of one — used to be charged against maxWalkedFiles and
// maxWalkedBytes exactly like an ordinary file, so enough ordinary file or
// path-byte volume ahead of it, in whatever order the filesystem happened to
// hand entries back, could exhaust either bound before the walk ever reached
// it. Nothing downstream could rescue a finding that was never produced
// (#231, distinct from #222's report-level gap, where the finding at least
// exists for addUnmatched to prioritize). maxWalkedIrregular closes part of
// that: a symbolic link or other non-regular entry is classified, and its own
// reporting decision made, before either of the other two ever gates that
// classification — charged against maxWalkedBytes not at all, and against
// maxWalkedFiles only afterward, once the decision is already made — so a
// flood of irregular entries can no longer exhaust either budget cheaply (it
// still costs the same volume an ordinary flood would, once maxWalkedFiles'
// charge catches up), and an irregular entry the walk does reach is
// classified whatever either budget already held at that moment. It needs a
// bound of its own for the same reason maxWalkedBytes does: without one, an
// attacker could flood the root with irregular entries instead and grow the
// report — though not the walk's own runtime, since maxWalkedFiles still ends
// it — without limit.
//
// What it does not close is the scenario #231 is actually about: ordinary
// file or path-byte volume ahead of an irregular entry, in whatever order the
// filesystem hands entries back, can still exhaust maxWalkedFiles or
// maxWalkedBytes before the walk ever reaches that entry — exactly as before
// maxWalkedIrregular existed. This bound only ever helps an entry the walk
// gets to; it cannot make the walk get to one sooner, and a directory still
// costs one maxWalkedFiles slot to open regardless of what turns out to be
// inside it. Closing that fully would mean either letting an unbounded tree
// of directories run the walk forever — the exact risk maxWalkedFiles exists
// to close — or paying for a second, cheap enumeration pass over the whole
// tree before or alongside the bounded one, doubling the directory-read cost
// of every scan, including a clean rescan of an untouched library, which is
// the one cost this package works hardest to keep near zero. Both are judged
// too expensive for a detection-signal gap against a control
// (internal/streaming's os.OpenRoot and filepath.IsLocal checks) that already
// contains the actual escape regardless of whether it is ever noticed here.
// #231 stays open on that basis: what shipped narrows the gap — an irregular
// flood can no longer trip either budget cheaply, and the one coincidence of
// an irregular entry landing exactly on a truncation cut is gone — without
// claiming to close it.
//
// A second, narrower residual used to ship alongside that one, on the
// reporting axis rather than the classification axis: past maxWalkedIrregular,
// the walk stopped adding a per-entry finding for each further irregular
// entry, so a flood large enough to spend that bound — a few thousand
// entries then, a thousand or so since #526 lowered it, either way far short
// of what maxWalkedFiles needs — could make one specific
// irregular entry among many go unreported, with only an aggregate WARN log
// to say how many were left out. That log reached an operator, not the
// household-facing report or unmatched_file, which was a real, if narrow,
// drop in what the API surfaced. #270 closed it: past maxWalkedIrregular,
// walkRoot now appends one pathless ReasonIrregularEntriesTruncated finding,
// once per root at the same point the aggregate WARN line already fires, so a
// household reading the report is told the same thing the operator's own logs
// already said — that this root classified more irregular entries than it
// individually named, without saying which one among them was worth noticing.
// What doing better would still take — naming that one entry itself — is not
// this fix's claim: a scoped bound this cheap to trip earning a per-entry
// finding past its own cap would be the flood the bound exists to prevent, so
// the aggregate entry is deliberately as far as #270 goes.
// Traversal order is filesystem-defined rather than promised (see walkRoot's
// own doc) either way, so which entries, if any, fall past whichever bound
// trips is non-deterministic across scans of an unchanged tree, the same
// trade the truncation-reproducibility discussion below already accepts for
// every other bound in this section.
//
// A related but structurally different flood risk sat in series.go rather
// than walk.go, and #298 closes it the same way #270 closes this one:
// writeEpisodes reported one ReasonEpisodeSlotHeld finding per blocked
// episode, up to maxSeriesFolderFiles per series folder, for a file whose
// newly-resolved slot collides with a stale row one of this package's own
// protections left standing (maxSeriesFolderFiles' own cap, a removal pass
// scanRoot skipped outright, or a subtree the walk skipped — see
// writeEpisodes' own doc). Nothing capped that count the way
// ReasonSeriesFolderTruncated, ReasonWalkTruncated and
// ReasonIrregularEntriesTruncated already cap theirs: a household member who
// dot-renames an indexed season folder and drops a same-numbered replacement
// in its place could make writeEpisodes' own retry loop stall on every
// surviving episode at once, each earning its own ReasonEpisodeSlotHeld
// finding — and because that reason is correctly tierOperational (#268's
// fix, the same tier ReasonDirectoryRenamed holds), a large enough flood of
// it could evict genuinely different tierOperational signals from a full
// report through unmatchedRank.compare's own (root, anchor, path) tiebreak,
// including the one ReasonDirectoryRenamed finding that is the only
// report-visible trace of the dot-rename that armed the flood in the first
// place. #298 closes it: past maxEpisodeSlotHeldFindings blocked files in
// one series folder, writeEpisodes withdraws every individual
// ReasonEpisodeSlotHeld finding for that folder and reports one
// ReasonEpisodeSlotHeldTruncated finding naming it instead, bounding one
// folder's contribution to that tier to a small, fixed count regardless of
// how many episodes the dot-rename trick manages to stall.
//
// One folder, but not one root. #427 made a renumbering cascade report
// ReasonEpisodeSlotHeld for every file in it — a withheld or rejected
// incumbent's stale row blocking a sibling, whose own unmoved row blocks the
// next — which a household can produce in as many folders as it likes, so a
// handful of crafted folders could still fill the tier. #464 closes that one
// level up: reconcileSeries keeps a root's first
// maxRootEpisodeSlotHeldFindings slot-held entries, the per-folder aggregate
// counted among them, logs a WARN line, and reports one
// ReasonEpisodeSlotHeldRootTruncated finding naming the first folder it
// dropped entries from. Unlike the per-folder fold, which withdraws every
// individual entry at once, this one is first-N, the shape maxWalkedIrregular
// already uses per root.
//
// A narrower residual sits outside all four bounds rather than past any of
// them: an irregular entry the walk would otherwise reach and classify, sitting
// under a directory that is itself pruned for its dot-prefixed name before it
// is ever opened. maxWalkedIrregular's own classify-before-prune ordering
// covers the entry in that directory's own place — a symlink named
// ".AppleDouble" is reported — but not an entry placed inside a real
// ".AppleDouble", which is never opened to be seen at all (#226). See "What the
// walk decides" above for the full accounting; noted here because it is the
// same "detection signal only, containment untouched" shape as maxWalkedIrregular's
// own residual just above, and it is deliberately not folded into that one:
// what limits it is the "." exclusion pruning a whole subtree on a name, not
// either walked-entries budget.
//
// maxWalkDepth bounds a fourth thing none of the first three describe: not
// what the walk keeps but what it holds open while it is still descending. A
// directory the walk descends into spends one entry and no path bytes, while
// costing an open handle and a batch of buffered entries at every level of it
// — so a tree nested deeply enough exhausts the machine while maxWalkedFiles
// and maxWalkedBytes both still report a root that has barely started.
// Neither it nor maxWalkedIrregular truncates the walk by itself, and for the
// same reason: each is cheap for whoever can already write to the share to
// trip — a few dozen mkdir calls, or a thousand or so ln -s calls — which says
// something about that one pocket of the tree, or that one axis, and nothing
// about the rest of the root, unlike the genuine accumulation maxWalkedFiles
// and maxWalkedBytes need. maxWalkDepth's over-deep directory is skipped
// rather than the whole walk stopped: walkResult.skipped records its path,
// and the walk continues with everything else. An unreadable interior
// directory gets the identical treatment for the same reason: what failed is
// local, and the response is scoped to match. maxWalkedIrregular's response is
// scoped the same way, just on a different axis: past it, no new per-entry
// finding is added for each further irregular entry — one aggregate
// ReasonIrregularEntriesTruncated finding stands in for the lot, added once
// per root rather than once per entry (#270) — and everything else — the
// rest of this root's walk, and every other root's — continues exactly as if
// the bound did not exist. The skipped directory's own path is charged against
// maxPrunedBytes, a separate budget from maxWalkedBytes sized identically but
// spent only by what the walk prunes rather than enumerates for itself (see
// maxPrunedBytes' own doc), so a flood of over-deep or unreadable directories
// — or dot-prefixed ones, which spend the identical budget — can still
// exhaust it, the same volume argument that applies to maxWalkedBytes. What
// exhausting it costs at the walk level is scoped rather than whole-root,
// though (#239, closing a gap where this used to share maxWalkedBytes and
// could stop the walk outright): further skips and hidden directories simply
// stop being added to walkResult.skipped or hiddenDirs — no per-subtree
// record, and so no finding naming them either — while the walk keeps going
// and every subtree already recorded before the budget ran out keeps its
// place. What that no longer costs those additional subtrees, since #283, is
// the pre-#57/#238 handling: nothing is reconciled against a record that may
// be silently partial. What it costs at the removal level is whole-root
// after all, though, and deliberately so (#283, closing the gap that scoped
// response left open): removeVanished cannot tell, from a skippedSet that
// may itself be silently incomplete, which unprotected rows are genuinely
// gone and which are not, so it does not run at all for the rest of that
// root's scan once walkResult.prunedIncomplete is set — see its own doc, and
// scanRoot's use of it alongside walkResult.truncated.
//
// All eight numbers, and maxIndexedBytes beside them, are provisional —
// reasoned rather than measured on the Pi this server targets, maxPrunedBytes,
// maxIndexedFiles and maxIndexedBytes among them only in the sense that each
// is tied to another by definition rather than independently reasoned
// (maxWalkedBytes, maxWalkedFiles and maxWalkedBytes, respectively) —
// but what they buy is not provisional: a root's report reaches
// unmatched_repo.ReplaceForLibrary's write instead of the run dying somewhere
// before it, at the same point on every retry, for ever. maxIndexedFiles, with
// maxIndexedBytes, is the one exception to that last claim, deliberately: past
// either, loadRoot never reaches a write, or a report, at all — see
// errRootIndexTooLarge — so what a
// root gets instead is the same repeated, named Status.Error every other
// whole-root refusal in this package gives, not a report entry of its own.
//
// None of the other six costs a row on its own — maxWalkedIrregular is the
// one exception, and already has its own paragraph above and its own
// exception in "Nothing is dropped silently": past it, an entry that had
// replaced an already-indexed file can lose that file's row with nothing in
// the report to say why, because the removal pass runs normally on a bound
// that never sets walkResult.truncated. maxPrunedBytes very nearly was a
// second (#283): a skipped subtree or hidden directory chargePruned refuses
// to protect past that budget used to cost its row exactly that way and
// exactly as silently, since a finding is only ever raised for a subtree
// this walk can also protect — see chargePruned's own doc. What stops that
// now is walkResult.prunedIncomplete: once the budget runs out, removeVanished
// does not run at all for the rest of that root's scan, the same whole-root
// response a truncated walk already gets, and one ReasonPruneBudgetExhausted
// finding says so — see maxPrunedBytes' own doc and its field's for why
// gating the per-subtree finding on chargePruned's own verdict still keeps
// the report bounded even though removal itself is no longer scoped to just
// the one subtree once the budget is spent. A truncated walk skips
// the removal pass for that root entirely — what it never got far enough to
// see is not proof the file has left the mount, the same reasoning the
// empty-root guard above applies for a different cause — so nothing above
// the cut is deleted; it simply does not gain or lose an entry until the
// root shrinks back under the bound or the bound is raised. A skipped
// subtree within maxPrunedBytes, while the budget still holds, gets the same
// protection without the same cost to the rest of the root: removeVanished
// still runs for everything outside it in the same scan, leaving only that
// one subtree's rows untouched. A file past the series folder's bound keeps
// its row and loses only its numbering — and because the cut is lexical
// while a season is numeric, a season that survived the cut in full can lose
// its own numbering
// too: reconcileSeries tells naming.ParseSeries when a folder's file list may
// be incomplete, for its own bound, the walk's, or a season beneath it the
// walk pruned rather than enumerated — one it could not read, one nested too
// deep, or one a dot-rename took out from under its own name — and a call
// told that never chains a season's absolute reading off the one before it,
// so the season comes back ambiguous rather than numbered against an anchor
// that may not be the season it actually followed. Raising any of these
// numbers is a one-line change; what it costs is the memory arithmetic
// above.
//
// The cost of one directory listing used to escape all of this, and no longer
// does. filepath.WalkDir reads a directory whole before the walk sees any entry
// in it, so a single folder of extreme size was paid for in full before the
// first of its entries had been counted — the walk's own bounds then fired on
// what that read had already produced, which is the exhaustion they exist to
// prevent rather than a defence against it. The walk is hand-rolled now: it
// opens a directory, reads readDirBatchSize entries at a time and descends the
// moment it meets a subdirectory, so what it holds is one handle and one batch
// per level of nesting, and maxWalkDepth bounds how many levels there can be.
//
// That cost the walk its visiting order, which is accepted rather than worked
// around. os.ReadDir sorts what it returns and filepath.WalkDir inherited a
// fixed lexical order from it; reading in batches means taking the order the
// filesystem gives and re-sorting nothing, because sorting would mean buffering
// the directory whole again. Nothing downstream depends on that order — the
// report is sorted by path in dedupeFindings, the series grouping sorts from a
// map of its own, and the only place the walk's order still shows is which file
// probeAll forks a child for first.
//
// What a rescan of a truncated root does want is that the set of entries before
// the cut stays put across two scans of an unchanged tree, so its report does
// not move between runs nothing prompted. A live mount hands an unchanged
// directory back the same way twice in practice; neither NFS nor CIFS promises
// it, and a remount or a restart is under no obligation at all. So it is an
// observation rather than a guarantee, and deliberately not one anything
// safety-relevant rests on: the removal-pass skip and the empty-root suspension
// above both key on the truncation flag alone. Where the observation fails, a
// truncated root reports a different shape from one scan to the next and the
// rows it has already indexed accumulate rather than being withdrawn — no row
// deleted for a file that is still there, and no scan refused that could have
// completed.
//
// One open still cannot be made non-blocking: os.OpenRoot itself, called once
// per walk to establish the *os.Root every directory below the configured
// root is then opened through. Every open that follows — the root's own
// listing open and every interior directory descended into — carries
// O_NONBLOCK and decides from the resulting descriptor, so none of them can
// be parked in the kernel by a directory replaced with a named pipe between
// the walk seeing it and opening it. os.OpenRoot itself takes no flags, and
// an *os.Root can only be minted from a path — os.OpenRoot or Root.OpenRoot,
// neither of which will take a descriptor the caller opened with flags of
// its own — so the configured root path is the one place that guarantee does
// not reach, and reaching it would mean giving up the confinement every open
// below it now depends on. Unchanged, either way, from the walk's behavior
// before it held an *os.Root at all. The same reasoning the root check
// described next rests on applies here too: a library's root is
// operator-configured, not attacker-chosen, so this is a narrower and
// differently-shaped exposure than the one #236 closed for every directory
// beneath it.
//
// os.OpenRoot also resolves the configured root by name exactly as the Lstat
// before it does, which used to leave the root check-then-use the same way a
// directory beneath it was before #236 — a root swapped for a symlink, or for
// another directory entirely, in the gap between the two would be opened
// rather than refused, and #236 scoped itself to every directory beneath the
// root rather than to this. #279 closed it the same way #236 closed the
// interior case: the descriptor os.OpenRoot produced is compared against the
// earlier Lstat with os.SameFile, and walkRoot refuses with errRootUnreadable
// on a mismatch. internal/rootdir owns that check, and internal/media and
// internal/streaming make the same one through it per file and per request
// (#351). What that does not reach is the residual just above — an
// os.OpenRoot that resolves to a named pipe still blocks before this
// comparison ever runs, since nothing can be checked about a descriptor that
// open(2) has not yet returned.
//
// The *os.Root itself is held for the whole of one walk, not renewed per
// directory and not cached across walks or requests. internal/streaming and
// internal/media both mint a fresh one per request rather than caching one,
// because a cached *os.Root is a descriptor to a directory and a directory
// survives an SMB remount as a handle to the old filesystem — serving a
// household stale bytes from an unmounted share is worse than paying for a
// new Root each time. A walk accepts the same handle for longer, for the
// length of one root's traversal rather than one file's, on the same
// reasoning scanRoot already applies to a single scan: a run that started
// against one mount and finished against a remounted one is a shape of
// staleness this package already treats as a single run's problem to absorb,
// not a reason to reopen partway through and risk resolving the second half
// of a tree against a root the first half never saw.
//
// # Where a title's fields come from
//
// Three sources describe a title, and for every field this package fills from
// them the order is the same: the tag the file embeds about itself, which the
// probe recorded on its media_file row, then the .nfo sidecar beside it, then
// its path or folder (#599, ADR 0021). A source that says nothing usable about
// a field leaves it to the next, field by field, so a file that tags only its
// year still takes its title from its name, and an untagged library indexes
// exactly as its paths say.
//
// For a film, ©nam outranks the title naming.ParseMovie reads off the base
// name, ©day the bracketed year, and the embedded synopsis the .nfo. A film
// whose name yields no title is still indexed when its ©nam renders as
// something, rather than reported; a path that is not relative is refused
// whatever it carries. For an episode, tvsn, tves and ©nam go to
// naming.ParseSeries through naming.Override.Embedded, which places and
// numbers the file by them — a tagged file needs no season folder, and its
// tagged number is season-relative, never absolute — and the embedded synopsis
// outranks the episode's .nfo here, as for a film.
//
// Genres follow the same order for a film and an episode alike, and are
// weighed independently of the description: the genres ©gen names, then the
// .nfo's <genre> elements, then none — never anything from the path. Both are
// split on ; / and , by naming.SplitGenres, deduplicated without regard to
// case and capped at naming.MaxGenres (#600, ADR 0023).
//
// A series' title is the show name, tvsh, carried by the most of its placed
// episodes, a tie going to the name whose first carrier sorts first by path,
// and the folder's parsed title when none carries one; the folder name stays
// the series' key, so a retag renames the row rather than minting a new one.
// A series' or season's description is its own .nfo's alone, whatever its
// episodes embed. A series' genres are not written here as a client sees them:
// internal/storage rolls them up from its live episodes' genres whenever the
// series is read, and only when that names nothing falls back to the folder
// genres this package does write — the <genre> elements of the series'
// tvshow.nfo, kept on the row beside its description and carried forward while
// that file cannot be read (#619, ADR 0024). The two are never merged, so one
// genre-tagged episode hides the folder's whole list. A series keyed by its
// show has no tvshow.nfo and so no fallback, and a season.nfo's genres are
// never used.
//
// A tag is as writable as a filename, so it is held to the same refusals: a
// title that renders as nothing is no title (naming.EmbeddedTitle), and no tag
// can carry a file into or out of a season naming.ParseSeries withholds.
//
// # Which kind a file is
//
// A root's configured type is the kind its files are by default, and the
// media kind a file embeds — the MP4 stik atom, which ffprobe reports as
// media_type — outranks it (#601, ADR 0022). routeOf has the table: Movie
// makes a film and TV Show an episode, in either kind of root; TV Show needs
// tvsh, tvsn and tves as well, and a file lacking any of them takes the root's
// type with a warning naming what it lacks; a kind media.ClassifyKind knows to
// be no film and no episode is not indexed; and no stik, or one it does not
// recognise, takes the root's type. Only stik moves a file: show, season and
// episode tags without it change nothing about where the file goes, so a
// library tagged before #601 indexes as it did.
//
// An episode inside a series folder joins that folder's series, as ever. One
// in no series folder — anywhere in a movie root, or loose in a series root —
// joins the series keyed by its show, naming.ShowKey, which no folder name can
// equal; naming.ParseShow places it by its tags alone, and the series reads no
// tvshow.nfo, having no folder to read one from. A loose file tagged with a
// folder's own show name is therefore a second series beside the folder's.
// Shows are bounded as folders are: each is cut at maxSeriesFolderFiles, and
// shows whose names render alike are withheld whole under
// naming.ReasonConfusableShow.
//
// A file whose kind changes between two scans moves from one title to the
// other, its playback positions with it — reconcileTitles has the order — and
// one whose new title is refused keeps its old one until a scan can place it.
//
// # Numbering-mode overrides
//
// A household can force a season's numbering mode rather than have it detected,
// per series and per season, through Options.NumberingOverrides. Nothing about
// that is decided here: cmd/mediaserver resolves the configured roots into a
// map keyed by library name and then by series folder name, reconcileSeries
// looks the folder up as it hands that folder to naming.ParseSeries, and
// internal/naming applies the answer. A Scanner built with none behaves exactly
// as one built before the option existed.
//
// The key is the library's configured name rather than a field on
// library.Library, because that value round-trips through the index between
// configuration and here and LibraryRepo.Sync persists only its name, type,
// path and identifiers — an override carried on it would vanish before this
// package saw it.
//
// An override changes what is stored for a season and nothing else. It does not
// suppress a report entry, rescue a file the parser rejected, or exempt a
// folder from the truncation rules above: a series folder handed over as
// truncated still withholds every anchor, so a season forced to absolute there
// resolves against no anchor and its numbers are stored as written.
//
// New re-validates every mode this map names against
// library.NumberingMode.Overridable before building a Scanner at all (#307),
// rather than trusting that whatever assembled Options already went through
// config.Validate's check, which asks the same method.
// cmd/mediaserver's path always does, today, but a second config-construction
// path — the add-on's options schema, or a direct caller of this package —
// would otherwise reach naming.ParseSeries with an unvalidated string and fail
// only once it hit the numbering_mode CHECK constraint at scan time.
package scanner
