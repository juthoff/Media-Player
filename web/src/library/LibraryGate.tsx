import type { ReactElement, ReactNode } from "react";

import { LoadFailure, LoadingStatus } from "../ui/LoadFailure";
import { useLibrary } from "./LibraryProvider";

/** Props for {@link LibraryGate}. */
export interface LibraryGateProps {
  /** What to draw once the listings are loaded. */
  children: ReactNode;
  /** The decorative skeleton drawn while they load, shaped like the page. */
  skeleton: ReactNode;
}

/**
 * Draws a library page's content once the library's listings are loaded, and
 * the page's loading and failure states until then (#1337): a status and the
 * page's skeleton while loading; then {@link LoadFailure} — a notice that the
 * browser is not paired after a 401, which only pairing again fixes,
 * otherwise a notice with Try again. Home and the grid pages share it, so
 * they say the same thing.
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
  if (state.status === "loading") {
    return (
      <>
        <LoadingStatus text="Loading the library…" />
        {skeleton}
      </>
    );
  }
  if (state.status === "error") {
    return <LoadFailure error={state.error} what="library" onRetry={retry} />;
  }
  return <>{children}</>;
}
