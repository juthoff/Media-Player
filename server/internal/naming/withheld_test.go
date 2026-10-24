// Tests for what ParseSeries reports as withheld (#443) — ParsedSeries'
// WithheldSeasons and WithheldEpisodes — and for RendersLikeAny, the
// comparison the scanner asks of a series folder it no longer found.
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
//  2. RendersLikeAny compares a name against a set by rendering — checks: the
//     returned bool for a nil and an empty set, the name itself in the set, a
//     composed name against its decomposed twin, a grapheme-joiner twin, a
//     zero-width-space spelling against a set holding two other spellings, a
//     set of unrelated names, a case-only difference, a Cyrillic homoglyph,
//     and the empty name
//
// Out of scope: which runes count as rendering alike, confusable_internal_test.go's
// table, and what the scanner does with the answer, scanner's
// TestWithheldScopesKeepVanishedRows and withheld_internal_test.go.
package naming_test

import (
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

// TestRendersLikeAny checks the comparison the scanner asks of a series folder
// it no longer found. See scenario 2 in the file header.
func TestRendersLikeAny(t *testing.T) {
	t.Parallel()

	// zeroWidthSpace is U+200B, category Cf, which draws nothing.
	zeroWidthSpace := string(rune(0x200B))

	// set builds the set RendersLikeAny takes.
	set := func(names ...string) map[string]struct{} {
		among := make(map[string]struct{}, len(names))
		for _, name := range names {
			among[name] = struct{}{}
		}
		return among
	}

	tests := []struct {
		name  string
		input string
		among map[string]struct{}
		want  bool
	}{
		{name: "a nil set", input: "Dark", among: nil, want: false},
		{name: "an empty set", input: "Dark", among: set(), want: false},
		{name: "the name itself", input: "Dark", among: set("Lost", "Dark"), want: true},
		{
			name:  "a composed name against its decomposed twin",
			input: "Die Anf" + precomposedADiaeresis + "nge",
			among: set("Die Anfa" + combiningDiaeresis + "nge"),
			want:  true,
		},
		{name: "a grapheme-joiner twin", input: "Dark", among: set("Dark" + combiningGraphemeJoiner), want: true},
		{
			// The rename the scanner asks this for: neither the indexed
			// spelling nor this one is in the set, which holds the other two.
			name:  "a third spelling against a set of two others",
			input: "Dark" + zeroWidthSpace,
			among: set("Dark", "Dark"+combiningGraphemeJoiner),
			want:  true,
		},
		{name: "unrelated names", input: "Dark", among: set("Lost", "Fringe"), want: false},
		{name: "a case-only difference", input: "dark", among: set("Dark"), want: false},
		{name: "a Cyrillic homoglyph", input: "D" + cyrillicSmallA + "rk", among: set("Dark"), want: false},
		{name: "the empty name", input: "", among: set("Dark"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool RendersLikeAny returns.
			t.Parallel()

			if got := naming.RendersLikeAny(tc.input, tc.among); got != tc.want {
				t.Errorf("RendersLikeAny(%q, %q) = %v, want %v — a false negative tombstones the rows "+
					"of a series renamed to a lookalike while its twin stands; a false positive keeps "+
					"rows the household deleted", tc.input, tc.among, got, tc.want)
			}
		})
	}
}
