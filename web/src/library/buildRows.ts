import type { components } from "@media-player/api-client";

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

/** A genre while its titles are gathered. */
interface GenreBucket {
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
 * space are one genre, and a title listed twice under it counts once.
 *
 * @param titles - Every title, in the order their spelling should win.
 * @returns The genres by key, in the order first met.
 */
function groupByGenre(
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
 * When a title was added, in milliseconds since the epoch: its `addedAt`, a
 * movie's first indexing or a series' newest episode's. `-Infinity` for one
 * that cannot be read, so it sorts after every title that can.
 *
 * @param title - A library title.
 * @returns The time.
 */
function addedTime(title: LibraryTitle): number {
  const time = Date.parse(title.summary.addedAt);
  return Number.isNaN(time) ? -Infinity : time;
}

/**
 * The newest titles of the library, movies and series mixed: by `addedAt`,
 * newest first, ties by title in {@link TITLE_COLLATOR} order, at most
 * {@link RECENT_TITLES}.
 *
 * @param titles - Every title of the library.
 * @returns The newest, in row order; a new array.
 */
function recentTitles(titles: readonly LibraryTitle[]): LibraryTitle[] {
  return [...titles]
    .sort((a, b) => {
      const newer = addedTime(b) - addedTime(a);
      // Two unreadable times subtract to NaN, which is a tie like zero.
      return newer > 0 || newer < 0
        ? newer
        : TITLE_COLLATOR.compare(a.summary.title, b.summary.title);
    })
    .slice(0, RECENT_TITLES);
}

/**
 * Builds the home page's rows from the three listings (ADR 0036, #1305):
 * Continue watching, then Recently added — the newest {@link RECENT_TITLES}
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
      items: [...data.continueWatching],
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
      titles: [...bucket.titles.values()].sort((a, b) =>
        TITLE_COLLATOR.compare(a.summary.title, b.summary.title),
      ),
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
