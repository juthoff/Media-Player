package naming

import (
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// MaxGenres is the most genres SplitGenres keeps for one title: library's own
// MaxGenres, restated here so a caller splitting genres finds the cap beside
// the function that applies it. library owns the value because RollupGenres
// cuts a series to the same number, and library cannot import this package.
const MaxGenres = library.MaxGenres

// genreSeparators are the characters taggers and scrapers put between two
// genres in one value: "Drama; Thriller", "Action/Adventure", "Krimi, Drama".
const genreSeparators = ";/,"

// SplitGenres turns the genre text a title's source carries into the list the
// index stores (#600). Each line — a ©gen tag, or one .nfo <genre> element —
// is split on genreSeparators and each piece trimmed; a piece that is blank or
// textsafe.VisiblyEmpty is dropped, since a genre that draws nothing would sit in a
// client's filter as an empty chip. A genre named twice, across lines as well
// as within one and compared by library.GenreKey, is kept once with its first
// spelling. Order is the order the source wrote them in, and the list stops at
// MaxGenres. Nil when nothing is left, never an empty slice.
//
// The lines are expected one line each already, as internal/media's
// cleanTagLine leaves them; this function only splits.
func SplitGenres(lines ...string) []string {
	var genres []string
	seen := make(map[string]bool)
	for _, line := range lines {
		for _, piece := range strings.FieldsFunc(line, func(r rune) bool {
			return strings.ContainsRune(genreSeparators, r)
		}) {
			genre := strings.TrimSpace(piece)
			if textsafe.VisiblyEmpty(genre) {
				continue
			}
			key := library.GenreKey(genre)
			if seen[key] {
				continue
			}
			seen[key] = true
			genres = append(genres, genre)
			if len(genres) == MaxGenres {
				return genres
			}
		}
	}
	return genres
}
