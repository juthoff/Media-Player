import { useEffect, useState } from "react";

import type { ApiClient } from "../api/client";
import { boundImageUrl } from "../library/cards";
import { nextEpisode } from "../library/episodeChain";
import { type NextUp, toNextUp } from "./nextEpisode";

/**
 * The episode to offer after the one playing (#1310), looked up with
 * `getSeries` once the episode's series is known.
 *
 * Null while the series loads, for a movie (no `episodeId`), without a
 * `seriesId`, after the series' last episode, and when the lookup fails: the
 * offer is an extra, so a failure is never surfaced and never logged, and
 * playback carries on without it. New ids abort the old lookup, and an
 * answer for ids no longer asked about never shows.
 *
 * @param client - The API client.
 * @param episodeId - The episode playing; null for a movie.
 * @param seriesId - Its series, once the episode has loaded.
 * @returns The next episode's offer, or null.
 *
 * @example
 * ```tsx
 * const next = useNextEpisode(client, "e-23", "s-7");
 * <Player … next={next ?? undefined} />
 * ```
 */
export function useNextEpisode(
  client: ApiClient,
  episodeId: string | null,
  seriesId: string | undefined,
): NextUp | null {
  const key =
    episodeId === null || seriesId === undefined
      ? null
      : `${seriesId}/${episodeId}`;
  // Stored with the ids it answers, so a stale answer is ignored in render.
  const [found, setFound] = useState<{ key: string; next: NextUp | null }>();

  useEffect(() => {
    if (episodeId === null || seriesId === undefined) {
      return undefined;
    }
    const controller = new AbortController();
    const answered = `${seriesId}/${episodeId}`;
    client.getSeries(seriesId, controller.signal).then(
      (series) => {
        if (!controller.signal.aborted) {
          const episode = nextEpisode(series, episodeId);
          setFound({
            key: answered,
            next:
              episode === null
                ? null
                : toNextUp(episode, boundImageUrl(client)),
          });
        }
      },
      // The offer is optional: a failed lookup just means none.
      () => undefined,
    );
    return () => controller.abort();
  }, [client, episodeId, seriesId]);

  return key !== null && found?.key === key ? found.next : null;
}
