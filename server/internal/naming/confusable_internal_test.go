// Tests for the unexported rules behind ReasonConfusableSeasonFolder (#399) and
// ReasonConfusableEpisode (#419) that this package holds: renderedEpisodeName,
// the rendering of an episode file name that sets its extension and its
// number's padding aside (#423), seasonFile's three views of
// a slot's claimant that resolve compares by (#429),
// isVariationSelector, the part of textsafe.DrawsNothing's set the title trim
// keeps at a title's right edge (#420), confusableCollision,
// which asks whether a season number's winning folder, or an episode slot's
// winning file, has a lookalike among the other names claiming it,
// scriptTwinCollision, which asks the same of an episode slot's
// winning title for a claimant differing from it only by letters of another
// script (#439), ClaimSeriesFolders, which withholds the series folders of one
// root that render alike (#414) — and claimSeasonFolders, which
// puts the two script questions to a season number's titled winner (#502).
//
// The renderings and predicates those rules read — textsafe.RenderedName and
// textsafe.RenderedFileName, textsafe.IgnorableBeyondFormat and
// textsafe.DrawsNothing, textsafe.ScriptTwins and textsafe.MixedScripts — are
// pinned rune for rune in internal/textsafe's rendered_internal_test.go,
// strip_internal_test.go and script_internal_test.go.
//
// Package naming, not naming_test. numbering_test.go drives both end to end
// through ParseSeries, one folder shape per row, and that is where the
// behaviour a household sees is asserted. This file pins each
// rule in one table, the same way guards_internal_test.go pins
// markControlAndBidi's, so that a shape of claimant fails here beside the
// shapes it shares a rule with rather
// than only in whichever folder shape happened to be written for it — and it
// asserts confusableCollision's order independence directly, which ParseSeries
// cannot show because groupBySeason sorts its input before either rule runs.
//
// Scenarios:
//  1. confusableCollision reports a lookalike of the winner and nothing else —
//     checks: the returned bool for a lookalike present, the winner's own name
//     alone or repeated, distinct and case-only names, a lookalike pair that
//     does not involve the winner, a composed and a decomposed spelling of one
//     title with either one winning, a spelling with a combining grapheme
//     joiner spliced before the mark and its precomposed twin with either one
//     winning (#413), a Hangul filler standing in for a space, a Cyrillic
//     homoglyph that is not counted here (claimSeasonFolders' script check
//     catches it instead, scenario 8), episode file names carrying their
//     extension — a decomposed, a grapheme-joiner and a tab twin and a tab or
//     space before the extension that collide under textsafe.RenderedFileName, though
//     not when the name is rendered whole (#419); one name under .mkv and
//     .mp4, under .m4v, under .MP4, padded to three digits, to two beside
//     none, and padded differently under another extension, all colliding
//     under renderedEpisodeName, the .mkv pair not under textsafe.RenderedFileName,
//     and a case difference in the title, a separator difference, a space
//     after the number or not, a Cyrillic homoglyph and "Dr. No" beside
//     "Dr. Who" that do not (#423) — the separator pair and the space after
//     the number being left to shownInApp (#429); a trailing space after the
//     extension that only textsafe.RenderedFileName catches, and a thin-space twin
//     titled differently that only renderedEpisodeName catches (#429); a
//     folder carrying an Arabic end of ayah beside the bare number, which does
//     not collide, and one carrying an interlinear annotation anchor, which
//     does (#421) — and
//     an empty and a nil list, each asked of the list as given and reversed so
//     that the answer is shown not to depend on where in the list the
//     lookalike sits
//  2. renderedEpisodeName sets aside an episode file name's extension and
//     its number's padding (#423) — checks: the returned string for a plain
//     name, an upper-case and another extension, a three-digit padding, a
//     zero inside the number that is kept, a tab ending the stem, which
//     renders away, a dot in the title and a suffix too long to be an
//     extension, which are kept, and a trailing space after the extension,
//     which keeps the extension too
//  3. confusableCollision under seasonFile.shownInApp folds the claimants of
//     one slot the app shows under one title (#429) — checks: the returned
//     bool, with the first file the winner, for the list as given and
//     reversed, over a trailing dot or hyphen and a leading hyphen at the
//     title's edges, a dot, an en dash, an unspaced hyphen and no separator
//     at all after the number, an underscored and a dotted title, one title
//     under two extensions — the same title bytes, which pins that the
//     winner is set aside by the whole seasonFile and not by its title — a
//     decomposed title and two titleless names, all colliding; and the same
//     file twice, a case difference, a Cyrillic homoglyph, "Dr. No" beside
//     "Dr. Who", punctuation inside the title, a trailing space after the
//     extension and a thin-space twin titled differently, which do not
//  4. seasonFile's three views render one file — checks: the strings
//     shownOnShare, shownWithoutExtension and shownInApp return for a padded
//     name with a space ending the stem, a trailing dot with an unspaced
//     separator, and a decomposed title
//  5. ClaimSeriesFolders withholds every series folder that renders like
//     another and reports each file below it (#414) — checks: the exact
//     withheld set, and the exact unmatched rows — each Path the folder
//     joined back on unescaped, each Reason ReasonConfusableSeriesFolder, each
//     Collision naming the folder as Claimant and the byte-smallest name of
//     its rendering class as Group (#458), in byte-sorted order across
//     folders — for a composed folder beside its
//     decomposed (NFC/NFD) twin, a combining grapheme joiner before the
//     diaeresis, a variation selector-16 appended, a Mongolian free
//     variation selector, a Hangul filler for the space, a tab for the space,
//     a trailing space and a zero-width space, a three-way group beside an
//     unrelated folder that stays out, two rendering classes in one root,
//     each its own Group, and a twin with no files below it,
//     which is still withheld but adds no row; and nothing withheld or
//     reported for a case-only difference, a Cyrillic homoglyph, a lone name
//     spliced from two scripts and a whole name spelled in Cyrillic beside
//     its Latin twin (series folders take no script rule, #503), fullwidth
//     letters, a single folder, an empty and a nil map — the withheld map
//     itself nil whenever nothing collides and non-nil whenever something
//     does, so the scanner can hand it on without allocating one per root
//     (#444)
//  6. isVariationSelector holds for the variation selectors alone (#420) —
//     checks: the returned bool for a rune of each of textsafe.DrawsNothing's four clauses, the braille
//     blank and the null notehead included, a selector from each of the three
//     Variation_Selector blocks with both edges of the supplementary one, and
//     neighbours that must stay out: the Cf rune between the Mongolian
//     selectors, the rune past U+FE0F, the reserved ignorable past the
//     supplementary selectors (which draws nothing but selects nothing), a
//     zero-width space, the braille pattern past the blank, the notehead
//     below the null one, the Khitan filler, a heart and a letter — the rows
//     internal/textsafe's strip_internal_test.go scenario 3 asks
//     textsafe.DrawsNothing of
//  7. scriptTwinCollision reports a claimant that is a script twin of the
//     slot's winner (#439) — checks: the returned bool, with the first file
//     the winner, for the issue's pair, a twin beside a third plainly
//     different claimant, the Cyrillic spelling as the winner; and nothing for
//     a twin pair behind a plain winner, the same file twice, one title under
//     two extensions and a same-script difference
//  8. claimSeasonFolders withholds a season number whose titled winner has a
//     rival claimant titled as its script twin, or whose own title mixes
//     scripts beyond UTS #39's combinations (#502) — checks: seasonClaim
//     .confusable for season 1, true for two titles differing only by a
//     Cyrillic homoglyph, for "Cap" in a Season folder beside a Cyrillic
//     "Сар" in a Staffel folder, for the Cyrillic "Сар" winning on bytes in a
//     Season folder beside "Cap" in a Staffel one, and for a mixed
//     Latin-Cyrillic winning title beside another title; false for a lone
//     Cyrillic-titled folder, an untitled winner beside a Cyrillic-titled
//     folder, a Japanese-titled winner beside a different Latin title, a
//     single-script winner beside a loser whose own title mixes scripts, and a
//     winner beside two losers that are script twins only of each other
//
// Out of scope: which folder wins a season number (beatsClaim) and what is
// reported once a collision is found, both driven end to end in
// numbering_test.go's "two folders claiming one season number" — and, for an
// episode slot, its "files that render the same claiming one episode slot".
// What the scanner does with ClaimSeriesFolders' answer — no series rows, the
// Indexed reason for a file already playing — is scanner/series_internal_test.go's.
package naming

import (
	"maps"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// TestConfusableCollision pins which collisions withhold a season number or an
// episode slot. See scenario 1 in the file header.
func TestConfusableCollision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		winner string
		names  []string
		// render is what confusableCollision compares by; nil means
		// textsafe.RenderedName, the season-folder rendering.
		render func(string) string
		want   bool
	}{
		{
			name:   "the winner beside a lookalike",
			winner: "Season 01",
			names:  []string{"Season 01", "Season" + controlCarriageReturn + "01"},
			want:   true,
		},
		{
			// beatsClaim hands the number to the spoofed spelling when it sorts
			// first, so the winner is as likely to be the odd one out as the
			// plain one.
			name:   "a spoofed winner beside the plain name",
			winner: "Season" + controlCarriageReturn + "01",
			names:  []string{"Season" + controlCarriageReturn + "01", "Season 01"},
			want:   true,
		},
		{
			name:   "a lookalike among several other claimants",
			winner: "Season 01",
			names:  []string{"Staffel 01", "Season 01", "Season 1", " Season 01"},
			want:   true,
		},
		{
			name:   "the winner alone",
			winner: "Season 01",
			names:  []string{"Season 01"},
			want:   false,
		},
		{
			// The same bytes twice are one folder, not a lookalike of it.
			name:   "the winner's own name listed twice",
			winner: "Season 01",
			names:  []string{"Season 01", "Season 01"},
			want:   false,
		},
		{
			name:   "claimants that render differently from the winner",
			winner: "Season 01",
			names:  []string{"Season 01", "Staffel 01", "Season 1", "season 01"},
			want:   false,
		},
		{
			// Only the winner's lookalikes count: these two render alike, but
			// neither looks like the folder that owns the number.
			name:   "a lookalike pair that does not involve the winner",
			winner: "Season 01",
			names:  []string{"Season 01", "Season 01 - Extras", "Season 01 - Ex" + formatZeroWidthSpace + "tras"},
			want:   false,
		},
		{
			// Canonically equivalent spellings of one title (#406), with
			// the composed spelling holding the number.
			name:   "a composed winner beside its decomposed twin",
			winner: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anfa" + combiningDiaeresis + "nge",
			},
			want: true,
		},
		{
			// The decomposed spelling sorts first, so in practice it is the
			// one beatsClaim hands the number to.
			name:   "a decomposed winner beside its composed twin",
			winner: "Season 01 - Die Anfa" + combiningDiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anfa" + combiningDiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			// The #413 case: the joiner spliced in sorts below "ä" just as the
			// bare "a" does, so this is the spelling beatsClaim hands the
			// number to — and it draws exactly like its precomposed twin.
			name:   "a winner with a combining grapheme joiner beside its precomposed twin",
			winner: "Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			name:   "a precomposed winner beside its twin carrying a combining grapheme joiner",
			winner: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
			},
			want: true,
		},
		{
			// A Hangul filler where the space should be draws as that space,
			// so the two are one folder to the household looking at the share.
			name:   "a winner with a Hangul filler for a space beside the plain spelling",
			winner: "Season 01 - Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			// Not canonically equivalent, so not counted here: the rule folds
			// encodings of one letter, not letters that look alike. Two
			// season folders like these are caught by claimSeasonFolders'
			// script check on their titles instead (#502), see
			// TestClaimSeasonFoldersScriptChecks.
			name:   "a winner beside its Cyrillic homoglyph twin",
			winner: "Season 01 - Der Wald",
			names:  []string{"Season 01 - Der Wald", "Season 01 - Der W" + cyrillicSmallA + "ld"},
			want:   false,
		},
		{
			// The same rule asked of the file names claiming one episode slot
			// (#419): a file name carries its extension, and the twin is still
			// the decomposed spelling that sorts first.
			name:   "an episode file name beside its decomposed twin",
			winner: "01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
			names: []string{
				"01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name carrying a combining grapheme joiner beside its precomposed twin",
			winner: "01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge.mp4",
			names: []string{
				"01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name with a tab for a space beside the plain spelling",
			winner: "01 - Der" + controlTab + "Wald.mp4",
			names:  []string{"01 - Der" + controlTab + "Wald.mp4", "01 - Der Wald.mp4"},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			// Whitespace ending the stem sorts below the dot, so this twin
			// wins by bytes, and its episode title is the same "Der Wald".
			name:   "an episode file name with a tab before the extension beside the plain spelling",
			winner: "01 - Der Wald" + controlTab + ".mp4",
			names:  []string{"01 - Der Wald" + controlTab + ".mp4", "01 - Der Wald.mp4"},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name with a space before the extension beside the plain spelling",
			winner: "01 - Der Wald .mp4",
			names:  []string{"01 - Der Wald .mp4", "01 - Der Wald.mp4"},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			// Rendered whole, the space before the dot survives, which is the
			// gap textsafe.RenderedFileName closes.
			name:   "a space before the extension rendered as a folder name",
			winner: "01 - Der Wald .mp4",
			names:  []string{"01 - Der Wald .mp4", "01 - Der Wald.mp4"},
			want:   false,
		},
		{
			// The #423 case. The app shows neither file's extension, and nor
			// does a default Finder or Explorer view, so the .mkv twin that
			// sorts first ("k" below "p") would take the slot under the very
			// title the household expects.
			name:   "one episode name under two extensions",
			winner: "01 - Der Wald.mkv",
			names:  []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// The same pair under the whole-file-name rendering, which keeps the
			// extension: this is why resolve asks renderedEpisodeName as well.
			name:   "one episode name under two extensions rendered as a file name",
			winner: "01 - Der Wald.mkv",
			names:  []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			render: textsafe.RenderedFileName,
			want:   false,
		},
		{
			// "m4v" sorts below "mp4", so the twin wins by bytes.
			name:   "an episode file name under .m4v beside the same name under .mp4",
			winner: "02 - Lügen.m4v",
			names:  []string{"02 - Lügen.m4v", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// An upper-case extension sorts below a lower-case one, and a
			// case-insensitive share is the only place the two cannot coexist.
			name:   "an episode file name under .MP4 beside the same name under .mp4",
			winner: "02 - Lügen.MP4",
			names:  []string{"02 - Lügen.MP4", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// A zero sorts below every other digit, so the more heavily padded
			// spelling of one number wins by bytes.
			name:   "an episode number padded to three digits beside two",
			winner: "002 - Lügen.mp4",
			names:  []string{"002 - Lügen.mp4", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			name:   "an episode number padded to two digits beside none",
			winner: "02 - Lügen.mp4",
			names:  []string{"02 - Lügen.mp4", "2 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// Both differences at once still render as one "2 - Lügen".
			name:   "an episode number padded differently under another extension",
			winner: "002 - Lügen.mkv",
			names:  []string{"002 - Lügen.mkv", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// Case inside the title is on screen, unlike the extension's.
			name:   "an episode title differing only in case",
			winner: "01 - Der Wald.mp4",
			names:  []string{"01 - Der Wald.mp4", "01 - der wald.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// renderedEpisodeName keeps the separator: the padding is trimmed,
			// not the space after the number, so "1- " and "1 - " stay apart
			// here. The app never shows that separator, and shownInApp, which
			// compares the title it is trimmed from, folds the pair instead —
			// see TestConfusableCollisionOnTitles (#429).
			name:   "an episode file name differing only in its separator",
			winner: "01- Der Wald.mp4",
			names:  []string{"01- Der Wald.mp4", "01 - Der Wald.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The same split one rune smaller: renderedEpisodeName keeps the
			// space after the number, while shownInApp sees one title "X" for
			// both and folds them (#429).
			name:   "an episode file name with and without a space after the number",
			winner: "01 X.mp4",
			names:  []string{"01 X.mp4", "01X.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			name:   "an episode file name beside its Cyrillic homoglyph twin",
			winner: "01 - Der Wald.mp4",
			names:  []string{"01 - Der Wald.mp4", "01 - Der W" + cyrillicSmallA + "ld.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// stripExtension refuses a suffix with a space in it, so neither
			// name is cut at its dot. Cut at the last dot instead, both would
			// render "1 - Dr" and two different episodes would collide.
			name:   "a title with a dot in it beside another sharing its first word",
			winner: "01 - Dr. No",
			names:  []string{"01 - Dr. No", "01 - Dr. Who"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The trailing-space twin is the one renderedEpisodeName misses:
			// stripExtension keeps "mp4 " because of its space, so the stem is
			// compared with ".mp4" still on it. textsafe.RenderedFileName catches it,
			// which is why resolve asks both.
			name:   "a trailing space after the extension under the episode rendering",
			winner: "01 - Pilot.mp4",
			names:  []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The pair that keeps renderedEpisodeName in resolve beside the title
			// comparison: the thin space leaves the .mkv name with no ASCII space,
			// so normalizeSeparators reads its dot as a space and titles it
			// "Der Wald Teil", while the .mp4 keeps "Der Wald.Teil". With the
			// extension hidden both draw as "01 - Der Wald.Teil", which only this
			// rendering sees (#429).
			name:   "a thin-space twin whose title is read differently under another extension",
			winner: "01 - Der Wald.Teil.mp4",
			names:  []string{"01 - Der Wald.Teil.mp4", "01 - Der" + thinSpace + "Wald.Teil.mkv"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			name:   "a trailing space after the extension under the file-name rendering",
			winner: "01 - Pilot.mp4",
			names:  []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			render: textsafe.RenderedFileName,
			want:   true,
		},
		{
			// #421: the mark draws an ornament around the number, so the two
			// folders look different and neither is withheld for the other.
			name:   "a winner with an Arabic end of ayah beside the bare number",
			winner: "Season " + arabicEndOfAyah + "12",
			names:  []string{"Season " + arabicEndOfAyah + "12", "Season 12"},
			want:   false,
		},
		{
			// The guard on the row above: an anchor draws nothing, so the two
			// render alike and the number is withheld.
			name:   "a winner with an interlinear annotation anchor beside the bare number",
			winner: "Season 1" + interlinearAnnotationAnchor + "2",
			names:  []string{"Season 1" + interlinearAnnotationAnchor + "2", "Season 12"},
			want:   true,
		},
		{
			name:   "an empty list",
			winner: "Season 01",
			names:  []string{},
			want:   false,
		},
		{
			name:   "a nil list",
			winner: "Season 01",
			names:  nil,
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: confusableCollision's returned bool, for
			// names as given and reversed.
			t.Parallel()

			reversed := slices.Clone(tc.names)
			slices.Reverse(reversed)

			render := tc.render
			if render == nil {
				render = textsafe.RenderedName
			}

			for _, names := range [][]string{tc.names, reversed} {
				if got := confusableCollision(tc.winner, names, render); got != tc.want {
					t.Errorf("confusableCollision(%q, %q) = %t, want %t — a true withholds the "+
						"whole season number or episode slot and reports every claimant, so a wrong "+
						"answer either hides a real season or episode or indexes one a lookalike may have won",
						tc.winner, names, got, tc.want)
				}
			}
		})
	}
}

// seasonFilesFor builds one seasonFile per name, placed under a fixed
// "Serie/Season 01/" path, reading the number and title off each name through
// writtenNumber — the reading groupBySeason uses (#407) — so that a row's title
// is exactly the one ParseSeries would compare. Every name must yield a number;
// one that does not fails the test, since groupBySeason would have reported it
// rather than let it claim a slot.
func seasonFilesFor(t *testing.T, names ...string) []seasonFile {
	t.Helper()

	files := make([]seasonFile, 0, len(names))
	for _, name := range names {
		written, title, reason, ok := writtenNumber(name)
		if !ok {
			t.Fatalf("writtenNumber(%q) refused the name (%s); a row's names "+
				"must each claim an episode slot", name, reason)
		}

		files = append(files, seasonFile{
			path:    "Serie/Season 01/" + name,
			name:    name,
			written: written,
			title:   title,
		})
	}

	return files
}

// TestConfusableCollisionOnTitles pins which claimants of one episode slot the
// title comparison resolve asks through seasonFile.shownInApp folds together
// (#429). See scenario 3 in the file header.
func TestConfusableCollisionOnTitles(t *testing.T) {
	t.Parallel()

	const (
		// enDash is U+2013 EN DASH, one of the separators trimmed off a title's
		// edges, named so it cannot be mistaken for a hyphen (#429).
		enDash = string(rune(0x2013))
	)

	tests := []struct {
		name  string
		files []string
		want  bool
	}{
		{
			// A trailing dot is trimmed off the title, so both are "Lügen".
			name:  "a trailing dot ending the title",
			files: []string{"02 - Lügen..mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a trailing hyphen ending the title",
			files: []string{"02 - Lügen-.mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a hyphen opening the title",
			files: []string{"02 - -Lügen.mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a dot separator beside a hyphen separator",
			files: []string{"01. Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name:  "an en dash separator beside a hyphen separator",
			files: []string{"01 " + enDash + " Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// The pair renderedEpisodeName keeps apart; see
			// TestConfusableCollision.
			name:  "a separator with and without a space before it",
			files: []string{"01- Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name:  "a title with and without a space after the number",
			files: []string{"01X.mp4", "01 X.mp4"},
			want:  true,
		},
		{
			// An underscored name with no space in it has its underscores read
			// as spaces, so the title is "Der Wald".
			name:  "an underscored title beside a spaced one",
			files: []string{"01_Der_Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// A title with no space after the trim has its dots read as spaces.
			name:  "a dotted title beside a spaced one",
			files: []string{"01 - Der.Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// The pitfall the exclude-by-value rule exists for: the two titles
			// are the very same bytes, and setting the winner aside by its title
			// rather than by the whole seasonFile would skip its twin.
			name:  "one title under two extensions",
			files: []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name: "a decomposed title beside its precomposed spelling",
			files: []string{
				"01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			want: true,
		},
		{
			// Neither file has a title, so the app shows both as an untitled
			// episode 2.
			name:  "two titleless names",
			files: []string{"02.mp4", "002.mkv"},
			want:  true,
		},
		{
			// One file handed in twice is one claimant, not a lookalike of
			// itself.
			name:  "the same file twice",
			files: []string{"01 - Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// Case is drawn in the app, so it stays apart.
			name:  "titles differing only in case",
			files: []string{"01 - Der Wald.mp4", "01 - der wald.mp4"},
			want:  false,
		},
		{
			// Rendering does not fold scripts, so this view keeps the pair
			// apart; it is scriptTwinCollision's to catch (#439).
			name:  "a Cyrillic homoglyph in the title",
			files: []string{"01 - Der Wald.mp4", "01 - Der W" + cyrillicSmallA + "ld.mp4"},
			want:  false,
		},
		{
			// stripExtension refuses a suffix with a space in it, so the
			// titles are "Dr. No" and "Dr. Who", not one "Dr".
			name:  "two titles sharing a dotted first word",
			files: []string{"01 - Dr. No.mp4", "01 - Dr. Who.mp4"},
			want:  false,
		},
		{
			// Only the edges are trimmed; a hyphen inside the title is drawn.
			name:  "punctuation inside the title",
			files: []string{"01 - Der-Wald.mp4", "01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// "mp4 " is not read as an extension, so the twin is titled
			// "Pilot mp4": only shownOnShare catches this pair.
			name:  "a trailing space after the extension",
			files: []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			want:  false,
		},
		{
			// The titles are "Der Wald.Teil" and "Der Wald Teil": only
			// shownWithoutExtension catches this pair, which is why resolve
			// still asks it.
			name:  "a thin-space twin whose title is read differently",
			files: []string{"01 - Der Wald.Teil.mp4", "01 - Der" + thinSpace + "Wald.Teil.mkv"},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: confusableCollision's returned bool under
			// seasonFile.shownInApp, with the first file as the winner, for
			// the files as given and reversed.
			t.Parallel()

			files := seasonFilesFor(t, tc.files...)
			reversed := slices.Clone(files)
			slices.Reverse(reversed)

			// resolve always names files[0] the winner, so reversing the list
			// hands the slot to the other claimant: rendering the same is
			// symmetric, and the verdict must not depend on which of the two
			// sorted first.
			for _, claimants := range [][]seasonFile{files, reversed} {
				if got := confusableCollision(claimants[0], claimants, seasonFile.shownInApp); got != tc.want {
					t.Errorf("confusableCollision(%q, %q, shownInApp) = %t, want %t — a true withholds "+
						"the episode slot and reports every claimant, so a wrong answer either hides a "+
						"real episode or indexes one a twin the app shows under the same title may have won",
						claimants[0].name, tc.files, got, tc.want)
				}
			}
		})
	}
}

// TestSeasonFileViews pins what each of the three views resolve compares a
// slot's claimants by — the share, the share hiding extensions, and the app —
// renders one file as, so that each view is shown to set aside exactly its own
// part of the name. See scenario 4 in the file header.
func TestSeasonFileViews(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		file                 string
		wantOnShare          string
		wantWithoutExtension string
		wantInApp            string
	}{
		{
			// Each view sets aside one more thing: the space ending the stem,
			// then the extension and the padding, then the number and its separator.
			name:                 "a padded name with a space ending the stem",
			file:                 "002 - Der Wald .mkv",
			wantOnShare:          "002 - Der Wald.mkv",
			wantWithoutExtension: "2 - Der Wald",
			wantInApp:            "Der Wald",
		},
		{
			// The punctuation at the title's edge survives every view but the
			// app's.
			name:                 "a trailing dot and an unspaced separator",
			file:                 "01- Lügen..mp4",
			wantOnShare:          "01- Lügen..mp4",
			wantWithoutExtension: "1- Lügen.",
			wantInApp:            "Lügen",
		},
		{
			// Every view composes, the title included: it is stored as written,
			// so shownInApp has to render it rather than return it.
			name:                 "a decomposed title",
			file:                 "01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
			wantOnShare:          "01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			wantWithoutExtension: "1 - Die Anf" + precomposedADiaeresis + "nge",
			wantInApp:            "Die Anf" + precomposedADiaeresis + "nge",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the strings returned by
			// seasonFile.shownOnShare, seasonFile.shownWithoutExtension and
			// seasonFile.shownInApp.
			t.Parallel()

			file := seasonFilesFor(t, tc.file)[0]

			if got := file.shownOnShare(); got != tc.wantOnShare {
				t.Errorf("shownOnShare() of %q = %q, want %q — the share view must render the whole "+
					"file name, extension included", tc.file, got, tc.wantOnShare)
			}
			if got := file.shownWithoutExtension(); got != tc.wantWithoutExtension {
				t.Errorf("shownWithoutExtension() of %q = %q, want %q — the view hiding extensions "+
					"must set aside the extension and the number's padding and nothing else",
					tc.file, got, tc.wantWithoutExtension)
			}
			if got := file.shownInApp(); got != tc.wantInApp {
				t.Errorf("shownInApp() of %q = %q, want %q — the app view must render the episode "+
					"title alone", tc.file, got, tc.wantInApp)
			}
		})
	}
}

// TestRenderedEpisodeName pins what of an episode file name is compared once
// its extension and its number's padding are set aside (#423). See scenario 2
// in the file header.
func TestRenderedEpisodeName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "a plain name", in: "01 - Der Wald.mp4", want: "1 - Der Wald"},
		{name: "an upper-case extension", in: "01 - Der Wald.MP4", want: "1 - Der Wald"},
		{name: "another extension", in: "01 - Der Wald.m4v", want: "1 - Der Wald"},
		{name: "a number padded to three digits", in: "002 - X.mp4", want: "2 - X"},
		// Only the leading zeros go: a zero inside the number is part of it.
		{name: "a zero inside the number", in: "10 - X.mp4", want: "10 - X"},
		{name: "a tab ending the stem", in: "01 - X\t.mp4", want: "1 - X"},
		// stripExtension refuses a suffix with a space in it, so the dot in
		// the title does not cut it short.
		{name: "a dot inside the title", in: "01 - Dr. No", want: "1 - Dr. No"},
		// A suffix longer than any extension stripExtension accepts is kept.
		{name: "a suffix too long to be an extension", in: "01 - X.backup", want: "1 - X.backup"},
		// The gap textsafe.RenderedFileName covers: the space keeps "mp4 " from being
		// read as an extension, so it stays in the rendered name, trimmed.
		{name: "a trailing space after the extension", in: "01 - X.mp4 ", want: "1 - X.mp4"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: renderedEpisodeName's returned string.
			t.Parallel()

			if got := renderedEpisodeName(tc.in); got != tc.want {
				t.Errorf("renderedEpisodeName(%q) = %q, want %q — an extension or padding left in "+
					"lets a twin the app shows identically take the episode slot, and a title cut "+
					"short makes two different episodes collide",
					tc.in, got, tc.want)
			}
		})
	}
}

// TestIsVariationSelector pins isVariationSelector, the subset of the runes
// textsafe.DrawsNothing names that trimTitle keeps at a title's right edge with
// the rune it modifies (#420). The rows are the ones internal/textsafe's
// TestDrawsNothing asks textsafe.DrawsNothing of, so the two predicates are
// held over one set of runes. See scenario 6 in the file header.
func TestIsVariationSelector(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		r           rune
		wantVariant bool
	}{
		// Each of textsafe.DrawsNothing's four clauses on its own.
		{name: "U+0020 SPACE, by unicode.IsSpace", r: 0x0020},
		{name: "U+00A0 NO-BREAK SPACE, by unicode.IsSpace", r: 0x00A0},
		{name: "U+200C ZERO WIDTH NON-JOINER, a kept joiner", r: 0x200C},
		{name: "U+200D ZERO WIDTH JOINER, a kept joiner", r: 0x200D},
		{name: "U+3164 HANGUL FILLER, an ignorable beyond Cf", r: 0x3164},
		{name: "U+034F COMBINING GRAPHEME JOINER, an ignorable beyond Cf", r: 0x034F},
		// Not default-ignorable, yet their glyph is empty by design, so a
		// title of nothing but one is as empty as a filler's (#451).
		{name: "U+2800 BRAILLE PATTERN BLANK, a blank glyph", r: 0x2800},
		{name: "U+1D159 MUSICAL SYMBOL NULL NOTEHEAD, a blank glyph", r: 0x1D159},
		// The variation selectors, in each of their three blocks: the only
		// runes isVariationSelector accepts.
		{name: "U+180B MONGOLIAN FREE VARIATION SELECTOR ONE", r: 0x180B, wantVariant: true},
		{name: "U+FE00 VARIATION SELECTOR-1", r: 0xFE00, wantVariant: true},
		{name: "U+FE0F VARIATION SELECTOR-16", r: 0xFE0F, wantVariant: true},
		{name: "U+E0100 VARIATION SELECTOR-17", r: 0xE0100, wantVariant: true},
		{name: "U+E01EF VARIATION SELECTOR-256", r: 0xE01EF, wantVariant: true},
		// Neighbours that must stay out.
		{name: "U+180E MONGOLIAN VOWEL SEPARATOR, category Cf between the selectors", r: 0x180E},
		{name: "U+FE10, just past the variation selectors", r: 0xFE10},
		{name: "U+E01F0, reserved ignorable just past the supplementary selectors", r: 0xE01F0},
		{name: "U+200B ZERO WIDTH SPACE, category Cf and dropped by the scrub instead", r: 0x200B},
		// The blank glyphs' neighbours draw dots and noteheads, and the Khitan
		// filler is left out on purpose: a combining mark a shaper draws as a
		// dotted circle when it stands alone (#451).
		{name: "U+2801 BRAILLE PATTERN DOTS-1, just past the braille blank", r: 0x2801},
		{name: "U+1D158 MUSICAL SYMBOL NOTEHEAD BLACK, just below the null notehead", r: 0x1D158},
		{name: "U+16FE4 KHITAN SMALL SCRIPT FILLER, deliberately not a blank glyph", r: 0x16FE4},
		{name: "U+2764 HEAVY BLACK HEART", r: 0x2764},
		{name: "a Latin letter", r: 'a'},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: isVariationSelector's returned bool.
			t.Parallel()

			if got := isVariationSelector(tc.r); got != tc.wantVariant {
				t.Errorf("isVariationSelector(%U) = %t, want %t — a true keeps the rune at a title's "+
					"right edge with the rune in front of it, so a miss trims an emoji to its text "+
					"form and a false catch shields a dangling separator", tc.r, got, tc.wantVariant)
			}
		})
	}
}

// TestClaimSeriesFolders pins which series folders a library root withholds as
// lookalikes and what it reports for them (#414). See scenario 5 in the file
// header.
func TestClaimSeriesFolders(t *testing.T) {
	t.Parallel()

	const (
		// fullwidthCapitalD is U+FF24, a compatibility variant of "D" that
		// draws visibly wider and that NFC deliberately does not fold.
		fullwidthCapitalD = string(rune(0xFF24))

		// composed is the series folder as most clients write it.
		composed = "Die Anf" + precomposedADiaeresis + "nge"
		// decomposed is the same name as a Mac writes it over SMB.
		decomposed = "Die Anfa" + combiningDiaeresis + "nge"

		// pilot and lies are paths below a series folder, relative to it, as
		// the scanner hands them in; lies sorts after pilot.
		pilot = "Season 01/01 - Pilot.mp4"
		lies  = "Season 01/02 - L" + precomposedADiaeresis + "gen.mp4"
	)

	// row builds the expected unmatched entry for the file below sits at in
	// folder, under the reason every row of this function carries. Its
	// Collision names folder as the claimant and group as the group: the
	// byte-smallest name in folder's rendering class, so the group does not
	// depend on map order (#458).
	row := func(group, folder, below string) Unmatched {
		return Unmatched{
			Path:      folder + "/" + below,
			Reason:    ReasonConfusableSeriesFolder,
			Collision: Collision{Group: group, Claimant: folder},
		}
	}

	tests := []struct {
		name string
		// folders is ClaimSeriesFolders' argument: each series folder name
		// mapped to the paths below it, relative to that folder.
		folders map[string][]string
		// wantWithheld is compared as a set, so its order is free; nil means
		// no folder is withheld.
		wantWithheld []string
		// wantUnmatched is in the exact order ClaimSeriesFolders must return:
		// sorted by path bytes, which is not the order of the folders map.
		wantUnmatched []Unmatched
	}{
		{
			// The #414 case: the decomposed spelling sorts first, since a
			// plain "a" is below the lead byte of "ä".
			name:          "a composed folder beside its decomposed twin",
			folders:       map[string][]string{composed: {pilot}, decomposed: {pilot}},
			wantWithheld:  []string{composed, decomposed},
			wantUnmatched: []Unmatched{row(decomposed, decomposed, pilot), row(decomposed, composed, pilot)},
		},
		{
			name: "a combining grapheme joiner before the diaeresis",
			folders: map[string][]string{
				composed: {pilot},
				"Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row("Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge",
					"Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge", pilot),
				row("Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge", composed, pilot),
			},
		},
		{
			name:         "a variation selector-16 appended",
			folders:      map[string][]string{composed: {pilot}, composed + variationSelector16: {pilot}},
			wantWithheld: []string{composed, composed + variationSelector16},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, composed+variationSelector16, pilot),
			},
		},
		{
			name: "a Mongolian free variation selector after the first word",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + mongolianFreeVariationSelector1 + " Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + mongolianFreeVariationSelector1 + " Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die"+mongolianFreeVariationSelector1+" Anf"+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Read as a space rather than dropped, so this is "Die Anfänge"
			// and not "DieAnfänge".
			name: "a Hangul filler standing in for the space",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die"+hangulFiller+"Anf"+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Both folders parse to the title "Die Anfänge", the blank trimmed
			// off its edge (#451); left uncompared they would be two tiles
			// under one title.
			name: "a braille pattern blank appended",
			folders: map[string][]string{
				composed:                       {pilot},
				composed + braillePatternBlank: {pilot},
			},
			wantWithheld: []string{composed, composed + braillePatternBlank},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, composed+braillePatternBlank, pilot),
			},
		},
		{
			// A tab sorts below a space, so the twin's rows come first and the
			// twin is the group.
			name: "a tab standing in for the space",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + controlTab + "Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + controlTab + "Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row("Die"+controlTab+"Anf"+precomposedADiaeresis+"nge", "Die"+controlTab+"Anf"+precomposedADiaeresis+"nge", pilot),
				row("Die"+controlTab+"Anf"+precomposedADiaeresis+"nge", composed, pilot),
			},
		},
		{
			// The twin's rows sort first, but the plain name is the shorter
			// one and so the group: the group is the smallest name, not the
			// owner of the first row.
			name:          "a trailing space",
			folders:       map[string][]string{composed: {pilot}, composed + " ": {pilot}},
			wantWithheld:  []string{composed, composed + " "},
			wantUnmatched: []Unmatched{row(composed, composed+" ", pilot), row(composed, composed, pilot)},
		},
		{
			name: "a zero-width space inside a word",
			folders: map[string][]string{
				composed: {pilot},
				"Die Anf" + formatZeroWidthSpace + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die Anf" + formatZeroWidthSpace + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die Anf"+formatZeroWidthSpace+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Three spellings of one name are one group, all withheld, while
			// the unrelated folder beside them stays out. The composed
			// folder's files are listed out of order and the trailing-space
			// twin's sort between the other two folders' ("Die Anfänge /"
			// is below "Die Anfänge/"), so only a sort across folders
			// produces this order. Every one of the three folders' files
			// carries ReasonConfusableSeriesFolder, so that reason may name no
			// count of lookalikes — it once said "two series folders" — which
			// scanner's TestLookalikeReasonsHoldForAnyClaimantCount pins (#475).
			name: "a three-way group beside an unrelated folder",
			folders: map[string][]string{
				composed:       {lies, pilot},
				decomposed:     {pilot},
				composed + " ": {pilot},
				"Dark":         {pilot},
			},
			wantWithheld: []string{composed, composed + " ", decomposed},
			wantUnmatched: []Unmatched{
				row(decomposed, decomposed, pilot),
				row(decomposed, composed+" ", pilot),
				row(decomposed, composed, pilot),
				row(decomposed, composed, lies),
			},
		},
		{
			// Two groups in one root, each named by its own smallest member,
			// so the scanner can tell the claimants of one from the other's.
			name: "two rendering classes in one root",
			folders: map[string][]string{
				composed:     {pilot},
				decomposed:   {pilot},
				"Dark":       {pilot},
				"Dark" + " ": {pilot},
			},
			wantWithheld: []string{composed, decomposed, "Dark", "Dark "},
			wantUnmatched: []Unmatched{
				row("Dark", "Dark ", pilot),
				row("Dark", "Dark", pilot),
				row(decomposed, decomposed, pilot),
				row(decomposed, composed, pilot),
			},
		},
		{
			// The scanner never builds an empty entry — a folder enters its
			// map only through a file below it — so this pins the function's
			// own contract: a name handed in is compared and withheld whether
			// or not anything sits below it, and contributes no row. It still
			// counts toward the group, which it names.
			name:          "a twin with no files below it",
			folders:       map[string][]string{composed: {pilot}, decomposed: {}},
			wantWithheld:  []string{composed, decomposed},
			wantUnmatched: []Unmatched{row(decomposed, composed, pilot)},
		},
		{
			// Case is drawn on screen, so the two are told apart.
			name:    "folders differing only in case",
			folders: map[string][]string{composed: {pilot}, "die anf" + precomposedADiaeresis + "nge": {pilot}},
		},
		{
			// Series folders take no script rule (#503): both of these can be
			// indexed, so the Cyrillic-spliced name is not withheld as a
			// script twin of "Dark".
			name:    "a Cyrillic homoglyph",
			folders: map[string][]string{"Dark": {pilot}, "D" + cyrillicSmallA + "rk": {pilot}},
		},
		{
			// A name spliced from two scripts with no twin beside it is not
			// withheld for its mix alone (#503).
			name:    "a lone name spliced from two scripts",
			folders: map[string][]string{"Dark": {pilot}, "Ein F" + cyrillicSmallA + "ll": {pilot}},
		},
		{
			// cyrillicCap is wholly Cyrillic and draws like "Cap" letter for
			// letter. A mixed-script library may hold both series, so neither
			// is withheld (#503).
			name:    "a whole name spelled in another script",
			folders: map[string][]string{"Cap": {pilot}, cyrillicCap: {pilot}},
		},
		{
			name:    "fullwidth letters",
			folders: map[string][]string{"Dark": {pilot}, fullwidthCapitalD + "ark": {pilot}},
		},
		{
			name:    "a single folder",
			folders: map[string][]string{composed: {pilot, lies}},
		},
		{
			name:    "an empty map",
			folders: map[string][]string{},
		},
		{
			name:    "a nil map",
			folders: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the withheld map is nil, the withheld
			// set's keys, and the unmatched rows' Path, Reason, Collision and
			// order.
			t.Parallel()

			withheld, unmatched := ClaimSeriesFolders(tc.folders)

			// Nil exactly when nothing collides: a root with no lookalike pair,
			// which is nearly every root, then costs the scanner no map per scan,
			// while a collision always hands it a set to look the folders up in.
			if wantNil := len(tc.wantWithheld) == 0; (withheld == nil) != wantNil {
				t.Errorf("withheld == nil is %t, want %t — nothing colliding returns a nil map, and "+
					"a collision returns a non-nil one", withheld == nil, wantNil)
			}

			gotWithheld := slices.Sorted(maps.Keys(withheld))
			wantWithheld := slices.Sorted(slices.Values(tc.wantWithheld))
			if !slices.Equal(gotWithheld, wantWithheld) {
				t.Errorf("withheld = %q, want %q — a lookalike left out lets both spellings be indexed "+
					"as two series, and a distinct folder caught withholds a whole series for nothing",
					gotWithheld, wantWithheld)
			}

			if !slices.Equal(unmatched, tc.wantUnmatched) {
				t.Errorf("unmatched = %q, want %q — every file below a withheld folder must be reported "+
					"once under its unescaped root-relative path, sorted by path, and nothing else, "+
					"each naming its folder as the claimant and its class's smallest name as the "+
					"group (#458)", unmatched, tc.wantUnmatched)
			}
		})
	}
}

// TestScriptTwinCollision pins when an episode slot's winner has a claimant
// whose title differs from its own only by letters of another script (#439).
// See scenario 7 in the file header.
func TestScriptTwinCollision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files []string
		want  bool
	}{
		{
			// The doubled space sorts the Cyrillic spelling first in resolve;
			// here the Latin one is named winner, and the twin still counts.
			name:  "the issue's pair",
			files: []string{"02 - Lügen.mp4", "02  Lüg" + cyrillicSmallIe + "n.mp4"},
			want:  true,
		},
		{
			name:  "a twin beside a third plainly different claimant",
			files: []string{"01 - Dark.mp4", "01 - Pilot.mp4", "01 - " + cyrillicCapitalDe + "ark.mp4"},
			want:  true,
		},
		{
			name:  "the Cyrillic spelling as the winner",
			files: []string{"01 - " + cyrillicCapitalDe + "ark.mp4", "01 - Pilot.mp4", "01 - Dark.mp4"},
			want:  true,
		},
		{
			// Only the winner's twins count, as with confusableCollision: the
			// app shows "Pilot" for the slot, which nothing else resembles.
			name:  "a twin pair behind a plain winner",
			files: []string{"01 - Pilot.mp4", "01 - Dark.mp4", "01 - " + cyrillicCapitalDe + "ark.mp4"},
			want:  false,
		},
		{
			// Two copies of one path carry one title, so the equal-title guard
			// answers before the set-aside by value is ever reached; the row
			// pins that guard, since no title can tell the copies apart.
			name:  "the same file twice",
			files: []string{"01 - Dark.mp4", "01 - Dark.mp4"},
			want:  false,
		},
		{
			// Equal titles are confusableCollision's to catch; this rule
			// answers only for titles that differ.
			name:  "one title under two extensions",
			files: []string{"01 - Dark.mkv", "01 - Dark.mp4"},
			want:  false,
		},
		{
			name:  "a same-script difference",
			files: []string{"02 - Lugen.mp4", "02 - Lügen.mp4"},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: scriptTwinCollision's returned bool, with
			// the first file the winner.
			t.Parallel()

			files := seasonFilesFor(t, tc.files...)
			if got := scriptTwinCollision(files[0], files); got != tc.want {
				t.Errorf("scriptTwinCollision(%q, %q) = %t, want %t — a true withholds the episode "+
					"slot and reports every claimant, so a wrong answer either indexes a title spelled "+
					"in another script or hides a real episode", files[0].name, tc.files, got, tc.want)
			}
		})
	}
}

// TestClaimSeasonFoldersScriptChecks pins when claimSeasonFolders withholds a
// season number because its titled winner's title has a script twin among the
// other claimants' titles, or mixes scripts on its own (#502). See scenario 8
// in the file header.
func TestClaimSeasonFoldersScriptChecks(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicWoina is "Война" wholly in Cyrillic — U+0412 CAPITAL VE,
		// cyrillicSmallO, U+0439 SMALL SHORT I, cyrillicSmallEn and
		// cyrillicSmallA: one script, under a Latin season word.
		cyrillicWoina = string(rune(0x0412)) + cyrillicSmallO + string(rune(0x0439)) +
			cyrillicSmallEn + cyrillicSmallA
		// japaneseTitle is hanCat (Han), hiraganaNo (Hiragana) and katakanaNe
		// (Katakana) with a Latin " TV": a combination UTS #39's Highly
		// Restrictive level allows.
		japaneseTitle = hanCat + hiraganaNo + katakanaNe + " TV"
	)

	tests := []struct {
		name  string
		paths []string
		want  bool
	}{
		{
			// The pair confusableCollision does not count, since the names
			// do not render alike; their titles differ only by a letter of
			// another script.
			name: "two titles differing only by a Cyrillic homoglyph",
			paths: []string{
				"Season 01 - Der Wald/01 - Der Wald.mp4",
				"Season 01 - Der W" + cyrillicSmallA + "ld/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// The season words differ, so only the titles line up.
			name: "a Latin title in a Season folder beside its Cyrillic twin in a Staffel folder",
			paths: []string{
				"Season 01 - Cap/01 - Der Wald.mp4",
				"Staffel 01 - " + cyrillicCap + "/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// No pairing catches a winner of another length; its own title
			// mixing Latin and Cyrillic is reason enough.
			name: "a winning title mixing Latin and Cyrillic beside another title",
			paths: []string{
				"Season 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Der Wald.mp4",
				"Staffel 01 - Andere/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// A lone claimant has no rival, and its title is in one script.
			name:  "a lone folder with a Cyrillic title",
			paths: []string{"Season 01 - " + cyrillicWoina + "/01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// The untitled folder wins on the plain-form rule and has no title
			// for either check to read.
			name: "an untitled winner beside a folder titled in Cyrillic",
			paths: []string{
				"Season 01 - " + cyrillicCap + "/01 - Die Nacht.mp4",
				"Season 01/01 - Der Wald.mp4",
			},
			want: false,
		},
		{
			// Japanese mixes its scripts as a matter of course, and the
			// rival's title is another title altogether.
			name: "a Japanese-titled winner beside a different Latin title",
			paths: []string{
				"Season 01 - " + japaneseTitle + "/01 - Der Wald.mp4",
				"Staffel 01 - Andere/01 - Die Nacht.mp4",
			},
			want: false,
		},
		{
			// The attacker's direction: the Cyrillic spelling sits in the
			// Season folder, so it is the one beatsClaim picks on bytes, and
			// its rival's title is still its script twin.
			name: "a Cyrillic twin in a Season folder winning on bytes beside its Latin spelling",
			paths: []string{
				"Season 01 - " + cyrillicCap + "/01 - Der Wald.mp4",
				"Staffel 01 - Cap/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// Only the winner's title is asked whether it mixes scripts; a
			// loser's mixed title leaves the winner's claim undisputed.
			name: "a single-script winner beside a loser whose title mixes Latin and Cyrillic",
			paths: []string{
				"Season 01 - Andere/01 - Der Wald.mp4",
				"Staffel 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Die Nacht.mp4",
			},
			want: false,
		},
		{
			// Only twins of the winner's title count: a twin pair that both
			// lost to a third, unrelated title changes nothing about who owns
			// the number.
			name: "two losers that are script twins of each other but not of the winner",
			paths: []string{
				"Season 01 - Andere/01 - Der Wald.mp4",
				"Staffel 01 - Cap/01 - Die Nacht.mp4",
				"Staffel 01 - " + cyrillicCap + "/02 - Der Fluss.mp4",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: seasonClaim.confusable of claims[1], and
			// that season 1 is claimed at all.
			t.Parallel()

			claims := claimSeasonFolders(slices.Sorted(slices.Values(tc.paths)), false, nil)

			claim, ok := claims[1]
			if !ok {
				t.Fatalf("claimSeasonFolders(%q) claimed no season 1 — every path here sits in a "+
					"season 1 folder", tc.paths)
			}
			if claim.confusable != tc.want {
				t.Errorf("claimSeasonFolders(%q)[1].confusable = %t, want %t (winner %q) — a true "+
					"withholds the season, so a wrong answer either hands the number to a title "+
					"spelled across scripts or hides a real season", tc.paths, claim.confusable, tc.want,
					claim.folderName)
			}
		})
	}
}
