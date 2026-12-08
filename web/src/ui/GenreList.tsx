import type { ReactElement } from "react";

import { IsolatedText } from "./IsolatedText";

/** How many genres a title's card and the home billboard list, at most. */
export const MAX_GENRES = 3;

/** Props for {@link GenreList}. */
export interface GenreListProps {
  /** The title's genres in the server's order; untrusted, each rendered through {@link IsolatedText}. */
  genres: readonly string[] | undefined;
  /** The list's class, styled by the caller's own stylesheet, such as `billboard__genres`. */
  className: string;
  /**
   * How many genres are listed at most, counted from the first; without it,
   * all of them. A negative value counts from the end, as `slice` does;
   * callers pass {@link MAX_GENRES} or nothing.
   */
  max?: number | undefined;
}

/**
 * A title's genres as a plain list, shared by the card, the home billboard
 * and the title's detail. Each genre is server text, so each goes through
 * {@link IsolatedText}. The list has no stylesheet of its own: `className`
 * names the caller's, which lays the items out and draws what separates them.
 *
 * A title without genres, or a `max` of 0, renders nothing at all, so no
 * empty `<ul>` is left for a caller's CSS to space.
 *
 * @param props - The genres, the list's class and the cap.
 * @returns The list, or null when there is no genre to show.
 *
 * @example
 * ```tsx
 * <GenreList genres={movie.genres} max={MAX_GENRES} className="title-card__genres" />
 * ```
 */
export function GenreList({
  genres,
  className,
  max,
}: GenreListProps): ReactElement | null {
  // slice reads an undefined end as the list's length: no `max`, no cap.
  const shown = (genres ?? []).slice(0, max);
  if (shown.length === 0) {
    return null;
  }
  return (
    <ul className={className}>
      {shown.map((genre, index) => (
        // Genres are unique within a title (ADR 0023), but the index
        // keeps the key unique even for an off-contract list.
        <li key={`${index}:${genre}`}>
          <IsolatedText text={genre} />
        </li>
      ))}
    </ul>
  );
}
