// Tests for the shapes internal/naming.ParseSeries accepts and the ones it
// declines: the series title, the season folder, the path below it, and the
// filename it reads an episode number off. The numbering rules those numbers
// then go through are numbering_test.go's subject.
//
// Every case here is one series built from string literals, because that is what
// ParseSeries takes — a folder name and the paths below it, in any order. The
// tables are deliberately one-file-per-case wherever the case is about a single
// shape: a folder that is or is not a season needs exactly one file below it to
// answer, and a series with one file makes the expected result small enough to
// read at a glance.
//
// The reasons are asserted as the exported constants rather than as their text.
// They are API surface — persisted in unmatched_file.reason and served through
// the contract's UnmatchedFile schema — so a test that spelled them out again
// would pass while the wrong one was reported, and fail when the wording was
// improved.
//
// Scenarios:
//  1. a series takes its title and year from its own folder name, scrubbed of
//     the control and bidi-formatting characters a folder name can carry —
//     checks: ParsedSeries.FolderName, ParsedSeries.Title, ParsedSeries.Year,
//     including for the two fallbacks a folder that parses to nothing takes,
//     for the non-control whitespace the second of those fallbacks marks one
//     for one, the same as a tab — a no-break space, a line separator, an
//     ideographic space, a bare ASCII space (#386) — and for the two kept
//     zero-width joiners (#342, #382), which no scrub removes: a folder named
//     in one alone comes out of the first fallback non-empty but rendering as
//     nothing, so it reaches the marking fallback and is titled U+FFFD, a
//     folder that is one beside a bracketed year keeps the year in the title
//     rather than lifting it into Year and rendering as nothing, and a folder
//     that puts one between two letters keeps it as the content it is, because
//     what decides the fallback is whether anything renders and not whether a
//     joiner is there; and for the default-ignorables outside category Cf
//     (#420) — a folder of two Hangul fillers, of one choseong filler, of a
//     variation selector-16, or of a filler, a space and a joiner, each marked
//     one U+FFFD per rune, beside a heart with its emoji selector, which is a
//     title and keeps the selector; and for the blank glyphs that are not
//     default-ignorable at all (#451) — a folder of a braille pattern blank,
//     or of a musical null notehead beside one, each marked one U+FFFD per
//     rune; and a folder carrying a prepended
//     concatenation mark, or named in one alone, which keeps it as a title
//     rather than dropping it or marking it (#421)
//  2. a series folder that is not a single directory below the root is refused
//     outright — checks: ParsedSeries.FolderName, ParsedSeries.Seasons,
//     Unmatched.Reason and Unmatched.Path for every path handed in, and that
//     the report comes back empty when no path was handed in at all
//  3. the folder names read as a season, and the ones declined — checks:
//     ParsedSeason.Number, ParsedSeason.FolderName, ParsedSeason.Title, and
//     Unmatched.Reason for the declined ones, including a season title carrying
//     a control or bidi-formatting character at the boundary the title is
//     trimmed from, a season title of nothing but a kept zero-width joiner,
//     which is nil the same as one of nothing but an override, one of two
//     joiners either side of a whitespace control, which collapses to the same
//     nothing, one that puts a joiner between two letters, which is a
//     title like any other (#382), one where a joiner stands at either end
//     of the title, which is trimmed off with the separators it would
//     otherwise shield from the trim (#387), one where a no-break space
//     stands in the joiner's place, which this site's collapse-before-trim
//     order already answered the same way and which is pinned here so that
//     order cannot change unnoticed (#391), and a season title separated
//     from its number by a dot or underscore, which is repaired to spaces
//     the same way an episode title's is, including when a real space or
//     dash separator precedes a dotted remainder and has to be trimmed off
//     first so normalizeSeparators' "already spaced" guard is not fooled by
//     it, the other side of that guard, where a space the title itself
//     carries past the trim keeps the dot the household typed, and the
//     shape the same reordering hands to textsafe.VisiblyEmpty rather than to the
//     trim — a joiner shielded at either end by a no-break space (#391,
//     #392) — and the other boundary the same widening reaches, between the
//     season word and its digits, where a space of any kind is skipped the
//     way an ASCII one is: one whitespace rune per class (a no-break space,
//     an ideographic space, a tab), one behind an ASCII separator and one in
//     front of one, two of them in a row, and the declines that bound it — a
//     word whose whitespace runs out before any digit does, whether the outer
//     trim or this one is what consumes it, and a zero-width space, which
//     renders as a blank but is no unicode.IsSpace and so keeps the word and
//     its number from meeting the same way a directional override does (#395);
//     and a season title of nothing but a Hangul filler, which is nil, and one
//     with a filler between the separators and the words, which is trimmed off
//     with them (#420)
//  4. a file that is not exactly one season folder below the series — checks:
//     Unmatched.Reason, Unmatched.Path relative to the library root
//  5. a path that is not below the library root — checks: Unmatched.Reason,
//     Unmatched.Path being empty
//  6. a path is read from its cleaned form — checks: ParsedEpisode.Path
//  7. the leading digits that are an episode number and the ones that are not —
//     checks: ParsedEpisode.EpisodeNumber, Unmatched.Reason
//  8. an episode title is what follows the digits, tidied the way a film's is
//     and scrubbed the same way, including a title of nothing but a kept
//     zero-width joiner, which is empty the same as one of nothing but an
//     override (#382), and one where a joiner stands at either end of the
//     title — beside the separators the number left dangling, interleaved
//     with them, or directly next to a letter — which is trimmed off with
//     those separators rather than shielding them from the trim, so the name
//     answers the same as it does with an override in the joiner's place
//     (#387), and one where a no-break, ideographic space or tab stands
//     between the number and its separator or after a trailing one, which is
//     trimmed the same way rather than shielding the separator, whether the
//     scrub kept it by default or by its carve-out for a whitespace control
//     (#391), and one where a Hangul filler is all that follows the number,
//     which is empty, or stands between the number's separators and the
//     words, which is trimmed off with them (#420), and a prepended
//     concatenation mark inside the title or as all that follows the number,
//     which is kept, beside an interlinear annotation anchor, which is still
//     dropped (#421), and a rune that draws nothing — a Hangul filler, a
//     variation selector, a braille blank — trailing the real extension,
//     which is charged nothing so the extension still comes off, while a
//     no-break space after it keeps the suffix spaced (#452) — checks:
//     ParsedEpisode.Title, ParsedEpisode.EpisodeNumber
//  9. a whole series comes back as a tree keyed by path — checks: every field of
//     ParsedSeries, ParsedSeason and ParsedEpisode, plus Unmatched
//  10. IsSeasonFolder says whether a folder name reads as a word-form season
//     folder, as ParseSeries reads one — checks: its answer, true for Season
//     01, a German folder with a title, the word in capitals and the German
//     word padded to three digits (Staffel 001), false for
//     the number first (1 Season, 01 Season), a word that is no season word,
//     the empty name, and the bare form (04 - The Final Case), which only the
//     per-library opt-in reads as a season (ADR 0020)
//
// Out of scope:
//   - The numbering rules, the anchor chain, duplicates and ordering, which are
//     numbering_test.go's.
//   - ParseMovie and the title rules it shares with this half, in naming_test.go.
package naming_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestParseSeriesTitle checks what a series folder name on its own yields. No
// files are handed in, because the title is read off the folder and nothing
// below it can change the answer.
func TestParseSeriesTitle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		folder     string
		wantFolder string
		want       string
		year       *int
	}{
		{
			name:       "a folder carrying a bracketed year",
			folder:     "Tatort (1970)",
			wantFolder: "Tatort (1970)",
			want:       "Tatort",
			year:       new(1970),
		},
		{
			name:       "a folder carrying a year in square brackets",
			folder:     "Der Tatortreiniger [2011]",
			wantFolder: "Der Tatortreiniger [2011]",
			want:       "Der Tatortreiniger",
			year:       new(2011),
		},
		{
			name:       "a folder with no year at all",
			folder:     "Dark",
			wantFolder: "Dark",
			want:       "Dark",
			year:       nil,
		},
		{
			name:       "a dotted folder name, whose separator is the dot",
			folder:     "Die.Sendung.mit.der.Maus",
			wantFolder: "Die.Sendung.mit.der.Maus",
			want:       "Die Sendung mit der Maus",
			year:       nil,
		},
		{
			// The same accepted cost the film half pays: an abbreviation
			// written without spaces cannot be told from a dotted title.
			name:       "an abbreviation written with dots and no spaces",
			folder:     "S.W.A.T.",
			wantFolder: "S.W.A.T.",
			want:       "S W A T",
			year:       nil,
		},
		{
			name:       "a series whose title is a number",
			folder:     "24",
			wantFolder: "24",
			want:       "24",
			year:       nil,
		},
		{
			name:       "a series whose title ends in a year-shaped number",
			folder:     "Babylon 5 (1993)",
			wantFolder: "Babylon 5 (1993)",
			want:       "Babylon 5",
			year:       new(1993),
		},
		{
			// A series always has a folder to show, so a name that tidies away
			// to nothing keeps the folder verbatim rather than being indexed
			// under a blank that would sort first and render as a nameless tile.
			name:       "a folder named in dots alone, which parses to nothing",
			folder:     "...",
			wantFolder: "...",
			want:       "...",
			year:       nil,
		},
		{
			name:       "a folder named in dashes alone",
			folder:     "---",
			wantFolder: "---",
			want:       "---",
			year:       nil,
		},
		{
			// A series folder is named by whoever can write to the shared
			// drive, and a directional override in the name reorders the
			// title wherever it is rendered. It comes out of the title the
			// index stores — and stays in FolderName, which is the directory
			// as it is on disk and what a person has to find to rename it.
			name:       "a folder whose title carries a directional override",
			folder:     "Dark" + bidiOverride + " (2017)",
			wantFolder: "Dark" + bidiOverride + " (2017)",
			want:       "Dark",
			year:       new(2017),
		},
		{
			name:       "a folder whose title carries a C0 control character",
			folder:     "Tatort" + controlStartOfHeading + " (1970)",
			wantFolder: "Tatort" + controlStartOfHeading + " (1970)",
			want:       "Tatort",
			year:       new(1970),
		},
		{
			// The fallback is scrubbed too. This name tidies away to nothing
			// the way "---" does, and falling back to it verbatim would put
			// the override straight into the title — through the one path
			// that exists precisely so a series is never indexed under a
			// blank.
			name:       "a folder of separators around a directional override",
			folder:     "--" + bidiOverride + "--",
			wantFolder: "--" + bidiOverride + "--",
			want:       "----",
			year:       nil,
		},
		{
			// The end of that fallback chain: nothing is left to scrub, but the
			// override itself is still marked rather than kept, because an
			// unterminated one reorders whatever renders after the title, not
			// just the title's own now-empty text.
			name:       "a folder named in directional overrides alone",
			folder:     bidiOverride + bidiOverride,
			wantFolder: bidiOverride + bidiOverride,
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			// A tab is left alone by the scrub itself — dropping it would weld
			// two words together — but a folder of nothing else still has to
			// collapse to nothing through strings.Fields the way any run of
			// whitespace does, which routes it to the same marked fallback as
			// the case above rather than an indexed title of raw tabs.
			name:       "a folder named in whitespace control characters alone",
			folder:     controlTab + controlTab,
			wantFolder: controlTab + controlTab,
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			// The same fallback, reached by a space rather than by a control
			// character. U+00A0 is unicode.IsSpace, so strings.Fields empties
			// the folder the way the tabs above do and the marking fallback is
			// the one that answers — and it is neither a control character nor
			// category Cf, so until #386 it came back exactly as it was
			// written: a blank tile, the very thing this chain of fallbacks
			// exists to avoid. It is marked now because with nothing beside it
			// there is nothing for a space to keep apart.
			name:       "a folder named in a no-break space alone",
			folder:     noBreakSpace,
			wantFolder: noBreakSpace,
			want:       replacementChar,
			year:       nil,
		},
		{
			// One Unicode category further out than the case above — Zl rather
			// than Zs — and the rune textsafe.StripControlAndBidi's own doc names as
			// needing no carve-out of its own, because unicode.IsSpace already
			// covers it everywhere a title is built. This is that claim asserted
			// through the one path where nothing else survives to be the title,
			// and where "covered by the whitespace rules" cannot mean collapsed:
			// the collapse leaves an empty folder, so it is neither control nor
			// Cf and was handed back as written until #386, and is marked now
			// for the same reason the no-break space above is.
			name:       "a folder named in a line separator alone",
			folder:     lineSeparator,
			wantFolder: lineSeparator,
			want:       replacementChar,
			year:       nil,
		},
		{
			// The plainest shape of all, and the one easiest to leave out of a
			// rule written about exotic spaces: path.Clean(" ") == " ", so
			// cleanSegment admits a folder named in a single ASCII space and
			// every fallback above runs on it. This is the character
			// strings.Fields collapses between words everywhere else in the
			// package — here there are no words, so it is marked (#386).
			name:       "a folder named in a bare space alone",
			folder:     " ",
			wantFolder: " ",
			want:       replacementChar,
			year:       nil,
		},
		{
			// Zs like the no-break space, and outside Latin-1: the marking asks
			// unicode.IsSpace rather than carrying a literal list of the spaces
			// that sit low in the code space, and a list is what this row would
			// catch being written (#386).
			name:       "a folder named in an ideographic space alone",
			folder:     ideographicSpace,
			wantFolder: ideographicSpace,
			want:       replacementChar,
			year:       nil,
		},
		{
			// One mark per rune, across two different whitespace runes: the
			// marking is a predicate applied rune by rune, not a rule about
			// what a whole folder of spaces collapses to, so two spaces of two
			// kinds come back as two marks rather than as one.
			name:       "a folder named in a no-break space and a bare space",
			folder:     noBreakSpace + " ",
			wantFolder: noBreakSpace + " ",
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			// The two kept joiners survive both scrubbing fallbacks by design:
			// textsafe.StripControlAndBidi carves them out of its Cf removal — one of
			// two carve-outs, beside the prepended concatenation marks (#421) —
			// because they are real content in the scripts that rely on them,
			// and strings.Fields does not treat them as whitespace.
			// parseTitleAndYear refuses a title that renders as nothing
			// (#342), and the folder-name fallback hands on what still
			// renders as nothing (#382), so this folder reaches the marking
			// fallback — the same end of the chain as the overrides above —
			// and is titled U+FFFD. Nothing is corrupted by that: there is
			// no letter here for the joiner to join, and the tile that used
			// to be pinned here as invisible now draws as something.
			name:       "a folder named in a zero-width joiner alone",
			folder:     zeroWidthJoiner,
			wantFolder: zeroWidthJoiner,
			want:       replacementChar,
			year:       nil,
		},
		{
			// Both halves of the carve-out take the same path: a check that
			// only knew U+200D would pass the row above and still index a
			// folder named in U+200C under an invisible title.
			name:       "a folder named in a zero-width non-joiner alone",
			folder:     zeroWidthNonJoiner,
			wantFolder: zeroWidthNonJoiner,
			want:       replacementChar,
			year:       nil,
		},
		{
			// The scrub drops the override and keeps the joiner, so both
			// scrubbing fallbacks come back rendering as nothing, and one
			// pass over the folder marks the two of them alike — the joiner
			// is not carved out of the marking by its neighbourhood any more
			// than by its own value.
			name:       "a folder that is a zero-width joiner beside a directional override",
			folder:     zeroWidthJoiner + bidiOverride,
			wantFolder: zeroWidthJoiner + bidiOverride,
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			// What reaches the second fallback's test is "joiner space
			// joiner" — non-empty, and not only joiners — which is why that
			// test asks textsafe.VisiblyEmpty rather than == "". The space between the
			// two marks is marked too rather than left standing: it is as
			// invisible on its own as they are, and a title of two marks with a
			// blank wedged between them is not what the fallback owes a
			// household (#386).
			name:       "a folder named in two zero-width joiners with a space between them",
			folder:     zeroWidthJoiner + " " + zeroWidthNonJoiner,
			wantFolder: zeroWidthJoiner + " " + zeroWidthNonJoiner,
			want:       replacementChar + replacementChar + replacementChar,
			year:       nil,
		},
		{
			// The other half of #342 on this side: a bracketed year is only
			// lifted out when something that renders survives it, and a kept
			// joiner counts for as little there as a separator does. So the
			// year is declined and stays in the title, exactly as it does for
			// a folder named "(1982)" alone, and Year stays nil.
			//
			// Before that rule was measured by what renders, this folder came
			// back titled with the bare joiner and carrying Year 1982: an
			// invisible title beside a year the folder really did have in it,
			// with nothing left to render it as. Unlike the joiner-only rows
			// above, this one never needs the marking fallback — "(1982)" is
			// a title a client can draw — which is the point of pinning the
			// two shapes together, and #387 finishes that pinning: the joiner
			// now comes off with the leading space the same way any dangling
			// separator does, so the two folders are stored under one title
			// rather than under two that render identically. The folder name
			// itself is untouched by that, as it is by every title rule — it
			// is the key a household renames on disk.
			name:       "a folder that is a zero-width joiner beside a bracketed year",
			folder:     zeroWidthJoiner + " (1982)",
			wantFolder: zeroWidthJoiner + " (1982)",
			want:       "(1982)",
			year:       nil,
		},
		{
			// The guard the rows above are only safe behind: what sends a
			// folder down the fallback chain is that nothing renders, never
			// that a joiner is in the name. Here a letter sits either side of
			// one — which is how Persian and several Indic scripts write a
			// word — so parseTitleAndYear yields a title, neither fallback
			// runs, and the joiner is stored as the content it is. A test that
			// asked "is there a joiner in this" rather than "is this nothing
			// but joiners" would pass every row above and index this series
			// under two marks and a corrupted word.
			name:       "a folder whose title is a zero-width joiner between two letters",
			folder:     "Der" + zeroWidthJoiner + "Wald",
			wantFolder: "Der" + zeroWidthJoiner + "Wald",
			want:       "Der" + zeroWidthJoiner + "Wald",
			year:       nil,
		},
		{
			// The #420 shape on the series side. A Hangul filler is a letter by
			// category, so neither scrub removes it and strings.Fields does not
			// collapse it: the folder-name fallback used to hand the two fillers
			// back as the title, a blank tile. textsafe.VisiblyEmpty discounts them now,
			// so the folder reaches the marking fallback, which marks each one.
			name:       "a folder named in two Hangul fillers",
			folder:     hangulFiller + halfwidthHangulFiller,
			wantFolder: hangulFiller + halfwidthHangulFiller,
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			name:       "a folder named in a Hangul choseong filler alone",
			folder:     hangulChoseongFiller,
			wantFolder: hangulChoseongFiller,
			want:       replacementChar,
			year:       nil,
		},
		{
			// A variation selector with nothing to select is as invisible as a
			// filler, and the marking has to know it too, or the folder passes
			// the guard and comes back from the marking still a blank.
			name:       "a folder named in a variation selector-16 alone",
			folder:     variationSelector16,
			wantFolder: variationSelector16,
			want:       replacementChar,
			year:       nil,
		},
		{
			// Three classes textsafe.DrawsNothing names in one folder — a filler, a
			// space and a joiner — and one mark per rune, the space included.
			name:       "a folder named in a Hangul filler, a space and a zero-width joiner",
			folder:     hangulFiller + " " + zeroWidthJoiner,
			wantFolder: hangulFiller + " " + zeroWidthJoiner,
			want:       replacementChar + replacementChar + replacementChar,
			year:       nil,
		},
		{
			// The #451 shape on the series side. A braille pattern blank is a
			// symbol by category and not default-ignorable, so neither scrub nor
			// strings.Fields takes it, and the folder-name fallback handed it
			// back as the title, a blank tile; drawn as a blank, it has to be
			// discounted and marked the way a filler is.
			name:       "a folder named in a braille pattern blank alone",
			folder:     braillePatternBlank,
			wantFolder: braillePatternBlank,
			want:       replacementChar,
			year:       nil,
		},
		{
			// Both blank glyphs side by side, one outside the Basic
			// Multilingual Plane: one mark per rune, so neither may be left
			// standing as the blank it draws.
			name:       "a folder named in a musical null notehead and a braille pattern blank",
			folder:     musicalNullNotehead + braillePatternBlank,
			wantFolder: musicalNullNotehead + braillePatternBlank,
			want:       replacementChar + replacementChar,
			year:       nil,
		},
		{
			// The guard the six rows above stand behind: the heart renders, so
			// parseTitleAndYear yields a title, no fallback runs, and the
			// selector after the heart is kept as the emoji form it chooses.
			name:       "a folder whose title ends in a heart and its emoji selector",
			folder:     "Herz " + heavyBlackHeart + variationSelector16,
			wantFolder: "Herz " + heavyBlackHeart + variationSelector16,
			want:       "Herz " + heavyBlackHeart + variationSelector16,
			year:       nil,
		},
		{
			// #421: the end of ayah is category Cf, but it draws, so the title
			// keeps it rather than storing a series the share never showed.
			name:       "a folder whose title carries an Arabic end of ayah",
			folder:     "Sura " + arabicEndOfAyah + "12",
			wantFolder: "Sura " + arabicEndOfAyah + "12",
			want:       "Sura " + arabicEndOfAyah + "12",
			year:       nil,
		},
		{
			// Before #421 the mark was dropped and this folder reached the
			// marking fallback, titled U+FFFD. It draws, so the first parse
			// already yields a title and no fallback runs.
			name:       "a folder named in an Arabic number sign alone",
			folder:     arabicNumberSign,
			wantFolder: arabicNumberSign,
			want:       arabicNumberSign,
			year:       nil,
		},
		{
			// The folder is cleaned before it becomes the prefix of every path
			// this package builds, so two spellings of one directory cannot
			// produce two series.
			name:       "a folder name that cleans to a single segment",
			folder:     "./Dark",
			wantFolder: "Dark",
			want:       "Dark",
			year:       nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeries.FolderName, ParsedSeries.Title,
			// ParsedSeries.Year, and that a series with no files below it yields
			// no seasons and no report entries.
			t.Parallel()

			series, unmatched := naming.ParseSeries(tc.folder, nil, false, naming.Override{})
			checkSeriesInvariants(t, nil, series, unmatched)

			if series.FolderName != tc.wantFolder {
				t.Errorf("ParsedSeries.FolderName = %q, want %q — the folder is the natural key and "+
					"is kept apart from the title so that a parsed title can change without "+
					"anything moving on disk", series.FolderName, tc.wantFolder)
			}
			if series.Title != tc.want {
				t.Errorf("ParsedSeries.Title = %q, want %q — it is the whole of what the index "+
					"knows about a series beyond its files", series.Title, tc.want)
			}
			if !equalPtr(series.Year, tc.year) {
				t.Errorf("ParsedSeries.Year = %s, want %s", showPtr(series.Year), showPtr(tc.year))
			}
			if len(series.Seasons) != 0 {
				t.Errorf("ParsedSeries.Seasons has %d entries, want none — an empty series folder "+
					"has no file to attribute a season to", len(series.Seasons))
			}
		})
	}
}

// TestParseSeriesFolderName checks what happens when the series folder itself is
// not a single directory below the series root. It is the prefix of every path
// ParseSeries builds, so validating it is what makes the containment promise a
// property of this package rather than an obligation on the scanner.
func TestParseSeriesFolderName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		folder string
	}{
		{
			name:   "an absolute path, which is what a mount point reaches",
			folder: "/mnt/nas/Serie",
		},
		{
			name:   "a path of two segments rather than the directory a series is",
			folder: "Serien/Tatort",
		},
		{
			name:   "a folder climbing out of the series root",
			folder: "../Tatort",
		},
		{
			name:   "the parent directory on its own",
			folder: "..",
		},
		{
			name:   "the root itself",
			folder: ".",
		},
		{
			name:   "the empty string, which is what an unset field reads as",
			folder: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeries.FolderName, ParsedSeries.Title,
			// ParsedSeries.Seasons, and Unmatched.Reason and Unmatched.Path for
			// every path handed in.
			t.Parallel()

			files := []string{
				"Season 01/01 - Der Wald.mp4",
				"Season 01/02 - Die Nacht.mp4",
			}

			series, unmatched := naming.ParseSeries(tc.folder, files, false, naming.Override{})
			checkSeriesInvariants(t, files, series, unmatched)

			if series.FolderName != "" || series.Title != "" || len(series.Seasons) != 0 {
				t.Errorf("ParseSeries(%q, …) = %+v, want an empty series — a folder that is not a "+
					"single directory below the root would prefix every path this package builds, "+
					"and one of them would then name a file outside the library", tc.folder, series)
			}

			// Every path below it is refused rather than dropped: the files are
			// perfectly ordinary, and the household has to be told that the
			// library root is what is wrong.
			checkUnmatched(t, unmatched, []naming.Unmatched{
				{Path: "", Reason: naming.ReasonPathNotRelative},
				{Path: "", Reason: naming.ReasonPathNotRelative},
			})
		})
	}

	// The refusal is per path handed in, not per call, so a refused folder with
	// nothing below it has nothing to report. Worth its own case because the
	// alternative is not an empty report but a report of one entry standing in
	// for a file nobody handed over — a line in the scan report naming no path,
	// which is exactly the kind of entry a household cannot act on.
	t.Run("a refused folder with no files below it reports nothing", func(t *testing.T) {
		// Attributes checked: ParsedSeries.FolderName, ParsedSeries.Title,
		// ParsedSeries.Seasons, and the length of the report.
		t.Parallel()

		series, unmatched := naming.ParseSeries("../Tatort", nil, false, naming.Override{})
		checkSeriesInvariants(t, nil, series, unmatched)

		if series.FolderName != "" || series.Title != "" || len(series.Seasons) != 0 {
			t.Errorf("ParseSeries(\"../Tatort\", nil, …) = %+v, want an empty series — a folder "+
				"climbing out of the root is refused whether or not anything was handed in "+
				"below it", series)
		}
		if len(unmatched) != 0 {
			t.Errorf("ParseSeries(\"../Tatort\", nil, …) reported %d unmatched files %v, want none "+
				"— the report has one entry per path handed in, and no path was",
				len(unmatched), unmatched)
		}
	})
}

// TestParseSeriesSeasonFolders checks the closed set of directory names that are
// read as a season. Each case puts one ordinary episode below the folder, so
// that the only thing deciding the answer is the folder name itself.
func TestParseSeriesSeasonFolders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		folder     string
		wantSeason bool
		wantNumber int
		wantTitle  *string
	}{
		{
			name:       "the English spelling",
			folder:     "Season 01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "the German spelling, which half this library uses",
			folder:     "Staffel 01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "the English spelling in capitals",
			folder:     "SEASON 01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "the German spelling with an underscore for a separator",
			folder:     "staffel_04",
			wantSeason: true,
			wantNumber: 4,
		},
		{
			name:       "no separator at all between the word and the number",
			folder:     "Season4",
			wantSeason: true,
			wantNumber: 4,
		},
		{
			name:       "a dot for a separator",
			folder:     "Season.4",
			wantSeason: true,
			wantNumber: 4,
		},
		{
			name:       "a dash for a separator",
			folder:     "Season-4",
			wantSeason: true,
			wantNumber: 4,
		},
		{
			// The word→digit counterpart of #391: numberSeparators held only
			// the ASCII space among whitespace, so a no-break space between
			// the word and its digits left cutLeadingDigits nothing to read and
			// the folder was declined as a season entirely (#395).
			name:       "a no-break space between the season word and its digits",
			folder:     "Staffel" + noBreakSpace + "01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "an ideographic space between the season word and its digits",
			folder:     "Staffel" + ideographicSpace + "01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "a control tab between the season word and its digits",
			folder:     "Staffel" + controlTab + "01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			// A whitespace rune composes with an ASCII separator in the same
			// trim pass, rather than merely substituting for one.
			name:       "a no-break space stacked with an ASCII separator",
			folder:     "Staffel -" + noBreakSpace + "01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			// The order the fix's own doc comment is written about, and not a
			// free mirror of the row above: there the ASCII separators come
			// first and only the last rune before the digits is exotic, which
			// a trim that merely swapped in a wider cutset would already
			// answer. Here the no-break space comes first and shields a dash
			// and a space behind it — the trim has to carry on past the rune
			// it just consumed, which is what "leaves cutLeadingDigits
			// nothing to read" meant when the narrow TrimLeft stopped dead at
			// the space with two perfectly ordinary separators still standing
			// in front of the digits (#395).
			name:       "a no-break space shielding an ASCII separator behind it",
			folder:     "Staffel" + noBreakSpace + "- 01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			// Two spaces of two classes in a row — Zs inside Latin-1 and Zs
			// outside it — so the trim is shown to be a repeated one over the
			// whole of what unicode.IsSpace answers for, rather than a single
			// rune stepped over before cutLeadingDigits is asked. A fix that
			// skipped one exotic space would pass every row above it and
			// decline this folder.
			name:       "two different whitespace runes between the season word and its digits",
			folder:     "Staffel" + noBreakSpace + ideographicSpace + "01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			// The folder is authoritative and 0 is a number. What season 0 does
			// not do is anchor the numbering chain, which numbering_test.go
			// covers.
			name:       "season zero, which is where the specials live",
			folder:     "Season 0",
			wantSeason: true,
			wantNumber: 0,
		},
		{
			name:       "padding, which is not part of the number",
			folder:     "Season 0001",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			// Padding is stripped before the run is measured, so a folder padded
			// past the digit bound is still the season it reads as.
			name:       "padding longer than a season number may be",
			folder:     "Staffel 00012",
			wantSeason: true,
			wantNumber: 12,
		},
		{
			name:       "the longest run of digits accepted",
			folder:     "Season 9999",
			wantSeason: true,
			wantNumber: 9999,
		},
		{
			name:       "leading whitespace on the directory name",
			folder:     " Season 01",
			wantSeason: true,
			wantNumber: 1,
		},
		{
			name:       "a folder carrying a title beyond its number",
			folder:     "Season 04 - The Final Cases",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("The Final Cases"),
		},
		{
			name:       "a German folder whose title is set off by an en dash",
			folder:     "Staffel 02 – Die zweite Staffel",
			wantSeason: true,
			wantNumber: 2,
			wantTitle:  new("Die zweite Staffel"),
		},
		{
			name:       "a folder whose title follows the number with only a space",
			folder:     "Season 10 Extra",
			wantSeason: true,
			wantNumber: 10,
			wantTitle:  new("Extra"),
		},
		{
			// The same tidy-up an episode title gets, so that this and the row
			// above are not spelled differently in one library (#392).
			name:       "a dotted title, whose dots become spaces",
			folder:     "Season.04.The.Final.Cases",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("The Final Cases"),
		},
		{
			name:       "an underscored title, whose underscores become spaces",
			folder:     "Staffel_02_Die_zweite_Staffel",
			wantSeason: true,
			wantNumber: 2,
			wantTitle:  new("Die zweite Staffel"),
		},
		{
			name:       "a dotted title of several words",
			folder:     "Season.04.Der.Wald.Teil.1",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der Wald Teil 1"),
		},
		{
			// The order-sensitive case (#392): the space around the dash has to
			// be trimmed off before normalizeSeparators asks whether the name
			// is "already spaced", or that space alone answers the question and
			// the dots past it are left exactly as they were typed — the same
			// hazard titleAfterNumber's own "trim first, collapse second" doc
			// names for an episode title.
			name:       "a dash-separated title whose text is itself dotted",
			folder:     "Season 01 - Die.Toten",
			wantSeason: true,
			wantNumber: 1,
			wantTitle:  new("Die Toten"),
		},
		{
			// The other side of that same guard, and the bound on the repair
			// the rows above pin (#392): they reach the dots only because the
			// trim took the one space in front of them away first, and this
			// title keeps a space of its own past that trim — so
			// normalizeSeparators declines the name, exactly as it declines
			// "Mr. Robot" in its own doc, and the dot stays the punctuation a
			// household meant rather than becoming a separator. Worth pinning
			// on this side rather than left to the film half: what #392
			// changed is which text that guard is asked about, so a repair
			// reaching one word too far here would store this season as "Mr
			// Robot" while every dotted row above still passed.
			name:       "a spaced title keeping a dot the household meant",
			folder:     "Season 04 - Mr. Robot",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Mr. Robot"),
		},
		{
			// The two fixes meeting at one name: a no-break space right
			// after the digits used to shield the dash behind it from
			// trimTitle's cutset (#391), which left normalizeSeparators
			// looking at a remainder that still had a space in it — the
			// dash's own — and declining to repair the dots past it. With
			// #391's widened cutset the no-break space is trimmed along
			// with the dash, so this site sees exactly what the plain
			// dash-separated row above sees, and repairs "Die.Toten" the
			// same way.
			name:       "a no-break space beside the separator, both fixes together",
			folder:     "Season 04 - " + noBreakSpace + "- Die.Toten",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Die Toten"),
		},
		{
			// Scrubbed before the title is trimmed rather than after. An
			// override sitting between the number and the separator that
			// follows it is not a separator itself, so a trim reaching it
			// first would stop dead and hand back a season title led by an
			// invisible character and the dash that was meant to go.
			name:       "a folder whose title is cut off from its number by a directional override",
			folder:     "Season 04" + bidiOverride + " - The Final Cases",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("The Final Cases"),
		},
		{
			name:       "a German folder with a C0 control character at that same boundary",
			folder:     "Staffel 02" + controlStartOfHeading + " – Die zweite Staffel",
			wantSeason: true,
			wantNumber: 2,
			wantTitle:  new("Die zweite Staffel"),
		},
		{
			// Nothing renders, so nothing is a title: this folder is the
			// plain form of season 5 rather than one carrying a name, which
			// is also what decides a contest between two folders for one
			// season number.
			name:       "a folder whose title is nothing but a directional override",
			folder:     "Season 05 - " + bidiOverride,
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// The same answer, measured the same way. The scrub keeps the
			// joiner, so what is left past the number is non-empty — but it
			// renders as nothing, and a folder whose title shows nothing is
			// the plain form of the season, not a sibling carrying a name.
			// Load-bearing for the contest between two folders over one
			// number, which numbering_test.go drives (#382).
			name:       "a folder whose title is nothing but a zero-width joiner",
			folder:     "Season 05 - " + zeroWidthJoiner,
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// "joiner space joiner" past the number: non-empty and not only
			// joiners, the shape that tells a textsafe.VisiblyEmpty test from a test
			// for the joiners alone.
			name:       "a folder whose title is two zero-width joiners with a space between them",
			folder:     "Season 05 - " + zeroWidthJoiner + " " + zeroWidthNonJoiner,
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// The same shape with a tab where the space was, reaching the same
			// answer by a route the reordering changed (#392). The scrub keeps
			// a control character that is also whitespace — dropping it would
			// weld the words either side of it together — and a tab is in
			// neither the trim's cutset nor the joiner carve-out, so now that
			// the trim runs first it stops dead at the tab from both ends and
			// hands normalizeSeparators the lone tab, whose collapse is what
			// empties it. It used to be that collapse that ran first, turning
			// the tab into the single space the trim then took off with
			// everything else. Either way nothing renders, which is why the
			// expectation below is unchanged: this is the plain form of
			// season 5.
			name:       "a folder whose title is two zero-width joiners with a tab between them",
			folder:     "Season 05 - " + zeroWidthJoiner + controlTab + zeroWidthNonJoiner,
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// What the same reordering hands to the textsafe.VisiblyEmpty test rather
			// than to the trim, and the one shape on this path where that test
			// is the catch instead of the backstop its own comment calls it
			// (#391, #392). A no-break space is no control character and no
			// category Cf one, so the scrub keeps it, and it is not in the
			// trim's cutset either — only the ASCII space is. So it shields the
			// joiner between the two of them from both ends of the trim: what
			// comes out is "space joiner space" rather than nothing, and the
			// collapse behind it drops the two spaces, which are whitespace to
			// strings.Fields, and leaves the bare joiner standing. Under the
			// old order that collapse ran first, so the trim was handed a dash
			// and a joiner and emptied both, and the test below never saw a
			// non-empty title on this path at all. The answer it
			// has to keep giving is load-bearing past display: a folder whose
			// title shows nothing is the plain form of season 5, and a titled
			// sibling is the one that loses a contested number through
			// beatsClaim (#382) — so a title of one invisible joiner would hand
			// that contest the wrong way.
			name:       "a folder whose title is a zero-width joiner shielded by no-break spaces",
			folder:     "Season 05 - " + noBreakSpace + zeroWidthJoiner + noBreakSpace + "-",
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// The other side of the same rule, and what stops it swallowing a
			// name a household meant: a joiner between two letters is a word
			// in the scripts that write one, so this folder does carry a
			// title. The difference is load-bearing beyond display — a titled
			// folder is the sibling that loses a contested season number to
			// the plain form beside it (beatsClaim, numbering_test.go) — so a
			// test measuring the title by whether a joiner is present rather
			// than by whether anything renders would hand the contest the
			// other way on a folder that shows a perfectly ordinary name.
			name:       "a season title with a zero-width joiner between two letters",
			folder:     "Season 04 - Der" + zeroWidthJoiner + "Wald",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der" + zeroWidthJoiner + "Wald"),
		},
		{
			// The row above is kept as it is by the rule this one is about,
			// which is why the two sit together. A joiner standing between the
			// dangling separators and the words has a neighbour on one side
			// only: it joins nothing, renders as nothing, and used to stop the
			// trim dead — this folder came back titled " - Der Wald", a season
			// named with the dash that was meant to go and a space in front of
			// it (#387). Trimmed with the separators now, so the title is the
			// one the folder shows. Nothing else about the folder changes: the
			// number still comes from the digits and the folder name is still
			// stored as it is on disk.
			name:       "a season title behind a zero-width joiner and its separators",
			folder:     "Season 04 - " + zeroWidthJoiner + " - Der Wald",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der Wald"),
		},
		{
			// The other end, which is the other end the trim works from, and
			// not a free mirror image of the row above: a title is trimmed at
			// both ends by one pass, so a cutset that reached only the left
			// would pass that row and still store "Der Wald - " here — a
			// season whose name trails a dash into nothing.
			name:       "a season title with a zero-width joiner dangling after it",
			folder:     "Season 04 - Der Wald - " + zeroWidthJoiner,
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der Wald"),
		},
		{
			// A pin rather than a regression, the season-folder counterpart of
			// the episode rows #391 was actually reported for. The dash and the
			// no-break space beside it are each in trimTitle's reach on their
			// own — the dash as a separator, the space via unicode.IsSpace
			// (#391) — so titleAfterNumber's single trim pass removes the whole
			// run regardless of which rune comes first; nothing here depends on
			// a collapse running before or after the trim. The joiner rows
			// above it are the same shape one class over, and those were a real
			// bug at this site, since no collapse removes a joiner (#387).
			name:       "a season title behind a no-break space and its separator",
			folder:     "Season 04 -" + noBreakSpace + " Der Wald",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der Wald"),
		},
		{
			// The joiner row above one class over (#420): a Hangul filler is
			// kept by the scrub and draws nothing, so past the number it is no
			// title — this is the plain form of season 5, which is what
			// decides a contest between two folders for one number.
			name:       "a folder whose title is nothing but a Hangul filler",
			folder:     "Season 05 - " + hangulFiller,
			wantSeason: true,
			wantNumber: 5,
		},
		{
			// A filler between the dangling separators and the words used to
			// shield the second dash from the trim, the way a joiner did
			// before #387.
			name:       "a season title behind a Hangul filler and its separators",
			folder:     "Season 04 - " + hangulFiller + " - Der Wald",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  new("Der Wald"),
		},
		{
			// Only the title is scrubbed, and deliberately so: the word and
			// its number still have to meet. An override between them is not
			// one of the separators skipped, so the folder is declined and
			// reported rather than read as a season it might not be.
			name:   "a directional override between the season word and its number",
			folder: "Season" + bidiOverride + " 01",
		},
		{
			// Every shape a parser accepts is a folder it can then misread, so
			// the abbreviation is declined and reported rather than guessed at.
			name:   "the S-prefixed abbreviation",
			folder: "S01",
		},
		{
			name:   "a bare number, which any folder could be",
			folder: "01",
		},
		{
			name:   "Specials, which is a word rather than a number",
			folder: "Specials",
		},
		{
			name:   "Extras",
			folder: "Extras",
		},
		{
			name:   "the word on its own, with no number after it",
			folder: "Season",
		},
		{
			name:   "the word with a separator but still no number",
			folder: "Season ",
		},
		{
			// The same shape reached through the widened trim rather than past
			// it: a trailing dash is no space, so strings.TrimSpace leaves it
			// on the name and the trim at the word→digit boundary is what
			// consumes both runes, handing cutLeadingDigits the empty string. A
			// trim that ran off the end of what it was given still has to
			// decline the folder rather than read a season out of nothing
			// (#395).
			name:   "a non-ASCII space and a separator past the word, and still no number",
			folder: "Staffel" + noBreakSpace + "-",
		},
		{
			// The plainest whitespace-only shape, and the one that never
			// reaches the widened trim at all: strings.TrimSpace runs on the
			// whole name first and asks unicode.IsSpace too, so cutSeasonWord
			// is handed "Staffel" and rest is already empty. Pinned beside the
			// row above so both routes to "no digits" are named — a folder
			// that says season and nothing else is declined either way, and a
			// test that only drove one of them would not notice if the outer
			// trim stopped covering the exotic spaces the inner one now does.
			name:   "the word with a non-ASCII space and no number",
			folder: "Staffel" + noBreakSpace,
		},
		{
			// The bound on the widening, and the row that says what it was
			// widened to: unicode.IsSpace, not "anything that renders as a
			// blank" and not category Cf. U+200B is called a zero width space
			// and shows as one, but IsSpace is false for it, so it stands
			// between the word and its digits exactly as the directional
			// override above does — the two still have to meet — and the
			// folder is declined and reported rather than read as a season it
			// may not be.
			name:   "a zero-width space between the season word and its number",
			folder: "Staffel" + formatZeroWidthSpace + "01",
		},
		{
			name:   "a number written in Roman numerals",
			folder: "Season XI",
		},
		{
			name:   "a word that merely begins with the season word",
			folder: "Seasonal 4",
		},
		{
			name:   "another word beginning with the season word",
			folder: "SeasonFinale",
		},
		{
			// The reason the list is closed: a resolution folder would otherwise
			// become season 1080.
			name:   "a resolution, which a looser parser would read as a season number",
			folder: "1080p",
		},
		{
			name:   "a run of digits longer than any season number",
			folder: "Season 12345",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeason.Number, ParsedSeason.FolderName
			// and ParsedSeason.Title for a folder that is read as a season, and
			// Unmatched.Reason and Unmatched.Path for one that is not.
			t.Parallel()

			files := []string{tc.folder + "/01 - Titel.mp4"}

			series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
			checkSeriesInvariants(t, files, series, unmatched)

			if !tc.wantSeason {
				if len(series.Seasons) != 0 {
					t.Fatalf("ParseSeries() read %q as season %d, want it declined — every shape "+
						"this package accepts is a folder it can misread, and a declined one is "+
						"reported so the household can rename it", tc.folder, series.Seasons[0].Number)
				}
				checkUnmatched(t, unmatched, []naming.Unmatched{{
					Path:   "Serie/" + tc.folder + "/01 - Titel.mp4",
					Reason: naming.ReasonNoSeasonFolder,
				}})

				return
			}

			if len(series.Seasons) != 1 {
				t.Fatalf("ParseSeries() returned %d seasons for %q, want 1 — the folder is the only "+
					"thing that says which season a file belongs to", len(series.Seasons), tc.folder)
			}
			checkUnmatched(t, unmatched, nil)

			season := series.Seasons[0]
			if season.Number != tc.wantNumber {
				t.Errorf("ParsedSeason.Number = %d, want %d — the folder is authoritative and "+
					"nothing in a filename overrides it", season.Number, tc.wantNumber)
			}
			if season.FolderName != tc.folder {
				t.Errorf("ParsedSeason.FolderName = %q, want %q — it is the directory as it is on "+
					"disk, which is what a person has to rename to change anything",
					season.FolderName, tc.folder)
			}
			if !equalPtr(season.Title, tc.wantTitle) {
				t.Errorf("ParsedSeason.Title = %s, want %s — whatever the folder carried beyond its "+
					"number is the only season title there is",
					showPtr(season.Title), showPtr(tc.wantTitle))
			}
		})
	}
}

// TestParseSeriesPaths checks the path shapes below a series folder: the one
// shape that is a season, and everything else, which is reported rather than
// dropped.
func TestParseSeriesPaths(t *testing.T) {
	t.Parallel()

	t.Run("a file that is not exactly one season folder below the series", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			file string
			want string
		}{
			{
				name: "a file loose in the series folder",
				file: "Trailer.mp4",
				want: "Serie/Trailer.mp4",
			},
			{
				name: "a file under a directory that is not a season folder",
				file: "Extras/Featurette.mp4",
				want: "Serie/Extras/Featurette.mp4",
			},
			{
				name: "a file under Specials, which this package does not read as a season",
				file: "Specials/01 - Weihnachten.mp4",
				want: "Serie/Specials/01 - Weihnachten.mp4",
			},
			{
				name: "a file nested one level below a season folder",
				file: "Season 01/Extras/01 - Der Wald.mp4",
				want: "Serie/Season 01/Extras/01 - Der Wald.mp4",
			},
			{
				name: "a season folder nested below another directory",
				file: "Extras/Season 01/01 - Der Wald.mp4",
				want: "Serie/Extras/Season 01/01 - Der Wald.mp4",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path relative
				// to the library root, and that no season was emitted.
				t.Parallel()

				files := []string{tc.file}

				series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
				checkSeriesInvariants(t, files, series, unmatched)

				if len(series.Seasons) != 0 {
					t.Fatalf("ParseSeries(%q) produced %d seasons, want none — a file with no "+
						"season folder above it cannot be attributed to one",
						tc.file, len(series.Seasons))
				}
				checkUnmatched(t, unmatched, []naming.Unmatched{{
					Path:   tc.want,
					Reason: naming.ReasonNoSeasonFolder,
				}})
			})
		}
	})

	t.Run("a path that is not below the library root is reported without a path at all", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			file string
		}{
			{
				name: "an absolute path, which is what a mount point reaches",
				file: "/mnt/nas/Serie/Season 01/01 - Der Wald.mp4",
			},
			{
				name: "a path climbing out into another series",
				file: "../Andere Serie/Season 01/01 - Der Wald.mp4",
			},
			{
				name: "a path that cleans out to the series folder itself",
				file: "Season 01/..",
			},
			{
				name: "the empty string, which is what an unset field reads as",
				file: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path being
				// empty, and that no season was emitted.
				t.Parallel()

				files := []string{tc.file}

				series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
				checkSeriesInvariants(t, files, series, unmatched)

				if len(series.Seasons) != 0 {
					t.Fatalf("ParseSeries(%q) produced %d seasons, want none — a path that is not "+
						"below the library root must not reach the index at all",
						tc.file, len(series.Seasons))
				}

				// Not even the base name is kept: any part of such a path is a
				// piece of a mount point in a row that is served to clients, and
				// the reason already says what happened.
				checkUnmatched(t, unmatched, []naming.Unmatched{{
					Path:   "",
					Reason: naming.ReasonPathNotRelative,
				}})
			})
		}
	})

	t.Run("a path is read from its cleaned form", func(t *testing.T) {
		// Attributes checked: ParsedEpisode.Path, ParsedEpisode.SeasonNumber.
		t.Parallel()

		files := []string{"Extras/../Season 01/./01 - Der Wald.mp4"}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)

		if len(series.Seasons) != 1 || len(series.Seasons[0].Episodes) != 1 {
			t.Fatalf("ParseSeries() = %+v, want one season holding one episode — a path that "+
				"cleans to a season folder is one, and refusing it would report a file that is "+
				"perfectly placed", series.Seasons)
		}
		if got, want := series.Seasons[0].Episodes[0].Path, "Serie/Season 01/01 - Der Wald.mp4"; got != want {
			t.Errorf("ParsedEpisode.Path = %q, want %q — the stored path is the cleaned one, so "+
				"that two spellings of one file cannot become two rows", got, want)
		}
	})
}

// TestParseSeriesEpisodeNames checks what a filename inside a season folder
// yields: the leading run of digits as a number, and everything after it as a
// title.
func TestParseSeriesEpisodeNames(t *testing.T) {
	t.Parallel()

	t.Run("the leading digits that are an episode number and the ones that are not", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			file       string
			wantNumber int
			wantReason string
		}{
			{
				name:       "an ordinary padded number",
				file:       "01 - Der Wald.mp4",
				wantNumber: 1,
			},
			{
				name:       "padding that is longer than the number",
				file:       "0001 - Der Wald.mp4",
				wantNumber: 1,
			},
			{
				name:       "the longest run of significant digits accepted",
				file:       "9999 - Das Ende.mp4",
				wantNumber: 9999,
			},
			{
				// Padding is removed before the length is judged, so a heavily
				// padded number is still the number it reads as.
				name:       "the longest run accepted, buried in padding",
				file:       "00009999 - Das Ende.mp4",
				wantNumber: 9999,
			},
			{
				// There is no combined form. Splitting these digits would need
				// to know which convention wrote the file, and guessing it
				// renumbers a whole series silently.
				name:       "a leading hundred and three, which is episode 103 and never S01E03",
				file:       "103 - Der Wald.mp4",
				wantNumber: 103,
			},
			{
				name:       "the SxxEyy form written out, which begins with a letter",
				file:       "S01E03.mp4",
				wantReason: naming.ReasonNoEpisodeNumber,
			},
			{
				name:       "a file named for what it is rather than where it sits",
				file:       "Trailer.mp4",
				wantReason: naming.ReasonNoEpisodeNumber,
			},
			{
				name:       "digits that are in the name but not at the front of it",
				file:       "Der 01 Wald.mp4",
				wantReason: naming.ReasonNoEpisodeNumber,
			},
			{
				// Only the title beyond the digits is scrubbed, so a formatting
				// character in front of them means the name does not begin with
				// them. The file is reported rather than dropped, which is the
				// only way a household finds out there is something in the name
				// they cannot see.
				name:       "a directional override in front of the leading digits",
				file:       bidiOverride + "01 - Der Wald.mp4",
				wantReason: naming.ReasonNoEpisodeNumber,
			},
			{
				// Episodes are counted from one everywhere, so a genuine episode
				// zero needs the per-season override rather than a second floor.
				name:       "a padded zero, which is what a recap is named",
				file:       "00 - Rückblick.mp4",
				wantReason: naming.ReasonEpisodeNumberZero,
			},
			{
				name:       "a bare zero",
				file:       "0.mp4",
				wantReason: naming.ReasonEpisodeNumberZero,
			},
			{
				name:       "a longer run of zeros",
				file:       "000 - Vorschau.mp4",
				wantReason: naming.ReasonEpisodeNumberZero,
			},
			{
				// cutLeadingDigits reads its run directly off the raw,
				// unscrubbed name (stripExtension's doc says so): a format
				// character sitting between two digits stops the run rather
				// than being removed and letting them merge into one number.
				// Pinned because #334's stripExtension fix runs a scrub of its
				// own immediately before this — proof that scrub stays confined
				// to the trailing extension and never reaches this far forward.
				name:       "a directional override between two leading digits",
				file:       "1" + bidiOverride + "0 - Der Wald.mp4",
				wantNumber: 1,
			},
			{
				name:       "one significant digit past the longest run accepted",
				file:       "10000 - Zu groß.mp4",
				wantReason: naming.ReasonEpisodeNumberTooLarge,
			},
			{
				// The case the bound is really for: a file named after its
				// broadcast date, indexed as episode twenty million otherwise.
				name:       "a file named after a date",
				file:       "20240115 - Nachrichten.mp4",
				wantReason: naming.ReasonEpisodeNumberTooLarge,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedEpisode.EpisodeNumber for a filename
				// that yields one, and Unmatched.Reason and Unmatched.Path for
				// one that does not.
				t.Parallel()

				files := []string{"Season 01/" + tc.file}

				series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
				checkSeriesInvariants(t, files, series, unmatched)

				if tc.wantReason != "" {
					if len(series.Seasons) != 0 {
						t.Fatalf("ParseSeries(%q) indexed the file, want it reported — a season "+
							"whose only file yields no number is not a season worth a row", tc.file)
					}
					checkUnmatched(t, unmatched, []naming.Unmatched{{
						Path:   "Serie/Season 01/" + tc.file,
						Reason: tc.wantReason,
					}})

					return
				}

				if len(series.Seasons) != 1 || len(series.Seasons[0].Episodes) != 1 {
					t.Fatalf("ParseSeries(%q) = %+v, want one season holding one episode",
						tc.file, series.Seasons)
				}
				checkUnmatched(t, unmatched, nil)

				if got := series.Seasons[0].Episodes[0].EpisodeNumber; got != tc.wantNumber {
					t.Errorf("ParsedEpisode.EpisodeNumber = %d, want %d — the number is the leading "+
						"run of digits and nothing else, so any other reading is one this package "+
						"invented", got, tc.wantNumber)
				}
			})
		}
	})

	t.Run("an episode title is what follows the digits, tidied the way a film's is", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name      string
			file      string
			wantTitle string
		}{
			{
				name:      "the ordinary dash-separated form",
				file:      "01 - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				name:      "an underscore for the separator",
				file:      "01_Der Wald.mkv",
				wantTitle: "Der Wald",
			},
			{
				name:      "an en dash for the separator",
				file:      "01 – Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// The same tidy-up a film title gets, so that "01.Der.Wald.mp4"
				// and "Der.Wald.mp4" do not come back spelled differently in one
				// library.
				name:      "a dotted name, whose dots become spaces",
				file:      "01.Der.Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				name:      "a dotted name whose title is several words",
				file:      "01.Der.Wald.Teil.1.mp4",
				wantTitle: "Der Wald Teil 1",
			},
			{
				// Nothing is synthesised from the number, because "Episode 7" is
				// a label this package invented rather than one anybody wrote.
				name:      "a file named nothing but its number",
				file:      "07.mp4",
				wantTitle: "",
			},
			{
				name:      "a file named its number and a dangling separator",
				file:      "01 - .mp4",
				wantTitle: "",
			},
			{
				// A Hangul filler right after the number draws nothing, so the
				// episode has no title rather than one that renders as a blank
				// (#420).
				name:      "a file named its number and a Hangul filler",
				file:      "07" + hangulFiller + ".mp4",
				wantTitle: "",
			},
			{
				name:      "a file named its number, a space and a halfwidth Hangul filler",
				file:      "07 " + halfwidthHangulFiller + ".mp4",
				wantTitle: "",
			},
			{
				// Between the separators the number left dangling, a filler used
				// to shield the second dash from the trim, storing " - Der Wald".
				name:      "a Hangul filler between the number's separators and the title",
				file:      "07 - " + hangulFiller + " - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				name:      "a title that itself contains a separator",
				file:      "01 - Der Wald - Teil 1.mp4",
				wantTitle: "Der Wald - Teil 1",
			},
			{
				// No year is lifted out of an episode title. The bracket rule
				// belongs to the film and series names, which is where a release
				// year is written.
				name:      "a bracketed year inside an episode title",
				file:      "01 - Die Tote (1982).mp4",
				wantTitle: "Die Tote (1982)",
			},
			{
				// An accepted consequence of the leading-digits rule: a title
				// that starts with a number loses it to the numbering.
				name:      "a title that begins with a number of its own",
				file:      "12 Monkeys.mp4",
				wantTitle: "Monkeys",
			},
			{
				// Scrubbed before the title is trimmed rather than after. The
				// override is not one of the separators trimmed away, so a trim
				// reaching it first would stop dead and leave both it and the
				// dash it was hiding at the front of the stored title.
				name:      "a directional override between the number and the separator",
				file:      "01" + bidiOverride + " - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// The same at the other end, which is the other end Trim works
				// from.
				name:      "a directional override at the far end of the title",
				file:      "01 - Der Wald" + bidiOverride + ".mp4",
				wantTitle: "Der Wald",
			},
			{
				// A control character at that boundary blocks the trim the same
				// way, and blocks the dot rule behind it: what is left is spaced
				// out into a title with an invisible first word.
				name:      "a C0 control character at that boundary of a dotted name",
				file:      "01" + controlStartOfHeading + ".Der.Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// Nothing renders, so nothing is a title — the same answer as a
				// file named nothing but its number, rather than a title made of
				// characters no client can show.
				name:      "a title that is nothing but a directional override",
				file:      "07" + bidiOverride + ".mp4",
				wantTitle: "",
			},
			{
				// The joiner sits in the stem, not the dot-segment, so the
				// extension boundary's own scrub (#338) never sees it: ".mp4"
				// comes off as usual and the joiner survives textsafe.StripControlAndBidi
				// into what would be the title. It is refused for what it shows,
				// the same as the override above — unlike "Der" + joiner +
				// "Wald" further down, where a letter is there to be joined and
				// the joiner rightly stays (#382).
				name:      "a title that is nothing but a zero-width joiner",
				file:      "07" + zeroWidthJoiner + ".mp4",
				wantTitle: "",
			},
			{
				// "joiner space joiner" past the number, once the leading space
				// is trimmed and the run collapsed: non-empty, not only joiners,
				// and still nothing that renders.
				name:      "a title that is two zero-width joiners with a space between them",
				file:      "07 " + zeroWidthJoiner + " " + zeroWidthNonJoiner + ".mp4",
				wantTitle: "",
			},
			{
				// The name #387 was reported for, and the one the rows below
				// are variations on. The joiner stands between the separators
				// the episode number left dangling and the words the household
				// actually typed: strings.Trim stopped at it, so the stored
				// title began " - " — an episode listed under a space and a
				// dash before its own name, sorting away from its siblings in
				// the same season. The joiner has a neighbour on one side only
				// here, joins nothing and renders as nothing, so it comes off
				// with the separators around it and the title is what the file
				// shows.
				name:      "a zero-width joiner between the number's separators and the title",
				file:      "07 - " + zeroWidthJoiner + " - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// Directly beside the row above on purpose: the same name with
				// a directional override where the joiner was. The scrub drops
				// the override outright, so this one always reached the
				// separators behind it and always came back "Der Wald" — which
				// is what made the row above a bug rather than a choice. The
				// two names render alike and are now pinned to the same answer,
				// where before only this one gave it.
				name:      "a directional override in the same place, which always gave this answer",
				file:      "07 - " + bidiOverride + " - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// The other end, which is the other end the trim works from,
				// and not a free mirror image: a cutset that reached only the
				// front would pass the rows above and still store "Der Wald - "
				// here, an episode whose name trails a dash into nothing.
				name:      "a zero-width joiner dangling after the title",
				file:      "07 - Der Wald - " + zeroWidthJoiner + ".mp4",
				wantTitle: "Der Wald",
			},
			{
				// Why the trim is one cutset over the three classes rather
				// than a pass per class: separators, joiners and the spaces
				// between them interleave here, so anything trimming the
				// separators first and the joiners after would leave whichever
				// class it handled second standing at the front. Both halves of
				// the carve-out are in the run, since a rule naming only U+200D
				// would stop at the non-joiner and hand back the rest (#387).
				name:      "joiners and spaces interleaved with the separators",
				file:      "07 - " + zeroWidthNonJoiner + " " + zeroWidthJoiner + " - Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// How wide the rule is, pinned so nobody narrows it back to "a
				// joiner beside a separator": the joiner here is at the edge of
				// the title with a letter next to it and no separator in sight,
				// and it still comes off. That costs no word — a joiner with
				// one neighbour joins nothing — and the title renders the same
				// either way, which is the whole argument for the simpler
				// cutset (#387). The row further down that puts a joiner
				// between two letters is what keeps this from going further.
				name:      "a zero-width joiner at the edge of the title, next to a letter",
				file:      "07 " + zeroWidthJoiner + "Der Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// The same hole one class over (#391). U+00A0 is no control
				// character and no format character, so textsafe.StripControlAndBidi
				// keeps it, and only the ASCII space was in the trim's cutset
				// before the trim began taking every unicode.IsSpace rune off
				// an edge: this file stored a title of "- Der.Tote", the
				// no-break space shielding the dash the same way a joiner did
				// before #387, and the space after that dash then making
				// normalizeSeparators decline the dots. Nothing collapses ahead
				// of the trim at this site — titleAfterNumber trims first so
				// that the separator the number left behind is gone before
				// normalizeSeparators asks whether the name is spaced — which
				// is why this is the one place in the package the class was
				// reachable. Trimmed now, and the dots repaired with it.
				name:      "a no-break space between the number and the separator",
				file:      "01" + noBreakSpace + "- Der.Tote.mp4",
				wantTitle: "Der Tote",
			},
			{
				// The other end, and not a free mirror of the row above: a
				// cutset that reached only the left would pass that row and
				// still store "Der Wald -" here, a title trailing a dash into
				// nothing (#391).
				name:      "a no-break space dangling after a trailing separator",
				file:      "01 - Der Wald -" + noBreakSpace + ".mp4",
				wantTitle: "Der Wald",
			},
			{
				// Pins unicode.IsSpace rather than a Latin-1 list: U+3000 is
				// whitespace to that predicate and to strings.Fields, and to
				// nothing narrower (#391).
				name:      "an ideographic space between the number and the separator",
				file:      "01" + ideographicSpace + "- Der.Tote.mp4",
				wantTitle: "Der Tote",
			},
			{
				// The third class the widened cutset has to reach, and the one
				// the two rows above do not stand for. U+00A0 and U+3000 survive
				// the scrub because no rule touches them; a tab survives it
				// because of an explicit carve-out — textsafe.DropsFromTitle keeps every
				// control character that is also whitespace, so that dropping it
				// cannot weld the words either side together — which makes this
				// the class most at risk if that carve-out is ever moved or
				// narrowed. It failed differently before #391, too: the trim
				// stopped at the tab and left "\t- Der.Tote", and
				// normalizeSeparators' own guard literally looks for a space or
				// a tab, so it then declined to repair the dots and the title
				// came back "- Der.Tote". The no-break space row above reaches
				// the same wrong answer by the other route — trimmed nothing,
				// then declined the dots for the space after the dash. Both are
				// the title the file shows now.
				name:      "a tab between the number and the separator",
				file:      "01" + controlTab + "- Der.Tote.mp4",
				wantTitle: "Der Tote",
			},
			{
				// The shape titleAfterNumber's doc once named as the one only
				// textsafe.VisiblyEmpty caught: a joiner with a no-break space either
				// side of it, held out of the trim's reach by that space. The
				// trim reaches it now and empties the title itself; the
				// backstop behind it answers the same, so the row passes on
				// either side of #391 and pins that the two agree.
				name:      "a joiner between two no-break spaces after the number",
				file:      "07 " + zeroWidthJoiner + noBreakSpace + zeroWidthJoiner + ".mp4",
				wantTitle: "",
			},
			{
				// #334, the episode-path counterpart to #312's ParseMovie fix:
				// stripExtension only recognises a trailing dot-segment as an
				// extension when it is at most maxExtensionLength bytes, so a
				// character appended right after the real extension used to
				// push "mp4" past that bound and fold the literal ".mp4" text
				// into the title instead of removing it.
				name:      "a directional override appended right after the real extension",
				file:      "01 - Der Wald.mp4" + bidiOverride,
				wantTitle: "Der Wald",
			},
			{
				// The bound itself, on the scrubbed suffix rather than the raw
				// one: "mpeg2" is exactly maxExtensionLength bytes once the
				// appended override is scrubbed away (8 raw, 5 scrubbed), so it
				// still counts as an extension. A length test measuring the raw
				// suffix, or an off-by-one on the comparison, would both fail
				// this the same way #334's own case does — by leaking ".mpeg2"
				// into the title.
				name:      "a scrubbed suffix landing exactly on the extension-length bound",
				file:      "01 - Der Wald.mpeg2" + bidiOverride,
				wantTitle: "Der Wald",
			},
			{
				// One byte past the same bound, even after scrubbing (9 raw, 6
				// scrubbed): still not an extension. Scrubbing the suffix widens
				// what counts as one, and this is the case that says how far —
				// it does not dissolve the bound.
				name:      "a scrubbed suffix one byte past the extension-length bound",
				file:      "01 - Der Wald.mpeg24" + bidiOverride,
				wantTitle: "Der Wald.mpeg24",
			},
			{
				// #336: a real extension immediately followed by one invalid
				// UTF-8 byte — exactly what a legacy, non-UTF-8-aware SMB
				// client can leave behind. scrubExtensionBoundary charges the
				// trailing byte nothing, the same as a dropped control
				// character, so the scrubbed suffix is "mp4" (3 bytes) rather
				// than the "mp4�" (6 bytes) textsafe.StripControlAndBidi's own
				// substitution would have produced — inside the bound, so the
				// extension is recognised and stripped same as if the byte
				// had never been appended.
				name:      "a single invalid UTF-8 byte appended right after the real extension",
				file:      "01 - Der Wald.mp4" + invalidUTF8Byte,
				wantTitle: "Der Wald",
			},
			{
				// The bound this fix relies on: a mostly-valid suffix that
				// drops to exactly maxExtensionLength once its one invalid
				// byte is removed is still recognised, proving scrubExtensionBoundary
				// charges an invalid byte a length (zero) rather than acting
				// as an outright veto on the suffix being an extension.
				name:      "a suffix dropping to exactly the extension-length bound",
				file:      "01 - Der Wald.mpeg2" + invalidUTF8Byte,
				wantTitle: "Der Wald",
			},
			{
				// One valid byte past the same bound: the invalid byte is
				// still free, but "mpeg24" itself is already six bytes, so
				// dropping the trailing byte cannot rescue it.
				name:      "a suffix one valid byte past the extension-length bound",
				file:      "01 - Der Wald.mpeg24" + invalidUTF8Byte,
				wantTitle: "Der Wald.mpeg24" + replacementChar,
			},
			{
				// The opposite-facing side of the same fix: a dot-segment
				// that is nothing but invalid bytes — what could equally be a
				// short legacy-encoded title tail — drops to empty, and an
				// empty result no longer counts as "an extension of nothing"
				// (#336: without that non-empty requirement this would swing
				// back to being stripped, the same loss #334 introduced the
				// rescue to avoid). Reads as title content instead, the same
				// answer as before this fix, by a different route: previously
				// textsafe.StripControlAndBidi's substitution pushed the scrubbed
				// suffix to 6 bytes, past the bound; now scrubExtensionBoundary
				// empties it below the bound but the non-empty check rejects
				// it either way.
				name:      "two invalid UTF-8 bytes as the only dot-segment, read as title text",
				file:      "01 - Der Wald." + invalidUTF8Byte + invalidUTF8Byte,
				wantTitle: "Der Wald." + replacementChar + replacementChar,
			},
			{
				// A single invalid byte alone as the only dot-segment is the
				// case #336's fix actually improves on #334, not just
				// restores: before this fix it scrubbed to one U+FFFD (3
				// bytes, inside the bound) and was wrongly stripped as a
				// trivial "extension". Dropping the byte empties the suffix,
				// and the non-empty check now keeps it as title content
				// instead. A suffix mixing valid bytes with an invalid one
				// stays undecidable either way — stripExtension's own doc,
				// the "Fu\xdf" example.
				name:      "a single invalid UTF-8 byte alone as the only dot-segment",
				file:      "01 - Der Wald." + invalidUTF8Byte,
				wantTitle: "Der Wald." + replacementChar,
			},
			{
				// ParseSeries hands stripExtension the raw filename (no
				// call-site pre-scrub), so every case above exercises
				// scrubExtensionBoundary's raw-byte arm. This one instead
				// hands it a name that already carries a validly-encoded
				// U+FFFD — indistinguishable, once decoded, from the U+FFFD
				// ParseMovie's own pre-scrub substitutes for a raw invalid
				// byte before stripExtension ever runs (see naming_test.go's
				// counterpart case) — proving both arms land on the same
				// answer for the same decoded rune.
				name:      "a replacement character the name already carried, at the extension boundary",
				file:      "01 - Der Wald.mp4" + replacementChar,
				wantTitle: "Der Wald",
			},
			{
				// #338, the episode-path counterpart to the same fix on
				// ParseMovie's, and the leak #336 left open beside it: U+200D
				// is one of the two runes textsafe.StripControlAndBidi deliberately
				// keeps, so nothing anywhere upstream removes it and the raw
				// suffix stripExtension is handed here is "mp4" plus its three
				// bytes — 6, one past maxExtensionLength — which used to fold
				// the literal ".mp4" text into the stored title.
				// scrubExtensionBoundary charges the joiner nothing, the same
				// as a dropped control character (#334) and the same as an
				// invalid byte (#336), so the suffix measures 3 and the
				// extension is stripped as if the joiner had never been
				// appended.
				name:      "a zero-width joiner appended right after the real extension",
				file:      "01 - Der Wald.mp4" + zeroWidthJoiner,
				wantTitle: "Der Wald",
			},
			{
				// U+200C is the other half of the carve-out, dropped at the
				// boundary by the same rule: a fix naming only U+200D would
				// pass the case above and still leak ".mkv" here.
				name:      "a zero-width non-joiner appended right after the real extension",
				file:      "01 - Der Wald.mkv" + zeroWidthNonJoiner,
				wantTitle: "Der Wald",
			},
			{
				// The bound the fix relies on, the joiner's counterpart to the
				// invalid-byte case above: "mpeg2" is 8 raw bytes with the
				// joiner and exactly maxExtensionLength without it, so
				// recognising it proves the joiner is charged a length (zero)
				// rather than vetoing the suffix outright — the carve-out is in
				// what the length is measured on, not in a special case for
				// whatever rune trails the suffix.
				name:      "a joiner suffix dropping to exactly the extension-length bound",
				file:      "01 - Der Wald.mpeg2" + zeroWidthJoiner,
				wantTitle: "Der Wald",
			},
			{
				// One valid byte past the same bound: the joiner is still free,
				// but "mpeg24" is already six bytes on its own, so dropping it
				// cannot rescue the suffix. Scrubbing widens what counts as an
				// extension and this says how far — it does not dissolve the
				// bound. The suffix therefore never becomes an extension and
				// reaches the title whole, which is where the second rule takes
				// over: the joiner is now at the end of that title and comes off
				// as a dangling edge (#387), while "mpeg24" stays exactly as it
				// was written, because it is neither a separator nor a joiner.
				// The two rules are still each doing only their own half — the
				// boundary test decided the segment was title text, and the trim
				// decided how that text ends.
				name:      "a joiner suffix one valid byte past the extension-length bound",
				file:      "01 - Der Wald.mpeg24" + zeroWidthJoiner,
				wantTitle: "Der Wald.mpeg24",
			},
			{
				// The charge is per rune and position-independent within the
				// suffix, exactly as it is for an invalid byte: a joiner
				// wedged between the dot and the extension text is dropped the
				// same as a trailing one, so an implementation that only
				// trimmed the end of the suffix would fail here while passing
				// every case above it.
				name:      "a joiner inside the suffix rather than trailing it",
				file:      "01 - Der Wald." + zeroWidthJoiner + "mp4",
				wantTitle: "Der Wald",
			},
			{
				// The opposite-facing side of the carve-out, and the case that
				// says how narrow it is: a dot-segment of nothing but a joiner
				// scrubs to empty, an empty suffix is not an extension (#336's
				// non-empty requirement), so the segment survives INTO the title
				// rather than being taken off it — the boundary test decides
				// what counts as an extension, never what a title is spelled
				// with. The trim is what decides that, and here it takes the
				// joiner standing at the end of the title and the dot the
				// joiner had been shielding from it (#387), leaving the title
				// the file shows. Same two-rule sequence as the "one valid byte
				// past the bound" row above, with nothing left of the segment
				// this time because a lone dot is a separator.
				name:      "a joiner alone as the only dot-segment, read as title text, then trimmed as a dangling edge",
				file:      "01 - Der Wald." + zeroWidthJoiner,
				wantTitle: "Der Wald",
			},
			{
				// The guard on all of the above: away from the extension
				// boundary a joiner is ordinary title content — Persian and
				// several Indic scripts write it between two glyphs — and
				// textsafe.StripControlAndBidi keeps it, unlike most of category Cf, which
				// it removes. ParseSeries is where that is worth
				// re-asserting rather than only on ParseMovie's path
				// (naming_test.go's "a zero-width joiner, kept rather than
				// stripped"), because this path hands stripExtension the raw
				// filename with no call-site pre-scrub: if #338's carve-out
				// ever leaked out of scrubExtensionBoundary into textsafe.DropsFromTitle,
				// this is the case that would spell the episode differently.
				name:      "a zero-width joiner inside the title, away from the extension boundary",
				file:      "01 - Der" + zeroWidthJoiner + "Wald.mp4",
				wantTitle: "Der" + zeroWidthJoiner + "Wald",
			},
			{
				// #452, as it was reported. U+3164 is a letter by category, so
				// neither textsafe.StripControlAndBidi nor textsafe.DropsFromTitle removes it, and
				// the joiner carve-out above does not name it either: the raw
				// suffix is "mp4" plus the filler's three bytes, one past
				// maxExtensionLength, and the episode came back titled
				// "Der Wald.mp4". The filler draws nothing, so at the boundary it
				// has to be charged nothing the same as the joiner is.
				name:      "a Hangul filler appended right after the real extension",
				file:      "01 - Der Wald.mp4" + hangulFiller,
				wantTitle: "Der Wald",
			},
			{
				// #452: the halfwidth form arrives the same way and must be
				// charged nothing by the same rule, or a fix naming U+3164 alone
				// would still leak ".mkv" here.
				name:      "a halfwidth Hangul filler appended right after the real extension",
				file:      "01 - Der Wald.mkv" + halfwidthHangulFiller,
				wantTitle: "Der Wald",
			},
			{
				// #452: a variation selector is a mark rather than a letter, and
				// draws nothing on its own after a plain letter like "4", so the
				// fix has to reach past the Hangul fillers to every rune the
				// title rules already treat as drawing nothing.
				name:      "a variation selector appended right after the real extension",
				file:      "01 - Der Wald.mp4" + variationSelector16,
				wantTitle: "Der Wald",
			},
			{
				// #452: the braille blank is not default-ignorable at all, only a
				// glyph every font draws empty (#451), so a fix keyed on the
				// Unicode property alone would pass the rows above and still
				// leak ".mp4" here.
				name:      "a braille pattern blank appended right after the real extension",
				file:      "01 - Der Wald.mp4" + braillePatternBlank,
				wantTitle: "Der Wald",
			},
			{
				// #452, the same bound the joiner rows pin: "mpeg2" plus the
				// filler is 8 raw bytes and exactly maxExtensionLength without
				// it, so recognising it proves the filler is charged zero rather
				// than the suffix being let through whatever its length.
				name:      "a filler suffix dropping to exactly the extension-length bound",
				file:      "01 - Der Wald.mpeg2" + hangulFiller,
				wantTitle: "Der Wald",
			},
			{
				// #452, one valid byte past that bound: "mpeg24" is six bytes on
				// its own, so charging the filler nothing cannot rescue it. The
				// segment stays title text, and the filler at its end comes off
				// as a dangling edge the way the joiner does in its own row.
				name:      "a filler suffix one valid byte past the extension-length bound",
				file:      "01 - Der Wald.mpeg24" + hangulFiller,
				wantTitle: "Der Wald.mpeg24",
			},
			{
				// #452: a dot-segment of nothing but a filler scrubs to empty, and
				// an empty suffix is not an extension, so the segment reaches the
				// title and the trim takes the filler and the dot off its end.
				// The same answer the joiner-only segment above gets, for the
				// same two reasons.
				name:      "a filler alone as the only dot-segment, read as title text, then trimmed as a dangling edge",
				file:      "01 - Der Wald." + hangulFiller,
				wantTitle: "Der Wald",
			},
			{
				// #452 and #338 compose: a joiner and a filler trailing the same
				// extension are both charged nothing in one pass, so a fix that
				// dropped only the last rune of the suffix would leak ".mp4" here.
				name:      "a joiner and a filler at the same boundary",
				file:      "01 - Der Wald.mp4" + zeroWidthJoiner + hangulFiller,
				wantTitle: "Der Wald",
			},
			{
				// The guard #452's fix must not cross: whitespace is still
				// measured at the boundary (#339), so a no-break space after the
				// filler keeps the suffix spaced and the segment title text. A
				// fix that asked textsafe.DrawsNothing whole, its whitespace clause
				// included, would strip ".mp4" here, and with it every
				// "Mr. Rob" case #339 protects.
				name:      "a filler and a no-break space after the extension, still a spaced suffix",
				file:      "01 - Der Wald.mp4" + hangulFiller + noBreakSpace,
				wantTitle: "Der Wald.mp4",
			},
			{
				// #339, on the path that hands stripExtension the raw
				// filename. A suffix is only an extension when it is unspaced,
				// and the test for that used to look for a literal space or
				// tab — narrower than what the scrub in front of it keeps,
				// since textsafe.DropsFromTitle deliberately holds on to every control
				// character that is also whitespace so normalizeSeparators can
				// collapse it as the word separator it is. "\nTeil" is five
				// scrubbed bytes, exactly maxExtensionLength, so the length
				// rule cannot refuse it and the episode used to come back
				// titled "Der Wald" with the word after the dot stripped as an
				// extension.
				name:      "a newline right after the dot of a short dot-segment",
				file:      "01 - Der Wald." + controlLineFeed + "Teil",
				wantTitle: "Der Wald. Teil",
			},
			{
				// The carriage return reaches the same boundary the same way
				// and has to be refused by the same rule: a fix naming the
				// newline would pass the case above and still lose "Teil"
				// here, exactly as a #338 fix naming only U+200D would have
				// leaked ".mkv" above.
				name:      "a carriage return right after the dot of a short dot-segment",
				file:      "01 - Der Wald." + controlCarriageReturn + "Teil",
				wantTitle: "Der Wald. Teil",
			},
			{
				// How wide the question is, and the case a fix widened only to
				// the whitespace controls still fails: U+00A0 is no control
				// character at all, just a space, kept by every rule here for
				// the same reason lineSeparator is and counted as one at the
				// boundary only because that test asks unicode.IsSpace.
				// " Ort" is five bytes, on the bound, so nothing but the
				// space test decides it.
				name:      "a no-break space right after the dot of a short dot-segment",
				file:      "01 - Der Wald." + noBreakSpace + "Ort",
				wantTitle: "Der Wald. Ort",
			},
			{
				// The regression guard on the narrower test the fix replaced:
				// the tab is one of the two characters it did see, and asking
				// unicode.IsSpace instead must not have cost it. Five bytes
				// again, so the answer comes from the space test rather than
				// from the bound.
				name:      "a tab right after the dot, which the old literal test already saw",
				file:      "01 - Der Wald." + controlTab + "Teil",
				wantTitle: "Der Wald. Teil",
			},
			{
				// #421 on the path that hands stripExtension the raw filename:
				// the end of ayah is category Cf, but it draws the ornament the
				// verse number sits in, so the episode title keeps it.
				name:      "an Arabic end of ayah inside the title",
				file:      "01 - Sura " + arabicEndOfAyah + "12.mp4",
				wantTitle: "Sura " + arabicEndOfAyah + "12",
			},
			{
				// The mark is everything after the number: it draws, so it is a
				// title rather than the absent one an override would leave.
				name:      "a file named its number and an Arabic number sign",
				file:      "07 " + arabicNumberSign + ".mp4",
				wantTitle: arabicNumberSign,
			},
			{
				// The guard on the two rows above: an interlinear annotation
				// anchor is category Cf and draws nothing, so it is still dropped.
				name:      "an interlinear annotation anchor inside the title",
				file:      "01 - Der" + interlinearAnnotationAnchor + " Wald.mp4",
				wantTitle: "Der Wald",
			},
			{
				// The scope of the fix, pinned from the other side: only
				// stripExtension's boundary test asks unicode.IsSpace.
				// normalizeSeparators still asks its own narrower question —
				// literally a space or a tab — and answers "no" for this name,
				// so its dots are read as the separators a dotted name uses
				// and the newline collapses alongside them. Widening that
				// guard too would keep the dots here as punctuation and spell
				// the episode "Der.Wald. Teil", which is why the two tests
				// deliberately disagree.
				name:      "a newline at the boundary of a dotted name, whose dots are still separators",
				file:      "01.Der.Wald." + controlLineFeed + "Teil",
				wantTitle: "Der Wald Teil",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedEpisode.Title.
				t.Parallel()

				files := []string{"Season 01/" + tc.file}

				series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
				checkSeriesInvariants(t, files, series, unmatched)
				checkUnmatched(t, unmatched, nil)

				if len(series.Seasons) != 1 || len(series.Seasons[0].Episodes) != 1 {
					t.Fatalf("ParseSeries(%q) = %+v, want one season holding one episode",
						tc.file, series.Seasons)
				}
				if got := series.Seasons[0].Episodes[0].Title; got != tc.wantTitle {
					t.Errorf("ParsedEpisode.Title = %q, want %q — the title is what the household "+
						"wrote after the number, and it is all a client has to name the episode by",
						got, tc.wantTitle)
				}
			})
		}
	})
}

// TestParseSeriesTree asserts the whole answer for one small series, field by
// field. The other scenarios each hold one thing constant and vary another; this
// one is the shape they are all reading a part of, including the paths every
// result carries relative to the library root rather than to the series folder.
func TestParseSeriesTree(t *testing.T) {
	// Attributes checked: every field of ParsedSeries, ParsedSeason and
	// ParsedEpisode, plus Unmatched.Path and Unmatched.Reason.
	t.Parallel()

	files := []string{
		"Staffel 01/01 - Der Wald.mp4",
		"Staffel 01/02 - Die Nacht.mkv",
		"Staffel 02 - Die Rückkehr/01 - Das Dorf.mp4",
		"Extras/Trailer.mp4",
	}

	series, unmatched := naming.ParseSeries("Kommissar Beck (1997)", files, false, naming.Override{})
	checkSeriesInvariants(t, files, series, unmatched)

	checkParsedSeries(t, series, naming.ParsedSeries{
		FolderName: "Kommissar Beck (1997)",
		Title:      "Kommissar Beck",
		Year:       new(1997),
		Seasons: []naming.ParsedSeason{
			{
				Number:        1,
				FolderName:    "Staffel 01",
				Title:         nil,
				NumberingMode: library.NumberingSeasonRelative,
				Episodes: []naming.ParsedEpisode{
					{
						Path:          "Kommissar Beck (1997)/Staffel 01/01 - Der Wald.mp4",
						SeasonNumber:  1,
						EpisodeNumber: 1,
						Title:         "Der Wald",
					},
					{
						Path:          "Kommissar Beck (1997)/Staffel 01/02 - Die Nacht.mkv",
						SeasonNumber:  1,
						EpisodeNumber: 2,
						Title:         "Die Nacht",
					},
				},
			},
			{
				Number:        2,
				FolderName:    "Staffel 02 - Die Rückkehr",
				Title:         new("Die Rückkehr"),
				NumberingMode: library.NumberingSeasonRelative,
				Episodes: []naming.ParsedEpisode{
					{
						Path:          "Kommissar Beck (1997)/Staffel 02 - Die Rückkehr/01 - Das Dorf.mp4",
						SeasonNumber:  2,
						EpisodeNumber: 1,
						Title:         "Das Dorf",
					},
				},
			},
		},
	})

	checkUnmatched(t, unmatched, []naming.Unmatched{{
		Path:   "Kommissar Beck (1997)/Extras/Trailer.mp4",
		Reason: naming.ReasonNoSeasonFolder,
	}})
}

// TestIsSeasonFolder checks the predicate the scanner asks of a folder before
// it lends that folder's poster to a season only embedded tags placed: true
// exactly for the word-form names TestParseSeriesSeasonFolders reads as a
// season, and false for everything else, the bare form included.
func TestIsSeasonFolder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's title.
		name string
		// folder is the directory name asked about.
		folder string
		// want is whether it reads as a word-form season folder.
		want bool
	}{
		{name: "the English spelling", folder: "Season 01", want: true},
		{name: "the German spelling with a title", folder: "Staffel 2 - Rückkehr", want: true},
		{name: "the English spelling in capitals", folder: "SEASON 1", want: true},
		{name: "the German spelling padded to three digits", folder: "Staffel 001", want: true},
		{name: "the number first", folder: "1 Season", want: false},
		{name: "the number first, padded", folder: "01 Season", want: false},
		{name: "a word that is no season word", folder: "Extras", want: false},
		{name: "the empty name", folder: "", want: false},
		{
			// ParseSeries reads this as season 4 only for a library that opted
			// in (ADR 0020); the predicate is the word form alone.
			name:   "the bare form, a number and a title",
			folder: "04 - The Final Case",
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: IsSeasonFolder's answer.
			t.Parallel()

			if got := naming.IsSeasonFolder(tc.folder); got != tc.want {
				t.Errorf("naming.IsSeasonFolder(%q) = %v, want %v — a word-form season folder is a "+
					"season word followed by its number, and nothing else is", tc.folder, got, tc.want)
			}
		})
	}
}
