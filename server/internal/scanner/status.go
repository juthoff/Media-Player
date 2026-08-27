package scanner

import (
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
type Report struct {
	// Libraries are the per-root counts, one entry per root the scan covered,
	// ordered by library name. The order does not depend on how the request was
	// written, so two scans of one library report alike.
	Libraries []LibrarySummary
	// Unmatched is what the run could not classify: one entry per path per root,
	// each with its reason, in the order the roots were walked and by path within
	// each root, so that two scans of an unchanged library produce the same
	// report. It holds the first maxReportUnmatched of them rather than all of
	// them, and Truncated says whether that bound was reached. Add to it with
	// addUnmatched rather than appending directly, or the cap does nothing.
	Unmatched []library.UnmatchedFile
	// Truncated is whether Unmatched stopped short of the true total because it
	// hit maxReportUnmatched.
	//
	// It records that entries were left out, not merely that the list is full: a
	// run with exactly maxReportUnmatched unplaceable files reports every one of
	// them and leaves this false, because a flag on a complete list would tell a
	// household to distrust it. Counts.Unmatched, unaffected by the cap, is where
	// the true total lives.
	Truncated bool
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

// addUnmatched appends files to the report's unmatched list up to
// maxReportUnmatched, and records whether anything had to be left out.
//
// Each root's files arrive already deduplicated and ordered by path
// (dedupeFindings), and roots are visited in a fixed order, so capping here
// as each root's contribution arrives still produces a fully deterministic
// report: an unchanged library caps at the same entries in the same order
// every time, with no separate sort-then-cap pass needed over the whole
// report.
//
// Truncated is set only where something was actually dropped. A run whose
// findings fill the report exactly still reports a complete list, and a root
// with nothing to offer never sets the flag — including when it arrives at a
// report that is already full. Once the flag is set, later roots contribute
// nothing.
//
// Called only from the run goroutine, on a report no other goroutine can yet
// reach — scanAll builds it locally and Scanner does not publish it (under
// mu) until the run finishes. The read-modify-write on len(r.Unmatched) is
// not otherwise synchronized, so a caller adding concurrency across roots
// would need to serialize this too.
func (r *Report) addUnmatched(files []library.UnmatchedFile) {
	// INVARIANT: Truncated is only ever set alongside a full list, so this reaches
	// the same answer as the arithmetic below sooner and drops nothing extra —
	// belt-and-braces against a future room calculation getting this wrong,
	// not behavior anything here depends on today.
	if r.Truncated {
		return
	}
	room := maxReportUnmatched - len(r.Unmatched)
	if room <= 0 {
		if len(files) > 0 {
			r.Truncated = true
		}
		return
	}
	if len(files) > room {
		r.Unmatched = append(r.Unmatched, files[:room]...)
		r.Truncated = true
		return
	}
	r.Unmatched = append(r.Unmatched, files...)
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
func (r *Report) clone() *Report {
	if r == nil {
		return nil
	}
	return &Report{
		Libraries: slices.Clone(r.Libraries),
		Unmatched: slices.Clone(r.Unmatched),
		Truncated: r.Truncated,
	}
}
