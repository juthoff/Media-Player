package scanner

import (
	"cmp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// Request is what a caller asks a scan to cover.
//
// Every field is optional, and the zero value is the ordinary request: every
// configured root, incrementally, removing nothing it is not sure about.
type Request struct {
	// LibraryIDs restricts the scan to these roots. Empty scans every
	// configured root. An identifier the index does not hold refuses the whole
	// request rather than scanning the rest.
	LibraryIDs []string
	// Full re-probes every file rather than skipping those whose size and
	// modification time are unchanged. It changes nothing else: no extra
	// removals, no re-minted identifiers, and the same walk. In particular it
	// does not get past the empty-root refusal; AllowEmptyRoot is that, and
	// only that.
	Full bool
	// AllowEmptyRoot lets a root the index holds files for be reconciled even
	// though the walk found nothing at all under it.
	//
	// It is the only way past errRootEmptied, and what it permits is tombstoning
	// every row under that root, which takes every title that played from one out
	// of the listings and, once those rows are reaped, deletes it for good.
	// Identifiers are minted rather than derived from a path, so nothing a scan
	// writes after the reap rejoins the progress rows that pointed at the old ones.
	// A caller that wants a thorough scan wants Full; this is a caller that has
	// stood in front of the mount and confirmed it is empty.
	//
	// It requires LibraryIDs, and Start refuses it without them: empty
	// LibraryIDs means every configured root, so the unscoped form is the one
	// request that can empty the whole index at once.
	AllowEmptyRoot bool
}

// scanMode is what a Request still means once the roots it named have been
// resolved — the only part of it a run in flight has any use for.
//
// It is a struct rather than two bool parameters because run, scanAll and
// scanRoot all pass it through, and scanRoot(ctx, lib, true, false) at the end
// of that chain says nothing about which flag is which. The two are separate
// flags at all because they were one until #65: full then meant both "re-probe
// what looks unchanged", which is expensive, safe and repeatable, and
// "reconcile a root that walked to nothing", which deletes every row under it
// and cannot be undone. An operator asking for the first got the second.
type scanMode struct {
	// full re-probes files whose size and modification time are unchanged.
	full bool
	// allowEmptyRoot permits the removal pass to run for a root that walked to
	// nothing. See Request.AllowEmptyRoot for what that costs.
	allowEmptyRoot bool
	// everyRoot records that the roots this run was given are every root this
	// boot was configured with, so a pass that reconciled all of them may make a
	// statement about the whole library rather than about one root. Rows the
	// index still holds for a root no longer configured do not count against
	// it; see Options.Roots.
	//
	// It is the thumbnail sweep's precondition, and it rides here rather than on
	// Request for the reason the type exists at all: a Request never reaches a
	// run, only what it still means once its roots have been resolved.
	everyRoot bool
}

// State is what the scanner is doing, or how its last run ended.
//
// The values are the contract's ScanState verbatim, so that the handler mapping
// this onto the wire is a conversion rather than a translation table.
type State string

const (
	// StateIdle means no scan is running and none has run since the server
	// started. Scan state is deliberately not persisted, so a restart returns
	// here — which is exactly what the contract specifies this value to mean.
	StateIdle State = "idle"
	// StateRunning means a scan is in flight. The counters climb as it works
	// and there is no report yet.
	StateRunning State = "running"
	// StateCompleted means the most recent run finished. Files that could not
	// be classified do not make a run fail; they are counted and listed in the
	// report instead.
	StateCompleted State = "completed"
	// StateFailed means the most recent run did not complete cleanly — an
	// unreachable root, an ffprobe that is not there, or a shutdown. Error says
	// which, and whatever the run indexed is still in the index.
	//
	// It does not mean the run terminated at the first problem. A root that
	// cannot be reached does not stop the roots after it, so a failed run may
	// have reconciled some roots and not others, and its report describes the
	// ones it did.
	StateFailed State = "failed"
)

// Counts are a run's totals across every root it covered.
//
// They are separate from Status rather than inlined into it because the
// contract omits all five while no run has happened: absent means "no run to
// count", which is not the same as zero.
type Counts struct {
	// FilesSeen is how many files with an indexed extension the walk found,
	// including those skipped as unchanged.
	FilesSeen int
	// FilesAdded is how many files were indexed for the first time.
	FilesAdded int
	// FilesUpdated is how many existing entries were re-probed because the file
	// had changed, or because the run was asked for a full one.
	FilesUpdated int
	// FilesRemoved is how many entries this run newly tombstoned because the
	// walk stopped finding their file — marked as no longer found, which takes
	// their title out of every listing, rather than deleted (#98).
	//
	// Newly is the whole of it: an entry an earlier scan already tombstoned and
	// this one still cannot find is deliberately not counted again. Counting it
	// would re-inflate this figure on every scan of a mount that is simply
	// still offline, for a file whose state has not moved since the scan
	// before. See removeVanished, which is the only pass that adds to this.
	//
	// A file ffprobe read and refused is counted here too, because its entry is
	// tombstoned the same way. The contract words this field as disappearance
	// alone; the wider reading is deliberate, since the alternative is an entry
	// that has silently gone from the index without appearing in any count.
	FilesRemoved int
	// Unmatched is how many files could not be classified, across every root the
	// run covered and however many of them the report can carry.
	//
	// It is folded in from each root's own findings rather than counted off
	// Report.Unmatched, so it stays the true total once that list starts capping.
	// That is what makes it the figure a client polls — and the one a truncated
	// report points at.
	Unmatched int
}

// Status is the state of the current scan, or of the most recent one if none is
// running.
//
// The pointer fields are the contract's optional ones, and nil means the field
// is omitted rather than sent as a zero. Every slice reachable from here is a
// copy: a caller holding a Status cannot see a run in flight mutate underneath
// it, and cannot mutate what the scanner will hand to the next caller.
type Status struct {
	// State is what the scanner is doing, or how its last run ended.
	State State
	// StartedAt is when this run began. Nil if no scan has run.
	StartedAt *time.Time
	// FinishedAt is when this run ended. Nil while it is still running.
	FinishedAt *time.Time
	// CurrentLibraryID is the root being walked right now. Nil unless a scan is
	// running, and briefly nil at the very start of one.
	CurrentLibraryID *string
	// Counts are the run's totals so far. Nil while no run has happened.
	Counts *Counts
	// Report is the finished run's detail. Nil while a scan is in flight, and
	// nil for a run refused before it walked anything — a deployment with no
	// ffprobe. A run that was interrupted or whose roots all failed reports an
	// empty Report rather than none, because it did begin.
	Report *Report
	// Error says why the run failed, and is empty otherwise. It names a library
	// rather than its mount point: no message this package produces carries an
	// absolute filesystem path or a database identifier.
	//
	// Several roots can fail in one run, in which case their reasons are joined
	// with "; ". A client rendering this as one sentence will get two.
	Error string
}

// Report is what a finished scan did.
//
// Its unmatched list is not a simple accumulation: Unmatched and ranks are
// one list kept in two slices, index-aligned and both sorted by
// unmatchedRank, mutated only together and only through addUnmatched. That
// invariant holds only while a run's own goroutine is still building the
// report — see addUnmatched's own concurrency note — and clone does not
// carry it into the snapshot it returns, since nothing past that point ever
// extends the list again.
type Report struct {
	// Libraries are the per-root counts, one entry per root the scan covered,
	// ordered by library name. The order does not depend on how the request was
	// written, so two scans of one library report alike.
	Libraries []LibrarySummary
	// Unmatched is what the run could not classify: one entry per path per
	// root, each with its reason, ordered by unmatchedPriority's tier first,
	// then by the order the roots were walked, then by path within a root, so
	// that two scans of an unchanged library produce the same report. The one
	// exception is a lookalike group's core: each claimant's first row sorts
	// beside the group's first row (see unmatchedRank's anchor). It
	// holds the highest-priority maxReportUnmatched of them rather than a
	// simple prefix, and Truncated says whether anything was left out. Add to
	// it with addUnmatched rather than appending directly, or both the cap
	// and the ordering do nothing.
	//
	// Each entry's Path is also bounded, at maxUnmatchedPathRunes, by
	// addUnmatched itself — the one field of library.UnmatchedFile every other
	// bound in this package leaves alone (see maxUnmatchedPathRunes's own
	// doc). What unmatched_file.path actually holds, and what ordering and
	// eviction are decided against, can still run longer; only the copy a
	// report hands to a client is cut short.
	Unmatched []library.UnmatchedFile
	// ranks holds unmatchedRank(reason, root sequence, anchor) for each entry in
	// Unmatched, at the same index, so addUnmatched can compare a new
	// candidate against what Unmatched already holds without recomputing a
	// reason's priority or losing track of which root an already-kept entry
	// arrived from. Bookkeeping for the run that built the report, not for a
	// caller: clone leaves it out of the copy it returns, since nothing reads
	// a report's ranks once addUnmatched will never be called on it again.
	ranks []unmatchedRank
	// floor is the best rank of any row this report has dropped or evicted,
	// meaningful only once floored is set. admit turns away whatever ranks
	// behind it, because a whole-unit eviction can leave slots free that a
	// lower-ranked row must not take: Unmatched stays the best rows offered,
	// never junk kept while something ahead of it was counted as dropped.
	// Bookkeeping like ranks, and left out of clone's copy for the same reason.
	floor   unmatchedRank
	floored bool
	// Truncated is whether Unmatched stopped short of the true total because it
	// hit maxReportUnmatched.
	//
	// It records that entries were left out, not merely that the list is full: a
	// run with exactly maxReportUnmatched unplaceable files reports every one of
	// them and leaves this false, because a flag on a complete list would tell a
	// household to distrust it. Counts.Unmatched, unaffected by the cap, is where
	// the true total lives.
	Truncated bool
	// droppedByTier counts, indexed by tier (tierRootEscape through
	// tierOrdinary, see tierCount), how many offered files of that tier did not
	// make it into Unmatched: dropped on arrival because a full report already
	// held nothing that ranks below it, or evicted later by a higher-priority
	// arrival of any tier. Truncated alone says a full report exists; this says
	// which tier paid for it, so a same-tier flood — #262, where three reasons
	// once shared a tier — cannot hide behind the single bool.
	//
	// Nothing serves it. The contract's ScanReport carries libraries, unmatched
	// and truncated and nothing else, so api's scanReport leaves this behind and
	// no client ever sees a tier breakdown; its one reader is the warning run
	// logs when a report comes back truncated. A household is told that entries
	// were dropped, an operator reading the logs is told which kind — putting it
	// on the wire would mean changing the contract first.
	droppedByTier [tierCount]int
}

// maxReportUnmatched bounds how many unmatched files a report carries.
//
// A pathological root — an Extras tree full of files this server does not
// play — can produce thousands of entries where a normal library produces
// none, and this is the list an endpoint clients are told to poll
// repeatedly. A macOS client's own .DS_Store and ._ resource forks are never
// counted here at all; see isHidden. Counts.Unmatched stays the true, uncapped
// total; this only bounds what the report's own list holds, and so what
// clone below copies on every poll.
//
// The same number is declared in contracts/openapi.yaml as ScanReport.unmatched's
// maxItems — documentation only, the way every maxItems in this contract is: the
// generated server validates no response body, so nothing but this constant
// actually enforces the cap (see server/internal/api/scan.go's own comment on
// maxScanLibraries for the same gap on a request). Change it in both or the
// contract drifts from what the server actually does, silently.
const maxReportUnmatched = 500

// maxUnmatchedPathRunes bounds a report entry's Path, applied by
// unmatchedUnits as addUnmatched copies a candidate in — the one field
// maxReportUnmatched's own doc leaves unguarded. Every Reason this package writes is either a constant or
// already bounded before it reaches a finding (see maxReasonRunes in
// reasons.go), but a Path comes straight off a mount whoever can write to the
// share controls, and nothing upstream says how long one component — or a
// chain of up to maxWalkDepth of them — may run. Left alone, a crafted share
// of deeply-nested directories or maximal-length names can still inflate a
// single getScanStatus response by an order of magnitude over an ordinary
// one, even at the 500-entry cap (#224, flagged during review of #27).
//
// One thousand and twenty-four runes is generous next to maxReasonRunes'
// two hundred — a household's real paths run to a title, a season and a
// filename, comfortably under it — while still bounding the worst case to a
// small multiple of maxReportUnmatched's own 500, rather than to whatever the
// mount was willing to spell.
//
// The bound counts the Path as stored, which is the escaped form
// naming.EscapeLookalikePath or naming.EscapeControlAndBidi writes, up to ten
// runes for each rune it spells out and six for each invalid byte, so an
// escaped path reaches the cut sooner than the name on disk would. The cut
// ignores escape boundaries and leaves no marker, so a cut Path can end inside
// an escape, and two distinct paths sharing their first 1024 escaped runes
// can arrive as one value — for lookalike claimants, with the very escape that
// told them apart gone. Nothing in the entry then separates them but the
// Reason, and only for claimants: its Indexed variant still marks the one the
// library plays, if any (#424). An ordinary row has no such tell (#495).
//
// It is deliberately not enforced any earlier than addUnmatched. The
// (library_id, path) index unmatched_file relies on, and the ranking
// addUnmatched itself does, both depend on dedupeFindings' guarantee that no
// two findings from one root share a path; truncating before that guarantee
// is spent could fold two crafted paths sharing a long-enough prefix into one
// string and either collide the unique index or let one silently stand in for
// the other's rank. Bounding only the copy that leaves addUnmatched for
// Report.Unmatched keeps what is stored, deduplicated and ranked exactly as
// long as the mount actually made it.
//
// The same number is declared in contracts/openapi.yaml as UnmatchedFile.path's
// maxLength, which counts code points, the unit this counts in. Like
// maxReportUnmatched's maxItems it is documentation only, so change it in both.
const maxUnmatchedPathRunes = 1024

// truncateUnmatchedPath bounds path to maxUnmatchedPathRunes, cutting on a
// rune boundary so that a multi-byte character is never split into invalid
// UTF-8 on its way into a client's JSON — the same rule truncateReason
// applies to Reason, and for the same reason: a filename off a shared drive
// is attacker-influenced, and cutting mid-rune would hand a caller a string
// even Go's own encoding/json cannot round-trip cleanly. A rune boundary is
// the only boundary it respects: it knows nothing of the \u{HEX} and \x{HEX}
// escapes the path already carries, so it can stop partway through one, and
// it appends no marker saying the value was cut.
func truncateUnmatchedPath(path string) string {
	if utf8.RuneCountInString(path) <= maxUnmatchedPathRunes {
		return path
	}

	runes := 0
	for offset := range path {
		if runes == maxUnmatchedPathRunes {
			return path[:offset]
		}
		runes++
	}
	return path
}

// unmatchedRank is where one candidate belongs among a report's kept
// entries: lower sorts first, and survives a full report over higher.
//
// priority groups reasons by operator interest (see unmatchedPriority);
// root breaks ties between reasons of equal interest by the order roots were
// walked, matching Libraries' own order; anchor and then path break ties
// within one root the same way dedupeFindings already orders a root's own
// findings, anchor only differing from path on the rows of a lookalike core
// after its head. Comparing on all four, in this order, is what makes a full
// report's survivors — and their order — the same across two scans of an
// unchanged set of roots.
type unmatchedRank struct {
	// priority is the tier unmatchedPriority put the reason in — one of
	// tierRootEscape, tierProbeCeiling, tierOperational, tierLookalike or
	// tierOrdinary. Lower survives a full report over higher.
	priority int
	// root is which root in this run's walk order offered the entry — not a
	// library identifier. A root that fails is never numbered (see
	// currentRoot), so this means nothing compared across two different runs.
	root int
	// anchor is the path the entry sorts at: its own path, except on a row of a
	// lookalike group's core, which sorts at the group's best path so the whole
	// core stays one contiguous block that is kept or evicted together (#458).
	anchor string
	// path is the entry's own relative path, unique within a root because
	// dedupeFindings keeps at most one finding per path per root.
	path string
}

// Priority tiers for unmatchedPriority, ordered so a lower value survives a
// full report over a higher one. Each variant below says what falls in it;
// unmatchedPriority is the one place a reason is mapped onto one, and where
// the reasoning behind the split lives.
const (
	// tierRootEscape is ReasonNotRegularFile and naming.ReasonPathNotRelative:
	// the two root-escape-shaped signals this package and internal/naming
	// between them produce, given a tier of their own — ReasonNotRegularFile by
	// #262, naming.ReasonPathNotRelative by #263 — so that nothing but another
	// root-escape signal can crowd either out of a full report.
	tierRootEscape = iota
	// tierProbeCeiling is ReasonProbeOutputTooLarge,
	// ReasonProbeRefusalUnexplained and ReasonProbeMemoryCeiling (#741) —
	// indistinguishable from a file crafted to hit ffprobe's own ceilings, and
	// so cheap for whoever can write to the share to produce in bulk that #262
	// keeps them below tierRootEscape rather than level with it.
	tierProbeCeiling
	// tierOperational is trouble with the mount or the walk rather than with a
	// file's contents: an unreadable file or subtree, one too deep to descend
	// into, a probe that timed out, a walk or series-folder truncation, a root
	// that classified more irregular entries than it will report individually,
	// a directory found dot-renamed, a file whose newly-resolved episode slot
	// is still held by a stale row this scan left standing, or the per-folder
	// and per-root aggregates that stand in for more of those than one scan
	// reports individually.
	tierOperational
	// tierLookalike is the six lookalike reasons — naming's
	// ReasonConfusableEpisode, ReasonConfusableSeasonFolder and
	// ReasonConfusableSeriesFolder, and the Indexed variant of each this
	// package declares: names claiming one slot, season or series, at least
	// two of which draw alike, so every claimant is withheld. Ranked above
	// tierOrdinary so a flood of unparseable files cannot push the explanation
	// out of a full report (#425), and below tierOperational because a
	// lookalike folder yields one row per file beneath it, uncapped by design.
	tierLookalike
	// tierOrdinary is everything else, reached by fallthrough rather than by a
	// list: the files a household's own naming produced that simply did not
	// parse, and any reason unmatchedPriority has never heard of.
	tierOrdinary
	// tierCount is not a tier. It is the sentinel that sizes
	// Report.droppedByTier, so a tier added above is counted there too, which
	// is why it has to stay last. A new tier must be declared before it, and
	// doing so renumbers every tier below the insertion point — including the
	// literals in status_internal_test.go's unmatchedPriorityCases table, which
	// asserts unmatchedPriority's return by number rather than by name. A new
	// tier also needs its key in tierLogKeys, which TestTierLogKeys enforces,
	// and a field in status_test.go's droppedByTierLog, which
	// TestDropLogKeysMatchTierLogKeys enforces.
	tierCount
)

// tierLogKeys names each tier in the WARN a run logs when its report came back
// truncated, indexed the way Report.droppedByTier is. That log is the only
// place the per-tier breakdown surfaces — the contract carries none of it — so
// a tier left out here would compile to an empty key, which TestTierLogKeys
// refuses.
var tierLogKeys = [tierCount]string{
	tierRootEscape:   "rootEscape",
	tierProbeCeiling: "probeCeiling",
	tierOperational:  "operational",
	tierLookalike:    "lookalike",
	tierOrdinary:     "ordinary",
}

// droppedByTierAttrs returns r.droppedByTier as slog key/value pairs, one per
// tier in tier order, keyed by tierLogKeys.
func (r *Report) droppedByTierAttrs() []any {
	attrs := make([]any, 0, 2*tierCount)
	for tier, key := range tierLogKeys {
		attrs = append(attrs, key, r.droppedByTier[tier])
	}
	return attrs
}

// compare orders a against b in unmatchedRank's own sort order — the cmp
// convention: negative when a ranks ahead of b, positive when b ranks ahead
// of a, zero for equal rank. Used both to keep Report.ranks sorted and, via
// less, to decide whether a candidate outranks the worst entry a full report
// already keeps.
func (a unmatchedRank) compare(b unmatchedRank) int {
	if a.priority != b.priority {
		return cmp.Compare(a.priority, b.priority)
	}
	if a.root != b.root {
		return cmp.Compare(a.root, b.root)
	}
	if a.anchor != b.anchor {
		return cmp.Compare(a.anchor, b.anchor)
	}
	return cmp.Compare(a.path, b.path)
}

// sameAnchor reports whether a and b sort at one anchor of one tier and root:
// rows of the same lookalike core, when either carries a borrowed anchor.
func (a unmatchedRank) sameAnchor(b unmatchedRank) bool {
	return a.priority == b.priority && a.root == b.root && a.anchor == b.anchor
}

// less reports whether a ranks ahead of b: whether a would be kept over b if
// only one of the two could survive a full report.
func (a unmatchedRank) less(b unmatchedRank) bool {
	return a.compare(b) < 0
}

// unmatchedPriority ranks an unmatched reason by operator interest: a report
// that must drop entries to stay within maxReportUnmatched drops the lowest
// priority first.
//
// tierRootEscape holds two reasons, and only these: ReasonNotRegularFile,
// the walk's and the probe's own sign of a symlink or other non-regular
// entry attempting to stand in for a file, and naming.ReasonPathNotRelative,
// internal/naming's sign of a path that is empty, absolute, or climbs out of
// the library root — a second root-escape-shaped signal, this one not known
// to be reachable from an ordinary share write today (naming.go's own path
// cleaning and the walk's root confinement both stand in front of it, and it
// carries no single file's path — see naming/reasons.go), but classified
// here rather than left to fall through, since a latent root-escape signal is
// still a root-escape signal (#263, a follow-up to #222). Together they are
// the only reasons allowed to compete solely against their own kind for a
// slot. ReasonNotRegularFile alone used to share a tier with the two reasons
// below it — #222 called that shared tier tierCrafted — until #262 found
// that ties within one tier still fall back to (root, path), the same
// ordering #222 removed *between* tiers: a flood of
// ReasonProbeOutputTooLarge or ReasonProbeRefusalUnexplained in an
// alphabetically-early root could evict a genuine ReasonNotRegularFile entry
// from a later one. Giving it a tier of its own closes that, since the two
// tiers can no longer be compared as equals — unmatchedRank.compare still
// decides by tier first, unchanged.
//
// tierProbeCeiling is ReasonProbeOutputTooLarge,
// ReasonProbeRefusalUnexplained and ReasonProbeMemoryCeiling (#741). The
// first two are documented, where they are declared, as indistinguishable
// from a crafted file built to hit ffprobe's own ceilings; the third is a
// refusal by this server's own memory ceiling, which a crafted file can
// provoke just as cheaply — through attachments, or more streams than the
// probe admits. All three are cheaply reproducible by whoever can write to
// the share, which is exactly why #262 keeps them below tierRootEscape
// rather than merged back into it: within this tier they still only compete
// against each other, the same way ordinary junk always has. One caveat this tier
// carries: the three reasons above are constants, but the reason an
// explained *media.ProbeError records is built from ffprobe's own message
// text (truncateReason(probeErr.Error()) in probe.go), and that row is ranked
// by its string like any other. So this tier stays closed to it only while
// media.ProbeError.Error() prefixes that text distinctly enough that it can
// never equal one of the constants — true today, not enforced by anything in
// this package.
//
// tierOperational is ordinary operational trouble — a permission the mount
// would not grant, a wedged mount, a subtree or whole root too large or too
// deep to finish — worth an operator's attention over bulk junk but not
// shaped by whoever can write to the share. ReasonDirectoryRenamed sits here
// rather than in tierRootEscape or tierProbeCeiling even though a household
// can trigger it too: it marks a directory this server itself protected by
// treating a dot-rename as evidence rather than deletion, so it is a record
// of the scanner's own defensive behavior, not of content shaped to defeat
// a check. ReasonEpisodeSlotHeld belongs here for the same kind of reason:
// writeEpisodes defaults to it for a slot held by a file this scan's own
// protections excluded from the queue — or, rarer, one it cannot attribute
// at all, the safer of slotHolders' two answers to be wrong in — and only
// steps aside for a same-scan rival that wrote the same number (see
// isSameScanRival), which keeps naming.ReasonDuplicateEpisode, the pre-#268
// answer, and falls to tierOrdinary below like naming's other ordinary
// reasons. Since #427 a household can reach it too, through a lookalike,
// duplicate or season-folder-losing incumbent whose stale row a renumber left
// in a sibling's slot — and every sibling below it whose own move that row
// then blocks. That path is bounded per series folder by the
// maxEpisodeSlotHeldFindings fold and, since #464, per root as well:
// reconcileSeries keeps at most maxRootEpisodeSlotHeldFindings slot-held
// entries of either kind per root, however many folders hold them, so this
// reason can no longer fill the tier from one root on its own. Other
// per-file reasons in this tier — ReasonUnreadableFile, ReasonProbeTimedOut,
// ReasonSubtreeUnreadable — are still uncapped within a root, at a far higher
// cost to produce than the probe-ceiling flood #291 already accepts.
// ReasonEpisodeSlotHeldRootTruncated, the stand-in for what that per-root cap
// drops, ranks here for the same reason as the per-folder aggregate below.
// ReasonEpisodeSlotHeldTruncated sits beside it for a related but distinct
// reason again (#298): it is the aggregate stand-in for individual
// ReasonEpisodeSlotHeld findings writeEpisodes could not afford to keep
// making past maxEpisodeSlotHeldFindings, so ranking it anywhere but here
// would let one series folder's dot-rename-armed flood buy its aggregate
// entry a second, different tier's slot rather than merely spending more of
// the one its individual findings already compete in — the same reasoning
// ReasonIrregularEntriesTruncated's own paragraph below gives for staying
// beside ReasonWalkTruncated rather than joining ReasonNotRegularFile at
// tierRootEscape. ReasonPruneBudgetExhausted
// belongs here for the same kind of reason again: it marks a scan that
// skipped its own removal pass rather than trust a skippedSet it knows may be
// silently incomplete, the same defensive trade ReasonWalkTruncated already
// gets this tier for. ReasonIrregularEntriesTruncated belongs here for a
// related but distinct reason (#270): unlike the reasons above, it is not
// itself a record of the scanner declining to trust something — it is the
// aggregate stand-in for individual ReasonNotRegularFile findings the walk
// could not afford to keep making, which already compete for tierRootEscape's
// own slots above. Ranking the aggregate entry alongside them would let one
// root's flood buy two slots in a full report for the price it already pays
// for one; tierOperational is where every other "something was cut off here"
// signal already sits, and this is exactly that shape, so it sits there too.
// So what reaches this tier is, the same as ReasonDirectoryRenamed, a record
// of the scanner's own defensive behavior rather than of content shaped to
// defeat a check. Being declared in this package rather than in
// internal/naming, naming it explicitly here costs nothing the fallthrough
// principle below is protecting.
//
// tierProbeCeiling still strictly outranks tierOperational, which #291
// examined and deliberately left as is rather than reserving a per-tier quota
// of the 500 slots: a flood of tierProbeCeiling reasons can still evict every
// tierOperational entry from a capped report, the same shape of risk #262
// closed one tier up for tierRootEscape. Two things keep this an accepted
// tradeoff rather than the same gap re-opened one tier down. First,
// Report.droppedByTier and the run-completion WARN log #262 also added (see
// scanner.go's run) now surface that this happened even when the report
// itself cannot show it — a visibility gap, not a silent one, which is not
// true of what #262 fixed. Second, a reserved quota's own failure mode is
// worse here than it would have been at tier 0: tierRootEscape holds exactly
// two reasons and #262's own rationale for not reserving a quota within it
// was that none was needed once ReasonNotRegularFile had a tier to itself —
// but tierProbeCeiling and tierOperational are both populated by several
// reasons apiece, so a quota would have to be split further, by reason or by
// root, to mean anything, adding real complexity to a security-relevant
// ranking function for a gap already visible through droppedByTier. Revisit
// if droppedByTier's WARN log turns out not to be enough in practice.
//
// tierLookalike holds the three lookalike reasons internal/naming records —
// ReasonConfusableEpisode, ReasonConfusableSeasonFolder and
// ReasonConfusableSeriesFolder — and this package's Indexed variant of each.
// Every one marks a file withheld because names claiming its slot, season or
// series draw alike, its own among them or not (#475), which is the only
// thing that explains to a household why a title stopped changing — a
// withheld series folder can freeze an indexed series outright (#443). Left
// in tierOrdinary, as they were until #425, whoever drops more than
// maxReportUnmatched unparseable files beside a lookalike group pushes its
// rows out of the report, leaving only a count in droppedByTier. The Indexed
// variants move with their base reasons: they say which claimant the library
// plays, which tells the rows apart without making any worth more than the
// others. Within the tier a group is no longer ordered by path alone, though:
// addUnmatched keeps each claimant's first row together with its rivals' as
// one block, admitted or evicted whole, because a row naming a lookalike with
// its partner cut away at the cap has nothing to be compared against (#458).
//
// The tier sits below tierOperational rather than in it, because lookalike
// rows arrive in bulk without anyone trying: a series folder a Mac wrote
// decomposed over SMB yields one row per file beneath it, up to
// maxSeriesFolderFiles, and ranked level with tierOperational that flood
// would evict the single ReasonDirectoryRenamed trace on (root, path) — the
// shape #298 closed for ReasonEpisodeSlotHeld. It is not capped the way #298
// capped that reason either, because an aggregate stand-in would withdraw the
// per-file Indexed rows that tell a household which file to delete (#424).
// What remains is the same risk #291 accepts one tier up, twice over: one
// group's flood can still crowd another group out within this tier — whole,
// never down to one claimant — and a
// flood of files built to hit ffprobe's ceilings, ranked in tierProbeCeiling,
// can still evict every lookalike row at no more cost than the ordinary junk
// this tier now outranks. droppedByTier's WARN log surfaces either when it
// happens.
//
// Everything else, including ReasonUnplayableExtension and every other
// reason internal/naming records, falls to tierOrdinary by not matching any
// case above rather than by an explicit list: those are the files a
// household's own naming produced that simply did not parse, which is what
// "ordinary junk" means for the purpose of this cap, and it is also the
// correct tier for a reason this function has never heard of.
//
// That fallthrough is deliberate for naming's ordinary reasons, but it is
// exactly how a future security-relevant one would go unnoticed too (#263,
// a follow-up to #222, is what ReasonPathNotRelative above closed). So
// status_internal_test.go's TestUnmatchedPriorityNamesEveryReason does not
// stop at this package's own Reason* constants: it also requires every
// constant internal/naming's reasons.go declares to appear in
// unmatchedPriorityCases by name, so a future addition on that side still has
// to be tiered by hand — explicitly into tierOrdinary alongside its
// siblings, or, like ReasonPathNotRelative and the lookalike reasons, out of
// it — rather than inheriting tierOrdinary with no test to say so.
func unmatchedPriority(reason string) int {
	switch reason {
	case ReasonNotRegularFile, naming.ReasonPathNotRelative:
		return tierRootEscape
	case ReasonProbeOutputTooLarge, ReasonProbeRefusalUnexplained, ReasonProbeMemoryCeiling:
		return tierProbeCeiling
	case ReasonUnreadableFile, ReasonNotReadableByChild, ReasonProbeTimedOut, ReasonWalkTruncated,
		ReasonPruneBudgetExhausted, ReasonIrregularEntriesTruncated, ReasonSeriesFolderTruncated,
		ReasonSubtreeUnreadable, ReasonSubtreeTooDeep, ReasonDirectoryRenamed, ReasonEpisodeSlotHeld,
		ReasonEpisodeSlotHeldTruncated, ReasonEpisodeSlotHeldRootTruncated:
		return tierOperational
	case naming.ReasonConfusableEpisode, naming.ReasonConfusableSeasonFolder, naming.ReasonConfusableSeriesFolder,
		naming.ReasonConfusableShow,
		ReasonConfusableEpisodeIndexed, ReasonConfusableSeasonFolderIndexed, ReasonConfusableSeriesFolderIndexed,
		ReasonConfusableShowIndexed:
		return tierLookalike
	default:
		return tierOrdinary
	}
}

// addUnmatched offers files as candidates for the report's unmatched list,
// keeping the highest-priority maxReportUnmatched of every candidate offered
// so far and recording whether anything had to be left out.
//
// Unmatched and ranks stay sorted by unmatchedRank throughout: a candidate
// that ranks ahead of the current worst kept entry evicts it, wherever in the
// scan that entry was kept from, rather than only ever competing against the
// rest of its own root's batch. That is what stops a flood of low-priority
// junk — in the same root as a security-relevant entry, or in an
// earlier-processed one — from filling the report before a rarer,
// higher-priority entry is ever offered. Placed or dropped on arrival rather
// than collected across every root and sorted once at the end, so the report
// itself never grows past the cap while a run is still in progress, however
// many roots offer junk before the one that matters arrives.
//
// What is placed, dropped or evicted is a unit from unmatchedUnits: one row,
// or one lookalike group's core — each claimant's best row — which is kept or
// dropped whole, so a full report never shows one claimant of a group without
// the rest (#458). A claimant's further rows compete one by one behind its
// core, and are dropped outright once the core is turned away; since each of
// them ranks behind the core, an eviction always reaches them before it, so
// none outlives its core either. collisions is scanRoot's map from a row's
// escaped Path to its group, consulted only for rows in tierLookalike; nil
// groups nothing.
//
// Each root's files arrive already deduplicated and ordered by path
// (dedupeFindings), and roots are visited in a fixed order, so root is
// r.currentRoot() at the time of the call — the same root order Libraries
// already records — rather than a value the caller passes in. That also
// means the caller must append this root's LibrarySummary to r.Libraries
// before calling addUnmatched for it, not after — scanAll's own loop does,
// and relies on this.
//
// Truncated is set whenever an offered file is not kept, whether it is the
// candidate itself that is dropped or a lower-priority entry already kept
// that the candidate evicts: an eviction still leaves the report short of
// the true total, which is the condition Truncated's own doc promises to
// report. Filling a spare slot is the only offer that leaves it alone, and
// it is never cleared once set.
//
// droppedByTier is incremented alongside Truncated, once per file not kept,
// indexed by the dropped entry's own tier — the candidate's when the
// candidate itself is turned away, the incumbent's when an eviction is what
// makes room instead. That distinction matters: charging an eviction to the
// candidate's tier would hide a tierRootEscape entry being displaced by
// nothing but a bigger tierRootEscape flood behind whatever tier evicted it.
//
// Called only from the run goroutine, on a report no other goroutine can yet
// reach — scanAll builds it locally and Scanner does not publish it (under
// mu) until the run finishes. The reads and writes here are not otherwise
// synchronized, so a caller adding concurrency across roots would need to
// serialize this too.
//
// f.Path is bounded to maxUnmatchedPathRunes as unmatchedUnits builds the
// units, after rank is built from the candidate's full path and after its
// collision is looked up by that path, and before the (possibly shorter) copy
// ever reaches Unmatched — so ranking, eviction and droppedByTier all still see
// the same (root, path) dedupeFindings already guaranteed unique, and only
// what a client is handed is cut short. See maxUnmatchedPathRunes's own doc
// for why the bound has to land this late rather than any earlier.
func (r *Report) addUnmatched(files []library.UnmatchedFile, collisions map[string]naming.Collision) {
	refused := map[string]bool{}
	for _, unit := range unmatchedUnits(files, collisions, r.currentRoot()) {
		// An extra of a group whose core was turned away is dropped with it:
		// a claimant's later rows mean nothing without the core row that names
		// it beside its rivals.
		if unit.group != "" && !unit.core && refused[unit.group] {
			r.Truncated = true
			r.droppedByTier[tierLookalike] += len(unit.ranks)
			continue
		}
		if !r.admit(unit) && unit.core {
			refused[unit.group] = true
		}
	}
}

// unmatchedUnit is what addUnmatched admits or turns away in one piece: a
// single row, or the core of one lookalike group — each claimant's best-ranked
// row, which only make sense side by side (#458).
type unmatchedUnit struct {
	// ranks and files are the unit's rows, paired by index and sorted by rank,
	// so ranks[0] is the head the unit is placed and compared by.
	ranks []unmatchedRank
	files []library.UnmatchedFile
	// group is the naming.Collision.Group of a lookalike row's group, set on
	// its core and on each of its extras alike; empty for any other row.
	group string
	// core is whether this unit is group's core rather than one of its extras.
	core bool
}

// unmatchedUnits splits one root's files into the units addUnmatched admits,
// sorted by head rank so a group's core is always offered before its extras.
//
// Only a row unmatchedPriority puts in tierLookalike is looked up in
// collisions: dedupeFindings keeps the first finding per path, so a path whose
// lookalike row lost to another reason must not drag that row into the group.
// A claimant lost that way is simply missing from its group's core, which is a
// loss dedupe decides, not the cap.
//
// Every core row carries its group's best path as its anchor, so the core
// sorts as one contiguous block at that path and nothing else can rank inside
// it; every other row's anchor is its own path, which leaves its order exactly
// what it was before groups existed.
//
// root is the sequence number every rank is built with, addUnmatched's
// r.currentRoot(). The ranks keep each row's full path, while the files carry
// it already cut to maxUnmatchedPathRunes, the copy a report hands out.
func unmatchedUnits(files []library.UnmatchedFile, collisions map[string]naming.Collision, root int) []unmatchedUnit {
	ranks := make([]unmatchedRank, len(files))
	cut := make([]library.UnmatchedFile, len(files))
	grouped := make([]naming.Collision, len(files))
	// bestRowByClaimant maps each claimant, a whole Collision, to the index of
	// its best row; anchors maps each group to its best path overall, the least
	// of those.
	bestRowByClaimant := map[naming.Collision]int{}
	anchors := map[string]string{}
	for i, f := range files {
		priority := unmatchedPriority(f.Reason)
		ranks[i] = unmatchedRank{priority: priority, root: root, anchor: f.Path, path: f.Path}
		cut[i] = f
		cut[i].Path = truncateUnmatchedPath(f.Path)
		collision, ok := collisions[f.Path]
		if !ok || priority != tierLookalike {
			continue
		}
		grouped[i] = collision
		if j, seen := bestRowByClaimant[collision]; !seen || f.Path < files[j].Path {
			bestRowByClaimant[collision] = i
		}
		if anchor, seen := anchors[collision.Group]; !seen || f.Path < anchor {
			anchors[collision.Group] = f.Path
		}
	}

	units := make([]unmatchedUnit, 0, len(files))
	cores := map[string]int{}
	for i, f := range cut {
		group := grouped[i].Group
		if group == "" || bestRowByClaimant[grouped[i]] != i {
			// A single row's unit views its own element of ranks and cut
			// rather than allocating two slices per row; the full slice
			// expression caps each view so nothing appends through it.
			units = append(units, unmatchedUnit{ranks: ranks[i : i+1 : i+1], files: cut[i : i+1 : i+1], group: group})
			continue
		}
		// INVARIANT: the group's least path is always some claimant's best row, so
		// the core's head keeps anchor == path — the test evictTail tells a head by.
		ranks[i].anchor = anchors[group]
		u, seen := cores[group]
		if !seen {
			u = len(units)
			cores[group] = u
			units = append(units, unmatchedUnit{group: group, core: true})
		}
		units[u].ranks = append(units[u].ranks, ranks[i])
		units[u].files = append(units[u].files, f)
	}

	for _, u := range cores {
		sortUnit(&units[u])
	}
	slices.SortStableFunc(units, func(a, b unmatchedUnit) int { return a.ranks[0].compare(b.ranks[0]) })
	return units
}

// sortUnit orders a core's rows by rank, keeping each file beside its own
// rank, so its head is the group's anchor row.
func sortUnit(u *unmatchedUnit) {
	order := make([]int, len(u.ranks))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return u.ranks[a].compare(u.ranks[b]) })
	ranks := make([]unmatchedRank, len(order))
	files := make([]library.UnmatchedFile, len(order))
	for i, j := range order {
		ranks[i], files[i] = u.ranks[j], u.files[j]
	}
	u.ranks, u.files = ranks, files
}

// admit places unit in the report whole, evicting whole units from the worst
// end to make room, or turns it away whole when the rows ranking strictly
// behind its head and the free slots together cannot hold it. It reports
// whether the unit was kept.
//
// A unit whose head ranks behind the report's floor is turned away even with
// slots free: those slots were freed by evicting a block whole, and the rows
// that block held outrank it (see Report.floor).
//
// Strictly behind is what keeps a rank tie with the incumbent: an equal
// candidate is turned away rather than evicting its twin. Every unit behind
// the head is wholly behind it, since a core block shares one anchor that no
// other row's rank can fall inside, so eviction never reaches a row the head
// does not outrank.
func (r *Report) admit(unit unmatchedUnit) bool {
	head, size := unit.ranks[0], len(unit.ranks)
	if r.floored && head.compare(r.floor) > 0 {
		r.droppedByTier[head.priority] += size
		return false
	}
	if size > maxReportUnmatched-len(r.ranks) {
		// Something is dropped either way from here — the unit itself or an
		// incumbent it displaces — so this holds whichever branch follows.
		r.Truncated = true
		// ahead counts the kept rows that rank level with or ahead of head; the
		// unit can only ever have the slots past them.
		ahead, _ := slices.BinarySearchFunc(r.ranks, head, func(kept, target unmatchedRank) int {
			if kept.compare(target) <= 0 {
				return -1
			}
			return 1
		})
		if size > maxReportUnmatched-ahead {
			// INVARIANT: unmatchedPriority only ever returns a tier below
			// tierCount, which is what bounds this index — a tier declared past
			// that sentinel panics here. A unit's rows all share its head's tier.
			r.droppedByTier[head.priority] += size
			r.noteDropped(head)
			return false
		}
		for size > maxReportUnmatched-len(r.ranks) {
			r.evictTail()
		}
	}

	// INVARIANT: ranks[i] describes Unmatched[i] for every i. Both slices are
	// inserted into, and evictTail reslices them, together at the same index
	// and to the same length, or the report starts pairing a kept file with
	// another entry's reason.
	i, _ := slices.BinarySearchFunc(r.ranks, head, unmatchedRank.compare)
	r.ranks = slices.Insert(r.ranks, i, unit.ranks...)
	r.Unmatched = slices.Insert(r.Unmatched, i, unit.files...)
	return true
}

// evictTail drops the worst-ranked unit the report keeps: its last row, or the
// whole core block that row closes. Each evicted row is charged to its own
// tier — see addUnmatched's doc on droppedByTier.
//
// A row whose anchor is its own path is a unit of one, which is how a core's
// head row reads too; only a row past a core's head carries a borrowed anchor,
// so the block is found by walking back from such a row over every row
// sharing its anchor.
func (r *Report) evictTail() {
	start := len(r.ranks) - 1
	last := r.ranks[start]
	if last.anchor != last.path {
		for start > 0 && r.ranks[start-1].sameAnchor(last) {
			start--
		}
	}
	for _, rank := range r.ranks[start:] {
		r.droppedByTier[rank.priority]++
	}
	r.noteDropped(r.ranks[start])
	r.ranks = r.ranks[:start]
	r.Unmatched = r.Unmatched[:start]
}

// noteDropped records that a row ranked at rank was dropped or evicted, making
// it the floor when it ranks ahead of every row dropped before.
func (r *Report) noteDropped(rank unmatchedRank) {
	if !r.floored || rank.less(r.floor) {
		r.floor, r.floored = rank, true
	}
}

// currentRoot is the root sequence number the next addUnmatched call belongs
// to: the index scanAll's own loop is about to give, or has just given, the
// root's LibrarySummary in Libraries. scanAll always appends that summary
// before calling addUnmatched, so this is simply the last valid index.
//
// A root that fails is never appended and never offers any unmatched files
// either, so the numbers stay contiguous over the roots a run actually
// walked; they are not a count anything outside this run should read
// meaning into. An empty Libraries answers -1, which addUnmatched treats as
// an ordinary rank rather than a special case — it never indexes into
// Libraries with it, only compares it against other roots' numbers.
func (r *Report) currentRoot() int {
	return len(r.Libraries) - 1
}

// LibrarySummary is what one root contributed to a scan.
type LibrarySummary struct {
	// LibraryID is the root's identifier in the index.
	LibraryID string
	// Name is the root's configured name, which is what a scan report shows a
	// human and what an error names instead of a mount point.
	Name string
	// Type is what the root holds.
	Type library.Type
	// FilesSeen is how many files with an indexed extension the walk found
	// under this root, including those skipped as unchanged.
	FilesSeen int
	// FilesAdded is how many of them were indexed for the first time.
	FilesAdded int
	// FilesUpdated is how many existing entries were re-probed.
	FilesUpdated int
	// FilesRemoved is how many entries under this root the run newly
	// tombstoned because the walk stopped finding their file — the row is
	// marked as no longer found, not deleted, so a later scan can resurrect it
	// (#98). One an earlier scan already tombstoned and this one still cannot
	// find is not counted again; see Counts.FilesRemoved and removeVanished for
	// why re-counting it would be wrong rather than merely redundant.
	FilesRemoved int
	// AmbiguousSeasons is how many seasons under this root could not be
	// classified as season-relative or absolute. They are indexed anyway; a
	// non-zero count is a prompt to set the mode in configuration. It is a count
	// and nothing more — the report has nowhere to name the seasons it counted,
	// so each one is logged as the scan meets it and the mode itself is read
	// back per season through the contract's getSeries operation. Nil for a
	// movie root, which has no seasons to classify, and which the contract
	// omits the field for.
	AmbiguousSeasons *int
}

// add folds one root's totals into a run's aggregate. Unmatched is not folded
// here: it is counted once over the deduplicated list, because one file can
// fail in more than one way and the report shows it once.
func (c *Counts) add(summary LibrarySummary) {
	c.FilesSeen += summary.FilesSeen
	c.FilesAdded += summary.FilesAdded
	c.FilesUpdated += summary.FilesUpdated
	c.FilesRemoved += summary.FilesRemoved
}

// clone returns a copy of a report whose slices are its own, so that the
// scanner can keep the original and hand callers something they may hold.
//
// The copy is one level deep: LibrarySummary.AmbiguousSeasons and
// library.UnmatchedFile.LibraryID are both pointers reachable from the cloned
// slices, and neither is copied further. That is safe for the same reason in
// both cases — a summary and an unmatched-file row are each built once and
// never written to again — but it does mean a caller holding a cloned Report
// could, in principle, write through one of those pointers; nothing in this
// package does.
//
// ranks is deliberately left out of the copy: it is addUnmatched's own
// bookkeeping for ranking further arrivals against what a report already
// holds, and a clone is never passed back into addUnmatched, so nothing ever
// reads it there. Copying an unexported field a caller cannot reach anyway
// would only add an allocation to every getScanStatus poll.
func (r *Report) clone() *Report {
	if r == nil {
		return nil
	}
	return &Report{
		Libraries: slices.Clone(r.Libraries),
		Unmatched: slices.Clone(r.Unmatched),
		Truncated: r.Truncated,
		// An array, so this is a copy: a slice here would need cloning like the
		// two above to keep Status's promise that a caller holds nothing shared.
		droppedByTier: r.droppedByTier,
	}
}
