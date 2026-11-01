// Tests for routeOf, which decides from a file's embedded media kind what it
// becomes in a root of a given type (#601).
//
// Package scanner, not scanner_test: routeOf is unexported, and mediakind_test.go
// covers what a scan makes of its answers. This file covers the table one cell
// at a time.
//
// Scenarios:
//  1. one case per rule of routeOf's table — an untagged file in either root, a
//     Movie in a series root, a complete TV Show in a movie root, loose in a
//     series root and inside a series folder, a TV Show lacking every tag or
//     carrying a show that renders as nothing, another kind, show tags with no
//     stik, and an unrecognised stik — checks: the route, whether the file is
//     keyed by its show, and which TV tags it lacks
package scanner

import (
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestRouteOf covers scenario 1. See the file header.
func TestRouteOf(t *testing.T) {
	t.Parallel()

	stik := func(v int) *int { return &v }
	text := func(v string) *string { return &v }
	tv := func(relPath string) library.MediaFile {
		return library.MediaFile{RelativePath: relPath, TagMediaKind: stik(10), TagShow: text("Dark"),
			TagSeason: stik(1), TagEpisode: stik(2)}
	}

	tests := []struct {
		name        string
		file        library.MediaFile
		rootType    library.Type
		wantRoute   titleRoute
		wantKeyed   bool
		wantMissing []string
	}{
		{name: "untagged in a movie root", file: library.MediaFile{RelativePath: "a.mp4"},
			rootType: library.TypeMovie, wantRoute: routeMovie},
		{name: "untagged in a series root", file: library.MediaFile{RelativePath: "S/Season 1/a.mp4"},
			rootType: library.TypeSeries, wantRoute: routeEpisode},
		{name: "movie in a series root", file: library.MediaFile{RelativePath: "S/a.mp4", TagMediaKind: stik(9)},
			rootType: library.TypeSeries, wantRoute: routeMovie},
		{name: "tv show in a movie root", file: tv("deep/a.mp4"),
			rootType: library.TypeMovie, wantRoute: routeEpisode, wantKeyed: true},
		{name: "tv show loose in a series root", file: tv("a.mp4"),
			rootType: library.TypeSeries, wantRoute: routeEpisode, wantKeyed: true},
		{name: "tv show in a series folder", file: tv("Dark/a.mp4"),
			rootType: library.TypeSeries, wantRoute: routeEpisode},
		{name: "tv show missing every tag in a movie root",
			file:     library.MediaFile{RelativePath: "a.mp4", TagMediaKind: stik(10)},
			rootType: library.TypeMovie, wantRoute: routeMovie, wantMissing: []string{"tvsh", "tvsn", "tves"}},
		{name: "tv show whose show renders as nothing",
			file:     library.MediaFile{RelativePath: "a.mp4", TagMediaKind: stik(10), TagShow: text("ㅤ"), TagSeason: stik(1), TagEpisode: stik(1)},
			rootType: library.TypeSeries, wantRoute: routeEpisode, wantMissing: []string{"tvsh"}},
		{name: "other kind", file: library.MediaFile{RelativePath: "a.mp4", TagMediaKind: stik(6)},
			rootType: library.TypeMovie, wantRoute: routeSkip},
		{name: "show tags without stik stay with the root", file: library.MediaFile{RelativePath: "a.mp4",
			TagShow: text("Dark"), TagSeason: stik(1), TagEpisode: stik(1)},
			rootType: library.TypeMovie, wantRoute: routeMovie},
		{name: "unrecognised kind", file: library.MediaFile{RelativePath: "a.mp4", TagMediaKind: stik(0)},
			rootType: library.TypeSeries, wantRoute: routeEpisode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			route, show, missing := routeOf(tt.file, tt.rootType)
			keyed := show != nil
			if keyed && *show != "Dark" {
				t.Errorf("routeOf show = %q, want Dark", *show)
			}
			if route != tt.wantRoute || keyed != tt.wantKeyed || !slices.Equal(missing, tt.wantMissing) {
				t.Errorf("routeOf = (%v, %t, %v), want (%v, %t, %v)", route, keyed, missing,
					tt.wantRoute, tt.wantKeyed, tt.wantMissing)
			}
		})
	}
}
