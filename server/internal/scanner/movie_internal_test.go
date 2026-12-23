// Tests for the count reconcileMovies makes of the films each folder holds,
// the count that decides whether a film may take its folder's poster, folder
// or cover (ADR 0047, #114).
//
// Package scanner, not scanner_test: reconcileMovies and the rootPass it reads
// are unexported, and the split between present, current and routes that this
// count must read is one a scan only reaches through a refused probe or a
// file's embedded kind tag. Each scenario hands reconcileMovies a rootPass
// built by hand, as indexfailure_internal_test.go does; poster_test.go's
// scenarios 61 to 63 pin the same rule through real scans.
//
// The one film, Collection/Alpha.mp4, is staged as already stored and agreeing
// with what the pass would write, so the pass writes nothing unless its
// PosterID changes, and the index behind it is closed, so a write it did make
// would fail rather than pass unnoticed. The folder's poster.jpg is statted in
// a covers whose Scanner has no image-id key (movieCovers), so asking for it
// comes back as library.ErrNoImageIDKey: that error is the proof the film was
// let take its folder's poster, and a nil error the proof it was not.
//
// Scenarios:
//  1. a video the walk saw in the film's folder that this scan built no title
//     from — present, not in current — counts as a second film, so the folder
//     poster is not asked for (#114) — checks: the error reconcileMovies
//     returns is nil
//  2. the film alone in its folder takes the folder poster — checks: the error
//     is library.ErrNoImageIDKey
//  3. a sibling routed as an episode by its kind tag is no film of the folder —
//     checks: the error is library.ErrNoImageIDKey
//  4. a sibling skipped by its kind tag is no film of the folder — checks: the
//     error is library.ErrNoImageIDKey
//  5. a known video the walk could not stat — present, not in current, with a
//     stored row — counts by what that row routes it as: a film shares the
//     folder, one its kind tag skips does not — checks: the error is nil, and
//     library.ErrNoImageIDKey
//  6. a video present in another folder, or in a folder below the film's, is
//     not in the film's folder — checks: the error is library.ErrNoImageIDKey
//
// Out of scope:
//   - Which present paths a scan produces from which probe outcomes: that a
//     refusal with no explanation keeps a file present and one with an
//     explanation does not is pinned through scans in poster_test.go's
//     scenarios 61 and 63, and that a retained path is present and not current
//     in indexfailure_internal_test.go's scenario 3.
//   - A film at the root: covers.movie never asks for a folder poster there,
//     whatever the count, as poster_internal_test.go's scenario 16 pins.
package scanner

import (
	"errors"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestReconcileMoviesCountsTheFilmsOfAFolder covers scenarios 1 to 6,
// the last two in two rows each. See the file header.
func TestReconcileMoviesCountsTheFilmsOfAFolder(t *testing.T) {
	t.Parallel()

	// alpha is the one film every scenario routes, and folderPoster the
	// poster.jpg in its folder.
	const (
		alpha        = "Collection/Alpha.mp4"
		folderPoster = "Collection/poster.jpg"
	)
	alphaFile := library.MediaFile{ID: "mf_alpha", LibraryID: unregisteredLibraryID, RelativePath: alpha}

	// sibling returns the row of another video, for the scenarios that put
	// one in current.
	sibling := func(relPath string) library.MediaFile {
		return library.MediaFile{ID: "mf_sibling", LibraryID: unregisteredLibraryID, RelativePath: relPath}
	}

	// skippedKind is a stik this server indexes no title for: 6, a music video.
	skippedKind := 6

	tests := []struct {
		// name is the subtest's title.
		name string
		// present is every path the scan counts as still on the mount,
		// alpha included.
		present []string
		// current is every row the scan builds a title from but alpha's,
		// which is always there.
		current []library.MediaFile
		// episodes and skipped are the files routeFiles sent elsewhere than
		// the films; alpha is always the one film.
		episodes, skipped []library.MediaFile
		// stored is the rows the index held before the scan for files that
		// are not in current: a known file the walk could not stat.
		stored []library.MediaFile
		// wantAsked is whether alpha must ask for the folder poster, which is
		// whether it is the folder's one film.
		wantAsked bool
	}{
		{
			// The #114 reproduction: Beta.mp4 was walked (or retained) and
			// stays present, but a refused probe left it with no row, so it
			// is in no route this scan.
			name:      "a present video with no title this scan shares the folder",
			present:   []string{alpha, "Collection/Beta.mp4"},
			wantAsked: false,
		},
		{
			name:      "the film alone in its folder takes the folder poster",
			present:   []string{alpha},
			wantAsked: true,
		},
		{
			name:      "a sibling routed as an episode is no film of the folder",
			present:   []string{alpha, "Collection/Beta.mp4"},
			current:   []library.MediaFile{sibling("Collection/Beta.mp4")},
			episodes:  []library.MediaFile{sibling("Collection/Beta.mp4")},
			wantAsked: true,
		},
		{
			name:      "a sibling skipped by its kind tag is no film of the folder",
			present:   []string{alpha, "Collection/Beta.mp4"},
			current:   []library.MediaFile{sibling("Collection/Beta.mp4")},
			skipped:   []library.MediaFile{sibling("Collection/Beta.mp4")},
			wantAsked: true,
		},
		{
			// Retained: on the mount, unreadable this scan, so not in
			// current, but its row says it is a film.
			name:      "a known film the walk could not stat still shares the folder",
			present:   []string{alpha, "Collection/Beta.mp4"},
			stored:    []library.MediaFile{sibling("Collection/Beta.mp4")},
			wantAsked: false,
		},
		{
			name:    "a known video its kind tag skips, which the walk could not stat, is no film of the folder",
			present: []string{alpha, "Collection/Beta.mp4"},
			stored: []library.MediaFile{{
				ID: "mf_sibling", LibraryID: unregisteredLibraryID,
				RelativePath: "Collection/Beta.mp4", TagMediaKind: &skippedKind,
			}},
			wantAsked: true,
		},
		{
			name:      "a present video in another folder is not in the film's",
			present:   []string{alpha, "Other/Beta.mp4"},
			wantAsked: true,
		},
		{
			name:      "a present video in a folder below the film's is not in the film's",
			present:   []string{alpha, "Collection/Extras/Beta.mp4"},
			wantAsked: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error reconcileMovies returns.
			t.Parallel()

			present := make(presentPaths, len(tc.present))
			for _, relPath := range tc.present {
				present[relPath] = struct{}{}
			}
			current := map[string]library.MediaFile{alpha: alphaFile}
			for _, file := range tc.current {
				current[file.RelativePath] = file
			}
			byPath := make(map[string]library.MediaFile, len(tc.stored))
			for _, file := range tc.stored {
				byPath[file.RelativePath] = file
			}
			routes := routedFiles{
				movies:   map[string]library.MediaFile{alpha: alphaFile},
				episodes: map[string]library.MediaFile{},
				skipped:  map[string]library.MediaFile{},
			}
			for _, file := range tc.episodes {
				routes.episodes[file.RelativePath] = file
			}
			for _, file := range tc.skipped {
				routes.skipped[file.RelativePath] = file
			}

			// Alpha's stored row says what the pass would write while no poster
			// is found for it, so a pass that does not ask for the folder's
			// writes nothing.
			parsed, unmatched := naming.ParseMovie(alpha)
			if unmatched != nil {
				t.Fatalf("naming.ParseMovie(%q) = %+v, want a title: the staging needs alpha to be a film", alpha, unmatched)
			}
			stored := library.Movie{
				ID:          "mv_alpha",
				LibraryID:   unregisteredLibraryID,
				MediaFileID: alphaFile.ID,
				Title:       parsed.Title,
				Year:        parsed.Year,
			}

			_, err := (&rootPass{
				scanner: deadScanner(t),
				lib:     library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie},
				present: present,
				current: current,
				routes:  routes,
				index:   rootIndex{movies: map[string]library.Movie{alphaFile.ID: stored}, byPath: byPath},
				covers: movieCovers(t, map[posterKey]walkedPoster{
					{movieFolder: "Collection"}: statted(folderPoster),
				}, true),
			}).reconcileMovies(t.Context())

			switch asked := errors.Is(err, library.ErrNoImageIDKey); {
			case tc.wantAsked && !asked:
				t.Errorf("reconcileMovies() = %v, want library.ErrNoImageIDKey — %s is its folder's one film, so "+
					"it must ask for %s", err, alpha, folderPoster)
			case !tc.wantAsked && err != nil:
				t.Errorf("reconcileMovies() = %v, want nil — %s shares its folder with another video present "+
					"this scan, so %s is not known to be its poster and must not be asked for", err, alpha, folderPoster)
			}
		})
	}
}
