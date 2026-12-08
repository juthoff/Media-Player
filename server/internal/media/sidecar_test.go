// Tests for ReadSidecar, the reader behind every title description the index
// holds (issue #583).
//
// Every scenario writes a real file under a t.TempDir() root and reads it
// back through the exported function, because what is under test is the
// whole path the scanner takes: the locality check on the relative path, the
// open beneath the root, the size cap, the XML walk, and the cleaning of what
// the walk found. The unexported helpers behind those steps are deliberately
// not reached around; a test on them alone would not say what a scan gets.
//
// Scenarios:
//  1. the plot of each Kodi root element is read — checks: the returned text
//     for a <movie>, <tvshow>, <season> and <episodedetails> file, that the
//     first of several <episodedetails> wins, and that <outline> stands in
//     when <plot> is absent or blank while <plot> wins when both are present
//  2. the text is cleaned on the way out — checks: surrounding whitespace is
//     trimmed, control characters other than newline and tab are dropped —
//     the whitespace controls a title may keep included — a plot past the
//     rune cap is cut to it and one past the byte cap at a whole character,
//     HTML entities inside a plot resolve, a <br> becomes a newline, and a
//     plot the decoder gives up inside yields the outline or nothing rather
//     than the fragment read so far
//  3. the junk Kodi leaves after the root element is ignored — checks: a bare
//     URL after </movie> and a second root element are not errors
//  4. a declared single-byte encoding is honoured and an unknown one refused
//     — checks: the text of an ISO-8859-1 file, that the Windows punctuation
//     in 0x80-0x9F under that label decodes as punctuation, and an error for
//     a label the encoding index does not know
//  5. a file with nothing usable is ErrNoDescription — checks: an empty plot,
//     a root element with no plot or outline, a file that is not XML at all,
//     an empty file, and a root element this package does not know
//  6. a file past the byte cap is refused — checks: ErrSidecarTooLarge for one
//     byte past the cap, and a plot read whole from a file exactly at it
//  7. a path that would leave the root is refused — checks: an error for a
//     relative path with a leading .., and for an absolute one, with nothing
//     opened
//  8. no error carries the path — checks: every error string from the
//     scenarios above against the root and the relative path, since what the
//     scanner logs beside a library name must not be the mount layout
//  9. the genres of the root element are read beside its plot (#600) —
//     checks: repeated <genre> elements come back in document order, one
//     after the plot is still read, one nested deeper than the root's own
//     children is not, a blank one is dropped, a multi-line one is cleaned to
//     a single line, genres alone are a result rather than ErrNoDescription,
//     genres read before the decoder gives up are kept, genres in a second
//     root element are ignored, and the count is capped
//
// Out of scope:
//   - A symbolic link standing where the sidecar was — sidecar_unix_test.go,
//     because creating one is not portable.
//   - The walk deciding which files are sidecars, and the scanner deciding
//     which title each one describes — internal/scanner's own tests.
package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// sidecarCap restates the byte cap ReadSidecar applies, from outside the
// package: a scenario that reads a file exactly this large and one a byte
// larger is what pins the constant to a value rather than to itself.
const sidecarCap = 64 << 10

// descriptionCap restates the rune cap on a returned description, on the
// same terms as sidecarCap.
const descriptionCap = 4000

// genreCap restates how many <genre> elements ReadSidecar returns at most, on
// the same terms as sidecarCap.
const genreCap = 32

// writeSidecar puts content at relPath under root and returns the slash-form
// relative path ReadSidecar wants, creating any directory in between.
func writeSidecar(t *testing.T, root, relPath string, content []byte) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("creating the directory for %s: %v", relPath, err)
	}
	if err := os.WriteFile(full, content, 0o644); err != nil {
		t.Fatalf("writing %s: %v", relPath, err)
	}
	return relPath
}

// assertPathFree fails the test if err names the root or the relative path
// the call was made with — scenario 8, applied to every error the other
// scenarios produce.
func assertPathFree(t *testing.T, err error, root, relPath string) {
	t.Helper()
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), root) {
		t.Errorf("error %q names the library root", err)
	}
	if base := strings.TrimSuffix(filepath.Base(relPath), ".nfo"); base != "" && base != "." &&
		strings.Contains(err.Error(), base) {
		t.Errorf("error %q names the sidecar", err)
	}
}

// TestReadSidecar covers scenarios 1 to 6 and 8. See the file header.
func TestReadSidecar(t *testing.T) {
	t.Parallel()

	// A plot one rune past the cap, built from a multibyte rune so a cut that
	// counted bytes would land mid-character and read back differently.
	long := strings.Repeat("ä", descriptionCap+1)

	// manyGenres is a root element with more <genre> children than the cap,
	// each distinct so a cap applied after deduplication would read the same.
	var manyGenres strings.Builder
	var cappedGenres []string
	manyGenres.WriteString("<movie>")
	for i := range genreCap + 8 {
		genre := "Genre " + strings.Repeat("x", i+1)
		manyGenres.WriteString("<genre>" + genre + "</genre>")
		if i < genreCap {
			cappedGenres = append(cappedGenres, genre)
		}
	}
	manyGenres.WriteString("</movie>")

	cases := []struct {
		name    string
		content string
		// want is the description, when wantErr is nil.
		want string
		// wantGenres is the genres, when wantErr is nil; nil means none.
		wantGenres []string
		// wantErr is the sentinel errors.Is has to match, or nil for success.
		wantErr error
		// wantAnyErr is for a failure that has no sentinel of its own: an error
		// is required, and only its path-freedom is asserted.
		wantAnyErr bool
	}{
		// Scenario 1.
		{
			name:    "a movie's plot",
			content: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><movie><title>Der dritte Mann</title><plot>Ein Schriftsteller sucht in Wien seinen Freund.</plot></movie>`,
			want:    "Ein Schriftsteller sucht in Wien seinen Freund.",
		},
		{
			name:    "a series' plot",
			content: `<tvshow><title>Dark</title><plot>Ein Kind verschwindet in Winden.</plot></tvshow>`,
			want:    "Ein Kind verschwindet in Winden.",
		},
		{
			name:    "a season's plot",
			content: `<season><seasonnumber>1</seasonnumber><plot>Der erste Zyklus.</plot></season>`,
			want:    "Der erste Zyklus.",
		},
		{
			name:    "an episode's plot",
			content: `<episodedetails><title>Geheimnisse</title><plot>Ein Junge verschwindet im Wald.</plot></episodedetails>`,
			want:    "Ein Junge verschwindet im Wald.",
		},
		{
			name: "the first of several episodedetails",
			content: `<episodedetails><plot>Die erste Folge.</plot></episodedetails>` +
				`<episodedetails><plot>Die zweite Folge.</plot></episodedetails>`,
			want: "Die erste Folge.",
		},
		{
			name:    "the outline when there is no plot",
			content: `<movie><outline>Nur ein Satz.</outline></movie>`,
			want:    "Nur ein Satz.",
		},
		{
			name:    "the outline when the plot is blank",
			content: `<movie><plot>   </plot><outline>Nur ein Satz.</outline></movie>`,
			want:    "Nur ein Satz.",
		},
		{
			name:    "the plot over the outline when both are there",
			content: `<movie><outline>Kurz.</outline><plot>Lang und ausführlich.</plot></movie>`,
			want:    "Lang und ausführlich.",
		},
		// Scenario 2.
		{
			name:    "surrounding whitespace is trimmed",
			content: "<movie><plot>\n\t  Ein Satz.  \n</plot></movie>",
			want:    "Ein Satz.",
		},
		{
			name: "control characters are dropped but newlines and tabs stay",
			// The \u200e after "Glocke" is U+200E LEFT-TO-RIGHT MARK, a format character,
			// and is meant to be there; escaped because staticcheck's ST1018 refuses it raw.
			content: "<movie><plot>Erster Absatz.\n\nZweiter\tAbsatz\u0007 mit Glocke\u200e.</plot></movie>",
			want:    "Erster Absatz.\n\nZweiter\tAbsatz mit Glocke.",
		},
		{
			name:    "a plot past the rune cap is cut to it",
			content: "<movie><plot>" + long + "</plot></movie>",
			want:    strings.Repeat("ä", descriptionCap),
		},
		{
			name:    "HTML entities and a break inside the plot",
			content: `<movie><plot>Caf&eacute; &amp; Bar.<br>Zweite Zeile&nbsp;hier.</plot></movie>`,
			want:    "Café & Bar.\nZweite Zeile hier.",
		},
		{
			name: "whitespace controls other than newline and tab are dropped",
			// &#13; is CR; &#133; and \u0085 are both NEL — controls
			// textsafe.StripControlAndBidi keeps for a title.
			content: "<movie><plot>Erste&#13;Zeile und&#133;zweite\u0085Zeile.</plot></movie>",
			want:    "ErsteZeile undzweiteZeile.",
		},
		{
			name: "a plot longer in bytes than the cap is cut at a whole character",
			// 語 is three bytes: 3000 of them are under the rune cap but past the
			// 8 KiB byte cap, so the byte cap is the one that cuts.
			content: "<movie><plot>" + strings.Repeat("語", 3000) + "</plot></movie>",
			want:    strings.Repeat("語", (8<<10)/3),
		},
		{
			name:    "a plot the decoder gives up inside is not stored as a fragment",
			content: `<movie><outline>Kurz.</outline><plot>Ein Satz, dann a < b und weiter.</plot></movie>`,
			want:    "Kurz.",
		},
		{
			name:    "a plot the decoder gives up inside with no outline is nothing",
			content: `<movie><plot>Ein Satz, dann a < b und weiter.</plot></movie>`,
			wantErr: media.ErrNoDescription,
		},
		// Scenario 3.
		{
			name:    "a bare URL after the root element",
			content: "<movie><plot>Ein Satz.</plot></movie>\nhttps://www.themoviedb.org/movie/1092\n",
			want:    "Ein Satz.",
		},
		{
			name:    "a second root element after the first",
			content: `<movie><plot>Ein Satz.</plot></movie><movie><plot>Ein anderer.</plot></movie>`,
			want:    "Ein Satz.",
		},
		// Scenario 4.
		{
			name:    "an ISO-8859-1 declaration",
			content: "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><movie><plot>Caf\xe9 in M\xfcnchen.</plot></movie>",
			want:    "Café in München.",
		},
		{
			name: "windows punctuation under an ISO-8859-1 label decodes as punctuation",
			// windows-1252: 0x96 en dash, 0x93 and 0x94 curly double quotes, 0x80 euro.
			content: "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><movie><plot>1939\x961945 \x93Krieg\x94 f\xfcr 5\x80.</plot></movie>",
			want:    "1939–1945 “Krieg” für 5€.",
		},
		{
			name:       "a UTF-16 declaration is refused rather than read wrongly",
			content:    "\xff\xfe<\x00?\x00x\x00m\x00l\x00 \x00v\x00e\x00r\x00s\x00i\x00o\x00n\x00=\x00\"\x001\x00.\x000\x00\"\x00 \x00e\x00n\x00c\x00o\x00d\x00i\x00n\x00g\x00=\x00\"\x00U\x00T\x00F\x00-\x001\x006\x00\"\x00?\x00>\x00<\x00m\x00o\x00v\x00i\x00e\x00>\x00<\x00p\x00l\x00o\x00t\x00>\x00E\x00i\x00n\x00 \x00S\x00a\x00t\x00z\x00.\x00<\x00/\x00p\x00l\x00o\x00t\x00>\x00<\x00/\x00m\x00o\x00v\x00i\x00e\x00>\x00",
			wantAnyErr: true,
		},
		{
			name:       "an unknown declared charset",
			content:    `<?xml version="1.0" encoding="x-no-such-charset"?><movie><plot>Ein Satz.</plot></movie>`,
			wantAnyErr: true,
		},
		// Scenario 5.
		{
			name:    "an empty plot and nothing else",
			content: `<movie><plot></plot></movie>`,
			wantErr: media.ErrNoDescription,
		},
		{
			name:    "a root element with neither plot nor outline",
			content: `<movie><title>Der dritte Mann</title><year>1949</year></movie>`,
			wantErr: media.ErrNoDescription,
		},
		{
			name:    "a file that is not XML",
			content: "https://www.themoviedb.org/movie/1092\n",
			wantErr: media.ErrNoDescription,
		},
		{
			name:    "an empty file",
			content: "",
			wantErr: media.ErrNoDescription,
		},
		{
			name:    "a root element this package does not know",
			content: `<artist><plot>Ein Satz.</plot></artist>`,
			wantErr: media.ErrNoDescription,
		},
		// Scenario 6.
		{
			name:    "a file one byte past the cap",
			content: padded(`<movie><plot>Ein Satz.</plot></movie>`, sidecarCap+1),
			wantErr: media.ErrSidecarTooLarge,
		},
		{
			name:    "a file exactly at the cap",
			content: padded(`<movie><plot>Ein Satz.</plot></movie>`, sidecarCap),
			want:    "Ein Satz.",
		},
		// Scenario 9.
		{
			name:       "repeated genres in document order",
			content:    `<movie><genre>Drama</genre><genre>Krimi</genre><plot>Ein Satz.</plot></movie>`,
			want:       "Ein Satz.",
			wantGenres: []string{"Drama", "Krimi"},
		},
		{
			name:       "a genre after the plot is still read",
			content:    `<episodedetails><plot>Ein Satz.</plot><genre>Mystery</genre></episodedetails>`,
			want:       "Ein Satz.",
			wantGenres: []string{"Mystery"},
		},
		{
			name:       "a genre nested below the root's own children is ignored",
			content:    `<movie><plot>Ein Satz.</plot><set><genre>Sammlung</genre></set><genre>Drama</genre></movie>`,
			want:       "Ein Satz.",
			wantGenres: []string{"Drama"},
		},
		{
			name:       "a blank genre is dropped",
			content:    `<movie><plot>Ein Satz.</plot><genre>  </genre><genre>Drama</genre></movie>`,
			want:       "Ein Satz.",
			wantGenres: []string{"Drama"},
		},
		{
			name:       "a multi-line genre is cleaned to one line",
			content:    "<movie><plot>Ein Satz.</plot><genre>Science\n\t Fiction\u0007</genre></movie>",
			want:       "Ein Satz.",
			wantGenres: []string{"Science Fiction"},
		},
		{
			name:       "genres without a plot are a result",
			content:    `<tvshow><title>Dark</title><genre>Mystery</genre></tvshow>`,
			wantGenres: []string{"Mystery"},
		},
		{
			name:       "genres read before the decoder gives up are kept",
			content:    `<movie><genre>Drama</genre><plot>Ein Satz, dann a < b und weiter.</plot></movie>`,
			wantGenres: []string{"Drama"},
		},
		{
			name: "genres in a second root element are ignored",
			content: `<episodedetails><plot>Die erste Folge.</plot><genre>Drama</genre></episodedetails>` +
				`<episodedetails><plot>Die zweite Folge.</plot><genre>Komödie</genre></episodedetails>`,
			want:       "Die erste Folge.",
			wantGenres: []string{"Drama"},
		},
		{
			name:       "genres past the cap are dropped",
			content:    manyGenres.String(),
			wantGenres: cappedGenres,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			relPath := writeSidecar(t, root, "Filme/Der dritte Mann (1949).nfo", []byte(tc.content))

			got, err := media.ReadSidecar(t.Context(), root, relPath)

			assertPathFree(t, err, root, relPath)
			switch {
			case tc.wantAnyErr:
				if err == nil {
					t.Fatalf("ReadSidecar() = %+v, nil; want an error", got)
				}
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ReadSidecar() = %+v, %v; want %v", got, err, tc.wantErr)
				}
				if got.Plot != "" || got.Genres != nil {
					t.Errorf("ReadSidecar() returned %+v alongside %v, want an empty sidecar", got, err)
				}
			default:
				if err != nil {
					t.Fatalf("ReadSidecar() = %v, want nil", err)
				}
				if got.Plot != tc.want {
					t.Errorf("ReadSidecar().Plot = %q, want %q", got.Plot, tc.want)
				}
				if !slices.Equal(got.Genres, tc.wantGenres) {
					t.Errorf("ReadSidecar().Genres = %q, want %q", got.Genres, tc.wantGenres)
				}
			}
		})
	}
}

// padded returns content followed by enough XML comment to make the whole
// file exactly size bytes — a legal document of a chosen length, so the cap
// scenarios test the cap and not a parse failure.
func padded(content string, size int) string {
	const openMark, closeMark = "<!--", "-->"
	fill := size - len(content) - len(openMark) - len(closeMark)
	if fill < 0 {
		panic("padded: content already past the size")
	}
	return content + openMark + strings.Repeat("x", fill) + closeMark
}

// TestReadSidecarRefusesEscapes is scenario 7. See the file header.
func TestReadSidecarRefusesEscapes(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	root := t.TempDir()
	writeSidecar(t, outside, "Fremd.nfo", []byte(`<movie><plot>Nicht von hier.</plot></movie>`))

	cases := []struct {
		name    string
		relPath string
	}{
		{name: "a relative path climbing out of the root", relPath: "../" + filepath.Base(outside) + "/Fremd.nfo"},
		{name: "an absolute path", relPath: filepath.Join(outside, "Fremd.nfo")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := media.ReadSidecar(t.Context(), root, tc.relPath)

			if err == nil {
				t.Fatalf("ReadSidecar() = %+v, nil; want a refusal for a path outside the root", got)
			}
			assertPathFree(t, err, root, tc.relPath)
			if strings.Contains(err.Error(), outside) {
				t.Errorf("error %q names the directory the path pointed at", err)
			}
		})
	}
}
