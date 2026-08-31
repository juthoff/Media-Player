package scanner

import (
	"cmp"
	"slices"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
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
	// It is the only way past errRootEmptied, and what it permits is the
	// deletion of every row under that root and of every title that played from
	// one. Identifiers are minted rather than derived from a path, so nothing a
	// later scan writes rejoins the progress rows that pointed at the old ones.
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
	// everyRoot records that the roots this run was given are every root the
	// index holds, so a pass that reconciled all of them may make a statement
	// about the whole library rather than about one root.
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
	// FilesRemoved is how many entries were dropped because their file had
	// disappeared.
	//
	// A file ffprobe read and refused is counted here too, because its entry is
	// dropped the same way. The contract words this field as disappearance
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
	// that two scans of an unchanged library produce the same report. It
	// holds the highest-priority maxReportUnmatched of them rather than a
	// simple prefix, and Truncated says whether anything was left out. Add to
	// it with addUnmatched rather than appending directly, or both the cap
	// and the ordering do nothing.
	Unmatched []library.UnmatchedFile
	// ranks holds unmatchedRank(reason, root sequence) for each entry in
	// Unmatched, at the same index, so addUnmatched can compare a new
	// candidate against what Unmatched already holds without recomputing a
	// reason's priority or losing track of which root an already-kept entry
	// arrived from. Bookkeeping for the run that built the report, not for a
	// caller: clone leaves it out of the copy it returns, since nothing reads
	// a report's ranks once addUnmatched will never be called on it again.
	ranks []unmatchedRank
	// Truncated is whether Unmatched stopped short of the true total because it
	// hit maxReportUnmatched.
	//
	// It records that entries were left out, not merely that the list is full: a
	// run with exactly maxReportUnmatched unplaceable files reports every one of
	// them and leaves this false, because a flag on a complete list would tell a
	// household to distrust it. Counts.Unmatched, unaffected by the cap, is where
	// the true total lives.
	Truncated bool
	// DroppedByTier counts, indexed by tier (tierRootEscape through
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
	DroppedByTier [tierCount]int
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

// unmatchedRank is where one candidate belongs among a report's kept
// entries: lower sorts first, and survives a full report over higher.
//
// priority groups reasons by operator interest (see unmatchedPriority);
// root breaks ties between reasons of equal interest by the order roots were
// walked, matching Libraries' own order; path breaks ties within one root the
// same way dedupeFindings already orders a root's own findings. Comparing on
// all three, in this order, is what makes a full report's survivors — and
// their order — the same across two scans of an unchanged set of roots.
type unmatchedRank struct {
	// priority is the tier unmatchedPriority put the reason in — one of
	// tierRootEscape, tierProbeCeiling, tierOperational or tierOrdinary. Lower
	// survives a full report over higher.
	priority int
	// root is which root in this run's walk order offered the entry — not a
	// library identifier. A root that fails is never numbered (see
	// currentRoot), so this means nothing compared across two different runs.
	root int
	// path is the entry's own relative path, unique within a root because
	// dedupeFindings keeps at most one finding per path per root.
	path string
}

// Priority tiers for unmatchedPriority, ordered so a lower value survives a
// full report over a higher one. Each variant below says what falls in it;
// unmatchedPriority is the one place a reason is mapped onto one, and where
// the reasoning behind the split — and the open question still hanging off
// it — lives.
const (
	// tierRootEscape is ReasonNotRegularFile and nothing else: the only signal
	// this package produces of a root escape attempt, given a tier to itself by
	// #262 so that nothing but another root escape can crowd it out of a full
	// report.
	tierRootEscape = iota
	// tierProbeCeiling is ReasonProbeOutputTooLarge and
	// ReasonProbeRefusalUnexplained — indistinguishable from a file crafted to
	// hit ffprobe's own ceilings, and so cheap for whoever can write to the
	// share to produce in bulk that #262 keeps them below tierRootEscape rather
	// than level with it.
	tierProbeCeiling
	// tierOperational is trouble with the mount or the walk rather than with a
	// file's contents: an unreadable file or subtree, one too deep to descend
	// into, a probe that timed out, a walk or series-folder truncation, a
	// directory found dot-renamed, or a file whose newly-resolved episode
	// slot is still held by one this scan's own protections excluded.
	tierOperational
	// tierOrdinary is everything else, reached by fallthrough rather than by a
	// list: the files a household's own naming produced that simply did not
	// parse, and any reason unmatchedPriority has never heard of.
	tierOrdinary
	// tierCount is not a tier. It is the sentinel that sizes
	// Report.DroppedByTier, so a tier added above is counted there too, which
	// is why it has to stay last. A new tier must be declared before it, and
	// doing so renumbers every tier below the insertion point — including the
	// literals in status_internal_test.go's unmatchedPriorityCases table, which
	// asserts unmatchedPriority's return by number rather than by name.
	tierCount
)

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
	return cmp.Compare(a.path, b.path)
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
// tierRootEscape holds one reason and nothing else: ReasonNotRegularFile,
// the walk's and the probe's own sign of a symlink or other non-regular
// entry attempting to stand in for a file — not the only signal a
// determined household could produce (see the open question on
// naming.ReasonPathNotRelative below), but the one this cap exists to
// protect, and so the only reason allowed to compete solely against its own
// kind for a slot. It used to share a tier with the two reasons below —
// #222 called that shared tier tierCrafted — until #262 found that ties
// within one tier still fall back to (root, path), the same ordering #222
// removed *between* tiers: a flood of ReasonProbeOutputTooLarge or
// ReasonProbeRefusalUnexplained in an alphabetically-early root could evict
// a genuine ReasonNotRegularFile entry from a later one. Giving it a tier of
// its own closes that, since the two tiers can no longer be compared as
// equals — unmatchedRank.compare still decides by tier first, unchanged.
//
// tierProbeCeiling is ReasonProbeOutputTooLarge and
// ReasonProbeRefusalUnexplained, both documented, where they are declared,
// as indistinguishable from a crafted file built to hit ffprobe's own
// ceilings — cheaply reproducible by whoever can write to the share, which
// is exactly why #262 keeps them below tierRootEscape rather than merged
// back into it: within this tier they still only compete against each
// other, the same way ordinary junk always has. One caveat this tier
// carries: ReasonProbeRefusalUnexplained is built from ffprobe's own
// message text (truncateReason in probe.go), so its safety here depends on
// media.ProbeError.Error() always prefixing that text distinctly enough
// that it can never collide with a different reason string — true today,
// not enforced by anything in this package.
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
// steps aside for one a household's own naming collided with, which keeps
// naming.ReasonDuplicateEpisode, the pre-#268 answer, and falls to
// tierOrdinary below like any other naming reason. ReasonPruneBudgetExhausted
// belongs here for the same kind of reason again: it marks a scan that
// skipped its own removal pass rather than trust a skippedSet it knows may be
// silently incomplete, the same defensive trade ReasonWalkTruncated already
// gets this tier for. So what reaches this tier is, the same as
// ReasonDirectoryRenamed, a record of the scanner's own defensive behavior
// rather than of content shaped to defeat a check. Being declared in this
// package rather than in internal/naming, naming it explicitly here costs
// nothing the fallthrough principle below is protecting.
//
// Everything else, including ReasonUnplayableExtension and every reason
// internal/naming records, falls to tierOrdinary by not matching either case
// above rather than by an explicit list: those are, with one open exception
// below, the files a household's own naming produced that simply did not
// parse, which is what "ordinary junk" means for the purpose of this cap,
// and it is also the correct tier for a reason this function has never
// heard of. Classifying it this way, rather than importing internal/naming
// to spell each of its reasons out, keeps this package's only knowledge of
// naming's reasons here, in this comment — see the open question below for
// the one reason that costs.
//
// Open question: naming.ReasonPathNotRelative — a path that climbed out of
// the library root, or a series folder not a single directory below it —
// falls to tierOrdinary under the fallthrough above, though by its own
// description it is a second root-escape signal alongside
// ReasonNotRegularFile, which would put it in tierRootEscape rather than
// merely somewhere above tierOrdinary. It is not known to be reachable from
// an ordinary share write today (naming.go's own path cleaning and the
// walk's root confinement both stand in front of it), and it carries no
// single file's path (see naming/reasons.go), which makes it a weaker
// per-file signal even where it does fire. Left in tierOrdinary rather than
// special-cased, since resolving it either way means deciding whether this
// package should import internal/naming after all — tracked as a follow-up
// to #222 rather than folded into it.
func unmatchedPriority(reason string) int {
	switch reason {
	case ReasonNotRegularFile:
		return tierRootEscape
	case ReasonProbeOutputTooLarge, ReasonProbeRefusalUnexplained:
		return tierProbeCeiling
	case ReasonUnreadableFile, ReasonProbeTimedOut, ReasonWalkTruncated,
		ReasonPruneBudgetExhausted, ReasonSeriesFolderTruncated, ReasonSubtreeUnreadable,
		ReasonSubtreeTooDeep, ReasonDirectoryRenamed, ReasonEpisodeSlotHeld:
		return tierOperational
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
// DroppedByTier is incremented alongside Truncated, once per file not kept,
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
func (r *Report) addUnmatched(files []library.UnmatchedFile) {
	root := r.currentRoot()
	for _, f := range files {
		rank := unmatchedRank{priority: unmatchedPriority(f.Reason), root: root, path: f.Path}

		// INVARIANT: ranks[i] describes Unmatched[i] for every i. Both branches
		// below insert into, or reslice, the two slices together at the same
		// index and to the same length, or the report starts pairing a kept
		// file with another entry's reason.
		if len(r.ranks) < maxReportUnmatched {
			i, _ := slices.BinarySearchFunc(r.ranks, rank, unmatchedRank.compare)
			r.ranks = slices.Insert(r.ranks, i, rank)
			r.Unmatched = slices.Insert(r.Unmatched, i, f)
			continue
		}

		// A full report drops something on every further offer, whether the
		// candidate itself or an incumbent it displaces, so this holds either
		// way rather than being one of two coincidentally identical branches.
		worst := len(r.ranks) - 1
		r.Truncated = true
		if !rank.less(r.ranks[worst]) {
			// INVARIANT: unmatchedPriority only ever returns a tier below
			// tierCount, which is what bounds this index — a tier declared past
			// that sentinel panics here.
			r.DroppedByTier[rank.priority]++
			continue
		}
		// [:worst] is the eviction: dropping the worst-ranked entry makes the
		// room, and Insert reuses that spare capacity rather than allocating, so
		// both slices land back at exactly the cap. The count is charged to the
		// entry being evicted, not the arriving candidate — see addUnmatched's
		// own doc on DroppedByTier — so it is read off r.ranks[worst] before
		// that slot is overwritten below.
		r.DroppedByTier[r.ranks[worst].priority]++
		i, _ := slices.BinarySearchFunc(r.ranks[:worst], rank, unmatchedRank.compare)
		r.ranks = slices.Insert(r.ranks[:worst], i, rank)
		r.Unmatched = slices.Insert(r.Unmatched[:worst], i, f)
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
	// FilesRemoved is how many entries were dropped because their file had
	// disappeared.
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
		DroppedByTier: r.DroppedByTier,
	}
}
