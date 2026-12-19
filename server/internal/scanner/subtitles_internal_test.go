// Tests for subtitleKey and subtitleCodec, which decide which media file a
// subtitle sidecar belongs to, what language its name gives it, and what format
// its extension names (issue #606); and for planSubtitles, which decides which
// of a root's subtitle files are written, deleted or left alone, within the
// per-root byte budget (#607).
//
// Package scanner, not scanner_test: all three are unexported, and the claim
// is about the rules themselves — sidecar_subtitle_test.go covers what a scan
// records from them end to end.
//
// Scenarios:
//  1. a subtitle file keys the media file sharing its base name, with the
//     language a single suffix names, in its canonical form — checks: the
//     file, language and ok subtitleKey returns for an unsuffixed name, a two-
//     and a three-letter suffix, a bibliographic suffix in either case (ger and
//     GER are de), an uppercase suffix, a dotted base name with and without a
//     suffix, a file in a subfolder, an episode in a season folder, and an
//     exact base match winning over the suffix rule
//  2. a name that names no media file, or no language, is an orphan — checks:
//     ok false for a suffix that is not a language code, the undetermined
//     code, zxx, no video at all, a language suffix on a name with no video,
//     and a season.srt or tvshow.srt in its folder, which never keys the folder
//     the way season.nfo does
//  3. two media files sharing a base name give the subtitle to the first in
//     path order — checks: the file subtitleKey returns
//  4. the format follows the extension, whatever its ASCII case — checks:
//     subtitleCodec for .srt, .vtt and .ass, and none for an extension with a
//     non-ASCII capital in it (#90)
//  5. a stored subtitle the walk did not see is deleted only when the walk
//     can vouch for its absence — checks: planSubtitles' deletes with removals
//     allowed and refused (a truncated or prune-incomplete walk), and that a
//     stored row of a file this scan does not index is never deleted
//  6. an unchanged subtitle file is not examined, a changed one is — checks:
//     which paths planSubtitles hands its check, and the upserts it returns
//  7. a file the walk measured past the size cap is refused without an open —
//     checks: that the check is never called, that a stored row of it is
//     deleted, and that it counts as a failure but not as unreadable
//  8. a root's subtitle files are capped by their total size — checks: that
//     the first files in path order up to maxSubtitleSidecarBytesPerRoot are
//     upserted and the rest neither examined nor upserted, that the budget
//     counts a file skipped on its fingerprint, that a stored row of a
//     refused file is deleted, and that the plan counts the refused files
//     once (#607, ADR 0019)
//  9. a full scan rewrites a row whose stored language or flags are not what
//     its name now gives, though the file is unchanged, and an ordinary scan
//     does not — checks: the upserts, their language (#623) and their forced
//     and hearing-impaired flags (#625)
//  10. a forced, SDH or CC flag beside or instead of the language sets the
//     track's flag, in either order and any case, and a region or script
//     subtag is kept canonical (#625) — checks: the file, language, forced,
//     hearing-impaired and ok subtitleKey returns for .en.forced, .en.sdh,
//     .de.cc, .EN.SDH, .forced, .Forced, .sdh, .forced.en, .ger.forced,
//     .pt-BR, .pt-br, .zh-Hant, .zh-hant.forced, .hi (Hindi, not a flag),
//     an episode's .de.forced, the longest base winning — with Film.en.mp4
//     and Film.mp4 both present, Film.en.forced.srt is Film.en.mp4's — and the
//     shorter base taking Film.de.forced.srt, which no Film.de.mp4 claims
//  11. a name differing from its video's only in Unicode normalisation keys it
//     — checks: an NFD subtitle beside an NFC video, exact and suffixed, and an
//     NFC one beside an NFD video, which returns the video's path as stored
//  12. the extended grammar still refuses what it must — checks: ok false for
//     two languages, two flags, a repeated flag, a non-language segment on
//     either side of a language, three segments, a dropped word that would
//     attach Mr. Smith to Mr, a private-use or variant tag, a padded segment,
//     an empty segment, a flagged name with no video, and und with a flag
//  13. a .nfo differing from its video's name only in Unicode normalisation
//     keys it, and one in the same form still does — checks: the key and ok
//     sidecarKey returns
//  14. where both forms of one name are two videos, a sidecar spelled exactly
//     like one of them goes to that one, not to whichever sorts first —
//     checks: the file subtitleKey and sidecarKey return for an NFC and an NFD
//     subtitle and .nfo
package scanner

import (
	"fmt"
	"path"
	"slices"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// subtitleIndex is the sidecarIndex of a root holding exactly paths.
func subtitleIndex(paths ...string) sidecarIndex {
	current := make(map[string]library.MediaFile, len(paths))
	for _, p := range paths {
		current[p] = library.MediaFile{RelativePath: p}
	}
	return indexForSidecars(current)
}

// The two spellings of one name the normalisation scenarios need. A Mac
// writing over SMB stores the decomposed form; most other clients the
// precomposed one. They are spelled in UTF-8 byte escapes so nothing that
// normalises this file can make the two equal and leave the scenarios testing
// nothing.
const (
	// cafeNFC is Café with a precomposed é, U+00E9.
	cafeNFC = "Caf\xc3\xa9"
	// cafeNFD is Café with e and a combining acute accent, U+0301.
	cafeNFD = "Cafe\xcc\x81"
	// cremeNFC is Crème with a precomposed è, U+00E8.
	cremeNFC = "Cr\xc3\xa8me"
	// cremeNFD is Crème with e and a combining grave accent, U+0300.
	cremeNFD = "Cre\xcc\x80me"
)

// TestSubtitleKey covers scenarios 1 to 3 and 10 to 12. See the file header.
func TestSubtitleKey(t *testing.T) {
	t.Parallel()

	index := subtitleIndex(
		"Casablanca.mp4",
		"Dr. No (1962).mp4",
		"Klassiker/Der dritte Mann (1949).mp4",
		"Film.en.mp4",
		"Film.mp4",
		"Foo.m4v",
		"Foo.mp4",
		"Dark/Season 01/01 - Geheimnisse.mp4",
		"Mr.mp4",
		cafeNFC+".mp4",
		cremeNFD+".mp4",
	)
	tests := []struct {
		name     string
		relPath  string
		wantFile string
		wantLang string
		// wantForced and wantHI are the label's forced and hearing-impaired
		// flags.
		wantForced, wantHI bool
		wantOK             bool
	}{
		{name: "an unsuffixed name", relPath: "Casablanca.srt", wantFile: "Casablanca.mp4", wantOK: true},
		{name: "a two-letter suffix", relPath: "Casablanca.en.srt", wantFile: "Casablanca.mp4", wantLang: "en", wantOK: true},
		{name: "a three-letter suffix", relPath: "Casablanca.deu.srt", wantFile: "Casablanca.mp4", wantLang: "de", wantOK: true},
		{name: "a bibliographic suffix", relPath: "Casablanca.ger.srt", wantFile: "Casablanca.mp4", wantLang: "de", wantOK: true},
		{name: "an uppercase bibliographic suffix", relPath: "Casablanca.GER.srt", wantFile: "Casablanca.mp4", wantLang: "de", wantOK: true},
		{name: "an uppercase suffix", relPath: "Casablanca.EN.vtt", wantFile: "Casablanca.mp4", wantLang: "en", wantOK: true},
		{name: "a dotted base name", relPath: "Dr. No (1962).srt", wantFile: "Dr. No (1962).mp4", wantOK: true},
		{name: "a dotted base name with a suffix", relPath: "Dr. No (1962).fr.ass", wantFile: "Dr. No (1962).mp4", wantLang: "fr", wantOK: true},
		{
			name: "a file in a subfolder", relPath: "Klassiker/Der dritte Mann (1949).de.srt",
			wantFile: "Klassiker/Der dritte Mann (1949).mp4", wantLang: "de", wantOK: true,
		},
		{
			name: "an episode in a season folder", relPath: "Dark/Season 01/01 - Geheimnisse.de.srt",
			wantFile: "Dark/Season 01/01 - Geheimnisse.mp4", wantLang: "de", wantOK: true,
		},
		{name: "an exact base match beats the suffix rule", relPath: "Film.en.srt", wantFile: "Film.en.mp4", wantOK: true},
		{name: "two media files sharing a base name", relPath: "Foo.srt", wantFile: "Foo.m4v", wantOK: true},
		{name: "a suffix that is not a language", relPath: "Casablanca.director.srt"},
		{name: "undetermined", relPath: "Casablanca.und.srt"},
		{name: "no linguistic content", relPath: "Casablanca.zxx.srt"},
		{name: "no video at all", relPath: "Verwaist.en.srt"},
		{name: "a language suffix on a name with no video", relPath: "Casablanca 2.en.srt"},
		{name: "a season subtitle in a season folder", relPath: "Dark/Season 01/season.srt"},
		{name: "a series subtitle in a series folder", relPath: "Dark/tvshow.srt"},

		// Scenario 10: flags, regions and scripts.
		{name: "a forced flag after the language", relPath: "Casablanca.en.forced.srt", wantFile: "Casablanca.mp4", wantLang: "en", wantForced: true, wantOK: true},
		{name: "an SDH flag after the language", relPath: "Casablanca.en.sdh.srt", wantFile: "Casablanca.mp4", wantLang: "en", wantHI: true, wantOK: true},
		{name: "a CC flag after the language", relPath: "Casablanca.de.cc.srt", wantFile: "Casablanca.mp4", wantLang: "de", wantHI: true, wantOK: true},
		{name: "a shouted language and flag", relPath: "Casablanca.EN.SDH.srt", wantFile: "Casablanca.mp4", wantLang: "en", wantHI: true, wantOK: true},
		{name: "a forced flag alone", relPath: "Casablanca.forced.srt", wantFile: "Casablanca.mp4", wantForced: true, wantOK: true},
		{name: "a capitalised forced flag alone", relPath: "Casablanca.Forced.srt", wantFile: "Casablanca.mp4", wantForced: true, wantOK: true},
		{name: "an SDH flag alone", relPath: "Casablanca.sdh.srt", wantFile: "Casablanca.mp4", wantHI: true, wantOK: true},
		{name: "a flag before the language", relPath: "Casablanca.forced.en.srt", wantFile: "Casablanca.mp4", wantLang: "en", wantForced: true, wantOK: true},
		{name: "a bibliographic language with a flag", relPath: "Casablanca.ger.forced.srt", wantFile: "Casablanca.mp4", wantLang: "de", wantForced: true, wantOK: true},
		{name: "a region subtag", relPath: "Casablanca.pt-BR.srt", wantFile: "Casablanca.mp4", wantLang: "pt-BR", wantOK: true},
		{name: "a lowercase region subtag", relPath: "Casablanca.pt-br.srt", wantFile: "Casablanca.mp4", wantLang: "pt-BR", wantOK: true},
		{name: "a script subtag", relPath: "Casablanca.zh-Hant.srt", wantFile: "Casablanca.mp4", wantLang: "zh-Hant", wantOK: true},
		{name: "a script subtag with a flag", relPath: "Casablanca.zh-hant.forced.srt", wantFile: "Casablanca.mp4", wantLang: "zh-Hant", wantForced: true, wantOK: true},
		// hi is ISO 639-1 Hindi; reading it as hearing-impaired would mislabel
		// every Hindi subtitle.
		{name: "hi is Hindi, not a flag", relPath: "Casablanca.hi.srt", wantFile: "Casablanca.mp4", wantLang: "hi", wantOK: true},
		{name: "the longest base wins", relPath: "Film.en.forced.srt", wantFile: "Film.en.mp4", wantForced: true, wantOK: true},
		{name: "a shorter base when the longer has no video", relPath: "Film.de.forced.srt", wantFile: "Film.mp4", wantLang: "de", wantForced: true, wantOK: true},
		{
			name: "an episode's forced subtitle", relPath: "Dark/Season 01/01 - Geheimnisse.de.forced.srt",
			wantFile: "Dark/Season 01/01 - Geheimnisse.mp4", wantLang: "de", wantForced: true, wantOK: true,
		},

		// Scenario 11: Unicode normalisation.
		{name: "an NFD name beside an NFC video", relPath: cafeNFD + ".srt", wantFile: cafeNFC + ".mp4", wantOK: true},
		{name: "a suffixed NFD name beside an NFC video", relPath: cafeNFD + ".de.srt", wantFile: cafeNFC + ".mp4", wantLang: "de", wantOK: true},
		{name: "an NFC name beside an NFD video", relPath: cremeNFC + ".en.sdh.srt", wantFile: cremeNFD + ".mp4", wantLang: "en", wantHI: true, wantOK: true},

		// Scenario 12: still orphans.
		{name: "two languages", relPath: "Casablanca.en.de.srt"},
		{name: "two flags", relPath: "Casablanca.forced.sdh.srt"},
		{name: "a repeated flag", relPath: "Casablanca.forced.forced.srt"},
		{name: "a word after the language", relPath: "Casablanca.en.director.srt"},
		{name: "a word before the language", relPath: "Casablanca.director.en.srt"},
		{name: "three segments", relPath: "Casablanca.en.sdh.forced.srt"},
		{name: "a dotted title is not dropped to find a video", relPath: "Mr. Smith.srt"},
		{name: "a dotted title with a language", relPath: "Mr. Smith.en.srt"},
		{name: "a dotted title with a flag", relPath: "Mr. Smith.forced.srt"},
		{name: "a private-use tag", relPath: "Casablanca.pt-BR-x-foo.srt"},
		{name: "a variant tag", relPath: "Casablanca.de-1996.srt"},
		{name: "a padded language before a flag", relPath: "Casablanca. en.forced.srt"},
		{name: "an empty segment", relPath: "Casablanca..srt"},
		{name: "a flagged name with no video", relPath: "Verwaist.en.forced.srt"},
		{name: "undetermined with a flag", relPath: "Casablanca.und.forced.srt"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned file, language, forced and
			// hearing-impaired flags, and ok.
			t.Parallel()

			file, label, ok := subtitleKey(tc.relPath, index)
			gotLang := ""
			if label.language != nil {
				gotLang = *label.language
			}
			if ok != tc.wantOK || file != tc.wantFile || gotLang != tc.wantLang ||
				label.forced != tc.wantForced || label.hearingImpaired != tc.wantHI ||
				(label.language != nil && *label.language == "") {
				t.Errorf("subtitleKey(%q) = %q, {%q forced=%t hi=%t}, %t; want %q, {%q forced=%t hi=%t}, %t",
					tc.relPath, file, gotLang, label.forced, label.hearingImpaired, ok,
					tc.wantFile, tc.wantLang, tc.wantForced, tc.wantHI, tc.wantOK)
			}
			if tc.wantOK && tc.wantLang == "" && label.language != nil {
				t.Errorf("subtitleKey(%q) language = %q, want nil for a name carrying none", tc.relPath, *label.language)
			}
		})
	}
}

// TestSidecarKeyNormalisation is scenario 13. See the file header.
func TestSidecarKeyNormalisation(t *testing.T) {
	t.Parallel()

	index := subtitleIndex(cafeNFC+".mp4", cremeNFD+".mp4")
	for _, tc := range []struct {
		name, relPath, want string
	}{
		{name: "an NFD .nfo beside an NFC video", relPath: cafeNFD + ".nfo", want: cafeNFC + ".mp4"},
		{name: "an NFD .nfo beside an NFD video", relPath: cremeNFD + ".nfo", want: cremeNFD + ".mp4"},
		{name: "an NFC .nfo beside an NFD video", relPath: cremeNFC + ".nfo", want: cremeNFD + ".mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the key and ok.
			t.Parallel()

			got, _, ok := sidecarKey(tc.relPath, library.TypeMovie, index)
			if !ok || got != tc.want {
				t.Errorf("sidecarKey(%q) = %q, %t; want %q, true", tc.relPath, got, ok, tc.want)
			}
		})
	}
}

// TestSidecarBothNormalisations is scenario 14. See the file header.
func TestSidecarBothNormalisations(t *testing.T) {
	t.Parallel()

	// Both forms are two videos here, as a Linux share can hold them; the
	// decomposed one sorts first, so an NFC-only match would hand it both
	// films' sidecars.
	index := subtitleIndex(cafeNFC+".mp4", cafeNFD+".mp4")
	for _, tc := range []struct {
		name, relPath, want string
	}{
		{name: "an NFC subtitle", relPath: cafeNFC + ".de.srt", want: cafeNFC + ".mp4"},
		{name: "an NFD subtitle", relPath: cafeNFD + ".de.srt", want: cafeNFD + ".mp4"},
		{name: "an NFC .nfo", relPath: cafeNFC + ".nfo", want: cafeNFC + ".mp4"},
		{name: "an NFD .nfo", relPath: cafeNFD + ".nfo", want: cafeNFD + ".mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the file each key returns.
			t.Parallel()

			var got string
			if path.Ext(tc.relPath) == ".nfo" {
				got, _, _ = sidecarKey(tc.relPath, library.TypeMovie, index)
			} else {
				got, _, _ = subtitleKey(tc.relPath, index)
			}
			if got != tc.want {
				t.Errorf("key of %+q = %+q, want the video spelled exactly like it, %+q", tc.relPath, got, tc.want)
			}
		})
	}
}

// TestPlanSubtitlesRemovals is scenario 5. See the file header.
func TestPlanSubtitlesRemovals(t *testing.T) {
	t.Parallel()

	indexed := map[string]library.MediaFile{"Casablanca.mp4": {ID: "mf_casablanca", RelativePath: "Casablanca.mp4"}}
	stored := map[string][]library.SidecarSubtitle{
		"mf_casablanca": {{MediaFileID: "mf_casablanca", RelativePath: "Casablanca.de.srt", Codec: "subrip"}},
		"mf_skipped":    {{MediaFileID: "mf_skipped", RelativePath: "Unter Verschluss/Film.srt", Codec: "subrip"}},
	}
	noCheck := func(relPath string) (int64, time.Time, error) {
		t.Errorf("planSubtitles examined %q, want nothing examined with no subtitle file walked", relPath)
		return 0, time.Time{}, nil
	}

	for _, tc := range []struct {
		name     string
		removals bool
		want     []string
	}{
		{name: "a walk that ran to its end", removals: true, want: []string{"Casablanca.de.srt"}},
		{name: "a truncated or prune-incomplete walk", removals: false, want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the deletes' paths.
			t.Parallel()

			plan, err := planSubtitles(nil, indexed, stored, false, tc.removals, nil, noCheck)
			if err != nil {
				t.Fatalf("planSubtitles() = %v, want nil", err)
			}
			if got := sidecarSubtitlePaths(plan.deletes); !slices.Equal(got, tc.want) {
				t.Errorf("planSubtitles() deletes %v, want %v — and never a row of a file this scan "+
					"does not index", got, tc.want)
			}
		})
	}
}

// TestPlanSubtitlesExamines is scenario 6. See the file header.
func TestPlanSubtitlesExamines(t *testing.T) {
	t.Parallel()

	stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
	indexed := map[string]library.MediaFile{"Casablanca.mp4": {ID: "mf_casablanca", RelativePath: "Casablanca.mp4"}}
	stored := map[string][]library.SidecarSubtitle{"mf_casablanca": {
		{MediaFileID: "mf_casablanca", RelativePath: "Casablanca.de.srt", Codec: "subrip", Language: new("de"), SizeBytes: 10, ModTime: stamp},
		{MediaFileID: "mf_casablanca", RelativePath: "Casablanca.en.srt", Codec: "subrip", Language: new("en"), SizeBytes: 10, ModTime: stamp},
	}}
	walked := []walkedSubtitle{
		{relPath: "Casablanca.de.srt", size: 10, modTime: stamp, statted: true},
		{relPath: "Casablanca.en.srt", size: 11, modTime: stamp, statted: true},
		{relPath: "Casablanca.fr.srt", statted: false},
	}

	for _, tc := range []struct {
		name string
		full bool
		want []string
	}{
		{name: "an ordinary scan", full: false, want: []string{"Casablanca.en.srt", "Casablanca.fr.srt"}},
		{name: "a full scan", full: true, want: []string{"Casablanca.de.srt", "Casablanca.en.srt", "Casablanca.fr.srt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the paths examined, and the upserts.
			t.Parallel()

			var examined []string
			check := func(relPath string) (int64, time.Time, error) {
				examined = append(examined, relPath)
				return 11, stamp, nil
			}
			plan, err := planSubtitles(walked, indexed, stored, tc.full, true, nil, check)
			if err != nil {
				t.Fatalf("planSubtitles() = %v, want nil", err)
			}
			if !slices.Equal(examined, tc.want) {
				t.Errorf("planSubtitles() examined %v, want %v — an unchanged file is opened only on "+
					"a full scan, and one the walk could not stat always is", examined, tc.want)
			}
			if got := sidecarSubtitlePaths(plan.upserts); !slices.Equal(got, tc.want) {
				t.Errorf("planSubtitles() upserts %v, want %v", got, tc.want)
			}
			if len(plan.deletes) != 0 {
				t.Errorf("planSubtitles() deletes %v, want nothing", sidecarSubtitlePaths(plan.deletes))
			}
		})
	}
}

// TestPlanSubtitlesRelabels is scenario 9. See the file header.
func TestPlanSubtitlesRelabels(t *testing.T) {
	t.Parallel()

	stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
	indexed := map[string]library.MediaFile{"Casablanca.mp4": {ID: "mf_casablanca", RelativePath: "Casablanca.mp4"}}
	check := func(string) (int64, time.Time, error) { return 10, stamp, nil }

	for _, tc := range []struct {
		name string
		// stored is the row an earlier build wrote for the file at its
		// RelativePath, with the same fingerprint the walk reports.
		stored library.SidecarSubtitle
		full   bool
		// wantUpsert is whether the plan rewrites the row; the rest is what it
		// rewrites it to.
		wantUpsert         bool
		wantLang           string
		wantForced, wantHI bool
	}{
		{
			name:   "an ordinary scan leaves a stale language alone",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.ger.srt", Language: new("ger")},
		},
		{
			name:   "a full scan rewrites the stale language",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.ger.srt", Language: new("ger")},
			full:   true, wantUpsert: true, wantLang: "de",
		},
		{
			// A row whose stored flags are not what the name now gives, as one
			// written under an older reading of the name would be.
			name:   "an ordinary scan leaves a stale flag alone",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.en.forced.srt", Language: new("en")},
		},
		{
			name:   "a full scan sets a forced flag the name now gives",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.en.forced.srt", Language: new("en")},
			full:   true, wantUpsert: true, wantLang: "en", wantForced: true,
		},
		{
			name:   "a full scan clears a hearing-impaired flag the name no longer gives",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.en.srt", Language: new("en"), HearingImpaired: true},
			full:   true, wantUpsert: true, wantLang: "en",
		},
		{
			name:   "a full scan leaves a row whose flags still match alone",
			stored: library.SidecarSubtitle{RelativePath: "Casablanca.en.sdh.srt", Language: new("en"), HearingImpaired: true},
			full:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the upserts, their language and their flags.
			t.Parallel()

			row := tc.stored
			row.MediaFileID, row.Codec, row.SizeBytes, row.ModTime = "mf_casablanca", "subrip", 10, stamp
			stored := map[string][]library.SidecarSubtitle{"mf_casablanca": {row}}
			walked := []walkedSubtitle{{relPath: row.RelativePath, size: 10, modTime: stamp, statted: true}}

			plan, err := planSubtitles(walked, indexed, stored, tc.full, true, nil, check)
			if err != nil {
				t.Fatalf("planSubtitles() = %v, want nil", err)
			}
			if !tc.wantUpsert {
				if len(plan.upserts) != 0 {
					t.Errorf("planSubtitles() upserts %v, want nothing", sidecarSubtitlePaths(plan.upserts))
				}
				return
			}
			if len(plan.upserts) != 1 {
				t.Fatalf("planSubtitles() upserts %+v, want one row", plan.upserts)
			}
			got := plan.upserts[0]
			if got.Language == nil || *got.Language != tc.wantLang || got.Forced != tc.wantForced || got.HearingImpaired != tc.wantHI {
				t.Errorf("planSubtitles() upserts {%s forced=%t hi=%t}, want {%s forced=%t hi=%t}",
					fmtLang(got.Language), got.Forced, got.HearingImpaired, tc.wantLang, tc.wantForced, tc.wantHI)
			}
		})
	}
}

// fmtLang is a language for a failure message: the code, or nil.
func fmtLang(lang *string) string {
	if lang == nil {
		return "nil"
	}
	return *lang
}

// TestPlanSubtitlesOversized is scenario 7. See the file header.
func TestPlanSubtitlesOversized(t *testing.T) {
	t.Parallel()

	indexed := map[string]library.MediaFile{"Casablanca.mp4": {ID: "mf_casablanca", RelativePath: "Casablanca.mp4"}}
	stored := map[string][]library.SidecarSubtitle{"mf_casablanca": {
		{MediaFileID: "mf_casablanca", RelativePath: "Casablanca.de.srt", Codec: "subrip", SizeBytes: 10},
	}}
	walked := []walkedSubtitle{
		{relPath: "Casablanca.de.srt", size: media.MaxSubtitleSidecarBytes + 1, statted: true},
		{relPath: "Casablanca.en.srt", size: media.MaxSubtitleSidecarBytes + 1, statted: true},
	}
	check := func(relPath string) (int64, time.Time, error) {
		t.Errorf("planSubtitles examined %q, want no open of a file the walk measured past the cap", relPath)
		return 0, time.Time{}, nil
	}

	plan, err := planSubtitles(walked, indexed, stored, false, true, nil, check)
	if err != nil {
		t.Fatalf("planSubtitles() = %v, want nil", err)
	}
	if got := sidecarSubtitlePaths(plan.deletes); !slices.Equal(got, []string{"Casablanca.de.srt"}) {
		t.Errorf("planSubtitles() deletes %v, want the stored row of the file now past the cap", got)
	}
	if len(plan.upserts) != 0 || plan.unreadable != 0 || len(plan.failures) != 2 {
		t.Errorf("planSubtitles() = %d upserts, %d unreadable, %d failures; want 0, 0, 2 — a file "+
			"past the cap is a fact about its content, not an unreadable one",
			len(plan.upserts), plan.unreadable, len(plan.failures))
	}
}

// TestPlanSubtitlesBudget is scenario 8. See the file header.
func TestPlanSubtitlesBudget(t *testing.T) {
	// Attributes checked: the examined paths, the upserts, the deletes and
	// the budgeted count.
	t.Parallel()

	// Enough files at the per-file cap to pass the per-root budget: three
	// unsuffixed sidecars per film, each as large as a sidecar may be, over
	// more films than the budget admits. Film 000's SubRip is already stored
	// with the same fingerprint, so the budget has to count a file the plan
	// never opens.
	stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
	const perFile = media.MaxSubtitleSidecarBytes
	admitted := int(maxSubtitleSidecarBytesPerRoot / perFile)
	films := admitted/3 + 2
	indexed := make(map[string]library.MediaFile, films)
	var walked []walkedSubtitle
	for i := range films {
		film := fmt.Sprintf("Film %03d", i)
		indexed[film+".mp4"] = library.MediaFile{ID: "mf_" + film, RelativePath: film + ".mp4"}
		for _, ext := range []string{".ass", ".srt", ".vtt"} {
			walked = append(walked, walkedSubtitle{
				relPath: film + ext, size: perFile, modTime: stamp, statted: true,
			})
		}
	}
	stored := map[string][]library.SidecarSubtitle{
		"mf_Film 000": {{MediaFileID: "mf_Film 000", RelativePath: "Film 000.srt", Codec: "subrip", SizeBytes: perFile, ModTime: stamp}},
	}
	last := fmt.Sprintf("Film %03d", films-1)
	stored["mf_"+last] = []library.SidecarSubtitle{{MediaFileID: "mf_" + last, RelativePath: last + ".ass", Codec: "ass", SizeBytes: 1}}

	var examined []string
	check := func(relPath string) (int64, time.Time, error) {
		examined = append(examined, relPath)
		return perFile, stamp, nil
	}
	plan, err := planSubtitles(walked, indexed, stored, false, true, nil, check)
	if err != nil {
		t.Fatalf("planSubtitles() = %v, want nil", err)
	}

	// The stored, unchanged SubRip of film 000 is one of the admitted files
	// without being examined or upserted, so the budget admits one fewer
	// examination and upsert than files.
	if len(examined) != admitted-1 || len(plan.upserts) != admitted-1 {
		t.Errorf("planSubtitles() examined %d and upserts %d, want %d each — the first files in path "+
			"order up to the budget, the stored one counted but not opened", len(examined), len(plan.upserts), admitted-1)
	}
	sorted := slices.Clone(examined)
	slices.Sort(sorted)
	if !slices.Equal(examined, sorted) || len(examined) > 0 && examined[0] != "Film 000.ass" {
		t.Errorf("planSubtitles() examined %v first, want path order from Film 000.ass", examined[:min(3, len(examined))])
	}
	if got := sidecarSubtitlePaths(plan.deletes); !slices.Equal(got, []string{last + ".ass"}) {
		t.Errorf("planSubtitles() deletes %v, want the stored row of a file past the budget", got)
	}
	if want := len(walked) - admitted; plan.budgeted != want {
		t.Errorf("planSubtitles() budgeted = %d, want %d files refused", plan.budgeted, want)
	}
}

// sidecarSubtitlePaths is the RelativePath of each of subs, in order, and nil
// for none.
func sidecarSubtitlePaths(subs []library.SidecarSubtitle) []string {
	var paths []string
	for _, sub := range subs {
		paths = append(paths, sub.RelativePath)
	}
	return paths
}

// TestSubtitleCodec is scenario 4. See the file header.
func TestSubtitleCodec(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"Casablanca.srt":    "subrip",
		"Casablanca.SRT":    "subrip",
		"Casablanca.en.vtt": "webvtt",
		"Casablanca.Vtt":    "webvtt",
		"Casablanca.ass":    "ass",
		// Folded by ASCII case only (#90): a capital outside ASCII is not
		// one of the three letters whatever Unicode lowercases it to.
		"Casablanca.\u0130ss": "",
	} {
		if got := subtitleCodec(name); got != want {
			t.Errorf("subtitleCodec(%q) = %q, want %q", name, got, want)
		}
	}
}
