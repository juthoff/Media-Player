import { seconds } from "./mediaSeconds";

/** The `<video>` state the overlay draws, mirrored from the element's events. */
export interface MediaState {
  /** Whether it is playing. */
  playing: boolean;
  /** The position, in seconds. */
  currentTime: number;
  /** The length in seconds; 0 while unknown. */
  duration: number;
  /** Where the buffered range around the position ends. */
  bufferedEnd: number;
  /** The volume, 0 to 1. */
  volume: number;
  /** Whether it is muted. */
  muted: boolean;
  /**
   * Whether it ran out of data while meant to play (#61). The element has no
   * property for it: it is known only from its `waiting` event and the events
   * that end a wait.
   */
  waiting: boolean;
}

/** The media state before the element has reported anything. */
export const INITIAL_MEDIA: MediaState = {
  playing: false,
  currentTime: 0,
  duration: 0,
  bufferedEnd: 0,
  volume: 1,
  muted: false,
  waiting: false,
};

/**
 * Where the buffered range holding the position ends: the range around
 * `currentTime`, else the last one.
 *
 * @param video - The element.
 * @returns The end, in seconds; 0 when nothing is buffered.
 *
 * @example
 * ```ts
 * bufferedEnd(video); // 0 before anything has loaded
 * ```
 */
export function bufferedEnd(video: HTMLVideoElement): number {
  const { buffered, currentTime } = video;
  if (buffered === undefined || buffered.length === 0) {
    return 0;
  }
  for (let i = 0; i < buffered.length; i += 1) {
    if (buffered.start(i) <= currentTime && currentTime <= buffered.end(i)) {
      return buffered.end(i);
    }
  }
  return buffered.end(buffered.length - 1);
}

/**
 * The element's state as the overlay draws it, read after one of its events.
 * Unknown and endless lengths and positions read as 0 (`seconds`).
 *
 * @param video - The element.
 * @param waiting - Whether it is waiting for data, which the element itself
 *   cannot say: the caller knows it from the event it is handling, or from
 *   the state before it.
 * @returns Its media state.
 *
 * @example
 * ```ts
 * const element = event.currentTarget; // cleared before the updater runs
 * setMedia((before) => mediaStateOf(element, before.waiting));
 * ```
 */
export function mediaStateOf(
  video: HTMLVideoElement,
  waiting: boolean,
): MediaState {
  return {
    waiting,
    playing: !video.paused,
    currentTime: seconds(video.currentTime),
    duration: seconds(video.duration),
    bufferedEnd: bufferedEnd(video),
    volume: video.volume,
    muted: video.muted,
  };
}
