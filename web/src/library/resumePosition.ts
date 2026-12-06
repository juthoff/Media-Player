import type { components } from "@media-player/api-client";

/** A title's progress as `getMovie` and `getEpisode` answer it. */
type Progress = components["schemas"]["Progress"];

/**
 * Where a title in progress resumes (#1340): its stored position, unless it
 * is finished or was never started. A position that is not a finite number
 * (`1e999` parses as Infinity, which `currentTime` throws on) starts over,
 * and so does a negative one. The one rule the player seeks by and the
 * detail's Resume button is shown by.
 *
 * @param progress - The title's `progress`, if any.
 * @returns The position in seconds; 0 to play from the start.
 *
 * @example
 * ```ts
 * const at = resumePosition(movie.progress);
 * at > 0 ? `Resume from ${formatClock(at)}` : "Play";
 * ```
 */
export function resumePosition(progress: Progress | undefined): number {
  return progress === undefined ||
    progress.completed ||
    !Number.isFinite(progress.positionSeconds)
    ? 0
    : Math.max(0, progress.positionSeconds);
}
