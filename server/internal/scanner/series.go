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
const maxEpisodeSlotHeldFindings = 50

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
// walkTruncated is whether the root's own walk stopped short of the whole
// mount — the caller's walkResult.truncated — and prunedIncomplete is
// whether the walk instead ran to that end but spent maxPrunedBytes along the
// way — the caller's walkResult.prunedIncomplete. Both reach every
// naming.ParseSeries call this run, OR'd together with the folder's own
// cappedFolders membership and with skipped's verdict for that folder into
// the single truncated argument that call takes: any of the four means a
// folder's file list may be missing a season ParseSeries has no way to know
// was ever there, so none of them is allowed to anchor-chain this run. See
// ParseSeries's own doc for what that costs. The first two are the widest —
// each is a statement about the root, so it withholds the anchor from every
// series under it — where cappedFolders and skipped are scoped to the one
// folder they describe.
//
// prunedIncomplete joining walkTruncated here, rather than being read off
// skipped alone, is what #295 closes: see skipped's own doc immediately below
// for the gap and why a folder-scoped answer cannot cover it.
//
// skipped is scanRoot's own skippedSet: the relative path of every subtree
// the walk pruned rather than enumerated, plus every directory scanRoot
// recognised as dot-renamed rather than deleted. Nothing below such a path
// was enumerated, so a season that went missing that way is missing from
// current — and the other two signals can both stay silent about it, since
// the walk may otherwise have run to the end and the folder that lost a
// season can be well under the cap. Reducing this to the top-level segment of
// each entry and checking a series folder against that is the only thing left
// that can tell a season the scan did not look at from one the library does
// not have.
//
// It is a complete account of what was pruned only while the walk's
// maxPrunedBytes budget held. Past that budget the walk stops recording what
// it prunes, so a season pruned past it can be invisible to skipped the same
// way it is invisible to current: present in neither, and so indistinguishable
// from a folder that genuinely holds no more seasons than the ones that
// arrived. Before #295, that meant the folder over it could still chain an
// anchor across the gap and number a season off one that was not the season
// it actually followed, with skippedFolders — reduced from this very
// parameter — having nothing to say about it. prunedIncomplete above is what
// closes that: rather than trying to tell, from this set alone, which folder
// a missing prefix belonged to, the caller falls back to the same root-wide
// answer walkTruncated already gives once the account behind this parameter
// can no longer be trusted at all.
//
// The numbering-mode override each folder is parsed under comes from
// s.numberingOverrides, looked up by this root's configured name and then by
// the folder's own name. A folder nothing names is parsed under the zero
// Override, which forces nothing, so a Scanner configured with none behaves as
// it did before the option existed. The lookup is by name in both positions,
// and neither is checked against anything: an override for a series this root
// does not hold, or for a season that folder does not have, matches nothing and
// is not a finding — see config.Library.NumberingOverrides for why that is the
// contract rather than an omission. It is not silent, though: once the folder
// loop below is done, logUnmatchedOverrides logs once per configured entry
// under this library's name that this scan never matched to a folder or
// season, which is the operator-facing side of that same contract (#306).
//
// Series folders whose names render alike are withheld before any of that:
// naming.ClaimSeriesFolders picks them out of this scan's folders, their files
// are reported instead of parsed, and neither the folder loop nor the override
// lookup ever sees them, so an indexed series under either spelling keeps its
// rows and takes no updates while the collision stands (#414).
//
// images are the thumbnails this scan cached, keyed by media file identifier.
// Episodes take theirs through carryImage; the series takes one of its
// episodes', through seriesImage.
//
// It writes more than episode rows, and the last of these deletes: series and
// season rows for every folder it could place, an updated_at stamp on each
// series this run changed or that lost an episode to the removal pass,
// summary.AmbiguousSeasons, and finally a prune of the seasons and series
// nothing points at any more.
func (s *Scanner) reconcileSeries(
	ctx context.Context,
	lib library.Library,
	current map[string]library.MediaFile,
	removed []library.MediaFile,
	walkTruncated bool,
	prunedIncomplete bool,
	skipped skippedPrefixes,
	index rootIndex,
	images map[string]string,
	summary *LibrarySummary,
) ([]finding, error) {
	var findings []finding
	ambiguous := 0

	// A series that lost an episode has changed, even though nothing below it
	// will be written this run. Driven off the rows the removal pass actually
	// deleted rather than off what the walk found: a file whose stat failed is
	// missing from current but keeps its row, and stamping its series would move
	// an updated_at that nothing behind it moved. The mapping from a file to its
	// series comes from the snapshot taken before the removal, which is the only
	// place it still exists.
	// An empty removed is not ambiguous: scanRoot skips the removal pass outright
	// on a truncated walk, and there too nothing was deleted to stamp a series for.
	touched := make(map[string]struct{})
	for _, stored := range removed {
		if episode, wasEpisode := index.episodes[stored.ID]; wasEpisode {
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
	holders := sync.OnceValue(func() map[episodeSlot]string { return slotHolders(index) })

	// Sorted rather than ranged over directly: once a folder can overflow
	// maxSeriesFolderFiles below, which paths get kept has to be the same on
	// every scan of an unchanged library, not whatever a map's randomised
	// iteration order happened to keep this run. A lexical sort of the full
	// path also clusters every path under one folder together in their own
	// relative order, so "the first maxSeriesFolderFiles paths reached per
	// folder" already means "that folder's own first maxSeriesFolderFiles
	// paths, by path" — no extra bookkeeping needed to get there.
	paths := slices.Sorted(maps.Keys(current))

	folders := make(map[string][]string)
	// Named for what it feeds below, cappedHere, rather than reusing
	// series_internal_test.go's own truncatedFolders — a same-named test helper
	// this function never calls, but a shared name inside one package is one
	// more thing a reader has to keep straight between the two files.
	cappedFolders := make(map[string]struct{})
	for _, relPath := range paths {
		folder, below, nested := strings.Cut(relPath, "/")
		if !nested {
			// A file lying directly in the series root has no series folder to
			// belong to, let alone a season one. It is never handed to
			// ParseSeries, which validates the folder name it is given and would
			// reject the entire batch along with it.
			findings = append(findings, finding{relPath, naming.ReasonNoSeasonFolder})
			continue
		}
		// INVARIANT: the cut is lexical, not numeric — the season straddling it, or
		// one that sorts after it, can be dropped entirely from what ParseSeries
		// sees (README "Episode numbering"). cappedFolders below is what stops
		// that from also corrupting a neighbouring season's anchor.
		if len(folders[folder]) >= maxSeriesFolderFiles {
			// Not appended, and not reported per file: reporting each one
			// individually would be exactly the flood this cap exists to avoid.
			// One entry per folder, below, says which folder and leaves it there.
			cappedFolders[folder] = struct{}{}
			continue
		}
		// The folder segment is stripped here and internal/naming joins it back
		// on, so every path it returns is root-relative — the key current holds.
		folders[folder] = append(folders[folder], below)
	}
	for _, folder := range slices.Sorted(maps.Keys(cappedFolders)) {
		findings = append(findings, finding{folder, ReasonSeriesFolderTruncated})
	}

	// Lookalike series folders are taken out of folders before anything else
	// reads it, so neither ParseSeries, parsedPaths nor the override lookup
	// below ever sees them: each is withheld whole, and every file below it is
	// reported instead (#414). Rows an earlier scan wrote for either spelling
	// are left alone, as for a withheld season; the prune only removes a series
	// nothing points at, and a file still present keeps its row — only one the
	// removal pass found gone loses it, withheld or not.
	//
	// A capped folder is compared on its name like any other and withheld the same,
	// but only its kept paths get a row; the rest sit under its truncation row above.
	withheldFolders, lookalikes := naming.ClaimSeriesFolders(folders)
	for _, item := range lookalikes {
		findings = append(findings, finding{item.Path, incumbentReason(item, current, index)})
	}
	for folder := range withheldFolders {
		delete(folders, folder)
	}

	// parsedPaths is every path handed to naming.ParseSeries this run, not
	// current — a file past maxSeriesFolderFiles' cut keeps its row and its
	// slot but drops out here, one loop later. See writeEpisodes's own doc for
	// why the distinction matters (#268).
	//
	// Rebuilt from folders — the folder/below pairs the loop above already
	// kept for exactly the same reason (a path that passed the same cap) —
	// rather than collected inline in that loop, and wrapped in sync.OnceValue
	// so the second pass over the same information only happens inside
	// writeEpisodes's stall branch, which a scan of an unchanged library never
	// reaches.
	parsedPaths := sync.OnceValue(func() map[string]struct{} {
		m := make(map[string]struct{}, len(paths))
		for folder, belows := range folders {
			for _, below := range belows {
				m[folder+"/"+below] = struct{}{}
			}
		}
		return m
	})

	// Reduced to skipped's top-level segments once here rather than searched
	// per folder below: a series folder is always a top-level segment itself
	// (paths is cut the same way folders is built, two loops up), so the two
	// only ever need to agree at that level, and a skipped season path several
	// levels deep collapses to the one segment that can actually match. This
	// also folds in the case skippedPrefixes' own doc calls out — a series
	// folder both enumerated and skipped, from a handle that failed partway
	// through a batched read — since Cut leaves a path with no separator
	// unchanged as its own single segment.
	skippedFolders := make(map[string]struct{}, len(skipped))
	for path := range skipped {
		top, _, _ := strings.Cut(path, "/")
		skippedFolders[top] = struct{}{}
	}

	// overridesForLib is this library's configured numbering overrides, keyed
	// by series folder name — s.numberingOverrides[lib.Name], read once here
	// rather than on every folder below, since the loop also needs it to
	// build matchedSeries and matchedSeasons for logUnmatchedOverrides once
	// the loop is done.
	overridesForLib := s.numberingOverrides[lib.Name]
	// matchedSeries and matchedSeasons record which of overridesForLib's
	// entries this scan actually consulted: a series folder name the loop
	// below found among folders, and, within it, a season number
	// naming.ParseSeries actually returned for that folder. Built alongside
	// the loop rather than after it, since only the loop knows which folders
	// exist this scan and what they resolved to. logUnmatchedOverrides reads
	// both once the loop ends to report the difference against
	// overridesForLib (#306).
	matchedSeries := make(map[string]struct{}, len(overridesForLib))
	matchedSeasons := make(map[string]map[int]struct{}, len(overridesForLib))

	// Sorted for the same reason paths was: a map's iteration order is
	// randomised and the log lines and report entries below would otherwise
	// vary between two scans of one unchanged library. The paths within a
	// folder need no further sorting here — they arrived in path order from
	// the loop above, and ParseSeries sorts what it returns regardless.
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		// Any of the four causes is enough to make this folder's file list
		// unreliable as a complete account of the series: its own cap may have
		// cut it, the root's walk may have stopped before finishing this folder
		// at all, the walk may have run to its own end but spent maxPrunedBytes
		// along the way, or a season inside it may have been pruned by a skipped
		// subtree — in every case, a set of files a rescan of the same,
		// unchanged tree could enumerate differently. See ParseSeries's own doc
		// for what truncated changes.
		//
		// walkTruncated and prunedIncomplete are both root-wide, though, so
		// either one demotes every absolute season in every series under the
		// root, not only a folder actually cut — upsertSeason and
		// episodeUnchanged then see a changed NumberingMode or EpisodeNumber and
		// rewrite the row, and a later complete scan rewrites it back.
		_, cappedHere := cappedFolders[folder]
		_, skippedHere := skippedFolders[folder]
		truncated := walkTruncated || prunedIncomplete || cappedHere || skippedHere
		override, hasOverride := overridesForLib[folder]
		if hasOverride {
			matchedSeries[folder] = struct{}{}
		}
		parsed, unmatched := naming.ParseSeries(folder, folders[folder], truncated, override)
		for _, item := range unmatched {
			findings = append(findings, finding{item.Path, incumbentReason(item, current, index)})
		}
		if len(parsed.Seasons) == 0 {
			// Nothing below the folder could be placed, and every path is
			// accounted for in the unmatched entries above. Writing a series row
			// with no seasons would put an empty tile in the library, which the
			// prune would then remove again on the next scan.
			continue
		}

		seriesID, changed, err := s.upsertSeries(ctx, lib, parsed, index, images, current)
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
		// that would free its slot, so it would stall and report a file as a
		// duplicate of something that was about to move out of its way.
		var queue []pendingEpisode

		for _, season := range parsed.Seasons {
			if hasOverride {
				if _, wantsOverride := override.Seasons[season.Number]; wantsOverride {
					if matchedSeasons[folder] == nil {
						matchedSeasons[folder] = make(map[int]struct{}, len(override.Seasons))
					}
					matchedSeasons[folder][season.Number] = struct{}{}
				}
			}
			if season.NumberingMode == library.NumberingAmbiguous {
				ambiguous++
				// Logged rather than reported: the contract's scan report counts
				// ambiguous seasons per root but has nowhere to name them, and
				// an operator deciding what to override needs to know which
				// season it was. No path is logged — the folder names are what
				// identify it.
				s.logger.InfoContext(ctx, "a season's episode numbering could not be classified",
					"library", lib.Name, "series", parsed.FolderName, "season", season.FolderName)
			}

			seasonID, seasonChanged, err := s.upsertSeason(ctx, seriesID, season, index)
			if err != nil {
				return nil, err
			}
			if seasonChanged {
				touched[seriesID] = struct{}{}
			}

			queue = append(queue, pendingEpisodes(seriesID, seasonID, season, current, index, images)...)
		}

		episodeFindings, episodeChanged, err := s.writeEpisodes(ctx, folder, queue, holders, parsedPaths)
		if err != nil {
			return nil, err
		}
		findings = append(findings, episodeFindings...)
		if episodeChanged {
			touched[seriesID] = struct{}{}
		}
	}

	s.logUnmatchedOverrides(ctx, lib, overridesForLib, withheldFolders, matchedSeries, matchedSeasons)

	now := time.Now()
	for _, seriesID := range slices.Sorted(maps.Keys(touched)) {
		if err := s.db.Series().Touch(ctx, seriesID, now); err != nil {
			return nil, err
		}
	}

	if err := s.prune(ctx, lib); err != nil {
		return nil, err
	}

	summary.AmbiguousSeasons = &ambiguous
	return findings, nil
}

// logUnmatchedOverrides logs, once per configured entry, every numbering
// override under lib.Name that reconcileSeries' own folder loop never
// consulted this scan — a series overridesForLib names that no folder this
// scan found matched, or, within an otherwise-matched series, a season
// number its override names that no season naming.ParseSeries returned for
// that folder matched.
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
// overrides is s.numberingOverrides[lib.Name] — reconcileSeries' own
// overridesForLib, passed in rather than looked up again. matchedSeries and
// matchedSeasons are what reconcileSeries' folder loop built while it ran;
// see their doc there. withheld is naming.ClaimSeriesFolders' set of lookalike
// series folders, which the loop never reached: an override naming one did
// match a folder, and the scan report already says why its series went
// unwritten, so nothing is logged for it (#414). Nil overrides, from a library
// with none configured, makes this a no-op: ranging over a nil map yields
// nothing to log.
func (s *Scanner) logUnmatchedOverrides(
	ctx context.Context,
	lib library.Library,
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
			s.logger.InfoContext(ctx, "a configured numbering override matched no series folder",
				"library", lib.Name, "series", series)
			continue
		}
		for _, number := range slices.Sorted(maps.Keys(overrides[series].Seasons)) {
			if _, matched := matchedSeasons[series][number]; !matched {
				s.logger.InfoContext(ctx, "a configured numbering override matched no season",
					"library", lib.Name, "series", series, "season", number)
			}
		}
	}
}

// upsertSeries writes a series row when it is new, when its parsed detail moved,
// or when the image it carries did, and returns its identifier either way.
//
// The third case is the one that is easy to miss: a series whose title and year
// are unchanged but which has just acquired its first thumbnail has to be
// written, or the image would be computed on every scan and dropped on every
// scan.
func (s *Scanner) upsertSeries(
	ctx context.Context,
	lib library.Library,
	parsed naming.ParsedSeries,
	index rootIndex,
	images map[string]string,
	current map[string]library.MediaFile,
) (string, bool, error) {
	want := library.Series{
		LibraryID:  lib.ID,
		FolderName: parsed.FolderName,
		Title:      parsed.Title,
		Year:       parsed.Year,
	}

	have, known := index.series[parsed.FolderName]
	var storedImage *string
	if known {
		storedImage = have.ImageID
	}
	want.ImageID = seriesImage(parsed, current, index, images, storedImage)

	if known {
		// ImageID joins the comparison rather than being carried past it. This
		// function returns early on a series whose parsed detail has not moved,
		// and a series that has only just acquired a picture is exactly that —
		// so without the third term the image would be computed and then
		// dropped, on every scan, for ever.
		if have.Title == want.Title && samePtr(have.Year, want.Year) &&
			samePtr(have.ImageID, want.ImageID) {
			return have.ID, false, nil
		}
	}

	stored, err := s.db.Series().Upsert(ctx, want)
	if err != nil {
		return "", false, err
	}
	return stored.ID, true, nil
}

// upsertSeason writes a season row when it is new or its parsed detail moved,
// and returns its identifier either way.
//
// The identifier is threaded to the episodes rather than looked up again,
// because the season row that has just been written is by definition the one
// they belong to — and a season whose folder was renamed keeps its identifier,
// so re-reading it would only be a chance to disagree.
func (s *Scanner) upsertSeason(
	ctx context.Context,
	seriesID string,
	parsed naming.ParsedSeason,
	index rootIndex,
) (string, bool, error) {
	want := library.Season{
		SeriesID:      seriesID,
		Number:        parsed.Number,
		FolderName:    parsed.FolderName,
		Title:         parsed.Title,
		NumberingMode: parsed.NumberingMode,
	}

	have, known := index.seasons[seriesID][parsed.Number]
	if known && have.FolderName == want.FolderName &&
		samePtr(have.Title, want.Title) && have.NumberingMode == want.NumberingMode {
		return have.ID, false, nil
	}

	stored, err := s.db.Seasons().Upsert(ctx, want)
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
// images are this scan's thumbnails, keyed by media file identifier, and an
// episode missing from it keeps whatever its row already held.
func pendingEpisodes(
	seriesID, seasonID string,
	parsed naming.ParsedSeason,
	current map[string]library.MediaFile,
	index rootIndex,
	images map[string]string,
) []pendingEpisode {
	queue := make([]pendingEpisode, 0, len(parsed.Episodes))

	for _, parsedEpisode := range parsed.Episodes {
		file, indexed := current[parsedEpisode.Path]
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

		have, known := index.episodes[file.ID]
		// This scan's image when it produced one, and otherwise whatever the row
		// already held: Upsert writes every column it is given, so rewriting an
		// episode must not throw away the thumbnail a previous scan generated for
		// it. An episode with no row yet has nothing to fall back to.
		var storedImage *string
		if known {
			storedImage = have.ImageID
		}
		want.ImageID = carryImage(images, file.ID, storedImage)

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

// slotHolders maps every slot the index already has a row for, from before
// this scan's own writes touch anything, to the path of the file that row
// belongs to.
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
// set of paths this run actually parsed tells them apart.
//
// Called at most once per reconcileSeries call, from the same rootIndex every
// other change-detection decision in this file already reads — reconcileSeries
// wraps it in sync.OnceValue, so distinguishing the two costs no query beyond
// the one loadRoot already paid for, and no pass over index.episodes on a
// call that never reaches writeEpisodes's stall branch at all.
func slotHolders(index rootIndex) map[episodeSlot]string {
	// The path rather than the identifier: writeEpisodes tests the holder
	// against a set of paths, and an identifier would miss every lookup
	// silently rather than fail to compile.
	pathByID := make(map[string]string, len(index.files))
	for _, file := range index.files {
		pathByID[file.ID] = file.RelativePath
	}

	holders := make(map[episodeSlot]string, len(index.episodes))
	for _, episode := range index.episodes {
		// Cannot miss in practice: episode.media_file_id cascades from
		// media_file, and both maps come from the one loadRoot snapshot, so a
		// live episode row always has a live file row in pathByID. Left as a
		// guard rather than an index anyway — a miss costs only an
		// unattributed slot, which writeEpisodes reads as excluded, the safer
		// of its two answers to be wrong in.
		if path, known := pathByID[episode.MediaFileID]; known {
			holders[episodeSlot{episode.SeasonID, episode.EpisodeNumber}] = path
		}
	}
	return holders
}

// incumbentReason is the reason to report for one of naming.ParseSeries's or
// naming.ClaimSeriesFolders' unmatched entries: its own, except that a
// lookalike claimant already backing an episode in the index is reported
// under the matching *Indexed reason, so the household can tell which of two
// identical-looking paths the library plays (#424, #414).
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
// currently plays" rather than "the one". On a first scan nothing is indexed,
// so nothing is marked.
func incumbentReason(item naming.Unmatched, current map[string]library.MediaFile, index rootIndex) string {
	var indexed string
	switch item.Reason {
	case naming.ReasonConfusableEpisode:
		indexed = ReasonConfusableEpisodeIndexed
	case naming.ReasonConfusableSeasonFolder:
		indexed = ReasonConfusableSeasonFolderIndexed
	case naming.ReasonConfusableSeriesFolder:
		indexed = ReasonConfusableSeriesFolderIndexed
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
// writes rows into slots the files that have not moved yet still hold. The
// removal pass has already freed the slots of files that have gone, so what is
// left is genuinely a shift, and a shift is a chain rather than a cycle: writing
// the end of the chain first frees the next link.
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
// The loop terminates whatever the numbers look like — a pass that frees no slot
// returns. What the shift argument buys is that the files reported at that point
// are genuinely unplaceable rather than victims of the order they were retried
// in — provided every file holding a slot this run wants is itself eligible to
// move. Three of this package's own protections can break that, the same way:
// maxSeriesFolderFiles leaves a file past a series folder's cap with its
// existing row untouched (see reconcileSeries), a removal pass scanRoot
// skipped outright — for a truncated walk, or for a root whose pruned-byte
// budget ran out — leaves every row it would have deleted standing and still
// holding whatever slot it held (see scanRoot), and a file under a subtree
// the walk pruned is absent from current the same way a season is (see
// reconcileSeries's skipped parameter)
// — every case, the file never enters this queue, so if some other file's
// target slot is the one it holds, that link of the chain cannot free. Made
// more likely to fire by #230's and #267's own fixes: a season this run
// reclassifies from absolute to ambiguous has every one of its episodes
// renumbered from its resolved number back to the number as written, which is
// exactly the kind of bulk shift this stall can catch on.
//
// A blocked file defaults to ReasonEpisodeSlotHeld, and is downgraded to
// naming.ReasonDuplicateEpisode only when holders names the slot's holder and
// that holder's path is in parsedPaths — the set of paths this run actually
// handed to naming.ParseSeries, which reconcileSeries builds alongside
// folders and passes down rather than current itself: a file past
// maxSeriesFolderFiles' cut is walked and probed, so it stays in current with
// its row and its slot untouched, and drops out of parsedPaths one loop
// later, in the same way the other two causes never entered current at all.
// A holder present in parsedPaths is one naming.ParseSeries saw this run and
// turned down itself — as a naming.ReasonDuplicateEpisode loser, a claimant of
// a slot withheld as a lookalike (naming.ReasonConfusableEpisode), or a lost
// season-folder claim — which already has its own, truer finding for that;
// naming.ParseSeries's own per-parse duplicate check rules out two files it
// placed as episodes wanting one slot, but says nothing about a file it
// placed and then rejected, whose stale row is exactly as unmovable as an
// excluded one without being the condition ReasonEpisodeSlotHeld describes.
// holders' values and parsedPaths' keys are both root-relative paths for
// exactly this join. See ReasonEpisodeSlotHeld's and slotHolders' own docs
// (#268).
//
// Both are sync.OnceValue-wrapped rather than plain maps: reconcileSeries
// builds them for every call, but this join is the only place either is
// read, and this branch is the one this whole doc comment says a stall makes
// rare. Calling either here is what actually pays for building it, the first
// time, for the whole of this reconcileSeries call.
//
// More than maxEpisodeSlotHeldFindings blocked files reporting
// ReasonEpisodeSlotHeld folds every one of them into a single
// ReasonEpisodeSlotHeldTruncated finding naming the folder instead — never a
// mix of some individual and some aggregated, the same all-or-nothing shape
// ReasonSeriesFolderTruncated already gives reconcileSeries' own cap. A
// naming.ReasonDuplicateEpisode finding in the same blocked batch is
// unaffected either way: it names a same-scan collision naming.ParseSeries
// itself already rejected, not an exclusion this cap exists to bound, and is
// not amplified by the dot-rename mechanism #298 closes this cap against. See
// maxEpisodeSlotHeldFindings' and ReasonEpisodeSlotHeldTruncated's own docs
// for why (#298).
func (s *Scanner) writeEpisodes(
	ctx context.Context,
	folder string,
	queue []pendingEpisode,
	holders func() map[episodeSlot]string,
	parsedPaths func() map[string]struct{},
) ([]finding, bool, error) {
	changed := false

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
		results, err := s.db.Episodes().UpsertMany(ctx, episodes)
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
			// Neither direction freed anything, so no later pass will either.
			// holders still describes the index correctly here even though
			// passes above may have written rows: naming's per-parse
			// duplicate check and one season number per folder together mean
			// no row this run wrote can be the one blocking a loser, so
			// nothing this loop did can have moved the true holder out from
			// under this pre-write snapshot. holders then tells each loser's
			// slot apart by who is still holding it: a path parsedPaths never
			// reached belongs to a file this scan's own protections excluded
			// from the queue, and gets ReasonEpisodeSlotHeld; a path
			// parsedPaths does list is a file this scan parsed and rejected
			// itself, which already has its own naming reason for that, and
			// reusing naming.ReasonDuplicateEpisode here — the pre-#268
			// answer — keeps one condition to one explanation rather than
			// adding a second, misleading one.
			findings := make([]finding, 0, len(blocked))
			slotHeld := 0
			for _, item := range blocked {
				reason := ReasonEpisodeSlotHeld
				slot := episodeSlot{item.episode.SeasonID, item.episode.EpisodeNumber}
				if holder, held := holders()[slot]; held {
					if _, sawThisRun := parsedPaths()[holder]; sawThisRun {
						reason = naming.ReasonDuplicateEpisode
					}
				}
				if reason == ReasonEpisodeSlotHeld {
					slotHeld++
				}
				findings = append(findings, finding{item.path, reason})
			}
			// #298: more than maxEpisodeSlotHeldFindings blocked files reporting
			// ReasonEpisodeSlotHeld would be the flood a dot-rename plus a
			// same-numbered replacement folder can cheaply produce, up to
			// maxSeriesFolderFiles of them — the same shape
			// ReasonSeriesFolderTruncated already avoids for reconcileSeries'
			// own cap. Every individual ReasonEpisodeSlotHeld finding is
			// withdrawn past that count and replaced by one folder-named
			// ReasonEpisodeSlotHeldTruncated finding instead; a
			// naming.ReasonDuplicateEpisode finding in the same blocked batch
			// is left standing either way, since it is not what this cap
			// bounds.
			if slotHeld > maxEpisodeSlotHeldFindings {
				aggregated := make([]finding, 0, len(findings)-slotHeld+1)
				for _, item := range findings {
					if item.reason != ReasonEpisodeSlotHeld {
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
		samePtr(have.ImageID, want.ImageID)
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
func (s *Scanner) prune(ctx context.Context, lib library.Library) error {
	seasons, err := s.db.Seasons().DeleteEmptyForLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}
	series, err := s.db.Series().DeleteEmptyForLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}

	if seasons > 0 || series > 0 {
		s.logger.InfoContext(ctx, "removed empty seasons and series",
			"library", lib.Name, "seasons", seasons, "series", series)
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
			// that still has a perfectly good frame.
			var storedEpisode *string
			if have, known := index.episodes[file.ID]; known {
				storedEpisode = have.ImageID
			}
			effective := carryImage(images, file.ID, storedEpisode)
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
