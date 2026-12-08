package naming

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// ClaimSeriesFolders withholds every series folder whose name renders the same
// as another, distinct folder's in folders, and reports each file below it
// under ReasonConfusableSeriesFolder (#414).
//
// folders maps a series folder name to the paths below it, relative to that
// folder — the shape the scanner groups a library root into before calling
// ParseSeries once per key. withheld holds the names to leave out of that
// loop, and unmatched holds every one of their files as a root-relative path,
// the folder joined back on unescaped so it is still the key the scanner's
// own file map holds, sorted by path. A folder with no paths below it is still
// compared, and withheld when it has a lookalike, but adds no entry.
//
// Only the names in folders are compared. A series folder the caller leaves
// out — one an earlier scan indexed under a name since renamed, or one its walk
// never reached — withholds nothing, which is what lets a genuine rename to a
// lookalike spelling be indexed rather than collide with the name it replaced.
//
// Unlike claimSeasonFolders there is no beatsClaim step: two season folders
// claim one number, but two series folders claim nothing beyond their own
// names, so a lookalike pair is the only collision there is, and neither
// spelling is trusted over the other. The folders are grouped by textsafe.RenderedName
// in one pass rather than asking confusableCollision of each in turn, since
// a library root can hold far more series than a series holds season folders.
//
// withheld is nil when no two folders render alike, which is every scan of a
// library without a collision: only the smallest name seen per rendering is
// remembered, and the set is not allocated until a second name turns up. A
// caller can hand it on as it is, since a lookup in a nil map answers false.
//
// Every row carries a Collision: its Group is the byte-smallest folder name
// in its rendering class, so the group a pair is reported under does not
// depend on map order, and its Claimant is the folder the file sits below.
// Both are raw names, unescaped like Path.
//
// Rendering the same means textsafe.RenderedName's comparison, which folds no scripts,
// and no script rule is put on top of it as claimSeasonFolders puts one to its
// winner's title: a folder spelled with letters of another script, such as a
// Cyrillic "Сар" beside "Cap", is a second series rather than a lookalike. The
// package doc says why series folders take no script rule (#503).
func ClaimSeriesFolders(folders map[string][]string) (withheld map[string]struct{}, unmatched []Unmatched) {
	return claimByRendering(folders, ReasonConfusableSeriesFolder, func(name, below string) string { return name + "/" + below })
}

// ClaimShows is ClaimSeriesFolders for the series keyed by show (#601): shows
// maps each ShowKey to the root-relative paths of its files, and the keys whose
// shows render alike are withheld, every one of their files reported
// ReasonConfusableShow at its own path. A Collision's Group and Claimant are
// show keys, which no path can equal, so a show's group never merges with a
// folder's.
func ClaimShows(shows map[string][]string) (withheld map[string]struct{}, unmatched []Unmatched) {
	return claimByRendering(shows, ReasonConfusableShow, func(_, filePath string) string { return filePath })
}

// claimByRendering is the grouping ClaimSeriesFolders and ClaimShows share:
// the names, folders' keys, are compared by textsafe.RenderedName, every name whose
// rendering another name shares is withheld, and each of a withheld name's
// entries is reported under reason at the path pathOf builds from the name and
// the entry.
func claimByRendering(folders map[string][]string, reason string, pathOf func(name, entry string) string) (withheld map[string]struct{}, unmatched []Unmatched) {
	// The smallest name per rendering rather than the first seen, so the Group
	// a collision is reported under does not depend on map order.
	leastByRendering := make(map[string]string, len(folders))
	for name := range folders {
		rendered := textsafe.RenderedName(name)
		least, seen := leastByRendering[rendered]
		if !seen {
			leastByRendering[rendered] = name
			continue
		}
		if withheld == nil {
			withheld = make(map[string]struct{})
		}
		withheld[least] = struct{}{}
		withheld[name] = struct{}{}
		leastByRendering[rendered] = min(least, name)
	}

	for name := range withheld {
		collision := Collision{Group: leastByRendering[textsafe.RenderedName(name)], Claimant: name}
		for _, below := range folders[name] {
			unmatched = append(unmatched, Unmatched{Path: pathOf(name, below), Reason: reason, Collision: collision})
		}
	}

	sortByPath(unmatched)

	return withheld, unmatched
}

// RenderedSet is a set of names held as their renderings — what
// ClaimSeriesFolders groups series folders by — so asking RendersLikeAny of it
// costs one rendering of the name asked about and one lookup, however many
// names the set holds. It is opaque so that nothing but NewRenderedSet can put a
// key in it: a raw name stored there would compare by spelling, not rendering.
// The zero value is an empty set, and a built set never changes, so it is safe
// to copy and to read from several goroutines.
type RenderedSet struct {
	// renderings holds textsafe.RenderedName of every name the set was built from.
	renderings map[string]struct{}
}

// NewRenderedSet renders every name in names once and returns the set of
// renderings. It keeps no reference to names, so a later change to the map
// does not reach the set. A nil or empty names yields the zero RenderedSet.
func NewRenderedSet(names map[string]struct{}) RenderedSet {
	if len(names) == 0 {
		return RenderedSet{}
	}

	renderings := make(map[string]struct{}, len(names))
	for name := range names {
		renderings[textsafe.RenderedName(name)] = struct{}{}
	}

	return RenderedSet{renderings: renderings}
}

// RendersLikeAny reports whether name renders the same as any of the names
// among was built from — the comparison ClaimSeriesFolders groups series
// folders by. The scanner asks it of the series folder of a row this scan no
// longer found, when this scan did not group that folder, against the folders
// this scan withheld: a withheld folder renders like itself, and an indexed
// folder renamed to a third lookalike spelling while the twin stands still
// belongs to the withheld series, so its rows are kept with the rest of it
// (#443).
//
// It renders name alone, and not even that when among is empty — the common
// case, a root with no lookalike series folders at all.
func RendersLikeAny(name string, among RenderedSet) bool {
	if len(among.renderings) == 0 {
		return false
	}

	_, ok := among.renderings[textsafe.RenderedName(name)]

	return ok
}

// RenderedPathSet is RenderedSet for whole relative paths: each path is held
// as its textsafe.RenderedPath, so RendersLikeAnyPath compares two paths segment by
// segment, the way textsafe.EscapeLookalikePath writes one out, rather than as one long
// name whose only trimmed edges are its two ends. It is a type of its own so a
// path rendering and a name rendering can never be asked of the wrong set. The
// zero value is an empty set, and a built set never changes, so it is safe to
// copy and to read from several goroutines.
type RenderedPathSet struct {
	// renderings holds textsafe.RenderedPath of every path the set was built from.
	renderings map[string]struct{}
	// byRunes holds the same renderings grouped by their length in runes, the
	// only ones textsafe.ScriptTwins can pair a path with, so RendersLikeAnyPath's
	// script-twin check walks a handful of candidates rather than the set.
	byRunes map[int][]string
}

// NewRenderedPathSet renders every path in paths once and returns the set of
// renderings. It keeps no reference to paths, so a later change to the map
// does not reach the set. A nil or empty paths yields the zero RenderedPathSet.
func NewRenderedPathSet(paths map[string]struct{}) RenderedPathSet {
	if len(paths) == 0 {
		return RenderedPathSet{}
	}

	renderings := make(map[string]struct{}, len(paths))
	byRunes := make(map[int][]string, len(paths))
	for p := range paths {
		rendered := textsafe.RenderedPath(p)
		if _, seen := renderings[rendered]; seen {
			continue
		}
		renderings[rendered] = struct{}{}
		n := utf8.RuneCountInString(rendered)
		byRunes[n] = append(byRunes[n], rendered)
	}

	return RenderedPathSet{renderings: renderings, byRunes: byRunes}
}

// RendersLikeAnyPath reports whether the relative path p draws the same on
// screen as any of the paths among was built from. The scanner asks it of
// every ordinary report row against the raw paths of the lookalike rows in the
// same root's report, and writes a row that does in the lookalike form too, so a
// symlink named like a claimant plus a variation selector does not draw
// identically beside the claimant's own row (#494).
//
// textsafe.RenderedPath folds no script, so a path whose rendering is a script twin of
// one in the set — equal but for letters swapped one for one across scripts,
// as textsafe.ScriptTwins judges it — counts too. A claimant whose letters are all of
// the path's dominant script, where that script is Latin or one that may
// stand beside it (#533), is written out raw by textsafe.EscapeLookalikePath, and a
// planted "Dаrk/Season 01/02 - Lügen.mp4" with a Cyrillic "а", written raw
// through textsafe.EscapeControlAndBidi beside it, would otherwise draw the same
// (#504). Like textsafe.ScriptTwins elsewhere it over-approximates: two legitimately
// different names of one length in two scripts are both spelled out, which
// costs a row its plain reading and nothing else.
//
// It renders nothing when among is empty — the common case, a root with no
// lookalike rows at all.
func RendersLikeAnyPath(p string, among RenderedPathSet) bool {
	if len(among.renderings) == 0 {
		return false
	}

	rendered := textsafe.RenderedPath(p)
	if _, ok := among.renderings[rendered]; ok {
		return true
	}

	return slices.ContainsFunc(among.byRunes[utf8.RuneCountInString(rendered)], func(other string) bool {
		return textsafe.ScriptTwins(rendered, other)
	})
}

// confusableCollision reports whether any of claimants other than winner
// renders the same as winner under render, and so cannot be told apart from it
// by the household looking at the share or the app. It is asked of the season
// folder names claiming one season number (#399), rendered by textsafe.RenderedName, and
// of the files in one season folder claiming one episode slot, asked once per
// view: shownOnShare (#419), shownWithoutExtension, which folds the extension
// and the number's padding (#423), and shownInApp, which compares the title
// alone (#429). Two further checks follow those three for an episode slot,
// scriptTwinCollision and textsafe.MixedScripts, because textsafe.RenderedName folds no scripts
// and so none of the three views sees a twin spelled in another one (#439).
// A season number gets the same two script questions after its one
// confusableCollision, put to its folders' titles by titleScriptCollision
// (#502).
//
// The winner is set aside by value, not by what it renders to. For a folder
// name that is its bytes; for a seasonFile it is the whole record, so what is
// skipped is the winner itself and a copy of its path handed in twice, which
// stays an ordinary duplicate. Whether claimants includes winner, and where,
// does not change the answer. "01 - Pilot.mkv" beside "01 - Pilot.mp4"
// carries a title with the very same bytes, and comparing titles to exclude
// the winner would skip the twin it is meant to catch.
//
// beatsClaim's last resort is a byte comparison, so between two such names the
// winner is whichever spelling sorts first, and a folder can be named to sort
// first: "Season\r01" beats "Season 01" because a carriage return sorts below a
// space (#399). Nor does it take cleverness: a folder name a Mac writes over
// SMB can arrive decomposed, and "a" plus a combining diaeresis sorts below the
// precomposed "ä" another client wrote, so the Mac's spelling wins (#406). A
// combining grapheme joiner spliced in before that mark draws nothing, so the
// spelling still looks like "ä", and it sorts below the precomposed one just
// the same (#413). Reporting the collision is the only answer that does not
// hand the number to whichever spelling happens to have the lower bytes.
func confusableCollision[T comparable](winner T, claimants []T, render func(T) string) bool {
	rendered := render(winner)

	return slices.ContainsFunc(claimants, func(claimant T) bool {
		return claimant != winner && render(claimant) == rendered
	})
}

// scriptTwinCollision reports whether any of claimants other than winner
// carries a title that is a script twin of winner's — see textsafe.ScriptTwins — and so
// reads the same in the app although it renders differently. It is the fourth
// check resolve puts to the files claiming one episode slot, after the three
// confusableCollision views (#439).
//
// Only the title view is compared. A twin whose title is identical to the
// winner's is already confusableCollision's under shownInApp, and an extension,
// padding or separator difference is folded out of the title before it gets
// here, so a second view would find nothing the first does not. The winner is
// set aside by value exactly as confusableCollision sets it aside, and for the
// same reason: a copy of the winner's own path is not a twin.
func scriptTwinCollision(winner seasonFile, claimants []seasonFile) bool {
	rendered := winner.shownInApp()

	return slices.ContainsFunc(claimants, func(claimant seasonFile) bool {
		return claimant != winner && textsafe.ScriptTwins(rendered, claimant.shownInApp())
	})
}

// titleScriptCollision is the script rule of an episode slot (#439) put to the
// titles of the folders claiming one season number (#502): two such folders
// can never both own it either, so the same two questions are asked of the
// winner's title — whether another claimant's is a script twin of it, and
// whether it mixes scripts beyond what textsafe's restrictiveScriptSets allows.
//
// It asks them of titles, not of whole folder names: the season word is
// always Latin, since cutSeasonWord matches ASCII alone, so a whole name with
// a Cyrillic title would always count as mixed, and "Season 01 - Cap" beside
// "Staffel 01 - Сар" only lines up position by position once the words are cut
// away. A lone claimant is never withheld, and neither is an untitled winner:
// beatsClaim lets the plain "Season 01" beat any titled twin, so it is the one
// form a household can always fall back on. titles holds one entry per
// distinct folder claiming the number, the winner's own among them.
func titleScriptCollision(winner *string, titles []*string) bool {
	if winner == nil || len(titles) < 2 {
		return false
	}

	rendered := textsafe.RenderedName(*winner)
	if textsafe.MixedScripts(rendered) {
		return true
	}

	// INVARIANT: titles includes the winner's own, and any claimant sharing it
	// byte for byte; textsafe.ScriptTwins is false for equal strings, so neither matches.
	return slices.ContainsFunc(titles, func(title *string) bool {
		return title != nil && textsafe.ScriptTwins(rendered, textsafe.RenderedName(*title))
	})
}

// renderedEpisodeName is textsafe.RenderedName for what the app shows of an episode
// file: its extension is cut by stripExtension and the zeros padding its number
// are trimmed, so "02 - Lügen.m4v", "02 - Lügen.MP4" and "002 - Lügen.mp4" all
// render as "2 - Lügen" beside "02 - Lügen.mp4" (#423). The app shows neither
// the extension nor the number as written, and a default Finder or Explorer
// view hides the extension too, so a twin differing only there sorts first and
// takes the slot under the very title the household expects.
//
// The extension is cut by stripExtension rather than at the last dot, the same
// call that reads the episode title, so a suffix it refuses — "Dr. No", a
// ".backup" — stays part of the name and "01 - Dr. No" never matches
// "01 - Dr. Who". Only the leading zeros go, not the whole number: every name
// reaching here parsed a number of at least 1, and every claimant of one slot
// wrote the same value, so a digit is always left in front and the separator
// after it survives textsafe.RenderedName's edge trim. Case within the title stays
// apart, being visible on screen, and so does the separator after the number,
// "01 - Pilot" beside "01- Pilot": that one is left to shownInApp, which
// compares the title the app trims it from (#429).
//
// The title comparison does not make this one redundant. normalizeSeparators
// reads dots as spaces only in a title with no ASCII space or tab in it, so
// "01 - Der Wald.Teil.mkv", whose space after "Der" is a thin space
// (U+2009), is titled "Der Wald Teil", while "01 - Der Wald.Teil.mp4" with a
// plain space is titled "Der Wald.Teil" — yet textsafe.RenderedName draws the thin space
// as a plain one, so a view hiding the extension shows both as
// "1 - Der Wald.Teil".
func renderedEpisodeName(name string) string {
	return textsafe.RenderedName(strings.TrimLeft(stripExtension(name), "0"))
}
