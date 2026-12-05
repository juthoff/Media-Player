import type { LibraryTitle } from "./buildRows";

/**
 * Every combining mark: accents, Hebrew points, Arabic harakat. A fixed
 * pattern; nothing a viewer types is ever compiled into one.
 */
const COMBINING_MARKS = /\p{M}/gu;

/** Any run of whitespace, no-break spaces included. */
const WHITESPACE = /\s+/gu;

/** Orders results the way a person reads them: case, accents and digits aside. */
const COLLATOR = new Intl.Collator(undefined, {
  numeric: true,
  sensitivity: "base",
});

/**
 * Folds a title or a query to the form search compares: decomposed (NFD),
 * without combining marks, lower-cased, with whitespace collapsed to single
 * spaces and trimmed. `Amélie` and `AMELIE` fold alike, as do a pointed and
 * an unpointed Hebrew word.
 *
 * @param text - A title or a query.
 * @returns The folded text; empty for a blank one.
 *
 * @example
 * ```ts
 * foldForSearch("  Amélie   Poulain "); // "amelie poulain"
 * ```
 */
export function foldForSearch(text: string): string {
  return text
    .normalize("NFD")
    .replace(COMBINING_MARKS, "")
    .toLowerCase()
    .replace(WHITESPACE, " ")
    .trim();
}

/**
 * Whether a title matches a search query (#1307): the folded title contains
 * the folded query, so case and accents do not matter either way. The query
 * is compared as text, never as a pattern, so `(` or `.*` mean themselves. A
 * blank query matches nothing.
 *
 * @param title - The title.
 * @param query - What the viewer typed.
 * @returns True when the title matches.
 *
 * @example
 * ```ts
 * matchTitle("Amélie", "AMELIE"); // true
 * matchTitle("Heat", ".*");       // false
 * ```
 */
export function matchTitle(title: string, query: string): boolean {
  const folded = foldForSearch(query);
  return folded !== "" && foldForSearch(title).includes(folded);
}

/**
 * The titles a search query finds, movies and series mixed: those whose title
 * starts with the query first, then those that contain it elsewhere, each
 * group in reading order (numbers as numbers). Pure; the input is not
 * changed.
 *
 * @param titles - Every title of the library.
 * @param query - What the viewer typed.
 * @returns The matching titles, best first; none for a blank query.
 *
 * @example
 * ```ts
 * searchTitles(libraryTitles(data), "heat").map((t) => t.summary.title);
 * // ["Heat", "Heathers", "Cheaters", "The Heat"]
 * ```
 */
export function searchTitles(
  titles: readonly LibraryTitle[],
  query: string,
): LibraryTitle[] {
  const folded = foldForSearch(query);
  if (folded === "") {
    return [];
  }
  const prefix: LibraryTitle[] = [];
  const inner: LibraryTitle[] = [];
  for (const title of titles) {
    const name = foldForSearch(title.summary.title);
    if (name.startsWith(folded)) {
      prefix.push(title);
    } else if (name.includes(folded)) {
      inner.push(title);
    }
  }
  /**
   * Orders two titles by name.
   *
   * @param a - One title.
   * @param b - The other.
   * @returns The collator's comparison.
   */
  const byName = (a: LibraryTitle, b: LibraryTitle): number =>
    COLLATOR.compare(a.summary.title, b.summary.title);
  return [...prefix.sort(byName), ...inner.sort(byName)];
}
