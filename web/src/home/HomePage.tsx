import "./HomePage.css";

import { type ReactElement, useMemo } from "react";

import { buildRows, libraryTitles } from "../library/buildRows";
import { continueCardItem, titleCardItem } from "../library/cards";
import { LibraryGate } from "../library/LibraryGate";
import { useLibrary } from "../library/LibraryProvider";
import { pickBillboard } from "../library/pickBillboard";
import { Notice } from "../ui/Notice";
import { BillboardSkeleton, RowSkeleton } from "../ui/Skeleton";
import { TitleRow } from "../ui/TitleRow";
import { Billboard } from "./Billboard";

/**
 * The library's front page (ADR 0036, #1305): a {@link Billboard} featuring
 * one title, then rows of cards — Continue watching, the library's common
 * genres, every movie and every series — built by `buildRows` from the
 * listings the surrounding `LibraryProvider` loaded.
 *
 * While the listings load it shows a status; an empty library says how to
 * fill it; a failure offers Try again, except for a browser the server no
 * longer knows, which only a new pairing can fix.
 *
 * Accessibility: one visually hidden level-1 heading, since the billboard's
 * title is what a sighted viewer reads first; the billboard and each row are
 * regions named by their level-2 headings.
 *
 * @returns The page.
 *
 * @example
 * ```tsx
 * <LibraryProvider client={client}>
 *   <HomePage />
 * </LibraryProvider>
 * ```
 */
export function HomePage(): ReactElement {
  return (
    <>
      <h1 className="visually-hidden">Home</h1>
      <LibraryGate
        skeleton={
          <>
            <BillboardSkeleton />
            <div className="home__rows">
              <RowSkeleton />
              <RowSkeleton />
            </div>
          </>
        }
      >
        <HomeContent />
      </LibraryGate>
    </>
  );
}

/**
 * What the home page shows once the listings are loaded: the billboard and
 * rows, or the empty state. Loading and failure are `LibraryGate`'s.
 *
 * @returns The billboard and rows, or the empty state.
 */
function HomeContent(): ReactElement {
  const { state, seed, client } = useLibrary();
  const data = state.status === "ready" ? state.data : null;
  const rows = useMemo(() => (data === null ? [] : buildRows(data)), [data]);
  const featured = useMemo(
    () => (data === null ? null : pickBillboard(libraryTitles(data), seed)),
    [data, seed],
  );

  if (featured === null && rows.length === 0) {
    return (
      <Notice tone="info" title="Your library is empty.">
        <p>Add videos to a library folder and run a scan.</p>
      </Notice>
    );
  }

  /** Frame URLs from the client, bound so a card can call it on its own. */
  const imageUrl = (id: string): string => client.imageUrl(id);
  return (
    <>
      {featured !== null && (
        <Billboard
          // Keyed, so a newly featured title starts with no stale detail.
          key={`${featured.type}/${featured.summary.id}`}
          title={featured}
          client={client}
        />
      )}
      <div className="home__rows">
        {rows.map((row) => (
          <TitleRow
            key={row.id}
            heading={row.heading}
            items={
              row.kind === "continue"
                ? row.items.map((item) => continueCardItem(item, imageUrl))
                : row.titles.map((title) => titleCardItem(title, imageUrl))
            }
          />
        ))}
      </div>
    </>
  );
}
