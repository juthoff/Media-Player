package scanner

import "unicode/utf8"

// Why the scan could not place a file, for the cases that arise before or
// instead of parsing.
//
// These sit beside internal/naming's Reason constants and are the same kind of
// thing: they are persisted in unmatched_file.reason and served to clients as
// UnmatchedFile.reason, which makes them API text rather than diagnostics.
// Changing one leaves rows written by an older build reading differently, so
// the set is kept visible at once. The web client also keys its "How to fix"
// hints on these exact texts (web/src/admin/unmatchedHints.ts), and its test
// reads this file: a reworded or new reason needs a hint there too, and each
// Reason declaration must stay one plain double-quoted literal for that test
// to parse it. The client recognises each …Indexed text as its base reason
// plus "; this file is one the library currently plays", so that shape is
// load-bearing too.
//
// None of them contains a path, a folder name, an extension, or anything else
// copied off the mount. UnmatchedFile.Path is where a name goes, and a name on a
// shared drive is written by whoever can write to that drive. It is the file's
// own path for all but nine reasons, which describe a condition no single file
// is responsible for: ReasonSeriesFolderTruncated,
// ReasonEpisodeSlotHeldTruncated and ReasonEpisodeSlotHeldRootTruncated carry a
// series folder's own name; ReasonWalkTruncated, ReasonPruneBudgetExhausted and
// ReasonIrregularEntriesTruncated carry nothing at all, each standing for a
// whole root rather than for anything inside it; and the two subtree reasons
// and ReasonDirectoryRenamed below carry a directory's own relative path — the
// one the walk skipped, or found dot-renamed, rather than any file inside it,
// since nothing inside was ever enumerated to have a path of its own this run.
// Whichever it carries, a path is written as it is, with control and bidi
// characters and whitespace other than U+0020 spelled out through
// textsafe.EscapeControlAndBidi (#488, #664), except
// under the three lookalike reasons and their *Indexed variants below, where
// it is escaped through textsafe.EscapeLookalikePath so the claimants of a
// withheld slot read apart (#424; see dedupeFindings). A
// ReasonSeriesFolderTruncated row naming a withheld lookalike folder is
// escaped that way too (#444; see escapesAsLookalike), and so is a row under
// any other reason whose path draws like a lookalike row's path in the same
// root's report, so it cannot pass for that row (#494; see dedupeFindings).
const (
	// ReasonUnplayableExtension is a file whose extension is not one this
	// server indexes. It is recorded rather than skipped because a library that
	// is quietly smaller than the disk it came from gives the household no way
	// to discover what is missing — the same rule that governs everything else
	// in this table. One extension is exempt: a Kodi-style .nfo is a sidecar
	// the scan reads for a title's description rather than a file anyone
	// expected to play, so it is collected for that pass and never reported
	// here (#583).
	ReasonUnplayableExtension = "the file's extension is not one this server plays"

	// ReasonNotRegularFile is a symbolic link, a device node, a socket or a
	// named pipe where a file was expected. Symbolic links in particular are
	// never followed: a link out of the root would produce a stored path that is
	// not below it, and a link back into the root a cycle the walk has no
	// defence against.
	//
	// Two passes write it. The walk records it for an entry that was already one
	// of those when it was classified; the probe pass records it for a file that
	// stopped being a file between the walk and the probe, a directory included —
	// and also for one whose relative path now runs through a directory that has
	// become a link out of the library root or a non-directory, either of which
	// internal/media's os.Root refuses as it resolves and reports through the
	// same sentinel as an ordinary substitution (#96 for the link, #326 for the
	// non-directory). The second is the ordinary case on a share the household
	// can write to, and it keeps whatever row the file already had rather than
	// dropping it.
	//
	// That last case reports differently from how it reads. What the entry names
	// is the file the probe was for, never the directory that escaped, so one
	// substituted directory writes one entry per file the walk had already
	// enumerated beneath it — each naming a file nothing happened to. It arises
	// only when the substitution lands between the walk and the probe: a
	// directory already replaced when the walk reaches it is an irregular entry
	// like any other, reported once, under its own path, and not descended into.
	// Those entries compete for tierRootEscape's slots in a full report like any
	// other, so one such directory can crowd genuine findings out of a root this
	// run's walk order reaches later (see unmatchedPriority in status.go).
	//
	// The walk classifies every one of these it finds, but reports only the
	// first maxWalkedIrregular per root — past that, the entry is still
	// classified, just not individually named in the report. One aggregate
	// ReasonIrregularEntriesTruncated entry stands in for everything past that
	// cap instead, the same one-for-many bargain ReasonWalkTruncated makes for
	// everything past the walk's own bound. See that constant's own doc, and
	// doc.go's "Nothing is dropped silently", for what this caps and why
	// (#270).
	ReasonNotRegularFile = "not a regular file"

	// ReasonUnreadableFile is a file the walk or the probe could not open,
	// which on this server usually means a permission the mount does not grant.
	// The file's existing index entry is kept: a file nobody can read this
	// minute is not a file that has gone.
	ReasonUnreadableFile = "the file could not be read"

	// ReasonNotReadableByChild is a file the identity ffprobe and ffmpeg run
	// as cannot read (ADR 0033), which on this server usually means a library
	// file that is not other-readable, and otherwise an ACL or a server-side
	// check denying that identity alone (#784). A narrower ReasonUnreadableFile
	// that names the fix: the server itself can open the file, but the media
	// tools it starts cannot. The existing index entry is kept for the same
	// reason, and the rest of the root scans on (#780).
	ReasonNotReadableByChild = "the file is not readable by the account the media tools run as"

	// ReasonProbeTimedOut is a file ffprobe did not finish reading in the time
	// allowed, which is what a wedged mount looks like from here. Kept for the
	// same reason as ReasonUnreadableFile: the timeout says nothing about the
	// file's content.
	ReasonProbeTimedOut = "the file could not be read within the time allowed"

	// ReasonProbeOutputTooLarge is a file ffprobe described at more length than
	// the probe will hold. A constant rather than the error's own text, which
	// renders with a Go package prefix and would reach a client through the scan
	// report.
	ReasonProbeOutputTooLarge = "the file's media details were too large to read"

	// ReasonProbeRefusalUnexplained is a file ffprobe refused with a bare
	// non-zero exit and an empty Message, which media.ProbeError.Error()
	// itself already treats as having nothing to say beyond the exit status.
	// This is the exact shape -max_pixels and -max_alloc's own refusal
	// produces — the document ffprobe was printing is cut off before
	// -show_error's object, leaving nothing to parse — verified against real
	// ffprobe by internal/media's TestIntegrationHonestOversizedFile rather
	// than assumed, and it is indistinguishable from a crafted file hitting
	// the same ceiling on the evidence available here. Kept rather than
	// dropped, for the same reason ReasonProbeOutputTooLarge is: the file may
	// be an honestly oversized one — real 8K content — and a title the
	// household can already watch must not be deleted on a guess. Only a
	// refusal ffprobe actually explains, with a Message to give, is read as
	// the file's own fault and dropped.
	ReasonProbeRefusalUnexplained = "the file's media details could not be read for a reason ffprobe did not explain"

	// ReasonProbeMemoryCeiling is a file ffprobe ran out of memory reading
	// under the RLIMIT_AS ceiling this server puts on every probe
	// (media.ErrProbeMemoryCeiling). Kept rather than dropped: the refusal is
	// about the ceiling, not the file — media.ProbeMemoryLimit's doc records
	// the honest files that need more than a lower ceiling would grant — so a
	// title the household can already watch must not be deleted over it (#741). The
	// text says what the household can act on, not why ffprobe gave up: the
	// same refusal also covers a file carrying more streams than the probe
	// admits, which is about memory too. A build whose ffprobe runs out before
	// it can explain itself (x86_64 ffmpeg 6.1) reports the same refusal as
	// ReasonProbeRefusalUnexplained instead, which is kept as well.
	ReasonProbeMemoryCeiling = "the file needs more memory to read than this server allows"

	// ReasonWalkTruncated is not one file's own problem: this root holds more
	// than one walk will take on — more entries than it will visit, counting
	// directories and the names the walk drops in silence along with the
	// files; or more path bytes than it will hold — and whatever was past the
	// point it stopped is neither indexed nor reported this run. Nesting is
	// not one of these two: an over-deep directory is pruned on its own,
	// through ReasonSubtreeTooDeep, rather than stopping the whole walk. It is
	// not treated as removed either: a walk that never reached a file is not
	// proof the file has left the mount, so scanRoot skips its removal pass
	// entirely for a truncated root, the same protection an unreadable
	// directory already gets.
	//
	// A rescan of an unchanged root stops in much the same place, but that is
	// an observation about the mount rather than a promise this package makes:
	// the walk visits entries in whatever order the filesystem returns them and
	// re-sorts nothing, so which entries fall past the cut can move if that
	// order does. What cannot move is the consequence — nothing past the cut is
	// read as removed, whichever entries landed there, and none of it rejoins
	// the index until the root shrinks back under the bound or the bound is
	// raised. Carries no path, the same convention naming.ReasonPathNotRelative
	// uses for a finding no single file is responsible for.
	ReasonWalkTruncated = "the scan stopped early because this library holds more files than one scan will process"

	// ReasonPruneBudgetExhausted is not one file's or one subtree's own
	// problem, the same way ReasonWalkTruncated is not: this root's walk
	// pruned more subtrees or hidden directories than maxPrunedBytes will
	// individually protect, so scanRoot skipped the removal pass for the
	// rest of this root's scan entirely, rather than reconcile it against a
	// skippedSet that may be silently missing some of what the walk actually
	// pruned past that point. Unlike ReasonWalkTruncated, the walk itself
	// still ran to its own end — every file below the point the budget ran
	// out was still walked, probed and indexed normally; only removal was
	// skipped. Written once per root by scanRoot, never by the walk itself,
	// and only when ReasonWalkTruncated was not already written for the same
	// run: a truncated walk already reports the identical "nothing was
	// removed this run" consequence, and a second entry saying so again
	// would tell the household nothing the first had not. Carries no path,
	// the same convention ReasonWalkTruncated uses.
	//
	// It also stands in for the entries the walk withheld on the way here. A
	// subtree pruned past maxPrunedBytes gets no ReasonSubtreeUnreadable or
	// ReasonSubtreeTooDeep entry of its own, deliberately — a finding this
	// scan cannot also protect the rows behind would be a false promise and
	// an unbounded second copy of the same path — so this one entry is the
	// household's whole account of them, the same one-for-many bargain
	// ReasonWalkTruncated makes for everything past a cut.
	//
	// Being pathless costs it one thing worth knowing about. dedupeFindings
	// keys on the path, so this and naming.ReasonPathNotRelative — the walk's
	// own pathless reason — cannot both survive one root's report, and the
	// walk's is accumulated first; on the vanishingly rare root that produced
	// both, this is the notice that is dropped. Only the report line goes
	// missing: whether the removal pass ran is decided by
	// walkResult.prunedIncomplete, never by which entry survived the dedupe.
	ReasonPruneBudgetExhausted = "the scan pruned more of this library than it could individually protect, so nothing was removed from it this run"

	// ReasonIrregularEntriesTruncated is not one entry's own problem, the same
	// way ReasonWalkTruncated is not: this root's walk classified more
	// symbolic links, device nodes, sockets and named pipes than
	// maxWalkedIrregular will report individually, so past that count the walk
	// stopped appending a ReasonNotRegularFile finding for each further one —
	// while still classifying every one of them, and still walking the rest of
	// the root exactly as if the bound did not exist. Written once per root, by
	// the walk itself, at the same point it already logs the aggregate WARN
	// line recording how many it found in total (#270, closing the gap #231's
	// own review flagged: past the cap, an irregular entry was classified but
	// reported nowhere the household could read, with only that log line, in
	// an operator's own logs, to say so).
	//
	// It does not say which entry among however many landed past the cap was
	// the one worth a household's attention — that is exactly what a household
	// member or compromised device planting a large-enough flood of decoy
	// symbolic links could otherwise hide a genuine root-escape attempt
	// behind, the scenario #270 is about. What this reason buys back is not
	// that entry's own finding, which the cap still withholds, but the fact
	// that something was withheld at all: a household reading a full report
	// with this entry in it knows to treat every ReasonNotRegularFile finding
	// in the same root as an undercount, the same way ReasonWalkTruncated
	// already tells them the rest of a root's report is incomplete.
	//
	// Never written for a walk that truncated on maxWalkedFiles or
	// maxWalkedBytes instead: truncate's own WARN line already carries the
	// irregular count for that run, and a truncating return leaves walkRoot
	// through a different path than the one this entry is appended on — see
	// walkRoot's own use of it. Carries no path, the same convention
	// ReasonWalkTruncated and ReasonPruneBudgetExhausted use, for the same
	// reason: no single entry past the cap is more responsible for tripping it
	// than any other.
	ReasonIrregularEntriesTruncated = "this library holds more symbolic links, device nodes, sockets or named pipes than one scan will report individually"

	// ReasonSeriesFolderTruncated is a series folder with more files below it
	// than one call into internal/naming will take at once: the whole-series
	// numbering rules need every file below a folder together, which is what
	// makes that folder's own size the caller's problem rather than naming's.
	// Files past the cap are not reported individually, the same way
	// ReasonWalkTruncated's are not: this one entry stands for all of them, and
	// its path is the folder's name rather than any one file's. What it costs
	// is much less, though — those files were walked, probed and indexed before
	// the grouping ever saw them, so they keep their rows and stay playable, and
	// only their season and episode numbers are missing. A capped folder
	// withheld for a lookalike name has its path written through
	// textsafe.EscapeLookalikePath, like the rows of the files below it, so its
	// row reads apart from its twin's name, and from the twin's own truncation
	// row when both are capped (#444).
	ReasonSeriesFolderTruncated = "this series folder holds more files than one scan will number at once"

	// ReasonEpisodeSlotHeld is a file whose newly-resolved episode number
	// collided, in the index's own unique (season, episode number) slot, with
	// a stale row this scan left standing. Most often the row belongs to a file
	// this run never handed to naming.ParseSeries at all — maxSeriesFolderFiles'
	// cap, a removal pass scanRoot skipped outright (a truncated walk, or a root
	// whose pruned-byte budget ran out), or a subtree the walk skipped (see
	// writeEpisodes's own doc for each, and slotHolders for how it is told apart
	// from the next paragraph). It can also belong to a file the parser did see
	// and withheld or rejected — a naming.ReasonConfusableEpisode claimant, a
	// naming.ReasonDuplicateEpisode loser, a lost season-folder claim — whose
	// row still sits at a slot it no longer contends for, because the same
	// scan renumbered its season (#427).
	//
	// A tombstoned file's row is not a cause any more when this scan's walk
	// confirmed the file gone: writeEpisodes reaps it at the stall and the
	// blocked file takes the slot, so a file renamed while keeping its number
	// is not reported here (#375, ADR 0013). A tombstoned row the walk did not
	// confirm still is — one under a skipped subtree, or any on a root whose
	// removal pass scanRoot skipped — and stays one until a complete walk
	// confirms it or MediaFileRepo.ReapTombstoned's retention window runs out.
	//
	// It is not a duplicate of anything this scan parsed together: that case
	// is internal/naming's own per-parse check, naming.ReasonDuplicateEpisode,
	// which rejects a second file resolving to an already-claimed slot before
	// either ever reaches a write. A file that check rejected keeps its own
	// stale row for the same reason an excluded one does — isSameScanRival
	// tells a genuine rival apart by the slot's holder being a path this scan
	// actually handed to the parser and having written the same episode number
	// as the blocked file, and writeEpisodes reports that case with
	// naming.ReasonDuplicateEpisode instead, the pre-#268 answer (#268, #427).
	//
	// The holder is not always a file this scan left alone. In a renumbering
	// cascade the stale row blocks a sibling that writeEpisodes did queue and try
	// to renumber; that sibling's blocked write leaves its own old row standing,
	// and that row blocks the next sibling in turn (see
	// maxRootEpisodeSlotHeldFindings). So the text says the holder is one this
	// scan "did not or could not renumber" rather than one it never touched,
	// which is true of both kinds of holder. It speaks of renumbering, not of
	// rows or moving, because the household reads it: nothing on the read-only
	// library mount moves, only the index's episode number does (#468).
	ReasonEpisodeSlotHeld = "the file's resolved episode number is still assigned to another file, which this scan did not or could not renumber"

	// ReasonEpisodeSlotHeldTruncated is not one file's own problem, the same
	// way ReasonSeriesFolderTruncated is not: one series folder's writeEpisodes
	// call blocked more files on a held episode slot than
	// maxEpisodeSlotHeldFindings will report individually, so every individual
	// ReasonEpisodeSlotHeld finding it would otherwise have produced is
	// withdrawn and replaced by this single, folder-named finding instead
	// (#298, closing the gap security-review flagged during #268's own
	// review). A household member who dot-renames an indexed season folder and
	// drops a same-numbered replacement in its place can make writeEpisodes
	// block every surviving episode of that folder at once, up to
	// maxSeriesFolderFiles of them — cheap to reproduce, and before this fix
	// each one earned its own ReasonEpisodeSlotHeld finding, a flood large
	// enough to evict genuinely different tierOperational findings from a full
	// report through unmatchedRank.compare's own (root, anchor, path) tiebreak,
	// including the one ReasonDirectoryRenamed finding that is the only
	// report-visible trace of the dot-rename that armed it.
	//
	// Carries the folder's own name, the same convention
	// ReasonSeriesFolderTruncated uses and for the same reason: no single
	// blocked file is more responsible for tripping the count than any other,
	// and the folder is what a household reading the report would act on
	// regardless of which file happened to be counted last.
	//
	// Written only once writeEpisodes' retry loop gives up on a folder's
	// queue — see that function's own doc — and only in place of the
	// individual ReasonEpisodeSlotHeld findings the giving-up would otherwise
	// have produced; a naming.ReasonDuplicateEpisode finding from the same
	// blocked batch is unaffected: it names a same-scan collision the parser
	// itself already rejected, not this cap's own overflow, and is not
	// amplified by the dot-rename mechanism this reason exists against. See
	// maxEpisodeSlotHeldFindings' own doc for why the threshold sits where it
	// does.
	//
	// One folder's finding of this kind still counts against the per-root
	// budget reconcileSeries applies across folders, alongside every individual
	// ReasonEpisodeSlotHeld finding; see ReasonEpisodeSlotHeldRootTruncated.
	ReasonEpisodeSlotHeldTruncated = "this series folder blocked more files on another file's held episode slot than one scan will report individually"

	// ReasonEpisodeSlotHeldRootTruncated stands for every slot-held finding one
	// library root produced past maxRootEpisodeSlotHeldFindings. Since #427 a
	// renumbering cascade — a withheld or rejected incumbent's stale row blocking
	// a sibling, whose own unmoved row blocks the next — makes every file in it
	// a ReasonEpisodeSlotHeld finding, and ReasonEpisodeSlotHeldTruncated bounds
	// that per series folder only, so enough crafted folders could still fill a
	// full report's tierOperational from one root (#464). reconcileSeries keeps
	// the root's first maxRootEpisodeSlotHeldFindings slot-held entries of
	// either kind, drops the rest, and appends this one finding in their place.
	//
	// It carries the name of the first series folder whose entries were
	// dropped, which is where the report stops naming them. Not pathless, as
	// the other root-wide reasons are: scanRoot's dedupeFindings keeps the first
	// finding per path, and a pathless one here would win over
	// ReasonPruneBudgetExhausted — the skipped removal pass that most often
	// left the stale rows behind. The folder's name cannot collide with that
	// folder's own ReasonEpisodeSlotHeldTruncated, which is past the cap and
	// dropped; it can lose to the same folder's ReasonSeriesFolderTruncated,
	// which comes first, the same trade that reason's path already makes with
	// ReasonEpisodeSlotHeldTruncated, and the WARN line reconcileSeries logs
	// still records the overflow. A symlink or root-level file named as the
	// folder plus a zero-width character, though queued ahead of this finding,
	// does not take its place: dedupeFindings keys on the raw path and escapes
	// that character rather than removing it, so both keep a row (#488, which
	// closed #471's second route).
	ReasonEpisodeSlotHeldRootTruncated = "this library blocked more files on another file's held episode slot than one scan will report individually; the report stops naming them at this series folder"

	// ReasonSubtreeUnreadable is a directory below the root the walk could not
	// open or read — a permission the mount does not grant, ordinarily. Unlike
	// the root itself failing the same way, this does not abort the scan: only
	// this one subtree is skipped, and its previously-indexed rows are left
	// standing rather than read as removed — the same protection
	// ReasonUnreadableFile gives a single file, scaled to everything a
	// directory this walk could not confirm might have held, whether that is
	// everything below it or, for a handle that failed partway through
	// reading it, whatever a batch of it still left unconfirmed. The rest of
	// the root is walked and reconciled normally in the same scan.
	ReasonSubtreeUnreadable = "this part of the library could not be read and was left as it was"

	// ReasonSubtreeTooDeep is a directory below the root the walk refused to
	// descend into because doing so would nest deeper than one scan will hold
	// open at once. Handled the same way ReasonSubtreeUnreadable is: this one
	// subtree is skipped, its rows are left standing, and the rest of the root
	// is walked and reconciled normally. Reaching this reason costs whoever can
	// already write to the share only a handful of nested directories — a
	// signal that something about that one pocket of the tree is unusual, not
	// that the library itself has outgrown this server the way the whole-root
	// bounds mean when they trip.
	ReasonSubtreeTooDeep = "this part of the library nests too deep and was left as it was"

	// ReasonDirectoryRenamed is a directory the index has rows under that the
	// walk found no live evidence of, but for which it also saw a
	// dot-prefixed sibling with that exact name in that exact place — the
	// positive evidence that turns what would otherwise look like a deletion
	// into a protected rename. Handled the way ReasonSubtreeUnreadable and
	// ReasonSubtreeTooDeep are: this one directory's rows are left standing
	// and the rest of the root is reconciled normally, but for the opposite
	// reason — those two mark a directory the walk could not finish looking
	// at, this one marks a directory the walk has positive reason to believe
	// is still there under a different name. Without this reason a protected
	// directory would leave no trace anywhere a household can see: the
	// dot-rename itself is pruned in silence, the same as any hidden entry,
	// and Status.Counts would say nothing happened — an operator has the
	// scan's own aggregate WARN log line, but a household reading the API
	// has only this. Never written for a truncated walk, nor for one whose
	// prune-byte budget ran out (walkResult.prunedIncomplete) — the two
	// cases scanRoot skips this whole mechanism for: the removal pass is
	// skipped too, either way, so the rows this reason would protect are
	// already safe without it.
	//
	// The text hedges with "appears to have been renamed" rather than
	// asserting it, because the evidence behind it — a dot-prefixed sibling
	// with the exact missing name in the exact missing place — cannot tell
	// an actual rename from a share that has always coincidentally carried a
	// dot-named directory sharing a genuinely-deleted sibling's name. That
	// gap is confirmed permanent, not a promise this reason will one day
	// resolve on its own (#242; doc.go's "Known and accepted limits").
	ReasonDirectoryRenamed = "this part of the library appears to have been renamed to a hidden name and was left as it was"

	// ReasonConfusableEpisodeIndexed is naming.ReasonConfusableEpisode for a
	// claimant of the withheld slot that already backs an episode in the index —
	// a file the library plays today, which the withholding leaves in place
	// (#419). Ordinarily that is exactly one claimant; after a renumbering both
	// can be, see incumbentReason. Nothing in the claimants' paths says which
	// one plays — they draw alike, or differ only by an extension or padding
	// the app never shows or punctuation it shows under the same title, or the
	// winner's title is spliced from scripts not normally used together and
	// nothing in it marks the file as the one the index holds (#534) — so
	// without this a household deleting "the duplicate" by hand could delete
	// the real file and hand the slot to its twin on the next scan (#424).
	// Chosen by incumbentReason; the text names no path, by this table's own
	// rule, and is naming.ReasonConfusableEpisode word for word plus its own
	// closing clause, so it must follow any rewording of that reason (#430).
	ReasonConfusableEpisodeIndexed = "more than one file in this season claims this episode number, and at least two of their names look the same or differ only by extension, leading zeros or punctuation around the title, or one of their titles mixes writing systems not normally used together; this file is one the library currently plays"

	// ReasonConfusableSeasonFolderIndexed is naming.ReasonConfusableSeasonFolder
	// for a file below a withheld season folder that already backs an episode in
	// the index. The reason is reported per file, not per folder, so every
	// indexed file below the folder the library plays from carries it, including
	// below a titled winner withheld only because its title is spliced from
	// scripts not normally used together (#534); see
	// ReasonConfusableEpisodeIndexed. The text is
	// naming.ReasonConfusableSeasonFolder word for word plus the same closing
	// clause, so it must follow any rewording of that reason (#430).
	ReasonConfusableSeasonFolderIndexed = "more than one folder in this series claims this season number, and at least two of their names look the same or one of their titles mixes writing systems not normally used together; this file is one the library currently plays"

	// ReasonConfusableSeriesFolderIndexed is naming.ReasonConfusableSeriesFolder
	// for a file below a withheld series folder that already backs an episode in
	// the index — typically every file of the spelling an earlier scan indexed
	// before its lookalike appeared, or of both spellings in a library a build
	// older than #414 had already split into two series. See
	// ReasonConfusableEpisodeIndexed.
	ReasonConfusableSeriesFolderIndexed = "this series folder's name looks the same as another series folder's in this library; this file is one the library currently plays"

	// ReasonConfusableShowIndexed is naming.ReasonConfusableShow for a file of a
	// withheld show that already backs an episode in the index (#601). See
	// ReasonConfusableEpisodeIndexed. The text is the base reason word for
	// word plus the same closing clause, so it must follow any rewording of it.
	ReasonConfusableShowIndexed = "this file's embedded show name looks the same as another show's in this library; this file is one the library currently plays"
)

// isSlotHeld reports whether reason is one of the findings the slot-held caps
// count: an individual ReasonEpisodeSlotHeld, or the
// ReasonEpisodeSlotHeldTruncated a folder's cap folded those into. Both the
// per-folder cap in writeEpisodes (#298) and the per-root cap in
// reconcileSeries (#464) ask this one predicate, so a new reason for a file
// blocked on a held slot belongs here and cannot slip past either cap.
//
// ReasonEpisodeSlotHeldRootTruncated is deliberately absent: it is the per-root
// cap's own overflow marker, appended after that cap has done its counting, so
// counting it would make the cap count itself.
func isSlotHeld(reason string) bool {
	return reason == ReasonEpisodeSlotHeld || reason == ReasonEpisodeSlotHeldTruncated
}

// maxReasonRunes bounds a reason built from ffprobe's own diagnostic.
//
// Every other reason in this package and in internal/naming is a constant, so
// this bound applies to exactly one source: the message inside a
// *media.ProbeError, which ffprobe composed from a file this household did not
// necessarily write. It is stored in the index and served in a scan report, and
// two hundred runes is far more than any real ffprobe message and far less than
// a filename crafted to bloat the report.
const maxReasonRunes = 200

// truncateReason bounds a reason to maxReasonRunes, cutting on a rune boundary
// so that a multi-byte character is never split into invalid UTF-8 on its way
// into a STRICT TEXT column. truncateRunes makes the cut.
func truncateReason(reason string) string {
	return truncateRunes(reason, maxReasonRunes)
}

// truncateRunes returns the first limit runes of s, or s itself when it holds
// no more than that. It counts in runes, each byte of invalid UTF-8 counting
// as one the way utf8.RuneCountInString and a range over a string both count
// it, it cuts only on a rune boundary so a multi-byte character is kept whole
// or dropped whole, and it appends no marker saying the value was cut.
func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}

	runes := 0
	for offset := range s {
		if runes == limit {
			return s[:offset]
		}
		runes++
	}
	return s
}
