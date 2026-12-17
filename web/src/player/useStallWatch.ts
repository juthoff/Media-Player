import { type RefObject, useEffect, useRef } from "react";

/**
 * How long, in milliseconds, a `<video>` that should be playing may wait for
 * data before the wait counts as a stall worth a fresh stream URL (#56).
 * Long enough that an ordinary rebuffer on a slow network ends first.
 */
export const STALL_RENEW_MS = 8000;

/** The events that say the element ran out of data while meant to play. */
const ARMING_EVENTS = ["waiting", "stalled"] as const;

/** The events that say playback moved on, stopped by choice, or got a new `src`. */
const DISARMING_EVENTS = [
  "playing",
  "pause",
  "ended",
  "emptied",
  "loadstart",
] as const;

/**
 * Notices a `<video>` stuck waiting for data while it should be playing, and
 * reports the position it stopped at (#56). A browser that meets the 403 of
 * an expired stream URL mid-film may only stall, never firing `error`, so
 * without this the player would wait forever; what a stall leads to is the
 * caller's to decide (`usePlayback` renews only an expired URL).
 *
 * `waiting` or `stalled` while not paused arms one timer of
 * {@link STALL_RENEW_MS}; another while armed does not restart it. `playing`,
 * `pause`, `ended`, `emptied`, `loadstart` and a `timeupdate` that moved the
 * position disarm it. When it runs out, the latest `onStall` is called once with the
 * element's `currentTime`. One effect listens on the element the ref holds at
 * mount; it removes its listeners and the timer on unmount.
 *
 * @param video - The ref the `<video>` is attached to. Keep its identity (a
 *   `useRef` result): a new ref object restarts the watch.
 * @param onStall - Receives the position of a stall; read through a ref, so
 *   a new function restarts nothing.
 *
 * @example
 * ```tsx
 * const video = useRef<HTMLVideoElement>(null);
 * useStallWatch(video, (at) => onError(at, { playing: true, stalled: true }));
 * return <video ref={video} src={streamUrl} />;
 * ```
 */
export function useStallWatch(
  video: RefObject<HTMLVideoElement | null>,
  onStall: (currentTime: number) => void,
): void {
  // Read through a ref, so the listeners below never restart on a re-render.
  const onStallRef = useRef(onStall);
  useEffect(() => {
    onStallRef.current = onStall;
  });

  useEffect(() => {
    const element = video.current;
    if (element === null) {
      return undefined;
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    // Where the element stood when the timer was armed: a timeupdate there
    // is the element repeating itself, not playback moving on.
    let armedAt = 0;

    /** Stops the running timer, if any. */
    const disarm = (): void => {
      clearTimeout(timer);
      timer = undefined;
    };
    /** Starts the timer when the element waits while meant to play. */
    const arm = (): void => {
      if (timer !== undefined || element.paused) {
        return;
      }
      armedAt = element.currentTime;
      timer = setTimeout(() => {
        timer = undefined;
        onStallRef.current(element.currentTime);
      }, STALL_RENEW_MS);
    };
    /** Disarms once the position has moved since the timer was armed. */
    const onTimeUpdate = (): void => {
      // Also what disarms a 'stalled' fired on a network idle while the buffer
      // still plays; that event alone does not mean playback stopped.
      if (element.currentTime !== armedAt) {
        disarm();
      }
    };

    for (const type of ARMING_EVENTS) {
      element.addEventListener(type, arm);
    }
    for (const type of DISARMING_EVENTS) {
      element.addEventListener(type, disarm);
    }
    element.addEventListener("timeupdate", onTimeUpdate);
    return () => {
      disarm();
      for (const type of ARMING_EVENTS) {
        element.removeEventListener(type, arm);
      }
      for (const type of DISARMING_EVENTS) {
        element.removeEventListener(type, disarm);
      }
      element.removeEventListener("timeupdate", onTimeUpdate);
    };
  }, [video]);
}
