import type { components } from "@media-player/api-client";
import { useCallback, useEffect, useState } from "react";

import type { ApiClient } from "../api/client";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];
/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** A title's detail as fetched, tagged with what it is. */
export type LoadedTitle =
  { type: "movie"; movie: Movie } | { type: "series"; series: Series };

/** Where the fetch of a title's detail is. */
export type TitleState =
  | { status: "loading" }
  | { status: "ready"; title: LoadedTitle }
  | { status: "error"; error: unknown };

/** What {@link useTitle} answers. */
export interface UseTitle {
  /** The fetch's state, for the title currently asked about. */
  state: TitleState;
  /** Asks again, showing loading until the new answer. */
  retry: () => void;
}

/** A settled answer, with the request it answers. */
type Settled =
  | { key: string; status: "ready"; title: LoadedTitle }
  | { key: string; status: "error"; error: unknown };

/**
 * Fetches one title's detail, `getMovie` or `getSeries` (#1340): the one
 * fetch the home billboard (which ignores a failure) and the detail dialog
 * (which shows it, with Try again) share.
 *
 * Loading until the answer; a new type or id aborts the old request and is
 * loading at once, so a late answer for an old title never shows. `retry`
 * asks again. Unmounting aborts the request.
 *
 * @param client - The API client.
 * @param type - Whether `id` names a movie or a series.
 * @param id - The title's id.
 * @returns The state and a retry.
 *
 * @example
 * ```tsx
 * const { state, retry } = useTitle(client, "movie", "m-1");
 * state.status === "error" && <LoadFailure error={state.error} what="title" onRetry={retry} />;
 * ```
 */
export function useTitle(
  client: ApiClient,
  type: "movie" | "series",
  id: string,
): UseTitle {
  const [attempt, setAttempt] = useState(0);
  const [settled, setSettled] = useState<Settled | null>(null);
  // Every request has its own key, so an answer is only ever shown for the
  // title and attempt it was made for.
  const key = `${type}/${id}/${attempt}`;

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const request: Promise<LoadedTitle> =
      type === "movie"
        ? client.getMovie(id, signal).then((movie) => ({ type, movie }))
        : client.getSeries(id, signal).then((series) => ({ type, series }));
    request.then(
      (title) => {
        if (!signal.aborted) {
          setSettled({ key, status: "ready", title });
        }
      },
      (error: unknown) => {
        if (!signal.aborted) {
          setSettled({ key, status: "error", error });
        }
      },
    );
    return () => controller.abort();
  }, [client, type, id, key]);

  const retry = useCallback(() => setAttempt((previous) => previous + 1), []);

  let state: TitleState;
  if (settled === null || settled.key !== key) {
    state = { status: "loading" };
  } else if (settled.status === "ready") {
    state = { status: "ready", title: settled.title };
  } else {
    state = { status: "error", error: settled.error };
  }
  return { state, retry };
}
