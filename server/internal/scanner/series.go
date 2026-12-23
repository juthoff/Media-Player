package scanner

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// maxSeriesFolderFiles bounds how many files one series folder hands to a
// single naming.ParseSeries call.
//
// This is the load-bearing cap, not a formality: ParseSeries groups every file
// by season, scans each season's files for its lowest episode number, and
// sorts seasons in order to carry the previous season's highest number
// forward — real, whole-series work that scales with folder size and that a
// caller has no way to bound except by bounding what it hands over. At a
// generous estimate of 2 KB per file once that work's own intermediate
// structures are counted — new Unmatched.Path strings, per-season maps and
// slices, two sort passes — 5,000 files peaks around 10 MB for one call.
// 5,000 files under a single series folder is already far past any real
// series this server would index; the number is chosen for that headroom
// rather than measured against a real deployment, the same "provisional"
// treatment ProbeMemoryLimit documents for the same reason.
//
// It has to stay below maxWalkedFiles. The walk's own bound fires first on any
// root large enough to reach both, so a value at or above it would be a cap no
// real scan ever takes — raising one number is a reason to check the other.
const maxSeriesFolderFiles = 5_000

// maxEpisodeSlotHeldFindings bounds how many ReasonEpisodeSlotHeld findings one
// writeEpisodes call — one series folder's queue, this run — reports
// individually before folding the rest into a single, folder-named
// ReasonEpisodeSlotHeldTruncated finding instead.
//
// Unlike maxSeriesFolderFiles, this is not a resource bound — writeEpisodes'
// retry loop costs the same whether it reports what it found individually or
// in aggregate. It exists because #268 correctly made ReasonEpisodeSlotHeld a
// per-file finding, and per-file, uncapped, is exactly the shape #270 already
// closed for ReasonNotRegularFile and this package's own doc warns against
// throughout: a household member who dot-renames an indexed season folder and
// drops a same-numbered replacement in its place can make every surviving
// episode in that folder collide with a stale row this run never touched, up
// to maxSeriesFolderFiles of them, each earning its own tierOperational report
// slot and together cheap enough to evict genuinely different tierOperational
// findings from a full report — including the one ReasonDirectoryRenamed entry
// that is the only report-visible trace of the dot-rename that armed the
// flood (#298).
//
// The number itself is chosen the way maxWalkedIrregular's headroom is: large
// enough that no legitimate renumbering shift this package's own retry passes
// cannot resolve is likely to reach it — a genuine unresolvable collision is
// expected to be rare and small, not measured in dozens — and small enough
// that one folder's flood can buy at most this many tierOperational slots
// before the aggregate entry takes over, out of the 500 a full report holds in
// total (maxReportUnmatched). Provisional in the same sense every bound in
// this package is: chosen for headroom against a plausible attack rather than
// measured against a real deployment.
//
// It bounds one folder, not one root. reconcileSeries applies
// maxRootEpisodeSlotHeldFindings on top of it, across every folder the root
// holds (#464).
const maxEpisodeSlotHeldFindings = 50

// maxRootEpisodeSlotHeldFindings bounds how many slot-held report entries one
// reconcileSeries call — one library root, this run — keeps, counting every
// entry isSlotHeld matches (ReasonEpisodeSlotHeld and
// ReasonEpisodeSlotHeldTruncated alike), before dropping the rest behind a
// single ReasonEpisodeSlotHeldRootTruncated finding naming the first series
// folder whose entries were dropped.
//
// maxEpisodeSlotHeldFindings alone bounds one folder, and a root can hold as
// many folders as its owner likes. Since #427 every file in a renumbering
// cascade — a withheld or rejected incumbent's stale row blocking a sibling,
// whose own unmoved row blocks the next — reports ReasonEpisodeSlotHeld, so
// about ten crafted folders of fifty such files each could fill the 500-entry
// report's tierOperational with entries from one root and evict the
// ReasonDirectoryRenamed or ReasonWalkTruncated entries that tier exists to
// keep (#464). The folder-level aggregate counts against this budget too:
// counting only individual entries would leave the same hole one level up,
// with five hundred folders of fifty-one files each contributing one
// ReasonEpisodeSlotHeldTruncated apiece.
//
// The kept entries are the first ones in emission order — folders in sorted
// order, each folder's findings sorted by path — so two scans of one unchanged
// library keep the same ones. That order is steerable: a folder named to sort
// first spends the budget ahead of a genuine finding in a later one. That is
// the same trade maxWalkedIrregular makes, and the stand-in finding and the
// WARN line both mark the list as an undercount. Provisional in the same sense
// as maxEpisodeSlotHeldFindings, whose number it reuses: about a tenth of a
// full report per root.
//
// The budget is spent before scanRoot's dedupeFindings runs, so a kept entry
// whose path an earlier finding already claims still costs a unit there. The
// report can then hold fewer than this many slot-held entries beside the
// stand-in, never more, which is the direction a bound can afford to be wrong
// in.
const maxRootEpisodeSlotHeldFindings = 50

// reconcileSeries turns the indexed files under a series root into series,
// seasons and episodes.
//
// The files are grouped by their first path segment and each group is handed to
// internal/naming whole, up to maxSeriesFolderFiles, because the numbering
// rules need the whole series: deciding how one season folder is numbered
// requires the previous season's highest number, and "previous" requires the
// seasons in order.
//
// A folder holding more than that hands over its first maxSeriesFolderFiles
// paths in path order and records one ReasonSeriesFolderTruncated finding
// naming the folder — one entry for the folder, never one per file left out,
// which would be the flood the bound exists to avoid. What the bound costs a
// file left out depends on whether it already had an episode row: one an
// earlier, smaller scan already numbered keeps that row standing, since
// nothing below the cut reaches the parser to contradict it, and stays
// playable. A file that is new this run is walked, probed and indexed all the
// same, but never reaches ParseSeries to be given an episode row at all — it
// is present in the index and absent from every title a client can play,
// exactly as unreachable as if it had never been probed.
//
// Only the files that came out of the probe pass with a row are handed over. A
// file ffprobe refused is not an episode, and leaving it out of the numbering is
// the same answer as leaving it out of the index — it is already in the report,
// with a reason.
//
// It is a method of the root's pass and reads everything it works from off it:
// rp.lib, rp.plan, rp.routes.episodes, rp.removed, rp.index, rp.images,
// rp.desc and rp.reapable, with the database, the logger and the Scanner's own
// helpers reached through rp.scanner. rp.plan must not be nil. It assigns no
// field of the pass; what it writes through one is named below.
//
// The grouping, the cap, the withholding of lookalike series folders and the
// truncated argument each folder is parsed under are all decided by rp.plan,
// which scanRoot built with planSeries before the removal pass so that pass
// could ask it which vanished rows sit in a withheld scope. Every
// naming.ParseSeries call goes through rp.plan.parse, so this function numbers
// each folder exactly as the removal pass judged it. See planSeries for the
// four incompleteness signals that make a folder's parse truncated.
//
// The numbering-mode override each folder is parsed under comes from the
// Scanner's numberingOverrides, looked up by this root's configured name and
// then by the folder's own name. A folder nothing names is parsed under the
// zero Override, which forces nothing, so a Scanner configured with none
// behaves as it did before the option existed. The lookup is by name in both
// positions, and neither is checked against anything: an override for a series
// this root does not hold, or for a season that folder does not have, matches
// nothing and is not a finding — see config.Library.NumberingOverrides for why
// that is the contract rather than an omission. It is not silent, though: once
// the folder loop below is done, logUnmatchedOverrides logs once per configured
// entry under this library's name that this scan never matched to a folder or
// season, which is the operator-facing side of that same contract (#306).
//
// Series folders whose names render alike are withheld before any of that, in
// planSeries: naming.ClaimSeriesFolders picks them out of this scan's folders,
// their files are reported instead of parsed, and neither the folder loop nor
// the override lookup ever sees them, so an indexed series under either
// spelling keeps its rows and takes no updates while the collision stands
// (#414) — including, since the removal pass consults the same plan, the rows
// of files that vanished from inside it (#443). Anything withheld this scan —
// a series folder, a season or an episode slot — is logged once for the root
// by logWithheld, since a household only learns of it from the report and an
// operator should not have to read that to find out (#443).
//
// The slot-held findings writeEpisodes returns per folder — those isSlotHeld
// matches — are capped again per root, at maxRootEpisodeSlotHeldFindings,
// with one ReasonEpisodeSlotHeldRootTruncated finding and a WARN line standing
// in for whatever that cap drops (#464).
//
// rp.images are the thumbnails this scan cached, keyed by media file
// identifier. Episodes take theirs through carryImage; the series takes one of
// its episodes', through seriesImage.
//
// rp.desc is what this root's sidecars said, from readSidecars: a series takes
// its tvshow.nfo's text by folder name, a season its season.nfo's by series
// folder and season folder, and an episode its own .nfo's by path when the
// file embeds no description of its own, which outranks it. A season no
// folder claims, placed only by its episodes' embedded season tags, has no
// season folder and so no season.nfo. A title rp.desc says nothing about is
// written with no description, unlike a missing image — see
// descriptions.resolve. An episode's genres are written from its ©gen ahead of
// its own .nfo (descriptions.resolveGenres); a series' row carries its
// tvshow.nfo's <genre> elements as FolderGenres, which a read falls back to
// only when no episode names a genre (ADR 0024); a season.nfo's are never used.
//
// What each file embeds outranks its path field by field (#599): planSeries
// hands every tagged file's season, episode and title to naming.ParseSeries
// through rp.plan.parse, which places and numbers the episodes by them, and
// upsertSeries titles the series by the show name its placed episodes embed.
// The series folder stays the series' key whatever its title becomes.
//
// A series keyed by show (#601) — the TV-Show-tagged files in no series
// folder, which planSeries groups under naming.ShowKey — is reconciled in the
// same loop, its key sorting ahead of every folder, and differs in three ways:
// it is parsed by naming.ParseShow, it is handed no descriptions for its own
// row since it has no folder for a tvshow.nfo to sit in, and a finding that
// would name its folder names its first file instead. rp.routes.episodes is
// the root's episode files, as routeFiles split them, whichever type the root
// is.
//
// rp.reapable is removeVanished's set of media_file rows this walk confirmed
// gone, which every writeEpisodes call reads so a present file stalled
// on a slot one of them holds can take it in this scan (#375). It is nil for
// a root whose removal pass scanRoot skipped, and then nothing is reaped
// early. The cascade of such a reap is one more way this function deletes:
// it takes the tombstoned episode row with it, and its series is stamped as
// changed.
//
// It writes more than episode rows, and the last of these deletes: series and
// season rows for every folder it could place, an updated_at stamp on each
// series this run changed or that lost an episode to the removal pass,
// rp.summary.AmbiguousSeasons, and finally a prune of the seasons and series
// nothing points at any more. Through the pass it writes that count and, by
// way of rp.plan.appendUnmatched, the plan's collisions, and nothing else.
//
// ctx is read before each folder is parsed, and its error is returned as is,
// with nil findings, so a cancelled scan costs at most the folder already
// being reconciled (#511). Nothing undoes what came before the cut: the
// folders already reconciled keep their series, season and episode rows,
// while the unmatched-override and withheld log lines, the updated_at stamps,
// the prune and rp.summary.AmbiguousSeasons are never reached — whatever a run
// indexed before it stopped stays indexed, as scanAll documents. The next
// clean scan redoes the prune and the count, but not every stamp: a series
// whose only change this run was a season or episode row, or an episode the
// removal pass already deleted, shows no change to that next scan either, so
// it keeps the updated_at it had before the cancelled one. A series row
// upsertSeries rewrote carries its own new stamp regardless.
func (rp *rootPass) reconcileSeries(ctx context.Context) ([]finding, error) {
	// The plan's findings go first, in the order planSeries built them, so
	// dedupeFindings' first-wins rule settles a path reported twice the same way
	// it did when this function built them itself. Cloned so the appends below
	// never write into the plan's backing array.
	findings := slices.Clone(rp.plan.findings)
	ambiguous := 0
	withheldSeasons, withheldSlots := 0, 0
	// slotHeldEntries counts every slot-held entry writeEpisodes returned for
	// this root, kept or not — report entries, not blocked files, unlike
	// writeEpisodes' own slotHeld; overflowFolder is the first folder whose
	// entries ran past maxRootEpisodeSlotHeldFindings, and names the stand-in
	// finding.
	slotHeldEntries, overflowFolder := 0, ""

	// A series that lost an episode has changed, even though nothing below it
	// will be written this run. Driven off the rows the removal pass actually
	// deleted rather than off what the walk found: a file whose stat failed is
	// missing from rp.routes.episodes but keeps its row, and stamping its series
	// would move an updated_at that nothing behind it moved. The mapping from a
	// file to its series comes from the snapshot taken before the removal, which
	// is the only place it still exists.
	// An empty removed is not ambiguous: scanRoot skips the removal pass outright
	// on a truncated walk, and there too nothing was deleted to stamp a series for.
	// Seeded with the series reconcileTitles took an episode from — a file now
	// skipped, or now a film — for the same reason.
	touched := maps.Clone(rp.plan.lost)
	if touched == nil {
		touched = make(map[string]struct{})
	}
	for _, stored := range rp.removed {
		if episode, wasEpisode := rp.index.episodes[stored.ID]; wasEpisode {
			touched[episode.SeriesID] = struct{}{}
		}
	}

	// Built at most once, from the same index every other change-detection
	// decision in this function already reads, so writeEpisodes can tell apart
	// the two reasons a slot it wants can still be held without paying for a
	// query of its own. sync.OnceValue rather than an eager call: writeEpisodes
	// only reaches for this inside its stall branch, which a scan of an
	// unchanged library never enters, so building it unconditionally on every
	// call would pay slotHolders' full pass over index.episodes for a value the
	// common case never reads. See slotHolders' own doc.
	holders := sync.OnceValue(func() map[episodeSlot]slotHolder { return slotHolders(rp.index) })

	folders := rp.plan.folders

	// parsedPaths is every path handed to naming.ParseSeries this run, not
	// rp.routes.episodes — a file past maxSeriesFolderFiles' cut keeps its row
	// and its slot, but planSeries already left it out of folders. Membership
	// alone does not make a holder a rival: isSameScanRival also requires
	// slotHolder.written to match (#427). See isSameScanRival's own doc for why
	// the distinction matters (#268).
	//
	// Rebuilt from folders — the folder/below pairs planSeries' grouping kept
	// for exactly the same reason (a path that passed the same cap) — rather
	// than collected inline in that grouping, and wrapped in sync.OnceValue
	// so the second pass over the same information only happens inside
	// writeEpisodes's stall branch, which a scan of an unchanged library never
	// reaches.
	parsedPaths := sync.OnceValue(func() map[string]struct{} {
		m := make(map[string]struct{}, len(rp.routes.episodes))
		for folder, belows := range folders {
			for _, below := range belows {
				m[folder+"/"+below] = struct{}{}
			}
		}
		// A show's paths are root-relative already.
		for _, paths := range rp.plan.shows {
			for _, p := range paths {
				m[p] = struct{}{}
			}
		}
		return m
	})

	// overridesForLib is this library's configured numbering overrides, keyed
	// by series folder name — the same map plan.parse reads, taken from the plan
	// rather than looked up again, since the loop also needs it to build
	// matchedSeries and matchedSeasons for logUnmatchedOverrides once the loop
	// is done.
	overridesForLib := rp.plan.overrides
	// matchedSeries and matchedSeasons record which of overridesForLib's
	// entries this scan actually consulted: a series folder name the loop
	// below found among folders, and, within it, a season number
	// naming.ParseSeries returned for that folder — placed or withheld for a
	// lookalike name, since a withheld season exists and the scan report
	// already says why it went unwritten (#461). Built alongside
	// the loop rather than after it, since only the loop knows which folders
	// exist this scan and what they resolved to. logUnmatchedOverrides reads
	// both once the loop ends to report the difference against
	// overridesForLib (#306).
	matchedSeries := make(map[string]struct{}, len(overridesForLib))
	matchedSeasons := make(map[string]map[int]struct{}, len(overridesForLib))

	// Sorted for the same reason planSeries sorts the episode paths: a map's
	// iteration order is randomised and the log lines and report entries below
	// would otherwise vary between two scans of one unchanged library. The
	// paths within a folder need no further sorting here — planSeries appended
	// them in path order, and ParseSeries sorts what it returns regardless.
	// Show keys sort among the folders by their leading slash; all the order
	// needs is to stay fixed across scans.
	keys := slices.Concat(slices.Collect(maps.Keys(folders)), slices.Collect(maps.Keys(rp.plan.shows)))
	slices.Sort(keys)
	for _, folder := range keys {
		// Read before every folder rather than left to the writes below, because
		// the parse is this loop's CPU-bound step and nothing after it reliably
		// notices a cancel: a folder with no seasons writes nothing, and on an
		// unchanged library upsertSeries returns before touching the database, so
		// a cancelled scan would otherwise parse every folder in the root (#511).
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// A show key never finds an override: config refuses any series name
		// naming.ValidFolderName rejects, and every show key is one.
		override, hasOverride := overridesForLib[folder]
		parsed, unmatched := rp.plan.parse(folder)
		if hasOverride {
			matchedSeries[folder] = struct{}{}
			// Before the empty-parse continue below: a folder whose only seasons
			// were withheld places nothing, yet its override still matched them.
			markMatchedSeasons(matchedSeasons, folder, override, parsed)
		}
		findings = rp.plan.appendUnmatched(findings, unmatched, rp.routes.episodes, rp.index)
		withheldSeasons += len(parsed.WithheldSeasons)
		withheldSlots += len(parsed.WithheldEpisodes)
		if len(parsed.Seasons) == 0 {
			// Nothing below the folder could be placed, and every path is
			// accounted for in the unmatched entries above. Writing a series row
			// with no seasons would put an empty tile in the library, which the
			// prune would then remove again on the next scan.
			continue
		}

		// A series keyed by show has no folder, so no tvshow.nfo describes it;
		// handing it no descriptions says so rather than relying on its key
		// never matching one. Its episodes still read their own sidecars.
		seriesDesc, reportPath := rp.desc, folder
		if naming.IsShowKey(folder) {
			// The key is no path, and a report row must name one: the show's
			// first file stands in for it.
			seriesDesc, reportPath = nil, rp.plan.shows[folder][0]
		}
		// Where each season's poster is looked for, settled once for the series
		// and its seasons alike: a season only tags name takes the folder its
		// episodes sit in.
		posterFolders := seasonPosterFolders(parsed)
		seriesID, changed, err := rp.upsertSeries(ctx, parsed, seriesDesc, posterFolders)
		if err != nil {
			return nil, err
		}
		if changed {
			touched[seriesID] = struct{}{}
		}

		// Collected across every season and written once below, rather than one
		// season at a time. An episode can move between seasons — a season
		// folder renumbered shifts its files into slots another season's files
		// still hold — and a queue scoped to one season cannot see the write
		// that would free its slot, so it would stall and report a file as
		// blocked by something that was about to move out of its way.
		var queue []pendingEpisode

		for _, season := range parsed.Seasons {
			if season.NumberingMode == library.NumberingAmbiguous {
				ambiguous++
				// Logged rather than reported: the contract's scan report counts
				// ambiguous seasons per root but has nowhere to name them, and
				// an operator deciding what to override needs to know which
				// season it was. No path is logged — the folder names are what
				// identify it.
				// The number beside the folder name: a season only embedded tags
				// name has no folder, and the number is then all there is.
				rp.scanner.logger.InfoContext(ctx, "a season's episode numbering could not be classified",
					"library", rp.lib.Name, "series", parsed.FolderName, "season", season.FolderName,
					"number", season.Number)
			}

			// The season's sidecar is keyed by its folder under the series
			// folder — descriptions' own rule — and only this loop knows both
			// names, so the key is built here rather than in upsertSeason. A
			// season with no folder has no season.nfo to read, so it is handed
			// no descriptions at all rather than a key that can match nothing.
			seasonKey := parsed.FolderName + "/" + season.FolderName
			seasonDesc := rp.desc
			// FolderName, not posterFolders: a season only tags name takes the
			// poster of the folder its episodes sit in, but no season.nfo there
			// is read for it yet.
			if season.FolderName == "" {
				seasonDesc = nil
			}
			seasonID, seasonChanged, err := rp.upsertSeason(ctx, seriesID, parsed.FolderName, season,
				posterFolders[season.Number], seasonDesc, seasonKey)
			if err != nil {
				return nil, err
			}
			if seasonChanged {
				touched[seriesID] = struct{}{}
			}

			queue = append(queue, rp.pendingEpisodes(seriesID, seasonID, season)...)
		}

		episodeFindings, episodeChanged, err := rp.writeEpisodes(ctx, reportPath, queue, holders, parsedPaths)
		if err != nil {
			return nil, err
		}
		for _, item := range episodeFindings {
			// A folder's ReasonEpisodeSlotHeldTruncated spends one unit like any
			// individual entry; anything else writeEpisodes returns bypasses the budget.
			if isSlotHeld(item.reason) {
				slotHeldEntries++
				if slotHeldEntries > maxRootEpisodeSlotHeldFindings {
					if overflowFolder == "" {
						overflowFolder = reportPath
					}
					continue
				}
			}
			findings = append(findings, item)
		}
		if episodeChanged {
			touched[seriesID] = struct{}{}
		}
	}

	if slotHeldEntries > maxRootEpisodeSlotHeldFindings {
		// The "findings" attribute counts report entries, not blocked files: a folder
		// writeEpisodes folded adds one however many files it blocked
		// (series_internal_test.go scenario 24 pins this).
		rp.scanner.logger.WarnContext(ctx, "one library root produced more held-episode-slot findings than this scan will report individually",
			"library", rp.lib.Name, "findings", slotHeldEntries, "limit", maxRootEpisodeSlotHeldFindings)
		// Folder-named rather than pathless: scanRoot's dedupeFindings keeps the
		// first finding per path, and a pathless entry here would beat
		// ReasonPruneBudgetExhausted, which comes later in its concatenation and
		// is often the very reason stale rows were left to hold these slots.
		findings = append(findings, finding{overflowFolder, ReasonEpisodeSlotHeldRootTruncated})
	}

	rp.logUnmatchedOverrides(ctx, overridesForLib, rp.plan.withheld, matchedSeries, matchedSeasons)
	rp.logWithheld(ctx, len(rp.plan.withheld), withheldSeasons, withheldSlots, rp.plan.kept)

	now := time.Now()
	for _, seriesID := range slices.Sorted(maps.Keys(touched)) {
		if err := rp.scanner.db.Series().Touch(ctx, seriesID, now); err != nil {
			return nil, err
		}
	}

	if err := rp.prune(ctx); err != nil {
		return nil, err
	}

	// The contract omits the count for a library that reconciled no series: a
	// movie root whose plan exists only to prune what it no longer holds.
	if rp.lib.Type == library.TypeSeries || len(keys) > 0 {
		rp.summary.AmbiguousSeasons = &ambiguous
	}
	return findings, nil
}

// logUnmatchedOverrides logs, once per configured entry, every numbering
// override under rp.lib.Name that reconcileSeries' own folder loop never
// consulted this scan — a series overridesForLib names that no folder this
// scan found matched, or, within an otherwise-matched series, a season
// number its override names that no season naming.ParseSeries returned for
// that folder matched. A season ParseSeries withheld for a lookalike name
// counts as returned, the same rule withheld series folders follow below
// (#461).
//
// config.Library.NumberingOverrides' own doc, and README's "Episode
// numbering" section, both call this "not an error": an override can
// legitimately name a series not yet scanned, a series/season name a typo
// misspells, or a name a Unicode normalization mismatch between the YAML
// config and what an SMB mount reports never lets match. So this logs at
// info level — the same level the adjacent NumberingAmbiguous case in
// reconcileSeries' folder loop already uses for a comparable "worth knowing,
// not a fault" condition — and never becomes a finding or a scan error. An
// operator troubleshooting "my override doesn't seem to work" is the entire
// audience this exists for (#306).
//
// overrides is the Scanner's numberingOverrides for rp.lib.Name —
// reconcileSeries' own overridesForLib, passed in rather than looked up
// again. matchedSeries and
// matchedSeasons are what reconcileSeries' folder loop built while it ran;
// see their doc there. withheld is naming.ClaimSeriesFolders' set of lookalike
// series folders, which the loop never reached: an override naming one did
// match a folder, and the scan report already says why its series went
// unwritten, so nothing is logged for it (#414). Nil overrides, from a library
// with none configured, makes this a no-op: ranging over a nil map yields
// nothing to log.
func (rp *rootPass) logUnmatchedOverrides(
	ctx context.Context,
	overrides map[string]naming.Override,
	withheld map[string]struct{},
	matchedSeries map[string]struct{},
	matchedSeasons map[string]map[int]struct{},
) {
	for _, series := range slices.Sorted(maps.Keys(overrides)) {
		if _, skipped := withheld[series]; skipped {
			continue
		}
		if _, matched := matchedSeries[series]; !matched {
			rp.scanner.logger.InfoContext(ctx, "a configured numbering override matched no series folder",
				"library", rp.lib.Name, "series", series)
			continue
		}
		for _, number := range slices.Sorted(maps.Keys(overrides[series].Seasons)) {
			if _, matched := matchedSeasons[series][number]; !matched {
				rp.scanner.logger.InfoContext(ctx, "a configured numbering override matched no season",
					"library", rp.lib.Name, "series", series, "season", number)
			}
		}
	}
}

// markMatchedSeasons records in matched, under folder, every season number
// override names that parsed accounts for: a season it placed, one withheld
// because lookalike season folders claimed its number, or one whose episode
// slots were withheld for lookalike files. Neither of the last two has to appear
// in parsed.Seasons — a season whose every slot was withheld is named only in
// parsed.WithheldEpisodes — so all three are read (#461).
func markMatchedSeasons(
	matched map[string]map[int]struct{},
	folder string,
	override naming.Override,
	parsed naming.ParsedSeries,
) {
	mark := func(number int) {
		if _, wanted := override.Seasons[number]; !wanted {
			return
		}
		if matched[folder] == nil {
			matched[folder] = make(map[int]struct{}, len(override.Seasons))
		}
		matched[folder][number] = struct{}{}
	}
	for _, season := range parsed.Seasons {
		mark(season.Number)
	}
	for _, number := range parsed.WithheldSeasons {
		mark(number)
	}
	for _, slot := range parsed.WithheldEpisodes {
		mark(slot.Season)
	}
}

// logWithheld logs one warning for the root when this scan withheld anything
// for a lookalike name: series is how many series folders
// naming.ClaimSeriesFolders withheld, seasons and slots how many season numbers
// and episode slots naming.ParseSeries withheld across the folders it parsed,
// and kept how many vanished rows the removal pass left standing because they
// sat in one of those scopes. Nothing is logged when nothing was withheld.
//
// A warning rather than the info level logUnmatchedOverrides uses, because a
// withheld scope is not a configuration nobody matched but a series the
// household can no longer update, possibly because someone planted a twin
// beside it (#443) — and the only other trace of it is a row per file in the
// scan report, which an operator does not read routinely.
//
// Counts only, no names: the names are what collide, and a log line has no
// EscapeLookalikePath pass to write a combining grapheme joiner or a decomposed
// accent out, so two folder names would read alike here exactly as they do on
// the share. The report rows carry each path escaped, and are where to look.
func (rp *rootPass) logWithheld(ctx context.Context, series, seasons, slots, kept int) {
	if series == 0 && seasons == 0 && slots == 0 {
		return
	}

	rp.scanner.logger.WarnContext(ctx, "lookalike names withheld one or more series, seasons or episode slots; their indexed rows are kept unchanged until the collision is resolved",
		"library", rp.lib.Name, "series", series, "seasons", seasons, "slots", slots, "kept", kept)
}

// seriesPlan is how a root's episode files group into series this scan — by
// series folder, or by the show they embed when no folder holds them (#601) —
// worked out by planSeries once the probe pass has settled what is indexed and
// before the removal pass runs.
//
// It exists so the removal pass and reconcileSeries agree on what was withheld.
// The removal pass tombstones whatever the walk did not find, and a file
// renamed inside a withheld series, season or slot is exactly that — while its
// new path is withheld along with everything else there. Left to the walk
// alone, nothing would replace the row it lost, and the episode, with the
// progress recorded against it, would drop out of the library on a rename
// nobody can see past. So the removal pass asks holds before tombstoning, and
// holds answers from the same grouping and the same naming.ParseSeries
// arguments reconcileSeries then numbers each folder with (#443).
//
// Holding keeps the episode listed for as long as the collision stands; it does
// not carry the row over to the file's new path. Resurrection is by path, so
// once the twin is gone a renamed file is indexed as a new episode, the old row
// is tombstoned, and the progress recorded against it is lost at the reap —
// unless the file is put back under its old name first. If the rename kept
// the episode number, the new path claims the old row's slot, and that reap
// is no longer thirty days off but in the same scan, so there is no such
// "first" (#375, ADR 0013).
//
// Built by planSeries once per root per scan and discarded with it, for a
// series root always and for a movie root only when it has a series to write
// or to prune; otherwise there is none, and a nil *seriesPlan holds nothing. Not safe for
// concurrent use: holds fills scopes and counts kept as it goes, and
// noteCollision fills collisions, which is sound only because removeVanished
// and reconcileSeries run one after the other within a single scanRoot call.
type seriesPlan struct {
	// folders maps each series folder to the paths below it, relative to the
	// folder, that are handed to naming.ParseSeries — in path order, cut at
	// maxSeriesFolderFiles, and without the folders in withheld.
	folders map[string][]string
	// shows maps each naming.ShowKey to the root-relative paths of the files
	// routeOf keyed by that show — TV Show files in no series folder — handed
	// to naming.ParseShow in path order (#601), cut at maxSeriesFolderFiles
	// like a folder, and without the shows naming.ClaimShows withheld.
	shows map[string][]string
	// withheldShows is naming.ClaimShows' set of lookalike show keys, rendered
	// once, already taken out of shows; holds keeps a vanished row whose show
	// renders like one of them. The zero set when no two shows render alike.
	withheldShows naming.RenderedSet
	// rootType is the configured type of the root, which routeOf needs to
	// tell a row's show key in holds.
	rootType library.Type
	// lost is every series reconcileTitles deleted an episode of before
	// reconcileSeries ran — a file now skipped, or now a film — which
	// reconcileSeries stamps as changed. Nil until reconcileTitles sets it.
	lost map[string]struct{}
	// capped is every folder that had paths cut at maxSeriesFolderFiles.
	capped map[string]struct{}
	// withheld is naming.ClaimSeriesFolders' set of lookalike series folders,
	// already taken out of folders. It is nil when no two folders render alike,
	// so it must only ever be read. scanRoot hands it to dedupeFindings through
	// withheldFolders, and dedupeFindings writes a capped one's truncation row
	// in the lookalike form its files are written in.
	withheld map[string]struct{}
	// withheldRendered is withheld rendered once. holds looks up the series
	// folder of every vanished row this scan did not group in it, through
	// naming.RendersLikeAny; it is the zero set when nothing was withheld.
	// Rendered per question instead, it would cost every withheld name once
	// for every such row — a cost a share writer can scale by planting more
	// twins. What is left is one rendering of the folder name per row, which
	// no twin count changes, so the answer is not cached per folder (#447).
	withheldRendered naming.RenderedSet
	// skipped is the top-level segment of every entry in scanRoot's
	// skippedSet: a folder with a pruned or dot-renamed subtree below it.
	skipped map[string]struct{}
	// rootTruncated is whether the root's walk was truncated or spent its
	// pruned-byte budget, either of which makes every folder's file list
	// possibly incomplete.
	rootTruncated bool
	// overrides is this library's configured numbering overrides, keyed by
	// series folder name.
	overrides map[string]naming.Override
	// bareSeasonFolders is whether this library opted into bare-number season
	// folders, handed to every naming.ParseSeries call through parse.
	bareSeasonFolders bool
	// embedded maps each series folder to what its tagged files embed about
	// their season, episode and title, keyed by the same folder-relative path
	// folders holds, and handed to naming.ParseSeries through parse (#599).
	// Only a file carrying at least one of the three has an entry, so a folder
	// with no such file has none, and an untagged library's map is empty. A
	// show key's entry is keyed by root-relative path, as shows holds them,
	// and has every file of the show.
	embedded map[string]map[string]naming.Embedded
	// findings are the report rows the grouping itself produced, in the order
	// reconcileSeries has always appended them: files lying directly in the
	// root, then one row per capped folder, then the files of every withheld
	// series folder.
	findings []finding
	// collisions maps the reported path of every lookalike row this plan
	// produced — planSeries' withheld series folders and reconcileSeries' parses
	// — to the group it collided with, for Report.addUnmatched to keep each
	// group whole at the report cap (#458). The key is the escaped path
	// dedupeFindings writes the row at, not the raw one every other field here
	// holds. Filled by noteCollision; nil until the first lookalike row. The
	// parses holds makes are not noted, since reconcileSeries parses the same
	// folders again and notes each row then.
	collisions map[string]naming.Collision
	// index is the snapshot loadRoot took, which says which episode a stored
	// row backs.
	index rootIndex
	// scopes caches what naming.ParseSeries withheld per folder, filled lazily
	// by holds — only for a folder that lost a row this scan, and only the
	// withheld seasons and slots rather than the whole parse, so a mass
	// deletion does not hold every folder's parse in memory at once.
	scopes map[string]withheldScope
	// kept counts the vanished rows holds told the removal pass to keep, for
	// logWithheld's warning. Zero on a root whose removal pass was skipped,
	// since holds is never asked there.
	kept int
}

// withheldScope is what naming.ParseSeries withheld within one series folder:
// the season numbers and episode slots a stored episode is kept under.
type withheldScope struct {
	// seasons holds naming.ParsedSeries.WithheldSeasons.
	seasons map[int]struct{}
	// slots holds naming.ParsedSeries.WithheldEpisodes, keyed by the number as
	// written rather than the resolved one — see holds for why.
	slots map[writtenSlot]struct{}
}

// writtenSlot is an episode slot identified by its season number and the
// episode number as written on the file, the part of a slot that stays put
// when a season's numbering is resolved differently from one scan to the next.
type writtenSlot struct {
	// season is the season number.
	season int
	// written is the episode number as written at the front of the file name.
	written int
}

// planSeries groups a root's episode files into series folders and shows and
// withholds the lookalike folders, ready for both the removal pass and
// reconcileSeries.
//
// rp.routes.episodes is the files routeFiles made episodes, and only those are
// grouped: a file ffprobe refused is not an episode, and neither is one tagged
// as a film or as a kind this server does not index. A file routeOf keys by show
// goes to the show it embeds, wherever it sits, and every other one to its
// first path segment as before (#601). The paths are sorted
// before grouping because once a folder can overflow maxSeriesFolderFiles,
// which paths are kept has to be the same on every scan of an unchanged
// library; a lexical sort also clusters each folder's paths in their own
// order, so the first maxSeriesFolderFiles reached per folder are that
// folder's first by path.
//
// rp.walked.truncated is whether the root's own walk stopped short of the
// whole mount, and rp.walked.prunedIncomplete is whether the walk instead ran
// to that end but spent maxPrunedBytes along the way; nothing else of
// rp.walked is read. Either, a folder's own cap, or a skipped subtree below
// it makes that folder's parse truncated: each means its file list may be
// missing a season naming.ParseSeries has no way to know was ever there, so
// none may anchor-chain this run. See ParseSeries's own doc for what that
// costs. The first two are statements about the root, so they withhold the
// anchor from every series under it; the cap and rp.skippedSet are scoped to
// the folder they describe.
//
// prunedIncomplete joining truncated, rather than being read off rp.skippedSet
// alone, is what #295 closes. rp.skippedSet is the relative path of every
// subtree the walk pruned rather than enumerated, plus every directory
// protectRenamedDirs recognised as dot-renamed rather than deleted. Nothing
// below such a path was enumerated, so a season that went missing that way is
// missing from rp.routes.episodes too, while the walk may otherwise have run
// to the end and the folder can be well under the cap. It is a complete
// account only while the walk's maxPrunedBytes budget held; past it the walk
// stops recording what it prunes, and rather than guess which folder an
// unrecorded prefix belonged to, the root falls back to the answer truncated
// gives.
//
// rp.index is copied into the plan, so the plan reads the same maps the pass
// does.
//
// Lookalike series folders are taken out of the grouping before anything else
// reads it, so neither ParseSeries nor the override lookup ever sees them: each
// is withheld whole and every file below it is reported instead (#414). A
// capped folder is compared on its name like any other and withheld the same:
// its first maxSeriesFolderFiles files are reported one by one, and its
// truncation row stands for the rest. That row's path stays raw here like
// every other; dedupeFindings writes it in the lookalike form once scanRoot
// hands it withheld (#444).
//
// It parses nothing itself and writes nothing: the per-folder parse happens
// later, through parse, either lazily for the removal pass's holds or for
// every folder in reconcileSeries. The returned plan is never nil.
func (rp *rootPass) planSeries() *seriesPlan {
	_, bareSeasonFolders := rp.scanner.bareSeasonFolders[rp.lib.Name]

	plan := &seriesPlan{
		folders:           make(map[string][]string),
		shows:             make(map[string][]string),
		rootType:          rp.lib.Type,
		capped:            make(map[string]struct{}),
		skipped:           make(map[string]struct{}, len(rp.skippedSet)),
		rootTruncated:     rp.walked.truncated || rp.walked.prunedIncomplete,
		overrides:         rp.scanner.numberingOverrides[rp.lib.Name],
		bareSeasonFolders: bareSeasonFolders,
		embedded:          make(map[string]map[string]naming.Embedded),
		index:             rp.index,
		scopes:            make(map[string]withheldScope),
	}

	// embed records what file embeds about its season, episode and title in
	// plan.embedded, under group — a show key or a series folder — and the path
	// that group's parse is handed the file by. A group's inner map is made by
	// its first call, so a group nothing was recorded for has no map at all.
	embed := func(group, path string, file library.MediaFile) {
		if plan.embedded[group] == nil {
			plan.embedded[group] = make(map[string]naming.Embedded)
		}
		plan.embedded[group][path] = naming.Embedded{Season: file.TagSeason, Episode: file.TagEpisode, Title: file.TagTitle}
	}

	// cappedShows is every show cut at maxSeriesFolderFiles, reported once each
	// below at its first file's path, since a show key is no path.
	cappedShows := make(map[string]struct{})
	for _, relPath := range slices.Sorted(maps.Keys(rp.routes.episodes)) {
		file := rp.routes.episodes[relPath]
		if key, keyed := showKeyOf(file, rp.lib.Type); keyed {
			// Capped like a folder, and for the same reason: one ParseShow call
			// holds every file it is handed, and a share can tag any number of
			// files with one show from anywhere in the root.
			if len(plan.shows[key]) >= maxSeriesFolderFiles {
				cappedShows[key] = struct{}{}
				continue
			}
			plan.shows[key] = append(plan.shows[key], relPath)
			embed(key, relPath, file)
			continue
		}

		folder, below, nested := strings.Cut(relPath, "/")
		if !nested {
			// A file lying directly in the series root has no series folder to
			// belong to, let alone a season one. It is never handed to
			// ParseSeries, which validates the folder name it is given and would
			// reject the entire batch along with it.
			plan.findings = append(plan.findings, finding{relPath, naming.ReasonNoSeasonFolder})
			continue
		}
		// INVARIANT: the cut is lexical, not numeric — the season straddling it, or
		// one that sorts after it, can be dropped entirely from what ParseSeries
		// sees (README "Episode numbering"). capped is what stops that from also
		// corrupting a neighbouring season's anchor.
		if len(plan.folders[folder]) >= maxSeriesFolderFiles {
			// Not appended, and not reported per file: reporting each one
			// individually would be exactly the flood this cap exists to avoid.
			// One entry per folder, below, says which folder and leaves it there.
			plan.capped[folder] = struct{}{}
			continue
		}
		// The folder segment is stripped here and internal/naming joins it back
		// on, so every path it returns is root-relative — the key
		// rp.routes.episodes holds.
		plan.folders[folder] = append(plan.folders[folder], below)

		// Recorded for a capped file's predecessors only, like the path itself:
		// a tag on a file the cap dropped describes nothing ParseSeries sees. TagShow
		// is not among them: seriesShow reads it off the file once episodes are placed.
		if file.TagSeason != nil || file.TagEpisode != nil || file.TagTitle != nil {
			embed(folder, below, file)
		}
	}
	for _, folder := range slices.Sorted(maps.Keys(plan.capped)) {
		plan.findings = append(plan.findings, finding{folder, ReasonSeriesFolderTruncated})
	}
	for _, key := range slices.Sorted(maps.Keys(cappedShows)) {
		plan.findings = append(plan.findings, finding{plan.shows[key][0], ReasonSeriesFolderTruncated})
	}

	withheld, lookalikes := naming.ClaimSeriesFolders(plan.folders)
	plan.withheld = withheld
	plan.withheldRendered = naming.NewRenderedSet(withheld)
	plan.findings = plan.appendUnmatched(plan.findings, lookalikes, rp.routes.episodes, rp.index)
	for folder := range withheld {
		delete(plan.folders, folder)
	}

	// Shows whose names render alike are withheld whole like lookalike folders
	// (#414): two tiles that read the same, either of which a share writer can
	// plant from anywhere in the root. Their rows stay as an earlier scan
	// indexed them while the collision stands.
	withheldShows, showLookalikes := naming.ClaimShows(plan.shows)
	plan.withheldShows = naming.NewRenderedSet(withheldShows)
	plan.findings = plan.appendUnmatched(plan.findings, showLookalikes, rp.routes.episodes, rp.index)
	for key := range withheldShows {
		delete(plan.shows, key)
	}

	// Reduced to rp.skippedSet's top-level segments once here rather than searched
	// per folder: a series folder is always a top-level segment itself, so the
	// two only ever need to agree at that level, and a skipped season path
	// several levels deep collapses to the one segment that can actually match.
	// This also folds in the case skippedPrefixes' own doc calls out — a series
	// folder both enumerated and skipped, from a handle that failed partway
	// through a batched read — since Cut leaves a path with no separator
	// unchanged as its own single segment.
	for path := range rp.skippedSet {
		top, _, _ := strings.Cut(path, "/")
		plan.skipped[top] = struct{}{}
	}

	return plan
}

// withheldFolders is the plan's withheld set, or nil for a nil plan — a movie
// root with no series — which withholds nothing — the same nil-plan convention holds follows.
func (p *seriesPlan) withheldFolders() map[string]struct{} {
	if p == nil {
		return nil
	}
	return p.withheld
}

// appendUnmatched appends one report row to findings for each of items — the
// files naming.ParseSeries, naming.ParseShow, naming.ClaimSeriesFolders or
// naming.ClaimShows could not place — and returns the longer slice. A row
// carries its item's raw path and the reason incumbentReason picks for it out
// of current and index, and noteCollision is handed each item as its row is
// appended, so no lookalike row is reported without its group on record.
//
// findings and index are the caller's to name: planSeries appends to the
// plan's own findings, and reconcileSeries to its clone of them, reading the
// index it was handed rather than the plan's.
func (p *seriesPlan) appendUnmatched(
	findings []finding,
	items []naming.Unmatched,
	current map[string]library.MediaFile,
	index rootIndex,
) []finding {
	for _, item := range items {
		findings = append(findings, finding{item.Path, incumbentReason(item, current, index)})
		p.noteCollision(item)
	}
	return findings
}

// noteCollision records item's lookalike group under the path dedupeFindings
// will report it at, and ignores an item that collided with nothing.
//
// The key is textsafe.EscapeLookalikePath of the raw path because every
// lookalike reason, incumbentReason's Indexed variants among them, is written
// through that escape — so it is exactly the library.UnmatchedFile.Path
// Report.addUnmatched later looks the row up by. A row that loses
// dedupeFindings' first-wins rule to another reason still leaves its key here;
// unmatchedUnits ignores it, since only a row in tierLookalike is looked up.
func (p *seriesPlan) noteCollision(item naming.Unmatched) {
	if item.Collision == (naming.Collision{}) {
		return
	}
	if p.collisions == nil {
		p.collisions = make(map[string]naming.Collision)
	}
	p.collisions[textsafe.EscapeLookalikePath(item.Path)] = item.Collision
}

// lookalikeCollisions is the plan's collisions, or nil for a nil plan, which
// has no lookalike groups — the convention withheldFolders follows.
// It is what scanRoot returns beside its unmatched rows; the map is the plan's
// own, so a caller reads it and never writes to it.
func (p *seriesPlan) lookalikeCollisions() map[string]naming.Collision {
	if p == nil {
		return nil
	}
	return p.collisions
}

// truncated is the truncated argument folder is parsed under: true when any of
// planSeries' four incompleteness signals covers it.
//
// The two root-wide ones demote every absolute season in every series under
// the root, not only a folder actually cut — upsertSeason and episodeUnchanged
// then see a changed NumberingMode or EpisodeNumber and rewrite the row, and a
// later complete scan rewrites it back.
func (p *seriesPlan) truncated(folder string) bool {
	_, cappedHere := p.capped[folder]
	_, skippedHere := p.skipped[folder]
	return p.rootTruncated || cappedHere || skippedHere
}

// parse is the one naming.ParseSeries call this package makes for a series
// folder, and the one naming.ParseShow call for a show key, shared by holds and
// reconcileSeries so that the removal pass judges a series' withheld seasons
// and slots from exactly the parse its episodes are then written from.
//
// The result is not kept: a folder holds had to parse is parsed again by
// reconcileSeries, a second pass paid only for a folder that lost a row this
// scan, rather than holding every folder's whole parse in memory between the
// two passes.
//
// The library's bare-season-folder opt-in rides on the override it passes, for
// every folder alike, whether or not the folder has a numbering override of its
// own (#613).
//
// It takes no context: removeVanished and reconcileSeries each read their own
// before every call, so a cancel is noticed between folders rather than
// within one (#446, #511).
func (p *seriesPlan) parse(folder string) (naming.ParsedSeries, []naming.Unmatched) {
	// A series keyed by show has no folder to read, no override that could
	// name it and nothing bare about it: its files are placed by their tags.
	if show, keyed := naming.ShowOf(folder); keyed {
		return naming.ParseShow(folder, show, p.shows[folder], p.embedded[folder])
	}

	// The opt-in is the library's, not the series': it is laid onto whichever
	// override the folder has, or none, here rather than stored in overrides,
	// where logUnmatchedOverrides would take every folder for a configured one.
	override := p.overrides[folder]
	override.BareSeasonFolders = p.bareSeasonFolders
	// The same reasoning keeps the folder's embedded tags out of overrides:
	// they belong to its files this scan, not to the household's configuration.
	override.Embedded = p.embedded[folder]

	return naming.ParseSeries(folder, p.folders[folder], p.truncated(folder), override)
}

// holds reports whether stored, a row the removal pass found absent, sits in a
// scope this scan withheld for a lookalike name and so must be kept rather
// than tombstoned, counting each one it holds in kept (#443).
//
// Only a row backing an episode is held: a file with none has no title or
// progress for a tombstone to hide, so it is removed as ever. Such a row is
// held when its series folder was withheld, or renders like one that was — the
// indexed spelling renamed to a third lookalike while the twin stands — or when
// its folder was parsed and the episode's season number or its (season,
// number as written) slot is one naming.ParseSeries withheld — see
// episodeWritten. The season and slot are read off the stored episode rather
// than the path, so a season folder renamed to a lookalike spelling of itself
// is covered too.
//
// The cost is the trade #443 settled on: a file genuinely deleted inside a
// withheld scope stays listed, and fails to play, until the collision is
// resolved, and one moved out of the scope into a series or season that is not
// withheld is listed at both places until then. The render-alike branch reaches
// further than one file: a household that deletes an indexed series outright
// while two lookalikes of its name stand beside it — the pair still collides
// with each other — keeps every episode of the deleted series listed, with its
// cached frames still referenced, until either twin goes. A single twin cannot
// do that, since it collides with nothing once the original is gone, and the
// warning logWithheld writes shows the case as a non-zero kept beside the
// withheld series. Once the twin is gone nothing is withheld, holds answers
// false, and the next scan tombstones what is gone.
//
// A nil plan, as a movie root with no series has, holds nothing. A row of a
// series keyed by show is judged by the show its stored tags name, as a
// folder's row is by its folder: held when that show was withheld, or renders
// like one that was, or when the slot is one ParseShow withheld (#601).
//
// It takes no context, though a question may cost a ParseSeries call, because
// removeVanished reads its own before each question (#446): holds stays a
// predicate, with no error for a false answer to be told apart from.
func (p *seriesPlan) holds(stored library.MediaFile) bool {
	if p == nil {
		return false
	}

	episode, plays := p.index.episodes[stored.ID]
	if !plays {
		return false
	}

	// A row keyed by show is judged by the show its stored tags name, the way a
	// folder's row is by its folder: a show not grouped this scan keeps its
	// rows only when it renders like a withheld one, and a grouped show only
	// in a slot ParseShow withheld.
	folder, keyed := showKeyOf(stored, p.rootType)
	if keyed {
		if _, grouped := p.shows[folder]; !grouped {
			return p.holdsLookalikeOf(folder, p.withheldShows)
		}
	} else {
		var nested bool
		folder, _, nested = strings.Cut(stored.RelativePath, "/")
		if !nested {
			return false
		}

		// A folder not grouped this scan was not parsed: it was withheld itself,
		// renders like a folder that was — the indexed spelling renamed to a third
		// lookalike while the twin stands — or is simply gone or renamed, and only
		// the first two keep its rows. A grouped folder can never render like a
		// withheld one, since ClaimSeriesFolders compared it against them and would
		// have withheld it too, so RendersLikeAny is asked of ungrouped folders alone.
		// A withheld folder renders like itself, so the one lookup answers both.
		if _, grouped := p.folders[folder]; !grouped {
			return p.holdsLookalikeOf(folder, p.withheldRendered)
		}
	}

	scope, cached := p.scopes[folder]
	if !cached {
		parsed, _ := p.parse(folder)
		// Left as the zero scope when nothing was withheld, which is nearly
		// every folder: lookups on its nil maps answer false, and the cache
		// entry alone records that the folder was parsed.
		if len(parsed.WithheldSeasons) > 0 || len(parsed.WithheldEpisodes) > 0 {
			scope = withheldScope{
				seasons: make(map[int]struct{}, len(parsed.WithheldSeasons)),
				slots:   make(map[writtenSlot]struct{}, len(parsed.WithheldEpisodes)),
			}
			for _, number := range parsed.WithheldSeasons {
				scope.seasons[number] = struct{}{}
			}
			for _, slot := range parsed.WithheldEpisodes {
				scope.slots[writtenSlot{slot.Season, slot.Written}] = struct{}{}
				// A claimant placed by its embedded episode number is stored with
				// no absolute number, so episodeWritten reads its EpisodeNumber —
				// the slot's season-relative number, which differs from Written in
				// an absolute season holding untagged claimants too (#599).
				scope.slots[writtenSlot{slot.Season, slot.Episode}] = struct{}{}
			}
		}
		p.scopes[folder] = scope
	}

	// Matched on the number as written, not the resolved one: the stored row
	// was numbered under whatever mode, anchor and override held when it was
	// written, and any of those can have moved since while this scan's withheld
	// slot is resolved under today's.
	_, seasonWithheld := scope.seasons[episode.SeasonNumber]
	_, slotWithheld := scope.slots[writtenSlot{episode.SeasonNumber, episodeWritten(episode)}]
	if seasonWithheld || slotWithheld {
		p.kept++
		return true
	}

	return false
}

// holdsLookalikeOf is holds' answer for a row whose series folder or show this
// scan did not group: whether name, that folder or show key, renders like one
// of withheld, counted in kept when it does.
func (p *seriesPlan) holdsLookalikeOf(name string, withheld naming.RenderedSet) bool {
	held := naming.RendersLikeAny(name, withheld)
	if held {
		p.kept++
	}
	return held
}

// upsertSeries writes a series row when it is new, when its title or year
// moved, when the image it carries did, or when its tvshow.nfo's text or
// genres did, and returns its identifier either way.
//
// The title is seriesShow's: the show name most of the placed episodes embed
// when any carries a usable one, the title naming.ParseSeries read off the
// folder otherwise, so retagging the episodes renames the series in place.
// The row is keyed by parsed.FolderName either way. The year is the folder's
// alone, and the description and folder genres the tvshow.nfo's alone — no
// episode's embedded description describes the series, and the episodes'
// genres are weighed against the folder's only when the series is read
// (ADR 0024), so an episode retagged never rewrites this row.
//
// The third case is the one that is easy to miss: a series whose title and year
// are unchanged but which has just acquired its first thumbnail has to be
// written, or the image would be computed on every scan and dropped on every
// scan. The fourth and fifth are the same shape with a narrower fallback — see
// descriptions.resolve and resolveGenres.
//
// rp.routes.episodes, the root's episode files by relative path, is read for
// the tags of the episodes parsed places.
//
// desc is a parameter and rp.desc is never read here: reconcileSeries hands in
// rp.desc for a series with a folder and nil for one keyed by show, which has
// no tvshow.nfo.
//
// posterFolders is seasonPosterFolders' answer for parsed, the folder each
// season's poster is looked up under, which covers.series reads where the
// series has no poster of its own.
func (rp *rootPass) upsertSeries(
	ctx context.Context,
	parsed naming.ParsedSeries,
	desc *descriptions,
	posterFolders map[int]string,
) (string, bool, error) {
	want := library.Series{
		LibraryID:  rp.lib.ID,
		FolderName: parsed.FolderName,
		Title:      seriesShow(parsed, rp.routes.episodes),
		Year:       parsed.Year,
	}

	// A series with no row yet leaves have the zero Series, so each stored
	// value below is nil: nothing to fall back to.
	have, known := rp.index.series[parsed.FolderName]
	// The series' own poster, where its folder has one (ADR 0044), else its
	// first season's (ADR 0045), ahead of the frame it would otherwise borrow
	// from an episode. Asked before any of its seasons, so one that falls back
	// to the series' poster, or owns the one the series took, finds it
	// composed.
	frame := seriesImage(parsed, rp.routes.episodes, rp.index, rp.images, have.ImageID)
	var err error
	want.ImageID, want.PosterID, err = rp.covers.series(ctx, parsed.FolderName, parsed.Seasons, posterFolders,
		frame, have.ImageID, have.PosterID)
	if err != nil {
		return "", false, err
	}
	want.Description = desc.resolve(parsed.FolderName, have.Description)
	// No tag: a series has no file of its own to carry one, so this is the
	// tvshow.nfo's list, or the stored one while it cannot be read.
	want.FolderGenres = desc.resolveGenres(parsed.FolderName, nil, have.FolderGenres)

	if known {
		// ImageID joins the comparison rather than being carried past it. This
		// function returns early on a series whose parsed detail has not moved,
		// and a series that has only just acquired a picture is exactly that —
		// so without the third term the image would be computed and then
		// dropped, on every scan, for ever.
		if have.Title == want.Title && samePtr(have.Year, want.Year) &&
			samePtr(have.ImageID, want.ImageID) &&
			samePtr(have.PosterID, want.PosterID) &&
			samePtr(have.Description, want.Description) &&
			// INVARIANT: SeriesRepo.ListIncludingTombstoned must load FolderGenres, or every
			// series whose tvshow.nfo names any is rewritten on each scan. Order counts: position is stored.
			slices.Equal(have.FolderGenres, want.FolderGenres) {
			return have.ID, false, nil
		}
	}

	stored, err := rp.scanner.db.Series().Upsert(ctx, want)
	if err != nil {
		return "", false, err
	}
	return stored.ID, true, nil
}

// seriesShow is the title a series row carries: the show name its episodes
// embed (tvsh) when any of them carries a usable one, and the title
// naming.ParseSeries read off the folder otherwise (#599).
//
// The episodes vote, and the name most of them carry wins, because one
// mis-tagged file among a season of correctly tagged ones should not rename
// the series. A tie goes to the name whose first carrier sorts first by path —
// the same arbitrary-but-stable choice the parser's slot handling makes — so
// the title does not flip between scans of an unchanged library. Only the
// episodes parsed carries are counted, the set seriesImage walks too: a file
// that was reported rather than placed has no say in what the series is
// called.
//
// The folder name stays the series' key whatever this returns, so retagging a
// show renames the row rather than minting a new one.
func seriesShow(parsed naming.ParsedSeries, current map[string]library.MediaFile) string {
	var paths []string
	for _, season := range parsed.Seasons {
		for _, episode := range season.Episodes {
			paths = append(paths, episode.Path)
		}
	}
	slices.Sort(paths)

	// names keeps each show name in the order its first carrier sorts, so the
	// scan below meets the tie-break's winner first.
	votes := map[string]int{}
	var names []string
	for _, p := range paths {
		show := naming.EmbeddedTitle(current[p].TagShow)
		if show == nil {
			continue
		}
		if votes[*show] == 0 {
			names = append(names, *show)
		}
		votes[*show]++
	}
	if len(names) == 0 {
		return parsed.Title
	}

	best := names[0]
	for _, name := range names[1:] {
		// Strictly greater, so an equal count leaves the earlier name standing.
		if votes[name] > votes[best] {
			best = name
		}
	}
	return best
}

// upsertSeason writes a season row when it is new, when its parsed detail
// moved or when its season.nfo's text did, and returns its identifier either
// way.
//
// The identifier is threaded to the episodes rather than looked up again,
// because the season row that has just been written is by definition the one
// they belong to — and a season whose folder was renamed keeps its identifier,
// so re-reading it would only be a chance to disagree.
//
// descriptionKey arrives built rather than derived here, because it is the
// season folder under the series folder and this function knows only the
// season — the caller has both names in hand.
//
// desc is a parameter and rp.desc is never read here: reconcileSeries hands in
// rp.desc for a season with a folder and nil for one without, which has no
// season.nfo.
//
// seriesFolder is the series folder's name as written, which with posterFolder
// and the season's number is what rp.covers keys a poster by. posterFolder is
// seasonPosterFolders' answer for the season: its own folder, or, for a season
// only tags name, the folder its episodes sit in, or "". The row's FolderName
// stays parsed's either way. The season's cover is whatever covers.resolve
// says: this scan's, the stored one, or none (ADR 0043).
func (rp *rootPass) upsertSeason(
	ctx context.Context,
	seriesID string,
	seriesFolder string,
	parsed naming.ParsedSeason,
	posterFolder string,
	desc *descriptions,
	descriptionKey string,
) (string, bool, error) {
	want := library.Season{
		SeriesID:      seriesID,
		Number:        parsed.Number,
		FolderName:    parsed.FolderName,
		Title:         parsed.Title,
		NumberingMode: parsed.NumberingMode,
	}

	// A season with no row yet leaves have the zero Season, whose nil
	// Description is nothing to fall back to.
	have, known := rp.index.seasons[seriesID][parsed.Number]
	want.Description = desc.resolve(descriptionKey, have.Description)
	// Always set, because SeasonRepo.Upsert overwrites image_id, a nil
	// included: resolve hands back the stored value where it cannot judge.
	var err error
	want.ImageID, want.PosterID, err = rp.covers.resolve(ctx, seriesFolder, posterFolder, parsed.Number,
		have.ImageID, have.PosterID)
	if err != nil {
		return "", false, err
	}
	if known && have.FolderName == want.FolderName &&
		samePtr(have.Title, want.Title) && have.NumberingMode == want.NumberingMode &&
		samePtr(have.Description, want.Description) && samePtr(have.ImageID, want.ImageID) &&
		samePtr(have.PosterID, want.PosterID) {
		return have.ID, false, nil
	}

	stored, err := rp.scanner.db.Seasons().Upsert(ctx, want)
	if err != nil {
		return "", false, err
	}
	return stored.ID, true, nil
}

// pendingEpisode is an episode row waiting to be written, kept with the path it
// came from so that a file which cannot be placed can be named in the report.
type pendingEpisode struct {
	// path is the file's path below the library root.
	path string
	// episode is the row as the parser resolved it.
	episode library.Episode
}

// pendingEpisodes turns one season's parsed episodes into the rows that would
// have to be written, dropping the ones the index already agrees with.
//
// It writes nothing itself. The whole series is queued before anything is
// written, because an episode can move between seasons and a queue that could
// not see the write freeing its slot would give up on it.
//
// The season, episode number and title come from parsed, where
// naming.ParseSeries already let each file's embedded tags outrank its path;
// the description and the genres are the two fields settled here, each the
// file's embedded tag ahead of its .nfo (descriptions.resolveTagged and
// descriptions.resolveGenres), each weighed on its own.
//
// rp.images are this scan's thumbnails, keyed by media file identifier, and an
// episode missing from it keeps whatever its row already held. rp.desc is this
// scan's sidecar texts, keyed by the file's relative path, and an episode
// with no embedded description that is missing from it has none — see
// descriptions.resolve for why the two fall back differently. The file behind
// each episode is looked up in rp.routes.episodes, and its stored row in
// rp.index.episodes.
func (rp *rootPass) pendingEpisodes(seriesID, seasonID string, parsed naming.ParsedSeason) []pendingEpisode {
	queue := make([]pendingEpisode, 0, len(parsed.Episodes))

	for _, parsedEpisode := range parsed.Episodes {
		file, indexed := rp.routes.episodes[parsedEpisode.Path]
		if !indexed {
			// Unreachable: only indexed paths are handed to the parser. Skipped
			// rather than assumed, because an episode with no file to play from
			// cannot be written at all.
			continue
		}

		want := library.Episode{
			SeriesID:        seriesID,
			SeasonID:        seasonID,
			MediaFileID:     file.ID,
			SeasonNumber:    parsedEpisode.SeasonNumber,
			EpisodeNumber:   parsedEpisode.EpisodeNumber,
			AbsoluteNumber:  parsedEpisode.AbsoluteNumber,
			Title:           parsedEpisode.Title,
			DurationSeconds: file.DurationSeconds,
		}

		have, known := rp.index.episodes[file.ID]
		// This scan's image when it produced one, and otherwise whatever the row
		// already held: Upsert writes every column it is given, so rewriting an
		// episode must not throw away the thumbnail a previous scan generated for
		// it. An episode with no row yet has nothing to fall back to: the missed
		// lookup leaves have the zero Episode, whose ImageID, Description and
		// Genres are nil. The description's and the genres' stored values are
		// only ever a fallback for a sidecar that could not be read — see
		// descriptions.resolve.
		want.ImageID = carryImage(rp.images, file.ID, have.ImageID)
		want.Description = rp.desc.resolveTagged(parsedEpisode.Path, file.TagDescription, have.Description)
		want.Genres = rp.desc.resolveGenres(parsedEpisode.Path, file.TagGenre, have.Genres)

		if known && episodeUnchanged(have, want) {
			continue
		}
		queue = append(queue, pendingEpisode{parsedEpisode.Path, want})
	}
	return queue
}

// episodeSlot identifies the one thing the index's own unique index on
// (season_id, episode_number) makes exclusive: a season and the
// season-relative number within it.
type episodeSlot struct {
	// seasonID is the season row's own identifier, which survives a season
	// folder rename (see upsertSeason), rather than its number — two series
	// never share one, so a slot is never confused with the same number under
	// another series.
	seasonID string
	// number is the season-relative episode_number the unique index actually
	// covers, never AbsoluteNumber, which the index does not constrain.
	number int
}

// slotHolder is what slotHolders records about the row holding one
// episodeSlot: enough for isSameScanRival to tell a same-scan rival for the
// slot from a stale row left in it, and for reapableHolders to tell whether
// that stale row's file is one this walk confirmed gone.
type slotHolder struct {
	// path is the holder's file path below the library root, the key
	// isSameScanRival joins against parsedPaths.
	path string
	// written is the holder's episode number as written in its file name — see
	// episodeWritten — which a renumber of its season does not move.
	written int
	// fileID is the holder's media_file identifier, which writeEpisodes checks
	// against removeVanished's reapable set before reaping the holder early.
	fileID string
}

// episodeWritten is a stored or pending episode row's number as written in its
// file name, which survives any change of numbering mode, anchor or override:
// an absolutely numbered row keeps it in AbsoluteNumber, and any other row's
// EpisodeNumber is it.
func episodeWritten(episode library.Episode) int {
	if episode.AbsoluteNumber != nil {
		return *episode.AbsoluteNumber
	}
	return episode.EpisodeNumber
}

// slotHolders maps every slot the index already has a row for, from before
// this scan's own writes touch anything, to the path, number as written and
// media_file identifier of the file that row belongs to — tombstoned files
// included, since a tombstoned file's episode row still holds its slot.
//
// writeEpisodes is the only reader, and the reason it needs this rather than
// reading storage.ErrConflict alone: a slot writeEpisodes cannot free can be
// held by two different kinds of file, and they are not the same condition.
// One is a file this scan's own protections kept out of naming.ParseSeries
// entirely — maxSeriesFolderFiles' cap, a truncated walk, a skipped subtree —
// which this run never handed to the parser at all. The other is a file the
// parser did see, alongside everything else, and rejected itself — as a
// naming.ReasonDuplicateEpisode loser, a claimant of a slot withheld as a
// lookalike (naming.ReasonConfusableEpisode), or a season-folder claim it lost —
// which keeps its old row for the same reason any unmatched file does,
// without ever reaching this queue either. Both look identical to
// storage.ErrConflict; only cross-referencing the slot's holder against the
// set of paths this run actually parsed tells them apart, which writeEpisodes
// does by handing each blocked slot's holder to isSameScanRival.
//
// Having been parsed is not enough on its own, though, which is why written
// rides along with the path. A rejected file's row stays at whatever slot it
// was written to, and when the same scan renumbers its season that slot is no
// longer the one it contends for, so a sibling renumbered into it is blocked
// by a stale row rather than by a duplicate (#427). Two files genuinely
// contending for one slot this scan wrote the same number in the same season,
// so a matching written number is what marks the holder as a rival.
//
// That holds exactly for files naming.ParseSeries numbered together in one
// season folder, and only approximately in two other cases, both by choice.
// A season-folder loser was never numbered this scan, so its written number
// was resolved under the old folder's mode and anchor: it counts as a rival
// only when it wrote the same number as the winner's file, and is otherwise
// reported as a stale hold, whatever the two resolved numbers say — its own
// naming.ReasonDuplicateSeasonFolder finding already names the real conflict.
// And a stored written number reflects the parser that wrote the row, so a
// naming release that changes how a path's number is read can make a genuine
// rival look stale for one scan; ReasonEpisodeSlotHeld is the safer of the two
// answers to be wrong in.
//
// Called at most once per reconcileSeries call, from the same rootIndex every
// other change-detection decision in this file already reads — reconcileSeries
// wraps it in sync.OnceValue, so distinguishing the two costs no query beyond
// the one loadRoot already paid for, and no pass over index.episodes on a
// call that never reaches writeEpisodes's stall branch at all.
func slotHolders(index rootIndex) map[episodeSlot]slotHolder {
	// The path rather than the identifier: writeEpisodes tests the holder
	// against a set of paths, and an identifier would miss every lookup
	// silently rather than fail to compile.
	pathByID := make(map[string]string, len(index.files))
	for _, file := range index.files {
		pathByID[file.ID] = file.RelativePath
	}

	holders := make(map[episodeSlot]slotHolder, len(index.episodes))
	for _, episode := range index.episodes {
		// Cannot miss in practice: episode.media_file_id cascades from
		// media_file, and both maps come from the one loadRoot snapshot, so a
		// live episode row always has a live file row in pathByID. Left as a
		// guard rather than an index anyway — a miss costs only an
		// unattributed slot, which isSameScanRival reads as excluded, the safer
		// of its two answers to be wrong in.
		if path, known := pathByID[episode.MediaFileID]; known {
			holders[episodeSlot{episode.SeasonID, episode.EpisodeNumber}] = slotHolder{
				path:    path,
				written: episodeWritten(episode),
				fileID:  episode.MediaFileID,
			}
		}
	}
	return holders
}

// incumbentReason is the reason to report for one of naming.ParseSeries's or
// naming.ClaimSeriesFolders' unmatched entries: its own, except that a
// lookalike claimant already backing an episode in the index is reported
// under the matching *Indexed reason, so the household can tell which of two
// lookalike paths the library plays (#424, #414, #430).
//
// index is the snapshot loadRoot took before this scan wrote anything, which is
// still the truth here: a withheld slot, season or series is exactly the case
// reconcileSeries writes nothing for. current supplies the file's identifier;
// a media_file row keeps its identifier for as long as its path is indexed,
// so this is the same identifier index.byPath holds, and a path new this scan
// has a fresh one that backs nothing. Whether a file is indexed is asked of
// the file, not of the slot: a claimant whose episode row sits in a different
// slot after a renumbering is still marked, and is still a file whose
// deletion would take something away from the library — so two claimants of
// one slot can both be marked, which is why the reasons say "one the library
// currently plays" rather than "the one" (#436; pinned end to end through a
// renumber by TestWriteEpisodesMarksBothRenumberedClaimantsIndexed). On a
// first scan nothing is indexed, so nothing is marked.
func incumbentReason(item naming.Unmatched, current map[string]library.MediaFile, index rootIndex) string {
	var indexed string
	switch item.Reason {
	case naming.ReasonConfusableEpisode:
		indexed = ReasonConfusableEpisodeIndexed
	case naming.ReasonConfusableSeasonFolder:
		indexed = ReasonConfusableSeasonFolderIndexed
	case naming.ReasonConfusableSeriesFolder:
		indexed = ReasonConfusableSeriesFolderIndexed
	case naming.ReasonConfusableShow:
		indexed = ReasonConfusableShowIndexed
	default:
		return item.Reason
	}

	// INVARIANT: item.Path is still the raw on-disk path; dedupeFindings escapes it
	// later. Escaping before this lookup would miss every time and mark nothing.
	file, present := current[item.Path]
	if !present {
		return item.Reason
	}
	if _, plays := index.episodes[file.ID]; !plays {
		return item.Reason
	}
	return indexed
}

// writeEpisodes writes a series' queued episodes, retrying the ones whose slot
// is still held, and reports the files that never got one.
//
// An episode slot is unique within a season, so a season whose numbering shifted
// writes rows into slots the files that have not moved yet still hold. Setting
// aside the files that have gone, which the reap below deals with, what is
// left is genuinely a shift, and a
// shift is a chain rather than a cycle: writing the end of the chain first
// frees the next link. Embedded episode numbers are the one source of a true
// cycle — files trading tves with no path changing — and parkCycles
// breaks each one at the stall below by parking a member at a free number,
// after which it is a chain like any other (#599).
//
// Which end that is depends on the direction, and the scanner cannot know it
// without modelling the whole permutation — so the passes alternate. Descending
// resolves an upward shift in one pass, ascending resolves a downward one, and
// alternating bounds a pure shift of any size at two passes instead of one per
// episode. That matters on the hardware this runs on: a pass is one UpsertMany
// against the single writer connection, and every row still blocked is
// re-attempted in the next one, so a season of several thousand files that
// freed a single slot per pass would pay a transaction per episode and rewrite
// what is left of the queue inside each of them — hours of a saturated SD
// card, where two passes is two transactions whatever the season's size.
//
// The files that have gone do not set themselves aside. Since #98 the removal
// pass tombstones rather than deletes, so a gone file's episode row still
// holds its slot, and a file renamed while keeping its number stalls on its
// own old row. So at the first pass that stalls outright — every queued row
// blocked, after an ascending pass — the holders of the blocked slots that
// rp.reapable names are reaped through MediaFileRepo.ReapTombstonedIDs under
// rp.lib.ID, the cascade takes their episode rows, the call counts as having
// changed the series, and the queue is retried; only if nothing was reaped is
// the stall reported (#375, ADR 0013). rp.reapable is removeVanished's set of
// rows a complete walk confirmed gone, nil for a root whose removal pass was
// skipped, and the storage call reaps only rows still tombstoned, so neither a
// file this walk did not look for nor one resurrected since can lose its row
// here. The reap waits for the stall rather than clearing every reapable
// holder up front because only then is a holder known to stand in a present
// file's way: a tombstoned row nobody claims keeps its resurrection window.
// And it runs once per call, whatever it frees, which keeps the termination
// argument below intact — a later stall is reported, even one a second reap
// could have relieved. A failed reap fails the call, like a failed write.
//
// The loop terminates whatever the numbers look like — once the one reap above
// has had its turn, a pass that frees no slot returns. What the shift argument
// buys is that the files reported at that point
// are genuinely unplaceable rather than victims of the order they were retried
// in — provided every file holding a slot this run wants is itself eligible to
// move. Three of this package's own protections can break that, the same way:
// maxSeriesFolderFiles leaves a file past a series folder's cap with its
// existing row untouched (see reconcileSeries), a removal pass scanRoot
// skipped outright — for a truncated walk, or for a root whose pruned-byte
// budget ran out — leaves every row it would have deleted standing and still
// holding whatever slot it held (see scanRoot), and a file under a subtree
// the walk pruned is absent from current the same way a season is (see
// planSeries on rp.skippedSet) — every case, the file never enters this
// queue, so if some other file's target slot is the one it holds, that link
// of the chain cannot free. A tombstoned holder is the same kind of link when
// either of the last two cases kept it out of reapable, since the reap above
// passes it over. A file naming withheld or rejected this run is the
// same kind of link from the other side: it was parsed, but never queued, so
// its old row keeps a slot a renumbered sibling now wants (#427). A stalled
// link does not stop at the file behind it, either — the queued sibling it
// blocks keeps its own old row, which can block the next sibling in turn, so
// a file reported here may be held by a row this loop did try to renumber
// (#468). Made more likely to fire by #230's and #267's own fixes: a season
// this run reclassifies from absolute to ambiguous has every
// one of its episodes renumbered from its resolved number back to the number
// as written, which is exactly the kind of bulk shift this stall can catch on.
//
// A blocked file is reported ReasonEpisodeSlotHeld unless isSameScanRival
// finds its slot's holder in holders and judges it a same-scan rival, in which
// case it is reported naming.ReasonDuplicateEpisode instead; that helper's doc
// carries the rule and why (#268, #427). What is specific to this function is
// the set the rule joins against: parsedPaths, the paths this run actually
// handed to naming.ParseSeries or naming.ParseShow, which reconcileSeries builds alongside folders
// and passes down rather than current itself. A file past maxSeriesFolderFiles'
// cut is walked and probed, so it stays in current with its row and its slot
// untouched, and drops out of parsedPaths one loop later, in the same way the
// other two causes never entered current at all. holders' paths and
// parsedPaths' keys are both root-relative paths for exactly this join. See
// ReasonEpisodeSlotHeld's and slotHolders' own docs.
//
// Both are sync.OnceValue-wrapped rather than plain maps: reconcileSeries
// builds them for every call, but this branch — holders read here,
// parsedPaths through isSameScanRival — is the only place either is read,
// and it is the one this whole doc comment says a stall makes rare. Calling
// either here is what actually pays for building it, the first time, for the
// whole of this reconcileSeries call.
//
// More than maxEpisodeSlotHeldFindings blocked files reporting
// ReasonEpisodeSlotHeld folds every one of them into a single
// ReasonEpisodeSlotHeldTruncated finding naming folder instead — the series
// folder, or for a series keyed by show the path of its first file, since a
// show key is no path a report can carry (#601) — never a
// mix of some individual and some aggregated, the same all-or-nothing shape
// ReasonSeriesFolderTruncated already gives reconcileSeries' own cap. A
// naming.ReasonDuplicateEpisode finding in the same blocked batch is
// unaffected either way: it names a same-scan collision naming.ParseSeries
// itself already rejected, not an exclusion this cap exists to bound, and is
// not amplified by the dot-rename mechanism #298 closes this cap against. See
// maxEpisodeSlotHeldFindings' and ReasonEpisodeSlotHeldTruncated's own docs
// for why (#298).
//
// That fold bounds one call, which is one series, and nothing here
// knows about any other. reconcileSeries counts what every call for one root
// returns that isSlotHeld matches — the individual ReasonEpisodeSlotHeld
// entries and the folded ReasonEpisodeSlotHeldTruncated alike — against
// maxRootEpisodeSlotHeldFindings, so a slot-held finding this returns can
// still be dropped from the report behind that root's one
// ReasonEpisodeSlotHeldRootTruncated finding (#464). A
// naming.ReasonDuplicateEpisode finding is outside that budget too.
func (rp *rootPass) writeEpisodes(
	ctx context.Context,
	folder string,
	queue []pendingEpisode,
	holders func() map[episodeSlot]slotHolder,
	parsedPaths func() map[string]struct{},
) ([]finding, bool, error) {
	changed := false
	// reapTried caps the early reap at one per call, which is what keeps the
	// loop's termination argument intact: every other stall still returns.
	reapTried := false
	// parkTried caps cycle parking at one round per call, the same way. One is
	// enough: the round parks a member of every cycle the stall holds, and no
	// write this loop makes can close a new one — see parkCycles.
	parkTried := false
	// parking hands out the free episode numbers a cycle's member is parked at,
	// counted from every number the queue wants as well as every one the index
	// held, so a parked row never takes a slot anything this call writes later.
	// Built from the whole queue here, before any of it is written and shrunk.
	parking := newParkingSlots(queue, holders)

	// episodes' backing array is sized once, at the widest a pass ever needs —
	// the queue only shrinks pass over pass — and resliced below rather than
	// reallocated every retry.
	episodes := make([]library.Episode, len(queue))

	for pass := 0; len(queue) > 0; pass++ {
		descending := pass%2 == 0
		slices.SortFunc(queue, func(a, b pendingEpisode) int {
			order := cmp.Or(
				cmp.Compare(a.episode.SeasonNumber, b.episode.SeasonNumber),
				cmp.Compare(a.episode.EpisodeNumber, b.episode.EpisodeNumber),
			)
			if descending {
				return -order
			}
			return order
		})

		// INVARIANT the rest of this pass leans on: episodes[i] is queue[i]'s
		// episode, and UpsertMany returns one result per input in the same
		// order. Break either half and a conflict gets attributed to the wrong
		// file below — queue[i] would name a different pendingEpisode than the
		// one that actually collided.
		episodes = episodes[:len(queue)]
		for i, item := range queue {
			episodes[i] = item.episode
		}
		results, err := rp.scanner.db.Episodes().UpsertMany(ctx, episodes)
		if err != nil {
			return nil, changed, err
		}

		var blocked []pendingEpisode
		for i, result := range results {
			if result.Err != nil {
				// storage collapses every SQLite constraint into ErrConflict, so
				// reading it as "another file holds this slot" is only sound
				// because the series, season and media_file rows this episode
				// references were all written earlier in this scan. That leaves
				// the unique index on (season_id, episode_number) as the only
				// constraint a well-formed row can still violate. Checked rather
				// than trusted: UpsertMany's contract says this is the only error
				// it reports per row, but treating any other row error as a slot
				// conflict would report a genuine write failure as a plausible
				// find-and-retry outcome instead of failing the scan.
				if !errors.Is(result.Err, storage.ErrConflict) {
					return nil, changed, result.Err
				}
				blocked = append(blocked, queue[i])
				continue
			}
			changed = true
		}

		// Checked only after an ascending pass. A fully blocked pass wrote
		// nothing, so the DB is exactly as it was at the pass's start and the
		// retry re-attempts unchanged state — deliberate insurance, at the
		// cost of one more UpsertMany call per pass, not a correctness
		// requirement.
		if len(blocked) == len(queue) && !descending {
			// Before reporting anything, free the slots whose holder is a file a
			// complete walk confirmed gone and only its tombstone still pins
			// (#375). Done here, at the stall, because this is the one point the
			// argument below makes the snapshot's holders trustworthy; the reap
			// only deletes rows that snapshot named, so it stays trustworthy for
			// whatever is still blocked afterwards.
			if !reapTried {
				reapTried = true
				if ids := reapableHolders(blocked, holders, rp.reapable); len(ids) > 0 {
					reaped, err := rp.scanner.db.MediaFiles().ReapTombstonedIDs(ctx, rp.lib.ID, ids)
					if err != nil {
						return nil, changed, err
					}
					if reaped > 0 {
						// The reaped episode sat in a blocked file's season, so its
						// series is the one reconcileSeries stamps for this.
						changed = true
						rp.scanner.logger.InfoContext(ctx, "reaped tombstoned files holding a slot a present file claims",
							"library", rp.lib.ID, "count", reaped)
						queue = blocked
						continue
					}
				}
			}
			// A cycle — a blocked row whose slot is held by another blocked
			// row, which wants a slot the first holds, and so on round — is
			// broken by moving one member out of the way. Paths alone never
			// make one, since a file keeps its number until it is renamed into
			// another identity; embedded numbers do, two files trading tves
			// without either path changing (#599).
			if !parkTried {
				parkTried = true
				parked, err := rp.scanner.parkCycles(ctx, blocked, holders, parking)
				if err != nil {
					return nil, changed, err
				}
				if parked > 0 {
					changed = true
					queue = blocked
					continue
				}
			}
			// Neither direction freed anything, so no later pass will either.
			// holders still describes the index correctly here even though
			// passes above may have written rows: naming's per-parse
			// duplicate check and one season number per folder together mean
			// no row this run wrote can be the one blocking a loser, so
			// nothing this loop did can have moved the true holder out from
			// under this pre-write snapshot. isSameScanRival then judges each
			// loser by that holder: a same-scan rival, or a row left standing.
			// A queued sibling whose own move was blocked never wrote, so the
			// snapshot still names it at its old slot (#468). A parked row is
			// the one row this loop moves out from under the snapshot, and it
			// cannot mislead it: every slot it held is wanted only by a member
			// of its own cycle, and a cycle unrolls whole once one member is
			// parked, so no loser reported here wants a slot a parked row held.
			findings := make([]finding, 0, len(blocked))
			slotHeld := 0
			for _, item := range blocked {
				slot := episodeSlot{item.episode.SeasonID, item.episode.EpisodeNumber}
				holder, held := holders()[slot]
				reason := ReasonEpisodeSlotHeld
				if isSameScanRival(holder, held, item.episode, parsedPaths) {
					reason = naming.ReasonDuplicateEpisode
				}
				// Of the reasons isSlotHeld accepts, only ReasonEpisodeSlotHeld can
				// occur in this batch; the folder aggregate is added by the fold below.
				if isSlotHeld(reason) {
					slotHeld++
				}
				findings = append(findings, finding{item.path, reason})
			}
			// #298: a dot-rename plus a same-numbered replacement folder can cheaply
			// block up to maxSeriesFolderFiles files. Past maxEpisodeSlotHeldFindings,
			// every slot-held finding is withdrawn for the one aggregate, not just
			// those beyond it; duplicate findings stay.
			if slotHeld > maxEpisodeSlotHeldFindings {
				aggregated := make([]finding, 0, len(findings)-slotHeld+1)
				for _, item := range findings {
					if !isSlotHeld(item.reason) {
						aggregated = append(aggregated, item)
					}
				}
				findings = append(aggregated, finding{folder, ReasonEpisodeSlotHeldTruncated})
			}
			slices.SortFunc(findings, func(a, b finding) int { return cmp.Compare(a.path, b.path) })
			return findings, changed, nil
		}
		queue = blocked
	}
	return nil, changed, nil
}

// parkingSlots hands out episode numbers no row in a season holds or is
// queued to take, one season at a time, for parkCycles.
type parkingSlots struct {
	// next is, per season row identifier, the number the next park in that
	// season takes: one past everything the index held there and everything
	// the queue wants there, advanced past each number handed out.
	next map[string]int
	// wanted is the highest episode number the call's whole queue wants in
	// each season, by season row identifier.
	wanted map[string]int
	// holders is the index's pre-write slot snapshot, read the first time a
	// season is asked for, so a call that never parks never pays for it.
	holders func() map[episodeSlot]slotHolder
}

// newParkingSlots seeds parkingSlots from a writeEpisodes call's whole queue
// and the index's holders, before any of the queue is written.
func newParkingSlots(queue []pendingEpisode, holders func() map[episodeSlot]slotHolder) *parkingSlots {
	wanted := make(map[string]int)
	for _, item := range queue {
		wanted[item.episode.SeasonID] = max(wanted[item.episode.SeasonID], item.episode.EpisodeNumber)
	}
	return &parkingSlots{next: make(map[string]int), wanted: wanted, holders: holders}
}

// take returns a free episode number in the season seasonID names and marks
// it taken.
func (p *parkingSlots) take(seasonID string) int {
	number, seeded := p.next[seasonID]
	if !seeded {
		number = p.first(seasonID)
	}
	p.next[seasonID] = number + 1
	return number
}

// first is the first number a season hands out: one past the highest number
// the queue wants there and the highest the index held there.
func (p *parkingSlots) first(seasonID string) int {
	highest := p.wanted[seasonID]
	for slot := range p.holders() {
		if slot.seasonID == seasonID {
			highest = max(highest, slot.number)
		}
	}
	return highest + 1
}

// parkCycles breaks every slot cycle among blocked, a fully stalled pass's
// rows, and returns how many rows it parked to do so.
//
// Each blocked row points at the blocked row whose stored row holds the slot
// it wants, or at nothing when the holder is not one of them; since a slot
// has one holder and naming lets one row want it, the links form chains and
// cycles and nothing else, and one walk with a mark per row finds every cycle
// in time linear in blocked. A chain that ends anywhere but back at itself —
// at a row this call never queued, a withheld claimant's or a stale one's — is
// left to be reported as it always was: parking a link of it would renumber
// rows that have no way into their own slot (#468). Rows are walked in
// blocked's order — the ascending pass's — and each cycle parks the first
// member that walk meets, so the choice is the same on every scan.
//
// A parked member is written at a parking number in the season it is moving
// to — a slot nothing held and nothing in this call wants — which frees the
// slot its stored row sat in. Every cycle's member is parked in the one
// UpsertMany, so a season retagged into many independent swaps costs a
// constant number of passes rather than a few per swap. The retry then writes
// the rows that wanted those slots, each cycle unrolls as a chain, and the
// parked members are written into their own wanted slots last. Between those
// writes a parked row reads at its parking number, which a client listing the
// season in that instant may see; the scan's last write for the series leaves
// it where it belongs. No write this loop makes afterwards can close a new
// cycle — a written row leaves the queue, and the slots the rest want do not
// change — which is why writeEpisodes parks only once.
//
// A parked member keeps every other field of the row it wants, so the park is
// the same row one number off rather than a different one, and its
// identifier — what progress joins on — does not move. A park that itself
// conflicts, which a correct parking number makes impossible, is simply not
// counted: its cycle stays blocked and is reported as it would have been.
func (s *Scanner) parkCycles(
	ctx context.Context,
	blocked []pendingEpisode,
	holders func() map[episodeSlot]slotHolder,
	parking *parkingSlots,
) (int, error) {
	queued := make(map[string]int, len(blocked))
	for i, item := range blocked {
		queued[item.episode.MediaFileID] = i
	}
	next := make([]int, len(blocked))
	for i, item := range blocked {
		next[i] = -1
		holder, held := holders()[episodeSlot{item.episode.SeasonID, item.episode.EpisodeNumber}]
		if !held {
			continue
		}
		if j, inQueue := queued[holder.fileID]; inQueue && j != i {
			next[i] = j
		}
	}

	// walkedBy records which start's walk first reached each row, 0 meaning
	// none yet: meeting a row the same walk already reached means the walk has
	// closed a cycle, while meeting one an earlier walk reached means it has
	// joined a path already accounted for.
	walkedBy := make([]int, len(blocked))
	var parked []library.Episode
	for start := range blocked {
		at := start
		for at >= 0 && walkedBy[at] == 0 {
			walkedBy[at] = start + 1
			at = next[at]
		}
		if at < 0 || walkedBy[at] != start+1 {
			continue
		}
		// at is on the cycle this walk closed, and the first of its members
		// the walk met.
		park := blocked[at].episode
		park.EpisodeNumber = parking.take(park.SeasonID)
		parked = append(parked, park)
	}
	if len(parked) == 0 {
		return 0, nil
	}

	results, err := s.db.Episodes().UpsertMany(ctx, parked)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, result := range results {
		if result.Err != nil {
			if !errors.Is(result.Err, storage.ErrConflict) {
				return count, result.Err
			}
			continue
		}
		count++
	}
	return count, nil
}

// reapableHolders returns the media_file identifiers, sorted and without
// repeats, of the holders of blocked's slots that reapable names — the
// tombstoned rows writeEpisodes may reap early. Sorted so the batch handed to
// ReapTombstonedIDs is the same on every scan of the same tree. A slot with no
// holder in the snapshot contributes nothing. A nil or empty reapable returns
// nil without calling holders, so a root whose removal pass was skipped never
// pays for slotHolders here.
func reapableHolders(blocked []pendingEpisode, holders func() map[episodeSlot]slotHolder, reapable map[string]struct{}) []string {
	if len(reapable) == 0 {
		return nil
	}
	bySlot := holders()
	var ids []string
	for _, item := range blocked {
		holder, held := bySlot[episodeSlot{item.episode.SeasonID, item.episode.EpisodeNumber}]
		if !held {
			continue
		}
		if _, gone := reapable[holder.fileID]; gone {
			ids = append(ids, holder.fileID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// isSameScanRival reports whether a file writeEpisodes could not place is
// blocked by a same-scan rival rather than by a row this scan left standing:
// holder, when held, is the slot's pre-write holder from slotHolders, and
// blocked is the episode that wanted the slot.
//
// An unheld slot — one slotHolders could not attribute to any file — is never
// a rival: ReasonEpisodeSlotHeld is the safer answer to be wrong in. A holder
// whose path parsedPaths never reached belongs to a file this scan's own
// protections excluded from the queue, and the blocked file gets
// ReasonEpisodeSlotHeld. A holder parsedPaths does list, with the same number
// as written as blocked, is a rival this scan parsed and rejected itself,
// which already has its own naming reason for that; reusing
// naming.ReasonDuplicateEpisode for the blocked file — the pre-#268 answer —
// keeps one condition to one explanation rather than adding a second,
// misleading one. A parsed holder with a different number as written is a
// stale row left behind by a renumber, not a rival — whether naming withheld
// its file from the queue or writeEpisodes queued it and its own move was
// blocked in turn — and the blocked file gets ReasonEpisodeSlotHeld too
// (#427, #468).
//
// parsedPaths is taken as writeEpisodes takes it, unevaluated, and is called
// only once a holder has passed the cheaper checks, so the set is still built
// no earlier than a stall that needs it.
func isSameScanRival(holder slotHolder, held bool, blocked library.Episode, parsedPaths func() map[string]struct{}) bool {
	if !held || holder.written != episodeWritten(blocked) {
		return false
	}
	_, sawThisRun := parsedPaths()[holder.path]
	return sawThisRun
}

// episodeUnchanged reports whether a stored episode already says what the scan
// would write.
//
// SeriesID is deliberately not compared. An episode is looked up by the file it
// plays from, and a file cannot change series without changing the folder it
// lives under — which makes it a different path, a different media_file row, and
// so a different episode altogether.
func episodeUnchanged(have, want library.Episode) bool {
	return have.SeasonID == want.SeasonID &&
		have.SeasonNumber == want.SeasonNumber &&
		have.EpisodeNumber == want.EpisodeNumber &&
		samePtr(have.AbsoluteNumber, want.AbsoluteNumber) &&
		have.Title == want.Title &&
		samePtr(have.DurationSeconds, want.DurationSeconds) &&
		samePtr(have.ImageID, want.ImageID) &&
		samePtr(have.Description, want.Description) &&
		// INVARIANT: EpisodeRepo.ListByLibraryIncludingTombstoned must load genres, or
		// every episode with any is rewritten on each scan. Order counts: position is stored.
		slices.Equal(have.Genres, want.Genres)
}

// prune removes the season and series rows nothing points at any more.
//
// The cascade from media_file reaches an episode but not the season it hung
// from, so a season folder emptied on the mount would otherwise leave a row a
// series listing still counts. Seasons go first: a series is empty only once its
// last season has gone.
//
// It runs for a truncated root too, and is correct there only because no
// episode below the cut was deleted — a walk that removed some of what it never
// reached and kept the rest is the one shape this could not survive. See
// scanRoot, which is where that holds. A root whose pruned-byte budget ran out
// holds for the same reason without a cut being involved at all: scanRoot
// skips the removal pass there too, so nothing was deleted for a season to be
// left short of. A skipped subtree holds by the same
// argument through a different route: removeVanished leaves its rows
// standing, so the seasons hanging off them are never emptied and never
// collected here.
func (rp *rootPass) prune(ctx context.Context) error {
	seasons, err := rp.scanner.db.Seasons().DeleteEmptyForLibrary(ctx, rp.lib.ID)
	if err != nil {
		return err
	}
	series, err := rp.scanner.db.Series().DeleteEmptyForLibrary(ctx, rp.lib.ID)
	if err != nil {
		return err
	}

	if seasons > 0 || series > 0 {
		rp.scanner.logger.InfoContext(ctx, "removed empty seasons and series",
			"library", rp.lib.Name, "seasons", seasons, "series", series)
	}
	return nil
}

// seriesImage picks the image a series carries.
//
// A series has no media file of its own, so it borrows one of its episodes'.
// That is sound because an image identifier addresses a file rather than an
// owner: a series and its first episode may hold the same value and point at one
// cached frame, which is a saving rather than a conflict.
//
// The pick is the earliest episode that has an image after this scan — lowest
// season, then lowest episode number. No sort happens here: internal/naming returns
// seasons ascending by number and their episodes ascending by episode number, so
// the first candidate the walk meets is the earliest, and the pick does not
// depend on the order a map was walked in.
//
// What an episode "has" is the image its row will carry after this scan, not the
// one this scan extracted. The two differ exactly when an extraction failed, and
// taking the fresh map alone is what makes the difference visible: the episode
// keeps its stored picture through carryImage, so a series reading only this
// run's results would step over an episode that still has a frame and adopt the
// next one's. It would then step back on the following scan, once the extraction
// succeeded again — a library that churns every night without anyone touching
// it, writing a row and moving an updated_at each way.
//
// So a series keeps the image it already has for as long as that image is still
// some episode's. It lets go when no episode carries that identifier any more —
// because the episode left the library, or because its file changed and now
// derives a different one — which are the cases where holding on would leave a
// series pointing at a frame nothing else refers to.
//
// That is also what carries a series through a scan its deployment could not
// extract anything for. A run with no ffmpeg produces an empty map, but every
// episode still offers the image its own row holds, so the stored value is still
// matched and the series keeps its picture rather than being blanked — which is
// carryImage's rule reaching a series that is not written through carryImage.
//
// Nil when no episode has an image at all: either the series has never been
// thumbnailed, or the episode it borrowed from has left and nothing below it has
// a picture to offer instead. The stored value is deliberately not kept in that
// second case — it names a frame no episode refers to any more.
func seriesImage(
	parsed naming.ParsedSeries,
	current map[string]library.MediaFile,
	index rootIndex,
	images map[string]string,
	stored *string,
) *string {
	var pick *string

	for _, season := range parsed.Seasons {
		for _, episode := range season.Episodes {
			file, indexed := current[episode.Path]
			if !indexed {
				continue
			}
			// The image the episode's own row will end up carrying, which is not
			// the same as the one this run extracted. An episode whose extraction
			// failed keeps its stored picture through carryImage, and the series
			// has to see that same value or it would walk away from an episode
			// that still has a perfectly good frame. An episode with no row yet
			// reads as the zero Episode, whose nil ImageID is nothing to keep.
			effective := carryImage(images, file.ID, index.episodes[file.ID].ImageID)
			if effective == nil {
				continue
			}
			// The stored image is still one this series owns, so it stands.
			// Checked inside the walk rather than against a set built first,
			// because the walk is already visiting exactly the episodes that
			// could hold it.
			if stored != nil && *stored == *effective {
				return stored
			}
			// No break once a pick is found: the stored image may belong to an
			// episode further down, and stopping here would never meet it — which
			// is the anti-churn rule above, defeated by the obvious optimisation.
			if pick == nil {
				pick = effective
			}
		}
	}
	// Reaching here means the stored image matched no episode's — the sticky
	// return above is what keeps it when it did, and that is what carries a
	// series through a scan its deployment could not extract anything for, since
	// each episode still offers the image its own row holds.
	//
	// So a nil pick here does not mean "this run was unlucky". It means no
	// episode of this series has an image at all, and the stored one therefore
	// belongs to a file that has left the library. Returning it would keep the
	// series pointing at a frame nothing else refers to — which the sweep is then
	// obliged to preserve, since a referenced identifier is exactly what it will
	// not collect, and which a household that deleted the episode would still be
	// shown. Letting go is what releases the frame.
	return pick
}
