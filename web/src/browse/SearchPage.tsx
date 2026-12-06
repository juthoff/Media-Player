import "./BrowsePage.css";

import { type ReactElement, useMemo } from "react";

import { libraryTitles } from "../library/buildRows";
import { titleCardItem } from "../library/cards";
import { LibraryGate } from "../library/LibraryGate";
import { useLibrary } from "../library/LibraryProvider";
import { searchTitles } from "../library/matchTitle";
import { IsolatedText } from "../ui/IsolatedText";
import { Notice } from "../ui/Notice";
import { GridSkeleton } from "../ui/Skeleton";
import { TitleGrid } from "./TitleGrid";

/** Props for {@link SearchPage}. */
export interface SearchPageProps {
  /** What the viewer typed in the top bar, from `#/search?q=`. */
  query: string;
}

/**
 * The Search page (ADR 0036, #1307): the movies and series whose title
 * matches the top bar's query, case and accents aside, as one grid — titles
 * that start with the query first. Built from the listings the surrounding
 * `LibraryProvider` already loaded, so a keystroke costs no request.
 *
 * A blank query asks for one; no match says so, echoing the query. The query
 * is shown only as isolated text, never parsed as markup or a pattern.
 *
 * Accessibility: a level-1 heading in every state; the result count is a
 * status, so a screen reader hears it change as the viewer types.
 *
 * @param props - The query.
 * @returns The page.
 *
 * @example
 * ```tsx
 * <SearchPage query={route.query} />
 * ```
 */
export function SearchPage({ query }: SearchPageProps): ReactElement {
  const trimmed = query.trim();
  return (
    <div className="browse">
      <header className="browse__header">
        <h1 className="page-title browse__title">Search</h1>
      </header>
      {trimmed === "" ? (
        <Notice tone="info" title="Search the library.">
          <p>Type part of a title in the search box.</p>
        </Notice>
      ) : (
        <LibraryGate skeleton={<GridSkeleton />}>
          <SearchResults query={trimmed} />
        </LibraryGate>
      )}
    </div>
  );
}

/** Props for {@link SearchResults}. */
interface SearchResultsProps {
  /** The query, trimmed and not blank. */
  query: string;
}

/**
 * The results of a non-blank query over the loaded listings: their count as
 * a status and the grid, or a notice that nothing matches.
 *
 * @param props - The query.
 * @returns The results.
 */
function SearchResults({ query }: SearchResultsProps): ReactElement {
  const { state, client } = useLibrary();
  const data = state.status === "ready" ? state.data : null;
  const results = useMemo(
    () => (data === null ? [] : searchTitles(libraryTitles(data), query)),
    [data, query],
  );
  if (results.length === 0) {
    return (
      <Notice tone="info" title="No titles match.">
        <p>
          Nothing in the library is called “<IsolatedText text={query} />
          ”.
        </p>
      </Notice>
    );
  }

  /** Frame URLs from the client, bound so a card can call it on its own. */
  const imageUrl = (id: string): string => client.imageUrl(id);
  return (
    <>
      <p className="browse__summary" role="status">
        {results.length === 1
          ? "1 title matches"
          : `${results.length} titles match`}{" "}
        “<IsolatedText text={query} />
        ”.
      </p>
      <TitleGrid
        label="Results"
        items={results.map((title) => titleCardItem(title, imageUrl))}
      />
    </>
  );
}
