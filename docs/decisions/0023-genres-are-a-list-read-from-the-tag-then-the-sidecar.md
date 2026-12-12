# 0023. Genres are a list, read from the file's tag and then its sidecar

## Status

Accepted 2026-11-01, for [#600](https://github.com/juthoff/Media-Player-archive/issues/600), part of
[#597](https://github.com/juthoff/Media-Player-archive/issues/597). Extends
[0021](0021-embedded-tags-take-precedence.md), which stands: genres are one more field taken from
the file's embedded tag first and its sidecar second, on 0021's terms. Supersedes
[0016](0016-metadata-comes-from-sidecars-not-the-network.md) in part: 0016 made the plot the only
field read from a sidecar, and a movie's or an episode's `.nfo` now supplies its `<genre>` elements
too. Everything else in 0016 stands, including its bounds and its handling of an unreadable
sidecar.
Superseded in part by [0024](0024-fall-back-to-tvshow-nfo-genres-when-no-episode-carries-any.md):
a series whose live episodes carry no genre now falls back to its `tvshow.nfo`'s `<genre>`
elements, which are stored for it, while the rollup below still wins whenever it names anything.

## Context

Since [#598](https://github.com/juthoff/Media-Player-archive/issues/598) the probe has stored a file's
`©gen` atom on `media_file.tag_genre`, and nothing indexed it. The household wants to browse and
filter by genre, and the share already holds genres in two places. Taggers write `©gen` into the
file. Kodi and Jellyfin scrapers write one `<genre>` element per genre into the `.nfo` beside it.

Neither source holds one genre. A `©gen` is routinely `Drama; Thriller` or `Action/Adventure`, and
a scraper may write `<genre>Krimi, Drama</genre>` in one element or one element per genre. The same
genre also turns up in different case across files and across the two sources (`Drama`, `DRAMA`),
including outside ASCII (`Komödie`, `KOMÖDIE`).

A series is a folder. It has no file to carry a tag, and its `tvshow.nfo` names genres that were
scraped for the show as a whole. Those may disagree with what its episodes say about themselves.

## Decision

**A title's genres are an ordered list, taken from the first source that names any: the file's
embedded `©gen`, then the `<genre>` elements of its own `.nfo`, then none. A series' genres are
never stored; they are rolled up from its episodes' whenever it is read.**

- **Splitting.** Each `©gen` value, and each `<genre>` element, is split on `;`, `/` and `,`. Each
  piece is trimmed, and a piece that is blank or renders as nothing is dropped. Each piece is one
  line of at most 256 characters, as every tag line is.
- **Deduplication.** A genre named twice, within one value or across several, is kept once with its
  first spelling. Genres are compared case-insensitively by Unicode lower-casing
  (`library.GenreKey`), not ASCII alone.
- **Cap.** At most 16 genres per title, in the order the source wrote them. The rest are dropped.
  The sidecar reader stops at 32 elements before splitting, so a planted file of tiny elements
  stays bounded.
- **Precedence.** Precedence is decided per title and per field. A `©gen` that splits into at least
  one genre is the whole answer, and the sidecar's genres are not merged in. A `©gen` that splits
  into nothing counts as absent. Genres are weighed independently of the description: a file whose
  synopsis tag outranks its `.nfo`'s plot still takes its genres from that `.nfo` when it has no
  genre tag. Nothing is derived from the path.
- **Which sidecars.** Only a movie's or an episode's own `.nfo` is consulted, and only the `<genre>`
  children of its root element (depth 2). `tvshow.nfo` and `season.nfo` genres are not read.
- **Storage.** Two join tables, `movie_genre` and `episode_genre`
  ([`0011_title_genres.sql`](../../server/migrations/0011_title_genres.sql)), hold one row per
  genre keyed by title and position. Both reference their title with `ON DELETE CASCADE`. A title's
  rows are replaced whole, in the transaction that writes the title's row, and only when its genres
  differ.
- **Series rollup.** A series' genres are the union of the genres of its live episodes, meaning
  those whose file is not tombstoned. They are ordered by how many episodes carry each, most first,
  and then alphabetically by the language-neutral Unicode collation of their case-folded
  `GenreKey`, so `Ärzte` sorts beside `Abenteuer` rather than after `Zombie`. When two episodes
  spell a genre differently, the earliest episode's spelling, in season and episode order, is kept.
  A genre counts once per episode. The rollup keeps the first 16 in that order, the same cap a
  title has, so a series of many differently tagged episodes cannot outgrow the contract's
  `maxItems`. It is computed in Go (`library.RollupGenres`) on every series read.
- **API.** `MovieSummary`, `SeriesSummary` and `EpisodeSummary` carry an optional `genres` array,
  and the detail schemas inherit it. It is omitted when a title has none and is never sent empty.
  Unlike the description, it is carried on list items, because a list is what genres filter.

## Alternatives considered and rejected

- **A single `genre` string column per title.** This is the shape `©gen` arrives in. Every reader
  would have to split it again by the same rule. Nothing could be queried by genre. And the
  sidecar's one-element-per-genre shape would have to be joined only to be split later.
- **A comma-separated column.** This has the same problems, plus an escaping question for a genre
  that contains the separator. A join table is the normal shape for a list in SQLite, and it is the
  first one in this schema.
- **Roll a series up to its single most common genre.** This would read better on a poster, but it
  throws away information a filter needs. A series with one comedy episode among thirty dramas would
  not be found by a comedy filter at all. The full union, ordered by frequency, keeps the most
  common genre first for a client that shows only one.
- **Take a series' genres from its `tvshow.nfo`.** That is the obvious source for a folder, and Kodi
  does it. Rejected for two reasons. It is a second source of truth that can disagree with the
  episodes, and 0021 settled that what files say about themselves wins. It would also leave a show
  keyed by `tvsh` ([0022](0022-route-titles-by-their-embedded-media-kind.md)), which has no folder
  and so no `tvshow.nfo`, with no genres while a folder series has them.
- **Compute the rollup in SQL with `GROUP BY`.** This would be one query with no Go loop. Rejected
  because SQLite's `NOCASE` folds ASCII only, so `Komödie` and `KOMÖDIE` would stay two genres. Keeping
  the earliest episode's spelling would also need a correlated subquery that restates the fold. The
  rule lives in one Go function, which the scanner's deduplication shares.

## Consequences

- A household that tags genres, or whose scraper left `<genre>` elements, gets genres on its next
  scan. This needs no re-probe, because `tag_genre` is already on every `media_file` row. Until
  then every title reads as having none.
- Editing a genre works like editing a description: change the tag or the sidecar and rescan.
  Retagging `©gen` hides the sidecar's genres. Clearing the tag brings them back.
- A series' genres change whenever an episode's do, or when an episode is tombstoned or returns,
  without the series row being written. The series' `updatedAt` does not move for it.
- Every series read costs one extra query over its episodes' genre rows, and a listing costs one
  for all of its series. Every movie and episode listing costs one extra query for its genres.
- Genres have no fixed vocabulary. A genre is whatever text the share holds, untrusted like every
  other string, and two libraries may name the same genre in two languages.
- 16 is now the contract's `maxItems` for `genres`. Raising it is a contract change as well as a
  constant change.
