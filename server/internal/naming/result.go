package naming

import "github.com/juthoff/Media-Player/server/internal/library"

// ParsedMovie is a film, as its filename describes it.
//
// It is what ParseMovie could learn from a path, which is less than a
// library.Movie holds: no identifier, no timestamps and no duration, because
// those are minted by the scanner, stamped by its clock, or read out of the
// file by internal/media.
type ParsedMovie struct {
	// Title is the display title. It is never empty, and never a string that
	// renders as nothing — a name that leaves nothing behind, whether it was
	// nothing but separators or whitespace, nothing but control and
	// bidi-formatting characters, nothing but the two zero-width joiners
	// the scrub keeps, which have no letter to join and so show as nothing
	// (#342), or nothing but default-ignorable runes such as the Hangul
	// fillers (#420), is reported as unmatched instead, so that no movie row
	// is ever built under a blank or an invisible title. There is no fallback to the
	// name on disk the way ParsedSeries.Title has one: a series folder is the
	// series and has to show something, while an unplaceable film is reported
	// — a film named in a lone no-break space among them, where a series
	// folder named that way is marked instead (#386) — unless internal/scanner
	// rescues it with a usable title tag from the file itself, which it also
	// puts ahead of this field for a film that did parse (#599). The file
	// itself is a separate question: it stays indexed if ffprobe could already
	// read it, the same as any other file this package cannot place.
	Title string
	// Year is the release year, and only when the name carried it in brackets.
	// Nil is the ordinary case rather than the exception: most names have no
	// year, and a trailing four-digit number is deliberately not read as one.
	// A year tag in the file outranks it, applied by internal/scanner.
	Year *int
}

// ParsedSeries is one series folder and everything indexable below it.
type ParsedSeries struct {
	// FolderName is the directory name below the series root, cleaned but not
	// otherwise rewritten. It is the series' natural key — a series is its
	// folder — and is kept apart from Title so that a parsed title can change
	// without anything moving.
	FolderName string
	// Title is the display title parsed from the folder name. It is never empty
	// and never a string this package recognises as rendering as nothing (since
	// #451 that includes the blank glyphs textsafe's isBlankGlyph names, U+2800 BRAILLE
	// PATTERN BLANK and U+1D159 MUSICAL SYMBOL NULL NOTEHEAD; a glyph a font
	// merely happens to draw blank still goes through), and the fallback that
	// keeps it that way (seriesTitle) has two stages: a folder whose name is
	// nothing but separators parses to nothing and falls back to the folder name
	// with its control and bidi-formatting characters stripped and its
	// whitespace collapsed; a folder whose name is nothing but those characters,
	// nothing but whitespace, nothing but the two zero-width joiners the
	// stripping keeps, nothing but default-ignorable runes such as the Hangul
	// fillers (#420), or nothing but the blank glyphs (#451), leaves even
	// that visibly empty and falls back to the folder name marked rather than
	// stripped or collapsed — one U+FFFD per rune, joiners and spaces included —
	// since a title may not be empty here the way it may be for a film (#382,
	// #386). Marked rather than kept as they were: an unterminated directional
	// override reorders whatever renders after it, not just this field's own
	// text, and a lone space kept as it was is the blank tile the fallback exists
	// to avoid, so this is the one field in the package where a control or
	// bidi-formatting character is never carried through unchanged and whitespace
	// is never left standing on its own.
	//
	// It is always the folder's title. internal/scanner stores the show name
	// most of the placed episodes embed in its place when any carries one
	// (#599); FolderName stays the key either way.
	Title string
	// Year is the first-broadcast year, when the folder name carried one in
	// brackets.
	Year *int
	// Seasons are the seasons that yielded at least one episode, ascending by
	// Number — each a season folder, or a season only embedded tags name. A season number withheld because folders claimed it
	// under lookalike names is absent, whatever its files held (#399), and so is
	// a season whose every episode slot was withheld for a lookalike file
	// (#419). Empty means nothing below the folder could be placed, in which
	// case every path is accounted for in the unmatched files ParseSeries
	// returned alongside this.
	Seasons []ParsedSeason
	// WithheldSeasons are the season numbers withheld because folders claimed
	// them under lookalike names, or because a truncated call could not rule a
	// bare season folder in (ReasonBareSeasonIncomplete), ascending, whether or
	// not any file below them yielded an episode number. A caller that indexed one of them earlier uses
	// this to leave that season's rows alone while the collision stands, rather
	// than reading the season's absence from Seasons as the household having
	// emptied it (#443). Nil when nothing was withheld.
	WithheldSeasons []int
	// WithheldEpisodes are the episode slots withheld because a lookalike file
	// claimed them, ordered by season and then episode number — the slots whose
	// claimants all came back ReasonConfusableEpisode. Each slot carries the
	// season-relative number the winning claimant would have been stored under,
	// so it matches the (season, episode number) an earlier scan indexed it at,
	// and it is listed even when every slot in its season was withheld and the
	// season itself is absent from Seasons (#443). Nil when nothing was withheld.
	WithheldEpisodes []EpisodeSlot
}

// EpisodeSlot is one (season, episode number) position in a series — the pair
// the index keeps unique. It names a position, not a file: the same slot is
// claimed by every lookalike twin that collided over it.
type EpisodeSlot struct {
	// Season is the season number, the same value as ParsedSeason.Number —
	// the season folder's, or the one its claimants' tags embed.
	Season int
	// Episode is season-relative even in an absolutely numbered season, the
	// same value ParsedEpisode.EpisodeNumber and the index's episode_number
	// hold, so it can be compared with a stored episode directly.
	Episode int
	// Written is the slot's first claimant's number as written — at the front
	// of its file name, or its embedded episode number when it carries one.
	// Every path-numbered claimant of one slot shares it; in an absolute
	// season a tagged claimant beside them carries a different one, and the
	// first claimant in path order speaks for the slot. Unlike Episode it does
	// not move with the season's numbering mode, the previous season's anchor
	// or an override, so a caller matching a slot against a row an earlier scan
	// stored — whose number was resolved under whatever held then — compares
	// this against the row's absolute number, or its episode number for a
	// row stored with none (#443).
	Written int
}

// ParsedSeason is one season with its numbering mode resolved: a season folder
// and whatever files embedded tags place in it, or a season only tags name.
type ParsedSeason struct {
	// Number is the season number read from the folder name, or the embedded
	// season of the files a tag placed here. Nothing in a filename overrides
	// a folder's number; a file's embedded season tag does, for that file
	// alone, moving it into the season it names (#599).
	Number int
	// FolderName is the directory name below the series folder, verbatim as it
	// is on disk. It is also what settles a season number claimed by two
	// folders: only one of them can own the number, and this is the one that
	// did. Empty for a season no folder claims, whose every file was placed by
	// its embedded season tag.
	FolderName string
	// Title is whatever the folder name carried beyond the number, tidied the
	// way an episode title is — scrubbed of control and bidi-formatting
	// characters, with its dots and underscores turned to spaces the same way —
	// so that "Season 04 - The Final Cases" and "Season.04.The.Final.Cases"
	// both keep the same second half (#392). Nil when it carried nothing else,
	// nothing else that survived the scrub, or nothing else that renders — a
	// title of nothing but the two zero-width joiners the scrub keeps is nil
	// too (#382), and so is one of nothing but default-ignorable runes such as
	// the Hangul fillers (#420), which are also trimmed off either edge of a
	// title that does render. Nil, too, wherever FolderName is empty.
	Title *string
	// NumberingMode is how this folder's numbers were read. It is always one of
	// the three resolved modes and never the zero value: ambiguous is an
	// answer, not the absence of one.
	NumberingMode library.NumberingMode
	// Episodes are the files that yielded a usable number and kept the slot it
	// resolved to — never a ReasonDuplicateEpisode loser, nor any claimant of a
	// slot withheld as ReasonConfusableEpisode — ascending by EpisodeNumber. It
	// is never empty — a season with no episodes is not emitted at all.
	Episodes []ParsedEpisode
}

// ParsedEpisode is one file placed in a season: by the season folder it sits
// in, or by the season it embeds.
type ParsedEpisode struct {
	// Path is the file's path relative to the library root, slash-separated.
	// It is what the scanner keys a media_file row by, and the reason this
	// package returns its own type rather than a library.Episode, which carries
	// a MediaFileID a parser cannot know.
	Path string
	// SeasonNumber is the number of the season the file was placed in — its
	// embedded season when it carries one, the containing folder's otherwise —
	// carried here so that an episode read on its own says which season it
	// belongs to.
	SeasonNumber int
	// EpisodeNumber is the position within the season. It is always
	// season-relative, whichever way the folder itself was numbered: for an
	// absolute season it is the filename's number less the previous season's
	// highest. An embedded episode number outranks the filename's and is
	// stored as it is, being season-relative already, whatever the season's
	// mode.
	//
	// For an ambiguous season it is the number as written, untransformed.
	// Subtracting an anchor that was never established would invent data; the
	// season's mode is what discloses that the number may be wrong.
	EpisodeNumber int
	// AbsoluteNumber is the number as written on the file, kept only when the
	// season is numbered absolutely and the number came from the filename. Nil
	// otherwise, which is what the contract specifies for the ordinary case —
	// and always nil for an embedded episode number, which never reads as
	// absolute.
	AbsoluteNumber *int
	// Title is the file's embedded title when it carries one that renders
	// (EmbeddedTitle), and otherwise what followed the leading digits and their
	// separator — or, for a file placed by its embedded episode number, the
	// whole name when it has no leading digits — tidied the way a film title is
	// and scrubbed of control and bidi-formatting characters. It may be empty,
	// for a file named nothing but its number, or nothing but its number and
	// characters that were scrubbed out or render as nothing — the kept joiners
	// (#382), or default-ignorable runes such as the Hangul fillers (#420) —
	// nothing is synthesised from the number, because "Episode 7" is a label
	// this package invented rather than anything the household wrote.
	Title string
}

// Unmatched is a path that could not be placed, and why.
//
// It is the parsed half of a library.UnmatchedFile: the scanner adds the
// library it was found under and the time it was seen; storage mints the
// record's own identity. Nothing is dropped silently, so every path this
// package rejects comes back reported here — whether or not the scanner
// also indexed it. The two are independent: a file ffprobe could read stays
// indexed even when this package cannot place it under a title, so being
// reported here does not mean the file went unindexed.
type Unmatched struct {
	// Path is the file's path relative to the library root, slash-separated.
	//
	// It is empty for a path that was not relative to begin with. Reporting
	// even the base name of such a path would put a piece of a mount point in a
	// row that is served to clients, and Reason already says what happened.
	// Keeping it empty here was reconsidered and reaffirmed rather than
	// changed (#54): ReasonPathNotRelative's own doc comment has the reasoning.
	Path string
	// Reason is one of this package's Reason constants, saying why the file
	// could not be placed in terms a person reading a scan report can act on.
	Reason string
	// Collision names the lookalike group this row was withheld with, and is the
	// zero value on every row that is not a lookalike claimant. Each lookalike
	// row explains itself only beside its rivals, so a consumer that has to drop
	// rows can use it to drop a group whole rather than half (#458). Unlike Path
	// and Reason it has no column in library.UnmatchedFile: it is never stored
	// or served, only carried beside the row while a report is assembled.
	Collision Collision
}

// Collision ties a lookalike row to the rows it collided with: every claimant
// of one episode slot, season number or series rendering shares a Group, and
// every row of one claimant shares a Claimant.
//
// Both are raw, root-relative paths, never escaped. Group is the path of an
// anchor picked deterministically from the collision — the slot's first
// claimant file, the season folder that won the number, or the smallest series
// folder name in the rendering — so the three kinds cannot share one: each
// anchor sits at a different depth below the library root.
//
// It is a plain comparable value: the zero Collision means the row collided
// with nothing, and two rows belong to one claimant exactly when their
// Collisions are equal.
type Collision struct {
	// Group identifies the collision: the same string on every row of every
	// claimant of one slot, season number or series rendering.
	Group string
	// Claimant identifies the name doing the claiming within Group: the file
	// for an episode slot, the season folder for a season number, the series
	// folder for a series rendering. Every row below one claimant shares it.
	Claimant string
}
