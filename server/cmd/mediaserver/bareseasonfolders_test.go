// Tests for bareSeasonFolders, the conversion that turns each library's
// configured bare-season-folder opt-in into the set internal/scanner reads
// (#613).
//
// `package main` for the reason numberingoverrides_test.go gives: a main
// package cannot be imported, so an external test package could not reach the
// function. As with that conversion, a wrong key here fails nowhere — the
// scanner simply finds no library opted in — so the key is what is pinned.
//
// Scenarios:
//  1. only the libraries that set the flag are in the set, keyed by library
//     name — checks: the set's length and membership of each library's name
//  2. a configuration with no libraries yields an empty, non-nil set — checks:
//     the set's length and that it is not nil
package main

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestBareSeasonFolders checks the conversion from configuration to the
// scanner's set. See the file header for the scenario list.
func TestBareSeasonFolders(t *testing.T) {
	t.Parallel()

	t.Run("only the libraries that set the flag are in the set", func(t *testing.T) {
		// Attributes checked: the set's length, and membership of each
		// library's name.
		t.Parallel()

		cfg := config.Config{Libraries: []config.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
			{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien", BareSeasonFolders: true},
			{Name: "Kinderserien", Type: library.TypeSeries, Path: "/media/kinderserien"},
		}}

		got := bareSeasonFolders(cfg)

		if len(got) != 1 {
			t.Errorf("bareSeasonFolders() = %v, want exactly Serien", got)
		}
		if _, ok := got["Serien"]; !ok {
			t.Errorf("bareSeasonFolders() = %v, want Serien in it — the scanner looks the opt-in "+
				"up by library name", got)
		}
		if _, ok := got["Kinderserien"]; ok {
			t.Errorf("bareSeasonFolders() = %v, want Kinderserien left out — it never opted in", got)
		}
	})

	t.Run("a configuration with no libraries yields an empty set", func(t *testing.T) {
		// Attributes checked: the set's length and that it is not nil.
		t.Parallel()

		got := bareSeasonFolders(config.Config{})

		if got == nil || len(got) != 0 {
			t.Errorf("bareSeasonFolders() = %#v, want an empty, non-nil set", got)
		}
	})
}
