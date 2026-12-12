# 0020. Read bare-number season folders behind a per-library opt-in

## Status

Accepted 2026-10-31, for [#613](https://github.com/juthoff/Media-Player-archive/issues/613). Widens the
season-folder rule the [README](../../README.md#episode-numbering) and
`server/internal/naming` state. That rule was never recorded here, so nothing is superseded.

## Context

A season folder has been the word `Season` or `Staffel` followed by digits, and nothing else. The
list was closed on purpose and the package says why: each extra shape a parser accepts is a folder
it can misread, and the classic one is a directory named `1080p` read as season 1080. A folder
the parser declines is reported, not dropped, so the household finds out and can rename it.

Some libraries are laid out with the number first and no word at all:
`Series/04 - The Final Case/01 - Pilot.mp4`. Under the closed rule every file in such a library
is unmatched with `no season folder above the file`, and the only fix is renaming every season
folder on the share.

"Read a folder as a season if it is a directory holding media files" cannot be the guard. Every
folder the parser ever sees already qualifies: the scanner hands it only media-file paths, and a
season folder is by definition the directory a file sits in directly. The `1080p` folder holds
media too. Whatever separates a season from a misread has to come from the name and from the
series around it.

## Decision

**A series library may opt in, with `bareSeasonFolders: true`, to reading a folder named with a
bare number and a title as a season. Three guards keep the shape from reading folders nobody
meant as seasons.**

1. **A narrow grammar.** One or two ASCII digits, counted as written, padding included; at least
   one separator after them (the word form's separators: space, tab, `-`, `–`, `—`, `_`, `.`,
   or any whitespace); and a non-empty title once it is tidied. `04 - The Final Case`, `4_Title`,
   `00 - Specials` and `12.Title` are seasons. `004 - X`, `2019 - Behind the Scenes` and `1080`
   have too many digits, `1080p` and `4K` have no separator, and a lone `04` or `04-` has no
   title.
2. **The word form wins per series.** If any folder in a series is read in the word form — whether
   files sit directly in it or deeper — no folder in that series is read in the bare form. Their
   files are reported `ReasonBareSeasonBesideExplicit` rather than `ReasonNoSeasonFolder`, so the
   household can see which rule refused them. An extras folder `01 - Making of` beside
   `Season 01` therefore never competes for season 1. The bare form is for series laid out wholly
   in it. When a scan could not read a series in full (the per-folder file cap, a skipped
   subtree, a truncated walk), it cannot rule out a word-form folder among the files it missed, so
   every bare season in that series is withheld for the scan, like a lookalike season:
   `ReasonBareSeasonIncomplete` is reported, nothing is written for it, and what the last
   complete scan indexed is kept.
3. **Off by default, per library.** A root that does not set the flag indexes exactly as it did
   before; `Config.Validate` refuses the flag on a movie root.

Inside a series read in the bare form, every existing rule applies unchanged: two folders claiming
one number are settled by `beatsClaim`, lookalike folder names and script-twin titles withhold the
number, and season 0 never anchors the episode numbering of the season after it.

## Alternatives considered and rejected

- **Accept any leading number unconditionally.** The obvious change, and the one the closed list
  was written to prevent: years, resolutions and disc folders all become seasons, and on an
  existing library the next rescan adds seasons nobody created.
- **Require the folder to contain media files.** It already always does, as the context above
  explains; the condition rules nothing out.
- **Up to four digits, as the word form allows.** Four digits are exactly a year or a vertical
  resolution, the two most common misreads. Two digits cover every season a series realistically
  has.
- **Allow a bare number with no title.** `01` and `02` are just as often discs or parts of a film
  as seasons, and the word form already covers an untitled season.
- **A denylist of extras names** (`Extras`, `Featurettes`, `Behind the Scenes`, …). It depends on
  language, never stops leaking, and guard 2 already handles the mixed layout an extras folder
  usually turns up in.
- **Let the bare and the word form compete for a number through `beatsClaim`.** A titled bare
  folder loses to an untitled `Season 01`, but against a titled `Season 01 - Pilot` the winner
  would come down to byte order — an extras folder could take a real season's number. Refusing
  the bare form for the whole series is simpler and has no such case.

## Consequences

- A household with a number-first layout sets one flag per library instead of renaming every
  season folder.
- Turning the flag on for a library changes what its next scan indexes: folders that were reported
  as unmatched become seasons, and the numbering anchor moves with them. That is the point of
  turning it on, and it happens only when someone does.
- A series that mixes the two forms reads only its word-form folders. To use the bare form for a
  season in it, the household renames the word-form folders too, or names that season with the
  word.
- The opt-in is carried to `internal/naming` on `naming.Override`, next to the numbering
  overrides, rather than as a new `ParseSeries` parameter, so every existing caller keeps its
  meaning without a change.
- The `Season` description in the contract mentions the bare form. It is still the folder name
  that decides the number, and a filename still never overrides it.
