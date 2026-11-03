package library

import (
	"cmp"
	"slices"

	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// MaxGenres is the most genres one title carries: a film's, an episode's or a
// series folder's tvshow.nfo list, as naming.SplitGenres cuts them, and a
// series' as RollupGenres cuts the union of its episodes'. A tagger's ©gen
// names one to three; the cap bounds the rows a planted tag or sidecar can
// cost a title and the array a response carries for a series of many
// differently tagged episodes. It is the contract's maxItems
// for the Genres array, which internal/scanner's contract test holds it to.
const MaxGenres = 16

// GenreKey is what two genres are compared by: their text case-folded, so
// "Drama" and "DRAMA" are one genre, and so are "STRASSE" and "Straße". Full
// Unicode folding rather than SQLite's NOCASE, which folds ASCII alone and
// would keep "Komödie" and "KOMÖDIE" apart — the reason both
// naming.SplitGenres and RollupGenres fold in Go rather than leave it to a
// query.
func GenreKey(genre string) string {
	// A Caser carries state between calls and is not safe to share, so each
	// call takes its own; folding a genre is a few dozen bytes of work.
	return cases.Fold().String(genre)
}

// RollupGenres is the genres of a series as its episodes give them: every genre
// any of its episodes carries, ordered by how many episodes carry it, most
// first, and then alphabetically, cut to MaxGenres (#600). It is the whole of
// Series.Genres whenever it names anything; only its nil result lets the
// series fall back to its FolderGenres (ADR 0024). Alphabetically means by the
// language-neutral Unicode collation, ignoring case, so "Ärzte" sorts beside
// "Abenteuer" rather than after "Zombie" as a byte comparison would put it;
// two keys the collation calls equal fall back to byte order, so the result
// is the same on every read.
//
// episodes holds one list per episode, in season and episode order. That order
// is what decides the spelling of a genre two episodes write differently: the
// earliest episode's is kept, so the series reads as its first episode does. A
// genre counts once per episode however often that episode names it. Nil when
// no episode carries any, never an empty slice.
func RollupGenres(episodes [][]string) []string {
	// tally is one genre's standing across the episodes.
	type tally struct {
		key, spelling string
		count         int
	}
	byKey := make(map[string]*tally)
	var order []*tally
	for _, genres := range episodes {
		counted := make(map[string]bool, len(genres))
		for _, genre := range genres {
			key := GenreKey(genre)
			if counted[key] {
				continue
			}
			counted[key] = true
			entry, known := byKey[key]
			if !known {
				entry = &tally{key: key, spelling: genre}
				byKey[key] = entry
				order = append(order, entry)
			}
			entry.count++
		}
	}
	if len(order) == 0 {
		return nil
	}

	// A Collator is not safe for concurrent use either, and a rollup runs per
	// series read, so one is built per call.
	collator := collate.New(language.Und, collate.IgnoreCase)
	slices.SortFunc(order, func(a, b *tally) int {
		return cmp.Or(
			cmp.Compare(b.count, a.count),
			collator.CompareString(a.key, b.key),
			cmp.Compare(a.key, b.key),
		)
	})
	rolled := make([]string, min(len(order), MaxGenres))
	for i := range rolled {
		rolled[i] = order[i].spelling
	}
	return rolled
}
