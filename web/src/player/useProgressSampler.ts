import { useCallback, useEffect, useRef } from "react";

import { seconds } from "./mediaSeconds";
import {
  type PlaybackSample,
  PROGRESS_INTERVAL_MS,
  type SampleReason,
} from "./useProgressRecorder";

/** What {@link useProgressSampler} returns. */
export interface ProgressSampler {
  /**
   * Reports where the hook's element is, with the reason given, once metadata
   * has loaded; before that, or without `onSample`, it does nothing. The same
   * function on every render, for as long as the element is the same.
   */
  emitSample: (reason: SampleReason) => void;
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
 * takes the `unmount` sample.
 *
 * @param element - The `<video>` every sample reads. Keep its identity:
 *   another element restarts the interval and the listeners, and takes an
 *   `unmount` sample from the old one.
 * @param playing - Whether the video is playing.
 * @param onSample - Receives every sample; undefined reports nothing.
 * @returns The sample function and the metadata mark.
 *
 * @example
 * ```tsx
 * const element = useSharedVideo();
 * const { emitSample, markLoaded } = useProgressSampler(element, playing, onSample);
 * useMediaListeners(element, {
 *   loadedmetadata: markLoaded,
 *   pause: () => emitSample("pause"),
 * });
 * ```
 */
export function useProgressSampler(
  element: HTMLVideoElement,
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
  // once per element and must read the current value when called.
  // INVARIANT: never reset, so it holds only while `element` keeps its
  // identity; another element would be sampled before its own metadata load.
  const metadataLoaded = useRef(false);

  /**
   * Reports where the element is, once metadata has loaded.
   *
   * @param reason - Why the sample is taken.
   */
  const emitSample = useCallback(
    (reason: SampleReason): void => {
      const report = onSampleRef.current;
      if (report === undefined || !metadataLoaded.current) {
        return;
      }
      report({
        reason,
        positionSeconds: element.currentTime,
        durationSeconds: seconds(element.duration),
      });
    },
    // One identity for as long as the element is the same, so the effects
    // below never restart; everything else it reads comes through refs.
    [element],
  );

  // Every PROGRESS_INTERVAL_MS while playing; restarted by every play.
  useEffect(() => {
    if (!playing) {
      return undefined;
    }
    const timer = setInterval(
      () => emitSample("interval"),
      PROGRESS_INTERVAL_MS,
    );
    return () => clearInterval(timer);
  }, [playing, emitSample]);

  // As the tab is hidden or closed, and as the player is left: the samples
  // the recorder sends with keepalive.
  useEffect(() => {
    /** Samples when the tab goes into the background. */
    const onVisibility = (): void => {
      if (document.visibilityState === "hidden") {
        emitSample("hidden");
      }
    };
    /** Samples as the page is unloaded or put in the back-forward cache. */
    const onPageHide = (): void => emitSample("hidden");
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", onPageHide);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", onPageHide);
      // INVARIANT: the caller has paused or detached the element by now (its
      // layout clean-up runs first) but must leave `src` set, or this reads 0
      // (#108).
      emitSample("unmount");
    };
  }, [emitSample]);

  /** Marks the element's metadata as loaded, which lets samples through. */
  function markLoaded(): void {
    metadataLoaded.current = true;
  }

  return { emitSample, markLoaded };
}
