package scanner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// finding is a path the scan could not place, before a library and a clock are
// attached to it. It is the internal half of a library.UnmatchedFile, and exists
// so that the walk, the probe and the parser can all report in the same shape
// without any of them needing to know the root's identifier.
type finding struct {
	// path is the file's path below the root — or a series folder's name, for a
	// finding about the folder rather than about one file in it, or empty for a
	// finding no single path is responsible for: a path that was not below the
	// root at all, and the walk's own truncation.
	path string
	// reason is one of this package's or internal/naming's reason constants, or
	// a message ffprobe composed about the file.
	reason string
}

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
	// then by season number.
	seasons map[string]map[int]library.Season
	// episodes are the episodes of a series root, keyed by the file they play
	// from.
	episodes map[string]library.Episode
}

// scanRoot walks one root and reconciles it into the index.
//
// The order of the passes is the design, and none of them commutes:
//
//   - The walk comes first and may abort the whole root, for a directory it
//     could not read — nothing below it runs, because a walk that got that
//     little done cannot be reconciled at all. A walk that ran to the end but
//     hit its own size bound is a different case: everything below it still
//     runs, with two exceptions. The removal pass is skipped, since a truncated
//     walk has seen none of the files past its cut and would otherwise delete
//     every one of them. And the empty-root refusal does not apply, because a
//     root whose whole budget went to entries this server does not index
//     reports no files seen while being nothing like empty — refusing it would
//     fail a scan that can otherwise complete, and take the run's thumbnail
//     sweep down with it.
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
// cache — the ones extracted this run and the ones already there that it found —
// for the scan-wide sweep to spare. It is filled rather than returned because it is
// scan-wide state that no single root owns, and because a root that fails part
// way through has still put real files on disk that the sweep must not treat as
// orphans.
func (s *Scanner) scanRoot(
	ctx context.Context,
	lib library.Library,
	mode scanMode,
	produced map[string]struct{},
) (LibrarySummary, []library.UnmatchedFile, error) {
	summary := LibrarySummary{LibraryID: lib.ID, Name: lib.Name, Type: lib.Type}

	walked, err := s.walkRoot(ctx, lib)
	if err != nil {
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
		return summary, nil, err
	}

	// FilesSeen counts indexed extensions only, so a root that walked cleanly but
	// holds nothing this server plays is refused here too, not just an empty one.
	if summary.FilesSeen == 0 && len(index.files) > 0 && !walked.truncated {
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
			// complete, and the refusal blocks the whole run's thumbnail
			// sweep along with it.
			return summary, nil, errRootEmptied
		}
		// Logged before anything is deleted rather than after, so that a run
		// interrupted partway through the removal still left the record of what
		// it was doing. A warning on a run that succeeds, because this is the
		// one thing a later scan cannot put back: the rows go, the titles go
		// with them, and the progress that pointed at those titles is stranded.
		s.logger.WarnContext(ctx, "emptying a library root that walked to nothing, as the request allowed",
			"library", lib.Name, "files", len(index.files))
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
		return summary, nil, err
	}

	current, present, probeFindings, err := s.applyProbes(ctx, lib, walked, index, probes, &summary)
	if err != nil {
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
	var removed []library.MediaFile
	if !walked.truncated {
		removed, err = s.removeVanished(ctx, index, present, &summary)
		if err != nil {
			return summary, nil, err
		}
	}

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
		parseFindings, err = s.reconcileSeries(ctx, lib, current, removed, index, images, &summary)
	} else {
		parseFindings, err = s.reconcileMovies(ctx, lib, current, index, images)
	}
	if err != nil {
		return summary, nil, err
	}

	// The accumulation order is what the deduplication below preserves: a file
	// that failed to be read and also failed to parse is reported as unreadable,
	// which is the more actionable of the two.
	findings := slices.Concat(walked.findings, probeFindings, parseFindings)
	unmatched := attribute(lib.ID, time.Now(), dedupeFindings(findings))

	if err := s.db.UnmatchedFiles().ReplaceForLibrary(ctx, lib.ID, unmatched); err != nil {
		return summary, nil, err
	}
	return summary, unmatched, nil
}

// loadRoot reads what the index already holds for a root, before anything is
// written to it.
//
// The files come back in one query however large the root is, which is what
// stops change detection from becoming a lookup per file. The series tables cost
// two queries per series on top of that, which is a tens-of-rows problem rather
// than a thousands-of-files one — but it is a query count that grows, and is the
// first thing to batch if a household's library ever makes it matter.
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
	index.seasons = make(map[string]map[int]library.Season, len(all))
	index.episodes = make(map[string]library.Episode)

	for _, series := range all {
		index.series[series.FolderName] = series

		seasons, err := s.db.Seasons().ListBySeries(ctx, series.ID)
		if err != nil {
			return rootIndex{}, err
		}
		byNumber := make(map[int]library.Season, len(seasons))
		for _, season := range seasons {
			byNumber[season.Number] = season
		}
		index.seasons[series.ID] = byNumber

		episodes, err := s.db.Episodes().ListBySeries(ctx, series.ID)
		if err != nil {
			return rootIndex{}, err
		}
		for _, episode := range episodes {
			index.episodes[episode.MediaFileID] = episode
		}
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
func (s *Scanner) applyProbes(
	ctx context.Context,
	lib library.Library,
	walked walkResult,
	index rootIndex,
	probes map[string]probeResult,
	summary *LibrarySummary,
) (map[string]library.MediaFile, map[string]struct{}, []finding, error) {
	current := make(map[string]library.MediaFile, len(walked.files))
	present := make(map[string]struct{}, len(walked.files)+len(walked.retained))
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
// It is also where rootIndex's snapshot stops being a description of the index:
// nothing below this point may consult index.files expecting it to be current.
//
// The rows come back because the caller cannot reconstruct them afterwards: the
// series that lost an episode has to be stamped as changed, and by then the
// episode row that named it is gone.
func (s *Scanner) removeVanished(
	ctx context.Context,
	index rootIndex,
	present map[string]struct{},
	summary *LibrarySummary,
) ([]library.MediaFile, error) {
	var removed []library.MediaFile

	for _, stored := range index.files {
		if _, still := present[stored.RelativePath]; still {
			continue
		}
		if err := s.db.MediaFiles().Delete(ctx, stored.ID); err != nil {
			return nil, err
		}
		removed = append(removed, stored)
		summary.FilesRemoved++
	}
	return removed, nil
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
// (library_id, path), and two of the reasons are reported with an empty path —
// a path that is not relative, and a walk that stopped at its own bound — so
// two such entries under one root would collide inside ReplaceForLibrary's
// single transaction and take the whole root's report down with them. And a
// stable order is what makes two scans of an unchanged library produce the
// same report, which is the only way a household can tell that nothing
// changed.
//
// The first reason for a path wins, so the caller's accumulation order is the
// precedence. Which settles the empty-path case above: the walk can only record
// a non-relative path before it stops at its bound, never after, so on the
// vanishingly rare root that produced both it is the truncation notice that is
// dropped and the non-relative path that is reported. Only the report line goes
// missing. The cut itself is carried by walkResult.truncated, which is what
// scanRoot reads to skip the removal pass, so nothing about how the root is
// reconciled turns on which of the two entries survived here.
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
