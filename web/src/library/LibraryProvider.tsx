import {
  createContext,
  type ReactElement,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from "react";

import type { ApiClient } from "../api/client";
import type { LibraryData } from "./buildRows";

/** Where the library's listings are: on their way, here, or failed. */
export type LibraryState =
  | { status: "loading" }
  | { status: "ready"; data: LibraryData }
  | { status: "error"; error: unknown };

/** What {@link useLibrary} gives a page. */
export interface LibraryContextValue {
  /** The listings' state. */
  state: LibraryState;
  /** Loads the listings again, through `loading`; for a page's Try again. */
  retry: () => void;
  /**
   * A number in [0, 1) drawn once per provider mount, so the billboard keeps
   * its pick while the viewer moves between library pages; a fresh mount, such
   * as coming back from the player, draws a new one.
   */
  seed: number;
  /** The client the listings came from, for a page's own requests and frame URLs. */
  client: ApiClient;
}

/** The library of the nearest {@link LibraryProvider}; null outside one. */
const LibraryContext = createContext<LibraryContextValue | null>(null);

/** Props for {@link LibraryProvider}. */
export interface LibraryProviderProps {
  /** The client to load the listings through. */
  client: ApiClient;
  /** The pages that read the library. */
  children: ReactNode;
}

/**
 * Loads the library's three listings — movies, series and the titles in
 * progress — once, and shares them with every page beneath it (#1305), so
 * moving between home, the browse pages and search does not fetch again.
 *
 * The three requests run in parallel; any one failing fails the library with
 * its error (the server's own 401 has already unpaired the browser through
 * the client's `onUnauthorized`, #1330). `retry` loads all three again. Unmounting aborts what is
 * still in flight.
 *
 * @param props - The client and the pages.
 * @returns The provider.
 *
 * @example
 * ```tsx
 * <LibraryProvider client={client}>
 *   <HomePage />
 * </LibraryProvider>
 * ```
 */
export function LibraryProvider({
  client,
  children,
}: LibraryProviderProps): ReactElement {
  const [state, setState] = useState<LibraryState>({ status: "loading" });
  // Bumped by retry; the load effect runs again for each value.
  const [attempt, setAttempt] = useState(0);
  // A lazy initialiser: drawn once, never redrawn by a re-render.
  const [seed] = useState(Math.random);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    Promise.all([
      client.listMovies(signal),
      client.listSeries(signal),
      client.listContinueWatching(signal),
    ]).then(
      ([movies, series, continueWatching]) => {
        if (!signal.aborted) {
          setState({
            status: "ready",
            data: {
              movies: movies.items,
              series: series.items,
              continueWatching: continueWatching.items,
            },
          });
        }
      },
      (error: unknown) => {
        if (!signal.aborted) {
          setState({ status: "error", error });
        }
      },
    );
    return () => controller.abort();
  }, [client, attempt]);

  /** Starts a fresh load, showing `loading` until it answers. */
  const retry = useCallback((): void => {
    setState({ status: "loading" });
    setAttempt((previous) => previous + 1);
  }, []);

  const value = useMemo(
    () => ({ state, retry, seed, client }),
    [state, retry, seed, client],
  );
  return (
    <LibraryContext.Provider value={value}>{children}</LibraryContext.Provider>
  );
}

/**
 * Reads the library of the nearest {@link LibraryProvider}.
 *
 * @returns The listings' state, a retry, the session's seed and the client.
 * @throws {Error} Outside a provider: a page rendered without one is a bug.
 *
 * @example
 * ```tsx
 * const { state, retry } = useLibrary();
 * if (state.status === "error") return <button onClick={retry}>Try again</button>;
 * ```
 */
export function useLibrary(): LibraryContextValue {
  const value = useContext(LibraryContext);
  if (value === null) {
    throw new Error("useLibrary must be used inside a LibraryProvider");
  }
  return value;
}
