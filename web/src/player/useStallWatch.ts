import { type RefObject, useEffect, useRef, useState } from "react";

/**
 * How long, in milliseconds, a `<video>` that should be playing may wait for
 * data before the wait counts as a stall worth a fresh stream URL (#56).
 * Long enough that an ordinary rebuffer on a slow network ends first.
 */
export const STALL_RENEW_MS = 8000;

/**
 * The event that begins a wait for data, for the flag and the timer alike:
 * the element ran out of data. Only while not paused: a seek while paused may
 * fire it too, and nothing is held up then.
 */
const WAIT_BEGINNING_EVENT = "waiting";

/**
 * The event that arms the timer without raising the flag: the one deliberate
 * difference between the two (#63). `stalled` also fires on a network idle
 * while the buffer still plays, where a spinner would be wrong; should
 * playback really stop there, the timer still reports it.
 */
const TIMER_ONLY_EVENT = "stalled";

/**
 * The events that end a wait, for the flag and the timer alike: playback
 * moved on (`playing`), stopped by choice (`pause`, `ended`), got a new `src`
 * (`emptied`, `loadstart`) or failed (`error`, which fires no `playing` and
 * is reported on its own). A `timeupdate` that moved the position ends one
 * too; it is handled apart, as it has to compare positions.
 */
const WAIT_ENDING_EVENTS = [
  "playing",
  "pause",
  "ended",
  "emptied",
  "loadstart",
  "error",
] as const;

/**
 * Decides, in one place (#63), when a `<video>` is waiting for data while it
 * should be playing: it returns that as a flag for the buffering spinner
 * (#61), and reports the position of a wait that lasts (#56). A browser that
 * meets the 403 of an expired stream URL mid-film may only stall, never
 * firing `error`, so without the report the player would wait forever; what a
 * stall leads to is the caller's to decide (`usePlayback` renews only an
 * expired URL).
 *
 * `waiting` while not paused raises the flag and arms one timer of
 * {@link STALL_RENEW_MS}; `stalled` while not paused arms the timer only.
 * Another of either while armed does not restart it. `playing`, `pause`,
 * `ended`, `emptied`, `loadstart`, `error` and a `timeupdate` that moved the
 * position end the wait: the flag falls and the timer is disarmed. When the
 * timer runs out, the latest `onStall` is called once for that timer with the
 * element's `currentTime`, and the flag stays up, as the element still waits;
 * a further `waiting` or `stalled` in the same wait arms a new timer, and so
 * another report. One effect listens on the element the ref holds at mount;
 * it removes its listeners and the timer, and ends the wait, on unmount.
 *
 * @param video - The ref the `<video>` is attached to. Keep its identity (a
 *   `useRef` result): a new ref object restarts the watch.
 * @param onStall - Receives the position of a stall; read through a ref, so
 *   a new function restarts nothing.
 * @returns Whether the element is waiting for data while meant to play.
 *
 * @example
 * ```tsx
 * const video = useRef<HTMLVideoElement>(null);
 * const waiting = useStallWatch(video, (at) =>
 *   onError(at, { playing: true, stalled: true }),
 * );
 * return <video ref={video} src={streamUrl} />;
 * ```
 */
export function useStallWatch(
  video: RefObject<HTMLVideoElement | null>,
  onStall: (currentTime: number) => void,
): boolean {
  const [waiting, setWaiting] = useState(false);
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
    // The flag as last set, so a wait is known to be on without the state.
    let flagged = false;
    // Where the element stood when the flag last rose or the timer was last
    // armed: a timeupdate there is the element repeating itself, not moving on.
    let beganAt = 0;

    /** Arms the timer, unless one is already running. */
    const arm = (): void => {
      if (timer !== undefined) {
        return;
      }
      beganAt = element.currentTime;
      timer = setTimeout(() => {
        // Only the timer is over, not the wait: the flag stays up, and a
        // further waiting or stalled arms a new timer and so a second report.
        timer = undefined;
        onStallRef.current(element.currentTime);
      }, STALL_RENEW_MS);
    };
    /** Begins a wait: raises the flag and arms the timer, while meant to play. */
    const begin = (): void => {
      if (element.paused) {
        return;
      }
      if (!flagged) {
        flagged = true;
        // INVARIANT: not redundant with arm(), which returns early while a
        // timer armed by `stalled` runs: the wait starts here, at this
        // position, and the timer keeps the stalled's deadline.
        beganAt = element.currentTime;
        setWaiting(true);
      }
      arm();
    };
    /** Arms the timer alone, while meant to play. */
    const armOnly = (): void => {
      if (!element.paused) {
        arm();
      }
    };
    /** Ends a wait: drops the flag and stops the running timer, if any. */
    const end = (): void => {
      clearTimeout(timer);
      timer = undefined;
      if (flagged) {
        flagged = false;
        setWaiting(false);
      }
    };
    /** Ends the wait once the position has moved since it began. */
    const onTimeUpdate = (): void => {
      // Also what disarms a 'stalled' fired on a network idle while the buffer
      // still plays; that event alone does not mean playback stopped.
      if (element.currentTime !== beganAt) {
        end();
      }
    };

    element.addEventListener(WAIT_BEGINNING_EVENT, begin);
    element.addEventListener(TIMER_ONLY_EVENT, armOnly);
    for (const type of WAIT_ENDING_EVENTS) {
      element.addEventListener(type, end);
    }
    element.addEventListener("timeupdate", onTimeUpdate);
    return () => {
      // Ends the wait too: a restart on a new ref begins with the flag down,
      // and on unmount the state update is simply dropped.
      end();
      element.removeEventListener(WAIT_BEGINNING_EVENT, begin);
      element.removeEventListener(TIMER_ONLY_EVENT, armOnly);
      for (const type of WAIT_ENDING_EVENTS) {
        element.removeEventListener(type, end);
      }
      element.removeEventListener("timeupdate", onTimeUpdate);
    };
  }, [video]);

  return waiting;
}
