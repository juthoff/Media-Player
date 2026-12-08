// Tests for the script rule the lookalike checks put to rendered titles (#439):
// ScriptTwins, which asks whether two titles differ only by letters of another
// script, and MixedScripts, which asks whether one title spells its letters in
// more than one script itself.
//
// Package textsafe, like the other internal test files beside it: the two
// predicates are exported, but their cases are built from
// runes_internal_test.go's shared runes, which an external test package could
// not see. internal/naming's confusable_internal_test.go drives the collision
// rules that ask these of an episode slot's and a season number's claimants.
//
// Scenarios:
//  1. ScriptTwins holds for two rendered titles of one rune count that differ
//     only where both runes are letters of different scripts (#439) — checks:
//     the returned bool, asked both ways round, for the issue's Cyrillic "e",
//     a Greek omicron, a title wholly in Cyrillic, a Cyrillic letter that does
//     not even look like the Latin one, and a Cyrillic letter beside a Han
//     ideograph, all twins; and identical titles, another rune count, a
//     diaeresis within one script, a case difference, a digit for a letter,
//     punctuation at the differing position, a cross-script difference beside
//     a same-script one and two empty titles, which are not
//  2. MixedScripts holds for a rendered title whose letters come from more
//     than one script outside UTS #39's recommended combinations (#439) —
//     checks: the returned bool for the issue's title, a Cyrillic letter under
//     a combining acute among Latin ones, a Cyrillic dotted i beside a Latin
//     capital I, a Greek omicron among Latin letters and a Cyrillic word
//     beside a Han ideograph, all mixed; and a title wholly in Latin, wholly in
//     Cyrillic, Japanese kana and ideographs with a Latin acronym, Han and
//     Hangul with Latin, digits and punctuation only and an empty title,
//     which are not
//
// Out of scope: which claimants a rule withholds on a true answer, which is
// internal/naming's; and the lookalike escape's own reading of scripts, which
// escape_internal_test.go drives.
package textsafe

import (
	"testing"
)

// TestScriptTwins pins which pairs of rendered titles count as differing only
// by letters of another script (#439). See scenario 1 in the file header.
func TestScriptTwins(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{
			name: "the issue's titles",
			a:    "Lügen",
			b:    "Lüg" + cyrillicSmallIe + "n",
			want: true,
		},
		{
			name: "a Greek omicron for a Latin o",
			a:    "Dot",
			b:    "D" + greekSmallOmicron + "t",
			want: true,
		},
		{
			// Every position differs, and at every one the letters are of
			// different scripts.
			name: "an all-Cyrillic lookalike",
			a:    "Cap",
			b:    cyrillicCap,
			want: true,
		},
		{
			// A positional script comparison, not a confusables table: the
			// two do not look alike, and still count.
			name: "a lookalike that is not a homoglyph",
			a:    "Dark",
			b:    cyrillicCapitalDe + "ark",
			want: true,
		},
		{
			name: "two letters of unrelated scripts",
			a:    cyrillicSmallA,
			b:    hanCat,
			want: true,
		},
		{
			// Equal titles are the render-equality views' to catch, not this
			// rule's.
			name: "identical titles",
			a:    "Lügen",
			b:    "Lügen",
			want: false,
		},
		{
			name: "another rune count",
			a:    "Der Wald",
			b:    "Der W" + cyrillicSmallA + "lde",
			want: false,
		},
		{
			name: "a diaeresis within one script",
			a:    "Lugen",
			b:    "Lügen",
			want: false,
		},
		{
			name: "a case difference",
			a:    "Der Wald",
			b:    "der wald",
			want: false,
		},
		{
			// Digits are Common, so they belong to no script to differ in.
			name: "a digit for a letter",
			a:    "1",
			b:    "l",
			want: false,
		},
		{
			name: "punctuation at the differing position",
			a:    "Der Wald",
			b:    "Der-Wald",
			want: false,
		},
		{
			// One differing position across scripts is not enough when
			// another differs within one script: the household can see the o.
			name: "a cross-script and a same-script difference together",
			a:    "Dark",
			b:    cyrillicCapitalDe + "ork",
			want: false,
		},
		{
			name: "two empty titles",
			a:    "",
			b:    "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ScriptTwins' returned bool, asked both ways
			// round.
			t.Parallel()

			if got := ScriptTwins(tc.a, tc.b); got != tc.want {
				t.Errorf("ScriptTwins(%q, %q) = %t, want %t — a true withholds an episode slot, so a "+
					"wrong answer either indexes a twin from another script or hides a real episode",
					tc.a, tc.b, got, tc.want)
			}
			if got := ScriptTwins(tc.b, tc.a); got != tc.want {
				t.Errorf("ScriptTwins(%q, %q) = %t, want %t — the rule must not depend on which "+
					"title is the winner's", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

// TestMixedScripts pins which rendered titles spell their letters in more than
// one script, the second question resolve puts to a slot's winning title
// (#439). See scenario 2 in the file header.
func TestMixedScripts(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicSmallDottedI is U+0456 CYRILLIC SMALL LETTER
		// BYELORUSSIAN-UKRAINIAN I, which draws like Latin "i".
		cyrillicSmallDottedI = string(rune(0x0456))
		// hangulGa is U+AC00, the first precomposed Hangul syllable.
		hangulGa = string(rune(0xAC00))
	)

	tests := []struct {
		name  string
		title string
		want  bool
	}{
		{
			name:  "the issue's title",
			title: "Lüg" + cyrillicSmallIe + "n",
			want:  true,
		},
		{
			// The acute is Inherited and so belongs to no script of its own;
			// the Cyrillic letter under it is what mixes the title.
			name:  "a Cyrillic letter under a combining acute among Latin ones",
			title: "Caf" + cyrillicSmallIe + combiningAcuteAccent,
			want:  true,
		},
		{
			name:  "a Cyrillic dotted i beside a Latin capital I",
			title: "L" + cyrillicSmallDottedI + "ttIe",
			want:  true,
		},
		{
			name:  "a Greek omicron among Latin letters",
			title: "D" + greekSmallOmicron + "t",
			want:  true,
		},
		{
			// Two scripts outside every recommended combination mix, whether
			// or not any letter imitates another.
			name:  "a Cyrillic word beside a Han ideograph",
			title: cyrillicCap + " " + hanCat,
			want:  true,
		},
		{
			name:  "a title wholly in Latin",
			title: "Lügen",
			want:  false,
		},
		{
			// Wholly Cyrillic is one script, however much it draws like "Cap";
			// that pair is ScriptTwins' to catch.
			name:  "a title wholly in Cyrillic",
			title: cyrillicCap,
			want:  false,
		},
		{
			// Japanese is written in three scripts at once, and a Latin word
			// or acronym beside them is ordinary: UTS #39's recommended
			// combination, not a mix.
			name:  "Han, Hiragana, Katakana and Latin together",
			title: hanCat + hiraganaNo + katakanaNe + " TV",
			want:  false,
		},
		{
			name:  "Han and Hangul with Latin",
			title: hanCat + hangulGa + " TV",
			want:  false,
		},
		{
			name:  "digits and punctuation only",
			title: "1984 - 2",
			want:  false,
		},
		{
			name:  "an empty title",
			title: "",
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: MixedScripts' returned bool.
			t.Parallel()

			if got := MixedScripts(tc.title); got != tc.want {
				t.Errorf("MixedScripts(%q) = %t, want %t — a true withholds the episode slot the "+
					"title's file would win, so a wrong answer either indexes a title spliced from "+
					"two scripts or hides a real episode", tc.title, got, tc.want)
			}
		})
	}
}
