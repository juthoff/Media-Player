import "./BrowsePage.css";

import { type ReactElement, useId, useMemo, useState } from "react";

import { filterByGenre, genreOptions, titlesOfKind } from "../library/browse";
import { boundImageUrl, titleCardItem } from "../library/cards";
import type { CardShape } from "../ui/TitleCard";
import { LibraryGate } from "../library/LibraryGate";
import { useLibrary } from "../library/LibraryProvider";
import { Notice } from "../ui/Notice";
import { GridSkeleton } from "../ui/Skeleton";
import { TitleGrid } from "./TitleGrid";

/** Props for {@link BrowsePage}. */
export interface BrowsePageProps {
  /** Which page: every movie, or every series. */
  kind: "movies" | "series";
  /** A genre's key to open on; an unknown one opens on all genres. */
  initialGenre?: string | undefined;
}

/** The page's heading and list name, and its empty state, per kind. */
const PAGE_TEXT = {
  movies: { heading: "Movies", empty: "No movies yet." },
  series: { heading: "Series", empty: "No series yet." },
} as const;

/**
 * The Movies or Series page (ADR 0036, #1307): every title of one kind as a
 * grid of cards in reading order, under a header whose genre picker narrows
 * it. Built from the listings the surrounding `LibraryProvider` already
 * loaded; loading and failure are drawn by `LibraryGate`, and a library with
 * none of this kind says how to add some.
 *
 * Accessibility: a level-1 heading in every state; the picker is a native
 * select labelled Genre; the grid is a list named by the page.
 *
 * @param props - The kind, and the genre to open on.
 * @returns The page.
 *
 * @example
 * ```tsx
 * <BrowsePage key="movies" kind="movies" />
 * ```
 */
export function BrowsePage({
  kind,
  initialGenre,
}: BrowsePageProps): ReactElement {
  const { state, client } = useLibrary();
  const selectId = useId();
  const text = PAGE_TEXT[kind];
  const data = state.status === "ready" ? state.data : null;
  const titles = useMemo(
    () => (data === null ? [] : titlesOfKind(data, kind)),
    [data, kind],
  );
  const genres = useMemo(() => genreOptions(titles), [titles]);
  const [chosen, setChosen] = useState(initialGenre ?? "");
  // A key the library does not have (any more) means all genres.
  const genre = genres.some((option) => option.key === chosen) ? chosen : "";
  const shown = useMemo(
    () => filterByGenre(titles, genre === "" ? null : genre),
    [titles, genre],
  );
  const imageUrl = boundImageUrl(client);
  // The Series page holds series alone, so its cards are portrait (ADR 0046)
  // and its skeleton is too. By the page's kind, so the two cannot disagree.
  const shape: CardShape = kind === "series" ? "portrait" : "landscape";

  return (
    <div className="browse">
      <header className="browse__header">
        <h1 className="page-title browse__title">{text.heading}</h1>
        {genres.length > 0 && (
          <>
            {/* Beside the select, not around it, so the options are not part of its name. */}
            <label className="visually-hidden" htmlFor={selectId}>
              Genre
            </label>
            <select
              id={selectId}
              className="browse__genre"
              value={genre}
              onChange={(event) => setChosen(event.target.value)}
            >
              <option value="">All genres</option>
              {genres.map((option) => (
                <option key={option.key} value={option.key}>
                  {option.label}
                </option>
              ))}
            </select>
          </>
        )}
      </header>
      <LibraryGate skeleton={<GridSkeleton shape={shape} />}>
        {titles.length === 0 ? (
          <Notice tone="info" title={text.empty}>
            <p>Add videos to a library folder and run a scan.</p>
          </Notice>
        ) : (
          <TitleGrid
            label={text.heading}
            items={shown.map((title) => titleCardItem(title, imageUrl, shape))}
          />
        )}
      </LibraryGate>
    </div>
  );
}
