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
      /** `genre:<key>`, `movies` or `series`; unique within the page. */
      id: string;
      /** The row's heading; a genre's is server text. */
      heading: string;
      titles: readonly LibraryTitle[];
    };

/** The fewest titles a genre needs for a row of its own. */
export const MIN_GENRE_TITLES = 3;

/** The most genre rows the home page shows: the largest genres win. */
export const MAX_GENRE_ROWS = 8;

/** Orders titles and headings the way a person reads them: case, accents and digits aside. */
const COLLATOR = new Intl.Collator(undefined, {
  numeric: true,
  sensitivity: "base",
});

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
    ...data.movies.map((summary): LibraryTitle => ({ type: "movie", summary })),
    ...data.series.map((summary): LibraryTitle => ({
      type: "series",
      summary,
    })),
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
 * Builds the home page's rows from the three listings (ADR 0036, #1305):
 * Continue watching, then one row per genre carried by at least
 * {@link MIN_GENRE_TITLES} titles — movies and series mixed, the largest
 * genres first and at most {@link MAX_GENRE_ROWS} — then Movies, then Series.
 * A row with nothing in it is left out, so an empty library has none.
 *
 * Pure: the same listings give the same rows, and the inputs are not changed.
 *
 * @param data - The listings.
 * @returns The rows, in page order.
 *
 * @example
 * ```ts
 * buildRows({ movies, series, continueWatching: [] }).map((row) => row.heading);
 * // ["Drama", "Film noir", "Movies", "Series"]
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
  const genres = [...groupByGenre(libraryTitles(data))]
    .filter(([, bucket]) => bucket.titles.size >= MIN_GENRE_TITLES)
    .sort(
      ([, a], [, b]) =>
        b.titles.size - a.titles.size || COLLATOR.compare(a.heading, b.heading),
    )
    .slice(0, MAX_GENRE_ROWS);
  for (const [key, bucket] of genres) {
    rows.push({
      kind: "titles",
      id: `genre:${key}`,
      heading: bucket.heading,
      titles: [...bucket.titles.values()].sort((a, b) =>
        COLLATOR.compare(a.summary.title, b.summary.title),
      ),
    });
  }
  if (data.movies.length > 0) {
    rows.push({
      kind: "titles",
      id: "movies",
      heading: "Movies",
      titles: data.movies.map((summary) => ({ type: "movie", summary })),
    });
  }
  if (data.series.length > 0) {
    rows.push({
      kind: "titles",
      id: "series",
      heading: "Series",
      titles: data.series.map((summary) => ({ type: "series", summary })),
    });
  }
  return rows;
}
