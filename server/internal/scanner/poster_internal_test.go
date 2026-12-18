// Tests for posterFor, the rule that decides by its path alone whether a file
// the walk meets is a season's poster, and for the three pieces of the cover
// pass a scan cannot be driven into cheaply from outside: covers.resolve's
// answer where no composition happens, openCovers' refusals to judge, and
// posterRefused's classification of a composition's error (ADR 0043, #75).
//
// Package scanner, not scanner_test: posterFor, posterKey, covers, openCovers
// and posterRefused are unexported. posterFor and posterRefused are pure
// functions, so a table states them more plainly than a scan could; openCovers
// and resolve are handed a rootPass built by hand, as
// thumbnailcache_internal_test.go hands thumbnailAll one. poster_test.go covers
// what a scan does with the files these rules accept.
//
// Scenarios:
//  1. a poster inside a season folder is recognised — checks: the ok result,
//     and posterKey.series, posterKey.folder and posterKey.number (0) for
//     poster.jpg, .jpeg and .png, any case of name and extension, a German
//     season folder and a non-ASCII series name
//  2. a numbered poster beside the season folders is recognised — checks: the
//     ok result, and posterKey.series, posterKey.folder ("") and
//     posterKey.number for season01, season1, season00, season0, four digits,
//     season-specials (season 0), and any case of name and extension
//  3. everything else is not a season's poster — checks: the ok result is
//     false, and the zero posterKey, for any poster shape in a movie library;
//     a series' own poster.jpg; a poster at the root or three folders deep; a
//     numbered poster inside a season folder or at the root; another image
//     extension; another artwork name; season-poster with no number; five
//     digits; a separator between season and its digits; non-ASCII digits; a
//     name with something before or after the expected one; and the empty path
//  4. resolve answers without composing wherever it can — checks: the
//     *string it returns and its error, for a nil covers (the stored value,
//     a cover or nil), an empty covers (nil), a poster for another season or
//     another series (nil), a season folder poster the walk could not stat
//     (the stored value, and no fall back to a numbered poster beside it), a
//     season reached through its number alone (the stored value), a season
//     with no folder beside a folder's poster (nil), a cancelled context (the
//     stored value), and a refused image-id key (nil and
//     library.ErrNoImageIDKey, passed through bare)
//  5. openCovers refuses to judge where a scan cannot, and otherwise gathers
//     the posters without composing any — checks: whether it returns nil;
//     for a non-nil result, each posterKey's relPath in covers.posters, the
//     first in path order where two files claim one key; and that the fake
//     ffmpeg was never forked — for a truncated walk and one that spent its
//     pruned-byte budget, with and without posters, a root with no poster and
//     no thumbnailer, posters with no thumbnailer, a cache path that is a
//     regular file, and posters with a usable cache
//  6. posterRefused tells a fact about the poster from a fact about the
//     moment — checks: its answer, bare and wrapped with %w, for
//     media.ErrPosterTooLarge, a *media.ExtractError, media.ErrNoFrame,
//     media.ErrExtractTooLarge and media.ErrNotRegularFile (true), and
//     fs.ErrPermission, fs.ErrNotExist, context.DeadlineExceeded,
//     context.Canceled, media.ErrExtractInterrupted,
//     media.ErrExtractMemoryLimitFailed and a plain error (false)
//
// Out of scope:
//   - Whether the folder a poster sits in is a season folder naming
//     understands. posterFor is handed a path, not the parsed series; which
//     season a key lands on is the poster pass's question, and poster_test.go
//     asks it through a scan.
//   - A dot-named poster: the walk drops a hidden file before it would ever ask
//     (walkRoot's isHidden), and poster_test.go pins that it stays dropped.
//   - resolve's arms that compose — a cache hit, a composition, a refusal and
//     a failed cache write — and cover's own body: each needs a real
//     thumbnailer and cache, which poster_test.go's scans provide.
//   - openCovers when MkdirAll succeeds but tightenThumbnailDir refuses the
//     directory: that refusal is thumbnailcache_internal_test.go's scenarios 1
//     and 8, and the nil it leads to here is the same nil scenario 5's regular
//     file reaches through MkdirAll.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// TestPosterFor covers scenarios 1 to 3. See the file header.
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

		// Scenario 3: not a season's poster.
		{
			name:    "poster.jpg inside a folder of a movie library",
			relPath: "Dark/Staffel 01/poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "season01-poster.jpg in a folder of a movie library",
			relPath: "Dark/season01-poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "a film's own poster.jpg in a movie library",
			relPath: "Casablanca (1942)/poster.jpg",
			kind:    library.TypeMovie,
		},
		{
			name:    "the series' own poster.jpg directly in its folder",
			relPath: "Dark/poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "poster.jpg at the library root",
			relPath: "poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "poster.jpg three folders deep",
			relPath: "Dark/Staffel 01/Extras/poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "season01-poster.jpg inside a season folder",
			relPath: "Dark/Staffel 01/season01-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "season01-poster.jpg at the library root",
			relPath: "season01-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "season-specials-poster.png at the library root",
			relPath: "season-specials-poster.png",
			kind:    library.TypeSeries,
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
		{
			name:    "season-poster.jpg with no number",
			relPath: "Dark/season-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "five digits are one too many",
			relPath: "Dark/season12345-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "five digits are one too many even when they are padding",
			relPath: "Dark/season00001-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a hyphen between season and its digits",
			relPath: "Dark/season-01-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "a space between season and its digits",
			relPath: "Dark/season 01-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "no hyphen before poster",
			relPath: "Dark/season01poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "Arabic-Indic digits, which are not ASCII digits",
			relPath: "Dark/season١-poster.jpg",
			kind:    library.TypeSeries,
		},
		{
			name:    "the German word for season is not part of this spelling",
			relPath: "Dark/staffel01-poster.jpg",
			kind:    library.TypeSeries,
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
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the ok result, and posterKey.series,
			// posterKey.folder and posterKey.number.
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
		// nilCovers hands resolve a nil *covers, a scan that cannot judge.
		nilCovers bool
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
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *string resolve returns, and its error.
			t.Parallel()

			// A Scanner with no image-id key: any poster resolve tried to
			// compose would come back as library.ErrNoImageIDKey before a cache
			// or a thumbnailer were touched, so neither is needed.
			var c *covers
			if !tc.nilCovers {
				c = &covers{posters: tc.posters, rp: &rootPass{
					scanner: &Scanner{logger: storagetest.DiscardLogger()},
					lib:     library.Library{ID: unregisteredLibraryID, Name: "Serien", Type: library.TypeSeries},
				}}
			}
			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			got, err := c.resolve(ctx, "Dark", tc.folder, tc.number, tc.stored)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Errorf("resolve() error = %v, want %v", err, tc.wantErr)
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("resolve() = %s, want %s", showCover(got), showCover(tc.want))
			}
		})
	}
}

// TestPosterOpenCovers covers scenario 5. See the file header.
func TestPosterOpenCovers(t *testing.T) {
	t.Parallel()

	// posters is a series root's posters in reverse path order, two pairs of
	// files each claiming one key, so a choice by the walk's order rather than
	// by path would keep the other file of each pair.
	posters := []walkedPoster{
		statted("Dark/season1-poster.jpg"),
		statted("Dark/season01-poster.jpg"),
		statted("Dark/Staffel 01/poster.png"),
		statted("Dark/Staffel 01/poster.jpg"),
		statted("Dark/Staffel 01/poster.jpeg"),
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
			name:          "posters with no ffmpeg",
			walked:        walkResult{posters: posters},
			noThumbnailer: true,
			wantNil:       true,
		},
		{
			name:        "posters with a regular file where the cache directory goes",
			walked:      walkResult{posters: posters},
			cacheIsFile: true,
			wantNil:     true,
		},
		{
			name:   "posters with a usable cache",
			walked: walkResult{posters: posters},
			wantPosters: map[posterKey]string{
				{series: "Dark", folder: "Staffel 01"}: "Dark/Staffel 01/poster.jpeg",
				{series: "Dark", number: 1}:            "Dark/season01-poster.jpg",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the result is nil, each key's relPath
			// in covers.posters, and whether the fake ffmpeg was forked.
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
						"judge keeps every stored cover", len(c.posters))
				}
			} else {
				if c == nil {
					t.Fatalf("openCovers() = nil, want covers of %d posters — nil would keep a "+
						"cover whose poster is gone", len(tc.wantPosters))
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
