// Tests for Options.BareSeasonFolders, the per-library opt-in that lets a scan
// read "04 - The Final Case" as season 4 (#613).
//
// The grammar and the per-series rule are internal/naming's subject and are
// tested there; what this file pins is the plumbing — that the opt-in reaches
// naming.ParseSeries for the library it names and for no other.
//
// Scenarios:
//  1. two series roots holding the same bare layout, only one of them opted in
//     — checks: the opted-in root's seasons by Number, FolderName and Title and
//     its empty report, and the other root's lack of any season and its report
//     rows by path and reason
package scanner_test

import (
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// TestBareSeasonFoldersOptIn checks that the opt-in is applied per library.
// See scenario 1 in the file header.
func TestBareSeasonFoldersOptIn(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	optedIn := writeTree(t,
		"Tatort/01 - Anfang/01 - Eins.mp4",
		"Tatort/02 - Ende/01 - Zwei.mp4",
	)
	other := writeTree(t,
		"Tatort/01 - Anfang/01 - Eins.mp4",
	)
	roots := seedRoots(t, db,
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: optedIn},
		library.Library{Name: "Andere", Type: library.TypeSeries, Path: other},
	)
	s, _ := recordingScannerFrom(t, scanner.Options{
		DB:                db,
		Prober:            fake.prober(t),
		Extensions:        indexedExtensions,
		BareSeasonFolders: map[string]struct{}{"Serien": {}},
	})

	status := runScan(t, s, scanner.Request{})
	if status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}

	// Attributes checked: Season.Number, Season.FolderName and Season.Title
	// under the opted-in root, and that it reported nothing.
	type season struct {
		number int
		folder string
		title  string
	}
	var got []season
	for _, s := range seasonsOf(t, db, seriesNamed(t, db, roots[0].ID, "Tatort").ID) {
		got = append(got, season{s.Number, s.FolderName, show(s.Title)})
	}
	want := []season{{1, "01 - Anfang", "Anfang"}, {2, "02 - Ende", "Ende"}}
	if !slices.Equal(got, want) {
		t.Errorf("the opted-in root's seasons are %+v, want %+v", got, want)
	}
	if rows := unmatchedFor(t, db, roots[0].ID); len(rows) != 0 {
		t.Errorf("the opted-in root reports %q, want nothing", unmatchedPairs(rows))
	}

	// Attributes checked: that the other root indexed no series, and its
	// report rows by path and reason.
	if all := seriesUnder(t, db, roots[1].ID); len(all) != 0 {
		t.Errorf("the root without the opt-in indexed %+v, want nothing — the shape is opt-in "+
			"per library", all)
	}
	wantReport := []string{"Tatort/01 - Anfang/01 - Eins.mp4: " + naming.ReasonNoSeasonFolder}
	if got := unmatchedPairs(unmatchedFor(t, db, roots[1].ID)); !slices.Equal(got, wantReport) {
		t.Errorf("the root without the opt-in reports %q, want %q", got, wantReport)
	}
}
