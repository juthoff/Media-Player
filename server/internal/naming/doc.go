// Package naming derives titles and episode numbers from paths, and from the
// numbers and titles a file embeds about itself when a caller hands those over.
//
// There is no online metadata scraping in this server, so what a title can come
// from is the file's own embedded tags, a Kodi-style .nfo sidecar beside it, and
// its path — in that order of precedence, field by field (#599, ADR 0021). The
// path is the one every file has, which makes this package the floor of what
// the index knows about a title beyond its bytes, and the reason it is
// deliberately conservative: a parser that guesses is a library that is quietly
// wrong, and nothing downstream can tell the difference. The tags reach it
// already read, through Override.Embedded; the sidecar names nothing this
// package derives and never reaches it at all.
//
// Nothing here touches a filesystem. The functions take path strings and return
// values — no os, no io/fs, no context, no clock, and no configuration this
// package reads for itself: a numbering-mode override reaches ParseSeries as an
// already-resolved Override value, the same way filePaths reach it as an
// already-collected list. The scanner walks the mount and hands over what it
// found; this package decides what it means. That is what makes every rule
// below exercisable without a disk.
//
// # There are no errors, only answers
//
// Neither entry point returns an error, and the package declares no sentinels.
// A pure function over strings has nothing to fail at: every input produces an
// answer, and "this could not be placed, and here is why" is one of the answers
// rather than a failure to produce one. It is the same line internal/media
// draws when it calls an unplayable file a verdict rather than an error.
//
// # The unit of work is a whole series
//
// ParseMovie takes one path because a film is one file. ParseSeries takes a
// series folder and every path below it at once, because the numbering rules
// are not per-file and not even per-folder: deciding how one season folder is
// numbered requires the previous season's highest number, and "previous"
// requires the seasons in order.
//
// Handing over one season folder at a time would put both of those on the
// caller — feed the folders out of order, or forget to carry the anchor, and
// the modes come out wrong with nothing to notice it. Taking the whole series
// lets this package sort the seasons itself, which is what makes the ordering
// rule unbreakable from outside. The cost is holding one series' filenames in
// memory, which is a few hundred strings.
//
// The shape a series must have is <Season folder>/<file>, exactly two segments
// below the series folder. A file loose in the series folder, a file under a
// directory that is not a season folder, and a file nested deeper are all the
// same answer: there is no season folder above it, so it cannot be placed —
// unless the file embeds its own season number, which places it wherever it
// sits (see "What a file says about itself" below).
//
// A caller that could not hand over the whole series says so through
// ParseSeries's truncated parameter, rather than silently passing a partial
// list. This package has no way to tell a season left out from a season that
// never existed, so a truncated call never carries the anchor between seasons
// at all — see ParseSeries's own doc for what that costs.
//
// # Titles, and the years this package refuses to find
//
// A title is the name with its extension removed, tidied. Dots and underscores
// become spaces only when the name contains no whitespace at all, so that
// Blade.Runner.(1982) is repaired while Mr. Robot - 01_extended is left alone.
// An episode title is tidied the same way, so that one library does not spell
// the same words two ways — but no year is lifted out of it, because an episode
// has nowhere to put one and "01 - Die Tote (1982)" is a title with a number in
// it rather than a release.
//
// A trailing dot-segment is only an extension when it is short, unspaced and
// leaves something behind once invisible and invalid bytes are discounted —
// which is what stops Blade.Runner losing "Runner" to an unspaced dot, and
// what still recognises "mp4" as a real extension when a legacy SMB client
// has left one stray invalid byte after it (#336). "Unspaced" means any
// Unicode whitespace, not only a literal space or tab, so "Mr.\nRob" reads
// as the title it is rather than as an extension a newline happened to sit
// inside (#339). A rune that draws nothing — a Hangul filler, a variation
// selector, a blank braille cell — is discounted there too, so "mp4" followed
// by one is still an extension rather than part of the title (#452).
//
// A year is recognised only inside brackets — (1982) or [1982] — and only when
// removing it leaves a title behind. A bare four-digit token at the end of a
// name is never read as a year, which is the deliberate half of this: there is
// a film called Blade Runner 2049 and one called 1917, and a parser that reads
// the trailing number as a year gets both wrong every single time it runs. The
// price is that a scene-style name loses an optional field. The alternative
// corrupts a required one.
//
// Nothing is stripped as a release tag. Film.1080p.x264.GERMAN keeps all of it.
// An allowlist of tags to remove is a list that is never finished, and a wrong
// entry mutilates a real title; this library is curated by the household that
// owns it, so the fix for an ugly title is to rename the file.
//
// Control characters and bidi-formatting characters are the one exception, and
// they come out of every title this package emits — a film's, a series', a
// season's and an episode's alike. That is not the same judgement as a release
// tag. The household is not the only party with write access to a shared drive,
// and a directional override in a filename describes nothing about the title:
// it reorders how the rest of it renders wherever it is shown, which is display
// spoofing rather than a name somebody typed. A control character is a quieter
// version of the same. There is nothing of a household's naming in either to
// mutilate, so removing them costs what the tag list would have cost and buys
// what it would not. A tab or a newline is the exception to the exception: it
// is left as it is, because it is also how two words end up separated, and the
// same whitespace collapse that already tidies up a plain space handles it too.
//
// The bidi-formatting characters are one part of Unicode's format category,
// and the rest of it comes out with them — a zero-width space, a soft hyphen,
// a tag character — because it draws nothing and only lets two titles that
// look identical compare apart. Two kinds of format character are kept. The
// two zero-width joiners are ordinary content in Persian and several Indic
// scripts, where removing one corrupts a word. The prepended concatenation
// marks — U+0600 ARABIC NUMBER SIGN, U+06DD ARABIC END OF AYAH and eleven
// more — draw a visible sign spanning the digits after them, so removing one
// would make two names that render differently read alike (#421). What
// decides is drawing, not Unicode's default-ignorable list: U+FFF9-U+FFFB
// INTERLINEAR ANNOTATION and the Egyptian hieroglyph format controls are off
// that list too, but draw no glyph of their own and are removed with the rest.
// A mark is visible like a letter, so a name of nothing but one is a real
// title, and one inside a year's brackets, "Film (؀1982)", means the bracket
// holds no plain year and stays in the title.
//
// A name left with nothing at all is a name that parsed to nothing, and takes
// the answer that already exists for one — a film is reported rather than
// indexed under a blank, a series falls back to its folder name with the same
// characters stripped from that too. "Nothing at all" is judged by what would
// render rather than by what is left in the string: the two zero-width joiners
// are kept as content beside a letter, but a name that is only joiners has no
// letter for them to join and counts as nothing too (#342), and so does one
// that is only whitespace, a no-break or an ideographic space as much as a
// plain one. So does one that is only default-ignorable runes the scrub
// keeps — a Hangul filler, a combining grapheme joiner, a variation selector
// with nothing to select — which draw nothing of their own (#420), and so
// does one that is only the symbols drawn empty by design, U+2800 BRAILLE
// PATTERN BLANK and U+1D159 MUSICAL SYMBOL NULL NOTEHEAD (#451). Any other
// glyph a font merely happens to draw blank is outside that and still counts
// as a title. At either edge of a title the same reasoning trims a joiner
// outright, and whitespace of any kind, those default-ignorables and those
// blank glyphs with it, along with the dangling separators any of them
// would otherwise shield from the trim: an edge joiner has a neighbour on one
// side only, so it joins nothing and renders as nothing (#387), and a
// no-break space or a Hangul filler there renders as nothing just the same
// (#391, #420). A variation selector at a title's end is the exception: it
// chooses how the rune in front of it is drawn, so it goes only together with
// that rune. One between two letters is never at an edge and is left exactly
// as it was typed.
//
// That judgement of what renders as nothing is textsafe.VisiblyEmpty, which
// one caller outside this package asks of text of its own:
// internal/api refuses a pairing device's name as missing when, stripped and
// collapsed, it is nothing but those runes, which is no title but takes the
// same answer (#369).
//
// The scrub itself, that judgement, the rendering the lookalike rules below
// compare names by and the escapes a report row's path is written through are
// internal/textsafe's, a leaf package this one imports: they are about
// untrusted text on its way to a screen rather than about paths, and
// internal/api, internal/scanner and internal/media put text of their own
// through them. What stays here is every rule that reads a path — which part
// of a name is a title, which claimants collide, and what is reported.
//
// A series folder that is nothing but control or bidi-formatting characters is
// a name this package cannot leave with a real title, so it marks them
// instead of stripping or keeping them: an unterminated directional override
// reorders whatever renders after it, not only the text it sat in, so this is
// the one place in the package that never carries one through intact. A
// series folder that is nothing but the kept joiners takes the same answer,
// and it is the one place the joiners are marked rather than kept: with no
// letter to join they are only an invisible title, and marking them corrupts
// no word (#382). So does a series folder that is nothing but whitespace — a
// lone space, a no-break space, a line separator — and it is the one place
// whitespace is marked rather than collapsed: with no words to keep apart a
// space is only a blank tile, and collapsing it would leave exactly the
// nothing the fallback exists to avoid (#386). A series folder that is nothing
// but default-ignorable runes is marked the same way (#420). Whatever the mix,
// the folder comes back as one U+FFFD per rune. A season or episode title left
// with nothing but joiners, whitespace or default-ignorable runes has no
// folder it must show, and is simply absent, the same as one left with
// nothing at all.
//
// # Season folders
//
// A season folder is the word "season" or the word "staffel", in any case,
// followed by digits — the library is bilingual and those are the two words it
// uses. Nothing else is accepted by default: not S01, not a bare 01, not
// Specials, and not the titled bare number the opt-in below admits. Every
// shape a parser accepts is a folder it can misread, and a folder this package
// declines is reported rather than dropped, so the household finds out.
//
// A caller can opt one call into a second shape, Override.BareSeasonFolders:
// a bare number of one or two digits as written, a separator, and a title, as
// in "04 - The Final Case" (#613, ADR 0020). Each part of that grammar keeps
// out a folder the closed list exists to keep out — three or more digits a
// year or "1080", the required separator "4K", the required title a lone
// "01" — and a series holding any word-form folder reads no bare folder at
// all, reporting every bare folder's files ReasonBareSeasonBesideExplicit, so
// an extras folder named "01 - Making of" beside "Season 01" never competes
// for the number. A series this call was not handed in full has every bare
// season withheld instead (ReasonBareSeasonIncomplete), since the word-form
// folder that would refuse them may be among the files left out. Without the
// opt-in a bare folder is declined as it always was.
//
// Whatever follows the number becomes the season title, which is where
// "Season 04 - The Final Cases" gets its second half. That title is tidied
// the same way an episode title is, dots and underscores included, so
// "Season.04.The.Final.Cases" reads the same as the dash-separated spelling
// above (#392).
//
// Season 0 is accepted, because the folder is authoritative over everything in
// the path and 0 is a number.
// It is excluded from the anchor chain, though: specials are numbered
// independently of the run of episodes, and letting a bonus disc set the anchor
// would make season 1 answerable to it.
//
// # Episode numbering
//
// Read off a path, the episode number is the leading run of digits in the
// filename and nothing else. The rest of the name is a title, never a number. In particular there is
// no combined form: a leading 103 is episode 103, never season 1 episode 3.
// Splitting digits that way is unresolvable without knowing which convention
// wrote the file, and guessing it silently renumbers a whole series.
//
// Those digits mean one of two things — the position within the season, or the
// position within the whole series — and which one is resolved per season
// folder, from the numbers themselves:
//
//   - The season number comes from the folder. A filename never overrides it;
//     only an embedded season tag does.
//   - For each folder, take the minimum and the maximum of its numbers.
//   - A minimum at or below MaxSeasonRelativeStart reads as season-relative.
//   - A minimum above the previous season's maximum reads as absolute, and the
//     season-relative number is that number minus the previous maximum. This
//     needs a previous season that produced a number: with no anchor there is
//     nothing for an absolute reading to continue from, so a first season
//     starting at 10 is not absolute on the technicality that 10 exceeds
//     nothing.
//   - Neither: the folder is ambiguous. It is still indexed, with its numbers
//     as written, and counted — not named — in the scan report.
//
// The order of those last three is the precedence and is fixed. A short first
// season followed by a season starting at 3 satisfies both readings, and
// resolveMode settles it the way the specification lists it rather than the way
// the code happens to fall out — an emergent order is one that changes when
// somebody tidies a switch.
//
// Numbering is never assumed continuous. Gaps inside a season are ordinary, and
// every rule keys on the minimum rather than on run length or completeness, so
// a season missing three episodes in the middle detects exactly as one that is
// not.
//
// # The anchor is the number as written
//
// The value carried from one season to the next is the highest number that
// appeared on a file, not the highest number this package resolved. For an
// absolute season those differ, and the raw one is the continuing count the
// next season has to be compared against. Chaining resolved numbers instead is
// the single most natural way to get this wrong: it works perfectly until the
// second absolute season in a row.
//
// It is the previous season's maximum rather than a running one, so each season
// replaces it and a short season lowers it. That is what the rule says, and it
// is what lets a series go back to season-relative numbering partway through.
//
// Two seasons contribute no anchor: season 0, and any season whose files all
// failed to yield a number. In both cases the next season compares against the
// last season that did produce one. A season withheld for a lookalike folder is
// not among them: nothing is resolved for it, but the highest number written
// under any of its claimants still anchors the next season, so withholding one
// season never renumbers its neighbour (#399). Nor is a season whose every
// episode slot was withheld for a lookalike file: it produces no season, but
// the numbers written on its files still anchor the next one (#419).
//
// A truncated call withholds every anchor rather than one. Told that its file
// list may be incomplete, this package chains nothing at all and reads each
// season as though it were the first, because the season it would have chained
// off may be one the caller left out rather than one the library lacks. That is
// ParseSeries's truncated parameter, and its doc has the trade.
//
// # Reasons are API text
//
// A file that cannot be placed becomes an Unmatched, and its Reason is
// persisted in unmatched_file.reason and served to clients through the
// contract's UnmatchedFile schema. That makes these strings part of the API
// surface rather than diagnostics: they live together in reasons.go, changing
// one leaves rows written by an older build reading differently, and they are
// written for somebody reading a scan report rather than for a log.
//
// No reason contains a path, a folder name, or any value copied out of a
// filename — not even the offending number, which Unmatched.Path already makes
// visible. Filenames on a shared drive are written by whoever has write access
// to it, and a string that is persisted and then served is the wrong place to
// find out that this was not considered.
//
// # Forcing the mode instead of detecting it
//
// Detection is expected to be wrong occasionally, and the specification says
// fixing it must never need a code change. ParseSeries therefore takes an
// Override: a mode for the series, a mode per season number, or both, with the
// per-season entry winning. Whatever it names replaces what the rules above
// would have decided for that season folder.
//
// The seam is deliberately that narrow. A mode override stands in for
// resolveMode's answer and nothing else — it does not change which files are placed, which
// folder owns a season number, or what the next season is compared against,
// since the anchor is the highest number as written rather than the resolved
// one. A season forced to absolute with no anchor behind it therefore has
// nothing to subtract: the mode changes and the numbers do not, and they are
// returned exactly as the filenames wrote them.
//
// No result field records that an override applied, and none is needed: the
// number as written is always recoverable from what is returned — EpisodeNumber
// carries it for a season-relative or ambiguous season, AbsoluteNumber for an
// absolute one.
//
// What arrives here is a resolved answer rather than configuration, and this
// package checks none of it. Which series and seasons an operator may name, and
// the refusal of ambiguous as something worth forcing, are internal/config's
// rules; an Override that carries ambiguous anyway is applied as given, and one
// naming a season this series does not have simply matches nothing.
//
// # What a file says about itself
//
// A file can carry its own season number, episode number and title — the MP4
// atoms tvsn, tves and ©nam — and a caller that has read them hands them to
// ParseSeries in Override.Embedded, keyed by path (#599). Each field a file
// carries outranks the one its path would have given; a field it does not
// carry is left to the path exactly as before, so an untagged library parses
// as it always did. A path that does not stay below the series folder is
// refused whatever it carries: that is containment, not naming.
//
// An embedded season places the file in that season wherever it sits — loose in
// the series folder, nested deeper, under a folder that lost its number to
// another, or under a bare folder a word-form one turned away — and a season
// only tags name has no folder name and no title. An embedded episode number
// replaces the filename's digits, and so places a name that has none. It is
// season-relative by definition: it never reads as absolute and carries no
// AbsoluteNumber, and it has no say in its folder's mode, so a season made only
// of tagged files is season-relative whatever an override asks. It still counts
// toward the anchor the next season reads, being the number the household's
// file says it is. An embedded title replaces what followed the number, unless
// it renders as nothing — EmbeddedTitle holds a tag to the rule a path title
// already meets.
//
// Two scopes no tag can leave or enter. A file inside a withheld season folder
// — a lookalike claimant, or a bare folder on a truncated call — stays reported
// with that folder's reason, so a share writer cannot tag their way out of a
// collision; and a file whose tag names a withheld season number is reported
// with that number's reason rather than writing into a season this call leaves
// alone. A tagged file and a path-numbered one claiming one slot are two
// claimants like any other, settled by path order and the lookalike rules.
//
// A film's title and a series' title are not this package's to override.
// internal/scanner puts a film's title tag ahead of ParseMovie's answer —
// rescuing a film ParseMovie could not place — and the show name most of a
// series' episodes embed ahead of ParsedSeries.Title, while the folder name
// stays the series' key.
//
// # The results are this package's own types
//
// ParsedMovie and its siblings mirror the parsed half of the library types
// without being them, for the same reason media.Info mirrors the probed half of
// library.MediaFile: the fields this package cannot fill are not absent, they
// are somebody else's. An identifier is minted once per natural key when the
// scanner first reconciles a file, and a timestamp comes from the scanner's
// clock — an empty string is not an unminted identifier, it is an invalid one.
//
// Two more reasons are specific here. Every result carries the file's path
// relative to the library root, because that is the scanner's key back to a
// media_file row, and library.Episode has no field for it. And what comes back
// is a tree, because detection is a tree walk, while the library types are flat
// rows joined by parent identifiers.
//
// library.NumberingMode is the exception and is used verbatim. It is the one
// library declaration that is a pure parse output with no identity attached, so
// borrowing it costs nothing and keeps one spelling of the three modes. The
// dependency direction is unchanged: this package imports library, and library
// imports nothing.
//
// The cost is a mapping layer in the scanner, and it is the same cost media
// already pays: a field added here has to be added there too, and nothing in
// the compiler will say so.
//
// # Known and accepted limits
//
// Paths are slash-separated and handled with path rather than path/filepath, so
// this package behaves identically on the machine it is developed on and on the
// Pi it runs on. That is a constraint on the scanner, which has to supply
// slash-separated relative paths — which it must anyway, since they are what
// gets stored and served.
//
// An empty season folder is invisible. This package only ever sees files, so a
// folder with nothing in it produces no season and no report entry. There is no
// file to report, and a season row with no episodes is not a fact worth
// keeping.
//
// An episode number of zero is not an episode. 00 - Recap is reported rather
// than indexed as an episode, which keeps 1 as the floor everywhere instead of
// having one floor for detection and another for storage. The numbering-mode
// override above does not reach it, and is not the fix for it: an Override
// forces how a season's numbers are read, never what counts as a number at all,
// so a genuine episode 0 is in the scan report and nowhere else however the
// season is configured. Leading zeros themselves are only padding — 0001 is
// episode 1.
//
// A digit run longer than four significant digits is not an episode either,
// which is what a date-named file produces — 20240115 - News is reported rather
// than indexed as episode twenty million.
//
// Two files that resolve to the same slot cannot both hold it, because the
// index makes (season, episode number) unique. The one whose path sorts first
// wins and the rest are reported — still indexed as files, just without an
// episode of their own. Unless the winner has a lookalike: a second file in the
// same season folder whose name renders the same, such as "01 - Die Anfänge.mp4"
// spelled with a tab, a decomposed ä or a spliced grapheme joiner, any of which
// sorts below the plain spelling and so would win by bytes alone. The stem and
// the extension are compared apart, so whitespace hidden just before the dot
// counts too. Then no file is trusted with the slot: every claimant is
// reported, a third plainly different one included, nothing is written for it,
// and an episode an earlier scan indexed there keeps its row (#419). The
// extension and the padding on the number count as hidden as well, because the
// app shows only the title after the number and a default Finder or Explorer
// view hides the extension: "02 - Lügen.m4v", "02 - Lügen.MP4" or
// "002 - Lügen.mp4" beside "02 - Lügen.mp4" withholds the slot just the same,
// and removing one copy settles it (#423). So does a twin the app shows under
// the same title, since every claimant of the slot carries the same number and
// the title is all the app shows of it: the separator after the number and the
// punctuation at the title's edges are trimmed from it, so "01- Pilot.mp4",
// "01. Pilot.mp4", "01 – Pilot.mp4" or "01 - Pilot-.mp4" beside
// "01 - Pilot.mp4" withholds the slot, as does "01_Der_Wald.mp4" beside
// "01 - Der Wald.mp4", the app reading dots and underscores in a title with no
// space as spaces. Files carrying nothing but the number, "02.mp4" beside
// "02 - .mp4", show no title at all and so withhold the slot between them
// (#429). So does a twin whose title differs from the winner's only by letters
// of another script, "02  Lügеn.mp4" with a Cyrillic е, its doubled space
// sorting it below "02 - Lügen.mp4", and so does a winner whose own title is
// spliced from two scripts, "02  Cafе́.mp4" or "02  LіttIe.mp4", which the
// position-by-position comparison cannot pair with the plain spelling. Both
// rules compare scripts, not glyphs, so "Dark" beside "Дark" withholds the slot
// as well, while an "l" written for an "I" within Latin does not (#439). Case
// within the title is on screen, so "01 - pilot.mp4" beside "01 - Pilot.mp4"
// stays an ordinary duplicate, and so does punctuation inside it:
// "01 - Der-Wald.mp4" beside "01 - Der Wald.mp4".
//
// Two folders claiming one season number are the same problem a level up, which
// is what a series holding both "Season 1" and "Staffel 01" produces. There the
// folder carrying no title of its own wins, so that a "Season 1 extras" beside
// a "Season 1" cannot take the number and leave the real season reported; ties
// beyond that go to the earlier name. Unless the winner has a lookalike — a
// second folder whose name renders the same, such as "Season\r01" beside
// "Season 01", which wins the byte comparison by its choice of whitespace. Then
// no folder is trusted with the number: every claimant's files are reported,
// nothing is resolved for that season, and the next season's numbering still
// reads it as the season before (#399). The same holds when the winner carries
// a title and the episode slot's two script rules, below, refuse it: another
// claimant's title differs from it only by letters of another script, as
// "Staffel 01 - Сар" in Cyrillic beside "Season 01 - Cap", or its own title is
// spliced from two scripts (#502). A lone folder is never withheld for its
// title, and neither is an untitled winner — the plain "Season 01" stays the
// one spelling a household can always fall back on.
//
// Two series folders whose names render the same are that problem one level
// further up, with one difference: they claim nothing beyond their own names,
// so there is no winner to pick. ClaimSeriesFolders withholds every folder in
// such a group — "Die Anfänge" written decomposed by a Mac beside the
// precomposed spelling, say — and reports each file below it, rather than let
// the library show one series as two tiles under one name (#414). Only the
// names handed in are compared, never one an earlier scan indexed: a folder
// renamed to a lookalike spelling of its old name is a rename, not a twin.
//
// Two spellings of one text are lookalikes too: "Die Anfänge" typed with a
// precomposed ä beside the decomposed "a" plus combining diaeresis a Mac can
// write over SMB. Names are compared in Unicode canonical form (NFC), so
// canonically equivalent spellings — the Kelvin sign and K among them — are one
// name (#406). Before that, every rune that draws nothing is dropped: every
// rune Unicode defines as default-ignorable, a combining grapheme joiner or a
// variation selector as much as a zero-width space, and the format characters
// the titles drop that sit off that list, U+FFF9-U+FFFB among them. A
// prepended concatenation mark is format too but draws, so it is kept and
// compared like a letter: "Season ۝12" and "Season 12" are not lookalikes
// (#421). "Die Anfänge" with a
// grapheme joiner spliced between the "a" and its diaeresis is still a
// lookalike of the precomposed spelling, though the joiner keeps the two from
// composing (#413). The Hangul fillers are the one exception: they are
// default-ignorable too, but most fonts draw them as a blank the width of a
// space, so they compare as a space rather than vanishing. The consequence is
// deliberate: two folders that differ only by a variation selector, which
// picks an emoji's presentation and so can draw differently, are lookalikes
// too and withhold the season rather than being an ordinary duplicate. Titles
// keep their variation selectors either way; only the comparison drops them.
// Every rule in this paragraph and the next applies to file names claiming one
// episode slot and to series folder names exactly as it does to folder names
// claiming one season; only the extension, padding and title folds above are
// for files claiming one episode slot alone, and the two script rules are for
// the claimants of one episode slot or one season number, never for series
// folders.
//
// Reported as they are, the claimants would draw alike in the scan report too,
// so textsafe.EscapeLookalikePath writes out whatever this comparison folds away that
// draws nothing — an extension, padding or separator twin already reads apart;
// internal/scanner applies it to every lookalike row, and to any ordinary row
// that would draw like one (#494), and marks the claimant the index already
// plays (#424). No script is folded, so beyond what that comparison folds it
// also writes out every letter outside the path's dominant script that the
// Highly Restrictive combinations below would not allow beside it (#504):
// "01 - Cap.mp4" beside "01 - Сар.mp4" under a Latin series folder reads
// "01 - Cap.mp4" and "01 - \u{421}\u{430}\u{440}.mp4". Dominance is counted
// over the whole relative path, extension aside, rather than per segment,
// because a file name's stem alone is usually one word in one script and would
// always find its own script dominant. A path with no letter of a script that
// may stand beside Latin — Latin itself, Han, Hiragana, Katakana, Bopomofo or
// Hangul — would otherwise dominate itself and read like its Latin twin, so it
// is judged against Latin instead (#533) and every letter is written out,
// however many such scripts, Cyrillic, Greek or Arabic among them, it spells;
// a path wholly in those that may stand beside Latin is left as it is. So
// "1883/01 - Сар.mp4", under a series folder named in digits alone, reads "1883/01 - \u{421}\u{430}\u{440}.mp4" beside
// "1883/01 - Cap.mp4". The rule leaves gaps of its own: two scripts that share
// one of those combinations are never written out against each other, so a
// title in Han and its twin in Katakana, a 力 for a カ, still read alike; and a
// lookalike within one script, an "l" for an "I", is not a script difference
// at all.
//
// Withholding is reported back as scopes as well as rows: ParseSeries names the
// season numbers and episode slots it withheld in ParsedSeries.WithheldSeasons
// and WithheldEpisodes, and RendersLikeAny asks the series-folder comparison of
// one name against a RenderedSet, whose names NewRenderedSet rendered once, so
// each question renders only the name asked about. A caller that indexed
// something there earlier can then tell a season or episode withheld from one
// the household removed, and keep its rows while the collision stands rather
// than drop them (#443). RendersLikeAnyPath asks the same question of a whole
// reported path, segment by segment, against a RenderedPathSet, which is how
// internal/scanner finds an ordinary row that would draw like a lookalike row
// and writes it out the same way (#494). Each lookalike row also names its
// collision in Unmatched.Collision — the group it was withheld with and the
// file or folder claiming within it — since a row explains itself only beside
// its rivals, and a caller that has to cap its rows can then keep or drop a
// group whole (#458).
//
// Two kinds of near-twin are deliberately not folded. A letter from another
// script that merely looks the same, a Cyrillic "а" for a Latin "a", is a
// different character: textsafe.RenderedName folds no scripts, recognising such a
// letter as a lookalike needs the Unicode confusables data this package does
// not carry, and a mixed-script library has every right to two series folders
// "Cap" and "Сар". A compatibility variant, such as a fullwidth letter or a
// superscript, is one compatibility folding (NFKC) would merge, but it looks
// different on screen, and a household can tell the two names apart; that
// pair stays an ordinary duplicate everywhere.
//
// The script rule has two scoped exceptions: the files claiming one episode
// slot (#439), and the folders claiming one season number (#502). In both, two
// claimants can never both be indexed, so the only question is whether the
// winner the byte order or beatsClaim picked may keep the slot, and
// withholding costs a legitimate pair no more than a report row per file —
// removing the duplicate brings the episode or the season back. Two questions
// are put to the winner's title there, neither of them a UTS #39 skeleton.
// The first is positional: another claimant's title has the same number of
// runes, and at every position where the two differ both runes are letters of
// two different scripts, the Common and Inherited pseudo-scripts counting as
// none. The second is mixed script: the winner's own title spells its letters
// in more than one script, beyond the combinations UTS #39's Highly
// Restrictive level allows — Latin with Han, Hiragana and Katakana, Latin with
// Han and Bopomofo, Latin with Han and Hangul. Both over-approximate on
// purpose: "Dark" beside "Дark" is withheld though nobody would confuse the
// letters, two legitimately different titles of equal length in unrelated
// scripts are withheld rather than decided on bytes, and a legitimate
// two-script winner title, a Cyrillic title with a Latin word in it, is
// withheld beside a plain duplicate — reported, not lost. They
// under-approximate too: a lookalike within one script, an "l" for an "I" or a
// "1" for an "l", is still decided on bytes.
//
// For season folders the two questions read the title each folder name parses
// to, not the whole name. The season word is matched in ASCII alone, so a whole
// name with a Cyrillic title would always count as mixed, and "Season 01 - Cap"
// beside "Staffel 01 - Сар" lines up position by position only once the season
// words are cut away. Only a titled winner is asked, and only when another
// folder claims the number: beatsClaim already lets the untitled "Season 01"
// beat any titled twin, so the exposure is the titled form alone, and a lone
// folder titled in Cyrillic, or in a script mix a household writes, has no
// rival to be confused with.
//
// Series folders are not covered by either exception, and that is a decision,
// not a gap (#503). Two of them can both be indexed, so the slot argument does
// not carry over: the "Cap" and "Сар" above are two series, and withholding
// either would hide a show the household owns rather than settle a claim. The
// mixed-script question fails the same way: a series name spliced from two
// scripts is a name a household writes, and with no slot at stake there is
// nothing for it to yield. The positional question would not fit the grouping
// either: ClaimSeriesFolders finds lookalikes by keying each folder on its
// rendering, and a comparison between two names reduces to no such key, so
// catching script twins would take either a pass over every pair of distinct
// renderings, in a root that can hold far more series than a series holds
// season folders, or a UTS #39 skeleton, which needs the confusables data this
// package does not carry. So "Dark" beside a copy with its "a" swapped
// for U+0430 CYRILLIC SMALL LETTER A, and a name respelled wholly in another
// script beside the original, stay two series and withhold nothing.
//
// A path handed in twice counts as two files, so the second one is reported as
// a duplicate of the first — identical bytes are the same name, never a
// lookalike of it. A walk does not produce that, and de-duplicating
// here would hide a caller sending the same file twice rather than fix it.
//
// Of its path, a movie takes its title from its own filename only. A file named
// movie.mp4 inside a folder named Blade Runner (1982) is titled "movie", because
// reaching for the folder is right for exactly one library layout and wrong for
// the one this server is built around, where a movie root holds files. A title
// tag the file carries is what fixes that, and it is applied by internal/scanner,
// not here.
//
// A dot-segment that mixes a few ordinary bytes with an invalid UTF-8 byte
// cannot always be told apart from a short foreign-language title fragment
// written in a legacy encoding — "Fu\xdf", a German word's final syllable
// with its ß corrupted, scrubs to the same short, non-empty, unspaced shape
// of remainder as "mp3\xdf", a three-letter extension with the same corruption
// (#336). stripExtension closes the leak this reopens for a real extension
// immediately followed by corruption, since nothing about that shape is
// ambiguous; it does not resolve the mixed case, which would need an
// extension allow-list this package deliberately doesn't have. A related
// leak — U+200C/U+200D, kept rather than dropped by textsafe.StripControlAndBidi, can
// defeat the same bound with no invalid byte involved — is closed instead
// (#338), by a carve-out scoped to the boundary scrub alone rather than to
// textsafe.StripControlAndBidi itself, since the two runes are genuine title content
// wherever something visible is still standing beside them. Two other places
// do not carry them through either, each for that same reason read a
// different way: the series-folder marking above marks them rather than
// dropping them, since nothing visible is standing beside them there (#382),
// and the trim at a title's two edges takes one off with the separators, since
// what stands beside it there is on one side only (#387). See stripExtension's
// own doc for the full reasoning behind the boundary carve-out. Every other
// non-whitespace rune that draws nothing is discounted there too, but only
// when it trails the suffix (#452): textsafe.StripControlAndBidi keeps those runes
// everywhere, and a Hangul filler ahead of letters, as in "Mr." + U+3164 +
// "Rob", is a space stand-in in a title rather than noise after an extension.
//
// The scrubbed suffix's length is bounded; the raw suffix behind it is not
// (#340). A run of characters the boundary scrub drops at zero cost, ahead
// of a short real extension, can be arbitrarily long and still pass — a
// gap left open on purpose rather than closed with an arbitrary cap, for
// the same reason this package has no extension allow-list of its own:
// internal/scanner's own allow-list is what actually stands between this
// package and an untrusted filename, and it never hands ParseMovie or
// ParseSeries anything but an already-clean, already-short extension. See
// stripExtension's own doc for the full reasoning.
//
// Output is deterministic and does not depend on the order the paths arrive in:
// seasons come back ascending by number, episodes ascending by resolved number,
// and unmatched files ascending by path.
package naming
