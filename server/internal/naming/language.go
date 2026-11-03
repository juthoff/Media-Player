package naming

import (
	"strings"

	"golang.org/x/text/language"
)

// undeterminedLanguage is ISO 639-2's code for a language nobody determined,
// which a muxer writes where it has nothing to say and which a viewer would
// read as no more than an absent label.
const undeterminedLanguage = "und"

// noLinguisticContent is ISO 639-2's code for a track with no language at
// all — music, effects — which, like undeterminedLanguage, gives a viewer
// nothing to pick by.
const noLinguisticContent = "zxx"

// bibliographicCodes maps each ISO 639-2/B code to its /T twin. x/text knows
// the /T codes and maps them to ISO 639-1, but not the /B ones, which are what
// many older Matroska files and sidecar names carry: ger, fre, chi. Without
// this, ger and deu would end up as two languages. The set is closed — ISO
// 639-2 will not add /B codes — so it is listed rather than looked up. It is
// only ever read.
var bibliographicCodes = map[string]string{
	"alb": "sqi",
	"arm": "hye",
	"baq": "eus",
	"bur": "mya",
	"chi": "zho",
	"cze": "ces",
	"dut": "nld",
	"fre": "fra",
	"geo": "kat",
	"ger": "deu",
	"gre": "ell",
	"ice": "isl",
	"mac": "mkd",
	"mao": "mri",
	"may": "msa",
	"per": "fas",
	"rum": "ron",
	"slo": "slk",
	"tib": "bod",
	"wel": "cym",
}

// withdrawnCodes maps the ISO 639-1 codes ISO has withdrawn to their
// replacements: iw, in and ji in 1989, jw in 2001, and mo, Moldavian, folded
// into Romanian in 2008. x/text still spells some of them the old way — heb
// parses to iw, yid to ji, mol to mo — so this applies to its output as well
// as to a tag that carries the old code itself, which old Java-locale muxers
// write. It is only ever read.
var withdrawnCodes = map[string]string{
	"iw": "he",
	"in": "id",
	"ji": "yi",
	"jw": "jv",
	"mo": "ro",
}

// LanguageCode reads s as a language tag — an ISO 639 code, optionally
// followed by a script and a region subtag — and returns its canonical form,
// reporting false when it is not shaped like one.
//
// The language passes as two or three ASCII letters, after trimming and then
// lowercasing — so a Kelvin sign that would lowercase to k is no letter here —
// and not undeterminedLanguage or noLinguisticContent. It is the one rule for a
// track's language, whichever way the track was found: internal/media holds
// an embedded stream's language tag to it, and internal/scanner the suffix of
// a sidecar subtitle's filename, the en of Casablanca.en.srt (#606). A client
// shows the code as a label beside the track, so something not shaped like a
// code is refused rather than cleaned into something a viewer would read as
// one — and in a filename, refusing is also what keeps
// Casablanca.director.srt from being taken for a language at all.
//
// The canonical form is the BCP 47 primary language subtag: the ISO 639-1
// code where there is one, so de, deu and ger all come back as de, and the
// three-letter code otherwise (fil). It is what a browser's track srclang
// takes, and it means a preference for one code matches a track tagged with
// another (#623). A well-formed code x/text does not know is kept as
// written, so a track is not stripped of a label just because it is rare.
// Related but distinct languages are not merged: nb is not no, cmn is not zh.
// The one merge is ISO's own: Moldavian, withdrawn, comes back as Romanian.
//
// After the language, separated by hyphens, may come a four-letter script and
// then a region of two letters or three digits, the BCP 47 order: pt-BR,
// zh-Hant, zh-Hant-TW, es-419 (#625). Both are kept, because they are what
// tells two dubs or two Chinese subtitles apart in a track menu, and cased as
// BCP 47 writes them — script title-cased, region upper-cased — so pt-br and
// PT-BR come back as the one pt-BR; the language is canonical exactly as on
// its own, so ger-DE is de-DE. They are checked by shape only, as an unknown
// language is: x/text's own canonicalisation would also rewrite tags in ways a
// label should not, dropping a script it considers implied. Anything else BCP
// 47 allows — a variant, an extended language, an extension, private use — is
// refused rather than cut away, since what was cut might have been the only
// thing telling two tracks apart.
func LanguageCode(s string) (string, bool) {
	// At most language, script, region and whatever follows them, which is
	// refused whole: a tag with a thousand hyphens costs no more than one.
	subtags := strings.SplitN(strings.TrimSpace(s), "-", 4)
	code, ok := primaryLanguage(subtags[0])
	if !ok {
		return "", false
	}
	rest := subtags[1:]
	// Four characters is a script or nothing: a variant that short starts with
	// a digit (de-1996), so it is refused here rather than tried as a region.
	if len(rest) > 0 && len(rest[0]) == 4 {
		if !asciiLetters(rest[0]) {
			return "", false
		}
		code += "-" + strings.ToUpper(rest[0][:1]) + strings.ToLower(rest[0][1:])
		rest = rest[1:]
	}
	if len(rest) > 0 {
		region := rest[0]
		switch {
		case len(region) == 2 && asciiLetters(region):
			code += "-" + strings.ToUpper(region)
		case len(region) == 3 && asciiDigits(region):
			code += "-" + region
		default:
			return "", false
		}
		rest = rest[1:]
	}
	if len(rest) > 0 {
		return "", false
	}
	return code, true
}

// primaryLanguage reads code as the language subtag LanguageCode's doc
// describes and returns its canonical form, reporting false when it is not two
// or three ASCII letters or names no language at all.
func primaryLanguage(code string) (string, bool) {
	if len(code) < 2 || len(code) > 3 || !asciiLetters(code) {
		return "", false
	}
	code = strings.ToLower(code)
	// INVARIANT: /B codes are mapped before x/text sees them, since it does not
	// know them, and withdrawn codes after, since it emits iw for heb.
	if twin, ok := bibliographicCodes[code]; ok {
		code = twin
	}
	if base, err := language.ParseBase(code); err == nil {
		code = base.String()
	}
	if current, ok := withdrawnCodes[code]; ok {
		code = current
	}
	if code == undeterminedLanguage || code == noLinguisticContent {
		return "", false
	}
	return code, true
}

// asciiLetters reports whether s is made of ASCII letters alone. It checks
// bytes rather than runes, and before any case folding: strings.ToLower folds
// some non-ASCII runes into ASCII letters — the Kelvin sign into k — and a
// label must be the bytes the file carried.
func asciiLetters(s string) bool {
	for i := range len(s) {
		c := s[i] | 0x20 // folds A-Z onto a-z; no other byte lands there
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

// asciiDigits reports whether s is made of ASCII digits alone, the shape of a
// UN M.49 region such as the 419 of es-419.
func asciiDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
