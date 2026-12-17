import type { components } from "@media-player/api-client";

import { parseInstant } from "./parseInstant";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];
/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** One title of the library, tagged with what it is. */
export type LibraryTitle =
  | { type: "movie"; summary: MovieSummary }
  | { type: "series"; summary: SeriesSummary };

/** The three listings every library page is built from. */
export interface LibraryData {
  /** Every movie, ordered by title. */
  movies: readonly MovieSummary[];
  /** Every series, ordered by title. */
  series: readonly SeriesSummary[];
  /** The titles in progress, most recently played first. */
  continueWatching: readonly ContinueWatchingItem[];
}

/** One row of the home page, in the order {@link buildRows} returns them. */
export type HomeRow =
  | {
      kind: "continue";
      id: "continue";
      heading: "Continue watching";
      items: readonly ContinueWatchingItem[];
    }
  | {
      kind: "titles";
      /** `recent`, `genre:<key>`, `movies` or `series`; unique within the page. */
      id: string;
      /** The row's heading; a genre's is server text. */
      heading: string;
      titles: readonly LibraryTitle[];
    };

/** The fewest titles a genre needs for a row of its own. */
export const MIN_GENRE_TITLES = 3;

/** The most genre rows the home page shows: the largest genres win. */
export const MAX_GENRE_ROWS = 8;

/** The most titles the Recently added row holds: the newest win. */
export const RECENT_TITLES = 20;

/**
 * Orders titles, genres and headings the way a person reads them: case,
 * accents and digits aside, so `Episode 2` sorts before `Episode 10`. The one
 * collator every library page sorts with.
 *
 * @example
 * ```ts
 * ["Episode 10", "episode 2"].sort(TITLE_COLLATOR.compare); // ["episode 2", "Episode 10"]
 * ```
 */
export const TITLE_COLLATOR = new Intl.Collator(undefined, {
  numeric: true,
  sensitivity: "base",
});

/**
 * Compares two titles by name in {@link TITLE_COLLATOR} order: the one
 * comparator every row, grid and search result is sorted with.
 *
 * @param a - One title.
 * @param b - The other.
 * @returns Below zero when `a` reads first, above when `b` does, zero for
 *   names the collator holds equal.
 *
 * @example
 * ```ts
 * titles.sort(byTitle).map((t) => t.summary.title); // ["Alien", "Heat", …]
 * ```
 */
export function byTitle(a: LibraryTitle, b: LibraryTitle): number {
  return TITLE_COLLATOR.compare(a.summary.title, b.summary.title);
}

/**
 * Tags movies as library titles.
 *
 * @param type - `"movie"`.
 * @param summaries - Movies as `listMovies` lists them.
 * @returns The tagged titles, in the order given.
 */
export function tagTitles(
  type: "movie",
  summaries: readonly MovieSummary[],
): LibraryTitle[];
/**
 * Tags series as library titles.
 *
 * @param type - `"series"`.
 * @param summaries - Series as `listSeries` lists them.
 * @returns The tagged titles, in the order given.
 */
export function tagTitles(
  type: "series",
  summaries: readonly SeriesSummary[],
): LibraryTitle[];
/**
 * Tags summaries of one kind with their type, so movies and series can share
 * a row, a grid or a search. The one place a {@link LibraryTitle} is built.
 * Pure: a new array of new tags around the same summary objects.
 *
 * @param type - What the summaries are.
 * @param summaries - Movies or series, as their listing gives them.
 * @returns The tagged titles, in the order given.
 *
 * @example
 * ```ts
 * tagTitles("series", data.series).map((t) => t.type); // ["series", …]
 * ```
 */
export function tagTitles(
  type: LibraryTitle["type"],
  summaries: readonly (MovieSummary | SeriesSummary)[],
): LibraryTitle[] {
  // The overloads pair the type with its summaries, so the cast only restates
  // what a caller already had to prove. A movie needs none: every field of
  // MovieSummary is optional or shared, so either summary already fits it.
  return summaries.map((summary) =>
    type === "movie"
      ? { type, summary }
      : { type, summary: summary as SeriesSummary },
  );
}

/**
 * A genre's key: its spelling trimmed and lower-cased, so `Drama`, `drama`
 * and ` Drama ` are one genre. Empty for a blank genre.
 *
 * @param genre - A genre as a title lists it.
 * @returns The key.
 *
 * @example
 * ```ts
 * genreKey(" Film Noir "); // "film noir"
 * ```
 */
export function genreKey(genre: string): string {
  return genre.trim().toLowerCase();
}

/** A genre and the titles carrying it, as {@link groupByGenre} gathers them. */
export interface GenreBucket {
  /** The first spelling met, trimmed. */
  heading: string;
  /** Its titles, each once, keyed by `type/id`. */
  titles: Map<string, LibraryTitle>;
}

/**
 * Every title of the library, movies first, tagged with its type.
 *
 * @param data - The listings.
 * @returns The titles.
 */
export function libraryTitles(data: LibraryData): LibraryTitle[] {
  return [
    ...tagTitles("movie", data.movies),
    ...tagTitles("series", data.series),
  ];
}

/**
 * Groups titles by genre. Spellings that differ only in case or surrounding
 * space are one genre, a blank genre is none, and a title listed twice under
 * a genre counts once. The home page's genre rows and a browse page's genre
 * picker both read their genres from it. Pure.
 *
 * @param titles - Every title, in the order their spelling should win.
 * @returns The genres by key ({@link genreKey}), in the order first met.
 *
 * @example
 * ```ts
 * [...groupByGenre(titles)].map(([key, genre]) => [key, genre.heading]);
 * // [["drama", "Drama"], ["film noir", "Film Noir"]]
 * ```
 */
export function groupByGenre(
  titles: readonly LibraryTitle[],
): Map<string, GenreBucket> {
  const genres = new Map<string, GenreBucket>();
  for (const title of titles) {
    for (const raw of title.summary.genres ?? []) {
      const heading = raw.trim();
      if (heading === "") {
        continue;
      }
      const key = genreKey(heading);
      let bucket = genres.get(key);
      if (bucket === undefined) {
        bucket = { heading, titles: new Map() };
        genres.set(key, bucket);
      }
      bucket.titles.set(`${title.type}/${title.summary.id}`, title);
    }
  }
  return genres;
}

/**
 * The newest titles of the library, movies and series mixed: by `addedAt` (a
 * movie's first indexing, or a series' newest episode's), newest first, ties
 * by title ({@link byTitle}), at most {@link RECENT_TITLES}. A title whose
 * `addedAt` cannot be read sorts after every title whose can.
 *
 * @param titles - Every title of the library.
 * @returns The newest, in row order; a new array.
 */
function recentTitles(titles: readonly LibraryTitle[]): LibraryTitle[] {
  return [...titles]
    .sort((a, b) => {
      const newer =
        parseInstant(b.summary.addedAt) - parseInstant(a.summary.addedAt);
      // Two unreadable times subtract to NaN, which is a tie like zero.
      return newer > 0 || newer < 0 ? newer : byTitle(a, b);
    })
    .slice(0, RECENT_TITLES);
}

/**
 * The series an item to carry on with stands for (#54): an episode's
 * `seriesId`, and none for a movie or an episode that names no series.
 *
 * The contract makes the id optional, never null. Null is read as absent all
 * the same, since the fields beside it (`seriesTitle`, `seasonNumber`) are
 * null for a movie and a server may come to send this one alike; that is
 * the one place the type is widened for it.
 *
 * @param item - The item, as `listContinueWatching` lists it.
 * @returns The series' id, or undefined.
 *
 * @example
 * ```ts
 * seriesIdOf(episodeOfMorse); // "s-1"
 * seriesIdOf(aMovie); // undefined
 * ```
 */
export function seriesIdOf(item: ContinueWatchingItem): string | undefined {
  const seriesId: string | null | undefined = item.seriesId;
  return item.itemType === "episode" && seriesId !== null
    ? seriesId
    : undefined;
}

/**
 * The titles to carry on with, a series once (#54, ADR 0041): of a series'
 * episodes the first listed is kept, which is the most recent, since the
 * listing is newest first. Movies pass through, and so does an episode that
 * names no series, which nothing can be grouped by.
 *
 * The listing itself stays whole for its other readers (the detail page's
 * primary button, the billboard), which want every episode in progress.
 *
 * @param items - The listing, most recent first.
 * @returns The row's items, in the listing's order; a new array.
 */
function onePerSeries(
  items: readonly ContinueWatchingItem[],
): ContinueWatchingItem[] {
  const seen = new Set<string>();
  return items.filter((item) => {
    const seriesId = seriesIdOf(item);
    if (seriesId === undefined) {
      return true;
    }
    if (seen.has(seriesId)) {
      return false;
    }
    seen.add(seriesId);
    return true;
  });
}

/**
 * Builds the home page's rows from the three listings (ADR 0036, #1305):
 * Continue watching, a series once at its most recent episode (#54), then
 * Recently added — the newest {@link RECENT_TITLES}
 * titles by `addedAt`, movies and series mixed (#1313) — then one row per
 * genre carried by at least {@link MIN_GENRE_TITLES} titles — movies and
 * series mixed, the largest genres first and at most {@link MAX_GENRE_ROWS} —
 * then Movies, then Series. A row with nothing in it is left out, so an empty
 * library has none.
 *
 * Pure: the same listings give the same rows, and the inputs are not changed.
 *
 * @param data - The listings.
 * @returns The rows, in page order.
 *
 * @example
 * ```ts
 * buildRows({ movies, series, continueWatching: [] }).map((row) => row.heading);
 * // ["Recently added", "Drama", "Film noir", "Movies", "Series"]
 * ```
 */
export function buildRows(data: LibraryData): HomeRow[] {
  const rows: HomeRow[] = [];
  if (data.continueWatching.length > 0) {
    rows.push({
      kind: "continue",
      id: "continue",
      heading: "Continue watching",
      items: onePerSeries(data.continueWatching),
    });
  }
  const titles = libraryTitles(data);
  if (titles.length > 0) {
    rows.push({
      kind: "titles",
      id: "recent",
      heading: "Recently added",
      titles: recentTitles(titles),
    });
  }
  const genres = [...groupByGenre(titles)]
    .filter(([, bucket]) => bucket.titles.size >= MIN_GENRE_TITLES)
    .sort(
      ([, a], [, b]) =>
        b.titles.size - a.titles.size ||
        TITLE_COLLATOR.compare(a.heading, b.heading),
    )
    .slice(0, MAX_GENRE_ROWS);
  for (const [key, bucket] of genres) {
    rows.push({
      kind: "titles",
      id: `genre:${key}`,
      heading: bucket.heading,
      titles: [...bucket.titles.values()].sort(byTitle),
    });
  }
  if (data.movies.length > 0) {
    rows.push({
      kind: "titles",
      id: "movies",
      heading: "Movies",
      titles: tagTitles("movie", data.movies),
    });
  }
  if (data.series.length > 0) {
    rows.push({
      kind: "titles",
      id: "series",
      heading: "Series",
      titles: tagTitles("series", data.series),
    });
  }
  return rows;
}
