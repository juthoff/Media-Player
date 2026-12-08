package naming

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/juthoff/Media-Player/server/internal/library"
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

	// StripControlAndBidi runs here over the whole name, ahead of stripExtension,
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
	title, year := parseTitleAndYear(stripExtension(StripControlAndBidi(path.Base(cleaned))))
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
	// != "" rather than !visiblyEmpty, and not an oversight beside the guard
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
	// isBlankGlyph names, which it takes as well (#451). A series always has
	// a folder to show, so it falls back to the folder name scrubbed and
	// collapsed rather than indexed under a blank, which would sort first in
	// the title index and render as an unclickable tile. Collapsed through
	// strings.Fields the same as every other title in this package: a folder
	// of nothing but whitespace-control characters leaves nothing behind once
	// those are recognised as the separators they are, which is exactly the
	// blank tile this fallback exists to avoid. A folder of nothing but kept
	// joiners, those default-ignorables or the blank glyphs comes out of this
	// scrub non-empty by design — none is dropped, and none is whitespace for
	// strings.Fields — and still renders as nothing, which is why the test
	// below asks visiblyEmpty rather than != "" and routes such a folder on to
	// the marking (#382, #420, #451).
	title := strings.Join(strings.Fields(StripControlAndBidi(folder)), " ")
	if !visiblyEmpty(title) {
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

// seasonGroup is one season folder's files, collected before any of them are
// numbered, together with every file whose embedded season places it in that
// season from elsewhere. The numbering rules are per folder, so nothing can be
// resolved until every file below the folder has been seen.
//
// A withheld group is the exception: it stands for a season number rather than
// a folder, spans every folder that claimed the number, and carries nothing but
// number and highest — see withheld.
type seasonGroup struct {
	// number is the season number from the folder name, or from the embedded
	// season of the files groupBySeason placed by their tags — every claiming
	// folder's, for a withheld group, since they all parsed to it.
	number int
	// folderName is the directory name that won the folder for this number.
	// Empty for a withheld group, where no folder won it, and for a season only
	// embedded tags name, where no folder claimed it.
	folderName string
	// title is what that folder name carried beyond the number. Nil wherever
	// folderName is empty.
	title *string
	// files are the files inside it, in the order the caller's paths sorted in,
	// so that every tie is broken the same way on every run. Empty for a
	// withheld group, whose files were all reported instead.
	files []seasonFile
	// highest is the largest number written on one of those files, and the
	// anchor the next season is compared against — except on a truncated call,
	// where no season anchors the next one at all. Zero when none of them
	// yielded a number. For a withheld group, which has no files, it is the
	// largest number written on any file under any claiming folder instead.
	//
	// It counts every file that yielded a number, including one later dropped
	// as a duplicate or withheld as a lookalike — either carries the same
	// written number as a file it competed with, so neither is the reason this
	// value moved unless the whole slot was withheld, and then the anchor still
	// reads as the household wrote it.
	highest int
	// withheld marks a season number whose claiming folders collided under
	// lookalike names (seasonClaim.confusable). Such a group holds no files —
	// each one was reported instead — and survives only so that highest still
	// anchors the next season; ParseSeries resolves nothing from it. highest
	// then spans every claiming folder, not one, so the anchor does not depend
	// on which of them sorted first.
	withheld bool
}

// seasonFile is one file inside a season, with the number and title read off
// its name or out of its own tags.
//
// INVARIANT: every field is derived from path and that path's one Embedded
// entry, so two values are equal exactly when they describe the same file.
// confusableCollision and scriptTwinCollision rely on that to set the winner
// aside by value; a field that could differ between two copies of one file
// would change which claimants they compare.
type seasonFile struct {
	// path is the file's path relative to the library root.
	path string
	// name is the filename as written, the last segment of path and extension
	// included. shownOnShare and shownWithoutExtension render it when two files
	// claim one episode slot; the renderers decide which parts of it count.
	name string
	// written is the number as it appears at the front of the filename, or the
	// file's embedded episode number when tagged is set.
	written int
	// anchor is what the file contributes to its season's highest: the number
	// at the front of the filename whenever there is a usable one, tagged or
	// not, and the embedded episode number only for a name with none. See
	// episodeOf for why the anchor does not follow the tag.
	anchor int
	// title is the title the app shows (ParsedEpisode.Title) — the embedded one
	// when EmbeddedTitle accepts it, otherwise what followed the number — and
	// what shownInApp renders (#429).
	title string
	// tagged is whether written came from the file's embedded episode number.
	// Such a number is season-relative by definition, so resolve neither lets
	// it decide the folder's mode nor transforms it.
	tagged bool
}

// slot is the season-relative number f is stored under and the absolute number
// kept beside it, given the season's anchor and resolved mode: resolveNumber's
// answer for a number read off the filename, and the number untouched with no
// absolute one for an embedded episode number, which is season-relative
// already.
func (f seasonFile) slot(prevMax int, mode library.NumberingMode) (int, *int) {
	if f.tagged {
		return f.written, nil
	}
	return resolveNumber(f.written, prevMax, mode)
}

// shownOnShare is the file as a share listing draws it, extension and all
// (#419). It is one of the views resolve compares a slot's claimants by.
func (f seasonFile) shownOnShare() string {
	return renderedFileName(f.name)
}

// shownWithoutExtension is the file as a share listing that hides extensions
// draws it, with the padding on its number set aside too (#423).
func (f seasonFile) shownWithoutExtension() string {
	return renderedEpisodeName(f.name)
}

// shownInApp is the episode title as the app draws it. Every claimant of one
// slot wrote the same number, so the title is all the app shows that could
// tell them apart; the separator after the number and the punctuation at the
// title's edges are already gone from it (#429). It goes through renderedName
// because the title is neither in NFC nor stripped of every rune that draws
// nothing — the title scrub keeps the two joiners between letters, a combining
// grapheme joiner and a variation selector — so a decomposed or joiner-spliced
// twin still folds here. It is also the title scriptTwinCollision and
// mixedScripts read, so the script rules judge exactly what the app would show
// rather than invisible runes a twin could pad its title with (#439).
func (f seasonFile) shownInApp() string {
	return renderedName(f.title)
}

// seasonClaim is a folder's bid to own a season number, kept while the bids are
// still being compared.
type seasonClaim struct {
	// folderName is the directory name that made the bid.
	folderName string
	// title is whatever it carried beyond the number, which is what decides the
	// bid: a folder with no title is the plain form of the season.
	title *string
	// confusable marks a season number whose winning folder has a lookalike: a
	// differently-spelled folder claiming the same number whose name renders the
	// same — see confusableCollision — or, under the script rule, a winning
	// title that another claimant's twins across scripts or that mixes scripts
	// itself — see titleScriptCollision (#502). groupBySeason then reports every file
	// under every folder claiming the number rather than trusting beatsClaim's
	// winner, because a household cannot tell which of two indistinguishable
	// names it actually created, and the tie-break between them is a byte
	// comparison anyone with write access to the share can choose to win (#399).
	confusable bool
}

// groupBySeason sorts every path below a series folder into the season folder
// that owns it, reporting the ones that do not stay below the series folder or
// have no season folder directly above them (both judged by seasonFolderOf),
// whose filename yields no usable number (judged by writtenNumber), whose
// folder lost a season number to another folder, or whose season number is
// claimed under lookalike folder names.
//
// That last case reports every file under the number, the winning folder's
// included, and leaves behind a withheld group carrying only the number's
// anchor; the caller must skip resolving it but still chain off its highest.
// Every number withheld that way also comes back in withheld, ascending — read
// off the claims rather than the groups, since a withheld number whose files
// yield no episode number has no group at all. Each of those rows carries a
// Collision whose Group is the series folder joined to the season folder
// beatsClaim picked, and whose Claimant is the series folder joined to the
// file's own season folder, so every file below one folder shares a claimant.
// Every other row this function reports carries the zero Collision.
//
// allowBare is Override.BareSeasonFolders. It is applied to the series as a
// whole rather than per folder: when any path sits below a folder the word form
// reads, at any depth, no folder is read in the bare form, and a file whose
// folder only the bare form would have read is reported
// ReasonBareSeasonBesideExplicit rather than ReasonNoSeasonFolder, so the
// household sees which rule refused it. When no such path is present but
// truncated is set, the word-form folder may be among the files never handed
// in, so every bare season is withheld instead — its files reported
// ReasonBareSeasonIncomplete, its number in withheld and a withheld group left
// to anchor the next season, exactly as for a lookalike-withheld number.
//
// embedded is Override.Embedded, and each field of a file's entry outranks
// what the path says (#599). An embedded season places the file in that
// season whatever folder it sits in, or none — loose in the series folder,
// nested deeper, below a folder that lost its number or a bare folder turned
// away — and a season no folder claims is grouped with no folder name or
// title. Two scopes no tag can leave or enter: a file inside a folder whose
// season is withheld stays reported with that folder's reason, so a share
// writer cannot tag their way out of a lookalike collision; and a file whose
// tag names a withheld season number is reported with that number's reason —
// ReasonConfusableSeasonFolder, its Collision grouping it with the folder
// beatsClaim picked, or ReasonBareSeasonIncomplete — rather than writing into
// a season this call leaves alone. The episode number and title outrank the
// filename's as episodeOf reads them. A file tagged with a season but no
// episode keeps its filename's number, and that number joins the target
// season's mode detection like any other written there: a stray "05 - x.mp4"
// tagged into an absolutely numbered season can tip its mode, exactly as the
// same file dropped into that season's folder would. A file tagged into a
// different season than its folder's makes no bid for the folder's number
// (claimSeasonFolders).
//
// The groups come back ascending by season number (seasonOrder), which is what
// makes the season order a property of ParseSeries rather than of however the
// disk was walked.
func groupBySeason(seriesFolder string, filePaths []string, truncated, allowBare bool, embedded map[string]Embedded) (groups []*seasonGroup, withheld []int, unmatched []Unmatched) {
	// Sorting up front is what makes the tie-breaks deterministic: the first
	// file to claim an episode number keeps it — unless a lookalike of it
	// claims the number too, see resolve — decided by this order rather than by
	// the order the caller walked the disk in.
	sorted := slices.Sorted(slices.Values(filePaths))

	// One word-form folder anywhere in the series turns every bare one away, so
	// "01 - Extras" beside "Season 01" never competes for the number (#613).
	// Asked of every path's first segment rather than through seasonFolderOf,
	// so a word-form folder with nothing directly inside it — "Season
	// 01/Disc 1/01.mp4" — counts too. Decided once, up front, and handed to
	// claimSeasonFolders and the loop below alike so the two keep reading paths
	// through the same filter (#407).
	explicit := slices.ContainsFunc(sorted, inWordSeasonFolder)

	// A truncated list may have cut off exactly the word-form folder that would
	// have turned the bare ones away — "0" sorts before "S", so it is the bare
	// folders a cap keeps. Rather than guess, every bare season is withheld for
	// the call, leaving what a complete scan indexed for it untouched.
	bare := allowBare && !explicit && !truncated

	claims := claimSeasonFolders(sorted, bare, embedded)

	for number, claim := range claims {
		if claim.confusable {
			withheld = append(withheld, number)
		}
	}

	bySeason := map[int]*seasonGroup{}

	// placedByTag holds the paths whose embedded season places them, in path
	// order, for the pass after this loop: whether the season they name is
	// withheld is only settled once every bare folder has been met below.
	var placedByTag []string

	for _, filePath := range sorted {
		entry := embedded[filePath]
		found, reason, ok := seasonFolderOf(filePath, allowBare)

		// Reported relative to the library root, which is what the index stores
		// and what a scan report shows.
		rooted := path.Join(seriesFolder, found.cleaned)

		if entry.Season != nil && reason != ReasonPathNotRelative && !inWithheldFolder(found, ok, claims, bare, explicit) {
			placedByTag = append(placedByTag, filePath)

			continue
		}

		// A folder only the bare form reads, in a series where that form is off
		// for this call. It says which rule turned it away rather than that it
		// is no season folder at all: the household opted in and needs to know.
		if ok && found.bare && !bare {
			if explicit {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonBesideExplicit})

				continue
			}

			// truncated: withheld like a lookalike season, anchoring the next
			// one from the numbers written on its files all the same.
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonIncomplete})
			if !slices.Contains(withheld, found.number) {
				withheld = append(withheld, found.number)
			}
			withholdSeason(bySeason, found.number, found.fileName, entry)

			continue
		}

		if !ok {
			// A path that does not stay below the series folder is reported
			// without one: there is nothing to root it at (ReasonPathNotRelative,
			// #54). found.cleaned is "" here, so rooted would name the series
			// folder itself as the offending path.
			if reason == ReasonPathNotRelative {
				unmatched = append(unmatched, Unmatched{Reason: reason})
			} else {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})
			}

			continue
		}

		number, folderName, fileName := found.number, found.folderName, found.fileName

		// Two folders spelling one season number — "Season 1" beside
		// "Staffel 01", or beside "Season 1 extras" — cannot both be indexed,
		// because a series numbers each season once. claimSeasonFolders already
		// picked which one owns the number; everything under the others is
		// reported, since this is a condition to surface rather than one to
		// resolve silently. When the winner has a lookalike, not even the
		// winner is trusted: every claimant is reported, so nothing is written
		// for the number and whatever an earlier scan indexed for it stays as
		// it was.
		// INVARIANT: claims holds every number reached here, since
		// claimSeasonFolders reads paths through the same seasonFolderOf; a
		// zero claim would report every file as a duplicate.
		claim := claims[number]
		if claim.confusable {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonConfusableSeasonFolder, Collision: Collision{
				Group:    path.Join(seriesFolder, claim.folderName),
				Claimant: path.Join(seriesFolder, folderName),
			}})
			withholdSeason(bySeason, number, fileName, entry)

			continue
		}
		if claim.folderName != folderName {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonDuplicateSeasonFolder})

			continue
		}

		file, reason, ok := episodeOf(rooted, fileName, entry)
		if !ok {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})

			continue
		}

		addToSeason(bySeason, number, claims, file)
	}

	for _, filePath := range placedByTag {
		entry := embedded[filePath]
		// INVARIANT: only a path cleanRelative accepted is placed by tag, so ok
		// is never false here.
		cleaned, _ := cleanRelative(filePath)
		rooted := path.Join(seriesFolder, cleaned)
		number := *entry.Season

		if slices.Contains(withheld, number) {
			if claim := claims[number]; claim.confusable {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonConfusableSeasonFolder, Collision: Collision{
					Group:    path.Join(seriesFolder, claim.folderName),
					Claimant: rooted,
				}})
			} else {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonIncomplete})
			}
			// Reported, but still part of the season it names, so it raises
			// the withheld season's anchor exactly as a file inside one of its
			// folders would (#407).
			withholdSeason(bySeason, number, path.Base(cleaned), entry)

			continue
		}

		file, reason, ok := episodeOf(rooted, path.Base(cleaned), entry)
		if !ok {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})

			continue
		}

		addToSeason(bySeason, number, claims, file)
	}

	// The second pass appended out of path order, and resolve breaks every tie
	// by it. Stable, so a path handed in twice keeps both copies in place.
	if len(placedByTag) > 0 {
		for _, group := range bySeason {
			slices.SortStableFunc(group.files, func(a, b seasonFile) int { return cmp.Compare(a.path, b.path) })
		}
	}

	// Sorted here rather than once the claims are read: a truncated call adds
	// the bare numbers it withholds in path order, inside the loop.
	slices.Sort(withheld)

	return seasonOrder(bySeason), withheld, unmatched
}

// seasonOrder is the groups in bySeason, ascending by season number. Each group
// is keyed by its own number, so no two share one and the order is total.
//
// Mandatory rather than tidy: a map yields its values in an order Go
// randomises, and without this ParseSeries' anchor chain would read the seasons
// in a different order on every run and the modes would vary between scans of
// one unchanged library.
func seasonOrder(bySeason map[int]*seasonGroup) []*seasonGroup {
	return slices.SortedFunc(maps.Values(bySeason), func(a, b *seasonGroup) int { return cmp.Compare(a.number, b.number) })
}

// inWithheldFolder reports whether the season folder a path sits in — found,
// with ok as seasonFolderOf returned them — is one groupBySeason withholds
// whole: a bare folder on a truncated call that saw no word-form folder, or a
// folder claiming a number under a lookalike name. A file there stays reported
// whatever its embedded season says. bare and explicit are groupBySeason's own
// series-wide settings. A bare folder turned away by a word-form one is not
// withheld — it is refused, and a tag is free to place what it holds.
func inWithheldFolder(found seasonPath, ok bool, claims map[int]seasonClaim, bare, explicit bool) bool {
	if !ok {
		return false
	}
	if found.bare && !bare {
		return !explicit
	}
	return claims[found.number].confusable
}

// episodeOf reads one file's episode number and title, each field from the
// file's embedded entry when it carries one and from fileName otherwise, and
// builds the seasonFile groupBySeason places at rooted.
//
// An embedded episode number makes the file's digits irrelevant to its slot,
// so it places a name with none; its title is then whatever the name holds,
// read as though it followed a number. Without one, reason and ok carry
// writtenNumber's contract unchanged.
//
// The anchor is read apart from the slot. A filename's own number stays the
// file's contribution to the next season's anchor even when a tag outranks it
// for the slot, because the anchor is the number as written (see the package
// comment) and the untouched season after it was numbered against exactly
// that: tagging an absolutely numbered season with its season-relative tves
// must not renumber the season that follows. Only a name with no usable
// number anchors on the tag.
func episodeOf(rooted, fileName string, entry Embedded) (seasonFile, string, bool) {
	written, title, reason, ok := writtenNumber(fileName)
	anchor := written
	tagged := entry.Episode != nil
	if tagged {
		// writtenNumber leaves the title empty only for a name with no digits at all;
		// a number it refuses as too large or as zero still reports the title (#382).
		if reason == ReasonNoEpisodeNumber {
			title = titleAfterNumber(stripExtension(fileName))
		}
		if !ok {
			anchor = *entry.Episode
		}
		written, ok = *entry.Episode, true
	}
	if !ok {
		return seasonFile{}, reason, false
	}

	if embeddedTitle := EmbeddedTitle(entry.Title); embeddedTitle != nil {
		title = *embeddedTitle
	}

	return seasonFile{path: rooted, name: fileName, written: written, anchor: anchor, title: title, tagged: tagged}, "", true
}

// addToSeason appends file to the season numbered number, creating the group
// the first time the number is met. A group takes its folder name and title
// from the folder that claimed the number, and has neither when no folder did
// — a season only embedded tags name.
func addToSeason(bySeason map[int]*seasonGroup, number int, claims map[int]seasonClaim, file seasonFile) {
	group, seen := bySeason[number]
	if !seen {
		claim := claims[number]
		group = &seasonGroup{number: number, folderName: claim.folderName, title: claim.title}
		bySeason[number] = group
	}

	group.files = append(group.files, file)
	group.highest = max(group.highest, file.anchor)
}

// inWordSeasonFolder reports whether filePath's first segment is a folder the
// word form reads as a season — "Season 01", "Staffel 2 - Rückkehr" — however
// deep the file sits below it. It is groupBySeason's test for whether a series
// uses the word form at all, which is a question about its folders rather than
// about where its files sit, so unlike seasonFolderOf it accepts a file nested
// below the season folder and refuses only a path that does not clean as
// relative or a file loose in the series folder, which has no folder to ask.
func inWordSeasonFolder(filePath string) bool {
	cleaned, ok := cleanRelative(filePath)
	if !ok {
		return false
	}

	folderName, _, nested := strings.Cut(cleaned, "/")
	if !nested {
		return false
	}

	_, _, ok = parseSeasonFolder(folderName)
	return ok
}

// withholdSeason records a file under a season number whose claimants collided
// confusably: the file itself is already reported, so all it contributes is the
// number written at the front of its name, or its embedded episode number,
// raising the withheld group's highest. That number is read through episodeOf,
// exactly as groupBySeason reads an indexed season's files, so a withheld
// season leaves the same anchor it would have left had it been resolved
// (#407).
//
// A file that yields no number contributes nothing, exactly as it would to a
// season that was resolved — down to not creating the group: a season whose
// files yield no number at all has no group either way, so it leaves the
// anchor where the season before it put it rather than resetting it to zero.
func withholdSeason(bySeason map[int]*seasonGroup, number int, fileName string, entry Embedded) {
	// INVARIANT: this must stay episodeOf, the reading groupBySeason gives an
	// indexed season's files, or withholding a season moves the anchor it
	// leaves. The reason is dropped because the path is already reported, and
	// the path itself because only the number is kept.
	file, _, ok := episodeOf("", fileName, entry)
	if !ok {
		return
	}

	group, seen := bySeason[number]
	if !seen {
		group = &seasonGroup{number: number, withheld: true}
		bySeason[number] = group
	}

	group.highest = max(group.highest, file.anchor)
}

// claimSeasonFolders decides which folder owns each season number, before any
// file is attributed to one.
//
// It is a pass of its own because the answer has to be known for the first file
// as well as the last: assigning files as they arrive and demoting a folder
// later would mean re-reporting files already placed.
//
// beatsClaim picks each number's winner, and the winner is then marked
// confusable when any other folder claiming the number renders the same as it
// (confusableCollision), or when the script rule of an episode slot holds for
// its title (titleScriptCollision, #502), in which case no folder owns the
// number after all. A path counts as a bid only when seasonFolderOf accepts it
// — the filter groupBySeason applies too — so a number absent from the result
// is one that no path below the series folder had as its season folder, and
// groupBySeason never reaches it either. allowBare is passed through to
// seasonFolderOf, and must be the value groupBySeason itself reads with — the
// series-wide one it settles, not the caller's opt-in — for that to hold.
//
// A file whose embedded season names another number is no bid for its
// folder's: the tag takes it out of that season altogether, so a folder holding
// nothing else must not win the number from a folder whose files do belong to
// it, nor lend a season it has no file in its name. embedded is
// Override.Embedded. A tag naming the folder's own number bids as before, so a
// lookalike folder cannot shed its collision by tagging its files with the
// season they already sit in.
func claimSeasonFolders(sortedPaths []string, allowBare bool, embedded map[string]Embedded) map[int]seasonClaim {
	claims := map[int]seasonClaim{}
	folderNames := map[int][]string{}
	// folderTitles holds each name's title beside folderNames, in the same
	// order, for the script check below.
	folderTitles := map[int][]*string{}

	for _, filePath := range sortedPaths {
		// The reason is dropped: groupBySeason reports the same path with it.
		found, _, ok := seasonFolderOf(filePath, allowBare)
		if !ok {
			continue
		}
		if season := embedded[filePath].Season; season != nil && *season != found.number {
			continue
		}

		number, folderName, title := found.number, found.folderName, found.title

		if best, seen := claims[number]; !seen || beatsClaim(folderName, title, best) {
			claims[number] = seasonClaim{folderName: folderName, title: title}
		}

		if !slices.Contains(folderNames[number], folderName) {
			folderNames[number] = append(folderNames[number], folderName)
			folderTitles[number] = append(folderTitles[number], title)
		}
	}

	// A second pass rather than folded into the loop above: the question is
	// asked of beatsClaim's final winner against every name the number saw, and
	// neither is known until the last path has been read — asked mid-loop,
	// whether the collision is even seen would depend on scan order. Only the
	// winner's lookalikes count: a lookalike pair that lost to a plain folder
	// changes nothing about who owns the number, and stays an ordinary
	// duplicate.
	for number, names := range folderNames {
		if confusableCollision(claims[number].folderName, names, renderedName) ||
			titleScriptCollision(claims[number].title, folderTitles[number]) {
			claim := claims[number]
			claim.confusable = true
			claims[number] = claim
		}
	}

	return claims
}

// titleScriptCollision is the script rule of an episode slot (#439) put to the
// titles of the folders claiming one season number (#502): two such folders
// can never both own it either, so the same two questions are asked of the
// winner's title — whether another claimant's is a script twin of it, and
// whether it mixes scripts beyond what restrictiveScriptSets allows.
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

	rendered := renderedName(*winner)
	if mixedScripts(rendered) {
		return true
	}

	// INVARIANT: titles includes the winner's own, and any claimant sharing it
	// byte for byte; scriptTwins is false for equal strings, so neither matches.
	return slices.ContainsFunc(titles, func(title *string) bool {
		return title != nil && scriptTwins(rendered, renderedName(*title))
	})
}

// beatsClaim reports whether a folder should take a season number off the
// folder currently holding it.
//
// A folder carrying no title wins, because that is the plain form of a season
// and a folder carrying one is the sibling that happens to parse — "Season 1
// extras" is season 1 as far as the grammar is concerned, and a household that
// creates one should not lose the season it sits beside. Between two folders of
// the same kind the earlier name wins, which is arbitrary but fixed.
//
// Fixed is not the same as fair: a byte comparison can be won on purpose with a
// name that renders like the folder it beats. This function still names a
// winner in that case; it is claimSeasonFolders that afterwards refuses to
// trust one whose rival looks the same (#399).
func beatsClaim(folderName string, title *string, best seasonClaim) bool {
	if (title == nil) != (best.title == nil) {
		return title == nil
	}

	return folderName < best.folderName
}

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
// spelling is trusted over the other. The folders are grouped by renderedName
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
// Rendering the same means renderedName's comparison, which folds no scripts,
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
// the names, folders' keys, are compared by renderedName, every name whose
// rendering another name shares is withheld, and each of a withheld name's
// entries is reported under reason at the path pathOf builds from the name and
// the entry.
func claimByRendering(folders map[string][]string, reason string, pathOf func(name, entry string) string) (withheld map[string]struct{}, unmatched []Unmatched) {
	// The smallest name per rendering rather than the first seen, so the Group
	// a collision is reported under does not depend on map order.
	leastByRendering := make(map[string]string, len(folders))
	for name := range folders {
		rendered := renderedName(name)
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
		collision := Collision{Group: leastByRendering[renderedName(name)], Claimant: name}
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
	// renderings holds renderedName of every name the set was built from.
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
		renderings[renderedName(name)] = struct{}{}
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

	_, ok := among.renderings[renderedName(name)]

	return ok
}

// RenderedPathSet is RenderedSet for whole relative paths: each path is held
// as its renderedPath, so RendersLikeAnyPath compares two paths segment by
// segment, the way EscapeLookalikePath writes one out, rather than as one long
// name whose only trimmed edges are its two ends. It is a type of its own so a
// path rendering and a name rendering can never be asked of the wrong set. The
// zero value is an empty set, and a built set never changes, so it is safe to
// copy and to read from several goroutines.
type RenderedPathSet struct {
	// renderings holds renderedPath of every path the set was built from.
	renderings map[string]struct{}
	// byRunes holds the same renderings grouped by their length in runes, the
	// only ones scriptTwins can pair a path with, so RendersLikeAnyPath's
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
		rendered := renderedPath(p)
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
// renderedPath folds no script, so a path whose rendering is a script twin of
// one in the set — equal but for letters swapped one for one across scripts,
// as scriptTwins judges it — counts too. A claimant whose letters are all of
// the path's dominant script, where that script is Latin or one that may
// stand beside it (#533), is written out raw by EscapeLookalikePath, and a
// planted "Dаrk/Season 01/02 - Lügen.mp4" with a Cyrillic "а", written raw
// through EscapeControlAndBidi beside it, would otherwise draw the same
// (#504). Like scriptTwins elsewhere it over-approximates: two legitimately
// different names of one length in two scripts are both spelled out, which
// costs a row its plain reading and nothing else.
//
// It renders nothing when among is empty — the common case, a root with no
// lookalike rows at all.
func RendersLikeAnyPath(p string, among RenderedPathSet) bool {
	if len(among.renderings) == 0 {
		return false
	}

	rendered := renderedPath(p)
	if _, ok := among.renderings[rendered]; ok {
		return true
	}

	return slices.ContainsFunc(among.byRunes[utf8.RuneCountInString(rendered)], func(other string) bool {
		return scriptTwins(rendered, other)
	})
}

// renderedPath is renderedName for a slash-separated relative path: every
// directory segment is rendered by renderedName and the last by
// renderedFileName, then rejoined with slashes. It follows the segmentation
// EscapeLookalikePath escapes by — markEdgeSpaces trims at every slash, and
// beside the extension dot of the last segment — so a space this folds at a
// segment's edge is one the lookalike form writes out, and the comparison
// RendersLikeAnyPath makes lines up with what a lookalike row spells apart. A
// change to where either one cuts a path must be mirrored in the other.
func renderedPath(p string) string {
	segments := strings.Split(p, "/")
	last := len(segments) - 1
	for i, segment := range segments[:last] {
		segments[i] = renderedName(segment)
	}
	segments[last] = renderedFileName(segments[last])

	return strings.Join(segments, "/")
}

// confusableCollision reports whether any of claimants other than winner
// renders the same as winner under render, and so cannot be told apart from it
// by the household looking at the share or the app. It is asked of the season
// folder names claiming one season number (#399), rendered by renderedName, and
// of the files in one season folder claiming one episode slot, asked once per
// view: shownOnShare (#419), shownWithoutExtension, which folds the extension
// and the number's padding (#423), and shownInApp, which compares the title
// alone (#429). Two further checks follow those three for an episode slot,
// scriptTwinCollision and mixedScripts, because renderedName folds no scripts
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
// carries a title that is a script twin of winner's — see scriptTwins — and so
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
		return claimant != winner && scriptTwins(rendered, claimant.shownInApp())
	})
}

// renderedFileName is renderedName for a file name: the stem before the last
// dot and the extension after it are rendered apart and rejoined, so whitespace
// at the end of the stem is trimmed like any other edge. Rendered whole,
// "01 - Pilot\t.mp4" would keep a space before the dot and so look unlike
// "01 - Pilot.mp4", although it sorts first and its episode title is the same
// "Pilot" — the tab twin #419 is about, moved to where the title ends. A name
// with no dot, or nothing before it, is rendered whole.
func renderedFileName(name string) string {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 {
		return renderedName(name)
	}

	return renderedName(name[:dot]) + "." + renderedName(name[dot+1:])
}

// renderedEpisodeName is renderedName for what the app shows of an episode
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
// after it survives renderedName's edge trim. Case within the title stays
// apart, being visible on screen, and so does the separator after the number,
// "01 - Pilot" beside "01- Pilot": that one is left to shownInApp, which
// compares the title the app trims it from (#429).
//
// The title comparison does not make this one redundant. normalizeSeparators
// reads dots as spaces only in a title with no ASCII space or tab in it, so
// "01 - Der Wald.Teil.mkv", whose space after "Der" is a thin space
// (U+2009), is titled "Der Wald Teil", while "01 - Der Wald.Teil.mp4" with a
// plain space is titled "Der Wald.Teil" — yet renderedName draws the thin space
// as a plain one, so a view hiding the extension shows both as
// "1 - Der Wald.Teil".
func renderedEpisodeName(name string) string {
	return renderedName(strings.TrimLeft(stripExtension(name), "0"))
}

// renderedName is what a folder or file name looks like on screen, for
// comparing two names rather than for showing either: every rune that draws
// nothing is dropped, and every run of whitespace, of whatever kind, becomes one
// space, trimmed off both ends.
//
// The runes dropped are the ones dropsFromTitle drops plus the two joiners it
// keeps — the controls and every format character but the prepended
// concatenation marks — reusing those predicates so the rule cannot drift from
// the title rules. The marks are kept because they draw: U+06DD ARABIC END OF
// AYAH is a visible sign, so "Season ۝12" and "Season 12" read apart on screen
// and are not lookalikes (#421). U+FFF9-U+FFFB and the Egyptian hieroglyph
// format controls are format characters outside Default_Ignorable_Code_Point
// as well, but draw nothing of their own, so they are dropped with the rest.
// On top of that it drops the rest of Unicode's
// Default_Ignorable_Code_Point set, see ignorableBeyondFormat: a combining
// grapheme joiner or a variation selector draws nothing of its own either
// (#413). A title never has them dropped from its interior, where a
// variation selector is real content choosing an emoji's presentation; it
// only counts them as drawing nothing when asking whether anything is left,
// and trims them off its edges (drawsNothing, #420). The
// Hangul fillers are the exception within that set: most fonts draw them as a
// blank with width, so they count as whitespace here rather than vanishing, and
// "Die" plus U+3164 plus "Anfänge" compares as "Die Anfänge". The blank
// glyphs isBlankGlyph names are read as a space the same way, since the title
// rules count them as drawing nothing and two folders whose titles come out
// identical must compare as lookalikes (#451). Case is
// deliberately left alone: "season 01" and "Season 01" look different, and stay
// an ordinary duplicate.
//
// What is left is put in Unicode canonical form (NFC), because two canonically
// equivalent spellings draw identically: "Anfänge" spelled with "a" plus U+0308
// COMBINING DIAERESIS, as a Mac can write it over SMB, is the precomposed
// "Anfänge" on screen (#406). That also folds the canonical singletons, such as
// the Kelvin sign into K, which Unicode defines as the same character.
// Compatibility folding (NFKC) is deliberately not used: it merges characters
// that look different, such as fullwidth letters or superscripts, and a
// household can tell those apart — see the package comment.
//
// EscapeLookalikePath writes out exactly what this folds away, so that the
// claimants it calls lookalikes read apart in the scan report. A rune newly
// dropped or folded here must be escaped there as well;
// escape_internal_test.go's TestEscapeCoversRenderedName sweeps the code space
// to keep the two in step, and FuzzEscapeLookalikePath checks whole paths,
// where runes that are harmless one at a time can interact (#434).
func renderedName(name string) string {
	// dropsFromTitle spares whitespace controls, so a carriage return survives
	// this map for strings.Fields to turn into the space it draws as, rather
	// than being dropped and gluing "Season\r01" into "Season01" (#399).
	// A Hangul filler is checked before the drop because ignorableBeyondFormat
	// also matches it; mapped to a space, strings.Fields collapses it below.
	// A blank glyph is read as a space on the same terms (#451).
	dropped := strings.Map(func(r rune) rune {
		if isHangulFiller(r) || isBlankGlyph(r) {
			return ' '
		}

		if dropsFromTitle(r) || isKeptJoiner(r) || ignorableBeyondFormat(r) {
			return -1
		}

		return r
	}, name)

	// Normalisation runs after the drop, not before: any dropped rune between a
	// letter and its combining mark, a joiner or a combining grapheme joiner say,
	// blocks composition, so normalising first would leave the pair decomposed
	// once the rune is gone (#413).
	visible := norm.NFC.String(dropped)

	return strings.Join(strings.Fields(visible), " ")
}

// ignorableBeyondFormat reports whether r is a Default_Ignorable_Code_Point
// that is not of category Cf — the part of that property dropsFromTitle does
// not already drop, since every default-ignorable Cf rune is one it drops:
// U+034F COMBINING GRAPHEME JOINER, the variation selectors,
// the Mongolian free variation selectors, the Hangul fillers, the Khmer
// inherent vowels and the reserved ignorable ranges.
//
// It is deliberately not the whole property, so it is not named after it: the
// default-ignorable Cf part is dropsFromTitle's — whose Cf rule reaches past
// the property to U+FFF9-U+FFFB and the Egyptian hieroglyph format controls,
// and keeps the prepended concatenation marks, none of them default-ignorable
// (#421) — and the property's White_Space exclusion never
// bites because none of these runes is whitespace. renderedName tests
// isHangulFiller first, so the fillers it matches are read as a space there
// rather than dropped. drawsNothing reads it too, so the title rules count
// the same runes as rendering as nothing (#420), and through drawsNothing so
// does scrubExtensionBoundary, which charges them nothing at an extension
// boundary (#452).
func ignorableBeyondFormat(r rune) bool {
	return unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// scriptTwins reports whether a and b, two titles already put through
// renderedName, differ from each other only by letters of another script: the
// same number of runes, and at every position where they differ, a letter on
// each side, each from a script of its own, and the two scripts not the same.
// "Lügen" and "Lügеn" with a Cyrillic е are twins; so are "Cap" and the
// all-Cyrillic "Сар". Two equal titles are not twins — that pair is
// confusableCollision's — and neither are titles of different length, titles
// differing in a digit or a punctuation mark, which belong to no script, or
// titles differing within one script: "Lugen" beside "Lügen", or a change of
// case, both of which read apart on screen.
//
// It is a comparison of scripts position by position, not the Unicode
// confusables table, which this package does not carry. So it reaches further
// than a homoglyph: "Dark" and "Дark" are twins although nobody would mistake
// the one letter for the other. Inside one episode slot that is accepted — the
// two files can never both be indexed, so the only question is whether the
// byte-first one may win, and a title spelled in two scripts is reason enough
// to say no (#439) — and among the folders claiming one season number for the
// same reason, where titleScriptCollision asks it of their titles (#502). It
// also reaches less far than the table: a twin whose rune count differs after
// NFC, or one that swaps a letter within the same script
// as well, is left to mixedScripts, which catches it when it is the winner;
// a lookalike wholly within one script, an "l" for an "I", is decided on
// bytes as before.
func scriptTwins(a, b string) bool {
	if a == b {
		return false
	}

	ra, rb := []rune(a), []rune(b)
	if len(ra) != len(rb) {
		return false
	}

	for i, x := range ra {
		y := rb[i]
		if x == y {
			continue
		}

		if !unicode.IsLetter(x) || !unicode.IsLetter(y) {
			return false
		}

		sx, sy := scriptOf(x), scriptOf(y)
		if sx == nil || sy == nil || sx == sy {
			return false
		}
	}

	return true
}

// scriptOf is the script table r belongs to — unicode.Latin, unicode.Cyrillic,
// unicode.Han and so on, the values of unicode.Scripts — or nil when it belongs
// to none in particular: a rune of the Common or Inherited pseudo-scripts,
// which hold the ASCII digits, most punctuation and the shared combining
// diacritics, or one the tables do not know. Those two are set aside because a
// rune in them is shared across scripts, and scriptTwins, mixedScripts and
// markForeignScriptLetters must not count it as a script of its own; a
// combining acute takes the script of the letter it sits on, which
// mixedScripts sees in that letter.
//
// Every rune is in at most one script table, so the order Go ranges over the
// map in cannot change the answer. The sweep costs one range lookup per script
// table per rune. scriptTwins and mixedScripts pay it only for the titles of an
// episode slot, or of a season number's folders, with more than one claimant,
// but EscapedLookalikeWidth reaches it through letterScript on every
// non-ASCII series-root file and pruned path internal/scanner's walk charges,
// which is why letterScript answers Latin before falling through to
// it and markForeignScriptLetters asks the scripts a path has already shown
// (countedScript) before asking it at all.
func scriptOf(r rune) *unicode.RangeTable {
	for _, table := range unicode.Scripts {
		// INVARIANT: unicode.Scripts holds the same pointers as unicode.Latin and the
		// rest, so scripts compare by identity here and in restrictiveScriptSets.
		if table == unicode.Common || table == unicode.Inherited {
			continue
		}

		if unicode.Is(table, r) {
			return table
		}
	}

	return nil
}

// mixedScripts reports whether title, already put through renderedName,
// spells its letters in more than one script, beyond the combinations a
// language ordinarily writes in. "Lügеn" with a Cyrillic е among Latin letters
// is mixed; so is "Cafе́", where the acute is a mark belonging to no script and
// the Cyrillic letter under it is what mixes the title. A title wholly in one
// script is not, however much it draws like a title in another — "Сар" beside
// "Cap" is scriptTwins' to catch — and neither is one whose scripts are
// written together as a matter of course: Japanese sets Han, Hiragana and
// Katakana side by side with a Latin acronym or two, Korean Hangul with Han,
// Chinese Han with Bopomofo, the three combinations UTS #39 recommends
// allowing (restrictiveScriptSets). Digits, punctuation and spaces belong to no
// script and never count.
//
// It is the second question resolve puts to the title of an episode slot's
// byte-first claimant. The first, scriptTwins, pairs that title with another
// claimant's position by position, and a spelling one rune longer, or one that
// swaps a letter within Latin as well as across scripts, slips past it; a
// title made of two scripts is suspect in a slot on its own account, with no
// pairing needed (#439). A household's title legitimately in two scripts is
// withheld with it when another file claims the same slot — reported, not
// lost, and with the duplicate removed it comes back. titleScriptCollision
// puts the same question to a season number's titled winning folder, on the
// same terms: only when another folder claims the number too (#502).
func mixedScripts(title string) bool {
	var scripts []*unicode.RangeTable
	for _, r := range title {
		if !unicode.IsLetter(r) {
			continue
		}

		script := scriptOf(r)
		if script == nil || slices.Contains(scripts, script) {
			continue
		}
		scripts = append(scripts, script)
	}

	if len(scripts) < 2 {
		return false
	}

	for _, allowed := range restrictiveScriptSets {
		if withinSet(scripts, allowed) {
			return false
		}
	}

	return true
}

// withinSet reports whether every script in scripts is one of allowed, which
// is what makes a title's scripts one of restrictiveScriptSets' combinations
// rather than a mix.
func withinSet(scripts, allowed []*unicode.RangeTable) bool {
	return !slices.ContainsFunc(scripts, func(script *unicode.RangeTable) bool {
		return !slices.Contains(allowed, script)
	})
}

// restrictiveScriptSets are the script combinations UTS #39's Highly
// Restrictive level lets one identifier mix: Latin with the scripts Japanese,
// Chinese and Korean are written in, since each of those languages mixes them
// in ordinary text. A title whose scripts all fall within one of these sets is
// not mixed to mixedScripts, and a letter whose script shares a set with its
// path's dominant script is left drawn by EscapeLookalikePath (see
// mayStandBeside), and a path none of whose scripts shares a set with Latin is
// judged against Latin and written out whole (#533), so a set added here
// relaxes all three. Latin is in every set because an acronym, a name or a format tag in Latin letters is ordinary in
// all three; no set pairs Latin with Cyrillic or Greek, where a single swapped
// letter is the lookalike #439, #502 and #504 are about.
var restrictiveScriptSets = [][]*unicode.RangeTable{
	{unicode.Latin, unicode.Han, unicode.Hiragana, unicode.Katakana},
	{unicode.Latin, unicode.Han, unicode.Bopomofo},
	{unicode.Latin, unicode.Han, unicode.Hangul},
}

// isVariationSelector reports whether r is a variation selector — U+FE00 to
// U+FE0F, the ideographic ones from U+E0100, and the Mongolian free variation
// selectors. trimTitle reads it to keep a selector at a title's end together
// with the rune it modifies (#420).
func isVariationSelector(r rune) bool {
	return unicode.Is(unicode.Variation_Selector, r)
}

// isHangulFiller reports whether r is one of the four Hangul fillers — U+115F
// and U+1160, the choseong and jungseong fillers, U+3164 HANGUL FILLER and
// U+FFA0 HALFWIDTH HANGUL FILLER. Unicode calls them default-ignorable, but
// they are letters most fonts draw as a blank the width of a space, which is
// why U+3164 is the usual stand-in for a space in a spoofed name. No stdlib
// table singles them out, hence the switch.
func isHangulFiller(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0:
		return true
	default:
		return false
	}
}

// EscapeLookalikePath rewrites a path reported under ReasonConfusableEpisode,
// ReasonConfusableSeasonFolder or ReasonConfusableSeriesFolder — and, in
// internal/scanner, the truncation row of a withheld series folder too large
// to number (#444) — so that every difference renderedName folds away is
// written out where a reader can see it (#424, #414). Shown as they are, the
// claimants of a withheld slot draw identically — that is why the slot was
// withheld — and a household tidying up "the duplicate" by hand cannot tell
// which file it is about to delete.
//
// A rune is written as \u{HEX}, in upper-case hexadecimal without padding, and a
// byte that is not valid UTF-8 as \x{HEX}. A backslash in the path is always
// written as \u{5C}, so every backslash in the result opens an escape and two
// different paths can never produce the same result. The runes escaped are:
//
//   - every rune renderedName drops — controls, format characters other than
//     the prepended concatenation marks, which draw and so are left as they
//     are (#421), the two joiners, U+034F COMBINING GRAPHEME JOINER, the
//     variation selectors and the other default-ignorable code points;
//   - whitespace other than U+0020 SPACE, the Hangul fillers and the blank
//     glyphs isBlankGlyph names (#451), which renderedName reads as a space;
//   - a U+0020 that renderedName or renderedFileName would collapse or trim: at
//     either end of a segment, beside another space, or beside the dot before a
//     file's extension;
//   - within a stretch of text Unicode would recompose (an NFC segment) that is
//     not already in NFC, every rune after the first, and the first too when it
//     is not NFC on its own — so "a" plus U+0308 shows as a\u{308} while the
//     precomposed "ä" of an ordinary path is left alone — and every rune of a
//     segment norm cut off a run of more than 30 marks, which is NFC on its
//     own but not once rejoined (#434);
//   - a letter outside the path's dominant script that UTS #39's Highly
//     Restrictive level would not let stand beside it — the Cyrillic of
//     "01 - Сар.mp4" under a Latin series folder — leaving the extension
//     alone (#504; see markForeignScriptLetters). A path whose letters,
//     extension aside, are in no script that may stand beside Latin is judged
//     against Latin instead, so every letter of one wholly in Cyrillic, Greek,
//     Arabic or a mix of such scripts is escaped — "1883/01 - Сар.mp4"
//     reads "1883/01 - \u{421}\u{430}\u{440}.mp4" beside "1883/01 - Cap.mp4"
//     — while one wholly in Latin, Han, Kana, Bopomofo or Hangul is left as it
//     is (#533);
//   - a combining mark directly after an escape, which would otherwise draw on
//     the escape's closing brace — and so a whole run of marks after one.
//
// What is left of each segment is its own renderedName, so two claimants that
// differ anywhere at all differ in something that is drawn, and a letter
// borrowed from another script is spelled out rather than drawn. It is applied to
// the lookalike rows only, not to every reported path: a path a Mac wrote
// decomposed, or a Persian name with a zero-width non-joiner in it, is an
// ordinary name everywhere else, and escaping it would make every such row
// harder to read for no gain. The only ordinary rows it is applied to are
// those whose path draws like a lookalike row's path in the same root's
// report, as RendersLikeAnyPath judges it — a symlink named like a claimant
// plus a variation selector — since shown as it is such a row would pass for
// the claimant's own (#494). Every other reported path is written through
// EscapeControlAndBidi, which escapes a subset of these the same way, so its
// result is never longer than this one's — see its doc for the width bounds
// both forms promise. A caller that needs only the width of the result, as
// internal/scanner's walk does for every series-root file and pruned path it
// charges, has EscapedLookalikeWidth, which runs the same passes and builds no
// string.
func EscapeLookalikePath(p string) string {
	return writeEscapes(p, lookalikeTokens(p))
}

// EscapedLookalikeWidth is len(EscapeLookalikePath(p)) without the string:
// the same tokens, marked by the same passes, summed at the width each would
// be written at. It exists for internal/scanner's walk, which charges a
// series root's file paths against its byte budget at this width (#493,
// #547), and every pruned subtree's path against its own, since such a row
// takes this form when it draws like a lookalike row's (#494); the walk used
// to build the escaped string only to measure and drop it (#490). A movie
// root's file paths are measured by EscapedControlAndBidiWidth instead.
//
// On an all-ASCII path it allocates once, for the tokens slice, eight bytes
// per rune (#498; see escapeToken); anything else also pays norm's allocation
// for each segment
// markNonNFCSegments has to check, and markForeignScriptLetters' per-script
// letter counts, which outgrow their four-entry stack buffer only on a path
// spelling more than four scripts. The hexadecimal of each escape is spelled
// into a stack buffer only to count its digits.
func EscapedLookalikeWidth(p string) int {
	return escapedWidth(p, lookalikeTokens(p))
}

// EscapedControlAndBidiWidth is len(EscapeControlAndBidi(p)) without the
// string: the width internal/scanner's walk charges a movie root's file paths
// at, since nothing in a movie root's report is written in the lookalike form
// (#547). It shares ordinaryTokens' marking with EscapeControlAndBidi and
// escapedWidth's sum with EscapedLookalikeWidth, so neither width can drift
// from the form it stands for.
//
// A path with nothing to escape, almost every path, costs one pass over its
// runes and no allocation at all; any other path allocates its tokens slice,
// eight bytes per rune, released at once.
func EscapedControlAndBidiWidth(p string) int {
	tokens := ordinaryTokens(p)
	if tokens == nil {
		return len(p)
	}
	return escapedWidth(p, tokens)
}

// escapedWidth is the length writeEscapes(p, tokens) would return, summed
// without building it: each token not marked counts its raw bytes, and each
// marked one the width of its escape as escapeSpelling spells it. tokens must
// be escapeTokens(p)'s, in order, with whatever marking the caller's form
// applies.
func escapedWidth(p string, tokens []escapeToken) int {
	// The largest value written is U+10FFFF, six hexadecimal digits.
	var hex [8]byte
	width, at := 0, 0
	for _, t := range tokens {
		raw := p[at : at+int(t.width)]
		at += len(raw)
		if !t.escape {
			width += len(raw)
			continue
		}
		opening, digits := escapeSpelling(raw, t, hex[:0])
		width += len(opening) + len(digits) + len("}")
	}
	return width
}

// escapeSpelling is how a token marked for escape is written: the opening,
// `\x{` for a byte that decodes as no rune and `\u{` for a rune, and the
// upper-case hexadecimal of the byte or the rune appended to hex, which the
// caller closes with a brace. It is the one place the spelling lives, so
// writeEscapes and escapedWidth cannot drift apart; raw must be the
// t.width bytes of the path t covers, sliced by a caller walking the tokens of
// escapeTokens(p) in order, and hex should have room for six digits, or the
// append allocates.
func escapeSpelling(raw string, t escapeToken, hex []byte) (opening string, digits []byte) {
	// invalid is checked first: such a token carries escape too, and \x{HEX} of
	// the byte is what tells it from a genuine U+FFFD.
	if t.invalid {
		return `\x{`, appendUpperHex(hex, uint64(raw[0]))
	}
	return `\u{`, appendUpperHex(hex, uint64(t.r)) //nolint:gosec // a decoded rune is never negative: at most utf8.MaxRune, or RuneError
}

// lookalikeTokens tokenises p and marks every token EscapeLookalikePath
// writes as an escape, ready for writeEscapes or EscapedLookalikeWidth. Both
// go through it so the string and its width can never disagree.
func lookalikeTokens(p string) []escapeToken {
	tokens := escapeTokens(p)
	// INVARIANT: the four passes only set escape, never read it, so their order
	// is free; markMarksAfterEscapes reads it, so it runs after all of them.
	markDroppedRunes(tokens)
	markNonNFCSegments(p, tokens)
	markEdgeSpaces(tokens)
	markForeignScriptLetters(p, tokens)
	markMarksAfterEscapes(tokens)
	return tokens
}

// EscapeControlAndBidi is the form every reported path that is not a lookalike
// claimant's is written in (#488), save an ordinary row whose path draws like a
// lookalike row's path in the same root's report, which internal/scanner writes
// through EscapeLookalikePath instead so the two read apart (#494; see
// RendersLikeAnyPath): what StripControlAndBidi would drop — a control, a
// bidirectional override, a format character that draws nothing — is written
// as \u{HEX} instead of removed, a byte that is not valid UTF-8 as
// \x{HEX} instead of U+FFFD, and a backslash as \u{5C}, as is a combining mark
// directly after any of them. Whitespace other than U+0020 SPACE — the tabs and
// line breaks StripControlAndBidi keeps, U+2028 and U+2029, the no-break and
// other wide spaces — is written as \u{HEX} too, so a name cannot break one
// report row into what reads as two wherever line breaks are kept (#664).
// Everything else is left as it is: U+0020 wherever it stands, the joiners,
// and decomposed text.
//
// Its escapes are spelled exactly as EscapeLookalikePath's are, every
// backslash included, so one decoding inverts both. Two different paths
// therefore never meet in either form, nor one path's ordinary form another's
// lookalike form, which a scrub could not promise: removing a character is
// exactly what made two names one.
//
// The runes it escapes are a subset of EscapeLookalikePath's, token for token
// — every rune escapesInOrdinaryPath names, markDroppedRunes marks too, its
// whitespace rule included, and the two share markMarksAfterEscapes' rule for
// a mark after an escape — and an escape is never narrower than what it
// replaces: a one-byte rune or an invalid byte becomes five or six bytes, a
// two-byte rune six or seven, a three-byte rune seven or eight, a four-byte
// rune nine or ten. So for every path p,
//
//	len(p) <= len(EscapeControlAndBidi(p)) <= len(EscapeLookalikePath(p)) <= 6*len(p)
//
// and every link of that chain is promised, not incidental: internal/scanner's
// walk charges each path against its byte budgets at the written width, and
// leans on the raw length being the floor, on the lookalike form being the
// wider of the two and on six being the most any byte can grow by (#493).
// FuzzEscapeLookalikePath, FuzzEscapeControlAndBidi and
// TestEscapeWidthsAcrossCodeSpace hold every path they see to the chain, and
// TestEscapeWidths pins the width of each escape. The walk reads both widths
// off EscapedLookalikeWidth and EscapedControlAndBidiWidth rather than the
// strings (#490, #547), so all four also hold each to the length of the form
// it measures.
//
// A path with nothing to escape, almost every path, is returned as it is,
// without allocating.
func EscapeControlAndBidi(p string) string {
	tokens := ordinaryTokens(p)
	if tokens == nil {
		return p
	}
	return writeEscapes(p, tokens)
}

// ordinaryTokens tokenises p and marks every token EscapeControlAndBidi writes
// as an escape, ready for writeEscapes or escapedWidth, or returns nil when p
// has nothing to escape — checked by a pass over its runes before any token is
// built, so the common clean path allocates nothing. EscapeControlAndBidi and
// EscapedControlAndBidiWidth both go through it so the string and its width can
// never disagree.
func ordinaryTokens(p string) []escapeToken {
	clean := true
	for _, r := range p {
		// Ranging over a string yields utf8.RuneError for an invalid byte, so the
		// check below sees it too; a genuine U+FFFD only costs the slow path.
		if r == utf8.RuneError || escapesInOrdinaryPath(r) {
			clean = false
			break
		}
	}
	if clean {
		return nil
	}

	tokens := escapeTokens(p)
	for k := range tokens {
		if escapesInOrdinaryPath(tokens[k].r) {
			tokens[k].escape = true
		}
	}
	markMarksAfterEscapes(tokens)
	return tokens
}

// escapesInOrdinaryPath reports whether EscapeControlAndBidi writes r as an
// escape: a backslash, a rune StripControlAndBidi would drop, or whitespace
// other than U+0020 SPACE, so a tab, a line break or U+2028 cannot split one
// report row into what reads as two (#664). It is the one test both
// ordinaryTokens' quick check and its marking loop use, so the two cannot
// drift apart, and markDroppedRunes starts from it, so every rune it names the
// lookalike form escapes too.
func escapesInOrdinaryPath(r rune) bool {
	// INVARIANT: markDroppedRunes builds on this; narrowing it narrows the
	// lookalike form too, which TestEscapeCoversRenderedName catches.
	return r == '\\' || dropsFromTitle(r) || (unicode.IsSpace(r) && r != ' ')
}

// markMarksAfterEscapes marks for escape every combining mark directly after
// a token already marked, and so a whole run of marks after one, since a raw
// mark there would draw on the escape's closing brace. It reads what the other
// passes set, so it runs after all of them, and it is the one place the rule
// lives: writeEscapes and escapedWidth both take its result as given.
func markMarksAfterEscapes(tokens []escapeToken) {
	// Each mark is marked before the next one is read, so a run follows its
	// first member.
	for k := 1; k < len(tokens); k++ {
		if tokens[k-1].escape && !tokens[k].escape && unicode.Is(unicode.M, tokens[k].r) {
			tokens[k].escape = true
		}
	}
}

// writeEscapes writes p back out with each token marked for escape written as
// escapeSpelling spells it, closed with a brace, and every other token as the
// bytes it covers. tokens must be escapeTokens(p) with its marking finished,
// markMarksAfterEscapes included; it decides nothing itself, so escapedWidth
// can sum what it would write without writing it.
func writeEscapes(p string, tokens []escapeToken) string {
	var b strings.Builder
	// len(p) is the written width's floor and exact when nothing is escaped, the
	// one growth TestEscapeLookalikePathASCIIAllocs counts.
	b.Grow(len(p))
	// The largest value written is U+10FFFF, six hexadecimal digits.
	var hex [8]byte
	at := 0
	for _, t := range tokens {
		raw := p[at : at+int(t.width)]
		at += len(raw)
		if !t.escape {
			b.WriteString(raw)
			continue
		}
		opening, digits := escapeSpelling(raw, t, hex[:0])
		b.WriteString(opening)
		b.Write(digits)
		b.WriteByte('}')
	}

	return b.String()
}

// escapeToken is one rune of the path EscapeLookalikePath or
// EscapeControlAndBidi is given, or one byte of it that decodes as no rune,
// along with whether it is to be written as an escape. A token carries no
// offset into the path: the tokens of a path cover it end to end in order, so
// each pass that needs the bytes behind a token sums the widths before it as
// it walks. That keeps a token to eight bytes, the transient cost per rune of
// every path internal/scanner's walk builds tokens for — every one it measures
// with EscapedLookalikeWidth, and every one with something to escape that it
// measures with EscapedControlAndBidiWidth (#498, #547);
// TestEscapeTokenSize holds it there. The slice lives for one call.
type escapeToken struct {
	// r is the decoded rune; utf8.RuneError when invalid is set.
	r rune
	// width is how many bytes of the path the token covers, one to
	// utf8.UTFMax; always 1 when invalid is set.
	width uint8
	// invalid is set for a byte that decodes as no rune, which is written as
	// \x{HEX} of that byte and never as \u{HEX}.
	invalid bool
	// escape is set once the token is to be written as an escape rather than
	// raw: by a marking pass, markMarksAfterEscapes included for a combining
	// mark after an escape. It is always set alongside invalid, so a mark after
	// an undecodable byte is escaped too; invalid then picks \x{HEX} over
	// \u{HEX}.
	escape bool
}

// escapeTokens splits p into one escapeToken per rune, and per byte that
// decodes as no rune. An invalid byte starts out marked for escape, so the
// combining-mark rule sees it as one; every other token starts out raw for the
// marking passes to decide.
func escapeTokens(p string) []escapeToken {
	tokens := make([]escapeToken, 0, utf8.RuneCountInString(p))
	for i := 0; i < len(p); {
		r, width := utf8.DecodeRuneInString(p[i:])
		// Width 1 is what separates an undecodable byte from a genuine U+FFFD,
		// which decodes three bytes wide and draws itself.
		invalid := r == utf8.RuneError && width == 1
		tokens = append(tokens, escapeToken{r: r, width: uint8(width), invalid: invalid, escape: invalid}) //nolint:gosec // utf8.DecodeRuneInString's width is 1 to utf8.UTFMax
		i += width
	}
	return tokens
}

// markDroppedRunes marks for escape every token renderedName would drop or
// read as a plain space — and every backslash, so that a backslash in the
// result always opens an escape. It must cover renderedName's rune map
// exactly; a rune added there needs adding here.
func markDroppedRunes(tokens []escapeToken) {
	for k := range tokens {
		r := tokens[k].r
		// INVARIANT: covers renderedName's rune map (its Hangul fillers fall
		// under ignorableBeyondFormat, its blank glyphs are named here);
		// TestEscapeCoversRenderedName fails on drift. Starting from
		// escapesInOrdinaryPath makes every rune the ordinary form escapes one
		// this form marks too, by construction.
		if escapesInOrdinaryPath(r) || isKeptJoiner(r) || ignorableBeyondFormat(r) || isBlankGlyph(r) {
			tokens[k].escape = true
		}
	}
}

// markNonNFCSegments marks for escape the decomposed text in p: it walks the
// NFC segments, the spans normalisation works on independently, and in any
// segment NFC would change marks every rune after the first, and the first
// too when it is not NFC on its own. A segment that opens on a combining mark
// past the start of p, the tail of a run norm cut at the stream-safe limit, is
// marked whole even though it is NFC by itself. tokens must be
// escapeTokens(p).
//
// An ASCII byte followed by another ASCII byte or by the end of p is a segment
// on its own, and is passed over without asking norm anything (#490): it is
// NFC and has no combining class, so there is nothing to check and nothing to
// mark. An ASCII byte before a non-ASCII one is left to norm, because the rune
// after it may compose onto it. On an all-ASCII path every byte takes the
// first branch, so the allocation inside each norm.NFC.IsNormalString call is
// never paid.
func markNonNFCSegments(p string, tokens []escapeToken) {
	// at is the byte offset of tokens[k], carried along since a token holds
	// none of its own.
	k, at := 0, 0
	for i := 0; i < len(p); {
		// norm opens a segment before every rune with no leading non-starters,
		// which every ASCII rune is, so an ASCII byte followed by another or by
		// the end of the path is a one-byte segment without asking. One followed
		// by a non-ASCII byte may not be: "u" then U+0308 is one segment, and
		// norm decides. A skip that cut such a pair would strand the mark in a
		// segment of its own and escape it as a stream-safe cut, which
		// TestEscapeLookalikePath's "Lu" + U+0316 row, left raw, holds against.
		n := 1
		if p[i] >= utf8.RuneSelf || (i+1 < len(p) && p[i+1] >= utf8.RuneSelf) {
			// With atEOF set, a non-empty input always yields a boundary at least
			// one byte in, so n is never zero and the loop always advances.
			n = norm.NFC.NextBoundaryInString(p[i:], true)
		}
		segment := p[i : i+n]
		segmentFirst, segmentAt := k, at
		// INVARIANT: k reaches i+n before the ASCII skip below continues, so the
		// next segment's segmentFirst is its own first token.
		for k < len(tokens) && at < i+n {
			at += int(tokens[k].width)
			k++
		}
		// A lone ASCII byte, whether skipped above or cut by norm before a
		// non-ASCII starter, is NFC with combining class zero: nothing to mark.
		if n == 1 && p[i] < utf8.RuneSelf {
			i++
			continue
		}
		// A segment that opens on a combining mark past the start of the path is
		// one norm cut short after 30 marks in a row, the stream-safe limit.
		// Each half is NFC on its own, but NFC of the whole puts a U+034F at the
		// cut, so the half after it is escaped outright.
		forced := i > 0 && norm.NFC.PropertiesString(segment).CCC() != 0
		if forced || !norm.NFC.IsNormalString(segment) {
			// The whole tail, not just the runes NFC rewrites: twins can differ in
			// mark order alone, which canonical reordering draws identically.
			// Only the first token's own bytes are ever asked about, so
			// segmentAt need not move with j.
			for j := segmentFirst; j < k; j++ {
				if forced || j > segmentFirst || !norm.NFC.IsNormalString(p[segmentAt:segmentAt+int(tokens[j].width)]) {
					tokens[j].escape = true
				}
			}
		}
		i += n
	}
}

// markEdgeSpaces marks for escape the U+0020 spaces renderedName would trim or
// collapse, path segment by path segment, splitting on '/'. Only the last
// segment is a file name, so only there does the dot before the extension
// count as an edge, matching renderedFileName.
func markEdgeSpaces(tokens []escapeToken) {
	segmentStart := 0
	for end := 0; end <= len(tokens); end++ {
		if end < len(tokens) && tokens[end].r != '/' {
			continue
		}
		dot := -1
		if end == len(tokens) {
			if at := extensionDot(tokens); at < len(tokens) {
				dot = at
			}
		}
		for j := segmentStart; j < end; j++ {
			if tokens[j].r != ' ' {
				continue
			}
			// The edge tests short-circuit first, so j-1 and j+1 are only read for
			// an interior space and stay inside this segment.
			if j == segmentStart || j == end-1 ||
				tokens[j-1].r == ' ' || tokens[j+1].r == ' ' ||
				(dot >= 0 && (j == dot-1 || j == dot+1)) {
				tokens[j].escape = true
			}
		}
		segmentStart = end + 1
	}
}

// markForeignScriptLetters marks for escape every letter whose script is
// neither the path's dominant script nor one UTS #39's Highly Restrictive
// level lets stand beside it (restrictiveScriptSets), so a pure cross-script
// pair — "01 - Cap.mp4" beside "01 - Сар.mp4" — no longer draws alike in the
// report (#504). renderedName folds no script, so no other pass touches them.
//
// Dominance is counted over the whole path rather than per segment: a file
// name's stem is usually a single word in a single script, so judged on its
// own "Сар" would always be at home and the pair would still read the same.
// The final segment's extension is left out of the count and never escaped —
// ".mp4" is Latin on a Cyrillic title too, and spelling it out would bury the
// title.
//
// The dominant script is the one whose letters, together with those of every
// script it may stand beside, are the most, a tie going to the one met first —
// so the combinations UTS #39 recommends count as one, and a Japanese title
// split between Han, Hiragana and Katakana outweighs a Cyrillic word longer
// than any one of the three. Letters scriptOf places in no script (Common,
// Inherited) neither count nor are escaped for their script — though a mark
// after an escaped letter is still escaped by markMarksAfterEscapes. Each
// letter is then judged against the dominant script alone, not against every
// script the path spells, so a Hiragana letter in a path Hangul dominates is
// escaped even though each pairs with Han.
//
// Judging the whole path means a pair can read apart through a folder rather
// than through the letters that differ: "Тьма/Season 1/01 - Сар.mp4" is
// Cyrillic-dominant and spells out "Season", while its twin
// "Тьма/Season 1/01 - Cap.mp4" is Latin-dominant and spells out "Тьма". The
// two rows still differ, which is all the report needs of them.
//
// A path none of whose counted scripts may stand beside Latin is judged
// against Latin instead (#533), however many scripts it spells: left to
// dominate itself it would read like its Latin twin, so "1883/01 - Сар.mp4" is
// written out whole beside "1883/01 - Cap.mp4", and a Cyrillic path and its
// Greek twin are both written out. One letter of Latin, or of a script that may
// stand beside it, is enough to bring the dominance count back, so
// "Тьма/01 - Сар 1080p.mkv" keeps its Cyrillic drawn and spells out the "p"
// where "Тьма/01 - Сар.mkv" is written out whole; either way its rows differ
// from a Latin twin's. A path wholly in Latin, or in scripts
// restrictiveScriptSets lets stand beside it, is left untouched, so a Han title
// and its Katakana lookalike still read alike. tokens must be escapeTokens(p).
func markForeignScriptLetters(p string, tokens []escapeToken) {
	// An all-ASCII path is all Latin, so there is nothing to mark and no
	// script table to consult on the path every walked file takes.
	if isASCII(p) {
		return
	}

	// INVARIANT: beforeExtension shares tokens' backing array, so marking
	// beforeExtension[k] below is what marks the token writeEscapes reads; a
	// copy here would mark nothing.
	beforeExtension := tokens[:extensionDot(tokens)]

	// Room for a few scripts on the stack; a path spelling more than that is
	// rare enough for the append to allocate.
	var buf [4]scriptCount
	counts := buf[:0]
	for _, t := range beforeExtension {
		if !unicode.IsLetter(t.r) {
			continue
		}
		i := countedScript(t.r, counts)
		if i < 0 {
			script := letterScript(t.r)
			if script == nil {
				continue
			}
			counts = append(counts, scriptCount{script: script})
			i = len(counts) - 1
		}
		counts[i].letters++
	}
	if len(counts) == 0 {
		return
	}

	dominant := counts[0].script
	switch {
	case !slices.ContainsFunc(counts, func(c scriptCount) bool { return mayStandBeside(c.script, unicode.Latin) }):
		// A path with no script that may stand beside Latin would otherwise
		// dominate itself and read like a Latin twin, so it is judged against
		// Latin, the script of the folders, extensions and report around it
		// (#533). That holds however many scripts it spells: "Сар Π" judged on
		// its own escapes only the Π, which "Cap Π" escapes too. Tested ahead of
		// the one-script case below, whose early return would leave such a path raw.
		dominant = unicode.Latin
	case len(counts) == 1:
		// One script that may stand beside Latin has nothing foreign to mark.
		return
	default:
		// counts is in first-met order, so a strict comparison hands a tie to
		// the earlier script.
		best := -1
		for _, c := range counts {
			weight := 0
			for _, d := range counts {
				if d.script == c.script || mayStandBeside(d.script, c.script) {
					weight += d.letters
				}
			}
			if weight > best {
				dominant, best = c.script, weight
			}
		}
	}

	for k := range beforeExtension {
		r := beforeExtension[k].r
		if !unicode.IsLetter(r) {
			continue
		}
		// Every letter counted above has its script in counts, so this finds
		// it without scriptOf; a letter it misses is one scriptOf placed in no
		// script.
		i := countedScript(r, counts)
		if i < 0 || counts[i].script == dominant || mayStandBeside(counts[i].script, dominant) {
			continue
		}
		beforeExtension[k].escape = true
	}
}

// countedScript is the index in counts of the script r belongs to, or -1 when
// none of them holds it. Asking the handful of scripts a path has already
// shown before falling back to scriptOf's sweep of every table keeps a
// non-Latin library's paths to about one sweep per script they spell, rather
// than one per letter.
func countedScript(r rune, counts []scriptCount) int {
	return slices.IndexFunc(counts, func(c scriptCount) bool { return unicode.Is(c.script, r) })
}

// scriptCount is how many of a path's letters one script spells, for
// markForeignScriptLetters to pick the dominant script by.
type scriptCount struct {
	// script is the script's table, compared by identity as scriptOf returns it.
	script *unicode.RangeTable
	// letters is how many letters of the counted path the script spells.
	letters int
}

// letterScript is scriptOf for a letter and nil for anything else, with the
// Latin table tried first: it is the script nearly every library path is
// spelled in, and scriptOf would otherwise range over every table there is.
func letterScript(r rune) *unicode.RangeTable {
	if !unicode.IsLetter(r) {
		return nil
	}
	if unicode.Is(unicode.Latin, r) {
		return unicode.Latin
	}
	return scriptOf(r)
}

// mayStandBeside reports whether some set in restrictiveScriptSets holds both
// a and b, so a letter of one beside the other is an ordinary mixed spelling —
// a Japanese title in a Latin path — rather than a lookalike to write out.
func mayStandBeside(a, b *unicode.RangeTable) bool {
	return slices.ContainsFunc(restrictiveScriptSets, func(set []*unicode.RangeTable) bool {
		return slices.Contains(set, a) && slices.Contains(set, b)
	})
}

// extensionDot is the index of the token holding the dot before the final
// segment's extension, or len(tokens) when that segment has none — the cut
// renderedFileName makes, where a leading dot is no extension dot, since it
// renders a name whole when its dot is at 0. markEdgeSpaces and
// markForeignScriptLetters both cut there.
func extensionDot(tokens []escapeToken) int {
	// Stops above 0, so tokens[j-1] is always in range and a dot opening the
	// whole path counts as leading.
	for j := len(tokens) - 1; j > 0; j-- {
		switch tokens[j].r {
		case '/':
			return len(tokens)
		case '.':
			if tokens[j-1].r == '/' {
				return len(tokens)
			}
			return j
		}
	}
	return len(tokens)
}

// isASCII reports whether every byte of s is below utf8.RuneSelf — the early
// exit that keeps markForeignScriptLetters from consulting a script table on
// the plain paths almost every walked file has.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// appendUpperHex appends v to dst in upper-case hexadecimal with no leading
// zeros, the spelling EscapeLookalikePath's and EscapeControlAndBidi's escapes
// promise, and returns the extended slice. It writes into the caller's buffer
// rather than returning a string, so an escape allocates nothing when dst has
// room; TestAppendUpperHex holds it to that.
func appendUpperHex(dst []byte, v uint64) []byte {
	start := len(dst)
	dst = strconv.AppendUint(dst, v, 16)
	for i := start; i < len(dst); i++ {
		if 'a' <= dst[i] && dst[i] <= 'f' {
			dst[i] -= 'a' - 'A'
		}
	}
	return dst
}

// seasonSegments splits a path below a series folder into its season folder and
// its filename, and reports whether it had exactly that shape.
//
// Anything else — a file loose in the series folder, or one buried under an
// extras directory — has no season folder above it.
func seasonSegments(cleaned string) (string, string, bool) {
	folderName, fileName, found := strings.Cut(cleaned, "/")
	if !found || strings.Contains(fileName, "/") {
		return "", "", false
	}

	return folderName, fileName, true
}

// seasonPath is a path below a series folder read as one file directly inside
// one season folder — what seasonFolderOf returns. It lives only for the one
// path being read and is never stored; on a refusal every field but cleaned is
// zero, so nothing half-read can be mistaken for a season.
type seasonPath struct {
	// cleaned is the path as cleanRelative left it, still relative to the series
	// folder. It is set on a ReasonNoSeasonFolder refusal too, so the refusal can
	// still be reported at a path; it is "" only when the path never got past
	// cleanRelative.
	cleaned string
	// folderName is the season folder's segment as it sits in cleaned, outer
	// whitespace and all — untrimmed because claimSeasonFolders tells folders
	// apart by it, and " Season 01 " beside "Season 01" is two folders on the
	// share. "" on a refusal.
	folderName string
	// fileName is the path's last segment, extension included and unscrubbed,
	// which is the form writtenNumber expects. "" on a refusal.
	fileName string
	// number is the season number parseSeasonFolder, or parseBareSeasonFolder
	// when bare is set, read off folderName, padding discounted in the value
	// either way. Zero is a real season (specials) on success and only a
	// placeholder on a refusal, so ok, not number, says which.
	number int
	// title is what folderName carried beyond its number, nil when nothing
	// survived; the nil-versus-text difference is what beatsClaim ranks folders
	// by. Never nil when bare is set, since the bare form requires a title. See
	// parseSeasonFolder and parseBareSeasonFolder.
	title *string
	// bare is whether folderName was read by parseBareSeasonFolder rather than
	// parseSeasonFolder. Only ever true when seasonFolderOf was asked to allow
	// the bare form; false on a refusal.
	bare bool
}

// seasonFolderOf reads a path below a series folder as a file directly inside a
// season folder, and reports why when it is not one.
//
// It is the one filter claimSeasonFolders and groupBySeason share — the path
// must clean as relative, have exactly one folder above the file, and that
// folder must parse as a season — so every season number groupBySeason reaches
// is one claimSeasonFolders claimed (#407). It judges the folder only: whether
// fileName yields an episode number is writtenNumber's question, asked later by
// groupBySeason.
//
// The folder is read in the word form first, and in the bare form only when
// allowBare is set and the word form declined it; bare on the result says
// which. A folder both forms decline is ReasonNoSeasonFolder either way.
//
// When ok is false the reason is ReasonPathNotRelative for a path cleanRelative
// refuses, with every field zero, or ReasonNoSeasonFolder for one with no
// season folder above it, with only cleaned set. The reason is "" when ok is
// true. It never returns ReasonBareSeasonBesideExplicit: whether a word-form
// folder elsewhere in the series turned a bare one away is a series-wide fact
// this per-path filter cannot see, so groupBySeason substitutes that reason
// itself.
func seasonFolderOf(filePath string, allowBare bool) (seasonPath, string, bool) {
	cleaned, ok := cleanRelative(filePath)
	if !ok {
		return seasonPath{}, ReasonPathNotRelative, false
	}

	folderName, fileName, ok := seasonSegments(cleaned)
	if !ok {
		return seasonPath{cleaned: cleaned}, ReasonNoSeasonFolder, false
	}

	if number, title, ok := parseSeasonFolder(folderName); ok {
		return seasonPath{cleaned: cleaned, folderName: folderName, fileName: fileName, number: number, title: title}, "", true
	}

	if allowBare {
		if number, title, ok := parseBareSeasonFolder(folderName); ok {
			return seasonPath{cleaned: cleaned, folderName: folderName, fileName: fileName, number: number, title: title, bare: true}, "", true
		}
	}

	return seasonPath{cleaned: cleaned}, ReasonNoSeasonFolder, false
}

// resolve turns one season folder's collected files into a season, given
// prevMax, the anchor ParseSeries carried from the season before: the highest
// number written there, whether that season was indexed or withheld, and zero
// when there is no such season or the call is truncated. resolve is never
// called on a withheld group itself.
//
// It returns nil when the folder yielded no episodes at all — every slot in it
// withheld as a lookalike — because a season with nothing in it is not a fact
// worth a row. Its files are still reported, and its caller still anchors the
// next season off its highest, just as it does for a withheld season folder.
//
// Two files resolving to one slot are settled by path order, the first one
// winning, unless any other claimant renders the same as the winner
// (confusableCollision) — its name whole, its name with the extension and
// padding set aside, or the title the app shows for it: then every claimant of
// the slot is reported as ReasonConfusableEpisode and none is placed (#419,
// #423, #429). Each such row carries a Collision whose Group is the path of
// the slot's first claimant in path order — the file that would have won —
// and whose Claimant is the row's own path; duplicate losers carry the zero
// Collision. Those slots come back in withheld, ascending by episode number
// and carrying the number their claimants wrote — returned even
// when the season itself is nil, since a caller that indexed the slot earlier
// needs to know it was withheld rather than emptied (#443).
//
// forced, when not the zero value, replaces whatever resolveMode would have
// decided — the caller has already worked out whether an Override applies to
// this season, so this function need only apply the answer. The one exception
// is NumberingAbsolute: resolveNumber's result is only ever at least 1 because
// resolveMode never returns NumberingAbsolute unless lowest exceeds prevMax,
// and a caller-supplied mode has no such guarantee behind it. Honouring a
// forced NumberingAbsolute that would break that invariant would store a
// season-relative number at or below zero, so a forced NumberingAbsolute is
// applied only when the same condition holds, and left unapplied — falling
// back to whatever resolveMode itself decides — otherwise. The other exception
// is a group of nothing but tagged files: it has no filename numbers for any
// mode to transform, so it is season-relative whatever forced says, and its
// tagged numbers are never what decides the mode of a group that has others.
func (g *seasonGroup) resolve(prevMax int, forced library.NumberingMode) (season *ParsedSeason, withheld []EpisodeSlot, unmatched []Unmatched) {
	if len(g.files) == 0 {
		return nil, nil, nil
	}

	// The other half of the pair is g.highest, accumulated while the files were
	// grouped. Both are needed by the rules in the package comment, and they are
	// computed in different places, so a change to what counts toward one has to
	// be made to the other — and they deliberately differ on one point. An
	// embedded episode number is season-relative by definition, so it has no
	// say in whether the folder's own names are numbered absolutely and is left
	// out of lowest. highest takes each file's anchor instead, which is its
	// filename's number whenever it has one, tagged or not — see episodeOf.
	lowest, sawUntagged := 0, false
	for _, file := range g.files {
		if file.tagged {
			continue
		}
		if !sawUntagged || file.written < lowest {
			lowest, sawUntagged = file.written, true
		}
	}

	// A season of nothing but tagged files has no names to detect a mode from,
	// and every number in it is season-relative already — so that is its mode,
	// whatever an override asks for, which would otherwise be applied to numbers
	// it can never transform.
	mode := library.NumberingSeasonRelative
	if sawUntagged {
		mode = resolveMode(lowest, prevMax)
		if forced != "" && (forced != library.NumberingAbsolute || lowest > prevMax) {
			mode = forced
		}
	}

	// Every slot is judged before any file is placed, because whether the
	// first claimant can be trusted depends on the claimants after it. Both
	// loops walk g.files in the same sorted path order, so each slot's first
	// file is the claimant the taken check would otherwise let win.
	// The verdict is taken once per slot rather than per file, which keeps the
	// renderedName calls linear in the number of files.
	claimants := map[int][]seasonFile{}
	for _, file := range g.files {
		// INVARIANT: the same call the placement loop below makes, so a verdict
		// is keyed on exactly the slot that taken and the index's uniqueness key
		// will use.
		number, _ := file.slot(prevMax, mode)
		claimants[number] = append(claimants[number], file)
	}

	// Only the winner's lookalikes withhold a slot, as in claimSeasonFolders'
	// second pass: a lookalike pair behind a plain winner stays two duplicates.
	// A slot with one claimant has nothing to collide with, so it skips the
	// rendering every episode would otherwise pay for on every scan.
	withheldSlot := map[int]bool{}
	for number, files := range claimants {
		// The first check catches a lookalike spelling of the whole filename
		// (#419); the second a twin differing only by its extension, the case of
		// that extension or the padding on its number, which a default Finder or
		// Explorer view shows identically (#423); the third a twin the app shows
		// under the same title, whatever separator follows its number or
		// punctuation sits at the title's edges (#429). Each catches something
		// the others miss: stripExtension keeps a suffix with whitespace in it,
		// so "01 - Pilot.mp4 " is titled "Pilot mp4" and caught only by the
		// first, and renderedEpisodeName's doc gives a pair only the second sees.
		// The fourth catches a title spelled with letters of another script,
		// "02  Lügеn.mp4" with a Cyrillic е and a doubled space that sorts it
		// below "02 - Lügen.mp4", which none of the three sees because
		// renderedName folds no scripts; the fifth asks the winner's title alone
		// whether it is spliced from two scripts, which catches the twin the
		// fourth cannot pair with the winner's — one rune longer, or swapping
		// a letter within Latin as well (#439). Both run last, being the only
		// ones that look a rune up in the script tables, and the fifth asks
		// nothing of the other claimants, so a lookalike pair behind a plain
		// winner is still two duplicates here as well.
		if len(files) > 1 && (confusableCollision(files[0], files, seasonFile.shownOnShare) ||
			confusableCollision(files[0], files, seasonFile.shownWithoutExtension) ||
			confusableCollision(files[0], files, seasonFile.shownInApp) ||
			scriptTwinCollision(files[0], files) ||
			mixedScripts(files[0].shownInApp())) {
			withheldSlot[number] = true
			// resolveNumber maps each written number to one slot, so every
			// untagged claimant here wrote the same number, and one of them
			// speaks for the slot. A tagged claimant beside them in an absolute
			// season carries the season-relative number instead, which is the
			// slot's Episode already, so a caller matching a stored tagged row
			// has that to compare against; only a slot whose every claimant is
			// tagged takes the first one's.
			written := files[0].written
			if i := slices.IndexFunc(files, func(f seasonFile) bool { return !f.tagged }); i >= 0 {
				written = files[i].written
			}
			withheld = append(withheld, EpisodeSlot{Season: g.number, Episode: number, Written: written})
		}
	}
	slices.SortFunc(withheld, func(a, b EpisodeSlot) int { return cmp.Compare(a.Episode, b.Episode) })

	var (
		episodes []ParsedEpisode
		taken    = map[int]bool{}
	)

	for _, file := range g.files {
		number, absolute := file.slot(prevMax, mode)

		// A slot whose winner has a lookalike is withheld whole, exactly as
		// claimSeasonFolders withholds a season number: the byte comparison
		// that picks a winner can be won on purpose by a twin that renders the
		// same, so no claimant is trusted and nothing is written for the slot.
		if withheldSlot[number] {
			unmatched = append(unmatched, Unmatched{Path: file.path, Reason: ReasonConfusableEpisode, Collision: Collision{
				Group:    claimants[number][0].path,
				Claimant: file.path,
			}})

			continue
		}

		// The index makes (season, episode number) unique, so a second file
		// resolving to a slot already taken cannot be stored. Deciding it here
		// rather than letting the insert collide keeps the whole series in one
		// answer instead of a half-written transaction. g.files is in sorted
		// path order, so the winner is the file whose path sorts first.
		if taken[number] {
			unmatched = append(unmatched, Unmatched{Path: file.path, Reason: ReasonDuplicateEpisode})

			continue
		}
		taken[number] = true

		episodes = append(episodes, ParsedEpisode{
			Path:           file.path,
			SeasonNumber:   g.number,
			EpisodeNumber:  number,
			AbsoluteNumber: absolute,
			Title:          file.title,
		})
	}

	// Reached when every slot in the folder was withheld: the duplicate check
	// alone can never empty a season, since the first file cannot collide with
	// an empty taken. A season with no episodes is never emitted.
	if len(episodes) == 0 {
		return nil, withheld, unmatched
	}

	// The contract serves a season's episodes ordered by resolved number rather
	// than by filename, which is the order they are watched in.
	slices.SortFunc(episodes, func(a, b ParsedEpisode) int { return cmp.Compare(a.EpisodeNumber, b.EpisodeNumber) })

	return &ParsedSeason{
		Number:        g.number,
		FolderName:    g.folderName,
		Title:         g.title,
		NumberingMode: mode,
		Episodes:      episodes,
	}, withheld, unmatched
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
