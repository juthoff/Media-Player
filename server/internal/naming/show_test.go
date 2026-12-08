// Tests for ShowKey, IsShowKey, ShowOf, ParseShow and ClaimShows: the series a TV-Show-tagged file
// joins when no series folder holds it (#601), keyed by the show it embeds and
// placed entirely by its tags.
//
// Scenarios:
//  1. a show key can never be a series folder's name — checks: ValidFolderName
//     and IsShowKey of ShowKey for an ordinary show, one with a slash in it and
//     one with surrounding whitespace, IsShowKey of a plain folder name, and
//     that a show with a slash keys apart from the show its first half names
//  2. ParseShow groups files by their tagged season and leaves every path as it
//     was handed in — checks: FolderName, Title, Year, each season's Number,
//     FolderName, Title and NumberingMode, and each episode's Path,
//     SeasonNumber, EpisodeNumber, AbsoluteNumber and Title, for files flat in
//     the root and nested below folders, a season folder's name among them,
//     handed in out of order
//  3. two files claiming one slot under different names — checks: the episode
//     the first path keeps and the later one's ReasonDuplicateEpisode row
//  4. two files claiming one slot under names that render alike — checks: that
//     neither is placed, both rows' ReasonConfusableEpisode and the slot in
//     WithheldEpisodes
//  5. a path that is not relative — checks: one pathless ReasonPathNotRelative
//     row and nothing placed
//  6. ShowOf gives back the show a key was built from — checks: the show and
//     the bool for a show key, one built from "AC/DC", and a folder name
//  7. ClaimShows withholds shows whose names render alike — checks: the
//     withheld keys, and each row's Path (the file's own), Reason and
//     Collision, beside a show that renders like nothing else
//
// Out of scope:
//   - Which files reach ParseShow at all, which internal/scanner decides from
//     each file's media kind.
package naming_test

import (
	"reflect"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestShowKeyIsNoFolderName covers scenario 1. See the file header.
func TestShowKeyIsNoFolderName(t *testing.T) {
	t.Parallel()

	for _, show := range []string{"Dark", "AC/DC", " Padded "} {
		t.Run(show, func(t *testing.T) {
			t.Parallel()

			key := naming.ShowKey(show)
			if naming.ValidFolderName(key) {
				t.Errorf("ValidFolderName(ShowKey(%q)) = true, want false", show)
			}
			if !naming.IsShowKey(key) {
				t.Errorf("IsShowKey(ShowKey(%q)) = false, want true", show)
			}
		})
	}

	if naming.IsShowKey("Dark") {
		t.Error(`IsShowKey("Dark") = true, want false`)
	}
	if naming.ShowKey("AC/DC") == naming.ShowKey("AC") {
		t.Error("ShowKey folds a show with a slash into its first half")
	}
}

// TestParseShowGroupsByTaggedSeason covers scenario 2. See the file header.
func TestParseShowGroupsByTaggedSeason(t *testing.T) {
	t.Parallel()

	key := naming.ShowKey("Dark")
	embedded := map[string]naming.Embedded{
		"Dark S2E1.mp4":          tags(2, 1),
		"Extras/Season 01/x.mp4": tags(1, 2),
		"Dark S1E1.mp4":          tags(1, 1),
		"deep/down/Ende.mp4":     {Season: new(2), Episode: new(2), Title: new("Das Ende")},
	}
	paths := []string{"Dark S2E1.mp4", "deep/down/Ende.mp4", "Extras/Season 01/x.mp4", "Dark S1E1.mp4"}

	parsed, unmatched := naming.ParseShow(key, "Dark", paths, embedded)

	if len(unmatched) != 0 {
		t.Fatalf("unmatched = %+v, want none", unmatched)
	}
	want := naming.ParsedSeries{
		FolderName: key,
		Title:      "Dark",
		Seasons: []naming.ParsedSeason{
			{Number: 1, NumberingMode: library.NumberingSeasonRelative, Episodes: []naming.ParsedEpisode{
				{Path: "Dark S1E1.mp4", SeasonNumber: 1, EpisodeNumber: 1, Title: "Dark S1E1"},
				{Path: "Extras/Season 01/x.mp4", SeasonNumber: 1, EpisodeNumber: 2, Title: "x"},
			}},
			{Number: 2, NumberingMode: library.NumberingSeasonRelative, Episodes: []naming.ParsedEpisode{
				{Path: "Dark S2E1.mp4", SeasonNumber: 2, EpisodeNumber: 1, Title: "Dark S2E1"},
				{Path: "deep/down/Ende.mp4", SeasonNumber: 2, EpisodeNumber: 2, Title: "Das Ende"},
			}},
		},
	}
	if !reflect.DeepEqual(parsed, want) {
		t.Errorf("ParseShow =\n%+v\nwant\n%+v", parsed, want)
	}
}

// TestParseShowSlotCollisions covers scenarios 3 and 4. See the file header.
func TestParseShowSlotCollisions(t *testing.T) {
	t.Parallel()

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()

		embedded := map[string]naming.Embedded{"a.mp4": tags(1, 1), "b.mp4": tags(1, 1)}
		parsed, unmatched := naming.ParseShow(naming.ShowKey("S"), "S", []string{"b.mp4", "a.mp4"}, embedded)

		if len(parsed.Seasons) != 1 || len(parsed.Seasons[0].Episodes) != 1 || parsed.Seasons[0].Episodes[0].Path != "a.mp4" {
			t.Errorf("seasons = %+v, want a.mp4 alone in season 1", parsed.Seasons)
		}
		want := []naming.Unmatched{{Path: "b.mp4", Reason: naming.ReasonDuplicateEpisode}}
		if !reflect.DeepEqual(unmatched, want) {
			t.Errorf("unmatched = %+v, want %+v", unmatched, want)
		}
	})

	t.Run("lookalike", func(t *testing.T) {
		t.Parallel()

		composed, decomposed := "Lügen.mp4", "Lügen.mp4"
		embedded := map[string]naming.Embedded{composed: tags(1, 2), decomposed: tags(1, 2)}
		parsed, unmatched := naming.ParseShow(naming.ShowKey("S"), "S", []string{composed, decomposed}, embedded)

		if len(parsed.Seasons) != 0 {
			t.Errorf("seasons = %+v, want none", parsed.Seasons)
		}
		if len(unmatched) != 2 {
			t.Fatalf("unmatched = %+v, want both claimants", unmatched)
		}
		for _, row := range unmatched {
			if row.Reason != naming.ReasonConfusableEpisode {
				t.Errorf("%q reason = %q, want %q", row.Path, row.Reason, naming.ReasonConfusableEpisode)
			}
		}
		wantSlots := []naming.EpisodeSlot{{Season: 1, Episode: 2, Written: 2}}
		if !reflect.DeepEqual(parsed.WithheldEpisodes, wantSlots) {
			t.Errorf("WithheldEpisodes = %+v, want %+v", parsed.WithheldEpisodes, wantSlots)
		}
	})
}

// TestParseShowRefusesNonRelativePath covers scenario 5. See the file header.
func TestParseShowRefusesNonRelativePath(t *testing.T) {
	t.Parallel()

	embedded := map[string]naming.Embedded{"/mnt/x.mp4": tags(1, 1)}
	parsed, unmatched := naming.ParseShow(naming.ShowKey("S"), "S", []string{"/mnt/x.mp4"}, embedded)

	if len(parsed.Seasons) != 0 {
		t.Errorf("seasons = %+v, want none", parsed.Seasons)
	}
	want := []naming.Unmatched{{Reason: naming.ReasonPathNotRelative}}
	if !reflect.DeepEqual(unmatched, want) {
		t.Errorf("unmatched = %+v, want %+v", unmatched, want)
	}
}

// TestShowOf covers scenario 6. See the file header.
func TestShowOf(t *testing.T) {
	t.Parallel()

	for _, show := range []string{"Dark", "AC/DC"} {
		if got, ok := naming.ShowOf(naming.ShowKey(show)); !ok || got != show {
			t.Errorf("ShowOf(ShowKey(%q)) = (%q, %t), want (%q, true)", show, got, ok, show)
		}
	}
	if _, ok := naming.ShowOf("Dark"); ok {
		t.Error(`ShowOf("Dark") = true, want false for a folder name`)
	}
}

// TestClaimShows covers scenario 7. See the file header.
func TestClaimShows(t *testing.T) {
	t.Parallel()

	composed, decomposed := naming.ShowKey("Die Anfänge"), naming.ShowKey("Die Anfänge")
	shows := map[string][]string{
		composed:               {"a/Folge 1.mp4"},
		decomposed:             {"b/Folge 1.mp4", "b/Folge 2.mp4"},
		naming.ShowKey("Dark"): {"Dark S1E1.mp4"},
	}

	withheld, unmatched := naming.ClaimShows(shows)

	if len(withheld) != 2 {
		t.Errorf("withheld = %v, want the two Anfänge spellings", withheld)
	}
	for _, key := range []string{composed, decomposed} {
		if _, ok := withheld[key]; !ok {
			t.Errorf("withheld lacks %q", key)
		}
	}
	group := min(composed, decomposed)
	want := []naming.Unmatched{
		{Path: "a/Folge 1.mp4", Reason: naming.ReasonConfusableShow, Collision: naming.Collision{Group: group, Claimant: composed}},
		{Path: "b/Folge 1.mp4", Reason: naming.ReasonConfusableShow, Collision: naming.Collision{Group: group, Claimant: decomposed}},
		{Path: "b/Folge 2.mp4", Reason: naming.ReasonConfusableShow, Collision: naming.Collision{Group: group, Claimant: decomposed}},
	}
	if !reflect.DeepEqual(unmatched, want) {
		t.Errorf("unmatched =\n%+v\nwant\n%+v", unmatched, want)
	}
}
