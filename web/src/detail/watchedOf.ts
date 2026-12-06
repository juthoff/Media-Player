import type { components } from "@media-player/api-client";

import { watchedPercent } from "../ui/format";

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];
/** An episode's own position, as `getSeries` carries it on each one. */
type Progress = components["schemas"]["Progress"];

/**
 * How much of an episode the detail's list shows as watched (#1395). A
 * finished episode is all watched, wherever it stopped (the server calls 95%
 * finished); a zero duration has no fraction to show, rather than a division
 * by zero. Only the episode's own `Progress` has `completed`: a
 * continue-watching entry lists an unfinished title and carries none.
 *
 * @param progress - The episode's continue-watching entry or its own progress;
 *   undefined when it has neither.
 * @returns 0 to 100, or null when there is nothing to show.
 *
 * @example
 * ```ts
 * watchedOf(undefined); // null
 * watchedOf({ ...progress, completed: true }); // 100
 * ```
 */
export function watchedOf(
  progress: ContinueWatchingItem | Progress | undefined,
): number | null {
  if (progress === undefined) {
    return null;
  }
  if ("completed" in progress && progress.completed) {
    return 100;
  }
  return progress.durationSeconds > 0
    ? watchedPercent(progress.positionSeconds / progress.durationSeconds)
    : null;
}
