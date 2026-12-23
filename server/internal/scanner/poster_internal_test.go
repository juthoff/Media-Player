// Tests for posterFor, the rule that decides by its path alone whether a file
// the walk meets is a season's or a series' poster, and for the pieces of the
// cover pass a scan cannot be driven into cheaply from outside: covers.resolve's
// and covers.series' answers where no composition happens, what openCovers
// hands a scan that cannot say which posters exist and one that cannot compose
// them, and posterRefused's classification of a composition's error (ADR 0043,
// #75, #86).
//
// Package scanner, not scanner_test: posterFor, posterKey, covers, openCovers
// and posterRefused are unexported. posterFor and posterRefused are pure
// functions, so a table states them more plainly than a scan could; openCovers,
// resolve and series are handed a rootPass built by hand, as
// thumbnailcache_internal_test.go hands thumbnailAll one. poster_test.go covers
// what a scan does with the files these rules accept.
//
// Scenarios:
//  1. a poster inside a season folder is recognised — checks: the ok result,
//     and posterKey.series, posterKey.folder, posterKey.number (0) and
//     posterKey.whole (false) for poster, folder and cover with .jpg, .jpeg
//     and .png, any case of name and extension, a German season folder and a
//     non-ASCII series name
//  2. a numbered poster beside the season folders is recognised — checks: the
//     ok result, and posterKey.series, posterKey.folder (""),
//     posterKey.number and posterKey.whole (false) for season01, season1,
//     season00, season0, four digits, season-specials (season 0), and any
//     case of name and extension
//  3. everything else is not a poster this server reads — checks: the ok
//     result is false, and the zero posterKey, for any of the three at the
//     root or three
//     folders deep; another image extension; another artwork name (fanart,
//     banner, landscape); a numbered name with cover rather than poster; a
//     name with something before or after the expected one that does not end
//     in -poster; an empty series folder name; and the empty path. A season's
//     name ending in -poster that no season's poster can carry — inside a
//     season folder, at the root, with no number, five digits, a separator
//     before the digits, non-ASCII digits, staffel — is no season's and,
//     since #113, a film's: scenario 18
//  4. resolve answers without composing wherever it can — checks: the
//     *string it returns and its error, for a nil covers (the stored value,
//     a cover or nil), an empty covers (nil), a poster for another season or
//     another series (nil), a season folder poster the walk could not stat
//     (the stored value, and no fall back to a numbered poster or the
//     series' poster beside it), a season reached through its number alone
//     (the stored value, and no fall back to the series' poster), a season
//     with no folder beside a folder's poster (nil), a season with no poster
//     of its own reached through the series' poster (the stored value when
//     unstatted, library.ErrNoImageIDKey when statted, proving it was
//     asked), another series' poster (nil), a cancelled context (the stored
//     value), a refused image-id key (nil and library.ErrNoImageIDKey,
//     passed through bare), and a covers that holds posters but no cache
//     directory, a scan that cannot compose (the stored value for a season
//     whose own or whose series' poster is there, nil for a season no poster
//     reaches)
//  5. openCovers returns nil where a scan cannot say which posters exist, and
//     otherwise gathers the posters without composing any — checks: whether
//     it returns nil; for a non-nil result, each posterKey's relPath in
//     covers.posters — poster before folder before cover, then the first in
//     path order, where several files claim one key, in a series folder and
//     in a season folder alike — and whether covers.cache holds a directory;
//     and that the fake ffmpeg was never forked — for a truncated walk and
//     one that spent its pruned-byte budget, with and without posters, a root
//     with no poster and no thumbnailer, posters with no thumbnailer and a
//     cache path that is a regular file (the posters, ranked, and no cache),
//     and posters with a usable cache
//  6. posterRefused tells a fact about the poster from a fact about the
//     moment — checks: its answer, bare and wrapped with %w, for
//     media.ErrPosterTooLarge, a *media.ExtractError, media.ErrNoFrame,
//     media.ErrExtractTooLarge and media.ErrNotRegularFile (true), and
//     fs.ErrPermission, fs.ErrNotExist, context.DeadlineExceeded,
//     context.Canceled, media.ErrExtractInterrupted,
//     media.ErrExtractMemoryLimitFailed and a plain error (false)
//  7. a series' own poster, folder or cover image directly in its folder is
//     the series' poster — checks: the ok result, and posterKey.series (as
//     written), posterKey.folder (""), posterKey.number (0) and
//     posterKey.whole (true), for each of the three names, each extension,
//     any case, and a non-ASCII series name
//  8. series answers without composing wherever it can — checks: the *string
//     it returns and its error, for a nil covers (the stored image when there
//     is one, else the frame), an empty covers (the frame, never the stored
//     cover), a poster of another series or of one of the series' seasons
//     only (the frame), a series poster the walk could not stat and a
//     cancelled context (the stored image when there is one, else the
//     frame), a refused image-id key (library.ErrNoImageIDKey, proving the
//     series' poster was asked for), and a covers that holds posters but no
//     cache directory (the stored image, else the frame, while the series'
//     poster is there; the frame over a stored image when it is not)
//  9. a poster the walk could not stat is warned about where it is asked for,
//     and counted as kept in the summary close logs — checks, through series
//     and through resolve: the number of WARN records whose msg is
//     unexaminedPosterMessage before close, and their library and file
//     attributes; after close, the number of records whose msg is
//     posterSummaryMessage, its level, and its library, composed, cached,
//     refused and kept attributes
//  10. a covers that knows posters and cannot compose them warns once for the
//     root however many posters are asked about, and counts each as kept —
//     checks, for two series each with its own poster: the number of WARN
//     records whose msg is noCacheMessage before close, and its library
//     attribute; after close, the summary's level and its library, composed,
//     cached, refused and kept attributes
//  11. series asked for a series folder with no poster of its own, in a root
//     whose other series have one, logs nothing at INFO or WARN — checks: the
//     number of records at either level before close (DEBUG is not counted)
//  12. posterImages.portraitFor says what a row's PosterID holds — checks: the
//     *string it returns, for a portrait made (a pointer to it, whatever is
//     stored, kept or not), one not made and kept (the stored value, nil or
//     not), and one not made and not kept, a refused portrait (nil, even with
//     a stored value)
//  13. reportUnmatched names the posters nothing claimed, up to
//     maxUnmatchedPosterLines, and counts the rest — checks: the
//     unmatchedPosterMessage records' file attributes in order and the
//     morePostersMessage records' count and more attribute, for a nil covers
//     (nothing, and no panic), a cancelled context (nothing), every poster
//     claimed (nothing), exactly maxUnmatchedPosterLines unclaimed (all named,
//     no count), one more than that (the first twenty in path order named,
//     more=1), and claimed posters among unclaimed ones (only the unclaimed
//     named)
//  14. a poster's name folds by ASCII case only (#90) — checks: posterFor's
//     ok and key for season-specials-poster spelled with U+0130, a dotted
//     capital I that Unicode lowercases to i (not the specials' poster: since
//     #113 a film's, under the stem as written), and in ASCII capitals (the
//     specials' poster)
//
// A movie library's posters (#109, ADR 0047): a film's portrait is composed
// from <video stem>-poster beside it, else from poster, folder or cover in a
// folder that holds that film alone.
//  15. posterFor reads a movie library's posters by the two rules, and a
//     series library's answers do not change — checks: the ok result and
//     posterKey.movieFile (the stem's relative path as written, the stem
//     alone at the root) for <stem>-poster in any case and any extension of
//     the three, at the root, one and two folders deep; posterKey.movieFolder
//     (the folder's relative path as written) for poster, folder and cover in
//     any case, one and two folders deep; and the zero key for a folder poster
//     at the root, a GIF, a text file, an empty stem, no extension, another
//     artwork name, -cover in place of -poster, an empty folder name anywhere
//     in the path (a folder poster at the root or below a real folder, a
//     stem poster at the root or below a real folder)
//  16. covers.movie answers what a film's PosterID holds without composing
//     wherever it can — checks: the *string it returns and its error, for a
//     nil covers (the stored value), an empty covers (nil), a stem poster the
//     walk could not stat (the stored value, and no fall back to a statted
//     folder poster beside it), a statted stem poster (library.ErrNoImageIDKey,
//     proving it was asked), a statted folder poster of a film alone in its
//     folder (library.ErrNoImageIDKey) and of a film that is not (nil, not
//     asked), an unstatted folder poster (the stored value), another film's
//     stem poster (nil, not asked), a film at the root beside a folder's poster
//     (nil, not asked), a cancelled context (the stored value), a covers that
//     cannot compose (the stored value while a poster is there, nil when none
//     is), and outcomes already settled this scan: a ready stem or folder
//     poster (its portrait), a refused stem poster (nil, even with a stored
//     value and a ready folder poster beside it), and a ready folder poster
//     of a film that is not alone in its folder (nil)
//  17. the keys a film looks under are claimed, so reportUnmatched names only
//     the movie posters no film looked for — checks: the unmatchedPosterMessage
//     records' file attributes, for a stem poster and a folder poster a lone
//     film looked under, a stem poster of no film, a folder poster in a folder
//     of two films, and a stem poster of one of those two
//
// A film in a series library (#113, amending ADR 0047): a file whose embedded
// kind is Movie is routed as a film in a series root (#601), and takes the
// <video name>-poster beside it, never a folder's poster.
//  18. posterFor reads a series library's <stem>-poster as a film's after its
//     series' and seasons' own names — checks: the ok result and
//     posterKey.movieFile (the stem's relative path as written, the stem alone
//     at the root) for <stem>-poster in a series folder, in a season folder,
//     at the root and three folders deep, with -POSTER folded; the season's or
//     series' key, not a film's, where the name is also theirs
//     (Season01-poster and season-specials-poster in a series folder, poster
//     in a series folder, folder in a season folder); the zero key for cover
//     three folders deep (no film folder poster in a series library), an
//     empty stem in a folder and at the root, an empty folder name and a GIF;
//     and a film's key for a season-like name no season's poster can carry
//     (scenario 3's former refusals)
//
// A season placed by its episodes' tags alone has no folder, and its folder
// poster is looked for in the one folder its episodes sit in.
//  19. seasonPosterFolders names, for every season of a parsed series, the
//     folder its folder poster is looked up under — checks: the whole
//     map[int]string it returns, for a season with a folder (that folder), a
//     folderless season whose episodes all sit in one folder naming does not
//     read as a season folder (1 Season and the padded 01 Season, alone and
//     beside a season with a folder, and the specials' 0 Season), and "" for a
//     folderless season with no episode, whose episodes sit in two folders,
//     in a folder shared by two seasons (both seasons ""), in a folder that is
//     another season's FolderName (sharing it with that season's episode, and
//     alone in it while that season's episode sits elsewhere), in a word-form
//     season folder (Season 01, its episode tagged season 2), loose in the
//     series folder, two folders deep, outside the series folder, behind a
//     doubled slash, at a path ending in a slash, and in a series keyed by its
//     show; and an empty map for a series with no season
//
// Out of scope:
//   - Whether the folder a poster sits in is a season folder naming
//     understands. posterFor is handed a path, not the parsed series; which
//     season a key lands on is the poster pass's question, and poster_test.go
//     asks it through a scan.
//   - A dot-named poster: the walk drops a hidden file before it would ever ask
//     (walkRoot's isHidden), and poster_test.go pins that it stays dropped.
//   - resolve's and series' arms that compose — a cache hit, a composition, a
//     refusal and a failed cache write — and cover's own body: each needs a
//     real thumbnailer and cache, which poster_test.go's scans provide. So
//     does series' answer for a refused poster (the frame) and a ready one
//     (the cover's identifier).
//   - openCovers when MkdirAll succeeds but tightenThumbnailDir refuses the
//     directory: that refusal is thumbnailcache_internal_test.go's scenarios 1
//     and 8, and the covers with no cache it leads to here is the same one
//     scenario 5's regular file reaches through MkdirAll.
//   - The summary's series and seasons attributes in scenarios 9 and 10: what
//     they count for a kept poster is not specified; poster_test.go pins them
//     where a cover is composed, found in the cache, or refused.
//   - A nil covers, a scan whose walk was truncated with posters in it: a nil
//     receiver has no pass to log through, and staging the truncated walk
//     black-box is thumbnail_test.go's scenario 43's cost.
package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// TestPosterFor covers scenarios 1 to 3, 7, 14, 15 and 18. See the file header.
func TestPosterFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// relPath is the slash-relative path below the library root.
		relPath string
		// kind is the type of the library the path is under.
		kind library.Type
		// wantKey is the key posterFor must return; the zero key when it must
		// not recognise the path.
		wantKey posterKey
		// wantOK is whether posterFor must recognise the path.
		wantOK bool
	}{
		// Scenario 1: inside the season's own folder.
		{
			name:    "poster.jpg inside a season folder",
			relPath: "Dark/Season 01/poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Season 01"},
			wantOK:  true,
		},
		{
			name:    "poster.jpeg inside a German season folder",
			relPath: "Dark/Staffel 02/poster.jpeg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 02"},
			wantOK:  true,
		},
		{
			name:    "poster.png inside a season folder",
			relPath: "Dark/Staffel 03/poster.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 03"},
			wantOK:  true,
		},
		{
			name:    "Poster.JPG in any case, with the folder kept as written",
			relPath: "Dark/STAFFEL 01/Poster.JPG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "STAFFEL 01"},
			wantOK:  true,
		},
		{
			name:    "POSTER.PNG in upper case",
			relPath: "Dark/Staffel 01/POSTER.PNG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 01"},
			wantOK:  true,
		},
		{
			name:    "a series folder with a non-ASCII name",
			relPath: "Haus des Geldes – Teil Zwei/Staffel 01/poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Haus des Geldes – Teil Zwei", folder: "Staffel 01"},
			wantOK:  true,
		},
		{
			name:    "folder.jpg inside a season folder",
			relPath: "Dark/Staffel 01/folder.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 01"},
			wantOK:  true,
		},
		{
			name:    "cover.png inside a season folder",
			relPath: "Dark/Staffel 01/cover.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 01"},
			wantOK:  true,
		},
		{
			name:    "Folder.JPEG in any case inside a season folder",
			relPath: "Dark/Staffel 02/Folder.JPEG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 02"},
			wantOK:  true,
		},
		{
			name:    "COVER.JPG in upper case inside a season folder",
			relPath: "Dark/Staffel 03/COVER.JPG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 03"},
			wantOK:  true,
		},

		// Scenario 7: the series' own, directly in its folder.
		{
			name:    "the series' own poster.jpg directly in its folder",
			relPath: "Dark/poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "folder.jpg directly in the series folder",
			relPath: "Dark/folder.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "cover.jpeg directly in the series folder",
			relPath: "Dark/cover.jpeg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "Poster.PNG in any case in the series folder",
			relPath: "Dark/Poster.PNG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "FOLDER.JPG in upper case in the series folder",
			relPath: "Dark/FOLDER.JPG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "cover.jpg in a series folder with a non-ASCII name, kept as written",
			relPath: "Haus des Geldes – Teil Zwei/cover.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Haus des Geldes – Teil Zwei", whole: true},
			wantOK:  true,
		},

		// Scenario 2: numbered, beside the season folders.
		{
			name:    "season01-poster.jpg is season 1",
			relPath: "Dark/season01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 1},
			wantOK:  true,
		},
		{
			name:    "season1-poster.jpg, unpadded, is season 1 too",
			relPath: "Dark/season1-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 1},
			wantOK:  true,
		},
		{
			name:    "season12-poster.png is season 12",
			relPath: "Dark/season12-poster.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 12},
			wantOK:  true,
		},
		{
			name:    "four digits are the most a number may have",
			relPath: "Dark/season1234-poster.jpeg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 1234},
			wantOK:  true,
		},
		{
			name:    "four digits of padding still read as the number",
			relPath: "Dark/season0003-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 3},
			wantOK:  true,
		},
		{
			name:    "season00-poster.jpg is the specials, season 0",
			relPath: "Dark/season00-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},
		{
			name:    "season0-poster.jpg is season 0 as well",
			relPath: "Dark/season0-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},
		{
			name:    "season-specials-poster.png is season 0",
			relPath: "Dark/season-specials-poster.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},
		{
			name:    "Season02-Poster.Jpeg in mixed case",
			relPath: "Dark/Season02-Poster.Jpeg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 2},
			wantOK:  true,
		},
		{
			name:    "SEASON-SPECIALS-POSTER.JPG in upper case",
			relPath: "Dark/SEASON-SPECIALS-POSTER.JPG",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},

		// Scenario 15: a movie library's posters (#109, ADR 0047). Before
		// #109 every one of these was no poster: a movie library had none.
		{
			name:    "a film's <stem>-poster.jpg beside it in its folder",
			relPath: "Film/Film-poster.jpg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Film/Film"},
			wantOK:  true,
		},
		{
			name:    "a <stem>-poster.JPG beside a film at the library root, the stem alone",
			relPath: "Film-poster.JPG",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Film"},
			wantOK:  true,
		},
		{
			name:    "a stem with spaces, brackets and a year, kept as written",
			relPath: "Film (2001)/Film (2001)-poster.jpeg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Film (2001)/Film (2001)"},
			wantOK:  true,
		},
		{
			name:    "-POSTER.PNG in upper case folds, the stem keeps its case",
			relPath: "Film/Der Film-POSTER.PNG",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Film/Der Film"},
			wantOK:  true,
		},
		{
			name:    "a <stem>-poster two folders deep",
			relPath: "Sammlung/Teil 1/Film-poster.png",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Sammlung/Teil 1/Film"},
			wantOK:  true,
		},
		{
			// The stem rule reads any name ending in -poster: season01 is a
			// film's stem like any other in a movie library.
			name:    "season01-poster.jpg in a folder of a movie library is the poster of a film season01",
			relPath: "Dark/season01-poster.jpg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFile: "Dark/season01"},
			wantOK:  true,
		},
		{
			name:    "a film folder's poster.jpg",
			relPath: "Film/poster.jpg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFolder: "Film"},
			wantOK:  true,
		},
		{
			name:    "a film folder's folder.png",
			relPath: "Film/folder.png",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFolder: "Film"},
			wantOK:  true,
		},
		{
			name:    "a film folder's Cover.jpeg in mixed case",
			relPath: "Film/Cover.jpeg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFolder: "Film"},
			wantOK:  true,
		},
		{
			name:    "a film's own poster.jpg in a folder named with a year",
			relPath: "Casablanca (1942)/poster.jpg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFolder: "Casablanca (1942)"},
			wantOK:  true,
		},
		{
			name:    "a folder poster two folders deep is that folder's",
			relPath: "Sammlung/Teil 1/cover.jpg",
			kind:    library.TypeMovie,
			wantKey: posterKey{movieFolder: "Sammlung/Teil 1"},
			wantOK:  true,
		},
		{
			name:    "poster.jpg at a movie library's root is no film's",
			relPath: "poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "folder.png at a movie library's root is no film's",
			relPath: "folder.png",
			kind:    library.TypeMovie,
		},
		{
			name:    "a GIF folder poster in a movie library",
			relPath: "Film/poster.gif",
			kind:    library.TypeMovie,
		},
		{
			name:    "a GIF <stem>-poster in a movie library",
			relPath: "Film/Film-poster.gif",
			kind:    library.TypeMovie,
		},
		{
			name:    "a text file in a movie library",
			relPath: "Film/sub/x.txt",
			kind:    library.TypeMovie,
		},
		{
			name:    "-poster.jpg with an empty stem at the root",
			relPath: "-poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "-poster.jpg with an empty stem in a folder",
			relPath: "Film/-poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "a stem poster with no extension",
			relPath: "Film/Film-poster",
			kind:    library.TypeMovie,
		},
		{
			name:    "fanart.jpg in a film folder",
			relPath: "Film/fanart.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "a stem followed by -cover rather than -poster",
			relPath: "Film/Film-cover.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "a film folder poster under an empty folder name",
			relPath: "/poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			// Without the empty-segment refusal this is movieFolder "Film/",
			// a folder no film's path.Dir ever names.
			name:    "a film folder poster under an empty folder name below a real one",
			relPath: "Film//poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			// Without the refusal this is movieFile "/Film", a stem no
			// relative video path carries.
			name:    "a stem poster under an empty folder name at the root",
			relPath: "/Film-poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "a stem poster under an empty folder name below a real one",
			relPath: "Film//Film-poster.jpg",
			kind:    library.TypeMovie,
		},

		// Scenario 18: a film's <video name>-poster in a series library
		// (#113, amending ADR 0047). Before #113 the stem rule was the movie
		// library's alone and every one of these was no poster, so a
		// Movie-tagged file in a series root could never have one.
		{
			name:    "a <stem>-poster.jpg in a series folder is a film's",
			relPath: "Dark/Dark-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/Dark"},
			wantOK:  true,
		},
		{
			name:    "a <stem>-poster.jpg in a season folder of a series library is a film's",
			relPath: "Dark/Staffel 01/Dark-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/Staffel 01/Dark"},
			wantOK:  true,
		},
		{
			name:    "a <stem>-poster.jpg at a series library's root is a film's, the stem alone",
			relPath: "Film-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Film"},
			wantOK:  true,
		},
		{
			name:    "a <stem>-poster.png three folders deep in a series library is a film's",
			relPath: "a/b/c/Film-poster.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "a/b/c/Film"},
			wantOK:  true,
		},
		{
			name:    "-POSTER.JPG in upper case in a series library folds, the stem keeps its case",
			relPath: "Dark/Staffel 01/Der Film-POSTER.JPG",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/Staffel 01/Der Film"},
			wantOK:  true,
		},
		{
			// The series' and the seasons' names are asked first: a numbered
			// poster stays its season's though season01 could be a film's stem.
			name:    "Season01-poster.jpg in a series folder stays season 1's, not a film's",
			relPath: "Dark/Season01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 1},
			wantOK:  true,
		},
		{
			name:    "season-specials-poster.jpg in a series folder stays season 0's, not a film's",
			relPath: "Dark/season-specials-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},
		{
			name:    "poster.jpg in a series folder stays the series' own, not a film folder's",
			relPath: "Dark/poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", whole: true},
			wantOK:  true,
		},
		{
			name:    "folder.jpg in a season folder stays the season's, not a film folder's",
			relPath: "Dark/Staffel 01/folder.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", folder: "Staffel 01"},
			wantOK:  true,
		},
		{
			// No folder poster for a film in a series root.
			name:    "cover.jpg three folders deep in a series library is no film folder's",
			relPath: "a/b/c/cover.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "-poster.jpg with an empty stem in a series folder",
			relPath: "Dark/-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "-poster.jpg with an empty stem at a series library's root",
			relPath: "-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a stem poster under an empty folder name in a series library",
			relPath: "Dark//Film-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a GIF <stem>-poster in a series library",
			relPath: "Dark/Staffel 01/Film-poster.gif",
			kind:    library.TypeSeries,
		},

		// Scenario 3: not a poster this server reads.
		{
			name:    "poster.jpg at the library root",
			relPath: "poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "folder.jpg at the library root",
			relPath: "folder.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "cover.png at the library root",
			relPath: "cover.png",
			kind:    library.TypeSeries,
		},
		{
			name:    "poster.jpg three folders deep",
			relPath: "Dark/Staffel 01/Extras/poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "folder.jpg three folders deep",
			relPath: "Dark/Staffel 01/Extras/folder.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "cover.jpg three folders deep",
			relPath: "Dark/Staffel 01/Extras/cover.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a WebP poster in the series folder",
			relPath: "Dark/poster.webp",
			kind:    library.TypeSeries,
		},
		{
			name:    "a GIF poster in the series folder",
			relPath: "Dark/poster.gif",
			kind:    library.TypeSeries,
		},
		{
			name:    "a GIF folder image in a season folder",
			relPath: "Dark/Staffel 01/folder.gif",
			kind:    library.TypeSeries,
		},
		{
			name:    "banner.jpg in the series folder",
			relPath: "Dark/banner.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "landscape.jpg in the series folder",
			relPath: "Dark/landscape.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a numbered name with cover rather than poster",
			relPath: "Dark/season01-cover.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a numbered name with folder rather than poster",
			relPath: "Dark/season01-folder.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "something before folder in the series folder",
			relPath: "Dark/myfolder.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "something after cover in the series folder",
			relPath: "Dark/covers.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "something after the extension in the series folder",
			relPath: "Dark/poster.jpg.bak",
			kind:    library.TypeSeries,
		},
		{
			name:    "a series poster under an empty folder name",
			relPath: "/poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a season poster under an empty season folder name",
			relPath: "Dark//folder.jpg",
			kind:    library.TypeSeries,
		},
		// Scenario 18 again: a season's name where no season's poster can be
		// is no season's, and since #113 its -poster suffix makes it a film's.
		{
			name:    "season01-poster.jpg inside a season folder is no season's but a film's",
			relPath: "Dark/Staffel 01/season01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/Staffel 01/season01"},
			wantOK:  true,
		},
		{
			name:    "season01-poster.jpg at the library root is no season's but a film's",
			relPath: "season01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "season01"},
			wantOK:  true,
		},
		{
			name:    "season-specials-poster.png at the library root is no season's but a film's",
			relPath: "season-specials-poster.png",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "season-specials"},
			wantOK:  true,
		},
		{
			name:    "a GIF poster inside a season folder",
			relPath: "Dark/Staffel 01/poster.gif",
			kind:    library.TypeSeries,
		},
		{
			name:    "a GIF numbered poster",
			relPath: "Dark/season01-poster.gif",
			kind:    library.TypeSeries,
		},
		{
			name:    "a WebP numbered poster",
			relPath: "Dark/season01-poster.webp",
			kind:    library.TypeSeries,
		},
		{
			name:    "fanart.jpg inside a season folder",
			relPath: "Dark/Staffel 01/fanart.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "fanart.jpg in the series folder",
			relPath: "Dark/fanart.jpg",
			kind:    library.TypeSeries,
		},
		// Scenario 18 again: names numberedPosterSeason refuses that end in
		// -poster are no season's, and since #113 a film's, by the stem.
		{
			name:    "season-poster.jpg with no number is no season's but a film's",
			relPath: "Dark/season-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season"},
			wantOK:  true,
		},
		{
			name:    "five digits are one too many for a season, so it is a film's",
			relPath: "Dark/season12345-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season12345"},
			wantOK:  true,
		},
		{
			name:    "five digits are one too many for a season even when they are padding, so it is a film's",
			relPath: "Dark/season00001-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season00001"},
			wantOK:  true,
		},
		{
			name:    "a hyphen between season and its digits is no season's but a film's",
			relPath: "Dark/season-01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season-01"},
			wantOK:  true,
		},
		{
			name:    "a space between season and its digits is no season's but a film's",
			relPath: "Dark/season 01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season 01"},
			wantOK:  true,
		},
		{
			name:    "no hyphen before poster",
			relPath: "Dark/season01poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "Arabic-Indic digits, which are not ASCII digits, make no season's but a film's",
			relPath: "Dark/season١-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season١"},
			wantOK:  true,
		},
		{
			name:    "the German word for season is not part of this spelling, so it is a film's",
			relPath: "Dark/staffel01-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/staffel01"},
			wantOK:  true,
		},
		{
			name:    "something before poster in a season folder",
			relPath: "Dark/Staffel 01/myposter.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "something after the extension",
			relPath: "Dark/Staffel 01/poster.jpg.bak",
			kind:    library.TypeSeries,
		},
		{
			name:    "a numbered poster with no extension",
			relPath: "Dark/season01-poster",
			kind:    library.TypeSeries,
		},
		{
			name:    "a poster with no extension inside a season folder",
			relPath: "Dark/Staffel 01/poster",
			kind:    library.TypeSeries,
		},
		{
			name:    "the empty path",
			relPath: "",
			kind:    library.TypeSeries,
		},
		// Scenario 14: names fold by ASCII case only (#90). U+0130, a dotted
		// capital I, lowercases to an ASCII i under Unicode rules, so a fold
		// that is not ASCII-only would read this look-alike as the specials'
		// poster. Since #113 its -poster suffix makes it a film's, under the
		// stem as written: still not the specials'.
		{
			name:    "a non-ASCII look-alike of season-specials-poster is a film's, not the specials'",
			relPath: "Dark/season-spec\u0130als-poster.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{movieFile: "Dark/season-spec\u0130als"},
			wantOK:  true,
		},
		{
			name:    "an ASCII capital I in season-specials-poster still folds",
			relPath: "Dark/SEASON-SPECIALS-POSTER.jpg",
			kind:    library.TypeSeries,
			wantKey: posterKey{series: "Dark", number: 0},
			wantOK:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the ok result, and posterKey.series,
			// posterKey.folder, posterKey.number, posterKey.whole,
			// posterKey.movieFile and posterKey.movieFolder.
			t.Parallel()

			gotKey, gotOK := posterFor(tc.relPath, tc.kind)
			if gotOK != tc.wantOK {
				t.Errorf("posterFor(%q, %q) ok = %v, want %v", tc.relPath, tc.kind, gotOK, tc.wantOK)
			}
			if gotKey != tc.wantKey {
				t.Errorf("posterFor(%q, %q) = %+v, want %+v", tc.relPath, tc.kind, gotKey, tc.wantKey)
			}
		})
	}
}

// statted returns a walkedPoster at relPath whose fingerprint the walk read.
func statted(relPath string) walkedPoster {
	return walkedPoster{
		relPath: relPath,
		size:    2048,
		modTime: time.Unix(1_700_000_000, 0),
		statted: true,
	}
}

// unstatted returns a walkedPoster at relPath the walk could not stat.
func unstatted(relPath string) walkedPoster {
	return walkedPoster{relPath: relPath}
}

// handBuiltCovers returns a covers over posters for a series root, built as
// openCovers would but without a walk. Its Scanner has no image-id key, so any
// poster cover is asked to compose comes back as library.ErrNoImageIDKey
// before a thumbnailer is touched: an error is proof the poster was asked for.
//
// withCache gives it a cache directory, an empty one closed when the test
// ends, which is what lets cover reach the key at all; without one it is the
// covers of a scan that cannot compose, under which cover keeps every poster.
func handBuiltCovers(t *testing.T, posters map[posterKey]walkedPoster, withCache bool) *covers {
	t.Helper()

	c := &covers{posters: posters, rp: &rootPass{
		scanner: &Scanner{logger: storagetest.DiscardLogger()},
		lib:     library.Library{ID: unregisteredLibraryID, Name: "Serien", Type: library.TypeSeries},
	}}
	if withCache {
		cache, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatalf("opening the cache directory: %v", err)
		}
		t.Cleanup(func() { _ = cache.Close() })
		c.cache = cache
		c.settled = make(map[posterKey]settledCover)
	}
	return c
}

// showCover renders a cover for a failure message: its value quoted, or nil.
func showCover(cover *string) string {
	if cover == nil {
		return "nil"
	}
	return fmt.Sprintf("%q", *cover)
}

// TestPosterCoversResolve covers scenario 4. See the file header.
func TestPosterCoversResolve(t *testing.T) {
	t.Parallel()

	// storedCover is the cover a season row held before this scan.
	storedCover := library.PrefixImage + "_storedcoverstoredcoverstor"

	tests := []struct {
		// name is the subtest's title.
		name string
		// nilCovers hands resolve a nil *covers, a scan that cannot say which
		// posters exist.
		nilCovers bool
		// noCache builds the covers without a cache directory, a scan that
		// knows its posters but cannot compose them. Every other non-nil
		// covers has one, so that a poster resolve asks for reaches the
		// refused image-id key.
		noCache bool
		// posters is the covers' poster set when nilCovers is false.
		posters map[posterKey]walkedPoster
		// folder is the season's own folder, empty for a season with none, of
		// the series "Dark".
		folder string
		// number is the season's number.
		number int
		// stored is the season row's ImageID before this scan.
		stored *string
		// cancelled runs resolve under a context already cancelled.
		cancelled bool
		// want is the ImageID resolve must return.
		want *string
		// wantErr is the error resolve must return, matched with errors.Is.
		wantErr error
	}{
		{
			name:      "a nil covers keeps the stored cover",
			nilCovers: true,
			folder:    "Staffel 01",
			number:    1,
			stored:    &storedCover,
			want:      &storedCover,
		},
		{
			name:      "a nil covers keeps a season with no cover without one",
			nilCovers: true,
			folder:    "Staffel 01",
			number:    1,
		},
		{
			name:   "an empty covers clears the stored cover",
			folder: "Staffel 01",
			number: 1,
			stored: &storedCover,
		},
		{
			// Statted, so under the refused key any composition would be an
			// error: a nil error is resolve never having asked.
			name:    "a poster for another season of the series is not asked for",
			posters: map[posterKey]walkedPoster{{series: "Dark", number: 9}: statted("Dark/season09-poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
		},
		{
			name: "a poster for the same season of another series is not asked for",
			posters: map[posterKey]walkedPoster{
				{series: "Babylon Berlin", folder: "Staffel 01"}: statted("Babylon Berlin/Staffel 01/poster.jpg"),
				{series: "Babylon Berlin", number: 1}:            statted("Babylon Berlin/season01-poster.jpg"),
			},
			folder: "Staffel 01",
			number: 1,
			stored: &storedCover,
		},
		{
			name:    "a season folder poster the walk could not stat keeps the stored cover",
			posters: map[posterKey]walkedPoster{{series: "Dark", folder: "Staffel 01"}: unstatted("Dark/Staffel 01/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			// A fall back to the numbered poster would compose it, and under
			// the refused key that is an error.
			name: "an unstatted season folder poster does not fall back to the numbered one",
			posters: map[posterKey]walkedPoster{
				{series: "Dark", folder: "Staffel 01"}: unstatted("Dark/Staffel 01/poster.jpg"),
				{series: "Dark", number: 1}:            statted("Dark/season01-poster.jpg"),
			},
			folder: "Staffel 01",
			number: 1,
			stored: &storedCover,
			want:   &storedCover,
		},
		{
			name:    "a season with a folder but no folder poster is reached through its number",
			posters: map[posterKey]walkedPoster{{series: "Dark", number: 1}: unstatted("Dark/season01-poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			name:    "a season with no folder is not reached by a folder's poster",
			posters: map[posterKey]walkedPoster{{series: "Dark", folder: "Staffel 02"}: unstatted("Dark/Staffel 02/poster.jpg")},
			number:  2,
			stored:  &storedCover,
		},
		{
			name:    "a season with no poster of its own is reached through the series' poster",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			name:    "a season with no folder is reached through the series' poster too",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/folder.jpg")},
			number:  2,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			// Number 0 with whole false is the specials' numbered key; the
			// series' poster is a key of its own, and season 0 falls back to it
			// like any other season.
			name:    "the specials with no poster of their own are reached through the series' poster",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/cover.jpg")},
			folder:  "Staffel 00",
			number:  0,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			// Statted under the refused key: the error is resolve having asked
			// for the series' poster, the one composition it could reach.
			name:    "a statted series poster is asked for by a season with none of its own",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			// A fall back to the series' poster would compose it, and under the
			// refused key that is an error.
			name: "an unstatted season folder poster decides before the series' poster is asked",
			posters: map[posterKey]walkedPoster{
				{series: "Dark", folder: "Staffel 01"}: unstatted("Dark/Staffel 01/folder.jpg"),
				{series: "Dark", whole: true}:          statted("Dark/poster.jpg"),
			},
			folder: "Staffel 01",
			number: 1,
			stored: &storedCover,
			want:   &storedCover,
		},
		{
			name: "an unstatted numbered poster decides before the series' poster is asked",
			posters: map[posterKey]walkedPoster{
				{series: "Dark", number: 1}:   unstatted("Dark/season01-poster.jpg"),
				{series: "Dark", whole: true}: statted("Dark/poster.jpg"),
			},
			folder: "Staffel 01",
			number: 1,
			stored: &storedCover,
			want:   &storedCover,
		},
		{
			name: "the specials' unstatted numbered poster decides before the series' poster is asked",
			posters: map[posterKey]walkedPoster{
				{series: "Dark", number: 0}:   unstatted("Dark/season-specials-poster.jpg"),
				{series: "Dark", whole: true}: statted("Dark/poster.jpg"),
			},
			folder: "Staffel 00",
			number: 0,
			stored: &storedCover,
			want:   &storedCover,
		},
		{
			name:    "another series' poster is not asked for",
			posters: map[posterKey]walkedPoster{{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
		},
		{
			name:      "a cancelled scan keeps the stored cover",
			posters:   map[posterKey]walkedPoster{{series: "Dark", folder: "Staffel 01"}: statted("Dark/Staffel 01/poster.jpg")},
			folder:    "Staffel 01",
			number:    1,
			stored:    &storedCover,
			cancelled: true,
			want:      &storedCover,
		},
		{
			name:    "a refused image-id key is passed through bare",
			posters: map[posterKey]walkedPoster{{series: "Dark", number: 2}: statted("Dark/season02-poster.jpg")},
			number:  2,
			stored:  &storedCover,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			// Statted under the refused key: a nil error is cover keeping the
			// poster without reaching the key, as it does with no cache.
			name:    "a covers that cannot compose keeps the stored cover of a season whose poster is there",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Dark", folder: "Staffel 01"}: statted("Dark/Staffel 01/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			name:    "a covers that cannot compose keeps the cover a season borrows from the series' poster",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
			want:    &storedCover,
		},
		{
			// The walk was whole, so a poster it did not see is gone: the
			// season loses its cover though nothing could be composed.
			name:    "a covers that cannot compose clears the cover of a season no poster reaches",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg")},
			folder:  "Staffel 01",
			number:  1,
			stored:  &storedCover,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *string resolve returns, and its error.
			t.Parallel()

			var c *covers
			if !tc.nilCovers {
				c = handBuiltCovers(t, tc.posters, !tc.noCache)
			}
			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			got, _, err := c.resolve(ctx, "Dark", tc.folder, tc.number, tc.stored, nil)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Errorf("resolve() error = %v, want %v", err, tc.wantErr)
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("resolve() = %s, want %s", showCover(got), showCover(tc.want))
			}
		})
	}
}

// TestPosterCoversSeries covers scenario 8. See the file header.
func TestPosterCoversSeries(t *testing.T) {
	t.Parallel()

	// storedImage is the image the series row held before this scan: a cover
	// an earlier scan composed from its poster.
	storedImage := library.PrefixImage + "_storedseriescoverstoredse"
	// frame is the image seriesImage borrows from an episode this scan.
	frame := library.PrefixImage + "_episodeframeepisodeframeep"

	tests := []struct {
		// name is the subtest's title.
		name string
		// nilCovers hands series a nil *covers, a scan that cannot say which
		// posters exist.
		nilCovers bool
		// noCache builds the covers without a cache directory, as in
		// TestPosterCoversResolve.
		noCache bool
		// posters is the covers' poster set when nilCovers is false.
		posters map[posterKey]walkedPoster
		// frame is the episode frame handed in, nil when no episode has one.
		frame *string
		// stored is the series row's ImageID before this scan.
		stored *string
		// cancelled runs series under a context already cancelled.
		cancelled bool
		// want is the ImageID series must return. Not compared when wantErr
		// is set.
		want *string
		// wantErr is the error series must return, matched with errors.Is.
		wantErr error
	}{
		{
			name:      "a nil covers keeps the stored image",
			nilCovers: true,
			frame:     &frame,
			stored:    &storedImage,
			want:      &storedImage,
		},
		{
			name:      "a nil covers with nothing stored takes the frame",
			nilCovers: true,
			frame:     &frame,
			want:      &frame,
		},
		{
			name:      "a nil covers with nothing stored and no frame has no image",
			nilCovers: true,
		},
		{
			name:   "an empty covers takes the frame over a stored cover",
			frame:  &frame,
			stored: &storedImage,
			want:   &frame,
		},
		{
			name:   "an empty covers with no frame has no image, not the stored cover",
			stored: &storedImage,
		},
		{
			// Statted, so under the refused key any composition would be an
			// error: a nil error is series never having asked.
			name:    "another series' poster is not asked for",
			posters: map[posterKey]walkedPoster{{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg")},
			frame:   &frame,
			stored:  &storedImage,
			want:    &frame,
		},
		{
			name: "a poster of one of the series' seasons is not the series'",
			posters: map[posterKey]walkedPoster{
				{series: "Dark", folder: "Staffel 01"}: statted("Dark/Staffel 01/poster.jpg"),
				{series: "Dark", number: 2}:            statted("Dark/season02-poster.jpg"),
				{series: "Dark", number: 0}:            statted("Dark/season-specials-poster.jpg"),
			},
			frame:  &frame,
			stored: &storedImage,
			want:   &frame,
		},
		{
			name:    "a series poster the walk could not stat keeps the stored image",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/poster.jpg")},
			frame:   &frame,
			stored:  &storedImage,
			want:    &storedImage,
		},
		{
			// A series has no fall back at read time: nothing kept would blank
			// its card, so a kept poster with nothing stored takes the frame.
			name:    "a series poster the walk could not stat gives a series with nothing stored the frame",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/folder.jpg")},
			frame:   &frame,
			want:    &frame,
		},
		{
			name:      "a cancelled scan keeps the stored image",
			posters:   map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			frame:     &frame,
			stored:    &storedImage,
			cancelled: true,
			want:      &storedImage,
		},
		{
			name:      "a cancelled scan gives a series with nothing stored the frame",
			posters:   map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			frame:     &frame,
			cancelled: true,
			want:      &frame,
		},
		{
			name:    "a refused image-id key is passed through bare",
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/cover.jpg")},
			frame:   &frame,
			stored:  &storedImage,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			// Statted under the refused key: a nil error is cover keeping the
			// poster without reaching the key, as it does with no cache.
			name:    "a covers that cannot compose keeps the stored image while the series' poster is there",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			frame:   &frame,
			stored:  &storedImage,
			want:    &storedImage,
		},
		{
			name:    "a covers that cannot compose gives a postered series with nothing stored the frame",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: statted("Dark/poster.jpg")},
			frame:   &frame,
			want:    &frame,
		},
		{
			// The stored image may be the frame of an episode that has left;
			// the walk was whole, so the series takes the frame seriesImage
			// picked this scan rather than keep naming it.
			name:    "a covers that cannot compose gives a series with no poster the frame over a stored image",
			noCache: true,
			posters: map[posterKey]walkedPoster{{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg")},
			frame:   &frame,
			stored:  &storedImage,
			want:    &frame,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *string series returns, and its error.
			t.Parallel()

			var c *covers
			if !tc.nilCovers {
				c = handBuiltCovers(t, tc.posters, !tc.noCache)
			}
			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			got, _, err := c.series(ctx, "Dark", nil, nil, tc.frame, tc.stored, nil)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Errorf("series() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("series() = %s, want %s", showCover(got), showCover(tc.want))
			}
		})
	}
}

// TestPosterOpenCovers covers scenario 5. See the file header.
func TestPosterOpenCovers(t *testing.T) {
	t.Parallel()

	// posters is a series root's posters in reverse path order, sets of files
	// each claiming one key, so a choice by the walk's order rather than by
	// name and path would keep another file of each set. Where the names
	// differ, path order would pick cover before folder before poster, the
	// opposite of the rank: poster, then folder, then cover, and path order
	// only between files of one name.
	posters := []walkedPoster{
		statted("Dark/season1-poster.jpg"),
		statted("Dark/season01-poster.jpg"),
		statted("Dark/poster.png"),
		statted("Dark/folder.jpg"),
		statted("Dark/cover.jpeg"),
		statted("Dark/Staffel 03/folder.png"),
		statted("Dark/Staffel 03/cover.jpg"),
		statted("Dark/Staffel 02/poster.png"),
		statted("Dark/Staffel 02/folder.jpg"),
		statted("Dark/Staffel 02/cover.jpeg"),
		statted("Dark/Staffel 01/poster.png"),
		statted("Dark/Staffel 01/poster.jpg"),
		statted("Dark/Staffel 01/poster.jpeg"),
		statted("Babylon Berlin/folder.jpg"),
		statted("Babylon Berlin/folder.jpeg"),
		statted("Babylon Berlin/cover.jpg"),
	}
	// ranked is the one file per key openCovers keeps of posters, whether or
	// not the scan can compose them.
	ranked := map[posterKey]string{
		// The same name in three extensions: path order.
		{series: "Dark", folder: "Staffel 01"}: "Dark/Staffel 01/poster.jpeg",
		// poster.png beats folder.jpg and cover.jpeg, which sort first.
		{series: "Dark", folder: "Staffel 02"}: "Dark/Staffel 02/poster.png",
		// folder.png beats cover.jpg, which sorts first.
		{series: "Dark", folder: "Staffel 03"}: "Dark/Staffel 03/folder.png",
		{series: "Dark", number: 1}:            "Dark/season01-poster.jpg",
		// The series' own: poster.png beats folder.jpg and cover.jpeg.
		{series: "Dark", whole: true}: "Dark/poster.png",
		// folder before cover, then folder.jpeg before folder.jpg by path.
		{series: "Babylon Berlin", whole: true}: "Babylon Berlin/folder.jpeg",
	}

	tests := []struct {
		// name is the subtest's title.
		name string
		// walked is the walk the pass is handed.
		walked walkResult
		// noThumbnailer builds the Scanner without one, a deployment with no
		// ffmpeg.
		noThumbnailer bool
		// cacheIsFile puts a regular file where the cache directory goes.
		cacheIsFile bool
		// wantNil is whether openCovers must return nil.
		wantNil bool
		// wantPosters is each key's relPath in the result's posters, when
		// wantNil is false.
		wantPosters map[posterKey]string
		// wantCache is whether the result, when wantNil is false, holds a
		// cache directory: only a scan that can compose has one.
		wantCache bool
	}{
		{
			name:    "a truncated walk",
			walked:  walkResult{truncated: true, posters: posters},
			wantNil: true,
		},
		{
			name:    "a truncated walk that saw no poster",
			walked:  walkResult{truncated: true},
			wantNil: true,
		},
		{
			name:    "a walk that spent its pruned-byte budget",
			walked:  walkResult{prunedIncomplete: true, posters: posters},
			wantNil: true,
		},
		{
			name:    "a walk that spent its pruned-byte budget and saw no poster",
			walked:  walkResult{prunedIncomplete: true},
			wantNil: true,
		},
		{
			name:          "a whole walk with no poster, even with no ffmpeg",
			walked:        walkResult{},
			noThumbnailer: true,
			wantPosters:   map[posterKey]string{},
		},
		{
			// The posters are known, so a row no poster reaches is still
			// judged; with no cache, cover keeps the rest.
			name:          "posters with no ffmpeg",
			walked:        walkResult{posters: posters},
			noThumbnailer: true,
			wantPosters:   ranked,
		},
		{
			name:        "posters with a regular file where the cache directory goes",
			walked:      walkResult{posters: posters},
			cacheIsFile: true,
			wantPosters: ranked,
		},
		{
			name:        "posters with a usable cache",
			walked:      walkResult{posters: posters},
			wantPosters: ranked,
			wantCache:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the result is nil, each key's relPath
			// in covers.posters, whether covers.cache is set, and whether the
			// fake ffmpeg was forked.
			t.Parallel()

			thumbnailer, witness := idleThumbnailer(t)
			cacheDir := filepath.Join(t.TempDir(), "thumbnails")
			if tc.cacheIsFile {
				if err := os.WriteFile(cacheDir, []byte("not a directory\n"), 0o640); err != nil {
					t.Fatalf("staging the file where the cache directory goes: %v", err)
				}
			}
			s := &Scanner{
				thumbnailer:  thumbnailer,
				thumbnailDir: cacheDir,
				logger:       storagetest.DiscardLogger(),
				imageIDKey:   testImageIDKey,
			}
			if tc.noThumbnailer {
				s.thumbnailer = nil
			}
			rp := &rootPass{
				scanner: s,
				lib: library.Library{ID: unregisteredLibraryID, Name: "Serien", Type: library.TypeSeries,
					Path: t.TempDir()},
				walked: tc.walked,
			}

			c := rp.openCovers(t.Context())
			t.Cleanup(c.close)

			if tc.wantNil {
				if c != nil {
					t.Errorf("openCovers() = covers of %d posters, want nil — a scan that cannot "+
						"say which posters exist keeps every stored cover", len(c.posters))
				}
			} else {
				if c == nil {
					t.Fatalf("openCovers() = nil, want covers of %d posters — nil would keep a "+
						"cover whose poster is gone, and a series the frame of an episode that has left",
						len(tc.wantPosters))
				}
				if (c.cache != nil) != tc.wantCache {
					t.Errorf("covers.cache set = %v, want %v — only a scan that can compose holds the "+
						"cache directory, and without it cover keeps every poster",
						c.cache != nil, tc.wantCache)
				}
				got := make(map[posterKey]string, len(c.posters))
				for key, poster := range c.posters {
					got[key] = poster.relPath
				}
				if !maps.Equal(got, tc.wantPosters) {
					t.Errorf("covers.posters = %v, want %v — one file per key, the first in path order",
						got, tc.wantPosters)
				}
			}
			if _, err := os.Stat(witness); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("openCovers forked ffmpeg (stat of the witness = %v), want nothing composed "+
					"until a season asks", err)
			}
		})
	}
}

// posterSummaryMessage is the msg of the one INFO record close logs for a root
// whose walk saw posters: what the pass made of them.
const posterSummaryMessage = "resolved posters"

// unexaminedPosterMessage is the msg of the WARN record logged for a poster the
// walk saw but could not stat, so has no fingerprint to name a cover by.
const unexaminedPosterMessage = "a poster could not be examined by the walk"

// noCacheMessage is the msg of the WARN record logged once a root when its
// posters are known but no thumbnail cache is there to compose them into.
const noCacheMessage = "posters were not composed because no thumbnail cache is available"

// recordingCovers is handBuiltCovers with a logger, at DEBUG, whose records the
// test reads back from the returned buffer. The calls are synchronous, so a
// plain buffer is safe to read between them.
func recordingCovers(t *testing.T, posters map[posterKey]walkedPoster, withCache bool) (*covers, *bytes.Buffer) {
	t.Helper()

	c := handBuiltCovers(t, posters, withCache)
	var logged bytes.Buffer
	c.rp.scanner.logger = slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return c, &logged
}

// posterLogRecords decodes every record logged into buf and returns those
// whose msg is msg, at any level, in the order they were written. Pass the
// empty msg to have every record back.
func posterLogRecords(t *testing.T, buf *bytes.Buffer, msg string) []logRecord {
	t.Helper()

	var found []logRecord
	for line := range strings.Lines(buf.String()) {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log line %q: %v", line, err)
		}
		if msg == "" || fields["msg"] == msg {
			found = append(found, logRecord{raw: line, fields: fields})
		}
	}
	return found
}

// checkSummaryCounts fails the test unless record is an INFO record naming
// wantLibrary whose integer attributes hold each value in want. An attribute
// want does not name is not looked at.
func checkSummaryCounts(t *testing.T, record logRecord, wantLibrary string, want map[string]int) {
	t.Helper()

	if record.fields["level"] != slog.LevelInfo.String() {
		t.Errorf("the %q record is at level %v, want INFO: %s", posterSummaryMessage, record.fields["level"], record.raw)
	}
	if record.fields["library"] != wantLibrary {
		t.Errorf("the %q record names library %v, want %q: %s", posterSummaryMessage,
			record.fields["library"], wantLibrary, record.raw)
	}
	// In order, so a failure reads the same every run.
	for _, key := range slices.Sorted(maps.Keys(want)) {
		// encoding/json decodes every JSON number into a float64.
		got, ok := record.fields[key].(float64)
		if !ok || got != float64(want[key]) {
			t.Errorf("the %q record has %s=%v, want %d: %s", posterSummaryMessage, key,
				record.fields[key], want[key], record.raw)
		}
	}
}

// TestPosterCoversLog covers scenarios 9 to 11. See the file header.
func TestPosterCoversLog(t *testing.T) {
	t.Parallel()

	// frame is the image seriesImage borrows from an episode this scan.
	frame := library.PrefixImage + "_episodeframeepisodeframeep"

	t.Run("a poster the walk could not stat is warned about and counted as kept", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// posters is the covers' poster set.
			posters map[posterKey]walkedPoster
			// ask is the one question put to the covers.
			ask func(ctx context.Context, c *covers) error
			// wantFile is the relative path the warning must name.
			wantFile string
		}{
			{
				name:    "asked for by its series",
				posters: map[posterKey]walkedPoster{{series: "Dark", whole: true}: unstatted("Dark/poster.jpg")},
				ask: func(ctx context.Context, c *covers) error {
					_, _, err := c.series(ctx, "Dark", nil, nil, &frame, nil, nil)
					return err
				},
				wantFile: "Dark/poster.jpg",
			},
			{
				name: "asked for by its season",
				posters: map[posterKey]walkedPoster{
					{series: "Dark", folder: "Staffel 01"}: unstatted("Dark/Staffel 01/poster.jpg"),
				},
				ask: func(ctx context.Context, c *covers) error {
					_, _, err := c.resolve(ctx, "Dark", "Staffel 01", 1, nil, nil)
					return err
				},
				wantFile: "Dark/Staffel 01/poster.jpg",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the WARN records whose msg is
				// unexaminedPosterMessage before close, by count, library and
				// file; and the summary after close, by count, level, library,
				// composed, cached, refused and kept.
				t.Parallel()

				c, logged := recordingCovers(t, tc.posters, true)
				if err := tc.ask(t.Context(), c); err != nil {
					t.Fatalf("asking for the unstatted poster = %v, want nil — cover keeps it before the "+
						"image-id key is reached", err)
				}

				warned := posterLogRecords(t, logged, unexaminedPosterMessage)
				if len(warned) != 1 {
					t.Errorf("asking for a poster the walk could not stat logged %d %q records, want 1 — "+
						"the season or series keeps what it had with no other trace of why:\n%s",
						len(warned), unexaminedPosterMessage, logged.String())
				}
				for _, record := range warned {
					if record.fields["level"] != slog.LevelWarn.String() {
						t.Errorf("the %q record is at level %v, want WARN: %s", unexaminedPosterMessage,
							record.fields["level"], record.raw)
					}
					if record.fields["library"] != "Serien" || record.fields["file"] != tc.wantFile {
						t.Errorf("the %q record names library %v and file %v, want %q and %q: %s",
							unexaminedPosterMessage, record.fields["library"], record.fields["file"],
							"Serien", tc.wantFile, record.raw)
					}
				}

				c.close()

				summaries := posterLogRecords(t, logged, posterSummaryMessage)
				if len(summaries) != 1 {
					t.Fatalf("close logged %d %q records, want 1:\n%s", len(summaries), posterSummaryMessage,
						logged.String())
				}
				checkSummaryCounts(t, summaries[0], "Serien",
					map[string]int{"composed": 0, "cached": 0, "refused": 0, "kept": 1})
			})
		}
	})

	t.Run("a covers that cannot compose warns once for the root and counts each poster as kept", func(t *testing.T) {
		// Attributes checked: the WARN records whose msg is noCacheMessage
		// before close, by count, level and library; and the summary after
		// close, by count, level, library, composed, cached, refused and kept.
		t.Parallel()

		c, logged := recordingCovers(t, map[posterKey]walkedPoster{
			{series: "Dark", whole: true}:           statted("Dark/poster.jpg"),
			{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg"),
		}, false)
		for _, series := range []string{"Dark", "Babylon Berlin"} {
			if _, _, err := c.series(t.Context(), series, nil, nil, &frame, nil, nil); err != nil {
				t.Fatalf("series(%q) = %v, want nil — with no cache cover keeps the poster before the "+
					"image-id key is reached", series, err)
			}
		}

		warned := posterLogRecords(t, logged, noCacheMessage)
		if len(warned) != 1 {
			t.Errorf("asking for two posters a scan cannot compose logged %d %q records, want 1 — one "+
				"line for the root, not one per poster:\n%s", len(warned), noCacheMessage, logged.String())
		}
		for _, record := range warned {
			if record.fields["level"] != slog.LevelWarn.String() || record.fields["library"] != "Serien" {
				t.Errorf("the %q record is at level %v naming library %v, want WARN and %q: %s",
					noCacheMessage, record.fields["level"], record.fields["library"], "Serien", record.raw)
			}
		}

		c.close()

		summaries := posterLogRecords(t, logged, posterSummaryMessage)
		if len(summaries) != 1 {
			t.Fatalf("close logged %d %q records, want 1:\n%s", len(summaries), posterSummaryMessage,
				logged.String())
		}
		checkSummaryCounts(t, summaries[0], "Serien",
			map[string]int{"composed": 0, "cached": 0, "refused": 0, "kept": 2})
	})

	t.Run("a series with no poster of its own logs nothing at INFO or WARN", func(t *testing.T) {
		// Attributes checked: the number of records at INFO or WARN before
		// close; a DEBUG record is allowed.
		t.Parallel()

		// Statted, so a composition under the refused key would be an error.
		c, logged := recordingCovers(t, map[posterKey]walkedPoster{
			{series: "Babylon Berlin", whole: true}: statted("Babylon Berlin/poster.jpg"),
		}, true)
		if _, _, err := c.series(t.Context(), "Dark", nil, nil, &frame, nil, nil); err != nil {
			t.Fatalf("series(%q) = %v, want nil — another series' poster is not asked for", "Dark", err)
		}

		for _, record := range posterLogRecords(t, logged, "") {
			if level := record.fields["level"]; level == slog.LevelInfo.String() || level == slog.LevelWarn.String() {
				t.Errorf("asking for a series with no poster of its own logged %s, want nothing at INFO "+
					"or WARN — a series with no poster is the ordinary case", record.raw)
			}
		}
	})
}

// TestPosterImagesPortraitFor covers scenario 12. See the file header.
func TestPosterImagesPortraitFor(t *testing.T) {
	t.Parallel()

	// stored is the portrait a row held before this scan.
	stored := library.PrefixImage + "_storedportraitstoredportra"
	// made is the portrait this scan composed or found in the cache.
	made := library.PrefixImage + "_madeportraitmadeportraitma"

	tests := []struct {
		// name is the subtest's title.
		name string
		// images are the poster's pictures as cover returned them.
		images posterImages
		// stored is the row's PosterID before this scan.
		stored *string
		// want is the PosterID portraitFor must return.
		want *string
	}{
		{
			name:   "a portrait made replaces the stored one",
			images: posterImages{cover: "cover", portrait: made},
			stored: &stored,
			want:   &made,
		},
		{
			name:   "a portrait made fills a row with none",
			images: posterImages{cover: "cover", portrait: made},
			want:   &made,
		},
		{
			// Not a combination cover builds, since kept is only set beside
			// an empty portrait; the portrait made still decides.
			name:   "a portrait made wins over a kept flag",
			images: posterImages{cover: "cover", portrait: made, portraitKept: true},
			stored: &stored,
			want:   &made,
		},
		{
			name:   "a portrait not judged keeps the stored one",
			images: posterImages{cover: "cover", portraitKept: true},
			stored: &stored,
			want:   &stored,
		},
		{
			name:   "a portrait not judged keeps a row with none without one",
			images: posterImages{cover: "cover", portraitKept: true},
		},
		{
			name:   "a portrait refused clears the stored one",
			images: posterImages{cover: "cover"},
			stored: &stored,
		},
		{
			name:   "a portrait refused leaves a row with none without one",
			images: posterImages{cover: "cover"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *string portraitFor returns.
			t.Parallel()

			got := tc.images.portraitFor(tc.stored)

			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("portraitFor(%s) = %s, want %s", showCover(tc.stored), showCover(got), showCover(tc.want))
			}
			if got != nil && tc.stored != nil && tc.images.portrait != "" && got == tc.stored {
				t.Errorf("portraitFor(%s) returned the stored pointer, want one to the portrait made",
					showCover(tc.stored))
			}
		})
	}
}

// unmatchedPosterMessage is the msg of the INFO record reportUnmatched logs
// for each poster it names.
const unmatchedPosterMessage = "a poster matched no indexed title"

// morePostersMessage is the msg of the one INFO record reportUnmatched logs
// for the posters it did not name, counting them.
const morePostersMessage = "more posters matched no indexed title"

// numberedPosters returns count statted numbered posters of the series Dark,
// for seasons first, first+1 and so on, keyed as postersByKey keys them, and
// their relative paths in path order. first and the last number must have the
// same number of digits, so that path order is numeric order.
func numberedPosters(first, count int) (map[posterKey]walkedPoster, []string) {
	posters := make(map[posterKey]walkedPoster, count)
	relPaths := make([]string, 0, count)
	for number := first; number < first+count; number++ {
		relPath := fmt.Sprintf("Dark/season%d-poster.jpg", number)
		posters[posterKey{series: "Dark", number: number}] = statted(relPath)
		relPaths = append(relPaths, relPath)
	}
	return posters, relPaths
}

// TestPosterReportUnmatched covers scenario 13. See the file header.
func TestPosterReportUnmatched(t *testing.T) {
	t.Parallel()

	atLimit, atLimitPaths := numberedPosters(10, maxUnmatchedPosterLines)
	overLimit, overLimitPaths := numberedPosters(10, maxUnmatchedPosterLines+1)
	mixed, mixedPaths := numberedPosters(10, 4)

	tests := []struct {
		// name is the subtest's title.
		name string
		// nilCovers runs reportUnmatched on a nil *covers.
		nilCovers bool
		// posters is the covers' poster set.
		posters map[posterKey]walkedPoster
		// claimed are the keys claimed before the report, as resolve and
		// series claim them.
		claimed []posterKey
		// cancelled runs the report under a context already cancelled.
		cancelled bool
		// wantFiles are the file attributes of the unmatchedPosterMessage
		// records, in the order logged.
		wantFiles []string
		// wantMore is the more attribute of the one morePostersMessage record,
		// and 0 where there must be no such record.
		wantMore int
	}{
		{
			name:      "a nil covers says nothing",
			nilCovers: true,
		},
		{
			name:      "a cancelled scan says nothing",
			posters:   atLimit,
			cancelled: true,
		},
		{
			name:    "every poster claimed says nothing",
			posters: mixed,
			claimed: slices.Collect(maps.Keys(mixed)),
		},
		{
			name:      "exactly maxUnmatchedPosterLines unclaimed are all named, with no count",
			posters:   atLimit,
			wantFiles: atLimitPaths,
		},
		{
			name:      "one more than maxUnmatchedPosterLines names the first in path order and counts one",
			posters:   overLimit,
			wantFiles: overLimitPaths[:maxUnmatchedPosterLines],
			wantMore:  1,
		},
		{
			// Seasons 11 and 13 claimed, as by a season 11 and a season 13
			// that looked under their numbered keys.
			name:      "only the unclaimed among claimed posters are named",
			posters:   mixed,
			claimed:   []posterKey{{series: "Dark", number: 11}, {series: "Dark", number: 13}},
			wantFiles: []string{mixedPaths[0], mixedPaths[2]},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the unmatchedPosterMessage records' file
			// attributes in order, and the morePostersMessage records' count
			// and more attribute.
			t.Parallel()

			var c *covers
			logged := &bytes.Buffer{}
			if !tc.nilCovers {
				c, logged = recordingCovers(t, tc.posters, false)
				if tc.claimed != nil {
					c.claim(tc.claimed)
				}
			}
			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			c.reportUnmatched(ctx)

			var gotFiles []string
			for _, record := range posterLogRecords(t, logged, unmatchedPosterMessage) {
				file, _ := record.fields["file"].(string)
				gotFiles = append(gotFiles, file)
			}
			if !slices.Equal(gotFiles, tc.wantFiles) {
				t.Errorf("reportUnmatched named %q, want %q", gotFiles, tc.wantFiles)
			}
			more := posterLogRecords(t, logged, morePostersMessage)
			switch {
			case tc.wantMore == 0 && len(more) != 0:
				t.Errorf("reportUnmatched logged %d %q records, want none — nothing was left unnamed:\n%s",
					len(more), morePostersMessage, logged.String())
			case tc.wantMore != 0 && len(more) != 1:
				t.Errorf("reportUnmatched logged %d %q records, want 1:\n%s", len(more), morePostersMessage,
					logged.String())
			case tc.wantMore != 0:
				// encoding/json decodes every JSON number into a float64.
				if got, ok := more[0].fields["more"].(float64); !ok || got != float64(tc.wantMore) {
					t.Errorf("the %q record has more=%v, want %d: %s", morePostersMessage,
						more[0].fields["more"], tc.wantMore, more[0].raw)
				}
			}
		})
	}
}

// movieCovers is handBuiltCovers for a movie root, named Filme: the same
// refused image-id key, so any poster covers.movie asks cover to compose comes
// back as library.ErrNoImageIDKey, proof it was asked for.
func movieCovers(t *testing.T, posters map[posterKey]walkedPoster, withCache bool) *covers {
	t.Helper()

	c := handBuiltCovers(t, posters, withCache)
	c.rp.lib.Name = "Filme"
	c.rp.lib.Type = library.TypeMovie
	return c
}

// TestPosterCoversMovie covers scenario 16. See the file header.
//
// The rows under "settled" seed covers.settled with an outcome, as settle
// remembers one, so the answer for a poster already composed, refused or found
// this scan is read without a thumbnailer. They assume a film's poster settles
// as a season's does, one settledCover per key, with the portrait's identifier
// in posterImages.portrait and coverReady as its outcome: a film has no 16:9
// cover (ADR 0047), so posterImages.cover is left empty.
func TestPosterCoversMovie(t *testing.T) {
	t.Parallel()

	// stored is the portrait the film's row held before this scan.
	stored := library.PrefixImage + "_storedfilmportraitstoredfi"
	// made is a portrait this scan composed or found in the cache.
	made := library.PrefixImage + "_madefilmportraitmadefilmpo"
	// madeFolder is the folder poster's portrait, told apart from made.
	madeFolder := library.PrefixImage + "_madefolderportraitmadefold"

	// The film every row but two asks about, and the keys its posters sit
	// under: its stem's and its folder's.
	const film = "Film (2001)/Film (2001).mkv"
	stemKey := posterKey{movieFile: "Film (2001)/Film (2001)"}
	folderKey := posterKey{movieFolder: "Film (2001)"}
	const (
		stemPath   = "Film (2001)/Film (2001)-poster.jpg"
		folderPath = "Film (2001)/poster.jpg"
	)

	tests := []struct {
		// name is the subtest's title.
		name string
		// nilCovers hands movie a nil *covers, a scan that cannot say which
		// posters exist.
		nilCovers bool
		// noCache builds the covers without a cache directory, a scan that
		// knows its posters but cannot compose them.
		noCache bool
		// posters is the covers' poster set when nilCovers is false.
		posters map[posterKey]walkedPoster
		// settled seeds covers.settled, as settle would have left it.
		settled map[posterKey]settledCover
		// relPath is the film's video; empty means film.
		relPath string
		// alone is whether the film's folder holds no other film.
		alone bool
		// stored is the film row's PosterID before this scan.
		stored *string
		// cancelled runs movie under a context already cancelled.
		cancelled bool
		// want is the PosterID movie must return. Not compared when wantErr
		// is set.
		want *string
		// wantErr is the error movie must return, matched with errors.Is.
		wantErr error
	}{
		{
			name:      "a nil covers keeps the stored portrait",
			nilCovers: true,
			alone:     true,
			stored:    &stored,
			want:      &stored,
		},
		{
			name:      "a nil covers keeps a film with no portrait without one",
			nilCovers: true,
			alone:     true,
		},
		{
			name:   "an empty covers clears the stored portrait",
			alone:  true,
			stored: &stored,
		},
		{
			name:    "a stem poster the walk could not stat keeps the stored portrait",
			posters: map[posterKey]walkedPoster{stemKey: unstatted(stemPath)},
			stored:  &stored,
			want:    &stored,
		},
		{
			// A fall back to the folder poster would compose it, and under the
			// refused key that is an error.
			name: "an unstatted stem poster decides before the folder poster is asked",
			posters: map[posterKey]walkedPoster{
				stemKey:   unstatted(stemPath),
				folderKey: statted(folderPath),
			},
			alone:  true,
			stored: &stored,
			want:   &stored,
		},
		{
			name:    "a statted stem poster is asked for",
			posters: map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			stored:  &stored,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			name:    "a statted folder poster is asked for by a film alone in its folder",
			posters: map[posterKey]walkedPoster{folderKey: statted(folderPath)},
			alone:   true,
			stored:  &stored,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			name:    "a folder poster is not asked for by a film that shares its folder",
			posters: map[posterKey]walkedPoster{folderKey: statted(folderPath)},
			stored:  &stored,
		},
		{
			name:    "a folder poster the walk could not stat keeps the stored portrait",
			posters: map[posterKey]walkedPoster{folderKey: unstatted(folderPath)},
			alone:   true,
			stored:  &stored,
			want:    &stored,
		},
		{
			name: "another film's stem poster is not asked for",
			posters: map[posterKey]walkedPoster{
				{movieFile: "Film (2001)/Anderer Film"}: statted("Film (2001)/Anderer Film-poster.jpg"),
			},
			alone:  true,
			stored: &stored,
		},
		{
			name:    "a stem poster is matched by the stem as written, whatever the video's extension case",
			posters: map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			relPath: "Film (2001)/Film (2001).MKV",
			wantErr: library.ErrNoImageIDKey,
		},
		{
			name:    "a film at the root is reached by its stem poster",
			posters: map[posterKey]walkedPoster{{movieFile: "Solo"}: statted("Solo-poster.jpg")},
			relPath: "Solo.mp4",
			alone:   true,
			wantErr: library.ErrNoImageIDKey,
		},
		{
			// posterFor never makes these keys, since a poster at the root is no
			// film's; they are what a film at the root would look under if its
			// folder were taken as path.Dir's "." or as "". Statted, so asking
			// for either is an error.
			name: "a film at the root is not reached by a folder poster",
			posters: map[posterKey]walkedPoster{
				{movieFolder: "."}: statted("poster.jpg"),
				{movieFolder: ""}:  statted("folder.jpg"),
			},
			relPath: "Solo.mp4",
			alone:   true,
			stored:  &stored,
		},
		{
			name:      "a cancelled scan keeps the stored portrait",
			posters:   map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			stored:    &stored,
			cancelled: true,
			want:      &stored,
		},
		{
			// Statted under the refused key: a nil error is cover keeping the
			// poster without reaching the key, as it does with no cache.
			name:    "a covers that cannot compose keeps the stored portrait while the stem poster is there",
			noCache: true,
			posters: map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			stored:  &stored,
			want:    &stored,
		},
		{
			name:    "a covers that cannot compose keeps the stored portrait while the folder poster is there",
			noCache: true,
			posters: map[posterKey]walkedPoster{folderKey: statted(folderPath)},
			alone:   true,
			stored:  &stored,
			want:    &stored,
		},
		{
			name:    "a covers that cannot compose clears the portrait of a film no poster reaches",
			noCache: true,
			posters: map[posterKey]walkedPoster{
				{movieFile: "Film (2001)/Anderer Film"}: statted("Film (2001)/Anderer Film-poster.jpg"),
			},
			alone:  true,
			stored: &stored,
		},
		{
			name:    "settled: a ready stem poster gives its portrait",
			posters: map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			settled: map[posterKey]settledCover{stemKey: {ids: posterImages{portrait: made}, outcome: coverReady}},
			stored:  &stored,
			want:    &made,
		},
		{
			name:    "settled: a ready folder poster gives a film alone in its folder its portrait",
			posters: map[posterKey]walkedPoster{folderKey: statted(folderPath)},
			settled: map[posterKey]settledCover{folderKey: {ids: posterImages{portrait: madeFolder}, outcome: coverReady}},
			alone:   true,
			want:    &madeFolder,
		},
		{
			name:    "settled: a ready folder poster gives a film that shares its folder nothing",
			posters: map[posterKey]walkedPoster{folderKey: statted(folderPath)},
			settled: map[posterKey]settledCover{folderKey: {ids: posterImages{portrait: madeFolder}, outcome: coverReady}},
			stored:  &stored,
		},
		{
			name:    "settled: a refused stem poster clears the stored portrait",
			posters: map[posterKey]walkedPoster{stemKey: statted(stemPath)},
			settled: map[posterKey]settledCover{stemKey: {outcome: coverRefused}},
			alone:   true,
			stored:  &stored,
		},
		{
			// The nearest file decides, also when it is refused.
			name: "settled: a refused stem poster does not fall back to a ready folder poster",
			posters: map[posterKey]walkedPoster{
				stemKey:   statted(stemPath),
				folderKey: statted(folderPath),
			},
			settled: map[posterKey]settledCover{
				stemKey:   {outcome: coverRefused},
				folderKey: {ids: posterImages{portrait: madeFolder}, outcome: coverReady},
			},
			alone:  true,
			stored: &stored,
		},
		{
			name: "settled: a ready stem poster wins over a ready folder poster",
			posters: map[posterKey]walkedPoster{
				stemKey:   statted(stemPath),
				folderKey: statted(folderPath),
			},
			settled: map[posterKey]settledCover{
				stemKey:   {ids: posterImages{portrait: made}, outcome: coverReady},
				folderKey: {ids: posterImages{portrait: madeFolder}, outcome: coverReady},
			},
			alone: true,
			want:  &made,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *string movie returns, and its error.
			t.Parallel()

			var c *covers
			if !tc.nilCovers {
				c = movieCovers(t, tc.posters, !tc.noCache)
				maps.Copy(c.settled, tc.settled)
			}
			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			relPath := tc.relPath
			if relPath == "" {
				relPath = film
			}

			got, err := c.movie(ctx, library.MediaFile{RelativePath: relPath}, tc.alone, tc.stored)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Errorf("movie(%q, alone=%v) error = %v, want %v", relPath, tc.alone, err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("movie(%q, alone=%v) = %s, want %s", relPath, tc.alone, showCover(got), showCover(tc.want))
			}
		})
	}
}

// TestPosterCoversMovieClaims covers scenario 17. See the file header.
func TestPosterCoversMovieClaims(t *testing.T) {
	t.Parallel()

	// Unstatted, and no cache: every poster a film asks for is kept without
	// composing, so the only effect under test is what was claimed.
	c, logged := recordingCovers(t, map[posterKey]walkedPoster{
		{movieFile: "Film/Film"}:  unstatted("Film/Film-poster.jpg"),
		{movieFolder: "Film"}:     unstatted("Film/poster.jpg"),
		{movieFile: "Film/Other"}: unstatted("Film/Other-poster.jpg"),
		{movieFolder: "Pair"}:     unstatted("Pair/folder.jpg"),
		{movieFile: "Pair/A"}:     unstatted("Pair/A-poster.jpg"),
	}, false)
	c.rp.lib.Name = "Filme"
	c.rp.lib.Type = library.TypeMovie

	// Film is alone in its folder; Pair holds two films, A and B.
	for _, ask := range []struct {
		// relPath is the film's video.
		relPath string
		// alone is whether its folder holds no other film.
		alone bool
	}{
		{"Film/Film.mkv", true},
		{"Pair/A.mkv", false},
		{"Pair/B.mkv", false},
	} {
		if _, err := c.movie(t.Context(), library.MediaFile{RelativePath: ask.relPath}, ask.alone, nil); err != nil {
			t.Fatalf("movie(%q) = %v, want nil — with no cache cover keeps the poster before the image-id "+
				"key is reached", ask.relPath, err)
		}
	}

	c.reportUnmatched(t.Context())

	// Attributes checked: the unmatchedPosterMessage records' file attributes.
	var gotFiles []string
	for _, record := range posterLogRecords(t, logged, unmatchedPosterMessage) {
		file, _ := record.fields["file"].(string)
		gotFiles = append(gotFiles, file)
	}
	// Film/Film-poster.jpg and Film/poster.jpg were looked under by Film, the
	// second though the first took precedence; Pair/A-poster.jpg by A. No
	// film named Other exists, and Pair/folder.jpg is the poster of neither
	// of the two films sharing Pair.
	want := []string{"Film/Other-poster.jpg", "Pair/folder.jpg"}
	if !slices.Equal(gotFiles, want) {
		t.Errorf("reportUnmatched named %q, want %q — a film claims the keys it looks under, its stem's "+
			"always and its folder's when it is alone there", gotFiles, want)
	}
}

// TestPosterRefused covers scenario 6. See the file header.
func TestPosterRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// err is what media.ComposePoster returned.
		err error
		// want is whether posterRefused must read err as a fact about the file.
		want bool
	}{
		{name: "a poster larger than media.MaxPosterBytes", err: media.ErrPosterTooLarge, want: true},
		{name: "a *media.ExtractError, ffmpeg refusing the file", err: &media.ExtractError{ExitCode: 1}, want: true},
		{name: "media.ErrNoFrame, ffmpeg writing nothing", err: media.ErrNoFrame, want: true},
		{name: "media.ErrExtractTooLarge, a cover too large", err: media.ErrExtractTooLarge, want: true},
		{name: "media.ErrNotRegularFile", err: media.ErrNotRegularFile, want: true},
		{name: "fs.ErrPermission, a refused open", err: fs.ErrPermission, want: false},
		{name: "fs.ErrNotExist, a poster gone since the walk", err: fs.ErrNotExist, want: false},
		{name: "context.DeadlineExceeded, a timeout", err: context.DeadlineExceeded, want: false},
		{name: "context.Canceled, a cancelled scan", err: context.Canceled, want: false},
		{name: "media.ErrExtractInterrupted, ffmpeg killed", err: media.ErrExtractInterrupted, want: false},
		{name: "media.ErrExtractMemoryLimitFailed", err: media.ErrExtractMemoryLimitFailed, want: false},
		{name: "a plain error", err: errors.New("something else went wrong"), want: false},
	}

	for _, tc := range tests {
		for _, form := range []struct {
			// label names the form in the subtest's title.
			label string
			// err is tc.err in this form.
			err error
		}{
			{label: "bare", err: tc.err},
			{label: "wrapped with %w", err: fmt.Errorf("composing the poster: %w", tc.err)},
		} {
			t.Run(tc.name+", "+form.label, func(t *testing.T) {
				// Attributes checked: posterRefused's answer.
				t.Parallel()

				if got := posterRefused(form.err); got != tc.want {
					t.Errorf("posterRefused(%v) = %v, want %v", form.err, got, tc.want)
				}
			})
		}
	}
}

// episodesAt returns one parsed episode of season number at each of paths,
// numbered from 1 in the order given: the shape of a season whose episodes
// only their tags place, which is all seasonPosterFolders reads of them.
func episodesAt(number int, paths ...string) []naming.ParsedEpisode {
	episodes := make([]naming.ParsedEpisode, 0, len(paths))
	for i, relPath := range paths {
		episodes = append(episodes, naming.ParsedEpisode{
			Path:          relPath,
			SeasonNumber:  number,
			EpisodeNumber: i + 1,
		})
	}
	return episodes
}

// TestSeasonPosterFolders covers scenario 19. See the file header.
func TestSeasonPosterFolders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// parsed is the series as naming.ParseSeries would hand it over.
		parsed naming.ParsedSeries
		// want is the folder each season's folder poster is looked up under,
		// by season number.
		want map[int]string
	}{
		{
			name: "a season with a folder keeps it",
			parsed: naming.ParsedSeries{FolderName: "Dark", Seasons: []naming.ParsedSeason{
				{Number: 1, FolderName: "Staffel 01", Episodes: episodesAt(1, "Dark/Staffel 01/01 - Geheimnisse.mp4")},
			}},
			want: map[int]string{1: "Staffel 01"},
		},
		{
			name: "a folderless season whose episodes all sit in one folder that is no season folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1,
					"Community/1 Season/01 - Pilot.mp4",
					"Community/1 Season/02 - Spanish 101.mp4",
				)},
			}},
			want: map[int]string{1: "1 Season"},
		},
		{
			name: "the same with the number padded",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Community/01 Season/01 - Pilot.mp4")},
			}},
			want: map[int]string{1: "01 Season"},
		},
		{
			name: "a folderless season beside a season with a folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, FolderName: "Season 01", Episodes: episodesAt(1, "Community/Season 01/01 - Pilot.mp4")},
				{Number: 2, Episodes: episodesAt(2, "Community/2 Season/01 - Anthropology.mp4")},
			}},
			want: map[int]string{1: "Season 01", 2: "2 Season"},
		},
		{
			name: "a folderless season whose episodes sit in two folders",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1,
					"Community/A/01 - Pilot.mp4",
					"Community/B/02 - Spanish 101.mp4",
				)},
			}},
			want: map[int]string{1: ""},
		},
		{
			name: "a folder shared by two folderless seasons is neither's",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Community/Mixed/01 - Pilot.mp4")},
				{Number: 2, Episodes: episodesAt(2, "Community/Mixed/02 - Anthropology.mp4")},
			}},
			want: map[int]string{1: "", 2: ""},
		},
		{
			// A bare-form folder under the opt-in (ADR 0020), so that the
			// folder reads as no word-form season folder and only its being
			// season 4's keeps it from season 2.
			name: "a folder that is another season's FolderName",
			parsed: naming.ParsedSeries{FolderName: "Monk", Seasons: []naming.ParsedSeason{
				{Number: 2, Episodes: episodesAt(2, "Monk/04 - The Final Case/02 - Mr. Monk.mp4")},
				{Number: 4, FolderName: "04 - The Final Case", Episodes: episodesAt(4,
					"Monk/04 - The Final Case/01 - Mr. Monk and the End.mp4",
				)},
			}},
			want: map[int]string{2: "", 4: "04 - The Final Case"},
		},
		{
			// Season 4's one episode lost its slot in the folder to a tagged
			// file elsewhere, so only season 7 has an episode directly in it:
			// the claim alone keeps the folder from season 7.
			name: "a folder another season claimed but holds no episode of",
			parsed: naming.ParsedSeries{FolderName: "Dark", Seasons: []naming.ParsedSeason{
				{Number: 4, FolderName: "04 - The Final Case", Episodes: episodesAt(4,
					"Dark/Other/01 - The End.mp4",
				)},
				{Number: 7, Episodes: episodesAt(7, "Dark/04 - The Final Case/01 - The Start.mp4")},
			}},
			want: map[int]string{4: "04 - The Final Case", 7: ""},
		},
		{
			name: "a folderless season with no episode",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1},
			}},
			want: map[int]string{1: ""},
		},
		{
			name: "a folderless specials season in a folder that is no season folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 0, Episodes: episodesAt(0, "Community/0 Season/01 - Christmas.mp4")},
			}},
			want: map[int]string{0: "0 Season"},
		},
		{
			name: "an episode behind a doubled slash",
			parsed: naming.ParsedSeries{FolderName: "Dark", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Dark//x/file.mp4")},
			}},
			want: map[int]string{1: ""},
		},
		{
			name: "an episode path that ends in a slash",
			parsed: naming.ParsedSeries{FolderName: "Dark", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Dark/1 Season/")},
			}},
			want: map[int]string{1: ""},
		},
		{
			// Scenario 17 of poster_test.go through a scan: the episode's tags
			// overrode the folder's season, and the folder is still a season
			// folder, so it lends season 2 no poster.
			name: "a word-form season folder whose season the tags overrode",
			parsed: naming.ParsedSeries{FolderName: "Dark", Seasons: []naming.ParsedSeason{
				{Number: 2, Episodes: episodesAt(2, "Dark/Season 01/05 - Pilot.mp4")},
			}},
			want: map[int]string{2: ""},
		},
		{
			name: "an episode loose in the series folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Community/01 - Pilot.mp4")},
			}},
			want: map[int]string{1: ""},
		},
		{
			name: "an episode two folders below the series folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Community/1 Season/Disc 1/01 - Pilot.mp4")},
			}},
			want: map[int]string{1: ""},
		},
		{
			name: "an episode outside the series folder",
			parsed: naming.ParsedSeries{FolderName: "Community", Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Greendale/1 Season/01 - Pilot.mp4")},
			}},
			want: map[int]string{1: ""},
		},
		{
			// The paths of a show-keyed series are rooted anywhere (ParseShow),
			// here below a folder named as the show: a rule reading the key's
			// show as a series folder would reach 1 Season.
			name: "a series keyed by its show",
			parsed: naming.ParsedSeries{FolderName: naming.ShowKey("Community"), Seasons: []naming.ParsedSeason{
				{Number: 1, Episodes: episodesAt(1, "Community/1 Season/01 - Pilot.mp4")},
			}},
			want: map[int]string{1: ""},
		},
		{
			name:   "a series with no season",
			parsed: naming.ParsedSeries{FolderName: "Community"},
			want:   map[int]string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the map seasonPosterFolders returns, entry by
			// entry, one per season.
			t.Parallel()

			got := seasonPosterFolders(tc.parsed)
			if !maps.Equal(got, tc.want) || len(got) != len(tc.parsed.Seasons) {
				t.Errorf("seasonPosterFolders(%q) = %#v, want %#v — a season with no folder of its own is "+
					"looked up under the one folder all its episodes sit in, where that folder is no "+
					"season folder and no other season's, and under none otherwise",
					tc.parsed.FolderName, got, tc.want)
			}
		})
	}
}
