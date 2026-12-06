import { type ReactElement, type ReactNode, useEffect, useState } from "react";

import { LoadFailure } from "../ui/LoadFailure";
import { useLibrary } from "./LibraryProvider";

/** What the gate's status says while the library loads. */
const LOADING_TEXT = "Loading the library…";

/** Props for {@link LibraryGate}. */
export interface LibraryGateProps {
  /** What to draw once the listings are loaded. */
  children: ReactNode;
  /** The decorative skeleton drawn while they load, shaped like the page. */
  skeleton: ReactNode;
}

/**
 * Draws a library page's content once the library's listings are loaded, and
 * the page's loading and failure states until then (#1337): the page's
 * skeleton while loading; then {@link LoadFailure} — a notice that the
 * browser is not paired after a 401, which only pairing again fixes,
 * otherwise a notice with Try again. Home and the grid pages share it, so
 * they say the same thing.
 *
 * Accessibility (#1321): one visually hidden `status` is drawn in every
 * state, outside the branches, and says `Loading the library…` while the
 * listings load and nothing otherwise. A status inserted with its text
 * already in it is often not announced, so the region is never inserted
 * with text: the first render draws it empty and the next animation frame
 * after it is painted lets the text in — a change inside a live region that
 * already exists. The player's announcer is persistent for the same reason.
 *
 * The children read the listings themselves through `useLibrary`; the gate
 * only decides whether they are drawn.
 *
 * @param props - The ready page and its skeleton.
 * @returns The page's content for the library's state.
 *
 * @example
 * ```tsx
 * <LibraryGate skeleton={<GridSkeleton />}>
 *   <TitleGrid label="Movies" items={items} />
 * </LibraryGate>
 * ```
 */
export function LibraryGate({
  children,
  skeleton,
}: LibraryGateProps): ReactElement {
  const { state, retry } = useLibrary();
  // False until the frame after the gate is first painted, so the status is
  // in the page, empty, before it ever holds text; see the accessibility note
  // above. A frame rather than the effect itself: the region is then painted
  // and in the accessibility tree before its text changes.
  const [announcing, setAnnouncing] = useState(false);
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      setAnnouncing(true);
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, []);
  const loading = state.status === "loading";

  let content: ReactNode;
  if (loading) {
    content = skeleton;
  } else if (state.status === "error") {
    content = (
      <LoadFailure error={state.error} what="library" onRetry={retry} />
    );
  } else {
    content = children;
  }
  return (
    <>
      <p className="visually-hidden" role="status">
        {announcing && loading ? LOADING_TEXT : ""}
      </p>
      {content}
    </>
  );
}
