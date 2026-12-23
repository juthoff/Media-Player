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
	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// posterBase is the first of the base names, without extension, a folder's own
// poster may carry, and the suffix of the name the series folder holds for a
// numbered season. Matched lowercased, as isSidecar matches its extension.
const posterBase = "poster"

// folderPosterRanks holds the base names a series folder's, a season folder's
// or a film's folder's own poster may carry, lowercased, each with its rank:
// where a folder holds more than one, the lowest rank wins (ADRs 0044 and
// 0047). poster is what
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
	// posterSuffix closes the base name of a poster that says in its own name
	// whose it is, lowercased: a season's in the series folder,
	// season<NN>-poster (ADR 0043), and a film's beside it,
	// <video name>-poster (ADR 0047).
	posterSuffix = "-" + posterBase
	// specialsPosterName is the whole base name of the specials' poster, which
	// is season 0's.
	specialsPosterName = numberedPosterPrefix + "-specials" + posterSuffix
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
	// movieFile is the relative path without extension of the video a
	// <name>-poster file names, as written (ADR 0047), in a movie library and,
	// for a name the series and its seasons do not own, in a series one
	// (#113). Every other field is then zero.
	movieFile string
	// movieFolder is, in a movie library, the relative path of the folder a
	// poster, folder or cover file sits in, as written (ADR 0047). It is the
	// poster of the one film in that folder, if the folder holds only one.
	// Every other field is then zero.
	movieFolder string
}

// isMovie reports whether k names a film's poster rather than a series' or a
// season's.
func (k posterKey) isMovie() bool {
	return k.movieFile != "" || k.movieFolder != ""
}

// walkedPoster is one poster the walk found, a season's, a series' or a
// film's: where it is, and the fingerprint it had if the walk could stat it.
type walkedPoster struct {
	walkedFile
	// statted is whether size and modTime hold what lstat reported. A poster
	// the walk could not stat has no fingerprint to derive an identifier
	// from, so its season keeps the cover it had.
	statted bool
}

// posterFor decides whether the file at relPath is a poster this server reads
// and whose — a season's or a series' own (ADRs 0043 and 0044), or a film's
// (ADR 0047: moviePosterFor in a movie library, filmPosterFor in a series
// one) — reporting false and the zero key for anything else.
//
// In a series library the layout is strictly series folder, season
// folder, file, so position is half the test. A file named poster, folder or
// cover exactly two folders deep is that season folder's poster, and exactly
// one folder deep the series' own. season<NN>-poster.<ext> or
// season-specials-poster.<ext> exactly one folder deep is the poster of season
// NN, or of season 0, of that series. poster, folder and cover anywhere else —
// at the root, a level too deep — are not posters this server reads, and the
// walk goes on reporting them. Any other name ending -poster, at any depth, is
// read as the poster of the film it names (#113): a file tagged Movie is a
// film in a series root too, and the series' and seasons' names above win
// where a name is both. Names and extensions are
// compared with their ASCII letters lowercased, and only those (#90): Unicode
// case mapping would read a look-alike such as season-specİals-poster, whose
// U+0130 lowercases to i, as one of the names ADR 0043 lists. The folder names
// are kept as written, since reconcileSeries looks them up as written.
//
// It judges the path alone. Whether the folder holds a season the index will
// have is for upsertSeason to find out, which asks covers.resolve.
func posterFor(relPath string, kind library.Type) (posterKey, bool) {
	ext := path.Ext(relPath)
	if _, ok := posterExtensions[hostname.Lower(ext)]; !ok {
		return posterKey{}, false
	}
	switch kind {
	case library.TypeSeries:
		// The series' and the seasons' own names first: Show/Season01-poster
		// is season 1's, whatever film may sit beside it.
		if key, ok := seriesPosterFor(relPath, ext); ok {
			return key, true
		}
		return filmPosterFor(relPath, ext)
	case library.TypeMovie:
		return moviePosterFor(relPath, ext)
	}
	return posterKey{}, false
}

// filmPosterFor reads relPath, whose extension ext is already known to be a
// poster's, as the poster a film carries in its own name (ADR 0047):
// <stem>-poster.<ext> at any depth is the poster of the video beside it whose
// name without extension is stem, as written. The suffix compares with its
// ASCII letters lowercased. It is the whole of what a film in a series root
// may have (#113), and the nearer of a film's two posters in a movie library
// (moviePosterFor).
//
// It judges the name alone, as the walk must, which runs before any probe
// says which file is a film: in a series root every -poster name the series
// and its seasons do not own is set aside as a film's, and one no film asks
// for is named by reportUnmatched.
func filmPosterFor(relPath, ext string) (posterKey, bool) {
	// An empty folder name is no folder a film can sit in, as in
	// seriesPosterFor.
	if slices.Contains(strings.Split(relPath, "/"), "") {
		return posterKey{}, false
	}
	dir, name := path.Split(relPath)
	stem := strings.TrimSuffix(name, ext)
	// hostname.Lower changes ASCII letters only, so stem and its lowered form
	// have the same length and the cut below lands on the same byte in both.
	if !strings.HasSuffix(hostname.Lower(stem), posterSuffix) {
		return posterKey{}, false
	}
	film := stem[:len(stem)-len(posterSuffix)]
	if film == "" {
		return posterKey{}, false
	}
	return posterKey{movieFile: dir + film}, true
}

// moviePosterFor is posterFor in a movie library, for a path whose extension,
// ext, is already known to be a poster's (ADR 0047). <stem>-poster.<ext> at
// any depth is the poster of the video beside it whose name without extension
// is stem, as written; poster, folder or cover in a folder below the root is
// that folder's, which a film takes only when it is the folder's one film
// (covers.movie). Names compare with their ASCII letters lowercased, as the
// series names do.
func moviePosterFor(relPath, ext string) (posterKey, bool) {
	// An empty folder name is no folder a film can sit in, as in
	// seriesPosterFor.
	if slices.Contains(strings.Split(relPath, "/"), "") {
		return posterKey{}, false
	}
	dir, name := path.Split(relPath)
	lower := hostname.Lower(strings.TrimSuffix(name, ext))
	if strings.HasSuffix(lower, posterSuffix) {
		// A -poster name is a film's own or nothing: -poster.jpg, which names
		// no film, is not then read as a folder's.
		return filmPosterFor(relPath, ext)
	}
	if _, own := folderPosterRanks[lower]; own && dir != "" {
		return posterKey{movieFolder: strings.TrimSuffix(dir, "/")}, true
	}
	return posterKey{}, false
}

// seriesPosterFor is posterFor in a series library, for a path whose
// extension, ext, is already known to be a poster's.
func seriesPosterFor(relPath, ext string) (posterKey, bool) {
	parts := strings.Split(relPath, "/")
	base := hostname.Lower(strings.TrimSuffix(parts[len(parts)-1], ext))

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

// isPoster reports whether posterFor reads the file at relPath as a poster,
// a season's, a series' or a film's, for the walk, which needs only the
// answer.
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
	digits, ok = strings.CutSuffix(digits, posterSuffix)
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
// ADR 0043; #86, ADR 0044), or into a cached portrait when a film asks through
// movie (ADR 0047). A nil *covers is a scan that cannot judge, and resolve then
// keeps every stored cover.
//
// Nothing is composed until a series, a season or a film asks. A poster is a
// file anyone who can write to the share can plant by the thousand — season0000-poster.jpg to
// season9999-poster.jpg beside one video — and a pass that composed every
// poster it saw would fork ffmpeg for each of them on every scan. Asked for by
// the series and seasons the scan actually writes, the work is bounded by
// them: one poster a series, and one a season — its folder's, else its
// number's, else the series', which is composed once. They are composed one
// after another, so the first scan of a library with many posters waits on
// one ffmpeg run per postered season before its titles are written.
type covers struct {
	// posters holds each poster the walk saw, by the season, series or film it
	// is for. Where two files claim one key, the one posterRank ranks lower is
	// kept, and the first in path order of two that rank alike, so the choice
	// is stable across scans.
	posters map[posterKey]walkedPoster
	// settled remembers what cover made of each poster it was asked about, so
	// a series' poster its seasons fall back to is composed — or refused, and
	// warned about — once a scan, however many of them ask.
	settled map[posterKey]settledCover
	// claimed holds every key a series, a season or a film this scan wrote
	// looked for a poster under, whether or not one is there and whichever it
	// took, so reportUnmatched can name the posters nothing looked for. Made by claim
	// on first use.
	claimed map[posterKey]struct{}
	// cache is the thumbnail cache directory, opened and checked by
	// tightenThumbnailDir, which every cover is looked up in and written
	// through. Nil when there is no poster and no film's embedded cover to
	// compose, and when this scan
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
// remembers a poster's answer, and the embedded covers films were asked for,
// each once, since a film asks once; series, seasons and movies count the
// rows a picture reached.
type coverTally struct {
	// composed is the posters ffmpeg made a picture of this scan, the cover
	// or the portrait.
	composed int
	// cached is the posters whose pictures the cache already held.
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
	// movies is the film rows given a portrait, a poster file's or their own
	// embedded cover's (ADR 0047).
	movies int
	// embedded is how many of those took the cover art their video carries
	// (#111). Such a cover is counted among the four outcomes as a poster is,
	// though posters, the files the walk saw, does not include it.
	embedded int
}

// openCovers gathers the posters the walk collected under one root,
// rp.walked.posters, for upsertSeries and upsertSeason to resolve each
// series' image and each season's cover from, and for reconcileMovies to
// resolve each film's portrait from. The caller closes the result,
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
// A root with no poster at all, and no film carrying a cover of its own
// (anyEmbeddedCover), gets an empty covers, on the same terms.
//
// A season folder the walk skipped — unreadable, or nested too deep — needs no
// rule of its own here (#91): its files never reach rp.current, so the parse
// has no season for it, upsertSeason never writes its row and resolve is never
// asked about it. The row keeps its stored cover, portrait and description, and
// the sweep spares the cached pictures it names. poster_test.go's
// TestSeasonFolderSkippedByTheWalk pins that.
func (rp *rootPass) openCovers(ctx context.Context) *covers {
	if rp.walked.truncated || rp.walked.prunedIncomplete {
		if len(rp.walked.posters) > 0 {
			// Said here, since a nil covers has nothing to log through.
			rp.scanner.logger.InfoContext(ctx, "posters were not judged in this scan",
				"library", rp.lib.Name, "posters", len(rp.walked.posters))
		}
		return nil
	}
	// A film's embedded cover is composed through the same cache, so a root
	// with no poster file still opens it where a film carries one (#111).
	if len(rp.walked.posters) == 0 && !rp.anyEmbeddedCover() {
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

// anyEmbeddedCover reports whether any film this scan routed carries cover art
// covers.embedded could compose, read from the rows and costing no I/O.
func (rp *rootPass) anyEmbeddedCover() bool {
	for _, file := range rp.routes.movies {
		if hasEmbeddedCover(file) {
			return true
		}
	}
	return false
}

// postersByKey returns the posters the walk saw, each under the season,
// series, film or film's folder it is for. Where two files claim one key, the one posterRank ranks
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
// before cover. A numbered poster's name, and a film's <video name>-poster,
// is in no such contest and ranks 0.
func posterRank(relPath string) int {
	name := path.Base(relPath)
	return folderPosterRanks[hostname.Lower(strings.TrimSuffix(name, path.Ext(name)))]
}

// posterImages are the identifiers of the two pictures one poster is composed
// into (ADR 0046).
type posterImages struct {
	// cover is the 16:9 cover's identifier, under media.PosterRecipe.
	cover string
	// portrait is the 2:3 portrait's, under media.PortraitPosterRecipe. Empty
	// where the cover was made and the portrait was not.
	portrait string
	// portraitKept is whether the portrait could not be judged this scan, on
	// coverKept's terms, so the row keeps the one it holds. False with an empty
	// portrait is a portrait that was refused: the row then has none.
	portraitKept bool
}

// portraitFor is what a row's PosterID should hold for these pictures: the
// portrait made, else stored, what the row holds, where it could not be judged
// this scan, else nil.
func (p posterImages) portraitFor(stored *string) *string {
	switch {
	case p.portrait != "":
		return &p.portrait
	case p.portraitKept:
		return stored
	default:
		return nil
	}
}

// settledCover is one poster's outcome, as covers.settled remembers it.
type settledCover struct {
	// ids are the poster's two pictures when outcome is coverReady.
	ids posterImages
	// outcome is what covers.cover made of the poster.
	outcome coverOutcome
}

// maxUnmatchedPosterLines bounds the lines reportUnmatched writes for one
// root: a poster is a file anyone who can write to the share can plant by the
// thousand, and each line names one.
const maxUnmatchedPosterLines = 20

// reportUnmatched logs each poster the walk saw that no series, season or film
// this scan wrote could have used (#86): a poster in a folder that is not an
// indexed season, numbered for a season the series does not have, a
// folder poster in a movie folder that holds more than one film, or a
// <video name>-poster in a series root that no film asked for (#113). Such a
// file is otherwise silent, and a series left without its cover cannot be told
// from one that has no poster. A poster a nearer one took precedence over is
// not among them: its series or season looked for it, which is what claim
// records. One under a series folder the scan withheld is, since nothing was
// written for that folder.
//
// The caller runs it once the root's titles are all written, since until then
// a poster nobody has looked for yet is not one nobody will. At most
// maxUnmatchedPosterLines are named, in path order, and the rest counted. It
// accepts a nil receiver, and says nothing in a cancelled scan, which did not
// get to look.
func (c *covers) reportUnmatched(ctx context.Context) {
	if c == nil || ctx.Err() != nil {
		return
	}
	var unmatched []string
	for key, poster := range c.posters {
		if _, claimed := c.claimed[key]; !claimed {
			unmatched = append(unmatched, poster.relPath)
		}
	}
	slices.Sort(unmatched)
	logger := c.rp.scanner.logger
	shown := unmatched[:min(len(unmatched), maxUnmatchedPosterLines)]
	for _, relPath := range shown {
		// The relative path, never the mount's, as cover's own lines carry.
		logger.InfoContext(ctx, "a poster matched no indexed title",
			"library", c.rp.lib.Name, "file", relPath)
	}
	if more := len(unmatched) - len(shown); more > 0 {
		logger.InfoContext(ctx, "more posters matched no indexed title",
			"library", c.rp.lib.Name, "more", more)
	}
}

// claim records that a series, a season or a film this scan writes looked for
// a poster under each of keys, whichever of them it took, for reportUnmatched.
func (c *covers) claim(keys []posterKey) {
	if c.claimed == nil {
		c.claimed = make(map[posterKey]struct{}, len(keys))
	}
	for _, key := range keys {
		c.claimed[key] = struct{}{}
	}
}

// close releases the cache directory openCovers opened, and logs what the
// root's posters came to when it had any (#86), or when a film's embedded
// cover was asked about (#111). It accepts a nil receiver and one with no
// directory.
//
// The line is the only place a scan says a poster or an embedded cover was
// found and used: a composed picture logs nothing of its own, and without it
// a series left on its frame cannot be told from one whose poster was never
// seen.
func (c *covers) close() {
	if c == nil {
		return
	}
	if c.cache != nil {
		_ = c.cache.Close()
	}
	// A root with no poster file says nothing unless a film's embedded cover
	// was asked about, which is all its tally can then hold.
	if len(c.posters) == 0 && c.tally == (coverTally{}) {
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
		"seasons", c.tally.seasons,
		"movies", c.tally.movies,
		"embedded", c.tally.embedded)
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
// folder is the folder the season's poster is looked up under, which is
// seasonPosterFolders' to say: the season's own folder, or for a season only
// embedded tags name the one folder its episodes sit in. A season with
// neither is handed "", and is reached by a numbered poster or the series'
// alone.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
//
// The second result is the row's PosterID, the portrait of the same poster
// (ADR 0046), decided with the cover and on its terms: storedPoster is what
// the row holds of it.
func (c *covers) resolve(
	ctx context.Context,
	series, folder string,
	number int,
	stored, storedPoster *string,
) (cover, portrait *string, err error) {
	if c == nil {
		return stored, storedPoster, nil
	}
	keys := []posterKey{{series: series, number: number}, {series: series, whole: true}}
	if folder != "" {
		keys = append([]posterKey{{series: series, folder: folder}}, keys...)
	}
	ids, outcome, found, err := c.first(ctx, keys)
	if err != nil || !found {
		return nil, nil, err
	}
	switch outcome {
	case coverReady:
		c.tally.seasons++
		return &ids.cover, ids.portraitFor(storedPoster), nil
	case coverRefused:
		return nil, nil, nil
	default:
		// coverKept, and anything not listed: keeping is the answer that
		// loses nothing.
		return stored, storedPoster, nil
	}
}

// first is the step resolve, series and movie share: it records that keys
// were looked under (claim), then returns what the first of them the walk saw
// a poster under comes to (settle). It reports false when none of them holds
// a poster. The first that is there decides, whatever its outcome: the keys
// after it are not settled, so a refused poster never passes the question on.
//
// The error is settle's, passed through bare.
func (c *covers) first(ctx context.Context, keys []posterKey) (posterImages, coverOutcome, bool, error) {
	c.claim(keys)
	for _, key := range keys {
		ids, outcome, found, err := c.settle(ctx, key)
		if err != nil {
			return posterImages{}, coverKept, false, err
		}
		if found {
			return ids, outcome, true, nil
		}
	}
	return posterImages{}, coverKept, false, nil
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
// The second result is the row's PosterID, the portrait of the poster the
// image came from (ADR 0046): storedPoster where the image is kept, and nil
// where the series takes its frame, which has no portrait.
//
// posterFolders is seasonPosterFolders' answer for seasons, handed on to
// seriesPosterKeys.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) series(
	ctx context.Context,
	seriesFolder string,
	seasons []naming.ParsedSeason,
	posterFolders map[int]string,
	frame, stored, storedPoster *string,
) (image, portrait *string, err error) {
	kept := stored
	if kept == nil {
		kept = frame
	}
	if c == nil {
		return kept, storedPoster, nil
	}
	keys := seriesPosterKeys(seriesFolder, seasons, posterFolders)
	ids, outcome, found, err := c.first(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	if found {
		switch outcome {
		case coverReady:
			c.tally.series++
			return &ids.cover, ids.portraitFor(storedPoster), nil
		case coverRefused:
			return frame, nil, nil
		default:
			return kept, storedPoster, nil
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
	return frame, nil, nil
}

// movie is what a film's row's PosterID should hold (ADR 0047): the portrait
// of the <video name>-poster beside the video at relPath, else of the
// poster, folder or cover in its folder where alone says the folder holds no
// other film and is not the root, else of the cover art the video itself
// carries (embedded, #111), else nil. file is the film's video.
//
// The first poster file that is there decides, as in resolve: a refused one
// leaves the film with no portrait rather than falling back to the folder's
// or to the embedded cover, which is asked only when no poster file is there.
// One that could not be judged this scan keeps stored, and so does a nil
// receiver. In a series root the caller never says alone (#113): a folder's
// poster there is the series' or the season's, and a film has only the one
// in its own name. A film's poster is composed into the portrait alone: its ImageID
// stays its frame, so no 16:9 cover is made for it (moviePortrait).
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) movie(ctx context.Context, file library.MediaFile, alone bool, stored *string) (*string, error) {
	if c == nil {
		return stored, nil
	}
	relPath := file.RelativePath
	// INVARIANT: built as filmPosterFor and moviePosterFor build them, case as written, or no
	// poster is found; that never keys the root, so neither is it claimed here.
	keys := []posterKey{{movieFile: strings.TrimSuffix(relPath, path.Ext(relPath))}}
	if dir := path.Dir(relPath); alone && dir != "." {
		keys = append(keys, posterKey{movieFolder: dir})
	}
	ids, outcome, found, err := c.first(ctx, keys)
	if err != nil {
		return nil, err
	}
	if !found {
		return c.embedded(ctx, file, stored)
	}
	switch outcome {
	case coverReady:
		c.tally.movies++
		return &ids.portrait, nil
	case coverRefused:
		return nil, nil
	default:
		return stored, nil
	}
}

// hasEmbeddedCover reports whether file carries cover art this server will
// compose into a portrait: the probe recorded an attached picture for it, and
// its container is one media.ComposeEmbeddedPortrait demuxes, the MP4 family.
// A Matroska attachment is not read (ADR 0047).
func hasEmbeddedCover(file library.MediaFile) bool {
	return file.CoverStreamIndex != nil && media.ExtractableContainer(file.Container)
}

// embedded is what a film's row's PosterID should hold when no poster file
// was found for it (#111, ADR 0047): the portrait of the cover art its own
// video carries, else nil. file is the film's video and stored what its row
// holds.
//
// It is moviePortrait with the video where the poster file was. The
// identifier is derived from the video's own path, size and modification time
// under media.EmbeddedPortraitRecipe, so an unchanged film is a cache hit that
// costs one stat, a changed one gets a new identifier, and only a miss runs
// ffmpeg. The stream is the one the probe recorded, read back from the file's
// row, so a film with no cover costs nothing at all.
//
// A cover ffmpeg refuses leaves the film with no portrait, with picture's
// warning, which names the video and this recipe, every scan for as long as
// the file stays as it is. One that could not be judged this scan keeps
// stored. Nothing is remembered in settled: a film asks once a scan.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) embedded(ctx context.Context, file library.MediaFile, stored *string) (*string, error) {
	if !hasEmbeddedCover(file) {
		return nil, nil
	}
	// The walk's own stat of the video, which the row was written from.
	video := walkedPoster{
		relPath: file.RelativePath,
		size:    file.SizeBytes,
		modTime: file.ModTime,
		statted: true,
	}
	if !c.composable(ctx, video) {
		if ctx.Err() == nil {
			c.tally.kept++
		}
		return stored, nil
	}
	stream := *file.CoverStreamIndex
	thumbnailer := c.rp.scanner.thumbnailer
	id, outcome, made, err := c.picture(ctx, video, media.EmbeddedPortraitRecipe,
		func(ctx context.Context, rootPath, relPath string) ([]byte, error) {
			return thumbnailer.ComposeEmbeddedPortrait(ctx, rootPath, relPath, stream)
		})
	if err != nil {
		return nil, err
	}
	switch outcome {
	case coverReady:
		c.count(made)
		c.tally.embedded++
		c.tally.movies++
		return &id, nil
	case coverRefused:
		c.tally.refused++
		return nil, nil
	default:
		// A cancelled scan is not an answer, and is not counted as one.
		if ctx.Err() == nil {
			c.tally.kept++
		}
		return stored, nil
	}
}

// seasonPosterFolders returns, for each season of parsed by its number, the
// name of the folder its folder poster is looked up under, or "" for a season
// that has none.
//
// A season a folder claimed has that folder, parsed's FolderName for it. A
// season only embedded tags name has no FolderName, and takes the folder its
// episodes actually sit in: a library whose season folders are named
// "1 Season" is placed by its tags, and the cover.jpg in each folder is that
// season's all the same. It takes one only where the files leave no doubt
// whose the folder is:
//
//   - every episode of the season sits directly in that one folder, itself
//     directly in the series folder, which is the only depth posterFor reads a
//     season folder's poster at;
//   - no other season has an episode directly in it, and none claimed it as
//     its FolderName, which a claimed folder whose every file lost its slot
//     to a tagged one elsewhere would otherwise slip past;
//   - its name does not read as a season folder (naming.IsSeasonFolder):
//     "Season 01" holding files tagged season 2 declares itself season 1's,
//     and its poster is not season 2's.
//
// A series keyed by show has no folder, and every season of it maps to "":
// its key opens with a slash no episode path does. The season row's own
// FolderName is not touched by any of this.
func seasonPosterFolders(parsed naming.ParsedSeries) map[int]string {
	// sole is the one folder every episode of a season sits in, or "" where
	// they sit in more than one, seasonsIn how many seasons have an episode
	// directly in each folder, and claimed every season's own FolderName. ""
	// also stands for an episode that is not exactly one folder below the
	// series folder.
	sole := make(map[int]string, len(parsed.Seasons))
	seasonsIn := map[string]int{}
	claimed := make(map[string]struct{}, len(parsed.Seasons))
	for _, season := range parsed.Seasons {
		if season.FolderName != "" {
			claimed[season.FolderName] = struct{}{}
		}
		own := map[string]struct{}{}
		last := ""
		for _, episode := range season.Episodes {
			last = episodeFolder(parsed.FolderName, episode.Path)
			own[last] = struct{}{}
		}
		if len(own) != 1 {
			last = ""
		}
		sole[season.Number] = last
		for folder := range own {
			seasonsIn[folder]++
		}
	}

	result := make(map[int]string, len(parsed.Seasons))
	for _, season := range parsed.Seasons {
		result[season.Number] = season.FolderName
		folder := sole[season.Number]
		_, taken := claimed[folder]
		// seasonsIn counts this season too, so 1 is no other season having an
		// episode there.
		if season.FolderName == "" && folder != "" && seasonsIn[folder] == 1 && !taken && !naming.IsSeasonFolder(folder) {
			result[season.Number] = folder
		}
	}
	return result
}

// episodeFolder is the name of the folder the episode at episodePath sits in,
// when that folder is directly below seriesFolder and the file directly in
// it: F for seriesFolder/F/file. It is "" for a path of any other shape.
// episodePath is relative to the library root, as naming.ParsedEpisode.Path
// is.
func episodeFolder(seriesFolder, episodePath string) string {
	below, ok := strings.CutPrefix(episodePath, seriesFolder+"/")
	if !ok {
		return ""
	}
	folder, file, ok := strings.Cut(below, "/")
	if !ok || file == "" || strings.Contains(file, "/") {
		return ""
	}
	return folder
}

// seriesPosterKeys lists the keys a series' image is looked up under, in the
// order covers.series tries them: the series' own poster, then each season's —
// its folder's before its numbered one — the regular seasons in ascending
// number and the specials (season 0) last, since a series is not its specials
// (ADR 0045). seasons is naming.ParsedSeries.Seasons, ascending by number, and
// posterFolders seasonPosterFolders' answer for them: the folder each season's
// poster is looked up under, which for a season only tags name is the one its
// episodes sit in.
func seriesPosterKeys(seriesFolder string, seasons []naming.ParsedSeason, posterFolders map[int]string) []posterKey {
	keys := make([]posterKey, 0, 1+2*len(seasons))
	keys = append(keys, posterKey{series: seriesFolder, whole: true})
	add := func(season naming.ParsedSeason) {
		if folder := posterFolders[season.Number]; folder != "" {
			keys = append(keys, posterKey{series: seriesFolder, folder: folder})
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
func (c *covers) settle(ctx context.Context, key posterKey) (posterImages, coverOutcome, bool, error) {
	poster, ok := c.posters[key]
	if !ok {
		return posterImages{}, coverKept, false, nil
	}
	if done, ok := c.settled[key]; ok {
		return done.ids, done.outcome, true, nil
	}
	compose := c.cover
	if key.isMovie() {
		compose = c.moviePortrait
	}
	ids, outcome, err := compose(ctx, poster)
	if err != nil {
		return posterImages{}, coverKept, true, err
	}
	if ctx.Err() == nil {
		if c.settled == nil {
			// A covers with no cache directory is built without one. It is
			// made here so that a poster such a scan cannot compose is still
			// warned about and counted once, however many rows ask.
			c.settled = make(map[posterKey]settledCover)
		}
		c.settled[key] = settledCover{ids: ids, outcome: outcome}
		switch outcome {
		case coverRefused:
			c.tally.refused++
		case coverKept:
			c.tally.kept++
		case coverReady:
			// Counted by cover, which knows whether it composed or found it.
		}
	}
	return ids, outcome, true, nil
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

// cover returns the identifiers of the cached pictures of poster, its cover
// and its portrait, composing and caching each first if the cache does not
// hold it.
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
//
// A poster is two pictures (ADR 0046), the cover and then the portrait, each
// under its own recipe and so its own identifier and cache file, and both
// identifiers come back. The cover decides the outcome: the portrait is not
// attempted for a poster whose cover was refused or kept, so a file that is no
// picture costs one ffmpeg run a scan and not two. A portrait that fails
// beside a cover that was made does not cost the row its cover: the poster is
// ready with the cover alone, and posterImages says whether the row keeps the
// portrait it holds or has none.
func (c *covers) cover(ctx context.Context, poster walkedPoster) (posterImages, coverOutcome, error) {
	if !c.composable(ctx, poster) {
		return posterImages{}, coverKept, nil
	}

	thumbnailer := c.rp.scanner.thumbnailer
	cover, outcome, coverMade, err := c.picture(ctx, poster, media.PosterRecipe, thumbnailer.ComposePoster)
	if err != nil || outcome != coverReady {
		return posterImages{}, outcome, err
	}
	portrait, portraitOutcome, portraitMade, err := c.picture(ctx, poster, media.PortraitPosterRecipe,
		thumbnailer.ComposePortraitPoster)
	if err != nil {
		return posterImages{}, coverKept, err
	}
	// Counted per poster, as coverTally says: composed when ffmpeg made
	// either picture.
	c.count(coverMade || portraitMade)
	// portrait is empty unless its outcome is coverReady.
	return posterImages{cover: cover, portrait: portrait, portraitKept: portraitOutcome == coverKept},
		coverReady, nil
}

// moviePortrait is cover for a film's poster (ADR 0047): it returns the
// identifier of the poster's cached 2:3 portrait alone, composing and caching
// it first if the cache does not hold it, and classifies a failure as cover
// does. A film shows its frame where a landscape picture is wanted, so no
// 16:9 cover is made for it, and a poster costs one ffmpeg run, not two.
func (c *covers) moviePortrait(ctx context.Context, poster walkedPoster) (posterImages, coverOutcome, error) {
	if !c.composable(ctx, poster) {
		return posterImages{}, coverKept, nil
	}
	portrait, outcome, made, err := c.picture(ctx, poster, media.PortraitPosterRecipe,
		c.rp.scanner.thumbnailer.ComposePortraitPoster)
	if err != nil || outcome != coverReady {
		return posterImages{}, outcome, err
	}
	c.count(made)
	return posterImages{portrait: portrait}, coverReady, nil
}

// count tallies one poster whose pictures are ready: composed where made says
// ffmpeg ran for any of them this scan, cached where the cache held them all.
func (c *covers) count(made bool) {
	if made {
		c.tally.composed++
	} else {
		c.tally.cached++
	}
}

// composable reports whether this scan can compose poster at all, logging
// why not where it cannot: a cancelled scan, no cache directory (said once
// for the root, since it is true of every poster in it, #86) or a poster the
// walk could not stat. Each leaves the poster's row as it is: coverKept.
// poster is a poster file, or a film's video standing in for one where its
// embedded cover is asked for (covers.embedded).
func (c *covers) composable(ctx context.Context, poster walkedPoster) bool {
	rp := c.rp
	if ctx.Err() != nil {
		return false
	}
	// No cache directory is a scan that cannot compose: see openCovers.
	if c.cache == nil {
		if !c.warnedNoCache {
			c.warnedNoCache = true
			rp.scanner.logger.WarnContext(ctx, "posters were not composed because no thumbnail cache is available",
				"library", rp.lib.Name)
		}
		return false
	}
	if !poster.statted {
		rp.scanner.logger.WarnContext(ctx, "a poster could not be examined by the walk",
			"library", rp.lib.Name, "file", poster.relPath)
		return false
	}
	return true
}

// picture returns the identifier of one cached picture of poster, the one
// compose makes and recipe names, composing and caching it first if the cache
// does not hold it. made reports whether ffmpeg ran for it. It is cover's
// step for one of a poster's two pictures, and classifies a failure as cover
// documents. covers.embedded hands it a film's video as poster: its warnings
// then name the video under file and media.EmbeddedPortraitRecipe under
// recipe, which is what tells them from a poster file's.
func (c *covers) picture(
	ctx context.Context,
	poster walkedPoster,
	recipe string,
	compose func(ctx context.Context, rootPath, relPath string) ([]byte, error),
) (id string, outcome coverOutcome, made bool, err error) {
	rp := c.rp
	id, err = library.ImageID(rp.scanner.imageIDKey, recipe, rp.lib.ID, poster.relPath,
		poster.size, poster.modTime.UnixNano())
	if err != nil {
		return "", coverKept, false, err
	}
	// Unreachable refusal, as in thumbnailAll: the id was minted just above.
	name, ok := cachefile.Thumbnails.Name(id)
	if !ok {
		return "", coverKept, false, nil
	}
	// The cache hit. Through cache, the directory tightenThumbnailDir checked,
	// never by path (#709).
	if _, err := c.cache.Stat(name); err == nil {
		rp.produced[id] = struct{}{}
		return id, coverReady, false, nil
	}

	image, err := compose(ctx, rp.lib.Path, poster.relPath)
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		// Shutdown stopped the scan; not worth a line, as in thumbnailAll.
		return "", coverKept, false, nil
	case errors.Is(err, media.ErrPosterUnavailable):
		// This ffmpeg cannot compose posters at all, which NewThumbnailer
		// said once at startup (#87): kept, and not said again per poster.
		// A picture the cache already holds was still served above. Kept
		// even for a poster replaced since its cover was made, which goes on
		// showing the old one until a restart with a working ffmpeg: the
		// accepted price of not clearing every season's cover over a
		// deployment fault.
		return "", coverKept, false, nil
	case posterRefused(err):
		// The poster's relative path, never the mount's, as thumbnailAll's
		// per-file lines carry.
		// The message says cover for either picture, as it always has; recipe
		// tells the two apart.
		rp.scanner.logger.WarnContext(ctx, "a poster could not be composed into a cover",
			"library", rp.lib.Name, "file", poster.relPath, "recipe", recipe, "error", err)
		return "", coverRefused, false, nil
	default:
		rp.scanner.logger.WarnContext(ctx, "a poster could not be read",
			"library", rp.lib.Name, "file", poster.relPath, "recipe", recipe, "error", err)
		return "", coverKept, false, nil
	}
	if err := writeAtomically(c.cache, name, image); err != nil {
		// withoutPath for thumbnailAll's reason: the temp name is id-derived.
		rp.scanner.logger.WarnContext(ctx, "could not write a poster's cover to the cache",
			"library", rp.lib.Name, "file", poster.relPath, "recipe", recipe, "error", withoutPath(err))
		return "", coverKept, false, nil
	}
	rp.produced[id] = struct{}{}
	return id, coverReady, true, nil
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
