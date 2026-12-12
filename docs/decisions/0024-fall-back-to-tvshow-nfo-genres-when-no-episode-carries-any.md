# 0024. Fall back to a series' tvshow.nfo genres when no episode carries any

## Status

Accepted 2026-11-03, for [#619](https://github.com/juthoff/Media-Player-archive/issues/619). Supersedes
[0023](0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md) in part, on three points: a
series now has genres stored for it, so 0023's "a series' genres are never stored" no longer holds;
a `tvshow.nfo`'s `<genre>` elements are now read, so its "`tvshow.nfo` and `season.nfo` genres are
not read" holds for `season.nfo` alone; and its rejected alternative "take a series' genres from its
`tvshow.nfo`" is taken up here as a fallback. Everything else in 0023 stands: how a list is split,
deduplicated and capped, the precedence for a movie and an episode, and the series rollup itself,
which still wins whenever it names anything.

## Context

Under 0023 a series' genres are the rollup of its live episodes' genres and nothing else. That
leaves a common Kodi library with none at all: one whose episode files carry no `©gen` and have no
`.nfo` of their own, but whose series folder holds a `tvshow.nfo` a scraper filled with `<genre>`
elements. The household browses that library by genre and finds those series missing from every
filter, while the information is sitting on the share in the file Kodi itself reads it from.

0023 rejected `tvshow.nfo` for two reasons. It is a second source that can disagree with the
episodes, and 0021 settled that what files say about themselves wins. And a show keyed by `tvsh`
([0022](0022-route-titles-by-their-embedded-media-kind.md)) has no folder and so no `tvshow.nfo`.
Both still hold where the episodes say something. Neither says anything about a series whose
episodes say nothing, which is the case that left genres empty.

## Decision

**A series' genres are its live episodes' rollup whenever that names any genre, and otherwise the
`<genre>` elements of its folder's `tvshow.nfo`. The two are never merged. The `tvshow.nfo` list is
stored as it was read, and the choice between the two is made each time the series is read.**

- **Reading.** A `tvshow.nfo`'s `<genre>` elements are read with its plot, on the terms 0023 sets
  for a movie's or an episode's `.nfo`: split by `naming.SplitGenres`, deduplicated without regard
  to case, kept in the order written and cut at 16. A `season.nfo`'s are still dropped, since a
  season has no genres.
- **Storage.** One join table, `series_genre`
  ([`0015_series_genres.sql`](../../server/migrations/0015_series_genres.sql)), in the shape of
  0011's two, with `ON DELETE CASCADE` onto `series`. It holds the folder's list, exposed as
  `library.Series.FolderGenres`, and is replaced whole in the transaction that writes the series
  row, and only when that list differs.
- **Precedence.** `internal/storage` chooses at read time (`effectiveSeriesGenres`): the rollup when
  it is non-empty, the folder's list otherwise. The rollup is computed over live episodes only, so a
  series whose one genre-tagged episode has been tombstoned falls back to its folder until the file
  returns.
- **An unreadable `tvshow.nfo`.** The stored folder genres are carried forward, as the description
  is (0016). A `tvshow.nfo` that was read and names no genre, or that has gone, clears them.
- **Change detection.** The scanner compares the folder's list along with the series' title, year,
  image and description, so a rescan of an untouched library writes nothing, and a `tvshow.nfo`
  whose genres changed rewrites the series row once.
- **API.** Nothing in the shape changes. `SeriesSummary.genres` carries whichever list won, and its
  description in the contract says which.

## Alternatives considered and rejected

- **`tvshow.nfo` first, the episodes as the fallback.** This is what Kodi shows. Rejected because it
  inverts 0021: the episodes are what the files say about themselves, and a scraper's guess for the
  whole show would hide a household's own tagging. It would also make a folder series and a
  `tvsh`-keyed one with identically tagged episodes show different genres.
- **Merge the two lists.** The union would never hide anything. Rejected because the two answer
  different questions — what the episodes are, and what a scraper said the show is — and a merged
  list cannot say which a genre came from. Where they disagree the union shows both, so a filter
  would find a series under a genre none of its episodes carries. It would also make the
  rollup's ordering rule, by how many episodes carry a genre, meaningless for half the list.
- **Store the effective list on the series.** One read with no rollup. Rejected because the rollup
  moves whenever an episode is tagged, retagged, tombstoned or comes back. Storing the result of
  weighing it against the folder would rewrite the series row, and move its `updatedAt`, on every
  such scan, which is the churn 0023 avoided by not storing a series' genres at all.
- **A column on `series` instead of a join table.** One column, no table. Rejected for 0023's
  reasons against a delimited column: it would have to be split again by every reader and would
  raise an escaping question for a genre containing the separator. `movie_genre` and
  `episode_genre` already set the shape, and a third table in it shares their writer
  (`replaceGenres`) and their reader (`loadGenres`).

## Consequences

- The first scan after upgrading writes every folder series whose `tvshow.nfo` names genres, so that
  series' `updatedAt` moves once, including for a series whose episodes' genres win anyway. After
  that a series is written only when its folder's list changes.
- Editing a `tvshow.nfo`'s genres moves the series' `updatedAt` even when the rollup wins and what a
  client sees does not change. The stored list changed, and the row is what is stamped.
- One genre-tagged episode hides a complete `tvshow.nfo` list. A household that wants the folder's
  genres for such a series has to clear the episode's tag or `.nfo`, or tag the rest.
- A series keyed by its show tag has no folder, so it has no fallback and shows genres only when its
  episodes carry them.
- A `season.nfo`'s `<genre>` elements are still ignored.
- A series read costs one more query, for its folder genres, and a series listing one more for all
  of its series.
