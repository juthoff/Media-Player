// Tests for what ParseSeries reports as withheld (#443) — ParsedSeries'
// WithheldSeasons and WithheldEpisodes — and for RendersLikeAny and the
// RenderedSet it looks names up in, the comparison the scanner asks of the
// series folder of a row it no longer found.
//
// The scanner keeps an indexed row standing while its season or slot is
// withheld, and it can only tell "withheld" from "emptied by the household"
// through these two fields: a season or slot that is withheld is absent from
// Seasons exactly as one that was deleted is. So each case here asserts the
// fields whole, nil included, because a nil where a number belonged is a
// row the scanner tombstones and an extra number is a deletion it never
// reconciles.
//
// Scenarios:
//  1. withheld seasons and slots are reported — checks:
//     ParsedSeries.WithheldSeasons, ParsedSeries.WithheldEpisodes (both
//     compared whole, nil distinguished from empty) and the season numbers
//     left in ParsedSeries.Seasons, for: a series that withheld nothing, where
//     both are nil; a lookalike season-folder pair; one whose files yield no
//     episode number, which leaves no group behind and is still listed; two
//     withheld seasons handed in out of order, listed ascending; a withheld
//     slot beside a placed episode; a slot withheld because one claimant's
//     title differs only by a letter of another script (#439); a season whose
//     every slot is withheld, so the season itself is absent and the slot
//     still listed; withheld slots
//     across two seasons handed in out of order, listed by season and then
//     episode; a slot in an absolute season, listed under its season-relative
//     number; and a withheld season beside a withheld slot in another one
//  2. RendersLikeAny compares a name against a RenderedSet by rendering —
//     checks: the returned bool for the zero RenderedSet, a set built from a
//     nil map and one built from an empty map, the name itself in the set, a
//     composed name against its decomposed twin, a grapheme-joiner twin, a
//     zero-width-space spelling against a set holding two other spellings, a
//     set of unrelated names, a case-only difference, a Cyrillic homoglyph,
//     and the empty name against a set of one name and against an empty set
//  3. a RenderedSet is a snapshot of the map it was built from — checks: the
//     returned bool for a name added to that map after construction, which
//     the set does not hold, and for a lookalike of a name deleted from it,
//     which the set still does
//  4. asking a set costs the same whatever its size — checks: the returned
//     bool, false, and testing.AllocsPerRun of RendersLikeAny against a set of
//     1 name and a set of 256, equal for a name that renders as written and
//     for one carrying a rune the rendering drops
//  5. every lookalike row names the group it collided in and the claimant it
//     belongs to (#458) — checks: Unmatched.Collision for every row ParseSeries
//     returns, by Path, for two withheld episode slots, each its own Group,
//     its first claimant's path, with each file its own Claimant; a lookalike
//     season-folder pair of two files each, one Group, the series folder
//     joined to the winning season folder, with one Claimant per folder; and
//     a duplicate episode, a duplicate season folder, a file with no season
//     folder and one with no episode number, each carrying the zero Collision
//
// Out of scope: which runes count as rendering alike, confusable_internal_test.go's
// table, and what the scanner does with the answer, scanner's
// TestWithheldScopesKeepVanishedRows and withheld_internal_test.go. The series
// level's Collision, which ClaimSeriesFolders fills rather than ParseSeries, is
// confusable_internal_test.go's TestClaimSeriesFolders.
package naming_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestParseSeriesWithheldScopes checks ParsedSeries.WithheldSeasons and
// WithheldEpisodes. See scenario 1 in the file header.
func TestParseSeriesWithheldScopes(t *testing.T) {
	t.Parallel()

	// precomposedUDiaeresis is U+00FC, the single-rune "ü" most clients write.
	precomposedUDiaeresis := string(rune(0x00FC))
	// twinLies draws exactly like "02 - Lügen.mp4": a plain "u", a grapheme
	// joiner, then the combining diaeresis. Unlike the bare decomposed
	// spelling it is not folded into the precomposed one by any filesystem,
	// which is why the scanner's on-disk fixtures use it too.
	twinLies := "02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4"

	tests := []struct {
		name         string
		files        []string
		wantSeasons  []int
		wantEpisodes []naming.EpisodeSlot
		// wantPlaced is the season numbers left in ParsedSeries.Seasons.
		wantPlaced []int
	}{
		{
			name: "a series that withheld nothing",
			files: []string{
				"Season 01/01 - Der Wald.mp4",
				"Season 01/02 - Die Nacht.mp4",
			},
			wantPlaced: []int{1},
		},
		{
			name: "a lookalike season-folder pair",
			files: []string{
				"Season 01/01 - Der Wald.mp4",
				" Season 01/01 - Kopie.mp4",
				"Season 02/01 - Die Insel.mp4",
			},
			wantSeasons: []int{1},
			wantPlaced:  []int{2},
		},
		{
			// withholdSeason creates no group for a file without a number, so
			// the season is only known withheld from the claims themselves.
			name: "a lookalike season-folder pair whose files yield no episode number",
			files: []string{
				"Season 01/Trailer.mp4",
				" Season 01/Trailer.mp4",
				"Season 02/01 - Die Insel.mp4",
			},
			wantSeasons: []int{1},
			wantPlaced:  []int{2},
		},
		{
			name: "two withheld seasons handed in out of order",
			files: []string{
				" Season 03/01 - Kopie.mp4",
				"Season 03/01 - Der Fluss.mp4",
				"Season 02/01 - Die Insel.mp4",
				" Season 01/01 - Kopie.mp4",
				"Season 01/01 - Der Wald.mp4",
			},
			wantSeasons: []int{1, 3},
			wantPlaced:  []int{2},
		},
		{
			name: "a withheld slot beside a placed episode",
			files: []string{
				"Season 01/01 - Geheimnisse.mp4",
				"Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 01/" + twinLies,
			},
			wantEpisodes: []naming.EpisodeSlot{{Season: 1, Episode: 2, Written: 2}},
			wantPlaced:   []int{1},
		},
		{
			// The twin differs only by a Cyrillic letter, and the doubled
			// space puts it first on bytes; the slot is withheld all the same,
			// so the scanner must hear of it like any other withheld slot (#439).
			name: "a slot withheld for a cross-script twin",
			files: []string{
				"Season 01/01 - Geheimnisse.mp4",
				"Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 01/02  L" + precomposedUDiaeresis + "g" + cyrillicSmallIe + "n.mp4",
			},
			wantEpisodes: []naming.EpisodeSlot{{Season: 1, Episode: 2, Written: 2}},
			wantPlaced:   []int{1},
		},
		{
			// resolve returns no season, but the slot it withheld still has to
			// reach the caller, which indexed episode 2 there earlier.
			name: "a season whose every slot is withheld",
			files: []string{
				"Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 01/" + twinLies,
			},
			wantEpisodes: []naming.EpisodeSlot{{Season: 1, Episode: 2, Written: 2}},
		},
		{
			name: "withheld slots across two seasons handed in out of order",
			files: []string{
				"Season 02/03 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 02/03 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
				"Season 02/01 - Anf" + precomposedADiaeresis + "nge.mp4",
				"Season 02/01 - Anfa" + combiningDiaeresis + "nge.mp4",
				"Season 01/01 - Geheimnisse.mp4",
				"Season 01/" + twinLies,
				"Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
			},
			wantEpisodes: []naming.EpisodeSlot{{Season: 1, Episode: 2, Written: 2}, {Season: 2, Episode: 1, Written: 1}, {Season: 2, Episode: 3, Written: 3}},
			wantPlaced:   []int{1},
		},
		{
			// Season 2 continues season 1's count, so it resolves absolute and
			// its file numbered 12 is stored as episode 2 — the slot an earlier
			// scan indexed it at, and so the one listed, carrying the 12 written
			// on its claimants beside it.
			name: "a slot in an absolute season",
			files: []string{
				"Season 01/01 - Anfang.mp4",
				"Season 01/10 - Ende.mp4",
				"Season 02/11 - Neubeginn.mp4",
				"Season 02/12 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 02/12 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
			},
			wantEpisodes: []naming.EpisodeSlot{{Season: 2, Episode: 2, Written: 12}},
			wantPlaced:   []int{1, 2},
		},
		{
			name: "a withheld season beside a withheld slot in another",
			files: []string{
				"Season 01/01 - Der Wald.mp4",
				" Season 01/01 - Kopie.mp4",
				"Season 02/01 - Die Insel.mp4",
				"Season 02/" + twinLies,
				"Season 02/02 - L" + precomposedUDiaeresis + "gen.mp4",
			},
			wantSeasons:  []int{1},
			wantEpisodes: []naming.EpisodeSlot{{Season: 2, Episode: 2, Written: 2}},
			wantPlaced:   []int{2},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeries.WithheldSeasons,
			// ParsedSeries.WithheldEpisodes and the numbers of
			// ParsedSeries.Seasons.
			t.Parallel()

			series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
			checkSeriesInvariants(t, tc.files, series, unmatched)

			if (series.WithheldSeasons == nil) != (tc.wantSeasons == nil) ||
				!slices.Equal(series.WithheldSeasons, tc.wantSeasons) {
				t.Errorf("WithheldSeasons = %#v, want %#v — a withheld season missing here is one the "+
					"scanner reads as emptied and tombstones (#443)", series.WithheldSeasons, tc.wantSeasons)
			}
			if (series.WithheldEpisodes == nil) != (tc.wantEpisodes == nil) ||
				!slices.Equal(series.WithheldEpisodes, tc.wantEpisodes) {
				t.Errorf("WithheldEpisodes = %#v, want %#v — ordered by season then episode, each "+
					"under the season-relative number an earlier scan stored it at and the number its "+
					"claimants wrote (#443)",
					series.WithheldEpisodes, tc.wantEpisodes)
			}

			var placed []int
			for _, season := range series.Seasons {
				placed = append(placed, season.Number)
			}
			if !slices.Equal(placed, tc.wantPlaced) {
				t.Errorf("Seasons are numbered %v, want %v — withholding a scope must not change "+
					"what is placed beside it", placed, tc.wantPlaced)
			}
		})
	}
}

// TestParseSeriesTagsLookalikeClaimants checks Unmatched.Collision on what
// ParseSeries reports. See scenario 5 in the file header.
//
// The scanner's report cap admits or drops a lookalike group's claimants
// together, and Collision is the only thing that says which rows form a group
// and which of them belong to one claimant. A row left untagged is capped on
// its own, which is how a report came to show one half of a pair (#458).
func TestParseSeriesTagsLookalikeClaimants(t *testing.T) {
	t.Parallel()

	// precomposedUDiaeresis is U+00FC, the single-rune "ü" most clients write.
	precomposedUDiaeresis := string(rune(0x00FC))

	tests := []struct {
		name  string
		files []string
		// want is every row ParseSeries must report, by its root-relative
		// Path, with the Collision it must carry.
		want map[string]naming.Collision
	}{
		{
			// The twins spelt with a plain letter and a combining mark sort
			// first in each slot, so each is its slot's Group.
			name: "two withheld episode slots",
			files: []string{
				"Season 01/01 - Geheimnisse.mp4",
				"Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
				"Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
				"Season 01/03 - Anf" + precomposedADiaeresis + "nge.mp4",
				"Season 01/03 - Anfa" + combiningDiaeresis + "nge.mp4",
			},
			want: map[string]naming.Collision{
				"Serie/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4": {
					Group:    "Serie/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
					Claimant: "Serie/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
				},
				"Serie/Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4": {
					Group:    "Serie/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
					Claimant: "Serie/Season 01/02 - L" + precomposedUDiaeresis + "gen.mp4",
				},
				"Serie/Season 01/03 - Anfa" + combiningDiaeresis + "nge.mp4": {
					Group:    "Serie/Season 01/03 - Anfa" + combiningDiaeresis + "nge.mp4",
					Claimant: "Serie/Season 01/03 - Anfa" + combiningDiaeresis + "nge.mp4",
				},
				"Serie/Season 01/03 - Anf" + precomposedADiaeresis + "nge.mp4": {
					Group:    "Serie/Season 01/03 - Anfa" + combiningDiaeresis + "nge.mp4",
					Claimant: "Serie/Season 01/03 - Anf" + precomposedADiaeresis + "nge.mp4",
				},
			},
		},
		{
			// Neither folder carries a title, so the earlier name, the one
			// with the leading space, wins the number and names the Group.
			// The claimant is the folder, not the file: both files below one
			// folder stand or fall together.
			name: "a lookalike season-folder pair with two files each",
			files: []string{
				"Season 01/01 - Der Wald.mp4",
				"Season 01/02 - Die Nacht.mp4",
				" Season 01/01 - Kopie.mp4",
				" Season 01/02 - Mehr.mp4",
				"Season 02/01 - Die Insel.mp4",
			},
			want: map[string]naming.Collision{
				"Serie/Season 01/01 - Der Wald.mp4":  {Group: "Serie/ Season 01", Claimant: "Serie/Season 01"},
				"Serie/Season 01/02 - Die Nacht.mp4": {Group: "Serie/ Season 01", Claimant: "Serie/Season 01"},
				"Serie/ Season 01/01 - Kopie.mp4":    {Group: "Serie/ Season 01", Claimant: "Serie/ Season 01"},
				"Serie/ Season 01/02 - Mehr.mp4":     {Group: "Serie/ Season 01", Claimant: "Serie/ Season 01"},
			},
		},
		{
			// None of these collided with a lookalike, so none of them may
			// be held back with a group it does not belong to.
			name: "rows that are not lookalikes",
			files: []string{
				"Season 01/01 - Der Wald.mp4",
				"Season 01/01 - Kopie.mp4",
				"Staffel 01/01 - Anders.mp4",
				"Season 01/Bonus.mp4",
				"Trailer.mp4",
			},
			want: map[string]naming.Collision{
				"Serie/Season 01/01 - Kopie.mp4":   {},
				"Serie/Staffel 01/01 - Anders.mp4": {},
				"Serie/Season 01/Bonus.mp4":        {},
				"Serie/Trailer.mp4":                {},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the Path and Collision of every row
			// ParseSeries reports.
			t.Parallel()

			series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
			checkSeriesInvariants(t, tc.files, series, unmatched)

			got := make(map[string]naming.Collision, len(unmatched))
			for _, row := range unmatched {
				got[row.Path] = row.Collision
			}
			if len(got) != len(unmatched) || !maps.Equal(got, tc.want) {
				t.Errorf("Collision by Path = %q, want %q — a lookalike row's Group names the slot, "+
					"season or series it collided over and its Claimant the file or folder it stands "+
					"or falls with; every other row carries none (#458)", got, tc.want)
			}
		})
	}
}

// nameSet builds the map NewRenderedSet takes from names. It hands back nil
// when names is nil, so a row of a table can leave its names unset to build
// from a nil map and write []string{} to build from an empty one.
func nameSet(names ...string) map[string]struct{} {
	if names == nil {
		return nil
	}

	among := make(map[string]struct{}, len(names))
	for _, name := range names {
		among[name] = struct{}{}
	}
	return among
}

// TestRendersLikeAny checks the comparison the scanner asks of a series folder
// it no longer found. See scenario 2 in the file header.
func TestRendersLikeAny(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		// among is the names the set is built from, nil for a nil map.
		among []string
		// zero asks the zero RenderedSet instead of one built from among.
		zero bool
		want bool
	}{
		{name: "the zero set", input: "Dark", zero: true, want: false},
		{name: "a set built from a nil map", input: "Dark", among: nil, want: false},
		{name: "an empty set", input: "Dark", among: []string{}, want: false},
		{name: "the name itself", input: "Dark", among: []string{"Lost", "Dark"}, want: true},
		{
			name:  "a composed name against its decomposed twin",
			input: "Die Anf" + precomposedADiaeresis + "nge",
			among: []string{"Die Anfa" + combiningDiaeresis + "nge"},
			want:  true,
		},
		{name: "a grapheme-joiner twin", input: "Dark", among: []string{"Dark" + combiningGraphemeJoiner}, want: true},
		{
			// The rename the scanner asks this for: neither the indexed
			// spelling nor this one is in the set, which holds the other two.
			name:  "a third spelling against a set of two others",
			input: "Dark" + formatZeroWidthSpace,
			among: []string{"Dark", "Dark" + combiningGraphemeJoiner},
			want:  true,
		},
		{name: "unrelated names", input: "Dark", among: []string{"Lost", "Fringe"}, want: false},
		// The rendering folds neither case nor script, so these two stay distinct
		// series; the package doc's "two kinds of near-twin" says why for a script.
		{name: "a case-only difference", input: "dark", among: []string{"Dark"}, want: false},
		{name: "a Cyrillic homoglyph", input: "D" + cyrillicSmallA + "rk", among: []string{"Dark"}, want: false},
		{name: "the empty name", input: "", among: []string{"Dark"}, want: false},
		{name: "the empty name against an empty set", input: "", among: []string{}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool RendersLikeAny returns.
			t.Parallel()

			among := naming.RenderedSet{}
			if !tc.zero {
				among = naming.NewRenderedSet(nameSet(tc.among...))
			}

			if got := naming.RendersLikeAny(tc.input, among); got != tc.want {
				t.Errorf("RendersLikeAny(%q, a set of %q) = %v, want %v — a false negative tombstones "+
					"the rows of a series renamed to a lookalike while its twin stands; a false positive "+
					"keeps rows the household deleted", tc.input, tc.among, got, tc.want)
			}
		})
	}
}

// TestRenderedSetIsASnapshot checks that a RenderedSet holds the names it was
// built from, not the map they came in. See scenario 3 in the file header.
func TestRenderedSetIsASnapshot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// source is the names in the map the set is built from.
		source []string
		// change edits that map after the set is built.
		change func(names map[string]struct{})
		input  string
		want   bool
	}{
		{
			name:   "a name added to the map afterwards",
			source: []string{"Lost"},
			change: func(names map[string]struct{}) { names["Dark"] = struct{}{} },
			input:  "Dark",
			want:   false,
		},
		{
			// Asked in a lookalike spelling, so a set that only kept the map's
			// keys and compared them byte for byte could not answer true either.
			name:   "a name deleted from the map afterwards",
			source: []string{"Dark"},
			change: func(names map[string]struct{}) { delete(names, "Dark") },
			input:  "Dark" + combiningGraphemeJoiner,
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool RendersLikeAny returns after the
			// source map changed.
			t.Parallel()

			names := nameSet(tc.source...)
			among := naming.NewRenderedSet(names)
			tc.change(names)

			if got := naming.RendersLikeAny(tc.input, among); got != tc.want {
				t.Errorf("RendersLikeAny(%q) = %v after the source map changed, want %v — the set "+
					"built from %q must answer for the names it was built from, whatever the map holds "+
					"now (#447)", tc.input, got, tc.want, tc.source)
			}
		})
	}
}

// TestRendersLikeAnyAllocsIndependentOfTheSet asserts that asking a set of 256
// names costs no more allocations than asking a set of one. See scenario 4 in
// the file header.
//
// The scanner asks RendersLikeAny once for every vanished row whose series
// folder it did not group, against every folder the scan withheld (#447).
// Rendering a name allocates, so a set that rendered its names again on each
// call would pay in proportion to its size every time it was asked; one
// rendered once at construction pays for the name asked and a lookup alone. Neither input renders like a name in
// either set, so no call can return early and hide what the rest of the set
// would have cost.
//
// Not parallel: testing.AllocsPerRun counts the whole process's allocations,
// so a test running beside it would inflate the number.
func TestRendersLikeAnyAllocsIndependentOfTheSet(t *testing.T) {
	// small and large are built here, outside every measured closure, so the
	// counts are of RendersLikeAny alone.
	small := naming.NewRenderedSet(nameSet("Lost 000"))
	names := make([]string, 256)
	for i := range names {
		names[i] = fmt.Sprintf("Lost %03d", i)
	}
	large := naming.NewRenderedSet(nameSet(names...))

	tests := []struct {
		name  string
		input string
	}{
		{name: "a name that renders as written", input: "Dark"},
		{name: "a name with a rune the rendering drops", input: "Dark" + formatZeroWidthSpace},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool RendersLikeAny returns against
			// each set, and testing.AllocsPerRun of the call against each, the
			// two counts equal.
			var gotSmall, gotLarge bool
			smallAllocs := testing.AllocsPerRun(100, func() { gotSmall = naming.RendersLikeAny(tc.input, small) })
			largeAllocs := testing.AllocsPerRun(100, func() { gotLarge = naming.RendersLikeAny(tc.input, large) })

			if gotSmall || gotLarge {
				t.Fatalf("RendersLikeAny(%q) = %v against 1 name and %v against %d, want false for both — "+
					"the input must render like none of them, or the counts below measure an early exit",
					tc.input, gotSmall, gotLarge, len(names))
			}
			if smallAllocs != largeAllocs {
				t.Errorf("RendersLikeAny(%q) allocates %v times against a set of 1 name and %v against "+
					"a set of %d, want the same — a count that grows with the set means its names are "+
					"rendered again on every call rather than once when it is built (#447)",
					tc.input, smallAllocs, largeAllocs, len(names))
			}
		})
	}
}
