package scanner

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// titleRoute is what one indexed file becomes this scan.
type titleRoute int

const (
	// routeMovie makes the file a film.
	routeMovie titleRoute = iota
	// routeEpisode makes the file an episode of a series.
	routeEpisode
	// routeSkip indexes no title for the file at all: it says it is a kind
	// this server does not play, a music video or a podcast.
	routeSkip
)

// routeOf decides what file becomes in a root of rootType, from the media kind
// it embeds (#601). The root's type is the default kind, which a file's own
// stik outranks:
//
//   - Movie makes a film, in either root.
//   - TV Show makes an episode, in either root, when the file also carries its
//     show (tvsh), season (tvsn) and episode (tves). show is then the show
//     naming.EmbeddedTitle accepted when the file sits in no series folder —
//     anywhere in a movie root, or loose in a series root — so its series is
//     keyed by the show rather than a folder, and nil otherwise.
//   - TV Show without all three takes the root's type, and missing names the
//     atoms it lacks for the caller's warning.
//   - Any other kind media.ClassifyKind recognises is skipped.
//   - No stik, or one it does not recognise, takes the root's type.
//
// A file must say TV Show to be routed by its show: tvsh, tvsn and tves alone
// change nothing about where a file goes, which keeps every library tagged
// before #601 indexing exactly as it did.
func routeOf(file library.MediaFile, rootType library.Type) (route titleRoute, show *string, missing []string) {
	byRoot := routeMovie
	if rootType == library.TypeSeries {
		byRoot = routeEpisode
	}

	switch media.ClassifyKind(file.TagMediaKind) {
	case media.KindMovie:
		return routeMovie, nil, nil
	case media.KindOther:
		return routeSkip, nil, nil
	case media.KindTVShow:
		// The show is held to the rule the series title is: one that renders
		// as nothing names no series.
		accepted := naming.EmbeddedTitle(file.TagShow)
		if accepted == nil {
			missing = append(missing, "tvsh")
		}
		if file.TagSeason == nil {
			missing = append(missing, "tvsn")
		}
		if file.TagEpisode == nil {
			missing = append(missing, "tves")
		}
		if missing == nil {
			// RelativePath is slash-separated on every platform (relativeTo), so
			// no slash means the file lies directly in the root.
			loose := !strings.Contains(file.RelativePath, "/")
			if rootType != library.TypeSeries || loose {
				return routeEpisode, accepted, nil
			}
			return routeEpisode, nil, nil
		}
		return byRoot, nil, missing
	}
	return byRoot, nil, nil
}

// showKeyOf is the naming.ShowKey of the series file joins by its show, and
// false for a file routeOf does not key by show — a film, a skipped file, or
// an episode whose series is the folder it sits in.
func showKeyOf(file library.MediaFile, rootType library.Type) (string, bool) {
	_, show, _ := routeOf(file, rootType)
	if show == nil {
		return "", false
	}
	return naming.ShowKey(*show), true
}

// routedFiles is one root's indexed files split by what each becomes this
// scan, every map keyed by relative path the way applyProbes' current is.
type routedFiles struct {
	// movies are the files that become films.
	movies map[string]library.MediaFile
	// episodes are the files that become episodes.
	episodes map[string]library.MediaFile
	// skipped are the files of a kind this server does not index.
	skipped map[string]library.MediaFile
}

// indexed is every file that becomes a title, films and episodes together:
// the files a frame is extracted for and a sidecar is read beside.
func (r routedFiles) indexed() map[string]library.MediaFile {
	all := make(map[string]library.MediaFile, len(r.movies)+len(r.episodes))
	maps.Copy(all, r.movies)
	maps.Copy(all, r.episodes)
	return all
}

// reconcileTitles writes the root's titles from rp.routes, and moves every
// file whose kind changed since the last scan from its old title to its new
// one.
//
// The order is what keeps a file from holding two titles, or an episode slot
// from being held by a title that is going:
//
//  1. The movie and episode rows of every skipped file go first, through
//     DropTitles, so the slots they held are free before any episode is
//     written.
//  2. Films are written, from rp.routes.movies, by reconcileMovies.
//  3. A file that was an episode and is now a film settles onto its film:
//     its positions move and its episode row goes, again before any episode
//     is written, so the slot it held is free.
//  4. Series, seasons and episodes are written from rp.routes.episodes, by
//     reconcileSeries on this same pass, when rp.plan is not nil, and
//     seasons and series left empty — by the removal pass or by steps 1 and
//     3 — are pruned at its end.
//  5. A file that was a film and is now an episode settles onto its episode.
//     Films hold no slot, so this can wait until the episode is written.
//
// A settle is skipped when the new title was not written — a film whose name
// and tags yield no title, an episode this scan withheld or blocked — so the
// file keeps its old title, and the positions recorded against it, until a
// scan can place it again. The old row stands in the index snapshot too, and
// an episode row steps 1 and 3 removed is deleted from it, so writeEpisodes'
// slot-holder pass never waits on an episode that is gone.
//
// Of the pass it writes two things, both before step 4 reads them: it deletes
// from rp.index.movies the film of every file step 1 dropped and from
// rp.index.episodes the episode of every file steps 1 and 3 took one from,
// and, when rp.plan is not nil, it sets rp.plan.lost to the series those
// episodes belonged to. It assigns no field of the pass. The findings are
// reconcileMovies' followed by reconcileSeries', and nil on every error
// return.
func (rp *rootPass) reconcileTitles(ctx context.Context) ([]finding, error) {
	// lost is every series that lost an episode in steps 1 and 3, stamped as
	// changed by reconcileSeries alongside those the removal pass emptied.
	lost := make(map[string]struct{})
	forget := func(mediaFileID string) {
		if episode, ok := rp.index.episodes[mediaFileID]; ok {
			lost[episode.SeriesID] = struct{}{}
			delete(rp.index.episodes, mediaFileID)
		}
	}

	var drop []string
	for _, relPath := range slices.Sorted(maps.Keys(rp.routes.skipped)) {
		id := rp.routes.skipped[relPath].ID
		_, film := rp.index.movies[id]
		_, episode := rp.index.episodes[id]
		if film || episode {
			drop = append(drop, id)
		}
	}
	if err := rp.scanner.db.MediaFiles().DropTitles(ctx, drop); err != nil {
		return nil, err
	}
	for _, id := range drop {
		delete(rp.index.movies, id)
		forget(id)
	}

	findings, err := rp.scanner.reconcileMovies(ctx, rp.lib, rp.routes.movies, rp.index, rp.images, rp.desc)
	if err != nil {
		return nil, err
	}

	settled, err := rp.scanner.db.MediaFiles().SettleKinds(ctx, kindChanges(rp.routes.movies, rp.index.episodes, library.ItemMovie))
	if err != nil {
		return nil, err
	}
	for _, change := range settled {
		forget(change.MediaFileID)
	}

	if rp.plan != nil {
		rp.plan.lost = lost
		seriesFindings, err := rp.reconcileSeries(ctx)
		if err != nil {
			return nil, err
		}
		findings = append(findings, seriesFindings...)
	}

	if _, err := rp.scanner.db.MediaFiles().SettleKinds(ctx, kindChanges(rp.routes.episodes, rp.index.movies, library.ItemEpisode)); err != nil {
		return nil, err
	}
	return findings, nil
}

// kindChanges is a KindChange to to for every file in files that still has a
// title in old — the other kind's titles, keyed by media file identifier — in
// path order.
func kindChanges[T any](files map[string]library.MediaFile, old map[string]T, to library.ItemType) []storage.KindChange {
	var changes []storage.KindChange
	for _, relPath := range slices.Sorted(maps.Keys(files)) {
		id := files[relPath].ID
		if _, ok := old[id]; ok {
			changes = append(changes, storage.KindChange{MediaFileID: id, To: to})
		}
	}
	return changes
}

// routeFiles splits current by routeOf, and logs each file it skips and each
// TV-Show-tagged file it cannot place as one.
//
// Both lines are written only for a file probed this scan — probes names it
// and its row was written from the probe — because an unchanged file carries
// the same tags into every rescan, and a line per file per scan would bury
// the one that matters in a log nobody reads twice. A full scan probes every
// file, so it logs every one of them again. The skip is Info, since a music
// video in a film library is a choice the household made; the incomplete tag
// set is Warn, since the file meant to be an episode and is not one.
func (s *Scanner) routeFiles(
	ctx context.Context,
	lib library.Library,
	current map[string]library.MediaFile,
	probes map[string]probeResult,
) routedFiles {
	routes := routedFiles{
		movies:   make(map[string]library.MediaFile),
		episodes: make(map[string]library.MediaFile),
		skipped:  make(map[string]library.MediaFile),
	}
	// Sorted so the log lines come out in the same order on every scan.
	for _, relPath := range slices.Sorted(maps.Keys(current)) {
		file := current[relPath]
		route, _, missing := routeOf(file, lib.Type)
		probed := probes[relPath].indexed

		switch route {
		case routeMovie:
			routes.movies[relPath] = file
		case routeEpisode:
			routes.episodes[relPath] = file
		case routeSkip:
			routes.skipped[relPath] = file
			// routeSkip comes only from a stik ClassifyKind recognised, so
			// TagMediaKind is non-nil here.
			if probed {
				s.logger.InfoContext(ctx, "skipped a file tagged as a media kind this server does not index",
					"library", lib.Name, "file", textsafe.EscapeControlAndBidi(relPath),
					"kind", *file.TagMediaKind, "kindName", media.KindName(*file.TagMediaKind))
			}
		}
		if missing != nil && probed {
			s.logger.WarnContext(ctx, "a file tagged as a TV show kind lacks its show, season or episode tag, so it is indexed as its library's own type",
				"library", lib.Name, "file", textsafe.EscapeControlAndBidi(relPath),
				"missing", strings.Join(missing, ","))
		}
	}
	return routes
}
