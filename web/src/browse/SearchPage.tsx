import "./BrowsePage.css";

import { type ReactElement, useMemo } from "react";

import { type LibraryTitle, libraryTitles } from "../library/buildRows";
import { boundImageUrl, titleCardItem } from "../library/cards";
import { LibraryGate } from "../library/LibraryGate";
import { useLibrary } from "../library/LibraryProvider";
import { searchTitles } from "../library/matchTitle";
import { countLabel } from "../ui/format";
import { IsolatedText } from "../ui/IsolatedText";
import { Notice } from "../ui/Notice";
import { GridSkeleton } from "../ui/Skeleton";
import { useAfterFirstFrame } from "../ui/useAfterFirstFrame";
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
 * Accessibility: a level-1 heading in every state. The result count is one
 * persistent `status` (#1322), drawn right below the heading in every state
 * and never remounted, so a screen reader hears it change as the viewer
 * types: `N titles match “q”.` — also the visible summary above the grid —
 * or `No titles match “q”.`, visually hidden beside the no-match notice, and
 * nothing for a blank query or while the library loads or has failed, which
 * the library gate's own status and notices speak for. Like the gate's, it is
 * drawn empty until the frame after its first paint, since a region inserted
 * with its text may not be announced.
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
  const { state } = useLibrary();
  const data = state.status === "ready" ? state.data : null;
  // Null when there is nothing to count: a blank query, or no listings yet.
  const results = useMemo(
    () =>
      data === null || trimmed === ""
        ? null
        : searchTitles(libraryTitles(data), trimmed),
    [data, trimmed],
  );
  const announcing = useAfterFirstFrame();
  const matching = results !== null && results.length > 0;
  return (
    <div className="browse">
      <header className="browse__header">
        <h1 className="page-title browse__title">Search</h1>
      </header>
      <p
        className={matching ? "browse__summary" : "visually-hidden"}
        role="status"
      >
        {announcing && results !== null ? (
          <CountText count={results.length} query={trimmed} />
        ) : null}
      </p>
      {trimmed === "" ? (
        <Notice tone="info" title="Search the library.">
          <p>Type part of a title in the search box.</p>
        </Notice>
      ) : (
        <LibraryGate skeleton={<GridSkeleton />}>
          <SearchResults query={trimmed} results={results ?? []} />
        </LibraryGate>
      )}
    </div>
  );
}

/** Props for {@link CountText}. */
interface CountTextProps {
  /** How many titles match. */
  count: number;
  /** The query, trimmed and not blank. */
  query: string;
}

/**
 * What the count status says: `1 title matches “q”.`, `N titles match “q”.`
 * or `No titles match “q”.`, the query as isolated text.
 *
 * @param props - The count and the query.
 * @returns The sentence.
 */
function CountText({ count, query }: CountTextProps): ReactElement {
  return (
    <>
      {count === 0
        ? "No titles match"
        : countLabel(count, "title matches", "titles match")}{" "}
      “<IsolatedText text={query} />
      ”.
    </>
  );
}

/** Props for {@link SearchResults}. */
interface SearchResultsProps {
  /** The query, trimmed and not blank. */
  query: string;
  /** The titles matching it, in the order they are shown. */
  results: LibraryTitle[];
}

/**
 * The results of a non-blank query over the loaded listings: the grid, or a
 * notice that nothing matches. Their count is the page's status.
 *
 * @param props - The query and its matches.
 * @returns The results.
 */
function SearchResults({ query, results }: SearchResultsProps): ReactElement {
  const { client } = useLibrary();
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

  const imageUrl = boundImageUrl(client);
  // Landscape cards whatever the results hold (ADR 0046): the list changes
  // with every key, and a grid that turned portrait whenever it happened to
  // hold series alone would reflow as the household types.
  return (
    <TitleGrid
      label="Results"
      items={results.map((title) => titleCardItem(title, imageUrl))}
    />
  );
}
