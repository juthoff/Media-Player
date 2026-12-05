import { genreKey, type LibraryData, type LibraryTitle } from "./buildRows";

/** Orders titles and genres the way a person reads them: case, accents and digits aside. */
const COLLATOR = new Intl.Collator(undefined, {
  numeric: true,
  sensitivity: "base",
});

/** One choice of a browse page's genre picker. */
export interface GenreOption {
  /** The genre's key: its trimmed, lower-cased spelling. */
  key: string;
  /** The genre as first spelled, trimmed; server text. */
  label: string;
}

/**
 * The titles a browse page lists (#1307): every movie, or every series,
 * tagged with its type and ordered by title, numbers as numbers. Pure.
 *
 * @param data - The listings.
 * @param kind - Which page: movies or series.
 * @returns The titles, in reading order.
 *
 * @example
 * ```ts
 * titlesOfKind(data, "series").map((t) => t.summary.title);
 * ```
 */
export function titlesOfKind(
  data: LibraryData,
  kind: "movies" | "series",
): LibraryTitle[] {
  const titles: LibraryTitle[] =
    kind === "movies"
      ? data.movies.map((summary) => ({ type: "movie", summary }))
      : data.series.map((summary) => ({ type: "series", summary }));
  return titles.sort((a, b) =>
    COLLATOR.compare(a.summary.title, b.summary.title),
  );
}

/**
 * The genres a browse page's picker offers: every genre any of the titles
 * carries, once each however it is spelled (the first spelling met wins),
 * blank ones left out, in reading order. Pure.
 *
 * @param titles - The page's titles, in the order their spelling should win.
 * @returns The options.
 *
 * @example
 * ```ts
 * genreOptions(titles); // [{ key: "drama", label: "Drama" }, …]
 * ```
 */
export function genreOptions(titles: readonly LibraryTitle[]): GenreOption[] {
  const options = new Map<string, GenreOption>();
  for (const title of titles) {
    for (const raw of title.summary.genres ?? []) {
      const label = raw.trim();
      const key = genreKey(raw);
      if (key !== "" && !options.has(key)) {
        options.set(key, { key, label });
      }
    }
  }
  return [...options.values()].sort((a, b) =>
    COLLATOR.compare(a.label, b.label),
  );
}

/**
 * The titles carrying a genre, in the order given; every title for none.
 * Pure: a new array either way.
 *
 * @param titles - The titles.
 * @param key - A genre's key from {@link genreOptions}, or null for all.
 * @returns The titles kept.
 *
 * @example
 * ```ts
 * filterByGenre(titles, "film noir");
 * ```
 */
export function filterByGenre(
  titles: readonly LibraryTitle[],
  key: string | null,
): LibraryTitle[] {
  if (key === null) {
    return [...titles];
  }
  return titles.filter((title) =>
    (title.summary.genres ?? []).some((genre) => genreKey(genre) === key),
  );
}
