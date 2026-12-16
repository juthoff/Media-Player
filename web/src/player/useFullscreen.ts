import { type RefObject, useEffect, useRef, useState } from "react";

/** `HTMLVideoElement` with iOS Safari's own full-screen entry point. */
export interface WebkitVideo extends HTMLVideoElement {
  /** Hands the video to Safari's native full-screen player (iPhone). */
  webkitEnterFullscreen?: () => void;
}

/** What {@link useFullscreen} returns. */
export interface Fullscreen {
  /** Whether the stage is the document's full-screen element. */
  fullscreen: boolean;
  /** Whether this browser offers element full screen or the video's own. */
  canFullscreen: boolean;
  /** Enters or leaves full screen; on an iPhone, hands over to Safari's player. */
  toggleFullscreen: () => void;
  /**
   * Leaves full screen if the document is in it, for Escape's layers.
   *
   * @returns Whether there was full screen to leave.
   */
  leaveFullscreen: () => boolean;
}

/**
 * The player's full screen (#1308): the stage's element full screen where the
 * browser offers it, else (iPhone) Safari's own player for the video, else
 * none. `fullscreen` follows the document's `fullscreenchange`, so leaving by
 * the browser's own means (Escape, a gesture) is seen too. Which of the two a
 * browser offers is read at render; a refused request is ignored.
 *
 * Given `onExit`, it is told each time full screen ends, whichever kind: the
 * stage stops being the full-screen element, or Safari's player for the video
 * closes (`webkitendfullscreen`). The player leaves on it on a phone or tablet
 * (#30). The latest `onExit` is called, without re-subscribing.
 *
 * @param stage - The element to make full screen: the player's stage.
 * @param video - The `<video>`, for Safari's player on an iPhone.
 * @param onExit - Called each time full screen ends.
 * @returns The state and the functions that change it.
 *
 * @example
 * ```tsx
 * const { fullscreen, canFullscreen, toggleFullscreen } = useFullscreen(stage, video, leave);
 * ```
 */
export function useFullscreen(
  stage: RefObject<HTMLElement | null>,
  video: RefObject<WebkitVideo | null>,
  onExit?: () => void,
): Fullscreen {
  const [fullscreen, setFullscreen] = useState(false);
  // The latest callback, read by the listeners below so they never re-subscribe.
  const exitHandler = useRef(onExit);
  useEffect(() => {
    exitHandler.current = onExit;
  });

  useEffect(() => {
    // Whether the stage was the full-screen element at the last change: only
    // a change out of it is an exit, not one between other elements. Starts
    // false, so a newly mounted player ignores the old stage's exit (#30).
    let wasFullscreen = false;
    /** Follows the document's full-screen element, reporting an exit. */
    const onChange = (): void => {
      const now =
        document.fullscreenElement != null &&
        document.fullscreenElement === stage.current;
      setFullscreen(now);
      if (wasFullscreen && !now) {
        exitHandler.current?.();
      }
      wasFullscreen = now;
    };
    /** Reports Safari's player for the video closing (iPhone). */
    const onVideoExit = (): void => exitHandler.current?.();
    // The video mounts with the stage and is never swapped, so the listener is
    // added once; captured, so cleanup removes it from the same element.
    const element = video.current;
    document.addEventListener("fullscreenchange", onChange);
    element?.addEventListener("webkitendfullscreen", onVideoExit);
    return () => {
      document.removeEventListener("fullscreenchange", onChange);
      element?.removeEventListener("webkitendfullscreen", onVideoExit);
    };
  }, [stage, video]);

  // Read at render: a browser either offers element full screen, or (iPhone)
  // only the video's own, or neither.
  const canElementFullscreen =
    typeof document.documentElement.requestFullscreen === "function";
  const canVideoFullscreen =
    typeof (HTMLVideoElement.prototype as WebkitVideo).webkitEnterFullscreen ===
    "function";

  /** Asks the document to leave full screen; a refusal is ignored. */
  function exit(): void {
    document.exitFullscreen().catch(() => undefined);
  }

  /** Enters or leaves full screen; on an iPhone, hands over to Safari's player. */
  function toggleFullscreen(): void {
    if (canElementFullscreen) {
      if (document.fullscreenElement != null) {
        exit();
      } else {
        stage.current?.requestFullscreen().catch(() => undefined);
      }
    } else if (canVideoFullscreen) {
      video.current?.webkitEnterFullscreen?.();
    }
  }

  /**
   * Leaves full screen if the document is in it.
   *
   * @returns Whether there was full screen to leave.
   */
  function leaveFullscreen(): boolean {
    if (document.fullscreenElement == null) {
      return false;
    }
    exit();
    return true;
  }

  return {
    fullscreen,
    canFullscreen: canElementFullscreen || canVideoFullscreen,
    toggleFullscreen,
    leaveFullscreen,
  };
}
