package naming

// Why a path could not be placed.
//
// These are persisted in unmatched_file.reason and served to clients as
// UnmatchedFile.reason, which makes them API text rather than diagnostics. They
// live together for the same reason internal/media keeps its playability
// reasons in one file: changing one leaves rows written by an older build
// reading differently, so the set is easier to hold to if it is visible at
// once. The web client also keys its "How to fix" hints on these exact texts
// (web/src/admin/unmatchedHints.ts), and its test reads this file: a reworded
// or new reason needs a hint there too, and each Reason declaration must stay
// one plain double-quoted literal for that test to parse it.
//
// Two of them are byte-identical to strings this repository already ships —
// ReasonNoSeasonFolder is the example in contracts/openapi.yaml, and
// ReasonNoEpisodeNumber is what storage's repository test writes. Matching them
// costs nothing and keeps the documentation honest.
//
// None of them contains a path, a folder name, or any value copied out of a
// filename, including the offending number: Unmatched.Path already names the
// file, and a filename on a shared drive is written by whoever can write to
// that drive. A string that is persisted and then served is the wrong place to
// discover that.
const (
	// ReasonNoTitle is a file whose name leaves nothing behind once its
	// extension and its punctuation are taken off — ".mp4", or "- -.mp4" — so
	// there is no title to index it under. "Nothing" is measured by what would
	// render rather than by the byte count: a name of nothing but the
	// zero-width joiners the title rules keep as content beside a letter is
	// reported the same way, since with no letter to join they leave a title
	// that shows as nothing (#342).
	ReasonNoTitle = "no title in the filename"

	// ReasonNoSeasonFolder is a file that is not exactly one season folder
	// below its series: loose in the series folder, under a directory that is
	// not a season folder, or nested deeper than that.
	ReasonNoSeasonFolder = "no season folder above the file"

	// ReasonBareSeasonBesideExplicit is a file below a bare-number folder —
	// "01 - Extras" — in a series that also holds a "Season" or "Staffel"
	// folder, under a library opted into the bare form (#613). The folder would
	// have been read as a season on its own; it is refused because a series
	// laid out with the season word is taken to use it for every season, and a
	// numbered folder beside those is far likelier extras than a season. Never
	// reported without the opt-in, where such a file is ReasonNoSeasonFolder as
	// it always was. The text names the two words rather than the folder, for
	// the reason the list above gives.
	ReasonBareSeasonBesideExplicit = "this series has Season or Staffel folders, so a folder named with a bare number is not read as a season"

	// ReasonBareSeasonIncomplete is a file below a bare-number folder, under a
	// library opted into the bare form, in a series this scan could not read in
	// full — over the per-folder file cap, with a subtree skipped, or under a
	// truncated walk (#613). A "Season" or "Staffel" folder among the files it
	// never saw would turn every bare folder away, so rather than guess, the
	// season is withheld the way a lookalike one is: nothing is written for it,
	// what an earlier complete scan indexed stays as it was, and the next
	// complete scan reads it.
	ReasonBareSeasonIncomplete = "this series could not be read in full this scan, so a folder named with a bare number is kept as it was until it can be"

	// ReasonNoEpisodeNumber is a filename that does not begin with digits.
	// There is nowhere else to look — the number is the leading run or it is
	// not there.
	ReasonNoEpisodeNumber = "no leading episode number"

	// ReasonEpisodeNumberZero is a leading run of digits that reads as zero.
	// Episodes are counted from one, so this is a recap or a trailer named as
	// though it were an episode.
	ReasonEpisodeNumberZero = "the leading episode number is zero"

	// ReasonEpisodeNumberTooLarge is a run of digits too long to be an episode
	// number, which is what a file named after a date produces.
	ReasonEpisodeNumberTooLarge = "the leading number is too large to be an episode number"

	// ReasonDuplicateEpisode is a second file resolving to a slot another file
	// in the same season already took. Only one of them can be indexed, because
	// a season numbers each episode once. Never reported for a slot whose
	// winning file has a lookalike, or whose winner's title is spliced from
	// scripts not normally used together: ReasonConfusableEpisode takes its
	// place there, for the winner as well as the losers.
	ReasonDuplicateEpisode = "another file in this season already has this episode number"

	// ReasonConfusableEpisode is any file claiming an episode slot whose winning
	// file has a lookalike, or whose winner's title mixes scripts not normally
	// used together (see below). A lookalike is another file in the same season
	// folder resolving to the same number under a name that renders the same,
	// or that differs
	// only in what the app never shows or shows alike, such as "01 -
	// Die Anfänge.mp4" beside "01 - Die Anfänge.mp4". Neither name can be
	// trusted over the other, so every claimant is reported, including a third,
	// plainly different file: nothing is written for the slot, and what an
	// earlier scan indexed for it stays as it was (#419). A name differing only
	// by an extension or padding the app never shows is a lookalike too, such
	// as "002 - Lügen.m4v" beside "02 - Lügen.mp4" (#423), and so is one the
	// app shows under the same title, differing only by the separator after
	// its number or punctuation at the title's edges, such as "02 - Lügen-.mp4"
	// beside "02 - Lügen.mp4" (#429). So is one whose title differs from the
	// winner's only by letters of another script, "02  Lügеn.mp4" with a
	// Cyrillic е, and every claimant of a slot whose winner's title is spliced
	// from two scripts, such as "02  LіttIe.mp4" (#439). A script twin does
	// look the same to the household, but a spliced winner needs no twin at
	// all: beside it may stand only plainly different files, so the text names
	// a title mixing writing systems as a cause of its own (#534). It says
	// "titles" because the rule is asked of the title the app shows, and "not
	// normally used together" because a Japanese title mixing Han and Kana, or
	// one setting Han beside Latin, is never withheld for it. Rows an older
	// build persisted keep the earlier text until a scan of their library gets
	// as far as replacing its findings. The scanner reports each claimant's
	// path escaped through textsafe.EscapeLookalikePath, and the one the index already plays
	// under its own Indexed variant of this reason (#424). The text names the
	// extension, padding and punctuation twins outright, because on the share
	// they look plainly different (#430). It names no count of claimants, and
	// says only that at least two of the names are alike, because the same text
	// reaches the third, plainly different file too (#475).
	ReasonConfusableEpisode = "more than one file in this season claims this episode number, and at least two of their names look the same or differ only by extension, leading zeros or punctuation around the title, or one of their titles mixes writing systems not normally used together"

	// ReasonDuplicateSeasonFolder is a file below a second folder claiming a
	// season number another folder already took, which is what a series holding
	// both "Season 1" and "Staffel 01" produces. Never reported for a number
	// whose winning folder has a lookalike, or whose titled winner's title is
	// spliced from scripts not normally used together:
	// ReasonConfusableSeasonFolder takes its place there, for the winner's
	// files as well as the losers'.
	ReasonDuplicateSeasonFolder = "another folder in this series already has this season number"

	// ReasonConfusableSeasonFolder is a file below any folder claiming a season
	// number whose winning folder has a lookalike, or whose titled winner's
	// title mixes scripts not normally used together (see below). A lookalike
	// is another folder whose name renders the same, such as "Season\r01"
	// beside "Season 01". Neither name can be trusted over the other, so every
	// claimant's files are reported,
	// including a third, plainly different folder's: nothing is written for the
	// season, and what an earlier scan indexed for it stays as it was (#399).
	// So is a folder whose title differs from the titled winner's only by
	// letters of another script, "Staffel 01 - Сар" with Cyrillic letters
	// beside "Season 01 - Cap", and every claimant of a number whose titled
	// winner's own title is spliced from two scripts (#502) — the episode
	// slot's script rule, asked of titles rather than whole names, since the
	// season word in front of a title is always Latin. As for
	// ReasonConfusableEpisode, the text names a spliced title as a cause of its
	// own, because such a winner is withheld with no lookalike beside it (#534).
	// The scanner reports each file's path escaped through textsafe.EscapeLookalikePath,
	// and a file the index already plays under its own Indexed variant of this
	// reason (#424). Like ReasonConfusableEpisode, the text names no count of
	// claimants, so it stays true for the third folder's files (#475).
	ReasonConfusableSeasonFolder = "more than one folder in this series claims this season number, and at least two of their names look the same or one of their titles mixes writing systems not normally used together"

	// ReasonConfusableSeriesFolder is a file below a series folder whose name
	// renders the same as another series folder's in the same library — "Die
	// Anfänge" written once decomposed, as a Mac writes it over SMB, and once
	// precomposed, or once with a combining grapheme joiner spliced in. Two
	// distinct folder names are two distinct series, so there is no winner to
	// pick: every lookalike folder's files are reported, nothing is written for
	// any of them, and what an earlier scan indexed for them stays as it was
	// (#414). The scanner reports each file's path escaped through
	// textsafe.EscapeLookalikePath, and a file the index already plays under its own
	// Indexed variant of this reason. The text speaks of this folder and
	// another rather than of two, because three spellings of one name are
	// withheld the same way (#475). Unlike the episode and season reasons it
	// can speak of this one folder, because a series group has no plainly
	// different member: every folder withheld is a lookalike of another.
	ReasonConfusableSeriesFolder = "this series folder's name looks the same as another series folder's in this library"

	// ReasonConfusableShow is ReasonConfusableSeriesFolder for a series keyed
	// by show (#601): a TV-Show-tagged file whose embedded show name renders
	// the same as another show's in the same library — "Die Anfänge" tagged once
	// decomposed and once precomposed, or with a zero-width character spliced
	// in. Like the folder reason it folds no scripts (#503). Withheld whole for
	// the same reason — two tiles that read alike, one of them anybody with
	// write access to the share can plant — and reported, under ClaimShows, at
	// the file's own path, since a show has no folder.
	ReasonConfusableShow = "this file's embedded show name looks the same as another show's in this library"

	// ReasonPathNotRelative is a path that is empty, absolute, or climbing out
	// of the library root, or a series folder that is not a single directory
	// below it. Nothing upstream should produce one; rejecting them all here is
	// what makes "no mount point reaches a stored path" a property of this
	// package rather than a habit of its callers.
	//
	// The Unmatched this reason attaches to always carries an empty Path (see
	// its doc comment) — considered and declined (#54) as a place to keep any
	// identifying fragment of the rejected value. The value itself is exactly
	// what must not reach a client, and it is what would have to supply the
	// identifier: an absolute path or one climbing out of the root can still
	// name something real outside the library, and even its base name is a
	// piece of that same path. A folder-level identifier from the scanner (the
	// library a rejection was found under, already carried by the enclosing
	// scan report) is the only safe substitute, and it already exists.
	ReasonPathNotRelative = "the path is not below the library root"
)
