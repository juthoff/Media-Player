import type { components } from "@media-player/api-client";

/** A title's progress as `getMovie` and `getEpisode` answer it. */
type Progress = components["schemas"]["Progress"];

/**
 * A recorded position as `resumePosition` reads it: a title's `Progress`, or
 * a continue-watching entry, which carries no `completed` because being
 * listed there means unfinished (#1422).
 */
export interface RecordedPosition {
  /** Where the viewer stopped, in seconds. */
  positionSeconds: Progress["positionSeconds"];
  /** Whether the title is finished; absent on a continue-watching entry. */
  completed?: Progress["completed"];
}

/**
 * Where a title in progress resumes (#1340): its stored position, unless it
 * is finished or was never started. A position that is not a finite number
 * (`1e999` parses as Infinity, which `currentTime` throws on) starts over,
 * and so does a negative one. The one rule the player seeks by and a Resume
 * button is shown by, whether the position comes from the title's own
 * progress or from its continue-watching entry (#1422).
 *
 * @param progress - The title's `progress` or its continue-watching entry,
 *   if any.
 * @returns The position in seconds; 0 to play from the start.
 *
 * @example
 * ```ts
 * const at = resumePosition(movie.progress);
 * at > 0 ? `Resume from ${formatClock(at)}` : "Play";
 * ```
 */
export function resumePosition(progress: RecordedPosition | undefined): number {
  return progress === undefined ||
    progress.completed ||
    !Number.isFinite(progress.positionSeconds)
    ? 0
    : Math.max(0, progress.positionSeconds);
}
