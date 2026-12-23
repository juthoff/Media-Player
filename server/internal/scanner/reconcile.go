package scanner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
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
// empty-root risk check, removeVanished and planSeries. Two different
// things populate it: walkResult.skipped, the subtrees walkRoot itself pruned
// rather than enumerated, and a directory's own path scanRoot adds after
// recognising it as a dot-rename rather than a deletion, from
// walkResult.hiddenDirs. underSkippedSubtree treats every entry the same
// regardless of which put it there, and planSeries reduces the same set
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
// silently partial one. planSeries takes the same flag directly,
// alongside this set, for the identical reason (#295): the top-level-segment
// reduction two paragraphs up can only ever answer for a prefix this set
// actually holds, never for the ones maxPrunedBytes ran out before recording.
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
	// movies are the root's films, keyed by the file they play from. Either
	// kind of root can hold them since #601, so every root loads them.
	// reconcileTitles deletes the entry of a file it drops as a skipped kind.
	movies map[string]library.Movie
	// series are the root's series, keyed by folder name — or by
	// naming.ShowKey for a series that exists only through its episodes'
	// tags — which is their natural key.
	series map[string]library.Series
	// seasons are the root's seasons, keyed by series identifier and then by
	// season number. A series with no seasons has no entry at all, not an
	// empty inner map, so an outer-key presence check reads as "has a
	// season", not as "series is known".
	seasons map[string]map[int]library.Season
	// episodes are the root's episodes, keyed by the file they play from.
	// reconcileTitles deletes an entry once a kind change or a skip has removed
	// its row, so the slot-holder pass never waits on an episode that is gone.
	episodes map[string]library.Episode
}

// rootPass is the state the passes of one root share during one scan: the
// root, what the scan was asked to do with it, and everything each pass
// settles for the ones after it, held in one value so that a pass takes it
// whole rather than each piece as its own parameter. The passes are its
// methods, and scanRoot calls them in order.
//
// scanRoot builds one per call, before the walk, and it lasts for that call:
// nothing keeps it once scanRoot returns, and no pass is shared between roots
// or scans.
//
// Every field is assigned by scanRoot and by nothing else, at most once, and
// before the first pass that reads it. scanner, lib, mode, produced and summary
// are set in the literal that builds the pass. Each of the others is set by one
// statement of scanRoot, from what the pass that produces it returned, in the
// order the fields are declared in; the field's own comment names the pass and
// the first pass to read it. No method assigns a field: a method returns what
// it produces and scanRoot stores it, so a field's value never changes under
// the methods that read it. A field whose assignment a root's scan does not
// reach keeps its zero value, and its comment says for which roots that is.
//
// What a method may write is what a field refers to, and each such object is
// the one every later reader of the field sees:
//
//   - protectRenamedDirs adds to skippedSet, and is its last writer.
//   - applyProbes and removeVanished count into summary, and reconcileSeries
//     sets its AmbiguousSeasons.
//   - removeVanished has plan cache the scopes it asked about and count the
//     rows it kept; reconcileTitles sets plan.lost; reconcileSeries has plan
//     record the lookalike collisions of its parses.
//   - reconcileTitles deletes from index.movies and index.episodes.
//   - protectSurvivors and convertSubtitles add to produced, as scanRoot
//     itself does for the thumbnails and, through untouched, for a root it
//     returns untouched. upsertSeason adds to it too, through covers.cover,
//     for each cover it finds or composes — on the scan's own goroutine,
//     inside reconcileTitles, when no worker is running.
//
// Everything else a field holds or refers to is read-only once assigned.
//
// Not safe for concurrent use: scanRoot and the methods run one after the
// other on one goroutine, and scanRoot assigns a field only between two
// passes. Two passes start workers, thumbnailAll and convertSubtitles, and
// each waits for every one of them before it returns, so no worker outlives
// the statement that started it. A worker reads scanner, lib and produced,
// none of which is assigned after the pass is built. The one thing a worker
// writes is the map produced refers to, in convertSubtitles, under that
// method's own mutex, which the method's own goroutine takes for the same map.
type rootPass struct {
	// scanner is the Scanner whose scan this is, set when the pass is built. A
	// pass reaches the database, the logger and the Scanner's own settings and
	// helpers through it.
	scanner *Scanner
	// lib is the root being reconciled, a copy of the one scanRoot was given,
	// set when the pass is built.
	lib library.Library
	// mode is what the scan was asked to do, set when the pass is built.
	// scanRoot reads allowEmptyRoot and full; discoverSubtitles reads full.
	mode scanMode
	// produced is the scan-wide set scanRoot was given, set when the pass is
	// built: the image identifier of every frame and the name of every
	// subtitle this root has in the caches, which the sweep spares. It
	// outlives the pass, and only ever grows.
	produced map[string]struct{}
	// summary is the root's summary, which scanRoot returns a copy of, set
	// when the pass is built. scanRoot sets its FilesSeen; applyProbes counts
	// its FilesAdded and FilesUpdated, removeVanished its FilesRemoved, and
	// reconcileSeries sets its AmbiguousSeasons.
	summary *LibrarySummary
	// walked is what walkRoot found under the root, assigned from its return.
	// loadRoot is the first pass to read it. scanRoot returns before any pass
	// reads it when the walk fails.
	walked walkResult
	// index is the snapshot loadRoot took of what the index held for the root
	// before this scan wrote anything, assigned from its return.
	// protectRenamedDirs is the first pass to read it. reconcileTitles deletes
	// from its movies and episodes, as those fields' own docs say.
	index rootIndex
	// skippedSet is the relative paths a row's presence is not judged
	// against, made by scanRoot from walked.skipped before protectRenamedDirs,
	// which is the first pass to read it and the only one to add to it.
	skippedSet skippedPrefixes
	// probes is what probeAll read from every file this scan probed, keyed by
	// relative path, assigned from its return. applyProbes is the first pass
	// to read it.
	probes map[string]probeResult
	// current is the media_file row of every walked file the scan will build
	// a title from, keyed by relative path, assigned from applyProbes' return.
	// routeFiles is the first pass to read it.
	current map[string]library.MediaFile
	// present is the relative paths that count as still on the mount,
	// assigned from applyProbes' return in the same statement as current.
	// removeVanished is the first pass to read it; on a root whose removal
	// pass scanRoot skips, protectSurvivors is.
	present presentPaths
	// routes is current split by what each file becomes, assigned from
	// routeFiles' return. planSeries is the first pass to read it, and
	// thumbnailAll, through indexed, on a root scanRoot plans no series for.
	routes routedFiles
	// plan is the root's series plan, assigned from planSeries' return.
	// removeVanished is the first pass to read it, and reconcileTitles on a
	// root whose removal pass scanRoot skips. Nil for a movie root with no
	// episode to write and no series indexed, for which scanRoot does not
	// call planSeries; removeVanished, reconcileTitles and scanRoot's own
	// reads of it all take a nil plan.
	plan *seriesPlan
	// removed is the rows the removal pass tombstoned this scan, in path
	// order, assigned from removeVanished's return. reconcileSeries is the
	// only pass to read it. Nil when the pass tombstoned none, and for a root
	// whose walk was truncated or spent its pruned-byte budget, for which
	// scanRoot does not call removeVanished.
	removed []library.MediaFile
	// survivors is every row of index.files the removal pass left standing,
	// assigned from removeVanished's return in the same statement as removed.
	// For a root whose walk was truncated or spent its pruned-byte budget
	// scanRoot assigns it index.files itself instead. protectSurvivors is the
	// only pass to read it.
	survivors []library.MediaFile
	// reapable is removeVanished's set of media_file rows this walk confirmed
	// gone, keyed by identifier, assigned from its return in the same
	// statement as removed. writeEpisodes is the only pass to read it. Nil
	// for a root with no plan, and for a root whose walk was truncated or
	// spent its pruned-byte budget.
	reapable map[string]struct{}
	// indexed is every file that becomes a title, films and episodes
	// together, keyed by relative path: routes.indexed(), assigned by scanRoot
	// after protectSurvivors. thumbnailAll is the first pass to read it.
	indexed map[string]library.MediaFile
	// images is the thumbnails this scan cached, keyed by media file
	// identifier, assigned from thumbnailAll's return. reconcileTitles is the
	// first pass to read it.
	images map[string]string
	// covers is the root's season, series and film posters, assigned from
	// openCovers' return. reconcileTitles is the only pass to read it, through
	// upsertSeries, upsertSeason and reconcileMovies. Nil when the scan cannot
	// say which posters exist, which keeps every stored cover.
	covers *covers
	// desc is what the root's sidecars said, assigned from readSidecars'
	// return. reconcileTitles is the first pass to read it. Nil for a root
	// with no sidecars at all.
	desc *descriptions
}

// scanRoot walks one root and reconciles it into the index.
//
// It builds the root's rootPass first and then runs the passes in order, each
// a method of that pass but the walk and the probes, storing what a pass
// returns on the pass in the statement that calls it; rootPass has the rule
// for which statement assigns which field.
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
//     itself: planSeries reads walked.truncated, which so reaches every
//     parse of a series folder below it, because the cut is lexical while a
//     season is numeric — it can take a whole season out of what the parser
//     sees, and a season the parser never saw is not one the seasons that did
//     arrive may have their numbering chained off. skippedSet, built below,
//     is read alongside it for the same reason: a season pruned by the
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
//     the safe direction when the doubt is about what was pruned. The same
//     flag also reaches planSeries, alongside walked.truncated, and for
//     the identical reason: skippedSet's own account of what this budget cost
//     it is exactly as incomplete as the removal pass's, so a season pruned
//     after the budget ran out cannot be trusted to have left a trace there
//     either, and every series folder's parse withholds its anchor-chain
//     root-wide on the flag directly rather than on skippedSet's silence
//     (#295). See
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
//   - Each indexed file is routed by the media kind it embeds, routeFiles
//     settling once whether it becomes a film, an episode or nothing (#601),
//     so every pass below reads one answer.
//   - The series plan is built once the probe pass has settled what is
//     indexed and before the removal pass, by planSeries: how the episode
//     files group into series folders or shows, which folders are capped or withheld
//     as lookalikes, and which parses are truncated. Before the removal pass
//     because that pass asks the plan whether a vanished row backs an episode
//     inside a series folder, season or slot this scan withheld for a
//     lookalike name, and keeps it if so (#443); built once because
//     reconcileSeries then parses every folder from the same plan, so the
//     withheld scopes the removal pass judged by are the ones the titles are
//     written under. A movie root with no series to write or prune has no
//     plan.
//   - The removal pass runs before the titles are written, so that a file this
//     scan found gone is already settled by the time anything below claims a
//     slot. Since #98 the pass tombstones rather than deletes, and a
//     tombstoned episode row goes on holding episode_number_unique
//     (season_id, episode_number), so settling the file no longer frees its
//     slot by itself. What the pass hands on instead is reapable: the rows
//     this complete walk confirmed gone, which writeEpisodes reaps early
//     when a present file stalls on the slot one of them holds — so a file
//     that moved to a new path while keeping its number takes its slot back
//     in the same scan rather than being reported ReasonEpisodeSlotHeld until
//     MediaFileRepo.ReapTombstoned's retention window ran out (#375, ADR
//     0013). That fix depends on this order: reconcileSeries run first would
//     have no reapable set to consult. A root that skips the pass leaves
//     reconcileSeries a nil one, and its tombstoned holders keep their slots.
//   - Thumbnails are extracted after the removal and before the titles. After,
//     so that no frame is grabbed from a file that has gone; before, because the
//     title rows are what carry the identifiers the extraction produces.
//   - Sidecars are read after the removal and before the titles, by
//     readSidecars. After, so that a sidecar beside a file that has gone is an
//     orphan rather than text for a row about to be deleted; before, because
//     the title passes are what write each description onto its row. Read on
//     every scan, and never a finding or a failed root (#583).
//   - The titles are written by reconcileTitles, whose doc has the order that
//     moves a file whose kind changed from its old title to its new one.
//   - Subtitle sidecars are recorded after the titles, by discoverSubtitles:
//     after the removal pass on the descriptions' reasoning, and after the
//     titles so that a fault writing sidecar_subtitle, which holds no title,
//     cannot cost the root its titles (#606).
//   - Subtitle tracks are converted to WebVTT after that, by
//     convertSubtitles, so the sidecar rows it reads are this scan's and the
//     track rows are applyProbes' (#607).
//   - The unmatched set is written last, in one transaction, so that a root
//     which failed anywhere above leaves the previous scan's report intact
//     rather than a half-erased one.
//
// produced collects the image identifier of every frame this root has in the
// cache — the ones extracted this run, the ones already there that it found,
// and the ones protectSurvivors spares on behalf of a file this run left
// unconfirmed rather than looked at — and the name of every subtitle this root
// converted or found cached, for the scan-wide sweep to spare. It is
// filled rather than returned because it is scan-wide state that no single
// root owns, and because a root that fails part way through has still put
// real files on disk that the sweep must not treat as orphans.
//
// The collisions it returns map the Path of every lookalike row in the
// unmatched it returns — the escaped Path, as stored — to the group that row
// collided with, so the scan report can admit or drop each group whole at its
// cap (#458); the caller hands both to Report.addUnmatched together. They are
// nil for a root with no plan, for a root with no lookalikes, and on every error
// return. A key can also name a row that dedupeFindings kept under another,
// earlier reason; addUnmatched groups only rows in tierLookalike, so such a
// key groups nothing.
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
// happened — as does a key fault anywhere, since it means a frame went
// unprotected (see untouched). scanAll is what reads the distinction, and
// only for whether the scan-wide sweep still runs — the run itself is
// reported failed either way.
func (s *Scanner) scanRoot(
	ctx context.Context,
	lib library.Library,
	mode scanMode,
	produced map[string]struct{},
) (LibrarySummary, []library.UnmatchedFile, map[string]naming.Collision, error) {
	// The root's state for every pass below. From here on the body reads the
	// root, the mode and produced off it, and stores each pass's product on it
	// in the statement that calls the pass; rootPass has the rule.
	rp := &rootPass{
		scanner:  s,
		lib:      lib,
		mode:     mode,
		produced: produced,
		summary:  &LibrarySummary{LibraryID: lib.ID, Name: lib.Name, Type: lib.Type},
	}

	var err error
	rp.walked, err = s.walkRoot(ctx, rp.lib)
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
		files, listErr := s.db.MediaFiles().ListByLibrary(ctx, rp.lib.ID)
		if listErr == nil {
			return *rp.summary, nil, nil, untouched(s.imageIDKey, rp.produced, files, err)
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
			"library", rp.lib.Name, "error", listErr)
		return *rp.summary, nil, nil, err
	}
	// Retained entries count too: a file the walk could not stat is still a file
	// on the mount, and the empty-root guard below turns on this being zero.
	rp.summary.FilesSeen = len(rp.walked.files) + len(rp.walked.retained)

	// Ahead of loadRoot's own count and byte checks, not gated behind this
	// scan's own completeness the way removeVanished is. Reaping acts only on a
	// deleted_at this root's own prior, already-vetted scans committed —
	// nothing about whether *this* walk was truncated bears on whether a row
	// tombstoned a month ago is still owed a resurrection window — so
	// deferring it to the completeness-gated switch below, as a first cut of
	// this change did, meant MeasureByLibrary's count (unfiltered on
	// deleted_at, since loadRoot has to see what it is about to read) could
	// hold a root above maxIndexedFiles on tombstones alone, loadRoot would
	// refuse the read every scan needs to reach that switch, and the reap that
	// would relieve it would never run: the one thing meant to bound the
	// count could not be reached because the count was already too high. Run
	// first, the ceiling is measured against what a scan can still resurrect
	// rather than against everything this root has ever tombstoned. The same
	// holds for maxIndexedBytes: its path-byte sum is just as unfiltered, so
	// tombstoned paths alone could hold a root over the byte bound too (#524).
	// This age reap only relieves tombstones past mediaFileReapAfter; younger
	// ones that still hold a root over either bound are loadRoot's own early
	// reap to take (#376, ADR 0014).
	//
	// Running first also means a file this very walk is about to find present
	// can still lose to the reap if its tombstone happens to be old enough: the
	// row is gone before applyProbes' resurrection pass below ever sees its
	// path again, so it comes back as a freshly-minted row rather than a
	// resurrected one. ADR 0011 accepts this as the cost of the retention
	// window closing mid-scan, not a bug in the ordering here.
	if reaped, err := s.db.MediaFiles().ReapTombstoned(ctx, rp.lib.ID, time.Now().Add(-mediaFileReapAfter)); err != nil {
		return *rp.summary, nil, nil, err
	} else if reaped > 0 {
		s.logger.InfoContext(ctx, "reaped tombstoned files", "library", rp.lib.ID, "count", reaped)
	}

	// INVARIANT: taken before removeVanished deletes anything. reconcileSeries
	// maps a removed file back to the series it belonged to through this
	// snapshot, and after the removal that mapping exists nowhere else.
	rp.index, err = rp.loadRoot(ctx)
	if err != nil {
		// The read that would tell protectIndexed what to spare is exactly
		// what failed, so there is nothing to protect by. Left unwrapped:
		// blocking, on the same reasoning as the walk's own failed-index case
		// above.
		return *rp.summary, nil, nil, err
	}

	// Built once and shared with removeVanished and planSeries below,
	// rather than checked by walked.skipped being merely non-empty: an
	// unrelated skip elsewhere in the root must never be read as covering for
	// content the walk genuinely failed to find. See emptyRootRisk immediately
	// below for why this distinction is load-bearing rather than cosmetic.
	rp.skippedSet = make(skippedPrefixes, len(rp.walked.skipped))
	for _, prefix := range rp.walked.skipped {
		rp.skippedSet[prefix] = struct{}{}
	}

	// A second source for skippedSet, folded in before it is used below: an
	// indexed directory, at any depth, a dot-rename has moved out from under
	// its own name. protectRenamedDirs adds each one it recognises to
	// skippedSet and returns a finding naming it, which joins this run's
	// report below; its own doc has what tells a rename from a deletion and
	// the walks it decides nothing on.
	renameFindings := rp.protectRenamedDirs(ctx)

	// emptyRootRisk is true when at least one row this library already had is
	// not accounted for by anything this walk saw — not sitting under a
	// subtree the walk chose not to enumerate rather than one it looked at and
	// found gone. The loop only checks that, not presence, and is only ever
	// consulted below under summary.FilesSeen == 0 — which is what makes that safe rather
	// than a shortcut that happens to work today: FilesSeen == 0 means
	// walked.files and walked.retained are both empty, so applyProbes'
	// present set (built later, from those two) is necessarily empty too,
	// and "not present" already holds for every row without needing to
	// compute it here. Moving this check to run where FilesSeen could be
	// nonzero, or reusing it outside the guard below, would need present
	// added back into the condition.
	//
	// Tombstoned rows are skipped here: they are not live titles a mount
	// coming back would resurrect the appearance of, so a root every one of
	// whose rows is already tombstoned carries no risk this guard exists to
	// catch, and reading it as risk would re-trip this refusal on every
	// ordinary scan of a root an operator already confirmed empty once with
	// AllowEmptyRoot, for as long as those rows sit out their reap window.
	//
	// atRisk counts those rows rather than stopping at the first, because the
	// warning below reports it: they are the rows removeVanished would
	// tombstone, less any a scope withheld for a lookalike name keeps (#443),
	// so it is an upper bound on what goes. len(index.files), which still
	// holds tombstones from earlier scans, overstated it outright (#564).
	// emptyRootRisk is the same answer as a yes or no.
	atRisk := 0
	for _, stored := range rp.index.files {
		if stored.DeletedAt == nil && !underSkippedSubtree(stored.RelativePath, rp.skippedSet) {
			atRisk++
		}
	}
	emptyRootRisk := atRisk > 0

	// FilesSeen counts indexed extensions only, so a root that walked cleanly but
	// holds nothing this server plays is refused here too, not just an empty one.
	if rp.summary.FilesSeen == 0 && !rp.walked.truncated && emptyRootRisk {
		if !rp.mode.allowEmptyRoot {
			// The walk succeeded and found nothing where the index says there
			// was something. On this deployment that is far likelier to be a
			// mount that has not come back than a library somebody emptied, and
			// reconciling it would tombstone every row under the root, and the
			// reap once the retention window passes, or sooner under ADR 0013
			// or 0014, would cascade through every title. AllowEmptyRoot on the
			// request is how an operator says the root really is empty.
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
			return *rp.summary, nil, nil, untouched(s.imageIDKey, rp.produced, rp.index.files, errRootEmptied)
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
		if rp.walked.prunedIncomplete {
			s.logger.WarnContext(ctx, "a library root that walked to nothing also spent its pruned-byte budget; the request's allowance to empty it will not take effect until a scan reconciles cleanly",
				"library", rp.lib.Name, "files", atRisk)
		} else {
			s.logger.WarnContext(ctx, "emptying a library root that walked to nothing, as the request allowed",
				"library", rp.lib.Name, "files", atRisk)
		}
	}

	targets := make([]walkedFile, 0, len(rp.walked.files))
	for _, found := range rp.walked.files {
		stored, known := rp.index.byPath[found.relPath]
		if !known || needsProbe(stored, found, rp.mode.full) {
			targets = append(targets, found)
		}
	}

	rp.probes, err = s.probeAll(ctx, rp.lib.Path, targets)
	if err != nil {
		// Every probe runs read-only; every database write happens afterwards
		// in applyProbes, which an error here means was never reached. See
		// rootUntouchedError. index.files is already in hand, so untouched
		// spares this root's untitled frames too.
		return *rp.summary, nil, nil, untouched(s.imageIDKey, rp.produced, rp.index.files, err)
	}

	var probeFindings []finding
	rp.current, rp.present, probeFindings, err = rp.applyProbes(ctx)
	if err != nil {
		// applyProbes is the first pass in this function that writes
		// (MediaFiles().UpsertMany), so from here down a failure can have
		// left rows behind and is never wrapped in rootUntouchedError.
		return *rp.summary, nil, nil, err
	}

	// Each file's embedded media kind decides what it becomes, the root's type
	// only the default for a file that names none (#601). Settled once here, so
	// every pass below reads the same answer.
	rp.routes = rp.routeFiles(ctx)

	// The plan is built before the removal pass, because that pass asks it
	// which vanished rows sit in a series folder, season or episode slot this
	// scan withheld for a lookalike name, and keeps those (#443). It is built
	// for a series root always, and for a movie root that has an episode to
	// write or a series already indexed — the second so that a movie root
	// whose last TV-Show file changed kind still prunes the series it leaves
	// empty. An untagged movie root's plan stays nil, which holds nothing, so
	// it reconciles exactly as before #601. Only the plan takes the
	// incompleteness signals — walked.truncated, walked.prunedIncomplete and
	// skippedSet — since no movie rule reads another file, so a partial file
	// list cannot change how one is numbered.
	//
	// INVARIANT: skippedSet is complete by here — protectRenamedDirs above is
	// its last writer, so a prefix added after this call would never reach the
	// numbering it exists to protect. walked.prunedIncomplete travels alongside
	// it, for the gap skippedSet alone cannot cover once it runs out: see
	// planSeries' own doc for walked.truncated and walked.prunedIncomplete (#295).
	if rp.lib.Type == library.TypeSeries || len(rp.routes.episodes) > 0 || len(rp.index.series) > 0 {
		rp.plan = rp.planSeries()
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
	// walked.skipped counts regardless of walked.truncated: an unreadable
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
	//
	// survivors is what protectSurvivors below protects a frame for: every row
	// index.files holds minus whichever removeVanished deleted. removeVanished
	// computes both halves of that split together, and reapable with them in
	// the same call (see its own doc), so survivors is never reassembled from
	// index.files and removed — the two roots below that skip the removal pass
	// entirely hand it index.files verbatim instead, on the same reasoning:
	// nothing was deleted, so nothing needs partitioning out of it.
	//
	// removed and reapable stay nil for the two roots below that skip the
	// removal pass: nothing there is confirmed gone, so no series is stamped
	// for a lost episode and no tombstoned slot holder may be reaped early on
	// their account.
	var pruneFindings []finding
	switch {
	case rp.walked.truncated:
		// ReasonWalkTruncated, appended above by the walk itself, already
		// says nothing was removed this run.
		// INVARIANT: this case stays first. The two flags are not exclusive —
		// truncate sets both — and the order is what keeps pruneFindings empty
		// whenever ReasonWalkTruncated was already written for the same run.
		rp.survivors = rp.index.files
	case rp.walked.prunedIncomplete:
		pruneFindings = append(pruneFindings, finding{reason: ReasonPruneBudgetExhausted})
		rp.survivors = rp.index.files
	default:
		rp.removed, rp.survivors, rp.reapable, err = rp.removeVanished(ctx)
		if err != nil {
			return *rp.summary, nil, nil, err
		}
	}

	// Spares the cached frame of every row this pass left standing without
	// confirming anything about it — under a skipped subtree, only ever
	// retained, or (on a truncated walk or an exhausted pruned-byte budget)
	// simply past where a removal pass never ran at all — the same rows
	// removeVanished already declines to delete. Order against the
	// thumbnailAll/produced update below does not matter: both only ever add
	// to produced.
	//
	// survivors, not index.files: see removeVanished's own doc for why nothing
	// here reads index.files as current any more, or needs removed to
	// compensate for it.
	//
	// A key fault comes back bare, like every failure past applyProbes' first
	// write, which keeps the sweep off.
	if err := rp.protectSurvivors(); err != nil {
		return *rp.summary, nil, nil, err
	}

	// After the removal so that a file which has gone is not extracted for, and
	// before the titles because they are what write the identifiers it returns.
	// It runs over every file still present rather than only the ones this scan
	// probed: a library indexed by a build before thumbnails existed has
	// unchanged rows and an empty cache, and so has one whose extraction failed
	// last run or whose images somebody deleted. None of those is ever a probe
	// target, so tying the two together would make a backfill cost a full
	// re-probe of the library over SMB.
	//
	// A skipped file is left out, after protectSurvivors has seen it in current
	// and so declined to pin its frame: it has no title to show one, and the
	// sweep collects whatever an earlier scan cached for it.
	rp.indexed = rp.routes.indexed()
	rp.images, err = rp.thumbnailAll(ctx)
	if err != nil {
		// The partial images are not folded into produced: the only error is a key
		// fault, returned bare, so no sweep runs this scan for them to be spared from.
		return *rp.summary, nil, nil, err
	}
	// Recorded for the sweep, which runs once every root is done. A frame is
	// extracted for every indexed file, but only one that parses into a title
	// gets a row to name it — so without this the sweep would collect the
	// frame of every file it could not place, and the next scan would extract it
	// again, for ever. The set only ever protects more than the rows do.
	for _, id := range rp.images {
		rp.produced[id] = struct{}{}
	}

	// Before the titles, since a season asks for its cover as it is written,
	// and nothing is composed until one does — see covers. Closed when this
	// function returns, after every pass that could ask.
	rp.covers = rp.openCovers(ctx)
	defer rp.covers.close()

	// After the removal pass, so a sidecar whose file has gone is an orphan
	// rather than a description for a row about to be deleted, and before the
	// titles, which are what write it. Read every scan — see readSidecars for
	// the cost and the alternative it records.
	rp.desc = rp.readSidecars(ctx)

	parseFindings, err := rp.reconcileTitles(ctx)
	if err != nil {
		return *rp.summary, nil, nil, err
	}
	// Once every series and season has asked for its poster, the ones nothing
	// asked for are named (#86).
	rp.covers.reportUnmatched(ctx)

	// After the removal pass for the same reason as the sidecars, and after
	// the titles so that a fault writing this table, which holds no title,
	// cannot also cost the root its titles: the subtitle rows hang off media
	// files, and every file in indexed has had its id since applyProbes. An
	// unchanged root costs one read here and no write.
	if err := rp.discoverSubtitles(ctx); err != nil {
		return *rp.summary, nil, nil, err
	}

	// After the discovery pass, so the sidecar rows it converts are this
	// scan's, and after applyProbes for the same reason about the track rows.
	// Every name it converts or finds goes into produced, as every frame does
	// (#607).
	if err := rp.convertSubtitles(ctx); err != nil {
		return *rp.summary, nil, nil, err
	}

	// The accumulation order is what the deduplication below preserves: a file
	// that failed to be read and also failed to parse is reported as unreadable,
	// which is the more actionable of the two. renameFindings cannot collide
	// with the other four, but not simply because it carries a directory's
	// path — ReasonSubtreeUnreadable, ReasonSubtreeTooDeep,
	// ReasonSeriesFolderTruncated, ReasonEpisodeSlotHeldTruncated and
	// ReasonEpisodeSlotHeldRootTruncated do too. It is that the loop which
	// builds it breaks on a path already in walked.skipped, and on a path with
	// any live evidence under it, before it is ever added to renamedDirs — the
	// first rules out both subtree reasons, the second the series-folder one and
	// both slot-held aggregates, since all three are folder names
	// reconcileSeries only ever reaches by way of a folder that handed files to
	// naming.ParseSeries this run, which is active by the same argument.
	// That argument covers raw paths only, which is all it needs to: a live
	// folder whose name differs from a dot-renamed one only by a character the
	// eye would miss keeps its own entry, since dedupeFindings escapes that
	// character rather than removing it (#488, which closed #471's first route).
	//
	// parseFindings can still hold both a ReasonSeriesFolderTruncated and a
	// ReasonEpisodeSlotHeldTruncated finding for the same folder — its own cap
	// truncating the parse and its writeEpisodes call separately flooding past
	// maxEpisodeSlotHeldFindings are independent conditions, not mutually
	// exclusive ones. Left to dedupeFindings' own first-wins rule rather than
	// suppressed here: the folder still keeps whichever of the two entries
	// reconcileSeries appended first, ReasonSeriesFolderTruncated, so the loss
	// is the same one-report-entry-per-path bargain every other path
	// collision in this function already accepts, not a silent one. The same
	// holds for a ReasonEpisodeSlotHeldRootTruncated finding naming a folder
	// whose parse was also truncated; the per-root cap's WARN line still
	// records the overflow.
	//
	// A series keyed by show has no folder, so those three folder-level rows
	// name its first file instead (#601), and can share a path with that file's
	// own finding. The same first-wins bargain settles it: the file keeps one
	// entry, whichever was appended first. renameFindings cannot collide with
	// one either, since a file the walk found is live evidence under its own
	// directories.
	//
	// pruneFindings is pathless, like walked.findings' own ReasonWalkTruncated —
	// the two can never both be non-empty for the same run, since the switch
	// above only ever populates pruneFindings when walked.truncated is false.
	// dedupeFindings' path-keyed dedup is first-wins on an empty path, so a
	// pathless ReasonPathNotRelative already queued ahead of it in
	// walked.findings (walkRoot's own vanishingly-unreachable fallback; see
	// skipSubtree's doc) would still win over it — accepted on the same
	// "unreachable in practice" grounds that fallback is already accepted on,
	// not because the two are known never to coincide.
	findings := slices.Concat(rp.walked.findings, probeFindings, parseFindings, renameFindings, pruneFindings)
	unmatched := attribute(rp.lib.ID, time.Now(), dedupeFindings(findings, rp.plan.withheldFolders()))

	if err := s.db.UnmatchedFiles().ReplaceForLibrary(ctx, rp.lib.ID, unmatched); err != nil {
		return *rp.summary, nil, nil, err
	}
	return *rp.summary, unmatched, rp.plan.lookalikeCollisions(), nil
}

// protectRenamedDirs decides which indexed directories a dot-rename has moved
// out from under their own name, adds each one to skippedSet so that nothing
// reading the set takes its rows for vanished, and returns one
// ReasonDirectoryRenamed finding per directory it protected.
//
// It decides from three things, all held by the pass and none read from the
// mount or the database: index.files, the rows the index holds for the root,
// tombstoned ones included; the live evidence the walk left — walked.files,
// walked.findings, walked.retained and walked.skipped, each of which marks
// every directory above it as still there; and walked.hiddenDirs, the
// dot-prefixed directories the walk pruned. For each row it climbs the row's
// ancestor directories, deepest first, and stops at the first one that has
// live evidence under it, that skippedSet already holds or holds a prefix of,
// or whose dotSibling — the same name, dot-prefixed, in the same place — is
// in walked.hiddenDirs. Only the last of the three protects, and it protects
// that one directory: a renamed directory further up the same chain is not
// reached by that row.
//
// skippedSet is the only thing of the pass it writes, and it only ever adds
// to it: every prefix scanRoot put there from walked.skipped is left in
// place, and a directory under one of them is left to that prefix rather than
// counted here. walked and index are read and never changed. One WARN is
// logged per call that protected anything, carrying lib.Name and the number
// of directories; a call that protected nothing logs nothing.
//
// It leaves alone, without a finding: a row lying directly in the root, which
// has no directory to climb; a directory with live evidence under it, and
// every directory above that one; a directory already under a skippedSet
// prefix, whether scanRoot or an earlier row of this call put it there; and a
// directory that is absent with no dot-prefixed sibling, which stays for the
// removal pass to reap as an ordinary deletion. It decides
// nothing at all, returning nil with skippedSet as it found it, when
// walked.hiddenDirs is empty, when walked.truncated is set, or when
// walked.prunedIncomplete is set.
//
// The findings come back in map order, one per protected directory with the
// directory's own relative path, and nil — not an empty slice — when nothing
// was protected.
func (rp *rootPass) protectRenamedDirs(ctx context.Context) []finding {
	// A second source for skippedSet, folded in before scanRoot uses it: an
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
	// skippedSet's three consumers in scanRoot decides anything on one —
	// planSeries, the third, already reads walked.truncated, which subsumes the
	// set — so building against a partial hiddenDirs would still buy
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
	// site in scanRoot), so the rows a ReasonDirectoryRenamed finding would
	// protect here are already safe without it.
	//
	// renameFindings stays nil, and is returned so, when the guard skips the
	// block: everything that fills it is scoped to the block that needs
	// walked.hiddenDirs.
	var renameFindings []finding
	if len(rp.walked.hiddenDirs) > 0 && !rp.walked.truncated && !rp.walked.prunedIncomplete {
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
		activeDirs := make(map[string]struct{}, len(rp.walked.files))
		markActiveAncestors := func(relPath string) {
			for dir := range ancestorDirs(relPath) {
				activeDirs[dir] = struct{}{}
			}
		}
		for _, f := range rp.walked.files {
			markActiveAncestors(f.relPath)
		}
		for _, f := range rp.walked.findings {
			markActiveAncestors(f.path)
		}
		for _, p := range rp.walked.retained {
			markActiveAncestors(p)
		}
		for _, p := range rp.walked.skipped {
			markActiveAncestors(p)
		}
		// For each indexed row, walk its ancestor chain from its immediate
		// parent upward, deepest first, until one of three things ends the
		// search. An active ancestor ends it with nothing found: activeDirs'
		// own upward closure means every ancestor above it is active too,
		// so nothing further up this chain could ever match either. A
		// prefix already in skippedSet for an unrelated reason — from
		// walked.skipped, put there by scanRoot, or from one this loop itself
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
		for _, stored := range rp.index.files {
			// The range runs out with no break when either the top of the
			// chain was reached with nothing protecting it, or this was a
			// bare top-level file to begin with — a file has no "under
			// itself" for a rename to hide anything behind, so it is left to
			// the existing, unrelated handling for a hidden file: read as
			// gone, removed, matching the accepted behaviour isHidden's own
			// doc already documents for that case.
			for path := range ancestorDirs(stored.RelativePath) {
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
				if underSkippedSubtree(path, rp.skippedSet) {
					break
				}
				if _, renamed := rp.walked.hiddenDirs[dotSibling(path)]; renamed {
					rp.skippedSet[path] = struct{}{}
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
			rp.scanner.logger.WarnContext(ctx, "one or more directories were protected as dot-renamed rather than reconciled as removed",
				"library", rp.lib.Name, "protected", len(renamedDirs))
			renameFindings = make([]finding, 0, len(renamedDirs))
			for dir := range renamedDirs {
				renameFindings = append(renameFindings, finding{dir, ReasonDirectoryRenamed})
			}
		}
	}
	return renameFindings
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
//
// The wrap is a promise that files' frames are in produced, so it is withheld
// when protectIndexed could not keep it: err comes back joined with that
// failure and bare, which scanAll reads as blocking and so never sweeps the
// frames nothing protected. Unreachable after New, which refuses any key
// protectIndexed would.
func untouched(key []byte, produced map[string]struct{}, files []library.MediaFile, err error) error {
	if protectErr := protectIndexed(key, produced, files); protectErr != nil {
		return errors.Join(err, protectErr)
	}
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
//
// A tombstoned file is skipped (#374): an earlier scan already confirmed it
// gone, and ImageRepo.ReferencedIDs no longer speaks for its title's frame
// either, so protecting it here would keep that frame — and the getImage id
// naming it — alive until ReapTombstoned, which is the very window #374 closes.
//
// It returns thumbnailID's error, at the first file, and the caller must then
// keep the sweep from running: a key fault fails every file alike, so nothing
// past that point would have been protected either.
func protectIndexed(key []byte, produced map[string]struct{}, files []library.MediaFile) error {
	for _, file := range files {
		if file.DeletedAt != nil {
			continue
		}
		id, err := thumbnailID(key, file)
		if err != nil {
			return err
		}
		produced[id] = struct{}{}
	}
	return nil
}

// protectSurvivors adds the cached-frame identifier of every row survivors
// holds that this pass did not confirm present in current, to produced — the
// rows removeVanished already declines to delete without also declining to
// protect their frame.
//
// survivors is never a stale snapshot this function has to correct for.
// removeVanished's own doc describes how: it partitions index.files into
// removed and survivors in the same pass, so survivors already excludes
// every row this run actually deleted, by construction rather than by this
// function subtracting one set from another. Before #289 this took files —
// index.files itself, the pre-removal snapshot — and a removed slice to
// subtract from it; that convention is gone along with the risk it carried,
// that a second deleting pass added between removeVanished and this call
// could update one without the other and leave a deleted row looking like a
// survivor here. For a root whose removal pass never ran at all — a
// truncated walk, or one whose pruned-byte budget ran out — scanRoot assigns
// index.files itself to survivors: nothing was deleted, so nothing needed
// partitioning out of it, and every row is a survivor by the same argument.
//
// A row reaches here for one of three underlying reasons, all folded into
// survivors by the time this function sees it: it sat under a skipped
// subtree, which removeVanished leaves standing without confirming anything
// about it; the walk retained its path without ever handing it to
// applyProbes, so it is present but still missing from current; or the whole
// root's removal pass was skipped, in which case every row current does not
// carry forward is, by the same argument, one this pass concluded nothing
// about. All three leave a row in survivors without also leaving it in
// current — the one condition this function actually tests.
//
// Without this, a file that is indexed but parsed into no title — the one
// case referenced does not cover, since nothing ever names it in a row — has
// its frame collected by the very next sweep the moment it survives a scan
// only this way, even though nothing about the file changed. The next clean
// scan of the same root then pays a full, serial ffmpeg extraction for it.
//
// Called for every root that gets as far as building a survivors list, not
// only a failed one — and unconditionally, including the two roots where the
// removal pass is skipped entirely, a truncated walk and an exhausted
// pruned-byte budget, which are the cases that need it most: nothing was
// deleted there, so nothing was accounted for there either.
// protectIndexed alone only ever covers a root that failed before getting
// this far, and a successful root still has files thumbnailAll never sees
// this run.
//
// A survivor tombstoned by an earlier scan and still not in present is
// skipped (#374), for protectIndexed's reason: its absence was confirmed
// already, and nothing about this pass revisits that. present is asked rather
// than DeletedAt alone because a walked.retained path that this pass
// resurrected through ClearTombstones still carries index.files' stale
// DeletedAt here and is never in current (see applyProbes), yet it is very
// much present — a frame for such a file with no title would otherwise be
// swept and re-extracted. On a truncated walk a file that came back past the
// cut is not in present either, so its tombstone is skipped too; that costs
// one extraction once a walk reaches it, never a frame a live row names.
//
// It returns thumbnailID's error, at the first file, for the reason
// protectIndexed does: a survivor whose frame went unprotected is one the
// sweep would delete, so the caller fails the root rather than carry on.
//
// Of the Scanner it reads the image identifier key and nothing else.
func (rp *rootPass) protectSurvivors() error {
	for _, file := range rp.survivors {
		if _, kept := rp.current[file.RelativePath]; kept {
			continue
		}
		if _, back := rp.present[file.RelativePath]; file.DeletedAt != nil && !back {
			continue
		}
		id, err := thumbnailID(rp.scanner.imageIDKey, file)
		if err != nil {
			return err
		}
		rp.produced[id] = struct{}{}
	}
	return nil
}

// maxIndexedFiles bounds how many media_file rows loadRoot will read for one
// root. Tied to maxWalkedFiles by definition rather than reasoned
// independently, the same way maxPrunedBytes is tied to maxWalkedBytes — see
// that constant's own doc — and for a reason specific to this one:
// maxWalkedFiles' own memory accounting prices reconcile.go's rootIndex as
// one of the three live copies a saturated root holds at once, on the
// assumption that what the index already has is the same order of magnitude
// as what one walk visits. Before #233 that assumption held only by
// observation — nothing stopped the index outgrowing it, since removeVanished
// is the only thing that ever shrinks it and scanRoot skips that pass for
// exactly the roots most likely to grow it (see errRootIndexTooLarge). This
// constant is what makes the assumption true instead: past it, loadRoot
// refuses the read that would otherwise let a copy the walk's own arithmetic
// already prices grow unremarked past what that arithmetic assumes.
//
// An ordinary root never approaches it. media_file holds roughly one row per
// file worth indexing, which maxWalkedFiles already bounds for a single scan;
// removeVanished no longer shrinks the count the instant a file goes missing
// — it tombstones the row rather than deleting it (#98) — but
// MediaFileRepo.ReapTombstoned does, once mediaFileReapAfter has passed for a
// row nothing resurrected. Tombstones still inside that window count here as
// live rows do, since the read includes them, but they cannot keep a root
// over: loadRoot reaps just enough of the oldest ones to fit before it
// refuses (MediaFileRepo.ReapOldestTombstonedToFit, ADR 0014). So being
// refused at this bound still takes the same repeated, walk-level-truncated
// condition errRootIndexTooLarge's own doc describes, not an ordinary
// library's ordinary growth.
//
// The count alone does not bound loadRoot's memory, since each row's path can
// be kilobytes long; maxIndexedBytes is the byte half of the same bound.
const maxIndexedFiles = maxWalkedFiles

// maxIndexedBytes bounds how many bytes of relative path loadRoot will read
// for one root — rootIndex's own copy of every path, decoded fresh from SQLite
// rather than shared with the walk's (#524). Tied to maxWalkedBytes by
// definition, as maxIndexedFiles is to maxWalkedFiles: the walk charges each
// ordinary file's path at its escaped report width, never less than its raw
// bytes, so one walk can write at most this many bytes of new rows, and a
// root a single walk indexes in full never trips it. What can is the same as
// for the count: rows a repeatedly truncated walk never pruned. Tombstones
// count here exactly as they do against maxIndexedFiles, and the same early
// reap in loadRoot takes the oldest of them before this bound refuses a root.
// byPath's keys share their bytes with files, so the bytes are counted once.
const maxIndexedBytes = maxWalkedBytes

// mediaFileReapAfter is how long a tombstoned media_file row is kept before
// MediaFileRepo.ReapTombstoned removes it for good, firing the cascade
// removeVanished's own tombstone deliberately defers.
//
// Thirty days, chosen against what this project already designs around: a
// home NAS is legitimately offline for a firmware update, a house move, or a
// household on holiday with the server itself left running against an
// unreachable mount, and none of that is evidence the files are gone.
// removeVanished's own doc makes the identical argument for why an
// incomplete walk must not be read as removal; this is the same argument
// applied to how long an absence is given before it stops being provisional.
// Thirty days is long enough to absorb an ordinary interruption without
// being so long that a title genuinely deleted keeps occupying a row, and a
// stray tombstoned one, indefinitely — see docs/decisions/0011 for the
// alternatives this was weighed against, including why it is a constant here
// rather than a setting a household has no way to reason correctly about.
//
// An unexported constant rather than a config.Streaming-shaped field for the
// same reason maxWalkedFiles and maxIndexedFiles are: it bounds an internal
// mechanism, not a choice this project asks an operator to make.
const mediaFileReapAfter = 30 * 24 * time.Hour

// loadRoot reads what the index already holds for a root, before anything is
// written to it.
//
// The row count and the path bytes are checked first, in one
// MeasureByLibrary query answered from media_file_location_unique without
// materializing a row in Go, unlike everything below it. A root past maxIndexedFiles or
// maxIndexedBytes first gives up just enough of its oldest tombstones to fit
// both (ReapOldestTombstonedToFit, ADR 0014), so tombstones still inside the
// retention window cannot keep it refused on their own. Tombstones whose paths
// walked found present again are spared: this scan is about to resurrect
// them, so they are as good as live. If it is still past
// either bound after that, loadRoot logs which bound tripped and by how much,
// then stops there and returns errRootIndexTooLarge instead of reading
// anything else — see that sentinel's own doc for why the household-facing
// error carries neither, and the two bounds' for what each is tied to.
//
// Every table below those two checks comes back in one query however large
// the root is otherwise, which is what stops change detection from becoming a
// lookup per file or per series: every root costs five more queries — files,
// movies, series, seasons and episodes, each listed by library and grouped in
// Go — however many titles or files it holds under the two ceilings. A movie
// root paid two before #601, when it could hold no series; the three extra
// come back empty for an untagged one.
func (rp *rootPass) loadRoot(ctx context.Context) (rootIndex, error) {
	count, pathBytes, err := rp.scanner.db.MediaFiles().MeasureByLibrary(ctx, rp.lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	if count > maxIndexedFiles || pathBytes > maxIndexedBytes {
		// Tombstones still inside mediaFileReapAfter count against both bounds,
		// so give up the oldest of them before refusing (#376). The reap leaves a
		// root whose live rows alone are over untouched, and the recount, not the
		// reap's own arithmetic, is what the read below is bounded by. The set of
		// walked paths is built only here, on a root already over, rather than
		// on every scan for a check that almost never runs.
		//
		// The walk is the only evidence here, since probeAll runs after this read: a
		// walked path a probe later rules gone is spared too, erring toward keeping.
		walkedPaths := make(map[string]struct{}, len(rp.walked.files)+len(rp.walked.retained))
		for _, found := range rp.walked.files {
			walkedPaths[found.relPath] = struct{}{}
		}
		for _, relPath := range rp.walked.retained {
			walkedPaths[relPath] = struct{}{}
		}
		spare := func(relativePath string) bool {
			_, ok := walkedPaths[relativePath]
			return ok
		}
		reaped, err := rp.scanner.db.MediaFiles().ReapOldestTombstonedToFit(ctx, rp.lib.ID, maxIndexedFiles, maxIndexedBytes, spare)
		if err != nil {
			return rootIndex{}, err
		}
		if reaped > 0 {
			// Worded for the operator who has to tell ordinary churn from someone
			// filling the share to push a household's tombstones out early: either
			// way, these files lost the rest of their thirty days to come back.
			// rows and pathBytes are the figures before the reap; the recount follows.
			rp.scanner.logger.WarnContext(ctx, "reaped tombstoned files before their retention window ran out, to bring a library root's index within what one scan will read",
				"library", rp.lib.ID, "reaped", reaped, "rows", count, "maxRows", maxIndexedFiles,
				"pathBytes", pathBytes, "maxPathBytes", maxIndexedBytes)
			if count, pathBytes, err = rp.scanner.db.MediaFiles().MeasureByLibrary(ctx, rp.lib.ID); err != nil {
				return rootIndex{}, err
			}
		}
	}
	if count > maxIndexedFiles {
		rp.scanner.logger.WarnContext(ctx, "refusing to read a library root's index: it holds more rows than one scan will read",
			"library", rp.lib.ID, "rows", count, "maxRows", maxIndexedFiles)
		return rootIndex{}, errRootIndexTooLarge
	}
	if pathBytes > maxIndexedBytes {
		// Logged with the row count too: pruning a byte trip back means finding
		// the few rows with very long paths, not trimming rows at random.
		rp.scanner.logger.WarnContext(ctx, "refusing to read a library root's index: its paths run to more bytes than one scan will read",
			"library", rp.lib.ID, "rows", count, "pathBytes", pathBytes, "maxPathBytes", maxIndexedBytes)
		return rootIndex{}, errRootIndexTooLarge
	}

	files, err := rp.scanner.db.MediaFiles().ListByLibrary(ctx, rp.lib.ID)
	if err != nil {
		return rootIndex{}, err
	}

	index := rootIndex{
		files:  files,
		byPath: keyBy(files, func(file library.MediaFile) string { return file.RelativePath }),
	}

	// Both kinds for every root, whatever its type: a file's embedded media
	// kind can make a film of a series root's file and an episode of a movie
	// root's, and a file that changes kind between scans has to be found under
	// the kind it was (#601).
	movies, err := rp.scanner.db.Movies().ListIncludingTombstoned(ctx, rp.lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	index.movies = keyBy(movies, func(movie library.Movie) string { return movie.MediaFileID })

	all, err := rp.scanner.db.Series().ListIncludingTombstoned(ctx, rp.lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	index.series = keyBy(all, func(series library.Series) string { return series.FolderName })

	// ListByLibraryLean, not ListByLibrary: upsertSeason, the only consumer of
	// index.seasons, never reads library.Season.EpisodeCount, so there is
	// nothing here to pay seasonColumns' correlated episode_count subquery for
	// (#320).
	seasons, err := rp.scanner.db.Seasons().ListByLibraryLean(ctx, rp.lib.ID)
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

	episodes, err := rp.scanner.db.Episodes().ListByLibraryIncludingTombstoned(ctx, rp.lib.ID)
	if err != nil {
		return rootIndex{}, err
	}
	index.episodes = keyBy(episodes, func(episode library.Episode) string { return episode.MediaFileID })
	return index, nil
}

// keyBy returns values as a map from the key keyOf gives each one to that
// value, sized for all of them. Two values with the same key leave the later
// one in the map, and no values at all give an empty map rather than a nil
// one.
func keyBy[K comparable, V any](values []V, keyOf func(V) K) map[K]V {
	byKey := make(map[K]V, len(values))
	for _, value := range values {
		byKey[keyOf(value)] = value
	}
	return byKey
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
// removeVanished reads the pass's skippedSet beside it and leaves those
// rows standing. Any later reader of this set owes the same allowance,
// because taking it as complete would delete every title behind one
// unreadable directory.
//
// Every probed-and-indexed file is collected as the loop over walked.files
// goes rather than written on the spot, and the whole set goes to
// MediaFiles().UpsertMany in one call once the loop ends — the same
// collect-then-write-once shape removeVanished's DeleteMany call already uses,
// so a rescan that re-probes a root's worth of files commits once rather than
// once per file.
func (rp *rootPass) applyProbes(ctx context.Context) (map[string]library.MediaFile, presentPaths, []finding, error) {
	current := make(map[string]library.MediaFile, len(rp.walked.files))
	present := make(presentPaths, len(rp.walked.files)+len(rp.walked.retained))
	var findings []finding

	// pending collects this pass' rows for the single UpsertMany call below,
	// and pendingKnown — index-aligned with pending — is whether each one
	// already had a stored row, which decides whether it counts toward
	// summary.FilesAdded or summary.FilesUpdated once the batch comes back.
	// Both are declared here rather than built inline in the batch step below,
	// so the loop that fills them and the loop that reads them are visibly the
	// same shape DeleteMany's caller uses for removed.
	var pending []library.MediaFile
	var pendingKnown []bool
	// now is one instant for the whole pass rather than one read per file, the
	// same reasoning MediaFileRepo.UpsertMany's own now documents: a batch's
	// rows share one probed timestamp instead of spreading across the loop's
	// own wall time.
	now := time.Now()

	// A file the walk could not stat is still a file that is there. Marking it
	// present is what stops a permission blip from deleting the title.
	for _, relPath := range rp.walked.retained {
		present[relPath] = struct{}{}
	}

	for _, found := range rp.walked.files {
		stored, known := rp.index.byPath[found.relPath]

		result, probed := rp.probes[found.relPath]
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

		pending = append(pending, mediaFileFrom(rp.lib.ID, found, result.info, now))
		pendingKnown = append(pendingKnown, known)
	}

	saved, err := rp.scanner.db.MediaFiles().UpsertMany(ctx, pending)
	if err != nil {
		return nil, nil, nil, err
	}
	for i, file := range saved {
		current[file.RelativePath] = file

		if pendingKnown[i] {
			rp.summary.FilesUpdated++
		} else {
			rp.summary.FilesAdded++
		}
	}

	// A present file whose stored row is still tombstoned needed no probe to
	// prove it is back. needsProbe only asks whether size or mtime changed, so
	// a file that returns byte-for-byte identical to what was last indexed
	// never enters targets above, upsertMediaFileOne's own deleted_at-clearing
	// write never runs for it, and the same is true of a targeted file whose
	// probe failed benignly (the !result.indexed branch above copies the old,
	// still-tombstoned stored row into current verbatim). Both leave
	// deleted_at set on a file the walk just confirmed present, which is
	// exactly the scenario #98 exists to fix, so this pass resurrects the
	// residue directly rather than depending on a probe that may never run.
	//
	// A third case reads from index.byPath rather than current: a path in
	// walked.retained is present (the loop above this one marks it so) but is
	// never probed and so never gets a current entry at all. Falling back to
	// the pre-walk snapshot is what stops a file the walk could see but not
	// lstat from staying tombstoned indefinitely — and, eventually, reaped —
	// on nothing worse than a permission blip, the same failure applyProbes'
	// own !probed branch above already protects a *known* file's row against.
	var toResurrect []string
	for relPath := range present {
		file, ok := current[relPath]
		if !ok {
			file, ok = rp.index.byPath[relPath]
		}
		if !ok || file.DeletedAt == nil {
			continue
		}
		toResurrect = append(toResurrect, file.ID)
	}
	if len(toResurrect) > 0 {
		if err := rp.scanner.db.MediaFiles().ClearTombstones(ctx, toResurrect); err != nil {
			return nil, nil, nil, err
		}
		// Deliberately no index.byPath fallback here, unlike the loop above: this
		// one only clears deleted_at on rows current already carries, so a
		// walked.retained path stays out of current even after ClearTombstones has
		// committed for it. That absence is load-bearing, not a gap to close —
		// protectSurvivors reads a survivor missing from current as "this pass
		// confirmed nothing about this row" and protects its cached thumbnail on
		// that basis. Adding the same fallback here would pull a still-unconfirmed
		// retained file into current and silently stop protecting its frame.
		for relPath := range present {
			file, ok := current[relPath]
			if !ok || file.DeletedAt == nil {
				continue
			}
			file.DeletedAt = nil
			current[relPath] = file
		}
	}
	return current, present, findings, nil
}

// removeVanished tombstones the index entry of every file the walk did not
// find for the first time this scan, and returns both halves of the
// partition it made of index.files while deciding that — removed, the rows it
// tombstoned just now, and survivors, every other row: the ones present's
// own membership, a skipped prefix, an already-tombstoned deleted_at, or a
// withheld lookalike scope left standing — plus reapable, a set cut across
// that partition. removed and survivors are computed in the same range over
// index.files below and never anywhere else, so a row can never end up in
// both or in neither: they are exactly complementary by construction, not by
// a caller reasoning about the difference afterwards.
//
// reapable holds the media_file identifiers this walk confirmed absent and
// that are tombstoned once this returns: every row in removed, and every row
// an earlier scan tombstoned whose path is still not present and not under a
// skipped prefix. It never names a present row, a row under a skipped prefix,
// or a live row rp.plan.holds kept; rp.plan is not consulted for a row already
// tombstoned, which is no loss, since a withheld scope queues nothing that
// could stall on its slot. writeEpisodes reaps a member early only when a
// file this scan found present stalls on the slot that member's episode holds
// (#375, ADR 0013); membership alone reaps nothing. It is non-nil, possibly
// empty, on success for a root with a plan, and nil for one without — a movie
// root with no series, whose films hold no slot to free — and on every error
// return. For a root that skips this pass scanRoot leaves the pass's reapable
// nil, so nothing it did not confirm gone is ever reaped early.
//
// Tombstoning the media_file row — setting deleted_at rather than deleting it
// — is deliberate, and the schema's cascade from media_file to the movie or
// episode that played from it does not fire: ON DELETE CASCADE only fires on
// a real DELETE, and this issues an UPDATE (#98). A walk cannot tell a file
// gone for good from a mount that is merely offline, so the row that lets a
// later scan resurrect it — same identifier, same progress still joinable —
// has to survive this pass. What eventually reaps a tombstoned row nobody
// resurrects is MediaFileRepo.ReapTombstoned, called separately, well after a
// retention window has passed rather than here. The rows are walked in path
// order so that two scans of the same change log the same sequence.
//
// The whole root's newly-vanished rows go in a single TombstoneMany, so the
// tombstoning is all-or-nothing: either every one of them is marked by the
// time this returns, or none is and the error comes back with no rows at
// all. Nothing downstream has to reason about a root half-tombstoned, and the
// returned slices never account for fewer tombstones, nor fewer survivors,
// than actually happened.
//
// It is also where rootIndex's snapshot stops being a description of the
// index: nothing below this point may consult index.files expecting it to be
// current. Unlike before #289, nothing needs to any more, either — survivors
// is what a caller used to have to rebuild by subtracting removed from
// index.files itself, a hand-maintained convention the type system never
// checked. protectSurvivors reads survivors directly and never touches
// index.files at all, so there is no snapshot left for a caller to read as
// current by mistake. The one obligation this cannot discharge on the type
// system's behalf: a second media_file-tombstoning pass added below this
// call, outside this function, still has to route its own writes through
// here — or through a call of its own that folds them into what this
// function returns — rather than tombstoning rows this partition already
// called survivors, since neither removed nor survivors can retroactively
// learn about a tombstone this function was never asked to place.
//
// removed comes back because the caller cannot reconstruct it afterwards: the
// series that lost an episode has to be stamped as changed, and this is the
// one pass that knows which episode that was. It is exactly this scan's own
// newly-tombstoned rows, never a row a prior scan already tombstoned and
// still cannot find: re-reporting the same absent file as removed on every
// subsequent scan of an offline mount would re-stamp its series as changed
// and re-inflate summary.FilesRemoved indefinitely, for a file whose state
// has not actually changed since the scan before. A row already tombstoned
// and still absent goes to survivors instead, for the identical reason a row
// under a skipped prefix does: nothing about this scan says its state moved.
//
// rp.skippedSet is shared with scanRoot's emptyRootRisk check rather than
// rebuilt here: a row under one of those prefixes is left standing rather
// than tombstoned, whether or not this scan is truncated overall. It carries
// two kinds of entry, for two different reasons
// a row under them is left standing. Most come from walkResult.skipped:
// nothing below one of those paths was confirmed still there or confirmed
// gone by the walk's end (see walkResult.skipped for the one case where part
// of it was enumerated before the failure that skipped the rest), so a row
// under one is not a row the walk found absent — it is a row the walk never
// finished looking for — and reading that as vanished would tombstone every
// title an unreadable or over-deep interior directory happens to hold, on
// the strength of a permission bit or a directory's own depth rather than
// anything about the files themselves. The rest come from protectRenamedDirs'
// dot-rename check: the opposite basis, positive evidence that the
// directory is still there under a different, dot-prefixed name, rather
// than the walk simply never having finished with it.
//
// rp.plan is the root's seriesPlan, nil for a movie root with no series, and
// is the fourth reason a row survives: one backing an episode inside a series
// folder, season or episode slot this scan withheld for a lookalike name is
// kept rather than tombstoned, since nothing in that scope is written while
// the collision stands and a file renamed or moved within it would otherwise
// lose its episode, and the progress recorded against it, with nothing to
// replace them (#443). It is asked last, after the three checks that cost
// nothing, because it is the only one that may parse a series folder; see
// seriesPlan.holds for exactly which rows it keeps and what that costs. Such a
// row goes to survivors, is not counted in summary.FilesRemoved, and does not
// stamp its series as changed. Once the twin is gone nothing is withheld and
// the row is tombstoned on the next scan like any other, which is also when
// it joins reapable: from then its slot is freed in the scan a present file
// first claims it, and otherwise by MediaFileRepo.ReapTombstoned once the
// retention window has run (#375).
//
// ctx is read before plan is asked about each row that reaches it — every
// vanished row not already settled by the three free checks, whether or not
// its folder still needs parsing — and its error is returned as is, with nil
// removed, survivors and reapable, before anything is tombstoned or counted into
// summary.FilesRemoved. A cancelled scan so costs at most the folder already
// being parsed rather than every folder that lost a row (#446).
//
// It must not be called for a root whose walk was truncated or whose
// pruned-byte budget ran out. Its whole judgement — absent from present, not
// under a skipped prefix, not already tombstoned, therefore newly vanished —
// holds only against a complete account of what was never looked at, and
// both of those leave one that is incomplete with nothing to say where.
// scanRoot discharges that by skipping this pass for those roots, and this
// method reads neither flag, so the obligation lives at the call site: calling
// it anyway tombstones rows for files that are still on the mount, which stops
// them being served until a later scan clears the mistake — recoverable, per
// #98, but still not something to do on an incomplete account — and it would
// name those rows reapable, so a same-numbered file could reap one outright.
// scanRoot assigns index.files itself to the pass's survivors for those two
// roots instead, and leaves its reapable nil: nothing was tombstoned, so
// nothing needs partitioning out of it, and nothing was confirmed gone.
//
// removed, survivors and reapable are this method's own results, not the
// pass's fields of the same names, which it neither reads nor assigns:
// scanRoot stores the three from what this returns.
func (rp *rootPass) removeVanished(
	ctx context.Context,
) (removed []library.MediaFile, survivors []library.MediaFile, reapable map[string]struct{}, err error) {
	// Only a root with series has episode slots to free, so one with no plan
	// builds no set that nothing would ever read.
	if rp.plan != nil {
		reapable = make(map[string]struct{})
	}
	for _, stored := range rp.index.files {
		if _, still := rp.present[stored.RelativePath]; still {
			survivors = append(survivors, stored)
			continue
		}
		if underSkippedSubtree(stored.RelativePath, rp.skippedSet) {
			survivors = append(survivors, stored)
			continue
		}
		// Already tombstoned by an earlier scan, still absent: nothing about
		// this pass changed for it. Counting it into removed again would
		// re-stamp its series as changed and re-inflate summary.FilesRemoved
		// on every subsequent scan of a mount that is simply still offline —
		// see this function's own doc for why that is wrong rather than
		// merely redundant.
		if stored.DeletedAt != nil {
			survivors = append(survivors, stored)
			// Reapable before plan.holds is asked, harmlessly: a withheld scope
			// queues nothing that could stall on this slot, and asking costs a parse.
			if reapable != nil {
				reapable[stored.ID] = struct{}{}
			}
			continue
		}
		// Asked last, since it is the only check that may parse a series
		// folder: a row in a scope withheld for a lookalike name has nothing
		// to replace it while the collision stands, so it stays (#443). The
		// context is read first, for every row that gets this far rather than
		// only those whose folder is not yet cached, because that parse is the
		// one CPU-bound step in this loop: a cancelled scan stops within one
		// folder of it rather than parsing every folder that lost a row before
		// TombstoneMany notices, or never noticing at all when every vanished
		// row is held and there is nothing to tombstone (#446).
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		if rp.plan.holds(stored) {
			survivors = append(survivors, stored)
			continue
		}
		removed = append(removed, stored)
		if reapable != nil {
			reapable[stored.ID] = struct{}{}
		}
	}

	ids := make([]string, len(removed))
	for i, stored := range removed {
		ids[i] = stored.ID
	}
	if err := rp.scanner.db.MediaFiles().TombstoneMany(ctx, ids); err != nil {
		return nil, nil, nil, err
	}
	// Counted and returned only once the batch commits: a caller reading
	// removed treats every entry as newly gone, and protectSurvivors in
	// particular stops pinning a row's cached frame on the strength of it
	// appearing here.
	rp.summary.FilesRemoved += len(removed)
	return removed, survivors, reapable, nil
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
	for dir := range ancestorDirs(path) {
		if _, ok := skipped[dir]; ok {
			return true
		}
	}
	return false
}

// ancestorDirs yields every directory relPath lies under, deepest first: its
// parent, then that directory's own parent, and so on up to relPath's first
// segment. "a/b/c/d.mp4" yields "a/b/c", then "a/b", then "a". relPath itself
// is never yielded and neither is the root, so a path with no separator in it
// yields nothing.
//
// relPath is slash-separated and cleaned, as relativeTo leaves it, which is
// what makes cutting at each separator the same as naming each directory.
// Every value yielded is a prefix of relPath, so none of them is a copy.
func ancestorDirs(relPath string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := strings.LastIndexByte(relPath, '/'); i >= 0; i = strings.LastIndexByte(relPath[:i], '/') {
			if !yield(relPath[:i]) {
				return
			}
		}
	}
}

// dotSibling returns the relative path a dot-rename of dirPath's own last
// segment would leave behind — the exact string protectRenamedDirs looks up
// in walked.hiddenDirs to tell a rename from a deletion.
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
// media.Info's scalar fields mirror the probe-derived half of library.MediaFile
// field for field, so this is a copy rather than a conversion. ProbedAt is the
// one value that is not in the Info: it is this package's clock, which is why
// internal/media has none. The audio and subtitle track lists are copied element
// by element, library having no dependency on media's types; TracksProbed is
// what tells MediaFileRepo they are the whole set, to store in place of the
// last probe's.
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
		CoverStreamIndex:  info.CoverStreamIndex,
		BitrateBps:        info.BitrateBps,
		Faststart:         info.Faststart,
		Playable:          info.Playable,
		PlayabilityReason: info.PlayabilityReason,
		TagTitle:          info.TagTitle,
		TagYear:           info.TagYear,
		TagGenre:          info.TagGenre,
		TagDescription:    info.TagDescription,
		TagShow:           info.TagShow,
		TagSeason:         info.TagSeason,
		TagEpisode:        info.TagEpisode,
		TagEpisodeID:      info.TagEpisodeID,
		TagMediaKind:      info.TagMediaKind,
		AudioTracks:       audioTracksFrom(info.AudioTracks),
		SubtitleTracks:    subtitleTracksFrom(info.SubtitleTracks),
		TracksProbed:      true,
		ProbedAt:          &at,
	}
}

// audioTracksFrom copies the probe's audio tracks into the index's own type,
// nil for nil.
func audioTracksFrom(probed []media.AudioTrack) []library.AudioTrack {
	if probed == nil {
		return nil
	}
	tracks := make([]library.AudioTrack, len(probed))
	for i, track := range probed {
		tracks[i] = library.AudioTrack{
			Index:             track.Index,
			Codec:             track.Codec,
			Language:          track.Language,
			Title:             track.Title,
			Default:           track.Default,
			Forced:            track.Forced,
			Channels:          track.Channels,
			Playable:          track.Playable,
			PlayabilityReason: track.PlayabilityReason,
		}
	}
	return tracks
}

// subtitleTracksFrom copies the probe's subtitle tracks into the index's own
// type, nil for nil. WebVTTName stays nil: no probe knows it, and the
// conversion pass writes it after the fact (convertSubtitles). The probe's
// verdict on the codec travels with the track.
func subtitleTracksFrom(probed []media.SubtitleTrack) []library.SubtitleTrack {
	if probed == nil {
		return nil
	}
	tracks := make([]library.SubtitleTrack, len(probed))
	for i, track := range probed {
		tracks[i] = library.SubtitleTrack{
			Index:             track.Index,
			Codec:             track.Codec,
			Language:          track.Language,
			Title:             track.Title,
			Default:           track.Default,
			Forced:            track.Forced,
			HearingImpaired:   track.HearingImpaired,
			UnsupportedReason: track.UnsupportedReason,
		}
	}
	return tracks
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
//
// This is the one funnel every finding this package produces passes through —
// a walk finding, a probe finding, one of naming.ParseMovie/ParseSeries's own
// Unmatched entries, a rename finding or a prune finding alike — on its way to
// a library.UnmatchedFile, so each item's path and reason are made safe to
// show here, all at once, without touching where any of them originate (#310,
// a sibling gap to #52's identical scrub of a parsed title). A path off a
// shared drive is exactly the same attacker-influenced content a title is
// built from, and reason carries it too whenever it is not one of this
// package's or internal/naming's fixed Reason constants but a message ffprobe
// composed about the file (see finding's own doc) — left as it is, either
// could reorder how a row renders in the scan report a household reads
// through getScanStatus. The reason goes through textsafe.SingleLine: scrubbed with
// textsafe.StripControlAndBidi and then collapsed with strings.Fields, the step
// that function's own doc assumes its caller takes (#371): the scrub keeps a
// tab, a newline, U+2028 and U+2029 because each is also whitespace, and left
// standing in a reason ffprobe composed, any of them would misrepresent how the
// row lays out. That is the same call internal/api's
// pairingDeviceName makes on a device name.
//
// The path takes neither the scrub nor the collapse. It is the on-disk path an
// operator needs to find the file, and the row's key, so a tab or line
// separator in it is never collapsed or trimmed: both the ordinary escape,
// textsafe.EscapeControlAndBidi, and the lookalike escape spell a non-space
// whitespace rune out rather than folding it (#664).
// Collapsing it would show a path that matches no file and could share its
// key with one that does.
//
// The path is escaped, not scrubbed, because it is also the row's key. A
// lookalike finding — escapesPath's reasons, and the truncation row of a
// capped series folder in withheld (see escapesAsLookalike) — goes through
// textsafe.EscapeLookalikePath (#424, #444), which writes out every difference
// the eye would miss, so two claimants that draw alike keep two rows that do
// not. An ordinary finding whose raw path draws, segment by segment, like a
// surviving lookalike row's raw path goes through it too (#494) — asked by
// naming.RendersLikeAnyPath against a naming.RenderedPathSet of those paths —
// so a symlink named like a claimant plus a variation selector does not sit
// beside the claimant's row drawn identically. Two ordinary rows that draw
// like each other, with no lookalike row between them, are left as they are.
// Every other path goes through textsafe.EscapeControlAndBidi, which writes
// out what a scrub would remove, whitespace other than U+0020, a backslash and
// a byte that is not valid UTF-8, and leaves everything else as it is.
// withheld is the root's naming.ClaimSeriesFolders set, as
// seriesPlan.withheldFolders hands it over; it is nil for a root with no plan
// and for one with no lookalike folders, and then only the reason decides the
// form. Both forms reorder nothing and are injective, and they spell their
// escapes the same way, so two distinct on-disk paths never share a stored
// path, within one form or across the two:
// no ordinary row — a symlink named like a claimant plus a U+200E, or a file
// literally named "Lügen\u{200B}.mp4" — can take a lookalike row's place, and
// no two ordinary rows can collide on (library_id, path) inside
// ReplaceForLibrary (#488). A scrub could promise neither, since dropping a
// character is exactly what turns two names into one. The lookalike form is
// also the key seriesPlan.noteCollision files each lookalike row's
// naming.Collision under, so the collisions scanRoot returns find these rows
// by the Path written here; the two have to escape alike.
//
// Findings are reduced to one per raw path before either form is applied, so a
// file reported twice — a probe failure that kept its row, then a lookalike
// claim on the same file — keeps its first reason and one row, rather than one
// row per form. That is also why the claimants are gathered only after
// first-wins has run: a lookalike finding that lost to an ordinary one on the
// same raw path is not in the report, so it cannot pull anything into the
// lookalike form. It holds for a withheld folder's own name too: a walk row
// about it, queued ahead of its truncation row, wins that row's place, and
// takes the ordinary form unless the twin's truncation row is in the batch,
// in which case it draws like that row and takes the lookalike form.
func dedupeFindings(findings []finding, withheld map[string]struct{}) []finding {
	seenRaw := make(map[string]struct{}, len(findings))
	unique := make([]finding, 0, len(findings))
	asLookalike := make([]bool, 0, len(findings))
	var claimants map[string]struct{}

	for _, item := range findings {
		if _, already := seenRaw[item.path]; already {
			continue
		}
		seenRaw[item.path] = struct{}{}

		lookalike := escapesAsLookalike(item, withheld)
		if lookalike {
			if claimants == nil {
				claimants = make(map[string]struct{})
			}
			claimants[item.path] = struct{}{}
		}
		unique = append(unique, item)
		asLookalike = append(asLookalike, lookalike)
	}

	// Only the surviving lookalike rows are rendered: a lookalike finding that
	// lost first-wins to an ordinary one on the same raw path is not in the
	// report, and counting it would pull its winner into the lookalike form.
	claimantRenderings := naming.NewRenderedPathSet(claimants)
	for i := range unique {
		item := &unique[i]

		// INVARIANT: both forms decode back to the raw path through one shared
		// decoding, so distinct raw paths never meet here, whichever form each
		// row takes, and seenRaw alone keeps unmatched_file's (library_id, path)
		// index. The round trips in FuzzEscapeLookalikePath and
		// FuzzEscapeControlAndBidi carry that.
		if asLookalike[i] || naming.RendersLikeAnyPath(item.path, claimantRenderings) {
			item.path = textsafe.EscapeLookalikePath(item.path)
		} else {
			item.path = textsafe.EscapeControlAndBidi(item.path)
		}
		item.reason = textsafe.SingleLine(item.reason)
	}

	slices.SortFunc(unique, func(a, b finding) int { return cmp.Compare(a.path, b.path) })
	return unique
}

// escapesAsLookalike reports whether dedupeFindings writes item's path through
// textsafe.EscapeLookalikePath: under one of escapesPath's reasons, or as the
// ReasonSeriesFolderTruncated row of a folder in withheld. A capped lookalike
// folder's first files are reported under the lookalike reason, and its
// truncation row would otherwise draw exactly like its twin's name — or like
// the twin's own truncation row, when both are capped (#444).
//
// Only the truncation row takes it by this rule. Every other row that names a
// withheld folder — a ReasonSubtreeUnreadable for the folder itself, whose
// handle failed partway through its read — is ordinary here, and queued ahead
// of the truncation row it also wins dedupeFindings' first-wins rule. Beside
// its twin's truncation row it still takes the lookalike form, through
// dedupeFindings' own rendering check rather than this one (#494); a
// decomposed twin pair can still show two rows that draw alike only when no
// lookalike row on either twin's path survived first-wins. The per-file rows
// below each twin read apart either way.
func escapesAsLookalike(item finding, withheld map[string]struct{}) bool {
	if escapesPath(item.reason) {
		return true
	}
	if item.reason != ReasonSeriesFolderTruncated {
		return false
	}
	_, held := withheld[item.path]
	return held
}

// escapesPath reports whether a finding with this reason has its path written
// through textsafe.EscapeLookalikePath rather than textsafe.EscapeControlAndBidi:
// the three lookalike reasons naming withholds an episode slot, a season or a
// series under, and this package's variants of them for a claimant the
// library already plays (#424, #414). It decides on the reason alone; the
// truncation row of a withheld folder needs the folder set too, which is why
// dedupeFindings asks escapesAsLookalike rather than this.
func escapesPath(reason string) bool {
	switch reason {
	case naming.ReasonConfusableEpisode, naming.ReasonConfusableSeasonFolder, naming.ReasonConfusableSeriesFolder,
		naming.ReasonConfusableShow,
		ReasonConfusableEpisodeIndexed, ReasonConfusableSeasonFolderIndexed, ReasonConfusableSeriesFolderIndexed,
		ReasonConfusableShowIndexed:
		return true
	default:
		return false
	}
}

// attribute turns findings into the rows the index stores, adding the root they
// were found under and the time the scan saw them.
//
// item.path and item.reason are stored verbatim — the path already escaped and
// the reason already scrubbed of control and bidi-formatting characters, its
// whitespace collapsed to single spaces, by dedupeFindings, which every
// finding passes through on its way here. See
// dedupeFindings' own doc for why that has to happen there rather than in
// this function.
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
	case errors.Is(err, library.ErrNoImageIDKey):
		// First, because untouched joins a key fault onto the root's own
		// failure: whatever else that failure says, rescanning will not fix
		// it, and errRootEmptied's advice to rescan would be wrong here.
		return fmt.Sprintf("the server has no usable thumbnail key, so nothing was cleaned up; "+
			"this is a fault in the server rather than the library: %s", lib.Name)
	case errors.Is(err, errRootUnreadable):
		return fmt.Sprintf("library root unreachable: %s", lib.Name)
	case errors.Is(err, errRootEmptied):
		// Names the flag as a client spells it, because this sentence is where
		// an operator whose habit was "run a full scan" finds out that habit no
		// longer reaches this and what does.
		return fmt.Sprintf("library root is empty but was not at the last scan, so nothing "+
			"was removed; scan it again with allowEmptyRoot to confirm it really is "+
			"empty: %s", lib.Name)
	case errors.Is(err, errRootIndexTooLarge):
		// By the time this is returned loadRoot has already tried its early
		// reap and found that no set of unspared tombstones could bring the root
		// within the bounds — its live rows, with whatever tombstones the walk
		// found again, are over on their own — and an ordinary rescan does not
		// get it past them; see errRootIndexTooLarge's own doc. The sentence
		// therefore says what has to change rather than inviting a retry the
		// way errRootEmptied's does.
		return fmt.Sprintf("library root's index already holds more than one scan will read, "+
			"and rescanning it again will not shrink it; clear whatever is keeping its "+
			"scans truncated, or prune its excess rows directly: %s", lib.Name)
	default:
		return fmt.Sprintf("the scan of %s could not be completed", lib.Name)
	}
}
