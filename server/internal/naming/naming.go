package naming

import (
	"path"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// ParseMovie derives a film from the path of one file below a movie root.
//
// relativePath is relative to that root and slash-separated. Only the base name
// is read: a movie root holds files, so reaching for the containing folder
// would be right for one library layout and wrong for the one this server is
// built around.
//
// A folder-name fallback for a one-folder-per-film layout ("Blade Runner
// (1982)/movie.mp4") was considered and declined (#53). This package is
// deliberately conservative about guessing — see the package comment — and a
// fallback that only rescues a file named badly when the folder happens to be
// named well is exactly that: it would title "Blade Runner (1982)/movie.mp4"
// correctly while leaving an equally badly-named file directly under the root
// unmatched, an inconsistency with no rule behind it other than which layout
// happened to be used. The cost is documented, not hidden: naming the folder
// well does not rescue a file named badly, because only the base name is ever
// read. What does rescue one is a title tag inside the file, which applies to
// every layout alike — but that is internal/scanner's to apply, field by field
// over this function's answer (#599); nothing here reads a tag.
//
// Exactly one of the two results is meaningful. The Unmatched is nil when the
// film was parsed, and otherwise says why the path could not be placed. A
// caller with a usable title tag may index the film anyway, except on
// ReasonPathNotRelative, which refuses the path rather than its name.
func ParseMovie(relativePath string) (ParsedMovie, *Unmatched) {
	cleaned, ok := cleanRelative(relativePath)
	if !ok {
		return ParsedMovie{}, &Unmatched{Reason: ReasonPathNotRelative}
	}

	// textsafe.StripControlAndBidi runs here over the whole name, ahead of stripExtension,
	// not for the extension boundary any more — since #334, stripExtension
	// scrubs its own candidate suffix before judging its length, so a
	// character appended right after a real extension can no longer push it
	// past maxExtensionLength regardless of what runs first here — and not
	// for a character sitting in the title either, which parseTitleAndYear's
	// own first statement already reaches on its own.
	//
	// What only this pre-scrub still reaches is a removable character sitting
	// in front of the name's only dot: unscrubbed, stripExtension finds that
	// dot at whatever raw byte offset it sits at and reads past the character
	// to a real suffix; scrubbed first, the character is gone and the dot can
	// end up at index 0 instead, which stripExtension reports as a name that
	// is nothing but an extension (ReasonNoTitle) rather than one with a
	// title after a short leading segment. A zero-width space (U+200B)
	// immediately before the only dot in "<U+200B>.Mr Robot" verifies both
	// ways: scrubbed first (here), it is ReasonNoTitle; read raw, dot lands
	// past the character and "Mr Robot" would survive as a title instead.
	// parseTitleAndYear scrubs again regardless, which is a no-op the second
	// time over a name that already had it done once (#312, #334).
	title, year := parseTitleAndYear(stripExtension(textsafe.StripControlAndBidi(path.Base(cleaned))))
	if title == "" {
		return ParsedMovie{}, &Unmatched{Path: cleaned, Reason: ReasonNoTitle}
	}

	return ParsedMovie{Title: title, Year: year}, nil
}

// Override is everything a caller hands ParseSeries beyond the paths
// themselves: the numbering mode it forces for whichever seasons it names, in
// place of resolveMode; the one opt-in that widens which folders are seasons at
// all (BareSeasonFolders); and what each file embeds about its own season,
// episode and title (Embedded), which outranks the path. Its zero value asks
// for none of the three.
//
// It carries no dependency on internal/config: a caller reads whatever
// configuration format it likes and hands this package the resolved values,
// the same way filePaths itself arrives as an already-collected list rather
// than a filesystem this package walks itself.
//
// Naming NumberingAbsolute is not a guarantee that a season resolves absolute:
// see seasonGroup.resolve's own doc for the one case this package refuses
// regardless of what Override asks for.
type Override struct {
	// Series is the mode every season in the series takes unless Seasons
	// names it specifically. The zero value means no series-wide default —
	// only the seasons Seasons names are overridden.
	Series library.NumberingMode
	// Seasons overrides one season by its folder-derived number, and wins
	// over Series regardless of what Series says. A season number absent
	// from this map falls back to Series, then to detection.
	//
	// An entry holding the zero value wins too, and means detection: it takes
	// that one season out of Series' reach without forcing anything on it.
	// internal/config never produces one — it requires a mode on every season
	// it lists — so this is a shape only a direct caller of this package can
	// build.
	Seasons map[int]library.NumberingMode
	// BareSeasonFolders lets a folder named with a bare number and a title —
	// "04 - The Final Case" — be read as a season beside the "Season 04" /
	// "Staffel 04" form, which is read either way (#613). Not a numbering
	// mode: it rides here because Override is already the per-call setting
	// every caller passes, and a field of its own leaves every call that does
	// not set it reading exactly as before. See parseBareSeasonFolder for the
	// shape and groupBySeason for the rule that a series holding any word-form
	// folder reads no bare one.
	BareSeasonFolders bool
	// Embedded holds what each file's own metadata says, keyed by the path
	// exactly as it is handed in filePaths. Not a numbering mode either: it
	// rides here for the reason BareSeasonFolders does, and a nil map — every
	// untagged library — leaves every file to its path. See Embedded for what
	// each field outranks, and groupBySeason for the scopes no tag can leave.
	Embedded map[string]Embedded
}

// ParseSeries resolves one series folder in full: its title, each season
// folder's number and numbering mode, every episode's resolved number, and
// every path below it that could not be placed.
//
// folderName is the directory directly below a series root — the series'
// natural key, and so a single path segment. filePaths are the media files
// below it, relative to that folder ("Staffel 01/01 - Titel.mp4"), in any
// order.
//
// The whole series is the unit because the rules need it. Deciding how one
// season folder is numbered requires the previous season's highest number, and
// "previous" requires the seasons in order; taking one folder at a time would
// put both on the caller, where getting either wrong produces a wrong answer
// rather than a failure. Everything returned is ordered, and the ordering does
// not depend on the order filePaths arrived in.
//
// A folderName that is not a single relative segment is refused outright: the
// series is returned empty and every path below it is reported. It is the
// prefix of every path this function builds, so validating it here is what
// makes the containment promise a property of this package rather than an
// obligation on its callers.
//
// The series title is never empty, and never made only of characters this
// package recognises as invisible: a folder name that parses to no title falls
// back through the two further stages seriesTitle holds, whose doc has the
// chain and the reasons for it.
//
// Every path handed in comes back exactly once, either as an episode or as an
// unmatched file — counting a path handed in twice as two paths.
//
// A season number whose owning folder has a lookalike — a second folder
// claiming the number under a name that renders the same — is withheld rather
// than resolved: every file under every folder claiming it comes back
// ReasonConfusableSeasonFolder and no ParsedSeason carries the number, so a
// caller that writes only what is returned leaves whatever it indexed for that
// season untouched. A withheld season still anchors the season after it, from
// the highest number written across all of its claimants, so withholding one
// season never renumbers the next (#399). The episode slot's script rule
// applies here too, to folder titles rather than whole names: a titled winner
// is withheld when another claimant's title differs from its own only by
// letters of another script, or when its own title is spliced from two
// scripts, provided some other folder claims the number at all (#502).
//
// The same holds one level down: an episode slot whose winning file has a
// lookalike in the same season folder is withheld, every file claiming it
// coming back ReasonConfusableEpisode, and a season left with no episode at
// all still anchors the next from the numbers written on its files (#419). A
// twin under the same name with only a different extension or padding counts as
// a lookalike too, since the app shows neither (#423), and so does one whose
// title differs from the winner's only by letters of another script, or a
// winner whose own title is spliced from two scripts (#439).
//
// Both kinds of withholding are reported back, not only through the unmatched
// files: WithheldSeasons and WithheldEpisodes name the season numbers and slots
// left out, so a caller can tell a season or episode withheld from one the
// household removed (#443).
//
// override.BareSeasonFolders also reads a folder named with a bare number and
// a title as a season, unless some folder in the series carries the season
// word, in which case every bare folder's files come back
// ReasonBareSeasonBesideExplicit (#613). On a truncated call that sees no such
// folder, every bare season is withheld rather than read, its files coming
// back ReasonBareSeasonIncomplete and its number in WithheldSeasons, because
// the folder that would have refused it may be among the files not handed in.
//
// override.Embedded places each file it names by what the file embeds rather
// than by its path, field by field (#599): an embedded season puts the file in
// that season wherever it sits below folderName, an embedded episode number
// replaces the filename's digits, and an embedded title that EmbeddedTitle
// accepts replaces what followed them. A file with no entry, or a field the
// entry leaves nil, is read off its path exactly as without one. A tagged
// episode number is season-relative by definition: it never reads as absolute,
// so its AbsoluteNumber is nil, and it has no say in its season's mode, though
// it still counts toward the anchor the next season reads. Two scopes no tag
// can leave or enter: a file inside a withheld season folder stays reported
// with that folder's reason, and a file whose tag names a withheld season
// number is reported with that number's reason rather than placed —
// groupBySeason has the detail. A path that is not relative is refused
// whatever it carries.
//
// override forces the numbering mode for whichever seasons it names, in place
// of this function's own detection; its zero value overrides nothing. A season
// holding only tagged files is the exception: it has no filename numbers to
// read either way, and resolves season-relative whatever the override asks. A
// forced mode changes only how that season's own numbers are read: the anchor
// it leaves for the next season is the highest number as written rather than
// the resolved one, so forcing one season never renumbers the one after it. See
// the package comment's "The anchor is the number as written" for why that
// distinction exists at all.
//
// truncated tells this call that filePaths is not necessarily every file below
// folderName — a caller may have bounded how much it hands over in one call,
// or simply have no way to enumerate part of what folderName holds. This
// package has no way to tell a season that is genuinely
// absent from one that was merely never handed in, so when truncated is true
// the anchor chain below is never advanced: every season resolves as though it
// were the first, rather than risk chaining off a neighbour that may or may
// not have existed. A season-relative reading is unaffected either way, since
// it never consults the anchor; a season that would otherwise have resolved
// absolute instead comes back ambiguous — the same "surface it, don't guess
// it" trade this package already makes for a number it cannot place at all.
func ParseSeries(folderName string, filePaths []string, truncated bool, override Override) (ParsedSeries, []Unmatched) {
	folder, ok := cleanSegment(folderName)
	if !ok {
		return ParsedSeries{}, rejectAll(filePaths)
	}

	// year rides beside whichever title seriesTitle settles on, and never
	// twice: parseTitleAndYear returns a nil year with an empty title, so a
	// folder-name fallback that still spells "(1982)" carries no year of its
	// own to double it.
	parsedTitle, year := parseTitleAndYear(folder)
	parsed := ParsedSeries{FolderName: folder, Title: seriesTitle(folder, parsedTitle), Year: year}

	groups, withheldSeasons, unmatched := groupBySeason(folder, filePaths, truncated, override.BareSeasonFolders, override.Embedded)
	parsed.WithheldSeasons = withheldSeasons

	prevMax := 0
	for _, group := range groups {
		forced := override.Series
		// Comma-ok rather than a non-empty test: a season present in Seasons
		// wins over Series even carrying the zero value, which falls back to
		// detection for that one season alone.
		if mode, ok := override.Seasons[group.number]; ok {
			forced = mode
		}

		// A withheld season has already had every file reported, so there is
		// nothing to resolve — but it still anchors the season after it, as
		// does a season whose every slot resolve withheld. Were either skipped,
		// a lookalike beside season 1 would quietly renumber an untouched
		// season 2 as well as withholding what it collided with (#399, #419).
		if !group.withheld {
			// groups is already in season order and resolve sorts its slots, so
			// appending keeps WithheldEpisodes ordered without a sort of its own.
			unmatched = appendResolved(&parsed, unmatched, group, prevMax, forced)
		}

		// The anchor is the highest number as written, not the highest
		// resolved: for an absolute season those differ, and it is the written
		// one that the next season continues from. It is replaced rather than
		// accumulated, so a short season lowers it — which is what "the maximum
		// of the previous season" means. anchorsNext decides which seasons get
		// to replace it.
		if anchorsNext(group.number, truncated) {
			prevMax = group.highest
		}
	}

	sortByPath(unmatched)

	return parsed, unmatched
}

// appendResolved resolves group against prevMax and forced, appends the season
// it yields, if any, to parsed.Seasons and its withheld slots to
// parsed.WithheldEpisodes, and returns unmatched with the files it rejected
// appended. group is never a withheld one: such a group has nothing to resolve.
func appendResolved(parsed *ParsedSeries, unmatched []Unmatched, group *seasonGroup, prevMax int, forced library.NumberingMode) []Unmatched {
	season, withheldSlots, rejected := group.resolve(prevMax, forced)
	unmatched = append(unmatched, rejected...)

	if season != nil {
		parsed.Seasons = append(parsed.Seasons, *season)
	}

	parsed.WithheldEpisodes = append(parsed.WithheldEpisodes, withheldSlots...)

	return unmatched
}

// anchorsNext reports whether the season numbered number sets the anchor the
// season after it is read against.
//
// Season 0 never does, because specials are numbered independently of the run
// of episodes, so a bonus disc must not decide how season 1 reads. A truncated
// call never anchors at all, for the reason ParseSeries' truncated doc gives.
// Whether the season was withheld is deliberately not asked: a withheld season
// still anchors, so a lookalike beside one season cannot renumber the next
// (#399, #419).
func anchorsNext(number int, truncated bool) bool {
	return number > 0 && !truncated
}

// seriesTitle is the title ParseSeries stores for a series folder: parsed when
// parseTitleAndYear made something of the folder name, else the folder name
// scrubbed and collapsed, else the folder name marked. folder is the cleaned
// segment and parsedTitle is what parseTitleAndYear returned for it.
//
// The result is never empty, and never made only of characters this package
// recognises as invisible. A pass-through and two fallback stages, each
// reached only when the one before it yielded nothing that renders: a folder
// name that parses to no title falls back to itself scrubbed and collapsed,
// and one that is nothing but characters this package would elsewhere strip,
// trim or collapse — the two kept zero-width joiners among them, whitespace of
// every kind, the default-ignorables outside category Cf such as the Hangul
// fillers, and the blank glyphs — leaves even that rendering as nothing and
// falls back to itself marked instead of stripped or collapsed, one U+FFFD per
// rune (#382, #386, #420, #451). A folder named in a no-break space, a
// bare space or a Hangul filler alone therefore comes back as a mark that draws
// as something, not as a blank tile. ParsedSeries.Title's doc carries the same
// chain from the field's side, and ParsedMovie.Title's says why a series,
// unlike a film, cannot simply be reported instead.
//
// Its own function rather than three assignments inline in ParseSeries, so that
// the stages nest structurally — each return is the guard the next stage stands
// behind — and the precondition the marking relies on is a property of the
// function below rather than a claim about its caller (#389).
func seriesTitle(folder, parsedTitle string) string {
	// != "" rather than !textsafe.VisiblyEmpty, and not an oversight beside the guard
	// below: parseTitleAndYear already returns "" for a title that renders as
	// nothing (#342), so the two tests are the same test here.
	if parsedTitle != "" {
		return parsedTitle
	}

	// A folder named only in separators — "..." or "---" — normalises away to
	// nothing, and one named only in control or bidi-formatting characters
	// does too, as does one named only in the zero-width joiners the title
	// rules keep elsewhere, which the title trim takes off at either edge
	// (#387) and which parseTitleAndYear refuses whatever is left of (#342),
	// and so does one named only in the Hangul fillers or the other
	// default-ignorables outside category Cf, which the trim takes on the
	// same terms (#420), and so does one named only in the blank glyphs
	// textsafe's isBlankGlyph names, which it takes as well (#451). A series always has
	// a folder to show, so it falls back to the folder name scrubbed and
	// collapsed rather than indexed under a blank, which would sort first in
	// the title index and render as an unclickable tile. textsafe.SingleLine
	// is that scrub and collapse in one call, collapsing through
	// strings.Fields the same as every other title in this package: a folder
	// of nothing but whitespace-control characters leaves nothing behind once
	// those are recognised as the separators they are, which is exactly the
	// blank tile this fallback exists to avoid. A folder of nothing but kept
	// joiners, those default-ignorables or the blank glyphs comes out of this
	// scrub non-empty by design — none is dropped, and none is whitespace for
	// strings.Fields — and still renders as nothing, which is why the test
	// below asks textsafe.VisiblyEmpty rather than != "" and routes such a folder on to
	// the marking (#382, #420, #451).
	title := textsafe.SingleLine(folder)
	if !textsafe.VisiblyEmpty(title) {
		return title
	}

	// Nothing that renders survived the scrub, so there is no title left to
	// scrub and this is the one fallback that marks rather than removes —
	// every caller elsewhere in this package can afford to drop these
	// characters because something else in the name survives to be the
	// title, and here nothing does. Marked rather than kept verbatim: an
	// unterminated directional override reorders whatever renders after it,
	// not just the characters inside the string it came from, so a folder that
	// is a bidi override alone would still spoof its own surroundings if it
	// reached a client unmarked. The joiners are marked here too, the one
	// place in the package they are marked rather than kept as content or
	// trimmed off an edge (#387): a title of one joiner is the same invisible
	// tile an empty one would be, and with nothing visible beside it there is
	// no word for the marking to corrupt (#382). So is whitespace, control or
	// not, the one
	// place in the package it is marked rather than collapsed: a folder named
	// in a lone space, no-break or otherwise, has nothing for that space to
	// keep apart, and left standing it is the blank tile this fallback exists
	// to avoid (#386). So is a default-ignorable outside category Cf — a
	// Hangul filler, U+034F, a lone variation selector: content beside a
	// letter elsewhere, it has nothing here to sit beside (#420). So, last, is
	// a blank glyph such as U+2800 BRAILLE PATTERN BLANK: a symbol that draws
	// an empty cell, left standing it is that same blank tile (#451).
	//
	// folder rather than title, and only safe because this line stands behind
	// the return above: title is folder scrubbed and collapsed, so nothing
	// rendering in it means nothing rendering in folder either — which is
	// also what lets the marking mark every rune it finds without asking what
	// each one is next to.
	return markControlAndBidi(folder)
}

// rejectAll reports every path as not being below the library root, which is
// what a series folder that is not a single relative segment makes all of them.
func rejectAll(filePaths []string) []Unmatched {
	if len(filePaths) == 0 {
		return nil
	}

	return slices.Repeat([]Unmatched{{Reason: ReasonPathNotRelative}}, len(filePaths))
}

// sortByPath orders unmatched by Path, byte by byte. The sort is not stable:
// rows sharing a Path — a path handed in twice, or the pathless
// ReasonPathNotRelative rows — are not held to the order they arrived in.
func sortByPath(unmatched []Unmatched) {
	slices.SortFunc(unmatched, func(a, b Unmatched) int { return strings.Compare(a.Path, b.Path) })
}

// cleanSegment normalises a name that has to be a single directory below a
// root, and reports whether it is one.
//
// It is stricter than cleanRelative by exactly one rule — no separator — which
// is what a series folder is: the directory a series is, rather than a path to
// one.
func cleanSegment(name string) (string, bool) {
	cleaned, ok := cleanRelative(name)
	if !ok || strings.Contains(cleaned, "/") {
		return "", false
	}

	return cleaned, true
}

// ValidFolderName reports whether name has the shape a real series folder can
// have — the same single-segment shape cleanSegment enforces on a folder this
// package is handed, plus one rule cleanSegment does not need: no leading or
// trailing whitespace.
//
// The extra rule is for this function's caller rather than for ParseSeries.
// The scanner's folder key is the literal, uncleaned segment strings.Cut
// takes off a relative path (internal/scanner's series.go), so an override
// naming a folder is matched character-for-character against whatever the
// filesystem returned — cleanSegment's path.Clean never touches whitespace,
// so " Foo" and "Foo" already compare unequal there. A config entry padded
// with whitespace is therefore not invalid the way "/" is — it can, in
// principle, name a folder that really is padded — but nobody types a config
// value that way on purpose, and this package would rather internal/config
// name the mistake than let a pure typo pass validation and then silently
// match nothing at scan time (see internal/config's numbering-override
// validation, and #306 for the scan-time half of that same gap).
//
// This is a name-shape check only. It says nothing about whether name is a
// mode this package or internal/config would let an operator force — see
// this package's own doc, "Forcing the mode instead of detecting it", for why
// ParseSeries and this function both leave that to the caller.
func ValidFolderName(name string) bool {
	cleaned, ok := cleanSegment(name)
	return ok && strings.TrimSpace(cleaned) == cleaned
}

// cleanRelative normalises a slash-separated path and reports whether it stays
// below the root it was given relative to.
//
// The empty string, an absolute path, and one climbing out with ".." are all
// refused rather than repaired. Nothing upstream should produce any of them,
// and refusing here is what makes "no mount point reaches a stored path" a
// property of this package instead of a habit of its callers.
//
// The cleaning is lexical, so the result is a key rather than a safe path to
// open: "Season 01/../x.mp4" cleans to "x.mp4", which names a different file if
// the season folder is a symlink. A walk never produces an interior "..", and
// resolving symlinks belongs to whatever opens the file.
func cleanRelative(p string) (string, bool) {
	if p == "" || path.IsAbs(p) {
		return "", false
	}

	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}

	return cleaned, true
}
