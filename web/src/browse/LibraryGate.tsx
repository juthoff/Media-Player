import type { ReactElement, ReactNode } from "react";

import { ApiError } from "../api/client";
import { useLibrary } from "../library/LibraryProvider";
import { Notice } from "../ui/Notice";
import { GridSkeleton } from "../ui/Skeleton";

/** Props for {@link LibraryGate}. */
export interface LibraryGateProps {
  /** What to draw once the listings are loaded. */
  children: ReactNode;
}

/**
 * Draws a grid page's content once the library's listings are loaded, and
 * the page's loading and failure states until then: a status and the grid
 * skeleton while loading; a notice that the browser is not paired after a
 * 401, which only pairing again fixes; otherwise a notice with Try again.
 *
 * The children read the listings themselves through `useLibrary`; the gate
 * only decides whether they are drawn.
 *
 * @param props - The ready page.
 * @returns The page's content for the library's state.
 *
 * @example
 * ```tsx
 * <LibraryGate><TitleGrid label="Movies" items={items} /></LibraryGate>
 * ```
 */
export function LibraryGate({ children }: LibraryGateProps): ReactElement {
  const { state, retry } = useLibrary();
  if (state.status === "loading") {
    return (
      <>
        {/* The skeleton is decorative; this is what a screen reader hears. */}
        <p className="visually-hidden" role="status">
          Loading the library…
        </p>
        <GridSkeleton />
      </>
    );
  }
  if (state.status === "error") {
    if (state.error instanceof ApiError && state.error.status === 401) {
      return (
        <Notice
          tone="error"
          title="This browser is not paired with the server yet."
        />
      );
    }
    return (
      <Notice
        tone="error"
        title="The library could not be loaded."
        action={{ label: "Try again", onClick: retry }}
      >
        <p>Check that the server is running, then try again.</p>
      </Notice>
    );
  }
  return <>{children}</>;
}
