package scanner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// finding is a path the scan could not place, before a library and a clock are
// attached to it. It is the internal half of a library.UnmatchedFile, and exists
// so that the walk, the probe and the parser can all report in the same shape
// without any of them needing to know the root's identifier.
type finding struct {
	// path is the file's path below the root — or a directory's own relative
	// path, for a finding about a whole subtree rather than about one file in
	// it, which is a series folder holding more files than one parse will
	// take, a subtree the walk skipped for being unreadable or nested too
	// deep, or a directory scanRoot found dot-renamed and protected rather
	// than reaped. It is empty for a finding no single path is responsible
	// for: a path that was not below the root at all, the walk's own
	// truncation, and scanRoot skipping its removal pass over a root whose
	// pruned-byte budget ran out.
	path string
	// reason is one of this package's or internal/naming's reason constants, or
	// a message ffprobe composed about the file.
	reason string
}

// presentPaths is the set of relative paths applyProbes found still on the
// mount, keyed for O(1) membership. Named rather than a bare
// map[string]struct{} so that removeVanished's two set parameters cannot be
// passed in the wrong order and compile anyway — present and skipped protect
// a row for opposite reasons, and a transposed call would silently invert
// which rows survive.
type presentPaths map[string]struct{}

// skippedPrefixes is the set of relative paths a row's own presence should
// not be judged against, built once in scanRoot and shared between the
// empty-root risk check, removeVanished and reconcileSeries. Two different
// things populate it: walkResult.skipped, the subtrees walkRoot itself pruned
// rather than enumerated, and a directory's own path scanRoot adds after
// recognising it as a dot-rename rather than a deletion, from
// walkResult.hiddenDirs. underSkippedSubtree treats every entry the same
// regardless of which put it there, and reconcileSeries reduces the same set
// to its entries' top-level segments for the opposite question — whether a
// season went missing under a series folder rather than whether a path sits
// under a skipped one. See presentPaths for why this is its own type rather
// than the same bare map both would otherwise share.
//
// It is a complete account of what the walk pruned only while
// walkResult.prunedIncomplete is false. Past maxPrunedBytes the walk stops
// recording what it prunes, and nothing in the set itself says which prefixes
// are missing — which is why scanRoot answers that flag by withholding the
// removal pass from the whole root rather than by consulting this set more
// carefully. A consumer that reads it as complete on such a root is reading a
// silently partial one.
type skippedPrefixes map[string]struct{}

// rootIndex is everything the index already holds for one root, read in one
// pass before anything is written.
//
// It is loaded up front for two reasons. It is what the removal pass and the
// change detection both diff against, so reading it per file would turn a scan
// into one query per file over a table the whole of which fits in memory; and
// the episode-to-series mapping has to be taken before the removal pass deletes
// the rows that carry it, because a series that lost an episode still has to be
// stamped as changed afterwards.
type rootIndex struct {
	// files are the indexed media files, ordered by path — the order the
	// removal pass walks, so that a scan's log and counters do not depend on
	// map iteration.
	files []library.MediaFile
	// byPath is the same rows keyed by their relative path.
	byPath map[string]library.MediaFile
	// movies are the films of a movie root, keyed by the file they play from.
	movies map[string]library.Movie
	// series are the series of a series root, keyed by folder name, which is
	// their natural key.
	series map[string]library.Series
	// seasons are the seasons of a series root, keyed by series identifier and
	// then by season number. A series with no seasons has no entry at all,
	// not an empty inner map, so an outer-key presence check reads as "has a
	// season", not as "series is known".
	seasons map[string]map[int]library.Season
	// episodes are the episodes of a series root, keyed by the file they play
	// from.
	episodes map[string]library.Episode
}

// scanRoot walks one root and reconciles it into the index.
//
// The order of the passes is the design, and none of them commutes:
//
//   - The walk comes first and may abort the whole root, for the root itself
//     failing to open or read — nothing below it runs, because a walk that got
//     that little done cannot be reconciled at all. An interior directory
//     failing the same way — or one the walk refused to descend into for
//     nesting too deep — does not abort anything: only that one subtree is
//     skipped, and its previously-indexed rows are protected below rather than
//     the whole root being given up on — and the empty-root refusal does not
//     apply to it either, for the same reason it does not apply to a
//     truncation: a root whose only content sits behind a skipped subtree
//     reports no files seen without being empty, and refusing it would
//     discard the very finding that skip exists to record. A walk that ran to
//     the end but hit one of its own whole-root size bounds is a third case:
//     everything below it still runs, with two exceptions and one thing it
//     has to be told. The removal pass is skipped, since a truncated walk has
//     seen none of the files past its cut and would otherwise delete every
//     one of them. And the empty-root refusal does not apply, because a root
//     whose whole budget went to entries this server does not index reports
//     no files seen while being nothing like empty — refusing it would fail a
//     scan that can otherwise complete. What it is told is the truncation
//     itself: walked.truncated is passed to reconcileSeries and reaches every
//     parse of a series folder below it, because the cut is lexical while a
//     season is numeric — it can take a whole season out of what the parser
//     sees, and a season the parser never saw is not one the seasons that did
//     arrive may have their numbering chained off. skippedSet, built below,
//     is passed alongside it for the same reason: a season pruned by the
//     interior-directory skip two paragraphs up — or protected as dot-renamed
//     by the check in the next bullet, which folds into the same set — is
//     just as absent from what the parser sees as one a whole-root truncation
//     never reached, and is scoped to the folder it sits under rather than to
//     the whole root the way walked.truncated is.
//   - A walk that ran to its own end but spent maxPrunedBytes on the way is a
//     fourth case, and the only one in which nothing about the walk itself was
//     cut short. Past that budget the walk stops recording the subtrees and
//     hidden directories it prunes, so skippedSet can be silently missing
//     prefixes that stand between the removal pass and rows still on the
//     mount. There is no way to tell which from the set alone, so the removal
//     pass is skipped for the whole root on walked.prunedIncomplete, with one
//     pathless ReasonPruneBudgetExhausted entry to say so, and the dot-rename
//     check in the next bullet is skipped with it. The empty-root refusal is
//     not suspended here, unlike the truncated case: this walk reached its own
//     end, so a root reporting no files seen is refused rather than emptied —
//     the safe direction when the doubt is about what was pruned. See
//     walkResult.prunedIncomplete.
//   - Before anything below is reconciled, an indexed directory the walk found
//     no live evidence under is checked against the dot-prefixed siblings the
//     walk saw: a match protects that directory's rows from the removal pass
//     and from the empty-root refusal above, and no match leaves it to be
//     reaped as an ordinary deletion. The conservative direction is
//     deliberate — absence alone would mean a household that genuinely
//     deleted a folder never gets it reaped. The check reaches any depth,
//     not only a root's own children, and does not stop at an active
//     ancestor: a series that plainly still has content says nothing about
//     one season inside it. A protected directory gets one
//     ReasonDirectoryRenamed entry of its own in the root's report, naming
//     the directory, plus one aggregate warning per root naming how many —
//     the entry for the household, the log for the operator. Neither is
//     written on a truncated walk or on one that spent its pruned-byte budget,
//     the two cases this whole check is skipped for: the removal pass is
//     skipped for both too, so the rows it would protect are already safe
//     without it.
//   - The removal pass runs before the titles are written. A file that has gone
//     frees the episode slot it held, so removing first turns most of what
//     would otherwise be a unique-index collision into an ordinary insert.
//   - Thumbnails are extracted after the removal and before the titles. After,
//     so that no frame is grabbed from a file that has gone; before, because the
//     title rows are what carry the identifiers the extraction produces.
//   - The unmatched set is written last, in one transaction, so that a root
//     which failed anywhere above leaves the previous scan's report intact
//     rather than a half-erased one.
//
// produced collects the image identifier of every frame this root has in the
// cache — the ones extracted this run, the ones already there that it found,
// and the ones protectSurvivors spares on behalf of a file this run left
// unconfirmed rather than looked at — for the scan-wide sweep to spare. It is
// filled rather than returned because it is scan-wide state that no single
// root owns, and because a root that fails part
// way through has still put real files on disk that the sweep must not treat as
// orphans.
//
// An error return is not one thing. The empty-root guard and a probe pass —
// both reached only once the index has already been read — come back wrapped
// in rootUntouchedError, and protectIndexed has by then already added this
// root's cached-but-untitled frames to produced. A failed walk comes back
// wrapped the same way only if the index read this function then makes on its
// own behalf succeeds, so protectIndexed still has something to derive from;
// if that read fails too, the walk's error comes back bare instead. The index
// read failing on its own ordinary path is never wrapped, for the same
// reason — it is the one thing every wrap site needs in hand, so its own
// failure leaves nothing to protect by. Every failure at or after applyProbes'
// first write comes back bare as well, because a write may already have
// happened. scanAll is what reads the distinction, and only for whether the
// scan-wide sweep still runs — the run itself is reported failed either way.
func (s *Scanner) scanRoot(
	ctx context.Context,
	lib library.Library,
	mode scanMode,
	produced map[string]struct{},
) (LibrarySummary, []library.UnmatchedFile, error) {
	summary := LibrarySummary{LibraryID: lib.ID, Name: lib.Name, Type: lib.Type}

	walked, err := s.walkRoot(ctx, lib)
	if err != nil {
		// The walk never writes anything, so this root's referenced ids are
		// exactly what the last successful scan left them. Its media_file rows
		// are a separate read that does not depend on the walk having
		// succeeded, so they can still be read here for the one thing
		// referenced alone does not cover: a cached frame for a file this
		// index holds but that named no title, which only protectIndexed's
		// addition to produced spares from the sweep. The plain ListByLibrary
		// read rather than loadRoot's full one: protectIndexed needs nothing
		// else loadRoot fetches, and a series root's season and episode
		// queries failing for a reason of their own must not turn a root that
		// wrote nothing into one this run cannot untangle. See
		// rootUntouchedError.
		files, listErr := s.db.MediaFiles().ListByLibrary(ctx, lib.ID)
		if listErr == nil {
			return summary, nil, untouched(produced, files, err)
		}
		// The read will not answer either, so there is nothing to protect by
		// and nothing distinguishes this root's untitled frames from ones a
		// write in progress could have produced. Left unwrapped: blocking.
		//
		// Logged rather than discarded, at the level every other "could not"
		// line in this package uses: the walk's own error is what rootFailure
		// renders and what reaches an operator, so without this line nothing
		// says the index read was the reason the sweep stayed off too.
		s.logger.WarnContext(ctx, "could not read the index to protect a root's frames after its walk failed",
			"library", lib.Name, "error", listErr)
		return summary, nil, err
	}
	// Retained entries count too: a file the walk could not stat is still a file
	// on the mount, and the empty-root guard below turns on this being zero.
	summary.FilesSeen = len(walked.files) + len(walked.retained)

	// INVARIANT: taken before removeVanished deletes anything. reconcileSeries
	// maps a removed file back to the series it belonged to through this
	// snapshot, and after the removal that mapping exists nowhere else.
	index, err := s.loadRoot(ctx, lib)
	if err != nil {
		// The read that would tell protectIndexed what to spare is exactly
		// what failed, so there is nothing to protect by. Left unwrapped:
		// blocking, on the same reasoning as the walk's own failed-index case
		// above.
		return summary, nil, err
	}

	// Built once and shared with removeVanished and reconcileSeries below,
	// rather than checked by walked.skipped being merely non-empty: an
	// unrelated skip elsewhere in the root must never be read as covering for
	// content the walk genuinely failed to find. See emptyRootRisk immediately
	// below for why this distinction is load-bearing rather than cosmetic.
	skippedSet := make(skippedPrefixes, len(walked.skipped))
	for _, prefix := range walked.skipped {
		skippedSet[prefix] = struct{}{}
	}

	// A second source for skippedSet, folded in before it is used below: an
	// indexed directory, at any depth, a dot-rename has moved out from under
	// its own name. The walk reports the identical absence for that name
	// whether it was renamed or genuinely deleted — neither ever produces a
	// file, a finding or a retained path under it — so absence alone cannot
	// tell the two apart, and protecting on absence alone would mean a
	// directory a household actually deleted never gets reaped, silently,
	// forever. What distinguishes them is positive evidence: whether the
	// walk also saw a dot-prefixed sibling with that exact name in that
	// exact place. walked.hiddenDirs is exactly that evidence, recorded at
	// walk time for no other reason than to answer this question here.
	//
	// Skipped entirely when there is no evidence to check against, or when
	// this walk cannot be trusted to have seen all of it. Not a rare gate —
	// a share any macOS client has touched routinely carries .Trashes,
	// .Spotlight-V100 or similar, so walked.hiddenDirs is non-empty on
	// plenty of ordinary scans — but its value is what it buys on the scans
	// where it is empty: the climb below, one per indexed row, has nothing
	// to check against and is skipped entirely rather than run for nothing.
	// A truncated walk is skipped for a different reason: none of
	// skippedSet's three consumers below decides anything on one —
	// reconcileSeries, the third, already has walkTruncated, which subsumes
	// the set — so building against a partial hiddenDirs would still buy
	// nothing — and not only a saving, since a cut leaves activeDirs equally
	// partial, so a live directory past it would reach the report as
	// renamed. Findings are written on a truncated walk even though
	// removeVanished is not.
	//
	// A root whose pruned-byte budget ran out (walked.prunedIncomplete) is
	// skipped for both of those reasons at once: hiddenDirs may itself be
	// silently missing part of what the walk actually saw past that point,
	// the same doubt a partial hiddenDirs carries on a truncated walk — and
	// removeVanished does not run at all once this is set (see its own call
	// site below), so the rows a ReasonDirectoryRenamed finding would
	// protect here are already safe without it.
	//
	// renameFindings is declared here, outside the block, so it can still
	// be concatenated into this run's report below even though everything
	// that fills it is scoped to the block that needs walked.hiddenDirs.
	var renameFindings []finding
	if len(walked.hiddenDirs) > 0 && !walked.truncated && !walked.prunedIncomplete {
		// activeDirs marks every directory the walk found some live
		// evidence under — a file, a finding, a retained path, or a
		// subtree it could not finish looking at — so that a rename check
		// never runs against a directory that plainly still has content
		// under its own name. Ancestors only, the same shape
		// underSkippedSubtree already walks: a live path three levels down
		// proves its parent and its parent's parent are still there, not
		// that the leaf path itself is a directory. Upward-closed as a
		// consequence: marking every ancestor of one live path means that
		// if a directory is active, every one of its own ancestors is
		// active too.
		activeDirs := make(map[string]struct{}, len(walked.files))
		markActiveAncestors := func(relPath string) {
			for i := strings.LastIndexByte(relPath, '/'); i >= 0; i = strings.LastIndexByte(relPath, '/') {
				relPath = relPath[:i]
				activeDirs[relPath] = struct{}{}
			}
		}
		for _, f := range walked.files {
			markActiveAncestors(f.relPath)
		}
		for _, f := range walked.findings {
			markActiveAncestors(f.path)
		}
		for _, p := range walked.retained {
			markActiveAncestors(p)
		}
		for _, p := range walked.skipped {
			markActiveAncestors(p)
		}
		// For each indexed row, walk its ancestor chain from its immediate
		// parent upward, deepest first, until one of three things ends the
		// search. An active ancestor ends it with nothing found: activeDirs'
		// own upward closure means every ancestor above it is active too,
		// so nothing further up this chain could ever match either. A
		// prefix already in skippedSet for an unrelated reason — from
		// walked.skipped, populated above, or from one this loop itself
		// already protected — ends it the same way, left alone rather than
		// reattributed to this mechanism, which is what renamedDirs' count
		// promises to report. Otherwise an inactive ancestor with no
		// dot-prefixed sibling is not a rename either, by the same "absence
		// alone proves nothing" reasoning as above — deletion one level up
		// looks identical to this loop — so the search climbs past it: a
		// live series proves the series folder itself is not a rename,
		// while one season inside it can still be one of its own. Only a
		// match ends the search with something found: everything below a
		// protected prefix is already covered by underSkippedSubtree's own
		// prefix matching, so climbing further once one is found would only
		// repeat work already settled.
		//
		// renamedDirs is kept separate from skippedSet rather than counted
		// off it directly, so the WARN below reports this mechanism alone.
		// Keyed by directory, not counted per row: one renamed folder can
		// carry however many rows the index holds under it, and the WARN
		// reports directories, not rows.
		renamedDirs := make(map[string]struct{})
		for _, stored := range index.files {
			for path := stored.RelativePath; ; {
				i := strings.LastIndexByte(path, '/')
				if i < 0 {
					// Either the top of the chain was reached with nothing
					// protecting it, or this was a bare top-level file to
					// begin with — a file has no "under itself" for a
					// rename to hide anything behind, so it is left to the
					// existing, unrelated handling for a hidden file: read
					// as gone, removed, matching the accepted behaviour
					// isHidden's own doc already documents for that case.
					break
				}
				path = path[:i]
				if _, active := activeDirs[path]; active {
					break
				}
				// Prefix-matched rather than a bare skippedSet[path] lookup:
				// walkResult.skipped's one partial-batch case (see its own
				// doc) can leave a hiddenDirs entry below a skipped prefix
				// — some of a directory's own contents were enumerated
				// before its handle failed — and an exact lookup would
				// climb past that prefix and reattribute the entry to this
				// mechanism. It also fires for a prefix an earlier row
				// already protected in this very loop, not only for one
				// from walked.skipped — skippedSet grows a few lines below,
				// inside this same range over index.files. Breaking is
				// safe either way: the match catches path itself and
				// everything already protected above it.
				if underSkippedSubtree(path, skippedSet) {
					break
				}
				if _, renamed := walked.hiddenDirs[dotSibling(path)]; renamed {
					skippedSet[path] = struct{}{}
					renamedDirs[path] = struct{}{}
					break
				}
			}
		}
		// Logged once, in aggregate, the same treatment skipSubtree's own
		// two skip reasons get: without this, a library indexed by a
		// household that dot-renamed every top-level folder in it would
		// report Status.State: completed, FilesRemoved: 0 and an empty
		// unmatched report — indistinguishable from "nothing changed" until
		// a title fails to play. The set behind this pass is bounded by how
		// many directories the index already has rows under, not by
		// anything on the share, so there is no flood here for one line per
		// root to avoid. A ReasonDirectoryRenamed finding is written below,
		// one per protected directory, for the same reason
		// ReasonSubtreeUnreadable and ReasonSubtreeTooDeep each get one: the
		// WARN reaches the add-on's own log, but the finding is what reaches
		// the household, through the report this scan writes.
		if len(renamedDirs) > 0 {
			s.logger.WarnContext(ctx, "one or more directories were protected as dot-renamed rather than reconciled as removed",
				"library", lib.Name, "protected", len(renamedDirs))
			renameFindings = make([]finding, 0, len(renamedDirs))
			for dir := range renamedDirs {
				renameFindings = append(renameFindings, finding{dir, ReasonDirectoryRenamed})
			}
		}
	}

	// True when at least one row this library already had is not accounted
	// for by anything this walk saw — not sitting under a subtree the walk
	// chose not to enumerate rather than one it looked at and found gone. The
	// loop only checks that, not presence, and is only ever consulted below
	// under summary.FilesSeen == 0 — which is what makes that safe rather
	// than a shortcut that happens to work today: FilesSeen == 0 means
	// walked.files and walked.retained are both empty, so applyProbes'
	// present set (built later, from those two) is necessarily empty too,
	// and "not present" already holds for every row without needing to
	// compute it here. Moving this check to run where FilesSeen could be
	// nonzero, or reusing it outside the guard below, would need present
	// added back into the condition.
	emptyRootRisk := false
	for _, stored := range index.files {
		if !underSkippedSubtree(stored.RelativePath, skippedSet) {
			emptyRootRisk = true
			break
		}
	}

	// FilesSeen counts indexed extensions only, so a root that walked cleanly but
	// holds nothing this server plays is refused here too, not just an empty one.
	if summary.FilesSeen == 0 && len(index.files) > 0 && !walked.truncated && emptyRootRisk {
		if !mode.allowEmptyRoot {
			// The walk succeeded and found nothing where the index says there
			// was something. On this deployment that is far likelier to be a
			// mount that has not come back than a library somebody emptied, and
			// reconciling it would delete every row under the root and cascade
			// through every title. AllowEmptyRoot on the request is how an
			// operator says the root really is empty.
			//
			// Gated on !walked.truncated: a root whose entire budget went to
			// findings before it ever reached an indexed file — a huge
			// unplayable dump sorting ahead of the real media — also has
			// FilesSeen == 0, and is not empty at all. Reading that as an
			// empty root would refuse a scan this package can otherwise
			// complete.
			//
			// walked.prunedIncomplete is deliberately not a fourth gate here,
			// unlike at the removal pass below: that walk still ran to its own
			// end, so FilesSeen == 0 is a complete count rather than a cut one.
			//
			// Gated on emptyRootRisk rather than on walked.skipped being
			// non-empty, deliberately: a root whose ENTIRE indexed content
			// sits behind one skipped subtree should reach this branch with
			// emptyRootRisk false and proceed normally, since nothing outside
			// that subtree is at risk and removeVanished protects the subtree
			// itself. But a skip anywhere in the root is not a blanket excuse
			// — a root with ten indexed files, one skipped subtree that
			// covers none of them, and a mount hiccup that hid the other ten
			// must still be refused here, or the ten genuinely-still-there
			// files are deleted on the strength of an unrelated directory a
			// few mkdir calls away from anyone who can write to the share.
			// See emptyRootRisk's own definition above.
			//
			// Fires before removeVanished ever runs, so nothing has been
			// deleted yet; see rootUntouchedError. index.files is already in
			// hand, so untouched spares this root's untitled frames too.
			return summary, nil, untouched(produced, index.files, errRootEmptied)
		}
		// Logged before anything is deleted rather than after, so that a run
		// interrupted partway through the removal still left the record of what
		// it was doing. A warning on a run that succeeds, because this is the
		// one thing a later scan cannot put back: the rows go, the titles go
		// with them, and the progress that pointed at those titles is stranded.
		//
		// walked.prunedIncomplete does not join the guard above — this branch
		// is about whether to refuse the scan, and a spent prune budget never
		// makes FilesSeen untrustworthy (see the guard's own comment) — but it
		// does change what this WARN would be claiming: the switch below skips
		// removeVanished for exactly this reason, so nothing is actually
		// emptied this run even though the request allowed it. Naming that
		// here keeps the log honest about what happens next rather than
		// requiring an operator to cross-reference ReasonPruneBudgetExhausted
		// in the report to find out.
		if walked.prunedIncomplete {
			s.logger.WarnContext(ctx, "a library root that walked to nothing also spent its pruned-byte budget; the request's allowance to empty it will not take effect until a scan reconciles cleanly",
				"library", lib.Name, "files", len(index.files))
		} else {
			s.logger.WarnContext(ctx, "emptying a library root that walked to nothing, as the request allowed",
				"library", lib.Name, "files", len(index.files))
		}
	}

	targets := make([]walkedFile, 0, len(walked.files))
	for _, found := range walked.files {
		stored, known := index.byPath[found.relPath]
		if !known || needsProbe(stored, found, mode.full) {
			targets = append(targets, found)
		}
	}

	probes, err := s.probeAll(ctx, lib.Path, targets)
	if err != nil {
		// Every probe runs read-only; every database write happens afterwards
		// in applyProbes, which an error here means was never reached. See
		// rootUntouchedError. index.files is already in hand, so untouched
		// spares this root's untitled frames too.
		return summary, nil, untouched(produced, index.files, err)
	}

	current, present, probeFindings, err := s.applyProbes(ctx, lib, walked, index, probes, &summary)
	if err != nil {
		// applyProbes is the first pass in this function that writes
		// (MediaFiles().Upsert), so from here down a failure can have left
		// rows behind and is never wrapped in rootUntouchedError.
		return summary, nil, err
	}

	// A truncated walk is not proof that anything past its cut has left the
	// mount — it never got far enough to look. Reconciling it anyway would
	// read every unvisited file as vanished and delete its row, stranding
	// the title and the progress recorded against it, in the exact shape
	// the empty-root guard above exists to prevent for a different cause.
	// The rest of this pass still runs: what the walk did see is still
	// indexed, only nothing is concluded about what it did not.
	// prune, at the end of reconcileSeries, still runs and stays correct only
	// because of this skip: rows past the cut keep the episodes that hang off
	// them, so no season below the cut is left looking empty.
	//
	// walked.skipped is passed regardless of walked.truncated: an unreadable
	// or over-deep interior directory is not a whole-root truncation, so it
	// does not gate the removal pass the way the two whole-root bounds do —
	// removeVanished still runs for the rest of an otherwise-untruncated root,
	// it just leaves the skipped subtree's own rows alone within that pass.
	//
	// walked.prunedIncomplete is a third thing that skips this pass entirely,
	// alongside walked.truncated, for a reason distinct from either: once
	// maxPrunedBytes ran out mid-walk, skippedSet itself may be silently
	// missing some of what the walk actually pruned past that point (see
	// walkResult.prunedIncomplete's own doc), so a row that is genuinely
	// still there under an unprotected prune would otherwise read as vanished
	// and be deleted, stranding its title's row and the progress recorded
	// against it exactly as a truncated walk's naive reconciliation would.
	// There is no way to tell, from skippedSet alone, which rows are actually
	// affected without keeping the very unbounded record maxPrunedBytes
	// exists to avoid, so this pass is skipped for the whole root rather than
	// risk it — the same coarse, whole-root response walked.truncated already
	// gets, and one ReasonPruneBudgetExhausted finding records why, unless
	// walked.truncated already recorded the identical consequence under
	// ReasonWalkTruncated.
	var removed []library.MediaFile
	var pruneFindings []finding
	switch {
	case walked.truncated:
		// ReasonWalkTruncated, appended above by the walk itself, already
		// says nothing was removed this run.
		// INVARIANT: this case stays first. The two flags are not exclusive —
		// truncate sets both — and the order is what keeps pruneFindings empty
		// whenever ReasonWalkTruncated was already written for the same run.
	case walked.prunedIncomplete:
		pruneFindings = append(pruneFindings, finding{reason: ReasonPruneBudgetExhausted})
	default:
		removed, err = s.removeVanished(ctx, index, present, skippedSet, &summary)
		if err != nil {
			return summary, nil, err
		}
	}

	// Spares the cached frame of every row this pass left standing without
	// confirming anything about it — under a skipped subtree, only ever
	// retained, or (on a truncated walk) simply past where the walk got to —
	// the same rows removeVanished already declines to delete. Order against
	// the thumbnailAll/produced update below does not matter: both only ever
	// add to produced.
	//
	// index.files is deliberately the pre-removal snapshot removeVanished's own
	// doc forbids reading as current — removed is what accounts for the difference.
	protectSurvivors(produced, index.files, current, removed)

	// After the removal so that a file which has gone is not extracted for, and
	// before the titles because they are what write the identifiers it returns.
	// It runs over every file still present rather than only the ones this scan
	// probed: a library indexed by a build before thumbnails existed has
	// unchanged rows and an empty cache, and so has one whose extraction failed
	// last run or whose images somebody deleted. None of those is ever a probe
	// target, so tying the two together would make a backfill cost a full
	// re-probe of the library over SMB.
	images := s.thumbnailAll(ctx, lib, current)
	// Recorded for the sweep, which runs once every root is done. A frame is
	// extracted for every indexed file, but only one that parses into a title
	// gets a row to name it — so without this the sweep would collect the
	// frame of every file it could not place, and the next scan would extract it
	// again, for ever. The set only ever protects more than the rows do.
	for _, id := range images {
		produced[id] = struct{}{}
	}

	var parseFindings []finding
	if lib.Type == library.TypeSeries {
		// Only this branch takes the incompleteness signals — walked.truncated
		// and skippedSet — since no movie rule reads another file, so a partial
		// file list cannot change how one is numbered.
		//
		// INVARIANT: skippedSet is complete by here — the dot-rename loop above
		// is its last writer, so a prefix added after this call would never
		// reach the numbering it exists to protect.
		parseFindings, err = s.reconcileSeries(ctx, lib, current, removed, walked.truncated, skippedSet, index, images, &summary)
	} else {
		parseFindings, err = s.reconcileMovies(ctx, lib, current, index, images)
	}
	if err != nil {
		return summary, nil, err
	}

	// The accumulation order is what the deduplication below preserves: a file
	// that failed to be read and also failed to parse is reported as unreadable,
	// which is the more actionable of the two. renameFindings cannot collide
	// with the other three, but not simply because it carries a directory's
	// path — ReasonSubtreeUnreadable, ReasonSubtreeTooDeep and
	// ReasonSeriesFolderTruncated do too. It is that the loop which builds it
	// breaks on a path already in walked.skipped, and on a path with any live
	// evidence under it, before it is ever added to renamedDirs — the first
	// rules out both subtree reasons, the second the series-folder one, since
	// a folder that handed files to the parser this run is active.
	// pruneFindings is pathless, like walked.findings' own ReasonWalkTruncated —
	// the two can never both be non-empty for the same run, since the switch
	// above only ever populates pruneFindings when walked.truncated is false.
	// dedupeFindings' path-keyed dedup is first-wins on an empty path, so a
	// pathless ReasonPathNotRelative already queued ahead of it in
	// walked.findings (walkRoot's own vanishingly-unreachable fallback; see
	// skipSubtree's doc) would still win over it — accepted on the same
	// "unreachable in practice" grounds that fallback is already accepted on,
	// not because the two are known never to coincide.
	findings := slices.Concat(walked.findings, probeFindings, parseFindings, renameFindings, pruneFindings)
	unmatched := attribute(lib.ID, time.Now(), dedupeFindings(findings))

	if err := s.db.UnmatchedFiles().ReplaceForLibrary(ctx, lib.ID, unmatched); err != nil {
		return summary, nil, err
	}
	return summary, unmatched, nil
}

// untouched spares this root's already-cached, untitled frames on files'
// behalf and returns its failure wrapped in rootUntouchedError, so a wrap
// site can never do one without the other. It is this package's only route
// to constructing a rootUntouchedError; protectIndexed is not meant to be
// called any other way.
//
// The two used to be a comment above a bare &rootUntouchedError{err} at each
// site, which is exactly the shape a fourth wrap point could be added under
// without the protection — silently reopening the gap #201's fix closed.
// Requiring files here instead makes that easy to get wrong loudly rather
// than silently: a wrap site with nothing to protect by has to say so by
// skipping this function, not by forgetting a line next to it.
func untouched(produced map[string]struct{}, files []library.MediaFile, err error) error {
	protectIndexed(produced, files)
	return &rootUntouchedError{err}
}

// protectIndexed derives the cached-frame identifier of every file in files
// and adds it to produced, so a root that fails before thumbnailAll ever runs
// for it still spares whatever a prior scan cached for those files.
//
// referenced, read fresh from the database at sweep time, already spares any
// frame a movie, series or episode row names — that half needs nothing here,
// since none of those rows changes on the paths that call this. What
// referenced does not cover is a frame for a file that is indexed but parsed
// into no title: thumbnailAll's own comment on produced is why those survive
// an ordinary successful scan, and a root this function is called for never
// reaches thumbnailAll to repeat that. Without this, such a frame is
// collected the next time the sweep runs and re-extracted, at a full ffmpeg
// cost, the next time this root scans cleanly — a cost a share writer could
// otherwise force on demand by toggling the root between reconciling and
// failing untouched. See rootUntouchedError.
//
// Takes the files rather than a whole rootIndex on purpose: this is the one
// thing every caller needs, and untouched's own walk-failure caller reads it
// with a plain MediaFiles().ListByLibrary rather than loadRoot's full read —
// a series root's season and episode queries have nothing to do with
// protecting a frame, and a failure in one of them must not turn a root that
// wrote nothing into one this run cannot untangle.
//
// Deriving the identifier here rather than reading it off a row is the same
// move thumbnailAll makes and for the same reason: it is computable from a
// row this pass already holds, without opening anything, so protecting a
// frame costs a hash and a map insert rather than a stat or a read.
// thumbnailID is the one place that derivation runs, precisely so this and
// thumbnailAll cannot drift from each other and protect a name nothing on
// disk uses, silently.
//
// Every file gets an entry whether or not it ever had a frame cached, since
// nothing here stats the cache directory — harmless, because produced only
// ever spares an id, never requires one to exist.
func protectIndexed(produced map[string]struct{}, files []library.MediaFile) {
	for _, file := range files {
		produced[thumbnailID(file)] = struct{}{}
	}
}

// protectSurvivors adds the cached-frame identifier of every row files holds
// that this pass neither confirmed present in current nor deleted in removed,
// to produced — the survivors removeVanished already declines to delete
// without also declining to protect their frame.
//
// A row reaches here for exactly the reasons removeVanished itself already
// reasons about: it is under a skipped subtree, which removeVanished leaves
// standing without confirming anything about it; the walk retained its path
// without ever handing it to applyProbes, so it is present but still missing
// from current; or scanRoot skipped the removal pass for the whole root — a
// truncated walk, or one whose pruned-byte budget ran out — in which case
// removeVanished never even ran and every row current does not carry forward
// is, by the same argument, one this pass concluded nothing about. All three
// are the same
// shape from here: a row current does not name and removed does not account
// for. removed is taken as an explicit parameter, rather than inferred, so a
// row that genuinely vanished this run is never swept up by "not in current"
// alone — that row must still lose its frame.
//
// Without this, a file that is indexed but parsed into no title — the one
// case referenced does not cover, since nothing ever names it in a row — has
// its frame collected by the very next sweep the moment it survives a scan
// only this way, even though nothing about the file changed. The next clean
// scan of the same root then pays a full, serial ffmpeg extraction for it.
//
// Called for every root that gets as far as the removal pass, not only a
// failed one — and unconditionally, including the two roots where that pass
// is skipped entirely, a truncated walk and an exhausted pruned-byte budget,
// which are the cases that need it most: nothing was deleted there, so
// nothing was accounted for there either.
// protectIndexed alone only ever covers a root that failed before getting
// this far, and a successful root still has files thumbnailAll never sees
// this run.
func protectSurvivors(
	produced map[string]struct{},
	files []library.MediaFile,
	current map[string]library.MediaFile,
	removed []library.MediaFile,
) {
	gone := make(map[string]struct{}, len(removed))
	for _, file := range removed {
		gone[file.RelativePath] = struct{}{}
	}
	for _, file := range files {
		if _, kept := current[file.RelativePath]; kept {
			continue
		}
		if _, deleted := gone[file.RelativePath]; deleted {
			continue
		}
		produced[thumbnailID(file)] = struct{}{}
	}
}

// loadRoot reads what the index already holds for a root, before anything is
// written to it.
//
// Every table it reads comes back in one query however large the root is,
// which is what stops change detection from becoming a lookup per file or per
// series: a series root costs four queries — files, series, seasons and
// episodes, each listed by library and grouped in Go — and a movie root two,
// however many titles or files either of them holds.
func (s *Scanner) loadRoot(ctx context.Context, lib library.Library) (rootIndex, error) {
	files, err := s.db.MediaFiles().ListByLibrary(ctx, lib.ID)
	if err != nil {
		return rootIndex{}, err
	}

	index := rootIndex{
		files:  files,
		byPath: make(map[string]library.MediaFile, len(files)),
	}
	for _, file := range files {
		index.byPath[file.RelativePath] = file
	}

	if lib.Type != library.TypeSeries {
		movies, err := s.db.Movies().List(ctx, lib.ID)
		if err != nil {
			return rootIndex{}, err
		}
		index.movies = make(map[string]library.Movie, len(movies))
		for _, movie := range movies {
			index.movies[movie.MediaFileID] = movie
		}
		return index, nil
	}

	all, err := s.db.Series().List(ctx, lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	index.series = make(map[string]library.Series, len(all))
	for _, series := range all {
		index.series[series.FolderName] = series
	}

	seasons, err := s.db.Seasons().ListByLibrary(ctx, lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	// INVARIANT: a missing outer key means "no seasons", never "no such series"
	// — upsertSeason's chained lookup tolerates it, an outer check would not.
	index.seasons = make(map[string]map[int]library.Season, len(all))
	for _, season := range seasons {
		byNumber, ok := index.seasons[season.SeriesID]
		if !ok {
			byNumber = make(map[int]library.Season)
			index.seasons[season.SeriesID] = byNumber
		}
		byNumber[season.Number] = season
	}

	episodes, err := s.db.Episodes().ListByLibrary(ctx, lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	index.episodes = make(map[string]library.Episode, len(episodes))
	for _, episode := range episodes {
		index.episodes[episode.MediaFileID] = episode
	}
	return index, nil
}

// applyProbes writes the media_file rows the probe pass produced and works out
// which paths are still on the mount.
//
// It returns the rows every path the scan will build a title from now has, the
// set of paths that count as present, and the report entries the probes
// produced. A file that was not probed at all is the ordinary case on a rescan:
// its stored row is carried forward untouched, which is what "nearly free"
// means — no write, no timestamp moved, no identifier re-minted.
//
// The present set is built out of what the walk actually saw — the files it
// statted and the paths it retained — so a path below a subtree the walk
// skipped is deliberately not in it, along with everything else that was never
// enumerated. Absence from present is therefore not a claim that a file has
// gone, and present is not the whole account of what is on the mount:
// removeVanished is given scanRoot's skippedSet separately and leaves those
// rows standing. Any later reader of this set owes the same allowance,
// because taking it as complete would delete every title behind one
// unreadable directory.
func (s *Scanner) applyProbes(
	ctx context.Context,
	lib library.Library,
	walked walkResult,
	index rootIndex,
	probes map[string]probeResult,
	summary *LibrarySummary,
) (map[string]library.MediaFile, presentPaths, []finding, error) {
	current := make(map[string]library.MediaFile, len(walked.files))
	present := make(presentPaths, len(walked.files)+len(walked.retained))
	var findings []finding

	// A file the walk could not stat is still a file that is there. Marking it
	// present is what stops a permission blip from deleting the title.
	for _, relPath := range walked.retained {
		present[relPath] = struct{}{}
	}

	for _, found := range walked.files {
		stored, known := index.byPath[found.relPath]

		result, probed := probes[found.relPath]
		if !probed {
			// INVARIANT: not probed implies already known, so stored is a real
			// row rather than a zero value. Every path the index has not seen
			// goes into targets, and probeAll returns a map only when it got
			// through all of them — it errors rather than returning a partial
			// one. A zero value reaching here would become an episode with no
			// file to play from.
			present[found.relPath] = struct{}{}
			current[found.relPath] = stored
			continue
		}

		if result.reason != "" {
			findings = append(findings, finding{found.relPath, result.reason})
		}
		if result.present {
			present[found.relPath] = struct{}{}
		}

		if !result.indexed {
			// The probe failed in a way that says nothing about the file, so
			// whatever the index already holds for it stands. A file with no row
			// yet simply has no title this time round.
			if known && result.present {
				current[found.relPath] = stored
			}
			continue
		}

		saved, err := s.db.MediaFiles().Upsert(ctx, mediaFileFrom(lib.ID, found, result.info, time.Now()))
		if err != nil {
			return nil, nil, nil, err
		}
		current[found.relPath] = saved

		if known {
			summary.FilesUpdated++
		} else {
			summary.FilesAdded++
		}
	}
	return current, present, findings, nil
}

// removeVanished deletes the index entry of every file the walk did not find,
// and returns the rows it deleted.
//
// Deleting the media_file row is the whole of the removal: the schema cascades
// from it to the movie or episode that played from it, in one statement, with no
// reconciliation pass to get wrong. The rows are walked in path order so that
// two scans of the same change log the same sequence.
//
// The whole root's vanished rows go in a single DeleteMany, so the removal is
// all-or-nothing: either every one of them is gone by the time this returns,
// or none is and the error comes back with no rows at all. Nothing downstream
// has to reason about a root emptied partway, and the returned slice never
// accounts for fewer deletions than actually happened.
//
// It is also where rootIndex's snapshot stops being a description of the index:
// nothing below this point may consult index.files expecting it to be current,
// with one deliberate exception. protectSurvivors reads it anyway, immediately
// after this call, precisely to name what the snapshot no longer describes —
// it is only correct because the rows deleted are returned here rather than
// left for it to guess, so it can tell a survivor from a deletion. Any pass
// added below that deletes a media_file row without appending it to what this
// function returns silently breaks that: protectSurvivors reads that row as a
// survivor and pins its frame against this run's sweep, with nothing in a log
// to say why. The next scan loads a snapshot the row has left, so the frame is
// collected then rather than never — a sweep deferred rather than a cache that
// grows for ever, which is exactly why nobody would notice it.
//
// The rows come back because the caller cannot reconstruct them afterwards: the
// series that lost an episode has to be stamped as changed, and by then the
// episode row that named it is gone.
//
// skipped is scanRoot's skippedSet, shared with the emptyRootRisk check
// above it rather than rebuilt here: a row under one of those prefixes is
// left standing rather than deleted, whether or not this scan is truncated
// overall. It carries two kinds of entry, for two different reasons a row
// under them is left standing. Most come from walkResult.skipped: nothing
// below one of those paths was confirmed still there or confirmed gone by
// the walk's end (see walkResult.skipped for the one case where part of it
// was enumerated before the failure that skipped the rest), so a row under
// one is not a row the walk found absent — it is a row the walk never
// finished looking for — and reading that as vanished would delete every
// title an unreadable or over-deep interior directory happens to hold, on
// the strength of a permission bit or a directory's own depth rather than
// anything about the files themselves. The rest come from scanRoot's own
// dot-rename check: the opposite basis, positive evidence that the
// directory is still there under a different, dot-prefixed name, rather
// than the walk simply never having finished with it.
//
// It must not be called for a root whose walk was truncated or whose
// pruned-byte budget ran out. Its whole judgement — absent from present, not
// under a skipped prefix, therefore gone — holds only against a complete
// account of what was never looked at, and both of those leave one that is
// incomplete with nothing to say where. scanRoot discharges that by skipping
// this pass for those roots rather than by passing a flag in, so the
// obligation lives at the call site: calling it anyway deletes rows for files
// that are still on the mount, and their titles' playback progress with them,
// which is the one thing this package cannot put back.
func (s *Scanner) removeVanished(
	ctx context.Context,
	index rootIndex,
	present presentPaths,
	skipped skippedPrefixes,
	summary *LibrarySummary,
) ([]library.MediaFile, error) {
	var removed []library.MediaFile

	for _, stored := range index.files {
		if _, still := present[stored.RelativePath]; still {
			continue
		}
		if underSkippedSubtree(stored.RelativePath, skipped) {
			continue
		}
		removed = append(removed, stored)
	}

	ids := make([]string, len(removed))
	for i, stored := range removed {
		ids[i] = stored.ID
	}
	if err := s.db.MediaFiles().DeleteMany(ctx, ids); err != nil {
		return nil, err
	}
	// Counted and returned only once the batch commits: a caller reading
	// removed treats every entry as gone, and protectSurvivors in particular
	// stops pinning a row's cached frame on the strength of it appearing here.
	summary.FilesRemoved += len(removed)
	return removed, nil
}

// underSkippedSubtree reports whether path falls under one of the walk's
// skipped subtree prefixes, given as a set scanRoot builds once and shares
// across the passes that must not read a skipped path's absence as a
// deletion, rather than a fresh one per row or per caller.
//
// A path segment match, not a bare string prefix: a skipped "Foo/Bar" must
// not protect "Foo/Barn.mp4", which a bare strings.HasPrefix would let
// through, since "Foo/Barn.mp4" is not actually below "Foo/Bar" on disk. The
// match walks path's own ancestor directories instead of scanning skipped —
// "a/b/c/d.mp4" checks "a/b/c", then "a/b", then "a" against the set, each a
// single lookup — which is what makes it a segment match without needing a
// separator character spliced onto every candidate. path is already
// slash-separated and cleaned by relativeTo, the same precondition present's
// lookup one line above already relies on, so splitting on "/" needs no
// further normalising.
//
// Bounded by nesting depth rather than by how many subtrees were skipped: one
// lookup per path segment, however large skipped is. For a path this build's
// own walk produced that is at most maxWalkDepth; a row from before that bound
// existed could in principle nest deeper, so the true worst case is the
// deepest path ever indexed, not the constant — still linear in that path's
// own depth either way, never in len(skipped).
func underSkippedSubtree(path string, skipped skippedPrefixes) bool {
	if len(skipped) == 0 {
		return false
	}
	if _, ok := skipped[path]; ok {
		// A file's own relative path can never equal a skipped directory's in
		// practice — the two can't share a path on disk — but the check costs
		// one lookup and removes any need to rely on that holding.
		return true
	}
	for i := strings.LastIndexByte(path, '/'); i >= 0; i = strings.LastIndexByte(path, '/') {
		path = path[:i]
		if _, ok := skipped[path]; ok {
			return true
		}
	}
	return false
}

// dotSibling returns the relative path a dot-rename of dirPath's own last
// segment would leave behind — the exact string scanRoot looks up in
// walked.hiddenDirs to tell a rename from a deletion.
//
// Only the last segment gains the dot: "Serien/Dark" becomes "Serien/.Dark",
// not ".Serien/.Dark" with every segment prefixed, because a rename only
// ever touches the one directory being renamed, never its ancestors. A path
// with no separator at all is a root's own direct child and gains its dot at
// the front instead: "Kino" becomes ".Kino". dirPath is already relative and
// slash-separated, the same precondition underSkippedSubtree's own callers
// rely on, so no further normalising is needed here either — and no segment
// of it is ever itself dot-prefixed, since the walk never enumerates
// anything below a hidden directory, so the result is never a double dot.
func dotSibling(dirPath string) string {
	if i := strings.LastIndexByte(dirPath, '/'); i >= 0 {
		return dirPath[:i+1] + "." + dirPath[i+1:]
	}
	return "." + dirPath
}

// mediaFileFrom builds the row for a file that has just been probed.
//
// media.Info mirrors the probe-derived half of library.MediaFile field for
// field, so this is a copy rather than a conversion. ProbedAt is the one value
// that is not in the Info: it is this package's clock, which is why internal/media
// has none.
func mediaFileFrom(libraryID string, found walkedFile, info media.Info, at time.Time) library.MediaFile {
	return library.MediaFile{
		LibraryID:         libraryID,
		RelativePath:      found.relPath,
		SizeBytes:         found.size,
		ModTime:           found.modTime,
		Container:         info.Container,
		VideoCodec:        info.VideoCodec,
		AudioCodec:        info.AudioCodec,
		DurationSeconds:   info.DurationSeconds,
		Width:             info.Width,
		Height:            info.Height,
		PixFmt:            info.PixFmt,
		BitsPerRawSample:  info.BitsPerRawSample,
		VideoStreamIndex:  info.VideoStreamIndex,
		BitrateBps:        info.BitrateBps,
		Faststart:         info.Faststart,
		Playable:          info.Playable,
		PlayabilityReason: info.PlayabilityReason,
		ProbedAt:          &at,
	}
}

// dedupeFindings reduces a run's findings for one root to one entry per path,
// ordered by path.
//
// Both halves are load-bearing rather than tidy. unmatched_file is unique on
// (library_id, path), and three of the reasons are reported with an empty
// path — a path that is not relative, a walk that stopped at its own bound,
// and a root whose pruned-byte budget cost it its removal pass — so two such
// entries under one root would collide inside ReplaceForLibrary's
// single transaction and take the whole root's report down with them. And a
// stable order is what makes two scans of an unchanged library produce the
// same report, which is the only way a household can tell that nothing
// changed.
//
// The first reason for a path wins, so the caller's accumulation order is the
// precedence. Which settles the empty-path case above: the walk can only record
// a non-relative path before it stops at its bound, never after, so on the
// vanishingly rare root that produced both it is the truncation notice that is
// dropped and the non-relative path that is reported. scanRoot appends its own
// pruned-budget notice last of all, so that one loses to either of them; the
// two truncation-shaped notices never meet each other, since scanRoot writes
// the pruned-budget one only for a walk that was not truncated. Only the
// report line ever goes missing. What the root's reconciliation turns on is
// carried by walkResult.truncated and walkResult.prunedIncomplete — the flags
// scanRoot reads to skip the removal pass — never by which of the pathless
// entries survived here.
func dedupeFindings(findings []finding) []finding {
	seen := make(map[string]struct{}, len(findings))
	unique := make([]finding, 0, len(findings))

	for _, item := range findings {
		if _, already := seen[item.path]; already {
			continue
		}
		seen[item.path] = struct{}{}
		unique = append(unique, item)
	}

	slices.SortFunc(unique, func(a, b finding) int { return cmp.Compare(a.path, b.path) })
	return unique
}

// attribute turns findings into the rows the index stores, adding the root they
// were found under and the time the scan saw them.
func attribute(libraryID string, seenAt time.Time, findings []finding) []library.UnmatchedFile {
	files := make([]library.UnmatchedFile, 0, len(findings))
	for _, item := range findings {
		// A copy per row rather than one shared address: a caller writing
		// through one entry's LibraryID would otherwise move every entry's.
		root := libraryID
		files = append(files, library.UnmatchedFile{
			LibraryID: &root,
			Path:      item.path,
			Reason:    item.reason,
			SeenAt:    seenAt,
		})
	}
	return files
}

// samePtr reports whether two optional values agree, counting absence as a
// value. A year the filename stopped carrying is a change worth writing, and
// comparing the pointers themselves would call every rescan a change.
func samePtr[T comparable](a, b *T) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	}
	return *a == *b
}

// rootFailure renders why a root could not be scanned, naming the library
// rather than its mount point.
//
// The contract requires that no message it serves carries an absolute
// filesystem path, and Status.Error is served. The configured name is what
// identifies a root in the add-on's own options form, so it is both safe and
// the more useful of the two.
func rootFailure(lib library.Library, err error) string {
	switch {
	case errors.Is(err, errRootUnreadable):
		return fmt.Sprintf("library root unreachable: %s", lib.Name)
	case errors.Is(err, errRootEmptied):
		// Names the flag as a client spells it, because this sentence is where
		// an operator whose habit was "run a full scan" finds out that habit no
		// longer reaches this and what does.
		return fmt.Sprintf("library root is empty but was not at the last scan, so nothing "+
			"was removed; scan it again with allowEmptyRoot to confirm it really is "+
			"empty: %s", lib.Name)
	default:
		return fmt.Sprintf("the scan of %s could not be completed", lib.Name)
	}
}
