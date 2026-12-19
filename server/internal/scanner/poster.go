package scanner

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// posterBase is the first of the base names, without extension, a folder's own
// poster may carry, and the suffix of the name the series folder holds for a
// numbered season. Matched lowercased, as isSidecar matches its extension.
const posterBase = "poster"

// folderPosterRanks holds the base names a series folder's or a season
// folder's own poster may carry, lowercased, each with its rank: where a
// folder holds more than one, the lowest rank wins (ADR 0044). poster is what
// Kodi and Jellyfin write, folder what Kodi and Plex do, cover the third
// convention.
var folderPosterRanks = map[string]int{
	posterBase: 0,
	"folder":   1,
	"cover":    2,
}

// Numbered poster names in a series folder (ADR 0043), all matched lowercased:
// season<digits>-poster and season-specials-poster.
const (
	// numberedPosterPrefix opens the name of a season's poster in the series
	// folder.
	numberedPosterPrefix = "season"
	// numberedPosterSuffix closes it.
	numberedPosterSuffix = "-" + posterBase
	// specialsPosterName is the whole base name of the specials' poster, which
	// is season 0's.
	specialsPosterName = numberedPosterPrefix + "-specials" + numberedPosterSuffix
	// maxPosterSeasonDigits bounds the digits a numbered poster's name may
	// carry, so the number always fits an int and season12345 is no season.
	maxPosterSeasonDigits = 4
)

// posterExtensions are the extensions a poster may carry, lowercased: the two
// still-image formats media.ComposePoster's allow list admits.
var posterExtensions = map[string]struct{}{
	".jpg":  {},
	".jpeg": {},
	".png":  {},
}

// posterKey names the season a poster file is for, by where the file sits.
type posterKey struct {
	// series is the series folder's name, as written.
	series string
	// folder is the season folder's name, as written, for a poster inside one,
	// and empty for a numbered poster in the series folder.
	folder string
	// number is the season number a numbered poster's name carries. It is 0
	// for a poster inside a season folder, which names its season by folder.
	number int
	// whole is true for the series' own poster, which is for no one season:
	// folder is then empty and number 0 (ADR 0044).
	whole bool
}

// walkedPoster is one season poster the walk found: where it is, and the
// fingerprint it had if the walk could stat it.
type walkedPoster struct {
	walkedFile
	// statted is whether size and modTime hold what lstat reported. A poster
	// the walk could not stat has no fingerprint to derive an identifier
	// from, so its season keeps the cover it had.
	statted bool
}

// posterFor decides whether the file at relPath is a poster this server reads
// and whose — a season's or a series' own (ADRs 0043 and 0044) — reporting
// false and the zero key for anything else.
//
// Only a series library has them. The layout is strictly series folder, season
// folder, file, so position is half the test. A file named poster, folder or
// cover exactly two folders deep is that season folder's poster, and exactly
// one folder deep the series' own. season<NN>-poster.<ext> or
// season-specials-poster.<ext> exactly one folder deep is the poster of season
// NN, or of season 0, of that series. The same names anywhere else — at the
// root, a level too deep, in a movie library — are not posters this server
// reads, and the walk goes on reporting them. Names and extensions are
// compared lowercased; the folder names are kept as written, since
// reconcileSeries looks them up as written.
//
// It judges the path alone. Whether the folder holds a season the index will
// have is for upsertSeason to find out, which asks covers.resolve.
func posterFor(relPath string, kind library.Type) (posterKey, bool) {
	if kind != library.TypeSeries {
		return posterKey{}, false
	}
	ext := path.Ext(relPath)
	if _, ok := posterExtensions[strings.ToLower(ext)]; !ok {
		return posterKey{}, false
	}
	parts := strings.Split(relPath, "/")
	base := strings.ToLower(strings.TrimSuffix(parts[len(parts)-1], ext))

	_, own := folderPosterRanks[base]
	switch len(parts) {
	case 3:
		if !own || parts[0] == "" || parts[1] == "" {
			return posterKey{}, false
		}
		return posterKey{series: parts[0], folder: parts[1]}, true
	case 2:
		if parts[0] == "" {
			return posterKey{}, false
		}
		if own {
			return posterKey{series: parts[0], whole: true}, true
		}
		number, ok := numberedPosterSeason(base)
		if !ok {
			return posterKey{}, false
		}
		return posterKey{series: parts[0], number: number}, true
	}
	return posterKey{}, false
}

// isPoster reports whether posterFor reads the file at relPath as a season's
// poster, for the walk, which needs only the answer.
func isPoster(relPath string, kind library.Type) bool {
	_, ok := posterFor(relPath, kind)
	return ok
}

// numberedPosterSeason reads the season number out of the lowercased base name
// of a poster in a series folder: season<digits>-poster, with one to
// maxPosterSeasonDigits ASCII digits, or season-specials-poster for season 0.
func numberedPosterSeason(base string) (int, bool) {
	if base == specialsPosterName {
		return 0, true
	}
	digits, ok := strings.CutPrefix(base, numberedPosterPrefix)
	if !ok {
		return 0, false
	}
	digits, ok = strings.CutSuffix(digits, numberedPosterSuffix)
	if !ok || digits == "" || len(digits) > maxPosterSeasonDigits {
		return 0, false
	}
	// Read by hand rather than by strconv.Atoi, which would also take a sign.
	number := 0
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
		number = number*10 + int(r-'0')
	}
	return number, true
}

// covers is one root's posters, and the means to turn one into a cached cover
// when a season asks for it through resolve or a series through series (#75,
// ADR 0043; #86, ADR 0044). A nil
// *covers is a scan that cannot judge, and resolve then keeps every stored
// cover.
//
// Nothing is composed until a series or a season asks. A poster is a file anyone who can
// write to the share can plant by the thousand — season0000-poster.jpg to
// season9999-poster.jpg beside one video — and a pass that composed every
// poster it saw would fork ffmpeg for each of them on every scan. Asked for by
// the series and seasons the scan actually writes, the work is bounded by
// them: one poster a series, and one a season — its folder's, else its
// number's, else the series', which is composed once. They are composed one
// after another, so the first scan of a library with many posters waits on
// one ffmpeg run per postered season before its titles are written.
type covers struct {
	// posters holds each poster the walk saw, by the season or series it is
	// for. Where two files claim one key, the one posterRank ranks lower is
	// kept, and the first in path order of two that rank alike, so the choice
	// is stable across scans.
	posters map[posterKey]walkedPoster
	// settled remembers what cover made of each poster it was asked about, so
	// a series' poster its seasons fall back to is composed — or refused, and
	// warned about — once a scan, however many of them ask.
	settled map[posterKey]settledCover
	// cache is the thumbnail cache directory, opened and checked by
	// tightenThumbnailDir, which every cover is looked up in and written
	// through. Nil when there is no poster to compose, and when this scan
	// cannot compose any: cover then keeps what each poster's row holds.
	// close closes it.
	cache *os.Root
	// rp is the pass the posters belong to: its scanner composes, its library
	// names the root, and its produced set records every cover found or made.
	rp *rootPass
	// tally counts what became of the posters this scan asked about, for the
	// one line close logs.
	tally coverTally
	// warnedNoCache is whether cover has already said that this root's posters
	// cannot be composed for want of a cache directory, which holds for all of
	// them and is said once.
	warnedNoCache bool
}

// coverTally is what one root's posters came to in one scan, as covers.close
// reports it (#86): a series left on its episode frame is otherwise silent
// about why. The four outcomes count posters, each once, since settle
// remembers a poster's answer; series and seasons count the rows a cover
// reached.
type coverTally struct {
	// composed is the posters ffmpeg made a cover of this scan.
	composed int
	// cached is the posters whose cover the cache already held.
	cached int
	// refused is the posters that are not a picture this server will compose.
	refused int
	// kept is the posters that could not be judged this scan, whose rows keep
	// what they held.
	kept int
	// series is the series rows given a poster's cover, their own or a
	// season's.
	series int
	// seasons is the season rows given a cover, their own or their series'.
	seasons int
}

// openCovers gathers the posters the walk collected under one root,
// rp.walked.posters, for upsertSeries and upsertSeason to resolve each
// series' image and each season's cover from. The caller closes the result,
// which accepts being nil.
//
// A nil result keeps every stored cover, and is what a scan that cannot say
// which posters exist gets: a walk that was truncated or spent its pruned-byte
// budget, which may not have reached a poster that is still there.
//
// A scan that knows its posters and cannot compose them — a deployment with
// no ffmpeg, a cache directory that could not be made or trusted — gets a
// covers with no cache directory instead. Under it every poster that is there
// keeps its row's stored image, and a row no poster reaches is treated as it
// always is: a season loses a cover whose poster has gone, and a series takes
// its episode frame, so a series does not go on naming the frame of an
// episode that has left for as long as the server lacks ffmpeg (#374's rule).
//
// A root with no poster at all gets an empty covers, on the same terms.
func (rp *rootPass) openCovers(ctx context.Context) *covers {
	if rp.walked.truncated || rp.walked.prunedIncomplete {
		if len(rp.walked.posters) > 0 {
			// Said here, since a nil covers has nothing to log through.
			rp.scanner.logger.InfoContext(ctx, "posters were not judged in this scan",
				"library", rp.lib.Name, "posters", len(rp.walked.posters))
		}
		return nil
	}
	if len(rp.walked.posters) == 0 {
		return &covers{rp: rp}
	}

	posters := rp.postersByKey()
	if rp.scanner.thumbnailer == nil {
		return &covers{posters: posters, rp: rp}
	}
	// thumbnailAll has usually made and checked the directory already; it
	// returns early on a root with nothing to extract, so this does not rely
	// on it.
	if err := os.MkdirAll(rp.scanner.thumbnailDir, thumbnailDirMode); err != nil {
		rp.scanner.logger.WarnContext(ctx, "could not create the thumbnail cache directory",
			"error", err)
		return &covers{posters: posters, rp: rp}
	}
	cache := tightenThumbnailDir(ctx, rp.scanner.logger, rp.scanner.thumbnailDir)
	if cache == nil {
		// Warned about inside.
		return &covers{posters: posters, rp: rp}
	}
	return &covers{posters: posters, settled: make(map[posterKey]settledCover), cache: cache, rp: rp}
}

// postersByKey returns the posters the walk saw, each under the season or
// series it is for. Where two files claim one key, the one posterRank ranks
// lower is kept, and the first in path order of two that rank alike.
func (rp *rootPass) postersByKey() map[posterKey]walkedPoster {
	posters := make(map[posterKey]walkedPoster, len(rp.walked.posters))
	sorted := slices.Clone(rp.walked.posters)
	slices.SortFunc(sorted, func(a, b walkedPoster) int { return strings.Compare(a.relPath, b.relPath) })
	for _, poster := range sorted {
		key, ok := posterFor(poster.relPath, rp.lib.Type)
		if !ok {
			continue
		}
		// sorted is in path order, so only a strictly lower rank displaces
		// the file already held.
		if held, taken := posters[key]; !taken || posterRank(poster.relPath) < posterRank(held.relPath) {
			posters[key] = poster
		}
	}
	return posters
}

// posterRank is the rank of a poster file's base name among the names a
// folder's own poster may carry (folderPosterRanks): poster before folder
// before cover. A numbered poster's name is in no such contest and ranks 0.
func posterRank(relPath string) int {
	name := path.Base(relPath)
	return folderPosterRanks[strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))]
}

// settledCover is one poster's outcome, as covers.settled remembers it.
type settledCover struct {
	// id is the cover's image identifier when outcome is coverReady.
	id string
	// outcome is what covers.cover made of the poster.
	outcome coverOutcome
}

// close releases the cache directory openCovers opened, and logs what the
// root's posters came to when it had any (#86). It accepts a nil receiver and
// one with no directory.
//
// The line is the only place a scan says a poster was found and used: a
// composed cover logs nothing of its own, and without it a series left on its
// frame cannot be told from one whose poster was never seen.
func (c *covers) close() {
	if c == nil {
		return
	}
	if c.cache != nil {
		_ = c.cache.Close()
	}
	if len(c.posters) == 0 {
		return
	}
	// No context: close is deferred past the scan's own, which may be done.
	c.rp.scanner.logger.Info("resolved posters",
		"library", c.rp.lib.Name,
		"posters", len(c.posters),
		"composed", c.tally.composed,
		"cached", c.tally.cached,
		"refused", c.tally.refused,
		"kept", c.tally.kept,
		"series", c.tally.series,
		"seasons", c.tally.seasons)
}

// resolve is what a season row's ImageID should hold: the cover of the poster
// in the season's own folder, else of the series folder's numbered poster for
// it, else of the series' own poster (ADR 0044), else nil — a season no poster
// reaches has no cover, and one whose poster was removed loses it (ADR 0043).
//
// The first of those that is there decides, also when it cannot be composed: a
// refused one leaves the season with no cover rather than falling back to the
// next file, so what the household put nearest the season is what decides. A
// poster that could not be read this scan keeps the stored value, on the rule
// descriptions.resolve follows for an unreadable sidecar.
//
// A season with no folder — one only embedded tags name — is reached by a
// numbered poster or the series' alone.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) resolve(ctx context.Context, series, folder string, number int, stored *string) (*string, error) {
	if c == nil {
		return stored, nil
	}
	keys := []posterKey{{series: series, number: number}, {series: series, whole: true}}
	if folder != "" {
		keys = append([]posterKey{{series: series, folder: folder}}, keys...)
	}
	for _, key := range keys {
		id, outcome, found, err := c.settle(ctx, key)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		switch outcome {
		case coverReady:
			c.tally.seasons++
			return &id, nil
		case coverRefused:
			return nil, nil
		default:
			// coverKept, and anything not listed: keeping is the answer that
			// loses nothing.
			return stored, nil
		}
	}
	return nil, nil
}

// series is what a series row's ImageID should hold (ADR 0044): the cover of
// the series' own poster where its folder has one, else of the first of its
// seasons' posters in seriesPosterKeys' order (ADR 0045), else frame, the
// episode frame seriesImage picked, which is all a series had before.
//
// The first poster that is there decides, as in resolve: a refused one leaves
// the series its frame rather than passing the question to the next season.
//
// A poster that is not a picture this server will compose leaves the series
// its frame. One that could not be read or composed this scan keeps the
// stored value, as resolve does. So does a nil receiver, a scan that cannot
// say which posters exist: a cover cannot be told from a frame by its
// identifier, and replacing a cover with a frame for one scan would write the
// row twice. Either way a series with nothing stored takes the frame: what
// is put ahead of the stored image at read time (ADR 0045) reaches only a
// series whose current season has a cover, and nil would blank the card of
// every other.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) series(
	ctx context.Context,
	seriesFolder string,
	seasons []naming.ParsedSeason,
	frame, stored *string,
) (*string, error) {
	kept := stored
	if kept == nil {
		kept = frame
	}
	if c == nil {
		return kept, nil
	}
	for _, key := range seriesPosterKeys(seriesFolder, seasons) {
		id, outcome, found, err := c.settle(ctx, key)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		switch outcome {
		case coverReady:
			c.tally.series++
			return &id, nil
		case coverRefused:
			return frame, nil
		default:
			return kept, nil
		}
	}
	// At DEBUG, and only then counted: the folder the series is keyed by
	// beside how many series posters the root holds is what shows a poster
	// filed under a name neither the series row nor any of its seasons
	// carries.
	if logger := c.rp.scanner.logger; len(c.posters) > 0 && logger.Enabled(ctx, slog.LevelDebug) {
		whole := 0
		for key := range c.posters {
			if key.whole {
				whole++
			}
		}
		logger.DebugContext(ctx, "a series has no poster, its own or a season's",
			"library", c.rp.lib.Name, "series", seriesFolder, "seriesPosters", whole)
	}
	return frame, nil
}

// seriesPosterKeys lists the keys a series' image is looked up under, in the
// order covers.series tries them: the series' own poster, then each season's —
// its folder's before its numbered one — the regular seasons in ascending
// number and the specials (season 0) last, since a series is not its specials
// (ADR 0045). seasons is naming.ParsedSeries.Seasons, ascending by number.
func seriesPosterKeys(seriesFolder string, seasons []naming.ParsedSeason) []posterKey {
	keys := make([]posterKey, 0, 1+2*len(seasons))
	keys = append(keys, posterKey{series: seriesFolder, whole: true})
	add := func(season naming.ParsedSeason) {
		if season.FolderName != "" {
			keys = append(keys, posterKey{series: seriesFolder, folder: season.FolderName})
		}
		keys = append(keys, posterKey{series: seriesFolder, number: season.Number})
	}
	for _, season := range seasons {
		if season.Number != 0 {
			add(season)
		}
	}
	for _, season := range seasons {
		if season.Number == 0 {
			add(season)
		}
	}
	return keys
}

// settle returns what the poster under key comes to, composing it through
// cover the first time it is asked and answering from settled after that. It
// reports false when the walk saw no poster under key.
//
// A cancelled or failed attempt is not remembered: the first is not an answer,
// and the second ends the scan.
func (c *covers) settle(ctx context.Context, key posterKey) (string, coverOutcome, bool, error) {
	poster, ok := c.posters[key]
	if !ok {
		return "", coverKept, false, nil
	}
	if done, ok := c.settled[key]; ok {
		return done.id, done.outcome, true, nil
	}
	id, outcome, err := c.cover(ctx, poster)
	if err != nil {
		return "", coverKept, true, err
	}
	if ctx.Err() == nil {
		if c.settled == nil {
			// A covers with no cache directory is built without one. It is
			// made here so that a poster such a scan cannot compose is still
			// warned about and counted once, however many rows ask.
			c.settled = make(map[posterKey]settledCover)
		}
		c.settled[key] = settledCover{id: id, outcome: outcome}
		switch outcome {
		case coverRefused:
			c.tally.refused++
		case coverKept:
			c.tally.kept++
		case coverReady:
			// Counted by cover, which knows whether it composed or found it.
		}
	}
	return id, outcome, true, nil
}

// coverOutcome is what covers.cover made of one poster.
type coverOutcome int

const (
	// coverKept is a poster that could not be read for a reason that says
	// nothing about what it holds, so its season keeps the cover it had. The
	// zero value, so an outcome nobody set loses nothing.
	coverKept coverOutcome = iota
	// coverReady is a poster whose cover is in the cache, composed just now or
	// found there.
	coverReady
	// coverRefused is a poster that is not a picture this server will compose.
	// It gives its season no cover.
	coverRefused
)

// cover returns the identifier of the cached cover for poster, composing and
// caching it first if the cache does not hold it.
//
// It is the thumbnail pass's step with a poster where a video was. The
// identifier is derived from the poster's own path, size and modification time
// under media.PosterRecipe, so an unchanged poster is a cache hit that costs
// one stat and a changed one gets a new identifier. Only a miss runs ffmpeg.
// Every identifier it returns goes into the scan's produced set, as every
// frame's does, so the sweep spares a cover whatever becomes of the write that
// was about to name it.
//
// What a failed composition means is media.ComposePoster's to say and this
// function's to classify, as readSidecars does for a sidecar. A poster that is
// too large, that ffmpeg refuses or writes nothing for, or that is not a
// regular file is a fact about the file: coverRefused, with a warning, every
// scan for as long as the file stays. Anything else — a refused open, a
// timeout, a cancelled scan, a cache write that failed — says nothing about
// the content: coverKept. Never a finding, never a failed scan.
//
// The error is library.ImageID's for a key it refuses.
func (c *covers) cover(ctx context.Context, poster walkedPoster) (string, coverOutcome, error) {
	rp := c.rp
	if ctx.Err() != nil {
		return "", coverKept, nil
	}
	// No cache directory is a scan that cannot compose: see openCovers. Said
	// once for the root, since it is true of every poster in it (#86).
	if c.cache == nil {
		if !c.warnedNoCache {
			c.warnedNoCache = true
			rp.scanner.logger.WarnContext(ctx, "posters were not composed because no thumbnail cache is available",
				"library", rp.lib.Name)
		}
		return "", coverKept, nil
	}
	if !poster.statted {
		rp.scanner.logger.WarnContext(ctx, "a poster could not be examined by the walk",
			"library", rp.lib.Name, "file", poster.relPath)
		return "", coverKept, nil
	}
	id, err := library.ImageID(rp.scanner.imageIDKey, media.PosterRecipe, rp.lib.ID, poster.relPath,
		poster.size, poster.modTime.UnixNano())
	if err != nil {
		return "", coverKept, err
	}
	// Unreachable refusal, as in thumbnailAll: the id was minted just above.
	name, ok := cachefile.Thumbnails.Name(id)
	if !ok {
		return "", coverKept, nil
	}
	// The cache hit. Through cache, the directory tightenThumbnailDir checked,
	// never by path (#709).
	if _, err := c.cache.Stat(name); err == nil {
		rp.produced[id] = struct{}{}
		c.tally.cached++
		return id, coverReady, nil
	}

	image, err := rp.scanner.thumbnailer.ComposePoster(ctx, rp.lib.Path, poster.relPath)
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		// Shutdown stopped the scan; not worth a line, as in thumbnailAll.
		return "", coverKept, nil
	case posterRefused(err):
		// The poster's relative path, never the mount's, as thumbnailAll's
		// per-file lines carry.
		rp.scanner.logger.WarnContext(ctx, "a poster could not be composed into a cover",
			"library", rp.lib.Name, "file", poster.relPath, "error", err)
		return "", coverRefused, nil
	default:
		rp.scanner.logger.WarnContext(ctx, "a poster could not be read",
			"library", rp.lib.Name, "file", poster.relPath, "error", err)
		return "", coverKept, nil
	}
	if err := writeAtomically(c.cache, name, image); err != nil {
		// withoutPath for thumbnailAll's reason: the temp name is id-derived.
		rp.scanner.logger.WarnContext(ctx, "could not write a poster's cover to the cache",
			"library", rp.lib.Name, "file", poster.relPath, "error", withoutPath(err))
		return "", coverKept, nil
	}
	rp.produced[id] = struct{}{}
	c.tally.composed++
	return id, coverReady, nil
}

// posterRefused reports whether a media.ComposePoster error is a fact about
// the poster file itself — too large, not a picture ffmpeg will decode,
// nothing written for it, more written than a cover may be, or not a regular
// file — rather than about the moment it was read in.
func posterRefused(err error) bool {
	var refusal *media.ExtractError
	return errors.Is(err, media.ErrPosterTooLarge) ||
		errors.As(err, &refusal) ||
		errors.Is(err, media.ErrNoFrame) ||
		errors.Is(err, media.ErrExtractTooLarge) ||
		errors.Is(err, media.ErrNotRegularFile)
}
