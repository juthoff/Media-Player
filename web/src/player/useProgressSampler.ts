import { type RefObject, useEffect, useRef, useState } from "react";

import { seconds } from "./mediaSeconds";
import {
  type PlaybackSample,
  PROGRESS_INTERVAL_MS,
  type SampleReason,
} from "./useProgressRecorder";

/** What {@link useProgressSampler} returns. */
export interface ProgressSampler {
  /**
   * Reports where `element` is, with the reason given, once metadata has
   * loaded; before that, without `onSample`, or for a null element it does
   * nothing. The same function on every render.
   */
  emitSample: (reason: SampleReason, element: HTMLVideoElement | null) => void;
  /**
   * Notes that the element has loaded metadata, so its position and length
   * are worth recording from here on. Call it on `loadedmetadata`.
   */
  markLoaded: () => void;
}

/**
 * Decides when the player samples its position for the progress recorder
 * (#1309): every `PROGRESS_INTERVAL_MS` while playing, when the tab is hidden
 * or the page is unloaded, and when the player unmounts. The samples that
 * follow a media event (pause, the end of a seek, the end of the title) and
 * the hand-over to the next episode are the caller's, taken with the returned
 * `emitSample`. Nothing is reported before `markLoaded` is called, and the
 * stream URL is never part of a sample.
 *
 * `onSample` is read through a ref, so the interval and the listeners never
 * restart because a parent re-rendered; without it nothing is reported and
 * nothing throws. Three effects run at the position of the call, in this
 * order: the one that keeps the latest `onSample` (every render), the
 * interval (restarted by every change of `playing`), and the document's
 * `visibilitychange` and the window's `pagehide` listeners, whose clean-up
 * takes the `unmount` sample from the element the effect found when it ran.
 *
 * @param video - The ref the `<video>` is attached to. Keep its identity (a
 *   `useRef` result): a new ref object restarts the interval and the
 *   listeners, and takes an `unmount` sample.
 * @param playing - Whether the video is playing.
 * @param onSample - Receives every sample; undefined reports nothing.
 * @returns The sample function and the metadata mark.
 *
 * @example
 * ```tsx
 * const video = useRef<HTMLVideoElement>(null);
 * const { emitSample, markLoaded } = useProgressSampler(video, playing, onSample);
 * return (
 *   <video
 *     ref={video}
 *     onLoadedMetadata={markLoaded}
 *     onPause={(event) => emitSample("pause", event.currentTarget)}
 *   />
 * );
 * ```
 */
export function useProgressSampler(
  video: RefObject<HTMLVideoElement | null>,
  playing: boolean,
  onSample: ((sample: PlaybackSample) => void) | undefined,
): ProgressSampler {
  // Progress samples (#1309). `onSample` is read through a ref, so the
  // timers and listeners below never restart because a parent re-rendered.
  const onSampleRef = useRef(onSample);
  useEffect(() => {
    onSampleRef.current = onSample;
  });
  // Whether this element has loaded metadata: before that, its position and
  // length are nothing worth recording. A ref, because emitSample is built
  // once and must read the current value when called.
  const metadataLoaded = useRef(false);

  /**
   * Reports where playback is, once metadata has loaded.
   *
   * @param reason - Why the sample is taken.
   * @param element - The `<video>` to read; null reports nothing.
   */
  const [emitSample] = useState(
    () =>
      (reason: SampleReason, element: HTMLVideoElement | null): void => {
        const report = onSampleRef.current;
        if (
          report === undefined ||
          element === null ||
          !metadataLoaded.current
        ) {
          return;
        }
        report({
          reason,
          positionSeconds: element.currentTime,
          durationSeconds: seconds(element.duration),
        });
      },
    // Kept from the first render, in state that is never set: one identity,
    // so the effects below never restart; everything it reads comes through
    // refs. State rather than a ref, whose `current` is not read in render.
  );

  // Every PROGRESS_INTERVAL_MS while playing; restarted by every play.
  useEffect(() => {
    if (!playing) {
      return undefined;
    }
    const timer = setInterval(
      () => emitSample("interval", video.current),
      PROGRESS_INTERVAL_MS,
    );
    return () => clearInterval(timer);
  }, [playing, emitSample, video]);

  // As the tab is hidden or closed, and as the player is left: the samples
  // the recorder sends with keepalive.
  useEffect(() => {
    // Kept for the cleanup: the ref is detached before it runs.
    const element = video.current;
    /** Samples when the tab goes into the background. */
    const onVisibility = (): void => {
      if (document.visibilityState === "hidden") {
        emitSample("hidden", element);
      }
    };
    /** Samples as the page is unloaded or put in the back-forward cache. */
    const onPageHide = (): void => emitSample("hidden", element);
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", onPageHide);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", onPageHide);
      emitSample("unmount", element);
    };
  }, [emitSample, video]);

  /** Marks the element's metadata as loaded, which lets samples through. */
  function markLoaded(): void {
    metadataLoaded.current = true;
  }

  return { emitSample, markLoaded };
}
