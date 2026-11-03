// Tests for LanguageCode, the one rule for what counts as a track's language
// code: internal/media holds an embedded stream's language tag to it, and
// internal/scanner the suffix of a sidecar subtitle's filename, such as the en
// of Casablanca.en.srt (#606).
//
// Scenarios, all in TestLanguageCode:
//  1. two or three ASCII letters pass, lowercased and trimmed — checks: the
//     returned code and bool
//  2. und, which says no more than an absent tag, is refused — checks: the
//     returned bool
//  3. anything not shaped like a code is refused: one letter, four letters, a
//     digit, a non-ASCII letter, a Kelvin sign that lowercases to k, the empty
//     string — checks: the returned bool
//  4. every code for one language comes back as the same code: the ISO 639-2
//     bibliographic and terminological codes and the ISO 639-1 code of each of
//     the twenty B/T pairs, and the withdrawn iw, in, ji, jw and mo beside heb,
//     ind, yid, jav and mol — checks: the returned code and bool
//  5. a code with no shorter form, or one nothing maps, stays as written, and
//     related but distinct languages stay apart: fil, an unknown qqx, nb, no,
//     nn, cmn — checks: the returned code and bool
//  6. zxx, no linguistic content, is refused like und — checks: the returned
//     bool
//  7. a script and a region subtag after the language are kept, cased as BCP
//     47 writes them, with the language canonical as on its own: pt-br is
//     pt-BR, zh-hant-tw zh-Hant-TW, ger-DE de-DE, iw-IL he-IL, an unknown
//     qqx-BR stays, a padded tag is trimmed, and a numeric region (es-419)
//     passes (#625) — checks: the returned code and bool
//  8. any other tag shape is refused: a variant, an extended language, an
//     extension or private use, an empty subtag or a trailing hyphen, a script
//     after the region, a repeated subtag, an underscore, a malformed script or
//     region (a digit, three letters, two digits, a Kelvin sign), a one-letter
//     language, a padded subtag, and und or zxx however qualified — checks: the
//     returned bool
package naming_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// sameLanguage lists, for each ISO 639-2 language with separate bibliographic
// and terminological codes, the B code, the T code and the ISO 639-1 code all
// three must come back as. It is written out here rather than read from the
// package so a mistake in the package's table cannot pass its own test.
var sameLanguage = []struct {
	bibliographic, terminological, canonical string
}{
	{"alb", "sqi", "sq"},
	{"arm", "hye", "hy"},
	{"baq", "eus", "eu"},
	{"bur", "mya", "my"},
	{"chi", "zho", "zh"},
	{"cze", "ces", "cs"},
	{"dut", "nld", "nl"},
	{"fre", "fra", "fr"},
	{"geo", "kat", "ka"},
	{"ger", "deu", "de"},
	{"gre", "ell", "el"},
	{"ice", "isl", "is"},
	{"mac", "mkd", "mk"},
	{"mao", "mri", "mi"},
	{"may", "msa", "ms"},
	{"per", "fas", "fa"},
	{"rum", "ron", "ro"},
	{"slo", "slk", "sk"},
	{"tib", "bod", "bo"},
	{"wel", "cym", "cy"},
}

// TestLanguageCodeSameLanguage covers scenario 4 for the twenty B/T pairs. See
// the file header.
func TestLanguageCodeSameLanguage(t *testing.T) {
	t.Parallel()

	for _, pair := range sameLanguage {
		for _, in := range []string{pair.bibliographic, pair.terminological, pair.canonical} {
			t.Run(in, func(t *testing.T) {
				// Attributes checked: the returned code and bool.
				t.Parallel()

				got, ok := naming.LanguageCode(in)
				if !ok || got != pair.canonical {
					t.Errorf("LanguageCode(%q) = %q, %t, want %q, true", in, got, ok, pair.canonical)
				}
			})
		}
	}
}

// TestLanguageCode covers scenarios 1 to 3, 5 to 8 and the withdrawn codes of
// 4. See the file header.
func TestLanguageCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{name: "a two-letter code", in: "en", want: "en", wantOK: true},
		{name: "an uppercase code is lowercased", in: "EN", want: "en", wantOK: true},
		{name: "a three-letter code becomes its two-letter form", in: "eng", want: "en", wantOK: true},
		{name: "surrounding whitespace is trimmed", in: " en ", want: "en", wantOK: true},
		{name: "an uppercase padded bibliographic code", in: " GER ", want: "de", wantOK: true},
		{name: "withdrawn iw is Hebrew", in: "iw", want: "he", wantOK: true},
		{name: "heb is Hebrew", in: "heb", want: "he", wantOK: true},
		{name: "withdrawn in is Indonesian", in: "in", want: "id", wantOK: true},
		{name: "withdrawn ji is Yiddish", in: "ji", want: "yi", wantOK: true},
		{name: "ind is Indonesian", in: "ind", want: "id", wantOK: true},
		{name: "yid is Yiddish", in: "yid", want: "yi", wantOK: true},
		{name: "withdrawn jw is Javanese", in: "jw", want: "jv", wantOK: true},
		{name: "jav is Javanese", in: "jav", want: "jv", wantOK: true},
		{name: "withdrawn mo is Romanian", in: "mo", want: "ro", wantOK: true},
		{name: "withdrawn mol is Romanian", in: "mol", want: "ro", wantOK: true},
		{name: "a non-ASCII letter that lowercases to ASCII is refused", in: "Ka", wantOK: false},
		{name: "a code with no two-letter form stays", in: "fil", want: "fil", wantOK: true},
		{name: "an unknown code stays as written", in: "QQX", want: "qqx", wantOK: true},
		{name: "Bokmål stays Bokmål", in: "nb", want: "nb", wantOK: true},
		{name: "Norwegian stays Norwegian", in: "no", want: "no", wantOK: true},
		{name: "Nynorsk stays Nynorsk", in: "nn", want: "nn", wantOK: true},
		{name: "Mandarin stays apart from Chinese", in: "cmn", want: "cmn", wantOK: true},
		{name: "no linguistic content is refused", in: "zxx", wantOK: false},
		{name: "an uppercase no linguistic content is refused", in: "ZXX", wantOK: false},
		{name: "undetermined is refused", in: "und", wantOK: false},
		{name: "an uppercase undetermined is refused", in: "UND", wantOK: false},
		{name: "one letter is refused", in: "e", wantOK: false},
		{name: "four letters are refused", in: "engl", wantOK: false},
		{name: "a digit is refused", in: "e1", wantOK: false},
		{name: "a non-ASCII letter is refused", in: "dé", wantOK: false},
		{name: "the empty string is refused", in: "", wantOK: false},
		{name: "a region subtag is kept", in: "pt-BR", want: "pt-BR", wantOK: true},
		{name: "a lowercase region is uppercased", in: "pt-br", want: "pt-BR", wantOK: true},
		{name: "a mixed-case tag is cased per subtag", in: "PT-br", want: "pt-BR", wantOK: true},
		{name: "a script subtag is title-cased", in: "zh-hant", want: "zh-Hant", wantOK: true},
		{name: "a script and a region", in: "zh-Hant-TW", want: "zh-Hant-TW", wantOK: true},
		{name: "a shouted script and region", in: "ZH-HANT-tw", want: "zh-Hant-TW", wantOK: true},
		{name: "a numeric region", in: "es-419", want: "es-419", wantOK: true},
		{name: "a bibliographic language with a region", in: "ger-DE", want: "de-DE", wantOK: true},
		{name: "a terminological language with a region", in: "deu-de", want: "de-DE", wantOK: true},
		{name: "a withdrawn language with a region", in: "iw-IL", want: "he-IL", wantOK: true},
		{name: "an unknown language with a region stays as written", in: "qqx-BR", want: "qqx-BR", wantOK: true},
		{name: "a padded tag is trimmed", in: " pt-BR ", want: "pt-BR", wantOK: true},
		{name: "undetermined with a region is refused", in: "und-BR", wantOK: false},
		{name: "no linguistic content with a region is refused", in: "zxx-DE", wantOK: false},
		{name: "a variant is refused", in: "de-1996", wantOK: false},
		{name: "an extended language is refused", in: "zh-yue", wantOK: false},
		{name: "private use is refused", in: "en-US-x-foo", wantOK: false},
		{name: "an extension is refused", in: "en-a-bbb", wantOK: false},
		{name: "a trailing hyphen is refused", in: "pt-", wantOK: false},
		{name: "an empty subtag is refused", in: "pt--BR", wantOK: false},
		{name: "a script after the region is refused", in: "en-BR-Latn", wantOK: false},
		{name: "a repeated script is refused", in: "en-Latn-Latn", wantOK: false},
		{name: "a repeated region is refused", in: "en-US-GB", wantOK: false},
		{name: "an underscore is refused", in: "pt_BR", wantOK: false},
		{name: "a region with a digit is refused", in: "pt-B1", wantOK: false},
		{name: "a three-letter region is refused", in: "pt-BRA", wantOK: false},
		{name: "a two-digit region is refused", in: "es-41", wantOK: false},
		{name: "a Kelvin sign in a region is refused", in: "pt-KR", wantOK: false},
		{name: "a Kelvin sign in a script is refused", in: "zh-HanK", wantOK: false},
		{name: "a one-letter language with a region is refused", in: "e-BR", wantOK: false},
		{name: "a padded subtag is refused", in: "pt- BR", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned code and bool.
			t.Parallel()

			got, ok := naming.LanguageCode(tc.in)
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("LanguageCode(%q) = %q, %t, want %q, %t", tc.in, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
