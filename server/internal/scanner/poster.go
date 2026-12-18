package scanner

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// posterBase is the base name, without extension, of the poster a season
// folder holds, and the suffix of one the series folder holds for a numbered
// season. Matched lowercased, as isSidecar matches its extension.
const posterBase = "poster"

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

// posterFor decides whether the file at relPath is a season's poster and which
// season's (ADR 0043), reporting false and the zero key for anything else.
//
// Only a series library has them. The layout is strictly series folder, season
// folder, file, so position is half the test: poster.<ext> exactly two folders
// deep is that season folder's poster, and season<NN>-poster.<ext> or
// season-specials-poster.<ext> exactly one folder deep is the poster of season
// NN, or of season 0, of that series. The same names anywhere else — a
// series' own poster.jpg, either name at the root or a level too deep — are
// not posters this server reads, and the walk goes on reporting them. Names
// and extensions are compared lowercased; the folder names are kept as
// written, since reconcileSeries looks them up as written.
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

	switch len(parts) {
	case 3:
		if base != posterBase || parts[0] == "" || parts[1] == "" {
			return posterKey{}, false
		}
		return posterKey{series: parts[0], folder: parts[1]}, true
	case 2:
		if parts[0] == "" {
			return posterKey{}, false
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

// covers is one root's season posters, and the means to turn one into a cached
// cover when a season asks for it through resolve (#75, ADR 0043). A nil
// *covers is a scan that cannot judge, and resolve then keeps every stored
// cover.
//
// Nothing is composed until a season asks. A poster is a file anyone who can
// write to the share can plant by the thousand — season0000-poster.jpg to
// season9999-poster.jpg beside one video — and a pass that composed every
// poster it saw would fork ffmpeg for each of them on every scan. Asked for by
// the seasons the scan actually writes, the work is bounded by them: one
// poster a season, its folder's or else its number's. They are composed one
// after another, so the first scan of a library with many posters waits on
// one ffmpeg run per postered season before its titles are written.
type covers struct {
	// posters holds each poster the walk saw, by the season it is for. Where
	// two files claim one key, the first in path order is kept, so the choice
	// is stable across scans.
	posters map[posterKey]walkedPoster
	// cache is the thumbnail cache directory, opened and checked by
	// tightenThumbnailDir, which every cover is looked up in and written
	// through. Nil when there is no poster to compose. close closes it.
	cache *os.Root
	// rp is the pass the posters belong to: its scanner composes, its library
	// names the root, and its produced set records every cover found or made.
	rp *rootPass
}

// openCovers gathers the season posters the walk collected under one root,
// rp.walked.posters, for upsertSeason to resolve each season's cover from. The
// caller closes the result, which accepts being nil.
//
// A nil result keeps every stored cover, and is what a scan that cannot judge
// gets: a walk that was truncated or spent its pruned-byte budget, which may
// not have reached a poster that is still there; a deployment with no ffmpeg;
// and a cache directory that could not be made or trusted. A root with no
// poster at all is not one of those: it gets an empty covers, under which a
// season whose poster has gone loses its cover.
func (rp *rootPass) openCovers(ctx context.Context) *covers {
	if rp.walked.truncated || rp.walked.prunedIncomplete {
		return nil
	}
	if len(rp.walked.posters) == 0 {
		return &covers{rp: rp}
	}
	if rp.scanner.thumbnailer == nil {
		return nil
	}

	// thumbnailAll has usually made and checked the directory already; it
	// returns early on a root with nothing to extract, so this does not rely
	// on it.
	if err := os.MkdirAll(rp.scanner.thumbnailDir, thumbnailDirMode); err != nil {
		rp.scanner.logger.WarnContext(ctx, "could not create the thumbnail cache directory",
			"error", err)
		return nil
	}
	cache := tightenThumbnailDir(ctx, rp.scanner.logger, rp.scanner.thumbnailDir)
	if cache == nil {
		// Warned about inside.
		return nil
	}

	posters := make(map[posterKey]walkedPoster, len(rp.walked.posters))
	sorted := slices.Clone(rp.walked.posters)
	slices.SortFunc(sorted, func(a, b walkedPoster) int { return strings.Compare(a.relPath, b.relPath) })
	for _, poster := range sorted {
		key, ok := posterFor(poster.relPath, rp.lib.Type)
		if !ok {
			continue
		}
		if _, taken := posters[key]; !taken {
			posters[key] = poster
		}
	}
	return &covers{posters: posters, cache: cache, rp: rp}
}

// close releases the cache directory openCovers opened. It accepts a nil
// receiver and one with no directory.
func (c *covers) close() {
	if c != nil && c.cache != nil {
		_ = c.cache.Close()
	}
}

// resolve is what a season row's ImageID should hold: the cover of the poster
// in the season's own folder, else of the series folder's numbered poster for
// it, else nil — a season with no poster has no cover of its own, and one
// whose poster was removed loses it (ADR 0043).
//
// The season folder's poster wins whenever it is there, also when it cannot be
// composed: a refused one leaves the season with no cover rather than falling
// back to the other file, so what the household put in the folder is what
// decides. A poster that could not be read this scan keeps the stored value,
// on the rule descriptions.resolve follows for an unreadable sidecar.
//
// A season with no folder — one only embedded tags name — is reached by a
// numbered poster alone.
//
// The error is library.ImageID's for a key it refuses, passed through bare.
func (c *covers) resolve(ctx context.Context, series, folder string, number int, stored *string) (*string, error) {
	if c == nil {
		return stored, nil
	}
	keys := []posterKey{{series: series, number: number}}
	if folder != "" {
		keys = []posterKey{{series: series, folder: folder}, keys[0]}
	}
	for _, key := range keys {
		poster, ok := c.posters[key]
		if !ok {
			continue
		}
		id, outcome, err := c.cover(ctx, poster)
		if err != nil {
			return nil, err
		}
		switch outcome {
		case coverReady:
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
	if !poster.statted || ctx.Err() != nil {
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
		rp.scanner.logger.WarnContext(ctx, "a season's poster could not be composed into a cover",
			"library", rp.lib.Name, "file", poster.relPath, "error", err)
		return "", coverRefused, nil
	default:
		rp.scanner.logger.WarnContext(ctx, "a season's poster could not be read",
			"library", rp.lib.Name, "file", poster.relPath, "error", err)
		return "", coverKept, nil
	}
	if err := writeAtomically(c.cache, name, image); err != nil {
		// withoutPath for thumbnailAll's reason: the temp name is id-derived.
		rp.scanner.logger.WarnContext(ctx, "could not write a season's cover to the cache",
			"library", rp.lib.Name, "file", poster.relPath, "error", withoutPath(err))
		return "", coverKept, nil
	}
	rp.produced[id] = struct{}{}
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
